import React, { useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  ArrowDown01Icon,
  ArrowLeft01Icon,
  ArrowRight01Icon,
  Copy01Icon,
  Database01Icon,
  Download01Icon,
  EyeIcon,
  RefreshIcon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, classifyError, formatErrorHint, type AppError } from '@/api';
import { ErrorFeedbackPanel } from '@/components/ErrorFeedbackPanel';
import { EmptyState, type EmptyStateProps } from '@/components/empty/EmptyState';
import { FailedState } from '@/components/empty/FailedState';
import { ActivityDetailSheet } from '@/components/audit/ActivityDetailSheet';
import {
  ActivityFiltersBar,
  type ActivityFilterState,
} from '@/components/audit/ActivityFiltersBar';
import {
  isHighRiskActivity,
  mergeAuditActions,
  resolveTimeRangeBounds,
  type TimeRangePreset,
} from '@/components/audit/auditMeta';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { DisabledTooltipWrapper, TooltipGroup, TooltipLabel } from '@/components/ui/tooltip';
import { Skeleton } from '@/components/ui/skeleton';
import { Spinner } from '@/components/ui/spinner';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { pushToast } from '@/components/ui/toast';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { ZhHeadingText } from '@/components/ui/zh-heading-text';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import { formatLocalDateTime, formatRelativeTime } from '@/lib/time';
import type { ActivityEntry, ActivityExportFormat, Site, WorkspaceInfo } from '@/types';

interface Props {
  sites?: Site[];
}

const INITIAL_FILTERS: ActivityFilterState = {
  actor: '',
  siteId: '',
  decision: '',
  action: '',
  requestId: '',
  highRiskOnly: false,
  timeRange: 'all',
  customFrom: '',
  customTo: '',
};

export const LocalDataView: React.FC<Props> = ({ sites = [] }) => {
  const { t, locale } = useI18n();
  const [ws, setWs] = useState<WorkspaceInfo | null>(null);
  const [wsLoading, setWsLoading] = useState(true);
  const [wsErrorRaw, setWsErrorRaw] = useState<unknown>(null);
  const wsError: AppError | null = useMemo(
    () => (wsErrorRaw ? classifyError(wsErrorRaw, locale) : null),
    [wsErrorRaw, locale]
  );
  const [activity, setActivity] = useState<ActivityEntry[]>([]);
  const [observedActions, setObservedActions] = useState<string[]>([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(20);
  const [hasMore, setHasMore] = useState(false);
  const [loadingActivity, setLoadingActivity] = useState(true);
  const [loadedOnce, setLoadedOnce] = useState(false);
  const [loadError, setLoadError] = useState<AppError | null>(null);
  const [filters, setFilters] = useState<ActivityFilterState>(INITIAL_FILTERS);
  const [selectedEntry, setSelectedEntry] = useState<ActivityEntry | null>(null);
  const [busy, setBusy] = useState(false);
  const [exportingAudit, setExportingAudit] = useState(false);
  const showExportSpinner = useDelayedLoading(busy);
  const showAuditExportSpinner = useDelayedLoading(exportingAudit);
  const showRefreshSpin = useDelayedLoading(loadingActivity);
  const wsReqSeqRef = useRef(0);
  const reqSeqRef = useRef(0);
  const searchDebounceRef = useRef<number | null>(null);

  const hasFilters = Boolean(
    filters.actor ||
      filters.siteId ||
      filters.decision ||
      filters.action ||
      filters.requestId.trim() ||
      filters.highRiskOnly ||
      filters.timeRange !== 'all'
  );

  const siteNameById = useMemo(() => {
    const map: Record<string, string> = {};
    for (const s of sites) map[s.id] = s.name;
    return map;
  }, [sites]);

  const specificActions = useMemo(
    () => mergeAuditActions(observedActions),
    [observedActions]
  );

  const totalPages = Math.max(1, Math.ceil(total / pageSize));
  const timeRangeInvalid =
    filters.timeRange === 'custom' &&
    Boolean(resolveTimeRangeBounds(filters.timeRange, filters.customFrom, filters.customTo).invalid);

  async function loadWorkspace() {
    const seq = ++wsReqSeqRef.current;
    setWsLoading(true);
    try {
      const w = await api.getWorkspace();
      if (seq !== wsReqSeqRef.current) return;
      setWs(w);
      setWsErrorRaw(null);
    } catch (err) {
      if (seq !== wsReqSeqRef.current) return;
      setWsErrorRaw(err);
    } finally {
      if (seq === wsReqSeqRef.current) {
        setWsLoading(false);
      }
    }
  }

  async function loadActivity(opts?: {
    filters?: ActivityFilterState;
    page?: number;
    pageSize?: number;
  }) {
    const f = opts?.filters ?? filters;
    const bounds = resolveTimeRangeBounds(f.timeRange, f.customFrom, f.customTo);
    if (bounds.invalid) {
      return;
    }

    const targetPage = Math.max(1, opts?.page ?? page);
    const targetPageSize = opts?.pageSize ?? pageSize;

    const seq = ++reqSeqRef.current;
    setLoadingActivity(true);
    try {
      const a = await api.listActivity({
        page: targetPage,
        page_size: targetPageSize,
        actor: f.actor,
        site_id: f.siteId,
        decision: f.decision,
        action: f.action,
        q: f.requestId.trim(),
        high_risk: f.highRiskOnly || undefined,
        from: bounds.from,
        to: bounds.to,
      });
      if (seq !== reqSeqRef.current) return;

      if (Array.isArray(a.actions)) {
        setObservedActions(a.actions);
      }
      const nextTotal = typeof a.total === 'number' ? a.total : (a.items || []).length;
      const maxPage = Math.max(1, Math.ceil(nextTotal / targetPageSize));
      if (targetPage > maxPage && nextTotal > 0) {
        setPage(maxPage);
        void loadActivity({
          filters: f,
          page: maxPage,
          pageSize: targetPageSize,
        });
        return;
      }

      setActivity(a.items || []);
      setTotal(nextTotal);
      setPage(a.page || targetPage);
      setPageSize(a.page_size || targetPageSize);
      setHasMore(Boolean(a.has_more));
      setLoadError(null);
      setLoadedOnce(true);
    } catch (err) {
      if (seq !== reqSeqRef.current) return;
      setLoadError(classifyError(err, locale));
    } finally {
      if (seq === reqSeqRef.current) {
        setLoadingActivity(false);
      }
    }
  }

  useEffect(() => {
    void loadWorkspace();
    void loadActivity({ page: 1 });
    return () => {
      if (searchDebounceRef.current !== null) {
        window.clearTimeout(searchDebounceRef.current);
      }
    };
  }, []);

  function updateFilterAndReload(patch: Partial<ActivityFilterState>) {
    const next = { ...filters, ...patch };
    setFilters(next);
    void loadActivity({ filters: next, page: 1 });
  }

  function scheduleRequestIdSearch(nextValue: string) {
    const next = { ...filters, requestId: nextValue };
    setFilters(next);
    if (searchDebounceRef.current !== null) {
      window.clearTimeout(searchDebounceRef.current);
    }
    searchDebounceRef.current = window.setTimeout(() => {
      void loadActivity({ filters: next, page: 1 });
    }, 250);
  }

  function commitRequestIdFilter(nextValue: string) {
    if (searchDebounceRef.current !== null) {
      window.clearTimeout(searchDebounceRef.current);
    }
    updateFilterAndReload({ requestId: nextValue });
  }

  function handleTimeRangeChange(nextRange: TimeRangePreset) {
    const next = { ...filters, timeRange: nextRange };
    setFilters(next);
    if (nextRange !== 'custom' || next.customFrom || next.customTo) {
      void loadActivity({ filters: next, page: 1 });
    }
  }

  function resetAllFilters() {
    if (searchDebounceRef.current !== null) {
      window.clearTimeout(searchDebounceRef.current);
    }
    setFilters(INITIAL_FILTERS);
    void loadActivity({ filters: INITIAL_FILTERS, page: 1 });
  }

  async function handleExport() {
    setBusy(true);
    try {
      const res = await api.exportDatabase();
      pushToast(
        t('local.toast_exported', {
          path: res.path,
          bytes: res.size_bytes,
          notice: res.notice,
        }),
        'success',
        6000,
        {
          label: t('common.copy_path'),
          onClick: () => copyPath(t('local.export_path_label'), res.path),
        }
      );
      await Promise.all([loadWorkspace(), loadActivity({ page: 1 })]);
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setBusy(false);
    }
  }

  async function handleExportAudit(format: ActivityExportFormat) {
    const bounds = resolveTimeRangeBounds(filters.timeRange, filters.customFrom, filters.customTo);
    if (bounds.invalid) {
      return;
    }

    setExportingAudit(true);
    try {
      const res = await api.exportActivity(format, {
        actor: filters.actor,
        site_id: filters.siteId,
        decision: filters.decision,
        action: filters.action,
        q: filters.requestId.trim(),
        high_risk: filters.highRiskOnly || undefined,
        from: bounds.from,
        to: bounds.to,
      });
      pushToast(
        t(
          res.truncated
            ? 'local.toast_audit_exported_truncated'
            : 'local.toast_audit_exported',
          { count: res.count, filename: res.filename }
        ),
        'success'
      );
      void loadActivity();
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setExportingAudit(false);
    }
  }

  async function copyPath(label: string, value: string) {
    if (await copyText(value)) {
      pushToast(t('common.copied_item', { label }), 'success');
    }
  }

  return (
    <div className="flex flex-col gap-8" data-testid="local-data-view">
      <section className="flex flex-col gap-4">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex flex-col gap-1">
            <h2 className="flex items-center gap-2 font-heading text-sm font-semibold text-foreground">
              <HugeiconsIcon
                icon={Database01Icon}
                strokeWidth={2}
                className="size-4 shrink-0 text-muted-foreground"
              />
              <ZhHeadingText>{t('local.workspace')}</ZhHeadingText>
            </h2>
            <p className="text-[11px] text-muted-foreground">{t('local.restore_hint')}</p>
          </div>
          <Button
            size="sm"
            data-testid="export-db-btn"
            onClick={handleExport}
            disabled={busy}
          >
            {showExportSpinner ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <HugeiconsIcon icon={Download01Icon} strokeWidth={2} data-icon="inline-start" />
            )}
            {showExportSpinner ? t('local.exporting') : t('local.export_db')}
          </Button>
        </div>

        {wsLoading && !ws && !wsError ? (
          <div className="grid grid-cols-1 gap-6 md:grid-cols-3" data-testid="ws-loading">
            <div className="flex flex-col gap-1.5">
              <Skeleton className="h-3.5 w-24" />
              <Skeleton className="h-4 w-48" />
            </div>
            <div className="flex flex-col gap-1.5">
              <Skeleton className="h-3.5 w-24" />
              <Skeleton className="h-4 w-52" />
            </div>
            <div className="flex flex-col gap-1.5">
              <Skeleton className="h-3.5 w-24" />
              <Skeleton className="h-4 w-48" />
            </div>
          </div>
        ) : !ws && wsError ? (
          <FailedState
            size="card"
            error={wsError}
            title={t('empty.local_ws_failed')}
            onRetry={() => void loadWorkspace()}
            retrying={wsLoading}
          />
        ) : ws ? (
          <TooltipGroup side="top" sideOffset={4} className="grid grid-cols-1 gap-6 md:grid-cols-3">
            <div className="flex flex-col gap-1">
              <div className="flex items-center gap-2 text-xs text-muted-foreground">
                <span>{t('local.ws_dir')}</span>
                <TooltipLabel content={t('common.copy')}>
                  <button
                    type="button"
                    aria-label={t('common.copy')}
                    className="text-muted-foreground/70 hover:text-foreground"
                    onClick={() => copyPath(t('local.ws_dir'), ws.workspace_dir)}
                  >
                    <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} className="size-3" />
                  </button>
                </TooltipLabel>
              </div>
              <div className="font-mono text-xs wrap-anywhere text-foreground" data-testid="ws-dir">
                {ws.workspace_dir}
              </div>
            </div>

            <div className="flex flex-col gap-1">
              <div className="flex items-center gap-2 text-xs text-muted-foreground">
                <span>{t('local.sqlite_db')}</span>
                <TooltipLabel content={t('common.copy')}>
                  <button
                    type="button"
                    aria-label={t('common.copy')}
                    className="text-muted-foreground/70 hover:text-foreground"
                    onClick={() => copyPath(t('local.sqlite_db'), ws.db_path)}
                  >
                    <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} className="size-3" />
                  </button>
                </TooltipLabel>
              </div>
              <div
                className="font-mono text-xs wrap-anywhere text-foreground"
                data-testid="ws-db-path"
              >
                {ws.db_path}
              </div>
            </div>

            <div className="flex flex-col gap-1">
              <div className="flex items-center gap-2 text-xs text-muted-foreground">
                <span>{t('local.downloads_dir')}</span>
                <TooltipLabel content={t('common.copy')}>
                  <button
                    type="button"
                    aria-label={t('common.copy')}
                    className="text-muted-foreground/70 hover:text-foreground"
                    onClick={() => copyPath(t('local.downloads_dir'), ws.downloads_dir)}
                  >
                    <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} className="size-3" />
                  </button>
                </TooltipLabel>
              </div>
              <div className="font-mono text-xs wrap-anywhere text-foreground">
                {ws.downloads_dir}
              </div>
            </div>
          </TooltipGroup>
        ) : null}
      </section>

      <section className="flex flex-col gap-3">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex items-center gap-2">
            <h2 className="font-heading text-sm font-semibold text-foreground">
              <ZhHeadingText>{t('local.audit_log')}</ZhHeadingText>
            </h2>
            <span className="font-mono text-[11px] tabular-nums text-muted-foreground">
              {total} {t('common.total')}
            </span>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <DropdownMenu>
              <DisabledTooltipWrapper
                reason={timeRangeInvalid ? t('local.time_range_invalid') : undefined}
              >
                <DropdownMenuTrigger
                  render={
                    <Button
                      size="sm"
                      variant="outline"
                      data-testid="activity-export-btn"
                      disabled={exportingAudit || timeRangeInvalid}
                    />
                  }
                >
                  {showAuditExportSpinner ? (
                    <Spinner data-icon="inline-start" />
                  ) : (
                    <HugeiconsIcon icon={Download01Icon} strokeWidth={2} data-icon="inline-start" />
                  )}
                  {t('local.export_audit')}
                  <HugeiconsIcon icon={ArrowDown01Icon} strokeWidth={2} data-icon="inline-end" />
                </DropdownMenuTrigger>
              </DisabledTooltipWrapper>
              <DropdownMenuContent align="end" className="w-40">
                <DropdownMenuItem
                  data-testid="activity-export-json"
                  onClick={() => void handleExportAudit('json')}
                >
                  {t('local.export_json')}
                </DropdownMenuItem>
                <DropdownMenuItem
                  data-testid="activity-export-csv"
                  onClick={() => void handleExportAudit('csv')}
                >
                  {t('local.export_csv')}
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>

            <Button
              size="sm"
              variant="ghost"
              disabled={loadingActivity}
              onClick={() => {
                void loadWorkspace();
                void loadActivity();
              }}
            >
              <HugeiconsIcon
                icon={RefreshIcon}
                strokeWidth={2}
                data-icon="inline-start"
                className={cn(showRefreshSpin && 'animate-spin')}
              />
              {t('common.refresh')}
            </Button>
          </div>
        </div>

        <ActivityFiltersBar
          filters={filters}
          sites={sites}
          specificActions={specificActions}
          hasFilters={hasFilters}
          loading={loadingActivity}
          timeRangeInvalid={timeRangeInvalid}
          onRequestIdChange={scheduleRequestIdSearch}
          onRequestIdCommit={commitRequestIdFilter}
          onHighRiskOnlyChange={(value) => updateFilterAndReload({ highRiskOnly: value })}
          onTimeRangeChange={handleTimeRangeChange}
          onCustomFromChange={(value) => setFilters((prev) => ({ ...prev, customFrom: value }))}
          onCustomToChange={(value) => setFilters((prev) => ({ ...prev, customTo: value }))}
          onApplyCustomRange={() => void loadActivity({ page: 1 })}
          onActionChange={(value) => updateFilterAndReload({ action: value })}
          onActorChange={(value) => updateFilterAndReload({ actor: value })}
          onSiteChange={(value) => updateFilterAndReload({ siteId: value })}
          onDecisionChange={(value) => updateFilterAndReload({ decision: value })}
          onReset={resetAllFilters}
        />

        {loadError && activity.length > 0 && (
          <div className="flex flex-col gap-2" data-testid="activity-inline-error">
            <ErrorFeedbackPanel error={loadError} compact />
            <div className="flex justify-end">
              <Button
                type="button"
                size="xs"
                variant="outline"
                disabled={loadingActivity}
                onClick={() => {
                  if (!ws) void loadWorkspace();
                  void loadActivity();
                }}
              >
                <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
                {t('common.retry')}
              </Button>
            </div>
          </div>
        )}

        {loadingActivity && !loadedOnce && !loadError ? (
          <div className="flex flex-col gap-2 py-4" data-testid="activity-loading">
            <Skeleton className="h-9 w-full rounded-md" />
            <Skeleton className="h-9 w-full rounded-md" />
            <Skeleton className="h-9 w-full rounded-md" />
            <Skeleton className="h-9 w-full rounded-md" />
          </div>
        ) : loadError && activity.length === 0 ? (
          <FailedState
            size="page"
            data-testid="activity-error"
            error={loadError}
            title={t('empty.local_failed')}
            reassurance={t('empty.local_failed_safe')}
            onRetry={() => void loadActivity()}
            retrying={loadingActivity}
          />
        ) : activity.length === 0 ? (
          !hasFilters ? (
            <EmptyState
              size="page"
              data-testid="activity-empty"
              icon={{ name: 'log', tone: 'neutral' }}
              title={t('local.empty')}
              description={t('empty.local_desc')}
            />
          ) : (
            <EmptyState
              size="page"
              data-testid="activity-empty"
              announce
              icon={{ name: 'search', tone: 'accent' }}
              title={
                filters.requestId.trim()
                  ? t('empty.local_no_match_query', { query: filters.requestId.trim() })
                  : t('local.empty_filtered')
              }
              description={t('empty.local_filter_desc')}
              actions={
                (filters.timeRange !== 'all'
                  ? [
                      {
                        label: t('empty.clear_filters'),
                        onClick: resetAllFilters,
                        variant: 'secondary',
                      },
                      {
                        label: t('empty.search_all_time'),
                        onClick: () => handleTimeRangeChange('all'),
                        variant: 'ghost',
                      },
                    ]
                  : [
                      {
                        label: t('empty.clear_filters'),
                        onClick: resetAllFilters,
                        variant: 'secondary',
                      },
                    ]) satisfies EmptyStateProps['actions']
              }
            />
          )
        ) : (
          <>
            <Table data-testid="activity-table">
              <TableHeader>
                <TableRow className="hover:bg-transparent">
                  <TableHead className="pl-2">{t('local.col_time')}</TableHead>
                  <TableHead>{t('local.col_actor')}</TableHead>
                  <TableHead>{t('local.col_action')}</TableHead>
                  <TableHead>{t('local.col_target')}</TableHead>
                  <TableHead>{t('local.col_result')}</TableHead>
                  <TableHead>{t('local.col_request_id')}</TableHead>
                  <TableHead className="pr-2 text-right">{t('local.col_details')}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {activity.map((a) => {
                  const siteName = a.target_site_id ? siteNameById[a.target_site_id] : undefined;
                  const highRisk = isHighRiskActivity(a);
                  return (
                    <TableRow
                      key={a.id}
                      data-testid={`activity-row-${a.id}`}
                      tabIndex={0}
                      className="cursor-pointer"
                      onClick={() => setSelectedEntry(a)}
                      onKeyDown={(e) => {
                        if (e.key === 'Enter' || e.key === ' ') {
                          e.preventDefault();
                          setSelectedEntry(a);
                        }
                      }}
                    >
                      <TableCell className="pl-2 font-mono text-[11px] tabular-nums text-muted-foreground">
                        <TooltipLabel
                          content={formatLocalDateTime(a.created_at)}
                          touchBehavior="none"
                        >
                          <span>{formatRelativeTime(a.created_at, locale)}</span>
                        </TooltipLabel>
                      </TableCell>
                      <TableCell>
                        <div className="flex flex-col gap-1 font-mono text-xs">
                          <span className="text-foreground">{a.actor_type}</span>
                          {a.client_id && (
                            <span className="text-[11px] text-muted-foreground">
                              {a.client_id}
                            </span>
                          )}
                        </div>
                      </TableCell>
                      <TableCell>
                        <div className="flex flex-col gap-1">
                          <div className="flex items-center gap-2 font-mono text-xs">
                            <span>{a.action}</span>
                            {highRisk && (
                              <Badge
                                variant="destructive"
                                className="h-4 gap-1 px-1 py-0 text-[10px]"
                              >
                                <HugeiconsIcon
                                  icon={Alert02Icon}
                                  strokeWidth={2}
                                  className="size-2.5"
                                />
                                {t('local.high_risk')}
                              </Badge>
                            )}
                          </div>
                          {a.details?.summary && (
                            <span className="max-w-72 truncate text-[11px] text-muted-foreground">
                              {a.details.summary}
                            </span>
                          )}
                        </div>
                      </TableCell>
                      <TableCell className="font-mono text-xs">
                        {siteName ? (
                          <div className="font-sans font-medium text-foreground">{siteName}</div>
                        ) : (
                          <div>{a.target_site_id || '-'}</div>
                        )}
                        {a.target_path && (
                          <div className="max-w-64 truncate text-[11px] text-muted-foreground">
                            {a.target_path}
                          </div>
                        )}
                      </TableCell>
                      <TableCell>
                        <div className="flex items-center gap-2 font-mono text-xs">
                          <span
                            className={cn(
                              'font-medium',
                              a.decision === 'allow' ? 'text-status-ok' : 'text-destructive'
                            )}
                          >
                            {a.decision}
                          </span>
                          <span className="text-muted-foreground">{a.result_code}</span>
                        </div>
                      </TableCell>
                      <TableCell className="font-mono text-[11px] text-muted-foreground">
                        {a.request_id}
                      </TableCell>
                      <TableCell className="pr-2 text-right">
                        <Button
                          size="xs"
                          variant="ghost"
                          data-testid={`activity-inspect-${a.id}`}
                          onClick={(e) => {
                            e.stopPropagation();
                            setSelectedEntry(a);
                          }}
                        >
                          <HugeiconsIcon icon={EyeIcon} strokeWidth={2} data-icon="inline-start" />
                          {t('local.inspect_entry')}
                        </Button>
                      </TableCell>
                    </TableRow>
                  );
                })}
              </TableBody>
            </Table>

            <div
              className="flex flex-wrap items-center justify-between gap-2 pt-1"
              data-testid="activity-pagination"
            >
              <span
                className="font-mono text-[11px] tabular-nums text-muted-foreground"
                data-testid="activity-page-info"
              >
                {t('common.page_of_total', { page, totalPages, total })}
              </span>
              <div className="flex items-center gap-2">
                <NativeSelect
                  size="sm"
                  className="w-28"
                  aria-label={t('common.records_per_page')}
                  data-testid="activity-pagesize-select"
                  value={pageSize}
                  disabled={loadingActivity}
                  onChange={(e) => {
                    const nextSize = Number(e.target.value) || 20;
                    void loadActivity({ page: 1, pageSize: nextSize });
                  }}
                >
                  <NativeSelectOption value={20}>20 {t('common.per_page')}</NativeSelectOption>
                  <NativeSelectOption value={50}>50 {t('common.per_page')}</NativeSelectOption>
                  <NativeSelectOption value={100}>100 {t('common.per_page')}</NativeSelectOption>
                  <NativeSelectOption value={200}>200 {t('common.per_page')}</NativeSelectOption>
                </NativeSelect>
                <div className="flex items-center gap-1">
                  <Button
                    size="xs"
                    variant="ghost"
                    data-testid="activity-prev-page"
                    disabled={loadingActivity || page <= 1}
                    onClick={() => {
                      const prev = Math.max(1, page - 1);
                      void loadActivity({ page: prev });
                    }}
                  >
                    <HugeiconsIcon
                      icon={ArrowLeft01Icon}
                      strokeWidth={2}
                      data-icon="inline-start"
                    />
                    {t('common.previous')}
                  </Button>
                  <Button
                    size="xs"
                    variant="ghost"
                    data-testid="activity-next-page"
                    disabled={loadingActivity || (!hasMore && page >= totalPages)}
                    onClick={() => {
                      const next = page + 1;
                      void loadActivity({ page: next });
                    }}
                  >
                    {t('common.next')}
                    <HugeiconsIcon
                      icon={ArrowRight01Icon}
                      strokeWidth={2}
                      data-icon="inline-end"
                    />
                  </Button>
                </div>
              </div>
            </div>
          </>
        )}
      </section>

      <ActivityDetailSheet
        entry={selectedEntry}
        siteName={
          selectedEntry?.target_site_id
            ? siteNameById[selectedEntry.target_site_id]
            : undefined
        }
        onClose={() => setSelectedEntry(null)}
        onFilterRequestId={commitRequestIdFilter}
      />
    </div>
  );
};
