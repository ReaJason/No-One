import React, { useCallback, useEffect, useMemo, useReducer, useRef, useState } from 'react';
import { CodeIcon } from '@hugeicons/core-free-icons';

import { ApiError, api, formatErrorHint } from '@/api';
import { DatabaseContextBar } from '@/components/database/DatabaseContextBar';
import { DatabaseEmptyConnections } from '@/components/database/DatabaseEmptyConnections';
import { DatabaseExportPopover } from '@/components/database/DatabaseExportPopover';
import { DatabaseInspectorPane } from '@/components/database/DatabaseInspectorPane';
import { DatabaseQueryTab } from '@/components/database/DatabaseQueryTab';
import { DatabaseSidebar } from '@/components/database/DatabaseSidebar';
import { DatabaseTableTab } from '@/components/database/DatabaseTableTab';
import { DatabaseTabStrip } from '@/components/database/DatabaseTabStrip';
import { DatabaseWorkspaceDialogs } from '@/components/database/DatabaseWorkspaceDialogs';
import {
  createInitialDatabaseUiState,
  databaseUiReducer,
} from '@/components/database/databaseUiReducer';
import {
  discoverTargetDbEndpoints,
  isInMemorySqliteConnection,
  type DiscoveredDbEndpoint,
} from '@/components/database/dbUtils';
import { useDatabaseExports } from '@/components/database/useDatabaseExports';
import { useDatabaseSessionAndCatalog } from '@/components/database/useDatabaseSessionAndCatalog';
import { EMPTY_STAGED_MUTATIONS, useDatabaseTabs } from '@/components/database/useDatabaseTabs';
import { formatBytes, type SysInfoSnapshotData } from '@/components/diagnostics/formatters';
import { EmptyState } from '@/components/empty/EmptyState';
import { FailedState } from '@/components/empty/FailedState';
import { Skeleton } from '@/components/ui/skeleton';
import { Spinner } from '@/components/ui/spinner';
import { pushToast } from '@/components/ui/toast';
import type { SiteTransfersController } from '@/hooks/useSiteTransfers';
import { useTabActiveRef } from '@/hooks/useTabActive';
import { useI18n } from '@/lib/i18n';
import { isEditableKeyboardTarget } from '@/lib/keyboard';
import type { DatabaseConnection, Site, SiteDatabasePreferences } from '@/types';

const MAX_REMOTE_SQL_IMPORT_BYTES = 4 * 1024 * 1024;
const REMOTE_SQL_READ_CHUNK_BYTES = 512 * 1024;

interface Props {
  site: Site;
  offlineCachedMode?: boolean;
  preferences?: SiteDatabasePreferences;
  onUpdatePreferences?: (patch: SiteDatabasePreferences) => void;
  latestSnapData?: SysInfoSnapshotData | null;
  sqliteTarget?: { path: string; nonce: number } | null;
  sqlImportTarget?: { path: string; nonce: number } | null;
  transfers?: SiteTransfersController;
  onOpenSettings?: () => void;
  onBackToDiagnostics?: () => void;
  onReconnect?: () => void;
  reconnecting?: boolean;
  onCacheSummaryChange?: () => void;
}

export const DatabaseView: React.FC<Props> = ({
  site,
  offlineCachedMode = false,
  preferences,
  onUpdatePreferences,
  latestSnapData = null,
  sqliteTarget = null,
  sqlImportTarget = null,
  transfers,
  onOpenSettings,
  onBackToDiagnostics,
  onReconnect,
  reconnecting = false,
  onCacheSummaryChange,
}) => {
  const { t } = useI18n();
  const isTabActiveRef = useTabActiveRef('database');
  const mountedRef = useRef(true);
  const dragCleanupRef = useRef<(() => void) | null>(null);
  const clearSelectionRef = useRef<() => void>(() => {});

  const [ui, dispatchUi] = useReducer(databaseUiReducer, preferences, createInitialDatabaseUiState);
  const [editorFontSize] = useState(preferences?.editor_font_size ?? 13);
  const [pageSize] = useState(preferences?.default_page_size ?? 200);

  const uiRef = useRef(ui);
  uiRef.current = ui;

  const {
    exportJobs,
    setExportJobs,
    exportFormat,
    activeExportCount,
    refreshExportJobs,
    resetExportPollDelay,
    handleExportStarted,
  } = useDatabaseExports({
    siteId: site.id,
    offlineCachedMode,
    defaultFormat: preferences?.export_format ?? 'csv',
    isTabActiveRef,
    mountedRef,
    onUpdatePreferences,
    onCacheSummaryChange,
  });

  const handleAuthOrDriverError = useCallback((err: unknown) => {
    if (err instanceof ApiError && /driver_|provider_|cli_|auth_|tls_/i.test(err.code || '')) {
      dispatchUi({ type: 'OPEN_DIAGNOSTICS' });
    }
  }, []);

  const handleClearSelectionAndExport = useCallback(() => {
    clearSelectionRef.current();
  }, []);

  const {
    initialLoading,
    loadError,
    connections,
    setConnections,
    activeConnId,
    setActiveConnId,
    activeConnection,
    connecting,
    connectionError,
    session,
    server,
    capabilities,
    isSessionPending,
    databases,
    schemas,
    activeDatabase,
    activeSchema,
    objects,
    loadingCatalog,
    catalogError,
    savedQueries,
    setSavedQueries,
    history,
    setHistory,
    latestProcNet,
    txBusy,
    inspection,
    inspectingDrivers,
    activeSessionRef,
    getSavedConnectionContext,
    closeActiveSessionIfStateful,
    resetCatalogAndSelectConnection,
    loadInitialData,
    abortAllRequests,
    refreshHistoryAndCache,
    handleChildConnectionError,
    loadObjectsForContext,
    handleSelectDatabase,
    handleSelectSchema,
    handleReconnectDatabase,
    handleSessionUpdated,
    handleTransactionOp,
    handleInspectDrivers,
  } = useDatabaseSessionAndCatalog({
    siteId: site.id,
    offlineCachedMode,
    preferences,
    mountedRef,
    onUpdatePreferences,
    onCacheSummaryChange,
    onExportJobsLoaded: setExportJobs,
    onAuthOrDriverError: handleAuthOrDriverError,
    onClearSelectionAndExport: handleClearSelectionAndExport,
  });

  const handleOpenInspector = useCallback(() => {
    dispatchUi({ type: 'SET_INSPECTOR_OPEN', open: true });
  }, []);

  const handleClearExportContext = useCallback(() => {
    dispatchUi({ type: 'SET_EXPORT_CONTEXT', context: null });
  }, []);

  const handleRequestPendingCloseTab = useCallback((tabId: string) => {
    dispatchUi({ type: 'SET_PENDING_CLOSE_TAB', tabId });
  }, []);

  const {
    tabs,
    activeTabId,
    activeTab,
    activeTabConnection,
    stagedByTab,
    failedMutationIdByTab,
    tableEditableByTab,
    dirtyTabIds,
    selectedCell,
    pendingInspectorEdit,
    cancelDeferredInspectorOpen,
    clearSelectionState,
    handleSelectGridCell,
    syncSelectedGridCell,
    alignActiveTabForConnection,
    handleActivateTab,
    handleOpenObjectTab,
    handleOpenNewQueryTab,
    commitCloseTab,
    handleRequestCloseTab,
    handleCloseCleanTabs,
    pinTab,
    updateTableSubView,
    updateQuerySql,
    updateQueryTitle,
    updateStagedMutations,
    updateFailedMutationId,
    updateTableEditable,
    handleEditInspectorField,
    cleanupTabsForDeletedConnection,
  } = useDatabaseTabs({
    connections,
    activeConnId,
    activeConnection,
    activeDatabase,
    activeSchema,
    inspectorOpen: ui.inspectorOpen,
    onOpenInspector: handleOpenInspector,
    onClearExportContext: handleClearExportContext,
    onRequestPendingCloseTab: handleRequestPendingCloseTab,
    onSwitchConnection: resetCatalogAndSelectConnection,
  });

  clearSelectionRef.current = clearSelectionState;
  const connectionsRef = useRef(connections);
  connectionsRef.current = connections;
  const openNewQueryTabRef = useRef(handleOpenNewQueryTab);
  openNewQueryTabRef.current = handleOpenNewQueryTab;
  const translateRef = useRef(t);
  translateRef.current = t;

  useEffect(() => {
    mountedRef.current = true;
    void loadInitialData();
    return () => {
      mountedRef.current = false;
      dragCleanupRef.current?.();
      abortAllRequests();
    };
  }, [abortAllRequests, loadInitialData]);

  const discoveredEndpoints = useMemo<DiscoveredDbEndpoint[]>(
    () => discoverTargetDbEndpoints(latestSnapData, latestProcNet),
    [latestProcNet, latestSnapData]
  );

  // Cross-tool integration: FileManagerView -> open .sqlite / .db in Database Workbench
  const lastSqliteNonceRef = useRef(0);
  useEffect(() => {
    if (initialLoading || !sqliteTarget || sqliteTarget.nonce === lastSqliteNonceRef.current) {
      return;
    }
    lastSqliteNonceRef.current = sqliteTarget.nonce;
    const baseName = sqliteTarget.path.split(/[\\/]/).pop() || 'sqlite.db';
    const existing = connections.find(
      (c) =>
        c.engine === 'sqlite' && (c.path === sqliteTarget.path || c.database === sqliteTarget.path)
    );
    if (existing) {
      clearSelectionState();
      alignActiveTabForConnection(existing.id);
      resetCatalogAndSelectConnection(existing.id);
      return;
    }
    dispatchUi({
      type: 'OPEN_CONN_DIALOG',
      editing: null,
      initialDraft: {
        name: `sqlite-${baseName.replace(/\.[^.]+$/, '')}`,
        engine: 'sqlite',
        path: sqliteTarget.path,
        database: sqliteTarget.path,
      },
    });
  }, [
    alignActiveTabForConnection,
    clearSelectionState,
    connections,
    initialLoading,
    resetCatalogAndSelectConnection,
    sqliteTarget,
  ]);

  // Cross-tool integration: FileManagerView -> open remote .sql / .ddl in a new Query tab
  const lastSqlImportNonceRef = useRef(0);
  const sqlImportSeqRef = useRef(0);
  useEffect(() => {
    if (
      initialLoading ||
      !sqlImportTarget ||
      sqlImportTarget.nonce === lastSqlImportNonceRef.current
    ) {
      return;
    }
    lastSqlImportNonceRef.current = sqlImportTarget.nonce;
    const seq = ++sqlImportSeqRef.current;
    const remotePath = sqlImportTarget.path;
    const baseName = remotePath.split(/[\\/]/).pop() || 'script.sql';

    void (async () => {
      try {
        let offset = 0;
        let totalBytes = 0;
        const chunks: string[] = [];
        let eof = false;

        while (!eof) {
          const remaining = MAX_REMOTE_SQL_IMPORT_BYTES - totalBytes;
          if (remaining <= 0) {
            pushToast(translateRef.current('db.import_sql_too_large'), 'error', 4500);
            return;
          }
          const res = await api.fileRead(site.id, {
            path: remotePath,
            mode: 'bytes',
            offset,
            limit: Math.min(REMOTE_SQL_READ_CHUNK_BYTES, remaining),
          });
          if (!mountedRef.current || seq !== sqlImportSeqRef.current) return;
          if (res.file_size > MAX_REMOTE_SQL_IMPORT_BYTES) {
            pushToast(translateRef.current('db.import_sql_too_large'), 'error', 4500);
            return;
          }
          if (res.is_binary && res.content_text === undefined) {
            pushToast(
              translateRef.current('db.import_sql_failed', { error: baseName }),
              'error',
              4500
            );
            return;
          }
          chunks.push(res.content_text ?? '');
          totalBytes += res.bytes_read;
          eof = res.eof || res.bytes_read === 0 || res.next_offset <= offset;
          offset = res.next_offset;
          if (!eof && totalBytes >= MAX_REMOTE_SQL_IMPORT_BYTES) {
            pushToast(translateRef.current('db.import_sql_too_large'), 'error', 4500);
            return;
          }
        }

        openNewQueryTabRef.current(chunks.join(''), baseName);
        pushToast(
          translateRef.current('db.import_sql_loaded', {
            name: baseName,
            size: formatBytes(totalBytes),
          }),
          'success'
        );
      } catch (err) {
        if (!mountedRef.current || seq !== sqlImportSeqRef.current) return;
        pushToast(
          translateRef.current('db.import_sql_failed', { error: formatErrorHint(err) }),
          'error',
          4500
        );
      }
    })();
  }, [initialLoading, site.id, sqlImportTarget]);

  const handleSelectConnection = useCallback(
    (connId: string) => {
      if (connId === activeConnId) return;
      clearSelectionState();
      alignActiveTabForConnection(connId);
      resetCatalogAndSelectConnection(connId);
    },
    [
      activeConnId,
      alignActiveTabForConnection,
      clearSelectionState,
      resetCatalogAndSelectConnection,
    ]
  );

  const handleExportPopoverOpenChange = useCallback(
    (open: boolean) => {
      dispatchUi({ type: 'SET_EXPORT_POPOVER_OPEN', open });
      if (open) {
        resetExportPollDelay();
        void refreshExportJobs();
      }
    },
    [refreshExportJobs, resetExportPollDelay]
  );

  const handleConnectionSaved = useCallback(
    (saved: DatabaseConnection) => {
      setConnections((prev) => {
        const exists = prev.some((c) => c.id === saved.id);
        return exists ? prev.map((c) => (c.id === saved.id ? saved : c)) : [saved, ...prev];
      });
      if (saved.id !== activeConnId) {
        clearSelectionState();
        alignActiveTabForConnection(saved.id);
        resetCatalogAndSelectConnection(saved.id);
        return;
      }
      const savedCtx = getSavedConnectionContext(saved.id);
      setActiveConnId(saved.id);
      onUpdatePreferences?.({
        active_connection_id: saved.id,
        selected_database: savedCtx?.database ?? '',
        selected_schema: savedCtx?.schema ?? '',
      });
    },
    [
      activeConnId,
      alignActiveTabForConnection,
      clearSelectionState,
      getSavedConnectionContext,
      onUpdatePreferences,
      resetCatalogAndSelectConnection,
      setActiveConnId,
      setConnections,
    ]
  );

  const handleConnectionDeleted = useCallback(
    (deletedId: string) => {
      if (activeSessionRef.current?.connId === deletedId) {
        closeActiveSessionIfStateful();
      }
      const next = connectionsRef.current.filter((c) => c.id !== deletedId);
      const isEmpty = next.length === 0;
      setConnections(next);
      if (activeConnId === deletedId) {
        const nextConnId = next[0]?.id ?? null;
        setActiveConnId(nextConnId);
        if (isEmpty) {
          onUpdatePreferences?.({
            active_connection_id: '',
            selected_database: '',
            selected_schema: '',
          });
        } else if (nextConnId) {
          const savedCtx = getSavedConnectionContext(nextConnId);
          onUpdatePreferences?.({
            active_connection_id: nextConnId,
            selected_database: savedCtx?.database ?? '',
            selected_schema: savedCtx?.schema ?? '',
          });
        }
      } else if (isEmpty) {
        onUpdatePreferences?.({
          active_connection_id: '',
          selected_database: '',
          selected_schema: '',
        });
      }
      if (isEmpty) {
        clearSelectionState();
        dispatchUi({ type: 'SET_INSPECTOR_OPEN', open: false });
      }
      cleanupTabsForDeletedConnection(deletedId, isEmpty);
    },
    [
      activeConnId,
      activeSessionRef,
      cleanupTabsForDeletedConnection,
      clearSelectionState,
      closeActiveSessionIfStateful,
      getSavedConnectionContext,
      onUpdatePreferences,
      setActiveConnId,
      setConnections,
    ]
  );

  // Workbench keyboard shortcuts: Cmd+P (Quick Jump), Cmd+B (Sidebar), Cmd+. (Inspector)
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (!isTabActiveRef.current || e.isComposing || e.defaultPrevented) return;
      if (isEditableKeyboardTarget(e.target)) return;
      const mod = e.metaKey || e.ctrlKey;
      if (!mod || e.altKey || e.shiftKey) return;
      const k = e.key.toLowerCase();
      if (k === 'p') {
        e.preventDefault();
        dispatchUi({ type: 'TOGGLE_QUICK_JUMP' });
      } else if (k === 'b') {
        e.preventDefault();
        const next = !uiRef.current.sidebarOpen;
        dispatchUi({ type: 'SET_SIDEBAR_OPEN', open: next });
        onUpdatePreferences?.({ sidebar_open: next });
      } else if (e.key === '.') {
        e.preventDefault();
        const next = !uiRef.current.inspectorOpen;
        dispatchUi({ type: 'SET_INSPECTOR_OPEN', open: next });
        onUpdatePreferences?.({ inspector_open: next });
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [isTabActiveRef, onUpdatePreferences]);

  // Pointer drag resizing for left sidebar & right inspector with full pointercancel/blur/unmount cleanup
  const startSidebarResize = useCallback(
    (e: React.PointerEvent<HTMLDivElement>) => {
      e.preventDefault();
      dragCleanupRef.current?.();
      const startX = e.clientX;
      const startW = ui.sidebarWidth;
      let latest = startW;
      let finished = false;
      const onMove = (ev: PointerEvent) => {
        latest = Math.max(180, Math.min(420, startW + (ev.clientX - startX)));
        dispatchUi({ type: 'SET_SIDEBAR_WIDTH', width: latest });
      };
      const cleanup = () => {
        if (finished) return;
        finished = true;
        window.removeEventListener('pointermove', onMove);
        window.removeEventListener('pointerup', cleanup);
        window.removeEventListener('pointercancel', cleanup);
        window.removeEventListener('blur', cleanup);
        if (dragCleanupRef.current === cleanup) {
          dragCleanupRef.current = null;
        }
        onUpdatePreferences?.({ sidebar_width: latest });
      };
      dragCleanupRef.current = cleanup;
      window.addEventListener('pointermove', onMove);
      window.addEventListener('pointerup', cleanup);
      window.addEventListener('pointercancel', cleanup);
      window.addEventListener('blur', cleanup);
    },
    [onUpdatePreferences, ui.sidebarWidth]
  );

  const startInspectorResize = useCallback(
    (e: React.PointerEvent<HTMLDivElement>) => {
      e.preventDefault();
      dragCleanupRef.current?.();
      const startX = e.clientX;
      const startW = ui.inspectorWidth;
      let latest = startW;
      let finished = false;
      const onMove = (ev: PointerEvent) => {
        latest = Math.max(240, Math.min(520, startW - (ev.clientX - startX)));
        dispatchUi({ type: 'SET_INSPECTOR_WIDTH', width: latest });
      };
      const cleanup = () => {
        if (finished) return;
        finished = true;
        window.removeEventListener('pointermove', onMove);
        window.removeEventListener('pointerup', cleanup);
        window.removeEventListener('pointercancel', cleanup);
        window.removeEventListener('blur', cleanup);
        if (dragCleanupRef.current === cleanup) {
          dragCleanupRef.current = null;
        }
        onUpdatePreferences?.({ inspector_width: latest });
      };
      dragCleanupRef.current = cleanup;
      window.addEventListener('pointermove', onMove);
      window.addEventListener('pointerup', cleanup);
      window.addEventListener('pointercancel', cleanup);
      window.addEventListener('blur', cleanup);
    },
    [onUpdatePreferences, ui.inspectorWidth]
  );

  if (site.archived_at && !offlineCachedMode) {
    return (
      <EmptyState
        size="page"
        data-testid="db-archived-empty"
        icon={{ name: 'lock', tone: 'neutral' }}
        title={t('empty.locked_archived', { tool: t('nav.database') })}
        description={t('empty.locked_archived_desc')}
        actions={
          onOpenSettings && onBackToDiagnostics
            ? [
                {
                  label: t('empty.open_site_settings'),
                  onClick: onOpenSettings,
                  variant: 'primary',
                },
                {
                  label: t('empty.back_to_diagnostics'),
                  onClick: onBackToDiagnostics,
                  variant: 'ghost',
                },
              ]
            : undefined
        }
      />
    );
  }

  if (initialLoading) {
    return (
      <div
        role="status"
        aria-busy="true"
        className="flex flex-1 flex-col gap-3 p-3"
        data-testid="db-loading"
      >
        <div className="flex items-center gap-2 text-xs text-muted-foreground">
          <Spinner className="size-4" />
          <span>{t('db.loading_workspace')}</span>
        </div>
        <Skeleton className="h-9 w-full rounded-md" />
        <div className="flex flex-1 gap-3">
          <Skeleton className="h-full w-60 rounded-md" />
          <Skeleton className="h-full flex-1 rounded-md" />
        </div>
      </div>
    );
  }

  if (loadError) {
    return (
      <FailedState
        size="page"
        data-testid="db-load-error"
        error={loadError}
        title={t('db.load_failed_title')}
        onRetry={() => void loadInitialData()}
        retrying={initialLoading}
      />
    );
  }

  return (
    <div
      data-testid="database-view"
      className="flex min-h-0 flex-1 flex-col overflow-hidden rounded-lg border border-border bg-background"
    >
      <DatabaseContextBar
        connections={connections}
        activeConnection={activeConnection}
        session={session}
        capabilities={capabilities}
        connecting={connecting}
        disconnected={Boolean(
          !offlineCachedMode && activeConnection && !connecting && (!session || connectionError)
        )}
        offlineCachedMode={offlineCachedMode}
        databases={databases}
        schemas={schemas}
        activeDatabase={activeDatabase}
        activeSchema={activeSchema}
        sidebarOpen={ui.sidebarOpen}
        inspectorOpen={ui.inspectorOpen}
        activeExportCount={activeExportCount}
        txBusy={txBusy}
        exportPopoverOpen={ui.exportPopoverOpen}
        onExportPopoverOpenChange={handleExportPopoverOpenChange}
        exportPopoverContent={
          <DatabaseExportPopover
            siteId={site.id}
            jobs={exportJobs}
            defaultFormat={exportFormat}
            requestContext={
              ui.exportContext
                ? {
                    ...ui.exportContext,
                    sessionId:
                      ui.exportContext.connectionId === activeConnId
                        ? session?.session_id
                        : ui.exportContext.sessionId,
                  }
                : activeConnection
                  ? {
                      connectionId: activeConnection.id,
                      sessionId:
                        activeConnection.id === activeConnId ? session?.session_id : undefined,
                      isInMemorySqlite: isInMemorySqliteConnection(activeConnection),
                      database:
                        activeTab && activeTab.connectionId === activeConnection.id
                          ? activeTab.database || activeDatabase || undefined
                          : activeDatabase || undefined,
                      schema:
                        activeTab && activeTab.connectionId === activeConnection.id
                          ? activeTab.schema || activeSchema || undefined
                          : activeSchema || undefined,
                      table:
                        activeTab?.kind === 'table' &&
                        activeTab.connectionId === activeConnection.id
                          ? activeTab.table
                          : undefined,
                      sourceSql:
                        activeTab?.kind === 'query' &&
                        activeTab.connectionId === activeConnection.id
                          ? activeTab.sql
                          : undefined,
                    }
                  : null
            }
            offlineCachedMode={offlineCachedMode}
            onExportStarted={handleExportStarted}
            onRefreshJobs={() => void refreshExportJobs()}
          />
        }
        onSelectConnection={handleSelectConnection}
        onCreateConnection={() =>
          dispatchUi({ type: 'OPEN_CONN_DIALOG', editing: null, initialDraft: null })
        }
        onEditConnection={(conn) =>
          dispatchUi({ type: 'OPEN_CONN_DIALOG', editing: conn, initialDraft: null })
        }
        onSelectDatabase={handleSelectDatabase}
        onSelectSchema={handleSelectSchema}
        onRefreshCatalog={() => {
          if (activeConnection) {
            if (!session || connectionError) {
              handleReconnectDatabase();
              return;
            }
            void loadObjectsForContext(
              activeConnection,
              session?.session_id,
              activeDatabase,
              activeSchema,
              { refresh: true, isStateful: session?.mode === 'stateful' }
            );
          }
        }}
        onReconnectDatabase={handleReconnectDatabase}
        onToggleSidebar={() => {
          const next = !ui.sidebarOpen;
          dispatchUi({ type: 'SET_SIDEBAR_OPEN', open: next });
          onUpdatePreferences?.({ sidebar_open: next });
        }}
        onToggleInspector={() => {
          cancelDeferredInspectorOpen();
          const next = !ui.inspectorOpen;
          dispatchUi({ type: 'SET_INSPECTOR_OPEN', open: next });
          onUpdatePreferences?.({ inspector_open: next });
        }}
        onOpenQuickJump={() => dispatchUi({ type: 'SET_QUICK_JUMP_OPEN', open: true })}
        onOpenSiteInspector={() => dispatchUi({ type: 'SET_SITE_INSPECTOR_OPEN', open: true })}
        onOpenDiagnostics={() => {
          dispatchUi({ type: 'OPEN_DIAGNOSTICS' });
          void handleInspectDrivers();
        }}
        onTransactionOp={(op) => void handleTransactionOp(op)}
      />

      <div className="flex min-h-0 flex-1 overflow-hidden">
        {connections.length === 0 && tabs.length === 0 ? (
          <DatabaseEmptyConnections
            offlineCachedMode={offlineCachedMode}
            reconnecting={reconnecting}
            discoveredEndpoints={discoveredEndpoints}
            onReconnect={onReconnect}
            onCreateConnection={() =>
              dispatchUi({ type: 'OPEN_CONN_DIALOG', editing: null, initialDraft: null })
            }
            onOpenSiteInspector={() => dispatchUi({ type: 'SET_SITE_INSPECTOR_OPEN', open: true })}
            onSelectDiscoveredEndpoint={(draft) =>
              dispatchUi({ type: 'OPEN_CONN_DIALOG', editing: null, initialDraft: draft })
            }
          />
        ) : (
          <>
            {ui.sidebarOpen && (
              <>
                <DatabaseSidebar
                  width={ui.sidebarWidth}
                  loadingCatalog={activeConnection ? loadingCatalog || connecting : false}
                  catalogError={activeConnection ? catalogError : null}
                  connectionError={
                    activeConnection && connectionError && !session ? connectionError : null
                  }
                  objects={objects}
                  savedQueries={savedQueries}
                  history={history}
                  activeObjectName={activeTab?.kind === 'table' ? activeTab.table : undefined}
                  offlineCachedMode={offlineCachedMode}
                  onRetryCatalog={() => {
                    if (!activeConnection) return;
                    const errCode = catalogError?.code || connectionError?.code || '';
                    if (
                      !session ||
                      errCode === 'session_not_found' ||
                      errCode === 'session_expired' ||
                      errCode === 'connection_lost' ||
                      errCode === 'worker_affinity_lost'
                    ) {
                      handleReconnectDatabase();
                      return;
                    }
                    void loadObjectsForContext(
                      activeConnection,
                      session?.session_id,
                      activeDatabase,
                      activeSchema,
                      {
                        refresh: true,
                        isStateful: session?.mode === 'stateful',
                        flavor: server?.flavor,
                      }
                    );
                  }}
                  onOpenObject={handleOpenObjectTab}
                  onNewQuery={() => handleOpenNewQueryTab('')}
                  onOpenSavedQuery={(q) => handleOpenNewQueryTab(q.sql_text, q.name, q.id)}
                  onDeleteSavedQuery={async (queryId) => {
                    try {
                      await api.deleteDatabaseSavedQuery(site.id, queryId);
                      setSavedQueries((prev) => prev.filter((q) => q.id !== queryId));
                      onCacheSummaryChange?.();
                    } catch (err) {
                      pushToast(formatErrorHint(err), 'error');
                    }
                  }}
                  onOpenHistoryEntry={(entry) =>
                    handleOpenNewQueryTab(
                      entry.sql_text,
                      t('db.history_replay_title'),
                      undefined,
                      entry
                    )
                  }
                  onDeleteHistoryEntry={async (entryId) => {
                    try {
                      await api.deleteDatabaseHistoryEntry(site.id, entryId);
                      setHistory((prev) => prev.filter((h) => h.id !== entryId));
                      onCacheSummaryChange?.();
                    } catch (err) {
                      pushToast(formatErrorHint(err), 'error');
                    }
                  }}
                  onClearHistory={() => dispatchUi({ type: 'SET_CLEAR_HISTORY_OPEN', open: true })}
                />
                <div
                  role="separator"
                  aria-orientation="vertical"
                  aria-label={t('db.resize_sidebar')}
                  onPointerDown={startSidebarResize}
                  className="w-1 shrink-0 cursor-col-resize bg-transparent transition-colors hover:bg-primary/40"
                />
              </>
            )}

            {/* Center Multi-Tab Main Canvas */}
            <div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
              <DatabaseTabStrip
                tabs={tabs}
                activeTabId={activeTabId}
                dirtyTabIds={dirtyTabIds}
                connectionError={activeConnection ? connectionError : null}
                session={session}
                activeConnection={activeConnection}
                connecting={connecting}
                offlineCachedMode={offlineCachedMode}
                onActivateTab={handleActivateTab}
                onPinTab={pinTab}
                onRequestCloseTab={handleRequestCloseTab}
                onNewQueryTab={() => handleOpenNewQueryTab('')}
                onCloseCleanTabs={handleCloseCleanTabs}
                onReconnectDatabase={handleReconnectDatabase}
                onEditConnection={(conn) =>
                  dispatchUi({ type: 'OPEN_CONN_DIALOG', editing: conn, initialDraft: null })
                }
              />

              {/* Active Tab Body */}
              <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
                {!activeTab ? (
                  <div className="flex flex-1 items-center justify-center p-6">
                    <EmptyState
                      size="page"
                      data-testid="db-canvas-empty"
                      icon={{ name: 'snapshot', tone: 'neutral' }}
                      title={t('db.canvas_empty_title')}
                      description={t('db.canvas_empty_desc')}
                      actions={[
                        {
                          label: t('db.new_query_tab'),
                          onClick: () => handleOpenNewQueryTab(''),
                          variant: 'primary',
                          icon: CodeIcon,
                          testId: 'db-canvas-new-query-btn',
                        },
                      ]}
                    />
                  </div>
                ) : activeTab.kind === 'table' && activeTabConnection ? (
                  <DatabaseTableTab
                    key={`${activeTab.id}:${activeTabConnection.id}`}
                    tabId={activeTab.id}
                    tabConnectionId={activeTab.connectionId}
                    siteId={site.id}
                    connection={activeTabConnection}
                    sessionId={
                      activeTabConnection.id === activeConnId ? session?.session_id : undefined
                    }
                    connecting={activeTabConnection.id === activeConnId ? isSessionPending : true}
                    capabilities={activeTabConnection.id === activeConnId ? capabilities : null}
                    database={activeTab.database}
                    schema={activeTab.schema}
                    table={activeTab.table}
                    objectType={activeTab.objectType}
                    subView={activeTab.subView}
                    pageSize={pageSize}
                    offlineCachedMode={offlineCachedMode}
                    stagedMutations={stagedByTab[activeTab.id] ?? EMPTY_STAGED_MUTATIONS}
                    failedMutationId={failedMutationIdByTab[activeTab.id] ?? null}
                    onChangeStagedMutations={(updater) =>
                      updateStagedMutations(activeTab.id, updater)
                    }
                    onChangeFailedMutationId={(id) => updateFailedMutationId(activeTab.id, id)}
                    onEditabilityChange={(canEdit) => updateTableEditable(activeTab.id, canEdit)}
                    onChangeSubView={(subView) => updateTableSubView(activeTab.id, subView)}
                    onPinTab={() => pinTab(activeTab.id)}
                    onOpenSqlInQueryTab={(sqlText) => handleOpenNewQueryTab(sqlText)}
                    onRequestExport={(sourceSql, table) => {
                      dispatchUi({
                        type: 'REQUEST_EXPORT',
                        context: {
                          connectionId: activeTabConnection.id,
                          sessionId:
                            activeTabConnection.id === activeConnId
                              ? session?.session_id
                              : undefined,
                          isInMemorySqlite: isInMemorySqliteConnection(activeTabConnection),
                          database: activeTab.database,
                          schema: activeTab.schema,
                          table,
                          sourceSql,
                        },
                      });
                      resetExportPollDelay();
                      void refreshExportJobs();
                    }}
                    onSelectCell={handleSelectGridCell}
                    onSyncSelectedCell={syncSelectedGridCell}
                    onCellDoubleClick={cancelDeferredInspectorOpen}
                    onAuthOrDriverError={handleAuthOrDriverError}
                    onConnectionError={handleChildConnectionError}
                    onReconnectDatabase={handleReconnectDatabase}
                    pendingInspectorEdit={pendingInspectorEdit}
                  />
                ) : activeTab.kind === 'query' ? (
                  <DatabaseQueryTab
                    key={`${activeTab.id}:${activeTabConnection?.id ?? 'none'}`}
                    tabId={activeTab.id}
                    tabConnectionId={activeTab.connectionId}
                    siteId={site.id}
                    connection={activeTabConnection}
                    session={
                      activeTabConnection && activeTabConnection.id === activeConnId
                        ? session
                        : null
                    }
                    capabilities={
                      activeTabConnection && activeTabConnection.id === activeConnId
                        ? capabilities
                        : null
                    }
                    database={activeTab.database || activeDatabase || undefined}
                    schema={activeTab.schema || activeSchema || undefined}
                    sql={activeTab.sql}
                    splitRatio={ui.querySplitRatio}
                    fontSize={editorFontSize}
                    defaultPageSize={pageSize}
                    offlineCachedMode={offlineCachedMode}
                    initialHistoryEntry={activeTab.initialHistoryEntry}
                    onChangeSql={(nextSql) => updateQuerySql(activeTab.id, nextSql)}
                    onImportedFileName={(fileName) => updateQueryTitle(activeTab.id, fileName)}
                    onChangeSplitRatio={(ratio) => {
                      dispatchUi({ type: 'SET_QUERY_SPLIT_RATIO', ratio });
                      const pct = Math.min(80, Math.max(20, Math.round(ratio * 100)));
                      onUpdatePreferences?.({ query_split_ratio: pct });
                    }}
                    onSaveQuery={async (qName, qSql) => {
                      const res = await api.createDatabaseSavedQuery(site.id, {
                        connection_id: activeTabConnection?.id ?? activeConnection?.id ?? null,
                        name: qName,
                        sql_text: qSql,
                      });
                      setSavedQueries((prev) => [res.query, ...prev]);
                      pushToast(t('db.toast_query_saved', { name: res.query.name }), 'success');
                      onCacheSummaryChange?.();
                    }}
                    onRequestExport={(sourceSql) => {
                      if (!activeTabConnection) return;
                      dispatchUi({
                        type: 'REQUEST_EXPORT',
                        context: {
                          connectionId: activeTabConnection.id,
                          sessionId:
                            activeTabConnection.id === activeConnId
                              ? session?.session_id
                              : undefined,
                          isInMemorySqlite: isInMemorySqliteConnection(activeTabConnection),
                          database: activeTab.database || activeDatabase || undefined,
                          schema: activeTab.schema || activeSchema || undefined,
                          sourceSql,
                        },
                      });
                      resetExportPollDelay();
                      void refreshExportJobs();
                    }}
                    onSelectCell={handleSelectGridCell}
                    onCellDoubleClick={cancelDeferredInspectorOpen}
                    onQueryExecuted={() => void refreshHistoryAndCache()}
                    onSessionUpdated={(nextSess) => {
                      if (activeTabConnection) {
                        handleSessionUpdated(activeTabConnection.id, nextSess);
                      }
                    }}
                    onAuthOrDriverError={handleAuthOrDriverError}
                    onConnectionError={handleChildConnectionError}
                    onReconnectDatabase={handleReconnectDatabase}
                  />
                ) : null}
              </div>
            </div>
          </>
        )}

        {ui.inspectorOpen && (
          <>
            <div
              role="separator"
              aria-orientation="vertical"
              aria-label={t('db.resize_inspector')}
              onPointerDown={startInspectorResize}
              className="w-1 shrink-0 cursor-col-resize bg-transparent transition-colors hover:bg-primary/40"
            />
            <DatabaseInspectorPane
              width={ui.inspectorWidth}
              site={site}
              activeTab={ui.inspectorTab}
              connection={activeConnection}
              server={server}
              capabilities={capabilities}
              inspection={inspection}
              inspectingDrivers={inspectingDrivers}
              selectedCell={selectedCell}
              editable={
                activeTab?.kind === 'table' &&
                selectedCell?.tabId === activeTab.id &&
                tableEditableByTab[activeTab.id] === true
              }
              offlineCachedMode={offlineCachedMode}
              transfers={transfers}
              onChangeTab={(tab) => dispatchUi({ type: 'SET_INSPECTOR_TAB', tab })}
              onEditField={
                selectedCell &&
                activeTab?.kind === 'table' &&
                selectedCell.tabId === activeTab.id &&
                tableEditableByTab[activeTab.id]
                  ? (colName, nextValue) =>
                      handleEditInspectorField(activeTab.id, selectedCell, colName, nextValue)
                  : undefined
              }
              onInspectDrivers={() => void handleInspectDrivers()}
              onDriverJarUploaded={async (remotePath) => {
                if (!activeConnection) {
                  await handleInspectDrivers(null, [remotePath]);
                  return;
                }
                const existingLibs = activeConnection.java?.driver_libs ?? [];
                const nextLibs = existingLibs.includes(remotePath)
                  ? existingLibs
                  : [...existingLibs, remotePath];
                try {
                  const updated = await api.updateDatabaseConnection(site.id, activeConnection.id, {
                    ...activeConnection,
                    java: {
                      ...activeConnection.java,
                      driver_libs: nextLibs,
                    },
                  });
                  setConnections((prev) =>
                    prev.map((c) => (c.id === updated.connection.id ? updated.connection : c))
                  );
                  await handleInspectDrivers(updated.connection);
                } catch (err) {
                  pushToast(formatErrorHint(err), 'error');
                }
              }}
            />
          </>
        )}
      </div>

      <DatabaseWorkspaceDialogs
        site={site}
        offlineCachedMode={offlineCachedMode}
        transfers={transfers}
        connections={connections}
        activeConnId={activeConnId}
        objects={objects}
        savedQueries={savedQueries}
        discoveredEndpoints={discoveredEndpoints}
        driverInspection={inspection}
        connDialogOpen={ui.connDialogOpen}
        editingConn={ui.editingConn}
        connInitialDraft={ui.connInitialDraft}
        siteInspectorOpen={ui.siteInspectorOpen}
        quickJumpOpen={ui.quickJumpOpen}
        pendingCloseTabId={ui.pendingCloseTabId}
        clearHistoryOpen={ui.clearHistoryOpen}
        onConnDialogOpenChange={(open) => dispatchUi({ type: 'SET_CONN_DIALOG_OPEN', open })}
        onSiteInspectorOpenChange={(open) => dispatchUi({ type: 'SET_SITE_INSPECTOR_OPEN', open })}
        onQuickJumpOpenChange={(open) => dispatchUi({ type: 'SET_QUICK_JUMP_OPEN', open })}
        onClearPendingCloseTab={() => dispatchUi({ type: 'SET_PENDING_CLOSE_TAB', tabId: null })}
        onClearHistoryOpenChange={(open) => dispatchUi({ type: 'SET_CLEAR_HISTORY_OPEN', open })}
        onOpenSiteInspector={() => dispatchUi({ type: 'SET_SITE_INSPECTOR_OPEN', open: true })}
        onConnectionSaved={handleConnectionSaved}
        onConnectionDeleted={handleConnectionDeleted}
        onSiteInspectorConnectionCreated={(saved, selectAndConnect) => {
          setConnections((prev) => {
            const exists = prev.some((c) => c.id === saved.id);
            return exists ? prev.map((c) => (c.id === saved.id ? saved : c)) : [saved, ...prev];
          });
          if (selectAndConnect) {
            handleSelectConnection(saved.id);
          }
        }}
        onSelectConnection={handleSelectConnection}
        onEditCandidate={(draft) =>
          dispatchUi({ type: 'OPEN_CONN_DIALOG', editing: null, initialDraft: draft })
        }
        onCreateManualConnection={() =>
          dispatchUi({ type: 'OPEN_CONN_DIALOG', editing: null, initialDraft: null })
        }
        onOpenObject={(obj) => handleOpenObjectTab(obj, true)}
        onOpenSavedQuery={(q) => handleOpenNewQueryTab(q.sql_text, q.name, q.id)}
        onNewQuery={() => handleOpenNewQueryTab('')}
        onConfirmDiscardTab={commitCloseTab}
        onHistoryCleared={() => {
          setHistory([]);
          onCacheSummaryChange?.();
        }}
      />
    </div>
  );
};
