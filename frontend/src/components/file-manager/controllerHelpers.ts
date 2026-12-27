import type { CachedDirListing } from '../../lib/fsCache.ts';
import type { FsEntry } from '../../types.ts';
import { orderEntriesDirectoriesFirst, remotePathKey } from './pathUtils.ts';

export const DEFAULT_TREE_WIDTH = 216;
export const MIN_TREE_WIDTH = 160;
export const MAX_TREE_WIDTH = 380;
export const TREE_WIDTH_STORAGE_KEY = 'noone-fm-tree-width';

export interface FsClipboardState {
  mode: 'copy' | 'move';
  items: FsEntry[];
}

export interface BreadcrumbSegment {
  label: string;
  path: string;
}

export interface CompactBreadcrumbItem extends BreadcrumbSegment {
  collapsed: boolean;
}

export function clampTreeWidth(width: number): number {
  if (!Number.isFinite(width)) return DEFAULT_TREE_WIDTH;
  return Math.round(Math.min(MAX_TREE_WIDTH, Math.max(MIN_TREE_WIDTH, width)));
}

export function loadInitialTreeWidth(): number {
  try {
    const raw = Number(localStorage.getItem(TREE_WIDTH_STORAGE_KEY));
    if (Number.isFinite(raw) && raw >= MIN_TREE_WIDTH && raw <= MAX_TREE_WIDTH) {
      return Math.round(raw);
    }
  } catch {
    // ignore storage errors
  }
  return DEFAULT_TREE_WIDTH;
}

export function buildNonCollidingCopyName(
  entryName: string,
  isDir: boolean,
  usedNames: ReadonlySet<string>,
  caseInsensitive: boolean
): string {
  const hasName = (candidate: string) =>
    usedNames.has(caseInsensitive ? candidate.toLowerCase() : candidate);
  let stem = entryName;
  let ext = '';
  if (!isDir) {
    const dot = entryName.lastIndexOf('.');
    if (dot > 0) {
      stem = entryName.slice(0, dot);
      ext = entryName.slice(dot);
    }
  }
  const first = `${stem}_copy${ext}`;
  if (!hasName(first)) return first;
  for (let i = 2; i < 1000; i++) {
    const next = `${stem}_copy_${i}${ext}`;
    if (!hasName(next)) return next;
  }
  return `${stem}_copy_${Date.now()}${ext}`;
}

export function buildCompactBreadcrumbs(
  breadcrumbs: readonly BreadcrumbSegment[]
): CompactBreadcrumbItem[] {
  if (breadcrumbs.length <= 5) {
    return breadcrumbs.map((c) => ({ ...c, collapsed: false }));
  }
  return [
    { ...breadcrumbs[0], collapsed: false },
    { label: '…', path: breadcrumbs[breadcrumbs.length - 4].path, collapsed: true },
    ...breadcrumbs.slice(-3).map((c) => ({ ...c, collapsed: false })),
  ];
}

export function filterAndOrderEntries(entries: readonly FsEntry[], entryFilter: string): FsEntry[] {
  const list = orderEntriesDirectoriesFirst(entries);
  const q = entryFilter.trim().toLowerCase();
  if (!q) return list;
  return list.filter((e) => e.name.toLowerCase().includes(q));
}

export function sortCachedEntries(
  entries: readonly FsEntry[],
  sortBy: 'name' | 'size' | 'mtime',
  order: 'asc' | 'desc'
): FsEntry[] {
  return [...entries].sort((a, b) => {
    let cmp = 0;
    if (sortBy === 'size') {
      cmp = a.size - b.size;
    } else if (sortBy === 'mtime') {
      cmp = a.mtime - b.mtime;
    } else {
      cmp = a.name.localeCompare(b.name, undefined, { sensitivity: 'base' });
    }
    return order === 'desc' ? -cmp : cmp;
  });
}

export function computeNextSortOrder(
  currentSortBy: 'name' | 'size' | 'mtime',
  currentOrder: 'asc' | 'desc',
  clickedField: 'name' | 'size' | 'mtime'
): 'asc' | 'desc' {
  return currentSortBy === clickedField ? (currentOrder === 'asc' ? 'desc' : 'asc') : 'asc';
}

export function toggleEntrySelection(
  prev: ReadonlySet<string>,
  entryPath: string,
  checked: boolean
): Set<string> {
  const next = new Set(prev);
  if (checked) next.add(entryPath);
  else next.delete(entryPath);
  return next;
}

export function mergeCachedDirListings(
  serverDirs: readonly CachedDirListing[],
  localDirs: readonly CachedDirListing[]
): CachedDirListing[] {
  const byKey = new Map<string, CachedDirListing>();
  for (const item of serverDirs) {
    byKey.set(remotePathKey(item.path), item);
  }
  for (const localItem of localDirs) {
    const key = remotePathKey(localItem.path);
    const existing = byKey.get(key);
    if (!existing || localItem.cachedAt > existing.cachedAt) {
      byKey.set(key, localItem);
    }
  }
  return Array.from(byKey.values()).sort((a, b) => b.cachedAt.localeCompare(a.cachedAt));
}

export function buildDefaultArchiveName(targets: readonly FsEntry[]): string {
  if (targets.length === 1) {
    const cleaned = targets[0].name.replace(/[\\/]+$/, '');
    if (cleaned) {
      return /\.zip$/i.test(cleaned) ? `${cleaned}.archive.zip` : `${cleaned}.zip`;
    }
  }
  return 'archive.zip';
}

export function formatCollisionPreview(names: readonly string[], maxShown = 4): string {
  const preview = names.slice(0, maxShown).join(', ');
  return `${preview}${names.length > maxShown ? ' ...' : ''}`;
}

export function remainingClipboardAfterMove(
  clipboard: FsClipboardState,
  completedPaths: ReadonlySet<string>
): FsClipboardState | null {
  if (clipboard.mode !== 'move') return clipboard;
  const remaining = clipboard.items.filter((item) => !completedPaths.has(item.path));
  return remaining.length > 0 ? { mode: 'move', items: remaining } : null;
}
