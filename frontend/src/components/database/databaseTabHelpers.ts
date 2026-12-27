import type { DatabaseCellValue, DatabaseStagedMutation, DatabaseWorkspaceTab } from '@/types';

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
