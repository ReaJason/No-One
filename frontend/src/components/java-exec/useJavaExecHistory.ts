import { useCallback, useEffect, useMemo, useRef, useState } from 'react';

import { api, classifyError, formatErrorMessage } from '@/api';
import type { JavaWorkbenchHistoryItem } from '@/components/workbench/JavaWorkbenchShell';
import { usePendingAction } from '@/hooks/usePendingAction';
import type { TranslateFn, useI18n } from '@/lib/i18n';
import { classifyJavaExecSource, mapHistoryEntryToRefill } from '@/lib/java/javaExecHelpers';
import type { JavaExecHistoryEntry } from '@/types';

interface UseJavaExecHistoryParams {
  siteId: string;
  offlineCachedMode: boolean;
  historyOpen: boolean;
  locale: ReturnType<typeof useI18n>['locale'];
  t: TranslateFn;
  onError: (msg: string | null) => void;
}

export function useJavaExecHistory({
  siteId,
  offlineCachedMode,
  historyOpen,
  locale,
  t,
  onError,
}: UseJavaExecHistoryParams) {
  const [historyFilter, setHistoryFilter] = useState<string>('all');
  const [historyEntries, setHistoryEntries] = useState<JavaExecHistoryEntry[]>([]);
  const [selectedHistoryId, setSelectedHistoryId] = useState<string | null>(null);
  const historyLoadAction = usePendingAction();

  const mountedRef = useRef(true);
  const historyRefreshTimerRef = useRef<number | null>(null);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      if (historyRefreshTimerRef.current !== null) {
        window.clearTimeout(historyRefreshTimerRef.current);
        historyRefreshTimerRef.current = null;
      }
    };
  }, [siteId]);

  const loadHistory = useCallback(
    async (filterPanel = historyFilter, modeOverride?: 'all' | 'none') => {
      await historyLoadAction.run(async () => {
        try {
          const res = await api.listJavaExecHistory(siteId, {
            limit: 100,
            panel: filterPanel,
            includeResponse: modeOverride ?? (offlineCachedMode || historyOpen ? 'all' : 'none'),
          });
          if (!mountedRef.current) return;
          setHistoryEntries(res.entries ?? []);
        } catch (err) {
          if (mountedRef.current) {
            onError(formatErrorMessage(classifyError(err, locale), locale));
          }
        }
      });
    },
    [historyFilter, historyLoadAction, historyOpen, locale, offlineCachedMode, onError, siteId]
  );

  const scheduleHistoryRefresh = useCallback(
    (filterPanel = historyFilter) => {
      if (historyRefreshTimerRef.current !== null) {
        window.clearTimeout(historyRefreshTimerRef.current);
      }
      historyRefreshTimerRef.current = window.setTimeout(() => {
        historyRefreshTimerRef.current = null;
        void loadHistory(filterPanel);
      }, 250);
    },
    [historyFilter, loadHistory]
  );

  useEffect(() => {
    void loadHistory(historyFilter);
  }, [historyFilter, loadHistory]);

  const historyItems = useMemo<JavaWorkbenchHistoryItem[]>(
    () =>
      historyEntries.map((entry) => {
        const src = classifyJavaExecSource(entry.source);
        return {
          id: entry.id,
          createdAt: entry.created_at,
          status: entry.status,
          panel: entry.panel,
          action: entry.action,
          sourceLabel: src.label,
          sourceVariant: src.variant,
          summary: entry.target_summary || entry.plugin_id || entry.id,
          pluginId: entry.plugin_id,
          layerId: entry.layer_id,
          runId: entry.run_id,
          hostId: entry.host_id,
          durationMs: entry.duration_ms,
          cacheHit: entry.cache_hit,
          truncated: entry.truncated,
          errorCode: entry.error_code,
          errorMessage: entry.error_message,
          logs: entry.response?.logs,
          request: entry.request,
          response: entry.response,
          canRefill: Boolean(mapHistoryEntryToRefill(entry)),
        };
      }),
    [historyEntries]
  );

  const historyFilters = useMemo(
    () => [
      { value: 'all', label: t('je.history_filter_all') },
      { value: 'snippet', label: t('je.panel_snippet') },
      { value: 'bytecode', label: t('je.panel_bytecode') },
      { value: 'jar', label: t('je.panel_jar') },
      { value: 'jna', label: t('je.panel_jna') },
      { value: 'native', label: t('je.panel_native') },
      { value: 'instrument', label: t('je.history_filter_instrument') },
      { value: 'secrets', label: t('je.history_filter_secrets') },
      { value: 'probe', label: t('je.panel_probe') },
    ],
    [t]
  );

  return {
    historyFilter,
    setHistoryFilter,
    historyEntries,
    historyLoading: historyLoadAction.pending,
    selectedHistoryId,
    setSelectedHistoryId,
    loadHistory,
    scheduleHistoryRefresh,
    historyItems,
    historyFilters,
  };
}
