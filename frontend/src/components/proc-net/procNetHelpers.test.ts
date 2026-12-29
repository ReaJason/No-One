import assert from 'node:assert/strict';
import test from 'node:test';

import { extractSiteEndpointPort } from './procNetHelpers.ts';

test('extractSiteEndpointPort uses explicit Dubbo ports without applying an HTTP default', () => {
  assert.equal(extractSiteEndpointPort('dubbo://127.0.0.1:20880'), 20880);
  assert.equal(extractSiteEndpointPort('dubbo://127.0.0.1'), null);
  assert.equal(extractSiteEndpointPort('http://127.0.0.1'), 80);
  assert.equal(extractSiteEndpointPort('https://127.0.0.1'), 443);
});
