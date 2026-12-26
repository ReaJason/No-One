import React, { useEffect, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { AlertCircleIcon, ArrowDown01Icon, ArrowRight01Icon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, formatErrorHint } from '@/api';
import { PluginExecutionResultCard } from '@/components/plugins/PluginExecutionResultCard';
import { extractPluginResultOk } from '@/components/plugins/pluginCatalog';
import { PluginRunLogPanel, extractPluginRunLogs } from '@/components/plugins/PluginRunLogPanel';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { ScrollArea } from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Spinner } from '@/components/ui/spinner';
import { ZhHeadingText } from '@/components/ui/zh-heading-text';
import { useI18n } from '@/lib/i18n';
import { formatLocalDateTime } from '@/lib/time';
import type { PluginActionHistoryEntry, PluginExecResponse } from '@/types';

const PLUGIN_HISTORY_PREVIEW_COUNT = 5;

function asPluginExecResponse(value: Record<string, unknown> | null): PluginExecResponse | null {
  if (!value || typeof value.plugin_id !== 'string') return null;
  if (!value.result || typeof value.result !== 'object' || Array.isArray(value.result)) return null;
  return value as unknown as PluginExecResponse;
}

const PluginActionHistoryItem: React.FC<{
  item: PluginActionHistoryEntry;
  siteId: string;
  onOpenPathInFiles?: (dirPath: string) => void;
}> = ({ item, siteId, onOpenPathInFiles }) => {
  const { t } = useI18n();
  const [expanded, setExpanded] = useState(false);
  const [loadedResponse, setLoadedResponse] = useState<Record<string, unknown> | null>(
    item.response ?? null
  );
  const [loadingResponse, setLoadingResponse] = useState(false);
  const [responseError, setResponseError] = useState('');
  const detailsId = React.useId();
  const request = item.request && Object.keys(item.request).length > 0 ? item.request : null;
  const response = loadedResponse && Object.keys(loadedResponse).length > 0 ? loadedResponse : null;
  const hasStoredResponse = item.has_response ?? Boolean(item.response);

  useEffect(() => {
    if (item.response && Object.keys(item.response).length > 0) {
      setLoadedResponse(item.response);
    }
  }, [item.id, item.response]);

  const rawResult =
    response?.result && typeof response.result === 'object' && !Array.isArray(response.result)
      ? (response.result as Record<string, string>)
      : null;
  const summaryResult =
    rawResult ??
    (item.result_ok || item.result_status || item.result_error_code || item.result_error_message
      ? {
          ...(item.result_ok ? { ok: item.result_ok } : {}),
          ...(item.result_status ? { status: item.result_status } : {}),
          ...(item.result_error_code ? { error_code: item.result_error_code } : {}),
          ...(item.result_error_message ? { error_message: item.result_error_message } : {}),
        }
      : null);
  const resultStatus = extractPluginResultOk(summaryResult);
  const envelopeErr =
    response && typeof response === 'object' && response.status === 'error'
      ? typeof response.error_message === 'string' && response.error_message
        ? response.error_message
        : typeof response.error_code === 'string' && response.error_code
          ? response.error_code
          : 'error'
      : '';
  const effectiveError =
    item.error_message ||
    envelopeErr ||
    (!resultStatus.ok ? resultStatus.errorMessage || resultStatus.errorCode : '');
  const runLog = extractPluginRunLogs(response, item.request);
  const hasDetails = Boolean(
    request || response || hasStoredResponse || effectiveError || runLog.logs.length > 0
  );

  let actionLabel = t('plugins.history_action_exec');
  if (item.action === 'load') actionLabel = t('plugins.history_action_load');
  if (item.action === 'unload') actionLabel = t('plugins.history_action_unload');

  let summary = t('plugins.history_success');
  if (item.action === 'load') summary = t('plugins.history_loaded');
  if (item.action === 'load' && response?.AlreadyLoaded === true) {
    summary = t('plugins.history_already_loaded');
  }
  if (item.action === 'unload' && typeof response?.Unloaded === 'number') {
    summary = t('plugins.history_unloaded', { count: response.Unloaded });
  }
  if (item.action === 'exec' && rawResult) {
    if (!resultStatus.ok) {
      summary = resultStatus.errorCode
        ? `[${resultStatus.errorCode}] ${resultStatus.errorMessage || ''}`.trim()
        : resultStatus.errorMessage || t('plugins.ext_result_failed');
    } else if (item.plugin_id === 'java.memory_dump' && rawResult.path) {
      summary = rawResult.path;
    } else if (item.plugin_id === 'java.shiro_key' && rawResult.key_base64) {
      summary = `${rawResult.key_length || '?'}B · ${rawResult.key_base64}`;
    } else if (item.plugin_id === 'java.bytecode' && rawResult.class_name) {
      summary = `${rawResult.class_name}.${rawResult.method || 'run'}`;
    } else {
      summary = t('plugins.history_result_keys', { count: Object.keys(rawResult).length });
    }
  } else if (item.action === 'exec' && !resultStatus.ok) {
    summary = resultStatus.errorCode
      ? `[${resultStatus.errorCode}] ${resultStatus.errorMessage || ''}`.trim()
      : resultStatus.errorMessage || t('plugins.ext_result_failed');
  } else if (item.action === 'exec' && hasStoredResponse) {
    summary = t('plugins.history_response_lazy');
  }
  if (item.error_message) {
    summary = item.error_message;
  }

  async function loadFullResponse() {
    setLoadingResponse(true);
    setResponseError('');
    try {
      const cache = await api.getSitePluginsCache(siteId, { entryId: item.id });
      const loaded = cache.history.find((entry) => entry.id === item.id);
      if (loaded?.response && Object.keys(loaded.response).length > 0) {
        setLoadedResponse(loaded.response);
      } else {
        setResponseError(t('plugins.history_response_missing'));
      }
    } catch (err) {
      setResponseError(formatErrorHint(err));
    } finally {
      setLoadingResponse(false);
    }
  }

  function handleToggle() {
    const nextExpanded = !expanded;
    setExpanded(nextExpanded);
    if (nextExpanded && hasStoredResponse && !response && !loadingResponse) {
      void loadFullResponse();
    }
  }

  const desktopResponse =
    item.action === 'exec' && item.plugin_id === 'desktop.screenshot'
      ? asPluginExecResponse(response)
      : null;

  return (
    <article
      data-testid="plugins-history-entry"
      className="border-b border-border/70 last:border-b-0"
    >
      <button
        type="button"
        data-testid="plugins-history-toggle"
        aria-expanded={expanded}
        aria-controls={detailsId}
        disabled={!hasDetails}
        onClick={handleToggle}
        className="group flex w-full cursor-pointer items-center gap-3 px-3 py-2 text-left transition-colors hover:bg-muted/40 focus-visible:relative focus-visible:z-10 focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring/50 disabled:cursor-default disabled:hover:bg-transparent"
      >
        <span
          className={cn(
            'min-w-14 w-fit shrink-0 whitespace-nowrap rounded-sm px-2 py-1 text-center font-mono text-3xs font-medium',
            effectiveError
              ? 'bg-destructive/15 text-destructive'
              : item.action === 'exec'
                ? 'bg-primary/15 text-primary'
                : item.action === 'load'
                  ? 'bg-status-ok/15 text-status-ok'
                  : 'bg-status-warn/15 text-status-warn'
          )}
        >
          {actionLabel}
        </span>
        <span className="min-w-0 flex-1">
          <span className="flex min-w-0 items-baseline gap-2">
            <code className="min-w-0 truncate font-mono text-xs font-semibold text-foreground select-text">
              {item.plugin_id}
            </code>
            {item.plugin_ver && (
              <span className="shrink-0 font-mono text-2xs text-muted-foreground">
                v{item.plugin_ver}
              </span>
            )}
            <span
              className={cn(
                'hidden min-w-0 flex-1 truncate text-right text-2xs sm:block',
                effectiveError ? 'text-destructive' : 'text-muted-foreground'
              )}
            >
              {summary}
            </span>
          </span>
          <span
            className={cn(
              'mt-1 block truncate text-2xs sm:hidden',
              effectiveError ? 'text-destructive' : 'text-muted-foreground'
            )}
          >
            {summary}
          </span>
        </span>
        <span className="flex shrink-0 items-center gap-3 font-mono text-2xs text-muted-foreground">
          <span
            data-testid="plugins-history-status"
            className={cn(
              'hidden rounded-sm px-2 py-1 text-3xs sm:inline',
              effectiveError
                ? 'bg-destructive/15 text-destructive'
                : 'bg-status-ok/15 text-status-ok'
            )}
          >
            {effectiveError ? t('plugins.runlog_status_error') : t('plugins.runlog_status_success')}
          </span>
          <span className="tabular-nums">{item.duration_ms} ms</span>
          <time className="hidden tabular-nums lg:inline" dateTime={item.created_at}>
            {formatLocalDateTime(item.created_at)}
          </time>
        </span>
        {hasDetails && (
          <HugeiconsIcon
            icon={expanded ? ArrowDown01Icon : ArrowRight01Icon}
            strokeWidth={2}
            className="size-4 shrink-0 text-muted-foreground transition-colors group-hover:text-foreground"
          />
        )}
      </button>

      {expanded && hasDetails && (
        <div
          id={detailsId}
          data-testid="plugins-history-details"
          className="grid gap-3 border-t border-border/70 bg-background/40 p-3 xl:grid-cols-2"
        >
          {runLog.logs.length > 0 && (
            <div className="xl:col-span-2">
              <PluginRunLogPanel
                logs={runLog.logs}
                status={runLog.status}
                runId={runLog.runId}
                startedAt={runLog.startedAt}
              />
            </div>
          )}
          {loadingResponse && (
            <div
              className="flex items-center gap-2 text-xs text-muted-foreground xl:col-span-2"
              data-testid="plugins-history-response-loading"
            >
              <Spinner className="size-3" />
              {t('plugins.history_loading_response')}
            </div>
          )}
          {responseError && (
            <Alert variant="destructive" className="xl:col-span-2">
              <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
              <AlertDescription className="text-xs" data-testid="plugins-history-response-error">
                {responseError}
              </AlertDescription>
            </Alert>
          )}
          {request && (
            <div className="flex min-w-0 flex-col gap-1">
              <span className="text-2xs font-medium text-muted-foreground">
                {t('plugins.history_request')}
              </span>
              <ScrollArea
                as="pre"
                orientation="both"
                className="max-h-56 rounded-md bg-muted/30"
                viewportClassName="noone-log-text p-3 pr-4 pb-4 text-2xs whitespace-pre-wrap wrap-anywhere text-foreground"
                padContent={false}
              >
                {JSON.stringify(request, null, 2)}
              </ScrollArea>
            </div>
          )}

          {desktopResponse ? (
            <div className="xl:col-span-2">
              <PluginExecutionResultCard
                response={desktopResponse}
                siteId={siteId}
                compact
                onOpenPathInFiles={onOpenPathInFiles}
              />
            </div>
          ) : item.error_message ? (
            <div className="flex min-w-0 flex-col gap-1">
              <span className="text-2xs font-medium text-destructive">
                {t('plugins.history_error')}
              </span>
              <ScrollArea
                as="pre"
                orientation="both"
                className="max-h-56 rounded-md bg-destructive/10"
                viewportClassName="noone-log-text p-3 pr-4 pb-4 text-2xs whitespace-pre-wrap wrap-anywhere text-destructive"
                padContent={false}
              >
                {item.error_message}
              </ScrollArea>
            </div>
          ) : hasStoredResponse && !response && !loadingResponse && !responseError ? (
            <div
              className="text-xs text-muted-foreground xl:col-span-2"
              data-testid="plugins-history-no-response"
            >
              {t('plugins.history_response_missing')}
            </div>
          ) : (
            response && (
              <div className="flex min-w-0 flex-col gap-1">
                <span
                  className={cn(
                    'text-2xs font-medium',
                    !resultStatus.ok ? 'text-destructive' : 'text-muted-foreground'
                  )}
                >
                  {t('plugins.history_response')}
                </span>
                <ScrollArea
                  as="pre"
                  orientation="both"
                  className={cn(
                    'max-h-64 rounded-md',
                    !resultStatus.ok ? 'bg-destructive/10' : 'bg-muted/30'
                  )}
                  viewportClassName={cn(
                    'noone-log-text p-3 pr-4 pb-4 text-2xs whitespace-pre-wrap wrap-anywhere',
                    !resultStatus.ok ? 'text-destructive' : 'text-foreground'
                  )}
                  padContent={false}
                >
                  {JSON.stringify(response, null, 2)}
                </ScrollArea>
              </div>
            )
          )}
        </div>
      )}
    </article>
  );
};

interface Props {
  entries: PluginActionHistoryEntry[];
  siteId: string;
  hasSelectedPlugin: boolean;
  scope: 'selected' | 'all';
  onScopeChange: (scope: 'selected' | 'all') => void;
  onOpenPathInFiles?: (dirPath: string) => void;
}

export const PluginActionHistoryList: React.FC<Props> = ({
  entries,
  siteId,
  hasSelectedPlugin,
  scope,
  onScopeChange,
  onOpenPathInFiles,
}) => {
  const { t } = useI18n();
  const [showAll, setShowAll] = useState(false);

  return (
    <section className="flex flex-col gap-3" data-testid="plugins-action-history">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <h3 className="font-heading text-sm font-semibold text-foreground">
            <ZhHeadingText>{t('plugins.history_title')}</ZhHeadingText>
          </h3>
          {entries.length > 0 && (
            <span className="font-mono text-xs text-muted-foreground">
              {t('plugins.history_count', { count: entries.length })}
            </span>
          )}
        </div>
        {hasSelectedPlugin && (
          <SegmentedControl
            size="sm"
            value={scope}
            onValueChange={(v) => {
              onScopeChange(v);
              setShowAll(false);
            }}
            data-testid="plugins-history-scope"
          >
            <SegmentedControlItem value="selected" data-testid="plugins-history-scope-selected">
              {t('plugins.history_scope_selected')}
            </SegmentedControlItem>
            <SegmentedControlItem value="all" data-testid="plugins-history-scope-all">
              {t('plugins.history_scope_all')}
            </SegmentedControlItem>
          </SegmentedControl>
        )}
      </div>

      {entries.length === 0 ? (
        <div className="rounded-xl border border-border/70 bg-muted/20 px-4 py-4 text-xs text-muted-foreground">
          {t('plugins.history_empty')}
        </div>
      ) : (
        <>
          <div className="overflow-hidden rounded-2xl border border-border/70 bg-muted/10">
            {(showAll ? entries : entries.slice(0, PLUGIN_HISTORY_PREVIEW_COUNT)).map((item) => (
              <PluginActionHistoryItem
                key={item.id}
                item={item}
                siteId={siteId}
                onOpenPathInFiles={onOpenPathInFiles}
              />
            ))}
          </div>
          {entries.length > PLUGIN_HISTORY_PREVIEW_COUNT && (
            <Button
              type="button"
              size="sm"
              variant="ghost"
              className="self-center"
              data-testid="plugins-history-show-all"
              onClick={() => setShowAll((value) => !value)}
            >
              {showAll
                ? t('plugins.history_show_recent', { count: PLUGIN_HISTORY_PREVIEW_COUNT })
                : t('plugins.history_show_all', { count: entries.length })}
            </Button>
          )}
        </>
      )}
    </section>
  );
};
