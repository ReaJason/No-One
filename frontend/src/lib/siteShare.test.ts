import assert from 'node:assert/strict';
import test from 'node:test';

import { canShareSite, getShareSiteDisabledReasonKey } from './siteShareRules.ts';

test('canShareSite and getShareSiteDisabledReasonKey enforce endpoint presence and credential binding', () => {
  assert.equal(canShareSite({ endpoint: '', credential_bound: true }), false);
  assert.equal(
    getShareSiteDisabledReasonKey({ endpoint: '   ', credential_bound: true }),
    'share.disabled_missing_endpoint'
  );

  assert.equal(
    canShareSite({ endpoint: 'https://target.internal/entry.jsp', credential_bound: false }),
    false
  );
  assert.equal(
    getShareSiteDisabledReasonKey({
      endpoint: 'https://target.internal/entry.jsp',
      credential_bound: false,
    }),
    'share.disabled_unbound_credential'
  );

  assert.equal(
    canShareSite({ endpoint: 'https://target.internal/entry.jsp', credential_bound: true }),
    true
  );
  assert.equal(
    getShareSiteDisabledReasonKey({
      endpoint: 'https://target.internal/entry.jsp',
      credential_bound: true,
    }),
    undefined
  );
});
