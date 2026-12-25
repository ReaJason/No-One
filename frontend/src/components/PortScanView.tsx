import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  ArrowDown01Icon,
  Cancel01Icon,
  Copy01Icon,
  FileSearchIcon,
  InformationCircleIcon,
  PlayIcon,
  Radar01Icon,
  RefreshIcon,
  Settings01Icon,
  SlidersHorizontalIcon,
  Tick02Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, classifyError, type AppError } from '@/api';
import { ErrorFeedbackPanel } from '@/components/ErrorFeedbackPanel';
import { EmptyState, type EmptyAction, type EmptyStateProps } from '@/components/empty/EmptyState';
import { DiagnosticsWireframe } from '@/components/empty/EmptyWireframes';
import { PortScanCIDRPanel } from '@/components/portscan/PortScanCIDRPanel';
import {
  PortScanCatalogDialog,
  PortScanOptionsDialog,
} from '@/components/portscan/PortScanDialogs';
import { PortScanHistoryDialog } from '@/components/portscan/PortScanHistoryDialog';
import { PortScanResultsPanel } from '@/components/portscan/PortScanResultsPanel';
import {
  PortScanSkeleton,
  RiskLevelBadge,
  formatPortScanEnhanceError,
} from '@/components/portscan/portScanUi';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { Field, FieldError, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { ScrollArea } from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Skeleton } from '@/components/ui/skeleton';
import { Spinner } from '@/components/ui/spinner';
import { pushToast } from '@/components/ui/toast';
import { ToolPageHeader } from '@/components/ui/tool-page-header';
import { DisabledTooltipWrapper, TooltipLabel } from '@/components/ui/tooltip';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { usePortScanCIDRWorkspace } from '@/hooks/usePortScanCIDRWorkspace';
import { useTabActiveRef } from '@/hooks/useTabActive';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import {
  DEFAULT_PORT_SCAN_ENHANCE_INPUT,
  buildPortScanEnhanceFields,
  type PortScanEnhanceInput,
} from '@/lib/portScanEnhanced';
import {
  MAX_CIDR_HOSTS,
  isPortScanCIDRStatusActive,
  parseUnifiedScanTarget,
} from '@/lib/portScanCIDR';
import {
  historyCriticalCount,
  historyTargetLabel,
  isHistoryCIDREntry,
  isPortScanCIDRReport,
  isPortScanResponse,
} from '@/lib/portScanHistory';
import {
  DEFAULT_SCAN_DEADLINE_MS,
  MAX_PRESET_PORTS,
  computeEffectivePortSelection,
  deriveActivePresetId,
  estimateWorstCaseScanMs,
  formatPresetDisplayName,
  parsePortsExprPreview,
} from '@/lib/portScanPresets';
import { hasPersistedPortScanPreferences } from '@/lib/sitePreferences';
import { formatLocalDateTime } from '@/lib/time';
import { subscribeSyncMessages } from '@/lib/windowSync';
import type {
  PortScanCIDRReport,
  PortScanCIDRTask,
  PortScanHistoryEntry,
  PortScanReportResponse,
  PortScanResponse,
  RiskPortPreset,
  RiskPortSpec,
  Site,
  SitePortScanPreferences,
} from '@/types';

interface Props {
  site: Site;
  offlineCachedMode?: boolean;
  preferences?: SitePortScanPreferences;
  onUpdatePreferences?: (patch: SitePortScanPreferences) => void;
  suggestedTargets?: string[];
  onOpenSettings?: () => void;
  onOpenPresetSettings?: () => void;
  onInspectPortInProcNet?: (port: number) => void;
  onOpenPortInHttpRepeater?: (url: string) => void;
  onBackToDiagnostics?: () => void;
  onReconnect?: () => void;
  reconnecting?: boolean;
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

function formatHistoryOptionLabel(
  entry: PortScanHistoryEntry,
  t: ReturnType<typeof useI18n>['t']
): string {
  const parts: string[] = [formatLocalDateTime(entry.created_at), historyTargetLabel(entry)];
  if (isHistoryCIDREntry(entry)) parts.push(t('portscan.history_cidr_badge'));
  const enhanced =
    Boolean(entry.enhanced) ||
    (entry.banner_count ?? 0) > 0 ||
    (entry.fingerprint_count ?? 0) > 0 ||
    (entry.udp_probe_count ?? 0) > 0;
  if (enhanced) parts.push(t('portscan.history_enhanced_badge'));
  if (entry.error_message) {
    parts.push(t('portscan.history_error_badge'));
    return parts.join(' · ');
  }
  parts.push(t('portscan.history_open_badge', { open: entry.open_count }));
  const criticalCount = historyCriticalCount(entry);
  if (criticalCount > 0) {
    parts.push(t('portscan.history_critical_badge', { count: criticalCount }));
  }
  return parts.join(' · ');
}

export const PortScanView: React.FC<Props> = ({
  site,
  offlineCachedMode = false,
  preferences,
  onUpdatePreferences,
  suggestedTargets = [],
  onOpenSettings,
  onOpenPresetSettings,
  onInspectPortInProcNet,
  onOpenPortInHttpRepeater,
  onBackToDiagnostics,
  onReconnect,
  reconnecting = false,
}) => {
  const isActiveRef = useTabActiveRef('portscan');
  const { t, locale } = useI18n();
  const defaultConcurrency = site.runtime === 'asp' ? '16' : '64';

  const [catalog, setCatalog] = useState<RiskPortSpec[]>([]);
  const [presets, setPresets] = useState<RiskPortPreset[]>([]);
  const [catalogLoading, setCatalogLoading] = useState(true);
  const [catalogError, setCatalogError] = useState(false);

  const [targetIp, setTargetIp] = useState(() => preferences?.target_ip ?? '127.0.0.1');
  const [targetTouched, setTargetTouched] = useState(false);
  const [includeCommon, setIncludeCommon] = useState(() => preferences?.include_common ?? true);
  const [portsExpr, setPortsExpr] = useState(() => preferences?.ports_expr ?? '');
  const [portsTouched, setPortsTouched] = useState(false);
  const [timeoutMs, setTimeoutMs] = useState(() =>
    preferences?.timeout_ms !== undefined ? String(preferences.timeout_ms) : '800'
  );
  const [concurrency, setConcurrency] = useState(() =>
    preferences?.concurrency !== undefined ? String(preferences.concurrency) : defaultConcurrency
  );

  const preferencesRef = useRef(preferences);
  preferencesRef.current = preferences;
  const onUpdatePreferencesRef = useRef(onUpdatePreferences);
  onUpdatePreferencesRef.current = onUpdatePreferences;
  const pendingPatchRef = useRef<SitePortScanPreferences>({});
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
    (patch: SitePortScanPreferences, immediate = false) => {
      pendingPatchRef.current = { ...pendingPatchRef.current, ...patch };
      if (immediate) {
        flushPendingPreferences();
        return;
      }
      if (saveTimerRef.current !== null) {
        clearTimeout(saveTimerRef.current);
      }
      saveTimerRef.current = setTimeout(flushPendingPreferences, 300);
    },
    [flushPendingPreferences]
  );

  useEffect(() => {
    return () => {
      flushPendingPreferences();
    };
  }, [flushPendingPreferences]);

  useEffect(() => {
    if (preferences?.target_ip !== undefined) setTargetIp(preferences.target_ip);
  }, [preferences?.target_ip]);
  useEffect(() => {
    if (preferences?.include_common !== undefined) setIncludeCommon(preferences.include_common);
  }, [preferences?.include_common]);
  useEffect(() => {
    if (preferences?.ports_expr !== undefined) setPortsExpr(preferences.ports_expr);
  }, [preferences?.ports_expr]);
  useEffect(() => {
    if (preferences?.timeout_ms !== undefined) setTimeoutMs(String(preferences.timeout_ms));
  }, [preferences?.timeout_ms]);
  useEffect(() => {
    if (preferences?.concurrency !== undefined) setConcurrency(String(preferences.concurrency));
  }, [preferences?.concurrency]);

  const [optionsOpen, setOptionsOpen] = useState(false);
  const [catalogDialogOpen, setCatalogDialogOpen] = useState(false);
  const [historyDialogOpen, setHistoryDialogOpen] = useState(false);
  const [activeView, setActiveView] = useState<'single' | 'cidr'>('single');
  const [enhanceInput, setEnhanceInput] = useState<PortScanEnhanceInput>(() => ({
    ...DEFAULT_PORT_SCAN_ENHANCE_INPUT,
  }));
  const [cidrStarting, setCidrStarting] = useState(false);
  const [cidrActionErrorRaw, setCidrActionErrorRaw] = useState<unknown>(null);
  const [cidrCancellingTaskId, setCidrCancellingTaskId] = useState<string | null>(null);
  const [selectedCidrTaskId, setSelectedCidrTaskId] = useState('');
  const [cidrHistoryReport, setCidrHistoryReport] = useState<{
    report: PortScanCIDRReport;
    entry: PortScanHistoryEntry;
  } | null>(null);

  const [scanning, setScanning] = useState(false);
  const [scanMeta, setScanMeta] = useState<{ ip: string; count: number; startedAt: number } | null>(
    null
  );
  const [scanElapsedMs, setScanElapsedMs] = useState(0);
  const showScanSpinner = useDelayedLoading(scanning || cidrStarting);

  const [result, setResult] = useState<PortScanResponse | null>(null);
  const [errorRaw, setErrorRaw] = useState<unknown>(null);
  const [history, setHistory] = useState<PortScanHistoryEntry[]>([]);
  const [historyLoading, setHistoryLoading] = useState(true);
  const [selectedHistoryId, setSelectedHistoryId] = useState<string>('');
  const [liveAnnouncement, setLiveAnnouncement] = useState('');

  const abortRef = useRef<AbortController | null>(null);
  const cidrStartAbortRef = useRef<AbortController | null>(null);
  const historyResponsesRef = useRef<Map<string, PortScanReportResponse>>(new Map());
  const historyFetchAbortRef = useRef<AbortController | null>(null);
  const historyApplySeqRef = useRef(0);
  const siteIdRef = useRef(site.id);
  siteIdRef.current = site.id;
  const hasActiveCidrTaskRef = useRef(false);
  const initialCidrViewSyncedRef = useRef(false);

  const error: AppError | null = useMemo(
    () => (errorRaw ? classifyError(errorRaw, locale) : null),
    [errorRaw, locale]
  );

  const applyResolvedHistoryResponse = useCallback(
    (entry: PortScanHistoryEntry, response: PortScanReportResponse | undefined) => {
      const isCidrEntry = isHistoryCIDREntry(entry);
      if (response && isPortScanCIDRReport(response)) {
        setCidrHistoryReport({ report: response, entry });
        setSelectedCidrTaskId('');
        setResult(null);
        setErrorRaw(null);
        setCidrActionErrorRaw(null);
        return;
      }
      setCidrHistoryReport(null);
      if (isCidrEntry) {
        setResult(null);
        setErrorRaw(entry.error_message || 'port_scan_failed');
        setCidrActionErrorRaw(entry.error_message || 'port_scan_failed');
        return;
      }
      setCidrActionErrorRaw(null);
      if (response && isPortScanResponse(response)) {
        setResult(response);
        setErrorRaw(null);
      } else {
        setResult(null);
        setErrorRaw(entry.error_message || 'port_scan_failed');
      }
    },
    []
  );

  const applyHistoryEntry = useCallback(
    (
      entry: PortScanHistoryEntry,
      options: { applyFormParams?: boolean; persist?: boolean } = {}
    ) => {
      const { applyFormParams = true, persist = false } = options;
      historyFetchAbortRef.current?.abort();
      historyFetchAbortRef.current = null;
      const applySeq = ++historyApplySeqRef.current;
      const isCidrEntry = isHistoryCIDREntry(entry);
      setSelectedHistoryId(entry.id);
      setActiveView(isCidrEntry ? 'cidr' : 'single');
      if (applyFormParams) {
        const nextExpr = entry.ports_expr || '';
        setPortsExpr(nextExpr);
        setIncludeCommon(entry.include_common);
        setPortsTouched(false);
        const patch: SitePortScanPreferences = {
          ports_expr: nextExpr,
          include_common: entry.include_common,
        };
        const nextTarget = isCidrEntry
          ? entry.target_cidr || entry.target_ip || ''
          : entry.target_ip || '127.0.0.1';
        setTargetIp(nextTarget);
        setTargetTouched(false);
        if (nextTarget) {
          patch.target_ip = nextTarget;
        }
        if (entry.timeout_ms) {
          setTimeoutMs(String(entry.timeout_ms));
          if (entry.timeout_ms >= 100 && entry.timeout_ms <= 5000) {
            patch.timeout_ms = entry.timeout_ms;
          }
        }
        if (entry.concurrency) {
          setConcurrency(String(entry.concurrency));
          if (entry.concurrency >= 1 && entry.concurrency <= 128) {
            patch.concurrency = entry.concurrency;
          }
        }
        if (persist) {
          queuePreferencesPatch(patch, true);
        }
      }
      const cached = historyResponsesRef.current.get(entry.id) ?? entry.response;
      if (cached) {
        historyResponsesRef.current.set(entry.id, cached);
        applyResolvedHistoryResponse(entry, cached);
        return;
      }
      if (entry.has_response !== false && !entry.error_message) {
        const ctrl = new AbortController();
        historyFetchAbortRef.current = ctrl;
        void api
          .getSitePortScanHistoryEntry(site.id, entry.id, ctrl.signal)
          .then((res) => {
            if (
              historyFetchAbortRef.current !== ctrl ||
              ctrl.signal.aborted ||
              historyApplySeqRef.current !== applySeq
            ) {
              return;
            }
            historyFetchAbortRef.current = null;
            const fetched = res.entry;
            if (fetched?.response) {
              historyResponsesRef.current.set(entry.id, fetched.response);
            }
            applyResolvedHistoryResponse(fetched ?? entry, fetched?.response);
          })
          .catch((err) => {
            if (historyFetchAbortRef.current !== ctrl || ctrl.signal.aborted) return;
            historyFetchAbortRef.current = null;
            if (err instanceof DOMException && err.name === 'AbortError') return;
            setErrorRaw(err);
          });
        return;
      }
      applyResolvedHistoryResponse(entry, undefined);
    },
    [applyResolvedHistoryResponse, queuePreferencesPatch, site.id]
  );

  const historyListAbortRef = useRef<AbortController | null>(null);

  const loadHistory = useCallback(
    async (autoSelectLatest = false, prefetchedLatest?: PortScanReportResponse) => {
      historyListAbortRef.current?.abort();
      const ctrl = new AbortController();
      historyListAbortRef.current = ctrl;
      try {
        const includeResponse = prefetchedLatest ? 'none' : autoSelectLatest ? 'latest' : 'none';
        const res = await api.listSitePortScanHistory(site.id, { includeResponse }, ctrl.signal);
        if (historyListAbortRef.current !== ctrl || ctrl.signal.aborted) return;
        const list = res.entries ?? [];
        for (const item of list) {
          if (item.response) {
            historyResponsesRef.current.set(item.id, item.response);
          }
        }
        if (prefetchedLatest && list[0]) {
          historyResponsesRef.current.set(list[0].id, prefetchedLatest);
        }
        setHistory(list);
        if (autoSelectLatest && list.length > 0 && !hasActiveCidrTaskRef.current) {
          applyHistoryEntry(list[0], {
            applyFormParams: !hasPersistedPortScanPreferences(preferencesRef.current),
            persist: false,
          });
        }
      } catch {
        // non-blocking history fetch
      } finally {
        if (historyListAbortRef.current === ctrl) {
          historyListAbortRef.current = null;
          setHistoryLoading(false);
        }
      }
    },
    [applyHistoryEntry, site.id]
  );

  useEffect(() => {
    cidrStartAbortRef.current?.abort();
    cidrStartAbortRef.current = null;
    historyFetchAbortRef.current?.abort();
    historyFetchAbortRef.current = null;
    historyListAbortRef.current?.abort();
    historyListAbortRef.current = null;
    historyApplySeqRef.current++;
    historyResponsesRef.current.clear();
    initialCidrViewSyncedRef.current = false;
    setHistory([]);
    setSelectedHistoryId('');
    setResult(null);
    setErrorRaw(null);
    setHistoryLoading(true);
    setActiveView('single');
    setEnhanceInput({ ...DEFAULT_PORT_SCAN_ENHANCE_INPUT });
    setCidrStarting(false);
    setCidrActionErrorRaw(null);
    setCidrCancellingTaskId(null);
    setSelectedCidrTaskId('');
    setCidrHistoryReport(null);
    setHistoryDialogOpen(false);
    void loadHistory(true);
    return () => {
      historyListAbortRef.current?.abort();
      historyListAbortRef.current = null;
      historyFetchAbortRef.current?.abort();
      historyFetchAbortRef.current = null;
    };
  }, [loadHistory]);

  const handleCidrTaskFinished = useCallback(
    (task: PortScanCIDRTask) => {
      void loadHistory(false);
      if (task.status === 'completed') {
        const msg = t('portscan.cidr_toast_finished', {
          cidr: task.cidr,
          openPorts: task.open_port_count,
          openHosts: task.open_host_count,
        });
        setLiveAnnouncement(msg);
        pushToast(msg, 'success');
        return;
      }
      if (task.status === 'failed') {
        const msg = t('portscan.cidr_toast_failed', { cidr: task.cidr });
        setLiveAnnouncement(msg);
        pushToast(msg, 'error');
        return;
      }
      if (task.status === 'cancelled') {
        const msg = t('portscan.cidr_toast_cancelled', { cidr: task.cidr });
        setLiveAnnouncement(msg);
        pushToast(msg, 'info');
        return;
      }
      if (task.status === 'interrupted') {
        const msg = t('portscan.cidr_toast_interrupted', { cidr: task.cidr });
        setLiveAnnouncement(msg);
        pushToast(msg, 'info');
      }
    },
    [loadHistory, t]
  );

  const {
    tasks: cidrTasks,
    loading: cidrTasksLoading,
    errorRaw: cidrTasksErrorRaw,
    startTask: startCidrTask,
    cancelTask: cancelCidrTask,
    reloadTasks: reloadCidrTasks,
  } = usePortScanCIDRWorkspace(site.id, handleCidrTaskFinished, !offlineCachedMode);

  const activeCidrTask = useMemo(
    () => cidrTasks.find((item) => isPortScanCIDRStatusActive(item.status)) ?? null,
    [cidrTasks]
  );
  hasActiveCidrTaskRef.current = Boolean(activeCidrTask);

  useEffect(() => {
    if (cidrTasksLoading || initialCidrViewSyncedRef.current) return;
    initialCidrViewSyncedRef.current = true;
    if (activeCidrTask && !scanning) {
      setActiveView('cidr');
      setCidrHistoryReport(null);
      setSelectedHistoryId('');
      setSelectedCidrTaskId(activeCidrTask.id);
    }
  }, [activeCidrTask, cidrTasksLoading, scanning]);

  useEffect(() => {
    setCidrActionErrorRaw(null);
  }, [site.id]);

  const loadCatalog = useCallback(async (showLoading = false) => {
    if (showLoading) setCatalogLoading(true);
    setCatalogError(false);
    try {
      const res = await api.getPortScanCatalog();
      setCatalog(res.ports ?? []);
      setPresets(res.presets ?? []);
      if (res.default_ip) setTargetIp((prev) => prev || res.default_ip);
    } catch {
      setCatalogError(true);
    } finally {
      setCatalogLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadCatalog(true);
  }, [loadCatalog]);

  useEffect(() => {
    return subscribeSyncMessages((msg) => {
      if (msg.type === 'portscan-presets-changed') {
        void loadCatalog(false);
      }
    });
  }, [loadCatalog]);

  useEffect(() => {
    return () => {
      abortRef.current?.abort();
      cidrStartAbortRef.current?.abort();
      historyFetchAbortRef.current?.abort();
    };
  }, []);

  useEffect(() => {
    if (!scanning || !scanMeta) {
      setScanElapsedMs(0);
      return;
    }
    setScanElapsedMs(Date.now() - scanMeta.startedAt);
    const id = window.setInterval(() => {
      setScanElapsedMs(Date.now() - scanMeta.startedAt);
    }, 200);
    return () => window.clearInterval(id);
  }, [scanMeta, scanning]);

  const quickTargets = useMemo(() => {
    const out: string[] = ['127.0.0.1'];
    const seen = new Set<string>(out);
    for (const raw of suggestedTargets) {
      const ip = raw.trim();
      if (!ip || seen.has(ip)) continue;
      seen.add(ip);
      out.push(ip);
    }
    return out.slice(0, 4);
  }, [suggestedTargets]);

  const localTargetSet = useMemo(() => {
    const set = new Set<string>(['127.0.0.1', 'localhost', '::1']);
    for (const raw of suggestedTargets) {
      const ip = raw
        .trim()
        .toLowerCase()
        .replace(/^\[|\]$/g, '');
      if (ip) set.add(ip);
    }
    return set;
  }, [suggestedTargets]);

  const catalogPorts = useMemo(() => catalog.map((p) => p.port), [catalog]);

  const criticalPorts = useMemo(
    () => catalog.filter((p) => p.risk_level === 'critical').map((p) => p.port),
    [catalog]
  );

  const catalogBreakdown = useMemo(() => {
    let critical = 0;
    let high = 0;
    let medium = 0;
    for (const item of catalog) {
      if (item.risk_level === 'critical') critical += 1;
      else if (item.risk_level === 'high') high += 1;
      else if (item.risk_level === 'medium') medium += 1;
    }
    return { critical, high, medium };
  }, [catalog]);

  const presetById = useMemo(() => {
    const map = new Map<string, RiskPortPreset>();
    for (const p of presets) map.set(p.id, p);
    return map;
  }, [presets]);

  const parsedPorts = useMemo(() => parsePortsExprPreview(portsExpr), [portsExpr]);

  const effectiveSelection = useMemo(
    () => computeEffectivePortSelection(catalogPorts, includeCommon, parsedPorts),
    [catalogPorts, includeCommon, parsedPorts]
  );

  const activePresetId = useMemo(
    () =>
      deriveActivePresetId({
        includeCommon,
        portsExpr,
        customParsed: parsedPorts,
        criticalPorts,
        presets,
      }),
    [criticalPorts, includeCommon, parsedPorts, portsExpr, presets]
  );

  const parsedTarget = useMemo(() => parseUnifiedScanTarget(targetIp), [targetIp]);

  const targetErrorMessage = useMemo(() => {
    if (parsedTarget.ok) return null;
    if (parsedTarget.errorCode === 'empty') {
      return targetTouched ? t('portscan.target_required') : null;
    }
    if (parsedTarget.errorCode === 'invalid_target') {
      return t('portscan.target_invalid');
    }
    if (parsedTarget.errorCode === 'invalid_cidr') {
      return t('portscan.cidr_invalid');
    }
    return t('portscan.cidr_too_large', { max: MAX_CIDR_HOSTS });
  }, [parsedTarget, t, targetTouched]);

  const portsErrorMessage = useMemo(() => {
    if (parsedPorts.errorKey === 'invalid_token') {
      return t('portscan.ports_invalid_token', { token: parsedPorts.invalidToken ?? '' });
    }
    if (parsedPorts.errorKey === 'too_many' || effectiveSelection.exceedsLimit) {
      return t('portscan.ports_too_many');
    }
    if (!includeCommon && !portsExpr.trim() && portsTouched) {
      return t('portscan.need_ports');
    }
    return null;
  }, [
    effectiveSelection.exceedsLimit,
    includeCommon,
    parsedPorts.errorKey,
    parsedPorts.invalidToken,
    portsExpr,
    portsTouched,
    t,
  ]);

  const enhanceBuild = useMemo(() => buildPortScanEnhanceFields(enhanceInput), [enhanceInput]);

  const enhanceErrorMessage = useMemo(
    () => formatPortScanEnhanceError(enhanceBuild, t),
    [enhanceBuild, t]
  );

  const cidrActionError: AppError | null = useMemo(
    () => (cidrActionErrorRaw ? classifyError(cidrActionErrorRaw, locale) : null),
    [cidrActionErrorRaw, locale]
  );

  const cidrTasksError: AppError | null = useMemo(
    () => (cidrTasksErrorRaw ? classifyError(cidrTasksErrorRaw, locale) : null),
    [cidrTasksErrorRaw, locale]
  );

  const parsedTimeoutNum = Number.parseInt(timeoutMs, 10);
  const parsedConcNum = Number.parseInt(concurrency, 10);
  const displayTimeout = Number.isFinite(parsedTimeoutNum) ? parsedTimeoutNum : 800;
  const displayConc = Number.isFinite(parsedConcNum) ? parsedConcNum : Number(defaultConcurrency);

  const worstCaseMs = useMemo(
    () => estimateWorstCaseScanMs(effectiveSelection.count, displayTimeout, displayConc),
    [displayConc, displayTimeout, effectiveSelection.count]
  );
  const exceedsBudgetWarning =
    !offlineCachedMode && !scanning && !cidrStarting && worstCaseMs > DEFAULT_SCAN_DEADLINE_MS;

  const scanBlockReason = useMemo(() => {
    if (offlineCachedMode) return t('portscan.offline');
    if (!parsedTarget.ok) {
      if (parsedTarget.errorCode === 'empty') return t('portscan.target_required');
      if (parsedTarget.errorCode === 'invalid_target') return t('portscan.target_invalid');
      if (parsedTarget.errorCode === 'invalid_cidr') return t('portscan.cidr_invalid');
      return t('portscan.cidr_too_large', { max: MAX_CIDR_HOSTS });
    }
    if (parsedPorts.errorKey === 'invalid_token') {
      return t('portscan.ports_invalid_token', { token: parsedPorts.invalidToken ?? '' });
    }
    if (parsedPorts.errorKey === 'too_many' || effectiveSelection.exceedsLimit) {
      return t('portscan.ports_too_many');
    }
    if (effectiveSelection.count === 0) return t('portscan.need_ports');
    if (!enhanceBuild.ok) {
      return enhanceErrorMessage ?? t('portscan.enh_error_invalid_parameter_generic');
    }
    return null;
  }, [
    effectiveSelection.count,
    effectiveSelection.exceedsLimit,
    enhanceBuild.ok,
    enhanceErrorMessage,
    offlineCachedMode,
    parsedPorts.errorKey,
    parsedPorts.invalidToken,
    parsedTarget,
    t,
  ]);

  const applyPreset = useCallback(
    (ports: number[] | null) => {
      setPortsTouched(true);
      if (ports === null) {
        setIncludeCommon(true);
        setPortsExpr('');
        queuePreferencesPatch({ include_common: true, ports_expr: '' }, true);
        return;
      }
      const expr = ports.join(', ');
      setIncludeCommon(false);
      setPortsExpr(expr);
      queuePreferencesPatch({ include_common: false, ports_expr: expr }, true);
    },
    [queuePreferencesPatch]
  );

  const handleSaveOptions = useCallback(
    (next: { timeoutMs: string; concurrency: string; enhanceInput: PortScanEnhanceInput }) => {
      setTimeoutMs(next.timeoutMs);
      setConcurrency(next.concurrency);
      setEnhanceInput(next.enhanceInput);
      const patch: SitePortScanPreferences = {};
      const parsedTimeout = Number.parseInt(next.timeoutMs, 10);
      if (Number.isFinite(parsedTimeout) && parsedTimeout >= 100 && parsedTimeout <= 5000) {
        patch.timeout_ms = parsedTimeout;
      }
      const parsedConc = Number.parseInt(next.concurrency, 10);
      if (Number.isFinite(parsedConc) && parsedConc >= 1 && parsedConc <= 128) {
        patch.concurrency = parsedConc;
      }
      if (Object.keys(patch).length > 0) {
        queuePreferencesPatch(patch, true);
      }
    },
    [queuePreferencesPatch]
  );

  const persistFormPreferences = useCallback(
    (trimmedTarget: string) => {
      const scanPrefsPatch: SitePortScanPreferences = {
        target_ip: trimmedTarget,
        ports_expr: portsExpr.trim(),
        include_common: includeCommon,
      };
      if (
        Number.isFinite(parsedTimeoutNum) &&
        parsedTimeoutNum >= 100 &&
        parsedTimeoutNum <= 5000
      ) {
        scanPrefsPatch.timeout_ms = parsedTimeoutNum;
      }
      if (Number.isFinite(parsedConcNum) && parsedConcNum >= 1 && parsedConcNum <= 128) {
        scanPrefsPatch.concurrency = parsedConcNum;
      }
      queuePreferencesPatch(scanPrefsPatch, true);
    },
    [includeCommon, parsedConcNum, parsedTimeoutNum, portsExpr, queuePreferencesPatch]
  );

  const handleScan = useCallback(async () => {
    if (scanning || cidrStarting || offlineCachedMode) return;
    if (scanBlockReason || parsedTarget.kind !== 'single' || !parsedTarget.ok) return;

    const trimmedIp = parsedTarget.target;
    const trimmedExpr = portsExpr.trim();
    persistFormPreferences(trimmedIp);

    abortRef.current?.abort();
    historyFetchAbortRef.current?.abort();
    historyFetchAbortRef.current = null;
    historyApplySeqRef.current++;
    const ctrl = new AbortController();
    abortRef.current = ctrl;

    setActiveView('single');
    setSelectedHistoryId('');
    setCidrHistoryReport(null);
    setScanning(true);
    setErrorRaw(null);
    setScanMeta({
      ip: trimmedIp,
      count: effectiveSelection.count,
      startedAt: Date.now(),
    });
    setLiveAnnouncement(
      t('portscan.scanning_banner', {
        ip: trimmedIp,
        count: effectiveSelection.count,
        elapsed: '0.0',
      })
    );

    try {
      const resp = await api.scanSitePorts(
        site.id,
        {
          ip: trimmedIp,
          ports_expr: trimmedExpr || undefined,
          include_common_risk_ports: includeCommon,
          timeout_ms: Number.isFinite(parsedTimeoutNum) ? parsedTimeoutNum : undefined,
          concurrency: Number.isFinite(parsedConcNum) ? parsedConcNum : undefined,
          ...(enhanceBuild.ok ? enhanceBuild.fields : {}),
        },
        ctrl.signal
      );
      setResult(resp);
      void loadHistory(true, resp);
      const doneMsg = t('portscan.toast_done', {
        ip: resp.ip,
        open: resp.summary.open_count,
        checked: resp.summary.checked_count,
        ms: resp.duration_ms,
      });
      setLiveAnnouncement(doneMsg);
      pushToast(doneMsg, 'success');
    } catch (err) {
      if (err instanceof DOMException && err.name === 'AbortError') {
        const canceledMsg = t('portscan.toast_canceled');
        setLiveAnnouncement(canceledMsg);
        pushToast(canceledMsg, 'info');
        return;
      }
      setErrorRaw(err);
      void loadHistory(false);
    } finally {
      if (abortRef.current === ctrl) {
        abortRef.current = null;
      }
      setScanning(false);
      setScanMeta(null);
    }
  }, [
    cidrStarting,
    effectiveSelection.count,
    enhanceBuild,
    includeCommon,
    loadHistory,
    offlineCachedMode,
    parsedConcNum,
    parsedTarget,
    parsedTimeoutNum,
    persistFormPreferences,
    portsExpr,
    scanBlockReason,
    scanning,
    site.id,
    t,
  ]);

  const handleCancel = useCallback(() => {
    abortRef.current?.abort();
  }, []);

  const handleStartCIDR = useCallback(async () => {
    if (cidrStarting || scanning || offlineCachedMode) return;
    if (scanBlockReason || parsedTarget.kind !== 'cidr' || !parsedTarget.ok || !enhanceBuild.ok) {
      return;
    }
    const trimmedTarget = targetIp.trim();
    const trimmedExpr = portsExpr.trim();
    const requestSiteId = site.id;
    persistFormPreferences(trimmedTarget);
    cidrStartAbortRef.current?.abort();
    const ctrl = new AbortController();
    cidrStartAbortRef.current = ctrl;
    setActiveView('cidr');
    setCidrStarting(true);
    setCidrActionErrorRaw(null);
    try {
      const task = await startCidrTask(
        {
          cidr: parsedTarget.cidr.network,
          ports_expr: trimmedExpr || undefined,
          include_common_risk_ports: includeCommon,
          timeout_ms: Number.isFinite(parsedTimeoutNum) ? parsedTimeoutNum : undefined,
          concurrency: Number.isFinite(parsedConcNum) ? parsedConcNum : undefined,
          ...enhanceBuild.fields,
        },
        ctrl.signal
      );
      if (cidrStartAbortRef.current !== ctrl || siteIdRef.current !== requestSiteId) return;
      setSelectedCidrTaskId(task.id);
      setCidrHistoryReport(null);
      setSelectedHistoryId('');
      const startedMsg = t('portscan.cidr_toast_started', { cidr: task.cidr });
      setLiveAnnouncement(startedMsg);
      pushToast(startedMsg, 'success');
      if (!isPortScanCIDRStatusActive(task.status)) {
        handleCidrTaskFinished(task);
      }
    } catch (err) {
      if (err instanceof DOMException && err.name === 'AbortError') return;
      setCidrActionErrorRaw(err);
    } finally {
      if (cidrStartAbortRef.current === ctrl) {
        cidrStartAbortRef.current = null;
        setCidrStarting(false);
      }
    }
  }, [
    cidrStarting,
    enhanceBuild,
    handleCidrTaskFinished,
    includeCommon,
    offlineCachedMode,
    parsedConcNum,
    parsedTarget,
    parsedTimeoutNum,
    persistFormPreferences,
    portsExpr,
    scanBlockReason,
    scanning,
    site.id,
    startCidrTask,
    t,
    targetIp,
  ]);

  const handleSubmitTarget = useCallback(
    async (e?: React.FormEvent) => {
      e?.preventDefault();
      if (scanning || cidrStarting || offlineCachedMode) return;
      setTargetTouched(true);
      setPortsTouched(true);
      if (scanBlockReason || !parsedTarget.ok) return;
      if (parsedTarget.kind === 'cidr') {
        await handleStartCIDR();
        return;
      }
      await handleScan();
    },
    [
      cidrStarting,
      handleScan,
      handleStartCIDR,
      offlineCachedMode,
      parsedTarget,
      scanBlockReason,
      scanning,
    ]
  );

  const handleCancelCidrTask = useCallback(
    async (taskId: string) => {
      if (offlineCachedMode || cidrCancellingTaskId) return;
      setCidrCancellingTaskId(taskId);
      setCidrActionErrorRaw(null);
      try {
        await cancelCidrTask(taskId);
      } catch (err) {
        if (!(err instanceof DOMException && err.name === 'AbortError')) {
          setCidrActionErrorRaw(err);
        }
      } finally {
        setCidrCancellingTaskId((prev) => (prev === taskId ? null : prev));
      }
    },
    [cancelCidrTask, cidrCancellingTaskId, offlineCachedMode]
  );

  const handleSelectCidrTask = useCallback((taskId: string) => {
    setSelectedCidrTaskId(taskId);
    setCidrHistoryReport(null);
    setSelectedHistoryId('');
    setCidrActionErrorRaw(null);
  }, []);

  const handleClearCidrHistoryReport = useCallback(() => {
    setCidrHistoryReport(null);
    setSelectedHistoryId('');
  }, []);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (!isActiveRef.current) return;
      if (optionsOpen || catalogDialogOpen || historyDialogOpen) return;
      if (event.key === 'Escape' && scanning) {
        event.preventDefault();
        handleCancel();
        return;
      }
      if ((event.metaKey || event.ctrlKey) && event.key === 'Enter') {
        if (cidrStarting || scanning || offlineCachedMode) return;
        event.preventDefault();
        void handleSubmitTarget();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [
    catalogDialogOpen,
    cidrStarting,
    handleCancel,
    handleSubmitTarget,
    historyDialogOpen,
    isActiveRef,
    offlineCachedMode,
    optionsOpen,
    scanning,
  ]);

  const handleCopyOpen = useCallback(async () => {
    if (!result || result.open_ports.length === 0) return;
    const ok = await copyText(result.open_ports.join(','));
    if (!ok) {
      pushToast(t('portscan.toast_copy_failed'), 'error');
      return;
    }
    pushToast(t('portscan.toast_copied', { count: result.open_ports.length }), 'success');
  }, [result, t]);

  if (site.archived_at && !offlineCachedMode) {
    return (
      <EmptyState
        size="page"
        picture={<DiagnosticsWireframe accent={false} locked />}
        title={t('empty.locked_archived', { tool: t('nav.portscan') })}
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
        data-testid="portscan-cached-empty"
        icon={{ name: 'offline', tone: 'accent' }}
        title={t('portscan.cached_empty_title')}
        description={t('portscan.cached_empty_desc')}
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
  const showModeControl =
    cidrTasks.length > 0 || Boolean(cidrHistoryReport) || activeView === 'cidr';
  const inputsDisabled = scanning || offlineCachedMode || cidrStarting;
  const submitDisabled = inputsDisabled || Boolean(scanBlockReason);
  const effectiveCidrTaskId = cidrTasks.some((item) => item.id === selectedCidrTaskId)
    ? selectedCidrTaskId
    : (cidrTasks[0]?.id ?? '');
  const startBusy = scanning || cidrStarting;
  const startLabel = startBusy ? t('portscan.scanning') : t('portscan.run_scan');
  const selectedCategoryPreset =
    activePresetId && activePresetId !== '__all__' && activePresetId !== '__critical__'
      ? (presetById.get(activePresetId) ?? null)
      : null;
  const scanElapsedSec = (scanElapsedMs / 1000).toFixed(1);
  const shortcutLabel =
    typeof navigator !== 'undefined' && /Mac/i.test(navigator.platform) ? '⌘↵' : 'Ctrl+↵';

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-3 overflow-hidden" data-testid="portscan-view">
      <div className="sr-only" role="status" aria-live="polite">
        {liveAnnouncement}
      </div>

      <ToolPageHeader
        icon={Radar01Icon}
        title={t('portscan.title')}
        subtitle={
          activeHistoryEntry
            ? t('portscan.history_viewing', {
                time: formatLocalDateTime(activeHistoryEntry.created_at),
              })
            : t('portscan.subtitle')
        }
        actions={
          <>
            {showModeControl && (
              <SegmentedControl
                aria-label={t('portscan.mode_aria')}
                data-testid="portscan-mode-control"
                size="sm"
                value={activeView}
                onValueChange={(nextView) => {
                  setActiveView(nextView);
                  if (nextView === 'cidr' && activeCidrTask && !cidrHistoryReport) {
                    setSelectedCidrTaskId(activeCidrTask.id);
                  }
                }}
              >
                <SegmentedControlItem value="single" data-testid="portscan-mode-single">
                  {t('portscan.mode_single')}
                </SegmentedControlItem>
                <SegmentedControlItem value="cidr" data-testid="portscan-mode-cidr">
                  {activeCidrTask && <Spinner className="size-3" />}
                  <span>
                    {activeCidrTask
                      ? t('portscan.cidr_active_task_btn', {
                          completed: activeCidrTask.completed_hosts,
                          total: activeCidrTask.host_count,
                        })
                      : t('portscan.mode_cidr')}
                  </span>
                </SegmentedControlItem>
              </SegmentedControl>
            )}
            <TooltipLabel content={t('portscan.history_report_btn')}>
              <Button
                type="button"
                variant="outline"
                size="icon-sm"
                aria-label={t('portscan.history_report_btn')}
                onClick={() => setHistoryDialogOpen(true)}
                data-testid="portscan-history-report-btn"
              >
                <HugeiconsIcon icon={FileSearchIcon} strokeWidth={2} />
              </Button>
            </TooltipLabel>
            {history.length > 0 && (
              <div className="flex items-center gap-2" data-testid="portscan-history-bar">
                <NativeSelect
                  size="sm"
                  className="max-w-[260px]"
                  aria-label={t('portscan.history_title')}
                  data-testid="portscan-history-select"
                  value={selectedHistoryId}
                  onChange={(e) => {
                    const found = history.find((item) => item.id === e.target.value);
                    if (found) applyHistoryEntry(found, { applyFormParams: false, persist: false });
                  }}
                >
                  {history.map((item) => (
                    <NativeSelectOption key={item.id} value={item.id}>
                      {formatHistoryOptionLabel(item, t)}
                    </NativeSelectOption>
                  ))}
                </NativeSelect>
              </div>
            )}
            {activeView === 'single' && result && result.open_ports.length > 0 && (
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => void handleCopyOpen()}
                data-testid="portscan-copy-open-btn"
              >
                <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
                <span>{t('portscan.copy_open')}</span>
              </Button>
            )}
          </>
        }
      />

      <form
        onSubmit={(ev) => void handleSubmitTarget(ev)}
        className="@container flex shrink-0 flex-col gap-2 rounded-2xl border border-border bg-card p-3"
        data-testid="portscan-form"
      >
        <div className="grid grid-cols-1 items-start gap-3 @2xl:grid-cols-[minmax(0,1fr)_minmax(0,1.25fr)_auto]">
          <div className="flex min-w-0 flex-col gap-2">
            <Field>
              <div className="flex h-5 items-center justify-between gap-2">
                <FieldLabel htmlFor="portscan-ip" className="shrink-0 leading-none">
                  {t('portscan.target_ip')}
                </FieldLabel>
                {parsedTarget.kind === 'cidr' && parsedTarget.ok && (
                  <TooltipLabel
                    content={`${t('portscan.cidr_preview_summary', {
                      network: parsedTarget.cidr.network,
                      count: parsedTarget.cidr.hostCount,
                    })} · ${t('portscan.cidr_preview_range', {
                      first: parsedTarget.cidr.hosts[0] ?? '',
                      last: parsedTarget.cidr.hosts[parsedTarget.cidr.hosts.length - 1] ?? '',
                    })}`}
                  >
                    <span
                      className="min-w-0 truncate font-mono text-2xs leading-none tabular-nums text-muted-foreground"
                      data-testid="portscan-cidr-preview"
                    >
                      {t('portscan.cidr_inline_summary', {
                        network: parsedTarget.cidr.network,
                        count: parsedTarget.cidr.hostCount,
                      })}
                    </span>
                  </TooltipLabel>
                )}
              </div>
              <Input
                id="portscan-ip"
                size="sm"
                value={targetIp}
                onChange={(e) => {
                  setTargetIp(e.target.value);
                  setTargetTouched(true);
                  queuePreferencesPatch({ target_ip: e.target.value });
                }}
                onBlur={() => {
                  setTargetTouched(true);
                  flushPendingPreferences();
                }}
                placeholder={t('portscan.target_ip_placeholder')}
                disabled={inputsDisabled}
                aria-invalid={Boolean(targetErrorMessage) || undefined}
                className="font-mono text-xs"
                data-testid="portscan-ip-input"
              />
              {targetErrorMessage && <FieldError>{targetErrorMessage}</FieldError>}
            </Field>
            <div
              className="flex min-h-6 flex-wrap items-center gap-2"
              data-testid="portscan-quick-targets"
            >
              <span className="text-2xs leading-none text-muted-foreground">
                {t('portscan.quick_targets')}:
              </span>
              {quickTargets.map((ip) => {
                const isSelected = targetIp.trim() === ip;
                return (
                  <Button
                    key={ip}
                    type="button"
                    size="xs"
                    variant={isSelected ? 'secondary' : 'outline'}
                    aria-pressed={isSelected}
                    disabled={inputsDisabled}
                    onClick={() => {
                      setTargetIp(ip);
                      setTargetTouched(true);
                      queuePreferencesPatch({ target_ip: ip }, true);
                    }}
                    className={cn(
                      'h-6 px-2 font-mono text-2xs',
                      isSelected &&
                        'border-primary/40 bg-primary/10 text-primary hover:bg-primary/15'
                    )}
                  >
                    {ip}
                  </Button>
                );
              })}
            </div>
          </div>

          <div className="flex min-w-0 flex-col gap-2">
            <Field>
              <div className="flex h-5 items-center justify-between gap-2">
                <FieldLabel htmlFor="portscan-ports" className="min-w-0 truncate leading-none">
                  {t('portscan.custom_ports')}
                </FieldLabel>
                <span
                  className={cn(
                    'shrink-0 font-mono text-2xs leading-none tabular-nums',
                    effectiveSelection.exceedsLimit || effectiveSelection.count === 0
                      ? 'text-destructive'
                      : 'text-muted-foreground'
                  )}
                  data-testid="portscan-effective-count"
                >
                  {t('portscan.effective_ports', {
                    count: Math.min(effectiveSelection.count, MAX_PRESET_PORTS),
                  })}
                </span>
              </div>
              <Input
                id="portscan-ports"
                size="sm"
                value={portsExpr}
                onChange={(e) => {
                  setPortsExpr(e.target.value);
                  setPortsTouched(true);
                  queuePreferencesPatch({ ports_expr: e.target.value });
                }}
                onBlur={() => {
                  setPortsTouched(true);
                  flushPendingPreferences();
                }}
                placeholder={t('portscan.custom_ports_placeholder')}
                disabled={inputsDisabled}
                aria-invalid={Boolean(portsErrorMessage) || undefined}
                className="font-mono text-xs"
                data-testid="portscan-ports-input"
              />
              {portsErrorMessage && <FieldError>{portsErrorMessage}</FieldError>}
            </Field>

            <div
              className="flex min-h-6 flex-wrap items-center justify-between gap-2"
              data-testid="portscan-common-row"
            >
              <label className="flex h-6 cursor-pointer items-center gap-2 text-xs leading-none text-foreground">
                <Checkbox
                  checked={includeCommon}
                  onCheckedChange={(checked) => {
                    setIncludeCommon(checked);
                    setPortsTouched(true);
                    queuePreferencesPatch({ include_common: checked }, true);
                  }}
                  disabled={inputsDisabled}
                  data-testid="portscan-include-common"
                />
                <span>{t('portscan.include_common', { count: catalog.length || 38 })}</span>
              </label>

              {catalog.length > 0 && (
                <Button
                  type="button"
                  variant="ghost"
                  size="xs"
                  className="h-6 px-2 text-2xs text-muted-foreground hover:text-foreground"
                  onClick={() => setCatalogDialogOpen(true)}
                  data-testid="portscan-catalog-btn"
                >
                  <HugeiconsIcon icon={InformationCircleIcon} strokeWidth={2} />
                  <span>{t('portscan.catalog_preview_btn')}</span>
                </Button>
              )}
            </div>
          </div>

          <div className="flex shrink-0 flex-col gap-1">
            <div className="hidden h-5 @2xl:block" aria-hidden="true" />
            <div className="flex h-7 items-center justify-end gap-2">
              <TooltipLabel content={t('portscan.advanced_title')}>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={inputsDisabled}
                  onClick={() => setOptionsOpen(true)}
                  data-testid="portscan-options-btn"
                  className="gap-2 px-2 font-mono text-2xs tabular-nums"
                >
                  <HugeiconsIcon icon={SlidersHorizontalIcon} strokeWidth={2} />
                  <span>
                    {t('portscan.advanced_summary', {
                      timeout: displayTimeout,
                      concurrency: displayConc,
                    })}
                  </span>
                </Button>
              </TooltipLabel>

              {scanning ? (
                <TooltipLabel content={t('portscan.cancel_shortcut_hint')}>
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={handleCancel}
                    data-testid="portscan-cancel-btn"
                  >
                    <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} />
                    <span>{t('portscan.cancel')}</span>
                  </Button>
                </TooltipLabel>
              ) : (
                <DisabledTooltipWrapper reason={scanBlockReason}>
                  <TooltipLabel
                    disabled={submitDisabled}
                    content={t('portscan.shortcut_hint', { shortcut: shortcutLabel })}
                  >
                    <Button
                      type="submit"
                      size="sm"
                      disabled={submitDisabled}
                      data-testid="portscan-start-btn"
                    >
                      {startBusy && showScanSpinner ? (
                        <Spinner className="size-4" />
                      ) : (
                        <HugeiconsIcon icon={PlayIcon} strokeWidth={2} />
                      )}
                      <span>{startLabel}</span>
                    </Button>
                  </TooltipLabel>
                </DisabledTooltipWrapper>
              )}
            </div>
          </div>
        </div>

        {!offlineCachedMode && (
          <div
            className="flex min-h-6 flex-wrap items-center gap-1 border-t border-border/50 pt-2"
            data-testid="portscan-presets-bar"
          >
            {catalogLoading ? (
              <Skeleton className="h-6 w-44 rounded-md" />
            ) : catalogError ? (
              <div className="flex items-center gap-2 text-2xs text-status-warn">
                <span>{t('portscan.catalog_load_error')}</span>
                <Button
                  type="button"
                  variant="ghost"
                  size="xs"
                  className="h-6 px-2 text-2xs"
                  onClick={() => void loadCatalog(true)}
                >
                  {t('portscan.catalog_retry')}
                </Button>
              </div>
            ) : (
              <>
                {catalog.length > 0 && (
                  <Button
                    type="button"
                    variant={activePresetId === '__all__' ? 'secondary' : 'ghost'}
                    aria-pressed={activePresetId === '__all__'}
                    size="xs"
                    disabled={inputsDisabled}
                    data-testid="portscan-preset-all"
                    onClick={() => applyPreset(null)}
                  >
                    {t('portscan.preset_all', { count: catalog.length })}
                  </Button>
                )}
                {criticalPorts.length > 0 && (
                  <TooltipLabel content={t('portscan.presets_replace_hint')}>
                    <Button
                      type="button"
                      variant={activePresetId === '__critical__' ? 'secondary' : 'ghost'}
                      aria-pressed={activePresetId === '__critical__'}
                      size="xs"
                      disabled={inputsDisabled}
                      data-testid="portscan-preset-critical"
                      onClick={() => applyPreset(criticalPorts)}
                    >
                      {t('portscan.preset_critical', { count: criticalPorts.length })}
                    </Button>
                  </TooltipLabel>
                )}
                {presets.length > 0 && (
                  <DropdownMenu>
                    <DropdownMenuTrigger
                      render={
                        <Button
                          type="button"
                          variant={selectedCategoryPreset ? 'secondary' : 'ghost'}
                          aria-pressed={Boolean(selectedCategoryPreset)}
                          size="xs"
                          disabled={inputsDisabled}
                          className="aria-expanded:border-border"
                          data-testid="portscan-presets-dropdown-btn"
                        />
                      }
                    >
                      <span className="max-w-28 truncate">
                        {selectedCategoryPreset
                          ? `${formatPresetDisplayName(selectedCategoryPreset, t)} (${selectedCategoryPreset.ports.length})`
                          : t('portscan.presets_more')}
                      </span>
                      <HugeiconsIcon icon={ArrowDown01Icon} strokeWidth={2} />
                    </DropdownMenuTrigger>
                    <DropdownMenuContent align="start" className="w-72">
                      <DropdownMenuGroup>
                        <DropdownMenuLabel className="text-2xs font-normal text-muted-foreground">
                          {t('portscan.presets_replace_hint')}
                        </DropdownMenuLabel>
                        <DropdownMenuSeparator />
                        {presets.map((preset) => {
                          const selected = activePresetId === preset.id;
                          return (
                            <DropdownMenuItem
                              key={preset.id}
                              data-testid={`portscan-preset-${preset.id}`}
                              onClick={() => applyPreset(preset.ports)}
                              className="flex flex-col items-start gap-1 py-2"
                            >
                              <div className="flex w-full items-center justify-between gap-2">
                                <span className="flex items-center gap-2 text-xs font-medium text-foreground">
                                  {selected && (
                                    <HugeiconsIcon
                                      icon={Tick02Icon}
                                      strokeWidth={2.2}
                                      className="text-primary"
                                    />
                                  )}
                                  <span>{formatPresetDisplayName(preset, t)}</span>
                                </span>
                                <span className="font-mono text-2xs tabular-nums text-muted-foreground">
                                  {preset.ports.length}
                                </span>
                              </div>
                              {preset.description && (
                                <span className="line-clamp-1 text-2xs text-muted-foreground">
                                  {preset.description}
                                </span>
                              )}
                            </DropdownMenuItem>
                          );
                        })}
                      </DropdownMenuGroup>
                      {onOpenPresetSettings && (
                        <>
                          <DropdownMenuSeparator />
                          <DropdownMenuItem
                            data-testid="portscan-preset-settings-btn"
                            onClick={onOpenPresetSettings}
                          >
                            <HugeiconsIcon icon={Settings01Icon} strokeWidth={2} />
                            <span>{t('portscan.manage_presets')}</span>
                          </DropdownMenuItem>
                        </>
                      )}
                    </DropdownMenuContent>
                  </DropdownMenu>
                )}
                {presets.length === 0 && onOpenPresetSettings && (
                  <TooltipLabel content={t('portscan.manage_presets')}>
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-xs"
                      aria-label={t('portscan.manage_presets')}
                      data-testid="portscan-preset-settings-btn"
                      onClick={onOpenPresetSettings}
                    >
                      <HugeiconsIcon icon={Settings01Icon} strokeWidth={2} />
                    </Button>
                  </TooltipLabel>
                )}
              </>
            )}
          </div>
        )}

        {exceedsBudgetWarning && (
          <div
            role="status"
            className="flex items-center gap-2 rounded-lg border border-status-warn-border bg-status-warn-subtle px-3 py-2 text-2xs text-status-warn-fg"
            data-testid="portscan-budget-warning"
          >
            <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="size-4 shrink-0" />
            <span>{t('portscan.budget_warning', { seconds: Math.ceil(worstCaseMs / 1000) })}</span>
          </div>
        )}

        {enhanceErrorMessage && (
          <Alert
            variant="destructive"
            className="rounded-lg py-2"
            data-testid="portscan-enhance-error"
          >
            <AlertDescription className="flex flex-wrap items-center justify-between gap-2 text-xs">
              <span>{enhanceErrorMessage}</span>
              {!offlineCachedMode && (
                <Button
                  type="button"
                  variant="outline"
                  size="xs"
                  disabled={inputsDisabled}
                  onClick={() => {
                    if (!enhanceBuild.ok) {
                      setOptionsOpen(true);
                      return;
                    }
                    void handleSubmitTarget();
                  }}
                  data-testid="portscan-enhance-retry-btn"
                >
                  <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} />
                  <span>{t('portscan.enhance_retry')}</span>
                </Button>
              )}
            </AlertDescription>
          </Alert>
        )}
      </form>

      {activeView === 'single' && error && (
        <div className="flex shrink-0 flex-col gap-2">
          <div className="relative">
            <ErrorFeedbackPanel error={error} compact className="rounded-lg" />
            {!offlineCachedMode && (
              <div className="mt-2 flex justify-end">
                <Button
                  type="button"
                  variant="outline"
                  size="xs"
                  disabled={submitDisabled}
                  onClick={() => void handleSubmitTarget()}
                  data-testid="portscan-retry-btn"
                >
                  <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} />
                  <span>{t('portscan.retry_scan')}</span>
                </Button>
              </div>
            )}
          </div>
        </div>
      )}

      {activeView === 'single' && (scanning || historyLoading) && !result && <PortScanSkeleton />}

      {activeView === 'single' && !scanning && !historyLoading && !result && !error && (
        <ScrollArea
          className="min-h-0 flex-1"
          viewportClassName="flex min-h-full items-center justify-center p-6"
          padContent={false}
        >
          <EmptyState
            size="page"
            picture={
              <div className="flex size-14 items-center justify-center rounded-2xl border border-primary/25 bg-primary/8 text-primary">
                <HugeiconsIcon icon={Radar01Icon} size={28} strokeWidth={1.75} />
              </div>
            }
            title={t('portscan.empty_title')}
            description={t('portscan.empty_desc')}
            actions={
              !offlineCachedMode
                ? [
                    {
                      label: t('portscan.empty_quick_start', {
                        ip: targetIp.trim() || '127.0.0.1',
                      }),
                      onClick: () => void handleSubmitTarget(),
                      variant: 'primary',
                      icon: PlayIcon,
                      disabled: submitDisabled,
                      testId: 'portscan-empty-start-btn',
                    },
                  ]
                : undefined
            }
          >
            {catalog.length > 0 && (
              <div className="flex flex-wrap items-center justify-center gap-2 pt-1 text-xs text-muted-foreground">
                <RiskLevelBadge level="critical" t={t} />
                <span className="font-mono tabular-nums">{catalogBreakdown.critical}</span>
                <RiskLevelBadge level="high" t={t} />
                <span className="font-mono tabular-nums">{catalogBreakdown.high}</span>
                <RiskLevelBadge level="medium" t={t} />
                <span className="font-mono tabular-nums">{catalogBreakdown.medium}</span>
                <span className="sr-only">
                  {t('portscan.empty_catalog_breakdown', catalogBreakdown)}
                </span>
              </div>
            )}
          </EmptyState>
        </ScrollArea>
      )}

      {activeView === 'cidr' && (
        <>
          {cidrActionError && (
            <div className="shrink-0">
              <ErrorFeedbackPanel error={cidrActionError} compact className="rounded-lg" />
            </div>
          )}
          {cidrTasksError && (
            <div className="flex shrink-0 flex-col gap-2">
              <ErrorFeedbackPanel error={cidrTasksError} compact className="rounded-lg" />
              {!offlineCachedMode && (
                <div className="flex justify-end">
                  <Button
                    type="button"
                    variant="outline"
                    size="xs"
                    onClick={() => void reloadCidrTasks()}
                    data-testid="portscan-cidr-tasks-retry-btn"
                  >
                    <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} />
                    <span>{t('common.retry')}</span>
                  </Button>
                </div>
              )}
            </div>
          )}
          <PortScanCIDRPanel
            tasks={cidrTasks}
            selectedTaskId={effectiveCidrTaskId}
            loading={cidrTasksLoading}
            cancellingTaskId={cidrCancellingTaskId}
            historyReport={cidrHistoryReport}
            onSelectTask={handleSelectCidrTask}
            onCancelTask={(taskId) => void handleCancelCidrTask(taskId)}
            onClearHistoryReport={handleClearCidrHistoryReport}
            offline={offlineCachedMode}
            t={t}
          />
        </>
      )}

      {activeView === 'single' && result && (
        <PortScanResultsPanel
          result={result}
          formTargetIp={targetIp}
          scanning={scanning}
          scanTargetIp={scanMeta?.ip ?? targetIp.trim()}
          scanPortCount={scanMeta?.count ?? effectiveSelection.count}
          scanElapsedSec={scanElapsedSec}
          staleDueToError={Boolean(error)}
          localTargetSet={localTargetSet}
          presetById={presetById}
          onCancelScan={handleCancel}
          onInspectPortInProcNet={onInspectPortInProcNet}
          onOpenPortInHttpRepeater={onOpenPortInHttpRepeater}
          t={t}
        />
      )}

      <PortScanOptionsDialog
        open={optionsOpen}
        onOpenChange={setOptionsOpen}
        timeoutMs={timeoutMs}
        concurrency={concurrency}
        defaultConcurrency={defaultConcurrency}
        enhanceInput={enhanceInput}
        disabled={inputsDisabled}
        onSave={handleSaveOptions}
        t={t}
      />

      <PortScanCatalogDialog
        open={catalogDialogOpen}
        onOpenChange={setCatalogDialogOpen}
        catalog={catalog}
        t={t}
      />

      <PortScanHistoryDialog
        open={historyDialogOpen}
        onOpenChange={setHistoryDialogOpen}
        siteId={site.id}
        onOpenEntry={(entry) => {
          applyHistoryEntry(entry, { applyFormParams: false, persist: false });
          setHistoryDialogOpen(false);
        }}
      />
    </div>
  );
};
