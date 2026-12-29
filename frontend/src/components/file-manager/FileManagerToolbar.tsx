import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Archive01Icon,
  ArrowDataTransferVerticalIcon,
  ArrowRight01Icon,
  ArrowTurnBackwardIcon,
  ClipboardIcon,
  CommandLineIcon,
  Copy01Icon,
  Copy02Icon,
  Database01Icon,
  Delete02Icon,
  FileAddIcon,
  FolderAddIcon,
  RefreshIcon,
  ScissorIcon,
  Search01Icon,
  SidebarLeftIcon,
  SlidersHorizontalIcon,
  Upload01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { FolderIcon } from '@/components/file-manager/FileIcons';
import type { FsClipboardState } from '@/components/file-manager/useFileManagerController';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Input } from '@/components/ui/input';
import { InputGroup, InputGroupAddon, InputGroupInput } from '@/components/ui/input-group';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Spinner } from '@/components/ui/spinner';
import { pushToast } from '@/components/ui/toast';
import {
  DisabledTooltipWrapper,
  TooltipGroup,
  TooltipGroupStrip,
  TooltipLabel,
} from '@/components/ui/tooltip';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import {
  formatTransferConfigSummary,
  useSiteTransferSelector,
  type SiteTransferState,
  type SiteTransfersController,
} from '@/hooks/useSiteTransfers';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import { formatRelativeTime } from '@/lib/time';
import type { FileTransferSettings, FsListResponse, RuntimeType } from '@/types';

interface ToolbarTransferSlice {
  settings: FileTransferSettings;
  active: number;
  failed: number;
  pendingExport: number;
  total: number;
}

function selectToolbarTransferSlice(state: SiteTransferState): ToolbarTransferSlice {
  return {
    settings: state.settings,
    active: state.summary.active,
    failed: state.summary.failed,
    pendingExport: state.pendingBrowserExportCount,
    total: state.summary.total,
  };
}

function areToolbarTransferSlicesEqual(a: ToolbarTransferSlice, b: ToolbarTransferSlice): boolean {
  return (
    a.settings === b.settings &&
    a.active === b.active &&
    a.failed === b.failed &&
    a.pendingExport === b.pendingExport &&
    a.total === b.total
  );
}

const FileManagerTransferButtons: React.FC<{
  transfers?: SiteTransfersController;
  offlineCachedMode: boolean;
  onOpenTransferSettings?: () => void;
  onOpenTransfers?: () => void;
}> = ({ transfers, offlineCachedMode, onOpenTransferSettings, onOpenTransfers }) => {
  const { t } = useI18n();
  const { settings, active, failed, pendingExport, total } = useSiteTransferSelector(
    transfers,
    selectToolbarTransferSlice,
    areToolbarTransferSlicesEqual
  );

  const transferSummaryLabel = transfers ? formatTransferConfigSummary(settings, t) : '';
  const transfersDisabledReason =
    offlineCachedMode && total === 0 ? t('ws.transfers_disabled_cached') : undefined;

  const transferTooltipParts: string[] = [];
  if (active > 0) {
    transferTooltipParts.push(t('fm.transfers_badge_active', { count: active }));
  }
  if (failed > 0) {
    transferTooltipParts.push(t('fm.transfers_badge_failed', { count: failed }));
  }
  if (pendingExport > 0) {
    transferTooltipParts.push(t('fm.transfers_badge_pending_export', { count: pendingExport }));
  }
  if (total > 0) {
    transferTooltipParts.push(t('fm.transfers_badge_total', { count: total }));
  }
  const transfersTooltipText =
    transferTooltipParts.length > 0
      ? t('fm.transfers_summary_tooltip', { summary: transferTooltipParts.join(' · ') })
      : t('fm.open_transfers_tooltip');

  return (
    <>
      {onOpenTransferSettings && (
        <TooltipLabel content={t('fm.transfer_settings_title')}>
          <Button
            size="sm"
            variant="ghost"
            data-testid="fs-transfer-settings-btn"
            onClick={onOpenTransferSettings}
            disabled={offlineCachedMode}
            className="text-xs text-muted-foreground hover:text-foreground"
          >
            <HugeiconsIcon icon={SlidersHorizontalIcon} strokeWidth={2} data-icon="inline-start" />
            <span>{t('fm.transfer_settings')}</span>
            {transferSummaryLabel && (
              <span className="font-mono text-2xs text-muted-foreground">
                {transferSummaryLabel}
              </span>
            )}
          </Button>
        </TooltipLabel>
      )}
      {onOpenTransfers &&
        (() => {
          const transfersButton = (
            <Button
              size="sm"
              variant={active > 0 ? 'secondary' : 'ghost'}
              data-testid="fs-open-transfers-btn"
              aria-label={transfersTooltipText}
              disabled={Boolean(transfersDisabledReason)}
              onClick={onOpenTransfers}
            >
              {active > 0 ? (
                <Spinner className="size-3 text-primary" data-icon="inline-start" />
              ) : (
                <HugeiconsIcon
                  icon={ArrowDataTransferVerticalIcon}
                  strokeWidth={2}
                  data-icon="inline-start"
                />
              )}
              {t('fm.open_transfers')}
              {(active > 0 || failed > 0 || pendingExport > 0 || total > 0) && (
                <Badge
                  variant={active > 0 ? 'default' : failed > 0 ? 'destructive' : 'secondary'}
                  className={cn(
                    'ms-1 h-4 px-2 font-mono text-2xs tabular-nums',
                    active === 0 &&
                      failed === 0 &&
                      pendingExport > 0 &&
                      'bg-status-warn/15 text-status-warn'
                  )}
                  data-testid="fs-transfers-count-badge"
                >
                  {active > 0
                    ? active
                    : failed > 0
                      ? failed
                      : pendingExport > 0
                        ? pendingExport
                        : total}
                </Badge>
              )}
            </Button>
          );

          return transfersDisabledReason ? (
            <DisabledTooltipWrapper reason={transfersDisabledReason} side="bottom">
              {transfersButton}
            </DisabledTooltipWrapper>
          ) : (
            <TooltipLabel content={transfersTooltipText}>{transfersButton}</TooltipLabel>
          );
        })()}
    </>
  );
};

export interface BreadcrumbItem {
  label: string;
  path: string;
  collapsed: boolean;
}

interface Props {
  runtime: RuntimeType;
  treeOpen: boolean;
  onToggleTree: () => void;
  listing: FsListResponse | null;
  pathInput: string;
  onPathInputChange: (value: string) => void;
  onNavigate: (path: string) => void;
  onRefresh: () => void;
  busy: boolean;
  refreshing: boolean;
  offlineCachedMode: boolean;
  cachedAt?: string | null;
  onOpenMkdir: () => void;
  onOpenNewFile: () => void;
  uploadInputRef: React.RefObject<HTMLInputElement | null>;
  onUploadChange: (e: React.ChangeEvent<HTMLInputElement>) => void;
  compactBreadcrumbs: BreadcrumbItem[];
  entryFilter: string;
  onEntryFilterChange: (value: string) => void;
  sortBy: 'name' | 'size' | 'mtime';
  onChangeSortBy: (v: 'name' | 'size' | 'mtime') => void;
  order: 'asc' | 'desc';
  onChangeOrder: (v: 'asc' | 'desc') => void;
  pageSize: number;
  onChangePageSize: (v: number) => void;
  selectedCount: number;
  onBatchCopyToClipboard?: () => void;
  onBatchCutToClipboard?: () => void;
  onOpenBatchArchive?: () => void;
  onOpenBatchDelete: () => void;
  onClearSelection: () => void;
  clipboard?: FsClipboardState | null;
  onPasteClipboard?: () => void;
  onClearClipboard?: () => void;
  transfers?: SiteTransfersController;
  onOpenTransferSettings?: () => void;
  onOpenTransfers?: () => void;
  onOpenTerminalAtPath?: (dirPath: string) => void;
}

export const FileManagerToolbar: React.FC<Props> = ({
  runtime,
  treeOpen,
  onToggleTree,
  listing,
  pathInput,
  onPathInputChange,
  onNavigate,
  onRefresh,
  busy,
  refreshing,
  offlineCachedMode,
  cachedAt = null,
  onOpenMkdir,
  onOpenNewFile,
  uploadInputRef,
  onUploadChange,
  compactBreadcrumbs,
  entryFilter,
  onEntryFilterChange,
  sortBy,
  onChangeSortBy,
  order,
  onChangeOrder,
  pageSize,
  onChangePageSize,
  selectedCount,
  onBatchCopyToClipboard,
  onBatchCutToClipboard,
  onOpenBatchArchive,
  onOpenBatchDelete,
  onClearSelection,
  clipboard,
  onPasteClipboard,
  onClearClipboard,
  transfers,
  onOpenTransferSettings,
  onOpenTransfers,
  onOpenTerminalAtPath,
}) => {
  const { t, locale } = useI18n();
  const showRefreshSpin = useDelayedLoading(refreshing);

  return (
    <TooltipGroup side="bottom" sideOffset={4}>
      {/* Row 1: Path Navigation & Primary Actions */}
      <div className="flex shrink-0 flex-wrap items-center gap-2 pb-2">
        <TooltipLabel content={treeOpen ? t('fm.hide_tree') : t('fm.show_tree')}>
          <Button
            size="icon-sm"
            variant={treeOpen ? 'secondary' : 'ghost'}
            aria-label={treeOpen ? t('fm.hide_tree') : t('fm.show_tree')}
            data-testid="fs-tree-toggle"
            onClick={onToggleTree}
          >
            <HugeiconsIcon icon={SidebarLeftIcon} strokeWidth={2} />
          </Button>
        </TooltipLabel>

        <Button
          size="sm"
          variant="ghost"
          data-testid="fs-parent-btn"
          onClick={() => listing?.parent_path && onNavigate(listing.parent_path)}
          disabled={busy || !listing?.parent_path}
        >
          <HugeiconsIcon icon={ArrowTurnBackwardIcon} strokeWidth={2} data-icon="inline-start" />
          {t('fm.parent')}
        </Button>

        <div className="flex min-w-52 flex-1 items-center gap-1">
          <Input
            size="sm"
            className="min-w-0 flex-1 font-mono text-xs"
            data-testid="fs-path-input"
            value={pathInput}
            onChange={(e) => onPathInputChange(e.target.value)}
            onKeyDown={(e) => e.key === 'Enter' && onNavigate(pathInput)}
            aria-label={
              runtime === 'dotnet' ? t('fm.path_placeholder_dotnet') : t('fm.path_placeholder_unix')
            }
            placeholder={
              runtime === 'dotnet' ? t('fm.path_placeholder_dotnet') : t('fm.path_placeholder_unix')
            }
          />
          <Button
            size="sm"
            data-testid="fs-go-btn"
            disabled={busy}
            onClick={() => onNavigate(pathInput)}
          >
            {t('fm.open')}
          </Button>
          <TooltipLabel content={t('common.refresh')}>
            <Button
              size="icon-sm"
              variant="ghost"
              data-testid="fs-refresh-btn"
              aria-label={t('common.refresh')}
              onClick={onRefresh}
              disabled={busy}
            >
              <HugeiconsIcon
                icon={RefreshIcon}
                strokeWidth={2}
                className={cn(showRefreshSpin && 'animate-spin')}
              />
            </Button>
          </TooltipLabel>
        </div>

        <div className="flex flex-wrap items-center gap-1">
          {onOpenTerminalAtPath && (
            <Button
              size="sm"
              variant="ghost"
              data-testid="fs-open-terminal-btn"
              onClick={() => {
                const targetDir = listing?.resolved_path || pathInput.trim();
                if (targetDir) onOpenTerminalAtPath(targetDir);
              }}
              disabled={busy || (!listing?.resolved_path && !pathInput.trim()) || offlineCachedMode}
            >
              <HugeiconsIcon icon={CommandLineIcon} strokeWidth={2} data-icon="inline-start" />
              {t('fm.open_terminal_here')}
            </Button>
          )}
          <Button
            size="sm"
            variant="ghost"
            data-testid="fs-mkdir-btn"
            onClick={onOpenMkdir}
            disabled={busy || !listing || offlineCachedMode}
          >
            <HugeiconsIcon icon={FolderAddIcon} strokeWidth={2} data-icon="inline-start" />
            {t('fm.new_folder')}
          </Button>
          <Button
            size="sm"
            variant="ghost"
            data-testid="fs-new-file-btn"
            onClick={onOpenNewFile}
            disabled={busy || !listing || offlineCachedMode}
          >
            <HugeiconsIcon icon={FileAddIcon} strokeWidth={2} data-icon="inline-start" />
            {t('fm.new_file')}
          </Button>
          <Button
            size="sm"
            variant="default"
            data-testid="fs-upload-btn"
            onClick={() => uploadInputRef.current?.click()}
            disabled={!listing || offlineCachedMode}
          >
            <HugeiconsIcon icon={Upload01Icon} strokeWidth={2} data-icon="inline-start" />
            {t('fm.upload')}
          </Button>
          <input
            ref={uploadInputRef}
            type="file"
            multiple
            data-testid="fs-upload-input"
            className="hidden"
            onChange={onUploadChange}
          />
          <FileManagerTransferButtons
            transfers={transfers}
            offlineCachedMode={offlineCachedMode}
            onOpenTransferSettings={onOpenTransferSettings}
            onOpenTransfers={onOpenTransfers}
          />
        </div>
      </div>

      {/* Row 2: Breadcrumb Bar + Filter / Sort Controls */}
      <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 pb-3 text-xs">
        <div className="flex min-w-[220px] flex-1 items-center gap-2 overflow-hidden">
          {compactBreadcrumbs.length > 0 ? (
            <ScrollArea
              orientation="horizontal"
              variant="compact"
              className="min-w-0 flex-1"
              viewportClassName="flex items-center"
            >
              <TooltipGroupStrip className="flex items-center">
                <nav aria-label={t('fm.breadcrumb_aria')} className="flex items-center gap-1">
                  {compactBreadcrumbs.map((crumb, idx) => {
                    const isLast = idx === compactBreadcrumbs.length - 1;
                    return (
                      <React.Fragment key={`${crumb.path}-${idx}`}>
                        {idx > 0 && (
                          <HugeiconsIcon
                            icon={ArrowRight01Icon}
                            strokeWidth={2}
                            className="size-3 shrink-0 text-muted-foreground/50"
                          />
                        )}
                        <TooltipLabel content={crumb.path}>
                          <button
                            type="button"
                            onClick={() => onNavigate(crumb.path)}
                            className={cn(
                              'inline-flex shrink-0 items-center gap-1 rounded-sm px-2 py-1 font-mono text-2xs transition-colors hover:bg-muted',
                              isLast
                                ? 'max-w-64 font-semibold text-foreground'
                                : 'max-w-44 text-muted-foreground hover:text-foreground'
                            )}
                          >
                            {idx === 0 && <FolderIcon className="size-3 shrink-0" />}
                            <span className="truncate">{crumb.label}</span>
                          </button>
                        </TooltipLabel>
                      </React.Fragment>
                    );
                  })}
                </nav>
              </TooltipGroupStrip>
            </ScrollArea>
          ) : (
            <span className="font-mono text-2xs text-muted-foreground">-</span>
          )}

          <span className="sr-only" data-testid="fs-resolved-path">
            {listing?.resolved_path || '-'}
          </span>

          {listing?.resolved_path && (
            <TooltipLabel content={`${t('common.copy')}: ${listing.resolved_path}`}>
              <button
                type="button"
                aria-label={t('common.copy')}
                className="inline-flex size-5 shrink-0 items-center justify-center rounded-sm text-muted-foreground hover:bg-muted hover:text-foreground"
                onClick={async () => {
                  if (await copyText(listing.resolved_path)) {
                    pushToast(t('fm.toast_copied_dir'), 'success');
                  }
                }}
              >
                <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} className="size-3" />
              </button>
            </TooltipLabel>
          )}

          {listing ? (
            <span
              className="shrink-0 font-mono text-2xs tabular-nums text-muted-foreground"
              data-testid="fs-total-count"
            >
              {t('fm.items_count', { count: listing.total })}
            </span>
          ) : busy ? (
            <span
              className="shrink-0 font-mono text-2xs text-muted-foreground"
              data-testid="fs-total-count"
            >
              {t('fm.loading_entries')}
            </span>
          ) : null}

          {offlineCachedMode && (
            <span
              data-testid="fs-cached-notice"
              className="inline-flex shrink-0 items-center gap-1 rounded-sm bg-muted/60 px-2 py-1 font-mono text-2xs text-muted-foreground"
            >
              <HugeiconsIcon icon={Database01Icon} strokeWidth={2} className="size-3 shrink-0" />
              <span>
                {cachedAt
                  ? t('fm.cached_at_hint', { time: formatRelativeTime(cachedAt, locale) })
                  : t('fm.cached_view')}
              </span>
            </span>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <InputGroup size="sm" className="w-40">
            <InputGroupAddon align="inline-start">
              <HugeiconsIcon icon={Search01Icon} strokeWidth={2} />
            </InputGroupAddon>
            <InputGroupInput
              aria-label={t('fm.filter_name')}
              placeholder={t('fm.filter_name')}
              data-testid="fs-filter-input"
              value={entryFilter}
              onChange={(e) => onEntryFilterChange(e.target.value)}
            />
          </InputGroup>
          <DisabledTooltipWrapper
            reason={offlineCachedMode ? t('fm.offline_disabled_hint') : undefined}
          >
            <NativeSelect
              size="sm"
              className="w-28"
              aria-label={t('fm.sort_field_aria')}
              data-testid="fs-sort-select"
              value={sortBy}
              disabled={offlineCachedMode}
              onChange={(e) => onChangeSortBy(e.target.value as 'name' | 'size' | 'mtime')}
            >
              <NativeSelectOption value="name">{t('fm.sort_name')}</NativeSelectOption>
              <NativeSelectOption value="size">{t('fm.sort_size')}</NativeSelectOption>
              <NativeSelectOption value="mtime">{t('fm.sort_mtime')}</NativeSelectOption>
            </NativeSelect>
          </DisabledTooltipWrapper>
          <DisabledTooltipWrapper
            reason={offlineCachedMode ? t('fm.offline_disabled_hint') : undefined}
          >
            <SegmentedControl
              size="sm"
              aria-label={t('fm.sort_order_aria')}
              data-testid="fs-order-select"
              value={order}
              disabled={offlineCachedMode}
              onValueChange={(v) => onChangeOrder(v)}
            >
              <SegmentedControlItem value="asc" data-testid="fs-order-asc">
                {t('fm.order_asc')}
              </SegmentedControlItem>
              <SegmentedControlItem value="desc" data-testid="fs-order-desc">
                {t('fm.order_desc')}
              </SegmentedControlItem>
            </SegmentedControl>
          </DisabledTooltipWrapper>
          <DisabledTooltipWrapper
            reason={offlineCachedMode ? t('fm.offline_disabled_hint') : undefined}
          >
            <NativeSelect
              size="sm"
              className="w-auto min-w-[6.75rem]"
              aria-label={t('fm.items_per_page_aria')}
              data-testid="fs-pagesize-select"
              value={pageSize}
              disabled={offlineCachedMode}
              onChange={(e) => onChangePageSize(Number(e.target.value))}
            >
              <NativeSelectOption value={20}>20 {t('common.per_page')}</NativeSelectOption>
              <NativeSelectOption value={50}>50 {t('common.per_page')}</NativeSelectOption>
              <NativeSelectOption value={100}>100 {t('common.per_page')}</NativeSelectOption>
              <NativeSelectOption value={200}>200 {t('common.per_page')}</NativeSelectOption>
            </NativeSelect>
          </DisabledTooltipWrapper>
        </div>
      </div>

      {/* Batch Action Bar */}
      {selectedCount > 0 && !offlineCachedMode && (
        <div
          className="mb-2 flex shrink-0 items-center justify-between gap-2 rounded-xl border border-sidebar-primary/20 bg-sidebar-primary/8 p-2 text-xs"
          data-testid="fs-batch-bar"
        >
          <span className="font-medium text-foreground">
            {t('fm.selected_count', { count: selectedCount })}
          </span>
          <div className="flex flex-wrap items-center gap-2">
            {onBatchCopyToClipboard && (
              <Button
                size="xs"
                variant="outline"
                data-testid="fs-batch-copy-btn"
                disabled={busy}
                onClick={onBatchCopyToClipboard}
              >
                <HugeiconsIcon icon={Copy02Icon} strokeWidth={2} data-icon="inline-start" />
                {t('fm.clipboard_copy_selected')}
              </Button>
            )}
            {onBatchCutToClipboard && (
              <Button
                size="xs"
                variant="outline"
                data-testid="fs-batch-cut-btn"
                disabled={busy}
                onClick={onBatchCutToClipboard}
              >
                <HugeiconsIcon icon={ScissorIcon} strokeWidth={2} data-icon="inline-start" />
                {t('fm.clipboard_cut_selected')}
              </Button>
            )}
            {onOpenBatchArchive && (
              <Button
                size="xs"
                variant="outline"
                data-testid="fs-batch-archive-btn"
                disabled={busy}
                onClick={onOpenBatchArchive}
              >
                <HugeiconsIcon icon={Archive01Icon} strokeWidth={2} data-icon="inline-start" />
                {t('fm.archive_selected')}
              </Button>
            )}
            <Button
              size="xs"
              variant="destructive"
              data-testid="fs-batch-delete-btn"
              disabled={busy}
              onClick={onOpenBatchDelete}
            >
              <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} data-icon="inline-start" />
              {t('fm.delete_selected')}
            </Button>
            <Button size="xs" variant="ghost" onClick={onClearSelection}>
              {t('common.clear')}
            </Button>
          </div>
        </div>
      )}

      {/* Cross-Directory Clipboard Bar */}
      {clipboard && clipboard.items.length > 0 && !offlineCachedMode && (
        <div
          className="mb-2 flex shrink-0 flex-wrap items-center justify-between gap-2 rounded-xl border border-primary/25 bg-primary/5 p-2 text-xs"
          data-testid="fs-clipboard-bar"
          data-mode={clipboard.mode}
        >
          <div className="flex min-w-0 items-center gap-2">
            <HugeiconsIcon
              icon={clipboard.mode === 'move' ? ScissorIcon : ClipboardIcon}
              strokeWidth={2}
              className="size-4 shrink-0 text-primary"
            />
            <span className="font-medium text-foreground">
              {t(
                clipboard.mode === 'move' ? 'fm.clipboard_staged_move' : 'fm.clipboard_staged_copy',
                { count: clipboard.items.length }
              )}
            </span>
            <span className="truncate font-mono text-2xs text-muted-foreground">
              {clipboard.items
                .slice(0, 3)
                .map((it) => it.name)
                .join(', ')}
              {clipboard.items.length > 3 ? ` (+${clipboard.items.length - 3})` : ''}
            </span>
          </div>
          <div className="flex items-center gap-2">
            {onPasteClipboard && (
              <Button
                size="xs"
                variant="default"
                data-testid="fs-clipboard-paste-btn"
                disabled={busy || !listing}
                onClick={onPasteClipboard}
              >
                <HugeiconsIcon icon={ClipboardIcon} strokeWidth={2} data-icon="inline-start" />
                {t('fm.clipboard_paste_here')}
              </Button>
            )}
            {onClearClipboard && (
              <Button
                size="xs"
                variant="ghost"
                data-testid="fs-clipboard-clear-btn"
                disabled={busy}
                onClick={onClearClipboard}
              >
                {t('common.clear')}
              </Button>
            )}
          </div>
        </div>
      )}
    </TooltipGroup>
  );
};
