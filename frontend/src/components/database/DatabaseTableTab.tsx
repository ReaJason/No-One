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
  buildTableBrowseSql,
  buildTableExportSql,
  serializeRowKey,
} from '@/components/database/dbUtils';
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
]);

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
  onAuthOrDriverError,
  onConnectionError,
  onReconnectDatabase,
  pendingInspectorEdit,
}) => {
  const { t, locale } = useI18n();
  const [filters, setFilters] = useState<DatabaseFilterCondition[]>([]);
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

  const [submitting, setSubmitting] = useState(false);
  const [selectedRowKey, setSelectedRowKey] = useState<string | null>(null);
  const [selectedRowIdx, setSelectedRowIdx] = useState<number | null>(null);
  const [selectedColIdx, setSelectedColIdx] = useState<number | null>(null);

  const dataAbortRef = useRef<AbortController | null>(null);
  const fetchAbortRef = useRef<AbortController | null>(null);
  const dataSeqRef = useRef(0);
  const structAbortRef = useRef<AbortController | null>(null);
  const structSeqRef = useRef(0);
  const submittingRef = useRef(false);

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

  // Merge primary key / metadata from structure into result columns
  const enrichedColumns = useMemo<DatabaseColumnMeta[]>(() => {
    const baseCols = result?.columns ?? [];
    if (baseCols.length === 0) return structColumns;
    const byName = new Map(structColumns.map((c) => [c.name.toLowerCase(), c]));
    return baseCols.map((col) => {
      const meta = byName.get(col.name.toLowerCase());
      if (!meta) return col;
      return {
        ...col,
        primary_key: col.primary_key ?? meta.primary_key,
        foreign_key: col.foreign_key ?? meta.foreign_key,
        auto_increment: col.auto_increment ?? meta.auto_increment,
        default_value: col.default_value ?? meta.default_value,
        comment: col.comment ?? meta.comment,
      };
    });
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
    async (sqlToRun: string, opts?: { onError?: () => void }): Promise<boolean> => {
      if (offlineCachedMode || !isConnectionBound) return false;
      dataAbortRef.current?.abort();
      fetchAbortRef.current?.abort();
      const ctrl = new AbortController();
      dataAbortRef.current = ctrl;
      const seq = ++dataSeqRef.current;
      setDataLoading(true);
      setDataError(null);
      try {
        const res = await api.queryDatabase(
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
        );
        if (ctrl.signal.aborted || seq !== dataSeqRef.current) return false;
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
          setDataLoading(false);
        }
      }
    },
    [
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
      useCursorPagination,
    ]
  );

  const loadStructureAndDdl = useCallback(
    async (refresh = false) => {
      if (offlineCachedMode || !isConnectionBound) return;
      structAbortRef.current?.abort();
      const ctrl = new AbortController();
      structAbortRef.current = ctrl;
      const seq = ++structSeqRef.current;
      setStructLoading(true);
      try {
        const fetchCatalog = async (
          action: 'columns' | 'indexes' | 'constraints' | 'triggers' | 'ddl'
        ) => {
          try {
            return await api.loadDatabaseCatalog(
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
            );
          } catch (err) {
            if (!ctrl.signal.aborted && seq === structSeqRef.current) {
              onAuthOrDriverError?.(err);
              onConnectionError?.(err);
            }
            return null;
          }
        };

        // Serialize catalog metadata requests on the shared session to avoid 409 busy conflicts
        const colRes = await fetchCatalog('columns');
        if (ctrl.signal.aborted || seq !== structSeqRef.current) return;
        const idxRes = await fetchCatalog('indexes');
        if (ctrl.signal.aborted || seq !== structSeqRef.current) return;
        const conRes = await fetchCatalog('constraints');
        if (ctrl.signal.aborted || seq !== structSeqRef.current) return;
        const trigRes = await fetchCatalog('triggers');
        if (ctrl.signal.aborted || seq !== structSeqRef.current) return;
        const ddlRes = capabilities?.ddl_extract !== false ? await fetchCatalog('ddl') : null;
        if (ctrl.signal.aborted || seq !== structSeqRef.current) return;

        setStructColumns(colRes?.catalog.columns ?? []);
        setStructIndexes(idxRes?.catalog.indexes ?? []);
        setStructConstraints(conRes?.catalog.constraints ?? []);
        setStructTriggers(trigRes?.catalog.triggers ?? conRes?.catalog.triggers ?? []);
        setDdlText(ddlRes?.catalog.ddl ?? '');
      } finally {
        if (seq === structSeqRef.current) {
          setStructLoading(false);
        }
      }
    },
    [
      capabilities?.ddl_extract,
      connection.id,
      database,
      isConnectionBound,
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
    const runInitialLoad = async () => {
      await loadData(browseSql);
      if (cancelled) return;
      await loadStructureAndDdl();
    };
    void runInitialLoad();
    return () => {
      cancelled = true;
      dataAbortRef.current?.abort();
      fetchAbortRef.current?.abort();
      structAbortRef.current?.abort();
    };
  }, [connection.id, database, schema, table, sessionId, connecting]); // eslint-disable-line react-hooks/exhaustive-deps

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
    (rowKey: string, rowIndex: number, colName: string, nextValue: DatabaseCellValue) => {
      if (!canEditRows || submittingRef.current || !rowKey) return;
      onPinTab();
      onChangeFailedMutationId(null);
      onChangeStagedMutations((prev) => {
        const existingIdx = prev.findIndex((m) => m.op === 'update' && m.rowKey === rowKey);
        if (existingIdx >= 0) {
          const updated = [...prev];
          updated[existingIdx] = {
            ...updated[existingIdx],
            rowIndex,
            values: { ...updated[existingIdx].values, [colName]: nextValue },
          };
          return updated;
        }
        return [
          ...prev,
          {
            id: `mut-upd-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
            op: 'update',
            rowKey,
            rowIndex,
            keys: extractRowKeys(rowIndex),
            values: { [colName]: nextValue },
          },
        ];
      });
    },
    [canEditRows, extractRowKeys, onChangeFailedMutationId, onChangeStagedMutations, onPinTab]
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
      onChangeStagedMutations((prev) =>
        prev.map((m) =>
          m.id === mutationId ? { ...m, values: { ...m.values, [colName]: nextValue } } : m
        )
      );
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
      const targetRowIdx = resolvedRowIdx >= 0 ? resolvedRowIdx : pendingInspectorEdit.rowIndex;
      if (targetRowIdx >= 0) {
        handleStageCellEdit(
          pendingInspectorEdit.rowKey,
          targetRowIdx,
          pendingInspectorEdit.colName,
          pendingInspectorEdit.value
        );
      }
    }
  }, [
    canEditRows,
    handleStageCellEdit,
    handleStageInsertEdit,
    pendingInspectorEdit,
    rowKeys,
    tabId,
  ]);

  const handleToggleDeleteRow = useCallback(
    (rowKey: string, rowIndex: number) => {
      if (!canEditRows || submittingRef.current || !rowKey) return;
      onPinTab();
      onChangeFailedMutationId(null);
      onChangeStagedMutations((prev) => {
        const exists = prev.some((m) => m.op === 'delete' && m.rowKey === rowKey);
        if (exists) {
          return prev.filter((m) => !(m.op === 'delete' && m.rowKey === rowKey));
        }
        return [
          ...prev.filter((m) => !(m.op === 'update' && m.rowKey === rowKey)),
          {
            id: `mut-del-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
            op: 'delete',
            rowKey,
            rowIndex,
            keys: extractRowKeys(rowIndex),
            values: {},
          },
        ];
      });
    },
    [canEditRows, extractRowKeys, onChangeFailedMutationId, onChangeStagedMutations, onPinTab]
  );

  const handleCommitStaged = useCallback(async () => {
    if (!isConnectionBound || submittingRef.current || stagedMutations.length === 0) return;
    const snapshot = stagedMutations.slice();
    const snapshotIds = new Set(snapshot.map((m) => m.id));

    submittingRef.current = true;
    setSubmitting(true);
    onChangeFailedMutationId(null);
    try {
      const operations: DatabaseMutationOp[] = snapshot.map((m) => ({
        op: m.op,
        schema,
        table,
        keys: m.keys,
        values: m.op === 'delete' ? undefined : m.values,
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
      onChangeStagedMutations((prev) => prev.filter((m) => !snapshotIds.has(m.id)));
      onChangeFailedMutationId(null);
      pushToast(t('db.toast_mutate_committed', { count: res.result.affected_rows }), 'success');
      await loadData(browseSql);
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
    connection.id,
    database,
    isConnectionBound,
    loadData,
    onChangeFailedMutationId,
    onChangeStagedMutations,
    onConnectionError,
    schema,
    sessionId,
    siteId,
    stagedMutations,
    t,
    table,
  ]);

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
        if (ctrl.signal.aborted || seq !== dataSeqRef.current) return;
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
            size="xs"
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
            <span className="text-[11px] text-muted-foreground">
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
              if (subView === 'data') void loadData(browseSql);
              else void loadStructureAndDdl(true);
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
              onSelectCell({ ...cell, tabId });
            }}
            onStageCellEdit={handleStageCellEdit}
            onStageInsertEdit={handleStageInsertEdit}
            onRemoveInsertDraft={(id) => {
              if (submittingRef.current) return;
              onChangeStagedMutations((prev) => prev.filter((m) => m.id !== id));
              if (failedMutationId === id) onChangeFailedMutationId(null);
            }}
            onToggleDeleteRow={handleToggleDeleteRow}
            onFetchMore={handleFetchMore}
          />

          <DatabaseStagedChangesBar
            engine={connection.engine}
            database={database}
            schema={schema}
            table={table}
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
        />
      )}
    </div>
  );
};
