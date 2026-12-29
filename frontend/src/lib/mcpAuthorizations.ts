import {
  buildGroupPathMap,
  buildGroupTree,
  getDescendantGroupIds,
  getGroupBreadcrumb,
  getGroupDisplayName,
  isDefaultGroup,
  type SiteGroupTreeNode,
} from './site/siteGroups.ts';
import {
  DEFAULT_GROUP_ID,
  type MCPSitePermission,
  type RuntimeType,
  type Site,
  type SiteGroup,
} from '../types.ts';

export const MCP_AUTH_PAGE_SIZE_OPTIONS = [10, 20, 50, 100, 200] as const;

export type MCPAuthPageSize = (typeof MCP_AUTH_PAGE_SIZE_OPTIONS)[number];

export const DEFAULT_MCP_AUTH_PAGE_SIZE: MCPAuthPageSize = 10;

export const MCP_AUTH_PAGE_SIZE_STORAGE_KEY = 'noone-mcp-auth-page-size';

export interface MCPAuthPaginationResult<T> {
  currentPage: number;
  totalPages: number;
  totalItems: number;
  pagedItems: T[];
}

export function normalizeMCPAuthPageSize(
  value: unknown,
  fallback: MCPAuthPageSize = DEFAULT_MCP_AUTH_PAGE_SIZE
): MCPAuthPageSize {
  const numeric = typeof value === 'number' ? value : Number(value);
  if (!Number.isFinite(numeric)) {
    return fallback;
  }
  const matched = MCP_AUTH_PAGE_SIZE_OPTIONS.find((option) => option === numeric);
  return matched ?? fallback;
}

export function loadStoredMCPAuthPageSize(
  storage: Pick<Storage, 'getItem'> | null,
  key: string = MCP_AUTH_PAGE_SIZE_STORAGE_KEY,
  fallback: MCPAuthPageSize = DEFAULT_MCP_AUTH_PAGE_SIZE
): MCPAuthPageSize {
  if (!storage) {
    return fallback;
  }
  try {
    return normalizeMCPAuthPageSize(storage.getItem(key), fallback);
  } catch {
    return fallback;
  }
}

export function saveStoredMCPAuthPageSize(
  storage: Pick<Storage, 'setItem'> | null,
  pageSize: MCPAuthPageSize,
  key: string = MCP_AUTH_PAGE_SIZE_STORAGE_KEY
): void {
  if (!storage) {
    return;
  }
  try {
    storage.setItem(key, String(pageSize));
  } catch {
    // ignore storage errors
  }
}

export function computeMCPAuthPagination<T>(
  items: readonly T[],
  requestedPage: number,
  pageSize: MCPAuthPageSize
): MCPAuthPaginationResult<T> {
  const totalItems = items.length;
  const totalPages = Math.max(1, Math.ceil(totalItems / pageSize));
  const parsedPage = Number.isFinite(requestedPage) ? Math.trunc(requestedPage) : 1;
  const currentPage = Math.min(Math.max(1, parsedPage || 1), totalPages);
  const start = (currentPage - 1) * pageSize;
  return {
    currentPage,
    totalPages,
    totalItems,
    pagedItems: items.slice(start, start + pageSize),
  };
}

export type MCPAuthStatusFilter = 'all' | 'authorized' | 'high_risk' | 'denied' | 'expired';

export type MCPAuthStatus = 'denied' | 'authorized' | 'high_risk' | 'expired';

export interface MCPSiteAuthEvaluation {
  site: Site;
  permission?: MCPSitePermission;
  scopes: string[];
  highRiskScopes: string[];
  readOnlyScopes: string[];
  allowedRoots: string[];
  hasAuth: boolean;
  expired: boolean;
  isActiveAuth: boolean;
  hasFileScope: boolean;
  isUnrestrictedRoots: boolean;
  isHighRisk: boolean;
  status: MCPAuthStatus;
}

export interface MCPAuthStatusCounts {
  all: number;
  authorized: number;
  high_risk: number;
  denied: number;
  expired: number;
}

export interface MCPGroupAuthTreeNode {
  group: SiteGroup;
  depth: number;
  children: MCPGroupAuthTreeNode[];
  directSiteCount: number;
  totalSiteCount: number;
  authorizedCount: number;
  highRiskCount: number;
  expiredCount: number;
}

export interface MCPGroupSection {
  groupId: string;
  group: SiteGroup;
  pathLabel: string;
  isDefault: boolean;
  items: MCPSiteAuthEvaluation[];
  authorizedCount: number;
  highRiskCount: number;
  expiredCount: number;
}

export function isMCPPermissionExpired(
  expiresAt?: string | null,
  nowMs: number = Date.now()
): boolean {
  if (!expiresAt) return false;
  const parsed = Date.parse(expiresAt);
  return Number.isNaN(parsed) || nowMs > parsed;
}

export function ensureEffectiveSiteGroups(
  groups: readonly SiteGroup[],
  sites: readonly Site[]
): SiteGroup[] {
  const hasDefault = groups.some((g) => isDefaultGroup(g));
  if (hasDefault) {
    return [...groups];
  }
  const existingIds = new Set(groups.map((g) => g.id));
  let fallbackCount = 0;
  for (const st of sites) {
    if (!st.group_id || !existingIds.has(st.group_id)) {
      fallbackCount += 1;
    }
  }
  const syntheticDefault: SiteGroup = {
    id: DEFAULT_GROUP_ID,
    name: 'Default',
    parent_id: null,
    sort_order: 0,
    is_default: true,
    created_at: '',
    site_count: fallbackCount,
  };
  return [syntheticDefault, ...groups];
}

export function resolveSiteGroupId(site: Site, knownGroupIds: ReadonlySet<string>): string {
  if (site.group_id && knownGroupIds.has(site.group_id)) {
    return site.group_id;
  }
  return DEFAULT_GROUP_ID;
}

export function orderGrantedScopes(
  scopes: readonly string[],
  canonicalOrder: readonly string[]
): string[] {
  if (scopes.length <= 1) {
    return [...scopes];
  }
  const unique = new Set(scopes);
  const ordered: string[] = [];
  for (const id of canonicalOrder) {
    if (unique.has(id)) {
      ordered.push(id);
      unique.delete(id);
    }
  }
  if (unique.size > 0) {
    const extras = [...unique].sort((a, b) => a.localeCompare(b));
    ordered.push(...extras);
  }
  return ordered;
}

export function evaluateMCPSiteAuthorizations(
  sites: readonly Site[],
  permissions: Readonly<Record<string, MCPSitePermission>>,
  canonicalScopeIds: readonly string[],
  highRiskScopes: ReadonlySet<string>,
  nowMs: number = Date.now()
): {
  evaluations: MCPSiteAuthEvaluation[];
  bySiteId: Map<string, MCPSiteAuthEvaluation>;
} {
  const evaluations: MCPSiteAuthEvaluation[] = [];
  const bySiteId = new Map<string, MCPSiteAuthEvaluation>();

  for (const site of sites) {
    const permission = permissions[site.id];
    const scopes = orderGrantedScopes(permission?.scopes || [], canonicalScopeIds);
    const allowedRoots = [...(permission?.allowed_roots || [])];
    const hasAuth = scopes.length > 0;
    const expired = hasAuth && isMCPPermissionExpired(permission?.expires_at, nowMs);
    const isActiveAuth = hasAuth && !expired;
    const highRiskList = scopes.filter((sc) => highRiskScopes.has(sc));
    const readOnlyList = scopes.filter((sc) => !highRiskScopes.has(sc));
    const hasFileScope = scopes.includes('file:read') || scopes.includes('file:write');
    const isUnrestrictedRoots = hasAuth && hasFileScope && allowedRoots.length === 0;
    const isHighRisk = isActiveAuth && (highRiskList.length > 0 || isUnrestrictedRoots);

    let status: MCPAuthStatus = 'denied';
    if (expired) {
      status = 'expired';
    } else if (isHighRisk) {
      status = 'high_risk';
    } else if (isActiveAuth) {
      status = 'authorized';
    }

    const evaluation: MCPSiteAuthEvaluation = {
      site,
      permission,
      scopes,
      highRiskScopes: highRiskList,
      readOnlyScopes: readOnlyList,
      allowedRoots,
      hasAuth,
      expired,
      isActiveAuth,
      hasFileScope,
      isUnrestrictedRoots,
      isHighRisk,
      status,
    };
    evaluations.push(evaluation);
    bySiteId.set(site.id, evaluation);
  }

  return { evaluations, bySiteId };
}

export function buildMCPGroupAuthTree(
  groups: readonly SiteGroup[],
  sites: readonly Site[],
  evalBySiteId: ReadonlyMap<string, MCPSiteAuthEvaluation>
): MCPGroupAuthTreeNode[] {
  const effectiveGroups = ensureEffectiveSiteGroups(groups, sites);
  const knownIds = new Set(effectiveGroups.map((g) => g.id));
  const baseTree = buildGroupTree(effectiveGroups, [...sites]);

  const directStats = new Map<
    string,
    { direct: number; authorized: number; highRisk: number; expired: number }
  >();
  for (const site of sites) {
    const gid = resolveSiteGroupId(site, knownIds);
    const stats = directStats.get(gid) ?? { direct: 0, authorized: 0, highRisk: 0, expired: 0 };
    stats.direct += 1;
    const evaluation = evalBySiteId.get(site.id);
    if (evaluation) {
      if (evaluation.isActiveAuth) stats.authorized += 1;
      if (evaluation.isHighRisk) stats.highRisk += 1;
      if (evaluation.expired) stats.expired += 1;
    }
    directStats.set(gid, stats);
  }

  function convert(node: SiteGroupTreeNode): MCPGroupAuthTreeNode {
    const children = node.children.map(convert);
    const own = directStats.get(node.group.id) ?? {
      direct: 0,
      authorized: 0,
      highRisk: 0,
      expired: 0,
    };
    let totalSiteCount = own.direct;
    let authorizedCount = own.authorized;
    let highRiskCount = own.highRisk;
    let expiredCount = own.expired;
    for (const child of children) {
      totalSiteCount += child.totalSiteCount;
      authorizedCount += child.authorizedCount;
      highRiskCount += child.highRiskCount;
      expiredCount += child.expiredCount;
    }
    return {
      group: node.group,
      depth: node.depth,
      children,
      directSiteCount: own.direct,
      totalSiteCount,
      authorizedCount,
      highRiskCount,
      expiredCount,
    };
  }

  return baseTree.map(convert);
}

export function resolveInitialMCPGroupId(treeNodes: readonly MCPGroupAuthTreeNode[]): string {
  if (treeNodes.length === 0) return DEFAULT_GROUP_ID;
  const firstNonEmpty = treeNodes.find((node) => node.totalSiteCount > 0);
  return (firstNonEmpty ?? treeNodes[0]).group.id;
}

export function computeMCPAuthStatusCounts(
  items: readonly MCPSiteAuthEvaluation[]
): MCPAuthStatusCounts {
  const counts: MCPAuthStatusCounts = {
    all: items.length,
    authorized: 0,
    high_risk: 0,
    denied: 0,
    expired: 0,
  };
  for (const item of items) {
    if (item.isActiveAuth) counts.authorized += 1;
    if (item.isHighRisk) counts.high_risk += 1;
    if (!item.hasAuth) counts.denied += 1;
    if (item.expired) counts.expired += 1;
  }
  return counts;
}

function matchesStatusFilter(
  item: MCPSiteAuthEvaluation,
  statusFilter: MCPAuthStatusFilter
): boolean {
  switch (statusFilter) {
    case 'authorized':
      return item.isActiveAuth;
    case 'high_risk':
      return item.isHighRisk;
    case 'denied':
      return !item.hasAuth;
    case 'expired':
      return item.expired;
    case 'all':
    default:
      return true;
  }
}

function matchesSearchQuery(
  item: MCPSiteAuthEvaluation,
  query: string,
  groupPathLabel: string
): boolean {
  if (!query) return true;
  const haystacks = [
    item.site.name,
    item.site.endpoint || '',
    item.site.runtime,
    groupPathLabel,
    ...item.scopes,
    ...item.allowedRoots,
  ];
  return haystacks.some((value) => value.toLowerCase().includes(query));
}

function resolveSectionPathLabel(
  effectiveGroups: SiteGroup[],
  groupId: string,
  selectedGroupId: string | null,
  fullPathMap: Map<string, string>,
  defaultLabel: string
): string {
  if (!selectedGroupId) {
    return fullPathMap.get(groupId) || defaultLabel;
  }
  const trail = getGroupBreadcrumb(effectiveGroups, groupId);
  const startIdx = trail.findIndex((g) => g.id === selectedGroupId);
  if (startIdx >= 0) {
    return trail
      .slice(startIdx)
      .map((g) => getGroupDisplayName(g, defaultLabel))
      .join(' / ');
  }
  return fullPathMap.get(groupId) || defaultLabel;
}

function resolveRelativeSubgroupLabel(
  effectiveGroups: SiteGroup[],
  groupId: string,
  selectedGroupId: string | null,
  defaultLabel: string
): string | null {
  if (!selectedGroupId || groupId === selectedGroupId) {
    return null;
  }
  const trail = getGroupBreadcrumb(effectiveGroups, groupId);
  const startIdx = trail.findIndex((g) => g.id === selectedGroupId);
  const relativeTrail = startIdx >= 0 ? trail.slice(startIdx + 1) : trail;
  if (relativeTrail.length === 0) {
    return null;
  }
  return relativeTrail.map((g) => getGroupDisplayName(g, defaultLabel)).join(' / ');
}

export function filterMCPSiteAuthorizations(
  evaluations: readonly MCPSiteAuthEvaluation[],
  options: {
    groups: readonly SiteGroup[];
    selectedGroupId: string | null;
    statusFilter: MCPAuthStatusFilter;
    runtimeFilter: '' | RuntimeType;
    searchQuery: string;
    defaultLabel: string;
  }
): {
  scopedItems: MCPSiteAuthEvaluation[];
  scopedCounts: MCPAuthStatusCounts;
  filteredItems: MCPSiteAuthEvaluation[];
  sections: MCPGroupSection[];
  relativeSubgroupBySiteId: Map<string, { groupId: string; label: string }>;
} {
  const sites = evaluations.map((e) => e.site);
  const effectiveGroups = ensureEffectiveSiteGroups(options.groups, sites);
  const knownIds = new Set(effectiveGroups.map((g) => g.id));
  const fullPathMap = buildGroupPathMap(effectiveGroups, options.defaultLabel);

  const allowedGroupIds =
    options.selectedGroupId && knownIds.has(options.selectedGroupId)
      ? getDescendantGroupIds(effectiveGroups, options.selectedGroupId)
      : null;

  const scopedItems = allowedGroupIds
    ? evaluations.filter((item) => allowedGroupIds.has(resolveSiteGroupId(item.site, knownIds)))
    : [...evaluations];

  const scopedCounts = computeMCPAuthStatusCounts(scopedItems);
  const normalizedQuery = options.searchQuery.trim().toLowerCase();

  const filteredItems = scopedItems.filter((item) => {
    if (!matchesStatusFilter(item, options.statusFilter)) return false;
    if (options.runtimeFilter && item.site.runtime !== options.runtimeFilter) return false;
    const gid = resolveSiteGroupId(item.site, knownIds);
    const groupPath = fullPathMap.get(gid) || options.defaultLabel;
    return matchesSearchQuery(item, normalizedQuery, groupPath);
  });

  const bucketByGroupId = new Map<string, MCPSiteAuthEvaluation[]>();
  for (const item of filteredItems) {
    const gid = resolveSiteGroupId(item.site, knownIds);
    const list = bucketByGroupId.get(gid);
    if (list) list.push(item);
    else bucketByGroupId.set(gid, [item]);
  }

  const orderedTree = buildGroupTree(effectiveGroups, []);
  const sections: MCPGroupSection[] = [];
  const visitedGroupIds = new Set<string>();

  function collectSections(nodes: SiteGroupTreeNode[]) {
    for (const node of nodes) {
      const gid = node.group.id;
      visitedGroupIds.add(gid);
      const items = bucketByGroupId.get(gid);
      if (items && items.length > 0) {
        let authorizedCount = 0;
        let highRiskCount = 0;
        let expiredCount = 0;
        for (const item of items) {
          if (item.isActiveAuth) authorizedCount += 1;
          if (item.isHighRisk) highRiskCount += 1;
          if (item.expired) expiredCount += 1;
        }
        sections.push({
          groupId: gid,
          group: node.group,
          pathLabel: resolveSectionPathLabel(
            effectiveGroups,
            gid,
            options.selectedGroupId,
            fullPathMap,
            options.defaultLabel
          ),
          isDefault: isDefaultGroup(node.group),
          items,
          authorizedCount,
          highRiskCount,
          expiredCount,
        });
      }
      collectSections(node.children);
    }
  }

  collectSections(orderedTree);

  for (const [gid, items] of bucketByGroupId.entries()) {
    if (visitedGroupIds.has(gid) || items.length === 0) continue;
    const group = effectiveGroups.find((g) => g.id === gid) ?? effectiveGroups[0];
    let authorizedCount = 0;
    let highRiskCount = 0;
    let expiredCount = 0;
    for (const item of items) {
      if (item.isActiveAuth) authorizedCount += 1;
      if (item.isHighRisk) highRiskCount += 1;
      if (item.expired) expiredCount += 1;
    }
    sections.push({
      groupId: gid,
      group,
      pathLabel: resolveSectionPathLabel(
        effectiveGroups,
        gid,
        options.selectedGroupId,
        fullPathMap,
        options.defaultLabel
      ),
      isDefault: isDefaultGroup(group),
      items,
      authorizedCount,
      highRiskCount,
      expiredCount,
    });
  }

  const orderedFilteredItems: MCPSiteAuthEvaluation[] = [];
  const relativeSubgroupBySiteId = new Map<string, { groupId: string; label: string }>();
  for (const section of sections) {
    orderedFilteredItems.push(...section.items);
    const relativeLabel = resolveRelativeSubgroupLabel(
      effectiveGroups,
      section.groupId,
      options.selectedGroupId,
      options.defaultLabel
    );
    if (relativeLabel) {
      for (const item of section.items) {
        relativeSubgroupBySiteId.set(item.site.id, {
          groupId: section.groupId,
          label: relativeLabel,
        });
      }
    }
  }

  return {
    scopedItems,
    scopedCounts,
    filteredItems: orderedFilteredItems,
    sections,
    relativeSubgroupBySiteId,
  };
}
