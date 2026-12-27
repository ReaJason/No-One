import { useCallback, useRef } from 'react';

import { api, formatErrorHint } from '@/api';
import type { GateState } from '@/components/site-workspace/workspaceHelpers';
import type { WorkspaceUiAction } from '@/components/site-workspace/workspaceUiReducer';
import { formatTransportLabel } from '@/components/sites/siteBadges';
import { pushNotification } from '@/components/ui/notifications';
import { pushToast } from '@/components/ui/toast';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { usePendingAction } from '@/hooks/usePendingAction';
import { useI18n } from '@/lib/i18n';
import { postSyncMessage } from '@/lib/windowSync';
import type { FileManagerSubView, Site, SiteTab } from '@/types';

interface UseWorkspaceConnectionActionsOptions {
  siteRef: React.RefObject<Site | null>;
  gateStateRef: React.RefObject<GateState>;
  tabRef: React.RefObject<SiteTab>;
  filesSubViewRef: React.RefObject<FileManagerSubView>;
  refreshCheckAbortRef: React.RefObject<AbortController | null>;
  setSite: React.Dispatch<React.SetStateAction<Site | null>>;
  setRefreshing: React.Dispatch<React.SetStateAction<boolean>>;
  setLiveRttMs: React.Dispatch<React.SetStateAction<number | null>>;
  setReportedRuntime: React.Dispatch<React.SetStateAction<string>>;
  setProbeError: React.Dispatch<
    React.SetStateAction<{ code: string; message: string; status?: number } | null>
  >;
  setGateState: React.Dispatch<React.SetStateAction<GateState>>;
  dispatchUi: React.Dispatch<WorkspaceUiAction>;
  announceLive: (text: string) => void;
  replaceSiteHistory: (
    nextTab: SiteTab,
    nextFilesView: FileManagerSubView,
    isCached: boolean
  ) => void;
  fetchSite: (silent?: boolean) => Promise<void>;
  runLiveProbe: (
    targetSite: Site,
    options?: {
      background?: boolean;
      targetTabOnSuccess?: SiteTab;
      targetFilesViewOnSuccess?: FileManagerSubView;
    }
  ) => Promise<void>;
}

export function useWorkspaceConnectionActions({
  siteRef,
  gateStateRef,
  tabRef,
  filesSubViewRef,
  refreshCheckAbortRef,
  setSite,
  setRefreshing,
  setLiveRttMs,
  setReportedRuntime,
  setProbeError,
  setGateState,
  dispatchUi,
  announceLive,
  replaceSiteHistory,
  fetchSite,
  runLiveProbe,
}: UseWorkspaceConnectionActionsOptions) {
  const { t } = useI18n();
  const tRef = useRef(t);
  tRef.current = t;

  const transportAction = usePendingAction();
  const confirmBindAction = usePendingAction();
  const transportChanging = transportAction.pending;
  const confirmingBind = confirmBindAction.pending;
  const showConfirmBindSpinner = useDelayedLoading(confirmingBind);

  const handleConfirmCredentialInline = useCallback(async () => {
    const current = siteRef.current;
    if (!current) return;
    await confirmBindAction.run(async () => {
      try {
        const { site: bound } = await api.confirmCredential(current.id);
        setSite(bound);
        postSyncMessage({ type: 'sites-changed', siteId: bound.id });
        pushToast(tRef.current('modal.toast_credential_confirmed'), 'success');
      } catch (err) {
        pushToast(formatErrorHint(err), 'error', 4500);
      }
    });
  }, [confirmBindAction, setSite, siteRef]);

  const handleRefreshStatus = useCallback(async () => {
    const current = siteRef.current;
    if (gateStateRef.current === 'probing') {
      return;
    }
    if (gateStateRef.current === 'cached') {
      if (current) {
        void runLiveProbe(current, { background: true });
      }
      return;
    }
    if (current && !current.archived_at && Boolean(current.endpoint) && current.credential_bound) {
      refreshCheckAbortRef.current?.abort();
      const ctrl = new AbortController();
      refreshCheckAbortRef.current = ctrl;
      const isRefreshStale = () =>
        refreshCheckAbortRef.current !== ctrl ||
        ctrl.signal.aborted ||
        gateStateRef.current === 'cached';
      setRefreshing(true);
      dispatchUi({ type: 'SET_INSPECTOR_ERROR', error: '' });
      const started = Date.now();
      try {
        const res = await api.checkConnection(current.id, ctrl.signal);
        if (isRefreshStale()) {
          return;
        }
        const rtt = res.rtt_ms ?? Date.now() - started;
        setLiveRttMs(rtt);
        setSite(res.site);
        setReportedRuntime(res.runtime_reported || '');
        setProbeError(null);
        setGateState('connected');
        gateStateRef.current = 'connected';
        replaceSiteHistory(tabRef.current, filesSubViewRef.current, false);
        postSyncMessage({ type: 'sites-changed', siteId: current.id });
        announceLive(tRef.current('ws.live_connected', { name: res.site.name, rtt }));
        pushToast(tRef.current('ws.toast_check_ok', { rtt }), 'success');
      } catch (err) {
        if (isRefreshStale()) {
          return;
        }
        setLiveRttMs(null);
        const msg = formatErrorHint(err);
        dispatchUi({ type: 'SET_INSPECTOR_ERROR', error: msg });
        announceLive(tRef.current('ws.live_failed', { message: msg }));
        pushToast(tRef.current('ws.toast_check_failed', { message: msg }), 'error', 4500);
        await fetchSite(true);
        postSyncMessage({ type: 'sites-changed', siteId: current.id });
      } finally {
        if (refreshCheckAbortRef.current === ctrl) {
          refreshCheckAbortRef.current = null;
          setRefreshing(false);
        }
      }
      return;
    }
    await fetchSite(false);
  }, [
    announceLive,
    dispatchUi,
    fetchSite,
    filesSubViewRef,
    gateStateRef,
    refreshCheckAbortRef,
    replaceSiteHistory,
    runLiveProbe,
    setGateState,
    setLiveRttMs,
    setProbeError,
    setRefreshing,
    setReportedRuntime,
    setSite,
    siteRef,
    tabRef,
  ]);

  const handleUpgradeTransport = useCallback(async () => {
    const current = siteRef.current;
    if (!current) return;
    await transportAction.run(async () => {
      dispatchUi({ type: 'SET_INSPECTOR_ERROR', error: '' });
      try {
        const result = await api.upgradeSiteTransport(current.id);
        setSite(result.site);
        postSyncMessage({ type: 'sites-changed', siteId: current.id });
        const modeLabel = formatTransportLabel(result.active_transport, tRef.current);
        announceLive(tRef.current('ws.live_transport', { mode: modeLabel }));
        pushToast(tRef.current('ws.toast_transport_upgraded', { mode: modeLabel }), 'success');
      } catch (err) {
        const msg = formatErrorHint(err);
        dispatchUi({ type: 'SET_INSPECTOR_ERROR', error: msg });
        pushNotification({
          title: tRef.current('ws.notif_transport_failed_title'),
          body: msg,
          tone: 'error',
          requiresDecision: true,
          actions: [
            {
              label: tRef.current('ws.connection_settings'),
              onClick: () => dispatchUi({ type: 'SET_SETTINGS_OPEN', open: true }),
              primary: true,
            },
          ],
        });
      }
    });
  }, [announceLive, dispatchUi, setSite, siteRef, transportAction]);

  const handleDowngradeTransport = useCallback(async () => {
    const current = siteRef.current;
    if (!current) return;
    await transportAction.run(async () => {
      dispatchUi({ type: 'SET_INSPECTOR_ERROR', error: '' });
      try {
        const result = await api.downgradeSiteTransport(current.id);
        setSite(result.site);
        postSyncMessage({ type: 'sites-changed', siteId: current.id });
        const modeLabel = formatTransportLabel('unary_http', tRef.current);
        announceLive(tRef.current('ws.live_transport', { mode: modeLabel }));
        pushToast(tRef.current('ws.toast_transport_downgraded'), 'success');
      } catch (err) {
        const msg = formatErrorHint(err);
        dispatchUi({ type: 'SET_INSPECTOR_ERROR', error: msg });
        pushNotification({
          title: tRef.current('ws.notif_transport_failed_title'),
          body: msg,
          tone: 'error',
          requiresDecision: true,
          actions: [
            {
              label: tRef.current('ws.connection_settings'),
              onClick: () => dispatchUi({ type: 'SET_SETTINGS_OPEN', open: true }),
              primary: true,
            },
          ],
        });
      }
    });
  }, [announceLive, dispatchUi, setSite, siteRef, transportAction]);

  return {
    transportChanging,
    confirmingBind,
    showConfirmBindSpinner,
    handleConfirmCredentialInline,
    handleRefreshStatus,
    handleUpgradeTransport,
    handleDowngradeTransport,
  };
}
