'use strict';

/**
 * NoOne Site Database Inspector Plugin (db.inspector v1.0.0) for Node.js 16+.
 * Zero external dependencies. Read-only, best-effort discovery of process.env,
 * require.cache pool configs, framework config files, installed drivers/CLIs, and local DB files.
 */

const fs = require('fs');
const path = require('path');
const os = require('os');
const zlib = require('zlib');
const childProcess = require('child_process');

const MAX_SCAN_DEPTH = 4;
const MAX_CONFIG_BYTES = 262144;
const MAX_CANDIDATES = 128;

function argStr(obj, key, def) {
  if (!obj || typeof obj !== 'object') return def;
  const v = obj[key];
  if (v === undefined || v === null) return def;
  if (Buffer.isBuffer(v)) return v.length ? v.toString('utf8') : def;
  return String(v);
}

function argInt(obj, key, def) {
  if (!obj || typeof obj !== 'object') return def;
  const v = obj[key];
  if (v === undefined || v === null || v === '') return def;
  if (typeof v === 'number' && Number.isFinite(v)) return Math.trunc(v);
  if (typeof v === 'bigint') return Number(v);
  const s = Buffer.isBuffer(v) ? v.toString('utf8').trim() : String(v).trim();
  const n = parseInt(s, 10);
  return Number.isFinite(n) ? n : def;
}

function argRoots(obj) {
  const out = [];
  if (!obj || typeof obj !== 'object') return out;
  const v = obj.roots;
  if (Array.isArray(v)) {
    for (let i = 0; i < v.length; i++) {
      const s = Buffer.isBuffer(v[i]) ? v[i].toString('utf8').trim() : String(v[i] || '').trim();
      if (s) out.push(safeRealpath(s));
    }
  } else if (v !== undefined && v !== null) {
    const raw = Buffer.isBuffer(v) ? v.toString('utf8') : String(v);
    const lines = raw.split(/\r?\n/);
    for (let i = 0; i < lines.length; i++) {
      const s = lines[i].trim();
      if (s) out.push(safeRealpath(s));
    }
  }
  return Array.from(new Set(out));
}

function safeRealpath(p) {
  try {
    return fs.realpathSync(p);
  } catch (_) {
    try {
      return path.resolve(p);
    } catch (_2) {
      return p;
    }
  }
}

function isPathUnderRoots(candPath, roots) {
  if (!roots || roots.length === 0) return true;
  if (!candPath) return false;
  const norm = safeRealpath(candPath);
  const isWin = process.platform === 'win32';
  const cmpCand = isWin ? norm.toLowerCase() : norm;
  for (let i = 0; i < roots.length; i++) {
    const cmpRoot = isWin ? roots[i].toLowerCase() : roots[i];
    if (cmpCand === cmpRoot) return true;
    const pfx = cmpRoot.endsWith(path.sep) ? cmpRoot : (cmpRoot + path.sep);
    if (cmpCand.startsWith(pfx)) return true;
  }
  return false;
}

function newCandidate(sourceType, sourceDetail, confidence) {
  return {
    source_type: sourceType,
    source_detail: sourceDetail || '',
    confidence: confidence || 'medium',
    engine: '',
    name_hint: '',
    host: '',
    port: 0,
    database: '',
    schema: '',
    path: '',
    username: '',
    password: '',
    url: '',
    connection_string: '',
    driver_class: '',
    driver_libs: [],
    pool_type: '',
    properties: {},
  };
}

function looksLikeDbUrl(v) {
  const low = String(v || '').trim().toLowerCase();
  return low.startsWith('mysql://') || low.startsWith('mysql2://') || low.startsWith('mariadb://')
    || low.startsWith('postgres://') || low.startsWith('postgresql://')
    || low.startsWith('sqlite://') || low.startsWith('file:')
    || low.startsWith('sqlserver://') || low.startsWith('mssql://')
    || low.startsWith('oracle://') || low.startsWith('jdbc:');
}

function normalizeEngine(raw) {
  const low = String(raw || '').trim().toLowerCase();
  if (low === 'mysql' || low === 'mysql2') return 'mysql';
  if (low === 'mariadb') return 'mariadb';
  if (low === 'pg' || low === 'postgres' || low === 'postgresql') return 'postgresql';
  if (low === 'sqlite' || low === 'sqlite3' || low === 'better-sqlite3') return 'sqlite';
  if (low === 'mssql' || low === 'sqlserver' || low === 'tedious') return 'sqlserver';
  if (low === 'oracle' || low === 'oracledb') return 'oracle';
  if (low === 'dm' || low === 'dameng') return 'dm';
  if (low === 'kingbase' || low === 'kingbase8') return 'kingbase';
  if (low === 'opengauss') return 'opengauss';
  if (low === 'gaussdb') return 'gaussdb';
  return '';
}

function inferEngineFromPrefix(pfx) {
  const up = String(pfx || '').toUpperCase();
  if (up.includes('MARIADB')) return 'mariadb';
  if (up.includes('MYSQL')) return 'mysql';
  if (up.includes('OPENGAUSS')) return 'opengauss';
  if (up.includes('GAUSS')) return 'gaussdb';
  if (up.includes('KINGBASE')) return 'kingbase';
  if (up.includes('POSTGRES') || up === 'PG' || up.startsWith('PG_')) return 'postgresql';
  if (up.includes('SQLSERVER') || up.includes('MSSQL')) return 'sqlserver';
  if (up.includes('ORACLE')) return 'oracle';
  if (up.includes('SQLITE')) return 'sqlite';
  if (up === 'DM' || up.startsWith('DM_') || up.includes('DAMENG')) return 'dm';
  return '';
}

const KNOWN_DB_PREFIXES = new Set([
  'DATABASE', 'DIRECT', 'DB', 'MYSQL', 'MARIADB', 'PG', 'POSTGRES', 'POSTGRESQL',
  'SQLSERVER', 'MSSQL', 'ORACLE', 'SQLITE', 'DM', 'DAMENG', 'KINGBASE', 'GAUSSDB', 'OPENGAUSS',
]);

function parsePort(v) {
  const s = String(v === null || v === undefined ? '' : v).trim();
  if (!/^[0-9]+$/.test(s)) return 0;
  const p = parseInt(s, 10);
  return (p >= 1 && p <= 65535) ? p : 0;
}

function resolvePrismaFileUrl(v, baseDir) {
  let raw = String(v || '').trim();
  if (!raw.toLowerCase().startsWith('file:')) return '';
  raw = raw.slice(5);
  const q = raw.indexOf('?');
  if (q >= 0) raw = raw.slice(0, q);
  if (!raw) return '';
  if (raw === ':memory:') return raw;
  return path.isAbsolute(raw) ? raw : path.resolve(baseDir || process.cwd(), raw);
}

function extractFromEnvMap(kv, sourceType, detailPrefix, conf, candidates, baseDir) {
  const groups = new Map();
  const suffixes = [
    '_JDBC_URL', '_CONNECTION_STRING', '_CONNSTR', '_USERNAME', '_PASSWORD',
    '_DATABASE', '_HOSTNAME', '_DBNAME', '_SCHEMA', '_DRIVER', '_SERVER',
    '_URL', '_URI', '_DSN', '_HOST', '_PORT', '_USER', '_PASS', '_PWD', '_UID', '_DB', '_PATH', '_FILE',
  ];

  function putGroup(pfx, fld, val, origKey) {
    let g = groups.get(pfx);
    if (!g) {
      g = { __keys__: [] };
      groups.set(pfx, g);
    }
    if (!g[fld]) g[fld] = val;
    if (g.__keys__.length < 8 && !g.__keys__.includes(origKey)) g.__keys__.push(origKey);
  }

  for (const [rawK, rawV] of Object.entries(kv || {})) {
    const k = String(rawK || '').trim();
    const v = String(rawV || '').trim();
    if (!k || !v) continue;
    const up = k.toUpperCase();

    if (up === 'PGHOST' || up === 'PGPORT' || up === 'PGDATABASE' || up === 'PGUSER' || up === 'PGPASSWORD') {
      putGroup('PG', up.slice(2), v, k);
      continue;
    }

    if (v.toLowerCase().startsWith('file:')) {
      let matchedPfx = '';
      for (const us of ['_JDBC_URL', '_CONNECTION_STRING', '_CONNSTR', '_URL', '_URI', '_DSN']) {
        if (up.endsWith(us) && up.length > us.length) {
          matchedPfx = up.slice(0, up.length - us.length);
          break;
        }
      }
      if (matchedPfx && (KNOWN_DB_PREFIXES.has(matchedPfx) || matchedPfx.includes('DB') || matchedPfx.includes('SQL') || matchedPfx.includes('PRISMA'))) {
        putGroup(matchedPfx, 'URL', v, k);
      }
      continue;
    }

    if (looksLikeDbUrl(v)) {
      let matchedPfx = '';
      for (const us of ['_JDBC_URL', '_CONNECTION_STRING', '_CONNSTR', '_URL', '_URI', '_DSN']) {
        if (up.endsWith(us) && up.length > us.length) {
          matchedPfx = up.slice(0, up.length - us.length);
          break;
        }
      }
      if (matchedPfx) {
        putGroup(matchedPfx, 'URL', v, k);
      } else {
        const c = newCandidate(sourceType, detailPrefix + k, conf);
        c.name_hint = k;
        c.url = v;
        candidates.push(c);
      }
      continue;
    }

    for (let i = 0; i < suffixes.length; i++) {
      const suf = suffixes[i];
      if (up.endsWith(suf) && up.length > suf.length) {
        const pfx = up.slice(0, up.length - suf.length);
        const fld = suf.slice(1);
        if (KNOWN_DB_PREFIXES.has(pfx) || pfx.includes('DB') || pfx.includes('SQL') || pfx.includes('PG') || pfx.includes('ORACLE')) {
          putGroup(pfx, fld, v, k);
        }
        break;
      }
    }
  }

  for (const [pfx, g] of groups.entries()) {
    if (candidates.length >= MAX_CANDIDATES) break;
    const url = g.JDBC_URL || g.URL || g.URI || g.DSN || '';
    const host = g.HOST || g.HOSTNAME || g.SERVER || '';
    const port = parsePort(g.PORT);
    const db = g.DATABASE || g.DB || g.DBNAME || '';
    const schema = g.SCHEMA || '';
    let fpath = g.PATH || g.FILE || '';
    const user = g.USERNAME || g.USER || g.UID || '';
    const pass = g.PASSWORD || g.PASS || g.PWD || '';

    const strong = Boolean(url || fpath || (host && (KNOWN_DB_PREFIXES.has(pfx) || db || user || pass || port > 0)));
    if (!strong) continue;

    const c = newCandidate(sourceType, detailPrefix + (g.__keys__.length ? g.__keys__.join(',') : (pfx + '_*')), conf);
    c.name_hint = pfx.toLowerCase();
    c.engine = normalizeEngine(g.DRIVER) || inferEngineFromPrefix(pfx);
    if (url && url.toLowerCase().startsWith('file:')) {
      c.engine = 'sqlite';
      if (!fpath) fpath = resolvePrismaFileUrl(url, baseDir);
    } else {
      c.url = url;
    }
    c.host = host;
    c.port = port;
    c.database = db;
    c.schema = schema;
    c.path = fpath;
    c.username = user;
    c.password = pass;
    candidates.push(c);
  }
}

function inspectRequireCache(candidates) {
  if (!require || !require.cache) return;
  const visited = new Set();

  function inspectObj(obj, modId, depth) {
    if (!obj || typeof obj !== 'object' || depth > 3 || candidates.length >= MAX_CANDIDATES) return;
    if (visited.has(obj)) return;
    visited.add(obj);

    const cfg = obj.connectionConfig || obj.connectionParameters || obj.config || obj.options || obj;
    if (cfg && typeof cfg === 'object') {
      const host = typeof cfg.host === 'string' ? cfg.host : (typeof cfg.server === 'string' ? cfg.server : '');
      const database = typeof cfg.database === 'string' ? cfg.database : '';
      const user = typeof cfg.user === 'string' ? cfg.user : (typeof cfg.username === 'string' ? cfg.username : '');
      const password = typeof cfg.password === 'string' ? cfg.password : '';
      const port = parsePort(cfg.port);
      const connStr = typeof cfg.connectionString === 'string' ? cfg.connectionString : '';
      const dialect = typeof cfg.dialect === 'string' ? cfg.dialect : (typeof cfg.client === 'string' ? cfg.client : (typeof cfg.type === 'string' ? cfg.type : ''));
      if ((host && (database || user || password)) || (connStr && looksLikeDbUrl(connStr))) {
        const c = newCandidate('memory_pool', 'require.cache:' + path.basename(modId), 'high');
        c.pool_type = dialect || 'node_pool';
        c.name_hint = database || path.basename(modId);
        c.engine = normalizeEngine(dialect);
        c.host = host;
        c.port = port;
        c.database = database;
        c.username = user;
        c.password = password;
        if (connStr) c.url = connStr;
        candidates.push(c);
        return;
      }
    }

    if (depth < 2) {
      let keys;
      try {
        keys = Object.keys(obj);
      } catch (_) {
        return;
      }
      for (let i = 0; i < Math.min(keys.length, 24); i++) {
        const k = keys[i];
        const lk = k.toLowerCase();
        if (lk.includes('pool') || lk.includes('db') || lk.includes('sequelize') || lk.includes('knex') || lk.includes('prisma') || lk.includes('datasource') || lk === 'default') {
          try {
            const desc = Object.getOwnPropertyDescriptor(obj, k);
            if (desc && 'value' in desc && desc.value && typeof desc.value === 'object') {
              inspectObj(desc.value, modId + '.' + k, depth + 1);
            }
          } catch (_) {}
        }
      }
    }
  }

  for (const [modId, mod] of Object.entries(require.cache)) {
    if (candidates.length >= MAX_CANDIDATES) break;
    if (!mod || !mod.exports || modId.includes('node_modules')) continue;
    try {
      inspectObj(mod.exports, modId, 0);
    } catch (_) {}
  }
}

function discoverAvailableDrivers(drivers) {
  drivers.push({ driver_class: '', jar_path: '', engine_hint: 'mysql', provider: 'builtin', backend: 'mysql_wire' });
  drivers.push({ driver_class: '', jar_path: '', engine_hint: 'postgresql', provider: 'builtin', backend: 'pg_wire' });

  const pkgs = [
    ['mysql2', 'mysql'],
    ['mysql', 'mysql'],
    ['mariadb', 'mariadb'],
    ['pg', 'postgresql'],
    ['sqlite3', 'sqlite'],
    ['better-sqlite3', 'sqlite'],
    ['mssql', 'sqlserver'],
    ['tedious', 'sqlserver'],
    ['oracledb', 'oracle'],
  ];
  for (let i = 0; i < pkgs.length; i++) {
    const [pkg, eng] = pkgs[i];
    try {
      const resolved = require.resolve(pkg, { paths: [process.cwd(), __dirname] });
      drivers.push({ driver_class: pkg, jar_path: resolved, engine_hint: eng, provider: pkg, backend: 'npm' });
    } catch (_) {}
  }

  const clis = [['sqlite3', 'sqlite', ['--version']], ['mysql', 'mysql', ['--version']], ['psql', 'postgresql', ['--version']]];
  for (let i = 0; i < clis.length; i++) {
    const [bin, eng, verArgs] = clis[i];
    try {
      const r = childProcess.spawnSync(bin, verArgs, { timeout: 1500, encoding: 'utf8' });
      if (!r.error && r.status === 0) {
        drivers.push({ driver_class: '', jar_path: bin, engine_hint: eng, provider: bin, backend: bin === 'sqlite3' ? 'sqlite_cli' : 'cli' });
      }
    } catch (_) {}
  }
}

function unquote(s) {
  const t = String(s || '').trim();
  if (t.length >= 2 && ((t[0] === '"' && t[t.length - 1] === '"') || (t[0] === "'" && t[t.length - 1] === "'"))) {
    return t.slice(1, -1);
  }
  return t;
}

function hasSqliteHeader(fp) {
  let fd = -1;
  try {
    fd = fs.openSync(fp, 'r');
    const buf = Buffer.alloc(18);
    const n = fs.readSync(fd, buf, 0, 18, 0);
    if (n < 18) return false;
    if (buf.subarray(0, 15).toString('ascii') !== 'SQLite format 3' || buf[15] !== 0) return false;
    const pageSize = (buf[16] << 8) | buf[17];
    return pageSize === 1 || (pageSize >= 512 && (pageSize & (pageSize - 1)) === 0);
  } catch (_) {
    return false;
  } finally {
    if (fd >= 0) {
      try { fs.closeSync(fd); } catch (_) {}
    }
  }
}

function readTextBounded(fp, maxBytes) {
  let fd = -1;
  try {
    fd = fs.openSync(fp, 'r');
    const buf = Buffer.allocUnsafe(maxBytes);
    let total = 0;
    while (total < maxBytes) {
      const n = fs.readSync(fd, buf, total, maxBytes - total, total);
      if (n <= 0) break;
      total += n;
    }
    return total > 0 ? buf.subarray(0, total).toString('utf8') : '';
  } catch (_) {
    return '';
  } finally {
    if (fd >= 0) {
      try { fs.closeSync(fd); } catch (_) {}
    }
  }
}

function parseDotEnv(text, filePath, envAccum, candidates) {
  const kv = {};
  const lines = text.split(/\r?\n/);
  for (let i = 0; i < lines.length; i++) {
    let line = lines[i].trim();
    if (!line || line.startsWith('#')) continue;
    if (line.startsWith('export ')) line = line.slice(7).trim();
    const eq = line.indexOf('=');
    if (eq <= 0) continue;
    const k = line.slice(0, eq).trim();
    const v = unquote(line.slice(eq + 1));
    if (k && v) {
      kv[k] = v;
      if (!envAccum[k]) envAccum[k] = v;
    }
  }
  extractFromEnvMap(kv, 'config_file', filePath + '#', 'high', candidates, path.dirname(filePath));
}

function parsePrismaSchema(text, filePath, envAccum, candidates) {
  const dsRe = /datasource\s+([A-Za-z0-9_]+)\s*\{([^}]*)\}/g;
  let m;
  while ((m = dsRe.exec(text)) !== null) {
    const name = m[1];
    const body = m[2];
    const provM = /provider\s*=\s*"([^"]+)"/.exec(body);
    const urlM = /url\s*=\s*(?:env\(\s*"([^"]+)"\s*\)|"([^"]+)")/.exec(body);
    let url = '';
    if (urlM) {
      if (urlM[1]) url = process.env[urlM[1]] || envAccum[urlM[1]] || '';
      else if (urlM[2]) url = urlM[2];
    }
    if (!url) continue;
    const c = newCandidate('framework_config', filePath + '#' + name, 'high');
    c.name_hint = name;
    c.engine = normalizeEngine(provM ? provM[1] : '');
    if (url.startsWith('file:')) {
      c.engine = 'sqlite';
      const rel = url.slice(5);
      c.path = path.isAbsolute(rel) ? rel : path.resolve(path.dirname(filePath), rel);
    } else {
      c.url = url;
    }
    candidates.push(c);
  }
}

function parseJsonDbConfig(text, filePath, candidates) {
  let obj;
  try {
    obj = JSON.parse(text);
  } catch (_) {
    return;
  }
  function scan(node, prefix, depth) {
    if (!node || typeof node !== 'object' || depth > 4 || candidates.length >= MAX_CANDIDATES) return;
    if (Array.isArray(node)) {
      for (let i = 0; i < node.length; i++) scan(node[i], prefix + '[' + i + ']', depth + 1);
      return;
    }
    const url = typeof node.url === 'string' ? node.url : (typeof node.uri === 'string' ? node.uri : (typeof node.connectionString === 'string' ? node.connectionString : ''));
    const host = typeof node.host === 'string' ? node.host : (typeof node.hostname === 'string' ? node.hostname : (typeof node.server === 'string' ? node.server : ''));
    const database = typeof node.database === 'string' ? node.database : (typeof node.dbname === 'string' ? node.dbname : '');
    const username = typeof node.username === 'string' ? node.username : (typeof node.user === 'string' ? node.user : '');
    const password = typeof node.password === 'string' ? node.password : '';
    const port = parsePort(node.port);
    const engRaw = typeof node.dialect === 'string' ? node.dialect : (typeof node.type === 'string' ? node.type : (typeof node.client === 'string' ? node.client : ''));
    if ((url && looksLikeDbUrl(url)) || (host && (database || username || password || engRaw))) {
      const c = newCandidate('framework_config', prefix ? (filePath + '#' + prefix) : filePath, 'high');
      c.name_hint = prefix || path.basename(filePath);
      c.engine = normalizeEngine(engRaw);
      c.url = url;
      c.host = host;
      c.port = port;
      c.database = database;
      c.username = username;
      c.password = password;
      candidates.push(c);
    }
    for (const [k, v] of Object.entries(node)) {
      if (v && typeof v === 'object') {
        scan(v, prefix ? (prefix + '.' + k) : k, depth + 1);
      }
    }
  }
  scan(obj, '', 0);
}

function parseJsDbConfigStatic(text, filePath, candidates) {
  const getStr = (keys) => {
    for (let i = 0; i < keys.length; i++) {
      const re = new RegExp('(?:["\']?' + keys[i] + '["\']?)\\s*:\\s*[\'"]([^\'"]+)[\'"]', 'i');
      const m = re.exec(text);
      if (m) return m[1];
    }
    return '';
  };
  const host = getStr(['host', 'hostname', 'server']);
  const database = getStr(['database', 'dbname']);
  const user = getStr(['user', 'username']);
  const password = getStr(['password', 'pass']);
  const client = getStr(['client', 'dialect', 'type']);
  const filename = getStr(['filename']);
  const portM = /(?:["']?port["']?)\s*:\s*([0-9]{1,6})/i.exec(text);
  const port = portM ? parsePort(portM[1]) : 0;

  if (!host && !filename) return;
  const c = newCandidate('framework_config', filePath, 'medium');
  c.name_hint = path.basename(filePath);
  c.engine = normalizeEngine(client) || (filename ? 'sqlite' : '');
  c.host = host;
  c.port = port;
  c.database = database;
  c.username = user;
  c.password = password;
  if (filename) c.path = path.isAbsolute(filename) ? filename : path.resolve(path.dirname(filePath), filename);
  candidates.push(c);
}

function inspectFilesystem(roots, maxFiles, candidates) {
  const scanRoots = [];
  if (roots.length > 0) {
    for (let i = 0; i < roots.length; i++) {
      if (fs.existsSync(roots[i])) scanRoots.push(roots[i]);
    }
  } else {
    const cwd = safeRealpath(process.cwd());
    scanRoots.push(cwd);
    const parent = path.dirname(cwd);
    if (parent && parent !== cwd && parent !== path.parse(cwd).root) {
      // Check immediate config files in parent without deep recursion
      const parentConfigs = ['.env', 'ormconfig.json', 'knexfile.js'];
      for (let i = 0; i < parentConfigs.length; i++) {
        const pf = path.join(parent, parentConfigs[i]);
        if (fs.existsSync(pf)) scanRoots.push(pf);
      }
    }
  }

  let scanned = 0;
  let visitedEntries = 0;
  const maxVisited = Math.max(maxFiles * 16, 512);
  const visited = new Set();
  const envAccum = {};
  const deferredPrisma = [];

  function inspectFile(fp) {
    const base = path.basename(fp);
    const low = base.toLowerCase();

    if (low.endsWith('.sqlite') || low.endsWith('.sqlite3') || low.endsWith('.db')) {
      if (!hasSqliteHeader(fp)) return;
      const c = newCandidate('local_db_file', fp, 'high');
      c.engine = 'sqlite';
      c.name_hint = base;
      c.path = fp;
      candidates.push(c);
      return;
    }

    const isEnv = low === '.env' || low.startsWith('.env.');
    const isPrisma = low === 'schema.prisma';
    const isJson = low === 'ormconfig.json' || low === 'database.json' || low === 'default.json' || low === 'config.json';
    const isJs = low === 'knexfile.js' || low === 'ormconfig.js';
    if (!isEnv && !isPrisma && !isJson && !isJs) return;

    let st;
    try {
      st = fs.statSync(fp);
    } catch (_) {
      return;
    }
    if (!st.isFile() || st.size <= 0 || st.size > MAX_CONFIG_BYTES) return;
    const text = readTextBounded(fp, MAX_CONFIG_BYTES);
    if (!text) return;
    scanned++;

    if (isEnv) parseDotEnv(text, fp, envAccum, candidates);
    else if (isPrisma) deferredPrisma.push({ text, fp });
    else if (isJson) parseJsonDbConfig(text, fp, candidates);
    else if (isJs) parseJsDbConfigStatic(text, fp, candidates);
  }

  function walk(node, depth) {
    if (scanned >= maxFiles || visitedEntries >= maxVisited || candidates.length >= MAX_CANDIDATES) return;
    visitedEntries++;
    let st;
    try {
      st = fs.statSync(node);
    } catch (_) {
      return;
    }
    if (st.isFile()) {
      inspectFile(safeRealpath(node));
      return;
    }
    if (!st.isDirectory() || depth > MAX_SCAN_DEPTH) return;
    const real = safeRealpath(node);
    if (visited.has(real)) return;
    visited.add(real);

    const dname = path.basename(real).toLowerCase();
    if (depth > 0 && (dname === '.git' || dname === 'node_modules' || dname === 'dist' || dname === 'build' || dname === 'logs')) {
      return;
    }

    let entries;
    try {
      entries = fs.readdirSync(real);
    } catch (_) {
      return;
    }
    for (let i = 0; i < entries.length && scanned < maxFiles && visitedEntries < maxVisited && candidates.length < MAX_CANDIDATES; i++) {
      const child = path.join(real, entries[i]);
      let cst;
      try {
        cst = fs.lstatSync(child);
      } catch (_) {
        visitedEntries++;
        continue;
      }
      if (cst.isSymbolicLink()) {
        visitedEntries++;
        continue;
      }
      if (cst.isFile()) {
        visitedEntries++;
        inspectFile(child);
      } else if (cst.isDirectory() && depth < MAX_SCAN_DEPTH) {
        walk(child, depth + 1);
      } else {
        visitedEntries++;
      }
    }
  }

  for (let i = 0; i < scanRoots.length && scanned < maxFiles && visitedEntries < maxVisited; i++) {
    walk(scanRoots[i], 0);
  }
  for (let i = 0; i < deferredPrisma.length; i++) {
    parsePrismaSchema(deferredPrisma[i].text, deferredPrisma[i].fp, envAccum, candidates);
  }
}

function enrichAndFilter(raw, roots) {
  const out = [];
  const seen = new Set();
  for (let i = 0; i < raw.length && out.length < MAX_CANDIDATES; i++) {
    const c = raw[i];
    if (c.url) {
      if (c.url.toLowerCase().startsWith('file:')) {
        c.engine = 'sqlite';
        if (!c.path) c.path = resolvePrismaFileUrl(c.url, process.cwd());
        c.url = '';
      } else {
        try {
          const u = new URL(c.url.replace(/^jdbc:/i, ''));
          const scheme = u.protocol.replace(':', '').toLowerCase();
          if (!c.engine) c.engine = normalizeEngine(scheme);
          if (!c.host && u.hostname) c.host = u.hostname;
          if (!c.port && u.port) c.port = parsePort(u.port);
          if (!c.username && u.username) c.username = decodeURIComponent(u.username);
          if (!c.password && u.password) c.password = decodeURIComponent(u.password);
          if (u.pathname && u.pathname !== '/') {
            if (c.engine === 'sqlite') {
              if (!c.path) c.path = u.pathname;
            } else if (!c.database) {
              c.database = u.pathname.replace(/^\/+/, '');
            }
          }
        } catch (_) {}
      }
    }
    c.port = parsePort(c.port);
    if (!c.engine) c.engine = 'generic';

    if (roots.length > 0) {
      if (c.path && !isPathUnderRoots(c.path, roots)) continue;
      if (c.source_type === 'local_db_file' || c.source_type === 'config_file' || c.source_type === 'framework_config') {
        const hashIdx = c.source_detail.indexOf('#');
        const fp = hashIdx > 0 ? c.source_detail.slice(0, hashIdx) : c.source_detail;
        if (!isPathUnderRoots(fp, roots)) continue;
      }
    }

    const key = [c.engine, c.url, c.host, c.port, c.database, c.path, c.username, c.source_type].join('|');
    if (seen.has(key)) continue;
    seen.add(key);
    out.push(c);
  }
  return out;
}

function packResult(payloadObj) {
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
    ok: true,
    rj: wire,
    z,
    sz: String(origSize),
  };
}

function packError(code, message) {
  return {
    ok: false,
    error_code: String(code || 'inspect_failed'),
    error_message: String(message || code || 'inspect_failed'),
  };
}

module.exports = {
  exec(args) {
    const t0 = Date.now();
    try {
      let action = argStr(args, 'a', 'inspect').trim().toLowerCase();
      if (!action) action = 'inspect';
      if (action !== 'inspect') {
        return packError('invalid_argument', 'unsupported action: ' + action);
      }

      const roots = argRoots(args);
      const maxFiles = Math.max(1, Math.min(256, argInt(args, 'max_files', 64)));
      const candidates = [];
      const availableDrivers = [];
      const warnings = [];

      try {
        discoverAvailableDrivers(availableDrivers);
      } catch (e) {
        warnings.push('driver discovery: ' + e.message);
      }
      try {
        extractFromEnvMap(process.env, 'env_var', 'env:', 'high', candidates, process.cwd());
      } catch (e) {
        warnings.push('env inspection: ' + e.message);
      }
      try {
        inspectRequireCache(candidates);
      } catch (e) {
        warnings.push('require.cache inspection: ' + e.message);
      }
      try {
        inspectFilesystem(roots, maxFiles, candidates);
      } catch (e) {
        warnings.push('filesystem inspection: ' + e.message);
      }

      const finalCandidates = enrichAndFilter(candidates, roots);
      return packResult({
        kind: 'site_db_inspection',
        runtime: {
          language: 'nodejs',
          version: process.version,
          os: process.platform + ' ' + os.release(),
        },
        candidates: finalCandidates,
        available_drivers: availableDrivers,
        warnings,
        elapsed_ms: Date.now() - t0,
      });
    } catch (e) {
      return packError('inspect_failed', e && e.message ? e.message : String(e));
    }
  },
  close() {},
};
