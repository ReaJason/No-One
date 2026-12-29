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
  javaDrivers?: readonly string[];
  dotnetProviders?: readonly string[];
  phpBackends?: readonly string[];
  nodeBackends?: readonly string[];
  aspProviders?: readonly string[];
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
    javaDrivers: ['com.mysql.cj.jdbc.Driver', 'com.mysql.jdbc.Driver'],
    dotnetProviders: ['MySqlConnector', 'MySql.Data.MySqlClient', 'System.Data.Odbc'],
    phpBackends: ['mysqli', 'pdo_mysql', 'mysql', 'pdo_odbc', 'odbc'],
    nodeBackends: ['mysql_wire'],
    aspProviders: [
      'MySQL ODBC 8.0 Unicode Driver',
      'MySQL ODBC 5.3 Unicode Driver',
      'MySQL ODBC 8.0 ANSI Driver',
    ],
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
    javaDrivers: ['org.mariadb.jdbc.Driver', 'com.mysql.cj.jdbc.Driver', 'com.mysql.jdbc.Driver'],
    dotnetProviders: ['MySqlConnector', 'MySql.Data.MySqlClient', 'System.Data.Odbc'],
    phpBackends: ['mysqli', 'pdo_mysql', 'mysql', 'pdo_odbc', 'odbc'],
    nodeBackends: ['mysql_wire'],
    aspProviders: ['MariaDB ODBC 3.1 Driver', 'MySQL ODBC 8.0 Unicode Driver'],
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
    javaDrivers: ['org.postgresql.Driver'],
    dotnetProviders: ['Npgsql', 'System.Data.Odbc'],
    phpBackends: ['pgsql', 'pdo_pgsql', 'pdo_odbc', 'odbc'],
    nodeBackends: ['pg_wire'],
    aspProviders: ['PostgreSQL Unicode', 'PostgreSQL ANSI', 'PostgreSQL OLE DB Provider'],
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
    javaDrivers: ['org.sqlite.JDBC'],
    dotnetProviders: ['Microsoft.Data.Sqlite', 'System.Data.SQLite', 'System.Data.Odbc'],
    phpBackends: ['sqlite3', 'pdo_sqlite', 'pdo_odbc', 'odbc'],
    nodeBackends: ['sqlite_cli'],
    aspProviders: ['SQLite3 ODBC Driver'],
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
    javaDrivers: ['oracle.jdbc.OracleDriver', 'oracle.jdbc.driver.OracleDriver'],
    dotnetProviders: [
      'Oracle.ManagedDataAccess.Client',
      'Oracle.DataAccess.Client',
      'System.Data.Odbc',
    ],
    phpBackends: ['oci8', 'pdo_oci', 'pdo_odbc', 'odbc'],
    nodeBackends: ['cli'],
    aspProviders: ['OraOLEDB.Oracle', 'MSDAORA'],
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
    javaDrivers: ['dm.jdbc.driver.DmDriver'],
    dotnetProviders: ['Dm.DmClientFactory', 'System.Data.Odbc'],
    phpBackends: ['pdo_odbc', 'odbc'],
    nodeBackends: ['cli'],
    aspProviders: ['DM8 ODBC DRIVER', 'DM7 ODBC DRIVER'],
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
    javaDrivers: ['org.opengauss.Driver', 'org.postgresql.Driver'],
    dotnetProviders: ['Npgsql', 'System.Data.Odbc'],
    phpBackends: ['pgsql', 'pdo_pgsql', 'pdo_odbc', 'odbc'],
    nodeBackends: ['pg_wire', 'cli'],
    aspProviders: ['PostgreSQL Unicode'],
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
    javaDrivers: [
      'com.huawei.gaussdb.jdbc.Driver',
      'com.huawei.gauss200.jdbc.Driver',
      'org.opengauss.Driver',
      'org.postgresql.Driver',
    ],
    dotnetProviders: ['Npgsql', 'System.Data.Odbc'],
    phpBackends: ['pdo_odbc', 'odbc', 'pgsql', 'pdo_pgsql'],
    nodeBackends: ['pg_wire', 'cli'],
    aspProviders: ['GaussDB ODBC Driver', 'PostgreSQL Unicode'],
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
    javaDrivers: ['com.mysql.cj.jdbc.Driver', 'com.mysql.jdbc.Driver'],
    dotnetProviders: ['MySqlConnector', 'MySql.Data.MySqlClient', 'System.Data.Odbc'],
    phpBackends: ['mysqli', 'pdo_mysql', 'pdo_odbc', 'odbc'],
    nodeBackends: ['mysql_wire'],
    aspProviders: ['MySQL ODBC 8.0 Unicode Driver'],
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
    javaDrivers: ['com.kingbase8.Driver', 'com.kingbase.Driver'],
    dotnetProviders: ['Kdbndp', 'Npgsql', 'System.Data.Odbc'],
    phpBackends: ['pdo_odbc', 'odbc', 'pgsql', 'pdo_pgsql'],
    nodeBackends: ['pg_wire', 'cli'],
    aspProviders: ['KingbaseES 8 ODBC Driver'],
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
    javaDrivers: ['com.microsoft.sqlserver.jdbc.SQLServerDriver'],
    dotnetProviders: ['System.Data.SqlClient', 'Microsoft.Data.SqlClient', 'System.Data.Odbc'],
    phpBackends: ['sqlsrv', 'pdo_sqlsrv', 'pdo_odbc', 'odbc'],
    nodeBackends: ['cli'],
    aspProviders: ['MSOLEDBSQL', 'SQLOLEDB', 'SQLNCLI11'],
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
    javaDrivers: [],
    dotnetProviders: ['System.Data.Odbc'],
    phpBackends: ['pdo_odbc', 'odbc'],
    nodeBackends: ['cli'],
    aspProviders: [],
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
    javaDrivers: preset.java_drivers ?? fallback.javaDrivers,
    dotnetProviders: preset.dotnet_providers ?? fallback.dotnetProviders,
    phpBackends: preset.php_backends ?? fallback.phpBackends,
    nodeBackends: preset.node_backends ?? fallback.nodeBackends,
    aspProviders: preset.asp_providers ?? fallback.aspProviders,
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

export function isSingleNamespaceDatabaseEngine(engine?: string): boolean {
  const norm = normalizeDatabaseEngine(engine);
  return norm === 'sqlite' || norm === 'mysql' || norm === 'mariadb' || norm === 'gaussdb_mysql';
}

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
  configuredDatabase?: string;
  username?: string;
  flavor?: string;
  urlHint?: string;
}): string {
  const {
    engine,
    schemas,
    preferredSchema,
    configuredSchema,
    configuredDatabase,
    username,
    flavor,
    urlHint,
  } = params;
  if (engine === 'sqlite') return '';
  if (schemas.length === 0) return '';

  const eng = (engine || '').toLowerCase();
  if (eng === 'mysql' || eng === 'mariadb' || eng === 'gaussdb_mysql') {
    const dbMatch =
      findSchemaMatch(schemas, configuredDatabase) ||
      findSchemaMatch(schemas, preferredSchema) ||
      findSchemaMatch(schemas, configuredSchema);
    if (dbMatch) return dbMatch;
    const userDb = schemas.find((s) => !MYSQL_SYSTEM_DATABASES.has(s.toLowerCase()));
    return userDb || schemas[0] || '';
  }

  const preferredMatch = findSchemaMatch(schemas, preferredSchema);
  if (preferredMatch) return preferredMatch;

  const configuredMatch = findSchemaMatch(schemas, configuredSchema);
  if (configuredMatch) return configuredMatch;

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

const ENGINE_DRIVER_JAR_EXAMPLES: Record<DatabaseEngine, string> = {
  mysql: '/opt/drivers/mysql-connector-j.jar',
  mariadb: '/opt/drivers/mariadb-java-client.jar',
  postgresql: '/opt/drivers/postgresql.jar',
  sqlite: '/opt/drivers/sqlite-jdbc.jar',
  oracle: '/opt/drivers/ojdbc8.jar',
  dm: '/opt/drivers/DmJdbcDriver18.jar',
  opengauss: '/opt/drivers/opengauss-jdbc.jar',
  gaussdb: '/opt/drivers/gsjdbc4.jar',
  gaussdb_mysql: '/opt/drivers/mysql-connector-j.jar',
  kingbase: '/opt/drivers/kingbase8.jar',
  sqlserver: '/opt/drivers/mssql-jdbc.jar',
  generic: '/opt/drivers/jdbc-driver.jar',
};

const ENGINE_NODE_CLI_EXAMPLES: Record<DatabaseEngine, string> = {
  mysql: '/usr/bin/mysql',
  mariadb: '/usr/bin/mariadb',
  postgresql: '/usr/bin/psql',
  sqlite: '/usr/bin/sqlite3',
  oracle: '/usr/bin/sqlplus',
  dm: '/opt/dmdbms/bin/disql',
  opengauss: '/usr/bin/gsql',
  gaussdb: '/usr/bin/gsql',
  gaussdb_mysql: '/usr/bin/mysql',
  kingbase: '/opt/Kingbase/ES/V8/Server/bin/ksql',
  sqlserver: '/opt/mssql-tools/bin/sqlcmd',
  generic: '',
};

export function getEngineDriverJarPlaceholder(engine: DatabaseEngine): string {
  const jarPath = ENGINE_DRIVER_JAR_EXAMPLES[engine] ?? ENGINE_DRIVER_JAR_EXAMPLES.generic;
  return `${jarPath}\njar:jar_1a2b3c4d`;
}

export function getEngineNodeCliPlaceholder(engine: DatabaseEngine): string {
  return ENGINE_NODE_CLI_EXAMPLES[engine] ?? '';
}

export function isInMemorySqliteConnection(
  conn:
    | Pick<
        DatabaseConnectionConfig,
        'engine' | 'path' | 'database' | 'url_override' | 'connection_string_override'
      >
    | null
    | undefined
): boolean {
  if (!conn || conn.engine !== 'sqlite') return false;
  const candidates = [conn.path, conn.database, conn.url_override, conn.connection_string_override];
  for (const raw of candidates) {
    const trimmed = raw?.trim().toLowerCase();
    if (!trimmed) continue;
    if (
      trimmed === ':memory:' ||
      trimmed.includes(':memory:') ||
      /(?:[?&;]|^)mode=memory(?:[&;]|$)/i.test(trimmed)
    ) {
      return true;
    }
  }
  return false;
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
