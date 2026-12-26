import React, {
  memo,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { flushSync } from 'react-dom';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  ArrowDown01Icon,
  Cancel01Icon,
  CheckmarkCircle02Icon,
  CodeIcon,
  Database01Icon,
  Delete02Icon,
  RefreshIcon,
  Search01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, classifyError, type AppError } from '@/api';
import {
  ContainerDetailList,
  ContainerDetailRow,
} from '@/components/container/ContainerInspectorShared';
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
import { Checkbox } from '@/components/ui/checkbox';
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { ScrollArea, type ScrollSearchMatch } from '@/components/ui/scroll-area';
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
import { useI18n, type I18nKey, type TranslateFn } from '@/lib/i18n';
import {
  buildJavaContainerSearchMatchSpecs,
  buildJavaContainerTabCounts,
  buildVisibleComponentTypes,
  componentMatchesEndpointPath,
  computeVirtualRowLayout,
  filterIndexedJavaContainerComponents,
  indexJavaContainerComponents,
  isOrderedPipelineComponent,
  javaContainerFilterLabelKey,
  typeBadgeVariant,
  type IndexedJavaContainerComponent,
  type JavaContainerTypeFilter,
} from '@/lib/javaContainerHelpers';
import {
  animateScrollTo,
  clamp,
  prefersReducedMotion,
  type ScrollAnimationHandle,
} from '@/lib/scrollManager';
import { formatLocalDateTime } from '@/lib/time';
import type {
  JavaContainerComponent,
  JavaContainerContextInfo,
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
  onDecompileClassInInspector?: (className: string) => void;
  onInspectObjectInInspector?: (className: string) => void;
}

type TypeFilter = JavaContainerTypeFilter | 'transformer';

function localFilterLabelKey(filter: TypeFilter): I18nKey {
  if (filter === 'transformer') return 'jc.filter_transformer';
  return javaContainerFilterLabelKey(filter);
}

function localTypeBadgeVariant(
  type: JavaContainerComponent['type'] | 'transformer'
): ReturnType<typeof typeBadgeVariant> {
  if ((type as string) === 'transformer') return 'destructive';
  return typeBadgeVariant(type as JavaContainerComponent['type']);
}

function localIsOrderedPipelineComponent(
  type: JavaContainerComponent['type'] | 'transformer'
): boolean {
  if ((type as string) === 'transformer') return false;
  return isOrderedPipelineComponent(type as JavaContainerComponent['type']);
}

const EMPTY_SUMMARY: JavaContainerSummary = {
  context_count: 0,
  total_count: 0,
  servlet_count: 0,
  filter_count: 0,
  listener_count: 0,
  valve_count: 0,
  suspicious_count: 0,
};

const EMPTY_SEARCH_MATCHES: ScrollSearchMatch[] = [];
const ESTIMATED_ROW_HEIGHT = 58;
const VIRTUAL_OVERSCAN = 12;
const TABLE_HEADER_HEIGHT = 40;
const TABLE_BOTTOM_PADDING = 16;
const DEFAULT_VIEWPORT_HEIGHT = 560;
const MAX_SCROLL_SEARCH_MATCHES = 120;
const MATCH_SCROLL_DURATION_MS = 420;
const FLUSH_SCROLL_JUMP_THRESHOLD = ESTIMATED_ROW_HEIGHT * VIRTUAL_OVERSCAN * 0.6;

const REASON_KEY_MAP: Record<string, I18nKey> = {
  no_class_on_disk: 'jc.reason_no_class_on_disk',
  missing_code_source: 'jc.reason_missing_code_source',
  anomalous_class_loader: 'jc.reason_anomalous_class_loader',
  undeclared_runtime_listener: 'jc.reason_undeclared_runtime_listener',
  undeclared_runtime_filter: 'jc.reason_undeclared_runtime_filter',
  bytecode_hook_agent: 'jc.reason_bytecode_hook_agent',
  bytecode_hook_transformer: 'jc.reason_bytecode_hook_transformer',
  wildcard_intercept: 'jc.reason_wildcard_intercept',
};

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
  onDecompileClassInInspector,
  onInspectObjectInInspector,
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
  const [forceConfirmed, setForceConfirmed] = useState(false);
  const [retransformClassesInput, setRetransformClassesInput] = useState('');
  const [removing, setRemoving] = useState(false);
  const [activeMatchIdx, setActiveMatchIdx] = useState(0);

  const [tableViewportEl, setTableViewportEl] = useState<HTMLElement | null>(null);
  const [scrollTop, setScrollTop] = useState(0);
  const [viewportHeight, setViewportHeight] = useState(DEFAULT_VIEWPORT_HEIGHT);
  const [measuredHeights, setMeasuredHeights] = useState<ReadonlyMap<string, number>>(
    () => new Map()
  );

  const abortRef = useRef<AbortController | null>(null);
  const historyFetchAbortRef = useRef<AbortController | null>(null);
  const historyResponsesRef = useRef<Map<string, JavaContainerSnapshotResponse>>(new Map());
  const tableViewportRef = useRef<HTMLElement | null>(null);
  const tbodyRef = useRef<HTMLTableSectionElement | null>(null);
  const measuredHeightsRef = useRef<Map<string, number>>(new Map());
  const committedScrollTopRef = useRef(0);
  const lastViewportWidthRef = useRef(0);
  const matchScrollAnimRef = useRef<ScrollAnimationHandle | null>(null);

  const handleTableViewportRef = useCallback((el: HTMLElement | null) => {
    tableViewportRef.current = el;
    setTableViewportEl(el);
  }, []);

  const loadHistory = useCallback(
    async (includeResponse: 'latest' | 'none', signal?: AbortSignal) => {
      try {
        const res = await api.listJavaContainerHistory(
          site.id,
          { limit: 50, includeResponse },
          signal
        );
        if (signal?.aborted) return [] as JavaContainerHistoryEntry[];
        const entries = res.entries ?? [];
        for (const item of entries) {
          if (item.response) {
            historyResponsesRef.current.set(item.id, item.response);
          }
        }
        setHistory(entries);
        return entries;
      } catch {
        return [] as JavaContainerHistoryEntry[];
      }
    },
    [site.id]
  );

  const loadHistoryRef = useRef(loadHistory);
  loadHistoryRef.current = loadHistory;

  const handleScan = useCallback(
    async (overrideCtx?: string) => {
      if (offlineCachedMode) return;
      abortRef.current?.abort();
      historyFetchAbortRef.current?.abort();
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
        const entries = await loadHistory('none', ctrl.signal);
        if (ctrl.signal.aborted) return;
        if (entries.length > 0 && (entries[0].has_response || Boolean(entries[0].response))) {
          historyResponsesRef.current.set(entries[0].id, res);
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
    const ctrl = new AbortController();
    historyFetchAbortRef.current?.abort();
    historyResponsesRef.current.clear();
    setSnapshot(null);
    setHistory([]);
    setActiveHistoryId('');
    setErrorInfo(null);
    setHistoryLoaded(false);
    void (async () => {
      // Load only local history metadata plus the latest snapshot response here.
      // Container traversal must always remain an explicit operator action.
      const entries = await loadHistoryRef.current('latest', ctrl.signal);
      if (!active || ctrl.signal.aborted) return;
      setHistoryLoaded(true);
      const latestWithResp = entries.find((item) => Boolean(item.response));
      if (latestWithResp?.response) {
        setSnapshot(latestWithResp.response);
        setActiveHistoryId(latestWithResp.id);
      }
    })();
    return () => {
      active = false;
      ctrl.abort();
      abortRef.current?.abort();
      historyFetchAbortRef.current?.abort();
    };
  }, [site.id, offlineCachedMode]);

  const handleSelectHistory = useCallback(
    (entryId: string) => {
      setActiveHistoryId(entryId);
      const found = history.find((item) => item.id === entryId);
      const cached = historyResponsesRef.current.get(entryId) ?? found?.response;
      if (cached) {
        historyFetchAbortRef.current?.abort();
        setSnapshot(cached);
        setErrorInfo(null);
        return;
      }
      if (found && found.has_response === false) {
        return;
      }
      historyFetchAbortRef.current?.abort();
      const ctrl = new AbortController();
      historyFetchAbortRef.current = ctrl;
      void (async () => {
        try {
          const res = await api.listJavaContainerHistory(site.id, { entryId }, ctrl.signal);
          if (ctrl.signal.aborted) return;
          const loaded = res.entries?.[0];
          if (loaded?.response) {
            historyResponsesRef.current.set(entryId, loaded.response);
            setSnapshot(loaded.response);
            setErrorInfo(null);
          }
        } catch (err) {
          if (ctrl.signal.aborted) return;
          setErrorInfo(classifyError(err, locale));
        }
      })();
    },
    [history, locale, site.id]
  );

  const handleConfirmRemove = useCallback(async () => {
    if (!removeTarget || offlineCachedMode || removing) return;
    if (removeTarget.active_endpoint && !forceConfirmed) return;
    setRemoving(true);
    setErrorInfo(null);
    const retransformClasses =
      (removeTarget.type as string) === 'transformer'
        ? retransformClassesInput
            .split(/[\s,]+/)
            .map((item) => item.trim())
            .filter(Boolean)
        : [];
    try {
      const res = await api.removeJavaComponent(site.id, {
        type: removeTarget.type,
        context_path: removeTarget.context_path,
        scope: removeTarget.scope,
        name: removeTarget.name,
        class_name: removeTarget.class_name,
        filter_context_path: contextFilter || undefined,
        ...(retransformClasses.length > 0 ? { retransform_classes: retransformClasses } : {}),
        force: removeTarget.active_endpoint ? forceConfirmed : false,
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
      setForceConfirmed(false);
      setRetransformClassesInput('');
      const entries = await loadHistory('none');
      if (entries.length > 0 && (entries[0].has_response || Boolean(entries[0].response))) {
        historyResponsesRef.current.set(entries[0].id, res);
        setActiveHistoryId(entries[0].id);
      }
      onCacheSummaryChange?.();
    } catch (err) {
      setErrorInfo(classifyError(err, locale));
      setRemoveTarget(null);
      setForceConfirmed(false);
      setRetransformClassesInput('');
    } finally {
      setRemoving(false);
    }
  }, [
    contextFilter,
    forceConfirmed,
    loadHistory,
    locale,
    offlineCachedMode,
    onCacheSummaryChange,
    removeTarget,
    removing,
    retransformClassesInput,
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

  const handleSelectRow = useCallback((id: string) => {
    setSelectedId(id);
  }, []);

  const handleRequestRemove = useCallback((comp: JavaContainerComponent) => {
    setForceConfirmed(false);
    setRetransformClassesInput('');
    setRemoveTarget(comp);
  }, []);

  const indexedComponents = useMemo(
    () => indexJavaContainerComponents(snapshot?.components ?? []),
    [snapshot]
  );

  const componentById = useMemo(() => {
    const map = new Map<string, JavaContainerComponent>();
    for (const item of indexedComponents) {
      map.set(item.comp.id, item.comp);
    }
    return map;
  }, [indexedComponents]);

  const searchTrimmed = search.trim();

  const filteredItems = useMemo(() => {
    const base = filterIndexedJavaContainerComponents(
      indexedComponents,
      typeFilter === 'transformer' ? 'all' : typeFilter,
      suspiciousOnly,
      searchTrimmed
    );
    if (typeFilter === 'transformer') {
      return base.filter((item) => (item.comp.type as string) === 'transformer');
    }
    return base;
  }, [indexedComponents, searchTrimmed, suspiciousOnly, typeFilter]);

  const visibleContexts = useMemo(
    () => (snapshot?.contexts ?? []).filter((ctx) => !contextFilter || ctx.path === contextFilter),
    [contextFilter, snapshot]
  );

  useEffect(() => {
    measuredHeightsRef.current.clear();
    setMeasuredHeights(new Map());
  }, [snapshot]);

  useEffect(() => {
    setActiveMatchIdx(0);
    if (tableViewportRef.current) {
      tableViewportRef.current.scrollTop = 0;
    }
    committedScrollTopRef.current = 0;
    setScrollTop(0);
  }, [contextFilter, searchTrimmed, snapshot, suspiciousOnly, typeFilter]);

  useEffect(() => {
    const el = tableViewportEl;
    if (!el) return;

    const initialH = el.clientHeight;
    const initialW = el.clientWidth;
    if (initialH > 0) {
      setViewportHeight((prev) => (Math.abs(prev - initialH) > 1 ? initialH : prev));
    }
    if (initialW > 0) {
      lastViewportWidthRef.current = initialW;
    }

    let rafId = 0;
    const onScroll = () => {
      const nextTop = el.scrollTop;
      // Commit large jumps (such as scrollbar thumb dragging) synchronously so
      // target rows mount before ScrollArea resolves data-scroll-group labels.
      if (Math.abs(nextTop - committedScrollTopRef.current) > FLUSH_SCROLL_JUMP_THRESHOLD) {
        if (rafId) {
          cancelAnimationFrame(rafId);
          rafId = 0;
        }
        committedScrollTopRef.current = nextTop;
        flushSync(() => {
          setScrollTop(nextTop);
        });
        return;
      }
      if (rafId) return;
      rafId = requestAnimationFrame(() => {
        rafId = 0;
        const latestTop = el.scrollTop;
        committedScrollTopRef.current = latestTop;
        setScrollTop(latestTop);
      });
    };

    el.addEventListener('scroll', onScroll, { passive: true });

    let ro: ResizeObserver | null = null;
    if (typeof ResizeObserver !== 'undefined') {
      ro = new ResizeObserver(() => {
        const nextH = el.clientHeight;
        const nextW = el.clientWidth;
        // Preserve last valid dimensions while KeepAliveTabPanel hides this tab.
        if (nextH > 0) {
          setViewportHeight((prev) => (Math.abs(prev - nextH) > 1 ? nextH : prev));
        }
        if (nextW > 0) {
          if (
            lastViewportWidthRef.current > 0 &&
            Math.abs(nextW - lastViewportWidthRef.current) > 4
          ) {
            measuredHeightsRef.current.clear();
            setMeasuredHeights(new Map());
          }
          lastViewportWidthRef.current = nextW;
        }
      });
      ro.observe(el);
    }

    return () => {
      el.removeEventListener('scroll', onScroll);
      if (rafId) cancelAnimationFrame(rafId);
      ro?.disconnect();
      matchScrollAnimRef.current?.cancel();
      matchScrollAnimRef.current = null;
    };
  }, [tableViewportEl]);

  const virtualLayout = useMemo(
    () =>
      computeVirtualRowLayout({
        count: filteredItems.length,
        getRowHeight: (index) =>
          measuredHeights.get(filteredItems[index].comp.id) ?? ESTIMATED_ROW_HEIGHT,
        scrollTop,
        viewportHeight,
        overscan: VIRTUAL_OVERSCAN,
        headerHeight: TABLE_HEADER_HEIGHT,
      }),
    [filteredItems, measuredHeights, scrollTop, viewportHeight]
  );

  useLayoutEffect(() => {
    const tbody = tbodyRef.current;
    if (!tbody || filteredItems.length === 0) return;
    const rows = tbody.querySelectorAll<HTMLTableRowElement>('tr[data-jc-row-id]');
    let totalDelta = 0;
    for (const rowEl of rows) {
      const id = rowEl.dataset.jcRowId;
      if (!id) continue;
      const h = rowEl.offsetHeight;
      // Ignore zero-height measurements while KeepAliveTabPanel skips layout.
      if (h <= 0) continue;
      const prev = measuredHeightsRef.current.get(id);
      if (prev === undefined || Math.abs(prev - h) > 1) {
        measuredHeightsRef.current.set(id, h);
        totalDelta += Math.abs((prev ?? ESTIMATED_ROW_HEIGHT) - h);
      }
    }
    if (totalDelta > 2) {
      setMeasuredHeights(new Map(measuredHeightsRef.current));
    }
  }, [filteredItems, measuredHeights, virtualLayout.startIndex, virtualLayout.endIndex]);

  const totalScrollHeight = Math.max(
    viewportHeight,
    TABLE_HEADER_HEIGHT + virtualLayout.totalBodyHeight + TABLE_BOTTOM_PADDING
  );

  const searchMatchSpecs = useMemo(
    () =>
      buildJavaContainerSearchMatchSpecs({
        items: filteredItems,
        searchNeedle: searchTrimmed,
        offsets: virtualLayout.offsets,
        totalScrollHeight,
        headerHeight: TABLE_HEADER_HEIGHT,
        maxTicks: MAX_SCROLL_SEARCH_MATCHES,
      }),
    [filteredItems, searchTrimmed, totalScrollHeight, virtualLayout.offsets]
  );

  const searchMatches = useMemo<ScrollSearchMatch[]>(() => {
    if (searchMatchSpecs.length === 0) return EMPTY_SEARCH_MATCHES;
    return searchMatchSpecs.map((spec, idx) => ({
      id: spec.id,
      ratio: spec.ratio,
      before: spec.before,
      match: spec.match,
      after: spec.after,
      cutStart: spec.cutStart,
      cutEnd: spec.cutEnd,
      tag: spec.tag,
      current: idx === activeMatchIdx,
      onSelect: () => {
        const vp = tableViewportRef.current;
        if (vp) {
          const rowTop = virtualLayout.offsets[spec.rowIndex] ?? 0;
          const desiredOffset = vp.clientHeight * 0.35;
          const maxScroll = Math.max(0, vp.scrollHeight - vp.clientHeight);
          const targetTop = clamp(TABLE_HEADER_HEIGHT + rowTop - desiredOffset, 0, maxScroll);
          matchScrollAnimRef.current?.cancel();
          matchScrollAnimRef.current = animateScrollTo(
            () => vp.scrollTop,
            (value) => {
              vp.scrollTop = value;
            },
            targetTop,
            MATCH_SCROLL_DURATION_MS,
            prefersReducedMotion()
          );
        }
        setActiveMatchIdx(idx);
      },
    }));
  }, [activeMatchIdx, searchMatchSpecs, virtualLayout.offsets]);

  const renderedItems = useMemo(
    () => filteredItems.slice(virtualLayout.startIndex, virtualLayout.endIndex),
    [filteredItems, virtualLayout.endIndex, virtualLayout.startIndex]
  );

  const selectedComp = useMemo(
    () => (selectedId ? (componentById.get(selectedId) ?? null) : null),
    [componentById, selectedId]
  );

  const summary = snapshot?.summary ?? EMPTY_SUMMARY;

  const transformerCount = useMemo(() => {
    if (typeof snapshot?.summary?.transformer_count === 'number') {
      return snapshot.summary.transformer_count;
    }
    return (snapshot?.components ?? []).filter((comp) => (comp.type as string) === 'transformer')
      .length;
  }, [snapshot]);

  const baseTabCounts = useMemo(() => buildJavaContainerTabCounts(snapshot), [snapshot]);
  const tabCounts = useMemo(
    () => ({
      ...baseTabCounts,
      byType: {
        ...baseTabCounts.byType,
        transformer: transformerCount,
      } as Record<TypeFilter, number>,
    }),
    [baseTabCounts, transformerCount]
  );

  const visibleTypePills = useMemo<TypeFilter[]>(() => {
    const base = buildVisibleComponentTypes(
      snapshot,
      typeFilter === 'transformer' ? 'all' : typeFilter
    );
    if (transformerCount > 0 || typeFilter === 'transformer') {
      return [...base, 'transformer'];
    }
    return base;
  }, [snapshot, transformerCount, typeFilter]);

  const selfLockoutRisk = removeTarget
    ? componentMatchesEndpointPath(removeTarget, site.endpoint)
    : false;

  const hasFilters = typeFilter !== 'all' || suspiciousOnly || searchTrimmed.length > 0;
  const removeGloballyDisabled = offlineCachedMode || removing;
  const canConfirmRemove = !removing && (!removeTarget?.active_endpoint || forceConfirmed);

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
              <Badge variant="secondary" className="text-xs tabular-nums whitespace-nowrap">
                {t('jc.contexts_count', { count: summary.context_count })}
              </Badge>
            )}
            {snapshot && (
              <span className="text-xs tabular-nums whitespace-nowrap text-muted-foreground">
                {t('jc.duration_ms', { ms: snapshot.duration_ms })}
              </span>
            )}
          </div>
          <p className="max-w-prose text-xs leading-relaxed font-prose text-muted-foreground">
            {t('jc.subtitle')}
          </p>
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

      {/* Filter Tabs & Search */}
      <div className="flex shrink-0 flex-wrap items-center gap-2 border-b border-border bg-muted/30 px-4 py-2">
        <div className="flex flex-wrap items-center gap-1" role="group" aria-label={t('jc.title')}>
          {visibleTypePills.map((item) => {
            const active = typeFilter === item;
            const count = tabCounts.byType[item];
            return (
              <Button
                key={item}
                type="button"
                size="sm"
                variant={active ? 'default' : 'outline'}
                aria-pressed={active}
                data-testid={`java-container-filter-${item}`}
                onClick={() => setTypeFilter(item)}
              >
                <span>{t(localFilterLabelKey(item))}</span>
                {snapshot !== null && (
                  <span
                    data-testid={`java-container-filter-count-${item}`}
                    className={cn(
                      'rounded-xs px-1 font-mono text-2xs leading-4 tabular-nums',
                      active
                        ? 'bg-primary-foreground/15 font-semibold text-primary-foreground'
                        : count > 0
                          ? 'bg-muted font-semibold text-foreground/85'
                          : 'text-muted-foreground/65'
                    )}
                  >
                    {count}
                  </span>
                )}
              </Button>
            );
          })}
        </div>

        <Button
          type="button"
          size="sm"
          variant={suspiciousOnly ? 'destructive' : 'outline'}
          aria-pressed={suspiciousOnly}
          data-testid="java-container-suspicious-toggle"
          className={cn(
            suspiciousOnly
              ? 'border-destructive/40'
              : snapshot !== null &&
                  tabCounts.suspicious > 0 &&
                  'border-status-warn/50 dark:border-status-warn/45'
          )}
          onClick={() => setSuspiciousOnly((v) => !v)}
        >
          <HugeiconsIcon
            icon={Alert02Icon}
            strokeWidth={2}
            data-icon="inline-start"
            className={cn(
              !suspiciousOnly && snapshot !== null && tabCounts.suspicious > 0 && 'text-status-warn'
            )}
          />
          <span>{t('jc.suspicious_only')}</span>
          {snapshot !== null && (
            <span
              data-testid="java-container-suspicious-count"
              className={cn(
                'rounded-xs px-1 font-mono text-2xs leading-4 tabular-nums',
                suspiciousOnly
                  ? 'bg-destructive/15 font-semibold text-destructive'
                  : tabCounts.suspicious > 0
                    ? 'bg-status-warn-subtle font-semibold text-status-warn-fg'
                    : 'text-muted-foreground/65'
              )}
            >
              {tabCounts.suspicious}
            </span>
          )}
        </Button>

        <div className="relative min-w-48 flex-1">
          <HugeiconsIcon
            icon={Search01Icon}
            strokeWidth={2}
            className="pointer-events-none absolute top-1/2 left-2 size-4 -translate-y-1/2 text-muted-foreground"
          />
          <Input
            size="sm"
            data-testid="java-container-search"
            aria-label={t('jc.search_placeholder')}
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            placeholder={t('jc.search_placeholder')}
            className={cn('pl-8', search && 'pr-8')}
          />
          {search && (
            <button
              type="button"
              aria-label={t('jc.clear_search')}
              data-testid="java-container-search-clear"
              onClick={() => setSearch('')}
              className="absolute top-1/2 right-1 inline-flex size-5 -translate-y-1/2 cursor-pointer items-center justify-center rounded-xs text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
            >
              <HugeiconsIcon icon={Cancel01Icon} className="size-3" strokeWidth={2} />
            </button>
          )}
        </div>
      </div>

      {snapshot && snapshot.contexts.length > 0 && (
        <ContextDetailsStrip contexts={visibleContexts} t={t} />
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
          ) : filteredItems.length === 0 && snapshot ? (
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
              viewportRef={handleTableViewportRef}
              viewportClassName="pr-4 pb-4"
              viewportProps={{ 'data-testid': 'java-container-table-scroll' }}
              searchMatches={searchMatches}
              groupSelector="tr[data-scroll-group]"
            >
              <Table className="min-w-[760px] table-fixed" containerClassName="overflow-visible">
                <colgroup>
                  <col style={{ width: '168px' }} />
                  <col style={{ width: 'calc((100% - 424px) * 0.42)' }} />
                  <col style={{ width: 'calc((100% - 424px) * 0.28)' }} />
                  <col style={{ width: 'calc((100% - 424px) * 0.30)' }} />
                  <col style={{ width: '256px' }} />
                </colgroup>
                <TableHeader className="sticky top-0 z-10 bg-background/95 backdrop-blur-xs">
                  <TableRow>
                    <TableHead>{t('jc.col_type')}</TableHead>
                    <TableHead>{t('jc.col_name')}</TableHead>
                    <TableHead>{t('jc.col_mappings')}</TableHead>
                    <TableHead>{t('jc.col_origin')}</TableHead>
                    <TableHead align="end">{t('jc.col_actions')}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody ref={tbodyRef}>
                  {virtualLayout.topSpacerHeight > 0 && (
                    <tr aria-hidden="true" style={{ height: `${virtualLayout.topSpacerHeight}px` }}>
                      <td colSpan={5} className="border-0 p-0" />
                    </tr>
                  )}
                  {renderedItems.map((item) => (
                    <JavaContainerTableRow
                      key={item.comp.id}
                      item={item}
                      active={selectedId === item.comp.id}
                      searchNeedle={searchTrimmed}
                      removeDisabled={removeGloballyDisabled || item.comp.is_basic}
                      t={t}
                      onSelect={handleSelectRow}
                      onRequestRemove={handleRequestRemove}
                      onDecompileClass={onDecompileClassInInspector}
                      onInspectObject={onInspectObjectInInspector}
                    />
                  ))}
                  {virtualLayout.bottomSpacerHeight > 0 && (
                    <tr
                      aria-hidden="true"
                      style={{ height: `${virtualLayout.bottomSpacerHeight}px` }}
                    >
                      <td colSpan={5} className="border-0 p-0" />
                    </tr>
                  )}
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
              {(selectedComp.instance_class || selectedComp.class_name) &&
                (onDecompileClassInInspector || onInspectObjectInInspector) && (
                  <div className="flex flex-wrap items-center gap-2 pb-1">
                    {onDecompileClassInInspector && (
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        data-testid="java-container-detail-decompile-btn"
                        onClick={() =>
                          onDecompileClassInInspector(
                            selectedComp.instance_class || selectedComp.class_name
                          )
                        }
                      >
                        <HugeiconsIcon icon={CodeIcon} strokeWidth={2} data-icon="inline-start" />
                        <span>{t('jc.decompile_class_btn')}</span>
                      </Button>
                    )}
                    {onInspectObjectInInspector && (
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        data-testid="java-container-detail-inspect-obj-btn"
                        onClick={() =>
                          onInspectObjectInInspector(
                            selectedComp.instance_class || selectedComp.class_name
                          )
                        }
                      >
                        <HugeiconsIcon
                          icon={Search01Icon}
                          strokeWidth={2}
                          data-icon="inline-start"
                        />
                        <span>{t('jc.inspect_object_btn')}</span>
                      </Button>
                    )}
                  </div>
                )}
              <ContainerDetailRow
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
                <ContainerDetailRow
                  label={t('jc.detail_instance_class')}
                  value={selectedComp.instance_class}
                  onCopy={() => void handleCopy(selectedComp.instance_class || '')}
                  copyLabel={t('jc.copy')}
                />
              )}
              <ContainerDetailRow
                label={t('jc.detail_context')}
                value={selectedComp.context_path}
              />
              <ContainerDetailRow label={t('jc.detail_scope')} value={selectedComp.scope} />
              <ContainerDetailRow label={t('jc.detail_order')} value={String(selectedComp.order)} />
              <ContainerDetailRow
                label={t('jc.detail_class_on_disk')}
                value={selectedComp.class_on_disk ? t('jc.detail_yes') : t('jc.detail_no')}
              />
              <ContainerDetailRow
                label={t('jc.detail_declared')}
                value={selectedComp.declared ? t('jc.detail_yes') : t('jc.detail_no')}
              />
              {selectedComp.listener_kind && (
                <ContainerDetailRow
                  label={t('jc.detail_listener_kind')}
                  value={selectedComp.listener_kind}
                />
              )}
              {selectedComp.type === 'servlet' && (
                <ContainerDetailRow
                  label={t('jc.detail_load_on_startup')}
                  value={String(selectedComp.load_on_startup)}
                />
              )}
              <ContainerDetailRow
                label={t('jc.detail_async')}
                value={selectedComp.async_supported ? t('jc.detail_yes') : t('jc.detail_no')}
              />
              <ContainerDetailRow
                label={t('jc.detail_class_loader')}
                value={selectedComp.class_loader || t('jc.detail_none')}
                onCopy={
                  selectedComp.class_loader
                    ? () => void handleCopy(selectedComp.class_loader || '')
                    : undefined
                }
                copyLabel={t('jc.copy')}
              />
              <ContainerDetailRow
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
                <ContainerDetailRow
                  label={t('jc.detail_class_sha256')}
                  value={selectedComp.class_sha256}
                  onCopy={() => void handleCopy(selectedComp.class_sha256 || '')}
                  copyLabel={t('jc.copy')}
                />
              )}
              {(selectedComp.class_size ?? 0) > 0 && (
                <ContainerDetailRow
                  label={t('jc.detail_class_size')}
                  value={`${selectedComp.class_size} B`}
                />
              )}
              {(selectedComp.class_major_version ?? 0) > 0 && (
                <ContainerDetailRow
                  label={t('jc.detail_class_major_version')}
                  value={String(selectedComp.class_major_version)}
                />
              )}

              {(selectedComp.url_patterns?.length ?? 0) > 0 && (
                <ContainerDetailList
                  label={t('jc.detail_url_patterns')}
                  items={selectedComp.url_patterns ?? []}
                />
              )}
              {(selectedComp.servlet_names?.length ?? 0) > 0 && (
                <ContainerDetailList
                  label={t('jc.detail_servlet_names')}
                  items={selectedComp.servlet_names ?? []}
                />
              )}
              {(selectedComp.dispatchers?.length ?? 0) > 0 && (
                <ContainerDetailList
                  label={t('jc.detail_dispatchers')}
                  items={selectedComp.dispatchers ?? []}
                />
              )}
              {(selectedComp.interfaces?.length ?? 0) > 0 && (
                <ContainerDetailList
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
      <AlertDialog
        open={Boolean(removeTarget)}
        onOpenChange={(open) => {
          if (!open) {
            setRemoveTarget(null);
            setForceConfirmed(false);
            setRetransformClassesInput('');
          }
        }}
      >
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
              {(removeTarget.type as string) === 'transformer' && (
                <div className="flex flex-col gap-1 pt-1 font-sans">
                  <label
                    htmlFor="jc-retransform-classes"
                    className="text-xs font-medium text-foreground"
                  >
                    {t('jc.retransform_classes_label')}
                  </label>
                  <Input
                    id="jc-retransform-classes"
                    value={retransformClassesInput}
                    onChange={(e) => setRetransformClassesInput(e.target.value)}
                    placeholder={t('jc.retransform_classes_ph')}
                    disabled={removing}
                    className="font-mono text-xs"
                    data-testid="java-container-retransform-classes"
                  />
                  <span className="text-2xs text-muted-foreground">
                    {t('jc.retransform_classes_hint')}
                  </span>
                </div>
              )}
              {selfLockoutRisk && (
                <div className="rounded-md border border-status-danger-border bg-status-danger-subtle p-2 font-sans text-xs text-status-danger-fg">
                  {t('jc.confirm_self_lockout', { path: site.endpoint || '/' })}
                </div>
              )}
              {removeTarget.active_endpoint && (
                <div className="flex flex-col gap-2 rounded-md border border-status-danger-border bg-status-danger-subtle p-2 font-sans text-xs text-status-danger-fg">
                  <div>{t('jc.confirm_force_hint')}</div>
                  <label className="flex cursor-pointer items-start gap-2">
                    <Checkbox
                      checked={forceConfirmed}
                      onCheckedChange={(checked) => setForceConfirmed(checked)}
                      disabled={removing}
                      data-testid="java-container-confirm-force"
                    />
                    <span>{t('jc.confirm_force_checkbox')}</span>
                  </label>
                </div>
              )}
            </div>
          )}

          <AlertDialogFooter>
            <AlertDialogCancel disabled={removing}>{t('jc.confirm_cancel')}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={!canConfirmRemove}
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

const LazyContextMapDetails = memo(function LazyContextMapDetails({
  title,
  entries,
}: {
  title: string;
  entries: ReadonlyArray<[string, string]>;
}) {
  const [open, setOpen] = useState(false);
  if (entries.length === 0) return null;
  return (
    <Collapsible
      open={open}
      onOpenChange={setOpen}
      className="rounded-sm border border-border/60 bg-background/60 px-2 py-1"
    >
      <CollapsibleTrigger className="flex w-full items-center justify-between gap-2 text-start text-2xs font-medium text-foreground">
        <span>{`${title} (${entries.length})`}</span>
        <HugeiconsIcon
          icon={ArrowDown01Icon}
          size={12}
          strokeWidth={2}
          className={cn(
            'shrink-0 text-muted-foreground transition-transform duration-150',
            open && 'rotate-180'
          )}
        />
      </CollapsibleTrigger>
      <CollapsibleContent>
        {open && (
          <ScrollArea
            className="max-h-28"
            viewportClassName="flex flex-col gap-1 pt-1 pr-4 font-mono text-2xs"
          >
            {entries.map(([key, value]) => (
              <div key={key} className="break-all">
                <span className="font-semibold text-foreground">{key}</span>
                <span className="text-muted-foreground"> = </span>
                <span className="text-foreground">{value}</span>
              </div>
            ))}
          </ScrollArea>
        )}
      </CollapsibleContent>
    </Collapsible>
  );
});

const ContextDetailsStrip = memo(function ContextDetailsStrip({
  contexts,
  t,
}: {
  contexts: ReadonlyArray<JavaContainerContextInfo>;
  t: TranslateFn;
}) {
  const [open, setOpen] = useState(false);
  return (
    <Collapsible
      open={open}
      onOpenChange={setOpen}
      className="shrink-0 border-b border-border bg-card"
      data-testid="java-container-context-details"
    >
      <CollapsibleTrigger
        data-testid="java-container-context-details-toggle"
        className="flex w-full items-center justify-between gap-2 px-4 py-2 text-start transition-colors hover:bg-muted/30"
      >
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-xs font-semibold text-foreground">
            {t('jc.context_details_title')}
          </span>
          <span className="text-2xs text-muted-foreground">
            {t('jc.contexts_count', { count: contexts.length })}
          </span>
          {!open &&
            contexts.slice(0, 4).map((ctx) => (
              <Badge key={ctx.path} variant="outline" className="font-mono text-3xs">
                {ctx.path}
              </Badge>
            ))}
          {!open && contexts.length > 4 && (
            <Badge variant="secondary" className="font-mono text-3xs">
              +{contexts.length - 4}
            </Badge>
          )}
        </div>
        <HugeiconsIcon
          icon={ArrowDown01Icon}
          strokeWidth={2}
          className={cn(
            'size-4',
            'shrink-0 text-muted-foreground transition-transform duration-150',
            open && 'rotate-180'
          )}
        />
      </CollapsibleTrigger>
      <CollapsibleContent>
        <ScrollArea
          className="max-h-72 border-t border-border/50"
          viewportClassName="flex flex-col gap-2 px-4 py-3"
        >
          <div className="grid grid-cols-1 gap-2 lg:grid-cols-2">
            {contexts.map((ctx) => {
              const initEntries = ctx.init_params ? Object.entries(ctx.init_params) : [];
              const attrEntries = ctx.attributes ? Object.entries(ctx.attributes) : [];
              return (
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
                      <span className="text-2xs text-muted-foreground">
                        {t('jc.ctx_welcome_files')}:
                      </span>
                      {(ctx.welcome_files ?? []).map((name) => (
                        <Badge key={name} variant="outline" className="font-mono text-2xs">
                          {name}
                        </Badge>
                      ))}
                    </div>
                  )}
                  <LazyContextMapDetails title={t('jc.ctx_init_params')} entries={initEntries} />
                  <LazyContextMapDetails title={t('jc.ctx_attributes')} entries={attrEntries} />
                </div>
              );
            })}
          </div>
        </ScrollArea>
      </CollapsibleContent>
    </Collapsible>
  );
});

const JavaContainerTableRow = memo(function JavaContainerTableRow({
  item,
  active,
  searchNeedle,
  removeDisabled,
  t,
  onSelect,
  onRequestRemove,
  onDecompileClass,
  onInspectObject,
}: {
  item: IndexedJavaContainerComponent;
  active: boolean;
  searchNeedle: string;
  removeDisabled: boolean;
  t: TranslateFn;
  onSelect: (id: string) => void;
  onRequestRemove: (comp: JavaContainerComponent) => void;
  onDecompileClass?: (className: string) => void;
  onInspectObject?: (className: string) => void;
}) {
  const {
    comp,
    displayClass,
    groupLabel,
    displayName,
    originMeta,
    shortListenerInterfaces,
    valveScopeLabel,
    visibleAnomalies,
  } = item;
  const targetClassName = comp.instance_class || comp.class_name;

  return (
    <TableRow
      data-jc-row-id={comp.id}
      data-testid={`java-container-row-${comp.type}-${comp.name}`}
      data-scroll-group={groupLabel}
      data-scroll-match-context="true"
      className={cn(
        'cursor-pointer',
        active && 'bg-accent/50',
        comp.suspicious && 'bg-destructive/5'
      )}
      onClick={() => onSelect(comp.id)}
    >
      <TableCell className="align-top">
        <div className="flex min-w-0 flex-col items-start gap-1">
          <Badge variant={localTypeBadgeVariant(comp.type)}>
            {comp.type}
            {localIsOrderedPipelineComponent(comp.type) ? ` #${comp.order}` : ''}
          </Badge>
          <span
            className="max-w-full truncate font-mono text-xs text-muted-foreground"
            title={groupLabel}
          >
            {renderHighlightedText(groupLabel, searchNeedle, groupLabel)}
          </span>
        </div>
      </TableCell>
      <TableCell className="align-top">
        <div className="flex min-w-0 flex-col gap-1">
          <div className="flex flex-wrap items-center gap-2">
            <span className="break-all font-mono text-xs font-semibold text-foreground">
              {renderHighlightedText(displayName, searchNeedle, groupLabel)}
            </span>
            {comp.is_basic && <Badge variant="outline">{t('jc.basic_valve')}</Badge>}
            {comp.active_endpoint && <Badge variant="secondary">{t('jc.active_endpoint')}</Badge>}
          </div>
          <span className="break-all font-mono text-xs text-muted-foreground">
            {renderHighlightedText(displayClass, searchNeedle, groupLabel)}
          </span>
        </div>
      </TableCell>
      <TableCell className="align-top">
        <div className="flex min-w-0 flex-wrap gap-1">
          {(comp.url_patterns ?? []).map((pat) => (
            <Badge key={pat} variant="outline" className="max-w-full font-mono text-xs" title={pat}>
              <span className="truncate">
                {renderHighlightedText(pat, searchNeedle, groupLabel)}
              </span>
            </Badge>
          ))}
          {(comp.servlet_names ?? []).map((sn) => {
            const label = `servlet:${sn}`;
            return (
              <Badge
                key={sn}
                variant="secondary"
                className="max-w-full font-mono text-xs"
                title={sn}
              >
                <span className="truncate">
                  {renderHighlightedText(label, searchNeedle, groupLabel)}
                </span>
              </Badge>
            );
          })}
          {shortListenerInterfaces.map((chip) => (
            <Badge
              key={chip.full}
              variant="outline"
              className="max-w-full font-mono text-xs"
              title={chip.full}
            >
              <span className="truncate">
                {renderHighlightedText(chip.short, searchNeedle, groupLabel)}
              </span>
            </Badge>
          ))}
          {valveScopeLabel && (
            <Badge
              variant="outline"
              className="max-w-full font-mono text-xs"
              title={valveScopeLabel}
            >
              <span className="truncate">
                {renderHighlightedText(valveScopeLabel, searchNeedle, groupLabel)}
              </span>
            </Badge>
          )}
        </div>
      </TableCell>
      <TableCell className="align-top">
        <div className="flex min-w-0 flex-col items-start gap-1">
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
                <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="size-3" />
                {t('jc.in_memory')}
              </Badge>
            )}
            {visibleAnomalies.map((reason) => (
              <Badge key={reason} variant="destructive" className="text-xs">
                {REASON_KEY_MAP[reason] ? t(REASON_KEY_MAP[reason]) : reason}
              </Badge>
            ))}
          </div>
          {originMeta && (
            <span
              className="max-w-full truncate font-mono text-xs text-muted-foreground"
              title={originMeta}
            >
              {renderHighlightedText(originMeta, searchNeedle, groupLabel)}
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
          {targetClassName && onDecompileClass && (
            <Button
              size="xs"
              variant="ghost"
              title={t('jc.decompile_class_btn')}
              aria-label={t('jc.decompile_class_btn')}
              data-testid={`java-container-decompile-${comp.type}-${comp.name}`}
              onClick={() => onDecompileClass(targetClassName)}
            >
              <HugeiconsIcon icon={CodeIcon} strokeWidth={2} data-icon="inline-start" />
              <span>{t('jc.decompile_class_short')}</span>
            </Button>
          )}
          {targetClassName && onInspectObject && (
            <Button
              size="xs"
              variant="ghost"
              title={t('jc.inspect_object_btn')}
              aria-label={t('jc.inspect_object_btn')}
              data-testid={`java-container-inspect-obj-${comp.type}-${comp.name}`}
              onClick={() => onInspectObject(targetClassName)}
            >
              <HugeiconsIcon icon={Search01Icon} strokeWidth={2} data-icon="inline-start" />
              <span>{t('jc.inspect_object_short')}</span>
            </Button>
          )}
          <Button size="xs" variant="ghost" onClick={() => onSelect(comp.id)}>
            {t('jc.inspect')}
          </Button>
          {!comp.is_basic && (
            <Button
              size="xs"
              variant="outline"
              disabled={removeDisabled}
              data-testid={`java-container-remove-${comp.type}-${comp.name}`}
              onClick={() => onRequestRemove(comp)}
            >
              <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} data-icon="inline-start" />
              {t('jc.remove')}
            </Button>
          )}
        </div>
      </TableCell>
    </TableRow>
  );
});
