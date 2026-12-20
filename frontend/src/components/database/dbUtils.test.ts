import assert from 'node:assert/strict';
import test from 'node:test';

import {
  buildMutationPreviewSql,
  buildTableBrowseSql,
  detectImageMimeFromBase64,
  discoverTargetDbEndpoints,
  findStatementAtCursor,
  formatRowsAsInsertSQL,
  formatRowsAsJSON,
  formatRowsAsTSV,
  parseConnectionString,
  splitSqlStatements,
  tokenizeSql,
} from './dbUtils.ts';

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
  assert.equal(oracleService?.java?.oracle_address_mode, 'service');

  const oracleSid = parseConnectionString('jdbc:oracle:thin:@10.1.1.2:1521:XE');
  assert.equal(oracleSid?.engine, 'oracle');
  assert.equal(oracleSid?.database, 'XE');
  assert.equal(oracleSid?.java?.oracle_address_mode, 'sid');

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
