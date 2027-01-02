import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { AlertCircleIcon, RefreshIcon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { ErrorFeedbackPanel } from '@/components/ErrorFeedbackPanel';
import { FileTransfersView } from '@/components/FileTransfersView';
import { EmptyState, type EmptyAction } from '@/components/empty/EmptyState';
import { FilesWireframe } from '@/components/empty/EmptyWireframes';
import { ArchiveInspectorDialog } from '@/components/file-manager/ArchiveInspectorDialog';
import { FileEntriesTable } from '@/components/file-manager/FileEntriesTable';
import { FileManagerDialogs } from '@/components/file-manager/FileManagerDialogs';
import { FileAttributesDialog } from '@/components/file-manager/FileAttributesDialog';
import { FileManagerToolbar } from '@/components/file-manager/FileManagerToolbar';
import { FileViewerPanel } from '@/components/file-manager/FileViewerPanel';
import { getParentRemotePath, isSameRemotePath } from '@/components/file-manager/pathUtils';
import type { QuickPathBookmark } from '@/components/file-manager/quickPaths';
import { TransferSettingsDialog } from '@/components/file-manager/TransferSettingsDialog';
import { TransferStatusBanner } from '@/components/file-manager/TransferStatusBanner';
import {
  MAX_TREE_WIDTH,
  MIN_TREE_WIDTH,
  useFileManagerController,
} from '@/components/file-manager/useFileManagerController';
import { RemoteFileTree } from '@/components/file-manager/RemoteFileTree';
import { Alert, AlertAction, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { SplitPaneSeparator } from '@/components/ui/split-pane-separator';
import { TooltipLabel } from '@/components/ui/tooltip';
import { useSiteTransferSelector, type SiteTransfersController } from '@/hooks/useSiteTransfers';
import { useI18n } from '@/lib/i18n';
import type { FileManagerSubView, Site, SiteFilesPreferences, TrafficCarrierType } from '@/types';

const FileManagerTransferSettingsDialog: React.FC<{
  transfers: SiteTransfersController;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  activeCarrier?: TrafficCarrierType;
}> = ({ transfers, open, onOpenChange, activeCarrier }) => {
  const settings = useSiteTransferSelector(transfers, (state) => state.settings);
  const siteScopeEnabled = useSiteTransferSelector(transfers, (state) => state.siteOverrideEnabled);
  const payloadSplitBytes = useSiteTransferSelector(transfers, (state) => state.payloadSplitBytes);
  return (
    <TransferSettingsDialog
      open={open}
      onOpenChange={onOpenChange}
      settings={settings}
      onChange={transfers.updateSettings}
      onReset={transfers.resetSettings}
      activeCarrier={activeCarrier}
      siteScopeEnabled={siteScopeEnabled}
      onToggleSiteScope={transfers.setSiteOverrideEnabled}
      payloadSplitBytes={payloadSplitBytes}
    />
  );
};

interface Props {
  site: Site;
  offlineCachedMode?: boolean;
  preferences?: SiteFilesPreferences;
  onUpdatePreferences?: (patch: SiteFilesPreferences) => void;
  initialPathTarget?: { path: string; nonce: number } | null;
  defaultPath?: string;
  lastPath?: string;
  onPathChange?: (resolvedPath: string) => void;
  onEditorDirtyChange?: (dirty: boolean, activeFilePath: string) => void;
  fileRoots?: string[];
  quickPaths?: QuickPathBookmark[];
  onReconnect?: () => void;
  reconnecting?: boolean;
  onOpenSettings?: () => void;
  onBackToDiagnostics?: () => void;
  onConfirmCredential?: () => void;
  confirmingCredential?: boolean;
  transfers?: SiteTransfersController;
  subView?: FileManagerSubView;
  onSubViewChange?: (view: FileManagerSubView) => void;
  onOpenSqliteInDatabase?: (remotePath: string) => void;
  onOpenSqlInDatabase?: (remotePath: string) => void;
  onOpenTerminalAtPath?: (dirPath: string) => void;
}

function packActions(
  first: EmptyAction | null,
  second: EmptyAction | null
): readonly [EmptyAction] | readonly [EmptyAction, EmptyAction] | undefined {
  if (first && second) return [first, second] as const;
  if (first) return [first] as const;
  if (second) return [second] as const;
  return undefined;
}

export const FileManagerView: React.FC<Props> = ({
  site,
  offlineCachedMode = false,
  preferences,
  onUpdatePreferences,
  initialPathTarget = null,
  defaultPath,
  lastPath,
  onPathChange,
  onEditorDirtyChange,
  fileRoots = [],
  quickPaths = [],
  onReconnect,
  reconnecting = false,
  onOpenSettings,
  onBackToDiagnostics,
  onConfirmCredential,
  confirmingCredential = false,
  transfers,
  subView = 'browser',
  onSubViewChange,
  onOpenSqliteInDatabase,
  onOpenSqlInDatabase,
  onOpenTerminalAtPath,
}) => {
  const { t } = useI18n();
  const c = useFileManagerController(site, offlineCachedMode, initialPathTarget, {
    preferences,
    onUpdatePreferences,
    defaultPath,
    initialPath: lastPath,
    onPathChange,
    onEditorDirtyChange,
    transfers,
  });
  const effectiveQuickPaths = React.useMemo(() => {
    if (quickPaths.length > 0) return quickPaths;
    if (!c.autoInitResolvedPath) return [];
    return [
      {
        id: 'working_dir',
        label: t('ws.quick_working_dir'),
        path: c.autoInitResolvedPath,
      },
    ];
  }, [quickPaths, c.autoInitResolvedPath, t]);
  const hasTransferHistory = useSiteTransferSelector(transfers, (state) => state.summary.total > 0);
  const showingTransfers = Boolean(transfers && subView === 'transfers');
  const supportsArchivePack = site.runtime !== 'asp';
  const openTransfers =
    transfers && onSubViewChange ? () => onSubViewChange('transfers') : undefined;

  if (c.archived && !offlineCachedMode) {
    return (
      <EmptyState
        size="page"
        data-testid="files-archived-notice"
        picture={<FilesWireframe accent={false} locked />}
        title={t('empty.locked_archived', { tool: t('nav.files') })}
        description={t('empty.locked_archived_desc')}
        actions={packActions(
          onOpenSettings
            ? { label: t('empty.open_site_settings'), onClick: onOpenSettings, variant: 'primary' }
            : null,
          onBackToDiagnostics
            ? {
                label: t('empty.back_to_diagnostics'),
                onClick: onBackToDiagnostics,
                variant: 'ghost',
              }
            : null
        )}
      />
    );
  }

  if (site.runtime === 'asp') {
    return (
      <EmptyState
        size="page"
        picture={<FilesWireframe accent={false} locked />}
        title={t('empty.locked_unsupported', { tool: t('nav.files') })}
        description={t('empty.locked_unsupported_desc', { plugin: 'fs.manager' })}
        actions={
          onBackToDiagnostics
            ? [
                {
                  label: t('empty.back_to_diagnostics'),
                  onClick: onBackToDiagnostics,
                  variant: 'ghost',
                },
              ]
            : undefined
        }
      />
    );
  }

  if (!c.readyForFiles) {
    const needsBind = !site.credential_bound;
    const primaryHandler = needsBind ? (onConfirmCredential ?? onOpenSettings) : onOpenSettings;
    return (
      <EmptyState
        size="page"
        data-testid="files-unconnected-notice"
        picture={<FilesWireframe accent={false} locked />}
        title={
          needsBind
            ? t('empty.locked_unbound', { tool: t('nav.files') })
            : t('empty.locked_pending', { tool: t('nav.files') })
        }
        description={needsBind ? t('empty.locked_unbound_desc') : t('empty.locked_pending_desc')}
        actions={packActions(
          primaryHandler
            ? {
                label: needsBind ? t('modal.confirm_credential_binding') : t('empty.set_endpoint'),
                onClick: primaryHandler,
                variant: 'primary',
                busy: needsBind ? confirmingCredential : undefined,
              }
            : null,
          onBackToDiagnostics
            ? {
                label: t('empty.back_to_diagnostics'),
                onClick: onBackToDiagnostics,
                variant: 'ghost',
              }
            : null
        )}
      />
    );
  }

  if (
    offlineCachedMode &&
    !showingTransfers &&
    !c.cacheLoading &&
    c.cachedDirs.length === 0 &&
    c.cachedFiles.length === 0 &&
    !c.listing &&
    !hasTransferHistory
  ) {
    return (
      <EmptyState
        size="page"
        data-testid="files-cached-empty"
        icon={{ name: 'offline', tone: 'accent' }}
        title={t('fm.cached_empty_title')}
        description={t('fm.cached_empty_desc')}
        actions={
          onReconnect
            ? [
                {
                  label: t('ws.reconnect'),
                  onClick: onReconnect,
                  variant: 'secondary',
                  icon: RefreshIcon,
                  busy: reconnecting,
                },
              ]
            : undefined
        }
      />
    );
  }

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      {showingTransfers && transfers && (
        <FileTransfersView
          site={site}
          offlineCachedMode={offlineCachedMode}
          defaultRemoteDir={c.listing?.resolved_path || lastPath || ''}
          transfers={transfers}
          onBackToFiles={onSubViewChange ? () => onSubViewChange('browser') : undefined}
          onOpenPathInFiles={(remotePath) => {
            onSubViewChange?.('browser');
            c.navigateDirGuarded(remotePath, 1);
          }}
          onOpenSettings={onOpenSettings}
          onBackToDiagnostics={onBackToDiagnostics}
          onReconnect={onReconnect}
          reconnecting={reconnecting}
        />
      )}

      <div
        className={cn(
          'relative flex min-h-0 flex-1 flex-col gap-3',
          c.resizingTree && 'select-none',
          showingTransfers && 'hidden'
        )}
        data-testid="file-manager-view"
        onDragOver={(e) => {
          if (showingTransfers || offlineCachedMode || !c.listing) return;
          if (!e.dataTransfer.types.includes('Files')) return;
          e.preventDefault();
          c.setDragOver(true);
        }}
        onDragLeave={(e) => {
          if (e.currentTarget.contains(e.relatedTarget as Node)) return;
          c.setDragOver(false);
        }}
        onDrop={c.handleDrop}
      >
        {c.dragOver && !offlineCachedMode && (
          <div className="pointer-events-none absolute inset-0 z-30 flex items-center justify-center rounded-xl border-2 border-dashed border-primary bg-primary/10 backdrop-blur-[1px]">
            <div className="rounded-lg border bg-background px-4 py-3 text-xs font-medium text-foreground shadow-sm">
              {t('fm.drop_hint')}{' '}
              <span className="font-mono text-primary">{c.listing?.resolved_path}</span>
            </div>
          </div>
        )}

        <TransferStatusBanner
          offlineCachedMode={offlineCachedMode}
          cachedAt={c.cachedAt}
          onReconnect={onReconnect}
          transfers={transfers}
          onOpenTransfers={openTransfers}
        />

        {c.dirError && c.listing && (
          <div className="flex flex-col gap-2" data-testid="fs-dir-error">
            <ErrorFeedbackPanel error={c.dirError} compact />
            <div className="flex justify-end gap-2">
              <Button size="xs" variant="ghost" onClick={() => c.setDirError(null)}>
                {t('common.close')}
              </Button>
              <Button
                size="xs"
                variant="outline"
                disabled={c.busy}
                onClick={() => void c.loadDir(c.listing?.resolved_path || c.pathInput, c.page)}
              >
                <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
                {t('common.retry')}
              </Button>
            </div>
          </div>
        )}

        {c.inlineNoticeError && (
          <Alert variant="destructive" data-testid="fs-inline-error">
            <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
            <AlertDescription className="whitespace-pre-line">
              {c.inlineNoticeError}
            </AlertDescription>
            <AlertAction>
              <Button size="xs" variant="ghost" onClick={() => c.setInlineNoticeError('')}>
                {t('common.close')}
              </Button>
            </AlertAction>
          </Alert>
        )}

        {/* Workbench: Resizable Directory Tree + Main File & Preview Pane */}
        <div
          className="grid min-h-[320px] w-full flex-1 overflow-hidden bg-background"
          style={{
            gridTemplateColumns: c.treeOpen
              ? `${c.treeWidth}px 1px minmax(0, 1fr)`
              : 'minmax(0, 1fr)',
          }}
          data-testid="fs-workbench"
        >
          {c.treeOpen && (
            <>
              <RemoteFileTree
                siteId={site.id}
                currentPath={c.listing?.resolved_path || ''}
                listing={c.listing}
                busy={c.busy}
                offlineCachedMode={offlineCachedMode}
                fileRoots={fileRoots}
                quickPaths={effectiveQuickPaths}
                resolvedPathAliases={c.resolvedPathAliases}
                cachedDirs={c.cachedDirs}
                cachedFiles={c.cachedFiles}
                activeFilePath={c.activeFile?.resolved_path || null}
                treeError={c.treeError}
                onRetryTree={() => void c.handleRetryList()}
                onNavigate={(target) => c.navigateDirGuarded(target, 1)}
                onOpenCachedFile={(target) => c.openFileGuarded(target, 'bytes', 0, 1)}
                onReload={() => c.loadDir(c.listing?.resolved_path || c.pathInput, 1)}
              />
              <TooltipLabel content={t('fm.resize_tree_title')} side="right" touchBehavior="none">
                <SplitPaneSeparator
                  orientation="vertical"
                  aria-label={t('fm.resize_tree_aria')}
                  value={c.treeWidth}
                  min={MIN_TREE_WIDTH}
                  max={MAX_TREE_WIDTH}
                  step={16}
                  resizing={c.resizingTree}
                  data-testid="fs-tree-resize-handle"
                  onPointerDown={c.handleTreeResizePointerDown}
                  onValueChange={c.setPersistedTreeWidth}
                  onReset={c.resetTreeWidth}
                  className={cn(
                    'bg-border transition-colors hover:bg-primary/50',
                    c.resizingTree && 'bg-primary'
                  )}
                />
              </TooltipLabel>
            </>
          )}

          <div className="flex min-h-0 min-w-0 flex-col overflow-hidden pl-3">
            <FileManagerToolbar
              runtime={site.runtime}
              treeOpen={c.treeOpen}
              onToggleTree={() => c.setTreeOpen((v) => !v)}
              listing={c.listing}
              pathInput={c.pathInput}
              onPathInputChange={c.setPathInput}
              onNavigate={(p) => c.navigateDirGuarded(p, 1)}
              onRefresh={() => c.loadDir(c.listing?.resolved_path || c.pathInput, c.page)}
              busy={c.busy}
              refreshing={c.refreshingDir}
              offlineCachedMode={offlineCachedMode}
              cachedAt={c.cachedAt}
              onOpenMkdir={() => c.setMkdirModal(true)}
              onOpenNewFile={() => c.setNewFileModal(true)}
              uploadInputRef={c.uploadInputRef}
              onUploadChange={c.handleUploadChange}
              compactBreadcrumbs={c.compactBreadcrumbs}
              entryFilter={c.entryFilter}
              onEntryFilterChange={c.setEntryFilter}
              sortBy={c.sortBy}
              onChangeSortBy={(v) => {
                c.setSortBy(v);
                void c.loadDir(c.listing?.resolved_path || c.pathInput, 1, c.pageSize, v, c.order);
              }}
              order={c.order}
              onChangeOrder={(v) => {
                c.setOrder(v);
                void c.loadDir(c.listing?.resolved_path || c.pathInput, 1, c.pageSize, c.sortBy, v);
              }}
              pageSize={c.pageSize}
              onChangePageSize={(v) => {
                c.setPageSize(v);
                void c.loadDir(c.listing?.resolved_path || c.pathInput, 1, v, c.sortBy, c.order);
              }}
              selectedCount={c.selectedEntries.length}
              onBatchCopyToClipboard={() => c.stageClipboard('copy', c.selectedEntries, true)}
              onBatchCutToClipboard={() => c.stageClipboard('move', c.selectedEntries, true)}
              onOpenBatchArchive={
                supportsArchivePack ? () => c.openArchiveDialog(c.selectedEntries, true) : undefined
              }
              onOpenBatchDelete={() => {
                c.setBatchDeleteRecursive(false);
                c.setBatchDeleteModal(true);
              }}
              onClearSelection={() => c.setSelectedPaths(new Set())}
              clipboard={c.clipboard}
              onPasteClipboard={() => void c.pasteClipboardHere()}
              onClearClipboard={c.clearClipboard}
              transfers={transfers}
              onOpenTransferSettings={transfers ? () => c.setTransferSettingsOpen(true) : undefined}
              onOpenTransfers={openTransfers}
              onOpenTerminalAtPath={onOpenTerminalAtPath}
            />

            <div className="flex min-h-0 flex-1 overflow-hidden">
              {(!c.activeFile || !c.viewerMaximized) && (
                <FileEntriesTable
                  listing={c.listing}
                  currentPath={c.listing?.resolved_path || c.pathInput}
                  entries={c.displayedEntries}
                  entryFilter={c.entryFilter}
                  activeFilePath={c.activeFile?.resolved_path || null}
                  hasActiveFile={Boolean(c.activeFile)}
                  selectedPaths={c.selectedPaths}
                  allVisibleSelected={c.allVisibleSelected}
                  someVisibleSelected={c.someVisibleSelected}
                  sortBy={c.sortBy}
                  order={c.order}
                  busy={c.busy}
                  offlineCachedMode={offlineCachedMode}
                  cachedFilePathKeys={c.cachedFilePathKeys}
                  listError={c.listError}
                  listErrorPath={c.listErrorPath}
                  isCacheMiss={c.isCacheMiss}
                  retryingList={c.retryingList}
                  reconnecting={reconnecting}
                  onRetryList={() => void c.handleRetryList()}
                  onClearFilter={() => c.setEntryFilter('')}
                  onUpOneLevel={() =>
                    c.navigateDirGuarded(
                      getParentRemotePath(
                        c.listErrorPath || c.listing?.resolved_path || c.pathInput || '/'
                      ),
                      1
                    )
                  }
                  onReconnect={onReconnect}
                  onToggleSelectAll={c.toggleSelectAllVisible}
                  onToggleSelectEntry={c.toggleSelectEntry}
                  onToggleHeaderSort={c.toggleHeaderSort}
                  onOpenDir={(path) => c.navigateDirGuarded(path, 1)}
                  onOpenFile={(path) => c.openFileGuarded(path, c.readMode, 0, 1)}
                  onSaveToWorkspace={c.handleSaveDownloadToWorkspace}
                  onBrowserDownload={c.handleBrowserDownload}
                  onArchive={
                    supportsArchivePack ? (entry) => c.openArchiveDialog([entry], false) : undefined
                  }
                  onInspectArchive={
                    supportsArchivePack ? (entry) => c.openArchiveInspector(entry.path) : undefined
                  }
                  onCopy={c.openCopyDialog}
                  onStageClipboard={(mode, entry) => c.stageClipboard(mode, [entry], false)}
                  onRename={c.openRenameDialog}
                  onEditAttributes={c.openAttrDialog}
                  onDelete={(entry) => {
                    c.setDeleteTarget(entry);
                    c.setDeleteRecursive(false);
                  }}
                  onOpenSqliteInDatabase={onOpenSqliteInDatabase}
                  onOpenSqlInDatabase={onOpenSqlInDatabase}
                  onOpenTerminalAtPath={onOpenTerminalAtPath}
                  onPageChange={(nextPage) =>
                    c.listing && c.navigateDirGuarded(c.listing.resolved_path, nextPage)
                  }
                />
              )}

              {c.activeFile && (
                <FileViewerPanel
                  activeFile={c.activeFile}
                  activeFileWritable={
                    c.listing?.entries.find((item) =>
                      isSameRemotePath(item.path, c.activeFile!.resolved_path)
                    )?.writable
                  }
                  offlineCachedMode={offlineCachedMode}
                  cachedAt={c.activeFileCachedAt}
                  cachedChunks={c.cachedFileChunks}
                  activeCachedChunkId={c.activeCachedChunkId}
                  onSelectCachedChunk={c.selectCachedFileChunk}
                  readMode={c.readMode}
                  bytesChunkLimit={c.bytesChunkLimit}
                  linesChunkLimit={c.linesChunkLimit}
                  editing={c.editing}
                  editorText={c.editorText}
                  isEditorDirty={c.isEditorDirty}
                  viewerMaximized={c.viewerMaximized}
                  busy={c.busy}
                  loadingFile={c.loadingFile}
                  viewerError={c.viewerError}
                  onDismissViewerError={() => c.setViewerError('')}
                  onToggleMaximize={() => c.setViewerMaximized((v) => !v)}
                  onClose={() => c.guardUnsavedChanges(c.closeViewer)}
                  onSwitchReadMode={(mode) => {
                    c.setReadModePreference(mode);
                    if (c.activeFile) {
                      c.openFileGuarded(c.activeFile.resolved_path, mode, 0, 1);
                    }
                  }}
                  onTailFile={c.handleTailFile}
                  onStartEdit={c.handleStartEdit}
                  onEditorTextChange={c.setEditorText}
                  onSaveEdit={c.handleSaveEdit}
                  onCancelEdit={() =>
                    c.guardUnsavedChanges(() => {
                      c.setEditing(false);
                      c.setEditorText(c.activeFile?.content_text || '');
                    })
                  }
                  onLoadFirst={c.handleLoadFirstChunk}
                  onLoadPrev={c.handleLoadPrevChunk}
                  onLoadNext={c.handleLoadNextChunk}
                  onJumpChunk={c.handleJumpChunk}
                  onChangeChunkLimit={c.handleChangeChunkLimit}
                  onInspectArchive={supportsArchivePack ? c.openArchiveInspector : undefined}
                  onOpenSqlInDatabase={onOpenSqlInDatabase}
                />
              )}
            </div>
          </div>
        </div>

        <FileManagerDialogs
          busy={c.busy}
          resolvedPath={c.listing?.resolved_path || ''}
          activeFilePath={c.activeFile?.resolved_path}
          mkdirModal={c.mkdirModal}
          onMkdirModalChange={(open) => {
            c.setMkdirModal(open);
            if (!open) c.setMkdirError('');
          }}
          mkdirError={c.mkdirError}
          mkdirPath={c.mkdirPath}
          onMkdirPathChange={c.setMkdirPath}
          mkdirCreateParents={c.mkdirCreateParents}
          onMkdirCreateParentsChange={c.setMkdirCreateParents}
          onMkdirSubmit={c.handleMkdirSubmit}
          renameTarget={c.renameTarget}
          onCloseRename={() => {
            c.setRenameTarget(null);
            c.setRenameError('');
          }}
          renameError={c.renameError}
          renameNewPath={c.renameNewPath}
          onRenameNewPathChange={c.setRenameNewPath}
          renameOverwrite={c.renameOverwrite}
          onRenameOverwriteChange={c.setRenameOverwrite}
          onRenameSubmit={c.handleRenameSubmit}
          copyTarget={c.copyTarget}
          onCloseCopy={c.closeCopyDialog}
          copyError={c.copyError}
          copyNewPath={c.copyNewPath}
          onCopyNewPathChange={c.setCopyNewPath}
          copyOverwrite={c.copyOverwrite}
          onCopyOverwriteChange={c.setCopyOverwrite}
          copyCreateParents={c.copyCreateParents}
          onCopyCreateParentsChange={c.setCopyCreateParents}
          copyRecursive={c.copyRecursive}
          onCopyRecursiveChange={c.setCopyRecursive}
          onCopySubmit={c.handleCopySubmit}
          newFileModal={c.newFileModal}
          onNewFileModalChange={(open) => {
            c.setNewFileModal(open);
            if (!open) c.setNewFileError('');
          }}
          newFileError={c.newFileError}
          newFilePath={c.newFilePath}
          onNewFilePathChange={c.setNewFilePath}
          newFileContent={c.newFileContent}
          onNewFileContentChange={c.setNewFileContent}
          createParents={c.createParents}
          onCreateParentsChange={c.setCreateParents}
          onCreateFileSubmit={c.handleCreateFile}
          pendingDiscardOpen={Boolean(c.pendingDiscardAction)}
          onKeepEditing={() => c.setPendingDiscardAction(null)}
          onDiscardChanges={() => {
            const fn = c.pendingDiscardAction;
            c.setPendingDiscardAction(null);
            c.setEditing(false);
            fn?.();
          }}
          overwriteConfirm={c.overwriteConfirm}
          onCloseOverwriteConfirm={() => c.setOverwriteConfirm(null)}
          deleteTarget={c.deleteTarget}
          onCloseDeleteTarget={() => {
            c.setDeleteTarget(null);
            c.setDeleteError('');
          }}
          deleteError={c.deleteError}
          deleteRecursive={c.deleteRecursive}
          onDeleteRecursiveChange={c.setDeleteRecursive}
          onConfirmDelete={c.handleConfirmDelete}
          batchDeleteModal={c.batchDeleteModal}
          onBatchDeleteModalChange={c.setBatchDeleteModal}
          selectedEntries={c.selectedEntries}
          batchDeleteRecursive={c.batchDeleteRecursive}
          onBatchDeleteRecursiveChange={c.setBatchDeleteRecursive}
          onConfirmBatchDelete={c.handleConfirmBatchDelete}
          archiveTargets={c.archiveTargets}
          onCloseArchive={c.closeArchiveDialog}
          archiveError={c.archiveError}
          archiveOutput={c.archiveOutput}
          onArchiveOutputChange={c.setArchiveOutput}
          archiveLevel={c.archiveLevel}
          onArchiveLevelChange={c.setArchiveLevel}
          archivePassword={c.archivePassword}
          onArchivePasswordChange={c.setArchivePassword}
          archiveIncludeRoot={c.archiveIncludeRoot}
          onArchiveIncludeRootChange={c.setArchiveIncludeRoot}
          archiveOverwrite={c.archiveOverwrite}
          onArchiveOverwriteChange={c.setArchiveOverwrite}
          onArchiveSubmit={c.handleArchiveSubmit}
        />

        <FileAttributesDialog
          target={c.attrTarget}
          mode={c.attrMode}
          windowsReadOnly={c.attrWindowsReadOnly}
          mtime={c.attrMtime}
          atime={c.attrAtime}
          error={c.attrError}
          busy={c.busy}
          onModeChange={c.setAttrMode}
          onWindowsReadOnlyChange={c.setAttrWindowsReadOnly}
          onMtimeChange={c.setAttrMtime}
          onAtimeChange={c.setAttrAtime}
          onClose={c.closeAttrDialog}
          onSubmit={c.handleAttrSubmit}
        />

        <ArchiveInspectorDialog
          siteId={site.id}
          archivePath={c.archiveInspectPath}
          currentDir={c.listing?.resolved_path || c.pathInput || ''}
          onClose={c.closeArchiveInspector}
          onExtracted={async () => {
            await c.loadDir(c.listing?.resolved_path || c.pathInput, c.page);
          }}
        />

        {transfers && (
          <FileManagerTransferSettingsDialog
            transfers={transfers}
            open={c.transferSettingsOpen}
            onOpenChange={c.setTransferSettingsOpen}
            activeCarrier={site.traffic_profile?.request.carrier.type}
          />
        )}
      </div>
    </div>
  );
};
