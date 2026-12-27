import { useCallback, useEffect, useMemo, useRef, useState } from 'react';

import { api } from '@/api';
import { useOnTabActiveChange } from '@/hooks/useTabActive';
import type { DatabaseExportFormat, DatabaseExportJob, SiteDatabasePreferences } from '@/types';

const EXPORT_POLL_INITIAL_MS = 1000;
const EXPORT_POLL_MAX_MS = 2500;

interface UseDatabaseExportsOptions {
  siteId: string;
  offlineCachedMode: boolean;
  defaultFormat?: DatabaseExportFormat;
  isTabActiveRef: React.RefObject<boolean>;
  mountedRef: React.RefObject<boolean>;
  onUpdatePreferences?: (patch: SiteDatabasePreferences) => void;
  onCacheSummaryChange?: () => void;
}

export function useDatabaseExports({
  siteId,
  offlineCachedMode,
  defaultFormat = 'csv',
  isTabActiveRef,
  mountedRef,
  onUpdatePreferences,
  onCacheSummaryChange,
}: UseDatabaseExportsOptions) {
  const [exportJobs, setExportJobs] = useState<DatabaseExportJob[]>([]);
  const [exportFormat, setExportFormat] = useState<DatabaseExportFormat>(defaultFormat);

  const exportPollTimerRef = useRef<number | null>(null);
  const exportPollDelayRef = useRef(EXPORT_POLL_INITIAL_MS);
  const activeExportCountRef = useRef(0);

  const activeExportCount = useMemo(
    () => exportJobs.filter((j) => j.status === 'queued' || j.status === 'running').length,
    [exportJobs]
  );
  activeExportCountRef.current = activeExportCount;

  const refreshExportJobs = useCallback(async (): Promise<boolean> => {
    try {
      const expRes = await api.listDatabaseExports(siteId);
      if (!mountedRef.current) return false;
      const nextJobs = expRes.jobs ?? [];
      activeExportCountRef.current = nextJobs.filter(
        (j) => j.status === 'queued' || j.status === 'running'
      ).length;
      setExportJobs(nextJobs);
      onCacheSummaryChange?.();
      return true;
    } catch {
      return false;
    }
  }, [mountedRef, onCacheSummaryChange, siteId]);

  const clearExportPollTimer = useCallback(() => {
    if (exportPollTimerRef.current !== null) {
      window.clearTimeout(exportPollTimerRef.current);
      exportPollTimerRef.current = null;
    }
  }, []);

  const scheduleExportPoll = useCallback(() => {
    const scheduleNext = () => {
      clearExportPollTimer();
      if (!mountedRef.current || !isTabActiveRef.current || offlineCachedMode) return;
      if (activeExportCountRef.current === 0) return;
      exportPollTimerRef.current = window.setTimeout(() => {
        exportPollTimerRef.current = null;
        if (!mountedRef.current || !isTabActiveRef.current || offlineCachedMode) return;
        void refreshExportJobs()
          .then((ok) => {
            exportPollDelayRef.current = ok
              ? Math.min(EXPORT_POLL_MAX_MS, Math.round(exportPollDelayRef.current * 1.5))
              : Math.min(EXPORT_POLL_MAX_MS, Math.round(exportPollDelayRef.current * 2));
          })
          .finally(() => {
            if (
              mountedRef.current &&
              isTabActiveRef.current &&
              !offlineCachedMode &&
              activeExportCountRef.current > 0
            ) {
              scheduleNext();
            }
          });
      }, exportPollDelayRef.current);
    };
    scheduleNext();
  }, [clearExportPollTimer, isTabActiveRef, mountedRef, offlineCachedMode, refreshExportJobs]);

  useEffect(() => {
    if (activeExportCount > 0 && !offlineCachedMode) {
      if (exportPollTimerRef.current === null) {
        scheduleExportPoll();
      }
    } else {
      exportPollDelayRef.current = EXPORT_POLL_INITIAL_MS;
      clearExportPollTimer();
    }
    return clearExportPollTimer;
  }, [activeExportCount, clearExportPollTimer, offlineCachedMode, scheduleExportPoll]);

  useOnTabActiveChange('database', (active) => {
    if (!active) {
      clearExportPollTimer();
    } else if (activeExportCountRef.current > 0 && !offlineCachedMode) {
      exportPollDelayRef.current = EXPORT_POLL_INITIAL_MS;
      scheduleExportPoll();
    }
  });

  const resetExportPollDelay = useCallback(() => {
    exportPollDelayRef.current = EXPORT_POLL_INITIAL_MS;
  }, []);

  const handleExportStarted = useCallback(
    (job: DatabaseExportJob, fmt: DatabaseExportFormat) => {
      setExportFormat(fmt);
      onUpdatePreferences?.({ export_format: fmt });
      setExportJobs((prev) => [job, ...prev.filter((j) => j.id !== job.id)]);
      exportPollDelayRef.current = EXPORT_POLL_INITIAL_MS;
      onCacheSummaryChange?.();
    },
    [onCacheSummaryChange, onUpdatePreferences]
  );

  return {
    exportJobs,
    setExportJobs,
    exportFormat,
    activeExportCount,
    refreshExportJobs,
    resetExportPollDelay,
    handleExportStarted,
  };
}
