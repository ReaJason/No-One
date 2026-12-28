import React, { useCallback, useEffect, useMemo, useReducer, useRef, useState } from 'react';
import { cn } from 'cn';

import { ErrorFeedbackPanel } from '@/components/ErrorFeedbackPanel';
import { ProcNetArchivedEmpty, ProcNetCachedEmpty } from '@/components/proc-net/ProcNetEmptyStates';
import type { PortRowItem } from '@/components/proc-net/procNetHelpers';
import { ProcNetHeader } from '@/components/proc-net/ProcNetHeader';
import { ProcNetPortPane } from '@/components/proc-net/ProcNetPortPane';
import { ProcNetProcessPane } from '@/components/proc-net/ProcNetProcessPane';
import type { ProcRowItem } from '@/components/proc-net/ProcNetProcessRow';
import { ProcNetSplitHandle } from '@/components/proc-net/ProcNetSplitHandle';
import {
  buildSoftwareDrilldownFilterReset,
  nextTableRowIndex,
  shouldUseCompactSinglePane,
  type ProcNetLayoutMode,
} from '@/components/proc-net/procNetState';
import {
  createInitialProcNetUiState,
  procNetUiReducer,
} from '@/components/proc-net/procNetUiReducer';
import { ProcNetWarningsBanner } from '@/components/proc-net/ProcNetWarningsBanner';
import { SelectedProcessInspector } from '@/components/proc-net/SelectedProcessInspector';
import { useProcNetData } from '@/components/proc-net/useProcNetData';
import { useProcNetFiltering } from '@/components/proc-net/useProcNetFiltering';
import { useProcNetPreferences } from '@/components/proc-net/useProcNetPreferences';
import { Skeleton } from '@/components/ui/skeleton';
import { Spinner } from '@/components/ui/spinner';
import { pushToast } from '@/components/ui/toast';
import { useTabActiveRef } from '@/hooks/useTabActive';
import { useVirtualTableRows } from '@/hooks/useVirtualTableRows';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import { useSyncedProcessTagRules } from '@/lib/windowSync';
import type { ProcessEntry, Site, SiteProcNetPreferences } from '@/types';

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
  const tRef = useRef(t);
  tRef.current = t;
  const { rules: tagRules } = useSyncedProcessTagRules();
  const isArchived = Boolean(site.archived_at);

  const [ui, dispatchUi] = useReducer(procNetUiReducer, undefined, createInitialProcNetUiState);
  const [procQuery, setProcQuery] = useState('');
  const [selectedTagId, setSelectedTagId] = useState<string | null>(null);
  const [portQuery, setPortQuery] = useState(() => initialPortFilter?.port ?? '');
  const [copiedPid, setCopiedPid] = useState<number | null>(null);
  const [containerWidth, setContainerWidth] = useState(0);

  const {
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
  } = useProcNetPreferences({
    preferences,
    onUpdatePreferences,
    initialPortFilter,
  });

  useEffect(() => {
    if (!initialPortFilter?.port) return;
    setPortQuery(initialPortFilter.port);
    setPortStateFilter('all');
  }, [initialPortFilter, setPortStateFilter]);

  const rootRef = useRef<HTMLDivElement | null>(null);
  const procSearchInputRef = useRef<HTMLInputElement | null>(null);
  const copiedTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const procRowRefs = useRef<Map<string, HTMLTableRowElement>>(new Map());
  const portRowRefs = useRef<Map<string, HTMLTableRowElement>>(new Map());
  const selectedPidRef = useRef<number | null>(ui.selectedPid);
  selectedPidRef.current = ui.selectedPid;

  useEffect(() => {
    const el = rootRef.current;
    if (!el) return;
    const syncWidth = () => {
      if (el.clientWidth > 0) {
        setContainerWidth(el.clientWidth);
      }
    };
    syncWidth();
    const ro = new ResizeObserver(syncWidth);
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const isCompactContainer = shouldUseCompactSinglePane(containerWidth);
  const effectiveLayout: ProcNetLayoutMode =
    isCompactContainer && viewLayout === 'split' ? ui.compactActivePane : viewLayout;

  const handleSnapshotApplied = useCallback(
    (nextSelectedPid: number | null, resetLinkedFilters: boolean, resetUnknownFilter: boolean) => {
      dispatchUi({
        type: 'APPLY_SNAPSHOT_RESET',
        nextSelectedPid,
        resetLinkedFilters,
      });
      if (resetUnknownFilter) {
        setOnlyUnknownPidPorts(false);
      }
    },
    [setOnlyUnknownPidPorts]
  );

  const {
    meta,
    history,
    historyLoading,
    selectedHistoryId,
    loadingMode,
    showSpinner,
    error,
    clearError,
    historyHydrating,
    showHistorySkeleton,
    processes,
    ports,
    summary,
    previousHistoryEntry,
    effectiveCompareWithPrevious,
    snapshotDiff,
    siteEndpointPort,
    unknownPidPortCount,
    applyHistoryEntry,
    runCollect,
  } = useProcNetData({
    site,
    isArchived,
    offlineCachedMode,
    selectedPidRef,
    compareWithPrevious,
    onSnapshotApplied: handleSnapshotApplied,
  });

  const {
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
  } = useProcNetFiltering({
    processes,
    ports,
    metaOs: meta?.os,
    tagRules,
    procQuery,
    onlyWithPorts,
    onlyAnomalous,
    selectedTagId,
    filterProcByLinked: ui.filterProcByLinked,
    filterPortByLinked: ui.filterPortByLinked,
    selectedPid: ui.selectedPid,
    selectedExitedProc: ui.selectedExitedProc,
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
  });

  const procTableItemsRef = useRef<ProcRowItem[]>(procTableItems);
  procTableItemsRef.current = procTableItems;
  const portTableItemsRef = useRef<PortRowItem[]>(portTableItems);
  portTableItemsRef.current = portTableItems;

  const procVirtualResetKey = `${site.id}:${selectedHistoryId}:${procQuery}:${onlyWithPorts}:${effectiveOnlyAnomalous}:${activeSelectedTagId ?? ''}:${ui.filterProcByLinked}:${diffOnlyChanges}:${procSortKey}:${procSortDir}`;
  const {
    viewportCallbackRef: procViewportCallbackRef,
    tbodyRef: procTbodyRef,
    virtualLayout: procVirtualLayout,
    scrollToRowIndex: scrollToProcRow,
  } = useVirtualTableRows({
    items: procTableItems,
    getItemId: (item) => item.rowKey,
    estimatedRowHeight: 48,
    overscan: 14,
    headerHeight: 40,
    defaultViewportHeight: 520,
    resetKey: procVirtualResetKey,
  });

  const visibleProcTableItems = useMemo(
    () => procTableItems.slice(procVirtualLayout.startIndex, procVirtualLayout.endIndex),
    [procTableItems, procVirtualLayout.endIndex, procVirtualLayout.startIndex]
  );

  const portVirtualResetKey = `${site.id}:${selectedHistoryId}:${portQuery}:${portStateFilter}:${ui.filterPortByLinked}:${diffOnlyChanges}:${effectiveOnlyUnknownPidPorts}:${portSortKey}:${portSortDir}`;
  const {
    viewportCallbackRef: portViewportCallbackRef,
    tbodyRef: portTbodyRef,
    virtualLayout: portVirtualLayout,
    scrollToRowIndex: scrollToPortRow,
  } = useVirtualTableRows({
    items: portTableItems,
    getItemId: (item) => item.rowKey,
    estimatedRowHeight: 44,
    overscan: 14,
    headerHeight: 40,
    defaultViewportHeight: 520,
    resetKey: portVirtualResetKey,
  });

  const visiblePortTableItems = useMemo(
    () => portTableItems.slice(portVirtualLayout.startIndex, portVirtualLayout.endIndex),
    [portTableItems, portVirtualLayout.endIndex, portVirtualLayout.startIndex]
  );

  const registerProcRowRef = useCallback((rowKey: string, el: HTMLTableRowElement | null) => {
    if (el) procRowRefs.current.set(rowKey, el);
    else procRowRefs.current.delete(rowKey);
  }, []);

  useEffect(() => {
    if (ui.selectedPid === null) return;
    let raf2 = 0;
    const raf1 = window.requestAnimationFrame(() => {
      raf2 = window.requestAnimationFrame(() => {
        const key = `a:${ui.selectedPid}`;
        const existingEl = procRowRefs.current.get(key);
        if (existingEl) {
          existingEl.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
          return;
        }
        const idx = procTableItemsRef.current.findIndex((item) => item.rowKey === key);
        if (idx >= 0) {
          scrollToProcRow(idx, { align: 'center', flush: true });
        }
      });
    });
    return () => {
      window.cancelAnimationFrame(raf1);
      if (raf2) window.cancelAnimationFrame(raf2);
    };
  }, [scrollToProcRow, ui.selectedPid]);

  useEffect(() => {
    if (ui.selectedPid === null) return;
    if (effectiveLayout === 'port') {
      dispatchUi({ type: 'SET_SCROLL_TARGET', target: { pane: 'port', pid: ui.selectedPid } });
    } else if (effectiveLayout === 'proc') {
      dispatchUi({ type: 'SET_SCROLL_TARGET', target: { pane: 'proc', pid: ui.selectedPid } });
    }
  }, [effectiveLayout, ui.selectedPid]);

  useEffect(() => {
    const scrollTarget = ui.scrollTarget;
    if (!scrollTarget) return;
    let raf2 = 0;
    const raf1 = window.requestAnimationFrame(() => {
      raf2 = window.requestAnimationFrame(() => {
        if (scrollTarget.pane === 'proc' || scrollTarget.pane === 'both') {
          const key = `a:${scrollTarget.pid}`;
          const idx = procTableItemsRef.current.findIndex((item) => item.rowKey === key);
          if (idx >= 0) {
            scrollToProcRow(idx, { align: 'center', flush: true });
          } else {
            const el = procRowRefs.current.get(key);
            el?.scrollIntoView({ behavior: 'smooth', block: 'center' });
          }
        }
        if (scrollTarget.pane === 'port' || scrollTarget.pane === 'both') {
          const idx = portTableItemsRef.current.findIndex(
            (item) => item.kind === 'active' && item.port.pid === scrollTarget.pid
          );
          if (idx >= 0) {
            scrollToPortRow(idx, { align: 'center', flush: true });
          }
        }
      });
    });
    return () => {
      window.cancelAnimationFrame(raf1);
      if (raf2) window.cancelAnimationFrame(raf2);
    };
  }, [filteredPorts, filteredProcesses, scrollToPortRow, scrollToProcRow, ui.scrollTarget]);

  const handleSelectProcess = useCallback(
    (pid: number, forceJumpToPorts = false) => {
      if (!forceJumpToPorts && ui.selectedPid === pid) {
        dispatchUi({ type: 'CLEAR_LINK' });
        return;
      }
      if (forceJumpToPorts) {
        if (isCompactContainer) {
          dispatchUi({ type: 'SET_COMPACT_ACTIVE_PANE', pane: 'port' });
        } else if (viewLayout === 'proc') {
          setViewLayout('split');
        }
        setPortQuery('');
        setPortStateFilter('all');
        setOnlyUnknownPidPorts(false);
        dispatchUi({ type: 'SET_FILTER_PORT_BY_LINKED', enabled: false });
      }
      dispatchUi({ type: 'SELECT_ACTIVE_PID', pid, pane: 'port', focusProcRow: true });
    },
    [
      isCompactContainer,
      setOnlyUnknownPidPorts,
      setPortStateFilter,
      setViewLayout,
      ui.selectedPid,
      viewLayout,
    ]
  );

  const handleSelectExitedProcess = useCallback((proc: ProcessEntry) => {
    dispatchUi({ type: 'TOGGLE_EXITED_PROC', proc });
  }, []);

  const handleSelectPort = useCallback(
    (pid: number, forceJumpToProc = false) => {
      if (pid <= 0) return;
      if (!forceJumpToProc && ui.selectedPid === pid) {
        dispatchUi({ type: 'CLEAR_LINK' });
        return;
      }
      if (forceJumpToProc) {
        if (isCompactContainer) {
          dispatchUi({ type: 'SET_COMPACT_ACTIVE_PANE', pane: 'proc' });
        } else if (viewLayout === 'port') {
          setViewLayout('split');
        }
        setProcQuery('');
        setOnlyWithPorts(false);
        setOnlyAnomalous(false);
        setSelectedTagId(null);
        dispatchUi({ type: 'SET_FILTER_PROC_BY_LINKED', enabled: false });
      }
      dispatchUi({ type: 'SELECT_ACTIVE_PID', pid, pane: 'proc' });
    },
    [
      isCompactContainer,
      setOnlyAnomalous,
      setOnlyWithPorts,
      setViewLayout,
      ui.selectedPid,
      viewLayout,
    ]
  );

  const handleJumpToProcessPid = useCallback(
    (pid: number) => {
      if (pid <= 0) return;
      const prevEntry =
        ui.selectedPid !== null && ui.selectedPid !== pid
          ? {
              pid: ui.selectedPid,
              name: processes.find((p) => p.pid === ui.selectedPid)?.name ?? '',
            }
          : null;
      if (isCompactContainer) {
        dispatchUi({ type: 'SET_COMPACT_ACTIVE_PANE', pane: 'proc' });
      } else if (viewLayout === 'port') {
        setViewLayout('split');
      }
      if (!filteredProcesses.some((p) => p.pid === pid)) {
        const hadActiveFilters = Boolean(
          procQuery ||
          onlyWithPorts ||
          effectiveOnlyAnomalous ||
          activeSelectedTagId ||
          ui.filterProcByLinked ||
          diffOnlyChanges
        );
        setProcQuery('');
        setOnlyWithPorts(false);
        setOnlyAnomalous(false);
        setSelectedTagId(null);
        dispatchUi({ type: 'SET_FILTER_PROC_BY_LINKED', enabled: false });
        setDiffOnlyChanges(false);
        if (hadActiveFilters) {
          pushToast(tRef.current('procnet.jump_cleared_filters_toast', { pid }), 'info');
        }
      }
      dispatchUi({ type: 'JUMP_TO_PID', pid, prevEntry });
    },
    [
      activeSelectedTagId,
      diffOnlyChanges,
      effectiveOnlyAnomalous,
      filteredProcesses,
      isCompactContainer,
      onlyWithPorts,
      procQuery,
      processes,
      setDiffOnlyChanges,
      setOnlyAnomalous,
      setOnlyWithPorts,
      setViewLayout,
      ui.filterProcByLinked,
      ui.selectedPid,
      viewLayout,
    ]
  );

  const handleJumpBack = useCallback(() => {
    dispatchUi({ type: 'JUMP_BACK' });
  }, []);

  const clearLink = useCallback(() => {
    dispatchUi({ type: 'CLEAR_LINK' });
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
        if (ui.helpPopoverOpen) {
          ev.preventDefault();
          dispatchUi({ type: 'SET_HELP_POPOVER_OPEN', open: false });
        } else if (ui.profileExpanded) {
          ev.preventDefault();
          dispatchUi({ type: 'SET_PROFILE_EXPANDED', expanded: false });
        } else if (ui.selectedPid !== null || ui.selectedExitedProc !== null) {
          ev.preventDefault();
          clearLink();
        }
        return;
      }

      if (isEditable || ev.metaKey || ev.ctrlKey || ev.altKey) return;

      if (ev.key === '/') {
        ev.preventDefault();
        if (isCompactContainer) dispatchUi({ type: 'SET_COMPACT_ACTIVE_PANE', pane: 'proc' });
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
    isActiveRef,
    isCompactContainer,
    previousHistoryEntry,
    setCompareWithPrevious,
    setOnlyAnomalous,
    setViewLayout,
    ui.helpPopoverOpen,
    ui.profileExpanded,
    ui.selectedExitedProc,
    ui.selectedPid,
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

  const handleProcRowKeyNav = useCallback(
    (ev: React.KeyboardEvent<HTMLTableRowElement>, rowIdx: number, item: ProcRowItem) => {
      if (ev.target !== ev.currentTarget) return;
      if (ev.key === 'Enter' || ev.key === ' ') {
        ev.preventDefault();
        if (item.kind === 'active') handleSelectProcess(item.proc.pid);
        else handleSelectExitedProcess(item.proc);
        return;
      }
      const items = procTableItemsRef.current;
      const nextIdx = nextTableRowIndex(rowIdx, ev.key, items.length);
      if (nextIdx !== null && nextIdx !== rowIdx) {
        ev.preventDefault();
        const nextKey = items[nextIdx].rowKey;
        dispatchUi({ type: 'SET_FOCUSED_PROC_ROW_KEY', key: nextKey });
        if (!procRowRefs.current.has(nextKey)) {
          scrollToProcRow(nextIdx, { align: 'center', flush: true });
        }
        procRowRefs.current.get(nextKey)?.focus();
      }
    },
    [handleSelectExitedProcess, handleSelectProcess, scrollToProcRow]
  );

  const handleCopyCommandSync = useCallback(
    (proc: ProcessEntry) => {
      void handleCopyCommand(proc);
    },
    [handleCopyCommand]
  );

  const handleFocusProcRow = useCallback((rowKey: string) => {
    dispatchUi({ type: 'SET_FOCUSED_PROC_ROW_KEY', key: rowKey });
  }, []);

  const handleFocusPortRow = useCallback((rowKey: string) => {
    dispatchUi({ type: 'SET_FOCUSED_PORT_ID', id: rowKey });
  }, []);

  if (isArchived && !offlineCachedMode) {
    return (
      <ProcNetArchivedEmpty
        onOpenSettings={onOpenSettings}
        onBackToDiagnostics={onBackToDiagnostics}
      />
    );
  }

  if (offlineCachedMode && !historyLoading && history.length === 0) {
    return <ProcNetCachedEmpty onReconnect={onReconnect} reconnecting={reconnecting} />;
  }

  const initialLoading =
    (historyLoading && meta === null) || (loadingMode === 'all' && meta === null);

  const rovingProcRowKey =
    ui.focusedProcRowKey !== null &&
    procTableItems.some((item) => item.rowKey === ui.focusedProcRowKey)
      ? ui.focusedProcRowKey
      : (procTableItems[0]?.rowKey ?? null);
  const rovingPortId =
    ui.focusedPortId !== null && portTableItems.some((item) => item.rowKey === ui.focusedPortId)
      ? ui.focusedPortId
      : (portTableItems[0]?.rowKey ?? null);
  const totalShownProcesses = filteredProcesses.length + visibleExitedProcesses.length;
  const totalShownPorts = filteredPorts.length + visibleExitedPorts.length;
  const activeInspectorPid = ui.selectedPid ?? ui.selectedExitedProc?.pid ?? null;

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

  const hasActiveProcFilters = Boolean(
    procQuery ||
    onlyWithPorts ||
    effectiveOnlyAnomalous ||
    ui.filterProcByLinked ||
    activeSelectedTagId ||
    diffOnlyChanges
  );
  const hasActivePortFilters = Boolean(
    portQuery ||
    portStateFilter !== 'all' ||
    ui.filterPortByLinked ||
    diffOnlyChanges ||
    effectiveOnlyUnknownPidPorts
  );

  return (
    <div
      ref={rootRef}
      className="@container flex min-h-0 flex-1 flex-col gap-3 overflow-hidden"
      data-testid="procnet-view"
    >
      <ProcNetHeader
        hasProcesses={processes.length > 0}
        hostAnalysis={hostAnalysis}
        activeKeyFindingCategories={activeKeyFindingCategories}
        metaSummaryText={metaSummaryText}
        profileExpanded={ui.profileExpanded}
        helpPopoverOpen={ui.helpPopoverOpen}
        onProfileOpenChange={(expanded) => dispatchUi({ type: 'SET_PROFILE_EXPANDED', expanded })}
        onHelpOpenChange={(open) => dispatchUi({ type: 'SET_HELP_POPOVER_OPEN', open })}
        onSelectSoftware={(processName) => {
          const next = buildSoftwareDrilldownFilterReset(processName);
          setOnlyWithPorts(next.onlyWithPorts);
          setOnlyAnomalous(next.onlyAnomalous);
          setSelectedTagId(next.selectedTagId);
          dispatchUi({
            type: 'SET_FILTER_PROC_BY_LINKED',
            enabled: next.filterProcByLinked,
          });
          setProcQuery(next.procQuery);
          if (isCompactContainer) {
            dispatchUi({ type: 'SET_COMPACT_ACTIVE_PANE', pane: 'proc' });
          } else if (viewLayout === 'port') {
            setViewLayout('split');
          }
        }}
        onOpenTagSettings={onOpenTagSettings}
        meta={meta}
        warningsDismissed={ui.warningsDismissed}
        onReopenWarnings={() => dispatchUi({ type: 'SET_WARNINGS_DISMISSED', dismissed: false })}
        effectiveLayout={effectiveLayout}
        isCompactContainer={isCompactContainer}
        onLayoutChange={(mode) => {
          if (isCompactContainer && (mode === 'proc' || mode === 'port')) {
            dispatchUi({ type: 'SET_COMPACT_ACTIVE_PANE', pane: mode });
          } else {
            setViewLayout(mode);
          }
        }}
        history={history}
        selectedHistoryId={selectedHistoryId}
        onSelectHistoryEntry={applyHistoryEntry}
        previousHistoryEntry={previousHistoryEntry}
        effectiveCompareWithPrevious={effectiveCompareWithPrevious}
        onToggleCompareWithPrevious={() => setCompareWithPrevious((v) => !v)}
        offlineCachedMode={offlineCachedMode}
        loadingMode={loadingMode}
        showSpinner={showSpinner}
        onRefreshAll={() => void runCollect('all')}
      />

      {error && (
        <div className="shrink-0">
          <ErrorFeedbackPanel
            error={error}
            onRetry={!offlineCachedMode ? () => void runCollect('all') : undefined}
            retryDisabled={loadingMode !== null}
            retrying={loadingMode !== null}
            onDismiss={clearError}
          />
        </div>
      )}

      {initialLoading || historyHydrating ? (
        <div
          role="status"
          aria-busy="true"
          className="flex min-h-0 flex-1 flex-col gap-3 overflow-hidden"
          data-testid="procnet-skeleton"
        >
          <div className="flex items-center gap-2 text-xs text-muted-foreground">
            <Spinner className="size-4" />
            <span>{t('procnet.loading_data')}</span>
          </div>
          {(initialLoading || showHistorySkeleton) && (
            <div className="grid min-h-0 flex-1 grid-cols-1 grid-rows-2 gap-3 @[960px]:grid-cols-2 @[960px]:grid-rows-1">
              <Skeleton className="h-full min-h-0 w-full rounded-lg" />
              <Skeleton className="h-full min-h-0 w-full rounded-lg" />
            </div>
          )}
        </div>
      ) : (
        <>
          <ProcNetWarningsBanner
            snapshotDiff={snapshotDiff}
            previousHistoryEntry={previousHistoryEntry}
            diffOnlyChanges={diffOnlyChanges}
            onToggleDiffOnlyChanges={() => setDiffOnlyChanges((v) => !v)}
            meta={meta}
            warningsDismissed={ui.warningsDismissed}
            warningsExpanded={ui.warningsExpanded}
            unknownPidPortCount={unknownPidPortCount}
            effectiveOnlyUnknownPidPorts={effectiveOnlyUnknownPidPorts}
            onToggleUnknownPidPorts={() => {
              setOnlyUnknownPidPorts((v) => !v);
              if (isCompactContainer) {
                dispatchUi({ type: 'SET_COMPACT_ACTIVE_PANE', pane: 'port' });
              } else if (viewLayout === 'proc') {
                setViewLayout('split');
              }
            }}
            onToggleWarningsExpanded={() => dispatchUi({ type: 'TOGGLE_WARNINGS_EXPANDED' })}
            onDismissWarnings={() =>
              dispatchUi({ type: 'SET_WARNINGS_DISMISSED', dismissed: true })
            }
          />

          <div
            ref={splitContainerRef}
            className={cn(
              'flex min-h-0 flex-1 overflow-hidden',
              effectiveLayout === 'split'
                ? 'flex-col gap-3 @[960px]:flex-row @[960px]:gap-0'
                : 'flex-col'
            )}
          >
            {effectiveLayout !== 'port' && (
              <ProcNetProcessPane
                effectiveLayout={effectiveLayout}
                splitRatio={splitRatio}
                totalShownProcesses={totalShownProcesses}
                onOpenTagSettings={onOpenTagSettings}
                offlineCachedMode={offlineCachedMode}
                loadingMode={loadingMode}
                showSpinner={showSpinner}
                onRefreshProc={() => void runCollect('proc')}
                procSearchInputRef={procSearchInputRef}
                procQuery={procQuery}
                onProcQueryChange={setProcQuery}
                procSortKey={procSortKey}
                procSortDir={procSortDir}
                onSetProcSortRisk={setProcSortRisk}
                onToggleProcSort={toggleProcSort}
                anomalousCount={anomalousCount}
                effectiveOnlyAnomalous={effectiveOnlyAnomalous}
                onToggleOnlyAnomalous={() => setOnlyAnomalous((v) => !v)}
                onlyWithPorts={onlyWithPorts}
                onToggleOnlyWithPorts={() => setOnlyWithPorts((v) => !v)}
                tagHitCounts={tagHitCounts}
                activeSelectedTagId={activeSelectedTagId}
                onSelectTagId={setSelectedTagId}
                procViewportCallbackRef={procViewportCallbackRef}
                procTbodyRef={procTbodyRef}
                procVirtualLayout={procVirtualLayout}
                visibleProcTableItems={visibleProcTableItems}
                filteredProcessesCount={filteredProcesses.length}
                visibleExitedProcessesCount={visibleExitedProcesses.length}
                hasActiveProcFilters={hasActiveProcFilters}
                onClearProcFilters={() => {
                  setProcQuery('');
                  setOnlyWithPorts(false);
                  setOnlyAnomalous(false);
                  setSelectedTagId(null);
                  dispatchUi({ type: 'SET_FILTER_PROC_BY_LINKED', enabled: false });
                  setDiffOnlyChanges(false);
                }}
                selectedPid={ui.selectedPid}
                selectedExitedProc={ui.selectedExitedProc}
                rovingProcRowKey={rovingProcRowKey}
                copiedPid={copiedPid}
                snapshotDiff={snapshotDiff}
                identByPid={identByPid}
                tagsByPid={tagsByPid}
                registerProcRowRef={registerProcRowRef}
                onFocusProcRow={handleFocusProcRow}
                onSelectActiveProcess={handleSelectProcess}
                onSelectExitedProcess={handleSelectExitedProcess}
                onCopyCommand={handleCopyCommandSync}
                onRowKeyDown={handleProcRowKeyNav}
              />
            )}

            {effectiveLayout === 'split' && (
              <ProcNetSplitHandle
                splitRatio={splitRatio}
                splitContainerRef={splitContainerRef}
                splitDragRef={splitDragRef}
                setSplitRatioState={setSplitRatioState}
                endSplitDrag={endSplitDrag}
                stepSplitRatio={stepSplitRatio}
              />
            )}

            {effectiveLayout !== 'proc' && (
              <ProcNetPortPane
                totalShownPorts={totalShownPorts}
                portStateFilter={portStateFilter}
                portStateCounts={portStateCounts}
                onPortStateFilterChange={setPortStateFilter}
                offlineCachedMode={offlineCachedMode}
                loadingMode={loadingMode}
                showSpinner={showSpinner}
                onRefreshNet={() => void runCollect('net')}
                portQuery={portQuery}
                onPortQueryChange={setPortQuery}
                portViewportCallbackRef={portViewportCallbackRef}
                portTbodyRef={portTbodyRef}
                portVirtualLayout={portVirtualLayout}
                portTableItemsCount={portTableItems.length}
                visiblePortTableItems={visiblePortTableItems}
                portTableItemsRef={portTableItemsRef}
                portRowRefs={portRowRefs}
                scrollToPortRow={scrollToPortRow}
                hasActivePortFilters={hasActivePortFilters}
                onClearPortFilters={() => {
                  setPortQuery('');
                  setPortStateFilter('all');
                  dispatchUi({ type: 'SET_FILTER_PORT_BY_LINKED', enabled: false });
                  setDiffOnlyChanges(false);
                  setOnlyUnknownPidPorts(false);
                }}
                portSortKey={portSortKey}
                portSortDir={portSortDir}
                onTogglePortSort={togglePortSort}
                selectedPid={ui.selectedPid}
                rovingPortId={rovingPortId}
                onFocusPortRow={handleFocusPortRow}
                onSelectPort={handleSelectPort}
                snapshotDiff={snapshotDiff}
                siteEndpointPort={siteEndpointPort}
                tagsByPid={tagsByPid}
              />
            )}
          </div>

          {activeInspectorPid !== null && (
            <SelectedProcessInspector
              selectedPid={activeInspectorPid}
              proc={ui.selectedExitedProc ?? linkedProcForSelected}
              isExitedSnapshotProc={Boolean(ui.selectedExitedProc)}
              parentProc={ui.selectedExitedProc ? null : selectedLineage.parent}
              childProcs={ui.selectedExitedProc ? [] : selectedLineage.children}
              linkedPorts={ui.selectedExitedProc ? [] : linkedPortsForSelected}
              siteEndpointPort={siteEndpointPort}
              previousPidEntry={
                ui.pidHistoryStack.length > 0
                  ? ui.pidHistoryStack[ui.pidHistoryStack.length - 1]
                  : null
              }
              ident={
                ui.selectedExitedProc
                  ? exitedIdentAndTags.ident
                  : linkedProcForSelected
                    ? identByPid.get(linkedProcForSelected.pid)
                    : undefined
              }
              tags={
                ui.selectedExitedProc
                  ? exitedIdentAndTags.tags
                  : linkedProcForSelected
                    ? (tagsByPid.get(linkedProcForSelected.pid) ?? [])
                    : []
              }
              matchedTagDetails={
                ui.selectedExitedProc
                  ? exitedIdentAndTags.details
                  : linkedProcForSelected
                    ? (tagDetailsByPid.get(linkedProcForSelected.pid) ?? [])
                    : []
              }
              filterProcByLinked={ui.filterProcByLinked}
              filterPortByLinked={ui.filterPortByLinked}
              copiedPid={copiedPid}
              height={inspectorHeight}
              locale={locale}
              t={t}
              onHeightChange={setInspectorHeight}
              onSelectPid={handleJumpToProcessPid}
              onJumpBack={handleJumpBack}
              onToggleFilterProcByLinked={() => {
                const next = !ui.filterProcByLinked;
                dispatchUi({ type: 'SET_FILTER_PROC_BY_LINKED', enabled: next });
                if (next) {
                  if (isCompactContainer) {
                    dispatchUi({ type: 'SET_COMPACT_ACTIVE_PANE', pane: 'proc' });
                  } else if (viewLayout === 'port') {
                    setViewLayout('split');
                  }
                }
              }}
              onToggleFilterPortByLinked={() => {
                const next = !ui.filterPortByLinked;
                dispatchUi({ type: 'SET_FILTER_PORT_BY_LINKED', enabled: next });
                if (next) {
                  if (isCompactContainer) {
                    dispatchUi({ type: 'SET_COMPACT_ACTIVE_PANE', pane: 'port' });
                  } else if (viewLayout === 'proc') {
                    setViewLayout('split');
                  }
                }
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
