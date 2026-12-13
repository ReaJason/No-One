'use strict';

/**
 * NoOne Single-File Node.js Connector (NNEP/1.0 + P0 Dynamic Plugin Engine).
 *
 * - Target runtime: Node.js 16+ (zero external dependencies; uses built-in `crypto` & `vm` only).
 * - Stateless PSK Encrypt-then-MAC (ChaCha20 + HMAC-SHA256) with minimal binary KV payload.
 * - Isolated `vm.Context` per plugin with allowlisted built-in `require`, O(1) Map LRU, and hard execution timeouts.
 */
const crypto = require('crypto');
const vm = require('vm');
const http = require('http');
const https = require('https');

const HEADER_SIZE = 15;
const TAG_SIZE = 16;
const MIN_FRAME_SIZE = HEADER_SIZE + TAG_SIZE;
const PROTOCOL_VER = 1;
const FLAG_RESPONSE = 0x01;

const MAX_PAYLOAD_BYTES = 262144;
const MAX_CACHED_PLUGINS = 16;
const MAX_CACHE_BYTES = 2097152;
const MAX_RESULT_BYTES = 4194304;
const MAX_ERROR_DETAIL = 512;
const DEFAULT_TIMEOUT_MS = 5000;
const MAX_TIMEOUT_MS = 30000;

const DEFAULT_ALLOWED_MODULES = new Set([
  'os', 'v8', 'path', 'util', 'crypto', 'zlib', 'perf_hooks', 'url', 'querystring', 'fs', 'child_process',
]);

const RE_PLUGIN_ID = /^[A-Za-z0-9._-]{1,64}$/;
const RE_PLUGIN_VER = /^[A-Za-z0-9._+-]{1,32}$/;

function chacha20Xor(key, counter, nonce, data) {
  const iv = Buffer.allocUnsafe(16);
  iv.writeUInt32LE(counter >>> 0, 0);
  nonce.copy(iv, 4, 0, 12);
  const cipher = crypto.createCipheriv('chacha20', key, iv);
  return Buffer.concat([cipher.update(data), cipher.final()]);
}

function encodeKV(map) {
  const parts = [];
  for (const [k, v] of Object.entries(map)) {
    const kb = Buffer.from(k, 'utf8');
    const vb = Buffer.isBuffer(v) ? v : Buffer.from(String(v), 'utf8');
    const kLen = Buffer.allocUnsafe(2);
    kLen.writeUInt16BE(kb.length, 0);
    const vLen = Buffer.allocUnsafe(4);
    vLen.writeUInt32BE(vb.length, 0);
    parts.push(kLen, kb, vLen, vb);
  }
  return Buffer.concat(parts);
}

function decodeKV(buf) {
  const map = Object.create(null);
  let off = 0;
  const len = buf.length;
  while (off < len) {
    if (len - off < 2) return null;
    const kLen = buf.readUInt16BE(off);
    off += 2;
    if (len - off < kLen + 4) return null;
    const key = buf.subarray(off, off + kLen).toString('utf8');
    off += kLen;
    const vLen = buf.readUInt32BE(off);
    off += 4;
    if (vLen > len - off) return null;
    map[key] = Buffer.from(buf.subarray(off, off + vLen));
    off += vLen;
  }
  return map;
}

function errResp(runtime, code, detail) {
  const resp = { status: 'error', error: code, runtime };
  if (detail) {
    const buf = Buffer.from(String(detail), 'utf8');
    resp.error_detail = buf.length > MAX_ERROR_DETAIL ? buf.subarray(0, MAX_ERROR_DETAIL) : buf;
  }
  return resp;
}

function isTimeoutError(err) {
  if (!err) return false;
  if (err.code === 'ERR_SCRIPT_EXECUTION_TIMEOUT') return true;
  const msg = String(err.message || '');
  return msg.indexOf('Script execution timed out') !== -1;
}

function isPlainObject(v) {
  if (!v || typeof v !== 'object' || Array.isArray(v) || Buffer.isBuffer(v)) return false;
  if (typeof v.then === 'function') return false;
  return true;
}

class NoOneConnector {
  constructor(psk, options) {
    const key = Buffer.from(psk);
    if (key.length !== 32) {
      throw new Error('PSK must be 32 bytes');
    }
    this.magic = crypto
      .createHash('sha256')
      .update('NNEP-TAG')
      .update(key)
      .digest()
      .subarray(0, 2);
    this.encKey = crypto.createHmac('sha256', key).update('NNEP-ENC').digest();
    this.macKey = crypto.createHmac('sha256', key).update('NNEP-MAC').digest();
    if (options && 'installedCollector' in options) {
      if (!options.installedCollector || typeof options.installedCollector.exec !== 'function') throw new Error('missing installed collector');
      this.installedCollector = options.installedCollector;
    }
    this.allowedModules = (options && options.allowedModules)
      ? new Set(options.allowedModules)
      : DEFAULT_ALLOWED_MODULES;
    this.pluginCache = new Map(); // oldest first, MRU last
    this.cacheBytes = 0;
  }

  _unpackInbound(wire, nowUnixSec) {
    if (!Buffer.isBuffer(wire) || wire.length < MIN_FRAME_SIZE) return null;
    if (wire[0] !== this.magic[0] || wire[1] !== this.magic[1]) return null;
    const ver = (wire[2] >>> 4) & 0x0f;
    const flags = wire[2] & 0x0f;
    if (ver !== PROTOCOL_VER || (flags & FLAG_RESPONSE) !== 0) return null;

    const reqTs = wire.readUInt32BE(3);
    if (nowUnixSec > 0 && Math.abs(nowUnixSec - reqTs) > 300) return null;

    const ctEnd = wire.length - TAG_SIZE;
    const gotTag = wire.subarray(ctEnd);
    const wantTag = crypto
      .createHmac('sha256', this.macKey)
      .update(wire.subarray(0, ctEnd))
      .digest()
      .subarray(0, TAG_SIZE);
    if (!crypto.timingSafeEqual(gotTag, wantTag)) return null;

    const reqNonce = wire.subarray(3, HEADER_SIZE);
    const plain = chacha20Xor(this.encKey, 1, reqNonce, wire.subarray(HEADER_SIZE, ctEnd));
    const req = decodeKV(plain);
    if (!req) return null;
    return { req, reqTs };
  }

  _packOutbound(respObj, reqTs, nowUnixSec) {
    const respPlain = encodeKV(respObj);
    const respTs = nowUnixSec > 0 ? nowUnixSec >>> 0 : reqTs;
    const respNonce = Buffer.allocUnsafe(12);
    respNonce.writeUInt32BE(respTs, 0);
    crypto.randomBytes(8).copy(respNonce, 4);

    const respHdr = Buffer.allocUnsafe(HEADER_SIZE);
    respHdr[0] = this.magic[0];
    respHdr[1] = this.magic[1];
    respHdr[2] = (PROTOCOL_VER << 4) | FLAG_RESPONSE;
    respNonce.copy(respHdr, 3);

    const respCt = chacha20Xor(this.encKey, 1, respNonce, respPlain);
    const respTag = crypto
      .createHmac('sha256', this.macKey)
      .update(respHdr)
      .update(respCt)
      .digest()
      .subarray(0, TAG_SIZE);
    return Buffer.concat([respHdr, respCt, respTag]);
  }

  handleInboundFrame(wire, nowUnixSec) {
    const parsed = this._unpackInbound(wire, nowUnixSec);
    if (!parsed) return null;
    let respObj;
    try {
      respObj = this.dispatch(parsed.req);
    } catch (e) {
      respObj = errResp('node ' + process.version, 'exec_failed', e && e.message ? e.message : String(e));
    }
    return this._packOutbound(respObj, parsed.reqTs, nowUnixSec);
  }

  async handleInboundFrameAsync(wire, nowUnixSec) {
    const parsed = this._unpackInbound(wire, nowUnixSec);
    if (!parsed) return null;
    const op = parsed.req.op ? parsed.req.op.toString('utf8') : '';
    const runtime = 'node ' + process.version;
    let respObj;
    try {
      if (!this.installedCollector && op === 'relay' && parsed.req.target && parsed.req.target.length > 0) {
        respObj = await this._handleRelayAsync(parsed.req, runtime);
      } else {
        respObj = this.dispatch(parsed.req);
      }
    } catch (e) {
      respObj = errResp(runtime, 'exec_failed', e && e.message ? e.message : String(e));
    }
    return this._packOutbound(respObj, parsed.reqTs, nowUnixSec);
  }

  _handleRelayAsync(req, runtime) {
    const target = req.target ? req.target.toString('utf8') : '';
    const inner = req.frame || Buffer.alloc(0);
    if (!target.startsWith('http://') && !target.startsWith('https://')) {
      return Promise.resolve(errResp(runtime, 'invalid_target', 'target must start with http:// or https://'));
    }
    let timeoutMs = 5000;
    if (req.timeout_ms && req.timeout_ms.length > 0) {
      const p = parseInt(req.timeout_ms.toString('utf8'), 10);
      if (Number.isFinite(p) && p >= 500 && p <= 30000) timeoutMs = p;
    }
    return new Promise((resolve) => {
      const mod = target.startsWith('https://') ? https : http;
      const outReq = mod.request(target, {
        method: 'POST',
        timeout: timeoutMs,
        headers: {
          'Content-Type': 'application/octet-stream',
          'Content-Length': inner.length,
        },
      }, (res) => {
        const chunks = [];
        let total = 0;
        let overflow = false;
        res.on('data', (chunk) => {
          total += chunk.length;
          if (total > MAX_RESULT_BYTES) {
            overflow = true;
            res.destroy();
            return;
          }
          chunks.push(chunk);
        });
        res.on('end', () => {
          if (overflow) {
            resolve(errResp(runtime, 'result_too_large', 'relay response exceeds limit'));
            return;
          }
          resolve({
            status: 'ok',
            forwarded_bytes: String(inner.length),
            http_status: String(res.statusCode || 200),
            frame: Buffer.concat(chunks),
          });
        });
      });
      outReq.on('timeout', () => {
        outReq.destroy(new Error('relay timeout after ' + timeoutMs + 'ms'));
      });
      outReq.on('error', (err) => {
        resolve(errResp(runtime, 'relay_failed', err && err.message ? err.message : String(err)));
      });
      outReq.end(inner);
    });
  }

  dispatch(req) {
    const op = req.op ? req.op.toString('utf8') : '';
    const runtime = 'node ' + process.version;
    if (op === 'ping') {
      return { status: 'ok', pong: '1', runtime };
    }
    if (op === 'echo') {
      const resp = { status: 'ok', runtime };
      if (req.data) resp.data = req.data;
      return resp;
    }
    if (this.installedCollector) {
      if (op !== 'plugin_exec' || String(req.plugin_id) !== 'diag.sys_info' || String(req.plugin_ver) !== '1.0.0'
          || Object.keys(req).length !== (req.args ? 4 : 3)) return errResp(runtime, 'operation_denied');
      const args = req.args ? decodeKV(req.args) : {};
      if (!args) return errResp(runtime, 'invalid_payload');
      const start = Date.now();
      try {
        const result = encodeKV(this.installedCollector.exec(args));
        if (result.length > MAX_RESULT_BYTES) return errResp(runtime, 'result_too_large');
        return { status: 'ok', runtime, plugin_id: req.plugin_id, plugin_ver: req.plugin_ver,
          cache_hit: '0', duration_ms: String(Date.now() - start), result };
      } catch (_) {
        return errResp(runtime, 'exec_failed');
      }
    }
    if (op === 'relay') {
      const len = req.frame ? req.frame.length : 0;
      return { status: 'ok', forwarded_bytes: String(len) };
    }
    if (op === 'plugin_load') {
      return this.handlePluginLoad(req, runtime);
    }
    if (op === 'plugin_exec') {
      return this.handlePluginExec(req, runtime);
    }
    if (op === 'plugin_list') {
      return this.handlePluginList(runtime);
    }
    if (op === 'plugin_unload') {
      return this.handlePluginUnload(req, runtime);
    }
    return errResp(runtime, 'unknown_op');
  }

  // ==================== P0 Dynamic Plugin Engine ====================

  handlePluginLoad(req, runtime) {
    const id = req.plugin_id ? req.plugin_id.toString('utf8') : '';
    if (!RE_PLUGIN_ID.test(id)) {
      return errResp(runtime, 'invalid_plugin_id', 'plugin_id must match [A-Za-z0-9._-]{1,64}');
    }
    const ver = req.plugin_ver ? req.plugin_ver.toString('utf8') : '';
    if (!RE_PLUGIN_VER.test(ver)) {
      return errResp(runtime, 'invalid_plugin_ver', 'plugin_ver must match [A-Za-z0-9._+-]{1,32}');
    }
    const payload = req.payload;
    if (!Buffer.isBuffer(payload) || payload.length === 0) {
      return errResp(runtime, 'invalid_payload', 'missing payload');
    }
    if (payload.length > MAX_PAYLOAD_BYTES) {
      return errResp(runtime, 'payload_too_large', 'payload exceeds ' + MAX_PAYLOAD_BYTES + ' bytes');
    }
    const actualSha = crypto.createHash('sha256').update(payload).digest();
    if (req.sha256) {
      if (req.sha256.length !== 32) {
        return errResp(runtime, 'invalid_payload', 'sha256 must be 32 bytes');
      }
      if (!crypto.timingSafeEqual(actualSha, req.sha256)) {
        return errResp(runtime, 'digest_mismatch', 'payload sha256 mismatch');
      }
    }

    const existing = this.pluginCache.get(id);
    if (existing && existing.ver === ver && crypto.timingSafeEqual(existing.sha256, actualSha)) {
      this._touchLru(id, existing);
      return { status: 'ok', runtime, plugin_id: id, plugin_ver: ver, already_loaded: '1' };
    }

    let compiled;
    try {
      compiled = this._compilePlugin(id, ver, actualSha, payload);
    } catch (e) {
      const code = e && e._nnepCode ? e._nnepCode : 'load_failed';
      return errResp(runtime, code, e && e.message ? e.message : String(e));
    }

    const evicted = this._putCache(id, compiled);
    const resp = { status: 'ok', runtime, plugin_id: id, plugin_ver: ver, already_loaded: '0' };
    if (evicted.length > 0) {
      resp.evicted = evicted.join(',');
    }
    return resp;
  }

  handlePluginExec(req, runtime) {
    const id = req.plugin_id ? req.plugin_id.toString('utf8') : '';
    const ver = req.plugin_ver ? req.plugin_ver.toString('utf8') : '';
    const payload = req.payload;
    const hasPayload = Buffer.isBuffer(payload) && payload.length > 0;
    const wantCache = req.cache && req.cache.toString('utf8') === '1';

    let timeoutMs = DEFAULT_TIMEOUT_MS;
    if (req.timeout_ms && req.timeout_ms.length > 0) {
      const parsed = parseInt(req.timeout_ms.toString('utf8'), 10);
      if (Number.isFinite(parsed) && parsed > 0) {
        timeoutMs = Math.max(50, Math.min(MAX_TIMEOUT_MS, parsed));
      }
    }

    let args = Object.create(null);
    if (req.args && req.args.length > 0) {
      args = decodeKV(req.args);
      if (!args) {
        return errResp(runtime, 'invalid_payload', 'malformed args KV');
      }
    }

    let entry = null;
    let cacheHit = false;
    let ephemeral = false;

    if (hasPayload) {
      if (payload.length > MAX_PAYLOAD_BYTES) {
        return errResp(runtime, 'payload_too_large', 'payload exceeds ' + MAX_PAYLOAD_BYTES + ' bytes');
      }
      if (wantCache) {
        if (!RE_PLUGIN_ID.test(id)) return errResp(runtime, 'invalid_plugin_id', 'plugin_id required when cache=1');
        if (!RE_PLUGIN_VER.test(ver)) return errResp(runtime, 'invalid_plugin_ver', 'plugin_ver required when cache=1');
      } else if (id.length > 0 && !RE_PLUGIN_ID.test(id)) {
        return errResp(runtime, 'invalid_plugin_id', 'invalid plugin_id');
      }

      const actualSha = crypto.createHash('sha256').update(payload).digest();
      if (req.sha256) {
        if (req.sha256.length !== 32) return errResp(runtime, 'invalid_payload', 'sha256 must be 32 bytes');
        if (!crypto.timingSafeEqual(actualSha, req.sha256)) return errResp(runtime, 'digest_mismatch', 'payload sha256 mismatch');
      }

      if (wantCache) {
        const existing = this.pluginCache.get(id);
        if (existing && existing.ver === ver && crypto.timingSafeEqual(existing.sha256, actualSha)) {
          this._touchLru(id, existing);
          existing.hits++;
          entry = existing;
          cacheHit = true;
        } else {
          try {
            entry = this._compilePlugin(id, ver, actualSha, payload);
          } catch (e) {
            const code = e && e._nnepCode ? e._nnepCode : 'load_failed';
            return errResp(runtime, code, e && e.message ? e.message : String(e));
          }
          this._putCache(id, entry);
        }
      } else {
        try {
          entry = this._compilePlugin(id || 'ephemeral', ver, actualSha, payload);
        } catch (e) {
          const code = e && e._nnepCode ? e._nnepCode : 'load_failed';
          return errResp(runtime, code, e && e.message ? e.message : String(e));
        }
        ephemeral = true;
      }
    } else {
      if (!RE_PLUGIN_ID.test(id)) {
        return errResp(runtime, 'invalid_plugin_id', 'plugin_id required when payload is absent');
      }
      entry = this.pluginCache.get(id);
      if (!entry) {
        return errResp(runtime, 'plugin_not_found', 'plugin not cached: ' + id);
      }
      if (ver.length > 0 && entry.ver !== ver) {
        return errResp(runtime, 'plugin_version_mismatch', 'cached=' + entry.ver + ' requested=' + ver);
      }
      this._touchLru(id, entry);
      entry.hits++;
      cacheHit = true;
    }

    const t0 = process.hrtime.bigint();
    let res;
    try {
      entry.ctx.__args = args;
      res = entry.invokeScript.runInContext(entry.ctx, { timeout: timeoutMs });
    } catch (e) {
      if (ephemeral) this._closeEntry(entry);
      if (isTimeoutError(e)) {
        return errResp(runtime, 'exec_timeout', 'plugin timed out after ' + timeoutMs + 'ms');
      }
      return errResp(runtime, 'exec_failed', e && e.message ? e.message : String(e));
    } finally {
      entry.ctx.__args = null;
    }
    const durMs = Number((process.hrtime.bigint() - t0) / BigInt(1000000));
    if (ephemeral) {
      this._closeEntry(entry);
    }

    if (res && typeof res.then === 'function') {
      return errResp(runtime, 'abi_mismatch', 'async plugin not supported in sync handleInboundFrame');
    }
    if (!isPlainObject(res)) {
      return errResp(runtime, 'abi_mismatch', 'plugin exec must return a plain object');
    }

    const encodedResult = encodeKV(res);
    if (encodedResult.length > MAX_RESULT_BYTES) {
      return errResp(runtime, 'result_too_large', 'result exceeds ' + MAX_RESULT_BYTES + ' bytes');
    }

    const resp = {
      status: 'ok',
      runtime,
      cache_hit: cacheHit ? '1' : '0',
      duration_ms: String(durMs),
      result: encodedResult,
    };
    if (id.length > 0) resp.plugin_id = id;
    if (entry.ver.length > 0) resp.plugin_ver = entry.ver;
    return resp;
  }

  handlePluginList(runtime) {
    const entries = Array.from(this.pluginCache.values()).reverse();
    const lines = entries.map((e) => (
      e.id + '\t' + e.ver + '\t' + e.size + '\t' + e.hits + '\t' + e.sha256.toString('hex')
    ));
    return {
      status: 'ok',
      runtime,
      cache_mode: 'vm_context',
      cache_count: String(entries.length),
      cache_cap: String(MAX_CACHED_PLUGINS),
      cache_bytes: String(this.cacheBytes),
      cache_max_bytes: String(MAX_CACHE_BYTES),
      max_payload_bytes: String(MAX_PAYLOAD_BYTES),
      plugins: lines.join('\n'),
    };
  }

  handlePluginUnload(req, runtime) {
    const id = req.plugin_id ? req.plugin_id.toString('utf8') : '';
    if (id !== '*' && !RE_PLUGIN_ID.test(id)) {
      return errResp(runtime, 'invalid_plugin_id', 'plugin_id must be valid id or *');
    }
    let unloaded = 0;
    if (id === '*') {
      unloaded = this.pluginCache.size;
      for (const e of this.pluginCache.values()) {
        this._closeEntry(e);
      }
      this.pluginCache.clear();
      this.cacheBytes = 0;
    } else {
      const e = this.pluginCache.get(id);
      if (e) {
        this.pluginCache.delete(id);
        this.cacheBytes = Math.max(0, this.cacheBytes - e.size);
        this._closeEntry(e);
        unloaded = 1;
      }
    }
    return { status: 'ok', runtime, unloaded: String(unloaded) };
  }

  _compilePlugin(id, ver, sha256, payload) {
    const allowed = this.allowedModules;
    const controlledRequire = (modName) => {
      const normalized = String(modName).replace(/^node:/, '');
      if (!allowed.has(normalized)) {
        throw new Error('module not allowed in plugin sandbox: ' + modName);
      }
      return require(normalized);
    };
    const noopConsole = { log() {}, warn() {}, error() {}, info() {}, debug() {} };
    const modObj = { exports: {} };
    const sandbox = {
      Buffer,
      TextEncoder,
      TextDecoder,
      URL,
      process,
      console: noopConsole,
      __args: null,
      __execFn: null,
      __closeFn: null,
    };
    const ctx = vm.createContext(sandbox);
    const wrapped = '(function (exports, require, module) {\n"use strict";\n' + payload.toString('utf8') + '\n})';
    const factory = new vm.Script(wrapped, { filename: 'noone:' + id }).runInContext(ctx, { timeout: 2000 });
    factory(modObj.exports, controlledRequire, modObj);

    const exported = modObj.exports;
    let execFn = null;
    let closeFn = null;
    if (typeof exported === 'function') {
      execFn = exported;
    } else if (exported && typeof exported === 'object' && typeof exported.exec === 'function') {
      execFn = exported.exec.bind(exported);
      if (typeof exported.close === 'function') {
        closeFn = exported.close.bind(exported);
      }
    } else {
      const err = new Error('node plugin must export function or { exec }');
      err._nnepCode = 'abi_mismatch';
      throw err;
    }

    ctx.__execFn = execFn;
    ctx.__closeFn = closeFn;
    const invokeScript = new vm.Script('__execFn(__args)', { filename: 'noone-exec:' + id });
    const closeScript = new vm.Script('if (__closeFn) { __closeFn(); }', { filename: 'noone-close:' + id });

    return {
      id,
      ver,
      sha256,
      size: payload.length,
      hits: 0,
      ctx,
      invokeScript,
      closeScript,
    };
  }

  _putCache(id, entry) {
    const evicted = [];
    const old = this.pluginCache.get(id);
    if (old) {
      this.pluginCache.delete(id);
      this.cacheBytes = Math.max(0, this.cacheBytes - old.size);
      this._closeEntry(old);
    }
    while (this.pluginCache.size > 0
      && (this.pluginCache.size >= MAX_CACHED_PLUGINS || this.cacheBytes + entry.size > MAX_CACHE_BYTES)) {
      const oldestKey = this.pluginCache.keys().next().value;
      const ev = this.pluginCache.get(oldestKey);
      this.pluginCache.delete(oldestKey);
      this.cacheBytes = Math.max(0, this.cacheBytes - ev.size);
      this._closeEntry(ev);
      evicted.push(oldestKey);
    }
    this.pluginCache.set(id, entry);
    this.cacheBytes += entry.size;
    return evicted;
  }

  _touchLru(id, entry) {
    this.pluginCache.delete(id);
    this.pluginCache.set(id, entry);
  }

  _closeEntry(entry) {
    if (!entry || !entry.ctx) return;
    try {
      entry.closeScript.runInContext(entry.ctx, { timeout: 1000 });
    } catch (_) {
    }
    entry.ctx.__execFn = null;
    entry.ctx.__closeFn = null;
    entry.ctx.__args = null;
  }
}

module.exports = { NoOneConnector, encodeKV, decodeKV };
