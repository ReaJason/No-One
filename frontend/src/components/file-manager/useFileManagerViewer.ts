import type React from 'react';
import { useEffect, useRef, useState } from 'react';

import { api, classifyError, formatErrorHint } from '@/api';
import type { InlineErrorValue } from '@/components/InlineErrorAlert';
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
import type { TranslateFn } from '@/lib/i18n';
import type { LocaleMode } from '@/lib/locale';
import type {
  CachedFSFileEntry,
  FsListResponse,
  FsReadResponse,
  SiteFilesPreferences,
} from '@/types';

export interface UseFileManagerViewerParams {
  siteId: string;
  offlineCachedMode: boolean;
  prefs: SiteFilesPreferences | undefined;
  onUpdatePreferencesRef: React.RefObject<((patch: SiteFilesPreferences) => void) | undefined>;
  onEditorDirtyChangeRef: React.RefObject<
    ((dirty: boolean, activeFilePath: string) => void) | undefined
  >;
  isActiveRef: React.RefObject<boolean>;
  listingRef: React.RefObject<FsListResponse | null>;
  pathInput: string;
  page: number;
  setBusy: React.Dispatch<React.SetStateAction<boolean>>;
  setViewerMaximized: React.Dispatch<React.SetStateAction<boolean>>;
  setInlineNoticeError: React.Dispatch<React.SetStateAction<string>>;
  loadDir: (targetPath?: string, targetPage?: number) => Promise<void>;
  locale: LocaleMode;
  t: TranslateFn;
}

export function useFileManagerViewer({
  siteId,
  offlineCachedMode,
  prefs,
  onUpdatePreferencesRef,
  onEditorDirtyChangeRef,
  isActiveRef,
  listingRef,
  pathInput,
  page,
  setBusy,
  setViewerMaximized,
  setInlineNoticeError,
  loadDir,
  locale,
  t,
}: UseFileManagerViewerParams) {
  const [readMode, setReadMode] = useState<FileReadMode>(() => prefs?.read_mode ?? 'bytes');
  const [bytesChunkLimit, setBytesChunkLimit] = useState<number>(
    () => prefs?.bytes_chunk_limit ?? BYTES_CHUNK_LIMIT_DEFAULT
  );
  const [linesChunkLimit, setLinesChunkLimit] = useState<number>(
    () => prefs?.lines_chunk_limit ?? LINES_CHUNK_LIMIT_DEFAULT
  );
  const [prevChunkAnchors, setPrevChunkAnchors] = useState<number[]>([]);
  const [activeFile, setActiveFile] = useState<FsReadResponse | null>(null);
  const [cachedFileChunks, setCachedFileChunks] = useState<CachedFSFileEntry[]>([]);
  const [activeCachedChunkId, setActiveCachedChunkId] = useState('');
  const [activeFileCachedAt, setActiveFileCachedAt] = useState<string | null>(null);
  const [editorText, setEditorText] = useState('');
  const [editing, setEditing] = useState(false);
  const [pendingDiscardAction, setPendingDiscardAction] = useState<(() => void) | null>(null);
  const [loadingFile, setLoadingFile] = useState(false);
  const [viewerError, setViewerError] = useState<InlineErrorValue>('');
  const fileReadSeqRef = useRef(0);

  useEffect(() => {
    if (prefs?.read_mode !== undefined) setReadMode(prefs.read_mode);
  }, [prefs?.read_mode]);
  useEffect(() => {
    if (prefs?.bytes_chunk_limit !== undefined) setBytesChunkLimit(prefs.bytes_chunk_limit);
  }, [prefs?.bytes_chunk_limit]);
  useEffect(() => {
    if (prefs?.lines_chunk_limit !== undefined) setLinesChunkLimit(prefs.lines_chunk_limit);
  }, [prefs?.lines_chunk_limit]);

  function setReadModePreference(next: FileReadMode) {
    setReadMode(next);
    onUpdatePreferencesRef.current?.({ read_mode: next });
  }

  const isEditorDirty =
    editing && activeFile !== null && editorText !== (activeFile.content_text || '');

  useEffect(() => {
    onEditorDirtyChangeRef.current?.(isEditorDirty, activeFile?.resolved_path || '');
  }, [isEditorDirty, activeFile?.resolved_path, onEditorDirtyChangeRef]);

  useEffect(() => {
    const dirtyChangeRef = onEditorDirtyChangeRef;
    return () => {
      dirtyChangeRef.current?.(false, '');
    };
  }, [onEditorDirtyChangeRef]);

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
        const res = await api.getCachedFileReads(siteId, filePath);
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
      let res = await api.fileRead(siteId, {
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
          res = await api.fileRead(siteId, {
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
      if (activeFile) {
        setViewerError(classifyError(err, locale, { context: 'filesystem' }));
      } else {
        setInlineNoticeError(formatErrorHint(err, locale, { context: 'filesystem' }));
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
        const full = await api.fileRead(siteId, {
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
        setViewerError(classifyError(err, locale, { context: 'filesystem' }));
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
      const res = await api.fileWrite(siteId, {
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
      if (seq === fileReadSeqRef.current) {
        setViewerError(classifyError(err, locale, { context: 'filesystem' }));
      } else {
        pushToast(formatErrorHint(err, locale, { context: 'filesystem' }), 'error');
      }
    } finally {
      setBusy(false);
    }
  }

  const saveEditRef = useRef(handleSaveEdit);
  saveEditRef.current = handleSaveEdit;

  useEffect(() => {
    if (!editing) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (!isActiveRef.current) return;
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's') {
        e.preventDefault();
        void saveEditRef.current();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [editing, isActiveRef]);

  return {
    readMode,
    setReadModePreference,
    bytesChunkLimit,
    linesChunkLimit,
    activeFile,
    setActiveFile,
    cachedFileChunks,
    activeCachedChunkId,
    activeFileCachedAt,
    selectCachedFileChunk,
    loadingFile,
    viewerError,
    setViewerError,
    editing,
    setEditing,
    editorText,
    setEditorText,
    isEditorDirty,
    pendingDiscardAction,
    setPendingDiscardAction,
    guardUnsavedChanges,
    closeViewer,
    openFileGuarded,
    handleLoadFirstChunk,
    handleLoadPrevChunk,
    handleLoadNextChunk,
    handleTailFile,
    handleJumpChunk,
    handleChangeChunkLimit,
    handleStartEdit,
    handleSaveEdit,
  };
}
