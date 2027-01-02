'use strict';
const C = require('crypto'), Z = require('zlib'), vm = require('vm'), fs = require('fs'), path = require('path'), os = require('os');
const { AsyncLocalStorage } = require('async_hooks');
const B = Buffer, isBuf = B.isBuffer, alloc = B.allocUnsafe, bFrom = B.from, concat = B.concat;
const rand = C.randomBytes, safeEq = C.timingSafeEqual;
const HDR_SZ = 48, NONCE_SZ = 12, TAG_SZ = 16, MIN_FRAME = 76, MAX_FRAME = 1048576, DUP_HDR = 52;
const VER = 5, SKEW = 120, MAX_D = 16, MAX_E = 16384, MAX_SAFE = 9007199254740991;
const M_UNARY = 0, M_HS = 1, M_KA = 7, M_POL = 8;
const F_RESP = 1, F_GZ = 8, F_ERR = 16, F_BOOT = 32, F_DUP = 64;
const D_SL = 0x50, D_DUP = 0x51, S_GCM = 1, S_CTR = 2, S_CC = 3, SUITES = [1, 3, 2];
const MAX_PL = 262144, MAX_PLUG = 16, MAX_CACHE = 2097152, MAX_DET = 512, DEF_MS = 5000, MAX_MS = 30000;
const RT = 'nodejs ' + process.version;
const ALLOW_MODS = new Set(['os', 'v8', 'path', 'util', 'crypto', 'zlib', 'perf_hooks', 'url', 'querystring', 'fs', 'net', 'tls', 'http', 'https', 'child_process', 'dgram', 'dns', 'sqlite']);
const MUX_MODS = new Set(['crypto', 'net', 'dns', 'zlib', 'child_process', 'os', 'fs']);
const ENV_K = ['APP_ENV', 'HOSTNAME', 'OS', 'PATH', 'HOME', 'USER', 'LANG', 'TEMP', 'TMP', 'COMPUTERNAME', 'PROCESSOR_ARCHITECTURE'];
const RE_ID = /^[A-Za-z0-9._-]{1,64}$/, RE_VER = /^[A-Za-z0-9._+-]{1,32}$/;
const requestContext = new AsyncLocalStorage();
const emptyMap = () => Object.create(null);
const nowSec = () => Math.floor(Date.now() / 1000);
const sha256 = (d) => C.createHash('sha256').update(d).digest();
const hmac256 = (k, d) => C.createHmac('sha256', k).update(d).digest();
const codedErr = (code, msg) => Object.assign(new Error(msg || code), { code });
const fail = (msg) => { throw new Error(msg); };
const clampMs = (v) => Math.max(50, Math.min(MAX_MS, num(v, DEF_MS)));
const tlvH = (t, l) => { const h = alloc(5); h[0] = t; h.writeUInt32BE(l, 1); return h; };
const u32 = (b, o) => { if (o + 4 > b.length) fail('truncated uint32'); return b.readUInt32BE(o); };

function encodeNTLV(val) {
  const p = []; let e = 0;
  function w(v, d) {
    if (d > MAX_D || ++e > MAX_E) fail('NTLV limit');
    if (v === null || v === undefined) { p.push(bFrom([0])); return; }
    if (typeof v === 'boolean') { p.push(bFrom([1, v ? 1 : 0])); return; }
    if (typeof v === 'bigint' || typeof v === 'number') {
      if (typeof v === 'number') {
        if (!Number.isSafeInteger(v)) fail('unsafe number');
        if (v >= -2147483648 && v <= 2147483647) { const b = alloc(5); b[0] = 2; b.writeInt32BE(v, 1); p.push(b); return; }
        v = BigInt(v);
      } else if (v > 9223372036854775807n || v < -9223372036854775808n) fail('int64 range');
      const b = alloc(9); b[0] = 3; b.writeBigInt64BE(v, 1); p.push(b); return;
    }
    if (typeof v === 'string') { const r = bFrom(v, 'utf8'); p.push(tlvH(4, r.length), r); return; }
    if (isBuf(v)) { p.push(tlvH(5, v.length), v); return; }
    if (Array.isArray(v)) { p.push(tlvH(6, v.length)); for (const x of v) w(x, d + 1); return; }
    if (typeof v === 'object' && Object.prototype.toString.call(v) === '[object Object]') {
      const ks = Object.keys(v).map((k) => [bFrom(k, 'utf8'), v[k]]).sort((a, b) => a[0].compare(b[0]));
      p.push(tlvH(7, ks.length));
      for (const [kb, kv] of ks) {
        if (kb.length > 65535) fail('key too long');
        const kh = alloc(2); kh.writeUInt16BE(kb.length, 0); p.push(kh, kb); w(kv, d + 1);
      }
      return;
    }
    fail('unsupported NTLV');
  }
  w(val, 0); return concat(p);
}

function decodeNTLV(raw, rootMap) {
  if (!isBuf(raw) || !raw.length) return null;
  let o = 0, e = 0;
  function r(d) {
    if (d > MAX_D || ++e > MAX_E || o >= raw.length) fail('NTLV limit');
    const t = raw[o++];
    if (t === 0) return null;
    if (t === 1) { if (o >= raw.length || raw[o] > 1) fail('bad bool'); return raw[o++] === 1; }
    if (t === 2) { if (o + 4 > raw.length) fail('bad int32'); const v = raw.readInt32BE(o); o += 4; return v; }
    if (t === 3) { if (o + 8 > raw.length) fail('bad int64'); const v = raw.readBigInt64BE(o); o += 8; return v; }
    if (t < 4 || t > 7) fail('bad tag');
    const n = u32(raw, o); o += 4;
    if (t === 4 || t === 5) {
      if (n > raw.length - o) fail('truncated');
      const v = t === 4 ? raw.toString('utf8', o, o + n) : bFrom(raw.subarray(o, o + n));
      o += n; return v;
    }
    if (t === 6) { if (n > raw.length - o) fail('truncated'); const a = []; for (let i = 0; i < n; i++) a.push(r(d + 1)); return a; }
    if (n * 3 > raw.length - o) fail('truncated');
    const m = emptyMap();
    for (let i = 0; i < n; i++) {
      if (o + 2 > raw.length) fail('truncated');
      const l = raw.readUInt16BE(o); o += 2; if (l > raw.length - o) fail('truncated');
      const k = raw.toString('utf8', o, o + l); o += l;
      Object.defineProperty(m, k, { value: r(d + 1), enumerable: true, configurable: true, writable: true });
    }
    return m;
  }
  try {
    const v = r(0);
    if (o !== raw.length || (rootMap && (v === null || Array.isArray(v) || isBuf(v) || typeof v !== 'object'))) return null;
    return v;
  } catch (_) { return null; }
}

const encodeMap = (m) => encodeNTLV(m || emptyMap());
const decodeMap = (r) => decodeNTLV(r, true);
const bool = (v) => v === true || v === 1 || v === '1' || v === 'true';
const str = (v, fb) => (v === undefined || v === null) ? (fb || '') : (isBuf(v) ? v.toString('utf8') : String(v));
function num(v, fb) {
  if (v === undefined || v === null || v === '') return fb;
  if (typeof v === 'bigint' && v <= BigInt(MAX_SAFE) && v >= -BigInt(MAX_SAFE)) return Number(v);
  if (typeof v === 'number' && Number.isSafeInteger(v)) return v;
  const n = Number(str(v, '')); return Number.isSafeInteger(n) ? n : fb;
}
function errRes(code, detail) {
  const out = { status: 'error', error: code, error_code: code, runtime: RT };
  if (detail) out.error_detail = bFrom(String(detail), 'utf8').subarray(0, MAX_DET);
  return out;
}
const okRes = (d) => ({ status: 'ok', runtime: RT, data: d || emptyMap() });
const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v) && !isBuf(v) && typeof v.then !== 'function';

function deriveKeys(psk, siteBaseID) {
  const base = siteBaseID ? bFrom(siteBaseID) : C.createHash('sha256').update('NNEP2-EP').update(psk).digest().subarray(0, 12);
  if (base.length !== 12) fail('siteBaseID must be 12 bytes');
  const prk = hmac256(base, psk), x = (l) => hmac256(prk, 'nnep5/' + l + '\x01');
  return { base, prk, magic: x('magic').subarray(0, 2), c2eEnc: x('c2e/enc'), c2eMac: x('c2e/mac'), e2cEnc: x('e2c/enc'), e2cMac: x('e2c/mac') };
}
function deriveSessionKeys(prk, cSalt, sSalt, suite) {
  const sd = concat([cSalt, sSalt]), kl = (suite === S_GCM || suite === S_CTR) ? 16 : 32;
  const x = (l) => hmac256(prk, concat([bFrom('nnep5/sess/' + l, 'latin1'), sd]));
  return {
    suite,
    c2eEnc: x('c2e/enc').subarray(0, kl), c2eMac: x('c2e/mac'), c2eIV: x('c2e/iv').subarray(0, 12), c2eHdr: x('c2e/hdr').subarray(0, kl), c2eHdrIV: x('c2e/hiv').subarray(0, 12),
    e2cEnc: x('e2c/enc').subarray(0, kl), e2cMac: x('e2c/mac'), e2cIV: x('e2c/iv').subarray(0, 12), e2cHdr: x('e2c/hdr').subarray(0, kl), e2cHdrIV: x('e2c/hiv').subarray(0, 12),
  };
}
function deriveDuplexInitLenMask(prk, cSalt) { return hmac256(prk, concat([bFrom('nnep5/duplex/initlen', 'latin1'), cSalt])).subarray(0, 4); }
function buildImplicitAAD(dom, dir, s, len, on) { const a = alloc(19); a[0] = dom & 255; a[1] = dir & 255; a[2] = s & 255; a.writeUInt32BE(len >>> 0, 3); on.copy(a, 7, 0, NONCE_SZ); return a; }
function aead(enc, s, k, n) { const g = s === S_GCM; return (enc ? C.createCipheriv : C.createDecipheriv)(g ? 'aes-128-gcm' : 'chacha20-poly1305', g ? k.subarray(0, 16) : k, n, g ? undefined : { authTagLength: TAG_SZ }); }
function ctrXor(k, n, d) { if (!d.length) return B.alloc(0); const iv = alloc(16); n.copy(iv, 0, 0, 12); iv.writeUInt32BE(1, 12); const c = C.createCipheriv('aes-128-ctr', k.subarray(0, 16), iv); return concat([c.update(d), c.final()]); }
function sealAEAD(s, ek, mk, n, aad, pl, bn) {
  if (s === S_GCM || s === S_CC) { const c = aead(1, s, ek, n); c.setAAD(aad); const ct = pl.length ? concat([c.update(pl), c.final()]) : c.final(); return { ct, tag: c.getAuthTag() }; }
  if (s === S_CTR) { const ct = ctrXor(ek, n, pl), m = C.createHmac('sha256', mk); if (bn) m.update(n); return { ct, tag: m.update(aad).update(ct).digest().subarray(0, TAG_SZ) }; }
  fail('unsupported cipher suite');
}
function openAEAD(s, ek, mk, n, aad, ct, tg, bn) {
  try {
    if (s === S_GCM || s === S_CC) { const d = aead(0, s, ek, n); d.setAAD(aad); d.setAuthTag(tg); return concat([d.update(ct), d.final()]); }
    if (s === S_CTR) { const m = C.createHmac('sha256', mk); if (bn) m.update(n); if (!safeEq(m.update(aad).update(ct).digest().subarray(0, TAG_SZ), tg)) return null; return ctrXor(ek, n, ct); }
  } catch (_) {}
  return null;
}

class ReplayCache {
  constructor() { this.ring = new Array(256); this.seen = new Set(); this.next = 0; this.count = 0; }
  accept(n) {
    const k = n.toString('hex'); if (this.seen.has(k)) return false;
    if (this.count === 256) this.seen.delete(this.ring[this.next].toString('hex')); else this.count++;
    this.ring[this.next] = bFrom(n); this.seen.add(k); this.next = (this.next + 1) & 255; return true;
  }
}

function packFrame(keys, epID, mode, flags, suite, nonce, traceID, pl) {
  const s = suite || S_GCM; if (!isBuf(pl)) pl = bFrom(pl || ''); if (pl.length > MAX_FRAME) fail('payload too large');
  const inn = alloc(HDR_SZ + pl.length); keys.magic.copy(inn, 0);
  inn[2] = (VER << 4) | (mode & 15); inn[3] = flags & 255; inn[4] = s & 255;
  inn[5] = (pl.length >>> 16) & 255; inn[6] = (pl.length >>> 8) & 255; inn[7] = pl.length & 255;
  epID.copy(inn, 8, 0, 16); nonce.copy(inn, 24, 0, 12); traceID.copy(inn, 36, 0, 12); if (pl.length) pl.copy(inn, HDR_SZ);
  const resp = (flags & F_RESP) !== 0, on = rand(NONCE_SZ);
  const { ct, tag } = sealAEAD(s, resp ? keys.e2cEnc : keys.c2eEnc, resp ? keys.e2cMac : keys.c2eMac, on, buildImplicitAAD(D_SL, resp ? 1 : 0, s, inn.length, on), inn, false);
  return concat([on, ct, tag]);
}

function unpackFrame(keys, wire, resp, now) {
  if (!isBuf(wire) || wire.length < MIN_FRAME || wire.length > MIN_FRAME + MAX_FRAME) return null;
  const on = wire.subarray(0, NONCE_SZ), il = wire.length - NONCE_SZ - TAG_SZ;
  const ct = wire.subarray(NONCE_SZ, NONCE_SZ + il), tg = wire.subarray(NONCE_SZ + il);
  const dir = resp ? 1 : 0, ek = resp ? keys.e2cEnc : keys.c2eEnc, mk = resp ? keys.e2cMac : keys.c2eMac;
  let inn = null, ms = 0;
  for (const s of SUITES) { const dec = openAEAD(s, ek, mk, on, buildImplicitAAD(D_SL, dir, s, il, on), ct, tg, false); if (dec !== null && dec.length === il && dec[4] === s) { inn = dec; ms = s; break; } }
  if (inn === null || inn[0] !== keys.magic[0] || inn[1] !== keys.magic[1]) return null;
  const v = inn[2] >>> 4, mode = inn[2] & 15, flags = inn[3];
  if (v !== VER || mode > M_POL || (flags & F_RESP) !== (resp ? F_RESP : 0)) return null;
  const n = (inn[5] << 16) | (inn[6] << 8) | inn[7];
  if (n > MAX_FRAME || il !== HDR_SZ + n || !inn.subarray(8, 20).equals(keys.base) || Math.abs(num(now, nowSec()) - inn.readUInt32BE(24)) > SKEW) return null;
  let pl = bFrom(inn.subarray(HDR_SZ));
  if ((flags & F_GZ) && pl.length) { try { pl = Z.gunzipSync(pl, { maxOutputLength: MAX_FRAME }); } catch (_) { return null; } }
  return { mode, flags, suite: ms, endpointID: bFrom(inn.subarray(8, 24)), nonce: bFrom(inn.subarray(24, 36)), traceID: bFrom(inn.subarray(36, 48)), payloadLength: n, plain: pl };
}

function unpackDuplexUplink(keys, wire) {
  if (!isBuf(wire) || wire.length < DUP_HDR) return null;
  const fl = wire.length - DUP_HDR; if (fl !== 0 && fl < 25) return null;
  const on = wire.subarray(0, NONCE_SZ), ct = wire.subarray(NONCE_SZ, 36), tg = wire.subarray(36, DUP_HDR);
  for (const s of SUITES) {
    const dec = openAEAD(s, keys.c2eEnc, keys.c2eMac, on, buildImplicitAAD(D_DUP, 0, s, fl, on), ct, tg, false);
    if (dec !== null && dec.length === 24) return { channel: dec.subarray(0, 16).toString('hex'), batchSeq: dec.readBigUInt64BE(16), body: wire.subarray(DUP_HDR) };
  }
  return null;
}

class NoOneConnector {
  constructor(psk, siteBaseID, workerSubID, options) {
    const key = bFrom(psk); if (key.length !== 32) fail('PSK must be 32 bytes');
    if (siteBaseID && !isBuf(siteBaseID) && typeof siteBaseID === 'object') { options = siteBaseID; siteBaseID = options.siteBaseID; }
    const o = Object.assign({}, options);
    if (isBuf(workerSubID)) o.workerSubID = workerSubID;
    else if (typeof workerSubID === 'number') { o.runtimeFlags = workerSubID; o.reactive = (workerSubID & 1) !== 0; }
    else if (workerSubID && typeof workerSubID === 'object') Object.assign(o, workerSubID);
    this.options = o; this.keys = deriveKeys(key, siteBaseID || o.siteBaseID);
    this.endpointID = concat([this.keys.base, o.workerSubID ? bFrom(o.workerSubID) : rand(4)]);
    if (this.endpointID.length !== 16) fail('workerSubID must be 4 bytes');
    this.bootInstanceID = rand(8).toString('hex'); this.replay = new ReplayCache(); this.pluginCache = new Map(); this.cacheBytes = 0;
    this.context = requestContext; this.sessions = new Map();
    this.streamEngine = null; this.streamBridge = null; this.streamEngineDigest = null; this.server = null; this.upgradeGate = null;
    this.allowedModules = o.allowedModules ? new Set(o.allowedModules) : ALLOW_MODS;
    this.allowedRoots = o.allowedRoots || ''; this.memoryResident = o.memoryResident !== false;
    this.reactive = o.reactive === true; this.websocketUpgrade = o.websocketUpgrade === true;
    this.http2Trailers = o.http2Trailers === true; this.chunkedStreaming = o.chunkedStreaming !== false;
  }
  _unpack(wire, now, o) {
    const h = unpackFrame(this.keys, wire, false, now); if (!h) return null;
    const rj = o && o.rejectFlags ? o.rejectFlags : 0, rq = o && o.requireFlags ? o.requireFlags : 0;
    return ((h.flags & rj) !== 0 || (h.flags & rq) !== rq || !this.replay.accept(h.nonce)) ? null : h;
  }
  _pack(h, res, fl, now) {
    let of = (fl || 0) | F_RESP; if (res && res.status === 'error') of |= F_ERR;
    let raw = res === null ? B.alloc(0) : encodeMap(res);
    if (h.mode === M_UNARY && raw.length >= 1024) { try { const gz = Z.gzipSync(raw, { level: 1 }); if (gz.length <= (raw.length * 85) / 100) { raw = gz; of |= F_GZ; } } catch (_) {} }
    const n = B.alloc(12); n.writeUInt32BE(num(now, nowSec()) >>> 0, 0); rand(8).copy(n, 4);
    return packFrame(this.keys, this.endpointID, h.mode, of, h.suite || S_GCM, n, h.traceID, raw);
  }
  unpackUnary(wire, nowUnix) {
    const now = num(nowUnix, nowSec()), h = this._unpack(wire, now, { rejectFlags: F_BOOT | F_DUP }); if (!h) return null;
    if (h.mode === M_KA) return !h.plain.length ? { hdr: h, req: null, now } : null;
    if (h.mode !== M_UNARY && h.mode !== M_HS) return null;
    const req = decodeMap(h.plain); return req ? { hdr: h, req, now } : null;
  }
  packUnary(r, res) { if (r.hdr.mode === M_KA) return this._pack(r.hdr, null, 0, r.now); res.boot_instance_id = this.bootInstanceID; return this._pack(r.hdr, res, 0, r.now); }
  runCtx(r, fn) { return requestContext.run({ connector: this, header: r.hdr, request: r.req }, fn); }
  handleInboundFrame(wire, nowUnix) {
    const r = this.unpackUnary(wire, nowUnix); if (!r) return null;
    if (r.hdr.mode === M_KA) return this.packUnary(r, null);
    let res; try { res = this.runCtx(r, () => this.dispatch(r.req, r.hdr.mode)); } catch (e) { res = errRes('exec_failed', e && e.message ? e.message : String(e)); }
    return this.packUnary(r, res);
  }
  async handleInboundFrameAsync(wire, nowUnix) {
    if (this.streamBridge) return this.streamBridge.handleUnaryFrame(wire, num(nowUnix, nowSec()));
    const r = this.unpackUnary(wire, nowUnix); if (!r) return null;
    if (r.hdr.mode === M_KA) return this.packUnary(r, null);
    let res; try { res = await this.runCtx(r, () => str(r.req.op) === 'plugin_exec' ? this.pluginExecAsync(r.req) : this.dispatch(r.req, r.hdr.mode)); } catch (e) { res = errRes('exec_failed', e && e.message ? e.message : String(e)); }
    return this.packUnary(r, res);
  }
  runtimeInfo() { return { language: 'nodejs', version: process.version, container: 'node-eventloop', os: process.platform, arch: process.arch, work_dir: process.cwd(), path_sep: path.sep, worker_model: 'resident', reactive: this.reactive }; }
  capabilities() {
    return {
      status: 'ok', boot_instance_id: this.bootInstanceID, runtime: this.runtimeInfo(),
      capabilities: { memory_resident: this.memoryResident, local_cache_store: this.memoryResident ? 'vm_context' : 'none', websocket_upgrade: this.websocketUpgrade, http2_trailers: this.http2Trailers, chunked_streaming: this.chunkedStreaming, reverse_outbound: false, stream_staged: Boolean(this.streamEngine), host_track: 'nodejs_http', gzip_supported: true },
      limits: { max_payload_bytes: MAX_PL, max_cache_bytes: MAX_CACHE, max_cached_plugins: MAX_PLUG },
      cached_plugins: Array.from(this.pluginCache.entries()).map(([id, e]) => id + '@' + e.ver), builtin_apis: ['sys.env_probe'],
    };
  }
  dispatch(req, mode) {
    if (mode === M_HS || str(req.op) === 'handshake') return num(req.ver, 0) === VER ? this.capabilities() : errRes('version_mismatch');
    switch (str(req.op)) {
      case 'ping': return { status: 'ok', pong: '1', runtime: RT };
      case 'echo': return { status: 'ok', runtime: RT, data: req.data || B.alloc(0), text: req.text, meta: req.meta };
      case 'transport_stage': return this.transportStage(req);
      case 'transport_unstage': return this.transportUnstage();
      case 'api.call': return this.callAPI(str(req.method), req.args || emptyMap());
      case 'plugin_load': return this.pluginLoad(req);
      case 'plugin_exec': return this.pluginExec(req);
      case 'plugin_list': return this.pluginList();
      case 'plugin_unload': return this.pluginUnload(req);
      default: return errRes('unknown_op');
    }
  }
  callAPI(m) { return m === 'sys.env_probe' ? okRes(this.environmentProbe()) : errRes('unknown_api'); }
  environmentProbe() {
    const rt = this.runtimeInfo(), env = emptyMap(); for (const k of ENV_K) if (process.env[k]) env[k] = process.env[k];
    let tot = 0n, fr = 0n; try { const st = fs.statfsSync(process.cwd()), bs = BigInt(st.bsize); tot = bs * BigInt(st.blocks); fr = bs * BigInt(st.bavail); } catch (_) {}
    return { runtime: rt, language: rt.language, version: rt.version, os: rt.os, arch: rt.arch, work_dir: rt.work_dir, path_sep: rt.path_sep, env, environment: env, memory_bytes: BigInt(process.memoryUsage().rss), free_memory: BigInt(os.freemem()), total_memory: BigInt(os.totalmem()), disk_free_bytes: fr, disk_total_bytes: tot, mounts: [{ path: path.parse(process.cwd()).root, free_bytes: fr, total_bytes: tot }], temp_dir: os.tmpdir() };
  }
  validatePlugin(id, ver, pl, dig, sc) {
    if (!RE_ID.test(id)) throw codedErr('invalid_plugin_id');
    if (!RE_VER.test(ver)) throw codedErr('invalid_plugin_ver');
    if (!isBuf(pl) || !pl.length || pl.length > MAX_PL) throw codedErr(sc || 'invalid_payload');
    const act = sha256(pl); if (dig && (!isBuf(dig) || dig.length !== 32 || !safeEq(dig, act))) throw codedErr('digest_mismatch');
    return act;
  }
  _load(id, ver, pl, dig) {
    const act = this.validatePlugin(id, ver, pl, dig, 'invalid_payload'), ex = this.pluginCache.get(id);
    if (ex && ex.ver === ver && ex.sha256.equals(act)) { this.pluginCache.delete(id); this.pluginCache.set(id, ex); return { entry: ex, loaded: false }; }
    const entry = this.compile(id, ver, act, pl); this.putCache(id, entry); return { entry, loaded: true };
  }
  pluginLoad(req) {
    if (!this.memoryResident) return errRes('cache_unsupported');
    try { const r = this._load(str(req.plugin_id), str(req.plugin_ver), req.payload, req.sha256); return { status: 'ok', runtime: RT, plugin_id: r.entry.id, plugin_ver: r.entry.ver, already_loaded: r.loaded ? '0' : '1' }; }
    catch (e) { return errRes(e.code || 'load_failed', e.message); }
  }
  preparePluginExec(req) {
    const id = str(req.plugin_id, 'ephemeral'), ver = str(req.plugin_ver, '0'); let entry, cacheHit = false, ephemeral = false;
    if (isBuf(req.payload) && req.payload.length) {
      if (bool(req.cache) && this.memoryResident) { const r = this._load(id, ver, req.payload, req.sha256); entry = r.entry; cacheHit = !r.loaded; }
      else { entry = this.compile(id, ver, this.validatePlugin(id, ver, req.payload, req.sha256, 'payload_too_large'), req.payload); ephemeral = true; }
    } else {
      entry = this.pluginCache.get(id); if (!entry) throw codedErr('plugin_not_staged');
      if (ver && entry.ver !== ver) throw codedErr('plugin_version_mismatch');
      if (isBuf(req.sha256) && req.sha256.length === 32 && !safeEq(entry.sha256, req.sha256)) throw codedErr('plugin_version_mismatch');
      this.pluginCache.delete(id); this.pluginCache.set(id, entry); cacheHit = true;
    }
    const args = req.args || emptyMap(); if (!isObj(args)) { if (ephemeral) this.closeEntry(entry); throw codedErr('invalid_payload', 'args must be a map'); }
    return { id, ver, entry, cacheHit, ephemeral, args, started: Date.now() };
  }
  execPrepared(p, ms) { try { p.entry.context.__args = p.args; return p.entry.invoke.runInContext(p.entry.context, { timeout: clampMs(ms) }); } finally { p.entry.context.__args = null; } }
  pluginResp(p, res) { p.entry.hits++; return Object.assign(okRes(res), { plugin_id: p.id, plugin_ver: p.entry.ver, cache_hit: p.cacheHit ? '1' : '0', duration_ms: String(Date.now() - p.started), result: res }); }
  pluginErr(e) { return errRes(e.code === 'ERR_SCRIPT_EXECUTION_TIMEOUT' ? 'exec_timeout' : e.code || 'exec_failed', e.message); }
  pluginExec(req) {
    let p; try { p = this.preparePluginExec(req); const res = this.execPrepared(p, req.timeout_ms); if (!isObj(res)) throw codedErr('abi_mismatch'); return this.pluginResp(p, res); }
    catch (e) { return this.pluginErr(e); } finally { if (p && p.ephemeral) this.closeEntry(p.entry); }
  }
  async pluginExecAsync(req) {
    let p, t;
    try {
      p = this.preparePluginExec(req); let res = this.execPrepared(p, req.timeout_ms);
      if (res && typeof res.then === 'function') { res = await Promise.race([res, new Promise((_, rej) => { t = setTimeout(() => rej(codedErr('exec_timeout')), clampMs(req.timeout_ms)); t.unref(); })]); }
      if (!isObj(res)) throw codedErr('abi_mismatch'); return this.pluginResp(p, res);
    } catch (e) { return this.pluginErr(e); } finally { if (t) clearTimeout(t); if (p && p.ephemeral) this.closeEntry(p.entry); }
  }
  pluginList() {
    const l = Array.from(this.pluginCache.values());
    return { status: 'ok', runtime: RT, cache_mode: this.memoryResident ? 'vm_context' : 'none', cache_count: this.pluginCache.size, cache_cap: MAX_PLUG, cache_bytes: this.cacheBytes, cache_max_bytes: MAX_CACHE, max_payload_bytes: MAX_PL, plugins: l.map((e) => e.id + '@' + e.ver), plugin_details: l.map((e) => ({ plugin_id: e.id, plugin_ver: e.ver, hits: e.hits, size: e.size, sha256: e.sha256.toString('hex') })) };
  }
  evict(id, e) { this.pluginCache.delete(id); this.cacheBytes -= e.size; this.closeEntry(e); }
  pluginUnload(req) {
    const id = str(req.plugin_id); let n = 0;
    if (id === '*') { n = this.pluginCache.size; for (const e of this.pluginCache.values()) this.closeEntry(e); this.pluginCache.clear(); this.cacheBytes = 0; }
    else if (this.pluginCache.has(id)) { this.evict(id, this.pluginCache.get(id)); n = 1; }
    return { status: 'ok', runtime: RT, unloaded: n };
  }
  compile(id, ver, dig, pl) {
    const al = this.allowedModules, ts = new Set(), noop = () => {};
    const rq = (nm) => { const n = String(nm).replace(/^node:/, ''); if (!al.has(n)) fail('module not allowed: ' + nm); return require(n === 'sqlite' ? 'node:sqlite' : n); };
    const sb = {
      Buffer, TextEncoder, TextDecoder, URL, process, queueMicrotask, __requestContext: requestContext,
      console: { log: noop, warn: noop, error: noop, info: noop, debug: noop },
      setTimeout(cb, d, ...a) { let t; t = setTimeout((...v) => { ts.delete(t); cb(...v); }, Math.max(0, Math.min(MAX_MS, Number(d) || 0)), ...a); t.unref(); ts.add(t); return t; },
      clearTimeout(t) { clearTimeout(t); ts.delete(t); },
      setInterval(cb, d, ...a) { const t = setInterval(cb, Math.max(1, Math.min(MAX_MS, Number(d) || 0)), ...a); t.unref(); ts.add(t); return t; },
      clearInterval(t) { clearInterval(t); ts.delete(t); },
      __args: null, __execFn: null, __closeFn: null,
    };
    const ctx = vm.createContext(sb), mod = { exports: {} };
    new vm.Script('(function(exports, require, module){"use strict";\n' + pl.toString('utf8') + '\n})', { filename: 'ext:' + id }).runInContext(ctx, { timeout: 2000 })(mod.exports, rq, mod);
    const ex = mod.exports, fn = typeof ex === 'function' ? ex : ex && typeof ex.exec === 'function' ? ex.exec.bind(ex) : null;
    if (!fn) throw codedErr('abi_mismatch');
    ctx.__execFn = fn; ctx.__closeFn = ex && typeof ex.close === 'function' ? ex.close.bind(ex) : null;
    return { id, ver, sha256: dig, size: pl.length, hits: 0, timers: ts, context: ctx, exported: ex, invoke: new vm.Script('__execFn(__args)'), close: new vm.Script('if(__closeFn)__closeFn()') };
  }
  putCache(id, e) {
    const old = this.pluginCache.get(id); if (old) this.evict(id, old);
    while (this.pluginCache.size && (this.pluginCache.size >= MAX_PLUG || this.cacheBytes + e.size > MAX_CACHE)) { const k = this.pluginCache.keys().next().value; this.evict(k, this.pluginCache.get(k)); }
    this.pluginCache.set(id, e); this.cacheBytes += e.size;
  }
  closeEntry(e) { for (const t of e.timers) { clearTimeout(t); clearInterval(t); } e.timers.clear(); try { e.close.runInContext(e.context, { timeout: 1000 }); } catch (_) {} e.context.__execFn = null; e.context.__closeFn = null; }
  attachServer(srv) {
    if (!srv || typeof srv.on !== 'function' || typeof srv.removeListener !== 'function') throw new TypeError('server is required');
    this.server = srv; this.websocketUpgrade = true; this.chunkedStreaming = true;
    this.http2Trailers = this.http2Trailers || srv.constructor.name === 'Http2Server' || srv.constructor.name === 'Http2SecureServer';
    if (this.streamBridge) this.streamBridge.mount();
    return srv;
  }
  setUpgradeGate(g) { this.upgradeGate = typeof g === 'function' ? g : null; }
  streamNonce() { const h = B.alloc(4); h.writeUInt32BE(nowSec()); return concat([h, rand(8)]); }
  streamError(c) { return errRes(c); }
  streamPack(m, fl, s, n, t, pl) { return packFrame(this.keys, this.endpointID, m, fl | F_RESP, s || S_GCM, n, t, pl); }
  streamUnpack(w, now, o) { return this._unpack(w, now, o); }
  unpackDuplexUplink(w) { return unpackDuplexUplink(this.keys, w); }
  deriveDuplexInitLenMask(cs) { return deriveDuplexInitLenMask(this.keys.prk, cs); }
  deriveSessionKeys(cs, ss, s) { return deriveSessionKeys(this.keys.prk, cs, ss, s); }
  sealAEAD(s, ek, mk, n, a, p, b) { return sealAEAD(s, ek, mk, n, a, p, b); }
  openAEAD(s, ek, mk, n, a, c, t, b) { return openAEAD(s, ek, mk, n, a, c, t, b); }
  streamDecode(r) { return decodeNTLV(r, true); }
  streamEncode(m) { return encodeMap(m); }
  streamDispatch(req, h) { return requestContext.run({ connector: this, header: h, request: req }, () => this.dispatch(req, h.mode)); }
  transportStage(req) {
    if (!this.memoryResident) return errRes('capability_unsupported');
    const pl = req.mux_payload, dg = req.mux_sha256;
    if (!isBuf(pl) || !pl.length || pl.length > MAX_FRAME || !isBuf(dg) || dg.length !== 32 || !safeEq(dg, sha256(pl))) return errRes('digest_mismatch');
    if (this.streamEngine && this.streamEngineDigest && safeEq(this.streamEngineDigest, dg)) return this.transportResult(true);
    let ld = null; const prev = this.streamEngine;
    const prevUp = this.server ? this.server.rawListeners('upgrade').map((fn) => ({ once: typeof fn.listener === 'function', fn: fn.listener || fn })) : [];
    try {
      const mod = { exports: {} }, rq = (nm) => { const n = String(nm).replace(/^node:/, ''); if (!MUX_MODS.has(n)) fail('module not allowed'); return require(n); };
      new vm.Script('(function(module,exports,require,owner){' + pl.toString('utf8') + '\n})', { filename: 'ext:mux' }).runInThisContext({ timeout: 2000 })(mod, mod.exports, rq, this);
      ld = mod.exports; if (!ld || typeof ld.mount !== 'function' || typeof ld.unmount !== 'function' || typeof ld.handleUnaryFrame !== 'function') fail('invalid stream extension');
      if (prev) { this.streamEngine = null; this.streamBridge = null; this.streamEngineDigest = null; this.sessions.clear(); try { prev.unmount(); } catch (_) {} }
      ld.mount(); this.streamBridge = ld; this.streamEngine = ld; this.streamEngineDigest = bFrom(dg);
      return this.transportResult(true);
    } catch (err) {
      if (ld) try { ld.unmount(true); } catch (_) {}
      this.streamEngine = null; this.streamBridge = null; this.streamEngineDigest = null;
      if (this.server) { this.server.removeAllListeners('upgrade'); for (const x of prevUp) x.once ? this.server.once('upgrade', x.fn) : this.server.on('upgrade', x.fn); }
      return errRes('stage_failed', err && err.message);
    }
  }
  transportUnstage() { const e = this.streamEngine; this.streamEngine = null; this.streamBridge = null; this.streamEngineDigest = null; this.sessions.clear(); if (e) e.unmount(); return this.transportResult(false); }
  transportResult(st) { return { status: 'ok', runtime: RT, stream_staged: st, capabilities: Object.assign({}, this.capabilities().capabilities) }; }
}

module.exports = { NoOneConnector, encodeNTLV, decodeNTLV, encodeMap, decodeMap, packFrame, unpackFrame, unpackDuplexUplink, deriveKeys, deriveSessionKeys, deriveDuplexInitLenMask, buildImplicitAAD, sealAEAD, openAEAD, requestContext };
