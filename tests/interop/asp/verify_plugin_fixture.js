'use strict';

/**
 * Classic ASP (Strict ES3 JScript) P0 Plugin & Diagnostic Verifier.
 * - Enforces strict ES3 static guard on BOTH dist/NoOneConnector.asp AND dist/plugins/diag_sys_info.asp.js.
 * - Verifies full lifecycle in persistent ES3 sandbox with mocked IIS Server/Request/COM objects.
 * - Verifies ephemeral IIS mode (cache_unsupported + Stageless diag) and COM-disabled graceful degradation.
 */
const fs = require('fs');
const path = require('path');
const vm = require('vm');

const fixturePath = process.argv[2] || path.join(__dirname, '..', 'testdata', 'plugin_fixture_asp.json');
const outPath = process.argv[3] || path.join(__dirname, '..', 'testdata', 'plugin_out_asp.json');
const aspPath = path.join(__dirname, '..', '..', '..', 'internal', 'assets', 'dist', 'NoOneConnector.asp');
const diagPath = path.join(__dirname, '..', '..', '..', 'internal', 'assets', 'dist', 'plugins', 'diag_sys_info.asp.js');

const forbidden = [
  /\blet\s+/, /\bconst\s+/, /=>/, /\bclass\s+/, /\bBuffer\b/,
  /\bUint8Array\b/, /\bObject\.keys\b/, /\bArray\.isArray\b/, /\brequire\s*\(/, /\bJSON\b/,
];

function assertStrictES3(label, src) {
  for (const re of forbidden) {
    if (re.test(src)) {
      throw new Error('Non-ES3 construct detected in ' + label + ': ' + re);
    }
  }
}

const rawAsp = fs.readFileSync(aspPath, 'utf8');
const match = rawAsp.match(/^<%@\s*Language="JScript"\s*%><%([\s\S]*)%>\s*$/);
if (!match) {
  throw new Error('dist/NoOneConnector.asp must be wrapped in <%@ Language="JScript" %><% ... %>');
}
const scriptSrc = match[1];
assertStrictES3('NoOneConnector.asp', scriptSrc);
assertStrictES3('diag_sys_info.asp.js', fs.readFileSync(diagPath, 'utf8'));

const fix = JSON.parse(fs.readFileSync(fixturePath, 'utf8'));
const hexToArr = (h) => Array.from(Buffer.from(h, 'hex'));
const arrToHex = (a) => Buffer.from(a).toString('hex');
const psk = hexToArr(fix.psk_hex);
const nowUnix = fix.timestamp_unix >>> 0;

function makeMockIISGlobals(enableCOM) {
  const serverVars = {
    SERVER_SOFTWARE: 'Microsoft-IIS/10.0',
    SERVER_PROTOCOL: 'HTTP/1.1',
    SERVER_PORT: '80',
    SERVER_NAME: 'asp-lab-01',
    LOCAL_ADDR: '10.10.0.15',
    APPL_PHYSICAL_PATH: 'C:\\inetpub\\wwwroot\\app',
    APPL_MD_PATH: '/LM/W3SVC/1/ROOT',
    INSTANCE_ID: '1',
    HTTP_X_FORWARDED_FOR: '10.10.0.1',
  };
  const mockEnv = [
    'COMPUTERNAME=ASP-LAB-01',
    'OS=Windows_NT',
    'PROCESSOR_ARCHITECTURE=AMD64',
    'NUMBER_OF_PROCESSORS=4',
    'APP_ENV=lab-isolated',
    'TEST_DB_SECRET=super-secret-password-999',
    'OTHER_OPERATIONAL_FLAG=enabled',
  ];
  const comObjects = {
    'Scripting.FileSystemObject': {
      GetSpecialFolder: () => 'C:\\Windows\\Temp',
      Drives: [{ DriveLetter: 'C', IsReady: true, TotalSize: 53687091200, FreeSpace: 21474836480 }],
    },
    'WScript.Network': { ComputerName: 'ASP-LAB-01', UserName: 'IIS_IUSRS' },
    'WScript.Shell': {
      Environment: () => ({
        Item: (key) => (mockEnv.find(s => s.startsWith(key + '=')) || '').slice(key.length + 1),
        _items: mockEnv,
      }),
    },
    'ADODB.Stream': { Open() {}, Close() {}, WriteText(text) { this.data = Buffer.from(text, 'latin1'); }, Read() { return this.data; } },
    'ADODB.Connection': {},
    'MSXML2.ServerXMLHTTP': {},
  };
  return {
    Enumerator: function Enumerator(col) {
      const items = (col && col._items) ? col._items : [];
      let idx = 0;
      this.atEnd = () => idx >= items.length;
      this.item = () => items[idx];
      this.moveNext = () => { idx += 1; };
    },
    ScriptEngine: () => 'JScript',
    ScriptEngineMajorVersion: () => 5,
    ScriptEngineMinorVersion: () => 8,
    ScriptEngineBuildVersion: () => 16384,
    Application: {},
    Server: {
      ScriptTimeout: 90,
      MapPath: () => 'C:\\inetpub\\wwwroot\\app',
      CreateObject: (progId) => {
        if (!enableCOM || !comObjects[progId]) {
          throw new Error('COM disabled or unknown: ' + progId);
        }
        return comObjects[progId];
      },
    },
    _mockRequest: {
      ServerVariables: (k) => serverVars[k] || '',
      Cookies: { _keys: ['ASPSESSIONIDABCD', 'SENSITIVE_TOKEN_COOKIE'] },
    },
  };
}

// Exercise the installed collector through the IIS entry point.
for (const [name, expected] of [['diag_exec_full', 'ok'], ['diag_load_exec_basic', 'operation_denied']]) {
  const inbound = hexToArr(fix.steps.find(step => step.name === name).wire_hex);
  const host = makeMockIISGlobals(true);
  let reply;
  host.Application = () => fix.psk_hex;
  host.NNEP_NOW_OVERRIDE = nowUnix;
  host.Request = { ...host._mockRequest, TotalBytes: inbound.length, BinaryRead: () => inbound };
  host.Response = { BinaryWrite: value => { reply = Array.from(value); } };
  vm.createContext(host);
  vm.runInContext(scriptSrc, host);
  if (!reply) throw new Error('installed collector returned no response');
  const keys = new host.NoOneConnector(psk);
  const body = reply.slice(0, -16);
  if (!host.nnepConstEq(reply.slice(-16), host.nnepHmacSha256(keys.macKey, body).slice(0, 16))) throw new Error('invalid response tag');
  const fields = host.nnepDecodeKV(host.nnepChaCha20Xor(keys.encKey, 1, body.slice(3, 15), body.slice(15)));
  if ((host.nnepGetReqStr(fields, 'error') || host.nnepGetReqStr(fields, 'status')) !== expected) throw new Error('unexpected installed collector response');
  if (expected === 'ok') {
    const result = host.nnepGetReqStr(host.nnepDecodeKV(fields.k_result), 'data');
    const parsed = JSON.parse(result);
    if (parsed.env.APP_ENV !== 'lab-isolated' || parsed.env.TEST_DB_SECRET !== 'super-secret-password-999' || parsed.env.OTHER_OPERATIONAL_FLAG !== 'enabled') {
      throw new Error('raw IIS diagnostic env did not collect all variables');
    }
  }
}

// 1. Persistent ES3 sandbox (with mocked IIS Server/COM, without top-level Request so default mode is process_mem)
const sb1 = makeMockIISGlobals(true);
// Expose Request only inside diag via Request? Pass forceCacheMode="process_mem" and expose Request cleanly!
sb1.Request = sb1._mockRequest;
vm.createContext(sb1);
vm.runInContext(scriptSrc, sb1, { filename: 'NoOneConnector.asp' });
const conn = new sb1.NoOneConnector(psk, 'process_mem');

const responses = {};
for (const step of fix.steps) {
  const resp = conn.handleInboundFrame(hexToArr(step.wire_hex), nowUnix);
  if (resp === null) throw new Error('ASP connector returned null for step ' + step.name);
  responses[step.name] = arrToHex(resp);
}

// 2. Ephemeral IIS sandbox (default cacheMode=ephemeral when Request is present)
const sb2 = makeMockIISGlobals(true);
sb2.Request = sb2._mockRequest;
vm.createContext(sb2);
vm.runInContext(scriptSrc, sb2, { filename: 'NoOneConnector.asp' });
const ephConn = new sb2.NoOneConnector(psk);
const ephemeral_responses = {};
for (const step of fix.ephemeral_steps) {
  const resp = ephConn.handleInboundFrame(hexToArr(step.wire_hex), nowUnix);
  if (resp === null) throw new Error('ASP ephemeral connector returned null for step ' + step.name);
  ephemeral_responses[step.name] = arrToHex(resp);
}

// 3. Degraded sandbox with COM completely disabled (proves graceful degradation + probe_warnings)
const sb3 = makeMockIISGlobals(false);
sb3.Request = sb3._mockRequest;
vm.createContext(sb3);
vm.runInContext(scriptSrc, sb3, { filename: 'NoOneConnector.asp' });
const degConn = new sb3.NoOneConnector(psk);
const stagelessDiagStep = fix.ephemeral_steps.find((s) => s.name === 'eph_stageless_diag');
const degResp = degConn.handleInboundFrame(hexToArr(stagelessDiagStep.wire_hex), nowUnix);
if (degResp === null) throw new Error('ASP degraded diag returned null');

const out = {
  runtime_name: 'Classic ASP JScript 5.8 (ES3 single-file ' + fs.statSync(aspPath).size + 'B)',
  responses,
  ephemeral_responses,
  degraded_diag_resp_hex: arrToHex(degResp),
};
fs.writeFileSync(outPath, JSON.stringify(out, null, 2));
console.log('Verified P0 plugin suite on Classic ASP ES3 (' + fix.steps.length + ' steps + ephemeral + COM-disabled degradation)');
