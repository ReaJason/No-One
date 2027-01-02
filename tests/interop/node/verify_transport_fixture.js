'use strict';

const assert = require('assert');
const fs = require('fs');
const path = require('path');
const http = require('http');
const http2 = require('http2');
const net = require('net');
const crypto = require('crypto');
const zlib = require('zlib');
const { NoOneConnector, encodeNTLV, decodeNTLV, packFrame, unpackFrame, deriveKeys, deriveSessionKeys, deriveDuplexInitLenMask, buildImplicitAAD, sealAEAD, openAEAD } = require('../../../runtimes/connectors/node/NoOneConnector.js');

const psk = Buffer.alloc(32, 0x51);
const base = Buffer.alloc(12, 0x61);
const keys = deriveKeys(psk, base);
const endpointID = Buffer.concat([base, crypto.randomBytes(4)]);
const connector = new NoOneConnector(psk, base, endpointID.subarray(12), { websocketUpgrade: true, http2Trailers: true, chunkedStreaming: true });
const muxPayload = fs.readFileSync(path.join(__dirname, '../../../runtimes/connectors/node/mux/node_mux_ext.js'));

const now = () => Math.floor(Date.now() / 1000);
let nonceCounter = 1;

function nextNonce() {
  const n = Buffer.alloc(12);
  n.writeUInt32BE(now(), 0);
  n.writeBigUInt64BE(BigInt(nonceCounter++), 4);
  return n;
}

function seqNonce(iv, seq) {
  const out = Buffer.from(iv);
  const hi = Number((seq >> 32n) & 0xffffffffn) >>> 0;
  const lo = Number(seq & 0xffffffffn) >>> 0;
  out[4] ^= (hi >>> 24) & 0xff; out[5] ^= (hi >>> 16) & 0xff; out[6] ^= (hi >>> 8) & 0xff; out[7] ^= hi & 0xff;
  out[8] ^= (lo >>> 24) & 0xff; out[9] ^= (lo >>> 16) & 0xff; out[10] ^= (lo >>> 8) & 0xff; out[11] ^= lo & 0xff;
  return out;
}

const stageWire = packFrame(keys, endpointID, 0, 0, 1, nextNonce(), crypto.randomBytes(12), encodeNTLV({ op: 'transport_stage', mux_payload: muxPayload, mux_sha256: crypto.createHash('sha256').update(muxPayload).digest() }));
const stageResp = decodeNTLV(unpackFrame(keys, connector.handleInboundFrame(stageWire, now()), true, now()).plain, true);
assert.strictEqual(stageResp.status, 'ok');
assert.strictEqual(stageResp.stream_staged, true);
const bridge = connector.streamEngine;

function auth() {
  return packFrame(keys, endpointID, 1, 0, 1, nextNonce(), crypto.randomBytes(12), encodeNTLV({ ver: 5 })).toString('base64url');
}

function headerMask(suite, hdrKey, hdrIV, seq) {
  const nonce = seqNonce(hdrIV, seq);
  if (suite === 1 || suite === 2) {
    const blk = Buffer.alloc(16);
    nonce.copy(blk, 0, 0, 12);
    blk.writeUInt32BE(1, 12);
    const c = crypto.createCipheriv('aes-128-ecb', hdrKey.subarray(0, 16), null);
    c.setAutoPadding(false);
    return Buffer.concat([c.update(blk), c.final()]).subarray(0, 9);
  }
  const iv = Buffer.alloc(16);
  iv.writeUInt32LE(1, 0);
  nonce.copy(iv, 4, 0, 12);
  const c = crypto.createCipheriv('chacha20', hdrKey.subarray(0, 32), iv);
  return Buffer.concat([c.update(Buffer.alloc(9)), c.final()]);
}

function packDuplexUplink(channelToken, batchSeq, frames) {
  const body = Buffer.concat(frames);
  const upNonce = crypto.randomBytes(12);
  const plain = Buffer.alloc(24);
  channelToken.copy(plain, 0, 0, 16);
  plain.writeBigUInt64BE(batchSeq, 16);
  const aad = buildImplicitAAD(0x51, 0, 1, body.length, upNonce);
  const { ct, tag } = sealAEAD(1, keys.c2eEnc, keys.c2eMac, upNonce, aad, plain, false);
  return Buffer.concat([upNonce, ct, tag, body]);
}

function encodeGenericOpen(target, args) {
  const tb = Buffer.from(target, 'utf8');
  const ab = args ? encodeNTLV(args) : Buffer.alloc(0);
  return Buffer.concat([Buffer.from([0x00, tb.length]), tb, ab]);
}

function makeStatefulCodec(clientSalt, serverSalt, suite) {
  const sk = deriveSessionKeys(keys.prk, clientSalt, serverSalt, suite);
  let sendSeq = 0n, recvSeq = 0n;
  return {
    pack(mode, streamID, payload, flags) {
      const plain = payload || Buffer.alloc(0);
      const hdr = Buffer.alloc(9);
      hdr[0] = ((mode & 15) << 4) | ((flags || 0) & 15);
      hdr.writeUInt32BE(streamID >>> 0, 1);
      hdr.writeUInt32BE(plain.length >>> 0, 5);
      const seq = sendSeq++;
      const mask = headerMask(sk.suite, sk.c2eHdr, sk.c2eHdrIV, seq);
      for (let i = 0; i < 9; i++) hdr[i] ^= mask[i];
      const { ct, tag } = sealAEAD(sk.suite, sk.c2eEnc, sk.c2eMac, seqNonce(sk.c2eIV, seq), hdr, plain, true);
      return Buffer.concat([hdr, ct, tag]);
    },
    peekLen(masked9) {
      const mask = headerMask(sk.suite, sk.e2cHdr, sk.e2cHdrIV, recvSeq);
      const plainHdr = Buffer.alloc(9);
      for (let i = 0; i < 9; i++) plainHdr[i] = masked9[i] ^ mask[i];
      return plainHdr.readUInt32BE(5);
    },
    unpack(wire) {
      const seq = recvSeq++;
      const mask = headerMask(sk.suite, sk.e2cHdr, sk.e2cHdrIV, seq);
      const plainHdr = Buffer.alloc(9);
      for (let i = 0; i < 9; i++) plainHdr[i] = wire[i] ^ mask[i];
      const mode = plainHdr[0] >>> 4, flags = plainHdr[0] & 15, streamID = plainHdr.readUInt32BE(1), plen = plainHdr.readUInt32BE(5);
      assert.strictEqual(wire.length, 25 + plen);
      let plain = openAEAD(sk.suite, sk.e2cEnc, sk.e2cMac, seqNonce(sk.e2cIV, seq), wire.subarray(0, 9), wire.subarray(9, 9 + plen), wire.subarray(9 + plen), true);
      assert(plain !== null, 'valid stateful frame');
      if ((flags & 8) !== 0 && plain.length > 0) plain = zlib.gunzipSync(plain);
      return { mode, flags, streamID, plain };
    },
  };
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

async function runSessionEcho(sendRaw, setRawHandler, expected) {
  let codec = null;
  let handshakeResolve;
  const handshakeDone = new Promise((r) => { handshakeResolve = r; });
  let echoResolve, echoReject;
  const echoDone = new Promise((res, rej) => { echoResolve = res; echoReject = rej; });
  const timer = setTimeout(() => echoReject(new Error('stream echo timed out')), 4000);
  const data = [];
  const clientSalt = crypto.randomBytes(16);

  setRawHandler((wire) => {
    try {
      if (!codec) {
        const hs = unpackFrame(keys, wire, true, now());
        assert(hs && hs.mode === 1);
        const hsMap = decodeNTLV(hs.plain, true);
        assert.strictEqual(hsMap.status, 'ok');
        codec = makeStatefulCodec(clientSalt, hsMap.server_salt, hsMap.suite);
        handshakeResolve();
        return;
      }
      for (let off = 0; off < wire.length; ) {
        const plen = codec.peekLen(wire.subarray(off, off + 9));
        const frame = codec.unpack(wire.subarray(off, off + 25 + plen));
        off += 25 + plen;
        if (frame.streamID !== 1) continue;
        if (frame.mode === 3) data.push(frame.plain);
        if (frame.mode === 5) { clearTimeout(timer); echoResolve(Buffer.concat(data)); }
        if (frame.mode === 6) throw new Error('reset ' + frame.plain.readUInt16BE(0));
      }
    } catch (e) { clearTimeout(timer); echoReject(e); }
  });

  const openWire = packFrame(keys, endpointID, 1, 0, 1, nextNonce(), crypto.randomBytes(12), encodeNTLV({ op: 'session_open', suites: Buffer.from([1, 3, 2]), client_salt: clientSalt }));
  await sendRaw(openWire);
  await handshakeDone;
  await sendRaw(codec.pack(2, 1, encodeGenericOpen('echo', {})));
  await sendRaw(codec.pack(3, 1, Buffer.from(expected)));
  await sendRaw(codec.pack(5, 1, Buffer.alloc(0), 2));
  assert.strictEqual((await echoDone).toString(), expected);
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
  await new Promise((resolve, reject) => {
    let upgraded = false;
    let rawHandler = () => {};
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
        if (state.buffer.length) parseWebSocketFrames(state, Buffer.alloc(0), (p) => rawHandler(p));
        runSessionEcho((wire) => socket.write(maskedMessage(wire)), (cb) => { rawHandler = cb; }, 'websocket-nnep4-echo').then(resolve, reject);
        return;
      }
      parseWebSocketFrames(state, chunk, (p) => rawHandler(p));
    });
    socket.on('error', reject);
  });
  socket.destroy();
  if (upgradedSocket) upgradedSocket.destroy();
  await new Promise((resolve) => server.close(resolve));
}

async function verifyHTTPDuplex(rawBinary) {
  const format = rawBinary
    ? { carrier: 'raw_body', encoding: 'raw', headers: { 'X-Api-Result': 'accepted' }, status: 200 }
    : { carrier: 'template', encoding: 'base64url', prefix: '{"code":0,"msg":"ok","data":"', suffix: '"}', headers: { 'X-Api-Result': 'accepted' }, status: 200 };
  const server = http.createServer((req, res) => {
    const chunks = [];
    req.on('data', (chunk) => chunks.push(chunk));
    req.on('end', () => {
      try {
        const body = Buffer.concat(chunks);
        const wire = rawBinary ? body : Buffer.from(JSON.parse(body.toString('utf8')).data, 'base64url');
        const result = bridge.handleDuplexFrame(wire, req, res, format);
        if (result === true) return;
      } catch (_) {}
      if (!res.headersSent) res.writeHead(404);
      res.end();
    });
  });
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  const port = server.address().port;

  const channelToken = crypto.randomBytes(16);
  const channelHex = channelToken.toString('hex');
  const clientSalt = crypto.randomBytes(16);
  const openWire = packFrame(keys, endpointID, 0, 0x40, 1, nextNonce(), crypto.randomBytes(12), encodeNTLV({
    op: 'duplex_open', channel: channelHex, suites: Buffer.from([1, 3, 2]), client_salt: clientSalt, raw_binary: rawBinary,
  }));

  let codec = null;
  let initLen = -1;
  let openResolve, echoResolve, echoReject;
  const openReady = new Promise((r) => { openResolve = r; });
  const echoDone = new Promise((res, rej) => { echoResolve = res; echoReject = rej; });
  const data = [];
  let rxBuf = Buffer.alloc(0);

  const onDownFrame = (wire) => {
    if (!codec) {
      const hs = unpackFrame(keys, wire, true, now());
      assert(hs && hs.mode === 1);
      const hsMap = decodeNTLV(hs.plain, true);
      assert.strictEqual(hsMap.status, 'ok');
      codec = makeStatefulCodec(clientSalt, hsMap.server_salt, hsMap.suite);
      openResolve();
      return;
    }
    const f = codec.unpack(wire);
    if (f.streamID === 1 && f.mode === 3) data.push(f.plain);
    if (f.streamID === 1 && f.mode === 5) echoResolve(Buffer.concat(data));
    if (f.streamID === 1 && f.mode === 6) echoReject(new Error('reset'));
  };

  const down = http.request({ port, host: '127.0.0.1', path: '/api/sync', method: 'POST', headers: { 'Content-Type': rawBinary ? 'application/octet-stream' : 'application/json' } }, (res) => {
    assert.strictEqual(res.statusCode, 200);
    assert.strictEqual(res.headers['content-type'], rawBinary ? 'application/octet-stream' : 'text/event-stream');
    assert.strictEqual(res.headers['x-api-result'], 'accepted');
    res.on('data', (chunk) => {
      rxBuf = Buffer.concat([rxBuf, chunk]);
      if (rawBinary) {
        for (;;) {
          if (!codec) {
            if (initLen < 0) {
              if (rxBuf.length < 4) return;
              const mask = deriveDuplexInitLenMask(keys.prk, clientSalt);
              const plainLen = Buffer.alloc(4);
              for (let i = 0; i < 4; i++) plainLen[i] = rxBuf[i] ^ mask[i];
              initLen = plainLen.readUInt32BE(0);
              rxBuf = rxBuf.subarray(4);
            }
            if (rxBuf.length < initLen) return;
            const frame = rxBuf.subarray(0, initLen);
            rxBuf = rxBuf.subarray(initLen);
            onDownFrame(frame);
          } else {
            if (rxBuf.length < 9) return;
            const n = codec.peekLen(rxBuf.subarray(0, 9));
            if (rxBuf.length < 25 + n) return;
            const frame = rxBuf.subarray(0, 25 + n);
            rxBuf = rxBuf.subarray(25 + n);
            onDownFrame(frame);
          }
        }
      } else {
        for (;;) {
          const end = rxBuf.indexOf('\n\n');
          if (end < 0) return;
          const ev = rxBuf.subarray(0, end).toString('utf8');
          rxBuf = rxBuf.subarray(end + 2);
          const payload = JSON.parse(ev.split('\n').filter((l) => l.startsWith('data:')).map((l) => l.slice(5).replace(/^ /, '')).join('\n'));
          onDownFrame(Buffer.from(payload.data, 'base64url'));
        }
      }
    });
  });
  down.on('error', echoReject);
  down.end(rawBinary ? openWire : JSON.stringify({ data: openWire.toString('base64url') }));
  await openReady;

  const postBatch = (batchSeq, frames) => new Promise((resolve, reject) => {
    const wire = packDuplexUplink(channelToken, batchSeq, frames);
    const req = http.request({ port, host: '127.0.0.1', path: '/api/sync', method: 'POST', headers: { 'Content-Type': rawBinary ? 'application/octet-stream' : 'application/json' } }, (res) => {
      res.resume();
      res.on('end', () => { assert.strictEqual(res.statusCode, rawBinary ? 204 : 200); resolve(); });
    });
    req.on('error', reject);
    req.end(rawBinary ? wire : JSON.stringify({ data: wire.toString('base64url') }));
  });

  // Deliver batch 1 BEFORE batch 0 to verify reorder window!
  const f0 = codec.pack(2, 1, encodeGenericOpen('echo', {}));
  const f1 = codec.pack(3, 1, Buffer.from(rawBinary ? 'duplex-raw-echo' : 'duplex-sse-echo'));
  const f2 = codec.pack(5, 1, Buffer.alloc(0), 2);
  await postBatch(1n, [f1, f2]);
  await postBatch(0n, [f0]);

  assert.strictEqual((await echoDone).toString(), rawBinary ? 'duplex-raw-echo' : 'duplex-sse-echo');
  // Close via BatchSeq = 0xFFFFFFFFFFFFFFFF
  await postBatch(0xffffffffffffffffn, []);
  await new Promise((resolve) => server.close(resolve));
}

async function verifyGRPC(grpcWeb) {
  const server = http2.createServer();
  server.on('request', (req, res) => { if (!bridge.handleGRPCStream(req, res)) res.close(0x0d); });
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  const client = http2.connect('http://127.0.0.1:' + server.address().port);
  const req = client.request({ ':method': 'POST', ':path': '/', 'content-type': grpcWeb ? 'application/grpc-web+nnep' : 'application/grpc+nnep', 'x-nnep-upgrade': auth(), te: 'trailers' });
  let responseReady, trailerReady;
  const headersReady = new Promise((r) => { responseReady = r; });
  const trailersReady = new Promise((r) => { trailerReady = r; });
  let rawHandler = () => {};
  let buf = Buffer.alloc(0);

  req.on('response', (headers) => { assert.strictEqual(headers[':status'], 200); responseReady(); });
  if (!grpcWeb) req.on('trailers', (headers) => { assert.strictEqual(headers['grpc-status'], '0'); trailerReady(); });
  req.on('data', (chunk) => {
    buf = Buffer.concat([buf, chunk]);
    for (;;) {
      if (buf.length < 5) return;
      const flag = buf[0], n = buf.readUInt32BE(1);
      if (buf.length < 5 + n) return;
      const payload = buf.subarray(5, 5 + n);
      buf = buf.subarray(5 + n);
      if (flag === 0x80) { assert(payload.toString('ascii').includes('grpc-status: 0')); trailerReady(); }
      else rawHandler(payload);
    }
  });
  await headersReady;
  await runSessionEcho((wire) => {
    const h = Buffer.alloc(5); h.writeUInt32BE(wire.length, 1);
    req.write(Buffer.concat([h, wire]));
  }, (cb) => { rawHandler = cb; }, grpcWeb ? 'grpc-web-nnep4' : 'grpc-h2-nnep4');

  const id = Array.from(bridge.sessions.keys()).find((key) => bridge.sessions.get(key).transport instanceof bridge.GRPCTransport);
  bridge.muxClose(id);
  await trailersReady;
  client.destroy();
  await new Promise((resolve) => server.close(resolve));
}

async function main() {
  await verifyWebSocket();
  await verifyHTTPDuplex(true);
  await verifyHTTPDuplex(false);
  await verifyGRPC(false);
  await verifyGRPC(true);
  fs.writeSync(1, JSON.stringify({ websocket_upgrade: true, http_duplex_raw: true, http_duplex_sse: true, grpc_h2: true, grpc_web: true }) + '\n');
  process.exit(0);
}

const watchdog = setTimeout(() => { console.error('transport verification timed out'); process.exit(1); }, 15000);
watchdog.ref();
main().catch((err) => { console.error(err); process.exit(1); });
