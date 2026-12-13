import assert from 'node:assert/strict';
import test from 'node:test';

import type { Site } from '../types.ts';
import { computeHomeSiteMetrics, getHomeAttentionReasons } from './homeMetrics.ts';

function makeSite(overrides: Partial<Site> & { id: string }): Site {
  return {
    group_id: 'default',
    name: overrides.id,
    runtime: 'nodejs',
    endpoint: 'https://example.local/api',
    tls_verify: true,
    credential_ref: 'ref',
    credential_bound: true,
    created_at: '2026-01-01T00:00:00Z',
    protocol: 'https',
    tls_mode: 'https_strict',
    status: 'connected',
    snapshot_count: 1,
    ...overrides,
  };
}

test('computeHomeSiteMetrics excludes archived sites from active denominator', () => {
  const sites: Site[] = [
    makeSite({ id: 's1', status: 'connected' }),
    makeSite({ id: 's2', status: 'offline' }),
    makeSite({ id: 's3', status: 'archived', archived_at: '2026-01-02T00:00:00Z' }),
    makeSite({ id: 's4', status: 'archived', archived_at: '2026-01-03T00:00:00Z' }),
  ];

  const m = computeHomeSiteMetrics(sites);
  assert.equal(m.total, 4);
  assert.equal(m.activeTotal, 2);
  assert.equal(m.archived, 2);
  assert.equal(m.connected, 1);
  assert.equal(m.offline, 1);
  assert.equal(m.pending, 0);
  assert.equal(m.connectedPct, 50);
  assert.equal(m.offlinePct, 50);
  assert.equal(m.attentionSites.length, 1);
  assert.equal(m.attentionSites[0].id, 's2');
});

test('computeHomeSiteMetrics handles all-archived workspace without division by zero', () => {
  const sites: Site[] = [
    makeSite({
      id: 'arch-1',
      status: 'archived',
      archived_at: '2026-01-02T00:00:00Z',
      traffic_profile_hash: 'aaa',
      deployed_traffic_hash: 'bbb',
    }),
  ];

  const m = computeHomeSiteMetrics(sites);
  assert.equal(m.total, 1);
  assert.equal(m.activeTotal, 0);
  assert.equal(m.archived, 1);
  assert.equal(m.connectedPct, 0);
  assert.equal(m.offlinePct, 0);
  assert.equal(m.drift, 0);
  assert.equal(m.attentionSites.length, 0);
});

test('getHomeAttentionReasons detects rebind, offline, and traffic profile drift', () => {
  const site = makeSite({
    id: 'warn-1',
    status: 'credential_unbound',
    traffic_profile_hash: 'hash-new',
    deployed_traffic_hash: 'hash-old',
  });
  assert.deepEqual(getHomeAttentionReasons(site), ['rebind', 'drift']);
});
