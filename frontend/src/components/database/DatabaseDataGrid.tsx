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
import { pushToast } from '@/components/ui/toast';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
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
}

const DEFAULT_COL_WIDTH = 160;
const MIN_COL_WIDTH = 72;
const MAX_COL_WIDTH = 560;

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
  onStageCellEdit,
  onStageInsertEdit,
  onRemoveInsertDraft,
  onToggleDeleteRow,
  onFetchMore,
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
  const failedRowRef = useRef<HTMLTableRowElement | null>(null);
  const resizeCleanupRef = useRef<(() => void) | null>(null);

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

  // Scroll failed staged mutation row into view on constraint conflict
  useEffect(() => {
    if (failedMutationId && failedRowRef.current) {
      failedRowRef.current.scrollIntoView({ block: 'center', behavior: 'smooth' });
    }
  }, [failedMutationId]);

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

  const handleResizePointerDown = useCallback(
    (colName: string, e: React.PointerEvent<HTMLDivElement>) => {
      e.preventDefault();
      e.stopPropagation();
      resizeCleanupRef.current?.();
      const startX = e.clientX;
      const startW = colWidths[colName] ?? DEFAULT_COL_WIDTH;
      let finished = false;
      const onMove = (moveEv: PointerEvent) => {
        const delta = moveEv.clientX - startX;
        const nextW = Math.max(MIN_COL_WIDTH, Math.min(MAX_COL_WIDTH, startW + delta));
        setColWidths((prev) => ({ ...prev, [colName]: nextW }));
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

  const commitInlineEdit = useCallback(
    (nextVal: DatabaseCellValue, force = false) => {
      if (!editingCell) return;
      if (!canInteractEdit) {
        setEditingCell(null);
        return;
      }
      if (!force && !editingCell.dirty) {
        setEditingCell(null);
        return;
      }
      if (editingCell.mutationId) {
        onStageInsertEdit?.(editingCell.mutationId, editingCell.colName, nextVal);
      } else if (editingCell.rowKey && editingCell.rowIndex !== undefined) {
        onStageCellEdit?.(editingCell.rowKey, editingCell.rowIndex, editingCell.colName, nextVal);
      }
      setEditingCell(null);
    },
    [canInteractEdit, editingCell, onStageCellEdit, onStageInsertEdit]
  );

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

  const renderCellContent = (val: DatabaseCellValue, col: DatabaseColumnMeta) => {
    if (val === null || val === undefined) {
      return (
        <span
          data-cell-kind="null"
          className="inline-flex items-center rounded-sm bg-muted/80 px-1 font-mono text-[10px] italic text-muted-foreground"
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
          className="inline-flex items-center gap-1 rounded-sm border border-border bg-muted/50 px-1 font-mono text-[10px] text-foreground"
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
        <span className="font-mono text-[10px] italic text-muted-foreground/70">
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
            'h-4 px-1 font-mono text-[10px]',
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
  };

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

  return (
    <div className="flex min-h-0 flex-1 flex-col overflow-hidden" data-testid="db-data-grid">
      <ScrollArea orientation="both" className="min-h-0 flex-1" viewportClassName="pb-4 pr-4">
        <table className="w-max min-w-full border-collapse text-left text-xs">
          <thead className="sticky top-0 z-10 border-b border-border bg-muted/85 backdrop-blur-xs">
            <tr>
              <th className="w-10 border-r border-border/60 px-2 py-2 text-center font-mono text-[10px] text-muted-foreground">
                #
              </th>
              <th className="w-8 border-r border-border/60 px-2 py-2 text-center">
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
              </th>
              {editable && (
                <th className="w-9 border-r border-border/60 px-1 py-2 text-center font-mono text-[10px] text-muted-foreground">
                  {t('db.col_op')}
                </th>
              )}
              {columns.map((col) => {
                const width = colWidths[col.name] ?? DEFAULT_COL_WIDTH;
                const isSorted = sortColumn === col.name;
                return (
                  <th
                    key={col.name}
                    style={{ width, minWidth: width, maxWidth: width }}
                    className="relative border-r border-border/60 px-2 py-1 font-normal select-none"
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
                            <span className="font-mono text-[9px] text-primary">FK</span>
                          )}
                        </span>
                        <span className="truncate font-mono text-[10px] text-muted-foreground">
                          {col.native_type || col.kind || 'text'}
                        </span>
                      </span>
                      {onSortColumn && (
                        <span
                          aria-hidden="true"
                          className={cn(
                            'shrink-0 font-mono text-[10px]',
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
                      onPointerDown={(e) => handleResizePointerDown(col.name, e)}
                      className="absolute top-0 right-0 bottom-0 w-1 cursor-col-resize hover:bg-primary/50"
                    />
                  </th>
                );
              })}
            </tr>
          </thead>

          <tbody className="divide-y divide-border/60">
            {insertDrafts.map((draft, dIdx) => {
              const isFailed = draft.id === failedMutationId;
              return (
                <tr
                  key={draft.id}
                  ref={isFailed ? failedRowRef : undefined}
                  data-testid={`db-grid-insert-row-${dIdx}`}
                  className={cn(
                    'bg-status-ok/10 transition-colors',
                    isFailed && 'bg-destructive/15 ring-1 ring-inset ring-destructive'
                  )}
                >
                  <td className="border-r border-border/60 px-2 py-1 text-center font-mono text-[10px] text-status-ok">
                    +
                  </td>
                  <td className="border-r border-border/60 px-2 py-1 text-center" />
                  {editable && (
                    <td className="border-r border-border/60 px-1 py-1 text-center">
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
                    </td>
                  )}
                  {columns.map((col, cIdx) => {
                    const width = colWidths[col.name] ?? DEFAULT_COL_WIDTH;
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
                      <td
                        key={col.name}
                        style={{ width, minWidth: width, maxWidth: width }}
                        className="border-r border-border/60 px-2 py-1 align-middle"
                        onClick={() =>
                          onSelectCell?.({
                            tabId,
                            rowIndex: -1 - dIdx,
                            columnIndex: cIdx,
                            column: col,
                            value: cellVal,
                            row: draftRowRecord,
                            isNewRow: true,
                            mutationId: draft.id,
                          })
                        }
                        onDoubleClick={() => {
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
                              autoFocus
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
                              className="shrink-0 rounded border border-border px-1 font-mono text-[10px] text-muted-foreground hover:text-foreground"
                            >
                              NULL
                            </button>
                          </div>
                        ) : hasExplicitValue ? (
                          renderCellContent(cellVal, col)
                        ) : (
                          <span
                            data-cell-kind="default"
                            className="inline-flex max-w-full items-center truncate rounded-sm border border-dashed border-border/80 bg-muted/40 px-1 font-mono text-[10px] italic text-muted-foreground"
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
                      </td>
                    );
                  })}
                </tr>
              );
            })}

            {rows.map((row, rIdx) => {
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

              return (
                <tr
                  key={trKey}
                  ref={isFailedRow ? failedRowRef : undefined}
                  data-testid={`db-grid-row-${rIdx}`}
                  className={cn(
                    'transition-colors hover:bg-muted/40',
                    isRowSelected && 'bg-primary/5',
                    isRowFocused && 'bg-accent/50',
                    isDeleted && 'bg-destructive/10 line-through opacity-75',
                    isFailedRow && 'bg-destructive/20 ring-1 ring-inset ring-destructive'
                  )}
                >
                  <td className="border-r border-border/60 px-2 py-1 text-center font-mono text-[10px] tabular-nums text-muted-foreground">
                    {rIdx + 1}
                    {stagedUpdate ? '*' : ''}
                  </td>
                  <td className="border-r border-border/60 px-2 py-1 text-center">
                    <Checkbox
                      aria-label={t('db.select_row_aria', { row: rIdx + 1 })}
                      checked={isRowSelected}
                      onCheckedChange={(checked) => {
                        setSelectedRowIds((prev) => {
                          const next = new Set(prev);
                          if (checked) next.add(selectionId);
                          else next.delete(selectionId);
                          return next;
                        });
                      }}
                    />
                  </td>
                  {editable && (
                    <td className="border-r border-border/60 px-1 py-1 text-center">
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
                    </td>
                  )}
                  {columns.map((col, cIdx) => {
                    const width = colWidths[col.name] ?? DEFAULT_COL_WIDTH;
                    const baseVal = row[cIdx] ?? null;
                    const isCellModified = Boolean(stagedUpdate && col.name in stagedUpdate.values);
                    const effectiveVal = isCellModified ? stagedUpdate!.values[col.name] : baseVal;
                    const editKey = rowKey
                      ? `row:${rowKey}:${col.name}`
                      : `row:${rIdx}:${col.name}`;
                    const isEditing = editingCell?.key === editKey;
                    const isCellFocused = isRowFocused && selectedColumnIndex === cIdx;

                    return (
                      <td
                        key={col.name}
                        data-testid={`db-grid-cell-${rIdx}-${col.name}`}
                        style={{ width, minWidth: width, maxWidth: width }}
                        className={cn(
                          'border-r border-border/60 px-2 py-1 align-middle',
                          isCellModified && 'bg-status-warn/15',
                          isCellFocused && 'ring-1 ring-inset ring-primary'
                        )}
                        onClick={() =>
                          onSelectCell?.({
                            tabId,
                            rowKey: rowKey || undefined,
                            rowIndex: rIdx,
                            columnIndex: cIdx,
                            column: col,
                            value: effectiveVal,
                            row: buildRowRecord(row, rowKey),
                          })
                        }
                        onDoubleClick={() => {
                          if (
                            !canInteractEdit ||
                            !rowKey ||
                            isDeleted ||
                            isBinaryCell(effectiveVal)
                          ) {
                            return;
                          }
                          setEditingCell({
                            key: editKey,
                            rowKey,
                            rowIndex: rIdx,
                            colName: col.name,
                            draft: effectiveVal === null ? '' : String(effectiveVal),
                            dirty: false,
                          });
                        }}
                      >
                        {isEditing ? (
                          <div className="flex items-center gap-1">
                            <Input
                              size="sm"
                              autoFocus
                              value={editingCell.draft}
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
                                commitInlineEdit(null, effectiveVal !== null);
                              }}
                              className="shrink-0 rounded border border-border px-1 font-mono text-[10px] text-muted-foreground hover:text-foreground"
                            >
                              NULL
                            </button>
                          </div>
                        ) : (
                          renderCellContent(effectiveVal, col)
                        )}
                      </td>
                    );
                  })}
                </tr>
              );
            })}
          </tbody>
        </table>
      </ScrollArea>

      <div
        data-testid="db-grid-status-bar"
        className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-t border-border bg-muted/20 px-3 py-1 font-mono text-[11px] text-muted-foreground"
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
              className="h-4 border-status-warn/50 px-1 text-[10px] text-status-warn"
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
