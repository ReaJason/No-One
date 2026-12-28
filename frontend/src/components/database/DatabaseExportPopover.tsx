import React, { useMemo, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Cancel01Icon, Delete02Icon, Download01Icon, PlayIcon } from '@hugeicons/core-free-icons';

import { api, formatErrorHint } from '@/api';
import { formatBytes } from '@/components/diagnostics/formatters';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Field, FieldLabel } from '@/components/ui/field';
import { HairlineList, HairlineListItem } from '@/components/ui/hairline-list';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Spinner } from '@/components/ui/spinner';
import { pushToast } from '@/components/ui/toast';
import { useI18n } from '@/lib/i18n';
import type { DatabaseExportFormat, DatabaseExportJob } from '@/types';

export interface ExportRequestContext {
  connectionId: string;
  sessionId?: string;
  isInMemorySqlite?: boolean;
  database?: string;
  schema?: string;
  table?: string;
  sourceSql?: string;
}

interface Props {
  siteId: string;
  jobs: DatabaseExportJob[];
  defaultFormat: DatabaseExportFormat;
  requestContext: ExportRequestContext | null;
  offlineCachedMode: boolean;
  onExportStarted: (job: DatabaseExportJob, format: DatabaseExportFormat) => void;
  onRefreshJobs: () => void;
}

export const DatabaseExportPopover: React.FC<Props> = ({
  siteId,
  jobs,
  defaultFormat,
  requestContext,
  offlineCachedMode,
  onExportStarted,
  onRefreshJobs,
}) => {
  const { t } = useI18n();
  const [format, setFormat] = useState<DatabaseExportFormat>(defaultFormat);
  const [includeHeader, setIncludeHeader] = useState(true);
  const [includeBom, setIncludeBom] = useState(false);
  const [starting, setStarting] = useState(false);
  const [busyJobId, setBusyJobId] = useState<string | null>(null);

  const tableTarget = requestContext?.table?.trim() || '';
  const sqlTarget = requestContext?.sourceSql?.trim() || '';
  const requiresSession = Boolean(requestContext?.isInMemorySqlite && !requestContext?.sessionId);

  const exportHint = useMemo(() => {
    if (!requestContext) return t('db.export_target_missing');
    if (requiresSession) return t('db.export_memory_requires_session');
    if (format === 'ddl') {
      return tableTarget ? null : t('db.export_ddl_requires_table');
    }
    return tableTarget || sqlTarget ? null : t('db.export_target_missing');
  }, [format, requestContext, requiresSession, sqlTarget, t, tableTarget]);

  const canStartExport = Boolean(requestContext && !offlineCachedMode && !starting && !exportHint);

  const exportTargetSummary = useMemo(() => {
    if (tableTarget) {
      return requestContext?.schema ? `${requestContext.schema}.${tableTarget}` : tableTarget;
    }
    if (sqlTarget) {
      const collapsed = sqlTarget.replace(/\s+/g, ' ');
      return collapsed.length > 72 ? `${collapsed.slice(0, 72)}...` : collapsed;
    }
    return '';
  }, [requestContext?.schema, sqlTarget, tableTarget]);

  const handleStartExport = async () => {
    if (!requestContext || !canStartExport) return;
    setStarting(true);
    try {
      const res = await api.startDatabaseExport(siteId, {
        connection_id: requestContext.connectionId,
        format,
        source_sql: requestContext.sourceSql,
        database: requestContext.database,
        schema: requestContext.schema,
        table: requestContext.table,
        options: {
          include_header: format === 'csv' ? includeHeader : undefined,
          bom: format === 'csv' ? includeBom : undefined,
          session_id: requestContext.sessionId || undefined,
        },
      });
      onExportStarted(res.job, format);
      pushToast(t('db.toast_export_started'), 'info');
    } catch (err) {
      pushToast(formatErrorHint(err), 'error', 4500);
    } finally {
      setStarting(false);
    }
  };

  const handleCancelJob = async (jobId: string) => {
    setBusyJobId(jobId);
    try {
      await api.cancelDatabaseExport(siteId, jobId);
      pushToast(t('db.toast_export_cancelled'), 'success');
      onRefreshJobs();
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setBusyJobId(null);
    }
  };

  const handleDeleteJob = async (jobId: string) => {
    setBusyJobId(jobId);
    try {
      await api.deleteDatabaseExport(siteId, jobId);
      onRefreshJobs();
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setBusyJobId(null);
    }
  };

  const handleDownloadJob = async (job: DatabaseExportJob) => {
    setBusyJobId(job.id);
    try {
      const ext = job.format === 'jsonl' ? 'jsonl' : job.format === 'ddl' ? 'sql' : job.format;
      const fallback = `${job.connection_name || 'export'}-${job.id.slice(0, 8)}.${ext}`;
      const res = await api.downloadDatabaseExportArtifact(siteId, job.id, fallback);
      if (res.status === 'saved') {
        pushToast(t('db.toast_export_saved'), 'success');
      }
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setBusyJobId(null);
    }
  };

  return (
    <div className="flex flex-col" data-testid="db-export-panel">
      <div className="flex flex-col gap-3 border-b border-border p-3">
        <div className="flex items-center justify-between gap-2">
          <span className="text-xs font-semibold text-foreground">{t('db.export_title')}</span>
          {tableTarget && (
            <Badge variant="outline" className="h-4 px-1 font-mono text-3xs">
              <span>{tableTarget}</span>
            </Badge>
          )}
        </div>

        <div
          className="flex items-center justify-between gap-2 rounded-md border border-border/70 bg-muted/25 px-2 py-1 text-2xs"
          data-testid="db-export-target"
        >
          <span className="shrink-0 text-muted-foreground">{t('db.export_target_label')}</span>
          <span
            className="min-w-0 truncate font-mono text-foreground"
            title={tableTarget || sqlTarget || undefined}
          >
            {exportTargetSummary || '—'}
          </span>
        </div>

        <Field>
          <FieldLabel htmlFor="db-export-format">{t('db.export_format')}</FieldLabel>
          <NativeSelect
            id="db-export-format"
            size="sm"
            value={format}
            onChange={(e) => setFormat(e.target.value as DatabaseExportFormat)}
            data-testid="db-export-format-select"
          >
            <NativeSelectOption value="csv">CSV</NativeSelectOption>
            <NativeSelectOption value="json">JSON</NativeSelectOption>
            <NativeSelectOption value="jsonl">{t('db.format_jsonl')}</NativeSelectOption>
            <NativeSelectOption value="sql">{t('db.format_sql_insert')}</NativeSelectOption>
            <NativeSelectOption value="ddl">DDL</NativeSelectOption>
          </NativeSelect>
        </Field>

        {format === 'csv' && (
          <div className="flex items-center gap-4 text-xs text-muted-foreground">
            <label className="inline-flex items-center gap-2">
              <Checkbox checked={includeHeader} onCheckedChange={setIncludeHeader} />
              <span>{t('db.export_csv_header')}</span>
            </label>
            <label className="inline-flex items-center gap-2">
              <Checkbox checked={includeBom} onCheckedChange={setIncludeBom} />
              <span>{t('db.export_csv_bom')}</span>
            </label>
          </div>
        )}

        {exportHint && (
          <div
            className="rounded-md border border-status-warn/40 bg-status-warn/10 px-2 py-1 text-2xs text-status-warn"
            data-testid="db-export-hint"
          >
            {exportHint}
          </div>
        )}

        <Button
          type="button"
          size="xs"
          variant="default"
          disabled={!canStartExport}
          data-testid="db-export-start-btn"
          onClick={() => void handleStartExport()}
        >
          {starting ? (
            <Spinner data-icon="inline-start" />
          ) : (
            <HugeiconsIcon icon={PlayIcon} strokeWidth={2} data-icon="inline-start" />
          )}
          {t('db.export_start')}
        </Button>
      </div>

      <div className="flex flex-col gap-1 p-3">
        <div className="flex items-center justify-between text-2xs font-medium text-muted-foreground">
          <span>{t('db.export_jobs_title')}</span>
          <span className="font-mono tabular-nums">{jobs.length}</span>
        </div>

        {jobs.length === 0 ? (
          <div className="py-3 text-center text-xs text-muted-foreground">
            {t('db.export_jobs_empty')}
          </div>
        ) : (
          <ScrollArea className="max-h-64" variant="menu">
            <HairlineList>
              {jobs.map((job) => {
                const isActive = job.status === 'queued' || job.status === 'running';
                const isDone = job.status === 'succeeded';
                const isBusy = busyJobId === job.id;
                return (
                  <HairlineListItem key={job.id} className="py-2">
                    <div
                      className="flex items-start justify-between gap-2 text-xs"
                      data-testid={`db-export-job-${job.id}`}
                    >
                      <div className="flex min-w-0 flex-1 flex-col gap-1">
                        <div className="flex items-center gap-2">
                          <Badge variant="outline" className="h-4 px-1 font-mono text-3xs">
                            <span>{job.format.toUpperCase()}</span>
                          </Badge>
                          <span className="truncate font-medium text-foreground">
                            {job.connection_name || job.id.slice(0, 8)}
                          </span>
                          <Badge
                            variant={
                              job.status === 'failed'
                                ? 'destructive'
                                : isDone
                                  ? 'secondary'
                                  : 'outline'
                            }
                            className="h-4 px-1 font-mono text-3xs"
                          >
                            <span>{job.status}</span>
                          </Badge>
                        </div>
                        <div className="font-mono text-3xs tabular-nums text-muted-foreground">
                          {t('db.export_job_progress', {
                            rows: job.rows_written,
                            size: formatBytes(job.bytes_written),
                          })}
                          {job.truncated_cells > 0
                            ? ` · ${t('db.export_truncated_cells', { count: job.truncated_cells })}`
                            : ''}
                        </div>
                        {job.error_message && (
                          <div className="text-2xs text-destructive">{job.error_message}</div>
                        )}
                      </div>

                      <div className="flex shrink-0 items-center gap-1">
                        {isActive && (
                          <Button
                            type="button"
                            size="icon-xs"
                            variant="ghost"
                            disabled={isBusy}
                            aria-label={t('common.cancel')}
                            data-testid={`db-export-cancel-${job.id}`}
                            onClick={() => void handleCancelJob(job.id)}
                          >
                            <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} />
                          </Button>
                        )}
                        {isDone && (
                          <Button
                            type="button"
                            size="icon-xs"
                            variant="outline"
                            disabled={isBusy}
                            aria-label={t('db.export_download')}
                            data-testid={`db-export-download-${job.id}`}
                            onClick={() => void handleDownloadJob(job)}
                          >
                            <HugeiconsIcon icon={Download01Icon} strokeWidth={2} />
                          </Button>
                        )}
                        {!isActive && (
                          <Button
                            type="button"
                            size="icon-xs"
                            variant="ghost"
                            disabled={isBusy}
                            aria-label={t('common.delete')}
                            data-testid={`db-export-delete-${job.id}`}
                            onClick={() => void handleDeleteJob(job.id)}
                          >
                            <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} />
                          </Button>
                        )}
                      </div>
                    </div>
                  </HairlineListItem>
                );
              })}
            </HairlineList>
          </ScrollArea>
        )}
      </div>
    </div>
  );
};
