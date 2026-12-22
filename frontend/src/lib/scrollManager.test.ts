import test from 'node:test';
import assert from 'node:assert/strict';

import {
  computeDockTickWidth,
  computeHoverCardTop,
  computeThumbMetrics,
  computeThumbOffset,
  extractMatchSnippet,
  extractSentencePreview,
  sampleSearchMatchIndices,
  stepThumbLength,
} from './scrollManager.ts';

test('computeThumbMetrics caps thumb length at 40% of usable track and floors at 32px', () => {
  const barelyTaller = computeThumbMetrics({
    scrollPos: 0,
    scrollSize: 520,
    clientSize: 500,
    trackSize: 500,
    minThumbPx: 32,
    maxThumbRatio: 0.4,
    endInsetPx: 3,
  });
  assert.equal(barelyTaller.canScroll, true);
  assert.equal(barelyTaller.usableTrack, 494);
  assert.ok(Math.abs(barelyTaller.targetLength - 494 * 0.4) < 0.01);

  const veryLong = computeThumbMetrics({
    scrollPos: 5000,
    scrollSize: 50000,
    clientSize: 500,
    trackSize: 500,
    minThumbPx: 32,
    maxThumbRatio: 0.4,
    endInsetPx: 3,
  });
  assert.equal(veryLong.canScroll, true);
  assert.equal(veryLong.targetLength, 32);

  const noOverflow = computeThumbMetrics({
    scrollPos: 0,
    scrollSize: 500,
    clientSize: 500,
    trackSize: 500,
    minThumbPx: 32,
    maxThumbRatio: 0.4,
    endInsetPx: 3,
  });
  assert.equal(noOverflow.canScroll, false);
  assert.equal(noOverflow.targetLength, 0);
});

test('computeThumbOffset stays within 3px end insets at scroll extremes', () => {
  assert.equal(computeThumbOffset(0, 494, 100, 3), 3);
  assert.equal(computeThumbOffset(1, 494, 100, 3), 397);
});

test('stepThumbLength eases exponentially and snaps immediately under reduced motion', () => {
  const eased = stepThumbLength(100, 200, 1 / 60, false);
  assert.equal(eased.settled, false);
  const expected = 100 + 100 * (1 - Math.exp(-14 / 60));
  assert.ok(Math.abs(eased.value - expected) < 0.001);

  const instant = stepThumbLength(100, 200, 1 / 60, true);
  assert.equal(instant.value, 200);
  assert.equal(instant.settled, true);
});

test('computeDockTickWidth follows dock magnification formula', () => {
  assert.equal(computeDockTickWidth(null, 120), 8);
  assert.equal(computeDockTickWidth(120, 120), 26);
  assert.equal(computeDockTickWidth(220, 120), 6);
  const mid = computeDockTickWidth(170, 120);
  assert.ok(Math.abs(mid - (6 + 20 * Math.pow(0.5, 1.6))) < 0.001);
});

test('extractMatchSnippet trims at word boundaries with ellipsis flags', () => {
  const source =
    'Authorization header contains a bearer token for the remote diagnostics endpoint and returns status ok.';
  const idx = source.indexOf('bearer');
  const snippet = extractMatchSnippet(source, idx, 'bearer'.length, 20, 24);
  assert.equal(snippet.match, 'bearer');
  assert.equal(snippet.cutStart, true);
  assert.equal(snippet.cutEnd, true);
  assert.ok(!snippet.before.startsWith('ization'));
  assert.ok(snippet.after.includes('token'));
});

test('extractSentencePreview keeps complete sentences over 40 chars', () => {
  const text =
    'Short. Listening on 127.0.0.1:8080 with TLS enabled for loopback traffic. Trailing detail.';
  const preview = extractSentencePreview(text, 40, 120);
  assert.equal(
    preview,
    'Short. Listening on 127.0.0.1:8080 with TLS enabled for loopback traffic.'
  );
});

test('computeHoverCardTop centers on mark and clamps within viewport', () => {
  assert.equal(computeHoverCardTop(300, 100, 800, 12), 250);
  assert.equal(computeHoverCardTop(20, 100, 800, 12), 12);
  assert.equal(computeHoverCardTop(790, 100, 800, 12), 688);
});

test('sampleSearchMatchIndices returns all indices under cap and evenly samples with currentIndex preserved', () => {
  assert.deepEqual(sampleSearchMatchIndices(0, 120, 0), []);
  assert.deepEqual(sampleSearchMatchIndices(5, 120, 2), [0, 1, 2, 3, 4]);

  const sampled = sampleSearchMatchIndices(5000, 120, 1337);
  assert.equal(sampled.length, 120);
  assert.equal(sampled[0], 0);
  assert.ok(sampled.includes(1337));
  assert.ok(sampled[sampled.length - 1] >= 4900);
});
