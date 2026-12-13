import assert from 'node:assert/strict';
import test from 'node:test';

import {
  createHoverIntentController,
  createPointerVelocityTracker,
  isPointInSafeTriangle,
  OVERLAY_TIMING,
  type HoverIntentClock,
} from './hoverIntent.ts';

function createManualClock() {
  let now = 0;
  let nextId = 1;
  const tasks = new Map<number, { runAt: number; fn: () => void }>();

  const clock: HoverIntentClock = {
    setTimeout(fn, ms) {
      const id = nextId++;
      tasks.set(id, { runAt: now + ms, fn });
      return id as unknown as ReturnType<typeof globalThis.setTimeout>;
    },
    clearTimeout(id) {
      tasks.delete(id as unknown as number);
    },
  };

  return {
    clock,
    advance(ms: number) {
      const target = now + ms;
      while (true) {
        let nextTask: [number, { runAt: number; fn: () => void }] | null = null;
        for (const entry of tasks.entries()) {
          if (entry[1].runAt <= target && (!nextTask || entry[1].runAt < nextTask[1].runAt)) {
            nextTask = entry;
          }
        }
        if (!nextTask) break;
        const [id, task] = nextTask;
        tasks.delete(id);
        now = task.runAt;
        task.fn();
      }
      now = target;
    },
    get pendingCount() {
      return tasks.size;
    },
  };
}

test('pointer velocity tracker distinguishes fast sweep (> 0.1px/ms) from slow rest', () => {
  const tracker = createPointerVelocityTracker();
  tracker.record(0, 0, 0);
  tracker.record(25, 0, 50); // 0.5 px/ms
  assert.equal(tracker.isMovingFast(50), true);

  tracker.record(26, 0, 150); // outside 90ms window, oldest pruned -> 1px in 100ms? wait: 50..150 pruned
  tracker.record(27, 0, 200); // 1px over 50ms = 0.02 px/ms
  assert.equal(tracker.isMovingFast(200), false);
});

test('hover intent controller resets wait across swept triggers and swaps only on slow rest', () => {
  const { clock, advance, pendingCount } = createManualClock();
  const events: string[] = [];

  const ctrl = createHoverIntentController<string>({
    openDelayMs: OVERLAY_TIMING.card.openMs,
    closeDelayMs: OVERLAY_TIMING.card.closeMs,
    clock,
    callbacks: {
      onOpen: (key) => events.push(`open:${key}`),
      onClose: () => events.push('close'),
    },
  });

  // Sweeping across triggers resets the 700ms timer and opens nothing.
  ctrl.enterTrigger('a', 0, 0, 0);
  advance(400);
  ctrl.enterTrigger('b', 40, 0, 400);
  advance(400);
  assert.deepEqual(events, []);

  // Resting on 'b' completes the 700ms delay.
  advance(300);
  assert.deepEqual(events, ['open:b']);

  // Fast crossing over 'c' while 'b' is open does not swap.
  ctrl.pointerMove('b', 40, 0, 1100);
  ctrl.pointerMove('c', 90, 0, 1150); // 1.0 px/ms
  advance(200);
  assert.deepEqual(events, ['open:b']);

  // Slow rest on 'c' swaps after 60ms without closing first.
  ctrl.pointerMove('c', 91, 0, 1360);
  ctrl.pointerMove('c', 92, 0, 1460); // 0.01 px/ms
  advance(59);
  assert.deepEqual(events, ['open:b']);
  advance(1);
  assert.deepEqual(events, ['open:b', 'open:c']);

  // Leaving starts 300ms grace time; returning within grace cancels close.
  ctrl.leaveRegion();
  advance(250);
  ctrl.enterOverlay();
  advance(200);
  assert.deepEqual(events, ['open:b', 'open:c']);

  // Leaving beyond 300ms closes.
  ctrl.leaveRegion();
  advance(300);
  assert.deepEqual(events, ['open:b', 'open:c', 'close']);

  ctrl.dispose();
  assert.equal(pendingCount, 0);
});

test('isPointInSafeTriangle protects diagonal path toward side panel edge', () => {
  const anchor = { x: 100, y: 100 };
  const nearEdge = { x: 220, top: 40, bottom: 260 };

  assert.equal(isPointInSafeTriangle({ x: 150, y: 130 }, anchor, nearEdge), true);
  assert.equal(isPointInSafeTriangle({ x: 100, y: 200 }, anchor, nearEdge), false);
});
