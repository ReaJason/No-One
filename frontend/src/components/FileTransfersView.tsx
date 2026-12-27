import React, { useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  AlertCircleIcon,
  ArrowLeft01Icon,
  ArrowRight01Icon,
  Cancel01Icon,
  CheckmarkCircle02Icon,
  CloudDownloadIcon,
  Copy01Icon,
  Delete02Icon,
  Download01Icon,
  FolderOpenIcon,
  PlayIcon,
  RefreshIcon,
  Search01Icon,
  SlidersHorizontalIcon,
  Upload01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { ApiError, MAX_ASYNC_UPLOAD_BYTES, classifyError } from '@/api';
import { EmptyState, type EmptyAction } from '@/components/empty/EmptyState';
import { FilesWireframe } from '@/components/empty/EmptyWireframes';
import { FailedState } from '@/components/empty/FailedState';
import {
  appendDirSeparator,
  fmtSize,
  getParentRemotePath,
  getRemoteBaseName,
  joinRemotePath,
} from '@/components/file-manager/pathUtils';
import { TransferSettingsFields } from '@/components/file-manager/TransferSettingsFields';
import { TransferTaskDetailRow } from '@/components/file-manager/TransferTaskDetailRow';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { ScrollArea } from '@/components/ui/scroll-area';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Field, FieldGroup, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { InputGroup, InputGroupAddon, InputGroupInput } from '@/components/ui/input-group';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { Progress } from '@/components/ui/progress';
import { RadioGroup, RadioOption } from '@/components/ui/radio-group';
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
import { pushToast } from '@/components/ui/toast';
import {
  DisabledTooltipWrapper,
  TooltipGroup,
  TooltipGroupStrip,
  TooltipLabel,
  TruncatedTooltip,
} from '@/components/ui/tooltip';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { usePendingItemActions } from '@/hooks/usePendingAction';
import {
  checksumLabel,
  formatTransferConfigSummary,
  useSiteTransferState,
  type SiteTransfersController,
  type UploadConflict,
  type UploadQueueItem,
} from '@/hooks/useSiteTransfers';
import { copyText } from '@/lib/clipboard';
import { useI18n, type TranslateFn } from '@/lib/i18n';
import { formatLocalDateTime, formatRelativeTime } from '@/lib/time';
import {
  estimateEtaSeconds,
  formatChunkSize,
  formatEta,
  formatTransferDuration,
  formatTransferSpeed,
  isDefaultTransferSettings,
} from '@/lib/transferSettings';
import type { FileTransferTask, Site, TransferDestination } from '@/types';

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

type TransferSortMode = 'recent' | 'status' | 'name' | 'size';

function packActions(
  first: EmptyAction | null,
  second: EmptyAction | null
): readonly [EmptyAction] | readonly [EmptyAction, EmptyAction] | undefined {
  if (first && second) return [first, second] as const;
  if (first) return [first] as const;
  if (second) return [second] as const;
  return undefined;
}

function taskProgressPct(task: FileTransferTask): number {
  if (task.status === 'completed') return 100;
  if (task.total_bytes > 0) {
    return Math.min(100, Math.round((task.transferred_bytes / task.total_bytes) * 100));
  }
  if (task.total_chunks > 0) {
    return Math.min(100, Math.round((task.completed_chunks / task.total_chunks) * 100));
  }
  return 0;
}

function progressIndicatorTone(status: FileTransferTask['status']): string {
  switch (status) {
    case 'completed':
      return 'bg-status-ok';
    case 'failed':
      return 'bg-destructive';
    case 'canceled':
      return 'bg-muted-foreground/45';
    default:
      return 'bg-primary';
  }
}

function resolveTransferDisabledReason(
  site: Site,
  offlineCachedMode: boolean,
  t: TranslateFn
): string | undefined {
  if (offlineCachedMode) return t('xfer.disabled_offline');
  if (site.runtime === 'asp') return t('xfer.disabled_asp_unsupported');
  if (site.status === 'pending_deploy') return t('xfer.disabled_pending_deploy');
  if (!site.endpoint || !site.credential_bound) return t('xfer.disabled_not_ready');
  return undefined;
}

function resolveDestinationMeta(
  task: FileTransferTask,
  t: TranslateFn
): { label: string; tooltip?: string } {
  if (task.direction === 'upload') {
    return { label: t('xfer.dir_upload') };
  }
  if (task.destination === 'workspace') {
    return {
      label: t('xfer.dest_workspace'),
      tooltip: t('xfer.dest_workspace_tooltip'),
    };
  }
  if (task.local_path) {
    return {
      label: t('xfer.dest_local_file'),
      tooltip: t('xfer.dest_local_file_tooltip'),
    };
  }
  return {
    label: t('xfer.dest_browser'),
    tooltip: t('xfer.dest_browser_tooltip'),
  };
}

function statusSortRank(status: FileTransferTask['status']): number {
  switch (status) {
    case 'failed':
      return 0;
    case 'running':
      return 1;
    case 'queued':
      return 2;
    case 'canceled':
      return 3;
    case 'completed':
      return 4;
  }
}

function taskTimestampMs(task: FileTransferTask): number {
  const ts = task.updated_at || task.finished_at || task.created_at;
  const ms = ts ? Date.parse(ts) : Number.NaN;
  return Number.isNaN(ms) ? 0 : ms;
}

function compareTransferTasks(
  a: FileTransferTask,
  b: FileTransferTask,
  sortMode: TransferSortMode
): number {
  if (sortMode === 'status') {
    const rankDiff = statusSortRank(a.status) - statusSortRank(b.status);
    if (rankDiff !== 0) return rankDiff;
    return taskTimestampMs(b) - taskTimestampMs(a);
  }
  if (sortMode === 'name') {
    return a.file_name.localeCompare(b.file_name);
  }
  if (sortMode === 'size') {
    const sizeDiff = (b.total_bytes || 0) - (a.total_bytes || 0);
    if (sizeDiff !== 0) return sizeDiff;
    return taskTimestampMs(b) - taskTimestampMs(a);
  }
  return taskTimestampMs(b) - taskTimestampMs(a);
}

function buildTaskErrorInlineText(task: FileTransferTask, fallbackSummary: string): string {
  const code = (task.error_code || '').trim();
  const msg = (task.error_message || '').trim();
  if (code && msg) {
    return msg.startsWith(code) ? msg : `${code}: ${msg}`;
  }
  if (msg) return msg;
  if (code) return code;
  return fallbackSummary;
}

function isEditableElement(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  const tag = target.tagName;
  return tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || target.isContentEditable;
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
  const { t, locale } = useI18n();
  const [directionFilter, setDirectionFilter] = useState<'all' | 'upload' | 'download'>('all');
  const [statusFilter, setStatusFilter] = useState<string>('all');
  const [sortMode, setSortMode] = useState<TransferSortMode>('recent');
  const [query, setQuery] = useState('');
  const [settingsExpanded, setSettingsExpanded] = useState(false);
  const [expandedTaskIds, setExpandedTaskIds] = useState<Set<string>>(() => new Set());
  const [selectedTaskIds, setSelectedTaskIds] = useState<Set<string>>(() => new Set());
  const [retryingFailedBatch, setRetryingFailedBatch] = useState(false);

  // Queue upload dialog state
  const [uploadDialogOpen, setUploadDialogOpen] = useState(false);
  const [uploadTargetDir, setUploadTargetDir] = useState('');
  const [uploadFiles, setUploadFiles] = useState<File[]>([]);
  const [uploadRejectedNames, setUploadRejectedNames] = useState<string[]>([]);
  const [uploadOverwrite, setUploadOverwrite] = useState(false);
  const [submittingUpload, setSubmittingUpload] = useState(false);
  const [uploadConflict, setUploadConflict] = useState<UploadConflict | null>(null);
  const conflictHandledRef = useRef(false);
  const dialogUploadInputRef = useRef<HTMLInputElement | null>(null);
  const searchInputRef = useRef<HTMLInputElement | null>(null);

  // Queue download dialog state
  const [downloadDialogOpen, setDownloadDialogOpen] = useState(false);
  const [downloadRemotePath, setDownloadRemotePath] = useState('');
  const [downloadDestination, setDownloadDestination] =
    useState<Exclude<TransferDestination, 'remote'>>('workspace');
  const [downloadSaveAs, setDownloadSaveAs] = useState('');
  const [submittingDownload, setSubmittingDownload] = useState(false);

  // Destructive action confirmation state
  const [deleteTarget, setDeleteTarget] = useState<FileTransferTask | null>(null);
  const [deletingTask, setDeletingTask] = useState(false);
  const [deleteSelectedConfirmOpen, setDeleteSelectedConfirmOpen] = useState(false);
  const [deletingSelected, setDeletingSelected] = useState(false);
  const [clearFinishedConfirmOpen, setClearFinishedConfirmOpen] = useState(false);
  const [clearingFinished, setClearingFinished] = useState(false);
  const [retryingTaskIds, setRetryingTaskIds] = useState<Set<string>>(() => new Set());
  const retryingTaskIdsRef = useRef<Set<string>>(new Set());
  const cancelTaskActions = usePendingItemActions();
  const [liveAnnouncement, setLiveAnnouncement] = useState('');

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
  const anyModalOpen =
    uploadDialogOpen ||
    downloadDialogOpen ||
    Boolean(deleteTarget) ||
    deleteSelectedConfirmOpen ||
    clearFinishedConfirmOpen ||
    Boolean(uploadConflict);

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
    setUploadTargetDir(defaultRemoteDir || '/tmp');
    setUploadFiles([]);
    setUploadRejectedNames([]);
    setUploadOverwrite(false);
    setUploadDialogOpen(true);
  }

  function openDownloadDialog() {
    setDownloadRemotePath(defaultRemoteDir ? appendDirSeparator(defaultRemoteDir) : '');
    setDownloadDestination('workspace');
    setDownloadSaveAs('');
    setDownloadDialogOpen(true);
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

  async function handleRetrySingleTask(taskId: string, useCurrentSettings = true, restart = false) {
    if (!readyForTransfers || retryingTaskIdsRef.current.has(taskId)) return;
    retryingTaskIdsRef.current.add(taskId);
    setRetryingTaskIds(new Set(retryingTaskIdsRef.current));
    try {
      await transfers.retryTask(taskId, useCurrentSettings, restart);
    } finally {
      retryingTaskIdsRef.current.delete(taskId);
      setRetryingTaskIds(new Set(retryingTaskIdsRef.current));
    }
  }

  async function handleRetryAllFailed() {
    if (!readyForTransfers || retryableFailedTasks.length === 0 || retryingFailedBatch) return;
    setRetryingFailedBatch(true);
    try {
      let succeededCount = 0;
      for (const task of retryableFailedTasks) {
        const ok = await transfers.retryTask(task.id, true, false);
        if (ok) succeededCount++;
      }
      if (succeededCount > 0) {
        pushToast(t('xfer.retry_failed_started', { count: succeededCount }), 'info');
      }
    } finally {
      setRetryingFailedBatch(false);
    }
  }

  async function handleDeleteSelected() {
    if (selectedFinishedIds.length === 0) return;
    setDeletingSelected(true);
    try {
      const targetIds = [...selectedFinishedIds];
      const deletedIds: string[] = [];
      for (const id of targetIds) {
        const ok = await transfers.deleteTask(id);
        if (ok) deletedIds.push(id);
      }
      if (deletedIds.length > 0) {
        setSelectedTaskIds((prev) => {
          const next = new Set(prev);
          for (const id of deletedIds) next.delete(id);
          return next;
        });
        pushToast(t('xfer.toast_removed_selected', { count: deletedIds.length }), 'success');
      }
      if (deletedIds.length === targetIds.length) {
        setDeleteSelectedConfirmOpen(false);
      }
    } finally {
      setDeletingSelected(false);
    }
  }

  async function queueUploadItems(items: UploadQueueItem[]): Promise<boolean> {
    if (items.length === 0) return false;
    setSubmittingUpload(true);
    let hadConflict = false;
    try {
      const created = await transfers.enqueueUploads(items, {
        onConflict: (conflict) => {
          hadConflict = true;
          conflictHandledRef.current = false;
          setUploadConflict(conflict);
        },
      });
      return created.length > 0 || hadConflict;
    } finally {
      setSubmittingUpload(false);
    }
  }

  async function handleSubmitUpload(e: React.FormEvent) {
    e.preventDefault();
    const dir = uploadTargetDir.trim();
    if (!dir || uploadFiles.length === 0) return;
    const items: UploadQueueItem[] = uploadFiles.map((file) => ({
      remotePath: joinRemotePath(dir, file.name),
      file,
      overwrite: uploadOverwrite,
    }));
    const handled = await queueUploadItems(items);
    if (handled) {
      setUploadDialogOpen(false);
      setUploadFiles([]);
    }
  }

  async function handleSubmitDownload(e: React.FormEvent) {
    e.preventDefault();
    const remotePath = downloadRemotePath.trim();
    if (!remotePath) return;
    setSubmittingDownload(true);
    try {
      const task = await transfers.enqueueDownload({
        remotePath,
        destination: downloadDestination,
        saveAs: downloadSaveAs.trim() || undefined,
      });
      if (task) {
        setDownloadDialogOpen(false);
        setDownloadRemotePath('');
        setDownloadSaveAs('');
      }
    } finally {
      setSubmittingDownload(false);
    }
  }

  function renderStatusBadge(task: FileTransferTask) {
    switch (task.status) {
      case 'queued':
        return (
          <Badge key="queued" variant="secondary" data-testid={`xfer-status-${task.id}`}>
            {t('xfer.status_queued')}
          </Badge>
        );
      case 'running':
        return (
          <Badge key="running" variant="default" data-testid={`xfer-status-${task.id}`}>
            <Spinner className="size-3" data-icon="inline-start" />
            {t('xfer.status_running')}
          </Badge>
        );
      case 'completed':
        return (
          <Badge
            key="completed"
            variant="outline"
            className="border-status-ok/40 bg-status-ok/10 text-status-ok"
            data-testid={`xfer-status-${task.id}`}
          >
            <HugeiconsIcon icon={CheckmarkCircle02Icon} strokeWidth={2} data-icon="inline-start" />
            {t('xfer.status_completed')}
          </Badge>
        );
      case 'failed':
        return (
          <Badge key="failed" variant="destructive" data-testid={`xfer-status-${task.id}`}>
            <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} data-icon="inline-start" />
            {t('xfer.status_failed')}
          </Badge>
        );
      case 'canceled':
        return (
          <Badge
            key="canceled"
            variant="outline"
            className="bg-muted/60 text-muted-foreground"
            data-testid={`xfer-status-${task.id}`}
          >
            {t('xfer.status_canceled')}
          </Badge>
        );
    }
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

  const conflictRemotePath = uploadConflict?.item.remotePath || '';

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
                  disabled={!readyForTransfers || retryingFailedBatch}
                  onClick={() => void handleRetryAllFailed()}
                >
                  {retryingFailedBatch ? (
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
              disabled={finishedCount === 0 || clearingFinished}
              onClick={() => setClearFinishedConfirmOpen(true)}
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

      {/* Compact Cached Mode Scope Note (avoids stacking a second tall banner) */}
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

      {/* Compact Collapsible Transfer Parameters Bar (Collapsed by Default) */}
      <section className="rounded-xl border bg-card" data-testid="xfer-settings-panel">
        <div className="flex flex-wrap items-center justify-between gap-2 px-3 py-2">
          <button
            type="button"
            className="inline-flex cursor-pointer items-center gap-2 rounded-md px-1 py-0 text-xs font-medium text-foreground transition-colors hover:text-primary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            data-testid="xfer-settings-toggle"
            aria-expanded={settingsExpanded}
            aria-controls="xfer-settings-body"
            onClick={() => setSettingsExpanded((v) => !v)}
          >
            <HugeiconsIcon
              icon={ArrowRight01Icon}
              strokeWidth={2}
              className={cn(
                'size-4 shrink-0 text-muted-foreground transition-transform duration-150',
                settingsExpanded && 'rotate-90'
              )}
            />
            <HugeiconsIcon
              icon={SlidersHorizontalIcon}
              strokeWidth={2}
              className="size-4 shrink-0 text-muted-foreground"
            />
            <span>{t('xfer.settings_panel_title')}</span>
            <Badge
              variant="outline"
              className="font-mono text-2xs font-normal text-muted-foreground"
              data-testid="xfer-active-config-badge"
            >
              {activeConfigSummary}
            </Badge>
          </button>

          {settingsExpanded && (
            <Button
              type="button"
              size="xs"
              variant="ghost"
              data-testid="xfer-settings-reset-btn"
              disabled={atDefaultSettings}
              onClick={() => {
                transfers.resetSettings();
                pushToast(t('xfer.toast_settings_reset'), 'info');
              }}
            >
              {t('xfer.settings_reset')}
            </Button>
          )}
        </div>
        {settingsExpanded && (
          <div id="xfer-settings-body" className="border-t p-3">
            <TransferSettingsFields
              settings={transferState.settings}
              onChange={transfers.updateSettings}
              compact
              idPrefix="xfer-page"
              activeCarrier={activeCarrier}
            />
          </div>
        )}
      </section>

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
              onClick={() => setDeleteSelectedConfirmOpen(true)}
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
              {filteredTransfers.map((task) => {
                const pct = taskProgressPct(task);
                const etaSec =
                  task.status === 'running'
                    ? estimateEtaSeconds(
                        task.transferred_bytes,
                        task.total_bytes,
                        task.speed_bytes_per_sec
                      )
                    : null;
                const isActive = task.status === 'queued' || task.status === 'running';
                const isExpanded = expandedTaskIds.has(task.id);
                const isSelected = selectedTaskIds.has(task.id);
                const algoLabel = checksumLabel(task.checksum_algorithm, t);
                const remoteTarget = task.resolved_remote_path || task.remote_path;
                const destMeta = resolveDestinationMeta(task, t);
                const timestampRef = task.finished_at || task.updated_at || task.created_at;
                const duration = formatTransferDuration(task.started_at, task.finished_at);
                const taskError =
                  task.status === 'failed' && (task.error_code || task.error_message)
                    ? classifyError(
                        new ApiError(task.error_code || 'unknown', task.error_message || '', 0),
                        locale
                      )
                    : null;
                const inlineErrorText = taskError
                  ? buildTaskErrorInlineText(task, taskError.summary)
                  : '';
                const destinationBadge = (
                  <Badge variant="outline" className="h-5 shrink-0 px-2 text-2xs">
                    {destMeta.label}
                  </Badge>
                );

                return (
                  <React.Fragment key={task.id}>
                    <TableRow data-testid={`xfer-row-${task.file_name}`}>
                      <TableCell className="overflow-hidden align-top">
                        <div className="flex items-start gap-2">
                          <div className="flex shrink-0 items-center gap-1 pt-0">
                            <Checkbox
                              aria-label={t('xfer.select_task', { name: task.file_name })}
                              data-testid={`xfer-select-${task.id}`}
                              disabled={isActive}
                              checked={isSelected}
                              onCheckedChange={(checked) => toggleSelectTask(task.id, checked)}
                            />
                            <TooltipLabel content={t('xfer.expand_details')}>
                              <button
                                type="button"
                                aria-label={t('xfer.expand_details')}
                                aria-expanded={isExpanded}
                                data-testid={`xfer-expand-${task.id}`}
                                onClick={() => toggleExpandTask(task.id)}
                                className="inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-sm text-muted-foreground hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                              >
                                <HugeiconsIcon
                                  icon={ArrowRight01Icon}
                                  strokeWidth={2}
                                  className={cn(
                                    'size-4 transition-transform duration-150',
                                    isExpanded && 'rotate-90'
                                  )}
                                />
                              </button>
                            </TooltipLabel>
                            <span
                              className={cn(
                                'inline-flex size-6 shrink-0 items-center justify-center rounded-sm border',
                                task.direction === 'upload'
                                  ? 'border-primary/35 bg-primary/10 text-primary'
                                  : 'border-border bg-secondary text-foreground'
                              )}
                            >
                              <HugeiconsIcon
                                icon={task.direction === 'upload' ? Upload01Icon : Download01Icon}
                                strokeWidth={2}
                                className="size-4"
                              />
                            </span>
                          </div>
                          <div className="flex min-w-0 flex-1 flex-col gap-1">
                            <div className="flex min-w-0 items-center gap-2">
                              <TruncatedTooltip
                                content={task.file_name}
                                className="min-w-0 flex-1 font-mono text-xs font-medium text-foreground"
                              >
                                {task.file_name}
                              </TruncatedTooltip>
                              {destMeta.tooltip ? (
                                <TooltipLabel content={destMeta.tooltip}>
                                  <span>{destinationBadge}</span>
                                </TooltipLabel>
                              ) : (
                                destinationBadge
                              )}
                            </div>
                            <div className="flex min-w-0 items-center gap-1">
                              <TruncatedTooltip
                                content={remoteTarget}
                                className="min-w-0 flex-1 font-mono text-2xs text-muted-foreground"
                              >
                                {remoteTarget}
                              </TruncatedTooltip>
                              <TooltipLabel content={t('common.copy_path')}>
                                <button
                                  type="button"
                                  aria-label={t('common.copy_path')}
                                  className="inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-sm text-muted-foreground hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                                  onClick={async () => {
                                    if (await copyText(remoteTarget)) {
                                      pushToast(t('fm.toast_copied_path'), 'success');
                                    }
                                  }}
                                >
                                  <HugeiconsIcon
                                    icon={Copy01Icon}
                                    strokeWidth={2}
                                    className="size-4"
                                  />
                                </button>
                              </TooltipLabel>
                            </div>
                            {task.local_path && (
                              <div className="flex min-w-0 items-center gap-1">
                                <TruncatedTooltip
                                  content={task.local_path}
                                  className="min-w-0 flex-1 font-mono text-2xs text-muted-foreground"
                                >
                                  {task.local_path}
                                </TruncatedTooltip>
                                <TooltipLabel content={t('xfer.copy_local_path')}>
                                  <button
                                    type="button"
                                    aria-label={t('xfer.copy_local_path')}
                                    data-testid={`xfer-copy-local-${task.id}`}
                                    className="inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-sm text-muted-foreground hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                                    onClick={async () => {
                                      if (await copyText(task.local_path || '')) {
                                        pushToast(t('xfer.toast_copied_local_path'), 'success');
                                      }
                                    }}
                                  >
                                    <HugeiconsIcon
                                      icon={Copy01Icon}
                                      strokeWidth={2}
                                      className="size-4"
                                    />
                                  </button>
                                </TooltipLabel>
                              </div>
                            )}
                          </div>
                        </div>
                      </TableCell>

                      <TableCell className="align-top">
                        <div className="flex flex-col gap-1">
                          <div className="flex flex-wrap items-center gap-1">
                            <Badge
                              variant="secondary"
                              className="h-5 shrink-0 px-2 font-mono text-2xs whitespace-nowrap tabular-nums"
                              data-testid={`xfer-chunk-${task.id}`}
                            >
                              {formatChunkSize(task.chunk_size)}
                            </Badge>
                            <Badge
                              variant="outline"
                              className={cn(
                                'h-5 shrink-0 px-2 font-mono text-2xs whitespace-nowrap',
                                !task.verify_checksum && 'border-dashed text-muted-foreground'
                              )}
                              data-testid={`xfer-algo-${task.id}`}
                            >
                              {algoLabel}
                            </Badge>
                          </div>
                          {task.checksum_verified && task.checksum ? (
                            <TooltipLabel content={t('xfer.copy_checksum', { algo: algoLabel })}>
                              <button
                                type="button"
                                className="inline-flex w-fit cursor-pointer items-center gap-1 rounded-sm font-mono text-2xs text-status-ok hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                                data-testid={`xfer-checksum-${task.id}`}
                                onClick={async () => {
                                  if (await copyText(task.checksum || '')) {
                                    pushToast(t('xfer.toast_copied_checksum'), 'success');
                                  }
                                }}
                              >
                                <span>{task.checksum.slice(0, 16)}…</span>
                                <HugeiconsIcon
                                  icon={Copy01Icon}
                                  strokeWidth={2}
                                  className="size-3"
                                />
                              </button>
                            </TooltipLabel>
                          ) : task.status === 'completed' && !task.verify_checksum ? (
                            <span className="text-2xs text-muted-foreground">
                              {t('xfer.unverified_badge')}
                            </span>
                          ) : null}
                        </div>
                      </TableCell>

                      <TableCell align="end" className="align-top">
                        <div className="flex flex-col gap-1">
                          <div className="flex items-center justify-between gap-2 font-mono text-2xs tabular-nums">
                            <span className="truncate">
                              {fmtSize(task.transferred_bytes, false)}
                              {task.total_bytes > 0 ? ` / ${fmtSize(task.total_bytes, false)}` : ''}
                            </span>
                            <span className="shrink-0 text-muted-foreground">{pct}%</span>
                          </div>
                          <Progress
                            value={pct}
                            aria-label={task.file_name}
                            indicatorClassName={progressIndicatorTone(task.status)}
                          />
                          <div className="flex flex-wrap items-center gap-x-2 gap-y-0 font-mono text-2xs tabular-nums text-muted-foreground">
                            <span>
                              {t('xfer.chunks_progress', {
                                done: task.completed_chunks,
                                total:
                                  task.total_chunks > 0 ? task.total_chunks : task.completed_chunks,
                              })}
                            </span>
                            {task.status === 'failed' &&
                              task.resumable &&
                              (task.resume_offset || 0) > 0 && (
                                <span
                                  className="text-primary"
                                  data-testid={`xfer-resumable-${task.id}`}
                                >
                                  ·{' '}
                                  {t('xfer.resumable_badge', {
                                    offset: fmtSize(task.resume_offset || 0, false),
                                  })}
                                </span>
                              )}
                            {(task.retry_count || 0) > 0 && (
                              <span
                                className="text-status-warn"
                                data-testid={`xfer-retries-${task.id}`}
                              >
                                · {t('xfer.chunk_retries', { count: task.retry_count || 0 })}
                              </span>
                            )}
                            {task.speed_bytes_per_sec > 0 && (
                              <span>· {formatTransferSpeed(task.speed_bytes_per_sec)}</span>
                            )}
                            {etaSec !== null && (
                              <span>· {t('xfer.eta_label', { eta: formatEta(etaSec) })}</span>
                            )}
                          </div>
                        </div>
                      </TableCell>

                      <TableCell className="align-top whitespace-normal">
                        <div className="flex min-w-0 flex-col gap-1">
                          <div className="flex flex-wrap items-center gap-1">
                            {renderStatusBadge(task)}
                          </div>
                          {timestampRef && (
                            <TooltipLabel content={formatLocalDateTime(timestampRef)}>
                              <span
                                className="w-fit font-mono text-2xs tabular-nums text-muted-foreground"
                                data-testid={`xfer-time-${task.id}`}
                              >
                                {formatRelativeTime(timestampRef, locale)}
                                {duration ? ` · ${duration}` : ''}
                              </span>
                            </TooltipLabel>
                          )}
                          {taskError && (
                            <TooltipLabel content={inlineErrorText}>
                              <button
                                type="button"
                                data-testid={`xfer-error-${task.id}`}
                                onClick={() => toggleExpandTask(task.id)}
                                className="line-clamp-2 w-full cursor-pointer text-left text-2xs leading-snug break-words text-destructive hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                              >
                                {inlineErrorText}
                              </button>
                            </TooltipLabel>
                          )}
                        </div>
                      </TableCell>

                      <TableCell align="end" className="align-top">
                        <TooltipGroupStrip className="flex items-center justify-end gap-1">
                          {isActive && (
                            <TooltipLabel content={t('xfer.action_cancel')}>
                              <Button
                                size="xs"
                                variant="destructive-ghost"
                                data-testid={`xfer-cancel-${task.id}`}
                                disabled={cancelTaskActions.isPending(task.id)}
                                onClick={() =>
                                  void cancelTaskActions.run(task.id, () =>
                                    transfers.cancelTask(task.id)
                                  )
                                }
                              >
                                {cancelTaskActions.isShowingSpinner(task.id) ? (
                                  <Spinner data-icon="inline-start" />
                                ) : (
                                  <HugeiconsIcon
                                    icon={Cancel01Icon}
                                    strokeWidth={2}
                                    data-icon="inline-start"
                                  />
                                )}
                                {t('xfer.action_cancel')}
                              </Button>
                            </TooltipLabel>
                          )}
                          {!isActive && task.can_retry && task.status !== 'completed' && (
                            <>
                              <DisabledTooltipWrapper reason={transfersDisabledReason}>
                                <TooltipLabel
                                  content={
                                    task.resumable
                                      ? t('xfer.action_resume_tooltip')
                                      : t('xfer.action_retry_tooltip')
                                  }
                                >
                                  <Button
                                    size="xs"
                                    variant="ghost"
                                    data-testid={`xfer-retry-${task.id}`}
                                    disabled={!readyForTransfers || retryingTaskIds.has(task.id)}
                                    onClick={() => void handleRetrySingleTask(task.id, true, false)}
                                  >
                                    {retryingTaskIds.has(task.id) ? (
                                      <Spinner data-icon="inline-start" />
                                    ) : (
                                      <HugeiconsIcon
                                        icon={task.resumable ? PlayIcon : RefreshIcon}
                                        strokeWidth={2}
                                        data-icon="inline-start"
                                      />
                                    )}
                                    {task.resumable
                                      ? t('xfer.action_resume')
                                      : t('xfer.action_retry')}
                                  </Button>
                                </TooltipLabel>
                              </DisabledTooltipWrapper>
                              {task.resumable && (
                                <DisabledTooltipWrapper reason={transfersDisabledReason}>
                                  <TooltipLabel content={t('xfer.action_restart_tooltip')}>
                                    <Button
                                      size="icon-xs"
                                      variant="ghost"
                                      aria-label={t('xfer.action_restart')}
                                      data-testid={`xfer-restart-${task.id}`}
                                      disabled={!readyForTransfers || retryingTaskIds.has(task.id)}
                                      onClick={() =>
                                        void handleRetrySingleTask(task.id, true, true)
                                      }
                                    >
                                      <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} />
                                    </Button>
                                  </TooltipLabel>
                                </DisabledTooltipWrapper>
                              )}
                            </>
                          )}
                          {task.direction === 'download' &&
                            task.status === 'completed' &&
                            task.artifact_available && (
                              <TooltipLabel content={t('xfer.action_save_local')}>
                                <Button
                                  size="icon-xs"
                                  variant="ghost"
                                  aria-label={t('xfer.action_save_local')}
                                  data-testid={`xfer-save-local-${task.id}`}
                                  onClick={() => void transfers.exportArtifact(task, false)}
                                >
                                  <HugeiconsIcon icon={CloudDownloadIcon} strokeWidth={2} />
                                </Button>
                              </TooltipLabel>
                            )}
                          {onOpenPathInFiles && (
                            <TooltipLabel content={t('xfer.action_open_dir')}>
                              <Button
                                size="icon-xs"
                                variant="ghost"
                                aria-label={t('xfer.action_open_dir')}
                                data-testid={`xfer-open-dir-${task.id}`}
                                onClick={() => onOpenPathInFiles(getParentRemotePath(remoteTarget))}
                              >
                                <HugeiconsIcon icon={FolderOpenIcon} strokeWidth={2} />
                              </Button>
                            </TooltipLabel>
                          )}
                          {!isActive && (
                            <TooltipLabel content={t('xfer.action_remove')}>
                              <Button
                                size="icon-xs"
                                variant="destructive-ghost"
                                aria-label={t('xfer.action_remove')}
                                data-testid={`xfer-delete-${task.id}`}
                                onClick={() => setDeleteTarget(task)}
                              >
                                <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} />
                              </Button>
                            </TooltipLabel>
                          )}
                        </TooltipGroupStrip>
                      </TableCell>
                    </TableRow>
                    {isExpanded && (
                      <TransferTaskDetailRow task={task} colSpan={5} algoLabel={algoLabel} />
                    )}
                  </React.Fragment>
                );
              })}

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

      {/* Queue Async Upload Dialog */}
      <Dialog open={uploadDialogOpen} onOpenChange={setUploadDialogOpen}>
        <DialogContent className="sm:max-w-lg" data-testid="xfer-upload-modal">
          <DialogHeader>
            <DialogTitle>{t('xfer.upload_dialog_title')}</DialogTitle>
          </DialogHeader>
          <form onSubmit={handleSubmitUpload} className="flex flex-col gap-4">
            <FieldGroup>
              <Field>
                <FieldLabel htmlFor="xfer-upload-dir-input">
                  {t('xfer.upload_remote_dir')}
                </FieldLabel>
                <Input
                  id="xfer-upload-dir-input"
                  size="sm"
                  className="font-mono"
                  data-testid="xfer-upload-dir-input"
                  value={uploadTargetDir}
                  onChange={(e) => setUploadTargetDir(e.target.value)}
                  placeholder={t('xfer.upload_remote_dir_placeholder')}
                  required
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="xfer-upload-file-input">
                  {t('xfer.upload_pick_files')}
                </FieldLabel>
                <div className="flex items-center gap-2">
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    data-testid="xfer-upload-pick-btn"
                    onClick={() => dialogUploadInputRef.current?.click()}
                  >
                    <HugeiconsIcon icon={Upload01Icon} strokeWidth={2} data-icon="inline-start" />
                    {uploadFiles.length > 0
                      ? t('xfer.add_more_files')
                      : t('xfer.upload_pick_files')}
                  </Button>
                  <span className="text-xs text-muted-foreground">
                    {uploadFiles.length > 0
                      ? t('xfer.upload_selected_files', { count: uploadFiles.length })
                      : t('common.none')}
                  </span>
                  <input
                    id="xfer-upload-file-input"
                    ref={dialogUploadInputRef}
                    type="file"
                    multiple
                    data-testid="xfer-upload-file-input"
                    className="hidden"
                    onChange={(e) => {
                      const picked = Array.from(e.target.files || []);
                      const valid: File[] = [];
                      const rejected: string[] = [];
                      for (const file of picked) {
                        if (file.size > MAX_ASYNC_UPLOAD_BYTES) {
                          rejected.push(file.name);
                          continue;
                        }
                        valid.push(file);
                      }
                      setUploadRejectedNames(rejected);
                      if (valid.length > 0) {
                        setUploadFiles((prev) => {
                          const seen = new Set(
                            prev.map((f) => `${f.name}:${f.size}:${f.lastModified}`)
                          );
                          const merged = [...prev];
                          for (const file of valid) {
                            const key = `${file.name}:${file.size}:${file.lastModified}`;
                            if (!seen.has(key)) {
                              seen.add(key);
                              merged.push(file);
                            }
                          }
                          return merged;
                        });
                      }
                      e.target.value = '';
                    }}
                  />
                </div>
                {uploadRejectedNames.length > 0 && (
                  <Alert
                    variant="destructive"
                    className="mt-2"
                    data-testid="xfer-upload-rejected-alert"
                  >
                    <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} />
                    <AlertDescription>
                      {t('fm.toast_upload_too_large', { name: uploadRejectedNames.join(', ') })}
                    </AlertDescription>
                  </Alert>
                )}
                {uploadFiles.length > 0 && (
                  <ScrollArea className="mt-1 max-h-32" variant="menu">
                    <div className="flex flex-wrap gap-1" data-testid="xfer-upload-file-list">
                      {uploadFiles.map((f, idx) => (
                        <Badge
                          key={`${f.name}-${f.size}-${f.lastModified}-${idx}`}
                          variant="secondary"
                          className="max-w-full gap-1 pe-1 font-mono text-2xs"
                          title={`${f.name} (${fmtSize(f.size, false)})`}
                        >
                          <span className="truncate">{f.name}</span>
                          <span className="shrink-0">({fmtSize(f.size, false)})</span>
                          <button
                            type="button"
                            aria-label={t('xfer.remove_file')}
                            data-testid={`xfer-upload-remove-${idx}`}
                            onClick={() =>
                              setUploadFiles((prev) => prev.filter((_, itemIdx) => itemIdx !== idx))
                            }
                            className="inline-flex size-4 shrink-0 cursor-pointer items-center justify-center rounded-sm text-muted-foreground hover:bg-muted hover:text-destructive focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
                          >
                            <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} className="size-3" />
                          </button>
                        </Badge>
                      ))}
                    </div>
                  </ScrollArea>
                )}
              </Field>
              <Field>
                <div className="flex items-center gap-2">
                  <Checkbox
                    id="xfer-upload-overwrite-check"
                    data-testid="xfer-upload-overwrite-check"
                    checked={uploadOverwrite}
                    onCheckedChange={(checked) => setUploadOverwrite(checked)}
                  />
                  <FieldLabel htmlFor="xfer-upload-overwrite-check" className="font-normal">
                    {t('xfer.upload_overwrite_label')}
                  </FieldLabel>
                </div>
                {uploadOverwrite && (
                  <p className="text-2xs text-status-warn" data-testid="xfer-upload-overwrite-warn">
                    {t('xfer.upload_overwrite_warn')}
                  </p>
                )}
              </Field>
            </FieldGroup>
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => setUploadDialogOpen(false)}
              >
                {t('common.cancel')}
              </Button>
              <Button
                type="submit"
                size="sm"
                data-testid="xfer-upload-submit-btn"
                disabled={submittingUpload || uploadFiles.length === 0 || !uploadTargetDir.trim()}
              >
                {submittingUpload && <Spinner data-icon="inline-start" />}
                {t('xfer.upload_submit')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Queue Async Download Dialog */}
      <Dialog open={downloadDialogOpen} onOpenChange={setDownloadDialogOpen}>
        <DialogContent className="sm:max-w-lg" data-testid="xfer-download-modal">
          <DialogHeader>
            <DialogTitle>{t('xfer.download_dialog_title')}</DialogTitle>
          </DialogHeader>
          <form onSubmit={handleSubmitDownload} className="flex flex-col gap-4">
            <FieldGroup>
              <Field>
                <FieldLabel htmlFor="xfer-download-path-input">
                  {t('xfer.download_remote_path')}
                </FieldLabel>
                <Input
                  id="xfer-download-path-input"
                  size="sm"
                  className="font-mono"
                  data-testid="xfer-download-path-input"
                  value={downloadRemotePath}
                  onChange={(e) => setDownloadRemotePath(e.target.value)}
                  placeholder={t('xfer.download_remote_path_placeholder')}
                  required
                />
              </Field>
              <Field>
                <FieldLabel id="xfer-download-dest-label">
                  {t('xfer.download_destination')}
                </FieldLabel>
                <RadioGroup
                  aria-labelledby="xfer-download-dest-label"
                  data-testid="xfer-download-dest-select"
                  value={downloadDestination}
                  onValueChange={(val) =>
                    setDownloadDestination(val === 'browser' ? 'browser' : 'workspace')
                  }
                >
                  <RadioOption
                    value="workspace"
                    testId="xfer-download-dest-workspace"
                    label={t('xfer.dest_workspace')}
                    description={t('xfer.download_dest_workspace_desc')}
                  />
                  <RadioOption
                    value="browser"
                    testId="xfer-download-dest-browser"
                    label={t('xfer.dest_browser')}
                    description={t('xfer.download_dest_browser_desc')}
                  />
                </RadioGroup>
              </Field>
              <Field>
                <FieldLabel htmlFor="xfer-download-saveas-input">
                  {t('xfer.download_save_as')}
                </FieldLabel>
                <Input
                  id="xfer-download-saveas-input"
                  size="sm"
                  className="font-mono"
                  data-testid="xfer-download-saveas-input"
                  value={downloadSaveAs}
                  onChange={(e) => setDownloadSaveAs(e.target.value)}
                  placeholder={t('xfer.download_save_as_placeholder')}
                />
              </Field>
            </FieldGroup>
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => setDownloadDialogOpen(false)}
              >
                {t('common.cancel')}
              </Button>
              <Button
                type="submit"
                size="sm"
                data-testid="xfer-download-submit-btn"
                disabled={submittingDownload || !downloadRemotePath.trim()}
              >
                {submittingDownload && <Spinner data-icon="inline-start" />}
                {t('xfer.download_submit')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Delete Single Transfer Confirmation */}
      <AlertDialog
        open={Boolean(deleteTarget)}
        onOpenChange={(open) => {
          if (!open && !deletingTask) setDeleteTarget(null);
        }}
      >
        <AlertDialogContent data-testid="xfer-delete-modal">
          <AlertDialogHeader>
            <AlertDialogTitle>{t('xfer.delete_title')}</AlertDialogTitle>
            <AlertDialogDescription>
              {t('xfer.delete_desc', { name: deleteTarget?.file_name || '' })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deletingTask} onClick={() => setDeleteTarget(null)}>
              {t('common.cancel')}
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={deletingTask}
              data-testid="xfer-confirm-delete-btn"
              onClick={async () => {
                if (!deleteTarget) return;
                const targetId = deleteTarget.id;
                setDeletingTask(true);
                try {
                  const ok = await transfers.deleteTask(targetId);
                  if (ok) {
                    setDeleteTarget(null);
                  }
                } finally {
                  setDeletingTask(false);
                }
              }}
            >
              {deletingTask && <Spinner data-icon="inline-start" />}
              {t('common.confirm_delete')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      {/* Delete Selected Transfers Confirmation */}
      <AlertDialog
        open={deleteSelectedConfirmOpen}
        onOpenChange={(open) => {
          if (!open && !deletingSelected) setDeleteSelectedConfirmOpen(false);
        }}
      >
        <AlertDialogContent data-testid="xfer-delete-selected-modal">
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t('xfer.delete_selected_title', { count: selectedFinishedIds.length })}
            </AlertDialogTitle>
            <AlertDialogDescription>{t('xfer.delete_selected_desc')}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel
              disabled={deletingSelected}
              onClick={() => setDeleteSelectedConfirmOpen(false)}
            >
              {t('common.cancel')}
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={deletingSelected}
              data-testid="xfer-confirm-delete-selected-btn"
              onClick={() => void handleDeleteSelected()}
            >
              {deletingSelected && <Spinner data-icon="inline-start" />}
              {t('common.confirm_delete')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      {/* Clear Finished Transfers Confirmation */}
      <AlertDialog
        open={clearFinishedConfirmOpen}
        onOpenChange={(open) => {
          if (!open && !clearingFinished) setClearFinishedConfirmOpen(false);
        }}
      >
        <AlertDialogContent data-testid="xfer-clear-finished-modal">
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t('xfer.clear_finished_title', { count: finishedCount })}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {t('xfer.clear_finished_desc', { count: finishedCount })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel
              disabled={clearingFinished}
              onClick={() => setClearFinishedConfirmOpen(false)}
            >
              {t('common.cancel')}
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={clearingFinished}
              data-testid="xfer-confirm-clear-finished-btn"
              onClick={async () => {
                setClearingFinished(true);
                try {
                  const ok = await transfers.clearFinished();
                  if (ok) {
                    setSelectedTaskIds(new Set());
                    setClearFinishedConfirmOpen(false);
                  }
                } finally {
                  setClearingFinished(false);
                }
              }}
            >
              {clearingFinished && <Spinner data-icon="inline-start" />}
              {t('xfer.clear_finished_btn')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      {/* Upload Overwrite Conflict Confirmation */}
      <AlertDialog
        open={Boolean(uploadConflict)}
        onOpenChange={(open) => {
          if (!open) {
            const remainingCount = conflictHandledRef.current
              ? 0
              : uploadConflict?.remaining.length || 0;
            conflictHandledRef.current = false;
            setUploadConflict(null);
            if (remainingCount > 0) {
              pushToast(
                t('xfer.toast_conflict_canceled_remaining', { count: remainingCount }),
                'info'
              );
            }
          }
        }}
      >
        <AlertDialogContent data-testid="xfer-overwrite-modal">
          <AlertDialogHeader>
            <AlertDialogTitle>{t('xfer.upload_conflict_title')}</AlertDialogTitle>
            <AlertDialogDescription>
              {t('xfer.upload_conflict_desc', {
                name: getRemoteBaseName(conflictRemotePath),
                dir: getParentRemotePath(conflictRemotePath),
              })}
            </AlertDialogDescription>
            {conflictRemotePath && (
              <code className="mt-2 block select-text break-all rounded-md border bg-muted/40 px-3 py-2 font-mono text-xs text-foreground">
                {conflictRemotePath}
              </code>
            )}
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel
              onClick={() => {
                const remainingCount = conflictHandledRef.current
                  ? 0
                  : uploadConflict?.remaining.length || 0;
                conflictHandledRef.current = true;
                setUploadConflict(null);
                if (remainingCount > 0) {
                  pushToast(
                    t('xfer.toast_conflict_canceled_remaining', { count: remainingCount }),
                    'info'
                  );
                }
              }}
            >
              {t('common.cancel')}
            </AlertDialogCancel>
            {uploadConflict && uploadConflict.remaining.length > 0 && (
              <Button
                type="button"
                variant="outline"
                size="sm"
                data-testid="xfer-skip-overwrite-btn"
                onClick={() => {
                  const remaining = uploadConflict.remaining;
                  conflictHandledRef.current = true;
                  setUploadConflict(null);
                  void queueUploadItems(remaining);
                }}
              >
                {t('xfer.upload_conflict_skip')}
              </Button>
            )}
            <AlertDialogAction
              variant="destructive"
              data-testid="xfer-confirm-overwrite-btn"
              onClick={() => {
                const conflict = uploadConflict;
                conflictHandledRef.current = true;
                setUploadConflict(null);
                if (conflict) {
                  void queueUploadItems([
                    { ...conflict.item, overwrite: true },
                    ...conflict.remaining,
                  ]);
                }
              }}
            >
              {t('common.overwrite')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
};
