import { useEffect, useState } from 'react';

export const DEFAULT_LOADING_DELAY_MS = 150;

// Delays visual loading indicators so fast local actions do not flash icons for a single frame.
export function useDelayedLoading(
  active: boolean,
  delayMs = DEFAULT_LOADING_DELAY_MS
): boolean {
  const [visible, setVisible] = useState(false);

  useEffect(() => {
    if (!active) {
      setVisible(false);
      return;
    }
    const timer = window.setTimeout(() => {
      setVisible(true);
    }, delayMs);
    return () => window.clearTimeout(timer);
  }, [active, delayMs]);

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
