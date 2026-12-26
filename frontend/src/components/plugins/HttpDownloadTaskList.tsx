import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Cancel01Icon,
  Delete02Icon,
  FolderOpenIcon,
  RefreshIcon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { formatBytes } from '@/components/diagnostics/formatters';
import { extractParentDirectory } from '@/components/plugins/pluginCatalog';
import {
  HTTP_DOWNLOAD_STATUS_FILTERS,
  HTTP_DOWNLOAD_STATUS_LABEL_KEYS,
  canRestartHTTPDownload,
  canResumeHTTPDownload,
  httpDownloadErrorLabelKey,
  httpDownloadEtaSeconds,
  httpDownloadProgressPercent,
  isHTTPDownloadActive,
  isHTTPDownloadTerminal,
  type HttpDownloadStatusFilter,
} from './httpDownloadUi';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { Progress } from '@/components/ui/progress';
import { Spinner } from '@/components/ui/spinner';
import { useI18n, type I18nKey } from '@/lib/i18n';
import { formatEta, formatTransferSpeed } from '@/lib/transferSettings';
import type { HttpDownloadSummary, HttpDownloadTask } from '@/types';

interface Props {
  tasks: HttpDownloadTask[];
  summary: HttpDownloadSummary;
  statusFilter: HttpDownloadStatusFilter;
  selectedTaskId: string | null;
  loading: boolean;
  busyKey: string;
  disabled: boolean;
  onStatusFilterChange: (value: HttpDownloadStatusFilter) => void;
  onRefresh: () => void;
  onClear: () => void;
  onSelect: (task: HttpDownloadTask) => void;
  onCancel: (task: HttpDownloadTask) => void;
  onRetryResume: (task: HttpDownloadTask) => void;
  onRetryRestart: (task: HttpDownloadTask) => void;
  onDelete: (task: HttpDownloadTask) => void;
  onOpenParent?: (task: HttpDownloadTask) => void;
}

const STATUS_BADGE_CLASS: Record<string, string> = {
  queued: 'border-status-info-border bg-status-info-subtle text-status-info-fg',
  running: 'border-status-ok-border bg-status-ok-subtle text-status-ok-fg',
  completed: 'border-status-ok-border bg-status-ok-subtle text-status-ok-fg',
  failed: 'border-status-danger-border bg-status-danger-subtle text-status-danger-fg',
  canceling: 'border-status-warn-border bg-status-warn-subtle text-status-warn-fg',
  canceled: 'border-border bg-muted text-muted-foreground',
};

const PROGRESS_INDICATOR_CLASS: Record<string, string> = {
  completed: 'bg-status-ok',
  failed: 'bg-status-danger',
  canceled: 'bg-muted-foreground/50',
};

export const HttpDownloadTaskList: React.FC<Props> = ({
  tasks,
  summary,
  statusFilter,
  selectedTaskId,
  loading,
  busyKey,
  disabled,
  onStatusFilterChange,
  onRefresh,
  onClear,
  onSelect,
  onCancel,
  onRetryResume,
  onRetryRestart,
  onDelete,
  onOpenParent,
}) => {
  const { t } = useI18n();
  const terminalCount = summary.completed + summary.failed + summary.canceled;
  const stats: Array<{ key: string; labelKey: I18nKey; value: number }> = [
    { key: 'total', labelKey: 'httpdl.summary_total', value: summary.total },
    { key: 'active', labelKey: 'httpdl.summary_active', value: summary.active },
    { key: 'queued', labelKey: 'httpdl.summary_queued', value: summary.queued },
    { key: 'running', labelKey: 'httpdl.summary_running', value: summary.running },
    { key: 'completed', labelKey: 'httpdl.summary_completed', value: summary.completed },
    { key: 'failed', labelKey: 'httpdl.summary_failed', value: summary.failed },
    { key: 'canceled', labelKey: 'httpdl.summary_canceled', value: summary.canceled },
    { key: 'canceling', labelKey: 'httpdl.summary_canceling', value: summary.canceling },
    { key: 'interrupted', labelKey: 'httpdl.summary_interrupted', value: summary.interrupted },
  ];

  function errorText(task: HttpDownloadTask): string {
    const key = httpDownloadErrorLabelKey(task.error_code);
    if (key && task.error_code) return `${t(key)} (${task.error_code})`;
    return task.error_code || '';
  }

  return (
    <section
      className="flex flex-col gap-3 rounded-2xl border border-border bg-card p-4"
      data-testid="httpdl-tasks-section"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <h4 className="text-xs font-semibold text-foreground">{t('httpdl.summary_title')}</h4>
          {loading && <Spinner className="size-4 text-muted-foreground" />}
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <NativeSelect
            size="sm"
            aria-label={t('httpdl.filter_label')}
            value={statusFilter}
            onChange={(event) =>
              onStatusFilterChange(event.target.value as HttpDownloadStatusFilter)
            }
            disabled={disabled}
            data-testid="httpdl-status-filter"
          >
            {HTTP_DOWNLOAD_STATUS_FILTERS.map((item) => (
              <NativeSelectOption key={item.value || 'all'} value={item.value}>
                {t(item.labelKey)}
              </NativeSelectOption>
            ))}
          </NativeSelect>
          <Button
            type="button"
            size="xs"
            variant="outline"
            data-testid="httpdl-refresh-btn"
            disabled={disabled || loading || Boolean(busyKey)}
            onClick={onRefresh}
          >
            <HugeiconsIcon
              icon={RefreshIcon}
              strokeWidth={2}
              data-icon="inline-start"
              className={cn(loading && 'animate-spin')}
            />
            {t('httpdl.refresh')}
          </Button>
          <Button
            type="button"
            size="xs"
            variant="destructive-ghost"
            data-testid="httpdl-clear-btn"
            disabled={disabled || terminalCount === 0 || Boolean(busyKey)}
            onClick={onClear}
          >
            <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} data-icon="inline-start" />
            {t('httpdl.clear_terminal')}
          </Button>
        </div>
      </div>

      <div className="flex flex-wrap gap-2" data-testid="httpdl-summary">
        {stats.map((item) => (
          <div
            key={item.key}
            data-testid={`httpdl-summary-${item.key}`}
            className="flex items-center gap-2 rounded-lg border border-border/60 bg-muted/20 px-2 py-1"
          >
            <span className="text-2xs text-muted-foreground">{t(item.labelKey)}</span>
            <span className="font-mono text-xs font-semibold tabular-nums text-foreground">
              {item.value}
            </span>
          </div>
        ))}
      </div>

      <div className="flex items-center justify-between gap-2">
        <h4 className="text-xs font-semibold text-foreground">{t('httpdl.tasks_title')}</h4>
        <span className="font-mono text-2xs text-muted-foreground">
          {t('httpdl.tasks_count', { shown: tasks.length, total: summary.total })}
        </span>
      </div>

      {loading && tasks.length === 0 ? (
        <div className="py-4 text-xs text-muted-foreground" data-testid="httpdl-loading">
          {t('httpdl.loading')}
        </div>
      ) : tasks.length === 0 ? (
        <div
          className="rounded-xl border border-dashed border-border bg-muted/15 px-4 py-6 text-center text-xs text-muted-foreground"
          data-testid="httpdl-empty"
        >
          {t('httpdl.tasks_empty')}
        </div>
      ) : (
        <div className="flex flex-col gap-2" data-testid="httpdl-task-list">
          {tasks.map((task) => {
            const selected = task.id === selectedTaskId;
            const active = isHTTPDownloadActive(task.status);
            const terminal = isHTTPDownloadTerminal(task.status);
            const percent = httpDownloadProgressPercent(task);
            const eta = httpDownloadEtaSeconds(task);
            const destPath = task.request.dest_path || '';
            const parent = destPath ? extractParentDirectory(destPath) : '';
            return (
              <article
                key={task.id}
                data-testid={`httpdl-task-${task.id}`}
                className={cn(
                  'flex flex-col gap-2 rounded-xl border p-3',
                  selected
                    ? 'border-primary/60 bg-primary/5 ring-1 ring-primary/20'
                    : 'border-border/70 bg-background/60'
                )}
              >
                <div className="flex flex-wrap items-start justify-between gap-2">
                  <div className="flex min-w-0 flex-wrap items-center gap-2">
                    <Badge
                      variant="outline"
                      className={STATUS_BADGE_CLASS[task.status]}
                      data-testid={`httpdl-status-${task.id}`}
                    >
                      {t(HTTP_DOWNLOAD_STATUS_LABEL_KEYS[task.status] ?? 'httpdl.status_failed')}
                    </Badge>
                    <code className="font-mono text-2xs text-muted-foreground">{task.id}</code>
                    <span className="font-mono text-3xs text-muted-foreground">
                      {task.mode === 'background'
                        ? t('httpdl.mode_background')
                        : t('httpdl.mode_chunked')}
                    </span>
                    {task.http_status ? (
                      <span className="font-mono text-3xs text-muted-foreground">
                        {t('httpdl.http_status')} {task.http_status}
                      </span>
                    ) : null}
                  </div>
                  <Button
                    type="button"
                    size="xs"
                    variant={selected ? 'secondary' : 'outline'}
                    data-testid={`httpdl-select-${task.id}`}
                    aria-pressed={selected}
                    onClick={() => onSelect(task)}
                  >
                    {t('httpdl.detail_btn')}
                  </Button>
                </div>

                <div className="flex min-w-0 flex-col gap-1">
                  <code className="break-all font-mono text-2xs text-foreground">
                    {destPath || '-'}
                  </code>
                  {task.final_url && (
                    <span className="break-all text-2xs text-muted-foreground">
                      {task.final_url}
                    </span>
                  )}
                </div>

                <Progress
                  value={percent}
                  aria-label={task.id}
                  indicatorClassName={PROGRESS_INDICATOR_CLASS[task.status] ?? 'bg-primary'}
                />

                <div className="flex flex-wrap items-center gap-x-3 gap-y-1 font-mono text-2xs tabular-nums text-muted-foreground">
                  <span>
                    {formatBytes(task.bytes_downloaded)} /{' '}
                    {task.total_bytes_known
                      ? formatBytes(task.total_bytes)
                      : t('httpdl.total_unknown')}
                  </span>
                  {percent !== null && <span>{percent}%</span>}
                  {task.speed_bytes_per_sec > 0 && (
                    <span>{formatTransferSpeed(task.speed_bytes_per_sec)}</span>
                  )}
                  {eta !== null && (
                    <span>
                      {t('httpdl.eta')} {formatEta(eta)}
                    </span>
                  )}
                  {task.retry_count > 0 && (
                    <span>{t('httpdl.retry_badge', { count: task.retry_count })}</span>
                  )}
                </div>

                {(task.error_code || task.error_message) && (
                  <div
                    className="rounded-lg border border-status-danger-border bg-status-danger-subtle px-2 py-1 text-2xs text-status-danger-fg"
                    data-testid={`httpdl-error-${task.id}`}
                  >
                    {task.error_code && <span className="font-medium">{errorText(task)}</span>}
                    {task.error_message && (
                      <span className="ms-2 break-all font-mono">{task.error_message}</span>
                    )}
                  </div>
                )}

                <div className="flex flex-wrap items-center justify-end gap-2">
                  {onOpenParent && parent && (
                    <Button
                      type="button"
                      size="xs"
                      variant="ghost"
                      data-testid={`httpdl-parent-${task.id}`}
                      disabled={disabled || Boolean(busyKey)}
                      onClick={() => onOpenParent(task)}
                    >
                      <HugeiconsIcon
                        icon={FolderOpenIcon}
                        strokeWidth={2}
                        data-icon="inline-start"
                      />
                      {t('httpdl.open_parent')}
                    </Button>
                  )}
                  {active && (
                    <Button
                      type="button"
                      size="xs"
                      variant="destructive-ghost"
                      data-testid={`httpdl-cancel-${task.id}`}
                      disabled={disabled || Boolean(busyKey)}
                      onClick={() => onCancel(task)}
                    >
                      <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} data-icon="inline-start" />
                      {t('httpdl.cancel')}
                    </Button>
                  )}
                  {terminal && canResumeHTTPDownload(task) && (
                    <Button
                      type="button"
                      size="xs"
                      variant="outline"
                      data-testid={`httpdl-resume-${task.id}`}
                      disabled={disabled || Boolean(busyKey)}
                      onClick={() => onRetryResume(task)}
                    >
                      {t('httpdl.retry_resume')}
                    </Button>
                  )}
                  {terminal && canRestartHTTPDownload(task) && (
                    <Button
                      type="button"
                      size="xs"
                      variant="outline"
                      data-testid={`httpdl-restart-${task.id}`}
                      disabled={disabled || Boolean(busyKey)}
                      onClick={() => onRetryRestart(task)}
                    >
                      {t('httpdl.retry_restart')}
                    </Button>
                  )}
                  {terminal && (
                    <Button
                      type="button"
                      size="xs"
                      variant="destructive-ghost"
                      data-testid={`httpdl-delete-${task.id}`}
                      disabled={disabled || Boolean(busyKey)}
                      onClick={() => onDelete(task)}
                    >
                      {t('httpdl.delete_record')}
                    </Button>
                  )}
                </div>
              </article>
            );
          })}
        </div>
      )}
    </section>
  );
};
