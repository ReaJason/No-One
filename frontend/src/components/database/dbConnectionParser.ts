import type { SysInfoSnapshotData } from '../diagnostics/formatters.ts';
import type { DatabaseConnectionConfig, DatabaseEngine, ProcNetResponse } from '../../types.ts';
import { getEngineMeta } from './dbEngines.ts';

export interface DiscoveredDbEndpoint {
  id: string;
  engine: DatabaseEngine;
  host: string;
  port: number;
  processName?: string;
  source: 'procnet' | 'sysinfo';
}

const KNOWN_DB_PORTS: ReadonlyArray<{
  port: number;
  engine: DatabaseEngine;
  processHint?: RegExp;
}> = [
  { port: 3306, engine: 'mysql' },
  { port: 3307, engine: 'mysql', processHint: /mysql|maria/i },
  { port: 5432, engine: 'postgresql' },
  { port: 5433, engine: 'postgresql', processHint: /postgres|gauss|kingbase/i },
  { port: 1521, engine: 'oracle' },
  { port: 5236, engine: 'dm' },
  { port: 54321, engine: 'kingbase' },
  { port: 1433, engine: 'sqlserver' },
  { port: 8000, engine: 'gaussdb', processHint: /gauss|gs_|opengauss/i },
  { port: 26000, engine: 'opengauss', processHint: /gauss/i },
];

function normalizeListenHost(addr?: string): string {
  const clean = (addr || '').trim().replace(/^\[|\]$/g, '');
  if (!clean || clean === '0.0.0.0' || clean === '::' || clean === '*') {
    return '127.0.0.1';
  }
  return clean;
}

export function discoverTargetDbEndpoints(
  sysInfo?: SysInfoSnapshotData | null,
  procNet?: ProcNetResponse | null
): DiscoveredDbEndpoint[] {
  const results: DiscoveredDbEndpoint[] = [];
  const seen = new Set<string>();

  const pushEndpoint = (ep: DiscoveredDbEndpoint) => {
    const key = `${ep.engine}:${ep.host}:${ep.port}`;
    if (seen.has(key)) return;
    seen.add(key);
    results.push(ep);
  };

  if (procNet?.ports?.length) {
    for (const p of procNet.ports) {
      const isListen = (p.state || '').toUpperCase() === 'LISTEN';
      if (!isListen || !p.local_port) continue;
      const matched = KNOWN_DB_PORTS.find(
        (spec) =>
          spec.port === p.local_port &&
          (!spec.processHint || spec.processHint.test(p.process || ''))
      );
      if (!matched) continue;
      let engine = matched.engine;
      const procLower = (p.process || '').toLowerCase();
      if (procLower.includes('mariadb')) engine = 'mariadb';
      else if (procLower.includes('opengauss')) engine = 'opengauss';
      else if (procLower.includes('gauss')) engine = 'gaussdb';
      else if (procLower.includes('kingbase')) engine = 'kingbase';
      else if (procLower.includes('dmserver')) engine = 'dm';

      const host = normalizeListenHost(p.local_addr);
      pushEndpoint({
        id: `procnet-${engine}-${host}-${p.local_port}`,
        engine,
        host,
        port: p.local_port,
        processName: p.process || undefined,
        source: 'procnet',
      });
    }
  }

  // Extract database hints from sysinfo env vars (e.g. DATABASE_URL, JDBC_URL, MYSQL_HOST, PGHOST)
  const envMap = sysInfo?.env;
  if (envMap && typeof envMap === 'object') {
    for (const [k, rawVal] of Object.entries(envMap)) {
      if (typeof rawVal !== 'string' || !rawVal.trim()) continue;
      const upper = k.toUpperCase();
      if (
        upper.includes('DATABASE_URL') ||
        upper.includes('JDBC') ||
        upper.includes('DB_URL') ||
        upper.includes('DATASOURCE_URL')
      ) {
        const parsed = parseConnectionString(rawVal.trim());
        if (parsed && parsed.engine && parsed.engine !== 'sqlite' && parsed.host) {
          const port = parsed.port || getEngineMeta(parsed.engine).defaultPort;
          pushEndpoint({
            id: `sysinfo-${parsed.engine}-${parsed.host}-${port}`,
            engine: parsed.engine,
            host: parsed.host,
            port,
            processName: k,
            source: 'sysinfo',
          });
        }
      }
    }
  }

  return results;
}

const JDBC_ENGINE_MAP: Record<string, DatabaseEngine> = {
  mysql: 'mysql',
  mariadb: 'mariadb',
  postgresql: 'postgresql',
  postgres: 'postgresql',
  opengauss: 'opengauss',
  gaussdb: 'gaussdb',
  kingbase8: 'kingbase',
  kingbase: 'kingbase',
};

const JDBC_DRIVER_CLASS_MAP: Partial<Record<string, string>> = {
  kingbase8: 'com.kingbase8.Driver',
  kingbase: 'com.kingbase.Driver',
  opengauss: 'org.opengauss.Driver',
  gaussdb: 'com.huawei.gaussdb.jdbc.Driver',
};

const URI_ENGINE_MAP: Record<string, DatabaseEngine> = {
  ...JDBC_ENGINE_MAP,
  sqlserver: 'sqlserver',
  mssql: 'sqlserver',
  oracle: 'oracle',
  dm: 'dm',
};

const SQLSERVER_CONSUMED_KEYS = new Set([
  'databasename',
  'database',
  'user',
  'username',
  'password',
  'encrypt',
  'trustservercertificate',
]);

const ADONET_CONSUMED_KEYS = new Set([
  'provider',
  'driver',
  'server',
  'host',
  'port',
  'data source',
  'database',
  'initial catalog',
  'user id',
  'uid',
  'user',
  'username',
  'password',
  'pwd',
  'ssl mode',
  'sslmode',
  'encrypt',
  'trustservercertificate',
  'trust server certificate',
  'root certificate',
  'sslca',
  'charset',
  'dba privilege',
]);

function resolveEncryptSslSettings(
  encRaw: string,
  tscRaw: string,
  allowStrict = false
): { sslMode: string; sslVerify?: boolean } {
  const enc = encRaw.toLowerCase();
  const tsc = tscRaw.toLowerCase();
  if (enc === 'false' || enc === '0' || enc === 'no') {
    return { sslMode: 'disable', sslVerify: false };
  }
  const encrypted =
    enc === 'true' ||
    enc === '1' ||
    enc === 'yes' ||
    enc === 'mandatory' ||
    (allowStrict && enc === 'strict');
  if (!encrypted) return { sslMode: '' };
  if (tsc === 'false' || tsc === '0' || tsc === 'no') {
    return { sslMode: 'verify-full', sslVerify: true };
  }
  if (tsc === 'true' || tsc === '1' || tsc === 'yes') {
    return { sslMode: 'trust', sslVerify: false };
  }
  return { sslMode: 'require' };
}

function collectExtraProperties(
  original: Record<string, string>,
  consumedKeys: ReadonlySet<string>
): Record<string, string> | undefined {
  const extra: Record<string, string> = {};
  for (const [k, v] of Object.entries(original)) {
    if (!consumedKeys.has(k.toLowerCase())) {
      extra[k] = v;
    }
  }
  return Object.keys(extra).length > 0 ? extra : undefined;
}

function parseJdbcSqlite(rest: string): Partial<DatabaseConnectionConfig> {
  const body = rest.slice(7);
  const qIdx = body.indexOf('?');
  const pathPart = qIdx >= 0 ? body.slice(0, qIdx) : body;
  const props = qIdx >= 0 ? parseQueryProps(body.slice(qIdx + 1)) : undefined;
  return {
    engine: 'sqlite',
    path: pathPart,
    database: pathPart,
    properties: props,
  };
}

function parseJdbcOracle(rest: string, trimmed: string): Partial<DatabaseConnectionConfig> | null {
  const afterAt = rest.replace(/^oracle:thin:@/i, '');
  const qIdx = afterAt.indexOf('?');
  const main = qIdx >= 0 ? afterAt.slice(0, qIdx) : afterAt;
  const props = qIdx >= 0 ? parseQueryProps(afterAt.slice(qIdx + 1)) : undefined;
  if (main.startsWith('//')) {
    const m = main.slice(2).match(/^([^:/]+)(?::(\d+))?(?:\/(.+))?$/);
    if (!m) return null;
    return {
      engine: 'oracle',
      host: m[1],
      port: m[2] ? Number(m[2]) : 1521,
      database: m[3] || '',
      oracle: { address_mode: 'service' },
      properties: props,
    };
  }
  if (/^\s*\(/i.test(main)) {
    const hostMatch = main.match(/HOST\s*=\s*([^)\s]+)/i);
    const portMatch = main.match(/PORT\s*=\s*(\d+)/i);
    const svcMatch = main.match(/SERVICE_NAME\s*=\s*([^)\s]+)/i);
    const sidMatch = main.match(/SID\s*=\s*([^)\s]+)/i);
    const addrMode: 'service' | 'sid' = sidMatch && !svcMatch ? 'sid' : 'service';
    return {
      engine: 'oracle',
      host: hostMatch?.[1] || '127.0.0.1',
      port: portMatch ? Number(portMatch[1]) : 1521,
      database: svcMatch?.[1] || sidMatch?.[1] || '',
      oracle: { address_mode: addrMode },
      url_override: trimmed,
      properties: props,
    };
  }
  const m = main.match(/^([^:]+):(\d+):(.+)$/);
  if (!m) return null;
  return {
    engine: 'oracle',
    host: m[1],
    port: Number(m[2]),
    database: m[3],
    oracle: { address_mode: 'sid' },
    properties: props,
  };
}

function parseJdbcSqlServer(rest: string): Partial<DatabaseConnectionConfig> {
  const body = rest.slice('sqlserver://'.length);
  const parts = body.split(';');
  const [host, portStr] = (parts[0] || '').split(':');
  const rawKv = parseSemicolonKVPreserveCase(parts.slice(1).join(';'));
  const kv = rawKv.lower;
  const { sslMode, sslVerify } = resolveEncryptSslSettings(
    kv.encrypt || '',
    kv.trustservercertificate || '',
    true
  );
  return {
    engine: 'sqlserver',
    host: host || '127.0.0.1',
    port: portStr ? Number(portStr) : 1433,
    database: kv.databasename || kv.database || '',
    username: kv.user || kv.username || '',
    password: kv.password || '',
    ssl_mode: sslMode,
    ssl_verify: sslVerify,
    properties: collectExtraProperties(rawKv.original, SQLSERVER_CONSUMED_KEYS),
  };
}

function parseJdbcDm(rest: string, trimmed: string): Partial<DatabaseConnectionConfig> {
  const body = rest.replace(/^dm:(\/\/)?/i, '');
  const qIdx = body.indexOf('?');
  const mainPart = qIdx >= 0 ? body.slice(0, qIdx) : body;
  const props = qIdx >= 0 ? parseQueryProps(body.slice(qIdx + 1)) : {};
  const lowerKeyMap = new Map<string, string>();
  for (const k of Object.keys(props)) {
    lowerKeyMap.set(k.toLowerCase(), k);
  }
  const getPropCI = (...names: string[]): string => {
    for (const n of names) {
      const orig = lowerKeyMap.get(n.toLowerCase());
      if (orig !== undefined && props[orig] !== undefined) return props[orig];
    }
    return '';
  };
  const slashIdx = mainPart.indexOf('/');
  const authority = slashIdx >= 0 ? mainPart.slice(0, slashIdx) : mainPart;
  const dbPathPart = slashIdx >= 0 ? mainPart.slice(slashIdx + 1) : '';
  const [host, portStr] = (authority.split(',')[0] || authority).split(':');
  const cleanedProps = { ...props };
  for (const removeKey of ['user', 'username', 'password']) {
    const orig = lowerKeyMap.get(removeKey);
    if (orig !== undefined) delete cleanedProps[orig];
  }
  const propPort = getPropCI('port');
  return {
    engine: 'dm',
    host: host || getPropCI('host') || '127.0.0.1',
    port: portStr ? Number(portStr) : propPort ? Number(propPort) : 5236,
    database: dbPathPart || undefined,
    schema: getPropCI('schema'),
    username: getPropCI('user', 'username'),
    password: getPropCI('password'),
    url_override: trimmed,
    java: { driver_class: 'dm.jdbc.driver.DmDriver' },
    properties: Object.keys(cleanedProps).length > 0 ? cleanedProps : undefined,
  };
}

function parseJdbcConnectionString(trimmed: string): Partial<DatabaseConnectionConfig> | null {
  const rest = trimmed.slice(5);
  if (/^sqlite:/i.test(rest)) return parseJdbcSqlite(rest);
  if (/^oracle:thin:@/i.test(rest)) return parseJdbcOracle(rest, trimmed);
  if (/^sqlserver:\/\//i.test(rest)) return parseJdbcSqlServer(rest);
  if (/^h2:/i.test(rest)) {
    return parseGenericJdbcUrl(trimmed, rest.slice(3), 'org.h2.Driver', 9092);
  }
  if (/^hsqldb:/i.test(rest)) {
    return parseGenericJdbcUrl(trimmed, rest.slice(7), 'org.hsqldb.jdbc.JDBCDriver', 9001);
  }
  if (/^derby:/i.test(rest)) {
    const derbyBody = rest.slice(6);
    const derbyDriver = derbyBody.startsWith('//')
      ? 'org.apache.derby.jdbc.ClientDriver'
      : 'org.apache.derby.jdbc.EmbeddedDriver';
    return parseGenericJdbcUrl(trimmed, derbyBody, derbyDriver, 1527);
  }
  if (/^dm:/i.test(rest)) return parseJdbcDm(rest, trimmed);

  const jdbcProtoMatch = rest.match(
    /^(mysql|mariadb|postgresql|postgres|opengauss|gaussdb|kingbase8|kingbase):\/\/(.+)$/i
  );
  if (!jdbcProtoMatch) return null;
  const scheme = jdbcProtoMatch[1].toLowerCase();
  const parsed = parseStandardUrl(
    `http://${jdbcProtoMatch[2]}`,
    JDBC_ENGINE_MAP[scheme] || 'generic'
  );
  if (!parsed) return null;
  const driverClass = JDBC_DRIVER_CLASS_MAP[scheme];
  if (!driverClass) return parsed;
  return {
    ...parsed,
    url_override: trimmed,
    java: { ...parsed.java, driver_class: driverClass },
  };
}

function parseStandardUriConnectionString(
  trimmed: string
): Partial<DatabaseConnectionConfig> | null {
  const uriMatch = trimmed.match(
    /^(mysql|mariadb|postgresql|postgres|opengauss|gaussdb|kingbase8?|sqlserver|mssql|oracle|dm|sqlite):\/\/(.*)$/i
  );
  if (!uriMatch) return null;
  const scheme = uriMatch[1].toLowerCase();
  if (scheme === 'sqlite') {
    const body = uriMatch[2];
    const qIdx = body.indexOf('?');
    const rawPath = qIdx >= 0 ? body.slice(0, qIdx) : body;
    const props = qIdx >= 0 ? parseQueryProps(body.slice(qIdx + 1)) : undefined;
    const pathVal = rawPath.replace(/^\/(?=[A-Za-z]:)/, '');
    const normalizedPath =
      pathVal === ':memory:' || /^[A-Za-z]:/.test(pathVal) || pathVal.startsWith('/')
        ? pathVal
        : `/${pathVal}`;
    return {
      engine: 'sqlite',
      path: normalizedPath,
      database: normalizedPath,
      properties: props && Object.keys(props).length > 0 ? props : undefined,
    };
  }
  return parseStandardUrl(`http://${uriMatch[2]}`, URI_ENGINE_MAP[scheme] || 'generic');
}

function inferAdoNetEngine(kv: Record<string, string>): DatabaseEngine {
  const provider = (kv.provider || kv.driver || '').toLowerCase();
  const rawDataSource = kv['data source'] || '';
  const looksLikeOracleDS =
    Boolean(kv['dba privilege']) ||
    /^\/\/[^:/]+(?::\d+)?\/.+/i.test(rawDataSource) ||
    /^[^:/\\]+:\d+\/[^/]+$/i.test(rawDataSource) ||
    /^\s*\(\s*DESCRIPTION\s*=/i.test(rawDataSource);
  if (provider.includes('sqlite')) return 'sqlite';
  if (provider.includes('mysql') || provider.includes('mariadb')) return 'mysql';
  if (provider.includes('postgres') || provider.includes('npgsql')) return 'postgresql';
  if (provider.includes('ora') || looksLikeOracleDS) return 'oracle';
  if (provider.includes('dm')) return 'dm';
  if (kv.host && kv.port === '5432') return 'postgresql';
  if (kv.port === '3306') return 'mysql';
  return 'sqlserver';
}

function parseAdoNetOracleEndpoint(
  rawServer: string,
  defaultPort: number,
  initialDatabase: string,
  trimmed: string
): {
  host: string;
  port: number;
  database: string;
  addressMode?: 'service' | 'sid';
  connStrOverride?: string;
} {
  if (/^\s*\(\s*DESCRIPTION\s*=/i.test(rawServer)) {
    const hostMatch = rawServer.match(/HOST\s*=\s*([^)\s]+)/i);
    const portMatch = rawServer.match(/PORT\s*=\s*(\d+)/i);
    const svcMatch = rawServer.match(/SERVICE_NAME\s*=\s*([^)\s]+)/i);
    const sidMatch = rawServer.match(/SID\s*=\s*([^)\s]+)/i);
    return {
      host: hostMatch?.[1] || '127.0.0.1',
      port: portMatch ? Number(portMatch[1]) : 1521,
      database: svcMatch?.[1] || sidMatch?.[1] || initialDatabase,
      addressMode: sidMatch && !svcMatch ? 'sid' : 'service',
      connStrOverride: trimmed,
    };
  }
  const cleanedDS = rawServer.replace(/^\/\//, '');
  const slashIdx = cleanedDS.indexOf('/');
  if (slashIdx > 0) {
    const [h, p] = cleanedDS.slice(0, slashIdx).split(':');
    const svc = cleanedDS.slice(slashIdx + 1);
    return {
      host: h,
      port: p && !Number.isNaN(Number(p)) ? Number(p) : defaultPort,
      database: svc || initialDatabase,
      addressMode: 'service',
    };
  }
  const sidMatch = cleanedDS.match(/^([^:]+):(\d+):(.+)$/);
  if (sidMatch) {
    return {
      host: sidMatch[1],
      port: Number(sidMatch[2]),
      database: sidMatch[3],
      addressMode: 'sid',
    };
  }
  return { host: rawServer, port: defaultPort, database: initialDatabase };
}

function parseAdoNetConnectionString(trimmed: string): Partial<DatabaseConnectionConfig> {
  const rawKv = parseSemicolonKVPreserveCase(trimmed);
  const kv = rawKv.lower;
  const engine = inferAdoNetEngine(kv);

  if (engine === 'sqlite') {
    const dbPath = kv['data source'] || kv.database || '';
    return { engine: 'sqlite', path: dbPath, database: dbPath };
  }

  const rawServer = kv.server || kv.host || kv['data source'] || '';
  let host = rawServer;
  let port = kv.port ? Number(kv.port) : getEngineMeta(engine).defaultPort;
  let database = kv.database || kv['initial catalog'] || '';
  let oracleAddressMode: 'service' | 'sid' | undefined;
  let oracleLoginMode: 'normal' | 'sysdba' | 'sysoper' | undefined;
  let connStrOverride: string | undefined;

  if (engine === 'oracle') {
    const parsed = parseAdoNetOracleEndpoint(rawServer, port, database, trimmed);
    host = parsed.host;
    port = parsed.port;
    database = parsed.database;
    oracleAddressMode = parsed.addressMode;
    connStrOverride = parsed.connStrOverride;
    const dbaPriv = (kv['dba privilege'] || '').toLowerCase();
    if (dbaPriv === 'sysdba' || dbaPriv === 'sysoper') {
      oracleLoginMode = dbaPriv;
    }
  } else if (rawServer.includes(',') || rawServer.includes(':')) {
    const sep = rawServer.includes(',') ? ',' : ':';
    const [h, p] = rawServer.split(sep);
    host = h;
    if (p && !Number.isNaN(Number(p))) port = Number(p);
  }

  let sslMode = kv['ssl mode'] || kv.sslmode || '';
  let sslVerify: boolean | undefined;
  if (!sslMode && kv.encrypt !== undefined) {
    const resolved = resolveEncryptSslSettings(
      kv.encrypt,
      kv.trustservercertificate || kv['trust server certificate'] || ''
    );
    sslMode = resolved.sslMode;
    sslVerify = resolved.sslVerify;
  }

  return {
    engine,
    host: host || '127.0.0.1',
    port,
    database,
    username: kv['user id'] || kv.uid || kv.user || kv.username || '',
    password: kv.password || kv.pwd || '',
    charset: kv.charset || undefined,
    ssl_mode: sslMode,
    ssl_verify: sslVerify,
    ca_cert_path: kv['root certificate'] || kv.sslca || undefined,
    connection_string_override: connStrOverride,
    oracle:
      oracleAddressMode || oracleLoginMode
        ? { address_mode: oracleAddressMode, login_mode: oracleLoginMode }
        : undefined,
    properties: collectExtraProperties(rawKv.original, ADONET_CONSUMED_KEYS),
  };
}

export function parseConnectionString(rawInput: string): Partial<DatabaseConnectionConfig> | null {
  const trimmed = rawInput.trim();
  if (!trimmed) return null;
  if (/^jdbc:/i.test(trimmed)) return parseJdbcConnectionString(trimmed);
  const uriResult = parseStandardUriConnectionString(trimmed);
  if (uriResult) return uriResult;
  if (trimmed.includes('=') && trimmed.includes(';')) {
    return parseAdoNetConnectionString(trimmed);
  }
  return null;
}

function parseGenericJdbcUrl(
  fullUrl: string,
  body: string,
  driverClass: string,
  defaultNetworkPort: number
): Partial<DatabaseConnectionConfig> {
  const parts = body.split(';');
  const rawTarget = (parts[0] || '').trim();
  const rawProps: Record<string, string> = {};
  const lowerProps: Record<string, string> = {};
  for (const part of parts.slice(1)) {
    const idx = part.indexOf('=');
    if (idx <= 0) continue;
    const key = part.slice(0, idx).trim();
    const val = part
      .slice(idx + 1)
      .trim()
      .replace(/^\{|\}$/g, '');
    if (!key) continue;
    const lower = key.toLowerCase();
    lowerProps[lower] = val;
    if (lower !== 'user' && lower !== 'username' && lower !== 'password') {
      rawProps[key] = val;
    }
  }

  const username = lowerProps.user || lowerProps.username || undefined;
  const password = lowerProps.password || undefined;
  const properties = Object.keys(rawProps).length > 0 ? rawProps : undefined;

  let host: string | undefined;
  let port: number | undefined;
  let database: string | undefined;
  let path: string | undefined;

  const netMatch = rawTarget.match(/^(?:(?:tcp|ssl|hsqls?|https?):)?\/\/(.+)$/i);
  if (netMatch) {
    const netBody = netMatch[1];
    const slashIdx = netBody.indexOf('/');
    const authority = slashIdx >= 0 ? netBody.slice(0, slashIdx) : netBody;
    const dbPart = slashIdx >= 0 ? netBody.slice(slashIdx + 1) : '';
    const firstAuthority = authority.split(',')[0] || authority;
    const [h, p] = firstAuthority.split(':');
    host = h || '127.0.0.1';
    port = p && !Number.isNaN(Number(p)) ? Number(p) : defaultNetworkPort;
    database = dbPart || undefined;
  } else if (/^(?:mem|memory):/i.test(rawTarget)) {
    const memName = rawTarget.replace(/^(?:mem|memory):/i, '');
    database = memName || 'mem';
  } else if (/^file:/i.test(rawTarget)) {
    const filePath = rawTarget.slice(5);
    path = filePath || undefined;
    database = filePath || undefined;
  } else if (rawTarget) {
    path = rawTarget;
    database = rawTarget;
  }

  return {
    engine: 'generic',
    host,
    port,
    path,
    database,
    username,
    password,
    url_override: fullUrl,
    java: { driver_class: driverClass },
    properties,
  };
}

function normalizeMultiHostUrl(syntheticHttpUrl: string): string {
  // For multi-host HA URLs like http://host1:8000,host2:8000/db?..., keep the first host for URL parsing.
  const match = syntheticHttpUrl.match(/^(https?:\/\/(?:[^/@]+@)?)([^/?#]+)(.*)$/i);
  if (!match || !match[2].includes(',')) return syntheticHttpUrl;
  const firstHost = match[2].split(',')[0];
  return `${match[1]}${firstHost}${match[3]}`;
}

function parseStandardUrl(
  syntheticHttpUrl: string,
  engine: DatabaseEngine
): Partial<DatabaseConnectionConfig> | null {
  try {
    const url = new URL(normalizeMultiHostUrl(syntheticHttpUrl));
    const props: Record<string, string> = {};
    const lowerKeyMap = new Map<string, string>();
    url.searchParams.forEach((v, k) => {
      props[k] = v;
      lowerKeyMap.set(k.toLowerCase(), k);
    });
    const getCI = (...names: string[]): string => {
      for (const n of names) {
        const origKey = lowerKeyMap.get(n.toLowerCase());
        if (origKey !== undefined && props[origKey] !== undefined) {
          return props[origKey];
        }
      }
      return '';
    };
    const deleteCI = (...names: string[]) => {
      for (const n of names) {
        const origKey = lowerKeyMap.get(n.toLowerCase());
        if (origKey !== undefined) {
          delete props[origKey];
        }
      }
    };
    const username = url.username ? decodeURIComponent(url.username) : getCI('user', 'username');
    const password = url.password ? decodeURIComponent(url.password) : getCI('password');
    const database = decodeURIComponent(url.pathname.replace(/^\/+/, ''));
    const defaultPort = getEngineMeta(engine).defaultPort;
    const port = url.port ? Number(url.port) : defaultPort;
    let sslMode = getCI('sslMode', 'sslmode', 'ssl_mode');
    let sslVerify: boolean | undefined;
    const useSSL = getCI('useSSL').toLowerCase();
    const requireSSL = getCI('requireSSL').toLowerCase();
    const verifyServerCert = getCI('verifyServerCertificate').toLowerCase();
    if (!sslMode && (engine === 'mysql' || engine === 'mariadb' || engine === 'gaussdb_mysql')) {
      if (useSSL === 'false' || useSSL === '0') {
        sslMode = 'DISABLED';
      } else if (useSSL === 'true' || useSSL === '1') {
        if (verifyServerCert === 'true' || verifyServerCert === '1') {
          sslMode = 'VERIFY_IDENTITY';
          sslVerify = true;
        } else if (requireSSL === 'true' || requireSSL === '1') {
          sslMode = 'REQUIRED';
        } else {
          sslMode = 'PREFERRED';
        }
      }
    }
    const schema = getCI('currentSchema', 'schema');
    const charset = getCI('characterEncoding', 'charset', 'client_encoding');
    const caCertPath = getCI('sslrootcert', 'ca_cert_path', 'sslca');

    deleteCI(
      'user',
      'username',
      'password',
      'sslMode',
      'sslmode',
      'ssl_mode',
      'useSSL',
      'requireSSL',
      'verifyServerCertificate',
      'currentSchema',
      'schema',
      'characterEncoding',
      'charset',
      'client_encoding',
      'sslrootcert',
      'ca_cert_path',
      'sslca'
    );

    return {
      engine,
      host: url.hostname || '127.0.0.1',
      port: Number.isNaN(port) ? defaultPort : port,
      database,
      schema: schema || undefined,
      username: username || undefined,
      password: password || undefined,
      charset: charset || undefined,
      ssl_mode: sslMode || undefined,
      ssl_verify: sslVerify,
      ca_cert_path: caCertPath || undefined,
      properties: Object.keys(props).length > 0 ? props : undefined,
    };
  } catch {
    return null;
  }
}

function parseQueryProps(query: string): Record<string, string> {
  const out: Record<string, string> = {};
  const sp = new URLSearchParams(query);
  sp.forEach((v, k) => {
    out[k] = v;
  });
  return out;
}

function parseSemicolonKVPreserveCase(raw: string): {
  lower: Record<string, string>;
  original: Record<string, string>;
} {
  const lower: Record<string, string> = {};
  const original: Record<string, string> = {};
  for (const part of raw.split(';')) {
    const idx = part.indexOf('=');
    if (idx <= 0) continue;
    const keyOrig = part.slice(0, idx).trim();
    const val = part
      .slice(idx + 1)
      .trim()
      .replace(/^\{|\}$/g, '');
    if (!keyOrig) continue;
    lower[keyOrig.toLowerCase()] = val;
    original[keyOrig] = val;
  }
  return { lower, original };
}
