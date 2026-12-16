'use strict';

const crypto = require('crypto');

const MIN_FRAME_SIZE = 72;
const MAX_FRAME_PAYLOAD = 1048576;
const MAX_WIRE_FRAME = MIN_FRAME_SIZE + MAX_FRAME_PAYLOAD;
const PROTOCOL_VER = 2;
const MODE_UNARY = 0;
const MODE_HANDSHAKE = 1;
const MODE_OPEN = 2;
const MODE_DATA = 3;
const MODE_WINDOW = 4;
const MODE_CLOSE = 5;
const MODE_RESET = 6;
const MODE_KEEPALIVE = 7;
const FLAG_FIN = 2;
const FLAG_ERROR = 16;
const FLAG_DUPLEX = 64;
const INITIAL_WINDOW = 256 * 1024;
const UPLOAD_RECEIVE_WINDOW = 2 * 1024 * 1024;
const WINDOW_INCREMENT = 64 * 1024;
const UPLOAD_WINDOW_THRESHOLD = 512 * 1024;
const MAX_STREAM_DATA = 256 * 1024;
const MAX_STREAMS = 16;
const MAX_ERROR_DETAIL = 512;

const streamUnpack = owner.streamUnpack.bind(owner);
const streamPack = owner.streamPack.bind(owner);
const streamDecode = owner.streamDecode;
const streamEncode = owner.streamEncode;
const streamNonce = owner.streamNonce.bind(owner);

const sessions = new Map();
let mountedServer = null;
let upgradeHandler = null;
let closeHandler = null;
let origServerClose = null;
let serverCloseWrapper = null;
let capturedListeners = [];
let initialListeners = [];

function noop() {}

class DrainGate {
  constructor(writable, onFailure) {
    this.writable = writable;
    this.onFailure = onFailure;
    this.backpressured = false;
    this.closed = false;
    this.drainPromise = null;
    this.resolveDrain = null;
    this._onDrain = () => {
      this.backpressured = false;
      this.notify();
    };
    this._onFailure = () => {
      this.close();
      if (this.onFailure) this.onFailure();
    };
    writable.on('drain', this._onDrain);
    writable.on('error', this._onFailure);
    writable.on('close', this._onFailure);
  }

  write(chunk) {
    if (this.closed || this.writable.destroyed || this.writable.writableEnded) return false;
    try {
      const ok = this.writable.write(chunk);
      if (ok === false) this.backpressured = true;
      return ok;
    } catch (_) {
      this._onFailure();
      return false;
    }
  }

  wait() {
    if (this.closed || !this.backpressured) return Promise.resolve();
    if (!this.drainPromise) {
      this.drainPromise = new Promise((resolve) => {
        this.resolveDrain = resolve;
      });
    }
    return this.drainPromise;
  }

  notify() {
    if (!this.resolveDrain) return;
    const resolve = this.resolveDrain;
    this.resolveDrain = null;
    this.drainPromise = null;
    resolve();
  }

  close() {
    if (this.closed) return;
    this.closed = true;
    this.backpressured = false;
    this.writable.removeListener('drain', this._onDrain);
    this.writable.removeListener('error', this._onFailure);
    this.writable.removeListener('close', this._onFailure);
    if (!this.writable.destroyed) this.writable.once('error', noop);
    this.notify();
  }
}

function text(value, fallback) {
  if (value === undefined || value === null) return fallback || '';
  return Buffer.isBuffer(value) ? value.toString('utf8') : String(value);
}

function number(value, fallback) {
  if (typeof value === 'number') return value;
  const parsed = Number(text(value, ''));
  return Number.isSafeInteger(parsed) ? parsed : fallback;
}

async function handleUnaryFrame(wire, nowUnixSec) {
  const hdr = streamUnpack(wire, nowUnixSec);
  if (!hdr || hdr.streamID !== 0) return null;
  if (hdr.mode === MODE_KEEPALIVE) {
    return hdr.plain.length === 0 ? streamPack(MODE_KEEPALIVE, 0, streamNonce(), hdr.traceID, 0, Buffer.alloc(0)) : null;
  }
  if (hdr.mode !== MODE_UNARY && hdr.mode !== MODE_HANDSHAKE) return null;
  const req = streamDecode(hdr.plain);
  if (!req) return null;
  if (!req.ver && !req.op) {
    return streamPack(hdr.mode, FLAG_ERROR, streamNonce(), hdr.traceID, 0, streamEncode(owner.streamError('invalid_request')));
  }
  let response;
  try {
    response = await owner.context.run(
      { connector: owner, header: hdr, request: req },
      () => (text(req.op) === 'plugin_exec' ? owner.pluginExecAsync(req) : owner.streamDispatch(req, hdr))
    );
    if (!response) response = owner.streamError('exec_failed');
  } catch (_) {
    response = owner.streamError('exec_failed');
  }
  response.boot_instance_id = owner.bootInstanceID;
  return streamPack(hdr.mode, response.status === 'error' ? FLAG_ERROR : 0, streamNonce(), hdr.traceID, 0, streamEncode(response));
}

class MuxSession {
  constructor(id, transport) {
    this.id = id;
    this.transport = transport;
    this.streams = new Map();
    this.sendSalt = crypto.randomBytes(4);
    this.sendSeq = 0;
    this.recvSalt = null;
    this.recvSeq = 0;
    this.closed = false;
    this.idleTimer = setTimeout(() => this.close(), 60000);
    this.idleTimer.unref();
    this.transport.onClose = () => this.close();
    if (Object.prototype.hasOwnProperty.call(this.transport, 'onFrame')) {
      this.transport.onFrame = (wire) => this.feed(wire, Math.floor(Date.now() / 1000));
    }
  }

  send(mode, flags, streamID, traceID, plain) {
    if (this.closed) return false;
    let nonce;
    if (streamID === 0) {
      nonce = streamNonce();
    } else {
      this.sendSeq++;
      nonce = Buffer.alloc(12);
      this.sendSalt.copy(nonce, 0);
      nonce.writeUInt32BE(Math.floor(this.sendSeq / 4294967296), 4);
      nonce.writeUInt32BE(this.sendSeq % 4294967296, 8);
    }
    this.transport.write(streamPack(mode, flags, nonce, traceID, streamID, plain));
    return !this.closed;
  }

  isBackpressured() {
    return Boolean(this.transport && typeof this.transport.isBackpressured === 'function' && this.transport.isBackpressured());
  }

  waitDrain() {
    if (this.closed || !this.transport || typeof this.transport.waitDrain !== 'function') {
      return Promise.resolve();
    }
    return this.transport.waitDrain();
  }

  feed(wire, now) {
    if (this.closed) return false;
    const hdr = streamUnpack(wire, now, (candidate) => {
      if (candidate.streamID === 0) return true;
      if (!this.recvSalt) this.recvSalt = Buffer.from(candidate.nonce.subarray(0, 4));
      if (!this.recvSalt.equals(candidate.nonce.subarray(0, 4))) return false;
      const seq = candidate.nonce.readUInt32BE(4) * 4294967296 + candidate.nonce.readUInt32BE(8);
      if (seq !== this.recvSeq + 1) return false;
      this.recvSeq = seq;
      return true;
    });
    if (!hdr) {
      this.close();
      return false;
    }
    if (hdr.streamID === 0) {
      if (hdr.mode === MODE_KEEPALIVE) {
        if (hdr.plain.length !== 0) return false;
        return this.send(MODE_KEEPALIVE, 0, 0, hdr.traceID, Buffer.alloc(0));
      }
      if (hdr.mode !== MODE_UNARY && hdr.mode !== MODE_HANDSHAKE) return false;
      const req = streamDecode(hdr.plain);
      if (!req) return false;
      if (text(req.op) === 'plugin_exec') {
        Promise.resolve()
          .then(() => owner.context.run({ connector: owner, header: hdr, request: req }, () => owner.pluginExecAsync(req)))
          .then((response) => {
            const out = response || owner.streamError('exec_failed');
            out.boot_instance_id = owner.bootInstanceID;
            this.send(hdr.mode, out.status === 'error' ? FLAG_ERROR : 0, 0, hdr.traceID, streamEncode(out));
          })
          .catch(() => {
            const out = owner.streamError('exec_failed');
            out.boot_instance_id = owner.bootInstanceID;
            this.send(hdr.mode, FLAG_ERROR, 0, hdr.traceID, streamEncode(out));
          });
        return true;
      }
      const response = owner.streamDispatch(req, hdr);
      response.boot_instance_id = owner.bootInstanceID;
      return this.send(hdr.mode, response.status === 'error' ? FLAG_ERROR : 0, 0, hdr.traceID, streamEncode(response));
    }
    if (hdr.mode === MODE_OPEN) {
      if (this.streams.has(hdr.streamID) || this.streams.size >= MAX_STREAMS) return false;
      const req = streamDecode(hdr.plain);
      if (!req) return false;
      const stream = new MuxStream(this, hdr.streamID, hdr.traceID, text(req.target), req.args || Object.create(null));
      this.streams.set(hdr.streamID, stream);
      clearTimeout(this.idleTimer);
      stream.start();
      return true;
    }
    const stream = this.streams.get(hdr.streamID);
    if (!stream) return true;
    if (hdr.mode === MODE_DATA) {
      if (!stream.receive(hdr.plain, Boolean(hdr.flags & FLAG_FIN))) {
        stream.reset('window_violation', 'receive window exceeded');
      }
      if (this.streams.size === 0) this.armIdleTimer();
      return true;
    }
    if (hdr.mode === MODE_WINDOW && hdr.plain.length === 4) {
      stream.credit(hdr.plain.readUInt32BE(0));
      return true;
    }
    if (hdr.mode === MODE_CLOSE) {
      stream.remoteClose();
      this.armIdleTimer();
      return true;
    }
    if (hdr.mode === MODE_RESET) {
      stream.abort();
      this.streams.delete(hdr.streamID);
      this.armIdleTimer();
      return true;
    }
    return false;
  }

  release(stream) {
    this.streams.delete(stream.id);
    this.armIdleTimer();
  }

  armIdleTimer() {
    clearTimeout(this.idleTimer);
    if (this.closed || this.streams.size) return;
    this.idleTimer = setTimeout(() => this.close(), 60000);
    this.idleTimer.unref();
  }

  close() {
    if (this.closed) return;
    this.closed = true;
    clearTimeout(this.idleTimer);
    for (const stream of this.streams.values()) stream.close();
    this.streams.clear();
    sessions.delete(this.id);
    owner.sessions.delete(this.id);
    if (this.transport.close) this.transport.close();
  }
}

class MuxStream {
  constructor(session, id, traceID, target, args) {
    this.session = session;
    this.id = id;
    this.traceID = traceID;
    this.target = target;
    this.args = args;
    this.queue = [];
    this.readOffset = 0;
    this.readBytes = 0;
    this.receiveWindow = INITIAL_WINDOW;
    this.windowThreshold = WINDOW_INCREMENT;
    this.consumed = 0;
    this.remoteEnded = false;
    this.closed = false;
    this.localEnded = false;
    this.sendWindow = INITIAL_WINDOW;
    this.pending = [];
    this.sending = false;
    this.ended = false;
    this.waiters = new Set();
  }

  signal() {
    const waiters = Array.from(this.waiters);
    this.waiters.clear();
    for (const resolve of waiters) resolve();
  }

  wait() {
    return new Promise((resolve) => this.waiters.add(resolve));
  }

  waitOrDrain() {
    if (this.closed || !this.session.isBackpressured()) return Promise.resolve();
    return new Promise((resolve) => {
      let done = false;
      const finish = () => {
        if (done) return;
        done = true;
        this.waiters.delete(finish);
        resolve();
      };
      this.waiters.add(finish);
      this.session.waitDrain().then(finish);
    });
  }

  async write(data) {
    const buf = Buffer.from(data || '');
    if (!buf.length) return;
    this.pending.push(buf);
    await this.flush();
    if (this.closed) throw new Error('stream closed');
  }

  async flush() {
    while (this.pending.length && !this.closed) {
      if (this.sending || this.sendWindow === 0) {
        await this.wait();
        continue;
      }
      if (this.session.isBackpressured()) {
        await this.waitOrDrain();
        continue;
      }
      this.sending = true;
      try {
        while (this.pending.length && this.sendWindow > 0 && !this.closed) {
          const buf = this.pending[0];
          const chunkLen = Math.min(buf.length, this.sendWindow, MAX_STREAM_DATA);
          if (!this.session.send(MODE_DATA, 0, this.id, this.traceID, buf.subarray(0, chunkLen))) break;
          this.sendWindow -= chunkLen;
          if (chunkLen === buf.length) this.pending.shift();
          else this.pending[0] = buf.subarray(chunkLen);
          if (this.session.isBackpressured()) break;
        }
      } finally {
        this.sending = false;
        this.signal();
      }
      if (!this.closed && this.session.isBackpressured()) {
        await this.waitOrDrain();
      }
    }
    if (!this.pending.length && this.ended) this.finish();
    if (this.closed) throw new Error('stream closed');
  }

  async end() {
    if (this.closed) return;
    if (!this.ended) {
      this.ended = true;
      this.signal();
    }
    if (!this.pending.length) {
      this.finish();
      return;
    }
    if (!this.sending && this.sendWindow > 0) {
      await this.flush();
      return;
    }
    await this.wait();
    if (!this.pending.length) this.finish();
  }

  finish() {
    if (this.localEnded || this.closed) return;
    this.localEnded = true;
    this.session.send(MODE_CLOSE, FLAG_FIN, this.id, this.traceID, Buffer.alloc(0));
    if (this.remoteEnded) this.session.release(this);
  }

  credit(increment) {
    if (!increment || increment > 0xffffffff - this.sendWindow) {
      this.reset('window_violation');
      return;
    }
    this.sendWindow += increment;
    this.signal();
  }

  receive(data, fin) {
    if (this.remoteEnded || this.closed || data.length > MAX_STREAM_DATA || data.length > this.receiveWindow - (this.readBytes + this.consumed)) {
      return false;
    }
    if (data.length) {
      this.queue.push(data);
      this.readBytes += data.length;
    }
    if (fin) this.remoteEnded = true;
    if (this.target === 'echo') {
      this.write(this.take(MAX_STREAM_DATA)).catch(() => {});
      if (fin) this.end().catch(() => {});
    }
    this.signal();
    return true;
  }

  take(limit) {
    if (!this.queue.length) return Buffer.alloc(0);
    const out = [];
    let remaining = limit;
    while (remaining && this.queue.length) {
      const first = this.queue[0];
      const count = Math.min(remaining, first.length - this.readOffset);
      out.push(first.subarray(this.readOffset, this.readOffset + count));
      this.readOffset += count;
      this.readBytes -= count;
      remaining -= count;
      if (this.readOffset === first.length) {
        this.queue.shift();
        this.readOffset = 0;
      }
    }
    this.consumed += limit - remaining;
    if (this.consumed >= this.windowThreshold) {
      const creditBuf = Buffer.alloc(4);
      creditBuf.writeUInt32BE(this.consumed, 0);
      this.session.send(MODE_WINDOW, 0, this.id, this.traceID, creditBuf);
      this.consumed = 0;
    }
    return Buffer.concat(out);
  }

  async read(limit) {
    for (;;) {
      const chunk = this.take(Math.max(1, Math.min(MAX_STREAM_DATA, limit || MAX_STREAM_DATA)));
      if (chunk.length) return chunk;
      if (this.remoteEnded || this.closed) return Buffer.alloc(0);
      await this.wait();
    }
  }

  remoteClose() {
    if (this.remoteEnded) return;
    this.remoteEnded = true;
    if (this.target === 'echo') this.end().catch(() => {});
    this.signal();
  }

  start() {
    if (this.target === 'echo') return;
    const pluginID = this.target === 'fs.download' || this.target === 'fs.upload' || this.target === 'log.tail'
      ? 'fs.manager'
      : (this.target === 'cmd.exec' ? 'cmd.exec' : '');
    const entry = owner.pluginCache.get(pluginID);
    if (!entry || !entry.exported || typeof entry.exported.stream !== 'function') {
      this.reset('stream_unsupported');
      return;
    }
    if (this.target === 'fs.upload') {
      this.receiveWindow = UPLOAD_RECEIVE_WINDOW;
      this.windowThreshold = UPLOAD_WINDOW_THRESHOLD;
      const grantBuf = Buffer.alloc(4);
      grantBuf.writeUInt32BE(UPLOAD_RECEIVE_WINDOW - INITIAL_WINDOW, 0);
      this.session.send(MODE_WINDOW, 0, this.id, this.traceID, grantBuf);
    }
    Promise.resolve()
      .then(() => owner.context.run({ connector: owner, stream: this, args: this.args }, () => entry.exported.stream(this.target, this.args, this)))
      .catch((err) => {
        const message = err && err.message ? err.message.slice(0, MAX_ERROR_DETAIL) : 'stream_failed';
        this.reset('stream_failed', message);
      });
  }

  reset(code, message) {
    if (this.closed) return;
    this.session.send(MODE_RESET, FLAG_ERROR, this.id, this.traceID, streamEncode({ code, message: message || code }));
    this.abort();
    this.session.release(this);
  }

  abort() {
    this.closed = true;
    this.pending = [];
    this.queue = [];
    this.readBytes = 0;
    this.signal();
    if (this.onAbort) this.onAbort();
  }

  close() {
    this.abort();
  }
}

class WebSocketTransport {
  constructor(socket) {
    this.socket = socket;
    this.buffer = Buffer.alloc(0);
    this.fragments = [];
    this.fragmentOpcode = 0;
    this.fragmentBytes = 0;
    this.closed = false;
    this.onFrame = null;
    this.onClose = null;
    this.gate = new DrainGate(socket, () => this.close());
  }

  write(data) {
    if (this.closed || this.socket.destroyed) return false;
    let header;
    if (data.length < 126) {
      header = Buffer.from([0x82, data.length]);
    } else if (data.length < 65536) {
      header = Buffer.from([0x82, 126, data.length >>> 8, data.length & 255]);
    } else {
      header = Buffer.alloc(10);
      header[0] = 0x82;
      header[1] = 127;
      header.writeBigUInt64BE(BigInt(data.length), 2);
    }
    return this.gate.write(Buffer.concat([header, data]));
  }

  isBackpressured() {
    return this.gate.backpressured;
  }

  waitDrain() {
    return this.gate.wait();
  }

  push(chunk) {
    if (this.closed) return;
    this.buffer = this.buffer.length ? Buffer.concat([this.buffer, chunk]) : chunk;
    while (this.buffer.length >= 2) {
      const first = this.buffer[0];
      const second = this.buffer[1];
      const fin = Boolean(first & 128);
      const opcode = first & 15;
      const control = (opcode & 8) !== 0;
      if ((first & 0x70) || ![0, 1, 2, 8, 9, 10].includes(opcode) || (control && (!fin || (second & 127) > 125))) {
        this.close();
        return;
      }
      let payloadLen = second & 127;
      let offset = 2;
      if (payloadLen === 126) {
        if (this.buffer.length < 4) return;
        payloadLen = this.buffer.readUInt16BE(2);
        if (payloadLen < 126) { this.close(); return; }
        offset = 4;
      } else if (payloadLen === 127) {
        if (this.buffer.length < 10) return;
        const size64 = this.buffer.readBigUInt64BE(2);
        if (size64 < 65536n || size64 > BigInt(MAX_WIRE_FRAME)) { this.close(); return; }
        payloadLen = Number(size64);
        offset = 10;
      }
      if (!(second & 128) || payloadLen > MAX_WIRE_FRAME) { this.close(); return; }
      offset += 4;
      if (this.buffer.length < offset + payloadLen) return;
      const payload = Buffer.from(this.buffer.subarray(offset, offset + payloadLen));
      const maskKey = this.buffer.subarray(offset - 4, offset);
      for (let i = 0; i < payload.length; i++) payload[i] ^= maskKey[i % 4];
      this.buffer = this.buffer.subarray(offset + payloadLen);
      if (opcode === 8) {
        this.gate.write(Buffer.from([0x88, 0]));
        this.close();
        return;
      }
      if (opcode === 9) {
        this.gate.write(Buffer.concat([Buffer.from([0x8a, payload.length]), payload]));
        continue;
      }
      if (opcode === 10) continue;
      if ((opcode !== 0 && this.fragmentOpcode) || (opcode === 0 && !this.fragmentOpcode)) {
        this.close();
        return;
      }
      if (opcode !== 0) this.fragmentOpcode = opcode;
      this.fragmentBytes += payload.length;
      if (this.fragmentBytes > MAX_WIRE_FRAME) { this.close(); return; }
      this.fragments.push(payload);
      if (!fin) continue;
      const full = Buffer.concat(this.fragments);
      const messageOpcode = this.fragmentOpcode;
      this.fragments = [];
      this.fragmentOpcode = 0;
      this.fragmentBytes = 0;
      if (messageOpcode === 2 && this.onFrame) this.onFrame(full);
    }
  }

  close() {
    if (this.closed) return;
    this.closed = true;
    this.gate.close();
    this.socket.destroy();
    if (this.onClose) this.onClose();
  }
}

class GRPCTransport {
  constructor(req, res, grpcWeb) {
    this.req = req;
    this.res = res;
    this.grpcWeb = grpcWeb;
    this.buffer = Buffer.alloc(0);
    this.closed = false;
    this.onFrame = null;
    this.onClose = null;
    this.gate = new DrainGate(res, () => this.close());
    this._onReqData = (chunk) => this.push(chunk);
    this._onReqEnd = () => this.end();
    this._onReqAbort = () => this.close();
    this._onReqClose = () => {
      if (!this.req.complete) this.close();
    };
    this._reqAttached = false;
  }

  attachRequest() {
    if (this._reqAttached || !this.req || typeof this.req.on !== 'function') return;
    this._reqAttached = true;
    this.req.on('data', this._onReqData);
    this.req.on('end', this._onReqEnd);
    this.req.on('error', this._onReqAbort);
    this.req.on('aborted', this._onReqAbort);
    this.req.on('close', this._onReqClose);
  }

  push(chunk) {
    if (this.closed) return;
    this.buffer = this.buffer.length ? Buffer.concat([this.buffer, chunk]) : chunk;
    while (this.buffer.length >= 5) {
      const flag = this.buffer[0];
      const len = this.buffer.readUInt32BE(1);
      if (len > MAX_WIRE_FRAME || (flag !== 0 && flag !== 128)) {
        this.close();
        return;
      }
      if (this.buffer.length < len + 5) return;
      const payload = this.buffer.subarray(5, len + 5);
      this.buffer = this.buffer.subarray(len + 5);
      if (flag === 0 && this.onFrame) this.onFrame(payload);
    }
  }

  write(data) {
    if (this.closed || this.res.destroyed || this.res.writableEnded) return false;
    const prefix = Buffer.alloc(5);
    prefix.writeUInt32BE(data.length, 1);
    const ok = this.gate.write(Buffer.concat([prefix, data]));
    if (!this.closed) {
      if (typeof this.res.flush === 'function') this.res.flush();
      else if (typeof this.res.flushHeaders === 'function') this.res.flushHeaders();
    }
    return ok;
  }

  isBackpressured() {
    return this.gate.backpressured;
  }

  waitDrain() {
    return this.gate.wait();
  }

  end() {
    if (this.buffer.length) this.close();
  }

  close() {
    if (this.closed) return;
    this.closed = true;
    if (this._reqAttached && this.req && typeof this.req.removeListener === 'function') {
      this._reqAttached = false;
      this.req.removeListener('data', this._onReqData);
      this.req.removeListener('end', this._onReqEnd);
      this.req.removeListener('error', this._onReqAbort);
      this.req.removeListener('aborted', this._onReqAbort);
      this.req.removeListener('close', this._onReqClose);
      if (!this.req.destroyed && !this.req.complete) this.req.once('error', noop);
    }
    if (!this.res.writableEnded && !this.res.destroyed) {
      try {
        if (this.grpcWeb) {
          const trailer = Buffer.from('grpc-status: 0\r\n', 'ascii');
          const prefix = Buffer.alloc(5);
          prefix[0] = 128;
          prefix.writeUInt32BE(trailer.length, 1);
          this.res.end(Buffer.concat([prefix, trailer]));
        } else {
          if (typeof this.res.addTrailers === 'function') this.res.addTrailers({ 'grpc-status': '0' });
          else this.res.setHeader('grpc-status', '0');
          this.res.end();
        }
      } catch (_) {}
    }
    this.gate.close();
    if (this.onClose) this.onClose();
  }
}

function openMux(id, transport) {
  if (sessions.has(id)) return null;
  const session = new MuxSession(id, transport);
  sessions.set(id, session);
  owner.sessions.set(id, session);
  return session;
}

function muxOpen(transportType, sink) {
  const id = crypto.randomBytes(16).toString('hex');
  const session = openMux(id, sink);
  if (!session) throw new Error('mux session already exists');
  return { sessionID: id, session, transportType };
}

function muxFeed(id, wire, now) {
  const session = sessions.get(id);
  return session ? session.feed(wire, now) : false;
}

function muxClose(id) {
  const session = sessions.get(id);
  if (!session) return false;
  session.close();
  return true;
}

function authenticateUpgrade(req) {
  const auth = req.headers['x-nnep-upgrade'];
  if (!auth || !/^[A-Za-z0-9_-]+$/.test(String(auth))) return null;
  const wire = Buffer.from(String(auth), 'base64url');
  if (wire.length > MAX_WIRE_FRAME) return null;
  const hdr = streamUnpack(wire, Math.floor(Date.now() / 1000));
  if (!hdr || hdr.mode !== MODE_HANDSHAKE || hdr.streamID !== 0) return null;
  const handshake = streamDecode(hdr.plain);
  return handshake && number(handshake.ver, 0) === PROTOCOL_VER ? hdr : null;
}

function upgrade(req, socket, head) {
  if (!owner.websocketUpgrade || req.method !== 'GET' || text(req.headers.upgrade).toLowerCase() !== 'websocket') return false;
  const connectionTokens = text(req.headers.connection).split(',').map((token) => token.trim().toLowerCase());
  if (!connectionTokens.includes('upgrade') || text(req.headers['sec-websocket-version']) !== '13') return false;
  if (!authenticateUpgrade(req)) return false;
  const key = text(req.headers['sec-websocket-key']);
  if (!/^[A-Za-z0-9+/]{22}==$/.test(key) || Buffer.from(key, 'base64').length !== 16) return false;
  const accept = crypto.createHash('sha1').update(key + '258EAFA5-E914-47DA-95CA-C5AB0DC85B11').digest('base64');
  socket.write('HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: ' + accept + '\r\n\r\n');
  const transport = new WebSocketTransport(socket);
  const session = openMux(crypto.randomBytes(16).toString('hex'), transport);
  if (!session) {
    transport.close();
    return false;
  }
  socket.on('data', (chunk) => transport.push(chunk));
  transport.onFrame = (frame) => session.feed(frame, Math.floor(Date.now() / 1000));
  if (head && head.length) transport.push(head);
  return true;
}

class SSEMuxTransport {
  constructor(res, format) {
    this.res = res;
    this.format = format;
    this.closed = false;
    this.onClose = null;
    this.gate = new DrainGate(res, () => this.close());
  }

  encode(wire) {
    let encoding = 'base64url';
    if (this.format.carrier === 'raw_body' && this.format.encoding !== 'raw') encoding = this.format.encoding;
    if (this.format.carrier === 'template') encoding = this.format.encoding;
    let encoded;
    if (encoding === 'hex') encoded = wire.toString('hex');
    else if (encoding === 'base64') encoded = wire.toString('base64');
    else encoded = wire.toString('base64url');
    const payload = this.format.carrier === 'template' ? text(this.format.prefix) + encoded + text(this.format.suffix) : encoded;
    return payload.includes('\n') || payload.includes('\r') ? payload.replace(/\r\n?|\n/g, '\ndata: ') : payload;
  }

  write(wire) {
    if (this.closed || this.res.destroyed || this.res.writableEnded) return false;
    const ok = this.gate.write('data: ' + this.encode(wire) + '\n\n');
    if (!this.closed && typeof this.res.flush === 'function') this.res.flush();
    return ok;
  }

  isBackpressured() {
    return this.gate.backpressured;
  }

  waitDrain() {
    return this.gate.wait();
  }

  close() {
    if (this.closed) return;
    this.closed = true;
    if (!this.res.writableEnded && !this.res.destroyed) {
      try {
        this.res.end();
      } catch (_) {}
    }
    this.gate.close();
    if (this.onClose) this.onClose();
  }
}

function handleDuplexFrame(wire, req, res, format) {
  const hdr = streamUnpack(wire, Math.floor(Date.now() / 1000));
  if (!hdr || hdr.mode !== MODE_UNARY || hdr.streamID !== 0 || hdr.flags !== FLAG_DUPLEX) return false;
  const reject = () => {
    if (!res.headersSent && !res.destroyed) res.writeHead(403, { 'Content-Length': '0' });
    if (!res.writableEnded && !res.destroyed) res.end();
    return true;
  };
  if (!owner.chunkedStreaming) return reject();
  const request = streamDecode(hdr.plain);
  if (!request) return reject();
  const channel = text(request.channel);
  if (!/^[a-f0-9]{32}$/.test(channel)) return reject();
  if (text(request.op) === 'duplex_down') {
    if (res.headersSent || res.writableEnded || res.destroyed) return true;
    if (req && typeof req.once === 'function') req.once('error', noop);
    const headers = { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-store, no-transform', 'X-Accel-Buffering': 'no' };
    for (const name of Object.keys(format.headers || {})) {
      if (!['content-type', 'content-length', 'transfer-encoding', 'cache-control', 'connection'].includes(name.toLowerCase())) headers[name] = format.headers[name];
    }
    const transport = new SSEMuxTransport(res, format);
    const session = openMux(channel, transport);
    if (!session) {
      transport.close();
      return reject();
    }
    res.writeHead(format.status || 200, headers);
    res.flushHeaders();
    if (typeof res.flush === 'function') res.flush();
    return true;
  }
  if (text(request.op) !== 'duplex_up' || !Array.isArray(request.frames)) return reject();
  const session = sessions.get(channel);
  if (!session) return reject();
  for (const frame of request.frames) {
    if (!Buffer.isBuffer(frame) || !muxFeed(channel, frame, Math.floor(Date.now() / 1000))) {
      session.close();
      return reject();
    }
  }
  return streamPack(MODE_UNARY, FLAG_DUPLEX, streamNonce(), hdr.traceID, 0, streamEncode({ status: 'ok' }));
}

function handleGRPCStream(req, res) {
  const contentType = text(req.headers['content-type']).toLowerCase().split(';', 1)[0].trim();
  const grpcWeb = contentType === 'application/grpc-web+nnep';
  if (req.method !== 'POST' || (!grpcWeb && (req.httpVersionMajor !== 2 || !owner.http2Trailers || contentType !== 'application/grpc+nnep'))) {
    return false;
  }
  if (!authenticateUpgrade(req)) return false;
  if (grpcWeb && !owner.http2Trailers && !owner.chunkedStreaming) return false;
  if (res.headersSent || res.writableEnded || res.destroyed) return true;
  res.writeHead(200, {
    'Content-Type': contentType,
    'Cache-Control': 'no-store, no-transform',
    'X-Accel-Buffering': 'no',
    ...(!grpcWeb ? { Trailer: 'grpc-status' } : {}),
  });
  res.flushHeaders();
  const transport = new GRPCTransport(req, res, grpcWeb);
  const session = openMux(crypto.randomBytes(16).toString('hex'), transport);
  if (!session) {
    transport.close();
    return false;
  }
  transport.attachRequest();
  return true;
}

function isStreamRequest(req) {
  const headers = (req && req.headers) || {};
  return headers['x-nnep-upgrade'] !== undefined;
}

async function handleHTTP(req, res) {
  const contentType = text(req.headers['content-type']).toLowerCase().split(';', 1)[0].trim();
  if (contentType === 'application/grpc+nnep' || contentType === 'application/grpc-web+nnep') {
    return handleGRPCStream(req, res);
  }
  return false;
}

function wrapRawListener(rawFn) {
  const isOnce = typeof rawFn.listener === 'function';
  return { raw: rawFn, once: isOnce, fn: isOnce ? rawFn.listener : rawFn };
}

function onUpgrade(req, socket, head) {
  const gateAllowed = typeof owner.upgradeGate !== 'function' || owner.upgradeGate(req);
  if (gateAllowed && upgrade(req, socket, head || Buffer.alloc(0))) return;

  const pendingCaptured = capturedListeners.slice();
  const dynamicListeners = mountedServer
    ? mountedServer.rawListeners('upgrade').filter((fn) => fn !== upgradeHandler)
    : [];

  if (!pendingCaptured.length && !dynamicListeners.length) {
    socket.destroy();
    return;
  }

  for (const item of pendingCaptured) {
    if (item.once) {
      const idx = capturedListeners.indexOf(item);
      if (idx >= 0) capturedListeners.splice(idx, 1);
    }
    item.fn.call(mountedServer, req, socket, head);
  }

  for (const rawFn of dynamicListeners) {
    if (typeof rawFn.listener === 'function') {
      mountedServer.removeListener('upgrade', rawFn);
      rawFn.listener.call(mountedServer, req, socket, head);
    } else {
      rawFn.call(mountedServer, req, socket, head);
    }
  }
}

function mount() {
  if (mountedServer && mountedServer !== owner.server) unmount();
  if (upgradeHandler) return;
  const server = owner.server;
  if (!server) return;
  mountedServer = server;
  initialListeners = server.rawListeners('upgrade').map(wrapRawListener);
  capturedListeners = initialListeners.slice();
  server.removeAllListeners('upgrade');
  upgradeHandler = onUpgrade;
  server.prependListener('upgrade', upgradeHandler);
  if (typeof server.once === 'function') {
    closeHandler = () => {
      if (typeof owner.transportUnstage === 'function') owner.transportUnstage();
      else unmount();
    };
    server.once('close', closeHandler);
  }
  if (typeof server.close === 'function') {
    origServerClose = server.close;
    serverCloseWrapper = function close() {
      const target = origServerClose;
      const result = target.apply(this, arguments);
      if (typeof owner.transportUnstage === 'function') owner.transportUnstage();
      else unmount();
      return result;
    };
    server.close = serverCloseWrapper;
  }
}

function unmount(restoreInitial) {
  if (mountedServer && serverCloseWrapper && mountedServer.close === serverCloseWrapper) {
    mountedServer.close = origServerClose;
  }
  if (mountedServer && closeHandler) {
    mountedServer.removeListener('close', closeHandler);
  }
  if (mountedServer && upgradeHandler) {
    mountedServer.removeListener('upgrade', upgradeHandler);
    const dynamicEntries = mountedServer.rawListeners('upgrade').map(wrapRawListener);
    const entries = restoreInitial ? initialListeners : capturedListeners.concat(dynamicEntries);
    mountedServer.removeAllListeners('upgrade');
    for (const item of entries) {
      if (item.once) mountedServer.once('upgrade', item.fn);
      else mountedServer.on('upgrade', item.fn);
    }
  }
  mountedServer = null;
  upgradeHandler = null;
  closeHandler = null;
  origServerClose = null;
  serverCloseWrapper = null;
  capturedListeners = [];
  initialListeners = [];
  for (const session of Array.from(sessions.values())) session.close();
  sessions.clear();
  owner.sessions.clear();
}

module.exports = {
  mount,
  unmount,
  MuxSession,
  MuxStream,
  WebSocketTransport,
  GRPCTransport,
  openMux,
  muxOpen,
  muxFeed,
  muxClose,
  authenticateUpgrade,
  upgrade,
  handleDuplexFrame,
  handleGRPCStream,
  isStreamRequest,
  handleHTTP,
  handleUnaryFrame,
  sessions,
};
