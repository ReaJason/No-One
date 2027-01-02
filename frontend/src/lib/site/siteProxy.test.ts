import assert from 'node:assert/strict';
import test from 'node:test';

import { ApiError } from '../errors.ts';
import {
  computeSiteProxyChain,
  canonicalizeTunnelBridgeIp,
  extractHopUpgradeConflict,
  extractSiteInUseConflict,
  filterSiteProxyCandidates,
  formatCipherSuiteLabel,
  formatListenAddress,
  getDotNetTargetVersionConfig,
  isValidLoopbackListenHost,
  isValidTunnelListenHost,
  msToSecondsDraft,
  normalizeDotNetTargetVersion,
  parseAllowedListenHostsInput,
  resolveSiteProxyMode,
  secondsToMs,
  validateIntegerRange,
  validateTunnelProxyCredentialsDraft,
} from './siteProxy.ts';
import type { Site } from '../../types.ts';

function makeSite(overrides: Partial<Site> & { id: string; name: string }): Site {
  return {
    group_id: 'default',
    runtime: 'java',
    endpoint: `https://${overrides.id}.internal/entry`,
    tls_verify: false,
    credential_ref: 'ref',
    credential_bound: true,
    created_at: '2026-01-01T00:00:00Z',
    protocol: 'https',
    tls_mode: 'https_insecure',
    status: 'connected',
    snapshot_count: 0,
    ...overrides,
  };
}

test('filterSiteProxyCandidates excludes self, descendants, PHP/ASP, unavailable, and max-depth chains', () => {
  const hop1 = makeSite({ id: 'hop-1', name: 'Hop 1', runtime: 'java' });
  const hop2 = makeSite({ id: 'hop-2', name: 'Hop 2', runtime: 'nodejs', proxy_site_id: 'hop-1' });
  const hop3 = makeSite({ id: 'hop-3', name: 'Hop 3', runtime: 'dotnet', proxy_site_id: 'hop-2' });
  const hop4 = makeSite({ id: 'hop-4', name: 'Hop 4', runtime: 'java', proxy_site_id: 'hop-3' });
  const phpSite = makeSite({ id: 'php-1', name: 'PHP Target', runtime: 'php' });
  const aspSite = makeSite({ id: 'asp-1', name: 'ASP Target', runtime: 'asp' });
  const archivedSite = makeSite({
    id: 'arch-1',
    name: 'Archived Hop',
    runtime: 'java',
    archived_at: '2026-01-02T00:00:00Z',
  });
  const unboundSite = makeSite({
    id: 'unbound-1',
    name: 'Unbound Hop',
    runtime: 'java',
    credential_bound: false,
  });

  const allSites = [hop1, hop2, hop3, hop4, phpSite, aspSite, archivedSite, unboundSite];

  // Editing hop2: excludes self (hop2), descendants (hop3, hop4 -> cycle), PHP/ASP, archived, unbound.
  const forHop2 = filterSiteProxyCandidates({
    currentSiteId: 'hop-2',
    allSites,
    maxHopDepth: 4,
  });
  assert.deepEqual(
    forHop2.eligible.map((s) => s.id),
    ['hop-1']
  );
  const reasons = Object.fromEntries(forHop2.excluded.map((e) => [e.site.id, e.reason]));
  assert.equal(reasons['hop-2'], 'self');
  assert.equal(reasons['hop-3'], 'cycle');
  assert.equal(reasons['hop-4'], 'cycle');
  assert.equal(reasons['php-1'], 'unsupported_runtime');
  assert.equal(reasons['asp-1'], 'unsupported_runtime');
  assert.equal(reasons['arch-1'], 'unavailable');
  assert.equal(reasons['unbound-1'], 'unavailable');

  // Creating a new site with maxHopDepth=3 excludes hop4 (4 hops > 3).
  const forNew = filterSiteProxyCandidates({
    currentSiteId: null,
    allSites,
    maxHopDepth: 3,
  });
  assert.deepEqual(
    forNew.eligible.map((s) => s.id),
    ['hop-1', 'hop-2', 'hop-3']
  );
  assert.equal(forNew.excluded.find((e) => e.site.id === 'hop-4')?.reason, 'max_depth');
});

test('computeSiteProxyChain resolves ordered hops and detects cycles', () => {
  const a = makeSite({ id: 'a', name: 'A', proxy_site_id: 'b' });
  const b = makeSite({ id: 'b', name: 'B', proxy_site_id: 'a' });
  const res = computeSiteProxyChain('a', [a, b], { maxHopDepth: 4 });
  assert.equal(res.hasCycle, true);
  assert.deepEqual(
    res.hops.map((h) => h.id),
    ['a', 'b']
  );
});

test('resolveSiteProxyMode derives direct, external_proxy, and site_proxy deterministically', () => {
  assert.equal(resolveSiteProxyMode(null), 'direct');
  assert.equal(resolveSiteProxyMode({}), 'direct');
  assert.equal(resolveSiteProxyMode({ proxy_url: 'http://127.0.0.1:8080' }), 'external_proxy');
  assert.equal(resolveSiteProxyMode({ proxy_site_id: 'hop-1' }), 'site_proxy');
  assert.equal(resolveSiteProxyMode({ proxy_mode: 'direct', proxy_url: '' }), 'direct');
});

test('DotNet target version matrix enforces aspnet-core vs iis rules', () => {
  const core = getDotNetTargetVersionConfig('aspnet-core');
  assert.equal(core.defaultVersion, 'net8');
  assert.deepEqual(core.allowed, ['net8', 'net35']);
  assert.deepEqual(core.disabled, ['net45']);
  assert.equal(normalizeDotNetTargetVersion('aspnet-core', 'net45'), 'net8');
  assert.equal(normalizeDotNetTargetVersion('aspnet-core', 'net35'), 'net35');

  for (const prof of ['iis-ashx', 'iis-aspx', 'iis-asmx']) {
    const iis = getDotNetTargetVersionConfig(prof);
    assert.equal(iis.defaultVersion, 'net35');
    assert.deepEqual(iis.allowed, ['net35', 'net45']);
    assert.deepEqual(iis.disabled, ['net8']);
    assert.equal(normalizeDotNetTargetVersion(prof, 'net8'), 'net35');
    assert.equal(normalizeDotNetTargetVersion(prof, 'net45'), 'net45');
  }
});

test('isValidLoopbackListenHost accepts only literal 127.0.0.1 and ::1', () => {
  assert.equal(isValidLoopbackListenHost('127.0.0.1'), true);
  assert.equal(isValidLoopbackListenHost('::1'), true);
  assert.equal(isValidLoopbackListenHost('localhost'), false);
  assert.equal(isValidLoopbackListenHost('0.0.0.0'), false);
  assert.equal(isValidLoopbackListenHost('::'), false);
  assert.equal(isValidLoopbackListenHost('192.168.1.5'), false);
  assert.equal(formatListenAddress('127.0.0.1', 1080), '127.0.0.1:1080');
  assert.equal(formatListenAddress('::1', 1080), '[::1]:1080');
});

test('parseAllowedListenHostsInput, isValidTunnelListenHost, and credential validation enforce bridge IP rules', () => {
  assert.equal(canonicalizeTunnelBridgeIp('172.17.0.1'), '172.17.0.1');
  assert.equal(canonicalizeTunnelBridgeIp('FD00:0000::1'), 'fd00::1');
  assert.equal(canonicalizeTunnelBridgeIp('0.0.0.0'), null);
  assert.equal(canonicalizeTunnelBridgeIp('255.255.255.255'), null);
  assert.equal(canonicalizeTunnelBridgeIp('224.0.0.1'), null);
  assert.equal(canonicalizeTunnelBridgeIp('::'), null);
  assert.equal(canonicalizeTunnelBridgeIp('ff02::1'), null);
  assert.equal(canonicalizeTunnelBridgeIp('fe80::1%en0'), null);
  assert.equal(canonicalizeTunnelBridgeIp('::ffff:172.17.0.1'), null);
  assert.equal(canonicalizeTunnelBridgeIp('host.docker.internal'), null);
  assert.equal(canonicalizeTunnelBridgeIp('172.17.0.0/16'), null);

  assert.deepEqual(parseAllowedListenHostsInput(' 172.17.0.1, 127.0.0.1, FD00::1, 172.17.0.1 '), {
    valid: true,
    hosts: ['172.17.0.1', 'fd00::1'],
  });
  assert.deepEqual(parseAllowedListenHostsInput('172.17.0.1, host.docker.internal'), {
    valid: false,
    hosts: [],
    invalidEntry: 'host.docker.internal',
  });

  assert.equal(isValidTunnelListenHost('127.0.0.1', []), true);
  assert.equal(isValidTunnelListenHost('::1', []), true);
  assert.equal(isValidTunnelListenHost('172.17.0.1', []), false);
  assert.equal(isValidTunnelListenHost('172.17.0.1', ['172.17.0.1']), true);
  assert.equal(isValidTunnelListenHost('FD00::1', ['fd00::1']), true);
  assert.equal(isValidTunnelListenHost('0.0.0.0', ['172.17.0.1']), false);

  assert.equal(validateTunnelProxyCredentialsDraft('', ''), true);
  assert.equal(validateTunnelProxyCredentialsDraft('noone_user', 'secret123'), true);
  assert.equal(validateTunnelProxyCredentialsDraft('noone_user', ''), false);
  assert.equal(validateTunnelProxyCredentialsDraft('', 'secret123'), false);
  assert.equal(validateTunnelProxyCredentialsDraft('bad:user', 'secret123'), false);
});

test('extractHopUpgradeConflict and extractSiteInUseConflict parse 409 details', () => {
  const hop1 = makeSite({ id: 'site-hop-1', name: 'DMZ Gateway' });
  const hopErr = new ApiError('tunnel_hop_upgrade_required', 'Hop needs staging', 409, {
    details: {
      upgrade_required_site_ids: ['site-hop-1'],
    },
  });
  const parsedHop = extractHopUpgradeConflict(hopErr, [hop1]);
  assert.deepEqual(parsedHop, {
    siteIds: ['site-hop-1'],
    siteNames: ['DMZ Gateway'],
    message: 'Hop needs staging',
  });

  const inUseErr = new ApiError('site_in_use_as_proxy', 'Referenced by downstream', 409, {
    details: {
      referencing_sites: [{ id: 's2', name: 'Internal App' }],
      referencing_proxies: [{ id: 'p1', name: 'Local SOCKS5' }],
    },
  });
  const parsedInUse = extractSiteInUseConflict(inUseErr);
  assert.deepEqual(parsedInUse, {
    referencingSites: [{ id: 's2', name: 'Internal App' }],
    referencingProxies: [{ id: 'p1', name: 'Local SOCKS5' }],
    message: 'Referenced by downstream',
  });

  assert.equal(formatCipherSuiteLabel(1), 'AES-128-GCM');
  assert.equal(formatCipherSuiteLabel(2), 'AES-128-CTR-HMAC');
  assert.equal(formatCipherSuiteLabel(3), 'ChaCha20-Poly1305');
  assert.equal(formatCipherSuiteLabel(4), 'ChaCha20-HMAC');
});

test('msToSecondsDraft, secondsToMs, and validateIntegerRange handle seconds conversion and strict bounds', () => {
  assert.equal(msToSecondsDraft(15000), '15');
  assert.equal(msToSecondsDraft(300000), '300');
  assert.equal(msToSecondsDraft(30000), '30');
  assert.equal(msToSecondsDraft(Number.NaN), '');

  assert.equal(secondsToMs(15), 15000);
  assert.equal(secondsToMs(300), 300000);
  assert.equal(secondsToMs(30), 30000);

  assert.deepEqual(validateIntegerRange('15', 1, 120), { valid: true, value: 15 });
  assert.deepEqual(validateIntegerRange('1', 1, 120), { valid: true, value: 1 });
  assert.deepEqual(validateIntegerRange('120', 1, 120), { valid: true, value: 120 });
  assert.deepEqual(validateIntegerRange(' 42 ', 1, 120), { valid: true, value: 42 });

  assert.deepEqual(validateIntegerRange('0', 1, 120), { valid: false, value: null });
  assert.deepEqual(validateIntegerRange('121', 1, 120), { valid: false, value: null });
  assert.deepEqual(validateIntegerRange('-5', 1, 120), { valid: false, value: null });
  assert.deepEqual(validateIntegerRange('15.5', 1, 120), { valid: false, value: null });
  assert.deepEqual(validateIntegerRange('', 1, 120), { valid: false, value: null });
  assert.deepEqual(validateIntegerRange('abc', 1, 120), { valid: false, value: null });
});
