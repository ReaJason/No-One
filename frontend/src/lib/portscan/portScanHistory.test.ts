import assert from 'node:assert/strict';
import test from 'node:test';

import {
  buildPortScanHistoryQuery,
  historyCriticalCount,
  historyTargetLabel,
  isEnhancedScanResponse,
  isPortScanCIDRReport,
  isPortScanResponse,
  parseContentDispositionFilename,
} from './portScanHistory.ts';
import type { PortScanCIDRReport, PortScanHistoryEntry, PortScanResponse } from '../../types.ts';

const scanResponse: PortScanResponse = {
  ip: '127.0.0.1',
  open_ports: [],
  findings: [],
  summary: {
    total_requested: 1,
    checked_count: 1,
    open_count: 0,
    critical_count: 0,
    high_count: 0,
    medium_count: 0,
    info_count: 0,
  },
  backend: 'node',
  duration_ms: 1,
};

const cidrReport: PortScanCIDRReport = {
  task_id: 'pscidr-1',
  cidr: '127.0.0.0/30',
  network: '127.0.0.0/30',
  host_count: 2,
  completed_hosts: 2,
  failed_hosts: 0,
  open_host_count: 0,
  open_port_count: 0,
  checked_ports: 2,
  duration_ms: 10,
  enhanced: false,
  banner_count: 0,
  fingerprint_count: 0,
  udp_probe_count: 0,
  udp_responded_count: 0,
  results: [],
};

test('buildPortScanHistoryQuery serializes filters and skips empty or all values', () => {
  const qs = buildPortScanHistoryQuery({
    limit: 50,
    offset: 20,
    query: '  web  ',
    status: 'all',
    mode: 'cidr',
    task_id: ' pscidr-1 ',
    from: '2026-12-01',
    to: '2026-12-21T08:00:00Z',
  });
  assert.equal(
    qs,
    'limit=50&offset=20&q=web&mode=cidr&task_id=pscidr-1&from=2026-12-01&to=2026-12-21T08%3A00%3A00Z'
  );
  assert.equal(buildPortScanHistoryQuery(), '');
  assert.equal(buildPortScanHistoryQuery({ limit: 0, offset: -1, status: ' ', mode: 'ALL' }), '');
});

test('report detection distinguishes single scans and CIDR reports', () => {
  assert.equal(isPortScanCIDRReport(cidrReport), true);
  assert.equal(isPortScanCIDRReport(scanResponse), false);
  assert.equal(isPortScanCIDRReport(null), false);
  assert.equal(isPortScanResponse(scanResponse), true);
  assert.equal(isPortScanResponse(cidrReport), false);
});

test('history helpers resolve targets, critical counts and enhanced responses', () => {
  const baseEntry: PortScanHistoryEntry = {
    id: 'h1',
    site_id: 's1',
    created_at: '2026-12-21T00:00:00Z',
    target_ip: '127.0.0.1',
    include_common: true,
    open_count: 0,
    checked_count: 1,
    duration_ms: 1,
    response: {
      ...scanResponse,
      summary: { ...scanResponse.summary, critical_count: 2 },
    },
  };
  assert.equal(historyTargetLabel(baseEntry), '127.0.0.1');
  assert.equal(historyCriticalCount(baseEntry), 2);
  assert.equal(isEnhancedScanResponse(baseEntry.response as PortScanResponse), false);
  assert.equal(
    isEnhancedScanResponse({
      ...(baseEntry.response as PortScanResponse),
      enhanced: true,
    }),
    true
  );
  const cidrEntry: PortScanHistoryEntry = {
    ...baseEntry,
    target_cidr: '127.0.0.0/30',
    task_id: 'pscidr-1',
    response: cidrReport,
  };
  assert.equal(historyTargetLabel(cidrEntry), '127.0.0.0/30');
  assert.equal(historyCriticalCount(cidrEntry), 0);
});

test('parseContentDispositionFilename parses quoted and unquoted names', () => {
  assert.equal(
    parseContentDispositionFilename('attachment; filename="portscan-history-s1.json"', 'fallback'),
    'portscan-history-s1.json'
  );
  assert.equal(
    parseContentDispositionFilename('attachment; filename=report.csv', 'fallback'),
    'report.csv'
  );
  assert.equal(parseContentDispositionFilename('', 'fallback.json'), 'fallback.json');
});
