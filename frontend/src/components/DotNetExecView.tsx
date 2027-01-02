import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  CodeIcon,
  CpuIcon,
  Layers01Icon,
  PuzzleIcon,
  RefreshIcon,
  Wrench01Icon,
} from '@hugeicons/core-free-icons';

import { api, classifyError } from '@/api';
import type { SysInfoSnapshotData } from '@/components/diagnostics/formatters';
import type { InlineErrorValue } from '@/components/InlineErrorAlert';
import {
  DotNetAssemblyPanel,
  type AssemblyPrefill,
} from '@/components/dotnet-exec/DotNetAssemblyPanel';
import { DotNetBundlePanel, type BundlePrefill } from '@/components/dotnet-exec/DotNetBundlePanel';
import {
  DotNetExecConfirmDialog,
  type DotNetExecConfirmState,
} from '@/components/dotnet-exec/DotNetExecConfirmDialog';
import { DotNetInteropPanel } from '@/components/dotnet-exec/DotNetInteropPanel';
import {
  DotNetNativePanel,
  type DotNetNativePrefill,
} from '@/components/dotnet-exec/DotNetNativePanel';
import {
  DotNetSnippetPanel,
  type SnippetPrefill,
} from '@/components/dotnet-exec/DotNetSnippetPanel';
import { PluginRunLogPanel } from '@/components/plugins/PluginRunLogPanel';
import {
  JavaWorkbenchShell,
  type JavaWorkbenchHistoryItem,
  type JavaWorkbenchNavTab,
} from '@/components/workbench/JavaWorkbenchShell';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Spinner } from '@/components/ui/spinner';
import {
  classifyDotNetExecSource,
  deriveDotNetTargetEnvFromStatusAndDiag,
  mapDotNetHistoryEntryToRefill,
  resolveDotNetExecInitialAction,
  type DotNetExecInitialActionKind,
} from '@/lib/dotnet/dotnetExecHelpers';
import { useI18n } from '@/lib/i18n';
import type {
  DotNetBundleHandle,
  DotNetExecEnvelope,
  DotNetExecHistoryEntry,
  DotNetExecPanelId,
  DotNetExecStatusData,
  Site,
} from '@/types';

interface Props {
  site: Site;
  offlineCachedMode?: boolean;
  latestSnapData?: SysInfoSnapshotData | null;
  initialPanel?: DotNetExecPanelId;
  initialAction?: string;
  onPanelChange?: (panel: DotNetExecPanelId, action?: string) => void;
  onCacheSummaryChange?: () => void;
}

export const DotNetExecView: React.FC<Props> = ({
  site,
  offlineCachedMode = false,
  latestSnapData = null,
  initialPanel = 'assembly',
  initialAction,
  onPanelChange,
  onCacheSummaryChange,
}) => {
  const { t, locale } = useI18n();
  const [panel, setPanel] = useState<DotNetExecPanelId>(initialPanel);
  const [errorBanner, setErrorBanner] = useState<InlineErrorValue>(null);
  const [execStatus, setExecStatus] = useState<DotNetExecStatusData | null>(null);
  const [refreshingStatus, setRefreshingStatus] = useState(false);

  const [activeEnvelope, setActiveEnvelope] = useState<DotNetExecEnvelope | null>(null);
  const [confirmState, setConfirmState] = useState<DotNetExecConfirmState | null>(null);
  const [bundleHandles, setBundleHandles] = useState<DotNetBundleHandle[]>([]);

  const [asmBusy, setAsmBusy] = useState(false);
  const [snippetBusy, setSnippetBusy] = useState(false);
  const [interopBusy, setInteropBusy] = useState(false);
  const [bundleBusy, setBundleBusy] = useState(false);
  const [nativeBusy, setNativeBusy] = useState(false);

  const [pendingSubAction, setPendingSubAction] = useState<Exclude<
    DotNetExecInitialActionKind,
    'open_history'
  > | null>(null);

  const [historyOpen, setHistoryOpen] = useState(false);
  const [historyFilter, setHistoryFilter] = useState<string>('all');
  const [historyEntries, setHistoryEntries] = useState<DotNetExecHistoryEntry[]>([]);
  const [historyDetailById, setHistoryDetailById] = useState<
    Record<string, DotNetExecHistoryEntry>
  >({});
  const [historyLoading, setHistoryLoading] = useState(false);
  const [selectedHistoryId, setSelectedHistoryId] = useState<string | null>(null);
  const historyDetailInFlightRef = useRef<Set<string>>(new Set());

  const [assemblyPrefill, setAssemblyPrefill] = useState<AssemblyPrefill | null>(null);
  const [snippetPrefill, setSnippetPrefill] = useState<SnippetPrefill | null>(null);
  const [bundlePrefill, setBundlePrefill] = useState<BundlePrefill | null>(null);
  const [nativePrefill, setNativePrefill] = useState<DotNetNativePrefill | null>(null);

  const mountedRef = useRef(true);
  const historyRefreshTimerRef = useRef<number | null>(null);

  useEffect(() => {
    mountedRef.current = true;
    setHistoryDetailById({});
    historyDetailInFlightRef.current.clear();
    return () => {
      mountedRef.current = false;
      if (historyRefreshTimerRef.current !== null) {
        window.clearTimeout(historyRefreshTimerRef.current);
        historyRefreshTimerRef.current = null;
      }
    };
  }, [site.id]);

  const selectPanel = useCallback(
    (next: DotNetExecPanelId, action?: string) => {
      setPanel(next);
      onPanelChange?.(next, action);
    },
    [onPanelChange]
  );

  useEffect(() => {
    if (initialPanel && initialPanel !== panel) {
      setPanel(initialPanel);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [initialPanel]);

  const actionHandledRef = useRef(false);
  useEffect(() => {
    if (!initialAction) {
      actionHandledRef.current = false;
      return;
    }
    if (actionHandledRef.current) return;
    actionHandledRef.current = true;

    const resolved = resolveDotNetExecInitialAction(panel, initialAction);
    if (resolved.targetPanel !== panel) {
      setPanel(resolved.targetPanel);
    }
    onPanelChange?.(resolved.targetPanel, undefined);
    if (!resolved.kind) return;
    if (resolved.kind === 'open_history') {
      setHistoryOpen(true);
      return;
    }
    if (!offlineCachedMode) {
      setPendingSubAction(resolved.kind);
    }
  }, [initialAction, offlineCachedMode, onPanelChange, panel]);

  const clearPendingSubAction = useCallback(() => {
    setPendingSubAction(null);
  }, []);

  const loadExecStatus = useCallback(async () => {
    try {
      const data = await api.getDotNetExecStatus(site.id);
      if (mountedRef.current) {
        setExecStatus(data);
      }
    } catch {
      // Non-fatal; fallback runtime metadata from site.capabilities/snapshot still renders
    }
  }, [site.id]);

  useEffect(() => {
    void loadExecStatus();
  }, [loadExecStatus]);

  const handleRefreshCollectAndStatus = useCallback(async () => {
    if (offlineCachedMode || refreshingStatus) return;
    setRefreshingStatus(true);
    setErrorBanner(null);
    try {
      await api.collectSnapshot(site.id);
      await loadExecStatus();
      onCacheSummaryChange?.();
    } catch (err) {
      if (mountedRef.current) {
        setErrorBanner(classifyError(err, locale, { context: 'dotnet_exec' }));
      }
    } finally {
      if (mountedRef.current) {
        setRefreshingStatus(false);
      }
    }
  }, [loadExecStatus, locale, offlineCachedMode, onCacheSummaryChange, refreshingStatus, site.id]);

  const loadHistory = useCallback(
    async (filterValue = historyFilter) => {
      setHistoryLoading(true);
      try {
        const panelParam = filterValue.startsWith('status:') ? 'all' : filterValue;
        const statusParam = filterValue.startsWith('status:')
          ? filterValue.slice('status:'.length)
          : undefined;
        const res = await api.listDotNetExecHistory(site.id, {
          limit: 100,
          panel: panelParam,
          status: statusParam,
          includeResponse: 'none',
        });
        if (!mountedRef.current) return;
        setHistoryEntries(res.entries ?? []);
      } catch (err) {
        if (mountedRef.current) {
          setErrorBanner(classifyError(err, locale, { context: 'dotnet_exec' }));
        }
      } finally {
        if (mountedRef.current) {
          setHistoryLoading(false);
        }
      }
    },
    [historyFilter, locale, site.id]
  );

  const loadHistoryEntryDetail = useCallback(
    async (entryId: string) => {
      if (!entryId || historyDetailInFlightRef.current.has(entryId)) return;
      historyDetailInFlightRef.current.add(entryId);
      try {
        const res = await api.listDotNetExecHistory(site.id, {
          entry_id: entryId,
          includeResponse: 'all',
        });
        if (!mountedRef.current) return;
        const fetched = (res.entries ?? []).find((e) => e.id === entryId) ?? res.entries?.[0];
        if (fetched) {
          setHistoryDetailById((prev) => ({ ...prev, [fetched.id]: fetched }));
        }
      } catch (err) {
        if (mountedRef.current) {
          setErrorBanner(classifyError(err, locale, { context: 'dotnet_exec' }));
        }
      } finally {
        historyDetailInFlightRef.current.delete(entryId);
      }
    },
    [locale, site.id]
  );

  const effectiveSelectedHistoryId = useMemo(() => {
    if (selectedHistoryId && historyEntries.some((e) => e.id === selectedHistoryId)) {
      return selectedHistoryId;
    }
    return historyEntries[0]?.id ?? null;
  }, [historyEntries, selectedHistoryId]);

  useEffect(() => {
    if (!historyOpen || !effectiveSelectedHistoryId) return;
    if (historyDetailById[effectiveSelectedHistoryId]) return;
    const summaryEntry = historyEntries.find((e) => e.id === effectiveSelectedHistoryId);
    if (summaryEntry?.response) return;
    void loadHistoryEntryDetail(effectiveSelectedHistoryId);
  }, [
    effectiveSelectedHistoryId,
    historyDetailById,
    historyEntries,
    historyOpen,
    loadHistoryEntryDetail,
  ]);

  const scheduleHistoryRefresh = useCallback(
    (filterValue = historyFilter) => {
      if (historyRefreshTimerRef.current !== null) {
        window.clearTimeout(historyRefreshTimerRef.current);
      }
      historyRefreshTimerRef.current = window.setTimeout(() => {
        historyRefreshTimerRef.current = null;
        void loadHistory(filterValue);
      }, 250);
    },
    [historyFilter, loadHistory]
  );

  useEffect(() => {
    void loadHistory(historyFilter);
  }, [historyFilter, loadHistory]);

  const handlePanelEnvelope = useCallback(
    (env: DotNetExecEnvelope) => {
      setActiveEnvelope(env);
      onCacheSummaryChange?.();
      scheduleHistoryRefresh(historyFilter);
      void loadExecStatus();
    },
    [historyFilter, loadExecStatus, onCacheSummaryChange, scheduleHistoryRefresh]
  );

  const targetEnv = useMemo(
    () => deriveDotNetTargetEnvFromStatusAndDiag(site, execStatus, latestSnapData),
    [execStatus, latestSnapData, site]
  );

  const isBusy =
    refreshingStatus || asmBusy || snippetBusy || interopBusy || bundleBusy || nativeBusy;

  const navTabs = useMemo<JavaWorkbenchNavTab<DotNetExecPanelId>[]>(() => {
    const snippetReady = Boolean(execStatus?.compiler?.installed || execStatus?.codedom_available);
    const interopReady = execStatus ? execStatus.dynamic_code_supported !== false : undefined;
    const nativeReady = execStatus ? execStatus.helper_available : undefined;
    return [
      {
        id: 'assembly',
        label: t('de.panel_assembly'),
        icon: Layers01Icon,
        badge: execStatus
          ? execStatus.active_assemblies && execStatus.active_assemblies > 0
            ? `● ${execStatus.active_assemblies}`
            : '●'
          : undefined,
        testId: 'dotnet-exec-tab-assembly',
      },
      {
        id: 'snippet',
        label: t('de.panel_snippet'),
        icon: CodeIcon,
        badge: execStatus ? (snippetReady ? '●' : '○') : undefined,
        testId: 'dotnet-exec-tab-snippet',
      },
      {
        id: 'interop',
        label: t('de.panel_interop'),
        icon: Wrench01Icon,
        badge: interopReady !== undefined ? (interopReady ? '●' : '○') : undefined,
        testId: 'dotnet-exec-tab-interop',
      },
      {
        id: 'bundle',
        label: t('de.panel_bundle'),
        icon: PuzzleIcon,
        badge:
          bundleHandles.length > 0 ? `● ${bundleHandles.length}` : execStatus ? '●' : undefined,
        testId: 'dotnet-exec-tab-bundle',
      },
      {
        id: 'native',
        label: t('de.panel_native'),
        icon: CpuIcon,
        badge: nativeReady !== undefined ? (nativeReady ? '●' : '○') : undefined,
        testId: 'dotnet-exec-tab-native',
      },
    ];
  }, [bundleHandles.length, execStatus, t]);

  const historyItems = useMemo<JavaWorkbenchHistoryItem[]>(
    () =>
      historyEntries.map((summaryEntry) => {
        const entry = historyDetailById[summaryEntry.id] ?? summaryEntry;
        const srcMeta = classifyDotNetExecSource(entry.source, t);
        const refill = mapDotNetHistoryEntryToRefill(entry);
        return {
          id: entry.id,
          createdAt: entry.created_at,
          status: entry.status,
          panel: entry.panel,
          action: entry.action,
          sourceLabel: srcMeta.label,
          sourceVariant: srcMeta.variant,
          summary: entry.target_summary || entry.error_message || `${entry.panel}:${entry.action}`,
          pluginId: entry.plugin_id,
          layerId: entry.layer_id,
          runId: entry.run_id,
          hostId: entry.host_id,
          durationMs: entry.duration_ms,
          cacheHit: entry.cache_hit,
          truncated: entry.truncated,
          errorCode: entry.error_code,
          errorMessage: entry.error_message,
          logs: entry.response?.logs,
          request: entry.request,
          response: entry.response,
          canRefill: Boolean(refill),
        };
      }),
    [historyDetailById, historyEntries, t]
  );

  const handleRefillHistoryItem = useCallback(
    (item: JavaWorkbenchHistoryItem) => {
      const entry = historyDetailById[item.id] ?? historyEntries.find((e) => e.id === item.id);
      const refill = mapDotNetHistoryEntryToRefill(entry);
      if (!refill) return;
      if (refill.kind === 'assembly_invoke') {
        setAssemblyPrefill({
          nonce: Date.now(),
          asmId: refill.asmId,
          payloadB64: refill.payloadB64,
          payloadHex: refill.payloadHex,
          artifactId: refill.artifactId,
          typeName: refill.typeName,
          method: refill.method,
          argsText: refill.argsText,
          timeoutMs: refill.timeoutMs,
          parentKind: refill.parentKind,
          bundleIds: refill.bundleIds,
        });
        selectPanel('assembly');
      } else if (refill.kind === 'snippet_run') {
        setSnippetPrefill({
          nonce: Date.now(),
          mode: refill.mode,
          source: refill.source,
          importsText: refill.importsText,
          referencesText: refill.referencesText,
          includeAppReferences: refill.includeAppReferences,
          method: refill.method,
          argsText: refill.argsText,
          paramsText: refill.paramsText,
          timeoutMs: refill.timeoutMs,
        });
        selectPanel('snippet');
      } else if (refill.kind === 'bundle_invoke') {
        setBundlePrefill({
          nonce: Date.now(),
          bundleId: refill.bundleId,
          assemblyName: refill.assemblyName,
          typeName: refill.typeName,
          method: refill.method,
          argsText: refill.argsText,
        });
        selectPanel('bundle');
      } else if (refill.kind === 'native_shellcode') {
        setNativePrefill({
          nonce: Date.now(),
          mode: 'shellcode',
          declaredOs: refill.declaredOs,
          declaredArch: refill.declaredArch,
          declaredBits: refill.declaredBits,
          executionMode: refill.executionMode,
          payloadPath: refill.payloadPath,
          argText: refill.argText,
        });
        selectPanel('native');
      } else if (refill.kind === 'native_pe') {
        setNativePrefill({
          nonce: Date.now(),
          mode: 'pe',
          payloadPath: refill.payloadPath,
          exportName: refill.exportName,
          argText: refill.argText,
        });
        selectPanel('native');
      }
      if (entry?.response) {
        setActiveEnvelope(entry.response);
      }
      setHistoryOpen(false);
    },
    [historyDetailById, historyEntries, selectPanel]
  );

  const historyFilters = useMemo(
    () => [
      { value: 'all', label: t('de.history_filter_all') },
      { value: 'assembly', label: t('de.panel_assembly') },
      { value: 'snippet', label: t('de.panel_snippet') },
      { value: 'interop', label: t('de.panel_interop') },
      { value: 'bundle', label: t('de.panel_bundle') },
      { value: 'native', label: t('de.panel_native') },
      { value: 'status:ok', label: t('de.history_filter_status_ok') },
      { value: 'status:error', label: t('de.history_filter_status_error') },
    ],
    [t]
  );

  const shellLabels = useMemo(
    () => ({
      historyBtn: t('de.history_btn'),
      historyDrawerTitle: t('de.history_title'),
      historyClose: t('de.history_close'),
      historyRefresh: t('de.history_refresh'),
      historyReadonlyNote: t('de.history_readonly'),
      historyEmpty: t('de.history_empty'),
      historyRefillBtn: t('de.history_refill'),
      historyTabTimeline: t('de.history_tab_timeline'),
      historyTabActiveLogs: t('de.history_tab_active_logs'),
      historyRequestJson: t('de.history_request_json'),
      historyResponseJson: t('de.history_response_json'),
      historyNoActiveLogs: t('de.history_no_active_logs'),
      cacheHitLabel: t('de.cache_hit'),
      cacheMissLabel: t('de.cache_miss'),
      truncatedLabel: t('de.truncated_badge'),
      offlineBanner: t('de.cached_readonly'),
      dismissError: t('de.dismiss'),
    }),
    [t]
  );

  const prims = execStatus?.connector_primitives;
  const primSummary = prims
    ? [
        prims.host_ctx ? 'host_ctx' : null,
        prims.blob_stage ? 'blob_stage' : null,
        prims.plugin_pin ? 'plugin_pin' : null,
      ]
        .filter(Boolean)
        .join(', ') || 'legacy'
    : t('de.status_unknown');

  return (
    <>
      <JavaWorkbenchShell
        testId="dotnet-exec-view"
        tabs={navTabs}
        activeTab={panel}
        onTabChange={(next) => selectPanel(next)}
        offlineCachedMode={offlineCachedMode}
        offlineBannerTestId="dotnet-exec-offline-banner"
        errorBanner={errorBanner}
        errorBannerTestId="dotnet-exec-error-banner"
        onDismissError={() => setErrorBanner(null)}
        historyOpen={historyOpen}
        onHistoryOpenChange={setHistoryOpen}
        historyToggleTestId="dotnet-exec-history-toggle"
        historyPanelTestId="dotnet-exec-history-drawer"
        historyListTestId="dotnet-exec-history-list"
        historyDetailTestId="dotnet-exec-history-detail"
        historyItems={historyItems}
        historyLoading={historyLoading}
        historyFilter={historyFilter}
        historyFilters={historyFilters}
        onHistoryFilterChange={setHistoryFilter}
        onRefreshHistory={() => void loadHistory(historyFilter)}
        selectedHistoryId={selectedHistoryId}
        onSelectHistoryId={setSelectedHistoryId}
        onRefillHistoryItem={handleRefillHistoryItem}
        activeRunLogs={
          activeEnvelope?.logs && activeEnvelope.logs.length > 0
            ? {
                logs: activeEnvelope.logs,
                status: activeEnvelope.status === 'ok' ? 'success' : 'error',
                runId: activeEnvelope.run_id,
              }
            : null
        }
        labels={shellLabels}
        navRightSlot={
          <Button
            type="button"
            size="sm"
            variant="outline"
            data-testid="dotnet-exec-refresh-btn"
            disabled={offlineCachedMode || refreshingStatus}
            onClick={() => void handleRefreshCollectAndStatus()}
          >
            {refreshingStatus ? (
              <Spinner className="size-3" />
            ) : (
              <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
            )}
            <span>{refreshingStatus ? t('de.refreshing_status') : t('de.refresh_status')}</span>
          </Button>
        }
      >
        {/* Top Runtime & Capability Summary Bar */}
        <section
          data-testid="dotnet-exec-status-bar"
          className="flex flex-wrap items-center gap-2 rounded-xl border border-border bg-card p-3 text-xs"
        >
          <Badge variant="secondary" className="font-mono text-2xs">
            <span className="truncate">
              {t('de.status_tier')}: {targetEnv.runtimeTier || targetEnv.runtimeVersion || '.NET'}
            </span>
          </Badge>
          {targetEnv.hostTrack && (
            <Badge variant="outline" className="font-mono text-2xs">
              <span className="truncate">
                {t('de.status_host_track')}: {targetEnv.hostTrack}
              </span>
            </Badge>
          )}
          <Badge variant="outline" className="font-mono text-2xs">
            <span className="truncate">
              {t('de.status_primitives')}: {primSummary}
            </span>
          </Badge>
          {execStatus?.dynamic_code_supported !== undefined && (
            <Badge
              variant={execStatus.dynamic_code_supported ? 'secondary' : 'destructive'}
              className="font-mono text-2xs"
            >
              <span className="truncate">
                {t('de.status_dynamic_code')}:{' '}
                {execStatus.dynamic_code_supported
                  ? t('de.status_supported')
                  : t('de.status_unsupported')}
              </span>
            </Badge>
          )}
          {execStatus?.codedom_available !== undefined && (
            <Badge variant="outline" className="font-mono text-2xs">
              <span className="truncate">
                {t('de.status_codedom')}:{' '}
                {execStatus.codedom_available
                  ? t('de.status_available')
                  : t('de.status_unavailable')}
              </span>
            </Badge>
          )}
          {targetEnv.libcFamily && (
            <Badge variant="outline" className="font-mono text-2xs">
              <span className="truncate">
                {t('de.status_libc')}: {targetEnv.libcFamily}
              </span>
            </Badge>
          )}
          {execStatus?.staging_noexec && (
            <Badge
              variant={execStatus.staging_noexec === 'true' ? 'destructive' : 'outline'}
              className="font-mono text-2xs"
            >
              <span className="truncate">
                {t('de.status_noexec')}:{' '}
                {execStatus.staging_noexec === 'true'
                  ? t('de.status_noexec_warn')
                  : t('de.status_ok_exec')}
              </span>
            </Badge>
          )}
          {execStatus?.compiler && execStatus.compiler.engine !== 'codedom' && (
            <Badge
              variant={execStatus.compiler.installed ? 'secondary' : 'outline'}
              className="font-mono text-2xs"
            >
              <span className="truncate">
                {t('de.status_roslyn')}:{' '}
                {execStatus.compiler.installed
                  ? t('de.status_installed')
                  : t('de.status_not_installed')}
              </span>
            </Badge>
          )}
          {execStatus && (
            <Badge
              variant={execStatus.helper_available ? 'secondary' : 'outline'}
              className="font-mono text-2xs"
            >
              <span className="truncate">
                {t('de.status_helper')}:{' '}
                {execStatus.helper_available ? t('de.status_ready') : t('de.status_unavailable')}
              </span>
            </Badge>
          )}
        </section>

        {execStatus?.warnings && execStatus.warnings.length > 0 && (
          <Alert variant="warning" data-testid="dotnet-exec-warnings">
            <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} />
            <AlertDescription>
              <ul className="list-disc pl-4 text-xs">
                {execStatus.warnings.map((w, idx) => (
                  <li key={idx}>{w}</li>
                ))}
              </ul>
            </AlertDescription>
          </Alert>
        )}

        {panel === 'assembly' && (
          <DotNetAssemblyPanel
            siteId={site.id}
            offlineCachedMode={offlineCachedMode}
            bundleHandles={bundleHandles}
            isDotNetFramework={
              execStatus?.compiler?.engine === 'codedom' ||
              latestSnapData?.runtime?.details?.dotnet?.is_core === false ||
              /^net(?:35|4\d)/i.test(targetEnv.runtimeTier || '')
            }
            onEnvelope={handlePanelEnvelope}
            onError={setErrorBanner}
            onRequestConfirm={setConfirmState}
            onAfterRun={() => scheduleHistoryRefresh(historyFilter)}
            onBusyChange={setAsmBusy}
            initialAction={pendingSubAction === 'assembly_list' ? 'assembly_list' : undefined}
            onInitialActionHandled={clearPendingSubAction}
            prefill={assemblyPrefill}
          />
        )}

        {panel === 'snippet' && (
          <DotNetSnippetPanel
            siteId={site.id}
            offlineCachedMode={offlineCachedMode}
            runtimeTier={targetEnv.runtimeTier}
            execStatus={execStatus}
            bundleHandles={bundleHandles}
            onEnvelope={handlePanelEnvelope}
            onError={setErrorBanner}
            onRequestConfirm={setConfirmState}
            onHandoffToAssembly={(artifactId, assemblyBytesB64) => {
              setAssemblyPrefill({
                nonce: Date.now(),
                artifactId: artifactId || undefined,
                payloadB64: assemblyBytesB64,
              });
              selectPanel('assembly');
            }}
            onHandoffToBundle={(artifactId, assemblyBytesB64, label) => {
              setBundlePrefill({
                nonce: Date.now(),
                stagedArtifactId: artifactId || undefined,
                stagedBytesB64: assemblyBytesB64,
                stagedLabel: label,
              });
              selectPanel('bundle');
            }}
            onAfterRun={() => scheduleHistoryRefresh(historyFilter)}
            onBusyChange={setSnippetBusy}
            initialAction={pendingSubAction === 'compiler_status' ? 'compiler_status' : undefined}
            onInitialActionHandled={clearPendingSubAction}
            prefill={snippetPrefill}
          />
        )}

        {panel === 'interop' && (
          <DotNetInteropPanel
            siteId={site.id}
            offlineCachedMode={offlineCachedMode}
            onEnvelope={handlePanelEnvelope}
            onError={setErrorBanner}
            onRequestConfirm={setConfirmState}
            onAfterRun={() => scheduleHistoryRefresh(historyFilter)}
            onBusyChange={setInteropBusy}
            initialAction={pendingSubAction === 'interop_status' ? 'interop_status' : undefined}
            onInitialActionHandled={clearPendingSubAction}
          />
        )}

        {panel === 'bundle' && (
          <DotNetBundlePanel
            siteId={site.id}
            offlineCachedMode={offlineCachedMode}
            handles={bundleHandles}
            isDotNetFramework={
              execStatus?.compiler?.engine === 'codedom' ||
              latestSnapData?.runtime?.details?.dotnet?.is_core === false ||
              /^net(?:35|4\d)/i.test(targetEnv.runtimeTier || '')
            }
            isWindowsTarget={
              (latestSnapData?.host?.os_family || site.host_os?.os_family || '').toLowerCase() ===
                'windows' || targetEnv.osFamily === 'windows'
            }
            onHandlesChange={setBundleHandles}
            onEnvelope={handlePanelEnvelope}
            onError={setErrorBanner}
            onRequestConfirm={setConfirmState}
            onAfterRun={() => scheduleHistoryRefresh(historyFilter)}
            onBusyChange={setBundleBusy}
            initialAction={pendingSubAction === 'bundle_list' ? 'bundle_list' : undefined}
            onInitialActionHandled={clearPendingSubAction}
            prefill={bundlePrefill}
          />
        )}

        {panel === 'native' && (
          <DotNetNativePanel
            siteId={site.id}
            offlineCachedMode={offlineCachedMode}
            targetEnv={targetEnv}
            onEnvelope={handlePanelEnvelope}
            onError={setErrorBanner}
            onRequestConfirm={setConfirmState}
            onJumpToInterop={() => selectPanel('interop')}
            onAfterRun={() => scheduleHistoryRefresh(historyFilter)}
            onBusyChange={setNativeBusy}
            initialAction={pendingSubAction === 'native_probe' ? 'native_probe' : undefined}
            onInitialActionHandled={clearPendingSubAction}
            prefill={nativePrefill}
          />
        )}

        {activeEnvelope && (
          <div className="flex flex-col gap-2" data-testid="dotnet-exec-active-run">
            <section
              data-testid="dotnet-exec-meta-bar"
              className="flex flex-wrap items-center gap-2 rounded-xl border border-border bg-card px-3 py-2 text-2xs"
            >
              <Badge
                variant={activeEnvelope.status === 'ok' ? 'secondary' : 'destructive'}
                className="font-mono text-3xs"
              >
                <span className="truncate">{`${activeEnvelope.panel}:${activeEnvelope.action}`}</span>
              </Badge>
              {activeEnvelope.plugin_id && (
                <Badge variant="outline" className="font-mono text-3xs">
                  <span className="truncate">
                    {t('de.meta_plugin')}: {activeEnvelope.plugin_id}
                    {activeEnvelope.plugin_ver ? `@${activeEnvelope.plugin_ver}` : ''}
                  </span>
                </Badge>
              )}
              {activeEnvelope.run_id && (
                <Badge variant="outline" className="font-mono text-3xs">
                  <span className="truncate">
                    {t('de.meta_run')}: {activeEnvelope.run_id}
                  </span>
                </Badge>
              )}
              {activeEnvelope.host_id && (
                <Badge variant="outline" className="font-mono text-3xs">
                  <span className="truncate">
                    {t('de.meta_host')}: {activeEnvelope.host_id}
                  </span>
                </Badge>
              )}
              <Badge variant="outline" className="font-mono text-3xs">
                <span className="truncate">
                  {activeEnvelope.cache_hit ? t('de.cache_hit') : t('de.cache_miss')}
                </span>
              </Badge>
              <Badge variant="outline" className="font-mono text-3xs tabular-nums">
                <span className="truncate">
                  {t('de.meta_duration')}: {activeEnvelope.duration_ms}ms
                </span>
              </Badge>
              {activeEnvelope.truncated && (
                <Badge variant="destructive" className="text-3xs">
                  <span className="truncate">{t('de.truncated_badge')}</span>
                </Badge>
              )}
            </section>
            {activeEnvelope.logs && activeEnvelope.logs.length > 0 && (
              <PluginRunLogPanel
                logs={activeEnvelope.logs}
                status={activeEnvelope.status === 'ok' ? 'success' : 'error'}
                runId={activeEnvelope.run_id}
              />
            )}
          </div>
        )}
      </JavaWorkbenchShell>

      <DotNetExecConfirmDialog
        state={confirmState}
        busy={isBusy}
        onClose={() => setConfirmState(null)}
      />
    </>
  );
};
