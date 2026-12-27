import { useCallback, useEffect, useMemo, useRef, useState } from 'react';

import { api, classifyError, type AppError } from '@/api';
import {
  correlateLocal,
  extractSiteEndpointPort,
  type SnapshotMeta,
} from '@/components/proc-net/procNetHelpers';
import {
  computeSnapshotDiff,
  resolveSelectedPidForSnapshot,
} from '@/components/proc-net/procNetState';
import { pushToast } from '@/components/ui/toast';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { useHistoryHydration } from '@/hooks/useHistoryHydration';
import { useI18n } from '@/lib/i18n';
import type {
  PortEntry,
  ProcessEntry,
  ProcNetHistoryEntry,
  ProcNetMode,
  ProcNetResponse,
  Site,
} from '@/types';

interface UseProcNetDataOptions {
  site: Site;
  isArchived: boolean;
  offlineCachedMode: boolean;
  selectedPidRef: React.RefObject<number | null>;
  compareWithPrevious: boolean;
  onSnapshotApplied: (
    nextSelectedPid: number | null,
    resetLinkedFilters: boolean,
    resetUnknownFilter: boolean
  ) => void;
}

export function useProcNetData({
  site,
  isArchived,
  offlineCachedMode,
  selectedPidRef,
  compareWithPrevious,
  onSnapshotApplied,
}: UseProcNetDataOptions) {
  const { t, locale } = useI18n();
  const tRef = useRef(t);
  tRef.current = t;

  const [rawProcesses, setRawProcesses] = useState<ProcessEntry[]>([]);
  const [rawPorts, setRawPorts] = useState<PortEntry[]>([]);
  const [meta, setMeta] = useState<SnapshotMeta | null>(null);
  const [history, setHistory] = useState<ProcNetHistoryEntry[]>([]);
  const [historyLoading, setHistoryLoading] = useState(true);
  const [selectedHistoryId, setSelectedHistoryId] = useState<string>('');
  const [loadingMode, setLoadingMode] = useState<ProcNetMode | null>(null);
  const showSpinner = useDelayedLoading(loadingMode !== null);
  const [errorRaw, setErrorRaw] = useState<unknown>(null);

  const rawProcessesRef = useRef<ProcessEntry[]>(rawProcesses);
  rawProcessesRef.current = rawProcesses;
  const abortRef = useRef<AbortController | null>(null);
  const historySeqRef = useRef(0);
  const viewVersionRef = useRef(0);
  const historyResponsesRef = useRef<Map<string, ProcNetResponse>>(new Map());
  const historyListAbortRef = useRef<AbortController | null>(null);

  const {
    hydrating: historyHydrating,
    showSkeleton: showHistorySkeleton,
    hydrate: hydrateHistory,
    cancel: cancelHistoryHydration,
  } = useHistoryHydration();

  const [historyResponses, setHistoryResponses] = useState<ReadonlyMap<string, ProcNetResponse>>(
    () => new Map()
  );

  const error: AppError | null = useMemo(
    () => (errorRaw ? classifyError(errorRaw, locale) : null),
    [errorRaw, locale]
  );

  const { processes, ports, summary } = useMemo(
    () => correlateLocal(rawProcesses, rawPorts),
    [rawProcesses, rawPorts]
  );

  const cacheHistoryResponse = useCallback((entryId: string, resp: ProcNetResponse) => {
    historyResponsesRef.current.set(entryId, resp);
    setHistoryResponses(new Map(historyResponsesRef.current));
  }, []);

  const applyResolvedHistorySnapshot = useCallback(
    (
      entry: ProcNetHistoryEntry,
      resolvedResponse: ProcNetResponse | undefined,
      resetUnknownFilter: boolean
    ) => {
      const nextProcesses = resolvedResponse?.processes ?? [];
      const { selectedPid: nextSelectedPid, resetLinkedFilters } = resolveSelectedPidForSnapshot(
        selectedPidRef.current,
        rawProcessesRef.current,
        nextProcesses
      );
      onSnapshotApplied(nextSelectedPid, resetLinkedFilters, resetUnknownFilter);
      if (resolvedResponse) {
        setRawProcesses(nextProcesses);
        setRawPorts(resolvedResponse.ports ?? []);
        setMeta({
          os: resolvedResponse.os || entry.os_name || '',
          backend: resolvedResponse.backend || entry.backend || '',
          durationMs: resolvedResponse.duration_ms ?? entry.duration_ms,
          truncated: Boolean(resolvedResponse.truncated),
          warnings: resolvedResponse.warnings ?? [],
        });
        setErrorRaw(null);
      } else {
        setRawProcesses([]);
        setRawPorts([]);
        setMeta(null);
        setErrorRaw(entry.error_message || 'procnet_failed');
      }
    },
    [onSnapshotApplied, selectedPidRef]
  );

  const applyHistoryEntry = useCallback(
    (entry: ProcNetHistoryEntry, resetUnknownFilter = true) => {
      cancelHistoryHydration();
      const applyVersion = ++viewVersionRef.current;
      setSelectedHistoryId(entry.id);
      const cached = historyResponsesRef.current.get(entry.id) ?? entry.response;
      if (cached) {
        if (!historyResponsesRef.current.has(entry.id)) {
          cacheHistoryResponse(entry.id, cached);
        }
        applyResolvedHistorySnapshot(entry, cached, resetUnknownFilter);
        return;
      }
      if (entry.has_response !== false && !entry.error_message) {
        setErrorRaw(null);
        hydrateHistory(
          (signal) => api.listSiteProcNetHistory(site.id, { entryId: entry.id }, signal),
          {
            onSuccess: (res) => {
              if (viewVersionRef.current !== applyVersion) return;
              const fetched = res.entries?.[0];
              if (fetched?.response) {
                cacheHistoryResponse(entry.id, fetched.response);
                applyResolvedHistorySnapshot(fetched, fetched.response, resetUnknownFilter);
              } else {
                applyResolvedHistorySnapshot(fetched ?? entry, undefined, resetUnknownFilter);
              }
            },
            onError: (err) => {
              if (viewVersionRef.current !== applyVersion) return;
              setErrorRaw(err);
            },
          }
        );
        return;
      }
      applyResolvedHistorySnapshot(entry, undefined, resetUnknownFilter);
    },
    [
      applyResolvedHistorySnapshot,
      cacheHistoryResponse,
      cancelHistoryHydration,
      hydrateHistory,
      site.id,
    ]
  );

  const loadHistory = useCallback(
    async (
      selectLatest = false,
      includeResponse: 'latest_pair' | 'none' = 'latest_pair'
    ): Promise<ProcNetHistoryEntry[] | null> => {
      const seq = ++historySeqRef.current;
      historyListAbortRef.current?.abort();
      const ctrl = new AbortController();
      historyListAbortRef.current = ctrl;
      const viewVersionAtStart = viewVersionRef.current;
      try {
        const res = await api.listSiteProcNetHistory(site.id, { includeResponse }, ctrl.signal);
        if (seq !== historySeqRef.current || ctrl.signal.aborted) return null;
        const list = res.entries ?? [];
        let cacheUpdated = false;
        for (const item of list) {
          if (item.response) {
            historyResponsesRef.current.set(item.id, item.response);
            cacheUpdated = true;
          }
        }
        if (cacheUpdated) {
          setHistoryResponses(new Map(historyResponsesRef.current));
        }
        setHistory(list);
        if (selectLatest && list.length > 0 && viewVersionRef.current === viewVersionAtStart) {
          applyHistoryEntry(list[0], false);
        }
        return list;
      } catch {
        return seq === historySeqRef.current && !ctrl.signal.aborted ? [] : null;
      } finally {
        if (historyListAbortRef.current === ctrl) {
          historyListAbortRef.current = null;
        }
        if (seq === historySeqRef.current && !ctrl.signal.aborted) {
          setHistoryLoading(false);
        }
      }
    },
    [applyHistoryEntry, site.id]
  );

  const runCollect = useCallback(
    async (mode: ProcNetMode, silentToast = false) => {
      if (offlineCachedMode) return;
      abortRef.current?.abort();
      cancelHistoryHydration();
      const ctrl = new AbortController();
      abortRef.current = ctrl;
      const collectViewVersion = ++viewVersionRef.current;
      setLoadingMode(mode);
      setErrorRaw(null);
      try {
        const resp = await api.collectSiteProcNet(site.id, { mode }, ctrl.signal);
        if (abortRef.current !== ctrl || ctrl.signal.aborted) return;
        if (mode === 'all' || mode === 'proc') {
          setRawProcesses(resp.processes ?? []);
        }
        if (mode === 'all' || mode === 'net') {
          setRawPorts(resp.ports ?? []);
        }
        setMeta((prev) => ({
          os: resp.os || prev?.os || '',
          backend: resp.backend || prev?.backend || '',
          durationMs: resp.duration_ms,
          truncated: Boolean(resp.truncated),
          warnings: resp.warnings ?? [],
        }));
        void loadHistory(false, mode === 'all' ? 'none' : 'latest_pair').then((list) => {
          if (list?.[0] && viewVersionRef.current === collectViewVersion) {
            if (mode === 'all') {
              cacheHistoryResponse(list[0].id, resp);
            }
            setSelectedHistoryId(list[0].id);
          }
        });
        if (!silentToast) {
          if (mode === 'proc') {
            pushToast(
              tRef.current('procnet.toast_proc_refreshed', {
                procs: resp.processes?.length ?? 0,
                ms: resp.duration_ms,
              }),
              'success'
            );
          } else if (mode === 'net') {
            pushToast(
              tRef.current('procnet.toast_net_refreshed', {
                ports: resp.ports?.length ?? 0,
                ms: resp.duration_ms,
              }),
              'success'
            );
          } else {
            pushToast(
              tRef.current('procnet.toast_refreshed', {
                procs: resp.summary.process_count,
                ports: resp.summary.port_count,
                ms: resp.duration_ms,
              }),
              'success'
            );
          }
        }
      } catch (err) {
        if (abortRef.current !== ctrl || ctrl.signal.aborted) return;
        if (err instanceof DOMException && err.name === 'AbortError') return;
        setErrorRaw(err);
        void loadHistory(false, 'none');
      } finally {
        if (abortRef.current === ctrl) {
          abortRef.current = null;
          setLoadingMode(null);
        }
      }
    },
    [cacheHistoryResponse, cancelHistoryHydration, loadHistory, offlineCachedMode, site.id]
  );

  useEffect(() => {
    let cancelled = false;
    const seqRef = historySeqRef;
    const versionRef = viewVersionRef;
    seqRef.current++;
    versionRef.current++;
    const initialViewVersion = versionRef.current;
    cancelHistoryHydration();
    historyResponsesRef.current.clear();
    setHistoryResponses(new Map());
    setHistory([]);
    setSelectedHistoryId('');
    setHistoryLoading(true);
    if (isArchived && !offlineCachedMode) {
      setHistoryLoading(false);
      return;
    }
    void loadHistory(true, 'latest_pair').then((list) => {
      if (cancelled || list === null) return;
      if (
        !offlineCachedMode &&
        !isArchived &&
        list.length === 0 &&
        versionRef.current === initialViewVersion
      ) {
        void runCollect('all', true);
      }
    });
    return () => {
      cancelled = true;
      seqRef.current++;
      versionRef.current++;
      abortRef.current?.abort();
      historyListAbortRef.current?.abort();
      historyListAbortRef.current = null;
      cancelHistoryHydration();
    };
  }, [cancelHistoryHydration, isArchived, loadHistory, offlineCachedMode, runCollect]);

  const previousHistoryEntry = useMemo(() => {
    if (history.length < 2) return null;
    const currentIdx = selectedHistoryId
      ? history.findIndex((item) => item.id === selectedHistoryId)
      : 0;
    const startIdx = currentIdx >= 0 ? currentIdx + 1 : 1;
    for (let i = startIdx; i < history.length; i++) {
      if (history[i].has_response || history[i].response) return history[i];
    }
    return null;
  }, [history, selectedHistoryId]);

  const previousHistoryResponse = useMemo(() => {
    if (!previousHistoryEntry) return undefined;
    return historyResponses.get(previousHistoryEntry.id) ?? previousHistoryEntry.response;
  }, [historyResponses, previousHistoryEntry]);

  useEffect(() => {
    if (!compareWithPrevious || !previousHistoryEntry || previousHistoryResponse) return;
    const ctrl = new AbortController();
    const targetId = previousHistoryEntry.id;
    void api
      .listSiteProcNetHistory(site.id, { entryId: targetId }, ctrl.signal)
      .then((res) => {
        if (ctrl.signal.aborted) return;
        const fetched = res.entries?.[0];
        if (fetched?.response) {
          cacheHistoryResponse(targetId, fetched.response);
        }
      })
      .catch(() => {
        // non-blocking compare fetch
      });
    return () => ctrl.abort();
  }, [
    cacheHistoryResponse,
    compareWithPrevious,
    previousHistoryEntry,
    previousHistoryResponse,
    site.id,
  ]);

  const effectiveCompareWithPrevious = compareWithPrevious && Boolean(previousHistoryEntry);

  const snapshotDiff = useMemo(() => {
    if (!effectiveCompareWithPrevious || !previousHistoryResponse) return null;
    return computeSnapshotDiff(
      processes,
      ports,
      previousHistoryResponse.processes ?? [],
      previousHistoryResponse.ports ?? []
    );
  }, [effectiveCompareWithPrevious, ports, previousHistoryResponse, processes]);

  const siteEndpointPort = useMemo(() => extractSiteEndpointPort(site.endpoint), [site.endpoint]);

  const unknownPidPortCount = useMemo(
    () => ports.reduce((acc, pt) => (pt.pid <= 0 ? acc + 1 : acc), 0),
    [ports]
  );

  return {
    meta,
    history,
    historyLoading,
    selectedHistoryId,
    loadingMode,
    showSpinner,
    error,
    clearError: useCallback(() => setErrorRaw(null), []),
    historyHydrating,
    showHistorySkeleton,
    processes,
    ports,
    summary,
    previousHistoryEntry,
    effectiveCompareWithPrevious,
    snapshotDiff,
    siteEndpointPort,
    unknownPidPortCount,
    applyHistoryEntry,
    runCollect,
  };
}
