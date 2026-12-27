import type {
  DatabaseBinaryCell,
  DatabaseCellValue,
  DatabaseConnectionConfig,
  DatabaseDialectFamily,
  DatabaseEngine,
  DatabaseEnginePreset,
  DatabaseRuntimeEngineSupport,
  DatabaseSQLSnippet,
} from '../../types.ts';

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
