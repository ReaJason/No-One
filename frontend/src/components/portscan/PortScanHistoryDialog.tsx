import React, { useEffect, useMemo, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  ArrowLeft01Icon,
  ArrowRight01Icon,
  Download01Icon,
  RefreshIcon,
  Search01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, classifyError, formatErrorHint } from '@/api';
import { EmptyState } from '@/components/empty/EmptyState';
import { ErrorFeedbackPanel } from '@/components/ErrorFeedbackPanel';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Field, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Spinner } from '@/components/ui/spinner';
import { pushToast } from '@/components/ui/toast';
import { useI18n } from '@/lib/i18n';
import type { I18nKey } from '@/lib/i18n';
import {
  DEFAULT_PORT_SCAN_HISTORY_LIMIT,
  historyTargetLabel,
  isHistoryCIDREntry,
  isPortScanCIDRReport,
  isPortScanResponse,
} from '@/lib/portScanHistory';
import { summarizePortScanCIDRReport } from '@/lib/portScanCIDR';
import { formatLocalDateTime } from '@/lib/time';
import type { PortScanExportFormat, PortScanHistoryEntry, PortScanHistoryFilter } from '@/types';
import { CIDRReportBody } from './PortScanCIDRPanel';
import { PortScanResponseDetail } from './PortScanResponseDetail';

const EXPORT_FORMATS: readonly PortScanExportFormat[] = ['json', 'csv', 'html'];

const EXPORT_FORMAT_KEY: Record<PortScanExportFormat, I18nKey> = {
  json: 'portscan.history_export_json',
  csv: 'portscan.history_export_csv',
  html: 'portscan.history_export_html',
};

const HISTORY_LIMIT_OPTIONS = [50, 100, 200, 300] as const;

type FilterStatus = 'all' | 'success' | 'error';
type FilterMode = 'all' | 'single' | 'cidr' | 'enhanced' | 'basic';

interface FilterDraft {
  query: string;
  status: FilterStatus;
  mode: FilterMode;
  taskId: string;
  from: string;
  to: string;
  limit: number;
}

function createDefaultDraft(): FilterDraft {
  return {
    query: '',
    status: 'all',
    mode: 'all',
    taskId: '',
    from: '',
    to: '',
    limit: DEFAULT_PORT_SCAN_HISTORY_LIMIT,
  };
}

type ExportStatusState =
  | {
      kind: 'saved';
      filename: string;
      count: number;
      format: PortScanExportFormat;
      path?: string;
    }
  | { kind: 'canceled'; format: PortScanExportFormat };

interface DialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  siteId: string;
  onOpenEntry: (entry: PortScanHistoryEntry) => void;
}

interface BodyProps {
  siteId: string;
  onOpenEntry: (entry: PortScanHistoryEntry) => void;
  onClose: () => void;
}

const DetailMetaRow: React.FC<{ label: string; value: string; tone?: 'destructive' }> = ({
  label,
  value,
  tone,
}) => (
  <div className="flex items-start justify-between gap-3 border-b border-border/50 py-1 text-[11px] last:border-b-0">
    <span className="shrink-0 text-muted-foreground">{label}</span>
    <span
      className={cn(
        'min-w-0 break-all text-right font-mono text-foreground select-text',
        tone === 'destructive' && 'text-destructive'
      )}
    >
      {value}
    </span>
  </div>
);

function formatEntryEnhancedCounts(
  entry: PortScanHistoryEntry,
  t: ReturnType<typeof useI18n>['t']
) {
  return t('portscan.history_enhanced_counts_value', {
    banners: entry.banner_count ?? 0,
    fingerprints: entry.fingerprint_count ?? 0,
    udp: entry.udp_probe_count ?? 0,
    responded: entry.udp_responded_count ?? 0,
  });
}

const PortScanHistoryDialogBody: React.FC<BodyProps> = ({ siteId, onOpenEntry, onClose }) => {
  const { t, locale } = useI18n();

  const [draft, setDraft] = useState<FilterDraft>(createDefaultDraft);
  const [applied, setApplied] = useState<PortScanHistoryFilter>(() => ({
    limit: DEFAULT_PORT_SCAN_HISTORY_LIMIT,
    offset: 0,
  }));

  const [entries, setEntries] = useState<PortScanHistoryEntry[]>([]);
  const [listLoading, setListLoading] = useState(true);
  const [listErrorRaw, setListErrorRaw] = useState<unknown>(null);
  const [listReloadTick, setListReloadTick] = useState(0);

  const [selectedId, setSelectedId] = useState('');
  const [detailEntry, setDetailEntry] = useState<PortScanHistoryEntry | null>(null);
  const [detailLoading, setDetailLoading] = useState(false);
  const [detailErrorRaw, setDetailErrorRaw] = useState<unknown>(null);
  const [detailReloadTick, setDetailReloadTick] = useState(0);

  const [exportingKey, setExportingKey] = useState<string | null>(null);
  const [exportErrorRaw, setExportErrorRaw] = useState<unknown>(null);
  const [exportStatus, setExportStatus] = useState<ExportStatusState | null>(null);

  const listError = useMemo(
    () => (listErrorRaw ? classifyError(listErrorRaw, locale) : null),
    [listErrorRaw, locale]
  );
  const detailError = useMemo(
    () => (detailErrorRaw ? classifyError(detailErrorRaw, locale) : null),
    [detailErrorRaw, locale]
  );
  const exportError = useMemo(
    () => (exportErrorRaw ? classifyError(exportErrorRaw, locale) : null),
    [exportErrorRaw, locale]
  );

  useEffect(() => {
    const ctrl = new AbortController();
    setListLoading(true);
    setListErrorRaw(null);
    api
      .listSitePortScanHistoryFiltered(siteId, applied, ctrl.signal)
      .then((res) => {
        if (ctrl.signal.aborted) return;
        const list = res.entries ?? [];
        setEntries(list);
        setSelectedId((prev) =>
          prev && list.some((item) => item.id === prev) ? prev : (list[0]?.id ?? '')
        );
      })
      .catch((err) => {
        if (ctrl.signal.aborted) return;
        setListErrorRaw(err);
        setEntries([]);
        setSelectedId('');
      })
      .finally(() => {
        if (!ctrl.signal.aborted) setListLoading(false);
      });
    return () => ctrl.abort();
  }, [applied, listReloadTick, siteId]);

  useEffect(() => {
    if (!selectedId) {
      setDetailEntry(null);
      setDetailLoading(false);
      setDetailErrorRaw(null);
      return;
    }
    const ctrl = new AbortController();
    setDetailEntry(null);
    setDetailLoading(true);
    setDetailErrorRaw(null);
    api
      .getSitePortScanHistoryEntry(siteId, selectedId, ctrl.signal)
      .then((res) => {
        if (ctrl.signal.aborted) return;
        setDetailEntry(res.entry);
      })
      .catch((err) => {
        if (ctrl.signal.aborted) return;
        setDetailEntry(null);
        setDetailErrorRaw(err);
      })
      .finally(() => {
        if (!ctrl.signal.aborted) setDetailLoading(false);
      });
    return () => ctrl.abort();
  }, [detailReloadTick, selectedId, siteId]);

  const limit = applied.limit ?? DEFAULT_PORT_SCAN_HISTORY_LIMIT;
  const offset = applied.offset ?? 0;

  const handleApply = (event: React.FormEvent) => {
    event.preventDefault();
    const next: PortScanHistoryFilter = {
      limit: draft.limit,
      offset: 0,
    };
    const query = draft.query.trim();
    if (query) next.query = query;
    if (draft.status !== 'all') next.status = draft.status;
    if (draft.mode !== 'all') next.mode = draft.mode;
    const taskId = draft.taskId.trim();
    if (taskId) next.task_id = taskId;
    if (draft.from) next.from = draft.from;
    if (draft.to) next.to = draft.to;
    setApplied(next);
  };

  const handleReset = () => {
    setDraft(createDefaultDraft());
    setApplied({ limit: DEFAULT_PORT_SCAN_HISTORY_LIMIT, offset: 0 });
  };

  const handlePagePrev = () => {
    setApplied((prev) => {
      const prevLimit = prev.limit ?? DEFAULT_PORT_SCAN_HISTORY_LIMIT;
      const prevOffset = prev.offset ?? 0;
      return { ...prev, offset: Math.max(0, prevOffset - prevLimit) };
    });
  };

  const handlePageNext = () => {
    setApplied((prev) => {
      const prevLimit = prev.limit ?? DEFAULT_PORT_SCAN_HISTORY_LIMIT;
      const prevOffset = prev.offset ?? 0;
      return { ...prev, offset: prevOffset + prevLimit };
    });
  };

  const handleExportBatch = async (format: PortScanExportFormat) => {
    if (exportingKey) return;
    const key = `batch:${format}`;
    setExportingKey(key);
    setExportErrorRaw(null);
    setExportStatus(null);
    try {
      const res = await api.exportSitePortScanHistory(siteId, applied, format);
      if (res.status === 'canceled') {
        setExportStatus({ kind: 'canceled', format });
        pushToast(t('portscan.history_export_canceled'), 'info');
        return;
      }
      setExportStatus({
        kind: 'saved',
        filename: res.filename,
        count: res.count,
        format,
        ...(res.path ? { path: res.path } : {}),
      });
      pushToast(
        t('portscan.history_export_success_toast', {
          filename: res.filename,
          count: res.count,
        }),
        'success'
      );
    } catch (err) {
      setExportErrorRaw(err);
      pushToast(formatErrorHint(err, locale), 'error');
    } finally {
      setExportingKey((prev) => (prev === key ? null : prev));
    }
  };

  const handleExportEntry = async (format: PortScanExportFormat) => {
    if (exportingKey || !detailEntry) return;
    const entryId = detailEntry.id;
    const key = `entry:${format}`;
    setExportingKey(key);
    setExportErrorRaw(null);
    setExportStatus(null);
    try {
      const res = await api.exportSitePortScanHistoryEntry(siteId, entryId, format);
      if (res.status === 'canceled') {
        setExportStatus({ kind: 'canceled', format });
        pushToast(t('portscan.history_export_canceled'), 'info');
        return;
      }
      setExportStatus({
        kind: 'saved',
        filename: res.filename,
        count: res.count,
        format,
        ...(res.path ? { path: res.path } : {}),
      });
      pushToast(
        t('portscan.history_export_success_toast', {
          filename: res.filename,
          count: res.count,
        }),
        'success'
      );
    } catch (err) {
      setExportErrorRaw(err);
      pushToast(formatErrorHint(err, locale), 'error');
    } finally {
      setExportingKey((prev) => (prev === key ? null : prev));
    }
  };

  const detailResponse = detailEntry?.response;
  const detailHasEnhanced =
    Boolean(detailEntry) &&
    (Boolean(detailEntry?.enhanced) ||
      (detailEntry?.banner_count ?? 0) > 0 ||
      (detailEntry?.fingerprint_count ?? 0) > 0 ||
      (detailEntry?.udp_probe_count ?? 0) > 0 ||
      (detailEntry?.udp_responded_count ?? 0) > 0);

  return (
    <DialogContent
      className="flex h-[calc(100vh-2rem)] max-h-[760px] flex-col gap-3 overflow-hidden p-4 sm:max-w-5xl sm:p-6"
      data-testid="portscan-history-dialog"
    >
      <DialogHeader className="shrink-0 pe-8">
        <DialogTitle>{t('portscan.history_report_title')}</DialogTitle>
        <DialogDescription>{t('portscan.history_report_desc')}</DialogDescription>
      </DialogHeader>

      <form
        onSubmit={handleApply}
        className="flex shrink-0 flex-col gap-2 rounded-md border border-border bg-muted/20 p-3"
        data-testid="portscan-history-filters"
      >
        <div className="grid grid-cols-1 gap-2 sm:grid-cols-2 lg:grid-cols-4">
          <Field className="sm:col-span-2">
            <FieldLabel htmlFor="portscan-history-query">
              {t('portscan.history_filter_query')}
            </FieldLabel>
            <Input
              id="portscan-history-query"
              size="sm"
              value={draft.query}
              onChange={(e) => setDraft((prev) => ({ ...prev, query: e.target.value }))}
              placeholder={t('portscan.history_filter_query_placeholder')}
              data-testid="portscan-history-filter-query"
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="portscan-history-status">
              {t('portscan.history_filter_status')}
            </FieldLabel>
            <NativeSelect
              id="portscan-history-status"
              size="sm"
              className="w-full"
              value={draft.status}
              onChange={(e) =>
                setDraft((prev) => ({ ...prev, status: e.target.value as FilterStatus }))
              }
              data-testid="portscan-history-filter-status"
            >
              <NativeSelectOption value="all">
                {t('portscan.history_filter_all')}
              </NativeSelectOption>
              <NativeSelectOption value="success">
                {t('portscan.history_filter_status_success')}
              </NativeSelectOption>
              <NativeSelectOption value="error">
                {t('portscan.history_filter_status_error')}
              </NativeSelectOption>
            </NativeSelect>
          </Field>
          <Field>
            <FieldLabel htmlFor="portscan-history-mode">
              {t('portscan.history_filter_mode')}
            </FieldLabel>
            <NativeSelect
              id="portscan-history-mode"
              size="sm"
              className="w-full"
              value={draft.mode}
              onChange={(e) =>
                setDraft((prev) => ({ ...prev, mode: e.target.value as FilterMode }))
              }
              data-testid="portscan-history-filter-mode"
            >
              <NativeSelectOption value="all">
                {t('portscan.history_filter_all')}
              </NativeSelectOption>
              <NativeSelectOption value="single">{t('portscan.mode_single')}</NativeSelectOption>
              <NativeSelectOption value="cidr">{t('portscan.mode_cidr')}</NativeSelectOption>
              <NativeSelectOption value="enhanced">
                {t('portscan.history_filter_mode_enhanced')}
              </NativeSelectOption>
              <NativeSelectOption value="basic">
                {t('portscan.history_filter_mode_basic')}
              </NativeSelectOption>
            </NativeSelect>
          </Field>
          <Field>
            <FieldLabel htmlFor="portscan-history-task-id">
              {t('portscan.history_filter_task_id')}
            </FieldLabel>
            <Input
              id="portscan-history-task-id"
              size="sm"
              className="font-mono"
              value={draft.taskId}
              onChange={(e) => setDraft((prev) => ({ ...prev, taskId: e.target.value }))}
              placeholder={t('portscan.history_filter_task_id_placeholder')}
              data-testid="portscan-history-filter-task-id"
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="portscan-history-from">
              {t('portscan.history_filter_from')}
            </FieldLabel>
            <Input
              id="portscan-history-from"
              size="sm"
              type="date"
              className="font-mono"
              value={draft.from}
              onChange={(e) => setDraft((prev) => ({ ...prev, from: e.target.value }))}
              data-testid="portscan-history-filter-from"
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="portscan-history-to">{t('portscan.history_filter_to')}</FieldLabel>
            <Input
              id="portscan-history-to"
              size="sm"
              type="date"
              className="font-mono"
              value={draft.to}
              onChange={(e) => setDraft((prev) => ({ ...prev, to: e.target.value }))}
              data-testid="portscan-history-filter-to"
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="portscan-history-limit">
              {t('portscan.history_filter_limit')}
            </FieldLabel>
            <NativeSelect
              id="portscan-history-limit"
              size="sm"
              className="w-full"
              value={String(draft.limit)}
              onChange={(e) =>
                setDraft((prev) => ({ ...prev, limit: Number(e.target.value) || 100 }))
              }
              data-testid="portscan-history-filter-limit"
            >
              {HISTORY_LIMIT_OPTIONS.map((value) => (
                <NativeSelectOption key={value} value={String(value)}>
                  {String(value)}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          </Field>
        </div>
        <div className="flex flex-wrap items-center justify-end gap-2">
          <Button
            type="button"
            variant="ghost"
            size="sm"
            onClick={handleReset}
            data-testid="portscan-history-reset-btn"
          >
            {t('common.reset_filters')}
          </Button>
          <Button type="submit" size="sm" data-testid="portscan-history-apply-btn">
            <HugeiconsIcon icon={Search01Icon} size={13} strokeWidth={2} />
            <span>{t('portscan.history_filter_apply')}</span>
          </Button>
        </div>
      </form>

      <div className="flex min-h-0 flex-1 flex-col gap-3 overflow-hidden lg:grid lg:grid-cols-[minmax(0,0.9fr)_minmax(0,1.1fr)]">
        <div className="flex min-h-0 flex-1 flex-col gap-2 overflow-hidden rounded-md border border-border bg-card p-3">
          <div className="flex shrink-0 flex-wrap items-center justify-between gap-2">
            <div className="flex min-w-0 items-center gap-2">
              <span className="text-xs font-semibold text-foreground">
                {t('portscan.history_list_title')}
              </span>
              <Badge variant="outline" className="text-[11px]">
                {t('portscan.history_count', { count: entries.length })}
              </Badge>
              {entries.length > 0 && !listError && (
                <span className="font-mono text-[11px] tabular-nums text-muted-foreground">
                  {t('portscan.history_page_range', {
                    from: offset + 1,
                    to: offset + entries.length,
                  })}
                </span>
              )}
            </div>
            <div className="flex items-center gap-1">
              <Button
                type="button"
                variant="outline"
                size="icon-xs"
                aria-label={t('portscan.history_prev_page')}
                disabled={listLoading || offset <= 0}
                onClick={handlePagePrev}
                data-testid="portscan-history-prev-btn"
              >
                <HugeiconsIcon icon={ArrowLeft01Icon} size={12} strokeWidth={2} />
              </Button>
              <Button
                type="button"
                variant="outline"
                size="icon-xs"
                aria-label={t('portscan.history_next_page')}
                disabled={listLoading || entries.length < limit}
                onClick={handlePageNext}
                data-testid="portscan-history-next-btn"
              >
                <HugeiconsIcon icon={ArrowRight01Icon} size={12} strokeWidth={2} />
              </Button>
            </div>
          </div>

          {listError ? (
            <ScrollArea
              className="min-h-0 flex-1"
              viewportClassName="flex flex-col gap-2 pe-4 pb-2"
            >
              <ErrorFeedbackPanel error={listError} compact />
              <div className="flex justify-end">
                <Button
                  type="button"
                  variant="outline"
                  size="xs"
                  onClick={() => setListReloadTick((n) => n + 1)}
                  data-testid="portscan-history-list-retry-btn"
                >
                  <HugeiconsIcon icon={RefreshIcon} size={12} strokeWidth={2} />
                  <span>{t('common.retry')}</span>
                </Button>
              </div>
            </ScrollArea>
          ) : listLoading && entries.length === 0 ? (
            <div className="flex min-h-0 flex-1 items-center justify-center">
              <Spinner className="size-5" />
            </div>
          ) : entries.length === 0 ? (
            <div className="flex min-h-0 flex-1 items-center justify-center p-2">
              <EmptyState
                size="card"
                data-testid="portscan-history-empty"
                title={t('portscan.history_empty')}
                description={t('portscan.history_empty_hint')}
              />
            </div>
          ) : (
            <ScrollArea
              className="min-h-0 flex-1"
              viewportClassName="flex flex-col gap-1 pe-4 pb-2"
              viewportProps={{ 'data-testid': 'portscan-history-list-scroll' }}
            >
              {entries.map((item) => {
                const selected = selectedId === item.id;
                const isCidr = isHistoryCIDREntry(item);
                const showEnhancedBadge =
                  Boolean(item.enhanced) ||
                  (item.banner_count ?? 0) > 0 ||
                  (item.fingerprint_count ?? 0) > 0 ||
                  (item.udp_probe_count ?? 0) > 0;
                const hasCounts =
                  (item.banner_count ?? 0) +
                    (item.fingerprint_count ?? 0) +
                    (item.udp_probe_count ?? 0) >
                  0;
                return (
                  <button
                    key={item.id}
                    type="button"
                    aria-pressed={selected}
                    onClick={() => setSelectedId(item.id)}
                    data-testid={`portscan-history-row-${item.id}`}
                    className={cn(
                      'flex w-full flex-col gap-1 rounded-md border border-transparent px-2 py-2 text-start transition-colors outline-none hover:bg-muted/50 focus-visible:ring-1 focus-visible:ring-ring/50',
                      selected && 'border-primary/40 bg-primary/8'
                    )}
                  >
                    <span className="flex flex-wrap items-center justify-between gap-2">
                      <span className="font-mono text-[11px] text-muted-foreground">
                        {formatLocalDateTime(item.created_at)}
                      </span>
                      <span className="flex flex-wrap items-center gap-1">
                        {isCidr && (
                          <Badge variant="outline" className="text-[11px]">
                            {t('portscan.history_cidr_badge')}
                          </Badge>
                        )}
                        {showEnhancedBadge && (
                          <Badge variant="outline" className="text-[11px]">
                            {t('portscan.history_enhanced_badge')}
                          </Badge>
                        )}
                        {item.error_message && (
                          <Badge variant="destructive" className="text-[11px]">
                            {t('portscan.history_error_badge')}
                          </Badge>
                        )}
                      </span>
                    </span>
                    <span className="flex flex-wrap items-center justify-between gap-2">
                      <span className="min-w-0 break-all font-mono text-xs font-medium text-foreground">
                        {historyTargetLabel(item)}
                      </span>
                      <span className="flex flex-wrap items-center gap-2 font-mono text-[11px] tabular-nums text-muted-foreground">
                        <span>{t('portscan.history_open_badge', { open: item.open_count })}</span>
                        <span>{`${item.duration_ms} ms`}</span>
                      </span>
                    </span>
                    {hasCounts && (
                      <span className="font-mono text-[11px] text-muted-foreground">
                        {t('portscan.history_enhanced_counts_short', {
                          banners: item.banner_count ?? 0,
                          fingerprints: item.fingerprint_count ?? 0,
                          udp: item.udp_probe_count ?? 0,
                        })}
                      </span>
                    )}
                  </button>
                );
              })}
            </ScrollArea>
          )}
        </div>

        <div className="flex min-h-0 flex-1 flex-col gap-2 overflow-hidden rounded-md border border-border bg-card p-3">
          <div className="flex shrink-0 flex-wrap items-center justify-between gap-2">
            <span className="text-xs font-semibold text-foreground">
              {t('portscan.history_detail_title')}
            </span>
            {detailEntry && !detailLoading && !detailError && (
              <Button
                type="button"
                variant="outline"
                size="xs"
                onClick={() => {
                  onOpenEntry(detailEntry);
                  onClose();
                }}
                data-testid="portscan-history-open-workspace-btn"
              >
                <HugeiconsIcon icon={ArrowRight01Icon} size={12} strokeWidth={2} />
                <span>{t('portscan.history_open_workspace')}</span>
              </Button>
            )}
          </div>

          {!selectedId ? (
            <div className="flex min-h-0 flex-1 items-center justify-center p-2">
              <EmptyState
                size="card"
                data-testid="portscan-history-detail-empty"
                title={t('portscan.history_detail_empty')}
              />
            </div>
          ) : detailError ? (
            <ScrollArea
              className="min-h-0 flex-1"
              viewportClassName="flex flex-col gap-2 pe-4 pb-2"
            >
              <ErrorFeedbackPanel error={detailError} compact />
              <div className="flex justify-end">
                <Button
                  type="button"
                  variant="outline"
                  size="xs"
                  onClick={() => setDetailReloadTick((n) => n + 1)}
                  data-testid="portscan-history-detail-retry-btn"
                >
                  <HugeiconsIcon icon={RefreshIcon} size={12} strokeWidth={2} />
                  <span>{t('common.retry')}</span>
                </Button>
              </div>
            </ScrollArea>
          ) : detailLoading || !detailEntry ? (
            <div className="flex min-h-0 flex-1 items-center justify-center">
              <Spinner className="size-5" />
            </div>
          ) : (
            <ScrollArea
              className="min-h-0 flex-1"
              viewportClassName="flex flex-col gap-2 pe-4 pb-2"
              viewportProps={{ 'data-testid': 'portscan-history-detail-scroll' }}
            >
              <div
                className="flex flex-col gap-2 rounded-md border border-border bg-muted/20 p-3"
                data-testid="portscan-history-detail-meta"
              >
                <DetailMetaRow
                  label={t('portscan.history_meta_created')}
                  value={formatLocalDateTime(detailEntry.created_at)}
                />
                <DetailMetaRow
                  label={t('portscan.history_meta_target')}
                  value={historyTargetLabel(detailEntry)}
                />
                <DetailMetaRow
                  label={t('portscan.history_meta_kind')}
                  value={
                    isHistoryCIDREntry(detailEntry)
                      ? t('portscan.history_kind_cidr')
                      : t('portscan.history_kind_single')
                  }
                />
                <DetailMetaRow
                  label={t('portscan.history_meta_status')}
                  value={
                    detailEntry.error_message
                      ? t('portscan.history_status_error')
                      : t('portscan.history_status_success')
                  }
                  tone={detailEntry.error_message ? 'destructive' : undefined}
                />
                <DetailMetaRow label={t('portscan.history_meta_id')} value={detailEntry.id} />
                {detailEntry.task_id && (
                  <DetailMetaRow
                    label={t('portscan.history_meta_task_id')}
                    value={detailEntry.task_id}
                  />
                )}
                <DetailMetaRow
                  label={t('portscan.history_meta_ports')}
                  value={detailEntry.ports_expr?.trim() || t('common.none')}
                />
                <DetailMetaRow
                  label={t('portscan.history_meta_include_common')}
                  value={t(detailEntry.include_common ? 'common.yes' : 'common.no')}
                />
                <DetailMetaRow
                  label={t('portscan.history_meta_timeout')}
                  value={
                    detailEntry.timeout_ms !== undefined
                      ? `${detailEntry.timeout_ms} ms`
                      : t('common.none')
                  }
                />
                <DetailMetaRow
                  label={t('portscan.history_meta_concurrency')}
                  value={
                    detailEntry.concurrency !== undefined
                      ? String(detailEntry.concurrency)
                      : t('common.none')
                  }
                />
                <DetailMetaRow
                  label={t('portscan.history_meta_open_count')}
                  value={String(detailEntry.open_count)}
                />
                <DetailMetaRow
                  label={t('portscan.history_meta_checked_count')}
                  value={String(detailEntry.checked_count)}
                />
                <DetailMetaRow
                  label={t('portscan.history_meta_duration')}
                  value={`${detailEntry.duration_ms} ms`}
                />
                {detailHasEnhanced && (
                  <>
                    <DetailMetaRow
                      label={t('portscan.history_meta_enhanced_counts')}
                      value={formatEntryEnhancedCounts(detailEntry, t)}
                    />
                    <DetailMetaRow
                      label={t('portscan.history_meta_udp_responded')}
                      value={String(detailEntry.udp_responded_count ?? 0)}
                    />
                  </>
                )}
                {detailEntry.error_message && (
                  <DetailMetaRow
                    label={t('portscan.history_meta_error')}
                    value={detailEntry.error_message}
                    tone="destructive"
                  />
                )}
              </div>

              {detailResponse && isPortScanCIDRReport(detailResponse) ? (
                <CIDRReportBody
                  summary={summarizePortScanCIDRReport(detailResponse)}
                  results={detailResponse.results ?? []}
                  errorMessage={detailEntry.error_message || undefined}
                  rawReport={detailResponse}
                  t={t}
                />
              ) : detailResponse && isPortScanResponse(detailResponse) ? (
                <PortScanResponseDetail response={detailResponse} t={t} />
              ) : (
                <span className="text-[11px] text-muted-foreground">{t('common.no_data')}</span>
              )}

              <details
                className="rounded-md border border-border bg-muted/20 p-2"
                data-testid="portscan-history-raw"
              >
                <summary className="cursor-pointer text-xs text-muted-foreground">
                  {t('portscan.raw_json')}
                </summary>
                <ScrollArea
                  as="pre"
                  className="mt-2 max-h-56"
                  viewportClassName="pr-4 font-mono text-[11px] whitespace-pre-wrap break-all text-foreground select-text"
                  padContent={false}
                >
                  {JSON.stringify(detailEntry, null, 2)}
                </ScrollArea>
              </details>
            </ScrollArea>
          )}
        </div>
      </div>

      <div
        className="flex shrink-0 flex-col gap-2 border-t border-border/60 pt-2"
        data-testid="portscan-history-export-bar"
      >
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-[11px] text-muted-foreground">
              {t('portscan.history_export_batch')}
            </span>
            {EXPORT_FORMATS.map((format) => {
              const key = `batch:${format}`;
              return (
                <Button
                  key={`batch-${format}`}
                  type="button"
                  variant="outline"
                  size="xs"
                  disabled={exportingKey !== null}
                  onClick={() => void handleExportBatch(format)}
                  data-testid={`portscan-history-export-${format}`}
                >
                  {exportingKey === key ? (
                    <Spinner className="size-3" />
                  ) : (
                    <HugeiconsIcon icon={Download01Icon} size={12} strokeWidth={2} />
                  )}
                  <span>{t(EXPORT_FORMAT_KEY[format])}</span>
                </Button>
              );
            })}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-[11px] text-muted-foreground">
              {t('portscan.history_export_entry')}
            </span>
            {EXPORT_FORMATS.map((format) => {
              const key = `entry:${format}`;
              const disabled = exportingKey !== null || !detailEntry || detailLoading;
              return (
                <Button
                  key={`entry-${format}`}
                  type="button"
                  variant="outline"
                  size="xs"
                  disabled={disabled}
                  onClick={() => void handleExportEntry(format)}
                  data-testid={`portscan-history-entry-export-${format}`}
                >
                  {exportingKey === key ? (
                    <Spinner className="size-3" />
                  ) : (
                    <HugeiconsIcon icon={Download01Icon} size={12} strokeWidth={2} />
                  )}
                  <span>{t(EXPORT_FORMAT_KEY[format])}</span>
                </Button>
              );
            })}
          </div>
        </div>
        {exportError && <ErrorFeedbackPanel error={exportError} compact />}
        <div
          className="flex min-h-4 flex-wrap items-center gap-2 text-[11px] text-muted-foreground"
          aria-live="polite"
          data-testid="portscan-history-export-status"
        >
          {exportStatus?.kind === 'saved' &&
            (exportStatus.path ? (
              <span>
                {t('portscan.history_export_saved_path', {
                  filename: exportStatus.filename,
                  count: exportStatus.count,
                  path: exportStatus.path,
                })}
              </span>
            ) : (
              <span>
                {t('portscan.history_export_saved', {
                  filename: exportStatus.filename,
                  count: exportStatus.count,
                })}
              </span>
            ))}
          {exportStatus?.kind === 'canceled' && (
            <span>{t('portscan.history_export_canceled')}</span>
          )}
        </div>
      </div>
    </DialogContent>
  );
};

export const PortScanHistoryDialog: React.FC<DialogProps> = ({
  open,
  onOpenChange,
  siteId,
  onOpenEntry,
}) => (
  <Dialog open={open} onOpenChange={onOpenChange}>
    {open && (
      <PortScanHistoryDialogBody
        key={siteId}
        siteId={siteId}
        onOpenEntry={onOpenEntry}
        onClose={() => onOpenChange(false)}
      />
    )}
  </Dialog>
);
