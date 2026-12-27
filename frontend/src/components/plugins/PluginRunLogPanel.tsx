import React, { useEffect, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  AlertCircleIcon,
  Cancel01Icon,
  CheckmarkCircle02Icon,
  Loading03Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { ScrollArea } from '@/components/ui/scroll-area';
import { useI18n, type I18nKey } from '@/lib/i18n';
import type { PluginRunLogEntry } from '@/types';

const PHASE_KEYS: Record<string, I18nKey> = {
  prepare: 'plugins.runlog_phase_prepare',
  stage: 'plugins.runlog_phase_stage',
  compile: 'plugins.runlog_phase_compile',
  artifact: 'plugins.runlog_phase_artifact',
  carrier: 'plugins.runlog_phase_carrier',
  dispatch: 'plugins.runlog_phase_dispatch',
  response: 'plugins.runlog_phase_response',
  complete: 'plugins.runlog_phase_complete',
  error: 'plugins.runlog_phase_error',
};

interface Props {
  logs: PluginRunLogEntry[];
  status?: string;
  runId?: string;
  startedAt?: string;
}

export const PluginRunLogPanel: React.FC<Props> = ({ logs, status, runId, startedAt }) => {
  const { t } = useI18n();
  if (logs.length === 0) return null;
  const failed = status === 'error' || logs.some((entry) => entry.level === 'error');
  const startMs = startedAt ? Date.parse(startedAt) : Number.NaN;

  function offsetLabel(at: string): string {
    const ms = Date.parse(at);
    if (!Number.isFinite(startMs) || !Number.isFinite(ms)) return '';
    const delta = Math.max(0, ms - startMs);
    return `+${delta}ms`;
  }

  function phaseLabel(phase: string): string {
    return t(PHASE_KEYS[phase] ?? 'plugins.runlog_phase_default');
  }

  return (
    <section
      data-testid="plugin-run-log-panel"
      className="flex flex-col gap-3 rounded-2xl border border-border bg-card p-4"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <HugeiconsIcon
            icon={failed ? AlertCircleIcon : CheckmarkCircle02Icon}
            strokeWidth={2}
            className={cn('size-4', failed ? 'text-destructive' : 'text-status-ok')}
          />
          <span className="text-xs font-semibold text-foreground">{t('plugins.runlog_title')}</span>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Badge variant={failed ? 'destructive' : 'secondary'} data-testid="plugin-run-log-status">
            {failed ? t('plugins.runlog_status_error') : t('plugins.runlog_status_success')}
          </Badge>
          {runId && (
            <code
              data-testid="plugin-run-log-id"
              className="font-mono text-3xs text-muted-foreground"
            >
              {runId}
            </code>
          )}
        </div>
      </div>
      <ol className="flex flex-col gap-2">
        {logs.map((entry) => (
          <li key={entry.seq} data-testid="plugin-run-log-entry" className="flex gap-2 text-xs">
            <div className="flex w-16 shrink-0 flex-col gap-1">
              <Badge variant="outline" className="w-fit justify-center font-mono text-3xs">
                {phaseLabel(entry.phase)}
              </Badge>
              <span className="font-mono text-3xs text-muted-foreground">
                {offsetLabel(entry.at)}
              </span>
            </div>
            <div className="flex min-w-0 flex-1 flex-col gap-1">
              <span
                className={cn(
                  'break-words',
                  entry.level === 'error' ? 'text-destructive' : 'text-foreground'
                )}
              >
                {entry.message}
              </span>
              {entry.data && Object.keys(entry.data).length > 0 && (
                <details className="text-2xs text-muted-foreground">
                  <summary className="cursor-pointer select-none">
                    {t('plugins.runlog_data')}
                  </summary>
                  <ScrollArea
                    variant="compact"
                    className="mt-1 max-h-48 rounded-md bg-muted/40"
                    viewportClassName="p-2"
                  >
                    <pre
                      className="whitespace-pre-wrap break-all font-mono text-3xs text-foreground"
                      data-testid="plugin-run-log-data"
                    >
                      {JSON.stringify(entry.data, null, 2)}
                    </pre>
                  </ScrollArea>
                </details>
              )}
            </div>
          </li>
        ))}
      </ol>
    </section>
  );
};

interface LiveProps {
  pluginId: string;
  startedAtMs: number;
  onCancel?: () => void;
}

export const PluginLiveRunStatus: React.FC<LiveProps> = ({ pluginId, startedAtMs, onCancel }) => {
  const { t } = useI18n();
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 100);
    return () => window.clearInterval(timer);
  }, []);
  const seconds = Math.max(0, (now - startedAtMs) / 1000).toFixed(1);
  return (
    <section
      data-testid="plugin-live-run-status"
      role="status"
      aria-live="polite"
      className="flex flex-col gap-2 rounded-xl border border-primary/30 bg-primary/5 p-4 text-xs"
    >
      <div className="flex flex-wrap items-center gap-2">
        <HugeiconsIcon
          icon={Loading03Icon}
          strokeWidth={2}
          className="size-4 animate-spin text-primary"
        />
        <span className="font-semibold text-foreground">{t('plugins.runlog_status_running')}</span>
        <code className="font-mono text-2xs text-muted-foreground">{pluginId}</code>
        <div className="ms-auto flex items-center gap-2">
          <span className="font-mono text-2xs tabular-nums text-muted-foreground">
            {t('plugins.runlog_elapsed', { seconds })}
          </span>
          {onCancel && (
            <Button
              type="button"
              size="xs"
              variant="outline"
              data-testid="plugin-cancel-request-btn"
              onClick={onCancel}
            >
              <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} data-icon="inline-start" />
              {t('common.cancel_request')}
            </Button>
          )}
        </div>
      </div>
      <span className="text-muted-foreground">{t('plugins.runlog_running_detail')}</span>
    </section>
  );
};

// A small helper shared by history detail expansion. Response logs are present
// on successful invokes; failed invokes keep their run_log in request.
export function extractPluginRunLogs(
  response: Record<string, unknown> | null | undefined,
  request: Record<string, unknown> | undefined
): { logs: PluginRunLogEntry[]; runId?: string; status?: string; startedAt?: string } {
  const responseLogs = Array.isArray(response?.logs) ? (response.logs as PluginRunLogEntry[]) : [];
  const requestLogs = Array.isArray(request?.run_log)
    ? (request.run_log as PluginRunLogEntry[])
    : [];
  const logs = responseLogs.length > 0 ? responseLogs : requestLogs;
  const responseRunId = typeof response?.run_id === 'string' ? response.run_id : '';
  const requestRunId = typeof request?.run_id === 'string' ? request.run_id : '';
  const responseStatus = typeof response?.status === 'string' ? response.status : '';
  return {
    logs,
    runId: responseRunId || requestRunId || undefined,
    status: responseStatus || (logs.some((entry) => entry.level === 'error') ? 'error' : 'success'),
    startedAt: typeof response?.started_at === 'string' ? response.started_at : undefined,
  };
}
