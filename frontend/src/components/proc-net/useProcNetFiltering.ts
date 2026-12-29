import { useMemo } from 'react';

import {
  sanitizePlatformHelperIdentification,
  type PortRowItem,
  type PortStateFilter,
} from '@/components/proc-net/procNetHelpers';
import type { ProcRowItem } from '@/components/proc-net/ProcNetProcessRow';
import {
  countAnomalousProcesses,
  isAnomalousProcess,
  portDiffKey,
  resolveProcessLineage,
  sortPorts,
  sortProcesses,
  type PortSortKey,
  type ProcSortKey,
  type SnapshotDiffResult,
  type SortDir,
} from '@/components/proc-net/procNetState';
import { useI18n } from '@/lib/i18n';
import {
  KEY_SIGNATURE_CATEGORIES,
  analyzeProcessList,
  formatProcessHeuristic,
  localizedCategoryLabel,
  type ProcessIdentification,
} from '@/lib/process/processSignatures';
import {
  compileProcessTagRules,
  formatProcessTagRuleLabel,
  matchProcessTagDetails,
  type ProcessTagMatchDetail,
  type ProcessTagRule,
} from '@/lib/process/processTagRules';
import type { PortEntry, ProcessEntry } from '@/types';

interface UseProcNetFilteringOptions {
  processes: ProcessEntry[];
  ports: PortEntry[];
  metaOs?: string;
  tagRules: ProcessTagRule[];
  procQuery: string;
  onlyWithPorts: boolean;
  onlyAnomalous: boolean;
  selectedTagId: string | null;
  filterProcByLinked: boolean;
  filterPortByLinked: boolean;
  selectedPid: number | null;
  selectedExitedProc: ProcessEntry | null;
  procSortKey: ProcSortKey;
  procSortDir: SortDir;
  portQuery: string;
  portStateFilter: PortStateFilter;
  portSortKey: PortSortKey;
  portSortDir: SortDir;
  onlyUnknownPidPorts: boolean;
  unknownPidPortCount: number;
  siteEndpointPort: number | null;
  snapshotDiff: SnapshotDiffResult | null;
  diffOnlyChanges: boolean;
}

export function useProcNetFiltering({
  processes,
  ports,
  metaOs,
  tagRules,
  procQuery,
  onlyWithPorts,
  onlyAnomalous,
  selectedTagId,
  filterProcByLinked,
  filterPortByLinked,
  selectedPid,
  selectedExitedProc,
  procSortKey,
  procSortDir,
  portQuery,
  portStateFilter,
  portSortKey,
  portSortDir,
  onlyUnknownPidPorts,
  unknownPidPortCount,
  siteEndpointPort,
  snapshotDiff,
  diffOnlyChanges,
}: UseProcNetFilteringOptions) {
  const { t, locale } = useI18n();

  const compiledTagRules = useMemo(() => compileProcessTagRules(tagRules), [tagRules]);

  const { identByPid, hostAnalysis } = useMemo(() => {
    const { identifications, analysis } = analyzeProcessList(processes, metaOs);
    const map = new Map<number, ProcessIdentification>();
    for (let i = 0; i < processes.length; i++) {
      map.set(
        processes[i].pid,
        sanitizePlatformHelperIdentification(processes[i], identifications[i])
      );
    }
    return { identByPid: map, hostAnalysis: analysis };
  }, [metaOs, processes]);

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
    const { identifications } = analyzeProcessList([selectedExitedProc], metaOs);
    const details = matchProcessTagDetails(selectedExitedProc, compiledTagRules);
    return {
      ident: identifications[0]
        ? sanitizePlatformHelperIdentification(selectedExitedProc, identifications[0])
        : undefined,
      tags: details.map((d) => d.rule),
      details,
    };
  }, [compiledTagRules, metaOs, selectedExitedProc]);

  const procTableItems = useMemo((): ProcRowItem[] => {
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

  const portTableItems = useMemo((): PortRowItem[] => {
    const active: PortRowItem[] = filteredPorts.map((port) => ({
      kind: 'active',
      rowKey: `a:${port.id}`,
      port,
    }));
    if (visibleExitedPorts.length === 0) return active;
    const exited: PortRowItem[] = visibleExitedPorts.map((port) => ({
      kind: 'exited',
      rowKey: `e:${portDiffKey(port)}`,
      port,
    }));
    return [...active, ...exited];
  }, [filteredPorts, visibleExitedPorts]);

  return {
    identByPid,
    hostAnalysis,
    activeKeyFindingCategories,
    tagsByPid,
    tagDetailsByPid,
    anomalousCount,
    effectiveOnlyAnomalous,
    tagHitCounts,
    activeSelectedTagId,
    filteredProcesses,
    visibleExitedProcesses,
    effectiveOnlyUnknownPidPorts,
    portStateCounts,
    filteredPorts,
    visibleExitedPorts,
    linkedPortsForSelected,
    linkedProcForSelected,
    exitedIdentAndTags,
    procTableItems,
    selectedLineage,
    portTableItems,
  };
}
