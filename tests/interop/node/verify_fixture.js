'use strict';

const fs = require('fs');
const path = require('path');
const { NoOneConnector, encodeNTLV, decodeNTLV } = require(path.join(__dirname, '..', '..', '..', 'runtimes', 'connectors', 'node', 'NoOneConnector.js'));

const fixturePath = process.argv[2] || path.join(__dirname, '..', 'testdata', 'vectors.json');
const outPath = process.argv[3] || path.join(__dirname, '..', 'testdata', 'out_node.json');
const fix = JSON.parse(fs.readFileSync(fixturePath, 'utf8'));
const psk = Buffer.from(fix.keys.psk_hex, 'hex');
const base = Buffer.from(fix.keys.site_base_id_hex, 'hex');
const worker = Buffer.from(fix.keys.worker_sub_id_hex, 'hex');
const now = fix.frames.timestamp_unix;
const connector = new NoOneConnector(psk, base, worker);

for (const [name, expected] of Object.entries(fix.ntlv)) {
  const raw = Buffer.from(expected, 'hex');
  const value = decodeNTLV(raw, true);
  if (!value || !encodeNTLV(value).equals(raw)) throw new Error('NTLV vector mismatch: ' + name);
}
const all = decodeNTLV(Buffer.from(fix.ntlv.all_tags_hex, 'hex'), true);
if (all.i64 !== 9007199254740991n || all.map.nested_n !== -9007199254740991n || !Buffer.isBuffer(all.bin)) throw new Error('NTLV scalar mismatch');
const intBounds = decodeNTLV(Buffer.from(fix.ntlv.int_boundaries_hex, 'hex'), true);
if (decodeNTLV(Buffer.from(fix.negative.ntlv_depth_exceeded_hex, 'hex'), true) !== null) throw new Error('accepted excessive NTLV depth');
if (decodeNTLV(Buffer.from(fix.negative.ntlv_length_overflow_hex, 'hex'), true) !== null) throw new Error('accepted NTLV length overflow');

const hsReq = Buffer.from(fix.frames.handshake_req_wire_hex, 'hex');
const echoReq = Buffer.from(fix.frames.unary_echo_req_wire_hex, 'hex');
const hsResp = connector.handleInboundFrame(hsReq, now);
if (!Buffer.isBuffer(hsResp)) throw new Error('handshake rejected');
const echoResp = connector.handleInboundFrame(echoReq, now);
if (!Buffer.isBuffer(echoResp)) throw new Error('echo rejected');
if (connector.handleInboundFrame(echoReq, now) !== null) throw new Error('replay accepted');
for (const key of ['tampered_aad_wire_hex', 'tampered_ciphertext_wire_hex', 'tampered_tag_wire_hex']) {
  if (connector.handleInboundFrame(Buffer.from(fix.negative[key], 'hex'), now) !== null) throw new Error('tamper accepted: ' + key);
}
if (connector.handleInboundFrame(hsReq, fix.negative.expired_timestamp_unix) !== null) throw new Error('expired frame accepted');
if (connector.handleInboundFrame(Buffer.from('ordinary HTTP request', 'utf8'), now) !== null) throw new Error('ordinary request consumed');

const result = {
  runtime_name: 'Node.js ' + process.version + ' NNEP/5.0',
  protocol_version: 5,
  ntlv_vectors_verified: Object.keys(fix.ntlv).length,
  negative_vectors_verified: 5,
  handshake_verified: true,
  pass_through_rejected: true,
  tamper_rejected: true,
  replay_rejected: true,
  handshake_resp_wire_hex: hsResp.toString('hex'),
  echo_resp_wire_hex: echoResp.toString('hex'),
  ntlv_all_tags_hex: encodeNTLV(all).toString('hex'),
  ntlv_int_boundaries_hex: encodeNTLV(intBounds).toString('hex'),
  avg_op_micros: 0,
};
fs.writeFileSync(outPath, JSON.stringify(result, null, 2));
console.log(JSON.stringify(result));
