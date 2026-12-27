import type { TranslateFn } from '../../lib/i18n.tsx';
import {
  highestHeuristicSeverity,
  type ProcessIdentification,
} from '../../lib/process/processSignatures.ts';
import type { ProcessTagRule } from '../../lib/process/processTagRules.ts';
import type { PortEntry, ProcessEntry } from '../../types.ts';

export type SortDir = 'asc' | 'desc';
export type ProcSortKey = 'risk' | 'pid' | 'name' | 'user' | 'ports';
export type PortSortKey = 'default' | 'protocol' | 'local' | 'remote' | 'state' | 'pid';
export type ProcNetLayoutMode = 'split' | 'proc' | 'port';

export function isAnomalousProcess(
  ident: ProcessIdentification | undefined,
  tags: readonly ProcessTagRule[] | undefined
): boolean {
  if (ident && ident.heuristics.length > 0) {
    return true;
  }
  if (tags && tags.some((tag) => tag.category === 'suspicious')) {
    return true;
  }
  return false;
}

export function countAnomalousProcesses(
  processes: readonly ProcessEntry[],
  identByPid: ReadonlyMap<number, ProcessIdentification>,
  tagsByPid: ReadonlyMap<number, readonly ProcessTagRule[]>
): number {
  let count = 0;
  for (const proc of processes) {
    if (isAnomalousProcess(identByPid.get(proc.pid), tagsByPid.get(proc.pid))) {
      count++;
    }
  }
  return count;
}

export function computeProcessRiskRank(
  ident: ProcessIdentification | undefined,
  tags: readonly ProcessTagRule[] | undefined,
  portCount: number
): number {
  const heuristicSeverity = ident ? highestHeuristicSeverity(ident.heuristics) : null;
  const hasSuspiciousTag = Boolean(tags?.some((tag) => tag.category === 'suspicious'));
  if (heuristicSeverity === 'high' || hasSuspiciousTag) {
    return 0;
  }
  if (heuristicSeverity === 'warn') {
    return 1;
  }
  if (tags?.some((tag) => tag.tone === 'danger' || tag.category === 'hids')) {
    return 2;
  }
  if (tags?.some((tag) => tag.tone === 'warn')) {
    return 3;
  }
  if ((tags && tags.length > 0) || portCount > 0) {
    return 4;
  }
  return 5;
}

export interface ProcessSortOptions {
  sortKey: ProcSortKey;
  sortDir: SortDir;
  identByPid: ReadonlyMap<number, ProcessIdentification>;
  tagsByPid: ReadonlyMap<number, readonly ProcessTagRule[]>;
}

export function sortProcesses(
  processes: readonly ProcessEntry[],
  options: ProcessSortOptions
): ProcessEntry[] {
  const { sortKey, sortDir, identByPid, tagsByPid } = options;
  const list = [...processes];
  const factor = sortDir === 'asc' ? 1 : -1;
  list.sort((a, b) => {
    if (sortKey === 'risk') {
      const rankA = computeProcessRiskRank(
        identByPid.get(a.pid),
        tagsByPid.get(a.pid),
        a.port_count
      );
      const rankB = computeProcessRiskRank(
        identByPid.get(b.pid),
        tagsByPid.get(b.pid),
        b.port_count
      );
      if (rankA !== rankB) return (rankA - rankB) * factor;
      if (a.port_count !== b.port_count) return (b.port_count - a.port_count) * factor;
      return a.pid - b.pid;
    }
    if (sortKey === 'pid') return (a.pid - b.pid) * factor;
    if (sortKey === 'ports') {
      return a.port_count !== b.port_count ? (a.port_count - b.port_count) * factor : a.pid - b.pid;
    }
    if (sortKey === 'user') {
      const cmp = (a.user ?? '').localeCompare(b.user ?? '', undefined, { sensitivity: 'base' });
      return cmp !== 0 ? cmp * factor : a.pid - b.pid;
    }
    const cmp = (a.name ?? '').localeCompare(b.name ?? '', undefined, { sensitivity: 'base' });
    return cmp !== 0 ? cmp * factor : a.pid - b.pid;
  });
  return list;
}

function comparePortEntries(
  a: PortEntry,
  b: PortEntry,
  sortKey: Exclude<PortSortKey, 'default'>
): number {
  switch (sortKey) {
    case 'protocol':
      return a.protocol.localeCompare(b.protocol) || a.local_port - b.local_port;
    case 'local':
      return a.local_port - b.local_port || a.local_addr.localeCompare(b.local_addr);
    case 'remote':
      return (
        (a.remote_addr ?? '').localeCompare(b.remote_addr ?? '') ||
        (a.remote_port ?? 0) - (b.remote_port ?? 0)
      );
    case 'state':
      return a.state.localeCompare(b.state) || a.local_port - b.local_port;
    case 'pid':
      return a.pid - b.pid || a.local_port - b.local_port;
    default:
      return 0;
  }
}

export function sortPorts(
  ports: readonly PortEntry[],
  sortKey: PortSortKey,
  sortDir: SortDir,
  siteEndpointPort: number | null
): PortEntry[] {
  if (sortKey === 'default') {
    if (siteEndpointPort === null) return [...ports];
    const pinned: PortEntry[] = [];
    const rest: PortEntry[] = [];
    for (const pt of ports) {
      if (pt.local_port === siteEndpointPort) pinned.push(pt);
      else rest.push(pt);
    }
    return [...pinned, ...rest];
  }

  const list = [...ports];
  const factor = sortDir === 'asc' ? 1 : -1;
  list.sort((a, b) => comparePortEntries(a, b, sortKey) * factor);
  return list;
}

export function clampSplitRatio(ratio: number): number {
  if (!Number.isFinite(ratio)) return 52;
  return Math.min(70, Math.max(30, Math.round(ratio)));
}

export function clampInspectorHeight(height: number, maxAllowed = 420): number {
  const upper = Math.max(120, Math.min(420, Math.round(maxAllowed)));
  if (!Number.isFinite(height)) return Math.min(220, upper);
  return Math.min(upper, Math.max(120, Math.round(height)));
}

export function shouldUseCompactSinglePane(containerWidth: number): boolean {
  return containerWidth > 0 && containerWidth < 960;
}

export function formatPortCountLabel(count: number, t: TranslateFn): string {
  return count === 1
    ? t('procnet.linked_ports_one', { count })
    : t('procnet.linked_ports_many', { count });
}

export function resolveSelectedPidForSnapshot(
  prevSelectedPid: number | null,
  prevProcesses: readonly ProcessEntry[],
  nextProcesses: readonly ProcessEntry[]
): { selectedPid: number | null; resetLinkedFilters: boolean } {
  if (prevSelectedPid === null) {
    return { selectedPid: null, resetLinkedFilters: false };
  }
  const prevProc = prevProcesses.find((p) => p.pid === prevSelectedPid);
  const nextProc = nextProcesses.find((p) => p.pid === prevSelectedPid);
  if (nextProc && (!prevProc || prevProc.name === nextProc.name)) {
    return { selectedPid: prevSelectedPid, resetLinkedFilters: false };
  }
  return { selectedPid: null, resetLinkedFilters: true };
}

export function nextTableRowIndex(currentIndex: number, key: string, total: number): number | null {
  if (total <= 0) return null;
  switch (key) {
    case 'ArrowDown':
      return Math.min(total - 1, currentIndex + 1);
    case 'ArrowUp':
      return Math.max(0, currentIndex - 1);
    case 'Home':
      return 0;
    case 'End':
      return total - 1;
    default:
      return null;
  }
}

export interface ProcessSoftwareDrilldownReset {
  procQuery: string;
  onlyWithPorts: false;
  onlyAnomalous: false;
  selectedTagId: null;
  filterProcByLinked: false;
}

export function buildSoftwareDrilldownFilterReset(
  processName: string
): ProcessSoftwareDrilldownReset {
  return {
    procQuery: processName,
    onlyWithPorts: false,
    onlyAnomalous: false,
    selectedTagId: null,
    filterProcByLinked: false,
  };
}

export interface CollectionWarningDetail {
  title: string;
  guidance: string;
  raw: string;
  hasUnknownPidAction: boolean;
}

export function describeCollectionWarning(
  rawWarning: string,
  t: TranslateFn,
  unknownPidPortCount = 0
): CollectionWarningDetail {
  const raw = rawWarning.trim();
  const lower = raw.toLowerCase();

  if (
    lower.includes('partial_pid_visibility') ||
    lower.includes('non-root') ||
    lower.includes('permission') ||
    lower.includes('denied')
  ) {
    return {
      title: t('procnet.warn_partial_pid_title'),
      guidance:
        unknownPidPortCount > 0
          ? t('procnet.warn_partial_pid_hint_with_unknown', { count: unknownPidPortCount })
          : t('procnet.warn_partial_pid_hint_skipped'),
      raw,
      hasUnknownPidAction: unknownPidPortCount > 0,
    };
  }
  if (lower.includes('timeout')) {
    return {
      title: t('procnet.warn_timeout_title'),
      guidance: t('procnet.warn_timeout_hint'),
      raw,
      hasUnknownPidAction: false,
    };
  }
  if (lower.startsWith('proc:')) {
    return {
      title: t('procnet.warn_proc_title'),
      guidance: t('procnet.warn_proc_hint'),
      raw,
      hasUnknownPidAction: false,
    };
  }
  if (lower.startsWith('net:')) {
    return {
      title: t('procnet.warn_net_title'),
      guidance: t('procnet.warn_net_hint'),
      raw,
      hasUnknownPidAction: false,
    };
  }
  return {
    title: t('procnet.warn_generic_title'),
    guidance: t('procnet.warn_generic_hint'),
    raw,
    hasUnknownPidAction: false,
  };
}

export function formatCompactSnapshotTime(isoString: string): string {
  const d = new Date(isoString);
  if (Number.isNaN(d.getTime())) return isoString;
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${pad(d.getMonth() + 1)}/${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

export function describeProcessState(state: string, t: TranslateFn): string {
  const normalized = state.trim().toUpperCase();
  const code = normalized.charAt(0);
  switch (code) {
    case 'R':
      return t('procnet.proc_state_r');
    case 'S':
      return t('procnet.proc_state_s');
    case 'D':
      return t('procnet.proc_state_d');
    case 'Z':
      return t('procnet.proc_state_z');
    case 'T':
      return t('procnet.proc_state_t');
    case 'I':
      return t('procnet.proc_state_i');
    default:
      return t('procnet.proc_state_unknown', { state: state.trim() || '-' });
  }
}

export interface ProcessLineage {
  parent: ProcessEntry | null;
  children: ProcessEntry[];
}

export function resolveProcessLineage(
  targetPid: number,
  processes: readonly ProcessEntry[]
): ProcessLineage {
  const target = processes.find((p) => p.pid === targetPid) ?? null;
  const parent =
    target && target.ppid > 0 && target.ppid !== target.pid
      ? (processes.find((p) => p.pid === target.ppid) ?? null)
      : null;
  const children = processes
    .filter((p) => p.ppid === targetPid && p.pid !== targetPid)
    .sort((a, b) => a.pid - b.pid);
  return { parent, children };
}

export function portDiffKey(port: PortEntry): string {
  return `${port.protocol}|${port.local_addr}:${port.local_port}|${port.remote_addr ?? ''}:${port.remote_port ?? 0}|${port.state}|${port.pid}`;
}

export interface SnapshotDiffResult {
  addedProcessPids: ReadonlySet<number>;
  exitedProcesses: ProcessEntry[];
  addedPortKeys: ReadonlySet<string>;
  exitedPorts: PortEntry[];
}

export function computeSnapshotDiff(
  currentProcesses: readonly ProcessEntry[],
  currentPorts: readonly PortEntry[],
  previousProcesses: readonly ProcessEntry[],
  previousPorts: readonly PortEntry[]
): SnapshotDiffResult {
  const prevProcByPid = new Map<number, ProcessEntry>();
  for (const proc of previousProcesses) {
    prevProcByPid.set(proc.pid, proc);
  }
  const currProcByPid = new Map<number, ProcessEntry>();
  const addedProcessPids = new Set<number>();
  for (const proc of currentProcesses) {
    currProcByPid.set(proc.pid, proc);
    const prev = prevProcByPid.get(proc.pid);
    if (!prev || prev.name !== proc.name) {
      addedProcessPids.add(proc.pid);
    }
  }
  const exitedProcesses: ProcessEntry[] = [];
  for (const proc of previousProcesses) {
    const curr = currProcByPid.get(proc.pid);
    if (!curr || curr.name !== proc.name) {
      exitedProcesses.push(proc);
    }
  }

  const prevPortKeys = new Set<string>();
  for (const port of previousPorts) {
    prevPortKeys.add(portDiffKey(port));
  }
  const currPortKeys = new Set<string>();
  const addedPortKeys = new Set<string>();
  for (const port of currentPorts) {
    const key = portDiffKey(port);
    currPortKeys.add(key);
    if (!prevPortKeys.has(key)) {
      addedPortKeys.add(key);
    }
  }
  const exitedPorts: PortEntry[] = [];
  for (const port of previousPorts) {
    if (!currPortKeys.has(portDiffKey(port))) {
      exitedPorts.push(port);
    }
  }

  return {
    addedProcessPids,
    exitedProcesses,
    addedPortKeys,
    exitedPorts,
  };
}
