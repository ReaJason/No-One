'use strict';

const assert = require('assert');
const crypto = require('crypto');
const fs = require('fs');
const os = require('os');
const path = require('path');
const { NoOneConnector, encodeNTLV, decodeNTLV, packFrame, deriveKeys } = require('../../../connectors/node/NoOneConnector.js');

const temp = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-node-stream-'));
const psk = Buffer.alloc(32, 0x72);
const base = Buffer.alloc(12, 0x32);
const keys = deriveKeys(psk, base);
const endpointID = Buffer.concat([base, Buffer.alloc(4)]);
const connector = new NoOneConnector(psk, base, Buffer.alloc(4), { allowedRoots: [temp] });
let nonceCounter = 0;

function decodeResponse(wire) {
  const end = wire.length - 16;
  const iv = Buffer.alloc(16);
  iv.writeUInt32LE(1, 0);
  wire.copy(iv, 4, 20, 32);
  const cipher = crypto.createDecipheriv('chacha20', keys.e2cEnc, iv);
  return decodeNTLV(Buffer.concat([cipher.update(wire.subarray(56, end)), cipher.final()]), true);
}

async function request(req) {
  const nonce = Buffer.alloc(12);
  nonce.writeUInt32BE(Math.floor(Date.now() / 1000), 0);
  nonce.writeBigUInt64BE(BigInt(++nonceCounter), 4);
  const wire = packFrame(keys, endpointID, 0, 0, nonce, crypto.randomBytes(16), 0, encodeNTLV(req));
  const response = decodeResponse(await connector.handleInboundFrameAsync(wire));
  assert.strictEqual(response.status, 'ok', response.error_detail && response.error_detail.toString());
  return response;
}

class Peer {
  constructor(session) {
    this.session = session;
    this.sequence = 0;
    this.salt = crypto.randomBytes(4);
    this.incoming = [];
    this.waiters = new Set();
    this.streams = new Map();
    session.transport.onFrame = null;
    session.transport.write = (wire) => {
      const frame = { mode: wire[2] & 15, flags: wire[3], id: wire.readUInt32BE(48), plain: this.decrypt(wire) };
      this.incoming.push(frame);
      for (const resolve of this.waiters) resolve();
      this.waiters.clear();
    };
  }

  decrypt(wire) {
    const end = wire.length - 16;
    const iv = Buffer.alloc(16);
    iv.writeUInt32LE(1, 0);
    wire.copy(iv, 4, 20, 32);
    const cipher = crypto.createDecipheriv('chacha20', keys.e2cEnc, iv);
    return Buffer.concat([cipher.update(wire.subarray(56, end)), cipher.final()]);
  }

  send(mode, id, payload, flags) {
    const nonce = Buffer.alloc(12);
    this.salt.copy(nonce, 0);
    nonce.writeBigUInt64BE(BigInt(++this.sequence), 4);
    assert(this.session.feed(packFrame(keys, endpointID, mode, flags || 0, nonce, crypto.randomBytes(16), id, payload)));
  }

  open(id, target, args) {
    this.streams.set(id, { data: [], done: false, reset: null });
    this.send(2, id, encodeNTLV({ target, args }));
  }

  data(id, data, fin) {
    for (let offset = 0; offset < data.length; offset += 64 * 1024) {
      this.send(3, id, data.subarray(offset, Math.min(offset + 64 * 1024, data.length)));
    }
    if (fin) this.send(3, id, Buffer.alloc(0), 2);
  }
  close(id) { this.send(5, id, Buffer.alloc(0), 2); }

  async read(id) {
    const state = this.streams.get(id);
    for (;;) {
      const index = this.incoming.findIndex((frame) => frame.id === id);
      if (index >= 0) {
        const frame = this.incoming.splice(index, 1)[0];
        if (frame.mode === 3) {
          state.data.push(frame.plain);
          const credit = Buffer.alloc(4); credit.writeUInt32BE(frame.plain.length, 0);
          this.send(4, id, credit);
        } else if (frame.mode === 5) {
          state.done = true;
          return Buffer.concat(state.data);
        } else if (frame.mode === 6) {
          const detail = decodeNTLV(frame.plain, true);
          throw new Error(detail.message || detail.code);
        }
        continue;
      }
      if (state.done) return Buffer.concat(state.data);
      await new Promise((resolve) => this.waiters.add(resolve));
    }
  }
}

async function main() {
  const file = path.join(temp, 'download.bin');
  const content = crypto.randomBytes(800 * 1024);
  fs.writeFileSync(file, content);
  const fsPayload = fs.readFileSync(path.join(__dirname, '../../../plugins/fs_manager/node/fs_manager.js'));
  const cmdPayload = fs.readFileSync(path.join(__dirname, '../../../plugins/cmd_exec/node/cmd_exec.js'));
  await request({ op: 'plugin_load', plugin_id: 'fs.manager', plugin_ver: '2.0.0', payload: fsPayload, sha256: crypto.createHash('sha256').update(fsPayload).digest() });
  await request({ op: 'plugin_load', plugin_id: 'cmd.exec', plugin_ver: '2.0.0', payload: cmdPayload, sha256: crypto.createHash('sha256').update(cmdPayload).digest() });

  const muxPayload = fs.readFileSync(path.join(__dirname, '../../../connectors/node/mux/node_mux_ext.js'));
  const stage = await request({ op: 'transport_stage', mux_payload: muxPayload, mux_sha256: crypto.createHash('sha256').update(muxPayload).digest() });
  assert.strictEqual(stage.stream_staged, true);
  const session = connector.streamEngine.muxOpen('integration', { write() {}, close() {} }).session;
  const peer = new Peer(session);
  peer.open(1, 'fs.download', { path: file, allowed_roots: temp });
  assert((await peer.read(1)).equals(content), 'download crosses flow-control windows');
  peer.close(1);

  const upload = path.join(temp, 'upload.bin');
  const uploadData = crypto.randomBytes(330 * 1024);
  peer.open(3, 'fs.upload', { path: upload, allowed_roots: temp, sha256: crypto.createHash('sha256').update(uploadData).digest('hex') });
  peer.data(3, uploadData.subarray(0, 64 * 1024));
  await new Promise((resolve) => setTimeout(resolve, 30));
  peer.data(3, uploadData.subarray(64 * 1024, 192 * 1024));
  await new Promise((resolve) => setTimeout(resolve, 30));
  peer.data(3, uploadData.subarray(192 * 1024), true);
  await peer.read(3);
  assert(fs.readFileSync(upload).equals(uploadData), 'delayed upload preserves all bytes');
  assert.strictEqual(fs.readdirSync(temp).filter((name) => name.endsWith('.part')).length, 0);

  peer.open(5, 'cmd.exec', { cmd: "printf 'stdout-data'; printf 'stderr-data' >&2", cwd: temp, shell: 'sh' });
  peer.close(5);
  const commandOutput = (await peer.read(5)).toString();
  assert(commandOutput.includes('stdout-data'));
  assert(commandOutput.includes('stderr-data'));

  const timeoutStart = Date.now();
  peer.open(13, 'cmd.exec', { cmd: 'sleep 5', cwd: temp, shell: 'sh', timeout_ms: 500 });
  peer.close(13);
  await peer.read(13);
  const timeoutElapsed = Date.now() - timeoutStart;
  assert(timeoutElapsed >= 400 && timeoutElapsed < 3000, 'stream timeout kills the real child process, elapsed=' + timeoutElapsed);

  peer.open(9, 'cmd.exec', { cmd: "printf 'finished'", cwd: temp, shell: 'sh' });
  await new Promise((resolve) => setTimeout(resolve, 100));
  peer.close(9);
  assert.strictEqual((await peer.read(9)).toString(), 'finished', 'child exit does not deadlock input shutdown');

  peer.open(15, 'cmd.exec', { cmd: "printf 'exit-without-client-close'", cwd: temp, shell: 'sh' });
  assert.strictEqual((await peer.read(15)).toString(), 'exit-without-client-close', 'child exit releases a pending input read');

  peer.open(17, 'cmd.exec', { cmd: 'cat', cwd: temp, shell: 'sh' });
  peer.data(17, Buffer.from('stdin-data'), true);
  assert.strictEqual((await peer.read(17)).toString(), 'stdin-data', 'client half-close forwards stdin through process exit');

  peer.open(11, 'echo', {});
  const echoData = crypto.randomBytes(700 * 1024);
  peer.data(11, echoData, true);
  assert((await peer.read(11)).equals(echoData), 'echo replenishes receive windows beyond 256 KiB');

  let dispatchCount = 0;
  const unaryDispatch = connector.dispatch;
  connector.dispatch = () => { dispatchCount++; return { status: 'ok' }; };
  const keepaliveNonce = Buffer.alloc(12);
  keepaliveNonce.writeUInt32BE(Math.floor(Date.now() / 1000), 0);
  crypto.randomBytes(8).copy(keepaliveNonce, 4);
  const keepaliveTrace = crypto.randomBytes(16);
  const keepaliveWire = packFrame(keys, endpointID, 7, 0, keepaliveNonce, keepaliveTrace, 0, Buffer.alloc(0));
  const keepaliveResponse = connector.handleInboundFrame(keepaliveWire, Math.floor(Date.now() / 1000));
  assert(keepaliveResponse && keepaliveResponse.length === 72, 'unary keepalive has an empty response, length=' + (keepaliveResponse && keepaliveResponse.length));
  assert.strictEqual(keepaliveResponse[2] & 15, 7);
  assert.strictEqual(keepaliveResponse[3] & 1, 1);
  assert(keepaliveResponse.subarray(32, 48).equals(keepaliveTrace));
  assert.strictEqual(dispatchCount, 0, 'empty keepalive bypasses dispatch');
  const muxKeepaliveNonce = Buffer.alloc(12);
  muxKeepaliveNonce.writeUInt32BE(Math.floor(Date.now() / 1000), 0);
  crypto.randomBytes(8).copy(muxKeepaliveNonce, 4);
  const muxKeepaliveTrace = crypto.randomBytes(16);
  assert(session.feed(packFrame(keys, endpointID, 7, 0, muxKeepaliveNonce, muxKeepaliveTrace, 0, Buffer.alloc(0)), Math.floor(Date.now() / 1000)));
  const muxKeepaliveResponse = peer.incoming.find((frame) => frame.mode === 7);
  assert(muxKeepaliveResponse, 'mux keepalive has a response');
  assert(muxKeepaliveResponse.plain.length === 0);
  assert.strictEqual(dispatchCount, 0, 'mux keepalive bypasses dispatch');

  const logFile = path.join(temp, 'tail.log');
  fs.writeFileSync(logFile, 'first-line\n');
  peer.open(7, 'log.tail', { path: logFile, allowed_roots: temp, idle_ms: 200 });
  await new Promise((resolve) => setTimeout(resolve, 30));
  fs.appendFileSync(logFile, 'second-line\n');
  assert.strictEqual((await peer.read(7)).toString(), 'first-line\nsecond-line\n');

  const asyncPayload = Buffer.from("module.exports.exec = async (args) => { await new Promise((resolve) => setTimeout(resolve, 10)); return {value: __requestContext.getStore().request.args.value}; };");
  const asyncResult = await request({ op: 'plugin_exec', plugin_id: 'async.fixture', plugin_ver: '1', payload: asyncPayload, args: { value: 'async-ok' } });
  assert.strictEqual(asyncResult.data.value, 'async-ok');

  // Verify async plugin_exec also resolves cleanly over MuxSession.feed (streamID=0).
  const muxAsyncNonce = Buffer.alloc(12);
  muxAsyncNonce.writeUInt32BE(Math.floor(Date.now() / 1000), 0);
  crypto.randomBytes(8).copy(muxAsyncNonce, 4);
  const muxAsyncTrace = crypto.randomBytes(16);
  assert(session.feed(packFrame(keys, endpointID, 0, 0, muxAsyncNonce, muxAsyncTrace, 0, encodeNTLV({
    op: 'plugin_exec', plugin_id: 'async.mux.fixture', plugin_ver: '1', payload: asyncPayload, args: { value: 'mux-async-ok' },
  })), Math.floor(Date.now() / 1000)));
  const muxAsyncDeadline = Date.now() + 3000;
  let muxAsyncFrame = null;
  while (!muxAsyncFrame && Date.now() < muxAsyncDeadline) {
    const idx = peer.incoming.findIndex((f) => f.id === 0 && f.mode === 0);
    if (idx >= 0) {
      muxAsyncFrame = peer.incoming.splice(idx, 1)[0];
      break;
    }
    await new Promise((resolve) => setTimeout(resolve, 10));
  }
  assert(muxAsyncFrame, 'mux async plugin_exec returned a response frame');
  const muxAsyncDecoded = decodeNTLV(muxAsyncFrame.plain, true);
  assert.strictEqual(muxAsyncDecoded.status, 'ok', 'mux async plugin_exec should succeed: ' + JSON.stringify(muxAsyncDecoded));
  assert.strictEqual(muxAsyncDecoded.data.value, 'mux-async-ok');

  connector.streamEngine.muxClose(session.id);
  connector.dispatch = unaryDispatch;
  const unstage = await request({ op: 'transport_unstage' });
  assert.strictEqual(unstage.stream_staged, false);
  assert.strictEqual(unstage.capabilities.stream_staged, false);
  assert.strictEqual(connector.streamEngine, null);
  assert.strictEqual(connector.streamBridge, null);
  fs.writeSync(1, JSON.stringify({ file_download: content.length, file_upload: uploadData.length, command_stream: true, log_tail: true, async_plugin: true }) + '\n');
}

main().then(() => {
  fs.rmSync(temp, { recursive: true, force: true });
  process.exit(0);
}, (err) => {
  console.error(err);
  fs.rmSync(temp, { recursive: true, force: true });
  process.exit(1);
});

setTimeout(() => { console.error('stream fixture timed out'); process.exit(1); }, 10000).ref();
