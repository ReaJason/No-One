import type { FsListResponse } from '@/types';

const STORAGE_PREFIX = 'noone-fscache-v1:';
const MAX_CACHED_DIRS = 15;

export interface CachedDirListing {
  path: string;
  cachedAt: string;
  listing: FsListResponse;
}

interface SiteDirCache {
  lastPath: string;
  dirs: Record<string, CachedDirListing>;
}

function loadSiteCache(siteId: string): SiteDirCache {
  try {
    const raw = localStorage.getItem(STORAGE_PREFIX + siteId);
    if (!raw) return { lastPath: '', dirs: {} };
    const parsed = JSON.parse(raw) as SiteDirCache;
    if (!parsed || typeof parsed !== 'object' || typeof parsed.dirs !== 'object') {
      return { lastPath: '', dirs: {} };
    }
    return parsed;
  } catch {
    return { lastPath: '', dirs: {} };
  }
}

function persistSiteCache(siteId: string, cache: SiteDirCache): void {
  try {
    localStorage.setItem(STORAGE_PREFIX + siteId, JSON.stringify(cache));
  } catch {
    // ignore quota or private mode errors
  }
}

/**
 * Stores directory listing metadata ONLY (names, types, sizes, mtimes — never file contents).
 */
export function saveDirCache(siteId: string, listing: FsListResponse): void {
  if (!siteId || !listing?.resolved_path) return;
  const cache = loadSiteCache(siteId);
  const key = listing.resolved_path;
  cache.lastPath = key;
  cache.dirs[key] = {
    path: key,
    cachedAt: new Date().toISOString(),
    listing,
  };
  const keys = Object.keys(cache.dirs);
  if (keys.length > MAX_CACHED_DIRS) {
    const sorted = keys.sort((a, b) =>
      (cache.dirs[a]?.cachedAt || '').localeCompare(cache.dirs[b]?.cachedAt || '')
    );
    for (const stale of sorted.slice(0, keys.length - MAX_CACHED_DIRS)) {
      delete cache.dirs[stale];
    }
  }
  persistSiteCache(siteId, cache);
}

export function getDirCache(siteId: string, dirPath?: string): CachedDirListing | null {
  const cache = loadSiteCache(siteId);
  const target = dirPath || cache.lastPath;
  if (target && cache.dirs[target]) {
    return cache.dirs[target];
  }
  const all = Object.values(cache.dirs);
  if (all.length === 0) return null;
  all.sort((a, b) => b.cachedAt.localeCompare(a.cachedAt));
  return all[0];
}

export function listCachedDirs(siteId: string): CachedDirListing[] {
  const cache = loadSiteCache(siteId);
  return Object.values(cache.dirs).sort((a, b) => b.cachedAt.localeCompare(a.cachedAt));
}

export function clearSiteDirCache(siteId: string): void {
  try {
    localStorage.removeItem(STORAGE_PREFIX + siteId);
  } catch {
    // ignore
  }
}
