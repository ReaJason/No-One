import { useCallback, useEffect, useRef, useState } from 'react';

export interface ExecPanelOpGuard {
  isCurrent: () => boolean;
  isAlive: () => boolean;
  end: () => void;
}

export interface UseExecPanelOpOptions {
  onIdle?: () => void;
}

export function useExecPanelOp(
  siteId: string,
  onBusyChange?: (busy: boolean) => void,
  options?: UseExecPanelOpOptions
) {
  const [busy, setBusy] = useState(false);
  const mountedRef = useRef(true);
  const siteGenRef = useRef(0);
  const reqSeqRef = useRef(0);
  const activeOpsRef = useRef(0);
  const onBusyChangeRef = useRef(onBusyChange);
  onBusyChangeRef.current = onBusyChange;
  const onIdleRef = useRef(options?.onIdle);
  onIdleRef.current = options?.onIdle;

  useEffect(() => {
    mountedRef.current = true;
    siteGenRef.current += 1;
    reqSeqRef.current += 1;
    activeOpsRef.current = 0;
    setBusy(false);
    return () => {
      mountedRef.current = false;
      siteGenRef.current += 1;
      reqSeqRef.current += 1;
      activeOpsRef.current = 0;
      onBusyChangeRef.current?.(false);
    };
  }, [siteId]);

  const beginOp = useCallback((): ExecPanelOpGuard => {
    const gen = siteGenRef.current;
    const seq = ++reqSeqRef.current;
    activeOpsRef.current += 1;
    if (activeOpsRef.current === 1) {
      if (mountedRef.current) setBusy(true);
      onBusyChangeRef.current?.(true);
    }
    return {
      isCurrent: () =>
        mountedRef.current && siteGenRef.current === gen && reqSeqRef.current === seq,
      isAlive: () => mountedRef.current && siteGenRef.current === gen,
      end: () => {
        activeOpsRef.current = Math.max(0, activeOpsRef.current - 1);
        if (activeOpsRef.current === 0 && mountedRef.current) {
          setBusy(false);
          onIdleRef.current?.();
          onBusyChangeRef.current?.(false);
        }
      },
    };
  }, []);

  return { busy, mountedRef, beginOp };
}
