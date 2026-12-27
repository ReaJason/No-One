import { useCallback, useEffect, useRef, useState } from 'react';

import {
  DEFAULT_LOADING_DELAY_MS,
  DEFAULT_MIN_LOADING_DURATION_MS,
  useDelayedLoading,
} from '@/hooks/useDelayedLoading';
import {
  createHistoryHydrationRunner,
  type HistoryHydrationCallbacks,
  type HistoryHydrationRunner,
} from '@/lib/asyncPrimitives';

export type { HistoryHydrationCallbacks, HistoryHydrationRunner };

export interface HistoryHydrationOptions {
  delayMs?: number;
  minDurationMs?: number;
}

export interface HistoryHydrationController {
  hydrating: boolean;
  showSkeleton: boolean;
  hydrate: <T>(
    fetcher: (signal: AbortSignal) => Promise<T>,
    callbacks?: HistoryHydrationCallbacks<T>
  ) => number;
  cancel: () => void;
  isCurrent: (seq: number) => boolean;
}

export function useHistoryHydration(
  options: HistoryHydrationOptions = {}
): HistoryHydrationController {
  const { delayMs = DEFAULT_LOADING_DELAY_MS, minDurationMs = DEFAULT_MIN_LOADING_DURATION_MS } =
    options;
  const [hydrating, setHydrating] = useState(false);
  const showSkeleton = useDelayedLoading(hydrating, delayMs, minDurationMs);
  const runnerRef = useRef<HistoryHydrationRunner | null>(null);

  if (!runnerRef.current) {
    runnerRef.current = createHistoryHydrationRunner(setHydrating);
  }

  const cancel = useCallback(() => {
    runnerRef.current?.cancel();
  }, []);

  const hydrate = useCallback(
    <T>(
      fetcher: (signal: AbortSignal) => Promise<T>,
      callbacks?: HistoryHydrationCallbacks<T>
    ): number => {
      return runnerRef.current!.hydrate(fetcher, callbacks);
    },
    []
  );

  const isCurrent = useCallback((candidateSeq: number) => {
    return runnerRef.current?.isCurrent(candidateSeq) ?? false;
  }, []);

  useEffect(() => {
    return () => {
      runnerRef.current?.cancel();
    };
  }, []);

  return {
    hydrating,
    showSkeleton,
    hydrate,
    cancel,
    isCurrent,
  };
}
