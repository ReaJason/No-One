import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Add01Icon, CodeIcon, Download01Icon, RefreshIcon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, ApiError, classifyError, formatErrorHint, type AppError } from '@/api';
import { DatabaseDataGrid, type SelectedGridCell } from '@/components/database/DatabaseDataGrid';
import { DatabaseFilterBar } from '@/components/database/DatabaseFilterBar';
import { DatabaseStagedChangesBar } from '@/components/database/DatabaseStagedChangesBar';
import { DatabaseStructureView } from '@/components/database/DatabaseStructureView';
import {
  applyOptimisticCommitToResult,
  mergeStagedCellEdit,
  mergeStagedInsertEdit,
  type FlushedInlineEdit,
} from '@/components/database/databaseTabHelpers';
import {
  buildTableBrowseSql,
  buildTableExportSql,
  coerceRecordByColumnTypes,
  serializeRowKey,
} from '@/components/database/dbUtils';
import {
  createEmptyCatalogLoadedState,
  nextLoadedStateOnRefresh,
  planTableCatalogActions,
  shouldFetchIndexesFallbackForDataView,
  type TableCatalogAction,
  type TableCatalogLoadedState,
  type TableSubView,
} from '@/components/database/tableCatalogPlan';
import { ErrorFeedbackPanel } from '@/components/ErrorFeedbackPanel';
import { Button } from '@/components/ui/button';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { pushToast } from '@/components/ui/toast';
import { useI18n } from '@/lib/i18n';
import type {
  DatabaseCapabilities,
  DatabaseCellValue,
  DatabaseColumnMeta,
  DatabaseConnection,
  DatabaseConstraintMeta,
  DatabaseFilterCondition,
  DatabaseIndexMeta,
  DatabaseMutationOp,
  DatabaseResult,
  DatabaseStagedMutation,
  DatabaseTriggerMeta,
} from '@/types';

const RECONNECTABLE_DB_ERROR_CODES = new Set([
  'connection_lost',
  'connect_failed',
  'session_not_found',
  'session_expired',
  'worker_affinity_lost',
  'transaction_state_error',
]);

const BUSY_RETRY_DELAYS_MS = [150, 350] as const;

function isSessionBusyError(err: unknown): boolean {
  return (
    err instanceof ApiError &&
    err.status === 409 &&
    err.code === 'transaction_state_error' &&
    /another statement is currently executing/i.test(err.message)
  );
}

function sleepAbortable(ms: number, signal?: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    if (signal?.aborted) {
      resolve();
      return;
    }
    const timer = window.setTimeout(() => {
      signal?.removeEventListener('abort', onAbort);
      resolve();
    }, ms);
    const onAbort = () => {
      window.clearTimeout(timer);
      resolve();
    };
    signal?.addEventListener('abort', onAbort, { once: true });
  });
}

async function withSessionBusyRetry<T>(fn: () => Promise<T>, signal?: AbortSignal): Promise<T> {
  let attempt = 0;
  for (;;) {
    try {
      return await fn();
    } catch (err) {
      if (signal?.aborted || !isSessionBusyError(err) || attempt >= BUSY_RETRY_DELAYS_MS.length) {
        throw err;
      }
      const delay = BUSY_RETRY_DELAYS_MS[attempt++];
      await sleepAbortable(delay, signal);
      if (signal?.aborted) {
        throw err;
      }
    }
  }
}

interface SharedTableQueryEntry {
  promise: Promise<{ result: DatabaseResult }>;
  controller: AbortController;
  refs: number;
  abortTimer: number | null;
}

const inFlightTableQueries = new Map<string, SharedTableQueryEntry>();

interface Props {
  tabId: string;
  tabConnectionId: string;
  siteId: string;
  connection: DatabaseConnection;
  sessionId?: string;
  connecting?: boolean;
  capabilities: DatabaseCapabilities | null;
  database?: string;
  schema?: string;
  table: string;
  objectType: string;
  subView: 'data' | 'structure' | 'ddl';
  pageSize: number;
  offlineCachedMode: boolean;
  stagedMutations: DatabaseStagedMutation[];
  failedMutationId: string | null;
  onChangeStagedMutations: React.Dispatch<React.SetStateAction<DatabaseStagedMutation[]>>;
  onChangeFailedMutationId: (id: string | null) => void;
  onEditabilityChange?: (canEdit: boolean) => void;
  onChangeSubView: (view: 'data' | 'structure' | 'ddl') => void;
  onPinTab: () => void;
  onOpenSqlInQueryTab: (sql: string) => void;
  onRequestExport: (sql: string, table: string) => void;
  onSelectCell: (cell: SelectedGridCell | null) => void;
  onSyncSelectedCell?: (tabId: string, cell: SelectedGridCell | null) => void;
  onCellDoubleClick?: () => void;
  onAuthOrDriverError?: (err: unknown) => void;
  onConnectionError?: (err: unknown) => void;
  onReconnectDatabase?: () => void;
  pendingInspectorEdit?: {
    nonce: number;
    tabId: string;
    rowKey?: string;
    rowIndex: number;
    mutationId?: string;
    colName: string;
    value: DatabaseCellValue;
  } | null;
}

export const DatabaseTableTab: React.FC<Props> = ({
  tabId,
  tabConnectionId,
  siteId,
  connection,
  sessionId,
  connecting = false,
  capabilities,
  database,
  schema,
  table,
  objectType,
  subView,
  pageSize,
  offlineCachedMode,
  stagedMutations,
  failedMutationId,
  onChangeStagedMutations,
  onChangeFailedMutationId,
  onEditabilityChange,
  onChangeSubView,
  onPinTab,
  onOpenSqlInQueryTab,
  onRequestExport,
  onSelectCell,
  onSyncSelectedCell,
  onCellDoubleClick,
  onAuthOrDriverError,
  onConnectionError,
  onReconnectDatabase,
  pendingInspectorEdit,
}) => {
  const { t, locale } = useI18n();
  const [filters, setFilters] = useState<DatabaseFilterCondition[]>([]);
  const [appliedFilterCount, setAppliedFilterCount] = useState(0);
  const [rawWhereMode, setRawWhereMode] = useState(false);
  const [rawWhere, setRawWhere] = useState('');
  const [sortColumn, setSortColumn] = useState<string | undefined>(undefined);
  const [sortDirection, setSortDirection] = useState<'asc' | 'desc'>('asc');

  const [dataLoading, setDataLoading] = useState(false);
  const [result, setResult] = useState<DatabaseResult | null>(null);
  const [dataError, setDataError] = useState<AppError | null>(null);
  const [statelessHasMore, setStatelessHasMore] = useState(false);

  const [structLoading, setStructLoading] = useState(false);
  const [structColumns, setStructColumns] = useState<DatabaseColumnMeta[]>([]);
  const [structIndexes, setStructIndexes] = useState<DatabaseIndexMeta[]>([]);
  const [structConstraints, setStructConstraints] = useState<DatabaseConstraintMeta[]>([]);
  const [structTriggers, setStructTriggers] = useState<DatabaseTriggerMeta[]>([]);
  const [ddlText, setDdlText] = useState('');
  const [structError, setStructError] = useState<AppError | null>(null);
  const [ddlError, setDdlError] = useState<AppError | null>(null);

  const [submitting, setSubmitting] = useState(false);
  const [selectedRowKey, setSelectedRowKey] = useState<string | null>(null);
  const [selectedRowIdx, setSelectedRowIdx] = useState<number | null>(null);
  const [selectedColIdx, setSelectedColIdx] = useState<number | null>(null);

  const flushPendingEditRef = useRef<(() => FlushedInlineEdit | null) | null>(null);
  const stagedMutationsRef = useRef(stagedMutations);
  stagedMutationsRef.current = stagedMutations;
  const selectedCellPosRef = useRef<{
    rowKey: string | null;
    rowIndex: number | null;
    colIndex: number | null;
  }>({ rowKey: null, rowIndex: null, colIndex: null });

  const dataAbortRef = useRef<AbortController | null>(null);
  const fetchAbortRef = useRef<AbortController | null>(null);
  const dataSeqRef = useRef(0);
  const structAbortRef = useRef<AbortController | null>(null);
  const structSeqRef = useRef(0);
  const submittingRef = useRef(false);
  const openCursorIdsRef = useRef<Set<string>>(new Set());
  const cursorOwnerRef = useRef<{ connId: string; sessionId?: string }>({
    connId: connection.id,
    sessionId,
  });
  const tableIdentityKeyRef = useRef(`${connection.id}|${database || ''}|${schema || ''}|${table}`);
  const loadedCatalogRef = useRef<TableCatalogLoadedState>(createEmptyCatalogLoadedState());
  const subViewRef = useRef<TableSubView>(subView);
  subViewRef.current = subView;
  const initialDataKeyRef = useRef<string | null>(null);
  const dataLoadingRef = useRef(false);

  const closeTrackedCursors = useCallback(
    (overrideOwner?: { connId: string; sessionId?: string }) => {
      const owner = overrideOwner ?? cursorOwnerRef.current;
      const cursors = Array.from(openCursorIdsRef.current);
      openCursorIdsRef.current.clear();
      if (!owner.connId || cursors.length === 0) return;
      for (const cursorId of cursors) {
        void api
          .closeDatabaseCursor(siteId, owner.connId, {
            session_id: owner.sessionId,
            cursor_id: cursorId,
          })
          .catch(() => {});
      }
    },
    [siteId]
  );

  // Close stale cursors and invalidate pagination whenever connection or session changes
  useEffect(() => {
    const prevOwner = cursorOwnerRef.current;
    if (prevOwner.connId !== connection.id || prevOwner.sessionId !== sessionId) {
      closeTrackedCursors(prevOwner);
      cursorOwnerRef.current = { connId: connection.id, sessionId };
      setResult((prev) => (prev ? { ...prev, cursor_id: undefined, has_more: false } : prev));
    }
  }, [closeTrackedCursors, connection.id, sessionId]);

  useEffect(() => {
    return () => {
      closeTrackedCursors();
    };
  }, [closeTrackedCursors]);

  // Reset metadata when navigating to a different table/schema/database/connection
  useEffect(() => {
    const nextKey = `${connection.id}|${database || ''}|${schema || ''}|${table}`;
    if (tableIdentityKeyRef.current !== nextKey) {
      tableIdentityKeyRef.current = nextKey;
      loadedCatalogRef.current = createEmptyCatalogLoadedState();
      initialDataKeyRef.current = null;
      setStructColumns([]);
      setStructIndexes([]);
      setStructConstraints([]);
      setStructTriggers([]);
      setDdlText('');
      setStructError(null);
      setDdlError(null);
      setAppliedFilterCount(0);
    }
  }, [connection.id, database, schema, table]);

  const isConnectionBound = tabConnectionId === connection.id;
  const useCursorPagination = Boolean(capabilities?.cursors && sessionId);

  const browseSql = useMemo(
    () =>
      buildTableBrowseSql({
        engine: connection.engine,
        database,
        schema,
        table,
        filters,
        rawWhere: rawWhereMode ? rawWhere : '',
        sortColumn,
        sortDirection,
        limit: pageSize,
        unlimited: useCursorPagination,
      }),
    [
      connection.engine,
      database,
      filters,
      pageSize,
      rawWhere,
      rawWhereMode,
      schema,
      sortColumn,
      sortDirection,
      table,
      useCursorPagination,
    ]
  );

  const exportSql = useMemo(
    () =>
      buildTableExportSql({
        engine: connection.engine,
        database,
        schema,
        table,
        filters,
        rawWhere: rawWhereMode ? rawWhere : '',
        sortColumn,
        sortDirection,
      }),
    [
      connection.engine,
      database,
      filters,
      rawWhere,
      rawWhereMode,
      schema,
      sortColumn,
      sortDirection,
      table,
    ]
  );

  // Merge primary key / type metadata from structure into result columns
  const enrichedColumns = useMemo<DatabaseColumnMeta[]>(() => {
    const baseCols = result?.columns ?? [];
    if (baseCols.length === 0) return structColumns;
    const byName = new Map(structColumns.map((c) => [c.name.toLowerCase(), c]));
    return baseCols.map((col) => {
      const meta = byName.get(col.name.toLowerCase());
      if (!meta) return col;
      const mergedKind = col.kind && col.kind !== 'unknown' ? col.kind : (meta.kind ?? col.kind);
      return {
        ...col,
        kind: mergedKind,
        native_type: col.native_type || meta.native_type,
        primary_key: col.primary_key ?? meta.primary_key,
        foreign_key: col.foreign_key ?? meta.foreign_key,
        auto_increment: col.auto_increment ?? meta.auto_increment,
        default_value: col.default_value ?? meta.default_value,
        comment: col.comment ?? meta.comment,
      };
    });
  }, [result?.columns, structColumns]);

  const columnTypesMap = useMemo<Record<string, string>>(() => {
    const map: Record<string, string> = {};
    for (const col of structColumns) {
      if (col.name && col.kind && col.kind !== 'unknown') {
        map[col.name] = col.kind;
      }
    }
    const structByLower = new Map(structColumns.map((c) => [c.name.toLowerCase(), c]));
    for (const col of result?.columns ?? []) {
      if (!col.name) continue;
      if (col.kind && col.kind !== 'unknown') {
        map[col.name] = col.kind;
      } else {
        const meta = structByLower.get(col.name.toLowerCase());
        if (meta?.kind && meta.kind !== 'unknown') {
          map[col.name] = meta.kind;
        } else if (col.kind && !map[col.name]) {
          map[col.name] = col.kind;
        }
      }
    }
    return map;
  }, [result?.columns, structColumns]);

  const primaryKeyColumns = useMemo(() => {
    const pkCols = enrichedColumns.filter((c) => c.primary_key).map((c) => c.name);
    if (pkCols.length > 0) return pkCols;
    const uniqueIdx = structIndexes.find((idx) => idx.primary || idx.unique);
    if (uniqueIdx?.columns?.length) return uniqueIdx.columns;
    return [];
  }, [enrichedColumns, structIndexes]);

  const pkColumnIndices = useMemo(() => {
    const map: Array<{ name: string; index: number }> = [];
    for (const pk of primaryKeyColumns) {
      const idx = enrichedColumns.findIndex((c) => c.name === pk);
      if (idx >= 0) {
        map.push({ name: pk, index: idx });
      }
    }
    return map;
  }, [enrichedColumns, primaryKeyColumns]);

  const rowKeys = useMemo(() => {
    const rows = result?.rows ?? [];
    if (pkColumnIndices.length === 0) return rows.map(() => '');
    return rows.map((row) => {
      const keys: Record<string, DatabaseCellValue> = {};
      for (const { name, index } of pkColumnIndices) {
        keys[name] = row[index] ?? null;
      }
      return serializeRowKey(keys);
    });
  }, [pkColumnIndices, result?.rows]);

  const canEditRows =
    isConnectionBound &&
    !offlineCachedMode &&
    !connection.read_only &&
    objectType === 'table' &&
    capabilities?.structured_mutate !== false &&
    primaryKeyColumns.length > 0;

  useEffect(() => {
    onEditabilityChange?.(canEditRows && !submitting);
  }, [canEditRows, onEditabilityChange, submitting]);

  const loadData = useCallback(
    async (
      sqlToRun: string,
      opts?: { onError?: () => void; dedupeInitial?: boolean }
    ): Promise<boolean> => {
      if (offlineCachedMode || !isConnectionBound) return false;
      dataAbortRef.current?.abort();
      fetchAbortRef.current?.abort();
      closeTrackedCursors();
      const ctrl = new AbortController();
      dataAbortRef.current = ctrl;
      const seq = ++dataSeqRef.current;
      dataLoadingRef.current = true;
      setDataLoading(true);
      setDataError(null);

      const dedupeKey = opts?.dedupeInitial
        ? `${siteId}|${connection.id}|${sessionId || ''}|${database || ''}|${schema || ''}|${table}|${sqlToRun}`
        : null;

      let sharedEntry: SharedTableQueryEntry | null = null;
      try {
        let res: { result: DatabaseResult };
        if (dedupeKey) {
          const existing = inFlightTableQueries.get(dedupeKey);
          if (existing) {
            sharedEntry = existing;
            if (existing.abortTimer !== null) {
              window.clearTimeout(existing.abortTimer);
              existing.abortTimer = null;
            }
            existing.refs += 1;
          } else {
            const sharedCtrl = new AbortController();
            const promise = withSessionBusyRetry(
              () =>
                api.queryDatabase(
                  siteId,
                  connection.id,
                  {
                    sql: sqlToRun,
                    session_id: sessionId,
                    database,
                    schema,
                    max_rows: pageSize,
                  },
                  sharedCtrl.signal
                ),
              sharedCtrl.signal
            ).finally(() => {
              if (inFlightTableQueries.get(dedupeKey)?.promise === promise) {
                inFlightTableQueries.delete(dedupeKey);
              }
            });
            sharedEntry = {
              promise,
              controller: sharedCtrl,
              refs: 1,
              abortTimer: null,
            };
            inFlightTableQueries.set(dedupeKey, sharedEntry);
          }

          const currentShared = sharedEntry;
          const onLocalAbort = () => {
            currentShared.refs = Math.max(0, currentShared.refs - 1);
            if (currentShared.refs === 0 && currentShared.abortTimer === null) {
              currentShared.abortTimer = window.setTimeout(() => {
                currentShared.abortTimer = null;
                if (currentShared.refs === 0) {
                  currentShared.controller.abort();
                }
              }, 50);
            }
          };
          ctrl.signal.addEventListener('abort', onLocalAbort, { once: true });
          try {
            res = await currentShared.promise;
          } finally {
            ctrl.signal.removeEventListener('abort', onLocalAbort);
          }
        } else {
          res = await withSessionBusyRetry(
            () =>
              api.queryDatabase(
                siteId,
                connection.id,
                {
                  sql: sqlToRun,
                  session_id: sessionId,
                  database,
                  schema,
                  max_rows: pageSize,
                },
                ctrl.signal
              ),
            ctrl.signal
          );
        }

        if (ctrl.signal.aborted || seq !== dataSeqRef.current) {
          if (res.result.cursor_id && (!sharedEntry || sharedEntry.refs === 0)) {
            void api
              .closeDatabaseCursor(siteId, connection.id, {
                session_id: sessionId,
                cursor_id: res.result.cursor_id,
              })
              .catch(() => {});
          }
          return false;
        }
        if (res.result.cursor_id && res.result.has_more) {
          openCursorIdsRef.current.add(res.result.cursor_id);
        }
        setResult(res.result);
        setStatelessHasMore(
          !useCursorPagination &&
            (Boolean(res.result.has_more) || (res.result.rows?.length ?? 0) >= pageSize)
        );
        return true;
      } catch (err) {
        if (ctrl.signal.aborted || seq !== dataSeqRef.current) return false;
        opts?.onError?.();
        setDataError(classifyError(err, locale));
        onAuthOrDriverError?.(err);
        onConnectionError?.(err);
        return false;
      } finally {
        if (seq === dataSeqRef.current) {
          dataLoadingRef.current = false;
          setDataLoading(false);
        }
      }
    },
    [
      closeTrackedCursors,
      connection.id,
      database,
      isConnectionBound,
      locale,
      offlineCachedMode,
      onAuthOrDriverError,
      onConnectionError,
      pageSize,
      schema,
      sessionId,
      siteId,
      table,
      useCursorPagination,
    ]
  );

  const loadCatalogForSubView = useCallback(
    async (targetView: TableSubView, refresh = false) => {
      if (offlineCachedMode || !isConnectionBound) return;
      if (refresh) {
        loadedCatalogRef.current = nextLoadedStateOnRefresh(loadedCatalogRef.current, targetView);
      }
      const actions = planTableCatalogActions({
        subView: targetView,
        loaded: loadedCatalogRef.current,
        refresh,
        canExtractDdl: capabilities?.ddl_extract !== false,
      });
      if (actions.length === 0) return;

      structAbortRef.current?.abort();
      const ctrl = new AbortController();
      structAbortRef.current = ctrl;
      const seq = ++structSeqRef.current;
      setStructLoading(true);
      try {
        const fetchCatalog = async (
          action: TableCatalogAction
        ): Promise<
          | { ok: true; data: Awaited<ReturnType<typeof api.loadDatabaseCatalog>> }
          | { ok: false; error: unknown }
        > => {
          try {
            const data = await withSessionBusyRetry(
              () =>
                api.loadDatabaseCatalog(
                  siteId,
                  connection.id,
                  {
                    action,
                    session_id: sessionId,
                    database,
                    schema,
                    table,
                    refresh: refresh || undefined,
                  },
                  ctrl.signal
                ),
              ctrl.signal
            );
            return { ok: true, data };
          } catch (err) {
            if (!ctrl.signal.aborted && seq === structSeqRef.current) {
              onAuthOrDriverError?.(err);
              onConnectionError?.(err);
            }
            return { ok: false, error: err };
          }
        };

        let firstStructFailure: unknown = null;
        let fetchedColumns: DatabaseColumnMeta[] | null = null;
        let constraintsTriggers: DatabaseTriggerMeta[] | undefined;
        let triggersFetched = false;

        // Serialize catalog metadata requests on the shared session to avoid 409 busy conflicts.
        for (const action of actions) {
          const res = await fetchCatalog(action);
          if (ctrl.signal.aborted || seq !== structSeqRef.current) return;

          if (res.ok) {
            loadedCatalogRef.current = { ...loadedCatalogRef.current, [action]: true };
            switch (action) {
              case 'columns': {
                const cols = res.data.catalog.columns ?? [];
                fetchedColumns = cols;
                setStructColumns(cols);
                break;
              }
              case 'indexes':
                setStructIndexes(res.data.catalog.indexes ?? []);
                break;
              case 'constraints':
                setStructConstraints(res.data.catalog.constraints ?? []);
                constraintsTriggers = res.data.catalog.triggers;
                break;
              case 'triggers':
                triggersFetched = true;
                setStructTriggers(res.data.catalog.triggers ?? constraintsTriggers ?? []);
                break;
              case 'ddl':
                setDdlText(res.data.catalog.ddl ?? '');
                setDdlError(null);
                break;
            }
          } else if (action === 'ddl') {
            setDdlError(classifyError(res.error, locale));
          } else if (firstStructFailure === null) {
            firstStructFailure = res.error;
          }
        }

        if (!triggersFetched && constraintsTriggers) {
          setStructTriggers(constraintsTriggers);
        }

        // In data view, only fall back to fetching indexes when columns lacked primary_key metadata
        // and the table is eligible for inline row mutations.
        if (
          targetView === 'data' &&
          fetchedColumns !== null &&
          shouldFetchIndexesFallbackForDataView({
            columns: fetchedColumns,
            objectType,
            readOnly: Boolean(connection.read_only),
            structuredMutateSupported: capabilities?.structured_mutate !== false,
            indexesAlreadyLoaded: loadedCatalogRef.current.indexes,
            refresh,
          })
        ) {
          const idxRes = await fetchCatalog('indexes');
          if (ctrl.signal.aborted || seq !== structSeqRef.current) return;
          if (idxRes.ok) {
            loadedCatalogRef.current = { ...loadedCatalogRef.current, indexes: true };
            setStructIndexes(idxRes.data.catalog.indexes ?? []);
          } else if (firstStructFailure === null) {
            firstStructFailure = idxRes.error;
          }
        }

        if (targetView !== 'ddl') {
          if (firstStructFailure !== null) {
            setStructError(classifyError(firstStructFailure, locale));
          } else {
            setStructError(null);
          }
        }
      } finally {
        if (seq === structSeqRef.current) {
          setStructLoading(false);
        }
      }
    },
    [
      capabilities?.ddl_extract,
      capabilities?.structured_mutate,
      connection.id,
      connection.read_only,
      database,
      isConnectionBound,
      locale,
      objectType,
      offlineCachedMode,
      onAuthOrDriverError,
      onConnectionError,
      schema,
      sessionId,
      siteId,
      table,
    ]
  );

  useEffect(() => {
    if (connecting || offlineCachedMode || !isConnectionBound) return;
    let cancelled = false;
    const loadKey = `${connection.id}|${sessionId || ''}|${database || ''}|${schema || ''}|${table}`;
    const runInitialLoad = async () => {
      await loadData(browseSql, { dedupeInitial: true });
      if (cancelled) return;
      initialDataKeyRef.current = loadKey;
      await loadCatalogForSubView(subViewRef.current, false);
    };
    void runInitialLoad();
    return () => {
      cancelled = true;
      dataAbortRef.current?.abort();
      fetchAbortRef.current?.abort();
      structAbortRef.current?.abort();
    };
  }, [connection.id, database, schema, table, sessionId, connecting]); // eslint-disable-line react-hooks/exhaustive-deps

  // Lazily load structure or DDL metadata only when the user switches into those sub-views.
  useEffect(() => {
    if (connecting || offlineCachedMode || !isConnectionBound) return;
    const loadKey = `${connection.id}|${sessionId || ''}|${database || ''}|${schema || ''}|${table}`;
    if (initialDataKeyRef.current !== loadKey || dataLoadingRef.current) return;
    void loadCatalogForSubView(subView, false);
  }, [
    connecting,
    connection.id,
    database,
    isConnectionBound,
    loadCatalogForSubView,
    offlineCachedMode,
    schema,
    sessionId,
    subView,
    table,
  ]);

  const handleSortColumn = useCallback(
    (colName: string) => {
      onPinTab();
      const prevCol = sortColumn;
      const prevDir = sortDirection;
      let nextCol: string | undefined = colName;
      let nextDir: 'asc' | 'desc' = 'asc';
      if (sortColumn === colName) {
        if (sortDirection === 'asc') {
          nextDir = 'desc';
        } else {
          nextCol = undefined;
        }
      }
      setSortColumn(nextCol);
      setSortDirection(nextDir);
      const nextSql = buildTableBrowseSql({
        engine: connection.engine,
        database,
        schema,
        table,
        filters,
        rawWhere: rawWhereMode ? rawWhere : '',
        sortColumn: nextCol,
        sortDirection: nextDir,
        limit: pageSize,
        unlimited: useCursorPagination,
      });
      void loadData(nextSql, {
        onError: () => {
          setSortColumn(prevCol);
          setSortDirection(prevDir);
        },
      });
    },
    [
      connection.engine,
      database,
      filters,
      loadData,
      onPinTab,
      pageSize,
      rawWhere,
      rawWhereMode,
      schema,
      sortColumn,
      sortDirection,
      table,
      useCursorPagination,
    ]
  );

  const extractRowKeys = useCallback(
    (rowIdx: number): Record<string, DatabaseCellValue> => {
      const row = result?.rows?.[rowIdx] || [];
      const keys: Record<string, DatabaseCellValue> = {};
      for (const { name, index } of pkColumnIndices) {
        keys[name] = row[index] ?? null;
      }
      return keys;
    },
    [pkColumnIndices, result?.rows]
  );

  const handleStageCellEdit = useCallback(
    (rowKey: string, _rowIndex: number, colName: string, nextValue: DatabaseCellValue) => {
      if (!canEditRows || submittingRef.current || !rowKey) return;
      const idx = rowKeys.indexOf(rowKey);
      if (idx < 0) {
        pushToast(t('db.toast_row_no_longer_present'), 'error');
        return;
      }
      const resolvedKeys = extractRowKeys(idx);
      onPinTab();
      onChangeFailedMutationId(null);
      const editParams = {
        rowKey,
        rowIndex: idx,
        keys: resolvedKeys,
        colName,
        value: nextValue,
      };
      stagedMutationsRef.current = mergeStagedCellEdit(stagedMutationsRef.current, editParams);
      onChangeStagedMutations((prev) => mergeStagedCellEdit(prev, editParams));
    },
    [
      canEditRows,
      extractRowKeys,
      onChangeFailedMutationId,
      onChangeStagedMutations,
      onPinTab,
      rowKeys,
      t,
    ]
  );

  const handleAddDraftRow = useCallback(() => {
    if (!canEditRows || submittingRef.current) return;
    onPinTab();
    onChangeFailedMutationId(null);
    onChangeStagedMutations((prev) => [
      {
        id: `mut-ins-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
        op: 'insert',
        values: {},
      },
      ...prev,
    ]);
  }, [canEditRows, onChangeFailedMutationId, onChangeStagedMutations, onPinTab]);

  const handleStageInsertEdit = useCallback(
    (mutationId: string, colName: string, nextValue: DatabaseCellValue) => {
      if (!canEditRows || submittingRef.current) return;
      onChangeFailedMutationId(null);
      const editParams = { mutationId, colName, value: nextValue };
      stagedMutationsRef.current = mergeStagedInsertEdit(stagedMutationsRef.current, editParams);
      onChangeStagedMutations((prev) => mergeStagedInsertEdit(prev, editParams));
    },
    [canEditRows, onChangeFailedMutationId, onChangeStagedMutations]
  );

  // Sync edits from right-side Inspector pane (strictly scoped to this tabId and stable rowKey)
  const lastEditNonceRef = useRef(0);
  useEffect(() => {
    if (!pendingInspectorEdit || pendingInspectorEdit.nonce === lastEditNonceRef.current) return;
    if (pendingInspectorEdit.tabId !== tabId) return;
    lastEditNonceRef.current = pendingInspectorEdit.nonce;
    if (!canEditRows || submittingRef.current) return;
    if (pendingInspectorEdit.mutationId) {
      handleStageInsertEdit(
        pendingInspectorEdit.mutationId,
        pendingInspectorEdit.colName,
        pendingInspectorEdit.value
      );
    } else if (pendingInspectorEdit.rowKey) {
      const resolvedRowIdx = rowKeys.indexOf(pendingInspectorEdit.rowKey);
      if (resolvedRowIdx < 0) {
        pushToast(t('db.toast_row_no_longer_present'), 'error');
        return;
      }
      handleStageCellEdit(
        pendingInspectorEdit.rowKey,
        resolvedRowIdx,
        pendingInspectorEdit.colName,
        pendingInspectorEdit.value
      );
    }
  }, [
    canEditRows,
    handleStageCellEdit,
    handleStageInsertEdit,
    pendingInspectorEdit,
    rowKeys,
    t,
    tabId,
  ]);

  const handleToggleDeleteRow = useCallback(
    (rowKey: string, _rowIndex: number) => {
      if (!canEditRows || submittingRef.current || !rowKey) return;
      const alreadyMarked = stagedMutations.some((m) => m.op === 'delete' && m.rowKey === rowKey);
      const idx = rowKeys.indexOf(rowKey);
      if (!alreadyMarked && idx < 0) {
        pushToast(t('db.toast_row_no_longer_present'), 'error');
        return;
      }
      const resolvedKeys = idx >= 0 ? extractRowKeys(idx) : undefined;
      onPinTab();
      onChangeFailedMutationId(null);
      onChangeStagedMutations((prev) => {
        const exists = prev.some((m) => m.op === 'delete' && m.rowKey === rowKey);
        if (exists) {
          return prev.filter((m) => !(m.op === 'delete' && m.rowKey === rowKey));
        }
        if (!resolvedKeys) return prev;
        return [
          ...prev.filter((m) => !(m.op === 'update' && m.rowKey === rowKey)),
          {
            id: `mut-del-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
            op: 'delete',
            rowKey,
            rowIndex: idx,
            keys: resolvedKeys,
            values: {},
          },
        ];
      });
    },
    [
      canEditRows,
      extractRowKeys,
      onChangeFailedMutationId,
      onChangeStagedMutations,
      onPinTab,
      rowKeys,
      stagedMutations,
      t,
    ]
  );

  const handleCommitStaged = useCallback(async () => {
    if (!isConnectionBound || submittingRef.current) return;
    const flushed = flushPendingEditRef.current?.() ?? null;
    let snapshot = stagedMutationsRef.current.slice();
    if (flushed) {
      if (flushed.mutationId) {
        const editParams = {
          mutationId: flushed.mutationId,
          colName: flushed.colName,
          value: flushed.value,
        };
        snapshot = mergeStagedInsertEdit(snapshot, editParams);
        stagedMutationsRef.current = snapshot;
        onChangeStagedMutations((prev) => mergeStagedInsertEdit(prev, editParams));
      } else if (flushed.rowKey) {
        const idx = rowKeys.indexOf(flushed.rowKey);
        if (idx >= 0) {
          const editParams = {
            rowKey: flushed.rowKey,
            rowIndex: idx,
            keys: extractRowKeys(idx),
            colName: flushed.colName,
            value: flushed.value,
          };
          snapshot = mergeStagedCellEdit(snapshot, editParams);
          stagedMutationsRef.current = snapshot;
          onChangeStagedMutations((prev) => mergeStagedCellEdit(prev, editParams));
        }
      }
    }
    if (snapshot.length === 0) return;

    const snapshotIds = new Set(snapshot.map((m) => m.id));
    const hasColumnTypes = Object.keys(columnTypesMap).length > 0;

    submittingRef.current = true;
    setSubmitting(true);
    onChangeFailedMutationId(null);
    try {
      const operations: DatabaseMutationOp[] = snapshot.map((m) => ({
        op: m.op,
        schema,
        table,
        keys: coerceRecordByColumnTypes(m.keys, columnTypesMap),
        values: m.op === 'delete' ? undefined : coerceRecordByColumnTypes(m.values, columnTypesMap),
        column_types: hasColumnTypes ? columnTypesMap : undefined,
      }));
      const res = await api.mutateDatabaseRows(siteId, connection.id, {
        session_id: sessionId,
        database,
        schema,
        table,
        operations,
      });
      if (res.result.error_code || res.result.failed_index !== undefined) {
        const failedIdx =
          typeof res.result.failed_index === 'number' ? res.result.failed_index : undefined;
        const failedId =
          failedIdx !== undefined && failedIdx >= 0 && failedIdx < snapshot.length
            ? snapshot[failedIdx].id
            : null;
        onChangeFailedMutationId(failedId);
        pushToast(res.result.error_message || t('db.toast_mutate_failed'), 'error', 4800);
        return;
      }

      // Apply committed updates optimistically before reloading so cells never flash stale values.
      setResult((prev) =>
        applyOptimisticCommitToResult(prev, enrichedColumns, rowKeys, snapshot, columnTypesMap)
      );
      if (selectedCellPosRef.current.rowKey) {
        const updatedSelf = snapshot.find(
          (m) => m.op === 'update' && m.rowKey === selectedCellPosRef.current.rowKey
        );
        if (updatedSelf && updatedSelf.keys && pkColumnIndices.length > 0) {
          const coercedVals =
            coerceRecordByColumnTypes(updatedSelf.values, columnTypesMap) ?? updatedSelf.values;
          const nextKeys: Record<string, DatabaseCellValue> = { ...updatedSelf.keys };
          let pkChanged = false;
          for (const { name } of pkColumnIndices) {
            if (name in coercedVals) {
              nextKeys[name] = coercedVals[name];
              pkChanged = true;
            }
          }
          if (pkChanged) {
            const nextRowKey = serializeRowKey(nextKeys);
            selectedCellPosRef.current = { ...selectedCellPosRef.current, rowKey: nextRowKey };
            setSelectedRowKey(nextRowKey);
          }
        }
      }

      const refreshed = await loadData(browseSql);
      stagedMutationsRef.current = stagedMutationsRef.current.filter((m) => !snapshotIds.has(m.id));
      onChangeStagedMutations((prev) => prev.filter((m) => !snapshotIds.has(m.id)));
      onChangeFailedMutationId(null);
      if (refreshed) {
        pushToast(t('db.toast_mutate_committed', { count: res.result.affected_rows }), 'success');
      } else {
        pushToast(t('db.mutate_refresh_failed'), 'info', 4800);
      }
    } catch (err) {
      const failedIdx =
        err instanceof ApiError && typeof err.failedIndex === 'number'
          ? err.failedIndex
          : undefined;
      const failedId =
        failedIdx !== undefined && failedIdx >= 0 && failedIdx < snapshot.length
          ? snapshot[failedIdx].id
          : null;
      onChangeFailedMutationId(failedId);
      pushToast(formatErrorHint(err), 'error', 4800);
      onConnectionError?.(err);
    } finally {
      submittingRef.current = false;
      setSubmitting(false);
    }
  }, [
    browseSql,
    columnTypesMap,
    connection.id,
    database,
    enrichedColumns,
    extractRowKeys,
    isConnectionBound,
    loadData,
    onChangeFailedMutationId,
    onChangeStagedMutations,
    onConnectionError,
    pkColumnIndices,
    rowKeys,
    schema,
    sessionId,
    siteId,
    t,
    table,
  ]);

  useEffect(() => {
    if (!onSyncSelectedCell) return;
    const pos = selectedCellPosRef.current;
    if (pos.colIndex === null || (pos.rowKey === null && pos.rowIndex === null)) return;
    const rows = result?.rows ?? [];
    let resolvedIdx = -1;
    if (pos.rowKey) {
      resolvedIdx = rowKeys.indexOf(pos.rowKey);
    }
    if (
      resolvedIdx < 0 &&
      pos.rowIndex !== null &&
      pos.rowIndex >= 0 &&
      pos.rowIndex < rows.length
    ) {
      resolvedIdx = pos.rowIndex;
    }
    if (resolvedIdx < 0 || pos.colIndex < 0 || pos.colIndex >= enrichedColumns.length) {
      selectedCellPosRef.current = { rowKey: null, rowIndex: null, colIndex: null };
      setSelectedRowKey(null);
      setSelectedRowIdx(null);
      setSelectedColIdx(null);
      onSyncSelectedCell(tabId, null);
      return;
    }
    const row = rows[resolvedIdx];
    const resolvedRowKey = rowKeys[resolvedIdx] ?? '';
    const stagedUpdate = resolvedRowKey
      ? stagedMutations.find((m) => m.op === 'update' && m.rowKey === resolvedRowKey)
      : undefined;
    const rowRecord: Record<string, DatabaseCellValue> = {};
    enrichedColumns.forEach((col, cIdx) => {
      const base = row[cIdx] ?? null;
      rowRecord[col.name] =
        stagedUpdate && col.name in stagedUpdate.values ? stagedUpdate.values[col.name] : base;
    });
    const col = enrichedColumns[pos.colIndex];
    const val = rowRecord[col.name] ?? null;
    if (resolvedIdx !== pos.rowIndex) {
      selectedCellPosRef.current = { ...pos, rowIndex: resolvedIdx };
      setSelectedRowIdx(resolvedIdx);
    }
    onSyncSelectedCell(tabId, {
      tabId,
      rowKey: resolvedRowKey || undefined,
      rowIndex: resolvedIdx,
      columnIndex: pos.colIndex,
      column: col,
      value: val,
      row: rowRecord,
    });
  }, [enrichedColumns, onSyncSelectedCell, result, rowKeys, stagedMutations, tabId]);

  const handleFetchMore = useCallback(async () => {
    if (offlineCachedMode || !isConnectionBound || dataLoading) return;
    const seq = dataSeqRef.current;

    if (useCursorPagination) {
      const cursorId = result?.cursor_id;
      if (!cursorId || !result?.has_more) return;
      fetchAbortRef.current?.abort();
      const ctrl = new AbortController();
      fetchAbortRef.current = ctrl;
      try {
        const res = await api.fetchDatabaseCursor(
          siteId,
          connection.id,
          {
            session_id: sessionId,
            cursor_id: cursorId,
            max_rows: pageSize,
          },
          ctrl.signal
        );
        if (ctrl.signal.aborted || seq !== dataSeqRef.current) {
          if (res.result.cursor_id) {
            void api
              .closeDatabaseCursor(siteId, connection.id, {
                session_id: sessionId,
                cursor_id: res.result.cursor_id,
              })
              .catch(() => {});
          }
          return;
        }
        if (!res.result.has_more || res.result.cursor_id !== cursorId) {
          openCursorIdsRef.current.delete(cursorId);
        }
        if (res.result.has_more && res.result.cursor_id) {
          openCursorIdsRef.current.add(res.result.cursor_id);
        }
        setResult((prev) => {
          if (!prev || prev.cursor_id !== cursorId) return prev;
          return {
            ...prev,
            rows: [...(prev.rows || []), ...(res.result.rows || [])],
            row_count: (prev.rows?.length || 0) + (res.result.rows?.length || 0),
            has_more: res.result.has_more,
            cursor_id: res.result.cursor_id,
            truncated: prev.truncated || res.result.truncated,
            budget_exhausted: res.result.budget_exhausted,
          };
        });
      } catch (err) {
        if (ctrl.signal.aborted || seq !== dataSeqRef.current) return;
        pushToast(formatErrorHint(err), 'error');
        onConnectionError?.(err);
      }
      return;
    }

    if (!result?.has_more && !statelessHasMore) return;
    const nextOffset = result?.rows?.length ?? 0;
    const nextPageSql = buildTableBrowseSql({
      engine: connection.engine,
      database,
      schema,
      table,
      filters,
      rawWhere: rawWhereMode ? rawWhere : '',
      sortColumn,
      sortDirection,
      limit: pageSize,
      offset: nextOffset,
      unlimited: false,
    });
    fetchAbortRef.current?.abort();
    const ctrl = new AbortController();
    fetchAbortRef.current = ctrl;
    try {
      const res = await api.queryDatabase(
        siteId,
        connection.id,
        {
          sql: nextPageSql,
          session_id: sessionId,
          database,
          schema,
          max_rows: pageSize,
        },
        ctrl.signal
      );
      if (ctrl.signal.aborted || seq !== dataSeqRef.current) return;
      const incoming = res.result.rows ?? [];
      setStatelessHasMore(Boolean(res.result.has_more) || incoming.length >= pageSize);
      setResult((prev) => {
        if (!prev) return res.result;
        return {
          ...prev,
          rows: [...(prev.rows || []), ...incoming],
          row_count: (prev.rows?.length || 0) + incoming.length,
          has_more: res.result.has_more,
          truncated: prev.truncated || res.result.truncated,
          budget_exhausted: res.result.budget_exhausted,
        };
      });
    } catch (err) {
      if (ctrl.signal.aborted || seq !== dataSeqRef.current) return;
      pushToast(formatErrorHint(err), 'error');
      onConnectionError?.(err);
    }
  }, [
    connection.engine,
    connection.id,
    dataLoading,
    database,
    filters,
    isConnectionBound,
    offlineCachedMode,
    onConnectionError,
    pageSize,
    rawWhere,
    rawWhereMode,
    result?.cursor_id,
    result?.has_more,
    result?.rows?.length,
    schema,
    sessionId,
    siteId,
    sortColumn,
    sortDirection,
    statelessHasMore,
    table,
    useCursorPagination,
  ]);

  const canFetchMoreRows = useCursorPagination
    ? Boolean(result?.has_more && result?.cursor_id)
    : Boolean(result?.has_more) || statelessHasMore;

  const showReconnectAction = Boolean(
    dataError && RECONNECTABLE_DB_ERROR_CODES.has(dataError.code) && onReconnectDatabase
  );

  return (
    <div
      className="flex min-h-0 flex-1 flex-col overflow-hidden"
      data-testid={`db-table-tab-${table}`}
    >
      <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-border bg-background px-3 py-2">
        <div className="flex items-center gap-2">
          <SegmentedControl
            size="sm"
            value={subView}
            onValueChange={onChangeSubView}
            aria-label={t('db.table_subview_aria')}
          >
            <SegmentedControlItem value="data" data-testid="db-table-subview-data">
              {t('db.subview_data')}
            </SegmentedControlItem>
            <SegmentedControlItem value="structure" data-testid="db-table-subview-structure">
              {t('db.subview_structure')}
            </SegmentedControlItem>
            <SegmentedControlItem value="ddl" data-testid="db-table-subview-ddl">
              {t('db.subview_ddl')}
            </SegmentedControlItem>
          </SegmentedControl>
          {!canEditRows && subView === 'data' && objectType === 'table' && !offlineCachedMode && (
            <span className="text-2xs text-muted-foreground">
              {primaryKeyColumns.length === 0
                ? t('db.readonly_no_pk_hint')
                : t('db.readonly_mode_hint')}
            </span>
          )}
        </div>

        <div className="flex items-center gap-2">
          {subView === 'data' && canEditRows && (
            <Button
              type="button"
              size="xs"
              variant="outline"
              disabled={submitting}
              data-testid="db-table-add-row-btn"
              onClick={handleAddDraftRow}
            >
              <HugeiconsIcon icon={Add01Icon} strokeWidth={2} data-icon="inline-start" />
              {t('db.add_row')}
            </Button>
          )}
          <Button
            type="button"
            size="xs"
            variant="ghost"
            data-testid="db-table-open-sql-btn"
            onClick={() => onOpenSqlInQueryTab(browseSql)}
          >
            <HugeiconsIcon icon={CodeIcon} strokeWidth={2} data-icon="inline-start" />
            {t('db.open_in_query')}
          </Button>
          <Button
            type="button"
            size="xs"
            variant="ghost"
            disabled={offlineCachedMode || !isConnectionBound}
            data-testid="db-table-export-btn"
            onClick={() => onRequestExport(exportSql, table)}
          >
            <HugeiconsIcon icon={Download01Icon} strokeWidth={2} data-icon="inline-start" />
            {t('db.export')}
          </Button>
          <Button
            type="button"
            size="icon-xs"
            variant="ghost"
            aria-label={t('common.refresh')}
            data-testid="db-table-refresh-btn"
            disabled={offlineCachedMode || dataLoading || structLoading}
            onClick={() => {
              void (async () => {
                if (subView === 'data') {
                  setAppliedFilterCount(filters.length);
                  await loadData(browseSql);
                  await loadCatalogForSubView('data', true);
                } else {
                  await loadCatalogForSubView(subView, true);
                }
              })();
            }}
          >
            <HugeiconsIcon
              icon={RefreshIcon}
              strokeWidth={2}
              className={cn((dataLoading || structLoading) && 'animate-spin')}
            />
          </Button>
        </div>
      </div>

      {subView === 'data' ? (
        <>
          <DatabaseFilterBar
            columns={enrichedColumns}
            filters={filters}
            hasAppliedFilters={appliedFilterCount > 0}
            rawWhereMode={rawWhereMode}
            rawWhere={rawWhere}
            disabled={offlineCachedMode || dataLoading}
            onChangeFilters={(next) => {
              onPinTab();
              setFilters(next);
            }}
            onChangeRawWhereMode={setRawWhereMode}
            onChangeRawWhere={setRawWhere}
            onApply={() => {
              onPinTab();
              setAppliedFilterCount(filters.length);
              void loadData(browseSql);
            }}
          />

          {dataError && (
            <div className="flex shrink-0 flex-col gap-2 p-3">
              <ErrorFeedbackPanel error={dataError} compact />
              {showReconnectAction && (
                <div>
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    data-testid="db-table-reconnect-btn"
                    onClick={onReconnectDatabase}
                  >
                    <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
                    {t('db.reconnect_database')}
                  </Button>
                </div>
              )}
            </div>
          )}

          <DatabaseDataGrid
            tabId={tabId}
            columns={enrichedColumns}
            rows={result?.rows ?? []}
            rowKeys={rowKeys}
            loading={dataLoading}
            elapsedMs={result?.elapsed_ms}
            hasMore={result?.has_more || statelessHasMore}
            canFetchMore={canFetchMoreRows}
            cursorId={result?.cursor_id}
            truncated={result?.truncated}
            budgetExhausted={result?.budget_exhausted}
            engine={connection.engine}
            database={database}
            schema={schema}
            tableName={table}
            editable={canEditRows}
            editingDisabled={submitting}
            sortColumn={sortColumn}
            sortDirection={sortDirection}
            stagedMutations={stagedMutations}
            failedMutationId={failedMutationId}
            selectedRowKey={selectedRowKey}
            selectedRowIndex={selectedRowIdx}
            selectedColumnIndex={selectedColIdx}
            onSortColumn={handleSortColumn}
            onSelectCell={(cell) => {
              setSelectedRowKey(cell.rowKey ?? null);
              setSelectedRowIdx(cell.rowIndex);
              setSelectedColIdx(cell.columnIndex);
              selectedCellPosRef.current = cell.isNewRow
                ? { rowKey: null, rowIndex: null, colIndex: null }
                : {
                    rowKey: cell.rowKey ?? null,
                    rowIndex: cell.rowIndex,
                    colIndex: cell.columnIndex,
                  };
              onSelectCell({ ...cell, tabId });
            }}
            onCellDoubleClick={onCellDoubleClick}
            onStageCellEdit={handleStageCellEdit}
            onStageInsertEdit={handleStageInsertEdit}
            onRemoveInsertDraft={(id) => {
              if (submittingRef.current) return;
              onChangeStagedMutations((prev) => prev.filter((m) => m.id !== id));
              if (failedMutationId === id) onChangeFailedMutationId(null);
            }}
            onToggleDeleteRow={handleToggleDeleteRow}
            onFetchMore={handleFetchMore}
            flushPendingEditRef={flushPendingEditRef}
          />

          <DatabaseStagedChangesBar
            engine={connection.engine}
            database={database}
            schema={schema}
            table={table}
            columnTypes={columnTypesMap}
            mutations={stagedMutations}
            submitting={submitting}
            disabled={offlineCachedMode || !isConnectionBound}
            onDiscardAll={() => {
              if (submittingRef.current) return;
              onChangeStagedMutations([]);
              onChangeFailedMutationId(null);
            }}
            onCommitAll={handleCommitStaged}
          />
        </>
      ) : (
        <DatabaseStructureView
          mode={subView}
          tableName={table}
          loading={structLoading}
          columns={structColumns}
          indexes={structIndexes}
          constraints={structConstraints}
          triggers={structTriggers}
          ddl={ddlText}
          error={subView === 'ddl' ? ddlError : structError}
          onRetry={() => {
            const activeErr = subView === 'ddl' ? ddlError : structError;
            if (
              activeErr &&
              RECONNECTABLE_DB_ERROR_CODES.has(activeErr.code) &&
              onReconnectDatabase
            ) {
              onReconnectDatabase();
              return;
            }
            void loadCatalogForSubView(subView, true);
          }}
        />
      )}
    </div>
  );
};
