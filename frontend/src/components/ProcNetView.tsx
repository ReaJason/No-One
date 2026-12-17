import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  Cancel01Icon,
  CheckmarkCircle02Icon,
  Copy01Icon,
  CpuIcon,
  Delete02Icon,
  Link01Icon,
  NetworkIcon,
  RefreshIcon,
  Search01Icon,
  Tag01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, classifyError, formatErrorHint, type AppError } from '@/api';
import { ErrorFeedbackPanel } from '@/components/ErrorFeedbackPanel';
import { EmptyState, type EmptyAction, type EmptyStateProps } from '@/components/empty/EmptyState';
import { DiagnosticsWireframe } from '@/components/empty/EmptyWireframes';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { ScrollArea } from '@/components/ui/scroll-area';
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
import { TooltipLabel } from '@/components/ui/tooltip';
import { ZhHeadingText } from '@/components/ui/zh-heading-text';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import {
  KEY_SIGNATURE_CATEGORIES,
  analyzeProcessList,
  formatHostClue,
  formatProcessHeuristic,
  formatSignatureMatchType,
  highestHeuristicSeverity,
  isImportantSignatureCategory,
  localizedCategoryLabel,
  localizedCmdKeywordDesc,
  localizedCmdKeywordName,
  localizedSignatureDesc,
  localizedSignatureName,
  localizedSignatureVendor,
  pickLocalizedText,
  signatureCategoryTone,
  type ProcessIdentification,
} from '@/lib/processSignatures';
import {
  compileProcessTagRules,
  formatProcessTagRuleLabel,
  matchProcessTags,
  processTagBadgeClass,
  processTagDotClass,
  processTagRowAccentClass,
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
} from '@/types';

interface Props {
  site: Site;
  offlineCachedMode?: boolean;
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
      return 'border-status-ok/30 bg-status-ok/15 text-status-ok';
    case 'ESTABLISHED':
      return 'border-primary/30 bg-primary/15 text-primary';
    case 'UNCONN':
      return 'border-status-warn/30 bg-status-warn/15 text-status-warn';
    default:
      return 'border-border bg-muted/60 text-muted-foreground';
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
  onOpenSettings,
  onOpenTagSettings,
  onBackToDiagnostics,
  onReconnect,
  reconnecting = false,
}) => {
  const { t, locale } = useI18n();
  const { rules: tagRules } = useSyncedProcessTagRules();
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
  const [onlyWithPorts, setOnlyWithPorts] = useState(false);
  const [onlyAnomalous, setOnlyAnomalous] = useState(false);
  const [profileExpanded, setProfileExpanded] = useState(false);
  const [selectedTagId, setSelectedTagId] = useState<string | null>(null);
  const [portQuery, setPortQuery] = useState('');
  const [portStateFilter, setPortStateFilter] = useState<PortStateFilter>('all');
  const [portPage, setPortPage] = useState(1);
  const PORT_PAGE_SIZE = 50;

  const [selectedPid, setSelectedPid] = useState<number | null>(null);
  const [filterProcByLinked, setFilterProcByLinked] = useState(false);
  const [filterPortByLinked, setFilterPortByLinked] = useState(false);
  const [scrollTarget, setScrollTarget] = useState<{
    pane: 'proc' | 'port';
    pid: number;
    seq: number;
  } | null>(null);
  const [copiedPid, setCopiedPid] = useState<number | null>(null);

  const abortRef = useRef<AbortController | null>(null);
  const copiedTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const procRowRefs = useRef<Map<number, HTMLTableRowElement>>(new Map());
  const portRowRefs = useRef<Map<string, HTMLTableRowElement>>(new Map());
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

  const tagsByPid = useMemo(() => {
    const byPid = new Map<number, ProcessTagRule[]>();
    for (const proc of processes) {
      const matched = matchProcessTags(proc, compiledTagRules);
      if (matched.length > 0) {
        byPid.set(proc.pid, matched);
      }
    }
    return byPid;
  }, [compiledTagRules, processes]);

  const applyHistoryEntry = useCallback((entry: ProcNetHistoryEntry) => {
    setSelectedHistoryId(entry.id);
    if (entry.response) {
      setRawProcesses(entry.response.processes ?? []);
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
  }, []);

  const loadHistory = useCallback(
    async (selectLatest = false): Promise<ProcNetHistoryEntry[]> => {
      try {
        const res = await api.listSiteProcNetHistory(site.id);
        const list = res.entries ?? [];
        setHistory(list);
        if (selectLatest && list.length > 0) {
          applyHistoryEntry(list[0]);
        }
        return list;
      } catch {
        // non-blocking history fetch
        return [];
      } finally {
        setHistoryLoading(false);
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
      setLoadingMode(mode);
      setErrorRaw(null);
      try {
        const resp = await api.collectSiteProcNet(site.id, { mode }, ctrl.signal);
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
        void loadHistory(false).then(() => {
          // Select newest persisted record after live refresh.
          void api
            .listSiteProcNetHistory(site.id, 1)
            .then((latest) => {
              if (latest.entries?.[0]) {
                setSelectedHistoryId(latest.entries[0].id);
              }
            })
            .catch(() => {});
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

  const handleClearHistory = useCallback(async () => {
    if (offlineCachedMode || history.length === 0) return;
    try {
      await api.clearSiteProcNetHistory(site.id);
      setHistory([]);
      setSelectedHistoryId('');
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    }
  }, [history.length, offlineCachedMode, site.id]);

  useEffect(() => {
    let cancelled = false;
    setHistory([]);
    setSelectedHistoryId('');
    setHistoryLoading(true);
    if (isArchived && !offlineCachedMode) {
      setHistoryLoading(false);
      return;
    }
    void loadHistory(true).then((list) => {
      if (cancelled) return;
      if (!offlineCachedMode && !isArchived && list.length === 0) {
        void runCollect('all', true);
      }
    });
    return () => {
      cancelled = true;
      abortRef.current?.abort();
    };
  }, [isArchived, loadHistory, offlineCachedMode, runCollect]);

  const baseFilteredProcesses = useMemo(() => {
    const q = procQuery.trim().toLowerCase();
    return processes.filter((p) => {
      if (filterProcByLinked && selectedPid !== null && p.pid !== selectedPid) return false;
      if (onlyWithPorts && p.port_count <= 0) return false;
      const ident = identByPid.get(p.pid);
      if (onlyAnomalous && (!ident || ident.heuristics.length === 0)) return false;
      if (!q) return true;
      const tags = tagsByPid.get(p.pid) ?? [];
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
    filterProcByLinked,
    identByPid,
    locale,
    onlyAnomalous,
    onlyWithPorts,
    procQuery,
    processes,
    selectedPid,
    t,
    tagsByPid,
  ]);

  const tagHitCounts = useMemo(() => {
    const counts = new Map<string, { rule: ProcessTagRule; count: number }>();
    for (const proc of baseFilteredProcesses) {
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
  }, [baseFilteredProcesses, compiledTagRules, tagsByPid]);

  const activeSelectedTagId = useMemo(
    () =>
      selectedTagId && tagHitCounts.some((item) => item.rule.id === selectedTagId)
        ? selectedTagId
        : null,
    [selectedTagId, tagHitCounts]
  );

  const filteredProcesses = useMemo(() => {
    if (!activeSelectedTagId) return baseFilteredProcesses;
    return baseFilteredProcesses.filter((p) => {
      const tags = tagsByPid.get(p.pid);
      return Boolean(tags && tags.some((tag) => tag.id === activeSelectedTagId));
    });
  }, [activeSelectedTagId, baseFilteredProcesses, tagsByPid]);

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

  const filteredPorts = useMemo(() => {
    const q = portQuery.trim().toLowerCase();
    const matched = ports.filter((pt) => {
      if (filterPortByLinked && selectedPid !== null && pt.pid !== selectedPid) return false;
      if (portStateFilter !== 'all' && pt.state !== portStateFilter) return false;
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
    if (siteEndpointPort === null) return matched;
    const pinned: typeof matched = [];
    const rest: typeof matched = [];
    for (const pt of matched) {
      if (pt.local_port === siteEndpointPort) pinned.push(pt);
      else rest.push(pt);
    }
    return [...pinned, ...rest];
  }, [filterPortByLinked, portQuery, portStateFilter, ports, selectedPid, siteEndpointPort]);

  const linkedPortCountForSelected = useMemo(() => {
    if (selectedPid === null) return 0;
    let count = 0;
    for (const pt of ports) {
      if (pt.pid === selectedPid) count++;
    }
    return count;
  }, [ports, selectedPid]);

  const linkedProcForSelected = useMemo(() => {
    if (selectedPid === null) return null;
    return processes.find((p) => p.pid === selectedPid) ?? null;
  }, [processes, selectedPid]);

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
    if (!scrollTarget) return;
    if (scrollTarget.pane === 'proc') {
      const el = procRowRefs.current.get(scrollTarget.pid);
      el?.scrollIntoView({ behavior: 'smooth', block: 'center' });
    } else {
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
  }, [filteredPorts, filteredProcesses, safePortPage, scrollTarget]);

  const handleSelectProcess = useCallback(
    (pid: number, forceJumpToPorts = false) => {
      if (!forceJumpToPorts && selectedPid === pid) {
        setSelectedPid(null);
        setFilterProcByLinked(false);
        setFilterPortByLinked(false);
        return;
      }
      setSelectedPid(pid);
      if (forceJumpToPorts) {
        setPortQuery('');
        setPortStateFilter('all');
        setFilterPortByLinked(false);
      }
      setScrollTarget((prev) => ({ pane: 'port', pid, seq: (prev?.seq ?? 0) + 1 }));
    },
    [selectedPid]
  );

  const handleSelectPort = useCallback(
    (pid: number, forceJumpToProc = false) => {
      if (pid <= 0) return;
      if (!forceJumpToProc && selectedPid === pid) {
        setSelectedPid(null);
        setFilterProcByLinked(false);
        setFilterPortByLinked(false);
        return;
      }
      setSelectedPid(pid);
      if (forceJumpToProc) {
        setProcQuery('');
        setOnlyWithPorts(false);
        setOnlyAnomalous(false);
        setSelectedTagId(null);
        setFilterProcByLinked(false);
      }
      setScrollTarget((prev) => ({ pane: 'proc', pid, seq: (prev?.seq ?? 0) + 1 }));
    },
    [selectedPid]
  );

  const clearLink = useCallback(() => {
    setSelectedPid(null);
    setFilterProcByLinked(false);
    setFilterPortByLinked(false);
  }, []);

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

  const activeHistoryEntry = history.find((item) => item.id === selectedHistoryId) ?? null;
  const initialLoading =
    (historyLoading && meta === null) || (loadingMode === 'all' && meta === null);

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-3 overflow-hidden" data-testid="procnet-view">
      <div className="flex shrink-0 flex-wrap items-center justify-between gap-3">
        <div className="min-w-0">
          <h2 className="flex items-center gap-2 text-base font-semibold text-foreground">
            <HugeiconsIcon icon={CpuIcon} size={18} strokeWidth={2} className="text-primary" />
            <ZhHeadingText>{t('procnet.title')}</ZhHeadingText>
          </h2>
          <p className="text-xs text-muted-foreground">
            {activeHistoryEntry
              ? t('procnet.history_viewing', {
                  time: formatLocalDateTime(activeHistoryEntry.created_at),
                })
              : t('procnet.subtitle')}
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          {history.length > 0 && (
            <div className="flex items-center gap-2" data-testid="procnet-history-bar">
              <NativeSelect
                size="sm"
                aria-label={t('procnet.history_title')}
                data-testid="procnet-history-select"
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
                          time: formatLocalDateTime(item.created_at),
                        })
                      : t('procnet.history_item', {
                          time: formatLocalDateTime(item.created_at),
                          procs: item.process_count,
                          ports: item.port_count,
                        })}
                  </NativeSelectOption>
                ))}
              </NativeSelect>
              {!offlineCachedMode && history.length > 1 && (
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-sm"
                  aria-label={t('procnet.history_clear')}
                  data-testid="procnet-history-clear-btn"
                  onClick={() => void handleClearHistory()}
                >
                  <HugeiconsIcon icon={Delete02Icon} size={14} strokeWidth={2} />
                </Button>
              )}
            </div>
          )}
          {selectedPid !== null && (
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={clearLink}
              data-testid="procnet-clear-link-btn"
            >
              <HugeiconsIcon icon={Cancel01Icon} size={13} strokeWidth={2} />
              <span>
                {t('procnet.linked_pid_banner', { pid: selectedPid })}
                {linkedProcForSelected ? ` (${linkedProcForSelected.name})` : ''}
              </span>
            </Button>
          )}
          <Button
            type="button"
            size="sm"
            disabled={offlineCachedMode || loadingMode !== null}
            onClick={() => void runCollect('all')}
            data-testid="procnet-refresh-all-btn"
          >
            {showSpinner && loadingMode === 'all' ? (
              <Spinner className="size-3.5" />
            ) : (
              <HugeiconsIcon icon={RefreshIcon} size={14} strokeWidth={2} />
            )}
            <span>{loadingMode === 'all' ? t('procnet.scanning') : t('procnet.refresh_all')}</span>
          </Button>
        </div>
      </div>

      {error && (
        <div className="shrink-0">
          <ErrorFeedbackPanel error={error} />
        </div>
      )}

      {initialLoading ? (
        <div
          className="flex min-h-0 flex-1 flex-col gap-4 overflow-hidden"
          data-testid="procnet-skeleton"
        >
          <div className="grid shrink-0 grid-cols-2 gap-3 sm:grid-cols-4 lg:grid-cols-7">
            <Skeleton className="h-14 w-full rounded-lg" />
            <Skeleton className="h-14 w-full rounded-lg" />
            <Skeleton className="h-14 w-full rounded-lg" />
            <Skeleton className="h-14 w-full rounded-lg" />
            <Skeleton className="h-14 w-full rounded-lg" />
            <Skeleton className="h-14 w-full rounded-lg" />
            <Skeleton className="h-14 w-full rounded-lg" />
          </div>
          <div className="grid min-h-0 flex-1 grid-cols-1 grid-rows-2 gap-4 lg:grid-cols-2 lg:grid-rows-1">
            <Skeleton className="h-full min-h-0 w-full rounded-xl" />
            <Skeleton className="h-full min-h-0 w-full rounded-xl" />
          </div>
        </div>
      ) : (
        <>
          <div className="grid shrink-0 grid-cols-2 gap-2 sm:grid-cols-4 lg:grid-cols-7">
            <div className="flex items-baseline justify-between gap-2 rounded-lg border border-border bg-card px-3 py-2">
              <div className="truncate text-[11px] text-muted-foreground">
                {t('procnet.summary_procs')}
              </div>
              <div
                className="shrink-0 font-mono text-sm font-semibold text-foreground"
                data-testid="procnet-proc-count"
              >
                {summary.process_count}
              </div>
            </div>
            <div className="flex items-baseline justify-between gap-2 rounded-lg border border-border bg-card px-3 py-2">
              <div className="truncate text-[11px] text-muted-foreground">
                {t('procnet.summary_ports')}
              </div>
              <div
                className="shrink-0 font-mono text-sm font-semibold text-foreground"
                data-testid="procnet-port-count"
              >
                {summary.port_count}
              </div>
            </div>
            <div className="flex items-baseline justify-between gap-2 rounded-lg border border-status-ok/25 bg-status-ok/5 px-3 py-2">
              <div className="truncate text-[11px] text-status-ok">
                {t('procnet.summary_listening')}
              </div>
              <div className="shrink-0 font-mono text-sm font-semibold text-status-ok">
                {summary.listening_count}
              </div>
            </div>
            <div className="flex items-baseline justify-between gap-2 rounded-lg border border-primary/25 bg-primary/5 px-3 py-2">
              <div className="truncate text-[11px] text-primary">
                {t('procnet.summary_established')}
              </div>
              <div className="shrink-0 font-mono text-sm font-semibold text-primary">
                {summary.established_count}
              </div>
            </div>
            <div className="flex items-baseline justify-between gap-2 rounded-lg border border-border bg-card px-3 py-2">
              <div className="truncate text-[11px] text-muted-foreground">
                {t('procnet.summary_correlated')}
              </div>
              <div className="shrink-0 font-mono text-sm font-semibold text-foreground">
                {summary.correlated_pid_count}
              </div>
            </div>
            <div className="flex items-baseline justify-between gap-2 rounded-lg border border-border bg-card px-3 py-2">
              <div className="truncate text-[11px] text-muted-foreground">
                {t('procnet.summary_duration')}
              </div>
              <div className="shrink-0 font-mono text-sm font-semibold text-foreground">
                {meta ? `${meta.durationMs} ms` : '-'}
              </div>
            </div>
            <div className="flex items-baseline justify-between gap-2 rounded-lg border border-border bg-card px-3 py-2">
              <div className="shrink-0 text-[11px] text-muted-foreground">
                {t('procnet.summary_backend')}
              </div>
              <div className="min-w-0 truncate font-mono text-xs font-medium text-foreground">
                {meta ? `${meta.os || '-'} / ${meta.backend || '-'}` : '-'}
              </div>
            </div>
          </div>

          {meta?.truncated && (
            <Alert className="shrink-0">
              <HugeiconsIcon icon={Alert02Icon} size={15} strokeWidth={2} />
              <AlertDescription>{t('procnet.truncated_banner')}</AlertDescription>
            </Alert>
          )}

          {meta && meta.warnings.length > 0 && (
            <Alert className="shrink-0">
              <HugeiconsIcon icon={Alert02Icon} size={15} strokeWidth={2} />
              <AlertDescription className="font-mono text-xs">
                {meta.warnings.join(' · ')}
              </AlertDescription>
            </Alert>
          )}

          {processes.length > 0 &&
            (activeKeyFindingCategories.length > 0 ||
              hostAnalysis.hostClues.length > 0 ||
              hostAnalysis.suspiciousCount > 0) && (
              <section
                className="flex shrink-0 flex-col gap-2 rounded-xl border border-border bg-card px-3 py-2"
                data-testid="procnet-host-profile"
              >
                <div className="flex items-center justify-between gap-2">
                  <ScrollArea
                    orientation="horizontal"
                    variant="compact"
                    className="min-w-0 flex-1"
                    viewportClassName="flex items-center gap-2 py-0"
                  >
                    <span className="text-xs font-semibold text-foreground">
                      {t('procnet.profile_title')}
                    </span>
                    <Badge variant="secondary" className="font-mono text-[10px]">
                      {t('procnet.profile_identified_ratio', {
                        identified: hostAnalysis.identifiedCount,
                        total: hostAnalysis.totalCount,
                      })}
                    </Badge>
                    {hostAnalysis.suspiciousCount > 0 && (
                      <button
                        type="button"
                        onClick={() => setOnlyAnomalous((v) => !v)}
                        data-testid="procnet-profile-anomalous-btn"
                        className={cn(
                          'inline-flex cursor-pointer items-center gap-1 rounded-md border px-2 py-0 text-[10px] font-medium transition-colors',
                          processTagBadgeClass('danger'),
                          onlyAnomalous && 'ring-2 ring-ring/50'
                        )}
                      >
                        <HugeiconsIcon icon={Alert02Icon} size={11} strokeWidth={2} />
                        <span>
                          {t('procnet.profile_suspicious_count', {
                            count: hostAnalysis.suspiciousCount,
                          })}
                        </span>
                      </button>
                    )}
                    {activeKeyFindingCategories.map((cat) => {
                      const items = hostAnalysis.keyFindings[cat] ?? [];
                      const tone = signatureCategoryTone(cat);
                      return (
                        <Badge
                          key={cat}
                          variant="outline"
                          className={cn('text-[10px] font-medium', processTagBadgeClass(tone))}
                        >
                          <span className={cn('size-1.5 rounded-full', processTagDotClass(tone))} />
                          <span>{localizedCategoryLabel(cat, locale)}</span>
                          <span className="font-mono opacity-80">{items.length}</span>
                        </Badge>
                      );
                    })}
                    {hostAnalysis.hostClues.map((clue) => (
                      <Badge
                        key={clue}
                        variant="outline"
                        className="text-[10px] text-muted-foreground"
                      >
                        {formatHostClue(clue, t)}
                      </Badge>
                    ))}
                  </ScrollArea>

                  {activeKeyFindingCategories.length > 0 && (
                    <Button
                      type="button"
                      size="xs"
                      variant="ghost"
                      onClick={() => setProfileExpanded((v) => !v)}
                      data-testid="procnet-profile-toggle-btn"
                    >
                      {profileExpanded
                        ? t('procnet.profile_toggle_collapse')
                        : t('procnet.profile_toggle_expand')}
                    </Button>
                  )}
                </div>

                {profileExpanded && activeKeyFindingCategories.length > 0 && (
                  <ScrollArea
                    className="max-h-36 border-t border-border/60"
                    viewportClassName="grid grid-cols-1 gap-2 pt-2 pr-4 md:grid-cols-2 xl:grid-cols-3"
                    viewportProps={{ 'data-testid': 'procnet-profile-details' }}
                  >
                    {activeKeyFindingCategories.map((cat) => {
                      const items = hostAnalysis.keyFindings[cat] ?? [];
                      const tone = signatureCategoryTone(cat);
                      return (
                        <div
                          key={cat}
                          className="flex flex-col gap-1 rounded-lg border border-border/60 bg-muted/20 p-2"
                        >
                          <div className="flex items-center gap-1 text-[11px] font-medium text-foreground">
                            <span
                              className={cn('size-1.5 rounded-full', processTagDotClass(tone))}
                            />
                            <span>{localizedCategoryLabel(cat, locale)}</span>
                          </div>
                          <div className="flex flex-wrap gap-1">
                            {items.map((item) => {
                              const label = pickLocalizedText(locale, item.name, item.nameEn);
                              return (
                                <button
                                  key={`${item.name}-${item.processName}`}
                                  type="button"
                                  onClick={() => {
                                    setOnlyWithPorts(false);
                                    setProcQuery(item.processName);
                                  }}
                                  title={`${label} (${pickLocalizedText(locale, item.vendor, item.vendorEn)})`}
                                  className="inline-flex max-w-full cursor-pointer items-center gap-1 rounded border border-border/70 bg-background px-2 py-0 text-[10px] text-foreground transition-colors hover:border-primary/40 hover:text-primary"
                                >
                                  <span className="truncate">{label}</span>
                                  {item.count > 1 && (
                                    <span className="shrink-0 font-mono text-muted-foreground">
                                      ×{item.count}
                                    </span>
                                  )}
                                </button>
                              );
                            })}
                          </div>
                        </div>
                      );
                    })}
                  </ScrollArea>
                )}
              </section>
            )}

          {linkedProcForSelected &&
            (() => {
              const selectedIdent = identByPid.get(linkedProcForSelected.pid);
              const hasSelectedFingerprint = Boolean(
                selectedIdent &&
                (selectedIdent.signature ||
                  selectedIdent.cmdKeywords.length > 0 ||
                  selectedIdent.heuristics.length > 0)
              );
              return (
                <section className="shrink-0 rounded-xl border border-primary/30 bg-card">
                  <ScrollArea
                    className="max-h-28"
                    viewportClassName="flex flex-col gap-2 py-2 pr-4 pl-3"
                    viewportProps={{ 'data-testid': 'procnet-selected-proc-card' }}
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="flex min-w-0 flex-wrap items-center gap-2">
                        <Badge variant="secondary" className="font-mono text-[11px]">
                          PID {linkedProcForSelected.pid}
                        </Badge>
                        {linkedProcForSelected.ppid > 0 && (
                          <span className="font-mono text-[11px] text-muted-foreground">
                            {t('procnet.ppid_label', { ppid: linkedProcForSelected.ppid })}
                          </span>
                        )}
                        <span className="text-xs font-semibold text-foreground">
                          {linkedProcForSelected.name || '-'}
                        </span>
                        {linkedProcForSelected.user && (
                          <span className="font-mono text-[11px] text-muted-foreground">
                            {linkedProcForSelected.user}
                          </span>
                        )}
                        {linkedProcForSelected.state && (
                          <Badge variant="outline" className="font-mono text-[10px]">
                            {linkedProcForSelected.state}
                          </Badge>
                        )}
                        {linkedProcForSelected.port_count > 0 && (
                          <Badge
                            variant="outline"
                            className="border-primary/30 bg-primary/10 font-mono text-[10px] text-primary"
                          >
                            {t('procnet.linked_ports_count', {
                              count: linkedProcForSelected.port_count,
                            })}
                          </Badge>
                        )}
                        {(tagsByPid.get(linkedProcForSelected.pid) ?? []).map((tag) => (
                          <Badge
                            key={tag.id}
                            variant="outline"
                            className={cn(
                              'text-[10px] font-medium',
                              processTagBadgeClass(tag.tone)
                            )}
                          >
                            <span
                              className={cn('size-1.5 rounded-full', processTagDotClass(tag.tone))}
                            />
                            <span>{formatProcessTagRuleLabel(tag, t)}</span>
                          </Badge>
                        ))}
                      </div>

                      <div className="flex items-center gap-2">
                        {linkedProcForSelected.command?.trim() && (
                          <Button
                            type="button"
                            size="xs"
                            variant="outline"
                            onClick={() => void handleCopyCommand(linkedProcForSelected)}
                            data-testid="procnet-selected-copy-cmd-btn"
                          >
                            <HugeiconsIcon
                              icon={
                                copiedPid === linkedProcForSelected.pid
                                  ? CheckmarkCircle02Icon
                                  : Copy01Icon
                              }
                              size={12}
                              strokeWidth={2}
                            />
                            <span>
                              {copiedPid === linkedProcForSelected.pid
                                ? t('procnet.copied_command')
                                : t('procnet.copy_command')}
                            </span>
                          </Button>
                        )}
                        <Button
                          type="button"
                          size="icon-xs"
                          variant="ghost"
                          aria-label={t('procnet.clear_link')}
                          title={t('procnet.clear_link')}
                          onClick={clearLink}
                          data-testid="procnet-selected-close-btn"
                        >
                          <HugeiconsIcon icon={Cancel01Icon} size={13} strokeWidth={2} />
                        </Button>
                      </div>
                    </div>

                    {hasSelectedFingerprint && selectedIdent && (
                      <div
                        className="flex flex-col gap-2 rounded-lg border border-border/70 bg-muted/25 p-3 text-xs"
                        data-testid="procnet-selected-fingerprint"
                      >
                        {selectedIdent.signature && (
                          <div className="flex flex-col gap-1">
                            <div className="flex flex-wrap items-center gap-2">
                              <span className="text-[11px] font-medium text-muted-foreground">
                                {t('procnet.fingerprint_section_title')}
                              </span>
                              <Badge
                                variant="outline"
                                className={cn(
                                  'text-[10px] font-medium',
                                  processTagBadgeClass(
                                    signatureCategoryTone(selectedIdent.signature.cat)
                                  )
                                )}
                              >
                                {localizedSignatureName(selectedIdent.signature, locale)}
                              </Badge>
                              <Badge variant="secondary" className="text-[10px]">
                                {t('procnet.fingerprint_category')}:{' '}
                                {localizedCategoryLabel(selectedIdent.signature.cat, locale)}
                              </Badge>
                              <span className="font-mono text-[11px] text-muted-foreground">
                                {t('procnet.fingerprint_vendor')}:{' '}
                                {localizedSignatureVendor(selectedIdent.signature, locale)}
                              </span>
                              {selectedIdent.matchType && (
                                <span className="font-mono text-[10px] text-muted-foreground/80">
                                  {formatSignatureMatchType(selectedIdent.matchType, t)}
                                </span>
                              )}
                            </div>
                            <p className="text-[11px] leading-relaxed text-muted-foreground">
                              {localizedSignatureDesc(selectedIdent.signature, locale)}
                            </p>
                          </div>
                        )}

                        {selectedIdent.cmdKeywords.length > 0 && (
                          <div className="flex flex-wrap items-center gap-2">
                            <span className="text-[11px] font-medium text-muted-foreground">
                              {t('settings.proc_tags_tester_cmd_tool')}
                            </span>
                            {selectedIdent.cmdKeywords.map((kw) => (
                              <Badge
                                key={kw.name}
                                variant="outline"
                                className={cn(
                                  'text-[10px] font-medium',
                                  processTagBadgeClass('warn')
                                )}
                                title={localizedCmdKeywordDesc(kw, locale)}
                              >
                                {localizedCmdKeywordName(kw, locale)}
                              </Badge>
                            ))}
                          </div>
                        )}

                        {selectedIdent.heuristics.length > 0 && (
                          <div className="flex flex-col gap-1">
                            <span className="text-[11px] font-medium text-destructive">
                              {t('procnet.fingerprint_heuristics')}
                            </span>
                            {selectedIdent.heuristics.map((flag, idx) => (
                              <div
                                key={`${flag.code}-${idx}`}
                                className={cn(
                                  'flex items-center gap-2 text-[11px]',
                                  flag.severity === 'high' ? 'text-destructive' : 'text-status-warn'
                                )}
                              >
                                <HugeiconsIcon
                                  icon={Alert02Icon}
                                  size={12}
                                  strokeWidth={2}
                                  className="shrink-0"
                                />
                                <span>{formatProcessHeuristic(flag, t)}</span>
                              </div>
                            ))}
                          </div>
                        )}
                      </div>
                    )}

                    <div className="flex flex-col gap-1">
                      <div className="text-[11px] font-medium text-muted-foreground">
                        {t('procnet.command_line_label')}
                      </div>
                      {linkedProcForSelected.command?.trim() ? (
                        <ScrollArea
                          as="pre"
                          orientation="both"
                          className="max-h-20 rounded-lg border border-border/70 bg-muted/40"
                          viewportClassName="p-2 pr-4 pb-4 font-mono text-xs leading-relaxed break-all whitespace-pre-wrap text-foreground select-text"
                          viewportProps={{ 'data-testid': 'procnet-selected-command' }}
                          padContent={false}
                        >
                          {linkedProcForSelected.command.trim()}
                        </ScrollArea>
                      ) : (
                        <div
                          className="rounded-lg border border-border/60 bg-muted/20 px-3 py-2 text-xs text-muted-foreground"
                          data-testid="procnet-selected-command-empty"
                        >
                          {t('procnet.no_command')}
                        </div>
                      )}
                    </div>
                  </ScrollArea>
                </section>
              );
            })()}

          <div className="grid min-h-0 flex-1 grid-cols-1 grid-rows-2 gap-4 overflow-hidden lg:grid-cols-2 lg:grid-rows-1">
            {/* 独立面板 1：进程列表 */}
            <section
              className="flex min-h-0 flex-col overflow-hidden rounded-xl border border-border bg-card"
              data-testid="procnet-proc-panel"
            >
              <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-border/70 px-3 py-2">
                <div className="flex items-center gap-2">
                  <HugeiconsIcon
                    icon={CpuIcon}
                    size={15}
                    strokeWidth={2}
                    className="text-muted-foreground"
                  />
                  <h3 className="text-sm font-semibold text-foreground">
                    {t('procnet.panel_processes')}
                  </h3>
                  <Badge variant="secondary" className="font-mono text-[11px]">
                    {filteredProcesses.length}
                  </Badge>
                </div>

                <div className="flex items-center gap-2">
                  {hostAnalysis.suspiciousCount > 0 && (
                    <Button
                      type="button"
                      size="xs"
                      variant={onlyAnomalous ? 'secondary' : 'ghost'}
                      onClick={() => setOnlyAnomalous((v) => !v)}
                      data-testid="procnet-only-anomalous-btn"
                    >
                      <HugeiconsIcon
                        icon={Alert02Icon}
                        size={12}
                        strokeWidth={2}
                        className="text-destructive"
                      />
                      <span>{t('procnet.only_anomalous')}</span>
                    </Button>
                  )}
                  <Button
                    type="button"
                    size="xs"
                    variant={onlyWithPorts ? 'secondary' : 'ghost'}
                    onClick={() => setOnlyWithPorts((v) => !v)}
                    data-testid="procnet-only-with-ports-btn"
                  >
                    <HugeiconsIcon icon={Link01Icon} size={12} strokeWidth={2} />
                    <span>{t('procnet.only_with_ports')}</span>
                  </Button>
                  {onOpenTagSettings && (
                    <TooltipLabel content={t('procnet.configure_tags_tooltip')}>
                      <Button
                        type="button"
                        size="xs"
                        variant="ghost"
                        onClick={onOpenTagSettings}
                        data-testid="procnet-tag-settings-btn"
                      >
                        <HugeiconsIcon icon={Tag01Icon} size={12} strokeWidth={2} />
                        <span>{t('procnet.tag_rules')}</span>
                      </Button>
                    </TooltipLabel>
                  )}
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    disabled={offlineCachedMode || loadingMode !== null}
                    onClick={() => void runCollect('proc')}
                    data-testid="procnet-refresh-proc-btn"
                  >
                    {loadingMode === 'proc' ? (
                      <Spinner className="size-3" />
                    ) : (
                      <HugeiconsIcon icon={RefreshIcon} size={12} strokeWidth={2} />
                    )}
                    <span>{t('procnet.refresh_proc')}</span>
                  </Button>
                </div>
              </div>

              <div className="flex shrink-0 flex-wrap items-center gap-2 border-b border-border/50 bg-muted/20 px-3 py-2">
                <div className="relative min-w-0 flex-1">
                  <HugeiconsIcon
                    icon={Search01Icon}
                    size={13}
                    strokeWidth={2}
                    className="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-muted-foreground"
                  />
                  <Input
                    value={procQuery}
                    onChange={(e) => setProcQuery(e.target.value)}
                    placeholder={t('procnet.search_proc_placeholder')}
                    className="h-7 pl-8 text-xs"
                    data-testid="procnet-proc-search"
                  />
                </div>
                {selectedPid !== null && (
                  <div className="flex items-center gap-1 rounded-md border border-primary/30 bg-primary/10 px-2 py-1 text-[11px] leading-none text-primary">
                    <HugeiconsIcon icon={Link01Icon} size={11} strokeWidth={2} />
                    <span className="font-mono">PID {selectedPid}</span>
                    <button
                      type="button"
                      onClick={() => setFilterProcByLinked((v) => !v)}
                      className={cn(
                        'ml-1 rounded px-1 py-0 transition-colors hover:bg-primary/15',
                        filterProcByLinked && 'bg-primary text-primary-foreground'
                      )}
                    >
                      {t('procnet.only_linked_pid')}
                    </button>
                    <button
                      type="button"
                      onClick={clearLink}
                      className="rounded px-1 hover:bg-primary/15"
                    >
                      {t('procnet.clear_link')}
                    </button>
                  </div>
                )}
              </div>

              {tagHitCounts.length > 0 && (
                <ScrollArea
                  orientation="horizontal"
                  variant="compact"
                  className="shrink-0 border-b border-border/50 bg-muted/10"
                  viewportClassName="flex items-center gap-2 px-3 py-1"
                  viewportProps={{ 'data-testid': 'procnet-tag-filter-bar' }}
                >
                  <HugeiconsIcon
                    icon={Tag01Icon}
                    size={12}
                    strokeWidth={2}
                    className="shrink-0 text-muted-foreground"
                  />
                  {tagHitCounts.map(({ rule, count }) => {
                    const active = activeSelectedTagId === rule.id;
                    return (
                      <button
                        key={rule.id}
                        type="button"
                        data-testid={`procnet-tag-filter-${rule.id}`}
                        aria-pressed={active}
                        onClick={() =>
                          setSelectedTagId((prev) => (prev === rule.id ? null : rule.id))
                        }
                        className={cn(
                          'inline-flex cursor-pointer items-center gap-1 rounded-md border px-2 py-1 text-[11px] leading-none font-medium transition-all',
                          processTagBadgeClass(rule.tone),
                          active
                            ? 'ring-2 ring-ring/50 ring-offset-1 ring-offset-card'
                            : 'opacity-85 hover:opacity-100'
                        )}
                      >
                        <span
                          className={cn('size-1.5 rounded-full', processTagDotClass(rule.tone))}
                        />
                        <span>{formatProcessTagRuleLabel(rule, t)}</span>
                        <span className="font-mono text-[10px] opacity-80">{count}</span>
                      </button>
                    );
                  })}
                  {activeSelectedTagId && (
                    <button
                      type="button"
                      onClick={() => setSelectedTagId(null)}
                      className="ml-auto cursor-pointer text-[11px] text-muted-foreground hover:text-foreground"
                    >
                      {t('procnet.clear_tag_filter')}
                    </button>
                  )}
                </ScrollArea>
              )}

              <ScrollArea
                orientation="both"
                className="min-h-0 flex-1"
                viewportClassName="pr-4 pb-4"
                viewportProps={{ 'data-testid': 'procnet-proc-scroll' }}
              >
                {filteredProcesses.length === 0 ? (
                  <EmptyState
                    size="row"
                    announce
                    title={t('procnet.empty_procs')}
                    actions={
                      procQuery ||
                      onlyWithPorts ||
                      onlyAnomalous ||
                      filterProcByLinked ||
                      activeSelectedTagId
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
                              },
                            },
                          ]
                        : undefined
                    }
                  />
                ) : (
                  <Table containerClassName="overflow-visible">
                    <TableHeader className="sticky top-0 z-10 bg-card">
                      <TableRow>
                        <TableHead className="w-20">{t('procnet.col_pid')}</TableHead>
                        <TableHead>{t('procnet.col_process')}</TableHead>
                        <TableHead className="w-20">{t('procnet.col_user')}</TableHead>
                        <TableHead className="w-24 text-right">
                          {t('procnet.col_ports_link')}
                        </TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {filteredProcesses.map((proc) => {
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
                            key={proc.pid}
                            ref={(el) => {
                              if (el) procRowRefs.current.set(proc.pid, el);
                              else procRowRefs.current.delete(proc.pid);
                            }}
                            onClick={() => handleSelectProcess(proc.pid)}
                            data-testid={`procnet-proc-row-${proc.pid}`}
                            data-selected={isSelected ? 'true' : 'false'}
                            data-tagged={rowTaggedTone}
                            className={cn(
                              'cursor-pointer transition-colors',
                              rowAccent,
                              isSelected && 'bg-primary/12 hover:bg-primary/15'
                            )}
                          >
                            <TableCell className="font-mono text-xs font-semibold text-foreground">
                              {proc.pid}
                            </TableCell>
                            <TableCell className="max-w-[340px]">
                              <div className="flex flex-wrap items-center gap-1">
                                <div className="min-w-0 truncate text-xs font-medium text-foreground">
                                  {proc.name || '-'}
                                </div>
                                {heuristicSeverity && (
                                  <TooltipLabel content={heuristicSummary}>
                                    <Badge
                                      variant="outline"
                                      data-testid={`procnet-proc-heuristic-${proc.pid}`}
                                      className={cn(
                                        'h-4 shrink-0 gap-1 px-2 py-0 text-[10px] leading-none font-medium',
                                        processTagBadgeClass(
                                          heuristicSeverity === 'high' ? 'danger' : 'warn'
                                        )
                                      )}
                                    >
                                      <HugeiconsIcon
                                        icon={Alert02Icon}
                                        size={10}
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
                                      'h-4 shrink-0 gap-1 px-2 py-0 text-[10px] leading-none font-medium',
                                      processTagBadgeClass(tag.tone)
                                    )}
                                  >
                                    <span
                                      className={cn(
                                        'size-1.5 shrink-0 rounded-full',
                                        processTagDotClass(tag.tone)
                                      )}
                                    />
                                    <span>{formatProcessTagRuleLabel(tag, t)}</span>
                                  </Badge>
                                ))}
                                {!hasSeparateCommand && copyCommandButton}
                              </div>
                              {identifiedSoftware && (
                                <div
                                  className="mt-1 truncate text-[11px] text-muted-foreground"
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
                                <div className="mt-1 flex items-center gap-1">
                                  <div
                                    className="min-w-0 flex-1 truncate font-mono text-[11px] text-muted-foreground"
                                    title={fullCommand}
                                  >
                                    {fullCommand}
                                  </div>
                                  {copyCommandButton}
                                </div>
                              )}
                            </TableCell>
                            <TableCell className="truncate font-mono text-[11px] text-muted-foreground">
                              {proc.user || '-'}
                            </TableCell>
                            <TableCell className="text-right">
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
                                      : 'border-primary/30 bg-primary/10 text-primary hover:bg-primary/20'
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

            {/* 独立面板 2：端口状态 */}
            <section
              className="flex min-h-0 flex-col overflow-hidden rounded-xl border border-border bg-card"
              data-testid="procnet-port-panel"
            >
              <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-border/70 px-3 py-2">
                <div className="flex items-center gap-2">
                  <HugeiconsIcon
                    icon={NetworkIcon}
                    size={15}
                    strokeWidth={2}
                    className="text-muted-foreground"
                  />
                  <h3 className="text-sm font-semibold text-foreground">
                    {t('procnet.panel_ports')}
                  </h3>
                  <Badge variant="secondary" className="font-mono text-[11px]">
                    {filteredPorts.length}
                  </Badge>
                </div>

                <div className="flex items-center gap-1">
                  {(['all', 'LISTEN', 'ESTABLISHED'] as PortStateFilter[]).map((st) => (
                    <Button
                      key={st}
                      type="button"
                      size="xs"
                      variant={portStateFilter === st ? 'secondary' : 'ghost'}
                      onClick={() => setPortStateFilter(st)}
                    >
                      {st === 'all'
                        ? t('procnet.state_all')
                        : st === 'LISTEN'
                          ? t('procnet.state_listen')
                          : t('procnet.state_established')}
                    </Button>
                  ))}
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    disabled={offlineCachedMode || loadingMode !== null}
                    onClick={() => void runCollect('net')}
                    data-testid="procnet-refresh-net-btn"
                  >
                    {loadingMode === 'net' ? (
                      <Spinner className="size-3" />
                    ) : (
                      <HugeiconsIcon icon={RefreshIcon} size={12} strokeWidth={2} />
                    )}
                    <span>{t('procnet.refresh_net')}</span>
                  </Button>
                </div>
              </div>

              <div className="flex shrink-0 flex-wrap items-center gap-2 border-b border-border/50 bg-muted/20 px-3 py-2">
                <div className="relative min-w-0 flex-1">
                  <HugeiconsIcon
                    icon={Search01Icon}
                    size={13}
                    strokeWidth={2}
                    className="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-muted-foreground"
                  />
                  <Input
                    value={portQuery}
                    onChange={(e) => setPortQuery(e.target.value)}
                    placeholder={t('procnet.search_port_placeholder')}
                    className="h-7 pl-8 text-xs"
                    data-testid="procnet-port-search"
                  />
                </div>
                {selectedPid !== null && (
                  <div className="flex items-center gap-1 rounded-md border border-primary/30 bg-primary/10 px-2 py-1 text-[11px] leading-none text-primary">
                    <HugeiconsIcon icon={Link01Icon} size={11} strokeWidth={2} />
                    <span className="font-mono">
                      PID {selectedPid} ·{' '}
                      {t('procnet.linked_ports_count', { count: linkedPortCountForSelected })}
                    </span>
                    <button
                      type="button"
                      onClick={() => setFilterPortByLinked((v) => !v)}
                      className={cn(
                        'ml-1 rounded px-1 py-0 transition-colors hover:bg-primary/15',
                        filterPortByLinked && 'bg-primary text-primary-foreground'
                      )}
                    >
                      {t('procnet.only_linked_pid')}
                    </button>
                    <button
                      type="button"
                      onClick={clearLink}
                      className="rounded px-1 hover:bg-primary/15"
                    >
                      {t('procnet.clear_link')}
                    </button>
                  </div>
                )}
              </div>

              <ScrollArea
                orientation="both"
                className="min-h-0 flex-1"
                viewportClassName="pr-4 pb-4"
                viewportProps={{ 'data-testid': 'procnet-port-scroll' }}
              >
                {filteredPorts.length === 0 ? (
                  <EmptyState
                    size="row"
                    announce
                    title={t('procnet.empty_ports')}
                    actions={
                      portQuery || portStateFilter !== 'all' || filterPortByLinked
                        ? [
                            {
                              label: t('procnet.clear_filters'),
                              variant: 'ghost',
                              onClick: () => {
                                setPortQuery('');
                                setPortStateFilter('all');
                                setFilterPortByLinked(false);
                              },
                            },
                          ]
                        : undefined
                    }
                  />
                ) : (
                  <Table containerClassName="overflow-visible">
                    <TableHeader className="sticky top-0 z-10 bg-card">
                      <TableRow>
                        <TableHead className="w-16">{t('procnet.col_proto')}</TableHead>
                        <TableHead>{t('procnet.col_local')}</TableHead>
                        <TableHead>{t('procnet.col_remote')}</TableHead>
                        <TableHead className="w-24">{t('procnet.col_state')}</TableHead>
                        <TableHead className="w-32 text-right">
                          {t('procnet.col_pid_link')}
                        </TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {visiblePorts.map((port) => {
                        const isSelected = selectedPid !== null && port.pid === selectedPid;
                        const portProcTags = port.pid > 0 ? (tagsByPid.get(port.pid) ?? []) : [];
                        const topPortTag = portProcTags[0];
                        return (
                          <TableRow
                            key={port.id}
                            ref={(el) => {
                              if (el) portRowRefs.current.set(port.id, el);
                              else portRowRefs.current.delete(port.id);
                            }}
                            onClick={() => handleSelectPort(port.pid)}
                            data-testid={`procnet-port-row-${port.local_port}-${port.pid}`}
                            data-selected={isSelected ? 'true' : 'false'}
                            className={cn(
                              'transition-colors',
                              port.pid > 0 && 'cursor-pointer',
                              isSelected && 'bg-primary/12 hover:bg-primary/15'
                            )}
                          >
                            <TableCell className="font-mono text-[11px] uppercase text-muted-foreground">
                              {port.protocol}
                            </TableCell>
                            <TableCell className="font-mono text-xs font-medium text-foreground">
                              {formatEndpoint(port.local_addr, port.local_port)}
                            </TableCell>
                            <TableCell className="font-mono text-[11px] text-muted-foreground">
                              {formatEndpoint(port.remote_addr, port.remote_port)}
                            </TableCell>
                            <TableCell>
                              <Badge
                                variant="outline"
                                className={cn('font-mono text-[10px]', stateBadgeClass(port.state))}
                              >
                                {port.state}
                              </Badge>
                            </TableCell>
                            <TableCell className="text-right">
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
                                    'inline-flex max-w-[136px] items-center gap-1 rounded-md border px-2 py-1 font-mono text-[11px] leading-none transition-colors',
                                    isSelected
                                      ? 'border-primary bg-primary text-primary-foreground'
                                      : topPortTag &&
                                          (topPortTag.tone === 'danger' ||
                                            topPortTag.tone === 'warn')
                                        ? processTagBadgeClass(topPortTag.tone)
                                        : 'border-primary/30 bg-primary/10 text-primary hover:bg-primary/20'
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
          </div>
        </>
      )}
    </div>
  );
};
