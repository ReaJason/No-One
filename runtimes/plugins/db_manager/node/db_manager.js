'use strict';

const net = require('net');
const crypto = require('crypto');
const zlib = require('zlib');
const fs = require('fs');
const path = require('path');
const childProcess = require('child_process');
const os = require('os');

let tlsMod = null;
try {
  tlsMod = require('tls');
} catch (_) {
  tlsMod = null;
}

let nodeSqliteMod = null;
try {
  const m = require('node:sqlite');
  if (m && typeof m.DatabaseSync === 'function') nodeSqliteMod = m;
} catch (_) {
  nodeSqliteMod = null;
}

let cachedNodeSqliteVersion = null;
function probeNodeSqliteVersion() {
  if (!nodeSqliteMod) return { available: false, version: '' };
  if (cachedNodeSqliteVersion !== null) return { available: true, version: cachedNodeSqliteVersion };
  let version = '';
  let db = null;
  try {
    db = new nodeSqliteMod.DatabaseSync(':memory:');
    const row = db.prepare('SELECT sqlite_version() AS v').get();
    if (row && row.v !== undefined && row.v !== null) version = String(row.v);
  } catch (_) {
    version = '';
  } finally {
    if (db) { try { db.close(); } catch (_) {} }
  }
  cachedNodeSqliteVersion = version;
  return { available: true, version };
}

const MAX_SESSIONS = 16;
const SESSION_IDLE_MS = 600000;
const MAX_CURSORS_PER_SESSION = 4;
const CURSOR_IDLE_MS = 180000;
const DEFAULT_MAX_ROWS = 200;
const HARD_MAX_ROWS = 1000;
const DEFAULT_BYTE_BUDGET = 524288;
const HARD_BYTE_BUDGET = 524288;
const DEFAULT_PREVIEW_BYTES = 16384;
const HARD_PREVIEW_BYTES = 65536;
const MAX_TIMEOUT_MS = 30000;
const MYSQL_CURSOR_MAX_ROWS = 5000;
const MYSQL_CURSOR_MAX_BYTES = 4 * 1024 * 1024;

const sessions = new Map();
let sessionSeq = 0;
let cursorSeq = 0;
let sweepTimer = null;

function argStr(obj, key, def) {
  if (!obj || typeof obj !== 'object') return def;
  const v = obj[key];
  if (v === undefined || v === null) return def;
  if (Buffer.isBuffer(v)) return v.length ? v.toString('utf8') : def;
  return String(v);
}

function argBool(obj, key, def) {
  if (!obj || typeof obj !== 'object') return def;
  const v = obj[key];
  if (v === undefined || v === null || v === '') return def;
  if (typeof v === 'boolean') return v;
  if (typeof v === 'number' || typeof v === 'bigint') return Number(v) !== 0;
  const s = String(v).trim().toLowerCase();
  if (s === '1' || s === 'true' || s === 'yes' || s === 'on') return true;
  if (s === '0' || s === 'false' || s === 'no' || s === 'off') return false;
  return def;
}

function argInt(obj, key, def) {
  if (!obj || typeof obj !== 'object') return def;
  const v = obj[key];
  if (v === undefined || v === null || v === '') return def;
  if (typeof v === 'number' && Number.isFinite(v)) return Math.trunc(v);
  if (typeof v === 'bigint') return Number(v);
  const s = Buffer.isBuffer(v) ? v.toString('utf8').trim() : String(v).trim();
  if (!s) return def;
  const n = parseInt(s, 10);
  return Number.isFinite(n) ? n : def;
}

function argOptInt(obj, key) {
  if (!obj || typeof obj !== 'object') return null;
  const v = obj[key];
  if (v === undefined || v === null || v === '') return null;
  return argInt(obj, key, null);
}

function argList(obj, key) {
  if (!obj || typeof obj !== 'object') return [];
  const v = obj[key];
  return Array.isArray(v) ? v : [];
}

function argMap(obj, key) {
  if (!obj || typeof obj !== 'object') return {};
  const v = obj[key];
  if (v && typeof v === 'object' && !Array.isArray(v) && !Buffer.isBuffer(v)) return v;
  return {};
}

function clamp(v, lo, hi) {
  return v < lo ? lo : (v > hi ? hi : v);
}

function propStr(props, keys, def) {
  if (!props || typeof props !== 'object') return def;
  for (let i = 0; i < keys.length; i++) {
    const k = keys[i];
    if (props[k] !== undefined && props[k] !== null && String(props[k]) !== '') {
      return String(props[k]);
    }
    const lk = k.toLowerCase();
    for (const pk of Object.keys(props)) {
      if (pk.toLowerCase() === lk && props[pk] !== undefined && props[pk] !== null && String(props[pk]) !== '') {
        return String(props[pk]);
      }
    }
  }
  return def;
}

function truncateUtf8(str, maxBytes) {
  const buf = Buffer.from(str, 'utf8');
  if (buf.length <= maxBytes) return { text: str, truncated: false };
  let end = maxBytes;
  while (end > 0 && (buf[end] & 0xc0) === 0x80) end--;
  return { text: buf.subarray(0, end).toString('utf8'), truncated: true };
}

function encodeBinaryCell(buf, previewBytes) {
  const total = buf.length;
  const truncated = total > previewBytes;
  const slice = truncated ? buf.subarray(0, previewBytes) : buf;
  return { $bin: slice.toString('base64'), size: total, truncated };
}

function decodeParamBytes(val) {
  if (Buffer.isBuffer(val)) return val;
  if (val && typeof val === 'object' && typeof val.$bin === 'string') {
    return Buffer.from(val.$bin, 'base64');
  }
  if (typeof val === 'string') {
    if (/^\\x[0-9a-fA-F]*$/.test(val)) return Buffer.from(val.slice(2), 'hex');
    return Buffer.from(val, 'base64');
  }
  return Buffer.alloc(0);
}

function dbErr(code, message, sqlState, vendorCode, extra) {
  const err = new Error(message || code);
  err.dbCode = code || 'exec_failed';
  if (sqlState) err.sqlState = String(sqlState);
  if (vendorCode !== undefined && vendorCode !== null && vendorCode !== '') err.vendorCode = String(vendorCode);
  if (extra) Object.assign(err, extra);
  return err;
}

function mapSqlError(err, fallbackCode) {
  const failedIndex = (err && err.failedIndex !== undefined && err.failedIndex !== null) ? err.failedIndex : undefined;
  if (err && err.dbCode) {
    return {
      code: err.dbCode,
      message: err.message || err.dbCode,
      sqlState: err.sqlState || '',
      vendorCode: err.vendorCode || '',
      failedIndex,
    };
  }
  const msg = (err && err.message) ? String(err.message) : String(err || 'unknown error');
  const sqlState = (err && err.sqlState) ? String(err.sqlState) : '';
  const vendor = (err && err.vendorCode !== undefined && err.vendorCode !== null) ? String(err.vendorCode) : '';
  let code = fallbackCode || 'exec_failed';

  if (sqlState) {
    const cls = sqlState.slice(0, 2).toUpperCase();
    if (sqlState === '42501') code = 'permission_denied';
    else if (sqlState === '42P01' || sqlState === '42703' || sqlState === '42S02' || sqlState === '42S22') code = 'object_not_found';
    else if (sqlState === '57014') code = /timeout/i.test(msg) ? 'timeout' : 'cancelled';
    else if (sqlState === '55P03' || sqlState === '40001' || sqlState === '40P01') code = 'transaction_conflict';
    else if (sqlState === '25P02' || sqlState === '25006') code = sqlState === '25006' ? 'read_only_violation' : 'transaction_state_error';
    else if (cls === '08') code = 'connect_failed';
    else if (cls === '28') code = 'auth_failed';
    else if (cls === '23') code = 'constraint_violation';
    else if (cls === '40') code = 'transaction_conflict';
    else if (cls === '42') code = 'sql_syntax_error';
  }
  if (vendor) {
    const vn = parseInt(vendor, 10);
    if (vn === 1045 || vn === 1044 || vn === 1251 || vn === 2059) code = 'auth_failed';
    else if (vn === 1064) code = 'sql_syntax_error';
    else if (vn === 1146 || vn === 1054 || vn === 1049) code = 'object_not_found';
    else if (vn === 1062 || vn === 1451 || vn === 1452 || vn === 1048 || vn === 3819) code = 'constraint_violation';
    else if (vn === 1213 || vn === 1205) code = 'transaction_conflict';
    else if (vn === 1317) code = 'cancelled';
    else if (vn === 1142 || vn === 1143) code = 'permission_denied';
    else if (vn === 1290 || vn === 1792) code = 'read_only_violation';
    else if (vn === 3024) code = 'timeout';
  }
  const sysCode = (err && err.code) ? String(err.code) : '';
  if (code === (fallbackCode || 'exec_failed')) {
    if (/ETIMEDOUT|TIMEOUT/i.test(sysCode) || /timed?\s*out/i.test(msg)) code = 'timeout';
    else if (/CERT|TLS|SSL|SELF_SIGNED|DEPTH_ZERO|ERR_TLS/i.test(sysCode + ' ' + msg)) code = 'tls_failed';
    else if (/ECONNREFUSED|EHOSTUNREACH|ENOTFOUND|ENETUNREACH/i.test(sysCode)) code = 'connect_failed';
    else if (/ECONNRESET|EPIPE|EOF|socket closed|connection closed/i.test(sysCode + ' ' + msg)) code = 'connection_lost';
  }
  return { code, message: msg, sqlState, vendorCode: vendor, failedIndex };
}

function packResult(mode, sid, payloadObj) {
  const jsonStr = JSON.stringify(payloadObj);
  const raw = Buffer.from(jsonStr, 'utf8');
  const origSize = raw.length;
  let wire = raw;
  let z = '';
  if (origSize > 512) {
    try {
      const gz = zlib.gzipSync(raw);
      if (gz.length < origSize) {
        wire = gz;
        z = 'g';
      }
    } catch (_) {}
  }
  return {
    ok: '1',
    mode: mode || 'stateless',
    sid: sid || '',
    rj: wire,
    z,
    sz: String(origSize),
  };
}

function packError(mode, sid, code, message, sqlState, vendorCode, failedIndex) {
  const out = {
    ok: '0',
    mode: mode || 'stateless',
    sid: sid || '',
    error_code: code || 'exec_failed',
    error_message: message || code || 'exec_failed',
  };
  if (sqlState) out.sql_state = String(sqlState);
  if (vendorCode) out.vendor_code = String(vendorCode);
  if (failedIndex !== undefined && failedIndex !== null && Number.isFinite(Number(failedIndex))) {
    out.failed_index = String(Math.trunc(Number(failedIndex)));
  }
  return out;
}

function parseStBounds(args) {
  const raw = argList(args, 'st_bounds');
  return raw.map((item) => {
    if (!item || typeof item !== 'object') return null;
    const minAff = argOptInt(item, 'min_aff');
    const maxAff = argOptInt(item, 'max_aff');
    if (minAff === null && maxAff === null) return null;
    return { minAff, maxAff };
  });
}

function enforceBudgetOnRows(baseObj, rows, byteBudget) {
  const shellObj = Object.assign({}, baseObj, { rows: [], row_count: 0 });
  const baseBytes = Buffer.byteLength(JSON.stringify(shellObj), 'utf8') + 64;
  const accepted = [];
  let used = baseBytes;
  let budgetExhausted = false;
  let overflowStart = rows.length;

  for (let i = 0; i < rows.length; i++) {
    const rowBytes = Buffer.byteLength(JSON.stringify(rows[i]), 'utf8') + (accepted.length > 0 ? 1 : 0);
    if (used + rowBytes > byteBudget) {
      budgetExhausted = true;
      overflowStart = i;
      break;
    }
    accepted.push(rows[i]);
    used += rowBytes;
  }
  return {
    rows: accepted,
    overflow: overflowStart < rows.length ? rows.slice(overflowStart) : [],
    budgetExhausted,
  };
}

function ensureSweepTimer() {
  if (sweepTimer) return;
  sweepTimer = setInterval(sweepIdle, 30000);
  if (sweepTimer && typeof sweepTimer.unref === 'function') sweepTimer.unref();
}

function destroySession(sid) {
  const s = sessions.get(sid);
  if (!s) return;
  sessions.delete(sid);
  if (s.cursors) s.cursors.clear();
  if (s.conn && typeof s.conn.destroy === 'function') {
    try { s.conn.destroy(); } catch (_) {}
  }
}

function sweepIdle() {
  const now = Date.now();
  for (const [sid, s] of sessions.entries()) {
    if (now - s.lastUsed > SESSION_IDLE_MS && !s.busy) {
      destroySession(sid);
      continue;
    }
    if (s.cursors) {
      for (const [qid, cur] of s.cursors.entries()) {
        if (now - cur.lastUsed > CURSOR_IDLE_MS) {
          s.cursors.delete(qid);
        }
      }
    }
  }
  if (sessions.size === 0 && sweepTimer) {
    clearInterval(sweepTimer);
    sweepTimer = null;
  }
}

function evictOldestSessionIfFull() {
  sweepIdle();
  while (sessions.size >= MAX_SESSIONS) {
    let oldestId = null;
    let oldestTime = Infinity;
    for (const [sid, s] of sessions.entries()) {
      if (!s.busy && s.lastUsed < oldestTime) {
        oldestTime = s.lastUsed;
        oldestId = sid;
      }
    }
    if (!oldestId) {
      oldestId = sessions.keys().next().value;
    }
    destroySession(oldestId);
  }
}

function parseConnSpec(rawC, args) {
  const c = rawC && typeof rawC === 'object' ? rawC : {};
  const engine = argStr(c, 'engine', '').trim().toLowerCase();
  let family = argStr(c, 'family', '').trim().toLowerCase();
  if (!family) {
    if (engine === 'mysql' || engine === 'mariadb' || engine === 'gaussdb_mysql') family = 'mysql';
    else if (engine === 'postgresql' || engine === 'opengauss' || engine === 'gaussdb' || engine === 'kingbase') family = 'postgresql';
    else if (engine === 'sqlite') family = 'sqlite';
    else if (engine === 'oracle' || engine === 'dm') family = 'oracle';
    else if (engine === 'sqlserver') family = 'sqlserver';
  }
  const props = argMap(c, 'props');
  const libs = argList(c, 'libs').map((x) => (Buffer.isBuffer(x) ? x.toString('utf8') : String(x)));
  let backend = argStr(c, 'backend', '').trim().toLowerCase();
  if (!backend || backend === 'auto') {
    if (family === 'mysql') backend = 'mysql_wire';
    else if (engine === 'postgresql') backend = 'pg_wire';
    else if (family === 'sqlite') {
      const hasCliOverride = Boolean(propStr(props, ['cli_path'], '') || libs.length > 0);
      backend = (!hasCliOverride && nodeSqliteMod) ? 'node_sqlite' : 'sqlite_cli';
    } else {
      if (propStr(props, ['cli_path'], '') || libs.length > 0) backend = 'cli';
      else if (family === 'postgresql') backend = 'pg_wire';
    }
  } else if (backend === 'node_sqlite' && !nodeSqliteMod) {
    backend = 'sqlite_cli';
  }
  const after = argList(c, 'after').map((x) => (Buffer.isBuffer(x) ? x.toString('utf8') : String(x)));
  const urlVal = argStr(c, 'url', '');
  const dsnVal = argStr(c, 'dsn', '');
  const connstrVal = argStr(c, 'connstr', '');
  const defaultPort = family === 'mysql' ? 3306 : (family === 'postgresql' ? 5432 : 0);
  let host = argStr(c, 'host', '');
  let port = argInt(c, 'port', 0);
  let database = argStr(c, 'database', '');
  let schema = argStr(c, 'schema', '');
  let user = argStr(c, 'user', '');
  let pass = argStr(c, 'pass', '');

  const rawOverride = urlVal || dsnVal || connstrVal;
  if (rawOverride && (!host || !port)) {
    try {
      let body = rawOverride.trim();
      if (/^jdbc:/i.test(body)) body = body.slice(5);
      const schemeIdx = body.indexOf('://');
      if (schemeIdx > 0) {
        const parsed = new URL('http://' + body.slice(schemeIdx + 3));
        if (!host && parsed.hostname) host = parsed.hostname;
        if (!port && parsed.port) {
          const pn = parseInt(parsed.port, 10);
          if (pn > 0 && pn <= 65535) port = pn;
        }
        if (!database && parsed.pathname) database = decodeURIComponent(parsed.pathname.replace(/^\/+/, ''));
        if (!user && parsed.username) user = decodeURIComponent(parsed.username);
        if (!pass && parsed.password) pass = decodeURIComponent(parsed.password);
        parsed.searchParams.forEach((v, k) => {
          if (props[k] === undefined) props[k] = v;
        });
      }
    } catch (_) {
      // ignore unparseable non-URI overrides (e.g. CLI strings)
    }
  }
  if (!host) host = '127.0.0.1';
  if (!port) port = defaultPort;

  const connectTimeoutMs = clamp(argInt(c, 'connect_timeout_ms', 10000), 200, MAX_TIMEOUT_MS);
  const queryTimeoutMs = clamp(argInt(args, 'to', argInt(c, 'query_timeout_ms', 15000)), 200, MAX_TIMEOUT_MS);
  const readOnly = argBool(args, 'ro', argBool(c, 'read_only', false));
  const previewBytes = clamp(argInt(args, 'pb', argInt(c, 'preview_bytes', DEFAULT_PREVIEW_BYTES)), 64, HARD_PREVIEW_BYTES);

  return {
    engine,
    family,
    backend,
    url: urlVal,
    dsn: dsnVal,
    connstr: connstrVal,
    driver: argStr(c, 'driver', ''),
    libs,
    host,
    port,
    database,
    schema,
    user,
    pass,
    props,
    after,
    connectTimeoutMs,
    queryTimeoutMs,
    readOnly,
    previewBytes,
  };
}

function loadTlsCaCert(props) {
  const caPath = propStr(props, ['ca_cert_path', 'sslrootcert', 'sslca'], '').trim();
  if (!caPath) return null;
  try {
    return fs.readFileSync(caPath);
  } catch (err) {
    throw dbErr('tls_failed', 'failed to read CA certificate (' + caPath + '): ' + String(err && err.message ? err.message : err));
  }
}

function mysqlCollationForCharset(charsetRaw) {
  const raw = String(charsetRaw || '').trim().toLowerCase();
  if (raw === '' || raw === 'utf-8' || raw === 'utf_8' || raw === 'utf8mb4') {
    return 45; // utf8mb4_general_ci
  }
  const cs = raw.replace(/[-_]/g, '');
  switch (cs) {
    case 'utf8':
    case 'utf8mb3':
      return 33; // utf8_general_ci
    case 'latin1':
    case 'cp1252':
    case 'windows1252':
    case 'iso88591':
      return 8; // latin1_swedish_ci
    case 'gbk':
      return 28; // gbk_chinese_ci
    case 'gb2312':
    case 'euccn':
      return 24; // gb2312_chinese_ci
    case 'ascii':
    case 'usascii':
      return 11; // ascii_general_ci
    case 'binary':
      return 63; // binary
    default:
      return 45; // utf8mb4_general_ci
  }
}

function pgClientEncodingForCharset(charsetRaw) {
  const cs = String(charsetRaw || '').trim();
  if (!cs) return 'UTF8';
  const norm = cs.toLowerCase().replace(/[-_]/g, '');
  if (norm === 'utf8' || norm === 'utf8mb4') return 'UTF8';
  return cs;
}

// ============================================================================
// Buffered Async TCP/TLS Byte Stream
// ============================================================================

class AsyncSocketStream {
  constructor(socket) {
    this.socket = socket;
    this.chunks = [];
    this.buffered = 0;
    this.closed = false;
    this.error = null;
    this.waiter = null;
    this._onData = (chunk) => {
      this.chunks.push(chunk);
      this.buffered += chunk.length;
      this._notify();
    };
    this._onError = (err) => {
      this.error = err || new Error('socket error');
      this.closed = true;
      this._notify();
    };
    this._onClose = () => {
      this.closed = true;
      this._notify();
    };
    this._attach(socket);
  }

  _attach(sock) {
    this.socket = sock;
    sock.on('data', this._onData);
    sock.on('error', this._onError);
    sock.on('close', this._onClose);
    sock.on('end', this._onClose);
  }

  _detach(sock) {
    if (!sock) return;
    sock.removeListener('data', this._onData);
    sock.removeListener('error', this._onError);
    sock.removeListener('close', this._onClose);
    sock.removeListener('end', this._onClose);
  }

  upgradeTls(tlsOpts, deadline) {
    if (!tlsMod) {
      return Promise.reject(dbErr('tls_failed', 'TLS module is not allowed in this connector; re-bootstrap connector with tls support'));
    }
    const rawSock = this.socket;
    this._detach(rawSock);
    return new Promise((resolve, reject) => {
      let settled = false;
      const rem = Math.max(100, deadline - Date.now());
      const timer = setTimeout(() => {
        if (settled) return;
        settled = true;
        try { tlsSock.destroy(); } catch (_) {}
        reject(dbErr('timeout', 'TLS handshake timed out'));
      }, rem);
      if (timer.unref) timer.unref();

      const opts = Object.assign({ socket: rawSock }, tlsOpts);
      const tlsSock = tlsMod.connect(opts, () => {
        if (settled) return;
        settled = true;
        clearTimeout(timer);
        tlsSock.removeListener('error', onErr);
        tlsSock.removeListener('close', onClose);
        this._attach(tlsSock);
        resolve();
      });
      const onErr = (err) => {
        if (settled) return;
        settled = true;
        clearTimeout(timer);
        try { tlsSock.destroy(); } catch (_) {}
        reject(dbErr('tls_failed', (err && err.message) || 'TLS handshake failed'));
      };
      const onClose = () => {
        if (settled) return;
        settled = true;
        clearTimeout(timer);
        reject(dbErr('tls_failed', 'TLS socket closed during handshake'));
      };
      tlsSock.once('error', onErr);
      tlsSock.once('close', onClose);
    });
  }

  _notify() {
    if (!this.waiter) return;
    const w = this.waiter;
    if (this.buffered >= w.need) {
      this.waiter = null;
      if (w.timer) clearTimeout(w.timer);
      w.resolve(this._consume(w.need));
    } else if (this.error || this.closed) {
      this.waiter = null;
      if (w.timer) clearTimeout(w.timer);
      const e = this.error || dbErr('connection_lost', 'unexpected EOF from database server');
      w.reject(e);
    }
  }

  _consume(n) {
    if (n === 0) return Buffer.alloc(0);
    if (this.chunks.length > 0 && this.chunks[0].length === n) {
      this.buffered -= n;
      return this.chunks.shift();
    }
    if (this.chunks.length > 0 && this.chunks[0].length > n) {
      const head = this.chunks[0];
      const out = head.subarray(0, n);
      this.chunks[0] = head.subarray(n);
      this.buffered -= n;
      return out;
    }
    const out = Buffer.allocUnsafe(n);
    let off = 0;
    while (off < n) {
      const c = this.chunks[0];
      const take = Math.min(c.length, n - off);
      c.copy(out, off, 0, take);
      off += take;
      this.buffered -= take;
      if (take === c.length) this.chunks.shift();
      else this.chunks[0] = c.subarray(take);
    }
    return out;
  }

  readExact(n, deadline) {
    if (n === 0) return Promise.resolve(Buffer.alloc(0));
    if (this.buffered >= n) return Promise.resolve(this._consume(n));
    if (this.error) return Promise.reject(this.error);
    if (this.closed) return Promise.reject(dbErr('connection_lost', 'unexpected EOF from database server'));
    return new Promise((resolve, reject) => {
      const rem = deadline - Date.now();
      if (rem <= 0) {
        reject(dbErr('timeout', 'database read timed out'));
        return;
      }
      const timer = setTimeout(() => {
        if (this.waiter && this.waiter.resolve === resolve) {
          this.waiter = null;
        }
        this.destroy();
        reject(dbErr('timeout', 'database read timed out'));
      }, rem);
      if (timer.unref) timer.unref();
      this.waiter = { need: n, resolve, reject, timer };
    });
  }

  write(buf, deadline) {
    if (this.closed || this.error) {
      return Promise.reject(this.error || dbErr('connection_lost', 'socket is closed'));
    }
    return new Promise((resolve, reject) => {
      const rem = deadline - Date.now();
      if (rem <= 0) {
        this.destroy();
        reject(dbErr('timeout', 'database write timed out'));
        return;
      }
      let settled = false;
      const timer = setTimeout(() => {
        if (settled) return;
        settled = true;
        this.destroy();
        reject(dbErr('timeout', 'database write timed out'));
      }, rem);
      if (timer.unref) timer.unref();
      this.socket.write(buf, (err) => {
        if (settled) return;
        settled = true;
        clearTimeout(timer);
        if (err) reject(err);
        else resolve();
      });
    });
  }

  destroy() {
    this.closed = true;
    if (this.waiter) {
      const w = this.waiter;
      this.waiter = null;
      if (w.timer) clearTimeout(w.timer);
      w.reject(dbErr('connection_lost', 'connection destroyed'));
    }
    if (this.socket) {
      this._detach(this.socket);
      try { this.socket.destroy(); } catch (_) {}
      this.socket = null;
    }
  }
}

function connectTcp(host, port, deadline) {
  return new Promise((resolve, reject) => {
    const rem = deadline - Date.now();
    if (rem <= 0) {
      reject(dbErr('timeout', 'connection timed out'));
      return;
    }
    let settled = false;
    const sock = net.createConnection({ host, port });
    sock.setNoDelay(true);
    const timer = setTimeout(() => {
      if (settled) return;
      settled = true;
      try { sock.destroy(); } catch (_) {}
      reject(dbErr('timeout', 'connect timed out to ' + host + ':' + port));
    }, rem);
    if (timer.unref) timer.unref();

    sock.once('connect', () => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      sock.removeListener('error', onErr);
      resolve(new AsyncSocketStream(sock));
    });
    const onErr = (err) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      try { sock.destroy(); } catch (_) {}
      reject(dbErr('connect_failed', 'connect ' + host + ':' + port + ' failed: ' + ((err && err.message) || String(err))));
    };
    sock.once('error', onErr);
  });
}

// ============================================================================
// MySQL Wire v10 Client (mysql_wire)
// ============================================================================

const MY_CLIENT_LONG_PASSWORD = 0x00000001;
const MY_CLIENT_FOUND_ROWS = 0x00000002;
const MY_CLIENT_LONG_FLAG = 0x00000004;
const MY_CLIENT_CONNECT_WITH_DB = 0x00000008;
const MY_CLIENT_PROTOCOL_41 = 0x00000200;
const MY_CLIENT_SSL = 0x00000800;
const MY_CLIENT_TRANSACTIONS = 0x00002000;
const MY_CLIENT_SECURE_CONNECTION = 0x00008000;
const MY_CLIENT_MULTI_RESULTS = 0x00020000;
const MY_CLIENT_PS_MULTI_RESULTS = 0x00040000;
const MY_CLIENT_PLUGIN_AUTH = 0x00080000;
const MY_CLIENT_DEPRECATE_EOF = 0x01000000;

const MY_SERVER_MORE_RESULTS_EXISTS = 0x0008;
const MY_SERVER_STATUS_IN_TRANS = 0x0001;

function sha1(buf) { return crypto.createHash('sha1').update(buf).digest(); }
function sha256(buf) { return crypto.createHash('sha256').update(buf).digest(); }
function xorBuf(a, b) {
  const out = Buffer.allocUnsafe(a.length);
  for (let i = 0; i < a.length; i++) out[i] = a[i] ^ b[i % b.length];
  return out;
}

function mysqlNativeAuth(password, scramble) {
  if (!password) return Buffer.alloc(0);
  const p = Buffer.from(password, 'utf8');
  const s1 = sha1(p);
  const s2 = sha1(s1);
  const s3 = sha1(Buffer.concat([scramble.subarray(0, 20), s2]));
  return xorBuf(s1, s3);
}

function mysqlCachingSha2Auth(password, scramble) {
  if (!password) return Buffer.alloc(0);
  const p = Buffer.from(password, 'utf8');
  const s1 = sha256(p);
  const s2 = sha256(s1);
  const s3 = sha256(Buffer.concat([s2, scramble.subarray(0, 20)]));
  return xorBuf(s1, s3);
}

function mysqlReadLenEncInt(buf, off) {
  if (off >= buf.length) return { val: 0, off };
  const b = buf[off];
  if (b < 0xfb) return { val: b, off: off + 1 };
  if (b === 0xfb) return { val: null, off: off + 1 };
  if (b === 0xfc) return { val: buf.readUInt16LE(off + 1), off: off + 3 };
  if (b === 0xfd) return { val: buf.readUIntLE(off + 1, 3), off: off + 4 };
  if (b === 0xfe) return { val: Number(buf.readBigUInt64LE(off + 1)), off: off + 9 };
  return { val: 0, off: off + 1 };
}

function mysqlReadLenEncBytes(buf, off) {
  const r = mysqlReadLenEncInt(buf, off);
  if (r.val === null) return { val: null, off: r.off };
  const end = r.off + r.val;
  return { val: buf.subarray(r.off, end), off: end };
}

function mysqlWriteLenEncInt(n) {
  if (n < 0xfb) return Buffer.from([n]);
  if (n < 0x10000) {
    const b = Buffer.allocUnsafe(3);
    b[0] = 0xfc; b.writeUInt16LE(n, 1);
    return b;
  }
  if (n < 0x1000000) {
    const b = Buffer.allocUnsafe(4);
    b[0] = 0xfd; b.writeUIntLE(n, 1, 3);
    return b;
  }
  const b = Buffer.allocUnsafe(9);
  b[0] = 0xfe; b.writeBigUInt64LE(BigInt(n), 1);
  return b;
}

function mysqlReadNullStr(buf, off) {
  const idx = buf.indexOf(0, off);
  if (idx < 0) return { val: buf.toString('utf8', off), off: buf.length };
  return { val: buf.toString('utf8', off, idx), off: idx + 1 };
}

function mysqlMapColumnType(typeCode, flags, charset) {
  const isBinary = charset === 63;
  const unsigned = (flags & 0x20) !== 0;
  switch (typeCode) {
    case 0x00: case 0xf6: return { kind: 'decimal', native: 'DECIMAL' };
    case 0x01: return { kind: 'int', native: unsigned ? 'TINYINT UNSIGNED' : 'TINYINT' };
    case 0x02: return { kind: 'int', native: unsigned ? 'SMALLINT UNSIGNED' : 'SMALLINT' };
    case 0x03: return { kind: 'int', native: unsigned ? 'INT UNSIGNED' : 'INT' };
    case 0x04: return { kind: 'float', native: 'FLOAT' };
    case 0x05: return { kind: 'float', native: 'DOUBLE' };
    case 0x06: return { kind: 'unknown', native: 'NULL' };
    case 0x07: return { kind: 'timestamp', native: 'TIMESTAMP' };
    case 0x08: return { kind: 'int', native: unsigned ? 'BIGINT UNSIGNED' : 'BIGINT' };
    case 0x09: return { kind: 'int', native: unsigned ? 'MEDIUMINT UNSIGNED' : 'MEDIUMINT' };
    case 0x0a: return { kind: 'date', native: 'DATE' };
    case 0x0b: return { kind: 'time', native: 'TIME' };
    case 0x0c: return { kind: 'timestamp', native: 'DATETIME' };
    case 0x0d: return { kind: 'int', native: 'YEAR' };
    case 0x10: return { kind: 'binary', native: 'BIT' };
    case 0xf5: return { kind: 'json', native: 'JSON' };
    case 0xf9: return isBinary ? { kind: 'binary', native: 'TINYBLOB' } : { kind: 'text', native: 'TINYTEXT' };
    case 0xfa: return isBinary ? { kind: 'binary', native: 'MEDIUMBLOB' } : { kind: 'text', native: 'MEDIUMTEXT' };
    case 0xfb: return isBinary ? { kind: 'binary', native: 'LONGBLOB' } : { kind: 'text', native: 'LONGTEXT' };
    case 0xfc: return isBinary ? { kind: 'binary', native: 'BLOB' } : { kind: 'text', native: 'TEXT' };
    case 0xfe: return isBinary ? { kind: 'binary', native: 'BINARY' } : { kind: 'text', native: 'CHAR' };
    case 0xfd: case 0x0f: return isBinary ? { kind: 'binary', native: 'VARBINARY' } : { kind: 'text', native: 'VARCHAR' };
    case 0xff: return { kind: 'geometry', native: 'GEOMETRY' };
    default: return isBinary ? { kind: 'binary', native: 'BINARY' } : { kind: 'text', native: 'VARCHAR' };
  }
}

function pad2(n) { return n < 10 ? '0' + n : String(n); }
function pad4(n) { return String(n).padStart(4, '0'); }
function pad6(n) { return String(n).padStart(6, '0'); }

class MysqlWireConn {
  constructor(stream, spec) {
    this.stream = stream;
    this.spec = spec;
    this.seq = 0;
    this.connectionId = 0;
    this.serverVersion = '';
    this.clientCaps = 0;
    this.deprecateEof = false;
    this.inTls = false;
    this.statusFlags = 0;
  }

  destroy() {
    if (this.stream) {
      this.stream.destroy();
      this.stream = null;
    }
  }

  async readPacket(deadline) {
    const parts = [];
    let lastSeq = 0;
    while (true) {
      const hdr = await this.stream.readExact(4, deadline);
      const len = hdr[0] | (hdr[1] << 8) | (hdr[2] << 16);
      lastSeq = hdr[3];
      const body = await this.stream.readExact(len, deadline);
      parts.push(body);
      if (len < 0xffffff) break;
    }
    this.seq = (lastSeq + 1) & 0xff;
    return parts.length === 1 ? parts[0] : Buffer.concat(parts);
  }

  async writePacket(payload, deadline, resetSeq) {
    if (resetSeq) this.seq = 0;
    let off = 0;
    while (true) {
      const chunkLen = Math.min(0xffffff, payload.length - off);
      const hdr = Buffer.allocUnsafe(4);
      hdr[0] = chunkLen & 0xff;
      hdr[1] = (chunkLen >>> 8) & 0xff;
      hdr[2] = (chunkLen >>> 16) & 0xff;
      hdr[3] = this.seq & 0xff;
      this.seq = (this.seq + 1) & 0xff;
      const chunk = payload.subarray(off, off + chunkLen);
      await this.stream.write(Buffer.concat([hdr, chunk]), deadline);
      off += chunkLen;
      if (chunkLen < 0xffffff) break;
    }
  }

  parseErrPacket(pkt) {
    const errNo = pkt.length >= 3 ? pkt.readUInt16LE(1) : 0;
    let sqlState = '';
    let msgOff = 3;
    if (pkt.length >= 9 && pkt[3] === 0x23) {
      sqlState = pkt.toString('ascii', 4, 9);
      msgOff = 9;
    }
    const msg = pkt.toString('utf8', msgOff);
    const err = new Error(msg || ('MySQL error ' + errNo));
    err.sqlState = sqlState;
    err.vendorCode = String(errNo);
    const mapped = mapSqlError(err);
    return dbErr(mapped.code, mapped.message, mapped.sqlState, mapped.vendorCode);
  }

  parseOkPacket(pkt) {
    let off = 1;
    const aff = mysqlReadLenEncInt(pkt, off); off = aff.off;
    const lastId = mysqlReadLenEncInt(pkt, off); off = lastId.off;
    const statusFlags = off + 2 <= pkt.length ? pkt.readUInt16LE(off) : 0; off += 2;
    const warnings = off + 2 <= pkt.length ? pkt.readUInt16LE(off) : 0;
    this.statusFlags = statusFlags;
    return { affectedRows: aff.val || 0, lastInsertId: lastId.val || 0, statusFlags, warnings };
  }

  async handshake(deadline) {
    const pkt = await this.readPacket(deadline);
    if (pkt.length === 0) throw dbErr('connect_failed', 'empty MySQL handshake packet');
    if (pkt[0] === 0xff) throw this.parseErrPacket(pkt);
    if (pkt[0] !== 0x0a) throw dbErr('connect_failed', 'unsupported MySQL protocol version: ' + pkt[0]);

    let off = 1;
    const ver = mysqlReadNullStr(pkt, off); off = ver.off;
    this.serverVersion = ver.val;
    this.connectionId = pkt.readUInt32LE(off); off += 4;
    const authPart1 = Buffer.from(pkt.subarray(off, off + 8)); off += 8;
    off += 1; // filler
    const capLow = pkt.readUInt16LE(off); off += 2;
    let serverCaps = capLow;
    let authDataLen = 0;
    let authPlugin = 'mysql_native_password';
    let scramble = authPart1;

    if (off < pkt.length) {
      off += 1; // charset
      this.statusFlags = pkt.readUInt16LE(off); off += 2;
      const capHigh = pkt.readUInt16LE(off); off += 2;
      serverCaps = (capLow | (capHigh << 16)) >>> 0;
      authDataLen = pkt[off++];
      off += 10; // reserved
      if (serverCaps & MY_CLIENT_SECURE_CONNECTION) {
        const part2Len = Math.max(13, authDataLen - 8);
        const end = Math.min(pkt.length, off + part2Len);
        let part2 = pkt.subarray(off, end);
        off = end;
        if (part2.length > 0 && part2[part2.length - 1] === 0) {
          part2 = part2.subarray(0, part2.length - 1);
        }
        scramble = Buffer.concat([authPart1, part2]);
      }
      if ((serverCaps & MY_CLIENT_PLUGIN_AUTH) && off < pkt.length) {
        const pn = mysqlReadNullStr(pkt, off);
        if (pn.val) authPlugin = pn.val;
      }
    }

    const sslModeRaw = propStr(this.spec.props, ['ssl_mode', 'sslMode', 'sslmode'], '').toUpperCase().replace(/-/g, '_');
    const useSSLProp = propStr(this.spec.props, ['useSSL'], '').toLowerCase();
    const reqSSLProp = propStr(this.spec.props, ['requireSSL'], '').toLowerCase();
    const tlsVerifyProp = propStr(this.spec.props, ['tls_verify', 'ssl_verify'], '').toLowerCase();
    let sslMode = sslModeRaw;
    if (sslMode === 'DISABLE' || sslMode === 'OFF' || sslMode === 'FALSE' || sslMode === 'NONE') sslMode = 'DISABLED';
    else if (sslMode === 'PREFER') sslMode = 'PREFERRED';
    else if (sslMode === 'REQUIRE') sslMode = 'REQUIRED';
    else if (sslMode === 'VERIFY_FULL') sslMode = 'VERIFY_IDENTITY';
    if (!sslMode) {
      if (useSSLProp === 'false' || useSSLProp === '0') sslMode = 'DISABLED';
      else if (tlsVerifyProp === 'true' || tlsVerifyProp === '1') sslMode = 'VERIFY_IDENTITY';
      else if (reqSSLProp === 'true' || reqSSLProp === '1') sslMode = 'REQUIRED';
      else sslMode = 'PREFERRED';
    } else if ((tlsVerifyProp === 'true' || tlsVerifyProp === '1') && (sslMode === 'PREFERRED' || sslMode === 'REQUIRED')) {
      sslMode = 'VERIFY_IDENTITY';
    }

    const wantTls = sslMode !== 'DISABLED';
    const requireTls = sslMode === 'REQUIRED' || sslMode === 'VERIFY_CA' || sslMode === 'VERIFY_IDENTITY';
    const serverHasTls = (serverCaps & MY_CLIENT_SSL) !== 0;

    if (requireTls && !serverHasTls) {
      throw dbErr('tls_failed', 'MySQL server does not support TLS (sslMode=' + sslMode + ')');
    }
    if (requireTls && !tlsMod) {
      throw dbErr('tls_failed', 'Node connector does not allow tls module; re-bootstrap connector');
    }

    let caps = MY_CLIENT_LONG_PASSWORD | MY_CLIENT_FOUND_ROWS | MY_CLIENT_LONG_FLAG |
      MY_CLIENT_PROTOCOL_41 | MY_CLIENT_TRANSACTIONS | MY_CLIENT_SECURE_CONNECTION |
      MY_CLIENT_MULTI_RESULTS | MY_CLIENT_PS_MULTI_RESULTS;
    if (serverCaps & MY_CLIENT_PLUGIN_AUTH) caps |= MY_CLIENT_PLUGIN_AUTH;
    if (serverCaps & MY_CLIENT_DEPRECATE_EOF) caps |= MY_CLIENT_DEPRECATE_EOF;
    if (this.spec.database) caps |= MY_CLIENT_CONNECT_WITH_DB;
    // Never enable CLIENT_LOCAL_FILES (0x80)
    const doTls = wantTls && serverHasTls && Boolean(tlsMod);
    if (doTls) caps |= MY_CLIENT_SSL;

    this.clientCaps = caps >>> 0;
    this.deprecateEof = (this.clientCaps & MY_CLIENT_DEPRECATE_EOF) !== 0;
    const collationId = mysqlCollationForCharset(propStr(this.spec.props, ['charset', 'characterEncoding'], 'utf8mb4'));

    if (doTls) {
      const caBuf = loadTlsCaCert(this.spec.props);
      const sslReq = Buffer.alloc(32);
      sslReq.writeUInt32LE(this.clientCaps, 0);
      sslReq.writeUInt32LE(0x01000000, 4);
      sslReq[8] = collationId;
      await this.writePacket(sslReq, deadline, false);
      const rejectUnauthorized = tlsVerifyProp === 'false' || tlsVerifyProp === '0'
        ? false
        : (sslMode === 'VERIFY_CA' || sslMode === 'VERIFY_IDENTITY');
      const tlsOpts = {
        rejectUnauthorized,
      };
      if (caBuf) tlsOpts.ca = caBuf;
      if (this.spec.host && !net.isIP(this.spec.host)) tlsOpts.servername = this.spec.host;
      if (sslMode === 'VERIFY_CA') tlsOpts.checkServerIdentity = () => undefined;
      await this.stream.upgradeTls(tlsOpts, deadline);
      this.inTls = true;
    }

    const authResp = this._computeAuthData(authPlugin, this.spec.pass, scramble);
    const parts = [];
    const fixed = Buffer.alloc(32);
    fixed.writeUInt32LE(this.clientCaps, 0);
    fixed.writeUInt32LE(0x01000000, 4);
    fixed[8] = collationId;
    parts.push(fixed);
    parts.push(Buffer.from(this.spec.user || '', 'utf8'), Buffer.from([0]));
    if (this.clientCaps & MY_CLIENT_SECURE_CONNECTION) {
      parts.push(mysqlWriteLenEncInt(authResp.length), authResp);
    } else {
      parts.push(authResp, Buffer.from([0]));
    }
    if (this.clientCaps & MY_CLIENT_CONNECT_WITH_DB) {
      parts.push(Buffer.from(this.spec.database, 'utf8'), Buffer.from([0]));
    }
    if (this.clientCaps & MY_CLIENT_PLUGIN_AUTH) {
      parts.push(Buffer.from(authPlugin, 'utf8'), Buffer.from([0]));
    }
    await this.writePacket(Buffer.concat(parts), deadline, false);
    await this._finishAuthLoop(authPlugin, scramble, deadline);
  }

  _computeAuthData(plugin, pass, scramble) {
    if (plugin === 'mysql_native_password') return mysqlNativeAuth(pass, scramble);
    if (plugin === 'caching_sha2_password') return mysqlCachingSha2Auth(pass, scramble);
    if (plugin === 'mysql_clear_password') return Buffer.concat([Buffer.from(pass || '', 'utf8'), Buffer.from([0])]);
    if (plugin === 'sha256_password') {
      if (!pass) return Buffer.from([0]);
      if (this.inTls) return Buffer.concat([Buffer.from(pass, 'utf8'), Buffer.from([0])]);
      return Buffer.from([0x01]);
    }
    return mysqlNativeAuth(pass, scramble);
  }

  async _sendRsaEncryptedPassword(pemBuf, scramble, deadline) {
    const passBuf = Buffer.concat([Buffer.from(this.spec.pass || '', 'utf8'), Buffer.from([0])]);
    const xored = xorBuf(passBuf, scramble.subarray(0, 20));
    const encrypted = crypto.publicEncrypt(
      { key: pemBuf.toString('utf8'), padding: crypto.constants.RSA_PKCS1_OAEP_PADDING },
      xored
    );
    await this.writePacket(encrypted, deadline, false);
  }

  async _finishAuthLoop(plugin, scramble, deadline) {
    let curPlugin = plugin;
    let curScramble = scramble;
    const allowPkr = ['1', 'true', 'yes'].includes(propStr(this.spec.props, ['allowPublicKeyRetrieval'], 'false').toLowerCase());

    for (let step = 0; step < 8; step++) {
      const pkt = await this.readPacket(deadline);
      if (pkt.length === 0) throw dbErr('auth_failed', 'empty auth response');
      if (pkt[0] === 0x00) {
        this.parseOkPacket(pkt);
        return;
      }
      if (pkt[0] === 0xff) {
        const err = this.parseErrPacket(pkt);
        if (err.dbCode === 'exec_failed') err.dbCode = 'auth_failed';
        throw err;
      }
      if (pkt[0] === 0xfe) {
        // AuthSwitchRequest
        const nameRes = mysqlReadNullStr(pkt, 1);
        curPlugin = nameRes.val;
        let sc = pkt.subarray(nameRes.off);
        if (sc.length > 0 && sc[sc.length - 1] === 0) sc = sc.subarray(0, sc.length - 1);
        curScramble = sc;
        if (curPlugin !== 'mysql_native_password' && curPlugin !== 'caching_sha2_password' &&
            curPlugin !== 'sha256_password' && curPlugin !== 'mysql_clear_password') {
          throw dbErr('auth_failed', 'unsupported MySQL auth plugin: ' + curPlugin);
        }
        if (curPlugin === 'sha256_password' && !this.inTls && this.spec.pass && !allowPkr) {
          throw dbErr('auth_failed', 'sha256_password requires TLS or allowPublicKeyRetrieval=true');
        }
        const resp = this._computeAuthData(curPlugin, this.spec.pass, curScramble);
        await this.writePacket(resp, deadline, false);
        continue;
      }
      if (pkt[0] === 0x01) {
        // AuthMoreData
        if (curPlugin === 'caching_sha2_password') {
          if (pkt.length >= 2 && pkt[1] === 0x03) {
            continue; // fast auth OK, next packet is OK
          }
          if (pkt.length >= 2 && pkt[1] === 0x04) {
            if (this.inTls) {
              await this.writePacket(Buffer.concat([Buffer.from(this.spec.pass || '', 'utf8'), Buffer.from([0])]), deadline, false);
            } else {
              if (!allowPkr) {
                throw dbErr('auth_failed', 'caching_sha2_password full auth requires TLS or allowPublicKeyRetrieval=true');
              }
              await this.writePacket(Buffer.from([0x02]), deadline, false);
              const keyPkt = await this.readPacket(deadline);
              if (keyPkt[0] === 0xff) throw this.parseErrPacket(keyPkt);
              if (keyPkt[0] !== 0x01) throw dbErr('auth_failed', 'unexpected public key response');
              await this._sendRsaEncryptedPassword(keyPkt.subarray(1), curScramble, deadline);
            }
            continue;
          }
        }
        if (curPlugin === 'sha256_password') {
          await this._sendRsaEncryptedPassword(pkt.subarray(1), curScramble, deadline);
          continue;
        }
      }
      throw dbErr('auth_failed', 'unexpected MySQL auth packet 0x' + pkt[0].toString(16));
    }
    throw dbErr('auth_failed', 'MySQL authentication exceeded maximum steps');
  }

  async ping(deadline) {
    await this.writePacket(Buffer.from([0x0e]), deadline, true);
    const pkt = await this.readPacket(deadline);
    if (pkt[0] === 0xff) throw this.parseErrPacket(pkt);
    if (pkt[0] === 0x00) this.parseOkPacket(pkt);
  }

  _parseColumnDef(pkt) {
    let off = 0;
    const cat = mysqlReadLenEncBytes(pkt, off); off = cat.off;
    const schema = mysqlReadLenEncBytes(pkt, off); off = schema.off;
    const table = mysqlReadLenEncBytes(pkt, off); off = table.off;
    const orgTable = mysqlReadLenEncBytes(pkt, off); off = orgTable.off;
    const name = mysqlReadLenEncBytes(pkt, off); off = name.off;
    const orgName = mysqlReadLenEncBytes(pkt, off); off = orgName.off;
    off += 1; // 0x0c
    const charset = pkt.readUInt16LE(off); off += 2;
    const colLen = pkt.readUInt32LE(off); off += 4;
    const colType = pkt[off++];
    const flags = pkt.readUInt16LE(off); off += 2;
    const decimals = pkt[off++];
    const mapped = mysqlMapColumnType(colType, flags, charset);
    const labelStr = name.val ? name.val.toString('utf8') : '';
    const orgNameStr = orgName.val ? orgName.val.toString('utf8') : labelStr;
    return {
      meta: {
        name: orgNameStr || labelStr,
        label: labelStr || orgNameStr,
        kind: mapped.kind,
        native_type: mapped.native,
        precision: colLen,
        scale: decimals === 0x1f || decimals === 0x51 ? 0 : decimals,
        nullable: (flags & 0x01) === 0,
        schema: schema.val ? schema.val.toString('utf8') : '',
        table: (orgTable.val && orgTable.val.length ? orgTable.val : table.val) ? (orgTable.val && orgTable.val.length ? orgTable.val : table.val).toString('utf8') : '',
      },
      colType,
      flags,
      charset,
      isBinary: mapped.kind === 'binary',
      unsigned: (flags & 0x20) !== 0,
    };
  }

  _isEofPacket(pkt) {
    if (pkt.length === 0) return false;
    if (this.deprecateEof) {
      return pkt[0] === 0xfe && pkt.length < 0xffffff;
    }
    return pkt[0] === 0xfe && pkt.length < 9;
  }

  async _drainMoreResults(deadline) {
    while ((this.statusFlags & MY_SERVER_MORE_RESULTS_EXISTS) !== 0) {
      const pkt = await this.readPacket(deadline);
      if (pkt[0] === 0x00) {
        this.parseOkPacket(pkt);
        continue;
      }
      if (pkt[0] === 0xff) {
        throw this.parseErrPacket(pkt);
      }
      const colCount = mysqlReadLenEncInt(pkt, 0).val || 0;
      for (let i = 0; i < colCount; i++) await this.readPacket(deadline);
      if (!this.deprecateEof) await this.readPacket(deadline);
      while (true) {
        const rp = await this.readPacket(deadline);
        if (rp[0] === 0xff) throw this.parseErrPacket(rp);
        if (this._isEofPacket(rp)) {
          if (this.deprecateEof) this.parseOkPacket(rp);
          else if (rp.length >= 5) this.statusFlags = rp.readUInt16LE(3);
          break;
        }
      }
    }
  }

  async queryText(sql, maxRows, previewBytes, byteBudget, deadline, bufferRemaining) {
    await this.writePacket(Buffer.concat([Buffer.from([0x03]), Buffer.from(sql, 'utf8')]), deadline, true);
    const first = await this.readPacket(deadline);
    if (first[0] === 0xff) throw this.parseErrPacket(first);
    if (first[0] === 0xfb) {
      this.destroy();
      throw dbErr('permission_denied', 'LOAD DATA LOCAL INFILE is disabled');
    }
    if (first[0] === 0x00) {
      const ok = this.parseOkPacket(first);
      await this._drainMoreResults(deadline);
      return {
        kind: 'update',
        affected_rows: ok.affectedRows,
        warnings: ok.warnings > 0 ? ['server warnings: ' + ok.warnings] : [],
      };
    }

    const colCount = mysqlReadLenEncInt(first, 0).val || 0;
    const cols = [];
    for (let i = 0; i < colCount; i++) {
      const cp = await this.readPacket(deadline);
      cols.push(this._parseColumnDef(cp));
    }
    if (!this.deprecateEof) {
      const eof = await this.readPacket(deadline);
      if (eof[0] === 0xff) throw this.parseErrPacket(eof);
    }

    const colMetas = cols.map((c) => c.meta);
    const rows = [];
    const bufferedRows = [];
    let bufferedBytes = 0;
    let bufferLimitHit = false;
    let hasMore = false;
    let truncated = false;
    let budgetExhausted = false;
    let firstRowTooLarge = false;
    let approxBytes = 640 + Buffer.byteLength(JSON.stringify(colMetas), 'utf8');

    while (true) {
      const rp = await this.readPacket(deadline);
      if (rp[0] === 0xff) throw this.parseErrPacket(rp);
      if (this._isEofPacket(rp)) {
        if (this.deprecateEof) this.parseOkPacket(rp);
        else if (rp.length >= 5) this.statusFlags = rp.readUInt16LE(3);
        break;
      }
      if (firstRowTooLarge) {
        hasMore = true;
        continue;
      }
      const overflowing = maxRows === 0 || rows.length >= maxRows || budgetExhausted;
      if (overflowing && !bufferRemaining) {
        hasMore = true;
        continue; // drain remaining rows to keep TCP stream aligned
      }
      if (overflowing && bufferRemaining && (bufferedRows.length >= MYSQL_CURSOR_MAX_ROWS || bufferedBytes >= MYSQL_CURSOR_MAX_BYTES)) {
        hasMore = true;
        bufferLimitHit = true;
        truncated = true;
        continue;
      }
      let off = 0;
      const row = new Array(colCount);
      for (let i = 0; i < colCount; i++) {
        const cell = mysqlReadLenEncBytes(rp, off);
        off = cell.off;
        if (cell.val === null) {
          row[i] = null;
        } else if (cols[i].isBinary) {
          const enc = encodeBinaryCell(cell.val, previewBytes);
          if (enc.truncated) truncated = true;
          row[i] = enc;
        } else {
          const dec = truncateUtf8(cell.val.toString('utf8'), previewBytes);
          if (dec.truncated) truncated = true;
          row[i] = dec.text;
        }
      }
      const rb = Buffer.byteLength(JSON.stringify(row), 'utf8') + 2;
      if (overflowing) {
        hasMore = true;
        if (bufferedRows.length < MYSQL_CURSOR_MAX_ROWS && bufferedBytes + rb <= MYSQL_CURSOR_MAX_BYTES) {
          bufferedRows.push(row);
          bufferedBytes += rb;
        } else {
          bufferLimitHit = true;
          truncated = true;
        }
        continue;
      }
      if (approxBytes + rb > byteBudget) {
        if (rows.length === 0) {
          firstRowTooLarge = true;
          hasMore = true;
          budgetExhausted = true;
          continue;
        }
        hasMore = true;
        truncated = true;
        budgetExhausted = true;
        if (bufferRemaining) {
          if (bufferedRows.length < MYSQL_CURSOR_MAX_ROWS && bufferedBytes + rb <= MYSQL_CURSOR_MAX_BYTES) {
            bufferedRows.push(row);
            bufferedBytes += rb;
          } else {
            bufferLimitHit = true;
          }
        }
        continue;
      }
      rows.push(row);
      approxBytes += rb;
    }

    await this._drainMoreResults(deadline);
    if (firstRowTooLarge) {
      throw dbErr('result_too_large', 'single row exceeds response byte budget (' + byteBudget + ' bytes)');
    }
    const out = {
      kind: 'rows',
      columns: colMetas,
      rows,
      row_count: rows.length,
      has_more: hasMore,
      truncated,
      budget_exhausted: budgetExhausted,
    };
    if (bufferRemaining) {
      out._bufferedRows = bufferedRows;
      out._bufferLimitHit = bufferLimitHit;
    }
    return out;
  }

  _decodeBinaryField(buf, off, col, previewBytes) {
    const t = col.colType;
    const u = col.unsigned;
    if (t === 0x01) { // TINY
      const v = u ? buf.readUInt8(off) : buf.readInt8(off);
      return { val: String(v), off: off + 1, truncated: false };
    }
    if (t === 0x02 || t === 0x0d) { // SHORT / YEAR
      const v = u ? buf.readUInt16LE(off) : buf.readInt16LE(off);
      return { val: String(v), off: off + 2, truncated: false };
    }
    if (t === 0x03 || t === 0x09) { // LONG / INT24
      const v = u ? buf.readUInt32LE(off) : buf.readInt32LE(off);
      return { val: String(v), off: off + 4, truncated: false };
    }
    if (t === 0x08) { // LONGLONG
      const v = u ? buf.readBigUInt64LE(off) : buf.readBigInt64LE(off);
      return { val: v.toString(), off: off + 8, truncated: false };
    }
    if (t === 0x04) { // FLOAT
      return { val: String(buf.readFloatLE(off)), off: off + 4, truncated: false };
    }
    if (t === 0x05) { // DOUBLE
      return { val: String(buf.readDoubleLE(off)), off: off + 8, truncated: false };
    }
    if (t === 0x0a || t === 0x0c || t === 0x07) { // DATE / DATETIME / TIMESTAMP
      const len = buf[off++];
      if (len === 0) return { val: t === 0x0a ? '0000-00-00' : '0000-00-00 00:00:00', off, truncated: false };
      const yr = buf.readUInt16LE(off);
      const mo = buf[off + 2];
      const dy = buf[off + 3];
      let s = pad4(yr) + '-' + pad2(mo) + '-' + pad2(dy);
      if (len >= 7) {
        s += ' ' + pad2(buf[off + 4]) + ':' + pad2(buf[off + 5]) + ':' + pad2(buf[off + 6]);
      }
      if (len >= 11) {
        const us = buf.readUInt32LE(off + 7);
        if (us > 0) s += '.' + pad6(us);
      }
      return { val: s, off: off + len, truncated: false };
    }
    if (t === 0x0b) { // TIME
      const len = buf[off++];
      if (len === 0) return { val: '00:00:00', off, truncated: false };
      const neg = buf[off] === 1;
      const days = buf.readUInt32LE(off + 1);
      const hrs = days * 24 + buf[off + 5];
      const mins = buf[off + 6];
      const secs = buf[off + 7];
      let s = (neg ? '-' : '') + pad2(hrs) + ':' + pad2(mins) + ':' + pad2(secs);
      if (len >= 12) {
        const us = buf.readUInt32LE(off + 8);
        if (us > 0) s += '.' + pad6(us);
      }
      return { val: s, off: off + len, truncated: false };
    }
    const raw = mysqlReadLenEncBytes(buf, off);
    if (raw.val === null) return { val: null, off: raw.off, truncated: false };
    if (col.isBinary) {
      const enc = encodeBinaryCell(raw.val, previewBytes);
      return { val: enc, off: raw.off, truncated: enc.truncated };
    }
    const dec = truncateUtf8(raw.val.toString('utf8'), previewBytes);
    return { val: dec.text, off: raw.off, truncated: dec.truncated };
  }

  async queryPrepared(sql, params, maxRows, previewBytes, byteBudget, deadline, bufferRemaining) {
    // 1. COM_STMT_PREPARE (0x16)
    await this.writePacket(Buffer.concat([Buffer.from([0x16]), Buffer.from(sql, 'utf8')]), deadline, true);
    const prep = await this.readPacket(deadline);
    if (prep[0] === 0xff) throw this.parseErrPacket(prep);
    if (prep[0] !== 0x00 || prep.length < 12) throw dbErr('exec_failed', 'unexpected COM_STMT_PREPARE response');

    const stmtId = prep.readUInt32LE(1);
    const numCols = prep.readUInt16LE(5);
    const numParams = prep.readUInt16LE(7);

    if (numParams > 0) {
      for (let i = 0; i < numParams; i++) await this.readPacket(deadline);
      if (!this.deprecateEof) await this.readPacket(deadline);
    }
    if (numCols > 0) {
      for (let i = 0; i < numCols; i++) await this.readPacket(deadline);
      if (!this.deprecateEof) await this.readPacket(deadline);
    }

    try {
      // 2. COM_STMT_EXECUTE (0x17)
      const head = Buffer.allocUnsafe(10);
      head[0] = 0x17;
      head.writeUInt32LE(stmtId, 1);
      head[5] = 0x00; // CURSOR_TYPE_NO_CURSOR
      head.writeUInt32LE(1, 6); // iteration_count
      const parts = [head];

      if (numParams > 0) {
        const nullMapLen = Math.floor((numParams + 7) / 8);
        const nullMap = Buffer.alloc(nullMapLen);
        const typesBuf = Buffer.alloc(numParams * 2);
        const vals = [];

        for (let i = 0; i < numParams; i++) {
          const item = i < params.length ? params[i] : { k: 'null', v: null };
          const kind = argStr(item, 'k', 'text').toLowerCase();
          const val = item ? item.v : null;
          if (kind === 'null' || val === null || val === undefined) {
            nullMap[i >> 3] |= (1 << (i & 7));
            typesBuf[i * 2] = 0x06; // MYSQL_TYPE_NULL
            typesBuf[i * 2 + 1] = 0x00;
            continue;
          }
          if (kind === 'int') {
            let bi = null;
            try { bi = BigInt(String(val).trim()); } catch (_) { bi = null; }
            if (bi !== null && bi >= -9223372036854775808n && bi <= 9223372036854775807n) {
              typesBuf[i * 2] = 0x08; // LONGLONG
              const b = Buffer.allocUnsafe(8);
              b.writeBigInt64LE(bi, 0);
              vals.push(b);
            } else {
              typesBuf[i * 2] = 0xfd; // VAR_STRING
              const sb = Buffer.from(String(val), 'utf8');
              vals.push(mysqlWriteLenEncInt(sb.length), sb);
            }
          } else if (kind === 'float') {
            typesBuf[i * 2] = 0x05; // DOUBLE
            const b = Buffer.allocUnsafe(8);
            b.writeDoubleLE(Number(val), 0);
            vals.push(b);
          } else if (kind === 'bool') {
            typesBuf[i * 2] = 0x01; // TINY
            const bv = (val === true || val === 1 || val === '1' || String(val).toLowerCase() === 'true') ? 1 : 0;
            vals.push(Buffer.from([bv]));
          } else if (kind === 'binary') {
            typesBuf[i * 2] = 0xfb; // LONG_BLOB
            const bb = decodeParamBytes(val);
            vals.push(mysqlWriteLenEncInt(bb.length), bb);
          } else {
            typesBuf[i * 2] = 0xfd; // VAR_STRING
            const sb = Buffer.isBuffer(val) ? val : Buffer.from(String(val), 'utf8');
            vals.push(mysqlWriteLenEncInt(sb.length), sb);
          }
        }
        parts.push(nullMap, Buffer.from([0x01]), typesBuf, ...vals);
      }

      await this.writePacket(Buffer.concat(parts), deadline, true);
      const first = await this.readPacket(deadline);
      if (first[0] === 0xff) throw this.parseErrPacket(first);
      if (first[0] === 0x00) {
        const ok = this.parseOkPacket(first);
        await this._drainMoreResults(deadline);
        return {
          kind: 'update',
          affected_rows: ok.affectedRows,
          warnings: ok.warnings > 0 ? ['server warnings: ' + ok.warnings] : [],
        };
      }

      const colCount = mysqlReadLenEncInt(first, 0).val || 0;
      const cols = [];
      for (let i = 0; i < colCount; i++) {
        cols.push(this._parseColumnDef(await this.readPacket(deadline)));
      }
      if (!this.deprecateEof) {
        const eof = await this.readPacket(deadline);
        if (eof[0] === 0xff) throw this.parseErrPacket(eof);
      }

      const colMetas = cols.map((c) => c.meta);
      const rows = [];
      const bufferedRows = [];
      let bufferedBytes = 0;
      let bufferLimitHit = false;
      let hasMore = false;
      let truncated = false;
      let budgetExhausted = false;
      let firstRowTooLarge = false;
      let approxBytes = 640 + Buffer.byteLength(JSON.stringify(colMetas), 'utf8');
      const nullMapBytes = Math.floor((colCount + 7 + 2) / 8);

      while (true) {
        const rp = await this.readPacket(deadline);
        if (rp[0] === 0xff) throw this.parseErrPacket(rp);
        if (this._isEofPacket(rp)) {
          if (this.deprecateEof) this.parseOkPacket(rp);
          else if (rp.length >= 5) this.statusFlags = rp.readUInt16LE(3);
          break;
        }
        if (firstRowTooLarge) {
          hasMore = true;
          continue;
        }
        const overflowing = maxRows === 0 || rows.length >= maxRows || budgetExhausted;
        if (overflowing && !bufferRemaining) {
          hasMore = true;
          continue;
        }
        if (overflowing && bufferRemaining && (bufferedRows.length >= MYSQL_CURSOR_MAX_ROWS || bufferedBytes >= MYSQL_CURSOR_MAX_BYTES)) {
          hasMore = true;
          bufferLimitHit = true;
          truncated = true;
          continue;
        }
        let off = 1 + nullMapBytes;
        const row = new Array(colCount);
        for (let i = 0; i < colCount; i++) {
          const bytePos = 1 + ((i + 2) >> 3);
          const bitPos = (i + 2) & 7;
          if ((rp[bytePos] & (1 << bitPos)) !== 0) {
            row[i] = null;
          } else {
            const dec = this._decodeBinaryField(rp, off, cols[i], previewBytes);
            off = dec.off;
            if (dec.truncated) truncated = true;
            row[i] = dec.val;
          }
        }
        const rb = Buffer.byteLength(JSON.stringify(row), 'utf8') + 2;
        if (overflowing) {
          hasMore = true;
          if (bufferedRows.length < MYSQL_CURSOR_MAX_ROWS && bufferedBytes + rb <= MYSQL_CURSOR_MAX_BYTES) {
            bufferedRows.push(row);
            bufferedBytes += rb;
          } else {
            bufferLimitHit = true;
            truncated = true;
          }
          continue;
        }
        if (approxBytes + rb > byteBudget) {
          if (rows.length === 0) {
            firstRowTooLarge = true;
            hasMore = true;
            budgetExhausted = true;
            continue;
          }
          hasMore = true;
          truncated = true;
          budgetExhausted = true;
          if (bufferRemaining) {
            if (bufferedRows.length < MYSQL_CURSOR_MAX_ROWS && bufferedBytes + rb <= MYSQL_CURSOR_MAX_BYTES) {
              bufferedRows.push(row);
              bufferedBytes += rb;
            } else {
              bufferLimitHit = true;
            }
          }
          continue;
        }
        rows.push(row);
        approxBytes += rb;
      }
      await this._drainMoreResults(deadline);
      if (firstRowTooLarge) {
        throw dbErr('result_too_large', 'single row exceeds response byte budget (' + byteBudget + ' bytes)');
      }
      const out = {
        kind: 'rows',
        columns: colMetas,
        rows,
        row_count: rows.length,
        has_more: hasMore,
        truncated,
        budget_exhausted: budgetExhausted,
      };
      if (bufferRemaining) {
        out._bufferedRows = bufferedRows;
        out._bufferLimitHit = bufferLimitHit;
      }
      return out;
    } finally {
      // COM_STMT_CLOSE (0x19) has no server reply
      if (this.stream && !this.stream.closed) {
        const cl = Buffer.allocUnsafe(5);
        cl[0] = 0x19;
        cl.writeUInt32LE(stmtId, 1);
        try { await this.writePacket(cl, Math.max(deadline, Date.now() + 1000), true); } catch (_) {}
      }
    }
  }
}

async function openMysqlConn(spec, deadline) {
  const stream = await connectTcp(spec.host, spec.port || 3306, deadline);
  const conn = new MysqlWireConn(stream, spec);
  try {
    await conn.handshake(deadline);
    let roActual = false;
    let roCap = true;
    const warnings = [];
    if (spec.readOnly) {
      try {
        await conn.queryText('SET SESSION TRANSACTION READ ONLY', 0, 256, 4096, deadline);
        roActual = true;
      } catch (roErr) {
        roActual = false;
        roCap = false;
        warnings.push('SET SESSION TRANSACTION READ ONLY failed: ' + (roErr && roErr.message ? roErr.message : String(roErr)));
      }
    }
    for (let i = 0; i < spec.after.length; i++) {
      const stmt = spec.after[i].trim();
      if (!stmt) continue;
      try { await conn.queryText(stmt, 0, 256, 4096, deadline); } catch (_) {}
    }
    const isMaria = /mariadb/i.test(conn.serverVersion);
    return {
      conn,
      readOnly: roActual,
      warnings,
      server: {
        product: isMaria ? 'MariaDB' : 'MySQL',
        version: conn.serverVersion,
        driver: 'node-mysql-wire',
        driver_version: '1.0.0',
        backend: 'mysql_wire',
      },
      capabilities: {
        transactions_interactive: true,
        transactions_batch: true,
        cursors: true,
        cancel: true,
        ddl_extract: true,
        binary_cells: true,
        read_only_session: roCap,
        structured_mutate: true,
        meta_fallback: false,
      },
    };
  } catch (err) {
    conn.destroy();
    throw err;
  }
}

async function cancelMysqlQuery(session, deadline) {
  const targetId = session.conn && session.conn.connectionId;
  if (!targetId) throw dbErr('capability_unsupported', 'MySQL connection id unavailable');
  const helper = await openMysqlConn(Object.assign({}, session.spec, { readOnly: false, after: [] }), deadline);
  try {
    await helper.conn.queryText('KILL QUERY ' + String(targetId), 0, 256, 4096, deadline);
  } finally {
    helper.conn.destroy();
  }
}

// ============================================================================
// PostgreSQL Wire v3 Client (pg_wire)
// ============================================================================

const PG_OID_MAP = {
  16: { kind: 'bool', native: 'bool' },
  17: { kind: 'binary', native: 'bytea' },
  18: { kind: 'text', native: 'char' },
  19: { kind: 'text', native: 'name' },
  20: { kind: 'int', native: 'int8' },
  21: { kind: 'int', native: 'int2' },
  23: { kind: 'int', native: 'int4' },
  25: { kind: 'text', native: 'text' },
  26: { kind: 'int', native: 'oid' },
  114: { kind: 'json', native: 'json' },
  700: { kind: 'float', native: 'float4' },
  701: { kind: 'float', native: 'float8' },
  790: { kind: 'decimal', native: 'money' },
  1042: { kind: 'text', native: 'bpchar' },
  1043: { kind: 'text', native: 'varchar' },
  1082: { kind: 'date', native: 'date' },
  1083: { kind: 'time', native: 'time' },
  1114: { kind: 'timestamp', native: 'timestamp' },
  1184: { kind: 'timestamp_tz', native: 'timestamptz' },
  1186: { kind: 'text', native: 'interval' },
  1266: { kind: 'time', native: 'timetz' },
  1560: { kind: 'text', native: 'bit' },
  1562: { kind: 'text', native: 'varbit' },
  1700: { kind: 'decimal', native: 'numeric' },
  2950: { kind: 'uuid', native: 'uuid' },
  3802: { kind: 'json', native: 'jsonb' },
  1000: { kind: 'array', native: '_bool' },
  1001: { kind: 'array', native: '_bytea' },
  1005: { kind: 'array', native: '_int2' },
  1007: { kind: 'array', native: '_int4' },
  1009: { kind: 'array', native: '_text' },
  1014: { kind: 'array', native: '_bpchar' },
  1015: { kind: 'array', native: '_varchar' },
  1016: { kind: 'array', native: '_int8' },
  1021: { kind: 'array', native: '_float4' },
  1022: { kind: 'array', native: '_float8' },
  1231: { kind: 'array', native: '_numeric' },
  2951: { kind: 'array', native: '_uuid' },
  3807: { kind: 'array', native: '_jsonb' },
};

function pgDecodeBytea(str) {
  if (str.startsWith('\\x') || str.startsWith('\\X')) {
    return Buffer.from(str.slice(2), 'hex');
  }
  const bytes = [];
  for (let i = 0; i < str.length; i++) {
    if (str[i] === '\\' && i + 1 < str.length) {
      if (str[i + 1] === '\\') {
        bytes.push(0x5c);
        i++;
      } else if (i + 3 < str.length && /^[0-7]{3}$/.test(str.slice(i + 1, i + 4))) {
        bytes.push(parseInt(str.slice(i + 1, i + 4), 8));
        i += 3;
      } else {
        bytes.push(str.charCodeAt(i) & 0xff);
      }
    } else {
      bytes.push(str.charCodeAt(i) & 0xff);
    }
  }
  return Buffer.from(bytes);
}

function pgMsg(typeChar, payload) {
  const b = Buffer.allocUnsafe(5 + payload.length);
  b[0] = typeChar.charCodeAt(0);
  b.writeInt32BE(4 + payload.length, 1);
  payload.copy(b, 5);
  return b;
}

function pgParseErrorFields(buf) {
  const fields = {};
  let off = 0;
  while (off < buf.length && buf[off] !== 0) {
    const code = String.fromCharCode(buf[off++]);
    const end = buf.indexOf(0, off);
    if (end < 0) break;
    fields[code] = buf.toString('utf8', off, end);
    off = end + 1;
  }
  let msg = fields.M || 'PostgreSQL error';
  if (fields.D) msg += ' (' + fields.D + ')';
  if (fields.H) msg += ' [Hint: ' + fields.H + ']';
  const err = new Error(msg);
  err.sqlState = fields.C || '';
  const mapped = mapSqlError(err);
  return dbErr(mapped.code, mapped.message, mapped.sqlState, '');
}

function pgParseAffected(tag) {
  if (!tag) return 0;
  const m = /(?:INSERT\s+\d+|UPDATE|DELETE|MOVE|FETCH|COPY|MERGE)\s+(\d+)/i.exec(tag);
  return m ? parseInt(m[1], 10) : 0;
}

function parseScramAttrs(str) {
  const out = {};
  const parts = str.split(',');
  for (let i = 0; i < parts.length; i++) {
    const eq = parts[i].indexOf('=');
    if (eq > 0) out[parts[i].slice(0, eq)] = parts[i].slice(eq + 1);
  }
  return out;
}

class PgWireConn {
  constructor(stream, spec) {
    this.stream = stream;
    this.spec = spec;
    this.params = {};
    this.backendPid = 0;
    this.secretKey = 0;
    this.txStatus = 'I'; // I=idle, T=in tx, E=failed tx
    this.unsyncedCursor = null;
    this.stmtSeq = 0;
  }

  destroy() {
    if (this.stream) {
      this.stream.destroy();
      this.stream = null;
    }
  }

  txStateName() {
    if (this.txStatus === 'T') return 'active';
    if (this.txStatus === 'E') return 'failed';
    return 'none';
  }

  async readMsg(deadline) {
    const hdr = await this.stream.readExact(5, deadline);
    const type = String.fromCharCode(hdr[0]);
    const len = hdr.readInt32BE(1);
    const body = len > 4 ? await this.stream.readExact(len - 4, deadline) : Buffer.alloc(0);
    return { type, body };
  }

  async startup(deadline) {
    let sslMode = propStr(this.spec.props, ['ssl_mode', 'sslmode', 'sslMode'], 'prefer').toLowerCase().replace(/_/g, '-');
    const tlsVerifyProp = propStr(this.spec.props, ['tls_verify', 'ssl_verify'], '').toLowerCase();
    if (sslMode === 'disabled' || sslMode === 'off' || sslMode === 'false' || sslMode === 'none') sslMode = 'disable';
    else if (sslMode === 'preferred') sslMode = 'prefer';
    else if (sslMode === 'required') sslMode = 'require';
    else if (sslMode === 'verify-identity') sslMode = 'verify-full';
    if ((tlsVerifyProp === 'true' || tlsVerifyProp === '1') && (sslMode === 'prefer' || sslMode === 'require')) {
      sslMode = 'verify-full';
    }
    const wantSsl = sslMode !== 'disable';
    const requireSsl = sslMode === 'require' || sslMode === 'verify-ca' || sslMode === 'verify-full';

    if (wantSsl) {
      if (requireSsl && !tlsMod) {
        throw dbErr('tls_failed', 'Node connector does not allow tls module; re-bootstrap connector');
      }
      if (tlsMod) {
        const caBuf = loadTlsCaCert(this.spec.props);
        const sslReq = Buffer.allocUnsafe(8);
        sslReq.writeInt32BE(8, 0);
        sslReq.writeInt32BE(80877103, 4);
        await this.stream.write(sslReq, deadline);
        const ans = await this.stream.readExact(1, deadline);
        if (ans[0] === 0x53) { // 'S'
          const rejectUnauthorized = tlsVerifyProp === 'false' || tlsVerifyProp === '0'
            ? false
            : (sslMode === 'verify-ca' || sslMode === 'verify-full');
          const tlsOpts = {
            rejectUnauthorized,
          };
          if (caBuf) tlsOpts.ca = caBuf;
          if (this.spec.host && !net.isIP(this.spec.host)) tlsOpts.servername = this.spec.host;
          if (sslMode === 'verify-ca') tlsOpts.checkServerIdentity = () => undefined;
          await this.stream.upgradeTls(tlsOpts, deadline);
        } else if (requireSsl) {
          throw dbErr('tls_failed', 'PostgreSQL server does not support SSL (sslmode=' + sslMode + ')');
        }
      }
    }

    const clientEncoding = pgClientEncodingForCharset(propStr(this.spec.props, ['charset', 'client_encoding'], 'UTF8'));
    const kv = [
      'user', this.spec.user || 'postgres',
      'database', this.spec.database || this.spec.user || 'postgres',
      'client_encoding', clientEncoding,
    ];
    const pgAppName = propStr(this.spec.props, ['ApplicationName', 'application_name'], '');
    if (pgAppName) kv.push('application_name', pgAppName);
    const parts = [Buffer.from([0, 3, 0, 0])];
    for (let i = 0; i < kv.length; i++) {
      parts.push(Buffer.from(kv[i], 'utf8'), Buffer.from([0]));
    }
    parts.push(Buffer.from([0]));
    const body = Buffer.concat(parts);
    const lenBuf = Buffer.allocUnsafe(4);
    lenBuf.writeInt32BE(4 + body.length, 0);
    await this.stream.write(Buffer.concat([lenBuf, body]), deadline);

    let scramState = null;

    while (true) {
      const msg = await this.readMsg(deadline);
      if (msg.type === 'E') {
        const err = pgParseErrorFields(msg.body);
        throw err;
      }
      if (msg.type === 'S') {
        const kEnd = msg.body.indexOf(0);
        if (kEnd > 0) {
          const k = msg.body.toString('utf8', 0, kEnd);
          const vEnd = msg.body.indexOf(0, kEnd + 1);
          const v = msg.body.toString('utf8', kEnd + 1, vEnd >= 0 ? vEnd : msg.body.length);
          this.params[k] = v;
        }
        continue;
      }
      if (msg.type === 'K') {
        if (msg.body.length >= 8) {
          this.backendPid = msg.body.readInt32BE(0);
          this.secretKey = msg.body.readInt32BE(4);
        }
        continue;
      }
      if (msg.type === 'Z') {
        this.txStatus = String.fromCharCode(msg.body[0]);
        return;
      }
      if (msg.type === 'N') continue;
      if (msg.type === 'R') {
        const authType = msg.body.readInt32BE(0);
        if (authType === 0) continue;
        if (authType === 3) {
          const pw = Buffer.concat([Buffer.from(this.spec.pass || '', 'utf8'), Buffer.from([0])]);
          await this.stream.write(pgMsg('p', pw), deadline);
          continue;
        }
        if (authType === 5) {
          const salt = msg.body.subarray(4, 8);
          const inner = crypto.createHash('md5').update(this.spec.pass || '', 'utf8').update(this.spec.user || '', 'utf8').digest('hex');
          const outer = 'md5' + crypto.createHash('md5').update(inner, 'ascii').update(salt).digest('hex');
          await this.stream.write(pgMsg('p', Buffer.concat([Buffer.from(outer, 'ascii'), Buffer.from([0])])), deadline);
          continue;
        }
        if (authType === 10) {
          const mechs = [];
          let off = 4;
          while (off < msg.body.length && msg.body[off] !== 0) {
            const end = msg.body.indexOf(0, off);
            if (end < 0) break;
            mechs.push(msg.body.toString('ascii', off, end));
            off = end + 1;
          }
          if (!mechs.includes('SCRAM-SHA-256')) {
            throw dbErr('auth_failed', 'unsupported PostgreSQL SASL mechanisms: ' + mechs.join(','));
          }
          const clientNonce = crypto.randomBytes(18).toString('base64');
          const clientFirstBare = 'n=,r=' + clientNonce;
          const clientFirst = 'n,,' + clientFirstBare;
          scramState = { clientNonce, clientFirstBare };
          const mechBuf = Buffer.from('SCRAM-SHA-256\0', 'ascii');
          const cfBuf = Buffer.from(clientFirst, 'utf8');
          const cfLen = Buffer.allocUnsafe(4);
          cfLen.writeInt32BE(cfBuf.length, 0);
          await this.stream.write(pgMsg('p', Buffer.concat([mechBuf, cfLen, cfBuf])), deadline);
          continue;
        }
        if (authType === 11) {
          if (!scramState) throw dbErr('auth_failed', 'unexpected SCRAM continue');
          const serverFirst = msg.body.toString('utf8', 4);
          const attrs = parseScramAttrs(serverFirst);
          if (!attrs.r || !attrs.r.startsWith(scramState.clientNonce) || !attrs.s || !attrs.i) {
            throw dbErr('auth_failed', 'invalid SCRAM-SHA-256 server-first message');
          }
          const iter = parseInt(attrs.i, 10);
          if (!Number.isFinite(iter) || iter < 1 || iter > 1000000) {
            throw dbErr('auth_failed', 'invalid SCRAM iteration count');
          }
          const salt = Buffer.from(attrs.s, 'base64');
          const saltedPassword = crypto.pbkdf2Sync(Buffer.from(this.spec.pass || '', 'utf8'), salt, iter, 32, 'sha256');
          const clientKey = crypto.createHmac('sha256', saltedPassword).update('Client Key').digest();
          const storedKey = sha256(clientKey);
          const clientFinalNoProof = 'c=biws,r=' + attrs.r;
          const authMsg = scramState.clientFirstBare + ',' + serverFirst + ',' + clientFinalNoProof;
          const clientSig = crypto.createHmac('sha256', storedKey).update(authMsg, 'utf8').digest();
          const clientProof = xorBuf(clientKey, clientSig);
          const serverKey = crypto.createHmac('sha256', saltedPassword).update('Server Key').digest();
          scramState.expectedServerSig = crypto.createHmac('sha256', serverKey).update(authMsg, 'utf8').digest();
          const clientFinal = clientFinalNoProof + ',p=' + clientProof.toString('base64');
          await this.stream.write(pgMsg('p', Buffer.from(clientFinal, 'utf8')), deadline);
          continue;
        }
        if (authType === 12) {
          if (!scramState || !scramState.expectedServerSig) throw dbErr('auth_failed', 'unexpected SCRAM final');
          const serverFinal = msg.body.toString('utf8', 4);
          const attrs = parseScramAttrs(serverFinal);
          if (!attrs.v) throw dbErr('auth_failed', 'missing SCRAM server signature');
          const gotSig = Buffer.from(attrs.v, 'base64');
          if (gotSig.length !== scramState.expectedServerSig.length || !crypto.timingSafeEqual(gotSig, scramState.expectedServerSig)) {
            throw dbErr('auth_failed', 'SCRAM-SHA-256 server signature mismatch');
          }
          continue;
        }
        throw dbErr('auth_failed', 'unsupported PostgreSQL authentication type: ' + authType);
      }
    }
  }

  async _closeUnsyncedCursorIfAny(session, deadline) {
    if (this.pendingClosePortals && this.pendingClosePortals.length > 0) {
      const pending = this.pendingClosePortals.splice(0, this.pendingClosePortals.length);
      for (let i = 0; i < pending.length; i++) {
        try {
          await this._closePortalAndSync(pending[i].portalName, pending[i].stmtName, deadline);
        } catch (_) {}
      }
    }
    if (!this.unsyncedCursor) return;
    const cur = this.unsyncedCursor;
    this.unsyncedCursor = null;
    if (session && session.cursors) session.cursors.delete(cur.qid);
    await this._closePortalAndSync(cur.portalName, cur.stmtName, deadline);
  }

  async _closePortalAndSync(portalName, stmtName, deadline) {
    const parts = [];
    if (portalName) parts.push(pgMsg('C', Buffer.concat([Buffer.from('P', 'ascii'), Buffer.from(portalName, 'utf8'), Buffer.from([0])])));
    if (stmtName) parts.push(pgMsg('C', Buffer.concat([Buffer.from('S', 'ascii'), Buffer.from(stmtName, 'utf8'), Buffer.from([0])])));
    parts.push(pgMsg('S', Buffer.alloc(0)));
    await this.stream.write(Buffer.concat(parts), deadline);
    while (true) {
      const m = await this.readMsg(deadline);
      if (m.type === 'Z') {
        this.txStatus = String.fromCharCode(m.body[0]);
        return;
      }
    }
  }

  async simpleQuery(sql, maxRows, previewBytes, byteBudget, deadline) {
    await this.stream.write(pgMsg('Q', Buffer.concat([Buffer.from(sql, 'utf8'), Buffer.from([0])])), deadline);
    let cols = null;
    const rows = [];
    let hasMore = false;
    let truncated = false;
    let budgetExhausted = false;
    let firstRowTooLarge = false;
    let approxBytes = 640;
    let affected = 0;
    let hasRows = false;
    let queryErr = null;
    const warnings = [];

    while (true) {
      const m = await this.readMsg(deadline);
      if (m.type === 'T') {
        cols = this._parseRowDescription(m.body);
        hasRows = true;
        approxBytes = 640 + Buffer.byteLength(JSON.stringify(cols.map((c) => c.meta)), 'utf8');
      } else if (m.type === 'D') {
        if (!cols) continue;
        if (firstRowTooLarge || maxRows === 0 || rows.length >= maxRows || budgetExhausted) {
          hasMore = true;
          continue;
        }
        const parsed = this._parseDataRow(m.body, cols, previewBytes);
        if (parsed.truncated) truncated = true;
        const rb = Buffer.byteLength(JSON.stringify(parsed.row), 'utf8') + 2;
        if (approxBytes + rb > byteBudget) {
          if (rows.length === 0) {
            firstRowTooLarge = true;
            hasMore = true;
            budgetExhausted = true;
            continue;
          }
          hasMore = true;
          truncated = true;
          budgetExhausted = true;
          continue;
        }
        rows.push(parsed.row);
        approxBytes += rb;
      } else if (m.type === 'C') {
        const tag = m.body.toString('utf8', 0, Math.max(0, m.body.length - 1));
        affected = pgParseAffected(tag);
      } else if (m.type === 'E') {
        queryErr = pgParseErrorFields(m.body);
      } else if (m.type === 'N') {
        const f = pgParseErrorFields(m.body);
        warnings.push(f.message);
      } else if (m.type === 'Z') {
        this.txStatus = String.fromCharCode(m.body[0]);
        break;
      }
    }
    if (queryErr) throw queryErr;
    if (firstRowTooLarge) {
      throw dbErr('result_too_large', 'single row exceeds response byte budget (' + byteBudget + ' bytes)');
    }
    if (hasRows) {
      return {
        kind: 'rows',
        columns: cols.map((c) => c.meta),
        rows,
        row_count: rows.length,
        has_more: hasMore,
        truncated,
        budget_exhausted: budgetExhausted,
        warnings,
      };
    }
    return { kind: 'update', affected_rows: affected, warnings };
  }

  _parseRowDescription(buf) {
    const count = buf.readInt16BE(0);
    let off = 2;
    const cols = [];
    for (let i = 0; i < count; i++) {
      const nameEnd = buf.indexOf(0, off);
      const name = buf.toString('utf8', off, nameEnd);
      off = nameEnd + 1;
      off += 4; // table oid
      off += 2; // attr num
      const typeOid = buf.readInt32BE(off); off += 4;
      off += 2; // type size
      const typeMod = buf.readInt32BE(off); off += 4;
      off += 2; // format code
      const mapped = PG_OID_MAP[typeOid] || { kind: 'text', native: 'oid:' + typeOid };
      let precision = 0;
      let scale = 0;
      if (typeOid === 1700 && typeMod > 4) {
        precision = ((typeMod - 4) >> 16) & 0xffff;
        scale = (typeMod - 4) & 0xffff;
      } else if ((typeOid === 1042 || typeOid === 1043) && typeMod > 4) {
        precision = typeMod - 4;
      }
      cols.push({
        meta: {
          name,
          label: name,
          kind: mapped.kind,
          native_type: mapped.native,
          precision,
          scale,
          nullable: true,
          schema: '',
          table: '',
        },
        typeOid,
        isBinary: typeOid === 17,
      });
    }
    return cols;
  }

  _parseDataRow(buf, cols, previewBytes) {
    const count = buf.readInt16BE(0);
    let off = 2;
    const row = new Array(count);
    let truncated = false;
    for (let i = 0; i < count; i++) {
      const len = buf.readInt32BE(off); off += 4;
      if (len < 0) {
        row[i] = null;
        continue;
      }
      const raw = buf.subarray(off, off + len);
      off += len;
      if (cols[i] && cols[i].isBinary) {
        const bytes = pgDecodeBytea(raw.toString('utf8'));
        const enc = encodeBinaryCell(bytes, previewBytes);
        if (enc.truncated) truncated = true;
        row[i] = enc;
      } else {
        const dec = truncateUtf8(raw.toString('utf8'), previewBytes);
        if (dec.truncated) truncated = true;
        row[i] = dec.text;
      }
    }
    return { row, truncated };
  }

  async extendedQuery(session, sql, params, maxRows, previewBytes, byteBudget, allowCursor, deadline) {
    await this._closeUnsyncedCursorIfAny(session, deadline);
    const idNum = ++this.stmtSeq;
    const stmtName = 's' + idNum;
    const portalName = 'p' + idNum;

    // Parse
    const parseParts = [
      Buffer.from(stmtName, 'utf8'), Buffer.from([0]),
      Buffer.from(sql, 'utf8'), Buffer.from([0]),
    ];
    const oidCountBuf = Buffer.allocUnsafe(2);
    oidCountBuf.writeInt16BE(params.length, 0);
    parseParts.push(oidCountBuf);
    for (let i = 0; i < params.length; i++) {
      const b = Buffer.allocUnsafe(4);
      const kind = argStr(params[i], 'k', 'text').toLowerCase();
      b.writeInt32BE(kind === 'binary' ? 17 : 0, 0);
      parseParts.push(b);
    }

    // Bind
    const bindParts = [
      Buffer.from(portalName, 'utf8'), Buffer.from([0]),
      Buffer.from(stmtName, 'utf8'), Buffer.from([0]),
    ];
    const pFmtCount = Buffer.allocUnsafe(2);
    pFmtCount.writeInt16BE(params.length, 0);
    bindParts.push(pFmtCount);
    for (let i = 0; i < params.length; i++) {
      const b = Buffer.allocUnsafe(2);
      const kind = argStr(params[i], 'k', 'text').toLowerCase();
      b.writeInt16BE(kind === 'binary' ? 1 : 0, 0);
      bindParts.push(b);
    }
    const pValCount = Buffer.allocUnsafe(2);
    pValCount.writeInt16BE(params.length, 0);
    bindParts.push(pValCount);
    for (let i = 0; i < params.length; i++) {
      const item = params[i];
      const kind = argStr(item, 'k', 'text').toLowerCase();
      const val = item ? item.v : null;
      if (kind === 'null' || val === null || val === undefined) {
        const b = Buffer.allocUnsafe(4);
        b.writeInt32BE(-1, 0);
        bindParts.push(b);
      } else if (kind === 'binary') {
        const raw = decodeParamBytes(val);
        const lb = Buffer.allocUnsafe(4);
        lb.writeInt32BE(raw.length, 0);
        bindParts.push(lb, raw);
      } else if (kind === 'bool') {
        const bv = (val === true || val === 1 || val === '1' || String(val).toLowerCase() === 'true') ? 'true' : 'false';
        const raw = Buffer.from(bv, 'ascii');
        const lb = Buffer.allocUnsafe(4);
        lb.writeInt32BE(raw.length, 0);
        bindParts.push(lb, raw);
      } else {
        const raw = Buffer.isBuffer(val) ? val : Buffer.from(String(val), 'utf8');
        const lb = Buffer.allocUnsafe(4);
        lb.writeInt32BE(raw.length, 0);
        bindParts.push(lb, raw);
      }
    }
    // Result formats: 0 (all text)
    bindParts.push(Buffer.from([0, 0]));

    // Describe Portal
    const descPayload = Buffer.concat([Buffer.from('P', 'ascii'), Buffer.from(portalName, 'utf8'), Buffer.from([0])]);

    // Execute(portal, maxRows + 1) so exact has_more is known without holding empty portals
    const execMax = maxRows === 0 ? 1 : maxRows + 1;
    const execPayload = Buffer.allocUnsafe(portalName.length + 5);
    execPayload.write(portalName, 0, 'utf8');
    execPayload[portalName.length] = 0;
    execPayload.writeInt32BE(execMax, portalName.length + 1);

    const useFlush = allowCursor && maxRows > 0;
    const wire = Buffer.concat([
      pgMsg('P', Buffer.concat(parseParts)),
      pgMsg('B', Buffer.concat(bindParts)),
      pgMsg('D', descPayload),
      pgMsg('E', execPayload),
      useFlush ? pgMsg('H', Buffer.alloc(0)) : pgMsg('S', Buffer.alloc(0)),
    ]);
    await this.stream.write(wire, deadline);

    let cols = null;
    let hasRows = false;
    const rawRows = [];
    let truncated = false;
    let suspended = false;
    let affected = 0;
    let queryErr = null;
    const warnings = [];

    while (true) {
      const m = await this.readMsg(deadline);
      if (m.type === '1' || m.type === '2' || m.type === 't' || m.type === 'n') {
        continue;
      }
      if (m.type === 'T') {
        cols = this._parseRowDescription(m.body);
        hasRows = true;
      } else if (m.type === 'D') {
        if (cols && maxRows > 0) {
          const parsed = this._parseDataRow(m.body, cols, previewBytes);
          if (parsed.truncated) truncated = true;
          rawRows.push(parsed.row);
        }
      } else if (m.type === 's') { // PortalSuspended
        suspended = true;
        if (useFlush) break;
      } else if (m.type === 'C') { // CommandComplete
        const tag = m.body.toString('utf8', 0, Math.max(0, m.body.length - 1));
        affected = pgParseAffected(tag);
        if (useFlush) break;
      } else if (m.type === 'I') { // EmptyQueryResponse
        if (useFlush) break;
      } else if (m.type === 'N') {
        warnings.push(pgParseErrorFields(m.body).message);
      } else if (m.type === 'E') {
        queryErr = pgParseErrorFields(m.body);
        if (useFlush) {
          await this.stream.write(pgMsg('S', Buffer.alloc(0)), deadline);
          while (true) {
            const d = await this.readMsg(deadline);
            if (d.type === 'Z') {
              this.txStatus = String.fromCharCode(d.body[0]);
              break;
            }
          }
          break;
        }
      } else if (m.type === 'Z') {
        this.txStatus = String.fromCharCode(m.body[0]);
        break;
      }
    }

    if (queryErr) throw queryErr;

    if (!hasRows) {
      if (useFlush) await this._closePortalAndSync(portalName, stmtName, deadline);
      else await this._closePortalAndSync(portalName, stmtName, deadline);
      return { kind: 'update', affected_rows: affected, warnings };
    }

    const baseRes = {
      kind: 'rows',
      columns: cols.map((c) => c.meta),
      rows: [],
      row_count: 0,
      has_more: false,
      truncated,
      budget_exhausted: false,
      warnings,
    };

    let pageRows = rawRows;
    let extraOverflow = [];
    if (maxRows > 0 && pageRows.length > maxRows) {
      extraOverflow = pageRows.slice(maxRows);
      pageRows = pageRows.slice(0, maxRows);
    }

    const budgeted = enforceBudgetOnRows(baseRes, pageRows, byteBudget);
    if (pageRows.length > 0 && budgeted.rows.length === 0 && budgeted.budgetExhausted) {
      await this._closePortalAndSync(portalName, stmtName, deadline);
      throw dbErr('result_too_large', 'single row exceeds response byte budget (' + byteBudget + ' bytes)');
    }
    const combinedOverflow = budgeted.overflow.concat(extraOverflow);
    const hasMore = suspended || combinedOverflow.length > 0 || (maxRows === 0 && rawRows.length > 0);
    if (budgeted.budgetExhausted) truncated = true;

    let qid = '';
    if (allowCursor && hasMore && session) {
      qid = 'c' + (++cursorSeq);
      const curObj = {
        qid,
        portalName,
        stmtName,
        cols,
        previewBytes,
        lookahead: combinedOverflow,
        portalExhausted: !suspended,
        synced: false,
        lastUsed: Date.now(),
      };
      if (this.txStatus === 'T' && useFlush) {
        await this.stream.write(pgMsg('S', Buffer.alloc(0)), deadline);
        while (true) {
          const z = await this.readMsg(deadline);
          if (z.type === 'Z') {
            this.txStatus = String.fromCharCode(z.body[0]);
            break;
          }
        }
        curObj.synced = true;
      } else if (useFlush && suspended) {
        this.unsyncedCursor = curObj;
      } else if (useFlush && !suspended) {
        await this._closePortalAndSync(portalName, stmtName, deadline);
        curObj.synced = true;
      }
      while (session.cursors.size >= MAX_CURSORS_PER_SESSION) {
        const oldestKey = session.cursors.keys().next().value;
        const oldCur = session.cursors.get(oldestKey);
        session.cursors.delete(oldestKey);
        if (oldCur && !oldCur.portalExhausted) {
          try { await this._closePortalAndSync(oldCur.portalName, oldCur.stmtName, deadline); } catch (_) {}
        }
      }
      session.cursors.set(qid, curObj);
    } else if (useFlush) {
      await this._closePortalAndSync(portalName, stmtName, deadline);
    } else {
      await this._closePortalAndSync(portalName, stmtName, deadline);
    }

    return {
      kind: 'rows',
      columns: cols.map((c) => c.meta),
      rows: budgeted.rows,
      row_count: budgeted.rows.length,
      has_more: hasMore,
      cursor_id: qid || undefined,
      truncated,
      budget_exhausted: budgeted.budgetExhausted,
      warnings,
    };
  }

  async fetchCursor(session, cur, maxRows, byteBudget, deadline) {
    cur.lastUsed = Date.now();
    const collected = [];
    let truncated = false;
    while (cur.lookahead.length > 0 && collected.length < maxRows) {
      collected.push(cur.lookahead.shift());
    }

    if (collected.length < maxRows && !cur.portalExhausted) {
      const want = maxRows - collected.length;
      const execPayload = Buffer.allocUnsafe(cur.portalName.length + 5);
      execPayload.write(cur.portalName, 0, 'utf8');
      execPayload[cur.portalName.length] = 0;
      execPayload.writeInt32BE(want, cur.portalName.length + 1);
      await this.stream.write(Buffer.concat([pgMsg('E', execPayload), pgMsg('H', Buffer.alloc(0))]), deadline);

      let queryErr = null;
      while (true) {
        const m = await this.readMsg(deadline);
        if (m.type === 'D') {
          const parsed = this._parseDataRow(m.body, cur.cols, cur.previewBytes);
          if (parsed.truncated) truncated = true;
          collected.push(parsed.row);
        } else if (m.type === 's') {
          break;
        } else if (m.type === 'C') {
          cur.portalExhausted = true;
          break;
        } else if (m.type === 'E') {
          queryErr = pgParseErrorFields(m.body);
          cur.portalExhausted = true;
          await this.stream.write(pgMsg('S', Buffer.alloc(0)), deadline);
          while (true) {
            const z = await this.readMsg(deadline);
            if (z.type === 'Z') {
              this.txStatus = String.fromCharCode(z.body[0]);
              break;
            }
          }
          break;
        }
      }
      if (queryErr) {
        session.cursors.delete(cur.qid);
        if (this.unsyncedCursor === cur) this.unsyncedCursor = null;
        throw queryErr;
      }
      if (cur.portalExhausted) {
        if (this.unsyncedCursor === cur) this.unsyncedCursor = null;
        await this._closePortalAndSync(cur.portalName, cur.stmtName, deadline);
      } else if (cur.synced && this.txStatus === 'T') {
        await this.stream.write(pgMsg('S', Buffer.alloc(0)), deadline);
        while (true) {
          const z = await this.readMsg(deadline);
          if (z.type === 'Z') {
            this.txStatus = String.fromCharCode(z.body[0]);
            break;
          }
        }
      }
    }

    const baseRes = {
      kind: 'rows',
      columns: cur.cols.map((c) => c.meta),
      rows: [],
      row_count: 0,
      has_more: false,
      truncated,
      budget_exhausted: false,
    };
    const budgeted = enforceBudgetOnRows(baseRes, collected, byteBudget);
    if (collected.length > 0 && budgeted.rows.length === 0 && budgeted.budgetExhausted) {
      session.cursors.delete(cur.qid);
      if (this.unsyncedCursor === cur) this.unsyncedCursor = null;
      if (!cur.portalExhausted) {
        try { await this._closePortalAndSync(cur.portalName, cur.stmtName, deadline); } catch (_) {}
      }
      throw dbErr('result_too_large', 'single row exceeds response byte budget (' + byteBudget + ' bytes)');
    }
    if (budgeted.overflow.length > 0) {
      cur.lookahead = budgeted.overflow.concat(cur.lookahead);
    }
    if (budgeted.budgetExhausted) truncated = true;
    const hasMore = cur.lookahead.length > 0 || !cur.portalExhausted;
    if (!hasMore) {
      session.cursors.delete(cur.qid);
      if (this.unsyncedCursor === cur) this.unsyncedCursor = null;
    }
    return {
      kind: 'rows',
      columns: cur.cols.map((c) => c.meta),
      rows: budgeted.rows,
      row_count: budgeted.rows.length,
      has_more: hasMore,
      cursor_id: hasMore ? cur.qid : undefined,
      truncated,
      budget_exhausted: budgeted.budgetExhausted,
    };
  }
}

async function openPgConn(spec, deadline) {
  const stream = await connectTcp(spec.host, spec.port || 5432, deadline);
  const conn = new PgWireConn(stream, spec);
  try {
    await conn.startup(deadline);
    if (spec.queryTimeoutMs > 0) {
      try { await conn.simpleQuery('SET statement_timeout = ' + String(spec.queryTimeoutMs), 0, 256, 4096, deadline); } catch (_) {}
    }
    if (spec.schema) {
      const qSchema = '"' + spec.schema.replace(/"/g, '""') + '"';
      try { await conn.simpleQuery('SET search_path TO ' + qSchema, 0, 256, 4096, deadline); } catch (_) {}
    }
    let roActual = false;
    let roCap = true;
    const warnings = [];
    if (spec.readOnly) {
      try {
        await conn.simpleQuery('SET default_transaction_read_only = on', 0, 256, 4096, deadline);
        roActual = true;
      } catch (roErr) {
        try {
          await conn.simpleQuery('SET SESSION CHARACTERISTICS AS TRANSACTION READ ONLY', 0, 256, 4096, deadline);
          roActual = true;
        } catch (roErr2) {
          roActual = false;
          roCap = false;
          warnings.push('read-only session setup failed: ' + (roErr2 && roErr2.message ? roErr2.message : String(roErr2)));
        }
      }
    }
    for (let i = 0; i < spec.after.length; i++) {
      const stmt = spec.after[i].trim();
      if (!stmt) continue;
      try { await conn.simpleQuery(stmt, 0, 256, 4096, deadline); } catch (_) {}
    }
    const ver = conn.params.server_version || '';
    const product = /opengauss/i.test(ver) ? 'openGauss' : (/kingbase/i.test(ver) ? 'KingbaseES' : 'PostgreSQL');
    return {
      conn,
      readOnly: roActual,
      warnings,
      server: {
        product,
        version: ver,
        driver: 'node-pg-wire',
        driver_version: '1.0.0',
        backend: 'pg_wire',
      },
      capabilities: {
        transactions_interactive: true,
        transactions_batch: true,
        cursors: true,
        cancel: true,
        ddl_extract: true,
        binary_cells: true,
        read_only_session: roCap,
        structured_mutate: true,
        meta_fallback: false,
      },
    };
  } catch (err) {
    conn.destroy();
    throw err;
  }
}

async function cancelPgQuery(session, deadline) {
  const pid = session.conn && session.conn.backendPid;
  const secret = session.conn && session.conn.secretKey;
  if (!pid) throw dbErr('capability_unsupported', 'PostgreSQL backend PID unavailable');
  const stream = await connectTcp(session.spec.host, session.spec.port || 5432, deadline);
  try {
    const buf = Buffer.allocUnsafe(16);
    buf.writeInt32BE(16, 0);
    buf.writeInt32BE(80877102, 4);
    buf.writeInt32BE(pid, 8);
    buf.writeInt32BE(secret, 12);
    await stream.write(buf, deadline);
  } finally {
    stream.destroy();
  }
}

// ============================================================================
// Node.js Built-in SQLite Backend (node_sqlite, Node >= 22.5)
// ============================================================================

function mapNodeSqliteError(err, fallbackCode) {
  if (err && err.dbCode) return err;
  const msg = (err && err.message) ? String(err.message) : String(err || 'node:sqlite error');
  const errcode = err && typeof err.errcode === 'number' ? err.errcode : 0;
  const vendor = errcode ? String(errcode) : '';
  const primary = errcode & 0xff;
  if (primary === 19 || /UNIQUE constraint|FOREIGN KEY constraint|NOT NULL constraint|CHECK constraint|PRIMARY KEY/i.test(msg)) {
    return dbErr('constraint_violation', msg, '', vendor);
  }
  if (/no such table|no such column|no such index|no such view/i.test(msg)) {
    return dbErr('object_not_found', msg, '', vendor);
  }
  if (/syntax error|incomplete input|unrecognized token/i.test(msg)) {
    return dbErr('sql_syntax_error', msg, '', vendor);
  }
  if (primary === 8 || /readonly database|attempt to write a readonly/i.test(msg)) {
    return dbErr('read_only_violation', msg, '', vendor);
  }
  if (primary === 5 || primary === 6 || /database is locked|database table is locked/i.test(msg)) {
    return dbErr('transaction_conflict', msg, '', vendor);
  }
  if (primary === 14 || /unable to open database|cannot open/i.test(msg)) {
    return dbErr('connect_failed', msg, '', vendor);
  }
  return dbErr(fallbackCode || 'exec_failed', msg, '', vendor);
}

function nodeSqliteBindValues(params) {
  const out = [];
  if (!params || params.length === 0) return out;
  for (let i = 0; i < params.length; i++) {
    const item = params[i];
    if (!item || typeof item !== 'object') {
      out.push(item === undefined ? null : item);
      continue;
    }
    const kind = argStr(item, 'k', 'text').toLowerCase();
    const val = item.v;
    if (kind === 'null' || val === null || val === undefined) {
      out.push(null);
    } else if (kind === 'int') {
      const s = String(val).trim();
      let bound = s;
      if (/^-?\d+$/.test(s)) {
        try {
          const bi = BigInt(s);
          if (bi >= -9223372036854775808n && bi <= 9223372036854775807n) bound = bi;
        } catch (_) {}
      }
      out.push(bound);
    } else if (kind === 'float') {
      const num = Number(val);
      out.push(Number.isFinite(num) ? num : String(val));
    } else if (kind === 'bool') {
      out.push((val === true || val === 1 || val === '1' || String(val).toLowerCase() === 'true') ? 1 : 0);
    } else if (kind === 'binary') {
      out.push(decodeParamBytes(val));
    } else {
      out.push(Buffer.isBuffer(val) ? val.toString('utf8') : String(val));
    }
  }
  return out;
}

function nodeSqliteKindFromDecl(declType) {
  const dt = String(declType || '').trim().toUpperCase();
  if (!dt) return 'unknown';
  if (dt.indexOf('INT') >= 0) return 'int';
  if (dt.indexOf('BLOB') >= 0 || dt.indexOf('BINARY') >= 0) return 'binary';
  if (dt.indexOf('REAL') >= 0 || dt.indexOf('FLOA') >= 0 || dt.indexOf('DOUB') >= 0) return 'float';
  if (dt.indexOf('DEC') >= 0 || dt.indexOf('NUM') >= 0) return 'decimal';
  if (dt.indexOf('BOOL') >= 0) return 'bool';
  if (dt.indexOf('JSON') >= 0) return 'json';
  if (dt.indexOf('TIMESTAMP') >= 0 || dt.indexOf('DATETIME') >= 0) return 'timestamp';
  if (dt.indexOf('DATE') >= 0) return 'date';
  if (dt.indexOf('TIME') >= 0) return 'time';
  if (dt.indexOf('CHAR') >= 0 || dt.indexOf('TEXT') >= 0 || dt.indexOf('CLOB') >= 0) return 'text';
  return 'unknown';
}

function nodeSqliteFormatCell(val, previewBytes) {
  if (val === null || val === undefined) return { val: null, truncated: false, kind: 'unknown' };
  if (Buffer.isBuffer(val) || ArrayBuffer.isView(val)) {
    const buf = Buffer.isBuffer(val) ? val : Buffer.from(val.buffer, val.byteOffset, val.byteLength);
    const enc = encodeBinaryCell(buf, previewBytes);
    return { val: enc, truncated: enc.truncated, kind: 'binary' };
  }
  if (typeof val === 'bigint') {
    return { val: val.toString(), truncated: false, kind: 'int' };
  }
  if (typeof val === 'number') {
    return { val: String(val), truncated: false, kind: Number.isInteger(val) ? 'int' : 'float' };
  }
  const dec = truncateUtf8(String(val), previewBytes);
  return { val: dec.text, truncated: dec.truncated, kind: 'text' };
}

function nodeSqliteTxState(db, fallback) {
  if (db && typeof db.isTransaction === 'boolean') return db.isTransaction ? 'active' : 'none';
  return fallback || 'none';
}

function nodeSqliteExecuteStmt(db, sql, params, maxRows, previewBytes, byteBudget, allowBufferedCursor) {
  const stmt = db.prepare(sql);
  if (typeof stmt.setReadBigInts === 'function') stmt.setReadBigInts(true);
  const bound = nodeSqliteBindValues(params);
  const hasColumnsApi = typeof stmt.columns === 'function';
  const rawCols = hasColumnsApi ? stmt.columns() : null;

  if (rawCols !== null && rawCols.length === 0) {
    const info = stmt.run(...bound);
    return {
      kind: 'update',
      affected_rows: Number(info && info.changes !== undefined ? info.changes : 0),
    };
  }
  if (rawCols === null && !/^\s*(?:SELECT|WITH|PRAGMA|EXPLAIN|VALUES)\b|\bRETURNING\b/i.test(sql)) {
    const info = stmt.run(...bound);
    return {
      kind: 'update',
      affected_rows: Number(info && info.changes !== undefined ? info.changes : 0),
    };
  }

  let useArrays = false;
  if (rawCols !== null && typeof stmt.setReturnArrays === 'function') {
    stmt.setReturnArrays(true);
    useArrays = true;
  }

  let colMetas = rawCols
    ? rawCols.map((c, idx) => {
      const label = (c && c.name) ? String(c.name) : ('col_' + idx);
      const colName = (c && c.column) ? String(c.column) : label;
      const decl = (c && c.type) ? String(c.type) : '';
      const kind = nodeSqliteKindFromDecl(decl);
      return {
        name: colName,
        label,
        kind,
        native_type: decl || '',
        precision: 0,
        scale: 0,
        nullable: true,
        schema: (c && c.database) ? String(c.database) : 'main',
        table: (c && c.table) ? String(c.table) : '',
      };
    })
    : null;

  const rows = [];
  const bufferedRows = [];
  let bufferedBytes = 0;
  let bufferLimitHit = false;
  let hasMore = false;
  let truncated = false;
  let budgetExhausted = false;
  let firstRowTooLarge = false;
  let approxBytes = 640 + (colMetas ? Buffer.byteLength(JSON.stringify(colMetas), 'utf8') : 0);

  const processRow = (rawRow) => {
    if (!colMetas) {
      const keys = rawRow && typeof rawRow === 'object' ? Object.keys(rawRow) : [];
      colMetas = keys.map((k) => ({
        name: k, label: k, kind: 'unknown', native_type: '',
        precision: 0, scale: 0, nullable: true, schema: 'main', table: '',
      }));
      approxBytes = 640 + Buffer.byteLength(JSON.stringify(colMetas), 'utf8');
    }
    const overflowing = maxRows === 0 || rows.length >= maxRows || budgetExhausted;
    if (overflowing && !allowBufferedCursor) {
      hasMore = true;
      return false;
    }
    if (overflowing && allowBufferedCursor && (bufferedRows.length >= MYSQL_CURSOR_MAX_ROWS || bufferedBytes >= MYSQL_CURSOR_MAX_BYTES)) {
      hasMore = true;
      bufferLimitHit = true;
      truncated = true;
      return false;
    }
    const colCount = colMetas.length;
    const outRow = new Array(colCount);
    for (let i = 0; i < colCount; i++) {
      const rawCell = useArrays ? rawRow[i] : rawRow[colMetas[i].label];
      const fmt = nodeSqliteFormatCell(rawCell, previewBytes);
      if (fmt.truncated) truncated = true;
      if (colMetas[i].kind === 'unknown' && fmt.kind !== 'unknown') {
        colMetas[i].kind = fmt.kind;
      }
      outRow[i] = fmt.val;
    }
    const rb = Buffer.byteLength(JSON.stringify(outRow), 'utf8') + 2;
    if (overflowing) {
      hasMore = true;
      if (bufferedRows.length < MYSQL_CURSOR_MAX_ROWS && bufferedBytes + rb <= MYSQL_CURSOR_MAX_BYTES) {
        bufferedRows.push(outRow);
        bufferedBytes += rb;
      } else {
        bufferLimitHit = true;
        truncated = true;
        return false;
      }
      return true;
    }
    if (approxBytes + rb > byteBudget) {
      if (rows.length === 0) {
        firstRowTooLarge = true;
        hasMore = true;
        budgetExhausted = true;
        return false;
      }
      hasMore = true;
      truncated = true;
      budgetExhausted = true;
      if (allowBufferedCursor) {
        if (bufferedRows.length < MYSQL_CURSOR_MAX_ROWS && bufferedBytes + rb <= MYSQL_CURSOR_MAX_BYTES) {
          bufferedRows.push(outRow);
          bufferedBytes += rb;
        } else {
          bufferLimitHit = true;
          return false;
        }
        return true;
      }
      return false;
    }
    rows.push(outRow);
    approxBytes += rb;
    return true;
  };

  if (typeof stmt.iterate === 'function') {
    const iter = stmt.iterate(...bound);
    try {
      for (const rawRow of iter) {
        if (!processRow(rawRow)) break;
      }
    } finally {
      if (iter && typeof iter.return === 'function') {
        try { iter.return(); } catch (_) {}
      }
    }
  } else {
    const allRows = stmt.all(...bound);
    for (let i = 0; i < allRows.length; i++) {
      if (!processRow(allRows[i])) break;
    }
  }

  if (firstRowTooLarge) {
    throw dbErr('result_too_large', 'single row exceeds response byte budget (' + byteBudget + ' bytes)');
  }
  if (!colMetas) colMetas = [];
  for (let i = 0; i < colMetas.length; i++) {
    if (colMetas[i].kind === 'unknown') colMetas[i].kind = 'text';
    if (!colMetas[i].native_type) colMetas[i].native_type = colMetas[i].kind.toUpperCase();
  }

  const out = {
    kind: 'rows',
    columns: colMetas,
    rows,
    row_count: rows.length,
    has_more: hasMore,
    truncated,
    budget_exhausted: budgetExhausted,
  };
  if (allowBufferedCursor) {
    out._bufferedRows = bufferedRows;
    out._bufferLimitHit = bufferLimitHit;
  }
  return out;
}

function openNodeSqliteConn(spec) {
  if (!nodeSqliteMod) {
    throw dbErr('driver_missing', 'node:sqlite DatabaseSync is not available on Node.js ' + process.version);
  }
  const dbPath = (spec.database || '').trim();
  if (!dbPath) {
    throw dbErr('invalid_argument', 'sqlite database path is required');
  }
  const lowerPath = dbPath.toLowerCase();
  const isMemory = lowerPath === ':memory:' || lowerPath.indexOf('file::memory:') === 0;
  if (!isMemory && spec.readOnly && !fs.existsSync(dbPath)) {
    throw dbErr('connect_failed', 'SQLite database file does not exist: ' + dbPath);
  }
  let db;
  try {
    db = new nodeSqliteMod.DatabaseSync(dbPath, { readOnly: Boolean(spec.readOnly) });
  } catch (err) {
    throw mapNodeSqliteError(err, 'connect_failed');
  }
  try {
    if (spec.queryTimeoutMs > 0) {
      try { db.exec('PRAGMA busy_timeout = ' + String(spec.queryTimeoutMs)); } catch (_) {}
    }
    if (spec.readOnly) {
      try { db.exec('PRAGMA query_only = ON'); } catch (_) {}
    }
    const warnings = [];
    for (let i = 0; i < spec.after.length; i++) {
      const stmt = spec.after[i].trim();
      if (!stmt) continue;
      try { db.exec(stmt); } catch (afterErr) {
        warnings.push('init SQL ignored (' + stmt + '): ' + (afterErr && afterErr.message ? afterErr.message : String(afterErr)));
      }
    }
    let ver = '';
    try {
      const row = db.prepare('SELECT sqlite_version() AS v').get();
      if (row && row.v !== undefined && row.v !== null) ver = String(row.v);
    } catch (_) {}
    return {
      conn: {
        db,
        destroy() {
          try { db.close(); } catch (_) {}
        },
      },
      readOnly: Boolean(spec.readOnly),
      warnings,
      server: {
        product: 'SQLite',
        version: ver,
        driver: 'node:sqlite',
        driver_version: process.version,
        backend: 'node_sqlite',
      },
      capabilities: {
        transactions_interactive: true,
        transactions_batch: true,
        cursors: true,
        cancel: false,
        ddl_extract: true,
        binary_cells: true,
        read_only_session: true,
        structured_mutate: true,
        meta_fallback: false,
      },
    };
  } catch (err) {
    try { db.close(); } catch (_) {}
    throw mapNodeSqliteError(err, 'connect_failed');
  }
}

function runNodeSqliteSync(action, spec, args, t0, existingSession) {
  const sid = argStr(args, 'sid', '');
  const maxRows = clamp(argInt(args, 'mx', DEFAULT_MAX_ROWS), 0, HARD_MAX_ROWS);
  const byteBudget = clamp(argInt(args, 'bb', DEFAULT_BYTE_BUDGET), 256, HARD_BYTE_BUDGET);

  try {
    if (action === 'test') {
      const opened = openNodeSqliteConn(spec);
      try {
        opened.conn.db.prepare('SELECT 1').get();
        const payload = {
          kind: 'ok',
          server: opened.server,
          session: { mode: 'stateful', transaction: 'none', read_only: opened.readOnly },
          capabilities: opened.capabilities,
          elapsed_ms: Date.now() - t0,
        };
        if (opened.warnings.length > 0) payload.warnings = opened.warnings;
        return packResult('stateful', '', payload);
      } finally {
        opened.conn.destroy();
      }
    }

    if (action === 'open') {
      evictOldestSessionIfFull();
      const opened = openNodeSqliteConn(spec);
      const newSid = 's' + (++sessionSeq) + '_' + crypto.randomBytes(4).toString('hex');
      const session = {
        id: newSid,
        backend: 'node_sqlite',
        engine: spec.engine || 'sqlite',
        family: 'sqlite',
        spec,
        conn: opened.conn,
        server: opened.server,
        capabilities: opened.capabilities,
        txState: 'none',
        readOnly: opened.readOnly,
        busy: false,
        cursors: new Map(),
        lastUsed: Date.now(),
      };
      sessions.set(newSid, session);
      ensureSweepTimer();
      const payload = {
        kind: 'ok',
        server: session.server,
        session: { mode: 'stateful', transaction: 'none', read_only: session.readOnly },
        capabilities: session.capabilities,
        elapsed_ms: Date.now() - t0,
      };
      if (opened.warnings.length > 0) payload.warnings = opened.warnings;
      return packResult('stateful', newSid, payload);
    }

    let session = existingSession || (sid ? sessions.get(sid) : null);
    let ephemeral = false;
    if (sid && !session) {
      return packError('stateful', sid, 'session_not_found', 'database session not found: ' + sid);
    }
    if (action === 'cancel') {
      return packError('stateful', session ? session.id : sid, 'capability_unsupported', 'cancel is not supported on node_sqlite backend');
    }
    if (!session) {
      if (action === 'tx' || action === 'fetch' || action === 'close_cursor') {
        return packError('stateful', '', 'session_not_found', 'sid is required for ' + action);
      }
      const opened = openNodeSqliteConn(spec);
      session = {
        id: '',
        backend: 'node_sqlite',
        engine: spec.engine || 'sqlite',
        family: 'sqlite',
        spec,
        conn: opened.conn,
        server: opened.server,
        capabilities: opened.capabilities,
        txState: 'none',
        readOnly: opened.readOnly,
        busy: false,
        cursors: new Map(),
        lastUsed: Date.now(),
      };
      ephemeral = true;
    }

    if (session.busy) {
      return packError('stateful', session.id, 'transaction_state_error', 'session is busy with an active statement');
    }
    session.busy = true;
    session.lastUsed = Date.now();
    const previewBytes = clamp(argInt(args, 'pb', session.spec.previewBytes), 64, HARD_PREVIEW_BYTES);
    const db = session.conn.db;

    try {
      if (action === 'ping') {
        db.prepare('SELECT 1').get();
        session.txState = nodeSqliteTxState(db, session.txState);
        return packResult('stateful', session.id, {
          kind: 'ok',
          server: session.server,
          session: { mode: 'stateful', transaction: session.txState, read_only: session.readOnly },
          capabilities: session.capabilities,
          elapsed_ms: Date.now() - t0,
        });
      }

      if (action === 'tx') {
        const op = argStr(args, 'op', '').trim().toLowerCase();
        if (op !== 'begin' && op !== 'commit' && op !== 'rollback') {
          return packError('stateful', session.id, 'invalid_argument', 'invalid tx op: ' + op);
        }
        session.txState = nodeSqliteTxState(db, session.txState);
        if (op === 'begin' && session.txState === 'active') {
          return packError('stateful', session.id, 'transaction_state_error', 'transaction is already active');
        }
        if ((op === 'commit' || op === 'rollback') && session.txState !== 'active') {
          return packError('stateful', session.id, 'transaction_state_error', 'no active transaction to ' + op);
        }
        db.exec(op === 'begin' ? 'BEGIN' : (op === 'commit' ? 'COMMIT' : 'ROLLBACK'));
        session.txState = nodeSqliteTxState(db, op === 'begin' ? 'active' : 'none');
        return packResult('stateful', session.id, {
          kind: 'ok',
          server: session.server,
          session: { mode: 'stateful', transaction: session.txState, read_only: session.readOnly },
          capabilities: session.capabilities,
          elapsed_ms: Date.now() - t0,
        });
      }

      if (action === 'fetch') {
        const qid = argStr(args, 'qid', '');
        if (!qid) return packError('stateful', session.id, 'invalid_argument', 'qid is required');
        const cur = session.cursors.get(qid);
        if (!cur) return packError('stateful', session.id, 'cursor_not_found', 'cursor not found: ' + qid);
        cur.lastUsed = Date.now();
        const want = maxRows > 0 ? maxRows : DEFAULT_MAX_ROWS;
        const slice = cur.rows.slice(cur.offset, cur.offset + want);
        const warnings = [];
        const baseRes = {
          kind: 'rows',
          columns: cur.columns,
          rows: [],
          row_count: 0,
          has_more: false,
          truncated: false,
          budget_exhausted: false,
          warnings,
        };
        const budgeted = enforceBudgetOnRows(baseRes, slice, byteBudget);
        if (slice.length > 0 && budgeted.rows.length === 0 && budgeted.budgetExhausted) {
          session.cursors.delete(qid);
          return packError('stateful', session.id, 'result_too_large', 'single row exceeds response byte budget (' + byteBudget + ' bytes)');
        }
        cur.offset += budgeted.rows.length;
        const hasMore = cur.offset < cur.rows.length;
        let truncated = budgeted.budgetExhausted;
        if (!hasMore) {
          session.cursors.delete(qid);
          if (cur.bufferTruncated) {
            truncated = true;
            warnings.push('SQLite buffered cursor reached limit (' + MYSQL_CURSOR_MAX_ROWS + ' rows / 4 MiB); remaining rows were truncated');
          }
        }
        return packResult('stateful', session.id, {
          kind: 'rows',
          columns: cur.columns,
          rows: budgeted.rows,
          row_count: budgeted.rows.length,
          has_more: hasMore,
          cursor_id: hasMore ? qid : undefined,
          truncated,
          budget_exhausted: budgeted.budgetExhausted,
          warnings: warnings.length > 0 ? warnings : undefined,
          server: session.server,
          session: { mode: 'stateful', transaction: session.txState, read_only: session.readOnly },
          capabilities: session.capabilities,
          elapsed_ms: Date.now() - t0,
        });
      }

      if (action === 'close_cursor') {
        const qid = argStr(args, 'qid', '');
        if (qid) session.cursors.delete(qid);
        return packResult('stateful', session.id, {
          kind: 'ok',
          server: session.server,
          session: { mode: 'stateful', transaction: session.txState, read_only: session.readOnly },
          capabilities: session.capabilities,
          elapsed_ms: Date.now() - t0,
        });
      }

      if (action === 'query') {
        const q = argStr(args, 'q', '').trim();
        if (!q) return packError('stateful', session.id, 'invalid_argument', 'q is required');
        const params = argList(args, 'p');
        const allowBufferedCursor = !ephemeral && maxRows > 0;
        const res = nodeSqliteExecuteStmt(db, q, params, maxRows, previewBytes, byteBudget, allowBufferedCursor);
        session.txState = nodeSqliteTxState(db, session.txState);
        if (res && res._bufferedRows) {
          const bufferedRows = res._bufferedRows;
          const bufferLimitHit = Boolean(res._bufferLimitHit);
          delete res._bufferedRows;
          delete res._bufferLimitHit;
          if (allowBufferedCursor && bufferedRows.length > 0) {
            while (session.cursors.size >= MAX_CURSORS_PER_SESSION) {
              const oldestKey = session.cursors.keys().next().value;
              session.cursors.delete(oldestKey);
            }
            const qid = 'c' + (++cursorSeq);
            session.cursors.set(qid, {
              qid,
              kind: 'buffered',
              columns: res.columns,
              rows: bufferedRows,
              offset: 0,
              bufferTruncated: bufferLimitHit,
              lastUsed: Date.now(),
            });
            res.cursor_id = qid;
            res.has_more = true;
          }
          if (bufferLimitHit) {
            res.truncated = true;
            if (!Array.isArray(res.warnings)) res.warnings = [];
            res.warnings.push('SQLite buffered cursor reached limit (' + MYSQL_CURSOR_MAX_ROWS + ' rows / 4 MiB); remaining rows were truncated');
          }
        }
        return packResult('stateful', session.id, Object.assign(res, {
          server: session.server,
          session: { mode: 'stateful', transaction: session.txState, read_only: session.readOnly },
          capabilities: session.capabilities,
          elapsed_ms: Date.now() - t0,
        }));
      }

      if (action === 'exec') {
        const st = argList(args, 'st').map((s) => (Buffer.isBuffer(s) ? s.toString('utf8') : String(s)).trim()).filter(Boolean);
        const stBounds = parseStBounds(args);
        const atomic = argBool(args, 'atomic', false);
        session.txState = nodeSqliteTxState(db, session.txState);

        if (st.length > 0) {
          const hasBounds = stBounds.some((b) => b !== null);
          const needTx = atomic || hasBounds;
          const startedTx = needTx && session.txState !== 'active';
          const useSavepoint = needTx && session.txState === 'active';
          if (startedTx) db.exec('BEGIN IMMEDIATE');
          else if (useSavepoint) db.exec('SAVEPOINT sp_batch');

          const results = [];
          let totalAff = 0;
          let currentIdx = -1;
          let usedBatchBytes = 256;
          const batchReserve = 384;
          let batchTruncated = false;
          let batchBudgetExhausted = false;
          try {
            for (let i = 0; i < st.length; i++) {
              currentIdx = i;
              const remBudget = batchBudgetExhausted ? 256 : Math.max(256, byteBudget - usedBatchBytes - batchReserve);
              const r = nodeSqliteExecuteStmt(db, st[i], [], maxRows, previewBytes, remBudget, false);
              const aff = typeof r.affected_rows === 'number' ? r.affected_rows : (typeof r.row_count === 'number' ? r.row_count : 0);
              const b = i < stBounds.length ? stBounds[i] : null;
              if (b && ((b.minAff !== null && aff < b.minAff) || (b.maxAff !== null && aff > b.maxAff))) {
                throw dbErr('constraint_violation', 'statement ' + i + ' affected rows ' + aff + ' outside expected bounds [' + (b.minAff !== null ? b.minAff : '-inf') + ', ' + (b.maxAff !== null ? b.maxAff : '+inf') + ']', '', '', { failedIndex: i });
              }
              totalAff += aff;
              if (r.truncated) batchTruncated = true;
              if (r.budget_exhausted) batchBudgetExhausted = true;
              if (!batchBudgetExhausted) {
                const entry = Object.assign({ index: i }, r);
                const itemBytes = Buffer.byteLength(JSON.stringify(entry), 'utf8') + (results.length > 0 ? 1 : 0);
                if (usedBatchBytes + itemBytes + batchReserve > byteBudget) {
                  batchTruncated = true;
                  batchBudgetExhausted = true;
                } else {
                  results.push(entry);
                  usedBatchBytes += itemBytes;
                }
              }
            }
            currentIdx = -1;
            if (startedTx) db.exec('COMMIT');
            else if (useSavepoint) db.exec('RELEASE SAVEPOINT sp_batch');
          } catch (batchErr) {
            const mappedErr = mapNodeSqliteError(batchErr);
            if (mappedErr.failedIndex === undefined && currentIdx >= 0) mappedErr.failedIndex = currentIdx;
            if (startedTx) { try { db.exec('ROLLBACK'); } catch (_) {} }
            else if (useSavepoint) { try { db.exec('ROLLBACK TO SAVEPOINT sp_batch'); } catch (_) {} }
            throw mappedErr;
          }
          session.txState = nodeSqliteTxState(db, session.txState);
          const payload = {
            kind: 'batch',
            server: session.server,
            session: { mode: 'stateful', transaction: session.txState, read_only: session.readOnly },
            affected_rows: totalAff,
            results,
            elapsed_ms: Date.now() - t0,
            capabilities: session.capabilities,
          };
          if (batchTruncated) payload.truncated = true;
          if (batchBudgetExhausted) payload.budget_exhausted = true;
          return packResult('stateful', session.id, payload);
        }

        const q = argStr(args, 'q', '').trim();
        if (!q) return packError('stateful', session.id, 'invalid_argument', 'q or st is required');
        const params = argList(args, 'p');
        const minAff = argOptInt(args, 'min_aff');
        const maxAff = argOptInt(args, 'max_aff');
        const checkAff = minAff !== null || maxAff !== null;
        const startedTx = checkAff && session.txState !== 'active';
        const useSavepoint = checkAff && session.txState === 'active';
        if (startedTx) db.exec('BEGIN IMMEDIATE');
        else if (useSavepoint) db.exec('SAVEPOINT sp_aff');

        let res;
        try {
          res = nodeSqliteExecuteStmt(db, q, params, maxRows, previewBytes, byteBudget, false);
          if (checkAff) {
            const aff = typeof res.affected_rows === 'number' ? res.affected_rows : (typeof res.row_count === 'number' ? res.row_count : 0);
            if ((minAff !== null && aff < minAff) || (maxAff !== null && aff > maxAff)) {
              throw dbErr('constraint_violation', 'affected rows ' + aff + ' outside expected bounds [' + (minAff !== null ? minAff : '-inf') + ', ' + (maxAff !== null ? maxAff : '+inf') + ']');
            }
          }
          if (startedTx) db.exec('COMMIT');
          else if (useSavepoint) db.exec('RELEASE SAVEPOINT sp_aff');
        } catch (execErr) {
          if (startedTx) { try { db.exec('ROLLBACK'); } catch (_) {} }
          else if (useSavepoint) { try { db.exec('ROLLBACK TO SAVEPOINT sp_aff'); } catch (_) {} }
          throw mapNodeSqliteError(execErr);
        }
        session.txState = nodeSqliteTxState(db, session.txState);
        return packResult('stateful', session.id, Object.assign(res, {
          server: session.server,
          session: { mode: 'stateful', transaction: session.txState, read_only: session.readOnly },
          capabilities: session.capabilities,
          elapsed_ms: Date.now() - t0,
        }));
      }

      return packError('stateful', session.id, 'invalid_argument', 'unsupported action: ' + action);
    } catch (err) {
      const mapped = mapSqlError(mapNodeSqliteError(err));
      return packError('stateful', ephemeral ? '' : session.id, mapped.code, mapped.message, mapped.sqlState, mapped.vendorCode, mapped.failedIndex);
    } finally {
      session.busy = false;
      session.lastUsed = Date.now();
      if (ephemeral) session.conn.destroy();
    }
  } catch (err) {
    const mapped = mapSqlError(mapNodeSqliteError(err));
    return packError('stateful', sid, mapped.code, mapped.message, mapped.sqlState, mapped.vendorCode, mapped.failedIndex);
  }
}

// ============================================================================
// SQLite CLI Backend (sqlite_cli) & Optional CLI Backend (cli)
// ============================================================================

function findSqliteBin(spec) {
  const explicit = propStr(spec.props, ['cli_path'], '') || (spec.libs.length > 0 ? spec.libs[0] : '');
  return explicit || 'sqlite3';
}

function probeCliVersion(bin, versionArgs) {
  const res = childProcess.spawnSync(bin, versionArgs || ['--version'], {
    encoding: 'utf8',
    timeout: 5000,
    maxBuffer: 65536,
  });
  if (res.error) {
    return { available: false, error: res.error.code || res.error.message, version: '' };
  }
  const out = ((res.stdout || '') + ' ' + (res.stderr || '')).trim();
  const firstLine = out.split(/\r?\n/)[0] || '';
  return { available: res.status === 0 || firstLine.length > 0, version: firstLine, error: '' };
}

function sqliteEscapeLiteral(item) {
  const kind = argStr(item, 'k', 'text').toLowerCase();
  const val = item ? item.v : null;
  if (kind === 'null' || val === null || val === undefined) return 'NULL';
  if (kind === 'int') {
    const s = String(val).trim();
    if (/^-?\d+$/.test(s)) return s;
    return "'" + s.replace(/'/g, "''") + "'";
  }
  if (kind === 'float' || kind === 'decimal') {
    const s = String(val).trim();
    if (/^-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?$/.test(s)) return s;
    return "'" + s.replace(/'/g, "''") + "'";
  }
  if (kind === 'bool') {
    return (val === true || val === 1 || val === '1' || String(val).toLowerCase() === 'true') ? '1' : '0';
  }
  if (kind === 'binary') {
    const raw = decodeParamBytes(val);
    return "X'" + raw.toString('hex').toUpperCase() + "'";
  }
  const s = Buffer.isBuffer(val) ? val.toString('utf8') : String(val);
  return "'" + s.replace(/'/g, "''") + "'";
}

function sqliteBindParams(sql, params) {
  if (!params || params.length === 0) return sql;
  let out = '';
  let idx = 0;
  let i = 0;
  while (i < sql.length) {
    const ch = sql[i];
    if (ch === "'" || ch === '"' || ch === '`') {
      const q = ch;
      out += ch;
      i++;
      while (i < sql.length) {
        out += sql[i];
        if (sql[i] === q) {
          if (i + 1 < sql.length && sql[i + 1] === q) {
            out += sql[i + 1];
            i += 2;
            continue;
          }
          i++;
          break;
        }
        i++;
      }
      continue;
    }
    if (ch === '-' && i + 1 < sql.length && sql[i + 1] === '-') {
      while (i < sql.length && sql[i] !== '\n') out += sql[i++];
      continue;
    }
    if (ch === '/' && i + 1 < sql.length && sql[i + 1] === '*') {
      out += '/*';
      i += 2;
      while (i + 1 < sql.length && !(sql[i] === '*' && sql[i + 1] === '/')) out += sql[i++];
      if (i + 1 < sql.length) { out += '*/'; i += 2; }
      continue;
    }
    if (ch === '?' && idx < params.length) {
      out += sqliteEscapeLiteral(params[idx++]);
      i++;
      continue;
    }
    out += ch;
    i++;
  }
  return out;
}

function parseSqliteQuoteMode(stdout, previewBytes) {
  const rows = [];
  let i = 0;
  const n = stdout.length;
  let curRow = [];
  let truncated = false;

  while (i < n) {
    if (stdout[i] === '\r') { i++; continue; }
    if (stdout[i] === '\n') {
      if (curRow.length > 0) {
        rows.push(curRow);
        curRow = [];
      }
      i++;
      continue;
    }
    // Parse one field
    if (stdout[i] === "'") {
      i++;
      let s = '';
      while (i < n) {
        if (stdout[i] === "'") {
          if (i + 1 < n && stdout[i + 1] === "'") {
            s += "'";
            i += 2;
          } else {
            i++;
            break;
          }
        } else {
          s += stdout[i++];
        }
      }
      curRow.push({ t: 'text', v: s });
    } else if (stdout.slice(i, i + 8) === "unistr('" || stdout.slice(i, i + 8) === "UNISTR('") {
      i += 8;
      let raw = '';
      while (i < n) {
        if (stdout[i] === "'") {
          if (i + 1 < n && stdout[i + 1] === "'") {
            raw += "'";
            i += 2;
          } else {
            i++;
            break;
          }
        } else {
          raw += stdout[i++];
        }
      }
      if (i < n && stdout[i] === ')') i++;
      let decoded = '';
      for (let j = 0; j < raw.length; j++) {
        if (raw[j] === '\\' && j + 1 < raw.length) {
          const nx = raw[j + 1];
          if (nx === '\\') { decoded += '\\'; j++; }
          else if (nx === 'u' && j + 5 < raw.length && /^[0-9a-fA-F]{4}$/.test(raw.slice(j + 2, j + 6))) {
            decoded += String.fromCharCode(parseInt(raw.slice(j + 2, j + 6), 16));
            j += 5;
          } else if (nx === 'U' && j + 9 < raw.length && /^[0-9a-fA-F]{8}$/.test(raw.slice(j + 2, j + 10))) {
            decoded += String.fromCodePoint(parseInt(raw.slice(j + 2, j + 10), 16));
            j += 9;
          } else {
            decoded += raw[j];
          }
        } else {
          decoded += raw[j];
        }
      }
      curRow.push({ t: 'text', v: decoded });
    } else if ((stdout[i] === 'X' || stdout[i] === 'x') && i + 1 < n && stdout[i + 1] === "'") {
      i += 2;
      const start = i;
      while (i < n && stdout[i] !== "'") i++;
      const hex = stdout.slice(start, i);
      if (i < n && stdout[i] === "'") i++;
      curRow.push({ t: 'blob', v: hex });
    } else {
      const start = i;
      while (i < n && stdout[i] !== ',' && stdout[i] !== '\n' && stdout[i] !== '\r') i++;
      const token = stdout.slice(start, i);
      if (token === 'NULL') curRow.push({ t: 'null', v: null });
      else curRow.push({ t: 'num', v: token });
    }
    if (i < n && stdout[i] === ',') {
      i++;
    } else if (i < n && (stdout[i] === '\r' || stdout[i] === '\n')) {
      if (stdout[i] === '\r' && i + 1 < n && stdout[i + 1] === '\n') i += 2;
      else i++;
      rows.push(curRow);
      curRow = [];
    }
  }
  if (curRow.length > 0) rows.push(curRow);

  if (rows.length === 0) return { columns: [], rows: [], truncated: false };

  const headerRow = rows[0];
  const dataRows = rows.slice(1);
  const colKinds = new Array(headerRow.length).fill('unknown');
  const outRows = [];

  for (let r = 0; r < dataRows.length; r++) {
    const src = dataRows[r];
    const dst = new Array(headerRow.length);
    for (let c = 0; c < headerRow.length; c++) {
      const cell = c < src.length ? src[c] : { t: 'null', v: null };
      if (cell.t === 'null') {
        dst[c] = null;
      } else if (cell.t === 'blob') {
        if (colKinds[c] === 'unknown') colKinds[c] = 'binary';
        const buf = Buffer.from(cell.v, 'hex');
        const enc = encodeBinaryCell(buf, previewBytes);
        if (enc.truncated) truncated = true;
        dst[c] = enc;
      } else if (cell.t === 'num') {
        if (colKinds[c] === 'unknown') {
          colKinds[c] = /[.eE]/.test(cell.v) ? 'float' : 'int';
        }
        dst[c] = cell.v;
      } else {
        if (colKinds[c] === 'unknown') colKinds[c] = 'text';
        const dec = truncateUtf8(cell.v, previewBytes);
        if (dec.truncated) truncated = true;
        dst[c] = dec.text;
      }
    }
    outRows.push(dst);
  }

  const columns = headerRow.map((h, idx) => {
    const name = h.v === null ? ('col_' + idx) : String(h.v);
    return {
      name,
      label: name,
      kind: colKinds[idx] === 'unknown' ? 'text' : colKinds[idx],
      native_type: colKinds[idx] === 'unknown' ? 'TEXT' : colKinds[idx].toUpperCase(),
      precision: 0,
      scale: 0,
      nullable: true,
      schema: 'main',
      table: '',
    };
  });

  return { columns, rows: outRows, truncated };
}

function mapSqliteCliError(stderr) {
  const msg = (stderr || '').trim();
  if (/UNIQUE constraint|FOREIGN KEY constraint|NOT NULL constraint|CHECK constraint|PRIMARY KEY/i.test(msg)) {
    return dbErr('constraint_violation', msg);
  }
  if (/no such table|no such column|no such index|no such view/i.test(msg)) {
    return dbErr('object_not_found', msg);
  }
  if (/syntax error|incomplete input|unrecognized token/i.test(msg)) {
    return dbErr('sql_syntax_error', msg);
  }
  if (/readonly database|attempt to write a readonly/i.test(msg)) {
    return dbErr('read_only_violation', msg);
  }
  if (/database is locked|database table is locked/i.test(msg)) {
    return dbErr('transaction_conflict', msg);
  }
  if (/unable to open database|cannot open/i.test(msg)) {
    return dbErr('connect_failed', msg);
  }
  return dbErr('exec_failed', msg || 'sqlite3 command failed');
}

function runSqliteCliSync(action, spec, args, t0) {
  const bin = findSqliteBin(spec);
  const probe = probeCliVersion(bin, ['--version']);
  if (!probe.available) {
    return packError('stateless', '', 'cli_missing', 'sqlite3 CLI not found (' + bin + '): ' + probe.error);
  }

  const dbPath = spec.database;
  if (!dbPath) {
    return packError('stateless', '', 'invalid_argument', 'sqlite database path is required');
  }
  if (dbPath === ':memory:') {
    return packError('stateless', '', 'capability_unsupported', ':memory: is not supported in stateless sqlite3 CLI mode');
  }

  const server = {
    product: 'SQLite',
    version: probe.version.split(' ')[0] || probe.version,
    driver: bin,
    driver_version: probe.version,
    backend: 'sqlite_cli',
  };
  const capabilities = {
    transactions_interactive: false,
    transactions_batch: true,
    cursors: false,
    cancel: false,
    ddl_extract: true,
    binary_cells: true,
    read_only_session: true,
    structured_mutate: true,
    meta_fallback: false,
  };
  const sessionInfo = { mode: 'stateless', transaction: 'none', read_only: spec.readOnly };

  const baseCliArgs = ['-batch', '-bail'];
  if (spec.readOnly) baseCliArgs.push('-readonly');
  baseCliArgs.push('-cmd', '.timeout ' + String(spec.queryTimeoutMs));
  baseCliArgs.push(dbPath);

  // sqlite3 CLI already applies busy timeout via `-cmd '.timeout ...'`; running
  // `PRAGMA busy_timeout = ...` in stdin prints a bare numeric line before query headers.
  const afterSql = spec.after
    .filter((s) => s && s.trim() && !/^\s*PRAGMA\s+busy_timeout\b/i.test(s))
    .map((s) => s.trim().replace(/;+$/, '') + ';')
    .join('\n');

  if (action === 'open' || action === 'test' || action === 'ping') {
    if (!fs.existsSync(dbPath) && spec.readOnly) {
      return packError('stateless', '', 'connect_failed', 'SQLite database file does not exist: ' + dbPath);
    }
    const res = childProcess.spawnSync(bin, baseCliArgs, {
      input: (afterSql ? afterSql + '\n' : '') + 'SELECT sqlite_version();\n',
      encoding: 'utf8',
      timeout: spec.queryTimeoutMs,
      maxBuffer: 1024 * 1024,
    });
    if (res.error) {
      if (res.error.code === 'ETIMEDOUT') return packError('stateless', '', 'timeout', 'sqlite3 timed out');
      return packError('stateless', '', 'connect_failed', res.error.message);
    }
    if (res.status !== 0) {
      const e = mapSqliteCliError(res.stderr || res.stdout);
      return packError('stateless', '', e.dbCode, e.message);
    }
    const verLine = (res.stdout || '').trim().split(/\r?\n/).pop();
    if (verLine) server.version = verLine;
    return packResult('stateless', '', {
      kind: 'ok',
      server,
      session: sessionInfo,
      capabilities,
      elapsed_ms: Date.now() - t0,
    });
  }

  const maxRows = clamp(argInt(args, 'mx', DEFAULT_MAX_ROWS), 0, HARD_MAX_ROWS);
  const byteBudget = clamp(argInt(args, 'bb', DEFAULT_BYTE_BUDGET), 256, HARD_BYTE_BUDGET);
  const previewBytes = spec.previewBytes;

  if (action === 'query') {
    const q = argStr(args, 'q', '').trim();
    if (!q) return packError('stateless', '', 'invalid_argument', 'q is required');
    const bound = sqliteBindParams(q, argList(args, 'p')).replace(/;+$/, '') + ';';
    const script = (afterSql ? afterSql + '\n' : '') + '.headers on\n.mode quote\n' + bound + '\n';
    const res = childProcess.spawnSync(bin, baseCliArgs, {
      input: script,
      encoding: 'utf8',
      timeout: spec.queryTimeoutMs,
      maxBuffer: 16 * 1024 * 1024,
    });
    if (res.error) {
      if (res.error.code === 'ETIMEDOUT') return packError('stateless', '', 'timeout', 'sqlite3 query timed out');
      return packError('stateless', '', 'exec_failed', res.error.message);
    }
    if (res.status !== 0) {
      const e = mapSqliteCliError(res.stderr);
      return packError('stateless', '', e.dbCode, e.message);
    }
    const parsed = parseSqliteQuoteMode(res.stdout || '', previewBytes);
    let rows = parsed.rows;
    let hasMore = false;
    let truncated = parsed.truncated;
    if (maxRows === 0) {
      hasMore = rows.length > 0;
      rows = [];
    } else if (rows.length > maxRows) {
      rows = rows.slice(0, maxRows);
      hasMore = true;
    }
    const baseObj = {
      kind: 'rows',
      server,
      session: sessionInfo,
      columns: parsed.columns,
      rows: [],
      row_count: 0,
      has_more: hasMore,
      truncated,
      budget_exhausted: false,
      elapsed_ms: Date.now() - t0,
      capabilities,
    };
    const budgeted = enforceBudgetOnRows(baseObj, rows, byteBudget);
    if (rows.length > 0 && budgeted.rows.length === 0 && budgeted.budgetExhausted) {
      return packError('stateless', '', 'result_too_large', 'single row exceeds response byte budget (' + byteBudget + ' bytes)');
    }
    baseObj.rows = budgeted.rows;
    baseObj.row_count = budgeted.rows.length;
    if (budgeted.budgetExhausted) {
      baseObj.has_more = true;
      baseObj.truncated = true;
      baseObj.budget_exhausted = true;
    }
    return packResult('stateless', '', baseObj);
  }

  if (action === 'exec') {
    const st = argList(args, 'st').map((s) => (Buffer.isBuffer(s) ? s.toString('utf8') : String(s)).trim()).filter(Boolean);
    const stBounds = parseStBounds(args);
    const atomic = argBool(args, 'atomic', false);
    if (st.length > 0) {
      const hasBounds = stBounds.some((b) => b !== null);
      const wrapTx = atomic || hasBounds;
      const lines = [];
      if (afterSql) lines.push(afterSql);
      if (wrapTx) lines.push('BEGIN IMMEDIATE;');
      for (let i = 0; i < st.length; i++) {
        const b = i < stBounds.length ? stBounds[i] : null;
        lines.push("SELECT '__NN_STEP__:" + String(i) + "';");
        if (b) {
          const conds = [];
          if (b.minAff !== null) conds.push('v >= ' + String(b.minAff));
          if (b.maxAff !== null) conds.push('v <= ' + String(b.maxAff));
          const tbl = '_nn_aff_chk_' + String(i);
          lines.push('CREATE TEMP TABLE ' + tbl + '(v INT CHECK(' + conds.join(' AND ') + '));');
          lines.push(st[i].replace(/;+$/, '') + ';');
          lines.push('INSERT INTO ' + tbl + ' VALUES (changes());');
          lines.push("SELECT '__NN_AFF__:' || v FROM " + tbl + ';');
          lines.push('DROP TABLE ' + tbl + ';');
        } else {
          lines.push(st[i].replace(/;+$/, '') + ';');
          lines.push("SELECT '__NN_AFF__:' || changes();");
        }
      }
      if (wrapTx) {
        lines.push("SELECT '__NN_STEP__:-1';");
        lines.push('COMMIT;');
      }
      const res = childProcess.spawnSync(bin, baseCliArgs, {
        input: lines.join('\n') + '\n',
        encoding: 'utf8',
        timeout: spec.queryTimeoutMs,
        maxBuffer: 8 * 1024 * 1024,
      });
      if (res.error) {
        if (res.error.code === 'ETIMEDOUT') return packError('stateless', '', 'timeout', 'sqlite3 exec timed out');
        return packError('stateless', '', 'exec_failed', res.error.message);
      }
      if (res.status !== 0) {
        let failedIdx = null;
        for (const ln of (res.stdout || '').split(/\r?\n/)) {
          if (ln.startsWith('__NN_STEP__:')) {
            const parsedIdx = parseInt(ln.slice(12), 10);
            failedIdx = Number.isFinite(parsedIdx) && parsedIdx >= 0 ? parsedIdx : null;
          }
        }
        const e = mapSqliteCliError(res.stderr);
        return packError('stateless', '', e.dbCode, e.message, '', '', failedIdx);
      }
      const affs = [];
      for (const ln of (res.stdout || '').split(/\r?\n/)) {
        if (ln.startsWith('__NN_AFF__:')) affs.push(parseInt(ln.slice(11), 10) || 0);
      }
      const byteBudget = clamp(argInt(args, 'bb', DEFAULT_BYTE_BUDGET), 256, HARD_BYTE_BUDGET);
      const results = [];
      let totalAff = 0;
      let usedBatchBytes = 256;
      let batchTruncated = false;
      let batchBudgetExhausted = false;
      for (let idx = 0; idx < st.length; idx++) {
        const aff = idx < affs.length ? affs[idx] : 0;
        totalAff += aff;
        const item = { index: idx, kind: 'update', affected_rows: aff };
        if (!batchBudgetExhausted) {
          const itemBytes = Buffer.byteLength(JSON.stringify(item), 'utf8') + (results.length > 0 ? 1 : 0);
          if (usedBatchBytes + itemBytes + 384 > byteBudget) {
            batchTruncated = true;
            batchBudgetExhausted = true;
          } else {
            results.push(item);
            usedBatchBytes += itemBytes;
          }
        }
      }
      const payload = {
        kind: 'batch',
        server,
        session: sessionInfo,
        affected_rows: totalAff,
        results,
        elapsed_ms: Date.now() - t0,
        capabilities,
      };
      if (batchTruncated) payload.truncated = true;
      if (batchBudgetExhausted) payload.budget_exhausted = true;
      return packResult('stateless', '', payload);
    }

    const q = argStr(args, 'q', '').trim();
    if (!q) return packError('stateless', '', 'invalid_argument', 'q or st is required');
    const bound = sqliteBindParams(q, argList(args, 'p')).replace(/;+$/, '') + ';';
    const minAff = argOptInt(args, 'min_aff');
    const maxAff = argOptInt(args, 'max_aff');

    const lines = [];
    if (afterSql) lines.push(afterSql);
    if (minAff !== null || maxAff !== null) {
      const conds = [];
      if (minAff !== null) conds.push('v >= ' + String(minAff));
      if (maxAff !== null) conds.push('v <= ' + String(maxAff));
      lines.push('BEGIN IMMEDIATE;');
      lines.push(bound);
      lines.push('CREATE TEMP TABLE _nn_aff_chk(v INT CHECK(' + conds.join(' AND ') + '));');
      lines.push('INSERT INTO _nn_aff_chk VALUES (changes());');
      lines.push("SELECT '__NN_AFF__:' || v FROM _nn_aff_chk;");
      lines.push('DROP TABLE _nn_aff_chk;');
      lines.push('COMMIT;');
    } else {
      lines.push(bound);
      lines.push("SELECT '__NN_AFF__:' || changes();");
    }

    const res = childProcess.spawnSync(bin, baseCliArgs, {
      input: lines.join('\n') + '\n',
      encoding: 'utf8',
      timeout: spec.queryTimeoutMs,
      maxBuffer: 8 * 1024 * 1024,
    });
    if (res.error) {
      if (res.error.code === 'ETIMEDOUT') return packError('stateless', '', 'timeout', 'sqlite3 exec timed out');
      return packError('stateless', '', 'exec_failed', res.error.message);
    }
    if (res.status !== 0) {
      const e = mapSqliteCliError(res.stderr);
      return packError('stateless', '', e.dbCode, e.message);
    }
    let affected = 0;
    for (const ln of (res.stdout || '').split(/\r?\n/)) {
      if (ln.startsWith('__NN_AFF__:')) affected = parseInt(ln.slice(11), 10) || 0;
    }
    return packResult('stateless', '', {
      kind: 'update',
      server,
      session: sessionInfo,
      affected_rows: affected,
      elapsed_ms: Date.now() - t0,
      capabilities,
    });
  }

  return packError('stateless', '', 'capability_unsupported', 'action not supported in sqlite_cli backend: ' + action);
}

function runOptionalCliSync(action, spec, args, t0) {
  const cliPath = propStr(spec.props, ['cli_path'], '') || (spec.libs.length > 0 ? spec.libs[0] : '');
  if (!cliPath) {
    return packError('stateless', '', 'engine_unsupported', 'engine ' + spec.engine + ' requires explicit cli_path on Node.js runtime');
  }
  const probe = probeCliVersion(cliPath, ['--version']);
  if (!probe.available && !fs.existsSync(cliPath)) {
    return packError('stateless', '', 'cli_missing', 'CLI executable not found: ' + cliPath);
  }
  const server = {
    product: spec.engine || 'CLI',
    version: probe.version,
    driver: cliPath,
    driver_version: probe.version,
    backend: 'cli',
  };
  const capabilities = {
    transactions_interactive: false,
    transactions_batch: false,
    cursors: false,
    cancel: false,
    ddl_extract: false,
    binary_cells: false,
    read_only_session: false,
    structured_mutate: false,
    meta_fallback: false,
  };
  const sessionInfo = { mode: 'stateless', transaction: 'none', read_only: false };
  const cliWarnings = spec.readOnly ? ['read-only session enforcement unsupported on CLI backend'] : [];
  if (action === 'open' || action === 'test' || action === 'ping') {
    const okPayload = {
      kind: 'ok',
      server,
      session: sessionInfo,
      capabilities,
      elapsed_ms: Date.now() - t0,
    };
    if (cliWarnings.length > 0) okPayload.warnings = cliWarnings;
    return packResult('stateless', '', okPayload);
  }
  if (action !== 'query' && action !== 'exec') {
    return packError('stateless', '', 'capability_unsupported', 'action not supported in cli backend: ' + action);
  }
  const st = argList(args, 'st').map((s) => (Buffer.isBuffer(s) ? s.toString('utf8') : String(s)));
  const sql = st.length > 0 ? st.join(';\n') + ';\n' : argStr(args, 'q', '');
  if (!sql.trim()) return packError('stateless', '', 'invalid_argument', 'q or st is required');

  const cliArgsRaw = propStr(spec.props, ['cli_args'], '');
  const cliArgs = cliArgsRaw ? cliArgsRaw.split(/\s+/).filter(Boolean) : [];
  const byteBudget = clamp(argInt(args, 'bb', DEFAULT_BYTE_BUDGET), 256, HARD_BYTE_BUDGET);

  const res = childProcess.spawnSync(cliPath, cliArgs, {
    input: sql,
    encoding: 'utf8',
    timeout: spec.queryTimeoutMs,
    maxBuffer: 8 * 1024 * 1024,
  });
  if (res.error) {
    if (res.error.code === 'ENOENT') return packError('stateless', '', 'cli_missing', 'CLI executable not found: ' + cliPath);
    if (res.error.code === 'ETIMEDOUT') return packError('stateless', '', 'timeout', 'CLI execution timed out');
    return packError('stateless', '', 'exec_failed', res.error.message);
  }
  const combined = ((res.stdout || '') + (res.stderr ? ('\n' + res.stderr) : '')).trim();
  if (res.status !== 0) {
    return packError('stateless', '', 'exec_failed', combined || ('CLI exited with status ' + res.status));
  }
  const dec = truncateUtf8(combined, Math.max(256, byteBudget - 512));
  return packResult('stateless', '', {
    kind: 'raw_text',
    server,
    session: sessionInfo,
    raw_text: dec.text,
    truncated: dec.truncated,
    budget_exhausted: dec.truncated,
    elapsed_ms: Date.now() - t0,
    capabilities,
  });
}

// ============================================================================
// Wire Async Action Dispatcher
// ============================================================================

async function runWireAction(action, spec, args, t0) {
  const sid = argStr(args, 'sid', '');
  const maxRows = clamp(argInt(args, 'mx', DEFAULT_MAX_ROWS), 0, HARD_MAX_ROWS);
  const byteBudget = clamp(argInt(args, 'bb', DEFAULT_BYTE_BUDGET), 256, HARD_BYTE_BUDGET);

  try {
    if (action === 'test') {
      const deadline = t0 + spec.connectTimeoutMs;
      const opened = spec.backend === 'mysql_wire' ? await openMysqlConn(spec, deadline) : await openPgConn(spec, deadline);
      try {
        if (spec.backend === 'mysql_wire') await opened.conn.ping(deadline);
        else await opened.conn.simpleQuery('SELECT 1', 0, 256, 4096, deadline);
        const testPayload = {
          kind: 'ok',
          server: opened.server,
          session: { mode: 'stateful', transaction: 'none', read_only: Boolean(opened.readOnly) },
          capabilities: opened.capabilities,
          elapsed_ms: Date.now() - t0,
        };
        if (opened.warnings && opened.warnings.length > 0) testPayload.warnings = opened.warnings;
        return packResult('stateful', '', testPayload);
      } finally {
        opened.conn.destroy();
      }
    }

    if (action === 'open') {
      evictOldestSessionIfFull();
      const deadline = t0 + spec.connectTimeoutMs;
      const opened = spec.backend === 'mysql_wire' ? await openMysqlConn(spec, deadline) : await openPgConn(spec, deadline);
      const newSid = 's' + (++sessionSeq) + '_' + crypto.randomBytes(4).toString('hex');
      const session = {
        id: newSid,
        backend: spec.backend,
        engine: spec.engine,
        family: spec.family,
        spec,
        conn: opened.conn,
        server: opened.server,
        capabilities: opened.capabilities,
        txState: 'none',
        readOnly: Boolean(opened.readOnly),
        busy: false,
        cursors: new Map(),
        lastUsed: Date.now(),
      };
      sessions.set(newSid, session);
      ensureSweepTimer();
      const openPayload = {
        kind: 'ok',
        server: session.server,
        session: { mode: 'stateful', transaction: 'none', read_only: session.readOnly },
        capabilities: session.capabilities,
        elapsed_ms: Date.now() - t0,
      };
      if (opened.warnings && opened.warnings.length > 0) openPayload.warnings = opened.warnings;
      return packResult('stateful', newSid, openPayload);
    }

    // Actions requiring an existing session (or ephemeral connection for query/exec/ping without sid)
    let session = sid ? sessions.get(sid) : null;
    let ephemeral = false;
    if (sid && !session) {
      return packError('stateful', sid, 'session_not_found', 'database session not found: ' + sid);
    }

    if (action === 'cancel') {
      if (!session) return packError('stateful', sid, 'session_not_found', 'database session not found');
      const deadline = t0 + Math.min(spec.connectTimeoutMs, 10000);
      if (session.backend === 'mysql_wire') await cancelMysqlQuery(session, deadline);
      else await cancelPgQuery(session, deadline);
      const portalsToClose = [];
      if (session.backend === 'pg_wire' && session.cursors) {
        for (const cur of session.cursors.values()) {
          if (cur && !cur.portalExhausted && (cur.portalName || cur.stmtName)) {
            portalsToClose.push({ portalName: cur.portalName, stmtName: cur.stmtName });
          }
        }
        if (session.conn) session.conn.unsyncedCursor = null;
      }
      session.cursors.clear();
      if (session.backend === 'pg_wire' && portalsToClose.length > 0 && session.conn) {
        if (!session.busy) {
          for (let i = 0; i < portalsToClose.length; i++) {
            try {
              await session.conn._closePortalAndSync(portalsToClose[i].portalName, portalsToClose[i].stmtName, deadline);
            } catch (_) {}
          }
          session.txState = session.conn.txStateName();
        } else {
          if (!session.conn.pendingClosePortals) session.conn.pendingClosePortals = [];
          for (let i = 0; i < portalsToClose.length; i++) {
            session.conn.pendingClosePortals.push(portalsToClose[i]);
          }
        }
      }
      return packResult('stateful', session.id, {
        kind: 'ok',
        server: session.server,
        session: { mode: 'stateful', transaction: session.txState, read_only: session.readOnly },
        capabilities: session.capabilities,
        elapsed_ms: Date.now() - t0,
      });
    }

    if (!session) {
      if (action === 'tx' || action === 'fetch' || action === 'close_cursor') {
        return packError('stateful', '', 'session_not_found', 'sid is required for ' + action);
      }
      const deadline = t0 + spec.connectTimeoutMs;
      const opened = spec.backend === 'mysql_wire' ? await openMysqlConn(spec, deadline) : await openPgConn(spec, deadline);
      session = {
        id: '',
        backend: spec.backend,
        engine: spec.engine,
        family: spec.family,
        spec,
        conn: opened.conn,
        server: opened.server,
        capabilities: opened.capabilities,
        txState: 'none',
        readOnly: Boolean(opened.readOnly),
        busy: false,
        cursors: new Map(),
        lastUsed: Date.now(),
      };
      ephemeral = true;
    }

    if (session.busy) {
      return packError('stateful', session.id, 'transaction_state_error', 'session is busy with an active statement');
    }
    session.busy = true;
    session.lastUsed = Date.now();
    const toMs = clamp(argInt(args, 'to', session.spec.queryTimeoutMs), 200, MAX_TIMEOUT_MS);
    const deadline = t0 + toMs;
    const previewBytes = clamp(argInt(args, 'pb', session.spec.previewBytes), 64, HARD_PREVIEW_BYTES);

    try {
      if (action === 'ping') {
        if (session.backend === 'mysql_wire') await session.conn.ping(deadline);
        else {
          await session.conn._closeUnsyncedCursorIfAny(session, deadline);
          await session.conn.simpleQuery('SELECT 1', 0, 256, 4096, deadline);
        }
        return packResult('stateful', session.id, {
          kind: 'ok',
          server: session.server,
          session: { mode: 'stateful', transaction: session.txState, read_only: session.readOnly },
          capabilities: session.capabilities,
          elapsed_ms: Date.now() - t0,
        });
      }

      if (action === 'tx') {
        const op = argStr(args, 'op', '').trim().toLowerCase();
        if (op !== 'begin' && op !== 'commit' && op !== 'rollback') {
          return packError('stateful', session.id, 'invalid_argument', 'invalid tx op: ' + op);
        }
        if (op === 'begin' && (session.txState === 'active' || session.txState === 'failed')) {
          return packError('stateful', session.id, 'transaction_state_error', 'transaction is already active');
        }
        if (session.backend === 'mysql_wire') {
          const sql = op === 'begin' ? (session.readOnly ? 'START TRANSACTION READ ONLY' : 'START TRANSACTION') : (op === 'commit' ? 'COMMIT' : 'ROLLBACK');
          await session.conn.queryText(sql, 0, 256, 4096, deadline);
          session.txState = op === 'begin' ? 'active' : 'none';
        } else {
          await session.conn._closeUnsyncedCursorIfAny(session, deadline);
          if (op === 'commit' || op === 'rollback') session.cursors.clear();
          const sql = op === 'begin' ? (session.readOnly ? 'BEGIN READ ONLY' : 'BEGIN') : (op === 'commit' ? 'COMMIT' : 'ROLLBACK');
          await session.conn.simpleQuery(sql, 0, 256, 4096, deadline);
          session.txState = session.conn.txStateName();
        }
        return packResult('stateful', session.id, {
          kind: 'ok',
          server: session.server,
          session: { mode: 'stateful', transaction: session.txState, read_only: session.readOnly },
          capabilities: session.capabilities,
          elapsed_ms: Date.now() - t0,
        });
      }

      if (action === 'fetch') {
        const qid = argStr(args, 'qid', '');
        if (!qid) return packError('stateful', session.id, 'invalid_argument', 'qid is required');
        const cur = session.cursors.get(qid);
        if (!cur) return packError('stateful', session.id, 'cursor_not_found', 'cursor not found: ' + qid);
        if (session.backend === 'mysql_wire' && cur.kind === 'buffered') {
          cur.lastUsed = Date.now();
          const want = maxRows > 0 ? maxRows : DEFAULT_MAX_ROWS;
          const slice = cur.rows.slice(cur.offset, cur.offset + want);
          const warnings = [];
          const baseRes = {
            kind: 'rows',
            columns: cur.columns,
            rows: [],
            row_count: 0,
            has_more: false,
            truncated: false,
            budget_exhausted: false,
            warnings,
          };
          const budgeted = enforceBudgetOnRows(baseRes, slice, byteBudget);
          if (slice.length > 0 && budgeted.rows.length === 0 && budgeted.budgetExhausted) {
            session.cursors.delete(qid);
            return packError('stateful', session.id, 'result_too_large', 'single row exceeds response byte budget (' + byteBudget + ' bytes)');
          }
          cur.offset += budgeted.rows.length;
          const hasMore = cur.offset < cur.rows.length;
          let truncated = budgeted.budgetExhausted;
          if (!hasMore) {
            session.cursors.delete(qid);
            if (cur.bufferTruncated) {
              truncated = true;
              warnings.push('MySQL buffered cursor reached limit (' + MYSQL_CURSOR_MAX_ROWS + ' rows / 4 MiB); remaining rows were truncated');
            }
          }
          return packResult('stateful', session.id, {
            kind: 'rows',
            columns: cur.columns,
            rows: budgeted.rows,
            row_count: budgeted.rows.length,
            has_more: hasMore,
            cursor_id: hasMore ? qid : undefined,
            truncated,
            budget_exhausted: budgeted.budgetExhausted,
            warnings: warnings.length > 0 ? warnings : undefined,
            server: session.server,
            session: { mode: 'stateful', transaction: session.txState, read_only: session.readOnly },
            capabilities: session.capabilities,
            elapsed_ms: Date.now() - t0,
          });
        }
        if (session.backend !== 'pg_wire') {
          return packError('stateful', session.id, 'capability_unsupported', 'cursors are not supported on ' + session.backend);
        }
        const res = await session.conn.fetchCursor(session, cur, maxRows, byteBudget, deadline);
        session.txState = session.conn.txStateName();
        return packResult('stateful', session.id, Object.assign(res, {
          server: session.server,
          session: { mode: 'stateful', transaction: session.txState, read_only: session.readOnly },
          capabilities: session.capabilities,
          elapsed_ms: Date.now() - t0,
        }));
      }

      if (action === 'close_cursor') {
        const qid = argStr(args, 'qid', '');
        const cur = qid ? session.cursors.get(qid) : null;
        if (cur) {
          session.cursors.delete(qid);
          if (session.backend === 'pg_wire') {
            if (session.conn.unsyncedCursor === cur) session.conn.unsyncedCursor = null;
            if (!cur.portalExhausted) {
              await session.conn._closePortalAndSync(cur.portalName, cur.stmtName, deadline);
            }
            session.txState = session.conn.txStateName();
          }
        }
        return packResult('stateful', session.id, {
          kind: 'ok',
          server: session.server,
          session: { mode: 'stateful', transaction: session.txState, read_only: session.readOnly },
          capabilities: session.capabilities,
          elapsed_ms: Date.now() - t0,
        });
      }

      if (action === 'query') {
        const q = argStr(args, 'q', '').trim();
        if (!q) return packError('stateful', session.id, 'invalid_argument', 'q is required');
        const params = argList(args, 'p');
        let res;
        if (session.backend === 'mysql_wire') {
          const allowBufferedCursor = !ephemeral && maxRows > 0;
          res = params.length > 0
            ? await session.conn.queryPrepared(q, params, maxRows, previewBytes, byteBudget, deadline, allowBufferedCursor)
            : await session.conn.queryText(q, maxRows, previewBytes, byteBudget, deadline, allowBufferedCursor);
          session.txState = (session.conn.statusFlags & MY_SERVER_STATUS_IN_TRANS) ? 'active' : session.txState;
          if (res && res._bufferedRows) {
            const bufferedRows = res._bufferedRows;
            const bufferLimitHit = Boolean(res._bufferLimitHit);
            delete res._bufferedRows;
            delete res._bufferLimitHit;
            if (allowBufferedCursor && bufferedRows.length > 0) {
              while (session.cursors.size >= MAX_CURSORS_PER_SESSION) {
                const oldestKey = session.cursors.keys().next().value;
                session.cursors.delete(oldestKey);
              }
              const qid = 'c' + (++cursorSeq);
              session.cursors.set(qid, {
                qid,
                kind: 'buffered',
                columns: res.columns,
                rows: bufferedRows,
                offset: 0,
                bufferTruncated: bufferLimitHit,
                lastUsed: Date.now(),
              });
              res.cursor_id = qid;
              res.has_more = true;
            }
            if (bufferLimitHit) {
              res.truncated = true;
              if (!Array.isArray(res.warnings)) res.warnings = [];
              res.warnings.push('MySQL buffered cursor reached limit (' + MYSQL_CURSOR_MAX_ROWS + ' rows / 4 MiB); remaining rows were truncated');
            }
          }
        } else {
          res = await session.conn.extendedQuery(session, q, params, maxRows, previewBytes, byteBudget, !ephemeral, deadline);
          session.txState = session.conn.txStateName();
        }
        return packResult('stateful', session.id, Object.assign(res, {
          server: session.server,
          session: { mode: 'stateful', transaction: session.txState, read_only: session.readOnly },
          capabilities: session.capabilities,
          elapsed_ms: Date.now() - t0,
        }));
      }

      if (action === 'exec') {
        const st = argList(args, 'st').map((s) => (Buffer.isBuffer(s) ? s.toString('utf8') : String(s)).trim()).filter(Boolean);
        const stBounds = parseStBounds(args);
        const atomic = argBool(args, 'atomic', false);
        if (st.length > 0) {
          const hasBounds = stBounds.some((b) => b !== null);
          const needTx = atomic || hasBounds;
          const startedTx = needTx && session.txState !== 'active';
          const useSavepoint = needTx && session.txState === 'active';
          if (startedTx) {
            if (session.backend === 'mysql_wire') await session.conn.queryText('START TRANSACTION', 0, 256, 4096, deadline);
            else await session.conn.simpleQuery('BEGIN', 0, 256, 4096, deadline);
          } else if (useSavepoint) {
            if (session.backend === 'mysql_wire') await session.conn.queryText('SAVEPOINT sp_batch', 0, 256, 4096, deadline);
            else await session.conn.simpleQuery('SAVEPOINT sp_batch', 0, 256, 4096, deadline);
          }
          const results = [];
          let totalAff = 0;
          let currentIdx = -1;
          let usedBatchBytes = 256;
          const batchReserve = 384;
          let batchTruncated = false;
          let batchBudgetExhausted = false;
          try {
            for (let i = 0; i < st.length; i++) {
              currentIdx = i;
              const remBudget = batchBudgetExhausted ? 256 : Math.max(256, byteBudget - usedBatchBytes - batchReserve);
              const r = session.backend === 'mysql_wire'
                ? await session.conn.queryText(st[i], maxRows, previewBytes, remBudget, deadline)
                : await session.conn.simpleQuery(st[i], maxRows, previewBytes, remBudget, deadline);
              const aff = typeof r.affected_rows === 'number' ? r.affected_rows : (typeof r.row_count === 'number' ? r.row_count : 0);
              const b = i < stBounds.length ? stBounds[i] : null;
              if (b && ((b.minAff !== null && aff < b.minAff) || (b.maxAff !== null && aff > b.maxAff))) {
                throw dbErr('constraint_violation', 'statement ' + i + ' affected rows ' + aff + ' outside expected bounds [' + (b.minAff !== null ? b.minAff : '-inf') + ', ' + (b.maxAff !== null ? b.maxAff : '+inf') + ']', '', '', { failedIndex: i });
              }
              totalAff += aff;
              if (r.truncated) batchTruncated = true;
              if (r.budget_exhausted) batchBudgetExhausted = true;
              if (!batchBudgetExhausted) {
                const entry = Object.assign({ index: i }, r);
                const itemBytes = Buffer.byteLength(JSON.stringify(entry), 'utf8') + (results.length > 0 ? 1 : 0);
                if (usedBatchBytes + itemBytes + batchReserve > byteBudget) {
                  batchTruncated = true;
                  batchBudgetExhausted = true;
                } else {
                  results.push(entry);
                  usedBatchBytes += itemBytes;
                }
              }
            }
            currentIdx = -1;
            if (startedTx) {
              if (session.backend === 'mysql_wire') await session.conn.queryText('COMMIT', 0, 256, 4096, deadline);
              else await session.conn.simpleQuery('COMMIT', 0, 256, 4096, deadline);
            } else if (useSavepoint) {
              if (session.backend === 'mysql_wire') await session.conn.queryText('RELEASE SAVEPOINT sp_batch', 0, 256, 4096, deadline);
              else await session.conn.simpleQuery('RELEASE SAVEPOINT sp_batch', 0, 256, 4096, deadline);
            }
          } catch (batchErr) {
            if (batchErr && batchErr.failedIndex === undefined && currentIdx >= 0) {
              batchErr.failedIndex = currentIdx;
            }
            if (startedTx) {
              try {
                if (session.backend === 'mysql_wire') await session.conn.queryText('ROLLBACK', 0, 256, 4096, Math.max(deadline, Date.now() + 2000));
                else await session.conn.simpleQuery('ROLLBACK', 0, 256, 4096, Math.max(deadline, Date.now() + 2000));
              } catch (_) {}
            } else if (useSavepoint) {
              try {
                if (session.backend === 'mysql_wire') await session.conn.queryText('ROLLBACK TO SAVEPOINT sp_batch', 0, 256, 4096, Math.max(deadline, Date.now() + 2000));
                else await session.conn.simpleQuery('ROLLBACK TO SAVEPOINT sp_batch', 0, 256, 4096, Math.max(deadline, Date.now() + 2000));
              } catch (_) {}
            }
            throw batchErr;
          }
          if (session.backend === 'pg_wire') session.txState = session.conn.txStateName();
          const batchPayload = {
            kind: 'batch',
            server: session.server,
            session: { mode: 'stateful', transaction: session.txState, read_only: session.readOnly },
            affected_rows: totalAff,
            results,
            elapsed_ms: Date.now() - t0,
            capabilities: session.capabilities,
          };
          if (batchTruncated) batchPayload.truncated = true;
          if (batchBudgetExhausted) batchPayload.budget_exhausted = true;
          return packResult('stateful', session.id, batchPayload);
        }

        const q = argStr(args, 'q', '').trim();
        if (!q) return packError('stateful', session.id, 'invalid_argument', 'q or st is required');
        const params = argList(args, 'p');
        const minAff = argOptInt(args, 'min_aff');
        const maxAff = argOptInt(args, 'max_aff');
        const checkAff = minAff !== null || maxAff !== null;
        const startedTx = checkAff && session.txState !== 'active';
        const useSavepoint = checkAff && session.txState === 'active';

        if (startedTx) {
          if (session.backend === 'mysql_wire') await session.conn.queryText('START TRANSACTION', 0, 256, 4096, deadline);
          else await session.conn.simpleQuery('BEGIN', 0, 256, 4096, deadline);
        } else if (useSavepoint) {
          if (session.backend === 'mysql_wire') await session.conn.queryText('SAVEPOINT sp_aff', 0, 256, 4096, deadline);
          else await session.conn.simpleQuery('SAVEPOINT sp_aff', 0, 256, 4096, deadline);
        }

        let res;
        try {
          if (session.backend === 'mysql_wire') {
            res = params.length > 0
              ? await session.conn.queryPrepared(q, params, maxRows, previewBytes, byteBudget, deadline)
              : await session.conn.queryText(q, maxRows, previewBytes, byteBudget, deadline);
          } else {
            res = await session.conn.extendedQuery(session, q, params, maxRows, previewBytes, byteBudget, false, deadline);
          }

          if (checkAff) {
            const aff = typeof res.affected_rows === 'number' ? res.affected_rows : (typeof res.row_count === 'number' ? res.row_count : 0);
            if ((minAff !== null && aff < minAff) || (maxAff !== null && aff > maxAff)) {
              throw dbErr('constraint_violation', 'affected rows ' + aff + ' outside expected bounds [' + (minAff !== null ? minAff : '-inf') + ', ' + (maxAff !== null ? maxAff : '+inf') + ']');
            }
          }
          if (startedTx) {
            if (session.backend === 'mysql_wire') await session.conn.queryText('COMMIT', 0, 256, 4096, deadline);
            else await session.conn.simpleQuery('COMMIT', 0, 256, 4096, deadline);
          } else if (useSavepoint) {
            if (session.backend === 'mysql_wire') await session.conn.queryText('RELEASE SAVEPOINT sp_aff', 0, 256, 4096, deadline);
            else await session.conn.simpleQuery('RELEASE SAVEPOINT sp_aff', 0, 256, 4096, deadline);
          }
        } catch (execErr) {
          if (startedTx) {
            try {
              if (session.backend === 'mysql_wire') await session.conn.queryText('ROLLBACK', 0, 256, 4096, Math.max(deadline, Date.now() + 2000));
              else await session.conn.simpleQuery('ROLLBACK', 0, 256, 4096, Math.max(deadline, Date.now() + 2000));
            } catch (_) {}
          } else if (useSavepoint) {
            try {
              if (session.backend === 'mysql_wire') await session.conn.queryText('ROLLBACK TO SAVEPOINT sp_aff', 0, 256, 4096, Math.max(deadline, Date.now() + 2000));
              else await session.conn.simpleQuery('ROLLBACK TO SAVEPOINT sp_aff', 0, 256, 4096, Math.max(deadline, Date.now() + 2000));
            } catch (_) {}
          }
          throw execErr;
        }
        if (session.backend === 'pg_wire') session.txState = session.conn.txStateName();
        return packResult('stateful', session.id, Object.assign(res, {
          server: session.server,
          session: { mode: 'stateful', transaction: session.txState, read_only: session.readOnly },
          capabilities: session.capabilities,
          elapsed_ms: Date.now() - t0,
        }));
      }

      return packError('stateful', session.id, 'invalid_argument', 'unsupported action: ' + action);
    } catch (err) {
      const mapped = mapSqlError(err);
      // Destroy dirty/desynced socket on transport/timeout errors
      if (mapped.code === 'timeout' || mapped.code === 'connection_lost' || mapped.code === 'tls_failed' || mapped.code === 'connect_failed') {
        if (!ephemeral && session.id) destroySession(session.id);
        else session.conn.destroy();
      }
      return packError('stateful', ephemeral ? '' : session.id, mapped.code, mapped.message, mapped.sqlState, mapped.vendorCode, mapped.failedIndex);
    } finally {
      session.busy = false;
      session.lastUsed = Date.now();
      if (ephemeral) session.conn.destroy();
    }
  } catch (err) {
    const mapped = mapSqlError(err);
    return packError('stateful', sid, mapped.code, mapped.message, mapped.sqlState, mapped.vendorCode, mapped.failedIndex);
  }
}

// ============================================================================
// Sync Actions (hello, drivers, close) & Main Entry
// ============================================================================

function handleHello(t0) {
  const nodeSqliteInfo = probeNodeSqliteVersion();
  const sqliteProbe = probeCliVersion('sqlite3', ['--version']);
  return packResult('stateful', '', {
    kind: 'hello',
    plugin_id: 'db.manager',
    plugin_ver: '1.0.0',
    runtime: {
      language: 'nodejs',
      version: process.version,
      os: process.platform,
      arch: process.arch,
    },
    tls_available: Boolean(tlsMod),
    backends: [
      { name: 'mysql_wire', backend: 'mysql_wire', available: true, engines: ['mysql', 'mariadb', 'gaussdb_mysql'], tls: Boolean(tlsMod) },
      { name: 'pg_wire', backend: 'pg_wire', available: true, engines: ['postgresql', 'opengauss', 'gaussdb', 'kingbase'], tls: Boolean(tlsMod) },
      { name: 'node_sqlite', backend: 'node_sqlite', available: nodeSqliteInfo.available, version: nodeSqliteInfo.version, engines: ['sqlite'] },
      { name: 'sqlite_cli', backend: 'sqlite_cli', available: sqliteProbe.available, version: sqliteProbe.version, engines: ['sqlite'] },
      { name: 'cli', backend: 'cli', available: true, engines: ['oracle', 'dm', 'opengauss', 'gaussdb', 'kingbase', 'sqlserver'] },
    ],
    capabilities: {
      transactions_interactive: true,
      transactions_batch: true,
      cursors: true,
      cancel: true,
      ddl_extract: true,
      binary_cells: true,
      read_only_session: true,
      structured_mutate: true,
      meta_fallback: false,
    },
    elapsed_ms: Date.now() - t0,
  });
}

function handleDrivers(args, t0) {
  const nodeSqliteInfo = probeNodeSqliteVersion();
  const libs = argList(args, 'libs').map((x) => (Buffer.isBuffer(x) ? x.toString('utf8') : String(x)));
  const cliTargets = [
    { name: 'sqlite3', engine: 'sqlite', verArgs: ['--version'] },
    { name: 'psql', engine: 'postgresql', verArgs: ['--version'] },
    { name: 'mysql', engine: 'mysql', verArgs: ['--version'] },
    { name: 'sqlplus', engine: 'oracle', verArgs: ['-V'] },
    { name: 'sqlcmd', engine: 'sqlserver', verArgs: ['-?'] },
    { name: 'gsql', engine: 'opengauss', verArgs: ['--version'] },
    { name: 'ksql', engine: 'kingbase', verArgs: ['--version'] },
    { name: 'disql', engine: 'dm', verArgs: ['-h'] },
  ];
  const clis = [];
  for (let i = 0; i < cliTargets.length; i++) {
    const t = cliTargets[i];
    const p = probeCliVersion(t.name, t.verArgs);
    clis.push({ name: t.name, engine: t.engine, path: t.name, available: p.available, version: p.version });
  }
  for (let i = 0; i < libs.length; i++) {
    const pth = libs[i].trim();
    if (!pth) continue;
    const exists = fs.existsSync(pth);
    const p = exists ? probeCliVersion(pth, ['--version']) : { available: false, version: '' };
    clis.push({ name: path.basename(pth), engine: 'custom', path: pth, available: exists || p.available, version: p.version });
  }
  return packResult('stateful', '', {
    kind: 'drivers',
    runtime: {
      language: 'nodejs',
      version: process.version,
      os: process.platform,
      arch: process.arch,
      hostname: os.hostname(),
    },
    tls_available: Boolean(tlsMod),
    backends: [
      { name: 'mysql_wire', backend: 'mysql_wire', available: true, tls: Boolean(tlsMod), engines: ['mysql', 'mariadb', 'gaussdb_mysql'] },
      { name: 'pg_wire', backend: 'pg_wire', available: true, tls: Boolean(tlsMod), engines: ['postgresql', 'opengauss', 'gaussdb', 'kingbase'] },
      { name: 'node_sqlite', backend: 'node_sqlite', available: nodeSqliteInfo.available, version: nodeSqliteInfo.version, engines: ['sqlite'] },
      { name: 'sqlite_cli', backend: 'sqlite_cli', available: clis[0].available, version: clis[0].version, engines: ['sqlite'] },
    ],
    clis,
    candidates: [
      { driver: 'mysql_wire', name: 'mysql_wire', backend: 'mysql_wire', loaded: true, source: 'builtin', compatible: true },
      { driver: 'pg_wire', name: 'pg_wire', backend: 'pg_wire', loaded: true, source: 'builtin', compatible: true },
      { driver: 'node_sqlite', name: 'node_sqlite', backend: 'node_sqlite', loaded: nodeSqliteInfo.available, version: nodeSqliteInfo.version, source: 'builtin', compatible: nodeSqliteInfo.available },
      { driver: 'sqlite3', name: 'sqlite3', backend: 'sqlite_cli', loaded: clis[0].available, version: clis[0].version, source: 'cli', compatible: clis[0].available },
    ],
    elapsed_ms: Date.now() - t0,
  });
}

function closeAll() {
  if (sweepTimer) {
    clearInterval(sweepTimer);
    sweepTimer = null;
  }
  for (const sid of Array.from(sessions.keys())) {
    destroySession(sid);
  }
}

module.exports = {
  exec(args) {
    const t0 = Date.now();
    sweepIdle();
    const action = argStr(args, 'a', '').trim().toLowerCase();
    if (!action) {
      return packError('stateless', '', 'invalid_argument', 'action (a) is required');
    }
    if (action === 'hello') return handleHello(t0);
    if (action === 'drivers') return handleDrivers(args, t0);
    if (action === 'meta_fallback') {
      return packError('stateful', argStr(args, 'sid', ''), 'capability_unsupported', 'meta_fallback is not supported on Node.js runtime');
    }
    if (action === 'close') {
      const sid = argStr(args, 'sid', '');
      if (sid) destroySession(sid);
      else closeAll();
      return packResult('stateful', sid, { kind: 'ok', elapsed_ms: Date.now() - t0 });
    }

    const sid = argStr(args, 'sid', '');
    const existing = sid ? sessions.get(sid) : null;
    const rawC = argMap(args, 'c');
    if (sid && !existing && action !== 'open' && action !== 'test') {
      return packError('stateful', sid, 'session_not_found', 'database session not found: ' + sid);
    }
    const spec = existing && Object.keys(rawC).length === 0 ? existing.spec : parseConnSpec(rawC, args);

    if (action === 'fetch' || action === 'close_cursor' || action === 'tx' || action === 'cancel') {
      if (!sid) return packError('stateful', '', 'invalid_argument', 'sid is required for ' + action);
      if (!existing) return packError('stateful', sid, 'session_not_found', 'database session not found: ' + sid);
      if (existing.backend === 'node_sqlite') return runNodeSqliteSync(action, existing.spec, args, t0, existing);
      return runWireAction(action, existing.spec, args, t0);
    }

    if (existing && existing.backend === 'node_sqlite') {
      return runNodeSqliteSync(action, existing.spec, args, t0, existing);
    }
    if (existing && (existing.backend === 'mysql_wire' || existing.backend === 'pg_wire')) {
      return runWireAction(action, existing.spec, args, t0);
    }
    if (spec.backend === 'mysql_wire' || spec.backend === 'pg_wire') {
      return runWireAction(action, spec, args, t0);
    }
    if (spec.backend === 'node_sqlite') {
      return runNodeSqliteSync(action, spec, args, t0, null);
    }
    if (spec.backend === 'sqlite_cli' || spec.family === 'sqlite' || spec.engine === 'sqlite') {
      return runSqliteCliSync(action, spec, args, t0);
    }
    if (spec.backend === 'cli' || propStr(spec.props, ['cli_path'], '') || spec.libs.length > 0) {
      return runOptionalCliSync(action, spec, args, t0);
    }
    return packError('stateless', '', 'engine_unsupported', 'unsupported database engine/backend on Node.js: ' + (spec.engine || spec.backend || 'unknown'));
  },
  close() {
    closeAll();
  },
};
