import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Activity01Icon,
  Alert02Icon,
  AlertCircleIcon,
  AppWindowIcon,
  ArrowDataTransferVerticalIcon,
  CheckmarkCircle02Icon,
  CommandLineIcon,
  Database01Icon,
  Folder01Icon,
  GithubIcon,
  Link01Icon,
  PencilEdit01Icon,
  PuzzleIcon,
  RefreshIcon,
  Wifi01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { ApiError, api, classifyError, formatErrorHint, formatErrorMessage, runtimesMatch } from '@/api';
import { DiagnosticsView } from '@/components/DiagnosticsView';
import { ErrorFeedbackPanel } from '@/components/ErrorFeedbackPanel';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { useSiteTransfers } from '@/hooks/useSiteTransfers';
import { FileManagerView } from '@/components/FileManagerView';
import { FileTransfersView } from '@/components/FileTransfersView';
import { LocaleSwitcher } from '@/components/LocaleSwitcher';
import { PluginsView } from '@/components/PluginsView';
import { SiteConfigModal } from '@/components/SiteConfigModal';
import { renderStatusBadge, renderTLSBadge } from '@/components/sites/siteBadges';
import {
  TerminalView,
  createInitialTerminalSession,
  type TerminalSessionState,
} from '@/components/TerminalView';
import { ThemeSwitcher } from '@/components/ThemeSwitcher';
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
import { listCachedDirs } from '@/lib/fsCache';
import { useI18n, type TranslateFn } from '@/lib/i18n';
import { getRuntimeMeta } from '@/lib/runtimeMeta';
import { formatLocalDateTime, formatRelativeTime } from '@/lib/time';
import { hasTrafficProfileDrift, shortContractHash } from '@/lib/trafficProfile';
import {
  buildSiteWindowUrl,
  focusControlHubWindow,
  postSyncMessage,
  subscribeSyncMessages,
  useSyncedTheme,
} from '@/lib/windowSync';
import type { Site, SiteGroup, SiteTab, WorkspaceInfo } from '@/types';

interface Props {
  siteId: string;
}

type GateState = 'none' | 'probing' | 'connected' | 'failed' | 'cached';

function canUseFileManager(site: Site | null, cachedMode: boolean, cachedDirCount: number): boolean {
  if (!site) return false;
  if (site.archived_at) return false;
  if (site.runtime === 'asp') return false;
  if (!site.endpoint || !site.credential_bound) return false;
  if (site.status === 'pending_deploy') return false;
  if (cachedMode) {
    return cachedDirCount > 0;
  }
  return true;
}

function fileManagerDisabledReason(
  site: Site | null,
  cachedMode: boolean,
  cachedDirCount: number,
  t: TranslateFn
): string {
  if (!site) return t('ws.fm_loading');
  if (site.archived_at) return t('ws.fm_archived');
  if (site.runtime === 'asp') return t('ws.fm_asp_unsupported');
  if (!site.credential_bound) return t('ws.fm_need_rebind');
  if (!site.endpoint || site.status === 'pending_deploy') {
    return t('ws.fm_need_connect');
  }
  if (cachedMode && cachedDirCount === 0) {
    return t('ws.fm_no_cached_dirs');
  }
  return cachedMode ? t('ws.fm_cached_title') : t('nav.files');
}

function canUseLiveTools(site: Site | null, cachedMode: boolean): boolean {
  if (!site) return false;
  if (site.archived_at || cachedMode) return false;
  if (!site.endpoint || !site.credential_bound) return false;
  if (site.status === 'pending_deploy') return false;
  return true;
}

function parseInitialTab(): SiteTab | null {
  const raw = new URLSearchParams(window.location.search).get('tab');
  if (
    raw === 'diagnostics' ||
    raw === 'files' ||
    raw === 'transfers' ||
    raw === 'terminal' ||
    raw === 'plugins'
  ) {
    return raw;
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

export interface QuickPathBookmark {
  label: string;
  path: string;
}

function extractQuickPaths(
  snap: SysInfoSnapshotData | null,
  t: TranslateFn
): QuickPathBookmark[] {
  if (!snap?.filesystem) return [];
  const fs = snap.filesystem;
  const seen = new Set<string>();
  const out: QuickPathBookmark[] = [];
  const add = (label: string, p?: string) => {
    const clean = p?.trim();
    if (!clean || seen.has(clean)) return;
    seen.add(clean);
    out.push({ label, path: clean });
  };
  add(t('ws.quick_app_root'), fs.app_root);
  add(t('ws.quick_working_dir'), fs.working_dir);
  add(t('ws.quick_temp_dir'), fs.temp_dir);
  for (const dir of fs.known_log_dirs || []) {
    add(t('ws.quick_log_dir', { name: dir.split('/').filter(Boolean).pop() || dir }), dir);
  }
  return out;
}

export function SiteWorkspaceWindow({ siteId }: Props) {
  const initialTabFromUrl = useRef<SiteTab | null>(parseInitialTab());
  const [site, setSite] = useState<Site | null>(null);
  const [groups, setGroups] = useState<SiteGroup[]>([]);
  const [workspace, setWorkspace] = useState<WorkspaceInfo | null>(null);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const showRefreshSpin = useDelayedLoading(refreshing);
  const [loadError, setLoadError] = useState('');
  const [tab, setTab] = useState<SiteTab>(() => initialTabFromUrl.current ?? 'diagnostics');
  const tabRef = useRef<SiteTab>(tab);
  tabRef.current = tab;
  const [settingsOpen, setSettingsOpen] = useState(false);
  const { resolvedDark, setThemeMode } = useSyncedTheme();
  const { t, locale } = useI18n();

  // Connection intermediate state & offline cached mode
  const [gateState, setGateState] = useState<GateState>('none');
  const [probeElapsedMs, setProbeElapsedMs] = useState(0);
  const [probeError, setProbeError] = useState<{ code: string; message: string; status?: number } | null>(null);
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
  const [pendingTabSwitch, setPendingTabSwitch] = useState<SiteTab | null>(null);
  const fileEditorDirtyRef = useRef<{ dirty: boolean; path: string }>({ dirty: false, path: '' });
  const deletedRef = useRef(false);
  const [latestSnapData, setLatestSnapData] = useState<SysInfoSnapshotData | null>(null);

  useEffect(() => {
    deletedRef.current = false;
    setLastFileManagerPath('');
    setTerminalSession(createInitialTerminalSession());
    setPendingTabSwitch(null);
    fileEditorDirtyRef.current = { dirty: false, path: '' };
  }, [siteId]);

  const handleFileEditorDirtyChange = useCallback((dirty: boolean, activeFilePath: string) => {
    fileEditorDirtyRef.current = { dirty, path: activeFilePath };
  }, []);

  const commitSwitchTab = useCallback(
    (next: SiteTab, fromUser = true) => {
      if (fromUser) {
        userSwitchedTabRef.current = true;
      }
      setTab(next);
      try {
        window.history.replaceState(null, '', buildSiteWindowUrl(siteId, next));
      } catch {
        // ignore history API errors
      }
    },
    [siteId]
  );

  const switchTab = useCallback(
    (next: SiteTab, fromUser = true) => {
      if (fromUser && tabRef.current === 'files' && next !== 'files' && fileEditorDirtyRef.current.dirty) {
        setPendingTabSwitch(next);
        return;
      }
      commitSwitchTab(next, fromUser);
    },
    [commitSwitchTab]
  );

  const runLiveProbe = useCallback(
    async (
      targetSite: Site,
      options: { background?: boolean; targetTabOnSuccess?: SiteTab } = {}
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
          switchTab(options.targetTabOnSuccess, false);
        }
        postSyncMessage({ type: 'sites-changed', siteId: targetSite.id });
        if (options.background) {
          pushToast(t('ws.toast_reconnected', { name: updatedSite.name, rtt }), 'success');
        }
      } catch (err) {
        if (ctrl.signal.aborted || probeAbortRef.current !== ctrl) return;
        const code = err instanceof ApiError ? err.code : 'connection_failed';
        const rawMessage = err instanceof Error ? err.message : String(err);
        const status = err instanceof ApiError ? err.status : 0;
        const message = formatErrorHint(err, locale);
        setProbeError({ code, message: rawMessage, status });
        setReconnecting(false);
        try {
          const latest = await api.getSite(targetSite.id);
          if (probeAbortRef.current === ctrl) {
            setSite(latest.site);
            postSyncMessage({ type: 'sites-changed', siteId: targetSite.id });
          }
        } catch {
          // keep current site info
        }
        if (options.background) {
          pushToast(t('ws.toast_reconnect_failed', { message }), 'error', 4500);
        } else {
          setGateState('failed');
          gateStateRef.current = 'failed';
        }
      }
    },
    [locale, switchTab, t]
  );

  const fetchSite = useCallback(
    async (silent = false) => {
      if (deletedRef.current) return;
      const seq = ++fetchSeqRef.current;
      if (!silent) setRefreshing(true);
      try {
        const [siteRes, wsRes, grpRes] = await Promise.all([
          api.getSite(siteId),
          api.getWorkspace(),
          api.listGroups().catch(() => ({ groups: [] as SiteGroup[] })),
        ]);
        if (seq !== fetchSeqRef.current) return;
        lastFetchAtRef.current = Date.now();
        const loaded = siteRes.site;
        setSite(loaded);
        setGroups(grpRes.groups || []);
        setWorkspace(wsRes);
        setLoadError('');

        const shouldRunInitialGate =
          !initialProbeDoneRef.current &&
          !loaded.archived_at &&
          Boolean(loaded.endpoint) &&
          loaded.credential_bound;

        if (!initialProbeDoneRef.current) {
          initialProbeDoneRef.current = true;
          if (shouldRunInitialGate) {
            const desiredTab = initialTabFromUrl.current ?? 'diagnostics';
            runLiveProbe(loaded, { targetTabOnSuccess: desiredTab });
            return;
          }
        }

        const isCached = gateStateRef.current === 'cached';
        const filesOk = canUseFileManager(loaded, isCached, isCached ? listCachedDirs(loaded.id).length : 0);
        const liveOk = canUseLiveTools(loaded, isCached);
        setTab((curr) => {
          if (
            (curr === 'files' && !filesOk) ||
            (curr === 'transfers' && (!liveOk || loaded.runtime === 'asp')) ||
            (curr === 'terminal' && (!liveOk || loaded.runtime === 'asp')) ||
            (curr === 'plugins' && !liveOk)
          ) {
            try {
              window.history.replaceState(null, '', buildSiteWindowUrl(siteId, 'diagnostics'));
            } catch {
              // ignore
            }
            return 'diagnostics';
          }
          return curr;
        });
      } catch (err) {
        if (seq !== fetchSeqRef.current) return;
        setLoadError(formatErrorHint(err));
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
    fetchSite(false);
    return () => {
      // Invalidate in-flight fetches & probes on unmount or StrictMode remount so
      // a stale mount can never leave gateState stuck in 'probing'.
      fetchSeqRef.current++;
      probeAbortRef.current?.abort();
      probeAbortRef.current = null;
    };
  }, [fetchSite, siteId]);

  useEffect(() => {
    if (site) {
      document.title = `${site.name} [${getRuntimeMeta(site.runtime, t).label}] — NoOne`;
    } else {
      document.title = t('ws.window_title_fallback');
    }
  }, [site, t]);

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
        setLoadError(t('ws.site_deleted_error'));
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
      const detail = (ev as CustomEvent<{ tab?: SiteTab }>).detail;
      if (
        detail?.tab === 'diagnostics' ||
        detail?.tab === 'files' ||
        detail?.tab === 'transfers' ||
        detail?.tab === 'terminal' ||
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
  }, [fetchSite, siteId, switchTab]);

  const cachedMode = gateState === 'cached';
  const gateActive = gateState === 'probing' || gateState === 'failed';
  const cachedDirCount = useMemo(
    () => (site ? listCachedDirs(site.id).length : 0),
    [site?.id, gateState, tab]
  );
  const hasCachedData = Boolean(site && (site.snapshot_count > 0 || cachedDirCount > 0));

  const filesEnabled = !gateActive && canUseFileManager(site, cachedMode, cachedDirCount);
  const filesTooltip = fileManagerDisabledReason(site, cachedMode, cachedDirCount, t);
  const liveToolsEnabled = !gateActive && canUseLiveTools(site, cachedMode);
  const transfersEnabled = liveToolsEnabled && site?.runtime !== 'asp';
  const terminalEnabled = liveToolsEnabled && site?.runtime !== 'asp';
  const transfers = useSiteTransfers(
    site,
    cachedMode || gateActive,
    useCallback(() => switchTab('transfers'), [switchTab])
  );
  const quickPaths = useMemo(() => extractQuickPaths(latestSnapData, t), [latestSnapData, t]);
  const defaultTerminalCwd =
    latestSnapData?.filesystem?.working_dir || latestSnapData?.filesystem?.app_root || '';

  const handleOpenPathInFiles = useCallback(
    (remotePath: string) => {
      if (!canUseFileManager(site, cachedMode, cachedDirCount)) return;
      setFileNavTarget({ path: remotePath, nonce: Date.now() });
      switchTab('files');
    },
    [cachedDirCount, cachedMode, site, switchTab]
  );

  function handleEnterCachedMode(keepProbingInBackground = false) {
    if (!keepProbingInBackground) {
      probeAbortRef.current?.abort();
    } else {
      setReconnecting(true);
    }
    gateStateRef.current = 'cached';
    setGateState('cached');
    switchTab('diagnostics');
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
    transfers: t('nav.transfers'),
    terminal: t('nav.terminal'),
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
  const probeErrorInfo = useMemo(() => {
    if (probeError) return classifyError(probeError, locale);
    if (site?.last_error) return classifyError(site.last_error, locale);
    return null;
  }, [locale, probeError, site?.last_error]);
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

  return (
    <SidebarProvider>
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
          <div className="px-4 pb-1.5 pt-1">
            <div className="flex flex-col gap-0.5">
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
                  {site ? site.name : t('common.loading')}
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

          <SidebarGroup>
            <SidebarGroupLabel>{t('nav.site')}</SidebarGroupLabel>
            <SidebarGroupContent>
              <SidebarMenu>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    isActive={!gateActive && tab === 'diagnostics'}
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
                    disabled={!filesEnabled}
                    tooltip={filesTooltip}
                    data-testid="site-nav-files"
                    onClick={() => switchTab('files')}
                  >
                    <HugeiconsIcon icon={Folder01Icon} strokeWidth={2} />
                    <span>{t('nav.files')}</span>
                  </SidebarMenuButton>
                </SidebarMenuItem>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    isActive={!gateActive && tab === 'transfers'}
                    disabled={!transfersEnabled}
                    tooltip={
                      site?.runtime === 'asp'
                        ? t('ws.fm_asp_unsupported')
                        : cachedMode
                        ? t('ws.transfers_disabled_cached')
                        : t('ws.transfers_title')
                    }
                    data-testid="site-nav-transfers"
                    onClick={() => switchTab('transfers')}
                  >
                    <HugeiconsIcon icon={ArrowDataTransferVerticalIcon} strokeWidth={2} />
                    <span>{t('nav.transfers')}</span>
                  </SidebarMenuButton>
                  {(transfers.summary.active > 0 || transfers.summary.total > 0) && (
                    <SidebarMenuBadge
                      data-testid="site-nav-transfers-badge"
                      className={cn(
                        transfers.summary.active > 0 && 'bg-primary/15 text-primary font-semibold'
                      )}
                    >
                      {transfers.summary.active > 0
                        ? transfers.summary.active
                        : transfers.summary.total}
                    </SidebarMenuBadge>
                  )}
                </SidebarMenuItem>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    isActive={!gateActive && tab === 'terminal'}
                    disabled={!terminalEnabled}
                    tooltip={
                      site?.runtime === 'asp'
                        ? t('term.unsupported')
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
                </SidebarMenuItem>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    isActive={!gateActive && tab === 'plugins'}
                    disabled={!liveToolsEnabled}
                    tooltip={t('nav.plugins')}
                    data-testid="site-nav-plugins"
                    onClick={() => switchTab('plugins')}
                  >
                    <HugeiconsIcon icon={PuzzleIcon} strokeWidth={2} />
                    <span>{t('nav.plugins')}</span>
                  </SidebarMenuButton>
                </SidebarMenuItem>
              </SidebarMenu>
            </SidebarGroupContent>
          </SidebarGroup>

          {site && (
            <SidebarGroup className="mt-auto">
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
                  <div className="flex flex-col gap-0.5">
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
                    <div className="flex flex-col gap-0.5" data-testid="site-target-traffic-profile">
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
                              className="rounded-sm bg-status-warn/15 px-1 py-0.5 text-[10px] font-medium text-status-warn outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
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
                        {site.traffic_profile.request.method} ·{' '}
                        {site.traffic_profile.request.carrier.type} →{' '}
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
                            className="truncate rounded-xs font-mono text-[10px] text-muted-foreground outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                          >
                            {t('ws.target_hash')}{' '}
                            {shortContractHash(site.traffic_profile_hash || site.traffic_profile.hash)}
                          </span>
                        </TooltipLabel>
                      )}
                    </div>
                  )}
                  {site.proxy_display && (
                    <div className="flex flex-col gap-0.5">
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

      <SidebarInset
        className={cn(
          'min-w-0 overflow-x-clip',
          (tab === 'files' || tab === 'transfers') && !gateActive && 'h-svh overflow-hidden'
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
                      className="rounded-sm bg-status-warn/15 px-1.5 py-0.5 text-[10px] font-medium text-status-warn outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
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
                {renderTLSBadge(site, t)}
                {renderStatusBadge(site, t)}
              </div>
            )}
            <TooltipGroupStrip className="flex items-center gap-0.5">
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
                  disabled={refreshing}
                  onClick={() => fetchSite(false)}
                >
                  <HugeiconsIcon
                    icon={RefreshIcon}
                    strokeWidth={2}
                    className={cn(showRefreshSpin && 'animate-spin')}
                  />
                </Button>
              </TooltipLabel>
              <LocaleSwitcher />
              <ThemeSwitcher resolvedDark={resolvedDark} onChange={setThemeMode} />
              <TooltipLabel content="GitHub" side="bottom">
                <a
                  href="https://github.com/ReaJason/No-One"
                  target="_blank"
                  rel="noreferrer"
                  aria-label="GitHub"
                  data-testid="github-link"
                  className="window-no-drag inline-flex size-7 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-muted hover:text-foreground"
                >
                  <HugeiconsIcon icon={GithubIcon} strokeWidth={2} className="size-4" />
                </a>
              </TooltipLabel>
            </TooltipGroupStrip>
          </TooltipGroup>
        </header>

        <div
          className={cn(
            'mx-auto flex w-full min-w-0 max-w-[1440px] flex-1 flex-col gap-6 px-6 py-6',
            (tab === 'files' || tab === 'transfers') && !gateActive && 'min-h-0 overflow-hidden'
          )}
        >
          {loading ? (
            <div className="flex flex-col gap-4" data-testid="site-window-loading">
              <div className="grid grid-cols-1 gap-6 lg:grid-cols-2">
                <Skeleton className="h-48 w-full" />
                <Skeleton className="h-48 w-full" />
              </div>
            </div>
          ) : loadError || !site ? (
            <Alert variant="destructive" data-testid="site-window-error">
              <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
              <AlertTitle>{t('ws.unable_load')}</AlertTitle>
              <AlertDescription className="flex flex-col gap-3">
                <span>{loadError || t('ws.not_found', { id: siteId })}</span>
                <div className="flex items-center gap-2">
                  <Button size="xs" variant="outline" onClick={() => fetchSite(false)}>
                    {t('common.retry')}
                  </Button>
                  <Button
                    size="xs"
                    onClick={() => focusControlHubWindow(workspace?.desktop_mode)}
                  >
                    {t('nav.control_hub')}
                  </Button>
                </div>
              </AlertDescription>
            </Alert>
          ) : gateState === 'probing' ? (
            /* Connection Intermediate Progress State */
            <div className="flex flex-1 items-center justify-center py-12" data-testid="site-connect-gate">
              <div className="flex w-full max-w-lg flex-col gap-5">
                <div className="flex items-baseline justify-between gap-3">
                  <div className="flex min-w-0 flex-col gap-1">
                    <div className="flex items-center gap-2 font-heading text-base font-semibold text-foreground">
                      <Spinner className="size-4 text-primary" />
                      {t('ws.connecting_to', { name: site.name })}
                    </div>
                    <div className="font-mono text-xs break-all text-muted-foreground">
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
                        'flex items-center gap-2.5 text-xs',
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

                  {hasCachedData && (
                    <Button
                      size="sm"
                      data-testid="skip-to-cache-btn"
                      onClick={() => handleEnterCachedMode(true)}
                    >
                      <HugeiconsIcon icon={Database01Icon} strokeWidth={2} data-icon="inline-start" />
                      {t('ws.view_cached_count', { count: site.snapshot_count })}
                    </Button>
                  )}
                </div>
              </div>
            </div>
          ) : gateState === 'failed' ? (
            /* Connection Failed Gate with Cached Offline Fallback */
            <div className="flex flex-1 items-center justify-center py-12" data-testid="site-connect-failed">
              <div className="flex w-full max-w-lg flex-col gap-5">
                <div className="flex flex-col gap-1">
                  <div className="flex items-center justify-between gap-2">
                    <span className="flex items-center gap-2 font-heading text-base font-semibold text-destructive">
                      <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} className="size-4" />
                      {t('ws.failed_title', { name: site.name })}
                    </span>
                    {probeErrorInfo && (
                      <span
                        className="rounded-sm bg-destructive/10 px-2 py-0.5 text-[11px] font-medium text-destructive"
                        data-testid="connection-error-category"
                      >
                        {probeErrorInfo.title}
                      </span>
                    )}
                  </div>
                  <div className="font-mono text-xs break-all text-muted-foreground">
                    {site.endpoint}
                    {site.proxy_display
                      ? ` · ${t('ws.via_proxy', { proxy: site.proxy_display })}`
                      : ''}
                  </div>
                </div>

                {probeErrorInfo && <ErrorFeedbackPanel error={probeErrorInfo} />}

                {siteHasDrift && (
                  <Alert
                    className="border-status-warn/40 bg-status-warn/10"
                    data-testid="offline-drift-warning"
                  >
                    <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="text-status-warn" />
                    <AlertDescription className="text-xs text-status-warn">
                      {t('ws.drift_offline_hint', {
                        active: shortContractHash(site.traffic_profile_hash),
                        deployed: shortContractHash(site.deployed_traffic_hash),
                      })}
                    </AlertDescription>
                  </Alert>
                )}

                <div className="flex flex-wrap items-center justify-between gap-3 pt-1">
                  {hasCachedData ? (
                    <div className="flex flex-col gap-0.5 text-xs">
                      <span className="font-medium text-foreground">
                        {t('ws.cached_summary', { snaps: site.snapshot_count })}
                        {cachedDirCount > 0
                          ? t('ws.cached_dirs_suffix', { dirs: cachedDirCount })
                          : ''}
                      </span>
                      <TooltipLabel
                        content={formatLocalDateTime(site.latest_snapshot_at)}
                        side="top"
                        touchBehavior="tap"
                      >
                        <span
                          tabIndex={0}
                          className="w-fit rounded-xs text-[11px] text-muted-foreground outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                        >
                          {t('ws.last_synced', {
                            time: formatRelativeTime(site.latest_snapshot_at, locale),
                          })}
                        </span>
                      </TooltipLabel>
                    </div>
                  ) : (
                    <span className="text-xs text-muted-foreground">
                      {t('nav.diagnostics')}
                    </span>
                  )}
                  <Button
                    size="sm"
                    variant="outline"
                    data-testid="enter-cached-mode-btn"
                    onClick={() => handleEnterCachedMode(false)}
                  >
                    <HugeiconsIcon
                      icon={Database01Icon}
                      strokeWidth={2}
                      data-icon="inline-start"
                    />
                    {hasCachedData ? t('ws.enter_cached') : t('ws.view_offline_diag')}
                  </Button>
                </div>

                <div className="flex flex-wrap items-center justify-between gap-2 pt-2">
                  <Button
                    size="sm"
                    variant="outline"
                    data-testid="gate-configure-btn"
                    onClick={() => setSettingsOpen(true)}
                  >
                    <HugeiconsIcon icon={Link01Icon} strokeWidth={2} data-icon="inline-start" />
                    {t('ws.connection_settings')}
                  </Button>
                  <Button
                    size="sm"
                    data-testid="gate-retry-btn"
                    onClick={() =>
                      runLiveProbe(site, {
                        targetTabOnSuccess: initialTabFromUrl.current ?? 'diagnostics',
                      })
                    }
                  >
                    <HugeiconsIcon icon={Wifi01Icon} strokeWidth={2} data-icon="inline-start" />
                    {t('ws.retry_connection')}
                  </Button>
                </div>
              </div>
            </div>
          ) : (
            <>
              {!site.archived_at && !site.credential_bound && (
                <Alert className="border-status-warn/40" data-testid="unbound-credential-banner">
                  <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="text-status-warn" />
                  <AlertTitle>{t('modal.credential_binding_required')}</AlertTitle>
                  <AlertAction>
                    <div className="flex items-center gap-1.5">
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
                <Alert className="border-primary/30 bg-primary/5" data-testid="pending-deploy-banner">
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
                  className="border-status-warn/40 bg-status-warn/5"
                  data-testid="cached-mode-banner"
                >
                  <HugeiconsIcon
                    icon={Database01Icon}
                    strokeWidth={2}
                    className="text-status-warn"
                  />
                  <AlertTitle>
                    {t('ws.cached_mode_title')}
                    {site.latest_snapshot_at && (
                      <span className="ml-2 font-normal text-muted-foreground">
                        · {formatRelativeTime(site.latest_snapshot_at, locale)}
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
                    <div className="flex items-center gap-1.5">
                      <Button
                        size="xs"
                        data-testid="cached-reconnect-btn"
                        disabled={reconnecting}
                        onClick={() => runLiveProbe(site, { background: true })}
                      >
                        {showReconnectSpinner ? (
                          <Spinner data-icon="inline-start" />
                        ) : (
                          <HugeiconsIcon icon={Wifi01Icon} strokeWidth={2} data-icon="inline-start" />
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
                  className="border-status-warn/40 bg-status-warn/5"
                  data-testid="runtime-mismatch-banner"
                >
                  <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="text-status-warn" />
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
                  (tab === 'files' || tab === 'transfers' || tab === 'terminal') && 'min-h-0'
                )}
              >
                {tab === 'diagnostics' && (
                  <DiagnosticsView
                    key={site.id}
                    site={site}
                    offlineCachedMode={cachedMode}
                    onRefreshSites={handleSiteMutated}
                    onLatestSnapshotLoaded={setLatestSnapData}
                    onOpenPathInFiles={
                      canUseFileManager(site, cachedMode, cachedDirCount)
                        ? handleOpenPathInFiles
                        : undefined
                    }
                  />
                )}
                {tab === 'files' && (
                  <FileManagerView
                    key={site.id}
                    site={site}
                    offlineCachedMode={cachedMode}
                    initialPathTarget={fileNavTarget}
                    lastPath={lastFileManagerPath}
                    onPathChange={setLastFileManagerPath}
                    onEditorDirtyChange={handleFileEditorDirtyChange}
                    quickPaths={quickPaths}
                    onReconnect={
                      cachedMode ? () => runLiveProbe(site, { background: true }) : undefined
                    }
                    transfers={transfers}
                    onOpenTransfers={transfersEnabled ? () => switchTab('transfers') : undefined}
                  />
                )}
                {tab === 'transfers' && (
                  <FileTransfersView
                    key={site.id}
                    site={site}
                    offlineCachedMode={cachedMode}
                    defaultRemoteDir={lastFileManagerPath}
                    transfers={transfers}
                    onOpenPathInFiles={
                      canUseFileManager(site, cachedMode, cachedDirCount)
                        ? handleOpenPathInFiles
                        : undefined
                    }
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
                      canUseFileManager(site, cachedMode, cachedDirCount)
                        ? handleOpenPathInFiles
                        : undefined
                    }
                    session={terminalSession}
                    onSessionChange={setTerminalSession}
                  />
                )}
                {tab === 'plugins' && (
                  <PluginsView
                    key={site.id}
                    site={site}
                    offlineCachedMode={cachedMode}
                  />
                )}
              </div>
            </>
          )}
        </div>
      </SidebarInset>

      {site && (
        <SiteConfigModal
          open={settingsOpen}
          onOpenChange={setSettingsOpen}
          site={site}
          groups={groups}
          onUpdated={async (updated) => {
            setSite(updated);
            postSyncMessage({ type: 'sites-changed', siteId: updated.id });
            if (updated.status === 'connected' && (gateState === 'failed' || gateState === 'cached')) {
              setGateState('connected');
              gateStateRef.current = 'connected';
            } else if (
              !updated.archived_at &&
              Boolean(updated.endpoint) &&
              updated.credential_bound &&
              (gateState === 'failed' || gateState === 'cached' || updated.status === 'pending_deploy')
            ) {
              runLiveProbe(updated, { background: false });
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
                if (next) commitSwitchTab(next, true);
              }}
            >
              {t('fm.discard_changes')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
      <Toaster />
    </SidebarProvider>
  );
}
