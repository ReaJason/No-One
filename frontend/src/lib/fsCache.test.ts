import assert from 'node:assert/strict';
import test from 'node:test';

import type { FsListResponse } from '../types.ts';
import { clearSiteDirCache, getDirCache, listCachedDirs, saveDirCache } from './fsCache.ts';

function installMemoryLocalStorage() {
  const map = new Map<string, string>();
  const storage = {
    getItem: (k: string) => map.get(k) ?? null,
    setItem: (k: string, v: string) => {
      map.set(k, v);
    },
    removeItem: (k: string) => {
      map.delete(k);
    },
    clear: () => {
      map.clear();
    },
    get length() {
      return map.size;
    },
    key: (i: number) => Array.from(map.keys())[i] ?? null,
  };
  Object.defineProperty(globalThis, 'localStorage', {
    value: storage,
    configurable: true,
    writable: true,
  });
  return storage;
}

function makeListing(resolved_path: string): FsListResponse {
  return {
    resolved_path,
    parent_path: '/',
    total: 0,
    page: 1,
    page_size: 50,
    has_more: false,
    entries: [],
  };
}

test('fsCache saves, retrieves, evicts past 15-directory cap, and clears cleanly', () => {
  installMemoryLocalStorage();
  const siteId = 'site-cache-test';

  // Insert 18 directories with strictly increasing timestamps
  const origNow = Date.prototype.toISOString;
  let tick = 1700000000000;
  Date.prototype.toISOString = function () {
    return new Date(tick).toISOString.call(new Date(tick));
  };
  try {
    // Use real Date instances with stepping via direct save order
    Date.prototype.toISOString = origNow;
    for (let i = 1; i <= 18; i++) {
      saveDirCache(siteId, makeListing(`/dir/${String(i).padStart(2, '0')}`));
    }
  } finally {
    Date.prototype.toISOString = origNow;
  }

  const dirs = listCachedDirs(siteId);
  assert.equal(dirs.length, 15);

  const last = getDirCache(siteId);
  assert.ok(last);
  assert.equal(last.path, '/dir/18');

  clearSiteDirCache(siteId);
  assert.equal(listCachedDirs(siteId).length, 0);
  assert.equal(getDirCache(siteId), null);
});
