import { useEffect, useRef } from 'react';

import { api } from '@/api';
import type { SysInfoSnapshotData } from '@/components/diagnostics/formatters';
import { warmWorkspaceViews, type GateState } from '@/components/site-workspace/workspaceHelpers';
import type { WorkspaceUiAction } from '@/components/site-workspace/workspaceUiReducer';
import { pushNotification } from '@/components/ui/notifications';
import { syncUpdateStatusFromServer } from '@/lib/appUpdateStore';
import { useI18n } from '@/lib/i18n';
import { postSyncMessage, subscribeSyncMessages } from '@/lib/windowSync';
import type { FileManagerSubView, Site, SiteCacheSummary, SiteTab } from '@/types';

interface UseWorkspaceWindowSyncOptions {
  siteId: string;
  site: Site | null;
  tab: SiteTab;
  gateState: GateState;
  latestSnapData: SysInfoSnapshotData | null;
  deletedRef: React.RefObject<boolean>;
  fetchSeqRef: React.RefObject<number>;
  lastFetchAtRef: React.RefObject<number>;
  probeAbortRef: React.RefObject<AbortController | null>;
  refreshCheckAbortRef: React.RefObject<AbortController | null>;
  gateStateRef: React.RefObject<GateState>;
  setRefreshing: React.Dispatch<React.SetStateAction<boolean>>;
  setSite: React.Dispatch<React.SetStateAction<Site | null>>;
  setLoadErrorRaw: React.Dispatch<React.SetStateAction<unknown>>;
  setLoadError: React.Dispatch<React.SetStateAction<string>>;
  setGateState: React.Dispatch<React.SetStateAction<GateState>>;
  setCacheSummary: React.Dispatch<React.SetStateAction<SiteCacheSummary | null>>;
  setLatestSnapData: React.Dispatch<React.SetStateAction<SysInfoSnapshotData | null>>;
  dispatchUi: React.Dispatch<WorkspaceUiAction>;
  fetchSite: (silent?: boolean) => Promise<void>;
  openTransfersView: () => void;
  switchTab: (next: SiteTab, fromUser?: boolean, nextFilesView?: FileManagerSubView) => void;
}

export function useWorkspaceWindowSync({
  siteId,
  site,
  tab,
  gateState,
  latestSnapData,
  deletedRef,
  fetchSeqRef,
  lastFetchAtRef,
  probeAbortRef,
  refreshCheckAbortRef,
  gateStateRef,
  setRefreshing,
  setSite,
  setLoadErrorRaw,
  setLoadError,
  setGateState,
  setCacheSummary,
  setLatestSnapData,
  dispatchUi,
  fetchSite,
  openTransfersView,
  switchTab,
}: UseWorkspaceWindowSyncOptions) {
  const { t } = useI18n();
  const tRef = useRef(t);
  tRef.current = t;

  useEffect(() => {
    postSyncMessage({ type: 'site-window-hello', siteId });

    const unsub = subscribeSyncMessages((msg) => {
      if (msg.type === 'site-deleted' && msg.siteId === siteId) {
        deletedRef.current = true;
        fetchSeqRef.current++;
        probeAbortRef.current?.abort();
        probeAbortRef.current = null;
        refreshCheckAbortRef.current?.abort();
        refreshCheckAbortRef.current = null;
        setRefreshing(false);
        setSite(null);
        dispatchUi({ type: 'SET_SITE_DELETED', deleted: true });
        setLoadErrorRaw(null);
        setLoadError(tRef.current('ws.site_deleted_error'));
        pushNotification({
          id: `site-deleted-${siteId}`,
          title: tRef.current('ws.notif_site_deleted_title'),
          body: tRef.current('ws.site_deleted_error'),
          tone: 'warning',
          requiresDecision: false,
        });
        try {
          window.close();
        } catch {
          // ignore if browser blocks programmatic close
        }
      } else if (msg.type === 'sites-changed' && (!msg.siteId || msg.siteId === siteId)) {
        if (!deletedRef.current) {
          fetchSite(true).catch(() => {});
        }
      } else if (msg.type === 'app-update-changed') {
        void syncUpdateStatusFromServer();
      } else if (msg.type === 'site-window-query') {
        postSyncMessage({ type: 'site-window-hello', siteId });
      } else if (msg.type === 'site-window-ping') {
        postSyncMessage({ type: 'site-window-pong', siteId, nonce: msg.nonce });
      }
    });

    const onNavigateTab = (ev: Event) => {
      const detail = (
        ev as CustomEvent<{
          tab?: SiteTab | 'transfers';
          view?: FileManagerSubView;
          mode?: 'cached';
        }>
      ).detail;
      if (detail?.mode === 'cached') {
        probeAbortRef.current?.abort();
        refreshCheckAbortRef.current?.abort();
        refreshCheckAbortRef.current = null;
        setRefreshing(false);
        gateStateRef.current = 'cached';
        setGateState('cached');
      }
      if (detail?.tab === 'transfers') {
        openTransfersView();
      } else if (detail?.tab === 'files') {
        switchTab('files', true, detail.view === 'transfers' ? 'transfers' : 'browser');
      } else if (
        detail?.tab === 'diagnostics' ||
        detail?.tab === 'terminal' ||
        detail?.tab === 'portscan' ||
        detail?.tab === 'procnet' ||
        detail?.tab === 'http_repeater' ||
        detail?.tab === 'container' ||
        detail?.tab === 'dotnet_exec' ||
        detail?.tab === 'java_exec' ||
        detail?.tab === 'java_inspector' ||
        detail?.tab === 'plugins' ||
        detail?.tab === 'database' ||
        detail?.tab === 'recon'
      ) {
        switchTab(detail.tab);
      }
    };

    const onFocus = () => {
      if (deletedRef.current) return;
      if (Date.now() - lastFetchAtRef.current < 3000) return;
      fetchSite(true).catch(() => {});
    };

    let byeSent = false;
    const notifyWindowBye = () => {
      if (byeSent) return;
      byeSent = true;
      const byeMsg = { type: 'site-window-bye' as const, siteId };
      postSyncMessage(byeMsg);
      // Mirror synchronously via localStorage so the control hub receives the close event
      // even when the browser tears down BroadcastChannel before delivery on tab close.
      try {
        const syncId = `bye-${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;
        localStorage.setItem(
          'noone-control-sync-event',
          JSON.stringify({ _syncId: syncId, msg: byeMsg })
        );
      } catch {
        // ignore storage restrictions
      }
    };

    const onPageShow = () => {
      if (!byeSent) return;
      byeSent = false;
      postSyncMessage({ type: 'site-window-hello', siteId });
    };

    const onUnload = () => {
      notifyWindowBye();
    };

    window.addEventListener('noone:navigate-tab', onNavigateTab);
    window.addEventListener('focus', onFocus);
    window.addEventListener('beforeunload', onUnload);
    window.addEventListener('pagehide', onUnload);
    window.addEventListener('pageshow', onPageShow);

    return () => {
      unsub();
      window.removeEventListener('noone:navigate-tab', onNavigateTab);
      window.removeEventListener('focus', onFocus);
      window.removeEventListener('beforeunload', onUnload);
      window.removeEventListener('pagehide', onUnload);
      window.removeEventListener('pageshow', onPageShow);
      notifyWindowBye();
    };
  }, [
    deletedRef,
    dispatchUi,
    fetchSeqRef,
    fetchSite,
    gateStateRef,
    lastFetchAtRef,
    openTransfersView,
    probeAbortRef,
    refreshCheckAbortRef,
    setGateState,
    setLoadError,
    setLoadErrorRaw,
    setRefreshing,
    setSite,
    siteId,
    switchTab,
  ]);

  const cachedSiteId = site?.id;
  useEffect(() => {
    if (!cachedSiteId || gateState === 'connected') return;
    let cancelled = false;
    void api
      .getSiteCacheSummary(cachedSiteId)
      .then((res) => {
        if (!cancelled) setCacheSummary(res.summary);
      })
      .catch(() => {
        // non-blocking metadata refresh
      });
    return () => {
      cancelled = true;
    };
  }, [cachedSiteId, gateState, setCacheSummary]);

  const legacyScriptedPluginsSyncedRef = useRef(false);
  useEffect(() => {
    if (site?.runtime !== 'java' || legacyScriptedPluginsSyncedRef.current) return;
    legacyScriptedPluginsSyncedRef.current = true;
    void api.syncLegacyJavaScriptedPlugins().catch(() => {
      legacyScriptedPluginsSyncedRef.current = false;
    });
  }, [site?.runtime]);

  useEffect(() => {
    if (import.meta.env.DEV) return;
    if (gateState !== 'connected' && gateState !== 'cached') return;
    const warm = () => warmWorkspaceViews(site?.runtime);
    const w = window as Window & {
      requestIdleCallback?: (cb: () => void, opts?: { timeout: number }) => number;
      cancelIdleCallback?: (id: number) => void;
    };
    if (typeof w.requestIdleCallback === 'function') {
      const id = w.requestIdleCallback(warm, { timeout: 1200 });
      return () => w.cancelIdleCallback?.(id);
    }
    const timer = window.setTimeout(warm, 400);
    return () => window.clearTimeout(timer);
  }, [gateState, site?.runtime]);

  const siteSnapshotCount = site?.snapshot_count ?? 0;
  useEffect(() => {
    if (!cachedSiteId || siteSnapshotCount <= 0 || latestSnapData || tab === 'diagnostics') {
      return;
    }
    let cancelled = false;
    void (async () => {
      try {
        const { snapshots } = await api.listSnapshots(cachedSiteId);
        if (cancelled || !snapshots?.length) return;
        const latest = snapshots[0];
        let bodyJson = latest.body_json;
        if (!bodyJson) {
          const detail = await api.getSnapshot(cachedSiteId, latest.run_id);
          if (cancelled) return;
          bodyJson = detail.snapshot?.body_json;
        }
        if (!bodyJson) return;
        const parsed = JSON.parse(bodyJson) as SysInfoSnapshotData;
        if (!cancelled) {
          setLatestSnapData(parsed);
        }
      } catch {
        // DiagnosticsView surfaces snapshot errors when opened.
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [cachedSiteId, siteSnapshotCount, latestSnapData, tab, setLatestSnapData]);
}
