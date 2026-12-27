import test from 'node:test';
import assert from 'node:assert/strict';

import { computeScrollPaddingTopAdjustment } from './focusScrollGuard.ts';

test('computeScrollPaddingTopAdjustment scrolls up when focused element is occluded by scroll-padding-top', () => {
  // minTop = 80 + 48 = 128, delta = 128 - 104 = 24 => scrollTop = 200 - 24 = 176
  assert.equal(
    computeScrollPaddingTopAdjustment({
      scrollTop: 200,
      scrollPaddingTop: 48,
      ancestorTop: 80,
      elementTop: 104,
    }),
    176
  );
});

test('computeScrollPaddingTopAdjustment clamps scrollTop at 0 when delta exceeds scrollTop', () => {
  assert.equal(
    computeScrollPaddingTopAdjustment({
      scrollTop: 10,
      scrollPaddingTop: 48,
      ancestorTop: 80,
      elementTop: 96,
    }),
    0
  );
});

test('computeScrollPaddingTopAdjustment returns null when element already clears scroll-padding-top or no padding/scroll', () => {
  assert.equal(
    computeScrollPaddingTopAdjustment({
      scrollTop: 200,
      scrollPaddingTop: 48,
      ancestorTop: 80,
      elementTop: 128,
    }),
    null
  );
  assert.equal(
    computeScrollPaddingTopAdjustment({
      scrollTop: 200,
      scrollPaddingTop: 0,
      ancestorTop: 80,
      elementTop: 80,
    }),
    null
  );
  assert.equal(
    computeScrollPaddingTopAdjustment({
      scrollTop: 0,
      scrollPaddingTop: 48,
      ancestorTop: 80,
      elementTop: 80,
    }),
    null
  );
});
