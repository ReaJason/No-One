import assert from 'node:assert/strict';
import test from 'node:test';

import { formatNumBytes, splitJavaClassName } from './shared.ts';

test('formatNumBytes formats negative JVM memory limits as Unlimited / 无限制', () => {
  assert.equal(formatNumBytes(-1, '无限制'), '无限制');
  assert.equal(formatNumBytes(-1, 'Unlimited'), 'Unlimited');
  assert.equal(formatNumBytes(-1), 'Unlimited');
  assert.equal(formatNumBytes(0, '无限制').replace(/\u00a0/g, ' '), '0 B');
  assert.equal(formatNumBytes(1024, '无限制').replace(/\u00a0/g, ' '), '1.00 KiB');
  assert.equal(formatNumBytes(undefined, '无限制'), '-');
});

test('splitJavaClassName separates simple class name from package path', () => {
  assert.deepEqual(splitJavaClassName('org.apache.catalina.servlets.DefaultServlet'), {
    simpleName: 'DefaultServlet',
    packageName: 'org.apache.catalina.servlets',
  });
  assert.deepEqual(splitJavaClassName('TopLevelClass'), {
    simpleName: 'TopLevelClass',
    packageName: '',
  });
  assert.deepEqual(splitJavaClassName('  '), {
    simpleName: '-',
    packageName: '',
  });
});
