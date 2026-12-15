'use strict';

const assert = require('assert');
const fs = require('fs');
const os = require('os');
const path = require('path');
const http = require('http');
const http2 = require('http2');
const net = require('net');
const crypto = require('crypto');
const { NoOneConnector, encodeNTLV, decodeNTLV, packFrame, deriveKeys } = require('../../../connectors/node/NoOneConnector.js');

const psk = Buffer.alloc(32, 0x51);
const base = Buffer.alloc(12, 0x61);
const keys = deriveKeys(psk, base);
const endpointID = Buffer.concat([base, crypto.randomBytes(4)]);
const connector = new NoOneConnector(psk, base, endpointID.subarray(12), { websocketUpgrade: true, http2Trailers: true, chunkedStreaming: true });
const muxPayload = fs.readFileSync(path.join(__dirname, '../../../connectors/node/mux/node_mux_ext.js'));
const stageNonce = Buffer.alloc(12);
stageNonce.writeUInt32BE(Math.floor(Date.now() / 1000), 0);
stageNonce.writeBigUInt64BE(1n, 4);
const stageWire = packFrame(keys, endpointID, 0, 0, stageNonce, crypto.randomBytes(16), 0, encodeNTLV({ op: 'transport_stage', mux_payload: muxPayload, mux_sha256: crypto.createHash('sha256').update(muxPayload).digest() }));
const stageResponse = decodeNTLV((() => {
  const wire = connector.handleInboundFrame(stageWire);
  const end = wire.length - 16;
  const iv = Buffer.alloc(16);
  iv.writeUInt32LE(1, 0);
  wire.copy(iv, 4, 20, 32);
  const cipher = crypto.createDecipheriv('chacha20', keys.e2cEnc, iv);
  return Buffer.concat([cipher.update(wire.subarray(56, end)), cipher.final()]);
})(), true);
assert.strictEqual(stageResponse.status, 'ok', stageResponse.error_detail && stageResponse.error_detail.toString());
assert.strictEqual(stageResponse.stream_staged, true);
const bridge = connector.streamEngine;
let nonceCounter = 100;
let streamSequence = 0;
const streamSalt = crypto.randomBytes(4);

function auth() {
  const nonce = Buffer.alloc(12);
  nonce.writeUInt32BE(Math.floor(Date.now() / 1000), 0);
  nonce.writeBigUInt64BE(BigInt(nonceCounter++), 4);
  return packFrame(keys, endpointID, 1, 0, nonce, crypto.randomBytes(16), 0, encodeNTLV({ ver: 2 })).toString('base64url');
}

function streamFrame(mode, streamID, payload, flags) {
  const nonce = Buffer.alloc(12);
  streamSalt.copy(nonce, 0);
  nonce.writeBigUInt64BE(BigInt(++streamSequence), 4);
  return packFrame(keys, endpointID, mode, flags || 0, nonce, crypto.randomBytes(16), streamID, payload);
}

function maskedMessage(payload, opcode) {
  const mask = Buffer.from([1, 2, 3, 4]);
  const data = Buffer.from(payload);
  for (let i = 0; i < data.length; i++) data[i] ^= mask[i % 4];
  let header;
  if (data.length < 126) header = Buffer.from([0x80 | (opcode || 2), 0x80 | data.length]);
  else {
    header = Buffer.alloc(4);
    header[0] = 0x80 | (opcode || 2);
    header[1] = 0x80 | 126;
    header.writeUInt16BE(data.length, 2);
  }
  return Buffer.concat([header, mask, data]);
}

function parseWebSocketFrames(state, chunk, onFrame) {
  state.buffer = Buffer.concat([state.buffer, chunk]);
  while (state.buffer.length >= 2) {
    const length = state.buffer[1] & 127;
    const offset = length === 126 ? 4 : 2;
    const n = length === 126 && state.buffer.length >= 4 ? state.buffer.readUInt16BE(2) : length;
    if (state.buffer.length < offset + n) return;
    const payload = state.buffer.subarray(offset, offset + n);
    state.buffer = state.buffer.subarray(offset + n);
    onFrame(payload);
  }
}

function unpackResponse(wire) {
  const end = wire.length - 16;
  const expected = crypto.createHmac('sha256', keys.e2cMac).update(wire.subarray(0, end)).digest().subarray(0, 16);
  assert(crypto.timingSafeEqual(wire.subarray(end), expected));
  const iv = Buffer.alloc(16);
  iv.writeUInt32LE(1, 0);
  wire.copy(iv, 4, 20, 32);
  const cipher = crypto.createDecipheriv('chacha20', keys.e2cEnc, iv);
  return { mode: wire[2] & 15, flags: wire[3], streamID: wire.readUInt32BE(48), plain: Buffer.concat([cipher.update(wire.subarray(56, end)), cipher.final()]) };
}

function createReceiver(onFrame, onEnd) {
  let buffer = Buffer.alloc(0);
  return {
    push(chunk) {
      buffer = Buffer.concat([buffer, chunk]);
      for (;;) {
        if (buffer.length < 4) return;
        const n = buffer.readUInt32BE(0);
        assert(n >= 72 && n <= 72 + 1024 * 1024);
        if (buffer.length < 4 + n) return;
        const frame = unpackResponse(buffer.subarray(4, 4 + n));
        buffer = buffer.subarray(4 + n);
        onFrame(frame);
      }
    },
    end() { assert.strictEqual(buffer.length, 0); if (onEnd) onEnd(); },
  };
}

function duplexRequest(op, channel, frames) {
  const value = { op, channel };
  if (frames) value.frames = frames;
  const nonce = Buffer.alloc(12);
  nonce.writeUInt32BE(Math.floor(Date.now() / 1000), 0);
  nonce.writeBigUInt64BE(BigInt(nonceCounter++), 4);
  const traceID = crypto.randomBytes(16);
  const wire = packFrame(keys, endpointID, 0, 0x40, nonce, traceID, 0, encodeNTLV(value));
  return { wire, traceID };
}

function profileResponse(wire) {
  return Buffer.from(JSON.stringify({ code: 0, msg: 'ok', data: wire.toString('base64url') }));
}

function verifyACK(response, request) {
  const header = unpackResponse(response);
  assert.strictEqual(header.mode, 0);
  assert.strictEqual(header.flags, 0x41);
  assert.strictEqual(header.streamID, 0);
  assert(response.subarray(32, 48).equals(request.traceID));
  assert.strictEqual(decodeNTLV(header.plain, true).status, 'ok');
}

function createGRPCReceiver(onFrame, onEnd, grpcWeb, onTrailer) {
  let buffer = Buffer.alloc(0);
  let ended = !grpcWeb;
  return {
    push(chunk) {
      buffer = Buffer.concat([buffer, chunk]);
      for (;;) {
        if (buffer.length < 5) return;
        const flag = buffer[0];
        const n = buffer.readUInt32BE(1);
        if (buffer.length < 5 + n) return;
        const payload = buffer.subarray(5, 5 + n);
        buffer = buffer.subarray(5 + n);
        if (flag === 0x80) {
          assert(grpcWeb);
          assert(payload.toString('ascii').includes('grpc-status: 0'));
          ended = true;
          if (onTrailer) onTrailer();
          if (onEnd) onEnd();
        } else {
          assert.strictEqual(flag, 0);
          onFrame(unpackResponse(payload));
        }
      }
    },
    end() { assert(ended, 'gRPC trailer received'); },
  };
}

async function echoFrames(send, onFrame, expected) {
  streamSequence = 0;
  let resolve;
  let reject;
  const done = new Promise((res, rej) => { resolve = res; reject = rej; });
  const timer = setTimeout(() => reject(new Error('stream echo timed out')), 3000);
  const data = [];
  onFrame((frame) => {
    try {
      assert.strictEqual(frame.streamID, 1);
      if (frame.mode === 3) data.push(frame.plain);
      if (frame.mode === 5) {
        clearTimeout(timer);
        resolve(Buffer.concat(data));
      }
      if (frame.mode === 6) throw new Error(decodeNTLV(frame.plain, true).message);
    } catch (e) { clearTimeout(timer); reject(e); }
  });
  send(streamFrame(2, 1, encodeNTLV({ target: 'echo', args: {} })));
  await send(streamFrame(3, 1, Buffer.from(expected)));
  await send(streamFrame(5, 1, Buffer.alloc(0), 2));
  assert.strictEqual((await done).toString(), expected);
}

async function verifyWebSocket() {
  const server = http.createServer((req, res) => { res.writeHead(404); res.end(); });
  let upgradedSocket;
  server.on('upgrade', (req, socket, head) => {
    upgradedSocket = socket;
    if (!bridge.upgrade(req, socket, head)) socket.destroy();
  });
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  const socket = net.connect(server.address().port, '127.0.0.1');
  const state = { buffer: Buffer.alloc(0) };
  let receiver;
  await new Promise((resolve, reject) => {
    let upgraded = false;
    let frameCallback = () => {};
    socket.on('connect', () => {
      socket.write('GET / HTTP/1.1\r\nHost: localhost\r\nUpgrade: websocket\r\nConnection: keep-alive, Upgrade\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nX-NNEP-Upgrade: ' + auth() + '\r\n\r\n');
    });
    socket.on('data', (chunk) => {
      if (!upgraded) {
        state.buffer = Buffer.concat([state.buffer, chunk]);
        const end = state.buffer.indexOf('\r\n\r\n');
        if (end < 0) return;
        assert(state.buffer.toString('latin1').startsWith('HTTP/1.1 101'));
        upgraded = true;
        state.buffer = state.buffer.subarray(end + 4);
        receiver = { push(chunk) { parseWebSocketFrames(state, chunk, (payload) => frameCallback(unpackResponse(payload))); }, end() {} };
        if (state.buffer.length) receiver.push(state.buffer);
        echoFrames((wire) => socket.write(maskedMessage(wire)), (callback) => { frameCallback = callback; }, 'websocket-echo').then(resolve, reject);
        return;
      }
      receiver.push(chunk);
    });
    socket.on('error', reject);
  });
  socket.destroy();
  if (upgradedSocket) upgradedSocket.destroy();
  await new Promise((resolve) => server.close(resolve));
}

async function verifyHTTPDuplex() {
  const format = { carrier: 'template', encoding: 'base64url', prefix: '{"code":0,"msg":"ok","data":"', suffix: '"}', headers: { 'X-Api-Result': 'accepted' }, status: 200 };
  const server = http.createServer((req, res) => {
    const chunks = [];
    req.on('data', (chunk) => chunks.push(chunk));
    req.on('end', () => {
      try {
        assert.strictEqual(req.method, 'POST');
        assert.strictEqual(req.headers['content-type'], 'application/json');
        for (const name of Object.keys(req.headers)) assert(!name.toLowerCase().startsWith('x-nnep-'));
        const payload = JSON.parse(Buffer.concat(chunks).toString('utf8'));
        const result = bridge.handleDuplexFrame(Buffer.from(payload.data, 'base64url'), req, res, format);
        if (Buffer.isBuffer(result)) {
          res.writeHead(200, { 'Content-Type': 'application/json', 'X-Api-Result': 'accepted' });
          res.end(profileResponse(result));
          return;
        }
        if (result === true) return;
      } catch (_) {}
      if (!res.headersSent) res.writeHead(404);
      res.end();
    });
  });
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  const port = server.address().port;
  const channel = crypto.randomBytes(16).toString('hex');
  const downControl = duplexRequest('duplex_down', channel);
  let frameCallback = () => {};
  let closeCallback = () => {};
  let sseBuffer = Buffer.alloc(0);
  let downResponse;
  const downReady = new Promise((resolve) => { downResponse = resolve; });
  const down = http.request({
    port, host: '127.0.0.1', path: '/api/sync', method: 'POST',
    headers: { 'Content-Type': 'application/json', 'X-Api-Channel': 'sync' },
  }, (res) => {
    assert.strictEqual(res.statusCode, 200);
    assert.strictEqual(res.headers['content-type'], 'text/event-stream');
    assert.strictEqual(res.headers['cache-control'], 'no-store, no-transform');
    assert.strictEqual(res.headers['x-accel-buffering'], 'no');
    assert.strictEqual(res.headers['x-api-result'], 'accepted');
    for (const name of Object.keys(res.headers)) assert(!name.toLowerCase().startsWith('x-nnep-'));
    res.on('data', (chunk) => {
      sseBuffer = Buffer.concat([sseBuffer, chunk]);
      for (;;) {
        const end = sseBuffer.indexOf('\n\n');
        if (end < 0) return;
        const event = sseBuffer.subarray(0, end).toString('utf8');
        sseBuffer = sseBuffer.subarray(end + 2);
        const data = event.split('\n').filter((line) => line.startsWith('data:')).map((line) => line.slice(5).replace(/^ /, '')).join('\n');
        const payload = JSON.parse(data);
        assert.strictEqual(payload.code, 0);
        assert.strictEqual(payload.msg, 'ok');
        frameCallback(unpackResponse(Buffer.from(payload.data, 'base64url')));
      }
    });
    res.on('end', () => closeCallback());
    downResponse();
  });
  down.end(JSON.stringify({ meta: { ts: new Date().toISOString(), reqId: crypto.randomUUID() }, data: downControl.wire.toString('base64url') }));
  await downReady;
  await new Promise((resolve, reject) => {
    closeCallback = resolve;
    down.on('error', reject);
    const pending = [];
    let posting = false;
    let batch = [];
    const post = () => {
      const frames = batch;
      if (!frames.length) return;
      posting = true;
      const control = duplexRequest('duplex_up', channel, frames);
      const callback = pending.splice(0);
      batch = [];
      const req = http.request({
        port, host: '127.0.0.1', path: '/api/sync', method: 'POST',
        headers: { 'Content-Type': 'application/json', 'X-Api-Channel': 'sync' },
      }, (res) => {
        const chunks = [];
        res.on('data', (chunk) => chunks.push(chunk));
        res.on('end', () => {
          try {
            assert.strictEqual(res.statusCode, 200);
            assert.strictEqual(res.headers['content-type'], 'application/json');
            for (const name of Object.keys(res.headers)) assert(!name.toLowerCase().startsWith('x-nnep-'));
            const payload = JSON.parse(Buffer.concat(chunks).toString('utf8'));
            verifyACK(Buffer.from(payload.data, 'base64url'), control);
            posting = false;
            for (const resolveWrite of callback) resolveWrite();
            if (batch.length) post();
          } catch (err) { reject(err); }
        });
      });
      req.on('error', reject);
      req.end(JSON.stringify({ meta: { ts: new Date().toISOString(), reqId: crypto.randomUUID() }, data: control.wire.toString('base64url') }));
    };
    const send = (wire) => {
      batch.push(wire);
      const acknowledged = new Promise((resolveWrite) => pending.push(resolveWrite));
      if (!posting) post();
      return acknowledged;
    };
    echoFrames(send, (callback) => { frameCallback = callback; }, 'http-duplex-echo').then(() => { bridge.muxClose(channel); resolve(); }, reject);
  });
  assert.strictEqual(sseBuffer.length, 0);
  await new Promise((resolve) => server.close(resolve));
}

async function verifyGRPC(grpcWeb) {
  const server = http2.createServer();
  server.on('request', (req, res) => { if (!bridge.handleGRPCStream(req, res)) res.close(0x0d); });
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  const client = http2.connect('http://127.0.0.1:' + server.address().port);
  const req = client.request({ ':method': 'POST', ':path': '/', 'content-type': grpcWeb ? 'application/grpc-web+nnep' : 'application/grpc+nnep', 'x-nnep-upgrade': auth(), te: 'trailers' });
  let frameCallback;
  let closeCallback;
  let responseReady;
  let trailerReady;
  const headersReady = new Promise((resolve) => { responseReady = resolve; });
  const trailersReady = new Promise((resolve) => { trailerReady = resolve; });
  const receiver = createGRPCReceiver((frame) => frameCallback(frame), () => closeCallback(), grpcWeb, () => trailerReady());
  req.on('response', (headers) => { assert.strictEqual(headers[':status'], 200); responseReady(); });
  if (!grpcWeb) req.on('trailers', (headers) => { assert.strictEqual(headers['grpc-status'], '0'); trailerReady(); });
  req.on('data', (chunk) => receiver.push(chunk));
  req.on('end', () => receiver.end());
  await headersReady;
  await new Promise((resolve, reject) => {
    frameCallback = () => {};
    closeCallback = resolve;
    req.on('error', reject);
    echoFrames((wire) => {
      const h = Buffer.alloc(5); h.writeUInt32BE(wire.length, 1);
      req.write(Buffer.concat([h, wire]));
    }, (callback) => { frameCallback = callback; }, grpcWeb ? 'grpc-web-echo' : 'grpc-h2-echo').then(() => {
      const id = Array.from(bridge.sessions.keys()).find((key) => bridge.sessions.get(key).transport instanceof bridge.GRPCTransport);
      bridge.muxClose(id);
      resolve();
    }, reject);
  });
  await trailersReady;
  client.destroy();
  await new Promise((resolve) => server.close(resolve));
}

async function main() {
  await verifyWebSocket();
  await verifyHTTPDuplex();
  await verifyGRPC(false);
  await verifyGRPC(true);
  fs.writeSync(1, JSON.stringify({ websocket_upgrade: true, http_duplex: true, grpc_h2: true, grpc_web: true }) + '\n');
  process.exit(0);
}

const watchdog = setTimeout(() => { console.error('transport verification timed out'); process.exit(1); }, 15000);
watchdog.ref();
main().catch((err) => { console.error(err); process.exit(1); });
