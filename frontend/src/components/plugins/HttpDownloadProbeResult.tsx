import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Cancel01Icon } from '@hugeicons/core-free-icons';

import { formatBytes } from '@/components/diagnostics/formatters';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { ScrollArea } from '@/components/ui/scroll-area';
import { useI18n } from '@/lib/i18n';
import { formatLocalDateTime } from '@/lib/time';
import type { HttpDownloadProbeResult as ProbeResult } from '@/types';

interface Props {
  result: ProbeResult;
  onClose: () => void;
}

export const HttpDownloadProbeResult: React.FC<Props> = ({ result, onClose }) => {
  const { t } = useI18n();
  const headers = result.response_headers ?? result.headers ?? [];
  const redirects = result.redirects ?? [];
  const events = result.events ?? [];

  function flagLabel(value: boolean): string {
    return value ? t('common.yes') : t('common.no');
  }

  return (
    <section
      className="flex flex-col gap-3 rounded-xl border border-status-info-border bg-status-info-subtle/50 p-4"
      data-testid="httpdl-probe-result"
    >
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="flex min-w-0 flex-col gap-1">
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-xs font-semibold text-foreground">
              {t('httpdl.probe_result_title')}
            </span>
            <Badge variant="outline">{result.status_code}</Badge>
            <span className="font-mono text-caption text-muted-foreground">
              {result.duration_ms} ms
            </span>
          </div>
          <code className="break-all font-mono text-caption text-muted-foreground">
            {result.final_url || result.url}
          </code>
        </div>
        <Button
          type="button"
          size="xs"
          variant="ghost"
          data-testid="httpdl-probe-close"
          onClick={onClose}
        >
          <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} data-icon="inline-start" />
          {t('httpdl.close_probe')}
        </Button>
      </div>

      <dl className="grid grid-cols-2 gap-3 md:grid-cols-4">
        <div className="flex min-w-0 flex-col gap-1">
          <dt className="text-caption text-muted-foreground">{t('httpdl.probe_content_length')}</dt>
          <dd className="font-mono text-xs text-foreground">
            {result.content_length > 0 ? formatBytes(result.content_length) : '-'}
          </dd>
        </div>
        <div className="flex min-w-0 flex-col gap-1">
          <dt className="text-caption text-muted-foreground">{t('httpdl.probe_accept_ranges')}</dt>
          <dd className="text-xs text-foreground">{flagLabel(result.accept_ranges)}</dd>
        </div>
        <div className="flex min-w-0 flex-col gap-1">
          <dt className="text-caption text-muted-foreground">{t('httpdl.etag')}</dt>
          <dd className="break-all font-mono text-caption text-foreground">{result.etag || '-'}</dd>
        </div>
        <div className="flex min-w-0 flex-col gap-1">
          <dt className="text-caption text-muted-foreground">{t('httpdl.last_modified')}</dt>
          <dd className="break-all font-mono text-caption text-foreground">
            {result.last_modified || '-'}
          </dd>
        </div>
        <div className="flex min-w-0 flex-col gap-1">
          <dt className="text-caption text-muted-foreground">{t('httpdl.probe_filename_hint')}</dt>
          <dd className="break-all font-mono text-caption text-foreground">
            {result.filename_hint || '-'}
          </dd>
        </div>
        <div className="flex min-w-0 flex-col gap-1">
          <dt className="text-caption text-muted-foreground">{t('httpdl.probe_final_url')}</dt>
          <dd className="break-all font-mono text-caption text-foreground">
            {result.final_url || '-'}
          </dd>
        </div>
      </dl>

      {redirects.length > 0 && (
        <div className="flex flex-col gap-1">
          <span className="text-caption text-muted-foreground">{t('httpdl.redirects')}</span>
          <ol className="flex flex-col gap-1" data-testid="httpdl-probe-redirects">
            {redirects.map((hop, index) => (
              <li
                key={`${hop.url}-${index}`}
                className="break-all rounded-lg border border-border/60 bg-card px-2 py-1 font-mono text-caption"
              >
                {hop.status_code} {hop.url} → {hop.location}
              </li>
            ))}
          </ol>
        </div>
      )}

      <div className="flex flex-col gap-1">
        <span className="text-caption text-muted-foreground">{t('httpdl.response_headers')}</span>
        <ScrollArea
          variant="compact"
          className="max-h-48 rounded-lg border border-border/60 bg-card"
          viewportClassName="p-2"
        >
          <pre
            className="whitespace-pre-wrap break-all font-mono text-caption text-foreground"
            data-testid="httpdl-probe-headers"
          >
            {headers.length > 0
              ? headers.map((item) => `${item.name}: ${item.value}`).join('\n')
              : '-'}
          </pre>
        </ScrollArea>
      </div>

      {events.length > 0 && (
        <div className="flex flex-col gap-1">
          <span className="text-caption text-muted-foreground">{t('httpdl.events')}</span>
          <ol className="flex flex-col gap-1" data-testid="httpdl-probe-events">
            {events.map((event, index) => (
              <li
                key={`${event.timestamp}-${index}`}
                className="rounded-lg border border-border/60 bg-card px-2 py-1 text-caption"
              >
                <span className="me-2 font-mono text-2xs text-muted-foreground">
                  {formatLocalDateTime(event.timestamp)}
                </span>
                <span className="break-words text-foreground">{event.message}</span>
              </li>
            ))}
          </ol>
        </div>
      )}
    </section>
  );
};
