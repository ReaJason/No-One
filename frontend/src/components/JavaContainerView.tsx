import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  Cancel01Icon,
  CheckmarkCircle02Icon,
  Copy01Icon,
  Database01Icon,
  Delete02Icon,
  RefreshIcon,
  Search01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, classifyError, type AppError } from '@/api';
import { EmptyState } from '@/components/empty/EmptyState';
import { DiagnosticsWireframe } from '@/components/empty/EmptyWireframes';
import { ErrorFeedbackPanel } from '@/components/ErrorFeedbackPanel';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import {
  ScrollArea,
  collectDomSearchMatches,
  type ScrollSearchMatch,
} from '@/components/ui/scroll-area';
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
import { copyText } from '@/lib/clipboard';
import { useI18n, type I18nKey } from '@/lib/i18n';
import {
  buildJavaContainerKpis,
  buildVisibleComponentTypes,
  componentMatchesEndpointPath,
  isOrderedPipelineComponent,
  typeBadgeVariant,
  type JavaContainerTypeFilter,
} from '@/lib/javaContainerHelpers';
import { formatLocalDateTime } from '@/lib/time';
import type {
  JavaContainerComponent,
  JavaContainerHistoryEntry,
  JavaContainerSnapshotResponse,
  JavaContainerSummary,
  Site,
} from '@/types';

interface Props {
  site: Site;
  offlineCachedMode?: boolean;
  onCacheSummaryChange?: () => void;
  onOpenSettings?: () => void;
  onReconnect?: () => void;
  reconnecting?: boolean;
}

type TypeFilter = JavaContainerTypeFilter;

const EMPTY_SUMMARY: JavaContainerSummary = {
  context_count: 0,
  total_count: 0,
  servlet_count: 0,
  filter_count: 0,
  listener_count: 0,
  valve_count: 0,
  suspicious_count: 0,
};

const REASON_KEY_MAP: Record<string, I18nKey> = {
  no_class_on_disk: 'jc.reason_no_class_on_disk',
  missing_code_source: 'jc.reason_missing_code_source',
  anomalous_class_loader: 'jc.reason_anomalous_class_loader',
  undeclared_runtime_listener: 'jc.reason_undeclared_runtime_listener',
  undeclared_runtime_filter: 'jc.reason_undeclared_runtime_filter',
  bytecode_hook_agent: 'jc.reason_bytecode_hook_agent',
  wildcard_intercept: 'jc.reason_wildcard_intercept',
};

function shortClassName(fqcn: string): string {
  const idx = fqcn.lastIndexOf('.');
  return idx >= 0 ? fqcn.slice(idx + 1) : fqcn;
}

function shortCodeSource(src?: string): string {
  if (!src) return '';
  const cleaned = src.replace(/\/+$/, '');
  const idx = cleaned.lastIndexOf('/');
  return idx >= 0 ? cleaned.slice(idx + 1) : cleaned;
}

function renderHighlightedText(text: string, needle: string, groupTag: string): React.ReactNode {
  if (!needle || !text) return text;
  const lowerText = text.toLowerCase();
  const lowerNeedle = needle.toLowerCase();
  if (!lowerText.includes(lowerNeedle)) return text;

  const nodes: React.ReactNode[] = [];
  let cursor = 0;
  let matchIndex = lowerText.indexOf(lowerNeedle, cursor);
  let partKey = 0;
  while (matchIndex !== -1) {
    if (matchIndex > cursor) {
      nodes.push(text.slice(cursor, matchIndex));
    }
    const end = matchIndex + needle.length;
    nodes.push(
      <mark
        key={partKey++}
        data-jc-scroll-match="true"
        data-jc-match-tag={groupTag}
        className="rounded-xs bg-status-warn/30 px-0 text-inherit"
      >
        {text.slice(matchIndex, end)}
      </mark>
    );
    cursor = end;
    matchIndex = lowerText.indexOf(lowerNeedle, cursor);
  }
  if (cursor < text.length) {
    nodes.push(text.slice(cursor));
  }
  return nodes;
}

export function JavaContainerView({
  site,
  offlineCachedMode = false,
  onCacheSummaryChange,
  onOpenSettings,
  onReconnect,
  reconnecting = false,
}: Props): React.JSX.Element {
  const { t, locale } = useI18n();
  const [snapshot, setSnapshot] = useState<JavaContainerSnapshotResponse | null>(null);
  const [history, setHistory] = useState<JavaContainerHistoryEntry[]>([]);
  const [activeHistoryId, setActiveHistoryId] = useState<string>('');
  const [loading, setLoading] = useState(false);
  const [historyLoaded, setHistoryLoaded] = useState(false);
  const [errorInfo, setErrorInfo] = useState<AppError | null>(null);

  const [contextFilter, setContextFilter] = useState<string>('');
  const [typeFilter, setTypeFilter] = useState<TypeFilter>('all');
  const [suspiciousOnly, setSuspiciousOnly] = useState(false);
  const [search, setSearch] = useState('');
  const [selectedId, setSelectedId] = useState<string>('');
  const [removeTarget, setRemoveTarget] = useState<JavaContainerComponent | null>(null);
  const [removing, setRemoving] = useState(false);
  const [activeMatchIdx, setActiveMatchIdx] = useState(0);
  const [searchMatches, setSearchMatches] = useState<ScrollSearchMatch[]>([]);

  const abortRef = useRef<AbortController | null>(null);
  const tableViewportRef = useRef<HTMLElement | null>(null);
  const loadHistoryRef = useRef<() => Promise<JavaContainerHistoryEntry[]>>(async () => []);

  const loadHistory = useCallback(async () => {
    try {
      const res = await api.listJavaContainerHistory(site.id, 50);
      const entries = res.entries ?? [];
      setHistory(entries);
      return entries;
    } catch {
      return [] as JavaContainerHistoryEntry[];
    }
  }, [site.id]);
  loadHistoryRef.current = loadHistory;

  const handleScan = useCallback(
    async (overrideCtx?: string) => {
      if (offlineCachedMode) return;
      abortRef.current?.abort();
      const ctrl = new AbortController();
      abortRef.current = ctrl;
      setLoading(true);
      setErrorInfo(null);
      try {
        const targetCtx = overrideCtx !== undefined ? overrideCtx : contextFilter;
        const res = await api.inspectJavaContainer(site.id, targetCtx || undefined, ctrl.signal);
        if (ctrl.signal.aborted) return;
        setSnapshot(res);
        setActiveHistoryId('');
        const entries = await loadHistory();
        if (entries.length > 0 && entries[0].response) {
          setActiveHistoryId(entries[0].id);
        }
        onCacheSummaryChange?.();
      } catch (err) {
        if (ctrl.signal.aborted) return;
        setErrorInfo(classifyError(err, locale));
      } finally {
        if (!ctrl.signal.aborted) setLoading(false);
      }
    },
    [contextFilter, loadHistory, locale, offlineCachedMode, onCacheSummaryChange, site.id]
  );
  useEffect(() => {
    let active = true;
    setSnapshot(null);
    setHistory([]);
    setActiveHistoryId('');
    setErrorInfo(null);
    setHistoryLoaded(false);
    void (async () => {
      // Load only local history here. Container traversal must always be an
      // explicit operator action (the Scan button); changing the context
      // dropdown filters the loaded snapshot locally.
      const entries = await loadHistoryRef.current();
      if (!active) return;
      setHistoryLoaded(true);
      const latestWithResp = entries.find((item) => Boolean(item.response));
      if (latestWithResp?.response) {
        setSnapshot(latestWithResp.response);
        setActiveHistoryId(latestWithResp.id);
      }
    })();
    return () => {
      active = false;
      abortRef.current?.abort();
    };
  }, [site.id, offlineCachedMode]);

  const handleSelectHistory = useCallback(
    (entryId: string) => {
      setActiveHistoryId(entryId);
      const found = history.find((item) => item.id === entryId);
      if (found?.response) {
        setSnapshot(found.response);
        setErrorInfo(null);
      }
    },
    [history]
  );

  const handleConfirmRemove = useCallback(async () => {
    if (!removeTarget || offlineCachedMode) return;
    setRemoving(true);
    setErrorInfo(null);
    try {
      const res = await api.removeJavaComponent(site.id, {
        type: removeTarget.type,
        context_path: removeTarget.context_path,
        scope: removeTarget.scope,
        name: removeTarget.name,
        class_name: removeTarget.class_name,
        filter_context_path: contextFilter || undefined,
        force: Boolean(removeTarget.active_endpoint),
      });
      setSnapshot(res);
      if (selectedId === removeTarget.id) setSelectedId('');
      pushToast(
        t('jc.removed_toast', {
          type: removeTarget.type,
          name: removeTarget.name || removeTarget.class_name,
          context: removeTarget.context_path,
        }),
        'success',
        3500
      );
      setRemoveTarget(null);
      const entries = await loadHistory();
      if (entries.length > 0 && entries[0].response) {
        setActiveHistoryId(entries[0].id);
      }
      onCacheSummaryChange?.();
    } catch (err) {
      setErrorInfo(classifyError(err, locale));
      setRemoveTarget(null);
    } finally {
      setRemoving(false);
    }
  }, [
    contextFilter,
    loadHistory,
    locale,
    offlineCachedMode,
    onCacheSummaryChange,
    removeTarget,
    selectedId,
    site.id,
    t,
  ]);

  const handleCopy = useCallback(
    async (text: string) => {
      if (await copyText(text)) {
        pushToast(t('jc.copied'), 'success', 1800);
      } else {
        pushToast(t('jc.copy_failed'), 'error', 2500);
      }
    },
    [t]
  );

  const filteredComponents = useMemo(() => {
    const items = snapshot?.components ?? [];
    const needle = search.trim().toLowerCase();
    return items.filter((comp) => {
      if (typeFilter !== 'all' && comp.type !== typeFilter) return false;
      if (suspiciousOnly && !comp.suspicious) return false;
      if (!needle) return true;
      const hay = [
        comp.name,
        comp.class_name,
        comp.instance_class ?? '',
        comp.context_path,
        comp.scope,
        comp.class_loader ?? '',
        comp.code_source ?? '',
        comp.class_sha256 ?? '',
        ...(comp.url_patterns ?? []),
        ...(comp.servlet_names ?? []),
        ...(comp.interfaces ?? []),
        ...(comp.anomaly_reasons ?? []),
      ]
        .join(' ')
        .toLowerCase();
      return hay.includes(needle);
    });
  }, [search, snapshot, suspiciousOnly, typeFilter]);

  const searchTrimmed = search.trim();

  useEffect(() => {
    setActiveMatchIdx(0);
  }, [contextFilter, searchTrimmed, snapshot, suspiciousOnly, typeFilter]);

  useEffect(() => {
    const vp = tableViewportRef.current;
    if (!vp || !searchTrimmed || filteredComponents.length === 0) {
      setSearchMatches([]);
      return;
    }
    const collect = () => {
      const next = collectDomSearchMatches(
        vp,
        'mark[data-jc-scroll-match="true"]',
        activeMatchIdx,
        (idx) => setActiveMatchIdx(idx),
        (el) => el.getAttribute('data-jc-match-tag') ?? undefined
      );
      setSearchMatches(next);
    };
    const rafId = requestAnimationFrame(collect);
    let ro: ResizeObserver | null = null;
    if (typeof ResizeObserver !== 'undefined') {
      ro = new ResizeObserver(collect);
      ro.observe(vp);
      if (vp.firstElementChild) ro.observe(vp.firstElementChild);
    }
    return () => {
      cancelAnimationFrame(rafId);
      ro?.disconnect();
    };
  }, [activeMatchIdx, filteredComponents, searchTrimmed]);

  const selectedComp = useMemo(() => {
    if (!selectedId) return null;
    return snapshot?.components.find((c) => c.id === selectedId) ?? null;
  }, [selectedId, snapshot]);

  const summary = snapshot?.summary ?? EMPTY_SUMMARY;

  const kpis = useMemo(() => buildJavaContainerKpis(snapshot, summary), [snapshot, summary]);
  const visibleTypePills = useMemo(
    () => buildVisibleComponentTypes(snapshot, typeFilter),
    [snapshot, typeFilter]
  );

  const selfLockoutRisk = removeTarget
    ? componentMatchesEndpointPath(removeTarget, site.endpoint)
    : false;

  const hasFilters = typeFilter !== 'all' || suspiciousOnly || search.trim().length > 0;

  return (
    <div className="flex h-full min-h-0 flex-col overflow-hidden bg-background">
      {/* Header Toolbar */}
      <div className="flex shrink-0 flex-wrap items-center justify-between gap-3 border-b border-border px-4 py-3">
        <div className="flex min-w-0 flex-col gap-1">
          <div className="flex flex-wrap items-center gap-2">
            <h2 className="text-sm font-semibold text-foreground">{t('jc.title')}</h2>
            {snapshot?.server_info && (
              <Badge variant="outline" className="font-mono text-xs">
                {snapshot.server_info}
              </Badge>
            )}
            {snapshot && (
              <Badge variant="secondary" className="text-xs">
                {t('jc.contexts_count', { count: summary.context_count })}
              </Badge>
            )}
            {snapshot && (
              <span className="text-xs text-muted-foreground">
                {t('jc.duration_ms', { ms: snapshot.duration_ms })}
              </span>
            )}
          </div>
          <p className="text-xs text-muted-foreground">{t('jc.subtitle')}</p>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          {snapshot && snapshot.contexts.length > 0 && (
            <NativeSelect
              size="sm"
              aria-label={t('jc.detail_context')}
              data-testid="java-container-context-select"
              value={contextFilter}
              onChange={(e) => {
                const next = e.target.value;
                setContextFilter(next);
                if (!offlineCachedMode) {
                  void handleScan(next);
                }
              }}
            >
              <NativeSelectOption value="">{t('jc.all_contexts')}</NativeSelectOption>
              {snapshot.contexts.map((ctx) => (
                <NativeSelectOption key={ctx.path} value={ctx.path}>
                  {ctx.path}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          )}

          {history.length > 0 && (
            <NativeSelect
              size="sm"
              aria-label={t('jc.history_placeholder')}
              data-testid="java-container-history-select"
              value={activeHistoryId}
              onChange={(e) => handleSelectHistory(e.target.value)}
            >
              {history.map((item) => (
                <NativeSelectOption key={item.id} value={item.id}>
                  {`${item.action === 'remove' ? t('jc.action_remove') : t('jc.action_list')} · ${formatLocalDateTime(item.created_at)} (${item.total_count})`}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          )}

          <Button
            size="sm"
            disabled={loading || offlineCachedMode}
            data-testid="java-container-scan-btn"
            onClick={() => void handleScan()}
          >
            {loading ? (
              <Spinner className="size-3" />
            ) : (
              <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
            )}
            {loading ? t('jc.scanning') : t('jc.scan')}
          </Button>
        </div>
      </div>

      {/* KPI Summary Strip & Filters */}
      <div className="flex shrink-0 flex-col gap-3 border-b border-border bg-muted/30 px-4 py-3">
        <div className="grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-6">
          {kpis.map((kpi) => (
            <button
              key={kpi.key}
              type="button"
              onClick={() => {
                if (kpi.key === 'suspicious') {
                  setSuspiciousOnly((v) => !v);
                } else {
                  setTypeFilter(kpi.key);
                  setSuspiciousOnly(false);
                }
              }}
              className={cn(
                'flex flex-col items-start gap-1 rounded-md border bg-card p-3 text-left transition-colors hover:bg-accent/50',
                kpi.alert ? 'border-status-warn/60' : 'border-border',
                ((kpi.key === 'suspicious' && suspiciousOnly) ||
                  (kpi.key !== 'suspicious' && !suspiciousOnly && typeFilter === kpi.key)) &&
                  'ring-1 ring-primary'
              )}
            >
              <span className="text-xs text-muted-foreground">{t(kpi.labelKey)}</span>
              <span
                className={cn(
                  'font-mono text-lg font-semibold leading-none',
                  kpi.alert ? 'text-status-warn' : 'text-foreground'
                )}
              >
                {kpi.value}
              </span>
            </button>
          ))}
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <div className="flex flex-wrap items-center gap-1">
            {visibleTypePills.map((item) => (
              <Button
                key={item}
                size="sm"
                variant={typeFilter === item ? 'default' : 'outline'}
                data-testid={`java-container-filter-${item}`}
                onClick={() => setTypeFilter(item)}
              >
                {t(`jc.filter_${item}` as I18nKey)}
              </Button>
            ))}
          </div>

          <Button
            size="sm"
            variant={suspiciousOnly ? 'destructive' : 'outline'}
            data-testid="java-container-suspicious-toggle"
            onClick={() => setSuspiciousOnly((v) => !v)}
          >
            <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} data-icon="inline-start" />
            {t('jc.suspicious_only')}
          </Button>

          <div className="relative min-w-48 flex-1">
            <HugeiconsIcon
              icon={Search01Icon}
              strokeWidth={2}
              className="pointer-events-none absolute left-2 top-2 size-4 text-muted-foreground"
            />
            <Input
              size="sm"
              data-testid="java-container-search"
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder={t('jc.search_placeholder')}
              className="pl-8"
            />
          </div>
        </div>
      </div>

      {snapshot && snapshot.contexts.length > 0 && (
        <ScrollArea
          className="max-h-72 shrink-0 border-b border-border bg-card"
          viewportClassName="flex flex-col gap-2 px-4 py-3"
          data-testid="java-container-context-details"
        >
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-xs font-semibold text-foreground">
              {t('jc.context_details_title')}
            </span>
            <span className="text-[11px] text-muted-foreground">
              {t('jc.contexts_count', {
                count: snapshot.contexts.filter(
                  (ctx) => !contextFilter || ctx.path === contextFilter
                ).length,
              })}
            </span>
          </div>
          <div className="grid grid-cols-1 gap-2 lg:grid-cols-2">
            {snapshot.contexts
              .filter((ctx) => !contextFilter || ctx.path === contextFilter)
              .map((ctx) => (
                <div
                  key={ctx.path}
                  className="flex flex-col gap-1 rounded-md border border-border/70 bg-muted/20 p-2"
                >
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-mono text-xs font-semibold text-foreground">
                      {ctx.path}
                    </span>
                    {ctx.state && <Badge variant="outline">{ctx.state}</Badge>}
                    {(ctx.effective_major_version ?? 0) > 0 && (
                      <Badge variant="secondary">
                        {`Servlet ${ctx.effective_major_version}.${ctx.effective_minor_version ?? 0}`}
                      </Badge>
                    )}
                  </div>
                  <div className="grid grid-cols-1 gap-1 text-xs text-muted-foreground sm:grid-cols-2">
                    <span className="break-all">
                      {`${t('jc.ctx_doc_base')}: ${ctx.doc_base || '-'}`}
                    </span>
                    <span className="break-all">
                      {`${t('jc.ctx_display_name')}: ${ctx.display_name || '-'}`}
                    </span>
                  </div>
                  {(ctx.welcome_files?.length ?? 0) > 0 && (
                    <div className="flex flex-wrap items-center gap-1">
                      <span className="text-[11px] text-muted-foreground">
                        {t('jc.ctx_welcome_files')}:
                      </span>
                      {(ctx.welcome_files ?? []).map((name) => (
                        <Badge key={name} variant="outline" className="font-mono text-[11px]">
                          {name}
                        </Badge>
                      ))}
                    </div>
                  )}
                  {ctx.init_params && Object.keys(ctx.init_params).length > 0 && (
                    <details className="rounded border border-border/60 bg-background/60 px-2 py-1">
                      <summary className="cursor-pointer text-[11px] font-medium text-foreground">
                        {`${t('jc.ctx_init_params')} (${Object.keys(ctx.init_params).length})`}
                      </summary>
                      <ScrollArea
                        className="max-h-28"
                        viewportClassName="flex flex-col gap-1 pt-1 pr-4 font-mono text-[11px]"
                      >
                        {Object.entries(ctx.init_params).map(([key, value]) => (
                          <div key={key} className="break-all">
                            <span className="font-semibold text-foreground">{key}</span>
                            <span className="text-muted-foreground"> = </span>
                            <span className="text-foreground">{value}</span>
                          </div>
                        ))}
                      </ScrollArea>
                    </details>
                  )}
                  {ctx.attributes && Object.keys(ctx.attributes).length > 0 && (
                    <details className="rounded border border-border/60 bg-background/60 px-2 py-1">
                      <summary className="cursor-pointer text-[11px] font-medium text-foreground">
                        {`${t('jc.ctx_attributes')} (${Object.keys(ctx.attributes).length})`}
                      </summary>
                      <ScrollArea
                        className="max-h-28"
                        viewportClassName="flex flex-col gap-1 pt-1 pr-4 font-mono text-[11px]"
                      >
                        {Object.entries(ctx.attributes).map(([key, value]) => (
                          <div key={key} className="break-all">
                            <span className="font-semibold text-foreground">{key}</span>
                            <span className="text-muted-foreground"> = </span>
                            <span className="text-foreground">{value}</span>
                          </div>
                        ))}
                      </ScrollArea>
                    </details>
                  )}
                </div>
              ))}
          </div>
        </ScrollArea>
      )}

      {errorInfo && (
        <div className="flex shrink-0 flex-col gap-2 px-4 pt-3">
          <ErrorFeedbackPanel error={errorInfo} compact />
          <div className="flex flex-wrap items-center gap-2">
            {!offlineCachedMode && (
              <Button size="sm" variant="outline" onClick={() => void handleScan()}>
                {t('jc.scan')}
              </Button>
            )}
            {onReconnect && (
              <Button size="sm" variant="outline" disabled={reconnecting} onClick={onReconnect}>
                {t('common.retry')}
              </Button>
            )}
            {onOpenSettings && (
              <Button size="sm" variant="ghost" onClick={onOpenSettings}>
                {t('nav.settings')}
              </Button>
            )}
          </div>
        </div>
      )}

      {/* Main Master-Detail Content */}
      <div className="flex min-h-0 flex-1 overflow-hidden">
        <div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
          {!snapshot && !loading && historyLoaded ? (
            <ScrollArea
              className="min-h-0 flex-1"
              viewportClassName="flex min-h-full items-center justify-center p-6"
              padContent={false}
            >
              <EmptyState
                size="card"
                picture={<DiagnosticsWireframe accent={false} locked={offlineCachedMode} />}
                title={offlineCachedMode ? t('jc.empty_title') : t('jc.manual_scan_title')}
                description={
                  offlineCachedMode ? t('jc.empty_cached_desc') : t('jc.manual_scan_desc')
                }
                actions={
                  offlineCachedMode
                    ? undefined
                    : [
                        {
                          label: t('jc.scan'),
                          onClick: () => void handleScan(),
                          variant: 'primary',
                        },
                      ]
                }
              />
            </ScrollArea>
          ) : snapshot && snapshot.components.length === 0 ? (
            <ScrollArea
              className="min-h-0 flex-1"
              viewportClassName="flex min-h-full items-center justify-center p-6"
              padContent={false}
            >
              <EmptyState
                size="card"
                title={t('jc.empty_title')}
                description={t('jc.no_components_in_snapshot')}
              />
            </ScrollArea>
          ) : filteredComponents.length === 0 && snapshot ? (
            <ScrollArea
              className="min-h-0 flex-1"
              viewportClassName="flex min-h-full items-center justify-center p-6"
              padContent={false}
            >
              <EmptyState
                size="card"
                title={t('jc.filtered_empty')}
                actions={
                  hasFilters
                    ? [
                        {
                          label: t('jc.clear_filters'),
                          onClick: () => {
                            setTypeFilter('all');
                            setSuspiciousOnly(false);
                            setSearch('');
                          },
                          variant: 'secondary',
                        },
                      ]
                    : undefined
                }
              />
            </ScrollArea>
          ) : (
            <ScrollArea
              orientation="both"
              className="min-h-0 flex-1"
              viewportRef={tableViewportRef}
              viewportClassName="pr-4 pb-4"
              viewportProps={{ 'data-testid': 'java-container-table-scroll' }}
              searchMatches={searchMatches}
              groupSelector="tr[data-scroll-group]"
            >
              <Table containerClassName="overflow-visible">
                <TableHeader className="sticky top-0 z-10 bg-background/95 backdrop-blur-xs">
                  <TableRow>
                    <TableHead>{t('jc.col_type')}</TableHead>
                    <TableHead>{t('jc.col_name')}</TableHead>
                    <TableHead>{t('jc.col_mappings')}</TableHead>
                    <TableHead>{t('jc.col_origin')}</TableHead>
                    <TableHead align="end">{t('jc.col_actions')}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {filteredComponents.map((comp) => {
                    const active = selectedId === comp.id;
                    const displayClass = comp.instance_class || comp.class_name;
                    const groupLabel =
                      comp.scope !== 'context' ? comp.scope : comp.context_path || '/';
                    const displayName = comp.name || shortClassName(displayClass);
                    const originMeta = `${shortClassName(comp.class_loader || '')}${
                      comp.code_source ? ` · ${shortCodeSource(comp.code_source)}` : ''
                    }`;
                    return (
                      <TableRow
                        key={comp.id}
                        data-testid={`java-container-row-${comp.type}-${comp.name}`}
                        data-scroll-group={groupLabel}
                        data-scroll-match-context="true"
                        className={cn(
                          'cursor-pointer',
                          active && 'bg-accent/50',
                          comp.suspicious && 'bg-destructive/5'
                        )}
                        onClick={() => setSelectedId(comp.id)}
                      >
                        <TableCell className="whitespace-nowrap align-top">
                          <div className="flex flex-col items-start gap-1">
                            <Badge variant={typeBadgeVariant(comp.type)}>
                              {comp.type}
                              {isOrderedPipelineComponent(comp.type) ? ` #${comp.order}` : ''}
                            </Badge>
                            <span className="font-mono text-xs text-muted-foreground">
                              {renderHighlightedText(groupLabel, searchTrimmed, groupLabel)}
                            </span>
                          </div>
                        </TableCell>
                        <TableCell className="align-top">
                          <div className="flex min-w-0 flex-col gap-1">
                            <div className="flex flex-wrap items-center gap-2">
                              <span className="font-mono text-xs font-semibold text-foreground">
                                {renderHighlightedText(displayName, searchTrimmed, groupLabel)}
                              </span>
                              {comp.is_basic && (
                                <Badge variant="outline">{t('jc.basic_valve')}</Badge>
                              )}
                              {comp.active_endpoint && (
                                <Badge variant="secondary">{t('jc.active_endpoint')}</Badge>
                              )}
                            </div>
                            <span className="break-all font-mono text-xs text-muted-foreground">
                              {renderHighlightedText(displayClass, searchTrimmed, groupLabel)}
                            </span>
                          </div>
                        </TableCell>
                        <TableCell className="align-top">
                          <div className="flex flex-wrap gap-1">
                            {(comp.url_patterns ?? []).map((pat) => (
                              <Badge
                                key={pat}
                                variant="outline"
                                className="max-w-64 font-mono text-xs"
                                title={pat}
                              >
                                <span className="truncate">
                                  {renderHighlightedText(pat, searchTrimmed, groupLabel)}
                                </span>
                              </Badge>
                            ))}
                            {(comp.servlet_names ?? []).map((sn) => {
                              const label = `servlet:${sn}`;
                              return (
                                <Badge
                                  key={sn}
                                  variant="secondary"
                                  className="max-w-64 font-mono text-xs"
                                  title={sn}
                                >
                                  <span className="truncate">
                                    {renderHighlightedText(label, searchTrimmed, groupLabel)}
                                  </span>
                                </Badge>
                              );
                            })}
                            {comp.type === 'listener' &&
                              (comp.interfaces ?? []).slice(0, 2).map((iface) => {
                                const shortIface = shortClassName(iface);
                                return (
                                  <Badge
                                    key={iface}
                                    variant="outline"
                                    className="max-w-64 font-mono text-xs"
                                    title={iface}
                                  >
                                    <span className="truncate">
                                      {renderHighlightedText(shortIface, searchTrimmed, groupLabel)}
                                    </span>
                                  </Badge>
                                );
                              })}
                            {comp.type === 'valve' && (
                              <Badge
                                variant="outline"
                                className="max-w-64 font-mono text-xs"
                                title={`${comp.scope}:${comp.context_path}`}
                              >
                                <span className="truncate">
                                  {renderHighlightedText(
                                    `${comp.scope}:${comp.context_path}`,
                                    searchTrimmed,
                                    groupLabel
                                  )}
                                </span>
                              </Badge>
                            )}
                          </div>
                        </TableCell>
                        <TableCell className="align-top">
                          <div className="flex flex-col items-start gap-1">
                            <div className="flex flex-wrap items-center gap-1">
                              {comp.class_on_disk ? (
                                <Badge variant="outline" className="gap-1 text-xs">
                                  <HugeiconsIcon
                                    icon={CheckmarkCircle02Icon}
                                    strokeWidth={2}
                                    className="size-3 text-status-ok"
                                  />
                                  {t('jc.on_disk')}
                                </Badge>
                              ) : (
                                <Badge variant="destructive" className="gap-1 text-xs">
                                  <HugeiconsIcon
                                    icon={Alert02Icon}
                                    strokeWidth={2}
                                    className="size-3"
                                  />
                                  {t('jc.in_memory')}
                                </Badge>
                              )}
                              {(comp.anomaly_reasons ?? [])
                                .filter((r) => r !== 'no_class_on_disk')
                                .map((reason) => (
                                  <Badge key={reason} variant="destructive" className="text-xs">
                                    {REASON_KEY_MAP[reason] ? t(REASON_KEY_MAP[reason]) : reason}
                                  </Badge>
                                ))}
                            </div>
                            {(comp.class_loader || comp.code_source) && (
                              <span className="max-w-64 truncate font-mono text-xs text-muted-foreground">
                                {renderHighlightedText(originMeta, searchTrimmed, groupLabel)}
                              </span>
                            )}
                          </div>
                        </TableCell>
                        <TableCell
                          align="end"
                          className="whitespace-nowrap align-top"
                          onClick={(e) => e.stopPropagation()}
                        >
                          <div className="flex items-center justify-end gap-1">
                            <Button
                              size="sm"
                              variant="ghost"
                              onClick={() => setSelectedId(comp.id)}
                            >
                              {t('jc.inspect')}
                            </Button>
                            <Button
                              size="sm"
                              variant="outline"
                              disabled={offlineCachedMode || removing || comp.is_basic}
                              title={comp.is_basic ? t('jc.basic_valve_tooltip') : undefined}
                              data-testid={`java-container-remove-${comp.type}-${comp.name}`}
                              onClick={() => setRemoveTarget(comp)}
                            >
                              <HugeiconsIcon
                                icon={Delete02Icon}
                                strokeWidth={2}
                                data-icon="inline-start"
                              />
                              {t('jc.remove')}
                            </Button>
                          </div>
                        </TableCell>
                      </TableRow>
                    );
                  })}
                </TableBody>
              </Table>
            </ScrollArea>
          )}
        </div>

        {/* Component Detail Inspector */}
        {selectedComp && (
          <aside
            className="flex min-h-0 w-80 shrink-0 flex-col overflow-hidden border-l border-border bg-card lg:w-96"
            data-testid="java-container-detail-aside"
          >
            <div className="flex shrink-0 items-center justify-between gap-2 border-b border-border/60 px-4 py-3">
              <div className="flex items-center gap-2">
                <HugeiconsIcon
                  icon={Database01Icon}
                  strokeWidth={2}
                  className="size-4 text-muted-foreground"
                />
                <h3 className="text-sm font-semibold text-foreground">{t('jc.detail_title')}</h3>
              </div>
              <Button
                size="icon-sm"
                variant="ghost"
                aria-label={t('jc.detail_close')}
                onClick={() => setSelectedId('')}
              >
                <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} />
              </Button>
            </div>

            <ScrollArea className="min-h-0 flex-1" viewportClassName="flex flex-col gap-2 p-4">
              <DetailRow
                label={t('jc.detail_class_name')}
                value={selectedComp.class_name || t('jc.detail_none')}
                onCopy={
                  selectedComp.class_name
                    ? () => void handleCopy(selectedComp.class_name)
                    : undefined
                }
                copyLabel={t('jc.copy')}
              />
              {selectedComp.instance_class && (
                <DetailRow
                  label={t('jc.detail_instance_class')}
                  value={selectedComp.instance_class}
                  onCopy={() => void handleCopy(selectedComp.instance_class || '')}
                  copyLabel={t('jc.copy')}
                />
              )}
              <DetailRow label={t('jc.detail_context')} value={selectedComp.context_path} />
              <DetailRow label={t('jc.detail_scope')} value={selectedComp.scope} />
              <DetailRow label={t('jc.detail_order')} value={String(selectedComp.order)} />
              <DetailRow
                label={t('jc.detail_class_on_disk')}
                value={selectedComp.class_on_disk ? t('jc.detail_yes') : t('jc.detail_no')}
              />
              <DetailRow
                label={t('jc.detail_declared')}
                value={selectedComp.declared ? t('jc.detail_yes') : t('jc.detail_no')}
              />
              {selectedComp.listener_kind && (
                <DetailRow
                  label={t('jc.detail_listener_kind')}
                  value={selectedComp.listener_kind}
                />
              )}
              {selectedComp.type === 'servlet' && (
                <DetailRow
                  label={t('jc.detail_load_on_startup')}
                  value={String(selectedComp.load_on_startup)}
                />
              )}
              <DetailRow
                label={t('jc.detail_async')}
                value={selectedComp.async_supported ? t('jc.detail_yes') : t('jc.detail_no')}
              />
              <DetailRow
                label={t('jc.detail_class_loader')}
                value={selectedComp.class_loader || t('jc.detail_none')}
                onCopy={
                  selectedComp.class_loader
                    ? () => void handleCopy(selectedComp.class_loader || '')
                    : undefined
                }
                copyLabel={t('jc.copy')}
              />
              <DetailRow
                label={t('jc.detail_code_source')}
                value={selectedComp.code_source || t('jc.detail_none')}
                onCopy={
                  selectedComp.code_source
                    ? () => void handleCopy(selectedComp.code_source || '')
                    : undefined
                }
                copyLabel={t('jc.copy')}
              />

              {selectedComp.class_sha256 && (
                <DetailRow
                  label={t('jc.detail_class_sha256')}
                  value={selectedComp.class_sha256}
                  onCopy={() => void handleCopy(selectedComp.class_sha256 || '')}
                  copyLabel={t('jc.copy')}
                />
              )}
              {(selectedComp.class_size ?? 0) > 0 && (
                <DetailRow
                  label={t('jc.detail_class_size')}
                  value={`${selectedComp.class_size} B`}
                />
              )}
              {(selectedComp.class_major_version ?? 0) > 0 && (
                <DetailRow
                  label={t('jc.detail_class_major_version')}
                  value={String(selectedComp.class_major_version)}
                />
              )}

              {(selectedComp.url_patterns?.length ?? 0) > 0 && (
                <DetailList
                  label={t('jc.detail_url_patterns')}
                  items={selectedComp.url_patterns ?? []}
                />
              )}
              {(selectedComp.servlet_names?.length ?? 0) > 0 && (
                <DetailList
                  label={t('jc.detail_servlet_names')}
                  items={selectedComp.servlet_names ?? []}
                />
              )}
              {(selectedComp.dispatchers?.length ?? 0) > 0 && (
                <DetailList
                  label={t('jc.detail_dispatchers')}
                  items={selectedComp.dispatchers ?? []}
                />
              )}
              {(selectedComp.interfaces?.length ?? 0) > 0 && (
                <DetailList
                  label={t('jc.detail_interfaces')}
                  items={selectedComp.interfaces ?? []}
                />
              )}

              {(selectedComp.anomaly_reasons?.length ?? 0) > 0 && (
                <div className="flex flex-col gap-1">
                  <span className="text-xs text-muted-foreground">{t('jc.detail_anomalies')}</span>
                  <div className="flex flex-wrap gap-1">
                    {(selectedComp.anomaly_reasons ?? []).map((r) => (
                      <Badge key={r} variant="destructive" className="text-xs">
                        {REASON_KEY_MAP[r] ? t(REASON_KEY_MAP[r]) : r}
                      </Badge>
                    ))}
                  </div>
                </div>
              )}

              {selectedComp.init_params && Object.keys(selectedComp.init_params).length > 0 && (
                <div className="flex flex-col gap-1">
                  <span className="text-xs text-muted-foreground">
                    {t('jc.detail_init_params')}
                  </span>
                  <div className="flex flex-col gap-1 rounded-md border border-border bg-muted/40 p-2 font-mono text-xs">
                    {Object.entries(selectedComp.init_params).map(([k, v]) => (
                      <div key={k} className="break-all">
                        <span className="font-semibold text-foreground">{k}</span>
                        <span className="text-muted-foreground"> = </span>
                        <span className="text-foreground">{v}</span>
                      </div>
                    ))}
                  </div>
                </div>
              )}
            </ScrollArea>
          </aside>
        )}
      </div>

      {/* Removal Confirmation Dialog */}
      <AlertDialog open={Boolean(removeTarget)} onOpenChange={(o) => !o && setRemoveTarget(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('jc.confirm_remove_title')}</AlertDialogTitle>
            <AlertDialogDescription>
              {removeTarget ? t('jc.confirm_remove_desc', { type: removeTarget.type }) : ''}
            </AlertDialogDescription>
          </AlertDialogHeader>

          {removeTarget && (
            <div className="flex flex-col gap-2 rounded-md border border-border bg-muted/40 p-3 font-mono text-xs">
              <div className="break-all">
                {`${removeTarget.type} · ${removeTarget.context_path} (${removeTarget.scope})`}
              </div>
              <div className="break-all font-semibold text-foreground">
                {removeTarget.name || removeTarget.class_name}
              </div>
              <div className="break-all text-muted-foreground">
                {removeTarget.instance_class || removeTarget.class_name}
              </div>
              {selfLockoutRisk && (
                <div className="rounded-md border border-destructive/50 bg-destructive/10 p-2 font-sans text-xs text-destructive">
                  {t('jc.confirm_self_lockout', { path: site.endpoint || '/' })}
                </div>
              )}
            </div>
          )}

          <AlertDialogFooter>
            <AlertDialogCancel disabled={removing}>{t('jc.confirm_cancel')}</AlertDialogCancel>
            <AlertDialogAction
              disabled={removing}
              data-testid="java-container-confirm-remove-btn"
              onClick={(e) => {
                e.preventDefault();
                void handleConfirmRemove();
              }}
            >
              {removing ? t('jc.removing') : t('jc.confirm_action')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}

function DetailRow({
  label,
  value,
  onCopy,
  copyLabel,
}: {
  label: string;
  value: string;
  onCopy?: () => void;
  copyLabel?: string;
}) {
  return (
    <div className="flex flex-col gap-1 border-b border-border/60 pb-2">
      <div className="flex items-center justify-between gap-2">
        <span className="text-xs text-muted-foreground">{label}</span>
        {onCopy && (
          <Button size="icon-sm" variant="ghost" aria-label={copyLabel} onClick={onCopy}>
            <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} className="size-3" />
          </Button>
        )}
      </div>
      <span className="select-text break-all font-mono text-xs text-foreground">{value}</span>
    </div>
  );
}

function DetailList({ label, items }: { label: string; items: string[] }) {
  return (
    <div className="flex flex-col gap-1 border-b border-border/60 pb-2">
      <span className="text-xs text-muted-foreground">{label}</span>
      <div className="flex flex-wrap gap-1">
        {items.map((item) => (
          <Badge
            key={item}
            variant="outline"
            className="h-auto min-h-5 max-w-full py-1 font-mono text-xs whitespace-normal break-all select-text"
          >
            {item}
          </Badge>
        ))}
      </div>
    </div>
  );
}
