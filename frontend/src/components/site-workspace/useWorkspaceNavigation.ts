import { useCallback, useEffect, useMemo, useRef, useState } from 'react';

import { api, isDesktopRuntime } from '@/api';
import {
  canUseFileManager,
  canUseLiveTools,
  type GateState,
  type InitialSiteRoute,
} from '@/components/site-workspace/workspaceHelpers';
import type { WorkspaceUiAction } from '@/components/site-workspace/workspaceUiReducer';
import { createInitialTerminalSession, type TerminalSessionState } from '@/components/TerminalView';
import { parseDotNetExecQueryParams } from '@/lib/dotnet/dotnetExecHelpers';
import { useI18n } from '@/lib/i18n';
import { parseJavaExecQueryParams } from '@/lib/java/javaExecHelpers';
import { parseJavaInspectorQueryParams } from '@/lib/java/javaInspectorHelpers';
import { buildSiteWindowUrl } from '@/lib/windowSync';
import type {
  DotNetExecPanelId,
  FileManagerSubView,
  JavaExecBridgeTarget,
  JavaExecPanelId,
  JavaInspectorBridgeTarget,
  JavaInspectorPanelId,
  Site,
  SiteTab,
} from '@/types';

interface UseWorkspaceNavigationOptions {
  siteId: string;
  initialRouteFromUrl: React.RefObject<InitialSiteRoute | null>;
  gateStateRef: React.RefObject<GateState>;
  siteRef: React.RefObject<Site | null>;
  dispatchUi: React.Dispatch<WorkspaceUiAction>;
}

export function useWorkspaceNavigation({
  siteId,
  initialRouteFromUrl,
  gateStateRef,
  siteRef,
  dispatchUi,
}: UseWorkspaceNavigationOptions) {
  const { t } = useI18n();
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
  const userSwitchedTabRef = useRef(false);
  const fileEditorDirtyRef = useRef<{ dirty: boolean; path: string }>({ dirty: false, path: '' });
  const [fileEditorDirtyState, setFileEditorDirtyState] = useState<{
    dirty: boolean;
    path: string;
  }>({ dirty: false, path: '' });
  const desktopCloseGuardActiveRef = useRef(false);

  // Cross-view bridge state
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
  const [databaseSqlImportTarget, setDatabaseSqlImportTarget] = useState<{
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

  const mountedTabs = useMemo(() => {
    if (visitedTabs.has(tab)) return visitedTabs;
    const next = new Set(visitedTabs);
    next.add(tab);
    return next;
  }, [tab, visitedTabs]);

  const markTabVisited = useCallback((nextTab: SiteTab) => {
    setVisitedTabs((prev) => {
      if (prev.has(nextTab)) return prev;
      const next = new Set(prev);
      next.add(nextTab);
      return next;
    });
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

  const handleFileEditorDirtyChange = useCallback((dirty: boolean, activeFilePath: string) => {
    fileEditorDirtyRef.current = { dirty, path: activeFilePath };
    setFileEditorDirtyState((prev) =>
      prev.dirty === dirty && prev.path === activeFilePath ? prev : { dirty, path: activeFilePath }
    );
  }, []);

  useEffect(() => {
    if (!isDesktopRuntime()) return;
    if (fileEditorDirtyState.dirty) {
      desktopCloseGuardActiveRef.current = true;
      void api
        .setSiteWindowCloseGuard(siteId, {
          dirty: true,
          title: t('fm.discard_title'),
          detail: t('fm.discard_desc', { path: fileEditorDirtyState.path }),
          keep_label: t('fm.keep_editing'),
          discard_label: t('fm.discard_changes'),
        })
        .catch(() => {});
      return;
    }
    if (desktopCloseGuardActiveRef.current) {
      desktopCloseGuardActiveRef.current = false;
      void api.setSiteWindowCloseGuard(siteId, { dirty: false }).catch(() => {});
    }
  }, [fileEditorDirtyState.dirty, fileEditorDirtyState.path, siteId, t]);

  useEffect(() => {
    return () => {
      if (!isDesktopRuntime() || !desktopCloseGuardActiveRef.current) return;
      desktopCloseGuardActiveRef.current = false;
      void api.setSiteWindowCloseGuard(siteId, { dirty: false }).catch(() => {});
    };
  }, [siteId]);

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
      replaceSiteHistory(next, resolvedFilesView, gateStateRef.current === 'cached');
    },
    [gateStateRef, replaceSiteHistory]
  );

  const replacePanelHistory = useCallback(
    (targetTab: 'dotnet_exec' | 'java_exec' | 'java_inspector', panel: string, action?: string) => {
      try {
        window.history.replaceState(
          null,
          '',
          buildSiteWindowUrl(
            siteId,
            targetTab,
            'browser',
            gateStateRef.current === 'cached' ? 'cached' : undefined,
            { panel, action }
          )
        );
      } catch {
        // ignore history API errors
      }
    },
    [gateStateRef, siteId]
  );

  const handleDotNetExecPanelChange = useCallback(
    (panel: DotNetExecPanelId, action?: string) => {
      dotnetExecPanelRef.current = panel;
      dotnetExecActionRef.current = action;
      setDotNetExecPanel(panel);
      setDotNetExecAction(action);
      replacePanelHistory('dotnet_exec', panel, action);
    },
    [replacePanelHistory]
  );

  const handleJavaExecPanelChange = useCallback(
    (panel: JavaExecPanelId, action?: string) => {
      javaExecPanelRef.current = panel;
      javaExecActionRef.current = action;
      setJavaExecPanel(panel);
      setJavaExecAction(action);
      replacePanelHistory('java_exec', panel, action);
    },
    [replacePanelHistory]
  );

  const handleJavaInspectorPanelChange = useCallback(
    (panel: JavaInspectorPanelId, action?: string) => {
      javaInspectorPanelRef.current = panel;
      javaInspectorActionRef.current = action;
      setJavaInspectorPanel(panel);
      setJavaInspectorAction(action);
      replacePanelHistory('java_inspector', panel, action);
    },
    [replacePanelHistory]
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
        dispatchUi({
          type: 'SET_PENDING_TAB_SWITCH',
          next: { kind: 'tab', tab: next, filesView: nextFilesView },
        });
        return;
      }
      commitSwitchTab(next, fromUser, nextFilesView);
    },
    [commitSwitchTab, dispatchUi]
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
    [gateStateRef, siteId]
  );

  const openTransfersView = useCallback(() => {
    if (tabRef.current === 'files') {
      handleFilesSubViewChange('transfers');
      return;
    }
    switchTab('files', true, 'transfers');
  }, [handleFilesSubViewChange, switchTab]);

  const handleOpenPathInFiles = useCallback(
    (remotePath: string) => {
      if (!canUseFileManager(siteRef.current, gateStateRef.current === 'cached')) return;
      setFileNavTarget({ path: remotePath, nonce: Date.now() });
      switchTab('files', true, 'browser');
    },
    [gateStateRef, siteRef, switchTab]
  );

  const handleOpenTerminalAtPath = useCallback(
    (dirPath: string) => {
      const trimmed = dirPath.trim();
      const currentSite = siteRef.current;
      if (
        !trimmed ||
        !canUseLiveTools(currentSite, gateStateRef.current === 'cached') ||
        currentSite?.runtime === 'asp'
      ) {
        return;
      }
      setTerminalCwdTarget({ cwd: trimmed, nonce: Date.now() });
      switchTab('terminal', true);
    },
    [gateStateRef, siteRef, switchTab]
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

  const handleOpenSqlInDatabase = useCallback(
    (remotePath: string) => {
      setDatabaseSqlImportTarget((prev) => ({
        path: remotePath,
        nonce: (prev?.nonce ?? 0) + 1,
      }));
      switchTab('database', true);
    },
    [switchTab]
  );

  const resetNavigationForSiteChange = useCallback((siteChanged: boolean) => {
    setLastFileManagerPath('');
    setTerminalCwdTarget(null);
    setDatabaseSqliteTarget(null);
    setDatabaseSqlImportTarget(null);
    setJavaInspectorTarget(null);
    setJavaExecTarget(null);
    if (siteChanged) {
      setFilesSubView('browser');
      setVisitedTabs(new Set([tabRef.current]));
      setFilesResetNonce(0);
    }
    setTerminalSession(createInitialTerminalSession());
    fileEditorDirtyRef.current = { dirty: false, path: '' };
    setFileEditorDirtyState({ dirty: false, path: '' });
  }, []);

  return {
    tab,
    setTab,
    tabRef,
    mountedTabs,
    markTabVisited,
    filesResetNonce,
    setFilesResetNonce,
    filesSubView,
    setFilesSubView,
    filesSubViewRef,
    userSwitchedTabRef,
    fileEditorDirtyRef,
    dotnetExecPanel,
    dotnetExecAction,
    javaExecPanel,
    javaExecAction,
    javaInspectorPanel,
    javaInspectorAction,
    fileNavTarget,
    terminalCwdTarget,
    procNetPortTarget,
    httpRepeaterUrlTarget,
    databaseSqliteTarget,
    databaseSqlImportTarget,
    javaInspectorTarget,
    javaExecTarget,
    lastFileManagerPath,
    setLastFileManagerPath,
    terminalSession,
    setTerminalSession,
    replaceSiteHistory,
    handleFileEditorDirtyChange,
    handleBeforeUpdateRestart,
    commitSwitchTab,
    switchTab,
    handleFilesSubViewChange,
    openTransfersView,
    handleDotNetExecPanelChange,
    handleJavaExecPanelChange,
    handleJavaInspectorPanelChange,
    handleDecompileClassInInspector,
    handleInspectObjectInInspector,
    handleExecuteWithLoaderInJavaExec,
    handleConstructCallInJavaExec,
    handleOpenPathInFiles,
    handleOpenTerminalAtPath,
    handleOpenPluginsTab,
    handleInspectPortInProcNet,
    handleOpenPortInHttpRepeater,
    handleOpenSqliteInDatabase,
    handleOpenSqlInDatabase,
    resetNavigationForSiteChange,
  };
}
