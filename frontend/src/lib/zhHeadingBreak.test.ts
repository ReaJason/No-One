import assert from 'node:assert/strict';
import test from 'node:test';

import {
  containsHan,
  isZhHeadingSegmenterReady,
  preloadZhHeadingSegmenter,
  resetZhHeadingSegmenterForTest,
  segmentChineseHeading,
  subscribeZhHeadingSegmenterReady,
} from './zhHeadingBreak.ts';

test('containsHan detects Han characters and ignores pure Latin text', () => {
  assert.equal(containsHan('接入你的第一个研究站点'), true);
  assert.equal(containsHan('平台密钥 (Platform Key)'), true);
  assert.equal(containsHan('Connect your first target site'), false);
  assert.equal(containsHan(''), false);
});

test('segmentChineseHeading returns unsegmented text until budoux loads, then segments Han headings and leaves English untouched', async () => {
  resetZhHeadingSegmenterForTest();
  assert.equal(isZhHeadingSegmenterReady(), false);

  // Before budoux is loaded, Han and non-Han headings return immediately without throwing.
  assert.deepEqual(segmentChineseHeading('接入你的第一个研究站点'), ['接入你的第一个研究站点']);
  assert.deepEqual(segmentChineseHeading('Connect your first target site'), [
    'Connect your first target site',
  ]);
  assert.deepEqual(segmentChineseHeading(''), ['']);

  let notified = 0;
  const unsubscribe = subscribeZhHeadingSegmenterReady(() => {
    notified += 1;
  });

  const [firstLoad, secondLoad] = await Promise.all([
    preloadZhHeadingSegmenter(),
    preloadZhHeadingSegmenter(),
  ]);
  unsubscribe();

  assert.equal(firstLoad, true);
  assert.equal(secondLoad, true);
  assert.equal(isZhHeadingSegmenterReady(), true);
  assert.equal(notified, 1);

  const zh = segmentChineseHeading('接入你的第一个研究站点');
  assert.ok(zh.length > 1);
  assert.equal(zh.join(''), '接入你的第一个研究站点');

  const en = segmentChineseHeading('Connect your first target site');
  assert.deepEqual(en, ['Connect your first target site']);

  const empty = segmentChineseHeading('');
  assert.deepEqual(empty, ['']);

  const mixed = segmentChineseHeading('已暴露的MCP工具');
  assert.equal(mixed.join(''), '已暴露的MCP工具');
  assert.ok(
    mixed.some((chunk) => chunk.includes('MCP')),
    'must not split ASCII acronym MCP'
  );
});
