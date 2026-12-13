import assert from 'node:assert/strict';
import test from 'node:test';

import type { Site, SiteGroup } from '../types.ts';
import {
  buildGroupTree,
  flattenGroupOptions,
  getDescendantGroupIds,
  getGroupBreadcrumb,
  getGroupPathLabel,
} from './siteGroups.ts';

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

function makeSite(id: string, group_id: string): Site {
  return {
    id,
    group_id,
    name: id,
    runtime: 'nodejs',
    endpoint: '',
    tls_verify: false,
    credential_ref: 'ref',
    credential_bound: true,
    created_at: '2026-01-01T00:00:00Z',
    protocol: 'none',
    tls_mode: 'none',
    status: 'pending_deploy',
    snapshot_count: 0,
  };
}

test('buildGroupTree aggregates nested counts and guards against self/cycle loops', () => {
  const groups: SiteGroup[] = [
    makeGroup({ id: 'default', name: 'Default', is_default: true }),
    makeGroup({ id: 'g1', name: 'ERP' }),
    makeGroup({ id: 'g2', name: 'Orders', parent_id: 'g1' }),
    makeGroup({ id: 'g3', name: 'SelfLoop', parent_id: 'g3' }),
  ];
  const sites = [makeSite('s1', 'g2'), makeSite('s2', 'g1'), makeSite('s3', 'unknown-group')];

  const tree = buildGroupTree(groups, sites);
  assert.equal(tree[0].group.id, 'default');
  assert.equal(tree[0].totalSiteCount, 1);

  const erp = tree.find((n) => n.group.id === 'g1');
  assert.ok(erp);
  assert.equal(erp.totalSiteCount, 2);
  assert.equal(erp.descendantGroupCount, 1);
  assert.equal(erp.children[0].group.id, 'g2');
  assert.equal(erp.children[0].depth, 2);

  // Self-referencing group becomes a root without infinite recursion
  assert.ok(tree.some((n) => n.group.id === 'g3'));
});

test('getDescendantGroupIds, breadcrumb, and flattenGroupOptions honor exclusions and maxDepth', () => {
  const groups: SiteGroup[] = [
    makeGroup({ id: 'default', name: 'Default', is_default: true }),
    makeGroup({ id: 'a', name: 'RootA' }),
    makeGroup({ id: 'b', name: 'ChildB', parent_id: 'a' }),
    makeGroup({ id: 'c', name: 'LeafC', parent_id: 'b' }),
  ];

  const desc = getDescendantGroupIds(groups, 'a');
  assert.deepEqual([...desc].sort(), ['a', 'b', 'c']);

  const crumb = getGroupBreadcrumb(groups, 'c');
  assert.deepEqual(
    crumb.map((g) => g.id),
    ['a', 'b', 'c']
  );
  assert.equal(getGroupPathLabel(groups, 'c', 'Default'), 'RootA / ChildB / LeafC');

  const opts = flattenGroupOptions(groups, {
    includeDefault: false,
    excludeSubtreeOf: 'b',
    maxDepth: 2,
    defaultLabel: 'Default',
  });
  assert.deepEqual(
    opts.map((o) => o.id),
    ['a']
  );
});
