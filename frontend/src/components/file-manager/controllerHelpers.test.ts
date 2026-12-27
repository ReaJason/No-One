import assert from 'node:assert/strict';
import test from 'node:test';

import type { CachedDirListing } from '../../lib/fsCache.ts';
import type { FsEntry } from '../../types.ts';
import {
  DEFAULT_TREE_WIDTH,
  MAX_TREE_WIDTH,
  MIN_TREE_WIDTH,
  buildCompactBreadcrumbs,
  buildDefaultArchiveName,
  buildNonCollidingCopyName,
  clampTreeWidth,
  computeNextSortOrder,
  filterAndOrderEntries,
  formatCollisionPreview,
  mergeCachedDirListings,
  remainingClipboardAfterMove,
  sortCachedEntries,
  toggleEntrySelection,
} from './controllerHelpers.ts';

function makeEntry(overrides: Partial<FsEntry> & { name: string; path: string }): FsEntry {
  return {
    type: 'file',
    size: 10,
    mtime: 1000,
    readable: true,
    writable: true,
    ...overrides,
  };
}

test('clampTreeWidth clamps to [MIN_TREE_WIDTH, MAX_TREE_WIDTH] and handles non-finite inputs', () => {
  assert.equal(clampTreeWidth(50), MIN_TREE_WIDTH);
  assert.equal(clampTreeWidth(999), MAX_TREE_WIDTH);
  assert.equal(clampTreeWidth(240.6), 241);
  assert.equal(clampTreeWidth(Number.NaN), DEFAULT_TREE_WIDTH);
});

test('buildNonCollidingCopyName avoids collisions for files, directories, and Windows case-insensitivity', () => {
  const used = new Set(['report.txt', 'report_copy.txt', 'report_copy_2.txt']);
  assert.equal(buildNonCollidingCopyName('report.txt', false, used, false), 'report_copy_3.txt');

  const dirUsed = new Set(['logs.v1', 'logs.v1_copy']);
  assert.equal(buildNonCollidingCopyName('logs.v1', true, dirUsed, false), 'logs.v1_copy_2');

  const winUsed = new Set(['readme.md', 'readme_copy.md']);
  assert.equal(buildNonCollidingCopyName('README.md', false, winUsed, true), 'README_copy_2.md');
});

test('buildCompactBreadcrumbs preserves short paths and collapses deep paths', () => {
  const short = [
    { label: '/', path: '/' },
    { label: 'var', path: '/var' },
    { label: 'log', path: '/var/log' },
  ];
  assert.deepEqual(buildCompactBreadcrumbs(short), [
    { label: '/', path: '/', collapsed: false },
    { label: 'var', path: '/var', collapsed: false },
    { label: 'log', path: '/var/log', collapsed: false },
  ]);

  const deep = [
    { label: '/', path: '/' },
    { label: 'a', path: '/a' },
    { label: 'b', path: '/a/b' },
    { label: 'c', path: '/a/b/c' },
    { label: 'd', path: '/a/b/c/d' },
    { label: 'e', path: '/a/b/c/d/e' },
  ];
  assert.deepEqual(buildCompactBreadcrumbs(deep), [
    { label: '/', path: '/', collapsed: false },
    { label: '…', path: '/a/b', collapsed: true },
    { label: 'c', path: '/a/b/c', collapsed: false },
    { label: 'd', path: '/a/b/c/d', collapsed: false },
    { label: 'e', path: '/a/b/c/d/e', collapsed: false },
  ]);
});

test('filterAndOrderEntries places directories first and applies case-insensitive filter', () => {
  const entries: FsEntry[] = [
    makeEntry({ name: 'zeta.log', path: '/zeta.log', type: 'file' }),
    makeEntry({ name: 'Alpha', path: '/Alpha', type: 'dir' }),
    makeEntry({ name: 'alpha.txt', path: '/alpha.txt', type: 'file' }),
  ];
  assert.deepEqual(
    filterAndOrderEntries(entries, '').map((e) => e.name),
    ['Alpha', 'zeta.log', 'alpha.txt']
  );
  assert.deepEqual(
    filterAndOrderEntries(entries, '  ALP ').map((e) => e.name),
    ['Alpha', 'alpha.txt']
  );
});

test('sortCachedEntries sorts by name, size, and mtime in both directions', () => {
  const entries: FsEntry[] = [
    makeEntry({ name: 'b.txt', path: '/b.txt', size: 200, mtime: 300 }),
    makeEntry({ name: 'a.txt', path: '/a.txt', size: 500, mtime: 100 }),
    makeEntry({ name: 'c.txt', path: '/c.txt', size: 50, mtime: 200 }),
  ];
  assert.deepEqual(
    sortCachedEntries(entries, 'size', 'asc').map((e) => e.name),
    ['c.txt', 'b.txt', 'a.txt']
  );
  assert.deepEqual(
    sortCachedEntries(entries, 'mtime', 'desc').map((e) => e.name),
    ['b.txt', 'c.txt', 'a.txt']
  );
});

test('computeNextSortOrder toggles active column and resets new column to asc', () => {
  assert.equal(computeNextSortOrder('name', 'asc', 'name'), 'desc');
  assert.equal(computeNextSortOrder('name', 'desc', 'name'), 'asc');
  assert.equal(computeNextSortOrder('name', 'desc', 'size'), 'asc');
});

test('toggleEntrySelection returns a new Set without mutating previous selection', () => {
  const initial = new Set(['/a']);
  const added = toggleEntrySelection(initial, '/b', true);
  assert.deepEqual([...initial], ['/a']);
  assert.deepEqual([...added].sort(), ['/a', '/b']);
  const removed = toggleEntrySelection(added, '/a', false);
  assert.deepEqual([...removed], ['/b']);
});

test('mergeCachedDirListings prefers newer timestamp per normalized path and sorts newest first', () => {
  const makeCache = (path: string, cachedAt: string): CachedDirListing => ({
    path,
    cachedAt,
    listing: {
      resolved_path: path,
      parent_path: '/',
      entries: [],
      page: 1,
      page_size: 50,
      total: 0,
      has_more: false,
    },
  });
  const merged = mergeCachedDirListings(
    [makeCache('/var/www', '2026-01-02T00:00:00Z'), makeCache('/etc', '2026-01-01T00:00:00Z')],
    [makeCache('/var/www/', '2026-01-03T00:00:00Z'), makeCache('/tmp', '2026-01-02T12:00:00Z')]
  );
  assert.deepEqual(
    merged.map((m) => [m.path, m.cachedAt]),
    [
      ['/var/www/', '2026-01-03T00:00:00Z'],
      ['/tmp', '2026-01-02T12:00:00Z'],
      ['/etc', '2026-01-01T00:00:00Z'],
    ]
  );
});

test('buildDefaultArchiveName, formatCollisionPreview, and remainingClipboardAfterMove handle edge cases', () => {
  const a = makeEntry({ name: 'bundle.zip', path: '/bundle.zip' });
  const b = makeEntry({ name: 'logs/', path: '/logs', type: 'dir' });
  assert.equal(buildDefaultArchiveName([a]), 'bundle.zip.archive.zip');
  assert.equal(buildDefaultArchiveName([b]), 'logs.zip');
  assert.equal(buildDefaultArchiveName([a, b]), 'archive.zip');

  assert.equal(formatCollisionPreview(['a', 'b', 'c', 'd']), 'a, b, c, d');
  assert.equal(formatCollisionPreview(['a', 'b', 'c', 'd', 'e']), 'a, b, c, d ...');

  const moveClip = { mode: 'move' as const, items: [a, b] };
  assert.deepEqual(remainingClipboardAfterMove(moveClip, new Set(['/bundle.zip'])), {
    mode: 'move',
    items: [b],
  });
  assert.equal(remainingClipboardAfterMove(moveClip, new Set(['/bundle.zip', '/logs'])), null);
  const copyClip = { mode: 'copy' as const, items: [a] };
  assert.equal(remainingClipboardAfterMove(copyClip, new Set(['/bundle.zip'])), copyClip);
});
