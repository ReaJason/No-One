import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { AlertCircleIcon, FolderOpenIcon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { formatBytes } from '@/components/diagnostics/formatters';
import { extractParentDirectory } from '@/components/plugins/pluginCatalog';
import { HTTP_DOWNLOAD_STATUS_LABEL_KEYS, httpDownloadErrorLabelKey } from './httpDownloadUi';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { ScrollArea } from '@/components/ui/scroll-area';
import { useI18n } from '@/lib/i18n';
import { formatLocalDateTime } from '@/lib/time';
import { formatTransferSpeed } from '@/lib/transferSettings';
import type { HttpDownloadChecksumStatus, HttpDownloadTask } from '@/types';

function resolveChecksumStatus(task: HttpDownloadTask): HttpDownloadChecksumStatus {
  if (task.checksum_status) return task.checksum_status;
  const expected = (task.request.expected_sha256 || '').trim();
  if (!expected) return 'unconfigured';
  if (task.checksum_verified) return 'verified';
  if (task.error_code === 'checksum_mismatch') return 'mismatch';
  if (task.status === 'queued' || task.status === 'running' || task.status === 'canceling') {
    return 'pending';
  }
  return 'not_run';
}

interface Props {
  task: HttpDownloadTask;
  onOpenParent?: (path: string) => void;
}

interface FieldItemProps {
  label: string;
  value: React.ReactNode;
  mono?: boolean;
}

const FieldItem: React.FC<FieldItemProps> = ({ label, value, mono = false }) => (
  <div className="flex min-w-0 flex-col gap-1">
    <dt className="text-2xs text-muted-foreground">{label}</dt>
    <dd className={cn('min-w-0 break-words text-xs text-foreground', mono && 'font-mono text-2xs')}>
      {value}
    </dd>
  </div>
);

const PlaintextLines: React.FC<{ lines: string[]; testId: string }> = ({ lines, testId }) => (
  <ScrollArea
    variant="compact"
    className="max-h-56 rounded-lg border border-border/60 bg-muted/25"
    viewportClassName="p-2"
  >
    <pre
      data-testid={testId}
      className="whitespace-pre-wrap break-all font-mono text-2xs leading-relaxed text-foreground"
    >
      {lines.length > 0 ? lines.join('\n') : '-'}
    </pre>
  </ScrollArea>
);

export const HttpDownloadDetail: React.FC<Props> = ({ task, onOpenParent }) => {
  const { t } = useI18n();
  const request = task.request;
  const parentDir = request.dest_path ? extractParentDirectory(request.dest_path) : '';
  const requestHeaders = (request.headers ?? []).map((item) => `${item.name}: ${item.value}`);
  const responseHeaders = (task.response_headers ?? []).map(
    (item) => `${item.name}: ${item.value}`
  );
  const redirects = task.redirects ?? [];
  const events = task.events ?? [];
  const errorKey = httpDownloadErrorLabelKey(task.error_code);
  const percent =
    task.total_bytes_known && task.total_bytes > 0
      ? `${Math.min(100, Math.round((task.bytes_downloaded / task.total_bytes) * 100))}%`
      : null;
  const checksumStatus = resolveChecksumStatus(task);
  const checksumStatusLabel =
    checksumStatus === 'verified'
      ? t('httpdl.checksum_passed')
      : checksumStatus === 'mismatch'
        ? t('httpdl.checksum_mismatch')
        : checksumStatus === 'pending'
          ? t('httpdl.checksum_pending')
          : checksumStatus === 'not_run'
            ? t('httpdl.checksum_not_run')
            : t('httpdl.checksum_unconfigured');

  function flagLabel(value: boolean): string {
    return value ? t('common.yes') : t('common.no');
  }

  return (
    <section
      className="flex flex-col gap-3 rounded-2xl border border-border bg-card p-4"
      data-testid="httpdl-detail"
    >
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex min-w-0 flex-col gap-1">
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-xs font-semibold text-foreground">
              {t('httpdl.detail_title')}
            </span>
            <Badge variant="outline" data-testid="httpdl-detail-status">
              {t(HTTP_DOWNLOAD_STATUS_LABEL_KEYS[task.status] ?? 'httpdl.status_failed')}
            </Badge>
            <code className="font-mono text-2xs text-muted-foreground">{task.id}</code>
          </div>
          <code className="break-all font-mono text-2xs text-muted-foreground">
            {request.dest_path || '-'}
          </code>
        </div>
        {onOpenParent && parentDir && (
          <Button
            type="button"
            size="xs"
            variant="outline"
            data-testid="httpdl-open-parent-btn"
            onClick={() => onOpenParent(parentDir)}
          >
            <HugeiconsIcon icon={FolderOpenIcon} strokeWidth={2} data-icon="inline-start" />
            {t('httpdl.open_parent')}
          </Button>
        )}
      </div>

      {(task.error_code || task.error_message) && (
        <Alert variant="destructive" data-testid="httpdl-detail-error">
          <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
          <AlertDescription className="flex flex-col gap-1 text-xs">
            {task.error_code && (
              <span className="font-medium">
                {errorKey ? t(errorKey) : task.error_code}
                <code className="ms-2 font-mono text-2xs">{task.error_code}</code>
              </span>
            )}
            {task.error_message && (
              <span className="break-all font-mono text-2xs">{task.error_message}</span>
            )}
          </AlertDescription>
        </Alert>
      )}

      <div className="flex flex-col gap-2">
        <h4 className="text-xs font-semibold text-foreground">{t('httpdl.overview')}</h4>
        <dl className="grid grid-cols-2 gap-3 md:grid-cols-4">
          <FieldItem
            label={t('httpdl.mode')}
            value={
              task.mode === 'background' ? t('httpdl.mode_background') : t('httpdl.mode_chunked')
            }
          />
          <FieldItem
            label={t('httpdl.http_status')}
            value={task.http_status ? String(task.http_status) : '-'}
            mono
          />
          <FieldItem
            label={t('httpdl.bytes')}
            value={`${formatBytes(task.bytes_downloaded)} / ${
              task.total_bytes_known ? formatBytes(task.total_bytes) : t('httpdl.total_unknown')
            }${percent ? ` (${percent})` : ''}`}
            mono
          />
          <FieldItem
            label={t('httpdl.speed')}
            value={formatTransferSpeed(task.speed_bytes_per_sec)}
            mono
          />
          <FieldItem label={t('httpdl.created_at')} value={formatLocalDateTime(task.created_at)} />
          <FieldItem
            label={t('httpdl.started_at')}
            value={task.started_at ? formatLocalDateTime(task.started_at) : '-'}
          />
          <FieldItem
            label={t('httpdl.finished_at')}
            value={task.finished_at ? formatLocalDateTime(task.finished_at) : '-'}
          />
          <FieldItem label={t('httpdl.updated_at')} value={formatLocalDateTime(task.updated_at)} />
          <FieldItem label={t('httpdl.retry_count')} value={String(task.retry_count)} mono />
          <FieldItem label={t('httpdl.next_offset')} value={String(task.next_offset)} mono />
          <FieldItem label={t('httpdl.slice_completed')} value={flagLabel(task.slice_completed)} />
        </dl>
      </div>

      <div className="flex flex-col gap-2">
        <h4 className="text-xs font-semibold text-foreground">{t('httpdl.request_snapshot')}</h4>
        <dl className="grid grid-cols-1 gap-3 md:grid-cols-2">
          <FieldItem label={t('httpdl.url')} value={request.url || '-'} mono />
          <FieldItem label={t('httpdl.final_url')} value={task.final_url || '-'} mono />
          <FieldItem label={t('httpdl.dest_path')} value={request.dest_path || '-'} mono />
          <FieldItem label={t('httpdl.part_path')} value={task.part_path || '-'} mono />
          <FieldItem label={t('httpdl.action')} value={request.action || '-'} mono />
          <FieldItem label={t('httpdl.overwrite')} value={flagLabel(request.overwrite)} />
          <FieldItem label={t('httpdl.create_parents')} value={flagLabel(request.create_parents)} />
          <FieldItem
            label={t('httpdl.follow_redirects')}
            value={flagLabel(request.follow_redirects)}
          />
          <FieldItem label={t('httpdl.max_redirects')} value={String(request.max_redirects)} mono />
          <FieldItem
            label={t('httpdl.connect_timeout_ms')}
            value={String(request.connect_timeout_ms)}
            mono
          />
          <FieldItem
            label={t('httpdl.read_timeout_ms')}
            value={String(request.read_timeout_ms)}
            mono
          />
          <FieldItem label={t('httpdl.verify_tls')} value={flagLabel(request.verify_tls)} />
          <FieldItem label={t('httpdl.max_bytes')} value={String(request.max_bytes)} mono />
          <FieldItem
            label={t('httpdl.expected_sha256')}
            value={request.expected_sha256 || '-'}
            mono
          />
          <FieldItem label={t('httpdl.resume')} value={flagLabel(request.resume)} />
          <FieldItem label={t('httpdl.restart')} value={flagLabel(request.restart)} />
          <FieldItem label={t('httpdl.resume_etag')} value={request.resume_etag || '-'} mono />
          <FieldItem
            label={t('httpdl.resume_last_modified')}
            value={request.resume_last_modified || '-'}
            mono
          />
          <FieldItem
            label={t('httpdl.expected_total_bytes')}
            value={request.expected_total_bytes ? String(request.expected_total_bytes) : '-'}
            mono
          />
          <FieldItem label={t('httpdl.slice_bytes')} value={String(request.slice_bytes)} mono />
          <FieldItem label={t('httpdl.slice_ms')} value={String(request.slice_ms)} mono />
          <FieldItem
            label={t('httpdl.allowed_roots')}
            value={
              (request.allowed_roots ?? []).length > 0 ? request.allowed_roots!.join('\n') : '-'
            }
            mono
          />
          <FieldItem label={t('httpdl.proxy_url')} value={request.proxy_url || '-'} mono />
          <FieldItem
            label={t('httpdl.proxy_username')}
            value={request.proxy_username || '-'}
            mono
          />
          <FieldItem
            label={t('httpdl.proxy_password')}
            value={request.proxy_password || '-'}
            mono
          />
        </dl>
        <div className="flex flex-col gap-1">
          <span className="text-2xs text-muted-foreground">{t('httpdl.headers')}</span>
          <PlaintextLines lines={requestHeaders} testId="httpdl-request-headers" />
        </div>
      </div>

      <div className="flex flex-col gap-2">
        <h4 className="text-xs font-semibold text-foreground">{t('httpdl.response_section')}</h4>
        <dl className="grid grid-cols-1 gap-3 md:grid-cols-3">
          <FieldItem label={t('httpdl.accept_ranges')} value={flagLabel(task.accept_ranges)} />
          <FieldItem label={t('httpdl.etag')} value={task.etag || '-'} mono />
          <FieldItem label={t('httpdl.last_modified')} value={task.last_modified || '-'} mono />
          <FieldItem label={t('httpdl.sha256')} value={task.sha256 || '-'} mono />
          <FieldItem
            label={t('httpdl.checksum_verified')}
            value={
              <span data-testid="httpdl-checksum-status" data-checksum-status={checksumStatus}>
                {checksumStatusLabel}
              </span>
            }
          />
        </dl>
        <div className="flex flex-col gap-1">
          <span className="text-2xs text-muted-foreground">{t('httpdl.response_headers')}</span>
          <PlaintextLines lines={responseHeaders} testId="httpdl-response-headers" />
        </div>
      </div>

      <div className="flex flex-col gap-2">
        <h4 className="text-xs font-semibold text-foreground">{t('httpdl.redirects')}</h4>
        {redirects.length === 0 ? (
          <span className="text-xs text-muted-foreground">-</span>
        ) : (
          <ol className="flex flex-col gap-2" data-testid="httpdl-redirects">
            {redirects.map((hop, index) => (
              <li
                key={`${hop.url}-${index}`}
                className="flex min-w-0 flex-col gap-1 rounded-xl border border-border/60 bg-card p-2 font-mono text-2xs"
              >
                <span className="text-muted-foreground">
                  {hop.status_code} {hop.url}
                </span>
                <span className="break-all text-foreground">{hop.location}</span>
              </li>
            ))}
          </ol>
        )}
      </div>

      <div className="flex flex-col gap-2">
        <h4 className="text-xs font-semibold text-foreground">{t('httpdl.events')}</h4>
        {events.length === 0 ? (
          <span className="text-xs text-muted-foreground">-</span>
        ) : (
          <ol className="flex flex-col gap-2" data-testid="httpdl-events">
            {events.map((event, index) => (
              <li
                key={`${event.timestamp}-${index}`}
                className="flex flex-col gap-1 rounded-xl border border-border/60 bg-card p-2 text-xs"
              >
                <div className="flex flex-wrap items-center gap-2 font-mono text-3xs text-muted-foreground">
                  <span>{formatLocalDateTime(event.timestamp)}</span>
                  <Badge variant={event.level === 'error' ? 'destructive' : 'outline'}>
                    {event.level}
                  </Badge>
                  <span>{event.kind}</span>
                </div>
                <span className="break-words text-foreground">{event.message}</span>
                {event.data && Object.keys(event.data).length > 0 && (
                  <pre className="whitespace-pre-wrap break-all font-mono text-3xs text-muted-foreground">
                    {JSON.stringify(event.data, null, 2)}
                  </pre>
                )}
              </li>
            ))}
          </ol>
        )}
      </div>
    </section>
  );
};
