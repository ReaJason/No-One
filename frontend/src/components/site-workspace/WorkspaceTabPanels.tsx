import React, { Suspense, useMemo } from 'react';
import { cn } from 'cn';

import { DiagnosticsView } from '@/components/DiagnosticsView';
import type { SysInfoSnapshotData } from '@/components/diagnostics/formatters';
import type { QuickPathBookmark } from '@/components/file-manager/quickPaths';
import { RouteErrorBoundary } from '@/components/RouteErrorBoundary';
import {
  DatabaseView,
  DotNetContainerView,
  DotNetExecView,
  FileManagerView,
  HttpRepeaterView,
  JavaContainerView,
  JavaExecView,
  JavaInspectorView,
  KeepAliveTabPanel,
  PluginsView,
  PortScanView,
  ProcNetView,
  ReconView,
  WorkspaceViewLoading,
} from '@/components/site-workspace/workspaceHelpers';
import { TerminalView, type TerminalSessionState } from '@/components/TerminalView';
import type { SiteTransfersController } from '@/hooks/useSiteTransfers';
import { TabActiveProvider } from '@/hooks/useTabActive';
import { useI18n } from '@/lib/i18n';
import type {
  DotNetExecPanelId,
  FileManagerSubView,
  JavaExecBridgeTarget,
  JavaExecPanelId,
  JavaInspectorBridgeTarget,
  JavaInspectorPanelId,
  Site,
  SiteDatabasePreferences,
  SiteDiagnosticsPreferences,
  SiteFilesPreferences,
  SiteHTTPRepeaterPreferences,
  SitePortScanPreferences,
  SiteProcNetPreferences,
  SiteTab,
  SiteTerminalPreferences,
  SiteWorkspacePreferences,
} from '@/types';

interface WorkspaceTabPanelsProps {
  site: Site;
  tab: SiteTab;
  gateActive: boolean;
  cachedMode: boolean;
  isViewportLocked: boolean;
  mountedTabs: ReadonlySet<SiteTab>;
  sitePreferences: SiteWorkspacePreferences;
  latestSnapData: SysInfoSnapshotData | null;
  onLatestSnapshotLoaded: (data: SysInfoSnapshotData | null) => void;
  canUseFm: boolean;
  terminalEnabled: boolean;
  reconnecting: boolean;
  showReconnectSpinner: boolean;
  confirmingBind: boolean;
  transfers: SiteTransfersController;
  filesResetNonce: number;
  filesSubView: FileManagerSubView;
  fileNavTarget: { path: string; nonce: number } | null;
  defaultWorkingDir: string;
  lastFileManagerPath: string;
  onLastFileManagerPathChange: (path: string) => void;
  onFileEditorDirtyChange: (dirty: boolean, activeFilePath: string) => void;
  fileRoots: string[];
  quickPaths: QuickPathBookmark[];
  terminalCwdTarget: { cwd: string; nonce: number } | null;
  defaultTerminalCwd: string;
  terminalSession: TerminalSessionState;
  onTerminalSessionChange: React.Dispatch<React.SetStateAction<TerminalSessionState>>;
  procNetPortTarget: { port: string; nonce: number } | null;
  httpRepeaterUrlTarget: { url: string; nonce: number } | null;
  databaseSqliteTarget: { path: string; nonce: number } | null;
  databaseSqlImportTarget?: { path: string; nonce: number } | null;
  dotnetExecPanel: DotNetExecPanelId;
  dotnetExecAction: string | undefined;
  javaExecPanel: JavaExecPanelId;
  javaExecAction: string | undefined;
  javaExecTarget: JavaExecBridgeTarget | null;
  javaInspectorPanel: JavaInspectorPanelId;
  javaInspectorAction: string | undefined;
  javaInspectorTarget: JavaInspectorBridgeTarget | null;
  onBackToHub: () => void;
  onGoHomeDiagnostics: () => void;
  onBackToDiagnostics: () => void;
  onOpenSettings: () => void;
  onOpenPresetSettings: () => void;
  onOpenTagSettings: () => void;
  onSiteMutated: () => Promise<void>;
  onReconnect: () => void;
  onConfirmCredential: () => void;
  onRefreshCacheSummary: () => void;
  onFilesSubViewChange: (nextView: FileManagerSubView) => void;
  onOpenPathInFiles: (remotePath: string) => void;
  onOpenTerminalAtPath: (dirPath: string) => void;
  onOpenPluginsTab: () => void;
  onInspectPortInProcNet: (port: number) => void;
  onOpenPortInHttpRepeater: (url: string) => void;
  onOpenSqliteInDatabase: (remotePath: string) => void;
  onOpenSqlInDatabase?: (remotePath: string) => void;
  onDotNetExecPanelChange: (panel: DotNetExecPanelId, action?: string) => void;
  onJavaExecPanelChange: (panel: JavaExecPanelId, action?: string) => void;
  onJavaInspectorPanelChange: (panel: JavaInspectorPanelId, action?: string) => void;
  onDecompileClassInInspector: (className: string, loaderId?: string) => void;
  onInspectObjectInInspector: (classFilter: string) => void;
  onExecuteWithLoaderInJavaExec: (loaderId: string) => void;
  onConstructCallInJavaExec: (payload: {
    source: string;
    loaderId?: string;
    method?: string;
    objectHandle?: string;
  }) => void;
  onUpdateDiagnosticsPreferences: (patch: SiteDiagnosticsPreferences) => void;
  onUpdateFilesPreferences: (patch: SiteFilesPreferences) => void;
  onUpdateTerminalPreferences: (patch: SiteTerminalPreferences) => void;
  onUpdatePortScanPreferences: (patch: SitePortScanPreferences) => void;
  onUpdateProcNetPreferences: (patch: SiteProcNetPreferences) => void;
  onUpdateHttpRepeaterPreferences: (patch: SiteHTTPRepeaterPreferences) => void;
  onUpdateDatabasePreferences: (patch: SiteDatabasePreferences) => void;
}

export const WorkspaceTabPanels: React.FC<WorkspaceTabPanelsProps> = ({
  site,
  tab,
  gateActive,
  cachedMode,
  isViewportLocked,
  mountedTabs,
  sitePreferences,
  latestSnapData,
  onLatestSnapshotLoaded,
  canUseFm,
  terminalEnabled,
  reconnecting,
  showReconnectSpinner,
  confirmingBind,
  transfers,
  filesResetNonce,
  filesSubView,
  fileNavTarget,
  defaultWorkingDir,
  lastFileManagerPath,
  onLastFileManagerPathChange,
  onFileEditorDirtyChange,
  fileRoots,
  quickPaths,
  terminalCwdTarget,
  defaultTerminalCwd,
  terminalSession,
  onTerminalSessionChange,
  procNetPortTarget,
  httpRepeaterUrlTarget,
  databaseSqliteTarget,
  databaseSqlImportTarget = null,
  dotnetExecPanel,
  dotnetExecAction,
  javaExecPanel,
  javaExecAction,
  javaExecTarget,
  javaInspectorPanel,
  javaInspectorAction,
  javaInspectorTarget,
  onBackToHub,
  onGoHomeDiagnostics,
  onBackToDiagnostics,
  onOpenSettings,
  onOpenPresetSettings,
  onOpenTagSettings,
  onSiteMutated,
  onReconnect,
  onConfirmCredential,
  onRefreshCacheSummary,
  onFilesSubViewChange,
  onOpenPathInFiles,
  onOpenTerminalAtPath,
  onOpenPluginsTab,
  onInspectPortInProcNet,
  onOpenPortInHttpRepeater,
  onOpenSqliteInDatabase,
  onOpenSqlInDatabase,
  onDotNetExecPanelChange,
  onJavaExecPanelChange,
  onJavaInspectorPanelChange,
  onDecompileClassInInspector,
  onInspectObjectInInspector,
  onExecuteWithLoaderInJavaExec,
  onConstructCallInJavaExec,
  onUpdateDiagnosticsPreferences,
  onUpdateFilesPreferences,
  onUpdateTerminalPreferences,
  onUpdatePortScanPreferences,
  onUpdateProcNetPreferences,
  onUpdateHttpRepeaterPreferences,
  onUpdateDatabasePreferences,
}) => {
  const { t } = useI18n();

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

  const diagnosticsPanelNode = useMemo(() => {
    if (!diagMounted) return null;
    return (
      <RouteErrorBoundary
        resetKey={`${site.id}:diagnostics`}
        onGoHome={onBackToHub}
        homeLabel={t('empty.back_to_hub')}
      >
        <DiagnosticsView
          key={site.id}
          site={site}
          offlineCachedMode={cachedMode}
          preferences={sitePreferences.diagnostics}
          onUpdatePreferences={onUpdateDiagnosticsPreferences}
          onRefreshSites={onSiteMutated}
          onLatestSnapshotLoaded={onLatestSnapshotLoaded}
          onOpenPathInFiles={canUseFm ? onOpenPathInFiles : undefined}
          onReconnect={cachedMode ? onReconnect : undefined}
          reconnecting={showReconnectSpinner}
        />
      </RouteErrorBoundary>
    );
  }, [
    cachedMode,
    canUseFm,
    diagMounted,
    onBackToHub,
    onLatestSnapshotLoaded,
    onOpenPathInFiles,
    onReconnect,
    onSiteMutated,
    onUpdateDiagnosticsPreferences,
    showReconnectSpinner,
    site,
    sitePreferences.diagnostics,
    t,
  ]);

  const effectiveDefaultFilesPath = useMemo(() => {
    const cwd = defaultWorkingDir.trim();
    const appRoot = latestSnapData?.filesystem?.app_root?.trim() || '';
    if (cwd && /\\system32\\inetsrv(?:\\|$)/i.test(cwd) && appRoot) {
      return appRoot;
    }
    return cwd || appRoot;
  }, [defaultWorkingDir, latestSnapData?.filesystem?.app_root]);

  const isDotNetFramework = useMemo(() => {
    if (site.runtime !== 'dotnet') return false;
    const dn = latestSnapData?.runtime?.details?.dotnet;
    if (dn?.is_core === false) return true;
    if (dn?.is_core === true) return false;
    const fw = [
      dn?.framework_description,
      latestSnapData?.runtime?.framework,
      latestSnapData?.runtime?.sapi_or_host,
      site.runtime_info?.version,
      site.runtime_info?.sapi_or_host,
    ]
      .filter(Boolean)
      .join(' ');
    return /framework/i.test(fw);
  }, [
    latestSnapData?.runtime?.details?.dotnet,
    latestSnapData?.runtime?.framework,
    latestSnapData?.runtime?.sapi_or_host,
    site.runtime,
    site.runtime_info?.sapi_or_host,
    site.runtime_info?.version,
  ]);

  const filesPanelNode = useMemo(() => {
    if (!filesMounted) return null;
    return (
      <RouteErrorBoundary
        resetKey={`${site.id}:files:${filesSubView}:${filesResetNonce}`}
        onGoHome={onGoHomeDiagnostics}
        homeLabel={t('empty.back_to_diagnostics')}
      >
        <Suspense fallback={<WorkspaceViewLoading />}>
          <FileManagerView
            key={`${site.id}:${filesResetNonce}`}
            site={site}
            offlineCachedMode={cachedMode}
            preferences={sitePreferences.files}
            onUpdatePreferences={onUpdateFilesPreferences}
            initialPathTarget={fileNavTarget}
            defaultPath={effectiveDefaultFilesPath}
            lastPath={lastFileManagerPath}
            onPathChange={onLastFileManagerPathChange}
            onEditorDirtyChange={onFileEditorDirtyChange}
            fileRoots={fileRoots}
            quickPaths={quickPaths}
            onReconnect={onReconnect}
            reconnecting={reconnecting}
            onOpenSettings={onOpenSettings}
            onBackToDiagnostics={onBackToDiagnostics}
            onConfirmCredential={onConfirmCredential}
            confirmingCredential={confirmingBind}
            transfers={transfers}
            subView={filesSubView}
            onSubViewChange={onFilesSubViewChange}
            onOpenSqliteInDatabase={onOpenSqliteInDatabase}
            onOpenSqlInDatabase={onOpenSqlInDatabase}
            onOpenTerminalAtPath={terminalEnabled ? onOpenTerminalAtPath : undefined}
          />
        </Suspense>
      </RouteErrorBoundary>
    );
  }, [
    cachedMode,
    confirmingBind,
    effectiveDefaultFilesPath,
    fileNavTarget,
    fileRoots,
    filesMounted,
    filesResetNonce,
    filesSubView,
    lastFileManagerPath,
    onBackToDiagnostics,
    onConfirmCredential,
    onFileEditorDirtyChange,
    onFilesSubViewChange,
    onGoHomeDiagnostics,
    onLastFileManagerPathChange,
    onOpenSettings,
    onOpenSqlInDatabase,
    onOpenSqliteInDatabase,
    onOpenTerminalAtPath,
    onReconnect,
    onUpdateFilesPreferences,
    quickPaths,
    reconnecting,
    site,
    sitePreferences.files,
    t,
    terminalEnabled,
    transfers,
  ]);

  const terminalPanelNode = useMemo(() => {
    if (!terminalMounted) return null;
    return (
      <RouteErrorBoundary
        resetKey={`${site.id}:terminal`}
        onGoHome={onGoHomeDiagnostics}
        homeLabel={t('empty.back_to_diagnostics')}
      >
        <TerminalView
          key={site.id}
          site={site}
          offlineCachedMode={cachedMode}
          preferences={sitePreferences.terminal}
          onUpdatePreferences={onUpdateTerminalPreferences}
          initialCwdTarget={terminalCwdTarget}
          defaultCwd={defaultTerminalCwd}
          osFamily={latestSnapData?.host?.os_family || site.host_os?.os_family}
          username={latestSnapData?.process?.user}
          runtimeCharset={latestSnapData?.runtime?.charset}
          isDotNetFramework={isDotNetFramework}
          onOpenPathInFiles={canUseFm ? onOpenPathInFiles : undefined}
          onOpenSettings={onOpenSettings}
          onBackToDiagnostics={onBackToDiagnostics}
          onReconnect={onReconnect}
          reconnecting={reconnecting}
          session={terminalSession}
          onSessionChange={onTerminalSessionChange}
        />
      </RouteErrorBoundary>
    );
  }, [
    cachedMode,
    canUseFm,
    defaultTerminalCwd,
    isDotNetFramework,
    latestSnapData?.host?.os_family,
    latestSnapData?.process?.user,
    latestSnapData?.runtime?.charset,
    onBackToDiagnostics,
    onGoHomeDiagnostics,
    onOpenPathInFiles,
    onOpenSettings,
    onReconnect,
    onTerminalSessionChange,
    onUpdateTerminalPreferences,
    reconnecting,
    site,
    sitePreferences.terminal,
    t,
    terminalCwdTarget,
    terminalMounted,
    terminalSession,
  ]);

  const portScanPanelNode = useMemo(() => {
    if (!portScanMounted) return null;
    return (
      <RouteErrorBoundary
        resetKey={`${site.id}:portscan`}
        onGoHome={onGoHomeDiagnostics}
        homeLabel={t('empty.back_to_diagnostics')}
      >
        <Suspense fallback={<WorkspaceViewLoading />}>
          <PortScanView
            key={site.id}
            site={site}
            offlineCachedMode={cachedMode}
            preferences={sitePreferences.portscan}
            onUpdatePreferences={onUpdatePortScanPreferences}
            suggestedTargets={latestSnapData?.network?.local_ips}
            onOpenSettings={onOpenSettings}
            onOpenPresetSettings={onOpenPresetSettings}
            onInspectPortInProcNet={onInspectPortInProcNet}
            onOpenPortInHttpRepeater={onOpenPortInHttpRepeater}
            onBackToDiagnostics={onBackToDiagnostics}
            onReconnect={onReconnect}
            reconnecting={reconnecting}
          />
        </Suspense>
      </RouteErrorBoundary>
    );
  }, [
    cachedMode,
    latestSnapData?.network?.local_ips,
    onBackToDiagnostics,
    onGoHomeDiagnostics,
    onInspectPortInProcNet,
    onOpenPortInHttpRepeater,
    onOpenPresetSettings,
    onOpenSettings,
    onReconnect,
    onUpdatePortScanPreferences,
    portScanMounted,
    reconnecting,
    site,
    sitePreferences.portscan,
    t,
  ]);

  const procNetPanelNode = useMemo(() => {
    if (!procNetMounted) return null;
    return (
      <RouteErrorBoundary
        resetKey={`${site.id}:procnet`}
        onGoHome={onGoHomeDiagnostics}
        homeLabel={t('empty.back_to_diagnostics')}
      >
        <Suspense fallback={<WorkspaceViewLoading />}>
          <ProcNetView
            key={site.id}
            site={site}
            offlineCachedMode={cachedMode}
            preferences={sitePreferences.procnet}
            onUpdatePreferences={onUpdateProcNetPreferences}
            initialPortFilter={procNetPortTarget}
            onOpenSettings={onOpenSettings}
            onOpenTagSettings={onOpenTagSettings}
            onBackToDiagnostics={onBackToDiagnostics}
            onReconnect={onReconnect}
            reconnecting={reconnecting}
          />
        </Suspense>
      </RouteErrorBoundary>
    );
  }, [
    cachedMode,
    onBackToDiagnostics,
    onGoHomeDiagnostics,
    onOpenSettings,
    onOpenTagSettings,
    onReconnect,
    onUpdateProcNetPreferences,
    procNetMounted,
    procNetPortTarget,
    reconnecting,
    site,
    sitePreferences.procnet,
    t,
  ]);

  const httpRepeaterPanelNode = useMemo(() => {
    if (!httpRepeaterMounted) return null;
    return (
      <RouteErrorBoundary
        resetKey={`${site.id}:http_repeater`}
        onGoHome={onGoHomeDiagnostics}
        homeLabel={t('empty.back_to_diagnostics')}
      >
        <Suspense fallback={<WorkspaceViewLoading />}>
          <HttpRepeaterView
            key={site.id}
            site={site}
            offlineCachedMode={cachedMode}
            preferences={sitePreferences.http_repeater}
            onUpdatePreferences={onUpdateHttpRepeaterPreferences}
            initialTargetUrl={httpRepeaterUrlTarget}
            onSiteMutated={onSiteMutated}
            onOpenSettings={onOpenSettings}
            onBackToDiagnostics={onBackToDiagnostics}
            onReconnect={onReconnect}
            reconnecting={reconnecting}
          />
        </Suspense>
      </RouteErrorBoundary>
    );
  }, [
    cachedMode,
    httpRepeaterMounted,
    httpRepeaterUrlTarget,
    onBackToDiagnostics,
    onGoHomeDiagnostics,
    onOpenSettings,
    onReconnect,
    onSiteMutated,
    onUpdateHttpRepeaterPreferences,
    reconnecting,
    site,
    sitePreferences.http_repeater,
    t,
  ]);

  const containerPanelNode = useMemo(() => {
    if ((site.runtime !== 'java' && site.runtime !== 'dotnet') || !containerMounted) {
      return null;
    }
    return (
      <RouteErrorBoundary
        resetKey={`${site.id}:container`}
        onGoHome={onGoHomeDiagnostics}
        homeLabel={t('empty.back_to_diagnostics')}
      >
        <Suspense fallback={<WorkspaceViewLoading />}>
          {site.runtime === 'java' ? (
            <JavaContainerView
              key={site.id}
              site={site}
              offlineCachedMode={cachedMode}
              onCacheSummaryChange={onRefreshCacheSummary}
              onOpenSettings={onOpenSettings}
              onReconnect={onReconnect}
              reconnecting={reconnecting}
              onDecompileClassInInspector={onDecompileClassInInspector}
              onInspectObjectInInspector={onInspectObjectInInspector}
            />
          ) : (
            <DotNetContainerView
              key={site.id}
              site={site}
              offlineCachedMode={cachedMode}
              onCacheSummaryChange={onRefreshCacheSummary}
              onOpenSettings={onOpenSettings}
              onReconnect={onReconnect}
              reconnecting={reconnecting}
            />
          )}
        </Suspense>
      </RouteErrorBoundary>
    );
  }, [
    cachedMode,
    containerMounted,
    onDecompileClassInInspector,
    onGoHomeDiagnostics,
    onInspectObjectInInspector,
    onOpenSettings,
    onReconnect,
    onRefreshCacheSummary,
    reconnecting,
    site,
    t,
  ]);

  const dotnetExecPanelNode = useMemo(() => {
    if (site.runtime !== 'dotnet' || !dotnetExecMounted) return null;
    return (
      <RouteErrorBoundary resetKey={`${site.id}:dotnet_exec`} onGoHome={onGoHomeDiagnostics}>
        <Suspense fallback={<WorkspaceViewLoading />}>
          <DotNetExecView
            key={site.id}
            site={site}
            offlineCachedMode={cachedMode}
            latestSnapData={latestSnapData}
            initialPanel={dotnetExecPanel}
            initialAction={dotnetExecAction}
            onPanelChange={onDotNetExecPanelChange}
            onCacheSummaryChange={onRefreshCacheSummary}
          />
        </Suspense>
      </RouteErrorBoundary>
    );
  }, [
    cachedMode,
    dotnetExecAction,
    dotnetExecMounted,
    dotnetExecPanel,
    latestSnapData,
    onDotNetExecPanelChange,
    onGoHomeDiagnostics,
    onRefreshCacheSummary,
    site,
  ]);

  const javaExecPanelNode = useMemo(() => {
    if (site.runtime !== 'java' || !javaExecMounted) return null;
    return (
      <RouteErrorBoundary
        resetKey={`${site.id}:java_exec`}
        onGoHome={onGoHomeDiagnostics}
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
            onPanelChange={onJavaExecPanelChange}
            onCacheSummaryChange={onRefreshCacheSummary}
            onOpenPluginsTab={onOpenPluginsTab}
          />
        </Suspense>
      </RouteErrorBoundary>
    );
  }, [
    cachedMode,
    javaExecAction,
    javaExecMounted,
    javaExecPanel,
    javaExecTarget,
    latestSnapData,
    onGoHomeDiagnostics,
    onJavaExecPanelChange,
    onOpenPluginsTab,
    onRefreshCacheSummary,
    site,
    t,
  ]);

  const javaInspectorPanelNode = useMemo(() => {
    if (!javaInspectorMounted) return null;
    return (
      <RouteErrorBoundary
        resetKey={`${site.id}:java_inspector`}
        onGoHome={onGoHomeDiagnostics}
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
            onPanelChange={onJavaInspectorPanelChange}
            onCacheSummaryChange={onRefreshCacheSummary}
            onNavigateToFiles={canUseFm ? onOpenPathInFiles : undefined}
            onExecuteWithLoader={onExecuteWithLoaderInJavaExec}
            onConstructCallInExec={onConstructCallInJavaExec}
          />
        </Suspense>
      </RouteErrorBoundary>
    );
  }, [
    cachedMode,
    canUseFm,
    javaInspectorAction,
    javaInspectorMounted,
    javaInspectorPanel,
    javaInspectorTarget,
    latestSnapData,
    onConstructCallInJavaExec,
    onExecuteWithLoaderInJavaExec,
    onGoHomeDiagnostics,
    onJavaInspectorPanelChange,
    onOpenPathInFiles,
    onRefreshCacheSummary,
    site,
    t,
  ]);

  const pluginsPanelNode = useMemo(() => {
    if (!pluginsMounted) return null;
    return (
      <RouteErrorBoundary
        resetKey={`${site.id}:plugins`}
        onGoHome={onGoHomeDiagnostics}
        homeLabel={t('empty.back_to_diagnostics')}
      >
        <Suspense fallback={<WorkspaceViewLoading />}>
          <PluginsView
            key={site.id}
            site={site}
            offlineCachedMode={cachedMode}
            onCacheSummaryChange={onRefreshCacheSummary}
            onOpenPathInFiles={canUseFm ? onOpenPathInFiles : undefined}
            onOpenSettings={onOpenSettings}
            onBackToDiagnostics={onBackToDiagnostics}
            onReconnect={onReconnect}
            reconnecting={reconnecting}
          />
        </Suspense>
      </RouteErrorBoundary>
    );
  }, [
    cachedMode,
    canUseFm,
    onBackToDiagnostics,
    onGoHomeDiagnostics,
    onOpenPathInFiles,
    onOpenSettings,
    onReconnect,
    onRefreshCacheSummary,
    pluginsMounted,
    reconnecting,
    site,
    t,
  ]);

  const databasePanelNode = useMemo(() => {
    if (!databaseMounted) return null;
    return (
      <RouteErrorBoundary
        resetKey={`${site.id}:database`}
        onGoHome={onGoHomeDiagnostics}
        homeLabel={t('empty.back_to_diagnostics')}
      >
        <Suspense fallback={<WorkspaceViewLoading />}>
          <DatabaseView
            key={site.id}
            site={site}
            offlineCachedMode={cachedMode}
            preferences={sitePreferences.database}
            onUpdatePreferences={onUpdateDatabasePreferences}
            latestSnapData={latestSnapData}
            sqliteTarget={databaseSqliteTarget}
            sqlImportTarget={databaseSqlImportTarget}
            transfers={transfers}
            onOpenSettings={onOpenSettings}
            onBackToDiagnostics={onBackToDiagnostics}
            onReconnect={onReconnect}
            reconnecting={reconnecting}
            onCacheSummaryChange={onRefreshCacheSummary}
          />
        </Suspense>
      </RouteErrorBoundary>
    );
  }, [
    cachedMode,
    databaseMounted,
    databaseSqlImportTarget,
    databaseSqliteTarget,
    latestSnapData,
    onBackToDiagnostics,
    onGoHomeDiagnostics,
    onOpenSettings,
    onReconnect,
    onRefreshCacheSummary,
    onUpdateDatabasePreferences,
    reconnecting,
    site,
    sitePreferences.database,
    t,
    transfers,
  ]);

  const reconPanelNode = useMemo(() => {
    if (!reconMounted) return null;
    return (
      <RouteErrorBoundary
        resetKey={`${site.id}:recon`}
        onGoHome={onGoHomeDiagnostics}
        homeLabel={t('empty.back_to_diagnostics')}
      >
        <Suspense fallback={<WorkspaceViewLoading />}>
          <ReconView
            key={site.id}
            site={site}
            offlineCachedMode={cachedMode}
            onOpenSettings={onOpenSettings}
            onBackToDiagnostics={onBackToDiagnostics}
            onReconnect={onReconnect}
            reconnecting={reconnecting}
          />
        </Suspense>
      </RouteErrorBoundary>
    );
  }, [
    cachedMode,
    onBackToDiagnostics,
    onGoHomeDiagnostics,
    onOpenSettings,
    onReconnect,
    reconMounted,
    reconnecting,
    site,
    t,
  ]);

  return (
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
  );
};
