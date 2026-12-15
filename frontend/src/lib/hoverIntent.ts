export interface PointerSample {
  x: number;
  y: number;
  t: number;
}

export interface Point2D {
  x: number;
  y: number;
}

export interface RectEdge {
  x: number;
  top: number;
  bottom: number;
}

export interface HoverIntentConfig {
  velocityWindowMs: number;
  fastSpeedPxPerMs: number;
  slowSwapConfirmMs: number;
}

export const DEFAULT_HOVER_INTENT_CONFIG: HoverIntentConfig = {
  velocityWindowMs: 90,
  fastSpeedPxPerMs: 0.1,
  slowSwapConfirmMs: 60,
};

export const OVERLAY_TIMING = {
  label: { openMs: 500, closeMs: 0, skipWindowMs: 400, enterMotionMs: 140, exitMotionMs: 60 },
  card: { openMs: 700, closeMs: 300, enterMotionMs: 200, exitMotionMs: 120, swapMotionMs: 200 },
  preview: { openMs: 900, closeMs: 400, enterMotionMs: 250, exitMotionMs: 140, swapMotionMs: 200 },
} as const;

export function createPointerVelocityTracker(
  config: Pick<
    HoverIntentConfig,
    'velocityWindowMs' | 'fastSpeedPxPerMs'
  > = DEFAULT_HOVER_INTENT_CONFIG
) {
  const samples: PointerSample[] = [];

  function prune(now: number) {
    const cutoff = now - config.velocityWindowMs;
    while (samples.length > 1 && samples[0].t < cutoff) {
      samples.shift();
    }
  }

  return {
    record(x: number, y: number, t: number) {
      samples.push({ x, y, t });
      prune(t);
    },
    getSpeed(now: number): number {
      prune(now);
      if (samples.length < 2) return 0;
      const oldest = samples[0];
      const newest = samples[samples.length - 1];
      const dt = newest.t - oldest.t;
      if (dt <= 0) return 0;
      const dist = Math.hypot(newest.x - oldest.x, newest.y - oldest.y);
      return dist / dt;
    },
    isMovingFast(now: number): boolean {
      return this.getSpeed(now) > config.fastSpeedPxPerMs;
    },
    reset() {
      samples.length = 0;
    },
  };
}

function cross(o: Point2D, a: Point2D, b: Point2D): number {
  return (a.x - o.x) * (b.y - o.y) - (a.y - o.y) * (b.x - o.x);
}

/**
 * Checks whether a point lies inside the safe triangle formed by the pointer
 * anchor and the near vertical edge of a side-anchored card or preview panel.
 */
export function isPointInSafeTriangle(
  point: Point2D,
  anchor: Point2D,
  nearEdge: RectEdge,
  paddingPx = 4
): boolean {
  const topCorner: Point2D = { x: nearEdge.x, y: nearEdge.top - paddingPx };
  const bottomCorner: Point2D = { x: nearEdge.x, y: nearEdge.bottom + paddingPx };

  const d1 = cross(point, anchor, topCorner);
  const d2 = cross(point, topCorner, bottomCorner);
  const d3 = cross(point, bottomCorner, anchor);

  const hasNeg = d1 < 0 || d2 < 0 || d3 < 0;
  const hasPos = d1 > 0 || d2 > 0 || d3 > 0;
  return !(hasNeg && hasPos);
}

export interface HoverIntentCallbacks<K> {
  onOpen: (key: K) => void;
  onClose: () => void;
}

export interface HoverIntentClock {
  setTimeout: (fn: () => void, ms: number) => ReturnType<typeof globalThis.setTimeout>;
  clearTimeout: (id: ReturnType<typeof globalThis.setTimeout>) => void;
}

const DEFAULT_CLOCK: HoverIntentClock = {
  setTimeout: (fn, ms) => globalThis.setTimeout(fn, ms),
  clearTimeout: (id) => globalThis.clearTimeout(id),
};

/**
 * Single-clock hover-intent controller for cards and side previews.
 * Ensures only one overlay of a kind is open, resets open delay across triggers,
 * ignores fast-crossed triggers during in-place swaps, and cleans up all timers.
 */
export function createHoverIntentController<K>(options: {
  openDelayMs: number;
  closeDelayMs: number;
  config?: HoverIntentConfig;
  clock?: HoverIntentClock;
  callbacks: HoverIntentCallbacks<K>;
}) {
  const cfg = options.config ?? DEFAULT_HOVER_INTENT_CONFIG;
  const clock = options.clock ?? DEFAULT_CLOCK;
  const tracker = createPointerVelocityTracker(cfg);

  let activeKey: K | null = null;
  let pendingKey: K | null = null;
  let timer: ReturnType<typeof globalThis.setTimeout> | null = null;
  let disposed = false;

  function clearTimer() {
    if (timer !== null) {
      clock.clearTimeout(timer);
      timer = null;
    }
  }

  function schedule(delayMs: number, fn: () => void) {
    clearTimer();
    timer = clock.setTimeout(() => {
      timer = null;
      if (!disposed) fn();
    }, delayMs);
  }

  return {
    get activeKey() {
      return activeKey;
    },
    pointerMove(key: K | null, x: number, y: number, t: number) {
      if (disposed) return;
      tracker.record(x, y, t);
      if (key === null) return;

      if (activeKey === null) {
        if (pendingKey !== key) {
          pendingKey = key;
          schedule(options.openDelayMs, () => {
            activeKey = key;
            pendingKey = null;
            options.callbacks.onOpen(key);
          });
        }
        return;
      }

      if (key === activeKey) {
        clearTimer();
        pendingKey = null;
        return;
      }

      if (tracker.isMovingFast(t)) {
        // Fast pass-through while another panel is open must not trigger a swap.
        clearTimer();
        pendingKey = null;
        return;
      }

      if (pendingKey !== key) {
        pendingKey = key;
        schedule(cfg.slowSwapConfirmMs, () => {
          activeKey = key;
          pendingKey = null;
          options.callbacks.onOpen(key);
        });
      }
    },
    enterTrigger(key: K, x: number, y: number, t: number) {
      if (disposed) return;
      tracker.record(x, y, t);
      if (activeKey === null) {
        pendingKey = key;
        schedule(options.openDelayMs, () => {
          activeKey = key;
          pendingKey = null;
          options.callbacks.onOpen(key);
        });
        return;
      }
      if (key === activeKey) {
        clearTimer();
        pendingKey = null;
        return;
      }
      if (!tracker.isMovingFast(t)) {
        pendingKey = key;
        schedule(cfg.slowSwapConfirmMs, () => {
          activeKey = key;
          pendingKey = null;
          options.callbacks.onOpen(key);
        });
      }
    },
    enterOverlay() {
      if (disposed) return;
      clearTimer();
      pendingKey = null;
    },
    leaveRegion() {
      if (disposed) return;
      pendingKey = null;
      if (activeKey === null) {
        clearTimer();
        return;
      }
      if (options.closeDelayMs <= 0) {
        clearTimer();
        activeKey = null;
        options.callbacks.onClose();
        return;
      }
      schedule(options.closeDelayMs, () => {
        activeKey = null;
        options.callbacks.onClose();
      });
    },
    closeNow() {
      clearTimer();
      pendingKey = null;
      if (activeKey !== null) {
        activeKey = null;
        options.callbacks.onClose();
      }
    },
    dispose() {
      disposed = true;
      clearTimer();
      pendingKey = null;
      activeKey = null;
      tracker.reset();
    },
  };
}
