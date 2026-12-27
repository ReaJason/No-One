import { useCallback, useEffect, useRef, useState } from 'react';

import { ApiError, api, formatErrorHint } from '@/api';
import type { SysInfoSnapshotData } from '@/components/diagnostics/formatters';
import {
  canRenderSiteTab,
  type GateState,
  type InitialSiteRoute,
} from '@/components/site-workspace/workspaceHelpers';
import type { WorkspaceUiAction } from '@/components/site-workspace/workspaceUiReducer';
import { pushToast } from '@/components/ui/toast';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { syncUpdateStatusFromServer } from '@/lib/appUpdateStore';
import { useI18n } from '@/lib/i18n';
import { buildSiteWindowUrl, postSyncMessage } from '@/lib/windowSync';
import type { FileManagerSubView, Site, SiteCacheSummary, SiteTab, WorkspaceInfo } from '@/types';

interface UseWorkspaceSiteLifecycleOptions {
  siteId: string;
  initialRouteFromUrl: React.RefObject<InitialSiteRoute | null>;
  refreshSitePreferences: () => Promise<unknown>;
  announceLive: (text: string) => void;
  dispatchUi: React.Dispatch<WorkspaceUiAction>;
  tabRef: React.RefObject<SiteTab>;
  filesSubViewRef: React.RefObject<FileManagerSubView>;
  userSwitchedTabRef: React.RefObject<boolean>;
  fileEditorDirtyRef: React.RefObject<{ dirty: boolean; path: string }>;
  setTab: React.Dispatch<React.SetStateAction<SiteTab>>;
  setFilesSubView: React.Dispatch<React.SetStateAction<FileManagerSubView>>;
  replaceSiteHistory: (
    nextTab: SiteTab,
    nextFilesView: FileManagerSubView,
    isCached: boolean
  ) => void;
  switchTab: (next: SiteTab, fromUser?: boolean, nextFilesView?: FileManagerSubView) => void;
  commitSwitchTab: (next: SiteTab, fromUser?: boolean, nextFilesView?: FileManagerSubView) => void;
  gateStateRef: React.RefObject<GateState>;
}

export function useWorkspaceSiteLifecycle({
  siteId,
  initialRouteFromUrl,
  refreshSitePreferences,
  announceLive,
  dispatchUi,
  tabRef,
  filesSubViewRef,
  userSwitchedTabRef,
  fileEditorDirtyRef,
  setTab,
  setFilesSubView,
  replaceSiteHistory,
  switchTab,
  commitSwitchTab,
  gateStateRef,
}: UseWorkspaceSiteLifecycleOptions) {
  const { t } = useI18n();
  const tRef = useRef(t);
  tRef.current = t;

  const [site, setSite] = useState<Site | null>(null);
  const [cacheSummary, setCacheSummary] = useState<SiteCacheSummary | null>(null);
  const [workspace, setWorkspace] = useState<WorkspaceInfo | null>(null);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [loadError, setLoadError] = useState('');
  const [loadErrorRaw, setLoadErrorRaw] = useState<unknown>(null);
  const [latestSnapData, setLatestSnapData] = useState<SysInfoSnapshotData | null>(null);

  const [gateState, setGateState] = useState<GateState>('none');
  const [probeError, setProbeError] = useState<{
    code: string;
    message: string;
    status?: number;
  } | null>(null);
  const [liveRttMs, setLiveRttMs] = useState<number | null>(null);
  const [reportedRuntime, setReportedRuntime] = useState<string>('');
  const [reconnecting, setReconnecting] = useState(false);
  const showReconnectSpinner = useDelayedLoading(reconnecting);

  const probeAbortRef = useRef<AbortController | null>(null);
  const refreshCheckAbortRef = useRef<AbortController | null>(null);
  const initialProbeDoneRef = useRef(false);
  const fetchSeqRef = useRef(0);
  const lastFetchAtRef = useRef(0);
  const deletedRef = useRef(false);
  const siteRef = useRef<Site | null>(null);
  siteRef.current = site;
  const gateFocusRef = useRef<HTMLDivElement | null>(null);
  const prevGateStateRef = useRef<GateState>('none');
  const cacheSummaryTimerRef = useRef<number | null>(null);

  useEffect(() => {
    gateStateRef.current = gateState;
  }, [gateState, gateStateRef]);

  useEffect(() => {
    const prev = prevGateStateRef.current;
    prevGateStateRef.current = gateState;
    if (prev !== gateState && (gateState === 'failed' || gateState === 'probing')) {
      window.requestAnimationFrame(() => {
        gateFocusRef.current?.focus();
      });
    }
  }, [gateState]);

  const runLiveProbe = useCallback(
    async (
      targetSite: Site,
      options: {
        background?: boolean;
        targetTabOnSuccess?: SiteTab;
        targetFilesViewOnSuccess?: FileManagerSubView;
      } = {}
    ) => {
      probeAbortRef.current?.abort();
      const ctrl = new AbortController();
      probeAbortRef.current = ctrl;

      if (options.background) {
        setReconnecting(true);
      } else {
        setGateState('probing');
        gateStateRef.current = 'probing';
        setProbeError(null);
      }

      const started = Date.now();
      try {
        let updatedSite: Site;
        let rtt: number;
        let runtimeReported = '';
        if (!options.background && targetSite.snapshot_count === 0) {
          const res = await api.connectSite(targetSite.id, ctrl.signal);
          if (ctrl.signal.aborted || probeAbortRef.current !== ctrl) return;
          updatedSite = res.site;
          rtt = res.rtt_ms ?? Date.now() - started;
          runtimeReported = res.runtime_reported || '';
        } else {
          const res = await api.checkConnection(targetSite.id, ctrl.signal);
          if (ctrl.signal.aborted || probeAbortRef.current !== ctrl) return;
          updatedSite = res.site;
          rtt = res.rtt_ms ?? Date.now() - started;
          runtimeReported = res.runtime_reported || '';
        }
        const wasCached = gateStateRef.current === 'cached';
        const isBg = Boolean(options.background) || wasCached;
        setSite(updatedSite);
        setLiveRttMs(rtt);
        setReportedRuntime(runtimeReported);
        setProbeError(null);
        dispatchUi({ type: 'SET_INSPECTOR_ERROR', error: '' });
        setGateState('connected');
        gateStateRef.current = 'connected';
        setReconnecting(false);

        if (options.targetTabOnSuccess && !userSwitchedTabRef.current) {
          if (canRenderSiteTab(updatedSite, options.targetTabOnSuccess, false)) {
            switchTab(options.targetTabOnSuccess, false, options.targetFilesViewOnSuccess);
          } else {
            switchTab('diagnostics', false);
          }
        } else if (wasCached || options.background) {
          replaceSiteHistory(tabRef.current, filesSubViewRef.current, false);
        }
        postSyncMessage({ type: 'sites-changed', siteId: targetSite.id });
        announceLive(tRef.current('ws.live_connected', { name: updatedSite.name, rtt }));
        if (isBg) {
          pushToast(
            tRef.current('ws.toast_reconnected', { name: updatedSite.name, rtt }),
            'success'
          );
        }
      } catch (err) {
        if (ctrl.signal.aborted || probeAbortRef.current !== ctrl) return;
        const code = err instanceof ApiError ? err.code : 'connection_failed';
        const rawMessage = err instanceof Error ? err.message : String(err);
        const status = err instanceof ApiError ? err.status : 0;
        const hint = formatErrorHint(err);
        setProbeError({ code, message: rawMessage, status });
        setReconnecting(false);
        announceLive(tRef.current('ws.live_failed', { message: hint }));
        try {
          const latest = await api.getSite(targetSite.id);
          if (probeAbortRef.current === ctrl) {
            setSite(latest.site);
          }
        } catch {
          // keep current site info
        }
        if (probeAbortRef.current === ctrl) {
          postSyncMessage({ type: 'sites-changed', siteId: targetSite.id });
        }
        const isBg = Boolean(options.background) || gateStateRef.current === 'cached';
        if (isBg) {
          dispatchUi({ type: 'SET_INSPECTOR_ERROR', error: hint });
        } else {
          setGateState('failed');
          gateStateRef.current = 'failed';
        }
      }
    },
    [
      announceLive,
      dispatchUi,
      filesSubViewRef,
      gateStateRef,
      replaceSiteHistory,
      switchTab,
      tabRef,
      userSwitchedTabRef,
    ]
  );

  const fetchSite = useCallback(
    async (silent = false) => {
      if (deletedRef.current) return;
      const seq = ++fetchSeqRef.current;
      if (!silent) setRefreshing(true);
      try {
        const [siteRes, wsRes, cacheRes] = await Promise.all([
          api.getSite(siteId),
          api.getWorkspace(),
          api
            .getSiteCacheSummary(siteId)
            .catch(() => ({ summary: null as SiteCacheSummary | null })),
          refreshSitePreferences(),
        ]);
        if (seq !== fetchSeqRef.current) return;
        lastFetchAtRef.current = Date.now();
        const loaded = siteRes.site;
        setSite(loaded);
        setCacheSummary(cacheRes.summary);
        setWorkspace(wsRes);
        void syncUpdateStatusFromServer();
        dispatchUi({ type: 'SET_SITE_DELETED', deleted: false });
        setLoadErrorRaw(null);
        setLoadError('');

        const requestedCachedMode = initialRouteFromUrl.current?.mode === 'cached';
        const shouldRunInitialGate =
          !initialProbeDoneRef.current &&
          !requestedCachedMode &&
          !loaded.archived_at &&
          Boolean(loaded.endpoint) &&
          loaded.credential_bound;

        if (!initialProbeDoneRef.current) {
          initialProbeDoneRef.current = true;
          if (requestedCachedMode) {
            gateStateRef.current = 'cached';
            setGateState('cached');
            const desiredTab = initialRouteFromUrl.current?.tab ?? 'diagnostics';
            const desiredFilesView = initialRouteFromUrl.current?.filesView ?? 'browser';
            if (canRenderSiteTab(loaded, desiredTab, true)) {
              setTab(desiredTab);
              setFilesSubView(desiredFilesView);
            } else {
              setTab('diagnostics');
              setFilesSubView('browser');
            }
            return;
          }
          if (shouldRunInitialGate) {
            const desiredTab = initialRouteFromUrl.current?.tab ?? 'diagnostics';
            const desiredFilesView = initialRouteFromUrl.current?.filesView ?? 'browser';
            void runLiveProbe(loaded, {
              targetTabOnSuccess: desiredTab,
              targetFilesViewOnSuccess: desiredFilesView,
            });
            return;
          }
        }

        if (gateStateRef.current === 'probing') {
          return;
        }
        const isCached = gateStateRef.current === 'cached';
        if (!canRenderSiteTab(loaded, tabRef.current, isCached)) {
          setTab('diagnostics');
          setFilesSubView('browser');
          try {
            window.history.replaceState(
              null,
              '',
              buildSiteWindowUrl(siteId, 'diagnostics', undefined, isCached ? 'cached' : undefined)
            );
          } catch {
            // ignore
          }
        }
      } catch (err) {
        if (seq !== fetchSeqRef.current) return;
        const isNotFound =
          err instanceof ApiError && (err.status === 404 || err.code === 'not_found');
        if (isNotFound) {
          setSite(null);
          setLoadErrorRaw(null);
          setLoadError('');
        } else if (!silent || !siteRef.current) {
          setLoadErrorRaw(err);
          setLoadError(formatErrorHint(err));
        }
      } finally {
        if (seq === fetchSeqRef.current) {
          setLoading(false);
          setRefreshing(false);
        }
      }
    },
    [
      dispatchUi,
      gateStateRef,
      initialRouteFromUrl,
      refreshSitePreferences,
      runLiveProbe,
      setFilesSubView,
      setTab,
      siteId,
      tabRef,
    ]
  );

  const handleSiteMutated = useCallback(async () => {
    await fetchSite(true);
    postSyncMessage({ type: 'sites-changed', siteId });
  }, [fetchSite, siteId]);

  useEffect(() => {
    initialProbeDoneRef.current = false;
    userSwitchedTabRef.current = false;
    setGateState('none');
    gateStateRef.current = 'none';
    setProbeError(null);
    setLiveRttMs(null);
    setReportedRuntime('');
    void fetchSite(false);
    return () => {
      // oxlint-disable-next-line react-hooks/exhaustive-deps
      fetchSeqRef.current++;
      probeAbortRef.current?.abort();
      probeAbortRef.current = null;
      refreshCheckAbortRef.current?.abort();
      refreshCheckAbortRef.current = null;
    };
  }, [fetchSite, gateStateRef, siteId, userSwitchedTabRef]);

  const handleReconnect = useCallback(() => {
    if (site) {
      void runLiveProbe(site, { background: true });
    }
  }, [runLiveProbe, site]);

  const commitEnterCachedMode = useCallback(
    (keepProbingInBackground = false) => {
      if (!keepProbingInBackground) {
        probeAbortRef.current?.abort();
      } else {
        setReconnecting(true);
      }
      refreshCheckAbortRef.current?.abort();
      refreshCheckAbortRef.current = null;
      setRefreshing(false);
      gateStateRef.current = 'cached';
      setGateState('cached');
      announceLive(tRef.current('ws.live_cached'));
      const desiredTab = userSwitchedTabRef.current
        ? tabRef.current
        : (initialRouteFromUrl.current?.tab ?? tabRef.current ?? 'diagnostics');
      const desiredFilesView =
        desiredTab === 'files'
          ? (initialRouteFromUrl.current?.filesView ?? filesSubViewRef.current)
          : 'browser';
      if (canRenderSiteTab(siteRef.current, desiredTab, true)) {
        commitSwitchTab(desiredTab, false, desiredFilesView);
      } else {
        commitSwitchTab('diagnostics', false);
      }
    },
    [
      announceLive,
      commitSwitchTab,
      filesSubViewRef,
      gateStateRef,
      initialRouteFromUrl,
      tabRef,
      userSwitchedTabRef,
    ]
  );

  const handleEnterCachedMode = useCallback(
    (keepProbingInBackground = false) => {
      if (tabRef.current === 'files' && fileEditorDirtyRef.current.dirty) {
        dispatchUi({
          type: 'SET_PENDING_TAB_SWITCH',
          next: { kind: 'cached', keepProbingInBackground },
        });
        return;
      }
      commitEnterCachedMode(keepProbingInBackground);
    },
    [commitEnterCachedMode, dispatchUi, fileEditorDirtyRef, tabRef]
  );

  useEffect(() => {
    return () => {
      if (cacheSummaryTimerRef.current !== null) {
        window.clearTimeout(cacheSummaryTimerRef.current);
        cacheSummaryTimerRef.current = null;
      }
    };
  }, [siteId]);

  const handleRefreshCacheSummary = useCallback(() => {
    if (cacheSummaryTimerRef.current !== null) {
      window.clearTimeout(cacheSummaryTimerRef.current);
    }
    cacheSummaryTimerRef.current = window.setTimeout(() => {
      cacheSummaryTimerRef.current = null;
      void api
        .getSiteCacheSummary(siteId)
        .then((res) => setCacheSummary(res.summary))
        .catch(() => {});
    }, 250);
  }, [siteId]);

  return {
    site,
    setSite,
    siteRef,
    cacheSummary,
    setCacheSummary,
    workspace,
    loading,
    setLoading,
    refreshing,
    setRefreshing,
    loadError,
    setLoadError,
    loadErrorRaw,
    setLoadErrorRaw,
    latestSnapData,
    setLatestSnapData,
    gateState,
    setGateState,
    probeError,
    setProbeError,
    liveRttMs,
    setLiveRttMs,
    reportedRuntime,
    setReportedRuntime,
    reconnecting,
    showReconnectSpinner,
    gateFocusRef,
    probeAbortRef,
    refreshCheckAbortRef,
    fetchSeqRef,
    lastFetchAtRef,
    deletedRef,
    runLiveProbe,
    fetchSite,
    handleSiteMutated,
    handleReconnect,
    commitEnterCachedMode,
    handleEnterCachedMode,
    handleRefreshCacheSummary,
  };
}
