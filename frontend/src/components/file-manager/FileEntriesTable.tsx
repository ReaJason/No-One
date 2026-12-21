import React, { useEffect, useState } from 'react';
import { createPortal } from 'react-dom';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Archive01Icon,
  ArchiveRestoreIcon,
  ArrowLeft01Icon,
  ArrowRight01Icon,
  CloudDownloadIcon,
  Copy01Icon,
  Copy02Icon,
  Database02Icon,
  Delete02Icon,
  Download01Icon,
  EyeIcon,
  Link01Icon,
  PencilEdit01Icon,
  RefreshIcon,
  ScissorIcon,
  SlidersHorizontalIcon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import type { AppError } from '@/api';
import { EmptyState } from '@/components/empty/EmptyState';
import { FilesWireframe } from '@/components/empty/EmptyWireframes';
import { FailedState } from '@/components/empty/FailedState';
import { FileTypeIcon, FolderIcon, inferFileTypeLabel } from '@/components/file-manager/FileIcons';
import { fmtSize, remotePathKey } from '@/components/file-manager/pathUtils';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Skeleton } from '@/components/ui/skeleton';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { pushToast } from '@/components/ui/toast';
import {
  DisabledTooltipWrapper,
  TooltipGroup,
  TooltipGroupStrip,
  TooltipLabel,
  TruncatedTooltip,
} from '@/components/ui/tooltip';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import { formatUnixMtime } from '@/lib/time';
import type { FsEntry, FsListResponse } from '@/types';

interface Props {
  listing: FsListResponse | null;
  currentPath?: string;
  entries: FsEntry[];
  entryFilter: string;
  activeFilePath: string | null;
  hasActiveFile: boolean;
  selectedPaths: Set<string>;
  allVisibleSelected: boolean;
  someVisibleSelected: boolean;
  sortBy: 'name' | 'size' | 'mtime';
  order: 'asc' | 'desc';
  busy: boolean;
  offlineCachedMode: boolean;
  cachedFilePathKeys?: ReadonlySet<string>;
  listError?: AppError | null;
  listErrorPath?: string | null;
  isCacheMiss?: boolean;
  retryingList?: boolean;
  reconnecting?: boolean;
  onRetryList?: () => void;
  onClearFilter?: () => void;
  onUpOneLevel?: () => void;
  onReconnect?: () => void;
  onToggleSelectAll: (checked: boolean) => void;
  onToggleSelectEntry: (path: string, checked: boolean) => void;
  onToggleHeaderSort: (field: 'name' | 'size' | 'mtime') => void;
  onOpenDir: (path: string) => void;
  onOpenFile: (path: string) => void;
  onSaveToWorkspace: (entry: FsEntry) => void;
  onBrowserDownload: (entry: FsEntry) => void;
  onArchive?: (entry: FsEntry) => void;
  onInspectArchive?: (entry: FsEntry) => void;
  onCopy?: (entry: FsEntry) => void;
  onStageClipboard?: (mode: 'copy' | 'move', entry: FsEntry) => void;
  onRename: (entry: FsEntry) => void;
  onEditAttributes: (entry: FsEntry) => void;
  onDelete: (entry: FsEntry) => void;
  onOpenSqliteInDatabase?: (remotePath: string) => void;
  onPageChange: (page: number) => void;
}

function isSqliteFilename(name: string): boolean {
  return /\.(?:db|sqlite|sqlite3)$/i.test(name);
}

function isZipFilename(name: string): boolean {
  return /\.zip$/i.test(name);
}

const SKELETON_NAME_WIDTHS = ['w-36', 'w-44', 'w-32', 'w-48', 'w-28', 'w-40'] as const;

export const FileEntriesTable: React.FC<Props> = ({
  listing,
  currentPath = '',
  entries,
  entryFilter,
  activeFilePath,
  hasActiveFile,
  selectedPaths,
  allVisibleSelected,
  someVisibleSelected,
  sortBy,
  order,
  busy,
  offlineCachedMode,
  cachedFilePathKeys,
  listError = null,
  listErrorPath = null,
  isCacheMiss = false,
  retryingList = false,
  reconnecting = false,
  onRetryList,
  onClearFilter,
  onUpOneLevel,
  onReconnect,
  onToggleSelectAll,
  onToggleSelectEntry,
  onToggleHeaderSort,
  onOpenDir,
  onOpenFile,
  onSaveToWorkspace,
  onBrowserDownload,
  onArchive,
  onInspectArchive,
  onCopy,
  onStageClipboard,
  onRename,
  onEditAttributes,
  onDelete,
  onOpenSqliteInDatabase,
  onPageChange,
}) => {
  const { t } = useI18n();
  const colSpan = hasActiveFile ? 4 : 7;
  const [contextMenu, setContextMenu] = useState<{
    x: number;
    y: number;
    entry: FsEntry;
  } | null>(null);

  useEffect(() => {
    if (!contextMenu) return;
    const close = () => setContextMenu(null);
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') close();
    };
    window.addEventListener('pointerdown', close);
    window.addEventListener('scroll', close, true);
    window.addEventListener('resize', close);
    window.addEventListener('keydown', onKeyDown);
    return () => {
      window.removeEventListener('pointerdown', close);
      window.removeEventListener('scroll', close, true);
      window.removeEventListener('resize', close);
      window.removeEventListener('keydown', onKeyDown);
    };
  }, [contextMenu]);

  function openContextMenu(event: React.MouseEvent, entry: FsEntry) {
    event.preventDefault();
    event.stopPropagation();
    const menuWidth = 208;
    const menuHeight = 248;
    setContextMenu({
      x: Math.max(8, Math.min(event.clientX, window.innerWidth - menuWidth - 8)),
      y: Math.max(8, Math.min(event.clientY, window.innerHeight - menuHeight - 8)),
      entry,
    });
  }

  function renderSortIndicator(field: 'name' | 'size' | 'mtime') {
    if (sortBy !== field) {
      return (
        <span aria-hidden="true" className="ml-1 opacity-30">
          ↕
        </span>
      );
    }
    return (
      <span aria-hidden="true" className="ml-1 text-primary">
        {order === 'asc' ? '↑' : '↓'}
      </span>
    );
  }

  function ariaSortFor(field: 'name' | 'size' | 'mtime'): 'ascending' | 'descending' | 'none' {
    if (sortBy !== field) return 'none';
    return order === 'asc' ? 'ascending' : 'descending';
  }

  return (
    <>
      <div
        className={cn(
          'flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden',
          hasActiveFile && 'border-r'
        )}
      >
        <ScrollArea orientation="both" className="min-h-0 flex-1" viewportClassName="pr-4 pb-4">
          <TooltipGroup side="top" sideOffset={4}>
            <Table
              data-testid="fs-entries-table"
              containerClassName="overflow-visible"
              className={cn(hasActiveFile && 'w-full table-fixed')}
            >
              <TableHeader className="sticky top-0 z-10 bg-background/95 backdrop-blur-xs">
                <TableRow className="hover:bg-transparent">
                  <TableHead className={cn(hasActiveFile ? 'w-8 pl-2 pr-1' : 'w-9 pl-3 pr-1')}>
                    <DisabledTooltipWrapper
                      reason={
                        offlineCachedMode
                          ? t('fm.offline_disabled_hint')
                          : entries.length === 0
                            ? t('fm.no_entries_to_select')
                            : undefined
                      }
                    >
                      <Checkbox
                        aria-label={t('fm.select_all_aria')}
                        data-testid="fs-select-all"
                        disabled={offlineCachedMode || entries.length === 0}
                        checked={allVisibleSelected}
                        indeterminate={someVisibleSelected}
                        onCheckedChange={(checked) => onToggleSelectAll(checked)}
                      />
                    </DisabledTooltipWrapper>
                  </TableHead>
                  <TableHead
                    aria-sort={ariaSortFor('name')}
                    className={cn(hasActiveFile ? 'w-auto' : 'min-w-36')}
                  >
                    <button
                      type="button"
                      data-testid="fs-sort-header-name"
                      disabled={busy}
                      onClick={() => onToggleHeaderSort('name')}
                      className="inline-flex items-center font-medium hover:text-foreground disabled:cursor-default"
                    >
                      {t('fm.col_name')}
                      {renderSortIndicator('name')}
                    </button>
                  </TableHead>
                  {!hasActiveFile && <TableHead className="w-20">{t('fm.col_type')}</TableHead>}
                  <TableHead
                    align="end"
                    aria-sort={ariaSortFor('size')}
                    className={cn(hasActiveFile ? 'w-20 px-2' : 'w-20')}
                  >
                    <button
                      type="button"
                      data-testid="fs-sort-header-size"
                      disabled={busy}
                      onClick={() => onToggleHeaderSort('size')}
                      className="inline-flex items-center font-medium hover:text-foreground disabled:cursor-default"
                    >
                      {t('fm.col_size')}
                      {renderSortIndicator('size')}
                    </button>
                  </TableHead>
                  {!hasActiveFile && (
                    <TableHead aria-sort={ariaSortFor('mtime')} className="w-36">
                      <button
                        type="button"
                        data-testid="fs-sort-header-mtime"
                        disabled={busy}
                        onClick={() => onToggleHeaderSort('mtime')}
                        className="inline-flex items-center font-medium hover:text-foreground disabled:cursor-default"
                      >
                        {t('fm.col_modified')}
                        {renderSortIndicator('mtime')}
                      </button>
                    </TableHead>
                  )}
                  {!hasActiveFile && <TableHead className="w-20">{t('fm.col_access')}</TableHead>}
                  <TableHead align="end" className={cn(hasActiveFile ? 'w-36 pe-2' : 'w-44 pe-3')}>
                    {t('fm.col_actions')}
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {entries.map((entry) => {
                  const isSelected = selectedPaths.has(entry.path);
                  const isActive = activeFilePath === entry.path;
                  const isFileCached =
                    entry.type !== 'dir' &&
                    Boolean(cachedFilePathKeys?.has(remotePathKey(entry.path)));
                  const canOpenFile = !busy && (!offlineCachedMode || isFileCached);
                  const typeLabel = inferFileTypeLabel(entry.name, entry.type, t);

                  return (
                    <TableRow
                      key={entry.path}
                      data-testid={`fs-entry-${entry.name}`}
                      data-state={isSelected || isActive ? 'selected' : undefined}
                      className={cn(
                        'transition-colors',
                        isActive && 'bg-sidebar-primary/10',
                        isSelected && !isActive && 'bg-muted/50'
                      )}
                      onDoubleClick={() => {
                        if (entry.type === 'dir') {
                          onOpenDir(entry.path);
                        } else if (canOpenFile) {
                          onOpenFile(entry.path);
                        }
                      }}
                      onContextMenu={(event) => openContextMenu(event, entry)}
                    >
                      <TableCell
                        className={cn(hasActiveFile ? 'w-8 pl-2 pr-1' : 'w-9 pl-3 pr-1')}
                        onDoubleClick={(e) => e.stopPropagation()}
                      >
                        <Checkbox
                          aria-label={t('fm.select_item_aria', { name: entry.name })}
                          data-testid={`fs-select-${entry.name}`}
                          disabled={offlineCachedMode}
                          checked={isSelected}
                          onCheckedChange={(checked) => onToggleSelectEntry(entry.path, checked)}
                        />
                      </TableCell>
                      <TableCell
                        className={cn(
                          'font-mono',
                          hasActiveFile ? 'min-w-0 overflow-hidden' : 'min-w-36 max-w-64'
                        )}
                      >
                        {entry.type === 'dir' ? (
                          <button
                            type="button"
                            className="inline-flex max-w-full items-center gap-2 py-1 text-left font-mono text-xs text-foreground transition-colors hover:text-primary"
                            onClick={() => onOpenDir(entry.path)}
                          >
                            <FolderIcon className="size-4 shrink-0" />
                            <span className="sr-only">{t('fm.open_dir_sr')}</span>
                            <TruncatedTooltip
                              focusable={false}
                              content={entry.name}
                              className="font-medium"
                            >
                              {entry.name}
                            </TruncatedTooltip>
                          </button>
                        ) : (
                          <button
                            type="button"
                            data-testid={`fs-name-btn-${entry.name}`}
                            disabled={!canOpenFile}
                            onClick={() => onOpenFile(entry.path)}
                            className="inline-flex max-w-full items-center gap-2 py-1 text-left font-mono text-xs text-foreground transition-colors hover:text-primary disabled:opacity-60"
                          >
                            {entry.type === 'symlink' ? (
                              <HugeiconsIcon
                                icon={Link01Icon}
                                strokeWidth={2}
                                className="size-4 shrink-0 text-sidebar-primary"
                              />
                            ) : (
                              <FileTypeIcon fileName={entry.name} className="size-4 shrink-0" />
                            )}
                            <span className="sr-only">{t('fm.open_file_sr')}</span>
                            <TruncatedTooltip
                              focusable={false}
                              content={
                                entry.symlink_target
                                  ? `${entry.name} -> ${entry.symlink_target}`
                                  : entry.name
                              }
                            >
                              {entry.name}
                              {entry.symlink_target ? (
                                <span className="text-muted-foreground">
                                  {' '}
                                  → {entry.symlink_target}
                                </span>
                              ) : null}
                            </TruncatedTooltip>
                          </button>
                        )}
                      </TableCell>
                      {!hasActiveFile && (
                        <TableCell className="text-[11px] text-muted-foreground">
                          {typeLabel}
                        </TableCell>
                      )}
                      <TableCell
                        align="end"
                        className={cn(
                          'whitespace-nowrap font-mono text-[11px] tabular-nums text-muted-foreground',
                          hasActiveFile && 'px-2'
                        )}
                      >
                        {fmtSize(entry.size, entry.type === 'dir')}
                      </TableCell>
                      {!hasActiveFile && (
                        <TableCell
                          className="font-mono text-[11px] tabular-nums text-muted-foreground"
                          data-testid={`fs-mtime-${entry.name}`}
                        >
                          {formatUnixMtime(entry.mtime)}
                        </TableCell>
                      )}
                      {!hasActiveFile && (
                        <TableCell className="font-mono text-[11px]">
                          {!entry.readable ? (
                            <span className="text-destructive">{t('fm.access_none')}</span>
                          ) : !entry.writable ? (
                            <span className="text-status-warn">RO</span>
                          ) : (
                            <span className="text-status-ok">R/W</span>
                          )}
                        </TableCell>
                      )}
                      <TableCell
                        align="end"
                        className={cn(hasActiveFile ? 'pe-2' : 'pe-3')}
                        onDoubleClick={(e) => e.stopPropagation()}
                      >
                        <TooltipGroupStrip className="flex items-center justify-end gap-1">
                          {entry.type !== 'dir' && (
                            <>
                              <TooltipLabel
                                content={
                                  offlineCachedMode && !isFileCached
                                    ? t('fm.cached_file_not_cached')
                                    : t('fm.view')
                                }
                                disabled={!hasActiveFile && !(offlineCachedMode && !isFileCached)}
                              >
                                <Button
                                  size={hasActiveFile ? 'icon-xs' : 'xs'}
                                  variant={isActive ? 'default' : 'outline'}
                                  aria-label={t('fm.view_item_aria', { name: entry.name })}
                                  data-testid={`fs-view-${entry.name}`}
                                  onClick={() => onOpenFile(entry.path)}
                                  disabled={!canOpenFile}
                                  className={hasActiveFile ? undefined : 'h-6 px-2'}
                                >
                                  <HugeiconsIcon
                                    icon={EyeIcon}
                                    strokeWidth={2}
                                    data-icon={hasActiveFile ? undefined : 'inline-start'}
                                  />
                                  {!hasActiveFile &&
                                    (offlineCachedMode && isFileCached
                                      ? t('fm.cached_badge')
                                      : t('fm.view'))}
                                </Button>
                              </TooltipLabel>
                              {onOpenSqliteInDatabase && isSqliteFilename(entry.name) && (
                                <TooltipLabel content={t('fm.open_in_database')}>
                                  <Button
                                    size="icon-xs"
                                    variant="ghost"
                                    aria-label={t('fm.open_in_database_aria', { name: entry.name })}
                                    data-testid={`fs-open-db-${entry.name}`}
                                    onClick={() => onOpenSqliteInDatabase(entry.path)}
                                  >
                                    <HugeiconsIcon
                                      icon={Database02Icon}
                                      strokeWidth={2}
                                      className="text-primary"
                                    />
                                  </Button>
                                </TooltipLabel>
                              )}
                              {onInspectArchive && isZipFilename(entry.name) && (
                                <TooltipLabel content={t('fm.archive_inspect_action')}>
                                  <Button
                                    size="icon-xs"
                                    variant="ghost"
                                    aria-label={t('fm.archive_inspect_aria', { name: entry.name })}
                                    data-testid={`fs-inspect-archive-${entry.name}`}
                                    onClick={() => onInspectArchive(entry)}
                                    disabled={busy || offlineCachedMode}
                                  >
                                    <HugeiconsIcon
                                      icon={ArchiveRestoreIcon}
                                      strokeWidth={2}
                                      className="text-primary"
                                    />
                                  </Button>
                                </TooltipLabel>
                              )}
                              <TooltipLabel content={t('fm.save_workspace_title')}>
                                <Button
                                  size="icon-xs"
                                  variant="ghost"
                                  aria-label={t('fm.save_workspace_aria', { name: entry.name })}
                                  data-testid={`fs-save-dl-${entry.name}`}
                                  onClick={() => onSaveToWorkspace(entry)}
                                  disabled={offlineCachedMode}
                                >
                                  <HugeiconsIcon icon={CloudDownloadIcon} strokeWidth={2} />
                                </Button>
                              </TooltipLabel>
                              <TooltipLabel content={t('fm.download_browser_title')}>
                                <Button
                                  size="icon-xs"
                                  variant="ghost"
                                  aria-label={t('fm.download_item_aria', { name: entry.name })}
                                  data-testid={`fs-download-${entry.name}`}
                                  onClick={() => onBrowserDownload(entry)}
                                  disabled={offlineCachedMode}
                                >
                                  <HugeiconsIcon icon={Download01Icon} strokeWidth={2} />
                                </Button>
                              </TooltipLabel>
                            </>
                          )}
                          {onArchive && (
                            <TooltipLabel content={t('fm.archive_action')}>
                              <Button
                                size="icon-xs"
                                variant="ghost"
                                aria-label={t('fm.archive_item_aria', { name: entry.name })}
                                data-testid={`fs-archive-${entry.name}`}
                                onClick={() => onArchive(entry)}
                                disabled={busy || offlineCachedMode}
                              >
                                <HugeiconsIcon icon={Archive01Icon} strokeWidth={2} />
                              </Button>
                            </TooltipLabel>
                          )}
                          <TooltipLabel content={t('fm.copy_path')}>
                            <Button
                              size="icon-xs"
                              variant="ghost"
                              aria-label={t('fm.copy_path')}
                              data-testid={`fs-copy-path-${entry.name}`}
                              onClick={async () => {
                                if (await copyText(entry.path)) {
                                  pushToast(t('fm.toast_copied_path'), 'success');
                                }
                              }}
                            >
                              <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
                            </Button>
                          </TooltipLabel>
                          {onCopy && (
                            <TooltipLabel content={t('fm.copy_action')}>
                              <Button
                                size="icon-xs"
                                variant="ghost"
                                aria-label={t('fm.copy_item_aria', { name: entry.name })}
                                data-testid={`fs-copy-${entry.name}`}
                                onClick={() => onCopy(entry)}
                                disabled={busy || offlineCachedMode}
                              >
                                <HugeiconsIcon icon={Copy02Icon} strokeWidth={2} />
                              </Button>
                            </TooltipLabel>
                          )}
                          <TooltipLabel content={t('fm.rename_move')}>
                            <Button
                              size="icon-xs"
                              variant="ghost"
                              aria-label={t('fm.rename_item_aria', { name: entry.name })}
                              data-testid={`fs-rename-${entry.name}`}
                              onClick={() => onRename(entry)}
                              disabled={busy || offlineCachedMode}
                            >
                              <HugeiconsIcon icon={PencilEdit01Icon} strokeWidth={2} />
                            </Button>
                          </TooltipLabel>
                          <TooltipLabel content={t('common.delete')}>
                            <Button
                              size="icon-xs"
                              variant="destructive-ghost"
                              aria-label={t('fm.delete_item_aria', { name: entry.name })}
                              data-testid={`fs-delete-${entry.name}`}
                              onClick={() => onDelete(entry)}
                              disabled={busy || offlineCachedMode}
                            >
                              <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} />
                            </Button>
                          </TooltipLabel>
                        </TooltipGroupStrip>
                      </TableCell>
                    </TableRow>
                  );
                })}
                {!listing &&
                  busy &&
                  SKELETON_NAME_WIDTHS.map((widthClass, idx) => (
                    <TableRow key={`fs-skel-${idx}`} className="hover:bg-transparent">
                      <TableCell className={cn(hasActiveFile ? 'w-8 pl-2 pr-1' : 'w-9 pl-3 pr-1')}>
                        <Skeleton className="size-4 rounded-xs" />
                      </TableCell>
                      <TableCell>
                        <Skeleton className={cn('h-4', widthClass)} />
                      </TableCell>
                      {!hasActiveFile && (
                        <TableCell>
                          <Skeleton className="h-3.5 w-12" />
                        </TableCell>
                      )}
                      <TableCell align="end" className={cn(hasActiveFile && 'px-2')}>
                        <Skeleton className="ms-auto h-3.5 w-12" />
                      </TableCell>
                      {!hasActiveFile && (
                        <TableCell>
                          <Skeleton className="h-3.5 w-24" />
                        </TableCell>
                      )}
                      {!hasActiveFile && (
                        <TableCell>
                          <Skeleton className="h-3.5 w-8" />
                        </TableCell>
                      )}
                      <TableCell align="end" className={cn(hasActiveFile ? 'pe-2' : 'pe-3')}>
                        <Skeleton className={cn('ms-auto h-5', hasActiveFile ? 'w-16' : 'w-20')} />
                      </TableCell>
                    </TableRow>
                  ))}
                {!busy && listError?.category === 'permission_denied' && (
                  <TableRow className="hover:bg-transparent">
                    <TableCell colSpan={colSpan} className="p-0">
                      <EmptyState
                        size="page"
                        picture={<FilesWireframe accent={false} locked />}
                        title={t('empty.fm_no_read', { path: listErrorPath || currentPath })}
                        description={t('empty.fm_no_read_desc')}
                        actions={
                          onUpOneLevel
                            ? [
                                {
                                  label: t('empty.fm_up_one_level'),
                                  onClick: onUpOneLevel,
                                  variant: 'ghost',
                                },
                              ]
                            : undefined
                        }
                      />
                    </TableCell>
                  </TableRow>
                )}
                {!listing && !busy && isCacheMiss && (
                  <TableRow className="hover:bg-transparent">
                    <TableCell colSpan={colSpan} className="p-0">
                      <EmptyState
                        size="page"
                        icon={{ name: 'offline', tone: 'accent' }}
                        title={t('empty.fm_cache_miss')}
                        description={t('empty.fm_cache_miss_desc')}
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
                    </TableCell>
                  </TableRow>
                )}
                {!listing &&
                  !busy &&
                  !isCacheMiss &&
                  listError &&
                  listError.category !== 'permission_denied' && (
                    <TableRow className="hover:bg-transparent">
                      <TableCell colSpan={colSpan} className="p-0">
                        <FailedState
                          size="page"
                          error={listError}
                          title={t('empty.fm_failed')}
                          reassurance={t('empty.fm_failed_safe')}
                          onRetry={onRetryList}
                          retrying={retryingList}
                        />
                      </TableCell>
                    </TableRow>
                  )}
                {listing && entries.length === 0 && listError?.category !== 'permission_denied' && (
                  <TableRow className="hover:bg-transparent">
                    <TableCell colSpan={colSpan} className="p-0">
                      {entryFilter.trim() ? (
                        <EmptyState
                          size="page"
                          data-testid="fs-empty-dir"
                          announce
                          icon={{ name: 'search', tone: 'accent' }}
                          title={t('fm.empty_filter', { query: entryFilter.trim() })}
                          description={t('empty.fm_filter_desc')}
                          actions={
                            onClearFilter
                              ? [
                                  {
                                    label: t('empty.clear_filter'),
                                    onClick: onClearFilter,
                                    variant: 'secondary',
                                  },
                                ]
                              : undefined
                          }
                        />
                      ) : (
                        <EmptyState
                          size="page"
                          data-testid="fs-empty-dir"
                          icon={{ name: 'folder', tone: 'neutral' }}
                          title={t('fm.empty_dir')}
                        />
                      )}
                    </TableCell>
                  </TableRow>
                )}
              </TableBody>
            </Table>
          </TooltipGroup>
        </ScrollArea>

        {/* Fixed Footer Pagination */}
        {listing && (
          <div className="flex shrink-0 items-center justify-between gap-2 pt-2">
            <span
              className="font-mono text-[11px] tabular-nums text-muted-foreground"
              data-testid="fs-page-info"
            >
              {t('common.page_label', { page: listing.page })} · {listing.page_size}{' '}
              {t('common.per_page')} · {listing.total} {t('common.total')}
            </span>
            <div className="flex items-center gap-2">
              <Button
                size="xs"
                variant="ghost"
                data-testid="fs-prev-page"
                disabled={busy || offlineCachedMode || listing.page <= 1}
                onClick={() => onPageChange(listing.page - 1)}
              >
                <HugeiconsIcon icon={ArrowLeft01Icon} strokeWidth={2} data-icon="inline-start" />
                {t('common.previous')}
              </Button>
              <Button
                size="xs"
                variant="ghost"
                data-testid="fs-next-page"
                disabled={busy || offlineCachedMode || !listing.has_more}
                onClick={() => onPageChange(listing.page + 1)}
              >
                {t('common.next')}
                <HugeiconsIcon icon={ArrowRight01Icon} strokeWidth={2} data-icon="inline-end" />
              </Button>
            </div>
          </div>
        )}
      </div>
      {contextMenu &&
        createPortal(
          <div
            role="menu"
            aria-label={t('fm.context_menu_label')}
            data-testid="fs-context-menu"
            className="fixed z-50 flex min-w-52 flex-col gap-1 rounded-lg border border-border bg-popover p-2 text-popover-foreground shadow-lg"
            style={{ left: contextMenu.x, top: contextMenu.y }}
            onContextMenu={(event) => event.preventDefault()}
            onPointerDown={(event) => event.stopPropagation()}
          >
            {contextMenu.entry.type !== 'dir' && (
              <button
                type="button"
                role="menuitem"
                data-testid="fs-context-open"
                className="flex items-center gap-2 rounded-md px-2 py-1 text-left text-xs hover:bg-accent disabled:pointer-events-none disabled:opacity-50"
                disabled={
                  busy ||
                  (offlineCachedMode &&
                    !cachedFilePathKeys?.has(remotePathKey(contextMenu.entry.path)))
                }
                onClick={() => {
                  const entry = contextMenu.entry;
                  setContextMenu(null);
                  onOpenFile(entry.path);
                }}
              >
                <HugeiconsIcon icon={EyeIcon} strokeWidth={2} className="size-4" />
                {t('fm.view')}
              </button>
            )}
            {contextMenu.entry.type !== 'dir' &&
              onOpenSqliteInDatabase &&
              isSqliteFilename(contextMenu.entry.name) && (
                <button
                  type="button"
                  role="menuitem"
                  data-testid="fs-context-open-db"
                  className="flex items-center gap-2 rounded-md px-2 py-1 text-left text-xs text-primary hover:bg-accent"
                  onClick={() => {
                    const entry = contextMenu.entry;
                    setContextMenu(null);
                    onOpenSqliteInDatabase(entry.path);
                  }}
                >
                  <HugeiconsIcon icon={Database02Icon} strokeWidth={2} className="size-4" />
                  {t('fm.open_in_database')}
                </button>
              )}
            {contextMenu.entry.type !== 'dir' &&
              onInspectArchive &&
              isZipFilename(contextMenu.entry.name) && (
                <button
                  type="button"
                  role="menuitem"
                  data-testid="fs-context-inspect-archive"
                  className="flex items-center gap-2 rounded-md px-2 py-1 text-left text-xs text-primary hover:bg-accent disabled:pointer-events-none disabled:opacity-50"
                  disabled={busy || offlineCachedMode}
                  onClick={() => {
                    const entry = contextMenu.entry;
                    setContextMenu(null);
                    onInspectArchive(entry);
                  }}
                >
                  <HugeiconsIcon icon={ArchiveRestoreIcon} strokeWidth={2} className="size-4" />
                  {t('fm.archive_inspect_action')}
                </button>
              )}
            <button
              type="button"
              role="menuitem"
              data-testid="fs-context-attributes"
              className="flex items-center gap-2 rounded-md px-2 py-1 text-left text-xs hover:bg-accent disabled:pointer-events-none disabled:opacity-50"
              disabled={busy || offlineCachedMode}
              onClick={() => {
                const entry = contextMenu.entry;
                setContextMenu(null);
                onEditAttributes(entry);
              }}
            >
              <HugeiconsIcon icon={SlidersHorizontalIcon} strokeWidth={2} className="size-4" />
              {t('fm.attr_title')}
            </button>
            {onArchive && (
              <button
                type="button"
                role="menuitem"
                data-testid="fs-context-archive"
                className="flex items-center gap-2 rounded-md px-2 py-1 text-left text-xs hover:bg-accent disabled:pointer-events-none disabled:opacity-50"
                disabled={busy || offlineCachedMode}
                onClick={() => {
                  const entry = contextMenu.entry;
                  setContextMenu(null);
                  onArchive(entry);
                }}
              >
                <HugeiconsIcon icon={Archive01Icon} strokeWidth={2} className="size-4" />
                {t('fm.archive_action')}
              </button>
            )}
            <button
              type="button"
              role="menuitem"
              data-testid="fs-context-copy-path"
              className="flex items-center gap-2 rounded-md px-2 py-1 text-left text-xs hover:bg-accent"
              onClick={async () => {
                const entry = contextMenu.entry;
                setContextMenu(null);
                if (await copyText(entry.path)) {
                  pushToast(t('fm.toast_copied_path'), 'success');
                }
              }}
            >
              <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} className="size-4" />
              {t('fm.copy_path')}
            </button>
            {onCopy && (
              <button
                type="button"
                role="menuitem"
                data-testid="fs-context-copy-item"
                className="flex items-center gap-2 rounded-md px-2 py-1 text-left text-xs hover:bg-accent disabled:pointer-events-none disabled:opacity-50"
                disabled={busy || offlineCachedMode}
                onClick={() => {
                  const entry = contextMenu.entry;
                  setContextMenu(null);
                  onCopy(entry);
                }}
              >
                <HugeiconsIcon icon={Copy02Icon} strokeWidth={2} className="size-4" />
                {t('fm.copy_action')}
              </button>
            )}
            {onStageClipboard && (
              <>
                <button
                  type="button"
                  role="menuitem"
                  data-testid="fs-context-clipboard-copy"
                  className="flex items-center gap-2 rounded-md px-2 py-1 text-left text-xs hover:bg-accent disabled:pointer-events-none disabled:opacity-50"
                  disabled={busy || offlineCachedMode}
                  onClick={() => {
                    const entry = contextMenu.entry;
                    setContextMenu(null);
                    onStageClipboard('copy', entry);
                  }}
                >
                  <HugeiconsIcon icon={Copy02Icon} strokeWidth={2} className="size-4" />
                  {t('fm.clipboard_copy')}
                </button>
                <button
                  type="button"
                  role="menuitem"
                  data-testid="fs-context-clipboard-move"
                  className="flex items-center gap-2 rounded-md px-2 py-1 text-left text-xs hover:bg-accent disabled:pointer-events-none disabled:opacity-50"
                  disabled={busy || offlineCachedMode}
                  onClick={() => {
                    const entry = contextMenu.entry;
                    setContextMenu(null);
                    onStageClipboard('move', entry);
                  }}
                >
                  <HugeiconsIcon icon={ScissorIcon} strokeWidth={2} className="size-4" />
                  {t('fm.clipboard_cut')}
                </button>
              </>
            )}
            <button
              type="button"
              role="menuitem"
              data-testid="fs-context-rename"
              className="flex items-center gap-2 rounded-md px-2 py-1 text-left text-xs hover:bg-accent disabled:pointer-events-none disabled:opacity-50"
              disabled={busy || offlineCachedMode}
              onClick={() => {
                const entry = contextMenu.entry;
                setContextMenu(null);
                onRename(entry);
              }}
            >
              <HugeiconsIcon icon={PencilEdit01Icon} strokeWidth={2} className="size-4" />
              {t('fm.rename_move')}
            </button>
            <button
              type="button"
              role="menuitem"
              data-testid="fs-context-delete"
              className="flex items-center gap-2 rounded-md px-2 py-1 text-left text-xs text-destructive hover:bg-destructive/10 disabled:pointer-events-none disabled:opacity-50"
              disabled={busy || offlineCachedMode}
              onClick={() => {
                const entry = contextMenu.entry;
                setContextMenu(null);
                onDelete(entry);
              }}
            >
              <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} className="size-4" />
              {t('common.delete')}
            </button>
          </div>,
          document.body
        )}
    </>
  );
};
