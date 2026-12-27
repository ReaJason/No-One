import assert from 'node:assert/strict';
import test from 'node:test';

import {
  buildHttpUrlForPort,
  computeEffectivePortSelection,
  deriveActivePresetId,
  estimateWorstCaseScanMs,
  formatHostPort,
  parsePortsExprPreview,
  validateScanTarget,
} from './portScanPresets.ts';

test('parsePortsExprPreview parses ports, ranges, deduplicates and sorts', () => {
  const res = parsePortsExprPreview('443, 80, 8000-8002, 80');
  assert.equal(res.errorKey, null);
  assert.deepEqual(res.ports, [80, 443, 8000, 8001, 8002]);
});

test('parsePortsExprPreview rejects invalid tokens and out-of-range values', () => {
  assert.equal(parsePortsExprPreview('0').errorKey, 'invalid_token');
  assert.equal(parsePortsExprPreview('70000').errorKey, 'invalid_token');
  assert.equal(parsePortsExprPreview('9000-8000').errorKey, 'invalid_token');
  assert.equal(parsePortsExprPreview('abc').errorKey, 'invalid_token');
  assert.equal(parsePortsExprPreview('1-2000').errorKey, 'too_many');
});

test('validateScanTarget rejects empty and malformed targets while accepting IPv4, IPv6 and hostnames', () => {
  assert.equal(validateScanTarget(''), 'empty');
  assert.equal(validateScanTarget('   '), 'empty');
  assert.equal(validateScanTarget('http://127.0.0.1'), 'invalid');
  assert.equal(validateScanTarget('999.0.0.1'), 'invalid');
  assert.equal(validateScanTarget('10.0.0.1/24'), 'invalid');
  assert.equal(validateScanTarget('127.0.0.1'), null);
  assert.equal(validateScanTarget('::1'), null);
  assert.equal(validateScanTarget('[::1]'), null);
  assert.equal(validateScanTarget('db-internal-01.local'), null);
});

test('computeEffectivePortSelection deduplicates common and custom ports', () => {
  const custom = parsePortsExprPreview('22, 8080, 9090');
  const merged = computeEffectivePortSelection([22, 445, 6379], true, custom);
  assert.deepEqual(merged, { count: 5, exceedsLimit: false });
  const customOnly = computeEffectivePortSelection([22, 445, 6379], false, custom);
  assert.deepEqual(customOnly, { count: 3, exceedsLimit: false });
});

test('deriveActivePresetId tracks state accurately and clears on edits', () => {
  const presets = [
    {
      id: 'database',
      name: 'Database & Cache',
      description: '',
      risk_level: 'high' as const,
      ports: [3306, 6379],
      builtin: true,
      sort_order: 1,
    },
  ];
  assert.equal(
    deriveActivePresetId({
      includeCommon: true,
      portsExpr: '',
      customParsed: parsePortsExprPreview(''),
      criticalPorts: [445, 6379],
      presets,
    }),
    '__all__'
  );
  assert.equal(
    deriveActivePresetId({
      includeCommon: false,
      portsExpr: '6379, 3306',
      customParsed: parsePortsExprPreview('6379, 3306'),
      criticalPorts: [445, 6379],
      presets,
    }),
    'database'
  );
  assert.equal(
    deriveActivePresetId({
      includeCommon: false,
      portsExpr: '80, 443',
      customParsed: parsePortsExprPreview('80, 443'),
      criticalPorts: [445, 6379],
      presets,
    }),
    null
  );
});

test('estimateWorstCaseScanMs and URL/host formatters handle IPv4 and IPv6', () => {
  assert.equal(estimateWorstCaseScanMs(200, 1500, 16), 19500);
  assert.equal(formatHostPort('10.0.0.5', 6379), '10.0.0.5:6379');
  assert.equal(formatHostPort('::1', 6379), '[::1]:6379');
  assert.equal(buildHttpUrlForPort('10.0.0.5', 8080), 'http://10.0.0.5:8080/');
  assert.equal(buildHttpUrlForPort('10.0.0.5', 443), 'https://10.0.0.5/');
  assert.equal(buildHttpUrlForPort('::1', 8443), 'https://[::1]:8443/');
});
