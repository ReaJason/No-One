'use strict';

const assert = require('assert');
const fs = require('fs');
const http = require('http');
const path = require('path');
const crypto = require('crypto');
const { NoOneConnector, encodeNTLV, decodeNTLV, packFrame, unpackFrame, deriveKeys } = require('../../../runtimes/connectors/node/NoOneConnector.js');

const psk = Buffer.alloc(32, 0x63);
const base = Buffer.alloc(12, 0x94);
const keys = deriveKeys(psk, base);
const endpointID = Buffer.concat([base, Buffer.alloc(4)]);
const muxPayload = fs.readFileSync(path.join(__dirname, '../../../runtimes/connectors/node/mux/node_mux_ext.js'));
let nonceCounter = 1;

function request(connector, value, suite) {
  const now = Math.floor(Date.now() / 1000);
  const nonce = Buffer.alloc(12);
  nonce.writeUInt32BE(now, 0);
  nonce.writeBigUInt64BE(BigInt(nonceCounter++), 4);
  const wire = packFrame(keys, endpointID, 0, 0, suite || 1, nonce, crypto.randomBytes(12), encodeNTLV(value));
  const response = connector.handleInboundFrame(wire, now);
  assert(response);
  const unpacked = unpackFrame(keys, response, true, now);
  assert(unpacked);
  assert.strictEqual(unpacked.suite, suite || 1);
  return decodeNTLV(unpacked.plain, true);
}

function stageArgs(payload) {
  return { op: 'transport_stage', mux_payload: payload, mux_sha256: crypto.createHash('sha256').update(payload).digest() };
}

async function main() {
  const connector = new NoOneConnector(psk, base, Buffer.alloc(4));
  const server = http.createServer();
  const business = (req, socket) => socket.end('HTTP/1.1 204 No Content\r\nConnection: close\r\n\r\n');
  server.on('upgrade', business);
  connector.attachServer(server);
  assert.strictEqual(server.listenerCount('upgrade'), 1);

  // Verify all 3 Node cipher suites (0x01 AES-128-GCM, 0x02 AES-128-CTR+HMAC, 0x03 ChaCha20-Poly1305)
  for (const suite of [1, 2, 3]) {
    assert.strictEqual(request(connector, { op: 'ping' }, suite).pong, '1');
  }

  const digest = crypto.createHash('sha256').update(muxPayload).digest();
  for (const value of [
    { op: 'transport_stage' },
    { op: 'transport_stage', mux_payload: Buffer.alloc(0), mux_sha256: digest },
    { op: 'transport_stage', mux_payload: muxPayload },
    { op: 'transport_stage', mux_payload: muxPayload, mux_sha256: Buffer.alloc(31) },
    { op: 'transport_stage', mux_payload: muxPayload, mux_sha256: Buffer.alloc(33) },
    { op: 'transport_stage', mux_payload: muxPayload, mux_sha256: Buffer.alloc(32) },
  ]) {
    assert.strictEqual(request(connector, value).error_code, 'digest_mismatch');
    assert.strictEqual(connector.streamEngine, null);
    assert.strictEqual(server.listenerCount('upgrade'), 1);
  }
  for (const payload of [
    Buffer.from('require("fs")'),
    Buffer.from('require("child_process")'),
    Buffer.from('module.exports={mount(){throw new Error("mount failure")},unmount(){},handleUnaryFrame(){}}'),
    Buffer.from('module.exports={mount(){owner.server.on("upgrade",()=>{});throw new Error("mount failure")},unmount(){},handleUnaryFrame(){}}'),
  ]) {
    const result = request(connector, stageArgs(payload));
    assert.strictEqual(result.error_code, 'stage_failed', result.error_detail && result.error_detail.toString());
    assert.strictEqual(connector.streamEngine, null);
    assert.strictEqual(connector.streamBridge, null);
    assert.strictEqual(connector.sessions.size, 0);
    assert.strictEqual(server.listenerCount('upgrade'), 1);
    assert.strictEqual(server.listeners('upgrade')[0], business);
  }

  // Verify crypto, net, dns are all permitted inside transport_stage sandbox
  const allowedModsPayload = Buffer.from('require("crypto");require("net");require("dns");module.exports={mount(){},unmount(){},handleUnaryFrame(){return null;}}');
  const stageMod = request(connector, stageArgs(allowedModsPayload));
  assert.strictEqual(stageMod.status, 'ok', stageMod.error_detail && stageMod.error_detail.toString());
  assert.strictEqual(stageMod.stream_staged, true);

  // Hot-swap to real node_mux_ext.js (different SHA-256 digest replaces old instance)
  const staged = request(connector, stageArgs(muxPayload));
  assert.strictEqual(staged.status, 'ok', staged.error_detail && staged.error_detail.toString());
  assert.strictEqual(staged.stream_staged, true);
  assert.strictEqual(server.listenerCount('upgrade'), 1);
  assert.notStrictEqual(server.listeners('upgrade')[0], business);

  const lateBusiness = (req, socket) => socket.destroy();
  server.on('upgrade', lateBusiness);
  assert.strictEqual(server.listenerCount('upgrade'), 2);
  assert.strictEqual(request(connector, { op: 'transport_stage' }).error_code, 'digest_mismatch');
  // Idempotent same-digest stage short-circuits without re-mounting
  const engineBefore = connector.streamEngine;
  assert.strictEqual(request(connector, stageArgs(muxPayload)).stream_staged, true);
  assert.strictEqual(connector.streamEngine, engineBefore);

  const transport = { write() {}, close() {} };
  const session = connector.streamEngine.muxOpen('pipe', transport).session;
  const unstaged = request(connector, { op: 'transport_unstage' });
  assert.strictEqual(unstaged.stream_staged, false);
  assert.strictEqual(unstaged.capabilities.stream_staged, false);
  assert.strictEqual(session.closed, true);
  assert.strictEqual(connector.sessions.size, 0);
  assert.strictEqual(server.listenerCount('upgrade'), 2);
  assert.deepStrictEqual(server.listeners('upgrade'), [business, lateBusiness]);
  assert.strictEqual(request(connector, { op: 'transport_unstage' }).stream_staged, false);

  const unsupported = new NoOneConnector(psk, base, Buffer.alloc(4), { memoryResident: false });
  assert.strictEqual(request(unsupported, stageArgs(muxPayload)).error_code, 'capability_unsupported');
  assert.strictEqual(unsupported.streamEngine, null);
  console.log(JSON.stringify({ digest_validation: true, atomic_rollback: true, idempotent_stage: true, hot_swap: true, listener_restore: true, capability_unsupported: true }));
}

main().catch((error) => { console.error(error); process.exitCode = 1; });
