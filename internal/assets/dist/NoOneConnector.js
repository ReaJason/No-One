'use strict';

const crypto = require('crypto');
const vm = require('vm');
const fs = require('fs');
const path = require('path');
const os = require('os');
const { AsyncLocalStorage } = require('async_hooks');

const HEADER_SIZE = 56, TAG_SIZE = 16, MIN_FRAME = 72, MAX_FRAME = 1048576;
const PROTO_VER = 2, MAX_SKEW = 120, MAX_DEPTH = 16, MAX_ELEMS = 16384;
const MAX_SAFE = 9007199254740991, MODE_UNARY = 0, MODE_HANDSHAKE = 1, MODE_KEEPALIVE = 7;
const FLAG_RESP = 1, FLAG_ERR = 16, MAX_PAYLOAD = 262144, MAX_PLUGINS = 16;
const MAX_CACHE = 2097152, MAX_DETAIL = 512, DEF_TIMEOUT = 5000, MAX_TIMEOUT = 30000;
const RUNTIME = 'nodejs ' + process.version;
const ALLOWED_MODS = new Set(['os', 'v8', 'path', 'util', 'crypto', 'zlib', 'perf_hooks', 'url', 'querystring', 'fs', 'net', 'tls', 'http', 'https', 'child_process', 'dgram', 'dns']);
const ENV_KEYS = ['APP_ENV', 'HOSTNAME', 'OS', 'PATH', 'HOME', 'USER', 'LANG', 'TEMP', 'TMP', 'COMPUTERNAME', 'PROCESSOR_ARCHITECTURE'];
const RE_ID = /^[A-Za-z0-9._-]{1,64}$/;
const RE_VER = /^[A-Za-z0-9._+-]{1,32}$/;
const requestContext = new AsyncLocalStorage();

const isBuf = Buffer.isBuffer;
const alloc = Buffer.allocUnsafe;
const concat = Buffer.concat;
const rand = crypto.randomBytes;
const safeEq = crypto.timingSafeEqual;
const emptyMap = () => Object.create(null);
const nowSec = () => Math.floor(Date.now() / 1000);
const sha256 = (data) => crypto.createHash('sha256').update(data).digest();
const hmac256 = (key, data) => crypto.createHmac('sha256', key).update(data).digest();
const codedErr = (code, msg) => Object.assign(new Error(msg || code), { code });
const apiErr = (code, msg) => Object.assign(new Error(msg || code), { nnepCode: code });
const fail = (msg) => { throw new Error(msg); };
const clampMs = (v) => Math.max(50, Math.min(MAX_TIMEOUT, number(v, DEF_TIMEOUT)));

function tlvHead(tag, len) {
  const h = alloc(5);
  h[0] = tag;
  h.writeUInt32BE(len, 1);
  return h;
}

function chacha20Xor(key, ctr, nonce, data) {
  const iv = alloc(16);
  iv.writeUInt32LE(ctr >>> 0, 0);
  nonce.copy(iv, 4, 0, 12);
  const cipher = crypto.createCipheriv('chacha20', key, iv);
  return concat([cipher.update(data), cipher.final()]);
}

function uint32(buf, off) {
  if (off + 4 > buf.length) fail('truncated uint32');
  return buf.readUInt32BE(off);
}

function encodeNTLV(value) {
  const parts = [];
  let elems = 0;
  function write(v, depth) {
    if (depth > MAX_DEPTH || ++elems > MAX_ELEMS) fail('NTLV limit');
    if (v === null || v === undefined) { parts.push(Buffer.from([0])); return; }
    if (typeof v === 'boolean') { parts.push(Buffer.from([1, v ? 1 : 0])); return; }
    if (typeof v === 'bigint' || typeof v === 'number') {
      if (typeof v === 'number') {
        if (!Number.isSafeInteger(v)) fail('unsafe number');
        if (v >= -2147483648 && v <= 2147483647) {
          const b = alloc(5); b[0] = 2; b.writeInt32BE(v, 1); parts.push(b); return;
        }
        v = BigInt(v);
      } else if (v > 9223372036854775807n || v < -9223372036854775808n) fail('int64 range');
      const b = alloc(9); b[0] = 3; b.writeBigInt64BE(v, 1); parts.push(b); return;
    }
    if (typeof v === 'string') { const raw = Buffer.from(v, 'utf8'); parts.push(tlvHead(4, raw.length), raw); return; }
    if (isBuf(v)) { parts.push(tlvHead(5, v.length), v); return; }
    if (Array.isArray(v)) { parts.push(tlvHead(6, v.length)); for (const item of v) write(item, depth + 1); return; }
    if (typeof v === 'object' && Object.prototype.toString.call(v) === '[object Object]') {
      const keys = Object.keys(v).sort();
      parts.push(tlvHead(7, keys.length));
      for (const k of keys) {
        const kb = Buffer.from(k, 'utf8');
        if (kb.length > 65535) fail('key too long');
        const kh = alloc(2); kh.writeUInt16BE(kb.length, 0);
        parts.push(kh, kb); write(v[k], depth + 1);
      }
      return;
    }
    fail('unsupported NTLV');
  }
  write(value, 0);
  return concat(parts);
}

function decodeNTLV(raw, rootMap) {
  if (!isBuf(raw) || !raw.length) return null;
  let off = 0, elems = 0;
  function read(depth) {
    if (depth > MAX_DEPTH || ++elems > MAX_ELEMS || off >= raw.length) fail('NTLV limit');
    const tag = raw[off++];
    if (tag === 0) return null;
    if (tag === 1) { if (off >= raw.length || raw[off] > 1) fail('bad bool'); return raw[off++] === 1; }
    if (tag === 2) { if (off + 4 > raw.length) fail('bad int32'); const v = raw.readInt32BE(off); off += 4; return v; }
    if (tag === 3) { if (off + 8 > raw.length) fail('bad int64'); const v = raw.readBigInt64BE(off); off += 8; return v; }
    if (tag < 4 || tag > 7) fail('bad tag');
    const n = uint32(raw, off); off += 4;
    if (tag === 4 || tag === 5) {
      if (n > raw.length - off) fail('truncated');
      const v = tag === 4 ? raw.toString('utf8', off, off + n) : Buffer.from(raw.subarray(off, off + n));
      off += n; return v;
    }
    if (tag === 6) {
      if (n > raw.length - off) fail('truncated');
      const out = []; for (let i = 0; i < n; i++) out.push(read(depth + 1)); return out;
    }
    if (n * 3 > raw.length - off) fail('truncated');
    const out = emptyMap();
    for (let i = 0; i < n; i++) {
      if (off + 2 > raw.length) fail('truncated');
      const len = raw.readUInt16BE(off); off += 2;
      if (len > raw.length - off) fail('truncated');
      const k = raw.toString('utf8', off, off + len); off += len;
      if (k === '__proto__' || k === 'constructor' || k === 'prototype') fail('unsafe key');
      out[k] = read(depth + 1);
    }
    return out;
  }
  try {
    const val = read(0);
    if (off !== raw.length || (rootMap && (val === null || Array.isArray(val) || isBuf(val) || typeof val !== 'object'))) return null;
    return val;
  } catch (_) { return null; }
}

const encodeMap = (m) => encodeNTLV(m || emptyMap());
const decodeMap = (raw) => decodeNTLV(raw, true);
const bool = (v) => v === true || v === 1 || v === '1' || v === 'true';
const text = (v, fb) => (v === undefined || v === null) ? (fb || '') : (isBuf(v) ? v.toString('utf8') : String(v));

function number(v, fb) {
  if (v === undefined || v === null || v === '') return fb;
  if (typeof v === 'bigint' && v <= BigInt(MAX_SAFE) && v >= -BigInt(MAX_SAFE)) return Number(v);
  if (typeof v === 'number' && Number.isSafeInteger(v)) return v;
  const n = Number(text(v, ''));
  return Number.isSafeInteger(n) ? n : fb;
}

function integer(v, fb) {
  if (v === undefined || v === null || v === '') return fb;
  if (typeof v === 'bigint') return v;
  if (typeof v === 'number') return Number.isSafeInteger(v) ? BigInt(v) : fb;
  const raw = text(v, '').trim();
  if (!/^-?\d+$/.test(raw)) return fb;
  try { return BigInt(raw); } catch (_) { return fb; }
}

function allowedRootValues(val) {
  const roots = [];
  for (const item of (Array.isArray(val) ? val : [val])) {
    if (item === undefined || item === null) continue;
    for (const root of text(item).split(/[\r\n,;]+/)) { const t = root.trim(); if (t) roots.push(t); }
  }
  return roots;
}

function pathMetadata(target, stat) {
  const dir = stat.isDirectory(), size = dir ? 0n : BigInt(stat.size);
  return {
    ok: '1', name: path.basename(target), path: target, resolved_path: target,
    type: dir ? 'dir' : 'file', size, file_size: size,
    mtime: Math.floor(stat.mtimeMs / 1000), readable: true, writable: true,
  };
}

function errRes(code, detail) {
  const out = { status: 'error', error: code, error_code: code, runtime: RUNTIME };
  if (detail) out.error_detail = Buffer.from(String(detail), 'utf8').subarray(0, MAX_DETAIL);
  return out;
}

const okRes = (data) => ({ status: 'ok', runtime: RUNTIME, data: data || emptyMap() });
const isPlainObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v) && !isBuf(v) && typeof v.then !== 'function';

function deriveKeys(psk, siteBaseID) {
  const base = siteBaseID ? Buffer.from(siteBaseID) : crypto.createHash('sha256').update('NNEP2-EP').update(psk).digest().subarray(0, 12);
  if (base.length !== 12) fail('siteBaseID must be 12 bytes');
  const prk = hmac256(base, psk), exp = (lbl) => hmac256(prk, lbl);
  return {
    base, prk, magic: exp('nnep2/magic\x01').subarray(0, 2),
    c2eEnc: exp('nnep2/c2e/enc\x01'), c2eMac: exp('nnep2/c2e/mac\x01'),
    e2cEnc: exp('nnep2/e2c/enc\x01'), e2cMac: exp('nnep2/e2c/mac\x01'),
  };
}

class ReplayCache {
  constructor() { this.ring = new Array(256); this.seen = new Set(); this.next = 0; this.count = 0; }
  accept(nonce) {
    const k = nonce.toString('hex');
    if (this.seen.has(k)) return false;
    if (this.count === this.ring.length) this.seen.delete(this.ring[this.next].toString('hex'));
    else this.count++;
    this.ring[this.next] = Buffer.from(nonce);
    this.seen.add(k);
    this.next = (this.next + 1) % this.ring.length;
    return true;
  }
}

function validateMeta(conn, wire, expectResp, now) {
  if (!isBuf(wire) || wire.length < MIN_FRAME || wire.length > MIN_FRAME + MAX_FRAME) return null;
  if (!wire.subarray(0, 2).equals(conn.keys.magic) || wire[2] >>> 4 !== PROTO_VER || (wire[2] & 15) > MODE_KEEPALIVE) return null;
  const flags = wire[3];
  if ((flags & FLAG_RESP) !== (expectResp ? FLAG_RESP : 0) || !wire.subarray(4, 16).equals(conn.keys.base)) return null;
  const n = wire.readUInt32BE(52), streamID = wire.readUInt32BE(48);
  if (n > MAX_FRAME || wire.length !== MIN_FRAME + n) return null;
  if (streamID === 0 && Math.abs(number(now, nowSec()) - wire.readUInt32BE(20)) > MAX_SKEW) return null;
  return {
    mode: wire[2] & 15, flags, endpointID: Buffer.from(wire.subarray(4, 20)),
    nonce: Buffer.from(wire.subarray(20, 32)), traceID: Buffer.from(wire.subarray(32, 48)), streamID, payloadLength: n,
  };
}

function packFrame(keys, epID, mode, flags, nonce, traceID, streamID, plain) {
  if (!isBuf(plain)) plain = Buffer.from(plain || '');
  if (plain.length > MAX_FRAME) fail('payload too large');
  const h = Buffer.alloc(HEADER_SIZE);
  keys.magic.copy(h, 0); h[2] = PROTO_VER << 4 | mode; h[3] = flags;
  epID.copy(h, 4, 0, 16); nonce.copy(h, 20, 0, 12); traceID.copy(h, 32, 0, 16);
  h.writeUInt32BE(streamID >>> 0, 48); h.writeUInt32BE(plain.length, 52);
  const isResp = flags & FLAG_RESP;
  const ct = chacha20Xor(isResp ? keys.e2cEnc : keys.c2eEnc, 1, nonce, plain);
  const tag = crypto.createHmac('sha256', isResp ? keys.e2cMac : keys.c2eMac).update(h).update(ct).digest().subarray(0, TAG_SIZE);
  return concat([h, ct, tag]);
}

class NoOneConnector {
  constructor(psk, siteBaseID, workerSubID, options) {
    const key = Buffer.from(psk);
    if (key.length !== 32) fail('PSK must be 32 bytes');
    if (siteBaseID && !isBuf(siteBaseID) && typeof siteBaseID === 'object') { options = siteBaseID; siteBaseID = options.siteBaseID; }
    const opts = Object.assign({}, options);
    if (isBuf(workerSubID)) opts.workerSubID = workerSubID;
    else if (typeof workerSubID === 'number') { opts.runtimeFlags = workerSubID; opts.reactive = (workerSubID & 1) !== 0; }
    else if (workerSubID && typeof workerSubID === 'object') Object.assign(opts, workerSubID);
    this.options = opts;
    this.keys = deriveKeys(key, siteBaseID || opts.siteBaseID);
    this.endpointID = concat([this.keys.base, opts.workerSubID ? Buffer.from(opts.workerSubID) : rand(4)]);
    if (this.endpointID.length !== 16) fail('workerSubID must be 4 bytes');
    this.bootInstanceID = rand(8).toString('hex');
    this.replay = new ReplayCache();
    this.pluginCache = new Map();
    this.cacheBytes = 0;
    this.context = requestContext;
    this.sessions = new Map();
    this.streamEngine = null;
    this.streamBridge = null;
    this.server = null;
    this.upgradeGate = null;
    this.allowedModules = opts.allowedModules ? new Set(opts.allowedModules) : ALLOWED_MODS;
    this.allowedRoots = opts.allowedRoots || '';
    this.memoryResident = opts.memoryResident !== false;
    this.reactive = opts.reactive === true;
    this.websocketUpgrade = opts.websocketUpgrade === true;
    this.http2Trailers = opts.http2Trailers === true;
    this.chunkedStreaming = opts.chunkedStreaming !== false;
  }

  _unpack(wire, now, guard) {
    const hdr = validateMeta(this, wire, false, now);
    if (!hdr) return null;
    const end = wire.length - TAG_SIZE;
    if (!safeEq(wire.subarray(end), hmac256(this.keys.c2eMac, wire.subarray(0, end)).subarray(0, TAG_SIZE))) return null;
    if (hdr.streamID === 0) { if (!this.replay.accept(hdr.nonce)) return null; }
    else if (guard && !guard(hdr)) return null;
    hdr.plain = chacha20Xor(this.keys.c2eEnc, 1, hdr.nonce, wire.subarray(HEADER_SIZE, end));
    return hdr;
  }

  _pack(hdr, res, flags, now) {
    let outFlags = (flags || 0) | FLAG_RESP;
    if (res && res.status === 'error') outFlags |= FLAG_ERR;
    const nonce = Buffer.alloc(12);
    nonce.writeUInt32BE(number(now, nowSec()) >>> 0, 0);
    rand(8).copy(nonce, 4);
    return packFrame(this.keys, this.endpointID, hdr.mode, outFlags, nonce, hdr.traceID, hdr.streamID, res === null ? Buffer.alloc(0) : encodeMap(res));
  }

  unpackUnary(wire, nowUnix) {
    const now = number(nowUnix, nowSec()), hdr = this._unpack(wire, now);
    if (!hdr || hdr.streamID !== 0) return null;
    if (hdr.mode === MODE_KEEPALIVE) return !hdr.plain.length ? { hdr, req: null, now } : null;
    if (hdr.mode !== MODE_UNARY && hdr.mode !== MODE_HANDSHAKE) return null;
    const req = decodeMap(hdr.plain);
    return req ? { hdr, req, now } : null;
  }

  packUnary(req, res) {
    if (req.hdr.mode === MODE_KEEPALIVE) return this._pack(req.hdr, null, 0, req.now);
    res.boot_instance_id = this.bootInstanceID;
    return this._pack(req.hdr, res, 0, req.now);
  }

  runCtx(req, fn) { return requestContext.run({ connector: this, header: req.hdr, request: req.req }, fn); }

  handleInboundFrame(wire, nowUnix) {
    const req = this.unpackUnary(wire, nowUnix);
    if (!req) return null;
    if (req.hdr.mode === MODE_KEEPALIVE) return this.packUnary(req, null);
    let res;
    try { res = this.runCtx(req, () => this.dispatch(req.req, req.hdr.mode)); }
    catch (e) { res = errRes('exec_failed', e && e.message ? e.message : String(e)); }
    return this.packUnary(req, res);
  }

  async handleInboundFrameAsync(wire, nowUnix) {
    if (this.streamBridge) return this.streamBridge.handleUnaryFrame(wire, number(nowUnix, nowSec()));
    const req = this.unpackUnary(wire, nowUnix);
    if (!req) return null;
    if (req.hdr.mode === MODE_KEEPALIVE) return this.packUnary(req, null);
    let res;
    try {
      res = await this.runCtx(req, () => text(req.req.op) === 'plugin_exec' ? this.pluginExecAsync(req.req) : this.dispatch(req.req, req.hdr.mode));
    } catch (e) { res = errRes('exec_failed', e && e.message ? e.message : String(e)); }
    return this.packUnary(req, res);
  }

  runtimeInfo() {
    return {
      language: 'nodejs', version: process.version, container: 'node-eventloop',
      os: process.platform, arch: process.arch, work_dir: process.cwd(),
      path_sep: path.sep, worker_model: 'resident', reactive: this.reactive,
    };
  }

  capabilities() {
    return {
      status: 'ok', boot_instance_id: this.bootInstanceID, runtime: this.runtimeInfo(),
      capabilities: {
        memory_resident: this.memoryResident, local_cache_store: this.memoryResident ? 'vm_context' : 'none',
        websocket_upgrade: this.websocketUpgrade, http2_trailers: this.http2Trailers,
        chunked_streaming: this.chunkedStreaming, reverse_outbound: false,
        stream_staged: Boolean(this.streamEngine), host_track: 'nodejs_http',
      },
      limits: { max_payload_bytes: MAX_PAYLOAD, max_cache_bytes: MAX_CACHE, max_cached_plugins: MAX_PLUGINS },
      cached_plugins: Array.from(this.pluginCache.entries()).map(([id, e]) => id + '@' + e.ver),
      builtin_apis: ['sys.env_probe', 'fs.stat_read', 'log.tail'],
    };
  }

  dispatch(req, mode) {
    if (mode === MODE_HANDSHAKE) return number(req.ver, 0) === PROTO_VER ? this.capabilities() : errRes('version_mismatch');
    switch (text(req.op)) {
      case 'ping': return { status: 'ok', pong: '1', runtime: RUNTIME };
      case 'echo': return { status: 'ok', runtime: RUNTIME, data: req.data || Buffer.alloc(0), text: req.text, meta: req.meta };
      case 'transport_stage': return this.transportStage(req);
      case 'transport_unstage': return this.transportUnstage();
      case 'api.call': return this.callAPI(text(req.method), req.args || emptyMap());
      case 'plugin_load': return this.pluginLoad(req);
      case 'plugin_exec': return this.pluginExec(req);
      case 'plugin_list': return this.pluginList();
      case 'plugin_unload': return this.pluginUnload(req);
      default: return errRes('unknown_op');
    }
  }

  callAPI(method, args) {
    try {
      if (method === 'sys.env_probe') return okRes(this.environmentProbe());
      if (method === 'fs.stat_read' || method === 'log.tail') return this.fileAPI(method, args);
      return errRes('unknown_api');
    } catch (e) {
      if (e && e.nnepCode) return errRes(e.nnepCode, e.message);
      if (e && (e.code === 'ENOENT' || e.code === 'ENOTDIR')) return errRes('path_not_found');
      if (e && (e.code === 'EACCES' || e.code === 'EPERM')) return errRes('permission_denied');
      return errRes('io_error', e && e.message);
    }
  }

  environmentProbe() {
    const rt = this.runtimeInfo(), env = emptyMap();
    for (const k of ENV_KEYS) if (process.env[k]) env[k] = process.env[k];
    let total = 0n, free = 0n;
    try {
      const st = fs.statfsSync(process.cwd()), bs = BigInt(st.bsize);
      total = bs * BigInt(st.blocks); free = bs * BigInt(st.bavail);
    } catch (_) {}
    return {
      runtime: rt, language: rt.language, version: rt.version, os: rt.os, arch: rt.arch,
      work_dir: rt.work_dir, path_sep: rt.path_sep, env, environment: env,
      memory_bytes: BigInt(process.memoryUsage().rss), free_memory: BigInt(os.freemem()), total_memory: BigInt(os.totalmem()),
      disk_free_bytes: free, disk_total_bytes: total,
      mounts: [{ path: path.parse(process.cwd()).root, free_bytes: free, total_bytes: total }], temp_dir: os.tmpdir(),
    };
  }

  fileAPI(method, args) {
    const action = text(args.action, 'read');
    const target = this.resolvePath(text(args.path, action === 'list' ? process.cwd() : ''), args.allowed_roots);
    const stat = fs.statSync(target);
    if (stat.isDirectory()) {
      if (method === 'log.tail') throw apiErr('not_a_file');
      if (action === 'stat') return okRes(pathMetadata(target, stat));
      const page = Math.max(1, number(args.page, 1)), pageSize = Math.max(1, Math.min(500, number(args.page_size, 100)));
      const names = fs.readdirSync(target).sort();
      const entries = names.slice((page - 1) * pageSize, page * pageSize).map((n) => {
        const full = path.join(target, n); return pathMetadata(full, fs.lstatSync(full));
      });
      return okRes({ ok: '1', resolved_path: target, entries, total: names.length, page, page_size: pageSize, has_more: page * pageSize < names.length });
    }
    const meta = pathMetadata(target, stat);
    if (method === 'fs.stat_read' && action === 'stat') return okRes(meta);
    if (method === 'fs.stat_read' && action === 'hash') {
      meta.sha256 = this.hash(target, 'sha256'); meta.md5 = this.hash(target, 'md5');
      return okRes(meta);
    }
    const off = integer(args.offset, method === 'log.tail' ? meta.file_size : 0n);
    const limVal = integer(args.limit, integer(args.length, 65536n));
    if (off < 0n || off > meta.file_size) throw apiErr('invalid_range');
    if (limVal < 0n) throw apiErr('invalid_argument');
    const lim = Number(limVal > 262144n ? 262144n : limVal);
    const fd = fs.openSync(target, 'r');
    try {
      const buf = Buffer.alloc(Math.min(lim, Number(meta.file_size - off)));
      const n = fs.readSync(fd, buf, 0, buf.length, Number(off)), next = off + BigInt(n);
      return okRes(Object.assign(meta, { content: buf.subarray(0, n), offset: off, next_offset: next, eof: next >= meta.file_size }));
    } finally { fs.closeSync(fd); }
  }

  resolvePath(raw, reqRoots) {
    if (!raw) throw apiErr('invalid_argument', 'path required');
    const target = fs.realpathSync(path.resolve(raw)), parsed = allowedRootValues(reqRoots);
    const roots = (Array.isArray(reqRoots) && !reqRoots.length) ? [] : (parsed.length ? parsed : allowedRootValues(this.allowedRoots));
    const realRoots = roots.map((r) => { try { return fs.realpathSync(path.resolve(r)); } catch (_) { return path.resolve(r); } });
    const within = (r) => target === r || target.startsWith(r.endsWith(path.sep) ? r : r + path.sep);
    if (realRoots.length && !realRoots.some(within)) throw apiErr('permission_denied', 'outside allowed_roots');
    return target;
  }

  hash(file, algo) {
    const h = crypto.createHash(algo), fd = fs.openSync(file, 'r');
    try {
      const buf = alloc(65536); let n;
      while ((n = fs.readSync(fd, buf, 0, buf.length, null)) > 0) h.update(buf.subarray(0, n));
      return h.digest('hex');
    } finally { fs.closeSync(fd); }
  }

  validatePlugin(id, ver, payload, digest, sizeCode) {
    if (!RE_ID.test(id)) throw codedErr('invalid_plugin_id');
    if (!RE_VER.test(ver)) throw codedErr('invalid_plugin_ver');
    if (!isBuf(payload) || !payload.length || payload.length > MAX_PAYLOAD) throw codedErr(sizeCode || 'invalid_payload');
    const actual = sha256(payload);
    if (digest && (!isBuf(digest) || digest.length !== 32 || !safeEq(digest, actual))) throw codedErr('digest_mismatch');
    return actual;
  }

  _load(id, ver, payload, digest) {
    const actual = this.validatePlugin(id, ver, payload, digest, 'invalid_payload');
    const ex = this.pluginCache.get(id);
    if (ex && ex.ver === ver && ex.sha256.equals(actual)) {
      this.pluginCache.delete(id); this.pluginCache.set(id, ex);
      return { entry: ex, loaded: false };
    }
    const entry = this.compile(id, ver, actual, payload);
    this.putCache(id, entry);
    return { entry, loaded: true };
  }

  pluginLoad(req) {
    if (!this.memoryResident) return errRes('cache_unsupported');
    try {
      const r = this._load(text(req.plugin_id), text(req.plugin_ver), req.payload, req.sha256);
      return { status: 'ok', runtime: RUNTIME, plugin_id: r.entry.id, plugin_ver: r.entry.ver, already_loaded: r.loaded ? '0' : '1' };
    } catch (e) { return errRes(e.code || 'load_failed', e.message); }
  }

  preparePluginExec(req) {
    const id = text(req.plugin_id, 'ephemeral'), ver = text(req.plugin_ver, '0');
    let entry, cacheHit = false, ephemeral = false;
    if (isBuf(req.payload) && req.payload.length) {
      if (bool(req.cache) && this.memoryResident) {
        const r = this._load(id, ver, req.payload, req.sha256); entry = r.entry; cacheHit = !r.loaded;
      } else {
        entry = this.compile(id, ver, this.validatePlugin(id, ver, req.payload, req.sha256, 'payload_too_large'), req.payload);
        ephemeral = true;
      }
    } else {
      entry = this.pluginCache.get(id);
      if (!entry) throw codedErr('plugin_not_staged');
      if (ver && entry.ver !== ver) throw codedErr('plugin_version_mismatch');
      if (isBuf(req.sha256) && req.sha256.length === 32 && !safeEq(entry.sha256, req.sha256)) throw codedErr('plugin_version_mismatch');
      this.pluginCache.delete(id); this.pluginCache.set(id, entry); cacheHit = true;
    }
    const args = req.args || emptyMap();
    if (!isPlainObj(args)) { if (ephemeral) this.closeEntry(entry); throw codedErr('invalid_payload', 'args must be a map'); }
    return { id, ver, entry, cacheHit, ephemeral, args, started: Date.now() };
  }

  execPrepared(prep, ms) {
    const { entry, args } = prep;
    try { entry.context.__args = args; return entry.invoke.runInContext(entry.context, { timeout: clampMs(ms) }); }
    finally { entry.context.__args = null; }
  }

  pluginResp(prep, res) {
    prep.entry.hits++;
    return Object.assign(okRes(res), {
      plugin_id: prep.id, plugin_ver: prep.entry.ver, cache_hit: prep.cacheHit ? '1' : '0',
      duration_ms: String(Date.now() - prep.started), result: res,
    });
  }

  pluginErr(e) { return errRes(e.code === 'ERR_SCRIPT_EXECUTION_TIMEOUT' ? 'exec_timeout' : e.code || 'exec_failed', e.message); }

  pluginExec(req) {
    let prep;
    try {
      prep = this.preparePluginExec(req);
      const res = this.execPrepared(prep, req.timeout_ms);
      if (!isPlainObj(res)) throw codedErr('abi_mismatch');
      return this.pluginResp(prep, res);
    } catch (e) { return this.pluginErr(e); }
    finally { if (prep && prep.ephemeral) this.closeEntry(prep.entry); }
  }

  async pluginExecAsync(req) {
    let prep, timer;
    try {
      prep = this.preparePluginExec(req);
      let res = this.execPrepared(prep, req.timeout_ms);
      if (res && typeof res.then === 'function') {
        const deadline = new Promise((_, rej) => {
          timer = setTimeout(() => rej(codedErr('exec_timeout')), clampMs(req.timeout_ms));
          timer.unref();
        });
        res = await Promise.race([res, deadline]);
      }
      if (!isPlainObj(res)) throw codedErr('abi_mismatch');
      return this.pluginResp(prep, res);
    } catch (e) { return this.pluginErr(e); }
    finally { if (timer) clearTimeout(timer); if (prep && prep.ephemeral) this.closeEntry(prep.entry); }
  }

  pluginList() {
    const list = Array.from(this.pluginCache.values());
    return {
      status: 'ok', runtime: RUNTIME, cache_mode: this.memoryResident ? 'vm_context' : 'none',
      cache_count: this.pluginCache.size, cache_cap: MAX_PLUGINS, cache_bytes: this.cacheBytes,
      cache_max_bytes: MAX_CACHE, max_payload_bytes: MAX_PAYLOAD,
      plugins: list.map((e) => e.id + '@' + e.ver),
      plugin_details: list.map((e) => ({ plugin_id: e.id, plugin_ver: e.ver, hits: e.hits, size: e.size, sha256: e.sha256.toString('hex') })),
    };
  }

  evict(id, entry) { this.pluginCache.delete(id); this.cacheBytes -= entry.size; this.closeEntry(entry); }

  pluginUnload(req) {
    const id = text(req.plugin_id); let count = 0;
    if (id === '*') {
      count = this.pluginCache.size;
      for (const e of this.pluginCache.values()) this.closeEntry(e);
      this.pluginCache.clear(); this.cacheBytes = 0;
    } else if (this.pluginCache.has(id)) { this.evict(id, this.pluginCache.get(id)); count = 1; }
    return { status: 'ok', runtime: RUNTIME, unloaded: count };
  }

  compile(id, ver, digest, payload) {
    const allowed = this.allowedModules, timers = new Set(), noop = () => {};
    const requireAllowed = (name) => {
      const norm = String(name).replace(/^node:/, '');
      if (!allowed.has(norm)) fail('module not allowed: ' + name);
      return require(norm);
    };
    const sandbox = {
      Buffer, TextEncoder, TextDecoder, URL, process, queueMicrotask, __requestContext: requestContext,
      console: { log: noop, warn: noop, error: noop, info: noop, debug: noop },
      setTimeout(cb, d, ...a) {
        let t; t = setTimeout((...v) => { timers.delete(t); cb(...v); }, Math.max(0, Math.min(MAX_TIMEOUT, Number(d) || 0)), ...a);
        t.unref(); timers.add(t); return t;
      },
      clearTimeout(t) { clearTimeout(t); timers.delete(t); },
      setInterval(cb, d, ...a) {
        const t = setInterval(cb, Math.max(1, Math.min(MAX_TIMEOUT, Number(d) || 0)), ...a);
        t.unref(); timers.add(t); return t;
      },
      clearInterval(t) { clearInterval(t); timers.delete(t); },
      __args: null, __execFn: null, __closeFn: null,
    };
    const ctx = vm.createContext(sandbox), mod = { exports: {} };
    new vm.Script('(function(exports, require, module){"use strict";\n' + payload.toString('utf8') + '\n})', { filename: 'noone:' + id }).runInContext(ctx, { timeout: 2000 })(mod.exports, requireAllowed, mod);
    const exp = mod.exports;
    const execFn = typeof exp === 'function' ? exp : exp && typeof exp.exec === 'function' ? exp.exec.bind(exp) : null;
    if (!execFn) throw codedErr('abi_mismatch');
    ctx.__execFn = execFn;
    ctx.__closeFn = exp && typeof exp.close === 'function' ? exp.close.bind(exp) : null;
    return { id, ver, sha256: digest, size: payload.length, hits: 0, timers, context: ctx, exported: exp, invoke: new vm.Script('__execFn(__args)'), close: new vm.Script('if(__closeFn)__closeFn()') };
  }

  putCache(id, entry) {
    const old = this.pluginCache.get(id);
    if (old) this.evict(id, old);
    while (this.pluginCache.size && (this.pluginCache.size >= MAX_PLUGINS || this.cacheBytes + entry.size > MAX_CACHE)) {
      const oldest = this.pluginCache.keys().next().value;
      this.evict(oldest, this.pluginCache.get(oldest));
    }
    this.pluginCache.set(id, entry); this.cacheBytes += entry.size;
  }

  closeEntry(entry) {
    for (const t of entry.timers) { clearTimeout(t); clearInterval(t); }
    entry.timers.clear();
    try { entry.close.runInContext(entry.context, { timeout: 1000 }); } catch (_) {}
    entry.context.__execFn = null; entry.context.__closeFn = null;
  }

  attachServer(server) {
    if (!server || typeof server.on !== 'function' || typeof server.removeListener !== 'function') throw new TypeError('server is required');
    this.server = server; this.websocketUpgrade = true; this.chunkedStreaming = true;
    this.http2Trailers = this.http2Trailers || server.constructor.name === 'Http2Server' || server.constructor.name === 'Http2SecureServer';
    if (this.streamBridge) this.streamBridge.mount();
    return server;
  }

  setUpgradeGate(gate) { this.upgradeGate = typeof gate === 'function' ? gate : null; }
  streamNonce() { const h = Buffer.alloc(4); h.writeUInt32BE(nowSec()); return concat([h, rand(8)]); }
  streamError(code) { return errRes(code); }
  streamPack(mode, flags, nonce, traceID, streamID, plain) { return packFrame(this.keys, this.endpointID, mode, flags | FLAG_RESP, nonce, traceID, streamID, plain); }
  streamUnpack(wire, now, guard) { return this._unpack(wire, now, guard); }
  streamDecode(raw) { return decodeNTLV(raw, true); }
  streamEncode(map) { return encodeMap(map); }
  streamDispatch(req, hdr) { return requestContext.run({ connector: this, header: hdr, request: req }, () => this.dispatch(req, hdr.mode)); }

  transportStage(req) {
    if (!this.memoryResident) return errRes('capability_unsupported');
    const payload = req.mux_payload, digest = req.mux_sha256;
    if (!isBuf(payload) || !payload.length || payload.length > MAX_FRAME || !isBuf(digest) || digest.length !== 32 || !safeEq(digest, sha256(payload))) {
      return errRes('digest_mismatch');
    }
    if (this.streamEngine) return this.transportResult(true);
    let loaded = null;
    const prevUpgrades = this.server ? this.server.rawListeners('upgrade').map((fn) => ({ once: typeof fn.listener === 'function', fn: fn.listener || fn })) : [];
    try {
      const mod = { exports: {} };
      const requireAllowed = (name) => { if (String(name).replace(/^node:/, '') !== 'crypto') fail('module not allowed'); return require('crypto'); };
      new vm.Script('(function(module,exports,require,owner){' + payload.toString('utf8') + '\n})', { filename: 'noone:mux' }).runInThisContext({ timeout: 2000 })(mod, mod.exports, requireAllowed, this);
      loaded = mod.exports;
      if (!loaded || typeof loaded.mount !== 'function' || typeof loaded.unmount !== 'function' || typeof loaded.handleUnaryFrame !== 'function') fail('invalid stream extension');
      loaded.mount();
      this.streamBridge = loaded; this.streamEngine = loaded;
      return this.transportResult(true);
    } catch (err) {
      if (loaded) try { loaded.unmount(true); } catch (_) {}
      this.streamEngine = null; this.streamBridge = null;
      if (this.server) {
        this.server.removeAllListeners('upgrade');
        for (const item of prevUpgrades) item.once ? this.server.once('upgrade', item.fn) : this.server.on('upgrade', item.fn);
      }
      return errRes('stage_failed', err && err.message);
    }
  }

  transportUnstage() {
    const engine = this.streamEngine;
    this.streamEngine = null; this.streamBridge = null; this.sessions.clear();
    if (engine) engine.unmount();
    return this.transportResult(false);
  }

  transportResult(staged) {
    return { status: 'ok', runtime: RUNTIME, stream_staged: staged, capabilities: Object.assign({}, this.capabilities().capabilities) };
  }
}

module.exports = { NoOneConnector, encodeNTLV, decodeNTLV, encodeMap, decodeMap, packFrame, deriveKeys, requestContext };
