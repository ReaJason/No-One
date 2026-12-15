import type { Site, SiteGroup } from '@/types';

const DEFAULT_GROUP_ID = 'default';

export const MAX_GROUP_DEPTH = 5;

export interface SiteGroupTreeNode {
  group: SiteGroup;
  depth: number;
  children: SiteGroupTreeNode[];
  directSites: Site[];
  totalSiteCount: number;
  descendantGroupCount: number;
}

export interface GroupSelectOption {
  id: string;
  label: string;
  pathLabel: string;
  depth: number;
  isDefault: boolean;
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

  const sitesByGroup = new Map<string, Site[]>();
  for (const st of sites) {
    const gid = st.group_id && byId.has(st.group_id) ? st.group_id : DEFAULT_GROUP_ID;
    const list = sitesByGroup.get(gid) || [];
    list.push(st);
    sitesByGroup.set(gid, list);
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
    const directSites = sitesByGroup.get(group.id) || [];
    let totalSiteCount = directSites.length;
    let descendantGroupCount = children.length;
    for (const child of children) {
      totalSiteCount += child.totalSiteCount;
      descendantGroupCount += child.descendantGroupCount;
    }
    return {
      group,
      depth,
      children,
      directSites,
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
      const indent = node.depth > 1 ? `${'\u00A0\u00A0'.repeat(node.depth - 1)}└ ` : '';
      out.push({
        id: g.id,
        label: `${indent}${displayName}`,
        pathLabel: nextPath.join(' / '),
        depth: node.depth,
        isDefault: isDefaultGroup(g),
      });
      walk(node.children, nextPath);
    }
  }

  walk(tree, []);
  return out;
}
