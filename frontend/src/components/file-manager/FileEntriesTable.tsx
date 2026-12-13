import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  ArrowLeft01Icon,
  ArrowRight01Icon,
  CloudDownloadIcon,
  Copy01Icon,
  Delete02Icon,
  Download01Icon,
  EyeIcon,
  Folder01Icon,
  Link01Icon,
  PencilEdit01Icon,
  Search01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import {
  FileTypeIcon,
  FolderIcon,
  inferFileTypeLabel,
} from '@/components/file-manager/FileIcons';
import { fmtSize } from '@/components/file-manager/pathUtils';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Empty, EmptyHeader, EmptyMedia, EmptyTitle } from '@/components/ui/empty';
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
  onToggleSelectAll: (checked: boolean) => void;
  onToggleSelectEntry: (path: string, checked: boolean) => void;
  onToggleHeaderSort: (field: 'name' | 'size' | 'mtime') => void;
  onOpenDir: (path: string) => void;
  onOpenFile: (path: string) => void;
  onSaveToWorkspace: (entry: FsEntry) => void;
  onBrowserDownload: (entry: FsEntry) => void;
  onRename: (entry: FsEntry) => void;
  onDelete: (entry: FsEntry) => void;
  onPageChange: (page: number) => void;
}

export const FileEntriesTable: React.FC<Props> = ({
  listing,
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
  onToggleSelectAll,
  onToggleSelectEntry,
  onToggleHeaderSort,
  onOpenDir,
  onOpenFile,
  onSaveToWorkspace,
  onBrowserDownload,
  onRename,
  onDelete,
  onPageChange,
}) => {
  const { t } = useI18n();

  function renderSortIndicator(field: 'name' | 'size' | 'mtime') {
    if (sortBy !== field) return <span className="ml-1 opacity-30">↕</span>;
    return <span className="ml-1 text-primary">{order === 'asc' ? '↑' : '↓'}</span>;
  }

  return (
    <div
      className={cn(
        'flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden',
        hasActiveFile && 'border-r'
      )}
    >
      <div className="min-h-0 flex-1 overflow-auto">
        <TooltipGroup side="top" sideOffset={4}>
          <Table
            data-testid="fs-entries-table"
            className={cn(hasActiveFile && 'w-full table-fixed')}
          >
          <TableHeader className="sticky top-0 z-10 bg-background/95 backdrop-blur-xs">
            <TableRow className="hover:bg-transparent">
              <TableHead className={cn(hasActiveFile ? 'w-8 pl-2 pr-1' : 'w-9 pl-3 pr-1')}>
                <Checkbox
                  aria-label={t('fm.select_all_aria')}
                  data-testid="fs-select-all"
                  disabled={offlineCachedMode || entries.length === 0}
                  checked={allVisibleSelected}
                  indeterminate={someVisibleSelected}
                  onCheckedChange={(checked) => onToggleSelectAll(Boolean(checked))}
                />
              </TableHead>
              <TableHead className={cn(hasActiveFile ? 'w-auto' : 'min-w-36')}>
                <button
                  type="button"
                  data-testid="fs-sort-header-name"
                  disabled={offlineCachedMode || busy}
                  onClick={() => onToggleHeaderSort('name')}
                  className="inline-flex items-center font-medium hover:text-foreground disabled:cursor-default"
                >
                  {t('fm.col_name')}
                  {renderSortIndicator('name')}
                </button>
              </TableHead>
              {!hasActiveFile && <TableHead className="w-20">{t('fm.col_type')}</TableHead>}
              <TableHead className={cn('text-right', hasActiveFile ? 'w-20 px-2' : 'w-20')}>
                <button
                  type="button"
                  data-testid="fs-sort-header-size"
                  disabled={offlineCachedMode || busy}
                  onClick={() => onToggleHeaderSort('size')}
                  className="inline-flex items-center font-medium hover:text-foreground disabled:cursor-default"
                >
                  {t('fm.col_size')}
                  {renderSortIndicator('size')}
                </button>
              </TableHead>
              {!hasActiveFile && (
                <TableHead className="w-36">
                  <button
                    type="button"
                    data-testid="fs-sort-header-mtime"
                    disabled={offlineCachedMode || busy}
                    onClick={() => onToggleHeaderSort('mtime')}
                    className="inline-flex items-center font-medium hover:text-foreground disabled:cursor-default"
                  >
                    {t('fm.col_modified')}
                    {renderSortIndicator('mtime')}
                  </button>
                </TableHead>
              )}
              {!hasActiveFile && <TableHead className="w-20">{t('fm.col_access')}</TableHead>}
              <TableHead className={cn('text-right', hasActiveFile ? 'w-36 pr-2' : 'w-44 pr-3')}>
                {t('fm.col_actions')}
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {entries.map((entry) => {
              const isSelected = selectedPaths.has(entry.path);
              const isActive = activeFilePath === entry.path;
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
                    } else if (!busy && !offlineCachedMode) {
                      onOpenFile(entry.path);
                    }
                  }}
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
                      onCheckedChange={(checked) =>
                        onToggleSelectEntry(entry.path, Boolean(checked))
                      }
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
                        className="inline-flex max-w-full items-center gap-2 py-0.5 text-left font-mono text-xs text-foreground transition-colors hover:text-primary"
                        onClick={() => onOpenDir(entry.path)}
                      >
                        <FolderIcon className="size-4 shrink-0" />
                        <span className="sr-only">{t('fm.open_dir_sr')}</span>
                        <TruncatedTooltip focusable={false} content={entry.name} className="font-medium">
                          {entry.name}
                        </TruncatedTooltip>
                      </button>
                    ) : (
                      <button
                        type="button"
                        data-testid={`fs-name-btn-${entry.name}`}
                        disabled={busy || offlineCachedMode}
                        onClick={() => onOpenFile(entry.path)}
                        className="inline-flex max-w-full items-center gap-2 py-0.5 text-left font-mono text-xs text-foreground transition-colors hover:text-primary disabled:opacity-60"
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
                            <span className="text-muted-foreground"> → {entry.symlink_target}</span>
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
                    className={cn(
                      'whitespace-nowrap text-right font-mono text-[11px] tabular-nums text-muted-foreground',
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
                    className={cn(hasActiveFile ? 'pr-2' : 'pr-3')}
                    onDoubleClick={(e) => e.stopPropagation()}
                  >
                    <TooltipGroupStrip className="flex items-center justify-end gap-0.5">
                      {entry.type !== 'dir' && (
                        <>
                          <TooltipLabel content={t('fm.view')} disabled={!hasActiveFile}>
                            <Button
                              size={hasActiveFile ? 'icon-xs' : 'xs'}
                              variant={isActive ? 'default' : 'outline'}
                              aria-label={t('fm.view_item_aria', { name: entry.name })}
                              data-testid={`fs-view-${entry.name}`}
                              onClick={() => onOpenFile(entry.path)}
                              disabled={busy || offlineCachedMode}
                              className={hasActiveFile ? undefined : 'h-6 px-2'}
                            >
                              <HugeiconsIcon
                                icon={EyeIcon}
                                strokeWidth={2}
                                data-icon={hasActiveFile ? undefined : 'inline-start'}
                              />
                              {!hasActiveFile && t('fm.view')}
                            </Button>
                          </TooltipLabel>
                          <TooltipLabel content={t('fm.save_workspace_title')}>
                            <Button
                              size="icon-xs"
                              variant="ghost"
                              aria-label={t('fm.save_workspace_aria', { name: entry.name })}
                              data-testid={`fs-save-dl-${entry.name}`}
                              onClick={() => onSaveToWorkspace(entry)}
                              disabled={busy || offlineCachedMode}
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
                              disabled={busy || offlineCachedMode}
                            >
                              <HugeiconsIcon icon={Download01Icon} strokeWidth={2} />
                            </Button>
                          </TooltipLabel>
                        </>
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
            {listing && entries.length === 0 && (
              <TableRow className="hover:bg-transparent">
                <TableCell colSpan={hasActiveFile ? 4 : 7} className="p-0">
                  <Empty className="py-12" data-testid="fs-empty-dir">
                    <EmptyHeader>
                      <EmptyMedia variant="icon">
                        <HugeiconsIcon
                          icon={entryFilter ? Search01Icon : Folder01Icon}
                          strokeWidth={2}
                        />
                      </EmptyMedia>
                      <EmptyTitle>
                        {entryFilter
                          ? t('fm.empty_filter', { query: entryFilter })
                          : t('fm.empty_dir')}
                      </EmptyTitle>
                    </EmptyHeader>
                  </Empty>
                </TableCell>
              </TableRow>
            )}
            {!listing && busy && (
              <TableRow>
                <TableCell
                  colSpan={hasActiveFile ? 4 : 7}
                  className="py-12 text-center text-xs text-muted-foreground"
                >
                  <span className="inline-flex items-center gap-2">
                    <Spinner /> {t('fm.loading_entries')}
                  </span>
                </TableCell>
              </TableRow>
            )}
          </TableBody>
        </Table>
        </TooltipGroup>
      </div>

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
          <div className="flex items-center gap-1.5">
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
  );
};
