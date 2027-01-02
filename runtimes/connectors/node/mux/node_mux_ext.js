'use strict';

const crypto = require('crypto');
const net = require('net');
const dns = require('dns');
const zlib = require('zlib');
const childProcess = require('child_process');
const os = require('os');
const fs = require('fs');

const STATELESS_MIN = 76;
const DUPLEX_UP_HDR = 52;
const SESS_HDR = 9;
const TAG_SIZE = 16;
const SESS_MIN = 25;
const MAX_FRAME_PAYLOAD = 1048576;
const MAX_WIRE_FRAME = STATELESS_MIN + MAX_FRAME_PAYLOAD;
const PROTOCOL_VER = 5;
const COALESCE_MAX_BYTES = 262144;

const SUITE_AES_GCM = 1;
const SUITE_AES_CTR_HMAC = 2;
const SUITE_CHACHA_POLY = 3;

const MODE_UNARY = 0;
const MODE_HANDSHAKE = 1;
const MODE_OPEN = 2;
const MODE_DATA = 3;
const MODE_WINDOW = 4;
const MODE_CLOSE = 5;
const MODE_RESET = 6;
const MODE_KEEPALIVE = 7;
const MODE_POLICY = 8;

const STATELESS_FLAG_RESP = 0x01;
const STATELESS_FLAG_ERR = 0x10;
const STATELESS_FLAG_BOOTSTRAP = 0x20;
const STATELESS_FLAG_DUPLEX = 0x40;

const SESS_FLAG_RESP = 0x01;
const SESS_FLAG_FIN = 0x02;
const SESS_FLAG_ERR = 0x04;
const SESS_FLAG_GZIP = 0x08;

const ERR_PROTOCOL = 0x0001;
const ERR_INVALID_ARG = 0x0002;
const ERR_UNSUPPORTED = 0x0003;
const ERR_DENIED = 0x0004;
const ERR_DNS_FAILED = 0x0005;
const ERR_CONNECT_TIMEOUT = 0x0006;
const ERR_CONNECT_REFUSED = 0x0007;
const ERR_NET_UNREACH = 0x0008;
const ERR_HOST_UNREACH = 0x0009;
const ERR_CONNECT_FAILED = 0x000A;
const ERR_CONN_RESET = 0x000B;
const ERR_IO_FAILED = 0x000C;
const ERR_IDLE_TIMEOUT = 0x000D;
const ERR_STREAM_LIMIT = 0x000E;
const ERR_BUSY = 0x000F;
const ERR_RESOURCE = 0x0010;
const ERR_CLOSED = 0x0013;
const ERR_POLICY_EPOCH = 0x0016;
const ERR_WINDOW = 0x0017;

const RUNTIME_TIER_NODE16 = 7;
const MUX_HELLO_FLAGS = 0x003F;
const PTY_SUB_READY = 0x00;
const PTY_SUB_INPUT = 0x01;
const PTY_SUB_OUTPUT = 0x01;
const PTY_SUB_RESIZE = 0x02;
const PTY_SUB_EXIT = 0x02;
const PTY_SUB_SIGNAL = 0x03;
const PTY_FLAG_ALLOW_PIPE = 0x01;
const DEF_MAX_TOTAL = 128;
const DEF_RESERVED_ADMIN = 8;
const DEF_MAX_TUNNEL = 64;
const DEF_INIT_WIN = 16777216;
const DEF_MAX_WIN = 33554432;
const MAX_WIN_HARD = 33554432;
const DEF_SESSION_BUF = 1073741824;
const DEF_MAX_CONNECT = 16;
const DEF_MAX_CHUNK = 65536;
const UPLOAD_RECEIVE_WINDOW = 32 * 1024 * 1024;
const UPLOAD_WINDOW_THRESHOLD = 1024 * 1024;

const PUMP_BUDGET_BYTES = 1024 * 1024;
const PUMP_BUDGET_NS = 2000000n;
const SOCKET_PAUSE_HI = 8 * 1024 * 1024;
const SOCKET_RESUME_LO = 4 * 1024 * 1024;
const MAX_RESET_MSG = 8192;
const DUPLEX_REORDER_CAP = 24;
const DUPLEX_CLOSE_SEQ = 0xffffffffffffffffn;
const SLAB_SIZE = 1024 * 1024;

const streamUnpack = owner.streamUnpack.bind(owner);
const streamPack = owner.streamPack.bind(owner);
const unpackDuplexUplink = owner.unpackDuplexUplink.bind(owner);
const deriveDuplexInitLenMask = owner.deriveDuplexInitLenMask.bind(owner);
const deriveSessionKeys = owner.deriveSessionKeys.bind(owner);
const sealAEAD = owner.sealAEAD.bind(owner);
const openAEAD = owner.openAEAD.bind(owner);
const streamDecode = owner.streamDecode;
const streamEncode = owner.streamEncode;
const streamNonce = owner.streamNonce.bind(owner);

const sessions = new Map();
let mountedServer = null;
let upgradeHandler = null;
let closeHandler = null;
let origServerClose = null;
let serverCloseWrapper = null;
let closeHookActive = false;
let capturedListeners = [];
let initialListeners = [];

let activeSlab = Buffer.allocUnsafe(SLAB_SIZE);
let slabOff = 0;

function allocPooled(size) {
  if (size > SLAB_SIZE >>> 1) return Buffer.allocUnsafe(size);
  if (slabOff + size > SLAB_SIZE) {
    activeSlab = Buffer.allocUnsafe(SLAB_SIZE);
    slabOff = 0;
  }
  const view = activeSlab.subarray(slabOff, slabOff + size);
  slabOff += size;
  return view;
}

function noop() {}

function text(value, fallback) {
  if (value === undefined || value === null) return fallback || '';
  return Buffer.isBuffer(value) ? value.toString('utf8') : String(value);
}

function number(value, fallback) {
  if (typeof value === 'number') return value;
  if (typeof value === 'bigint') return Number(value);
  const parsed = Number(text(value, ''));
  return Number.isSafeInteger(parsed) ? parsed : fallback;
}

function bool(v) {
  return v === true || v === 1 || v === '1' || v === 'true';
}

function clamp(v, lo, hi) {
  return v < lo ? lo : (v > hi ? hi : v);
}

const SEEN_BITMAP = new Uint32Array(8);
function likelyCompressible(buf) {
  if (!buf || buf.length < 1024) return false;
  SEEN_BITMAP.fill(0);
  const mid = (buf.length - 128) >>> 1;
  for (let i = 0; i < 256; i++) {
    const v = buf[i < 128 ? i : mid + i - 128];
    SEEN_BITMAP[v >>> 5] |= 1 << (v & 31);
  }
  let distinct = 0;
  for (let i = 0; i < 8; i++) {
    let x = SEEN_BITMAP[i] >>> 0;
    x = x - ((x >>> 1) & 0x55555555);
    x = (x & 0x33333333) + ((x >>> 2) & 0x33333333);
    distinct += (((x + (x >>> 4)) & 0x0f0f0f0f) * 0x01010101) >>> 24;
  }
  return distinct <= 136;
}

function tryGzipAdaptive(buf) {
  if (!likelyCompressible(buf)) return null;
  try {
    const gz = zlib.gzipSync(buf, { level: 1 });
    return gz.length <= ((buf.length * 85) / 100) ? gz : null;
  } catch (_) {
    return null;
  }
}

function gunzipBounded(buf, maxLen) {
  try {
    return { data: zlib.gunzipSync(buf, { maxOutputLength: maxLen }), code: 0 };
  } catch (err) {
    return { data: null, code: err && err.code === 'ERR_BUFFER_TOO_LARGE' ? ERR_WINDOW : ERR_PROTOCOL };
  }
}

function chooseSuite(rawSuites) {
  let list = [];
  if (Buffer.isBuffer(rawSuites)) {
    for (let i = 0; i < rawSuites.length; i++) list.push(rawSuites[i]);
  } else if (Array.isArray(rawSuites)) {
    for (const s of rawSuites) list.push(number(s, 0));
  }
  if (list.includes(SUITE_AES_GCM)) return SUITE_AES_GCM;
  if (list.includes(SUITE_CHACHA_POLY)) return SUITE_CHACHA_POLY;
  if (list.includes(SUITE_AES_CTR_HMAC)) return SUITE_AES_CTR_HMAC;
  return 0;
}

function makeResetPayload(code, msg) {
  let raw = Buffer.from(String(msg || ''), 'utf8');
  if (raw.length > MAX_RESET_MSG) {
    const suffix = Buffer.from('...[truncated from ' + raw.length + 'B]', 'utf8');
    const keep = Math.max(0, MAX_RESET_MSG - suffix.length);
    raw = Buffer.concat([raw.subarray(0, keep), suffix]);
  }
  const out = allocPooled(2 + raw.length);
  out.writeUInt16BE(code & 0xffff, 0);
  if (raw.length) raw.copy(out, 2);
  return out;
}

function computeSeqNonce(iv, seq, out) {
  iv.copy(out, 0, 0, 12);
  const hi = Number((seq >> 32n) & 0xffffffffn) >>> 0;
  const lo = Number(seq & 0xffffffffn) >>> 0;
  out[4] ^= (hi >>> 24) & 0xff;
  out[5] ^= (hi >>> 16) & 0xff;
  out[6] ^= (hi >>> 8) & 0xff;
  out[7] ^= hi & 0xff;
  out[8] ^= (lo >>> 24) & 0xff;
  out[9] ^= (lo >>> 16) & 0xff;
  out[10] ^= (lo >>> 8) & 0xff;
  out[11] ^= lo & 0xff;
  return out;
}

const ZERO_HDR = Buffer.alloc(SESS_HDR);

function computeHeaderMask(suite, hdrKey, hdrIV, seq, nonceBuf) {
  computeSeqNonce(hdrIV, seq, nonceBuf);
  if (suite === SUITE_AES_GCM || suite === SUITE_AES_CTR_HMAC) {
    const blk = Buffer.allocUnsafe(16);
    nonceBuf.copy(blk, 0, 0, 12);
    blk.writeUInt32BE(1, 12);
    const c = crypto.createCipheriv('aes-128-ecb', hdrKey.subarray(0, 16), null);
    c.setAutoPadding(false);
    return c.update(blk).subarray(0, SESS_HDR);
  }
  const iv = Buffer.allocUnsafe(16);
  iv.writeUInt32LE(1, 0);
  nonceBuf.copy(iv, 4, 0, 12);
  const c = crypto.createCipheriv('chacha20', hdrKey, iv);
  return c.update(ZERO_HDR);
}

class ChunkQueue {
  constructor() {
    this.chunks = [];
    this.head = 0;
    this.offset = 0;
    this.length = 0;
  }

  push(buf) {
    if (!buf || !buf.length) return;
    this.chunks.push(buf);
    this.length += buf.length;
  }

  peekByte(idx) {
    let rem = idx;
    for (let i = this.head; i < this.chunks.length; i++) {
      const c = this.chunks[i];
      const off = i === this.head ? this.offset : 0;
      const avail = c.length - off;
      if (rem < avail) return c[off + rem];
      rem -= avail;
    }
    return -1;
  }

  peekUInt16BE(idx) {
    return (this.peekByte(idx) << 8) | this.peekByte(idx + 1);
  }

  peekUInt32BE(idx) {
    return (((this.peekByte(idx) << 24) | (this.peekByte(idx + 1) << 16) | (this.peekByte(idx + 2) << 8) | this.peekByte(idx + 3)) >>> 0);
  }

  peekBigUInt64BE(idx) {
    const hi = BigInt(this.peekUInt32BE(idx));
    const lo = BigInt(this.peekUInt32BE(idx + 4));
    return (hi << 32n) | lo;
  }

  consume(n) {
    let rem = n;
    this.length -= n;
    while (rem > 0 && this.head < this.chunks.length) {
      const c = this.chunks[this.head];
      const avail = c.length - this.offset;
      if (rem < avail) {
        this.offset += rem;
        return;
      }
      rem -= avail;
      this.chunks[this.head] = null;
      this.head++;
      this.offset = 0;
    }
    if (this.head > 32 && this.head * 2 >= this.chunks.length) {
      this.chunks = this.chunks.slice(this.head);
      this.head = 0;
    }
    if (this.length === 0) {
      this.chunks = [];
      this.head = 0;
      this.offset = 0;
    }
  }

  read(n) {
    if (n === 0) return Buffer.alloc(0);
    const first = this.chunks[this.head];
    const avail = first.length - this.offset;
    if (n <= avail) {
      const slice = first.subarray(this.offset, this.offset + n);
      this.consume(n);
      return slice;
    }
    const out = Buffer.allocUnsafe(n);
    let pos = 0;
    while (pos < n) {
      const c = this.chunks[this.head];
      const a = c.length - this.offset;
      const take = Math.min(a, n - pos);
      c.copy(out, pos, this.offset, this.offset + take);
      pos += take;
      this.consume(take);
    }
    return out;
  }

  clear() {
    this.chunks = [];
    this.head = 0;
    this.offset = 0;
    this.length = 0;
  }
}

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

// ---- Precompiled Binary Policy Table (POLICY_SYNC) ----

function parseIPv4(ip) {
  const parts = ip.split('.');
  if (parts.length !== 4) return null;
  let v = 0;
  for (let i = 0; i < 4; i++) {
    const n = Number(parts[i]);
    if (!Number.isInteger(n) || n < 0 || n > 255) return null;
    v = ((v << 8) | n) >>> 0;
  }
  return v;
}

function parseIPv6(ip) {
  let s = ip.toLowerCase();
  const zoneIdx = s.indexOf('%');
  if (zoneIdx >= 0) s = s.slice(0, zoneIdx);
  // Handle embedded IPv4 suffix (e.g., ::ffff:192.0.2.1)
  const lastColon = s.lastIndexOf(':');
  if (lastColon >= 0 && s.indexOf('.', lastColon) >= 0) {
    const v4 = parseIPv4(s.slice(lastColon + 1));
    if (v4 === null) return null;
    s = s.slice(0, lastColon + 1) + ((v4 >>> 16) & 0xffff).toString(16) + ':' + (v4 & 0xffff).toString(16);
  }
  const halves = s.split('::');
  if (halves.length > 2) return null;
  const left = halves[0] ? halves[0].split(':') : [];
  const right = halves.length === 2 && halves[1] ? halves[1].split(':') : [];
  const missing = 8 - (left.length + right.length);
  if (halves.length === 1 && missing !== 0) return null;
  if (halves.length === 2 && missing < 0) return null;
  const words = [];
  for (const w of left) {
    const n = parseInt(w, 16);
    if (!Number.isInteger(n) || n < 0 || n > 0xffff) return null;
    words.push(n);
  }
  for (let i = 0; i < missing; i++) words.push(0);
  for (const w of right) {
    const n = parseInt(w, 16);
    if (!Number.isInteger(n) || n < 0 || n > 0xffff) return null;
    words.push(n);
  }
  if (words.length !== 8) return null;
  const bytes = Buffer.allocUnsafe(16);
  for (let i = 0; i < 8; i++) bytes.writeUInt16BE(words[i], i * 2);
  return bytes;
}

function isIPv4MappedV6(b16) {
  for (let i = 0; i < 10; i++) if (b16[i] !== 0) return false;
  return b16[10] === 0xff && b16[11] === 0xff;
}

function matchV4List(v4, list) {
  for (let i = 0; i < list.length; i++) {
    const r = list[i];
    if (((v4 & r.mask) >>> 0) === r.net) return true;
  }
  return false;
}

function matchV6List(b16, list) {
  for (let i = 0; i < list.length; i++) {
    const r = list[i];
    let ok = true;
    const fullBytes = r.prefix >>> 3;
    for (let j = 0; j < fullBytes; j++) {
      if (b16[j] !== r.bytes[j]) { ok = false; break; }
    }
    if (ok && (r.prefix & 7) !== 0) {
      const mask = (0xff << (8 - (r.prefix & 7))) & 0xff;
      if ((b16[fullBytes] & mask) !== (r.bytes[fullBytes] & mask)) ok = false;
    }
    if (ok) return true;
  }
  return false;
}

class PolicyTable {
  constructor() {
    this.epoch = 0;
    this.allowV4 = [];
    this.denyV4 = [];
    this.allowV6 = [];
    this.denyV6 = [];
    this.allowPort = [];
    this.denyPort = [];
    this.flags = 0;
    this.strictIP = false;
    this.strictPort = false;
    this.hasScopedRules = false;
    this.allowlistMode = false;
    this.scopedRules = [];
  }

  static decode(buf) {
    if (!Buffer.isBuffer(buf) || buf.length < 14) return null;
    let off = 0;
    const p = new PolicyTable();
    p.epoch = buf.readUInt16BE(off); off += 2;

    const readV4 = () => {
      if (off + 2 > buf.length) return null;
      const cnt = buf.readUInt16BE(off); off += 2;
      if (off + cnt * 5 > buf.length) return null;
      const out = [];
      for (let i = 0; i < cnt; i++) {
        const ip = buf.readUInt32BE(off);
        const prefix = buf[off + 4];
        off += 5;
        if (prefix > 32) return null;
        const mask = prefix === 0 ? 0 : ((0xffffffff << (32 - prefix)) >>> 0);
        out.push({ net: (ip & mask) >>> 0, mask });
      }
      return out;
    };

    const readV6 = () => {
      if (off + 2 > buf.length) return null;
      const cnt = buf.readUInt16BE(off); off += 2;
      if (off + cnt * 17 > buf.length) return null;
      const out = [];
      for (let i = 0; i < cnt; i++) {
        const bytes = Buffer.from(buf.subarray(off, off + 16));
        const prefix = buf[off + 16];
        off += 17;
        if (prefix > 128) return null;
        out.push({ bytes, prefix });
      }
      return out;
    };

    const readPorts = () => {
      if (off + 2 > buf.length) return null;
      const cnt = buf.readUInt16BE(off); off += 2;
      if (off + cnt * 4 > buf.length) return null;
      const out = [];
      for (let i = 0; i < cnt; i++) {
        const lo = buf.readUInt16BE(off);
        const hi = buf.readUInt16BE(off + 2);
        off += 4;
        if (lo > hi) return null;
        out.push({ lo, hi });
      }
      return out;
    };

    p.allowV4 = readV4(); if (!p.allowV4) return null;
    p.denyV4 = readV4(); if (!p.denyV4) return null;
    p.allowV6 = readV6(); if (!p.allowV6) return null;
    p.denyV6 = readV6(); if (!p.denyV6) return null;
    p.allowPort = readPorts(); if (!p.allowPort) return null;
    p.denyPort = readPorts(); if (!p.denyPort) return null;
    let flags = 0;
    if (off < buf.length) {
      flags = buf[off++];
      p.flags = flags;
      p.strictIP = (flags & 1) !== 0;
      p.strictPort = (flags & 2) !== 0;
      p.hasScopedRules = (flags & 4) !== 0;
      p.allowlistMode = (flags & 8) !== 0;
    }
    if (p.hasScopedRules) {
      if (off + 2 > buf.length) return null;
      const ruleCount = buf.readUInt16BE(off); off += 2;
      p.scopedRules = [];
      for (let i = 0; i < ruleCount; i++) {
        if (off + 1 > buf.length) return null;
        const hdr = buf[off++];
        const action = (hdr & 1) !== 0 ? 'allow' : 'deny';
        const kind = (hdr >>> 1) & 7;
        let target;
        if (kind === 0) {
          target = { kind: 0 };
        } else if (kind === 1) {
          if (off + 5 > buf.length) return null;
          const ip = buf.readUInt32BE(off);
          const prefix = buf[off + 4];
          off += 5;
          if (prefix > 32) return null;
          const mask = prefix === 0 ? 0 : ((0xffffffff << (32 - prefix)) >>> 0);
          target = { kind: 1, net: (ip & mask) >>> 0, mask };
        } else if (kind === 2) {
          if (off + 17 > buf.length) return null;
          const bytes = Buffer.from(buf.subarray(off, off + 16));
          const prefix = buf[off + 16];
          off += 17;
          if (prefix > 128) return null;
          target = { kind: 2, bytes, prefix };
        } else if (kind === 3 || kind === 4) {
          if (off + 1 > buf.length) return null;
          const len = buf[off++];
          if (len < 1 || len > 253 || off + len > buf.length) return null;
          for (let j = 0; j < len; j++) {
            const c = buf[off + j];
            if (c <= 0x20 || c >= 0x7f) return null;
          }
          const suffix = buf.toString('ascii', off, off + len).toLowerCase();
          off += len;
          target = { kind, suffix };
        } else {
          return null;
        }
        if (off + 2 > buf.length) return null;
        const portCount = buf.readUInt16BE(off); off += 2;
        if (off + portCount * 4 > buf.length) return null;
        const ports = [];
        for (let j = 0; j < portCount; j++) {
          const lo = buf.readUInt16BE(off);
          const hi = buf.readUInt16BE(off + 2);
          off += 4;
          if (lo > hi) return null;
          ports.push({ lo, hi });
        }
        p.scopedRules.push({ action, target, ports });
      }
    }
    if (off !== buf.length) return null;
    return p;
  }

  allowPortNum(port) {
    for (let i = 0; i < this.denyPort.length; i++) {
      if (port >= this.denyPort[i].lo && port <= this.denyPort[i].hi) return false;
    }
    if (this.allowPort.length > 0 || this.strictPort) {
      for (let i = 0; i < this.allowPort.length; i++) {
        if (port >= this.allowPort[i].lo && port <= this.allowPort[i].hi) return true;
      }
      return false;
    }
    return true;
  }

  allowIP(ipStr) {
    const ipVer = net.isIP(ipStr);
    const hasAllow = this.strictIP || this.allowV4.length > 0 || this.allowV6.length > 0;
    if (ipVer === 4) {
      const v4 = parseIPv4(ipStr);
      if (v4 === null) return false;
      const mapped = Buffer.alloc(16);
      mapped[10] = 0xff; mapped[11] = 0xff;
      mapped.writeUInt32BE(v4, 12);
      if (matchV4List(v4, this.denyV4) || matchV6List(mapped, this.denyV6)) return false;
      if (!hasAllow) return true;
      return matchV4List(v4, this.allowV4) || matchV6List(mapped, this.allowV6);
    }
    if (ipVer === 6) {
      const v6 = parseIPv6(ipStr);
      if (!v6) return false;
      const mappedV4 = isIPv4MappedV6(v6) ? v6.readUInt32BE(12) : null;
      if (matchV6List(v6, this.denyV6)) return false;
      if (mappedV4 !== null && matchV4List(mappedV4, this.denyV4)) return false;
      if (!hasAllow) return true;
      if (matchV6List(v6, this.allowV6)) return true;
      if (mappedV4 !== null && matchV4List(mappedV4, this.allowV4)) return true;
      return false;
    }
    return false;
  }

  _matchScopedRule(rule, hostLower, ipInfo, port) {
    if (rule.ports.length > 0) {
      let portMatched = false;
      for (let i = 0; i < rule.ports.length; i++) {
        if (port >= rule.ports[i].lo && port <= rule.ports[i].hi) {
          portMatched = true;
          break;
        }
      }
      if (!portMatched) return false;
    }
    const target = rule.target;
    if (target.kind === 0) return true;
    if (target.kind === 3) return hostLower !== '' && hostLower === target.suffix;
    if (target.kind === 4) {
      return hostLower !== '' && (hostLower === target.suffix || hostLower.endsWith('.' + target.suffix));
    }
    if (!ipInfo) return false;
    if (target.kind === 1) {
      const v4 = ipInfo.v4 !== null ? ipInfo.v4 : ipInfo.mappedV4;
      return v4 !== null && matchV4List(v4, [target]);
    }
    if (target.kind === 2) {
      let v6 = ipInfo.v6;
      if (!v6 && ipInfo.v4 !== null) {
        v6 = Buffer.alloc(16);
        v6[10] = 0xff;
        v6[11] = 0xff;
        v6.writeUInt32BE(ipInfo.v4, 12);
      }
      return v6 !== null && matchV6List(v6, [target]);
    }
    return false;
  }

  allowTarget(host, ipStr, port) {
    if (!this.hasScopedRules) {
      return this.allowPortNum(port) && this.allowIP(ipStr);
    }
    const ipVer = net.isIP(ipStr);
    let ipInfo = null;
    if (ipVer === 4) {
      const v4 = parseIPv4(ipStr);
      if (v4 === null) return false;
      ipInfo = { v4, v6: null, mappedV4: null };
    } else if (ipVer === 6) {
      const v6 = parseIPv6(ipStr);
      if (!v6) return false;
      const mappedV4 = isIPv4MappedV6(v6) ? v6.readUInt32BE(12) : null;
      ipInfo = { v4: null, v6, mappedV4 };
    }
    const hostIsIP = net.isIP(host) !== 0;
    const hostLower = hostIsIP ? '' : String(host || '').toLowerCase().replace(/\.$/, '');
    for (let i = 0; i < this.scopedRules.length; i++) {
      const rule = this.scopedRules[i];
      if (rule.action === 'deny' && this._matchScopedRule(rule, hostLower, ipInfo, port)) return false;
    }
    if (!this.allowlistMode) return true;
    let hasTargetAllow = false;
    let hasPortOnlyAllow = false;
    let targetAllowMatched = false;
    let portOnlyAllowMatched = false;
    for (let i = 0; i < this.scopedRules.length; i++) {
      const rule = this.scopedRules[i];
      if (rule.action !== 'allow') continue;
      if (rule.target.kind === 0) {
        hasPortOnlyAllow = true;
        if (rule.ports.length === 0 || this._matchScopedRule(rule, '', null, port)) portOnlyAllowMatched = true;
        continue;
      }
      hasTargetAllow = true;
      if (this._matchScopedRule(rule, hostLower, ipInfo, port)) targetAllowMatched = true;
    }
    if (hasTargetAllow && !targetAllowMatched) return false;
    if (hasPortOnlyAllow && !portOnlyAllowMatched) return false;
    if (!hasTargetAllow && !hasPortOnlyAllow) return false;
    return true;
  }
}

function isValidHostASCII(host) {
  if (!host || host.length < 1 || host.length > 253) return false;
  for (let i = 0; i < host.length; i++) {
    const c = host.charCodeAt(i);
    if (c <= 0x20 || c >= 0x7f) return false;
    if (c === 0x2f || c === 0x40 || c === 0x5b || c === 0x5d || c === 0x25) return false; // / @ [ ] %
  }
  return true;
}

function mapErrnoToTunnelCode(err) {
  const c = err && err.code ? err.code : '';
  if (c === 'ECONNREFUSED') return ERR_CONNECT_REFUSED;
  if (c === 'ENETUNREACH') return ERR_NET_UNREACH;
  if (c === 'EHOSTUNREACH') return ERR_HOST_UNREACH;
  if (c === 'ETIMEDOUT') return ERR_CONNECT_TIMEOUT;
  if (c === 'EMFILE' || c === 'ENFILE' || c === 'ENOMEM') return ERR_RESOURCE;
  return ERR_CONNECT_FAILED;
}

async function handleUnaryFrame(wire, nowUnixSec, unpacked) {
  const hdr = unpacked || streamUnpack(wire, nowUnixSec, { rejectFlags: STATELESS_FLAG_BOOTSTRAP | STATELESS_FLAG_DUPLEX });
  if (!hdr) return null;
  if (hdr.mode === MODE_KEEPALIVE) {
    return hdr.plain.length === 0 ? streamPack(MODE_KEEPALIVE, 0, hdr.suite, streamNonce(), hdr.traceID, Buffer.alloc(0)) : null;
  }
  if (hdr.mode !== MODE_UNARY && hdr.mode !== MODE_HANDSHAKE) return null;
  const req = streamDecode(hdr.plain);
  if (!req) return null;
  if (!req.ver && !req.op) {
    return streamPack(hdr.mode, STATELESS_FLAG_ERR, hdr.suite, streamNonce(), hdr.traceID, streamEncode(owner.streamError('invalid_request')));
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
  return streamPack(hdr.mode, response.status === 'error' ? STATELESS_FLAG_ERR : 0, hdr.suite, streamNonce(), hdr.traceID, streamEncode(response));
}

// ---- MuxSession (NNEP/4.0 25B Stateful Frames + 2-Level Fair Time-Sliced Pump) ----

class MuxSession {
  constructor(id, transport) {
    this.id = id;
    this.transport = transport;
    this.streams = new Map();
    this.tunnelCount = 0;
    this.adminCount = 0;
    this.activeConnects = 0;
    this.sessionBufUsed = 0;

    this.stateful = false;
    this.peerCoalesce = false;
    this.peerStreamGzip = false;
    this.sessKeys = null;
    this.sendSeq = 0n;
    this.recvSeq = 0n;
    this._sendNonceBuf = Buffer.allocUnsafe(12);
    this._recvNonceBuf = Buffer.allocUnsafe(12);
    this._sendHdrNonceBuf = Buffer.allocUnsafe(12);
    this._recvHdrNonceBuf = Buffer.allocUnsafe(12);
    this._recvPlainHdrBuf = Buffer.allocUnsafe(SESS_HDR);

    this.maxTotalStreams = DEF_MAX_TOTAL;
    this.reservedAdminStreams = DEF_RESERVED_ADMIN;
    this.maxTunnelStreams = DEF_MAX_TUNNEL;
    this.initialWindow = DEF_INIT_WIN;
    this.maxWindow = DEF_MAX_WIN;
    this.sessionBufferBytes = DEF_SESSION_BUF;
    this.maxConnectConcurrency = DEF_MAX_CONNECT;
    this.maxChunkBytes = DEF_MAX_CHUNK;
    this.policy = new PolicyTable();

    this.ctrlQueue = [];
    this.activeStreams = [];
    this.activeSet = new Set();
    this.pumpScheduled = false;
    this.pumping = false;
    this.drainHooked = false;

    // HTTPDuplex uplink reorder buffer
    this.nextBatchSeq = 0n;
    this.reorderBuf = new Map();

    this.closed = false;
    this.idleTimer = setTimeout(() => this.close(), 60000);
    this.idleTimer.unref();
    this.transport.onClose = () => this.close();
    if (Object.prototype.hasOwnProperty.call(this.transport, 'onFrame')) {
      this.transport.onFrame = (wire) => this.feed(wire, Math.floor(Date.now() / 1000));
    }
  }

  activateSessionKeys(sessKeys) {
    this.sessKeys = sessKeys;
    this.stateful = true;
    this.sendSeq = 0n;
    this.recvSeq = 0n;
  }

  _packStateful(mode, flags, streamID, plain) {
    const hdr = allocPooled(SESS_HDR);
    hdr[0] = ((mode & 15) << 4) | (flags & 15);
    hdr.writeUInt32BE(streamID >>> 0, 1);
    hdr.writeUInt32BE(plain.length >>> 0, 5);
    const seq = this.sendSeq++;
    const mask = computeHeaderMask(this.sessKeys.suite, this.sessKeys.e2cHdr, this.sessKeys.e2cHdrIV, seq, this._sendHdrNonceBuf);
    for (let i = 0; i < SESS_HDR; i++) hdr[i] ^= mask[i];
    const nonce = computeSeqNonce(this.sessKeys.e2cIV, seq, this._sendNonceBuf);
    const { ct, tag } = sealAEAD(this.sessKeys.suite, this.sessKeys.e2cEnc, this.sessKeys.e2cMac, nonce, hdr, plain, true);
    const frame = allocPooled(SESS_HDR + ct.length + TAG_SIZE);
    hdr.copy(frame, 0);
    if (ct.length) ct.copy(frame, SESS_HDR);
    tag.copy(frame, SESS_HDR + ct.length);
    return frame;
  }

  _unpackStatefulAt(wire, off) {
    if (!Buffer.isBuffer(wire) || wire.length - off < SESS_MIN) return null;
    const seq = this.recvSeq;
    const mask = computeHeaderMask(this.sessKeys.suite, this.sessKeys.c2eHdr, this.sessKeys.c2eHdrIV, seq, this._recvHdrNonceBuf);
    const plainHdr = this._recvPlainHdrBuf;
    for (let i = 0; i < SESS_HDR; i++) plainHdr[i] = wire[off + i] ^ mask[i];
    const typeFlags = plainHdr[0];
    const mode = typeFlags >>> 4;
    const flags = typeFlags & 15;
    if ((flags & SESS_FLAG_RESP) !== 0 || mode > MODE_POLICY) return null;
    const streamID = plainHdr.readUInt32BE(1);
    const plen = plainHdr.readUInt32BE(5);
    const frameLen = SESS_MIN + plen;
    if (plen > MAX_FRAME_PAYLOAD || off + frameLen > wire.length) return null;
    const nonce = computeSeqNonce(this.sessKeys.c2eIV, seq, this._recvNonceBuf);
    const aad = wire.subarray(off, off + SESS_HDR);
    const ct = wire.subarray(off + SESS_HDR, off + SESS_HDR + plen);
    const tag = wire.subarray(off + SESS_HDR + plen, off + frameLen);
    const plain = openAEAD(this.sessKeys.suite, this.sessKeys.c2eEnc, this.sessKeys.c2eMac, nonce, aad, ct, tag, true);
    if (plain === null) return null;
    this.recvSeq = seq + 1n;
    return { mode, flags, streamID, plain, frameLen };
  }

  _unpackStateful(wire) {
    const f = this._unpackStatefulAt(wire, 0);
    return f && f.frameLen === wire.length ? f : null;
  }

  sendControl(mode, flags, streamID, plain) {
    if (this.closed || !this.stateful) return false;
    this.ctrlQueue.push({ mode, flags: (flags || 0) | SESS_FLAG_RESP, streamID: streamID >>> 0, plain: plain || Buffer.alloc(0) });
    this.schedulePump();
    return true;
  }

  enqueueStream(stream) {
    if (this.closed || !this.stateful || this.activeSet.has(stream)) return;
    this.activeSet.add(stream);
    this.activeStreams.push(stream);
    this.schedulePump();
  }

  schedulePump() {
    if (this.closed || this.pumping || this.pumpScheduled) return;
    if (this.isBackpressured()) {
      this._hookDrain();
      return;
    }
    this.pumpScheduled = true;
    setImmediate(() => {
      this.pumpScheduled = false;
      this.pump();
    });
  }

  _hookDrain() {
    if (this.drainHooked || this.closed) return;
    this.drainHooked = true;
    this.waitDrain().then(() => {
      this.drainHooked = false;
      if (!this.closed) this.pump();
    });
  }

  pump() {
    if (this.closed || !this.stateful || this.pumping) return;
    this.pumping = true;
    const hasCork = typeof this.transport.cork === 'function';
    if (hasCork) this.transport.cork();
    let sentBytes = 0;
    const startNs = process.hrtime.bigint();
    const coalesce = this.peerCoalesce;
    let coalesceParts = null;
    let coalesceBytes = 0;
    const emitWire = (wire) => {
      if (!coalesce) {
        this.transport.write(wire);
        return;
      }
      if (coalesceBytes > 0 && coalesceBytes + wire.length > COALESCE_MAX_BYTES) {
        this.transport.write(coalesceParts.length === 1 ? coalesceParts[0] : Buffer.concat(coalesceParts, coalesceBytes));
        coalesceParts = null;
        coalesceBytes = 0;
      }
      if (!coalesceParts) coalesceParts = [];
      // Copy out of shared activeSlab only if more chunks may reuse slab before flush
      coalesceParts.push(Buffer.from(wire));
      coalesceBytes += wire.length;
    };
    try {
      while (!this.closed) {
        if (this.ctrlQueue.length) {
          const item = this.ctrlQueue.shift();
          let cflags = item.flags;
          let cplain = item.plain;
          if (item.mode === MODE_UNARY && item.streamID === 0 && this.peerStreamGzip && cplain.length >= 1024) {
            const gz = tryGzipAdaptive(cplain);
            if (gz) { cplain = gz; cflags |= SESS_FLAG_GZIP; }
          }
          const wire = this._packStateful(item.mode, cflags, item.streamID, cplain);
          emitWire(wire);
          sentBytes += wire.length;
          if (this.isBackpressured()) {
            this._hookDrain();
            break;
          }
          continue;
        }
        if (!this.activeStreams.length) break;
        if (sentBytes >= PUMP_BUDGET_BYTES || (process.hrtime.bigint() - startNs) >= PUMP_BUDGET_NS) {
          this.pumpScheduled = true;
          setImmediate(() => {
            this.pumpScheduled = false;
            this.pump();
          });
          break;
        }
        const stream = this.activeStreams.shift();
        this.activeSet.delete(stream);
        if (stream.closed) continue;
        const maxTake = Math.min(stream.sendWindow, this.maxChunkBytes, Math.max(1, PUMP_BUDGET_BYTES - sentBytes));
        const chunk = stream.popOutboundChunk(maxTake);
        if (chunk && chunk.length) {
          const origLen = chunk.length;
          let payload = chunk;
          let dflags = SESS_FLAG_RESP;
          if (this.peerStreamGzip && origLen >= 1024) {
            if (stream.skipCompressLeft > 0) {
              stream.skipCompressLeft--;
            } else {
              const gz = tryGzipAdaptive(chunk);
              if (gz) {
                payload = gz;
                dflags |= SESS_FLAG_GZIP;
                stream.incompStreak = 0;
              } else if ((stream.incompStreak = (stream.incompStreak || 0) + 1) >= 4) {
                stream.incompStreak = 0;
                stream.skipCompressLeft = 16;
              }
            }
          }
          const wire = this._packStateful(MODE_DATA, dflags, stream.id, payload);
          emitWire(wire);
          sentBytes += origLen;
          stream.onChunkSent(origLen);
        }
        if (stream.hasOutboundWork()) {
          this.activeSet.add(stream);
          this.activeStreams.push(stream);
        } else {
          stream.maybeFinishOutbound();
        }
        if (this.isBackpressured()) {
          this._hookDrain();
          break;
        }
      }
      if (!this.closed && coalesceBytes > 0 && coalesceParts) {
        this.transport.write(coalesceParts.length === 1 ? coalesceParts[0] : Buffer.concat(coalesceParts, coalesceBytes));
      }
    } finally {
      if (hasCork) this.transport.uncork();
      this.pumping = false;
    }
  }

  isBackpressured() {
    return Boolean(this.transport && typeof this.transport.isBackpressured === 'function' && this.transport.isBackpressured());
  }

  waitDrain() {
    if (this.closed || !this.transport || typeof this.transport.waitDrain !== 'function') return Promise.resolve();
    return this.transport.waitDrain();
  }

  feed(wire, now, unpacked) {
    if (this.closed) return false;
    if (!this.stateful) {
      return this._handleSessionOpen(unpacked || streamUnpack(wire, now, { rejectFlags: STATELESS_FLAG_BOOTSTRAP | STATELESS_FLAG_DUPLEX }));
    }
    if (!Buffer.isBuffer(wire) || wire.length < SESS_MIN) {
      this.close();
      return false;
    }
    let off = 0;
    while (off < wire.length) {
      const frame = this._unpackStatefulAt(wire, off);
      if (!frame) {
        this.close();
        return false;
      }
      if (!this._dispatchStatefulFrame(frame)) return false;
      off += frame.frameLen;
    }
    return true;
  }

  _feedSingleFrame(wire) {
    const frame = this._unpackStateful(wire);
    if (!frame) {
      this.close();
      return false;
    }
    return this._dispatchStatefulFrame(frame);
  }

  _dispatchStatefulFrame(frame) {
    this.touchIdle();
    if (frame.streamID === 0) {
      return this._handleControlStream(frame);
    }
    if (frame.mode === MODE_OPEN) {
      return this._handleStreamOpen(frame.streamID, frame.plain);
    }
    const stream = this.streams.get(frame.streamID);
    if (!stream) return true;
    if (frame.mode === MODE_DATA) {
      let data = frame.plain;
      if ((frame.flags & SESS_FLAG_GZIP) && data.length > 0) {
        const remCap = Math.min(MAX_FRAME_PAYLOAD, Math.max(0, stream.remainingReceiveWindow()));
        if (remCap <= 0) {
          stream.reset(ERR_WINDOW, 'receive window exceeded');
          return true;
        }
        const inf = gunzipBounded(data, remCap);
        if (!inf.data) {
          stream.reset(inf.code, 'gzip decompress failed');
          return true;
        }
        data = inf.data;
      }
      if (!stream.receive(data, Boolean(frame.flags & SESS_FLAG_FIN))) {
        stream.reset(ERR_WINDOW, 'receive window exceeded');
      }
      return true;
    }
    if (frame.mode === MODE_WINDOW && frame.plain.length === 4) {
      stream.credit(frame.plain.readUInt32BE(0));
      return true;
    }
    if (frame.mode === MODE_CLOSE) {
      stream.remoteClose();
      return true;
    }
    if (frame.mode === MODE_RESET) {
      stream.abort();
      this.release(stream);
      return true;
    }
    return false;
  }

  _handleSessionOpen(hdr) {
    if (!hdr || hdr.mode !== MODE_HANDSHAKE) {
      this.close();
      return false;
    }
    const req = streamDecode(hdr.plain);
    if (!req || text(req.op) !== 'session_open' || !Buffer.isBuffer(req.client_salt) || req.client_salt.length !== 16) {
      this.close();
      return false;
    }
    const suite = chooseSuite(req.suites);
    if (!suite) {
      this.close();
      return false;
    }
    const respObj = { status: 'ok', suite, server_salt: crypto.randomBytes(16) };
    if (Buffer.isBuffer(req.mux_hello) && req.mux_hello.length > 0) {
      const helloResp = this._applyMuxHello(req.mux_hello);
      if (!helloResp) {
        this.close();
        return false;
      }
      respObj.mux_hello = helloResp;
    }
    if (Buffer.isBuffer(req.policy) && req.policy.length > 0) {
      const parsed = PolicyTable.decode(req.policy);
      if (!parsed) {
        this.close();
        return false;
      }
      this.policy = parsed;
      respObj.policy_epoch = parsed.epoch;
    }
    const sessKeys = deriveSessionKeys(req.client_salt, respObj.server_salt, suite);
    const respWire = streamPack(
      MODE_HANDSHAKE,
      STATELESS_FLAG_RESP,
      hdr.suite,
      streamNonce(),
      hdr.traceID,
      streamEncode(respObj)
    );
    this.transport.write(respWire);
    this.activateSessionKeys(sessKeys);
    this.touchIdle();
    return true;
  }

  _handleControlStream(frame) {
    if (frame.mode === MODE_KEEPALIVE) {
      if (frame.plain.length !== 0) return false;
      return this.sendControl(MODE_KEEPALIVE, 0, 0, Buffer.alloc(0));
    }
    if (frame.mode === MODE_HANDSHAKE) {
      return this._handleMuxHello(frame.plain);
    }
    if (frame.mode === MODE_POLICY) {
      return this._handlePolicySync(frame.plain);
    }
    if (frame.mode === MODE_UNARY) {
      let plain = frame.plain;
      if ((frame.flags & SESS_FLAG_GZIP) !== 0) {
        const inf = gunzipBounded(plain, MAX_FRAME_PAYLOAD + 4);
        if (!inf.data) return false;
        plain = inf.data;
      }
      if (plain.length < 5) return false;
      const reqID = plain.readUInt32BE(0);
      const req = streamDecode(plain.subarray(4));
      if (!req) return false;
      const syntheticHdr = { mode: MODE_UNARY, flags: frame.flags, streamID: 0 };
      const reply = (res) => {
        const out = res || owner.streamError('exec_failed');
        out.boot_instance_id = owner.bootInstanceID;
        const body = streamEncode(out);
        const payload = allocPooled(4 + body.length);
        payload.writeUInt32BE(reqID >>> 0, 0);
        body.copy(payload, 4);
        this.sendControl(MODE_UNARY, out.status === 'error' ? SESS_FLAG_ERR : 0, 0, payload);
      };
      if (text(req.op) === 'plugin_exec') {
        Promise.resolve()
          .then(() => owner.context.run({ connector: owner, header: syntheticHdr, request: req }, () => owner.pluginExecAsync(req)))
          .then(reply)
          .catch(() => reply(owner.streamError('exec_failed')));
        return true;
      }
      let response;
      try { response = owner.streamDispatch(req, syntheticHdr); }
      catch (_) { response = owner.streamError('exec_failed'); }
      reply(response);
      return true;
    }
    return false;
  }

  _applyMuxHello(plain) {
    if (!Buffer.isBuffer(plain) || plain.length !== 29) return null;
    const ver = plain.readUInt16BE(0);
    if (ver !== PROTOCOL_VER) return null;
    const peerFlags = plain.readUInt16BE(3);
    const effFlags = MUX_HELLO_FLAGS & peerFlags;
    this.peerCoalesce = (this.transport instanceof WebSocketTransport) && ((effFlags & 0x0004) !== 0);
    this.peerStreamGzip = (effFlags & 0x0010) !== 0;
    const reqMaxTotal = plain.readUInt16BE(5);
    const reqReserved = plain.readUInt16BE(7);
    const reqMaxTunnel = plain.readUInt16BE(9);
    const reqInitWin = plain.readUInt32BE(11);
    const reqMaxWin = plain.readUInt32BE(15);
    const reqSessBuf = plain.readUInt32BE(19);
    const reqMaxConn = plain.readUInt16BE(23);
    const reqMaxChunk = plain.readUInt32BE(25);

    this.maxTotalStreams = clamp(Math.min(reqMaxTotal || DEF_MAX_TOTAL, DEF_MAX_TOTAL), 1, DEF_MAX_TOTAL);
    this.reservedAdminStreams = this.maxTotalStreams > 1 ? clamp(reqReserved || DEF_RESERVED_ADMIN, 1, this.maxTotalStreams - 1) : 0;
    const maxAllowedTunnel = Math.max(1, this.maxTotalStreams - this.reservedAdminStreams);
    this.maxTunnelStreams = clamp(Math.min(reqMaxTunnel || DEF_MAX_TUNNEL, maxAllowedTunnel), 1, maxAllowedTunnel);
    this.initialWindow = clamp(reqInitWin || DEF_INIT_WIN, 16384, MAX_WIN_HARD);
    this.maxWindow = clamp(Math.max(this.initialWindow, reqMaxWin || DEF_MAX_WIN), this.initialWindow, MAX_WIN_HARD);
    this.sessionBufferBytes = clamp(reqSessBuf || DEF_SESSION_BUF, this.initialWindow, 1073741824);
    this.maxConnectConcurrency = clamp(reqMaxConn || DEF_MAX_CONNECT, 1, 64);
    this.maxChunkBytes = clamp(reqMaxChunk || DEF_MAX_CHUNK, 4096, 262144);

    const resp = Buffer.allocUnsafe(29);
    resp.writeUInt16BE(PROTOCOL_VER, 0);
    resp[2] = RUNTIME_TIER_NODE16;
    resp.writeUInt16BE(MUX_HELLO_FLAGS, 3);
    resp.writeUInt16BE(this.maxTotalStreams, 5);
    resp.writeUInt16BE(this.reservedAdminStreams, 7);
    resp.writeUInt16BE(this.maxTunnelStreams, 9);
    resp.writeUInt32BE(this.initialWindow, 11);
    resp.writeUInt32BE(this.maxWindow, 15);
    resp.writeUInt32BE(this.sessionBufferBytes, 19);
    resp.writeUInt16BE(this.maxConnectConcurrency, 23);
    resp.writeUInt32BE(this.maxChunkBytes, 25);
    return resp;
  }

  _handleMuxHello(plain) {
    const resp = this._applyMuxHello(plain);
    if (!resp) return false;
    return this.sendControl(MODE_HANDSHAKE, 0, 0, resp);
  }

  _handlePolicySync(plain) {
    const parsed = PolicyTable.decode(plain);
    if (!parsed) return false;
    this.policy = parsed;
    const ack = allocPooled(2);
    ack.writeUInt16BE(parsed.epoch & 0xffff, 0);
    return this.sendControl(MODE_POLICY, 0, 0, ack);
  }

  _sendStreamReset(streamID, code, msg) {
    this.sendControl(MODE_RESET, SESS_FLAG_ERR, streamID, makeResetPayload(code, msg));
  }

  _handleStreamOpen(streamID, plain) {
    if (this.streams.has(streamID)) {
      this._sendStreamReset(streamID, ERR_PROTOCOL, 'duplicate stream id');
      return true;
    }
    if (!plain || plain.length < 2) {
      this._sendStreamReset(streamID, ERR_PROTOCOL, 'empty stream open');
      return true;
    }
    const targetType = plain[0];
    if (targetType === 0x00) {
      if (this.streams.size >= this.maxTotalStreams) {
        this._sendStreamReset(streamID, ERR_STREAM_LIMIT, 'stream limit exceeded');
        return true;
      }
      const targetLen = plain[1];
      if (2 + targetLen > plain.length) {
        this._sendStreamReset(streamID, ERR_PROTOCOL, 'truncated generic stream open');
        return true;
      }
      const target = plain.toString('utf8', 2, 2 + targetLen);
      let args = Object.create(null);
      if (2 + targetLen < plain.length) {
        args = streamDecode(plain.subarray(2 + targetLen));
        if (!args) {
          this._sendStreamReset(streamID, ERR_PROTOCOL, 'invalid generic stream args');
          return true;
        }
      }
      const stream = new GenericStream(this, streamID, target, args);
      this.streams.set(streamID, stream);
      this.adminCount++;
      clearTimeout(this.idleTimer);
      stream.start();
      return true;
    }
    if (targetType === 0x01) {
      if (plain.length < 17) {
        this._sendStreamReset(streamID, ERR_PROTOCOL, 'truncated tunnel open');
        return true;
      }
      const ver = plain[1];
      const family = plain[2];
      const port = plain.readUInt16BE(3);
      const epoch = plain.readUInt16BE(5);
      const connectTimeoutMs = plain.readUInt32BE(7);
      const idleTimeoutMs = plain.readUInt32BE(11);
      const hostLen = plain[15];
      if (ver !== 1 || 16 + hostLen !== plain.length) {
        this._sendStreamReset(streamID, ERR_PROTOCOL, 'invalid tunnel open header');
        return true;
      }
      const host = plain.toString('ascii', 16, 16 + hostLen);
      if ((family !== 0 && family !== 4 && family !== 6) || port < 1 || port > 65535 || !isValidHostASCII(host)) {
        this._sendStreamReset(streamID, ERR_INVALID_ARG, 'invalid tunnel host/port/family');
        return true;
      }
      if (connectTimeoutMs < 1000 || connectTimeoutMs > 30000 || (idleTimeoutMs !== 0 && (idleTimeoutMs < 10000 || idleTimeoutMs > 86400000))) {
        this._sendStreamReset(streamID, ERR_INVALID_ARG, 'invalid tunnel timeout');
        return true;
      }
      if (epoch !== this.policy.epoch) {
        this._sendStreamReset(streamID, ERR_POLICY_EPOCH, 'policy epoch mismatch');
        return true;
      }
      const freeForAdmin = Math.max(0, this.reservedAdminStreams - this.adminCount);
      if (this.streams.size >= this.maxTotalStreams || this.tunnelCount >= this.maxTunnelStreams || (this.maxTotalStreams - this.streams.size) <= freeForAdmin) {
        this._sendStreamReset(streamID, ERR_STREAM_LIMIT, 'tunnel stream limit exceeded');
        return true;
      }
      if (this.activeConnects >= this.maxConnectConcurrency) {
        this._sendStreamReset(streamID, ERR_BUSY, 'connect concurrency limit exceeded');
        return true;
      }
      if (this.sessionBufUsed + this.initialWindow > this.sessionBufferBytes) {
        this._sendStreamReset(streamID, ERR_BUSY, 'session buffer budget exceeded');
        return true;
      }
      if (!this.policy.hasScopedRules && !this.policy.allowPortNum(port)) {
        this._sendStreamReset(streamID, ERR_DENIED, 'target port denied by policy');
        return true;
      }
      const stream = new TunnelStream(this, streamID, { family, port, host, connectTimeoutMs, idleTimeoutMs });
      this.streams.set(streamID, stream);
      this.tunnelCount++;
      this.sessionBufUsed += stream.reservedBudget;
      clearTimeout(this.idleTimer);
      stream.start();
      return true;
    }
    if (targetType === 0x02) {
      if ((streamID & 1) === 0) {
        this._sendStreamReset(streamID, ERR_PROTOCOL, 'client stream id must be odd');
        return true;
      }
      if (this.streams.size >= this.maxTotalStreams) {
        this._sendStreamReset(streamID, ERR_STREAM_LIMIT, 'stream limit exceeded');
        return true;
      }
      if (plain.length < 14) {
        this._sendStreamReset(streamID, ERR_PROTOCOL, 'truncated PTY open');
        return true;
      }
      let off = 1;
      let cols = plain.readUInt16BE(off);
      let rows = plain.readUInt16BE(off + 2);
      off += 4;
      if (cols <= 0) cols = 80;
      if (rows <= 0) rows = 24;
      if (plain.length - off < 2) {
        this._sendStreamReset(streamID, ERR_PROTOCOL, 'truncated PTY shell length');
        return true;
      }
      const shellLen = plain.readUInt16BE(off); off += 2;
      if (plain.length - off < shellLen + 2) {
        this._sendStreamReset(streamID, ERR_PROTOCOL, 'truncated PTY shell');
        return true;
      }
      const shell = shellLen > 0 ? plain.toString('utf8', off, off + shellLen) : '';
      off += shellLen;
      const cwdLen = plain.readUInt16BE(off); off += 2;
      if (plain.length - off < cwdLen + 2) {
        this._sendStreamReset(streamID, ERR_PROTOCOL, 'truncated PTY cwd');
        return true;
      }
      const cwd = cwdLen > 0 ? plain.toString('utf8', off, off + cwdLen) : '';
      off += cwdLen;
      const envCnt = plain.readUInt16BE(off); off += 2;
      const env = Object.create(null);
      for (let i = 0; i < envCnt; i++) {
        if (plain.length - off < 2) {
          this._sendStreamReset(streamID, ERR_PROTOCOL, 'truncated PTY env key length');
          return true;
        }
        const kLen = plain.readUInt16BE(off); off += 2;
        if (plain.length - off < kLen + 2) {
          this._sendStreamReset(streamID, ERR_PROTOCOL, 'truncated PTY env key');
          return true;
        }
        const k = plain.toString('utf8', off, off + kLen); off += kLen;
        const vLen = plain.readUInt16BE(off); off += 2;
        if (plain.length - off < vLen) {
          this._sendStreamReset(streamID, ERR_PROTOCOL, 'truncated PTY env val');
          return true;
        }
        const v = plain.toString('utf8', off, off + vLen); off += vLen;
        env[k] = v;
      }
      if (plain.length - off < 2) {
        this._sendStreamReset(streamID, ERR_PROTOCOL, 'truncated PTY term length');
        return true;
      }
      const termLen = plain.readUInt16BE(off); off += 2;
      if (plain.length - off !== termLen + 1) {
        this._sendStreamReset(streamID, ERR_PROTOCOL, 'PTY term/flags length mismatch');
        return true;
      }
      const term = termLen > 0 ? plain.toString('utf8', off, off + termLen) : 'xterm-256color';
      off += termLen;
      const ptyFlags = plain[off];
      const allowPipeFallback = (ptyFlags & PTY_FLAG_ALLOW_PIPE) !== 0;
      if (!allowPipeFallback) {
        this._sendStreamReset(streamID, ERR_UNSUPPORTED, 'native PTY helper unavailable and pipe fallback disabled');
        return true;
      }
      const stream = new PtyStream(this, streamID, { cols, rows, shell, cwd, env, term });
      this.streams.set(streamID, stream);
      this.adminCount++;
      clearTimeout(this.idleTimer);
      stream.start();
      return true;
    }
    this._sendStreamReset(streamID, ERR_PROTOCOL, 'unknown stream target type');
    return true;
  }

  release(stream) {
    if (!this.streams.delete(stream.id)) return;
    if (stream.isTunnel) {
      this.tunnelCount = Math.max(0, this.tunnelCount - 1);
      this.sessionBufUsed = Math.max(0, this.sessionBufUsed - stream.reservedBudget);
    } else {
      this.adminCount = Math.max(0, this.adminCount - 1);
    }
    this.touchIdle();
  }

  touchIdle() {
    clearTimeout(this.idleTimer);
    if (this.closed || this.streams.size) return;
    this.idleTimer = setTimeout(() => this.close(), 60000);
    this.idleTimer.unref();
  }

  close() {
    if (this.closed) return;
    this.closed = true;
    clearTimeout(this.idleTimer);
    for (const stream of Array.from(this.streams.values())) stream.abort();
    this.streams.clear();
    this.tunnelCount = 0;
    this.adminCount = 0;
    this.sessionBufUsed = 0;
    this.ctrlQueue = [];
    this.activeStreams = [];
    this.activeSet.clear();
    this.reorderBuf.clear();
    sessions.delete(this.id);
    owner.sessions.delete(this.id);
    if (this.transport.close) this.transport.close();
  }
}

// ---- Generic / Plugin Stream (TargetType = 0x00) ----

class GenericStream {
  constructor(session, id, target, args) {
    this.isTunnel = false;
    this.reservedBudget = 0;
    this.session = session;
    this.id = id;
    this.target = target;
    this.args = args;
    this.queue = [];
    this.readOffset = 0;
    this.readBytes = 0;
    this.receiveWindow = session.initialWindow;
    this.windowThreshold = Math.max(65536, session.initialWindow >>> 2);
    this.consumed = 0;
    this.remoteEnded = false;
    this.closed = false;
    this.localEnded = false;
    this.ended = false;
    this.sendWindow = session.initialWindow;
    this.outbound = [];
    this.outboundBytes = 0;
    this.waiters = new Set();
    this.incompStreak = 0;
    this.skipCompressLeft = 0;
  }

  remainingReceiveWindow() {
    return this.receiveWindow - (this.readBytes + this.consumed);
  }

  signal() {
    const waiters = Array.from(this.waiters);
    this.waiters.clear();
    for (const resolve of waiters) resolve();
  }

  wait() {
    return new Promise((resolve) => this.waiters.add(resolve));
  }

  async write(data) {
    const buf = Buffer.isBuffer(data) ? data : Buffer.from(data || '');
    if (!buf.length) return;
    if (this.closed) throw new Error('stream closed');
    this.outbound.push(buf);
    this.outboundBytes += buf.length;
    this.session.enqueueStream(this);
    while (!this.closed && this.outboundBytes > SOCKET_PAUSE_HI) {
      await this.wait();
    }
    if (this.closed) throw new Error('stream closed');
  }

  async end() {
    if (this.closed) return;
    this.ended = true;
    if (this.outboundBytes === 0) {
      this.maybeFinishOutbound();
      return;
    }
    this.session.enqueueStream(this);
    while (!this.closed && !this.localEnded) {
      await this.wait();
    }
  }

  popOutboundChunk(maxLen) {
    if (!this.outbound.length || maxLen <= 0) return null;
    const head = this.outbound[0];
    if (head.length <= maxLen) {
      this.outbound.shift();
      this.outboundBytes -= head.length;
      return head;
    }
    const slice = head.subarray(0, maxLen);
    this.outbound[0] = head.subarray(maxLen);
    this.outboundBytes -= maxLen;
    return slice;
  }

  onChunkSent(n) {
    this.sendWindow -= n;
    if (this.outboundBytes <= SOCKET_RESUME_LO) this.signal();
  }

  hasOutboundWork() {
    return !this.closed && this.outboundBytes > 0 && this.sendWindow > 0;
  }

  maybeFinishOutbound() {
    if (this.localEnded || this.closed || !this.ended || this.outboundBytes > 0) return;
    this.localEnded = true;
    this.session.sendControl(MODE_CLOSE, SESS_FLAG_FIN, this.id, Buffer.alloc(0));
    this.signal();
    if (this.remoteEnded) this.session.release(this);
  }

  credit(increment) {
    if (!increment || increment > 0xffffffff - this.sendWindow) {
      this.reset(ERR_WINDOW, 'send window overflow');
      return;
    }
    this.sendWindow += increment;
    if (this.outboundBytes > 0) this.session.enqueueStream(this);
    this.signal();
  }

  receive(data, fin) {
    if (this.remoteEnded || this.closed || data.length > MAX_FRAME_PAYLOAD || data.length > this.receiveWindow - (this.readBytes + this.consumed)) {
      return false;
    }
    if (data.length) {
      this.queue.push(data);
      this.readBytes += data.length;
    }
    if (fin) this.remoteEnded = true;
    if (this.target === 'echo') {
      const taken = this.take(this.receiveWindow);
      if (taken.length) this.write(taken).catch(noop);
      if (fin) this.end().catch(noop);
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
    if (this.consumed >= this.windowThreshold && !this.closed && !this.remoteEnded) {
      const creditBuf = allocPooled(4);
      creditBuf.writeUInt32BE(this.consumed, 0);
      this.session.sendControl(MODE_WINDOW, 0, this.id, creditBuf);
      this.consumed = 0;
    }
    return out.length === 1 ? out[0] : Buffer.concat(out);
  }

  async read(limit) {
    for (;;) {
      const chunk = this.take(Math.max(1, Math.min(262144, limit || 262144)));
      if (chunk.length) return chunk;
      if (this.remoteEnded || this.closed) return Buffer.alloc(0);
      await this.wait();
    }
  }

  remoteClose() {
    if (this.remoteEnded) return;
    this.remoteEnded = true;
    if (this.target === 'echo') this.end().catch(noop);
    if (this.localEnded) this.session.release(this);
    this.signal();
  }

  start() {
    if (this.target === 'echo') return;
    const pluginID = this.target === 'fs.download' || this.target === 'fs.upload' || this.target === 'log.tail'
      ? 'fs.manager'
      : (this.target === 'cmd.exec' ? 'cmd.exec' : '');
    const entry = owner.pluginCache.get(pluginID);
    if (!entry || !entry.exported || typeof entry.exported.stream !== 'function') {
      this.reset(ERR_UNSUPPORTED, 'stream target unsupported');
      return;
    }
    if (this.target === 'fs.upload') {
      const delta = UPLOAD_RECEIVE_WINDOW - this.receiveWindow;
      if (delta > 0) {
        this.receiveWindow = UPLOAD_RECEIVE_WINDOW;
        this.windowThreshold = UPLOAD_WINDOW_THRESHOLD;
        const grantBuf = allocPooled(4);
        grantBuf.writeUInt32BE(delta, 0);
        this.session.sendControl(MODE_WINDOW, 0, this.id, grantBuf);
      }
    }
    Promise.resolve()
      .then(() => owner.context.run({ connector: owner, stream: this, args: this.args }, () => entry.exported.stream(this.target, this.args, this)))
      .catch((err) => {
        const message = err && err.message ? String(err.message) : 'stream_failed';
        this.reset(ERR_IO_FAILED, message);
      });
  }

  reset(code, message) {
    if (this.closed) return;
    const errCode = typeof code === 'number' ? code : ERR_IO_FAILED;
    this.session._sendStreamReset(this.id, errCode, message || String(code));
    this.abort();
    this.session.release(this);
  }

  abort() {
    this.closed = true;
    this.outbound = [];
    this.outboundBytes = 0;
    this.queue = [];
    this.readBytes = 0;
    this.signal();
    if (this.onAbort) this.onAbort();
  }

  close() {
    this.abort();
  }
}

// ---- Native TCP Tunnel Stream (TargetType = 0x01) ----

class TunnelStream {
  constructor(session, id, opts) {
    this.isTunnel = true;
    this.reservedBudget = session.initialWindow;
    this.session = session;
    this.id = id;
    this.opts = opts;
    this.socket = null;
    this.connected = false;
    this.connecting = false;
    this.closed = false;
    this.remoteEnded = false;
    this.localEnded = false;
    this.ended = false;
    this.socketPaused = false;
    this.connectTimer = null;
    this.idleTimer = null;

    this.receiveWindow = session.initialWindow;
    this.windowThreshold = Math.min(524288, Math.max(65536, session.initialWindow >>> 3));
    this.inboundQueue = [];
    this.inboundBytes = 0;
    this.consumed = 0;
    this.consumedSinceExpand = 0;

    this.sendWindow = session.initialWindow;
    this.outbound = [];
    this.outboundBytes = 0;
    this.incompStreak = 0;
    this.skipCompressLeft = 0;
  }

  remainingReceiveWindow() {
    return this.receiveWindow - (this.inboundBytes + this.consumed);
  }

  start() {
    this.connecting = true;
    this.session.activeConnects++;
    const deadline = Date.now() + this.opts.connectTimeoutMs;
    this.connectTimer = setTimeout(() => {
      this._finishConnect();
      this.reset(ERR_CONNECT_TIMEOUT, 'connect timeout');
    }, this.opts.connectTimeoutMs);
    this.connectTimer.unref();

    const ipVer = net.isIP(this.opts.host);
    if (ipVer !== 0) {
      if ((this.opts.family === 4 && ipVer !== 4) || (this.opts.family === 6 && ipVer !== 6)) {
        this._finishConnect();
        this.reset(ERR_DNS_FAILED, 'address family mismatch');
        return;
      }
      if (!this.session.policy.allowTarget(this.opts.host, this.opts.host, this.opts.port)) {
        this._finishConnect();
        this.reset(ERR_DENIED, 'target ip denied by policy');
        return;
      }
      this._dialTargets([{ address: this.opts.host, family: ipVer }], 0, deadline);
      return;
    }

    dns.lookup(this.opts.host, { all: true, verbatim: true }, (err, addresses) => {
      if (this.closed) {
        this._finishConnect();
        return;
      }
      if (err || !addresses || !addresses.length) {
        this._finishConnect();
        this.reset(ERR_DNS_FAILED, err ? err.message : 'dns lookup failed');
        return;
      }
      const filtered = this.opts.family ? addresses.filter((a) => a.family === this.opts.family) : addresses;
      if (!filtered.length) {
        this._finishConnect();
        this.reset(ERR_DNS_FAILED, 'no address for requested family');
        return;
      }
      const allowed = filtered.filter((a) => this.session.policy.allowTarget(this.opts.host, a.address, this.opts.port));
      if (!allowed.length) {
        this._finishConnect();
        this.reset(ERR_DENIED, 'resolved ip denied by policy');
        return;
      }
      this._dialTargets(allowed, 0, deadline);
    });
  }

  _finishConnect() {
    if (this.connectTimer) {
      clearTimeout(this.connectTimer);
      this.connectTimer = null;
    }
    if (this.connecting) {
      this.connecting = false;
      this.session.activeConnects = Math.max(0, this.session.activeConnects - 1);
    }
  }

  _dialTargets(list, idx, deadline) {
    if (this.closed) {
      this._finishConnect();
      return;
    }
    if (idx >= list.length) {
      this._finishConnect();
      this.reset(ERR_CONNECT_FAILED, 'all target addresses failed');
      return;
    }
    if (Date.now() >= deadline) {
      this._finishConnect();
      this.reset(ERR_CONNECT_TIMEOUT, 'connect timeout');
      return;
    }
    const target = list[idx];
    const sock = net.createConnection({ host: target.address, port: this.opts.port, family: target.family });
    this.socket = sock;
    let settled = false;

    const onError = (err) => {
      if (settled) return;
      settled = true;
      sock.removeListener('connect', onConnect);
      sock.destroy();
      if (this.socket === sock) this.socket = null;
      if (this.closed) {
        this._finishConnect();
        return;
      }
      if (idx + 1 < list.length && Date.now() < deadline) {
        this._dialTargets(list, idx + 1, deadline);
        return;
      }
      this._finishConnect();
      this.reset(mapErrnoToTunnelCode(err), err && err.message ? err.message : 'connect failed');
    };

    const onConnect = () => {
      if (settled) return;
      settled = true;
      sock.removeListener('error', onError);
      this._finishConnect();
      if (this.closed) {
        sock.destroy();
        return;
      }
      this.connected = true;
      try { sock.setNoDelay(true); } catch (_) {}
      // Send 0-byte ModeStreamOpen|SessFlagResponse tunnel open ACK
      this.session.sendControl(MODE_OPEN, 0, this.id, Buffer.alloc(0));
      this._attachSocket(sock);
      this._flushInbound();
      this._touchIdle();
    };

    sock.once('error', onError);
    sock.once('connect', onConnect);
  }

  _attachSocket(sock) {
    sock.on('data', (chunk) => {
      if (this.closed) return;
      this._touchIdle();
      this.outbound.push(chunk);
      this.outboundBytes += chunk.length;
      if (!this.socketPaused && this.outboundBytes >= SOCKET_PAUSE_HI) {
        this.socketPaused = true;
        sock.pause();
      }
      this.session.enqueueStream(this);
    });
    sock.on('end', () => {
      if (this.closed) return;
      this.ended = true;
      if (this.outboundBytes === 0) this.maybeFinishOutbound();
      else this.session.enqueueStream(this);
    });
    sock.on('error', (err) => {
      if (this.closed) return;
      const code = err && err.code === 'ECONNRESET' ? ERR_CONN_RESET : ERR_IO_FAILED;
      this.reset(code, err && err.message ? err.message : 'socket error');
    });
    sock.on('close', () => {
      if (!this.closed && this.localEnded && this.remoteEnded) {
        this.closed = true;
        this._clearIdle();
        this.session.release(this);
      }
    });
    sock.on('drain', () => {
      if (!this.closed) this._flushInbound();
    });
  }

  _touchIdle() {
    this._clearIdle();
    if (this.closed || !this.opts.idleTimeoutMs) return;
    this.idleTimer = setTimeout(() => {
      this.reset(ERR_IDLE_TIMEOUT, 'tunnel idle timeout');
    }, this.opts.idleTimeoutMs);
    this.idleTimer.unref();
  }

  _clearIdle() {
    if (this.idleTimer) {
      clearTimeout(this.idleTimer);
      this.idleTimer = null;
    }
  }

  _flushInbound() {
    if (!this.connected || !this.socket || this.socket.destroyed || this.closed) return;
    let drained = 0;
    while (this.inboundQueue.length) {
      const chunk = this.inboundQueue.shift();
      this.inboundBytes -= chunk.length;
      drained += chunk.length;
      const ok = this.socket.write(chunk);
      if (!ok) break;
    }
    if (drained > 0) {
      this._touchIdle();
      this.consumed += drained;
      this.consumedSinceExpand += drained;
      if (this.receiveWindow < this.session.maxWindow && this.inboundBytes <= (this.receiveWindow >>> 1)
          && this.consumedSinceExpand >= Math.min(this.receiveWindow >>> 1, 524288)) {
        const nextWin = Math.min(this.session.maxWindow, this.receiveWindow * 2);
        const delta = nextWin - this.receiveWindow;
        if (delta > 0 && this.session.sessionBufUsed + delta <= this.session.sessionBufferBytes) {
          this.receiveWindow = nextWin;
          this.reservedBudget += delta;
          this.session.sessionBufUsed += delta;
          this.windowThreshold = Math.min(524288, Math.max(65536, this.receiveWindow >>> 3));
          this.consumedSinceExpand = 0;
          this.consumed += delta;
        }
      }
      if (this.consumed >= this.windowThreshold && !this.closed && !this.remoteEnded) {
        const creditBuf = allocPooled(4);
        creditBuf.writeUInt32BE(this.consumed, 0);
        this.session.sendControl(MODE_WINDOW, 0, this.id, creditBuf);
        this.consumed = 0;
      }
    }
    if (this.remoteEnded && this.inboundQueue.length === 0 && !this.socket.writableEnded) {
      try { this.socket.end(); } catch (_) {}
    }
  }

  receive(data, fin) {
    if (this.remoteEnded || this.closed || data.length > MAX_FRAME_PAYLOAD || data.length > this.receiveWindow - (this.inboundBytes + this.consumed)) {
      return false;
    }
    if (data.length) {
      this.inboundQueue.push(data);
      this.inboundBytes += data.length;
    }
    if (fin) this.remoteEnded = true;
    if (this.connected) this._flushInbound();
    return true;
  }

  remoteClose() {
    if (this.remoteEnded) return;
    this.remoteEnded = true;
    if (this.connected) this._flushInbound();
    if (this.localEnded && this.inboundQueue.length === 0) {
      this.closed = true;
      this._clearIdle();
      this.session.release(this);
    }
  }

  popOutboundChunk(maxLen) {
    if (!this.outbound.length || maxLen <= 0) return null;
    const head = this.outbound[0];
    if (head.length <= maxLen) {
      this.outbound.shift();
      this.outboundBytes -= head.length;
      return head;
    }
    const slice = head.subarray(0, maxLen);
    this.outbound[0] = head.subarray(maxLen);
    this.outboundBytes -= maxLen;
    return slice;
  }

  onChunkSent(n) {
    this.sendWindow -= n;
    if (this.socketPaused && this.outboundBytes <= SOCKET_RESUME_LO && this.socket && !this.socket.destroyed) {
      this.socketPaused = false;
      this.socket.resume();
    }
  }

  hasOutboundWork() {
    return !this.closed && this.outboundBytes > 0 && this.sendWindow > 0;
  }

  maybeFinishOutbound() {
    if (this.localEnded || this.closed || !this.ended || this.outboundBytes > 0) return;
    this.localEnded = true;
    this.session.sendControl(MODE_CLOSE, SESS_FLAG_FIN, this.id, Buffer.alloc(0));
    if (this.remoteEnded && this.inboundQueue.length === 0) {
      this.closed = true;
      this._clearIdle();
      this.session.release(this);
    }
  }

  credit(increment) {
    if (!increment || increment > 0xffffffff - this.sendWindow) {
      this.reset(ERR_WINDOW, 'send window overflow');
      return;
    }
    this.sendWindow += increment;
    if (this.outboundBytes > 0) this.session.enqueueStream(this);
  }

  reset(code, message) {
    if (this.closed) return;
    this.session._sendStreamReset(this.id, code, message);
    this.abort();
    this.session.release(this);
  }

  abort() {
    this.closed = true;
    this._finishConnect();
    this._clearIdle();
    this.outbound = [];
    this.outboundBytes = 0;
    this.inboundQueue = [];
    this.inboundBytes = 0;
    if (this.socket) {
      const s = this.socket;
      this.socket = null;
      try { s.destroy(); } catch (_) {}
    }
  }

  close() {
    this.abort();
  }
}

// ---- Interactive PTY Pipe Stream (TargetType = 0x02) ----

class PtyStream {
  constructor(session, id, opts) {
    this.isTunnel = false;
    this.reservedBudget = 0;
    this.session = session;
    this.id = id;
    this.opts = opts;
    this.isWin = os.platform() === 'win32';
    this.lastCr = false;
    this.child = null;
    this.closed = false;
    this.remoteEnded = false;
    this.localEnded = false;
    this.ended = false;
    this.childPaused = false;
    this.receiveWindow = session.initialWindow;
    this.windowThreshold = Math.max(65536, session.initialWindow >>> 2);
    this.consumed = 0;
    this.sendWindow = session.initialWindow;
    this.outbound = [];
    this.outboundBytes = 0;
    this.incompStreak = 0;
    this.skipCompressLeft = 0;
  }

  remainingReceiveWindow() {
    return this.receiveWindow - this.consumed;
  }

  _resolveShell() {
    let sh = this.opts.shell || '';
    if (!sh) {
      return this.isWin ? (process.env.COMSPEC || 'cmd.exe') : '/bin/sh';
    }
    if (!this.isWin) {
      if (sh === 'sh' && fs.existsSync('/bin/sh')) return '/bin/sh';
      if (sh === 'bash' && fs.existsSync('/bin/bash')) return '/bin/bash';
    }
    return sh;
  }

  _enqueueSubframe(subType, payload) {
    if (this.closed || this.localEnded) return;
    const data = Buffer.isBuffer(payload) ? payload : Buffer.from(payload || '');
    const maxPart = Math.max(256, Math.min(32768, this.session.maxChunkBytes - 1));
    if (subType !== PTY_SUB_OUTPUT || data.length <= maxPart) {
      const framed = Buffer.allocUnsafe(1 + data.length);
      framed[0] = subType;
      if (data.length) data.copy(framed, 1);
      this.outbound.push(framed);
      this.outboundBytes += framed.length;
    } else {
      for (let off = 0; off < data.length; off += maxPart) {
        const n = Math.min(maxPart, data.length - off);
        const framed = Buffer.allocUnsafe(1 + n);
        framed[0] = subType;
        data.copy(framed, 1, off, off + n);
        this.outbound.push(framed);
        this.outboundBytes += framed.length;
      }
    }
    if (!this.childPaused && this.outboundBytes >= SOCKET_PAUSE_HI && this.child) {
      this.childPaused = true;
      if (this.child.stdout) this.child.stdout.pause();
      if (this.child.stderr) this.child.stderr.pause();
    }
    this.session.enqueueStream(this);
  }

  start() {
    const resolvedShell = this._resolveShell();
    let cwd;
    if (this.opts.cwd) {
      try {
        if (fs.statSync(this.opts.cwd).isDirectory()) cwd = this.opts.cwd;
      } catch (_) {}
    }
    const env = Object.assign({}, process.env, this.opts.env || {}, {
      TERM: this.opts.term || 'xterm-256color',
      COLUMNS: String(this.opts.cols),
      LINES: String(this.opts.rows),
    });
    let child;
    try {
      child = childProcess.spawn(resolvedShell, [], {
        cwd,
        env,
        stdio: ['pipe', 'pipe', 'pipe'],
        windowsHide: true,
      });
    } catch (err) {
      this.reset(ERR_IO_FAILED, err && err.message ? err.message : 'failed to spawn shell');
      return;
    }
    this.child = child;
    if (child.stdin) child.stdin.on('error', noop);
    let spawned = false;
    child.on('error', (err) => {
      if (this.closed) return;
      this.reset(ERR_IO_FAILED, err && err.message ? err.message : 'shell process error');
    });
    child.on('spawn', () => {
      if (this.closed) return;
      spawned = true;
      const ready = JSON.stringify({
        pty_mode: 'pipe',
        pid: child.pid || 0,
        shell: resolvedShell,
        cols: this.opts.cols,
        rows: this.opts.rows,
      });
      this._enqueueSubframe(PTY_SUB_READY, Buffer.from(ready, 'utf8'));
    });
    const onOutput = (chunk) => {
      if (this.closed || !chunk || !chunk.length) return;
      this._enqueueSubframe(PTY_SUB_OUTPUT, chunk);
    };
    if (child.stdout) child.stdout.on('data', onOutput);
    if (child.stderr) child.stderr.on('data', onOutput);
    child.on('close', (code, signal) => {
      if (this.closed || !spawned) return;
      const ec = typeof code === 'number' ? code : (signal ? 128 : 0);
      const exitBuf = Buffer.allocUnsafe(4);
      exitBuf.writeInt32BE(ec | 0, 0);
      this._enqueueSubframe(PTY_SUB_EXIT, exitBuf);
      this.ended = true;
      if (this.outboundBytes === 0) this.maybeFinishOutbound();
      else this.session.enqueueStream(this);
    });
  }

  _normalizePipeInput(src) {
    const out = [];
    let lastCr = this.lastCr;
    for (let i = 0; i < src.length; i++) {
      const b = src[i];
      if (b === 0x0d) {
        if (this.isWin) out.push(0x0d, 0x0a);
        else out.push(0x0a);
        lastCr = true;
      } else if (b === 0x0a) {
        if (lastCr) {
          lastCr = false;
        } else {
          if (this.isWin) out.push(0x0d);
          out.push(0x0a);
        }
      } else {
        lastCr = false;
        out.push(b);
      }
    }
    this.lastCr = lastCr;
    return Buffer.from(out);
  }

  receive(data, fin) {
    if (this.remoteEnded || this.closed || data.length > MAX_FRAME_PAYLOAD || data.length > this.receiveWindow - this.consumed) {
      return false;
    }
    this.consumed += data.length;
    if (this.consumed >= this.windowThreshold && !this.closed && !this.remoteEnded) {
      const creditBuf = allocPooled(4);
      creditBuf.writeUInt32BE(this.consumed, 0);
      this.session.sendControl(MODE_WINDOW, 0, this.id, creditBuf);
      this.consumed = 0;
    }
    if (data.length >= 1 && this.child) {
      const sub = data[0];
      if (sub === PTY_SUB_INPUT && data.length > 1) {
        const norm = this._normalizePipeInput(data.subarray(1));
        if (norm.length && this.child.stdin && !this.child.stdin.destroyed && !this.child.stdin.writableEnded) {
          try { this.child.stdin.write(norm); } catch (_) {}
        }
      } else if (sub === PTY_SUB_RESIZE && data.length >= 5) {
        this.opts.cols = data.readUInt16BE(1) || this.opts.cols;
        this.opts.rows = data.readUInt16BE(3) || this.opts.rows;
      } else if (sub === PTY_SUB_SIGNAL && data.length >= 2) {
        const sig = data[1];
        try {
          if (sig === 2) {
            if (this.isWin && this.child.stdin && !this.child.stdin.destroyed) this.child.stdin.write(Buffer.from([0x03]));
            else this.child.kill('SIGINT');
          } else if (sig === 9) {
            this.child.kill('SIGKILL');
          } else if (sig === 15) {
            this.child.kill('SIGTERM');
          }
        } catch (_) {}
      }
    }
    if (fin) this.remoteClose();
    return true;
  }

  remoteClose() {
    if (this.remoteEnded) return;
    this.remoteEnded = true;
    this._killChild();
    if (!this.localEnded && !this.closed) {
      this.localEnded = true;
      this.session.sendControl(MODE_CLOSE, SESS_FLAG_FIN, this.id, Buffer.alloc(0));
    }
    this.closed = true;
    this.outbound = [];
    this.outboundBytes = 0;
    this.session.release(this);
  }

  popOutboundChunk() {
    if (!this.outbound.length) return null;
    const head = this.outbound[0];
    if (this.sendWindow < head.length) return null;
    this.outbound.shift();
    this.outboundBytes -= head.length;
    return head;
  }

  onChunkSent(n) {
    this.sendWindow -= n;
    if (this.childPaused && this.outboundBytes <= SOCKET_RESUME_LO && this.child) {
      this.childPaused = false;
      if (this.child.stdout) this.child.stdout.resume();
      if (this.child.stderr) this.child.stderr.resume();
    }
  }

  hasOutboundWork() {
    return !this.closed && this.outbound.length > 0 && this.sendWindow >= this.outbound[0].length;
  }

  maybeFinishOutbound() {
    if (this.localEnded || this.closed || !this.ended || this.outboundBytes > 0) return;
    this.localEnded = true;
    this.session.sendControl(MODE_CLOSE, SESS_FLAG_FIN, this.id, Buffer.alloc(0));
    this.closed = true;
    this.session.release(this);
  }

  credit(increment) {
    if (!increment || increment > 0xffffffff - this.sendWindow) {
      this.reset(ERR_WINDOW, 'send window overflow');
      return;
    }
    this.sendWindow += increment;
    if (this.outbound.length > 0) this.session.enqueueStream(this);
  }

  reset(code, message) {
    if (this.closed) return;
    this.session._sendStreamReset(this.id, code, message);
    this.abort();
    this.session.release(this);
  }

  _killChild() {
    const child = this.child;
    if (!child) return;
    this.child = null;
    if (child.stdin && !child.stdin.destroyed) {
      try { child.stdin.end(); } catch (_) {}
    }
    if (child.exitCode === null && child.signalCode === null) {
      try { child.kill('SIGKILL'); } catch (_) {}
    }
  }

  abort() {
    this.closed = true;
    this.outbound = [];
    this.outboundBytes = 0;
    this._killChild();
  }

  close() {
    this.abort();
  }
}

// ---- Transports (Buffer[] ChunkQueue + cork/uncork) ----

class WebSocketTransport {
  constructor(socket) {
    this.socket = socket;
    this.rx = new ChunkQueue();
    this.fragments = [];
    this.fragmentOpcode = 0;
    this.fragmentBytes = 0;
    this.closed = false;
    this.onFrame = null;
    this.onClose = null;
    this.gate = new DrainGate(socket, () => this.close());
  }

  cork() { if (!this.closed && typeof this.socket.cork === 'function') this.socket.cork(); }
  uncork() { if (!this.closed && typeof this.socket.uncork === 'function') this.socket.uncork(); }

  write(data) {
    if (this.closed || this.socket.destroyed) return false;
    let hdrLen;
    if (data.length < 126) hdrLen = 2;
    else if (data.length < 65536) hdrLen = 4;
    else hdrLen = 10;
    const out = allocPooled(hdrLen + data.length);
    out[0] = 0x82;
    if (hdrLen === 2) {
      out[1] = data.length;
    } else if (hdrLen === 4) {
      out[1] = 126;
      out.writeUInt16BE(data.length, 2);
    } else {
      out[1] = 127;
      out.writeBigUInt64BE(BigInt(data.length), 2);
    }
    data.copy(out, hdrLen);
    return this.gate.write(out);
  }

  isBackpressured() { return this.gate.backpressured; }
  waitDrain() { return this.gate.wait(); }

  push(chunk) {
    if (this.closed) return;
    this.rx.push(chunk);
    while (this.rx.length >= 2) {
      const first = this.rx.peekByte(0);
      const second = this.rx.peekByte(1);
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
        if (this.rx.length < 4) return;
        payloadLen = this.rx.peekUInt16BE(2);
        if (payloadLen < 126) { this.close(); return; }
        offset = 4;
      } else if (payloadLen === 127) {
        if (this.rx.length < 10) return;
        const size64 = this.rx.peekBigUInt64BE(2);
        if (size64 < 65536n || size64 > BigInt(MAX_WIRE_FRAME)) { this.close(); return; }
        payloadLen = Number(size64);
        offset = 10;
      }
      if (!(second & 128) || payloadLen > MAX_WIRE_FRAME) { this.close(); return; }
      if (this.rx.length < offset + 4 + payloadLen) return;
      this.rx.consume(offset);
      const maskKey = this.rx.read(4);
      const payload = Buffer.from(this.rx.read(payloadLen));
      if (payload.length >= 4) {
        const m32 = maskKey.readInt32LE(0);
        const end4 = payload.length - 3;
        let i = 0;
        for (; i < end4; i += 4) payload.writeInt32LE(payload.readInt32LE(i) ^ m32, i);
        for (; i < payload.length; i++) payload[i] ^= maskKey[i & 3];
      } else {
        for (let i = 0; i < payload.length; i++) payload[i] ^= maskKey[i & 3];
      }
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
      const full = this.fragments.length === 1 ? this.fragments[0] : Buffer.concat(this.fragments);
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
    this.rx.clear();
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
    this.rx = new ChunkQueue();
    this.closed = false;
    this.onFrame = null;
    this.onClose = null;
    this.gate = new DrainGate(res, () => this.close());
    this._onReqData = (chunk) => this.push(chunk);
    this._onReqEnd = () => this.end();
    this._onReqAbort = () => this.close();
    this._onReqClose = () => { if (!this.req.complete) this.close(); };
    this._reqAttached = false;
  }

  cork() { if (!this.closed && this.res.socket && typeof this.res.socket.cork === 'function') this.res.socket.cork(); }
  uncork() { if (!this.closed && this.res.socket && typeof this.res.socket.uncork === 'function') this.res.socket.uncork(); }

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
    this.rx.push(chunk);
    while (this.rx.length >= 5) {
      const flag = this.rx.peekByte(0);
      const len = this.rx.peekUInt32BE(1);
      if (len > MAX_WIRE_FRAME || (flag !== 0 && flag !== 128)) {
        this.close();
        return;
      }
      if (this.rx.length < len + 5) return;
      this.rx.consume(5);
      const payload = this.rx.read(len);
      if (flag === 0 && this.onFrame) this.onFrame(payload);
    }
  }

  write(data) {
    if (this.closed || this.res.destroyed || this.res.writableEnded) return false;
    const out = allocPooled(5 + data.length);
    out[0] = 0;
    out.writeUInt32BE(data.length, 1);
    data.copy(out, 5);
    const ok = this.gate.write(out);
    if (!this.closed) {
      if (typeof this.res.flush === 'function') this.res.flush();
      else if (typeof this.res.flushHeaders === 'function') this.res.flushHeaders();
    }
    return ok;
  }

  isBackpressured() { return this.gate.backpressured; }
  waitDrain() { return this.gate.wait(); }
  end() { if (this.rx.length) this.close(); }

  close() {
    if (this.closed) return;
    this.closed = true;
    this.rx.clear();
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

class RawBinaryDuplexTransport {
  constructor(res) {
    this.res = res;
    this.closed = false;
    this.onClose = null;
    this.gate = new DrainGate(res, () => this.close());
  }

  cork() { if (!this.closed && this.res.socket && typeof this.res.socket.cork === 'function') this.res.socket.cork(); }
  uncork() { if (!this.closed && this.res.socket && typeof this.res.socket.uncork === 'function') this.res.socket.uncork(); }

  write(wire) {
    if (this.closed || this.res.destroyed || this.res.writableEnded) return false;
    const ok = this.gate.write(wire);
    if (!this.closed && typeof this.res.flush === 'function') this.res.flush();
    return ok;
  }

  isBackpressured() { return this.gate.backpressured; }
  waitDrain() { return this.gate.wait(); }

  close() {
    if (this.closed) return;
    this.closed = true;
    if (!this.res.writableEnded && !this.res.destroyed) {
      try { this.res.end(); } catch (_) {}
    }
    this.gate.close();
    if (this.onClose) this.onClose();
  }
}

class SSEMuxTransport {
  constructor(res, format) {
    this.res = res;
    this.format = format;
    this.closed = false;
    this.onClose = null;
    this.gate = new DrainGate(res, () => this.close());
  }

  cork() { if (!this.closed && this.res.socket && typeof this.res.socket.cork === 'function') this.res.socket.cork(); }
  uncork() { if (!this.closed && this.res.socket && typeof this.res.socket.uncork === 'function') this.res.socket.uncork(); }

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

  isBackpressured() { return this.gate.backpressured; }
  waitDrain() { return this.gate.wait(); }

  close() {
    if (this.closed) return;
    this.closed = true;
    if (!this.res.writableEnded && !this.res.destroyed) {
      try { this.res.end(); } catch (_) {}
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
  if (wire.length < STATELESS_MIN || wire.length > MAX_WIRE_FRAME) return null;
  const hdr = streamUnpack(wire, Math.floor(Date.now() / 1000), { rejectFlags: STATELESS_FLAG_BOOTSTRAP | STATELESS_FLAG_DUPLEX });
  if (!hdr || hdr.mode !== MODE_HANDSHAKE) return null;
  const handshake = streamDecode(hdr.plain);
  return handshake && number(handshake.ver, 0) === PROTOCOL_VER ? hdr : null;
}

function handleUpgradedWebSocket(transport) {
  let firstFrame = true;
  let unaryQueue = Promise.resolve();
  const enqueueUnary = (frame, now, hdr) => {
    unaryQueue = unaryQueue.then(async () => {
      if (transport.closed) return;
      const response = await handleUnaryFrame(frame, now, hdr);
      if (!response) {
        transport.close();
        return;
      }
      if (!transport.closed) transport.write(response);
    }).catch(() => transport.close());
  };
  transport.onFrame = (frame) => {
    const now = Math.floor(Date.now() / 1000);
    if (!firstFrame) {
      enqueueUnary(frame, now, null);
      return;
    }
    firstFrame = false;
    const hdr = streamUnpack(frame, now, { rejectFlags: STATELESS_FLAG_BOOTSTRAP | STATELESS_FLAG_DUPLEX });
    if (!hdr) {
      transport.close();
      return;
    }
    if (hdr.mode === MODE_HANDSHAKE) {
      const req = streamDecode(hdr.plain);
      if (req && text(req.op) === 'session_open') {
        const session = openMux(crypto.randomBytes(16).toString('hex'), transport);
        if (!session) {
          transport.close();
          return;
        }
        session.feed(null, now, hdr);
        return;
      }
    }
    enqueueUnary(frame, now, hdr);
  };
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
  handleUpgradedWebSocket(transport);
  socket.on('data', (chunk) => transport.push(chunk));
  if (head && head.length) transport.push(head);
  return true;
}

function handleBinaryDuplexUplink(up, res, format) {
  const reject = () => {
    if (!res.headersSent && !res.destroyed) res.writeHead(403, { 'Content-Length': '0' });
    if (!res.writableEnded && !res.destroyed) res.end();
    return true;
  };
  const { channel, batchSeq, body } = up;
  const session = sessions.get(channel);
  if (!session || !session.stateful) return reject();
  const okResp = () => {
    if (!res.headersSent && !res.destroyed) {
      const isRawBin = session.transport instanceof RawBinaryDuplexTransport;
      const fmtStatus = (format && format.status) || 0;
      const status = (isRawBin && (!fmtStatus || fmtStatus === 200)) ? 204 : (fmtStatus || 200);
      const headers = status === 204 ? { 'Cache-Control': 'no-store' } : { 'Content-Length': '0', 'Cache-Control': 'no-store' };
      for (const name of Object.keys((format && format.headers) || {})) {
        if (!['content-type', 'content-length', 'transfer-encoding', 'cache-control', 'connection'].includes(name.toLowerCase())) {
          headers[name] = format.headers[name];
        }
      }
      res.writeHead(status, headers);
    }
    if (!res.writableEnded && !res.destroyed) res.end();
    return true;
  };
  if (batchSeq === DUPLEX_CLOSE_SEQ) {
    session.close();
    return okResp();
  }
  if (body.length > 0 && body.length < SESS_MIN) {
    session.close();
    return reject();
  }
  if (batchSeq >= session.nextBatchSeq + BigInt(DUPLEX_REORDER_CAP)) {
    return reject();
  }
  if (batchSeq < session.nextBatchSeq || session.reorderBuf.has(batchSeq)) {
    return okResp();
  }
  const now = Math.floor(Date.now() / 1000);
  if (batchSeq === session.nextBatchSeq) {
    session.nextBatchSeq++;
    if (body.length > 0 && !session.feed(body, now)) {
      session.close();
      return reject();
    }
  } else {
    session.reorderBuf.set(batchSeq, Buffer.from(body));
  }
  while (session.reorderBuf.has(session.nextBatchSeq)) {
    const batch = session.reorderBuf.get(session.nextBatchSeq);
    session.reorderBuf.delete(session.nextBatchSeq);
    session.nextBatchSeq++;
    if (batch.length > 0 && !session.feed(batch, now)) {
      session.close();
      return reject();
    }
  }
  return okResp();
}

function handleDuplexFrame(wire, req, res, format) {
  if (!Buffer.isBuffer(wire) || wire.length < DUPLEX_UP_HDR) return false;
  const up = unpackDuplexUplink(wire);
  if (up) return handleBinaryDuplexUplink(up, res, format);
  if (wire.length < STATELESS_MIN) return false;
  const hdr = streamUnpack(wire, Math.floor(Date.now() / 1000), { requireFlags: STATELESS_FLAG_DUPLEX });
  if (!hdr || hdr.mode !== MODE_UNARY || hdr.flags !== STATELESS_FLAG_DUPLEX) return false;
  const reject = () => {
    if (!res.headersSent && !res.destroyed) res.writeHead(403, { 'Content-Length': '0' });
    if (!res.writableEnded && !res.destroyed) res.end();
    return true;
  };
  if (!owner.chunkedStreaming) return reject();
  const request = streamDecode(hdr.plain);
  if (!request || text(request.op) !== 'duplex_open') return reject();
  const channel = text(request.channel);
  if (!/^[a-f0-9]{32}$/.test(channel)) return reject();
  if (!Buffer.isBuffer(request.client_salt) || request.client_salt.length !== 16) return reject();
  const suite = chooseSuite(request.suites);
  if (!suite) return reject();
  if (res.headersSent || res.writableEnded || res.destroyed) return true;
  if (req && typeof req.once === 'function') req.once('error', noop);

  const rawBinary = bool(request.raw_binary);
  const headers = {
    'Content-Type': rawBinary ? 'application/octet-stream' : 'text/event-stream',
    'Cache-Control': 'no-store, no-transform',
    'X-Accel-Buffering': 'no',
  };
  for (const name of Object.keys((format && format.headers) || {})) {
    if (!['content-type', 'content-length', 'transfer-encoding', 'cache-control', 'connection'].includes(name.toLowerCase())) {
      headers[name] = format.headers[name];
    }
  }
  const transport = rawBinary ? new RawBinaryDuplexTransport(res) : new SSEMuxTransport(res, format || {});
  const session = openMux(channel, transport);
  if (!session) {
    transport.close();
    return reject();
  }
  const serverSalt = crypto.randomBytes(16);
  const respObj = { status: 'ok', suite, server_salt: serverSalt };
  if (Buffer.isBuffer(request.mux_hello) && request.mux_hello.length > 0) {
    const helloResp = session._applyMuxHello(request.mux_hello);
    if (!helloResp) {
      session.close();
      return reject();
    }
    respObj.mux_hello = helloResp;
  }
  if (Buffer.isBuffer(request.policy) && request.policy.length > 0) {
    const parsed = PolicyTable.decode(request.policy);
    if (!parsed) {
      session.close();
      return reject();
    }
    session.policy = parsed;
    respObj.policy_epoch = parsed.epoch;
  }
  const sessKeys = deriveSessionKeys(request.client_salt, serverSalt, suite);
  session.activateSessionKeys(sessKeys);

  res.writeHead((format && format.status) || 200, headers);
  res.flushHeaders();
  const openResp = streamPack(
    MODE_HANDSHAKE,
    STATELESS_FLAG_RESP,
    hdr.suite,
    streamNonce(),
    hdr.traceID,
    streamEncode(respObj)
  );
  let initWire = openResp;
  if (rawBinary) {
    const lenMask = deriveDuplexInitLenMask(request.client_salt);
    const lenPrefix = Buffer.allocUnsafe(4);
    lenPrefix.writeUInt32BE(openResp.length >>> 0, 0);
    for (let i = 0; i < 4; i++) lenPrefix[i] ^= lenMask[i];
    initWire = Buffer.concat([lenPrefix, openResp]);
  }
  transport.write(initWire);
  if (typeof res.flush === 'function') res.flush();
  return true;
}

function handleGRPCStream(req, res) {
  const contentType = text(req.headers['content-type']).toLowerCase().split(';', 1)[0].trim();
  const grpcWeb = contentType === 'application/grpc-web+nnep' || contentType === 'application/grpc-web';
  const grpcH2 = contentType === 'application/grpc+nnep' || contentType === 'application/grpc';
  if (req.method !== 'POST' || (!grpcWeb && (req.httpVersionMajor !== 2 || !owner.http2Trailers || !grpcH2))) {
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
  if (contentType === 'application/grpc+nnep' || contentType === 'application/grpc' || contentType === 'application/grpc-web+nnep' || contentType === 'application/grpc-web') {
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
      if (closeHookActive) {
        closeHookActive = false;
        if (typeof owner.transportUnstage === 'function') owner.transportUnstage();
        else unmount();
      }
      return result;
    };
    server.close = serverCloseWrapper;
    closeHookActive = true;
  }
}

function unmount(restoreInitial) {
  closeHookActive = false;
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
  GenericStream,
  TunnelStream,
  PolicyTable,
  WebSocketTransport,
  GRPCTransport,
  RawBinaryDuplexTransport,
  SSEMuxTransport,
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
