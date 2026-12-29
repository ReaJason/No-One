import assert from 'node:assert/strict';
import test from 'node:test';

import {
  applyOptimisticCommitToResult,
  mergeStagedCellEdit,
  mergeStagedInsertEdit,
} from './databaseTabHelpers.ts';
import {
  buildMutationPreviewSql,
  buildTableBrowseSql,
  buildTableExportSql,
  coerceRecordByColumnTypes,
  coerceTypedCellValue,
  detectImageMimeFromBase64,
  discoverTargetDbEndpoints,
  engineMetaFromPreset,
  findStatementAtCursor,
  formatRowsAsInsertSQL,
  formatRowsAsJSON,
  formatRowsAsTSV,
  getEngineDriverJarPlaceholder,
  getEngineMeta,
  getEngineNodeCliPlaceholder,
  isInMemorySqliteConnection,
  isSingleNamespaceDatabaseEngine,
  normalizeDatabaseEngine,
  parseConnectionString,
  pickDefaultDatabase,
  pickDefaultSchema,
  serializeRowKey,
  splitSqlStatements,
  tokenizeSql,
} from './dbUtils.ts';

test('isSingleNamespaceDatabaseEngine distinguishes MySQL/MariaDB/SQLite from schema-layered engines', () => {
  assert.equal(isSingleNamespaceDatabaseEngine('mysql'), true);
  assert.equal(isSingleNamespaceDatabaseEngine('mariadb'), true);
  assert.equal(isSingleNamespaceDatabaseEngine('gaussdb_mysql'), true);
  assert.equal(isSingleNamespaceDatabaseEngine('sqlite'), true);
  assert.equal(isSingleNamespaceDatabaseEngine('postgresql'), false);
  assert.equal(isSingleNamespaceDatabaseEngine('mssql'), false);
  assert.equal(isSingleNamespaceDatabaseEngine('oracle'), false);
});

test('parseConnectionString parses jdbc, uri, and ADO.NET formats', () => {
  const pg = parseConnectionString(
    'postgresql://alice:s3cr3t@10.0.0.5:5433/appdb?sslmode=require&currentSchema=public'
  );
  assert.equal(pg?.engine, 'postgresql');
  assert.equal(pg?.host, '10.0.0.5');
  assert.equal(pg?.port, 5433);
  assert.equal(pg?.database, 'appdb');
  assert.equal(pg?.schema, 'public');
  assert.equal(pg?.username, 'alice');
  assert.equal(pg?.password, 's3cr3t');
  assert.equal(pg?.ssl_mode, 'require');

  const mysql = parseConnectionString(
    'jdbc:mysql://db.local:3306/shop?user=root&password=pw123&sslMode=DISABLED'
  );
  assert.equal(mysql?.engine, 'mysql');
  assert.equal(mysql?.host, 'db.local');
  assert.equal(mysql?.port, 3306);
  assert.equal(mysql?.database, 'shop');
  assert.equal(mysql?.username, 'root');
  assert.equal(mysql?.password, 'pw123');
  assert.equal(mysql?.ssl_mode, 'DISABLED');

  const oracleService = parseConnectionString('jdbc:oracle:thin:@//10.1.1.2:1521/ORCLPDB1');
  assert.equal(oracleService?.engine, 'oracle');
  assert.equal(oracleService?.host, '10.1.1.2');
  assert.equal(oracleService?.port, 1521);
  assert.equal(oracleService?.database, 'ORCLPDB1');
  assert.equal(oracleService?.oracle?.address_mode, 'service');
  assert.equal(oracleService?.java?.oracle_address_mode, undefined);

  const oracleSid = parseConnectionString('jdbc:oracle:thin:@10.1.1.2:1521:XE');
  assert.equal(oracleSid?.engine, 'oracle');
  assert.equal(oracleSid?.database, 'XE');
  assert.equal(oracleSid?.oracle?.address_mode, 'sid');
  assert.equal(oracleSid?.java?.oracle_address_mode, undefined);

  const oracleTns = parseConnectionString(
    'jdbc:oracle:thin:@(DESCRIPTION=(ADDRESS=(PROTOCOL=TCP)(HOST=10.1.1.3)(PORT=1521))(CONNECT_DATA=(SID=ORCL)))'
  );
  assert.equal(oracleTns?.engine, 'oracle');
  assert.equal(oracleTns?.oracle?.address_mode, 'sid');
  assert.equal(oracleTns?.java?.oracle_address_mode, undefined);

  const oracleAdo = parseConnectionString(
    'Data Source=10.1.1.2:1521/ORCLPDB1;User Id=sys;Password=pw;DBA Privilege=SYSDBA;'
  );
  assert.equal(oracleAdo?.engine, 'oracle');
  assert.equal(oracleAdo?.oracle?.address_mode, 'service');
  assert.equal(oracleAdo?.oracle?.login_mode, 'sysdba');
  assert.equal(oracleAdo?.java?.oracle_address_mode, undefined);
  assert.equal(oracleAdo?.java?.oracle_login_mode, undefined);

  const sqlite = parseConnectionString('jdbc:sqlite:/var/data/app.sqlite3');
  assert.equal(sqlite?.engine, 'sqlite');
  assert.equal(sqlite?.path, '/var/data/app.sqlite3');

  const ado = parseConnectionString(
    'Server=127.0.0.1,1433;Database=corp;User Id=sa;Password=Pass!;Encrypt=true;'
  );
  assert.equal(ado?.engine, 'sqlserver');
  assert.equal(ado?.host, '127.0.0.1');
  assert.equal(ado?.port, 1433);
  assert.equal(ado?.database, 'corp');
  assert.equal(ado?.username, 'sa');
  assert.equal(ado?.password, 'Pass!');
});

test('discoverTargetDbEndpoints extracts listening database ports from procnet and sysinfo', () => {
  const discovered = discoverTargetDbEndpoints(
    {
      env: {
        DATABASE_URL: 'postgres://app:pw@10.2.3.4:5432/prod',
      },
    },
    {
      os: 'linux',
      mode: 'all',
      backend: 'procfs',
      duration_ms: 10,
      processes: [],
      ports: [
        {
          id: '1',
          protocol: 'tcp',
          local_addr: '0.0.0.0',
          local_port: 3306,
          state: 'LISTEN',
          pid: 100,
          process: 'mysqld',
        },
        {
          id: '2',
          protocol: 'tcp',
          local_addr: '127.0.0.1',
          local_port: 54321,
          state: 'LISTEN',
          pid: 101,
          process: 'kingbase',
        },
      ],
      summary: {
        process_count: 2,
        port_count: 2,
        listening_count: 2,
        established_count: 0,
        correlated_pid_count: 2,
      },
    }
  );
  assert.equal(discovered.length, 3);
  assert.equal(discovered[0]?.engine, 'mysql');
  assert.equal(discovered[0]?.host, '127.0.0.1');
  assert.equal(discovered[1]?.engine, 'kingbase');
  assert.equal(discovered[2]?.engine, 'postgresql');
  assert.equal(discovered[2]?.host, '10.2.3.4');
});

test('splitSqlStatements and findStatementAtCursor respect quotes, comments, and dollar quotes', () => {
  const sql = `SELECT 'a;b' AS x; -- comment ; ignored\nSELECT $$hello;world$$;\nUPDATE t SET v = 1;`;
  const spans = splitSqlStatements(sql);
  assert.equal(spans.length, 3);
  assert.equal(spans[0]?.text, `SELECT 'a;b' AS x`);
  assert.match(spans[1]?.text || '', /SELECT \$\$hello;world\$\$/);
  assert.equal(spans[2]?.text, 'UPDATE t SET v = 1');

  const hit = findStatementAtCursor(sql, spans[1].start + 5);
  assert.equal(hit?.start, spans[1]?.start);
});

test('buildTableBrowseSql and buildMutationPreviewSql quote identifiers per dialect', () => {
  const mysqlSql = buildTableBrowseSql({
    engine: 'mysql',
    database: 'shop',
    table: 'users',
    filters: [
      { id: '1', column: 'status', operator: '=', value: 'active', enabled: true },
      { id: '2', column: 'deleted_at', operator: 'IS NULL', value: '', enabled: true },
    ],
    sortColumn: 'id',
    sortDirection: 'desc',
    limit: 50,
  });
  assert.equal(
    mysqlSql,
    "SELECT * FROM `shop`.`users` WHERE `status` = 'active' AND `deleted_at` IS NULL ORDER BY `id` DESC LIMIT 50"
  );

  const preview = buildMutationPreviewSql('postgresql', 'app', 'public', 'users', [
    {
      id: 'm1',
      op: 'update',
      keys: { id: '42' },
      values: { email: 'a@b.com', note: null },
    },
  ]);
  assert.match(
    preview,
    /UPDATE "public"\."users" SET "email" = 'a@b\.com', "note" = NULL WHERE "id" = '42';/
  );
});

test('tokenizeSql, image magic detection, and row formatters work accurately', () => {
  const tokens = tokenizeSql("SELECT 1, 'ok' -- note");
  assert.equal(tokens[0]?.kind, 'keyword');
  assert.ok(tokens.some((t) => t.kind === 'number' && t.value === '1'));
  assert.ok(tokens.some((t) => t.kind === 'string' && t.value === "'ok'"));
  assert.ok(tokens.some((t) => t.kind === 'comment'));

  // 1x1 PNG header bytes in base64: 89 50 4E 47 0D 0A 1A 0A
  assert.equal(detectImageMimeFromBase64('iVBORw0KGgo='), 'image/png');
  assert.equal(detectImageMimeFromBase64('AAAA'), null);

  const cols = [
    { name: 'id', kind: 'int' as const },
    { name: 'name', kind: 'text' as const },
  ];
  const rows = [
    ['1', 'NULL'],
    ['2', null],
  ];
  assert.equal(formatRowsAsTSV(cols, rows), 'id\tname\n1\tNULL\n2\t');
  assert.match(formatRowsAsJSON(cols, rows), /"name": null/);
  assert.match(
    formatRowsAsInsertSQL('sqlite', 'main', undefined, 'items', cols, rows),
    /INSERT INTO "items" \("id", "name"\) VALUES \('2', NULL\);/
  );
});

test('serializeRowKey produces stable, type-safe keys independent of property insertion order', () => {
  assert.equal(serializeRowKey(undefined), '');
  assert.equal(serializeRowKey({}), '');

  const k1 = serializeRowKey({ id: '42', tenant: 'acme' });
  const k2 = serializeRowKey({ tenant: 'acme', id: '42' });
  assert.equal(k1, k2);
  assert.ok(k1.length > 0);

  // Must distinguish SQL NULL from literal string "NULL", numbers from strings, and binary cells
  assert.notEqual(serializeRowKey({ note: null }), serializeRowKey({ note: 'NULL' }));
  assert.notEqual(serializeRowKey({ id: 1 }), serializeRowKey({ id: '1' }));
  assert.notEqual(
    serializeRowKey({ raw: { $bin: 'AQID', size: 3 } }),
    serializeRowKey({ raw: 'AQID' })
  );
});

test('buildTableExportSql preserves filters and sorting without LIMIT, TOP, or ROWNUM across dialects', () => {
  const filters = [
    { id: 'f1', column: 'category', operator: '=' as const, value: 'alpha', enabled: true },
  ];

  const pgExport = buildTableExportSql({
    engine: 'postgresql',
    database: 'noonelab',
    schema: 'public',
    table: 'bulk_records',
    filters,
    sortColumn: 'id',
    sortDirection: 'asc',
  });
  assert.equal(
    pgExport,
    `SELECT * FROM "public"."bulk_records" WHERE "category" = 'alpha' ORDER BY "id" ASC`
  );
  assert.doesNotMatch(pgExport, /\bLIMIT\b|\bOFFSET\b/i);

  const mssqlExport = buildTableExportSql({
    engine: 'sqlserver',
    schema: 'dbo',
    table: 'orders',
    rawWhere: 'total > 100',
    sortColumn: 'created_at',
    sortDirection: 'desc',
  });
  assert.equal(
    mssqlExport,
    'SELECT * FROM [dbo].[orders] WHERE (total > 100) ORDER BY [created_at] DESC'
  );
  assert.doesNotMatch(mssqlExport, /\bTOP\b|\bFETCH\b|\bOFFSET\b/i);

  const oracleExport = buildTableExportSql({
    engine: 'oracle',
    schema: 'HR',
    table: 'EMPLOYEES',
    sortColumn: 'EMPLOYEE_ID',
    sortDirection: 'asc',
  });
  assert.equal(oracleExport, 'SELECT * FROM "HR"."EMPLOYEES" ORDER BY "EMPLOYEE_ID" ASC');
  assert.doesNotMatch(oracleExport, /\bROWNUM\b|\bFETCH\b/i);

  // Cursor-based browse omits inner LIMIT when unlimited: true
  const cursorBrowse = buildTableBrowseSql({
    engine: 'postgresql',
    schema: 'public',
    table: 'bulk_records',
    sortColumn: 'id',
    sortDirection: 'asc',
    limit: 200,
    unlimited: true,
  });
  assert.equal(cursorBrowse, 'SELECT * FROM "public"."bulk_records" ORDER BY "id" ASC');
});

test('pickDefaultDatabase skips MySQL system schemas when no database is configured', () => {
  assert.equal(
    pickDefaultDatabase('mysql', '', [
      'information_schema',
      'mysql',
      'performance_schema',
      'sys',
      'noonelab',
    ]),
    'noonelab'
  );
  assert.equal(
    pickDefaultDatabase('mariadb', undefined, ['information_schema', 'mysql', 'app_db']),
    'app_db'
  );
  assert.equal(
    pickDefaultDatabase('mysql', 'custom_db', ['information_schema', 'custom_db', 'other']),
    'custom_db'
  );
  assert.equal(pickDefaultDatabase('sqlite', '', []), 'main');
});

test('splitSqlStatements and findStatementAtCursor handle cursor boundaries, brackets, comments, and dialects', () => {
  // Exact boundary: offset 9 is the 'S' of SELECT 2 in "SELECT 1;SELECT 2"
  const hitSecond = findStatementAtCursor('SELECT 1;SELECT 2', 9);
  assert.equal(hitSecond?.text, 'SELECT 2');
  const hitFirst = findStatementAtCursor('SELECT 1;SELECT 2', 8);
  assert.equal(hitFirst?.text, 'SELECT 1');

  // SQL Server bracket identifiers containing semicolons
  const bracketSpans = splitSqlStatements('SELECT [a;b] FROM t; SELECT 2', 'sqlserver');
  assert.equal(bracketSpans.length, 2);
  assert.equal(bracketSpans[0]?.text, 'SELECT [a;b] FROM t');
  assert.equal(bracketSpans[1]?.text, 'SELECT 2');

  // Trailing comment after semicolon must not become an empty second statement
  const trailingCommentSpans = splitSqlStatements('SELECT 1; -- end of script');
  assert.equal(trailingCommentSpans.length, 1);
  assert.equal(trailingCommentSpans[0]?.text, 'SELECT 1');

  // SQLite trailing backslash in string literal vs MySQL backslash escape
  const sqliteSpans = splitSqlStatements("SELECT 'a\\'; SELECT 2", 'sqlite');
  assert.equal(sqliteSpans.length, 2);
  assert.equal(sqliteSpans[0]?.text, "SELECT 'a\\'");
  assert.equal(sqliteSpans[1]?.text, 'SELECT 2');

  const mysqlSpans = splitSqlStatements("SELECT 'a\\'b;c'; SELECT 2", 'mysql');
  assert.equal(mysqlSpans.length, 2);
  assert.equal(mysqlSpans[0]?.text, "SELECT 'a\\'b;c'");
  assert.equal(mysqlSpans[1]?.text, 'SELECT 2');
});

test('buildMutationPreviewSql handles empty insert draft using DEFAULT VALUES', () => {
  const sql = buildMutationPreviewSql('postgresql', 'noonelab', 'public', 'users', [
    { id: 'ins-1', op: 'insert', values: {} },
  ]);
  assert.match(sql, /INSERT INTO "public"\."users" DEFAULT VALUES;/);
});

test('parseConnectionString preserves URI query properties and handles sqlite/dm/ADO edge cases', () => {
  const sqliteUri = parseConnectionString('sqlite:///tmp/qa_app.sqlite');
  assert.equal(sqliteUri?.engine, 'sqlite');
  assert.equal(sqliteUri?.path, '/tmp/qa_app.sqlite');

  const dmJdbc = parseConnectionString('jdbc:dm://10.0.0.8:5236?schema=SYSDBA&user=dm&password=pw');
  assert.equal(dmJdbc?.engine, 'dm');
  assert.equal(dmJdbc?.host, '10.0.0.8');
  assert.equal(dmJdbc?.port, 5236);
  assert.equal(dmJdbc?.schema, 'SYSDBA');
  assert.equal(dmJdbc?.username, 'dm');
  assert.equal(dmJdbc?.password, 'pw');

  const pgProps = parseConnectionString(
    'postgresql://u:p@127.0.0.1:5432/lab?application_name=noone&connect_timeout=5'
  );
  assert.equal(pgProps?.properties?.application_name, 'noone');
  assert.equal(pgProps?.properties?.connect_timeout, '5');

  const adoPg = parseConnectionString(
    'Provider=Npgsql;Host=10.1.2.3;Port=5432;Database=metrics;Username=ops;Password=secret;'
  );
  assert.equal(adoPg?.engine, 'postgresql');
  assert.equal(adoPg?.host, '10.1.2.3');
  assert.equal(adoPg?.port, 5432);
  assert.equal(adoPg?.database, 'metrics');

  const sqliteQuery = parseConnectionString('sqlite:///tmp/app.db?mode=ro&cache=shared');
  assert.equal(sqliteQuery?.engine, 'sqlite');
  assert.equal(sqliteQuery?.path, '/tmp/app.db');
  assert.equal(sqliteQuery?.database, '/tmp/app.db');
  assert.equal(sqliteQuery?.properties?.mode, 'ro');
  assert.equal(sqliteQuery?.properties?.cache, 'shared');

  const upperJdbc = parseConnectionString(
    'jdbc:postgresql://10.0.0.9:5432/appdb?USER=admin&PASSWORD=SecRet!1&SSLMODE=require&SCHEMA=analytics&ApplicationName=NoOne'
  );
  assert.equal(upperJdbc?.engine, 'postgresql');
  assert.equal(upperJdbc?.username, 'admin');
  assert.equal(upperJdbc?.password, 'SecRet!1');
  assert.equal(upperJdbc?.ssl_mode, 'require');
  assert.equal(upperJdbc?.schema, 'analytics');
  assert.equal(upperJdbc?.properties?.ApplicationName, 'NoOne');
  assert.equal(upperJdbc?.properties?.USER, undefined);
  assert.equal(upperJdbc?.properties?.PASSWORD, undefined);
});

test('coerceTypedCellValue and buildMutationPreviewSql format typed literals and qualify SQLite main schema', () => {
  assert.equal(coerceTypedCellValue('true', 'bool'), true);
  assert.equal(coerceTypedCellValue('FALSE', 'bool'), false);
  assert.equal(coerceTypedCellValue('1', 'bool'), true);
  assert.equal(coerceTypedCellValue('0', 'bool'), false);
  assert.equal(coerceTypedCellValue('not-a-bool', 'bool'), 'not-a-bool');

  assert.equal(coerceTypedCellValue('42', 'int'), 42);
  assert.equal(coerceTypedCellValue('-7', 'int'), -7);
  assert.equal(coerceTypedCellValue('abc', 'int'), 'abc');

  assert.equal(coerceTypedCellValue('19.5', 'float'), 19.5);
  assert.equal(coerceTypedCellValue('123.45', 'decimal'), 123.45);
  assert.equal(coerceTypedCellValue('NaN', 'float'), 'NaN');
  assert.equal(coerceTypedCellValue(null, 'int'), null);

  const colTypes = { id: 'int', active: 'bool', score: 'float', email: 'text' };
  const coerced = coerceRecordByColumnTypes(
    { id: '42', active: 'false', score: '98.5', email: 'a@b.com' },
    colTypes
  );
  assert.deepEqual(coerced, { id: 42, active: false, score: 98.5, email: 'a@b.com' });

  const pgPreview = buildMutationPreviewSql(
    'postgresql',
    'app',
    'public',
    'users',
    [
      {
        id: 'm1',
        op: 'update',
        keys: { id: '42' },
        values: { active: 'false', score: '98.5', email: 'a@b.com', note: null },
      },
      {
        id: 'm2',
        op: 'insert',
        values: { id: '43', active: 'true', score: 'invalid_num' },
      },
    ],
    colTypes
  );
  assert.match(
    pgPreview,
    /UPDATE "public"\."users" SET "active" = FALSE, "score" = 98\.5, "email" = 'a@b\.com', "note" = NULL WHERE "id" = 42;/
  );
  assert.match(
    pgPreview,
    /INSERT INTO "public"\."users" \("id", "active", "score"\) VALUES \(43, TRUE, 'invalid_num'\);/
  );

  const sqlitePreview = buildMutationPreviewSql(
    'sqlite',
    'main',
    'main',
    'qa_v2_sqlite_test',
    [{ id: 'm3', op: 'delete', keys: { id: '7' }, values: {} }],
    { id: 'int' }
  );
  assert.match(sqlitePreview, /DELETE FROM "main"\."qa_v2_sqlite_test" WHERE "id" = 7;/);
});

test('splitSqlStatements and findStatementAtCursor keep SQLite CREATE TRIGGER BEGIN...END intact', () => {
  const script = [
    'CREATE TABLE t (id INTEGER PRIMARY KEY, v TEXT);',
    'CREATE TABLE log (msg TEXT);',
    "CREATE TRIGGER trg_t AFTER INSERT ON t BEGIN INSERT INTO log VALUES (CASE WHEN new.v = 'END;' THEN 'quoted' ELSE new.end END); -- END; comment\n UPDATE t SET v = 'ok' WHERE id = new.id; END;",
    "INSERT INTO t(v) VALUES ('a');",
    'SELECT * FROM log;',
  ].join('\n');

  const spans = splitSqlStatements(script, 'sqlite');
  assert.equal(spans.length, 5);
  assert.equal(spans[0]?.text, 'CREATE TABLE t (id INTEGER PRIMARY KEY, v TEXT)');
  assert.equal(spans[1]?.text, 'CREATE TABLE log (msg TEXT)');
  assert.match(spans[2]?.text || '', /^CREATE TRIGGER trg_t[\s\S]*END$/);
  assert.equal(spans[3]?.text, "INSERT INTO t(v) VALUES ('a')");
  assert.equal(spans[4]?.text, 'SELECT * FROM log');

  // Cursor right before END; must resolve the entire trigger statement, not "END"
  const endOffset = script.indexOf('END;', script.indexOf('UPDATE t'));
  const hit = findStatementAtCursor(script, endOffset, 'sqlite');
  assert.equal(hit?.text, spans[2]?.text);

  // Temporary trigger variant
  const tempScript =
    'CREATE TEMPORARY TRIGGER trg_tmp BEFORE DELETE ON t BEGIN DELETE FROM log; END; SELECT 1;';
  const tempSpans = splitSqlStatements(tempScript, 'sqlite');
  assert.equal(tempSpans.length, 2);
  assert.match(tempSpans[0]?.text || '', /^CREATE TEMPORARY TRIGGER trg_tmp.*END$/);
  assert.equal(tempSpans[1]?.text, 'SELECT 1');
});

test('pickDefaultSchema validates against available schemas and falls back to engine defaults', () => {
  assert.equal(
    pickDefaultSchema({
      engine: 'postgresql',
      schemas: ['information_schema', 'public', 'app'],
      preferredSchema: 'APP', // stale from Derby
    }),
    'app'
  );
  assert.equal(
    pickDefaultSchema({
      engine: 'postgresql',
      schemas: ['information_schema', 'public'],
      preferredSchema: 'SYSDBA', // stale from DM
    }),
    'public'
  );
  assert.equal(
    pickDefaultSchema({
      engine: 'sqlserver',
      schemas: ['guest', 'dbo', 'sys'],
      preferredSchema: 'public',
    }),
    'dbo'
  );
  assert.equal(
    pickDefaultSchema({
      engine: 'generic',
      schemas: ['INFORMATION_SCHEMA', 'PUBLIC'],
      preferredSchema: 'SYSDBA',
      urlHint: 'jdbc:h2:mem:testdb',
    }),
    'PUBLIC'
  );
  assert.equal(
    pickDefaultSchema({
      engine: 'generic',
      schemas: ['APP', 'NULLID', 'SYS'],
      preferredSchema: 'PUBLIC',
      urlHint: 'jdbc:derby:memory:testdb',
    }),
    'APP'
  );
  assert.equal(
    pickDefaultSchema({
      engine: 'oracle',
      schemas: ['HR', 'SYSTEM', 'SYS'],
      preferredSchema: 'dbo',
      username: 'system',
    }),
    'SYSTEM'
  );
});

test('parseConnectionString preserves TLS verification, removes duplicate props, and parses Oracle/Kingbase accurately', () => {
  const mssqlVerify = parseConnectionString(
    'jdbc:sqlserver://10.0.0.5:1433;databaseName=corp;user=sa;password=pw;encrypt=true;trustServerCertificate=false;applicationName=audit'
  );
  assert.equal(mssqlVerify?.engine, 'sqlserver');
  assert.equal(mssqlVerify?.ssl_mode, 'verify-full');
  assert.equal(mssqlVerify?.ssl_verify, true);
  assert.deepEqual(mssqlVerify?.properties, { applicationName: 'audit' });

  const mssqlTrust = parseConnectionString(
    'jdbc:sqlserver://10.0.0.5:1433;databaseName=corp;encrypt=true;trustServerCertificate=true'
  );
  assert.equal(mssqlTrust?.ssl_mode, 'trust');
  assert.equal(mssqlTrust?.ssl_verify, false);

  const mysqlNoSsl = parseConnectionString(
    'jdbc:mysql://db.local:3306/app?useSSL=false&characterEncoding=utf8mb4&serverTimezone=UTC'
  );
  assert.equal(mysqlNoSsl?.ssl_mode, 'DISABLED');
  assert.equal(mysqlNoSsl?.charset, 'utf8mb4');
  assert.deepEqual(mysqlNoSsl?.properties, { serverTimezone: 'UTC' });

  const pgClean = parseConnectionString(
    'jdbc:postgresql://10.0.0.8:5432/prod?sslmode=verify-ca&currentSchema=app&sslrootcert=/etc/ca.pem&ApplicationName=NoOne'
  );
  assert.equal(pgClean?.ssl_mode, 'verify-ca');
  assert.equal(pgClean?.schema, 'app');
  assert.equal(pgClean?.ca_cert_path, '/etc/ca.pem');
  assert.deepEqual(pgClean?.properties, { ApplicationName: 'NoOne' });

  const kb = parseConnectionString('jdbc:kingbase://10.0.0.9:54321/test');
  assert.equal(kb?.engine, 'kingbase');
  assert.equal(kb?.java?.driver_class, 'com.kingbase.Driver');

  const kb8 = parseConnectionString('jdbc:kingbase8://10.0.0.9:54321/test');
  assert.equal(kb8?.java?.driver_class, 'com.kingbase8.Driver');

  const oraAdo = parseConnectionString(
    'Provider=OraOLEDB.Oracle;Data Source=//10.1.2.3:1521/ORCLPDB1;User ID=sys;Password=pw;DBA Privilege=SYSDBA;'
  );
  assert.equal(oraAdo?.engine, 'oracle');
  assert.equal(oraAdo?.host, '10.1.2.3');
  assert.equal(oraAdo?.port, 1521);
  assert.equal(oraAdo?.database, 'ORCLPDB1');
  assert.equal(oraAdo?.oracle?.address_mode, 'service');
  assert.equal(oraAdo?.oracle?.login_mode, 'sysdba');

  const oraDesc = parseConnectionString(
    'jdbc:oracle:thin:@(DESCRIPTION=(ADDRESS=(PROTOCOL=TCP)(HOST=10.1.2.9)(PORT=1522))(CONNECT_DATA=(SID=XE)))'
  );
  assert.equal(oraDesc?.engine, 'oracle');
  assert.equal(oraDesc?.host, '10.1.2.9');
  assert.equal(oraDesc?.port, 1522);
  assert.equal(oraDesc?.database, 'XE');
  assert.equal(oraDesc?.oracle?.address_mode, 'sid');
  assert.ok(oraDesc?.url_override?.includes('DESCRIPTION'));

  const adoSql = parseConnectionString(
    'Server=10.0.0.6,1433;Database=corp;User Id=sa;Password=pw;Encrypt=True;TrustServerCertificate=False;'
  );
  assert.equal(adoSql?.engine, 'sqlserver');
  assert.equal(adoSql?.ssl_mode, 'verify-full');
  assert.equal(adoSql?.ssl_verify, true);

  // Unknown engine falls back to generic, aliases normalize accurately, and Oracle default SQL uses FROM DUAL.
  assert.equal(getEngineMeta('unknown_engine').engine, 'generic');
  assert.equal(normalizeDatabaseEngine('mssql'), 'sqlserver');
  assert.equal(normalizeDatabaseEngine('postgres'), 'postgresql');
  assert.equal(getEngineMeta('oracle').defaultSql, 'SELECT 1 FROM DUAL;');
  assert.deepEqual([...getEngineMeta('oracle').sslModes], ['disable']);
});

test('engineMetaFromPreset preserves runtime driver/provider metadata and dynamic placeholders', () => {
  const sqliteMeta = engineMetaFromPreset({
    id: 'sqlite',
    display_name: 'SQLite',
    family: 'sqlite',
    default_port: 0,
    default_connect_timeout_ms: 10000,
    default_query_timeout_ms: 15000,
    java_drivers: ['org.sqlite.JDBC'],
    dotnet_providers: ['Microsoft.Data.Sqlite', 'System.Data.SQLite'],
    php_backends: ['sqlite3', 'pdo_sqlite'],
    node_backends: ['sqlite_cli'],
    asp_providers: ['SQLite3 ODBC Driver'],
  });
  assert.deepEqual(sqliteMeta.javaDrivers, ['org.sqlite.JDBC']);
  assert.deepEqual(sqliteMeta.dotnetProviders, ['Microsoft.Data.Sqlite', 'System.Data.SQLite']);
  assert.deepEqual(sqliteMeta.phpBackends, ['sqlite3', 'pdo_sqlite']);
  assert.deepEqual(sqliteMeta.nodeBackends, ['sqlite_cli']);
  assert.deepEqual(sqliteMeta.aspProviders, ['SQLite3 ODBC Driver']);
  assert.match(getEngineDriverJarPlaceholder('sqlite'), /sqlite-jdbc\.jar/);
  assert.match(getEngineDriverJarPlaceholder('postgresql'), /postgresql\.jar/);
  assert.equal(getEngineNodeCliPlaceholder('sqlite'), '/usr/bin/sqlite3');
  assert.equal(getEngineNodeCliPlaceholder('postgresql'), '/usr/bin/psql');
});

test('isInMemorySqliteConnection detects in-memory sqlite configurations accurately', () => {
  assert.equal(isInMemorySqliteConnection({ engine: 'sqlite', path: ':memory:' }), true);
  assert.equal(
    isInMemorySqliteConnection({ engine: 'sqlite', database: 'file::memory:?cache=shared' }),
    true
  );
  assert.equal(
    isInMemorySqliteConnection({ engine: 'sqlite', url_override: 'file:memdb?mode=memory' }),
    true
  );
  assert.equal(isInMemorySqliteConnection({ engine: 'sqlite', path: '/tmp/app.sqlite3' }), false);
  assert.equal(isInMemorySqliteConnection({ engine: 'postgresql', database: ':memory:' }), false);
  assert.equal(isInMemorySqliteConnection(null), false);
});

test('applyOptimisticCommitToResult patches committed updates and removes committed deletes', () => {
  const columns = [
    { name: 'id', kind: 'int' as const, primary_key: true },
    { name: 'email', kind: 'text' as const },
    { name: 'age', kind: 'int' as const },
  ];
  const rowKeys = [serializeRowKey({ id: 1 }), serializeRowKey({ id: 2 })];
  const initialResult = {
    kind: 'rows' as const,
    columns,
    rows: [
      [1, 'old@example.com', 20],
      [2, 'remove@example.com', 30],
    ],
    row_count: 2,
  };
  let staged = mergeStagedCellEdit([], {
    rowKey: rowKeys[0],
    rowIndex: 0,
    keys: { id: 1 },
    colName: 'email',
    value: 'new@example.com',
  });
  staged = mergeStagedCellEdit(staged, {
    rowKey: rowKeys[0],
    rowIndex: 0,
    keys: { id: 1 },
    colName: 'age',
    value: '25',
  });
  staged.push({
    id: 'del-2',
    op: 'delete',
    rowKey: rowKeys[1],
    rowIndex: 1,
    keys: { id: 2 },
    values: {},
  });

  const patched = applyOptimisticCommitToResult(initialResult, columns, rowKeys, staged, {
    id: 'int',
    email: 'text',
    age: 'int',
  });
  assert.equal(patched?.rows?.length, 1);
  assert.deepEqual(patched?.rows?.[0], [1, 'new@example.com', 25]);
  assert.equal(patched?.row_count, 1);

  const inserted = mergeStagedInsertEdit([{ id: 'ins-1', op: 'insert', values: {} }], {
    mutationId: 'ins-1',
    colName: 'email',
    value: 'draft@example.com',
  });
  assert.equal(inserted[0]?.values.email, 'draft@example.com');
});
