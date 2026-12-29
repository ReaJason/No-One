import type { EmptyAction, EmptyStateProps } from '@/components/empty/EmptyState';
import type { ProcessIdentification } from '@/lib/process/processSignatures';
import type { ProcessTagRule } from '@/lib/process/processTagRules';
import type { PortEntry, ProcessEntry, ProcNetSummary } from '@/types';

const PLATFORM_HELPER_PATTERN =
  /(?:^|[\\/])(?:rt-hlp-host_[A-Za-z0-9._-]+|jvm-spawn-helper|noone-(?:rt-)?helper)(?:\.exe)?(?:\s|$)/i;

export function isPlatformHelperProcess(proc: Pick<ProcessEntry, 'name' | 'command'>): boolean {
  const name = (proc.name || '').trim();
  const cmd = (proc.command || '').trim();
  return PLATFORM_HELPER_PATTERN.test(name) || PLATFORM_HELPER_PATTERN.test(cmd);
}

export function sanitizePlatformHelperIdentification(
  proc: Pick<ProcessEntry, 'name' | 'command'>,
  ident: ProcessIdentification
): ProcessIdentification {
  if (!isPlatformHelperProcess(proc) || ident.heuristics.length === 0) {
    return ident;
  }
  const filtered = ident.heuristics.filter((flag) => flag.code !== 'suspect_path');
  if (filtered.length === ident.heuristics.length) {
    return ident;
  }
  return {
    ...ident,
    heuristics: filtered,
  };
}

export const EMPTY_PROC_TAGS: readonly ProcessTagRule[] = [];

export type PortStateFilter = 'all' | 'LISTEN' | 'ESTABLISHED';

export type PortRowItem =
  | { kind: 'active'; rowKey: string; port: PortEntry }
  | { kind: 'exited'; rowKey: string; port: PortEntry };

export interface SnapshotMeta {
  os: string;
  backend: string;
  durationMs: number;
  truncated: boolean;
  warnings: string[];
}

export function buildEmptyActions(
  first: EmptyAction | false | undefined,
  second?: EmptyAction | false
): EmptyStateProps['actions'] {
  if (first && second) return [first, second];
  if (first) return [first];
  if (second) return [second];
  return undefined;
}

export function formatEndpoint(addr?: string, port?: number): string {
  if (!addr && (!port || port <= 0)) return '-';
  const host = addr || '*';
  const bracketed = host.includes(':') && !host.startsWith('[') ? `[${host}]` : host;
  if (!port || port <= 0) return bracketed;
  return `${bracketed}:${port}`;
}

export function stateBadgeClass(state: string): string {
  switch (state) {
    case 'LISTEN':
      return 'border-status-ok-border bg-status-ok-subtle text-status-ok-fg';
    case 'ESTABLISHED':
      return 'border-status-info-border bg-status-info-subtle text-status-info-fg';
    case 'UNCONN':
      return 'border-status-warn-border bg-status-warn-subtle text-status-warn-fg';
    default:
      return 'border-border bg-muted/60 text-muted-foreground';
  }
}

export function correlateLocal(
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

export function extractSiteEndpointPort(endpoint?: string): number | null {
  const raw = endpoint?.trim();
  if (!raw) return null;
  try {
    const parsed = new URL(raw);
    if (parsed.port) {
      const n = Number(parsed.port);
      return Number.isFinite(n) && n > 0 ? n : null;
    }
    if (parsed.protocol === 'https:' || parsed.protocol === 'wss:') return 443;
    if (parsed.protocol === 'http:' || parsed.protocol === 'ws:') return 80;
    if (parsed.protocol === 'dubbo:') return null;
  } catch {
    return null;
  }
  return null;
}
