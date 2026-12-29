import type { AppError } from '../../lib/errors.ts';

const CACHED_MODE_STEP_RE = /cached mode|offline snapshot|离线缓存|历史快照/i;

export function sanitizeConnectionTestError(
  error: AppError,
  allowCachedModeHint: boolean,
  retryFallbackStep: string
): AppError {
  if (allowCachedModeHint) return error;
  const nextSteps = error.nextSteps
    .map((step) => {
      if (!CACHED_MODE_STEP_RE.test(step)) return step;
      if (/retry|重试/i.test(step)) {
        return retryFallbackStep;
      }
      return '';
    })
    .filter(Boolean);
  return {
    ...error,
    nextSteps,
    recommendedActions: error.recommendedActions.filter((action) => action !== 'view_cached'),
  };
}
