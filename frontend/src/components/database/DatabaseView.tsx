import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Add01Icon,
  ArrowDown01Icon,
  Cancel01Icon,
  CodeIcon,
  FlashIcon,
  PencilEdit01Icon,
  Radar01Icon,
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
import { DatabaseSiteInspectorDialog } from '@/components/database/DatabaseSiteInspectorDialog';
import { DatabaseTableTab } from '@/components/database/DatabaseTableTab';
import {
  discoverTargetDbEndpoints,
  formatConnectionSummary,
  getEngineMeta,
  pickDefaultDatabase,
  pickDefaultSchema,
  type DiscoveredDbEndpoint,
} from '@/components/database/dbUtils';
import type { SysInfoSnapshotData } from '@/components/diagnostics/formatters';
import { EmptyState } from '@/components/empty/EmptyState';
import { FailedState } from '@/components/empty/FailedState';
import { ErrorFeedbackPanel } from '@/components/ErrorFeedbackPanel';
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
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Skeleton } from '@/components/ui/skeleton';
import { pushToast } from '@/components/ui/toast';
import type { SiteTransfersController } from '@/hooks/useSiteTransfers';
import { useOnTabActiveChange, useTabActiveRef } from '@/hooks/useTabActive';
import { useI18n } from '@/lib/i18n';
import { isEditableKeyboardTarget } from '@/lib/keyboard';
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
  DatabaseStagedMutation,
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
const EXPORT_POLL_MAX_MS = 2500;
const MAX_OPEN_TABS = 24;
const EMPTY_STAGED_MUTATIONS: DatabaseStagedMutation[] = [];
const RECONNECTABLE_DB_ERROR_CODES = new Set([
  'connection_lost',
  'connect_failed',
  'session_not_found',
  'session_expired',
  'worker_affinity_lost',
  'transaction_state_error',
]);

function appendTabWithCap(
  prev: DatabaseWorkspaceTab[],
  newTab: DatabaseWorkspaceTab,
  dirtyIds: ReadonlySet<string>,
  currentActiveId: string | null
): DatabaseWorkspaceTab[] {
  const next = [...prev, newTab];
  while (next.length > MAX_OPEN_TABS) {
    const unpinnedIdx = next.findIndex(
      (tb) => tb.id !== newTab.id && tb.id !== currentActiveId && !tb.pinned && !dirtyIds.has(tb.id)
    );
    if (unpinnedIdx >= 0) {
      next.splice(unpinnedIdx, 1);
      continue;
    }
    const cleanIdx = next.findIndex(
      (tb) => tb.id !== newTab.id && tb.id !== currentActiveId && !dirtyIds.has(tb.id)
    );
    if (cleanIdx >= 0) {
      next.splice(cleanIdx, 1);
      continue;
    }
    break;
  }
  return next;
}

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

  const [databases, setDatabases] = useState<string[]>([]);
  const [schemas, setSchemas] = useState<string[]>([]);
  const [activeDatabase, setActiveDatabase] = useState(() => {
    const connId = preferences?.active_connection_id;
    if (connId && preferences?.connection_contexts?.[connId]) {
      return preferences.connection_contexts[connId].database ?? '';
    }
    return '';
  });
  const [activeSchema, setActiveSchema] = useState(() => {
    const connId = preferences?.active_connection_id;
    if (connId && preferences?.connection_contexts?.[connId]) {
      return preferences.connection_contexts[connId].schema ?? '';
    }
    return '';
  });
  const [objects, setObjects] = useState<DatabaseCatalogItem[]>([]);
  const [loadingCatalog, setLoadingCatalog] = useState(false);
  const [catalogError, setCatalogError] = useState<AppError | null>(null);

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
  const [stagedByTab, setStagedByTab] = useState<Record<string, DatabaseStagedMutation[]>>({});
  const [failedMutationIdByTab, setFailedMutationIdByTab] = useState<Record<string, string | null>>(
    {}
  );
  const [tableEditableByTab, setTableEditableByTab] = useState<Record<string, boolean | undefined>>(
    {}
  );
  const [pendingCloseTabId, setPendingCloseTabId] = useState<string | null>(null);
  const [selectedCell, setSelectedCell] = useState<SelectedGridCell | null>(null);
  const inspectorOpenTimerRef = useRef<number | null>(null);

  const cancelDeferredInspectorOpen = useCallback(() => {
    if (inspectorOpenTimerRef.current !== null) {
      window.clearTimeout(inspectorOpenTimerRef.current);
      inspectorOpenTimerRef.current = null;
    }
  }, []);

  useEffect(() => cancelDeferredInspectorOpen, [cancelDeferredInspectorOpen]);

  const handleSelectGridCell = useCallback(
    (cell: SelectedGridCell | null) => {
      setSelectedCell(cell);
      cancelDeferredInspectorOpen();
      if (cell && !inspectorOpen) {
        // Defer auto-open by 180ms so double-click inline editing cancels before columns shift.
        inspectorOpenTimerRef.current = window.setTimeout(() => {
          inspectorOpenTimerRef.current = null;
          setInspectorOpen(true);
        }, 180);
      }
    },
    [cancelDeferredInspectorOpen, inspectorOpen]
  );
  const [pendingInspectorEdit, setPendingInspectorEdit] = useState<{
    nonce: number;
    tabId: string;
    rowKey?: string;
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
  const [siteInspectorOpen, setSiteInspectorOpen] = useState(false);
  const [quickJumpOpen, setQuickJumpOpen] = useState(false);
  const [exportPopoverOpen, setExportPopoverOpen] = useState(false);
  const [exportContext, setExportContext] = useState<ExportRequestContext | null>(null);
  const [clearHistoryOpen, setClearHistoryOpen] = useState(false);

  const [txBusy, setTxBusy] = useState(false);
  const [inspection, setInspection] = useState<DatabaseInspectionResult | null>(null);
  const [inspectingDrivers, setInspectingDrivers] = useState(false);

  // Race-condition protection refs for initial load, connection / catalog switches & cleanup
  const initialLoadAbortRef = useRef<AbortController | null>(null);
  const initialLoadSeqRef = useRef(0);
  const connSwitchAbortRef = useRef<AbortController | null>(null);
  const connSwitchSeqRef = useRef(0);
  const catalogAbortRef = useRef<AbortController | null>(null);
  const catalogSeqRef = useRef(0);
  const inspectSeqRef = useRef(0);
  const queryCounterRef = useRef(1);
  const activeSessionRef = useRef<{ connId: string; sessionId: string; mode?: string } | null>(
    null
  );
  const localConnectionContextsRef = useRef<Record<string, { database?: string; schema?: string }>>(
    preferences?.connection_contexts ? { ...preferences.connection_contexts } : {}
  );
  const mountedRef = useRef(true);
  const dragCleanupRef = useRef<(() => void) | null>(null);

  useEffect(() => {
    if (!preferences?.connection_contexts) return;
    localConnectionContextsRef.current = {
      ...preferences.connection_contexts,
      ...localConnectionContextsRef.current,
    };
  }, [preferences?.connection_contexts]);

  // Export backoff polling refs
  const exportPollTimerRef = useRef<number | null>(null);
  const exportPollDelayRef = useRef(EXPORT_POLL_INITIAL_MS);
  const activeExportCountRef = useRef(0);
  const exportPopoverOpenRef = useRef(false);
  exportPopoverOpenRef.current = exportPopoverOpen;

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

  const activeConnIdRef = useRef(activeConnId);
  activeConnIdRef.current = activeConnId;

  const isSessionPending = Boolean(
    !offlineCachedMode && activeConnection && (connecting || (!session && !connectionError))
  );

  const activeTab = useMemo(
    () => tabs.find((tb) => tb.id === activeTabId) ?? null,
    [activeTabId, tabs]
  );

  const activeTabConnection = useMemo(
    () => (activeTab ? (connections.find((c) => c.id === activeTab.connectionId) ?? null) : null),
    [activeTab, connections]
  );

  const dirtyTabIds = useMemo(() => {
    const set = new Set<string>();
    for (const [tid, list] of Object.entries(stagedByTab)) {
      if (list.length > 0) set.add(tid);
    }
    return set;
  }, [stagedByTab]);

  const discoveredEndpoints = useMemo<DiscoveredDbEndpoint[]>(
    () => discoverTargetDbEndpoints(latestSnapData, latestProcNet),
    [latestProcNet, latestSnapData]
  );

  const activeExportCount = useMemo(
    () => exportJobs.filter((j) => j.status === 'queued' || j.status === 'running').length,
    [exportJobs]
  );
  activeExportCountRef.current = activeExportCount;

  const localeRef = useRef(locale);
  localeRef.current = locale;
  const preferredConnIdRef = useRef(preferences?.active_connection_id);
  preferredConnIdRef.current = preferences?.active_connection_id;
  const preferredDbRef = useRef(preferences?.selected_database);
  preferredDbRef.current = preferences?.selected_database;
  const preferredSchemaRef = useRef(preferences?.selected_schema);
  preferredSchemaRef.current = preferences?.selected_schema;
  const tabsRef = useRef(tabs);
  tabsRef.current = tabs;
  const activeTabIdRef = useRef(activeTabId);
  activeTabIdRef.current = activeTabId;

  const getSavedConnectionContext = useCallback(
    (connId: string): { database?: string; schema?: string } | undefined => {
      const fromLocal = localConnectionContextsRef.current[connId];
      if (fromLocal) return fromLocal;
      if (connId === preferredConnIdRef.current) {
        if (preferredDbRef.current || preferredSchemaRef.current) {
          return {
            database: preferredDbRef.current || undefined,
            schema: preferredSchemaRef.current || undefined,
          };
        }
      }
      return undefined;
    },
    []
  );

  const persistConnectionContext = useCallback(
    (connId: string, ctx: { database?: string; schema?: string }) => {
      const normalized = {
        database: ctx.database ?? '',
        schema: ctx.schema ?? '',
      };
      const nextMap = {
        ...localConnectionContextsRef.current,
        [connId]: normalized,
      };
      localConnectionContextsRef.current = nextMap;
      onUpdatePreferences?.({
        active_connection_id: connId,
        selected_database: normalized.database,
        selected_schema: normalized.schema,
        connection_contexts: nextMap,
      });
    },
    [onUpdatePreferences]
  );

  const closeActiveSessionIfStateful = useCallback(() => {
    const prev = activeSessionRef.current;
    activeSessionRef.current = null;
    if (prev && prev.sessionId && prev.mode === 'stateful') {
      void api
        .closeDatabaseSession(site.id, prev.connId, { session_id: prev.sessionId })
        .catch(() => {});
    }
  }, [site.id]);

  // Initial workspace data load with AbortController + sequence guard
  const loadInitialData = useCallback(async () => {
    initialLoadAbortRef.current?.abort();
    const ctrl = new AbortController();
    initialLoadAbortRef.current = ctrl;
    const seq = ++initialLoadSeqRef.current;

    setInitialLoading(true);
    setLoadError(null);
    try {
      const [connRes, savedRes, histRes, expRes, procRes] = await Promise.all([
        api.listDatabaseConnections(site.id, ctrl.signal),
        api
          .listDatabaseSavedQueries(site.id, undefined, ctrl.signal)
          .catch(() => ({ queries: [] })),
        api
          .listDatabaseHistory(site.id, { limit: 100 }, ctrl.signal)
          .catch(() => ({ entries: [] })),
        api.listDatabaseExports(site.id, ctrl.signal).catch(() => ({ jobs: [] })),
        api.listSiteProcNetHistory(site.id, 1, ctrl.signal).catch(() => ({ entries: [] })),
      ]);
      if (!mountedRef.current || ctrl.signal.aborted || seq !== initialLoadSeqRef.current) return;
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
      if (!mountedRef.current || ctrl.signal.aborted || seq !== initialLoadSeqRef.current) return;
      setLoadError(classifyError(err, localeRef.current));
    } finally {
      if (mountedRef.current && seq === initialLoadSeqRef.current) {
        setInitialLoading(false);
      }
    }
  }, [site.id]);

  useEffect(() => {
    mountedRef.current = true;
    void loadInitialData();
    return () => {
      mountedRef.current = false;
      initialLoadAbortRef.current?.abort();
      connSwitchAbortRef.current?.abort();
      catalogAbortRef.current?.abort();
      dragCleanupRef.current?.();
      closeActiveSessionIfStateful();
    };
  }, [closeActiveSessionIfStateful, loadInitialData]);

  // Cross-tool integration: FileManagerView -> open .sqlite / .db in Database Workbench
  const lastSqliteNonceRef = useRef(0);
  useEffect(() => {
    if (initialLoading || !sqliteTarget || sqliteTarget.nonce === lastSqliteNonceRef.current)
      return;
    lastSqliteNonceRef.current = sqliteTarget.nonce;
    const baseName = sqliteTarget.path.split(/[\\/]/).pop() || 'sqlite.db';
    const existing = connections.find(
      (c) =>
        c.engine === 'sqlite' && (c.path === sqliteTarget.path || c.database === sqliteTarget.path)
    );
    if (existing) {
      setSelectedCell(null);
      setPendingInspectorEdit(null);
      setExportContext(null);
      setInspection(null);
      const curTab = tabsRef.current.find((tb) => tb.id === activeTabIdRef.current);
      if (curTab && curTab.connectionId !== existing.id) {
        const nextTab =
          tabsRef.current.find((tb) => tb.connectionId === existing.id && tb.kind === 'query') ??
          null;
        setActiveTabId(nextTab?.id ?? null);
      }
      const savedCtx = getSavedConnectionContext(existing.id);
      setActiveDatabase('');
      setActiveSchema('');
      setDatabases([]);
      setSchemas([]);
      setObjects([]);
      setCatalogError(null);
      setConnectionError(null);
      setActiveConnId(existing.id);
      onUpdatePreferences?.({
        active_connection_id: existing.id,
        selected_database: savedCtx?.database ?? '',
        selected_schema: savedCtx?.schema ?? '',
      });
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
  }, [connections, getSavedConnectionContext, initialLoading, onUpdatePreferences, sqliteTarget]);

  const refreshHistoryAndCache = useCallback(async () => {
    try {
      const histRes = await api.listDatabaseHistory(site.id, { limit: 100 });
      if (!mountedRef.current) return;
      setHistory(histRes.entries ?? []);
      onCacheSummaryChange?.();
    } catch {
      // non-blocking history refresh
    }
  }, [onCacheSummaryChange, site.id]);

  const refreshExportJobs = useCallback(async (): Promise<boolean> => {
    try {
      const expRes = await api.listDatabaseExports(site.id);
      if (!mountedRef.current) return false;
      const nextJobs = expRes.jobs ?? [];
      activeExportCountRef.current = nextJobs.filter(
        (j) => j.status === 'queued' || j.status === 'running'
      ).length;
      setExportJobs(nextJobs);
      onCacheSummaryChange?.();
      return true;
    } catch {
      // non-blocking export refresh
      return false;
    }
  }, [onCacheSummaryChange, site.id]);

  // Exponential backoff polling for active exports, resilient to single transient network errors
  const clearExportPollTimer = useCallback(() => {
    if (exportPollTimerRef.current !== null) {
      window.clearTimeout(exportPollTimerRef.current);
      exportPollTimerRef.current = null;
    }
  }, []);

  const scheduleExportPoll = useCallback(() => {
    const scheduleNext = () => {
      clearExportPollTimer();
      if (!mountedRef.current || !isTabActiveRef.current || offlineCachedMode) return;
      if (activeExportCountRef.current === 0) return;
      exportPollTimerRef.current = window.setTimeout(() => {
        exportPollTimerRef.current = null;
        if (!mountedRef.current || !isTabActiveRef.current || offlineCachedMode) return;
        void refreshExportJobs()
          .then((ok) => {
            exportPollDelayRef.current = ok
              ? Math.min(EXPORT_POLL_MAX_MS, Math.round(exportPollDelayRef.current * 1.5))
              : Math.min(EXPORT_POLL_MAX_MS, Math.round(exportPollDelayRef.current * 2));
          })
          .finally(() => {
            if (
              mountedRef.current &&
              isTabActiveRef.current &&
              !offlineCachedMode &&
              activeExportCountRef.current > 0
            ) {
              scheduleNext();
            }
          });
      }, exportPollDelayRef.current);
    };
    scheduleNext();
  }, [clearExportPollTimer, isTabActiveRef, offlineCachedMode, refreshExportJobs]);

  useEffect(() => {
    if (activeExportCount > 0 && !offlineCachedMode) {
      if (exportPollTimerRef.current === null) {
        scheduleExportPoll();
      }
    } else {
      exportPollDelayRef.current = EXPORT_POLL_INITIAL_MS;
      clearExportPollTimer();
    }
    return clearExportPollTimer;
  }, [activeExportCount, clearExportPollTimer, offlineCachedMode, scheduleExportPoll]);

  useOnTabActiveChange('database', (active) => {
    if (!active) {
      clearExportPollTimer();
    } else if (activeExportCountRef.current > 0 && !offlineCachedMode) {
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

  const handleChildConnectionError = useCallback((err: unknown) => {
    if (err instanceof ApiError && RECONNECTABLE_DB_ERROR_CODES.has(err.code)) {
      setConnectionError(classifyError(err, localeRef.current));
    }
  }, []);

  // Load schemas then objects for selected (connection, database, schema), validating schema against loaded schemas
  const loadObjectsForContext = useCallback(
    async (
      conn: DatabaseConnection,
      sessId: string | undefined,
      dbName: string,
      schemaName: string,
      opts?: { refresh?: boolean; isStateful?: boolean; flavor?: string; persistContext?: boolean }
    ) => {
      if (offlineCachedMode) return;
      catalogAbortRef.current?.abort();
      const ctrl = new AbortController();
      catalogAbortRef.current = ctrl;
      const seq = ++catalogSeqRef.current;
      const refresh = opts?.refresh || undefined;
      setLoadingCatalog(true);
      setCatalogError(null);
      try {
        const schemaRes = await api
          .loadDatabaseCatalog(
            site.id,
            conn.id,
            { action: 'schemas', session_id: sessId, database: dbName || undefined, refresh },
            ctrl.signal
          )
          .catch((err) => {
            if (ctrl.signal.aborted) throw err;
            return null;
          });
        if (ctrl.signal.aborted || seq !== catalogSeqRef.current) return;

        const nextSchemas = schemaRes?.catalog.schemas ?? [];
        setSchemas(nextSchemas);

        const resolvedSchema =
          nextSchemas.length > 0
            ? pickDefaultSchema({
                engine: conn.engine,
                schemas: nextSchemas,
                preferredSchema: schemaName,
                configuredSchema: conn.schema,
                username: conn.username,
                flavor: opts?.flavor ?? schemaRes?.catalog.flavor,
                urlHint: conn.url_override || conn.connection_string_override,
              })
            : conn.engine === 'sqlite'
              ? ''
              : schemaName;

        setActiveSchema(resolvedSchema);
        if (opts?.persistContext || resolvedSchema !== schemaName) {
          persistConnectionContext(conn.id, { database: dbName, schema: resolvedSchema });
        }

        const objRes = await api.loadDatabaseCatalog(
          site.id,
          conn.id,
          {
            action: 'objects',
            session_id: sessId,
            database: dbName || undefined,
            schema: resolvedSchema || undefined,
            refresh,
          },
          ctrl.signal
        );
        if (ctrl.signal.aborted || seq !== catalogSeqRef.current) return;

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
        setCatalogError(null);
      } catch (err) {
        if (ctrl.signal.aborted || seq !== catalogSeqRef.current) return;
        setCatalogError(classifyError(err, localeRef.current));
        handleAuthOrDriverError(err);
        handleChildConnectionError(err);
      } finally {
        if (seq === catalogSeqRef.current) {
          setLoadingCatalog(false);
        }
      }
    },
    [
      handleAuthOrDriverError,
      handleChildConnectionError,
      offlineCachedMode,
      persistConnectionContext,
      site.id,
    ]
  );

  // Open session + fetch databases/objects whenever active connection or stateful DB changes
  const openConnectionSession = useCallback(
    async (
      conn: DatabaseConnection,
      overrideDb?: string,
      opts?: { refreshCatalog?: boolean; preserveDatabases?: boolean }
    ) => {
      connSwitchAbortRef.current?.abort();
      catalogAbortRef.current?.abort();
      closeActiveSessionIfStateful();
      const ctrl = new AbortController();
      connSwitchAbortRef.current = ctrl;
      const seq = ++connSwitchSeqRef.current;

      setSessionEntry(null);
      setServerEntry(null);
      setCapabilitiesEntry(null);
      setConnectionError(null);
      setCatalogError(null);
      if (!opts?.preserveDatabases) {
        setDatabases([]);
      }
      setSchemas([]);
      setObjects([]);
      setActiveDatabase(overrideDb ?? '');
      setActiveSchema('');

      if (offlineCachedMode) return;

      const savedCtx = getSavedConnectionContext(conn.id);
      const requestedDb =
        overrideDb !== undefined ? overrideDb : savedCtx?.database || conn.database || undefined;
      const requestedSchema =
        overrideDb !== undefined
          ? undefined
          : conn.engine === 'sqlite'
            ? undefined
            : savedCtx?.schema || conn.schema || undefined;

      setConnecting(true);
      try {
        const res = await api.openDatabaseSession(
          site.id,
          conn.id,
          {
            database: requestedDb || undefined,
            schema: requestedSchema || undefined,
            read_only: conn.read_only,
          },
          ctrl.signal
        );

        let activeSess: DatabaseSession = res.result.session ?? {
          session_id: res.result.session_id,
          mode: res.result.mode ?? 'stateless',
          transaction: 'none',
          read_only: conn.read_only,
          database: requestedDb || conn.database,
          schema: requestedSchema,
        };
        let activeServer = res.result.server ?? null;
        let activeCaps = res.result.capabilities ?? null;

        if (ctrl.signal.aborted || seq !== connSwitchSeqRef.current) {
          if (activeSess.session_id && activeSess.mode === 'stateful') {
            void api
              .closeDatabaseSession(site.id, conn.id, { session_id: activeSess.session_id })
              .catch(() => {});
          }
          return;
        }

        activeSessionRef.current = activeSess.session_id
          ? { connId: conn.id, sessionId: activeSess.session_id, mode: activeSess.mode }
          : null;
        setSessionEntry({ connId: conn.id, session: activeSess });
        setServerEntry({ connId: conn.id, server: activeServer });
        setCapabilitiesEntry({ connId: conn.id, capabilities: activeCaps });

        const dbRes = await api
          .loadDatabaseCatalog(
            site.id,
            conn.id,
            {
              action: 'databases',
              session_id: activeSess.session_id,
              refresh: opts?.refreshCatalog || undefined,
            },
            ctrl.signal
          )
          .catch(() => null);
        if (ctrl.signal.aborted || seq !== connSwitchSeqRef.current) return;

        const dbList = dbRes?.catalog.databases ?? [];
        if (dbList.length > 0 || !opts?.preserveDatabases) {
          setDatabases(dbList);
        }
        const targetDb =
          overrideDb !== undefined
            ? overrideDb
            : pickDefaultDatabase(
                conn.engine,
                activeSess.database || conn.database,
                dbList,
                savedCtx?.database
              );

        // If a stateful session resolved to a different database than it was bound to, reopen cleanly to avoid 409 conflicts
        if (
          overrideDb === undefined &&
          conn.engine !== 'sqlite' &&
          activeSess.mode === 'stateful' &&
          targetDb &&
          targetDb !== (activeSess.database || '')
        ) {
          const prevSessionId = activeSess.session_id;
          activeSessionRef.current = null;
          if (prevSessionId) {
            void api
              .closeDatabaseSession(site.id, conn.id, { session_id: prevSessionId })
              .catch(() => {});
          }
          const reopened = await api.openDatabaseSession(
            site.id,
            conn.id,
            {
              database: targetDb,
              schema: requestedSchema || undefined,
              read_only: conn.read_only,
            },
            ctrl.signal
          );
          const nextSess: DatabaseSession = reopened.result.session ?? {
            session_id: reopened.result.session_id,
            mode: reopened.result.mode ?? 'stateful',
            transaction: 'none',
            read_only: conn.read_only,
            database: targetDb,
            schema: requestedSchema,
          };
          if (ctrl.signal.aborted || seq !== connSwitchSeqRef.current) {
            if (nextSess.session_id && nextSess.mode === 'stateful') {
              void api
                .closeDatabaseSession(site.id, conn.id, { session_id: nextSess.session_id })
                .catch(() => {});
            }
            return;
          }
          activeSess = nextSess;
          activeServer = reopened.result.server ?? activeServer;
          activeCaps = reopened.result.capabilities ?? activeCaps;
          activeSessionRef.current = activeSess.session_id
            ? { connId: conn.id, sessionId: activeSess.session_id, mode: activeSess.mode }
            : null;
          setSessionEntry({ connId: conn.id, session: activeSess });
          setServerEntry({ connId: conn.id, server: activeServer });
          setCapabilitiesEntry({ connId: conn.id, capabilities: activeCaps });
        }

        const preferredSchemaForConn =
          conn.engine === 'sqlite' || overrideDb !== undefined
            ? ''
            : savedCtx?.schema || conn.schema || '';
        setActiveDatabase(targetDb);
        setActiveSchema(preferredSchemaForConn);

        await loadObjectsForContext(conn, activeSess.session_id, targetDb, preferredSchemaForConn, {
          refresh: opts?.refreshCatalog,
          isStateful: activeSess.mode === 'stateful',
          flavor: activeServer?.flavor,
          persistContext: true,
        });
      } catch (err) {
        if (ctrl.signal.aborted || seq !== connSwitchSeqRef.current) return;
        setConnectionError(classifyError(err, localeRef.current));
        pushToast(formatErrorHint(err), 'error', 4800);
        handleAuthOrDriverError(err);
      } finally {
        if (seq === connSwitchSeqRef.current) {
          setConnecting(false);
        }
      }
    },
    [
      closeActiveSessionIfStateful,
      getSavedConnectionContext,
      handleAuthOrDriverError,
      loadObjectsForContext,
      offlineCachedMode,
      site.id,
    ]
  );

  useEffect(() => {
    if (!activeConnection) {
      closeActiveSessionIfStateful();
      setSessionEntry(null);
      setServerEntry(null);
      setCapabilitiesEntry(null);
      setConnectionError(null);
      setCatalogError(null);
      setDatabases([]);
      setSchemas([]);
      setObjects([]);
      setActiveDatabase('');
      setActiveSchema('');
      return;
    }
    void openConnectionSession(activeConnection);
  }, [activeConnection, closeActiveSessionIfStateful, openConnectionSession]);

  const handleSelectConnection = useCallback(
    (connId: string) => {
      if (connId === activeConnId) return;
      setSelectedCell(null);
      setPendingInspectorEdit(null);
      setExportContext(null);
      setInspection(null);
      setActiveDatabase('');
      setActiveSchema('');
      setDatabases([]);
      setSchemas([]);
      setObjects([]);
      setCatalogError(null);
      setConnectionError(null);
      const curTab = tabsRef.current.find((tb) => tb.id === activeTabIdRef.current);
      if (curTab && curTab.connectionId !== connId) {
        // Never auto-activate stale table tabs from another connection before catalog verification
        const nextQueryTab =
          tabsRef.current.find((tb) => tb.connectionId === connId && tb.kind === 'query') ?? null;
        setActiveTabId(nextQueryTab?.id ?? null);
      }
      const savedCtx = getSavedConnectionContext(connId);
      setActiveConnId(connId);
      onUpdatePreferences?.({
        active_connection_id: connId,
        selected_database: savedCtx?.database ?? '',
        selected_schema: savedCtx?.schema ?? '',
      });
    },
    [activeConnId, getSavedConnectionContext, onUpdatePreferences]
  );

  const handleActivateTab = useCallback(
    (tb: DatabaseWorkspaceTab) => {
      if (tb.id !== activeTabIdRef.current) {
        setSelectedCell(null);
        setPendingInspectorEdit(null);
        setExportContext(null);
      }
      setActiveTabId(tb.id);
      if (
        tb.connectionId &&
        tb.connectionId !== activeConnId &&
        connections.some((c) => c.id === tb.connectionId)
      ) {
        setInspection(null);
        setActiveDatabase('');
        setActiveSchema('');
        setDatabases([]);
        setSchemas([]);
        setObjects([]);
        setCatalogError(null);
        setConnectionError(null);
        const savedCtx = getSavedConnectionContext(tb.connectionId);
        setActiveConnId(tb.connectionId);
        onUpdatePreferences?.({
          active_connection_id: tb.connectionId,
          selected_database: savedCtx?.database ?? '',
          selected_schema: savedCtx?.schema ?? '',
        });
      }
    },
    [activeConnId, connections, getSavedConnectionContext, onUpdatePreferences]
  );

  const handleSelectDatabase = useCallback(
    (db: string) => {
      setActiveDatabase(db);
      setActiveSchema('');
      setSelectedCell(null);
      setPendingInspectorEdit(null);
      setExportContext(null);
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
      openConnectionSession,
      persistConnectionContext,
      server?.flavor,
      session?.mode,
      session?.session_id,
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
    ]
  );

  const handleReconnectDatabase = useCallback(() => {
    if (!activeConnection || offlineCachedMode) return;
    void openConnectionSession(activeConnection, activeDatabase || undefined, {
      refreshCatalog: true,
    });
  }, [activeConnection, activeDatabase, offlineCachedMode, openConnectionSession]);

  const handleExportPopoverOpenChange = useCallback(
    (open: boolean) => {
      setExportPopoverOpen(open);
      if (open) {
        exportPollDelayRef.current = EXPORT_POLL_INITIAL_MS;
        void refreshExportJobs();
      } else {
        setExportContext(null);
      }
    },
    [refreshExportJobs]
  );

  const handleOpenObjectTab = useCallback(
    (obj: DatabaseCatalogItem, pinned: boolean) => {
      if (!activeConnection) return;
      const targetDb = obj.database || activeDatabase || '';
      const targetSchema = obj.schema || activeSchema || '';
      const targetType = obj.type || 'table';
      const existing = tabs.find(
        (tb) =>
          tb.kind === 'table' &&
          tb.connectionId === activeConnection.id &&
          (tb.database || '') === targetDb &&
          (tb.schema || '') === targetSchema &&
          tb.objectType === targetType &&
          tb.table === obj.name
      );
      if (existing) {
        if (existing.id !== activeTabIdRef.current) {
          setSelectedCell(null);
          setPendingInspectorEdit(null);
          setExportContext(null);
        }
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
        database: targetDb || undefined,
        schema: targetSchema || undefined,
        table: obj.name,
        objectType: targetType,
        subView: 'data',
      };

      setSelectedCell(null);
      setPendingInspectorEdit(null);
      setExportContext(null);
      setTabs((prev) => {
        if (!pinned) {
          const previewIdx = prev.findIndex(
            (tb) => tb.kind === 'table' && !tb.pinned && tb.connectionId === activeConnection.id
          );
          if (previewIdx >= 0 && !dirtyTabIds.has(prev[previewIdx].id)) {
            const next = [...prev];
            next[previewIdx] = newTab;
            return next;
          }
        }
        return appendTabWithCap(prev, newTab, dirtyTabIds, activeTabIdRef.current);
      });
      setActiveTabId(newTab.id);
    },
    [activeConnection, activeDatabase, activeSchema, dirtyTabIds, tabs]
  );

  const handleOpenNewQueryTab = useCallback(
    (
      initialSql?: string,
      title?: string,
      savedQueryId?: string,
      historyEntry?: DatabaseHistoryEntry
    ) => {
      const connId =
        historyEntry?.connection_id || activeConnection?.id || connections[0]?.id || '';
      const targetConn = connections.find((c) => c.id === connId) ?? activeConnection ?? null;
      const effectiveSql =
        initialSql !== undefined
          ? initialSql
          : targetConn
            ? getEngineMeta(targetConn.engine).defaultSql
            : '';
      const num = queryCounterRef.current++;
      const tab: DatabaseWorkspaceTab = {
        id: `qry-${Date.now()}-${num}`,
        kind: 'query',
        title: title || t('db.query_tab_default', { index: num }),
        pinned: true,
        connectionId: connId,
        database: activeDatabase || undefined,
        schema: activeSchema || undefined,
        sql: effectiveSql,
        savedQueryId,
        initialHistoryEntry: historyEntry,
      };
      setSelectedCell(null);
      setPendingInspectorEdit(null);
      setExportContext(null);
      setTabs((prev) => appendTabWithCap(prev, tab, dirtyTabIds, activeTabIdRef.current));
      setActiveTabId(tab.id);
      if (connId && connId !== activeConnId && connections.some((c) => c.id === connId)) {
        setInspection(null);
        setActiveDatabase('');
        setActiveSchema('');
        setDatabases([]);
        setSchemas([]);
        setObjects([]);
        setCatalogError(null);
        setConnectionError(null);
        const savedCtx = getSavedConnectionContext(connId);
        setActiveConnId(connId);
        onUpdatePreferences?.({
          active_connection_id: connId,
          selected_database: savedCtx?.database ?? '',
          selected_schema: savedCtx?.schema ?? '',
        });
      }
    },
    [
      activeConnId,
      activeConnection,
      activeDatabase,
      activeSchema,
      connections,
      dirtyTabIds,
      getSavedConnectionContext,
      onUpdatePreferences,
      t,
    ]
  );

  const commitCloseTab = useCallback(
    (tabId: string) => {
      setTabs((prev) => {
        const idx = prev.findIndex((tb) => tb.id === tabId);
        const next = prev.filter((tb) => tb.id !== tabId);
        if (activeTabId === tabId) {
          const sameConnTabs = activeConnId
            ? next.filter((tb) => tb.connectionId === activeConnId)
            : next;
          const fallback =
            (sameConnTabs.length > 0
              ? (sameConnTabs[Math.min(Math.max(0, idx - 1), sameConnTabs.length - 1)] ??
                sameConnTabs[0])
              : null) ?? null;
          setActiveTabId(fallback?.id ?? null);
          setSelectedCell(null);
          setPendingInspectorEdit(null);
          setExportContext(null);
        }
        return next;
      });
      setStagedByTab((prev) => {
        if (!(tabId in prev)) return prev;
        const copy = { ...prev };
        delete copy[tabId];
        return copy;
      });
      setFailedMutationIdByTab((prev) => {
        if (!(tabId in prev)) return prev;
        const copy = { ...prev };
        delete copy[tabId];
        return copy;
      });
      setTableEditableByTab((prev) => {
        if (!(tabId in prev)) return prev;
        const copy = { ...prev };
        delete copy[tabId];
        return copy;
      });
    },
    [activeConnId, activeTabId]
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

  const handleCloseCleanTabs = useCallback(
    (keepTabId?: string | null) => {
      const currentTabs = tabsRef.current;
      const toRemove = new Set<string>();
      let keptDirtyCount = 0;
      for (const tb of currentTabs) {
        if (keepTabId && tb.id === keepTabId) continue;
        if (dirtyTabIds.has(tb.id)) {
          keptDirtyCount++;
          continue;
        }
        toRemove.add(tb.id);
      }
      if (toRemove.size > 0) {
        setTabs((prev) => {
          const next = prev.filter((tb) => !toRemove.has(tb.id));
          if (activeTabIdRef.current && toRemove.has(activeTabIdRef.current)) {
            setActiveTabId(
              keepTabId && next.some((tb) => tb.id === keepTabId)
                ? keepTabId
                : (next[0]?.id ?? null)
            );
            setSelectedCell(null);
            setPendingInspectorEdit(null);
            setExportContext(null);
          }
          return next;
        });
        setFailedMutationIdByTab((prev) => {
          const copy = { ...prev };
          for (const id of toRemove) delete copy[id];
          return copy;
        });
        setTableEditableByTab((prev) => {
          const copy = { ...prev };
          for (const id of toRemove) delete copy[id];
          return copy;
        });
      }
      if (keptDirtyCount > 0) {
        pushToast(t('db.toast_dirty_tabs_kept', { count: keptDirtyCount }), 'info');
      }
    },
    [dirtyTabIds, t]
  );

  const handleSessionUpdated = useCallback((connId: string, nextSession: DatabaseSession) => {
    if (!connId || connId !== activeConnIdRef.current) return;
    setSessionEntry({ connId, session: nextSession });
    if (nextSession.session_id) {
      activeSessionRef.current = {
        connId,
        sessionId: nextSession.session_id,
        mode: nextSession.mode,
      };
    }
    if (nextSession.transaction !== 'failed') {
      setConnectionError(null);
    }
  }, []);

  const handleTransactionOp = useCallback(
    async (op: 'begin' | 'commit' | 'rollback') => {
      if (!activeConnection || !session || txBusy || offlineCachedMode) return;
      const seq = connSwitchSeqRef.current;
      const targetConnId = activeConnection.id;
      const targetSessionId = session.session_id;
      setTxBusy(true);
      try {
        const res = await api.databaseTransaction(site.id, targetConnId, {
          op,
          session_id: targetSessionId,
          read_only: activeConnection.read_only,
        });
        if (
          seq !== connSwitchSeqRef.current ||
          activeSessionRef.current?.connId !== targetConnId ||
          (targetSessionId && activeSessionRef.current?.sessionId !== targetSessionId)
        ) {
          return;
        }
        if (res.session) {
          setSessionEntry({ connId: targetConnId, session: res.session });
          if (res.session.session_id) {
            activeSessionRef.current = {
              connId: targetConnId,
              sessionId: res.session.session_id,
              mode: res.session.mode,
            };
          }
        }
        if (
          op === 'commit' &&
          (res.ok === false ||
            res.committed === false ||
            res.outcome === 'rolled_back' ||
            Boolean(res.error_code) ||
            res.session?.transaction === 'failed')
        ) {
          pushToast(res.error_message || t('db.toast_tx_commit_rolled_back'), 'error', 4800);
          return;
        }
        if (res.ok === false || res.error_code) {
          pushToast(res.error_message || formatErrorHint(res.error_code), 'error', 4500);
          return;
        }
        setConnectionError(null);
        pushToast(
          op === 'begin'
            ? t('db.toast_tx_started')
            : op === 'commit'
              ? t('db.toast_tx_committed')
              : t('db.toast_tx_rolled_back'),
          'success'
        );
      } catch (err) {
        if (seq !== connSwitchSeqRef.current) return;
        pushToast(formatErrorHint(err), 'error', 4500);
        handleChildConnectionError(err);
      } finally {
        setTxBusy(false);
      }
    },
    [activeConnection, handleChildConnectionError, offlineCachedMode, session, site.id, t, txBusy]
  );

  const handleInspectDrivers = useCallback(
    async (overrideConn?: DatabaseConnection) => {
      if (offlineCachedMode) return;
      const targetConn = overrideConn ?? activeConnection;
      const targetConnId = targetConn?.id ?? null;
      const inspectSeq = ++inspectSeqRef.current;
      setInspectingDrivers(true);
      try {
        const res = await api.inspectDatabaseDrivers(site.id, {
          engine: targetConn?.engine,
          connection_id: targetConn?.id,
          libs: targetConn?.java?.driver_libs,
        });
        if (
          !mountedRef.current ||
          inspectSeq !== inspectSeqRef.current ||
          (targetConnId && targetConnId !== activeConnIdRef.current)
        ) {
          return;
        }
        setInspection(res.inspection);
      } catch (err) {
        if (inspectSeq !== inspectSeqRef.current) return;
        pushToast(formatErrorHint(err), 'error');
      } finally {
        if (mountedRef.current && inspectSeq === inspectSeqRef.current) {
          setInspectingDrivers(false);
        }
      }
    },
    [activeConnection, offlineCachedMode, site.id]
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

  // Pointer drag resizing for left sidebar & right inspector with full pointercancel/blur/unmount cleanup
  const startSidebarResize = useCallback(
    (e: React.PointerEvent<HTMLDivElement>) => {
      e.preventDefault();
      dragCleanupRef.current?.();
      const startX = e.clientX;
      const startW = sidebarWidth;
      let latest = startW;
      let finished = false;
      const onMove = (ev: PointerEvent) => {
        latest = Math.max(180, Math.min(420, startW + (ev.clientX - startX)));
        setSidebarWidth(latest);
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
    [onUpdatePreferences, sidebarWidth]
  );

  const startInspectorResize = useCallback(
    (e: React.PointerEvent<HTMLDivElement>) => {
      e.preventDefault();
      dragCleanupRef.current?.();
      const startX = e.clientX;
      const startW = inspectorWidth;
      let latest = startW;
      let finished = false;
      const onMove = (ev: PointerEvent) => {
        latest = Math.max(240, Math.min(520, startW - (ev.clientX - startX)));
        setInspectorWidth(latest);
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
        disconnected={Boolean(
          !offlineCachedMode && activeConnection && !connecting && (!session || connectionError)
        )}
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
        onExportPopoverOpenChange={handleExportPopoverOpenChange}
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
                    database:
                      activeTab && activeTab.connectionId === activeConnection.id
                        ? activeTab.database || activeDatabase || undefined
                        : activeDatabase || undefined,
                    schema:
                      activeTab && activeTab.connectionId === activeConnection.id
                        ? activeTab.schema || activeSchema || undefined
                        : activeSchema || undefined,
                    table:
                      activeTab?.kind === 'table' && activeTab.connectionId === activeConnection.id
                        ? activeTab.table
                        : undefined,
                    sourceSql:
                      activeTab?.kind === 'query' && activeTab.connectionId === activeConnection.id
                        ? activeTab.sql
                        : undefined,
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
              activeSchema,
              { refresh: true, isStateful: session?.mode === 'stateful' }
            );
          }
        }}
        onReconnectDatabase={handleReconnectDatabase}
        onToggleSidebar={() => {
          setSidebarOpen((v) => {
            const next = !v;
            onUpdatePreferences?.({ sidebar_open: next });
            return next;
          });
        }}
        onToggleInspector={() => {
          cancelDeferredInspectorOpen();
          setInspectorOpen((v) => {
            const next = !v;
            onUpdatePreferences?.({ inspector_open: next });
            return next;
          });
        }}
        onOpenQuickJump={() => setQuickJumpOpen(true)}
        onOpenSiteInspector={() => setSiteInspectorOpen(true)}
        onOpenDiagnostics={() => {
          setInspectorOpen(true);
          setInspectorTab('diagnostics');
          void handleInspectDrivers();
        }}
        onTransactionOp={(op) => void handleTransactionOp(op)}
      />

      {connections.length === 0 &&
      history.length === 0 &&
      savedQueries.length === 0 &&
      tabs.length === 0 ? (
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
                      label: t('db.discover_site_databases'),
                      onClick: () => setSiteInspectorOpen(true),
                      variant: 'primary',
                      icon: Radar01Icon,
                      disabled: offlineCachedMode,
                      testId: 'db-empty-discover-btn',
                    },
                    {
                      label: t('db.new_connection'),
                      onClick: () => {
                        setEditingConn(null);
                        setConnInitialDraft(null);
                        setConnDialogOpen(true);
                      },
                      variant: 'secondary',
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
                    className="size-4 text-status-warn"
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
                catalogError={catalogError}
                connectionError={connectionError && !session ? connectionError : null}
                objects={objects}
                savedQueries={savedQueries}
                history={history}
                activeObjectName={activeTab?.kind === 'table' ? activeTab.table : undefined}
                offlineCachedMode={offlineCachedMode}
                onRetryCatalog={() => {
                  if (activeConnection) {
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
                  }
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
            <ScrollArea
              orientation="horizontal"
              variant="compact"
              data-testid="db-tab-strip"
              className="h-9 shrink-0 border-b border-border bg-muted/20"
              viewportClassName="flex h-full items-center gap-1 px-2"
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
                      onClick={() => handleActivateTab(tb)}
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
                          className="size-2 shrink-0 rounded-full bg-status-warn"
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

              {tabs.length > 0 && (
                <DropdownMenu>
                  <DropdownMenuTrigger
                    render={
                      <Button
                        type="button"
                        size="icon-xs"
                        variant="ghost"
                        aria-label={t('db.tabs_actions_aria')}
                        data-testid="db-tabs-actions-btn"
                        className="ml-auto shrink-0"
                      />
                    }
                  >
                    <HugeiconsIcon icon={ArrowDown01Icon} strokeWidth={2} />
                  </DropdownMenuTrigger>
                  <DropdownMenuContent align="end" data-testid="db-tabs-actions-menu">
                    {activeTabId && tabs.length > 1 && (
                      <DropdownMenuItem
                        data-testid="db-close-other-tabs-btn"
                        onClick={() => handleCloseCleanTabs(activeTabId)}
                      >
                        {t('db.close_other_tabs')}
                      </DropdownMenuItem>
                    )}
                    <DropdownMenuItem
                      data-testid="db-close-all-tabs-btn"
                      onClick={() => handleCloseCleanTabs(null)}
                    >
                      {t('db.close_all_tabs')}
                    </DropdownMenuItem>
                  </DropdownMenuContent>
                </DropdownMenu>
              )}
            </ScrollArea>

            {/* Persistent Connection Error Banner when no active session is open */}
            {connectionError &&
              !session &&
              activeConnection &&
              !connecting &&
              !offlineCachedMode && (
                <div
                  className="flex shrink-0 flex-col gap-3 border-b border-border bg-background p-4"
                  data-testid="db-connection-error-banner"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center gap-2 text-xs">
                      <Badge variant="secondary" className="h-5 px-2 font-mono text-3xs">
                        <span>{getEngineMeta(activeConnection.engine).shortLabel}</span>
                      </Badge>
                      <span className="font-medium text-foreground">{activeConnection.name}</span>
                      <span className="font-mono text-muted-foreground">
                        {formatConnectionSummary(activeConnection)}
                      </span>
                    </div>
                    <div className="flex items-center gap-2">
                      <Button
                        type="button"
                        size="xs"
                        variant="default"
                        data-testid="db-workspace-reconnect-btn"
                        onClick={handleReconnectDatabase}
                      >
                        <HugeiconsIcon
                          icon={RefreshIcon}
                          strokeWidth={2}
                          data-icon="inline-start"
                        />
                        {t('db.reconnect_database')}
                      </Button>
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        data-testid="db-workspace-edit-conn-btn"
                        onClick={() => {
                          setEditingConn(activeConnection);
                          setConnInitialDraft(null);
                          setConnDialogOpen(true);
                        }}
                      >
                        <HugeiconsIcon
                          icon={PencilEdit01Icon}
                          strokeWidth={2}
                          data-icon="inline-start"
                        />
                        {t('db.edit_connection')}
                      </Button>
                    </div>
                  </div>
                  <ErrorFeedbackPanel error={connectionError} showTechnicalDetails />
                </div>
              )}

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
                  onChangeStagedMutations={(updater) => {
                    const targetTabId = activeTab.id;
                    setStagedByTab((prev) => {
                      const cur = prev[targetTabId] ?? EMPTY_STAGED_MUTATIONS;
                      const next = typeof updater === 'function' ? updater(cur) : updater;
                      if (next.length === 0) {
                        if (!(targetTabId in prev)) return prev;
                        const copy = { ...prev };
                        delete copy[targetTabId];
                        return copy;
                      }
                      return { ...prev, [targetTabId]: next };
                    });
                  }}
                  onChangeFailedMutationId={(id) => {
                    const targetTabId = activeTab.id;
                    setFailedMutationIdByTab((prev) => {
                      if (id === null) {
                        if (!(targetTabId in prev)) return prev;
                        const copy = { ...prev };
                        delete copy[targetTabId];
                        return copy;
                      }
                      return { ...prev, [targetTabId]: id };
                    });
                  }}
                  onEditabilityChange={(canEdit) => {
                    const targetTabId = activeTab.id;
                    setTableEditableByTab((prev) =>
                      prev[targetTabId] === canEdit ? prev : { ...prev, [targetTabId]: canEdit }
                    );
                  }}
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
                      connectionId: activeTabConnection.id,
                      database: activeTab.database,
                      schema: activeTab.schema,
                      table,
                      sourceSql,
                    });
                    handleExportPopoverOpenChange(true);
                  }}
                  onSelectCell={handleSelectGridCell}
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
                    activeTabConnection && activeTabConnection.id === activeConnId ? session : null
                  }
                  capabilities={
                    activeTabConnection && activeTabConnection.id === activeConnId
                      ? capabilities
                      : null
                  }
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
                    setExportContext({
                      connectionId: activeTabConnection.id,
                      database: activeTab.database || activeDatabase || undefined,
                      schema: activeTab.schema || activeSchema || undefined,
                      sourceSql,
                    });
                    handleExportPopoverOpenChange(true);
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
                  selectedCell?.tabId === activeTab.id &&
                  tableEditableByTab[activeTab.id] === true
                }
                offlineCachedMode={offlineCachedMode}
                transfers={transfers}
                onChangeTab={setInspectorTab}
                onEditField={
                  selectedCell &&
                  activeTab?.kind === 'table' &&
                  selectedCell.tabId === activeTab.id &&
                  tableEditableByTab[activeTab.id]
                    ? (colName, nextValue) => {
                        setPendingInspectorEdit({
                          nonce: Date.now(),
                          tabId: activeTab.id,
                          rowKey: selectedCell.rowKey,
                          rowIndex: selectedCell.rowIndex,
                          mutationId: selectedCell.mutationId,
                          colName,
                          value: nextValue,
                        });
                        setSelectedCell((prev) =>
                          prev && prev.tabId === activeTab.id
                            ? {
                                ...prev,
                                value: prev.column.name === colName ? nextValue : prev.value,
                                row: { ...prev.row, [colName]: nextValue },
                              }
                            : prev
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
                    await handleInspectDrivers(updated.connection);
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
        onOpenChange={(nextOpen) => {
          setConnDialogOpen(nextOpen);
          if (!nextOpen) {
            setConnInitialDraft(null);
          }
        }}
        site={site}
        editing={editingConn}
        initialDraft={connInitialDraft}
        discoveredEndpoints={discoveredEndpoints}
        offlineCachedMode={offlineCachedMode}
        onOpenSiteInspector={() => setSiteInspectorOpen(true)}
        onSaved={(saved) => {
          setConnections((prev) => {
            const exists = prev.some((c) => c.id === saved.id);
            return exists ? prev.map((c) => (c.id === saved.id ? saved : c)) : [saved, ...prev];
          });
          if (saved.id !== activeConnId) {
            setSelectedCell(null);
            setPendingInspectorEdit(null);
            setExportContext(null);
            setInspection(null);
            setActiveDatabase('');
            setActiveSchema('');
            setDatabases([]);
            setSchemas([]);
            setObjects([]);
            setCatalogError(null);
            setConnectionError(null);
            const curTab = tabsRef.current.find((tb) => tb.id === activeTabIdRef.current);
            if (curTab && curTab.connectionId !== saved.id) {
              const nextTab =
                tabsRef.current.find((tb) => tb.connectionId === saved.id && tb.kind === 'query') ??
                null;
              setActiveTabId(nextTab?.id ?? null);
            }
          }
          const savedCtx = getSavedConnectionContext(saved.id);
          setActiveConnId(saved.id);
          onUpdatePreferences?.({
            active_connection_id: saved.id,
            selected_database: savedCtx?.database ?? '',
            selected_schema: savedCtx?.schema ?? '',
          });
        }}
        onDeleted={(deletedId) => {
          if (activeSessionRef.current?.connId === deletedId) {
            closeActiveSessionIfStateful();
          }
          const removedTabIds = new Set(
            tabsRef.current.filter((tb) => tb.connectionId === deletedId).map((tb) => tb.id)
          );
          setConnections((prev) => {
            const next = prev.filter((c) => c.id !== deletedId);
            if (activeConnId === deletedId) {
              setActiveConnId(next[0]?.id ?? null);
            }
            return next;
          });
          setTabs((prev) => {
            const next = prev.filter((tb) => tb.connectionId !== deletedId);
            if (activeTabIdRef.current && removedTabIds.has(activeTabIdRef.current)) {
              setActiveTabId(next[0]?.id ?? null);
              setSelectedCell(null);
              setPendingInspectorEdit(null);
              setExportContext(null);
            }
            return next;
          });
          if (removedTabIds.size > 0) {
            setStagedByTab((prev) => {
              const copy = { ...prev };
              for (const id of removedTabIds) delete copy[id];
              return copy;
            });
            setFailedMutationIdByTab((prev) => {
              const copy = { ...prev };
              for (const id of removedTabIds) delete copy[id];
              return copy;
            });
            setTableEditableByTab((prev) => {
              const copy = { ...prev };
              for (const id of removedTabIds) delete copy[id];
              return copy;
            });
          }
        }}
        onJumpDriverDiagnostics={() => {
          setInspectorOpen(true);
          setInspectorTab('diagnostics');
          void handleInspectDrivers();
        }}
      />

      <DatabaseSiteInspectorDialog
        open={siteInspectorOpen}
        onOpenChange={setSiteInspectorOpen}
        site={site}
        existingConnections={connections}
        offlineCachedMode={offlineCachedMode}
        onConnectionCreated={(saved, selectAndConnect) => {
          setConnections((prev) => {
            const exists = prev.some((c) => c.id === saved.id);
            return exists ? prev.map((c) => (c.id === saved.id ? saved : c)) : [saved, ...prev];
          });
          if (selectAndConnect) {
            handleSelectConnection(saved.id);
          }
        }}
        onSelectConnection={handleSelectConnection}
        onEditCandidate={(draft) => {
          setEditingConn(null);
          setConnInitialDraft(draft);
          setConnDialogOpen(true);
        }}
        onCreateManual={() => {
          setEditingConn(null);
          setConnInitialDraft(null);
          setConnDialogOpen(true);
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
