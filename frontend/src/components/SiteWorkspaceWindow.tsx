import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Activity01Icon,
  Alert02Icon,
  AppWindowIcon,
  CheckmarkCircle02Icon,
  CommandLineIcon,
  CpuIcon,
  Database01Icon,
  Folder01Icon,
  Globe02Icon,
  Link01Icon,
  PencilEdit01Icon,
  PuzzleIcon,
  Radar01Icon,
  RefreshIcon,
  Wifi01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import {
  ApiError,
  api,
  classifyError,
  formatErrorHint,
  formatErrorMessage,
  runtimesMatch,
  type ErrorCategory,
} from '@/api';
import { DiagnosticsView } from '@/components/DiagnosticsView';
import { EmptyState } from '@/components/empty/EmptyState';
import { FailedState } from '@/components/empty/FailedState';
import { MobileSidebarAutoClose, RouteErrorBoundary } from '@/components/RouteErrorBoundary';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { useSiteTransfers } from '@/hooks/useSiteTransfers';
import { DeferredSiteConfigModal as SiteConfigModal } from '@/components/DeferredSiteConfigModal';
import {
  renderCapabilityBadges,
  renderStatusBadge,
  renderTLSBadge,
} from '@/components/sites/siteBadges';
import {
  TerminalView,
  createInitialTerminalSession,
  type TerminalSessionState,
} from '@/components/TerminalView';
import type { SysInfoSnapshotData } from '@/components/diagnostics/formatters';
import { Alert, AlertAction, AlertDescription, AlertTitle } from '@/components/ui/alert';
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
import { Button } from '@/components/ui/button';
import { PageScrollProvider, usePageScrollRegistry } from '@/components/ui/page-scroll-context';
import { PageScrollBar } from '@/components/ui/scroll-area';
import { Progress } from '@/components/ui/progress';
import {
  TooltipGroup,
  TooltipGroupStrip,
  TooltipLabel,
  TruncatedTooltip,
} from '@/components/ui/tooltip';
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarInset,
  SidebarMenu,
  SidebarMenuBadge,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarProvider,
  SidebarTrigger,
} from '@/components/ui/sidebar';
import { Skeleton } from '@/components/ui/skeleton';
import { Spinner } from '@/components/ui/spinner';
import { Toaster, pushToast } from '@/components/ui/toast';
import {
  NotificationBell,
  NotificationHost,
  pushNotification,
  useDocumentTitleWithNotifications,
} from '@/components/ui/notifications';
import { listCachedDirs } from '@/lib/fsCache';
import { useI18n, type TranslateFn } from '@/lib/i18n';
import { getRuntimeMeta } from '@/lib/runtimeMeta';
import { formatLocalDateTime, formatRelativeTime } from '@/lib/time';
import {
  effectiveTrafficProtocol,
  hasTrafficProfileDrift,
  isNativeWebSocketSite,
  shortContractHash,
} from '@/lib/trafficProfile';
import {
  buildSiteWindowUrl,
  focusControlHubWindow,
  postSyncMessage,
  subscribeSyncMessages,
  useSyncedAppearance,
  useSyncedTheme,
} from '@/lib/windowSync';
import {
  buildQuickPathBookmarks,
  extractFileRoots,
  resolveDefaultWorkingDir,
  type QuickPathBookmark,
} from '@/components/file-manager/quickPaths';
import type {
  FileManagerSubView,
  Site,
  SiteCacheSummary,
  SiteGroup,
  SiteTab,
  WorkspaceInfo,
} from '@/types';

export type { QuickPathBookmark };

interface Props {
  siteId: string;
}

type GateState = 'none' | 'probing' | 'connected' | 'failed' | 'cached';

const CONFIG_ERROR_CATEGORIES: ReadonlySet<ErrorCategory> = new Set([
  'invalid_config',
  'auth_failed',
  'credential_rebind',
  'tls_failed',
  'proxy_failed',
  'script_not_deployed',
  'runtime_mismatch',
]);

const FileManagerView = lazy(() =>
  import('@/components/FileManagerView').then((module) => ({ default: module.FileManagerView }))
);
const PortScanView = lazy(() =>
  import('@/components/PortScanView').then((module) => ({ default: module.PortScanView }))
);
const ProcNetView = lazy(() =>
  import('@/components/ProcNetView').then((module) => ({ default: module.ProcNetView }))
);
const HttpRepeaterView = lazy(() =>
  import('@/components/HttpRepeaterView').then((module) => ({
    default: module.HttpRepeaterView,
  }))
);
const PluginsView = lazy(() =>
  import('@/components/PluginsView').then((module) => ({ default: module.PluginsView }))
);

function WorkspacePageScrollBar({ enabled }: { enabled: boolean }) {
  const registry = usePageScrollRegistry();
  return (
    <PageScrollBar
      enabled={enabled}
      topOffset={48}
      landmarks={registry?.landmarks}
      searchMatches={registry?.searchMatches}
    />
  );
}

function WorkspaceViewLoading() {
  return (
    <div className="flex min-h-0 flex-1 flex-col gap-4" aria-hidden="true">
      <Skeleton className="h-8 w-48" />
      <Skeleton className="h-24 w-full rounded-2xl" />
      <Skeleton className="h-64 w-full rounded-2xl" />
    </div>
  );
}

function canUseFileManager(site: Site | null, cachedMode: boolean): boolean {
  if (!site) return false;
  if (site.runtime === 'asp') return false;
  if (cachedMode) return true;
  if (site.archived_at) return false;
  if (!site.endpoint || !site.credential_bound) return false;
  if (site.status === 'pending_deploy') return false;
  return true;
}

function fileManagerDisabledReason(site: Site | null, cachedMode: boolean, t: TranslateFn): string {
  if (!site) return t('ws.fm_loading');
  if (site.runtime === 'asp') return t('ws.fm_asp_unsupported');
  if (cachedMode) return t('ws.fm_cached_title');
  if (site.archived_at) return t('ws.fm_archived');
  if (!site.credential_bound) return t('ws.fm_need_rebind');
  if (!site.endpoint || site.status === 'pending_deploy') {
    return t('ws.fm_need_connect');
  }
  return t('nav.files');
}

function canUseLiveTools(site: Site | null, cachedMode: boolean): boolean {
  if (!site) return false;
  if (cachedMode) return true;
  if (site.archived_at) return false;
  if (!site.endpoint || !site.credential_bound) return false;
  if (site.status === 'pending_deploy') return false;
  return true;
}

function canUseSiteTab(site: Site | null, tab: SiteTab, cachedMode: boolean): boolean {
  if (tab === 'diagnostics') return true;
  if (tab === 'files') return canUseFileManager(site, cachedMode);
  const toolsOk = canUseLiveTools(site, cachedMode);
  if (tab === 'terminal') return toolsOk && site?.runtime !== 'asp';
  return toolsOk;
}

interface InitialSiteRoute {
  tab: SiteTab;
  filesView: FileManagerSubView;
  mode?: 'cached';
}

function parseInitialRoute(): InitialSiteRoute | null {
  const params = new URLSearchParams(window.location.search);
  const raw = params.get('tab');
  const mode = params.get('mode') === 'cached' ? 'cached' : undefined;
  if (raw === 'transfers') {
    return { tab: 'files', filesView: 'transfers', mode };
  }
  if (raw === 'files') {
    const view = params.get('view');
    return { tab: 'files', filesView: view === 'transfers' ? 'transfers' : 'browser', mode };
  }
  if (
    raw === 'diagnostics' ||
    raw === 'terminal' ||
    raw === 'portscan' ||
    raw === 'procnet' ||
    raw === 'http_repeater' ||
    raw === 'plugins'
  ) {
    return { tab: raw, filesView: 'browser', mode };
  }
  if (mode) {
    return { tab: 'diagnostics', filesView: 'browser', mode };
  }
  return null;
}

function statusDotClass(status: Site['status']): string {
  switch (status) {
    case 'connected':
      return 'bg-status-ok';
    case 'offline':
      return 'bg-destructive';
    case 'credential_unbound':
      return 'bg-status-warn';
    case 'archived':
      return 'bg-muted-foreground/40';
    default:
      return 'bg-primary';
  }
}

export function SiteWorkspaceWindow({ siteId }: Props) {
  const initialRouteFromUrl = useRef<InitialSiteRoute | null>(parseInitialRoute());
  const [site, setSite] = useState<Site | null>(null);
  const [cacheSummary, setCacheSummary] = useState<SiteCacheSummary | null>(null);
  const [groups, setGroups] = useState<SiteGroup[]>([]);
  const [workspace, setWorkspace] = useState<WorkspaceInfo | null>(null);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [transportChanging, setTransportChanging] = useState(false);
  const showRefreshSpin = useDelayedLoading(refreshing);
  const [loadError, setLoadError] = useState('');
  const [loadErrorRaw, setLoadErrorRaw] = useState<unknown>(null);
  const [siteDeleted, setSiteDeleted] = useState(false);
  const [tab, setTab] = useState<SiteTab>(() => initialRouteFromUrl.current?.tab ?? 'diagnostics');
  const [filesSubView, setFilesSubView] = useState<FileManagerSubView>(
    () => initialRouteFromUrl.current?.filesView ?? 'browser'
  );
  const tabRef = useRef<SiteTab>(tab);
  tabRef.current = tab;
  const [settingsOpen, setSettingsOpen] = useState(false);
  const { resolvedDark } = useSyncedTheme();
  useSyncedAppearance(resolvedDark);
  const { t, locale } = useI18n();
  const tRef = useRef(t);
  tRef.current = t;

  // Connection intermediate state & offline cached mode
  const [gateState, setGateState] = useState<GateState>('none');
  const [probeElapsedMs, setProbeElapsedMs] = useState(0);
  const [probeError, setProbeError] = useState<{
    code: string;
    message: string;
    status?: number;
  } | null>(null);
  const [liveRttMs, setLiveRttMs] = useState<number | null>(null);
  const [reportedRuntime, setReportedRuntime] = useState<string>('');
  const [reconnecting, setReconnecting] = useState(false);
  const [confirmingBind, setConfirmingBind] = useState(false);
  const showReconnectSpinner = useDelayedLoading(reconnecting);
  const showConfirmBindSpinner = useDelayedLoading(confirmingBind);
  const probeAbortRef = useRef<AbortController | null>(null);
  const initialProbeDoneRef = useRef(false);
  const fetchSeqRef = useRef(0);
  const lastFetchAtRef = useRef(0);
  const gateStateRef = useRef<GateState>('none');
  const userSwitchedTabRef = useRef(false);

  // Keep gateStateRef synced without forcing effect resubscriptions
  useEffect(() => {
    gateStateRef.current = gateState;
  }, [gateState]);

  // Cross-view bridge: Diagnostics -> File Manager & preserved tab state
  const [fileNavTarget, setFileNavTarget] = useState<{ path: string; nonce: number } | null>(null);
  const [lastFileManagerPath, setLastFileManagerPath] = useState('');
  const [terminalSession, setTerminalSession] = useState<TerminalSessionState>(() =>
    createInitialTerminalSession()
  );
  const [pendingTabSwitch, setPendingTabSwitch] = useState<{
    tab: SiteTab;
    filesView?: FileManagerSubView;
  } | null>(null);
  const fileEditorDirtyRef = useRef<{ dirty: boolean; path: string }>({ dirty: false, path: '' });
  const deletedRef = useRef(false);
  const siteRef = useRef<Site | null>(null);
  siteRef.current = site;
  const [latestSnapData, setLatestSnapData] = useState<SysInfoSnapshotData | null>(null);

  const prevSiteIdRef = useRef(siteId);

  useEffect(() => {
    const siteChanged = prevSiteIdRef.current !== siteId;
    prevSiteIdRef.current = siteId;
    deletedRef.current = false;
    setSiteDeleted(false);
    setLoadErrorRaw(null);
    setLoadError('');
    setSite(null);
    setCacheSummary(null);
    setLoading(true);
    setLatestSnapData(null);
    setLastFileManagerPath('');
    if (siteChanged) {
      setFilesSubView('browser');
    }
    setTerminalSession(createInitialTerminalSession());
    setPendingTabSwitch(null);
    fileEditorDirtyRef.current = { dirty: false, path: '' };
  }, [siteId]);

  const handleFileEditorDirtyChange = useCallback((dirty: boolean, activeFilePath: string) => {
    fileEditorDirtyRef.current = { dirty, path: activeFilePath };
  }, []);

  const commitSwitchTab = useCallback(
    (next: SiteTab, fromUser = true, nextFilesView?: FileManagerSubView) => {
      if (fromUser) {
        userSwitchedTabRef.current = true;
      }
      const resolvedFilesView: FileManagerSubView =
        next === 'files' ? (nextFilesView ?? 'browser') : 'browser';
      setTab(next);
      setFilesSubView(resolvedFilesView);
      try {
        window.history.replaceState(
          null,
          '',
          buildSiteWindowUrl(
            siteId,
            next,
            resolvedFilesView,
            gateStateRef.current === 'cached' ? 'cached' : undefined
          )
        );
      } catch {
        // ignore history API errors
      }
    },
    [siteId]
  );

  const switchTab = useCallback(
    (next: SiteTab, fromUser = true, nextFilesView?: FileManagerSubView) => {
      if (
        fromUser &&
        tabRef.current === 'files' &&
        next !== 'files' &&
        fileEditorDirtyRef.current.dirty
      ) {
        setPendingTabSwitch({ tab: next, filesView: nextFilesView });
        return;
      }
      commitSwitchTab(next, fromUser, nextFilesView);
    },
    [commitSwitchTab]
  );

  const handleFilesSubViewChange = useCallback(
    (nextView: FileManagerSubView) => {
      userSwitchedTabRef.current = true;
      setFilesSubView(nextView);
      try {
        window.history.replaceState(
          null,
          '',
          buildSiteWindowUrl(
            siteId,
            'files',
            nextView,
            gateStateRef.current === 'cached' ? 'cached' : undefined
          )
        );
      } catch {
        // ignore history API errors
      }
    },
    [siteId]
  );

  const openTransfersView = useCallback(() => {
    if (tabRef.current === 'files') {
      handleFilesSubViewChange('transfers');
      return;
    }
    switchTab('files', true, 'transfers');
  }, [handleFilesSubViewChange, switchTab]);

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
        setProbeElapsedMs(0);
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
        setSite(updatedSite);
        setLiveRttMs(rtt);
        setReportedRuntime(runtimeReported);
        setProbeError(null);
        setGateState('connected');
        gateStateRef.current = 'connected';
        setReconnecting(false);

        if (options.targetTabOnSuccess && !userSwitchedTabRef.current) {
          if (canUseSiteTab(updatedSite, options.targetTabOnSuccess, false)) {
            switchTab(options.targetTabOnSuccess, false, options.targetFilesViewOnSuccess);
          } else {
            switchTab('diagnostics', false);
          }
        }
        postSyncMessage({ type: 'sites-changed', siteId: targetSite.id });
        if (options.background) {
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
        setProbeError({ code, message: rawMessage, status });
        setReconnecting(false);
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
        if (options.background) {
          // Persistent cached-mode banner already displays probeErrorInfo with reconnect controls.
        } else {
          setGateState('failed');
          gateStateRef.current = 'failed';
        }
      }
    },
    [switchTab]
  );

  const fetchSite = useCallback(
    async (silent = false) => {
      if (deletedRef.current) return;
      const seq = ++fetchSeqRef.current;
      if (!silent) setRefreshing(true);
      try {
        const [siteRes, wsRes, grpRes, cacheRes] = await Promise.all([
          api.getSite(siteId),
          api.getWorkspace(),
          api.listGroups().catch(() => ({ groups: [] as SiteGroup[] })),
          api
            .getSiteCacheSummary(siteId)
            .catch(() => ({ summary: null as SiteCacheSummary | null })),
        ]);
        if (seq !== fetchSeqRef.current) return;
        lastFetchAtRef.current = Date.now();
        const loaded = siteRes.site;
        setSite(loaded);
        setCacheSummary(cacheRes.summary);
        setGroups(grpRes.groups || []);
        setWorkspace(wsRes);
        setSiteDeleted(false);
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
            if (canUseSiteTab(loaded, desiredTab, true)) {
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
        if (!canUseSiteTab(loaded, tabRef.current, isCached)) {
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
    [runLiveProbe, siteId]
  );

  // Elapsed timer while connection gate is probing
  useEffect(() => {
    if (gateState !== 'probing') return;
    const started = Date.now();
    const id = window.setInterval(() => {
      setProbeElapsedMs(Date.now() - started);
    }, 100);
    return () => window.clearInterval(id);
  }, [gateState]);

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
      // Invalidate in-flight fetches & probes on unmount or StrictMode remount so
      // a stale mount can never leave gateState stuck in 'probing'.
      // oxlint-disable-next-line react-hooks/exhaustive-deps
      fetchSeqRef.current++;
      probeAbortRef.current?.abort();
      probeAbortRef.current = null;
    };
  }, [fetchSite, siteId]);

  const windowBaseTitle = site
    ? `${site.name} [${getRuntimeMeta(site.runtime, t).label}] — NoOne`
    : t('ws.window_title_fallback');
  useDocumentTitleWithNotifications(windowBaseTitle);

  // Announce open window lifecycle and stay in sync with Control Hub and other windows
  useEffect(() => {
    postSyncMessage({ type: 'site-window-hello', siteId });

    const unsub = subscribeSyncMessages((msg) => {
      if (msg.type === 'site-deleted' && msg.siteId === siteId) {
        deletedRef.current = true;
        fetchSeqRef.current++;
        probeAbortRef.current?.abort();
        probeAbortRef.current = null;
        setSite(null);
        setSiteDeleted(true);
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
        detail?.tab === 'plugins'
      ) {
        switchTab(detail.tab);
      }
    };
    const onFocus = () => {
      if (deletedRef.current) return;
      if (Date.now() - lastFetchAtRef.current < 3000) return;
      fetchSite(true).catch(() => {});
    };
    const onUnload = () => {
      postSyncMessage({ type: 'site-window-bye', siteId });
    };

    window.addEventListener('noone:navigate-tab', onNavigateTab);
    window.addEventListener('focus', onFocus);
    window.addEventListener('beforeunload', onUnload);
    window.addEventListener('pagehide', onUnload);

    return () => {
      unsub();
      window.removeEventListener('noone:navigate-tab', onNavigateTab);
      window.removeEventListener('focus', onFocus);
      window.removeEventListener('beforeunload', onUnload);
      window.removeEventListener('pagehide', onUnload);
      postSyncMessage({ type: 'site-window-bye', siteId });
    };
  }, [fetchSite, openTransfersView, siteId, switchTab]);

  const cachedMode = gateState === 'cached';
  const gateActive = gateState === 'probing' || gateState === 'failed';
  const cachedSiteId = site?.id;
  const localCachedDirCount = useMemo(() => {
    if (!cachedSiteId || !gateState || !tab) return 0;
    return listCachedDirs(cachedSiteId).length;
  }, [cachedSiteId, gateState, tab]);
  const cachedFilesTotalCount =
    Math.max(cacheSummary?.fs_dirs ?? 0, localCachedDirCount) + (cacheSummary?.fs_files ?? 0);
  const totalCachedRecords =
    (cacheSummary?.total_records ?? 0) > 0
      ? (cacheSummary?.total_records ?? 0)
      : (site?.snapshot_count ?? 0) + localCachedDirCount;
  const hasCachedData = Boolean(site && totalCachedRecords > 0);
  const latestCachedAt = cacheSummary?.latest_at || site?.latest_snapshot_at || null;

  useEffect(() => {
    if (!cachedSiteId) return;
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
  }, [cachedSiteId, tab, gateState]);

  const filesEnabled = !gateActive && canUseFileManager(site, cachedMode);
  const filesTooltip = fileManagerDisabledReason(site, cachedMode, t);
  const liveToolsEnabled = !gateActive && canUseLiveTools(site, cachedMode);
  const terminalEnabled = liveToolsEnabled && site?.runtime !== 'asp';
  const transfers = useSiteTransfers(
    site,
    cachedMode || gateActive,
    openTransfersView,
    tab === 'files'
  );
  const pendingBrowserExportCount = useMemo(
    () =>
      transfers.transfers.filter(
        (item) =>
          item.direction === 'download' &&
          item.destination === 'browser' &&
          item.status === 'completed' &&
          item.artifact_available
      ).length,
    [transfers.transfers]
  );
  const filesNavTransferBadgeCount =
    transfers.summary.active > 0
      ? transfers.summary.active
      : transfers.summary.failed > 0
        ? transfers.summary.failed
        : pendingBrowserExportCount;
  const defaultWorkingDir = useMemo(
    () =>
      resolveDefaultWorkingDir(latestSnapData?.filesystem, site?.capabilities?.runtime?.work_dir),
    [latestSnapData, site?.capabilities?.runtime?.work_dir]
  );
  const fileRoots = useMemo(
    () => extractFileRoots(latestSnapData?.filesystem, site?.capabilities?.runtime?.work_dir),
    [latestSnapData, site?.capabilities?.runtime?.work_dir]
  );
  const quickPaths = useMemo(
    () =>
      buildQuickPathBookmarks(latestSnapData?.filesystem, site?.capabilities?.runtime?.work_dir, {
        workingDirLabel: t('ws.quick_working_dir'),
        appRootLabel: t('ws.quick_app_root'),
        tempDirLabel: t('ws.quick_temp_dir'),
        logDirLabel: (name) => t('ws.quick_log_dir', { name }),
      }),
    [latestSnapData, site?.capabilities?.runtime?.work_dir, t]
  );
  const defaultTerminalCwd = defaultWorkingDir || latestSnapData?.filesystem?.app_root || '';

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
  }, [cachedSiteId, siteSnapshotCount, latestSnapData, tab]);

  const handleOpenPathInFiles = useCallback(
    (remotePath: string) => {
      if (!canUseFileManager(site, cachedMode)) return;
      setFileNavTarget({ path: remotePath, nonce: Date.now() });
      switchTab('files', true, 'browser');
    },
    [cachedMode, site, switchTab]
  );

  const handleBackToHub = useCallback(() => {
    void focusControlHubWindow(workspace?.desktop_mode);
  }, [workspace?.desktop_mode]);

  const handleReconnect = useCallback(() => {
    if (site) {
      void runLiveProbe(site, { background: true });
    }
  }, [runLiveProbe, site]);

  function handleEnterCachedMode(keepProbingInBackground = false) {
    if (!keepProbingInBackground) {
      probeAbortRef.current?.abort();
    } else {
      setReconnecting(true);
    }
    gateStateRef.current = 'cached';
    setGateState('cached');
    const desiredTab = userSwitchedTabRef.current
      ? tabRef.current
      : (initialRouteFromUrl.current?.tab ?? tabRef.current ?? 'diagnostics');
    const desiredFilesView =
      desiredTab === 'files' ? (initialRouteFromUrl.current?.filesView ?? filesSubView) : 'browser';
    if (canUseSiteTab(site, desiredTab, true)) {
      switchTab(desiredTab, false, desiredFilesView);
    } else {
      switchTab('diagnostics', false);
    }
  }

  async function handleConfirmCredentialInline() {
    if (!site) return;
    setConfirmingBind(true);
    try {
      const { site: bound } = await api.confirmCredential(site.id);
      setSite(bound);
      postSyncMessage({ type: 'sites-changed', siteId: bound.id });
      pushToast(t('modal.toast_credential_confirmed'), 'success');
    } catch (err) {
      pushToast(formatErrorHint(err), 'error', 4500);
    } finally {
      setConfirmingBind(false);
    }
  }

  const sectionTitles: Record<SiteTab, string> = {
    diagnostics: t('nav.diagnostics'),
    files: t('nav.files'),
    terminal: t('nav.terminal'),
    portscan: t('nav.portscan'),
    procnet: t('nav.procnet'),
    http_repeater: t('nav.http_repeater'),
    plugins: t('nav.plugins'),
  };

  // Multi-stage visual indicator for the Connection Gate
  const probeStages = useMemo(() => {
    const ms = probeElapsedMs;
    return [
      {
        label: t('ws.stage_psk'),
        done: ms >= 120,
        active: ms < 120,
      },
      {
        label: site?.proxy_display
          ? t('ws.stage_proxy', { proxy: site.proxy_display })
          : t('ws.stage_http'),
        done: ms >= 450,
        active: ms >= 120 && ms < 450,
      },
      {
        label: t('ws.stage_nnep'),
        done: false,
        active: ms >= 450,
      },
    ];
  }, [probeElapsedMs, site?.proxy_display, t]);

  const probeProgressPct = Math.min(92, Math.round(18 + (probeElapsedMs / 9500) * 74));
  const siteHasDrift = hasTrafficProfileDrift(site);
  const classifiedLoadError = useMemo(
    () => (loadErrorRaw ? classifyError(loadErrorRaw, locale) : null),
    [loadErrorRaw, locale]
  );
  const probeErrorInfo = useMemo(() => {
    if (probeError) return classifyError(probeError, locale);
    if (site?.last_error) return classifyError(site.last_error, locale);
    return null;
  }, [locale, probeError, site?.last_error]);
  const effectiveGateError = useMemo(
    () => probeErrorInfo ?? classifyError('connection_failed', locale),
    [locale, probeErrorInfo]
  );
  const isGateConfigError = CONFIG_ERROR_CATEGORIES.has(effectiveGateError.category);
  const runtimeMismatchError = useMemo(() => {
    if (!site || !reportedRuntime || runtimesMatch(site.runtime, reportedRuntime)) return null;
    return classifyError(
      {
        code: 'runtime_mismatch',
        message: `expected=${site.runtime}, reported=${reportedRuntime}`,
      },
      locale
    );
  }, [locale, reportedRuntime, site]);

  const isViewportLocked =
    (tab === 'files' ||
      tab === 'terminal' ||
      tab === 'portscan' ||
      tab === 'procnet' ||
      tab === 'http_repeater') &&
    !gateActive;

  const handleRefreshStatus = useCallback(async () => {
    const current = siteRef.current;
    if (current && !current.archived_at && Boolean(current.endpoint) && current.credential_bound) {
      setRefreshing(true);
      const started = Date.now();
      try {
        const res = await api.checkConnection(current.id);
        setLiveRttMs(res.rtt_ms ?? Date.now() - started);
        setSite(res.site);
        postSyncMessage({ type: 'sites-changed', siteId: current.id });
      } catch {
        setLiveRttMs(null);
        await fetchSite(false);
        postSyncMessage({ type: 'sites-changed', siteId: current.id });
      } finally {
        setRefreshing(false);
      }
      return;
    }
    await fetchSite(false);
  }, [fetchSite]);

  return (
    <SidebarProvider>
      <MobileSidebarAutoClose watchKey={`${tab}:${filesSubView}`} />
      <Sidebar collapsible="offcanvas">
        <SidebarHeader className="window-drag h-10 justify-center py-0">
          {!workspace?.desktop_mode && (
            <div className="flex items-center px-2">
              <span className="truncate font-heading text-xs font-semibold tracking-tight text-sidebar-foreground/80">
                NoOne
              </span>
            </div>
          )}
        </SidebarHeader>

        <SidebarContent>
          <div className="px-4 pb-2 pt-1">
            <div className="flex flex-col gap-1">
              <div className="flex items-center gap-2">
                {site && (
                  <span
                    aria-hidden="true"
                    className={cn('size-2 shrink-0 rounded-full', statusDotClass(site.status))}
                  />
                )}
                <TruncatedTooltip
                  className="font-heading text-sm font-semibold tracking-tight text-sidebar-foreground"
                  content={site?.name || siteId}
                  side="right"
                  data-testid="site-window-name"
                >
                  {site ? site.name : loading ? t('common.loading') : t('nav.site')}
                </TruncatedTooltip>
              </div>
              <span
                className="truncate pl-4 font-mono text-[11px] text-muted-foreground"
                data-testid="site-window-runtime"
              >
                {site ? getRuntimeMeta(site.runtime, t).sidebarLabel : siteId}
              </span>
            </div>
          </div>

          <SidebarGroup data-scroll-group={t('nav.site')}>
            <SidebarGroupLabel>{t('nav.site')}</SidebarGroupLabel>
            <SidebarGroupContent>
              <SidebarMenu>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    isActive={!gateActive && tab === 'diagnostics'}
                    aria-current={!gateActive && tab === 'diagnostics' ? 'page' : undefined}
                    disabled={!site}
                    tooltip={t('nav.diagnostics')}
                    data-testid="site-nav-diagnostics"
                    onClick={() => {
                      if (gateActive) {
                        handleEnterCachedMode(gateState === 'probing');
                      } else {
                        switchTab('diagnostics');
                      }
                    }}
                  >
                    <HugeiconsIcon icon={Activity01Icon} strokeWidth={2} />
                    <span>{t('nav.diagnostics')}</span>
                  </SidebarMenuButton>
                  {site && (
                    <SidebarMenuBadge data-testid="site-nav-diag-count">
                      {site.snapshot_count}
                    </SidebarMenuBadge>
                  )}
                </SidebarMenuItem>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    isActive={!gateActive && tab === 'files'}
                    aria-current={!gateActive && tab === 'files' ? 'page' : undefined}
                    disabled={!filesEnabled}
                    tooltip={filesTooltip}
                    data-testid="site-nav-files"
                    onClick={() => {
                      if (tab === 'files') {
                        handleFilesSubViewChange('browser');
                      } else {
                        switchTab('files', true, 'browser');
                      }
                    }}
                  >
                    <HugeiconsIcon icon={Folder01Icon} strokeWidth={2} />
                    <span>{t('nav.files')}</span>
                  </SidebarMenuButton>
                  {cachedMode
                    ? cachedFilesTotalCount > 0 && (
                        <SidebarMenuBadge data-testid="site-nav-files-cache-count">
                          {cachedFilesTotalCount}
                        </SidebarMenuBadge>
                      )
                    : filesNavTransferBadgeCount > 0 && (
                        <SidebarMenuBadge
                          data-testid="site-nav-files-transfers-badge"
                          className={cn(
                            transfers.summary.failed > 0
                              ? 'bg-destructive/15 font-semibold text-destructive'
                              : transfers.summary.active > 0
                                ? 'bg-primary/15 font-semibold text-primary'
                                : 'bg-status-warn/15 font-semibold text-status-warn'
                          )}
                        >
                          {filesNavTransferBadgeCount}
                        </SidebarMenuBadge>
                      )}
                </SidebarMenuItem>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    isActive={!gateActive && tab === 'terminal'}
                    aria-current={!gateActive && tab === 'terminal' ? 'page' : undefined}
                    disabled={!terminalEnabled}
                    tooltip={
                      site?.runtime === 'asp'
                        ? t('term.unsupported')
                        : cachedMode
                          ? t('ws.cached_tool_tooltip')
                          : terminalEnabled
                            ? t('nav.terminal')
                            : t('term.offline')
                    }
                    data-testid="site-nav-terminal"
                    onClick={() => switchTab('terminal')}
                  >
                    <HugeiconsIcon icon={CommandLineIcon} strokeWidth={2} />
                    <span>{t('nav.terminal')}</span>
                  </SidebarMenuButton>
                  {cachedMode && (cacheSummary?.cmd_history ?? 0) > 0 && (
                    <SidebarMenuBadge data-testid="site-nav-terminal-cache-count">
                      {cacheSummary?.cmd_history}
                    </SidebarMenuBadge>
                  )}
                </SidebarMenuItem>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    isActive={!gateActive && tab === 'portscan'}
                    aria-current={!gateActive && tab === 'portscan' ? 'page' : undefined}
                    disabled={!liveToolsEnabled}
                    tooltip={
                      cachedMode
                        ? t('ws.cached_tool_tooltip')
                        : liveToolsEnabled
                          ? t('nav.portscan')
                          : t('portscan.offline')
                    }
                    data-testid="site-nav-portscan"
                    onClick={() => switchTab('portscan')}
                  >
                    <HugeiconsIcon icon={Radar01Icon} strokeWidth={2} />
                    <span>{t('nav.portscan')}</span>
                  </SidebarMenuButton>
                  {cachedMode && (cacheSummary?.port_scans ?? 0) > 0 && (
                    <SidebarMenuBadge data-testid="site-nav-portscan-cache-count">
                      {cacheSummary?.port_scans}
                    </SidebarMenuBadge>
                  )}
                </SidebarMenuItem>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    isActive={!gateActive && tab === 'procnet'}
                    aria-current={!gateActive && tab === 'procnet' ? 'page' : undefined}
                    disabled={!liveToolsEnabled}
                    tooltip={
                      cachedMode
                        ? t('ws.cached_tool_tooltip')
                        : liveToolsEnabled
                          ? t('nav.procnet')
                          : t('procnet.offline')
                    }
                    data-testid="site-nav-procnet"
                    onClick={() => switchTab('procnet')}
                  >
                    <HugeiconsIcon icon={CpuIcon} strokeWidth={2} />
                    <span>{t('nav.procnet')}</span>
                  </SidebarMenuButton>
                  {cachedMode && (cacheSummary?.proc_net ?? 0) > 0 && (
                    <SidebarMenuBadge data-testid="site-nav-procnet-cache-count">
                      {cacheSummary?.proc_net}
                    </SidebarMenuBadge>
                  )}
                </SidebarMenuItem>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    isActive={!gateActive && tab === 'http_repeater'}
                    aria-current={!gateActive && tab === 'http_repeater' ? 'page' : undefined}
                    disabled={!liveToolsEnabled}
                    tooltip={
                      cachedMode
                        ? t('ws.cached_tool_tooltip')
                        : liveToolsEnabled
                          ? t('nav.http_repeater')
                          : t('repeater.offline')
                    }
                    data-testid="site-nav-http-repeater"
                    onClick={() => switchTab('http_repeater')}
                  >
                    <HugeiconsIcon icon={Globe02Icon} strokeWidth={2} />
                    <span>{t('nav.http_repeater')}</span>
                  </SidebarMenuButton>
                  {cachedMode && (cacheSummary?.http_repeater ?? 0) > 0 && (
                    <SidebarMenuBadge data-testid="site-nav-repeater-cache-count">
                      {cacheSummary?.http_repeater}
                    </SidebarMenuBadge>
                  )}
                </SidebarMenuItem>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    isActive={!gateActive && tab === 'plugins'}
                    aria-current={!gateActive && tab === 'plugins' ? 'page' : undefined}
                    disabled={!liveToolsEnabled}
                    tooltip={cachedMode ? t('ws.cached_tool_tooltip') : t('nav.plugins')}
                    data-testid="site-nav-plugins"
                    onClick={() => switchTab('plugins')}
                  >
                    <HugeiconsIcon icon={PuzzleIcon} strokeWidth={2} />
                    <span>{t('nav.plugins')}</span>
                  </SidebarMenuButton>
                  {cachedMode &&
                    ((cacheSummary?.plugin_actions ?? 0) > 0 || cacheSummary?.plugins_snapshot) && (
                      <SidebarMenuBadge data-testid="site-nav-plugins-cache-count">
                        {(cacheSummary?.plugin_actions ?? 0) > 0 ? cacheSummary?.plugin_actions : 1}
                      </SidebarMenuBadge>
                    )}
                </SidebarMenuItem>
              </SidebarMenu>
            </SidebarGroupContent>
          </SidebarGroup>

          {site && (
            <SidebarGroup className="mt-auto" data-scroll-group={t('nav.target')}>
              <SidebarGroupLabel>{t('nav.target')}</SidebarGroupLabel>
              <SidebarGroupContent>
                <div className="flex flex-col gap-2 px-2 py-1 text-[11px]">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-muted-foreground">{t('ws.target_runtime')}</span>
                    <span
                      className="truncate font-mono text-foreground"
                      data-testid="site-target-runtime"
                    >
                      {getRuntimeMeta(site.runtime, t).fullLabel}
                    </span>
                  </div>
                  <div className="flex flex-col gap-1">
                    <span className="text-muted-foreground">{t('ws.target_endpoint')}</span>
                    <TruncatedTooltip
                      className="font-mono text-foreground"
                      content={site.endpoint || t('common.not_configured')}
                      side="right"
                      data-testid="site-target-endpoint"
                    >
                      {site.endpoint || t('common.not_configured')}
                    </TruncatedTooltip>
                  </div>
                  {site.traffic_profile && (
                    <div className="flex flex-col gap-1" data-testid="site-target-traffic-profile">
                      <div className="flex items-center justify-between gap-2">
                        <span className="text-muted-foreground">{t('ws.target_profile')}</span>
                        {siteHasDrift && (
                          <TooltipLabel
                            content={t('sites.profile_drift_tooltip', {
                              active: shortContractHash(site.traffic_profile_hash),
                              deployed: shortContractHash(site.deployed_traffic_hash),
                            })}
                            side="right"
                            touchBehavior="tap"
                          >
                            <span
                              tabIndex={0}
                              className="rounded-sm bg-status-warn/15 px-1 py-1 text-[10px] font-medium text-status-warn outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                              data-testid="site-target-drift-badge"
                            >
                              {t('sites.profile_drift')}
                            </span>
                          </TooltipLabel>
                        )}
                      </div>
                      <TruncatedTooltip
                        className="font-medium text-foreground"
                        content={site.traffic_profile.name}
                        side="right"
                      >
                        {site.traffic_profile.name}
                      </TruncatedTooltip>
                      <span className="truncate font-mono text-[10px] text-muted-foreground">
                        {effectiveTrafficProtocol(site.traffic_profile) === 'ws'
                          ? 'WS'
                          : site.traffic_profile.request.method}{' '}
                        · {site.traffic_profile.request.carrier.type} →{' '}
                        {site.traffic_profile.response.carrier.type}
                      </span>
                      {(site.traffic_profile_hash || site.traffic_profile.hash) && (
                        <TooltipLabel
                          content={site.traffic_profile_hash || site.traffic_profile.hash}
                          side="right"
                          touchBehavior="tap"
                        >
                          <span
                            tabIndex={0}
                            className="truncate rounded-sm font-mono text-[10px] text-muted-foreground outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                          >
                            {t('ws.target_hash')}{' '}
                            {shortContractHash(
                              site.traffic_profile_hash || site.traffic_profile.hash
                            )}
                          </span>
                        </TooltipLabel>
                      )}
                    </div>
                  )}
                  {site.proxy_display && (
                    <div className="flex flex-col gap-1">
                      <span className="text-muted-foreground">{t('ws.target_proxy')}</span>
                      <TruncatedTooltip
                        className="font-mono text-foreground"
                        content={site.proxy_display}
                        side="right"
                        data-testid="site-target-proxy"
                      >
                        {site.proxy_display}
                      </TruncatedTooltip>
                    </div>
                  )}
                  {liveRttMs !== null && gateState === 'connected' && (
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-muted-foreground">RTT</span>
                      <span className="font-mono tabular-nums text-status-ok">{liveRttMs} ms</span>
                    </div>
                  )}
                </div>
              </SidebarGroupContent>
            </SidebarGroup>
          )}
        </SidebarContent>

        <SidebarFooter className="border-t border-sidebar-border/70">
          <SidebarMenu>
            <SidebarMenuItem>
              <SidebarMenuButton
                navSelectable={false}
                tooltip={t('nav.control_hub')}
                data-testid="focus-main-window-btn"
                onClick={() => focusControlHubWindow(workspace?.desktop_mode)}
              >
                <HugeiconsIcon icon={AppWindowIcon} strokeWidth={2} />
                <span>{t('nav.control_hub')}</span>
              </SidebarMenuButton>
            </SidebarMenuItem>
          </SidebarMenu>
        </SidebarFooter>
      </Sidebar>

      <PageScrollProvider>
        <WorkspacePageScrollBar enabled={!isViewportLocked} />
        <SidebarInset
          className={cn(
            'min-w-0 overflow-x-clip',
            isViewportLocked && 'h-[calc(100svh/var(--noone-css-zoom,1))] overflow-hidden'
          )}
          data-testid="site-workspace-window"
        >
          <header className="window-drag titlebar-inset-when-collapsed sticky top-0 z-10 flex h-12 shrink-0 items-center justify-between gap-3 border-b bg-background/95 px-4 backdrop-blur-xs transition-[padding] duration-250 ease-(--nav-ease)">
            <div className="flex min-w-0 items-center gap-3">
              <SidebarTrigger />
              <h1 className="truncate font-heading text-sm font-semibold">
                {gateState === 'probing'
                  ? t('ws.connecting')
                  : gateState === 'failed'
                    ? t('ws.connection_failed')
                    : tab === 'files' && filesSubView === 'transfers'
                      ? `${sectionTitles.files} / ${t('nav.transfers')}`
                      : sectionTitles[tab]}
                {site ? (
                  <span className="font-normal text-muted-foreground"> · {site.name}</span>
                ) : null}
              </h1>
            </div>

            <TooltipGroup side="bottom" sideOffset={4} className="flex shrink-0 items-center gap-3">
              {site && (
                <div className="hidden items-center gap-3 sm:flex">
                  {cachedMode && (
                    <span
                      className="text-xs font-medium text-status-warn"
                      data-testid="site-cached-badge"
                    >
                      {t('ws.cached_badge')}
                    </span>
                  )}
                  {siteHasDrift && (
                    <TooltipLabel
                      content={t('sites.profile_drift_tooltip', {
                        active: shortContractHash(site.traffic_profile_hash),
                        deployed: shortContractHash(site.deployed_traffic_hash),
                      })}
                      side="bottom"
                      touchBehavior="tap"
                    >
                      <span
                        tabIndex={0}
                        className="rounded-sm bg-status-warn/15 px-2 py-1 text-[10px] font-medium text-status-warn outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                        data-testid="site-header-drift-badge"
                      >
                        {t('sites.profile_drift')}
                      </span>
                    </TooltipLabel>
                  )}
                  {liveRttMs !== null && gateState === 'connected' && (
                    <span
                      className="font-mono text-xs tabular-nums text-status-ok"
                      data-testid="site-live-rtt"
                    >
                      {liveRttMs} ms
                    </span>
                  )}
                  {renderCapabilityBadges(site, t)}
                  {gateState === 'connected' &&
                    !site.archived_at &&
                    !isNativeWebSocketSite(site) &&
                    site.capabilities?.capabilities.memory_resident &&
                    (site.candidate_transports?.length ?? 0) > 0 &&
                    ((site.active_transport || 'unary_http') === 'unary_http' ? (
                      <Button
                        size="sm"
                        variant="outline"
                        data-testid="site-upgrade-transport-btn"
                        disabled={transportChanging}
                        onClick={async () => {
                          setTransportChanging(true);
                          try {
                            const result = await api.upgradeSiteTransport(site.id);
                            setSite(result.site);
                            postSyncMessage({ type: 'sites-changed', siteId: site.id });
                            pushToast(
                              t('ws.toast_transport_upgraded', { mode: result.active_transport }),
                              'success'
                            );
                          } catch (err) {
                            pushNotification({
                              title: t('ws.notif_transport_failed_title'),
                              body: formatErrorHint(err),
                              tone: 'error',
                              requiresDecision: true,
                              actions: [
                                {
                                  label: t('ws.connection_settings'),
                                  onClick: () => setSettingsOpen(true),
                                  primary: true,
                                },
                              ],
                            });
                          } finally {
                            setTransportChanging(false);
                          }
                        }}
                      >
                        {transportChanging ? t('ws.transport_changing') : t('ws.upgrade_transport')}
                      </Button>
                    ) : (
                      <Button
                        size="sm"
                        variant="outline"
                        data-testid="site-downgrade-transport-btn"
                        disabled={transportChanging}
                        onClick={async () => {
                          setTransportChanging(true);
                          try {
                            const result = await api.downgradeSiteTransport(site.id);
                            setSite(result.site);
                            postSyncMessage({ type: 'sites-changed', siteId: site.id });
                            pushToast(t('ws.toast_transport_downgraded'), 'success');
                          } catch (err) {
                            pushNotification({
                              title: t('ws.notif_transport_failed_title'),
                              body: formatErrorHint(err),
                              tone: 'error',
                              requiresDecision: true,
                              actions: [
                                {
                                  label: t('ws.connection_settings'),
                                  onClick: () => setSettingsOpen(true),
                                  primary: true,
                                },
                              ],
                            });
                          } finally {
                            setTransportChanging(false);
                          }
                        }}
                      >
                        {transportChanging
                          ? t('ws.transport_changing')
                          : t('ws.downgrade_transport')}
                      </Button>
                    ))}
                  {renderTLSBadge(site, t)}
                  {renderStatusBadge(site, t)}
                </div>
              )}
              <TooltipGroupStrip className="flex items-center gap-1">
                {site && !gateActive && !cachedMode && (
                  <TooltipLabel content={t('ws.switch_to_cached_tooltip')} side="bottom">
                    <Button
                      variant="ghost"
                      size="icon-sm"
                      aria-label={t('ws.switch_to_cached_tooltip')}
                      data-testid="site-enter-cached-btn"
                      onClick={() => handleEnterCachedMode(false)}
                    >
                      <HugeiconsIcon icon={Database01Icon} strokeWidth={2} />
                    </Button>
                  </TooltipLabel>
                )}
                {site && (
                  <TooltipLabel content={t('ws.settings_tooltip')} side="bottom">
                    <Button
                      variant="ghost"
                      size="icon-sm"
                      aria-label={t('ws.settings_tooltip')}
                      data-testid="site-settings-btn"
                      onClick={() => setSettingsOpen(true)}
                    >
                      <HugeiconsIcon icon={PencilEdit01Icon} strokeWidth={2} />
                    </Button>
                  </TooltipLabel>
                )}
                <TooltipLabel content={t('ws.refresh_tooltip')} side="bottom">
                  <Button
                    variant="ghost"
                    size="icon-sm"
                    aria-label={t('ws.refresh_tooltip')}
                    data-testid="site-refresh-status-btn"
                    disabled={refreshing}
                    onClick={() => void handleRefreshStatus()}
                  >
                    <HugeiconsIcon
                      icon={RefreshIcon}
                      strokeWidth={2}
                      className={cn(showRefreshSpin && 'animate-spin')}
                    />
                  </Button>
                </TooltipLabel>
                <NotificationBell />
              </TooltipGroupStrip>
            </TooltipGroup>
          </header>

          <div
            className={cn(
              'mx-auto flex w-full min-w-0 max-w-[1440px] flex-1 flex-col gap-6 px-6 py-6',
              isViewportLocked && 'min-h-0 gap-4 overflow-hidden py-4'
            )}
          >
            {loading ? (
              <div className="flex flex-col gap-4" data-testid="site-window-loading">
                <div className="grid grid-cols-1 gap-6 lg:grid-cols-2">
                  <Skeleton className="h-48 w-full" />
                  <Skeleton className="h-48 w-full" />
                </div>
              </div>
            ) : siteDeleted || !site || Boolean(loadErrorRaw) || Boolean(loadError) ? (
              siteDeleted ? (
                <EmptyState
                  size="page"
                  data-testid="site-window-error"
                  icon={{ name: 'globe', tone: 'neutral' }}
                  title={t('empty.ws_deleted')}
                  description={t('empty.ws_deleted_desc')}
                  actions={[
                    { label: t('empty.back_to_hub'), onClick: handleBackToHub, variant: 'primary' },
                  ]}
                />
              ) : !site && !loadErrorRaw ? (
                <EmptyState
                  size="page"
                  data-testid="site-window-error"
                  icon={{ name: 'globe', tone: 'neutral' }}
                  title={t('empty.ws_not_found', { id: siteId })}
                  actions={[
                    { label: t('empty.back_to_hub'), onClick: handleBackToHub, variant: 'primary' },
                  ]}
                />
              ) : (
                <FailedState
                  size="page"
                  data-testid="site-window-error"
                  error={classifiedLoadError ?? classifyError(loadError || 'unknown', locale)}
                  title={t('empty.ws_failed')}
                  onRetry={() => void fetchSite()}
                  retrying={loading || refreshing}
                  secondaryAction={{
                    label: t('empty.back_to_hub'),
                    onClick: handleBackToHub,
                    variant: 'ghost',
                  }}
                />
              )
            ) : gateState === 'probing' ? (
              /* Connection Intermediate Progress State */
              <div
                className="flex flex-1 items-center justify-center py-8"
                data-testid="site-connect-gate"
              >
                <div className="flex w-full max-w-lg flex-col gap-6">
                  <div className="flex items-baseline justify-between gap-3">
                    <div className="flex min-w-0 flex-col gap-1">
                      <div className="flex items-center gap-2 font-heading text-base font-semibold text-foreground">
                        <Spinner className="size-4 text-primary" />
                        {t('ws.connecting_to', { name: site.name })}
                      </div>
                      <div className="font-mono text-xs wrap-anywhere text-muted-foreground">
                        {site.endpoint}
                      </div>
                    </div>
                    <span className="shrink-0 font-mono text-xs tabular-nums text-muted-foreground">
                      {(probeElapsedMs / 1000).toFixed(1)}s
                    </span>
                  </div>

                  <Progress value={probeProgressPct} aria-label={t('ws.connecting')} />

                  <div className="flex flex-col gap-2">
                    {probeStages.map((st, idx) => (
                      <div
                        key={st.label}
                        className={cn(
                          'flex items-center gap-3 text-xs',
                          st.done
                            ? 'text-status-ok'
                            : st.active
                              ? 'font-medium text-foreground'
                              : 'text-muted-foreground'
                        )}
                      >
                        {st.done ? (
                          <HugeiconsIcon
                            icon={CheckmarkCircle02Icon}
                            strokeWidth={2}
                            className="size-3.5 shrink-0"
                          />
                        ) : st.active ? (
                          <Spinner className="size-3.5 shrink-0 text-primary" />
                        ) : (
                          <span className="inline-flex size-3.5 shrink-0 items-center justify-center font-mono text-[10px] text-muted-foreground">
                            {idx + 1}
                          </span>
                        )}
                        <span>{st.label}</span>
                      </div>
                    ))}
                  </div>

                  <div className="flex flex-wrap items-center justify-between gap-2 pt-2">
                    <div className="flex items-center gap-2">
                      <Button
                        size="sm"
                        variant="outline"
                        data-testid="gate-cancel-btn"
                        onClick={() => {
                          probeAbortRef.current?.abort();
                          setProbeError({
                            code: 'canceled',
                            message: t('ws.canceled_msg'),
                          });
                          setGateState('failed');
                        }}
                      >
                        {t('common.cancel')}
                      </Button>
                      <Button
                        size="sm"
                        variant="ghost"
                        onClick={() => {
                          probeAbortRef.current?.abort();
                          setSettingsOpen(true);
                        }}
                      >
                        {t('sites.settings')}
                      </Button>
                    </div>

                    <Button
                      size="sm"
                      data-testid="skip-to-cache-btn"
                      onClick={() => handleEnterCachedMode(true)}
                    >
                      <HugeiconsIcon
                        icon={Database01Icon}
                        strokeWidth={2}
                        data-icon="inline-start"
                      />
                      {hasCachedData
                        ? t('ws.cached_summary_total', { total: totalCachedRecords })
                        : t('ws.enter_cached_anytime')}
                    </Button>
                  </div>
                </div>
              </div>
            ) : gateState === 'failed' ? (
              /* Connection Failed Gate with Cached Offline Fallback */
              <div
                className="flex flex-1 flex-col items-center justify-center gap-3 pb-8"
                data-testid="site-connect-failed"
              >
                <FailedState
                  size="page"
                  className="min-h-0 flex-none grid-rows-none py-4"
                  error={effectiveGateError}
                  title={t('empty.ws_connect_failed', { name: site.name })}
                  reassurance={hasCachedData ? t('empty.ws_connect_failed_safe') : undefined}
                  onRetry={
                    isGateConfigError
                      ? undefined
                      : () =>
                          void runLiveProbe(site, {
                            targetTabOnSuccess: initialRouteFromUrl.current?.tab ?? 'diagnostics',
                            targetFilesViewOnSuccess:
                              initialRouteFromUrl.current?.filesView ?? 'browser',
                          })
                  }
                  retrying={false}
                  retryLabel={t('ws.retry_connection')}
                  retryTestId="gate-retry-btn"
                  primaryAction={
                    isGateConfigError
                      ? {
                          label: t('ws.connection_settings'),
                          onClick: () => setSettingsOpen(true),
                          variant: 'primary',
                          testId: 'gate-configure-btn',
                        }
                      : undefined
                  }
                  secondaryAction={{
                    label: hasCachedData ? t('ws.enter_cached') : t('ws.view_offline_diag'),
                    onClick: () => handleEnterCachedMode(false),
                    variant: 'ghost',
                    testId: 'enter-cached-mode-btn',
                  }}
                />
                {siteHasDrift && (
                  <Alert
                    className="w-full max-w-md border-status-warn/40 bg-status-warn/10"
                    data-testid="offline-drift-warning"
                  >
                    <HugeiconsIcon
                      icon={Alert02Icon}
                      strokeWidth={2}
                      className="text-status-warn"
                    />
                    <AlertDescription className="text-xs text-status-warn">
                      {t('ws.drift_offline_hint', {
                        active: shortContractHash(site.traffic_profile_hash),
                        deployed: shortContractHash(site.deployed_traffic_hash),
                      })}
                    </AlertDescription>
                  </Alert>
                )}
                <div className="flex flex-wrap items-center justify-center gap-3 text-xs text-muted-foreground">
                  {hasCachedData && (
                    <TooltipLabel
                      content={formatLocalDateTime(latestCachedAt)}
                      side="top"
                      touchBehavior="tap"
                    >
                      <span
                        tabIndex={0}
                        className="rounded-sm outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                      >
                        {t('ws.cached_summary_total', { total: totalCachedRecords })}
                        {latestCachedAt
                          ? ` · ${t('ws.last_synced', {
                              time: formatRelativeTime(latestCachedAt, locale),
                            })}`
                          : ''}
                      </span>
                    </TooltipLabel>
                  )}
                  {isGateConfigError ? (
                    <Button
                      type="button"
                      size="xs"
                      variant="link"
                      className="h-auto px-0"
                      data-testid="gate-retry-btn"
                      onClick={() =>
                        void runLiveProbe(site, {
                          targetTabOnSuccess: initialRouteFromUrl.current?.tab ?? 'diagnostics',
                          targetFilesViewOnSuccess:
                            initialRouteFromUrl.current?.filesView ?? 'browser',
                        })
                      }
                    >
                      {t('ws.retry_connection')}
                    </Button>
                  ) : (
                    <Button
                      type="button"
                      size="xs"
                      variant="link"
                      className="h-auto px-0"
                      data-testid="gate-configure-btn"
                      onClick={() => setSettingsOpen(true)}
                    >
                      {t('ws.connection_settings')}
                    </Button>
                  )}
                </div>
              </div>
            ) : (
              <>
                {!site.archived_at && !site.credential_bound && (
                  <Alert
                    className="shrink-0 border-status-warn/40"
                    data-testid="unbound-credential-banner"
                  >
                    <HugeiconsIcon
                      icon={Alert02Icon}
                      strokeWidth={2}
                      className="text-status-warn"
                    />
                    <AlertTitle>{t('modal.credential_binding_required')}</AlertTitle>
                    <AlertAction>
                      <div className="flex items-center gap-2">
                        <Button
                          size="xs"
                          data-testid="confirm-credential-btn"
                          disabled={confirmingBind}
                          onClick={handleConfirmCredentialInline}
                        >
                          {showConfirmBindSpinner && <Spinner data-icon="inline-start" />}
                          {t('modal.confirm_credential_binding')}
                        </Button>
                        <Button size="xs" variant="ghost" onClick={() => setSettingsOpen(true)}>
                          {t('sites.settings')}
                        </Button>
                      </div>
                    </AlertAction>
                  </Alert>
                )}

                {!site.archived_at && !site.endpoint && (
                  <Alert
                    className="shrink-0 border-primary/30 bg-primary/5"
                    data-testid="pending-deploy-banner"
                  >
                    <HugeiconsIcon icon={Link01Icon} strokeWidth={2} className="text-primary" />
                    <AlertTitle>{t('ws.endpoint_not_configured')}</AlertTitle>
                    <AlertAction>
                      <Button
                        size="xs"
                        data-testid="open-site-settings-cta"
                        onClick={() => setSettingsOpen(true)}
                      >
                        {t('ws.connection_settings')}
                      </Button>
                    </AlertAction>
                  </Alert>
                )}

                {cachedMode && (
                  <Alert
                    className="shrink-0 border-status-warn/40 bg-status-warn/5"
                    data-testid="cached-mode-banner"
                  >
                    <HugeiconsIcon
                      icon={Database01Icon}
                      strokeWidth={2}
                      className="text-status-warn"
                    />
                    <AlertTitle>
                      {t('ws.cached_mode_title')}
                      {latestCachedAt && (
                        <span className="ml-2 font-normal text-muted-foreground">
                          · {formatRelativeTime(latestCachedAt, locale)}
                        </span>
                      )}
                      {totalCachedRecords > 0 && (
                        <span className="ml-2 font-normal text-muted-foreground">
                          · {t('ws.cached_summary_total', { total: totalCachedRecords })}
                        </span>
                      )}
                      {reconnecting && (
                        <span className="ml-2 inline-flex items-center gap-1 font-normal text-muted-foreground">
                          <Spinner className="size-3" /> {t('ws.reconnecting')}
                        </span>
                      )}
                    </AlertTitle>
                    {(probeErrorInfo || siteHasDrift) && (
                      <AlertDescription className="flex flex-col gap-1">
                        {probeErrorInfo && (
                          <span>{formatErrorMessage(probeErrorInfo, locale)}</span>
                        )}
                        {siteHasDrift && (
                          <span className="text-status-warn">
                            {t('ws.drift_offline_hint', {
                              active: shortContractHash(site.traffic_profile_hash),
                              deployed: shortContractHash(site.deployed_traffic_hash),
                            })}
                          </span>
                        )}
                      </AlertDescription>
                    )}
                    <AlertAction>
                      <div className="flex items-center gap-2">
                        <Button
                          size="xs"
                          data-testid="cached-reconnect-btn"
                          disabled={reconnecting}
                          onClick={() => runLiveProbe(site, { background: true })}
                        >
                          {showReconnectSpinner ? (
                            <Spinner data-icon="inline-start" />
                          ) : (
                            <HugeiconsIcon
                              icon={Wifi01Icon}
                              strokeWidth={2}
                              data-icon="inline-start"
                            />
                          )}
                          {t('ws.reconnect')}
                        </Button>
                        <Button size="xs" variant="ghost" onClick={() => setSettingsOpen(true)}>
                          {t('sites.settings')}
                        </Button>
                      </div>
                    </AlertAction>
                  </Alert>
                )}

                {gateState === 'connected' && runtimeMismatchError && (
                  <Alert
                    className="shrink-0 border-status-warn/40 bg-status-warn/5"
                    data-testid="runtime-mismatch-banner"
                  >
                    <HugeiconsIcon
                      icon={Alert02Icon}
                      strokeWidth={2}
                      className="text-status-warn"
                    />
                    <AlertTitle>{t('ws.runtime_mismatch_banner_title')}</AlertTitle>
                    <AlertDescription className="flex flex-col gap-1 text-xs">
                      <span>
                        {t('ws.runtime_mismatch_banner_desc', {
                          expected: getRuntimeMeta(site.runtime, t).label,
                          reported: reportedRuntime,
                        })}
                      </span>
                      <span className="text-muted-foreground">{runtimeMismatchError.nextStep}</span>
                    </AlertDescription>
                    <AlertAction>
                      <Button size="xs" variant="outline" onClick={() => setSettingsOpen(true)}>
                        {t('ws.connection_settings')}
                      </Button>
                    </AlertAction>
                  </Alert>
                )}

                <div
                  key={tab}
                  className={cn(
                    'noone-view-enter flex flex-1 flex-col gap-6',
                    isViewportLocked && 'min-h-0 overflow-hidden'
                  )}
                >
                  <RouteErrorBoundary
                    resetKey={`${site.id}:${tab}:${filesSubView}`}
                    onGoHome={() => switchTab('diagnostics', false)}
                  >
                    <Suspense fallback={<WorkspaceViewLoading />}>
                      {tab === 'diagnostics' && (
                        <DiagnosticsView
                          key={site.id}
                          site={site}
                          offlineCachedMode={cachedMode}
                          onRefreshSites={handleSiteMutated}
                          onLatestSnapshotLoaded={setLatestSnapData}
                          onOpenPathInFiles={
                            canUseFileManager(site, cachedMode) ? handleOpenPathInFiles : undefined
                          }
                        />
                      )}
                      {tab === 'files' && (
                        <FileManagerView
                          key={site.id}
                          site={site}
                          offlineCachedMode={cachedMode}
                          initialPathTarget={fileNavTarget}
                          defaultPath={defaultWorkingDir}
                          lastPath={lastFileManagerPath}
                          onPathChange={setLastFileManagerPath}
                          onEditorDirtyChange={handleFileEditorDirtyChange}
                          fileRoots={fileRoots}
                          quickPaths={quickPaths}
                          onReconnect={handleReconnect}
                          reconnecting={reconnecting}
                          onOpenSettings={() => setSettingsOpen(true)}
                          onBackToDiagnostics={() => switchTab('diagnostics')}
                          onConfirmCredential={handleConfirmCredentialInline}
                          confirmingCredential={confirmingBind}
                          transfers={transfers}
                          subView={filesSubView}
                          onSubViewChange={handleFilesSubViewChange}
                        />
                      )}
                      {tab === 'terminal' && (
                        <TerminalView
                          key={site.id}
                          site={site}
                          offlineCachedMode={cachedMode}
                          defaultCwd={defaultTerminalCwd}
                          osFamily={latestSnapData?.host?.os_family}
                          onOpenPathInFiles={
                            canUseFileManager(site, cachedMode) ? handleOpenPathInFiles : undefined
                          }
                          onOpenSettings={() => setSettingsOpen(true)}
                          onBackToDiagnostics={() => switchTab('diagnostics')}
                          onReconnect={handleReconnect}
                          reconnecting={reconnecting}
                          session={terminalSession}
                          onSessionChange={setTerminalSession}
                        />
                      )}
                      {tab === 'portscan' && (
                        <PortScanView
                          key={site.id}
                          site={site}
                          offlineCachedMode={cachedMode}
                          suggestedTargets={latestSnapData?.network?.local_ips}
                          onOpenSettings={() => setSettingsOpen(true)}
                          onOpenPresetSettings={() =>
                            void focusControlHubWindow(workspace?.desktop_mode, {
                              tab: 'settings',
                              settingsTab: 'portscan',
                            })
                          }
                          onBackToDiagnostics={() => switchTab('diagnostics')}
                          onReconnect={handleReconnect}
                          reconnecting={reconnecting}
                        />
                      )}
                      {tab === 'procnet' && (
                        <ProcNetView
                          key={site.id}
                          site={site}
                          offlineCachedMode={cachedMode}
                          onOpenSettings={() => setSettingsOpen(true)}
                          onOpenTagSettings={() =>
                            void focusControlHubWindow(workspace?.desktop_mode, {
                              tab: 'settings',
                              settingsTab: 'process_tags',
                            })
                          }
                          onBackToDiagnostics={() => switchTab('diagnostics')}
                          onReconnect={handleReconnect}
                          reconnecting={reconnecting}
                        />
                      )}
                      {tab === 'http_repeater' && (
                        <HttpRepeaterView
                          key={site.id}
                          site={site}
                          offlineCachedMode={cachedMode}
                          onOpenSettings={() => setSettingsOpen(true)}
                          onBackToDiagnostics={() => switchTab('diagnostics')}
                          onReconnect={handleReconnect}
                          reconnecting={reconnecting}
                        />
                      )}
                      {tab === 'plugins' && (
                        <PluginsView
                          key={site.id}
                          site={site}
                          offlineCachedMode={cachedMode}
                          onOpenSettings={() => setSettingsOpen(true)}
                          onBackToDiagnostics={() => switchTab('diagnostics')}
                          onReconnect={handleReconnect}
                          reconnecting={reconnecting}
                        />
                      )}
                    </Suspense>
                  </RouteErrorBoundary>
                </div>
              </>
            )}
          </div>
        </SidebarInset>
      </PageScrollProvider>

      {site && (
        <SiteConfigModal
          open={settingsOpen}
          onOpenChange={setSettingsOpen}
          site={site}
          groups={groups}
          onOpenProxyPresetsSettings={() =>
            void focusControlHubWindow(workspace?.desktop_mode, {
              tab: 'settings',
              settingsTab: 'proxy_presets',
            })
          }
          onUpdated={async (updated, options) => {
            setSite(updated);
            postSyncMessage({ type: 'sites-changed', siteId: updated.id });
            if (options?.skipAutoProbe) {
              return;
            }
            if (
              updated.status === 'connected' &&
              (gateState === 'failed' || gateState === 'cached')
            ) {
              setGateState('connected');
              gateStateRef.current = 'connected';
            } else if (
              !updated.archived_at &&
              Boolean(updated.endpoint) &&
              updated.credential_bound &&
              (gateState === 'failed' ||
                gateState === 'cached' ||
                updated.status === 'pending_deploy')
            ) {
              void runLiveProbe(updated, { background: false });
            }
          }}
        />
      )}
      <AlertDialog
        open={pendingTabSwitch !== null}
        onOpenChange={(open) => {
          if (!open) setPendingTabSwitch(null);
        }}
      >
        <AlertDialogContent data-testid="ws-unsaved-tab-modal">
          <AlertDialogHeader>
            <AlertDialogTitle>{t('fm.discard_title')}</AlertDialogTitle>
            <AlertDialogDescription>
              {t('fm.discard_desc', { path: fileEditorDirtyRef.current.path })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel
              data-testid="ws-unsaved-keep-btn"
              onClick={() => setPendingTabSwitch(null)}
            >
              {t('fm.keep_editing')}
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              data-testid="ws-unsaved-discard-btn"
              onClick={() => {
                const next = pendingTabSwitch;
                setPendingTabSwitch(null);
                fileEditorDirtyRef.current = { dirty: false, path: '' };
                if (next) commitSwitchTab(next.tab, true, next.filesView);
              }}
            >
              {t('fm.discard_changes')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
      <Toaster />
      <NotificationHost />
    </SidebarProvider>
  );
}
