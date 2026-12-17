import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  Cancel01Icon,
  Copy01Icon,
  Delete02Icon,
  PlayIcon,
  Radar01Icon,
  RefreshIcon,
  Settings01Icon,
  ShieldCheckIcon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, classifyError, formatErrorHint, type AppError } from '@/api';
import { ErrorFeedbackPanel } from '@/components/ErrorFeedbackPanel';
import { EmptyState, type EmptyAction, type EmptyStateProps } from '@/components/empty/EmptyState';
import { DiagnosticsWireframe } from '@/components/empty/EmptyWireframes';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Field, FieldLabel } from '@/components/ui/field';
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
import { ZhHeadingText } from '@/components/ui/zh-heading-text';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { copyText } from '@/lib/clipboard';
import { useI18n, type I18nKey } from '@/lib/i18n';
import { formatPresetDisplayName } from '@/lib/portScanPresets';
import { formatLocalDateTime } from '@/lib/time';
import { subscribeSyncMessages } from '@/lib/windowSync';
import type {
  PortScanHistoryEntry,
  PortScanResponse,
  RiskPortLevel,
  RiskPortPreset,
  RiskPortSpec,
  Site,
} from '@/types';

interface Props {
  site: Site;
  offlineCachedMode?: boolean;
  suggestedTargets?: string[];
  onOpenSettings?: () => void;
  onOpenPresetSettings?: () => void;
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

const RISK_LABEL_KEY: Record<RiskPortLevel, I18nKey> = {
  critical: 'portscan.risk_critical',
  high: 'portscan.risk_high',
  medium: 'portscan.risk_medium',
  info: 'portscan.risk_info',
};

const CATEGORY_LABEL_KEY: Record<string, I18nKey> = {
  remote_access: 'portscan.cat_remote_access',
  file_sharing: 'portscan.cat_file_sharing',
  database: 'portscan.cat_database',
  middleware: 'portscan.cat_middleware',
  container: 'portscan.cat_container',
  directory: 'portscan.cat_directory',
  web: 'portscan.cat_web',
  custom: 'portscan.cat_custom',
};

function riskBadgeClass(level: RiskPortLevel): string {
  switch (level) {
    case 'critical':
      return 'border-destructive/30 bg-destructive/15 text-destructive';
    case 'high':
      return 'border-status-warn/30 bg-status-warn/15 text-status-warn';
    case 'medium':
      return 'border-primary/30 bg-primary/15 text-primary';
    default:
      return 'border-border bg-muted/60 text-muted-foreground';
  }
}

export const PortScanView: React.FC<Props> = ({
  site,
  offlineCachedMode = false,
  suggestedTargets = [],
  onOpenSettings,
  onOpenPresetSettings,
  onBackToDiagnostics,
  onReconnect,
  reconnecting = false,
}) => {
  const { t, locale } = useI18n();
  const [catalog, setCatalog] = useState<RiskPortSpec[]>([]);
  const [presets, setPresets] = useState<RiskPortPreset[]>([]);
  const [activePresetId, setActivePresetId] = useState<string>('__all__');
  const [catalogLoading, setCatalogLoading] = useState(true);
  const [targetIp, setTargetIp] = useState('127.0.0.1');
  const [includeCommon, setIncludeCommon] = useState(true);
  const [portsExpr, setPortsExpr] = useState('');
  const [timeoutMs, setTimeoutMs] = useState('800');
  const [concurrency, setConcurrency] = useState(site.runtime === 'asp' ? '16' : '64');
  const [scanning, setScanning] = useState(false);
  const showScanSpinner = useDelayedLoading(scanning);
  const [result, setResult] = useState<PortScanResponse | null>(null);
  const [errorRaw, setErrorRaw] = useState<unknown>(null);
  const [history, setHistory] = useState<PortScanHistoryEntry[]>([]);
  const [historyLoading, setHistoryLoading] = useState(true);
  const [selectedHistoryId, setSelectedHistoryId] = useState<string>('');
  const abortRef = useRef<AbortController | null>(null);

  const error: AppError | null = useMemo(
    () => (errorRaw ? classifyError(errorRaw, locale) : null),
    [errorRaw, locale]
  );

  const applyHistoryEntry = useCallback((entry: PortScanHistoryEntry) => {
    setSelectedHistoryId(entry.id);
    setTargetIp(entry.target_ip || '127.0.0.1');
    setPortsExpr(entry.ports_expr || '');
    setIncludeCommon(entry.include_common);
    if (entry.timeout_ms) setTimeoutMs(String(entry.timeout_ms));
    if (entry.concurrency) setConcurrency(String(entry.concurrency));
    if (entry.response) {
      setResult(entry.response);
      setErrorRaw(null);
    } else {
      setResult(null);
      setErrorRaw(entry.error_message || 'port_scan_failed');
    }
  }, []);

  const loadHistory = useCallback(
    async (autoSelectLatest = false) => {
      try {
        const res = await api.listSitePortScanHistory(site.id);
        const list = res.entries ?? [];
        setHistory(list);
        if (autoSelectLatest && list.length > 0) {
          applyHistoryEntry(list[0]);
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
    try {
      const res = await api.getPortScanCatalog();
      setCatalog(res.ports ?? []);
      setPresets(res.presets ?? []);
      if (res.default_ip) setTargetIp((prev) => prev || res.default_ip);
    } catch {
      // Catalog is optional metadata; scan endpoint still works with backend defaults.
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

  const quickTargets = useMemo(() => {
    const out: string[] = ['127.0.0.1'];
    const seen = new Set<string>(out);
    for (const raw of suggestedTargets) {
      const ip = raw.trim();
      if (!ip || seen.has(ip)) continue;
      seen.add(ip);
      out.push(ip);
    }
    return out.slice(0, 6);
  }, [suggestedTargets]);

  const criticalPorts = useMemo(
    () => catalog.filter((p) => p.risk_level === 'critical').map((p) => p.port),
    [catalog]
  );

  const presetById = useMemo(() => {
    const map = new Map<string, RiskPortPreset>();
    for (const p of presets) map.set(p.id, p);
    return map;
  }, [presets]);

  const applyPreset = useCallback((id: string, ports: number[] | null) => {
    setActivePresetId(id);
    if (ports === null) {
      setIncludeCommon(true);
      setPortsExpr('');
      return;
    }
    setIncludeCommon(false);
    setPortsExpr(ports.join(', '));
  }, []);

  const handleScan = useCallback(
    async (e?: React.FormEvent) => {
      e?.preventDefault();
      if (scanning || offlineCachedMode) return;
      const trimmedExpr = portsExpr.trim();
      if (!includeCommon && !trimmedExpr) {
        pushToast(t('portscan.need_ports'), 'error');
        return;
      }

      abortRef.current?.abort();
      const ctrl = new AbortController();
      abortRef.current = ctrl;

      setScanning(true);
      setErrorRaw(null);

      const parsedTimeout = Number.parseInt(timeoutMs, 10);
      const parsedConc = Number.parseInt(concurrency, 10);

      try {
        const resp = await api.scanSitePorts(
          site.id,
          {
            ip: targetIp.trim() || '127.0.0.1',
            ports_expr: trimmedExpr || undefined,
            include_common_risk_ports: includeCommon,
            timeout_ms: Number.isFinite(parsedTimeout) ? parsedTimeout : undefined,
            concurrency: Number.isFinite(parsedConc) ? parsedConc : undefined,
          },
          ctrl.signal
        );
        setResult(resp);
        void loadHistory(true);
        pushToast(
          t('portscan.toast_done', {
            ip: resp.ip,
            open: resp.summary.open_count,
            checked: resp.summary.checked_count,
            ms: resp.duration_ms,
          }),
          'success'
        );
      } catch (err) {
        if (err instanceof DOMException && err.name === 'AbortError') {
          pushToast(t('portscan.toast_canceled'), 'info');
          return;
        }
        setErrorRaw(err);
        void loadHistory(false);
      } finally {
        if (abortRef.current === ctrl) {
          abortRef.current = null;
        }
        setScanning(false);
      }
    },
    [
      concurrency,
      includeCommon,
      loadHistory,
      offlineCachedMode,
      portsExpr,
      scanning,
      site.id,
      t,
      targetIp,
      timeoutMs,
    ]
  );

  const handleDeleteHistoryEntry = useCallback(
    async (entryId: string) => {
      if (offlineCachedMode || !entryId) return;
      try {
        await api.deleteSitePortScanHistory(site.id, entryId);
        const next = history.filter((item) => item.id !== entryId);
        setHistory(next);
        if (selectedHistoryId === entryId) {
          if (next.length > 0) {
            applyHistoryEntry(next[0]);
          } else {
            setSelectedHistoryId('');
            setResult(null);
            setErrorRaw(null);
          }
        }
      } catch (err) {
        pushToast(formatErrorHint(err), 'error');
      }
    },
    [applyHistoryEntry, history, offlineCachedMode, selectedHistoryId, site.id]
  );

  const handleClearHistory = useCallback(async () => {
    if (offlineCachedMode || history.length === 0) return;
    try {
      await api.clearSitePortScanHistory(site.id);
      setHistory([]);
      setSelectedHistoryId('');
      setResult(null);
      setErrorRaw(null);
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    }
  }, [history.length, offlineCachedMode, site.id]);

  const handleCancel = useCallback(() => {
    abortRef.current?.abort();
  }, []);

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

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-hidden" data-testid="portscan-view">
      <div className="flex shrink-0 flex-wrap items-start justify-between gap-3">
        <div>
          <h2 className="flex items-center gap-2 text-lg font-semibold text-foreground">
            <HugeiconsIcon icon={Radar01Icon} size={18} strokeWidth={2} className="text-primary" />
            <ZhHeadingText>{t('portscan.title')}</ZhHeadingText>
          </h2>
          <p className="mt-1 text-xs text-muted-foreground">
            {activeHistoryEntry
              ? t('portscan.history_viewing', {
                  time: formatLocalDateTime(activeHistoryEntry.created_at),
                })
              : t('portscan.subtitle')}
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {history.length > 0 && (
            <div className="flex items-center gap-2" data-testid="portscan-history-bar">
              <NativeSelect
                size="sm"
                aria-label={t('portscan.history_title')}
                data-testid="portscan-history-select"
                value={selectedHistoryId}
                onChange={(e) => {
                  const found = history.find((item) => item.id === e.target.value);
                  if (found) applyHistoryEntry(found);
                }}
              >
                {history.map((item) => (
                  <NativeSelectOption key={item.id} value={item.id}>
                    {`${formatLocalDateTime(item.created_at)} · ${item.target_ip} · ${
                      item.error_message
                        ? t('portscan.history_error_badge')
                        : t('portscan.history_open_badge', { open: item.open_count })
                    }`}
                  </NativeSelectOption>
                ))}
              </NativeSelect>
              {!offlineCachedMode && selectedHistoryId && (
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-sm"
                  aria-label={t('portscan.history_delete')}
                  data-testid="portscan-history-delete-btn"
                  onClick={() => void handleDeleteHistoryEntry(selectedHistoryId)}
                >
                  <HugeiconsIcon icon={Delete02Icon} size={14} strokeWidth={2} />
                </Button>
              )}
              {!offlineCachedMode && history.length > 1 && (
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  data-testid="portscan-history-clear-btn"
                  onClick={() => void handleClearHistory()}
                >
                  {t('portscan.history_clear')}
                </Button>
              )}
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
        </div>
      </div>

      <form
        onSubmit={(ev) => void handleScan(ev)}
        className="flex shrink-0 flex-col gap-3 rounded-xl border border-border bg-card p-4"
        data-testid="portscan-form"
      >
        <div className="grid grid-cols-1 gap-3 md:grid-cols-12">
          <Field className="md:col-span-4">
            <FieldLabel htmlFor="portscan-ip">{t('portscan.target_ip')}</FieldLabel>
            <Input
              id="portscan-ip"
              value={targetIp}
              onChange={(e) => setTargetIp(e.target.value)}
              placeholder={t('portscan.target_ip_placeholder')}
              disabled={inputsDisabled}
              className="font-mono text-xs"
              data-testid="portscan-ip-input"
            />
          </Field>

          <Field className="md:col-span-4">
            <FieldLabel htmlFor="portscan-ports">{t('portscan.custom_ports')}</FieldLabel>
            <Input
              id="portscan-ports"
              value={portsExpr}
              onChange={(e) => setPortsExpr(e.target.value)}
              placeholder={t('portscan.custom_ports_placeholder')}
              disabled={inputsDisabled}
              className="font-mono text-xs"
              data-testid="portscan-ports-input"
            />
          </Field>

          <Field className="md:col-span-2">
            <FieldLabel htmlFor="portscan-timeout">{t('portscan.timeout_ms')}</FieldLabel>
            <Input
              id="portscan-timeout"
              type="number"
              min={100}
              max={5000}
              value={timeoutMs}
              onChange={(e) => setTimeoutMs(e.target.value)}
              disabled={inputsDisabled}
              className="font-mono text-xs"
            />
          </Field>

          <Field className="md:col-span-2">
            <FieldLabel htmlFor="portscan-conc">{t('portscan.concurrency')}</FieldLabel>
            <Input
              id="portscan-conc"
              type="number"
              min={1}
              max={128}
              value={concurrency}
              onChange={(e) => setConcurrency(e.target.value)}
              disabled={inputsDisabled}
              className="font-mono text-xs"
            />
          </Field>
        </div>

        <div className="flex flex-wrap items-center justify-between gap-3 border-t border-border/60 pt-3">
          <div className="flex flex-wrap items-center gap-4">
            <label className="flex cursor-pointer items-center gap-2 text-xs text-foreground">
              <Checkbox
                checked={includeCommon}
                onCheckedChange={(checked) => setIncludeCommon(checked)}
                disabled={inputsDisabled}
                data-testid="portscan-include-common"
              />
              <span>{t('portscan.include_common', { count: catalog.length || 38 })}</span>
            </label>

            <div className="flex flex-wrap items-center gap-2">
              <span className="text-[11px] text-muted-foreground">
                {t('portscan.quick_targets')}:
              </span>
              {quickTargets.map((ip) => (
                <button
                  key={ip}
                  type="button"
                  disabled={inputsDisabled}
                  onClick={() => setTargetIp(ip)}
                  className={cn(
                    'rounded-md border px-2 py-1 font-mono text-[11px] leading-none transition-colors disabled:opacity-50',
                    targetIp.trim() === ip
                      ? 'border-primary/40 bg-primary/10 text-primary'
                      : 'border-border bg-muted/40 text-muted-foreground hover:text-foreground'
                  )}
                >
                  {ip}
                </button>
              ))}
            </div>
          </div>

          <div className="flex items-center gap-2">
            {scanning && (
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
            )}
            <Button
              type="submit"
              size="sm"
              disabled={inputsDisabled}
              data-testid="portscan-start-btn"
            >
              {showScanSpinner ? (
                <Spinner className="size-3.5" />
              ) : (
                <HugeiconsIcon icon={PlayIcon} size={14} strokeWidth={2} />
              )}
              <span>{scanning ? t('portscan.scanning') : t('portscan.run_scan')}</span>
            </Button>
          </div>
        </div>

        {!offlineCachedMode && !catalogLoading && (catalog.length > 0 || presets.length > 0) && (
          <ScrollArea
            className="max-h-20"
            viewportClassName="flex flex-wrap items-center gap-2 pr-4"
            viewportProps={{ 'data-testid': 'portscan-presets-bar' }}
          >
            {catalog.length > 0 && (
              <Button
                type="button"
                variant={includeCommon && !portsExpr.trim() ? 'secondary' : 'ghost'}
                size="xs"
                disabled={scanning}
                data-testid="portscan-preset-all"
                onClick={() => applyPreset('__all__', null)}
              >
                {t('portscan.preset_all', { count: catalog.length })}
              </Button>
            )}
            {criticalPorts.length > 0 && (
              <Button
                type="button"
                variant={
                  !includeCommon && activePresetId === '__critical__' ? 'secondary' : 'ghost'
                }
                size="xs"
                disabled={scanning}
                data-testid="portscan-preset-critical"
                onClick={() => applyPreset('__critical__', criticalPorts)}
              >
                {t('portscan.preset_critical', { count: criticalPorts.length })}
              </Button>
            )}
            {presets.map((preset) => (
              <Button
                key={preset.id}
                type="button"
                variant={!includeCommon && activePresetId === preset.id ? 'secondary' : 'ghost'}
                size="xs"
                disabled={scanning}
                data-testid={`portscan-preset-${preset.id}`}
                onClick={() => applyPreset(preset.id, preset.ports)}
              >
                {`${formatPresetDisplayName(preset, t)} (${preset.ports.length})`}
              </Button>
            ))}
            {onOpenPresetSettings && (
              <Button
                type="button"
                variant="ghost"
                size="xs"
                className="ml-auto text-muted-foreground hover:text-foreground"
                data-testid="portscan-preset-settings-btn"
                onClick={onOpenPresetSettings}
              >
                <HugeiconsIcon icon={Settings01Icon} size={13} strokeWidth={2} />
                <span>{t('portscan.manage_presets')}</span>
              </Button>
            )}
          </ScrollArea>
        )}
      </form>

      {error && (
        <div className="shrink-0">
          <ErrorFeedbackPanel error={error} />
        </div>
      )}

      {scanning && !result && (
        <div className="flex min-h-0 flex-1 flex-col gap-3 overflow-hidden rounded-xl border border-border bg-card p-4">
          <div className="grid shrink-0 grid-cols-2 gap-3 sm:grid-cols-4">
            <Skeleton className="h-14 w-full rounded-lg" />
            <Skeleton className="h-14 w-full rounded-lg" />
            <Skeleton className="h-14 w-full rounded-lg" />
            <Skeleton className="h-14 w-full rounded-lg" />
          </div>
          <Skeleton className="min-h-0 w-full flex-1 rounded-lg" />
        </div>
      )}

      {!scanning && !result && !error && (
        <ScrollArea orientation="both" className="min-h-0 flex-1" padContent={false}>
          <EmptyState
            size="card"
            picture={<DiagnosticsWireframe accent locked={false} />}
            title={t('portscan.empty_title')}
            description={t('portscan.empty_desc')}
          />
        </ScrollArea>
      )}

      {result && (
        <div
          className="flex min-h-0 flex-1 flex-col gap-4 overflow-hidden"
          data-testid="portscan-results"
        >
          <div className="grid shrink-0 grid-cols-2 gap-3 sm:grid-cols-4 lg:grid-cols-7">
            <div className="rounded-lg border border-border bg-card p-3">
              <div className="text-[11px] text-muted-foreground">{t('portscan.summary_open')}</div>
              <div
                className="mt-1 font-mono text-lg font-semibold text-foreground"
                data-testid="portscan-open-count"
              >
                {result.summary.open_count}
              </div>
            </div>
            <div className="rounded-lg border border-destructive/25 bg-destructive/5 p-3">
              <div className="text-[11px] text-destructive">{t('portscan.summary_critical')}</div>
              <div className="mt-1 font-mono text-lg font-semibold text-destructive">
                {result.summary.critical_count}
              </div>
            </div>
            <div className="rounded-lg border border-status-warn/25 bg-status-warn/5 p-3">
              <div className="text-[11px] text-status-warn">{t('portscan.summary_high')}</div>
              <div className="mt-1 font-mono text-lg font-semibold text-status-warn">
                {result.summary.high_count}
              </div>
            </div>
            <div className="rounded-lg border border-primary/25 bg-primary/5 p-3">
              <div className="text-[11px] text-primary">{t('portscan.summary_medium')}</div>
              <div className="mt-1 font-mono text-lg font-semibold text-primary">
                {result.summary.medium_count}
              </div>
            </div>
            <div className="rounded-lg border border-border bg-card p-3">
              <div className="text-[11px] text-muted-foreground">
                {t('portscan.summary_checked')}
              </div>
              <div className="mt-1 font-mono text-lg font-semibold text-foreground">
                {result.summary.checked_count}/{result.summary.total_requested}
              </div>
            </div>
            <div className="rounded-lg border border-border bg-card p-3">
              <div className="text-[11px] text-muted-foreground">
                {t('portscan.summary_duration')}
              </div>
              <div className="mt-1 font-mono text-lg font-semibold text-foreground">
                {result.duration_ms} ms
              </div>
            </div>
            <div className="rounded-lg border border-border bg-card p-3">
              <div className="text-[11px] text-muted-foreground">
                {t('portscan.summary_backend')}
              </div>
              <div className="mt-1 truncate font-mono text-sm font-medium text-foreground">
                {result.backend || '-'}
              </div>
            </div>
          </div>

          {result.truncated && (
            <Alert className="shrink-0">
              <HugeiconsIcon icon={Alert02Icon} size={15} strokeWidth={2} />
              <AlertDescription>
                {t('portscan.truncated_banner', {
                  checked: result.summary.checked_count,
                  total: result.summary.total_requested,
                })}
              </AlertDescription>
            </Alert>
          )}

          {result.findings.length === 0 ? (
            <ScrollArea
              orientation="both"
              className="min-h-0 flex-1 rounded-xl border border-border bg-card"
              viewportClassName="flex flex-col items-center justify-center gap-2 py-8 text-center"
              padContent={false}
            >
              <HugeiconsIcon
                icon={ShieldCheckIcon}
                size={28}
                strokeWidth={1.8}
                className="text-status-ok"
              />
              <div className="text-sm font-medium text-foreground">
                {t('portscan.no_open_title')}
              </div>
              <div className="text-xs text-muted-foreground">
                {t('portscan.no_open_desc', {
                  ip: result.ip,
                  checked: result.summary.checked_count,
                })}
              </div>
            </ScrollArea>
          ) : (
            <div className="flex min-h-0 flex-1 flex-col overflow-hidden rounded-xl border border-border bg-card">
              <ScrollArea
                orientation="both"
                className="min-h-0 flex-1"
                viewportClassName="pr-4 pb-4"
                viewportProps={{ 'data-testid': 'portscan-results-scroll' }}
              >
                <Table containerClassName="overflow-visible">
                  <TableHeader className="sticky top-0 z-10 bg-card">
                    <TableRow>
                      <TableHead className="w-24">{t('portscan.col_port')}</TableHead>
                      <TableHead>{t('portscan.col_service')}</TableHead>
                      <TableHead>{t('portscan.col_category')}</TableHead>
                      <TableHead className="w-28">{t('portscan.col_risk')}</TableHead>
                      <TableHead className="w-32">{t('portscan.col_source')}</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {result.findings.map((finding) => (
                      <TableRow key={finding.port} data-testid={`portscan-finding-${finding.port}`}>
                        <TableCell className="font-mono font-semibold text-foreground">
                          {finding.port}
                        </TableCell>
                        <TableCell className="font-medium text-foreground">
                          {finding.service}
                        </TableCell>
                        <TableCell className="text-xs text-muted-foreground">
                          {CATEGORY_LABEL_KEY[finding.category]
                            ? t(CATEGORY_LABEL_KEY[finding.category])
                            : presetById.has(finding.category)
                              ? formatPresetDisplayName(presetById.get(finding.category)!, t)
                              : t('portscan.cat_custom')}
                        </TableCell>
                        <TableCell>
                          <Badge
                            variant="outline"
                            className={cn('text-[11px]', riskBadgeClass(finding.risk_level))}
                          >
                            {t(RISK_LABEL_KEY[finding.risk_level])}
                          </Badge>
                        </TableCell>
                        <TableCell className="text-xs text-muted-foreground">
                          {finding.common_risk
                            ? t('portscan.source_common')
                            : t('portscan.source_custom')}
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </ScrollArea>
            </div>
          )}
        </div>
      )}
    </div>
  );
};
