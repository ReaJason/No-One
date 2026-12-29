import React, { useEffect, useMemo, useReducer, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  ArrowLeft01Icon,
  Cancel01Icon,
  Delete02Icon,
  Download01Icon,
  RefreshIcon,
  Search01Icon,
  Upload01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { EmptyState } from '@/components/empty/EmptyState';
import { FilesWireframe } from '@/components/empty/EmptyWireframes';
import { FailedState } from '@/components/empty/FailedState';
import { appendDirSeparator } from '@/components/file-manager/pathUtils';
import { TransferDialogs } from '@/components/file-transfers/TransferDialogs';
import { TransferSettingsPanel } from '@/components/file-transfers/TransferSettingsPanel';
import { TransferTaskRow } from '@/components/file-transfers/TransferTaskRow';
import {
  INITIAL_TRANSFER_UI_STATE,
  transferUiReducer,
} from '@/components/file-transfers/transferDialogReducer';
import {
  compareTransferTasks,
  isEditableElement,
  packActions,
  resolveTransferDisabledReason,
  type TransferSortMode,
} from '@/components/file-transfers/transferHelpers';
import { useFileTransferActions } from '@/components/file-transfers/useFileTransferActions';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { InputGroup, InputGroupAddon, InputGroupInput } from '@/components/ui/input-group';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { ScrollArea } from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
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
import { DisabledTooltipWrapper, TooltipGroup, TooltipLabel } from '@/components/ui/tooltip';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import {
  formatTransferConfigSummary,
  useSiteTransferState,
  type SiteTransfersController,
} from '@/hooks/useSiteTransfers';
import { useI18n } from '@/lib/i18n';
import { isDefaultTransferSettings } from '@/lib/transferSettings';
import type { Site } from '@/types';

interface Props {
  site: Site;
  offlineCachedMode?: boolean;
  defaultRemoteDir?: string;
  transfers: SiteTransfersController;
  onBackToFiles?: () => void;
  onOpenPathInFiles?: (remotePath: string) => void;
  onOpenSettings?: () => void;
  onBackToDiagnostics?: () => void;
  onReconnect?: () => void;
  reconnecting?: boolean;
}

export const FileTransfersView: React.FC<Props> = ({
  site,
  offlineCachedMode = false,
  defaultRemoteDir = '',
  transfers,
  onBackToFiles,
  onOpenPathInFiles,
  onOpenSettings,
  onBackToDiagnostics,
  onReconnect,
  reconnecting = false,
}) => {
  const { t } = useI18n();
  const [directionFilter, setDirectionFilter] = useState<'all' | 'upload' | 'download'>('all');
  const [statusFilter, setStatusFilter] = useState<string>('all');
  const [sortMode, setSortMode] = useState<TransferSortMode>('recent');
  const [query, setQuery] = useState('');
  const [expandedTaskIds, setExpandedTaskIds] = useState<Set<string>>(() => new Set());
  const [selectedTaskIds, setSelectedTaskIds] = useState<Set<string>>(() => new Set());
  const [liveAnnouncement, setLiveAnnouncement] = useState('');
  const [uiState, dispatch] = useReducer(transferUiReducer, INITIAL_TRANSFER_UI_STATE);

  const searchInputRef = useRef<HTMLInputElement | null>(null);
  const transferState = useSiteTransferState(transfers);
  const showRefreshSpin = useDelayedLoading(transferState.loading);
  const archived = Boolean(site.archived_at);
  const transfersDisabledReason = resolveTransferDisabledReason(site, offlineCachedMode, t);
  const readyForTransfers = !archived && !transfersDisabledReason;
  const activeCarrier = site.traffic_profile?.request.carrier.type;

  const finishedCount =
    transferState.summary.completed + transferState.summary.failed + transferState.summary.canceled;
  const atDefaultSettings = isDefaultTransferSettings(transferState.settings);

  const retryableFailedTasks = useMemo(
    () => transferState.transfers.filter((item) => item.status === 'failed' && item.can_retry),
    [transferState.transfers]
  );

  const filteredTransfers = useMemo(() => {
    const q = query.trim().toLowerCase();
    const list = transferState.transfers.filter((item) => {
      if (directionFilter !== 'all' && item.direction !== directionFilter) {
        return false;
      }
      if (statusFilter === 'active') {
        if (item.status !== 'queued' && item.status !== 'running') return false;
      } else if (statusFilter !== 'all' && item.status !== statusFilter) {
        return false;
      }
      if (q) {
        const hay =
          `${item.file_name} ${item.remote_path} ${item.local_path || ''} ${item.error_code || ''} ${item.error_message || ''}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });
    return [...list].sort((a, b) => compareTransferTasks(a, b, sortMode));
  }, [directionFilter, query, sortMode, statusFilter, transferState.transfers]);

  const selectableVisibleIds = useMemo(
    () =>
      filteredTransfers
        .filter((item) => item.status !== 'queued' && item.status !== 'running')
        .map((item) => item.id),
    [filteredTransfers]
  );

  const selectedFinishedIds = useMemo(() => {
    const existingFinished = new Set(
      transferState.transfers
        .filter((item) => item.status !== 'queued' && item.status !== 'running')
        .map((item) => item.id)
    );
    return Array.from(selectedTaskIds).filter((id) => existingFinished.has(id));
  }, [selectedTaskIds, transferState.transfers]);

  const allVisibleSelectableChecked =
    selectableVisibleIds.length > 0 && selectableVisibleIds.every((id) => selectedTaskIds.has(id));
  const someVisibleSelectableChecked =
    !allVisibleSelectableChecked && selectableVisibleIds.some((id) => selectedTaskIds.has(id));

  const actions = useFileTransferActions({
    transfers,
    readyForTransfers,
    retryableFailedTasks,
    selectedFinishedIds,
    dialog: uiState.dialog,
    dispatch,
    setSelectedTaskIds,
    t,
  });

  // Announce filter count updates for assistive technology
  const filterMountedRef = useRef(false);
  useEffect(() => {
    if (!filterMountedRef.current) {
      filterMountedRef.current = true;
      return;
    }
    setLiveAnnouncement(
      t('xfer.live_showing_count', {
        shown: filteredTransfers.length,
        total: transferState.transfers.length,
      })
    );
  }, [
    directionFilter,
    filteredTransfers.length,
    query,
    statusFilter,
    t,
    transferState.transfers.length,
  ]);

  // Announce summary terminal status changes
  const prevSummaryKeyRef = useRef<string | null>(null);
  useEffect(() => {
    const key = `${transferState.summary.active}:${transferState.summary.completed}:${transferState.summary.failed}`;
    if (prevSummaryKeyRef.current !== null && prevSummaryKeyRef.current !== key) {
      setLiveAnnouncement(
        t('xfer.live_summary_update', {
          active: transferState.summary.active,
          completed: transferState.summary.completed,
          failed: transferState.summary.failed,
        })
      );
    }
    prevSummaryKeyRef.current = key;
  }, [
    t,
    transferState.summary.active,
    transferState.summary.completed,
    transferState.summary.failed,
  ]);

  // Keyboard shortcuts: '/' focuses search, 'r' refreshes queue
  const refreshRef = useRef(transfers.refresh);
  refreshRef.current = transfers.refresh;
  const anyModalOpen = uiState.dialog.kind !== 'none';

  useEffect(() => {
    if (archived || anyModalOpen) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.metaKey || event.ctrlKey || event.altKey) return;
      if (isEditableElement(event.target)) return;
      if (event.key === '/') {
        event.preventDefault();
        searchInputRef.current?.focus();
      } else if (event.key === 'r' || event.key === 'R') {
        event.preventDefault();
        void refreshRef.current(false);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [anyModalOpen, archived]);

  if (archived) {
    return (
      <EmptyState
        size="page"
        data-testid="transfers-archived-notice"
        picture={<FilesWireframe accent={false} locked />}
        title={t('empty.locked_archived', { tool: t('nav.transfers') })}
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

  if (offlineCachedMode && transferState.transfers.length === 0) {
    return (
      <EmptyState
        size="page"
        data-testid="transfers-offline-notice"
        icon={{ name: 'offline', tone: 'accent' }}
        title={t('empty.offline_tool', { tool: t('nav.transfers') })}
        description={t('empty.offline_tool_desc')}
        actions={packActions(
          onReconnect
            ? {
                label: t('ws.reconnect'),
                onClick: onReconnect,
                variant: 'secondary',
                icon: RefreshIcon,
                busy: reconnecting,
              }
            : null,
          onBackToFiles
            ? {
                label: t('xfer.back_to_files'),
                onClick: onBackToFiles,
                variant: 'ghost',
                icon: ArrowLeft01Icon,
                testId: 'xfer-back-to-files-btn',
              }
            : null
        )}
      />
    );
  }

  function openUploadDialog() {
    dispatch({
      type: 'OPEN_UPLOAD',
      targetDir: defaultRemoteDir || '/tmp',
      baseSettings: transferState.settings,
    });
  }

  function openDownloadDialog() {
    dispatch({
      type: 'OPEN_DOWNLOAD',
      remotePath: defaultRemoteDir ? appendDirSeparator(defaultRemoteDir) : '',
      baseSettings: transferState.settings,
    });
  }

  function toggleExpandTask(taskId: string) {
    setExpandedTaskIds((prev) => {
      const next = new Set(prev);
      if (next.has(taskId)) {
        next.delete(taskId);
      } else {
        next.add(taskId);
      }
      return next;
    });
  }

  function toggleSelectTask(taskId: string, checked: boolean) {
    setSelectedTaskIds((prev) => {
      const next = new Set(prev);
      if (checked) {
        next.add(taskId);
      } else {
        next.delete(taskId);
      }
      return next;
    });
  }

  function toggleSelectAllVisible(checked: boolean) {
    setSelectedTaskIds((prev) => {
      const next = new Set(prev);
      for (const id of selectableVisibleIds) {
        if (checked) {
          next.add(id);
        } else {
          next.delete(id);
        }
      }
      return next;
    });
  }

  const activeConfigSummary = formatTransferConfigSummary(transferState.settings, t);
  const statusFilterPills: Array<{
    key: string;
    label: string;
    count: number;
    testId: string;
    activeTone: string;
  }> = [
    {
      key: 'all',
      label: t('xfer.stat_total'),
      count: transferState.summary.total,
      testId: 'xfer-stat-total',
      activeTone: 'text-foreground',
    },
    {
      key: 'active',
      label: t('xfer.stat_active'),
      count: transferState.summary.active,
      testId: 'xfer-stat-active',
      activeTone: 'text-primary',
    },
    {
      key: 'completed',
      label: t('xfer.stat_completed'),
      count: transferState.summary.completed,
      testId: 'xfer-stat-completed',
      activeTone: 'text-status-ok',
    },
    {
      key: 'failed',
      label: t('xfer.stat_failed'),
      count: transferState.summary.failed,
      testId: 'xfer-stat-failed',
      activeTone: 'text-destructive',
    },
    {
      key: 'canceled',
      label: t('xfer.stat_canceled'),
      count: transferState.summary.canceled,
      testId: 'xfer-stat-canceled',
      activeTone: 'text-foreground',
    },
  ];

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-3" data-testid="file-transfers-view">
      <div className="sr-only" aria-live="polite" aria-atomic="true" data-testid="xfer-live-region">
        {liveAnnouncement}
      </div>

      {/* Compact Header + Primary Actions */}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          {onBackToFiles && (
            <Button
              type="button"
              size="sm"
              variant="outline"
              className="shrink-0"
              data-testid="xfer-back-to-files-btn"
              onClick={onBackToFiles}
            >
              <HugeiconsIcon icon={ArrowLeft01Icon} strokeWidth={2} data-icon="inline-start" />
              {t('xfer.back_to_files')}
            </Button>
          )}
          <h2 className="font-heading text-base font-semibold tracking-tight text-foreground">
            {t('xfer.title')}
          </h2>
        </div>

        <TooltipGroup side="bottom" sideOffset={4}>
          <div className="flex flex-wrap items-center gap-2">
            {retryableFailedTasks.length > 0 && (
              <DisabledTooltipWrapper reason={transfersDisabledReason} side="bottom">
                <Button
                  size="sm"
                  variant="ghost"
                  data-testid="xfer-retry-failed-btn"
                  disabled={!readyForTransfers || actions.retryingFailedBatch}
                  onClick={() => void actions.handleRetryAllFailed()}
                >
                  {actions.retryingFailedBatch ? (
                    <Spinner className="size-3" data-icon="inline-start" />
                  ) : (
                    <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
                  )}
                  {t('xfer.retry_failed_btn', { count: retryableFailedTasks.length })}
                </Button>
              </DisabledTooltipWrapper>
            )}
            <DisabledTooltipWrapper reason={transfersDisabledReason} side="bottom">
              <Button
                size="sm"
                data-testid="xfer-new-upload-btn"
                disabled={!readyForTransfers}
                onClick={openUploadDialog}
              >
                <HugeiconsIcon icon={Upload01Icon} strokeWidth={2} data-icon="inline-start" />
                {t('xfer.upload_files_btn')}
              </Button>
            </DisabledTooltipWrapper>
            <DisabledTooltipWrapper reason={transfersDisabledReason} side="bottom">
              <Button
                size="sm"
                variant="secondary"
                data-testid="xfer-new-download-btn"
                disabled={!readyForTransfers}
                onClick={openDownloadDialog}
              >
                <HugeiconsIcon icon={Download01Icon} strokeWidth={2} data-icon="inline-start" />
                {t('xfer.new_download_btn')}
              </Button>
            </DisabledTooltipWrapper>
            <Button
              size="sm"
              variant="destructive-ghost"
              data-testid="xfer-clear-finished-btn"
              disabled={finishedCount === 0 || actions.clearingFinished}
              onClick={() => dispatch({ type: 'OPEN_CLEAR_FINISHED' })}
            >
              <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} data-icon="inline-start" />
              {t('xfer.clear_finished_btn')}
            </Button>
            <TooltipLabel content={t('common.refresh')}>
              <Button
                size="icon-sm"
                variant="ghost"
                aria-label={t('common.refresh')}
                data-testid="xfer-refresh-btn"
                onClick={() => void transfers.refresh(false)}
              >
                <HugeiconsIcon
                  icon={RefreshIcon}
                  strokeWidth={2}
                  className={cn(showRefreshSpin && 'animate-spin')}
                />
              </Button>
            </TooltipLabel>
          </div>
        </TooltipGroup>
      </div>

      {/* Compact Cached Mode Scope Note */}
      {offlineCachedMode && (
        <div
          className="flex items-center gap-2 rounded-md border border-status-warn/30 bg-status-warn/5 px-3 py-1 text-xs text-muted-foreground"
          data-testid="transfers-offline-notice"
        >
          <HugeiconsIcon
            icon={Alert02Icon}
            strokeWidth={2}
            className="size-4 shrink-0 text-status-warn"
          />
          <span>{t('xfer.offline_notice')}</span>
        </div>
      )}

      {/* Compact Collapsible Transfer Parameters Bar */}
      <TransferSettingsPanel
        expanded={uiState.settingsExpanded}
        onToggleExpanded={() => dispatch({ type: 'TOGGLE_SETTINGS' })}
        activeConfigSummary={activeConfigSummary}
        atDefaultSettings={atDefaultSettings}
        settings={transferState.settings}
        onChangeSettings={transfers.updateSettings}
        onResetSettings={transfers.resetSettings}
        activeCarrier={activeCarrier}
        siteScopeEnabled={transferState.siteOverrideEnabled}
        onToggleSiteScope={transfers.setSiteOverrideEnabled}
        payloadSplitBytes={transferState.payloadSplitBytes}
      />

      {/* Interactive Status Strip + Filter / Sort Controls */}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div
          className="flex flex-wrap items-center gap-1"
          role="group"
          aria-label={t('xfer.filter_status_aria')}
        >
          {statusFilterPills.map((pill) => {
            const active = statusFilter === pill.key;
            const countClass = pill.count > 0 ? pill.activeTone : 'text-muted-foreground';
            return (
              <button
                key={pill.key}
                type="button"
                aria-pressed={active}
                data-testid={`xfer-pill-${pill.key}`}
                onClick={() => setStatusFilter(pill.key)}
                className={cn(
                  'inline-flex h-7 cursor-pointer items-center gap-2 rounded-md border px-2 text-xs transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring',
                  active
                    ? 'border-primary/40 bg-primary/10 font-medium text-foreground'
                    : 'border-border bg-card text-muted-foreground hover:bg-muted/60 hover:text-foreground'
                )}
              >
                <span>{pill.label}</span>
                <span
                  className={cn('font-mono text-2xs font-semibold tabular-nums', countClass)}
                  data-testid={pill.testId}
                >
                  {pill.count}
                </span>
              </button>
            );
          })}
        </div>

        <div className="flex flex-wrap items-center gap-2">
          {selectedFinishedIds.length > 0 && (
            <Button
              size="sm"
              variant="destructive"
              data-testid="xfer-delete-selected-btn"
              onClick={() => dispatch({ type: 'OPEN_DELETE_SELECTED' })}
            >
              <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} data-icon="inline-start" />
              {t('xfer.delete_selected_btn', { count: selectedFinishedIds.length })}
            </Button>
          )}
          <SegmentedControl
            size="sm"
            aria-label={t('xfer.filter_direction_aria')}
            value={directionFilter}
            onValueChange={(v) => setDirectionFilter(v)}
          >
            <SegmentedControlItem value="all" data-testid="xfer-tab-all">
              {t('xfer.filter_all')}
            </SegmentedControlItem>
            <SegmentedControlItem value="upload" data-testid="xfer-tab-uploads">
              {t('xfer.filter_uploads')}
            </SegmentedControlItem>
            <SegmentedControlItem value="download" data-testid="xfer-tab-downloads">
              {t('xfer.filter_downloads')}
            </SegmentedControlItem>
          </SegmentedControl>

          <InputGroup size="sm" className="w-48">
            <InputGroupAddon align="inline-start">
              <HugeiconsIcon icon={Search01Icon} strokeWidth={2} />
            </InputGroupAddon>
            <InputGroupInput
              ref={searchInputRef}
              aria-label={t('xfer.search_placeholder')}
              placeholder={t('xfer.search_placeholder')}
              data-testid="xfer-search-input"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Escape' && query) {
                  e.stopPropagation();
                  setQuery('');
                }
              }}
            />
            {query && (
              <InputGroupAddon align="inline-end">
                <button
                  type="button"
                  aria-label={t('common.clear')}
                  data-testid="xfer-search-clear-btn"
                  onClick={() => {
                    setQuery('');
                    searchInputRef.current?.focus();
                  }}
                  className="inline-flex size-6 cursor-pointer items-center justify-center rounded-sm text-muted-foreground hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                >
                  <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} className="size-3" />
                </button>
              </InputGroupAddon>
            )}
          </InputGroup>

          <NativeSelect
            size="sm"
            className="w-36"
            aria-label={t('xfer.sort_aria')}
            data-testid="xfer-sort-select"
            value={sortMode}
            onChange={(e) => setSortMode(e.target.value as TransferSortMode)}
          >
            <NativeSelectOption value="recent">{t('xfer.sort_recent')}</NativeSelectOption>
            <NativeSelectOption value="status">{t('xfer.sort_status')}</NativeSelectOption>
            <NativeSelectOption value="name">{t('xfer.sort_name')}</NativeSelectOption>
            <NativeSelectOption value="size">{t('xfer.sort_size')}</NativeSelectOption>
          </NativeSelect>
        </div>
      </div>

      {/* Transfers Table */}
      <ScrollArea
        orientation="both"
        className="min-h-[240px] flex-1 rounded-xl border bg-background"
        viewportClassName="pb-4"
      >
        <TooltipGroup side="top" sideOffset={4}>
          <Table
            data-testid="xfer-table"
            className="w-full min-w-[880px] table-fixed"
            containerClassName="overflow-visible"
          >
            <TableHeader className="sticky top-0 z-10 bg-background/95 backdrop-blur-xs">
              <TableRow className="hover:bg-transparent">
                <TableHead className="w-auto min-w-[272px]">
                  <div className="flex items-center gap-2">
                    <Checkbox
                      aria-label={t('xfer.select_all_finished')}
                      data-testid="xfer-select-all"
                      checked={allVisibleSelectableChecked}
                      indeterminate={someVisibleSelectableChecked}
                      disabled={selectableVisibleIds.length === 0}
                      onCheckedChange={(checked) => toggleSelectAllVisible(checked)}
                    />
                    <span>{t('xfer.col_file')}</span>
                  </div>
                </TableHead>
                <TableHead className="w-[156px]">{t('xfer.col_params')}</TableHead>
                <TableHead align="end" className="w-[162px]">
                  {t('xfer.col_progress')}
                </TableHead>
                <TableHead className="w-[144px]">{t('xfer.col_status')}</TableHead>
                <TableHead align="end" className="w-[144px]">
                  {t('xfer.col_actions')}
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {filteredTransfers.map((task) => (
                <TransferTaskRow
                  key={task.id}
                  task={task}
                  isExpanded={expandedTaskIds.has(task.id)}
                  isSelected={selectedTaskIds.has(task.id)}
                  readyForTransfers={readyForTransfers}
                  transfersDisabledReason={transfersDisabledReason}
                  cancelTaskActions={actions.cancelTaskActions}
                  retryTaskActions={actions.retryTaskActions}
                  onToggleExpand={toggleExpandTask}
                  onToggleSelect={toggleSelectTask}
                  onCancelTask={transfers.cancelTask}
                  onRetryTask={actions.handleRetrySingleTask}
                  onExportArtifact={transfers.exportArtifact}
                  onOpenPathInFiles={onOpenPathInFiles}
                  onRequestDelete={(target) => dispatch({ type: 'OPEN_DELETE_TASK', task: target })}
                />
              ))}

              {transferState.initialLoading &&
                transferState.transfers.length === 0 &&
                Array.from({ length: 4 }, (_, idx) => (
                  <TableRow key={`xfer-skel-${idx}`} className="hover:bg-transparent">
                    <TableCell>
                      <div className="flex items-start gap-2">
                        <Skeleton className="size-6 shrink-0 rounded-sm" />
                        <div className="flex flex-1 flex-col gap-1">
                          <Skeleton className="h-4 w-36" />
                          <Skeleton className="h-3 w-48" />
                        </div>
                      </div>
                    </TableCell>
                    <TableCell>
                      <div className="flex gap-1">
                        <Skeleton className="h-4 w-14" />
                        <Skeleton className="h-4 w-14" />
                      </div>
                    </TableCell>
                    <TableCell align="end">
                      <div className="flex flex-col items-end gap-1">
                        <Skeleton className="h-3 w-28" />
                        <Skeleton className="h-2 w-full" />
                      </div>
                    </TableCell>
                    <TableCell>
                      <Skeleton className="h-5 w-16 rounded-full" />
                    </TableCell>
                    <TableCell align="end">
                      <Skeleton className="ms-auto h-6 w-16" />
                    </TableCell>
                  </TableRow>
                ))}

              {!transferState.initialLoading &&
                transferState.transfers.length === 0 &&
                transferState.loadError && (
                  <TableRow className="hover:bg-transparent">
                    <TableCell colSpan={5} className="p-0">
                      <FailedState
                        size="page"
                        error={transferState.loadError}
                        title={t('empty.xfer_failed')}
                        reassurance={t('empty.xfer_failed_safe')}
                        onRetry={() => void transfers.refresh(false)}
                        retrying={transferState.retrying}
                      />
                    </TableCell>
                  </TableRow>
                )}

              {!transferState.initialLoading &&
                !transferState.loadError &&
                transferState.transfers.length === 0 && (
                  <TableRow className="hover:bg-transparent">
                    <TableCell colSpan={5} className="p-0">
                      <EmptyState
                        size="page"
                        data-testid="xfer-empty-state"
                        icon={{ name: 'transfer', tone: 'accent' }}
                        title={t('xfer.empty_title')}
                        description={t('xfer.empty_desc')}
                        actions={
                          readyForTransfers
                            ? packActions(
                                {
                                  label: t('xfer.upload_files_btn'),
                                  onClick: openUploadDialog,
                                  variant: 'primary',
                                  icon: Upload01Icon,
                                },
                                {
                                  label: t('xfer.new_download_btn'),
                                  onClick: openDownloadDialog,
                                  variant: 'secondary',
                                  icon: Download01Icon,
                                }
                              )
                            : undefined
                        }
                      />
                    </TableCell>
                  </TableRow>
                )}

              {transferState.transfers.length > 0 && filteredTransfers.length === 0 && (
                <TableRow className="hover:bg-transparent">
                  <TableCell colSpan={5} className="p-0">
                    <EmptyState
                      size="page"
                      data-testid="xfer-empty-state"
                      announce
                      icon={{ name: 'search', tone: 'accent' }}
                      title={
                        query.trim()
                          ? t('empty.xfer_no_match_query', { query: query.trim() })
                          : t('xfer.empty_filtered')
                      }
                      description={t('empty.xfer_filter_desc')}
                      actions={[
                        {
                          label: t('empty.clear_filters'),
                          onClick: () => {
                            setQuery('');
                            setDirectionFilter('all');
                            setStatusFilter('all');
                          },
                          variant: 'secondary',
                        },
                      ]}
                    />
                  </TableCell>
                </TableRow>
              )}
            </TableBody>
          </Table>
        </TooltipGroup>
      </ScrollArea>

      <TransferDialogs
        dialog={uiState.dialog}
        dispatch={dispatch}
        activeSettings={transferState.settings}
        activeCarrier={activeCarrier}
        payloadSplitBytes={transferState.payloadSplitBytes}
        selectedFinishedCount={selectedFinishedIds.length}
        finishedCount={finishedCount}
        submittingUpload={actions.submittingUpload}
        submittingDownload={actions.submittingDownload}
        deletingTask={actions.deletingTask}
        deletingSelected={actions.deletingSelected}
        clearingFinished={actions.clearingFinished}
        conflictHandledRef={actions.conflictHandledRef}
        onSubmitUpload={actions.handleSubmitUpload}
        onSubmitDownload={actions.handleSubmitDownload}
        onDeleteSingleTask={actions.handleDeleteSingleTask}
        onDeleteSelected={actions.handleDeleteSelected}
        onClearFinished={actions.handleClearFinished}
        onQueueUploadItems={actions.queueUploadItems}
      />
    </div>
  );
};
