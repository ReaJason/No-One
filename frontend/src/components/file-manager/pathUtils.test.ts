import assert from 'node:assert/strict';
import test from 'node:test';

import {
  fmtSize,
  getPathAncestors,
  getPathBaseName,
  getRootPath,
  isWindowsPath,
  joinRemotePath,
  normalizeRemotePath,
  splitBreadcrumbs,
} from './pathUtils.ts';

test('normalizes POSIX and Windows paths, roots, ancestors, and breadcrumbs', () => {
  assert.equal(isWindowsPath('C:\\inetpub\\wwwroot'), true);
  assert.equal(isWindowsPath('d:/apps'), true);
  assert.equal(isWindowsPath('/var/www'), false);

  assert.equal(normalizeRemotePath('  /var//www/html/ '), '/var/www/html');
  assert.equal(normalizeRemotePath('///'), '/');
  assert.equal(normalizeRemotePath('c:/inetpub//wwwroot/'), 'C:\\inetpub\\wwwroot');
  assert.equal(normalizeRemotePath('c:'), 'C:\\');

  assert.equal(getRootPath('/var/www/html'), '/');
  assert.equal(getRootPath('d:\\srv\\app'), 'D:\\');

  assert.equal(getPathBaseName('/var/www/html'), 'html');
  assert.equal(getPathBaseName('/'), '/');
  assert.equal(getPathBaseName('C:\\inetpub\\wwwroot'), 'wwwroot');
  assert.equal(getPathBaseName('C:\\'), 'C:\\');

  assert.deepEqual(getPathAncestors('/var/www/html'), ['/', '/var', '/var/www', '/var/www/html']);
  assert.deepEqual(getPathAncestors('C:\\inetpub\\wwwroot'), [
    'C:\\',
    'C:\\inetpub',
    'C:\\inetpub\\wwwroot',
  ]);
  assert.deepEqual(splitBreadcrumbs('C:\\inetpub\\wwwroot'), [
    { label: 'C:\\', path: 'C:\\' },
    { label: 'inetpub', path: 'C:\\inetpub' },
    { label: 'wwwroot', path: 'C:\\inetpub\\wwwroot' },
  ]);
});

test('joinRemotePath preserves absolute inputs and formats sizes', () => {
  assert.equal(joinRemotePath('/var/www/', 'index.php'), '/var/www/index.php');
  assert.equal(joinRemotePath('/var/www', '/etc/hosts'), '/etc/hosts');
  assert.equal(joinRemotePath('C:\\inetpub\\', 'web.config'), 'C:\\inetpub\\web.config');
  assert.equal(joinRemotePath('C:\\inetpub', 'D:\\logs\\app.log'), 'D:\\logs\\app.log');

  assert.equal(fmtSize(0, true), '-');
  assert.equal(fmtSize(512, false), '512 B');
  assert.equal(fmtSize(2048, false), '2.0 KiB');
  assert.equal(fmtSize(2 * 1024 * 1024, false), '2.00 MiB');
});
