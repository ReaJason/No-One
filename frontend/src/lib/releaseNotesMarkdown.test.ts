import assert from 'node:assert/strict';
import test from 'node:test';

import {
  formatDisplayVersion,
  parseInlineMarkdown,
  parseReleaseNotesMarkdown,
  splitTrailingVersion,
} from './releaseNotesMarkdown.ts';

test('formatDisplayVersion prefixes semver values with v and preserves dev labels', () => {
  assert.equal(formatDisplayVersion('0.1.0'), 'v0.1.0');
  assert.equal(formatDisplayVersion('v0.2.0-rc.1'), 'v0.2.0-rc.1');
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
  assert.deepEqual(splitTrailingVersion('Improved NNEP/3.0 reconnect handling. v0.2.0'), {
    body: 'Improved NNEP/3.0 reconnect handling.',
    version: 'v0.2.0',
  });
  assert.deepEqual(splitTrailingVersion('Plain changelog line without trailing version.'), {
    body: 'Plain changelog line without trailing version.',
  });
});
