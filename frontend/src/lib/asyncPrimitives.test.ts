import assert from 'node:assert/strict';
import test from 'node:test';

import {
  createHistoryHydrationRunner,
  createPendingKeyTracker,
  resolveDirtyCloseDecision,
} from './asyncPrimitives.ts';

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason?: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

test('createHistoryHydrationRunner cancels superseded fetches and fires callbacks only for latest', async () => {
  const states: boolean[] = [];
  const runner = createHistoryHydrationRunner((hydrating) => states.push(hydrating));

  const first = deferred<string>();
  const second = deferred<string>();
  let firstAborted = false;
  let secondAborted = false;
  const results: string[] = [];
  const settled: string[] = [];

  const seq1 = runner.hydrate(
    (signal) => {
      signal.addEventListener('abort', () => {
        firstAborted = true;
      });
      return first.promise;
    },
    {
      onSuccess: (val) => results.push(`first:${val}`),
      onSettled: (status) => settled.push(`first:${status}`),
    }
  );

  assert.equal(runner.isHydrating(), true);
  assert.equal(runner.isCurrent(seq1), true);

  const seq2 = runner.hydrate(
    (signal) => {
      signal.addEventListener('abort', () => {
        secondAborted = true;
      });
      return second.promise;
    },
    {
      onSuccess: (val) => results.push(`second:${val}`),
      onSettled: (status) => settled.push(`second:${status}`),
    }
  );

  assert.equal(firstAborted, true);
  assert.equal(secondAborted, false);
  assert.equal(runner.isCurrent(seq1), false);
  assert.equal(runner.isCurrent(seq2), true);
  assert.equal(runner.isHydrating(), true);

  first.resolve('stale');
  await new Promise((r) => setTimeout(r, 0));
  assert.deepEqual(results, []);
  assert.equal(runner.isHydrating(), true);

  second.resolve('fresh');
  await new Promise((r) => setTimeout(r, 0));
  assert.deepEqual(results, ['second:fresh']);
  assert.deepEqual(settled, ['second:success']);
  assert.equal(runner.isHydrating(), false);
  assert.deepEqual(states, [true, false]);
});

test('createHistoryHydrationRunner ignores AbortError and surfaces real errors', async () => {
  const states: boolean[] = [];
  const runner = createHistoryHydrationRunner((hydrating) => states.push(hydrating));

  const errors: unknown[] = [];
  const settled: string[] = [];

  runner.hydrate(
    async () => {
      throw new DOMException('Aborted', 'AbortError');
    },
    {
      onError: (err) => errors.push(err),
      onSettled: (status) => settled.push(status),
    }
  );
  await new Promise((r) => setTimeout(r, 0));
  assert.deepEqual(errors, []);
  assert.deepEqual(settled, []);
  assert.equal(runner.isHydrating(), false);

  const realErrors: unknown[] = [];
  const realSettled: string[] = [];
  const boom = new Error('cache_corrupt');
  runner.hydrate(
    async () => {
      throw boom;
    },
    {
      onError: (err) => realErrors.push(err),
      onSettled: (status) => realSettled.push(status),
    }
  );
  await new Promise((r) => setTimeout(r, 0));
  assert.deepEqual(realErrors, [boom]);
  assert.deepEqual(realSettled, ['error']);
  assert.equal(runner.isHydrating(), false);
});

test('createPendingKeyTracker prevents duplicate concurrent runs per key while allowing distinct keys', async () => {
  const snapshots: string[][] = [];
  const tracker = createPendingKeyTracker((keys) => {
    snapshots.push(Array.from(keys).sort());
  });

  const taskA = deferred<string>();
  const taskB = deferred<string>();
  let runsA = 0;

  const pA1 = tracker.run('task-a', async () => {
    runsA += 1;
    return taskA.promise;
  });
  const pA2 = tracker.run('task-a', async () => {
    runsA += 1;
    return 'duplicate';
  });
  const pB = tracker.run('task-b', async () => taskB.promise);

  assert.equal(await pA2, undefined);
  assert.equal(runsA, 1);
  assert.equal(tracker.isPending('task-a'), true);
  assert.equal(tracker.isPending('task-b'), true);
  assert.equal(tracker.size(), 2);

  taskA.resolve('done-a');
  assert.equal(await pA1, 'done-a');
  assert.equal(tracker.isPending('task-a'), false);
  assert.equal(tracker.isPending('task-b'), true);

  taskB.reject(new Error('cancel_failed'));
  await assert.rejects(pB, /cancel_failed/);
  assert.equal(tracker.isPending('task-b'), false);
  assert.equal(tracker.size(), 0);
  assert.deepEqual(snapshots, [['task-a'], ['task-a', 'task-b'], ['task-b'], []]);
});

test('resolveDirtyCloseDecision blocks when busy, confirms when dirty, and closes when clean', () => {
  assert.equal(resolveDirtyCloseDecision({ isDirty: false, busy: false }), 'close');
  assert.equal(resolveDirtyCloseDecision({ isDirty: true, busy: false }), 'confirm');
  assert.equal(resolveDirtyCloseDecision({ isDirty: false, busy: true }), 'block');
  assert.equal(resolveDirtyCloseDecision({ isDirty: true, busy: true }), 'block');
});
