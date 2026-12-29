import assert from 'node:assert/strict';
import test from 'node:test';

import {
  computeSitesPagination,
  DEFAULT_SITE_PAGE_SIZE,
  loadStoredSitePageSize,
  normalizeSitePageSize,
  saveStoredSitePageSize,
  SITE_PAGE_SIZE_STORAGE_KEY,
} from './sitesPagination.ts';

function createMemoryStorage(): Pick<Storage, 'getItem' | 'setItem'> {
  const data = new Map<string, string>();
  return {
    getItem(key: string) {
      return data.has(key) ? (data.get(key) ?? null) : null;
    },
    setItem(key: string, value: string) {
      data.set(key, value);
    },
  };
}

test('computeSitesPagination slices multi-page datasets accurately', () => {
  const items = Array.from({ length: 79 }, (_, idx) => idx + 1);

  const page1 = computeSitesPagination(items, 1, 20);
  assert.equal(page1.currentPage, 1);
  assert.equal(page1.totalPages, 4);
  assert.equal(page1.totalItems, 79);
  assert.equal(page1.pagedItems.length, 20);
  assert.equal(page1.pagedItems[0], 1);
  assert.equal(page1.pagedItems[19], 20);

  const page4 = computeSitesPagination(items, 4, 20);
  assert.equal(page4.currentPage, 4);
  assert.equal(page4.totalPages, 4);
  assert.equal(page4.pagedItems.length, 19);
  assert.equal(page4.pagedItems[0], 61);
  assert.equal(page4.pagedItems[18], 79);
});

test('computeSitesPagination clamps out-of-range pages after list shrinkage or invalid input', () => {
  const shrunk = Array.from({ length: 40 }, (_, idx) => idx + 1);

  const clampedHigh = computeSitesPagination(shrunk, 4, 20);
  assert.equal(clampedHigh.currentPage, 2);
  assert.equal(clampedHigh.totalPages, 2);
  assert.equal(clampedHigh.pagedItems.length, 20);
  assert.equal(clampedHigh.pagedItems[0], 21);

  const clampedLow = computeSitesPagination(shrunk, 0, 20);
  assert.equal(clampedLow.currentPage, 1);
  assert.equal(clampedLow.pagedItems[0], 1);

  const clampedNeg = computeSitesPagination(shrunk, -5, 20);
  assert.equal(clampedNeg.currentPage, 1);
  assert.equal(clampedNeg.pagedItems[0], 1);
});

test('computeSitesPagination handles empty lists cleanly', () => {
  const empty = computeSitesPagination([], 3, 20);
  assert.equal(empty.currentPage, 1);
  assert.equal(empty.totalPages, 1);
  assert.equal(empty.totalItems, 0);
  assert.deepEqual(empty.pagedItems, []);
});

test('normalizeSitePageSize and storage helpers validate and persist page size options', () => {
  assert.equal(normalizeSitePageSize(50, DEFAULT_SITE_PAGE_SIZE), 50);
  assert.equal(normalizeSitePageSize('100', DEFAULT_SITE_PAGE_SIZE), 100);
  assert.equal(normalizeSitePageSize('200', DEFAULT_SITE_PAGE_SIZE), 200);
  assert.equal(normalizeSitePageSize('35', DEFAULT_SITE_PAGE_SIZE), 20);
  assert.equal(normalizeSitePageSize(null, DEFAULT_SITE_PAGE_SIZE), 20);
  assert.equal(normalizeSitePageSize(Number.NaN, DEFAULT_SITE_PAGE_SIZE), 20);

  const storage = createMemoryStorage();
  assert.equal(
    loadStoredSitePageSize(storage, SITE_PAGE_SIZE_STORAGE_KEY, DEFAULT_SITE_PAGE_SIZE),
    20
  );

  saveStoredSitePageSize(storage, SITE_PAGE_SIZE_STORAGE_KEY, 50);
  assert.equal(
    loadStoredSitePageSize(storage, SITE_PAGE_SIZE_STORAGE_KEY, DEFAULT_SITE_PAGE_SIZE),
    50
  );

  storage.setItem(SITE_PAGE_SIZE_STORAGE_KEY, '999');
  assert.equal(
    loadStoredSitePageSize(storage, SITE_PAGE_SIZE_STORAGE_KEY, DEFAULT_SITE_PAGE_SIZE),
    20
  );

  assert.equal(
    loadStoredSitePageSize(null, SITE_PAGE_SIZE_STORAGE_KEY, DEFAULT_SITE_PAGE_SIZE),
    20
  );
});
