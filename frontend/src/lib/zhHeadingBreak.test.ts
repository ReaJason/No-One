import assert from 'node:assert/strict';
import test from 'node:test';

import { containsHan, segmentChineseHeading } from './zhHeadingBreak.ts';

test('containsHan detects Han characters and ignores pure Latin text', () => {
  assert.equal(containsHan('接入你的第一个研究站点'), true);
  assert.equal(containsHan('平台密钥 (Platform Key)'), true);
  assert.equal(containsHan('Connect your first target site'), false);
  assert.equal(containsHan(''), false);
});

test('segmentChineseHeading returns BudouX phrase chunks for Chinese headings and leaves English untouched', () => {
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
