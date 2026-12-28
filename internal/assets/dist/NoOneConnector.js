'use strict';

const crypto = require('crypto');
const zlib = require('zlib');
const vm = require('vm');
const fs = require('fs');
const path = require('path');
const os = require('os');
const { AsyncLocalStorage } = require('async_hooks');

const HEADER_SIZE = 48, TAG_SIZE = 16, MIN_FRAME = 64, MAX_FRAME = 1048576;
const PROTO_VER = 4, MAX_SKEW = 120, MAX_DEPTH = 16, MAX_ELEMS = 16384;
const MAX_SAFE = 9007199254740991;
const MODE_UNARY = 0, MODE_HANDSHAKE = 1, MODE_KEEPALIVE = 7, MODE_POLICY = 8;
const FLAG_RESP = 1, FLAG_GZIP = 8, FLAG_ERR = 16;
const SUITE_AES_GCM = 1, SUITE_AES_CTR_HMAC = 2, SUITE_CHACHA_POLY = 3;
const MAX_PAYLOAD = 262144, MAX_PLUGINS = 16, MAX_CACHE = 2097152, MAX_DETAIL = 512;
const DEF_TIMEOUT = 5000, MAX_TIMEOUT = 30000;
const RUNTIME = 'nodejs ' + process.version;
const ALLOWED_MODS = new Set(['os', 'v8', 'path', 'util', 'crypto', 'zlib', 'perf_hooks', 'url', 'querystring', 'fs', 'net', 'tls', 'http', 'https', 'child_process', 'dgram', 'dns', 'sqlite']);
const MUX_MODS = new Set(['crypto', 'net', 'dns', 'zlib', 'child_process', 'os', 'fs']);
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
const fail = (msg) => { throw new Error(msg); };
const clampMs = (v) => Math.max(50, Math.min(MAX_TIMEOUT, number(v, DEF_TIMEOUT)));

function tlvHead(tag, len) {
  const h = alloc(5);
  h[0] = tag;
  h.writeUInt32BE(len, 1);
  return h;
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
    base, prk, magic: exp('nnep4/magic\x01').subarray(0, 2),
    c2eEnc: exp('nnep4/c2e/enc\x01'), c2eMac: exp('nnep4/c2e/mac\x01'),
    e2cEnc: exp('nnep4/e2c/enc\x01'), e2cMac: exp('nnep4/e2c/mac\x01'),
  };
}

function deriveSessionKeys(prk, clientSalt, serverSalt, suite) {
  const seed = concat([clientSalt, serverSalt]);
  const keyLen = (suite === SUITE_AES_GCM || suite === SUITE_AES_CTR_HMAC) ? 16 : 32;
  const exp = (lbl) => hmac256(prk, concat([Buffer.from(lbl, 'latin1'), seed]));
  return {
    suite,
    c2eEnc: exp('nnep4/sess/c2e/enc').subarray(0, keyLen),
    c2eMac: exp('nnep4/sess/c2e/mac'),
    c2eIV: exp('nnep4/sess/c2e/iv').subarray(0, 12),
    e2cEnc: exp('nnep4/sess/e2c/enc').subarray(0, keyLen),
    e2cMac: exp('nnep4/sess/e2c/mac'),
    e2cIV: exp('nnep4/sess/e2c/iv').subarray(0, 12),
  };
}

function sealAEAD(suite, encKey, macKey, nonce, aad, plain, bindNonce) {
  if (suite === SUITE_AES_GCM || suite === SUITE_CHACHA_POLY) {
    const algo = suite === SUITE_AES_GCM ? 'aes-128-gcm' : 'chacha20-poly1305';
    const key = suite === SUITE_AES_GCM ? encKey.subarray(0, 16) : encKey;
    const c = suite === SUITE_AES_GCM ? crypto.createCipheriv(algo, key, nonce) : crypto.createCipheriv(algo, key, nonce, { authTagLength: TAG_SIZE });
    c.setAAD(aad);
    const ct = plain.length ? concat([c.update(plain), c.final()]) : c.final();
    return { ct, tag: c.getAuthTag() };
  }
  if (suite === SUITE_AES_CTR_HMAC) {
    let ct = Buffer.alloc(0);
    if (plain.length) {
      const iv = alloc(16); nonce.copy(iv, 0, 0, 12); iv.writeUInt32BE(1, 12);
      const c = crypto.createCipheriv('aes-128-ctr', encKey.subarray(0, 16), iv);
      ct = concat([c.update(plain), c.final()]);
    }
    const m = crypto.createHmac('sha256', macKey);
    if (bindNonce) m.update(nonce);
    return { ct, tag: m.update(aad).update(ct).digest().subarray(0, TAG_SIZE) };
  }
  fail('unsupported cipher suite');
}

function openAEAD(suite, encKey, macKey, nonce, aad, ct, tag, bindNonce) {
  try {
    if (suite === SUITE_AES_GCM || suite === SUITE_CHACHA_POLY) {
      const algo = suite === SUITE_AES_GCM ? 'aes-128-gcm' : 'chacha20-poly1305';
      const key = suite === SUITE_AES_GCM ? encKey.subarray(0, 16) : encKey;
      const d = suite === SUITE_AES_GCM ? crypto.createDecipheriv(algo, key, nonce) : crypto.createDecipheriv(algo, key, nonce, { authTagLength: TAG_SIZE });
      d.setAAD(aad); d.setAuthTag(tag);
      return concat([d.update(ct), d.final()]);
    }
    if (suite === SUITE_AES_CTR_HMAC) {
      const m = crypto.createHmac('sha256', macKey);
      if (bindNonce) m.update(nonce);
      if (!safeEq(m.update(aad).update(ct).digest().subarray(0, TAG_SIZE), tag)) return null;
      if (!ct.length) return Buffer.alloc(0);
      const iv = alloc(16); nonce.copy(iv, 0, 0, 12); iv.writeUInt32BE(1, 12);
      const d = crypto.createDecipheriv('aes-128-ctr', encKey.subarray(0, 16), iv);
      return concat([d.update(ct), d.final()]);
    }
  } catch (_) {}
  return null;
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

function packFrame(keys, epID, mode, flags, suite, nonce, traceID, plain) {
  const s = suite || SUITE_AES_GCM;
  if (!isBuf(plain)) plain = Buffer.from(plain || '');
  if (plain.length > MAX_FRAME) fail('payload too large');
  const h = Buffer.alloc(HEADER_SIZE);
  keys.magic.copy(h, 0);
  h[2] = (PROTO_VER << 4) | (mode & 15);
  h[3] = flags & 255;
  h[4] = s & 255;
  h[5] = (plain.length >>> 16) & 255;
  h[6] = (plain.length >>> 8) & 255;
  h[7] = plain.length & 255;
  epID.copy(h, 8, 0, 16);
  nonce.copy(h, 24, 0, 12);
  traceID.copy(h, 36, 0, 12);
  const isResp = (flags & FLAG_RESP) !== 0;
  const { ct, tag } = sealAEAD(s, isResp ? keys.e2cEnc : keys.c2eEnc, isResp ? keys.e2cMac : keys.c2eMac, nonce, h, plain);
  return concat([h, ct, tag]);
}

function unpackFrame(keys, wire, expectResp, now) {
  if (!isBuf(wire) || wire.length < MIN_FRAME || wire.length > MIN_FRAME + MAX_FRAME) return null;
  if (wire[0] !== keys.magic[0] || wire[1] !== keys.magic[1]) return null;
  const ver = wire[2] >>> 4, mode = wire[2] & 15, flags = wire[3], suite = wire[4];
  if (ver !== PROTO_VER || mode > MODE_POLICY) return null;
  if ((flags & FLAG_RESP) !== (expectResp ? FLAG_RESP : 0)) return null;
  if (suite !== SUITE_AES_GCM && suite !== SUITE_AES_CTR_HMAC && suite !== SUITE_CHACHA_POLY) return null;
  const n = (wire[5] << 16) | (wire[6] << 8) | wire[7];
  if (n > MAX_FRAME || wire.length !== MIN_FRAME + n) return null;
  if (!wire.subarray(8, 20).equals(keys.base)) return null;
  if (Math.abs(number(now, nowSec()) - wire.readUInt32BE(24)) > MAX_SKEW) return null;
  const nonce = Buffer.from(wire.subarray(24, 36));
  const aad = wire.subarray(0, HEADER_SIZE);
  const ct = wire.subarray(HEADER_SIZE, HEADER_SIZE + n);
  const tag = wire.subarray(HEADER_SIZE + n);
  let plain = openAEAD(suite, expectResp ? keys.e2cEnc : keys.c2eEnc, expectResp ? keys.e2cMac : keys.c2eMac, nonce, aad, ct, tag);
  if (plain === null) return null;
  if ((flags & FLAG_GZIP) && plain.length) {
    try { plain = zlib.gunzipSync(plain, { maxOutputLength: MAX_FRAME }); } catch (_) { return null; }
  }
  return {
    mode, flags, suite,
    endpointID: Buffer.from(wire.subarray(8, 24)),
    nonce,
    traceID: Buffer.from(wire.subarray(36, 48)),
    payloadLength: n,
    plain,
  };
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
    this.streamEngineDigest = null;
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

  _unpack(wire, now) {
    const hdr = unpackFrame(this.keys, wire, false, now);
    if (!hdr) return null;
    if (!this.replay.accept(hdr.nonce)) return null;
    return hdr;
  }

  _pack(hdr, res, flags, now) {
    let outFlags = (flags || 0) | FLAG_RESP;
    if (res && res.status === 'error') outFlags |= FLAG_ERR;
    let raw = res === null ? Buffer.alloc(0) : encodeMap(res);
    if (hdr.mode === MODE_UNARY && raw.length >= 1024) {
      try { const gz = zlib.gzipSync(raw, { level: 1 }); if (gz.length <= (raw.length * 85) / 100) { raw = gz; outFlags |= FLAG_GZIP; } } catch (_) {}
    }
    const nonce = Buffer.alloc(12);
    nonce.writeUInt32BE(number(now, nowSec()) >>> 0, 0);
    rand(8).copy(nonce, 4);
    return packFrame(this.keys, this.endpointID, hdr.mode, outFlags, hdr.suite || SUITE_AES_GCM, nonce, hdr.traceID, raw);
  }

  unpackUnary(wire, nowUnix) {
    const now = number(nowUnix, nowSec()), hdr = this._unpack(wire, now);
    if (!hdr) return null;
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
        stream_staged: Boolean(this.streamEngine), host_track: 'nodejs_http', gzip_supported: true,
      },
      limits: { max_payload_bytes: MAX_PAYLOAD, max_cache_bytes: MAX_CACHE, max_cached_plugins: MAX_PLUGINS },
      cached_plugins: Array.from(this.pluginCache.entries()).map(([id, e]) => id + '@' + e.ver),
      builtin_apis: ['sys.env_probe'],
    };
  }

  dispatch(req, mode) {
    if (mode === MODE_HANDSHAKE || text(req.op) === 'handshake') return number(req.ver, 0) === PROTO_VER ? this.capabilities() : errRes('version_mismatch');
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

  callAPI(method) {
    if (method === 'sys.env_probe') return okRes(this.environmentProbe());
    return errRes('unknown_api');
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
      return require(norm === 'sqlite' ? 'node:sqlite' : norm);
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
    new vm.Script('(function(exports, require, module){"use strict";\n' + payload.toString('utf8') + '\n})', { filename: 'ext:' + id }).runInContext(ctx, { timeout: 2000 })(mod.exports, requireAllowed, mod);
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
  streamPack(mode, flags, suite, nonce, traceID, plain) { return packFrame(this.keys, this.endpointID, mode, flags | FLAG_RESP, suite || SUITE_AES_GCM, nonce, traceID, plain); }
  streamUnpack(wire, now) { return this._unpack(wire, now); }
  deriveSessionKeys(clientSalt, serverSalt, suite) { return deriveSessionKeys(this.keys.prk, clientSalt, serverSalt, suite); }
  sealAEAD(suite, encKey, macKey, nonce, aad, plain, bindNonce) { return sealAEAD(suite, encKey, macKey, nonce, aad, plain, bindNonce); }
  openAEAD(suite, encKey, macKey, nonce, aad, ct, tag, bindNonce) { return openAEAD(suite, encKey, macKey, nonce, aad, ct, tag, bindNonce); }
  streamDecode(raw) { return decodeNTLV(raw, true); }
  streamEncode(map) { return encodeMap(map); }
  streamDispatch(req, hdr) { return requestContext.run({ connector: this, header: hdr, request: req }, () => this.dispatch(req, hdr.mode)); }

  transportStage(req) {
    if (!this.memoryResident) return errRes('capability_unsupported');
    const payload = req.mux_payload, digest = req.mux_sha256;
    if (!isBuf(payload) || !payload.length || payload.length > MAX_FRAME || !isBuf(digest) || digest.length !== 32 || !safeEq(digest, sha256(payload))) {
      return errRes('digest_mismatch');
    }
    if (this.streamEngine && this.streamEngineDigest && safeEq(this.streamEngineDigest, digest)) {
      return this.transportResult(true);
    }
    let loaded = null;
    const prevEngine = this.streamEngine;
    const prevUpgrades = this.server ? this.server.rawListeners('upgrade').map((fn) => ({ once: typeof fn.listener === 'function', fn: fn.listener || fn })) : [];
    try {
      const mod = { exports: {} };
      const requireAllowed = (name) => {
        const norm = String(name).replace(/^node:/, '');
        if (!MUX_MODS.has(norm)) fail('module not allowed');
        return require(norm);
      };
      new vm.Script('(function(module,exports,require,owner){' + payload.toString('utf8') + '\n})', { filename: 'ext:mux' }).runInThisContext({ timeout: 2000 })(mod, mod.exports, requireAllowed, this);
      loaded = mod.exports;
      if (!loaded || typeof loaded.mount !== 'function' || typeof loaded.unmount !== 'function' || typeof loaded.handleUnaryFrame !== 'function') fail('invalid stream extension');
      if (prevEngine) {
        this.streamEngine = null; this.streamBridge = null; this.streamEngineDigest = null; this.sessions.clear();
        try { prevEngine.unmount(); } catch (_) {}
      }
      loaded.mount();
      this.streamBridge = loaded; this.streamEngine = loaded; this.streamEngineDigest = Buffer.from(digest);
      return this.transportResult(true);
    } catch (err) {
      if (loaded) try { loaded.unmount(true); } catch (_) {}
      this.streamEngine = null; this.streamBridge = null; this.streamEngineDigest = null;
      if (this.server) {
        this.server.removeAllListeners('upgrade');
        for (const item of prevUpgrades) item.once ? this.server.once('upgrade', item.fn) : this.server.on('upgrade', item.fn);
      }
      return errRes('stage_failed', err && err.message);
    }
  }

  transportUnstage() {
    const engine = this.streamEngine;
    this.streamEngine = null; this.streamBridge = null; this.streamEngineDigest = null; this.sessions.clear();
    if (engine) engine.unmount();
    return this.transportResult(false);
  }

  transportResult(staged) {
    return { status: 'ok', runtime: RUNTIME, stream_staged: staged, capabilities: Object.assign({}, this.capabilities().capabilities) };
  }
}

module.exports = {
  NoOneConnector, encodeNTLV, decodeNTLV, encodeMap, decodeMap,
  packFrame, unpackFrame, deriveKeys, deriveSessionKeys, sealAEAD, openAEAD, requestContext,
};
