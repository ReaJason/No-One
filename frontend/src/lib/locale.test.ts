import assert from 'node:assert/strict';
import test from 'node:test';

import {
  DEFAULT_LOCALE_PREFERENCE,
  detectSystemLocale,
  matchSupportedLocale,
  normalizeLocalePreference,
  resolveLocale,
  toHtmlLang,
} from './locale.ts';

test('normalizeLocalePreference defaults to system and preserves valid preferences', () => {
  assert.equal(DEFAULT_LOCALE_PREFERENCE, 'system');
  assert.equal(normalizeLocalePreference(null), 'system');
  assert.equal(normalizeLocalePreference(undefined), 'system');
  assert.equal(normalizeLocalePreference(''), 'system');
  assert.equal(normalizeLocalePreference('fr'), 'system');
  assert.equal(normalizeLocalePreference('system'), 'system');
  assert.equal(normalizeLocalePreference('en'), 'en');
  assert.equal(normalizeLocalePreference('zh'), 'zh');
});

test('matchSupportedLocale parses BCP-47 primary language subtags', () => {
  assert.equal(matchSupportedLocale('zh'), 'zh');
  assert.equal(matchSupportedLocale('zh-CN'), 'zh');
  assert.equal(matchSupportedLocale('zh-Hans-CN'), 'zh');
  assert.equal(matchSupportedLocale('zh-Hant-TW'), 'zh');
  assert.equal(matchSupportedLocale('ZH_HK'), 'zh');
  assert.equal(matchSupportedLocale('en'), 'en');
  assert.equal(matchSupportedLocale('en-US'), 'en');
  assert.equal(matchSupportedLocale('en_GB'), 'en');
  assert.equal(matchSupportedLocale('ja-JP'), null);
  assert.equal(matchSupportedLocale(''), null);
  assert.equal(matchSupportedLocale(undefined), null);
});

test('detectSystemLocale picks the first supported language and falls back to en', () => {
  assert.equal(detectSystemLocale(['zh-Hans-CN', 'en-US']), 'zh');
  assert.equal(detectSystemLocale(['en-US', 'zh-CN']), 'en');
  assert.equal(detectSystemLocale(['ja-JP', 'zh-TW']), 'zh');
  assert.equal(detectSystemLocale(['ja-JP', 'en-GB']), 'en');
  assert.equal(detectSystemLocale(['fr-FR', 'de-DE']), 'en');
  assert.equal(detectSystemLocale([]), 'en');
});

test('resolveLocale follows system when preference is system and respects explicit overrides', () => {
  assert.equal(resolveLocale('system', 'zh'), 'zh');
  assert.equal(resolveLocale('system', 'en'), 'en');
  assert.equal(resolveLocale('en', 'zh'), 'en');
  assert.equal(resolveLocale('zh', 'en'), 'zh');
  assert.equal(toHtmlLang('zh'), 'zh-CN');
  assert.equal(toHtmlLang('en'), 'en');
});
