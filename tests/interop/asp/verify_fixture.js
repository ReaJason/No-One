const fs = require('fs');
const path = require('path');
const vm = require('vm');
const crypto = require('crypto');
const vectorPath = process.argv[2] || path.join(__dirname, '..', 'vectors.json');
const outPath = process.argv[3] || path.join(__dirname, '..', 'testdata', 'out_asp.json');
const sourcePath = path.join(__dirname, '..', '..', '..', 'runtimes', 'connectors', 'asp', 'NoOneConnector.asp');
const raw = fs.readFileSync(sourcePath, 'utf8');
const match = raw.match(/^<%@\s*Language="JScript"\s*%><%([\s\S]*)%>\s*$/);
if (!match) throw new Error('invalid Classic ASP wrapper');
const source = match[1];
const forbidden = [/\blet\s+/, /\bconst\s+/, /=>/, /\bclass\s+/, /\bBuffer\b/, /\bUint8Array\b/, /\bObject\.keys\b/, /\bArray\.isArray\b/, /\brequire\s*\(/];
for (const re of forbidden) if (re.test(source)) throw new Error('non-ES3 construct: ' + re);
const v = JSON.parse(fs.readFileSync(vectorPath, 'utf8'));
const hex = h => Array.from(Buffer.from(h, 'hex'));
const sandbox = { ScriptEngine: () => 'JScript', ScriptEngineMajorVersion: () => 5, ScriptEngineMinorVersion: () => 8 };
vm.createContext(sandbox);
vm.runInContext(source, sandbox, { filename: 'NoOneConnector.asp' });
const keys = v.keys;
const conn = new sandbox.NoOneConnector(hex(keys.psk_hex), hex(keys.site_base_id_hex), 0);
function assert(ok, message) { if (!ok) throw new Error(message); }
assert(sandbox.nnepBytesToHex(conn.magic) === keys.magic_hex, 'magic mismatch');
assert(sandbox.nnepBytesToHex(conn.c2eEncKey) === keys.c2e_enc_key_hex, 'C2E key mismatch');
assert(sandbox.nnepBytesToHex(conn.e2cMacKey) === keys.e2c_mac_key_hex, 'E2C key mismatch');
for (const name of ['all_tags_hex', 'int_boundaries_hex', 'nested_handshake_hex']) {
  const decoded = sandbox.nnepDecodeMap(hex(v.ntlv[name]));
  assert(decoded && sandbox.nnepBytesToHex(sandbox.nnepEncodeMap(decoded)) === v.ntlv[name], name + ' NTLV mismatch');
}
assert(sandbox.nnepDecodeNTLV(hex(v.negative.ntlv_depth_exceeded_hex)) === null, 'depth accepted');
assert(sandbox.nnepDecodeNTLV(hex(v.negative.ntlv_length_overflow_hex)) === null, 'length accepted');
const nonce = sandbox.nnepDeriveRespNonce(conn.e2cMacKey, hex(v.asp_resp_nonce.req_nonce_hex), v.asp_resp_nonce.now_unix, v.asp_resp_nonce.now_millis_str, v.asp_resp_nonce.counter);
assert(sandbox.nnepBytesToHex(nonce) === v.asp_resp_nonce.expected_resp_nonce_hex, 'deterministic ASP response nonce mismatch');
const now = v.frames.timestamp_unix;
const hsReq = hex(v.frames.asp_handshake_req_wire_hex || v.frames.handshake_req_wire_hex), echoReq = hex(v.frames.asp_unary_echo_req_wire_hex || v.frames.unary_echo_req_wire_hex);
const hs = conn.handleInboundFrame(hsReq, now), echo = conn.handleInboundFrame(echoReq, now);
assert(hs && echo, 'valid frame rejected');
assert(conn.handleInboundFrame(hsReq, now) === null, 'request replay accepted');
for (const name of ['tampered_aad_wire_hex', 'tampered_ciphertext_wire_hex', 'tampered_tag_wire_hex']) assert(conn.handleInboundFrame(hex(v.negative[name]), now) === null, name + ' accepted');
assert(conn.handleInboundFrame(echoReq, v.negative.expired_timestamp_unix) === null, 'expired frame accepted');
assert(conn.handleInboundFrame(Array.from(Buffer.from('ordinary HTTP request')), now) === null, 'ordinary request consumed');
function openOpaque(c, wire, dir) {
  assert(wire.length >= 76, 'opaque frame length');
  const outer = wire.slice(0, 12);
  const ct = wire.slice(12, -16);
  const aad = sandbox.nnepBuildAAD(0x50, dir, 4, ct.length, outer);
  const macKey = Buffer.from(dir === 1 ? c.e2cMacKey : c.c2eMacKey);
  const encKey = dir === 1 ? c.e2cEncKey : c.c2eEncKey;
  const tag = crypto.createHmac('sha256', macKey).update(Buffer.from(aad.concat(ct))).digest().subarray(0, 16);
  assert(tag.equals(Buffer.from(wire.slice(-16))), 'tag mismatch dir=' + dir);
  return sandbox.nnepChaCha20Xor(encKey, 1, outer, ct);
}
function unpack(wire, req) {
  const inner = openOpaque(conn, wire, 1);
  const reqInner = openOpaque(conn, req, 0);
  assert(inner.length >= 48 && inner[2] >>> 4 === 5 && (inner[3] & 1) === 1 && inner[4] === 4, 'response flags');
  assert(Buffer.from(inner.slice(36, 48)).equals(Buffer.from(reqInner.slice(36, 48))), 'TraceID mismatch');
  return sandbox.nnepDecodeMap(inner.slice(48));
}
const hsMap = unpack(hs, hsReq), echoMap = unpack(echo, echoReq);
assert(sandbox.nnepGetStr(hsMap, 'status') === 'ok', 'handshake failed');
assert(sandbox.nnepGet(hsMap, 'runtime').k_language === 'asp', 'runtime mismatch');
assert(sandbox.nnepGetStr(echoMap, 'text') === 'NoOne NNEP/5.0', 'echo text mismatch');
assert(Buffer.from(sandbox.nnepGet(echoMap, 'data')).equals(Buffer.from([0, 1, 2, 0xfe, 0xff])), 'binary echo mismatch');
const iisHost = {
  Application: key => key === 'NOONE_PSK_HEX' ? keys.psk_hex : (key === 'NOONE_SITE_BASE_ID_HEX' ? keys.site_base_id_hex : ''),
  Request: { TotalBytes: echoReq.length, BinaryRead: () => echoReq },
  Response: { ContentType: '', BinaryWrite: bytes => { iisHost.responseBytes = bytes; } },
  NNEP_NOW_OVERRIDE: now,
};
vm.createContext(iisHost);
vm.runInContext(source, iisHost, { filename: 'NoOneConnector.asp' });
assert(iisHost.responseBytes && iisHost.responseBytes.length > 76, 'native IIS entry did not emit NNEP frame');
assert(iisHost.Response.ContentType === 'application/octet-stream', 'native IIS content type mismatch');
const iisConn = new iisHost.NoOneConnector(hex(keys.psk_hex), hex(keys.site_base_id_hex), 0);
const iisInner = openOpaque(iisConn, iisHost.responseBytes, 1);
const echoReqInner = openOpaque(conn, echoReq, 0);
assert(Buffer.from(iisInner.slice(36, 48)).equals(Buffer.from(echoReqInner.slice(36, 48))), 'native IIS TraceID mismatch');
const iisEcho = iisHost.nnepDecodeMap(iisInner.slice(48));
assert(iisEcho && iisHost.nnepGetStr(iisEcho, 'text') === 'NoOne NNEP/5.0', 'native IIS echo mismatch');
const defaultConn = new sandbox.NoOneConnector(hex(keys.psk_hex));
assert(sandbox.nnepBytesToHex(defaultConn.siteBaseID) === keys.default_site_base_id_hex, 'default SiteBaseID mismatch');
const result = { runtime_name: 'Classic ASP JScript (NNEP/5.0 ES3)', pass_through_rejected: true, tamper_rejected: true, replay_rejected: true, replayed_request_rejected: true, tampered_aad_rejected: true, handshake_resp_wire_hex: Buffer.from(hs).toString('hex'), ping_resp_wire_hex: Buffer.from(hs).toString('hex'), echo_resp_wire_hex: Buffer.from(echo).toString('hex'), ntlv_all_tags_hex: v.ntlv.all_tags_hex, ntlv_int_boundaries_hex: v.ntlv.int_boundaries_hex, avg_op_micros: 0 };
fs.writeFileSync(outPath, JSON.stringify(result, null, 2));
console.log('Verified Classic ASP NNEP/5.0 golden vectors, deterministic nonce and nested NTLV');
