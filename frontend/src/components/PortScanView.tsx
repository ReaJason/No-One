import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  ArrowDown01Icon,
  Cancel01Icon,
  Copy01Icon,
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
import {
  PortScanCatalogDialog,
  PortScanOptionsDialog,
} from '@/components/portscan/PortScanDialogs';
import { PortScanResultsPanel } from '@/components/portscan/PortScanResultsPanel';
import { PortScanSkeleton, RiskLevelBadge } from '@/components/portscan/portScanUi';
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
import { Skeleton } from '@/components/ui/skeleton';
import { Spinner } from '@/components/ui/spinner';
import { pushToast } from '@/components/ui/toast';
import { ToolPageHeader } from '@/components/ui/tool-page-header';
import { DisabledTooltipWrapper, TooltipLabel } from '@/components/ui/tooltip';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { useTabActiveRef } from '@/hooks/useTabActive';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import {
  DEFAULT_SCAN_DEADLINE_MS,
  MAX_PRESET_PORTS,
  computeEffectivePortSelection,
  deriveActivePresetId,
  estimateWorstCaseScanMs,
  formatPresetDisplayName,
  parsePortsExprPreview,
  validateScanTarget,
} from '@/lib/portScanPresets';
import { hasPersistedPortScanPreferences } from '@/lib/sitePreferences';
import { formatLocalDateTime } from '@/lib/time';
import { subscribeSyncMessages } from '@/lib/windowSync';
import type {
  PortScanHistoryEntry,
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
  const time = formatLocalDateTime(entry.created_at);
  if (entry.error_message) {
    return `${time} · ${entry.target_ip} · ${t('portscan.history_error_badge')}`;
  }
  const openBadge = t('portscan.history_open_badge', { open: entry.open_count });
  const criticalCount = entry.response?.summary?.critical_count ?? 0;
  if (criticalCount > 0) {
    return `${time} · ${entry.target_ip} · ${openBadge} (${t('portscan.history_critical_badge', { count: criticalCount })})`;
  }
  return `${time} · ${entry.target_ip} · ${openBadge}`;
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

  const [scanning, setScanning] = useState(false);
  const [scanMeta, setScanMeta] = useState<{ ip: string; count: number; startedAt: number } | null>(
    null
  );
  const [scanElapsedMs, setScanElapsedMs] = useState(0);
  const showScanSpinner = useDelayedLoading(scanning);

  const [result, setResult] = useState<PortScanResponse | null>(null);
  const [errorRaw, setErrorRaw] = useState<unknown>(null);
  const [history, setHistory] = useState<PortScanHistoryEntry[]>([]);
  const [historyLoading, setHistoryLoading] = useState(true);
  const [selectedHistoryId, setSelectedHistoryId] = useState<string>('');
  const [liveAnnouncement, setLiveAnnouncement] = useState('');

  const abortRef = useRef<AbortController | null>(null);

  const error: AppError | null = useMemo(
    () => (errorRaw ? classifyError(errorRaw, locale) : null),
    [errorRaw, locale]
  );

  const applyHistoryEntry = useCallback(
    (
      entry: PortScanHistoryEntry,
      options: { applyFormParams?: boolean; persist?: boolean } = {}
    ) => {
      const { applyFormParams = true, persist = false } = options;
      setSelectedHistoryId(entry.id);
      if (applyFormParams) {
        const nextIp = entry.target_ip || '127.0.0.1';
        const nextExpr = entry.ports_expr || '';
        setTargetIp(nextIp);
        setPortsExpr(nextExpr);
        setIncludeCommon(entry.include_common);
        setTargetTouched(false);
        setPortsTouched(false);
        const patch: SitePortScanPreferences = {
          target_ip: nextIp,
          ports_expr: nextExpr,
          include_common: entry.include_common,
        };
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
      if (entry.response) {
        setResult(entry.response);
        setErrorRaw(null);
      } else {
        setResult(null);
        setErrorRaw(entry.error_message || 'port_scan_failed');
      }
    },
    [queuePreferencesPatch]
  );

  const loadHistory = useCallback(
    async (autoSelectLatest = false) => {
      try {
        const res = await api.listSitePortScanHistory(site.id);
        const list = res.entries ?? [];
        setHistory(list);
        if (autoSelectLatest && list.length > 0) {
          applyHistoryEntry(list[0], {
            applyFormParams: !hasPersistedPortScanPreferences(preferencesRef.current),
            persist: false,
          });
        }
      } catch {
        // non-blocking history fetch
      } finally {
        setHistoryLoading(false);
      }
    },
    [applyHistoryEntry, site.id]
  );

  useEffect(() => {
    setHistory([]);
    setSelectedHistoryId('');
    setResult(null);
    setErrorRaw(null);
    setHistoryLoading(true);
    void loadHistory(true);
  }, [loadHistory]);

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

  const targetError = useMemo(() => validateScanTarget(targetIp), [targetIp]);

  const targetErrorMessage = useMemo(() => {
    if (!targetTouched && targetError !== 'invalid') return null;
    if (targetError === 'empty') return t('portscan.target_required');
    if (targetError === 'invalid') return t('portscan.target_invalid');
    return null;
  }, [t, targetError, targetTouched]);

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

  const parsedTimeoutNum = Number.parseInt(timeoutMs, 10);
  const parsedConcNum = Number.parseInt(concurrency, 10);
  const displayTimeout = Number.isFinite(parsedTimeoutNum) ? parsedTimeoutNum : 800;
  const displayConc = Number.isFinite(parsedConcNum) ? parsedConcNum : Number(defaultConcurrency);

  const worstCaseMs = useMemo(
    () => estimateWorstCaseScanMs(effectiveSelection.count, displayTimeout, displayConc),
    [displayConc, displayTimeout, effectiveSelection.count]
  );
  const exceedsBudgetWarning =
    !offlineCachedMode && !scanning && worstCaseMs > DEFAULT_SCAN_DEADLINE_MS;

  const scanBlockReason = useMemo(() => {
    if (offlineCachedMode) return t('portscan.offline');
    if (targetError === 'empty') return t('portscan.target_required');
    if (targetError === 'invalid') return t('portscan.target_invalid');
    if (parsedPorts.errorKey === 'invalid_token') {
      return t('portscan.ports_invalid_token', { token: parsedPorts.invalidToken ?? '' });
    }
    if (parsedPorts.errorKey === 'too_many' || effectiveSelection.exceedsLimit) {
      return t('portscan.ports_too_many');
    }
    if (effectiveSelection.count === 0) return t('portscan.need_ports');
    return null;
  }, [
    effectiveSelection.count,
    effectiveSelection.exceedsLimit,
    offlineCachedMode,
    parsedPorts.errorKey,
    parsedPorts.invalidToken,
    t,
    targetError,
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

  const handleTimeoutChange = useCallback(
    (value: string) => {
      setTimeoutMs(value);
      const parsed = Number.parseInt(value, 10);
      if (Number.isFinite(parsed) && parsed >= 100 && parsed <= 5000) {
        queuePreferencesPatch({ timeout_ms: parsed });
      }
    },
    [queuePreferencesPatch]
  );

  const handleConcurrencyChange = useCallback(
    (value: string) => {
      setConcurrency(value);
      const parsed = Number.parseInt(value, 10);
      if (Number.isFinite(parsed) && parsed >= 1 && parsed <= 128) {
        queuePreferencesPatch({ concurrency: parsed });
      }
    },
    [queuePreferencesPatch]
  );

  const handleScan = useCallback(
    async (e?: React.FormEvent) => {
      e?.preventDefault();
      if (scanning || offlineCachedMode) return;

      setTargetTouched(true);
      setPortsTouched(true);
      if (scanBlockReason) return;

      const trimmedIp = targetIp.trim();
      const trimmedExpr = portsExpr.trim();
      const scanPrefsPatch: SitePortScanPreferences = {
        target_ip: trimmedIp,
        ports_expr: trimmedExpr,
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

      abortRef.current?.abort();
      const ctrl = new AbortController();
      abortRef.current = ctrl;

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
          },
          ctrl.signal
        );
        setResult(resp);
        void loadHistory(true);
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
    },
    [
      effectiveSelection.count,
      includeCommon,
      loadHistory,
      offlineCachedMode,
      parsedConcNum,
      parsedTimeoutNum,
      portsExpr,
      queuePreferencesPatch,
      scanBlockReason,
      scanning,
      site.id,
      t,
      targetIp,
    ]
  );

  const handleCancel = useCallback(() => {
    abortRef.current?.abort();
  }, []);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (!isActiveRef.current) return;
      if (event.key === 'Escape' && scanning) {
        event.preventDefault();
        handleCancel();
        return;
      }
      if (
        (event.metaKey || event.ctrlKey) &&
        event.key === 'Enter' &&
        !optionsOpen &&
        !catalogDialogOpen
      ) {
        if (scanning || offlineCachedMode) return;
        event.preventDefault();
        void handleScan();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [
    catalogDialogOpen,
    handleCancel,
    handleScan,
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
  const inputsDisabled = scanning || offlineCachedMode;
  const submitDisabled = inputsDisabled || Boolean(scanBlockReason);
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
                    if (found) applyHistoryEntry(found, { applyFormParams: true, persist: true });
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
            {result && result.open_ports.length > 0 && (
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => void handleCopyOpen()}
                data-testid="portscan-copy-open-btn"
              >
                <HugeiconsIcon icon={Copy01Icon} size={14} strokeWidth={2} />
                <span>{t('portscan.copy_open')}</span>
              </Button>
            )}
          </>
        }
      />

      <form
        onSubmit={(ev) => void handleScan(ev)}
        className="@container flex shrink-0 flex-col gap-2 rounded-lg border border-border bg-card p-3"
        data-testid="portscan-form"
      >
        <div className="grid grid-cols-1 items-start gap-3 @2xl:grid-cols-[minmax(0,1fr)_minmax(0,1.25fr)_auto]">
          <div className="flex min-w-0 flex-col gap-2">
            <Field>
              <FieldLabel htmlFor="portscan-ip">{t('portscan.target_ip')}</FieldLabel>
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
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-[11px] text-muted-foreground">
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
                      'h-6 px-2 font-mono text-[11px]',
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
              <div className="flex items-center justify-between gap-2">
                <FieldLabel htmlFor="portscan-ports">{t('portscan.custom_ports')}</FieldLabel>
                <span
                  className={cn(
                    'shrink-0 font-mono text-[11px] leading-snug tabular-nums',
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

            <div className="flex flex-wrap items-center justify-between gap-2">
              <label className="flex cursor-pointer items-center gap-2 text-xs text-foreground">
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
                  className="h-6 px-2 text-[11px] text-muted-foreground hover:text-foreground"
                  onClick={() => setCatalogDialogOpen(true)}
                  data-testid="portscan-catalog-btn"
                >
                  <HugeiconsIcon icon={InformationCircleIcon} size={12} strokeWidth={2} />
                  <span>{t('portscan.catalog_preview_btn')}</span>
                </Button>
              )}
            </div>
          </div>

          <div className="flex shrink-0 flex-col gap-1">
            <FieldLabel className="hidden select-none @2xl:invisible @2xl:flex" aria-hidden="true">
              {'\u00A0'}
            </FieldLabel>
            <div className="flex items-center justify-end gap-2">
              <TooltipLabel content={t('portscan.advanced_title')}>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={inputsDisabled}
                  onClick={() => setOptionsOpen(true)}
                  data-testid="portscan-options-btn"
                  className="gap-2 px-2 font-mono text-[11px] tabular-nums"
                >
                  <HugeiconsIcon icon={SlidersHorizontalIcon} size={13} strokeWidth={2} />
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
                    <HugeiconsIcon icon={Cancel01Icon} size={14} strokeWidth={2} />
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
                      {showScanSpinner ? (
                        <Spinner className="size-3.5" />
                      ) : (
                        <HugeiconsIcon icon={PlayIcon} size={14} strokeWidth={2} />
                      )}
                      <span>{scanning ? t('portscan.scanning') : t('portscan.run_scan')}</span>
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
              <div className="flex items-center gap-2 text-[11px] text-status-warn">
                <span>{t('portscan.catalog_load_error')}</span>
                <Button
                  type="button"
                  variant="ghost"
                  size="xs"
                  className="h-6 px-2 text-[11px]"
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
                    disabled={scanning}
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
                      disabled={scanning}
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
                          disabled={scanning}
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
                      <HugeiconsIcon icon={ArrowDown01Icon} size={12} strokeWidth={2} />
                    </DropdownMenuTrigger>
                    <DropdownMenuContent align="start" className="w-72">
                      <DropdownMenuGroup>
                        <DropdownMenuLabel className="text-[11px] font-normal text-muted-foreground">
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
                                      size={12}
                                      strokeWidth={2.2}
                                      className="text-primary"
                                    />
                                  )}
                                  <span>{formatPresetDisplayName(preset, t)}</span>
                                </span>
                                <span className="font-mono text-[11px] tabular-nums text-muted-foreground">
                                  {preset.ports.length}
                                </span>
                              </div>
                              {preset.description && (
                                <span className="line-clamp-1 text-[11px] text-muted-foreground">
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
                            <HugeiconsIcon icon={Settings01Icon} size={13} strokeWidth={2} />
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
                      <HugeiconsIcon icon={Settings01Icon} size={13} strokeWidth={2} />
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
            className="flex items-center gap-2 rounded-lg border border-status-warn/35 bg-status-warn/8 px-3 py-2 text-[11px] text-status-warn"
            data-testid="portscan-budget-warning"
          >
            <HugeiconsIcon icon={Alert02Icon} size={13} strokeWidth={2} className="shrink-0" />
            <span>{t('portscan.budget_warning', { seconds: Math.ceil(worstCaseMs / 1000) })}</span>
          </div>
        )}
      </form>

      {error && (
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
                  onClick={() => void handleScan()}
                  data-testid="portscan-retry-btn"
                >
                  <HugeiconsIcon icon={RefreshIcon} size={12} strokeWidth={2} />
                  <span>{t('portscan.retry_scan')}</span>
                </Button>
              </div>
            )}
          </div>
        </div>
      )}

      {(scanning || historyLoading) && !result && <PortScanSkeleton />}

      {!scanning && !historyLoading && !result && !error && (
        <div className="flex min-h-0 flex-1 items-center justify-center overflow-auto p-6">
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
                      onClick: () => void handleScan(),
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
        </div>
      )}

      {result && (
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
        onOpenChange={(nextOpen) => {
          setOptionsOpen(nextOpen);
          if (!nextOpen) {
            flushPendingPreferences();
          }
        }}
        timeoutMs={timeoutMs}
        concurrency={concurrency}
        defaultConcurrency={defaultConcurrency}
        disabled={inputsDisabled}
        onTimeoutChange={handleTimeoutChange}
        onConcurrencyChange={handleConcurrencyChange}
        t={t}
      />

      <PortScanCatalogDialog
        open={catalogDialogOpen}
        onOpenChange={setCatalogDialogOpen}
        catalog={catalog}
        t={t}
      />
    </div>
  );
};
