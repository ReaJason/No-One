import type { Site, SiteGroup } from '@/types';

const DEFAULT_GROUP_ID = 'default';

export const MAX_GROUP_DEPTH = 5;

export interface SiteGroupTreeNode {
  group: SiteGroup;
  depth: number;
  children: SiteGroupTreeNode[];
  totalSiteCount: number;
  descendantGroupCount: number;
}

export interface GroupSelectOption {
  id: string;
  pathLabel: string;
}

function compareGroups(a: SiteGroup, b: SiteGroup): number {
  if (a.is_default !== b.is_default) return a.is_default ? -1 : 1;
  if (a.sort_order !== b.sort_order) return a.sort_order - b.sort_order;
  const byName = a.name.localeCompare(b.name, undefined, { sensitivity: 'base' });
  if (byName !== 0) return byName;
  return a.created_at.localeCompare(b.created_at);
}

export function buildGroupTree(groups: SiteGroup[], sites: Site[]): SiteGroupTreeNode[] {
  const byId = new Map<string, SiteGroup>();
  for (const g of groups) {
    byId.set(g.id, g);
  }

  const directSiteCountByGroup = new Map<string, number>();
  for (const st of sites) {
    const gid = st.group_id && byId.has(st.group_id) ? st.group_id : DEFAULT_GROUP_ID;
    directSiteCountByGroup.set(gid, (directSiteCountByGroup.get(gid) || 0) + 1);
  }

  const childrenMap = new Map<string | null, SiteGroup[]>();
  for (const g of groups) {
    const pid = g.parent_id && byId.has(g.parent_id) && g.parent_id !== g.id ? g.parent_id : null;
    const list = childrenMap.get(pid) || [];
    list.push(g);
    childrenMap.set(pid, list);
  }

  for (const list of childrenMap.values()) {
    list.sort(compareGroups);
  }

  const visited = new Set<string>();
  function buildNode(group: SiteGroup, depth: number): SiteGroupTreeNode {
    visited.add(group.id);
    const childGroups = (childrenMap.get(group.id) || []).filter((c) => !visited.has(c.id));
    const children = childGroups.map((c) => buildNode(c, depth + 1));
    let totalSiteCount = directSiteCountByGroup.get(group.id) || 0;
    let descendantGroupCount = children.length;
    for (const child of children) {
      totalSiteCount += child.totalSiteCount;
      descendantGroupCount += child.descendantGroupCount;
    }
    return {
      group,
      depth,
      children,
      totalSiteCount,
      descendantGroupCount,
    };
  }

  const roots = childrenMap.get(null) || [];
  return roots.map((g) => buildNode(g, 1));
}

export function getDescendantGroupIds(groups: SiteGroup[], rootId: string): Set<string> {
  const result = new Set<string>([rootId]);
  const childrenByParent = new Map<string, string[]>();
  for (const g of groups) {
    if (g.parent_id) {
      const list = childrenByParent.get(g.parent_id) || [];
      list.push(g.id);
      childrenByParent.set(g.parent_id, list);
    }
  }
  const queue = [rootId];
  while (queue.length > 0) {
    const cur = queue.shift()!;
    for (const cid of childrenByParent.get(cur) || []) {
      if (!result.has(cid)) {
        result.add(cid);
        queue.push(cid);
      }
    }
  }
  return result;
}

export function getGroupBreadcrumb(groups: SiteGroup[], groupId: string): SiteGroup[] {
  const byId = new Map<string, SiteGroup>();
  for (const g of groups) {
    byId.set(g.id, g);
  }
  const trail: SiteGroup[] = [];
  const seen = new Set<string>();
  let cur: string | null | undefined = groupId;
  while (cur && !seen.has(cur)) {
    seen.add(cur);
    const g = byId.get(cur);
    if (!g) break;
    trail.unshift(g);
    cur = g.parent_id;
  }
  return trail;
}

export function isDefaultGroup(group: Pick<SiteGroup, 'id' | 'is_default'>): boolean {
  return group.is_default || group.id === DEFAULT_GROUP_ID;
}

export function getGroupDisplayName(
  group: Pick<SiteGroup, 'id' | 'name' | 'is_default'>,
  defaultLabel: string
): string {
  return isDefaultGroup(group) ? defaultLabel : group.name;
}

export function getGroupPathLabel(
  groups: SiteGroup[],
  groupId: string,
  defaultLabel: string
): string {
  const trail = getGroupBreadcrumb(groups, groupId);
  if (trail.length === 0) return defaultLabel;
  return trail.map((g) => getGroupDisplayName(g, defaultLabel)).join(' / ');
}

export function buildGroupPathMap(groups: SiteGroup[], defaultLabel: string): Map<string, string> {
  const byId = new Map<string, SiteGroup>();
  for (const g of groups) {
    byId.set(g.id, g);
  }
  const memo = new Map<string, string>();

  function resolvePath(id: string, visiting: Set<string>): string {
    const cached = memo.get(id);
    if (cached !== undefined) return cached;
    const g = byId.get(id);
    if (!g) return defaultLabel;
    const selfLabel = getGroupDisplayName(g, defaultLabel);
    if (!g.parent_id || !byId.has(g.parent_id) || visiting.has(g.parent_id)) {
      memo.set(id, selfLabel);
      return selfLabel;
    }
    visiting.add(id);
    const parentLabel = resolvePath(g.parent_id, visiting);
    visiting.delete(id);
    const full = `${parentLabel} / ${selfLabel}`;
    memo.set(id, full);
    return full;
  }

  for (const g of groups) {
    resolvePath(g.id, new Set<string>());
  }
  return memo;
}

export function flattenGroupOptions(
  groups: SiteGroup[],
  options: {
    excludeSubtreeOf?: string | null;
    includeDefault?: boolean;
    maxDepth?: number;
    defaultLabel: string;
  }
): GroupSelectOption[] {
  const { excludeSubtreeOf = null, includeDefault = true, maxDepth, defaultLabel } = options;
  const excluded = excludeSubtreeOf
    ? getDescendantGroupIds(groups, excludeSubtreeOf)
    : new Set<string>();
  const tree = buildGroupTree(groups, []);
  const out: GroupSelectOption[] = [];

  function walk(nodes: SiteGroupTreeNode[], parentPath: string[]) {
    for (const node of nodes) {
      const g = node.group;
      if (!includeDefault && isDefaultGroup(g)) {
        continue;
      }
      if (excluded.has(g.id)) {
        continue;
      }
      if (maxDepth !== undefined && node.depth > maxDepth) {
        continue;
      }
      const displayName = getGroupDisplayName(g, defaultLabel);
      const nextPath = [...parentPath, displayName];
      out.push({
        id: g.id,
        pathLabel: nextPath.join(' / '),
      });
      walk(node.children, nextPath);
    }
  }

  walk(tree, []);
  return out;
}
