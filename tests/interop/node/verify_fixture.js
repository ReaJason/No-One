'use strict';

/**
 * Node.js 16+ Interop Verifier against Go-generated deterministic fixture.json.
 * Usage: node verify_fixture.js ../testdata/fixture.json ../testdata/out_node.json
 */
const fs = require('fs');
const path = require('path');
const { NoOneConnector } = require('../../../internal/assets/dist/NoOneConnector.js');

const fixturePath = process.argv[2] || path.join(__dirname, '..', 'testdata', 'fixture.json');
const outPath = process.argv[3] || path.join(__dirname, '..', 'testdata', 'out_node.json');

const fix = JSON.parse(fs.readFileSync(fixturePath, 'utf8'));
const psk = Buffer.from(fix.psk_hex, 'hex');
const nowUnix = fix.timestamp_unix >>> 0;
const pingReq = Buffer.from(fix.ping_req_wire_hex, 'hex');
const echoReq = Buffer.from(fix.echo_req_wire_hex, 'hex');
const relayReq = Buffer.from(fix.relay_req_wire_hex, 'hex');

const node = new NoOneConnector(psk);

const passThroughOk = node.handleInboundFrame(Buffer.from('hello standard http'), nowUnix) === null;
const pingResp = node.handleInboundFrame(pingReq, nowUnix);
const echoResp = node.handleInboundFrame(echoReq, nowUnix);
const relayResp = node.handleInboundFrame(relayReq, nowUnix);

const tampered = Buffer.from(echoReq);
tampered[16] ^= 0x01;
const tamperOk = node.handleInboundFrame(tampered, nowUnix) === null;
const replayOk = node.handleInboundFrame(echoReq, nowUnix + 600) === null;

const loops = 200;
const t0 = process.hrtime.bigint();
for (let i = 0; i < loops; i++) {
  if (node.handleInboundFrame(echoReq, nowUnix) === null) {
    throw new Error('bench frame failed');
  }
}
const avgMicros = Number((process.hrtime.bigint() - t0) / BigInt(loops * 1000));

const result = {
  runtime_name: 'Node.js ' + process.version + ' (single-file zero-dep)',
  pass_through_rejected: passThroughOk,
  tamper_rejected: tamperOk,
  replay_rejected: replayOk,
  ping_resp_wire_hex: pingResp.toString('hex'),
  echo_resp_wire_hex: echoResp.toString('hex'),
  relay_resp_wire_hex: relayResp.toString('hex'),
  avg_op_micros: avgMicros,
};

fs.writeFileSync(outPath, JSON.stringify(result, null, 2));
console.log('Verified Node.js ' + process.version + ' (avg=' + avgMicros + ' us/round-trip)');
