import assert from 'node:assert/strict';
import test from 'node:test';

import {
  JA3_BROWSER_TEMPLATES,
  generateRandomBrowserUA,
  validateJA3Input,
} from './tlsFingerprint.ts';

test('validateJA3Input accepts all built-in browser templates and rejects invalid values', () => {
  for (const tpl of JA3_BROWSER_TEMPLATES) {
    assert.equal(validateJA3Input(tpl.ja3), null, `template ${tpl.id} should be valid`);
    assert.equal(validateJA3Input(tpl.md5), null, `template ${tpl.id} md5 should be valid`);
    assert.equal(
      validateJA3Input(tpl.md5.toUpperCase()),
      null,
      `template ${tpl.id} uppercase md5 should be valid`
    );
  }
  assert.equal(validateJA3Input(''), 'empty');
  assert.equal(validateJA3Input('deadbeefdeadbeefdeadbeefdeadbeef'), 'md5_only');
  assert.equal(validateJA3Input('771,4865,0'), 'field_count');
  assert.equal(validateJA3Input('771,,0-10,29,0'), 'empty_ciphers');
  assert.equal(validateJA3Input('771,4865,2570-6682-10794-0,29,0'), 'too_many_grease');
});

test('generateRandomBrowserUA returns diverse realistic browser strings', () => {
  const seen = new Set<string>();
  for (let i = 0; i < 24; i++) {
    const ua = generateRandomBrowserUA('random');
    assert.ok(ua.startsWith('Mozilla/5.0 ('));
    assert.equal(ua.toLowerCase().includes('go-http-client'), false);
    seen.add(ua);
  }
  assert.ok(seen.size >= 2);
  assert.ok(generateRandomBrowserUA('firefox').includes('Firefox/'));
  assert.ok(generateRandomBrowserUA('safari').includes('Safari/605.1.15'));
});
