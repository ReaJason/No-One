'use strict';

const fs = require('fs');
const path = require('path');
const vm = require('vm');

const root = path.join(__dirname, '..', '..', '..');
const raw = fs.readFileSync(path.join(root, 'connectors', 'asp', 'NoOneConnector.asp'), 'utf8');
const generatedPath = process.env.NOONE_ASP_GENERATED_SOURCE || '';
const diagSource = fs.readFileSync(path.join(root, 'plugins', 'diag_sys_info', 'asp', 'diag_sys_info.asp.js'), 'utf8');
const vectorPath = process.argv[2] || path.join(root, 'tests', 'interop', 'vectors.json');
const vectors = JSON.parse(fs.readFileSync(vectorPath, 'utf8'));
const hex = value => Array.from(Buffer.from(value, 'hex'));
const host = { ScriptEngine: () => 'JScript', ScriptEngineMajorVersion: () => 5, ScriptEngineMinorVersion: () => 8 };
vm.createContext(host);
const source = raw.match(/^<%@\s*Language="JScript"\s*%><%([\s\S]*)%>\s*$/)[1];
vm.runInContext(source, host, { filename: 'NoOneConnector.asp' });

function assert(condition, message) {
  if (!condition) throw new Error(message);
}

for (const tag of [4, 5, 6, 7]) {
  for (let length = 0; length < 4; length++) {
    const rawValue = [tag, 0, 0, 0].slice(0, length + 1);
    assert(host.nnepDecodeNTLV(rawValue) === null, 'truncated length accepted for NTLV tag ' + tag + ' at ' + length + ' bytes');
  }
}
const truncatedMapKey = [7, 0, 0, 0, 2, 0, 0, 4, 0, 0, 0, 1, 65, 0];
assert(host.nnepDecodeNTLV(truncatedMapKey) === null, 'truncated map key length accepted');

const conn = new host.NoOneConnector(hex(vectors.keys.psk_hex), hex(vectors.keys.site_base_id_hex), 'ephemeral');
const now = vectors.frames.timestamp_unix;
let requestCounter = 0;
function requestWire(request, flags, rawPlain) {
  requestCounter++;
  const plain = rawPlain ? request : host.nnepEncodeMap(request);
  const nonce = [0, 0, 0, 0];
  host.nnepWriteBE32(nonce, 0, now);
  for (let i = 0; i < 8; i++) nonce.push(requestCounter + i);
  const trace = [];
  for (let i = 0; i < 16; i++) trace.push(requestCounter + i);
  const header = conn.magic.concat([0x20, flags], conn.endpointID, nonce, trace, [0, 0, 0, 0, 0, 0, 0, 0]);
  host.nnepWriteBE32(header, 52, plain.length);
  const ciphertext = host.nnepChaCha20Xor(conn.c2eEncKey, 1, nonce, plain);
  const body = header.concat(ciphertext);
  return body.concat(host.nnepHmacSha256(conn.c2eMacKey, body).slice(0, 16));
}

function withInstalledCollector(rawSource) {
  const match = rawSource.match(/^<%@\s*Language="JScript"\s*%><%([\s\S]*)%>\s*$/);
  assert(match !== null, 'invalid Classic ASP wrapper');
  const marker = '// BEGIN INSTALLED COLLECTOR\n// END INSTALLED COLLECTOR';
  assert(match[1].includes(marker), 'installed collector marker missing');
  return match[1].replace(marker, '// BEGIN INSTALLED COLLECTOR\nfunction nnepInstalledCollector(action, ctx) {\n' + diagSource + '\n}\n// END INSTALLED COLLECTOR');
}

function executeAdapter(rawSource, wire, application) {
  const serverVariables = {
    ALL_RAW: 'Content-Type: application/octet-stream\r\nHost: localhost',
    REQUEST_METHOD: 'POST',
    CONTENT_TYPE: 'application/octet-stream',
    URL: '/',
    QUERY_STRING: '',
    SERVER_SOFTWARE: 'Microsoft-IIS/10.0',
    SERVER_PROTOCOL: 'HTTP/1.1',
    SERVER_PORT: '80',
    APPL_PHYSICAL_PATH: 'C:\\inetpub\\wwwroot\\app',
  };
  const iisHost = {
    ScriptEngine: () => 'JScript',
    ScriptEngineMajorVersion: () => 5,
    ScriptEngineMinorVersion: () => 8,
    Request: {
      TotalBytes: wire.length,
      BinaryRead: () => wire,
      ServerVariables: key => serverVariables[key] || '',
    },
    Response: {
      ContentType: '',
      Status: '',
      headers: {},
      Clear: () => { iisHost.responseBytes = null; },
      AddHeader: (name, value) => { iisHost.Response.headers[name] = value; },
      BinaryWrite: bytes => { iisHost.responseBytes = bytes; },
    },
    NNEP_NOW_OVERRIDE: now,
  };
  vm.createContext(iisHost);
  if (application) {
    iisHost.Application = key => Object.prototype.hasOwnProperty.call(application, key) ? application[key] : '';
    iisHost.Application.Contents = new Proxy({ Remove(key) { delete application[key]; } }, {
      get(target, key) { return key in target ? target[key] : application[key]; },
      set(target, key, value) { application[key] = value; return true; },
    });
    iisHost.Application.Lock = () => {};
    iisHost.Application.Unlock = () => {};
  } else {
    iisHost.Application = key => key === 'NOONE_PSK_HEX' ? vectors.keys.psk_hex : (key === 'NOONE_SITE_BASE_ID_HEX' ? vectors.keys.site_base_id_hex : '');
  }
  vm.runInContext(application ? rawSource.match(/^<%@\s*Language="JScript"\s*%><%([\s\S]*)%>\s*$/)[1] : withInstalledCollector(rawSource), iisHost, { filename: 'NoOneConnector.asp' });
  assert(iisHost.responseBytes && iisHost.responseBytes.length > 72, 'HTTP adapter did not emit an NNEP frame');
  const response = iisHost.responseBytes;
  const plain = host.nnepChaCha20Xor(conn.e2cEncKey, 1, response.slice(20, 32), response.slice(56, -16));
  if (application) return { header: response.slice(0, 56), plain };
  const responseMap = host.nnepDecodeMap(plain);
  assert(responseMap !== null, 'HTTP adapter response is not an NTLV map');
  return responseMap;
}

function generatedCoreSource() {
  const lines = withInstalledCollector(raw).split('\n');
  const output = [];
  let insideMux = false;
  for (const line of lines) {
    const marker = line.trim();
    if (marker === '// @mux:begin') { assert(!insideMux, 'nested mux marker'); insideMux = true; continue; }
    if (marker === '// @mux:end') { assert(insideMux, 'unmatched mux marker'); insideMux = false; continue; }
    if (!insideMux) output.push(line);
  }
  assert(!insideMux, 'unterminated mux marker');
  let core = output.join('\n').split('// BEGIN HTTP ADAPTER')[0].trim();
  core = core.replace(/^<%@ Language="JScript" %>/, '').trim().replace(/^<%/, '').trim();
  return Buffer.from(core, 'utf8');
}

function verifyGeneratedAdapter(rawSource) {
  const application = {};
  const challengeRequest = requestWire(installedRequest, 0);
  const challenge = executeAdapter(rawSource, challengeRequest, application);
  assert(challenge.header[3] === 0x31, 'generated stub did not return a bootstrap challenge');
  assert(host.nnepBytesToHex(challenge.plain.slice(0, 5)) === '4e4e425301' && challenge.plain.length === 24, 'invalid generated bootstrap challenge: length=' + challenge.plain.length + ' prefix=' + host.nnepBytesToHex(challenge.plain.slice(0, 5)) + ' type=' + Object.prototype.toString.call(challenge.plain) + ' flags=' + challenge.header[3] + ' plain=' + host.nnepBytesToHex(challenge.plain));
  assert(challenge.plain[5] === 5 && (challenge.plain[6] & 1) === 1, 'generated stub did not expose Application persistence: runtime=' + challenge.plain[5] + ' caps=' + challenge.plain[6]);
  const core = generatedCoreSource();
  const digest = host.nnepSha256(Array.from(core));
  const header = Array.from(Buffer.alloc(56));
  header.splice(0, 5, 78, 78, 66, 83, 1);
  header[5] = 1;
  header[6] = 0;
  for (let index = 0; index < 8; index++) header[8 + index] = 65 + index;
  host.nnepWriteBE32(header, 16, 1);
  host.nnepWriteBE32(header, 20, core.length);
  for (let index = 0; index < 32; index++) header[24 + index] = digest[index];
  const stage = executeAdapter(rawSource, requestWire(header.concat(Array.from(core)), 0x20, true), application);
  assert(host.nnepBytesToHex(stage.plain) === '4e4e425301010000', 'generated core stage failed: ' + host.nnepBytesToRawStr(stage.plain, 0, stage.plain.length));

  const requests = [
    { wire: requestWire(stagelessRequest, 4), verify: response => {
      assert(host.nnepGetStr(response, 'status') === 'ok', 'generated stageless request denied: ' + host.nnepGetStr(response, 'error'));
      assert(host.nnepGetStr(host.nnepGet(response, 'data'), 'stageless') === 'ok', 'generated stageless plugin did not execute');
    } },
    { wire: requestWire(stagelessRequest, 0), verify: response => {
      assert(host.nnepGetStr(response, 'error') === 'operation_denied', 'generated non-inline request bypassed installedOnly: error=' + host.nnepGetStr(response, 'error') + ' status=' + host.nnepGetStr(response, 'status'));
    } },
    { wire: requestWire(installedRequest, 0), verify: response => {
      assert(host.nnepGetStr(response, 'status') === 'ok', 'generated installed plugin denied: ' + host.nnepGetStr(response, 'error'));
      const snapshot = JSON.parse(host.nnepGetStr(host.nnepGet(response, 'data'), 'data'));
      assert(snapshot.runtime.language === 'asp', 'generated installed diagnostic plugin did not execute');
    } },
  ];
  for (const request of requests) {
    const response = executeAdapter(rawSource, request.wire, application);
    request.verify(host.nnepDecodeMap(response.plain) || { error: 'invalid_response', plain: response.plain });
  }
}

const inlinePlugin = [
  'if (action === "exec") { ctx.put("stageless", "ok"); return true; }',
  'return true;'
].join('\n');
const stagelessRequest = {
  op: 'plugin_exec', plugin_id: 'review.stageless', plugin_ver: '1.0.0',
  payload: host.nnepStringBytes(inlinePlugin), cache: false, args: {}
};
const installedRequest = {
  op: 'plugin_exec', plugin_id: 'diag.sys_info', plugin_ver: '1.0.0', args: { scope: 'basic' }
};

function verifyAdapter(label, rawSource) {
  const stageless = executeAdapter(rawSource, requestWire(stagelessRequest, 4));
  assert(host.nnepGetStr(stageless, 'status') === 'ok', label + ' stageless request denied: ' + host.nnepGetStr(stageless, 'error'));
  assert(host.nnepGetStr(host.nnepGet(stageless, 'data'), 'stageless') === 'ok', label + ' stageless plugin did not execute');

  const nonInline = executeAdapter(rawSource, requestWire(stagelessRequest, 0));
  assert(host.nnepGetStr(nonInline, 'error') === 'operation_denied', label + ' non-inline request bypassed installedOnly');

  const installed = executeAdapter(rawSource, requestWire(installedRequest, 0));
  assert(host.nnepGetStr(installed, 'status') === 'ok', label + ' installed plugin denied: ' + host.nnepGetStr(installed, 'error'));
  const snapshot = JSON.parse(host.nnepGetStr(host.nnepGet(installed, 'data'), 'data'));
  assert(snapshot.runtime.language === 'asp', label + ' installed diagnostic plugin did not execute');
}

verifyAdapter('static', raw);
if (generatedPath) verifyGeneratedAdapter(fs.readFileSync(generatedPath, 'utf8'));
console.log('Verified ASP truncated NTLV rejection, Stageless plugin execution and installed plugin routing' + (generatedPath ? ' for static and generated sources' : ' for static source'));
