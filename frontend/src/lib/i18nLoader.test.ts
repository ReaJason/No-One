import assert from 'node:assert/strict';
import test from 'node:test';

import {
  createLocaleLoader,
  getCachedLocaleMessages,
  loadLocaleMessages,
  resetLocaleLoaderForTest,
  type LocaleBundle,
  type LocaleMessages,
} from './i18nLoader.ts';
import {
  isZhHeadingSegmenterReady,
  resetZhHeadingSegmenterForTest,
  segmentChineseHeading,
} from './zhHeadingBreak.ts';

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

test('createLocaleLoader loads only active locale, preloads budoux in parallel for zh, and caches dictionaries', async () => {
  const events: string[] = [];
  let enImports = 0;
  let zhImports = 0;
  let segmenterLoads = 0;
  let segmenterReady = false;

  const enMessages = { 'common.cancel': 'Cancel', 'common.save': 'Save' } as LocaleMessages;
  const zhMessages = { 'common.cancel': '取消', 'common.save': '保存' } as LocaleMessages;

  const zhDeferred = deferred<LocaleMessages>();
  const segmenterDeferred = deferred<boolean>();

  const loader = createLocaleLoader({
    importEn: async () => {
      enImports += 1;
      events.push('importEn');
      return enMessages;
    },
    importZh: () => {
      zhImports += 1;
      events.push('importZh:start');
      return zhDeferred.promise;
    },
    preloadZhSegmenter: () => {
      segmenterLoads += 1;
      events.push('preloadSegmenter:start');
      return segmenterDeferred.promise.then((ok) => {
        segmenterReady = ok;
        return ok;
      });
    },
    isZhSegmenterReady: () => segmenterReady,
  });

  // Loading English must not touch zh or budoux.
  const loadedEn = await loader.loadMessages('en');
  assert.equal(loadedEn['common.save'], 'Save');
  assert.equal(enImports, 1);
  assert.equal(zhImports, 0);
  assert.equal(segmenterLoads, 0);
  assert.equal(loader.getCachedMessages('en'), enMessages);
  assert.equal(loader.getCachedMessages('zh'), undefined);

  // Simulate runtime switch from en -> zh: previous messages stay active while zh + budoux fetch in parallel.
  let activeBundle: LocaleBundle = { locale: 'en', messages: loadedEn };
  const switchPromise = loader.loadMessages('zh').then((messages) => {
    activeBundle = { locale: 'zh', messages };
  });
  // Deduplicated concurrent call must not trigger a second import.
  const duplicateZhPromise = loader.loadMessages('zh');

  assert.equal(zhImports, 1);
  assert.equal(segmenterLoads, 1);
  assert.deepEqual(events.slice(-2), ['importZh:start', 'preloadSegmenter:start']);

  // While fetching zh, previous English messages remain visible (no untranslated keys).
  assert.equal(activeBundle.locale, 'en');
  assert.equal(activeBundle.messages['common.save'], 'Save');

  // Resolving zh alone still waits for budoux preload so Chinese headings segment on first paint.
  zhDeferred.resolve(zhMessages);
  await Promise.resolve();
  assert.equal(activeBundle.locale, 'en');

  segmenterDeferred.resolve(true);
  await Promise.all([switchPromise, duplicateZhPromise]);

  assert.equal(activeBundle.locale, 'zh');
  assert.equal(activeBundle.messages['common.save'], '保存');
  assert.equal(loader.getCachedMessages('zh'), zhMessages);

  // Subsequent loads hit the in-memory cache with zero additional imports.
  assert.equal(await loader.loadMessages('en'), enMessages);
  assert.equal(await loader.loadMessages('zh'), zhMessages);
  assert.equal(enImports, 1);
  assert.equal(zhImports, 1);
  assert.equal(segmenterLoads, 1);
});

test('default loadLocaleMessages loads en without budoux and loads zh with budoux ready', async () => {
  resetLocaleLoaderForTest();
  resetZhHeadingSegmenterForTest();

  const en = await loadLocaleMessages('en');
  assert.equal(en['common.cancel'], 'Cancel');
  assert.equal(getCachedLocaleMessages('en'), en);
  assert.equal(getCachedLocaleMessages('zh'), undefined);
  assert.equal(isZhHeadingSegmenterReady(), false);

  const zh = await loadLocaleMessages('zh');
  assert.equal(zh['common.cancel'], '取消');
  assert.equal(getCachedLocaleMessages('zh'), zh);
  assert.equal(isZhHeadingSegmenterReady(), true);

  const chunks = segmentChineseHeading('接入你的第一个研究站点');
  assert.ok(chunks.length > 1);
  assert.equal(chunks.join(''), '接入你的第一个研究站点');
});
