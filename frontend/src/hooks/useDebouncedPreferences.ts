import { useCallback, useEffect, useRef } from 'react';

export function useDebouncedPreferences<T extends object>(
  onUpdatePreferences: ((patch: T) => void) | undefined,
  delayMs: number
) {
  const onUpdatePreferencesRef = useRef(onUpdatePreferences);
  onUpdatePreferencesRef.current = onUpdatePreferences;
  const pendingPatchRef = useRef<Partial<T>>({});
  const saveTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  const flushPendingPreferences = useCallback(() => {
    if (saveTimerRef.current !== null) {
      clearTimeout(saveTimerRef.current);
      saveTimerRef.current = null;
    }
    const patch = pendingPatchRef.current;
    pendingPatchRef.current = {};
    if (Object.keys(patch).length > 0) {
      onUpdatePreferencesRef.current?.(patch as T);
    }
  }, []);

  const queuePreferencesPatch = useCallback(
    (patch: T, immediate = false) => {
      pendingPatchRef.current = { ...pendingPatchRef.current, ...patch };
      if (immediate) {
        flushPendingPreferences();
        return;
      }
      if (saveTimerRef.current !== null) {
        clearTimeout(saveTimerRef.current);
      }
      saveTimerRef.current = setTimeout(flushPendingPreferences, delayMs);
    },
    [delayMs, flushPendingPreferences]
  );

  useEffect(() => {
    return () => {
      flushPendingPreferences();
    };
  }, [flushPendingPreferences]);

  return { flushPendingPreferences, queuePreferencesPatch };
}
