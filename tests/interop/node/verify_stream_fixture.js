'use strict';

const assert = require('assert');
const crypto = require('crypto');
const fs = require('fs');
const net = require('net');
const os = require('os');
const path = require('path');
const zlib = require('zlib');
const { NoOneConnector, encodeNTLV, decodeNTLV, packFrame, unpackFrame, deriveKeys, deriveSessionKeys, sealAEAD, openAEAD } = require('../../../runtimes/connectors/node/NoOneConnector.js');

const temp = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-node-stream-'));
const psk = Buffer.alloc(32, 0x72);
const base = Buffer.alloc(12, 0x32);
const keys = deriveKeys(psk, base);
const endpointID = Buffer.concat([base, Buffer.alloc(4)]);
const connector = new NoOneConnector(psk, base, Buffer.alloc(4), { allowedRoots: [temp] });
let nonceCounter = 0;

function seqNonce(iv, seq) {
  const out = Buffer.from(iv);
  const hi = Number((seq >> 32n) & 0xffffffffn) >>> 0;
  const lo = Number(seq & 0xffffffffn) >>> 0;
  out[4] ^= (hi >>> 24) & 0xff; out[5] ^= (hi >>> 16) & 0xff; out[6] ^= (hi >>> 8) & 0xff; out[7] ^= hi & 0xff;
  out[8] ^= (lo >>> 24) & 0xff; out[9] ^= (lo >>> 16) & 0xff; out[10] ^= (lo >>> 8) & 0xff; out[11] ^= lo & 0xff;
  return out;
}

async function request(req, suite) {
  const now = Math.floor(Date.now() / 1000);
  const nonce = Buffer.alloc(12);
  nonce.writeUInt32BE(now, 0);
  nonce.writeBigUInt64BE(BigInt(++nonceCounter), 4);
  const wire = packFrame(keys, endpointID, 0, 0, suite || 1, nonce, crypto.randomBytes(12), encodeNTLV(req));
  const respWire = await connector.handleInboundFrameAsync(wire, now);
  const unpacked = unpackFrame(keys, respWire, true, now);
  assert(unpacked, 'valid stateless response');
  const response = decodeNTLV(unpacked.plain, true);
  assert.strictEqual(response.status, 'ok', response.error_detail && response.error_detail.toString());
  return response;
}

function encodeGenericOpen(target, args) {
  const tb = Buffer.from(target, 'utf8');
  const ab = args ? encodeNTLV(args) : Buffer.alloc(0);
  return Buffer.concat([Buffer.from([0x00, tb.length]), tb, ab]);
}

function encodeTunnelOpen(host, port, opts) {
  const o = opts || {};
  const hb = Buffer.from(host, 'ascii');
  const h = Buffer.alloc(16 + hb.length);
  h[0] = 0x01;
  h[1] = 1;
  h[2] = o.family || 0;
  h.writeUInt16BE(port, 3);
  h.writeUInt16BE(o.policyEpoch || 0, 5);
  h.writeUInt32BE(o.connectTimeoutMs || 5000, 7);
  h.writeUInt32BE(o.idleTimeoutMs || 0, 11);
  h[15] = hb.length;
  hb.copy(h, 16);
  return h;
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

function encodeMuxHello(opts) {
  const o = opts || {};
  const b = Buffer.alloc(29);
  b.writeUInt16BE(5, 0);
  b[2] = 0; // controller
  b.writeUInt16BE(0x003f, 3);
  b.writeUInt16BE(o.maxTotal || 128, 5);
  b.writeUInt16BE(o.reservedAdmin || 8, 7);
  b.writeUInt16BE(o.maxTunnel || 64, 9);
  b.writeUInt32BE(o.initWin || 524288, 11);
  b.writeUInt32BE(o.maxWin || 4194304, 15);
  b.writeUInt32BE(o.sessBuf || 67108864, 19);
  b.writeUInt16BE(o.maxConn || 16, 23);
  b.writeUInt32BE(o.maxChunk || 65536, 25);
  return b;
}

function encodePtyOpen(opts) {
  const o = opts || {};
  const sh = Buffer.from(o.shell || '', 'utf8');
  const cw = Buffer.from(o.cwd || '', 'utf8');
  const tm = Buffer.from(o.term || 'xterm-256color', 'utf8');
  const envEntries = Object.entries(o.env || {});
  const parts = [];
  const u16 = (v) => { const b = Buffer.alloc(2); b.writeUInt16BE(v, 0); return b; };
  parts.push(Buffer.from([0x02]));
  parts.push(u16(o.cols || 80));
  parts.push(u16(o.rows || 24));
  parts.push(u16(sh.length), sh);
  parts.push(u16(cw.length), cw);
  parts.push(u16(envEntries.length));
  for (const [k, v] of envEntries) {
    const kb = Buffer.from(k, 'utf8');
    const vb = Buffer.from(String(v), 'utf8');
    parts.push(u16(kb.length), kb, u16(vb.length), vb);
  }
  parts.push(u16(tm.length), tm);
  parts.push(Buffer.from([o.allowPipeFallback ? 1 : 0]));
  return Buffer.concat(parts);
}

function encodePolicySync(epoch, cfg) {
  const c = cfg || {};
  const parts = [];
  const u16 = (v) => { const b = Buffer.alloc(2); b.writeUInt16BE(v, 0); return b; };
  parts.push(u16(epoch));
  for (const list of [c.allowV4 || [], c.denyV4 || []]) {
    parts.push(u16(list.length));
    for (const [ip, prefix] of list) {
      const b = Buffer.alloc(5);
      ip.split('.').forEach((oct, i) => { b[i] = Number(oct); });
      b[4] = prefix;
      parts.push(b);
    }
  }
  for (const list of [c.allowV6 || [], c.denyV6 || []]) {
    parts.push(u16(list.length));
    for (const [buf16, prefix] of list) {
      parts.push(Buffer.concat([buf16, Buffer.from([prefix])]));
    }
  }
  for (const list of [c.allowPort || [], c.denyPort || []]) {
    parts.push(u16(list.length));
    for (const [lo, hi] of list) {
      const b = Buffer.alloc(4);
      b.writeUInt16BE(lo, 0); b.writeUInt16BE(hi, 2);
      parts.push(b);
    }
  }
  parts.push(Buffer.from([c.flags || 0]));
  return Buffer.concat(parts);
}

class Peer {
  constructor(session, suites) {
    this.session = session;
    this.sendSeq = 0n;
    this.recvSeq = 0n;
    this.sessKeys = null;
    this.incoming = [];
    this.waiters = new Set();
    this.streams = new Map();
    const rawOut = [];
    session.transport.onFrame = null;
    session.transport.write = (wire) => {
      if (!this.sessKeys) {
        rawOut.push(wire);
        return;
      }
      for (let off = 0; off < wire.length; ) {
        const seq = this.recvSeq++;
        const mask = headerMask(this.sessKeys.suite, this.sessKeys.e2cHdr, this.sessKeys.e2cHdrIV, seq);
        const plainHdr = Buffer.alloc(9);
        for (let i = 0; i < 9; i++) plainHdr[i] = wire[off + i] ^ mask[i];
        const mode = plainHdr[0] >>> 4;
        const flags = plainHdr[0] & 15;
        const id = plainHdr.readUInt32BE(1);
        const plen = plainHdr.readUInt32BE(5);
        const flen = 25 + plen;
        assert(off + flen <= wire.length, 'coalesced frame boundary');
        const nonce = seqNonce(this.sessKeys.e2cIV, seq);
        let plain = openAEAD(this.sessKeys.suite, this.sessKeys.e2cEnc, this.sessKeys.e2cMac, nonce, wire.subarray(off, off + 9), wire.subarray(off + 9, off + 9 + plen), wire.subarray(off + 9 + plen, off + flen), true);
        assert(plain !== null, 'valid stateful response frame');
        if ((flags & 8) !== 0 && plain.length > 0) plain = zlib.gunzipSync(plain);
        this.incoming.push({ mode, flags, id, plain });
        off += flen;
      }
      for (const resolve of this.waiters) resolve();
      this.waiters.clear();
    };
    // Perform NNEP/4.0 session_open handshake
    const now = Math.floor(Date.now() / 1000);
    const clientSalt = crypto.randomBytes(16);
    const openNonce = Buffer.alloc(12);
    openNonce.writeUInt32BE(now, 0);
    openNonce.writeBigUInt64BE(BigInt(++nonceCounter), 4);
    const offered = Buffer.from(suites || [1, 3, 2]);
    const openWire = packFrame(keys, endpointID, 1, 0, offered[0], openNonce, crypto.randomBytes(12), encodeNTLV({ op: 'session_open', suites: offered, client_salt: clientSalt }));
    assert(session.feed(openWire, now));
    assert.strictEqual(rawOut.length, 1);
    const hsResp = unpackFrame(keys, rawOut[0], true, now);
    assert(hsResp && hsResp.mode === 1);
    const hsMap = decodeNTLV(hsResp.plain, true);
    assert.strictEqual(hsMap.status, 'ok');
    assert(Buffer.isBuffer(hsMap.server_salt) && hsMap.server_salt.length === 16);
    this.sessKeys = deriveSessionKeys(keys.prk, clientSalt, hsMap.server_salt, hsMap.suite);
  }

  send(mode, id, payload, flags, nowOverride) {
    const plain = payload || Buffer.alloc(0);
    const hdr = Buffer.alloc(9);
    hdr[0] = ((mode & 15) << 4) | ((flags || 0) & 15);
    hdr.writeUInt32BE(id >>> 0, 1);
    hdr.writeUInt32BE(plain.length >>> 0, 5);
    const seq = this.sendSeq++;
    const mask = headerMask(this.sessKeys.suite, this.sessKeys.c2eHdr, this.sessKeys.c2eHdrIV, seq);
    for (let i = 0; i < 9; i++) hdr[i] ^= mask[i];
    const nonce = seqNonce(this.sessKeys.c2eIV, seq);
    const { ct, tag } = sealAEAD(this.sessKeys.suite, this.sessKeys.c2eEnc, this.sessKeys.c2eMac, nonce, hdr, plain, true);
    const wire = Buffer.concat([hdr, ct, tag]);
    assert(this.session.feed(wire, nowOverride));
  }

  open(id, target, args) {
    this.streams.set(id, { data: [], done: false });
    this.send(2, id, encodeGenericOpen(target, args));
  }

  openTunnel(id, host, port, opts) {
    this.streams.set(id, { data: [], done: false });
    this.send(2, id, encodeTunnelOpen(host, port, opts));
  }

  data(id, data, fin) {
    for (let offset = 0; offset < data.length; offset += 64 * 1024) {
      this.send(3, id, data.subarray(offset, Math.min(offset + 64 * 1024, data.length)));
    }
    if (fin) this.send(3, id, Buffer.alloc(0), 2);
  }

  close(id) { this.send(5, id, Buffer.alloc(0), 2); }

  async nextFrame(predicate, timeoutMs) {
    const deadline = Date.now() + (timeoutMs || 3000);
    for (;;) {
      const idx = this.incoming.findIndex(predicate);
      if (idx >= 0) return this.incoming.splice(idx, 1)[0];
      if (Date.now() >= deadline) throw new Error('timed out waiting for frame');
      await new Promise((resolve) => {
        const t = setTimeout(resolve, 20);
        this.waiters.add(() => { clearTimeout(t); resolve(); });
      });
    }
  }

  async read(id) {
    const state = this.streams.get(id);
    for (;;) {
      const index = this.incoming.findIndex((frame) => frame.id === id);
      if (index >= 0) {
        const frame = this.incoming.splice(index, 1)[0];
        if (frame.mode === 2) {
          assert((frame.flags & 1) !== 0 && frame.plain.length === 0, 'valid 0B tunnel open ACK');
          state.connected = true;
        } else if (frame.mode === 3) {
          state.data.push(frame.plain);
          const credit = Buffer.alloc(4); credit.writeUInt32BE(frame.plain.length, 0);
          this.send(4, id, credit);
        } else if (frame.mode === 5) {
          state.done = true;
          return Buffer.concat(state.data);
        } else if (frame.mode === 6) {
          const code = frame.plain.readUInt16BE(0);
          const msg = frame.plain.toString('utf8', 2);
          const err = new Error(msg || ('reset 0x' + code.toString(16)));
          err.resetCode = code;
          throw err;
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
  const fsPayload = fs.readFileSync(path.join(__dirname, '../../../runtimes/plugins/fs_manager/node/fs_manager.js'));
  const cmdPayload = fs.readFileSync(path.join(__dirname, '../../../runtimes/plugins/cmd_exec/node/cmd_exec.js'));
  await request({ op: 'plugin_load', plugin_id: 'fs.manager', plugin_ver: '2.0.0', payload: fsPayload, sha256: crypto.createHash('sha256').update(fsPayload).digest() });
  await request({ op: 'plugin_load', plugin_id: 'cmd.exec', plugin_ver: '2.0.0', payload: cmdPayload, sha256: crypto.createHash('sha256').update(cmdPayload).digest() });

  const muxPayload = fs.readFileSync(path.join(__dirname, '../../../runtimes/connectors/node/mux/node_mux_ext.js'));
  const stage = await request({ op: 'transport_stage', mux_payload: muxPayload, mux_sha256: crypto.createHash('sha256').update(muxPayload).digest() });
  assert.strictEqual(stage.stream_staged, true);

  // Also smoke test suite 0x02 stateful frame (verifying Nonce12 || AAD9 || CT HMAC binding!)
  const sess02 = connector.streamEngine.muxOpen('suite02', { write() {}, close() {} }).session;
  const peer02 = new Peer(sess02, [2]);
  peer02.send(7, 0, Buffer.alloc(0));
  const ka02 = await peer02.nextFrame((f) => f.id === 0 && f.mode === 7);
  assert.strictEqual(ka02.plain.length, 0);
  connector.streamEngine.muxClose(sess02.id);

  const session = connector.streamEngine.muxOpen('integration', { write() {}, close() {} }).session;
  const peer = new Peer(session, [1, 3, 2]);

  // 1. MUX_HELLO negotiation
  peer.send(1, 0, encodeMuxHello({ maxTotal: 128, reservedAdmin: 8, maxTunnel: 64 }));
  const helloResp = await peer.nextFrame((f) => f.id === 0 && f.mode === 1);
  assert.strictEqual(helloResp.plain.length, 29);
  assert.strictEqual(helloResp.plain.readUInt16BE(0), 5);
  assert.strictEqual(helloResp.plain[2], 7); // node16
  assert.strictEqual(helloResp.plain.readUInt16BE(3), 0x003f);
  assert.notStrictEqual(helloResp.plain.readUInt16BE(3) & 0x0020, 0, 'MUX_HELLO advertises PTY support');

  // 2. Generic plugin streams (download, upload, cmd.exec, echo, log.tail)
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
  assert(commandOutput.includes('stdout-data') && commandOutput.includes('stderr-data'));

  const timeoutStart = Date.now();
  peer.open(13, 'cmd.exec', { cmd: 'sleep 5', cwd: temp, shell: 'sh', timeout_ms: 500 });
  peer.close(13);
  await peer.read(13);
  const timeoutElapsed = Date.now() - timeoutStart;
  assert(timeoutElapsed >= 400 && timeoutElapsed < 3000, 'stream timeout kills child process');

  peer.open(9, 'cmd.exec', { cmd: "printf 'finished'", cwd: temp, shell: 'sh' });
  await new Promise((resolve) => setTimeout(resolve, 100));
  peer.close(9);
  assert.strictEqual((await peer.read(9)).toString(), 'finished');

  peer.open(15, 'cmd.exec', { cmd: "printf 'exit-without-client-close'", cwd: temp, shell: 'sh' });
  assert.strictEqual((await peer.read(15)).toString(), 'exit-without-client-close');

  peer.open(17, 'cmd.exec', { cmd: 'cat', cwd: temp, shell: 'sh' });
  peer.data(17, Buffer.from('stdin-data'), true);
  assert.strictEqual((await peer.read(17)).toString(), 'stdin-data');

  peer.open(11, 'echo', {});
  const echoData = crypto.randomBytes(700 * 1024);
  peer.data(11, echoData, true);
  assert((await peer.read(11)).equals(echoData), 'echo replenishes receive windows beyond 256 KiB');

  const logFile = path.join(temp, 'tail.log');
  fs.writeFileSync(logFile, 'first-line\n');
  peer.open(7, 'log.tail', { path: logFile, allowed_roots: temp, idle_ms: 200 });
  await new Promise((resolve) => setTimeout(resolve, 30));
  fs.appendFileSync(logFile, 'second-line\n');
  assert.strictEqual((await peer.read(7)).toString(), 'first-line\nsecond-line\n');

  // 3. Real TCP Tunnel Stream + POLICY_SYNC + PolicyEpoch mismatch + IPv4-mapped IPv6 deny + stream limit
  const tcpEchoServer = net.createServer((sock) => {
    sock.on('data', (chunk) => sock.write(chunk));
    sock.on('end', () => sock.end());
  });
  await new Promise((resolve) => tcpEchoServer.listen(0, '127.0.0.1', resolve));
  const echoPort = tcpEchoServer.address().port;

  try {
    // Policy sync epoch 1: allow 127.0.0.1/32, port echoPort
    peer.send(8, 0, encodePolicySync(1, { allowV4: [['127.0.0.1', 32]], allowPort: [[echoPort, echoPort]], flags: 3 }));
    const polAck = await peer.nextFrame((f) => f.id === 0 && f.mode === 8);
    assert.strictEqual(polAck.plain.readUInt16BE(0), 1);

    // Wrong policy epoch -> RESET(0x0016) and session stays alive!
    peer.openTunnel(21, '127.0.0.1', echoPort, { policyEpoch: 99 });
    await assert.rejects(() => peer.read(21), (e) => e.resetCode === 0x0016);
    assert.strictEqual(session.closed, false);

    // Denied port -> RESET(0x0004)
    peer.openTunnel(23, '127.0.0.1', echoPort === 1 ? 2 : echoPort - 1, { policyEpoch: 1 });
    await assert.rejects(() => peer.read(23), (e) => e.resetCode === 0x0004);

    // Allowed tunnel -> 0B ModeStreamOpen ACK + raw TCP echo!
    peer.openTunnel(25, '127.0.0.1', echoPort, { policyEpoch: 1 });
    const tunnelPayload = crypto.randomBytes(128 * 1024);
    peer.data(25, tunnelPayload, true);
    const tunnelOut = await peer.read(25);
    assert.strictEqual(peer.streams.get(25).connected, true, 'tunnel 0B open ACK');
    assert(tunnelOut.equals(tunnelPayload), 'tunnel echoed 128KiB payload');

    // Policy epoch 2: deny 127.0.0.1/32 -> verify IPv4-mapped IPv6 ::ffff:127.0.0.1 is also denied!
    peer.send(8, 0, encodePolicySync(2, { denyV4: [['127.0.0.1', 32]] }));
    const polAck2 = await peer.nextFrame((f) => f.id === 0 && f.mode === 8);
    assert.strictEqual(polAck2.plain.readUInt16BE(0), 2);
    peer.openTunnel(27, '::ffff:127.0.0.1', echoPort, { policyEpoch: 2 });
    await assert.rejects(() => peer.read(27), (e) => e.resetCode === 0x0004);
  } finally {
    await new Promise((resolve) => tcpEchoServer.close(resolve));
  }

  // 3b. Interactive PTY pipe stream (TargetType = 0x02)
  peer.streams.set(29, { data: [], done: false });
  peer.send(2, 29, encodePtyOpen({ cols: 80, rows: 24, shell: '', cwd: temp, term: 'xterm-256color', allowPipeFallback: false }));
  await assert.rejects(() => peer.read(29), (e) => e.resetCode === 0x0003);

  peer.send(2, 31, encodePtyOpen({ cols: 80, rows: 24, shell: '', cwd: temp, term: 'xterm-256color', allowPipeFallback: true }));
  const ptyReadyFrame = await peer.nextFrame((f) => f.id === 31 && f.mode === 3 && f.plain.length > 0 && f.plain[0] === 0x00, 5000);
  const ptyReady = JSON.parse(ptyReadyFrame.plain.subarray(1).toString('utf8'));
  assert.strictEqual(ptyReady.pty_mode, 'pipe');
  assert(ptyReady.pid > 0, 'PTY ready reports child pid');
  assert.strictEqual(ptyReady.cols, 80);
  assert.strictEqual(ptyReady.rows, 24);

  peer.send(3, 31, Buffer.concat([Buffer.from([0x01]), Buffer.from('echo pty-interop-ok\r', 'utf8')]));
  peer.send(3, 31, Buffer.concat([Buffer.from([0x01]), Buffer.from('exit\r', 'utf8')]));
  const ptyOutParts = [];
  let ptyExitCode = null;
  for (;;) {
    const f = await peer.nextFrame((frame) => frame.id === 31, 5000);
    if (f.mode === 4) continue;
    if (f.mode === 6) throw new Error('unexpected PTY reset: ' + f.plain.toString('utf8', 2));
    if (f.mode === 5) break;
    assert.strictEqual(f.mode, 3);
    const sub = f.plain[0];
    if (sub === 0x01 && f.plain.length > 1) ptyOutParts.push(f.plain.subarray(1));
    else if (sub === 0x02 && f.plain.length === 5) ptyExitCode = f.plain.readInt32BE(1);
  }
  const ptyOutText = Buffer.concat(ptyOutParts).toString('utf8');
  assert(ptyOutText.includes('pty-interop-ok'), 'PTY output contains pty-interop-ok, got: ' + ptyOutText);
  assert.strictEqual(ptyExitCode, 0, 'PTY exited cleanly with code 0');

  // 4. Stateful +/- 1h clock skew immunity + StreamID=0 UnaryRPC with 4B ReqID + Keepalive
  const nowSkewed = Math.floor(Date.now() / 1000) + 3600;
  peer.send(7, 0, Buffer.alloc(0), 0, nowSkewed);
  const muxKA = await peer.nextFrame((f) => f.id === 0 && f.mode === 7);
  assert.strictEqual(muxKA.plain.length, 0);

  const asyncPayload = Buffer.from("module.exports.exec = async (args) => { await new Promise((resolve) => setTimeout(resolve, 10)); return {value: __requestContext.getStore().request.args.value}; };");
  const asyncResult = await request({ op: 'plugin_exec', plugin_id: 'async.fixture', plugin_ver: '1', payload: asyncPayload, args: { value: 'async-ok' } });
  assert.strictEqual(asyncResult.data.value, 'async-ok');

  const reqIDBuf = Buffer.alloc(4);
  reqIDBuf.writeUInt32BE(0x12345678, 0);
  peer.send(0, 0, Buffer.concat([reqIDBuf, encodeNTLV({
    op: 'plugin_exec', plugin_id: 'async.mux.fixture', plugin_ver: '1', payload: asyncPayload, args: { value: 'mux-async-ok' },
  })]), 0, nowSkewed);
  const muxAsyncFrame = await peer.nextFrame((f) => f.id === 0 && f.mode === 0);
  assert.strictEqual(muxAsyncFrame.plain.readUInt32BE(0), 0x12345678);
  const muxAsyncDecoded = decodeNTLV(muxAsyncFrame.plain.subarray(4), true);
  assert.strictEqual(muxAsyncDecoded.status, 'ok');
  assert.strictEqual(muxAsyncDecoded.data.value, 'mux-async-ok');

  // 5. Stateless keepalive check (76B minimum frame)
  const kaNonce = Buffer.alloc(12);
  kaNonce.writeUInt32BE(Math.floor(Date.now() / 1000), 0);
  crypto.randomBytes(8).copy(kaNonce, 4);
  const kaTrace = crypto.randomBytes(12);
  const kaWire = packFrame(keys, endpointID, 7, 0, 1, kaNonce, kaTrace, Buffer.alloc(0));
  const kaResp = connector.handleInboundFrame(kaWire, Math.floor(Date.now() / 1000));
  assert(kaResp && kaResp.length === 76, 'stateless keepalive is 76B');
  const kaUnpacked = unpackFrame(keys, kaResp, true, Math.floor(Date.now() / 1000));
  assert(kaUnpacked && kaUnpacked.traceID.equals(kaTrace));

  connector.streamEngine.muxClose(session.id);
  const unstage = await request({ op: 'transport_unstage' });
  assert.strictEqual(unstage.stream_staged, false);
  assert.strictEqual(connector.streamEngine, null);
  fs.writeSync(1, JSON.stringify({ file_download: content.length, file_upload: uploadData.length, command_stream: true, log_tail: true, tunnel_tcp: true, policy_sync: true, pty_pipe: true, async_plugin: true }) + '\n');
}

main().then(() => {
  fs.rmSync(temp, { recursive: true, force: true });
  process.exit(0);
}, (err) => {
  console.error(err);
  fs.rmSync(temp, { recursive: true, force: true });
  process.exit(1);
});

setTimeout(() => { console.error('stream fixture timed out'); process.exit(1); }, 15000).ref();
