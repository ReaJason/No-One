import assert from 'node:assert/strict';
import test from 'node:test';

import type { MCPSitePermission, RuntimeType, Site, SiteGroup } from '../types.ts';
import {
  buildMCPGroupAuthTree,
  computeMCPAuthPagination,
  DEFAULT_MCP_AUTH_PAGE_SIZE,
  ensureEffectiveSiteGroups,
  evaluateMCPSiteAuthorizations,
  filterMCPSiteAuthorizations,
  normalizeMCPAuthPageSize,
  orderGrantedScopes,
  resolveInitialMCPGroupId,
} from './mcpAuthorizations.ts';

const CANONICAL_SCOPES = ['diag:read', 'proc:read', 'file:read', 'file:write', 'cmd:exec'];
const HIGH_RISK = new Set(['file:write', 'cmd:exec']);

function makeGroup(overrides: Partial<SiteGroup> & { id: string; name: string }): SiteGroup {
  return {
    parent_id: null,
    sort_order: 0,
    is_default: false,
    created_at: '2026-01-01T00:00:00Z',
    site_count: 0,
    ...overrides,
  };
}

function makeSite(
  id: string,
  group_id: string,
  overrides?: Partial<Site> & { runtime?: RuntimeType }
): Site {
  return {
    id,
    group_id,
    name: `site-${id}`,
    runtime: 'java',
    endpoint: `http://127.0.0.1:8080/${id}`,
    tls_verify: false,
    credential_ref: 'ref',
    credential_bound: true,
    created_at: '2026-01-01T00:00:00Z',
    protocol: 'http',
    tls_mode: 'http',
    status: 'connected',
    snapshot_count: 0,
    ...overrides,
  };
}

test('ensureEffectiveSiteGroups synthesizes default group when groups list is empty or lacks default', () => {
  const sites = [makeSite('s1', 'default'), makeSite('s2', 'missing-group')];
  const synthesized = ensureEffectiveSiteGroups([], sites);
  assert.equal(synthesized.length, 1);
  assert.equal(synthesized[0].id, 'default');
  assert.equal(synthesized[0].is_default, true);
  assert.equal(synthesized[0].site_count, 2);

  const customOnly = [makeGroup({ id: 'prod', name: 'Prod' })];
  const withDefault = ensureEffectiveSiteGroups(customOnly, [
    makeSite('s1', 'prod'),
    makeSite('s2', 'unknown'),
  ]);
  assert.equal(withDefault.length, 2);
  assert.equal(withDefault[0].id, 'default');
  assert.equal(withDefault[0].site_count, 1);
});

test('orderGrantedScopes preserves canonical order, deduplicates, and appends unknown scopes alphabetically', () => {
  const ordered = orderGrantedScopes(
    ['cmd:exec', 'z:custom', 'diag:read', 'a:custom', 'diag:read', 'file:read'],
    CANONICAL_SCOPES
  );
  assert.deepEqual(ordered, ['diag:read', 'file:read', 'cmd:exec', 'a:custom', 'z:custom']);
});

test('evaluateMCPSiteAuthorizations classifies readonly, high-risk scope, unrestricted root, expired, and denied sites', () => {
  const nowMs = Date.parse('2026-06-01T12:00:00Z');
  const sites = [
    makeSite('denied', 'default'),
    makeSite('readonly', 'default'),
    makeSite('cmd', 'default'),
    makeSite('wildcard-root', 'default'),
    makeSite('expired', 'default'),
  ];
  const permissions: Record<string, MCPSitePermission> = {
    readonly: {
      site_id: 'readonly',
      scopes: ['file:read', 'diag:read'],
      allowed_roots: ['/var/www'],
      expires_at: '2026-06-02T12:00:00Z',
    },
    cmd: {
      site_id: 'cmd',
      scopes: ['cmd:exec', 'diag:read'],
      allowed_roots: [],
    },
    'wildcard-root': {
      site_id: 'wildcard-root',
      scopes: ['file:read'],
      allowed_roots: [],
    },
    expired: {
      site_id: 'expired',
      scopes: ['cmd:exec'],
      allowed_roots: [],
      expires_at: '2026-05-31T12:00:00Z',
    },
  };

  const { bySiteId } = evaluateMCPSiteAuthorizations(
    sites,
    permissions,
    CANONICAL_SCOPES,
    HIGH_RISK,
    nowMs
  );

  assert.equal(bySiteId.get('denied')?.status, 'denied');
  assert.equal(bySiteId.get('denied')?.hasAuth, false);

  const readonlyEval = bySiteId.get('readonly');
  assert.ok(readonlyEval);
  assert.equal(readonlyEval.status, 'authorized');
  assert.equal(readonlyEval.isActiveAuth, true);
  assert.equal(readonlyEval.isHighRisk, false);
  assert.equal(readonlyEval.isUnrestrictedRoots, false);
  assert.deepEqual(readonlyEval.scopes, ['diag:read', 'file:read']);

  const cmdEval = bySiteId.get('cmd');
  assert.ok(cmdEval);
  assert.equal(cmdEval.status, 'high_risk');
  assert.equal(cmdEval.isHighRisk, true);
  assert.deepEqual(cmdEval.highRiskScopes, ['cmd:exec']);

  const wildcardEval = bySiteId.get('wildcard-root');
  assert.ok(wildcardEval);
  assert.equal(wildcardEval.status, 'high_risk');
  assert.equal(wildcardEval.isUnrestrictedRoots, true);
  assert.equal(wildcardEval.isHighRisk, true);

  const expiredEval = bySiteId.get('expired');
  assert.ok(expiredEval);
  assert.equal(expiredEval.status, 'expired');
  assert.equal(expiredEval.expired, true);
  assert.equal(expiredEval.isActiveAuth, false);
  assert.equal(expiredEval.isHighRisk, false);
});

test('buildMCPGroupAuthTree aggregates subtree site, authorized, high-risk, and expired counts', () => {
  const nowMs = Date.parse('2026-06-01T12:00:00Z');
  const groups = [
    makeGroup({ id: 'default', name: 'Default', is_default: true }),
    makeGroup({ id: 'prod', name: 'Prod', sort_order: 1 }),
    makeGroup({ id: 'pay', name: 'Payment', parent_id: 'prod', sort_order: 1 }),
    makeGroup({ id: 'empty', name: 'Empty', sort_order: 2 }),
  ];
  const sites = [
    makeSite('s-def', 'default'),
    makeSite('s-prod', 'prod'),
    makeSite('s-pay-1', 'pay'),
    makeSite('s-pay-2', 'pay'),
  ];
  const permissions: Record<string, MCPSitePermission> = {
    's-prod': { site_id: 's-prod', scopes: ['diag:read'], allowed_roots: [] },
    's-pay-1': { site_id: 's-pay-1', scopes: ['cmd:exec'], allowed_roots: [] },
    's-pay-2': {
      site_id: 's-pay-2',
      scopes: ['diag:read'],
      allowed_roots: [],
      expires_at: '2026-01-01T00:00:00Z',
    },
  };
  const { bySiteId } = evaluateMCPSiteAuthorizations(
    sites,
    permissions,
    CANONICAL_SCOPES,
    HIGH_RISK,
    nowMs
  );

  const tree = buildMCPGroupAuthTree(groups, sites, bySiteId);
  assert.equal(tree[0].group.id, 'default');
  assert.equal(tree[0].totalSiteCount, 1);
  assert.equal(tree[0].authorizedCount, 0);

  const prodNode = tree.find((n) => n.group.id === 'prod');
  assert.ok(prodNode);
  assert.equal(prodNode.directSiteCount, 1);
  assert.equal(prodNode.totalSiteCount, 3);
  assert.equal(prodNode.authorizedCount, 2);
  assert.equal(prodNode.highRiskCount, 1);
  assert.equal(prodNode.expiredCount, 1);

  const payNode = prodNode.children[0];
  assert.equal(payNode.group.id, 'pay');
  assert.equal(payNode.totalSiteCount, 2);
  assert.equal(payNode.authorizedCount, 1);
  assert.equal(payNode.highRiskCount, 1);
  assert.equal(payNode.expiredCount, 1);

  const emptyNode = tree.find((n) => n.group.id === 'empty');
  assert.ok(emptyNode);
  assert.equal(emptyNode.totalSiteCount, 0);
});

test('filterMCPSiteAuthorizations scopes by group subtree, filters by status/runtime/search, and orders sections', () => {
  const nowMs = Date.parse('2026-06-01T12:00:00Z');
  const groups = [
    makeGroup({ id: 'default', name: 'Default', is_default: true }),
    makeGroup({ id: 'prod', name: 'Prod', sort_order: 1 }),
    makeGroup({ id: 'pay', name: 'Payment', parent_id: 'prod', sort_order: 1 }),
  ];
  const sites = [
    makeSite('s-def', 'default', { name: 'Local PHP', runtime: 'php' }),
    makeSite('s-prod', 'prod', { name: 'Gateway Java', runtime: 'java' }),
    makeSite('s-pay', 'pay', { name: 'Billing Node', runtime: 'nodejs' }),
  ];
  const permissions: Record<string, MCPSitePermission> = {
    's-prod': { site_id: 's-prod', scopes: ['diag:read'], allowed_roots: [] },
    's-pay': {
      site_id: 's-pay',
      scopes: ['file:read', 'cmd:exec'],
      allowed_roots: ['/srv/billing'],
    },
  };
  const { evaluations } = evaluateMCPSiteAuthorizations(
    sites,
    permissions,
    CANONICAL_SCOPES,
    HIGH_RISK,
    nowMs
  );

  // All Sites view builds sections in tree order with full paths
  const allResult = filterMCPSiteAuthorizations(evaluations, {
    groups,
    selectedGroupId: null,
    statusFilter: 'all',
    runtimeFilter: '',
    searchQuery: '',
    defaultLabel: 'Default',
  });
  assert.deepEqual(
    allResult.sections.map((s) => ({ id: s.groupId, path: s.pathLabel })),
    [
      { id: 'default', path: 'Default' },
      { id: 'prod', path: 'Prod' },
      { id: 'pay', path: 'Prod / Payment' },
    ]
  );
  assert.deepEqual(allResult.scopedCounts, {
    all: 3,
    authorized: 2,
    high_risk: 1,
    denied: 1,
    expired: 0,
  });

  // Parent group selection includes descendants, orders parent before child, and exposes relative subgroup chips
  const prodAll = filterMCPSiteAuthorizations(evaluations, {
    groups,
    selectedGroupId: 'prod',
    statusFilter: 'all',
    runtimeFilter: '',
    searchQuery: '',
    defaultLabel: 'Default',
  });
  assert.deepEqual(
    prodAll.filteredItems.map((i) => i.site.id),
    ['s-prod', 's-pay']
  );
  assert.equal(prodAll.relativeSubgroupBySiteId.get('s-prod'), undefined);
  assert.deepEqual(prodAll.relativeSubgroupBySiteId.get('s-pay'), {
    groupId: 'pay',
    label: 'Payment',
  });

  // Parent group selection keeps counts scoped to subtree
  const prodResult = filterMCPSiteAuthorizations(evaluations, {
    groups,
    selectedGroupId: 'prod',
    statusFilter: 'high_risk',
    runtimeFilter: '',
    searchQuery: '',
    defaultLabel: 'Default',
  });
  assert.equal(prodResult.scopedItems.length, 2);
  assert.equal(prodResult.scopedCounts.authorized, 2);
  assert.equal(prodResult.scopedCounts.high_risk, 1);
  assert.deepEqual(
    prodResult.filteredItems.map((i) => i.site.id),
    ['s-pay']
  );
  assert.equal(prodResult.sections[0].pathLabel, 'Prod / Payment');

  // Search matches granted scope and allowed root
  const scopeSearch = filterMCPSiteAuthorizations(evaluations, {
    groups,
    selectedGroupId: null,
    statusFilter: 'all',
    runtimeFilter: 'nodejs',
    searchQuery: '/srv/billing',
    defaultLabel: 'Default',
  });
  assert.deepEqual(
    scopeSearch.filteredItems.map((i) => i.site.id),
    ['s-pay']
  );
});

test('resolveInitialMCPGroupId prefers default when non-empty, else first non-empty root group, else first root', () => {
  const groups = [
    makeGroup({ id: 'default', name: 'Default', is_default: true }),
    makeGroup({ id: 'prod', name: 'Prod', sort_order: 1 }),
    makeGroup({ id: 'pay', name: 'Payment', parent_id: 'prod', sort_order: 1 }),
  ];

  // Default has a site -> selects default
  const sitesWithDefault = [makeSite('s1', 'default'), makeSite('s2', 'pay')];
  const evalDefault = evaluateMCPSiteAuthorizations(
    sitesWithDefault,
    {},
    CANONICAL_SCOPES,
    HIGH_RISK
  );
  const treeWithDefault = buildMCPGroupAuthTree(groups, sitesWithDefault, evalDefault.bySiteId);
  assert.equal(resolveInitialMCPGroupId(treeWithDefault), 'default');

  // Default is empty while Prod/Payment has a site -> selects prod
  const sitesNoDefault = [makeSite('s2', 'pay')];
  const evalNoDefault = evaluateMCPSiteAuthorizations(
    sitesNoDefault,
    {},
    CANONICAL_SCOPES,
    HIGH_RISK
  );
  const treeNoDefault = buildMCPGroupAuthTree(groups, sitesNoDefault, evalNoDefault.bySiteId);
  assert.equal(resolveInitialMCPGroupId(treeNoDefault), 'prod');

  // All groups empty -> falls back to default
  const treeEmpty = buildMCPGroupAuthTree(groups, [], new Map());
  assert.equal(resolveInitialMCPGroupId(treeEmpty), 'default');
});

test('MCP auth pagination defaults to 10 per page and slices/clamps pages cleanly', () => {
  assert.equal(DEFAULT_MCP_AUTH_PAGE_SIZE, 10);
  assert.equal(normalizeMCPAuthPageSize('10'), 10);
  assert.equal(normalizeMCPAuthPageSize('50'), 50);
  assert.equal(normalizeMCPAuthPageSize('invalid'), 10);

  const items = Array.from({ length: 23 }, (_, i) => i + 1);
  const page1 = computeMCPAuthPagination(items, 1, DEFAULT_MCP_AUTH_PAGE_SIZE);
  assert.equal(page1.currentPage, 1);
  assert.equal(page1.totalPages, 3);
  assert.equal(page1.pagedItems.length, 10);

  const page3 = computeMCPAuthPagination(items, 99, DEFAULT_MCP_AUTH_PAGE_SIZE);
  assert.equal(page3.currentPage, 3);
  assert.deepEqual(page3.pagedItems, [21, 22, 23]);
});
