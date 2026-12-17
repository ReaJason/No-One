import assert from 'node:assert/strict';
import test from 'node:test';

import {
  buildQuickPathBookmarks,
  extractFileRoots,
  isQuickPathActive,
  resolveDefaultWorkingDir,
} from './quickPaths.ts';

const LABELS = {
  workingDirLabel: 'Working Dir',
  appRootLabel: 'App Root',
  tempDirLabel: 'Temp Dir',
  logDirLabel: (name: string) => `Log: ${name}`,
};

test('prioritizes working directory over identical app root and deduplicates normalized paths', () => {
  const bookmarks = buildQuickPathBookmarks(
    {
      app_root: '/srv/app/',
      working_dir: '/srv/app',
      temp_dir: '/tmp',
      known_log_dirs: ['/srv/app', '/var/log/nginx/'],
    },
    '/fallback/cwd',
    LABELS
  );

  assert.deepEqual(bookmarks, [
    { id: 'working_dir', label: 'Working Dir', path: '/srv/app' },
    { id: 'temp_dir', label: 'Temp Dir', path: '/tmp' },
    { id: 'log_1', label: 'Log: nginx', path: '/var/log/nginx/' },
  ]);
});

test('keeps distinct working dir first and app root second, and falls back to capability work_dir', () => {
  const withSnap = buildQuickPathBookmarks(
    {
      working_dir: '/usr/local/tomcat',
      app_root: '/usr/local/tomcat/webapps',
      temp_dir: '/tmp',
    },
    '/ignored',
    LABELS
  );
  assert.deepEqual(
    withSnap.map((item) => [item.id, item.path]),
    [
      ['working_dir', '/usr/local/tomcat'],
      ['app_root', '/usr/local/tomcat/webapps'],
      ['temp_dir', '/tmp'],
    ]
  );

  const withoutSnap = buildQuickPathBookmarks(null, 'C:/inetpub/wwwroot/', LABELS);
  assert.deepEqual(withoutSnap, [
    { id: 'working_dir', label: 'Working Dir', path: 'C:/inetpub/wwwroot/' },
  ]);
  assert.equal(resolveDefaultWorkingDir(null, 'C:/inetpub/wwwroot/'), 'C:/inetpub/wwwroot/');
});

test('deduplicates Windows paths case-insensitively and extracts Windows log folder names', () => {
  const bookmarks = buildQuickPathBookmarks(
    {
      working_dir: 'C:\\Inetpub\\WWWRoot',
      app_root: 'c:/inetpub/wwwroot/',
      known_log_dirs: ['C:\\inetpub\\logs\\LogFiles'],
    },
    null,
    LABELS
  );

  assert.deepEqual(bookmarks, [
    { id: 'working_dir', label: 'Working Dir', path: 'C:\\Inetpub\\WWWRoot' },
    { id: 'log_0', label: 'Log: LogFiles', path: 'C:\\inetpub\\logs\\LogFiles' },
  ]);
});

test('matches active quick path across dot segments, Windows casing, and symlink aliases', () => {
  assert.equal(isQuickPathActive('/usr/local/tomcat/.', '/usr/local/tomcat'), true);
  assert.equal(isQuickPathActive('c:/inetpub/wwwroot/', 'C:\\Inetpub\\WWWRoot'), true);
  assert.equal(
    isQuickPathActive('/private/var/folders/work', '/var/folders/work', {
      '/var/folders/work': '/private/var/folders/work',
    }),
    true
  );
  assert.equal(
    isQuickPathActive('/private/tmp', '/var/folders/work', {
      '/var/folders/work': '/private/var/folders/work',
    }),
    false
  );
});

test('extractFileRoots merges Windows file_roots, mounts, and path hints while collapsing Linux mounts to /', () => {
  assert.deepEqual(
    extractFileRoots(
      {
        path_separator: '\\',
        working_dir: 'C:\\Windows\\System32\\inetsrv',
        app_root: 'D:\\Flowportal',
        file_roots: ['e:/', 'c:\\'],
        mounts: [{ path: 'C:\\' }, { path: 'D:\\' }],
      },
      null
    ),
    ['C:\\', 'D:\\', 'E:\\']
  );

  assert.deepEqual(
    extractFileRoots(
      {
        path_separator: '\\',
        working_dir: 'C:\\Windows\\System32\\inetsrv',
        app_root: 'D:\\Flowportal',
      },
      null
    ),
    ['C:\\', 'D:\\']
  );

  assert.deepEqual(
    extractFileRoots(
      {
        path_separator: '/',
        working_dir: '/var/www/html',
        mounts: [{ path: '/' }, { path: '/app' }, { path: '/data' }],
      },
      null
    ),
    ['/']
  );

  assert.deepEqual(extractFileRoots(null, 'D:/apps/portal'), ['D:\\']);
  assert.deepEqual(extractFileRoots(null, null), []);
});
