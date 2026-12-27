import { useCallback, useEffect, useMemo, useRef, useState } from 'react';

import {
  DEFAULT_LOADING_DELAY_MS,
  DEFAULT_MIN_LOADING_DURATION_MS,
  useDelayedLoading,
} from '@/hooks/useDelayedLoading';
import { createPendingKeyTracker } from '@/lib/asyncPrimitives';

export { createPendingKeyTracker };

export interface PendingActionOptions {
  delayMs?: number;
  minDurationMs?: number;
}

export interface PendingActionController {
  pending: boolean;
  showSpinner: boolean;
  run: <T>(action: () => Promise<T>) => Promise<T | undefined>;
}

export interface PendingItemActionsController<K extends string = string> {
  pendingKeys: ReadonlySet<K>;
  hasAnyPending: boolean;
  isPending: (key: K) => boolean;
  isShowingSpinner: (key: K) => boolean;
  run: <T>(key: K, action: () => Promise<T>) => Promise<T | undefined>;
}

export function usePendingAction(options: PendingActionOptions = {}): PendingActionController {
  const { delayMs = DEFAULT_LOADING_DELAY_MS, minDurationMs = DEFAULT_MIN_LOADING_DURATION_MS } =
    options;
  const [pending, setPending] = useState(false);
  const inFlightRef = useRef(false);
  const mountedRef = useRef(true);
  const showSpinner = useDelayedLoading(pending, delayMs, minDurationMs);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const run = useCallback(async <T>(action: () => Promise<T>): Promise<T | undefined> => {
    if (inFlightRef.current) {
      return undefined;
    }
    inFlightRef.current = true;
    setPending(true);
    try {
      return await action();
    } finally {
      inFlightRef.current = false;
      if (mountedRef.current) {
        setPending(false);
      }
    }
  }, []);

  return useMemo(
    () => ({
      pending,
      showSpinner,
      run,
    }),
    [pending, showSpinner, run]
  );
}

export function usePendingItemActions<K extends string = string>(
  options: { delayMs?: number } = {}
): PendingItemActionsController<K> {
  const { delayMs = DEFAULT_LOADING_DELAY_MS } = options;
  const [pendingKeys, setPendingKeys] = useState<ReadonlySet<K>>(() => new Set());
  const [visibleSpinnerKeys, setVisibleSpinnerKeys] = useState<ReadonlySet<K>>(() => new Set());
  const mountedRef = useRef(true);
  const timersRef = useRef<Map<K, number>>(new Map());
  const trackerRef = useRef<ReturnType<typeof createPendingKeyTracker<K>> | null>(null);

  if (!trackerRef.current) {
    trackerRef.current = createPendingKeyTracker<K>((keys) => {
      if (mountedRef.current) {
        setPendingKeys(keys);
      }
    });
  }

  useEffect(() => {
    mountedRef.current = true;
    const timers = timersRef.current;
    return () => {
      mountedRef.current = false;
      for (const timer of timers.values()) {
        window.clearTimeout(timer);
      }
      timers.clear();
    };
  }, []);

  const run = useCallback(
    async <T>(key: K, action: () => Promise<T>): Promise<T | undefined> => {
      const tracker = trackerRef.current!;
      if (tracker.isPending(key)) {
        return undefined;
      }

      const timer = window.setTimeout(() => {
        timersRef.current.delete(key);
        if (!mountedRef.current || !tracker.isPending(key)) return;
        setVisibleSpinnerKeys((prev) => {
          if (prev.has(key)) return prev;
          const next = new Set(prev);
          next.add(key);
          return next;
        });
      }, delayMs);
      timersRef.current.set(key, timer);

      try {
        return await tracker.run(key, action);
      } finally {
        const activeTimer = timersRef.current.get(key);
        if (activeTimer !== undefined) {
          window.clearTimeout(activeTimer);
          timersRef.current.delete(key);
        }
        if (mountedRef.current) {
          setVisibleSpinnerKeys((prev) => {
            if (!prev.has(key)) return prev;
            const next = new Set(prev);
            next.delete(key);
            return next;
          });
        }
      }
    },
    [delayMs]
  );

  const isPending = useCallback((key: K) => pendingKeys.has(key), [pendingKeys]);
  const isShowingSpinner = useCallback(
    (key: K) => visibleSpinnerKeys.has(key),
    [visibleSpinnerKeys]
  );

  return useMemo(
    () => ({
      pendingKeys,
      hasAnyPending: pendingKeys.size > 0,
      isPending,
      isShowingSpinner,
      run,
    }),
    [pendingKeys, isPending, isShowingSpinner, run]
  );
}
