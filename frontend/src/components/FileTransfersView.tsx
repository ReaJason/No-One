import React, { useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  AlertCircleIcon,
  ArrowDataTransferVerticalIcon,
  Cancel01Icon,
  CheckmarkCircle02Icon,
  CloudDownloadIcon,
  Copy01Icon,
  Delete02Icon,
  Download01Icon,
  FolderOpenIcon,
  RefreshIcon,
  Search01Icon,
  SlidersHorizontalIcon,
  Upload01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { MAX_ASYNC_UPLOAD_BYTES } from '@/api';
import {
  appendDirSeparator,
  fmtSize,
  getParentRemotePath,
  joinRemotePath,
} from '@/components/file-manager/pathUtils';
import { TransferSettingsFields } from '@/components/file-manager/TransferSettingsFields';
import { Alert, AlertDescription } from '@/components/ui/alert';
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
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from '@/components/ui/empty';
import { Field, FieldGroup, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { InputGroup, InputGroupAddon, InputGroupInput } from '@/components/ui/input-group';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { Progress } from '@/components/ui/progress';
import { Spinner } from '@/components/ui/spinner';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { pushToast } from '@/components/ui/toast';
import {
  TooltipGroup,
  TooltipGroupStrip,
  TooltipLabel,
  TruncatedTooltip,
} from '@/components/ui/tooltip';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import {
  checksumLabel,
  type SiteTransfersController,
  type UploadConflict,
  type UploadQueueItem,
} from '@/hooks/useSiteTransfers';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import {
  effectiveChecksumAlgorithm,
  estimateEtaSeconds,
  formatChunkSize,
  formatEta,
  formatTransferSpeed,
} from '@/lib/transferSettings';
import type { FileTransferTask, Site, TransferDestination } from '@/types';

interface Props {
  site: Site;
  offlineCachedMode?: boolean;
  defaultRemoteDir?: string;
  transfers: SiteTransfersController;
  onOpenPathInFiles?: (remotePath: string) => void;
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

export const FileTransfersView: React.FC<Props> = ({
  site,
  offlineCachedMode = false,
  defaultRemoteDir = '',
  transfers,
  onOpenPathInFiles,
}) => {
  const { t } = useI18n();
  const [directionFilter, setDirectionFilter] = useState<'all' | 'upload' | 'download'>('all');
  const [statusFilter, setStatusFilter] = useState<string>('all');
  const [query, setQuery] = useState('');
  const [settingsExpanded, setSettingsExpanded] = useState(true);

  // Queue upload dialog state
  const [uploadDialogOpen, setUploadDialogOpen] = useState(false);
  const [uploadTargetDir, setUploadTargetDir] = useState('');
  const [uploadFiles, setUploadFiles] = useState<File[]>([]);
  const [uploadOverwrite, setUploadOverwrite] = useState(true);
  const [submittingUpload, setSubmittingUpload] = useState(false);
  const [uploadConflict, setUploadConflict] = useState<UploadConflict | null>(null);
  const dialogUploadInputRef = useRef<HTMLInputElement | null>(null);

  // Queue download dialog state
  const [downloadDialogOpen, setDownloadDialogOpen] = useState(false);
  const [downloadRemotePath, setDownloadRemotePath] = useState('');
  const [downloadDestination, setDownloadDestination] =
    useState<Exclude<TransferDestination, 'remote'>>('workspace');
  const [downloadSaveAs, setDownloadSaveAs] = useState('');
  const [submittingDownload, setSubmittingDownload] = useState(false);

  const showRefreshSpin = useDelayedLoading(transfers.loading);
  const archived = Boolean(site.archived_at);
  const readyForTransfers =
    !archived &&
    !offlineCachedMode &&
    site.runtime !== 'asp' &&
    Boolean(site.endpoint) &&
    site.credential_bound &&
    site.status !== 'pending_deploy';

  const finishedCount =
    transfers.summary.completed + transfers.summary.failed + transfers.summary.canceled;

  const filteredTransfers = useMemo(() => {
    const q = query.trim().toLowerCase();
    return transfers.transfers.filter((item) => {
      if (directionFilter !== 'all' && item.direction !== directionFilter) {
        return false;
      }
      if (statusFilter === 'active') {
        if (item.status !== 'queued' && item.status !== 'running') return false;
      } else if (statusFilter !== 'all' && item.status !== statusFilter) {
        return false;
      }
      if (q) {
        const hay = `${item.file_name} ${item.remote_path} ${item.local_path || ''}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });
  }, [directionFilter, query, statusFilter, transfers.transfers]);

  if (archived) {
    return (
      <Alert className="border-status-warn/40" data-testid="transfers-archived-notice">
        <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="text-status-warn" />
        <AlertDescription>{t('sites.status_archived')}</AlertDescription>
      </Alert>
    );
  }

  function openUploadDialog() {
    setUploadTargetDir(defaultRemoteDir || '/tmp');
    setUploadFiles([]);
    setUploadOverwrite(true);
    setUploadDialogOpen(true);
  }

  function openDownloadDialog() {
    setDownloadRemotePath(defaultRemoteDir ? appendDirSeparator(defaultRemoteDir) : '');
    setDownloadDestination('workspace');
    setDownloadSaveAs('');
    setDownloadDialogOpen(true);
  }

  async function queueUploadItems(items: UploadQueueItem[]): Promise<boolean> {
    if (items.length === 0) return false;
    setSubmittingUpload(true);
    let hadConflict = false;
    try {
      const created = await transfers.enqueueUploads(items, {
        onConflict: (conflict) => {
          hadConflict = true;
          setUploadConflict(conflict);
        },
      });
      if (created.length > 0) {
        const chunk = formatChunkSize(transfers.settings.chunkSizeKiB * 1024);
        const checksum = checksumLabel(effectiveChecksumAlgorithm(transfers.settings), t);
        if (created.length === 1) {
          pushToast(
            t('xfer.toast_queued_upload', { name: created[0].file_name, chunk, checksum }),
            'info'
          );
        } else {
          pushToast(
            t('xfer.toast_queued_uploads', { count: created.length, chunk, checksum }),
            'info'
          );
        }
      }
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
        const chunk = formatChunkSize(transfers.settings.chunkSizeKiB * 1024);
        const checksum = checksumLabel(effectiveChecksumAlgorithm(transfers.settings), t);
        pushToast(
          t('xfer.toast_queued_download', { name: task.file_name, chunk, checksum }),
          'info'
        );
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

  const activeConfigSummary = `${formatChunkSize(
    transfers.settings.chunkSizeKiB * 1024
  )} · ${checksumLabel(effectiveChecksumAlgorithm(transfers.settings), t)}`;

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-4" data-testid="file-transfers-view">
      {offlineCachedMode && (
        <Alert className="border-status-warn/40 bg-status-warn/5" data-testid="transfers-offline-notice">
          <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="text-status-warn" />
          <AlertDescription>{t('xfer.offline_notice')}</AlertDescription>
        </Alert>
      )}

      {/* Header + Primary Actions */}
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex flex-col gap-1">
          <div className="flex items-center gap-2">
            <h2 className="font-heading text-base font-semibold tracking-tight text-foreground">
              {t('xfer.title')}
            </h2>
            <Badge variant="outline" className="font-mono text-[11px]" data-testid="xfer-active-config-badge">
              {activeConfigSummary}
            </Badge>
          </div>
          <p className="text-xs text-muted-foreground">{t('xfer.subtitle')}</p>
        </div>

        <div className="flex flex-wrap items-center gap-1.5">
          <Button
            size="sm"
            data-testid="xfer-new-upload-btn"
            disabled={!readyForTransfers}
            onClick={openUploadDialog}
          >
            <HugeiconsIcon icon={Upload01Icon} strokeWidth={2} data-icon="inline-start" />
            {t('xfer.upload_files_btn')}
          </Button>
          <Button
            size="sm"
            variant="outline"
            data-testid="xfer-new-download-btn"
            disabled={!readyForTransfers}
            onClick={openDownloadDialog}
          >
            <HugeiconsIcon icon={Download01Icon} strokeWidth={2} data-icon="inline-start" />
            {t('xfer.new_download_btn')}
          </Button>
          <Button
            size="sm"
            variant="outline"
            data-testid="xfer-clear-finished-btn"
            disabled={finishedCount === 0}
            onClick={() => void transfers.clearFinished()}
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
      </div>

      {/* KPI Summary Strip */}
      <div className="grid grid-cols-2 gap-2.5 sm:grid-cols-4">
        <div className="rounded-md border bg-card px-3.5 py-2.5">
          <div className="text-[11px] text-muted-foreground">{t('xfer.stat_active')}</div>
          <div
            className="mt-0.5 font-mono text-lg font-semibold tabular-nums text-primary"
            data-testid="xfer-stat-active"
          >
            {transfers.summary.active}
          </div>
        </div>
        <div className="rounded-md border bg-card px-3.5 py-2.5">
          <div className="text-[11px] text-muted-foreground">{t('xfer.stat_completed')}</div>
          <div
            className="mt-0.5 font-mono text-lg font-semibold tabular-nums text-status-ok"
            data-testid="xfer-stat-completed"
          >
            {transfers.summary.completed}
          </div>
        </div>
        <div className="rounded-md border bg-card px-3.5 py-2.5">
          <div className="text-[11px] text-muted-foreground">{t('xfer.stat_failed')}</div>
          <div
            className="mt-0.5 font-mono text-lg font-semibold tabular-nums text-destructive"
            data-testid="xfer-stat-failed"
          >
            {transfers.summary.failed + transfers.summary.canceled}
          </div>
        </div>
        <div className="rounded-md border bg-card px-3.5 py-2.5">
          <div className="text-[11px] text-muted-foreground">{t('xfer.stat_total')}</div>
          <div
            className="mt-0.5 font-mono text-lg font-semibold tabular-nums text-foreground"
            data-testid="xfer-stat-total"
          >
            {transfers.summary.total}
          </div>
        </div>
      </div>

      {/* Inline Transfer Parameters Panel */}
      <section className="rounded-md border bg-card" data-testid="xfer-settings-panel">
        <div className="flex items-center justify-between gap-2 px-3.5 py-2.5">
          <button
            type="button"
            className="inline-flex items-center gap-2 text-xs font-semibold text-foreground"
            data-testid="xfer-settings-toggle"
            onClick={() => setSettingsExpanded((v) => !v)}
          >
            <HugeiconsIcon icon={SlidersHorizontalIcon} strokeWidth={2} className="size-3.5" />
            <span>{t('xfer.settings_panel_title')}</span>
            <span className="font-mono text-[11px] font-normal text-muted-foreground">
              ({activeConfigSummary})
            </span>
          </button>
          <Button
            type="button"
            size="xs"
            variant="ghost"
            data-testid="xfer-settings-reset-btn"
            onClick={transfers.resetSettings}
          >
            {t('xfer.settings_reset')}
          </Button>
        </div>
        {settingsExpanded && (
          <div className="border-t px-3.5 py-3">
            <TransferSettingsFields
              settings={transfers.settings}
              onChange={transfers.updateSettings}
              compact
              idPrefix="xfer-page"
            />
          </div>
        )}
      </section>

      {/* Filter Bar */}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <Tabs
          value={directionFilter}
          onValueChange={(v) => setDirectionFilter(v as 'all' | 'upload' | 'download')}
        >
          <TabsList>
            <TabsTrigger value="all" data-testid="xfer-tab-all">
              {t('xfer.filter_all')}
            </TabsTrigger>
            <TabsTrigger value="upload" data-testid="xfer-tab-uploads">
              {t('xfer.filter_uploads')}
            </TabsTrigger>
            <TabsTrigger value="download" data-testid="xfer-tab-downloads">
              {t('xfer.filter_downloads')}
            </TabsTrigger>
          </TabsList>
        </Tabs>

        <div className="flex flex-wrap items-center gap-1.5">
          <InputGroup size="sm" className="w-52">
            <InputGroupAddon align="inline-start">
              <HugeiconsIcon icon={Search01Icon} strokeWidth={2} />
            </InputGroupAddon>
            <InputGroupInput
              placeholder={t('xfer.search_placeholder')}
              data-testid="xfer-search-input"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
            />
          </InputGroup>
          <NativeSelect
            size="sm"
            className="w-32"
            aria-label={t('xfer.filter_status_aria')}
            data-testid="xfer-status-filter"
            value={statusFilter}
            onChange={(e) => setStatusFilter(e.target.value)}
          >
            <NativeSelectOption value="all">{t('xfer.status_all')}</NativeSelectOption>
            <NativeSelectOption value="active">{t('xfer.status_active')}</NativeSelectOption>
            <NativeSelectOption value="completed">{t('xfer.status_completed')}</NativeSelectOption>
            <NativeSelectOption value="failed">{t('xfer.status_failed')}</NativeSelectOption>
            <NativeSelectOption value="canceled">{t('xfer.status_canceled')}</NativeSelectOption>
          </NativeSelect>
        </div>
      </div>

      {/* Transfers Table */}
      <div className="min-h-[220px] flex-1 overflow-auto rounded-md border bg-background">
        <TooltipGroup side="top" sideOffset={4}>
          <Table data-testid="xfer-table">
            <TableHeader className="sticky top-0 z-10 bg-background/95 backdrop-blur-xs">
              <TableRow className="hover:bg-transparent">
                <TableHead className="min-w-60">{t('xfer.col_file')}</TableHead>
                <TableHead className="w-48">{t('xfer.col_params')}</TableHead>
                <TableHead className="min-w-52">{t('xfer.col_progress')}</TableHead>
                <TableHead className="w-36">{t('xfer.col_status')}</TableHead>
                <TableHead className="w-40 text-right">{t('xfer.col_actions')}</TableHead>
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
                const algoLabel = checksumLabel(task.checksum_algorithm, t);
                const remoteTarget = task.resolved_remote_path || task.remote_path;

                return (
                  <TableRow key={task.id} data-testid={`xfer-row-${task.file_name}`}>
                    <TableCell className="align-top">
                      <div className="flex items-start gap-2">
                        <span
                          className={cn(
                            'mt-0.5 inline-flex size-6 shrink-0 items-center justify-center rounded-sm border',
                            task.direction === 'upload'
                              ? 'border-primary/30 bg-primary/10 text-primary'
                              : 'border-sidebar-primary/30 bg-sidebar-primary/10 text-sidebar-primary'
                          )}
                        >
                          <HugeiconsIcon
                            icon={task.direction === 'upload' ? Upload01Icon : Download01Icon}
                            strokeWidth={2}
                            className="size-3.5"
                          />
                        </span>
                        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                          <div className="flex flex-wrap items-center gap-1.5">
                            <span className="truncate font-mono text-xs font-medium text-foreground">
                              {task.file_name}
                            </span>
                            <Badge variant="outline" className="h-4 px-1.5 text-[10px]">
                              {task.direction === 'upload'
                                ? t('xfer.dir_upload')
                                : task.destination === 'workspace'
                                ? t('xfer.dest_workspace')
                                : t('xfer.dest_browser')}
                            </Badge>
                          </div>
                          <div className="flex items-center gap-1">
                            <TruncatedTooltip
                              content={remoteTarget}
                              className="max-w-72 font-mono text-[11px] text-muted-foreground"
                            >
                              {remoteTarget}
                            </TruncatedTooltip>
                            <TooltipLabel content={t('common.copy_path')}>
                              <button
                                type="button"
                                aria-label={t('common.copy_path')}
                                className="inline-flex size-4 shrink-0 items-center justify-center rounded-xs text-muted-foreground hover:bg-muted hover:text-foreground"
                                onClick={async () => {
                                  if (await copyText(remoteTarget)) {
                                    pushToast(t('fm.toast_copied_path'), 'success');
                                  }
                                }}
                              >
                                <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} className="size-3" />
                              </button>
                            </TooltipLabel>
                          </div>
                          {task.local_path && (
                            <TruncatedTooltip
                              content={task.local_path}
                              className="max-w-72 font-mono text-[10px] text-muted-foreground/80"
                            >
                              {task.local_path}
                            </TruncatedTooltip>
                          )}
                        </div>
                      </div>
                    </TableCell>

                    <TableCell className="align-top">
                      <div className="flex flex-col gap-1">
                        <div className="flex flex-wrap items-center gap-1">
                          <Badge
                            variant="secondary"
                            className="h-4 px-1.5 font-mono text-[10px] tabular-nums"
                            data-testid={`xfer-chunk-${task.id}`}
                          >
                            {formatChunkSize(task.chunk_size)}
                          </Badge>
                          <Badge
                            variant="outline"
                            className={cn(
                              'h-4 px-1.5 font-mono text-[10px]',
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
                              className="inline-flex w-fit items-center gap-1 rounded-xs font-mono text-[10px] text-status-ok hover:underline"
                              data-testid={`xfer-checksum-${task.id}`}
                              onClick={async () => {
                                if (await copyText(task.checksum || '')) {
                                  pushToast(t('xfer.toast_copied_checksum'), 'success');
                                }
                              }}
                            >
                              <span>{task.checksum.slice(0, 16)}…</span>
                              <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} className="size-2.5" />
                            </button>
                          </TooltipLabel>
                        ) : task.status === 'completed' && !task.verify_checksum ? (
                          <span className="text-[10px] text-muted-foreground">
                            {t('xfer.unverified_badge')}
                          </span>
                        ) : null}
                      </div>
                    </TableCell>

                    <TableCell className="align-top">
                      <div className="flex flex-col gap-1">
                        <div className="flex items-center justify-between gap-2 font-mono text-[11px] tabular-nums">
                          <span>
                            {fmtSize(task.transferred_bytes, false)}
                            {task.total_bytes > 0 ? ` / ${fmtSize(task.total_bytes, false)}` : ''}
                          </span>
                          <span className="text-muted-foreground">{pct}%</span>
                        </div>
                        <Progress value={pct} aria-label={task.file_name} />
                        <div className="flex flex-wrap items-center gap-2 font-mono text-[10px] tabular-nums text-muted-foreground">
                          <span>
                            {t('xfer.chunks_progress', {
                              done: task.completed_chunks,
                              total: task.total_chunks > 0 ? task.total_chunks : task.completed_chunks,
                            })}
                          </span>
                          {task.speed_bytes_per_sec > 0 && (
                            <span>· {formatTransferSpeed(task.speed_bytes_per_sec)}</span>
                          )}
                          {etaSec !== null && (
                            <span>· {t('xfer.eta_label', { eta: formatEta(etaSec) })}</span>
                          )}
                        </div>
                      </div>
                    </TableCell>

                    <TableCell className="align-top">
                      <div className="flex flex-col gap-1">
                        {renderStatusBadge(task)}
                        {task.error_message && task.status === 'failed' && (
                          <TruncatedTooltip
                            content={task.error_message}
                            className="max-w-36 text-[10px] text-destructive"
                          >
                            {task.error_message}
                          </TruncatedTooltip>
                        )}
                      </div>
                    </TableCell>

                    <TableCell className="align-top">
                      <TooltipGroupStrip className="flex items-center justify-end gap-0.5">
                        {isActive && (
                          <TooltipLabel content={t('xfer.action_cancel')}>
                            <Button
                              size="xs"
                              variant="outline"
                              data-testid={`xfer-cancel-${task.id}`}
                              onClick={() => void transfers.cancelTask(task.id)}
                            >
                              <HugeiconsIcon
                                icon={Cancel01Icon}
                                strokeWidth={2}
                                data-icon="inline-start"
                              />
                              {t('xfer.action_cancel')}
                            </Button>
                          </TooltipLabel>
                        )}
                        {!isActive && task.can_retry && task.status !== 'completed' && (
                          <TooltipLabel content={t('xfer.action_retry_tooltip')}>
                            <Button
                              size="xs"
                              variant="outline"
                              data-testid={`xfer-retry-${task.id}`}
                              disabled={!readyForTransfers}
                              onClick={() => void transfers.retryTask(task.id, true)}
                            >
                              <HugeiconsIcon
                                icon={RefreshIcon}
                                strokeWidth={2}
                                data-icon="inline-start"
                              />
                              {t('xfer.action_retry')}
                            </Button>
                          </TooltipLabel>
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
                              onClick={() => void transfers.deleteTask(task.id)}
                            >
                              <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} />
                            </Button>
                          </TooltipLabel>
                        )}
                      </TooltipGroupStrip>
                    </TableCell>
                  </TableRow>
                );
              })}

              {filteredTransfers.length === 0 && (
                <TableRow className="hover:bg-transparent">
                  <TableCell colSpan={5} className="p-0">
                    <Empty className="py-12" data-testid="xfer-empty-state">
                      <EmptyHeader>
                        <EmptyMedia variant="icon">
                          <HugeiconsIcon icon={ArrowDataTransferVerticalIcon} strokeWidth={2} />
                        </EmptyMedia>
                        <EmptyTitle>
                          {transfers.transfers.length === 0
                            ? t('xfer.empty_title')
                            : t('xfer.empty_filtered')}
                        </EmptyTitle>
                        {transfers.transfers.length === 0 && (
                          <EmptyDescription>{t('xfer.empty_desc')}</EmptyDescription>
                        )}
                      </EmptyHeader>
                    </Empty>
                  </TableCell>
                </TableRow>
              )}
            </TableBody>
          </Table>
        </TooltipGroup>
      </div>

      {/* Queue Async Upload Dialog */}
      <Dialog open={uploadDialogOpen} onOpenChange={setUploadDialogOpen}>
        <DialogContent className="sm:max-w-lg" data-testid="xfer-upload-modal">
          <DialogHeader>
            <DialogTitle>{t('xfer.upload_dialog_title')}</DialogTitle>
          </DialogHeader>
          <form onSubmit={handleSubmitUpload} className="flex flex-col gap-4">
            <FieldGroup>
              <Field>
                <FieldLabel htmlFor="xfer-upload-dir-input">{t('xfer.upload_remote_dir')}</FieldLabel>
                <Input
                  id="xfer-upload-dir-input"
                  className="font-mono"
                  data-testid="xfer-upload-dir-input"
                  value={uploadTargetDir}
                  onChange={(e) => setUploadTargetDir(e.target.value)}
                  placeholder={t('xfer.upload_remote_dir_placeholder')}
                  required
                />
              </Field>
              <Field>
                <FieldLabel>{t('xfer.upload_pick_files')}</FieldLabel>
                <div className="flex items-center gap-2">
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    data-testid="xfer-upload-pick-btn"
                    onClick={() => dialogUploadInputRef.current?.click()}
                  >
                    <HugeiconsIcon icon={Upload01Icon} strokeWidth={2} data-icon="inline-start" />
                    {t('xfer.upload_pick_files')}
                  </Button>
                  <span className="text-xs text-muted-foreground">
                    {uploadFiles.length > 0
                      ? t('xfer.upload_selected_files', { count: uploadFiles.length })
                      : t('common.none')}
                  </span>
                  <input
                    ref={dialogUploadInputRef}
                    type="file"
                    multiple
                    data-testid="xfer-upload-file-input"
                    className="hidden"
                    onChange={(e) => {
                      const picked = Array.from(e.target.files || []);
                      const valid: File[] = [];
                      for (const file of picked) {
                        if (file.size > MAX_ASYNC_UPLOAD_BYTES) {
                          pushToast(t('fm.toast_upload_too_large', { name: file.name }), 'error', 5000);
                          continue;
                        }
                        valid.push(file);
                      }
                      setUploadFiles(valid);
                      e.target.value = '';
                    }}
                  />
                </div>
                {uploadFiles.length > 0 && (
                  <div className="mt-1 flex flex-wrap gap-1">
                    {uploadFiles.slice(0, 6).map((f, idx) => (
                      <Badge
                        key={`${f.name}-${f.size}-${f.lastModified}-${idx}`}
                        variant="secondary"
                        className="font-mono text-[10px]"
                      >
                        {f.name} ({fmtSize(f.size, false)})
                      </Badge>
                    ))}
                    {uploadFiles.length > 6 && (
                      <Badge variant="outline" className="font-mono text-[10px]">
                        {t('xfer.upload_more_files', { count: uploadFiles.length - 6 })}
                      </Badge>
                    )}
                  </div>
                )}
              </Field>
              <Field orientation="horizontal">
                <Checkbox
                  id="xfer-upload-overwrite-check"
                  data-testid="xfer-upload-overwrite-check"
                  checked={uploadOverwrite}
                  onCheckedChange={(checked) => setUploadOverwrite(Boolean(checked))}
                />
                <FieldLabel htmlFor="xfer-upload-overwrite-check" className="font-normal">
                  {t('xfer.upload_overwrite_label')}
                </FieldLabel>
              </Field>
            </FieldGroup>
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                onClick={() => setUploadDialogOpen(false)}
              >
                {t('common.cancel')}
              </Button>
              <Button
                type="submit"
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
                  className="font-mono"
                  data-testid="xfer-download-path-input"
                  value={downloadRemotePath}
                  onChange={(e) => setDownloadRemotePath(e.target.value)}
                  placeholder={t('xfer.download_remote_path_placeholder')}
                  required
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="xfer-download-dest-select">
                  {t('xfer.download_destination')}
                </FieldLabel>
                <NativeSelect
                  id="xfer-download-dest-select"
                  size="sm"
                  data-testid="xfer-download-dest-select"
                  value={downloadDestination}
                  onChange={(e) =>
                    setDownloadDestination(
                      e.target.value === 'browser' ? 'browser' : 'workspace'
                    )
                  }
                >
                  <NativeSelectOption value="workspace">
                    {t('xfer.dest_workspace')} — {t('xfer.download_dest_workspace_desc')}
                  </NativeSelectOption>
                  <NativeSelectOption value="browser">
                    {t('xfer.dest_browser')} — {t('xfer.download_dest_browser_desc')}
                  </NativeSelectOption>
                </NativeSelect>
              </Field>
              <Field>
                <FieldLabel htmlFor="xfer-download-saveas-input">
                  {t('xfer.download_save_as')}
                </FieldLabel>
                <Input
                  id="xfer-download-saveas-input"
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
                onClick={() => setDownloadDialogOpen(false)}
              >
                {t('common.cancel')}
              </Button>
              <Button
                type="submit"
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
      {/* Upload Overwrite Conflict Confirmation */}
      <AlertDialog
        open={Boolean(uploadConflict)}
        onOpenChange={(open) => {
          if (!open) setUploadConflict(null);
        }}
      >
        <AlertDialogContent data-testid="xfer-overwrite-modal">
          <AlertDialogHeader>
            <AlertDialogTitle>{t('xfer.upload_conflict_title')}</AlertDialogTitle>
            <AlertDialogDescription>
              {t('xfer.upload_conflict_desc', { path: uploadConflict?.item.remotePath || '' })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel onClick={() => setUploadConflict(null)}>
              {t('common.cancel')}
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              data-testid="xfer-confirm-overwrite-btn"
              onClick={() => {
                const conflict = uploadConflict;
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
