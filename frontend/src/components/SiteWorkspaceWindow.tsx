import {
  lazy,
  memo,
  Suspense,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Activity01Icon,
  Alert02Icon,
  AppWindowIcon,
  BinocularsIcon,
  CodeIcon,
  CommandLineIcon,
  CpuIcon,
  Database01Icon,
  Database02Icon,
  Folder01Icon,
  Globe02Icon,
  Link01Icon,
  PuzzleIcon,
  Radar01Icon,
  Search01Icon,
  Settings01Icon,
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
import { FilesNavTransferBadge } from '@/components/FilesNavTransferBadge';
import { ProbeElapsedIndicator } from '@/components/ProbeElapsedIndicator';
import { EmptyState } from '@/components/empty/EmptyState';
import { FailedState } from '@/components/empty/FailedState';
import { MobileSidebarAutoClose, RouteErrorBoundary } from '@/components/RouteErrorBoundary';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { useSitePreferences } from '@/hooks/useSitePreferences';
import { TabActiveProvider } from '@/hooks/useTabActive';
import { useSiteTransfers } from '@/hooks/useSiteTransfers';
import { parseDotNetExecQueryParams } from '@/lib/dotnet/dotnetExecHelpers';
import { parseJavaExecQueryParams } from '@/lib/java/javaExecHelpers';
import { parseJavaInspectorQueryParams } from '@/lib/java/javaInspectorHelpers';
import type {
  DotNetExecPanelId,
  JavaExecBridgeTarget,
  JavaExecPanelId,
  JavaInspectorBridgeTarget,
  JavaInspectorPanelId,
} from '@/types';
import { DeferredSiteConfigModal as SiteConfigModal } from '@/components/DeferredSiteConfigModal';
import { QuickSwitcher } from '@/components/QuickSwitcher';
import { ConnectionInspectorPopover } from '@/components/sites/ConnectionInspectorPopover';
import { formatTransportLabel, renderStatusBadge } from '@/components/sites/siteBadges';
import { UpdateHeaderButton } from '@/components/UpdateHeaderButton';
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
import { Kbd } from '@/components/ui/kbd';
import { MiddleTruncate } from '@/components/ui/middle-truncate';
import { PageScrollProvider, usePageScrollRegistry } from '@/components/ui/page-scroll-context';
import { PageScrollBar } from '@/components/ui/scroll-area';
import { Separator } from '@/components/ui/separator';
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
  SidebarMain,
  SidebarMenu,
  SidebarMenuBadge,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarProvider,
  SidebarTrigger,
} from '@/components/ui/sidebar';
import { SkipLink } from '@/components/ui/skip-link';
import { Skeleton } from '@/components/ui/skeleton';
import { Spinner } from '@/components/ui/spinner';
import { Toaster, pushToast } from '@/components/ui/toast';
import { OpsecAlertHost } from '@/components/OpsecAlertHost';
import {
  NotificationBell,
  NotificationHost,
  pushNotification,
  useDocumentTitleWithNotifications,
} from '@/components/ui/notifications';
import { syncUpdateStatusFromServer } from '@/lib/appUpdateStore';
import { listCachedDirs } from '@/lib/fsCache';
import type { HubTab } from '@/lib/hubRoute';
import { hasBlockingModal, isEditableKeyboardTarget } from '@/lib/keyboard';
import { resolveQuickSwitcherShortcutAction } from '@/lib/quickSwitcherHelpers';
import { useI18n, type TranslateFn } from '@/lib/i18n';
import { getRuntimeMeta } from '@/lib/runtimeMeta';
import { formatLocalDateTime, formatRelativeTime } from '@/lib/time';
import { hasTrafficProfileDrift, shortContractHash } from '@/lib/traffic/trafficProfile';
import {
  buildSiteWindowUrl,
  focusControlHubWindow,
  openSiteInNewTab,
  openSiteManagementWindow,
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
  SiteDatabasePreferences,
  SiteDiagnosticsPreferences,
  SiteFilesPreferences,
  SiteGroup,
  SiteHTTPRepeaterPreferences,
  SitePortScanPreferences,
  SiteProcNetPreferences,
  SiteTab,
  SiteTerminalPreferences,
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

const loadFileManagerView = () => import('@/components/FileManagerView');
const loadPortScanView = () => import('@/components/PortScanView');
const loadProcNetView = () => import('@/components/ProcNetView');
const loadHttpRepeaterView = () => import('@/components/HttpRepeaterView');
const loadJavaContainerView = () => import('@/components/JavaContainerView');
const loadDotNetContainerView = () => import('@/components/DotNetContainerView');
const loadDotNetExecView = () => import('@/components/DotNetExecView');
const loadJavaExecView = () => import('@/components/JavaExecView');
const loadJavaInspectorView = () => import('@/components/JavaInspectorView');
const loadPluginsView = () => import('@/components/PluginsView');
const loadDatabaseView = () => import('@/components/database/DatabaseView');
const loadReconView = () => import('@/components/ReconView');

const FileManagerView = lazy(() =>
  loadFileManagerView().then((module) => ({ default: module.FileManagerView }))
);
const PortScanView = lazy(() =>
  loadPortScanView().then((module) => ({ default: module.PortScanView }))
);
const ProcNetView = lazy(() =>
  loadProcNetView().then((module) => ({ default: module.ProcNetView }))
);
const HttpRepeaterView = lazy(() =>
  loadHttpRepeaterView().then((module) => ({ default: module.HttpRepeaterView }))
);
const JavaContainerView = lazy(() =>
  loadJavaContainerView().then((module) => ({ default: module.JavaContainerView }))
);
const DotNetContainerView = lazy(() =>
  loadDotNetContainerView().then((module) => ({ default: module.DotNetContainerView }))
);
const DotNetExecView = lazy(() =>
  loadDotNetExecView().then((module) => ({ default: module.DotNetExecView }))
);
const JavaExecView = lazy(() =>
  loadJavaExecView().then((module) => ({ default: module.JavaExecView }))
);
const JavaInspectorView = lazy(() =>
  loadJavaInspectorView().then((module) => ({ default: module.JavaInspectorView }))
);
const PluginsView = lazy(() =>
  loadPluginsView().then((module) => ({ default: module.PluginsView }))
);
const DatabaseView = lazy(() =>
  loadDatabaseView().then((module) => ({ default: module.DatabaseView }))
);
const ReconView = lazy(() => loadReconView().then((module) => ({ default: module.ReconView })));

const KeepAliveTabPanel = memo(
  function KeepAliveTabPanel({
    active,
    viewportLocked,
    children,
  }: {
    active: boolean;
    viewportLocked: boolean;
    children: ReactNode;
  }) {
    const ref = useRef<HTMLDivElement | null>(null);
    useEffect(() => {
      const el = ref.current;
      if (!el) return;
      if (active) {
        el.removeAttribute('inert');
      } else {
        el.setAttribute('inert', '');
      }
    }, [active]);

    let panelClassName =
      'pointer-events-none invisible absolute inset-0 overflow-hidden [content-visibility:hidden]';
    if (viewportLocked) {
      panelClassName = active
        ? 'absolute inset-0 flex min-h-0 min-w-0 flex-col gap-6 overflow-hidden'
        : 'pointer-events-none invisible absolute inset-0 flex min-h-0 min-w-0 flex-col gap-6 overflow-hidden [content-visibility:hidden]';
    } else if (active) {
      panelClassName = 'flex min-w-0 flex-1 flex-col gap-6';
    }

    return (
      <div ref={ref} aria-hidden={!active || undefined} className={panelClassName}>
        {children}
      </div>
    );
  },
  (prev, next) => !prev.active && !next.active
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
  if (tab === 'container')
    return toolsOk && (site?.runtime === 'java' || site?.runtime === 'dotnet');
  if (tab === 'dotnet_exec') return toolsOk && site?.runtime === 'dotnet';
  if (tab === 'java_exec' || tab === 'java_inspector') return toolsOk && site?.runtime === 'java';
  return toolsOk;
}

function canRenderSiteTab(site: Site | null, tab: SiteTab, cachedMode: boolean): boolean {
  return (
    canUseSiteTab(site, tab, cachedMode) ||
    (tab === 'java_inspector' && Boolean(site) && site?.runtime !== 'java')
  );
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
    raw === 'container' ||
    raw === 'dotnet_exec' ||
    raw === 'java_exec' ||
    raw === 'java_inspector' ||
    raw === 'plugins' ||
    raw === 'database' ||
    raw === 'recon'
  ) {
    return { tab: raw, filesView: 'browser', mode };
  }
  if (mode) {
    return { tab: 'diagnostics', filesView: 'browser', mode };
  }
  return null;
}

const WORKSPACE_TAB_ORDER: readonly SiteTab[] = [
  'diagnostics',
  'files',
  'terminal',
  'database',
  'portscan',
  'procnet',
  'http_repeater',
  'recon',
  'container',
  'dotnet_exec',
  'java_exec',
  'java_inspector',
  'plugins',
];

const MAX_WORKSPACE_NUMERIC_SHORTCUT = 9;

function getRenderedWorkspaceTabs(runtime: Site['runtime'] | undefined): readonly SiteTab[] {
  if (runtime === 'java') {
    return WORKSPACE_TAB_ORDER.filter((t) => t !== 'dotnet_exec');
  }
  if (runtime === 'dotnet') {
    return WORKSPACE_TAB_ORDER.filter((t) => t !== 'java_exec' && t !== 'java_inspector');
  }
  return WORKSPACE_TAB_ORDER.filter(
    (t) => t !== 'container' && t !== 'dotnet_exec' && t !== 'java_exec' && t !== 'java_inspector'
  );
}

function getWorkspaceTabShortcutNumber(
  runtime: Site['runtime'] | undefined,
  tab: SiteTab
): number | null {
  const index = getRenderedWorkspaceTabs(runtime).indexOf(tab);
  if (index < 0 || index >= MAX_WORKSPACE_NUMERIC_SHORTCUT) return null;
  return index + 1;
}

const SHORTCUT_HOLD_DELAY_MS = 800;

function renderShortcutKeys(shortcut: string) {
  if (shortcut.startsWith('⌘') && shortcut.length > 1) {
    return (
      <span className="inline-flex items-center gap-1">
        <span>⌘</span>
        <span>{shortcut.slice(1)}</span>
      </span>
    );
  }
  return shortcut;
}

function renderShortcutTooltip(label: string, shortcut?: string) {
  if (!shortcut) return label;
  return (
    <span className="inline-flex items-center gap-2">
      <span>{label}</span>
      <Kbd className="h-4 min-w-4 border-border/80 bg-muted/60 text-2xs leading-none">
        {renderShortcutKeys(shortcut)}
      </Kbd>
    </span>
  );
}

export function SiteWorkspaceWindow({ siteId }: Props) {
  const initialRouteFromUrl = useRef<InitialSiteRoute | null>(parseInitialRoute());
  const [site, setSite] = useState<Site | null>(null);
  const sitePrefsController = useSitePreferences(siteId);
  const {
    preferences: sitePreferences,
    refresh: refreshSitePreferences,
    updatePreferences: updateSitePreferences,
  } = sitePrefsController;
  const [cacheSummary, setCacheSummary] = useState<SiteCacheSummary | null>(null);
  const [groups, setGroups] = useState<SiteGroup[]>([]);
  const [allSites, setAllSites] = useState<Site[]>([]);
  const [openSiteIds, setOpenSiteIds] = useState<Set<string>>(() => new Set([siteId]));
  const [quickOpen, setQuickOpen] = useState(false);
  const quickDataFetchSeqRef = useRef(0);
  const [workspace, setWorkspace] = useState<WorkspaceInfo | null>(null);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [transportChanging, setTransportChanging] = useState(false);
  const [inspectorOpen, setInspectorOpen] = useState(false);
  const [inspectorError, setInspectorError] = useState('');
  const [shortcutPeekVisible, setShortcutPeekVisible] = useState(false);
  const shortcutHoldTimerRef = useRef<number | null>(null);
  const shortcutPeekVisibleRef = useRef(false);
  const [liveAnnouncement, setLiveAnnouncement] = useState<{ seq: number; text: string }>({
    seq: 0,
    text: '',
  });
  const [loadError, setLoadError] = useState('');
  const [loadErrorRaw, setLoadErrorRaw] = useState<unknown>(null);
  const [siteDeleted, setSiteDeleted] = useState(false);
  const [tab, setTab] = useState<SiteTab>(() => initialRouteFromUrl.current?.tab ?? 'diagnostics');
  const [visitedTabs, setVisitedTabs] = useState<ReadonlySet<SiteTab>>(
    () => new Set([initialRouteFromUrl.current?.tab ?? 'diagnostics'])
  );
  const [filesResetNonce, setFilesResetNonce] = useState(0);
  const [filesSubView, setFilesSubView] = useState<FileManagerSubView>(
    () => initialRouteFromUrl.current?.filesView ?? 'browser'
  );
  const initialDotNetExecParams = useMemo(
    () => parseDotNetExecQueryParams(window.location.search),
    []
  );
  const [dotnetExecPanel, setDotNetExecPanel] = useState<DotNetExecPanelId>(
    initialDotNetExecParams.panel
  );
  const [dotnetExecAction, setDotNetExecAction] = useState<string | undefined>(
    initialDotNetExecParams.action
  );
  const dotnetExecPanelRef = useRef<DotNetExecPanelId>(dotnetExecPanel);
  dotnetExecPanelRef.current = dotnetExecPanel;
  const dotnetExecActionRef = useRef<string | undefined>(dotnetExecAction);
  dotnetExecActionRef.current = dotnetExecAction;
  const initialJavaExecParams = useMemo(() => parseJavaExecQueryParams(window.location.search), []);
  const [javaExecPanel, setJavaExecPanel] = useState<JavaExecPanelId>(initialJavaExecParams.panel);
  const [javaExecAction, setJavaExecAction] = useState<string | undefined>(
    initialJavaExecParams.action
  );
  const javaExecPanelRef = useRef<JavaExecPanelId>(javaExecPanel);
  javaExecPanelRef.current = javaExecPanel;
  const javaExecActionRef = useRef<string | undefined>(javaExecAction);
  javaExecActionRef.current = javaExecAction;
  const initialJavaInspectorParams = useMemo(
    () => parseJavaInspectorQueryParams(window.location.search),
    []
  );
  const [javaInspectorPanel, setJavaInspectorPanel] = useState<JavaInspectorPanelId>(
    initialJavaInspectorParams.panel
  );
  const [javaInspectorAction, setJavaInspectorAction] = useState<string | undefined>(
    initialJavaInspectorParams.action
  );
  const javaInspectorPanelRef = useRef<JavaInspectorPanelId>(javaInspectorPanel);
  javaInspectorPanelRef.current = javaInspectorPanel;
  const javaInspectorActionRef = useRef<string | undefined>(javaInspectorAction);
  javaInspectorActionRef.current = javaInspectorAction;
  const tabRef = useRef<SiteTab>(tab);
  tabRef.current = tab;
  const filesSubViewRef = useRef<FileManagerSubView>(filesSubView);
  filesSubViewRef.current = filesSubView;
  const [settingsOpen, setSettingsOpen] = useState(false);
  const settingsOpenRef = useRef(settingsOpen);
  settingsOpenRef.current = settingsOpen;
  const isMac = useMemo(() => /mac/i.test(navigator.platform || navigator.userAgent), []);
  const modKeyLabel = isMac ? '⌘' : 'Ctrl+';
  const ariaModKey = isMac ? 'Meta' : 'Control';
  const gateFocusRef = useRef<HTMLDivElement | null>(null);
  const prevGateStateRef = useRef<GateState>('none');

  const announceLive = useCallback((text: string) => {
    setLiveAnnouncement((prev) => ({ seq: prev.seq + 1, text }));
  }, []);

  const replaceSiteHistory = useCallback(
    (nextTab: SiteTab, nextFilesView: FileManagerSubView, isCached: boolean) => {
      try {
        window.history.replaceState(
          null,
          '',
          buildSiteWindowUrl(
            siteId,
            nextTab,
            nextFilesView,
            isCached ? 'cached' : undefined,
            nextTab === 'dotnet_exec'
              ? { panel: dotnetExecPanelRef.current, action: dotnetExecActionRef.current }
              : nextTab === 'java_exec'
                ? { panel: javaExecPanelRef.current, action: javaExecActionRef.current }
                : nextTab === 'java_inspector'
                  ? { panel: javaInspectorPanelRef.current, action: javaInspectorActionRef.current }
                  : undefined
          )
        );
      } catch {
        // ignore history API errors
      }
    },
    [siteId]
  );
  const { resolvedDark } = useSyncedTheme();
  useSyncedAppearance(resolvedDark);
  const { t, locale } = useI18n();
  const tRef = useRef(t);
  tRef.current = t;

  // Connection intermediate state & offline cached mode
  const [gateState, setGateState] = useState<GateState>('none');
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
  const refreshCheckAbortRef = useRef<AbortController | null>(null);
  const initialProbeDoneRef = useRef(false);
  const fetchSeqRef = useRef(0);
  const lastFetchAtRef = useRef(0);
  const gateStateRef = useRef<GateState>('none');
  const userSwitchedTabRef = useRef(false);

  // Keep gateStateRef synced without forcing effect resubscriptions
  useEffect(() => {
    gateStateRef.current = gateState;
  }, [gateState]);

  // Cross-view bridge: Diagnostics -> File Manager, File Manager -> Terminal, PortScan -> ProcNet / HTTP Repeater & preserved tab state
  const [fileNavTarget, setFileNavTarget] = useState<{ path: string; nonce: number } | null>(null);
  const [terminalCwdTarget, setTerminalCwdTarget] = useState<{
    cwd: string;
    nonce: number;
  } | null>(null);
  const [procNetPortTarget, setProcNetPortTarget] = useState<{
    port: string;
    nonce: number;
  } | null>(null);
  const [httpRepeaterUrlTarget, setHttpRepeaterUrlTarget] = useState<{
    url: string;
    nonce: number;
  } | null>(null);
  const [databaseSqliteTarget, setDatabaseSqliteTarget] = useState<{
    path: string;
    nonce: number;
  } | null>(null);
  const [javaInspectorTarget, setJavaInspectorTarget] = useState<JavaInspectorBridgeTarget | null>(
    null
  );
  const [javaExecTarget, setJavaExecTarget] = useState<JavaExecBridgeTarget | null>(null);
  const [lastFileManagerPath, setLastFileManagerPath] = useState('');
  const [terminalSession, setTerminalSession] = useState<TerminalSessionState>(() =>
    createInitialTerminalSession()
  );
  const [pendingTabSwitch, setPendingTabSwitch] = useState<
    | { kind: 'tab'; tab: SiteTab; filesView?: FileManagerSubView }
    | { kind: 'cached'; keepProbingInBackground: boolean }
    | null
  >(null);
  const pendingTabSwitchRef = useRef(pendingTabSwitch);
  pendingTabSwitchRef.current = pendingTabSwitch;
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
    setTerminalCwdTarget(null);
    setJavaInspectorTarget(null);
    setJavaExecTarget(null);
    if (siteChanged) {
      setFilesSubView('browser');
      setVisitedTabs(new Set([tabRef.current]));
      setFilesResetNonce(0);
    }
    setTerminalSession(createInitialTerminalSession());
    setPendingTabSwitch(null);
    setInspectorError('');
    fileEditorDirtyRef.current = { dirty: false, path: '' };
  }, [siteId]);

  useEffect(() => {
    const prev = prevGateStateRef.current;
    prevGateStateRef.current = gateState;
    if (prev !== gateState && (gateState === 'failed' || gateState === 'probing')) {
      window.requestAnimationFrame(() => {
        gateFocusRef.current?.focus();
      });
    }
  }, [gateState]);

  const handleFileEditorDirtyChange = useCallback((dirty: boolean, activeFilePath: string) => {
    fileEditorDirtyRef.current = { dirty, path: activeFilePath };
  }, []);

  const handleBeforeUpdateRestart = useCallback(async () => {
    if (fileEditorDirtyRef.current.dirty) {
      throw new Error('unsaved_file_edits');
    }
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
            gateStateRef.current === 'cached' ? 'cached' : undefined,
            next === 'dotnet_exec'
              ? { panel: dotnetExecPanelRef.current, action: dotnetExecActionRef.current }
              : next === 'java_exec'
                ? { panel: javaExecPanelRef.current, action: javaExecActionRef.current }
                : next === 'java_inspector'
                  ? { panel: javaInspectorPanelRef.current, action: javaInspectorActionRef.current }
                  : undefined
          )
        );
      } catch {
        // ignore history API errors
      }
    },
    [siteId]
  );

  const handleDotNetExecPanelChange = useCallback(
    (panel: DotNetExecPanelId, action?: string) => {
      dotnetExecPanelRef.current = panel;
      dotnetExecActionRef.current = action;
      setDotNetExecPanel(panel);
      setDotNetExecAction(action);
      try {
        window.history.replaceState(
          null,
          '',
          buildSiteWindowUrl(
            siteId,
            'dotnet_exec',
            'browser',
            gateStateRef.current === 'cached' ? 'cached' : undefined,
            { panel, action }
          )
        );
      } catch {
        // ignore history API errors
      }
    },
    [siteId]
  );

  const handleJavaExecPanelChange = useCallback(
    (panel: JavaExecPanelId, action?: string) => {
      javaExecPanelRef.current = panel;
      javaExecActionRef.current = action;
      setJavaExecPanel(panel);
      setJavaExecAction(action);
      try {
        window.history.replaceState(
          null,
          '',
          buildSiteWindowUrl(
            siteId,
            'java_exec',
            'browser',
            gateStateRef.current === 'cached' ? 'cached' : undefined,
            { panel, action }
          )
        );
      } catch {
        // ignore history API errors
      }
    },
    [siteId]
  );

  const handleJavaInspectorPanelChange = useCallback(
    (panel: JavaInspectorPanelId, action?: string) => {
      javaInspectorPanelRef.current = panel;
      javaInspectorActionRef.current = action;
      setJavaInspectorPanel(panel);
      setJavaInspectorAction(action);
      try {
        window.history.replaceState(
          null,
          '',
          buildSiteWindowUrl(
            siteId,
            'java_inspector',
            'browser',
            gateStateRef.current === 'cached' ? 'cached' : undefined,
            { panel, action }
          )
        );
      } catch {
        // ignore history API errors
      }
    },
    [siteId]
  );

  const handleDecompileClassInInspector = useCallback(
    (className: string, loaderId?: string) => {
      const trimmed = className.trim();
      if (!trimmed) return;
      javaInspectorPanelRef.current = 'classes';
      javaInspectorActionRef.current = undefined;
      setJavaInspectorPanel('classes');
      setJavaInspectorAction(undefined);
      setJavaInspectorTarget({
        kind: 'decompile_class',
        className: trimmed,
        loaderId,
        nonce: Date.now(),
      });
      commitSwitchTab('java_inspector');
    },
    [commitSwitchTab]
  );

  const handleInspectObjectInInspector = useCallback(
    (classFilter: string) => {
      const trimmed = classFilter.trim();
      if (!trimmed) return;
      javaInspectorPanelRef.current = 'objects';
      javaInspectorActionRef.current = undefined;
      setJavaInspectorPanel('objects');
      setJavaInspectorAction(undefined);
      setJavaInspectorTarget({
        kind: 'inspect_object',
        classFilter: trimmed,
        nonce: Date.now(),
      });
      commitSwitchTab('java_inspector');
    },
    [commitSwitchTab]
  );

  const handleExecuteWithLoaderInJavaExec = useCallback(
    (loaderId: string) => {
      const trimmed = loaderId.trim();
      if (!trimmed) return;
      javaExecPanelRef.current = 'code';
      javaExecActionRef.current = undefined;
      setJavaExecPanel('code');
      setJavaExecAction(undefined);
      setJavaExecTarget({
        kind: 'use_loader',
        loaderId: trimmed,
        nonce: Date.now(),
      });
      commitSwitchTab('java_exec');
    },
    [commitSwitchTab]
  );

  const handleConstructCallInJavaExec = useCallback(
    (payload: { source: string; loaderId?: string; method?: string; objectHandle?: string }) => {
      javaExecPanelRef.current = 'code';
      javaExecActionRef.current = undefined;
      setJavaExecPanel('code');
      setJavaExecAction(undefined);
      setJavaExecTarget({
        kind: 'construct_call',
        source: payload.source,
        loaderId: payload.loaderId,
        method: payload.method,
        objectHandle: payload.objectHandle,
        nonce: Date.now(),
      });
      commitSwitchTab('java_exec');
    },
    [commitSwitchTab]
  );

  const switchTab = useCallback(
    (next: SiteTab, fromUser = true, nextFilesView?: FileManagerSubView) => {
      if (
        fromUser &&
        tabRef.current === 'files' &&
        next !== 'files' &&
        fileEditorDirtyRef.current.dirty
      ) {
        setPendingTabSwitch({ kind: 'tab', tab: next, filesView: nextFilesView });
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
        setInspectorError('');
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
          // Persistent cached-mode banner already displays probeErrorInfo with reconnect controls.
          setInspectorError(hint);
        } else {
          setGateState('failed');
          gateStateRef.current = 'failed';
        }
      }
    },
    [announceLive, replaceSiteHistory, switchTab]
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
    [refreshSitePreferences, runLiveProbe, siteId]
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
      // Invalidate in-flight fetches & probes on unmount or StrictMode remount so
      // a stale mount can never leave gateState stuck in 'probing'.
      // oxlint-disable-next-line react-hooks/exhaustive-deps
      fetchSeqRef.current++;
      probeAbortRef.current?.abort();
      probeAbortRef.current = null;
      refreshCheckAbortRef.current?.abort();
      refreshCheckAbortRef.current = null;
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
        refreshCheckAbortRef.current?.abort();
        refreshCheckAbortRef.current = null;
        setRefreshing(false);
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
    if (!cachedSiteId || !gateState || gateState === 'connected') return 0;
    return listCachedDirs(cachedSiteId).length;
  }, [cachedSiteId, gateState]);
  const cachedFilesTotalCount =
    Math.max(cacheSummary?.fs_dirs ?? 0, localCachedDirCount) + (cacheSummary?.fs_files ?? 0);
  const totalCachedRecords =
    (cacheSummary?.total_records ?? 0) > 0
      ? (cacheSummary?.total_records ?? 0)
      : (site?.snapshot_count ?? 0) + localCachedDirCount;
  const hasCachedData = Boolean(site && totalCachedRecords > 0);
  const latestCachedAt = cacheSummary?.latest_at || site?.latest_snapshot_at || null;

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
  }, [cachedSiteId, gateState]);

  const legacyScriptedPluginsSyncedRef = useRef(false);
  useEffect(() => {
    if (site?.runtime !== 'java' || legacyScriptedPluginsSyncedRef.current) return;
    legacyScriptedPluginsSyncedRef.current = true;
    void api.syncLegacyJavaScriptedPlugins().catch(() => {
      legacyScriptedPluginsSyncedRef.current = false;
    });
  }, [site?.runtime]);

  const mountedTabs = useMemo(() => {
    if (visitedTabs.has(tab)) return visitedTabs;
    const next = new Set(visitedTabs);
    next.add(tab);
    return next;
  }, [tab, visitedTabs]);

  useEffect(() => {
    if (gateActive) return;
    setVisitedTabs((prev) => {
      if (prev.has(tab)) return prev;
      const next = new Set(prev);
      next.add(tab);
      return next;
    });
  }, [gateActive, tab]);

  // Warm lazy workspace chunks once the initial view settles so first tab switches skip network/eval stalls.
  useEffect(() => {
    if (gateState !== 'connected' && gateState !== 'cached') return;
    const containerLoader =
      site?.runtime === 'java'
        ? loadJavaContainerView
        : site?.runtime === 'dotnet'
          ? loadDotNetContainerView
          : null;
    const warm = () => {
      void Promise.allSettled([
        loadFileManagerView(),
        loadPortScanView(),
        loadProcNetView(),
        loadHttpRepeaterView(),
        ...(containerLoader ? [containerLoader()] : []),
        ...(site?.runtime === 'dotnet' ? [loadDotNetExecView()] : []),
        ...(site?.runtime === 'java' ? [loadJavaExecView(), loadJavaInspectorView()] : []),
        loadPluginsView(),
        loadDatabaseView(),
        loadReconView(),
      ]);
    };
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

  const handleOpenTerminalAtPath = useCallback(
    (dirPath: string) => {
      const trimmed = dirPath.trim();
      if (!trimmed || !canUseLiveTools(site, cachedMode) || site?.runtime === 'asp') return;
      setTerminalCwdTarget({ cwd: trimmed, nonce: Date.now() });
      switchTab('terminal', true);
    },
    [cachedMode, site, switchTab]
  );

  const handleOpenPluginsTab = useCallback(() => {
    switchTab('plugins', true);
  }, [switchTab]);

  const handleInspectPortInProcNet = useCallback(
    (port: number) => {
      setProcNetPortTarget({ port: String(port), nonce: Date.now() });
      switchTab('procnet', true);
    },
    [switchTab]
  );

  const handleOpenPortInHttpRepeater = useCallback(
    (url: string) => {
      setHttpRepeaterUrlTarget({ url, nonce: Date.now() });
      switchTab('http_repeater', true);
    },
    [switchTab]
  );

  const handleOpenSqliteInDatabase = useCallback(
    (remotePath: string) => {
      setDatabaseSqliteTarget({ path: remotePath, nonce: Date.now() });
      switchTab('database', true);
    },
    [switchTab]
  );

  const handleBackToHub = useCallback(() => {
    void focusControlHubWindow(workspace?.desktop_mode);
  }, [workspace?.desktop_mode]);

  const handleOpenSettings = useCallback(() => {
    setSettingsOpen(true);
  }, []);

  const handleBackToDiagnostics = useCallback(() => {
    switchTab('diagnostics');
  }, [switchTab]);

  const handleGoHomeDiagnostics = useCallback(() => {
    switchTab('diagnostics', false);
  }, [switchTab]);

  const handleOpenPresetSettings = useCallback(() => {
    void focusControlHubWindow(workspace?.desktop_mode, {
      tab: 'settings',
      settingsTab: 'portscan',
    });
  }, [workspace?.desktop_mode]);

  const handleOpenTagSettings = useCallback(() => {
    void focusControlHubWindow(workspace?.desktop_mode, {
      tab: 'settings',
      settingsTab: 'process_tags',
    });
  }, [workspace?.desktop_mode]);

  const handleReconnect = useCallback(() => {
    if (site) {
      void runLiveProbe(site, { background: true });
    }
  }, [runLiveProbe, site]);

  const refreshQuickSwitcherData = useCallback(async () => {
    const seq = ++quickDataFetchSeqRef.current;
    const [grpRes, sitesRes, winRes] = await Promise.all([
      api.listGroups().catch(() => ({ groups: [] as SiteGroup[] })),
      api.listSites(true).catch(() => ({ sites: [] as Site[] })),
      workspace?.desktop_mode ? api.listWindows().catch(() => null) : Promise.resolve(null),
    ]);
    if (seq !== quickDataFetchSeqRef.current) return;
    setGroups(grpRes.groups || []);
    setAllSites(sitesRes.sites || []);
    if (winRes?.desktop_mode) {
      const nextOpen = new Set(winRes.open_site_ids || []);
      nextOpen.add(siteId);
      setOpenSiteIds(nextOpen);
    } else {
      setOpenSiteIds(new Set([siteId]));
    }
  }, [siteId, workspace?.desktop_mode]);

  useEffect(() => {
    if (!quickOpen && !settingsOpen) return;
    void refreshQuickSwitcherData();
  }, [quickOpen, settingsOpen, refreshQuickSwitcherData]);

  const handleQuickSelectCurrentSiteTab = useCallback(
    (targetTab: SiteTab) => {
      if (!canUseSiteTab(siteRef.current, targetTab, gateStateRef.current === 'cached')) return;
      setInspectorOpen(false);
      if (targetTab === 'files' && tabRef.current === 'files') {
        handleFilesSubViewChange('browser');
      } else {
        switchTab(targetTab, true, targetTab === 'files' ? 'browser' : undefined);
      }
    },
    [handleFilesSubViewChange, switchTab]
  );

  const handleQuickEnterSite = useCallback(
    async (targetSite: Site, targetTab?: SiteTab) => {
      if (targetSite.id === siteId) {
        if (targetTab) {
          handleQuickSelectCurrentSiteTab(targetTab);
        }
        return;
      }
      try {
        const res = await openSiteManagementWindow(targetSite, {
          desktopMode: workspace?.desktop_mode,
          tab: targetTab,
        });
        if (res.blocked) {
          pushToast(
            t('sites.toast_popup_blocked', { name: targetSite.name }),
            'error',
            Number.POSITIVE_INFINITY,
            {
              label: t('sites.open_in_new_tab'),
              onClick: () => openSiteInNewTab(targetSite.id, targetTab),
            }
          );
        }
      } catch (err) {
        pushToast(formatErrorHint(err), 'error');
      }
    },
    [handleQuickSelectCurrentSiteTab, siteId, t, workspace?.desktop_mode]
  );

  const handleQuickSelectGroup = useCallback(
    (groupId: string) => {
      void focusControlHubWindow(workspace?.desktop_mode, { tab: 'sites', groupId });
    },
    [workspace?.desktop_mode]
  );

  const handleQuickSwitchHubTab = useCallback(
    (hubTab: HubTab) => {
      void focusControlHubWindow(workspace?.desktop_mode, { tab: hubTab });
    },
    [workspace?.desktop_mode]
  );

  const handleQuickNewSite = useCallback(() => {
    void focusControlHubWindow(workspace?.desktop_mode, { tab: 'home', action: 'new-site' });
  }, [workspace?.desktop_mode]);

  const handleQuickGenerateArtifact = useCallback(() => {
    void focusControlHubWindow(workspace?.desktop_mode, { tab: 'generator' });
  }, [workspace?.desktop_mode]);

  const handleQuickOpenSiteSettings = useCallback(() => {
    setInspectorOpen(false);
    setSettingsOpen(true);
  }, []);

  const handleQuickOpenConnectionInspector = useCallback(() => {
    setSettingsOpen(false);
    setInspectorOpen(true);
  }, []);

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
    [announceLive, commitSwitchTab]
  );

  function handleEnterCachedMode(keepProbingInBackground = false) {
    if (tabRef.current === 'files' && fileEditorDirtyRef.current.dirty) {
      setPendingTabSwitch({ kind: 'cached', keepProbingInBackground });
      return;
    }
    commitEnterCachedMode(keepProbingInBackground);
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
    container: t('nav.container'),
    dotnet_exec: t('nav.dotnet_exec'),
    java_exec: t('nav.java_exec'),
    java_inspector: t('nav.java_inspector'),
    plugins: t('nav.plugins'),
    database: t('nav.database'),
    recon: t('nav.recon'),
  };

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
      tab === 'http_repeater' ||
      tab === 'container' ||
      tab === 'dotnet_exec' ||
      tab === 'java_exec' ||
      tab === 'java_inspector' ||
      tab === 'plugins' ||
      tab === 'database') &&
    !gateActive;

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
      setInspectorError('');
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
        setInspectorError(msg);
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
  }, [announceLive, fetchSite, replaceSiteHistory, runLiveProbe]);

  const handleUpgradeTransport = useCallback(async () => {
    const current = siteRef.current;
    if (!current) return;
    setTransportChanging(true);
    setInspectorError('');
    try {
      const result = await api.upgradeSiteTransport(current.id);
      setSite(result.site);
      postSyncMessage({ type: 'sites-changed', siteId: current.id });
      const modeLabel = formatTransportLabel(result.active_transport, tRef.current);
      announceLive(tRef.current('ws.live_transport', { mode: modeLabel }));
      pushToast(tRef.current('ws.toast_transport_upgraded', { mode: modeLabel }), 'success');
    } catch (err) {
      const msg = formatErrorHint(err);
      setInspectorError(msg);
      pushNotification({
        title: tRef.current('ws.notif_transport_failed_title'),
        body: msg,
        tone: 'error',
        requiresDecision: true,
        actions: [
          {
            label: tRef.current('ws.connection_settings'),
            onClick: () => setSettingsOpen(true),
            primary: true,
          },
        ],
      });
    } finally {
      setTransportChanging(false);
    }
  }, [announceLive]);

  const handleDowngradeTransport = useCallback(async () => {
    const current = siteRef.current;
    if (!current) return;
    setTransportChanging(true);
    setInspectorError('');
    try {
      const result = await api.downgradeSiteTransport(current.id);
      setSite(result.site);
      postSyncMessage({ type: 'sites-changed', siteId: current.id });
      const modeLabel = formatTransportLabel('unary_http', tRef.current);
      announceLive(tRef.current('ws.live_transport', { mode: modeLabel }));
      pushToast(tRef.current('ws.toast_transport_downgraded'), 'success');
    } catch (err) {
      const msg = formatErrorHint(err);
      setInspectorError(msg);
      pushNotification({
        title: tRef.current('ws.notif_transport_failed_title'),
        body: msg,
        tone: 'error',
        requiresDecision: true,
        actions: [
          {
            label: tRef.current('ws.connection_settings'),
            onClick: () => setSettingsOpen(true),
            primary: true,
          },
        ],
      });
    } finally {
      setTransportChanging(false);
    }
  }, [announceLive]);

  useEffect(() => {
    const modKeyName = isMac ? 'Meta' : 'Control';

    const clearHoldTimer = () => {
      if (shortcutHoldTimerRef.current !== null) {
        window.clearTimeout(shortcutHoldTimerRef.current);
        shortcutHoldTimerRef.current = null;
      }
    };

    const hideShortcutPeek = () => {
      clearHoldTimer();
      if (shortcutPeekVisibleRef.current) {
        shortcutPeekVisibleRef.current = false;
        setShortcutPeekVisible(false);
      }
    };

    const onKeyDown = (e: KeyboardEvent) => {
      if (e.isComposing) {
        hideShortcutPeek();
        return;
      }

      if (e.key === modKeyName) {
        const otherModPressed = isMac ? e.ctrlKey : e.metaKey;
        const gateIsActive =
          gateStateRef.current === 'probing' || gateStateRef.current === 'failed';
        if (
          !e.repeat &&
          !otherModPressed &&
          !e.altKey &&
          !e.shiftKey &&
          !settingsOpenRef.current &&
          pendingTabSwitchRef.current === null &&
          !gateIsActive &&
          Boolean(siteRef.current) &&
          !hasBlockingModal() &&
          shortcutHoldTimerRef.current === null &&
          !shortcutPeekVisibleRef.current
        ) {
          shortcutHoldTimerRef.current = window.setTimeout(() => {
            shortcutHoldTimerRef.current = null;
            shortcutPeekVisibleRef.current = true;
            setShortcutPeekVisible(true);
          }, SHORTCUT_HOLD_DELAY_MS);
        }
        return;
      }

      // Cancel a pending hold timer on quick chords (e.g. Cmd+C), but once visible keep hints shown until modifier release.
      if (!shortcutPeekVisibleRef.current) {
        clearHoldTimer();
      }
    };

    const onKeyUp = (e: KeyboardEvent) => {
      if (e.key === modKeyName || (isMac ? !e.metaKey : !e.ctrlKey)) {
        hideShortcutPeek();
      }
    };

    const onVisibilityChange = () => {
      if (document.hidden) {
        hideShortcutPeek();
      }
    };

    window.addEventListener('keydown', onKeyDown);
    window.addEventListener('keyup', onKeyUp);
    window.addEventListener('blur', hideShortcutPeek);
    document.addEventListener('visibilitychange', onVisibilityChange);
    return () => {
      hideShortcutPeek();
      window.removeEventListener('keydown', onKeyDown);
      window.removeEventListener('keyup', onKeyUp);
      window.removeEventListener('blur', hideShortcutPeek);
      document.removeEventListener('visibilitychange', onVisibilityChange);
    };
  }, [isMac]);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.isComposing || e.key === 'Process' || e.defaultPrevented || pendingTabSwitch !== null) {
        return;
      }
      const quickAction = resolveQuickSwitcherShortcutAction(e, {
        isMac,
        quickOpen,
        isEditableTarget: isEditableKeyboardTarget(e.target),
        hasBlockingModal: settingsOpen || hasBlockingModal(),
      });
      if (quickAction === 'close') {
        e.preventDefault();
        setQuickOpen(false);
        return;
      }
      if (quickAction === 'open') {
        e.preventDefault();
        setInspectorOpen(false);
        setQuickOpen(true);
        return;
      }
      const mod = isMac ? e.metaKey && !e.ctrlKey : e.ctrlKey && !e.metaKey;
      if (!mod || e.altKey || e.shiftKey) return;

      if (e.key === ',' && siteRef.current) {
        e.preventDefault();
        setQuickOpen(false);
        setInspectorOpen(false);
        setSettingsOpen(true);
        return;
      }

      if (quickOpen || settingsOpen || hasBlockingModal()) return;

      if (e.key.toLowerCase() === 'i' && siteRef.current) {
        if (isEditableKeyboardTarget(e.target)) return;
        e.preventDefault();
        setInspectorOpen((prev) => !prev);
        return;
      }

      if (gateActive) return;
      if (/^[1-9]$/.test(e.key)) {
        if (isEditableKeyboardTarget(e.target)) return;
        const targetTab = getRenderedWorkspaceTabs(siteRef.current?.runtime)[Number(e.key) - 1];
        if (
          targetTab &&
          canUseSiteTab(siteRef.current, targetTab, gateStateRef.current === 'cached')
        ) {
          e.preventDefault();
          setInspectorOpen(false);
          if (targetTab === 'files' && tabRef.current === 'files') {
            handleFilesSubViewChange('browser');
          } else {
            switchTab(targetTab, true, targetTab === 'files' ? 'browser' : undefined);
          }
        }
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [
    gateActive,
    handleFilesSubViewChange,
    isMac,
    pendingTabSwitch,
    quickOpen,
    settingsOpen,
    switchTab,
  ]);

  const renderSidebarKbd = (shortcut: string, show: boolean) => {
    if (!show || !shortcutPeekVisible) return null;
    return (
      <kbd
        aria-hidden="true"
        className="ml-auto hidden h-4 items-center rounded-sm border border-sidebar-border/80 bg-sidebar-accent/60 px-1 font-mono text-3xs font-normal leading-none text-sidebar-muted sm:inline-flex"
      >
        {renderShortcutKeys(shortcut)}
      </kbd>
    );
  };

  const showDiagCountBadge = Boolean(site && site.snapshot_count > 0 && !shortcutPeekVisible);
  const showTerminalBadge =
    !shortcutPeekVisible && cachedMode && (cacheSummary?.cmd_history ?? 0) > 0;
  const showPortScanBadge =
    !shortcutPeekVisible && cachedMode && (cacheSummary?.port_scans ?? 0) > 0;
  const showProcNetBadge = !shortcutPeekVisible && cachedMode && (cacheSummary?.proc_net ?? 0) > 0;
  const showRepeaterBadge =
    !shortcutPeekVisible && cachedMode && (cacheSummary?.http_repeater ?? 0) > 0;
  const containerCacheCount =
    site?.runtime === 'dotnet'
      ? (cacheSummary?.dotnet_container ?? 0)
      : (cacheSummary?.java_container ?? 0);
  const showContainerBadge = !shortcutPeekVisible && cachedMode && containerCacheCount > 0;
  const showDotNetExecBadge =
    !shortcutPeekVisible && cachedMode && (cacheSummary?.dotnet_exec ?? 0) > 0;
  const showJavaExecBadge =
    !shortcutPeekVisible && cachedMode && (cacheSummary?.java_exec ?? 0) > 0;
  const showJavaInspectorBadge =
    !shortcutPeekVisible && cachedMode && (cacheSummary?.java_inspector ?? 0) > 0;
  const pluginsBadgeCount =
    (cacheSummary?.plugin_actions ?? 0) > 0 ? (cacheSummary?.plugin_actions ?? 0) : 1;
  const showPluginsBadge =
    !shortcutPeekVisible &&
    cachedMode &&
    ((cacheSummary?.plugin_actions ?? 0) > 0 || Boolean(cacheSummary?.plugins_snapshot));
  const databaseBadgeCount = cacheSummary?.database_history ?? 0;
  const showDatabaseBadge = !shortcutPeekVisible && cachedMode && databaseBadgeCount > 0;

  let headerTitle = sectionTitles[tab];
  if (gateState === 'probing') {
    headerTitle = t('ws.connecting');
  } else if (gateState === 'failed') {
    headerTitle = t('ws.connection_failed');
  } else if (tab === 'files' && filesSubView === 'transfers') {
    headerTitle = `${sectionTitles.files} / ${t('nav.transfers')}`;
  }

  const canUseFm = canUseFileManager(site, cachedMode);
  const handleConfirmCredentialInlineRef = useRef(handleConfirmCredentialInline);
  handleConfirmCredentialInlineRef.current = handleConfirmCredentialInline;
  const stableConfirmCredentialInline = useCallback(() => {
    void handleConfirmCredentialInlineRef.current();
  }, []);

  const diagMounted = mountedTabs.has('diagnostics');
  const filesMounted = mountedTabs.has('files');
  const terminalMounted = mountedTabs.has('terminal');
  const portScanMounted = mountedTabs.has('portscan');
  const procNetMounted = mountedTabs.has('procnet');
  const httpRepeaterMounted = mountedTabs.has('http_repeater');
  const containerMounted = mountedTabs.has('container');
  const dotnetExecMounted = mountedTabs.has('dotnet_exec');
  const javaExecMounted = mountedTabs.has('java_exec');
  const javaInspectorMounted = mountedTabs.has('java_inspector');
  const pluginsMounted = mountedTabs.has('plugins');
  const databaseMounted = mountedTabs.has('database');
  const reconMounted = mountedTabs.has('recon');

  const handleUpdateDiagnosticsPreferences = useCallback(
    (patch: SiteDiagnosticsPreferences) => {
      void updateSitePreferences({ diagnostics: patch });
    },
    [updateSitePreferences]
  );
  const handleUpdateFilesPreferences = useCallback(
    (patch: SiteFilesPreferences) => {
      void updateSitePreferences({ files: patch });
    },
    [updateSitePreferences]
  );
  const handleUpdateTerminalPreferences = useCallback(
    (patch: SiteTerminalPreferences) => {
      void updateSitePreferences({ terminal: patch });
    },
    [updateSitePreferences]
  );
  const handleUpdatePortScanPreferences = useCallback(
    (patch: SitePortScanPreferences) => {
      void updateSitePreferences({ portscan: patch });
    },
    [updateSitePreferences]
  );
  const handleUpdateProcNetPreferences = useCallback(
    (patch: SiteProcNetPreferences) => {
      void updateSitePreferences({ procnet: patch });
    },
    [updateSitePreferences]
  );
  const handleUpdateHttpRepeaterPreferences = useCallback(
    (patch: SiteHTTPRepeaterPreferences) => {
      void updateSitePreferences({ http_repeater: patch });
    },
    [updateSitePreferences]
  );
  const handleUpdateDatabasePreferences = useCallback(
    (patch: SiteDatabasePreferences) => {
      void updateSitePreferences({ database: patch });
    },
    [updateSitePreferences]
  );

  const diagnosticsPanelNode = useMemo(() => {
    if (!site || !diagMounted) return null;
    return (
      <RouteErrorBoundary
        resetKey={`${site.id}:diagnostics`}
        onGoHome={handleBackToHub}
        homeLabel={t('empty.back_to_hub')}
      >
        <DiagnosticsView
          key={site.id}
          site={site}
          offlineCachedMode={cachedMode}
          preferences={sitePreferences.diagnostics}
          onUpdatePreferences={handleUpdateDiagnosticsPreferences}
          onRefreshSites={handleSiteMutated}
          onLatestSnapshotLoaded={setLatestSnapData}
          onOpenPathInFiles={canUseFm ? handleOpenPathInFiles : undefined}
          onReconnect={cachedMode ? handleReconnect : undefined}
          reconnecting={showReconnectSpinner}
        />
      </RouteErrorBoundary>
    );
  }, [
    cachedMode,
    canUseFm,
    diagMounted,
    handleBackToHub,
    handleOpenPathInFiles,
    handleReconnect,
    handleSiteMutated,
    handleUpdateDiagnosticsPreferences,
    showReconnectSpinner,
    site,
    sitePreferences.diagnostics,
    t,
  ]);

  const filesPanelNode = useMemo(() => {
    if (!site || !filesMounted) return null;
    return (
      <RouteErrorBoundary
        resetKey={`${site.id}:files:${filesSubView}:${filesResetNonce}`}
        onGoHome={handleGoHomeDiagnostics}
        homeLabel={t('empty.back_to_diagnostics')}
      >
        <Suspense fallback={<WorkspaceViewLoading />}>
          <FileManagerView
            key={`${site.id}:${filesResetNonce}`}
            site={site}
            offlineCachedMode={cachedMode}
            preferences={sitePreferences.files}
            onUpdatePreferences={handleUpdateFilesPreferences}
            initialPathTarget={fileNavTarget}
            defaultPath={defaultWorkingDir}
            lastPath={lastFileManagerPath}
            onPathChange={setLastFileManagerPath}
            onEditorDirtyChange={handleFileEditorDirtyChange}
            fileRoots={fileRoots}
            quickPaths={quickPaths}
            onReconnect={handleReconnect}
            reconnecting={reconnecting}
            onOpenSettings={handleOpenSettings}
            onBackToDiagnostics={handleBackToDiagnostics}
            onConfirmCredential={stableConfirmCredentialInline}
            confirmingCredential={confirmingBind}
            transfers={transfers}
            subView={filesSubView}
            onSubViewChange={handleFilesSubViewChange}
            onOpenSqliteInDatabase={handleOpenSqliteInDatabase}
            onOpenTerminalAtPath={terminalEnabled ? handleOpenTerminalAtPath : undefined}
          />
        </Suspense>
      </RouteErrorBoundary>
    );
  }, [
    cachedMode,
    confirmingBind,
    defaultWorkingDir,
    fileNavTarget,
    fileRoots,
    filesMounted,
    filesResetNonce,
    filesSubView,
    handleBackToDiagnostics,
    handleFileEditorDirtyChange,
    handleFilesSubViewChange,
    handleGoHomeDiagnostics,
    handleOpenSettings,
    handleOpenSqliteInDatabase,
    handleOpenTerminalAtPath,
    handleReconnect,
    handleUpdateFilesPreferences,
    lastFileManagerPath,
    quickPaths,
    reconnecting,
    site,
    sitePreferences.files,
    stableConfirmCredentialInline,
    t,
    terminalEnabled,
    transfers,
  ]);

  const terminalPanelNode = useMemo(() => {
    if (!site || !terminalMounted) return null;
    return (
      <RouteErrorBoundary
        resetKey={`${site.id}:terminal`}
        onGoHome={handleGoHomeDiagnostics}
        homeLabel={t('empty.back_to_diagnostics')}
      >
        <TerminalView
          key={site.id}
          site={site}
          offlineCachedMode={cachedMode}
          preferences={sitePreferences.terminal}
          onUpdatePreferences={handleUpdateTerminalPreferences}
          initialCwdTarget={terminalCwdTarget}
          defaultCwd={defaultTerminalCwd}
          osFamily={latestSnapData?.host?.os_family}
          username={latestSnapData?.process?.user}
          onOpenPathInFiles={canUseFm ? handleOpenPathInFiles : undefined}
          onOpenSettings={handleOpenSettings}
          onBackToDiagnostics={handleBackToDiagnostics}
          onReconnect={handleReconnect}
          reconnecting={reconnecting}
          session={terminalSession}
          onSessionChange={setTerminalSession}
        />
      </RouteErrorBoundary>
    );
  }, [
    cachedMode,
    canUseFm,
    defaultTerminalCwd,
    handleBackToDiagnostics,
    handleGoHomeDiagnostics,
    handleOpenPathInFiles,
    handleOpenSettings,
    handleReconnect,
    handleUpdateTerminalPreferences,
    latestSnapData?.host?.os_family,
    latestSnapData?.process?.user,
    reconnecting,
    site,
    sitePreferences.terminal,
    t,
    terminalCwdTarget,
    terminalMounted,
    terminalSession,
  ]);

  const portScanPanelNode = useMemo(() => {
    if (!site || !portScanMounted) return null;
    return (
      <RouteErrorBoundary
        resetKey={`${site.id}:portscan`}
        onGoHome={handleGoHomeDiagnostics}
        homeLabel={t('empty.back_to_diagnostics')}
      >
        <Suspense fallback={<WorkspaceViewLoading />}>
          <PortScanView
            key={site.id}
            site={site}
            offlineCachedMode={cachedMode}
            preferences={sitePreferences.portscan}
            onUpdatePreferences={handleUpdatePortScanPreferences}
            suggestedTargets={latestSnapData?.network?.local_ips}
            onOpenSettings={handleOpenSettings}
            onOpenPresetSettings={handleOpenPresetSettings}
            onInspectPortInProcNet={handleInspectPortInProcNet}
            onOpenPortInHttpRepeater={handleOpenPortInHttpRepeater}
            onBackToDiagnostics={handleBackToDiagnostics}
            onReconnect={handleReconnect}
            reconnecting={reconnecting}
          />
        </Suspense>
      </RouteErrorBoundary>
    );
  }, [
    cachedMode,
    handleBackToDiagnostics,
    handleGoHomeDiagnostics,
    handleInspectPortInProcNet,
    handleOpenPortInHttpRepeater,
    handleOpenPresetSettings,
    handleOpenSettings,
    handleReconnect,
    handleUpdatePortScanPreferences,
    latestSnapData?.network?.local_ips,
    portScanMounted,
    reconnecting,
    site,
    sitePreferences.portscan,
    t,
  ]);

  const procNetPanelNode = useMemo(() => {
    if (!site || !procNetMounted) return null;
    return (
      <RouteErrorBoundary
        resetKey={`${site.id}:procnet`}
        onGoHome={handleGoHomeDiagnostics}
        homeLabel={t('empty.back_to_diagnostics')}
      >
        <Suspense fallback={<WorkspaceViewLoading />}>
          <ProcNetView
            key={site.id}
            site={site}
            offlineCachedMode={cachedMode}
            preferences={sitePreferences.procnet}
            onUpdatePreferences={handleUpdateProcNetPreferences}
            initialPortFilter={procNetPortTarget}
            onOpenSettings={handleOpenSettings}
            onOpenTagSettings={handleOpenTagSettings}
            onBackToDiagnostics={handleBackToDiagnostics}
            onReconnect={handleReconnect}
            reconnecting={reconnecting}
          />
        </Suspense>
      </RouteErrorBoundary>
    );
  }, [
    cachedMode,
    handleBackToDiagnostics,
    handleGoHomeDiagnostics,
    handleOpenSettings,
    handleOpenTagSettings,
    handleReconnect,
    handleUpdateProcNetPreferences,
    procNetMounted,
    procNetPortTarget,
    reconnecting,
    site,
    sitePreferences.procnet,
    t,
  ]);

  const httpRepeaterPanelNode = useMemo(() => {
    if (!site || !httpRepeaterMounted) return null;
    return (
      <RouteErrorBoundary
        resetKey={`${site.id}:http_repeater`}
        onGoHome={handleGoHomeDiagnostics}
        homeLabel={t('empty.back_to_diagnostics')}
      >
        <Suspense fallback={<WorkspaceViewLoading />}>
          <HttpRepeaterView
            key={site.id}
            site={site}
            offlineCachedMode={cachedMode}
            preferences={sitePreferences.http_repeater}
            onUpdatePreferences={handleUpdateHttpRepeaterPreferences}
            initialTargetUrl={httpRepeaterUrlTarget}
            onOpenSettings={handleOpenSettings}
            onBackToDiagnostics={handleBackToDiagnostics}
            onReconnect={handleReconnect}
            reconnecting={reconnecting}
          />
        </Suspense>
      </RouteErrorBoundary>
    );
  }, [
    cachedMode,
    handleBackToDiagnostics,
    handleGoHomeDiagnostics,
    handleOpenSettings,
    handleReconnect,
    handleUpdateHttpRepeaterPreferences,
    httpRepeaterMounted,
    httpRepeaterUrlTarget,
    reconnecting,
    site,
    sitePreferences.http_repeater,
    t,
  ]);

  const cacheSummaryTimerRef = useRef<number | null>(null);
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

  const containerPanelNode = useMemo(() => {
    if (!site || (site.runtime !== 'java' && site.runtime !== 'dotnet') || !containerMounted) {
      return null;
    }
    return (
      <RouteErrorBoundary
        resetKey={`${site.id}:container`}
        onGoHome={handleGoHomeDiagnostics}
        homeLabel={t('empty.back_to_diagnostics')}
      >
        <Suspense fallback={<WorkspaceViewLoading />}>
          {site.runtime === 'java' ? (
            <JavaContainerView
              key={site.id}
              site={site}
              offlineCachedMode={cachedMode}
              onCacheSummaryChange={handleRefreshCacheSummary}
              onOpenSettings={handleOpenSettings}
              onReconnect={handleReconnect}
              reconnecting={reconnecting}
              onDecompileClassInInspector={handleDecompileClassInInspector}
              onInspectObjectInInspector={handleInspectObjectInInspector}
            />
          ) : (
            <DotNetContainerView
              key={site.id}
              site={site}
              offlineCachedMode={cachedMode}
              onCacheSummaryChange={handleRefreshCacheSummary}
              onOpenSettings={handleOpenSettings}
              onReconnect={handleReconnect}
              reconnecting={reconnecting}
            />
          )}
        </Suspense>
      </RouteErrorBoundary>
    );
  }, [
    cachedMode,
    containerMounted,
    handleDecompileClassInInspector,
    handleGoHomeDiagnostics,
    handleInspectObjectInInspector,
    handleOpenSettings,
    handleReconnect,
    handleRefreshCacheSummary,
    reconnecting,
    site,
    t,
  ]);

  const dotnetExecPanelNode = useMemo(() => {
    if (!site || site.runtime !== 'dotnet' || !dotnetExecMounted) return null;
    return (
      <RouteErrorBoundary resetKey={`${site.id}:dotnet_exec`} onGoHome={handleGoHomeDiagnostics}>
        <Suspense fallback={<WorkspaceViewLoading />}>
          <DotNetExecView
            key={site.id}
            site={site}
            offlineCachedMode={cachedMode}
            latestSnapData={latestSnapData}
            initialPanel={dotnetExecPanel}
            initialAction={dotnetExecAction}
            onPanelChange={handleDotNetExecPanelChange}
            onCacheSummaryChange={handleRefreshCacheSummary}
          />
        </Suspense>
      </RouteErrorBoundary>
    );
  }, [
    cachedMode,
    dotnetExecAction,
    dotnetExecMounted,
    dotnetExecPanel,
    handleDotNetExecPanelChange,
    handleGoHomeDiagnostics,
    handleRefreshCacheSummary,
    latestSnapData,
    site,
  ]);

  const javaExecPanelNode = useMemo(() => {
    if (!site || site.runtime !== 'java' || !javaExecMounted) return null;
    return (
      <RouteErrorBoundary
        resetKey={`${site.id}:java_exec`}
        onGoHome={handleGoHomeDiagnostics}
        homeLabel={t('empty.back_to_diagnostics')}
      >
        <Suspense fallback={<WorkspaceViewLoading />}>
          <JavaExecView
            key={site.id}
            site={site}
            offlineCachedMode={cachedMode}
            latestSnapData={latestSnapData}
            initialPanel={javaExecPanel}
            initialAction={javaExecAction}
            bridgeTarget={javaExecTarget}
            onPanelChange={handleJavaExecPanelChange}
            onCacheSummaryChange={handleRefreshCacheSummary}
            onOpenPluginsTab={handleOpenPluginsTab}
          />
        </Suspense>
      </RouteErrorBoundary>
    );
  }, [
    cachedMode,
    handleGoHomeDiagnostics,
    handleJavaExecPanelChange,
    handleOpenPluginsTab,
    handleRefreshCacheSummary,
    javaExecAction,
    javaExecMounted,
    javaExecPanel,
    javaExecTarget,
    latestSnapData,
    site,
    t,
  ]);

  const javaInspectorPanelNode = useMemo(() => {
    if (!site || !javaInspectorMounted) return null;
    return (
      <RouteErrorBoundary
        resetKey={`${site.id}:java_inspector`}
        onGoHome={handleGoHomeDiagnostics}
        homeLabel={t('empty.back_to_diagnostics')}
      >
        <Suspense fallback={<WorkspaceViewLoading />}>
          <JavaInspectorView
            key={site.id}
            site={site}
            offlineCachedMode={cachedMode}
            latestSnapData={latestSnapData}
            initialPanel={javaInspectorPanel}
            initialAction={javaInspectorAction}
            bridgeTarget={javaInspectorTarget}
            onPanelChange={handleJavaInspectorPanelChange}
            onCacheSummaryChange={handleRefreshCacheSummary}
            onNavigateToFiles={canUseFm ? handleOpenPathInFiles : undefined}
            onExecuteWithLoader={handleExecuteWithLoaderInJavaExec}
            onConstructCallInExec={handleConstructCallInJavaExec}
          />
        </Suspense>
      </RouteErrorBoundary>
    );
  }, [
    cachedMode,
    canUseFm,
    handleConstructCallInJavaExec,
    handleExecuteWithLoaderInJavaExec,
    handleGoHomeDiagnostics,
    handleJavaInspectorPanelChange,
    handleOpenPathInFiles,
    handleRefreshCacheSummary,
    javaInspectorAction,
    javaInspectorMounted,
    javaInspectorPanel,
    javaInspectorTarget,
    latestSnapData,
    site,
    t,
  ]);

  const pluginsPanelNode = useMemo(() => {
    if (!site || !pluginsMounted) return null;
    return (
      <RouteErrorBoundary
        resetKey={`${site.id}:plugins`}
        onGoHome={handleGoHomeDiagnostics}
        homeLabel={t('empty.back_to_diagnostics')}
      >
        <Suspense fallback={<WorkspaceViewLoading />}>
          <PluginsView
            key={site.id}
            site={site}
            offlineCachedMode={cachedMode}
            onCacheSummaryChange={handleRefreshCacheSummary}
            onOpenPathInFiles={canUseFm ? handleOpenPathInFiles : undefined}
            onOpenSettings={handleOpenSettings}
            onBackToDiagnostics={handleBackToDiagnostics}
            onReconnect={handleReconnect}
            reconnecting={reconnecting}
          />
        </Suspense>
      </RouteErrorBoundary>
    );
  }, [
    cachedMode,
    canUseFm,
    handleBackToDiagnostics,
    handleGoHomeDiagnostics,
    handleOpenPathInFiles,
    handleOpenSettings,
    handleReconnect,
    handleRefreshCacheSummary,
    pluginsMounted,
    reconnecting,
    site,
    t,
  ]);

  const databasePanelNode = useMemo(() => {
    if (!site || !databaseMounted) return null;
    return (
      <RouteErrorBoundary
        resetKey={`${site.id}:database`}
        onGoHome={handleGoHomeDiagnostics}
        homeLabel={t('empty.back_to_diagnostics')}
      >
        <Suspense fallback={<WorkspaceViewLoading />}>
          <DatabaseView
            key={site.id}
            site={site}
            offlineCachedMode={cachedMode}
            preferences={sitePreferences.database}
            onUpdatePreferences={handleUpdateDatabasePreferences}
            latestSnapData={latestSnapData}
            sqliteTarget={databaseSqliteTarget}
            transfers={transfers}
            onOpenSettings={handleOpenSettings}
            onBackToDiagnostics={handleBackToDiagnostics}
            onReconnect={handleReconnect}
            reconnecting={reconnecting}
            onCacheSummaryChange={handleRefreshCacheSummary}
          />
        </Suspense>
      </RouteErrorBoundary>
    );
  }, [
    cachedMode,
    databaseMounted,
    databaseSqliteTarget,
    handleBackToDiagnostics,
    handleGoHomeDiagnostics,
    handleOpenSettings,
    handleReconnect,
    handleRefreshCacheSummary,
    handleUpdateDatabasePreferences,
    latestSnapData,
    reconnecting,
    site,
    sitePreferences.database,
    t,
    transfers,
  ]);

  const reconPanelNode = useMemo(() => {
    if (!site || !reconMounted) return null;
    return (
      <RouteErrorBoundary
        resetKey={`${site.id}:recon`}
        onGoHome={handleGoHomeDiagnostics}
        homeLabel={t('empty.back_to_diagnostics')}
      >
        <Suspense fallback={<WorkspaceViewLoading />}>
          <ReconView
            key={site.id}
            site={site}
            offlineCachedMode={cachedMode}
            onOpenSettings={handleOpenSettings}
            onBackToDiagnostics={handleBackToDiagnostics}
            onReconnect={handleReconnect}
            reconnecting={reconnecting}
          />
        </Suspense>
      </RouteErrorBoundary>
    );
  }, [
    cachedMode,
    handleBackToDiagnostics,
    handleGoHomeDiagnostics,
    handleOpenSettings,
    handleReconnect,
    reconMounted,
    reconnecting,
    site,
    t,
  ]);

  return (
    <SidebarProvider>
      <SkipLink />
      <MobileSidebarAutoClose watchKey={`${tab}:${filesSubView}`} />
      <Sidebar collapsible="offcanvas">
        <SidebarHeader className="window-drag h-10 justify-center py-0">
          {!workspace?.desktop_mode && (
            <div className="flex items-center px-2">
              <span className="truncate font-heading text-xs font-semibold text-sidebar-foreground/80">
                NoOne
              </span>
            </div>
          )}
        </SidebarHeader>

        <SidebarContent>
          <div className="px-4 pb-2 pt-1">
            <div className="flex flex-col gap-1">
              <TruncatedTooltip
                className="font-heading text-sm font-semibold tracking-tight text-sidebar-foreground"
                content={site?.name || siteId}
                side="right"
                data-testid="site-window-name"
              >
                {site ? site.name : loading ? t('common.loading') : t('nav.site')}
              </TruncatedTooltip>
              <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                <span
                  className="truncate font-mono text-2xs text-sidebar-muted"
                  data-testid="site-window-runtime"
                >
                  {site ? getRuntimeMeta(site.runtime, t).label : siteId}
                </span>
                {site &&
                  renderStatusBadge(site, t, {
                    cachedMode,
                    testId: 'site-window-status',
                    className: 'gap-1 text-2xs',
                  })}
              </div>
            </div>
          </div>

          <SidebarGroup data-scroll-group={t('nav.site_core')} data-testid="site-nav-group-core">
            <SidebarGroupLabel>{t('nav.site_core')}</SidebarGroupLabel>
            <SidebarGroupContent>
              <SidebarMenu>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    isActive={!gateActive && tab === 'diagnostics'}
                    aria-current={!gateActive && tab === 'diagnostics' ? 'page' : undefined}
                    aria-keyshortcuts={`${ariaModKey}+1`}
                    disabled={!site || gateActive}
                    tooltip={
                      gateActive
                        ? t('ws.gate_nav_disabled_hint')
                        : {
                            children: renderShortcutTooltip(
                              t('nav.diagnostics'),
                              `${modKeyLabel}1`
                            ),
                          }
                    }
                    data-testid="site-nav-diagnostics"
                    onClick={() => switchTab('diagnostics')}
                  >
                    <HugeiconsIcon icon={Activity01Icon} strokeWidth={2} />
                    <span>{t('nav.diagnostics')}</span>
                    {renderSidebarKbd(
                      `${modKeyLabel}1`,
                      Boolean(site && !gateActive && !showDiagCountBadge)
                    )}
                  </SidebarMenuButton>
                  {showDiagCountBadge && site && (
                    <SidebarMenuBadge
                      aria-label={t('ws.badge_diag_count', { count: site.snapshot_count })}
                      data-testid="site-nav-diag-count"
                    >
                      {site.snapshot_count}
                    </SidebarMenuBadge>
                  )}
                </SidebarMenuItem>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    isActive={!gateActive && tab === 'files'}
                    aria-current={!gateActive && tab === 'files' ? 'page' : undefined}
                    aria-keyshortcuts={`${ariaModKey}+2`}
                    disabled={!filesEnabled}
                    tooltip={
                      filesEnabled
                        ? { children: renderShortcutTooltip(filesTooltip, `${modKeyLabel}2`) }
                        : filesTooltip
                    }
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
                    {renderSidebarKbd(`${modKeyLabel}2`, filesEnabled)}
                  </SidebarMenuButton>
                  {!shortcutPeekVisible &&
                    (cachedMode ? (
                      cachedFilesTotalCount > 0 && (
                        <SidebarMenuBadge
                          aria-label={t('ws.badge_cached_count', {
                            count: cachedFilesTotalCount,
                          })}
                          data-testid="site-nav-files-cache-count"
                        >
                          {cachedFilesTotalCount}
                        </SidebarMenuBadge>
                      )
                    ) : (
                      <FilesNavTransferBadge transfers={transfers} />
                    ))}
                </SidebarMenuItem>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    isActive={!gateActive && tab === 'terminal'}
                    aria-current={!gateActive && tab === 'terminal' ? 'page' : undefined}
                    aria-keyshortcuts={`${ariaModKey}+3`}
                    disabled={!terminalEnabled}
                    tooltip={
                      site?.runtime === 'asp'
                        ? t('term.unsupported')
                        : cachedMode
                          ? t('ws.cached_tool_tooltip')
                          : terminalEnabled
                            ? {
                                children: renderShortcutTooltip(
                                  t('nav.terminal'),
                                  `${modKeyLabel}3`
                                ),
                              }
                            : t('term.offline')
                    }
                    data-testid="site-nav-terminal"
                    onClick={() => switchTab('terminal')}
                  >
                    <HugeiconsIcon icon={CommandLineIcon} strokeWidth={2} />
                    <span>{t('nav.terminal')}</span>
                    {renderSidebarKbd(`${modKeyLabel}3`, terminalEnabled && !showTerminalBadge)}
                  </SidebarMenuButton>
                  {showTerminalBadge && (
                    <SidebarMenuBadge
                      aria-label={t('ws.badge_cached_count', {
                        count: cacheSummary?.cmd_history ?? 0,
                      })}
                      data-testid="site-nav-terminal-cache-count"
                    >
                      {cacheSummary?.cmd_history}
                    </SidebarMenuBadge>
                  )}
                </SidebarMenuItem>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    isActive={!gateActive && tab === 'database'}
                    aria-current={!gateActive && tab === 'database' ? 'page' : undefined}
                    aria-keyshortcuts={`${ariaModKey}+4`}
                    disabled={!liveToolsEnabled}
                    tooltip={
                      cachedMode
                        ? t('ws.cached_tool_tooltip')
                        : liveToolsEnabled
                          ? {
                              children: renderShortcutTooltip(t('nav.database'), `${modKeyLabel}4`),
                            }
                          : t('db.offline')
                    }
                    data-testid="site-nav-database"
                    onClick={() => switchTab('database')}
                  >
                    <HugeiconsIcon icon={Database02Icon} strokeWidth={2} />
                    <span>{t('nav.database')}</span>
                    {renderSidebarKbd(`${modKeyLabel}4`, liveToolsEnabled && !showDatabaseBadge)}
                  </SidebarMenuButton>
                  {showDatabaseBadge && (
                    <SidebarMenuBadge
                      aria-label={t('ws.badge_cached_count', { count: databaseBadgeCount })}
                      data-testid="site-nav-database-cache-count"
                    >
                      {databaseBadgeCount}
                    </SidebarMenuBadge>
                  )}
                </SidebarMenuItem>
              </SidebarMenu>
            </SidebarGroupContent>
          </SidebarGroup>

          <SidebarGroup
            data-scroll-group={t('nav.site_network')}
            data-testid="site-nav-group-network"
          >
            <SidebarGroupLabel>{t('nav.site_network')}</SidebarGroupLabel>
            <SidebarGroupContent>
              <SidebarMenu>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    isActive={!gateActive && tab === 'portscan'}
                    aria-current={!gateActive && tab === 'portscan' ? 'page' : undefined}
                    aria-keyshortcuts={`${ariaModKey}+5`}
                    disabled={!liveToolsEnabled}
                    tooltip={
                      cachedMode
                        ? t('ws.cached_tool_tooltip')
                        : liveToolsEnabled
                          ? {
                              children: renderShortcutTooltip(t('nav.portscan'), `${modKeyLabel}5`),
                            }
                          : t('portscan.offline')
                    }
                    data-testid="site-nav-portscan"
                    onClick={() => switchTab('portscan')}
                  >
                    <HugeiconsIcon icon={Radar01Icon} strokeWidth={2} />
                    <span>{t('nav.portscan')}</span>
                    {renderSidebarKbd(`${modKeyLabel}5`, liveToolsEnabled && !showPortScanBadge)}
                  </SidebarMenuButton>
                  {showPortScanBadge && (
                    <SidebarMenuBadge
                      aria-label={t('ws.badge_cached_count', {
                        count: cacheSummary?.port_scans ?? 0,
                      })}
                      data-testid="site-nav-portscan-cache-count"
                    >
                      {cacheSummary?.port_scans}
                    </SidebarMenuBadge>
                  )}
                </SidebarMenuItem>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    isActive={!gateActive && tab === 'procnet'}
                    aria-current={!gateActive && tab === 'procnet' ? 'page' : undefined}
                    aria-keyshortcuts={`${ariaModKey}+6`}
                    disabled={!liveToolsEnabled}
                    tooltip={
                      cachedMode
                        ? t('ws.cached_tool_tooltip')
                        : liveToolsEnabled
                          ? { children: renderShortcutTooltip(t('nav.procnet'), `${modKeyLabel}6`) }
                          : t('procnet.offline')
                    }
                    data-testid="site-nav-procnet"
                    onClick={() => switchTab('procnet')}
                  >
                    <HugeiconsIcon icon={CpuIcon} strokeWidth={2} />
                    <span>{t('nav.procnet')}</span>
                    {renderSidebarKbd(`${modKeyLabel}6`, liveToolsEnabled && !showProcNetBadge)}
                  </SidebarMenuButton>
                  {showProcNetBadge && (
                    <SidebarMenuBadge
                      aria-label={t('ws.badge_cached_count', {
                        count: cacheSummary?.proc_net ?? 0,
                      })}
                      data-testid="site-nav-procnet-cache-count"
                    >
                      {cacheSummary?.proc_net}
                    </SidebarMenuBadge>
                  )}
                </SidebarMenuItem>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    isActive={!gateActive && tab === 'http_repeater'}
                    aria-current={!gateActive && tab === 'http_repeater' ? 'page' : undefined}
                    aria-keyshortcuts={`${ariaModKey}+7`}
                    disabled={!liveToolsEnabled}
                    tooltip={
                      cachedMode
                        ? t('ws.cached_tool_tooltip')
                        : liveToolsEnabled
                          ? {
                              children: renderShortcutTooltip(
                                t('nav.http_repeater'),
                                `${modKeyLabel}7`
                              ),
                            }
                          : t('repeater.offline')
                    }
                    data-testid="site-nav-http-repeater"
                    onClick={() => switchTab('http_repeater')}
                  >
                    <HugeiconsIcon icon={Globe02Icon} strokeWidth={2} />
                    <span>{t('nav.http_repeater')}</span>
                    {renderSidebarKbd(`${modKeyLabel}7`, liveToolsEnabled && !showRepeaterBadge)}
                  </SidebarMenuButton>
                  {showRepeaterBadge && (
                    <SidebarMenuBadge
                      aria-label={t('ws.badge_cached_count', {
                        count: cacheSummary?.http_repeater ?? 0,
                      })}
                      data-testid="site-nav-repeater-cache-count"
                    >
                      {cacheSummary?.http_repeater}
                    </SidebarMenuBadge>
                  )}
                </SidebarMenuItem>
                <SidebarMenuItem>
                  {(() => {
                    const reconShortcutNum = getWorkspaceTabShortcutNumber(site?.runtime, 'recon');
                    const reconShortcutLabel =
                      reconShortcutNum !== null ? `${modKeyLabel}${reconShortcutNum}` : null;
                    return (
                      <SidebarMenuButton
                        isActive={!gateActive && tab === 'recon'}
                        aria-current={!gateActive && tab === 'recon' ? 'page' : undefined}
                        aria-keyshortcuts={
                          reconShortcutNum !== null
                            ? `${ariaModKey}+${reconShortcutNum}`
                            : undefined
                        }
                        disabled={!liveToolsEnabled}
                        tooltip={
                          cachedMode
                            ? t('ws.cached_tool_tooltip')
                            : liveToolsEnabled
                              ? reconShortcutLabel
                                ? {
                                    children: renderShortcutTooltip(
                                      t('nav.recon'),
                                      reconShortcutLabel
                                    ),
                                  }
                                : t('nav.recon')
                              : t('recon.offline')
                        }
                        data-testid="site-nav-recon"
                        onClick={() => switchTab('recon')}
                      >
                        <HugeiconsIcon icon={BinocularsIcon} strokeWidth={2} />
                        <span>{t('nav.recon')}</span>
                        {reconShortcutLabel &&
                          renderSidebarKbd(reconShortcutLabel, liveToolsEnabled)}
                      </SidebarMenuButton>
                    );
                  })()}
                </SidebarMenuItem>
              </SidebarMenu>
            </SidebarGroupContent>
          </SidebarGroup>

          {(site?.runtime === 'java' || site?.runtime === 'dotnet') && (
            <SidebarGroup
              data-scroll-group={t('nav.site_runtime')}
              data-testid="site-nav-group-runtime"
            >
              <SidebarGroupLabel>{t('nav.site_runtime')}</SidebarGroupLabel>
              <SidebarGroupContent>
                <SidebarMenu>
                  <SidebarMenuItem>
                    {(() => {
                      const containerShortcutNum = getWorkspaceTabShortcutNumber(
                        site?.runtime,
                        'container'
                      );
                      const containerShortcutLabel =
                        containerShortcutNum !== null
                          ? `${modKeyLabel}${containerShortcutNum}`
                          : null;
                      return (
                        <SidebarMenuButton
                          isActive={!gateActive && tab === 'container'}
                          aria-current={!gateActive && tab === 'container' ? 'page' : undefined}
                          aria-keyshortcuts={
                            containerShortcutNum !== null
                              ? `${ariaModKey}+${containerShortcutNum}`
                              : undefined
                          }
                          disabled={!liveToolsEnabled}
                          tooltip={
                            cachedMode
                              ? t('ws.cached_tool_tooltip')
                              : liveToolsEnabled
                                ? containerShortcutLabel
                                  ? {
                                      children: renderShortcutTooltip(
                                        t('nav.container'),
                                        containerShortcutLabel
                                      ),
                                    }
                                  : t('nav.container')
                                : site.runtime === 'java'
                                  ? t('jc.offline')
                                  : t('dc.offline')
                          }
                          data-testid="site-nav-container"
                          onClick={() => switchTab('container')}
                        >
                          <HugeiconsIcon icon={Database01Icon} strokeWidth={2} />
                          <span>{t('nav.container')}</span>
                          {containerShortcutLabel &&
                            renderSidebarKbd(
                              containerShortcutLabel,
                              liveToolsEnabled && !showContainerBadge
                            )}
                        </SidebarMenuButton>
                      );
                    })()}
                    {showContainerBadge && (
                      <SidebarMenuBadge
                        aria-label={t('ws.badge_cached_count', {
                          count: containerCacheCount,
                        })}
                        data-testid="site-nav-container-cache-count"
                      >
                        {containerCacheCount}
                      </SidebarMenuBadge>
                    )}
                  </SidebarMenuItem>
                  {site?.runtime === 'dotnet' && (
                    <SidebarMenuItem>
                      {(() => {
                        const dotnetExecShortcutNum = getWorkspaceTabShortcutNumber(
                          site?.runtime,
                          'dotnet_exec'
                        );
                        const dotnetExecShortcutLabel =
                          dotnetExecShortcutNum !== null
                            ? `${modKeyLabel}${dotnetExecShortcutNum}`
                            : null;
                        return (
                          <SidebarMenuButton
                            isActive={!gateActive && tab === 'dotnet_exec'}
                            aria-current={!gateActive && tab === 'dotnet_exec' ? 'page' : undefined}
                            aria-keyshortcuts={
                              dotnetExecShortcutNum !== null
                                ? `${ariaModKey}+${dotnetExecShortcutNum}`
                                : undefined
                            }
                            disabled={!liveToolsEnabled}
                            tooltip={
                              cachedMode
                                ? t('ws.cached_tool_tooltip')
                                : liveToolsEnabled
                                  ? dotnetExecShortcutLabel
                                    ? {
                                        children: renderShortcutTooltip(
                                          t('nav.dotnet_exec'),
                                          dotnetExecShortcutLabel
                                        ),
                                      }
                                    : t('nav.dotnet_exec')
                                  : t('de.offline')
                            }
                            data-testid="site-nav-dotnet-exec"
                            onClick={() => switchTab('dotnet_exec')}
                          >
                            <HugeiconsIcon icon={CodeIcon} strokeWidth={2} />
                            <span>{t('nav.dotnet_exec')}</span>
                            {dotnetExecShortcutLabel &&
                              renderSidebarKbd(
                                dotnetExecShortcutLabel,
                                liveToolsEnabled && !showDotNetExecBadge
                              )}
                          </SidebarMenuButton>
                        );
                      })()}
                      {showDotNetExecBadge && (
                        <SidebarMenuBadge
                          aria-label={t('ws.badge_cached_count', {
                            count: cacheSummary?.dotnet_exec ?? 0,
                          })}
                          data-testid="site-nav-dotnet-exec-cache-count"
                        >
                          {cacheSummary?.dotnet_exec}
                        </SidebarMenuBadge>
                      )}
                    </SidebarMenuItem>
                  )}
                  {site?.runtime === 'java' && (
                    <SidebarMenuItem>
                      {(() => {
                        const javaExecShortcutNum = getWorkspaceTabShortcutNumber(
                          site?.runtime,
                          'java_exec'
                        );
                        const javaExecShortcutLabel =
                          javaExecShortcutNum !== null
                            ? `${modKeyLabel}${javaExecShortcutNum}`
                            : null;
                        return (
                          <SidebarMenuButton
                            isActive={!gateActive && tab === 'java_exec'}
                            aria-current={!gateActive && tab === 'java_exec' ? 'page' : undefined}
                            aria-keyshortcuts={
                              javaExecShortcutNum !== null
                                ? `${ariaModKey}+${javaExecShortcutNum}`
                                : undefined
                            }
                            disabled={!liveToolsEnabled}
                            tooltip={
                              cachedMode
                                ? t('ws.cached_tool_tooltip')
                                : liveToolsEnabled
                                  ? javaExecShortcutLabel
                                    ? {
                                        children: renderShortcutTooltip(
                                          t('nav.java_exec'),
                                          javaExecShortcutLabel
                                        ),
                                      }
                                    : t('nav.java_exec')
                                  : t('je.offline')
                            }
                            data-testid="site-nav-java-exec"
                            onClick={() => switchTab('java_exec')}
                          >
                            <HugeiconsIcon icon={CodeIcon} strokeWidth={2} />
                            <span>{t('nav.java_exec')}</span>
                            {javaExecShortcutLabel &&
                              renderSidebarKbd(
                                javaExecShortcutLabel,
                                liveToolsEnabled && !showJavaExecBadge
                              )}
                          </SidebarMenuButton>
                        );
                      })()}
                      {showJavaExecBadge && (
                        <SidebarMenuBadge
                          aria-label={t('ws.badge_cached_count', {
                            count: cacheSummary?.java_exec ?? 0,
                          })}
                          data-testid="site-nav-java-exec-cache-count"
                        >
                          {cacheSummary?.java_exec}
                        </SidebarMenuBadge>
                      )}
                    </SidebarMenuItem>
                  )}
                  {site?.runtime === 'java' && (
                    <SidebarMenuItem>
                      {(() => {
                        const javaInspectorShortcutNum = getWorkspaceTabShortcutNumber(
                          site?.runtime,
                          'java_inspector'
                        );
                        const javaInspectorShortcutLabel =
                          javaInspectorShortcutNum !== null
                            ? `${modKeyLabel}${javaInspectorShortcutNum}`
                            : null;
                        return (
                          <SidebarMenuButton
                            isActive={!gateActive && tab === 'java_inspector'}
                            aria-current={
                              !gateActive && tab === 'java_inspector' ? 'page' : undefined
                            }
                            aria-keyshortcuts={
                              javaInspectorShortcutNum !== null
                                ? `${ariaModKey}+${javaInspectorShortcutNum}`
                                : undefined
                            }
                            disabled={!liveToolsEnabled}
                            tooltip={
                              cachedMode
                                ? t('ws.cached_tool_tooltip')
                                : liveToolsEnabled
                                  ? javaInspectorShortcutLabel
                                    ? {
                                        children: renderShortcutTooltip(
                                          t('nav.java_inspector'),
                                          javaInspectorShortcutLabel
                                        ),
                                      }
                                    : t('nav.java_inspector')
                                  : t('ji.offline')
                            }
                            data-testid="site-nav-java-inspector"
                            onClick={() => switchTab('java_inspector')}
                          >
                            <HugeiconsIcon icon={Activity01Icon} strokeWidth={2} />
                            <span>{t('nav.java_inspector')}</span>
                            {javaInspectorShortcutLabel &&
                              renderSidebarKbd(
                                javaInspectorShortcutLabel,
                                liveToolsEnabled && !showJavaInspectorBadge
                              )}
                          </SidebarMenuButton>
                        );
                      })()}
                      {showJavaInspectorBadge && (
                        <SidebarMenuBadge
                          aria-label={t('ws.badge_cached_count', {
                            count: cacheSummary?.java_inspector ?? 0,
                          })}
                          data-testid="site-nav-java-inspector-cache-count"
                        >
                          {cacheSummary?.java_inspector}
                        </SidebarMenuBadge>
                      )}
                    </SidebarMenuItem>
                  )}
                </SidebarMenu>
              </SidebarGroupContent>
            </SidebarGroup>
          )}

          <SidebarGroup
            data-scroll-group={t('nav.site_extensions')}
            data-testid="site-nav-group-extensions"
          >
            <SidebarGroupLabel>{t('nav.site_extensions')}</SidebarGroupLabel>
            <SidebarGroupContent>
              <SidebarMenu>
                <SidebarMenuItem>
                  {(() => {
                    const pluginsShortcutNum = getWorkspaceTabShortcutNumber(
                      site?.runtime,
                      'plugins'
                    );
                    const pluginsShortcutLabel =
                      pluginsShortcutNum !== null ? `${modKeyLabel}${pluginsShortcutNum}` : null;
                    return (
                      <SidebarMenuButton
                        isActive={!gateActive && tab === 'plugins'}
                        aria-current={!gateActive && tab === 'plugins' ? 'page' : undefined}
                        aria-keyshortcuts={
                          pluginsShortcutNum !== null
                            ? `${ariaModKey}+${pluginsShortcutNum}`
                            : undefined
                        }
                        disabled={!liveToolsEnabled}
                        tooltip={
                          cachedMode
                            ? t('ws.cached_tool_tooltip')
                            : liveToolsEnabled
                              ? pluginsShortcutLabel
                                ? {
                                    children: renderShortcutTooltip(
                                      t('nav.plugins'),
                                      pluginsShortcutLabel
                                    ),
                                  }
                                : t('nav.plugins')
                              : t('plugins.offline')
                        }
                        data-testid="site-nav-plugins"
                        onClick={() => switchTab('plugins')}
                      >
                        <HugeiconsIcon icon={PuzzleIcon} strokeWidth={2} />
                        <span>{t('nav.plugins')}</span>
                        {pluginsShortcutLabel &&
                          renderSidebarKbd(
                            pluginsShortcutLabel,
                            liveToolsEnabled && !showPluginsBadge
                          )}
                      </SidebarMenuButton>
                    );
                  })()}
                  {showPluginsBadge && (
                    <SidebarMenuBadge
                      aria-label={t('ws.badge_cached_count', { count: pluginsBadgeCount })}
                      data-testid="site-nav-plugins-cache-count"
                    >
                      {pluginsBadgeCount}
                    </SidebarMenuBadge>
                  )}
                </SidebarMenuItem>
              </SidebarMenu>
            </SidebarGroupContent>
          </SidebarGroup>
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
              <div className="flex min-w-0 items-baseline gap-2">
                <h1 className="shrink-0 font-heading text-sm font-semibold">{headerTitle}</h1>
                {site?.endpoint ? (
                  <>
                    <span aria-hidden="true" className="shrink-0 text-muted-foreground">
                      ·
                    </span>
                    <MiddleTruncate
                      text={site.endpoint}
                      className="min-w-0 font-mono text-xs text-muted-foreground select-text"
                      tooltipSide="bottom"
                      data-testid="site-header-endpoint"
                    />
                  </>
                ) : null}
              </div>
            </div>

            <TooltipGroup side="bottom" sideOffset={4} className="flex shrink-0 items-center gap-2">
              <Button
                variant="outline"
                size="sm"
                className="gap-2 text-muted-foreground hover:text-foreground"
                data-testid="quick-switcher-trigger"
                onClick={() => {
                  setInspectorOpen(false);
                  setQuickOpen(true);
                }}
              >
                <HugeiconsIcon icon={Search01Icon} strokeWidth={2} className="size-4" />
                <span className="hidden sm:inline">{t('nav.search')}</span>
                <span className="hidden font-mono text-3xs text-muted-foreground sm:inline">
                  {isMac ? '⌘K' : 'Ctrl+K'}
                </span>
              </Button>
              <UpdateHeaderButton
                currentVersion={workspace?.app_version}
                beforeRestart={handleBeforeUpdateRestart}
              />
              {site && (
                <ConnectionInspectorPopover
                  site={site}
                  open={inspectorOpen}
                  onOpenChange={setInspectorOpen}
                  gateState={gateState}
                  cachedMode={cachedMode}
                  gateActive={gateActive}
                  liveRttMs={liveRttMs}
                  refreshing={refreshing}
                  reconnecting={reconnecting}
                  transportChanging={transportChanging}
                  siteHasDrift={siteHasDrift}
                  inspectorError={inspectorError}
                  shortcutLabel={`${modKeyLabel}I`}
                  ariaKeyShortcut={`${ariaModKey}+I`}
                  onDismissInspectorError={() => setInspectorError('')}
                  onRefreshStatus={() => void handleRefreshStatus()}
                  onReconnect={handleReconnect}
                  onEnterCachedMode={() => handleEnterCachedMode(false)}
                  onOpenSettings={() => setSettingsOpen(true)}
                  onUpgradeTransport={() => void handleUpgradeTransport()}
                  onDowngradeTransport={() => void handleDowngradeTransport()}
                  t={t}
                />
              )}
              {site && <Separator orientation="vertical" className="h-4" />}
              <TooltipGroupStrip className="flex items-center gap-1">
                {site && (
                  <TooltipLabel
                    content={renderShortcutTooltip(t('ws.settings_tooltip'), `${modKeyLabel},`)}
                    side="bottom"
                  >
                    <Button
                      variant="ghost"
                      size="icon-sm"
                      aria-label={t('ws.settings_tooltip')}
                      aria-keyshortcuts={`${ariaModKey}+,`}
                      data-testid="site-settings-btn"
                      onClick={() => setSettingsOpen(true)}
                    >
                      <HugeiconsIcon icon={Settings01Icon} strokeWidth={2} />
                    </Button>
                  </TooltipLabel>
                )}
                <NotificationBell />
              </TooltipGroupStrip>
            </TooltipGroup>
          </header>

          <div
            role="status"
            aria-live="polite"
            aria-atomic="true"
            className="sr-only"
            data-testid="site-live-status-region"
          >
            {liveAnnouncement.text
              ? `${liveAnnouncement.text}${liveAnnouncement.seq % 2 === 1 ? '\u200B' : ''}`
              : ''}
          </div>

          <SidebarMain
            className={cn(
              'mx-auto w-full max-w-[1440px] gap-6 px-6 py-6',
              isViewportLocked && 'gap-4 overflow-hidden py-4'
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
                ref={gateFocusRef}
                tabIndex={-1}
                className="flex flex-1 items-center justify-center py-8 outline-none"
                data-testid="site-connect-gate"
              >
                <div className="flex w-full max-w-lg flex-col gap-6">
                  <ProbeElapsedIndicator
                    key={site.id}
                    siteName={site.name}
                    endpoint={site.endpoint}
                    proxyDisplay={site.proxy_display}
                  />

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
                          gateStateRef.current = 'failed';
                        }}
                      >
                        {t('common.cancel')}
                      </Button>
                      <Button
                        size="sm"
                        variant="ghost"
                        onClick={() => {
                          probeAbortRef.current?.abort();
                          setProbeError({
                            code: 'canceled',
                            message: t('ws.canceled_msg'),
                          });
                          setGateState('failed');
                          gateStateRef.current = 'failed';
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
                        ? t('ws.browse_cached_count', { total: totalCachedRecords })
                        : t('ws.enter_cached_anytime')}
                    </Button>
                  </div>
                </div>
              </div>
            ) : gateState === 'failed' ? (
              /* Connection Failed Gate with Cached Offline Fallback */
              <div
                ref={gateFocusRef}
                tabIndex={-1}
                className="flex flex-1 flex-col items-center justify-center gap-3 pb-8 outline-none"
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

                <TabActiveProvider activeKey={gateActive ? null : tab}>
                  <div
                    className={cn(
                      'relative flex flex-1 flex-col',
                      isViewportLocked && 'min-h-0 overflow-hidden'
                    )}
                  >
                    {diagnosticsPanelNode && (
                      <KeepAliveTabPanel active={tab === 'diagnostics'} viewportLocked={false}>
                        {diagnosticsPanelNode}
                      </KeepAliveTabPanel>
                    )}

                    {filesPanelNode && (
                      <KeepAliveTabPanel active={tab === 'files'} viewportLocked={true}>
                        {filesPanelNode}
                      </KeepAliveTabPanel>
                    )}

                    {terminalPanelNode && (
                      <KeepAliveTabPanel active={tab === 'terminal'} viewportLocked={true}>
                        {terminalPanelNode}
                      </KeepAliveTabPanel>
                    )}

                    {portScanPanelNode && (
                      <KeepAliveTabPanel active={tab === 'portscan'} viewportLocked={true}>
                        {portScanPanelNode}
                      </KeepAliveTabPanel>
                    )}

                    {procNetPanelNode && (
                      <KeepAliveTabPanel active={tab === 'procnet'} viewportLocked={true}>
                        {procNetPanelNode}
                      </KeepAliveTabPanel>
                    )}

                    {httpRepeaterPanelNode && (
                      <KeepAliveTabPanel active={tab === 'http_repeater'} viewportLocked={true}>
                        {httpRepeaterPanelNode}
                      </KeepAliveTabPanel>
                    )}

                    {containerPanelNode && (
                      <KeepAliveTabPanel active={tab === 'container'} viewportLocked={true}>
                        {containerPanelNode}
                      </KeepAliveTabPanel>
                    )}

                    {dotnetExecPanelNode && (
                      <KeepAliveTabPanel active={tab === 'dotnet_exec'} viewportLocked={true}>
                        {dotnetExecPanelNode}
                      </KeepAliveTabPanel>
                    )}

                    {javaExecPanelNode && (
                      <KeepAliveTabPanel active={tab === 'java_exec'} viewportLocked={true}>
                        {javaExecPanelNode}
                      </KeepAliveTabPanel>
                    )}

                    {javaInspectorPanelNode && (
                      <KeepAliveTabPanel active={tab === 'java_inspector'} viewportLocked={true}>
                        {javaInspectorPanelNode}
                      </KeepAliveTabPanel>
                    )}

                    {pluginsPanelNode && (
                      <KeepAliveTabPanel active={tab === 'plugins'} viewportLocked={true}>
                        {pluginsPanelNode}
                      </KeepAliveTabPanel>
                    )}

                    {databasePanelNode && (
                      <KeepAliveTabPanel active={tab === 'database'} viewportLocked={true}>
                        {databasePanelNode}
                      </KeepAliveTabPanel>
                    )}

                    {reconPanelNode && (
                      <KeepAliveTabPanel active={tab === 'recon'} viewportLocked={false}>
                        {reconPanelNode}
                      </KeepAliveTabPanel>
                    )}
                  </div>
                </TabActiveProvider>
              </>
            )}
          </SidebarMain>
        </SidebarInset>
      </PageScrollProvider>

      {site && (
        <SiteConfigModal
          open={settingsOpen}
          onOpenChange={setSettingsOpen}
          site={site}
          groups={groups}
          allSites={allSites}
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
              setInspectorError('');
              replaceSiteHistory(tabRef.current, filesSubViewRef.current, false);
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
                setFilesResetNonce((n) => n + 1);
                if (!next) return;
                if (next.kind === 'cached') {
                  commitEnterCachedMode(next.keepProbingInBackground);
                } else {
                  commitSwitchTab(next.tab, true, next.filesView);
                }
              }}
            >
              {t('fm.discard_changes')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
      <QuickSwitcher
        open={quickOpen}
        onOpenChange={setQuickOpen}
        sites={allSites}
        groups={groups}
        openSiteIds={openSiteIds}
        currentSite={site}
        currentSiteTab={tab}
        currentSiteCachedMode={cachedMode}
        currentSiteGateActive={gateActive}
        onSelectCurrentSiteTab={handleQuickSelectCurrentSiteTab}
        onEnterSite={handleQuickEnterSite}
        onSelectGroup={handleQuickSelectGroup}
        onSwitchHubTab={handleQuickSwitchHubTab}
        onNewSite={handleQuickNewSite}
        onGenerateArtifact={handleQuickGenerateArtifact}
        onOpenSiteSettings={site ? handleQuickOpenSiteSettings : undefined}
        onOpenConnectionInspector={site ? handleQuickOpenConnectionInspector : undefined}
        onRefreshSiteStatus={site ? () => void handleRefreshStatus() : undefined}
      />
      <Toaster />
      <NotificationHost />
      <OpsecAlertHost />
    </SidebarProvider>
  );
}
