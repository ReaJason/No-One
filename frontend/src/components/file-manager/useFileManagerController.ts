import { useEffect, useRef, useState } from 'react';

import type { SiteTransfersController } from '@/hooks/useSiteTransfers';
import { useTabActiveRef } from '@/hooks/useTabActive';
import { useI18n } from '@/lib/i18n';
import type { Site, SiteFilesPreferences } from '@/types';
import {
  DEFAULT_TREE_WIDTH,
  MAX_TREE_WIDTH,
  MIN_TREE_WIDTH,
  type FsClipboardState,
} from './controllerHelpers';
import { useFileManagerDialogs } from './useFileManagerDialogs';
import { useFileManagerNavigation } from './useFileManagerNavigation';
import { useFileManagerTransfers } from './useFileManagerTransfers';
import { useFileManagerTreeLayout } from './useFileManagerTreeLayout';
import { useFileManagerViewer } from './useFileManagerViewer';

export { DEFAULT_TREE_WIDTH, MAX_TREE_WIDTH, MIN_TREE_WIDTH, type FsClipboardState };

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
  const prefs = options?.preferences;

  const onUpdatePreferencesRef = useRef(options?.onUpdatePreferences);
  onUpdatePreferencesRef.current = options?.onUpdatePreferences;
  const onPathChangeRef = useRef(options?.onPathChange);
  onPathChangeRef.current = options?.onPathChange;
  const onEditorDirtyChangeRef = useRef(options?.onEditorDirtyChange);
  onEditorDirtyChangeRef.current = options?.onEditorDirtyChange;

  const [busy, setBusy] = useState(false);
  const [inlineNoticeError, setInlineNoticeError] = useState('');

  const archived = Boolean(site.archived_at);
  const readyForFiles = offlineCachedMode
    ? site.runtime !== 'asp'
    : !archived &&
      Boolean(site.endpoint) &&
      site.credential_bound &&
      site.status !== 'pending_deploy';

  const onResetSessionRef = useRef<() => void>(() => {});

  const tree = useFileManagerTreeLayout(prefs, onUpdatePreferencesRef);

  const nav = useFileManagerNavigation({
    siteId: site.id,
    readyForFiles,
    offlineCachedMode,
    initialPathTarget,
    prefs,
    defaultPath: options?.defaultPath,
    initialPath: options?.initialPath,
    onUpdatePreferencesRef,
    onPathChangeRef,
    busy,
    setBusy,
    onResetSessionRef,
    locale,
    t,
  });

  const viewer = useFileManagerViewer({
    siteId: site.id,
    offlineCachedMode,
    prefs,
    onUpdatePreferencesRef,
    onEditorDirtyChangeRef,
    isActiveRef,
    listingRef: nav.listingRef,
    pathInput: nav.pathInput,
    page: nav.page,
    setBusy,
    setViewerMaximized: tree.setViewerMaximized,
    setInlineNoticeError,
    loadDir: nav.loadDir,
    locale,
    t,
  });

  const dialogs = useFileManagerDialogs({
    siteId: site.id,
    offlineCachedMode,
    listing: nav.listing,
    pathInput: nav.pathInput,
    page: nav.page,
    pageSize: nav.pageSize,
    sortBy: nav.sortBy,
    order: nav.order,
    selectedPaths: nav.selectedPaths,
    setSelectedPaths: nav.setSelectedPaths,
    activeFile: viewer.activeFile,
    setActiveFile: viewer.setActiveFile,
    closeViewer: viewer.closeViewer,
    setBusy,
    setInlineNoticeError,
    loadDir: nav.loadDir,
    onDeletedPaths: nav.markPathsDeleted,
    locale,
    t,
  });

  const prevActiveFilePathRef = useRef<string | null>(null);
  const collapseTreeForCompactPreview = tree.collapseTreeForCompactPreview;
  useEffect(() => {
    const nextPath = viewer.activeFile?.resolved_path ?? null;
    const prevPath = prevActiveFilePathRef.current;
    prevActiveFilePathRef.current = nextPath;
    if (!prevPath && nextPath && typeof window !== 'undefined' && window.innerWidth < 1440) {
      collapseTreeForCompactPreview();
    }
  }, [viewer.activeFile?.resolved_path, collapseTreeForCompactPreview]);

  onResetSessionRef.current = () => {
    viewer.closeViewer();
    dialogs.resetDialogSessionState();
  };

  const transfers = useFileManagerTransfers({
    siteId: site.id,
    offlineCachedMode,
    transfers: options?.transfers,
    listing: nav.listing,
    page: nav.page,
    pageSize: nav.pageSize,
    sortBy: nav.sortBy,
    order: nav.order,
    setInlineNoticeError,
    setOverwriteConfirm: dialogs.setOverwriteConfirm,
    loadDir: nav.loadDir,
    t,
  });

  function navigateDirGuarded(
    targetPath: string,
    targetPage = 1,
    targetPageSize = nav.pageSize,
    targetSort = nav.sortBy,
    targetOrder = nav.order
  ) {
    viewer.guardUnsavedChanges(() => {
      if (viewer.editing) viewer.setEditing(false);
      void nav.loadDir(targetPath, targetPage, targetPageSize, targetSort, targetOrder, false);
    });
  }

  return {
    archived,
    readyForFiles,
    busy,
    refreshingDir: nav.refreshingDir,
    loadingFile: viewer.loadingFile,
    dirError: nav.dirError,
    setDirError: nav.setDirError,
    listError: nav.listError,
    listErrorRaw: nav.listErrorRaw,
    listErrorPath: nav.listErrorPath,
    isCacheMiss: nav.isCacheMiss,
    retryingList: nav.retryingList,
    handleRetryList: nav.handleRetryList,
    treeError: nav.treeError,
    treeErrorRaw: nav.treeErrorRaw,
    inlineNoticeError,
    setInlineNoticeError,
    viewerError: viewer.viewerError,
    setViewerError: viewer.setViewerError,
    mkdirError: dialogs.mkdirError,
    setMkdirError: dialogs.setMkdirError,
    renameError: dialogs.renameError,
    setRenameError: dialogs.setRenameError,
    newFileError: dialogs.newFileError,
    setNewFileError: dialogs.setNewFileError,
    deleteError: dialogs.deleteError,
    setDeleteError: dialogs.setDeleteError,
    dragOver: transfers.dragOver,
    setDragOver: transfers.setDragOver,
    transferSettingsOpen: transfers.transferSettingsOpen,
    setTransferSettingsOpen: transfers.setTransferSettingsOpen,
    cachedAt: nav.cachedAt,
    cachedDirs: nav.cachedDirs,
    cachedFiles: nav.cachedFiles,
    cachedFilePathKeys: nav.cachedFilePathKeys,
    cacheLoading: nav.cacheLoading,
    cachedFileChunks: viewer.cachedFileChunks,
    activeCachedChunkId: viewer.activeCachedChunkId,
    activeFileCachedAt: viewer.activeFileCachedAt,
    selectCachedFileChunk: viewer.selectCachedFileChunk,
    treeOpen: tree.treeOpen,
    setTreeOpen: tree.setTreeOpen,
    treeWidth: tree.treeWidth,
    resizingTree: tree.resizingTree,
    handleTreeResizePointerDown: tree.handleTreeResizePointerDown,
    setPersistedTreeWidth: tree.setPersistedTreeWidth,
    resetTreeWidth: tree.resetTreeWidth,
    listing: nav.listing,
    resolvedPathAliases: nav.resolvedPathAliases,
    autoInitResolvedPath: nav.autoInitResolvedPath,
    pathInput: nav.pathInput,
    setPathInput: nav.setPathInput,
    page: nav.page,
    pageSize: nav.pageSize,
    setPageSize: nav.setPageSize,
    sortBy: nav.sortBy,
    setSortBy: nav.setSortBy,
    order: nav.order,
    setOrder: nav.setOrder,
    entryFilter: nav.entryFilter,
    setEntryFilter: nav.setEntryFilter,
    compactBreadcrumbs: nav.compactBreadcrumbs,
    displayedEntries: nav.displayedEntries,
    selectedPaths: nav.selectedPaths,
    setSelectedPaths: nav.setSelectedPaths,
    selectedEntries: nav.selectedEntries,
    allVisibleSelected: nav.allVisibleSelected,
    someVisibleSelected: nav.someVisibleSelected,
    toggleSelectAllVisible: nav.toggleSelectAllVisible,
    toggleSelectEntry: nav.toggleSelectEntry,
    toggleHeaderSort: nav.toggleHeaderSort,
    loadDir: nav.loadDir,
    navigateDirGuarded,
    activeFile: viewer.activeFile,
    setActiveFile: viewer.setActiveFile,
    closeViewer: viewer.closeViewer,
    readMode: viewer.readMode,
    setReadModePreference: viewer.setReadModePreference,
    bytesChunkLimit: viewer.bytesChunkLimit,
    linesChunkLimit: viewer.linesChunkLimit,
    editing: viewer.editing,
    setEditing: viewer.setEditing,
    editorText: viewer.editorText,
    setEditorText: viewer.setEditorText,
    isEditorDirty: viewer.isEditorDirty,
    viewerMaximized: tree.viewerMaximized,
    setViewerMaximized: tree.setViewerMaximized,
    openFileGuarded: viewer.openFileGuarded,
    handleLoadFirstChunk: viewer.handleLoadFirstChunk,
    handleLoadPrevChunk: viewer.handleLoadPrevChunk,
    handleLoadNextChunk: viewer.handleLoadNextChunk,
    handleTailFile: viewer.handleTailFile,
    handleJumpChunk: viewer.handleJumpChunk,
    handleChangeChunkLimit: viewer.handleChangeChunkLimit,
    handleStartEdit: viewer.handleStartEdit,
    handleSaveEdit: viewer.handleSaveEdit,
    guardUnsavedChanges: viewer.guardUnsavedChanges,
    pendingDiscardAction: viewer.pendingDiscardAction,
    setPendingDiscardAction: viewer.setPendingDiscardAction,
    handleBrowserDownload: transfers.handleBrowserDownload,
    handleSaveDownloadToWorkspace: transfers.handleSaveDownloadToWorkspace,
    uploadInputRef: transfers.uploadInputRef,
    handleUploadChange: transfers.handleUploadChange,
    handleDrop: transfers.handleDrop,
    mkdirModal: dialogs.mkdirModal,
    setMkdirModal: dialogs.setMkdirModal,
    mkdirPath: dialogs.mkdirPath,
    setMkdirPath: dialogs.setMkdirPath,
    mkdirCreateParents: dialogs.mkdirCreateParents,
    setMkdirCreateParents: dialogs.setMkdirCreateParents,
    handleMkdirSubmit: dialogs.handleMkdirSubmit,
    renameTarget: dialogs.renameTarget,
    setRenameTarget: dialogs.setRenameTarget,
    renameNewPath: dialogs.renameNewPath,
    setRenameNewPath: dialogs.setRenameNewPath,
    renameOverwrite: dialogs.renameOverwrite,
    setRenameOverwrite: dialogs.setRenameOverwrite,
    openRenameDialog: dialogs.openRenameDialog,
    handleRenameSubmit: dialogs.handleRenameSubmit,
    copyTarget: dialogs.copyTarget,
    copyNewPath: dialogs.copyNewPath,
    setCopyNewPath: dialogs.setCopyNewPath,
    copyOverwrite: dialogs.copyOverwrite,
    setCopyOverwrite: dialogs.setCopyOverwrite,
    copyCreateParents: dialogs.copyCreateParents,
    setCopyCreateParents: dialogs.setCopyCreateParents,
    copyRecursive: dialogs.copyRecursive,
    setCopyRecursive: dialogs.setCopyRecursive,
    copyError: dialogs.copyError,
    openCopyDialog: dialogs.openCopyDialog,
    closeCopyDialog: dialogs.closeCopyDialog,
    handleCopySubmit: dialogs.handleCopySubmit,
    clipboard: dialogs.clipboard,
    stageClipboard: dialogs.stageClipboard,
    clearClipboard: dialogs.clearClipboard,
    pasteClipboardHere: dialogs.pasteClipboardHere,
    archiveInspectPath: dialogs.archiveInspectPath,
    openArchiveInspector: dialogs.openArchiveInspector,
    closeArchiveInspector: dialogs.closeArchiveInspector,
    attrTarget: dialogs.attrTarget,
    setAttrTarget: dialogs.setAttrTarget,
    attrMode: dialogs.attrMode,
    setAttrMode: dialogs.setAttrMode,
    attrWindowsReadOnly: dialogs.attrWindowsReadOnly,
    setAttrWindowsReadOnly: dialogs.setAttrWindowsReadOnly,
    attrMtime: dialogs.attrMtime,
    setAttrMtime: dialogs.setAttrMtime,
    attrAtime: dialogs.attrAtime,
    setAttrAtime: dialogs.setAttrAtime,
    attrError: dialogs.attrError,
    openAttrDialog: dialogs.openAttrDialog,
    closeAttrDialog: dialogs.closeAttrDialog,
    handleAttrSubmit: dialogs.handleAttrSubmit,
    newFileModal: dialogs.newFileModal,
    setNewFileModal: dialogs.setNewFileModal,
    newFilePath: dialogs.newFilePath,
    setNewFilePath: dialogs.setNewFilePath,
    newFileContent: dialogs.newFileContent,
    setNewFileContent: dialogs.setNewFileContent,
    createParents: dialogs.createParents,
    setCreateParents: dialogs.setCreateParents,
    handleCreateFile: dialogs.handleCreateFile,
    overwriteConfirm: dialogs.overwriteConfirm,
    setOverwriteConfirm: dialogs.setOverwriteConfirm,
    deleteTarget: dialogs.deleteTarget,
    setDeleteTarget: dialogs.setDeleteTarget,
    deleteRecursive: dialogs.deleteRecursive,
    setDeleteRecursive: dialogs.setDeleteRecursive,
    handleConfirmDelete: dialogs.handleConfirmDelete,
    batchDeleteModal: dialogs.batchDeleteModal,
    setBatchDeleteModal: dialogs.setBatchDeleteModal,
    batchDeleteRecursive: dialogs.batchDeleteRecursive,
    setBatchDeleteRecursive: dialogs.setBatchDeleteRecursive,
    handleConfirmBatchDelete: dialogs.handleConfirmBatchDelete,
    archiveTargets: dialogs.archiveTargets,
    archiveOutput: dialogs.archiveOutput,
    setArchiveOutput: dialogs.setArchiveOutput,
    archiveLevel: dialogs.archiveLevel,
    setArchiveLevel: dialogs.setArchiveLevel,
    archivePassword: dialogs.archivePassword,
    setArchivePassword: dialogs.setArchivePassword,
    archiveIncludeRoot: dialogs.archiveIncludeRoot,
    setArchiveIncludeRoot: dialogs.setArchiveIncludeRoot,
    archiveOverwrite: dialogs.archiveOverwrite,
    setArchiveOverwrite: dialogs.setArchiveOverwrite,
    archiveError: dialogs.archiveError,
    openArchiveDialog: dialogs.openArchiveDialog,
    closeArchiveDialog: dialogs.closeArchiveDialog,
    handleArchiveSubmit: dialogs.handleArchiveSubmit,
  };
}
