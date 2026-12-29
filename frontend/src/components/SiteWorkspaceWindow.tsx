import { useCallback, useEffect, useMemo, useReducer, useRef, useState } from 'react';
import { cn } from 'cn';

import { classifyError, isDesktopSession, runtimesMatch } from '@/api';
import {
  buildQuickPathBookmarks,
  extractFileRoots,
  resolveDefaultWorkingDir,
  type QuickPathBookmark,
} from '@/components/file-manager/quickPaths';
import { MobileSidebarAutoClose } from '@/components/RouteErrorBoundary';
import { useWorkspaceConnectionActions } from '@/components/site-workspace/useWorkspaceConnectionActions';
import { useWorkspaceNavigation } from '@/components/site-workspace/useWorkspaceNavigation';
import { useWorkspaceShortcutsAndQuickSwitcher } from '@/components/site-workspace/useWorkspaceShortcutsAndQuickSwitcher';
import { useWorkspaceSiteLifecycle } from '@/components/site-workspace/useWorkspaceSiteLifecycle';
import { useWorkspaceWindowSync } from '@/components/site-workspace/useWorkspaceWindowSync';
import { WorkspaceDialogs } from '@/components/site-workspace/WorkspaceDialogs';
import {
  WorkspaceGateScreen,
  WorkspaceStatusBanners,
} from '@/components/site-workspace/WorkspaceGateAndBanners';
import { WorkspaceHeader } from '@/components/site-workspace/WorkspaceHeader';
import {
  canUseFileManager,
  canUseLiveTools,
  CONFIG_ERROR_CATEGORIES,
  fileManagerDisabledReason,
  parseInitialRoute,
  WorkspacePageScrollBar,
  type GateState,
  type InitialSiteRoute,
} from '@/components/site-workspace/workspaceHelpers';
import { WorkspaceSidebar } from '@/components/site-workspace/WorkspaceSidebar';
import { WorkspaceTabPanels } from '@/components/site-workspace/WorkspaceTabPanels';
import {
  createInitialWorkspaceUiState,
  workspaceUiReducer,
} from '@/components/site-workspace/workspaceUiReducer';
import { useDocumentTitleWithNotifications } from '@/components/ui/notifications';
import { PageScrollProvider } from '@/components/ui/page-scroll-context';
import { SidebarInset, SidebarMain, SidebarProvider } from '@/components/ui/sidebar';
import { SkipLink } from '@/components/ui/skip-link';
import { useSitePreferences } from '@/hooks/useSitePreferences';
import { useSiteTransfers } from '@/hooks/useSiteTransfers';
import { listCachedDirs } from '@/lib/fsCache';
import { useI18n } from '@/lib/i18n';
import { getRuntimeMeta } from '@/lib/runtimeMeta';
import { hasTrafficProfileDrift } from '@/lib/traffic/trafficProfile';
import {
  focusControlHubWindow,
  postSyncMessage,
  useSyncedAppearance,
  useSyncedTheme,
} from '@/lib/windowSync';
import type {
  Site,
  SiteDatabasePreferences,
  SiteDiagnosticsPreferences,
  SiteFilesPreferences,
  SiteHTTPRepeaterPreferences,
  SitePortScanPreferences,
  SiteProcNetPreferences,
  SiteTab,
  SiteTerminalPreferences,
  SiteTransferPreferences,
} from '@/types';

export type { QuickPathBookmark };

interface Props {
  siteId: string;
}

export function SiteWorkspaceWindow({ siteId }: Props) {
  const initialRouteFromUrl = useRef<InitialSiteRoute | null>(parseInitialRoute());
  const gateStateRef = useRef<GateState>('none');

  const [ui, dispatchUi] = useReducer(workspaceUiReducer, undefined, createInitialWorkspaceUiState);
  const settingsOpenRef = useRef(ui.settingsOpen);
  settingsOpenRef.current = ui.settingsOpen;
  const pendingTabSwitchRef = useRef(ui.pendingTabSwitch);
  pendingTabSwitchRef.current = ui.pendingTabSwitch;

  const [liveAnnouncement, setLiveAnnouncement] = useState<{ seq: number; text: string }>({
    seq: 0,
    text: '',
  });
  const announceLive = useCallback((text: string) => {
    setLiveAnnouncement((prev) => ({ seq: prev.seq + 1, text }));
  }, []);

  const isMac = useMemo(() => /mac/i.test(navigator.platform || navigator.userAgent), []);
  const modKeyLabel = isMac ? '⌘' : 'Ctrl+';
  const ariaModKey = isMac ? 'Meta' : 'Control';

  const { resolvedDark } = useSyncedTheme();
  useSyncedAppearance(resolvedDark);
  const { t, locale } = useI18n();

  const {
    preferences: sitePreferences,
    refresh: refreshSitePreferences,
    updatePreferences: updateSitePreferences,
  } = useSitePreferences(siteId);

  const siteRefForNav = useRef<Site | null>(null);

  const nav = useWorkspaceNavigation({
    siteId,
    initialRouteFromUrl,
    gateStateRef,
    siteRef: siteRefForNav,
    dispatchUi,
  });

  const lifecycle = useWorkspaceSiteLifecycle({
    siteId,
    initialRouteFromUrl,
    refreshSitePreferences,
    announceLive,
    dispatchUi,
    tabRef: nav.tabRef,
    filesSubViewRef: nav.filesSubViewRef,
    userSwitchedTabRef: nav.userSwitchedTabRef,
    fileEditorDirtyRef: nav.fileEditorDirtyRef,
    setTab: nav.setTab,
    setFilesSubView: nav.setFilesSubView,
    replaceSiteHistory: nav.replaceSiteHistory,
    switchTab: nav.switchTab,
    commitSwitchTab: nav.commitSwitchTab,
    gateStateRef,
  });

  siteRefForNav.current = lifecycle.site;
  const cachedMode = lifecycle.gateState === 'cached';
  const gateActive = lifecycle.gateState === 'probing' || lifecycle.gateState === 'failed';

  const { markTabVisited, tab: activeTab } = nav;
  useEffect(() => {
    if (gateActive) return;
    markTabVisited(activeTab);
  }, [activeTab, gateActive, markTabVisited]);

  const connectionActions = useWorkspaceConnectionActions({
    siteRef: lifecycle.siteRef,
    gateStateRef,
    tabRef: nav.tabRef,
    filesSubViewRef: nav.filesSubViewRef,
    refreshCheckAbortRef: lifecycle.refreshCheckAbortRef,
    setSite: lifecycle.setSite,
    setRefreshing: lifecycle.setRefreshing,
    setLiveRttMs: lifecycle.setLiveRttMs,
    setReportedRuntime: lifecycle.setReportedRuntime,
    setProbeError: lifecycle.setProbeError,
    setGateState: lifecycle.setGateState,
    dispatchUi,
    announceLive,
    replaceSiteHistory: nav.replaceSiteHistory,
    fetchSite: lifecycle.fetchSite,
    runLiveProbe: lifecycle.runLiveProbe,
  });

  useWorkspaceWindowSync({
    siteId,
    site: lifecycle.site,
    tab: nav.tab,
    gateState: lifecycle.gateState,
    latestSnapData: lifecycle.latestSnapData,
    deletedRef: lifecycle.deletedRef,
    fetchSeqRef: lifecycle.fetchSeqRef,
    lastFetchAtRef: lifecycle.lastFetchAtRef,
    probeAbortRef: lifecycle.probeAbortRef,
    refreshCheckAbortRef: lifecycle.refreshCheckAbortRef,
    gateStateRef,
    setRefreshing: lifecycle.setRefreshing,
    setSite: lifecycle.setSite,
    setLoadErrorRaw: lifecycle.setLoadErrorRaw,
    setLoadError: lifecycle.setLoadError,
    setGateState: lifecycle.setGateState,
    setCacheSummary: lifecycle.setCacheSummary,
    setLatestSnapData: lifecycle.setLatestSnapData,
    dispatchUi,
    fetchSite: lifecycle.fetchSite,
    openTransfersView: nav.openTransfersView,
    switchTab: nav.switchTab,
  });

  const isDesktopWindow = Boolean(lifecycle.workspace?.desktop_mode) && isDesktopSession();

  const quickAndShortcuts = useWorkspaceShortcutsAndQuickSwitcher({
    siteId,
    isMac,
    desktopMode: isDesktopWindow,
    quickOpen: ui.quickOpen,
    settingsOpen: ui.settingsOpen,
    pendingTabSwitch: ui.pendingTabSwitch,
    gateActive,
    gateStateRef,
    siteRef: lifecycle.siteRef,
    tabRef: nav.tabRef,
    settingsOpenRef,
    pendingTabSwitchRef,
    dispatchUi,
    handleFilesSubViewChange: nav.handleFilesSubViewChange,
    switchTab: nav.switchTab,
  });

  const prevSiteIdRef = useRef(siteId);
  const {
    deletedRef,
    setLoadErrorRaw,
    setLoadError,
    setSite,
    setCacheSummary,
    setLoading,
    setLatestSnapData,
  } = lifecycle;
  const { resetNavigationForSiteChange } = nav;

  useEffect(() => {
    const siteChanged = prevSiteIdRef.current !== siteId;
    prevSiteIdRef.current = siteId;
    deletedRef.current = false;
    dispatchUi({ type: 'RESET_FOR_SITE_CHANGE' });
    setLoadErrorRaw(null);
    setLoadError('');
    setSite(null);
    setCacheSummary(null);
    setLoading(true);
    setLatestSnapData(null);
    resetNavigationForSiteChange(siteChanged);
  }, [
    deletedRef,
    resetNavigationForSiteChange,
    setCacheSummary,
    setLatestSnapData,
    setLoadError,
    setLoadErrorRaw,
    setLoading,
    setSite,
    siteId,
  ]);

  const { site, cacheSummary, workspace, gateState, latestSnapData, probeError } = lifecycle;
  const windowBaseTitle = site
    ? `${site.name} [${getRuntimeMeta(site.runtime, t).label}] — NoOne`
    : t('ws.window_title_fallback');
  useDocumentTitleWithNotifications(windowBaseTitle);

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

  const filesEnabled = !gateActive && canUseFileManager(site, cachedMode);
  const filesTooltip = fileManagerDisabledReason(site, cachedMode, t);
  const liveToolsEnabled = !gateActive && canUseLiveTools(site, cachedMode);
  const terminalEnabled = liveToolsEnabled && site?.runtime !== 'asp';
  const handleUpdateSiteTransferPreferences = useCallback(
    (patch: SiteTransferPreferences) => {
      void updateSitePreferences({ files: { transfer: patch } });
    },
    [updateSitePreferences]
  );
  const transfers = useSiteTransfers(
    site,
    cachedMode || gateActive,
    nav.openTransfersView,
    nav.tab === 'files',
    {
      siteTransferPreferences: sitePreferences.files?.transfer,
      payloadSplitBytes: sitePreferences.connection?.payload_split_bytes || 0,
      onUpdateSiteTransferPreferences: handleUpdateSiteTransferPreferences,
    }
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

  const handleBackToHub = useCallback(() => {
    void focusControlHubWindow(isDesktopWindow);
  }, [isDesktopWindow]);
  const handleOpenSettings = useCallback(() => {
    dispatchUi({ type: 'SET_SETTINGS_OPEN', open: true });
  }, []);
  const { switchTab } = nav;
  const handleBackToDiagnostics = useCallback(() => {
    switchTab('diagnostics');
  }, [switchTab]);
  const handleGoHomeDiagnostics = useCallback(() => {
    switchTab('diagnostics', false);
  }, [switchTab]);
  const handleOpenPresetSettings = useCallback(() => {
    void focusControlHubWindow(isDesktopWindow, {
      tab: 'settings',
      settingsTab: 'portscan',
    });
  }, [isDesktopWindow]);
  const handleOpenTagSettings = useCallback(() => {
    void focusControlHubWindow(isDesktopWindow, {
      tab: 'settings',
      settingsTab: 'process_tags',
    });
  }, [isDesktopWindow]);
  const handleQuickOpenSiteSettings = useCallback(() => {
    dispatchUi({ type: 'SET_INSPECTOR_OPEN', open: false });
    dispatchUi({ type: 'SET_SETTINGS_OPEN', open: true });
  }, []);
  const handleQuickOpenConnectionInspector = useCallback(() => {
    dispatchUi({ type: 'SET_SETTINGS_OPEN', open: false });
    dispatchUi({ type: 'SET_INSPECTOR_OPEN', open: true });
  }, []);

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

  let headerTitle = sectionTitles[nav.tab];
  if (gateState === 'probing') {
    headerTitle = t('ws.connecting');
  } else if (gateState === 'failed') {
    headerTitle = t('ws.connection_failed');
  } else if (nav.tab === 'files' && nav.filesSubView === 'transfers') {
    headerTitle = `${sectionTitles.files} / ${t('nav.transfers')}`;
  }

  const siteHasDrift = hasTrafficProfileDrift(site);
  const classifiedLoadError = useMemo(
    () => (lifecycle.loadErrorRaw ? classifyError(lifecycle.loadErrorRaw, locale) : null),
    [lifecycle.loadErrorRaw, locale]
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
    if (
      !site ||
      !lifecycle.reportedRuntime ||
      runtimesMatch(site.runtime, lifecycle.reportedRuntime)
    ) {
      return null;
    }
    return classifyError(
      {
        code: 'runtime_mismatch',
        message: `expected=${site.runtime}, reported=${lifecycle.reportedRuntime}`,
      },
      locale
    );
  }, [lifecycle.reportedRuntime, locale, site]);

  const isViewportLocked =
    (nav.tab === 'files' ||
      nav.tab === 'terminal' ||
      nav.tab === 'portscan' ||
      nav.tab === 'procnet' ||
      nav.tab === 'http_repeater' ||
      nav.tab === 'container' ||
      nav.tab === 'dotnet_exec' ||
      nav.tab === 'java_exec' ||
      nav.tab === 'java_inspector' ||
      nav.tab === 'plugins' ||
      nav.tab === 'database') &&
    !gateActive;

  const canUseFm = canUseFileManager(site, cachedMode);
  const showGateScreen =
    lifecycle.loading ||
    ui.siteDeleted ||
    !site ||
    Boolean(lifecycle.loadErrorRaw) ||
    Boolean(lifecycle.loadError) ||
    gateState === 'probing' ||
    gateState === 'failed';

  return (
    <SidebarProvider>
      <SkipLink />
      <MobileSidebarAutoClose watchKey={`${nav.tab}:${nav.filesSubView}`} />
      <WorkspaceSidebar
        siteId={siteId}
        site={site}
        loading={lifecycle.loading}
        desktopMode={isDesktopWindow}
        tab={nav.tab}
        cachedMode={cachedMode}
        gateActive={gateActive}
        filesEnabled={filesEnabled}
        filesTooltip={filesTooltip}
        liveToolsEnabled={liveToolsEnabled}
        terminalEnabled={terminalEnabled}
        shortcutPeekVisible={ui.shortcutPeekVisible}
        modKeyLabel={modKeyLabel}
        ariaModKey={ariaModKey}
        cacheSummary={cacheSummary}
        cachedFilesTotalCount={cachedFilesTotalCount}
        transfers={transfers}
        onSwitchTab={nav.switchTab}
        onFilesSubViewChange={nav.handleFilesSubViewChange}
      />

      <PageScrollProvider>
        <WorkspacePageScrollBar enabled={!isViewportLocked} />
        <SidebarInset
          className={cn(
            'min-w-0 overflow-x-clip',
            isViewportLocked && 'h-[calc(100svh/var(--noone-css-zoom,1))] overflow-hidden'
          )}
          data-testid="site-workspace-window"
        >
          <WorkspaceHeader
            headerTitle={headerTitle}
            site={site}
            appVersion={workspace?.app_version}
            isMac={isMac}
            modKeyLabel={modKeyLabel}
            ariaModKey={ariaModKey}
            inspectorOpen={ui.inspectorOpen}
            onInspectorOpenChange={(open) => dispatchUi({ type: 'SET_INSPECTOR_OPEN', open })}
            gateState={gateState}
            cachedMode={cachedMode}
            gateActive={gateActive}
            liveRttMs={lifecycle.liveRttMs}
            refreshing={lifecycle.refreshing}
            reconnecting={lifecycle.reconnecting}
            transportChanging={connectionActions.transportChanging}
            siteHasDrift={siteHasDrift}
            inspectorError={ui.inspectorError}
            onDismissInspectorError={() => dispatchUi({ type: 'SET_INSPECTOR_ERROR', error: '' })}
            onOpenQuickSwitcher={() => {
              dispatchUi({ type: 'SET_INSPECTOR_OPEN', open: false });
              dispatchUi({ type: 'SET_QUICK_OPEN', open: true });
            }}
            onBeforeUpdateRestart={nav.handleBeforeUpdateRestart}
            onRefreshStatus={() => void connectionActions.handleRefreshStatus()}
            onReconnect={lifecycle.handleReconnect}
            onEnterCachedMode={() => lifecycle.handleEnterCachedMode(false)}
            onOpenSettings={handleOpenSettings}
            onUpgradeTransport={() => void connectionActions.handleUpgradeTransport()}
            onDowngradeTransport={() => void connectionActions.handleDowngradeTransport()}
          />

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
            {showGateScreen ? (
              <WorkspaceGateScreen
                siteId={siteId}
                site={site}
                loading={lifecycle.loading}
                refreshing={lifecycle.refreshing}
                siteDeleted={ui.siteDeleted}
                loadError={lifecycle.loadError}
                loadErrorRaw={lifecycle.loadErrorRaw}
                classifiedLoadError={classifiedLoadError}
                gateState={gateState}
                gateFocusRef={lifecycle.gateFocusRef}
                effectiveGateError={effectiveGateError}
                isGateConfigError={isGateConfigError}
                siteHasDrift={siteHasDrift}
                hasCachedData={hasCachedData}
                totalCachedRecords={totalCachedRecords}
                latestCachedAt={latestCachedAt}
                onBackToHub={handleBackToHub}
                onRetryFetchSite={() => void lifecycle.fetchSite()}
                onCancelProbe={() => {
                  lifecycle.probeAbortRef.current?.abort();
                  lifecycle.setProbeError({
                    code: 'canceled',
                    message: t('ws.canceled_msg'),
                  });
                  lifecycle.setGateState('failed');
                  gateStateRef.current = 'failed';
                }}
                onCancelProbeAndOpenSettings={() => {
                  lifecycle.probeAbortRef.current?.abort();
                  lifecycle.setProbeError({
                    code: 'canceled',
                    message: t('ws.canceled_msg'),
                  });
                  lifecycle.setGateState('failed');
                  gateStateRef.current = 'failed';
                  dispatchUi({ type: 'SET_SETTINGS_OPEN', open: true });
                }}
                onRetryProbe={() => {
                  if (site) {
                    void lifecycle.runLiveProbe(site, {
                      targetTabOnSuccess: initialRouteFromUrl.current?.tab ?? 'diagnostics',
                      targetFilesViewOnSuccess: initialRouteFromUrl.current?.filesView ?? 'browser',
                    });
                  }
                }}
                onEnterCachedMode={lifecycle.handleEnterCachedMode}
                onOpenSettings={handleOpenSettings}
              />
            ) : (
              <>
                <WorkspaceStatusBanners
                  site={site}
                  gateState={gateState}
                  cachedMode={cachedMode}
                  confirmingBind={connectionActions.confirmingBind}
                  showConfirmBindSpinner={connectionActions.showConfirmBindSpinner}
                  onConfirmCredentialInline={() =>
                    void connectionActions.handleConfirmCredentialInline()
                  }
                  onOpenSettings={handleOpenSettings}
                  latestCachedAt={latestCachedAt}
                  totalCachedRecords={totalCachedRecords}
                  reconnecting={lifecycle.reconnecting}
                  showReconnectSpinner={lifecycle.showReconnectSpinner}
                  probeErrorInfo={probeErrorInfo}
                  siteHasDrift={siteHasDrift}
                  onReconnectBackground={() =>
                    void lifecycle.runLiveProbe(site, { background: true })
                  }
                  runtimeMismatchError={runtimeMismatchError}
                  reportedRuntime={lifecycle.reportedRuntime}
                />

                <WorkspaceTabPanels
                  site={site}
                  tab={nav.tab}
                  gateActive={gateActive}
                  cachedMode={cachedMode}
                  isViewportLocked={isViewportLocked}
                  mountedTabs={nav.mountedTabs}
                  sitePreferences={sitePreferences}
                  latestSnapData={latestSnapData}
                  onLatestSnapshotLoaded={setLatestSnapData}
                  canUseFm={canUseFm}
                  terminalEnabled={terminalEnabled}
                  reconnecting={lifecycle.reconnecting}
                  showReconnectSpinner={lifecycle.showReconnectSpinner}
                  confirmingBind={connectionActions.confirmingBind}
                  transfers={transfers}
                  filesResetNonce={nav.filesResetNonce}
                  filesSubView={nav.filesSubView}
                  fileNavTarget={nav.fileNavTarget}
                  defaultWorkingDir={defaultWorkingDir}
                  lastFileManagerPath={nav.lastFileManagerPath}
                  onLastFileManagerPathChange={nav.setLastFileManagerPath}
                  onFileEditorDirtyChange={nav.handleFileEditorDirtyChange}
                  fileRoots={fileRoots}
                  quickPaths={quickPaths}
                  terminalCwdTarget={nav.terminalCwdTarget}
                  defaultTerminalCwd={defaultTerminalCwd}
                  terminalSession={nav.terminalSession}
                  onTerminalSessionChange={nav.setTerminalSession}
                  procNetPortTarget={nav.procNetPortTarget}
                  httpRepeaterUrlTarget={nav.httpRepeaterUrlTarget}
                  databaseSqliteTarget={nav.databaseSqliteTarget}
                  databaseSqlImportTarget={nav.databaseSqlImportTarget}
                  dotnetExecPanel={nav.dotnetExecPanel}
                  dotnetExecAction={nav.dotnetExecAction}
                  javaExecPanel={nav.javaExecPanel}
                  javaExecAction={nav.javaExecAction}
                  javaExecTarget={nav.javaExecTarget}
                  javaInspectorPanel={nav.javaInspectorPanel}
                  javaInspectorAction={nav.javaInspectorAction}
                  javaInspectorTarget={nav.javaInspectorTarget}
                  onBackToHub={handleBackToHub}
                  onGoHomeDiagnostics={handleGoHomeDiagnostics}
                  onBackToDiagnostics={handleBackToDiagnostics}
                  onOpenSettings={handleOpenSettings}
                  onOpenPresetSettings={handleOpenPresetSettings}
                  onOpenTagSettings={handleOpenTagSettings}
                  onSiteMutated={lifecycle.handleSiteMutated}
                  onReconnect={lifecycle.handleReconnect}
                  onConfirmCredential={() => void connectionActions.handleConfirmCredentialInline()}
                  onRefreshCacheSummary={lifecycle.handleRefreshCacheSummary}
                  onFilesSubViewChange={nav.handleFilesSubViewChange}
                  onOpenPathInFiles={nav.handleOpenPathInFiles}
                  onOpenTerminalAtPath={nav.handleOpenTerminalAtPath}
                  onOpenPluginsTab={nav.handleOpenPluginsTab}
                  onInspectPortInProcNet={nav.handleInspectPortInProcNet}
                  onOpenPortInHttpRepeater={nav.handleOpenPortInHttpRepeater}
                  onOpenSqliteInDatabase={nav.handleOpenSqliteInDatabase}
                  onOpenSqlInDatabase={nav.handleOpenSqlInDatabase}
                  onDotNetExecPanelChange={nav.handleDotNetExecPanelChange}
                  onJavaExecPanelChange={nav.handleJavaExecPanelChange}
                  onJavaInspectorPanelChange={nav.handleJavaInspectorPanelChange}
                  onDecompileClassInInspector={nav.handleDecompileClassInInspector}
                  onInspectObjectInInspector={nav.handleInspectObjectInInspector}
                  onExecuteWithLoaderInJavaExec={nav.handleExecuteWithLoaderInJavaExec}
                  onConstructCallInJavaExec={nav.handleConstructCallInJavaExec}
                  onUpdateDiagnosticsPreferences={handleUpdateDiagnosticsPreferences}
                  onUpdateFilesPreferences={handleUpdateFilesPreferences}
                  onUpdateTerminalPreferences={handleUpdateTerminalPreferences}
                  onUpdatePortScanPreferences={handleUpdatePortScanPreferences}
                  onUpdateProcNetPreferences={handleUpdateProcNetPreferences}
                  onUpdateHttpRepeaterPreferences={handleUpdateHttpRepeaterPreferences}
                  onUpdateDatabasePreferences={handleUpdateDatabasePreferences}
                />
              </>
            )}
          </SidebarMain>
        </SidebarInset>
      </PageScrollProvider>

      <WorkspaceDialogs
        site={site}
        groups={quickAndShortcuts.groups}
        allSites={quickAndShortcuts.allSites}
        openSiteIds={quickAndShortcuts.openSiteIds}
        desktopMode={isDesktopWindow}
        tab={nav.tab}
        gateState={gateState}
        cachedMode={cachedMode}
        gateActive={gateActive}
        settingsOpen={ui.settingsOpen}
        onSettingsOpenChange={(open) => dispatchUi({ type: 'SET_SETTINGS_OPEN', open })}
        onSiteConfigUpdated={async (updated, options) => {
          lifecycle.setSite(updated);
          postSyncMessage({ type: 'sites-changed', siteId: updated.id });
          if (options?.skipAutoProbe) {
            return;
          }
          if (
            updated.status === 'connected' &&
            (gateState === 'failed' || gateState === 'cached')
          ) {
            lifecycle.setGateState('connected');
            gateStateRef.current = 'connected';
            dispatchUi({ type: 'SET_INSPECTOR_ERROR', error: '' });
            nav.replaceSiteHistory(nav.tabRef.current, nav.filesSubViewRef.current, false);
          } else if (
            !updated.archived_at &&
            Boolean(updated.endpoint) &&
            updated.credential_bound &&
            (gateState === 'failed' ||
              gateState === 'cached' ||
              updated.status === 'pending_deploy')
          ) {
            void lifecycle.runLiveProbe(updated, { background: false });
          }
        }}
        pendingTabSwitch={ui.pendingTabSwitch}
        dirtyFilePath={nav.fileEditorDirtyRef.current.path}
        onCancelPendingTabSwitch={() => dispatchUi({ type: 'SET_PENDING_TAB_SWITCH', next: null })}
        onConfirmDiscardTabSwitch={() => {
          const next = ui.pendingTabSwitch;
          dispatchUi({ type: 'SET_PENDING_TAB_SWITCH', next: null });
          nav.handleFileEditorDirtyChange(false, '');
          nav.setFilesResetNonce((n) => n + 1);
          if (!next) return;
          if (next.kind === 'cached') {
            lifecycle.commitEnterCachedMode(next.keepProbingInBackground);
          } else {
            nav.commitSwitchTab(next.tab, true, next.filesView);
          }
        }}
        quickOpen={ui.quickOpen}
        onQuickOpenChange={(open) => dispatchUi({ type: 'SET_QUICK_OPEN', open })}
        onQuickSelectCurrentSiteTab={quickAndShortcuts.handleQuickSelectCurrentSiteTab}
        onQuickEnterSite={quickAndShortcuts.handleQuickEnterSite}
        onQuickSelectGroup={quickAndShortcuts.handleQuickSelectGroup}
        onQuickSwitchHubTab={quickAndShortcuts.handleQuickSwitchHubTab}
        onQuickNewSite={quickAndShortcuts.handleQuickNewSite}
        onQuickGenerateArtifact={quickAndShortcuts.handleQuickGenerateArtifact}
        onQuickOpenSiteSettings={site ? handleQuickOpenSiteSettings : undefined}
        onQuickOpenConnectionInspector={site ? handleQuickOpenConnectionInspector : undefined}
        onQuickRefreshSiteStatus={
          site ? () => void connectionActions.handleRefreshStatus() : undefined
        }
      />
    </SidebarProvider>
  );
}
