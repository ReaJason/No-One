import type React from 'react';
import { useEffect, useMemo, useRef, useState } from 'react';

import { type AppError, api, classifyError } from '@/api';
import {
  isSameRemotePath,
  normalizeRemotePath,
  remotePathKey,
  splitBreadcrumbs,
} from '@/components/file-manager/pathUtils';
import { pushToast } from '@/components/ui/toast';
import { getDirCache, listCachedDirs, saveDirCache, type CachedDirListing } from '@/lib/fsCache';
import type { TranslateFn } from '@/lib/i18n';
import type { LocaleMode } from '@/lib/locale';
import type { CachedFSFileEntry, FsListResponse, SiteFilesPreferences } from '@/types';
import {
  buildCompactBreadcrumbs,
  computeNextSortOrder,
  filterAndOrderEntries,
  mergeCachedDirListings,
  sortCachedEntries,
  toggleEntrySelection,
} from './controllerHelpers';

const DELETED_CACHE_PREFIX = 'noone-fscache-deleted-v1:';

function loadDeletedPathTombstones(siteId: string): Record<string, number> {
  if (!siteId || typeof localStorage === 'undefined') return {};
  try {
    const raw = localStorage.getItem(DELETED_CACHE_PREFIX + siteId);
    if (!raw) return {};
    const parsed = JSON.parse(raw) as Record<string, number>;
    return parsed && typeof parsed === 'object' ? parsed : {};
  } catch {
    return {};
  }
}

function recordDeletedPathTombstones(siteId: string, paths: readonly string[]): void {
  if (!siteId || paths.length === 0 || typeof localStorage === 'undefined') return;
  try {
    const map = loadDeletedPathTombstones(siteId);
    const now = Date.now();
    for (const p of paths) {
      const key = remotePathKey(p);
      if (key) map[key] = now;
    }
    const entries = Object.entries(map);
    if (entries.length > 200) {
      entries.sort((a, b) => b[1] - a[1]);
      localStorage.setItem(
        DELETED_CACHE_PREFIX + siteId,
        JSON.stringify(Object.fromEntries(entries.slice(0, 200)))
      );
      return;
    }
    localStorage.setItem(DELETED_CACHE_PREFIX + siteId, JSON.stringify(map));
  } catch {
    // ignore storage errors
  }
}

function filterTombstonedCachedFiles(
  siteId: string,
  files: readonly CachedFSFileEntry[]
): CachedFSFileEntry[] {
  const tombstones = loadDeletedPathTombstones(siteId);
  if (Object.keys(tombstones).length === 0) return [...files];
  return files.filter((file) => {
    const deletedAt = tombstones[remotePathKey(file.resolved_path)];
    if (!deletedAt) return true;
    const cachedMs = file.cached_at ? Date.parse(file.cached_at) : Number.NaN;
    if (!Number.isFinite(cachedMs)) return false;
    return cachedMs > deletedAt;
  });
}

export interface UseFileManagerNavigationParams {
  siteId: string;
  readyForFiles: boolean;
  offlineCachedMode: boolean;
  initialPathTarget?: { path: string; nonce: number } | null;
  prefs: SiteFilesPreferences | undefined;
  defaultPath?: string;
  initialPath?: string;
  onUpdatePreferencesRef: React.RefObject<((patch: SiteFilesPreferences) => void) | undefined>;
  onPathChangeRef: React.RefObject<((resolvedPath: string) => void) | undefined>;
  busy: boolean;
  setBusy: React.Dispatch<React.SetStateAction<boolean>>;
  onResetSessionRef: React.RefObject<() => void>;
  locale: LocaleMode;
  t: TranslateFn;
}

export function useFileManagerNavigation({
  siteId,
  readyForFiles,
  offlineCachedMode,
  initialPathTarget,
  prefs,
  defaultPath,
  initialPath,
  onUpdatePreferencesRef,
  onPathChangeRef,
  busy,
  setBusy,
  onResetSessionRef,
  locale,
  t,
}: UseFileManagerNavigationParams) {
  const [pathInput, setPathInputState] = useState('');
  const [listing, setListing] = useState<FsListResponse | null>(null);
  const [cachedAt, setCachedAt] = useState<string | null>(null);
  const [serverCachedDirs, setServerCachedDirs] = useState<CachedDirListing[]>([]);
  const [cachedFiles, setCachedFiles] = useState<CachedFSFileEntry[]>([]);
  const [cacheLoading, setCacheLoading] = useState(offlineCachedMode);
  const [resolvedPathAliases, setResolvedPathAliases] = useState<Record<string, string>>({});
  const [autoInitResolvedPath, setAutoInitResolvedPath] = useState('');

  const [page, setPage] = useState(1);
  const [pageSize, setPageSizeState] = useState(() => prefs?.page_size ?? 50);
  const [sortBy, setSortByState] = useState<'name' | 'size' | 'mtime'>(
    () => prefs?.sort_by ?? 'name'
  );
  const [order, setOrderState] = useState<'asc' | 'desc'>(() => prefs?.order ?? 'asc');
  const [entryFilter, setEntryFilter] = useState('');
  const [selectedPaths, setSelectedPaths] = useState<Set<string>>(() => new Set());

  const [refreshingDir, setRefreshingDir] = useState(false);
  const [dirError, setDirError] = useState<AppError | null>(null);
  const [listErrorRaw, setListErrorRaw] = useState<unknown>(null);
  const [listErrorPath, setListErrorPath] = useState<string | null>(null);
  const [isCacheMiss, setIsCacheMiss] = useState(false);
  const [retryingList, setRetryingList] = useState(false);
  const [treeErrorRaw, setTreeErrorRaw] = useState<unknown>(null);

  const dirAbortRef = useRef<AbortController | null>(null);
  const lastConsumedTargetNonceRef = useRef<number | null>(null);
  const dirRevisionRef = useRef(0);
  const silentDirSeqRef = useRef(0);
  const foregroundDirSeqRef = useRef(0);
  const dirtyPathRef = useRef(false);
  const listingRef = useRef<FsListResponse | null>(null);
  listingRef.current = listing;

  useEffect(() => {
    if (prefs?.sort_by !== undefined) setSortByState(prefs.sort_by);
  }, [prefs?.sort_by]);
  useEffect(() => {
    if (prefs?.order !== undefined) setOrderState(prefs.order);
  }, [prefs?.order]);
  useEffect(() => {
    if (prefs?.page_size !== undefined) setPageSizeState(prefs.page_size);
  }, [prefs?.page_size]);

  function setSortBy(next: 'name' | 'size' | 'mtime') {
    setSortByState(next);
    onUpdatePreferencesRef.current?.({ sort_by: next });
  }

  function setOrder(next: 'asc' | 'desc') {
    setOrderState(next);
    onUpdatePreferencesRef.current?.({ order: next });
  }

  function setPageSize(next: number) {
    setPageSizeState(next);
    onUpdatePreferencesRef.current?.({ page_size: next });
  }

  function setPathInput(val: string) {
    dirtyPathRef.current = true;
    setPathInputState(val);
  }

  const listError = useMemo(
    () => (listErrorRaw ? classifyError(listErrorRaw, locale) : null),
    [listErrorRaw, locale]
  );
  const treeError = useMemo(
    () => (treeErrorRaw ? classifyError(treeErrorRaw, locale) : null),
    [treeErrorRaw, locale]
  );

  const cachedDirs = useMemo(() => {
    if (!offlineCachedMode) return [];
    return mergeCachedDirListings(serverCachedDirs, listCachedDirs(siteId));
  }, [offlineCachedMode, serverCachedDirs, siteId]);

  const cachedDirsRef = useRef<CachedDirListing[]>(cachedDirs);
  cachedDirsRef.current = cachedDirs;

  const cachedFilePathKeys = useMemo(() => {
    const set = new Set<string>();
    for (const f of cachedFiles) {
      set.add(remotePathKey(f.resolved_path));
    }
    return set;
  }, [cachedFiles]);

  function findCachedDir(targetPath?: string): CachedDirListing | null {
    const dirs = cachedDirsRef.current;
    if (targetPath) {
      const key = remotePathKey(targetPath);
      const exact = dirs.find((d) => remotePathKey(d.path) === key);
      if (exact) return exact;
      return getDirCache(siteId, targetPath) ?? null;
    }
    if (dirs.length > 0) return dirs[0];
    return getDirCache(siteId, undefined);
  }

  function applyCachedListing(
    hit: CachedDirListing,
    targetSort: 'name' | 'size' | 'mtime',
    targetOrder: 'asc' | 'desc'
  ) {
    const sortedEntries = sortCachedEntries(hit.listing.entries || [], targetSort, targetOrder);
    const nextListing: FsListResponse = { ...hit.listing, entries: sortedEntries };
    setListing(nextListing);
    setPathInputState(nextListing.resolved_path);
    onPathChangeRef.current?.(nextListing.resolved_path);
    setCachedAt(hit.cachedAt);
    setPage(nextListing.page);
    setSelectedPaths(new Set());
    setDirError(null);
    setListErrorRaw(null);
    setListErrorPath(null);
    setIsCacheMiss(false);
    setTreeErrorRaw(null);
  }

  async function loadDir(
    targetPath = pathInput,
    targetPage = page,
    targetPageSize = pageSize,
    targetSort = sortBy,
    targetOrder = order,
    isAutoInit = false,
    silent = false
  ) {
    if (!readyForFiles) return;
    if (offlineCachedMode) {
      const primaryHit = findCachedDir(targetPath || undefined);
      const hit = primaryHit || (isAutoInit && targetPath ? findCachedDir(undefined) : null);
      if (hit) {
        applyCachedListing(hit, targetSort, targetOrder);
      } else {
        setIsCacheMiss(true);
        setListErrorRaw(null);
        setListErrorPath(targetPath || null);
        setDirError(null);
        setTreeErrorRaw(null);
        if (listingRef.current) {
          pushToast(t('fm.toast_cache_miss'), 'info');
        }
      }
      return;
    }

    if (!isAutoInit && !silent) dirtyPathRef.current = false;
    const revision = silent ? dirRevisionRef.current : ++dirRevisionRef.current;
    const silentSeq = silent ? ++silentDirSeqRef.current : 0;
    const fgSeq = silent ? 0 : ++foregroundDirSeqRef.current;
    let ctrl: AbortController | null = null;
    if (!silent) {
      dirAbortRef.current?.abort();
      ctrl = new AbortController();
      dirAbortRef.current = ctrl;
      setBusy(true);
      setRefreshingDir(true);
    }
    try {
      const res = await api.fileList(
        siteId,
        {
          path: targetPath,
          page: targetPage,
          page_size: targetPageSize,
          sort: targetSort,
          order: targetOrder,
        },
        ctrl?.signal
      );
      if (
        ctrl?.signal.aborted ||
        revision !== dirRevisionRef.current ||
        (silent && silentSeq !== silentDirSeqRef.current) ||
        latestRef.current.offlineCachedMode
      ) {
        return;
      }
      setListing(res);
      setDirError(null);
      setListErrorRaw(null);
      setListErrorPath(null);
      setIsCacheMiss(false);
      setTreeErrorRaw(null);
      setCachedAt(null);
      if (!silent) {
        setSelectedPaths(new Set());
      }
      saveDirCache(siteId, res);
      const normalizedResolved = normalizeRemotePath(res.resolved_path);
      const requestedPath = targetPath.trim();
      if (requestedPath && !isSameRemotePath(requestedPath, normalizedResolved)) {
        const aliasKey = remotePathKey(requestedPath);
        setResolvedPathAliases((prev) =>
          prev[aliasKey] === normalizedResolved ? prev : { ...prev, [aliasKey]: normalizedResolved }
        );
      }
      if (isAutoInit) {
        setAutoInitResolvedPath(normalizedResolved);
      }
      onPathChangeRef.current?.(res.resolved_path);
      if ((!isAutoInit && !silent) || !dirtyPathRef.current) {
        setPathInputState(res.resolved_path);
      }
      setPage(res.page);
    } catch (err) {
      if (
        ctrl?.signal.aborted ||
        (err instanceof DOMException && err.name === 'AbortError') ||
        revision !== dirRevisionRef.current ||
        (silent && silentSeq !== silentDirSeqRef.current) ||
        latestRef.current.offlineCachedMode
      ) {
        return;
      }
      if (!silent) {
        const classified = classifyError(err, locale);
        const failedPath = targetPath || listingRef.current?.resolved_path || pathInput || null;
        setIsCacheMiss(false);
        setListErrorRaw(err);
        setListErrorPath(failedPath);
        if (classified.category === 'permission_denied') {
          setListing(null);
          setDirError(null);
          if (targetPath) {
            setPathInputState(targetPath);
          }
        } else {
          setDirError(listingRef.current ? classified : null);
          if (!listingRef.current) {
            setTreeErrorRaw(err);
          }
        }
      }
    } finally {
      if (!silent && fgSeq === foregroundDirSeqRef.current) {
        dirRevisionRef.current++;
        setBusy(false);
        setRefreshingDir(false);
      }
    }
  }

  async function handleRetryList() {
    setRetryingList(true);
    try {
      await loadDir(listErrorPath || listingRef.current?.resolved_path || pathInput, page);
    } finally {
      setRetryingList(false);
    }
  }

  function toggleHeaderSort(field: 'name' | 'size' | 'mtime') {
    if (busy) return;
    const nextOrder = computeNextSortOrder(sortBy, order, field);
    setSortByState(field);
    setOrderState(nextOrder);
    onUpdatePreferencesRef.current?.({ sort_by: field, order: nextOrder });
    void loadDir(listing?.resolved_path || pathInput, 1, pageSize, field, nextOrder);
  }

  const latestRef = useRef({
    loadDir,
    pageSize,
    sortBy,
    order,
    initialPathTarget,
    optionsDefaultPath: defaultPath,
    optionsInitialPath: initialPath,
    readyForFiles,
    offlineCachedMode,
  });
  latestRef.current = {
    loadDir,
    pageSize,
    sortBy,
    order,
    initialPathTarget,
    optionsDefaultPath: defaultPath,
    optionsInitialPath: initialPath,
    readyForFiles,
    offlineCachedMode,
  };

  useEffect(() => {
    dirRevisionRef.current++;
    silentDirSeqRef.current++;
    foregroundDirSeqRef.current++;
    setBusy(false);
    setRefreshingDir(false);
    setListing(null);
    setResolvedPathAliases({});
    setAutoInitResolvedPath('');
    setDirError(null);
    setListErrorRaw(null);
    setListErrorPath(null);
    setIsCacheMiss(false);
    setTreeErrorRaw(null);
    setPathInputState('');
    setEntryFilter('');
    setSelectedPaths(new Set());
    dirtyPathRef.current = false;
    setPage(1);
    onResetSessionRef.current();
    if (!readyForFiles) {
      setCacheLoading(false);
      return;
    }

    const cur = latestRef.current;
    const explicitTarget = cur.initialPathTarget?.path?.trim() || '';
    if (explicitTarget && cur.initialPathTarget) {
      lastConsumedTargetNonceRef.current = cur.initialPathTarget.nonce;
    }
    const rememberedPath = cur.optionsInitialPath?.trim() || '';
    const defaultWorkDir = cur.offlineCachedMode ? '' : cur.optionsDefaultPath?.trim() || '';
    const startPath = explicitTarget || rememberedPath || defaultWorkDir;
    const isAutoInit = !explicitTarget && !rememberedPath;
    if (startPath) {
      setPathInputState(startPath);
    }

    if (offlineCachedMode) {
      let cancelled = false;
      setCacheLoading(true);
      void Promise.all([
        api.listCachedFileDirs(siteId).catch(() => ({ dirs: [] })),
        api.listCachedFiles(siteId).catch(() => ({ files: [] })),
      ]).then(([dirsRes, filesRes]) => {
        if (cancelled) return;
        const mappedDirs: CachedDirListing[] = (dirsRes.dirs || []).map((d) => ({
          path: d.resolved_path,
          cachedAt: d.cached_at,
          listing: d.listing,
        }));
        setServerCachedDirs(mappedDirs);
        setCachedFiles(filterTombstonedCachedFiles(siteId, filesRes.files || []));
        cachedDirsRef.current = mergeCachedDirListings(mappedDirs, listCachedDirs(siteId));
        setCacheLoading(false);
        const latest = latestRef.current;
        void latest.loadDir(startPath, 1, latest.pageSize, latest.sortBy, latest.order, isAutoInit);
      });
      return () => {
        cancelled = true;
      };
    }

    setCacheLoading(false);
    void cur.loadDir(startPath, 1, cur.pageSize, cur.sortBy, cur.order, isAutoInit);
    return () => {
      dirAbortRef.current?.abort();
      dirAbortRef.current = null;
    };
  }, [siteId, readyForFiles, offlineCachedMode, onResetSessionRef, setBusy]);

  useEffect(() => {
    const defaultWorkDir = defaultPath?.trim();
    if (!defaultWorkDir || !autoInitResolvedPath) return;
    if (isSameRemotePath(defaultWorkDir, autoInitResolvedPath)) return;
    const aliasKey = remotePathKey(defaultWorkDir);
    setResolvedPathAliases((prev) =>
      prev[aliasKey] ? prev : { ...prev, [aliasKey]: autoInitResolvedPath }
    );
  }, [defaultPath, autoInitResolvedPath]);

  useEffect(() => {
    const cur = latestRef.current;
    if (
      !cur.initialPathTarget?.path ||
      !cur.readyForFiles ||
      lastConsumedTargetNonceRef.current === cur.initialPathTarget.nonce
    ) {
      return;
    }
    lastConsumedTargetNonceRef.current = cur.initialPathTarget.nonce;
    setPathInputState(cur.initialPathTarget.path);
    void cur.loadDir(cur.initialPathTarget.path, 1, cur.pageSize, cur.sortBy, cur.order, false);
  }, [initialPathTarget?.nonce]);

  const breadcrumbs = useMemo(
    () => splitBreadcrumbs(listing?.resolved_path),
    [listing?.resolved_path]
  );

  const compactBreadcrumbs = useMemo(() => buildCompactBreadcrumbs(breadcrumbs), [breadcrumbs]);

  const displayedEntries = useMemo(
    () => filterAndOrderEntries(listing?.entries || [], entryFilter),
    [listing?.entries, entryFilter]
  );

  const selectedEntries = useMemo(
    () => (listing?.entries || []).filter((e) => selectedPaths.has(e.path)),
    [listing?.entries, selectedPaths]
  );

  const allVisibleSelected =
    displayedEntries.length > 0 && displayedEntries.every((e) => selectedPaths.has(e.path));
  const someVisibleSelected =
    !allVisibleSelected && displayedEntries.some((e) => selectedPaths.has(e.path));

  function toggleSelectAllVisible(checked: boolean) {
    setSelectedPaths(checked ? new Set(displayedEntries.map((e) => e.path)) : new Set());
  }

  function toggleSelectEntry(entryPath: string, checked: boolean) {
    setSelectedPaths((prev) => toggleEntrySelection(prev, entryPath, checked));
  }

  function markPathsDeleted(paths: readonly string[]) {
    if (paths.length === 0) return;
    recordDeletedPathTombstones(siteId, paths);
    const deletedKeys = new Set(paths.map((p) => remotePathKey(p)));
    setCachedFiles((prev) => prev.filter((f) => !deletedKeys.has(remotePathKey(f.resolved_path))));
  }

  return {
    listing,
    listingRef,
    resolvedPathAliases,
    autoInitResolvedPath,
    pathInput,
    setPathInput,
    page,
    pageSize,
    setPageSize,
    sortBy,
    setSortBy,
    order,
    setOrder,
    entryFilter,
    setEntryFilter,
    cachedAt,
    cachedDirs,
    cachedFiles,
    cachedFilePathKeys,
    cacheLoading,
    refreshingDir,
    dirError,
    setDirError,
    listError,
    listErrorRaw,
    listErrorPath,
    isCacheMiss,
    retryingList,
    handleRetryList,
    treeError,
    treeErrorRaw,
    compactBreadcrumbs,
    displayedEntries,
    selectedPaths,
    setSelectedPaths,
    selectedEntries,
    allVisibleSelected,
    someVisibleSelected,
    toggleSelectAllVisible,
    toggleSelectEntry,
    toggleHeaderSort,
    loadDir,
    markPathsDeleted,
  };
}
