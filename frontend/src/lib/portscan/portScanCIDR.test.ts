import assert from 'node:assert/strict';
import test from 'node:test';

import {
  computeCIDRProgressPercent,
  isPortScanCIDRStatusActive,
  parseCIDRPreview,
  parseUnifiedScanTarget,
  summarizePortScanCIDRReport,
  summarizePortScanCIDRTask,
} from './portScanCIDR.ts';
import type { PortScanCIDRReport, PortScanCIDRTask } from '../../types.ts';

test('parseCIDRPreview expands IPv4 subnets excluding network and broadcast', () => {
  const res = parseCIDRPreview('192.0.2.10/30');
  assert.equal(res.ok, true);
  if (res.ok) {
    assert.equal(res.family, 'ipv4');
    assert.equal(res.network, '192.0.2.8/30');
    assert.equal(res.hostCount, 2);
    assert.deepEqual(res.hosts, ['192.0.2.9', '192.0.2.10']);
  }
});

test('parseCIDRPreview keeps /31 and /32 hosts and rejects oversized subnets', () => {
  const slash31 = parseCIDRPreview('203.0.113.5/31');
  assert.equal(slash31.ok, true);
  if (slash31.ok) {
    assert.equal(slash31.network, '203.0.113.4/31');
    assert.deepEqual(slash31.hosts, ['203.0.113.4', '203.0.113.5']);
  }
  const slash32 = parseCIDRPreview('203.0.113.5/32');
  assert.equal(slash32.ok, true);
  if (slash32.ok) {
    assert.deepEqual(slash32.hosts, ['203.0.113.5']);
  }
  const max = parseCIDRPreview('198.51.100.0/24');
  assert.equal(max.ok, true);
  if (max.ok) assert.equal(max.hostCount, 254);
  const tooLarge = parseCIDRPreview('198.51.100.0/23');
  assert.deepEqual(tooLarge, { ok: false, errorCode: 'cidr_too_large' });
});

test('parseCIDRPreview validates IPv4 CIDR syntax and empty input', () => {
  assert.deepEqual(parseCIDRPreview(''), { ok: false, errorCode: 'empty' });
  assert.deepEqual(parseCIDRPreview('127.0.0.1'), { ok: false, errorCode: 'invalid_cidr' });
  assert.deepEqual(parseCIDRPreview('999.1.1.0/24'), { ok: false, errorCode: 'invalid_cidr' });
  assert.deepEqual(parseCIDRPreview('10.0.0.0/33'), { ok: false, errorCode: 'invalid_cidr' });
  assert.deepEqual(parseCIDRPreview('10.0.0.0/-1'), { ok: false, errorCode: 'invalid_cidr' });
  assert.deepEqual(parseCIDRPreview('10.0.0.0/24/8'), { ok: false, errorCode: 'invalid_cidr' });
  assert.deepEqual(parseCIDRPreview('01.2.3.4/24'), { ok: false, errorCode: 'invalid_cidr' });
});

test('parseCIDRPreview expands canonical IPv6 prefixes and enforces host limit', () => {
  const small = parseCIDRPreview('2001:db8::10/126');
  assert.equal(small.ok, true);
  if (small.ok) {
    assert.equal(small.family, 'ipv6');
    assert.equal(small.network, '2001:db8::10/126');
    assert.equal(small.hostCount, 4);
    assert.deepEqual(small.hosts, ['2001:db8::10', '2001:db8::11', '2001:db8::12', '2001:db8::13']);
  }
  const max = parseCIDRPreview('2001:db8::/120');
  assert.equal(max.ok, true);
  if (max.ok) {
    assert.equal(max.hostCount, 256);
    assert.equal(max.network, '2001:db8::/120');
    assert.equal(max.hosts[255], '2001:db8::ff');
  }
  assert.deepEqual(parseCIDRPreview('2001:db8::/119'), {
    ok: false,
    errorCode: 'cidr_too_large',
  });
  assert.deepEqual(parseCIDRPreview('2001:db8:::1/120'), {
    ok: false,
    errorCode: 'invalid_cidr',
  });
  assert.deepEqual(parseCIDRPreview('2001:db8::/129'), {
    ok: false,
    errorCode: 'invalid_cidr',
  });
});

test('parseCIDRPreview handles full IPv6 and embedded IPv4 notation', () => {
  const full = parseCIDRPreview('2001:0db8:0000:0000:0000:0000:0000:0000/128');
  assert.equal(full.ok, true);
  if (full.ok) {
    assert.equal(full.network, '2001:db8::/128');
    assert.deepEqual(full.hosts, ['2001:db8::']);
  }
  const embedded = parseCIDRPreview('2001:db8::192.0.2.4/126');
  assert.equal(embedded.ok, true);
  if (embedded.ok) {
    assert.equal(embedded.network, '2001:db8::c000:204/126');
    assert.deepEqual(embedded.hosts, [
      '2001:db8::c000:204',
      '2001:db8::c000:205',
      '2001:db8::c000:206',
      '2001:db8::c000:207',
    ]);
  }
});

test('parseUnifiedScanTarget classifies single hosts, CIDR ranges and invalid inputs', () => {
  assert.deepEqual(parseUnifiedScanTarget(''), { kind: 'empty', ok: false, errorCode: 'empty' });
  assert.deepEqual(parseUnifiedScanTarget('   '), { kind: 'empty', ok: false, errorCode: 'empty' });

  assert.deepEqual(parseUnifiedScanTarget(' 127.0.0.1 '), {
    kind: 'single',
    ok: true,
    target: '127.0.0.1',
  });
  assert.deepEqual(parseUnifiedScanTarget('::1'), { kind: 'single', ok: true, target: '::1' });
  assert.deepEqual(parseUnifiedScanTarget('[::1]'), { kind: 'single', ok: true, target: '[::1]' });
  assert.deepEqual(parseUnifiedScanTarget('fe80::1%eth0'), {
    kind: 'single',
    ok: true,
    target: 'fe80::1%eth0',
  });
  assert.deepEqual(parseUnifiedScanTarget('db-internal-01.local'), {
    kind: 'single',
    ok: true,
    target: 'db-internal-01.local',
  });

  assert.deepEqual(parseUnifiedScanTarget('http://127.0.0.1'), {
    kind: 'single',
    ok: false,
    errorCode: 'invalid_target',
  });
  assert.deepEqual(parseUnifiedScanTarget('https://10.0.0.1/path'), {
    kind: 'single',
    ok: false,
    errorCode: 'invalid_target',
  });
  assert.deepEqual(parseUnifiedScanTarget('10.0.0.1?q=1'), {
    kind: 'single',
    ok: false,
    errorCode: 'invalid_target',
  });
  assert.deepEqual(parseUnifiedScanTarget('999.0.0.1'), {
    kind: 'single',
    ok: false,
    errorCode: 'invalid_target',
  });
  assert.deepEqual(parseUnifiedScanTarget('host name'), {
    kind: 'single',
    ok: false,
    errorCode: 'invalid_target',
  });

  const v4Cidr = parseUnifiedScanTarget('192.168.1.10/30');
  assert.equal(v4Cidr.kind, 'cidr');
  assert.equal(v4Cidr.ok, true);
  if (v4Cidr.kind === 'cidr' && v4Cidr.ok) {
    assert.equal(v4Cidr.cidr.network, '192.168.1.8/30');
    assert.deepEqual(v4Cidr.cidr.hosts, ['192.168.1.9', '192.168.1.10']);
  }

  const slash32 = parseUnifiedScanTarget('127.0.0.1/32');
  assert.equal(slash32.kind, 'cidr');
  assert.equal(slash32.ok, true);
  if (slash32.kind === 'cidr' && slash32.ok) {
    assert.equal(slash32.cidr.hostCount, 1);
    assert.deepEqual(slash32.cidr.hosts, ['127.0.0.1']);
  }

  const v6Cidr = parseUnifiedScanTarget('2001:db8::/126');
  assert.equal(v6Cidr.kind, 'cidr');
  assert.equal(v6Cidr.ok, true);
  if (v6Cidr.kind === 'cidr' && v6Cidr.ok) {
    assert.equal(v6Cidr.cidr.family, 'ipv6');
    assert.equal(v6Cidr.cidr.hostCount, 4);
  }

  assert.deepEqual(parseUnifiedScanTarget('192.168.1.0/'), {
    kind: 'cidr',
    ok: false,
    errorCode: 'invalid_cidr',
  });
  assert.deepEqual(parseUnifiedScanTarget('192.168.1.0/33'), {
    kind: 'cidr',
    ok: false,
    errorCode: 'invalid_cidr',
  });
  assert.deepEqual(parseUnifiedScanTarget('foo/24'), {
    kind: 'cidr',
    ok: false,
    errorCode: 'invalid_cidr',
  });
  assert.deepEqual(parseUnifiedScanTarget('10.0.0.0/24/8'), {
    kind: 'cidr',
    ok: false,
    errorCode: 'invalid_cidr',
  });
  assert.deepEqual(parseUnifiedScanTarget('192.168.1.0/23'), {
    kind: 'cidr',
    ok: false,
    errorCode: 'cidr_too_large',
  });
  assert.deepEqual(parseUnifiedScanTarget('2001:db8::/119'), {
    kind: 'cidr',
    ok: false,
    errorCode: 'cidr_too_large',
  });
});

function cidrTask(overrides: Partial<PortScanCIDRTask> = {}): PortScanCIDRTask {
  return {
    id: 'pscidr-task-1',
    site_id: 'site-1',
    created_at: '2026-12-21T00:00:00.000Z',
    updated_at: '2026-12-21T00:00:02.000Z',
    status: 'running',
    cidr: '127.0.0.1/32',
    network: '127.0.0.1/32',
    host_count: 4,
    completed_hosts: 2,
    total_ports: 3,
    checked_ports: 6,
    open_host_count: 1,
    open_port_count: 2,
    request: {
      cidr: '127.0.0.1/32',
      grab_banners: false,
      fingerprint: false,
      udp_probe_ports: [],
    },
    results: [],
    ...overrides,
  };
}

test('computeCIDRProgressPercent clamps and rounds host progress', () => {
  assert.equal(computeCIDRProgressPercent(0, 10), 0);
  assert.equal(computeCIDRProgressPercent(1, 3), 33);
  assert.equal(computeCIDRProgressPercent(2, 3), 67);
  assert.equal(computeCIDRProgressPercent(3, 3), 100);
  assert.equal(computeCIDRProgressPercent(-2, 10), 0);
  assert.equal(computeCIDRProgressPercent(12, 10), 100);
  assert.equal(computeCIDRProgressPercent(1, 0), 0);
  assert.equal(computeCIDRProgressPercent(1, -5), 0);
  assert.equal(computeCIDRProgressPercent(Number.NaN, 10), 0);
  assert.equal(computeCIDRProgressPercent(5, Number.POSITIVE_INFINITY), 0);
  assert.equal(computeCIDRProgressPercent(5, 10), 50);
});

test('isPortScanCIDRStatusActive recognizes queued and running statuses', () => {
  assert.equal(isPortScanCIDRStatusActive('queued'), true);
  assert.equal(isPortScanCIDRStatusActive('running'), true);
  assert.equal(isPortScanCIDRStatusActive('completed'), false);
  assert.equal(isPortScanCIDRStatusActive('failed'), false);
  assert.equal(isPortScanCIDRStatusActive('cancelled'), false);
  assert.equal(isPortScanCIDRStatusActive('interrupted'), false);
});

test('summarizePortScanCIDRTask aggregates host counts, enhancement and timing', () => {
  const task = cidrTask({
    status: 'completed',
    finished_at: '2026-12-21T00:00:05.500Z',
    updated_at: '2026-12-21T00:00:04.000Z',
    request: {
      cidr: '127.0.0.1/32',
      grab_banners: true,
      fingerprint: false,
      udp_probe_ports: [],
    },
    results: [
      {
        host: '127.0.0.1',
        status: 'ok',
        open_count: 2,
        checked_count: 3,
        duration_ms: 20,
        enhanced: true,
        banner_count: 2,
        fingerprint_count: 1,
        udp_probe_count: 1,
        udp_responded_count: 1,
      },
      {
        host: '127.0.0.2',
        status: 'error',
        open_count: 0,
        checked_count: 3,
        duration_ms: 5,
        banner_count: 1,
      },
    ],
  });
  const summary = summarizePortScanCIDRTask(task);
  assert.equal(summary.cidr, '127.0.0.1/32');
  assert.equal(summary.network, '127.0.0.1/32');
  assert.equal(summary.hostCount, 4);
  assert.equal(summary.completedHosts, 2);
  assert.equal(summary.failedHosts, 1);
  assert.equal(summary.openHostCount, 1);
  assert.equal(summary.openPortCount, 2);
  assert.equal(summary.checkedPorts, 6);
  assert.equal(summary.totalPorts, 3);
  assert.equal(summary.durationMs, 5500);
  assert.equal(summary.enhanced, true);
  assert.equal(summary.bannerCount, 3);
  assert.equal(summary.fingerprintCount, 1);
  assert.equal(summary.udpProbeCount, 1);
  assert.equal(summary.udpRespondedCount, 1);
  assert.equal(summary.status, 'completed');
  assert.equal(summary.taskId, 'pscidr-task-1');
});

test('summarizePortScanCIDRTask derives enhancement from results and request fallbacks', () => {
  const resultDerived = summarizePortScanCIDRTask(
    cidrTask({
      request: { cidr: '127.0.0.1/32' },
      results: [
        {
          host: '127.0.0.1',
          status: 'ok',
          open_count: 0,
          checked_count: 1,
          duration_ms: 1,
          udp_probe_count: 1,
        },
      ],
    })
  );
  assert.equal(resultDerived.enhanced, true);
  assert.equal(resultDerived.udpProbeCount, 1);

  const requestDerived = summarizePortScanCIDRTask(
    cidrTask({
      request: {
        cidr: '127.0.0.1/32',
        grab_banners: false,
        fingerprint: false,
        udp_probe_ports: [5353],
      },
      results: [],
    })
  );
  assert.equal(requestDerived.enhanced, true);

  const basic = summarizePortScanCIDRTask(
    cidrTask({
      network: '  ',
      updated_at: '2026-12-21T00:00:03.000Z',
      request: undefined,
      results: [],
    })
  );
  assert.equal(basic.network, '127.0.0.1/32');
  assert.equal(basic.enhanced, false);
  assert.equal(basic.durationMs, 3000);
});

test('summarizePortScanCIDRTask handles failed tasks without results and invalid timestamps', () => {
  const failed = summarizePortScanCIDRTask(
    cidrTask({
      status: 'failed',
      host_count: 7,
      completed_hosts: 0,
      results: [],
      error_message: 'all hosts failed',
      created_at: 'not-a-date',
      updated_at: 'also-not-a-date',
      finished_at: undefined,
    })
  );
  assert.equal(failed.failedHosts, 7);
  assert.equal(failed.durationMs, 0);
  assert.equal(failed.errorMessage, 'all hosts failed');
  assert.equal(failed.status, 'failed');

  const clamped = summarizePortScanCIDRTask(
    cidrTask({
      created_at: '2026-12-21T00:00:10.000Z',
      updated_at: '2026-12-21T00:00:09.000Z',
      finished_at: undefined,
    })
  );
  assert.equal(clamped.durationMs, 0);
});

test('summarizePortScanCIDRReport preserves report metrics and derives enhancement', () => {
  const base: PortScanCIDRReport = {
    task_id: 'pscidr-report-1',
    cidr: '10.0.0.0/30',
    network: '  ',
    host_count: 2,
    completed_hosts: 2,
    failed_hosts: 1,
    open_host_count: 1,
    open_port_count: 3,
    checked_ports: 8,
    duration_ms: 1234,
    enhanced: false,
    banner_count: 0,
    fingerprint_count: 2,
    udp_probe_count: 0,
    udp_responded_count: 0,
    results: [],
  };
  const summary = summarizePortScanCIDRReport(base);
  assert.equal(summary.cidr, '10.0.0.0/30');
  assert.equal(summary.network, '10.0.0.0/30');
  assert.equal(summary.hostCount, 2);
  assert.equal(summary.completedHosts, 2);
  assert.equal(summary.failedHosts, 1);
  assert.equal(summary.openHostCount, 1);
  assert.equal(summary.openPortCount, 3);
  assert.equal(summary.checkedPorts, 8);
  assert.equal(summary.totalPorts, undefined);
  assert.equal(summary.durationMs, 1234);
  assert.equal(summary.enhanced, true);
  assert.equal(summary.fingerprintCount, 2);
  assert.equal(summary.taskId, 'pscidr-report-1');
  assert.equal(summary.status, undefined);

  const explicit = summarizePortScanCIDRReport({
    ...base,
    network: '10.0.0.0/30',
    enhanced: true,
    banner_count: 1,
    fingerprint_count: 0,
    udp_probe_count: 0,
  });
  assert.equal(explicit.enhanced, true);
  assert.equal(explicit.network, '10.0.0.0/30');
  assert.equal(explicit.bannerCount, 1);

  const plain = summarizePortScanCIDRReport({
    ...base,
    enhanced: false,
    fingerprint_count: 0,
  });
  assert.equal(plain.enhanced, false);
});
