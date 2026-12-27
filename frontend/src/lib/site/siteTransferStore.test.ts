import assert from 'node:assert/strict';
import test from 'node:test';

import type {
  FileTransferListResponse,
  FileTransferSummary,
  FileTransferTask,
} from '../../types.ts';
import {
  PROBE_ELAPSED_TICK_MS,
  PROBE_SLOW_HINT_THRESHOLD_MS,
  formatProbeElapsedSeconds,
  shouldShowSlowProbeHint,
} from '../probeElapsed.ts';
import {
  BACKGROUND_TAB_POLL_INTERVAL_MS,
  FILES_TAB_POLL_INTERVAL_MS,
  SiteTransferStore,
  areTransferBadgeCountsEqual,
  createMemoizedSelector,
  selectTransferBadgeCounts,
  type SiteTransferState,
  type VisibilityDocumentLike,
} from './siteTransferStore.ts';
import { DEFAULT_TRANSFER_SETTINGS } from '../transferSettings.ts';

function makeTask(overrides: Partial<FileTransferTask> = {}): FileTransferTask {
  return {
    id: 'task-1',
    site_id: 'site-1',
    direction: 'upload',
    destination: 'remote',
    status: 'running',
    file_name: 'payload.bin',
    remote_path: '/tmp/payload.bin',
    chunk_size: 262144,
    checksum_algorithm: 'sha256',
    verify_checksum: true,
    checksum_verified: false,
    total_bytes: 1024 * 1024,
    transferred_bytes: 262144,
    total_chunks: 4,
    completed_chunks: 1,
    speed_bytes_per_sec: 102400,
    artifact_available: false,
    can_retry: false,
    created_at: '2026-12-26T10:00:00Z',
    updated_at: '2026-12-26T10:00:01Z',
    ...overrides,
  };
}

function makeSummary(overrides: Partial<FileTransferSummary> = {}): FileTransferSummary {
  return {
    total: 1,
    active: 1,
    queued: 0,
    running: 1,
    completed: 0,
    failed: 0,
    canceled: 0,
    ...overrides,
  };
}

class MockVisibilityDocument implements VisibilityDocumentLike {
  hidden = false;
  private listeners = new Set<() => void>();

  addEventListener(_type: 'visibilitychange', listener: () => void): void {
    this.listeners.add(listener);
  }

  removeEventListener(_type: 'visibilitychange', listener: () => void): void {
    this.listeners.delete(listener);
  }

  setHidden(nextHidden: boolean): void {
    if (this.hidden === nextHidden) return;
    this.hidden = nextHidden;
    for (const listener of this.listeners) {
      listener();
    }
  }

  get listenerCount(): number {
    return this.listeners.size;
  }
}

async function flushMicrotasks(): Promise<void> {
  await Promise.resolve();
  await Promise.resolve();
}

test('applyListResponse preserves references and emits 0 notifications on identical payloads', () => {
  const doc = new MockVisibilityDocument();
  const store = new SiteTransferStore({
    listFileTransfers: async () => ({
      transfers: [],
      summary: makeSummary({ total: 0, active: 0, running: 0 }),
    }),
    initialSettings: { ...DEFAULT_TRANSFER_SETTINGS },
    visibilityDocument: doc,
  });

  const initialTask = makeTask({ id: 't1', transferred_bytes: 100 });
  const secondTask = makeTask({
    id: 't2',
    status: 'completed',
    transferred_bytes: 500,
    total_bytes: 500,
  });
  const initialSummary = makeSummary({ total: 2, active: 1, running: 1, completed: 1 });

  store.applyListResponse({
    transfers: [initialTask, secondTask],
    summary: initialSummary,
  });

  const snapBefore = store.getSnapshot();
  let notifications = 0;
  const unsub = store.subscribe(() => {
    notifications++;
  });

  // Identical payload with brand-new object instances
  const changed = store.applyListResponse({
    transfers: [
      makeTask({ id: 't1', transferred_bytes: 100 }),
      makeTask({ id: 't2', status: 'completed', transferred_bytes: 500, total_bytes: 500 }),
    ],
    summary: makeSummary({ total: 2, active: 1, running: 1, completed: 1 }),
  });

  assert.equal(changed, false);
  assert.equal(notifications, 0);
  assert.strictEqual(store.getSnapshot(), snapBefore);
  assert.strictEqual(store.getSnapshot().transfers, snapBefore.transfers);
  assert.strictEqual(store.getSnapshot().summary, snapBefore.summary);

  // Partial update: only t1 advances, t2 stays structurally equal
  const partialChanged = store.applyListResponse({
    transfers: [
      makeTask({ id: 't1', transferred_bytes: 200 }),
      makeTask({ id: 't2', status: 'completed', transferred_bytes: 500, total_bytes: 500 }),
    ],
    summary: makeSummary({ total: 2, active: 1, running: 1, completed: 1 }),
  });

  assert.equal(partialChanged, true);
  assert.equal(notifications, 1);
  assert.notStrictEqual(store.getSnapshot().transfers, snapBefore.transfers);
  assert.strictEqual(store.getSnapshot().summary, snapBefore.summary);
  assert.strictEqual(store.getSnapshot().transfers[1], snapBefore.transfers[1]);

  unsub();
  store.dispose();
});

test('visibility-aware and context-aware polling cadence uses 400ms on Files, 2000ms on non-Files, 0 when hidden, and refreshes immediately on return', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] });

  const doc = new MockVisibilityDocument();
  let listCalls = 0;
  const activeResponse = (): FileTransferListResponse => ({
    transfers: [makeTask({ transferred_bytes: listCalls * 1024 })],
    summary: makeSummary({ total: 1, active: 1, running: 1 }),
  });

  const store = new SiteTransferStore({
    listFileTransfers: async () => {
      listCalls++;
      return activeResponse();
    },
    initialSettings: { ...DEFAULT_TRANSFER_SETTINGS },
    visibilityDocument: doc,
    setTimer: (fn, ms) => setTimeout(fn, ms),
    clearTimer: (id) => clearTimeout(id),
  });

  store.configure({
    siteId: 'site-1',
    canLoadHistory: true,
    canPoll: true,
    isOnTransferSurface: true,
    locale: 'en',
  });

  // Initial load discovers 1 active transfer and schedules 400ms poll on Files tab
  await store.refresh(false);
  assert.equal(listCalls, 1);

  // Before 400ms: no additional request
  t.mock.timers.tick(FILES_TAB_POLL_INTERVAL_MS - 1);
  await flushMicrotasks();
  assert.equal(listCalls, 1);

  // At 400ms: triggers 1 poll
  t.mock.timers.tick(1);
  await flushMicrotasks();
  assert.equal(listCalls, 2);

  // Another 400ms: triggers next poll
  t.mock.timers.tick(FILES_TAB_POLL_INTERVAL_MS);
  await flushMicrotasks();
  assert.equal(listCalls, 3);

  // Switch to non-Files tab (e.g. Terminal / Database): backs off to 2,000ms
  store.configure({
    siteId: 'site-1',
    canLoadHistory: true,
    canPoll: true,
    isOnTransferSurface: false,
    locale: 'en',
  });

  t.mock.timers.tick(FILES_TAB_POLL_INTERVAL_MS * 4); // 1,600ms
  await flushMicrotasks();
  assert.equal(listCalls, 3);

  t.mock.timers.tick(BACKGROUND_TAB_POLL_INTERVAL_MS - FILES_TAB_POLL_INTERVAL_MS * 4); // +400ms = 2,000ms
  await flushMicrotasks();
  assert.equal(listCalls, 4);

  // Hide browser tab: 0 requests regardless of elapsed time
  doc.setHidden(true);
  t.mock.timers.tick(BACKGROUND_TAB_POLL_INTERVAL_MS * 10);
  await flushMicrotasks();
  assert.equal(listCalls, 4);

  // Return to visible browser tab: immediate silent refresh without waiting for timer
  doc.setHidden(false);
  await flushMicrotasks();
  assert.equal(listCalls, 5);

  // Still on non-Files tab: resumes 2,000ms cadence
  t.mock.timers.tick(BACKGROUND_TAB_POLL_INTERVAL_MS - 1);
  await flushMicrotasks();
  assert.equal(listCalls, 5);

  t.mock.timers.tick(1);
  await flushMicrotasks();
  assert.equal(listCalls, 6);

  // Dispose cleans up timers and visibility listener
  store.dispose();
  assert.equal(doc.listenerCount, 0);
  t.mock.timers.tick(BACKGROUND_TAB_POLL_INTERVAL_MS * 5);
  await flushMicrotasks();
  assert.equal(listCalls, 6);
});

test('advancing transferred_bytes does not trigger re-renders for parent shell or badge count selector subscribers', () => {
  const doc = new MockVisibilityDocument();
  const store = new SiteTransferStore({
    listFileTransfers: async () => ({ transfers: [], summary: makeSummary() }),
    initialSettings: { ...DEFAULT_TRANSFER_SETTINGS },
    visibilityDocument: doc,
  });

  // Simulate React useSyncExternalStore subscribers:
  // 1) Parent shell holds only the stable store handle (0 subscriptions to transfer state).
  // 2) FilesNavTransferBadge subscribes via selectTransferBadgeCounts + areTransferBadgeCountsEqual.
  // 3) FileTransfersView subscribes to full state.
  let badgeRenderCount = 0;
  let fullViewRenderCount = 0;

  const badgeSelector = createMemoizedSelector(
    selectTransferBadgeCounts,
    areTransferBadgeCountsEqual
  );
  let lastBadgeSnapshot = badgeSelector(store.getSnapshot());
  let lastFullSnapshot: SiteTransferState = store.getSnapshot();

  const unsubBadge = store.subscribe(() => {
    const next = badgeSelector(store.getSnapshot());
    if (!Object.is(lastBadgeSnapshot, next)) {
      lastBadgeSnapshot = next;
      badgeRenderCount++;
    }
  });
  const unsubFull = store.subscribe(() => {
    const next = store.getSnapshot();
    if (!Object.is(lastFullSnapshot, next)) {
      lastFullSnapshot = next;
      fullViewRenderCount++;
    }
  });

  // Initial active transfer arrives -> both badge and full view update once
  store.applyListResponse({
    transfers: [
      makeTask({ transferred_bytes: 1000, completed_chunks: 1, speed_bytes_per_sec: 5000 }),
    ],
    summary: makeSummary({ total: 1, active: 1, running: 1 }),
  });
  assert.equal(badgeRenderCount, 1);
  assert.equal(fullViewRenderCount, 1);
  assert.deepEqual(lastBadgeSnapshot, { active: 1, failed: 0, pendingBrowserExportCount: 0 });

  // Multiple progress ticks advance bytes_transferred, completed_chunks, and speed_bytes_per_sec
  for (let tick = 2; tick <= 5; tick++) {
    store.applyListResponse({
      transfers: [
        makeTask({
          transferred_bytes: tick * 1000,
          completed_chunks: tick,
          speed_bytes_per_sec: tick * 4000,
          updated_at: `2026-12-26T10:00:0${tick}Z`,
        }),
      ],
      summary: makeSummary({ total: 1, active: 1, running: 1 }),
    });
  }

  // Badge subscriber rendered 0 additional times; full transfers view updated 4 times
  assert.equal(badgeRenderCount, 1);
  assert.equal(fullViewRenderCount, 5);

  // When transfer finishes with a pending browser export, badge count selector updates once
  store.applyListResponse({
    transfers: [
      makeTask({
        direction: 'download',
        destination: 'browser',
        status: 'completed',
        artifact_available: true,
        transferred_bytes: 1024 * 1024,
      }),
    ],
    summary: makeSummary({ total: 1, active: 0, running: 0, completed: 1 }),
  });
  assert.equal(badgeRenderCount, 2);
  assert.deepEqual(lastBadgeSnapshot, { active: 0, failed: 0, pendingBrowserExportCount: 1 });

  unsubBadge();
  unsubFull();
  store.dispose();
});

test('ProbeElapsedIndicator helpers format elapsed tenths of a second and trigger slow hint at 3000ms', () => {
  assert.equal(PROBE_ELAPSED_TICK_MS, 100);
  assert.equal(PROBE_SLOW_HINT_THRESHOLD_MS, 3000);
  assert.equal(formatProbeElapsedSeconds(0), '0.0s');
  assert.equal(formatProbeElapsedSeconds(150), '0.1s');
  assert.equal(formatProbeElapsedSeconds(1250), '1.3s');
  assert.equal(formatProbeElapsedSeconds(3000), '3.0s');
  assert.equal(shouldShowSlowProbeHint(0), false);
  assert.equal(shouldShowSlowProbeHint(2900), false);
  assert.equal(shouldShowSlowProbeHint(3000), true);
  assert.equal(shouldShowSlowProbeHint(4500), true);
});
