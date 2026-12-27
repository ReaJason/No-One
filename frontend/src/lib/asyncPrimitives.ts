export interface HistoryHydrationCallbacks<T> {
  onSuccess?: (result: T) => void;
  onError?: (error: unknown) => void;
  onSettled?: (status: 'success' | 'error') => void;
}

export interface HistoryHydrationRunner {
  hydrate: <T>(
    fetcher: (signal: AbortSignal) => Promise<T>,
    callbacks?: HistoryHydrationCallbacks<T>
  ) => number;
  cancel: () => void;
  isCurrent: (seq: number) => boolean;
  isHydrating: () => boolean;
}

function isAbortError(err: unknown): boolean {
  return err instanceof DOMException && err.name === 'AbortError';
}

export function createHistoryHydrationRunner(
  onHydratingChange: (hydrating: boolean) => void
): HistoryHydrationRunner {
  let activeAbort: AbortController | null = null;
  let seq = 0;
  let hydrating = false;

  const setHydrating = (next: boolean) => {
    if (hydrating === next) return;
    hydrating = next;
    onHydratingChange(next);
  };

  const cancel = () => {
    activeAbort?.abort();
    activeAbort = null;
    seq += 1;
    setHydrating(false);
  };

  const isCurrent = (candidateSeq: number) => candidateSeq === seq;

  const hydrate = <T>(
    fetcher: (signal: AbortSignal) => Promise<T>,
    callbacks?: HistoryHydrationCallbacks<T>
  ): number => {
    activeAbort?.abort();
    const ctrl = new AbortController();
    activeAbort = ctrl;
    const currentSeq = ++seq;
    setHydrating(true);

    let promise: Promise<T>;
    try {
      promise = Promise.resolve(fetcher(ctrl.signal));
    } catch (err) {
      promise = Promise.reject(err);
    }

    void promise.then(
      (result) => {
        if (activeAbort !== ctrl || ctrl.signal.aborted || seq !== currentSeq) {
          return;
        }
        activeAbort = null;
        setHydrating(false);
        callbacks?.onSuccess?.(result);
        callbacks?.onSettled?.('success');
      },
      (err: unknown) => {
        if (activeAbort !== ctrl || ctrl.signal.aborted || seq !== currentSeq) {
          return;
        }
        activeAbort = null;
        setHydrating(false);
        if (isAbortError(err)) {
          return;
        }
        callbacks?.onError?.(err);
        callbacks?.onSettled?.('error');
      }
    );

    return currentSeq;
  };

  return {
    hydrate,
    cancel,
    isCurrent,
    isHydrating: () => hydrating,
  };
}

export function createPendingKeyTracker<K extends string = string>(
  onChange: (keys: ReadonlySet<K>) => void
) {
  const active = new Set<K>();

  const run = async <T>(key: K, action: () => Promise<T>): Promise<T | undefined> => {
    if (active.has(key)) {
      return undefined;
    }
    active.add(key);
    onChange(new Set(active));
    try {
      return await action();
    } finally {
      active.delete(key);
      onChange(new Set(active));
    }
  };

  return {
    run,
    isPending: (key: K) => active.has(key),
    size: () => active.size,
  };
}

export function resolveDirtyCloseDecision(params: {
  isDirty: boolean;
  busy?: boolean;
}): 'block' | 'confirm' | 'close' {
  if (params.busy) return 'block';
  if (params.isDirty) return 'confirm';
  return 'close';
}
