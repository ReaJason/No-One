import assert from 'node:assert/strict';
import test from 'node:test';

import {
  appendDirSeparator,
  fmtSize,
  getParentRemotePath,
  getPathAncestors,
  getPathBaseName,
  getRemoteBaseName,
  getRootPath,
  hasParentTraversalSegment,
  isAbsoluteRemotePath,
  isPathOutsideDirectory,
  isSameRemotePath,
  isWindowsPath,
  joinRemotePath,
  normalizeRemotePath,
  normalizeRemotePathPreview,
  orderEntriesDirectoriesFirst,
  remotePathKey,
  splitBreadcrumbs,
} from './pathUtils.ts';

test('normalizes POSIX and Windows paths, roots, ancestors, and breadcrumbs', () => {
  assert.equal(isWindowsPath('C:\\inetpub\\wwwroot'), true);
  assert.equal(isWindowsPath('d:/apps'), true);
  assert.equal(isWindowsPath('/var/www'), false);

  assert.equal(normalizeRemotePath('  /var//www/html/ '), '/var/www/html');
  assert.equal(normalizeRemotePath('/usr/local/tomcat/.'), '/usr/local/tomcat');
  assert.equal(normalizeRemotePath('/usr/local/tomcat/bin/..'), '/usr/local/tomcat');
  assert.equal(normalizeRemotePath('///'), '/');
  assert.equal(normalizeRemotePath('c:/inetpub//wwwroot/'), 'C:\\inetpub\\wwwroot');
  assert.equal(normalizeRemotePath('c:/inetpub/wwwroot/.'), 'C:\\inetpub\\wwwroot');
  assert.equal(normalizeRemotePath('c:'), 'C:\\');

  assert.equal(remotePathKey('C:/Inetpub/WWWRoot/'), 'c:\\inetpub\\wwwroot');
  assert.equal(remotePathKey('/Var/App/.'), '/Var/App');
  assert.equal(isSameRemotePath('c:/inetpub/wwwroot/', 'C:\\Inetpub\\WWWRoot'), true);
  assert.equal(isSameRemotePath('/usr/local/tomcat/.', '/usr/local/tomcat/'), true);
  assert.equal(isSameRemotePath('/Var/App', '/var/app'), false);
  assert.equal(isSameRemotePath('', '/'), false);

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

test('computes cross-platform remote basenames, parent directories, and directory separators', () => {
  assert.equal(getRemoteBaseName('/var/www/report.txt'), 'report.txt');
  assert.equal(getRemoteBaseName('C:\\inetpub\\wwwroot\\web.config'), 'web.config');
  assert.equal(getRemoteBaseName('C:\\'), 'download.bin');
  assert.equal(getRemoteBaseName('/'), 'download.bin');
  assert.equal(getRemoteBaseName('..'), 'download.bin');

  assert.equal(getParentRemotePath('/var/www/index.php'), '/var/www');
  assert.equal(getParentRemotePath('/index.php'), '/');
  assert.equal(getParentRemotePath('/'), '/');
  assert.equal(getParentRemotePath('C:\\inetpub\\wwwroot\\web.config'), 'C:\\inetpub\\wwwroot');
  assert.equal(getParentRemotePath('C:\\boot.ini'), 'C:\\');
  assert.equal(getParentRemotePath('C:\\'), 'C:\\');

  assert.equal(appendDirSeparator('/var/www'), '/var/www/');
  assert.equal(appendDirSeparator('/var/www/'), '/var/www/');
  assert.equal(appendDirSeparator('/'), '/');
  assert.equal(appendDirSeparator('C:\\inetpub'), 'C:\\inetpub\\');
  assert.equal(appendDirSeparator('C:\\'), 'C:\\');
  assert.equal(appendDirSeparator(''), '');
});

test('orderEntriesDirectoriesFirst stably partitions directories before files and other entries', () => {
  const ordered = orderEntriesDirectoriesFirst([
    { name: 'README.md', type: 'file' },
    { name: 'z_dir', type: 'dir' },
    { name: 'link', type: 'symlink' },
    { name: 'a_dir', type: 'dir' },
    { name: 'app.ts', type: 'file' },
  ]);
  assert.deepEqual(
    ordered.map((e) => e.name),
    ['z_dir', 'a_dir', 'README.md', 'link', 'app.ts']
  );
});

test('detects parent traversal segments, previews normalized paths, and checks directory containment', () => {
  assert.equal(isAbsoluteRemotePath('/tmp/demo'), true);
  assert.equal(isAbsoluteRemotePath('C:\\temp\\demo'), true);
  assert.equal(isAbsoluteRemotePath('sub/demo'), false);

  assert.equal(hasParentTraversalSegment('../outside'), true);
  assert.equal(hasParentTraversalSegment('sub\\..\\escape'), true);
  assert.equal(hasParentTraversalSegment('..'), true);
  assert.equal(hasParentTraversalSegment('..hidden'), false);
  assert.equal(hasParentTraversalSegment('sub/file.txt'), false);

  assert.equal(
    normalizeRemotePathPreview('/var/www/app', 'nested/index.php'),
    '/var/www/app/nested/index.php'
  );
  assert.equal(normalizeRemotePathPreview('/var/www/app', '/tmp/test.txt'), '/tmp/test.txt');
  assert.equal(
    normalizeRemotePathPreview('C:\\inetpub\\wwwroot', 'sub/a.txt'),
    'C:\\inetpub\\wwwroot\\sub\\a.txt'
  );

  assert.equal(isPathOutsideDirectory('/var/www/app', '/var/www/app/sub/file.txt'), false);
  assert.equal(isPathOutsideDirectory('/var/www/app', '/var/www/app2/file.txt'), true);
  assert.equal(isPathOutsideDirectory('/var/www/app', '/tmp/test.txt'), true);
  assert.equal(
    isPathOutsideDirectory('C:\\inetpub\\wwwroot', 'C:\\inetpub\\wwwroot\\a.txt'),
    false
  );
  assert.equal(isPathOutsideDirectory('C:\\inetpub\\wwwroot', 'D:\\temp\\a.txt'), true);
});
