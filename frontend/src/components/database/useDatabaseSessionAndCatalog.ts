import { useCallback, useEffect, useMemo, useRef, useState } from 'react';

import { ApiError, api, classifyError, formatErrorHint, type AppError } from '@/api';
import {
  closeSessionSilently,
  openDatabaseSessionWithCatalog,
} from '@/components/database/databaseSessionHelpers';
import { useDatabaseCatalog } from '@/components/database/useDatabaseCatalog';
import { useDatabaseSessionActions } from '@/components/database/useDatabaseSessionActions';
import { pushToast } from '@/components/ui/toast';
import { useI18n } from '@/lib/i18n';
import type {
  DatabaseCapabilities,
  DatabaseConnection,
  DatabaseExportJob,
  DatabaseHistoryEntry,
  DatabaseSavedQuery,
  DatabaseServerInfo,
  DatabaseSession,
  ProcNetResponse,
  SiteDatabasePreferences,
} from '@/types';

const RECONNECTABLE_DB_ERROR_CODES = new Set([
  'connection_lost',
  'connect_failed',
  'session_not_found',
  'session_expired',
  'worker_affinity_lost',
  'transaction_state_error',
]);

interface UseDatabaseSessionAndCatalogOptions {
  siteId: string;
  offlineCachedMode: boolean;
  preferences?: SiteDatabasePreferences;
  mountedRef: React.RefObject<boolean>;
  onUpdatePreferences?: (patch: SiteDatabasePreferences) => void;
  onCacheSummaryChange?: () => void;
  onExportJobsLoaded: (jobs: DatabaseExportJob[]) => void;
  onAuthOrDriverError: (err: unknown) => void;
  onClearSelectionAndExport: () => void;
}

export function useDatabaseSessionAndCatalog({
  siteId,
  offlineCachedMode,
  preferences,
  mountedRef,
  onUpdatePreferences,
  onCacheSummaryChange,
  onExportJobsLoaded,
  onAuthOrDriverError,
  onClearSelectionAndExport,
}: UseDatabaseSessionAndCatalogOptions) {
  const { locale } = useI18n();

  const [initialLoading, setInitialLoading] = useState(true);
  const [loadError, setLoadError] = useState<AppError | null>(null);
  const [connections, setConnections] = useState<DatabaseConnection[]>([]);
  const [activeConnId, setActiveConnId] = useState<string | null>(
    preferences?.active_connection_id ?? null
  );
  const [connecting, setConnecting] = useState(false);
  const [connectionError, setConnectionError] = useState<AppError | null>(null);
  const [sessionEntry, setSessionEntry] = useState<{
    connId: string;
    session: DatabaseSession;
  } | null>(null);
  const [serverEntry, setServerEntry] = useState<{
    connId: string;
    server: DatabaseServerInfo | null;
  } | null>(null);
  const [capabilitiesEntry, setCapabilitiesEntry] = useState<{
    connId: string;
    capabilities: DatabaseCapabilities | null;
  } | null>(null);

  const [savedQueries, setSavedQueries] = useState<DatabaseSavedQuery[]>([]);
  const [history, setHistory] = useState<DatabaseHistoryEntry[]>([]);
  const [latestProcNet, setLatestProcNet] = useState<ProcNetResponse | null>(null);

  const initialLoadAbortRef = useRef<AbortController | null>(null);
  const initialLoadSeqRef = useRef(0);
  const connSwitchAbortRef = useRef<AbortController | null>(null);
  const connSwitchSeqRef = useRef(0);
  const activeSessionRef = useRef<{ connId: string; sessionId: string; mode?: string } | null>(
    null
  );

  const activeConnection = useMemo(
    () => connections.find((c) => c.id === activeConnId) ?? null,
    [activeConnId, connections]
  );

  const session =
    sessionEntry && activeConnId && sessionEntry.connId === activeConnId
      ? sessionEntry.session
      : null;
  const server =
    serverEntry && activeConnId && serverEntry.connId === activeConnId ? serverEntry.server : null;
  const capabilities =
    capabilitiesEntry && activeConnId && capabilitiesEntry.connId === activeConnId
      ? capabilitiesEntry.capabilities
      : null;

  const isSessionPending = Boolean(
    !offlineCachedMode && activeConnection && (connecting || (!session && !connectionError))
  );

  const activeConnIdRef = useRef(activeConnId);
  activeConnIdRef.current = activeConnId;
  const localeRef = useRef(locale);
  localeRef.current = locale;
  const preferredConnIdRef = useRef(preferences?.active_connection_id);
  preferredConnIdRef.current = preferences?.active_connection_id;

  const handleChildConnectionError = useCallback((err: unknown) => {
    if (err instanceof ApiError && RECONNECTABLE_DB_ERROR_CODES.has(err.code)) {
      setConnectionError(classifyError(err, localeRef.current));
    }
  }, []);

  const catalog = useDatabaseCatalog({
    siteId,
    offlineCachedMode,
    preferences,
    onUpdatePreferences,
    onAuthOrDriverError,
    onChildConnectionError: handleChildConnectionError,
  });

  const {
    setDatabases,
    setActiveDatabase,
    setActiveSchema,
    activeDatabase,
    getSavedConnectionContext,
    persistConnectionContext,
    resetCatalogState,
    abortCatalogRequest,
    loadObjectsForContext,
  } = catalog;

  const updateSessionEntry = useCallback((connId: string, nextSession: DatabaseSession) => {
    setSessionEntry({ connId, session: nextSession });
    if (nextSession.session_id) {
      activeSessionRef.current = {
        connId,
        sessionId: nextSession.session_id,
        mode: nextSession.mode,
      };
    }
  }, []);

  const clearConnectionError = useCallback(() => {
    setConnectionError(null);
  }, []);

  const {
    txBusy,
    inspection,
    setInspection,
    inspectingDrivers,
    handleTransactionOp,
    handleInspectDrivers,
  } = useDatabaseSessionActions({
    siteId,
    offlineCachedMode,
    activeConnection,
    session,
    mountedRef,
    activeConnIdRef,
    connSwitchSeqRef,
    activeSessionRef,
    onSessionEntryUpdate: updateSessionEntry,
    onClearConnectionError: clearConnectionError,
    onChildConnectionError: handleChildConnectionError,
  });

  const closeActiveSessionIfStateful = useCallback(() => {
    const prev = activeSessionRef.current;
    activeSessionRef.current = null;
    if (prev) {
      closeSessionSilently(siteId, prev.connId, prev.sessionId, prev.mode);
    }
  }, [siteId]);

  const resetCatalogAndSelectConnection = useCallback(
    (connId: string) => {
      setInspection(null);
      resetCatalogState();
      setConnectionError(null);
      const savedCtx = getSavedConnectionContext(connId);
      setActiveConnId(connId);
      onUpdatePreferences?.({
        active_connection_id: connId,
        selected_database: savedCtx?.database ?? '',
        selected_schema: savedCtx?.schema ?? '',
      });
    },
    [getSavedConnectionContext, onUpdatePreferences, resetCatalogState, setInspection]
  );

  const loadInitialData = useCallback(async () => {
    initialLoadAbortRef.current?.abort();
    const ctrl = new AbortController();
    initialLoadAbortRef.current = ctrl;
    const seq = ++initialLoadSeqRef.current;

    setInitialLoading(true);
    setLoadError(null);
    try {
      const [connRes, savedRes, histRes, expRes, procRes] = await Promise.all([
        api.listDatabaseConnections(siteId, ctrl.signal),
        api.listDatabaseSavedQueries(siteId, undefined, ctrl.signal).catch(() => ({ queries: [] })),
        api.listDatabaseHistory(siteId, { limit: 100 }, ctrl.signal).catch(() => ({ entries: [] })),
        api.listDatabaseExports(siteId, ctrl.signal).catch(() => ({ jobs: [] })),
        api.listSiteProcNetHistory(siteId, 1, ctrl.signal).catch(() => ({ entries: [] })),
      ]);
      if (!mountedRef.current || ctrl.signal.aborted || seq !== initialLoadSeqRef.current) return;
      const conns = connRes.connections ?? [];
      setConnections(conns);
      setSavedQueries(savedRes.queries ?? []);
      setHistory(histRes.entries ?? []);
      onExportJobsLoaded(expRes.jobs ?? []);
      if (procRes.entries?.[0]?.response) {
        setLatestProcNet(procRes.entries[0].response);
      }
      const preferredId = preferredConnIdRef.current;
      const resolvedConnId =
        preferredId && conns.some((c) => c.id === preferredId)
          ? preferredId
          : (conns[0]?.id ?? null);
      setActiveConnId(resolvedConnId);
    } catch (err) {
      if (!mountedRef.current || ctrl.signal.aborted || seq !== initialLoadSeqRef.current) return;
      setLoadError(classifyError(err, localeRef.current));
    } finally {
      if (mountedRef.current && seq === initialLoadSeqRef.current) {
        setInitialLoading(false);
      }
    }
  }, [mountedRef, onExportJobsLoaded, siteId]);

  const abortAllRequests = useCallback(() => {
    initialLoadAbortRef.current?.abort();
    connSwitchAbortRef.current?.abort();
    abortCatalogRequest();
    closeActiveSessionIfStateful();
  }, [abortCatalogRequest, closeActiveSessionIfStateful]);

  const refreshHistoryAndCache = useCallback(async () => {
    try {
      const histRes = await api.listDatabaseHistory(siteId, { limit: 100 });
      if (!mountedRef.current) return;
      setHistory(histRes.entries ?? []);
      onCacheSummaryChange?.();
    } catch {
      // non-blocking history refresh
    }
  }, [mountedRef, onCacheSummaryChange, siteId]);

  const openConnectionSession = useCallback(
    async (
      conn: DatabaseConnection,
      overrideDb?: string,
      opts?: { refreshCatalog?: boolean; preserveDatabases?: boolean }
    ) => {
      connSwitchAbortRef.current?.abort();
      abortCatalogRequest();
      closeActiveSessionIfStateful();
      const ctrl = new AbortController();
      connSwitchAbortRef.current = ctrl;
      const seq = ++connSwitchSeqRef.current;

      setSessionEntry(null);
      setServerEntry(null);
      setCapabilitiesEntry(null);
      setConnectionError(null);
      resetCatalogState({ preserveDatabases: opts?.preserveDatabases, db: overrideDb });

      if (offlineCachedMode) return;

      const savedCtx = getSavedConnectionContext(conn.id);
      setConnecting(true);
      try {
        const opened = await openDatabaseSessionWithCatalog({
          siteId,
          conn,
          overrideDb,
          savedCtx,
          refreshCatalog: opts?.refreshCatalog,
          signal: ctrl.signal,
          isStale: () => ctrl.signal.aborted || seq !== connSwitchSeqRef.current,
          onSessionOpened: (activeSess, activeServer, activeCaps) => {
            updateSessionEntry(conn.id, activeSess);
            setServerEntry({ connId: conn.id, server: activeServer });
            setCapabilitiesEntry({ connId: conn.id, capabilities: activeCaps });
          },
        });
        if (!opened) return;

        if (opened.databases.length > 0 || !opts?.preserveDatabases) {
          setDatabases(opened.databases);
        }

        const preferredSchemaForConn =
          conn.engine === 'sqlite' || overrideDb !== undefined
            ? ''
            : savedCtx?.schema || conn.schema || '';
        setActiveDatabase(opened.targetDb);
        setActiveSchema(preferredSchemaForConn);

        await loadObjectsForContext(
          conn,
          opened.session.session_id,
          opened.targetDb,
          preferredSchemaForConn,
          {
            refresh: opts?.refreshCatalog,
            isStateful: opened.session.mode === 'stateful',
            flavor: opened.server?.flavor,
            persistContext: true,
          }
        );
      } catch (err) {
        if (ctrl.signal.aborted || seq !== connSwitchSeqRef.current) return;
        setConnectionError(classifyError(err, localeRef.current));
        pushToast(formatErrorHint(err), 'error', 4800);
        onAuthOrDriverError(err);
      } finally {
        if (seq === connSwitchSeqRef.current) {
          setConnecting(false);
        }
      }
    },
    [
      abortCatalogRequest,
      closeActiveSessionIfStateful,
      getSavedConnectionContext,
      loadObjectsForContext,
      offlineCachedMode,
      onAuthOrDriverError,
      resetCatalogState,
      setActiveDatabase,
      setActiveSchema,
      setDatabases,
      siteId,
      updateSessionEntry,
    ]
  );

  useEffect(() => {
    if (!activeConnection) {
      connSwitchAbortRef.current?.abort();
      connSwitchSeqRef.current += 1;
      abortCatalogRequest();
      closeActiveSessionIfStateful();
      setConnecting(false);
      setInspection(null);
      setSessionEntry(null);
      setServerEntry(null);
      setCapabilitiesEntry(null);
      setConnectionError(null);
      resetCatalogState();
      return;
    }
    void openConnectionSession(activeConnection);
  }, [
    abortCatalogRequest,
    activeConnection,
    closeActiveSessionIfStateful,
    openConnectionSession,
    resetCatalogState,
    setInspection,
  ]);

  const handleSelectDatabase = useCallback(
    (db: string) => {
      setActiveDatabase(db);
      setActiveSchema('');
      onClearSelectionAndExport();
      if (!activeConnection) return;
      persistConnectionContext(activeConnection.id, { database: db, schema: '' });
      if (session?.mode === 'stateful' || connecting) {
        void openConnectionSession(activeConnection, db, { preserveDatabases: true });
      } else {
        void loadObjectsForContext(activeConnection, session?.session_id, db, '', {
          isStateful: false,
          flavor: server?.flavor,
          persistContext: true,
        });
      }
    },
    [
      activeConnection,
      connecting,
      loadObjectsForContext,
      onClearSelectionAndExport,
      openConnectionSession,
      persistConnectionContext,
      server?.flavor,
      session?.mode,
      session?.session_id,
      setActiveDatabase,
      setActiveSchema,
    ]
  );

  const handleSelectSchema = useCallback(
    (sc: string) => {
      setActiveSchema(sc);
      if (activeConnection) {
        persistConnectionContext(activeConnection.id, { database: activeDatabase, schema: sc });
        void loadObjectsForContext(activeConnection, session?.session_id, activeDatabase, sc, {
          isStateful: session?.mode === 'stateful',
          flavor: server?.flavor,
          persistContext: true,
        });
      }
    },
    [
      activeConnection,
      activeDatabase,
      loadObjectsForContext,
      persistConnectionContext,
      server?.flavor,
      session?.mode,
      session?.session_id,
      setActiveSchema,
    ]
  );

  const handleReconnectDatabase = useCallback(() => {
    if (!activeConnection || offlineCachedMode) return;
    void openConnectionSession(activeConnection, activeDatabase || undefined, {
      refreshCatalog: true,
    });
  }, [activeConnection, activeDatabase, offlineCachedMode, openConnectionSession]);

  const handleSessionUpdated = useCallback(
    (connId: string, nextSession: DatabaseSession) => {
      if (!connId || connId !== activeConnIdRef.current) return;
      updateSessionEntry(connId, nextSession);
      if (nextSession.transaction !== 'failed') {
        setConnectionError(null);
      }
    },
    [updateSessionEntry]
  );

  return {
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
    databases: catalog.databases,
    schemas: catalog.schemas,
    activeDatabase: catalog.activeDatabase,
    activeSchema: catalog.activeSchema,
    objects: catalog.objects,
    loadingCatalog: catalog.loadingCatalog,
    catalogError: catalog.catalogError,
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
  };
}
