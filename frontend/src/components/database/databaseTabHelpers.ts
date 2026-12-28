import type {
  DatabaseCellValue,
  DatabaseColumnMeta,
  DatabaseResult,
  DatabaseStagedMutation,
  DatabaseWorkspaceTab,
} from '../../types.ts';
import { coerceRecordByColumnTypes } from './dbSqlBuilder.ts';

const MAX_OPEN_TABS = 24;
export const EMPTY_STAGED_MUTATIONS: DatabaseStagedMutation[] = [];

export interface PendingInspectorEdit {
  nonce: number;
  tabId: string;
  rowKey?: string;
  rowIndex: number;
  mutationId?: string;
  colName: string;
  value: DatabaseCellValue;
}

export interface FlushedInlineEdit {
  mutationId?: string;
  rowKey?: string;
  rowIndex?: number;
  colName: string;
  value: DatabaseCellValue;
}

export function mergeStagedCellEdit(
  prev: DatabaseStagedMutation[],
  params: {
    rowKey: string;
    rowIndex: number;
    keys: Record<string, DatabaseCellValue>;
    colName: string;
    value: DatabaseCellValue;
  }
): DatabaseStagedMutation[] {
  const existingIdx = prev.findIndex((m) => m.op === 'update' && m.rowKey === params.rowKey);
  if (existingIdx >= 0) {
    const updated = [...prev];
    updated[existingIdx] = {
      ...updated[existingIdx],
      rowIndex: params.rowIndex,
      values: { ...updated[existingIdx].values, [params.colName]: params.value },
    };
    return updated;
  }
  return [
    ...prev,
    {
      id: `mut-upd-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
      op: 'update',
      rowKey: params.rowKey,
      rowIndex: params.rowIndex,
      keys: params.keys,
      values: { [params.colName]: params.value },
    },
  ];
}

export function mergeStagedInsertEdit(
  prev: DatabaseStagedMutation[],
  params: {
    mutationId: string;
    colName: string;
    value: DatabaseCellValue;
  }
): DatabaseStagedMutation[] {
  return prev.map((m) =>
    m.id === params.mutationId
      ? { ...m, values: { ...m.values, [params.colName]: params.value } }
      : m
  );
}

export function applyOptimisticCommitToResult(
  prev: DatabaseResult | null,
  columns: readonly DatabaseColumnMeta[],
  rowKeys: readonly string[],
  committedMutations: readonly DatabaseStagedMutation[],
  columnTypesMap: Record<string, string>
): DatabaseResult | null {
  if (!prev || !prev.rows || prev.rows.length === 0 || committedMutations.length === 0) {
    return prev;
  }

  const updatesByRowKey = new Map<string, Record<string, DatabaseCellValue>>();
  const deletedRowKeys = new Set<string>();
  for (const m of committedMutations) {
    if (!m.rowKey) continue;
    if (m.op === 'delete') {
      deletedRowKeys.add(m.rowKey);
    } else if (m.op === 'update') {
      const coerced = coerceRecordByColumnTypes(m.values, columnTypesMap) ?? m.values;
      updatesByRowKey.set(m.rowKey, { ...updatesByRowKey.get(m.rowKey), ...coerced });
    }
  }

  if (updatesByRowKey.size === 0 && deletedRowKeys.size === 0) {
    return prev;
  }

  const colIndexByName = new Map<string, number>();
  columns.forEach((col, idx) => {
    colIndexByName.set(col.name, idx);
  });

  let changed = false;
  const nextRows: DatabaseCellValue[][] = [];
  prev.rows.forEach((row, rIdx) => {
    const rk = rowKeys[rIdx] ?? '';
    if (rk && deletedRowKeys.has(rk)) {
      changed = true;
      return;
    }
    const patch = rk ? updatesByRowKey.get(rk) : undefined;
    if (!patch) {
      nextRows.push(row);
      return;
    }
    const patchedRow = row.slice();
    for (const [colName, val] of Object.entries(patch)) {
      const cIdx = colIndexByName.get(colName);
      if (cIdx !== undefined) {
        patchedRow[cIdx] = val;
        changed = true;
      }
    }
    nextRows.push(patchedRow);
  });

  if (!changed) return prev;
  return {
    ...prev,
    rows: nextRows,
    row_count: nextRows.length,
  };
}

export function appendTabWithCap(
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

export function omitRecordKeys<T>(
  prev: Record<string, T>,
  keys: Iterable<string>
): Record<string, T> {
  let copy: Record<string, T> | null = null;
  for (const key of keys) {
    if (key in prev) {
      copy ??= { ...prev };
      delete copy[key];
    }
  }
  return copy ?? prev;
}
