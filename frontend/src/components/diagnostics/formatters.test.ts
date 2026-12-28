import assert from 'node:assert/strict';
import test from 'node:test';

import {
  computeSnapshotDiff,
  extractTriageSignals,
  flattenRuntimeProperties,
  flattenSnapshotForDiff,
  formatDurationMs,
  formatMemoryModel,
  formatRelativeTime,
  formatTimestamp,
  getUsageThresholdLevel,
  reconcileCompareBaseRunId,
  type SysInfoSnapshotData,
} from './formatters.ts';

test('flattenRuntimeProperties merges Java system properties without overwriting summary fields', () => {
  const data: SysInfoSnapshotData = {
    runtime: {
      language: 'java',
      language_version: '1.8.0_342',
    },
    properties: {
      'user.dir': '/srv/app',
      'java.version': '1.8.0_342',
      'empty.flag': '',
      'runtime.language': 'custom-override-ignored',
    },
  };

  const out = flattenRuntimeProperties(data);
  assert.equal(out['runtime.language'], 'java');
  assert.equal(out['java.version'], '1.8.0_342');
  assert.equal(out['user.dir'], '/srv/app');
  assert.equal(out['empty.flag'], '');
});

test('flattenRuntimeProperties exposes Java server detection and versions', () => {
  const data: SysInfoSnapshotData = {
    runtime: {
      language: 'java',
      details: {
        jvm: {
          grpc_detected: true,
          grpc_version: '1.68.1',
          scg_detected: true,
          scg_version: '4.2.7',
          xxljob_detected: true,
          xxljob_version: '3.2.0',
          quartz_detected: true,
          quartz_version: '2.5.2',
        },
      },
    },
  };

  const out = flattenRuntimeProperties(data);
  assert.equal(out['jvm.grpc_detected'], 'true');
  assert.equal(out['jvm.grpc_version'], '1.68.1');
  assert.equal(out['jvm.scg_detected'], 'true');
  assert.equal(out['jvm.scg_version'], '4.2.7');
  assert.equal(out['jvm.xxljob_detected'], 'true');
  assert.equal(out['jvm.xxljob_version'], '3.2.0');
  assert.equal(out['jvm.quartz_detected'], 'true');
  assert.equal(out['jvm.quartz_version'], '2.5.2');
});

test('reconcileCompareBaseRunId prevents self-comparison when switching active snapshot', () => {
  const snaps = [{ run_id: 'run-2' }, { run_id: 'run-1' }];
  assert.equal(reconcileCompareBaseRunId(snaps, 'run-1', 'run-1'), 'run-2');
  assert.equal(reconcileCompareBaseRunId(snaps, 'run-2', 'run-1'), 'run-1');
  assert.equal(reconcileCompareBaseRunId(snaps, 'run-2', 'missing'), 'run-1');
  assert.equal(reconcileCompareBaseRunId([{ run_id: 'run-1' }], 'run-1', 'run-1'), '');
});

test('computeSnapshotDiff detects load, thread, JVM arg, mount, network, and capability drift and categorizes volatile vs config', () => {
  const base: SysInfoSnapshotData = {
    meta: { sample_id: 's1', probe_duration_ms: 100 },
    host: { load_avg: [1.1, 1.0, 0.9] },
    process: { thread_count: 96, is_privileged: false },
    runtime: { details: { jvm: { input_args: ['-Xmx1024m'] } } },
    capabilities: { exec_subprocess: true, websocket_upgrade: true },
    network: {
      proxy_detected: false,
      interfaces: [{ name: 'eth0', ips: ['10.0.0.1'], is_up: true }],
    },
    filesystem: {
      mounts: [{ path: '/', total_bytes: 1024, free_bytes: 512, writable: true }],
    },
    extensions: { disabled_functions: ['exec'] },
  };
  const curr: SysInfoSnapshotData = {
    meta: { sample_id: 's2', probe_duration_ms: 180 },
    host: { load_avg: [2.4, 1.8, 1.5] },
    process: { thread_count: 112, is_privileged: false },
    runtime: { details: { jvm: { input_args: ['-Xmx2048m'] } } },
    capabilities: { exec_subprocess: false, websocket_upgrade: true },
    network: {
      proxy_detected: true,
      interfaces: [
        { name: 'eth0', ips: ['10.0.0.1'], is_up: true },
        { name: 'eth1', ips: ['10.0.1.2'], is_up: true },
      ],
    },
    filesystem: {
      mounts: [
        { path: '/', total_bytes: 1024, free_bytes: 256, writable: false },
        { path: '/data', total_bytes: 2048, free_bytes: 1024, writable: true },
      ],
    },
    extensions: { disabled_functions: ['exec', 'system'] },
  };

  assert.equal(computeSnapshotDiff('run-1', 'run-1', base, curr).length, 0);

  const flat = flattenSnapshotForDiff(curr);
  assert.equal(flat['jvm.input_args'], '-Xmx2048m');
  assert.equal(flat['capabilities.exec_subprocess'], 'false');

  const diffs = computeSnapshotDiff('run-1', 'run-2', base, curr);
  const byKey = new Map(diffs.map((r) => [r.key, r]));

  assert.equal(byKey.has('meta.sample_id'), false);
  assert.equal(byKey.has('meta.probe_duration_ms'), false);
  assert.equal(byKey.get('host.load_avg')?.category, 'volatile');
  assert.equal(byKey.get('process.thread_count')?.category, 'volatile');
  assert.equal(byKey.get('jvm.input_args')?.category, 'config');
  assert.equal(byKey.get('capabilities.exec_subprocess')?.category, 'config');
  assert.equal(byKey.get('network.proxy_detected')?.category, 'config');
  assert.equal(byKey.get('network.iface.eth1')?.kind, 'added');
  assert.equal(byKey.get('fs.mount./data')?.kind, 'added');
  assert.equal(byKey.get('extensions.disabled_functions')?.category, 'config');
});

test('extractTriageSignals surfaces high-priority operational and security signals', () => {
  const data: SysInfoSnapshotData = {
    meta: { probe_warnings: ['cgroup v2 only'] },
    process: { is_privileged: true, user: 'root' },
    runtime: { details: { jvm: { deadlocked_thread_count: 2 } } },
    memory: { model: 'jvm-generational', heap_utilization_pct: 91.5 },
    filesystem: {
      mounts: [{ path: '/var/log', total_bytes: 1000, free_bytes: 200, writable: true }],
    },
    network: { proxy_detected: true, proxy_header_names: ['X-Forwarded-For'] },
    security_context: { sandbox_restrictions: ['seccomp-default'] },
  };

  const signals = extractTriageSignals(data);
  const kinds = signals.map((s) => s.kind);
  assert.deepEqual(kinds, [
    'privileged',
    'deadlock',
    'memory_pressure',
    'disk_pressure',
    'probe_warnings',
    'proxy',
    'sandbox_restrictions',
  ]);
  assert.equal(signals.find((s) => s.kind === 'memory_pressure')?.severity, 'danger');
  assert.equal(signals.find((s) => s.kind === 'disk_pressure')?.severity, 'warn');
});

test('formatters unify thresholds, timestamps, relative times, memory models, and durations', () => {
  const dict: Record<string, string> = {
    'diag.rel_just_now': 'just now',
    'diag.rel_mins_ago': '{count}m ago',
    'diag.rel_hours_ago': '{count}h ago',
    'diag.rel_days_ago': '{count}d ago',
    'diag.rel_months_ago': '{count}mo ago',
    'diag.rel_years_ago': '{count}y ago',
    'diag.mem_model_jvm_gen': 'Generational Heap',
  };
  const tr = (key: string, vars?: Record<string, string | number>) =>
    (dict[key] ?? key).replace(/\{(\w+)\}/g, (_, k) => String(vars?.[k] ?? ''));

  assert.equal(getUsageThresholdLevel(74.9), 'ok');
  assert.equal(getUsageThresholdLevel(75), 'warn');
  assert.equal(getUsageThresholdLevel(90), 'danger');
  assert.match(formatTimestamp('2026-04-17T09:42:18Z'), /^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}$/);
  assert.equal(
    formatRelativeTime('2026-04-17T09:30:00Z', tr, Date.parse('2026-04-17T09:42:00Z')),
    '12m ago'
  );
  assert.equal(formatMemoryModel('jvm-generational', tr), 'Generational Heap');
  assert.equal(formatDurationMs(18420), '18.42\u00A0s');
});
