import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  ArrowDown01Icon,
  ArrowUp01Icon,
  Cancel01Icon,
  CheckmarkCircle02Icon,
  Copy01Icon,
  CpuIcon,
  Link01Icon,
  NetworkIcon,
  RefreshIcon,
  Search01Icon,
  Sorting05Icon,
  Tag01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, classifyError, type AppError } from '@/api';
import { ErrorFeedbackPanel } from '@/components/ErrorFeedbackPanel';
import { EmptyState, type EmptyAction, type EmptyStateProps } from '@/components/empty/EmptyState';
import { DiagnosticsWireframe } from '@/components/empty/EmptyWireframes';
import { HostRecognitionPopover } from '@/components/proc-net/HostRecognitionPopover';
import {
  SelectedProcessInspector,
  type InspectorHistoryBackEntry,
} from '@/components/proc-net/SelectedProcessInspector';
import {
  buildSoftwareDrilldownFilterReset,
  clampSplitRatio,
  computeSnapshotDiff,
  countAnomalousProcesses,
  describeCollectionWarning,
  formatCompactSnapshotTime,
  isAnomalousProcess,
  nextTableRowIndex,
  portDiffKey,
  resolveProcessLineage,
  resolveSelectedPidForSnapshot,
  shouldUseCompactSinglePane,
  sortPorts,
  sortProcesses,
  type PortSortKey,
  type ProcNetLayoutMode,
  type ProcSortKey,
  type SortDir,
} from '@/components/proc-net/procNetState';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { ScrollArea } from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Skeleton } from '@/components/ui/skeleton';
import { Spinner } from '@/components/ui/spinner';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { pushToast } from '@/components/ui/toast';
import { ToolPageHeader } from '@/components/ui/tool-page-header';
import { TooltipLabel } from '@/components/ui/tooltip';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { useTabActiveRef } from '@/hooks/useTabActive';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import {
  KEY_SIGNATURE_CATEGORIES,
  analyzeProcessList,
  formatProcessHeuristic,
  highestHeuristicSeverity,
  isImportantSignatureCategory,
  localizedCategoryLabel,
  localizedSignatureDesc,
  localizedSignatureName,
  localizedSignatureVendor,
  type ProcessIdentification,
} from '@/lib/processSignatures';
import {
  compileProcessTagRules,
  formatProcessTagRuleLabel,
  matchProcessTagDetails,
  processTagBadgeClass,
  processTagDotClass,
  processTagRowAccentClass,
  type ProcessTagMatchDetail,
  type ProcessTagRule,
} from '@/lib/processTagRules';
import { formatLocalDateTime } from '@/lib/time';
import { useSyncedProcessTagRules } from '@/lib/windowSync';
import type {
  PortEntry,
  ProcessEntry,
  ProcNetHistoryEntry,
  ProcNetMode,
  ProcNetSummary,
  Site,
  SiteProcNetPreferences,
} from '@/types';

interface Props {
  site: Site;
  offlineCachedMode?: boolean;
  preferences?: SiteProcNetPreferences;
  onUpdatePreferences?: (patch: SiteProcNetPreferences) => void;
  initialPortFilter?: { port: string; nonce: number } | null;
  onOpenSettings?: () => void;
  onOpenTagSettings?: () => void;
  onBackToDiagnostics?: () => void;
  onReconnect?: () => void;
  reconnecting?: boolean;
}

type PortStateFilter = 'all' | 'LISTEN' | 'ESTABLISHED';

interface SnapshotMeta {
  os: string;
  backend: string;
  durationMs: number;
  truncated: boolean;
  warnings: string[];
}

function buildEmptyActions(
  first: EmptyAction | false | undefined,
  second?: EmptyAction | false
): EmptyStateProps['actions'] {
  if (first && second) return [first, second];
  if (first) return [first];
  if (second) return [second];
  return undefined;
}

function formatEndpoint(addr?: string, port?: number): string {
  if (!addr && (!port || port <= 0)) return '-';
  const host = addr || '*';
  const bracketed = host.includes(':') && !host.startsWith('[') ? `[${host}]` : host;
  if (!port || port <= 0) return bracketed;
  return `${bracketed}:${port}`;
}

function stateBadgeClass(state: string): string {
  switch (state) {
    case 'LISTEN':
      return 'border-status-ok/30 bg-status-ok/10 text-emerald-800 dark:border-status-ok/35 dark:bg-status-ok/15 dark:text-emerald-300';
    case 'ESTABLISHED':
      return 'border-primary/30 bg-primary/10 text-sky-800 dark:border-primary/35 dark:bg-primary/15 dark:text-sky-300';
    case 'UNCONN':
      return 'border-status-warn/35 bg-status-warn/12 text-amber-800 dark:border-status-warn/40 dark:bg-status-warn/15 dark:text-amber-300';
    default:
      return 'border-border bg-muted/60 text-foreground/80 dark:text-muted-foreground';
  }
}

function correlateLocal(
  rawProcesses: ProcessEntry[],
  rawPorts: PortEntry[]
): { processes: ProcessEntry[]; ports: PortEntry[]; summary: ProcNetSummary } {
  const pidToName = new Map<number, string>();
  for (const p of rawProcesses) {
    if (p.pid > 0 && p.name) pidToName.set(p.pid, p.name);
  }
  const portCountByPid = new Map<number, number>();
  const correlatedPids = new Set<number>();
  let listeningCount = 0;
  let establishedCount = 0;

  const ports = rawPorts.map((port) => {
    if (port.state === 'LISTEN') listeningCount++;
    else if (port.state === 'ESTABLISHED') establishedCount++;
    if (port.pid > 0) {
      portCountByPid.set(port.pid, (portCountByPid.get(port.pid) ?? 0) + 1);
      const name = pidToName.get(port.pid) || port.process;
      if (pidToName.has(port.pid)) correlatedPids.add(port.pid);
      return name && name !== port.process ? { ...port, process: name } : port;
    }
    return port;
  });

  const processes = rawProcesses.map((proc) => {
    const nextCount = portCountByPid.get(proc.pid) ?? 0;
    return nextCount === proc.port_count ? proc : { ...proc, port_count: nextCount };
  });

  return {
    processes,
    ports,
    summary: {
      process_count: processes.length,
      port_count: ports.length,
      listening_count: listeningCount,
      established_count: establishedCount,
      correlated_pid_count: correlatedPids.size,
    },
  };
}

export const ProcNetView: React.FC<Props> = ({
  site,
  offlineCachedMode = false,
  preferences,
  onUpdatePreferences,
  initialPortFilter = null,
  onOpenSettings,
  onOpenTagSettings,
  onBackToDiagnostics,
  onReconnect,
  reconnecting = false,
}) => {
  const isActiveRef = useTabActiveRef('procnet');
  const { t, locale } = useI18n();
  const { rules: tagRules } = useSyncedProcessTagRules();
  const onUpdatePreferencesRef = useRef(onUpdatePreferences);
  onUpdatePreferencesRef.current = onUpdatePreferences;
  const pendingPatchRef = useRef<SiteProcNetPreferences>({});
  const saveTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  const flushPendingPreferences = useCallback(() => {
    if (saveTimerRef.current !== null) {
      clearTimeout(saveTimerRef.current);
      saveTimerRef.current = null;
    }
    const patch = pendingPatchRef.current;
    pendingPatchRef.current = {};
    if (Object.keys(patch).length > 0) {
      onUpdatePreferencesRef.current?.(patch);
    }
  }, []);

  const queuePreferencesPatch = useCallback(
    (patch: SiteProcNetPreferences, immediate = false) => {
      pendingPatchRef.current = { ...pendingPatchRef.current, ...patch };
      if (immediate) {
        flushPendingPreferences();
        return;
      }
      if (saveTimerRef.current !== null) {
        clearTimeout(saveTimerRef.current);
      }
      saveTimerRef.current = setTimeout(flushPendingPreferences, 200);
    },
    [flushPendingPreferences]
  );

  useEffect(() => {
    return () => {
      flushPendingPreferences();
    };
  }, [flushPendingPreferences]);

  const [rawProcesses, setRawProcesses] = useState<ProcessEntry[]>([]);
  const [rawPorts, setRawPorts] = useState<PortEntry[]>([]);
  const [meta, setMeta] = useState<SnapshotMeta | null>(null);
  const [history, setHistory] = useState<ProcNetHistoryEntry[]>([]);
  const [historyLoading, setHistoryLoading] = useState(true);
  const [selectedHistoryId, setSelectedHistoryId] = useState<string>('');
  const [loadingMode, setLoadingMode] = useState<ProcNetMode | null>(null);
  const showSpinner = useDelayedLoading(loadingMode !== null);
  const [errorRaw, setErrorRaw] = useState<unknown>(null);

  const [procQuery, setProcQuery] = useState('');
  const [onlyWithPorts, setOnlyWithPortsState] = useState(
    () => preferences?.only_with_ports ?? false
  );
  const [onlyAnomalous, setOnlyAnomalousState] = useState(
    () => preferences?.only_anomalous ?? false
  );
  const [profileExpanded, setProfileExpanded] = useState(false);
  const [selectedTagId, setSelectedTagId] = useState<string | null>(null);
  const [portQuery, setPortQuery] = useState(() => initialPortFilter?.port ?? '');
  const [portStateFilter, setPortStateFilterState] = useState<PortStateFilter>(() =>
    initialPortFilter?.port ? 'all' : (preferences?.port_state_filter ?? 'all')
  );
  const [portPage, setPortPage] = useState(1);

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

  useEffect(() => {
    if (!initialPortFilter?.port) return;
    setPortQuery(initialPortFilter.port);
    setPortStateFilter('all');
    setPortPage(1);
  }, [initialPortFilter, setPortStateFilter]);
  const PORT_PAGE_SIZE = 50;

  const [selectedPid, setSelectedPid] = useState<number | null>(null);
  const [selectedExitedProc, setSelectedExitedProc] = useState<ProcessEntry | null>(null);
  const [pidHistoryStack, setPidHistoryStack] = useState<InspectorHistoryBackEntry[]>([]);
  const [filterProcByLinked, setFilterProcByLinked] = useState(false);
  const [filterPortByLinked, setFilterPortByLinked] = useState(false);
  const [scrollTarget, setScrollTarget] = useState<{
    pane: 'proc' | 'port' | 'both';
    pid: number;
    seq: number;
  } | null>(null);
  const [copiedPid, setCopiedPid] = useState<number | null>(null);
  const [viewLayout, setViewLayoutState] = useState<ProcNetLayoutMode>(
    () => preferences?.view_layout ?? 'split'
  );
  const [compactActivePane, setCompactActivePane] = useState<'proc' | 'port'>('proc');
  const [containerWidth, setContainerWidth] = useState(0);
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
  const [warningsExpanded, setWarningsExpanded] = useState(false);
  const [warningsDismissed, setWarningsDismissed] = useState(false);
  const [onlyUnknownPidPorts, setOnlyUnknownPidPortsState] = useState(
    () => preferences?.only_unknown_pid_ports ?? false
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
    if (preferences?.only_anomalous !== undefined)
      setOnlyAnomalousState(preferences.only_anomalous);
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
  const [helpPopoverOpen, setHelpPopoverOpen] = useState(false);
  const [focusedProcRowKey, setFocusedProcRowKey] = useState<string | null>(null);
  const [focusedPortId, setFocusedPortId] = useState<string | null>(null);

  const rootRef = useRef<HTMLDivElement | null>(null);
  const procSearchInputRef = useRef<HTMLInputElement | null>(null);
  const abortRef = useRef<AbortController | null>(null);
  const copiedTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const procRowRefs = useRef<Map<string, HTMLTableRowElement>>(new Map());
  const portRowRefs = useRef<Map<string, HTMLTableRowElement>>(new Map());
  const splitContainerRef = useRef<HTMLDivElement | null>(null);
  const splitDragRef = useRef<{
    pointerId: number;
    target: HTMLDivElement;
  } | null>(null);
  const rawProcessesRef = useRef<ProcessEntry[]>(rawProcesses);
  rawProcessesRef.current = rawProcesses;
  const selectedPidRef = useRef<number | null>(selectedPid);
  selectedPidRef.current = selectedPid;

  useEffect(() => {
    const el = rootRef.current;
    if (!el) return;
    const syncWidth = () => setContainerWidth(el.clientWidth);
    syncWidth();
    const ro = new ResizeObserver(syncWidth);
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const isCompactContainer = shouldUseCompactSinglePane(containerWidth);
  const effectiveLayout: ProcNetLayoutMode =
    isCompactContainer && viewLayout === 'split' ? compactActivePane : viewLayout;

  const endSplitDrag = useCallback(() => {
    const active = splitDragRef.current;
    if (!active) return;
    if (active.target.hasPointerCapture(active.pointerId)) {
      active.target.releasePointerCapture(active.pointerId);
    }
    splitDragRef.current = null;
    queuePreferencesPatch({ split_ratio: Math.round(splitRatioRef.current) }, true);
  }, [queuePreferencesPatch]);

  useEffect(() => {
    window.addEventListener('blur', endSplitDrag);
    return () => {
      window.removeEventListener('blur', endSplitDrag);
      endSplitDrag();
    };
  }, [endSplitDrag]);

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
  // Keep latest translator outside runCollect deps so locale switches do not re-trigger collection.
  const tRef = useRef(t);
  tRef.current = t;
  const isArchived = Boolean(site.archived_at);

  const error: AppError | null = useMemo(
    () => (errorRaw ? classifyError(errorRaw, locale) : null),
    [errorRaw, locale]
  );

  const { processes, ports, summary } = useMemo(
    () => correlateLocal(rawProcesses, rawPorts),
    [rawProcesses, rawPorts]
  );

  const compiledTagRules = useMemo(() => compileProcessTagRules(tagRules), [tagRules]);

  const { identByPid, hostAnalysis } = useMemo(() => {
    const { identifications, analysis } = analyzeProcessList(processes, meta?.os);
    const map = new Map<number, ProcessIdentification>();
    for (let i = 0; i < processes.length; i++) {
      map.set(processes[i].pid, identifications[i]);
    }
    return { identByPid: map, hostAnalysis: analysis };
  }, [meta?.os, processes]);

  const activeKeyFindingCategories = useMemo(
    () =>
      KEY_SIGNATURE_CATEGORIES.filter((cat) => {
        const list = hostAnalysis.keyFindings[cat];
        return Boolean(list && list.length > 0);
      }),
    [hostAnalysis.keyFindings]
  );

  const { tagsByPid, tagDetailsByPid } = useMemo(() => {
    const byPid = new Map<number, ProcessTagRule[]>();
    const detailsByPid = new Map<number, ProcessTagMatchDetail[]>();
    for (const proc of processes) {
      const details = matchProcessTagDetails(proc, compiledTagRules);
      if (details.length > 0) {
        detailsByPid.set(proc.pid, details);
        byPid.set(
          proc.pid,
          details.map((d) => d.rule)
        );
      }
    }
    return { tagsByPid: byPid, tagDetailsByPid: detailsByPid };
  }, [compiledTagRules, processes]);

  const anomalousCount = useMemo(
    () => countAnomalousProcesses(processes, identByPid, tagsByPid),
    [identByPid, processes, tagsByPid]
  );

  const effectiveOnlyAnomalous = onlyAnomalous && anomalousCount > 0;

  const historySeqRef = useRef(0);
  const viewVersionRef = useRef(0);

  const applyHistoryEntry = useCallback(
    (entry: ProcNetHistoryEntry, resetUnknownFilter = true) => {
      viewVersionRef.current++;
      setSelectedHistoryId(entry.id);
      const nextProcesses = entry.response?.processes ?? [];
      const { selectedPid: nextSelectedPid, resetLinkedFilters } = resolveSelectedPidForSnapshot(
        selectedPidRef.current,
        rawProcessesRef.current,
        nextProcesses
      );
      if (nextSelectedPid !== selectedPidRef.current) {
        setSelectedPid(nextSelectedPid);
      }
      if (resetLinkedFilters) {
        setFilterProcByLinked(false);
        setFilterPortByLinked(false);
      }
      setSelectedExitedProc(null);
      setPidHistoryStack([]);
      setWarningsExpanded(false);
      setWarningsDismissed(false);
      if (resetUnknownFilter) {
        setOnlyUnknownPidPorts(false);
      }
      setScrollTarget(null);
      if (entry.response) {
        setRawProcesses(nextProcesses);
        setRawPorts(entry.response.ports ?? []);
        setMeta({
          os: entry.response.os || entry.os_name || '',
          backend: entry.response.backend || entry.backend || '',
          durationMs: entry.response.duration_ms ?? entry.duration_ms,
          truncated: Boolean(entry.response.truncated),
          warnings: entry.response.warnings ?? [],
        });
        setErrorRaw(null);
      } else {
        setRawProcesses([]);
        setRawPorts([]);
        setMeta(null);
        setErrorRaw(entry.error_message || 'procnet_failed');
      }
    },
    [setOnlyUnknownPidPorts]
  );

  const loadHistory = useCallback(
    async (selectLatest = false): Promise<ProcNetHistoryEntry[] | null> => {
      const seq = ++historySeqRef.current;
      const viewVersionAtStart = viewVersionRef.current;
      try {
        const res = await api.listSiteProcNetHistory(site.id);
        if (seq !== historySeqRef.current) return null;
        const list = res.entries ?? [];
        setHistory(list);
        if (selectLatest && list.length > 0 && viewVersionRef.current === viewVersionAtStart) {
          applyHistoryEntry(list[0], false);
        }
        return list;
      } catch {
        // non-blocking history fetch
        return seq === historySeqRef.current ? [] : null;
      } finally {
        if (seq === historySeqRef.current) {
          setHistoryLoading(false);
        }
      }
    },
    [applyHistoryEntry, site.id]
  );

  const runCollect = useCallback(
    async (mode: ProcNetMode, silentToast = false) => {
      if (offlineCachedMode) return;
      abortRef.current?.abort();
      const ctrl = new AbortController();
      abortRef.current = ctrl;
      const collectViewVersion = ++viewVersionRef.current;
      setLoadingMode(mode);
      setErrorRaw(null);
      try {
        const resp = await api.collectSiteProcNet(site.id, { mode }, ctrl.signal);
        if (abortRef.current !== ctrl || ctrl.signal.aborted) return;
        if (mode === 'all' || mode === 'proc') {
          setRawProcesses(resp.processes ?? []);
        }
        if (mode === 'all' || mode === 'net') {
          setRawPorts(resp.ports ?? []);
        }
        setMeta((prev) => ({
          os: resp.os || prev?.os || '',
          backend: resp.backend || prev?.backend || '',
          durationMs: resp.duration_ms,
          truncated: Boolean(resp.truncated),
          warnings: resp.warnings ?? [],
        }));
        void loadHistory(false).then((list) => {
          if (list?.[0] && viewVersionRef.current === collectViewVersion) {
            setSelectedHistoryId(list[0].id);
          }
        });
        if (!silentToast) {
          if (mode === 'proc') {
            pushToast(
              tRef.current('procnet.toast_proc_refreshed', {
                procs: resp.processes?.length ?? 0,
                ms: resp.duration_ms,
              }),
              'success'
            );
          } else if (mode === 'net') {
            pushToast(
              tRef.current('procnet.toast_net_refreshed', {
                ports: resp.ports?.length ?? 0,
                ms: resp.duration_ms,
              }),
              'success'
            );
          } else {
            pushToast(
              tRef.current('procnet.toast_refreshed', {
                procs: resp.summary.process_count,
                ports: resp.summary.port_count,
                ms: resp.duration_ms,
              }),
              'success'
            );
          }
        }
      } catch (err) {
        if (abortRef.current !== ctrl || ctrl.signal.aborted) return;
        if (err instanceof DOMException && err.name === 'AbortError') return;
        setErrorRaw(err);
        void loadHistory(false);
      } finally {
        if (abortRef.current === ctrl) {
          abortRef.current = null;
          setLoadingMode(null);
        }
      }
    },
    [loadHistory, offlineCachedMode, site.id]
  );

  useEffect(() => {
    let cancelled = false;
    const seqRef = historySeqRef;
    const versionRef = viewVersionRef;
    seqRef.current++;
    versionRef.current++;
    const initialViewVersion = versionRef.current;
    setHistory([]);
    setSelectedHistoryId('');
    setHistoryLoading(true);
    if (isArchived && !offlineCachedMode) {
      setHistoryLoading(false);
      return;
    }
    void loadHistory(true).then((list) => {
      if (cancelled || list === null) return;
      if (
        !offlineCachedMode &&
        !isArchived &&
        list.length === 0 &&
        versionRef.current === initialViewVersion
      ) {
        void runCollect('all', true);
      }
    });
    return () => {
      cancelled = true;
      seqRef.current++;
      versionRef.current++;
      abortRef.current?.abort();
    };
  }, [isArchived, loadHistory, offlineCachedMode, runCollect]);

  const baseFilteredProcesses = useMemo(() => {
    const q = procQuery.trim().toLowerCase();
    return processes.filter((p) => {
      if (filterProcByLinked && selectedPid !== null && p.pid !== selectedPid) return false;
      if (onlyWithPorts && p.port_count <= 0) return false;
      const ident = identByPid.get(p.pid);
      const tags = tagsByPid.get(p.pid) ?? [];
      if (effectiveOnlyAnomalous && !isAnomalousProcess(ident, tags)) return false;
      if (!q) return true;
      const sig = ident?.signature;
      const sigMatchesQuery = sig
        ? sig.name.toLowerCase().includes(q) ||
          (sig.nameEn?.toLowerCase().includes(q) ?? false) ||
          sig.vendor.toLowerCase().includes(q) ||
          (sig.vendorEn?.toLowerCase().includes(q) ?? false) ||
          localizedCategoryLabel(sig.cat, locale).toLowerCase().includes(q)
        : false;
      const cmdKwMatchesQuery =
        ident?.cmdKeywords.some(
          (kw) =>
            kw.name.toLowerCase().includes(q) || (kw.nameEn?.toLowerCase().includes(q) ?? false)
        ) ?? false;
      const heuristicMatchesQuery =
        ident?.heuristics.some((flag) =>
          formatProcessHeuristic(flag, t).toLowerCase().includes(q)
        ) ?? false;
      return (
        String(p.pid).includes(q) ||
        p.name.toLowerCase().includes(q) ||
        (p.user && p.user.toLowerCase().includes(q)) ||
        (p.command && p.command.toLowerCase().includes(q)) ||
        sigMatchesQuery ||
        cmdKwMatchesQuery ||
        heuristicMatchesQuery ||
        tags.some(
          (tag) =>
            tag.label.toLowerCase().includes(q) ||
            formatProcessTagRuleLabel(tag, t).toLowerCase().includes(q)
        )
      );
    });
  }, [
    effectiveOnlyAnomalous,
    filterProcByLinked,
    identByPid,
    locale,
    onlyWithPorts,
    procQuery,
    processes,
    selectedPid,
    t,
    tagsByPid,
  ]);

  const previousHistoryEntry = useMemo(() => {
    if (history.length < 2) return null;
    const currentIdx = selectedHistoryId
      ? history.findIndex((item) => item.id === selectedHistoryId)
      : 0;
    const startIdx = currentIdx >= 0 ? currentIdx + 1 : 1;
    for (let i = startIdx; i < history.length; i++) {
      if (history[i].response) return history[i];
    }
    return null;
  }, [history, selectedHistoryId]);

  const effectiveCompareWithPrevious = compareWithPrevious && Boolean(previousHistoryEntry);

  const snapshotDiff = useMemo(() => {
    if (!effectiveCompareWithPrevious || !previousHistoryEntry?.response) return null;
    return computeSnapshotDiff(
      processes,
      ports,
      previousHistoryEntry.response.processes ?? [],
      previousHistoryEntry.response.ports ?? []
    );
  }, [effectiveCompareWithPrevious, ports, previousHistoryEntry, processes]);

  const diffScopedBaseProcesses = useMemo(() => {
    if (snapshotDiff && diffOnlyChanges) {
      return baseFilteredProcesses.filter((p) => snapshotDiff.addedProcessPids.has(p.pid));
    }
    return baseFilteredProcesses;
  }, [baseFilteredProcesses, diffOnlyChanges, snapshotDiff]);

  const tagHitCounts = useMemo(() => {
    const counts = new Map<string, { rule: ProcessTagRule; count: number }>();
    for (const proc of diffScopedBaseProcesses) {
      const matched = tagsByPid.get(proc.pid);
      if (!matched) continue;
      for (const rule of matched) {
        const prev = counts.get(rule.id);
        if (prev) prev.count++;
        else counts.set(rule.id, { rule, count: 1 });
      }
    }
    return compiledTagRules
      .map((entry) => counts.get(entry.rule.id))
      .filter((item): item is { rule: ProcessTagRule; count: number } => Boolean(item));
  }, [compiledTagRules, diffScopedBaseProcesses, tagsByPid]);

  const activeSelectedTagId = useMemo(
    () =>
      selectedTagId && tagHitCounts.some((item) => item.rule.id === selectedTagId)
        ? selectedTagId
        : null,
    [selectedTagId, tagHitCounts]
  );

  const filteredProcesses = useMemo(() => {
    const subset = activeSelectedTagId
      ? diffScopedBaseProcesses.filter((p) => {
          const tags = tagsByPid.get(p.pid);
          return Boolean(tags && tags.some((tag) => tag.id === activeSelectedTagId));
        })
      : diffScopedBaseProcesses;
    return sortProcesses(subset, {
      sortKey: procSortKey,
      sortDir: procSortDir,
      identByPid,
      tagsByPid,
    });
  }, [
    activeSelectedTagId,
    diffScopedBaseProcesses,
    identByPid,
    procSortDir,
    procSortKey,
    tagsByPid,
  ]);

  const visibleExitedProcesses = useMemo(() => {
    if (!snapshotDiff) return [];
    const q = procQuery.trim().toLowerCase();
    return snapshotDiff.exitedProcesses.filter((p) => {
      if (filterProcByLinked && selectedPid !== null && p.pid !== selectedPid) return false;
      if (!q) return true;
      return (
        String(p.pid).includes(q) ||
        p.name.toLowerCase().includes(q) ||
        (p.user && p.user.toLowerCase().includes(q)) ||
        (p.command && p.command.toLowerCase().includes(q))
      );
    });
  }, [filterProcByLinked, procQuery, selectedPid, snapshotDiff]);

  const siteEndpointPort = useMemo(() => {
    const raw = site.endpoint?.trim();
    if (!raw) return null;
    try {
      const parsed = new URL(raw);
      if (parsed.port) {
        const n = Number(parsed.port);
        return Number.isFinite(n) && n > 0 ? n : null;
      }
      if (parsed.protocol === 'https:' || parsed.protocol === 'wss:') return 443;
      if (parsed.protocol === 'http:' || parsed.protocol === 'ws:') return 80;
    } catch {
      return null;
    }
    return null;
  }, [site.endpoint]);

  const unknownPidPortCount = useMemo(
    () => ports.reduce((acc, pt) => (pt.pid <= 0 ? acc + 1 : acc), 0),
    [ports]
  );

  const effectiveOnlyUnknownPidPorts = onlyUnknownPidPorts && unknownPidPortCount > 0;

  const diffScopedPorts = useMemo(() => {
    const q = portQuery.trim().toLowerCase();
    const matched = ports.filter((pt) => {
      if (effectiveOnlyUnknownPidPorts && pt.pid > 0) return false;
      if (filterPortByLinked && selectedPid !== null && pt.pid !== selectedPid) return false;
      if (!q) return true;
      return (
        String(pt.local_port).includes(q) ||
        String(pt.remote_port || '').includes(q) ||
        String(pt.pid || '').includes(q) ||
        pt.protocol.toLowerCase().includes(q) ||
        pt.local_addr.toLowerCase().includes(q) ||
        (pt.remote_addr && pt.remote_addr.toLowerCase().includes(q)) ||
        pt.state.toLowerCase().includes(q) ||
        (pt.process && pt.process.toLowerCase().includes(q))
      );
    });
    return snapshotDiff && diffOnlyChanges
      ? matched.filter((pt) => snapshotDiff.addedPortKeys.has(portDiffKey(pt)))
      : matched;
  }, [
    diffOnlyChanges,
    effectiveOnlyUnknownPidPorts,
    filterPortByLinked,
    portQuery,
    ports,
    selectedPid,
    snapshotDiff,
  ]);

  const diffScopedExitedPorts = useMemo(() => {
    if (!snapshotDiff) return [];
    const q = portQuery.trim().toLowerCase();
    return snapshotDiff.exitedPorts.filter((pt) => {
      if (effectiveOnlyUnknownPidPorts && pt.pid > 0) return false;
      if (filterPortByLinked && selectedPid !== null && pt.pid !== selectedPid) return false;
      if (!q) return true;
      return (
        String(pt.local_port).includes(q) ||
        String(pt.remote_port || '').includes(q) ||
        String(pt.pid || '').includes(q) ||
        pt.protocol.toLowerCase().includes(q) ||
        pt.local_addr.toLowerCase().includes(q) ||
        (pt.remote_addr && pt.remote_addr.toLowerCase().includes(q)) ||
        pt.state.toLowerCase().includes(q) ||
        (pt.process && pt.process.toLowerCase().includes(q))
      );
    });
  }, [effectiveOnlyUnknownPidPorts, filterPortByLinked, portQuery, selectedPid, snapshotDiff]);

  const portStateCounts = useMemo(() => {
    let listening = 0;
    let established = 0;
    for (const pt of diffScopedPorts) {
      if (pt.state === 'LISTEN') listening++;
      else if (pt.state === 'ESTABLISHED') established++;
    }
    for (const pt of diffScopedExitedPorts) {
      if (pt.state === 'LISTEN') listening++;
      else if (pt.state === 'ESTABLISHED') established++;
    }
    return {
      all: diffScopedPorts.length + diffScopedExitedPorts.length,
      LISTEN: listening,
      ESTABLISHED: established,
    };
  }, [diffScopedExitedPorts, diffScopedPorts]);

  const filteredPorts = useMemo(() => {
    const matched =
      portStateFilter === 'all'
        ? diffScopedPorts
        : diffScopedPorts.filter((pt) => pt.state === portStateFilter);
    return sortPorts(matched, portSortKey, portSortDir, siteEndpointPort);
  }, [diffScopedPorts, portSortDir, portSortKey, portStateFilter, siteEndpointPort]);

  const visibleExitedPorts = useMemo(
    () =>
      portStateFilter === 'all'
        ? diffScopedExitedPorts
        : diffScopedExitedPorts.filter((pt) => pt.state === portStateFilter),
    [diffScopedExitedPorts, portStateFilter]
  );

  const linkedPortsForSelected = useMemo(() => {
    if (selectedPid === null) return [];
    return ports.filter((pt) => pt.pid === selectedPid);
  }, [ports, selectedPid]);

  const linkedProcForSelected = useMemo(() => {
    if (selectedPid === null) return null;
    return processes.find((p) => p.pid === selectedPid) ?? null;
  }, [processes, selectedPid]);

  const exitedIdentAndTags = useMemo(() => {
    if (!selectedExitedProc) {
      return {
        ident: undefined,
        tags: [] as ProcessTagRule[],
        details: [] as ProcessTagMatchDetail[],
      };
    }
    const { identifications } = analyzeProcessList([selectedExitedProc], meta?.os);
    const details = matchProcessTagDetails(selectedExitedProc, compiledTagRules);
    return {
      ident: identifications[0],
      tags: details.map((d) => d.rule),
      details,
    };
  }, [compiledTagRules, meta?.os, selectedExitedProc]);

  const procTableItems = useMemo(() => {
    type ProcRowItem =
      | { kind: 'active'; rowKey: string; proc: ProcessEntry }
      | { kind: 'exited'; rowKey: string; proc: ProcessEntry };
    if (!snapshotDiff || visibleExitedProcesses.length === 0) {
      return filteredProcesses.map((proc): ProcRowItem => ({
        kind: 'active',
        rowKey: `a:${proc.pid}`,
        proc,
      }));
    }
    const added: ProcRowItem[] = [];
    const rest: ProcRowItem[] = [];
    for (const proc of filteredProcesses) {
      const item: ProcRowItem = { kind: 'active', rowKey: `a:${proc.pid}`, proc };
      if (snapshotDiff.addedProcessPids.has(proc.pid)) added.push(item);
      else rest.push(item);
    }
    const exited: ProcRowItem[] = visibleExitedProcesses.map((proc) => ({
      kind: 'exited',
      rowKey: `e:${proc.pid}:${proc.name}`,
      proc,
    }));
    return [...added, ...exited, ...rest];
  }, [filteredProcesses, snapshotDiff, visibleExitedProcesses]);

  const selectedLineage = useMemo(
    () =>
      selectedPid !== null
        ? resolveProcessLineage(selectedPid, processes)
        : { parent: null, children: [] },
    [processes, selectedPid]
  );

  const totalPortPages = Math.max(1, Math.ceil(filteredPorts.length / PORT_PAGE_SIZE));
  const safePortPage = Math.min(portPage, totalPortPages);
  const visiblePorts = useMemo(
    () => filteredPorts.slice((safePortPage - 1) * PORT_PAGE_SIZE, safePortPage * PORT_PAGE_SIZE),
    [filteredPorts, safePortPage]
  );

  useEffect(() => {
    setPortPage(1);
  }, [portQuery, portStateFilter, filterPortByLinked, selectedPid]);

  useEffect(() => {
    if (selectedPid === null) return;
    let raf2 = 0;
    const raf1 = window.requestAnimationFrame(() => {
      raf2 = window.requestAnimationFrame(() => {
        procRowRefs.current
          .get(`a:${selectedPid}`)
          ?.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
      });
    });
    return () => {
      window.cancelAnimationFrame(raf1);
      if (raf2) window.cancelAnimationFrame(raf2);
    };
  }, [selectedPid]);

  useEffect(() => {
    if (selectedPid === null) return;
    if (effectiveLayout === 'port') {
      setScrollTarget((prev) => ({ pane: 'port', pid: selectedPid, seq: (prev?.seq ?? 0) + 1 }));
    } else if (effectiveLayout === 'proc') {
      setScrollTarget((prev) => ({ pane: 'proc', pid: selectedPid, seq: (prev?.seq ?? 0) + 1 }));
    }
  }, [effectiveLayout, selectedPid]);

  useEffect(() => {
    if (!scrollTarget) return;
    let raf2 = 0;
    const raf1 = window.requestAnimationFrame(() => {
      raf2 = window.requestAnimationFrame(() => {
        if (scrollTarget.pane === 'proc' || scrollTarget.pane === 'both') {
          const el = procRowRefs.current.get(`a:${scrollTarget.pid}`);
          el?.scrollIntoView({ behavior: 'smooth', block: 'center' });
        }
        if (scrollTarget.pane === 'port' || scrollTarget.pane === 'both') {
          const idx = filteredPorts.findIndex((pt) => pt.pid === scrollTarget.pid);
          if (idx >= 0) {
            const targetPage = Math.floor(idx / PORT_PAGE_SIZE) + 1;
            if (targetPage !== safePortPage) {
              setPortPage(targetPage);
              return;
            }
            const firstPort = filteredPorts[idx];
            const el = portRowRefs.current.get(firstPort.id);
            el?.scrollIntoView({ behavior: 'smooth', block: 'center' });
          }
        }
      });
    });
    return () => {
      window.cancelAnimationFrame(raf1);
      if (raf2) window.cancelAnimationFrame(raf2);
    };
  }, [filteredPorts, filteredProcesses, safePortPage, scrollTarget]);

  const handleSelectProcess = useCallback(
    (pid: number, forceJumpToPorts = false) => {
      setSelectedExitedProc(null);
      setPidHistoryStack([]);
      if (!forceJumpToPorts && selectedPid === pid) {
        setSelectedPid(null);
        setFilterProcByLinked(false);
        setFilterPortByLinked(false);
        return;
      }
      setSelectedPid(pid);
      setFocusedProcRowKey(`a:${pid}`);
      if (forceJumpToPorts) {
        if (isCompactContainer) {
          setCompactActivePane('port');
        } else if (viewLayout === 'proc') {
          setViewLayout('split');
        }
        setPortQuery('');
        setPortStateFilter('all');
        setOnlyUnknownPidPorts(false);
        setFilterPortByLinked(false);
      }
      setScrollTarget((prev) => ({ pane: 'port', pid, seq: (prev?.seq ?? 0) + 1 }));
    },
    [
      isCompactContainer,
      selectedPid,
      setOnlyUnknownPidPorts,
      setPortStateFilter,
      setViewLayout,
      viewLayout,
    ]
  );

  const handleSelectExitedProcess = useCallback((proc: ProcessEntry) => {
    setSelectedPid(null);
    setPidHistoryStack([]);
    setFilterProcByLinked(false);
    setFilterPortByLinked(false);
    setFocusedProcRowKey(`e:${proc.pid}:${proc.name}`);
    setSelectedExitedProc((prev) =>
      prev && prev.pid === proc.pid && prev.name === proc.name ? null : proc
    );
  }, []);

  const handleSelectPort = useCallback(
    (pid: number, forceJumpToProc = false) => {
      if (pid <= 0) return;
      setSelectedExitedProc(null);
      setPidHistoryStack([]);
      if (!forceJumpToProc && selectedPid === pid) {
        setSelectedPid(null);
        setFilterProcByLinked(false);
        setFilterPortByLinked(false);
        return;
      }
      setSelectedPid(pid);
      if (forceJumpToProc) {
        if (isCompactContainer) {
          setCompactActivePane('proc');
        } else if (viewLayout === 'port') {
          setViewLayout('split');
        }
        setProcQuery('');
        setOnlyWithPorts(false);
        setOnlyAnomalous(false);
        setSelectedTagId(null);
        setFilterProcByLinked(false);
      }
      setScrollTarget((prev) => ({ pane: 'proc', pid, seq: (prev?.seq ?? 0) + 1 }));
    },
    [isCompactContainer, selectedPid, setOnlyAnomalous, setOnlyWithPorts, setViewLayout, viewLayout]
  );

  const handleJumpToProcessPid = useCallback(
    (pid: number) => {
      if (pid <= 0) return;
      setSelectedExitedProc(null);
      if (selectedPid !== null && selectedPid !== pid) {
        const prevProc = processes.find((p) => p.pid === selectedPid);
        setPidHistoryStack((prev) => [
          ...prev.slice(-9),
          { pid: selectedPid, name: prevProc?.name ?? '' },
        ]);
      }
      if (isCompactContainer) {
        setCompactActivePane('proc');
      } else if (viewLayout === 'port') {
        setViewLayout('split');
      }
      if (!filteredProcesses.some((p) => p.pid === pid)) {
        const hadActiveFilters = Boolean(
          procQuery ||
          onlyWithPorts ||
          effectiveOnlyAnomalous ||
          activeSelectedTagId ||
          filterProcByLinked ||
          diffOnlyChanges
        );
        setProcQuery('');
        setOnlyWithPorts(false);
        setOnlyAnomalous(false);
        setSelectedTagId(null);
        setFilterProcByLinked(false);
        setDiffOnlyChanges(false);
        if (hadActiveFilters) {
          pushToast(tRef.current('procnet.jump_cleared_filters_toast', { pid }), 'info');
        }
      }
      setSelectedPid(pid);
      setFocusedProcRowKey(`a:${pid}`);
      setScrollTarget((prev) => ({ pane: 'both', pid, seq: (prev?.seq ?? 0) + 1 }));
    },
    [
      activeSelectedTagId,
      diffOnlyChanges,
      effectiveOnlyAnomalous,
      filterProcByLinked,
      filteredProcesses,
      isCompactContainer,
      onlyWithPorts,
      procQuery,
      processes,
      selectedPid,
      setDiffOnlyChanges,
      setOnlyAnomalous,
      setOnlyWithPorts,
      setViewLayout,
      viewLayout,
    ]
  );

  const handleJumpBack = useCallback(() => {
    setPidHistoryStack((prev) => {
      if (prev.length === 0) return prev;
      const last = prev[prev.length - 1];
      setSelectedPid(last.pid);
      setFocusedProcRowKey(`a:${last.pid}`);
      setScrollTarget((curr) => ({ pane: 'both', pid: last.pid, seq: (curr?.seq ?? 0) + 1 }));
      return prev.slice(0, -1);
    });
  }, []);

  const clearLink = useCallback(() => {
    setSelectedPid(null);
    setSelectedExitedProc(null);
    setPidHistoryStack([]);
    setFilterProcByLinked(false);
    setFilterPortByLinked(false);
  }, []);

  useEffect(() => {
    const onKeyDown = (ev: KeyboardEvent) => {
      if (!isActiveRef.current) return;
      const target = ev.target;
      const isEditable =
        target instanceof HTMLElement &&
        (target.tagName === 'INPUT' ||
          target.tagName === 'TEXTAREA' ||
          target.tagName === 'SELECT' ||
          target.isContentEditable);

      if (ev.key === 'Escape') {
        if (
          target instanceof HTMLElement &&
          (target.tagName === 'SELECT' || target.tagName === 'TEXTAREA')
        ) {
          return;
        }
        if (helpPopoverOpen) {
          ev.preventDefault();
          setHelpPopoverOpen(false);
        } else if (profileExpanded) {
          ev.preventDefault();
          setProfileExpanded(false);
        } else if (selectedPid !== null || selectedExitedProc !== null) {
          ev.preventDefault();
          clearLink();
        }
        return;
      }

      if (isEditable || ev.metaKey || ev.ctrlKey || ev.altKey) return;

      if (ev.key === '/') {
        ev.preventDefault();
        if (isCompactContainer) setCompactActivePane('proc');
        else if (viewLayout === 'port') setViewLayout('split');
        procSearchInputRef.current?.focus();
      } else if (ev.key === 'a' && anomalousCount > 0) {
        ev.preventDefault();
        setOnlyAnomalous((v) => !v);
      } else if (ev.key === 'c' && previousHistoryEntry) {
        ev.preventDefault();
        setCompareWithPrevious((v) => !v);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [
    anomalousCount,
    clearLink,
    helpPopoverOpen,
    isActiveRef,
    isCompactContainer,
    previousHistoryEntry,
    profileExpanded,
    selectedExitedProc,
    selectedPid,
    setCompareWithPrevious,
    setOnlyAnomalous,
    setViewLayout,
    viewLayout,
  ]);

  useEffect(() => {
    return () => {
      if (copiedTimerRef.current !== null) {
        clearTimeout(copiedTimerRef.current);
      }
    };
  }, []);

  const handleCopyCommand = useCallback(
    async (proc: ProcessEntry) => {
      const fullCommand = proc.command?.trim() || '';
      if (!fullCommand) return;
      const ok = await copyText(fullCommand);
      if (!ok) {
        pushToast(t('procnet.toast_copy_failed'), 'error');
        return;
      }
      setCopiedPid(proc.pid);
      if (copiedTimerRef.current !== null) {
        clearTimeout(copiedTimerRef.current);
      }
      copiedTimerRef.current = setTimeout(() => {
        copiedTimerRef.current = null;
        setCopiedPid((prev) => (prev === proc.pid ? null : prev));
      }, 1500);
      pushToast(t('procnet.toast_copied_command', { pid: proc.pid }), 'success');
    },
    [t]
  );

  if (isArchived && !offlineCachedMode) {
    return (
      <EmptyState
        size="page"
        picture={<DiagnosticsWireframe accent={false} locked />}
        title={t('empty.locked_archived', { tool: t('nav.procnet') })}
        description={t('empty.locked_archived_desc')}
        actions={buildEmptyActions(
          onOpenSettings && {
            label: t('empty.open_site_settings'),
            onClick: onOpenSettings,
            variant: 'primary',
          },
          onBackToDiagnostics && {
            label: t('empty.back_to_diagnostics'),
            onClick: onBackToDiagnostics,
            variant: 'ghost',
          }
        )}
      />
    );
  }

  if (offlineCachedMode && !historyLoading && history.length === 0) {
    return (
      <EmptyState
        size="page"
        data-testid="procnet-cached-empty"
        icon={{ name: 'offline', tone: 'accent' }}
        title={t('procnet.cached_empty_title')}
        description={t('procnet.cached_empty_desc')}
        actions={
          onReconnect
            ? [
                {
                  label: t('ws.reconnect'),
                  onClick: onReconnect,
                  variant: 'secondary',
                  icon: RefreshIcon,
                  busy: reconnecting,
                },
              ]
            : undefined
        }
      />
    );
  }

  const initialLoading =
    (historyLoading && meta === null) || (loadingMode === 'all' && meta === null);

  const rovingProcRowKey =
    focusedProcRowKey !== null && procTableItems.some((item) => item.rowKey === focusedProcRowKey)
      ? focusedProcRowKey
      : (procTableItems[0]?.rowKey ?? null);
  const rovingPortId =
    focusedPortId !== null && visiblePorts.some((pt) => pt.id === focusedPortId)
      ? focusedPortId
      : (visiblePorts[0]?.id ?? null);
  const totalShownProcesses = filteredProcesses.length + visibleExitedProcesses.length;
  const totalShownPorts = filteredPorts.length + visibleExitedPorts.length;
  const activeInspectorPid = selectedPid ?? selectedExitedProc?.pid ?? null;

  const metaSummaryText = meta
    ? [
        `${meta.os || '-'} / ${meta.backend || '-'}`,
        `${meta.durationMs} ms`,
        summary.correlated_pid_count > 0
          ? `${t('procnet.summary_correlated')} ${summary.correlated_pid_count}`
          : '',
      ]
        .filter(Boolean)
        .join(' · ')
    : '';

  return (
    <div
      ref={rootRef}
      className="@container flex min-h-0 flex-1 flex-col gap-3 overflow-hidden"
      data-testid="procnet-view"
    >
      <ToolPageHeader
        icon={CpuIcon}
        title={t('procnet.title')}
        subtitle={t('procnet.subtitle')}
        badges={
          <>
            {processes.length > 0 && (
              <HostRecognitionPopover
                hostAnalysis={hostAnalysis}
                activeKeyFindingCategories={activeKeyFindingCategories}
                metaSummary={metaSummaryText}
                profileOpen={profileExpanded}
                helpOpen={helpPopoverOpen}
                locale={locale}
                t={t}
                onProfileOpenChange={setProfileExpanded}
                onHelpOpenChange={setHelpPopoverOpen}
                onSelectSoftware={(processName) => {
                  const next = buildSoftwareDrilldownFilterReset(processName);
                  setOnlyWithPorts(next.onlyWithPorts);
                  setOnlyAnomalous(next.onlyAnomalous);
                  setSelectedTagId(next.selectedTagId);
                  setFilterProcByLinked(next.filterProcByLinked);
                  setProcQuery(next.procQuery);
                  if (isCompactContainer) {
                    setCompactActivePane('proc');
                  } else if (viewLayout === 'port') {
                    setViewLayout('split');
                  }
                }}
                onOpenTagSettings={onOpenTagSettings}
              />
            )}
            {meta && meta.warnings.length > 0 && warningsDismissed && (
              <Button
                type="button"
                size="xs"
                variant="outline"
                data-testid="procnet-warnings-reopen-btn"
                onClick={() => setWarningsDismissed(false)}
                className="shrink-0 border-status-warn/40 bg-status-warn/10 whitespace-nowrap text-amber-800 hover:bg-status-warn/15 dark:text-amber-300"
              >
                <HugeiconsIcon icon={Alert02Icon} size={11} strokeWidth={2} />
                <span>{t('procnet.warn_reopen_badge', { count: meta.warnings.length })}</span>
              </Button>
            )}
          </>
        }
        actions={
          <>
            <SegmentedControl
              aria-label={t('procnet.layout_aria')}
              data-testid="procnet-layout-switcher"
              value={effectiveLayout}
              onValueChange={(mode) => {
                if (isCompactContainer && (mode === 'proc' || mode === 'port')) {
                  setCompactActivePane(mode);
                } else {
                  setViewLayout(mode);
                }
              }}
              size="xs"
            >
              {(
                (isCompactContainer
                  ? ['proc', 'port']
                  : ['split', 'proc', 'port']) as ProcNetLayoutMode[]
              ).map((mode) => (
                <SegmentedControlItem
                  key={mode}
                  value={mode}
                  data-testid={`procnet-layout-${mode}-btn`}
                >
                  {mode === 'split'
                    ? t('procnet.layout_split')
                    : mode === 'proc'
                      ? t('procnet.layout_procs')
                      : t('procnet.layout_ports')}
                </SegmentedControlItem>
              ))}
            </SegmentedControl>
            {history.length > 0 && (
              <div className="flex items-center gap-2" data-testid="procnet-history-bar">
                <NativeSelect
                  size="sm"
                  aria-label={t('procnet.history_title')}
                  data-testid="procnet-history-select"
                  className="max-w-[210px]"
                  value={selectedHistoryId}
                  onChange={(e) => {
                    const found = history.find((item) => item.id === e.target.value);
                    if (found) applyHistoryEntry(found);
                  }}
                >
                  {history.map((item) => (
                    <NativeSelectOption key={item.id} value={item.id}>
                      {item.error_message
                        ? t('procnet.history_error_item', {
                            time: formatCompactSnapshotTime(item.created_at),
                          })
                        : t('procnet.history_item_compact', {
                            time: formatCompactSnapshotTime(item.created_at),
                            procs: item.process_count,
                            ports: item.port_count,
                          })}
                    </NativeSelectOption>
                  ))}
                </NativeSelect>
                {previousHistoryEntry && (
                  <TooltipLabel
                    content={`${t('procnet.diff_compare_tooltip', {
                      time: formatLocalDateTime(previousHistoryEntry.created_at),
                    })} (C)`}
                  >
                    <Button
                      type="button"
                      size="sm"
                      variant="outline"
                      aria-pressed={effectiveCompareWithPrevious}
                      data-testid="procnet-diff-toggle-btn"
                      className={cn(
                        'shrink-0 whitespace-nowrap',
                        effectiveCompareWithPrevious &&
                          'border-primary/50 bg-primary/12 font-semibold text-sky-800 hover:bg-primary/15 dark:text-sky-300'
                      )}
                      onClick={() => setCompareWithPrevious((v) => !v)}
                    >
                      <span>{t('procnet.diff_compare')}</span>
                    </Button>
                  </TooltipLabel>
                )}
              </div>
            )}
            <TooltipLabel content={offlineCachedMode ? t('procnet.offline') : ''}>
              <span className="inline-flex">
                <Button
                  type="button"
                  size="sm"
                  variant={offlineCachedMode ? 'ghost' : 'default'}
                  disabled={offlineCachedMode || loadingMode !== null}
                  onClick={() => void runCollect('all')}
                  data-testid="procnet-refresh-all-btn"
                  className={cn(
                    'shrink-0 whitespace-nowrap',
                    offlineCachedMode && 'border border-border/60 disabled:opacity-45'
                  )}
                >
                  {showSpinner && loadingMode === 'all' ? (
                    <Spinner className="size-3.5" />
                  ) : (
                    <HugeiconsIcon icon={RefreshIcon} size={14} strokeWidth={2} />
                  )}
                  <span>
                    {loadingMode === 'all' ? t('procnet.scanning') : t('procnet.refresh_all')}
                  </span>
                </Button>
              </span>
            </TooltipLabel>
          </>
        }
      />

      {error && (
        <div className="shrink-0">
          <ErrorFeedbackPanel error={error} />
        </div>
      )}

      {initialLoading ? (
        <div
          className="flex min-h-0 flex-1 flex-col gap-3 overflow-hidden"
          data-testid="procnet-skeleton"
        >
          <div className="grid min-h-0 flex-1 grid-cols-1 grid-rows-2 gap-3 @[960px]:grid-cols-2 @[960px]:grid-rows-1">
            <Skeleton className="h-full min-h-0 w-full rounded-lg" />
            <Skeleton className="h-full min-h-0 w-full rounded-lg" />
          </div>
        </div>
      ) : (
        <>
          {snapshotDiff && previousHistoryEntry && (
            <div
              className="flex shrink-0 flex-wrap items-center justify-between gap-2 rounded-lg border border-primary/30 bg-primary/5 px-3 py-1 text-xs"
              data-testid="procnet-diff-banner"
            >
              <span className="font-mono text-foreground">
                {t('procnet.diff_banner', {
                  time: formatLocalDateTime(previousHistoryEntry.created_at),
                  addedProcs: snapshotDiff.addedProcessPids.size,
                  exitedProcs: snapshotDiff.exitedProcesses.length,
                  addedPorts: snapshotDiff.addedPortKeys.size,
                  exitedPorts: snapshotDiff.exitedPorts.length,
                })}
              </span>
              <Button
                type="button"
                size="xs"
                variant="ghost"
                aria-pressed={diffOnlyChanges}
                data-testid="procnet-diff-only-changes-btn"
                className={cn(
                  'shrink-0 whitespace-nowrap',
                  diffOnlyChanges &&
                    'border border-primary/50 bg-primary/12 font-semibold text-sky-800 hover:bg-primary/15 dark:text-sky-300'
                )}
                onClick={() => setDiffOnlyChanges((v) => !v)}
              >
                {t('procnet.diff_only_changes')}
              </Button>
            </div>
          )}

          {meta?.truncated && (
            <Alert className="shrink-0 py-2">
              <HugeiconsIcon icon={Alert02Icon} size={15} strokeWidth={2} />
              <AlertDescription>{t('procnet.truncated_banner')}</AlertDescription>
            </Alert>
          )}

          {meta &&
            meta.warnings.length > 0 &&
            !warningsDismissed &&
            (() => {
              const firstDetail = describeCollectionWarning(
                meta.warnings[0],
                t,
                unknownPidPortCount
              );
              return (
                <div
                  role="status"
                  className="flex shrink-0 flex-col gap-1 rounded-lg border border-status-warn/35 bg-status-warn/8 px-3 py-1 text-xs text-foreground"
                  data-testid="procnet-warnings-alert"
                >
                  <div className="flex items-center justify-between gap-2">
                    <div className="flex min-w-0 items-center gap-2">
                      <HugeiconsIcon
                        icon={Alert02Icon}
                        size={14}
                        strokeWidth={2}
                        className="shrink-0 text-amber-800 dark:text-amber-300"
                      />
                      <span className="shrink-0 font-medium text-foreground">
                        {firstDetail.title}
                      </span>
                      {!warningsExpanded && (
                        <span className="min-w-0 truncate text-foreground/80">
                          {firstDetail.guidance}
                        </span>
                      )}
                    </div>
                    <div className="flex shrink-0 items-center gap-1">
                      {firstDetail.hasUnknownPidAction && unknownPidPortCount > 0 && (
                        <Button
                          type="button"
                          size="xs"
                          variant="outline"
                          aria-pressed={effectiveOnlyUnknownPidPorts}
                          data-testid="procnet-warn-unknown-pid-btn"
                          className={cn(
                            'shrink-0 whitespace-nowrap',
                            effectiveOnlyUnknownPidPorts &&
                              'border-primary/45 bg-primary/12 font-semibold text-sky-800 dark:text-sky-300'
                          )}
                          onClick={() => {
                            setOnlyUnknownPidPorts((v) => !v);
                            if (isCompactContainer) setCompactActivePane('port');
                            else if (viewLayout === 'proc') setViewLayout('split');
                          }}
                        >
                          {t('procnet.warn_filter_unknown_pid', { count: unknownPidPortCount })}
                        </Button>
                      )}
                      <Button
                        type="button"
                        size="xs"
                        variant="ghost"
                        aria-expanded={warningsExpanded}
                        data-testid="procnet-warnings-toggle-btn"
                        className="shrink-0 whitespace-nowrap"
                        onClick={() => setWarningsExpanded((v) => !v)}
                      >
                        {warningsExpanded
                          ? t('procnet.warn_toggle_hide')
                          : t('procnet.warn_toggle_details')}
                      </Button>
                      <Button
                        type="button"
                        size="icon-xs"
                        variant="ghost"
                        aria-label={t('procnet.warn_dismiss')}
                        title={t('procnet.warn_dismiss')}
                        data-testid="procnet-warnings-dismiss-btn"
                        onClick={() => setWarningsDismissed(true)}
                      >
                        <HugeiconsIcon icon={Cancel01Icon} size={12} strokeWidth={2} />
                      </Button>
                    </div>
                  </div>
                  {warningsExpanded && (
                    <div className="flex flex-col gap-1 border-t border-status-warn/25 pt-1">
                      {meta.warnings.map((warning, idx) => {
                        const detail = describeCollectionWarning(warning, t, unknownPidPortCount);
                        return (
                          <div key={`${warning}-${idx}`} className="flex flex-col gap-0">
                            <div className="text-xs text-foreground/85">{detail.guidance}</div>
                            <div className="font-mono text-xs text-foreground/80">{detail.raw}</div>
                          </div>
                        );
                      })}
                    </div>
                  )}
                </div>
              );
            })()}

          <div
            ref={splitContainerRef}
            className={cn(
              'flex min-h-0 flex-1 overflow-hidden',
              effectiveLayout === 'split'
                ? 'flex-col gap-3 @[960px]:flex-row @[960px]:gap-0'
                : 'flex-col'
            )}
          >
            {/* 独立面板 1：进程列表 */}
            {effectiveLayout !== 'port' && (
              <section
                style={
                  effectiveLayout === 'split'
                    ? ({ '--procnet-split': `${splitRatio}%` } as React.CSSProperties)
                    : undefined
                }
                className={cn(
                  'flex min-h-[160px] min-w-0 flex-col overflow-hidden rounded-lg border border-border bg-card',
                  effectiveLayout === 'split'
                    ? 'flex-1 @[960px]:shrink-0 @[960px]:grow-0 @[960px]:basis-[var(--procnet-split)]'
                    : 'flex-1'
                )}
                data-testid="procnet-proc-panel"
              >
                <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-border/70 px-3 py-2">
                  <div className="flex items-center gap-2">
                    <HugeiconsIcon
                      icon={CpuIcon}
                      size={14}
                      strokeWidth={2}
                      className="text-muted-foreground"
                    />
                    <h2 className="font-heading text-xs font-semibold text-foreground">
                      {t('procnet.panel_processes')}
                    </h2>
                    <Badge
                      variant="secondary"
                      className="font-mono text-[11px] tabular-nums"
                      data-testid="procnet-proc-count"
                    >
                      {totalShownProcesses}
                    </Badge>
                  </div>

                  <div className="flex flex-wrap items-center gap-1">
                    {onOpenTagSettings && (
                      <TooltipLabel content={t('procnet.configure_tags_tooltip')}>
                        <Button
                          type="button"
                          size="xs"
                          variant="ghost"
                          className="shrink-0 whitespace-nowrap"
                          onClick={onOpenTagSettings}
                          data-testid="procnet-tag-settings-btn"
                        >
                          <HugeiconsIcon icon={Tag01Icon} size={12} strokeWidth={2} />
                          <span>{t('procnet.tag_rules')}</span>
                        </Button>
                      </TooltipLabel>
                    )}
                    {!offlineCachedMode && (
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        className="shrink-0 whitespace-nowrap"
                        disabled={loadingMode !== null}
                        onClick={() => void runCollect('proc')}
                        data-testid="procnet-refresh-proc-btn"
                      >
                        {showSpinner && loadingMode === 'proc' ? (
                          <Spinner className="size-3" />
                        ) : (
                          <HugeiconsIcon icon={RefreshIcon} size={12} strokeWidth={2} />
                        )}
                        <span>{t('procnet.refresh_proc')}</span>
                      </Button>
                    )}
                  </div>
                </div>

                <div className="flex shrink-0 flex-wrap items-center gap-2 border-b border-border/50 bg-muted/20 px-3 py-1">
                  <div className="relative min-w-[160px] flex-1">
                    <HugeiconsIcon
                      icon={Search01Icon}
                      size={13}
                      strokeWidth={2}
                      className="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-muted-foreground"
                    />
                    <Input
                      ref={procSearchInputRef}
                      size="sm"
                      value={procQuery}
                      onChange={(e) => setProcQuery(e.target.value)}
                      placeholder={t('procnet.search_proc_placeholder')}
                      aria-label={t('procnet.search_proc_placeholder')}
                      className="pr-8 pl-8 text-xs"
                      data-testid="procnet-proc-search"
                    />
                    {procQuery ? (
                      <button
                        type="button"
                        aria-label={t('procnet.clear_search')}
                        data-testid="procnet-proc-search-clear"
                        onClick={() => setProcQuery('')}
                        className="absolute top-1/2 right-1 inline-flex size-5 -translate-y-1/2 cursor-pointer items-center justify-center rounded text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                      >
                        <HugeiconsIcon icon={Cancel01Icon} size={12} strokeWidth={2} />
                      </button>
                    ) : (
                      <kbd
                        aria-hidden="true"
                        className="pointer-events-none absolute top-1/2 right-2 -translate-y-1/2 rounded border border-border/80 bg-muted/60 px-1 font-mono text-[11px] leading-none text-muted-foreground"
                      >
                        /
                      </kbd>
                    )}
                  </div>
                  <div className="flex shrink-0 items-center gap-1">
                    <Button
                      type="button"
                      size="xs"
                      variant="ghost"
                      aria-pressed={procSortKey === 'risk'}
                      className={cn(
                        'shrink-0 whitespace-nowrap',
                        procSortKey === 'risk' &&
                          'border border-primary/45 bg-primary/12 text-sky-800 hover:bg-primary/15 dark:text-sky-300'
                      )}
                      onClick={() => {
                        setProcSortKeyState('risk');
                        setProcSortDirState('asc');
                        queuePreferencesPatch(
                          { proc_sort_key: 'risk', proc_sort_dir: 'asc' },
                          true
                        );
                      }}
                      data-testid="procnet-sort-risk-btn"
                    >
                      <HugeiconsIcon icon={Sorting05Icon} size={12} strokeWidth={2} />
                      <span>{t('procnet.sort_risk')}</span>
                    </Button>
                    {anomalousCount > 0 && (
                      <TooltipLabel content={t('procnet.only_anomalous_tooltip')}>
                        <Button
                          type="button"
                          size="xs"
                          variant="ghost"
                          aria-pressed={effectiveOnlyAnomalous}
                          onClick={() => setOnlyAnomalous((v) => !v)}
                          data-testid="procnet-only-anomalous-btn"
                          className={cn(
                            'shrink-0 whitespace-nowrap',
                            effectiveOnlyAnomalous &&
                              'border border-destructive/40 bg-destructive/12 text-red-800 hover:bg-destructive/15 dark:text-red-300'
                          )}
                        >
                          <HugeiconsIcon
                            icon={Alert02Icon}
                            size={12}
                            strokeWidth={2}
                            className="text-red-700 dark:text-red-300"
                          />
                          <span>{t('procnet.only_anomalous')}</span>
                          <span className="font-mono text-[11px] tabular-nums">
                            {anomalousCount}
                          </span>
                        </Button>
                      </TooltipLabel>
                    )}
                    <Button
                      type="button"
                      size="xs"
                      variant="ghost"
                      aria-pressed={onlyWithPorts}
                      className={cn(
                        'shrink-0 whitespace-nowrap',
                        onlyWithPorts &&
                          'border border-primary/45 bg-primary/12 text-sky-800 hover:bg-primary/15 dark:text-sky-300'
                      )}
                      onClick={() => setOnlyWithPorts((v) => !v)}
                      data-testid="procnet-only-with-ports-btn"
                    >
                      <HugeiconsIcon icon={Link01Icon} size={12} strokeWidth={2} />
                      <span>{t('procnet.only_with_ports')}</span>
                    </Button>
                  </div>
                </div>

                {tagHitCounts.length > 0 && (
                  <div
                    className="flex shrink-0 flex-wrap items-center gap-2 border-b border-border/50 bg-muted/10 px-3 py-1"
                    data-testid="procnet-tag-filter-bar"
                  >
                    <HugeiconsIcon
                      icon={Tag01Icon}
                      size={12}
                      strokeWidth={2}
                      className="shrink-0 text-muted-foreground"
                    />
                    {tagHitCounts.map(({ rule, count }) => {
                      const active = activeSelectedTagId === rule.id;
                      const ruleLabel = formatProcessTagRuleLabel(rule, t);
                      return (
                        <TooltipLabel
                          key={rule.id}
                          content={t('procnet.tag_filter_tooltip', {
                            label: ruleLabel,
                            count,
                          })}
                        >
                          <button
                            type="button"
                            data-testid={`procnet-tag-filter-${rule.id}`}
                            aria-pressed={active}
                            onClick={() =>
                              setSelectedTagId((prev) => (prev === rule.id ? null : rule.id))
                            }
                            className={cn(
                              'inline-flex shrink-0 cursor-pointer items-center gap-1 rounded-md border px-2 py-1 text-[11px] leading-none font-medium whitespace-nowrap transition-colors',
                              processTagBadgeClass(rule.tone),
                              active
                                ? 'ring-2 ring-ring/50 ring-offset-1 ring-offset-card'
                                : 'hover:brightness-95 dark:hover:brightness-110'
                            )}
                          >
                            <span
                              className={cn(
                                'size-1.5 shrink-0 rounded-full',
                                processTagDotClass(rule.tone)
                              )}
                            />
                            <span>{ruleLabel}</span>
                            <span className="font-mono text-[11px] tabular-nums">{count}</span>
                          </button>
                        </TooltipLabel>
                      );
                    })}
                    {activeSelectedTagId && (
                      <button
                        type="button"
                        onClick={() => setSelectedTagId(null)}
                        className="ml-auto shrink-0 cursor-pointer text-[11px] whitespace-nowrap text-muted-foreground hover:text-foreground"
                      >
                        {t('procnet.clear_tag_filter')}
                      </button>
                    )}
                  </div>
                )}

                <ScrollArea
                  orientation="both"
                  className="min-h-0 flex-1"
                  viewportClassName="pr-4 pb-4"
                  viewportProps={{ 'data-testid': 'procnet-proc-scroll' }}
                >
                  {filteredProcesses.length === 0 && visibleExitedProcesses.length === 0 ? (
                    <EmptyState
                      size="row"
                      announce
                      title={t('procnet.empty_procs')}
                      actions={
                        procQuery ||
                        onlyWithPorts ||
                        effectiveOnlyAnomalous ||
                        filterProcByLinked ||
                        activeSelectedTagId ||
                        diffOnlyChanges
                          ? [
                              {
                                label: t('procnet.clear_filters'),
                                variant: 'ghost',
                                onClick: () => {
                                  setProcQuery('');
                                  setOnlyWithPorts(false);
                                  setOnlyAnomalous(false);
                                  setSelectedTagId(null);
                                  setFilterProcByLinked(false);
                                  setDiffOnlyChanges(false);
                                },
                              },
                            ]
                          : undefined
                      }
                    />
                  ) : (
                    <Table role="grid" containerClassName="overflow-visible">
                      <TableHeader className="sticky top-0 z-10 bg-card shadow-[0_1px_0_var(--border)]">
                        <TableRow>
                          <TableHead
                            className="w-20"
                            aria-sort={
                              procSortKey === 'pid'
                                ? procSortDir === 'asc'
                                  ? 'ascending'
                                  : 'descending'
                                : 'none'
                            }
                          >
                            <button
                              type="button"
                              onClick={() => toggleProcSort('pid')}
                              className="inline-flex cursor-pointer items-center gap-1 hover:text-foreground"
                            >
                              <span>{t('procnet.col_pid')}</span>
                              {procSortKey === 'pid' && (
                                <HugeiconsIcon
                                  icon={procSortDir === 'asc' ? ArrowUp01Icon : ArrowDown01Icon}
                                  size={11}
                                  strokeWidth={2}
                                />
                              )}
                            </button>
                          </TableHead>
                          <TableHead
                            aria-sort={
                              procSortKey === 'name'
                                ? procSortDir === 'asc'
                                  ? 'ascending'
                                  : 'descending'
                                : 'none'
                            }
                          >
                            <button
                              type="button"
                              onClick={() => toggleProcSort('name')}
                              className="inline-flex cursor-pointer items-center gap-1 hover:text-foreground"
                            >
                              <span>{t('procnet.col_process')}</span>
                              {procSortKey === 'name' && (
                                <HugeiconsIcon
                                  icon={procSortDir === 'asc' ? ArrowUp01Icon : ArrowDown01Icon}
                                  size={11}
                                  strokeWidth={2}
                                />
                              )}
                            </button>
                          </TableHead>
                          <TableHead
                            className="w-28"
                            aria-sort={
                              procSortKey === 'user'
                                ? procSortDir === 'asc'
                                  ? 'ascending'
                                  : 'descending'
                                : 'none'
                            }
                          >
                            <button
                              type="button"
                              onClick={() => toggleProcSort('user')}
                              className="inline-flex cursor-pointer items-center gap-1 hover:text-foreground"
                            >
                              <span>{t('procnet.col_user')}</span>
                              {procSortKey === 'user' && (
                                <HugeiconsIcon
                                  icon={procSortDir === 'asc' ? ArrowUp01Icon : ArrowDown01Icon}
                                  size={11}
                                  strokeWidth={2}
                                />
                              )}
                            </button>
                          </TableHead>
                          <TableHead
                            className="w-24 text-right"
                            aria-sort={
                              procSortKey === 'ports'
                                ? procSortDir === 'asc'
                                  ? 'ascending'
                                  : 'descending'
                                : 'none'
                            }
                          >
                            <button
                              type="button"
                              onClick={() => toggleProcSort('ports')}
                              className="ml-auto inline-flex cursor-pointer items-center gap-1 hover:text-foreground"
                            >
                              <span>{t('procnet.col_ports_link')}</span>
                              {procSortKey === 'ports' && (
                                <HugeiconsIcon
                                  icon={procSortDir === 'asc' ? ArrowUp01Icon : ArrowDown01Icon}
                                  size={11}
                                  strokeWidth={2}
                                />
                              )}
                            </button>
                          </TableHead>
                        </TableRow>
                      </TableHeader>
                      <TableBody>
                        {procTableItems.map((item, rowIdx) => {
                          const { proc, rowKey } = item;
                          const handleRowKeyNav = (
                            ev: React.KeyboardEvent<HTMLTableRowElement>
                          ) => {
                            if (ev.target !== ev.currentTarget) return;
                            if (ev.key === 'Enter' || ev.key === ' ') {
                              ev.preventDefault();
                              if (item.kind === 'active') handleSelectProcess(proc.pid);
                              else handleSelectExitedProcess(proc);
                              return;
                            }
                            const nextIdx = nextTableRowIndex(
                              rowIdx,
                              ev.key,
                              procTableItems.length
                            );
                            if (nextIdx !== null && nextIdx !== rowIdx) {
                              ev.preventDefault();
                              const nextKey = procTableItems[nextIdx].rowKey;
                              setFocusedProcRowKey(nextKey);
                              procRowRefs.current.get(nextKey)?.focus();
                            }
                          };

                          if (item.kind === 'exited') {
                            const isExitedSelected =
                              selectedExitedProc?.pid === proc.pid &&
                              selectedExitedProc?.name === proc.name;
                            const exitedCommand = proc.command?.trim() || '';
                            const isCopied = copiedPid === proc.pid;
                            return (
                              <TableRow
                                key={rowKey}
                                ref={(el) => {
                                  if (el) procRowRefs.current.set(rowKey, el);
                                  else procRowRefs.current.delete(rowKey);
                                }}
                                tabIndex={rovingProcRowKey === rowKey ? 0 : -1}
                                aria-selected={isExitedSelected}
                                onFocus={() => setFocusedProcRowKey(rowKey)}
                                onClick={() => handleSelectExitedProcess(proc)}
                                onKeyDown={handleRowKeyNav}
                                data-testid={`procnet-proc-diff-exited-${proc.pid}`}
                                className={cn(
                                  'cursor-pointer bg-destructive/[0.04] text-muted-foreground transition-colors hover:bg-destructive/[0.08] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring',
                                  isExitedSelected && 'bg-primary/12 text-foreground'
                                )}
                              >
                                <TableCell
                                  role="gridcell"
                                  className="font-mono text-xs line-through tabular-nums"
                                >
                                  {proc.pid}
                                </TableCell>
                                <TableCell role="gridcell" className="max-w-[340px]">
                                  <div className="flex flex-wrap items-center gap-1">
                                    <span className="truncate text-xs line-through">
                                      {proc.name || '-'}
                                    </span>
                                    <Badge
                                      variant="outline"
                                      className="h-5 shrink-0 border-destructive/35 bg-destructive/10 px-2 py-0 font-mono text-[11px] leading-none font-medium text-red-800 dark:text-red-300"
                                    >
                                      {t('procnet.diff_badge_exited')}
                                    </Badge>
                                  </div>
                                  {exitedCommand && exitedCommand !== proc.name && (
                                    <div className="mt-1 inline-flex max-w-full items-center gap-1">
                                      <div
                                        className="min-w-0 truncate font-mono text-[11px] line-through"
                                        title={exitedCommand}
                                      >
                                        {exitedCommand}
                                      </div>
                                      <TooltipLabel content={t('procnet.copy_command')}>
                                        <button
                                          type="button"
                                          aria-label={t('procnet.copy_command')}
                                          className={cn(
                                            'shrink-0 rounded p-1 text-muted-foreground/70 transition-colors hover:bg-muted hover:text-foreground',
                                            isCopied && 'text-status-ok hover:text-status-ok'
                                          )}
                                          onClick={(ev) => {
                                            ev.stopPropagation();
                                            void handleCopyCommand(proc);
                                          }}
                                        >
                                          <HugeiconsIcon
                                            icon={isCopied ? CheckmarkCircle02Icon : Copy01Icon}
                                            strokeWidth={2}
                                            className="size-3"
                                          />
                                        </button>
                                      </TooltipLabel>
                                    </div>
                                  )}
                                </TableCell>
                                <TableCell
                                  role="gridcell"
                                  className="max-w-[112px] truncate font-mono text-[11px]"
                                  title={proc.user || undefined}
                                >
                                  {proc.user || '-'}
                                </TableCell>
                                <TableCell
                                  role="gridcell"
                                  className="text-right font-mono text-[11px]"
                                >
                                  -
                                </TableCell>
                              </TableRow>
                            );
                          }

                          const isSelected = selectedPid === proc.pid;
                          const procTags = tagsByPid.get(proc.pid) ?? [];
                          const ident = identByPid.get(proc.pid);
                          const heuristicSeverity = ident
                            ? highestHeuristicSeverity(ident.heuristics)
                            : null;
                          const rowAccent = isSelected
                            ? ''
                            : processTagRowAccentClass(procTags, heuristicSeverity);
                          const rowTaggedTone =
                            procTags[0]?.tone ??
                            (heuristicSeverity === 'high'
                              ? 'danger'
                              : heuristicSeverity === 'warn'
                                ? 'warn'
                                : undefined);
                          const identifiedSoftware =
                            ident?.signature && isImportantSignatureCategory(ident.signature.cat)
                              ? {
                                  name: localizedSignatureName(ident.signature, locale),
                                  vendor: localizedSignatureVendor(ident.signature, locale),
                                  desc: localizedSignatureDesc(ident.signature, locale),
                                }
                              : null;
                          const heuristicSummary =
                            ident && ident.heuristics.length > 0
                              ? ident.heuristics
                                  .map((flag) => formatProcessHeuristic(flag, t))
                                  .join(' · ')
                              : '';
                          const fullCommand = proc.command?.trim() || '';
                          const hasSeparateCommand = Boolean(
                            fullCommand && fullCommand !== proc.name
                          );
                          const isCopied = copiedPid === proc.pid;
                          const copyCommandButton = fullCommand ? (
                            <TooltipLabel content={t('procnet.copy_command')}>
                              <button
                                type="button"
                                aria-label={t('procnet.copy_command')}
                                data-testid={`procnet-copy-cmd-${proc.pid}`}
                                className={cn(
                                  'shrink-0 rounded p-1 text-muted-foreground/70 transition-colors hover:bg-muted hover:text-foreground',
                                  isCopied && 'text-status-ok hover:text-status-ok'
                                )}
                                onClick={(ev) => {
                                  ev.stopPropagation();
                                  void handleCopyCommand(proc);
                                }}
                              >
                                <HugeiconsIcon
                                  icon={isCopied ? CheckmarkCircle02Icon : Copy01Icon}
                                  strokeWidth={2}
                                  className="size-3"
                                />
                              </button>
                            </TooltipLabel>
                          ) : null;
                          return (
                            <TableRow
                              key={rowKey}
                              ref={(el) => {
                                if (el) procRowRefs.current.set(rowKey, el);
                                else procRowRefs.current.delete(rowKey);
                              }}
                              tabIndex={rovingProcRowKey === rowKey ? 0 : -1}
                              aria-selected={isSelected}
                              onFocus={() => setFocusedProcRowKey(rowKey)}
                              onClick={() => handleSelectProcess(proc.pid)}
                              onKeyDown={handleRowKeyNav}
                              data-testid={`procnet-proc-row-${proc.pid}`}
                              data-selected={isSelected ? 'true' : 'false'}
                              data-tagged={rowTaggedTone}
                              className={cn(
                                'cursor-pointer transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring',
                                rowAccent,
                                isSelected && 'bg-primary/12 hover:bg-primary/15'
                              )}
                            >
                              <TableCell
                                role="gridcell"
                                className="font-mono text-xs font-semibold tabular-nums text-foreground"
                              >
                                {proc.pid}
                              </TableCell>
                              <TableCell role="gridcell" className="max-w-[340px]">
                                <div className="flex flex-wrap items-center gap-1">
                                  <div className="min-w-0 truncate text-xs font-medium text-foreground">
                                    {proc.name || '-'}
                                  </div>
                                  {snapshotDiff?.addedProcessPids.has(proc.pid) && (
                                    <Badge
                                      variant="outline"
                                      data-testid={`procnet-proc-diff-new-${proc.pid}`}
                                      className="h-5 shrink-0 border-status-ok/35 bg-status-ok/10 px-2 py-0 font-mono text-[11px] leading-none font-medium text-emerald-800 dark:text-emerald-300"
                                    >
                                      {t('procnet.diff_badge_new')}
                                    </Badge>
                                  )}
                                  {heuristicSeverity && (
                                    <TooltipLabel content={heuristicSummary}>
                                      <Badge
                                        variant="outline"
                                        data-testid={`procnet-proc-heuristic-${proc.pid}`}
                                        className={cn(
                                          'h-5 shrink-0 gap-1 px-2 py-0 text-[11px] leading-none font-medium',
                                          processTagBadgeClass(
                                            heuristicSeverity === 'high' ? 'danger' : 'warn'
                                          )
                                        )}
                                      >
                                        <HugeiconsIcon
                                          icon={Alert02Icon}
                                          size={11}
                                          strokeWidth={2}
                                          className="shrink-0"
                                        />
                                        <span>
                                          {heuristicSeverity === 'high'
                                            ? t('procnet.heuristic_badge_high')
                                            : t('procnet.heuristic_badge_warn')}
                                        </span>
                                      </Badge>
                                    </TooltipLabel>
                                  )}
                                  {procTags.map((tag) => (
                                    <Badge
                                      key={tag.id}
                                      variant="outline"
                                      data-testid={`procnet-proc-tag-${proc.pid}-${tag.id}`}
                                      className={cn(
                                        'h-5 max-w-full shrink-0 gap-1 px-2 py-0 text-[11px] leading-none font-medium',
                                        processTagBadgeClass(tag.tone)
                                      )}
                                    >
                                      <span
                                        className={cn(
                                          'size-1.5 shrink-0 rounded-full',
                                          processTagDotClass(tag.tone)
                                        )}
                                      />
                                      <span className="truncate">
                                        {formatProcessTagRuleLabel(tag, t)}
                                      </span>
                                    </Badge>
                                  ))}
                                  {!hasSeparateCommand && copyCommandButton}
                                </div>
                                {identifiedSoftware && (
                                  <div
                                    className={cn(
                                      'mt-1 truncate text-[11px]',
                                      rowAccent ? 'text-foreground/75' : 'text-muted-foreground'
                                    )}
                                    title={`${identifiedSoftware.name} (${identifiedSoftware.vendor}) — ${identifiedSoftware.desc}`}
                                    data-testid={`procnet-proc-software-${proc.pid}`}
                                  >
                                    {identifiedSoftware.name}
                                    {identifiedSoftware.vendor &&
                                    identifiedSoftware.vendor !== identifiedSoftware.name
                                      ? ` · ${identifiedSoftware.vendor}`
                                      : ''}
                                  </div>
                                )}
                                {hasSeparateCommand && (
                                  <div className="mt-1 inline-flex max-w-full items-center gap-1">
                                    <div
                                      className={cn(
                                        'min-w-0 truncate font-mono text-[11px]',
                                        rowAccent ? 'text-foreground/75' : 'text-muted-foreground'
                                      )}
                                      title={fullCommand}
                                    >
                                      {fullCommand}
                                    </div>
                                    {copyCommandButton}
                                  </div>
                                )}
                              </TableCell>
                              <TableCell
                                role="gridcell"
                                className={cn(
                                  'max-w-[112px] truncate font-mono text-[11px]',
                                  rowAccent ? 'text-foreground/75' : 'text-muted-foreground'
                                )}
                                title={proc.user || undefined}
                              >
                                {proc.user || '-'}
                              </TableCell>
                              <TableCell role="gridcell" className="text-right">
                                {proc.port_count > 0 ? (
                                  <button
                                    type="button"
                                    title={t('procnet.jump_to_ports', { count: proc.port_count })}
                                    data-testid={`procnet-proc-link-${proc.pid}`}
                                    onClick={(ev) => {
                                      ev.stopPropagation();
                                      handleSelectProcess(proc.pid, true);
                                    }}
                                    className={cn(
                                      'inline-flex items-center gap-1 rounded-md border px-2 py-1 font-mono text-[11px] leading-none transition-colors',
                                      isSelected
                                        ? 'border-primary bg-primary text-primary-foreground'
                                        : 'border-primary/30 bg-primary/10 text-sky-800 hover:bg-primary/20 dark:text-sky-300'
                                    )}
                                  >
                                    <HugeiconsIcon icon={Link01Icon} size={11} strokeWidth={2} />
                                    <span>{proc.port_count}</span>
                                  </button>
                                ) : (
                                  <span className="font-mono text-[11px] text-muted-foreground/50">
                                    -
                                  </span>
                                )}
                              </TableCell>
                            </TableRow>
                          );
                        })}
                      </TableBody>
                    </Table>
                  )}
                </ScrollArea>
              </section>
            )}

            {effectiveLayout === 'split' && (
              <div
                role="separator"
                aria-orientation="vertical"
                aria-label={t('procnet.resize_split')}
                aria-valuemin={30}
                aria-valuemax={70}
                aria-valuenow={splitRatio}
                tabIndex={0}
                data-testid="procnet-split-resize-handle"
                onPointerDown={(ev) => {
                  if (splitDragRef.current) return;
                  ev.preventDefault();
                  ev.currentTarget.setPointerCapture(ev.pointerId);
                  splitDragRef.current = {
                    pointerId: ev.pointerId,
                    target: ev.currentTarget,
                  };
                }}
                onPointerMove={(ev) => {
                  const active = splitDragRef.current;
                  const container = splitContainerRef.current;
                  if (!active || ev.pointerId !== active.pointerId || !container) return;
                  const rect = container.getBoundingClientRect();
                  if (rect.width <= 0) return;
                  const nextRatio = ((ev.clientX - rect.left) / rect.width) * 100;
                  setSplitRatioState(clampSplitRatio(nextRatio));
                }}
                onPointerUp={endSplitDrag}
                onPointerCancel={endSplitDrag}
                onLostPointerCapture={endSplitDrag}
                onKeyDown={(ev) => {
                  if (ev.key === 'ArrowLeft') {
                    ev.preventDefault();
                    setSplitRatioState((prev) => {
                      const next = clampSplitRatio(prev - 4);
                      queuePreferencesPatch({ split_ratio: Math.round(next) }, true);
                      return next;
                    });
                  } else if (ev.key === 'ArrowRight') {
                    ev.preventDefault();
                    setSplitRatioState((prev) => {
                      const next = clampSplitRatio(prev + 4);
                      queuePreferencesPatch({ split_ratio: Math.round(next) }, true);
                      return next;
                    });
                  }
                }}
                className="group hidden w-3 shrink-0 cursor-col-resize touch-none items-center justify-center focus-visible:outline-none @[960px]:flex"
              >
                <span className="h-10 w-1 rounded-full bg-border transition-colors group-hover:bg-primary/60 group-focus-visible:bg-primary" />
              </div>
            )}

            {/* 独立面板 2：端口状态 */}
            {effectiveLayout !== 'proc' && (
              <section
                className="@container flex min-h-[160px] min-w-0 flex-1 flex-col overflow-hidden rounded-lg border border-border bg-card"
                data-testid="procnet-port-panel"
              >
                <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-border/70 px-3 py-2">
                  <div className="flex items-center gap-2">
                    <HugeiconsIcon
                      icon={NetworkIcon}
                      size={14}
                      strokeWidth={2}
                      className="text-muted-foreground"
                    />
                    <h2 className="font-heading text-xs font-semibold text-foreground">
                      {t('procnet.panel_ports')}
                    </h2>
                    <Badge
                      variant="secondary"
                      className="font-mono text-[11px] tabular-nums"
                      data-testid="procnet-port-count"
                    >
                      {totalShownPorts}
                    </Badge>
                  </div>

                  <div className="flex flex-wrap items-center gap-1">
                    <div
                      role="group"
                      aria-label={t('procnet.port_state_filter_aria')}
                      className="inline-flex items-center rounded-lg border border-border bg-muted/50 p-0"
                    >
                      {(['all', 'LISTEN', 'ESTABLISHED'] as PortStateFilter[]).map((st) => {
                        const isActive = portStateFilter === st;
                        const countValue = portStateCounts[st];
                        return (
                          <Button
                            key={st}
                            type="button"
                            size="xs"
                            variant="ghost"
                            aria-pressed={isActive}
                            className={cn(
                              'shrink-0 whitespace-nowrap',
                              isActive &&
                                'bg-background font-semibold text-foreground shadow-xs hover:bg-background'
                            )}
                            onClick={() => setPortStateFilter(st)}
                          >
                            <span>
                              {st === 'all'
                                ? t('procnet.state_all')
                                : st === 'LISTEN'
                                  ? t('procnet.state_listen')
                                  : t('procnet.state_established')}
                            </span>
                            <span className="font-mono text-[11px] text-muted-foreground tabular-nums">
                              {countValue}
                            </span>
                          </Button>
                        );
                      })}
                    </div>
                    {!offlineCachedMode && (
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        className="shrink-0 whitespace-nowrap"
                        disabled={loadingMode !== null}
                        onClick={() => void runCollect('net')}
                        data-testid="procnet-refresh-net-btn"
                      >
                        {showSpinner && loadingMode === 'net' ? (
                          <Spinner className="size-3" />
                        ) : (
                          <HugeiconsIcon icon={RefreshIcon} size={12} strokeWidth={2} />
                        )}
                        <span>{t('procnet.refresh_net')}</span>
                      </Button>
                    )}
                  </div>
                </div>

                <div className="flex shrink-0 items-center gap-2 border-b border-border/50 bg-muted/20 px-3 py-1">
                  <div className="relative min-w-0 flex-1">
                    <HugeiconsIcon
                      icon={Search01Icon}
                      size={13}
                      strokeWidth={2}
                      className="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-muted-foreground"
                    />
                    <Input
                      size="sm"
                      value={portQuery}
                      onChange={(e) => setPortQuery(e.target.value)}
                      placeholder={t('procnet.search_port_placeholder')}
                      aria-label={t('procnet.search_port_placeholder')}
                      className={cn('pl-8 text-xs', portQuery && 'pr-8')}
                      data-testid="procnet-port-search"
                    />
                    {portQuery && (
                      <button
                        type="button"
                        aria-label={t('procnet.clear_search')}
                        data-testid="procnet-port-search-clear"
                        onClick={() => setPortQuery('')}
                        className="absolute top-1/2 right-1 inline-flex size-5 -translate-y-1/2 cursor-pointer items-center justify-center rounded text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                      >
                        <HugeiconsIcon icon={Cancel01Icon} size={12} strokeWidth={2} />
                      </button>
                    )}
                  </div>
                </div>

                <ScrollArea
                  orientation="both"
                  className="min-h-0 flex-1"
                  viewportClassName="pr-4 pb-4"
                  viewportProps={{ 'data-testid': 'procnet-port-scroll' }}
                >
                  {filteredPorts.length === 0 && visibleExitedPorts.length === 0 ? (
                    <EmptyState
                      size="row"
                      announce
                      title={t('procnet.empty_ports')}
                      actions={
                        portQuery ||
                        portStateFilter !== 'all' ||
                        filterPortByLinked ||
                        diffOnlyChanges ||
                        effectiveOnlyUnknownPidPorts
                          ? [
                              {
                                label: t('procnet.clear_filters'),
                                variant: 'ghost',
                                onClick: () => {
                                  setPortQuery('');
                                  setPortStateFilter('all');
                                  setFilterPortByLinked(false);
                                  setDiffOnlyChanges(false);
                                  setOnlyUnknownPidPorts(false);
                                },
                              },
                            ]
                          : undefined
                      }
                    />
                  ) : (
                    <Table role="grid" containerClassName="overflow-visible">
                      <TableHeader className="sticky top-0 z-10 bg-card shadow-[0_1px_0_var(--border)]">
                        <TableRow>
                          <TableHead
                            className="w-14 ps-3 pe-2"
                            aria-sort={
                              portSortKey === 'protocol'
                                ? portSortDir === 'asc'
                                  ? 'ascending'
                                  : 'descending'
                                : 'none'
                            }
                          >
                            <button
                              type="button"
                              onClick={() => togglePortSort('protocol')}
                              className="inline-flex cursor-pointer items-center gap-1 hover:text-foreground"
                            >
                              <span>{t('procnet.col_proto')}</span>
                              {portSortKey === 'protocol' && (
                                <HugeiconsIcon
                                  icon={portSortDir === 'asc' ? ArrowUp01Icon : ArrowDown01Icon}
                                  size={11}
                                  strokeWidth={2}
                                />
                              )}
                            </button>
                          </TableHead>
                          <TableHead
                            className="px-2"
                            aria-sort={
                              portSortKey === 'local'
                                ? portSortDir === 'asc'
                                  ? 'ascending'
                                  : 'descending'
                                : 'none'
                            }
                          >
                            <button
                              type="button"
                              onClick={() => togglePortSort('local')}
                              className="inline-flex cursor-pointer items-center gap-1 hover:text-foreground"
                            >
                              <span>{t('procnet.col_local')}</span>
                              {portSortKey === 'local' && (
                                <HugeiconsIcon
                                  icon={portSortDir === 'asc' ? ArrowUp01Icon : ArrowDown01Icon}
                                  size={11}
                                  strokeWidth={2}
                                />
                              )}
                            </button>
                          </TableHead>
                          <TableHead
                            className="px-2"
                            aria-sort={
                              portSortKey === 'remote'
                                ? portSortDir === 'asc'
                                  ? 'ascending'
                                  : 'descending'
                                : 'none'
                            }
                          >
                            <button
                              type="button"
                              onClick={() => togglePortSort('remote')}
                              className="inline-flex cursor-pointer items-center gap-1 hover:text-foreground"
                            >
                              <span>{t('procnet.col_remote')}</span>
                              {portSortKey === 'remote' && (
                                <HugeiconsIcon
                                  icon={portSortDir === 'asc' ? ArrowUp01Icon : ArrowDown01Icon}
                                  size={11}
                                  strokeWidth={2}
                                />
                              )}
                            </button>
                          </TableHead>
                          <TableHead
                            className="px-2 whitespace-nowrap"
                            aria-sort={
                              portSortKey === 'state'
                                ? portSortDir === 'asc'
                                  ? 'ascending'
                                  : 'descending'
                                : 'none'
                            }
                          >
                            <button
                              type="button"
                              onClick={() => togglePortSort('state')}
                              className="inline-flex cursor-pointer items-center gap-1 hover:text-foreground"
                            >
                              <span>{t('procnet.col_state')}</span>
                              {portSortKey === 'state' && (
                                <HugeiconsIcon
                                  icon={portSortDir === 'asc' ? ArrowUp01Icon : ArrowDown01Icon}
                                  size={11}
                                  strokeWidth={2}
                                />
                              )}
                            </button>
                          </TableHead>
                          <TableHead
                            className="ps-2 pe-3 text-right"
                            aria-sort={
                              portSortKey === 'pid'
                                ? portSortDir === 'asc'
                                  ? 'ascending'
                                  : 'descending'
                                : 'none'
                            }
                          >
                            <button
                              type="button"
                              onClick={() => togglePortSort('pid')}
                              className="ml-auto inline-flex cursor-pointer items-center gap-1 hover:text-foreground"
                            >
                              <span>{t('procnet.col_pid_link')}</span>
                              {portSortKey === 'pid' && (
                                <HugeiconsIcon
                                  icon={portSortDir === 'asc' ? ArrowUp01Icon : ArrowDown01Icon}
                                  size={11}
                                  strokeWidth={2}
                                />
                              )}
                            </button>
                          </TableHead>
                        </TableRow>
                      </TableHeader>
                      <TableBody>
                        {visiblePorts.map((port, rowIdx) => {
                          const isSelected = selectedPid !== null && port.pid === selectedPid;
                          const portProcTags = port.pid > 0 ? (tagsByPid.get(port.pid) ?? []) : [];
                          const topPortTag = portProcTags[0];
                          const localEndpoint = formatEndpoint(port.local_addr, port.local_port);
                          const remoteEndpoint = formatEndpoint(port.remote_addr, port.remote_port);
                          return (
                            <TableRow
                              key={port.id}
                              ref={(el) => {
                                if (el) portRowRefs.current.set(port.id, el);
                                else portRowRefs.current.delete(port.id);
                              }}
                              tabIndex={rovingPortId === port.id ? 0 : -1}
                              aria-selected={isSelected}
                              onFocus={() => setFocusedPortId(port.id)}
                              onClick={() => handleSelectPort(port.pid)}
                              onKeyDown={(ev) => {
                                if (ev.target !== ev.currentTarget) return;
                                if (ev.key === 'Enter' || ev.key === ' ') {
                                  ev.preventDefault();
                                  if (port.pid > 0) handleSelectPort(port.pid);
                                  return;
                                }
                                const nextIdx = nextTableRowIndex(
                                  rowIdx,
                                  ev.key,
                                  visiblePorts.length
                                );
                                if (nextIdx !== null && nextIdx !== rowIdx) {
                                  ev.preventDefault();
                                  const nextId = visiblePorts[nextIdx].id;
                                  setFocusedPortId(nextId);
                                  portRowRefs.current.get(nextId)?.focus();
                                }
                              }}
                              data-testid={`procnet-port-row-${port.local_port}-${port.pid}`}
                              data-selected={isSelected ? 'true' : 'false'}
                              className={cn(
                                'transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring',
                                port.pid > 0 && 'cursor-pointer',
                                isSelected && 'bg-primary/12 hover:bg-primary/15'
                              )}
                            >
                              <TableCell
                                role="gridcell"
                                className="ps-3 pe-2 py-2 font-mono text-[11px] uppercase text-muted-foreground"
                              >
                                {port.protocol}
                              </TableCell>
                              <TableCell
                                role="gridcell"
                                className="px-2 py-2 font-mono text-xs font-medium text-foreground"
                                title={localEndpoint}
                              >
                                <div className="flex flex-col gap-1">
                                  <span className="whitespace-nowrap">{localEndpoint}</span>
                                  {(snapshotDiff?.addedPortKeys.has(portDiffKey(port)) ||
                                    (siteEndpointPort !== null &&
                                      port.local_port === siteEndpointPort)) && (
                                    <div className="flex flex-wrap items-center gap-1">
                                      {snapshotDiff?.addedPortKeys.has(portDiffKey(port)) && (
                                        <Badge
                                          variant="outline"
                                          data-testid={`procnet-port-diff-new-${port.local_port}-${port.pid}`}
                                          className="h-5 shrink-0 border-status-ok/35 bg-status-ok/10 px-2 py-0 font-mono text-[11px] font-medium whitespace-nowrap text-emerald-800 dark:text-emerald-300"
                                        >
                                          {t('procnet.diff_badge_new')}
                                        </Badge>
                                      )}
                                      {siteEndpointPort !== null &&
                                        port.local_port === siteEndpointPort && (
                                          <TooltipLabel
                                            content={t('procnet.endpoint_port_tooltip', {
                                              port: siteEndpointPort,
                                            })}
                                          >
                                            <Badge
                                              variant="outline"
                                              data-testid="procnet-port-endpoint-badge"
                                              className="h-5 shrink-0 border-primary/35 bg-primary/10 px-2 py-0 font-sans text-[11px] font-medium whitespace-nowrap text-sky-800 dark:text-sky-300"
                                            >
                                              {t('procnet.endpoint_port_badge')}
                                            </Badge>
                                          </TooltipLabel>
                                        )}
                                    </div>
                                  )}
                                </div>
                              </TableCell>
                              <TableCell
                                role="gridcell"
                                className="px-2 py-2 font-mono text-[11px] text-muted-foreground whitespace-nowrap"
                                title={remoteEndpoint}
                              >
                                {remoteEndpoint}
                              </TableCell>
                              <TableCell role="gridcell" className="px-2 py-2 whitespace-nowrap">
                                <Badge
                                  variant="outline"
                                  data-testid={`procnet-port-state-${port.local_port}-${port.pid}`}
                                  className={cn(
                                    'px-2 py-0 font-mono text-[11px]',
                                    stateBadgeClass(port.state)
                                  )}
                                >
                                  {port.state}
                                </Badge>
                              </TableCell>
                              <TableCell role="gridcell" className="ps-2 pe-3 py-2 text-right">
                                {port.pid > 0 ? (
                                  <button
                                    type="button"
                                    title={
                                      portProcTags.length > 0
                                        ? `${t('procnet.jump_to_proc', { pid: port.pid })} [${portProcTags.map((tag) => formatProcessTagRuleLabel(tag, t)).join(', ')}]`
                                        : t('procnet.jump_to_proc', { pid: port.pid })
                                    }
                                    data-testid={`procnet-port-link-${port.pid}`}
                                    onClick={(ev) => {
                                      ev.stopPropagation();
                                      handleSelectPort(port.pid, true);
                                    }}
                                    className={cn(
                                      'inline-flex max-w-[136px] items-center gap-1 rounded-md border px-2 py-1 font-mono text-[11px] leading-none transition-colors @[620px]:max-w-[220px]',
                                      isSelected
                                        ? 'border-primary bg-primary text-primary-foreground'
                                        : topPortTag &&
                                            (topPortTag.tone === 'danger' ||
                                              topPortTag.tone === 'warn')
                                          ? processTagBadgeClass(topPortTag.tone)
                                          : 'border-primary/30 bg-primary/10 text-sky-800 hover:bg-primary/20 dark:text-sky-300'
                                    )}
                                  >
                                    {topPortTag ? (
                                      <span
                                        className={cn(
                                          'size-1.5 shrink-0 rounded-full',
                                          isSelected
                                            ? 'bg-primary-foreground'
                                            : processTagDotClass(topPortTag.tone)
                                        )}
                                      />
                                    ) : (
                                      <HugeiconsIcon icon={Link01Icon} size={11} strokeWidth={2} />
                                    )}
                                    <span className="truncate">
                                      {port.pid}
                                      {port.process ? ` · ${port.process}` : ''}
                                    </span>
                                  </button>
                                ) : (
                                  <span className="font-mono text-[11px] text-muted-foreground/60">
                                    {t('procnet.unknown_pid')}
                                  </span>
                                )}
                              </TableCell>
                            </TableRow>
                          );
                        })}
                        {visibleExitedPorts.map((port) => {
                          const localEndpoint = formatEndpoint(port.local_addr, port.local_port);
                          const remoteEndpoint = formatEndpoint(port.remote_addr, port.remote_port);
                          return (
                            <TableRow
                              key={`exited-${portDiffKey(port)}`}
                              data-testid={`procnet-port-diff-exited-${port.local_port}-${port.pid}`}
                              className="bg-destructive/[0.04] text-muted-foreground opacity-80"
                            >
                              <TableCell className="ps-3 pe-2 py-2 font-mono text-[11px] uppercase line-through">
                                {port.protocol}
                              </TableCell>
                              <TableCell
                                className="px-2 py-2 font-mono text-xs"
                                title={localEndpoint}
                              >
                                <div className="flex min-w-0 flex-col gap-1">
                                  <span className="min-w-0 truncate line-through">
                                    {localEndpoint}
                                  </span>
                                  <div>
                                    <Badge
                                      variant="outline"
                                      className="h-5 shrink-0 border-destructive/35 bg-destructive/10 px-2 py-0 font-mono text-[11px] font-medium whitespace-nowrap text-red-800 dark:text-red-300"
                                    >
                                      {t('procnet.diff_badge_exited')}
                                    </Badge>
                                  </div>
                                </div>
                              </TableCell>
                              <TableCell
                                className="px-2 py-2 font-mono text-[11px] whitespace-nowrap line-through"
                                title={remoteEndpoint}
                              >
                                {remoteEndpoint}
                              </TableCell>
                              <TableCell className="px-2 py-2 font-mono text-[11px] line-through">
                                {port.state}
                              </TableCell>
                              <TableCell className="ps-2 pe-3 py-2 text-right font-mono text-[11px] line-through">
                                {port.pid > 0
                                  ? `${port.pid}${port.process ? ` · ${port.process}` : ''}`
                                  : t('procnet.unknown_pid')}
                              </TableCell>
                            </TableRow>
                          );
                        })}
                      </TableBody>
                    </Table>
                  )}
                </ScrollArea>
                {filteredPorts.length > PORT_PAGE_SIZE && (
                  <div
                    className="flex shrink-0 items-center justify-between gap-2 border-t border-border/60 px-3 py-2 text-xs text-muted-foreground"
                    data-testid="procnet-port-pagination"
                  >
                    <span className="font-mono tabular-nums">
                      {(safePortPage - 1) * PORT_PAGE_SIZE + 1}–
                      {Math.min(safePortPage * PORT_PAGE_SIZE, filteredPorts.length)} /{' '}
                      {filteredPorts.length}
                    </span>
                    <div className="flex items-center gap-1">
                      <Button
                        size="xs"
                        variant="outline"
                        disabled={safePortPage <= 1}
                        data-testid="procnet-port-prev-page"
                        onClick={() => setPortPage((p) => Math.max(1, p - 1))}
                      >
                        {t('common.previous')}
                      </Button>
                      <span className="px-2 font-mono tabular-nums">
                        {safePortPage} / {totalPortPages}
                      </span>
                      <Button
                        size="xs"
                        variant="outline"
                        disabled={safePortPage >= totalPortPages}
                        data-testid="procnet-port-next-page"
                        onClick={() => setPortPage((p) => Math.min(totalPortPages, p + 1))}
                      >
                        {t('common.next')}
                      </Button>
                    </div>
                  </div>
                )}
              </section>
            )}
          </div>

          {activeInspectorPid !== null && (
            <SelectedProcessInspector
              selectedPid={activeInspectorPid}
              proc={selectedExitedProc ?? linkedProcForSelected}
              isExitedSnapshotProc={Boolean(selectedExitedProc)}
              parentProc={selectedExitedProc ? null : selectedLineage.parent}
              childProcs={selectedExitedProc ? [] : selectedLineage.children}
              linkedPorts={selectedExitedProc ? [] : linkedPortsForSelected}
              siteEndpointPort={siteEndpointPort}
              previousPidEntry={
                pidHistoryStack.length > 0 ? pidHistoryStack[pidHistoryStack.length - 1] : null
              }
              ident={
                selectedExitedProc
                  ? exitedIdentAndTags.ident
                  : linkedProcForSelected
                    ? identByPid.get(linkedProcForSelected.pid)
                    : undefined
              }
              tags={
                selectedExitedProc
                  ? exitedIdentAndTags.tags
                  : linkedProcForSelected
                    ? (tagsByPid.get(linkedProcForSelected.pid) ?? [])
                    : []
              }
              matchedTagDetails={
                selectedExitedProc
                  ? exitedIdentAndTags.details
                  : linkedProcForSelected
                    ? (tagDetailsByPid.get(linkedProcForSelected.pid) ?? [])
                    : []
              }
              filterProcByLinked={filterProcByLinked}
              filterPortByLinked={filterPortByLinked}
              copiedPid={copiedPid}
              height={inspectorHeight}
              locale={locale}
              t={t}
              onHeightChange={setInspectorHeight}
              onSelectPid={handleJumpToProcessPid}
              onJumpBack={handleJumpBack}
              onToggleFilterProcByLinked={() => {
                setFilterProcByLinked((prev) => {
                  const next = !prev;
                  if (next) {
                    if (isCompactContainer) setCompactActivePane('proc');
                    else if (viewLayout === 'port') setViewLayout('split');
                  }
                  return next;
                });
              }}
              onToggleFilterPortByLinked={() => {
                setFilterPortByLinked((prev) => {
                  const next = !prev;
                  if (next) {
                    if (isCompactContainer) setCompactActivePane('port');
                    else if (viewLayout === 'proc') setViewLayout('split');
                  }
                  return next;
                });
              }}
              onCopyCommand={(proc) => void handleCopyCommand(proc)}
              onClose={clearLink}
            />
          )}
        </>
      )}
    </div>
  );
};
