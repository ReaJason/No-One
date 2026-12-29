import assert from 'node:assert/strict';
import test from 'node:test';

import {
  extractSiteEndpointPort,
  isPlatformHelperProcess,
  sanitizePlatformHelperIdentification,
} from './procNetHelpers.ts';

test('extractSiteEndpointPort uses explicit Dubbo ports without applying an HTTP default', () => {
  assert.equal(extractSiteEndpointPort('dubbo://127.0.0.1:20880'), 20880);
  assert.equal(extractSiteEndpointPort('dubbo://127.0.0.1'), null);
  assert.equal(extractSiteEndpointPort('http://127.0.0.1'), 80);
  assert.equal(extractSiteEndpointPort('https://127.0.0.1'), 443);
});

test('isPlatformHelperProcess and sanitizePlatformHelperIdentification strip suspect_path for NoOne helpers only', () => {
  const helperProc = {
    name: 'rt-hlp-host_a1b2c3',
    command: '/tmp/rt-hlp-host_a1b2c3 --stdio',
  };
  assert.equal(isPlatformHelperProcess(helperProc), true);
  assert.equal(
    isPlatformHelperProcess({ name: 'jvm-spawn-helper', command: '/tmp/jvm-spawn-helper' }),
    true
  );
  assert.equal(isPlatformHelperProcess({ name: 'miner', command: '/tmp/miner --pool x' }), false);

  const sanitized = sanitizePlatformHelperIdentification(helperProc, {
    rawName: helperProc.name,
    normalizedName: helperProc.name,
    signature: null,
    matchType: null,
    cmdKeywords: [],
    heuristics: [{ code: 'suspect_path', severity: 'warn', target: '/tmp' }],
  });
  assert.deepEqual(sanitized.heuristics, []);

  const external = sanitizePlatformHelperIdentification(
    { name: 'miner', command: '/tmp/miner' },
    {
      rawName: 'miner',
      normalizedName: 'miner',
      signature: null,
      matchType: null,
      cmdKeywords: [],
      heuristics: [{ code: 'suspect_path', severity: 'warn', target: '/tmp' }],
    }
  );
  assert.equal(external.heuristics.length, 1);
  assert.equal(external.heuristics[0].code, 'suspect_path');
});
