import assert from 'node:assert/strict';
import { afterEach, describe, it } from 'node:test';

import {
  clearCreateSiteDraft,
  consumeCreateSiteDraft,
  peekCreateSiteDraft,
  stashCreateSiteDraft,
  type CreateSiteFormDraft,
} from './createSiteDraft.ts';

function makeSampleDraft(): CreateSiteFormDraft {
  return {
    name: 'Lab Node Target',
    groupId: 'grp-1',
    runtime: 'nodejs',
    endpoint: 'https://lab.example/noone',
    proxyMode: 'external_proxy',
    proxyUrl: 'http://127.0.0.1:8080',
    proxySiteId: '',
    tlsVerify: true,
    caCertPem: '-----BEGIN CERTIFICATE-----\nTEST\n-----END CERTIFICATE-----',
    tlsFingerprint: 'chrome',
    tlsJa3: '',
    showAdvancedTLS: true,
    headerRows: [{ name: 'X-Gate', value: 'alpha' }],
    showCustomHeaders: true,
    queryParamRows: [{ name: 'v', value: '1' }],
    showCustomQueryParams: true,
    trafficProfileJSON: '{"id":"custom-1"}',
    selectedTrafficProfileID: 'custom-1',
    trafficProfileMode: 'structured',
    showTrafficProfile: true,
    showAdvanced: true,
  };
}

describe('createSiteDraft', () => {
  afterEach(() => {
    clearCreateSiteDraft();
  });

  it('stashes and consumes a deep-cloned draft once', () => {
    const input = makeSampleDraft();
    stashCreateSiteDraft(input);

    // Mutating caller objects must not affect the stashed draft
    input.headerRows[0].value = 'mutated';
    input.name = 'Mutated';

    const peeked = peekCreateSiteDraft();
    assert.ok(peeked);
    assert.equal(peeked.name, 'Lab Node Target');
    assert.equal(peeked.headerRows[0].value, 'alpha');

    const consumed = consumeCreateSiteDraft();
    assert.ok(consumed);
    assert.equal(consumed.name, 'Lab Node Target');
    assert.equal(consumed.endpoint, 'https://lab.example/noone');
    assert.equal(consumed.runtime, 'nodejs');
    assert.equal(consumed.selectedTrafficProfileID, 'custom-1');
    assert.equal(consumed.showAdvanced, true);

    assert.equal(peekCreateSiteDraft(), null);
    assert.equal(consumeCreateSiteDraft(), null);
  });

  it('clears stashed drafts explicitly', () => {
    stashCreateSiteDraft(makeSampleDraft());
    assert.notEqual(peekCreateSiteDraft(), null);

    clearCreateSiteDraft();
    assert.equal(peekCreateSiteDraft(), null);
    assert.equal(consumeCreateSiteDraft(), null);
  });
});
