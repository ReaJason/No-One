import assert from 'node:assert/strict';
import test from 'node:test';

import { computeTreeScrollTarget } from './treeScroll.ts';

test('skips scrolling when tree does not overflow', () => {
  assert.equal(
    computeTreeScrollTarget({
      containerScrollTop: 0,
      containerClientHeight: 400,
      containerScrollHeight: 320,
      rowOffsetTop: 120,
      rowHeight: 28,
    }),
    null
  );
});

test('keeps current scroll position when target row is already comfortably visible unless forced', () => {
  assert.equal(
    computeTreeScrollTarget({
      containerScrollTop: 100,
      containerClientHeight: 300,
      containerScrollHeight: 1200,
      rowOffsetTop: 220,
      rowHeight: 28,
      forceAlign: false,
    }),
    null
  );

  assert.equal(
    computeTreeScrollTarget({
      containerScrollTop: 100,
      containerClientHeight: 300,
      containerScrollHeight: 1200,
      rowOffsetTop: 220,
      rowHeight: 28,
      forceAlign: true,
    }),
    130
  );
});

test('scrolls up or down to bring out-of-view rows into the upper third and clamps to bounds', () => {
  assert.equal(
    computeTreeScrollTarget({
      containerScrollTop: 0,
      containerClientHeight: 300,
      containerScrollHeight: 1200,
      rowOffsetTop: 640,
      rowHeight: 28,
    }),
    550
  );

  assert.equal(
    computeTreeScrollTarget({
      containerScrollTop: 800,
      containerClientHeight: 300,
      containerScrollHeight: 1200,
      rowOffsetTop: 28,
      rowHeight: 28,
    }),
    0
  );

  assert.equal(
    computeTreeScrollTarget({
      containerScrollTop: 0,
      containerClientHeight: 300,
      containerScrollHeight: 1200,
      rowOffsetTop: 1160,
      rowHeight: 28,
    }),
    900
  );
});
