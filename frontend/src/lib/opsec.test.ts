import test from 'node:test';
import assert from 'node:assert/strict';

import { opsecWarningOperationFromResponse } from './opsec.ts';

test('reads NO OPSEC operation from response headers', () => {
  const flagged = new Response('{}', {
    headers: { 'X-NoOne-OPSEC': 'no-opsec', 'X-NoOne-OPSEC-Operation': 'cmd.exec' },
  });
  assert.equal(opsecWarningOperationFromResponse(flagged), 'cmd.exec');
  const unflagged = new Response('{}');
  assert.equal(opsecWarningOperationFromResponse(unflagged), null);
  const missingOperation = new Response('{}', { headers: { 'X-NoOne-OPSEC': 'no-opsec' } });
  assert.equal(opsecWarningOperationFromResponse(missingOperation), 'unknown');
});
