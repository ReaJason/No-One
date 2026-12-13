import assert from 'node:assert/strict';
import test from 'node:test';

import { flattenRuntimeProperties, type SysInfoSnapshotData } from './formatters.ts';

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
