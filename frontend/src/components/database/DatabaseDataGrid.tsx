import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  ArrowDown01Icon,
  Copy01Icon,
  Delete02Icon,
  Image01Icon,
  Key01Icon,
  UndoIcon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import type { FlushedInlineEdit } from '@/components/database/databaseTabHelpers';
import {
  detectImageMimeFromBase64,
  formatRowsAsInsertSQL,
  formatRowsAsJSON,
  formatRowsAsTSV,
  isBinaryCell,
} from '@/components/database/dbUtils';
import { formatBytes } from '@/components/diagnostics/formatters';
import { EmptyState } from '@/components/empty/EmptyState';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { Input } from '@/components/ui/input';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Skeleton } from '@/components/ui/skeleton';
import { Spinner } from '@/components/ui/spinner';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { pushToast } from '@/components/ui/toast';
import { useVirtualTableRows } from '@/hooks/useVirtualTableRows';
import { copyText } from '@/lib/clipboard';
import { useI18n, type TranslateFn } from '@/lib/i18n';
import type { DatabaseCellValue, DatabaseColumnMeta, DatabaseStagedMutation } from '@/types';

export interface SelectedGridCell {
  tabId?: string;
  rowKey?: string;
  rowIndex: number;
  columnIndex: number;
  column: DatabaseColumnMeta;
  value: DatabaseCellValue;
  row: Record<string, DatabaseCellValue>;
  isNewRow?: boolean;
  mutationId?: string;
}

interface Props {
  tabId?: string;
  columns: DatabaseColumnMeta[];
  rows: DatabaseCellValue[][];
  rowKeys?: string[];
  loading?: boolean;
  elapsedMs?: number;
  hasMore?: boolean;
  canFetchMore?: boolean;
  cursorId?: string;
  truncated?: boolean;
  budgetExhausted?: boolean;
  engine?: string;
  database?: string;
  schema?: string;
  tableName?: string;
  editable?: boolean;
  editingDisabled?: boolean;
  sortColumn?: string;
  sortDirection?: 'asc' | 'desc';
  stagedMutations?: DatabaseStagedMutation[];
  failedMutationId?: string | null;
  selectedRowKey?: string | null;
  selectedRowIndex?: number | null;
  selectedColumnIndex?: number | null;
  onSortColumn?: (colName: string) => void;
  onSelectCell?: (cell: SelectedGridCell) => void;
  onCellDoubleClick?: () => void;
  onStageCellEdit?: (
    rowKey: string,
    rowIndex: number,
    colName: string,
    nextValue: DatabaseCellValue
  ) => void;
  onStageInsertEdit?: (mutationId: string, colName: string, nextValue: DatabaseCellValue) => void;
  onRemoveInsertDraft?: (mutationId: string) => void;
  onToggleDeleteRow?: (rowKey: string, rowIndex: number) => void;
  onFetchMore?: () => Promise<void> | void;
  flushPendingEditRef?: React.MutableRefObject<(() => FlushedInlineEdit | null) | null>;
}

const DEFAULT_COL_WIDTH = 160;
const MIN_COL_WIDTH = 72;
const MAX_COL_WIDTH = 560;

function renderCellContent(
  val: DatabaseCellValue,
  col: DatabaseColumnMeta,
  t: TranslateFn
): React.ReactNode {
  if (val === null || val === undefined) {
    return (
      <span
        data-cell-kind="null"
        className="inline-flex items-center rounded-sm bg-muted/80 px-1 font-mono text-3xs italic text-muted-foreground"
      >
        NULL
      </span>
    );
  }
  if (isBinaryCell(val)) {
    const imgMime = detectImageMimeFromBase64(val.$bin);
    return (
      <span
        data-cell-kind="binary"
        className="inline-flex items-center gap-1 rounded-sm border border-border bg-muted/50 px-1 font-mono text-3xs text-foreground"
      >
        {imgMime && (
          <HugeiconsIcon icon={Image01Icon} strokeWidth={2} className="size-3 text-primary" />
        )}
        <span>{t('db.cell_blob_size', { size: formatBytes(val.size) })}</span>
        {val.truncated && <span className="text-status-warn">*</span>}
      </span>
    );
  }
  const strVal = String(val);
  if (strVal === '') {
    return (
      <span className="font-mono text-3xs italic text-muted-foreground/70">
        {t('db.cell_empty_string')}
      </span>
    );
  }
  if (col.kind === 'bool') {
    const truthy = strVal === 'true' || strVal === '1' || strVal === 't';
    return (
      <Badge
        variant="outline"
        className={cn(
          'h-4 px-1 font-mono text-3xs',
          truthy ? 'border-status-ok/50 text-status-ok' : 'text-muted-foreground'
        )}
      >
        <span>{strVal}</span>
      </Badge>
    );
  }
  return (
    <span
      data-cell-kind={col.kind || 'text'}
      className="block truncate font-mono text-xs text-foreground select-text"
    >
      {strVal.replace(/\r?\n/g, ' ↵ ')}
    </span>
  );
}

interface DatabaseGridRowProps {
  rIdx: number;
  row: DatabaseCellValue[];
  rowKey: string;
  selectionId: string;
  columns: DatabaseColumnMeta[];
  columnCellStyles: readonly React.CSSProperties[];
  editable: boolean;
  editingDisabled: boolean;
  canInteractEdit: boolean;
  isRowSelected: boolean;
  isRowFocused: boolean;
  focusedColumnIndex: number | null;
  isDeleted: boolean;
  isFailedRow: boolean;
  stagedUpdate?: DatabaseStagedMutation;
  editingColName: string | null;
  editingDraft: string;
  failedRowRef: React.RefObject<HTMLTableRowElement | null>;
  onToggleRowSelect: (selectionId: string, checked: boolean) => void;
  onToggleDeleteRow?: (rowKey: string, rowIndex: number) => void;
  onSelectDataCell: (
    rIdx: number,
    row: DatabaseCellValue[],
    rowKey: string,
    cIdx: number,
    col: DatabaseColumnMeta,
    effectiveVal: DatabaseCellValue
  ) => void;
  onCellDoubleClick?: () => void;
  onStartRowEdit: (
    editKey: string,
    rowKey: string,
    rIdx: number,
    colName: string,
    initialDraft: string
  ) => void;
  onEditDraftChange: (draft: string) => void;
  onCommitInlineEdit: (nextVal: DatabaseCellValue, force?: boolean) => void;
  onCancelInlineEdit: () => void;
  t: TranslateFn;
}

const DatabaseGridRow = React.memo(function DatabaseGridRow({
  rIdx,
  row,
  rowKey,
  selectionId,
  columns,
  columnCellStyles,
  editable,
  editingDisabled,
  canInteractEdit,
  isRowSelected,
  isRowFocused,
  focusedColumnIndex,
  isDeleted,
  isFailedRow,
  stagedUpdate,
  editingColName,
  editingDraft,
  failedRowRef,
  onToggleRowSelect,
  onToggleDeleteRow,
  onSelectDataCell,
  onCellDoubleClick,
  onStartRowEdit,
  onEditDraftChange,
  onCommitInlineEdit,
  onCancelInlineEdit,
  t,
}: DatabaseGridRowProps) {
  return (
    <TableRow
      ref={isFailedRow ? failedRowRef : undefined}
      data-vrow-id={selectionId}
      data-testid={`db-grid-row-${rIdx}`}
      className={cn(
        'border-0 transition-colors hover:bg-muted/40',
        isRowSelected && 'bg-primary/5',
        isRowFocused && 'bg-accent/50',
        isDeleted && 'bg-destructive/10 line-through opacity-75',
        isFailedRow && 'bg-destructive/20 ring-1 ring-inset ring-destructive'
      )}
    >
      <TableCell
        align="center"
        className="whitespace-nowrap border-r border-border/60 px-2 py-1 font-mono text-3xs tabular-nums text-muted-foreground"
      >
        {rIdx + 1}
        {stagedUpdate ? '*' : ''}
      </TableCell>
      <TableCell
        align="center"
        className="whitespace-nowrap border-r border-border/60 px-2 py-1 [&:has([role=checkbox])]:pr-2"
      >
        <Checkbox
          aria-label={t('db.select_row_aria', { row: rIdx + 1 })}
          checked={isRowSelected}
          onCheckedChange={(checked) => onToggleRowSelect(selectionId, checked)}
        />
      </TableCell>
      {editable && (
        <TableCell align="center" className="whitespace-nowrap border-r border-border/60 px-1 py-1">
          <Button
            type="button"
            size="icon-xs"
            variant={isDeleted ? 'secondary' : 'ghost'}
            disabled={editingDisabled || !rowKey}
            aria-label={isDeleted ? t('db.undo_delete_row') : t('db.mark_delete_row')}
            data-testid={`db-grid-delete-row-${rIdx}`}
            onClick={() => {
              if (rowKey) onToggleDeleteRow?.(rowKey, rIdx);
            }}
          >
            <HugeiconsIcon
              icon={isDeleted ? UndoIcon : Delete02Icon}
              strokeWidth={2}
              className={isDeleted ? 'text-foreground' : 'text-destructive/80'}
            />
          </Button>
        </TableCell>
      )}
      {columns.map((col, cIdx) => {
        const baseVal = row[cIdx] ?? null;
        const isCellModified = Boolean(stagedUpdate && col.name in stagedUpdate.values);
        const effectiveVal = isCellModified ? stagedUpdate!.values[col.name] : baseVal;
        const editKey = rowKey ? `row:${rowKey}:${col.name}` : `row:${rIdx}:${col.name}`;
        const isEditing = editingColName === col.name;
        const isCellFocused = focusedColumnIndex === cIdx;

        return (
          <TableCell
            key={col.name}
            data-testid={`db-grid-cell-${rIdx}-${col.name}`}
            style={columnCellStyles[cIdx]}
            className={cn(
              'overflow-hidden whitespace-nowrap border-r border-border/60 px-2 py-1 align-middle',
              isCellModified && 'bg-status-warn/15',
              isCellFocused && 'ring-1 ring-inset ring-primary'
            )}
            onClick={(e) => {
              if (e.detail >= 2) {
                onCellDoubleClick?.();
                return;
              }
              onSelectDataCell(rIdx, row, rowKey, cIdx, col, effectiveVal);
            }}
            onDoubleClick={() => {
              onCellDoubleClick?.();
              if (!canInteractEdit || !rowKey || isDeleted || isBinaryCell(effectiveVal)) {
                return;
              }
              onStartRowEdit(
                editKey,
                rowKey,
                rIdx,
                col.name,
                effectiveVal === null ? '' : String(effectiveVal)
              );
            }}
          >
            {isEditing ? (
              <div className="flex items-center gap-1">
                <Input
                  size="sm"
                  // oxlint-disable-next-line jsx-a11y/no-autofocus -- non-modal inline grid cell editor
                  autoFocus
                  aria-label={t('db.cell_edit_label')}
                  value={editingDraft}
                  onChange={(e) => onEditDraftChange(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter') {
                      e.preventDefault();
                      onCommitInlineEdit(editingDraft);
                    } else if (e.key === 'Escape') {
                      e.preventDefault();
                      onCancelInlineEdit();
                    }
                  }}
                  onBlur={() => onCommitInlineEdit(editingDraft)}
                  className="h-6 px-1 font-mono text-xs"
                  data-testid="db-grid-cell-editor"
                />
                <button
                  type="button"
                  onMouseDown={(e) => {
                    e.preventDefault();
                    onCommitInlineEdit(null, effectiveVal !== null);
                  }}
                  className="shrink-0 rounded-sm border border-border px-1 font-mono text-3xs text-muted-foreground hover:text-foreground"
                >
                  NULL
                </button>
              </div>
            ) : (
              renderCellContent(effectiveVal, col, t)
            )}
          </TableCell>
        );
      })}
    </TableRow>
  );
});

export const DatabaseDataGrid: React.FC<Props> = ({
  tabId,
  columns,
  rows,
  rowKeys,
  loading = false,
  elapsedMs,
  hasMore = false,
  canFetchMore,
  cursorId,
  truncated = false,
  budgetExhausted = false,
  engine,
  database,
  schema,
  tableName = '',
  editable = false,
  editingDisabled = false,
  sortColumn,
  sortDirection = 'asc',
  stagedMutations = [],
  failedMutationId = null,
  selectedRowKey = null,
  selectedRowIndex = null,
  selectedColumnIndex = null,
  onSortColumn,
  onSelectCell,
  onCellDoubleClick,
  onStageCellEdit,
  onStageInsertEdit,
  onRemoveInsertDraft,
  onToggleDeleteRow,
  onFetchMore,
  flushPendingEditRef,
}) => {
  const { t } = useI18n();
  const [colWidths, setColWidths] = useState<Record<string, number>>({});
  const [selectedRowIds, setSelectedRowIds] = useState<Set<string>>(() => new Set());
  const [editingCell, setEditingCell] = useState<{
    key: string;
    rowKey?: string;
    rowIndex?: number;
    mutationId?: string;
    colName: string;
    draft: string;
    dirty: boolean;
  } | null>(null);
  const [fetchingMore, setFetchingMore] = useState(false);
  const fetchingMoreRef = useRef(false);
  const gridRootRef = useRef<HTMLDivElement | null>(null);
  const failedRowRef = useRef<HTMLTableRowElement | null>(null);
  const resizeCleanupRef = useRef<(() => void) | null>(null);
  const editingCellRef = useRef(editingCell);
  editingCellRef.current = editingCell;

  const canInteractEdit = editable && !editingDisabled;

  const rowKeyCounts = useMemo(() => {
    const counts = new Map<string, number>();
    if (!rowKeys) return counts;
    for (const rk of rowKeys) {
      if (!rk) continue;
      counts.set(rk, (counts.get(rk) ?? 0) + 1);
    }
    return counts;
  }, [rowKeys]);

  const hasUniqueRowKeys = useMemo(() => {
    if (!rowKeys || rows.length === 0) return false;
    return rows.every((_, idx) => {
      const rk = rowKeys[idx];
      return Boolean(rk) && rowKeyCounts.get(rk) === 1;
    });
  }, [rowKeyCounts, rowKeys, rows]);

  const getRowSelectionId = useCallback(
    (rIdx: number): string => {
      if (hasUniqueRowKeys && rowKeys?.[rIdx]) {
        return `rk:${rowKeys[rIdx]}`;
      }
      return `idx:${rIdx}`;
    },
    [hasUniqueRowKeys, rowKeys]
  );

  // Reset or prune row selection and inline editor when dataset changes after sort/filter/reload
  useEffect(() => {
    setEditingCell(null);
    if (hasUniqueRowKeys && rowKeys) {
      const liveIds = new Set(rows.map((_, i) => `rk:${rowKeys[i]}`));
      setSelectedRowIds((prev) => {
        if (prev.size === 0) return prev;
        let changed = false;
        const next = new Set<string>();
        for (const id of prev) {
          if (liveIds.has(id)) next.add(id);
          else changed = true;
        }
        return changed ? next : prev;
      });
    } else {
      setSelectedRowIds(new Set());
    }
  }, [columns, hasUniqueRowKeys, rowKeys, rows, sortColumn, sortDirection, tableName]);

  // Close inline editor when editing is frozen (e.g. during batch commit)
  useEffect(() => {
    if (editingDisabled) {
      setEditingCell(null);
    }
  }, [editingDisabled]);

  useEffect(() => {
    return () => {
      resizeCleanupRef.current?.();
    };
  }, []);

  const insertDrafts = useMemo(
    () => stagedMutations.filter((m) => m.op === 'insert'),
    [stagedMutations]
  );

  const updatesByRowKey = useMemo(() => {
    const map = new Map<string, DatabaseStagedMutation>();
    for (const m of stagedMutations) {
      if (m.op === 'update' && m.rowKey) {
        map.set(m.rowKey, m);
      }
    }
    return map;
  }, [stagedMutations]);

  const deletesByRowKey = useMemo(() => {
    const map = new Map<string, DatabaseStagedMutation>();
    for (const m of stagedMutations) {
      if (m.op === 'delete' && m.rowKey) {
        map.set(m.rowKey, m);
      }
    }
    return map;
  }, [stagedMutations]);

  const gridResetKey = `${tabId ?? ''}:${tableName}:${sortColumn ?? ''}:${sortDirection}`;
  const {
    viewportCallbackRef: gridViewportRef,
    tbodyRef: gridTbodyRef,
    virtualLayout: gridVirtualLayout,
    scrollToRowIndex: scrollToGridRow,
  } = useVirtualTableRows({
    items: rows,
    getItemId: (_, idx) => getRowSelectionId(idx),
    estimatedRowHeight: 34,
    overscan: 16,
    headerHeight: 44,
    defaultViewportHeight: 520,
    resetKey: gridResetKey,
  });

  const visibleRows = useMemo(
    () => rows.slice(gridVirtualLayout.startIndex, gridVirtualLayout.endIndex),
    [gridVirtualLayout.endIndex, gridVirtualLayout.startIndex, rows]
  );

  // Scroll failed staged mutation row into view on constraint conflict
  useEffect(() => {
    if (!failedMutationId) return;
    if (rowKeys) {
      const failedIdx = rows.findIndex((_, idx) => {
        const rk = rowKeys[idx];
        if (!rk) return false;
        const upd = updatesByRowKey.get(rk);
        const del = deletesByRowKey.get(rk);
        return upd?.id === failedMutationId || del?.id === failedMutationId;
      });
      if (failedIdx >= 0) {
        scrollToGridRow(failedIdx, { align: 'center', flush: true });
      }
    }
    if (failedRowRef.current) {
      failedRowRef.current.scrollIntoView({ block: 'center', behavior: 'smooth' });
    }
  }, [deletesByRowKey, failedMutationId, rowKeys, rows, scrollToGridRow, updatesByRowKey]);

  const colWidthVars = useMemo((): React.CSSProperties => {
    const style: Record<string, string> = {};
    columns.forEach((col, cIdx) => {
      style[`--db-col-${cIdx}`] = `${colWidths[col.name] ?? DEFAULT_COL_WIDTH}px`;
    });
    return style;
  }, [colWidths, columns]);

  const columnCellStyles = useMemo(
    () =>
      columns.map((_, cIdx): React.CSSProperties => {
        const refVar = `var(--db-col-${cIdx})`;
        return { width: refVar, minWidth: refVar, maxWidth: refVar };
      }),
    [columns]
  );

  const handleResizePointerDown = useCallback(
    (colName: string, colIdx: number, e: React.PointerEvent<HTMLDivElement>) => {
      e.preventDefault();
      e.stopPropagation();
      resizeCleanupRef.current?.();
      const startX = e.clientX;
      const startW = colWidths[colName] ?? DEFAULT_COL_WIDTH;
      let latestW = startW;
      let finished = false;
      const onMove = (moveEv: PointerEvent) => {
        const delta = moveEv.clientX - startX;
        const nextW = Math.max(MIN_COL_WIDTH, Math.min(MAX_COL_WIDTH, startW + delta));
        latestW = nextW;
        // Update CSS variable directly during drag to avoid React re-renders per pointer frame.
        gridRootRef.current?.style.setProperty(`--db-col-${colIdx}`, `${nextW}px`);
      };
      const cleanup = () => {
        if (finished) return;
        finished = true;
        window.removeEventListener('pointermove', onMove);
        window.removeEventListener('pointerup', cleanup);
        window.removeEventListener('pointercancel', cleanup);
        window.removeEventListener('blur', cleanup);
        if (resizeCleanupRef.current === cleanup) {
          resizeCleanupRef.current = null;
        }
        if (latestW !== startW) {
          setColWidths((prev) => ({ ...prev, [colName]: latestW }));
        }
      };
      resizeCleanupRef.current = cleanup;
      window.addEventListener('pointermove', onMove);
      window.addEventListener('pointerup', cleanup);
      window.addEventListener('pointercancel', cleanup);
      window.addEventListener('blur', cleanup);
    },
    [colWidths]
  );

  const showLoadMore = Boolean(onFetchMore && (canFetchMore ?? Boolean(hasMore && cursorId)));

  const handleLoadMore = useCallback(async () => {
    if (!onFetchMore || !showLoadMore || fetchingMoreRef.current) return;
    fetchingMoreRef.current = true;
    setFetchingMore(true);
    try {
      await onFetchMore();
    } finally {
      fetchingMoreRef.current = false;
      setFetchingMore(false);
    }
  }, [onFetchMore, showLoadMore]);

  const buildRowRecord = useCallback(
    (row: DatabaseCellValue[], rowKey: string): Record<string, DatabaseCellValue> => {
      const rec: Record<string, DatabaseCellValue> = {};
      const staged = rowKey ? updatesByRowKey.get(rowKey) : undefined;
      columns.forEach((col, cIdx) => {
        const base = row[cIdx] ?? null;
        rec[col.name] = staged && col.name in staged.values ? staged.values[col.name] : base;
      });
      return rec;
    },
    [columns, updatesByRowKey]
  );

  const flushPendingEdit = useCallback((): FlushedInlineEdit | null => {
    const current = editingCellRef.current;
    if (!current) return null;
    editingCellRef.current = null;
    setEditingCell(null);
    if (!canInteractEdit || !current.dirty) return null;
    return {
      mutationId: current.mutationId,
      rowKey: current.rowKey,
      rowIndex: current.rowIndex,
      colName: current.colName,
      value: current.draft,
    };
  }, [canInteractEdit]);

  if (flushPendingEditRef) {
    flushPendingEditRef.current = flushPendingEdit;
  }

  useEffect(() => {
    return () => {
      if (flushPendingEditRef) {
        flushPendingEditRef.current = null;
      }
    };
  }, [flushPendingEditRef]);

  const commitInlineEdit = useCallback(
    (nextVal: DatabaseCellValue, force = false) => {
      const current = editingCellRef.current;
      if (!current) return;
      editingCellRef.current = null;
      setEditingCell(null);
      if (!canInteractEdit) return;
      if (!force && !current.dirty) return;
      if (current.mutationId) {
        onStageInsertEdit?.(current.mutationId, current.colName, nextVal);
      } else if (current.rowKey && current.rowIndex !== undefined) {
        onStageCellEdit?.(current.rowKey, current.rowIndex, current.colName, nextVal);
      }
    },
    [canInteractEdit, onStageCellEdit, onStageInsertEdit]
  );

  const handleToggleRowSelect = useCallback((selectionId: string, checked: boolean) => {
    setSelectedRowIds((prev) => {
      const next = new Set(prev);
      if (checked) next.add(selectionId);
      else next.delete(selectionId);
      return next;
    });
  }, []);

  const handleSelectDataCell = useCallback(
    (
      rIdx: number,
      row: DatabaseCellValue[],
      rowKey: string,
      cIdx: number,
      col: DatabaseColumnMeta,
      effectiveVal: DatabaseCellValue
    ) => {
      onSelectCell?.({
        tabId,
        rowKey: rowKey || undefined,
        rowIndex: rIdx,
        columnIndex: cIdx,
        column: col,
        value: effectiveVal,
        row: buildRowRecord(row, rowKey),
      });
    },
    [buildRowRecord, onSelectCell, tabId]
  );

  const handleStartRowEdit = useCallback(
    (editKey: string, rowKey: string, rIdx: number, colName: string, initialDraft: string) => {
      setEditingCell({
        key: editKey,
        rowKey,
        rowIndex: rIdx,
        colName,
        draft: initialDraft,
        dirty: false,
      });
    },
    []
  );

  const handleEditDraftChange = useCallback((nextDraft: string) => {
    setEditingCell((prev) => (prev ? { ...prev, draft: nextDraft, dirty: true } : null));
  }, []);

  const handleCancelInlineEdit = useCallback(() => {
    setEditingCell(null);
  }, []);

  const handleCopySelected = useCallback(
    (format: 'tsv' | 'json' | 'sql') => {
      const targetRows =
        selectedRowIds.size > 0
          ? rows.filter((_, idx) => selectedRowIds.has(getRowSelectionId(idx)))
          : rows;
      if (targetRows.length === 0) return;

      let text = '';
      if (format === 'tsv') {
        text = formatRowsAsTSV(columns, targetRows);
      } else if (format === 'json') {
        text = formatRowsAsJSON(columns, targetRows);
      } else {
        text = formatRowsAsInsertSQL(engine, database, schema, tableName, columns, targetRows);
      }
      void copyText(text).then((ok) => {
        pushToast(ok ? t('common.copied') : t('common.copy_failed'), ok ? 'success' : 'error');
      });
    },
    [columns, database, engine, getRowSelectionId, rows, schema, selectedRowIds, t, tableName]
  );

  if (loading && rows.length === 0) {
    return (
      <div className="flex flex-1 flex-col gap-2 p-4" data-testid="db-grid-loading">
        <Skeleton className="h-7 w-full rounded-md" />
        <Skeleton className="h-6 w-full rounded-md" />
        <Skeleton className="h-6 w-full rounded-md" />
        <Skeleton className="h-6 w-5/6 rounded-md" />
      </div>
    );
  }

  if (columns.length === 0 && rows.length === 0 && insertDrafts.length === 0) {
    return (
      <div className="flex flex-1 items-center justify-center p-4">
        <EmptyState
          size="card"
          data-testid="db-grid-empty"
          icon={{ name: 'log', tone: 'neutral' }}
          title={t('db.grid_empty_title')}
          description={t('db.grid_empty_desc')}
        />
      </div>
    );
  }

  const selectedCount = rows.reduce(
    (acc, _, idx) => (selectedRowIds.has(getRowSelectionId(idx)) ? acc + 1 : acc),
    0
  );
  const allSelected = rows.length > 0 && selectedCount === rows.length;
  const someSelected = selectedCount > 0 && selectedCount < rows.length;

  const totalColCount = (editable ? 3 : 2) + columns.length;

  return (
    <div
      ref={gridRootRef}
      style={colWidthVars}
      className="flex min-h-0 flex-1 flex-col overflow-hidden"
      data-testid="db-data-grid"
    >
      {loading && rows.length > 0 && (
        <div
          role="progressbar"
          aria-label={t('common.loading')}
          data-testid="db-grid-refreshing-bar"
          className="h-1 w-full shrink-0 overflow-hidden bg-primary/15"
        >
          <div className="h-full w-1/3 animate-pulse bg-primary" />
        </div>
      )}
      <ScrollArea
        orientation="both"
        className="min-h-0 flex-1"
        viewportRef={gridViewportRef}
        viewportClassName="pb-4 pr-4"
        scrollPaddingTop="calc(var(--sp-12) + var(--sp-2))"
      >
        <Table
          containerClassName="overflow-visible"
          density="compact"
          className="w-max min-w-full table-fixed border-collapse text-left text-xs"
        >
          <colgroup>
            <col className="w-10" />
            <col className="w-8" />
            {editable && <col className="w-9" />}
            {columns.map((col, cIdx) => (
              <col key={col.name} style={columnCellStyles[cIdx]} />
            ))}
          </colgroup>
          <TableHeader className="sticky top-0 z-10 border-b border-border bg-muted/85 backdrop-blur-xs">
            <TableRow className="border-0 hover:bg-transparent">
              <TableHead
                align="center"
                className="h-auto w-10 border-r border-border/60 px-2 py-2 font-mono text-3xs text-muted-foreground"
              >
                #
              </TableHead>
              <TableHead
                align="center"
                className="h-auto w-8 border-r border-border/60 px-2 py-2 [&:has([role=checkbox])]:pr-2"
              >
                <Checkbox
                  aria-label={t('db.select_all_rows')}
                  checked={allSelected}
                  indeterminate={someSelected}
                  onCheckedChange={(checked) => {
                    if (checked) {
                      setSelectedRowIds(new Set(rows.map((_, i) => getRowSelectionId(i))));
                    } else {
                      setSelectedRowIds(new Set());
                    }
                  }}
                />
              </TableHead>
              {editable && (
                <TableHead
                  align="center"
                  className="h-auto w-9 border-r border-border/60 px-1 py-2 font-mono text-3xs text-muted-foreground"
                >
                  {t('db.col_op')}
                </TableHead>
              )}
              {columns.map((col, cIdx) => {
                const isSorted = sortColumn === col.name;
                return (
                  <TableHead
                    key={col.name}
                    style={columnCellStyles[cIdx]}
                    className="relative h-auto border-r border-border/60 px-2 py-1 font-normal select-none"
                  >
                    <button
                      type="button"
                      data-testid={`db-grid-sort-${col.name}`}
                      disabled={!onSortColumn}
                      onClick={() => onSortColumn?.(col.name)}
                      className="flex w-full items-center justify-between gap-1 text-left disabled:cursor-default"
                    >
                      <span className="flex min-w-0 flex-col gap-0">
                        <span className="flex items-center gap-1">
                          {col.primary_key && (
                            <HugeiconsIcon
                              icon={Key01Icon}
                              strokeWidth={2}
                              className="size-3 shrink-0 text-status-warn"
                            />
                          )}
                          <span className="truncate font-mono text-xs font-semibold text-foreground">
                            {col.label || col.name}
                          </span>
                          {col.foreign_key && (
                            <span className="font-mono text-3xs text-primary">FK</span>
                          )}
                        </span>
                        <span className="truncate font-mono text-3xs text-muted-foreground">
                          {col.native_type || col.kind || 'text'}
                        </span>
                      </span>
                      {onSortColumn && (
                        <span
                          aria-hidden="true"
                          className={cn(
                            'shrink-0 font-mono text-3xs',
                            isSorted ? 'text-primary' : 'text-muted-foreground/40'
                          )}
                        >
                          {isSorted ? (sortDirection === 'asc' ? '↑' : '↓') : '↕'}
                        </span>
                      )}
                    </button>
                    <div
                      role="separator"
                      aria-orientation="vertical"
                      onPointerDown={(e) => handleResizePointerDown(col.name, cIdx, e)}
                      className="absolute top-0 right-0 bottom-0 w-1 cursor-col-resize hover:bg-primary/50"
                    />
                  </TableHead>
                );
              })}
            </TableRow>
          </TableHeader>

          <TableBody ref={gridTbodyRef} className="divide-y divide-border/60">
            {insertDrafts.map((draft, dIdx) => {
              const isFailed = draft.id === failedMutationId;
              return (
                <TableRow
                  key={draft.id}
                  ref={isFailed ? failedRowRef : undefined}
                  data-testid={`db-grid-insert-row-${dIdx}`}
                  className={cn(
                    'border-0 bg-status-ok/10 transition-colors hover:bg-status-ok/15',
                    isFailed && 'bg-destructive/15 ring-1 ring-inset ring-destructive'
                  )}
                >
                  <TableCell
                    align="center"
                    className="whitespace-nowrap border-r border-border/60 px-2 py-1 font-mono text-3xs text-status-ok"
                  >
                    +
                  </TableCell>
                  <TableCell
                    align="center"
                    className="whitespace-nowrap border-r border-border/60 px-2 py-1"
                  />
                  {editable && (
                    <TableCell
                      align="center"
                      className="whitespace-nowrap border-r border-border/60 px-1 py-1"
                    >
                      <Button
                        type="button"
                        size="icon-xs"
                        variant="ghost"
                        disabled={editingDisabled}
                        aria-label={t('db.remove_draft_row')}
                        onClick={() => onRemoveInsertDraft?.(draft.id)}
                      >
                        <HugeiconsIcon icon={UndoIcon} strokeWidth={2} />
                      </Button>
                    </TableCell>
                  )}
                  {columns.map((col, cIdx) => {
                    const hasExplicitValue = col.name in draft.values;
                    const cellVal = hasExplicitValue ? (draft.values[col.name] ?? null) : null;
                    const editKey = `ins:${draft.id}:${col.name}`;
                    const isEditing = editingCell?.key === editKey;
                    const draftRowRecord = columns.reduce<Record<string, DatabaseCellValue>>(
                      (acc, c) => {
                        acc[c.name] =
                          c.name in draft.values ? (draft.values[c.name] ?? null) : null;
                        return acc;
                      },
                      {}
                    );
                    return (
                      <TableCell
                        key={col.name}
                        style={columnCellStyles[cIdx]}
                        className="overflow-hidden whitespace-nowrap border-r border-border/60 px-2 py-1 align-middle"
                        onClick={(e) => {
                          if (e.detail >= 2) {
                            onCellDoubleClick?.();
                            return;
                          }
                          onSelectCell?.({
                            tabId,
                            rowIndex: -1 - dIdx,
                            columnIndex: cIdx,
                            column: col,
                            value: cellVal,
                            row: draftRowRecord,
                            isNewRow: true,
                            mutationId: draft.id,
                          });
                        }}
                        onDoubleClick={() => {
                          onCellDoubleClick?.();
                          if (!canInteractEdit) return;
                          setEditingCell({
                            key: editKey,
                            mutationId: draft.id,
                            colName: col.name,
                            draft:
                              !hasExplicitValue || cellVal === null || isBinaryCell(cellVal)
                                ? ''
                                : String(cellVal),
                            dirty: false,
                          });
                        }}
                      >
                        {isEditing ? (
                          <div className="flex items-center gap-1">
                            <Input
                              size="sm"
                              // oxlint-disable-next-line jsx-a11y/no-autofocus -- non-modal inline grid cell editor
                              autoFocus
                              aria-label={t('db.cell_edit_label')}
                              value={editingCell.draft}
                              placeholder={
                                col.auto_increment
                                  ? t('db.cell_auto_placeholder')
                                  : col.default_value
                                    ? col.default_value
                                    : ''
                              }
                              onChange={(e) =>
                                setEditingCell((prev) =>
                                  prev ? { ...prev, draft: e.target.value, dirty: true } : null
                                )
                              }
                              onKeyDown={(e) => {
                                if (e.key === 'Enter') {
                                  e.preventDefault();
                                  commitInlineEdit(editingCell.draft);
                                } else if (e.key === 'Escape') {
                                  e.preventDefault();
                                  setEditingCell(null);
                                }
                              }}
                              onBlur={() => commitInlineEdit(editingCell.draft)}
                              className="h-6 px-1 font-mono text-xs"
                              data-testid="db-grid-cell-editor"
                            />
                            <button
                              type="button"
                              onMouseDown={(e) => {
                                e.preventDefault();
                                commitInlineEdit(null, true);
                              }}
                              className="shrink-0 rounded-sm border border-border px-1 font-mono text-3xs text-muted-foreground hover:text-foreground"
                            >
                              NULL
                            </button>
                          </div>
                        ) : hasExplicitValue ? (
                          renderCellContent(cellVal, col, t)
                        ) : (
                          <span
                            data-cell-kind="default"
                            className="inline-flex max-w-full items-center truncate rounded-sm border border-dashed border-border/80 bg-muted/40 px-1 font-mono text-3xs italic text-muted-foreground"
                          >
                            {col.auto_increment
                              ? t('db.cell_auto_placeholder')
                              : col.default_value !== null &&
                                  col.default_value !== undefined &&
                                  col.default_value !== ''
                                ? `${t('db.cell_default_placeholder')}: ${col.default_value}`
                                : t('db.cell_default_placeholder')}
                          </span>
                        )}
                      </TableCell>
                    );
                  })}
                </TableRow>
              );
            })}

            {gridVirtualLayout.topSpacerHeight > 0 && (
              <tr aria-hidden="true" className="border-0">
                <td
                  colSpan={totalColCount}
                  style={{ height: gridVirtualLayout.topSpacerHeight, padding: 0 }}
                />
              </tr>
            )}
            {visibleRows.map((row, offset) => {
              const rIdx = gridVirtualLayout.startIndex + offset;
              const rowKey = rowKeys?.[rIdx] ?? '';
              const trKey =
                rowKey && (rowKeyCounts.get(rowKey) ?? 0) === 1 ? rowKey : `${rowKey}:${rIdx}`;
              const stagedUpdate = rowKey ? updatesByRowKey.get(rowKey) : undefined;
              const stagedDelete = rowKey ? deletesByRowKey.get(rowKey) : undefined;
              const isDeleted = Boolean(stagedDelete);
              const selectionId = getRowSelectionId(rIdx);
              const isRowSelected = selectedRowIds.has(selectionId);
              const isRowFocused =
                selectedRowKey && rowKey ? selectedRowKey === rowKey : selectedRowIndex === rIdx;
              const isFailedRow = Boolean(
                failedMutationId &&
                ((stagedUpdate && stagedUpdate.id === failedMutationId) ||
                  (stagedDelete && stagedDelete.id === failedMutationId))
              );
              const isEditingThisRow =
                editingCell !== null && !editingCell.mutationId && editingCell.rowIndex === rIdx;

              return (
                <DatabaseGridRow
                  key={trKey}
                  rIdx={rIdx}
                  row={row}
                  rowKey={rowKey}
                  selectionId={selectionId}
                  columns={columns}
                  columnCellStyles={columnCellStyles}
                  editable={editable}
                  editingDisabled={editingDisabled}
                  canInteractEdit={canInteractEdit}
                  isRowSelected={isRowSelected}
                  isRowFocused={isRowFocused}
                  focusedColumnIndex={isRowFocused ? selectedColumnIndex : null}
                  isDeleted={isDeleted}
                  isFailedRow={isFailedRow}
                  stagedUpdate={stagedUpdate}
                  editingColName={isEditingThisRow ? editingCell.colName : null}
                  editingDraft={isEditingThisRow ? editingCell.draft : ''}
                  failedRowRef={failedRowRef}
                  onToggleRowSelect={handleToggleRowSelect}
                  onToggleDeleteRow={onToggleDeleteRow}
                  onSelectDataCell={handleSelectDataCell}
                  onCellDoubleClick={onCellDoubleClick}
                  onStartRowEdit={handleStartRowEdit}
                  onEditDraftChange={handleEditDraftChange}
                  onCommitInlineEdit={commitInlineEdit}
                  onCancelInlineEdit={handleCancelInlineEdit}
                  t={t}
                />
              );
            })}
            {gridVirtualLayout.bottomSpacerHeight > 0 && (
              <tr aria-hidden="true" className="border-0">
                <td
                  colSpan={totalColCount}
                  style={{ height: gridVirtualLayout.bottomSpacerHeight, padding: 0 }}
                />
              </tr>
            )}
          </TableBody>
        </Table>
      </ScrollArea>

      <div
        data-testid="db-grid-status-bar"
        className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-t border-border bg-muted/20 px-3 py-1 font-mono text-2xs text-muted-foreground"
      >
        <div className="flex flex-wrap items-center gap-2 tabular-nums">
          <span>{t('db.rows_short', { count: rows.length })}</span>
          {elapsedMs !== undefined && <span>· {elapsedMs} ms</span>}
          {selectedCount > 0 && (
            <span className="text-primary">
              · {t('db.selected_rows_count', { count: selectedCount })}
            </span>
          )}
          {(truncated || budgetExhausted) && (
            <Badge
              variant="outline"
              className="h-4 border-status-warn/50 px-1 text-3xs text-status-warn"
            >
              <span>{t('db.result_truncated')}</span>
            </Badge>
          )}
        </div>

        <div className="flex items-center gap-2">
          {rows.length > 0 && (
            <DropdownMenu>
              <DropdownMenuTrigger
                render={
                  <Button
                    type="button"
                    size="xs"
                    variant="ghost"
                    data-testid="db-grid-copy-menu-btn"
                  />
                }
              >
                <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
                {t('db.copy_rows')}
                <HugeiconsIcon icon={ArrowDown01Icon} strokeWidth={2} data-icon="inline-end" />
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" className="w-40 p-1">
                <DropdownMenuItem onClick={() => handleCopySelected('tsv')}>
                  {t('db.copy_as_tsv')}
                </DropdownMenuItem>
                <DropdownMenuItem onClick={() => handleCopySelected('json')}>
                  {t('db.copy_as_json')}
                </DropdownMenuItem>
                <DropdownMenuItem onClick={() => handleCopySelected('sql')}>
                  {t('db.copy_as_insert_sql')}
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
          )}

          {showLoadMore && (
            <Button
              type="button"
              size="xs"
              variant="outline"
              disabled={fetchingMore}
              data-testid="db-grid-load-more-btn"
              onClick={() => void handleLoadMore()}
            >
              {fetchingMore && <Spinner data-icon="inline-start" />}
              {t('db.load_next_page')}
            </Button>
          )}
        </div>
      </div>
    </div>
  );
};
