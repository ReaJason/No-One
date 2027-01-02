import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  AppWindowIcon,
  ArrowDataTransferHorizontalIcon,
  ArrowRight01Icon,
  Audit02Icon,
  Key01Icon,
  McpServerIcon,
  RefreshIcon,
  Route01Icon,
  Search01Icon,
  Settings01Icon,
  TestTube01Icon,
  VenetianMaskIcon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import {
  ApiError,
  api,
  bootstrapDevBrowserSessionFromHash,
  classifyError,
  clearDevBrowserSessionToken,
  formatErrorHint,
  formatErrorMessage,
  getSessionSource,
  hasSessionToken,
  isDesktopSession,
  setDevBrowserSessionToken,
  setUnauthorizedHandler,
  type AppError,
  type SessionSource,
} from '@/api';
import { FailedState } from '@/components/empty/FailedState';
import { DeferredImportSiteModal } from '@/components/DeferredImportSiteModal';
import { DeferredSiteConfigModal } from '@/components/DeferredSiteConfigModal';
import { GroupModal } from '@/components/GroupModal';
import { OpsecAlertHost } from '@/components/OpsecAlertHost';
import { finalizeSiteShareImport } from '@/lib/site/siteShare';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { LocaleSwitcher } from '@/components/LocaleSwitcher';
import { QuickSwitcher } from '@/components/QuickSwitcher';
import { MobileSidebarAutoClose, RouteErrorBoundary } from '@/components/RouteErrorBoundary';
import { SiteGroupTree } from '@/components/SiteGroupTree';
import { ThemeSwitcher } from '@/components/ThemeSwitcher';
import { UpdateHeaderButton } from '@/components/UpdateHeaderButton';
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
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { Skeleton } from '@/components/ui/skeleton';
import { PageScrollBar, ScrollArea } from '@/components/ui/scroll-area';
import { TooltipGroup, TooltipLabel, TruncatedTooltip } from '@/components/ui/tooltip';
import { ZhHeadingText } from '@/components/ui/zh-heading-text';
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarInset,
  SidebarMain,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarProvider,
  SidebarTrigger,
} from '@/components/ui/sidebar';
import { SkipLink } from '@/components/ui/skip-link';
import { Spinner } from '@/components/ui/spinner';
import { Toaster, pushToast, pushUndoToast } from '@/components/ui/toast';
import {
  NotificationBell,
  NotificationHost,
  useDocumentTitleWithNotifications,
} from '@/components/ui/notifications';
import { syncUpdateStatusFromServer } from '@/lib/appUpdateStore';
import { useI18n, type I18nKey } from '@/lib/i18n';
import { hasBlockingModal, isEditableKeyboardTarget } from '@/lib/keyboard';
import { resolveQuickSwitcherShortcutAction } from '@/lib/quickSwitcherHelpers';
import {
  getDescendantGroupIds,
  getGroupDisplayName,
  getGroupPathLabel,
  type SiteGroupTreeNode,
} from '@/lib/site/siteGroups';
import { getRuntimeMeta } from '@/lib/runtimeMeta';
import {
  buildHubRouteUrl,
  formatHubDocumentTitle,
  parseHubRoute,
  resolveSiteRouteFromLocation,
  type HubTab,
} from '@/lib/hubRoute';
import { isSettingsTab, type SettingsTab } from '@/lib/settingsTabs';
import {
  openSiteInNewTab,
  openSiteManagementWindow,
  postSyncMessage,
  subscribeSyncMessages,
  useSyncedAppearance,
  useSyncedTheme,
} from '@/lib/windowSync';
import {
  DEFAULT_GROUP_ID,
  type ConnectionPatch,
  type GeneratorSessionSnapshot,
  type RuntimeType,
  type Site,
  type SiteGroup,
  type SiteTab,
  type TrafficProfile,
  type WorkspaceInfo,
} from '@/types';

const EXPANDED_GROUPS_KEY = 'noone-expanded-groups';

const loadHomeView = () => import('@/components/HomeView');
const HomeView = lazy(() => loadHomeView().then((module) => ({ default: module.HomeView })));
const SitesView = lazy(() =>
  import('@/components/SitesView').then((module) => ({ default: module.SitesView }))
);
const GeneratorView = lazy(() =>
  import('@/components/GeneratorView').then((module) => ({ default: module.GeneratorView }))
);
const TrafficProfilesView = lazy(() =>
  import('@/components/TrafficProfilesView').then((module) => ({
    default: module.TrafficProfilesView,
  }))
);
const RelayPipelinesView = lazy(() =>
  import('@/components/RelayPipelinesView').then((module) => ({
    default: module.RelayPipelinesView,
  }))
);
const TunnelProxiesView = lazy(() =>
  import('@/components/TunnelProxiesView').then((module) => ({
    default: module.TunnelProxiesView,
  }))
);
const MCPView = lazy(() =>
  import('@/components/MCPView').then((module) => ({ default: module.MCPView }))
);
const LocalDataView = lazy(() =>
  import('@/components/LocalDataView').then((module) => ({ default: module.LocalDataView }))
);
const SettingsView = lazy(() =>
  import('@/components/SettingsView').then((module) => ({ default: module.SettingsView }))
);
const SiteWorkspaceWindow = lazy(() =>
  import('@/components/SiteWorkspaceWindow').then((module) => ({
    default: module.SiteWorkspaceWindow,
  }))
);

function HubViewLoading() {
  return (
    <div className="flex flex-1 flex-col gap-4" aria-hidden="true">
      <Skeleton className="h-8 w-48" />
      <Skeleton className="h-24 w-full rounded-2xl" />
      <Skeleton className="h-64 w-full rounded-2xl" />
    </div>
  );
}

function RouteLoading() {
  return (
    <div className="flex min-h-screen items-center justify-center" aria-hidden="true">
      <Spinner />
    </div>
  );
}

function loadExpandedGroups(): Set<string> {
  try {
    const raw = localStorage.getItem(EXPANDED_GROUPS_KEY);
    if (!raw) return new Set([DEFAULT_GROUP_ID]);
    const parsed = JSON.parse(raw);
    if (Array.isArray(parsed)) {
      return new Set(parsed.filter((x): x is string => typeof x === 'string'));
    }
  } catch {
    // ignore storage errors
  }
  return new Set([DEFAULT_GROUP_ID]);
}

function saveExpandedGroups(ids: Set<string>) {
  try {
    localStorage.setItem(EXPANDED_GROUPS_KEY, JSON.stringify(Array.from(ids)));
  } catch {
    // ignore storage errors
  }
}

export type { HubTab };

function parseSiteRoute(pathname: string, search = '', hash = ''): string | null {
  const resolved = resolveSiteRouteFromLocation(pathname, search, hash);
  if (!resolved) return null;
  if (resolved.canonicalUrl) {
    try {
      window.history.replaceState(null, '', resolved.canonicalUrl);
    } catch {
      // ignore history API errors
    }
  }
  return resolved.siteId;
}

function extractURLHost(raw?: string): string {
  if (!raw) return '';
  try {
    return new URL(raw).host;
  } catch {
    return raw;
  }
}

function DevSessionFooterControl({
  workspace,
  sessionSource,
  onLeaveDevSession,
}: {
  workspace: WorkspaceInfo | null;
  sessionSource: SessionSource;
  onLeaveDevSession?: () => void;
}) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);

  if (!workspace?.dev_mode && sessionSource !== 'dev_browser') {
    return null;
  }

  const apiAddress = workspace?.api_url || window.location.origin;
  const apiHost = extractURLHost(apiAddress);
  const sessionLabel =
    sessionSource === 'dev_browser'
      ? t('auth.status_dev_active')
      : sessionSource === 'desktop'
        ? t('auth.status_desktop_active')
        : t('auth.status_headless_active');

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <TooltipLabel content={`${sessionLabel} (${apiAddress})`} side="right" disabled={open}>
        <PopoverTrigger
          render={
            <button
              type="button"
              data-testid="footer-session-status"
              data-sidebar-lamp-row="true"
              data-sidebar-lamp-tone="muted"
              className="flex h-7 w-full cursor-pointer select-none items-center gap-2 rounded-md px-2 text-left text-2xs whitespace-nowrap text-muted-foreground transition-colors outline-none outline-transparent hover:bg-(--sidebar-pill) hover:text-sidebar-foreground active:bg-foreground/10 focus-visible:outline-hidden focus-visible:ring-2 focus-visible:ring-sidebar-ring group-data-[collapsible=icon]:justify-center group-data-[collapsible=icon]:px-0"
            />
          }
        >
          <span
            aria-hidden="true"
            className="size-2 shrink-0 rounded-full bg-status-ok shadow-[0_0_0_3px_color-mix(in_oklab,var(--status-ok)_16%,transparent)]"
          />
          <span
            data-sidebar-lamp-text="true"
            className="min-w-0 truncate tabular-nums group-data-[collapsible=icon]:hidden"
          >
            {apiHost ? `DEV ${apiHost}` : 'DEV'}
          </span>
        </PopoverTrigger>
      </TooltipLabel>

      <PopoverContent
        side="top"
        align="start"
        sideOffset={4}
        data-testid="dev-session-popover"
        className="flex w-72 flex-col gap-3 text-xs"
      >
        <div className="font-heading text-2xs font-semibold text-foreground">
          {t('auth.dev_popover_title')}
        </div>
        <dl className="flex flex-col gap-3 text-2xs">
          <div className="flex flex-col gap-1">
            <dt className="text-muted-foreground">{t('auth.status_api')}</dt>
            <TruncatedTooltip
              as="dd"
              data-testid="dev-popover-api-url"
              className="font-mono text-foreground"
              content={apiAddress}
            >
              {apiAddress}
            </TruncatedTooltip>
          </div>
          <div className="flex flex-col gap-1">
            <dt className="text-muted-foreground">{t('auth.status_workspace')}</dt>
            <TruncatedTooltip
              as="dd"
              data-testid="dev-popover-workspace"
              className="font-mono text-foreground"
              content={workspace?.workspace_dir || '—'}
            >
              {workspace?.workspace_dir || '—'}
            </TruncatedTooltip>
          </div>
          <div className="flex flex-col gap-1">
            <dt className="text-muted-foreground">{t('auth.status_session')}</dt>
            <dd
              data-testid="dev-popover-session-state"
              className="flex items-center gap-2 text-foreground"
            >
              <span aria-hidden="true" className="size-2 shrink-0 rounded-full bg-status-ok" />
              <span className="truncate">{sessionLabel}</span>
            </dd>
          </div>
        </dl>
        {sessionSource === 'dev_browser' && onLeaveDevSession && (
          <div className="border-t border-border pt-2">
            <Button
              variant="outline"
              size="xs"
              className="w-full"
              data-testid="leave-dev-session-btn"
              onClick={() => {
                setOpen(false);
                onLeaveDevSession();
              }}
            >
              {t('auth.dev_leave_session')}
            </Button>
          </div>
        )}
      </PopoverContent>
    </Popover>
  );
}

function MainControlWindow({
  onUnauthorized,
  onLeaveDevSession,
}: {
  onUnauthorized?: () => void;
  onLeaveDevSession?: () => void;
}) {
  const initialHubRoute = useRef(parseHubRoute(window.location.search, window.location.pathname));
  const [tab, setTab] = useState<HubTab>(initialHubRoute.current.tab);
  const [settingsTab, setSettingsTab] = useState<SettingsTab>(initialHubRoute.current.settingsTab);
  const [sites, setSites] = useState<Site[]>([]);
  const [groups, setGroups] = useState<SiteGroup[]>([]);
  const [selectedGroupId, setSelectedGroupId] = useState<string | null>(
    initialHubRoute.current.groupId
  );
  const initialGroupExpandedRef = useRef(false);
  const [expandedGroupIds, setExpandedGroupIds] = useState<Set<string>>(loadExpandedGroups);
  const [groupModalOpen, setGroupModalOpen] = useState(false);
  const [editingGroup, setEditingGroup] = useState<SiteGroup | null>(null);
  const [newGroupParentId, setNewGroupParentId] = useState<string | null>(null);
  const [deleteGroupTarget, setDeleteGroupTarget] = useState<SiteGroupTreeNode | null>(null);
  const [deletingGroup, setDeletingGroup] = useState(false);
  const showDeletingGroupSpinner = useDelayedLoading(deletingGroup);

  const [workspace, setWorkspace] = useState<WorkspaceInfo | null>(null);
  const [initialLoading, setInitialLoading] = useState(true);
  const [initialErrorRaw, setInitialErrorRaw] = useState<unknown>(null);
  const [retryingInitial, setRetryingInitial] = useState(false);
  const [openSiteIds, setOpenSiteIds] = useState<Set<string>>(() => new Set());
  const [quickOpen, setQuickOpen] = useState(false);
  const [pendingCreateSite, setPendingCreateSite] = useState(
    () => initialHubRoute.current.action === 'new-site'
  );
  const [pendingCreateRuntime, setPendingCreateRuntime] = useState<RuntimeType | undefined>(
    undefined
  );
  const [pendingCreateProfileId, setPendingCreateProfileId] = useState<string | undefined>(
    undefined
  );
  const [pendingCreateConnectionPatch, setPendingCreateConnectionPatch] = useState<
    ConnectionPatch | undefined
  >(undefined);
  const [generatorProfileId, setGeneratorProfileId] = useState<string | null>(null);
  const [generatorProfileJumpNonce, setGeneratorProfileJumpNonce] = useState(0);
  const [generatorDraftConsumedNonce, setGeneratorDraftConsumedNonce] = useState(0);
  const [generatorSession, setGeneratorSession] = useState<GeneratorSessionSnapshot | null>(null);
  const [pairModalOpen, setPairModalOpen] = useState(false);
  const [pairImportModalOpen, setPairImportModalOpen] = useState(false);
  const [pairModalDefaults, setPairModalDefaults] = useState<{
    runtime?: RuntimeType;
    profileId?: string;
    trafficProfile?: TrafficProfile;
    connectionPatch?: ConnectionPatch;
    draftId?: string;
  }>({});
  const [pendingGlobalSearch, setPendingGlobalSearch] = useState<{
    query: string;
    nonce: number;
  } | null>(null);
  const [windowsMenuOpen, setWindowsMenuOpen] = useState(false);
  const isMacPlatform = useMemo(
    () =>
      typeof navigator !== 'undefined' && /mac/i.test(navigator.platform || navigator.userAgent),
    []
  );
  const pingNonceRef = useRef(0);
  const pingRepliesRef = useRef<Set<string>>(new Set());
  const pingTimerRef = useRef<number | null>(null);
  const desktopModeRef = useRef(false);
  const lastRefreshAtRef = useRef(0);
  const groupsRef = useRef<SiteGroup[]>([]);

  useEffect(() => {
    groupsRef.current = groups;
  }, [groups]);

  const { themeMode, resolvedDark, setThemeMode } = useSyncedTheme();
  const { appearance, updateAppearance, resetAppearance } = useSyncedAppearance(resolvedDark);
  const { t, locale } = useI18n();
  const defaultGroupLabel = t('groups.default_name');
  const sessionSource = getSessionSource();
  const isDesktopWindow = Boolean(workspace?.desktop_mode) && isDesktopSession();

  useEffect(() => {
    desktopModeRef.current = isDesktopWindow;
  }, [isDesktopWindow]);

  const switchHubTab = useCallback((next: HubTab) => {
    setWindowsMenuOpen(false);
    setTab(next);
  }, []);

  const openGeneratorWithProfile = useCallback(
    (profileId?: string) => {
      if (profileId) {
        setGeneratorProfileId(profileId);
        setGeneratorProfileJumpNonce((n) => n + 1);
      }
      switchHubTab('generator');
    },
    [switchHubTab]
  );

  // Reap closed browser tabs using BroadcastChannel liveness probe
  const probeBrowserSiteWindows = useCallback(() => {
    if (desktopModeRef.current) return;
    if (pingTimerRef.current !== null) {
      window.clearTimeout(pingTimerRef.current);
      pingTimerRef.current = null;
    }
    const nonce = ++pingNonceRef.current;
    pingRepliesRef.current = new Set();
    postSyncMessage({ type: 'site-window-ping', nonce });
    pingTimerRef.current = window.setTimeout(() => {
      pingTimerRef.current = null;
      if (desktopModeRef.current || pingNonceRef.current !== nonce) return;
      const alive = pingRepliesRef.current;
      setOpenSiteIds((prev) => {
        if (prev.size === 0 && alive.size === 0) return prev;
        let changed = prev.size !== alive.size;
        if (!changed) {
          for (const id of prev) {
            if (!alive.has(id)) {
              changed = true;
              break;
            }
          }
        }
        return changed ? new Set(alive) : prev;
      });
    }, 450);
  }, []);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.isComposing || e.key === 'Process' || e.defaultPrevented) return;
      const quickAction = resolveQuickSwitcherShortcutAction(e, {
        isMac: isMacPlatform,
        quickOpen,
        isEditableTarget: isEditableKeyboardTarget(e.target),
        hasBlockingModal: hasBlockingModal(),
      });
      if (quickAction === 'close') {
        e.preventDefault();
        setQuickOpen(false);
        return;
      }
      if (quickAction === 'open') {
        e.preventDefault();
        setQuickOpen(true);
        return;
      }
      const mod = isMacPlatform ? e.metaKey && !e.ctrlKey : e.ctrlKey && !e.metaKey;
      if (mod && !e.altKey && !e.shiftKey && e.key === ',') {
        e.preventDefault();
        switchHubTab('settings');
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [isMacPlatform, quickOpen, switchHubTab]);

  useEffect(() => {
    if (!workspace) return;
    const sync = () => {
      void syncUpdateStatusFromServer();
    };
    const onVisibility = () => {
      if (!document.hidden) {
        sync();
      }
    };
    const interval = window.setInterval(sync, 5 * 60 * 1000);
    window.addEventListener('focus', sync);
    document.addEventListener('visibilitychange', onVisibility);
    return () => {
      window.clearInterval(interval);
      window.removeEventListener('focus', sync);
      document.removeEventListener('visibilitychange', onVisibility);
    };
  }, [workspace]);

  const refreshSeqRef = useRef(0);

  const refreshAll = useCallback(async (broadcastSiteId?: string) => {
    const seq = ++refreshSeqRef.current;
    const [sRes, gRes, wRes] = await Promise.all([
      api.listSites(true),
      api.listGroups(),
      api.getWorkspace(),
    ]);
    if (broadcastSiteId !== undefined) {
      postSyncMessage({ type: 'sites-changed', siteId: broadcastSiteId || undefined });
    }
    if (seq !== refreshSeqRef.current) return;
    lastRefreshAtRef.current = Date.now();
    const nextSites = sRes.sites || [];
    const nextGroups = gRes.groups || [];
    setSites(nextSites);
    setGroups(nextGroups);
    setSelectedGroupId((prev) => (prev && !nextGroups.some((g) => g.id === prev) ? null : prev));
    setWorkspace(wRes);
    void syncUpdateStatusFromServer();
    setInitialErrorRaw(null);
    if (wRes.desktop_mode && isDesktopSession() && Array.isArray(wRes.open_site_windows)) {
      setOpenSiteIds(new Set(wRes.open_site_windows));
    } else {
      const validIds = new Set(nextSites.map((s) => s.id));
      setOpenSiteIds((prev) => {
        let changed = false;
        const next = new Set<string>();
        for (const id of prev) {
          if (validIds.has(id)) next.add(id);
          else changed = true;
        }
        return changed ? next : prev;
      });
    }
  }, []);

  const refreshDesktopWindows = useCallback(async () => {
    try {
      const res = await api.listWindows();
      if (res.desktop_mode) {
        setOpenSiteIds(new Set(res.open_site_ids || []));
      }
    } catch {
      // ignore transient window list errors
    }
  }, []);

  useEffect(() => {
    if (tab === 'sites' && !selectedGroupId) {
      setTab('home');
    }
  }, [tab, selectedGroupId]);

  useEffect(() => {
    const nextUrl = buildHubRouteUrl(
      {
        tab,
        groupId: tab === 'sites' ? selectedGroupId : null,
        settingsTab,
      },
      { hash: window.location.hash }
    );
    const currentUrl = `${window.location.pathname}${window.location.search}${window.location.hash}`;
    if (currentUrl !== nextUrl) {
      try {
        window.history.replaceState(null, '', nextUrl);
      } catch {
        // ignore history API errors
      }
    }
  }, [tab, selectedGroupId, settingsTab]);

  const initialError: AppError | null = useMemo(
    () => (initialErrorRaw ? classifyError(initialErrorRaw, locale) : null),
    [initialErrorRaw, locale]
  );

  const loadInitialWorkspace = useCallback(
    async (isRetry = false) => {
      if (isRetry) {
        setRetryingInitial(true);
      } else {
        setInitialLoading(true);
      }
      try {
        await refreshAll();
        if (!desktopModeRef.current) probeBrowserSiteWindows();
      } catch (err) {
        if (err instanceof ApiError && err.status === 401) {
          onUnauthorized?.();
          return;
        }
        setInitialErrorRaw(err);
      } finally {
        setInitialLoading(false);
        setRetryingInitial(false);
      }
    },
    [refreshAll, onUnauthorized, probeBrowserSiteWindows]
  );

  useEffect(() => {
    if (initialHubRoute.current.tab === 'home') {
      loadHomeView().catch(() => {});
    }
    void loadInitialWorkspace(false);
    postSyncMessage({ type: 'site-window-query' });
  }, [loadInitialWorkspace]);

  const expandGroupAncestors = useCallback(
    (groupId: string | null | undefined, allGroups: SiteGroup[]) => {
      if (!groupId) return;
      const byId = new Map(allGroups.map((g) => [g.id, g]));
      setExpandedGroupIds((prev) => {
        const next = new Set(prev);
        let cur: string | null | undefined = groupId;
        const seen = new Set<string>();
        while (cur && !seen.has(cur)) {
          seen.add(cur);
          next.add(cur);
          cur = byId.get(cur)?.parent_id;
        }
        saveExpandedGroups(next);
        return next;
      });
    },
    []
  );

  useEffect(() => {
    const unsub = subscribeSyncMessages((msg) => {
      if (msg.type === 'sites-changed') {
        refreshAll().catch(() => {});
      } else if (msg.type === 'app-update-changed') {
        void syncUpdateStatusFromServer();
      } else if (msg.type === 'site-window-hello') {
        setOpenSiteIds((prev) => {
          const next = new Set(prev);
          next.add(msg.siteId);
          return next;
        });
      } else if (msg.type === 'site-window-pong') {
        if (msg.nonce === pingNonceRef.current) {
          pingRepliesRef.current.add(msg.siteId);
        }
        setOpenSiteIds((prev) => {
          if (prev.has(msg.siteId)) return prev;
          const next = new Set(prev);
          next.add(msg.siteId);
          return next;
        });
      } else if (msg.type === 'navigate-control-hub') {
        setWindowsMenuOpen(false);
        setQuickOpen(false);
        if (msg.action === 'new-site') {
          setPendingCreateSite(true);
          setSelectedGroupId(null);
          setTab('home');
        } else if (msg.tab === 'sites' && msg.groupId) {
          setTab('sites');
          setSelectedGroupId(msg.groupId);
          expandGroupAncestors(msg.groupId, groupsRef.current);
        } else {
          setTab(msg.tab);
          if (msg.tab !== 'sites') {
            setSelectedGroupId(null);
          }
        }
        if (isSettingsTab(msg.settingsTab)) {
          setSettingsTab(msg.settingsTab);
        }
      } else if (msg.type === 'site-window-bye' || msg.type === 'site-deleted') {
        setOpenSiteIds((prev) => {
          if (!prev.has(msg.siteId)) return prev;
          const next = new Set(prev);
          next.delete(msg.siteId);
          return next;
        });
        if (msg.type === 'site-deleted') {
          refreshAll().catch(() => {});
        }
      }
    });

    const refreshIfStale = () => {
      if (Date.now() - lastRefreshAtRef.current < 500) return;
      refreshAll().catch(() => {});
    };
    const onWindowsChanged = () => {
      void refreshDesktopWindows();
      refreshAll().catch(() => {});
    };
    const onFocus = () => {
      refreshIfStale();
      probeBrowserSiteWindows();
    };
    const onVisibility = () => {
      if (document.visibilityState === 'visible') {
        refreshIfStale();
        probeBrowserSiteWindows();
      }
    };

    const intervalId = window.setInterval(() => {
      if (!desktopModeRef.current && document.visibilityState === 'visible') {
        probeBrowserSiteWindows();
      }
    }, 10000);

    window.addEventListener('noone:windows-changed', onWindowsChanged);
    window.addEventListener('focus', onFocus);
    document.addEventListener('visibilitychange', onVisibility);

    return () => {
      unsub();
      window.clearInterval(intervalId);
      if (pingTimerRef.current !== null) {
        window.clearTimeout(pingTimerRef.current);
      }
      window.removeEventListener('noone:windows-changed', onWindowsChanged);
      window.removeEventListener('focus', onFocus);
      document.removeEventListener('visibilitychange', onVisibility);
    };
  }, [refreshAll, refreshDesktopWindows, probeBrowserSiteWindows, expandGroupAncestors]);

  const handleEnterSite = useCallback(
    async (site: Site, targetTab?: SiteTab, mode?: 'cached') => {
      try {
        const res = await openSiteManagementWindow(site, {
          desktopMode: isDesktopWindow,
          tab: targetTab,
          mode,
        });
        if (res.blocked) {
          pushToast(
            t('sites.toast_popup_blocked', { name: site.name }),
            'error',
            Number.POSITIVE_INFINITY,
            {
              label: t('sites.open_in_new_tab'),
              onClick: () => openSiteInNewTab(site.id, targetTab),
            }
          );
          return;
        }
        if (isDesktopWindow) {
          await refreshDesktopWindows();
        }
      } catch (err) {
        pushToast(formatErrorHint(err), 'error');
      }
    },
    [refreshDesktopWindows, isDesktopWindow, t]
  );

  const handleToggleExpand = useCallback((groupId: string) => {
    setExpandedGroupIds((prev) => {
      const next = new Set(prev);
      if (next.has(groupId)) next.delete(groupId);
      else next.add(groupId);
      saveExpandedGroups(next);
      return next;
    });
  }, []);

  useEffect(() => {
    if (initialGroupExpandedRef.current || groups.length === 0) return;
    initialGroupExpandedRef.current = true;
    const initialGroupId = initialHubRoute.current.groupId;
    if (initialGroupId && groups.some((g) => g.id === initialGroupId)) {
      expandGroupAncestors(initialGroupId, groups);
    }
  }, [groups, expandGroupAncestors]);

  const handleSelectGroup = useCallback(
    (groupId: string | null) => {
      if (groupId) {
        switchHubTab('sites');
        setSelectedGroupId(groupId);
        expandGroupAncestors(groupId, groups);
      } else {
        switchHubTab('home');
        setSelectedGroupId(null);
      }
    },
    [switchHubTab, expandGroupAncestors, groups]
  );

  const handleOpenCreateGroup = useCallback((parentId?: string | null) => {
    setEditingGroup(null);
    setNewGroupParentId(parentId || null);
    setGroupModalOpen(true);
  }, []);

  const handleOpenEditGroup = useCallback((group: SiteGroup) => {
    setEditingGroup(group);
    setNewGroupParentId(group.parent_id || null);
    setGroupModalOpen(true);
  }, []);

  const handleConfirmDeleteGroup = useCallback(async () => {
    if (!deleteGroupTarget) return;
    const target = deleteGroupTarget;
    setDeletingGroup(true);
    try {
      const res = await api.deleteGroup(target.group.id);
      const deletedSet = new Set(res.deleted_group_ids || [target.group.id]);
      setSelectedGroupId((prev) => {
        if (prev && deletedSet.has(prev)) {
          setTab('home');
          return null;
        }
        return prev;
      });
      setDeleteGroupTarget(null);
      await refreshAll('');
      if (res.moved_sites_count > 0) {
        pushToast(
          t('groups.toast_deleted_moved', {
            name: target.group.name,
            count: res.moved_sites_count,
            defaultGroup: defaultGroupLabel,
          }),
          'info',
          4200
        );
      } else {
        pushToast(t('groups.toast_deleted', { name: target.group.name }), 'info');
      }
    } catch (err) {
      pushToast(formatErrorHint(err), 'error', 4200);
    } finally {
      setDeletingGroup(false);
    }
  }, [deleteGroupTarget, refreshAll, t, defaultGroupLabel]);

  const handleDropSiteToGroup = useCallback(
    async (siteId: string, targetGroupId: string) => {
      const site = sites.find((s) => s.id === siteId);
      const targetGroup = groups.find((g) => g.id === targetGroupId);
      if (!site || !targetGroup) return;
      const previousGroupId = site.group_id || DEFAULT_GROUP_ID;
      if (previousGroupId === targetGroup.id) return;
      try {
        await api.updateSite(site.id, { group_id: targetGroup.id });
        expandGroupAncestors(targetGroup.id, groups);
        await refreshAll(site.id);
        pushUndoToast({
          message: t('groups.toast_site_moved', {
            site: site.name,
            group: getGroupDisplayName(targetGroup, defaultGroupLabel),
          }),
          undoLabel: t('toast.undo'),
          restoredMessage: t('groups.toast_site_move_restored', { site: site.name }),
          onUndo: async () => {
            await api.updateSite(site.id, { group_id: previousGroupId });
            expandGroupAncestors(previousGroupId, groups);
            await refreshAll(site.id);
          },
        });
      } catch (err) {
        pushToast(formatErrorHint(err), 'error', 4200);
      }
    },
    [sites, groups, expandGroupAncestors, refreshAll, t, defaultGroupLabel]
  );

  const selectedGroupPath = useMemo(
    () => (selectedGroupId ? getGroupPathLabel(groups, selectedGroupId, defaultGroupLabel) : null),
    [groups, selectedGroupId, defaultGroupLabel]
  );

  const mcpStatus = workspace?.mcp_status;
  const mcpHost = useMemo(() => {
    if (!mcpStatus) return '';
    if (mcpStatus.url) {
      try {
        return new URL(mcpStatus.url).host;
      } catch {
        // Fallback to raw address when url cannot be parsed
      }
    }
    return mcpStatus.address || mcpStatus.configured_addr || '';
  }, [mcpStatus]);

  const pageTitle: Record<HubTab, string> = {
    home: t('nav.home'),
    sites: selectedGroupPath || t('nav.home'),
    generator: t('nav.generator'),
    'traffic-profiles': t('nav.traffic_profiles'),
    'relay-pipelines': t('nav.relay_pipelines'),
    'tunnel-proxies': t('nav.tunnel_proxies'),
    mcp: t('nav.mcp'),
    local: t('nav.local_data'),
    settings: t('nav.settings'),
  };

  const settingsTabLabelKeys: Record<SettingsTab, I18nKey> = {
    appearance: 'settings.tab_appearance',
    opsec: 'settings.tab_opsec',
    transfers: 'settings.tab_transfers',
    proxy_presets: 'settings.tab_proxy_presets',
    process_tags: 'settings.tab_process_tags',
    portscan: 'settings.tab_portscan',
    workspace: 'settings.tab_workspace',
    about: 'settings.tab_about',
  };

  const documentBaseTitle = formatHubDocumentTitle({
    tab,
    pageTitle: pageTitle[tab],
    selectedGroupPath,
    settingsTabLabel: tab === 'settings' ? t(settingsTabLabelKeys[settingsTab]) : undefined,
  });
  useDocumentTitleWithNotifications(documentBaseTitle);

  const isSettingsView = tab === 'settings' && !initialLoading && !initialError;
  const isTrafficProfilesView = tab === 'traffic-profiles' && !initialLoading && !initialError;
  const isRelayPipelinesView = tab === 'relay-pipelines' && !initialLoading && !initialError;
  const isGeneratorView = tab === 'generator' && !initialLoading && !initialError;
  const isSitesFleetView =
    ((tab === 'home' && sites.length > 0) || (tab === 'sites' && Boolean(selectedGroupId))) &&
    !initialLoading &&
    !initialError;
  const isViewportLockedView =
    isSettingsView ||
    isTrafficProfilesView ||
    isRelayPipelinesView ||
    isGeneratorView ||
    isSitesFleetView;

  const openWindowCount = openSiteIds.size;

  return (
    <SidebarProvider>
      <SkipLink />
      <MobileSidebarAutoClose watchKey={`${tab}:${selectedGroupId ?? ''}`} />
      <Sidebar collapsible="offcanvas">
        <SidebarHeader className="window-drag h-10 justify-center py-0">
          {!isDesktopWindow && (
            <div className="flex items-center px-2">
              <span className="truncate font-heading text-xs font-semibold text-sidebar-foreground/80">
                NoOne
              </span>
            </div>
          )}
        </SidebarHeader>

        <SidebarContent>
          <SiteGroupTree
            groups={groups}
            sites={sites}
            loading={initialLoading}
            isHomeTab={tab === 'home'}
            isSitesTab={tab === 'sites'}
            selectedGroupId={selectedGroupId}
            expandedIds={expandedGroupIds}
            onToggleExpand={handleToggleExpand}
            onSelectHome={() => {
              switchHubTab('home');
              setSelectedGroupId(null);
            }}
            onSelectGroup={(gid) => {
              switchHubTab('sites');
              setSelectedGroupId(gid);
            }}
            onCreateGroup={handleOpenCreateGroup}
            onEditGroup={handleOpenEditGroup}
            onDeleteGroup={(node) => setDeleteGroupTarget(node)}
            onDropSiteToGroup={handleDropSiteToGroup}
          />

          <SidebarGroup data-scroll-group={t('nav.access_data')}>
            <SidebarGroupLabel>{t('nav.access_data')}</SidebarGroupLabel>
            <SidebarGroupContent>
              <SidebarMenu>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    isActive={tab === 'generator'}
                    aria-current={tab === 'generator' ? 'page' : undefined}
                    tooltip={t('nav.generator')}
                    data-testid="nav-generator"
                    onClick={() => switchHubTab('generator')}
                  >
                    <HugeiconsIcon icon={TestTube01Icon} strokeWidth={2} />
                    <span>{t('nav.generator')}</span>
                  </SidebarMenuButton>
                </SidebarMenuItem>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    isActive={tab === 'traffic-profiles'}
                    aria-current={tab === 'traffic-profiles' ? 'page' : undefined}
                    tooltip={t('nav.traffic_profiles')}
                    data-testid="nav-traffic-profiles"
                    onClick={() => switchHubTab('traffic-profiles')}
                  >
                    <HugeiconsIcon icon={VenetianMaskIcon} strokeWidth={2} />
                    <span>{t('nav.traffic_profiles')}</span>
                  </SidebarMenuButton>
                </SidebarMenuItem>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    isActive={tab === 'relay-pipelines'}
                    aria-current={tab === 'relay-pipelines' ? 'page' : undefined}
                    tooltip={t('nav.relay_pipelines')}
                    data-testid="nav-relay-pipelines"
                    onClick={() => switchHubTab('relay-pipelines')}
                  >
                    <HugeiconsIcon icon={ArrowDataTransferHorizontalIcon} strokeWidth={2} />
                    <span>{t('nav.relay_pipelines')}</span>
                  </SidebarMenuButton>
                </SidebarMenuItem>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    isActive={tab === 'tunnel-proxies'}
                    aria-current={tab === 'tunnel-proxies' ? 'page' : undefined}
                    tooltip={t('nav.tunnel_proxies')}
                    data-testid="nav-tunnel-proxies"
                    onClick={() => switchHubTab('tunnel-proxies')}
                  >
                    <HugeiconsIcon icon={Route01Icon} strokeWidth={2} />
                    <span>{t('nav.tunnel_proxies')}</span>
                  </SidebarMenuButton>
                </SidebarMenuItem>
                <SidebarMenuItem>
                  <TooltipLabel
                    content={
                      mcpStatus?.running
                        ? mcpStatus.url
                          ? `MCP ${mcpStatus.url}`
                          : t('nav.mcp_running')
                        : mcpHost
                          ? `${t('nav.mcp_stopped')} (${mcpHost})`
                          : t('nav.mcp_stopped')
                    }
                    side="right"
                  >
                    <SidebarMenuButton
                      isActive={tab === 'mcp'}
                      aria-current={tab === 'mcp' ? 'page' : undefined}
                      data-testid="nav-mcp"
                      data-mcp-status={mcpStatus?.running ? 'running' : 'stopped'}
                      data-mcp-host={mcpHost || ''}
                      onClick={() => switchHubTab('mcp')}
                    >
                      <HugeiconsIcon icon={McpServerIcon} strokeWidth={2} />
                      <span className="truncate">{t('nav.mcp')}</span>
                      <span
                        aria-hidden="true"
                        data-testid="nav-mcp-status-dot"
                        className={cn(
                          'ml-auto size-2 shrink-0 rounded-full transition-shadow duration-200 group-data-[collapsible=icon]:hidden',
                          mcpStatus?.running
                            ? 'bg-status-ok shadow-[0_0_0_3px_color-mix(in_oklab,var(--status-ok)_16%,transparent)]'
                            : 'bg-muted-foreground/40 shadow-none'
                        )}
                      />
                    </SidebarMenuButton>
                  </TooltipLabel>
                </SidebarMenuItem>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    isActive={tab === 'local'}
                    aria-current={tab === 'local' ? 'page' : undefined}
                    tooltip={t('nav.local_data')}
                    data-testid="nav-local"
                    onClick={() => switchHubTab('local')}
                  >
                    <HugeiconsIcon icon={Audit02Icon} strokeWidth={2} />
                    <span>{t('nav.local_data')}</span>
                  </SidebarMenuButton>
                </SidebarMenuItem>
              </SidebarMenu>
            </SidebarGroupContent>
          </SidebarGroup>
        </SidebarContent>

        <SidebarFooter className="gap-1 border-t border-sidebar-border/70">
          <TooltipGroup tight side="right" sideOffset={6} className="flex flex-col gap-1">
            <SidebarMenu>
              <SidebarMenuItem>
                <SidebarMenuButton
                  isActive={tab === 'settings'}
                  navSelectable={false}
                  aria-current={tab === 'settings' ? 'page' : undefined}
                  tooltip={t('nav.settings')}
                  data-testid="nav-settings"
                  onClick={() => switchHubTab('settings')}
                >
                  <HugeiconsIcon icon={Settings01Icon} strokeWidth={2} />
                  <span>{t('nav.settings')}</span>
                </SidebarMenuButton>
              </SidebarMenuItem>
            </SidebarMenu>
            <DevSessionFooterControl
              workspace={workspace}
              sessionSource={sessionSource}
              onLeaveDevSession={onLeaveDevSession}
            />
          </TooltipGroup>
        </SidebarFooter>
      </Sidebar>

      <SidebarInset
        className={cn(
          'min-w-0 overflow-x-clip',
          isViewportLockedView && 'h-[calc(100svh/var(--noone-css-zoom,1))] overflow-hidden'
        )}
      >
        <PageScrollBar enabled={!isViewportLockedView} topOffset={48} />
        <header className="window-drag titlebar-inset-when-collapsed sticky top-0 z-20 flex h-12 shrink-0 items-center justify-between gap-3 border-b bg-background/95 px-4 backdrop-blur-xs transition-[padding] duration-250 ease-(--nav-ease)">
          <div className="flex min-w-0 items-center gap-3">
            <SidebarTrigger />
            <h1
              className="truncate font-heading text-sm font-semibold"
              data-testid="hub-page-title"
            >
              {pageTitle[tab]}
            </h1>
          </div>

          <div className="flex shrink-0 items-center gap-3">
            <Button
              variant="outline"
              size="sm"
              className="gap-2 text-muted-foreground hover:text-foreground"
              data-testid="quick-switcher-trigger"
              onClick={() => setQuickOpen(true)}
            >
              <HugeiconsIcon icon={Search01Icon} strokeWidth={2} className="size-4" />
              <span className="hidden sm:inline">{t('nav.search')}</span>
              <span className="hidden font-mono text-3xs text-muted-foreground sm:inline">
                {isMacPlatform ? '⌘K' : 'Ctrl+K'}
              </span>
            </Button>

            {openWindowCount > 0 && (
              <DropdownMenu
                open={windowsMenuOpen}
                onOpenChange={(next) => {
                  setWindowsMenuOpen(next);
                  if (next) probeBrowserSiteWindows();
                }}
              >
                <DropdownMenuTrigger
                  render={
                    <Button
                      type="button"
                      variant="ghost"
                      size="sm"
                      className="gap-2 px-2 text-xs text-muted-foreground hover:text-foreground"
                      data-testid="open-windows-count"
                    />
                  }
                >
                  <HugeiconsIcon icon={AppWindowIcon} strokeWidth={2} className="size-4" />
                  <span className="tabular-nums">
                    {openWindowCount}{' '}
                    {openWindowCount === 1 ? t('nav.open_window_one') : t('nav.open_window_many')}
                  </span>
                </DropdownMenuTrigger>
                <DropdownMenuContent
                  align="end"
                  className="w-60 p-1"
                  data-testid="open-windows-menu"
                >
                  {Array.from(openSiteIds).map((id) => {
                    const st = sites.find((s) => s.id === id);
                    return (
                      <DropdownMenuItem
                        key={id}
                        className="justify-between gap-2"
                        onClick={() => {
                          if (st) void handleEnterSite(st);
                        }}
                      >
                        <span className="truncate font-medium text-foreground">
                          {st?.name || id}
                        </span>
                        <span className="font-mono text-3xs text-muted-foreground">
                          {st ? getRuntimeMeta(st.runtime, t).label : ''}
                        </span>
                      </DropdownMenuItem>
                    );
                  })}
                </DropdownMenuContent>
              </DropdownMenu>
            )}
            <TooltipGroup tight side="bottom" sideOffset={4} className="flex items-center gap-2">
              <UpdateHeaderButton currentVersion={workspace?.app_version} />
              <NotificationBell />
            </TooltipGroup>
          </div>
        </header>

        <SidebarMain
          className={cn(
            'mx-auto w-full max-w-[1440px] gap-6 px-6',
            isTrafficProfilesView || isRelayPipelinesView || isGeneratorView
              ? 'overflow-hidden pt-4 pb-0'
              : isSettingsView
                ? 'overflow-hidden pt-6 pb-0'
                : isSitesFleetView
                  ? 'overflow-hidden pt-6 pb-4'
                  : 'py-6'
          )}
        >
          {initialLoading ? (
            <div className="flex flex-1 flex-col gap-4" data-testid="hub-initial-loading">
              <div className="flex flex-col gap-3">
                <div className="flex flex-wrap items-center justify-between gap-3">
                  <div className="flex flex-wrap items-center gap-2">
                    <Skeleton className="h-8 w-56 rounded-md" />
                    <Skeleton className="h-8 w-28 rounded-md" />
                    <Skeleton className="h-8 w-28 rounded-md" />
                  </div>
                  <Skeleton className="h-8 w-24 rounded-md" />
                </div>
                <div className="flex flex-col divide-y divide-border/70">
                  <div className="flex items-center gap-4 py-3">
                    <Skeleton className="h-4 w-32" />
                    <Skeleton className="h-4 w-20" />
                    <Skeleton className="h-4 w-44" />
                    <Skeleton className="ml-auto h-4 w-20" />
                  </div>
                  {Array.from({ length: 4 }, (_, i) => (
                    <div key={i} className="flex items-center gap-4 py-3">
                      <Skeleton className="h-4 w-36" />
                      <Skeleton className="h-4 w-16" />
                      <Skeleton className="h-4 w-56 max-w-full flex-1" />
                      <Skeleton className="ml-auto h-4 w-20" />
                    </div>
                  ))}
                </div>
              </div>
            </div>
          ) : initialError && tab !== 'settings' ? (
            <FailedState
              size="page"
              error={initialError}
              title={t('empty.hub_failed')}
              reassurance={t('empty.hub_failed_safe')}
              onRetry={() => void loadInitialWorkspace(true)}
              retrying={retryingInitial}
              data-testid="hub-initial-error"
              retryTestId="hub-initial-retry-btn"
            />
          ) : (
            <div
              key={tab}
              className={cn(
                'noone-view-enter flex flex-1 flex-col gap-6',
                isViewportLockedView && 'min-h-0 overflow-hidden'
              )}
            >
              <RouteErrorBoundary
                resetKey={`${tab}:${selectedGroupId ?? ''}`}
                onGoHome={() => {
                  switchHubTab('home');
                  setSelectedGroupId(null);
                }}
              >
                <Suspense fallback={<HubViewLoading />}>
                  {(tab === 'home' || (tab === 'sites' && !selectedGroupId)) && (
                    <HomeView
                      sites={sites}
                      groups={groups}
                      openSiteIds={openSiteIds}
                      autoOpenCreateSite={pendingCreateSite}
                      initialCreateRuntime={pendingCreateRuntime}
                      initialCreateProfileId={pendingCreateProfileId}
                      initialCreateConnectionPatch={pendingCreateConnectionPatch}
                      onConsumeAutoOpenCreateSite={() => {
                        setPendingCreateSite(false);
                        setPendingCreateRuntime(undefined);
                        setPendingCreateProfileId(undefined);
                        setPendingCreateConnectionPatch(undefined);
                      }}
                      initialSearchQuery={pendingGlobalSearch?.query}
                      searchQuerySyncNonce={pendingGlobalSearch?.nonce ?? 0}
                      onEnterSite={handleEnterSite}
                      onRefresh={refreshAll}
                      onSelectGroup={handleSelectGroup}
                      onCreateGroup={handleOpenCreateGroup}
                      onOpenTrafficProfilesLibrary={() => switchHubTab('traffic-profiles')}
                      onOpenGenerator={openGeneratorWithProfile}
                      onOpenProxyPresetsSettings={() => {
                        setSettingsTab('proxy_presets');
                        switchHubTab('settings');
                      }}
                      onOpenOpsecSettings={() => {
                        setSettingsTab('opsec');
                        switchHubTab('settings');
                      }}
                      onOpenTunnelProxies={() => switchHubTab('tunnel-proxies')}
                      onOpenMcpAccess={() => switchHubTab('mcp')}
                    />
                  )}
                  {tab === 'sites' && selectedGroupId && (
                    <SitesView
                      sites={sites}
                      groups={groups}
                      selectedGroupId={selectedGroupId}
                      openSiteIds={openSiteIds}
                      onSelectGroup={handleSelectGroup}
                      onSearchAllSites={(query) => {
                        setPendingGlobalSearch({ query, nonce: Date.now() });
                        switchHubTab('home');
                        setSelectedGroupId(null);
                      }}
                      onCreateGroup={handleOpenCreateGroup}
                      onEnterSite={handleEnterSite}
                      onRefresh={refreshAll}
                      onOpenTrafficProfilesLibrary={() => switchHubTab('traffic-profiles')}
                      onOpenGenerator={openGeneratorWithProfile}
                      onOpenProxyPresetsSettings={() => {
                        setSettingsTab('proxy_presets');
                        switchHubTab('settings');
                      }}
                      onOpenOpsecSettings={() => {
                        setSettingsTab('opsec');
                        switchHubTab('settings');
                      }}
                      onOpenTunnelProxies={() => switchHubTab('tunnel-proxies')}
                    />
                  )}
                  {tab === 'generator' && (
                    <GeneratorView
                      initialProfileId={generatorProfileId}
                      profileJumpNonce={generatorProfileJumpNonce}
                      draftConsumedNonce={generatorDraftConsumedNonce}
                      sessionSnapshot={generatorSession}
                      onSessionSnapshotChange={setGeneratorSession}
                      pairModalOpen={pairModalOpen}
                      onOpenTrafficProfilesLibrary={() => switchHubTab('traffic-profiles')}
                      onPairSite={(rt, profileId, connectionPatch, trafficProfile, draftId) => {
                        setPairModalDefaults({
                          runtime: rt,
                          profileId,
                          trafficProfile,
                          connectionPatch,
                          draftId,
                        });
                        setPairModalOpen(true);
                      }}
                    />
                  )}
                  {tab === 'traffic-profiles' && (
                    <TrafficProfilesView
                      sites={sites}
                      onRefreshSites={() => refreshAll()}
                      onOpenGenerator={openGeneratorWithProfile}
                    />
                  )}
                  {tab === 'relay-pipelines' && (
                    <RelayPipelinesView sites={sites} onRefreshSites={() => refreshAll()} />
                  )}
                  {tab === 'tunnel-proxies' && <TunnelProxiesView sites={sites} />}
                  {tab === 'mcp' && (
                    <MCPView
                      sites={sites}
                      groups={groups}
                      initialStatus={workspace?.mcp_status}
                      onRefreshSites={() => refreshAll()}
                      onCreateSite={() => {
                        setPendingCreateSite(true);
                        switchHubTab('home');
                        setSelectedGroupId(null);
                      }}
                    />
                  )}
                  {tab === 'local' && <LocalDataView sites={sites} />}
                  {tab === 'settings' && (
                    <SettingsView
                      themeMode={themeMode}
                      resolvedDark={resolvedDark}
                      onChangeTheme={setThemeMode}
                      appearance={appearance}
                      onUpdateAppearance={updateAppearance}
                      onResetAppearance={resetAppearance}
                      workspace={workspace}
                      sessionSource={sessionSource}
                      onRefreshWorkspace={() => refreshAll()}
                      activeTab={settingsTab}
                      onChangeTab={setSettingsTab}
                    />
                  )}
                </Suspense>
              </RouteErrorBoundary>
            </div>
          )}
        </SidebarMain>
      </SidebarInset>

      <DeferredSiteConfigModal
        open={pairModalOpen}
        onOpenChange={(nextOpen) => {
          setPairModalOpen(nextOpen);
          if (!nextOpen) {
            setPairModalDefaults({});
          }
        }}
        site={null}
        groups={groups}
        allSites={sites}
        defaultGroupId={DEFAULT_GROUP_ID}
        defaultRuntime={pairModalDefaults.runtime}
        defaultTrafficProfileId={pairModalDefaults.profileId}
        defaultTrafficProfile={pairModalDefaults.trafficProfile}
        hideTrafficProfileSelector
        defaultConnectionPatch={pairModalDefaults.connectionPatch}
        defaultDraftId={pairModalDefaults.draftId}
        onOpenTrafficProfilesLibrary={() => switchHubTab('traffic-profiles')}
        onOpenGenerator={openGeneratorWithProfile}
        onOpenProxyPresetsSettings={() => {
          setSettingsTab('proxy_presets');
          switchHubTab('settings');
        }}
        onOpenOpsecSettings={() => {
          setSettingsTab('opsec');
          switchHubTab('settings');
        }}
        onSwitchToImport={() => setPairImportModalOpen(true)}
        onCreated={async (created, { enterAfter }) => {
          setGeneratorSession((prev) => (prev ? { ...prev, draftState: null } : prev));
          setGeneratorDraftConsumedNonce((n) => n + 1);
          await refreshAll(created.id);
          if (enterAfter) {
            await handleEnterSite(created);
          } else {
            pushToast(t('sites.toast_added', { name: created.name }), 'success', 5500, {
              label: t('sites.enter_site'),
              testId: 'enter-created-site-btn',
              onClick: () => void handleEnterSite(created),
            });
          }
        }}
      />

      <DeferredImportSiteModal
        open={pairImportModalOpen}
        onOpenChange={setPairImportModalOpen}
        groups={groups}
        defaultGroupId={DEFAULT_GROUP_ID}
        onManageProxyPresets={() => {
          setSettingsTab('proxy_presets');
          switchHubTab('settings');
        }}
        onImported={(res, { enterSite }) =>
          finalizeSiteShareImport(res, {
            enterSite,
            t,
            onRefresh: refreshAll,
            onEnterSite: handleEnterSite,
          })
        }
      />

      <GroupModal
        open={groupModalOpen}
        onOpenChange={setGroupModalOpen}
        groups={groups}
        editingGroup={editingGroup}
        defaultParentId={newGroupParentId}
        onSaved={async (saved, mode) => {
          await refreshAll('');
          if (saved.parent_id) {
            setExpandedGroupIds((prev) => {
              const next = new Set(prev);
              next.add(saved.parent_id!);
              saveExpandedGroups(next);
              return next;
            });
          }
          if (mode === 'create') {
            switchHubTab('sites');
            setSelectedGroupId(saved.id);
          }
        }}
      />

      <AlertDialog
        open={Boolean(deleteGroupTarget)}
        onOpenChange={(open) => {
          if (!open && !deletingGroup) setDeleteGroupTarget(null);
        }}
      >
        <AlertDialogContent data-testid="delete-group-modal">
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t('groups.delete_title', { name: deleteGroupTarget?.group.name || '' })}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {(() => {
                if (!deleteGroupTarget) return null;
                const subCount = deleteGroupTarget.descendantGroupCount;
                const affectedSiteCount = deleteGroupTarget.totalSiteCount;
                const descendantIds = getDescendantGroupIds(groups, deleteGroupTarget.group.id);
                const liveSiteCount = sites.filter((s) =>
                  descendantIds.has(s.group_id || DEFAULT_GROUP_ID)
                ).length;
                const count = Math.max(affectedSiteCount, liveSiteCount);
                let subPart = '';
                if (subCount === 1) subPart = t('groups.delete_desc_sub_one');
                else if (subCount > 1)
                  subPart = t('groups.delete_desc_sub_many', { count: subCount });
                let sitePart = t('groups.delete_desc_no_sites');
                if (count === 1) sitePart = t('groups.delete_desc_sites_one');
                else if (count > 1) sitePart = t('groups.delete_desc_sites_many', { count });
                return `${t('groups.delete_desc_base', { name: deleteGroupTarget.group.name })}${subPart}${sitePart}`;
              })()}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deletingGroup}>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              data-testid="confirm-delete-group-btn"
              disabled={deletingGroup}
              onClick={(e) => {
                e.preventDefault();
                void handleConfirmDeleteGroup();
              }}
            >
              {showDeletingGroupSpinner && <Spinner data-icon="inline-start" />}
              {t('groups.delete_confirm')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <QuickSwitcher
        open={quickOpen}
        onOpenChange={setQuickOpen}
        sites={sites}
        groups={groups}
        openSiteIds={openSiteIds}
        onEnterSite={handleEnterSite}
        onSelectGroup={handleSelectGroup}
        onSwitchHubTab={switchHubTab}
        onNewSite={() => {
          setPendingCreateSite(true);
          switchHubTab('home');
          setSelectedGroupId(null);
        }}
        onGenerateArtifact={() => switchHubTab('generator')}
      />
      <OpsecAlertHost />
      <Toaster />
      <NotificationHost />
    </SidebarProvider>
  );
}

function SessionTokenGuide({
  authError,
  onAuthenticated,
  onRetry,
}: {
  authError: boolean;
  onAuthenticated: () => void;
  onRetry: () => void;
}) {
  const { t, locale } = useI18n();
  const { themeMode, resolvedDark, setThemeMode } = useSyncedTheme();
  useSyncedAppearance(resolvedDark);
  const [workspace, setWorkspace] = useState<WorkspaceInfo | null>(null);
  const [probing, setProbing] = useState(true);
  const [enteringDev, setEnteringDev] = useState(false);
  const [devErrorInfo, setDevErrorInfo] = useState<AppError | null>(null);
  const probeSeqRef = useRef(0);

  const probeWorkspace = useCallback(async () => {
    const seq = ++probeSeqRef.current;
    setProbing(true);
    setDevErrorInfo(null);
    try {
      const ws = await api.getWorkspace();
      if (seq !== probeSeqRef.current) return;
      setWorkspace(ws);
      if (ws.authenticated && hasSessionToken()) {
        onAuthenticated();
      }
    } catch {
      if (seq !== probeSeqRef.current) return;
      setWorkspace(null);
    } finally {
      if (seq === probeSeqRef.current) {
        setProbing(false);
      }
    }
  }, [onAuthenticated]);

  useEffect(() => {
    probeWorkspace().catch(() => {});
  }, [probeWorkspace]);

  const handleEnterDevSession = useCallback(async () => {
    setEnteringDev(true);
    setDevErrorInfo(null);
    try {
      const res = await api.createDevBrowserSession();
      setDevBrowserSessionToken(res.token);
      onAuthenticated();
    } catch (err) {
      setDevErrorInfo(classifyError(err, locale));
    } finally {
      setEnteringDev(false);
    }
  }, [locale, onAuthenticated]);

  const handleReload = useCallback(() => {
    if (bootstrapDevBrowserSessionFromHash()) {
      onAuthenticated();
      return;
    }
    if (authError && hasSessionToken()) {
      onRetry();
      return;
    }
    probeWorkspace().catch(() => {});
  }, [authError, onAuthenticated, onRetry, probeWorkspace]);

  const canEnterDevSession = Boolean(workspace?.dev_browser_entry);
  const apiAddressDisplay = probing ? '…' : workspace?.api_url || t('auth.api_unreachable_value');
  const workspaceDisplay = probing ? '…' : workspace?.workspace_dir || '—';

  const expectedDevOrigin = useMemo(() => {
    if (!workspace?.dev_url) return '';
    try {
      return new URL(workspace.dev_url).origin;
    } catch {
      return workspace.dev_url.replace(/\/+$/, '');
    }
  }, [workspace?.dev_url]);
  const currentOrigin = typeof window !== 'undefined' ? window.location.origin : '';
  const hasDevOriginMismatch = Boolean(
    workspace?.dev_mode && expectedDevOrigin && currentOrigin && expectedDevOrigin !== currentOrigin
  );

  let sessionStatusLabel = t('auth.status_token_missing');
  let sessionDotClass = 'bg-status-warn';
  if (probing) {
    sessionStatusLabel = t('auth.status_checking');
    sessionDotClass = 'bg-muted-foreground/50';
  } else if (!workspace) {
    sessionStatusLabel = t('auth.status_unreachable');
    sessionDotClass = 'bg-destructive';
  } else if (authError) {
    sessionStatusLabel = t('auth.status_expired');
    sessionDotClass = 'bg-destructive';
  } else if (canEnterDevSession) {
    sessionStatusLabel = t('auth.status_dev_ready');
    sessionDotClass = 'bg-status-ok';
  }

  return (
    <div
      className="flex min-h-screen flex-col items-center justify-center bg-background px-6 py-8 text-foreground"
      data-testid="session-token-guide"
    >
      <div className="absolute top-4 right-4 flex items-center gap-1">
        <LocaleSwitcher />
        <ThemeSwitcher themeMode={themeMode} resolvedDark={resolvedDark} onChange={setThemeMode} />
      </div>

      <div className="flex w-full max-w-xl flex-col gap-4 rounded-4xl border border-border bg-card p-6 shadow-sm">
        <div className="flex items-start gap-3">
          <div className="flex size-9 shrink-0 items-center justify-center rounded-md border border-border bg-muted/50 text-primary">
            <HugeiconsIcon icon={Key01Icon} strokeWidth={2} className="size-4" />
          </div>
          <div className="flex flex-col gap-1">
            <h1 className="font-heading text-base font-semibold tracking-tight">
              <ZhHeadingText>{t('auth.token_title')}</ZhHeadingText>
            </h1>
            <p className="text-xs leading-relaxed text-muted-foreground">{t('auth.token_desc')}</p>
          </div>
        </div>

        {authError && (
          <Alert variant="destructive" data-testid="session-expired-notice">
            <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} />
            <AlertTitle>{t('auth.status_expired')}</AlertTitle>
            <AlertDescription>{t('auth.session_expired_notice')}</AlertDescription>
          </Alert>
        )}

        {hasDevOriginMismatch && workspace?.dev_url && (
          <Alert
            className="border-status-warn/40 bg-status-warn/10 text-status-warn"
            data-testid="dev-origin-mismatch-alert"
          >
            <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="text-status-warn" />
            <AlertTitle>{t('auth.dev_origin_mismatch_title')}</AlertTitle>
            <AlertDescription className="flex flex-col gap-2 text-xs">
              <span>
                {t('auth.dev_origin_mismatch_desc', {
                  current: currentOrigin,
                  expected: expectedDevOrigin,
                })}
              </span>
              <div>
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  onClick={() => window.location.assign(workspace.dev_url!)}
                >
                  {t('auth.dev_origin_open_expected', { url: workspace.dev_url })}
                </Button>
              </div>
            </AlertDescription>
          </Alert>
        )}

        <dl
          data-testid="session-status-panel"
          className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-2 rounded-md border border-border bg-muted/25 px-4 py-3 text-xs"
        >
          <dt className="text-muted-foreground">{t('auth.status_api')}</dt>
          <TruncatedTooltip
            as="dd"
            data-testid="session-status-api-url"
            className="font-mono text-foreground"
            content={apiAddressDisplay}
          >
            {apiAddressDisplay}
          </TruncatedTooltip>
          <dt className="text-muted-foreground">{t('auth.status_workspace')}</dt>
          <TruncatedTooltip
            as="dd"
            data-testid="session-status-workspace"
            className="font-mono text-foreground"
            content={workspaceDisplay}
          >
            {workspaceDisplay}
          </TruncatedTooltip>
          <dt className="text-muted-foreground">{t('auth.status_session')}</dt>
          <dd
            data-testid="session-status-state"
            className="flex items-center gap-2 text-foreground"
          >
            <span
              aria-hidden="true"
              className={cn('size-2 shrink-0 rounded-full', sessionDotClass)}
            />
            <span className="truncate">{sessionStatusLabel}</span>
          </dd>
        </dl>

        {canEnterDevSession && (
          <div
            data-testid="dev-browser-entry-card"
            className="flex flex-col gap-3 rounded-2xl border border-primary/30 bg-primary/5 p-3 text-xs"
          >
            <div className="flex flex-col gap-1">
              <span className="font-medium text-foreground">{t('auth.dev_entry_title')}</span>
              <p className="leading-relaxed text-muted-foreground">{t('auth.dev_entry_desc')}</p>
            </div>
            {devErrorInfo && (
              <div
                className="flex flex-col gap-1 rounded-md border border-destructive/30 bg-destructive/8 p-2 text-destructive"
                data-testid="dev-browser-entry-error"
              >
                <p className="font-medium">
                  {t('auth.dev_entry_failed', {
                    error: formatErrorMessage(devErrorInfo, locale),
                  })}
                </p>
                {devErrorInfo.technicalDetail && (
                  <p className="font-mono text-2xs break-all text-destructive/90">
                    {t('auth.dev_entry_detail_label')}: {devErrorInfo.technicalDetail}
                  </p>
                )}
              </div>
            )}
            <div className="flex items-center justify-end">
              <Button
                size="sm"
                data-testid="enter-dev-session-btn"
                disabled={enteringDev}
                onClick={handleEnterDevSession}
              >
                {enteringDev ? (
                  <Spinner data-icon="inline-start" />
                ) : (
                  <HugeiconsIcon icon={ArrowRight01Icon} strokeWidth={2} data-icon="inline-start" />
                )}
                {enteringDev ? t('auth.dev_entry_connecting') : t('auth.dev_entry_action')}
              </Button>
            </div>
          </div>
        )}

        <div className="flex flex-col gap-3 border-t border-border pt-4 text-xs">
          <div className="flex flex-col gap-2">
            <span className="font-medium text-foreground">{t('auth.option1_title')}</span>
            <p className="text-muted-foreground">{t('auth.option1_desc')}</p>
          </div>

          <div className="flex flex-col gap-2">
            <span className="font-medium text-foreground">{t('auth.option2_title')}</span>
            <ScrollArea
              as="pre"
              orientation="horizontal"
              className="rounded-md border border-border bg-muted/40"
              viewportClassName="p-3 pb-4 font-mono text-2xs text-foreground"
              padContent={false}
            >
              ./build/bin/noone-desktop -headless -workspace /tmp/noone-ws -static-dir frontend/dist
            </ScrollArea>
            <p className="text-muted-foreground">{t('auth.option2_desc')}</p>
          </div>
        </div>

        <div className="flex items-center justify-end gap-2 border-t border-border pt-4">
          <Button
            variant="outline"
            size="sm"
            data-testid="session-guide-reload-btn"
            disabled={probing}
            onClick={handleReload}
          >
            <HugeiconsIcon
              icon={RefreshIcon}
              strokeWidth={2}
              data-icon="inline-start"
              className={cn(probing && 'animate-spin')}
            />
            {t('auth.reload')}
          </Button>
        </div>
      </div>
    </div>
  );
}

export default function App() {
  const [authError, setAuthError] = useState(false);
  const [, setSessionRevision] = useState(0);

  const handleAuthenticated = useCallback(() => {
    setAuthError(false);
    setSessionRevision((n) => n + 1);
  }, []);

  const handleUnauthorized = useCallback(() => {
    clearDevBrowserSessionToken();
    setAuthError(true);
  }, []);

  useEffect(() => {
    setUnauthorizedHandler(() => {
      handleUnauthorized();
    });
    return () => setUnauthorizedHandler(null);
  }, [handleUnauthorized]);

  const handleLeaveDevSession = useCallback(() => {
    clearDevBrowserSessionToken();
    setAuthError(false);
    setSessionRevision((n) => n + 1);
  }, []);

  const siteId = parseSiteRoute(
    window.location.pathname,
    window.location.search,
    window.location.hash
  );
  if (!hasSessionToken() || authError) {
    return (
      <SessionTokenGuide
        authError={authError}
        onAuthenticated={handleAuthenticated}
        onRetry={() => window.location.reload()}
      />
    );
  }

  if (siteId) {
    return (
      <RouteErrorBoundary
        resetKey={`site:${siteId}`}
        onGoHome={() => {
          window.location.assign('/');
        }}
      >
        <Suspense fallback={<RouteLoading />}>
          <SiteWorkspaceWindow siteId={siteId} />
        </Suspense>
      </RouteErrorBoundary>
    );
  }
  return (
    <MainControlWindow
      onUnauthorized={handleUnauthorized}
      onLeaveDevSession={handleLeaveDevSession}
    />
  );
}
