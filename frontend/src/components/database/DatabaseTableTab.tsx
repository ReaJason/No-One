import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Add01Icon, CodeIcon, Download01Icon, RefreshIcon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, ApiError, classifyError, formatErrorHint, type AppError } from '@/api';
import { DatabaseDataGrid, type SelectedGridCell } from '@/components/database/DatabaseDataGrid';
import { DatabaseFilterBar } from '@/components/database/DatabaseFilterBar';
import { DatabaseStagedChangesBar } from '@/components/database/DatabaseStagedChangesBar';
import { DatabaseStructureView } from '@/components/database/DatabaseStructureView';
import { buildTableBrowseSql } from '@/components/database/dbUtils';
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

interface Props {
  siteId: string;
  connection: DatabaseConnection;
  sessionId?: string;
  capabilities: DatabaseCapabilities | null;
  database?: string;
  schema?: string;
  table: string;
  objectType: string;
  subView: 'data' | 'structure' | 'ddl';
  pageSize: number;
  offlineCachedMode: boolean;
  onChangeSubView: (view: 'data' | 'structure' | 'ddl') => void;
  onPinTab: () => void;
  onOpenSqlInQueryTab: (sql: string) => void;
  onRequestExport: (sql: string, table: string) => void;
  onSelectCell: (cell: SelectedGridCell | null) => void;
  onDirtyStateChange: (dirty: boolean) => void;
  onAuthOrDriverError?: (err: unknown) => void;
  pendingInspectorEdit?: {
    nonce: number;
    rowIndex: number;
    mutationId?: string;
    colName: string;
    value: DatabaseCellValue;
  } | null;
}

export const DatabaseTableTab: React.FC<Props> = ({
  siteId,
  connection,
  sessionId,
  capabilities,
  database,
  schema,
  table,
  objectType,
  subView,
  pageSize,
  offlineCachedMode,
  onChangeSubView,
  onPinTab,
  onOpenSqlInQueryTab,
  onRequestExport,
  onSelectCell,
  onDirtyStateChange,
  onAuthOrDriverError,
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

  const [structLoading, setStructLoading] = useState(false);
  const [structColumns, setStructColumns] = useState<DatabaseColumnMeta[]>([]);
  const [structIndexes, setStructIndexes] = useState<DatabaseIndexMeta[]>([]);
  const [structConstraints, setStructConstraints] = useState<DatabaseConstraintMeta[]>([]);
  const [structTriggers, setStructTriggers] = useState<DatabaseTriggerMeta[]>([]);
  const [ddlText, setDdlText] = useState('');

  const [stagedMutations, setStagedMutations] = useState<DatabaseStagedMutation[]>([]);
  const [submitting, setSubmitting] = useState(false);
  const [failedMutationIndex, setFailedMutationIndex] = useState<number | null>(null);
  const [selectedRowIdx, setSelectedRowIdx] = useState<number | null>(null);
  const [selectedColIdx, setSelectedColIdx] = useState<number | null>(null);

  const dataAbortRef = useRef<AbortController | null>(null);
  const dataSeqRef = useRef(0);
  const structAbortRef = useRef<AbortController | null>(null);
  const structSeqRef = useRef(0);
  const submittingRef = useRef(false);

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

  const canEditRows =
    !offlineCachedMode &&
    !connection.read_only &&
    objectType === 'table' &&
    capabilities?.structured_mutate !== false &&
    primaryKeyColumns.length > 0;

  useEffect(() => {
    onDirtyStateChange(stagedMutations.length > 0);
  }, [onDirtyStateChange, stagedMutations.length]);

  const loadData = useCallback(
    async (sqlToRun: string) => {
      if (offlineCachedMode) return;
      dataAbortRef.current?.abort();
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
        if (ctrl.signal.aborted || seq !== dataSeqRef.current) return;
        setResult(res.result);
        setFailedMutationIndex(null);
      } catch (err) {
        if (ctrl.signal.aborted || seq !== dataSeqRef.current) return;
        setDataError(classifyError(err, locale));
        onAuthOrDriverError?.(err);
      } finally {
        if (seq === dataSeqRef.current) {
          setDataLoading(false);
        }
      }
    },
    [
      connection.id,
      database,
      locale,
      offlineCachedMode,
      onAuthOrDriverError,
      pageSize,
      schema,
      sessionId,
      siteId,
    ]
  );

  const loadStructureAndDdl = useCallback(async () => {
    if (offlineCachedMode) return;
    structAbortRef.current?.abort();
    const ctrl = new AbortController();
    structAbortRef.current = ctrl;
    const seq = ++structSeqRef.current;
    setStructLoading(true);
    try {
      const [colRes, idxRes, conRes, ddlRes] = await Promise.all([
        api
          .loadDatabaseCatalog(
            siteId,
            connection.id,
            { action: 'columns', session_id: sessionId, database, schema, table },
            ctrl.signal
          )
          .catch(() => null),
        api
          .loadDatabaseCatalog(
            siteId,
            connection.id,
            { action: 'indexes', session_id: sessionId, database, schema, table },
            ctrl.signal
          )
          .catch(() => null),
        api
          .loadDatabaseCatalog(
            siteId,
            connection.id,
            { action: 'constraints', session_id: sessionId, database, schema, table },
            ctrl.signal
          )
          .catch(() => null),
        capabilities?.ddl_extract !== false
          ? api
              .loadDatabaseCatalog(
                siteId,
                connection.id,
                { action: 'ddl', session_id: sessionId, database, schema, table },
                ctrl.signal
              )
              .catch(() => null)
          : Promise.resolve(null),
      ]);
      if (ctrl.signal.aborted || seq !== structSeqRef.current) return;
      if (colRes?.catalog.columns) setStructColumns(colRes.catalog.columns);
      if (idxRes?.catalog.indexes) setStructIndexes(idxRes.catalog.indexes);
      if (conRes?.catalog.constraints) setStructConstraints(conRes.catalog.constraints);
      if (conRes?.catalog.triggers) setStructTriggers(conRes.catalog.triggers);
      if (ddlRes?.catalog.ddl) setDdlText(ddlRes.catalog.ddl);
    } finally {
      if (seq === structSeqRef.current) {
        setStructLoading(false);
      }
    }
  }, [
    capabilities?.ddl_extract,
    connection.id,
    database,
    offlineCachedMode,
    schema,
    sessionId,
    siteId,
    table,
  ]);

  useEffect(() => {
    void loadData(browseSql);
    void loadStructureAndDdl();
    return () => {
      dataAbortRef.current?.abort();
      structAbortRef.current?.abort();
    };
  }, [connection.id, database, schema, table]); // eslint-disable-line react-hooks/exhaustive-deps

  const handleSortColumn = useCallback(
    (colName: string) => {
      onPinTab();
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
      });
      void loadData(nextSql);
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
    ]
  );

  const extractRowKeys = useCallback(
    (rowIdx: number): Record<string, DatabaseCellValue> => {
      const row = result?.rows?.[rowIdx] || [];
      const keys: Record<string, DatabaseCellValue> = {};
      for (const pk of primaryKeyColumns) {
        const idx = enrichedColumns.findIndex((c) => c.name === pk);
        if (idx >= 0) {
          keys[pk] = row[idx] ?? null;
        }
      }
      return keys;
    },
    [enrichedColumns, primaryKeyColumns, result?.rows]
  );

  const handleStageCellEdit = useCallback(
    (rowIndex: number, colName: string, nextValue: DatabaseCellValue) => {
      if (!canEditRows) return;
      onPinTab();
      setFailedMutationIndex(null);
      setStagedMutations((prev) => {
        const existingIdx = prev.findIndex((m) => m.op === 'update' && m.rowIndex === rowIndex);
        if (existingIdx >= 0) {
          const updated = [...prev];
          updated[existingIdx] = {
            ...updated[existingIdx],
            values: { ...updated[existingIdx].values, [colName]: nextValue },
          };
          return updated;
        }
        return [
          ...prev,
          {
            id: `mut-upd-${rowIndex}-${Date.now()}`,
            op: 'update',
            rowIndex,
            keys: extractRowKeys(rowIndex),
            values: { [colName]: nextValue },
          },
        ];
      });
    },
    [canEditRows, extractRowKeys, onPinTab]
  );

  const handleAddDraftRow = useCallback(() => {
    if (!canEditRows) return;
    onPinTab();
    const values: Record<string, DatabaseCellValue> = {};
    for (const col of enrichedColumns) {
      values[col.name] = col.default_value ?? null;
    }
    setStagedMutations((prev) => [
      {
        id: `mut-ins-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
        op: 'insert',
        values,
      },
      ...prev,
    ]);
  }, [canEditRows, enrichedColumns, onPinTab]);

  const handleStageInsertEdit = useCallback(
    (mutationId: string, colName: string, nextValue: DatabaseCellValue) => {
      setFailedMutationIndex(null);
      setStagedMutations((prev) =>
        prev.map((m) =>
          m.id === mutationId ? { ...m, values: { ...m.values, [colName]: nextValue } } : m
        )
      );
    },
    []
  );

  // Sync edits from right-side Inspector pane
  const lastEditNonceRef = useRef(0);
  useEffect(() => {
    if (!pendingInspectorEdit || pendingInspectorEdit.nonce === lastEditNonceRef.current) return;
    lastEditNonceRef.current = pendingInspectorEdit.nonce;
    if (pendingInspectorEdit.mutationId) {
      handleStageInsertEdit(
        pendingInspectorEdit.mutationId,
        pendingInspectorEdit.colName,
        pendingInspectorEdit.value
      );
    } else {
      handleStageCellEdit(
        pendingInspectorEdit.rowIndex,
        pendingInspectorEdit.colName,
        pendingInspectorEdit.value
      );
    }
  }, [handleStageCellEdit, handleStageInsertEdit, pendingInspectorEdit]);

  const handleToggleDeleteRow = useCallback(
    (rowIndex: number) => {
      if (!canEditRows) return;
      onPinTab();
      setFailedMutationIndex(null);
      setStagedMutations((prev) => {
        const exists = prev.some((m) => m.op === 'delete' && m.rowIndex === rowIndex);
        if (exists) {
          return prev.filter((m) => !(m.op === 'delete' && m.rowIndex === rowIndex));
        }
        return [
          ...prev.filter((m) => !(m.op === 'update' && m.rowIndex === rowIndex)),
          {
            id: `mut-del-${rowIndex}-${Date.now()}`,
            op: 'delete',
            rowIndex,
            keys: extractRowKeys(rowIndex),
            values: {},
          },
        ];
      });
    },
    [canEditRows, extractRowKeys, onPinTab]
  );

  const handleCommitStaged = useCallback(async () => {
    if (submittingRef.current || stagedMutations.length === 0) return;
    submittingRef.current = true;
    setSubmitting(true);
    setFailedMutationIndex(null);
    try {
      const operations: DatabaseMutationOp[] = stagedMutations.map((m) => ({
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
        setFailedMutationIndex(res.result.failed_index ?? 0);
        pushToast(res.result.error_message || t('db.toast_mutate_failed'), 'error', 4800);
        return;
      }
      setStagedMutations([]);
      pushToast(t('db.toast_mutate_committed', { count: res.result.affected_rows }), 'success');
      await loadData(browseSql);
    } catch (err) {
      setFailedMutationIndex(
        err instanceof ApiError && typeof err.failedIndex === 'number' ? err.failedIndex : 0
      );
      pushToast(formatErrorHint(err), 'error', 4800);
    } finally {
      submittingRef.current = false;
      setSubmitting(false);
    }
  }, [
    browseSql,
    connection.id,
    database,
    loadData,
    schema,
    sessionId,
    siteId,
    stagedMutations,
    t,
    table,
  ]);

  const handleFetchMore = useCallback(async () => {
    if (!result?.cursor_id || !result.has_more || offlineCachedMode) return;
    try {
      const res = await api.fetchDatabaseCursor(siteId, connection.id, {
        session_id: sessionId,
        cursor_id: result.cursor_id,
        max_rows: pageSize,
      });
      setResult((prev) => {
        if (!prev) return res.result;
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
      pushToast(formatErrorHint(err), 'error');
    }
  }, [
    connection.id,
    offlineCachedMode,
    pageSize,
    result?.cursor_id,
    result?.has_more,
    sessionId,
    siteId,
  ]);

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
            disabled={offlineCachedMode}
            data-testid="db-table-export-btn"
            onClick={() => onRequestExport(browseSql, table)}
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
            disabled={offlineCachedMode || dataLoading}
            onClick={() => {
              if (subView === 'data') void loadData(browseSql);
              else void loadStructureAndDdl();
            }}
          >
            <HugeiconsIcon
              icon={RefreshIcon}
              strokeWidth={2}
              className={cn(dataLoading && 'animate-spin')}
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
            <div className="shrink-0 p-3">
              <ErrorFeedbackPanel error={dataError} compact />
            </div>
          )}

          <DatabaseDataGrid
            columns={enrichedColumns}
            rows={result?.rows ?? []}
            loading={dataLoading}
            elapsedMs={result?.elapsed_ms}
            hasMore={result?.has_more}
            cursorId={result?.cursor_id}
            truncated={result?.truncated}
            budgetExhausted={result?.budget_exhausted}
            engine={connection.engine}
            database={database}
            schema={schema}
            tableName={table}
            editable={canEditRows}
            sortColumn={sortColumn}
            sortDirection={sortDirection}
            stagedMutations={stagedMutations}
            failedMutationIndex={failedMutationIndex}
            selectedRowIndex={selectedRowIdx}
            selectedColumnIndex={selectedColIdx}
            onSortColumn={handleSortColumn}
            onSelectCell={(cell) => {
              setSelectedRowIdx(cell.rowIndex);
              setSelectedColIdx(cell.columnIndex);
              onSelectCell(cell);
            }}
            onStageCellEdit={handleStageCellEdit}
            onStageInsertEdit={handleStageInsertEdit}
            onRemoveInsertDraft={(id) =>
              setStagedMutations((prev) => prev.filter((m) => m.id !== id))
            }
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
            disabled={offlineCachedMode}
            onDiscardAll={() => {
              setStagedMutations([]);
              setFailedMutationIndex(null);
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
