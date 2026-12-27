import type React from 'react';
import { useEffect, useMemo, useRef, useState } from 'react';

import {
  ApiError,
  type AppError,
  MAX_ASYNC_UPLOAD_BYTES,
  api,
  classifyError,
  formatErrorHint,
} from '@/api';
import type { OverwriteConfirmState } from '@/components/file-manager/FileManagerDialogs';
import {
  fmtSize,
  getParentRemotePath,
  isSameRemotePath,
  isWindowsPath,
  joinRemotePath,
  normalizeRemotePath,
  orderEntriesDirectoriesFirst,
  remotePathKey,
  splitBreadcrumbs,
} from '@/components/file-manager/pathUtils';
import {
  formatPermissionOctal,
  hasKnownPermissionMode,
  localInputToUnixSeconds,
  unixSecondsToLocalInput,
} from '@/components/file-manager/fileAttributes';
import {
  BYTES_CHUNK_LIMIT_DEFAULT,
  LINES_CHUNK_LIMIT_DEFAULT,
  computeFirstChunkTarget,
  computeJumpChunkTarget,
  computeNextChunkTarget,
  computePrevChunkTarget,
  computeTailChunkTarget,
  resolveEffectiveReadMode,
  type FileReadMode,
  type ReadCursor,
} from '@/components/file-manager/viewerPagination';
import { pushToast } from '@/components/ui/toast';
import {
  useSiteTransferSelector,
  type SiteTransfersController,
  type UploadQueueItem,
} from '@/hooks/useSiteTransfers';
import { useTabActiveRef } from '@/hooks/useTabActive';
import { getDirCache, listCachedDirs, saveDirCache, type CachedDirListing } from '@/lib/fsCache';
import { useI18n } from '@/lib/i18n';
import type {
  CachedFSFileEntry,
  FsEntry,
  FsListResponse,
  FsReadResponse,
  Site,
  SiteFilesPreferences,
} from '@/types';

export const DEFAULT_TREE_WIDTH = 216;
export const MIN_TREE_WIDTH = 160;
export const MAX_TREE_WIDTH = 380;
const TREE_WIDTH_STORAGE_KEY = 'noone-fm-tree-width';

function loadInitialTreeWidth(): number {
  try {
    const raw = Number(localStorage.getItem(TREE_WIDTH_STORAGE_KEY));
    if (Number.isFinite(raw) && raw >= MIN_TREE_WIDTH && raw <= MAX_TREE_WIDTH) {
      return Math.round(raw);
    }
  } catch {
    // ignore storage errors
  }
  return DEFAULT_TREE_WIDTH;
}

export interface FsClipboardState {
  mode: 'copy' | 'move';
  items: FsEntry[];
}

function buildNonCollidingCopyName(
  entryName: string,
  isDir: boolean,
  usedNames: ReadonlySet<string>,
  caseInsensitive: boolean
): string {
  const hasName = (candidate: string) =>
    usedNames.has(caseInsensitive ? candidate.toLowerCase() : candidate);
  let stem = entryName;
  let ext = '';
  if (!isDir) {
    const dot = entryName.lastIndexOf('.');
    if (dot > 0) {
      stem = entryName.slice(0, dot);
      ext = entryName.slice(dot);
    }
  }
  const first = `${stem}_copy${ext}`;
  if (!hasName(first)) return first;
  for (let i = 2; i < 1000; i++) {
    const next = `${stem}_copy_${i}${ext}`;
    if (!hasName(next)) return next;
  }
  return `${stem}_copy_${Date.now()}${ext}`;
}

export function useFileManagerController(
  site: Site,
  offlineCachedMode: boolean,
  initialPathTarget?: { path: string; nonce: number } | null,
  options?: {
    preferences?: SiteFilesPreferences;
    onUpdatePreferences?: (patch: SiteFilesPreferences) => void;
    defaultPath?: string;
    initialPath?: string;
    onPathChange?: (resolvedPath: string) => void;
    onEditorDirtyChange?: (dirty: boolean, activeFilePath: string) => void;
    transfers?: SiteTransfersController;
  }
) {
  const isActiveRef = useTabActiveRef('files');
  const { t, locale } = useI18n();
  const [pathInput, setPathInput] = useState('');
  const [listing, setListing] = useState<FsListResponse | null>(null);
  const [cachedAt, setCachedAt] = useState<string | null>(null);
  const [serverCachedDirs, setServerCachedDirs] = useState<CachedDirListing[]>([]);
  const [cachedFiles, setCachedFiles] = useState<CachedFSFileEntry[]>([]);
  const [cacheLoading, setCacheLoading] = useState(offlineCachedMode);
  const [cachedFileChunks, setCachedFileChunks] = useState<CachedFSFileEntry[]>([]);
  const [activeCachedChunkId, setActiveCachedChunkId] = useState('');
  const [activeFileCachedAt, setActiveFileCachedAt] = useState<string | null>(null);
  const [resolvedPathAliases, setResolvedPathAliases] = useState<Record<string, string>>({});
  const [autoInitResolvedPath, setAutoInitResolvedPath] = useState('');
  const prefs = options?.preferences;
  const onUpdatePreferencesRef = useRef(options?.onUpdatePreferences);
  onUpdatePreferencesRef.current = options?.onUpdatePreferences;

  const [page, setPage] = useState(1);
  const [pageSize, setPageSizeState] = useState(() => prefs?.page_size ?? 50);
  const [sortBy, setSortByState] = useState<'name' | 'size' | 'mtime'>(
    () => prefs?.sort_by ?? 'name'
  );
  const [order, setOrderState] = useState<'asc' | 'desc'>(() => prefs?.order ?? 'asc');
  const [entryFilter, setEntryFilter] = useState('');

  const [treeOpen, setTreeOpenState] = useState(() => prefs?.tree_open ?? true);
  const [treeWidth, setTreeWidth] = useState<number>(loadInitialTreeWidth);
  const [resizingTree, setResizingTree] = useState(false);
  const [viewerMaximized, setViewerMaximized] = useState(false);

  const [selectedPaths, setSelectedPaths] = useState<Set<string>>(() => new Set());
  const [batchDeleteModal, setBatchDeleteModal] = useState(false);
  const [batchDeleteRecursive, setBatchDeleteRecursive] = useState(false);

  const [readMode, setReadMode] = useState<FileReadMode>(() => prefs?.read_mode ?? 'bytes');
  const [bytesChunkLimit, setBytesChunkLimit] = useState<number>(
    () => prefs?.bytes_chunk_limit ?? BYTES_CHUNK_LIMIT_DEFAULT
  );
  const [linesChunkLimit, setLinesChunkLimit] = useState<number>(
    () => prefs?.lines_chunk_limit ?? LINES_CHUNK_LIMIT_DEFAULT
  );

  useEffect(() => {
    if (prefs?.tree_open !== undefined) setTreeOpenState(prefs.tree_open);
  }, [prefs?.tree_open]);
  useEffect(() => {
    if (prefs?.sort_by !== undefined) setSortByState(prefs.sort_by);
  }, [prefs?.sort_by]);
  useEffect(() => {
    if (prefs?.order !== undefined) setOrderState(prefs.order);
  }, [prefs?.order]);
  useEffect(() => {
    if (prefs?.page_size !== undefined) setPageSizeState(prefs.page_size);
  }, [prefs?.page_size]);
  useEffect(() => {
    if (prefs?.read_mode !== undefined) setReadMode(prefs.read_mode);
  }, [prefs?.read_mode]);
  useEffect(() => {
    if (prefs?.bytes_chunk_limit !== undefined) setBytesChunkLimit(prefs.bytes_chunk_limit);
  }, [prefs?.bytes_chunk_limit]);
  useEffect(() => {
    if (prefs?.lines_chunk_limit !== undefined) setLinesChunkLimit(prefs.lines_chunk_limit);
  }, [prefs?.lines_chunk_limit]);

  function setTreeOpen(next: boolean | ((prev: boolean) => boolean)) {
    setTreeOpenState((prev) => {
      const resolved = typeof next === 'function' ? next(prev) : next;
      onUpdatePreferencesRef.current?.({ tree_open: resolved });
      return resolved;
    });
  }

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

  function setReadModePreference(next: FileReadMode) {
    setReadMode(next);
    onUpdatePreferencesRef.current?.({ read_mode: next });
  }
  const [prevChunkAnchors, setPrevChunkAnchors] = useState<number[]>([]);
  const [activeFile, setActiveFile] = useState<FsReadResponse | null>(null);
  const [editorText, setEditorText] = useState('');
  const [editing, setEditing] = useState(false);
  const [pendingDiscardAction, setPendingDiscardAction] = useState<(() => void) | null>(null);

  const [newFileModal, setNewFileModal] = useState(false);
  const [newFilePath, setNewFilePath] = useState('');
  const [newFileContent, setNewFileContent] = useState('');
  const [createParents, setCreateParents] = useState(true);

  const [mkdirModal, setMkdirModal] = useState(false);
  const [mkdirPath, setMkdirPath] = useState('');
  const [mkdirCreateParents, setMkdirCreateParents] = useState(true);

  const [renameTarget, setRenameTarget] = useState<FsEntry | null>(null);
  const [renameNewPath, setRenameNewPath] = useState('');
  const [renameOverwrite, setRenameOverwrite] = useState(false);

  const [copyTarget, setCopyTarget] = useState<FsEntry | null>(null);
  const [copyNewPath, setCopyNewPath] = useState('');
  const [copyOverwrite, setCopyOverwrite] = useState(false);
  const [copyCreateParents, setCopyCreateParents] = useState(true);
  const [copyRecursive, setCopyRecursive] = useState(true);
  const [copyError, setCopyError] = useState('');

  const [clipboard, setClipboard] = useState<FsClipboardState | null>(null);
  const [archiveInspectPath, setArchiveInspectPath] = useState<string | null>(null);

  const [attrTarget, setAttrTarget] = useState<FsEntry | null>(null);
  const [attrMode, setAttrMode] = useState('');
  const [attrMtime, setAttrMtime] = useState('');
  const [attrAtime, setAttrAtime] = useState('');
  const [attrError, setAttrError] = useState('');
  const attrTargetPathRef = useRef('');
  const attrEditedRef = useRef({ mode: false, atime: false });

  const [overwriteConfirm, setOverwriteConfirm] = useState<OverwriteConfirmState | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<FsEntry | null>(null);
  const [deleteRecursive, setDeleteRecursive] = useState(false);

  const [archiveTargets, setArchiveTargets] = useState<FsEntry[]>([]);
  const [archiveOutput, setArchiveOutput] = useState('');
  const [archiveLevel, setArchiveLevel] = useState(6);
  const [archivePassword, setArchivePassword] = useState('');
  const [archiveIncludeRoot, setArchiveIncludeRoot] = useState(true);
  const [archiveOverwrite, setArchiveOverwrite] = useState(false);
  const [archiveError, setArchiveError] = useState('');
  const [archiveFromBatch, setArchiveFromBatch] = useState(false);

  const uploadInputRef = useRef<HTMLInputElement | null>(null);
  const dirAbortRef = useRef<AbortController | null>(null);
  const lastConsumedTargetNonceRef = useRef<number | null>(null);
  const dirRevisionRef = useRef(0);
  const silentDirSeqRef = useRef(0);
  const foregroundDirSeqRef = useRef(0);
  const fileReadSeqRef = useRef(0);
  const dirtyPathRef = useRef(false);
  const listingRef = useRef<FsListResponse | null>(null);
  listingRef.current = listing;
  const onPathChangeRef = useRef(options?.onPathChange);
  const onEditorDirtyChangeRef = useRef(options?.onEditorDirtyChange);
  onPathChangeRef.current = options?.onPathChange;
  onEditorDirtyChangeRef.current = options?.onEditorDirtyChange;
  const [dragOver, setDragOver] = useState(false);
  const [transferSettingsOpen, setTransferSettingsOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [refreshingDir, setRefreshingDir] = useState(false);
  const [loadingFile, setLoadingFile] = useState(false);
  const [dirError, setDirError] = useState<AppError | null>(null);
  const [listErrorRaw, setListErrorRaw] = useState<unknown>(null);
  const [listErrorPath, setListErrorPath] = useState<string | null>(null);
  const [isCacheMiss, setIsCacheMiss] = useState(false);
  const [retryingList, setRetryingList] = useState(false);
  const [treeErrorRaw, setTreeErrorRaw] = useState<unknown>(null);
  const listError = useMemo(
    () => (listErrorRaw ? classifyError(listErrorRaw, locale) : null),
    [listErrorRaw, locale]
  );
  const treeError = useMemo(
    () => (treeErrorRaw ? classifyError(treeErrorRaw, locale) : null),
    [treeErrorRaw, locale]
  );
  const [inlineNoticeError, setInlineNoticeError] = useState('');
  const [viewerError, setViewerError] = useState('');
  const [mkdirError, setMkdirError] = useState('');
  const [renameError, setRenameError] = useState('');
  const [newFileError, setNewFileError] = useState('');
  const [deleteError, setDeleteError] = useState('');

  const archived = Boolean(site.archived_at);
  const readyForFiles = offlineCachedMode
    ? site.runtime !== 'asp'
    : !archived &&
      Boolean(site.endpoint) &&
      site.credential_bound &&
      site.status !== 'pending_deploy';

  const isEditorDirty =
    editing && activeFile !== null && editorText !== (activeFile.content_text || '');

  const cachedDirs = useMemo(() => {
    if (!offlineCachedMode) return [];
    const byKey = new Map<string, CachedDirListing>();
    for (const item of serverCachedDirs) {
      byKey.set(remotePathKey(item.path), item);
    }
    for (const localItem of listCachedDirs(site.id)) {
      const k = remotePathKey(localItem.path);
      const existing = byKey.get(k);
      if (!existing || localItem.cachedAt > existing.cachedAt) {
        byKey.set(k, localItem);
      }
    }
    return Array.from(byKey.values()).sort((a, b) => b.cachedAt.localeCompare(a.cachedAt));
  }, [offlineCachedMode, serverCachedDirs, site.id]);

  const cachedDirsRef = useRef<CachedDirListing[]>(cachedDirs);
  cachedDirsRef.current = cachedDirs;

  const cachedFilePathKeys = useMemo(() => {
    const set = new Set<string>();
    for (const f of cachedFiles) {
      set.add(remotePathKey(f.resolved_path));
    }
    return set;
  }, [cachedFiles]);

  useEffect(() => {
    onEditorDirtyChangeRef.current?.(isEditorDirty, activeFile?.resolved_path || '');
  }, [isEditorDirty, activeFile?.resolved_path]);

  useEffect(() => {
    return () => {
      onEditorDirtyChangeRef.current?.(false, '');
    };
  }, []);

  useEffect(() => {
    if (!isEditorDirty) return;
    const onBeforeUnload = (e: BeforeUnloadEvent) => {
      e.preventDefault();
      e.returnValue = '';
    };
    window.addEventListener('beforeunload', onBeforeUnload);
    return () => window.removeEventListener('beforeunload', onBeforeUnload);
  }, [isEditorDirty]);

  function guardUnsavedChanges(nextAction: () => void) {
    if (!isEditorDirty) {
      nextAction();
      return;
    }
    setPendingDiscardAction(() => nextAction);
  }

  function handleTreeResizePointerDown(e: React.PointerEvent<HTMLDivElement>) {
    if (e.button !== 0) return;
    e.preventDefault();
    const startX = e.clientX;
    const startWidth = treeWidth;
    setResizingTree(true);

    const onMove = (ev: PointerEvent) => {
      const next = Math.min(
        MAX_TREE_WIDTH,
        Math.max(MIN_TREE_WIDTH, startWidth + (ev.clientX - startX))
      );
      setTreeWidth(Math.round(next));
    };
    const onUp = (ev: PointerEvent) => {
      setResizingTree(false);
      const finalWidth = Math.round(
        Math.min(MAX_TREE_WIDTH, Math.max(MIN_TREE_WIDTH, startWidth + (ev.clientX - startX)))
      );
      try {
        localStorage.setItem(TREE_WIDTH_STORAGE_KEY, String(finalWidth));
      } catch {
        // ignore storage errors
      }
      window.removeEventListener('pointermove', onMove);
      window.removeEventListener('pointerup', onUp);
      window.removeEventListener('pointercancel', onUp);
    };

    window.addEventListener('pointermove', onMove);
    window.addEventListener('pointerup', onUp);
    window.addEventListener('pointercancel', onUp);
  }

  function setPersistedTreeWidth(nextWidth: number) {
    const clamped = Math.round(Math.min(MAX_TREE_WIDTH, Math.max(MIN_TREE_WIDTH, nextWidth)));
    setTreeWidth(clamped);
    try {
      localStorage.setItem(TREE_WIDTH_STORAGE_KEY, String(clamped));
    } catch {
      // ignore storage errors
    }
  }

  function resetTreeWidth() {
    setPersistedTreeWidth(DEFAULT_TREE_WIDTH);
  }

  function findCachedDir(targetPath?: string): CachedDirListing | null {
    const dirs = cachedDirsRef.current;
    if (targetPath) {
      const key = remotePathKey(targetPath);
      const exact = dirs.find((d) => remotePathKey(d.path) === key);
      if (exact) return exact;
      const localHit = getDirCache(site.id, targetPath);
      if (localHit) return localHit;
      return null;
    }
    if (dirs.length > 0) return dirs[0];
    return getDirCache(site.id, undefined);
  }

  function applyCachedListing(
    hit: CachedDirListing,
    targetSort: 'name' | 'size' | 'mtime',
    targetOrder: 'asc' | 'desc'
  ) {
    const sortedEntries = [...(hit.listing.entries || [])].sort((a, b) => {
      let cmp = 0;
      if (targetSort === 'size') {
        cmp = a.size - b.size;
      } else if (targetSort === 'mtime') {
        cmp = a.mtime - b.mtime;
      } else {
        cmp = a.name.localeCompare(b.name, undefined, { sensitivity: 'base' });
      }
      return targetOrder === 'desc' ? -cmp : cmp;
    });
    const nextListing: FsListResponse = { ...hit.listing, entries: sortedEntries };
    setListing(nextListing);
    setPathInput(nextListing.resolved_path);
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
        site.id,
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
      )
        return;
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
      saveDirCache(site.id, res);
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
        setPathInput(res.resolved_path);
      }
      setPage(res.page);
    } catch (err) {
      if (
        ctrl?.signal.aborted ||
        (err instanceof DOMException && err.name === 'AbortError') ||
        revision !== dirRevisionRef.current ||
        (silent && silentSeq !== silentDirSeqRef.current) ||
        latestRef.current.offlineCachedMode
      )
        return;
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
            setPathInput(targetPath);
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
        // Foreground settlement invalidates background responses based on the previous listing.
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

  function navigateDirGuarded(
    targetPath: string,
    targetPage = 1,
    targetPageSize = pageSize,
    targetSort = sortBy,
    targetOrder = order
  ) {
    guardUnsavedChanges(() => {
      if (editing) setEditing(false);
      void loadDir(targetPath, targetPage, targetPageSize, targetSort, targetOrder, false);
    });
  }

  function toggleHeaderSort(field: 'name' | 'size' | 'mtime') {
    if (busy) return;
    const nextOrder: 'asc' | 'desc' = sortBy === field ? (order === 'asc' ? 'desc' : 'asc') : 'asc';
    setSortByState(field);
    setOrderState(nextOrder);
    onUpdatePreferencesRef.current?.({ sort_by: field, order: nextOrder });
    void loadDir(listing?.resolved_path || pathInput, 1, pageSize, field, nextOrder);
  }

  const lastUploadCompletion = useSiteTransferSelector(
    options?.transfers,
    (state) => state.lastUploadCompletion
  );
  const latestRef = useRef({
    loadDir,
    handleSaveEdit,
    pageSize,
    sortBy,
    order,
    page,
    listingResolvedPath: listing?.resolved_path,
    initialPathTarget,
    optionsDefaultPath: options?.defaultPath,
    optionsInitialPath: options?.initialPath,
    readyForFiles,
    offlineCachedMode,
    lastUploadCompletion,
  });
  latestRef.current = {
    loadDir,
    handleSaveEdit,
    pageSize,
    sortBy,
    order,
    page,
    listingResolvedPath: listing?.resolved_path,
    initialPathTarget,
    optionsDefaultPath: options?.defaultPath,
    optionsInitialPath: options?.initialPath,
    readyForFiles,
    offlineCachedMode,
    lastUploadCompletion,
  };

  useEffect(() => {
    dirRevisionRef.current++;
    silentDirSeqRef.current++;
    foregroundDirSeqRef.current++;
    fileReadSeqRef.current++;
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
    setActiveFile(null);
    setCachedFileChunks([]);
    setActiveCachedChunkId('');
    setActiveFileCachedAt(null);
    setPrevChunkAnchors([]);
    setLoadingFile(false);
    setViewerMaximized(false);
    setEditing(false);
    setPathInput('');
    setEntryFilter('');
    setSelectedPaths(new Set());
    setClipboard(null);
    setArchiveInspectPath(null);
    dirtyPathRef.current = false;
    setPage(1);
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
      setPathInput(startPath);
    }

    if (offlineCachedMode) {
      let cancelled = false;
      setCacheLoading(true);
      void Promise.all([
        api.listCachedFileDirs(site.id).catch(() => ({ dirs: [] })),
        api.listCachedFiles(site.id).catch(() => ({ files: [] })),
      ]).then(([dirsRes, filesRes]) => {
        if (cancelled) return;
        const mappedDirs: CachedDirListing[] = (dirsRes.dirs || []).map((d) => ({
          path: d.resolved_path,
          cachedAt: d.cached_at,
          listing: d.listing,
        }));
        setServerCachedDirs(mappedDirs);
        setCachedFiles(filesRes.files || []);
        // Build merged lookup immediately before invoking loadDir so the initial load sees server data.
        const mergedMap = new Map<string, CachedDirListing>();
        for (const item of mappedDirs) {
          mergedMap.set(remotePathKey(item.path), item);
        }
        for (const localItem of listCachedDirs(site.id)) {
          const k = remotePathKey(localItem.path);
          const existing = mergedMap.get(k);
          if (!existing || localItem.cachedAt > existing.cachedAt) {
            mergedMap.set(k, localItem);
          }
        }
        cachedDirsRef.current = Array.from(mergedMap.values()).sort((a, b) =>
          b.cachedAt.localeCompare(a.cachedAt)
        );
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
  }, [site.id, readyForFiles, offlineCachedMode]);

  useEffect(() => {
    const defaultWorkDir = options?.defaultPath?.trim();
    if (!defaultWorkDir || !autoInitResolvedPath) return;
    if (isSameRemotePath(defaultWorkDir, autoInitResolvedPath)) return;
    const aliasKey = remotePathKey(defaultWorkDir);
    setResolvedPathAliases((prev) =>
      prev[aliasKey] ? prev : { ...prev, [aliasKey]: autoInitResolvedPath }
    );
  }, [options?.defaultPath, autoInitResolvedPath]);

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
    setPathInput(cur.initialPathTarget.path);
    void cur.loadDir(cur.initialPathTarget.path, 1, cur.pageSize, cur.sortBy, cur.order, false);
  }, [initialPathTarget?.nonce]);

  useEffect(() => {
    const cur = latestRef.current;
    if (!cur.lastUploadCompletion || cur.offlineCachedMode || !cur.listingResolvedPath) return;
    if (isSameRemotePath(cur.listingResolvedPath, cur.lastUploadCompletion.dir)) {
      void cur.loadDir(
        cur.listingResolvedPath,
        cur.page,
        cur.pageSize,
        cur.sortBy,
        cur.order,
        false,
        true
      );
    }
  }, [lastUploadCompletion?.nonce]);

  useEffect(() => {
    if (!editing) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (!isActiveRef.current) return;
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's') {
        e.preventDefault();
        void latestRef.current.handleSaveEdit();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [editing, isActiveRef]);

  function selectCachedFileChunk(chunkId: string) {
    const found = cachedFileChunks.find((item) => item.id === chunkId);
    if (!found || !found.response) return;
    setActiveCachedChunkId(found.id);
    setActiveFile(found.response);
    setActiveFileCachedAt(found.cached_at);
    setReadMode(found.mode === 'lines' && !found.response.is_binary ? 'lines' : 'bytes');
    setEditorText(found.response.content_text || '');
    setEditing(false);
  }

  async function readFileChunk(filePath: string, cursor: ReadCursor, nextAnchors: number[]) {
    if (offlineCachedMode) {
      const seq = ++fileReadSeqRef.current;
      setBusy(true);
      setLoadingFile(true);
      try {
        const res = await api.getCachedFileReads(site.id, filePath);
        if (seq !== fileReadSeqRef.current) return;
        const entries = (res.entries || []).filter((item) => Boolean(item.response));
        if (entries.length === 0) {
          pushToast(t('fm.cached_file_not_cached'), 'info');
          return;
        }
        const latestChunk = entries[0];
        setCachedFileChunks(entries);
        setActiveCachedChunkId(latestChunk.id);
        setActiveFile(latestChunk.response!);
        setActiveFileCachedAt(latestChunk.cached_at);
        setReadMode(
          latestChunk.mode === 'lines' && !latestChunk.response!.is_binary ? 'lines' : 'bytes'
        );
        setPrevChunkAnchors([]);
        setEditorText(latestChunk.response!.content_text || '');
        setEditing(false);
        setViewerError('');
      } catch (err) {
        if (seq !== fileReadSeqRef.current) return;
        setInlineNoticeError(formatErrorHint(err));
      } finally {
        if (seq === fileReadSeqRef.current) {
          setBusy(false);
          setLoadingFile(false);
        }
      }
      return;
    }
    const seq = ++fileReadSeqRef.current;
    setBusy(true);
    setLoadingFile(true);
    try {
      let res = await api.fileRead(site.id, {
        path: filePath,
        mode: cursor.mode,
        offset: cursor.mode === 'bytes' ? cursor.offset : 0,
        start_line: cursor.mode === 'lines' ? cursor.startLine : 1,
        limit: cursor.limit,
      });
      if (seq !== fileReadSeqRef.current) return;
      let effectiveCursorMode: FileReadMode = cursor.mode;
      let effectiveCursorLimit = cursor.limit;
      if (cursor.mode === 'lines' && res.is_binary) {
        effectiveCursorMode = 'bytes';
        effectiveCursorLimit = bytesChunkLimit;
        if (res.bytes_read !== bytesChunkLimit && (!res.eof || res.bytes_read > bytesChunkLimit)) {
          res = await api.fileRead(site.id, {
            path: filePath,
            mode: 'bytes',
            offset: 0,
            start_line: 1,
            limit: bytesChunkLimit,
          });
          if (seq !== fileReadSeqRef.current) return;
        }
      }
      const effectiveMode = resolveEffectiveReadMode(effectiveCursorMode, res.is_binary);
      setActiveFile(res);
      setReadMode(effectiveMode);
      if (effectiveMode === 'lines') {
        setLinesChunkLimit(effectiveCursorLimit);
      } else if (effectiveCursorMode === 'bytes') {
        setBytesChunkLimit(effectiveCursorLimit);
      }
      setPrevChunkAnchors(effectiveMode === cursor.mode ? nextAnchors : []);
      setEditorText(res.content_text || '');
      setEditing(false);
    } catch (err) {
      if (seq !== fileReadSeqRef.current) return;
      const hint = formatErrorHint(err);
      if (activeFile) {
        setViewerError(hint);
      } else {
        setInlineNoticeError(hint);
      }
    } finally {
      if (seq === fileReadSeqRef.current) {
        setBusy(false);
        setLoadingFile(false);
      }
    }
  }

  function closeViewer() {
    fileReadSeqRef.current++;
    setActiveFile(null);
    setCachedFileChunks([]);
    setActiveCachedChunkId('');
    setActiveFileCachedAt(null);
    setPrevChunkAnchors([]);
    setLoadingFile(false);
    setEditing(false);
    setViewerMaximized(false);
  }

  function openFileGuarded(
    filePath: string,
    mode: FileReadMode = readMode,
    offset = 0,
    startLine = 1
  ) {
    const limit = mode === 'lines' ? linesChunkLimit : bytesChunkLimit;
    guardUnsavedChanges(() => {
      void readFileChunk(filePath, { mode, offset, startLine, limit }, []);
    });
  }

  function handleLoadFirstChunk() {
    if (!activeFile || offlineCachedMode) return;
    const cursor = computeFirstChunkTarget(
      readMode,
      activeFile.is_binary,
      bytesChunkLimit,
      linesChunkLimit
    );
    guardUnsavedChanges(() => {
      void readFileChunk(activeFile.resolved_path, cursor, []);
    });
  }

  function handleLoadPrevChunk() {
    if (!activeFile || offlineCachedMode) return;
    const plan = computePrevChunkTarget(
      activeFile,
      readMode,
      bytesChunkLimit,
      linesChunkLimit,
      prevChunkAnchors
    );
    if (!plan) return;
    guardUnsavedChanges(() => {
      void readFileChunk(activeFile.resolved_path, plan.cursor, plan.nextAnchors);
    });
  }

  function handleLoadNextChunk() {
    if (!activeFile || offlineCachedMode) return;
    const plan = computeNextChunkTarget(
      activeFile,
      readMode,
      bytesChunkLimit,
      linesChunkLimit,
      prevChunkAnchors
    );
    if (!plan) return;
    guardUnsavedChanges(() => {
      void readFileChunk(activeFile.resolved_path, plan.cursor, plan.nextAnchors);
    });
  }

  function handleTailFile() {
    if (!activeFile || offlineCachedMode) return;
    const cursor = computeTailChunkTarget(activeFile.file_size, bytesChunkLimit);
    guardUnsavedChanges(() => {
      void readFileChunk(activeFile.resolved_path, cursor, []);
    });
  }

  function handleJumpChunk(rawInput: string): boolean {
    if (!activeFile || offlineCachedMode) return false;
    const cursor = computeJumpChunkTarget(
      activeFile,
      readMode,
      bytesChunkLimit,
      linesChunkLimit,
      rawInput
    );
    if (!cursor) {
      return false;
    }
    setViewerError('');
    guardUnsavedChanges(() => {
      void readFileChunk(activeFile.resolved_path, cursor, []);
    });
    return true;
  }

  function handleChangeChunkLimit(nextLimit: number) {
    if (!activeFile || offlineCachedMode || !Number.isFinite(nextLimit) || nextLimit < 1) return;
    const effectiveMode = resolveEffectiveReadMode(readMode, activeFile.is_binary);
    guardUnsavedChanges(() => {
      if (effectiveMode === 'lines') {
        setLinesChunkLimit(nextLimit);
        onUpdatePreferencesRef.current?.({ lines_chunk_limit: nextLimit });
        void readFileChunk(
          activeFile.resolved_path,
          { mode: 'lines', offset: 0, startLine: Math.max(1, activeFile.offset), limit: nextLimit },
          []
        );
        return;
      }
      setBytesChunkLimit(nextLimit);
      onUpdatePreferencesRef.current?.({ bytes_chunk_limit: nextLimit });
      void readFileChunk(
        activeFile.resolved_path,
        { mode: 'bytes', offset: Math.max(0, activeFile.offset), startLine: 1, limit: nextLimit },
        []
      );
    });
  }

  function handleBrowserDownload(entry: FsEntry) {
    if (offlineCachedMode) return;
    if (options?.transfers) {
      void options.transfers.enqueueDownload({
        remotePath: entry.path,
        destination: 'browser',
        saveAs: entry.name,
      });
      return;
    }
    void api
      .fileDownloadBrowser(site.id, entry.path)
      .then((res) => {
        if (res.status === 'saved') {
          pushToast(t('fm.toast_downloaded', { name: entry.name }), 'success');
        }
      })
      .catch((err) => pushToast(formatErrorHint(err), 'error'));
  }

  async function handleStartEdit() {
    if (!activeFile || offlineCachedMode) return;
    setViewerError('');
    if (activeFile.file_size > 512 * 1024) {
      setViewerError(t('fm.toast_edit_too_large'));
      return;
    }
    if (activeFile.offset !== 0 || !activeFile.eof || readMode !== 'bytes') {
      const seq = fileReadSeqRef.current;
      setBusy(true);
      try {
        const full = await api.fileRead(site.id, {
          path: activeFile.resolved_path,
          mode: 'bytes',
          offset: 0,
          limit: 512 * 1024,
        });
        if (seq !== fileReadSeqRef.current) return;
        if (full.is_binary) {
          setActiveFile(full);
          setViewerError(t('fm.toast_edit_binary'));
          return;
        }
        if (!full.eof) {
          setViewerError(t('fm.toast_edit_incomplete'));
          return;
        }
        setActiveFile(full);
        setReadMode('bytes');
        setPrevChunkAnchors([]);
        setEditorText(full.content_text || '');
        setEditing(true);
      } catch (err) {
        if (seq !== fileReadSeqRef.current) return;
        setViewerError(formatErrorHint(err));
      } finally {
        setBusy(false);
      }
      return;
    }
    setEditorText(activeFile.content_text || '');
    setEditing(true);
  }

  async function handleSaveEdit() {
    if (!activeFile || !activeFile.eof || activeFile.offset !== 0) {
      setViewerError(t('fm.toast_edit_partial'));
      return;
    }
    const seq = fileReadSeqRef.current;
    const targetPath = activeFile.resolved_path;
    setViewerError('');
    setBusy(true);
    try {
      const res = await api.fileWrite(site.id, {
        path: targetPath,
        content: editorText,
        create_parents: false,
        overwrite: true,
      });
      if (seq === fileReadSeqRef.current) {
        setEditing(false);
        await readFileChunk(
          targetPath,
          { mode: 'bytes', offset: 0, startLine: 1, limit: bytesChunkLimit },
          []
        );
      }
      await loadDir(listingRef.current?.resolved_path || pathInput, page);
      pushToast(
        t('fm.toast_saved_file', { path: res.resolved_path, bytes: res.bytes_written }),
        'success'
      );
    } catch (err) {
      const hint = formatErrorHint(err);
      if (seq === fileReadSeqRef.current) {
        setViewerError(hint);
      } else {
        pushToast(hint, 'error');
      }
    } finally {
      setBusy(false);
    }
  }

  async function commitWriteNewFile(fullPath: string, overwrite: boolean) {
    setBusy(true);
    setNewFileError('');
    try {
      const res = await api.fileWrite(site.id, {
        path: fullPath,
        content: newFileContent,
        create_parents: createParents,
        overwrite,
      });
      setNewFileModal(false);
      setNewFilePath('');
      setNewFileContent('');
      setNewFileError('');
      pushToast(
        t('fm.toast_created_file', { path: res.resolved_path, bytes: res.bytes_written }),
        'success'
      );
      await loadDir(listing?.resolved_path || pathInput, 1);
    } catch (err) {
      if (!overwrite && err instanceof ApiError && err.code === 'already_exists') {
        setOverwriteConfirm({
          title: t('fm.overwrite_file_title'),
          description: t('fm.overwrite_file_desc', { path: fullPath }),
          onConfirm: async () => {
            setOverwriteConfirm(null);
            await commitWriteNewFile(fullPath, true);
          },
        });
        return;
      }
      setNewFileError(formatErrorHint(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleCreateFile(e: React.FormEvent) {
    e.preventDefault();
    const fullPath = joinRemotePath(listing?.resolved_path || '', newFilePath);
    await commitWriteNewFile(fullPath, false);
  }

  async function handleMkdirSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (!mkdirPath.trim()) return;
    setBusy(true);
    setMkdirError('');
    try {
      const fullPath = joinRemotePath(listing?.resolved_path || '', mkdirPath);
      const res = await api.fileMkdir(site.id, fullPath, mkdirCreateParents);
      setMkdirModal(false);
      setMkdirPath('');
      setMkdirError('');
      pushToast(t('fm.toast_created_folder', { path: res.resolved_path }), 'success');
      await loadDir(listing?.resolved_path || pathInput, page);
    } catch (err) {
      setMkdirError(formatErrorHint(err));
    } finally {
      setBusy(false);
    }
  }

  function openRenameDialog(entry: FsEntry) {
    setRenameTarget(entry);
    setRenameNewPath(entry.path);
    setRenameOverwrite(false);
    setRenameError('');
  }

  function openCopyDialog(entry: FsEntry) {
    const dirPath = getParentRemotePath(entry.path);
    const caseInsensitive = isWindowsPath(dirPath);
    const used = new Set(
      (listing?.entries || []).map((e) => (caseInsensitive ? e.name.toLowerCase() : e.name))
    );
    const suggestedName = buildNonCollidingCopyName(
      entry.name,
      entry.type === 'dir',
      used,
      caseInsensitive
    );
    setCopyTarget(entry);
    setCopyNewPath(joinRemotePath(dirPath, suggestedName));
    setCopyOverwrite(false);
    setCopyCreateParents(true);
    setCopyRecursive(true);
    setCopyError('');
  }

  function closeCopyDialog() {
    setCopyTarget(null);
    setCopyError('');
  }

  async function handleCopySubmit(e: React.FormEvent) {
    e.preventDefault();
    if (!copyTarget || !copyNewPath.trim()) return;
    const destPath = joinRemotePath(listing?.resolved_path || '', copyNewPath);
    setBusy(true);
    setCopyError('');
    try {
      const res = await api.fileCopy(site.id, {
        path: copyTarget.path,
        new_path: destPath,
        overwrite: copyOverwrite,
        recursive: copyTarget.type === 'dir' ? copyRecursive : true,
        create_parents: copyCreateParents,
      });
      const srcPath = copyTarget.path;
      setCopyTarget(null);
      setCopyNewPath('');
      setCopyOverwrite(false);
      setCopyError('');
      pushToast(
        t('fm.toast_copied_item', {
          src: srcPath,
          dest: res.resolved_path,
          files: res.copied_files,
          size: fmtSize(res.bytes_copied, false),
        }),
        'success',
        4000
      );
      await loadDir(listing?.resolved_path || pathInput, page);
    } catch (err) {
      setCopyError(formatErrorHint(err));
    } finally {
      setBusy(false);
    }
  }

  function stageClipboard(mode: 'copy' | 'move', items: FsEntry[], fromBatch = false) {
    if (items.length === 0 || offlineCachedMode) return;
    setClipboard({ mode, items: [...items] });
    if (fromBatch) {
      setSelectedPaths(new Set());
    }
    pushToast(
      t(mode === 'copy' ? 'fm.clipboard_toast_staged_copy' : 'fm.clipboard_toast_staged_move', {
        count: items.length,
      }),
      'info'
    );
  }

  function clearClipboard() {
    setClipboard(null);
  }

  async function pasteClipboardHere(itemsOverride?: FsEntry[], overwrite = false) {
    if (!clipboard || offlineCachedMode) return;
    const destDir = listing?.resolved_path || pathInput;
    if (!destDir) return;
    const activeItems = itemsOverride ?? clipboard.items;
    if (activeItems.length === 0) return;

    const caseInsensitive = isWindowsPath(destDir);
    const usedNames = new Set(
      (listing?.entries || []).map((e) => (caseInsensitive ? e.name.toLowerCase() : e.name))
    );

    setBusy(true);
    let succeeded = 0;
    const conflicts: FsEntry[] = [];
    const failures: string[] = [];
    const completedPaths = new Set<string>();

    try {
      for (const item of activeItems) {
        let destName = item.name;
        const sameDir = isSameRemotePath(getParentRemotePath(item.path), destDir);
        if (clipboard.mode === 'copy' && sameDir) {
          destName = buildNonCollidingCopyName(
            item.name,
            item.type === 'dir',
            usedNames,
            caseInsensitive
          );
          usedNames.add(caseInsensitive ? destName.toLowerCase() : destName);
        }
        const destPath = joinRemotePath(destDir, destName);
        if (clipboard.mode === 'move' && isSameRemotePath(item.path, destPath)) {
          completedPaths.add(item.path);
          continue;
        }
        try {
          if (clipboard.mode === 'copy') {
            await api.fileCopy(site.id, {
              path: item.path,
              new_path: destPath,
              overwrite,
              recursive: true,
              create_parents: false,
            });
          } else {
            const res = await api.fileRename(site.id, item.path, destPath, overwrite);
            if (activeFile?.resolved_path === item.path) {
              setActiveFile((prev) =>
                prev ? { ...prev, resolved_path: res.resolved_path } : null
              );
            }
          }
          succeeded++;
          completedPaths.add(item.path);
        } catch (err) {
          if (!overwrite && err instanceof ApiError && err.code === 'already_exists') {
            conflicts.push(item);
          } else {
            failures.push(`${item.name}: ${formatErrorHint(err)}`);
          }
        }
      }

      if (clipboard.mode === 'move') {
        const remaining = clipboard.items.filter((it) => !completedPaths.has(it.path));
        setClipboard(remaining.length > 0 ? { mode: 'move', items: remaining } : null);
      }

      if (succeeded > 0) {
        pushToast(
          t(
            clipboard.mode === 'copy'
              ? 'fm.clipboard_toast_pasted_copy'
              : 'fm.clipboard_toast_pasted_move',
            { count: succeeded, dir: destDir }
          ),
          'success',
          4000
        );
        await loadDir(destDir, page);
      }
      if (failures.length > 0) {
        setInlineNoticeError(failures.join('\n'));
      }
      if (conflicts.length > 0) {
        const namesPreview = conflicts
          .slice(0, 4)
          .map((c) => c.name)
          .join(', ');
        const displayNames = `${namesPreview}${conflicts.length > 4 ? ' ...' : ''}`;
        setOverwriteConfirm({
          title: t('fm.clipboard_overwrite_title'),
          description: t('fm.clipboard_overwrite_desc', {
            names: displayNames,
            dir: destDir,
          }),
          onConfirm: async () => {
            setOverwriteConfirm(null);
            await pasteClipboardHere(conflicts, true);
          },
        });
      }
    } finally {
      setBusy(false);
    }
  }

  function openArchiveInspector(archivePath: string) {
    if (!archivePath || offlineCachedMode) return;
    setArchiveInspectPath(archivePath);
  }

  function closeArchiveInspector() {
    setArchiveInspectPath(null);
  }

  function openAttrDialog(entry: FsEntry) {
    setAttrTarget(entry);
    attrTargetPathRef.current = entry.path;
    attrEditedRef.current = { mode: false, atime: false };
    setAttrMode(hasKnownPermissionMode(entry.mode) ? formatPermissionOctal(entry.mode) : '');
    setAttrMtime(unixSecondsToLocalInput(entry.mtime));
    setAttrAtime(unixSecondsToLocalInput(entry.atime ?? entry.mtime));
    setAttrError('');
    if (entry.mode === undefined && !offlineCachedMode) {
      const targetPath = entry.path;
      const dirPath = listing?.resolved_path || pathInput;
      void api
        .fileList(site.id, {
          path: dirPath,
          page,
          page_size: pageSize,
          sort: sortBy,
          order,
          include_attributes: true,
        })
        .then((res) => {
          if (attrTargetPathRef.current !== targetPath) return;
          const fresh = res.entries.find((item) => item.path === targetPath);
          if (!fresh) return;
          setAttrTarget(fresh);
          if (!attrEditedRef.current.mode && hasKnownPermissionMode(fresh.mode)) {
            setAttrMode(formatPermissionOctal(fresh.mode));
          }
          if (!attrEditedRef.current.atime && typeof fresh.atime === 'number' && fresh.atime > 0) {
            setAttrAtime(unixSecondsToLocalInput(fresh.atime));
          }
        })
        .catch(() => {});
    }
  }

  function closeAttrDialog() {
    attrTargetPathRef.current = '';
    setAttrTarget(null);
    setAttrError('');
  }

  function handleAttrModeChange(value: string) {
    attrEditedRef.current.mode = true;
    setAttrMode(value);
  }

  function handleAttrAtimeChange(value: string) {
    attrEditedRef.current.atime = true;
    setAttrAtime(value);
  }

  async function handleAttrSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (!attrTarget) return;
    const trimmedMode = attrMode.trim();
    let modeNum: number | undefined;
    if (trimmedMode !== '') {
      const parsed = Number.parseInt(trimmedMode, 8);
      if (!/^[0-7]{1,4}$/.test(trimmedMode) || !Number.isFinite(parsed) || parsed > 0o7777) {
        setAttrError(t('fm.attr_invalid_mode'));
        return;
      }
      modeNum = parsed;
    }
    const mtimeNum = localInputToUnixSeconds(attrMtime);
    const atimeNum = localInputToUnixSeconds(attrAtime);
    if (mtimeNum === null || atimeNum === null) {
      setAttrError(t('fm.attr_invalid_time'));
      return;
    }
    setBusy(true);
    setAttrError('');
    try {
      const payload: { mode?: number; mtime?: number; atime?: number } = {
        mtime: mtimeNum,
        atime: atimeNum,
      };
      if (modeNum !== undefined) payload.mode = modeNum;
      const res = await api.fileSetAttributes(site.id, attrTarget.path, payload);
      attrTargetPathRef.current = '';
      setAttrTarget(null);
      pushToast(
        t('fm.attr_toast_success', {
          path: res.resolved_path,
          mode: hasKnownPermissionMode(res.mode) ? formatPermissionOctal(res.mode) : '-',
        }),
        'success'
      );
      await loadDir(listing?.resolved_path || pathInput, page);
    } catch (err) {
      setAttrError(formatErrorHint(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleRenameSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (!renameTarget || !renameNewPath.trim()) return;
    const destPath = joinRemotePath(listing?.resolved_path || '', renameNewPath);
    setBusy(true);
    setRenameError('');
    try {
      const res = await api.fileRename(site.id, renameTarget.path, destPath, renameOverwrite);
      const oldPath = renameTarget.path;
      setRenameTarget(null);
      setRenameNewPath('');
      setRenameOverwrite(false);
      setRenameError('');
      pushToast(t('fm.toast_renamed', { oldPath, newPath: res.resolved_path }), 'success');
      if (activeFile?.resolved_path === oldPath) {
        setActiveFile((prev) => (prev ? { ...prev, resolved_path: res.resolved_path } : null));
      }
      await loadDir(listing?.resolved_path || pathInput, page);
    } catch (err) {
      setRenameError(formatErrorHint(err));
    } finally {
      setBusy(false);
    }
  }

  function dispatchAsyncUploads(items: UploadQueueItem[]) {
    if (items.length === 0) return;
    if (!options?.transfers) {
      void (async () => {
        for (const item of items) {
          try {
            const res = await api.fileUpload(site.id, item.remotePath, item.file, true, undefined, {
              overwrite: item.overwrite ?? true,
            });
            pushToast(
              t('fm.toast_uploaded_one', {
                path: res.resolved_path,
                chunks: res.chunks,
                bytes: res.received_bytes,
                algo: t('fm.checksum_sha256'),
                hash: (res.sha256 || '').slice(0, 16),
              }),
              'success',
              4500
            );
          } catch (err) {
            pushToast(formatErrorHint(err), 'error', 5000);
          }
        }
        if (listing?.resolved_path) {
          void loadDir(listing.resolved_path, page, pageSize, sortBy, order, false, true);
        }
      })();
      return;
    }
    void options.transfers.enqueueUploads(items, {
      onConflict: ({ item, remaining }) => {
        setOverwriteConfirm({
          title: t('fm.overwrite_remote_one'),
          description: t('fm.overwrite_remote_desc', {
            names: item.file.name,
            dir: listing?.resolved_path || '',
          }),
          onConfirm: async () => {
            setOverwriteConfirm(null);
            dispatchAsyncUploads([{ ...item, overwrite: true }, ...remaining]);
          },
        });
      },
    });
  }

  function queueMultiUpload(files: File[]) {
    if (!listing || offlineCachedMode || files.length === 0) return;
    const validFiles: File[] = [];
    const oversizedNames: string[] = [];
    for (const file of files) {
      if (file.size > MAX_ASYNC_UPLOAD_BYTES) {
        oversizedNames.push(file.name);
        continue;
      }
      validFiles.push(file);
    }
    if (oversizedNames.length > 0) {
      setInlineNoticeError(t('fm.toast_upload_too_large', { name: oversizedNames.join(', ') }));
    }
    if (validFiles.length === 0) return;

    const existingNames = new Set(listing.entries.map((it) => it.name));
    const items: UploadQueueItem[] = validFiles.map((file) => ({
      remotePath: joinRemotePath(listing.resolved_path, file.name),
      file,
      overwrite: existingNames.has(file.name),
    }));
    const collisions = items.filter((it) => it.overwrite);
    if (collisions.length > 0) {
      const namesPreview = collisions
        .slice(0, 4)
        .map((c) => c.file.name)
        .join(', ');
      const displayNames = `${namesPreview}${collisions.length > 4 ? ' ...' : ''}`;
      setOverwriteConfirm({
        title:
          collisions.length === 1
            ? t('fm.overwrite_remote_one')
            : t('fm.overwrite_remote_many', { count: collisions.length }),
        description: t('fm.overwrite_remote_desc', {
          names: displayNames,
          dir: listing.resolved_path,
        }),
        onConfirm: async () => {
          setOverwriteConfirm(null);
          dispatchAsyncUploads(items);
        },
      });
      return;
    }
    dispatchAsyncUploads(items);
  }

  function handleUploadChange(e: React.ChangeEvent<HTMLInputElement>) {
    const files = Array.from(e.target.files || []);
    e.target.value = '';
    if (files.length > 0) queueMultiUpload(files);
  }

  function handleDrop(e: React.DragEvent) {
    e.preventDefault();
    setDragOver(false);
    if (offlineCachedMode || !listing) return;
    const rawItems = Array.from(e.dataTransfer.items || []);
    if (rawItems.length > 0) {
      const files: File[] = [];
      let skippedDirectory = false;
      for (const dtItem of rawItems) {
        if (dtItem.kind !== 'file') continue;
        const entry = (
          dtItem as DataTransferItem & { webkitGetAsEntry?: () => { isDirectory?: boolean } | null }
        ).webkitGetAsEntry?.();
        if (entry?.isDirectory) {
          skippedDirectory = true;
          continue;
        }
        const f = dtItem.getAsFile();
        if (f) files.push(f);
      }
      if (skippedDirectory) {
        setInlineNoticeError(t('fm.toast_upload_dir_unsupported'));
      }
      if (files.length > 0) queueMultiUpload(files);
      return;
    }
    const files = Array.from(e.dataTransfer.files || []);
    if (files.length > 0) queueMultiUpload(files);
  }

  function handleSaveDownloadToWorkspace(entry: FsEntry) {
    if (offlineCachedMode) return;
    if (options?.transfers) {
      void options.transfers.enqueueDownload({
        remotePath: entry.path,
        destination: 'workspace',
        saveAs: entry.name,
      });
      return;
    }
    void api
      .fileDownloadSave(site.id, entry.path, entry.name)
      .then((res) =>
        pushToast(
          t('fm.toast_saved_workspace', {
            path: res.local_path,
            chunks: res.chunks,
            algo: t('fm.checksum_sha256'),
            hash: (res.sha256 || '').slice(0, 16),
          }),
          'success',
          4500
        )
      )
      .catch((err) => pushToast(formatErrorHint(err), 'error'));
  }

  async function handleConfirmDelete() {
    if (!deleteTarget) return;
    setBusy(true);
    setDeleteError('');
    try {
      const res = await api.fileDelete(site.id, deleteTarget.path, deleteRecursive);
      pushToast(
        t('fm.toast_deleted_item', { path: res.resolved_path, count: res.deleted_count }),
        'info'
      );
      if (activeFile?.resolved_path === deleteTarget.path) {
        closeViewer();
      }
      setDeleteTarget(null);
      setDeleteRecursive(false);
      setDeleteError('');
      await loadDir(listing?.resolved_path || pathInput, page);
    } catch (err) {
      setDeleteError(formatErrorHint(err));
    } finally {
      setBusy(false);
    }
  }

  async function handleConfirmBatchDelete() {
    const targets = (listing?.entries || []).filter((e) => selectedPaths.has(e.path));
    if (targets.length === 0) {
      setBatchDeleteModal(false);
      return;
    }
    setBusy(true);
    let deletedTotal = 0;
    let deletedItems = 0;
    const failures: string[] = [];
    try {
      for (const entry of targets) {
        try {
          const res = await api.fileDelete(
            site.id,
            entry.path,
            entry.type === 'dir' ? batchDeleteRecursive : false
          );
          deletedItems++;
          deletedTotal += res.deleted_count;
          if (activeFile?.resolved_path === entry.path) {
            closeViewer();
          }
        } catch (err) {
          failures.push(`${entry.name}: ${formatErrorHint(err)}`);
        }
      }
      setBatchDeleteModal(false);
      setSelectedPaths(new Set());
      if (deletedItems > 0) {
        pushToast(
          t('fm.toast_batch_deleted', { items: deletedItems, total: deletedTotal }),
          'info'
        );
        await loadDir(listing?.resolved_path || pathInput, page);
      }
      if (failures.length > 0) {
        setInlineNoticeError(failures.join('\n'));
      }
    } finally {
      setBusy(false);
    }
  }

  function openArchiveDialog(targets: FsEntry[], fromBatch = false) {
    if (targets.length === 0 || offlineCachedMode) return;
    const baseDir = listing?.resolved_path || pathInput || '/';
    let defaultName = 'archive.zip';
    if (targets.length === 1) {
      const cleaned = targets[0].name.replace(/[\\/]+$/, '');
      if (cleaned) {
        defaultName = /\.zip$/i.test(cleaned) ? `${cleaned}.archive.zip` : `${cleaned}.zip`;
      }
    }
    setArchiveTargets(targets);
    setArchiveOutput(joinRemotePath(baseDir, defaultName));
    setArchiveLevel(6);
    setArchivePassword('');
    setArchiveIncludeRoot(true);
    setArchiveOverwrite(false);
    setArchiveError('');
    setArchiveFromBatch(fromBatch);
  }

  function closeArchiveDialog() {
    setArchiveTargets([]);
    setArchiveError('');
    setArchivePassword('');
    setArchiveFromBatch(false);
  }

  async function handleArchiveSubmit(e: React.FormEvent) {
    e.preventDefault();
    const trimmedOutput = archiveOutput.trim();
    if (archiveTargets.length === 0 || !trimmedOutput) return;
    setBusy(true);
    setArchiveError('');
    try {
      const res = await api.fileArchive(site.id, {
        paths: archiveTargets.map((item) => item.path),
        output: trimmedOutput,
        format: 'zip',
        level: archiveLevel,
        ...(archivePassword.length > 0 ? { password: archivePassword } : {}),
        include_root: archiveIncludeRoot,
        overwrite: archiveOverwrite,
      });
      pushToast(
        t('fm.archive_toast_success', {
          path: res.archive,
          files: res.files,
          size: fmtSize(res.size, false),
        }),
        'success',
        4000
      );
      const clearSelectionAfter = archiveFromBatch;
      closeArchiveDialog();
      if (clearSelectionAfter) {
        setSelectedPaths(new Set());
      }
      await loadDir(listing?.resolved_path || pathInput, page);
    } catch (err) {
      setArchiveError(formatErrorHint(err));
    } finally {
      setBusy(false);
    }
  }

  const breadcrumbs = useMemo(
    () => splitBreadcrumbs(listing?.resolved_path),
    [listing?.resolved_path]
  );

  const compactBreadcrumbs = useMemo(() => {
    if (breadcrumbs.length <= 5) {
      return breadcrumbs.map((c) => ({ ...c, collapsed: false }));
    }
    return [
      { ...breadcrumbs[0], collapsed: false },
      { label: '…', path: breadcrumbs[breadcrumbs.length - 4].path, collapsed: true },
      ...breadcrumbs.slice(-3).map((c) => ({ ...c, collapsed: false })),
    ];
  }, [breadcrumbs]);

  const displayedEntries = useMemo(() => {
    const list = orderEntriesDirectoriesFirst(listing?.entries || []);
    const q = entryFilter.trim().toLowerCase();
    if (!q) return list;
    return list.filter((e) => e.name.toLowerCase().includes(q));
  }, [listing?.entries, entryFilter]);

  const selectedEntries = useMemo(
    () => (listing?.entries || []).filter((e) => selectedPaths.has(e.path)),
    [listing?.entries, selectedPaths]
  );

  const allVisibleSelected =
    displayedEntries.length > 0 && displayedEntries.every((e) => selectedPaths.has(e.path));
  const someVisibleSelected =
    !allVisibleSelected && displayedEntries.some((e) => selectedPaths.has(e.path));

  function toggleSelectAllVisible(checked: boolean) {
    if (!checked) {
      setSelectedPaths(new Set());
      return;
    }
    setSelectedPaths(new Set(displayedEntries.map((e) => e.path)));
  }

  function toggleSelectEntry(entryPath: string, checked: boolean) {
    setSelectedPaths((prev) => {
      const next = new Set(prev);
      if (checked) next.add(entryPath);
      else next.delete(entryPath);
      return next;
    });
  }

  return {
    archived,
    readyForFiles,
    busy,
    refreshingDir,
    loadingFile,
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
    inlineNoticeError,
    setInlineNoticeError,
    viewerError,
    setViewerError,
    mkdirError,
    setMkdirError,
    renameError,
    setRenameError,
    newFileError,
    setNewFileError,
    deleteError,
    setDeleteError,
    dragOver,
    setDragOver,
    transferSettingsOpen,
    setTransferSettingsOpen,
    cachedAt,
    cachedDirs,
    cachedFiles,
    cachedFilePathKeys,
    cacheLoading,
    cachedFileChunks,
    activeCachedChunkId,
    activeFileCachedAt,
    selectCachedFileChunk,
    treeOpen,
    setTreeOpen,
    treeWidth,
    resizingTree,
    handleTreeResizePointerDown,
    setPersistedTreeWidth,
    resetTreeWidth,
    listing,
    resolvedPathAliases,
    autoInitResolvedPath,
    pathInput,
    setPathInput: (val: string) => {
      dirtyPathRef.current = true;
      setPathInput(val);
    },
    page,
    pageSize,
    setPageSize,
    sortBy,
    setSortBy,
    order,
    setOrder,
    entryFilter,
    setEntryFilter,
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
    navigateDirGuarded,
    activeFile,
    setActiveFile,
    closeViewer,
    readMode,
    setReadModePreference,
    bytesChunkLimit,
    linesChunkLimit,
    editing,
    setEditing,
    editorText,
    setEditorText,
    isEditorDirty,
    viewerMaximized,
    setViewerMaximized,
    openFileGuarded,
    handleLoadFirstChunk,
    handleLoadPrevChunk,
    handleLoadNextChunk,
    handleTailFile,
    handleJumpChunk,
    handleChangeChunkLimit,
    handleStartEdit,
    handleSaveEdit,
    guardUnsavedChanges,
    pendingDiscardAction,
    setPendingDiscardAction,
    handleBrowserDownload,
    handleSaveDownloadToWorkspace,
    uploadInputRef,
    handleUploadChange,
    handleDrop,
    mkdirModal,
    setMkdirModal,
    mkdirPath,
    setMkdirPath,
    mkdirCreateParents,
    setMkdirCreateParents,
    handleMkdirSubmit,
    renameTarget,
    setRenameTarget,
    renameNewPath,
    setRenameNewPath,
    renameOverwrite,
    setRenameOverwrite,
    openRenameDialog,
    handleRenameSubmit,
    copyTarget,
    copyNewPath,
    setCopyNewPath,
    copyOverwrite,
    setCopyOverwrite,
    copyCreateParents,
    setCopyCreateParents,
    copyRecursive,
    setCopyRecursive,
    copyError,
    openCopyDialog,
    closeCopyDialog,
    handleCopySubmit,
    clipboard,
    stageClipboard,
    clearClipboard,
    pasteClipboardHere,
    archiveInspectPath,
    openArchiveInspector,
    closeArchiveInspector,
    attrTarget,
    setAttrTarget,
    attrMode,
    setAttrMode: handleAttrModeChange,
    attrMtime,
    setAttrMtime,
    attrAtime,
    setAttrAtime: handleAttrAtimeChange,
    attrError,
    openAttrDialog,
    closeAttrDialog,
    handleAttrSubmit,
    newFileModal,
    setNewFileModal,
    newFilePath,
    setNewFilePath,
    newFileContent,
    setNewFileContent,
    createParents,
    setCreateParents,
    handleCreateFile,
    overwriteConfirm,
    setOverwriteConfirm,
    deleteTarget,
    setDeleteTarget,
    deleteRecursive,
    setDeleteRecursive,
    handleConfirmDelete,
    batchDeleteModal,
    setBatchDeleteModal,
    batchDeleteRecursive,
    setBatchDeleteRecursive,
    handleConfirmBatchDelete,
    archiveTargets,
    archiveOutput,
    setArchiveOutput,
    archiveLevel,
    setArchiveLevel,
    archivePassword,
    setArchivePassword,
    archiveIncludeRoot,
    setArchiveIncludeRoot,
    archiveOverwrite,
    setArchiveOverwrite,
    archiveError,
    openArchiveDialog,
    closeArchiveDialog,
    handleArchiveSubmit,
  };
}
