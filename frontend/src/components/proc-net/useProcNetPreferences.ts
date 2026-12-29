import { useCallback, useEffect, useRef, useState } from 'react';

import type { PortStateFilter } from '@/components/proc-net/procNetHelpers';
import {
  clampSplitRatio,
  type PortSortKey,
  type ProcNetLayoutMode,
  type ProcSortKey,
  type SortDir,
} from '@/components/proc-net/procNetState';
import { useDebouncedPreferences } from '@/hooks/useDebouncedPreferences';
import type { SiteProcNetPreferences } from '@/types';

interface UseProcNetPreferencesOptions {
  preferences?: SiteProcNetPreferences;
  onUpdatePreferences?: (patch: SiteProcNetPreferences) => void;
  initialPortFilter?: { port: string; nonce: number } | null;
}

export function useProcNetPreferences({
  preferences,
  onUpdatePreferences,
  initialPortFilter = null,
}: UseProcNetPreferencesOptions) {
  const { queuePreferencesPatch } = useDebouncedPreferences<SiteProcNetPreferences>(
    onUpdatePreferences,
    200
  );

  const [onlyWithPorts, setOnlyWithPortsState] = useState(
    () => preferences?.only_with_ports ?? false
  );
  const [onlyAnomalous, setOnlyAnomalousState] = useState(
    () => preferences?.only_anomalous ?? false
  );
  const [portStateFilter, setPortStateFilterState] = useState<PortStateFilter>(() =>
    initialPortFilter?.port ? 'all' : (preferences?.port_state_filter ?? 'all')
  );
  const [viewLayout, setViewLayoutState] = useState<ProcNetLayoutMode>(
    () => preferences?.view_layout ?? 'split'
  );
  const [splitRatio, setSplitRatioState] = useState(() =>
    clampSplitRatio(preferences?.split_ratio ?? 50)
  );
  const splitRatioRef = useRef(splitRatio);
  splitRatioRef.current = splitRatio;

  const [inspectorHeight, setInspectorHeightState] = useState(
    () => preferences?.inspector_height ?? 220
  );
  const [procSortKey, setProcSortKeyState] = useState<ProcSortKey>(
    () => preferences?.proc_sort_key ?? 'risk'
  );
  const [procSortDir, setProcSortDirState] = useState<SortDir>(
    () => preferences?.proc_sort_dir ?? 'asc'
  );
  const [portSortKey, setPortSortKeyState] = useState<PortSortKey>(
    () => preferences?.port_sort_key ?? 'default'
  );
  const [portSortDir, setPortSortDirState] = useState<SortDir>(
    () => preferences?.port_sort_dir ?? 'asc'
  );
  const [compareWithPrevious, setCompareWithPreviousState] = useState(
    () => preferences?.compare_with_previous ?? false
  );
  const [diffOnlyChanges, setDiffOnlyChangesState] = useState(
    () => preferences?.diff_only_changes ?? false
  );
  const [onlyUnknownPidPorts, setOnlyUnknownPidPortsState] = useState(
    () => preferences?.only_unknown_pid_ports ?? false
  );

  const splitContainerRef = useRef<HTMLDivElement | null>(null);
  const splitDragRef = useRef<{
    pointerId: number;
    target: HTMLDivElement;
  } | null>(null);

  const setOnlyWithPorts = useCallback(
    (next: boolean | ((prev: boolean) => boolean)) => {
      setOnlyWithPortsState((prev) => {
        const resolved = typeof next === 'function' ? next(prev) : next;
        queuePreferencesPatch({ only_with_ports: resolved }, true);
        return resolved;
      });
    },
    [queuePreferencesPatch]
  );

  const setOnlyAnomalous = useCallback(
    (next: boolean | ((prev: boolean) => boolean)) => {
      setOnlyAnomalousState((prev) => {
        const resolved = typeof next === 'function' ? next(prev) : next;
        queuePreferencesPatch({ only_anomalous: resolved }, true);
        return resolved;
      });
    },
    [queuePreferencesPatch]
  );

  const setPortStateFilter = useCallback(
    (next: PortStateFilter) => {
      setPortStateFilterState(next);
      queuePreferencesPatch({ port_state_filter: next }, true);
    },
    [queuePreferencesPatch]
  );

  const setViewLayout = useCallback(
    (next: ProcNetLayoutMode) => {
      setViewLayoutState(next);
      queuePreferencesPatch({ view_layout: next }, true);
    },
    [queuePreferencesPatch]
  );

  const setInspectorHeight = useCallback(
    (next: number) => {
      const clamped = Math.round(Math.min(600, Math.max(120, next)));
      setInspectorHeightState(clamped);
      queuePreferencesPatch({ inspector_height: clamped });
    },
    [queuePreferencesPatch]
  );

  const setCompareWithPrevious = useCallback(
    (next: boolean | ((prev: boolean) => boolean)) => {
      setCompareWithPreviousState((prev) => {
        const resolved = typeof next === 'function' ? next(prev) : next;
        queuePreferencesPatch({ compare_with_previous: resolved }, true);
        return resolved;
      });
    },
    [queuePreferencesPatch]
  );

  const setDiffOnlyChanges = useCallback(
    (next: boolean | ((prev: boolean) => boolean)) => {
      setDiffOnlyChangesState((prev) => {
        const resolved = typeof next === 'function' ? next(prev) : next;
        queuePreferencesPatch({ diff_only_changes: resolved }, true);
        return resolved;
      });
    },
    [queuePreferencesPatch]
  );

  const setOnlyUnknownPidPorts = useCallback(
    (next: boolean | ((prev: boolean) => boolean)) => {
      setOnlyUnknownPidPortsState((prev) => {
        const resolved = typeof next === 'function' ? next(prev) : next;
        queuePreferencesPatch({ only_unknown_pid_ports: resolved }, true);
        return resolved;
      });
    },
    [queuePreferencesPatch]
  );

  const setProcSortRisk = useCallback(() => {
    const nextKey: ProcSortKey = procSortKey === 'risk' ? 'pid' : 'risk';
    setProcSortKeyState(nextKey);
    setProcSortDirState('asc');
    queuePreferencesPatch({ proc_sort_key: nextKey, proc_sort_dir: 'asc' }, true);
  }, [procSortKey, queuePreferencesPatch]);

  const toggleProcSort = useCallback(
    (key: ProcSortKey) => {
      if (procSortKey === key) {
        const nextDir: SortDir = procSortDir === 'asc' ? 'desc' : 'asc';
        setProcSortDirState(nextDir);
        queuePreferencesPatch({ proc_sort_key: key, proc_sort_dir: nextDir }, true);
      } else {
        const nextDir: SortDir = key === 'ports' ? 'desc' : 'asc';
        setProcSortKeyState(key);
        setProcSortDirState(nextDir);
        queuePreferencesPatch({ proc_sort_key: key, proc_sort_dir: nextDir }, true);
      }
    },
    [procSortDir, procSortKey, queuePreferencesPatch]
  );

  const togglePortSort = useCallback(
    (key: Exclude<PortSortKey, 'default'>) => {
      if (portSortKey === key) {
        if (portSortDir === 'asc') {
          setPortSortDirState('desc');
          queuePreferencesPatch({ port_sort_key: key, port_sort_dir: 'desc' }, true);
        } else {
          setPortSortKeyState('default');
          setPortSortDirState('asc');
          queuePreferencesPatch({ port_sort_key: 'default', port_sort_dir: 'asc' }, true);
        }
      } else {
        setPortSortKeyState(key);
        setPortSortDirState('asc');
        queuePreferencesPatch({ port_sort_key: key, port_sort_dir: 'asc' }, true);
      }
    },
    [portSortDir, portSortKey, queuePreferencesPatch]
  );

  const endSplitDrag = useCallback(() => {
    const active = splitDragRef.current;
    if (!active) return;
    if (active.target.hasPointerCapture(active.pointerId)) {
      active.target.releasePointerCapture(active.pointerId);
    }
    splitDragRef.current = null;
    queuePreferencesPatch({ split_ratio: Math.round(splitRatioRef.current) }, true);
  }, [queuePreferencesPatch]);

  const stepSplitRatio = useCallback(
    (delta: number) => {
      setSplitRatioState((prev) => {
        const next = clampSplitRatio(prev + delta);
        queuePreferencesPatch({ split_ratio: Math.round(next) }, true);
        return next;
      });
    },
    [queuePreferencesPatch]
  );

  useEffect(() => {
    window.addEventListener('blur', endSplitDrag);
    return () => {
      window.removeEventListener('blur', endSplitDrag);
      endSplitDrag();
    };
  }, [endSplitDrag]);

  useEffect(() => {
    if (preferences?.view_layout !== undefined) setViewLayoutState(preferences.view_layout);
  }, [preferences?.view_layout]);
  useEffect(() => {
    if (preferences?.split_ratio !== undefined) {
      setSplitRatioState(clampSplitRatio(preferences.split_ratio));
    }
  }, [preferences?.split_ratio]);
  useEffect(() => {
    if (preferences?.inspector_height !== undefined) {
      setInspectorHeightState(preferences.inspector_height);
    }
  }, [preferences?.inspector_height]);
  useEffect(() => {
    if (preferences?.proc_sort_key !== undefined) setProcSortKeyState(preferences.proc_sort_key);
  }, [preferences?.proc_sort_key]);
  useEffect(() => {
    if (preferences?.proc_sort_dir !== undefined) setProcSortDirState(preferences.proc_sort_dir);
  }, [preferences?.proc_sort_dir]);
  useEffect(() => {
    if (preferences?.port_sort_key !== undefined) setPortSortKeyState(preferences.port_sort_key);
  }, [preferences?.port_sort_key]);
  useEffect(() => {
    if (preferences?.port_sort_dir !== undefined) setPortSortDirState(preferences.port_sort_dir);
  }, [preferences?.port_sort_dir]);
  useEffect(() => {
    if (preferences?.only_with_ports !== undefined) {
      setOnlyWithPortsState(preferences.only_with_ports);
    }
  }, [preferences?.only_with_ports]);
  useEffect(() => {
    if (preferences?.only_anomalous !== undefined) {
      setOnlyAnomalousState(preferences.only_anomalous);
    }
  }, [preferences?.only_anomalous]);
  useEffect(() => {
    if (preferences?.port_state_filter !== undefined) {
      setPortStateFilterState(preferences.port_state_filter);
    }
  }, [preferences?.port_state_filter]);
  useEffect(() => {
    if (preferences?.only_unknown_pid_ports !== undefined) {
      setOnlyUnknownPidPortsState(preferences.only_unknown_pid_ports);
    }
  }, [preferences?.only_unknown_pid_ports]);
  useEffect(() => {
    if (preferences?.compare_with_previous !== undefined) {
      setCompareWithPreviousState(preferences.compare_with_previous);
    }
  }, [preferences?.compare_with_previous]);
  useEffect(() => {
    if (preferences?.diff_only_changes !== undefined) {
      setDiffOnlyChangesState(preferences.diff_only_changes);
    }
  }, [preferences?.diff_only_changes]);

  return {
    onlyWithPorts,
    setOnlyWithPorts,
    onlyAnomalous,
    setOnlyAnomalous,
    portStateFilter,
    setPortStateFilter,
    viewLayout,
    setViewLayout,
    splitRatio,
    setSplitRatioState,
    inspectorHeight,
    setInspectorHeight,
    procSortKey,
    procSortDir,
    portSortKey,
    portSortDir,
    compareWithPrevious,
    setCompareWithPrevious,
    diffOnlyChanges,
    setDiffOnlyChanges,
    onlyUnknownPidPorts,
    setOnlyUnknownPidPorts,
    splitContainerRef,
    splitDragRef,
    endSplitDrag,
    stepSplitRatio,
    setProcSortRisk,
    toggleProcSort,
    togglePortSort,
  };
}
