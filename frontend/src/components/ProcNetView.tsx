import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  Cancel01Icon,
  CheckmarkCircle02Icon,
  Copy01Icon,
  CpuIcon,
  Link01Icon,
  NetworkIcon,
  RefreshIcon,
  Search01Icon,
  Tag01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, classifyError, type AppError } from '@/api';
import { ErrorFeedbackPanel } from '@/components/ErrorFeedbackPanel';
import { EmptyState, type EmptyAction, type EmptyStateProps } from '@/components/empty/EmptyState';
import { DiagnosticsWireframe } from '@/components/empty/EmptyWireframes';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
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
  compileProcessTagRules,
  formatProcessTagRuleLabel,
  matchProcessTags,
  processTagBadgeClass,
  processTagDotClass,
  processTagRowAccentClass,
  type ProcessTagRule,
} from '@/lib/processTagRules';
import { useSyncedProcessTagRules } from '@/lib/windowSync';
import type { PortEntry, ProcessEntry, ProcNetMode, ProcNetSummary, Site } from '@/types';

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

function formatMemKB(kb?: number): string {
  if (!kb || kb <= 0) return '-';
  if (kb >= 1024 * 1024) return `${(kb / (1024 * 1024)).toFixed(1)} GB`;
  if (kb >= 1024) return `${(kb / 1024).toFixed(1)} MB`;
  return `${kb} KB`;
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
  const [loadingMode, setLoadingMode] = useState<ProcNetMode | null>(null);
  const showSpinner = useDelayedLoading(loadingMode !== null);
  const [errorRaw, setErrorRaw] = useState<unknown>(null);

  const [procQuery, setProcQuery] = useState('');
  const [onlyWithPorts, setOnlyWithPorts] = useState(false);
  const [selectedTagId, setSelectedTagId] = useState<string | null>(null);
  const [portQuery, setPortQuery] = useState('');
  const [portStateFilter, setPortStateFilter] = useState<PortStateFilter>('all');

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

  const { tagsByPid, tagHitCounts } = useMemo(() => {
    const byPid = new Map<number, ProcessTagRule[]>();
    const counts = new Map<string, { rule: ProcessTagRule; count: number }>();
    for (const proc of processes) {
      const matched = matchProcessTags(proc, compiledTagRules);
      if (matched.length === 0) continue;
      byPid.set(proc.pid, matched);
      for (const rule of matched) {
        const prev = counts.get(rule.id);
        if (prev) prev.count++;
        else counts.set(rule.id, { rule, count: 1 });
      }
    }
    const hitList = compiledTagRules
      .map((entry) => counts.get(entry.rule.id))
      .filter((item): item is { rule: ProcessTagRule; count: number } => Boolean(item));
    return { tagsByPid: byPid, tagHitCounts: hitList };
  }, [compiledTagRules, processes]);

  const activeSelectedTagId = useMemo(
    () =>
      selectedTagId && tagHitCounts.some((item) => item.rule.id === selectedTagId)
        ? selectedTagId
        : null,
    [selectedTagId, tagHitCounts]
  );

  const runCollect = useCallback(
    async (mode: ProcNetMode, silentToast = false) => {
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
      } finally {
        if (abortRef.current === ctrl) {
          abortRef.current = null;
          setLoadingMode(null);
        }
      }
    },
    [site.id]
  );

  // 点击进入 sidebar 即自动扫描并展示
  useEffect(() => {
    if (isArchived || offlineCachedMode) return;
    void runCollect('all', true);
    return () => {
      abortRef.current?.abort();
    };
  }, [isArchived, offlineCachedMode, runCollect]);

  const filteredProcesses = useMemo(() => {
    const q = procQuery.trim().toLowerCase();
    return processes.filter((p) => {
      if (filterProcByLinked && selectedPid !== null && p.pid !== selectedPid) return false;
      if (onlyWithPorts && p.port_count <= 0) return false;
      const tags = tagsByPid.get(p.pid) ?? [];
      if (activeSelectedTagId && !tags.some((tag) => tag.id === activeSelectedTagId)) return false;
      if (!q) return true;
      return (
        String(p.pid).includes(q) ||
        p.name.toLowerCase().includes(q) ||
        (p.user && p.user.toLowerCase().includes(q)) ||
        (p.command && p.command.toLowerCase().includes(q)) ||
        tags.some(
          (tag) =>
            tag.label.toLowerCase().includes(q) ||
            formatProcessTagRuleLabel(tag, t).toLowerCase().includes(q)
        )
      );
    });
  }, [
    activeSelectedTagId,
    filterProcByLinked,
    onlyWithPorts,
    procQuery,
    processes,
    selectedPid,
    t,
    tagsByPid,
  ]);

  const filteredPorts = useMemo(() => {
    const q = portQuery.trim().toLowerCase();
    return ports.filter((pt) => {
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
  }, [filterPortByLinked, portQuery, portStateFilter, ports, selectedPid]);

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

  useEffect(() => {
    if (!scrollTarget) return;
    if (scrollTarget.pane === 'proc') {
      const el = procRowRefs.current.get(scrollTarget.pid);
      el?.scrollIntoView({ behavior: 'smooth', block: 'center' });
    } else {
      const firstPort = filteredPorts.find((pt) => pt.pid === scrollTarget.pid);
      if (firstPort) {
        const el = portRowRefs.current.get(firstPort.id);
        el?.scrollIntoView({ behavior: 'smooth', block: 'center' });
      }
    }
  }, [filteredPorts, filteredProcesses, scrollTarget]);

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

  if (isArchived) {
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

  if (offlineCachedMode) {
    return (
      <EmptyState
        size="page"
        icon={{ name: 'offline', tone: 'accent' }}
        title={t('empty.offline_tool', { tool: t('nav.procnet') })}
        description={t('empty.offline_tool_desc')}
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

  const initialLoading = loadingMode === 'all' && meta === null;

  return (
    <div className="flex flex-col gap-4" data-testid="procnet-view">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h2 className="flex items-center gap-2 text-lg font-semibold text-foreground">
            <HugeiconsIcon icon={CpuIcon} size={18} strokeWidth={2} className="text-primary" />
            <ZhHeadingText>{t('procnet.title')}</ZhHeadingText>
          </h2>
          <p className="mt-1 text-xs text-muted-foreground">{t('procnet.subtitle')}</p>
        </div>

        <div className="flex items-center gap-2">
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
            disabled={loadingMode !== null}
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

      {error && <ErrorFeedbackPanel error={error} />}

      {initialLoading ? (
        <div className="flex flex-col gap-4" data-testid="procnet-skeleton">
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-4 lg:grid-cols-7">
            <Skeleton className="h-14 w-full rounded-lg" />
            <Skeleton className="h-14 w-full rounded-lg" />
            <Skeleton className="h-14 w-full rounded-lg" />
            <Skeleton className="h-14 w-full rounded-lg" />
            <Skeleton className="h-14 w-full rounded-lg" />
            <Skeleton className="h-14 w-full rounded-lg" />
            <Skeleton className="h-14 w-full rounded-lg" />
          </div>
          <div className="grid grid-cols-1 gap-4 xl:grid-cols-2">
            <Skeleton className="h-96 w-full rounded-xl" />
            <Skeleton className="h-96 w-full rounded-xl" />
          </div>
        </div>
      ) : (
        <>
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-4 lg:grid-cols-7">
            <div className="rounded-lg border border-border bg-card p-3">
              <div className="text-[11px] text-muted-foreground">{t('procnet.summary_procs')}</div>
              <div
                className="mt-1 font-mono text-base font-semibold text-foreground"
                data-testid="procnet-proc-count"
              >
                {summary.process_count}
              </div>
            </div>
            <div className="rounded-lg border border-border bg-card p-3">
              <div className="text-[11px] text-muted-foreground">{t('procnet.summary_ports')}</div>
              <div
                className="mt-1 font-mono text-base font-semibold text-foreground"
                data-testid="procnet-port-count"
              >
                {summary.port_count}
              </div>
            </div>
            <div className="rounded-lg border border-status-ok/25 bg-status-ok/5 p-3">
              <div className="text-[11px] text-status-ok">{t('procnet.summary_listening')}</div>
              <div className="mt-1 font-mono text-base font-semibold text-status-ok">
                {summary.listening_count}
              </div>
            </div>
            <div className="rounded-lg border border-primary/25 bg-primary/5 p-3">
              <div className="text-[11px] text-primary">{t('procnet.summary_established')}</div>
              <div className="mt-1 font-mono text-base font-semibold text-primary">
                {summary.established_count}
              </div>
            </div>
            <div className="rounded-lg border border-border bg-card p-3">
              <div className="text-[11px] text-muted-foreground">
                {t('procnet.summary_correlated')}
              </div>
              <div className="mt-1 font-mono text-base font-semibold text-foreground">
                {summary.correlated_pid_count}
              </div>
            </div>
            <div className="rounded-lg border border-border bg-card p-3">
              <div className="text-[11px] text-muted-foreground">
                {t('procnet.summary_duration')}
              </div>
              <div className="mt-1 font-mono text-base font-semibold text-foreground">
                {meta ? `${meta.durationMs} ms` : '-'}
              </div>
            </div>
            <div className="rounded-lg border border-border bg-card p-3">
              <div className="text-[11px] text-muted-foreground">
                {t('procnet.summary_backend')}
              </div>
              <div className="mt-1 truncate font-mono text-xs font-medium text-foreground">
                {meta ? `${meta.os || '-'} / ${meta.backend || '-'}` : '-'}
              </div>
            </div>
          </div>

          {meta?.truncated && (
            <Alert>
              <HugeiconsIcon icon={Alert02Icon} size={15} strokeWidth={2} />
              <AlertDescription>{t('procnet.truncated_banner')}</AlertDescription>
            </Alert>
          )}

          {meta && meta.warnings.length > 0 && (
            <Alert>
              <HugeiconsIcon icon={Alert02Icon} size={15} strokeWidth={2} />
              <AlertDescription className="font-mono text-xs">
                {meta.warnings.join(' · ')}
              </AlertDescription>
            </Alert>
          )}

          {linkedProcForSelected && (
            <section
              className="flex flex-col gap-3 rounded-xl border border-primary/30 bg-card p-4"
              data-testid="procnet-selected-proc-card"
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
                  {linkedProcForSelected.memory_kb ? (
                    <span className="font-mono text-[11px] text-muted-foreground">
                      {formatMemKB(linkedProcForSelected.memory_kb)}
                    </span>
                  ) : null}
                  {linkedProcForSelected.port_count > 0 && (
                    <Badge
                      variant="outline"
                      className="border-primary/30 bg-primary/10 font-mono text-[10px] text-primary"
                    >
                      {t('procnet.linked_ports_count', { count: linkedProcForSelected.port_count })}
                    </Badge>
                  )}
                  {(tagsByPid.get(linkedProcForSelected.pid) ?? []).map((tag) => (
                    <Badge
                      key={tag.id}
                      variant="outline"
                      className={cn('text-[10px] font-medium', processTagBadgeClass(tag.tone))}
                    >
                      <span className={cn('size-1.5 rounded-full', processTagDotClass(tag.tone))} />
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

              <div className="flex flex-col gap-1">
                <div className="text-[11px] font-medium text-muted-foreground">
                  {t('procnet.command_line_label')}
                </div>
                {linkedProcForSelected.command?.trim() ? (
                  <pre
                    className="max-h-32 overflow-auto rounded-lg border border-border/70 bg-muted/40 p-3 font-mono text-xs leading-relaxed break-all whitespace-pre-wrap text-foreground select-text"
                    data-testid="procnet-selected-command"
                  >
                    {linkedProcForSelected.command.trim()}
                  </pre>
                ) : (
                  <div
                    className="rounded-lg border border-border/60 bg-muted/20 px-3 py-2 text-xs text-muted-foreground"
                    data-testid="procnet-selected-command-empty"
                  >
                    {t('procnet.no_command')}
                  </div>
                )}
              </div>
            </section>
          )}

          <div className="grid grid-cols-1 gap-4 xl:grid-cols-2">
            {/* 独立面板 1：进程列表 */}
            <section
              className="flex flex-col overflow-hidden rounded-xl border border-border bg-card"
              data-testid="procnet-proc-panel"
            >
              <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border/70 px-4 py-3">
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
                    disabled={loadingMode !== null}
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

              <div className="flex flex-wrap items-center gap-2 border-b border-border/50 bg-muted/20 px-4 py-2">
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
                <div
                  className="flex flex-wrap items-center gap-2 border-b border-border/50 bg-muted/10 px-4 py-2"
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
                </div>
              )}

              <div className="max-h-[calc(100vh-320px)] min-h-[340px] overflow-auto">
                {filteredProcesses.length === 0 ? (
                  <EmptyState
                    size="row"
                    announce
                    title={t('procnet.empty_procs')}
                    actions={
                      procQuery || onlyWithPorts || filterProcByLinked || activeSelectedTagId
                        ? [
                            {
                              label: t('procnet.clear_filters'),
                              variant: 'ghost',
                              onClick: () => {
                                setProcQuery('');
                                setOnlyWithPorts(false);
                                setSelectedTagId(null);
                                setFilterProcByLinked(false);
                              },
                            },
                          ]
                        : undefined
                    }
                  />
                ) : (
                  <Table>
                    <TableHeader className="sticky top-0 z-10 bg-card">
                      <TableRow>
                        <TableHead className="w-20">{t('procnet.col_pid')}</TableHead>
                        <TableHead>{t('procnet.col_process')}</TableHead>
                        <TableHead className="w-20">{t('procnet.col_user')}</TableHead>
                        <TableHead className="w-20 text-right">{t('procnet.col_memory')}</TableHead>
                        <TableHead className="w-24 text-right">
                          {t('procnet.col_ports_link')}
                        </TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {filteredProcesses.map((proc) => {
                        const isSelected = selectedPid === proc.pid;
                        const procTags = tagsByPid.get(proc.pid) ?? [];
                        const rowAccent = isSelected ? '' : processTagRowAccentClass(procTags);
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
                            data-tagged={procTags.length > 0 ? procTags[0].tone : undefined}
                            className={cn(
                              'cursor-pointer transition-colors',
                              rowAccent,
                              isSelected && 'bg-primary/12 hover:bg-primary/15'
                            )}
                          >
                            <TableCell className="font-mono text-xs font-semibold text-foreground">
                              {proc.pid}
                            </TableCell>
                            <TableCell className="max-w-[260px]">
                              <div className="flex flex-wrap items-center gap-1">
                                <div className="min-w-0 truncate text-xs font-medium text-foreground">
                                  {proc.name || '-'}
                                </div>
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
                            <TableCell className="text-right font-mono text-[11px] text-muted-foreground">
                              {formatMemKB(proc.memory_kb)}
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
              </div>
            </section>

            {/* 独立面板 2：端口状态 */}
            <section
              className="flex flex-col overflow-hidden rounded-xl border border-border bg-card"
              data-testid="procnet-port-panel"
            >
              <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border/70 px-4 py-3">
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
                    disabled={loadingMode !== null}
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

              <div className="flex flex-wrap items-center gap-2 border-b border-border/50 bg-muted/20 px-4 py-2">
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

              <div className="max-h-[calc(100vh-320px)] min-h-[340px] overflow-auto">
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
                  <Table>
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
                      {filteredPorts.map((port) => {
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
              </div>
            </section>
          </div>
        </>
      )}
    </div>
  );
};
