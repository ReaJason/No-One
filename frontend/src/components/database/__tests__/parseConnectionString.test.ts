import assert from 'node:assert/strict';
import test from 'node:test';

import { parseConnectionString } from '../dbUtils.ts';

test('parseConnectionString parses H2, HSQLDB, and Derby JDBC URLs as generic with url_override and driver_class', () => {
  const h2Mem = parseConnectionString(
    'jdbc:h2:mem:testdb;DB_CLOSE_DELAY=-1;USER=sa;PASSWORD=PlainH2Pass!'
  );
  assert.equal(h2Mem?.engine, 'generic');
  assert.equal(h2Mem?.database, 'testdb');
  assert.equal(h2Mem?.username, 'sa');
  assert.equal(h2Mem?.password, 'PlainH2Pass!');
  assert.equal(
    h2Mem?.url_override,
    'jdbc:h2:mem:testdb;DB_CLOSE_DELAY=-1;USER=sa;PASSWORD=PlainH2Pass!'
  );
  assert.equal(h2Mem?.java?.driver_class, 'org.h2.Driver');
  assert.equal(h2Mem?.properties?.DB_CLOSE_DELAY, '-1');

  const h2File = parseConnectionString('jdbc:h2:file:/var/data/app_h2;AUTO_SERVER=TRUE');
  assert.equal(h2File?.engine, 'generic');
  assert.equal(h2File?.path, '/var/data/app_h2');
  assert.equal(h2File?.url_override, 'jdbc:h2:file:/var/data/app_h2;AUTO_SERVER=TRUE');
  assert.equal(h2File?.java?.driver_class, 'org.h2.Driver');
  assert.equal(h2File?.properties?.AUTO_SERVER, 'TRUE');

  const h2Tcp = parseConnectionString('jdbc:h2:tcp://10.0.0.5:9092/~/demo;USER=admin;PASSWORD=pw');
  assert.equal(h2Tcp?.engine, 'generic');
  assert.equal(h2Tcp?.host, '10.0.0.5');
  assert.equal(h2Tcp?.port, 9092);
  assert.equal(h2Tcp?.database, '~/demo');
  assert.equal(h2Tcp?.username, 'admin');
  assert.equal(h2Tcp?.password, 'pw');
  assert.equal(h2Tcp?.java?.driver_class, 'org.h2.Driver');

  const hsqldbMem = parseConnectionString('jdbc:hsqldb:mem:auditdb;user=SA;password=hsqlSecret');
  assert.equal(hsqldbMem?.engine, 'generic');
  assert.equal(hsqldbMem?.database, 'auditdb');
  assert.equal(hsqldbMem?.username, 'SA');
  assert.equal(hsqldbMem?.password, 'hsqlSecret');
  assert.equal(hsqldbMem?.url_override, 'jdbc:hsqldb:mem:auditdb;user=SA;password=hsqlSecret');
  assert.equal(hsqldbMem?.java?.driver_class, 'org.hsqldb.jdbc.JDBCDriver');

  const hsqldbNet = parseConnectionString('jdbc:hsqldb:hsql://10.2.0.8:9001/xdb');
  assert.equal(hsqldbNet?.engine, 'generic');
  assert.equal(hsqldbNet?.host, '10.2.0.8');
  assert.equal(hsqldbNet?.port, 9001);
  assert.equal(hsqldbNet?.database, 'xdb');
  assert.equal(hsqldbNet?.java?.driver_class, 'org.hsqldb.jdbc.JDBCDriver');

  const derbyEmbedded = parseConnectionString(
    'jdbc:derby:/opt/app/derbydb;create=true;user=app;password=derbyPw'
  );
  assert.equal(derbyEmbedded?.engine, 'generic');
  assert.equal(derbyEmbedded?.path, '/opt/app/derbydb');
  assert.equal(derbyEmbedded?.username, 'app');
  assert.equal(derbyEmbedded?.password, 'derbyPw');
  assert.equal(
    derbyEmbedded?.url_override,
    'jdbc:derby:/opt/app/derbydb;create=true;user=app;password=derbyPw'
  );
  assert.equal(derbyEmbedded?.java?.driver_class, 'org.apache.derby.jdbc.EmbeddedDriver');
  assert.equal(derbyEmbedded?.properties?.create, 'true');

  const derbyMem = parseConnectionString('jdbc:derby:memory:unitdb;create=true');
  assert.equal(derbyMem?.engine, 'generic');
  assert.equal(derbyMem?.database, 'unitdb');
  assert.equal(derbyMem?.java?.driver_class, 'org.apache.derby.jdbc.EmbeddedDriver');

  const derbyClient = parseConnectionString('jdbc:derby://127.0.0.1:1527/sample;user=u;password=p');
  assert.equal(derbyClient?.engine, 'generic');
  assert.equal(derbyClient?.host, '127.0.0.1');
  assert.equal(derbyClient?.port, 1527);
  assert.equal(derbyClient?.database, 'sample');
  assert.equal(derbyClient?.java?.driver_class, 'org.apache.derby.jdbc.ClientDriver');
});

test('parseConnectionString parses DM, Kingbase, openGauss, and GaussDB JDBC URLs with driver_class and url_override', () => {
  const dmUrl = 'jdbc:dm://10.10.0.8:5236/PROD?schema=SYSDBA&user=dmuser&password=DmPass!123';
  const dm = parseConnectionString(dmUrl);
  assert.equal(dm?.engine, 'dm');
  assert.equal(dm?.host, '10.10.0.8');
  assert.equal(dm?.port, 5236);
  assert.equal(dm?.database, 'PROD');
  assert.equal(dm?.schema, 'SYSDBA');
  assert.equal(dm?.username, 'dmuser');
  assert.equal(dm?.password, 'DmPass!123');
  assert.equal(dm?.url_override, dmUrl);
  assert.equal(dm?.java?.driver_class, 'dm.jdbc.driver.DmDriver');

  const kb8Url =
    'jdbc:kingbase8://10.10.0.9:54321/appdb?currentSchema=public&user=sys&password=kpw';
  const kb8 = parseConnectionString(kb8Url);
  assert.equal(kb8?.engine, 'kingbase');
  assert.equal(kb8?.host, '10.10.0.9');
  assert.equal(kb8?.port, 54321);
  assert.equal(kb8?.database, 'appdb');
  assert.equal(kb8?.schema, 'public');
  assert.equal(kb8?.username, 'sys');
  assert.equal(kb8?.password, 'kpw');
  assert.equal(kb8?.url_override, kb8Url);
  assert.equal(kb8?.java?.driver_class, 'com.kingbase8.Driver');

  const kbUrl = 'jdbc:kingbase://10.10.0.10:54321/legacy';
  const kb = parseConnectionString(kbUrl);
  assert.equal(kb?.engine, 'kingbase');
  assert.equal(kb?.url_override, kbUrl);
  assert.equal(kb?.java?.driver_class, 'com.kingbase8.Driver');

  const ogUrl = 'jdbc:opengauss://10.10.0.11:26000/finance?user=og&password=ogSecret';
  const og = parseConnectionString(ogUrl);
  assert.equal(og?.engine, 'opengauss');
  assert.equal(og?.host, '10.10.0.11');
  assert.equal(og?.port, 26000);
  assert.equal(og?.database, 'finance');
  assert.equal(og?.username, 'og');
  assert.equal(og?.password, 'ogSecret');
  assert.equal(og?.url_override, ogUrl);
  assert.equal(og?.java?.driver_class, 'org.opengauss.Driver');

  const gaussHaUrl =
    'jdbc:gaussdb://10.10.0.12:8000,10.10.0.13:8000/core?user=gdb&password=GaussPass99';
  const gauss = parseConnectionString(gaussHaUrl);
  assert.equal(gauss?.engine, 'gaussdb');
  assert.equal(gauss?.host, '10.10.0.12');
  assert.equal(gauss?.port, 8000);
  assert.equal(gauss?.database, 'core');
  assert.equal(gauss?.username, 'gdb');
  assert.equal(gauss?.password, 'GaussPass99');
  assert.equal(gauss?.url_override, gaussHaUrl);
  assert.equal(gauss?.java?.driver_class, 'com.huawei.gaussdb.jdbc.Driver');
});
