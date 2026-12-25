import { useEffect, useRef, useState } from 'react';

export const DEFAULT_LOADING_DELAY_MS = 150;
export const DEFAULT_MIN_LOADING_DURATION_MS = 350;

// Delays visual loading indicators so fast local actions do not flash icons,
// and holds once shown for a short minimum window to prevent abrupt 1-frame flicker.
export function useDelayedLoading(
  active: boolean,
  delayMs = DEFAULT_LOADING_DELAY_MS,
  minDurationMs = DEFAULT_MIN_LOADING_DURATION_MS
): boolean {
  const [visible, setVisible] = useState(false);
  const shownAtRef = useRef<number | null>(null);

  useEffect(() => {
    if (active) {
      if (visible) return;
      const timer = window.setTimeout(() => {
        shownAtRef.current = Date.now();
        setVisible(true);
      }, delayMs);
      return () => window.clearTimeout(timer);
    }

    if (!visible) {
      shownAtRef.current = null;
      return;
    }

    const elapsed = shownAtRef.current !== null ? Date.now() - shownAtRef.current : minDurationMs;
    const remaining = Math.max(0, minDurationMs - elapsed);
    if (remaining === 0) {
      shownAtRef.current = null;
      setVisible(false);
      return;
    }
    const timer = window.setTimeout(() => {
      shownAtRef.current = null;
      setVisible(false);
    }, remaining);
    return () => window.clearTimeout(timer);
  }, [active, delayMs, minDurationMs, visible]);

  return visible;
}

export function useDelayedAction<T>(
  activeAction: T,
  idleValue: T,
  delayMs = DEFAULT_LOADING_DELAY_MS
): T {
  const [visibleAction, setVisibleAction] = useState<T>(idleValue);

  useEffect(() => {
    if (activeAction === idleValue) {
      setVisibleAction(idleValue);
      return;
    }
    const timer = window.setTimeout(() => {
      setVisibleAction(activeAction);
    }, delayMs);
    return () => window.clearTimeout(timer);
  }, [activeAction, idleValue, delayMs]);

  return visibleAction;
}
