import assert from 'node:assert/strict';
import test from 'node:test';

import {
  formatPermissionOctal,
  localInputToUnixSeconds,
  parsePermissionOctal,
  togglePermissionBit,
  unixSecondsToLocalInput,
} from './fileAttributes.ts';

test('formats and parses octal permission bits', () => {
  assert.equal(formatPermissionOctal(0o644), '0644');
  assert.equal(formatPermissionOctal(0o755), '0755');
  assert.equal(formatPermissionOctal(0o4755), '4755');
  assert.equal(parsePermissionOctal('0755'), 0o755);
  assert.equal(parsePermissionOctal('644'), 0o644);
  assert.equal(parsePermissionOctal('999'), null);
  assert.equal(parsePermissionOctal(''), null);
  assert.equal(parsePermissionOctal('10000'), null);
});

test('toggles individual rwx bits', () => {
  assert.equal(togglePermissionBit(0o644, 0o100, true), 0o744);
  assert.equal(togglePermissionBit(0o755, 0o002, true), 0o757);
  assert.equal(togglePermissionBit(0o777, 0o400, false), 0o377);
});

test('round-trips unix seconds through the local datetime input format', () => {
  const input = '2024-03-05T06:07:08';
  const unix = localInputToUnixSeconds(input);
  assert.notEqual(unix, null);
  assert.equal(unixSecondsToLocalInput(unix as number), input);
  assert.equal(localInputToUnixSeconds(''), null);
  assert.equal(unixSecondsToLocalInput(0), '');
});
