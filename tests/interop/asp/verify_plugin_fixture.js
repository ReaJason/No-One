const fs = require('fs');
const path = require('path');
const vm = require('vm');
const crypto = require('crypto');
const vectorPath = process.argv[2] || path.join(__dirname, '..', 'vectors.json');
const outPath = process.argv[3] || path.join(__dirname, '..', 'testdata', 'plugin_out_asp.json');
const aspPath = path.join(__dirname, '..', '..', '..', 'connectors', 'asp', 'NoOneConnector.asp');
const diagPath = path.join(__dirname, '..', '..', '..', 'plugins', 'diag_sys_info', 'asp', 'diag_sys_info.asp.js');
const source = fs.readFileSync(aspPath, 'utf8').match(/^<%@\s*Language="JScript"\s*%><%([\s\S]*)%>\s*$/)[1];
const diagSource = fs.readFileSync(diagPath, 'utf8');
for (const re of [/\blet\s+/, /\bconst\s+/, /=>/, /\bclass\s+/, /\bBuffer\b/, /\bUint8Array\b/, /\bObject\.keys\b/, /\bArray\.isArray\b/, /\brequire\s*\(/, /\bJSON\b/]) {
  if (re.test(source)) throw new Error('non-ES3 connector construct: ' + re);
  if (re.test(diagSource)) throw new Error('non-ES3 plugin construct: ' + re);
}
const v = JSON.parse(fs.readFileSync(vectorPath, 'utf8'));
const hex = h => Array.from(Buffer.from(h, 'hex'));
const now = v.frames.timestamp_unix;
function makeHost() {
  const env = ['APP_ENV=lab-isolated', 'TEST_DB_SECRET=super-secret-password-999', 'COMPUTERNAME=ASP-LAB-01', 'OS=Windows_NT', 'PROCESSOR_ARCHITECTURE=AMD64', 'OTHER_OPERATIONAL_FLAG=enabled'];
  const serverVars = { SERVER_SOFTWARE: 'Microsoft-IIS/10.0', SERVER_PROTOCOL: 'HTTP/1.1', SERVER_PORT: '80', APPL_PHYSICAL_PATH: 'C:\\inetpub\\wwwroot\\app' };
  const com = {
    'Scripting.FileSystemObject': { GetSpecialFolder: () => 'C:\\Windows\\Temp', Drives: [] },
    'WScript.Network': { ComputerName: 'ASP-LAB-01', UserName: 'IIS_IUSRS' },
    'WScript.Shell': { Environment: () => ({ Item: key => (env.find(x => x.indexOf(key + '=') === 0) || '').substr(key.length + 1), _items: env }) },
    'ADODB.Stream': {}, 'ADODB.Connection': {}, 'MSXML2.ServerXMLHTTP': {},
  };
  return {
    Enumerator: function (col) { let i = 0; const items = col._items || []; this.atEnd = () => i >= items.length; this.item = () => items[i]; this.moveNext = () => { i++; }; },
    ScriptEngine: () => 'JScript', ScriptEngineMajorVersion: () => 5, ScriptEngineMinorVersion: () => 8, ScriptEngineBuildVersion: () => 16384,
    Server: { ScriptTimeout: 90, MapPath: () => 'C:\\inetpub\\wwwroot\\app', CreateObject: name => { if (!com[name]) throw new Error('COM unavailable'); return com[name]; } },
    Request: { ServerVariables: key => serverVars[key] || '', Cookies: { _keys: [] } },
  };
}
const host = makeHost(); vm.createContext(host); vm.runInContext(source, host, { filename: 'NoOneConnector.asp' });
const conn = new host.NoOneConnector(hex(v.keys.psk_hex), hex(v.keys.site_base_id_hex), 'process_mem');
let counter = 0; const responses = {};
function assert(ok, msg) { if (!ok) throw new Error(msg); }
function call(req, name) {
  counter++;
  const plain = host.nnepEncodeMap(req), trace = []; for (let i = 0; i < 16; i++) trace.push(counter + i);
  const nonce = [0, 0, 0, 0]; host.nnepWriteBE32(nonce, 0, now); for (let i = 0; i < 8; i++) nonce.push(counter + i + 1);
  let h = conn.magic.concat([0x20, 0], conn.endpointID, nonce, trace, [0, 0, 0, 0, 0, 0, 0, 0]); host.nnepWriteBE32(h, 52, plain.length);
  const ct = host.nnepChaCha20Xor(conn.c2eEncKey, 1, nonce, plain), body = h.concat(ct), wire = body.concat(host.nnepHmacSha256(conn.c2eMacKey, body).slice(0, 16));
  const resp = conn.handleInboundFrame(wire, now); assert(resp, 'rejected ' + name);
  const outBody = resp.slice(0, -16), expect = host.nnepHmacSha256(conn.e2cMacKey, outBody).slice(0, 16);
  assert(host.nnepConstEq(expect, resp.slice(-16)), 'E2C tag ' + name);
  const out = host.nnepDecodeMap(host.nnepChaCha20Xor(conn.e2cEncKey, 1, resp.slice(20, 32), resp.slice(56, -16)));
  assert(out && host.nnepGetStr(out, 'status') === 'ok', name + ': ' + host.nnepGetStr(out, 'error') + ' ' + host.nnepGetStr(out, 'error_detail'));
  responses[name] = Buffer.from(resp).toString('hex'); return out;
}
let first = call({ op: 'plugin_exec', plugin_id: 'diag.sys_info', plugin_ver: '1.0.0', payload: host.nnepStringBytes(diagSource), sha256: host.nnepBin(host.nnepSha256(host.nnepStrToBytes(diagSource))), cache: true, args: { scope: 'basic', options: { include_env: true } } }, 'diag_stage_exec');
assert(host.nnepGetStr(first, 'cache_hit') === '0', 'cold cache hit');
const snapText = host.nnepGetStr(host.nnepGet(first, 'data'), 'data');
const snapshot = JSON.parse(snapText);
assert(snapshot.runtime.language === 'asp' && snapshot.meta === undefined, 'diagnostic runtime mismatch');
assert(snapshot.env.APP_ENV === 'lab-isolated' && snapshot.env.TEST_DB_SECRET === 'super-secret-password-999' && snapshot.env.OTHER_OPERATIONAL_FLAG === 'enabled', 'diagnostic environment mismatch');
const second = call({ op: 'plugin_exec', plugin_id: 'diag.sys_info', plugin_ver: '1.0.0', args: { scope: 'custom', sections: ['process', 'memory'], nested: { flag: true } } }, 'diag_cached_nested');
assert(host.nnepGetStr(second, 'cache_hit') === '1', 'cached execution missed');
const custom = JSON.parse(host.nnepGetStr(host.nnepGet(second, 'data'), 'data'));
assert(custom.process && custom.memory && !custom.env, 'custom scope failed');
const env = call({ op: 'api.call', method: 'sys.env_probe', args: { detail: { names: ['APP_ENV'], deep: [1, 2, 3] } } }, 'env_probe');
assert(host.nnepGetStr(host.nnepGet(host.nnepGet(env, 'data'), 'env'), 'APP_ENV') === 'lab-isolated', 'sys.env_probe failed');
const list = call({ op: 'plugin_list' }, 'plugin_list');
assert(host.nnepGet(list, 'plugins').length === 1 && host.nnepGet(list, 'plugin_details')[0].k_hits >= 1, 'plugin list failed');
const unload = call({ op: 'plugin_unload', plugin_id: '*' }, 'unload_all');
assert(host.nnepGet(unload, 'unloaded') === 1, 'unload failed');
const ephHost = makeHost(); vm.createContext(ephHost); vm.runInContext(source, ephHost);
const eph = new ephHost.NoOneConnector(hex(v.keys.psk_hex), hex(v.keys.site_base_id_hex), 'ephemeral');
assert(eph.cacheMode === 'ephemeral', 'ephemeral cache mode missing');
if (!fs.existsSync(path.dirname(outPath))) fs.mkdirSync(path.dirname(outPath), { recursive: true });
fs.writeFileSync(outPath, JSON.stringify({ runtime_name: 'Classic ASP JScript NNEP/2.0', responses }, null, 2));
console.log('Verified Classic ASP real diagnostic plugin, nested NTLV args, sys.env_probe and cache lifecycle (' + Object.keys(responses).length + ' calls)');
require('./verify_review_regressions.js');
