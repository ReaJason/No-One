export type JsonTreeExpandMode = 'default' | 'expand_all' | 'collapse_all';

export const JSON_TREE_DEFAULT_EXPAND_DEPTH = 3;

export interface JsonTreeExpandCommand {
  gen: number;
  mode: JsonTreeExpandMode;
  appliedSearch: string;
}

export interface JsonTreeNodeOverride {
  gen: number;
  searchLower: string;
  expanded: boolean;
}

export function matchesJsonTreeNode(
  val: unknown,
  name: string | undefined,
  queryLower: string
): boolean {
  if (!queryLower) return false;
  if (name && name.toLowerCase().includes(queryLower)) return true;
  if (val === null || typeof val !== 'object') {
    return String(val).toLowerCase().includes(queryLower);
  }
  return false;
}

export function hasJsonTreeDescendantMatch(value: unknown, queryLower: string): boolean {
  if (!queryLower || value === null || typeof value !== 'object') return false;
  if (Array.isArray(value)) {
    for (const item of value) {
      if (matchesJsonTreeNode(item, undefined, queryLower)) return true;
      if (hasJsonTreeDescendantMatch(item, queryLower)) return true;
    }
    return false;
  }
  for (const [key, val] of Object.entries(value as Record<string, unknown>)) {
    if (matchesJsonTreeNode(val, key, queryLower)) return true;
    if (hasJsonTreeDescendantMatch(val, queryLower)) return true;
  }
  return false;
}

export function resolveJsonTreeNodeExpanded(params: {
  depth: number;
  command: JsonTreeExpandCommand;
  searchLower: string;
  hasDescendantMatch: boolean;
  override: JsonTreeNodeOverride | null;
}): boolean {
  const { depth, command, searchLower, hasDescendantMatch, override } = params;
  if (override && override.gen === command.gen && override.searchLower === searchLower) {
    return override.expanded;
  }
  if (command.mode !== 'default' && command.appliedSearch === searchLower) {
    return command.mode === 'expand_all';
  }
  if (searchLower && hasDescendantMatch) {
    return true;
  }
  return depth < JSON_TREE_DEFAULT_EXPAND_DEPTH;
}
