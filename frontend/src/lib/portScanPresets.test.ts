import assert from 'node:assert/strict';
import test from 'node:test';

import { parsePortsExprPreview } from './portScanPresets.ts';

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
