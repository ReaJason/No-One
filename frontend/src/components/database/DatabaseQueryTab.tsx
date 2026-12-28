import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Bookmark01Icon,
  Download01Icon,
  PlayIcon,
  RefreshIcon,
  StopIcon,
  Upload01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { ApiError, api, classifyError, formatErrorHint, type AppError } from '@/api';
import { DatabaseDataGrid, type SelectedGridCell } from '@/components/database/DatabaseDataGrid';
import { DatabaseSqlEditor } from '@/components/database/DatabaseSqlEditor';
import { findStatementAtCursor, splitSqlStatements } from '@/components/database/dbUtils';
import { formatBytes } from '@/components/diagnostics/formatters';
import { ErrorFeedbackPanel } from '@/components/ErrorFeedbackPanel';
import { EmptyState } from '@/components/empty/EmptyState';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Field, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Spinner } from '@/components/ui/spinner';
import { Switch } from '@/components/ui/switch';
import { pushToast } from '@/components/ui/toast';
import { TooltipLabel } from '@/components/ui/tooltip';
import { useI18n } from '@/lib/i18n';
import type {
  DatabaseCapabilities,
  DatabaseConnection,
  DatabaseHistoryEntry,
  DatabaseResult,
  DatabaseSession,
} from '@/types';

type QueryRunState = 'idle' | 'running' | 'cancelling';

const MAX_SQL_IMPORT_BYTES = 4 * 1024 * 1024;
const SQL_IMPORT_NAME_RE = /\.(sql|ddl|txt)$/i;

const RECONNECTABLE_DB_ERROR_CODES = new Set([
  'connection_lost',
  'connect_failed',
  'session_not_found',
  'session_expired',
  'worker_affinity_lost',
  'transaction_state_error',
]);

const PG_ABORT_ON_ERROR_ENGINES = new Set(['postgresql', 'opengauss', 'gaussdb', 'kingbase']);

function shouldMarkTransactionFailed(
  err: unknown,
  engine: string | undefined,
  session: DatabaseSession | null
): boolean {
  if (!session || session.mode !== 'stateful' || session.transaction !== 'active') {
    return false;
  }
  if (!(err instanceof ApiError)) return false;
  if (err.sqlState === '25P02') return true;
  if (
    err.code === 'transaction_state_error' &&
    !/another statement is currently executing|bound to database/i.test(err.message)
  ) {
    return true;
  }
  if (engine && PG_ABORT_ON_ERROR_ENGINES.has(engine)) {
    if (
      /another statement is currently executing|bound to database/i.test(err.message) ||
      err.code === 'connect_failed' ||
      err.code === 'connection_lost' ||
      err.code === 'session_not_found' ||
      err.code === 'session_expired' ||
      err.code === 'worker_affinity_lost' ||
      err.code === 'canceled' ||
      err.code === 'cancelled'
    ) {
      return false;
    }
    return (
      Boolean(err.sqlState) || (err.status >= 400 && err.status < 500) || err.code === 'exec_failed'
    );
  }
  return false;
}

function normalizeDatabaseResults(res: DatabaseResult): DatabaseResult[] {
  return res.results && res.results.length > 0 ? res.results : [res];
}

interface Props {
  tabId: string;
  tabConnectionId: string;
  siteId: string;
  connection: DatabaseConnection | null;
  session: DatabaseSession | null;
  capabilities: DatabaseCapabilities | null;
  database?: string;
  schema?: string;
  sql: string;
  splitRatio: number;
  fontSize: number;
  defaultPageSize: number;
  offlineCachedMode: boolean;
  initialHistoryEntry?: DatabaseHistoryEntry;
  onChangeSql: (sql: string) => void;
  onImportedFileName?: (fileName: string) => void;
  onChangeSplitRatio: (ratio: number) => void;
  onSaveQuery: (name: string, sql: string) => Promise<void>;
  onRequestExport: (sql: string) => void;
  onSelectCell: (cell: SelectedGridCell | null) => void;
  onCellDoubleClick?: () => void;
  onQueryExecuted: () => void;
  onSessionUpdated?: (session: DatabaseSession) => void;
  onAuthOrDriverError?: (err: unknown) => void;
  onConnectionError?: (err: unknown) => void;
  onReconnectDatabase?: () => void;
}

export const DatabaseQueryTab: React.FC<Props> = ({
  tabId,
  tabConnectionId,
  siteId,
  connection,
  session,
  capabilities,
  database,
  schema,
  sql,
  splitRatio,
  fontSize,
  defaultPageSize,
  offlineCachedMode,
  initialHistoryEntry,
  onChangeSql,
  onImportedFileName,
  onChangeSplitRatio,
  onSaveQuery,
  onRequestExport,
  onSelectCell,
  onCellDoubleClick,
  onQueryExecuted,
  onSessionUpdated,
  onAuthOrDriverError,
  onConnectionError,
  onReconnectDatabase,
}) => {
  const { t, locale } = useI18n();
  const [cursorOffset, setCursorOffset] = useState(0);
  const [selectionRange, setSelectionRange] = useState<{ start: number; end: number }>({
    start: 0,
    end: 0,
  });
  const [maxRows, setMaxRows] = useState(defaultPageSize || 200);
  const [atomicBatch, setAtomicBatch] = useState(true);
  const [runState, setRunState] = useState<QueryRunState>('idle');
  const [results, setResults] = useState<DatabaseResult[]>([]);
  const [executedSqlByResult, setExecutedSqlByResult] = useState<string[]>([]);
  const [activeResultIdx, setActiveResultIdx] = useState(0);
  const [runError, setRunError] = useState<AppError | null>(null);
  const [selectedRowIdx, setSelectedRowIdx] = useState<number | null>(null);
  const [selectedColIdx, setSelectedColIdx] = useState<number | null>(null);

  const [saveDialogOpen, setSaveDialogOpen] = useState(false);
  const [saveName, setSaveName] = useState('');
  const [savingQuery, setSavingQuery] = useState(false);
  const [draggingSqlFile, setDraggingSqlFile] = useState(false);
  const saveNameInputRef = useRef<HTMLInputElement>(null);
  const sqlFileInputRef = useRef<HTMLInputElement>(null);
  const dragDepthRef = useRef(0);

  const containerRef = useRef<HTMLDivElement | null>(null);
  const abortRef = useRef<AbortController | null>(null);
  const fetchAbortRef = useRef<AbortController | null>(null);
  const splitDragCleanupRef = useRef<(() => void) | null>(null);
  const runSeqRef = useRef(0);
  const openCursorIdsRef = useRef<Set<string>>(new Set());
  const cursorOwnerRef = useRef<{ connId?: string; sessionId?: string }>({
    connId: connection?.id,
    sessionId: session?.session_id,
  });

  const isConnectionBound = Boolean(
    connection && (!tabConnectionId || tabConnectionId === connection.id)
  );

  const closeTrackedCursors = useCallback(
    (overrideOwner?: { connId?: string; sessionId?: string }) => {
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

  // Hydrate offline preview from history entry when opened from history
  useEffect(() => {
    const raw = initialHistoryEntry?.result_preview ?? initialHistoryEntry?.result_preview_json;
    if (!raw) return;
    try {
      const parsed = (typeof raw === 'string' ? JSON.parse(raw) : raw) as DatabaseResult;
      if (parsed && typeof parsed === 'object') {
        const normalized = normalizeDatabaseResults(parsed);
        setResults(normalized);
        setExecutedSqlByResult(
          normalized.map((item) => item.sql || initialHistoryEntry?.sql_text || '')
        );
        setActiveResultIdx(0);
      }
    } catch {
      // ignore invalid preview json
    }
  }, [initialHistoryEntry]);

  // Abort in-flight work and invalidate/close cursors whenever connection or session changes
  useEffect(() => {
    const prev = cursorOwnerRef.current;
    if (prev.connId !== connection?.id || prev.sessionId !== session?.session_id) {
      runSeqRef.current++;
      abortRef.current?.abort();
      fetchAbortRef.current?.abort();
      closeTrackedCursors(prev);
      cursorOwnerRef.current = { connId: connection?.id, sessionId: session?.session_id };
      setRunState('idle');
      setResults((cur) => cur.map((r) => ({ ...r, cursor_id: undefined, has_more: false })));
    }
  }, [closeTrackedCursors, connection?.id, session?.session_id]);

  useEffect(() => {
    return () => {
      abortRef.current?.abort();
      fetchAbortRef.current?.abort();
      splitDragCleanupRef.current?.();
      closeTrackedCursors();
    };
  }, [closeTrackedCursors]);

  const activeResult = results[activeResultIdx] ?? null;

  const isStateless = session?.mode === 'stateless';
  const cancelUnsupported = capabilities?.cancel === false;
  const canCancel = Boolean(capabilities?.cancel && !isStateless);

  const executeStatements = useCallback(
    async (mode: 'current' | 'all') => {
      if (!connection || !isConnectionBound || offlineCachedMode || runState !== 'idle') return;
      const trimmed = sql.trim();
      if (!trimmed) return;

      let targetSql = trimmed;
      let isMultiStatement = false;
      let plannedSpans: string[] = [trimmed];

      if (mode === 'current') {
        if (selectionRange.end > selectionRange.start) {
          targetSql = sql.slice(selectionRange.start, selectionRange.end).trim();
        } else {
          const hit = findStatementAtCursor(sql, cursorOffset, connection.engine);
          if (hit) targetSql = hit.text;
        }
        plannedSpans = targetSql ? [targetSql] : [];
      } else {
        const spans = splitSqlStatements(sql, connection.engine);
        if (spans.length > 1) {
          isMultiStatement = true;
          plannedSpans = spans.map((s) => s.text);
        } else if (spans.length === 1) {
          targetSql = spans[0].text;
          plannedSpans = [targetSql];
        }
      }

      if (!targetSql && !isMultiStatement) return;

      abortRef.current?.abort();
      fetchAbortRef.current?.abort();
      closeTrackedCursors();
      const ctrl = new AbortController();
      abortRef.current = ctrl;
      const seq = ++runSeqRef.current;
      setRunState('running');
      setRunError(null);

      try {
        const res = isMultiStatement
          ? await api.executeDatabase(
              siteId,
              connection.id,
              {
                sql: trimmed,
                atomic: atomicBatch,
                session_id: session?.session_id,
                database,
                schema,
                max_rows: maxRows,
              },
              ctrl.signal
            )
          : await api.queryDatabase(
              siteId,
              connection.id,
              {
                sql: targetSql,
                session_id: session?.session_id,
                database,
                schema,
                max_rows: maxRows,
              },
              ctrl.signal
            );

        const normalized = normalizeDatabaseResults(res.result);
        if (ctrl.signal.aborted || seq !== runSeqRef.current) {
          for (const item of normalized) {
            if (item.cursor_id) {
              void api
                .closeDatabaseCursor(siteId, connection.id, {
                  session_id: session?.session_id,
                  cursor_id: item.cursor_id,
                })
                .catch(() => {});
            }
          }
          return;
        }

        // Propagate backend session transaction state (none | active | failed)
        let latestSession = res.result.session;
        for (const item of normalized) {
          if (item.session) latestSession = item.session;
        }
        const hasBatchError = normalized.some(
          (item) => item.kind === 'error' || Boolean(item.error_code)
        );
        if (latestSession) {
          if (
            hasBatchError &&
            latestSession.mode === 'stateful' &&
            latestSession.transaction === 'active' &&
            (normalized.some((item) => item.sql_state === '25P02') ||
              PG_ABORT_ON_ERROR_ENGINES.has(connection.engine))
          ) {
            onSessionUpdated?.({ ...latestSession, transaction: 'failed' });
          } else {
            onSessionUpdated?.(latestSession);
          }
        } else if (
          hasBatchError &&
          session &&
          session.mode === 'stateful' &&
          session.transaction === 'active' &&
          (normalized.some((item) => item.sql_state === '25P02') ||
            PG_ABORT_ON_ERROR_ENGINES.has(connection.engine))
        ) {
          onSessionUpdated?.({ ...session, transaction: 'failed' });
        }

        setResults(normalized);
        setExecutedSqlByResult(
          normalized.map((item, idx) => item.sql || plannedSpans[idx] || targetSql)
        );
        setActiveResultIdx(0);
        for (const item of normalized) {
          if (item.cursor_id && item.has_more) {
            openCursorIdsRef.current.add(item.cursor_id);
          }
        }
        onQueryExecuted();
      } catch (err) {
        if (ctrl.signal.aborted || seq !== runSeqRef.current) return;
        if (shouldMarkTransactionFailed(err, connection.engine, session) && session) {
          onSessionUpdated?.({ ...session, transaction: 'failed' });
        }
        setRunError(classifyError(err, locale));
        onAuthOrDriverError?.(err);
        onConnectionError?.(err);
        onQueryExecuted();
      } finally {
        if (seq === runSeqRef.current) {
          setRunState('idle');
        }
      }
    },
    [
      atomicBatch,
      closeTrackedCursors,
      connection,
      cursorOffset,
      database,
      isConnectionBound,
      locale,
      maxRows,
      offlineCachedMode,
      onAuthOrDriverError,
      onConnectionError,
      onQueryExecuted,
      onSessionUpdated,
      runState,
      schema,
      selectionRange.end,
      selectionRange.start,
      session,
      siteId,
      sql,
    ]
  );

  // Cancel state machine: 'idle' -> 'running' -> 'cancelling' -> 'idle', honest feedback based on cancel response
  const handleCancel = useCallback(async () => {
    if (!connection || runState !== 'running') return;
    setRunState('cancelling');
    runSeqRef.current++;
    abortRef.current?.abort();
    fetchAbortRef.current?.abort();

    // Invalidate and close any open cursors from previous result sets
    closeTrackedCursors();
    setResults((prev) => prev.map((r) => ({ ...r, cursor_id: undefined, has_more: false })));

    try {
      if (canCancel) {
        const cancelRes = await api.cancelDatabaseQuery(siteId, connection.id, {
          session_id: session?.session_id,
        });
        if (cancelRes.cancelled === true) {
          pushToast(t('db.toast_query_cancelled'), 'success');
        } else {
          pushToast(cancelRes.message || t('db.toast_query_cancel_unconfirmed'), 'error', 4800);
        }
      } else {
        pushToast(t('db.toast_query_aborted_local'), 'info');
      }
    } catch (err) {
      pushToast(formatErrorHint(err), 'error', 4800);
    } finally {
      setRunState('idle');
    }
  }, [canCancel, closeTrackedCursors, connection, runState, session?.session_id, siteId, t]);

  const handleResetSession = useCallback(() => {
    runSeqRef.current++;
    abortRef.current?.abort();
    fetchAbortRef.current?.abort();
    closeTrackedCursors();
    setResults((prev) => prev.map((r) => ({ ...r, cursor_id: undefined, has_more: false })));
    setRunState('idle');
    onReconnectDatabase?.();
  }, [closeTrackedCursors, onReconnectDatabase]);

  const handleFetchMore = useCallback(async () => {
    if (
      !connection ||
      !isConnectionBound ||
      !activeResult?.cursor_id ||
      !activeResult.has_more ||
      offlineCachedMode ||
      runState !== 'idle'
    ) {
      return;
    }
    const seq = runSeqRef.current;
    const targetIdx = activeResultIdx;
    const cursorId = activeResult.cursor_id;
    fetchAbortRef.current?.abort();
    const ctrl = new AbortController();
    fetchAbortRef.current = ctrl;
    try {
      const res = await api.fetchDatabaseCursor(
        siteId,
        connection.id,
        {
          session_id: session?.session_id,
          cursor_id: cursorId,
          max_rows: maxRows,
        },
        ctrl.signal
      );
      if (ctrl.signal.aborted || seq !== runSeqRef.current) {
        if (res.result.cursor_id) {
          void api
            .closeDatabaseCursor(siteId, connection.id, {
              session_id: session?.session_id,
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
      setResults((prev) =>
        prev.map((item, idx) => {
          if (idx !== targetIdx || item.cursor_id !== cursorId) return item;
          return {
            ...item,
            rows: [...(item.rows || []), ...(res.result.rows || [])],
            row_count: (item.rows?.length || 0) + (res.result.rows?.length || 0),
            has_more: res.result.has_more,
            cursor_id: res.result.cursor_id,
            truncated: item.truncated || res.result.truncated,
            budget_exhausted: res.result.budget_exhausted,
          };
        })
      );
    } catch (err) {
      if (ctrl.signal.aborted || seq !== runSeqRef.current) return;
      pushToast(formatErrorHint(err), 'error');
      onConnectionError?.(err);
    }
  }, [
    activeResult,
    activeResultIdx,
    connection,
    isConnectionBound,
    maxRows,
    offlineCachedMode,
    onConnectionError,
    runState,
    session?.session_id,
    siteId,
  ]);

  const handleSplitPointerDown = useCallback(
    (e: React.PointerEvent<HTMLDivElement>) => {
      e.preventDefault();
      splitDragCleanupRef.current?.();
      const container = containerRef.current;
      if (!container) return;
      const rect = container.getBoundingClientRect();
      let finished = false;
      const onMove = (moveEv: PointerEvent) => {
        const rel = (moveEv.clientY - rect.top) / Math.max(1, rect.height);
        const clamped = Math.max(0.2, Math.min(0.8, Math.round(rel * 100) / 100));
        onChangeSplitRatio(clamped);
      };
      const cleanup = () => {
        if (finished) return;
        finished = true;
        window.removeEventListener('pointermove', onMove);
        window.removeEventListener('pointerup', cleanup);
        window.removeEventListener('pointercancel', cleanup);
        window.removeEventListener('blur', cleanup);
        if (splitDragCleanupRef.current === cleanup) {
          splitDragCleanupRef.current = null;
        }
      };
      splitDragCleanupRef.current = cleanup;
      window.addEventListener('pointermove', onMove);
      window.addEventListener('pointerup', cleanup);
      window.addEventListener('pointercancel', cleanup);
      window.addEventListener('blur', cleanup);
    },
    [onChangeSplitRatio]
  );

  const handleSaveSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!saveName.trim() || !sql.trim()) return;
    setSavingQuery(true);
    try {
      await onSaveQuery(saveName.trim(), sql);
      setSaveDialogOpen(false);
      setSaveName('');
    } finally {
      setSavingQuery(false);
    }
  };

  const importLocalSqlFile = useCallback(
    async (file: File) => {
      if (file.size > MAX_SQL_IMPORT_BYTES) {
        pushToast(t('db.import_sql_too_large'), 'error', 4500);
        return;
      }
      try {
        const text = await file.text();
        onChangeSql(text);
        onImportedFileName?.(file.name);
        pushToast(
          t('db.import_sql_loaded', { name: file.name, size: formatBytes(file.size) }),
          'success'
        );
      } catch (err) {
        const error = err instanceof Error ? err.message : String(err);
        pushToast(t('db.import_sql_failed', { error }), 'error', 4500);
      }
    },
    [onChangeSql, onImportedFileName, t]
  );

  const handleSqlFileInputChange = (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    e.target.value = '';
    if (!file) return;
    void importLocalSqlFile(file);
  };

  const handleEditorDragEnter = (e: React.DragEvent<HTMLDivElement>) => {
    if (!e.dataTransfer.types.includes('Files')) return;
    e.preventDefault();
    dragDepthRef.current += 1;
    setDraggingSqlFile(true);
  };

  const handleEditorDragOver = (e: React.DragEvent<HTMLDivElement>) => {
    if (!e.dataTransfer.types.includes('Files')) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = 'copy';
  };

  const handleEditorDragLeave = (e: React.DragEvent<HTMLDivElement>) => {
    if (!e.dataTransfer.types.includes('Files')) return;
    e.preventDefault();
    dragDepthRef.current = Math.max(0, dragDepthRef.current - 1);
    if (dragDepthRef.current === 0) {
      setDraggingSqlFile(false);
    }
  };

  const handleEditorDrop = (e: React.DragEvent<HTMLDivElement>) => {
    dragDepthRef.current = 0;
    setDraggingSqlFile(false);
    const file = e.dataTransfer.files?.[0];
    if (!file) return;
    e.preventDefault();
    const isSqlLike =
      SQL_IMPORT_NAME_RE.test(file.name) || file.type.includes('sql') || file.type === 'text/plain';
    if (!isSqlLike) {
      pushToast(t('db.import_sql_failed', { error: file.name }), 'error', 4500);
      return;
    }
    void importLocalSqlFile(file);
  };

  const editorPercent = Math.round(Math.max(0.2, Math.min(0.8, splitRatio)) * 100);

  const hasSelection = selectionRange.end > selectionRange.start;
  const statementCount = useMemo(
    () => splitSqlStatements(sql, connection?.engine).length,
    [connection?.engine, sql]
  );

  const exportTargetSql = useMemo(() => {
    const activeExecuted = executedSqlByResult[activeResultIdx]?.trim();
    if (activeExecuted) return activeExecuted;
    const hit = findStatementAtCursor(sql, cursorOffset, connection?.engine);
    return hit?.text || sql.trim();
  }, [activeResultIdx, connection?.engine, cursorOffset, executedSqlByResult, sql]);

  const activeExecutedSql = executedSqlByResult[activeResultIdx]?.trim() || '';

  const activeResultError = useMemo<AppError | null>(() => {
    if (!activeResult || (activeResult.kind !== 'error' && !activeResult.error_code)) {
      return null;
    }
    return classifyError(
      new ApiError(activeResult.error_code || 'exec_failed', activeResult.error_message || '', 0, {
        sqlState: activeResult.sql_state,
        vendorCode:
          activeResult.vendor_code !== undefined ? String(activeResult.vendor_code) : undefined,
      }),
      locale
    );
  }, [activeResult, locale]);

  const showReconnectAction = Boolean(
    runError && RECONNECTABLE_DB_ERROR_CODES.has(runError.code) && onReconnectDatabase
  );
  const showBatchReconnectAction = Boolean(
    activeResultError &&
    RECONNECTABLE_DB_ERROR_CODES.has(activeResultError.code) &&
    onReconnectDatabase
  );

  return (
    <div
      ref={containerRef}
      data-testid="db-query-tab"
      className="flex min-h-0 flex-1 flex-col overflow-hidden"
    >
      {/* Query Toolbar */}
      <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-border bg-background px-3 py-2">
        <div className="flex flex-wrap items-center gap-2">
          <Button
            type="button"
            size="xs"
            variant="default"
            disabled={
              !connection ||
              !isConnectionBound ||
              offlineCachedMode ||
              runState !== 'idle' ||
              !sql.trim()
            }
            data-testid="db-query-run-btn"
            onClick={() => void executeStatements('current')}
          >
            {runState === 'running' ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <HugeiconsIcon icon={PlayIcon} strokeWidth={2} data-icon="inline-start" />
            )}
            {hasSelection ? t('db.run_selected') : t('db.run_current')}
          </Button>

          {statementCount > 1 && (
            <Button
              type="button"
              size="xs"
              variant="outline"
              disabled={
                !connection || !isConnectionBound || offlineCachedMode || runState !== 'idle'
              }
              data-testid="db-query-run-all-btn"
              onClick={() => void executeStatements('all')}
            >
              {t('db.run_all', { count: statementCount })}
            </Button>
          )}

          {runState !== 'idle' &&
            (canCancel ? (
              <Button
                type="button"
                size="xs"
                variant="destructive"
                disabled={runState === 'cancelling'}
                data-testid="db-query-cancel-btn"
                onClick={() => void handleCancel()}
              >
                {runState === 'cancelling' ? (
                  <Spinner data-icon="inline-start" />
                ) : (
                  <HugeiconsIcon icon={StopIcon} strokeWidth={2} data-icon="inline-start" />
                )}
                {runState === 'cancelling' ? t('db.cancelling') : t('common.cancel')}
              </Button>
            ) : cancelUnsupported && !isStateless && onReconnectDatabase ? (
              <Button
                type="button"
                size="xs"
                variant="outline"
                data-testid="db-query-reset-session-btn"
                onClick={handleResetSession}
              >
                <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
                {t('db.reset_session')}
              </Button>
            ) : (
              <Button
                type="button"
                size="xs"
                variant="destructive"
                disabled={runState === 'cancelling'}
                data-testid="db-query-cancel-btn"
                onClick={() => void handleCancel()}
              >
                {runState === 'cancelling' ? (
                  <Spinner data-icon="inline-start" />
                ) : (
                  <HugeiconsIcon icon={StopIcon} strokeWidth={2} data-icon="inline-start" />
                )}
                {runState === 'cancelling' ? t('db.cancelling') : t('db.stop_waiting')}
              </Button>
            ))}

          {(isStateless || capabilities?.transactions_batch) && (
            <label className="inline-flex items-center gap-2 text-xs text-muted-foreground">
              <Switch
                checked={atomicBatch}
                onCheckedChange={setAtomicBatch}
                data-testid="db-query-atomic-switch"
              />
              <span>{t('db.atomic_batch')}</span>
            </label>
          )}
        </div>

        <div className="flex items-center gap-2">
          <NativeSelect
            size="sm"
            aria-label={t('db.max_rows_label')}
            data-testid="db-query-max-rows"
            value={String(maxRows)}
            onChange={(e) => setMaxRows(Number(e.target.value))}
            className="w-24 [&_select]:h-7 [&_select]:py-0 [&_select]:font-mono [&_select]:text-xs"
          >
            <NativeSelectOption value="50">50</NativeSelectOption>
            <NativeSelectOption value="200">200</NativeSelectOption>
            <NativeSelectOption value="500">500</NativeSelectOption>
            <NativeSelectOption value="1000">1000</NativeSelectOption>
          </NativeSelect>

          <input
            ref={sqlFileInputRef}
            type="file"
            accept=".sql,.ddl,.txt,text/sql,application/sql"
            className="hidden"
            onChange={handleSqlFileInputChange}
            data-testid="db-query-import-sql-input"
          />
          <TooltipLabel content={t('db.import_sql_tooltip')} side="bottom">
            <Button
              type="button"
              size="xs"
              variant="ghost"
              data-testid="db-query-import-sql-btn"
              onClick={() => sqlFileInputRef.current?.click()}
            >
              <HugeiconsIcon icon={Upload01Icon} strokeWidth={2} data-icon="inline-start" />
              {t('db.import_sql_file')}
            </Button>
          </TooltipLabel>

          <Button
            type="button"
            size="xs"
            variant="ghost"
            disabled={!sql.trim()}
            data-testid="db-query-save-btn"
            onClick={() => setSaveDialogOpen(true)}
          >
            <HugeiconsIcon icon={Bookmark01Icon} strokeWidth={2} data-icon="inline-start" />
            {t('db.save_query')}
          </Button>

          <Button
            type="button"
            size="xs"
            variant="ghost"
            disabled={!connection || !isConnectionBound || offlineCachedMode || !exportTargetSql}
            data-testid="db-query-export-btn"
            onClick={() => onRequestExport(exportTargetSql)}
          >
            <HugeiconsIcon icon={Download01Icon} strokeWidth={2} data-icon="inline-start" />
            {t('db.export')}
          </Button>
        </div>
      </div>

      {/* Top Pane: SQL Editor */}
      <div
        className="relative flex min-h-0 flex-col overflow-hidden"
        style={{ height: `${editorPercent}%` }}
        onDragEnter={handleEditorDragEnter}
        onDragOver={handleEditorDragOver}
        onDragLeave={handleEditorDragLeave}
        onDrop={handleEditorDrop}
      >
        <DatabaseSqlEditor
          value={sql}
          cursorOffset={cursorOffset}
          fontSize={fontSize}
          onChange={onChangeSql}
          onCursorChange={(offset, start, end) => {
            setCursorOffset(offset);
            setSelectionRange({ start, end });
          }}
          onRunCurrent={() => void executeStatements('current')}
          onRunAll={() => void executeStatements('all')}
        />
        {draggingSqlFile && (
          <div
            data-testid="db-query-drop-overlay"
            className="pointer-events-none absolute inset-2 z-20 flex items-center justify-center rounded-md border-2 border-dashed border-primary bg-background/85 text-xs font-medium text-primary backdrop-blur-xs"
          >
            {t('db.import_sql_tooltip')}
          </div>
        )}
      </div>

      {/* Horizontal Split Handle */}
      <div
        role="separator"
        aria-orientation="horizontal"
        aria-label={t('db.resize_query_split')}
        onPointerDown={handleSplitPointerDown}
        className="h-1 shrink-0 cursor-row-resize border-y border-border/80 bg-muted/40 transition-colors hover:bg-primary/40"
      />

      {/* Bottom Pane: Multi-statement Results */}
      <div className="flex min-h-0 flex-1 flex-col overflow-hidden bg-background">
        {results.length > 1 && (
          <ScrollArea
            orientation="horizontal"
            variant="compact"
            className="shrink-0 border-b border-border bg-muted/20"
            viewportClassName="flex items-center gap-1 px-2 py-1"
            data-testid="db-query-result-tabs"
          >
            {results.map((r, idx) => {
              const isResultErr = r.kind === 'error' || Boolean(r.error_code);
              return (
                <button
                  key={idx}
                  type="button"
                  title={isResultErr ? r.error_message || r.error_code : undefined}
                  data-testid={`db-query-result-tab-${idx}`}
                  onClick={() => setActiveResultIdx(idx)}
                  className={cn(
                    'inline-flex items-center gap-1 rounded-sm px-2 py-1 font-mono text-2xs transition-colors',
                    idx === activeResultIdx
                      ? 'bg-background font-medium text-foreground shadow-xs ring-1 ring-border'
                      : 'text-muted-foreground hover:text-foreground'
                  )}
                >
                  <span>{t('db.result_tab_label', { index: idx + 1 })}</span>
                  {isResultErr ? (
                    <Badge variant="destructive" className="h-4 px-1 text-3xs">
                      <span>ERR</span>
                    </Badge>
                  ) : r.kind === 'update' ? (
                    <span className="text-3xs text-status-ok">({r.affected_rows ?? 0})</span>
                  ) : (
                    <span className="text-3xs text-muted-foreground">({r.rows?.length ?? 0})</span>
                  )}
                </button>
              );
            })}
          </ScrollArea>
        )}

        {runError ? (
          <div className="flex flex-col gap-2 p-4">
            <ErrorFeedbackPanel error={runError} showTechnicalDetails />
            {showReconnectAction && (
              <div>
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  data-testid="db-query-reconnect-btn"
                  onClick={onReconnectDatabase}
                >
                  <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
                  {t('db.reconnect_database')}
                </Button>
              </div>
            )}
          </div>
        ) : !activeResult ? (
          <div className="flex flex-1 items-center justify-center p-4">
            <EmptyState
              size="card"
              data-testid="db-query-results-empty"
              icon={{ name: 'terminal', tone: 'neutral' }}
              title={t('db.query_empty_title')}
              description={t('db.query_empty_desc')}
            />
          </div>
        ) : activeResultError ? (
          <ScrollArea
            className="min-h-0 flex-1"
            viewportClassName="flex flex-col gap-3 p-4"
            data-testid="db-query-batch-error"
          >
            <ErrorFeedbackPanel error={activeResultError} showTechnicalDetails />
            {activeExecutedSql && (
              <div className="flex flex-col gap-1">
                <span className="text-2xs font-medium text-muted-foreground">
                  {t('db.batch_error_statement', { index: activeResultIdx + 1 })}
                </span>
                <ScrollArea
                  as="pre"
                  orientation="horizontal"
                  className="rounded-md border border-border bg-muted/30"
                  viewportClassName="p-3 pb-4 font-mono text-xs text-foreground select-text"
                  padContent={false}
                >
                  {activeExecutedSql}
                </ScrollArea>
              </div>
            )}
            {showBatchReconnectAction && (
              <div>
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  data-testid="db-query-reconnect-btn"
                  onClick={onReconnectDatabase}
                >
                  <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
                  {t('db.reconnect_database')}
                </Button>
              </div>
            )}
          </ScrollArea>
        ) : activeResult.kind === 'raw_text' ? (
          <ScrollArea
            as="pre"
            orientation="both"
            className="min-h-0 flex-1"
            viewportClassName="p-3 pr-4 pb-4 font-mono text-xs leading-relaxed text-foreground select-text"
            padContent={false}
          >
            {activeResult.raw_text || ''}
          </ScrollArea>
        ) : activeResult.kind === 'update' &&
          (!activeResult.columns || activeResult.columns.length === 0) ? (
          <div
            data-testid="db-query-update-result"
            className="flex flex-1 flex-col items-center justify-center gap-2 p-6 text-center"
          >
            <Badge variant="outline" className="border-status-ok/50 text-status-ok">
              <span>{t('db.update_succeeded')}</span>
            </Badge>
            <p className="font-mono text-xs text-foreground">
              {t('db.affected_rows_summary', {
                count: activeResult.affected_rows ?? 0,
                ms: activeResult.elapsed_ms ?? 0,
              })}
            </p>
          </div>
        ) : (
          <DatabaseDataGrid
            tabId={tabId}
            columns={activeResult.columns ?? []}
            rows={activeResult.rows ?? []}
            loading={runState === 'running'}
            elapsedMs={activeResult.elapsed_ms}
            hasMore={activeResult.has_more}
            cursorId={activeResult.cursor_id}
            truncated={activeResult.truncated}
            budgetExhausted={activeResult.budget_exhausted}
            engine={connection?.engine}
            database={database}
            schema={schema}
            selectedRowIndex={selectedRowIdx}
            selectedColumnIndex={selectedColIdx}
            onSelectCell={(cell) => {
              setSelectedRowIdx(cell.rowIndex);
              setSelectedColIdx(cell.columnIndex);
              onSelectCell({ ...cell, tabId });
            }}
            onCellDoubleClick={onCellDoubleClick}
            onFetchMore={handleFetchMore}
          />
        )}
      </div>

      {/* Save Query Dialog */}
      <Dialog open={saveDialogOpen} onOpenChange={setSaveDialogOpen}>
        <DialogContent
          initialFocus={saveNameInputRef}
          className="sm:max-w-md"
          data-testid="db-save-query-dialog"
        >
          <DialogHeader>
            <DialogTitle>{t('db.save_query_title')}</DialogTitle>
          </DialogHeader>
          <form onSubmit={handleSaveSubmit} className="flex flex-col gap-4">
            <Field>
              <FieldLabel htmlFor="db-saved-query-name">{t('db.save_query_name')}</FieldLabel>
              <Input
                ref={saveNameInputRef}
                id="db-saved-query-name"
                size="sm"
                value={saveName}
                onChange={(e) => setSaveName(e.target.value)}
                placeholder={t('db.save_query_placeholder')}
                data-testid="db-save-query-name-input"
                required
              />
            </Field>
            <DialogFooter>
              <Button
                type="button"
                size="sm"
                variant="outline"
                onClick={() => setSaveDialogOpen(false)}
              >
                {t('common.cancel')}
              </Button>
              <Button
                type="submit"
                size="sm"
                disabled={savingQuery || !saveName.trim()}
                data-testid="db-save-query-submit-btn"
              >
                {savingQuery && <Spinner data-icon="inline-start" />}
                {t('common.save')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </div>
  );
};
