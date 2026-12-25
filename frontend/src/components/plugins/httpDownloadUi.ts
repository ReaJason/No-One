import type { I18nKey } from '@/lib/i18n';
import type { HttpDownloadStatus, HttpDownloadTask } from '@/types';

import { estimateEtaSeconds } from '../../lib/transferSettings.ts';

export const HTTP_DOWNLOAD_STATUS_LABEL_KEYS: Record<HttpDownloadStatus, I18nKey> = {
  queued: 'httpdl.status_queued',
  running: 'httpdl.status_running',
  completed: 'httpdl.status_completed',
  failed: 'httpdl.status_failed',
  canceling: 'httpdl.status_canceling',
  canceled: 'httpdl.status_canceled',
};

export const HTTP_DOWNLOAD_ERROR_LABEL_KEYS: Record<string, I18nKey> = {
  unsupported_runtime: 'httpdl.error_unsupported_runtime',
  invalid_argument: 'httpdl.error_invalid_argument',
  unsupported_feature: 'httpdl.error_unsupported_feature',
  invalid_path: 'httpdl.error_invalid_path',
  permission_denied: 'httpdl.error_permission_denied',
  path_not_found: 'httpdl.error_path_not_found',
  already_exists: 'httpdl.error_already_exists',
  io_error: 'httpdl.error_io_error',
  network_error: 'httpdl.error_network_error',
  timeout: 'httpdl.error_timeout',
  tls_failed: 'httpdl.error_tls_failed',
  proxy_connect_failed: 'httpdl.error_proxy_connect_failed',
  http_status_error: 'httpdl.error_http_status_error',
  redirect_limit_exceeded: 'httpdl.error_redirect_limit_exceeded',
  resume_invalidated: 'httpdl.error_resume_invalidated',
  max_bytes_exceeded: 'httpdl.error_max_bytes_exceeded',
  checksum_mismatch: 'httpdl.error_checksum_mismatch',
  task_in_progress: 'httpdl.error_task_in_progress',
  too_many_tasks: 'httpdl.error_too_many_tasks',
  task_not_found: 'httpdl.error_task_not_found',
  canceled: 'httpdl.error_canceled',
  interrupted: 'httpdl.error_interrupted',
  path_outside_allowed_roots: 'httpdl.error_path_outside_allowed_roots',
  allowed_roots_required: 'httpdl.error_allowed_roots_required',
};

export type HttpDownloadStatusFilter =
  | ''
  | 'queued'
  | 'running'
  | 'canceling'
  | 'completed'
  | 'failed'
  | 'canceled';

export const HTTP_DOWNLOAD_STATUS_FILTERS: Array<{
  value: HttpDownloadStatusFilter;
  labelKey: I18nKey;
}> = [
  { value: '', labelKey: 'httpdl.filter_all' },
  { value: 'queued', labelKey: 'httpdl.status_queued' },
  { value: 'running', labelKey: 'httpdl.status_running' },
  { value: 'canceling', labelKey: 'httpdl.status_canceling' },
  { value: 'completed', labelKey: 'httpdl.status_completed' },
  { value: 'failed', labelKey: 'httpdl.status_failed' },
  { value: 'canceled', labelKey: 'httpdl.status_canceled' },
];

export function isHTTPDownloadActive(status: string): boolean {
  return status === 'queued' || status === 'running' || status === 'canceling';
}

export function isHTTPDownloadTerminal(status: string): boolean {
  return status === 'completed' || status === 'failed' || status === 'canceled';
}

export function httpDownloadProgressPercent(
  task: Pick<HttpDownloadTask, 'status' | 'total_bytes' | 'total_bytes_known' | 'bytes_downloaded'>
): number | null {
  if (task.status === 'completed') return 100;
  if (!task.total_bytes_known || task.total_bytes <= 0) return null;
  const pct = Math.round((task.bytes_downloaded / task.total_bytes) * 100);
  return Math.max(0, Math.min(100, pct));
}

export function httpDownloadEtaSeconds(
  task: Pick<
    HttpDownloadTask,
    'status' | 'total_bytes' | 'total_bytes_known' | 'bytes_downloaded' | 'speed_bytes_per_sec'
  >
): number | null {
  if (task.status !== 'running' || !task.total_bytes_known) return null;
  return estimateEtaSeconds(task.bytes_downloaded, task.total_bytes, task.speed_bytes_per_sec);
}

export function canResumeHTTPDownload(
  task: Pick<HttpDownloadTask, 'status' | 'error_code'>
): boolean {
  if (task.status !== 'failed' && task.status !== 'canceled') return false;
  return task.error_code !== 'checksum_mismatch' && task.error_code !== 'resume_invalidated';
}

export function canRestartHTTPDownload(task: Pick<HttpDownloadTask, 'status'>): boolean {
  return task.status === 'failed' || task.status === 'canceled';
}

export function httpDownloadErrorLabelKey(code?: string): I18nKey | null {
  if (!code) return null;
  return HTTP_DOWNLOAD_ERROR_LABEL_KEYS[code] ?? null;
}
