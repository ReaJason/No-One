import type React from 'react';
import { useEffect, useMemo, useRef, useState } from 'react';

import { ApiError, api, formatErrorHint } from '@/api';
import type { OverwriteConfirmState } from '@/components/file-manager/FileManagerDialogs';
import { fmtSize, joinRemotePath, splitBreadcrumbs } from '@/components/file-manager/pathUtils';
import { pushToast } from '@/components/ui/toast';
import { getDirCache, listCachedDirs, saveDirCache } from '@/lib/fsCache';
import { useI18n } from '@/lib/i18n';
import type { FsEntry, FsListResponse, FsReadResponse, Site } from '@/types';

const DEFAULT_TREE_WIDTH = 216;
const MIN_TREE_WIDTH = 160;
const MAX_TREE_WIDTH = 380;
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

export function useFileManagerController(
  site: Site,
  offlineCachedMode: boolean,
  initialPathTarget?: { path: string; nonce: number } | null,
  options?: {
    initialPath?: string;
    onPathChange?: (resolvedPath: string) => void;
    onEditorDirtyChange?: (dirty: boolean, activeFilePath: string) => void;
  }
) {
  const { t } = useI18n();
  const [pathInput, setPathInput] = useState('');
  const [listing, setListing] = useState<FsListResponse | null>(null);
  const [cachedAt, setCachedAt] = useState<string | null>(null);
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(50);
  const [sortBy, setSortBy] = useState<'name' | 'size' | 'mtime'>('name');
  const [order, setOrder] = useState<'asc' | 'desc'>('asc');
  const [entryFilter, setEntryFilter] = useState('');

  const [treeOpen, setTreeOpen] = useState(true);
  const [treeWidth, setTreeWidth] = useState<number>(loadInitialTreeWidth);
  const [resizingTree, setResizingTree] = useState(false);
  const [viewerMaximized, setViewerMaximized] = useState(false);

  const [selectedPaths, setSelectedPaths] = useState<Set<string>>(() => new Set());
  const [batchDeleteModal, setBatchDeleteModal] = useState(false);
  const [batchDeleteRecursive, setBatchDeleteRecursive] = useState(false);

  const [readMode, setReadMode] = useState<'bytes' | 'lines'>('bytes');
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

  const [overwriteConfirm, setOverwriteConfirm] = useState<OverwriteConfirmState | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<FsEntry | null>(null);
  const [deleteRecursive, setDeleteRecursive] = useState(false);

  const uploadInputRef = useRef<HTMLInputElement | null>(null);
  const uploadAbortRef = useRef<AbortController | null>(null);
  const loadSeqRef = useRef(0);
  const dirtyPathRef = useRef(false);
  const onPathChangeRef = useRef(options?.onPathChange);
  const onEditorDirtyChangeRef = useRef(options?.onEditorDirtyChange);
  onPathChangeRef.current = options?.onPathChange;
  onEditorDirtyChangeRef.current = options?.onEditorDirtyChange;
  const [dragOver, setDragOver] = useState(false);
  const [uploadProgress, setUploadProgress] = useState<{ text: string; pct: number } | null>(null);
  const [busy, setBusy] = useState(false);
  const [refreshingDir, setRefreshingDir] = useState(false);

  const archived = Boolean(site.archived_at);
  const readyForFiles =
    !archived && Boolean(site.endpoint) && site.credential_bound && site.status !== 'pending_deploy';

  const isEditorDirty =
    editing && activeFile !== null && editorText !== (activeFile.content_text || '');

  const cachedDirs = useMemo(
    () => (offlineCachedMode ? listCachedDirs(site.id) : []),
    [offlineCachedMode, site.id, listing?.resolved_path]
  );

  useEffect(() => {
    onEditorDirtyChangeRef.current?.(isEditorDirty, activeFile?.resolved_path || '');
  }, [isEditorDirty, activeFile?.resolved_path]);

  useEffect(() => {
    return () => {
      uploadAbortRef.current?.abort();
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

  function resetTreeWidth() {
    setTreeWidth(DEFAULT_TREE_WIDTH);
    try {
      localStorage.setItem(TREE_WIDTH_STORAGE_KEY, String(DEFAULT_TREE_WIDTH));
    } catch {
      // ignore storage errors
    }
  }

  async function loadDir(
    targetPath = pathInput,
    targetPage = page,
    targetPageSize = pageSize,
    targetSort = sortBy,
    targetOrder = order,
    isAutoInit = false
  ) {
    if (!readyForFiles) return;
    if (offlineCachedMode) {
      const hit = getDirCache(site.id, targetPath || undefined);
      if (hit) {
        setListing(hit.listing);
        setPathInput(hit.listing.resolved_path);
        onPathChangeRef.current?.(hit.listing.resolved_path);
        setCachedAt(hit.cachedAt);
        setPage(hit.listing.page);
        setSelectedPaths(new Set());
      } else {
        pushToast(t('fm.toast_cache_miss'), 'error');
      }
      return;
    }

    if (!isAutoInit) dirtyPathRef.current = false;
    const seq = ++loadSeqRef.current;
    setBusy(true);
    setRefreshingDir(true);
    try {
      const res = await api.fileList(site.id, {
        path: targetPath,
        page: targetPage,
        page_size: targetPageSize,
        sort: targetSort,
        order: targetOrder,
      });
      if (seq !== loadSeqRef.current) return;
      setListing(res);
      setCachedAt(null);
      setSelectedPaths(new Set());
      saveDirCache(site.id, res);
      onPathChangeRef.current?.(res.resolved_path);
      if (!isAutoInit || !dirtyPathRef.current) {
        setPathInput(res.resolved_path);
      }
      setPage(res.page);
    } catch (err) {
      if (seq !== loadSeqRef.current) return;
      pushToast(formatErrorHint(err), 'error');
    } finally {
      if (seq === loadSeqRef.current) {
        setBusy(false);
        setRefreshingDir(false);
      }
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
    if (offlineCachedMode || busy) return;
    const nextOrder: 'asc' | 'desc' = sortBy === field ? (order === 'asc' ? 'desc' : 'asc') : 'asc';
    setSortBy(field);
    setOrder(nextOrder);
    void loadDir(listing?.resolved_path || pathInput, 1, pageSize, field, nextOrder);
  }

  useEffect(() => {
    setListing(null);
    setActiveFile(null);
    setViewerMaximized(false);
    setEditing(false);
    setPathInput('');
    setEntryFilter('');
    setSelectedPaths(new Set());
    dirtyPathRef.current = false;
    setPage(1);
    if (readyForFiles) {
      const startPath = initialPathTarget?.path || options?.initialPath || '';
      void loadDir(startPath, 1, pageSize, sortBy, order, !startPath);
    }
  }, [site.id, readyForFiles, offlineCachedMode]);

  useEffect(() => {
    if (initialPathTarget?.path && readyForFiles) {
      setPathInput(initialPathTarget.path);
      void loadDir(initialPathTarget.path, 1, pageSize, sortBy, order, false);
    }
  }, [initialPathTarget?.nonce]);

  useEffect(() => {
    if (!editing) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's') {
        e.preventDefault();
        void handleSaveEdit();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [editing, editorText, activeFile]);

  async function openFile(
    filePath: string,
    mode: 'bytes' | 'lines' = readMode,
    offset = 0,
    startLine = 1
  ) {
    if (offlineCachedMode) return;
    setBusy(true);
    try {
      const res = await api.fileRead(site.id, {
        path: filePath,
        mode,
        offset,
        start_line: startLine,
        limit: mode === 'lines' ? 200 : 65536,
      });
      setActiveFile(res);
      setReadMode(mode);
      setEditorText(res.content_text || '');
      setEditing(false);
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setBusy(false);
    }
  }

  function openFileGuarded(
    filePath: string,
    mode: 'bytes' | 'lines' = readMode,
    offset = 0,
    startLine = 1
  ) {
    guardUnsavedChanges(() => {
      void openFile(filePath, mode, offset, startLine);
    });
  }

  function handleTailFile() {
    if (!activeFile || offlineCachedMode) return;
    guardUnsavedChanges(() => {
      const tailOffset = Math.max(0, activeFile.file_size - 65536);
      void openFile(activeFile.resolved_path, 'bytes', tailOffset, 1);
    });
  }

  async function handleBrowserDownload(entry: FsEntry) {
    if (offlineCachedMode) return;
    setBusy(true);
    try {
      await api.fileDownloadBrowser(site.id, entry.path);
      pushToast(t('fm.toast_downloaded', { name: entry.name }), 'success');
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setBusy(false);
    }
  }

  async function handleStartEdit() {
    if (!activeFile || offlineCachedMode) return;
    if (activeFile.file_size > 512 * 1024) {
      pushToast(t('fm.toast_edit_too_large'), 'error');
      return;
    }
    if (activeFile.offset !== 0 || !activeFile.eof || readMode !== 'bytes') {
      setBusy(true);
      try {
        const full = await api.fileRead(site.id, {
          path: activeFile.resolved_path,
          mode: 'bytes',
          offset: 0,
          limit: 512 * 1024,
        });
        if (full.is_binary) {
          setActiveFile(full);
          pushToast(t('fm.toast_edit_binary'), 'error');
          return;
        }
        if (!full.eof) {
          pushToast(t('fm.toast_edit_incomplete'), 'error');
          return;
        }
        setActiveFile(full);
        setReadMode('bytes');
        setEditorText(full.content_text || '');
        setEditing(true);
      } catch (err) {
        pushToast(formatErrorHint(err), 'error');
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
      pushToast(t('fm.toast_edit_partial'), 'error');
      return;
    }
    setBusy(true);
    try {
      const res = await api.fileWrite(site.id, {
        path: activeFile.resolved_path,
        content: editorText,
        create_parents: false,
        overwrite: true,
      });
      pushToast(
        t('fm.toast_saved_file', { path: res.resolved_path, bytes: res.bytes_written }),
        'success'
      );
      setEditing(false);
      await openFile(activeFile.resolved_path, 'bytes', 0, 1);
      await loadDir(listing?.resolved_path || pathInput, page);
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setBusy(false);
    }
  }

  async function commitWriteNewFile(fullPath: string, overwrite: boolean) {
    setBusy(true);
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
      pushToast(formatErrorHint(err), 'error');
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
    try {
      const fullPath = joinRemotePath(listing?.resolved_path || '', mkdirPath);
      const res = await api.fileMkdir(site.id, fullPath, mkdirCreateParents);
      setMkdirModal(false);
      setMkdirPath('');
      pushToast(t('fm.toast_created_folder', { path: res.resolved_path }), 'success');
      await loadDir(listing?.resolved_path || pathInput, page);
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setBusy(false);
    }
  }

  function openRenameDialog(entry: FsEntry) {
    setRenameTarget(entry);
    setRenameNewPath(entry.path);
    setRenameOverwrite(false);
  }

  async function handleRenameSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (!renameTarget || !renameNewPath.trim()) return;
    const destPath = joinRemotePath(listing?.resolved_path || '', renameNewPath);
    setBusy(true);
    try {
      const res = await api.fileRename(site.id, renameTarget.path, destPath, renameOverwrite);
      const oldPath = renameTarget.path;
      setRenameTarget(null);
      setRenameNewPath('');
      setRenameOverwrite(false);
      pushToast(t('fm.toast_renamed', { oldPath, newPath: res.resolved_path }), 'success');
      if (activeFile?.resolved_path === oldPath) {
        setActiveFile((prev) => (prev ? { ...prev, resolved_path: res.resolved_path } : null));
      }
      await loadDir(listing?.resolved_path || pathInput, page);
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setBusy(false);
    }
  }

  function cancelUpload() {
    uploadAbortRef.current?.abort();
  }

  async function performMultiUpload(
    items: Array<{ remotePath: string; file: File; overwrite?: boolean }>
  ) {
    if (items.length === 0) return;
    setBusy(true);
    const totalFiles = items.length;
    const succeeded: Array<{ path: string; chunks: number; bytes: number; sha256: string }> = [];
    const failedItems: Array<{ remotePath: string; file: File; overwrite?: boolean; error: string }> = [];
    const ctrl = new AbortController();
    uploadAbortRef.current = ctrl;
    let cancelled = false;
    let pausedForConflict = false;

    try {
      for (let i = 0; i < totalFiles; i++) {
        const { remotePath, file, overwrite = false } = items[i];
        const prefix = totalFiles > 1 ? `[${i + 1}/${totalFiles}] ` : '';
        setUploadProgress({
          text: t('fm.uploading_start', { prefix, name: file.name }),
          pct: 0,
        });
        try {
          const res = await api.fileUpload(
            site.id,
            remotePath,
            file,
            true,
            (loaded, total) => {
              const pct = total > 0 ? Math.min(100, Math.round((loaded / total) * 100)) : 0;
              setUploadProgress({
                text: t('fm.uploading_progress', {
                  prefix,
                  name: file.name,
                  pct,
                  loaded: fmtSize(loaded, false),
                  total: fmtSize(total, false),
                }),
                pct,
              });
            },
            { overwrite, signal: ctrl.signal }
          );
          succeeded.push({
            path: res.resolved_path,
            chunks: res.chunks,
            bytes: res.received_bytes,
            sha256: res.sha256,
          });
        } catch (err) {
          if (err instanceof ApiError && err.code === 'aborted') {
            cancelled = true;
            break;
          }
          if (!overwrite && err instanceof ApiError && err.code === 'already_exists') {
            pausedForConflict = true;
            const remaining = items.slice(i + 1);
            setOverwriteConfirm({
              title: t('fm.overwrite_remote_one'),
              description: t('fm.overwrite_remote_desc', {
                names: file.name,
                dir: listing?.resolved_path || '',
              }),
              onConfirm: async () => {
                setOverwriteConfirm(null);
                await performMultiUpload([{ remotePath, file, overwrite: true }, ...remaining]);
              },
            });
            break;
          }
          failedItems.push({
            remotePath,
            file,
            overwrite,
            error: formatErrorHint(err),
          });
        }
      }

      setUploadProgress(null);
      const partialSuffix =
        succeeded.length > 0 ? t('fm.toast_upload_partial_suffix', { count: succeeded.length }) : '';
      if (cancelled) {
        pushToast(t('fm.toast_upload_cancelled', { partial: partialSuffix }), 'info', 4000);
      } else if (failedItems.length === 1 && totalFiles === 1) {
        const onlyErr = failedItems[0];
        pushToast(
          t('fm.toast_upload_failed', {
            prefix: '',
            name: onlyErr.file.name,
            error: onlyErr.error,
            partial: '',
          }),
          'error',
          6000,
          {
            label: t('fm.retry_upload_btn', { name: onlyErr.file.name }),
            testId: 'fs-retry-upload-btn',
            onClick: () =>
              void performMultiUpload([
                {
                  remotePath: onlyErr.remotePath,
                  file: onlyErr.file,
                  overwrite: onlyErr.overwrite,
                },
              ]),
          }
        );
      } else if (failedItems.length > 0) {
        const retryBatch = failedItems.map(({ remotePath, file, overwrite }) => ({
          remotePath,
          file,
          overwrite,
        }));
        pushToast(
          t('fm.toast_upload_batch_failed', {
            failed: failedItems.length,
            total: totalFiles,
            error: failedItems[0].error,
            partial: partialSuffix,
          }),
          'error',
          7000,
          {
            label: t('fm.retry_failed_uploads_btn', { count: failedItems.length }),
            testId: 'fs-retry-upload-btn',
            onClick: () => void performMultiUpload(retryBatch),
          }
        );
      } else if (!pausedForConflict && succeeded.length === 1 && totalFiles === 1) {
        const only = succeeded[0];
        pushToast(
          t('fm.toast_uploaded_one', {
            path: only.path,
            chunks: only.chunks,
            bytes: only.bytes,
            sha: only.sha256.slice(0, 16),
          }),
          'success',
          4500
        );
      } else if (!pausedForConflict && succeeded.length > 0) {
        pushToast(
          t('fm.toast_uploaded_many', {
            ok: succeeded.length,
            total: totalFiles,
            names: succeeded.map((s) => s.path.split('/').pop()).join(', '),
          }),
          'success',
          4500
        );
      }
      if (succeeded.length > 0) {
        await loadDir(listing?.resolved_path || pathInput, page);
      }
    } finally {
      if (uploadAbortRef.current === ctrl) {
        uploadAbortRef.current = null;
      }
      setUploadProgress(null);
      setBusy(false);
    }
  }

  function queueMultiUpload(files: File[]) {
    if (!listing || offlineCachedMode || files.length === 0) return;
    const existingNames = new Set(listing.entries.map((it) => it.name));
    const items = files.map((file) => ({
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
          await performMultiUpload(items);
        },
      });
      return;
    }
    void performMultiUpload(items);
  }

  function handleUploadChange(e: React.ChangeEvent<HTMLInputElement>) {
    const files = Array.from(e.target.files || []);
    e.target.value = '';
    if (files.length > 0) queueMultiUpload(files);
  }

  function handleDrop(e: React.DragEvent) {
    e.preventDefault();
    setDragOver(false);
    if (offlineCachedMode || busy || !listing) return;
    const files = Array.from(e.dataTransfer.files || []);
    if (files.length > 0) queueMultiUpload(files);
  }

  async function handleSaveDownloadToWorkspace(entry: FsEntry) {
    if (offlineCachedMode) return;
    setBusy(true);
    try {
      const res = await api.fileDownloadSave(site.id, entry.path, entry.name);
      pushToast(
        t('fm.toast_saved_workspace', {
          path: res.local_path,
          chunks: res.chunks,
          sha: res.sha256.slice(0, 16),
        }),
        'success',
        4500
      );
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setBusy(false);
    }
  }

  async function handleConfirmDelete() {
    if (!deleteTarget) return;
    setBusy(true);
    try {
      const res = await api.fileDelete(site.id, deleteTarget.path, deleteRecursive);
      pushToast(
        t('fm.toast_deleted_item', { path: res.resolved_path, count: res.deleted_count }),
        'info'
      );
      if (activeFile?.resolved_path === deleteTarget.path) {
        setActiveFile(null);
        setEditing(false);
        setViewerMaximized(false);
      }
      setDeleteTarget(null);
      setDeleteRecursive(false);
      await loadDir(listing?.resolved_path || pathInput, page);
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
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
            setActiveFile(null);
            setEditing(false);
            setViewerMaximized(false);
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
        pushToast(failures.join('; '), 'error');
      }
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
    const list = listing?.entries || [];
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
    dragOver,
    setDragOver,
    uploadProgress,
    cachedAt,
    cachedDirs,
    treeOpen,
    setTreeOpen,
    treeWidth,
    resizingTree,
    handleTreeResizePointerDown,
    resetTreeWidth,
    listing,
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
    readMode,
    editing,
    setEditing,
    editorText,
    setEditorText,
    isEditorDirty,
    viewerMaximized,
    setViewerMaximized,
    openFileGuarded,
    handleTailFile,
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
    cancelUpload,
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
  };
}
