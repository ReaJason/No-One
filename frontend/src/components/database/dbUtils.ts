import type { SysInfoSnapshotData } from '@/components/diagnostics/formatters';
import type {
  DatabaseBinaryCell,
  DatabaseCellValue,
  DatabaseColumnMeta,
  DatabaseConnectionConfig,
  DatabaseDialectFamily,
  DatabaseEngine,
  DatabaseEnginePreset,
  DatabaseFilterCondition,
  DatabaseRuntimeEngineSupport,
  DatabaseSQLSnippet,
  DatabaseStagedMutation,
  ProcNetResponse,
} from '@/types';

export const DEFAULT_DB_CONNECT_TIMEOUT_MS = 10000;
export const DEFAULT_DB_QUERY_TIMEOUT_MS = 15000;

export interface DatabaseEngineMeta {
  engine: DatabaseEngine;
  aliases?: readonly string[];
  label: string;
  shortLabel: string;
  family: DatabaseDialectFamily;
  defaultPort: number;
  fileBased?: boolean;
  defaultHost?: string;
  defaultDatabase?: string;
  defaultCharset: string;
  defaultConnectTimeoutMs: number;
  defaultQueryTimeoutMs: number;
  sslModes: readonly string[];
  defaultSql: string;
  commonSql?: readonly DatabaseSQLSnippet[];
  runtimeSupport?: DatabaseRuntimeEngineSupport;
}

export const DATABASE_ENGINES: readonly DatabaseEngineMeta[] = [
  {
    engine: 'mysql',
    aliases: ['mysql5', 'mysql8'],
    label: 'MySQL',
    shortLabel: 'MySQL',
    family: 'mysql',
    defaultPort: 3306,
    defaultHost: '127.0.0.1',
    defaultCharset: 'utf8mb4',
    defaultConnectTimeoutMs: DEFAULT_DB_CONNECT_TIMEOUT_MS,
    defaultQueryTimeoutMs: DEFAULT_DB_QUERY_TIMEOUT_MS,
    sslModes: ['PREFERRED', 'DISABLED', 'REQUIRED', 'VERIFY_CA', 'VERIFY_IDENTITY'],
    defaultSql: 'SELECT 1;',
  },
  {
    engine: 'mariadb',
    aliases: ['maria'],
    label: 'MariaDB',
    shortLabel: 'MariaDB',
    family: 'mysql',
    defaultPort: 3306,
    defaultHost: '127.0.0.1',
    defaultCharset: 'utf8mb4',
    defaultConnectTimeoutMs: DEFAULT_DB_CONNECT_TIMEOUT_MS,
    defaultQueryTimeoutMs: DEFAULT_DB_QUERY_TIMEOUT_MS,
    sslModes: ['PREFERRED', 'DISABLED', 'REQUIRED', 'VERIFY_CA', 'VERIFY_IDENTITY'],
    defaultSql: 'SELECT 1;',
  },
  {
    engine: 'postgresql',
    aliases: ['postgres', 'pgsql', 'pg'],
    label: 'PostgreSQL',
    shortLabel: 'PG',
    family: 'postgresql',
    defaultPort: 5432,
    defaultHost: '127.0.0.1',
    defaultDatabase: 'postgres',
    defaultCharset: 'UTF8',
    defaultConnectTimeoutMs: DEFAULT_DB_CONNECT_TIMEOUT_MS,
    defaultQueryTimeoutMs: DEFAULT_DB_QUERY_TIMEOUT_MS,
    sslModes: ['prefer', 'disable', 'allow', 'require', 'verify-ca', 'verify-full'],
    defaultSql: 'SELECT 1;',
  },
  {
    engine: 'sqlite',
    aliases: ['sqlite3'],
    label: 'SQLite',
    shortLabel: 'SQLite',
    family: 'sqlite',
    defaultPort: 0,
    fileBased: true,
    defaultCharset: 'UTF-8',
    defaultConnectTimeoutMs: DEFAULT_DB_CONNECT_TIMEOUT_MS,
    defaultQueryTimeoutMs: DEFAULT_DB_QUERY_TIMEOUT_MS,
    sslModes: [],
    defaultSql: 'SELECT 1;',
  },
  {
    engine: 'oracle',
    aliases: ['ora', 'oracle11', 'oracle12'],
    label: 'Oracle',
    shortLabel: 'Oracle',
    family: 'oracle',
    defaultPort: 1521,
    defaultHost: '127.0.0.1',
    defaultDatabase: 'ORCL',
    defaultCharset: 'AL32UTF8',
    defaultConnectTimeoutMs: DEFAULT_DB_CONNECT_TIMEOUT_MS,
    defaultQueryTimeoutMs: DEFAULT_DB_QUERY_TIMEOUT_MS,
    sslModes: ['disable'],
    defaultSql: 'SELECT 1 FROM DUAL;',
  },
  {
    engine: 'dm',
    aliases: ['dameng', 'dm7', 'dm8'],
    label: 'Dameng (DM)',
    shortLabel: 'DM',
    family: 'oracle',
    defaultPort: 5236,
    defaultHost: '127.0.0.1',
    defaultCharset: 'UTF-8',
    defaultConnectTimeoutMs: DEFAULT_DB_CONNECT_TIMEOUT_MS,
    defaultQueryTimeoutMs: DEFAULT_DB_QUERY_TIMEOUT_MS,
    sslModes: ['disable'],
    defaultSql: 'SELECT 1 FROM DUAL;',
  },
  {
    engine: 'opengauss',
    label: 'openGauss',
    shortLabel: 'openGauss',
    family: 'postgresql',
    defaultPort: 5432,
    defaultHost: '127.0.0.1',
    defaultDatabase: 'postgres',
    defaultCharset: 'UTF8',
    defaultConnectTimeoutMs: DEFAULT_DB_CONNECT_TIMEOUT_MS,
    defaultQueryTimeoutMs: DEFAULT_DB_QUERY_TIMEOUT_MS,
    sslModes: ['prefer', 'disable', 'require', 'verify-ca', 'verify-full'],
    defaultSql: 'SELECT 1;',
  },
  {
    engine: 'gaussdb',
    aliases: ['gauss'],
    label: 'Huawei GaussDB',
    shortLabel: 'GaussDB',
    family: 'postgresql',
    defaultPort: 8000,
    defaultHost: '127.0.0.1',
    defaultDatabase: 'postgres',
    defaultCharset: 'UTF8',
    defaultConnectTimeoutMs: DEFAULT_DB_CONNECT_TIMEOUT_MS,
    defaultQueryTimeoutMs: DEFAULT_DB_QUERY_TIMEOUT_MS,
    sslModes: ['prefer', 'disable', 'require', 'verify-ca', 'verify-full'],
    defaultSql: 'SELECT 1;',
  },
  {
    engine: 'gaussdb_mysql',
    aliases: ['gaussdb-mysql', 'gaussdb_my'],
    label: 'GaussDB (MySQL)',
    shortLabel: 'Gauss-MySQL',
    family: 'mysql',
    defaultPort: 3306,
    defaultHost: '127.0.0.1',
    defaultCharset: 'utf8mb4',
    defaultConnectTimeoutMs: DEFAULT_DB_CONNECT_TIMEOUT_MS,
    defaultQueryTimeoutMs: DEFAULT_DB_QUERY_TIMEOUT_MS,
    sslModes: ['PREFERRED', 'DISABLED', 'REQUIRED', 'VERIFY_CA', 'VERIFY_IDENTITY'],
    defaultSql: 'SELECT 1;',
  },
  {
    engine: 'kingbase',
    aliases: ['kingbase8', 'kingbasees'],
    label: 'KingbaseES',
    shortLabel: 'Kingbase',
    family: 'postgresql',
    defaultPort: 54321,
    defaultHost: '127.0.0.1',
    defaultDatabase: 'test',
    defaultCharset: 'UTF8',
    defaultConnectTimeoutMs: DEFAULT_DB_CONNECT_TIMEOUT_MS,
    defaultQueryTimeoutMs: DEFAULT_DB_QUERY_TIMEOUT_MS,
    sslModes: ['prefer', 'disable', 'require', 'verify-ca', 'verify-full'],
    defaultSql: 'SELECT 1;',
  },
  {
    engine: 'sqlserver',
    aliases: ['mssql', 'sqlsrv', 'tsql'],
    label: 'SQL Server',
    shortLabel: 'MSSQL',
    family: 'sqlserver',
    defaultPort: 1433,
    defaultHost: '127.0.0.1',
    defaultDatabase: 'master',
    defaultCharset: 'UTF-8',
    defaultConnectTimeoutMs: DEFAULT_DB_CONNECT_TIMEOUT_MS,
    defaultQueryTimeoutMs: DEFAULT_DB_QUERY_TIMEOUT_MS,
    sslModes: ['disable', 'trust', 'require', 'verify-full'],
    defaultSql: 'SELECT 1;',
  },
  {
    engine: 'generic',
    aliases: ['custom'],
    label: 'Generic / Custom',
    shortLabel: 'Custom',
    family: 'postgresql',
    defaultPort: 0,
    defaultHost: '127.0.0.1',
    defaultCharset: 'UTF-8',
    defaultConnectTimeoutMs: DEFAULT_DB_CONNECT_TIMEOUT_MS,
    defaultQueryTimeoutMs: DEFAULT_DB_QUERY_TIMEOUT_MS,
    sslModes: ['disable', 'prefer', 'require', 'verify-ca', 'verify-full'],
    defaultSql: 'SELECT 1;',
  },
];

const ENGINE_META_MAP = new Map<DatabaseEngine, DatabaseEngineMeta>(
  DATABASE_ENGINES.map((item) => [item.engine, item])
);

const ENGINE_ALIAS_MAP = new Map<string, DatabaseEngine>();
for (const item of DATABASE_ENGINES) {
  ENGINE_ALIAS_MAP.set(item.engine, item.engine);
  for (const alias of item.aliases ?? []) {
    ENGINE_ALIAS_MAP.set(alias.toLowerCase(), item.engine);
  }
}

export function normalizeDatabaseEngine(engine?: string): DatabaseEngine {
  const key = (engine ?? '').trim().toLowerCase();
  return ENGINE_ALIAS_MAP.get(key) ?? 'generic';
}

export function engineMetaFromPreset(preset: DatabaseEnginePreset): DatabaseEngineMeta {
  const fallback = ENGINE_META_MAP.get(preset.id) ?? ENGINE_META_MAP.get('generic')!;
  return {
    engine: preset.id,
    aliases: preset.aliases ?? fallback.aliases,
    label: preset.display_name || fallback.label,
    shortLabel: preset.short_name || fallback.shortLabel,
    family: preset.family || fallback.family,
    defaultPort: preset.default_port ?? fallback.defaultPort,
    fileBased: preset.file_based ?? fallback.fileBased,
    defaultHost: preset.default_host ?? fallback.defaultHost,
    defaultDatabase: preset.default_database ?? fallback.defaultDatabase,
    defaultCharset: preset.default_charset || fallback.defaultCharset,
    defaultConnectTimeoutMs: preset.default_connect_timeout_ms || DEFAULT_DB_CONNECT_TIMEOUT_MS,
    defaultQueryTimeoutMs: preset.default_query_timeout_ms || DEFAULT_DB_QUERY_TIMEOUT_MS,
    sslModes: preset.ssl_modes ?? fallback.sslModes,
    defaultSql: preset.default_sql || fallback.defaultSql,
    commonSql: preset.common_sql,
    runtimeSupport: preset.runtime_support,
  };
}

export function getEngineMeta(
  engine?: string,
  presets?: readonly DatabaseEngineMeta[]
): DatabaseEngineMeta {
  const normalized = normalizeDatabaseEngine(engine);
  if (presets && presets.length > 0) {
    const found = presets.find((p) => p.engine === normalized);
    if (found) return found;
  }
  return ENGINE_META_MAP.get(normalized) ?? ENGINE_META_MAP.get('generic')!;
}

export function isBinaryCell(value: unknown): value is DatabaseBinaryCell {
  return (
    typeof value === 'object' &&
    value !== null &&
    '$bin' in value &&
    typeof (value as DatabaseBinaryCell).$bin === 'string'
  );
}

function serializeCellKeyValue(value: DatabaseCellValue): unknown {
  if (value === null || value === undefined) return { t: 'null' };
  if (typeof value === 'boolean') return { t: 'bool', v: value };
  if (typeof value === 'number')
    return { t: 'num', v: Object.is(value, -0) ? '-0' : String(value) };
  if (isBinaryCell(value)) return { t: 'bin', v: value.$bin };
  return { t: 'str', v: value };
}

export function serializeRowKey(keys?: Record<string, DatabaseCellValue>): string {
  if (!keys) return '';
  const names = Object.keys(keys).sort();
  if (names.length === 0) return '';
  return JSON.stringify(names.map((name) => [name, serializeCellKeyValue(keys[name] ?? null)]));
}

const MYSQL_SYSTEM_DATABASES = new Set([
  'information_schema',
  'performance_schema',
  'mysql',
  'sys',
]);

export function pickDefaultDatabase(
  engine: string | undefined,
  configuredDatabase: string | undefined,
  dbList: string[],
  preferredDatabase?: string
): string {
  if (engine === 'sqlite') {
    return dbList[0] || 'main';
  }
  const preferred = preferredDatabase?.trim();
  if (preferred && (dbList.length === 0 || dbList.includes(preferred))) {
    return preferred;
  }
  const configured = configuredDatabase?.trim();
  if (configured && (dbList.length === 0 || dbList.includes(configured))) {
    return configured;
  }
  const family = getEngineMeta(engine).family;
  if (family === 'mysql') {
    const userDb = dbList.find((db) => !MYSQL_SYSTEM_DATABASES.has(db.toLowerCase()));
    if (userDb) return userDb;
  }
  return configured || dbList[0] || '';
}

function findSchemaMatch(schemas: string[], candidate: string | undefined): string | null {
  const target = candidate?.trim();
  if (!target) return null;
  const exact = schemas.find((s) => s === target);
  if (exact) return exact;
  const lower = target.toLowerCase();
  const ci = schemas.find((s) => s.toLowerCase() === lower);
  return ci ?? null;
}

export function pickDefaultSchema(params: {
  engine?: string;
  schemas: string[];
  preferredSchema?: string;
  configuredSchema?: string;
  username?: string;
  flavor?: string;
  urlHint?: string;
}): string {
  const { engine, schemas, preferredSchema, configuredSchema, username, flavor, urlHint } = params;
  if (engine === 'sqlite') return '';
  if (schemas.length === 0) return '';

  const preferredMatch = findSchemaMatch(schemas, preferredSchema);
  if (preferredMatch) return preferredMatch;

  const configuredMatch = findSchemaMatch(schemas, configuredSchema);
  if (configuredMatch) return configuredMatch;

  const eng = (engine || '').toLowerCase();
  const hint = `${flavor || ''} ${urlHint || ''}`.toLowerCase();

  if (eng === 'postgresql' || eng === 'opengauss' || eng === 'gaussdb' || eng === 'kingbase') {
    const pub = findSchemaMatch(schemas, 'public');
    if (pub) return pub;
  } else if (eng === 'sqlserver') {
    const dbo = findSchemaMatch(schemas, 'dbo');
    if (dbo) return dbo;
  } else if (eng === 'oracle' || eng === 'dm') {
    const userSchema = username?.trim().toUpperCase();
    const userMatch = findSchemaMatch(schemas, userSchema);
    if (userMatch) return userMatch;
  } else if (eng === 'generic') {
    if (hint.includes('derby')) {
      const app = findSchemaMatch(schemas, 'APP');
      if (app) return app;
    }
    if (hint.includes('h2') || hint.includes('hsqldb')) {
      const pub = findSchemaMatch(schemas, 'PUBLIC');
      if (pub) return pub;
    }
    const pubUpper = schemas.find((s) => s === 'PUBLIC');
    if (pubUpper) return pubUpper;
    const appUpper = schemas.find((s) => s === 'APP');
    if (appUpper) return appUpper;
    const pubLower = findSchemaMatch(schemas, 'public');
    if (pubLower) return pubLower;
  }

  return schemas[0] || '';
}

export function formatConnectionSummary(conn: DatabaseConnectionConfig): string {
  if (conn.engine === 'sqlite') {
    return conn.path || conn.database || ':memory:';
  }
  const host = conn.host || '127.0.0.1';
  const port = conn.port || getEngineMeta(conn.engine).defaultPort;
  const target = port > 0 ? `${host}:${port}` : host;
  if (conn.database) return `${target}/${conn.database}`;
  return target;
}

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

export function parseConnectionString(rawInput: string): Partial<DatabaseConnectionConfig> | null {
  const trimmed = rawInput.trim();
  if (!trimmed) return null;

  // 1. JDBC URLs
  if (/^jdbc:/i.test(trimmed)) {
    const rest = trimmed.slice(5);
    if (/^sqlite:/i.test(rest)) {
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

    if (/^oracle:thin:@/i.test(rest)) {
      const afterAt = rest.replace(/^oracle:thin:@/i, '');
      const qIdx = afterAt.indexOf('?');
      const main = qIdx >= 0 ? afterAt.slice(0, qIdx) : afterAt;
      const props = qIdx >= 0 ? parseQueryProps(afterAt.slice(qIdx + 1)) : undefined;
      if (main.startsWith('//')) {
        const m = main.slice(2).match(/^([^:/]+)(?::(\d+))?(?:\/(.+))?$/);
        if (m) {
          return {
            engine: 'oracle',
            host: m[1],
            port: m[2] ? Number(m[2]) : 1521,
            database: m[3] || '',
            oracle: { address_mode: 'service' },
            java: { oracle_address_mode: 'service' },
            properties: props,
          };
        }
      } else if (/^\s*\(/i.test(main)) {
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
          java: { oracle_address_mode: addrMode },
          url_override: trimmed,
          properties: props,
        };
      } else {
        const m = main.match(/^([^:]+):(\d+):(.+)$/);
        if (m) {
          return {
            engine: 'oracle',
            host: m[1],
            port: Number(m[2]),
            database: m[3],
            oracle: { address_mode: 'sid' },
            java: { oracle_address_mode: 'sid' },
            properties: props,
          };
        }
      }
    }

    if (/^sqlserver:\/\//i.test(rest)) {
      const body = rest.slice('sqlserver://'.length);
      const parts = body.split(';');
      const hostPort = parts[0] || '';
      const [host, portStr] = hostPort.split(':');
      const rawKv = parseSemicolonKVPreserveCase(parts.slice(1).join(';'));
      const kv = rawKv.lower;
      const enc = (kv.encrypt || '').toLowerCase();
      const tsc = (kv.trustservercertificate || '').toLowerCase();
      let sslMode = '';
      let sslVerify: boolean | undefined;
      if (enc === 'false' || enc === '0' || enc === 'no') {
        sslMode = 'disable';
        sslVerify = false;
      } else if (
        enc === 'true' ||
        enc === '1' ||
        enc === 'yes' ||
        enc === 'mandatory' ||
        enc === 'strict'
      ) {
        if (tsc === 'false' || tsc === '0' || tsc === 'no') {
          sslMode = 'verify-full';
          sslVerify = true;
        } else if (tsc === 'true' || tsc === '1' || tsc === 'yes') {
          sslMode = 'trust';
          sslVerify = false;
        } else {
          sslMode = 'require';
        }
      }
      const extraProps: Record<string, string> = {};
      for (const [k, v] of Object.entries(rawKv.original)) {
        const kl = k.toLowerCase();
        if (
          kl === 'databasename' ||
          kl === 'database' ||
          kl === 'user' ||
          kl === 'username' ||
          kl === 'password' ||
          kl === 'encrypt' ||
          kl === 'trustservercertificate'
        ) {
          continue;
        }
        extraProps[k] = v;
      }
      return {
        engine: 'sqlserver',
        host: host || '127.0.0.1',
        port: portStr ? Number(portStr) : 1433,
        database: kv.databasename || kv.database || '',
        username: kv.user || kv.username || '',
        password: kv.password || '',
        ssl_mode: sslMode,
        ssl_verify: sslVerify,
        properties: Object.keys(extraProps).length > 0 ? extraProps : undefined,
      };
    }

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

    if (/^dm:/i.test(rest)) {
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
      const firstAuthority = authority.split(',')[0] || authority;
      const [host, portStr] = firstAuthority.split(':');
      const username = getPropCI('user', 'username');
      const password = getPropCI('password');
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
        username,
        password,
        url_override: trimmed,
        java: { driver_class: 'dm.jdbc.driver.DmDriver' },
        properties: Object.keys(cleanedProps).length > 0 ? cleanedProps : undefined,
      };
    }

    const jdbcProtoMatch = rest.match(
      /^(mysql|mariadb|postgresql|postgres|opengauss|gaussdb|kingbase8|kingbase):\/\/(.+)$/i
    );
    if (jdbcProtoMatch) {
      const scheme = jdbcProtoMatch[1].toLowerCase();
      const engineMap: Record<string, DatabaseEngine> = {
        mysql: 'mysql',
        mariadb: 'mariadb',
        postgresql: 'postgresql',
        postgres: 'postgresql',
        opengauss: 'opengauss',
        gaussdb: 'gaussdb',
        kingbase8: 'kingbase',
        kingbase: 'kingbase',
      };
      const jdbcDriverClassMap: Partial<Record<string, string>> = {
        kingbase8: 'com.kingbase8.Driver',
        kingbase: 'com.kingbase.Driver',
        opengauss: 'org.opengauss.Driver',
        gaussdb: 'com.huawei.gaussdb.jdbc.Driver',
      };
      const engine = engineMap[scheme] || 'generic';
      const parsed = parseStandardUrl(`http://${jdbcProtoMatch[2]}`, engine);
      if (!parsed) return null;
      const driverClass = jdbcDriverClassMap[scheme];
      if (driverClass) {
        return {
          ...parsed,
          url_override: trimmed,
          java: { ...parsed.java, driver_class: driverClass },
        };
      }
      return parsed;
    }
  }

  // 2. Standard URI (mysql://, postgres://, postgresql://, mariadb://, sqlite://)
  const uriMatch = trimmed.match(
    /^(mysql|mariadb|postgresql|postgres|opengauss|gaussdb|kingbase8?|sqlserver|mssql|oracle|dm|sqlite):\/\/(.*)$/i
  );
  if (uriMatch) {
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
    const engineMap: Record<string, DatabaseEngine> = {
      mysql: 'mysql',
      mariadb: 'mariadb',
      postgresql: 'postgresql',
      postgres: 'postgresql',
      opengauss: 'opengauss',
      gaussdb: 'gaussdb',
      kingbase: 'kingbase',
      kingbase8: 'kingbase',
      sqlserver: 'sqlserver',
      mssql: 'sqlserver',
      oracle: 'oracle',
      dm: 'dm',
    };
    return parseStandardUrl(`http://${uriMatch[2]}`, engineMap[scheme] || 'generic');
  }

  // 3. ADO.NET / ODBC key=value; connection string
  if (trimmed.includes('=') && trimmed.includes(';')) {
    const rawKv = parseSemicolonKVPreserveCase(trimmed);
    const kv = rawKv.lower;
    const provider = (kv.provider || kv.driver || '').toLowerCase();
    const rawDataSource = kv['data source'] || '';
    const looksLikeOracleDS =
      Boolean(kv['dba privilege']) ||
      /^\/\/[^:/]+(?::\d+)?\/.+/i.test(rawDataSource) ||
      /^[^:/\\]+:\d+\/[^/]+$/i.test(rawDataSource) ||
      /^\s*\(\s*DESCRIPTION\s*=/i.test(rawDataSource);
    let engine: DatabaseEngine = 'sqlserver';
    if (provider.includes('sqlite')) engine = 'sqlite';
    else if (provider.includes('mysql') || provider.includes('mariadb')) engine = 'mysql';
    else if (provider.includes('postgres') || provider.includes('npgsql')) engine = 'postgresql';
    else if (provider.includes('ora') || looksLikeOracleDS) engine = 'oracle';
    else if (provider.includes('dm')) engine = 'dm';
    else if (kv.host && kv.port === '5432') engine = 'postgresql';
    else if (kv.port === '3306') engine = 'mysql';

    if (engine === 'sqlite') {
      const dbPath = kv['data source'] || kv.database || '';
      return {
        engine: 'sqlite',
        path: dbPath,
        database: dbPath,
      };
    }

    const rawServer = kv.server || kv.host || kv['data source'] || '';
    let host = rawServer;
    let port = kv.port ? Number(kv.port) : getEngineMeta(engine).defaultPort;
    let database = kv.database || kv['initial catalog'] || '';
    let oracleAddressMode: 'service' | 'sid' | undefined;
    let oracleLoginMode: 'normal' | 'sysdba' | 'sysoper' | undefined;
    let connStrOverride: string | undefined;

    if (engine === 'oracle') {
      const cleanedDS = rawServer.replace(/^\/\//, '');
      if (/^\s*\(\s*DESCRIPTION\s*=/i.test(rawServer)) {
        const hostMatch = rawServer.match(/HOST\s*=\s*([^)\s]+)/i);
        const portMatch = rawServer.match(/PORT\s*=\s*(\d+)/i);
        const svcMatch = rawServer.match(/SERVICE_NAME\s*=\s*([^)\s]+)/i);
        const sidMatch = rawServer.match(/SID\s*=\s*([^)\s]+)/i);
        host = hostMatch?.[1] || '127.0.0.1';
        port = portMatch ? Number(portMatch[1]) : 1521;
        database = svcMatch?.[1] || sidMatch?.[1] || database;
        oracleAddressMode = sidMatch && !svcMatch ? 'sid' : 'service';
        connStrOverride = trimmed;
      } else {
        const slashIdx = cleanedDS.indexOf('/');
        if (slashIdx > 0) {
          const hp = cleanedDS.slice(0, slashIdx);
          const svc = cleanedDS.slice(slashIdx + 1);
          const [h, p] = hp.split(':');
          host = h;
          if (p && !Number.isNaN(Number(p))) port = Number(p);
          if (svc) database = svc;
          oracleAddressMode = 'service';
        } else {
          const sidMatch = cleanedDS.match(/^([^:]+):(\d+):(.+)$/);
          if (sidMatch) {
            host = sidMatch[1];
            port = Number(sidMatch[2]);
            database = sidMatch[3];
            oracleAddressMode = 'sid';
          }
        }
      }
      const dbaPriv = (kv['dba privilege'] || '').toLowerCase();
      if (dbaPriv === 'sysdba' || dbaPriv === 'sysoper') {
        oracleLoginMode = dbaPriv;
      }
    } else if (rawServer.includes(',')) {
      const [h, p] = rawServer.split(',');
      host = h;
      if (p && !Number.isNaN(Number(p))) port = Number(p);
    } else if (rawServer.includes(':')) {
      const [h, p] = rawServer.split(':');
      host = h;
      if (p && !Number.isNaN(Number(p))) port = Number(p);
    }

    let sslMode = kv['ssl mode'] || kv.sslmode || '';
    let sslVerify: boolean | undefined;
    if (!sslMode && kv.encrypt !== undefined) {
      const enc = kv.encrypt.toLowerCase();
      const tsc = (kv.trustservercertificate || kv['trust server certificate'] || '').toLowerCase();
      if (enc === 'false' || enc === '0' || enc === 'no') {
        sslMode = 'disable';
        sslVerify = false;
      } else if (enc === 'true' || enc === '1' || enc === 'yes' || enc === 'mandatory') {
        if (tsc === 'false' || tsc === '0' || tsc === 'no') {
          sslMode = 'verify-full';
          sslVerify = true;
        } else if (tsc === 'true' || tsc === '1' || tsc === 'yes') {
          sslMode = 'trust';
          sslVerify = false;
        } else {
          sslMode = 'require';
        }
      }
    }

    const caCertPath = kv['root certificate'] || kv.sslca || undefined;
    const charset = kv.charset || undefined;
    const extraProps: Record<string, string> = {};
    const consumedKeys = new Set([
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
    for (const [k, v] of Object.entries(rawKv.original)) {
      if (!consumedKeys.has(k.toLowerCase())) {
        extraProps[k] = v;
      }
    }

    return {
      engine,
      host: host || '127.0.0.1',
      port,
      database,
      username: kv['user id'] || kv.uid || kv.user || kv.username || '',
      password: kv.password || kv.pwd || '',
      charset,
      ssl_mode: sslMode,
      ssl_verify: sslVerify,
      ca_cert_path: caCertPath,
      connection_string_override: connStrOverride,
      oracle:
        oracleAddressMode || oracleLoginMode
          ? { address_mode: oracleAddressMode, login_mode: oracleLoginMode }
          : undefined,
      java:
        oracleAddressMode || oracleLoginMode
          ? { oracle_address_mode: oracleAddressMode, oracle_login_mode: oracleLoginMode }
          : undefined,
      properties: Object.keys(extraProps).length > 0 ? extraProps : undefined,
    };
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

export function quoteIdentifier(name: string, engine?: string): string {
  const family = getEngineMeta(engine).family;
  if (family === 'mysql') {
    return `\`${name.replace(/`/g, '``')}\``;
  }
  if (family === 'sqlserver') {
    return `[${name.replace(/]/g, ']]')}]`;
  }
  return `"${name.replace(/"/g, '""')}"`;
}

export function qualifyTableName(
  engine: string | undefined,
  database: string | undefined,
  schema: string | undefined,
  table: string
): string {
  const family = getEngineMeta(engine).family;
  if (family === 'mysql') {
    const db = schema || database;
    return db
      ? `${quoteIdentifier(db, engine)}.${quoteIdentifier(table, engine)}`
      : quoteIdentifier(table, engine);
  }
  if (family === 'sqlite') {
    const trimmedSchema = schema?.trim();
    if (
      trimmedSchema &&
      !/[\\/:]/.test(trimmedSchema) &&
      !/\.(sqlite3?|db)$/i.test(trimmedSchema)
    ) {
      return `${quoteIdentifier(trimmedSchema, engine)}.${quoteIdentifier(table, engine)}`;
    }
    if (
      database &&
      database !== 'main' &&
      !/[\\/:]/.test(database) &&
      !/\.(sqlite3?|db)$/i.test(database)
    ) {
      return `${quoteIdentifier(database, engine)}.${quoteIdentifier(table, engine)}`;
    }
    return quoteIdentifier(table, engine);
  }
  if (schema) {
    return `${quoteIdentifier(schema, engine)}.${quoteIdentifier(table, engine)}`;
  }
  return quoteIdentifier(table, engine);
}

export function sqlLiteral(value: DatabaseCellValue, engine?: string): string {
  if (value === null || value === undefined) return 'NULL';
  if (typeof value === 'boolean') return value ? 'TRUE' : 'FALSE';
  if (typeof value === 'number') return String(value);
  if (isBinaryCell(value)) {
    const hex = base64ToHex(value.$bin);
    const family = getEngineMeta(engine).family;
    if (family === 'sqlserver') return `0x${hex}`;
    if (family === 'postgresql') return `'\\x${hex}'`;
    return `X'${hex}'`;
  }
  return `'${value.replace(/'/g, "''")}'`;
}

function buildTableFilterAndOrderClauses(params: {
  engine?: string;
  filters?: DatabaseFilterCondition[];
  rawWhere?: string;
  sortColumn?: string;
  sortDirection?: 'asc' | 'desc';
}): { whereSql: string; orderSql: string } {
  const { engine, filters = [], rawWhere = '', sortColumn, sortDirection = 'asc' } = params;
  const clauses: string[] = [];
  if (rawWhere.trim()) {
    clauses.push(`(${rawWhere.trim()})`);
  } else {
    for (const f of filters) {
      if (!f.enabled || !f.column) continue;
      const col = quoteIdentifier(f.column, engine);
      if (f.operator === 'IS NULL' || f.operator === 'IS NOT NULL') {
        clauses.push(`${col} ${f.operator}`);
      } else if (f.operator === 'IN') {
        const items = f.value
          .split(',')
          .map((s) => s.trim())
          .filter(Boolean)
          .map((s) => sqlLiteral(s, engine));
        if (items.length > 0) {
          clauses.push(`${col} IN (${items.join(', ')})`);
        }
      } else {
        clauses.push(`${col} ${f.operator} ${sqlLiteral(f.value, engine)}`);
      }
    }
  }

  const whereSql = clauses.length > 0 ? ` WHERE ${clauses.join(' AND ')}` : '';
  const orderSql = sortColumn
    ? ` ORDER BY ${quoteIdentifier(sortColumn, engine)} ${sortDirection.toUpperCase()}`
    : '';
  return { whereSql, orderSql };
}

export function buildTableExportSql(params: {
  engine?: string;
  database?: string;
  schema?: string;
  table: string;
  filters?: DatabaseFilterCondition[];
  rawWhere?: string;
  sortColumn?: string;
  sortDirection?: 'asc' | 'desc';
}): string {
  const { engine, database, schema, table } = params;
  const target = qualifyTableName(engine, database, schema, table);
  const { whereSql, orderSql } = buildTableFilterAndOrderClauses(params);
  return `SELECT * FROM ${target}${whereSql}${orderSql}`;
}

export function buildTableBrowseSql(params: {
  engine?: string;
  database?: string;
  schema?: string;
  table: string;
  filters?: DatabaseFilterCondition[];
  rawWhere?: string;
  sortColumn?: string;
  sortDirection?: 'asc' | 'desc';
  limit?: number;
  offset?: number;
  unlimited?: boolean;
}): string {
  const { engine, database, schema, table, limit = 200, offset = 0, unlimited = false } = params;
  const family = getEngineMeta(engine).family;
  const target = qualifyTableName(engine, database, schema, table);
  const { whereSql, orderSql } = buildTableFilterAndOrderClauses(params);

  if (unlimited) {
    return `SELECT * FROM ${target}${whereSql}${orderSql}`;
  }

  if (family === 'sqlserver') {
    if (orderSql) {
      return `SELECT * FROM ${target}${whereSql}${orderSql} OFFSET ${offset} ROWS FETCH NEXT ${limit} ROWS ONLY`;
    }
    return `SELECT TOP ${limit} * FROM ${target}${whereSql}`;
  }
  if (family === 'oracle') {
    if (offset > 0) {
      return `SELECT * FROM ${target}${whereSql}${orderSql} OFFSET ${offset} ROWS FETCH NEXT ${limit} ROWS ONLY`;
    }
    return `SELECT * FROM (SELECT * FROM ${target}${whereSql}${orderSql}) WHERE ROWNUM <= ${limit}`;
  }
  const offsetSql = offset > 0 ? ` OFFSET ${offset}` : '';
  return `SELECT * FROM ${target}${whereSql}${orderSql} LIMIT ${limit}${offsetSql}`;
}

export function coerceTypedCellValue(
  value: DatabaseCellValue,
  columnKind?: string
): DatabaseCellValue {
  if (value === null || value === undefined || isBinaryCell(value)) {
    return value;
  }
  if (typeof value === 'boolean' || typeof value === 'number') {
    return value;
  }
  if (typeof value !== 'string' || !columnKind) {
    return value;
  }
  const trimmed = value.trim();
  if (!trimmed) {
    return value;
  }
  const kind = columnKind.toLowerCase();
  if (kind === 'bool') {
    const lower = trimmed.toLowerCase();
    if (lower === 'true' || lower === 't' || lower === '1' || lower === 'yes' || lower === 'on') {
      return true;
    }
    if (lower === 'false' || lower === 'f' || lower === '0' || lower === 'no' || lower === 'off') {
      return false;
    }
    return value;
  }
  if (kind === 'int') {
    if (/^[+-]?\d+$/.test(trimmed)) {
      const parsed = Number(trimmed);
      if (Number.isSafeInteger(parsed)) {
        return parsed;
      }
    }
    return value;
  }
  if (kind === 'float' || kind === 'decimal') {
    if (/^[+-]?(?:\d+\.?\d*|\.\d+)(?:[eE][+-]?\d+)?$/.test(trimmed)) {
      const parsed = Number(trimmed);
      if (Number.isFinite(parsed)) {
        return parsed;
      }
    }
    return value;
  }
  return value;
}

export function coerceRecordByColumnTypes(
  record: Record<string, DatabaseCellValue> | undefined,
  columnTypes?: Record<string, string>
): Record<string, DatabaseCellValue> | undefined {
  if (!record) return undefined;
  if (!columnTypes || Object.keys(columnTypes).length === 0) return record;
  const out: Record<string, DatabaseCellValue> = {};
  for (const [col, val] of Object.entries(record)) {
    out[col] = coerceTypedCellValue(val, columnTypes[col]);
  }
  return out;
}

export function buildMutationPreviewSql(
  engine: string | undefined,
  database: string | undefined,
  schema: string | undefined,
  table: string,
  mutations: DatabaseStagedMutation[],
  columnTypes?: Record<string, string>
): string {
  const family = getEngineMeta(engine).family;
  const effectiveSchema = family === 'sqlite' && !schema && database === 'main' ? 'main' : schema;
  const target = qualifyTableName(engine, database, effectiveSchema, table);
  const literalFor = (col: string, val: DatabaseCellValue) =>
    sqlLiteral(coerceTypedCellValue(val, columnTypes?.[col]), engine);
  const lines: string[] = ['BEGIN;'];
  for (const m of mutations) {
    if (m.op === 'insert') {
      const entries = Object.entries(m.values);
      if (entries.length === 0) {
        lines.push(`INSERT INTO ${target} DEFAULT VALUES;`);
      } else {
        const cols = entries.map(([k]) => quoteIdentifier(k, engine)).join(', ');
        const vals = entries.map(([k, v]) => literalFor(k, v)).join(', ');
        lines.push(`INSERT INTO ${target} (${cols}) VALUES (${vals});`);
      }
    } else if (m.op === 'update') {
      const sets = Object.entries(m.values)
        .map(([k, v]) => `${quoteIdentifier(k, engine)} = ${literalFor(k, v)}`)
        .join(', ');
      const where = Object.entries(m.keys || {})
        .map(([k, v]) =>
          v === null
            ? `${quoteIdentifier(k, engine)} IS NULL`
            : `${quoteIdentifier(k, engine)} = ${literalFor(k, v)}`
        )
        .join(' AND ');
      lines.push(`UPDATE ${target} SET ${sets} WHERE ${where};`);
    } else if (m.op === 'delete') {
      const where = Object.entries(m.keys || {})
        .map(([k, v]) =>
          v === null
            ? `${quoteIdentifier(k, engine)} IS NULL`
            : `${quoteIdentifier(k, engine)} = ${literalFor(k, v)}`
        )
        .join(' AND ');
      lines.push(`DELETE FROM ${target} WHERE ${where};`);
    }
  }
  lines.push('COMMIT;');
  return lines.join('\n');
}

export interface SqlStatementSpan {
  text: string;
  start: number;
  end: number;
  startLine: number;
  endLine: number;
}

function isCreateTriggerHeader(headerTokens: string[]): boolean {
  if (headerTokens[0] !== 'CREATE') return false;
  if (headerTokens[1] === 'TRIGGER') return true;
  if (
    (headerTokens[1] === 'TEMP' || headerTokens[1] === 'TEMPORARY') &&
    headerTokens[2] === 'TRIGGER'
  ) {
    return true;
  }
  if (headerTokens[1] === 'OR' && headerTokens[2] === 'REPLACE') {
    if (headerTokens[3] === 'TRIGGER') return true;
    if (
      (headerTokens[3] === 'TEMP' || headerTokens[3] === 'TEMPORARY') &&
      headerTokens[4] === 'TRIGGER'
    ) {
      return true;
    }
  }
  return false;
}

export function splitSqlStatements(sql: string, engine?: string): SqlStatementSpan[] {
  const spans: SqlStatementSpan[] = [];
  const len = sql.length;
  const allowBackslashEscape = engine ? getEngineMeta(engine).family === 'mysql' : false;
  let stmtStart = 0;
  let hasExecutableContent = false;
  let i = 0;
  let inSingle = false;
  let inDouble = false;
  let inBacktick = false;
  let inBracket = false;
  let inLineComment = false;
  let inBlockComment = false;
  let dollarTag: string | null = null;
  let headerTokens: string[] = [];
  let triggerBlockDepth = 0;
  let prevNonSpaceChar = '';

  const lineAt = (offset: number): number => {
    let line = 1;
    for (let k = 0; k < offset && k < len; k++) {
      if (sql.charCodeAt(k) === 10) line++;
    }
    return line;
  };

  const pushSpan = (rawStart: number, rawEnd: number) => {
    if (!hasExecutableContent) return;
    let s = rawStart;
    let e = rawEnd;
    while (s < e && /\s/.test(sql[s])) s++;
    while (e > s && /\s/.test(sql[e - 1])) e--;
    if (e <= s) return;
    spans.push({
      text: sql.slice(s, e),
      start: s,
      end: e,
      startLine: lineAt(s),
      endLine: lineAt(Math.max(s, e - 1)),
    });
  };

  while (i < len) {
    const ch = sql[i];
    const next = i + 1 < len ? sql[i + 1] : '';

    if (inLineComment) {
      if (ch === '\n') inLineComment = false;
      i++;
      continue;
    }
    if (inBlockComment) {
      if (ch === '*' && next === '/') {
        inBlockComment = false;
        i += 2;
        continue;
      }
      i++;
      continue;
    }
    if (dollarTag) {
      if (sql.startsWith(dollarTag, i)) {
        i += dollarTag.length;
        dollarTag = null;
        continue;
      }
      i++;
      continue;
    }
    if (inSingle) {
      if (allowBackslashEscape && ch === '\\' && next) {
        i += 2;
        continue;
      }
      if (ch === "'") {
        if (next === "'") {
          i += 2;
          continue;
        }
        inSingle = false;
      }
      i++;
      continue;
    }
    if (inDouble) {
      if (ch === '"') {
        if (next === '"') {
          i += 2;
          continue;
        }
        inDouble = false;
      }
      i++;
      continue;
    }
    if (inBacktick) {
      if (ch === '`') {
        if (next === '`') {
          i += 2;
          continue;
        }
        inBacktick = false;
      }
      i++;
      continue;
    }
    if (inBracket) {
      if (ch === ']') {
        if (next === ']') {
          i += 2;
          continue;
        }
        inBracket = false;
      }
      i++;
      continue;
    }

    if (ch === '-' && next === '-') {
      inLineComment = true;
      i += 2;
      continue;
    }
    if (ch === '/' && next === '*') {
      inBlockComment = true;
      i += 2;
      continue;
    }
    if (ch === "'") {
      inSingle = true;
      hasExecutableContent = true;
      prevNonSpaceChar = ch;
      i++;
      continue;
    }
    if (ch === '"') {
      inDouble = true;
      hasExecutableContent = true;
      prevNonSpaceChar = ch;
      i++;
      continue;
    }
    if (ch === '`') {
      inBacktick = true;
      hasExecutableContent = true;
      prevNonSpaceChar = ch;
      i++;
      continue;
    }
    if (ch === '[') {
      inBracket = true;
      hasExecutableContent = true;
      prevNonSpaceChar = ch;
      i++;
      continue;
    }
    if (ch === '$') {
      const m = sql.slice(i).match(/^\$[A-Za-z0-9_]*\$/);
      if (m) {
        dollarTag = m[0];
        hasExecutableContent = true;
        prevNonSpaceChar = '$';
        i += dollarTag.length;
        continue;
      }
    }
    if (/[A-Za-z_]/.test(ch)) {
      let j = i + 1;
      while (j < len && /[A-Za-z0-9_$]/.test(sql[j])) j++;
      const upper = sql.slice(i, j).toUpperCase();
      hasExecutableContent = true;
      if (prevNonSpaceChar !== '.') {
        if (headerTokens.length < 5) {
          headerTokens.push(upper);
        }
        if (triggerBlockDepth > 0) {
          if (upper === 'BEGIN' || upper === 'CASE') {
            triggerBlockDepth++;
          } else if (upper === 'END') {
            triggerBlockDepth = Math.max(0, triggerBlockDepth - 1);
          }
        } else if (upper === 'BEGIN' && isCreateTriggerHeader(headerTokens)) {
          triggerBlockDepth = 1;
        }
      }
      prevNonSpaceChar = sql[j - 1];
      i = j;
      continue;
    }
    if (ch === ';') {
      if (triggerBlockDepth > 0) {
        prevNonSpaceChar = ch;
        i++;
        continue;
      }
      pushSpan(stmtStart, i);
      stmtStart = i + 1;
      hasExecutableContent = false;
      headerTokens = [];
      triggerBlockDepth = 0;
      prevNonSpaceChar = '';
      i++;
      continue;
    }
    if (!/\s/.test(ch)) {
      hasExecutableContent = true;
      prevNonSpaceChar = ch;
    }
    i++;
  }

  pushSpan(stmtStart, len);
  return spans;
}

export function findStatementAtCursor(
  sql: string,
  cursorOffset: number,
  engine?: string
): SqlStatementSpan | null {
  const spans = splitSqlStatements(sql, engine);
  if (spans.length === 0) return null;
  for (const span of spans) {
    if (cursorOffset >= span.start && cursorOffset <= span.end) {
      return span;
    }
  }
  for (let i = spans.length - 1; i >= 0; i--) {
    if (spans[i].start <= cursorOffset) {
      return spans[i];
    }
  }
  return spans[0];
}

export type SqlTokenKind = 'keyword' | 'string' | 'number' | 'comment' | 'ident' | 'plain';

export interface SqlToken {
  kind: SqlTokenKind;
  value: string;
}

const SQL_KEYWORDS = new Set([
  'SELECT',
  'FROM',
  'WHERE',
  'INSERT',
  'INTO',
  'VALUES',
  'UPDATE',
  'SET',
  'DELETE',
  'CREATE',
  'ALTER',
  'DROP',
  'TABLE',
  'VIEW',
  'INDEX',
  'TRIGGER',
  'DATABASE',
  'SCHEMA',
  'JOIN',
  'LEFT',
  'RIGHT',
  'INNER',
  'OUTER',
  'FULL',
  'CROSS',
  'ON',
  'AS',
  'AND',
  'OR',
  'NOT',
  'IN',
  'IS',
  'NULL',
  'TRUE',
  'FALSE',
  'LIKE',
  'ILIKE',
  'BETWEEN',
  'EXISTS',
  'ORDER',
  'BY',
  'GROUP',
  'HAVING',
  'LIMIT',
  'OFFSET',
  'FETCH',
  'NEXT',
  'ROWS',
  'ONLY',
  'DISTINCT',
  'UNION',
  'ALL',
  'WITH',
  'RECURSIVE',
  'CASE',
  'WHEN',
  'THEN',
  'ELSE',
  'END',
  'BEGIN',
  'COMMIT',
  'ROLLBACK',
  'TRANSACTION',
  'PRAGMA',
  'SHOW',
  'DESCRIBE',
  'DESC',
  'ASC',
  'EXPLAIN',
  'PRIMARY',
  'KEY',
  'FOREIGN',
  'REFERENCES',
  'UNIQUE',
  'DEFAULT',
  'CHECK',
  'CONSTRAINT',
  'RETURNING',
  'TOP',
  'COUNT',
  'SUM',
  'AVG',
  'MIN',
  'MAX',
]);

export function tokenizeSql(source: string): SqlToken[] {
  if (source.length > 160_000) {
    return [{ kind: 'plain', value: source }];
  }
  const tokens: SqlToken[] = [];
  const len = source.length;
  let i = 0;

  while (i < len) {
    const ch = source[i];
    const next = i + 1 < len ? source[i + 1] : '';

    if (ch === '-' && next === '-') {
      let j = i + 2;
      while (j < len && source[j] !== '\n') j++;
      tokens.push({ kind: 'comment', value: source.slice(i, j) });
      i = j;
      continue;
    }

    if (ch === '/' && next === '*') {
      let j = i + 2;
      while (j + 1 < len && !(source[j] === '*' && source[j + 1] === '/')) j++;
      j = Math.min(len, j + 2);
      tokens.push({ kind: 'comment', value: source.slice(i, j) });
      i = j;
      continue;
    }

    if (ch === "'") {
      let j = i + 1;
      while (j < len) {
        if (source[j] === '\\' && j + 1 < len) {
          j += 2;
          continue;
        }
        if (source[j] === "'") {
          if (source[j + 1] === "'") {
            j += 2;
            continue;
          }
          j++;
          break;
        }
        j++;
      }
      tokens.push({ kind: 'string', value: source.slice(i, j) });
      i = j;
      continue;
    }

    if (ch === '"' || ch === '`') {
      const quote = ch;
      let j = i + 1;
      while (j < len) {
        if (source[j] === quote) {
          if (source[j + 1] === quote) {
            j += 2;
            continue;
          }
          j++;
          break;
        }
        j++;
      }
      tokens.push({ kind: 'ident', value: source.slice(i, j) });
      i = j;
      continue;
    }

    if (/[0-9]/.test(ch)) {
      let j = i + 1;
      while (j < len && /[0-9._eE+-]/.test(source[j])) j++;
      tokens.push({ kind: 'number', value: source.slice(i, j) });
      i = j;
      continue;
    }

    if (/[A-Za-z_]/.test(ch)) {
      let j = i + 1;
      while (j < len && /[A-Za-z0-9_$]/.test(source[j])) j++;
      const word = source.slice(i, j);
      tokens.push({
        kind: SQL_KEYWORDS.has(word.toUpperCase()) ? 'keyword' : 'plain',
        value: word,
      });
      i = j;
      continue;
    }

    let j = i + 1;
    while (j < len && !/[-/'`"[0-9A-Za-z_]/.test(source[j])) {
      j++;
    }
    tokens.push({ kind: 'plain', value: source.slice(i, j) });
    i = j;
  }

  return tokens;
}

export function base64ToBytes(b64: string): Uint8Array {
  try {
    const bin = atob(b64);
    const out = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) {
      out[i] = bin.charCodeAt(i);
    }
    return out;
  } catch {
    return new Uint8Array(0);
  }
}

export function base64ToHex(b64: string): string {
  const bytes = base64ToBytes(b64);
  let out = '';
  for (let i = 0; i < bytes.length; i++) {
    out += bytes[i].toString(16).padStart(2, '0');
  }
  return out;
}

export function detectImageMimeFromBase64(b64: string): string | null {
  const bytes = base64ToBytes(b64.slice(0, 64));
  if (
    bytes.length >= 4 &&
    bytes[0] === 0x89 &&
    bytes[1] === 0x50 &&
    bytes[2] === 0x4e &&
    bytes[3] === 0x47
  ) {
    return 'image/png';
  }
  if (bytes.length >= 3 && bytes[0] === 0xff && bytes[1] === 0xd8 && bytes[2] === 0xff) {
    return 'image/jpeg';
  }
  if (
    bytes.length >= 4 &&
    bytes[0] === 0x47 &&
    bytes[1] === 0x49 &&
    bytes[2] === 0x46 &&
    bytes[3] === 0x38
  ) {
    return 'image/gif';
  }
  if (
    bytes.length >= 12 &&
    bytes[0] === 0x52 &&
    bytes[1] === 0x49 &&
    bytes[2] === 0x46 &&
    bytes[3] === 0x46 &&
    bytes[8] === 0x57 &&
    bytes[9] === 0x45 &&
    bytes[10] === 0x42 &&
    bytes[11] === 0x50
  ) {
    return 'image/webp';
  }
  const headText = new TextDecoder().decode(bytes).trimStart();
  if (headText.startsWith('<svg') || (headText.startsWith('<?xml') && headText.includes('<svg'))) {
    return 'image/svg+xml';
  }
  return null;
}

export function formatBase64HexDump(b64: string, maxBytes = 4096): string {
  const bytes = base64ToBytes(b64);
  const limit = Math.min(bytes.length, maxBytes);
  const lines: string[] = [];
  for (let offset = 0; offset < limit; offset += 16) {
    const slice = bytes.subarray(offset, Math.min(offset + 16, limit));
    const hexParts: string[] = [];
    let ascii = '';
    for (let i = 0; i < 16; i++) {
      if (i < slice.length) {
        hexParts.push(slice[i].toString(16).padStart(2, '0'));
        ascii += slice[i] >= 32 && slice[i] <= 126 ? String.fromCharCode(slice[i]) : '.';
      } else {
        hexParts.push('  ');
        ascii += ' ';
      }
    }
    lines.push(`${offset.toString(16).padStart(8, '0')}  ${hexParts.join(' ')}  |${ascii}|`);
  }
  if (bytes.length > maxBytes) {
    lines.push(`... (${bytes.length - maxBytes} more bytes)`);
  }
  return lines.join('\n');
}

export function tryParseJsonString(raw: string): { ok: true; value: unknown } | { ok: false } {
  const trimmed = raw.trim();
  if (
    trimmed.length < 2 ||
    !(
      (trimmed.startsWith('{') && trimmed.endsWith('}')) ||
      (trimmed.startsWith('[') && trimmed.endsWith(']'))
    )
  ) {
    return { ok: false };
  }
  try {
    return { ok: true, value: JSON.parse(trimmed) };
  } catch {
    return { ok: false };
  }
}

export function detectMarkupMode(raw: string): 'xml' | 'html' | null {
  const trimmed = raw.trim();
  if (!trimmed.startsWith('<') || !trimmed.endsWith('>')) return null;
  if (/^<!doctype\s+html/i.test(trimmed) || /^<html\b/i.test(trimmed)) return 'html';
  if (/^<\?xml\b/i.test(trimmed) || /^<[A-Za-z_][\w:.-]*[\s>]/.test(trimmed)) return 'xml';
  return null;
}

export function cellToPlainText(value: DatabaseCellValue): string {
  if (value === null || value === undefined) return 'NULL';
  if (isBinaryCell(value)) return `base64:${value.$bin}`;
  return String(value);
}

export function formatRowsAsTSV(
  columns: DatabaseColumnMeta[],
  rows: DatabaseCellValue[][]
): string {
  const header = columns.map((c) => c.label || c.name).join('\t');
  const body = rows.map((row) =>
    row
      .map((cell) => {
        if (cell === null || cell === undefined) return '';
        if (isBinaryCell(cell)) return cell.$bin;
        return String(cell).replace(/[\t\r\n]+/g, ' ');
      })
      .join('\t')
  );
  return [header, ...body].join('\n');
}

export function formatRowsAsJSON(
  columns: DatabaseColumnMeta[],
  rows: DatabaseCellValue[][]
): string {
  const objects = rows.map((row) => {
    const obj: Record<string, DatabaseCellValue> = {};
    columns.forEach((col, idx) => {
      obj[col.label || col.name] = row[idx] ?? null;
    });
    return obj;
  });
  return JSON.stringify(objects, null, 2);
}

export function formatRowsAsInsertSQL(
  engine: string | undefined,
  database: string | undefined,
  schema: string | undefined,
  table: string,
  columns: DatabaseColumnMeta[],
  rows: DatabaseCellValue[][]
): string {
  const target = qualifyTableName(engine, database, schema, table || 'table_name');
  const colNames = columns.map((c) => quoteIdentifier(c.name, engine)).join(', ');
  return rows
    .map((row) => {
      const vals = columns.map((_, idx) => sqlLiteral(row[idx] ?? null, engine)).join(', ');
      return `INSERT INTO ${target} (${colNames}) VALUES (${vals});`;
    })
    .join('\n');
}
