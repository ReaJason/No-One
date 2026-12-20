import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Add01Icon,
  Cancel01Icon,
  CodeIcon,
  FlashIcon,
  RefreshIcon,
  Table01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { ApiError, api, classifyError, formatErrorHint, type AppError } from '@/api';
import { DatabaseConnectionDialog } from '@/components/database/DatabaseConnectionDialog';
import { DatabaseContextBar } from '@/components/database/DatabaseContextBar';
import type { SelectedGridCell } from '@/components/database/DatabaseDataGrid';
import {
  DatabaseExportPopover,
  type ExportRequestContext,
} from '@/components/database/DatabaseExportPopover';
import {
  DatabaseInspectorPane,
  type DatabaseInspectorTab,
} from '@/components/database/DatabaseInspectorPane';
import { DatabaseQueryTab } from '@/components/database/DatabaseQueryTab';
import { DatabaseQuickJumpDialog } from '@/components/database/DatabaseQuickJumpDialog';
import { DatabaseSidebar } from '@/components/database/DatabaseSidebar';
import { DatabaseTableTab } from '@/components/database/DatabaseTableTab';
import {
  discoverTargetDbEndpoints,
  getEngineMeta,
  type DiscoveredDbEndpoint,
} from '@/components/database/dbUtils';
import type { SysInfoSnapshotData } from '@/components/diagnostics/formatters';
import { EmptyState } from '@/components/empty/EmptyState';
import { FailedState } from '@/components/empty/FailedState';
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
import { Skeleton } from '@/components/ui/skeleton';
import { pushToast } from '@/components/ui/toast';
import type { SiteTransfersController } from '@/hooks/useSiteTransfers';
import { useOnTabActiveChange, useTabActiveRef } from '@/hooks/useTabActive';
import { useI18n } from '@/lib/i18n';
import type {
  DatabaseCapabilities,
  DatabaseCatalogItem,
  DatabaseCellValue,
  DatabaseConnection,
  DatabaseConnectionInput,
  DatabaseExportFormat,
  DatabaseExportJob,
  DatabaseHistoryEntry,
  DatabaseInspectionResult,
  DatabaseSavedQuery,
  DatabaseServerInfo,
  DatabaseSession,
  DatabaseWorkspaceTab,
  ProcNetResponse,
  Site,
  SiteDatabasePreferences,
} from '@/types';

interface Props {
  site: Site;
  offlineCachedMode?: boolean;
  preferences?: SiteDatabasePreferences;
  onUpdatePreferences?: (patch: SiteDatabasePreferences) => void;
  latestSnapData?: SysInfoSnapshotData | null;
  sqliteTarget?: { path: string; nonce: number } | null;
  transfers?: SiteTransfersController;
  onOpenSettings?: () => void;
  onBackToDiagnostics?: () => void;
  onReconnect?: () => void;
  reconnecting?: boolean;
  onCacheSummaryChange?: () => void;
}

const DEFAULT_SIDEBAR_WIDTH = 248;
const DEFAULT_INSPECTOR_WIDTH = 320;
const EXPORT_POLL_INITIAL_MS = 1000;
const EXPORT_POLL_MAX_MS = 5000;

export const DatabaseView: React.FC<Props> = ({
  site,
  offlineCachedMode = false,
  preferences,
  onUpdatePreferences,
  latestSnapData = null,
  sqliteTarget = null,
  transfers,
  onOpenSettings,
  onBackToDiagnostics,
  onReconnect,
  reconnecting = false,
  onCacheSummaryChange,
}) => {
  const { t, locale } = useI18n();
  const isTabActiveRef = useTabActiveRef('database');

  const [initialLoading, setInitialLoading] = useState(true);
  const [loadError, setLoadError] = useState<AppError | null>(null);
  const [connections, setConnections] = useState<DatabaseConnection[]>([]);
  const [activeConnId, setActiveConnId] = useState<string | null>(
    preferences?.active_connection_id ?? null
  );
  const [connecting, setConnecting] = useState(false);
  const [session, setSession] = useState<DatabaseSession | null>(null);
  const [server, setServer] = useState<DatabaseServerInfo | null>(null);
  const [capabilities, setCapabilities] = useState<DatabaseCapabilities | null>(null);

  const [databases, setDatabases] = useState<string[]>([]);
  const [schemas, setSchemas] = useState<string[]>([]);
  const [activeDatabase, setActiveDatabase] = useState(preferences?.selected_database ?? '');
  const [activeSchema, setActiveSchema] = useState(preferences?.selected_schema ?? '');
  const [objects, setObjects] = useState<DatabaseCatalogItem[]>([]);
  const [loadingCatalog, setLoadingCatalog] = useState(false);

  const [savedQueries, setSavedQueries] = useState<DatabaseSavedQuery[]>([]);
  const [history, setHistory] = useState<DatabaseHistoryEntry[]>([]);
  const [exportJobs, setExportJobs] = useState<DatabaseExportJob[]>([]);
  const [latestProcNet, setLatestProcNet] = useState<ProcNetResponse | null>(null);

  const [sidebarOpen, setSidebarOpen] = useState(preferences?.sidebar_open ?? true);
  const [sidebarWidth, setSidebarWidth] = useState(
    preferences?.sidebar_width ?? DEFAULT_SIDEBAR_WIDTH
  );
  const [inspectorOpen, setInspectorOpen] = useState(preferences?.inspector_open ?? false);
  const [inspectorWidth, setInspectorWidth] = useState(
    preferences?.inspector_width ?? DEFAULT_INSPECTOR_WIDTH
  );
  const [inspectorTab, setInspectorTab] = useState<DatabaseInspectorTab>('record');
  const [querySplitRatio, setQuerySplitRatio] = useState(() => {
    const raw = preferences?.query_split_ratio;
    if (typeof raw !== 'number' || Number.isNaN(raw)) return 0.42;
    return raw > 1 ? Math.min(0.8, Math.max(0.2, raw / 100)) : Math.min(0.8, Math.max(0.2, raw));
  });
  const [editorFontSize] = useState(preferences?.editor_font_size ?? 13);
  const [pageSize] = useState(preferences?.default_page_size ?? 200);
  const [exportFormat, setExportFormat] = useState<DatabaseExportFormat>(
    preferences?.export_format ?? 'csv'
  );

  const [tabs, setTabs] = useState<DatabaseWorkspaceTab[]>([]);
  const [activeTabId, setActiveTabId] = useState<string | null>(null);
  const [dirtyTabIds, setDirtyTabIds] = useState<Set<string>>(() => new Set());
  const [pendingCloseTabId, setPendingCloseTabId] = useState<string | null>(null);
  const [selectedCell, setSelectedCell] = useState<SelectedGridCell | null>(null);
  const [pendingInspectorEdit, setPendingInspectorEdit] = useState<{
    nonce: number;
    rowIndex: number;
    mutationId?: string;
    colName: string;
    value: DatabaseCellValue;
  } | null>(null);

  const [connDialogOpen, setConnDialogOpen] = useState(false);
  const [editingConn, setEditingConn] = useState<DatabaseConnection | null>(null);
  const [connInitialDraft, setConnInitialDraft] = useState<Partial<DatabaseConnectionInput> | null>(
    null
  );
  const [quickJumpOpen, setQuickJumpOpen] = useState(false);
  const [exportPopoverOpen, setExportPopoverOpen] = useState(false);
  const [exportContext, setExportContext] = useState<ExportRequestContext | null>(null);
  const [clearHistoryOpen, setClearHistoryOpen] = useState(false);

  const [txBusy, setTxBusy] = useState(false);
  const [inspection, setInspection] = useState<DatabaseInspectionResult | null>(null);
  const [inspectingDrivers, setInspectingDrivers] = useState(false);

  // Race-condition protection refs for connection / catalog switches
  const connSwitchAbortRef = useRef<AbortController | null>(null);
  const connSwitchSeqRef = useRef(0);
  const catalogAbortRef = useRef<AbortController | null>(null);
  const catalogSeqRef = useRef(0);
  const queryCounterRef = useRef(1);

  // Export backoff polling refs
  const exportPollTimerRef = useRef<number | null>(null);
  const exportPollDelayRef = useRef(EXPORT_POLL_INITIAL_MS);

  const activeConnection = useMemo(
    () => connections.find((c) => c.id === activeConnId) ?? null,
    [activeConnId, connections]
  );

  const activeTab = useMemo(
    () => tabs.find((tb) => tb.id === activeTabId) ?? null,
    [activeTabId, tabs]
  );

  const discoveredEndpoints = useMemo<DiscoveredDbEndpoint[]>(
    () => discoverTargetDbEndpoints(latestSnapData, latestProcNet),
    [latestProcNet, latestSnapData]
  );

  const activeExportCount = useMemo(
    () => exportJobs.filter((j) => j.status === 'queued' || j.status === 'running').length,
    [exportJobs]
  );

  const localeRef = useRef(locale);
  localeRef.current = locale;
  const preferredConnIdRef = useRef(preferences?.active_connection_id);
  preferredConnIdRef.current = preferences?.active_connection_id;

  // Initial workspace data load (connections, saved queries, history, exports, procnet discovery)
  const loadInitialData = useCallback(async () => {
    setInitialLoading(true);
    setLoadError(null);
    try {
      const [connRes, savedRes, histRes, expRes, procRes] = await Promise.all([
        api.listDatabaseConnections(site.id),
        api.listDatabaseSavedQueries(site.id).catch(() => ({ queries: [] })),
        api.listDatabaseHistory(site.id, { limit: 100 }).catch(() => ({ entries: [] })),
        api.listDatabaseExports(site.id).catch(() => ({ jobs: [] })),
        api.listSiteProcNetHistory(site.id, 1).catch(() => ({ entries: [] })),
      ]);
      const conns = connRes.connections ?? [];
      setConnections(conns);
      setSavedQueries(savedRes.queries ?? []);
      setHistory(histRes.entries ?? []);
      setExportJobs(expRes.jobs ?? []);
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
      setLoadError(classifyError(err, localeRef.current));
    } finally {
      setInitialLoading(false);
    }
  }, [site.id]);

  useEffect(() => {
    void loadInitialData();
    return () => {
      connSwitchAbortRef.current?.abort();
      catalogAbortRef.current?.abort();
    };
  }, [loadInitialData]);

  // Cross-tool integration: FileManagerView -> open .sqlite / .db in Database Workbench
  const lastSqliteNonceRef = useRef(0);
  useEffect(() => {
    if (!sqliteTarget || sqliteTarget.nonce === lastSqliteNonceRef.current) return;
    lastSqliteNonceRef.current = sqliteTarget.nonce;
    const baseName = sqliteTarget.path.split(/[\\/]/).pop() || 'sqlite.db';
    const existing = connections.find(
      (c) =>
        c.engine === 'sqlite' && (c.path === sqliteTarget.path || c.database === sqliteTarget.path)
    );
    if (existing) {
      setActiveConnId(existing.id);
      return;
    }
    setEditingConn(null);
    setConnInitialDraft({
      name: `sqlite-${baseName.replace(/\.[^.]+$/, '')}`,
      engine: 'sqlite',
      path: sqliteTarget.path,
      database: sqliteTarget.path,
    });
    setConnDialogOpen(true);
  }, [connections, sqliteTarget]);

  const refreshHistoryAndCache = useCallback(async () => {
    try {
      const histRes = await api.listDatabaseHistory(site.id, { limit: 100 });
      setHistory(histRes.entries ?? []);
      onCacheSummaryChange?.();
    } catch {
      // non-blocking history refresh
    }
  }, [onCacheSummaryChange, site.id]);

  const refreshExportJobs = useCallback(async () => {
    try {
      const expRes = await api.listDatabaseExports(site.id);
      setExportJobs(expRes.jobs ?? []);
      onCacheSummaryChange?.();
    } catch {
      // non-blocking export refresh
    }
  }, [onCacheSummaryChange, site.id]);

  // Exponential backoff polling for active exports, auto-paused on tab inactive / unmount
  const clearExportPollTimer = useCallback(() => {
    if (exportPollTimerRef.current !== null) {
      window.clearTimeout(exportPollTimerRef.current);
      exportPollTimerRef.current = null;
    }
  }, []);

  const scheduleExportPoll = useCallback(() => {
    clearExportPollTimer();
    if (!isTabActiveRef.current || activeExportCount === 0 || offlineCachedMode) return;
    exportPollTimerRef.current = window.setTimeout(() => {
      exportPollTimerRef.current = null;
      if (!isTabActiveRef.current) return;
      void refreshExportJobs().then(() => {
        exportPollDelayRef.current = Math.min(
          EXPORT_POLL_MAX_MS,
          Math.round(exportPollDelayRef.current * 1.5)
        );
      });
    }, exportPollDelayRef.current);
  }, [
    activeExportCount,
    clearExportPollTimer,
    isTabActiveRef,
    offlineCachedMode,
    refreshExportJobs,
  ]);

  useEffect(() => {
    if (activeExportCount > 0 && !offlineCachedMode) {
      scheduleExportPoll();
    } else {
      exportPollDelayRef.current = EXPORT_POLL_INITIAL_MS;
      clearExportPollTimer();
    }
    return clearExportPollTimer;
  }, [activeExportCount, clearExportPollTimer, exportJobs, offlineCachedMode, scheduleExportPoll]);

  useOnTabActiveChange('database', (active) => {
    if (!active) {
      clearExportPollTimer();
    } else if (activeExportCount > 0 && !offlineCachedMode) {
      exportPollDelayRef.current = EXPORT_POLL_INITIAL_MS;
      scheduleExportPoll();
    }
  });

  const handleAuthOrDriverError = useCallback((err: unknown) => {
    if (err instanceof ApiError && /driver_|provider_|cli_|auth_|tls_/i.test(err.code || '')) {
      setInspectorOpen(true);
      setInspectorTab('diagnostics');
    }
  }, []);

  // Load objects for selected (connection, database, schema) with AbortController + reqSeq
  const loadObjectsForContext = useCallback(
    async (
      conn: DatabaseConnection,
      sessId: string | undefined,
      dbName: string,
      schemaName: string
    ) => {
      if (offlineCachedMode) return;
      catalogAbortRef.current?.abort();
      const ctrl = new AbortController();
      catalogAbortRef.current = ctrl;
      const seq = ++catalogSeqRef.current;
      setLoadingCatalog(true);
      try {
        const [schemaRes, objRes] = await Promise.all([
          api
            .loadDatabaseCatalog(
              site.id,
              conn.id,
              { action: 'schemas', session_id: sessId, database: dbName || undefined },
              ctrl.signal
            )
            .catch(() => null),
          api.loadDatabaseCatalog(
            site.id,
            conn.id,
            {
              action: 'objects',
              session_id: sessId,
              database: dbName || undefined,
              schema: schemaName || undefined,
            },
            ctrl.signal
          ),
        ]);
        if (ctrl.signal.aborted || seq !== catalogSeqRef.current) return;
        const nextSchemas = schemaRes?.catalog.schemas ?? [];
        setSchemas(nextSchemas);
        const resolvedSchema = schemaName || (nextSchemas.length > 0 ? nextSchemas[0] : '');
        if (!schemaName && resolvedSchema) {
          setActiveSchema(resolvedSchema);
        }
        const mergedObjects: DatabaseCatalogItem[] = [
          ...(objRes.catalog.objects ?? []),
          ...(objRes.catalog.tables ?? []),
          ...(objRes.catalog.views ?? []),
          ...(objRes.catalog.routines ?? []),
        ];
        const dedup = new Map<string, DatabaseCatalogItem>();
        for (const item of mergedObjects) {
          dedup.set(`${item.schema || ''}:${item.type}:${item.name}`, item);
        }
        setObjects(Array.from(dedup.values()));
      } catch (err) {
        if (ctrl.signal.aborted || seq !== catalogSeqRef.current) return;
        handleAuthOrDriverError(err);
      } finally {
        if (seq === catalogSeqRef.current) {
          setLoadingCatalog(false);
        }
      }
    },
    [handleAuthOrDriverError, offlineCachedMode, site.id]
  );

  // Open session + fetch databases/objects whenever active connection changes (with AbortController + reqSeq)
  const openConnectionSession = useCallback(
    async (conn: DatabaseConnection) => {
      connSwitchAbortRef.current?.abort();
      catalogAbortRef.current?.abort();
      const ctrl = new AbortController();
      connSwitchAbortRef.current = ctrl;
      const seq = ++connSwitchSeqRef.current;

      setSession(null);
      setServer(null);
      setCapabilities(null);
      setDatabases([]);
      setSchemas([]);
      setObjects([]);

      if (offlineCachedMode) return;

      setConnecting(true);
      try {
        const res = await api.openDatabaseSession(
          site.id,
          conn.id,
          {
            database: conn.database || undefined,
            schema: conn.schema || undefined,
            read_only: conn.read_only,
          },
          ctrl.signal
        );
        if (ctrl.signal.aborted || seq !== connSwitchSeqRef.current) return;

        const sess: DatabaseSession = res.result.session ?? {
          session_id: res.result.session_id,
          mode: res.result.mode ?? 'stateless',
          transaction: 'none',
          read_only: conn.read_only,
          database: conn.database,
          schema: conn.schema,
        };
        setSession(sess);
        setServer(res.result.server ?? null);
        setCapabilities(res.result.capabilities ?? null);

        const dbRes = await api
          .loadDatabaseCatalog(
            site.id,
            conn.id,
            { action: 'databases', session_id: sess.session_id },
            ctrl.signal
          )
          .catch(() => null);
        if (ctrl.signal.aborted || seq !== connSwitchSeqRef.current) return;

        const dbList = dbRes?.catalog.databases ?? [];
        setDatabases(dbList);
        const targetDb =
          conn.engine === 'sqlite'
            ? dbList[0] || 'main'
            : conn.database || (dbList.length > 0 ? dbList[0] : '');
        const targetSchema = conn.engine === 'sqlite' ? '' : conn.schema || '';
        setActiveDatabase(targetDb);
        setActiveSchema(targetSchema);

        await loadObjectsForContext(conn, sess.session_id, targetDb, targetSchema);
      } catch (err) {
        if (ctrl.signal.aborted || seq !== connSwitchSeqRef.current) return;
        pushToast(formatErrorHint(err), 'error', 4800);
        handleAuthOrDriverError(err);
      } finally {
        if (seq === connSwitchSeqRef.current) {
          setConnecting(false);
        }
      }
    },
    [handleAuthOrDriverError, loadObjectsForContext, offlineCachedMode, site.id]
  );

  useEffect(() => {
    if (!activeConnection) return;
    void openConnectionSession(activeConnection);
  }, [activeConnection, openConnectionSession]);

  const handleSelectConnection = useCallback(
    (connId: string) => {
      if (connId === activeConnId) return;
      setActiveConnId(connId);
      setSelectedCell(null);
      onUpdatePreferences?.({ active_connection_id: connId });
    },
    [activeConnId, onUpdatePreferences]
  );

  const handleSelectDatabase = useCallback(
    (db: string) => {
      setActiveDatabase(db);
      setActiveSchema('');
      onUpdatePreferences?.({ selected_database: db, selected_schema: '' });
      if (activeConnection) {
        void loadObjectsForContext(activeConnection, session?.session_id, db, '');
      }
    },
    [activeConnection, loadObjectsForContext, onUpdatePreferences, session?.session_id]
  );

  const handleSelectSchema = useCallback(
    (sc: string) => {
      setActiveSchema(sc);
      onUpdatePreferences?.({ selected_schema: sc });
      if (activeConnection) {
        void loadObjectsForContext(activeConnection, session?.session_id, activeDatabase, sc);
      }
    },
    [
      activeConnection,
      activeDatabase,
      loadObjectsForContext,
      onUpdatePreferences,
      session?.session_id,
    ]
  );

  const handleOpenObjectTab = useCallback(
    (obj: DatabaseCatalogItem, pinned: boolean) => {
      if (!activeConnection) return;
      const existing = tabs.find(
        (tb) =>
          tb.kind === 'table' &&
          tb.connectionId === activeConnection.id &&
          tb.table === obj.name &&
          (tb.schema || '') === (obj.schema || activeSchema || '')
      );
      if (existing) {
        setActiveTabId(existing.id);
        if (pinned && !existing.pinned) {
          setTabs((prev) =>
            prev.map((tb) => (tb.id === existing.id ? { ...tb, pinned: true } : tb))
          );
        }
        return;
      }

      const newTab: DatabaseWorkspaceTab = {
        id: `tbl-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
        kind: 'table',
        title: obj.name,
        pinned,
        connectionId: activeConnection.id,
        database: obj.database || activeDatabase || undefined,
        schema: obj.schema || activeSchema || undefined,
        table: obj.name,
        objectType: obj.type || 'table',
        subView: 'data',
      };

      setTabs((prev) => {
        if (!pinned) {
          const previewIdx = prev.findIndex((tb) => tb.kind === 'table' && !tb.pinned);
          if (previewIdx >= 0 && !dirtyTabIds.has(prev[previewIdx].id)) {
            const next = [...prev];
            next[previewIdx] = newTab;
            return next;
          }
        }
        return [...prev, newTab];
      });
      setActiveTabId(newTab.id);
    },
    [activeConnection, activeDatabase, activeSchema, dirtyTabIds, tabs]
  );

  const handleOpenNewQueryTab = useCallback(
    (
      initialSql = '',
      title?: string,
      savedQueryId?: string,
      historyEntry?: DatabaseHistoryEntry
    ) => {
      const connId = activeConnection?.id || connections[0]?.id || '';
      const num = queryCounterRef.current++;
      const tab: DatabaseWorkspaceTab = {
        id: `qry-${Date.now()}-${num}`,
        kind: 'query',
        title: title || t('db.query_tab_default', { index: num }),
        pinned: true,
        connectionId: connId,
        database: activeDatabase || undefined,
        schema: activeSchema || undefined,
        sql: initialSql,
        savedQueryId,
        initialHistoryEntry: historyEntry,
      };
      setTabs((prev) => [...prev, tab]);
      setActiveTabId(tab.id);
    },
    [activeConnection?.id, activeDatabase, activeSchema, connections, t]
  );

  const commitCloseTab = useCallback(
    (tabId: string) => {
      setTabs((prev) => {
        const idx = prev.findIndex((tb) => tb.id === tabId);
        const next = prev.filter((tb) => tb.id !== tabId);
        if (activeTabId === tabId) {
          const fallback = next[Math.max(0, idx - 1)] ?? next[0] ?? null;
          setActiveTabId(fallback?.id ?? null);
        }
        return next;
      });
      setDirtyTabIds((prev) => {
        if (!prev.has(tabId)) return prev;
        const next = new Set(prev);
        next.delete(tabId);
        return next;
      });
    },
    [activeTabId]
  );

  const handleRequestCloseTab = useCallback(
    (tabId: string) => {
      if (dirtyTabIds.has(tabId)) {
        setPendingCloseTabId(tabId);
        return;
      }
      commitCloseTab(tabId);
    },
    [commitCloseTab, dirtyTabIds]
  );

  const handleTransactionOp = useCallback(
    async (op: 'begin' | 'commit' | 'rollback') => {
      if (!activeConnection || !session || txBusy || offlineCachedMode) return;
      setTxBusy(true);
      try {
        const res = await api.databaseTransaction(site.id, activeConnection.id, {
          op,
          session_id: session.session_id,
          read_only: activeConnection.read_only,
        });
        setSession(res.session);
        pushToast(
          op === 'begin'
            ? t('db.toast_tx_started')
            : op === 'commit'
              ? t('db.toast_tx_committed')
              : t('db.toast_tx_rolled_back'),
          'success'
        );
      } catch (err) {
        pushToast(formatErrorHint(err), 'error', 4500);
      } finally {
        setTxBusy(false);
      }
    },
    [activeConnection, offlineCachedMode, session, site.id, t, txBusy]
  );

  const handleInspectDrivers = useCallback(async () => {
    if (offlineCachedMode || inspectingDrivers) return;
    setInspectingDrivers(true);
    try {
      const res = await api.inspectDatabaseDrivers(site.id, {
        engine: activeConnection?.engine,
        connection_id: activeConnection?.id,
        libs: activeConnection?.java?.driver_libs,
      });
      setInspection(res.inspection);
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setInspectingDrivers(false);
    }
  }, [
    activeConnection?.engine,
    activeConnection?.id,
    activeConnection?.java?.driver_libs,
    inspectingDrivers,
    offlineCachedMode,
    site.id,
  ]);

  // Workbench keyboard shortcuts: Cmd+P (Quick Jump), Cmd+B (Sidebar), Cmd+. (Inspector)
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (!isTabActiveRef.current) return;
      const mod = e.metaKey || e.ctrlKey;
      if (!mod || e.altKey || e.shiftKey) return;
      const k = e.key.toLowerCase();
      if (k === 'p') {
        e.preventDefault();
        setQuickJumpOpen((v) => !v);
      } else if (k === 'b') {
        e.preventDefault();
        setSidebarOpen((v) => {
          const next = !v;
          onUpdatePreferences?.({ sidebar_open: next });
          return next;
        });
      } else if (e.key === '.') {
        e.preventDefault();
        setInspectorOpen((v) => {
          const next = !v;
          onUpdatePreferences?.({ inspector_open: next });
          return next;
        });
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [isTabActiveRef, onUpdatePreferences]);

  // Pointer drag resizing for left sidebar & right inspector
  const startSidebarResize = useCallback(
    (e: React.PointerEvent<HTMLDivElement>) => {
      e.preventDefault();
      const startX = e.clientX;
      const startW = sidebarWidth;
      let latest = startW;
      const onMove = (ev: PointerEvent) => {
        latest = Math.max(180, Math.min(420, startW + (ev.clientX - startX)));
        setSidebarWidth(latest);
      };
      const onUp = () => {
        window.removeEventListener('pointermove', onMove);
        window.removeEventListener('pointerup', onUp);
        onUpdatePreferences?.({ sidebar_width: latest });
      };
      window.addEventListener('pointermove', onMove);
      window.addEventListener('pointerup', onUp);
    },
    [onUpdatePreferences, sidebarWidth]
  );

  const startInspectorResize = useCallback(
    (e: React.PointerEvent<HTMLDivElement>) => {
      e.preventDefault();
      const startX = e.clientX;
      const startW = inspectorWidth;
      let latest = startW;
      const onMove = (ev: PointerEvent) => {
        latest = Math.max(240, Math.min(520, startW - (ev.clientX - startX)));
        setInspectorWidth(latest);
      };
      const onUp = () => {
        window.removeEventListener('pointermove', onMove);
        window.removeEventListener('pointerup', onUp);
        onUpdatePreferences?.({ inspector_width: latest });
      };
      window.addEventListener('pointermove', onMove);
      window.addEventListener('pointerup', onUp);
    },
    [inspectorWidth, onUpdatePreferences]
  );

  // Archived / unconfigured site gating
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
      <div className="flex flex-1 flex-col gap-3" data-testid="db-loading">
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
        offlineCachedMode={offlineCachedMode}
        databases={databases}
        schemas={schemas}
        activeDatabase={activeDatabase}
        activeSchema={activeSchema}
        sidebarOpen={sidebarOpen}
        inspectorOpen={inspectorOpen}
        activeExportCount={activeExportCount}
        txBusy={txBusy}
        exportPopoverOpen={exportPopoverOpen}
        onExportPopoverOpenChange={setExportPopoverOpen}
        exportPopoverContent={
          <DatabaseExportPopover
            siteId={site.id}
            jobs={exportJobs}
            defaultFormat={exportFormat}
            requestContext={
              exportContext ??
              (activeConnection
                ? {
                    connectionId: activeConnection.id,
                    database: activeDatabase || undefined,
                    schema: activeSchema || undefined,
                    table: activeTab?.kind === 'table' ? activeTab.table : undefined,
                    sourceSql: activeTab?.kind === 'query' ? activeTab.sql : undefined,
                  }
                : null)
            }
            offlineCachedMode={offlineCachedMode}
            onExportStarted={(job, fmt) => {
              setExportFormat(fmt);
              onUpdatePreferences?.({ export_format: fmt });
              setExportJobs((prev) => [job, ...prev.filter((j) => j.id !== job.id)]);
              exportPollDelayRef.current = EXPORT_POLL_INITIAL_MS;
              onCacheSummaryChange?.();
            }}
            onRefreshJobs={() => void refreshExportJobs()}
          />
        }
        onSelectConnection={handleSelectConnection}
        onCreateConnection={() => {
          setEditingConn(null);
          setConnInitialDraft(null);
          setConnDialogOpen(true);
        }}
        onEditConnection={(conn) => {
          setEditingConn(conn);
          setConnInitialDraft(null);
          setConnDialogOpen(true);
        }}
        onSelectDatabase={handleSelectDatabase}
        onSelectSchema={handleSelectSchema}
        onRefreshCatalog={() => {
          if (activeConnection) {
            void loadObjectsForContext(
              activeConnection,
              session?.session_id,
              activeDatabase,
              activeSchema
            );
          }
        }}
        onToggleSidebar={() => {
          setSidebarOpen((v) => {
            const next = !v;
            onUpdatePreferences?.({ sidebar_open: next });
            return next;
          });
        }}
        onToggleInspector={() => {
          setInspectorOpen((v) => {
            const next = !v;
            onUpdatePreferences?.({ inspector_open: next });
            return next;
          });
        }}
        onOpenQuickJump={() => setQuickJumpOpen(true)}
        onOpenDiagnostics={() => {
          setInspectorOpen(true);
          setInspectorTab('diagnostics');
          void handleInspectDrivers();
        }}
        onTransactionOp={(op) => void handleTransactionOp(op)}
      />

      {connections.length === 0 ? (
        <div className="flex flex-1 flex-col items-center justify-center p-6">
          <EmptyState
            size="page"
            data-testid="db-no-connections-empty"
            icon={{ name: 'snapshot', tone: 'accent' }}
            title={t('db.empty_connections_title')}
            description={t('db.empty_connections_desc')}
            actions={
              offlineCachedMode && onReconnect
                ? [
                    {
                      label: t('db.new_connection'),
                      onClick: () => {
                        setEditingConn(null);
                        setConnInitialDraft(null);
                        setConnDialogOpen(true);
                      },
                      variant: 'primary',
                      icon: Add01Icon,
                      testId: 'db-empty-new-conn-btn',
                    },
                    {
                      label: t('ws.reconnect'),
                      onClick: onReconnect,
                      variant: 'secondary',
                      icon: RefreshIcon,
                      busy: reconnecting,
                    },
                  ]
                : [
                    {
                      label: t('db.new_connection'),
                      onClick: () => {
                        setEditingConn(null);
                        setConnInitialDraft(null);
                        setConnDialogOpen(true);
                      },
                      variant: 'primary',
                      icon: Add01Icon,
                      testId: 'db-empty-new-conn-btn',
                    },
                  ]
            }
          >
            {discoveredEndpoints.length > 0 && (
              <div
                className="mt-4 flex flex-wrap items-center justify-center gap-2"
                data-testid="db-empty-discovered-endpoints"
              >
                <span className="inline-flex items-center gap-1 text-xs text-muted-foreground">
                  <HugeiconsIcon
                    icon={FlashIcon}
                    strokeWidth={2}
                    className="size-3.5 text-status-warn"
                  />
                  {t('db.discovered_endpoints_label')}
                </span>
                {discoveredEndpoints.map((ep) => (
                  <Button
                    key={ep.id}
                    type="button"
                    size="xs"
                    variant="outline"
                    data-testid={`db-empty-discovered-${ep.port}`}
                    onClick={() => {
                      setEditingConn(null);
                      setConnInitialDraft({
                        name: `${ep.engine}-${ep.port}`,
                        engine: ep.engine,
                        host: ep.host,
                        port: ep.port,
                      });
                      setConnDialogOpen(true);
                    }}
                  >
                    {getEngineMeta(ep.engine).shortLabel} · {ep.host}:{ep.port}
                  </Button>
                ))}
              </div>
            )}
          </EmptyState>
        </div>
      ) : (
        <div className="flex min-h-0 flex-1 overflow-hidden">
          {sidebarOpen && (
            <>
              <DatabaseSidebar
                width={sidebarWidth}
                loadingCatalog={loadingCatalog || connecting}
                objects={objects}
                savedQueries={savedQueries}
                history={history}
                activeObjectName={activeTab?.kind === 'table' ? activeTab.table : undefined}
                offlineCachedMode={offlineCachedMode}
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
                onClearHistory={() => setClearHistoryOpen(true)}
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
            {/* Workspace Tab Strip */}
            <div
              data-testid="db-tab-strip"
              className="flex h-9 shrink-0 items-center gap-1 overflow-x-auto border-b border-border bg-muted/20 px-2"
            >
              {tabs.map((tb) => {
                const isActive = tb.id === activeTabId;
                const isDirty = dirtyTabIds.has(tb.id);
                return (
                  <div
                    key={tb.id}
                    data-testid={`db-workspace-tab-${tb.id}`}
                    className={cn(
                      'group inline-flex h-7 max-w-48 shrink-0 items-center gap-1 rounded-md border px-2 text-xs transition-colors',
                      isActive
                        ? 'border-border bg-background font-medium text-foreground shadow-xs'
                        : 'border-transparent text-muted-foreground hover:bg-muted/60 hover:text-foreground'
                    )}
                  >
                    <button
                      type="button"
                      className="flex min-w-0 flex-1 items-center gap-1 text-left"
                      onClick={() => setActiveTabId(tb.id)}
                      onDoubleClick={() => {
                        if (!tb.pinned) {
                          setTabs((prev) =>
                            prev.map((x) => (x.id === tb.id ? { ...x, pinned: true } : x))
                          );
                        }
                      }}
                    >
                      <HugeiconsIcon
                        icon={tb.kind === 'table' ? Table01Icon : CodeIcon}
                        strokeWidth={2}
                        className="size-3 shrink-0 text-muted-foreground"
                      />
                      <span className={cn('truncate font-mono text-xs', !tb.pinned && 'italic')}>
                        {tb.title}
                      </span>
                      {isDirty && (
                        <span
                          aria-hidden="true"
                          className="size-1.5 shrink-0 rounded-full bg-status-warn"
                        />
                      )}
                    </button>
                    <button
                      type="button"
                      aria-label={t('common.close')}
                      data-testid={`db-close-tab-${tb.id}`}
                      onClick={() => handleRequestCloseTab(tb.id)}
                      className="shrink-0 rounded-sm text-muted-foreground hover:text-foreground"
                    >
                      <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} className="size-3" />
                    </button>
                  </div>
                );
              })}

              <Button
                type="button"
                size="icon-xs"
                variant="ghost"
                aria-label={t('db.new_query_tab')}
                data-testid="db-new-query-tab-btn"
                onClick={() => handleOpenNewQueryTab('')}
              >
                <HugeiconsIcon icon={Add01Icon} strokeWidth={2} />
              </Button>
            </div>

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
              ) : activeTab.kind === 'table' && activeConnection ? (
                <DatabaseTableTab
                  key={activeTab.id}
                  siteId={site.id}
                  connection={activeConnection}
                  sessionId={session?.session_id}
                  capabilities={capabilities}
                  database={activeTab.database}
                  schema={activeTab.schema}
                  table={activeTab.table}
                  objectType={activeTab.objectType}
                  subView={activeTab.subView}
                  pageSize={pageSize}
                  offlineCachedMode={offlineCachedMode}
                  onChangeSubView={(subView) =>
                    setTabs((prev) =>
                      prev.map((tb) =>
                        tb.id === activeTab.id && tb.kind === 'table' ? { ...tb, subView } : tb
                      )
                    )
                  }
                  onPinTab={() =>
                    setTabs((prev) =>
                      prev.map((tb) => (tb.id === activeTab.id ? { ...tb, pinned: true } : tb))
                    )
                  }
                  onOpenSqlInQueryTab={(sqlText) => handleOpenNewQueryTab(sqlText)}
                  onRequestExport={(sourceSql, table) => {
                    setExportContext({
                      connectionId: activeConnection.id,
                      database: activeTab.database,
                      schema: activeTab.schema,
                      table,
                      sourceSql,
                    });
                    setExportPopoverOpen(true);
                  }}
                  onSelectCell={(cell) => {
                    setSelectedCell(cell);
                    if (cell && !inspectorOpen) {
                      setInspectorOpen(true);
                    }
                  }}
                  onDirtyStateChange={(dirty) => {
                    setDirtyTabIds((prev) => {
                      const has = prev.has(activeTab.id);
                      if (has === dirty) return prev;
                      const next = new Set(prev);
                      if (dirty) next.add(activeTab.id);
                      else next.delete(activeTab.id);
                      return next;
                    });
                  }}
                  onAuthOrDriverError={handleAuthOrDriverError}
                  pendingInspectorEdit={pendingInspectorEdit}
                />
              ) : activeTab.kind === 'query' ? (
                <DatabaseQueryTab
                  key={activeTab.id}
                  siteId={site.id}
                  connection={activeConnection}
                  session={session}
                  capabilities={capabilities}
                  database={activeTab.database || activeDatabase || undefined}
                  schema={activeTab.schema || activeSchema || undefined}
                  sql={activeTab.sql}
                  splitRatio={querySplitRatio}
                  fontSize={editorFontSize}
                  defaultPageSize={pageSize}
                  offlineCachedMode={offlineCachedMode}
                  initialHistoryEntry={activeTab.initialHistoryEntry}
                  onChangeSql={(nextSql) =>
                    setTabs((prev) =>
                      prev.map((tb) =>
                        tb.id === activeTab.id && tb.kind === 'query' ? { ...tb, sql: nextSql } : tb
                      )
                    )
                  }
                  onChangeSplitRatio={(ratio) => {
                    setQuerySplitRatio(ratio);
                    const pct = Math.min(80, Math.max(20, Math.round(ratio * 100)));
                    onUpdatePreferences?.({ query_split_ratio: pct });
                  }}
                  onSaveQuery={async (qName, qSql) => {
                    const res = await api.createDatabaseSavedQuery(site.id, {
                      connection_id: activeConnection?.id ?? null,
                      name: qName,
                      sql_text: qSql,
                    });
                    setSavedQueries((prev) => [res.query, ...prev]);
                    pushToast(t('db.toast_query_saved', { name: res.query.name }), 'success');
                    onCacheSummaryChange?.();
                  }}
                  onRequestExport={(sourceSql) => {
                    if (!activeConnection) return;
                    setExportContext({
                      connectionId: activeConnection.id,
                      database: activeDatabase || undefined,
                      schema: activeSchema || undefined,
                      sourceSql,
                    });
                    setExportPopoverOpen(true);
                  }}
                  onSelectCell={(cell) => {
                    setSelectedCell(cell);
                    if (cell && !inspectorOpen) {
                      setInspectorOpen(true);
                    }
                  }}
                  onQueryExecuted={() => void refreshHistoryAndCache()}
                  onAuthOrDriverError={handleAuthOrDriverError}
                />
              ) : null}
            </div>
          </div>

          {inspectorOpen && (
            <>
              <div
                role="separator"
                aria-orientation="vertical"
                aria-label={t('db.resize_inspector')}
                onPointerDown={startInspectorResize}
                className="w-1 shrink-0 cursor-col-resize bg-transparent transition-colors hover:bg-primary/40"
              />
              <DatabaseInspectorPane
                width={inspectorWidth}
                site={site}
                activeTab={inspectorTab}
                connection={activeConnection}
                server={server}
                capabilities={capabilities}
                inspection={inspection}
                inspectingDrivers={inspectingDrivers}
                selectedCell={selectedCell}
                editable={
                  activeTab?.kind === 'table' &&
                  !offlineCachedMode &&
                  !activeConnection?.read_only &&
                  capabilities?.structured_mutate !== false
                }
                offlineCachedMode={offlineCachedMode}
                transfers={transfers}
                onChangeTab={setInspectorTab}
                onEditField={
                  selectedCell
                    ? (colName, nextValue) => {
                        setPendingInspectorEdit({
                          nonce: Date.now(),
                          rowIndex: selectedCell.rowIndex,
                          mutationId: selectedCell.mutationId,
                          colName,
                          value: nextValue,
                        });
                        setSelectedCell((prev) =>
                          prev
                            ? {
                                ...prev,
                                value: prev.column.name === colName ? nextValue : prev.value,
                                row: { ...prev.row, [colName]: nextValue },
                              }
                            : null
                        );
                      }
                    : undefined
                }
                onInspectDrivers={() => void handleInspectDrivers()}
                onDriverJarUploaded={async (remotePath) => {
                  if (!activeConnection) return;
                  const existingLibs = activeConnection.java?.driver_libs ?? [];
                  const nextLibs = existingLibs.includes(remotePath)
                    ? existingLibs
                    : [...existingLibs, remotePath];
                  try {
                    const updated = await api.updateDatabaseConnection(
                      site.id,
                      activeConnection.id,
                      {
                        ...activeConnection,
                        java: {
                          ...activeConnection.java,
                          driver_libs: nextLibs,
                        },
                      }
                    );
                    setConnections((prev) =>
                      prev.map((c) => (c.id === updated.connection.id ? updated.connection : c))
                    );
                    await handleInspectDrivers();
                  } catch (err) {
                    pushToast(formatErrorHint(err), 'error');
                  }
                }}
              />
            </>
          )}
        </div>
      )}

      <DatabaseConnectionDialog
        open={connDialogOpen}
        onOpenChange={setConnDialogOpen}
        site={site}
        editing={editingConn}
        initialDraft={connInitialDraft}
        discoveredEndpoints={discoveredEndpoints}
        offlineCachedMode={offlineCachedMode}
        onSaved={(saved) => {
          setConnections((prev) => {
            const exists = prev.some((c) => c.id === saved.id);
            return exists ? prev.map((c) => (c.id === saved.id ? saved : c)) : [saved, ...prev];
          });
          setActiveConnId(saved.id);
          onUpdatePreferences?.({ active_connection_id: saved.id });
        }}
        onDeleted={(deletedId) => {
          setConnections((prev) => {
            const next = prev.filter((c) => c.id !== deletedId);
            if (activeConnId === deletedId) {
              setActiveConnId(next[0]?.id ?? null);
            }
            return next;
          });
          setTabs((prev) => prev.filter((tb) => tb.connectionId !== deletedId));
        }}
        onJumpDriverDiagnostics={() => {
          setInspectorOpen(true);
          setInspectorTab('diagnostics');
          void handleInspectDrivers();
        }}
      />

      <DatabaseQuickJumpDialog
        open={quickJumpOpen}
        onOpenChange={setQuickJumpOpen}
        objects={objects}
        savedQueries={savedQueries}
        connections={connections}
        activeConnectionId={activeConnId}
        onOpenObject={(obj) => handleOpenObjectTab(obj, true)}
        onOpenSavedQuery={(q) => handleOpenNewQueryTab(q.sql_text, q.name, q.id)}
        onSelectConnection={handleSelectConnection}
        onNewQuery={() => handleOpenNewQueryTab('')}
      />

      <AlertDialog
        open={pendingCloseTabId !== null}
        onOpenChange={(open) => {
          if (!open) setPendingCloseTabId(null);
        }}
      >
        <AlertDialogContent data-testid="db-unsaved-tab-dialog">
          <AlertDialogHeader>
            <AlertDialogTitle>{t('db.unsaved_tab_title')}</AlertDialogTitle>
            <AlertDialogDescription>{t('db.unsaved_tab_desc')}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel onClick={() => setPendingCloseTabId(null)}>
              {t('common.cancel')}
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              data-testid="db-unsaved-tab-discard-btn"
              onClick={() => {
                if (pendingCloseTabId) {
                  commitCloseTab(pendingCloseTabId);
                }
                setPendingCloseTabId(null);
              }}
            >
              {t('db.staged_discard')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog open={clearHistoryOpen} onOpenChange={setClearHistoryOpen}>
        <AlertDialogContent data-testid="db-clear-history-dialog">
          <AlertDialogHeader>
            <AlertDialogTitle>{t('db.clear_history_title')}</AlertDialogTitle>
            <AlertDialogDescription>{t('db.clear_history_desc')}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              data-testid="db-confirm-clear-history-btn"
              onClick={async () => {
                try {
                  await api.clearDatabaseHistory(site.id, true);
                  setHistory([]);
                  onCacheSummaryChange?.();
                } catch (err) {
                  pushToast(formatErrorHint(err), 'error');
                }
              }}
            >
              {t('db.clear_history')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
};
