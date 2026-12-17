'use strict';

/**
 * NoOne HTTP Repeater Plugin (net.http_repeater v1.0.0) for Node.js 16+.
 * Zero external dependencies; uses built-in http, https, url, and zlib modules.
 */
const http = require('http');
const https = require('https');
const zlib = require('zlib');

const VALID_METHODS = new Set(['GET', 'POST', 'PUT', 'DELETE', 'PATCH', 'HEAD', 'OPTIONS']);
const REDIRECT_CODES = new Set([301, 302, 303, 307, 308]);

function argStr(args, key, def) {
  const v = args && args[key];
  if (v === undefined || v === null) return def;
  return Buffer.isBuffer(v) ? (v.length ? v.toString('utf8') : def) : String(v);
}

function argBytes(args, key) {
  const v = args && args[key];
  if (v === undefined || v === null) return Buffer.alloc(0);
  if (Buffer.isBuffer(v)) return v;
  return Buffer.from(String(v), 'utf8');
}

function argInt(args, key, def) {
  const v = args && args[key];
  if (typeof v === 'number' && Number.isFinite(v)) return v | 0;
  if (typeof v === 'bigint') return Number(v);
  const s = argStr(args, key, '').trim();
  if (!s) return def;
  const n = parseInt(s, 10);
  return Number.isFinite(n) ? n : def;
}

function parseHeaders(raw) {
  const out = {};
  if (!raw) return out;
  for (const line of raw.split(/\r?\n/)) {
    const idx = line.indexOf(':');
    if (idx <= 0) continue;
    const k = line.slice(0, idx).trim();
    const v = line.slice(idx + 1).trim();
    if (!k || /[\r\n]/.test(k) || /[\r\n]/.test(v)) continue;
    const lk = k.toLowerCase();
    if (lk === 'content-length') continue;
    if (Object.prototype.hasOwnProperty.call(out, k)) {
      if (Array.isArray(out[k])) out[k].push(v);
      else out[k] = [out[k], v];
    } else {
      out[k] = v;
    }
  }
  return out;
}

function sendOnce(urlStr, method, headers, body, timeoutMs, insecureTls, maxBody) {
  return new Promise((resolve, reject) => {
    let parsed;
    try {
      parsed = new URL(urlStr);
    } catch (e) {
      const err = new Error('invalid URL: ' + e.message);
      err.nooneCode = 'invalid_url';
      reject(err);
      return;
    }
    if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
      const err = new Error('unsupported URL scheme: ' + parsed.protocol);
      err.nooneCode = 'invalid_url';
      reject(err);
      return;
    }
    const isHttps = parsed.protocol === 'https:';
    const mod = isHttps ? https : http;
    const reqHeaders = Object.assign({}, headers);
    if (body.length > 0 || method === 'POST' || method === 'PUT' || method === 'PATCH') {
      reqHeaders['Content-Length'] = String(body.length);
    }

    const opts = {
      protocol: parsed.protocol,
      hostname: parsed.hostname,
      port: parsed.port || (isHttps ? 443 : 80),
      path: (parsed.pathname || '/') + (parsed.search || ''),
      method,
      headers: reqHeaders,
      timeout: timeoutMs,
    };
    if (isHttps) {
      opts.rejectUnauthorized = !insecureTls;
    }

    let settled = false;
    const done = (err, val) => {
      if (settled) return;
      settled = true;
      if (err) reject(err);
      else resolve(val);
    };

    const req = mod.request(opts, (res) => {
      const statusCode = res.statusCode || 0;
      if (statusCode < 100 || statusCode > 599) {
        const err = new Error('invalid HTTP status code: ' + statusCode);
        err.nooneCode = 'decode_failed';
        res.destroy();
        done(err);
        return;
      }
      const statusText = res.statusMessage || '';
      const protoVer = 'HTTP/' + (res.httpVersion || '1.1');
      let rh = '';
      let location = '';
      if (Array.isArray(res.rawHeaders)) {
        for (let i = 0; i + 1 < res.rawHeaders.length; i += 2) {
          const hk = res.rawHeaders[i];
          const hv = res.rawHeaders[i + 1];
          rh += hk + ': ' + hv + '\r\n';
          if (!location && hk.toLowerCase() === 'location') location = hv;
        }
      }

      if (method === 'HEAD' || statusCode === 204 || statusCode === 304) {
        res.resume();
        done(null, { statusCode, statusText, protoVer, rh, body: Buffer.alloc(0), truncated: false, location });
        return;
      }

      const chunks = [];
      let total = 0;
      let truncated = false;
      res.on('data', (chunk) => {
        if (truncated) return;
        if (total + chunk.length > maxBody) {
          const allow = maxBody - total;
          if (allow > 0) chunks.push(chunk.subarray(0, allow));
          total = maxBody;
          truncated = true;
          res.destroy();
          done(null, { statusCode, statusText, protoVer, rh, body: Buffer.concat(chunks, total), truncated: true, location });
          return;
        }
        chunks.push(chunk);
        total += chunk.length;
      });
      res.on('end', () => {
        if (!truncated && res.complete === false) {
          const err = new Error('unexpected EOF reading response body');
          err.nooneCode = 'decode_failed';
          done(err);
          return;
        }
        done(null, { statusCode, statusText, protoVer, rh, body: Buffer.concat(chunks, total), truncated, location });
      });
      res.on('close', () => {
        if (!settled && !truncated && res.complete === false) {
          const err = new Error('unexpected EOF reading response body');
          err.nooneCode = 'decode_failed';
          done(err);
        }
      });
      res.on('error', (err) => {
        if (truncated) return;
        if (!err.nooneCode && /^HPE_/i.test(String(err.code || ''))) {
          err.nooneCode = 'decode_failed';
        }
        done(err);
      });
    });

    req.setTimeout(timeoutMs, () => {
      const err = new Error('request timed out');
      err.nooneCode = 'timeout';
      req.destroy(err);
    });
    req.on('error', (err) => {
      if (!err.nooneCode) {
        const codeStr = String(err.code || '');
        const msg = String(err.code || err.message || '');
        if (/TIMEOUT|TIMEDOUT/i.test(msg)) err.nooneCode = 'timeout';
        else if (/CERT|TLS|SSL|SELF_SIGNED|DEPTH_ZERO/i.test(msg)) err.nooneCode = 'tls_failed';
        else if (/^ERR_INVALID_(HTTP_TOKEN|CHAR)$/i.test(codeStr)) err.nooneCode = 'invalid_header';
        else if (/^HPE_/i.test(codeStr)) err.nooneCode = 'decode_failed';
        else err.nooneCode = 'request_failed';
      }
      done(err);
    });

    if (body.length > 0) req.write(body);
    req.end();
  });
}

module.exports = {
  async exec(args) {
    const t0 = Date.now();
    const method = argStr(args, 'm', 'GET').trim().toUpperCase();
    if (!VALID_METHODS.has(method)) {
      return { ok: '0', error_code: 'invalid_method', error_message: 'unsupported HTTP method: ' + method };
    }
    const rawUrl = argStr(args, 'u', '').trim();
    if (!rawUrl) {
      return { ok: '0', error_code: 'invalid_url', error_message: 'url is required' };
    }

    const timeoutMs = Math.max(500, Math.min(25000, argInt(args, 't', 10000)));
    const followRedirects = argStr(args, 'r', '0').trim() === '1';
    const insecureTls = argStr(args, 'k', '1').trim() !== '0';
    const maxBody = Math.max(1024, Math.min(4194304, argInt(args, 'mx', 2097152)));
    const headers = parseHeaders(argStr(args, 'h', ''));
    let curUrl = rawUrl;
    let curMethod = method;
    let curBody = argBytes(args, 'b');
    const deadline = t0 + timeoutMs;

    try {
      let redirects = 0;
      while (true) {
        const rem = deadline - Date.now();
        if (rem <= 0) {
          return { ok: '0', error_code: 'timeout', error_message: 'request timed out' };
        }
        const resp = await sendOnce(curUrl, curMethod, headers, curBody, rem, insecureTls, maxBody);
        if (followRedirects && REDIRECT_CODES.has(resp.statusCode) && resp.location && redirects < 10) {
          curUrl = new URL(resp.location.trim(), curUrl).toString();
          if (resp.statusCode === 303 || ((resp.statusCode === 301 || resp.statusCode === 302) && curMethod === 'POST')) {
            curMethod = 'GET';
            curBody = Buffer.alloc(0);
          }
          redirects++;
          continue;
        }

        const origSize = resp.body.length;
        let wireBody = resp.body;
        let zipFlag = '';
        if (origSize > 512) {
          try {
            const gz = zlib.gzipSync(resp.body);
            if (gz.length < origSize) {
              wireBody = gz;
              zipFlag = 'g';
            }
          } catch (_) {}
        }

        return {
          ok: '1',
          sc: String(resp.statusCode),
          st: resp.statusText,
          pv: resp.protoVer,
          rh: resp.rh,
          rb: wireBody,
          z: zipFlag,
          sz: String(origSize),
          tr: resp.truncated ? '1' : '0',
          ms: String(Date.now() - t0),
          b: 'http',
          fu: curUrl,
        };
      }
    } catch (err) {
      let code = (err && err.nooneCode) || '';
      if (!code && err && /^ERR_INVALID_(HTTP_TOKEN|CHAR)$/i.test(String(err.code || ''))) {
        code = 'invalid_header';
      }
      return {
        ok: '0',
        error_code: code || 'request_failed',
        error_message: (err && err.message) || String(err),
      };
    }
  },
  close() {},
};
