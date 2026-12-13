'use strict';

/**
 * Classic ASP (JScript / ES3) Interop Verifier against Go-generated fixture.json.
 * Loads dist/NoOneConnector.asp, strips <% ... %> tags, checks strict ES3 compatibility,
 * and executes it inside an isolated ES3 sandbox (including IIS Request/Response flow).
 */
const fs = require('fs');
const path = require('path');
const vm = require('vm');

const fixturePath = process.argv[2] || path.join(__dirname, '..', 'testdata', 'fixture.json');
const outPath = process.argv[3] || path.join(__dirname, '..', 'testdata', 'out_asp.json');
const aspPath = path.join(__dirname, '..', '..', '..', 'internal', 'assets', 'dist', 'NoOneConnector.asp');

const rawAsp = fs.readFileSync(aspPath, 'utf8');
const match = rawAsp.match(/^<%@\s*Language="JScript"\s*%><%([\s\S]*)%>\s*$/);
if (!match) {
  throw new Error('dist/NoOneConnector.asp must be wrapped in <%@ Language="JScript" %><% ... %>');
}
const scriptSrc = match[1];

// Static guard against accidental ES5/ES6+ syntax or Node globals
const forbidden = [
  /\blet\s+/, /\bconst\s+/, /=>/, /\bclass\s+/, /\bBuffer\b/,
  /\bUint8Array\b/, /\bObject\.keys\b/, /\bArray\.isArray\b/, /\brequire\s*\(/
];
for (const re of forbidden) {
  if (re.test(scriptSrc)) {
    throw new Error('Non-ES3 construct detected in NoOneConnector.asp: ' + re);
  }
}

const fix = JSON.parse(fs.readFileSync(fixturePath, 'utf8'));
const hexToArr = (h) => Array.from(Buffer.from(h, 'hex'));
const arrToHex = (a) => Buffer.from(a).toString('hex');

const psk = hexToArr(fix.psk_hex);
const nowUnix = fix.timestamp_unix >>> 0;
const pingReq = hexToArr(fix.ping_req_wire_hex);
const echoReq = hexToArr(fix.echo_req_wire_hex);
const relayReq = hexToArr(fix.relay_req_wire_hex);

// 1. Direct connector verification in isolated ES3 sandbox (no Buffer / Uint8Array / process)
const sandbox = {
  ScriptEngine: () => 'JScript',
  ScriptEngineMajorVersion: () => 5,
  ScriptEngineMinorVersion: () => 8,
};
vm.createContext(sandbox);
vm.runInContext(scriptSrc, sandbox, { filename: 'NoOneConnector.asp' });

const conn = new sandbox.NoOneConnector(psk);
const passThroughOk = conn.handleInboundFrame(Array.from(Buffer.from('hello standard http')), nowUnix) === null;
const pingResp = conn.handleInboundFrame(pingReq, nowUnix);
const echoResp = conn.handleInboundFrame(echoReq, nowUnix);
const relayResp = conn.handleInboundFrame(relayReq, nowUnix);

const tampered = echoReq.slice();
tampered[16] ^= 0x01;
const tamperOk = conn.handleInboundFrame(tampered, nowUnix) === null;
const replayOk = conn.handleInboundFrame(echoReq, nowUnix + 600) === null;

// 2. Classic ASP IIS Request.BinaryRead -> Response.BinaryWrite entry point verification
let aspOut = null;
const httpSandbox = {
  ScriptEngine: () => 'JScript',
  ScriptEngineMajorVersion: () => 5,
  ScriptEngineMinorVersion: () => 8,
  NNEP_NOW_OVERRIDE: nowUnix,
  Application: (k) => k === 'NOONE_PSK_HEX' ? fix.psk_hex : '',
  Request: { TotalBytes: pingReq.length, BinaryRead: () => pingReq },
  Response: { ContentType: '', BinaryWrite: (b) => { aspOut = b; } },
};
vm.createContext(httpSandbox);
vm.runInContext(scriptSrc, httpSandbox, { filename: 'NoOneConnector.asp' });
if (!aspOut || httpSandbox.Response.ContentType !== 'application/octet-stream') {
  throw new Error('Classic ASP HTTP Request/Response entry point failed');
}

// 3. Benchmark (200 full frames in ES3 sandbox)
const loops = 200;
const t0 = process.hrtime.bigint();
for (let i = 0; i < loops; i++) {
  if (conn.handleInboundFrame(echoReq, nowUnix) === null) {
    throw new Error('bench frame failed');
  }
}
const avgMicros = Number((process.hrtime.bigint() - t0) / BigInt(loops * 1000));

const result = {
  runtime_name: 'Classic ASP JScript 5.8 (ES3 single-file ' + fs.statSync(aspPath).size + 'B)',
  pass_through_rejected: passThroughOk,
  tamper_rejected: tamperOk,
  replay_rejected: replayOk,
  ping_resp_wire_hex: arrToHex(pingResp),
  echo_resp_wire_hex: arrToHex(echoResp),
  relay_resp_wire_hex: arrToHex(relayResp),
  avg_op_micros: avgMicros,
};

fs.writeFileSync(outPath, JSON.stringify(result, null, 2));
console.log('Verified Classic ASP JScript (ES3, ' + fs.statSync(aspPath).size + ' bytes, avg=' + avgMicros + ' us/round-trip)');
