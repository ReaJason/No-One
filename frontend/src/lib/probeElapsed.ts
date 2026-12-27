export const PROBE_SLOW_HINT_THRESHOLD_MS = 3000;
export const PROBE_ELAPSED_TICK_MS = 100;

export function formatProbeElapsedSeconds(elapsedMs: number): string {
  return `${(Math.max(0, elapsedMs) / 1000).toFixed(1)}s`;
}

export function shouldShowSlowProbeHint(elapsedMs: number): boolean {
  return elapsedMs >= PROBE_SLOW_HINT_THRESHOLD_MS;
}
