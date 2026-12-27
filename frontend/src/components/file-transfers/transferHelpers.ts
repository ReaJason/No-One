import type { EmptyAction } from '@/components/empty/EmptyState';
import type { TranslateFn } from '@/lib/i18n';
import type { FileTransferTask, Site } from '@/types';

export type TransferSortMode = 'recent' | 'status' | 'name' | 'size';

export function packActions(
  first: EmptyAction | null,
  second: EmptyAction | null
): readonly [EmptyAction] | readonly [EmptyAction, EmptyAction] | undefined {
  if (first && second) return [first, second] as const;
  if (first) return [first] as const;
  if (second) return [second] as const;
  return undefined;
}

export function taskProgressPct(task: FileTransferTask): number {
  if (task.status === 'completed') return 100;
  if (task.total_bytes > 0) {
    return Math.min(100, Math.round((task.transferred_bytes / task.total_bytes) * 100));
  }
  if (task.total_chunks > 0) {
    return Math.min(100, Math.round((task.completed_chunks / task.total_chunks) * 100));
  }
  return 0;
}

export function progressIndicatorTone(status: FileTransferTask['status']): string {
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

export function resolveTransferDisabledReason(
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

export function resolveDestinationMeta(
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

export function compareTransferTasks(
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

export function buildTaskErrorInlineText(task: FileTransferTask, fallbackSummary: string): string {
  const code = (task.error_code || '').trim();
  const msg = (task.error_message || '').trim();
  if (code && msg) {
    return msg.startsWith(code) ? msg : `${code}: ${msg}`;
  }
  if (msg) return msg;
  if (code) return code;
  return fallbackSummary;
}

export function isEditableElement(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  const tag = target.tagName;
  return tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || target.isContentEditable;
}
