import React, { useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  ArrowDown01Icon,
  ArrowLeft01Icon,
  ArrowRight01Icon,
  Audit02Icon,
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
  formatAuditActionLabel,
  formatAuditActorLabel,
  formatAuditDecisionLabel,
  formatAuditResultCodeLabel,
} from '@/components/audit/auditLabels';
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
import { DisabledTooltipWrapper, TooltipLabel } from '@/components/ui/tooltip';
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
import { ToolPageHeader } from '@/components/ui/tool-page-header';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { useI18n } from '@/lib/i18n';
import { formatLocalDateTime, formatRelativeTime } from '@/lib/time';
import type { ActivityEntry, ActivityExportFormat, ActivityFilterParams, Site } from '@/types';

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

function buildActivityFilterParams(f: ActivityFilterState): ActivityFilterParams | null {
  const bounds = resolveTimeRangeBounds(f.timeRange, f.customFrom, f.customTo);
  if (bounds.invalid) {
    return null;
  }
  return {
    actor: f.actor,
    site_id: f.siteId,
    decision: f.decision,
    action: f.action,
    q: f.requestId.trim(),
    high_risk: f.highRiskOnly || undefined,
    from: bounds.from,
    to: bounds.to,
  };
}

export const LocalDataView: React.FC<Props> = ({ sites = [] }) => {
  const { t, locale } = useI18n();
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
  const [exportingAudit, setExportingAudit] = useState(false);
  const showAuditExportSpinner = useDelayedLoading(exportingAudit);
  const showRefreshSpin = useDelayedLoading(loadingActivity);
  const reqSeqRef = useRef(0);
  const searchDebounceRef = useRef<number | null>(null);
  const filtersRef = useRef<ActivityFilterState>(INITIAL_FILTERS);
  filtersRef.current = filters;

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

  const specificActions = useMemo(() => mergeAuditActions(observedActions), [observedActions]);

  const totalPages = Math.max(1, Math.ceil(total / pageSize));
  const timeRangeInvalid =
    filters.timeRange === 'custom' &&
    Boolean(
      resolveTimeRangeBounds(filters.timeRange, filters.customFrom, filters.customTo).invalid
    );

  async function loadActivity(opts?: {
    filters?: ActivityFilterState;
    page?: number;
    pageSize?: number;
  }) {
    const f = opts?.filters ?? filters;
    const filterParams = buildActivityFilterParams(f);
    if (!filterParams) {
      return;
    }

    const targetPage = Math.max(1, opts?.page ?? page);
    const targetPageSize = opts?.pageSize ?? pageSize;

    const seq = ++reqSeqRef.current;
    setLoadingActivity(true);
    try {
      const a = await api.listActivity({
        ...filterParams,
        page: targetPage,
        page_size: targetPageSize,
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
      setHasMore(a.has_more);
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

  const loadActivityRef = useRef(loadActivity);
  loadActivityRef.current = loadActivity;

  useEffect(() => {
    void loadActivityRef.current({ page: 1 });
    return () => {
      if (searchDebounceRef.current !== null) {
        window.clearTimeout(searchDebounceRef.current);
      }
    };
  }, []);

  function cancelPendingRequestIdSearch() {
    if (searchDebounceRef.current !== null) {
      window.clearTimeout(searchDebounceRef.current);
      searchDebounceRef.current = null;
    }
  }

  function applyFiltersImmediately(next: ActivityFilterState) {
    cancelPendingRequestIdSearch();
    filtersRef.current = next;
    setFilters(next);
    void loadActivity({ filters: next, page: 1 });
  }

  function updateFilterAndReload(patch: Partial<ActivityFilterState>) {
    applyFiltersImmediately({ ...filtersRef.current, ...patch });
  }

  function scheduleRequestIdSearch(nextValue: string) {
    const next = { ...filtersRef.current, requestId: nextValue };
    filtersRef.current = next;
    setFilters(next);
    cancelPendingRequestIdSearch();
    searchDebounceRef.current = window.setTimeout(() => {
      searchDebounceRef.current = null;
      void loadActivity({ filters: filtersRef.current, page: 1 });
    }, 250);
  }

  function commitRequestIdFilter(nextValue: string) {
    applyFiltersImmediately({ ...filtersRef.current, requestId: nextValue });
  }

  function handleTimeRangeChange(nextRange: TimeRangePreset) {
    cancelPendingRequestIdSearch();
    const next = { ...filtersRef.current, timeRange: nextRange };
    filtersRef.current = next;
    setFilters(next);
    if (nextRange !== 'custom' || next.customFrom || next.customTo) {
      void loadActivity({ filters: next, page: 1 });
    }
  }

  function resetAllFilters() {
    applyFiltersImmediately(INITIAL_FILTERS);
  }

  async function handleExportAudit(format: ActivityExportFormat) {
    const hadPendingSearch = searchDebounceRef.current !== null;
    cancelPendingRequestIdSearch();
    const activeFilters = filtersRef.current;
    const filterParams = buildActivityFilterParams(activeFilters);
    if (!filterParams) {
      return;
    }

    setExportingAudit(true);
    try {
      const res = await api.exportActivity(format, filterParams);
      if (res.status !== 'saved') {
        return;
      }
      const savedName =
        res.path?.trim().replace(/\\/g, '/').split('/').filter(Boolean).pop() || res.filename;
      pushToast(
        t(res.truncated ? 'local.toast_audit_exported_truncated' : 'local.toast_audit_exported', {
          count: res.count,
          filename: savedName,
        }),
        'success'
      );
      const latestFilters = filtersRef.current;
      const filtersChanged = latestFilters !== activeFilters;
      void loadActivity({
        filters: latestFilters,
        page: hadPendingSearch || filtersChanged ? 1 : page,
      });
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setExportingAudit(false);
    }
  }

  return (
    <div className="flex flex-col gap-4" data-testid="local-data-view">
      <section className="flex flex-col gap-4">
        <ToolPageHeader
          icon={Audit02Icon}
          title={t('local.audit_log')}
          subtitle={t('local.audit_log_subtitle')}
          badges={
            <Badge variant="secondary" className="font-mono text-2xs tabular-nums">
              {t('common.total_count', { count: total })}
            </Badge>
          }
          actions={
            <>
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
                      <HugeiconsIcon
                        icon={Download01Icon}
                        strokeWidth={2}
                        data-icon="inline-start"
                      />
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
                variant="outline"
                disabled={loadingActivity}
                onClick={() => void loadActivity()}
              >
                <HugeiconsIcon
                  icon={RefreshIcon}
                  strokeWidth={2}
                  data-icon="inline-start"
                  className={cn(showRefreshSpin && 'animate-spin')}
                />
                {t('common.refresh')}
              </Button>
            </>
          }
        />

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
                onClick={() => void loadActivity()}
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
                  <TableHead align="end" className="pe-2">
                    {t('local.col_details')}
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {activity.map((a) => {
                  const siteName = a.target_site_id ? siteNameById[a.target_site_id] : undefined;
                  const highRisk = isHighRiskActivity(a);
                  const actorLabel = formatAuditActorLabel(a.actor_type, t);
                  const actionLabel = formatAuditActionLabel(a.action, t);
                  const decisionLabel = formatAuditDecisionLabel(a.decision, t);
                  const resultLabel = formatAuditResultCodeLabel(a.result_code, t);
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
                      <TableCell className="pl-2 font-mono text-2xs tabular-nums text-muted-foreground">
                        <TooltipLabel
                          content={formatLocalDateTime(a.created_at)}
                          touchBehavior="none"
                        >
                          <span>{formatRelativeTime(a.created_at, locale)}</span>
                        </TooltipLabel>
                      </TableCell>
                      <TableCell>
                        <div className="flex flex-col gap-1 text-xs">
                          <span className="font-medium text-foreground">{actorLabel}</span>
                          {actorLabel !== a.actor_type && (
                            <span className="font-mono text-2xs text-muted-foreground">
                              {a.actor_type}
                            </span>
                          )}
                          {a.client_id && (
                            <span className="font-mono text-2xs text-muted-foreground">
                              {a.client_id}
                            </span>
                          )}
                        </div>
                      </TableCell>
                      <TableCell>
                        <div className="flex flex-col gap-1">
                          <div className="flex items-center gap-2 text-xs">
                            <span className="font-medium text-foreground">{actionLabel}</span>
                            {highRisk && (
                              <Badge variant="destructive" className="h-4 gap-1 px-1 py-0 text-3xs">
                                <HugeiconsIcon
                                  icon={Alert02Icon}
                                  strokeWidth={2}
                                  className="size-2"
                                />
                                {t('local.high_risk')}
                              </Badge>
                            )}
                          </div>
                          {actionLabel !== a.action && (
                            <span className="font-mono text-2xs text-muted-foreground">
                              {a.action}
                            </span>
                          )}
                          {a.details?.summary && (
                            <span className="max-w-72 truncate text-2xs text-muted-foreground">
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
                          <div className="max-w-64 truncate text-2xs text-muted-foreground">
                            {a.target_path}
                          </div>
                        )}
                      </TableCell>
                      <TableCell>
                        <div className="flex flex-col gap-1 text-xs">
                          <div className="flex items-center gap-2">
                            <span
                              className={cn(
                                'font-medium',
                                a.decision === 'allow' ? 'text-status-ok' : 'text-destructive'
                              )}
                            >
                              {decisionLabel}
                            </span>
                            <span className="text-muted-foreground">{resultLabel}</span>
                          </div>
                          {(decisionLabel !== a.decision || resultLabel !== a.result_code) && (
                            <span className="font-mono text-2xs text-muted-foreground">
                              {a.decision} · {a.result_code}
                            </span>
                          )}
                        </div>
                      </TableCell>
                      <TableCell className="font-mono text-2xs text-muted-foreground">
                        {a.request_id}
                      </TableCell>
                      <TableCell align="end" className="pe-2">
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
                className="font-mono text-2xs tabular-nums text-muted-foreground"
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
                  <NativeSelectOption value={20}>
                    {t('common.per_page_count', { count: 20 })}
                  </NativeSelectOption>
                  <NativeSelectOption value={50}>
                    {t('common.per_page_count', { count: 50 })}
                  </NativeSelectOption>
                  <NativeSelectOption value={100}>
                    {t('common.per_page_count', { count: 100 })}
                  </NativeSelectOption>
                  <NativeSelectOption value={200}>
                    {t('common.per_page_count', { count: 200 })}
                  </NativeSelectOption>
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
                    <HugeiconsIcon icon={ArrowRight01Icon} strokeWidth={2} data-icon="inline-end" />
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
          selectedEntry?.target_site_id ? siteNameById[selectedEntry.target_site_id] : undefined
        }
        onClose={() => setSelectedEntry(null)}
        onFilterRequestId={commitRequestIdFilter}
      />
    </div>
  );
};
