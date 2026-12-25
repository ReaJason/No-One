'use strict';

const crypto = require('crypto');
const fs = require('fs');
const http = require('http');
const https = require('https');
const net = require('net');
const path = require('path');
const tls = require('tls');
const { URL } = require('url');

const MAX_ACTIVE_TASKS = 8;
const MAX_TERMINAL_TASKS = 100;
const MAX_EVENTS = 200;
const MAX_SAFE_INTEGER = 9007199254740991;
const MAX_URL_BYTES = 8192;
const MAX_PATH_BYTES = 4096;
const MAX_HEADER_BYTES = 64 * 1024;
const MAX_HEADER_LINES = 128;
const MAX_RESPONSE_HEADER_BYTES = 128 * 1024;
const MAX_RESPONSE_HEADER_LINE = 16 * 1024;
const DEFAULT_SLICE_BYTES = 4 * 1024 * 1024;
const DEFAULT_SLICE_MS = 15000;
const IS_WINDOWS = process.platform === 'win32';
const PATH_MODULE = IS_WINDOWS ? path.win32 : path.posix;

const RESERVED_HEADERS = new Set([
  'host', 'range', 'if-range', 'accept-encoding', 'proxy-authorization',
  'proxy-connection', 'connection', 'content-length', 'transfer-encoding',
  'expect', 'te', 'upgrade',
]);
const REDIRECT_CODES = new Set([301, 302, 303, 307, 308]);

const tasks = new Map();

function argValue(args, key, def) {
  if (!args || !Object.prototype.hasOwnProperty.call(args, key) || args[key] === null || args[key] === undefined) {
    return def;
  }
  const value = args[key];
  if (Buffer.isBuffer(value)) return value.toString('utf8');
  if (value instanceof Uint8Array) return Buffer.from(value).toString('utf8');
  if (typeof value === 'boolean') return value ? '1' : '0';
  if (typeof value === 'object' && value.data !== undefined) return String(value.data);
  return String(value);
}

function argPresent(args, key) {
  return args && Object.prototype.hasOwnProperty.call(args, key) && String(argValue(args, key, '')).trim() !== '';
}

function fail(code, message) {
  const err = new Error(String(message || code));
  err.downloadCode = code;
  throw err;
}

function nowISO() {
  return new Date().toISOString();
}

function parseBool(raw, key, def) {
  const value = String(raw === undefined || raw === null ? '' : raw).trim().toLowerCase();
  if (value === '') return def;
  if (value === '1' || value === 'true') return true;
  if (value === '0' || value === 'false') return false;
  fail('invalid_argument', key + ' must be a boolean');
}

function parseIntRange(raw, key, def, minimum, maximum) {
  const value = String(raw === undefined || raw === null ? '' : raw).trim();
  if (value === '') return def;
  if (!/^-?\d+$/.test(value)) fail('invalid_argument', key + ' must be an integer');
  const number = Number(value);
  if (!Number.isSafeInteger(number) || number < minimum || number > maximum) {
    fail('invalid_argument', key + ' must be between ' + minimum + ' and ' + maximum);
  }
  return number;
}

function normalizeHeaders(raw) {
  if (raw === '') return [];
  if (Buffer.byteLength(raw, 'utf8') > MAX_HEADER_BYTES) fail('invalid_argument', 'headers exceed 64 KiB');
  const normalized = String(raw).replace(/\r\n/g, '\n');
  if (normalized.indexOf('\r') >= 0) fail('invalid_argument', 'headers contain a bare carriage return');
  const entries = [];
  const lines = normalized.split('\n');
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    if (!line) continue;
    if (entries.length >= MAX_HEADER_LINES) fail('invalid_argument', 'headers exceed 128 lines');
    const colon = line.indexOf(':');
    if (colon <= 0) fail('invalid_argument', 'invalid header line: ' + line);
    const name = line.slice(0, colon).trim();
    const value = line.slice(colon + 1).trim();
    if (!/^[!#$%&'*+\-.^_`|~0-9A-Za-z]+$/.test(name)) {
      fail('invalid_argument', 'invalid header name: ' + name);
    }
    if (RESERVED_HEADERS.has(name.toLowerCase())) fail('invalid_argument', 'header is reserved: ' + name);
    for (let j = 0; j < value.length; j++) {
      const code = value.charCodeAt(j);
      if (code === 9) continue;
      if (code < 32 || code === 127) fail('invalid_argument', 'header contains control characters: ' + name);
    }
    entries.push({ name, value });
  }
  return entries;
}

function validateURL(raw) {
  if (!raw) fail('invalid_argument', 'url is required');
  if (Buffer.byteLength(raw, 'utf8') > MAX_URL_BYTES) fail('invalid_argument', 'url exceeds 8192 bytes');
  for (let i = 0; i < raw.length; i++) {
    const code = raw.charCodeAt(i);
    if (code <= 32 || code === 127 || /\s/.test(raw[i])) {
      fail('invalid_argument', 'url contains control characters or whitespace');
    }
  }
  let parsed;
  try {
    parsed = new URL(raw);
  } catch (err) {
    fail('invalid_argument', 'invalid URL: ' + err.message);
  }
  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    fail('invalid_argument', 'unsupported URL scheme: ' + parsed.protocol);
  }
  if (!parsed.hostname) fail('invalid_argument', 'URL host is required');
  if (parsed.username || parsed.password) fail('invalid_argument', 'URL userinfo is not supported');
  if (parsed.port) {
    const port = Number(parsed.port);
    if (!Number.isInteger(port) || port < 1 || port > 65535) fail('invalid_argument', 'URL port is invalid');
  }
  return parsed;
}

function validateProxy(raw) {
  if (!raw) return null;
  if (Buffer.byteLength(raw, 'utf8') > MAX_URL_BYTES) fail('invalid_argument', 'proxy_url exceeds 8192 bytes');
  for (let i = 0; i < raw.length; i++) {
    const code = raw.charCodeAt(i);
    if (code <= 32 || code === 127 || /\s/.test(raw[i])) {
      fail('invalid_argument', 'proxy_url contains control characters or whitespace');
    }
  }
  let parsed;
  try {
    parsed = new URL(raw);
  } catch (err) {
    fail('invalid_argument', 'invalid proxy_url: ' + err.message);
  }
  if (parsed.protocol !== 'http:') fail('invalid_argument', 'proxy_url must use http://');
  if (!parsed.hostname) fail('invalid_argument', 'proxy_url host is required');
  if (parsed.username || parsed.password) {
    fail('invalid_argument', 'proxy_url userinfo is not supported; use proxy_username and proxy_password');
  }
  if ((parsed.pathname && parsed.pathname !== '/') || parsed.search || parsed.hash) {
    fail('invalid_argument', 'proxy_url must not contain a path, query, or fragment');
  }
  if (!parsed.port) fail('invalid_argument', 'proxy_url requires an explicit port');
  const port = Number(parsed.port);
  if (!Number.isInteger(port) || port < 1 || port > 65535) fail('invalid_argument', 'proxy_url port is invalid');
  return parsed;
}

function normalizeSHA256(raw) {
  const value = String(raw || '').trim().toLowerCase();
  if (!value) return '';
  if (!/^[0-9a-f]{64}$/.test(value)) {
    fail('invalid_argument', 'expected_sha256 must contain 64 hexadecimal characters');
  }
  return value;
}

function containsControl(value) {
  for (let i = 0; i < value.length; i++) {
    const code = value.charCodeAt(i);
    if (code < 32 || code === 127) return true;
  }
  return false;
}

function isWindowsAbsolute(value) {
  return /^[A-Za-z]:[\\/]/.test(value) || /^\\\\[^\\]+\\[^\\]+/.test(value) || /^\/\/[^/]+\/[^/]+/.test(value);
}

function validateWindowsSegment(part) {
  if (!part) return;
  if (part === '.' || part === '..') fail('invalid_path', 'dest_path must not contain dot traversal segments');
  if (/[<>:"|?*]/.test(part) || part.endsWith('.') || part.endsWith(' ')) {
    fail('invalid_path', 'dest_path contains characters or suffixes invalid on Windows');
  }
  const stem = part.split('.')[0].toUpperCase();
  if (/^(CON|PRN|AUX|NUL|COM[1-9]|LPT[1-9])$/.test(stem)) {
    fail('invalid_path', 'dest_path uses a reserved Windows filename');
  }
}

function validateDestPath(raw) {
  if (!raw) fail('invalid_path', 'dest_path is required');
  if (Buffer.byteLength(raw, 'utf8') > MAX_PATH_BYTES) fail('invalid_path', 'dest_path exceeds 4096 bytes');
  if (containsControl(raw)) fail('invalid_path', 'dest_path contains control characters');
  if (raw.endsWith('/') || (IS_WINDOWS && raw.endsWith('\\'))) fail('invalid_path', 'dest_path must name a file');
  const absolute = IS_WINDOWS ? isWindowsAbsolute(raw) : raw.startsWith('/');
  if (!absolute) fail('invalid_path', 'dest_path must be absolute');
  if (IS_WINDOWS) {
    const normalized = raw.replace(/\//g, '\\');
    let remainder = '';
    if (/^[A-Za-z]:\\/.test(normalized)) {
      remainder = normalized.slice(3).replace(/^\\+/, '');
    } else if (normalized.startsWith('\\\\')) {
      const uncParts = normalized.slice(2).split('\\');
      if (uncParts.length < 3 || !uncParts[0] || !uncParts[1]) {
        fail('invalid_path', 'dest_path must name a file');
      }
      validateWindowsSegment(uncParts[0]);
      validateWindowsSegment(uncParts[1]);
      remainder = uncParts.slice(2).join('\\').replace(/^\\+/, '');
    } else {
      fail('invalid_path', 'dest_path must be absolute');
    }
    if (!remainder) fail('invalid_path', 'dest_path must name a file');
    const parts = remainder.split(/\\+/);
    for (let i = 0; i < parts.length; i++) {
      validateWindowsSegment(parts[i]);
    }
  } else {
    const parts = raw.split(/\/+/);
    for (let i = 0; i < parts.length; i++) {
      const part = parts[i];
      if (!part) continue;
      if (part === '.' || part === '..') fail('invalid_path', 'dest_path must not contain dot traversal segments');
    }
  }
  const base = PATH_MODULE.basename(raw);
  if (!base || base === '.' || base === '..') fail('invalid_path', 'dest_path must name a file');
  return raw;
}

function parseAllowedRoots(raw) {
  if (!raw) return [];
  const normalized = String(raw).replace(/\r\n/g, '\n');
  if (normalized.indexOf('\r') >= 0) fail('invalid_argument', 'allowed_roots contains a bare carriage return');
  const roots = [];
  const lines = normalized.split('\n');
  for (let i = 0; i < lines.length; i++) {
    const root = lines[i].trim();
    if (!root) continue;
    if (Buffer.byteLength(root, 'utf8') > MAX_PATH_BYTES || containsControl(root)) {
      fail('invalid_argument', 'allowed root is invalid: ' + root);
    }
    const absolute = IS_WINDOWS ? isWindowsAbsolute(root) : root.startsWith('/');
    if (!absolute) fail('invalid_argument', 'allowed root must be absolute: ' + root);
    roots.push(root);
  }
  return roots;
}

function canonicalAllowMissing(target) {
  const absolute = PATH_MODULE.resolve(target);
  try {
    return fs.realpathSync(absolute);
  } catch (_) {}
  const tail = [];
  let current = absolute;
  for (let i = 0; i < 128; i++) {
    const parent = PATH_MODULE.dirname(current);
    if (parent === current) break;
    tail.push(PATH_MODULE.basename(current));
    current = parent;
    try {
      const real = fs.realpathSync(current);
      tail.reverse();
      return PATH_MODULE.join.apply(PATH_MODULE, [real].concat(tail));
    } catch (_) {}
  }
  return absolute;
}

function comparablePath(value) {
  let normalized = IS_WINDOWS ? String(value).replace(/\\/g, '/') : String(value);
  while (normalized.length > 1 && normalized.endsWith('/')) normalized = normalized.slice(0, -1);
  if (IS_WINDOWS) {
    normalized = normalized.toLowerCase();
    if (/^[a-z]:$/.test(normalized)) normalized += '/';
  }
  return normalized;
}

function withinRoot(candidate, root) {
  const c = comparablePath(candidate);
  const r = comparablePath(root);
  return c === r || c.startsWith(r.endsWith('/') ? r : r + '/');
}

function withinAnyRoot(candidate, roots) {
  for (let i = 0; i < roots.length; i++) {
    if (withinRoot(candidate, roots[i])) return true;
  }
  return false;
}

function partPath(destPath, taskID) {
  return PATH_MODULE.join(PATH_MODULE.dirname(destPath), '.httpdl-' + taskID + '.part');
}

function validateTaskID(taskID) {
  if (!/^[A-Za-z0-9_-]{1,64}$/.test(taskID || '')) {
    fail('invalid_argument', 'task_id must match [A-Za-z0-9_-]{1,64}');
  }
}

function generateTaskID() {
  return 'httpdl_' + crypto.randomBytes(12).toString('hex');
}

function parseParams(args, actionOverride) {
  const action = String(actionOverride || argValue(args, 'action', 'start')).trim().toLowerCase() || 'start';
  if (!['start', 'probe', 'status', 'cancel', 'list'].includes(action)) {
    fail('invalid_argument', 'unsupported action: ' + action);
  }
  const params = {
    action,
    taskID: argValue(args, 'task_id', '').trim(),
    url: argValue(args, 'url', ''),
    destPath: argValue(args, 'dest_path', ''),
    overwrite: parseBool(argValue(args, 'overwrite', ''), 'overwrite', false),
    createParents: parseBool(argValue(args, 'create_parents', ''), 'create_parents', false),
    followRedirects: parseBool(argValue(args, 'follow_redirects', ''), 'follow_redirects', true),
    maxRedirects: parseIntRange(argValue(args, 'max_redirects', ''), 'max_redirects', 5, 0, 10),
    connectTimeoutMS: parseIntRange(argValue(args, 'connect_timeout_ms', ''), 'connect_timeout_ms', 10000, 500, 30000),
    readTimeoutMS: parseIntRange(argValue(args, 'read_timeout_ms', ''), 'read_timeout_ms', 30000, 500, 30000),
    verifyTLS: parseBool(argValue(args, 'verify_tls', ''), 'verify_tls', true),
    proxyURL: argValue(args, 'proxy_url', '').trim(),
    proxyUsername: argValue(args, 'proxy_username', ''),
    proxyPassword: argValue(args, 'proxy_password', ''),
    maxBytes: parseIntRange(argValue(args, 'max_bytes', ''), 'max_bytes', 0, 0, MAX_SAFE_INTEGER),
    expectedSHA256: normalizeSHA256(argValue(args, 'expected_sha256', '')),
    resume: parseBool(argValue(args, 'resume', ''), 'resume', false),
    restart: parseBool(argValue(args, 'restart', ''), 'restart', false),
    resumeETag: argValue(args, 'resume_etag', ''),
    resumeLastModified: argValue(args, 'resume_last_modified', ''),
    expectedTotalBytes: parseIntRange(argValue(args, 'expected_total_bytes', ''), 'expected_total_bytes', 0, 0, MAX_SAFE_INTEGER),
    sliceBytes: parseIntRange(argValue(args, 'slice_bytes', ''), 'slice_bytes', DEFAULT_SLICE_BYTES, 1, 64 * 1024 * 1024),
    sliceMS: parseIntRange(argValue(args, 'slice_ms', ''), 'slice_ms', DEFAULT_SLICE_MS, 1, 30000),
    allowedRoots: parseAllowedRoots(argValue(args, 'allowed_roots', '')),
    chunked: argPresent(args, 'slice_bytes') || argPresent(args, 'slice_ms'),
  };
  params.headers = normalizeHeaders(argValue(args, 'headers', ''));
  if (params.resume && params.restart) fail('invalid_argument', 'resume and restart cannot both be enabled');
  if (params.taskID) validateTaskID(params.taskID);
  if (action === 'status' || action === 'cancel') {
    if (!params.taskID) fail('invalid_argument', 'task_id is required');
    validateDestPath(params.destPath);
    if (params.allowedRoots.length && !withinAnyRoot(canonicalAllowMissing(params.destPath), params.allowedRoots.map(canonicalAllowMissing))) {
      fail('path_outside_allowed_roots', 'destination path is outside allowed_roots');
    }
  }
  if (action === 'start' || action === 'probe') {
    validateURL(params.url);
    validateProxy(params.proxyURL);
    if (/[\r\n]/.test(params.proxyUsername) || /[\r\n]/.test(params.proxyPassword)) {
      fail('invalid_argument', 'proxy credentials contain CR or LF');
    }
  }
  if (action === 'start') {
    validateDestPath(params.destPath);
    if (params.allowedRoots.length && !withinAnyRoot(canonicalAllowMissing(params.destPath), params.allowedRoots.map(canonicalAllowMissing))) {
      fail('path_outside_allowed_roots', 'destination path is outside allowed_roots');
    }
  }
  return params;
}

function makeEvent(level, kind, message, data) {
  const event = { timestamp: nowISO(), level, kind, message };
  if (data && Object.keys(data).length) event.data = data;
  return event;
}

function addEvent(task, level, kind, message, data) {
  if (!task.events) task.events = [];
  task.events.push(makeEvent(level, kind, message, data));
  if (task.events.length > MAX_EVENTS) task.events = task.events.slice(-MAX_EVENTS);
}

function newTask(params, mode, taskID) {
  const now = nowISO();
  return {
    id: taskID,
    status: 'queued',
    mode,
    request: {
      action: 'start',
      task_id: taskID,
      url: params.url,
      dest_path: params.destPath,
      overwrite: params.overwrite,
      create_parents: params.createParents,
      headers: params.headers,
      follow_redirects: params.followRedirects,
      max_redirects: params.maxRedirects,
      connect_timeout_ms: params.connectTimeoutMS,
      read_timeout_ms: params.readTimeoutMS,
      verify_tls: params.verifyTLS,
      proxy_url: params.proxyURL,
      proxy_username: params.proxyUsername,
      proxy_password: params.proxyPassword,
      max_bytes: params.maxBytes,
      expected_sha256: params.expectedSHA256,
      resume: params.resume,
      restart: params.restart,
      resume_etag: params.resumeETag,
      resume_last_modified: params.resumeLastModified,
      expected_total_bytes: params.expectedTotalBytes,
      slice_bytes: params.sliceBytes,
      slice_ms: params.sliceMS,
      allowed_roots: params.allowedRoots,
    },
    part_path: partPath(params.destPath, taskID),
    bytes_downloaded: 0,
    total_bytes: params.expectedTotalBytes || 0,
    total_bytes_known: params.expectedTotalBytes > 0,
    next_offset: 0,
    slice_completed: false,
    can_retry: false,
    resume_invalidated: false,
    http_status: 0,
    final_url: '',
    response_headers: [],
    redirects: [],
    accept_ranges: false,
    etag: '',
    last_modified: '',
    sha256: '',
    checksum_verified: false,
    error_code: '',
    error_message: '',
    events: [],
    speed_bytes_per_sec: 0,
    created_at: now,
    started_at: '',
    finished_at: '',
    updated_at: now,
    retry_count: 0,
  };
}

function isActiveStatus(status) {
  return status === 'queued' || status === 'running' || status === 'canceling';
}

function isTerminalStatus(status) {
  return status === 'completed' || status === 'failed' || status === 'canceled';
}

function activeTaskCount() {
  let count = 0;
  for (const task of tasks.values()) if (isActiveStatus(task.status)) count++;
  return count;
}

function pruneTerminalTasks() {
  const terminal = [];
  for (const [id, task] of tasks.entries()) {
    if (isTerminalStatus(task.status)) terminal.push({ id, task });
  }
  terminal.sort((a, b) => Date.parse(b.task.updated_at) - Date.parse(a.task.updated_at));
  for (let i = MAX_TERMINAL_TASKS; i < terminal.length; i++) tasks.delete(terminal[i].id);
}

function responseHeadersList(rawHeaders) {
  const out = [];
  if (!Array.isArray(rawHeaders)) return out;
  let total = 0;
  for (let i = 0; i + 1 < rawHeaders.length; i += 2) {
    const name = String(rawHeaders[i]);
    const value = String(rawHeaders[i + 1]);
    const lineBytes = Buffer.byteLength(name + ': ' + value, 'utf8');
    total += lineBytes + 2;
    if (lineBytes > MAX_RESPONSE_HEADER_LINE) fail('network_error', 'HTTP response header line exceeds 16 KiB');
    if (total > MAX_RESPONSE_HEADER_BYTES) fail('network_error', 'HTTP response headers exceed 128 KiB');
    out.push({ name, value });
  }
  return out;
}

function headerValue(headers, name) {
  const lower = name.toLowerCase();
  for (let i = 0; i < headers.length; i++) {
    if (headers[i].name.toLowerCase() === lower) return headers[i].value;
  }
  return '';
}

function parseContentRange(value) {
  const match = /^bytes\s+(\d+)-(\d+)\/(\d+|\*)$/i.exec(String(value || '').trim());
  if (!match) return null;
  const start = Number(match[1]);
  const end = Number(match[2]);
  const total = match[3] === '*' ? -1 : Number(match[3]);
  if (!Number.isSafeInteger(start) || !Number.isSafeInteger(end) || start < 0 || end < start) return null;
  if (total >= 0 && (!Number.isSafeInteger(total) || end >= total)) return null;
  return { start, end, total };
}

function filenameHint(url, headers) {
  const disposition = headerValue(headers, 'content-disposition');
  if (disposition) {
    let match = /filename\*\s*=\s*(?:UTF-8'')?([^;]+)/i.exec(disposition);
    if (match) {
      try {
        return decodeURIComponent(match[1].trim().replace(/^"|"$/g, ''));
      } catch (_) {}
    }
    match = /filename\s*=\s*"([^"]+)"|filename\s*=\s*([^;]+)/i.exec(disposition);
    if (match) return String(match[1] || match[2] || '').trim();
  }
  const parsed = new URL(url);
  const base = PATH_MODULE.basename(parsed.pathname || '');
  return base && base !== '/' ? base : '';
}

function basicProxyAuth(params) {
  if (!params.proxyUsername && !params.proxyPassword) return '';
  return 'Basic ' + Buffer.from(params.proxyUsername + ':' + params.proxyPassword, 'utf8').toString('base64');
}

function originOf(parsed) {
  const scheme = parsed.protocol.toLowerCase();
  const port = parsed.port || (scheme === 'https:' ? '443' : '80');
  return scheme + '//' + parsed.hostname.toLowerCase() + ':' + port;
}

function stripSensitiveHeaders(headers) {
  return headers.filter((entry) => {
    const name = entry.name.toLowerCase();
    return name !== 'authorization' && name !== 'cookie' && name !== 'proxy-authorization';
  });
}

function buildHeaderObject(entries) {
  const out = {};
  for (let i = 0; i < entries.length; i++) {
    const name = entries[i].name;
    const value = entries[i].value;
    if (Object.prototype.hasOwnProperty.call(out, name)) {
      if (Array.isArray(out[name])) out[name].push(value);
      else out[name] = [out[name], value];
    } else {
      out[name] = value;
    }
  }
  return out;
}

function hostHeaderFor(parsed) {
  const defaultPort = parsed.protocol === 'https:' ? '443' : '80';
  return parsed.port && parsed.port !== defaultPort ? parsed.hostname + ':' + parsed.port : parsed.hostname;
}

function classifyNetworkError(err, proxyPhase) {
  if (err && err.downloadCode) return err.downloadCode;
  if (proxyPhase) return 'proxy_connect_failed';
  const text = String((err && (err.code || '')) + ' ' + (err && err.message ? err.message : err));
  if (/TIMEOUT|TIMEDOUT|ETIMEDOUT/i.test(text)) return 'timeout';
  if (/CERT|TLS|SSL|SELF_SIGNED|DEPTH_ZERO|ERR_SSL/i.test(text)) return 'tls_failed';
  if (/HPE_|ERR_HTTP_INVALID/i.test(text)) return 'network_error';
  return 'network_error';
}

function stripBrackets(hostname) {
  const s = String(hostname || '');
  if (s.startsWith('[') && s.endsWith(']')) return s.slice(1, -1);
  return s;
}

function tlsServername(hostname) {
  const host = stripBrackets(hostname);
  return net.isIP(host) ? undefined : host;
}

function codedError(code, message) {
  const err = new Error(String(message || code));
  err.code = code;
  err.downloadCode = code;
  return err;
}

function proxyConnect(params, target, runtime) {
  return new Promise((resolve, reject) => {
    const proxy = new URL(params.proxyURL);
    const authority = target.hostname + ':' + (target.port || (target.protocol === 'https:' ? '443' : '80'));
    const headers = { Host: authority };
    const auth = basicProxyAuth(params);
    if (auth) headers['Proxy-Authorization'] = auth;
    let settled = false;
    let timer = setTimeout(() => {
      if (settled) return;
      settled = true;
      req.destroy();
      reject(codedError('proxy_connect_failed', 'proxy CONNECT timed out'));
    }, params.connectTimeoutMS);
    timer.unref();
    const req = http.request({
      hostname: stripBrackets(proxy.hostname),
      port: Number(proxy.port),
      method: 'CONNECT',
      path: authority,
      headers,
      agent: false,
    });
    if (runtime) runtime.req = req;
    req.on('connect', (res, socket, head) => {
      if (settled) { socket.destroy(); return; }
      settled = true;
      clearTimeout(timer);
      if (runtime && runtime.req === req) runtime.req = null;
      if (res.statusCode < 200 || res.statusCode >= 300) {
        socket.destroy();
        reject(codedError('proxy_connect_failed', 'proxy CONNECT returned HTTP ' + res.statusCode));
        return;
      }
      if (head && head.length > 0) socket.unshift(head);
      resolve(socket);
    });
    req.on('error', (err) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      if (runtime && runtime.req === req) runtime.req = null;
      reject(codedError('proxy_connect_failed', err.message));
    });
    req.end();
  });
}

async function createRequest(params, parsed, method, headers, runtime) {
  const proxy = params.proxyURL ? new URL(params.proxyURL) : null;
  const isHTTPS = parsed.protocol === 'https:';
  const host = stripBrackets(parsed.hostname);
  const port = Number(parsed.port || (isHTTPS ? 443 : 80));
  const requestPath = (parsed.pathname || '/') + (parsed.search || '');

  if (proxy && isHTTPS) {
    if (runtime && runtime.closeRequested) fail('interrupted', 'download interrupted by plugin unload');
    if (runtime && runtime.cancelRequested) fail('canceled', 'download canceled');
    const socket = await proxyConnect(params, parsed, runtime);
    if (runtime && runtime.closeRequested) { socket.destroy(); fail('interrupted', 'download interrupted by plugin unload'); }
    if (runtime && runtime.cancelRequested) { socket.destroy(); fail('canceled', 'download canceled'); }
    socket.setTimeout(0);
    const options = {
      hostname: host,
      port,
      path: requestPath,
      method,
      headers,
      maxHeaderSize: MAX_RESPONSE_HEADER_BYTES,
      rejectUnauthorized: params.verifyTLS,
      servername: tlsServername(host),
    };
    const tlsSocket = tls.connect({
      socket,
      servername: tlsServername(host),
      rejectUnauthorized: params.verifyTLS,
    });
    if (runtime) runtime.socket = tlsSocket;
    await new Promise((resolve, reject) => {
      let done = false;
      const timer = setTimeout(() => {
        if (done) return;
        done = true;
        tlsSocket.destroy();
        reject(codedError('tls_failed', 'TLS handshake timed out'));
      }, params.connectTimeoutMS);
      timer.unref();
      tlsSocket.once('secureConnect', () => {
        if (done) return;
        done = true;
        clearTimeout(timer);
        resolve();
      });
      tlsSocket.once('error', (err) => {
        if (done) return;
        done = true;
        clearTimeout(timer);
        reject(codedError('tls_failed', err.message));
      });
    });
    if (runtime && runtime.socket === tlsSocket) runtime.socket = null;
    if (runtime && runtime.closeRequested) { tlsSocket.destroy(); fail('interrupted', 'download interrupted by plugin unload'); }
    if (runtime && runtime.cancelRequested) { tlsSocket.destroy(); fail('canceled', 'download canceled'); }
    tlsSocket.setTimeout(params.readTimeoutMS);
    const agent = new https.Agent({ keepAlive: false, maxSockets: 1 });
    agent.createConnection = function (_opts, callback) {
      callback(null, tlsSocket);
    };
    return https.request(Object.assign(options, { agent }));
  }

  const options = {
    hostname: host,
    port,
    path: requestPath,
    method,
    headers,
    agent: false,
    maxHeaderSize: MAX_RESPONSE_HEADER_BYTES,
  };
  if (proxy) {
    options.hostname = stripBrackets(proxy.hostname);
    options.port = Number(proxy.port);
    options.path = parsed.protocol + '//' + parsed.host + requestPath;
    const auth = basicProxyAuth(params);
    if (auth) options.headers = Object.assign({}, headers, { 'Proxy-Authorization': auth });
  }
  if (isHTTPS) {
    options.rejectUnauthorized = params.verifyTLS;
    options.servername = tlsServername(host);
    return https.request(options);
  }
  return http.request(options);
}

async function openResponse(params, parsed, method, headers, runtime) {
  const req = await createRequest(params, parsed, method, headers, runtime);
  if (runtime) runtime.req = req;
  return new Promise((resolve, reject) => {
    let settled = false;
    let connectTimer = setTimeout(() => {
      if (settled) return;
      settled = true;
      req.destroy();
      if (runtime) {
        runtime.req = null;
        runtime.res = null;
      }
      reject(codedError('timeout', 'connection timed out'));
    }, params.connectTimeoutMS);
    connectTimer.unref();
    let connected = false;
    const markConnected = () => {
      connected = true;
      clearTimeout(connectTimer);
    };
    req.on('socket', (socket) => {
      socket.setTimeout(params.readTimeoutMS);
      socket.once('connect', markConnected);
      socket.once('secureConnect', markConnected);
      if (socket.connecting === false) markConnected();
      socket.on('timeout', () => {
        if (settled) return;
        settled = true;
        req.destroy();
        if (runtime) {
          runtime.req = null;
          runtime.res = null;
        }
        reject(codedError('timeout', 'request timed out'));
      });
    });
    req.on('response', (res) => {
      if (settled) { res.destroy(); return; }
      settled = true;
      clearTimeout(connectTimer);
      if (runtime) runtime.res = res;
      try {
        responseHeadersList(res.rawHeaders);
      } catch (err) {
        res.destroy();
        if (runtime) {
          runtime.req = null;
          runtime.res = null;
        }
        reject(err);
        return;
      }
      resolve({ req, res });
    });
    req.on('error', (err) => {
      if (settled) return;
      settled = true;
      clearTimeout(connectTimer);
      if (runtime) {
        runtime.req = null;
        runtime.res = null;
      }
      reject(codedError(classifyNetworkError(err, !connected && params.proxyURL), err.message));
    });
    req.end();
  });
}

function requestHeaders(sourceHeaders, parsed, extra) {
  let entries = sourceHeaders.map((entry) => ({ name: entry.name, value: entry.value }));
  entries = entries.filter((entry) => {
    const name = entry.name.toLowerCase();
    return name !== 'host' && name !== 'connection' && name !== 'accept-encoding';
  });
  entries.push({ name: 'Host', value: hostHeaderFor(parsed) });
  entries.push({ name: 'Connection', value: 'close' });
  entries.push({ name: 'Accept-Encoding', value: 'identity' });
  if (extra) {
    for (const key of Object.keys(extra)) {
      if (extra[key] !== '') entries.push({ name: key, value: extra[key] });
    }
  }
  return buildHeaderObject(entries);
}

function responseMeta(res) {
  const headers = responseHeadersList(res.rawHeaders);
  let isChunked = false;
  let bodyLength = 0;
  let hasContentLength = false;
  for (let i = 0; i < headers.length; i++) {
    const lower = headers[i].name.toLowerCase();
    if (lower === 'transfer-encoding' && /chunked/i.test(headers[i].value)) {
      isChunked = true;
    } else if (lower === 'content-length') {
      const tokens = headers[i].value.split(',');
      for (let j = 0; j < tokens.length; j++) {
        const trimmed = tokens[j].trim();
        if (!/^\d+$/.test(trimmed)) fail('network_error', 'invalid Content-Length header: ' + headers[i].value);
        const parsedLen = Number(trimmed);
        if (!Number.isSafeInteger(parsedLen)) fail('network_error', 'Content-Length is out of range');
        if (hasContentLength && parsedLen !== bodyLength) {
          fail('network_error', 'conflicting Content-Length headers');
        }
        bodyLength = parsedLen;
        hasContentLength = true;
      }
    }
  }
  if (isChunked) {
    bodyLength = 0;
    hasContentLength = false;
  }
  const contentRange = parseContentRange(headerValue(headers, 'content-range'));
  const contentLength = contentRange ? (contentRange.total >= 0 ? contentRange.total : 0) : bodyLength;
  const acceptRanges = /bytes/i.test(headerValue(headers, 'accept-ranges')) || Boolean(contentRange);
  const etag = headerValue(headers, 'etag');
  const lastModified = headerValue(headers, 'last-modified');
  return {
    headers,
    bodyLength,
    hasContentLength,
    isChunked,
    contentLength,
    acceptRanges,
    etag,
    lastModified,
    location: headerValue(headers, 'location'),
    contentRange,
  };
}

function resolveRedirect(currentURL, location) {
  try {
    const next = new URL(location, currentURL);
    validateURL(next.toString());
    return next;
  } catch (err) {
    fail('network_error', 'invalid redirect location: ' + (err.message || location));
  }
}

function destinationContext(params) {
  const dest = PATH_MODULE.resolve(params.destPath);
  const parentLiteral = PATH_MODULE.dirname(dest);
  if (params.allowedRoots.length) {
    const canonicalRoots = params.allowedRoots.map(canonicalAllowMissing);
    if (!withinAnyRoot(canonicalAllowMissing(dest), canonicalRoots)) {
      fail('path_outside_allowed_roots', 'destination path is outside allowed_roots');
    }
  }
  let parentStat = null;
  try {
    parentStat = fs.statSync(parentLiteral);
  } catch (err) {
    if (err.code !== 'ENOENT') fail('io_error', err.message);
  }
  if (!parentStat) {
    if (!params.createParents) fail('path_not_found', 'destination parent does not exist');
    fs.mkdirSync(parentLiteral, { recursive: true });
    parentStat = fs.statSync(parentLiteral);
  }
  if (!parentStat.isDirectory()) fail('invalid_path', 'destination parent is not a directory');
  const parentCanonical = fs.realpathSync(parentLiteral);
  const effectiveDest = PATH_MODULE.join(parentCanonical, PATH_MODULE.basename(dest));
  if (params.allowedRoots.length) {
    const canonicalRoots = params.allowedRoots.map(canonicalAllowMissing);
    if (!withinAnyRoot(parentCanonical, canonicalRoots)) {
      fail('path_outside_allowed_roots', 'destination parent is outside allowed_roots');
    }
    if (!withinAnyRoot(effectiveDest, canonicalRoots)) {
      fail('path_outside_allowed_roots', 'resolved destination path is outside allowed_roots');
    }
  }
  let destStat = null;
  try {
    destStat = fs.lstatSync(effectiveDest);
  } catch (err) {
    if (err.code !== 'ENOENT') fail('io_error', err.message);
  }
  if (destStat) {
    if (destStat.isSymbolicLink()) fail('invalid_path', 'destination path is a symbolic link');
    if (!destStat.isFile()) fail('invalid_path', 'destination path is not a regular file');
    if (!params.overwrite) fail('already_exists', 'destination file already exists: ' + effectiveDest);
  }
  const part = partPath(effectiveDest, params.taskID);
  let partStat = null;
  try {
    partStat = fs.lstatSync(part);
  } catch (err) {
    if (err.code !== 'ENOENT') fail('io_error', err.message);
  }
  if (partStat) {
    if (partStat.isSymbolicLink()) fail('invalid_path', 'part path is a symbolic link');
    if (!partStat.isFile()) fail('invalid_path', 'part path is not a regular file');
  }
  return { destPath: effectiveDest, parentDir: parentCanonical, partPath: part };
}

function fsyncAndClose(fd) {
  try { fs.fsyncSync(fd); } catch (_) {}
  fs.closeSync(fd);
}

function writeChunk(fd, chunk) {
  return new Promise((resolve, reject) => {
    let offset = 0;
    const writeNext = () => {
      if (offset >= chunk.length) {
        resolve();
        return;
      }
      fs.write(fd, chunk, offset, chunk.length - offset, null, (err, written) => {
        if (err) {
          reject(err);
          return;
        }
        if (!written) {
          reject(new Error('short write'));
          return;
        }
        offset += written;
        writeNext();
      });
    };
    writeNext();
  });
}

function hashFile(pathname) {
  return new Promise((resolve, reject) => {
    const hash = crypto.createHash('sha256');
    fs.open(pathname, 'r', (openErr, fd) => {
      if (openErr) { reject(openErr); return; }
      const buffer = Buffer.allocUnsafe(64 * 1024);
      const next = () => {
        fs.read(fd, buffer, 0, buffer.length, null, (readErr, bytesRead) => {
          if (readErr) {
            fs.close(fd, () => {});
            reject(readErr);
            return;
          }
          if (bytesRead === 0) {
            fs.close(fd, (closeErr) => closeErr ? reject(closeErr) : resolve(hash.digest('hex')));
            return;
          }
          hash.update(buffer.subarray(0, bytesRead));
          next();
        });
      };
      next();
    });
  });
}

async function streamBody(res, fd, sink, task, offset, deadline) {
  const bodyLength = sink.bodyLength;
  let written = 0;
  let stopped = false;
  let pauseReason = '';
  let bodyError = null;
  let bodyTimedOut = false;
  let sliceTimer = null;
  const maxAllowed = task.request.max_bytes > 0 ? Math.max(0, task.request.max_bytes - offset) : Number.MAX_SAFE_INTEGER;
  const socket = res.socket;
  const onSocketTimeout = () => {
    if (stopped) return;
    bodyTimedOut = true;
    stopped = true;
    res.destroy();
  };
  if (socket) {
    socket.setTimeout(task.request.read_timeout_ms);
    socket.on('timeout', onSocketTimeout);
  }
  if (deadline !== Number.POSITIVE_INFINITY) {
    const remaining = deadline - Date.now();
    if (remaining <= 0) {
      stopped = true;
      pauseReason = 'slice';
      res.destroy();
    } else {
      sliceTimer = setTimeout(() => {
        if (stopped) return;
        stopped = true;
        pauseReason = 'slice';
        res.destroy();
      }, remaining);
      sliceTimer.unref();
    }
  }

  try {
    for await (const chunk of res) {
      if (stopped) {
        if (!pauseReason) pauseReason = 'slice';
        break;
      }
      const remainingMax = maxAllowed - written;
      const remainingSlice = task.mode === 'chunked' ? task.request.slice_bytes - written : Number.POSITIVE_INFINITY;
      if (remainingMax <= 0) {
        pauseReason = 'max_bytes_exceeded';
        stopped = true;
        res.destroy();
        break;
      }
      if (remainingSlice <= 0) {
        pauseReason = 'slice';
        stopped = true;
        res.destroy();
        break;
      }
      let allowed = chunk.length;
      let limitReason = '';
      if (remainingMax < allowed) {
        allowed = remainingMax;
        limitReason = 'max_bytes_exceeded';
      }
      if (remainingSlice < allowed) {
        allowed = remainingSlice;
        limitReason = 'slice';
      }
      try {
        await writeChunk(fd, chunk.subarray(0, allowed));
      } catch (writeErr) {
        stopped = true;
        bodyError = codedError('io_error', writeErr && writeErr.message ? writeErr.message : String(writeErr));
        res.destroy();
        break;
      }
      written += allowed;
      task.bytes_downloaded = offset + written;
      task.next_offset = task.bytes_downloaded;
      if (bodyLength > 0 && written >= bodyLength) {
        stopped = true;
        if (socket) socket.removeListener('timeout', onSocketTimeout);
        res.destroy();
        break;
      }
      if (allowed < chunk.length) {
        pauseReason = limitReason;
        stopped = true;
        res.destroy();
        break;
      }
    }
  } catch (err) {
    if (!stopped) bodyError = codedError(classifyNetworkError(err, false), err.message);
  } finally {
    if (sliceTimer) clearTimeout(sliceTimer);
    if (socket) socket.removeListener('timeout', onSocketTimeout);
  }
  if (bodyTimedOut && !bodyError) bodyError = codedError('timeout', 'read timed out');
  if (!bodyError && !pauseReason && bodyLength > 0 && written < bodyLength) {
    bodyError = codedError('network_error', 'response ended before Content-Length was satisfied');
  }

  return { written, pauseReason, bodyError };
}

async function fetchToPart(params, task, destCtx) {
  const releaseHandles = () => {
    if (!task.runtime) return;
    task.runtime.req = null;
    task.runtime.res = null;
  };
  const parsedStart = validateURL(params.url);
  let current = parsedStart;
  let currentOrigin = originOf(current);
  let headers = params.headers.map((entry) => ({ name: entry.name, value: entry.value }));
  let redirects = 0;
  let existingOffset = 0;
  if (!params.restart && params.resume) {
    try {
      const stat = fs.lstatSync(destCtx.partPath);
      if (stat.isSymbolicLink() || !stat.isFile()) fail('invalid_path', 'part path is not a regular file');
      existingOffset = stat.size;
    } catch (err) {
      if (err.downloadCode) throw err;
      if (err.code !== 'ENOENT') fail('io_error', err.message);
    }
  }
  if (params.maxBytes > 0 && existingOffset > params.maxBytes) {
    fail('max_bytes_exceeded', 'existing part exceeds max_bytes');
  }
  let rangeSent = false;
  let ifRangeSent = '';

  while (true) {
    const extra = {};
    if (existingOffset > 0) {
      extra.Range = 'bytes=' + existingOffset + '-';
      rangeSent = true;
      const trimmedETag = String(params.resumeETag || '').trim();
      const strongETag = trimmedETag && !/^W\//i.test(trimmedETag) ? trimmedETag : '';
      if (strongETag) {
        extra['If-Range'] = strongETag;
        ifRangeSent = strongETag;
      } else if (params.resumeLastModified) {
        extra['If-Range'] = params.resumeLastModified;
        ifRangeSent = params.resumeLastModified;
      }
    }
    const reqHeaders = requestHeaders(headers, current, extra);
    const opened = await openResponse(params, current, 'GET', reqHeaders, task.runtime);
    const res = opened.res;
    let meta;
    try {
      meta = responseMeta(res);
    } catch (err) {
      res.destroy();
      releaseHandles();
      throw err;
    }
    task.http_status = res.statusCode || 0;
    task.final_url = current.toString();
    task.response_headers = meta.headers;
    task.updated_at = nowISO();

    if (params.proxyURL && res.statusCode === 407) {
      res.destroy();
      releaseHandles();
      fail('proxy_connect_failed', 'HTTP proxy returned 407');
    }

    if (params.followRedirects && REDIRECT_CODES.has(res.statusCode) && meta.location) {
      if (redirects >= params.maxRedirects) {
        res.destroy();
        fail('redirect_limit_exceeded', 'redirect limit exceeded');
      }
      task.redirects.push({ url: current.toString(), status_code: res.statusCode, location: meta.location });
      const next = resolveRedirect(current, meta.location);
      const nextOrigin = originOf(next);
      if (nextOrigin !== currentOrigin) headers = stripSensitiveHeaders(headers);
      current = next;
      currentOrigin = nextOrigin;
      redirects++;
      res.destroy();
      releaseHandles();
      addEvent(task, 'info', 'redirect', 'Following redirect', { status_code: String(res.statusCode), location: next.toString() });
      continue;
    }
    if (REDIRECT_CODES.has(res.statusCode)) {
      res.destroy();
      releaseHandles();
      fail('http_status_error', 'HTTP redirect returned without following');
    }
    if (existingOffset > 0) {
      if (res.statusCode === 416) {
        res.destroy();
        task.resume_invalidated = true;
        fail('resume_invalidated', 'server rejected resume range');
      }
      if (res.statusCode === 200) {
        res.destroy();
        task.resume_invalidated = true;
        fail('resume_invalidated', 'server returned 200 for a resumed request');
      }
      if (res.statusCode !== 206) {
        res.destroy();
        fail('resume_invalidated', 'server returned HTTP ' + res.statusCode + ' for a resumed request');
      }
      const range = meta.contentRange;
      if (!range || range.start !== existingOffset) {
        res.destroy();
        task.resume_invalidated = true;
        fail('resume_invalidated', 'Content-Range start does not match the existing part offset');
      }
      if (range.total >= 0 && params.expectedTotalBytes > 0 && range.total !== params.expectedTotalBytes) {
        res.destroy();
        task.resume_invalidated = true;
        fail('resume_invalidated', 'resource total size changed');
      }
      if (params.resumeETag && meta.etag && meta.etag !== params.resumeETag) {
        res.destroy();
        task.resume_invalidated = true;
        fail('resume_invalidated', 'resource ETag changed');
      }
      if (params.resumeLastModified && meta.lastModified && meta.lastModified !== params.resumeLastModified) {
        res.destroy();
        task.resume_invalidated = true;
        fail('resume_invalidated', 'resource Last-Modified changed');
      }
      task.accept_ranges = meta.acceptRanges;
      if (meta.etag) task.etag = meta.etag;
      if (meta.lastModified) task.last_modified = meta.lastModified;
      if (range.total >= 0) {
        task.total_bytes = range.total;
        task.total_bytes_known = true;
      }
    } else {
      if (res.statusCode === 206) {
        const range = meta.contentRange;
        if (!range || range.start !== 0 || range.total <= 0 || range.end + 1 !== range.total) {
          res.destroy();
          fail('network_error', 'unexpected partial 206 response without Range request');
        }
      } else if (res.statusCode !== 200) {
        res.destroy();
        fail('http_status_error', 'HTTP status ' + res.statusCode);
      }
      task.accept_ranges = meta.acceptRanges;
      task.etag = meta.etag;
      task.last_modified = meta.lastModified;
      if (meta.contentLength > 0) {
        task.total_bytes = meta.contentLength;
        task.total_bytes_known = true;
        if (params.expectedTotalBytes > 0 && params.expectedTotalBytes !== meta.contentLength) {
          res.destroy();
          task.resume_invalidated = true;
          fail('resume_invalidated', 'resource total size differs from expected_total_bytes');
        }
      }
    }
    const flags = existingOffset > 0 && !params.restart ? 'a' : 'w';
    let fd;
    try {
      fd = fs.openSync(destCtx.partPath, flags, 0o600);
    } catch (err) {
      res.destroy();
      fail('io_error', err.message);
    }
    const started = Date.now();
    const deadline = task.mode === 'chunked' ? started + task.request.slice_ms : Number.POSITIVE_INFINITY;
    let streamResult;
    try {
      streamResult = await streamBody(res, fd, meta, task, existingOffset, deadline);
    } catch (err) {
      fs.closeSync(fd);
      res.destroy();
      releaseHandles();
      throw err;
    }
    releaseHandles();
    fsyncAndClose(fd);
    if (streamResult.bodyError) {
      res.destroy();
      throw streamResult.bodyError;
    }
    if (streamResult.pauseReason === 'max_bytes_exceeded') {
      res.destroy();
      fail('max_bytes_exceeded', 'download exceeded max_bytes');
    }
    if (streamResult.pauseReason === 'slice') {
      task.slice_completed = true;
      task.status = 'running';
      task.next_offset = existingOffset + streamResult.written;
      task.bytes_downloaded = task.next_offset;
      task.started_at = task.started_at || new Date(started).toISOString();
      task.updated_at = nowISO();
      if (task.started_at) {
        const elapsed = Math.max(1, Date.now() - Date.parse(task.started_at));
        task.speed_bytes_per_sec = Math.round(task.bytes_downloaded * 1000 / elapsed);
      }
      return { terminal: false, sliceCompleted: true };
    }

    const finalSize = existingOffset + streamResult.written;
    task.bytes_downloaded = finalSize;
    task.next_offset = finalSize;
    if (task.total_bytes_known && task.total_bytes >= 0 && finalSize !== task.total_bytes) {
      fail('network_error', 'downloaded size does not match expected total size');
    }
    const sha = await hashFile(destCtx.partPath);
    if (task.runtime && task.runtime.closeRequested) {
      fail('interrupted', 'download interrupted by plugin unload');
    }
    if (task.runtime && task.runtime.cancelRequested) {
      try { unlinkPart(destCtx); } catch (_) {}
      fail('canceled', 'download canceled');
    }
    task.sha256 = sha;
    if (params.expectedSHA256 && sha !== params.expectedSHA256) {
      task.checksum_verified = false;
      task.can_retry = true;
      fail('checksum_mismatch', 'SHA-256 mismatch: expected ' + params.expectedSHA256 + ', got ' + sha);
    }
    task.checksum_verified = Boolean(params.expectedSHA256);
    try {
      const latest = fs.lstatSync(destCtx.destPath);
      if (latest.isSymbolicLink() || !latest.isFile()) fail('invalid_path', 'destination path changed to a non-regular file');
      if (!params.overwrite) fail('already_exists', 'destination file appeared during download');
    } catch (err) {
      if (err.downloadCode) throw err;
      if (err.code !== 'ENOENT') fail('io_error', err.message);
    }
    try {
      fs.renameSync(destCtx.partPath, destCtx.destPath);
    } catch (err) {
      fail('io_error', 'atomic replace failed: ' + err.message);
    }
    task.final_url = current.toString();
    task.status = 'completed';
    task.slice_completed = true;
    task.total_bytes = finalSize;
    task.total_bytes_known = true;
    task.can_retry = false;
    task.resume_invalidated = false;
    task.finished_at = nowISO();
    task.updated_at = task.finished_at;
    task.speed_bytes_per_sec = 0;
    addEvent(task, 'info', 'complete', 'Download completed', { bytes_downloaded: String(finalSize) });
    return { terminal: true, sliceCompleted: true };
  }
}

function setError(task, code, message) {
  task.status = code === 'canceled' ? 'canceled' : 'failed';
  task.error_code = code;
  task.error_message = String(message || code);
  task.finished_at = nowISO();
  task.updated_at = task.finished_at;
  task.speed_bytes_per_sec = 0;
  task.can_retry = code === 'canceled' || code === 'interrupted' || code === 'max_bytes_exceeded' ||
    code === 'checksum_mismatch' || code === 'network_error' || code === 'timeout' ||
    code === 'tls_failed' || code === 'proxy_connect_failed' || code === 'resume_invalidated';
  task.resume_invalidated = code === 'resume_invalidated';
  addEvent(task, 'error', 'error', task.error_message, { error_code: code });
  pruneTerminalTasks();
}

function unlinkPart(destCtx) {
  try {
    const stat = fs.lstatSync(destCtx.partPath);
    if (stat.isSymbolicLink() || !stat.isFile()) fail('invalid_path', 'part path is not a regular file');
    fs.unlinkSync(destCtx.partPath);
  } catch (err) {
    if (err.downloadCode) throw err;
    if (err.code !== 'ENOENT') fail('io_error', err.message);
  }
}

function flatResponse(task, extra) {
  const serializable = Object.assign({}, task);
  delete serializable.runtime;
  const headers = serializable.response_headers || [];
  const redirects = serializable.redirects || [];
  const events = serializable.events || [];
  const base = {
    ok: '1',
    error_code: task.error_code || '',
    error_message: task.error_message || '',
    status: task.status,
    task_id: task.id,
    mode: task.mode,
    bytes_downloaded: String(task.bytes_downloaded || 0),
    total_bytes: String(task.total_bytes || 0),
    next_offset: String(task.next_offset || 0),
    slice_completed: task.slice_completed ? '1' : '0',
    can_retry: task.can_retry ? '1' : '0',
    resume_invalidated: task.resume_invalidated ? '1' : '0',
    http_status: String(task.http_status || 0),
    final_url: task.final_url || '',
    etag: task.etag || '',
    last_modified: task.last_modified || '',
    accept_ranges: task.accept_ranges ? '1' : '0',
    content_length: String(task.total_bytes || 0),
    sha256: task.sha256 || '',
    checksum_verified: task.checksum_verified ? '1' : '0',
    state_json: JSON.stringify(serializable),
    tasks_json: '',
    headers_json: JSON.stringify(headers),
    redirects_json: JSON.stringify(redirects),
    events_json: JSON.stringify(events),
  };
  if (extra) Object.assign(base, extra);
  return base;
}

function errorResponse(code, message, task, extra) {
  const base = task ? flatResponse(task) : {
    error_code: '', error_message: '', status: '', task_id: '', mode: '',
    bytes_downloaded: '0', total_bytes: '0', next_offset: '0', slice_completed: '0',
    can_retry: '0', resume_invalidated: '0', http_status: '0', final_url: '',
    etag: '', last_modified: '', accept_ranges: '0', content_length: '0',
    sha256: '', checksum_verified: '0', state_json: '', tasks_json: '',
    headers_json: '[]', redirects_json: '[]', events_json: '[]',
  };
  base.ok = '0';
  base.error_code = code;
  base.error_message = String(message || code);
  if (extra) Object.assign(base, extra);
  return base;
}

function finalizeBackgroundCanceled(task, destCtx) {
  task.status = 'canceled';
  task.error_code = 'canceled';
  task.error_message = 'download canceled';
  task.finished_at = nowISO();
  task.updated_at = task.finished_at;
  task.can_retry = true;
  task.speed_bytes_per_sec = 0;
  addEvent(task, 'info', 'cancel', 'Download canceled');
  try { unlinkPart(destCtx); } catch (_) {}
  pruneTerminalTasks();
  delete task.runtime;
}

function startBackgroundTask(params, task, destCtx) {
  task.status = 'running';
  task.started_at = nowISO();
  task.updated_at = task.started_at;
  addEvent(task, 'info', 'start', 'Download started', { url: params.url, dest_path: destCtx.destPath });
  const runtime = { cancelRequested: false, closeRequested: false, req: null, res: null, socket: null };
  task.runtime = runtime;
  tasks.set(task.id, task);
  queueMicrotask(() => {
    fetchToPart(params, task, destCtx).then((result) => {
      if (runtime.closeRequested) {
        delete task.runtime;
        return;
      }
      if (runtime.cancelRequested) {
        finalizeBackgroundCanceled(task, destCtx);
        return;
      }
      if (!result.terminal) {
        setError(task, 'io_error', 'background task unexpectedly paused');
        delete task.runtime;
        return;
      }
      delete task.runtime;
    }).catch((err) => {
      if (runtime.closeRequested) {
        delete task.runtime;
        return;
      }
      if (runtime.cancelRequested) {
        finalizeBackgroundCanceled(task, destCtx);
        return;
      }
      setError(task, err.downloadCode || 'io_error', err.message);
      delete task.runtime;
    });
  });
}

function listResponse(params) {
  const canonicalRoots = params && params.allowedRoots && params.allowedRoots.length
    ? params.allowedRoots.map(canonicalAllowMissing)
    : [];
  const all = [];
  for (const task of tasks.values()) {
    if (canonicalRoots.length && task.request && task.request.dest_path) {
      if (!withinAnyRoot(canonicalAllowMissing(task.request.dest_path), canonicalRoots)) {
        continue;
      }
    }
    const summary = Object.assign({}, task);
    delete summary.runtime;
    summary.response_headers = [];
    summary.redirects = [];
    summary.events = [];
    all.push(summary);
  }
  const active = all.filter((task) => isActiveStatus(task.status)).length;
  const summary = {
    total: all.length,
    active,
    queued: all.filter((task) => task.status === 'queued').length,
    running: all.filter((task) => task.status === 'running').length,
    completed: all.filter((task) => task.status === 'completed').length,
    failed: all.filter((task) => task.status === 'failed').length,
    canceled: all.filter((task) => task.status === 'canceled').length,
    canceling: all.filter((task) => task.status === 'canceling').length,
    interrupted: all.filter((task) => task.status === 'failed' && task.error_code === 'interrupted').length,
  };
  return {
    ok: '1',
    error_code: '',
    error_message: '',
    tasks_json: JSON.stringify(all),
    state_json: JSON.stringify({ tasks: all, summary }),
  };
}

function chunkedStatus(params) {
  const destCtx = destinationContext(Object.assign({}, params, { overwrite: true }));
  let bytes = 0;
  let partExists = false;
  try {
    const stat = fs.lstatSync(destCtx.partPath);
    if (stat.isSymbolicLink() || !stat.isFile()) fail('invalid_path', 'part path is not a regular file');
    bytes = stat.size;
    partExists = true;
  } catch (err) {
    if (err.downloadCode) throw err;
    if (err.code !== 'ENOENT') fail('io_error', err.message);
  }
  const state = newTask(params, 'chunked', params.taskID);
  state.status = partExists ? 'running' : 'queued';
  state.bytes_downloaded = bytes;
  state.next_offset = bytes;
  state.total_bytes = params.expectedTotalBytes;
  state.total_bytes_known = params.expectedTotalBytes > 0;
  state.part_exists = partExists;
  state.updated_at = nowISO();
  return flatResponse(state);
}

function probeAttempt(params, method, rangeExtra) {
  return (async () => {
    let current = validateURL(params.url);
    let currentOrigin = originOf(current);
    let headers = params.headers.map((entry) => ({ name: entry.name, value: entry.value }));
    const redirects = [];
    let redirectCount = 0;
    while (true) {
      const extra = Object.assign({}, rangeExtra || {});
      const opened = await openResponse(params, current, method, requestHeaders(headers, current, extra));
      const res = opened.res;
      const meta = responseMeta(res);
      const statusCode = res.statusCode || 0;
      if (params.followRedirects && REDIRECT_CODES.has(statusCode) && meta.location) {
        if (redirectCount >= params.maxRedirects) {
          res.destroy();
          fail('redirect_limit_exceeded', 'redirect limit exceeded');
        }
        redirects.push({ url: current.toString(), status_code: statusCode, location: meta.location });
        const next = resolveRedirect(current, meta.location);
        const nextOrigin = originOf(next);
        if (nextOrigin !== currentOrigin) headers = stripSensitiveHeaders(headers);
        current = next;
        currentOrigin = nextOrigin;
        redirectCount++;
        res.destroy();
        continue;
      }
      if (params.proxyURL && statusCode === 407) {
        res.destroy();
        return {
          error: codedError('proxy_connect_failed', 'HTTP proxy returned 407'),
          statusCode,
          finalURL: current.toString(),
          meta,
          redirects,
          method,
        };
      }
      if (statusCode < 200 || statusCode >= 300) {
        res.destroy();
        return {
          error: codedError('http_status_error', 'HTTP status ' + statusCode),
          statusCode,
          finalURL: current.toString(),
          meta,
          redirects,
          method,
        };
      }
      res.destroy();
      return {
        error: null,
        statusCode,
        finalURL: current.toString(),
        meta,
        redirects,
        method,
        filenameHint: filenameHint(current.toString(), meta.headers),
      };
    }
  })();
}

async function runProbe(params) {
  const started = Date.now();
  try {
    let result = await probeAttempt(params, 'HEAD', {});
    if (result.error && (result.statusCode === 405 || result.statusCode === 501)) {
      result = await probeAttempt(params, 'GET', { Range: 'bytes=0-0' });
    }
    if (result.error) {
      return {
        ok: '0',
        error_code: result.error.code,
        error_message: result.error.message,
        http_status: String(result.statusCode || 0),
        final_url: result.finalURL || '',
        headers_json: JSON.stringify(result.meta ? result.meta.headers : []),
        redirects_json: JSON.stringify(result.redirects || []),
        events_json: '[]',
        content_length: String(result.meta ? result.meta.contentLength : 0),
        accept_ranges: result.meta && result.meta.acceptRanges ? '1' : '0',
        etag: result.meta ? result.meta.etag : '',
        last_modified: result.meta ? result.meta.lastModified : '',
        filename_hint: '',
      };
    }
    const events = [makeEvent('info', 'probe', 'Probe completed', { method: result.method || 'HEAD', duration_ms: String(Date.now() - started) })];
    return {
      ok: '1',
      error_code: '',
      error_message: '',
      status: 'completed',
      http_status: String(result.statusCode),
      final_url: result.finalURL,
      content_length: String(result.meta.contentLength),
      accept_ranges: result.meta.acceptRanges ? '1' : '0',
      etag: result.meta.etag,
      last_modified: result.meta.lastModified,
      filename_hint: result.filenameHint || '',
      headers_json: JSON.stringify(result.meta.headers),
      redirects_json: JSON.stringify(result.redirects),
      events_json: JSON.stringify(events),
    };
  } catch (err) {
    return errorResponse(err.downloadCode || 'network_error', err.message, null, {
      events_json: JSON.stringify([makeEvent('error', 'probe', String(err.message || err), { error_code: err.downloadCode || 'network_error' })]),
    });
  }
}

async function runStart(args, params) {
  let taskID = params.taskID || generateTaskID();
  validateTaskID(taskID);
  const mode = params.chunked ? 'chunked' : 'background';
  const existing = tasks.get(taskID);
  if (existing && isActiveStatus(existing.status)) fail('task_in_progress', 'task is already active: ' + taskID);
  if (mode === 'background' && !existing && activeTaskCount() >= MAX_ACTIVE_TASKS) {
    fail('too_many_tasks', 'maximum active task count reached');
  }
  params.taskID = taskID;
  const destCtx = destinationContext(params);
  if (mode === 'chunked') {
    const task = newTask(params, mode, taskID);
    task.status = 'running';
    task.started_at = nowISO();
    task.part_exists = false;
    const runtime = { cancelRequested: false, closeRequested: false, req: null, res: null };
    task.runtime = runtime;
    if (!params.restart && params.resume) {
      try {
        const stat = fs.lstatSync(destCtx.partPath);
        if (stat.isSymbolicLink() || !stat.isFile()) fail('invalid_path', 'part path is not a regular file');
        task.bytes_downloaded = stat.size;
        task.next_offset = stat.size;
        task.part_exists = true;
      } catch (err) {
        if (err.downloadCode) throw err;
        if (err.code !== 'ENOENT') fail('io_error', err.message);
      }
    }
    try {
      tasks.set(task.id, task);
      await fetchToPart(params, task, destCtx);
      if (runtime.closeRequested) {
        delete task.runtime;
        return flatResponse(task);
      }
      if (task.status !== 'completed') {
        task.status = 'running';
        task.slice_completed = true;
      }
      task.updated_at = nowISO();
      delete task.runtime;
      if (task.status !== 'completed') tasks.delete(task.id);
      return flatResponse(task);
    } catch (err) {
      delete task.runtime;
      if (runtime.closeRequested) {
        return flatResponse(task);
      }
      if (runtime.cancelRequested) {
        task.status = 'canceled';
        task.error_code = 'canceled';
        task.error_message = 'download canceled';
        task.finished_at = nowISO();
        task.updated_at = task.finished_at;
        task.can_retry = true;
        addEvent(task, 'info', 'cancel', 'Download canceled');
        try { unlinkPart(destCtx); } catch (_) {}
        pruneTerminalTasks();
        return errorResponse('canceled', 'download canceled', task);
      }
      const code = err.downloadCode || 'io_error';
      if (code === 'resume_invalidated' || code === 'max_bytes_exceeded') {
        task.status = 'failed';
        task.error_code = code;
        task.error_message = String(err.message || code);
        task.can_retry = true;
        task.finished_at = nowISO();
        task.updated_at = task.finished_at;
        task.resume_invalidated = code === 'resume_invalidated';
        addEvent(task, 'error', 'error', task.error_message, { error_code: code });
      } else if (code !== 'checksum_mismatch') {
        setError(task, code, err.message);
      } else {
        task.status = 'failed';
        task.error_code = code;
        task.error_message = String(err.message || code);
        task.can_retry = true;
        task.finished_at = nowISO();
        task.updated_at = task.finished_at;
        addEvent(task, 'error', 'error', task.error_message, { error_code: code });
      }
      pruneTerminalTasks();
      return errorResponse(code, err.message, task);
    }
  }

  const task = newTask(params, mode, taskID);
  startBackgroundTask(params, task, destCtx);
  return flatResponse(task);
}

function runStatus(args, params) {
  const chunked = params.chunked;
  if (chunked) return chunkedStatus(params);
  const task = tasks.get(params.taskID);
  if (!task) fail('task_not_found', 'task not found: ' + params.taskID);
  task.speed_bytes_per_sec = 0;
  if (task.status === 'running' && task.started_at && task.bytes_downloaded > 0) {
    const elapsed = Math.max(1, Date.now() - Date.parse(task.started_at));
    task.speed_bytes_per_sec = Math.round(task.bytes_downloaded * 1000 / elapsed);
  }
  return flatResponse(task);
}

function runCancel(args, params) {
  const task = tasks.get(params.taskID);
  if (params.chunked) {
    const destCtx = destinationContext(Object.assign({}, params, { overwrite: true, createParents: false }));
    if (task && isActiveStatus(task.status) && task.runtime) {
      task.status = 'canceling';
      task.updated_at = nowISO();
      task.runtime.cancelRequested = true;
      if (task.runtime.res) task.runtime.res.destroy();
      if (task.runtime.req) task.runtime.req.destroy();
      if (task.runtime.socket) task.runtime.socket.destroy();
      return flatResponse(task);
    }
    unlinkPart(destCtx);
    tasks.delete(params.taskID);
    const state = newTask(params, 'chunked', params.taskID);
    state.status = 'canceled';
    state.error_code = 'canceled';
    state.error_message = 'download canceled';
    state.finished_at = nowISO();
    state.updated_at = state.finished_at;
    return flatResponse(state);
  }
  if (!task || !isActiveStatus(task.status)) fail('task_not_found', 'active task not found: ' + params.taskID);
  if (task.request.dest_path !== params.destPath) {
    const activeDest = fs.existsSync(task.request.dest_path) ? fs.realpathSync(task.request.dest_path) : task.request.dest_path;
    const requested = canonicalAllowMissing(params.destPath);
    if (comparablePath(activeDest) !== comparablePath(requested) &&
        comparablePath(task.request.dest_path) !== comparablePath(params.destPath)) {
      fail('invalid_argument', 'dest_path does not match the task destination');
    }
  }
  task.status = 'canceling';
  task.updated_at = nowISO();
  if (task.runtime) {
    task.runtime.cancelRequested = true;
    if (task.runtime.res) task.runtime.res.destroy();
    if (task.runtime.req) task.runtime.req.destroy();
    if (task.runtime.socket) task.runtime.socket.destroy();
  } else {
    task.status = 'canceled';
    task.error_code = 'canceled';
    task.error_message = 'download canceled';
    task.finished_at = nowISO();
    task.updated_at = task.finished_at;
    try {
      unlinkPart(destinationContext(Object.assign({}, params, { overwrite: true, createParents: false })));
    } catch (_) {}
  }
  return flatResponse(task);
}

async function handleExec(args) {
  let params;
  try {
    params = parseParams(args, '');
    if (params.action === 'probe') return await runProbe(params);
    if (params.action === 'start') return await runStart(args, params);
    if (params.action === 'status') return runStatus(args, params);
    if (params.action === 'cancel') return runCancel(args, params);
    if (params.action === 'list') return listResponse(params);
    fail('invalid_argument', 'unsupported action: ' + params.action);
  } catch (err) {
    return errorResponse(err.downloadCode || 'invalid_argument', err.message || String(err), null);
  }
}

function closePlugin() {
  for (const task of tasks.values()) {
    if (!isActiveStatus(task.status)) continue;
    task.status = 'failed';
    task.error_code = 'interrupted';
    task.error_message = 'download interrupted by plugin unload';
    task.can_retry = true;
    task.finished_at = nowISO();
    task.updated_at = task.finished_at;
    task.speed_bytes_per_sec = 0;
    addEvent(task, 'error', 'interrupt', task.error_message, { error_code: 'interrupted' });
    if (task.runtime) {
      task.runtime.closeRequested = true;
      if (task.runtime.res) task.runtime.res.destroy();
      if (task.runtime.req) task.runtime.req.destroy();
      if (task.runtime.socket) task.runtime.socket.destroy();
    }
  }
}

module.exports = {
  exec(args) {
    return handleExec(args || {});
  },
  close() {
    closePlugin();
  },
};
