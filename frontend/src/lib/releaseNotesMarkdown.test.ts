import assert from 'node:assert/strict';
import test from 'node:test';

import {
  formatDisplayVersion,
  isSafeHttpUrl,
  parseInlineMarkdown,
  parseReleaseNotesMarkdown,
  selectReleaseNotesLocale,
  splitTrailingVersion,
} from './releaseNotesMarkdown.ts';

test('formatDisplayVersion prefixes CalVer and legacy release versions with v and preserves dev labels', () => {
  assert.equal(formatDisplayVersion('2026.12.0'), 'v2026.12.0');
  assert.equal(formatDisplayVersion('v2026.12.0-rc.1'), 'v2026.12.0-rc.1');
  assert.equal(formatDisplayVersion('2027.1.0'), 'v2027.1.0');
  assert.equal(formatDisplayVersion('0.1.0'), 'v0.1.0');
  assert.equal(formatDisplayVersion('dev'), 'dev');
  assert.equal(formatDisplayVersion(''), 'dev');
});

test('parseReleaseNotesMarkdown parses headings with list counts, lists, quotes, code fences, and paragraphs', () => {
  const md = [
    '2 releases · v0.1.1 – v0.2.0',
    '',
    '### Features',
    '- Added **titlebar update popover** with `ReleaseNotesMarkdown` support. v0.2.0',
    '- Added [release link](https://github.com/ReaJason/No-One/releases/tag/v0.2.0).',
    '',
    '### Fixes',
    '1. Fixed `SHA256SUMS.txt.sig` retry error reporting.',
    '',
    '> Restart applies the staged package immediately.',
    '',
    '```bash',
    'just check',
    '```',
  ].join('\n');

  const blocks = parseReleaseNotesMarkdown(md);
  assert.equal(blocks.length, 7);
  assert.deepEqual(blocks[0], { type: 'paragraph', lines: ['2 releases · v0.1.1 – v0.2.0'] });
  assert.deepEqual(blocks[1], { type: 'heading', level: 3, text: 'Features', itemCount: 2 });
  assert.equal(blocks[2].type, 'list');
  assert.equal(blocks[2].ordered, false);
  assert.equal(blocks[2].items.length, 2);
  assert.deepEqual(blocks[3], { type: 'heading', level: 3, text: 'Fixes', itemCount: 1 });
  assert.equal(blocks[4].type, 'list');
  assert.equal(blocks[4].ordered, true);
  assert.deepEqual(blocks[5], {
    type: 'quote',
    lines: ['Restart applies the staged package immediately.'],
  });
  assert.deepEqual(blocks[6], { type: 'code', lang: 'bash', code: 'just check' });
});

test('parseInlineMarkdown handles formatting, safe links, and blocks unsafe link schemes', () => {
  const tokens = parseInlineMarkdown(
    'Use `mygo` with **Ed25519** and [docs](https://example.com/a) plus [bad](javascript:alert(1)).'
  );
  assert.deepEqual(tokens, [
    { type: 'text', text: 'Use ' },
    { type: 'code', text: 'mygo' },
    { type: 'text', text: ' with ' },
    { type: 'strong', children: [{ type: 'text', text: 'Ed25519' }] },
    { type: 'text', text: ' and ' },
    { type: 'link', label: 'docs', href: 'https://example.com/a' },
    { type: 'text', text: ' plus [bad](javascript:alert(1)).' },
  ]);
});

test('splitTrailingVersion extracts trailing version tag from list items', () => {
  assert.deepEqual(splitTrailingVersion('Improved NNEP/3.0 reconnect handling. v2026.12.0'), {
    body: 'Improved NNEP/3.0 reconnect handling.',
    version: 'v2026.12.0',
  });
  assert.deepEqual(splitTrailingVersion('Added CalVer build tag support. v2027.1.0-rc.1+sha.abc'), {
    body: 'Added CalVer build tag support.',
    version: 'v2027.1.0-rc.1+sha.abc',
  });
  assert.deepEqual(splitTrailingVersion('Plain changelog line without trailing version.'), {
    body: 'Plain changelog line without trailing version.',
  });
});

test('selectReleaseNotesLocale switches between English and Chinese sections on <!-- lang:zh -->', () => {
  const bilingual = '## Features\n- Added popover.\n\n<!-- lang:zh -->\n\n## 新功能\n- 新增弹窗。';
  assert.equal(selectReleaseNotesLocale(bilingual, 'en'), '## Features\n- Added popover.');
  assert.equal(selectReleaseNotesLocale(bilingual, 'zh'), '## 新功能\n- 新增弹窗。');
  assert.equal(selectReleaseNotesLocale(bilingual, 'zh-CN'), '## 新功能\n- 新增弹窗。');
  assert.equal(
    selectReleaseNotesLocale('## Features\n- English only.\n\n<!-- lang:zh -->\n   ', 'zh'),
    '## Features\n- English only.'
  );
  assert.equal(
    selectReleaseNotesLocale('## Features\n- Single lang.', 'zh'),
    '## Features\n- Single lang.'
  );
});

test('parseReleaseNotesMarkdown skips standalone HTML comment lines', () => {
  const blocks = parseReleaseNotesMarkdown('<!-- lang:zh -->\n\n## Features\n- Item A');
  assert.deepEqual(blocks, [
    { type: 'heading', level: 2, text: 'Features', itemCount: 1 },
    { type: 'list', ordered: false, items: ['Item A'] },
  ]);
});

test('isSafeHttpUrl allows only http and https URLs with a non-empty hostname', () => {
  assert.equal(isSafeHttpUrl('https://github.com/ReaJason/No-One/releases/tag/v1.0.0'), true);
  assert.equal(isSafeHttpUrl('http://127.0.0.1:8080/releases/v1.0.0'), true);
  assert.equal(isSafeHttpUrl('  https://example.com/release  '), true);

  assert.equal(isSafeHttpUrl('file:///tmp/inert-release-marker'), false);
  assert.equal(isSafeHttpUrl('javascript:alert(1)'), false);
  assert.equal(isSafeHttpUrl('custom://open'), false);
  assert.equal(isSafeHttpUrl('data:text/html,hello'), false);
  assert.equal(isSafeHttpUrl('//example.com/release'), false);
  assert.equal(isSafeHttpUrl('https://'), false);
  assert.equal(isSafeHttpUrl(''), false);
});
