import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  AlertCircleIcon,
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
  Upload01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { ApiError, classifyError } from '@/api';
import { fmtSize, getParentRemotePath } from '@/components/file-manager/pathUtils';
import { TransferTaskDetailRow } from '@/components/file-manager/TransferTaskDetailRow';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Progress } from '@/components/ui/progress';
import { Spinner } from '@/components/ui/spinner';
import { TableCell, TableRow } from '@/components/ui/table';
import { pushToast } from '@/components/ui/toast';
import {
  DisabledTooltipWrapper,
  TooltipGroupStrip,
  TooltipLabel,
  TruncatedTooltip,
} from '@/components/ui/tooltip';
import type { PendingItemActionsController } from '@/hooks/usePendingAction';
import { checksumLabel } from '@/hooks/useSiteTransfers';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import { formatLocalDateTime, formatRelativeTime } from '@/lib/time';
import {
  estimateEtaSeconds,
  formatChunkRange,
  formatChunkSize,
  formatEta,
  formatTransferDuration,
  formatTransferSpeed,
} from '@/lib/transferSettings';
import type { FileTransferTask } from '@/types';

import {
  buildTaskErrorInlineText,
  progressIndicatorTone,
  resolveDestinationMeta,
  taskProgressPct,
} from './transferHelpers';

interface TransferTaskRowProps {
  task: FileTransferTask;
  isExpanded: boolean;
  isSelected: boolean;
  readyForTransfers: boolean;
  transfersDisabledReason?: string;
  cancelTaskActions: PendingItemActionsController;
  retryTaskActions: PendingItemActionsController;
  onToggleExpand: (taskId: string) => void;
  onToggleSelect: (taskId: string, checked: boolean) => void;
  onCancelTask: (taskId: string) => Promise<unknown>;
  onRetryTask: (taskId: string, useCurrentSettings?: boolean, restart?: boolean) => Promise<void>;
  onExportArtifact: (task: FileTransferTask, openAfter?: boolean) => Promise<unknown>;
  onOpenPathInFiles?: (remotePath: string) => void;
  onRequestDelete: (task: FileTransferTask) => void;
}

export const TransferTaskRow: React.FC<TransferTaskRowProps> = ({
  task,
  isExpanded,
  isSelected,
  readyForTransfers,
  transfersDisabledReason,
  cancelTaskActions,
  retryTaskActions,
  onToggleExpand,
  onToggleSelect,
  onCancelTask,
  onRetryTask,
  onExportArtifact,
  onOpenPathInFiles,
  onRequestDelete,
}) => {
  const { t, locale } = useI18n();

  const pct = taskProgressPct(task);
  const etaSec =
    task.status === 'running'
      ? estimateEtaSeconds(task.transferred_bytes, task.total_bytes, task.speed_bytes_per_sec)
      : null;
  const isActive = task.status === 'queued' || task.status === 'running';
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
  const inlineErrorText = taskError ? buildTaskErrorInlineText(task, taskError.summary) : '';
  const destinationBadge = (
    <Badge variant="outline" className="h-5 shrink-0 px-2 text-2xs">
      {destMeta.label}
    </Badge>
  );

  function renderStatusBadge() {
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
            className={
              task.error_code === 'skipped'
                ? 'border-status-warn/40 bg-status-warn/10 text-status-warn'
                : 'border-status-ok/40 bg-status-ok/10 text-status-ok'
            }
            data-testid={`xfer-status-${task.id}`}
          >
            <HugeiconsIcon icon={CheckmarkCircle02Icon} strokeWidth={2} data-icon="inline-start" />
            {task.error_code === 'skipped' ? t('xfer.status_skipped') : t('xfer.status_completed')}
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

  const isRetrying = retryTaskActions.isPending(task.id);

  return (
    <>
      <TableRow data-testid={`xfer-row-${task.file_name}`}>
        <TableCell className="overflow-hidden align-top">
          <div className="flex items-start gap-2">
            <div className="flex shrink-0 items-center gap-1 pt-0">
              <Checkbox
                aria-label={t('xfer.select_task', { name: task.file_name })}
                data-testid={`xfer-select-${task.id}`}
                disabled={isActive}
                checked={isSelected}
                onCheckedChange={(checked) => onToggleSelect(task.id, checked)}
              />
              <TooltipLabel content={t('xfer.expand_details')}>
                <button
                  type="button"
                  aria-label={t('xfer.expand_details')}
                  aria-expanded={isExpanded}
                  data-testid={`xfer-expand-${task.id}`}
                  onClick={() => onToggleExpand(task.id)}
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
                    <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} className="size-4" />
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
                      <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} className="size-4" />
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
                {task.random_chunk_size && task.min_chunk_size && task.max_chunk_size
                  ? formatChunkRange(task.min_chunk_size, task.max_chunk_size)
                  : formatChunkSize(task.chunk_size)}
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
                  <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} className="size-3" />
                </button>
              </TooltipLabel>
            ) : task.status === 'completed' && !task.verify_checksum ? (
              <span className="text-2xs text-muted-foreground">{t('xfer.unverified_badge')}</span>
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
                  total: task.total_chunks > 0 ? task.total_chunks : task.completed_chunks,
                })}
              </span>
              {task.status === 'failed' && task.resumable && (task.resume_offset || 0) > 0 && (
                <span className="text-primary" data-testid={`xfer-resumable-${task.id}`}>
                  ·{' '}
                  {t('xfer.resumable_badge', {
                    offset: fmtSize(task.resume_offset || 0, false),
                  })}
                </span>
              )}
              {(task.retry_count || 0) > 0 && (
                <span className="text-status-warn" data-testid={`xfer-retries-${task.id}`}>
                  · {t('xfer.chunk_retries', { count: task.retry_count || 0 })}
                </span>
              )}
              {task.speed_bytes_per_sec > 0 && (
                <span>· {formatTransferSpeed(task.speed_bytes_per_sec)}</span>
              )}
              {etaSec !== null && <span>· {t('xfer.eta_label', { eta: formatEta(etaSec) })}</span>}
            </div>
          </div>
        </TableCell>

        <TableCell className="align-top whitespace-normal">
          <div className="flex min-w-0 flex-col gap-1">
            <div className="flex flex-wrap items-center gap-1">{renderStatusBadge()}</div>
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
                  onClick={() => onToggleExpand(task.id)}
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
                  onClick={() => void cancelTaskActions.run(task.id, () => onCancelTask(task.id))}
                >
                  {cancelTaskActions.isShowingSpinner(task.id) ? (
                    <Spinner data-icon="inline-start" />
                  ) : (
                    <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} data-icon="inline-start" />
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
                      disabled={!readyForTransfers || isRetrying}
                      onClick={() => void onRetryTask(task.id, true, false)}
                    >
                      {isRetrying ? (
                        <Spinner data-icon="inline-start" />
                      ) : (
                        <HugeiconsIcon
                          icon={task.resumable ? PlayIcon : RefreshIcon}
                          strokeWidth={2}
                          data-icon="inline-start"
                        />
                      )}
                      {task.resumable ? t('xfer.action_resume') : t('xfer.action_retry')}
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
                        disabled={!readyForTransfers || isRetrying}
                        onClick={() => void onRetryTask(task.id, true, true)}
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
                    onClick={() => void onExportArtifact(task, false)}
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
                  onClick={() => onRequestDelete(task)}
                >
                  <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} />
                </Button>
              </TooltipLabel>
            )}
          </TooltipGroupStrip>
        </TableCell>
      </TableRow>
      {isExpanded && <TransferTaskDetailRow task={task} colSpan={5} algoLabel={algoLabel} />}
    </>
  );
};
