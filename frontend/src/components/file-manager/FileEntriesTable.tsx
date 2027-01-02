import React, { useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Archive01Icon,
  ArchiveRestoreIcon,
  ArrowLeft01Icon,
  ArrowRight01Icon,
  CloudDownloadIcon,
  CommandLineIcon,
  Copy01Icon,
  Copy02Icon,
  Database02Icon,
  Delete02Icon,
  Download01Icon,
  EyeIcon,
  Link01Icon,
  MoreHorizontalIcon,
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
import { hasKnownPermissionMode } from '@/components/file-manager/fileAttributes';
import { fmtSize, remotePathKey } from '@/components/file-manager/pathUtils';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import {
  FloatingContextMenu,
  FloatingContextMenuItem,
  FloatingContextMenuSeparator,
} from '@/components/ui/context-menu';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { MiddleTruncate } from '@/components/ui/middle-truncate';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Skeleton } from '@/components/ui/skeleton';
import { Spinner } from '@/components/ui/spinner';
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
  onOpenSqlInDatabase?: (remotePath: string) => void;
  onOpenTerminalAtPath?: (dirPath: string) => void;
  onPageChange: (page: number) => void;
}

function isSqliteFilename(name: string): boolean {
  return /\.(?:db|sqlite|sqlite3)$/i.test(name);
}

function isSqlFilename(name: string): boolean {
  return /\.(?:sql|ddl)$/i.test(name);
}

function isZipFilename(name: string): boolean {
  return /\.zip$/i.test(name);
}

function computeExtensionTailChars(name: string): number {
  const dot = name.lastIndexOf('.');
  if (dot > 0 && dot < name.length - 1) {
    const extLen = name.length - dot;
    if (extLen <= 12) return Math.max(12, extLen + 6);
  }
  return 12;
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
  onOpenSqlInDatabase,
  onOpenTerminalAtPath,
  onPageChange,
}) => {
  const { t } = useI18n();
  const colSpan = hasActiveFile ? 4 : 7;
  const [contextMenu, setContextMenu] = useState<{
    x: number;
    y: number;
    entry: FsEntry;
  } | null>(null);

  function openContextMenu(event: React.MouseEvent, entry: FsEntry) {
    event.preventDefault();
    event.stopPropagation();
    setContextMenu({
      x: event.clientX,
      y: event.clientY,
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
              className="w-full"
            >
              <TableHeader className="sticky top-0 z-10 bg-background/95 backdrop-blur-xs">
                <TableRow className="hover:bg-transparent">
                  <TableHead
                    className={cn(
                      'w-px whitespace-nowrap',
                      hasActiveFile ? 'pl-2 pr-1' : 'pl-3 pr-1'
                    )}
                  >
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
                    className="w-full min-w-[180px] max-w-0"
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
                  {!hasActiveFile && (
                    <TableHead className="w-px whitespace-nowrap">{t('fm.col_type')}</TableHead>
                  )}
                  <TableHead
                    align="end"
                    aria-sort={ariaSortFor('size')}
                    className={cn('w-px whitespace-nowrap', hasActiveFile && 'px-2')}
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
                    <TableHead aria-sort={ariaSortFor('mtime')} className="w-px whitespace-nowrap">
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
                  {!hasActiveFile && (
                    <TableHead className="w-px whitespace-nowrap">{t('fm.col_access')}</TableHead>
                  )}
                  <TableHead
                    align="end"
                    className={cn('w-px whitespace-nowrap', hasActiveFile ? 'pe-2' : 'pe-3')}
                  >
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
                        className={cn(
                          'w-px whitespace-nowrap',
                          hasActiveFile ? 'pl-2 pr-1' : 'pl-3 pr-1'
                        )}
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
                      <TableCell className="w-full min-w-[180px] max-w-0 overflow-hidden font-mono">
                        {entry.type === 'dir' ? (
                          <button
                            type="button"
                            className="inline-flex w-full min-w-0 max-w-full items-center gap-2 py-1 text-left font-mono text-xs text-foreground transition-colors hover:text-primary"
                            onClick={() => onOpenDir(entry.path)}
                          >
                            <FolderIcon className="size-4 shrink-0" />
                            <span className="sr-only">{t('fm.open_dir_sr')}</span>
                            <MiddleTruncate
                              text={entry.name}
                              tailChars={12}
                              className="min-w-0 font-medium"
                            />
                          </button>
                        ) : (
                          <button
                            type="button"
                            data-testid={`fs-name-btn-${entry.name}`}
                            disabled={!canOpenFile}
                            onClick={() => onOpenFile(entry.path)}
                            className="inline-flex w-full min-w-0 max-w-full items-center gap-2 py-1 text-left font-mono text-xs text-foreground transition-colors hover:text-primary disabled:opacity-60"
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
                            {entry.symlink_target ? (
                              <TruncatedTooltip
                                focusable={false}
                                className="min-w-0"
                                content={`${entry.name} -> ${entry.symlink_target}`}
                              >
                                {entry.name}
                                <span className="text-muted-foreground">
                                  {' '}
                                  → {entry.symlink_target}
                                </span>
                              </TruncatedTooltip>
                            ) : (
                              <MiddleTruncate
                                text={entry.name}
                                tailChars={computeExtensionTailChars(entry.name)}
                                className="min-w-0"
                              />
                            )}
                          </button>
                        )}
                      </TableCell>
                      {!hasActiveFile && (
                        <TableCell className="w-px whitespace-nowrap text-2xs text-muted-foreground">
                          {typeLabel}
                        </TableCell>
                      )}
                      <TableCell
                        align="end"
                        className={cn(
                          'w-px whitespace-nowrap font-mono text-2xs tabular-nums text-muted-foreground',
                          hasActiveFile && 'px-2'
                        )}
                      >
                        {fmtSize(entry.size, entry.type === 'dir')}
                      </TableCell>
                      {!hasActiveFile && (
                        <TableCell
                          className="w-px whitespace-nowrap font-mono text-2xs tabular-nums text-muted-foreground"
                          data-testid={`fs-mtime-${entry.name}`}
                        >
                          {formatUnixMtime(entry.mtime)}
                        </TableCell>
                      )}
                      {!hasActiveFile && (
                        <TableCell className="w-px whitespace-nowrap font-mono text-2xs">
                          {!entry.readable ? (
                            <span className="text-destructive">{t('fm.access_none')}</span>
                          ) : !hasKnownPermissionMode(entry.mode) ? (
                            !entry.writable ? (
                              <TooltipLabel content={t('fm.access_ro_windows_tooltip')}>
                                <span className="cursor-help text-status-warn">RO</span>
                              </TooltipLabel>
                            ) : (
                              <TooltipLabel content={t('fm.access_acl_tooltip')}>
                                <span className="cursor-help text-muted-foreground">ACL</span>
                              </TooltipLabel>
                            )
                          ) : !entry.writable ? (
                            <span className="text-status-warn">RO</span>
                          ) : (
                            <span className="text-status-ok">R/W</span>
                          )}
                        </TableCell>
                      )}
                      <TableCell
                        align="end"
                        className={cn('w-px whitespace-nowrap', hasActiveFile ? 'pe-2' : 'pe-3')}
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
                          <DropdownMenu>
                            <TooltipLabel content={t('fm.more_actions')}>
                              <DropdownMenuTrigger
                                render={
                                  <Button
                                    size="icon-xs"
                                    variant="ghost"
                                    aria-label={t('fm.more_actions_item_aria', {
                                      name: entry.name,
                                    })}
                                    data-testid={`fs-more-${entry.name}`}
                                  />
                                }
                              >
                                <HugeiconsIcon icon={MoreHorizontalIcon} strokeWidth={2} />
                              </DropdownMenuTrigger>
                            </TooltipLabel>
                            <DropdownMenuContent align="end" className="w-max min-w-44">
                              {entry.type !== 'dir' &&
                                onOpenSqliteInDatabase &&
                                isSqliteFilename(entry.name) && (
                                  <DropdownMenuItem
                                    data-testid={`fs-open-db-${entry.name}`}
                                    onClick={() => onOpenSqliteInDatabase(entry.path)}
                                  >
                                    <HugeiconsIcon
                                      icon={Database02Icon}
                                      strokeWidth={2}
                                      className="text-primary"
                                    />
                                    {t('fm.open_in_database')}
                                  </DropdownMenuItem>
                                )}
                              {entry.type !== 'dir' &&
                                onOpenSqlInDatabase &&
                                isSqlFilename(entry.name) && (
                                  <DropdownMenuItem
                                    data-testid={`fs-open-sql-${entry.name}`}
                                    onClick={() => onOpenSqlInDatabase(entry.path)}
                                  >
                                    <HugeiconsIcon
                                      icon={Database02Icon}
                                      strokeWidth={2}
                                      className="text-primary"
                                    />
                                    {t('db.open_in_database_query')}
                                  </DropdownMenuItem>
                                )}
                              {entry.type !== 'dir' &&
                                onInspectArchive &&
                                isZipFilename(entry.name) && (
                                  <DropdownMenuItem
                                    data-testid={`fs-inspect-archive-${entry.name}`}
                                    disabled={busy || offlineCachedMode}
                                    onClick={() => onInspectArchive(entry)}
                                  >
                                    <HugeiconsIcon
                                      icon={ArchiveRestoreIcon}
                                      strokeWidth={2}
                                      className="text-primary"
                                    />
                                    {t('fm.archive_inspect_action')}
                                  </DropdownMenuItem>
                                )}
                              {entry.type !== 'dir' && (
                                <DropdownMenuItem
                                  data-testid={`fs-save-dl-${entry.name}`}
                                  disabled={offlineCachedMode}
                                  onClick={() => onSaveToWorkspace(entry)}
                                >
                                  <HugeiconsIcon icon={CloudDownloadIcon} strokeWidth={2} />
                                  {t('fm.save_workspace_title')}
                                </DropdownMenuItem>
                              )}
                              {onArchive && (
                                <DropdownMenuItem
                                  data-testid={`fs-archive-${entry.name}`}
                                  disabled={busy || offlineCachedMode}
                                  onClick={() => onArchive(entry)}
                                >
                                  <HugeiconsIcon icon={Archive01Icon} strokeWidth={2} />
                                  {t('fm.archive_action')}
                                </DropdownMenuItem>
                              )}
                              <DropdownMenuItem
                                data-testid={`fs-copy-path-${entry.name}`}
                                onClick={async () => {
                                  if (await copyText(entry.path)) {
                                    pushToast(t('fm.toast_copied_path'), 'success');
                                  }
                                }}
                              >
                                <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
                                {t('fm.copy_path')}
                              </DropdownMenuItem>
                              {onCopy && (
                                <DropdownMenuItem
                                  data-testid={`fs-copy-${entry.name}`}
                                  disabled={busy || offlineCachedMode}
                                  onClick={() => onCopy(entry)}
                                >
                                  <HugeiconsIcon icon={Copy02Icon} strokeWidth={2} />
                                  {t('fm.copy_action')}
                                </DropdownMenuItem>
                              )}
                              <DropdownMenuItem
                                data-testid={`fs-rename-${entry.name}`}
                                disabled={busy || offlineCachedMode}
                                onClick={() => onRename(entry)}
                              >
                                <HugeiconsIcon icon={PencilEdit01Icon} strokeWidth={2} />
                                {t('fm.rename_move')}
                              </DropdownMenuItem>
                              <DropdownMenuItem
                                data-testid={`fs-attr-${entry.name}`}
                                disabled={busy || offlineCachedMode}
                                onClick={() => onEditAttributes(entry)}
                              >
                                <HugeiconsIcon icon={SlidersHorizontalIcon} strokeWidth={2} />
                                {t('fm.attr_title')}
                              </DropdownMenuItem>
                              <DropdownMenuSeparator />
                              <DropdownMenuItem
                                variant="destructive"
                                data-testid={`fs-delete-${entry.name}`}
                                disabled={busy || offlineCachedMode}
                                onClick={() => onDelete(entry)}
                              >
                                <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} />
                                {t('common.delete')}
                              </DropdownMenuItem>
                            </DropdownMenuContent>
                          </DropdownMenu>
                        </TooltipGroupStrip>
                      </TableCell>
                    </TableRow>
                  );
                })}
                {!listing && busy && (
                  <>
                    <TableRow className="hover:bg-transparent">
                      <TableCell colSpan={colSpan} className="py-2">
                        <div
                          role="status"
                          aria-busy="true"
                          data-testid="fs-loading-status"
                          className="flex items-center gap-2 text-xs text-muted-foreground"
                        >
                          <Spinner className="size-3" />
                          <span>{t('fm.loading_entries')}</span>
                        </div>
                      </TableCell>
                    </TableRow>
                    {SKELETON_NAME_WIDTHS.map((widthClass, idx) => (
                      <TableRow key={`fs-skel-${idx}`} className="hover:bg-transparent">
                        <TableCell
                          className={cn(hasActiveFile ? 'w-8 pl-2 pr-1' : 'w-9 pl-3 pr-1')}
                        >
                          <Skeleton className="size-4 rounded-xs" />
                        </TableCell>
                        <TableCell>
                          <Skeleton className={cn('h-4', widthClass)} />
                        </TableCell>
                        {!hasActiveFile && (
                          <TableCell>
                            <Skeleton className="h-4 w-12" />
                          </TableCell>
                        )}
                        <TableCell align="end" className={cn(hasActiveFile && 'px-2')}>
                          <Skeleton className="ms-auto h-4 w-12" />
                        </TableCell>
                        {!hasActiveFile && (
                          <TableCell>
                            <Skeleton className="h-4 w-24" />
                          </TableCell>
                        )}
                        {!hasActiveFile && (
                          <TableCell>
                            <Skeleton className="h-4 w-8" />
                          </TableCell>
                        )}
                        <TableCell align="end" className={cn(hasActiveFile ? 'pe-2' : 'pe-3')}>
                          <Skeleton
                            className={cn('ms-auto h-5', hasActiveFile ? 'w-16' : 'w-20')}
                          />
                        </TableCell>
                      </TableRow>
                    ))}
                  </>
                )}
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
                {!listing && !busy && !isCacheMiss && !listError && (
                  <TableRow className="hover:bg-transparent">
                    <TableCell colSpan={colSpan} className="p-0">
                      <EmptyState
                        size="page"
                        data-testid="fs-unloaded-dir"
                        icon={{ name: 'folder', tone: 'neutral' }}
                        title={t('fm.dir_not_loaded_title')}
                        description={t('fm.dir_not_loaded_desc')}
                        actions={
                          onRetryList
                            ? [
                                {
                                  label: t('fm.load_directory'),
                                  onClick: onRetryList,
                                  variant: 'secondary',
                                  icon: RefreshIcon,
                                  busy: retryingList,
                                },
                              ]
                            : undefined
                        }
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
              className="font-mono text-2xs tabular-nums text-muted-foreground"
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
      <FloatingContextMenu
        open={Boolean(contextMenu)}
        x={contextMenu?.x ?? 0}
        y={contextMenu?.y ?? 0}
        onClose={() => setContextMenu(null)}
        testId="fs-context-menu"
        className="min-w-52"
      >
        {contextMenu && (
          <>
            {contextMenu.entry.type === 'dir' && onOpenTerminalAtPath && (
              <FloatingContextMenuItem
                data-testid="fs-context-open-terminal"
                disabled={busy || offlineCachedMode}
                onClick={() => {
                  const entry = contextMenu.entry;
                  setContextMenu(null);
                  onOpenTerminalAtPath(entry.path);
                }}
              >
                <HugeiconsIcon icon={CommandLineIcon} strokeWidth={2} />
                {t('fm.open_terminal_here')}
              </FloatingContextMenuItem>
            )}
            {contextMenu.entry.type !== 'dir' && (
              <FloatingContextMenuItem
                data-testid="fs-context-open"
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
                <HugeiconsIcon icon={EyeIcon} strokeWidth={2} />
                {t('fm.view')}
              </FloatingContextMenuItem>
            )}
            {contextMenu.entry.type !== 'dir' &&
              onOpenSqliteInDatabase &&
              isSqliteFilename(contextMenu.entry.name) && (
                <FloatingContextMenuItem
                  data-testid="fs-context-open-db"
                  className="text-primary"
                  onClick={() => {
                    const entry = contextMenu.entry;
                    setContextMenu(null);
                    onOpenSqliteInDatabase(entry.path);
                  }}
                >
                  <HugeiconsIcon icon={Database02Icon} strokeWidth={2} />
                  {t('fm.open_in_database')}
                </FloatingContextMenuItem>
              )}
            {contextMenu.entry.type !== 'dir' &&
              onOpenSqlInDatabase &&
              isSqlFilename(contextMenu.entry.name) && (
                <FloatingContextMenuItem
                  data-testid="fs-context-open-sql"
                  className="text-primary"
                  onClick={() => {
                    const entry = contextMenu.entry;
                    setContextMenu(null);
                    onOpenSqlInDatabase(entry.path);
                  }}
                >
                  <HugeiconsIcon icon={Database02Icon} strokeWidth={2} />
                  {t('db.open_in_database_query')}
                </FloatingContextMenuItem>
              )}
            {contextMenu.entry.type !== 'dir' &&
              onInspectArchive &&
              isZipFilename(contextMenu.entry.name) && (
                <FloatingContextMenuItem
                  data-testid="fs-context-inspect-archive"
                  className="text-primary"
                  disabled={busy || offlineCachedMode}
                  onClick={() => {
                    const entry = contextMenu.entry;
                    setContextMenu(null);
                    onInspectArchive(entry);
                  }}
                >
                  <HugeiconsIcon icon={ArchiveRestoreIcon} strokeWidth={2} />
                  {t('fm.archive_inspect_action')}
                </FloatingContextMenuItem>
              )}
            <FloatingContextMenuItem
              data-testid="fs-context-attributes"
              disabled={busy || offlineCachedMode}
              onClick={() => {
                const entry = contextMenu.entry;
                setContextMenu(null);
                onEditAttributes(entry);
              }}
            >
              <HugeiconsIcon icon={SlidersHorizontalIcon} strokeWidth={2} />
              {t('fm.attr_title')}
            </FloatingContextMenuItem>
            {onArchive && (
              <FloatingContextMenuItem
                data-testid="fs-context-archive"
                disabled={busy || offlineCachedMode}
                onClick={() => {
                  const entry = contextMenu.entry;
                  setContextMenu(null);
                  onArchive(entry);
                }}
              >
                <HugeiconsIcon icon={Archive01Icon} strokeWidth={2} />
                {t('fm.archive_action')}
              </FloatingContextMenuItem>
            )}
            <FloatingContextMenuSeparator />
            <FloatingContextMenuItem
              data-testid="fs-context-copy-path"
              onClick={async () => {
                const entry = contextMenu.entry;
                setContextMenu(null);
                if (await copyText(entry.path)) {
                  pushToast(t('fm.toast_copied_path'), 'success');
                }
              }}
            >
              <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
              {t('common.copy_path')}
            </FloatingContextMenuItem>
            <FloatingContextMenuItem
              data-testid="fs-context-copy-name"
              onClick={async () => {
                const entry = contextMenu.entry;
                setContextMenu(null);
                if (await copyText(entry.name)) {
                  pushToast(t('common.copied'), 'success');
                }
              }}
            >
              <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
              {t('common.copy_name')}
            </FloatingContextMenuItem>
            {onCopy && (
              <FloatingContextMenuItem
                data-testid="fs-context-copy-item"
                disabled={busy || offlineCachedMode}
                onClick={() => {
                  const entry = contextMenu.entry;
                  setContextMenu(null);
                  onCopy(entry);
                }}
              >
                <HugeiconsIcon icon={Copy02Icon} strokeWidth={2} />
                {t('fm.copy_action')}
              </FloatingContextMenuItem>
            )}
            {onStageClipboard && (
              <>
                <FloatingContextMenuItem
                  data-testid="fs-context-clipboard-copy"
                  disabled={busy || offlineCachedMode}
                  onClick={() => {
                    const entry = contextMenu.entry;
                    setContextMenu(null);
                    onStageClipboard('copy', entry);
                  }}
                >
                  <HugeiconsIcon icon={Copy02Icon} strokeWidth={2} />
                  {t('fm.clipboard_copy')}
                </FloatingContextMenuItem>
                <FloatingContextMenuItem
                  data-testid="fs-context-clipboard-move"
                  disabled={busy || offlineCachedMode}
                  onClick={() => {
                    const entry = contextMenu.entry;
                    setContextMenu(null);
                    onStageClipboard('move', entry);
                  }}
                >
                  <HugeiconsIcon icon={ScissorIcon} strokeWidth={2} />
                  {t('fm.clipboard_cut')}
                </FloatingContextMenuItem>
              </>
            )}
            <FloatingContextMenuSeparator />
            <FloatingContextMenuItem
              data-testid="fs-context-rename"
              disabled={busy || offlineCachedMode}
              onClick={() => {
                const entry = contextMenu.entry;
                setContextMenu(null);
                onRename(entry);
              }}
            >
              <HugeiconsIcon icon={PencilEdit01Icon} strokeWidth={2} />
              {t('fm.rename_move')}
            </FloatingContextMenuItem>
            <FloatingContextMenuItem
              variant="destructive"
              data-testid="fs-context-delete"
              disabled={busy || offlineCachedMode}
              onClick={() => {
                const entry = contextMenu.entry;
                setContextMenu(null);
                onDelete(entry);
              }}
            >
              <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} />
              {t('common.delete')}
            </FloatingContextMenuItem>
          </>
        )}
      </FloatingContextMenu>
    </>
  );
};
