import React, { useCallback, useEffect, useMemo, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Add01Icon,
  Alert02Icon,
  AlertCircleIcon,
  Delete02Icon,
  PlayIcon,
  PuzzleIcon,
  RefreshIcon,
  Upload01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, classifyError, formatErrorHint, type AppError } from '@/api';
import { ErrorFeedbackPanel } from '@/components/ErrorFeedbackPanel';
import { EmptyState, type EmptyAction, type EmptyStateProps } from '@/components/empty/EmptyState';
import { PluginsWireframe } from '@/components/empty/EmptyWireframes';
import { FailedState } from '@/components/empty/FailedState';
import { formatBytes } from '@/components/diagnostics/formatters';
import { useDelayedAction, useDelayedLoading } from '@/hooks/useDelayedLoading';
import { Alert, AlertDescription } from '@/components/ui/alert';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog';
import { Button } from '@/components/ui/button';
import { TooltipLabel } from '@/components/ui/tooltip';
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Field, FieldGroup, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { Progress } from '@/components/ui/progress';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Skeleton } from '@/components/ui/skeleton';
import { Spinner } from '@/components/ui/spinner';
import { ZhHeadingText } from '@/components/ui/zh-heading-text';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { pushToast } from '@/components/ui/toast';
import { useI18n } from '@/lib/i18n';
import { formatLocalDateTime } from '@/lib/time';
import { isSiteNonBodyCarrier } from '@/lib/trafficProfile';
import type {
  PluginActionHistoryEntry,
  PluginExecResponse,
  Site,
  SitePluginsResponse,
} from '@/types';

interface Props {
  site: Site;
  offlineCachedMode?: boolean;
  onOpenSettings?: () => void;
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

interface ArgRow {
  id: number;
  key: string;
  value: string;
}

function arrayBufferToBase64(buf: ArrayBuffer): string {
  const bytes = new Uint8Array(buf);
  let bin = '';
  const chunk = 8192;
  for (let i = 0; i < bytes.length; i += chunk) {
    bin += String.fromCharCode(...bytes.subarray(i, i + chunk));
  }
  return btoa(bin);
}

export const PluginsView: React.FC<Props> = ({
  site,
  offlineCachedMode = false,
  onOpenSettings,
  onBackToDiagnostics,
  onReconnect,
  reconnecting = false,
}) => {
  const { t, locale } = useI18n();
  const [data, setData] = useState<SitePluginsResponse | null>(null);
  const [cachedSnapshotAt, setCachedSnapshotAt] = useState<string>('');
  const [actionHistory, setActionHistory] = useState<PluginActionHistoryEntry[]>([]);
  const [loading, setLoading] = useState(true);
  const [busyKey, setBusyKey] = useState('');
  const showRefreshSpin = useDelayedLoading(loading);
  const spinnerBusyKey = useDelayedAction(busyKey, '');
  const [errorRaw, setErrorRaw] = useState<unknown>(null);
  const error: AppError | null = useMemo(
    () => (errorRaw ? classifyError(errorRaw, locale) : null),
    [errorRaw, locale]
  );
  const [unloadAllConfirm, setUnloadAllConfirm] = useState(false);
  const [unloadTarget, setUnloadTarget] = useState<string | null>(null);

  // Load Custom Plugin dialog
  const [loadOpen, setLoadOpen] = useState(false);
  const [customPluginId, setCustomPluginId] = useState('');
  const [customPluginVer, setCustomPluginVer] = useState('1.0.0');
  const [customEntry, setCustomEntry] = useState(site.runtime === 'dotnet' ? 'NoOnePlugin' : '');
  const [customFileName, setCustomFileName] = useState('');
  const [customPayloadB64, setCustomPayloadB64] = useState('');
  const [customPayloadBytes, setCustomPayloadBytes] = useState(0);
  const [loadCustomError, setLoadCustomError] = useState('');

  // Test Invoke dialog
  const [invokeTarget, setInvokeTarget] = useState<{ id: string; ver: string } | null>(null);
  const [invokeArgs, setInvokeArgs] = useState<ArgRow[]>([{ id: 1, key: '', value: '' }]);
  const [invokeResult, setInvokeResult] = useState<PluginExecResponse | null>(null);
  const [invokeError, setInvokeError] = useState('');
  const [invoking, setInvoking] = useState(false);
  const showInvokeSpinner = useDelayedLoading(invoking);

  const loadPluginsCache = useCallback(async () => {
    try {
      const cache = await api.getSitePluginsCache(site.id);
      setActionHistory(cache.history ?? []);
      if (cache.snapshot) {
        setCachedSnapshotAt(cache.snapshot.cached_at);
        if (offlineCachedMode) {
          setData(cache.snapshot.snapshot);
        }
      } else if (offlineCachedMode) {
        setData(null);
        setCachedSnapshotAt('');
      }
    } catch {
      // non-blocking cache fetch
    }
  }, [offlineCachedMode, site.id]);

  const loadPlugins = useCallback(
    async (showSpinner = false) => {
      if (site.archived_at && !offlineCachedMode) {
        setLoading(false);
        return;
      }
      if (offlineCachedMode) {
        if (showSpinner) setLoading(true);
        await loadPluginsCache();
        setErrorRaw(null);
        setLoading(false);
        return;
      }
      if (showSpinner) setLoading(true);
      try {
        const [res] = await Promise.all([api.listSitePlugins(site.id), loadPluginsCache()]);
        setData(res);
        setCachedSnapshotAt('');
        setErrorRaw(null);
      } catch (err) {
        setErrorRaw(err);
      } finally {
        setLoading(false);
      }
    },
    [loadPluginsCache, offlineCachedMode, site.archived_at, site.id]
  );

  useEffect(() => {
    setData(null);
    setCachedSnapshotAt('');
    setActionHistory([]);
    setErrorRaw(null);
    void loadPlugins(true);
  }, [loadPlugins]);

  if (site.archived_at && !offlineCachedMode) {
    return (
      <EmptyState
        size="page"
        picture={<PluginsWireframe accent={false} locked />}
        title={t('empty.locked_archived', { tool: t('nav.plugins') })}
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

  if (offlineCachedMode && !loading && !data && actionHistory.length === 0) {
    return (
      <EmptyState
        size="page"
        data-testid="plugins-cached-empty"
        icon={{ name: 'offline', tone: 'accent' }}
        title={t('plugins.cached_empty_title')}
        description={t('plugins.cached_empty_desc')}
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

  const isEphemeral = data?.cache_mode === 'ephemeral';
  const nonBodyCarrier = isSiteNonBodyCarrier(site);
  const requestCarrierType = site.traffic_profile?.request.carrier.type || '';
  const memPct =
    data && data.cache_max_bytes > 0
      ? Math.min(100, Math.round((data.cache_bytes / data.cache_max_bytes) * 100))
      : 0;

  async function handleStageBuiltin(builtinId: string) {
    setBusyKey(`stage:${builtinId}`);
    try {
      const res = await api.loadSitePlugin(site.id, { builtin_id: builtinId });
      pushToast(
        res.AlreadyLoaded
          ? t('plugins.toast_already_staged', { id: builtinId })
          : t('plugins.toast_staged', {
              id: res.PluginID,
              ver: res.PluginVer,
              name: site.name,
            }),
        'success'
      );
      await loadPlugins(false);
    } catch (err) {
      pushToast(formatErrorHint(err), 'error', 4500);
    } finally {
      setBusyKey('');
    }
  }

  async function handleUnload(pluginId: string) {
    setBusyKey(`unload:${pluginId}`);
    try {
      const res = await api.unloadSitePlugin(site.id, pluginId);
      pushToast(
        pluginId === '*'
          ? t('plugins.toast_unloaded_all', { count: res.Unloaded })
          : t('plugins.toast_unloaded_one', { id: pluginId, count: res.Unloaded }),
        'info'
      );
      setUnloadAllConfirm(false);
      setUnloadTarget(null);
      await loadPlugins(false);
    } catch (err) {
      pushToast(formatErrorHint(err), 'error', 4500);
    } finally {
      setBusyKey('');
    }
  }

  async function handleFileSelect(e: React.ChangeEvent<HTMLInputElement>) {
    const file = e.target.files?.[0];
    e.target.value = '';
    if (!file) return;
    const buf = await file.arrayBuffer();
    setCustomFileName(file.name);
    setCustomPayloadBytes(buf.byteLength);
    setCustomPayloadB64(arrayBufferToBase64(buf));
    if (!customPluginId.trim()) {
      const stem = file.name.replace(/\.[^.]+$/, '').replace(/[^A-Za-z0-9._-]/g, '_');
      setCustomPluginId(`custom.${stem.toLowerCase()}`);
    }
  }

  async function handleLoadCustomSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (!customPluginId.trim() || !customPluginVer.trim() || !customPayloadB64) return;
    setBusyKey('load:custom');
    setLoadCustomError('');
    try {
      const res = await api.loadSitePlugin(site.id, {
        plugin_id: customPluginId.trim(),
        plugin_ver: customPluginVer.trim(),
        entry: customEntry.trim() || undefined,
        payload_base64: customPayloadB64,
      });
      pushToast(
        t('plugins.toast_loaded_custom', { id: res.PluginID, ver: res.PluginVer }),
        'success'
      );
      setLoadOpen(false);
      setCustomFileName('');
      setCustomPayloadB64('');
      setCustomPayloadBytes(0);
      setLoadCustomError('');
      await loadPlugins(false);
    } catch (err) {
      setLoadCustomError(formatErrorHint(err));
    } finally {
      setBusyKey('');
    }
  }

  function openInvokeModal(id: string, ver: string) {
    setInvokeTarget({ id, ver });
    setInvokeResult(null);
    setInvokeError('');
    if (id === 'diag.sys_info') {
      setInvokeArgs([{ id: 1, key: 'scope', value: 'handshake' }]);
    } else if (id === 'cmd.exec') {
      setInvokeArgs([{ id: 1, key: 'cmd', value: 'id' }]);
    } else if (id === 'fs.manager') {
      setInvokeArgs([{ id: 1, key: 'action', value: 'list' }]);
    } else if (id === 'net.port_scan') {
      setInvokeArgs([
        { id: 1, key: 'ip', value: '127.0.0.1' },
        { id: 2, key: 'ports', value: '22,80,443,3306,6379' },
      ]);
    } else if (id === 'sys.proc_net') {
      setInvokeArgs([{ id: 1, key: 'm', value: 'all' }]);
    } else if (id === 'net.http_repeater') {
      setInvokeArgs([
        { id: 1, key: 'm', value: 'GET' },
        { id: 2, key: 'u', value: 'http://127.0.0.1:80/' },
      ]);
    } else {
      setInvokeArgs([{ id: 1, key: '', value: '' }]);
    }
  }

  async function handleInvokeSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (!invokeTarget) return;
    setInvoking(true);
    setInvokeError('');
    setInvokeResult(null);
    const argsMap: Record<string, string> = {};
    for (const r of invokeArgs) {
      if (r.key.trim()) argsMap[r.key.trim()] = r.value;
    }
    try {
      const res = await api.execSitePlugin(site.id, {
        plugin_id: invokeTarget.id,
        plugin_ver: invokeTarget.ver,
        args: argsMap,
      });
      setInvokeResult(res);
      await loadPlugins(false);
    } catch (err) {
      setInvokeError(formatErrorHint(err));
      void loadPluginsCache();
    } finally {
      setInvoking(false);
    }
  }

  async function handleClearPluginsCache() {
    if (offlineCachedMode) return;
    try {
      await api.clearSitePluginsCache(site.id);
      setActionHistory([]);
      setCachedSnapshotAt('');
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    }
  }

  function actionLabel(action: string): string {
    if (action === 'load') return t('plugins.history_action_load');
    if (action === 'unload') return t('plugins.history_action_unload');
    return t('plugins.history_action_exec');
  }

  return (
    <div className="flex flex-col gap-6" data-testid="plugins-view">
      {nonBodyCarrier && (
        <Alert
          className="border-status-warn/40 bg-status-warn/10"
          data-testid="plugins-non-body-carrier-warning"
        >
          <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="text-status-warn" />
          <AlertDescription className="text-xs text-status-warn">
            {t('plugins.non_body_carrier_warning', { carrier: requestCarrierType })}
          </AlertDescription>
        </Alert>
      )}

      {error && data && <ErrorFeedbackPanel error={error} compact />}

      {offlineCachedMode && cachedSnapshotAt && (
        <Alert
          className="border-status-warn/40 bg-status-warn/5"
          data-testid="plugins-cached-notice"
        >
          <HugeiconsIcon icon={PuzzleIcon} strokeWidth={2} className="text-status-warn" />
          <AlertDescription className="text-xs text-status-warn">
            {t('plugins.cached_snapshot_at', { time: formatLocalDateTime(cachedSnapshotAt) })}
          </AlertDescription>
        </Alert>
      )}

      {/* Top Capacity Strip & Actions */}
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div className="grid grid-cols-2 gap-x-8 gap-y-2 sm:grid-cols-4">
          <div>
            <div className="text-[11px] text-muted-foreground">{t('plugins.cache_mode')}</div>
            <div
              className="font-mono text-sm font-semibold text-foreground"
              data-testid="plugins-cache-mode"
            >
              {loading && !data ? <Skeleton className="h-5 w-16" /> : data?.cache_mode || '-'}
            </div>
          </div>
          <div>
            <div className="text-[11px] text-muted-foreground">{t('plugins.slots')}</div>
            <div
              className="font-mono text-sm font-semibold tabular-nums text-foreground"
              data-testid="plugins-slot-usage"
            >
              {loading && !data ? (
                <Skeleton className="h-5 w-16" />
              ) : data ? (
                `${data.cache_count} / ${data.cache_cap}`
              ) : (
                '-'
              )}
            </div>
          </div>
          <div className="min-w-36">
            <div className="flex items-baseline justify-between gap-2 text-[11px] text-muted-foreground">
              <span>{t('plugins.memory')}</span>
              {data && data.cache_max_bytes > 0 && (
                <span className="font-mono tabular-nums">{memPct}%</span>
              )}
            </div>
            <div className="font-mono text-xs font-medium tabular-nums text-foreground">
              {loading && !data ? (
                <Skeleton className="h-5 w-16" />
              ) : data ? (
                `${formatBytes(data.cache_bytes)} / ${formatBytes(data.cache_max_bytes)}`
              ) : (
                '-'
              )}
            </div>
            {data && data.cache_max_bytes > 0 && (
              <Progress value={memPct} aria-label={t('plugins.memory')} className="mt-1 h-1" />
            )}
          </div>
          <div>
            <div className="text-[11px] text-muted-foreground">{t('plugins.max_payload')}</div>
            <div className="font-mono text-sm font-medium tabular-nums text-foreground">
              {loading && !data ? (
                <Skeleton className="h-5 w-16" />
              ) : data ? (
                formatBytes(data.max_payload_bytes)
              ) : (
                '-'
              )}
            </div>
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <Button
            size="sm"
            variant="ghost"
            data-testid="plugins-refresh-btn"
            disabled={offlineCachedMode || loading || Boolean(busyKey)}
            onClick={() => loadPlugins(true)}
          >
            <HugeiconsIcon
              icon={RefreshIcon}
              strokeWidth={2}
              data-icon="inline-start"
              className={cn(showRefreshSpin && 'animate-spin')}
            />
            {t('plugins.refresh')}
          </Button>
          {!offlineCachedMode && !isEphemeral && (
            <Button
              size="sm"
              variant="default"
              data-testid="plugins-load-custom-btn"
              disabled={loading || Boolean(busyKey)}
              onClick={() => setLoadOpen(true)}
            >
              <HugeiconsIcon icon={Upload01Icon} strokeWidth={2} data-icon="inline-start" />
              {t('plugins.load_custom')}
            </Button>
          )}
          {!offlineCachedMode && !isEphemeral && (data?.cache_count ?? 0) > 0 && (
            <Button
              size="sm"
              variant="destructive-ghost"
              data-testid="plugins-unload-all-btn"
              disabled={Boolean(busyKey)}
              onClick={() => setUnloadAllConfirm(true)}
            >
              <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} data-icon="inline-start" />
              {t('plugins.unload_all')}
            </Button>
          )}
        </div>
      </div>

      {isEphemeral && (
        <Alert className="border-primary/30">
          <HugeiconsIcon icon={PuzzleIcon} strokeWidth={2} className="text-primary" />
          <AlertDescription>{t('plugins.ephemeral_note')}</AlertDescription>
        </Alert>
      )}

      {/* Built-in Official Plugins */}
      {data && data.builtins.length > 0 && (
        <section className="flex flex-col gap-3">
          <h2 className="font-heading text-sm font-semibold text-foreground">
            <ZhHeadingText>{t('plugins.builtins')}</ZhHeadingText>
          </h2>
          <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
            {data.builtins.map((b) => {
              const showStageSpinner = spinnerBusyKey === `stage:${b.plugin_id}`;
              const showUnloadSpinner = spinnerBusyKey === `unload:${b.plugin_id}`;
              return (
                <div
                  key={b.plugin_id}
                  data-testid={`builtin-plugin-${b.plugin_id}`}
                  className="flex flex-col justify-between gap-3 rounded-2xl border border-border/70 bg-muted/20 p-4 md:row-span-2 md:grid md:grid-rows-subgrid"
                >
                  <div className="flex flex-col gap-1">
                    <div className="flex items-center justify-between gap-2">
                      <code className="font-mono text-xs font-semibold text-foreground">
                        {b.plugin_id}
                      </code>
                      <span
                        className={cn(
                          'rounded-sm px-2 py-1 font-mono text-[10px]',
                          !b.supported
                            ? 'bg-muted text-muted-foreground'
                            : b.loaded
                              ? 'bg-status-ok/15 text-status-ok'
                              : 'bg-muted text-muted-foreground'
                        )}
                      >
                        {!b.supported
                          ? 'N/A'
                          : b.loaded
                            ? t('plugins.staged')
                            : t('plugins.not_loaded')}
                      </span>
                    </div>
                    <p className="text-[11px] leading-relaxed text-muted-foreground">
                      {b.description}
                    </p>
                  </div>
                  <div className="flex items-center justify-between gap-2 pt-1">
                    <span className="font-mono text-[11px] text-muted-foreground">
                      v{b.plugin_ver}
                      {b.supported && b.variant ? ` · ${b.variant}` : ''}
                      {b.supported && b.size_bytes > 0 ? ` · ${formatBytes(b.size_bytes)}` : ''}
                    </span>
                    <div className="flex items-center gap-2">
                      {!offlineCachedMode && b.supported && !isEphemeral && !b.loaded && (
                        <Button
                          size="xs"
                          variant="outline"
                          data-testid={`stage-builtin-${b.plugin_id}`}
                          disabled={Boolean(busyKey)}
                          onClick={() => handleStageBuiltin(b.plugin_id)}
                        >
                          {showStageSpinner && <Spinner data-icon="inline-start" />}
                          {t('plugins.stage')}
                        </Button>
                      )}
                      {!offlineCachedMode && b.supported && !isEphemeral && b.loaded && (
                        <Button
                          size="xs"
                          variant="ghost"
                          className="text-destructive hover:bg-destructive/10 hover:text-destructive"
                          disabled={Boolean(busyKey)}
                          onClick={() => setUnloadTarget(b.plugin_id)}
                        >
                          {showUnloadSpinner && <Spinner data-icon="inline-start" />}
                          {t('plugins.unload')}
                        </Button>
                      )}
                    </div>
                  </div>
                </div>
              );
            })}
          </div>
        </section>
      )}

      {/* Remote Cached Plugins Table */}
      <section className="flex flex-col gap-3">
        <h2 className="font-heading text-sm font-semibold text-foreground">
          <ZhHeadingText>{t('plugins.cached')}</ZhHeadingText>
        </h2>
        {loading && !data && !error ? (
          <div className="flex flex-col gap-2 py-4" data-testid="plugins-loading">
            <Skeleton className="h-9 w-full rounded-md" />
            <Skeleton className="h-9 w-full rounded-md" />
            <Skeleton className="h-9 w-full rounded-md" />
          </div>
        ) : error && !data ? (
          <FailedState
            size="page"
            data-testid="plugins-error"
            error={error}
            title={t('empty.plugins_failed')}
            onRetry={() => void loadPlugins(true)}
            retrying={loading}
          />
        ) : !data || data.plugins.length === 0 ? (
          <EmptyState
            size="card"
            data-testid="plugins-empty-cached"
            icon={{ name: 'puzzle', tone: isEphemeral ? 'neutral' : 'accent' }}
            title={t('plugins.empty_cached')}
            actions={
              !offlineCachedMode && !isEphemeral
                ? [
                    {
                      label: t('plugins.load_custom'),
                      onClick: () => setLoadOpen(true),
                      variant: 'ghost',
                    },
                  ]
                : undefined
            }
          />
        ) : (
          <Table data-testid="plugins-cached-table">
            <TableHeader>
              <TableRow className="hover:bg-transparent">
                <TableHead className="ps-2">{t('plugins.col_id')}</TableHead>
                <TableHead>{t('plugins.col_version')}</TableHead>
                <TableHead align="end">{t('plugins.col_size')}</TableHead>
                <TableHead align="end">{t('plugins.col_hits')}</TableHead>
                <TableHead>SHA-256</TableHead>
                <TableHead align="end" className="pe-2">
                  {t('plugins.col_actions')}
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {data.plugins.map((p) => (
                <TableRow key={p.PluginID} data-testid={`cached-plugin-row-${p.PluginID}`}>
                  <TableCell className="ps-2 font-mono text-xs font-medium text-foreground">
                    {p.PluginID}
                  </TableCell>
                  <TableCell className="font-mono text-xs text-muted-foreground">
                    {p.PluginVer}
                  </TableCell>
                  <TableCell
                    align="end"
                    className="font-mono text-xs tabular-nums text-muted-foreground"
                  >
                    {formatBytes(p.SizeBytes)}
                  </TableCell>
                  <TableCell align="end" className="font-mono text-xs tabular-nums text-foreground">
                    {p.Hits}
                  </TableCell>
                  <TableCell className="font-mono text-[11px] text-muted-foreground">
                    <TooltipLabel content={p.SHA256Hex} touchBehavior="tap">
                      <span
                        tabIndex={0}
                        className="rounded-sm outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                      >
                        {p.SHA256Hex.slice(0, 16)}
                      </span>
                    </TooltipLabel>
                  </TableCell>
                  <TableCell align="end" className="pe-2">
                    <div className="flex items-center justify-end gap-2">
                      <Button
                        size="xs"
                        variant="ghost"
                        data-testid={`invoke-plugin-${p.PluginID}`}
                        disabled={offlineCachedMode || Boolean(busyKey)}
                        onClick={() => openInvokeModal(p.PluginID, p.PluginVer)}
                      >
                        <HugeiconsIcon icon={PlayIcon} strokeWidth={2} data-icon="inline-start" />
                        {t('plugins.invoke')}
                      </Button>
                      <Button
                        size="xs"
                        variant="destructive-ghost"
                        data-testid={`unload-plugin-${p.PluginID}`}
                        disabled={offlineCachedMode || Boolean(busyKey)}
                        onClick={() => setUnloadTarget(p.PluginID)}
                      >
                        {t('plugins.unload')}
                      </Button>
                    </div>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </section>

      {/* Plugin Action & Invocation History */}
      <section className="flex flex-col gap-3" data-testid="plugins-action-history">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <h2 className="font-heading text-sm font-semibold text-foreground">
              <ZhHeadingText>{t('plugins.history_title')}</ZhHeadingText>
            </h2>
            {actionHistory.length > 0 && (
              <span className="font-mono text-xs text-muted-foreground">
                {t('plugins.history_count', { count: actionHistory.length })}
              </span>
            )}
          </div>
          {!offlineCachedMode && actionHistory.length > 0 && (
            <Button
              type="button"
              size="xs"
              variant="ghost"
              data-testid="plugins-clear-cache-btn"
              onClick={() => void handleClearPluginsCache()}
            >
              <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} data-icon="inline-start" />
              {t('plugins.history_clear')}
            </Button>
          )}
        </div>

        {actionHistory.length === 0 ? (
          <div className="rounded-xl border border-border/70 bg-muted/20 px-4 py-4 text-xs text-muted-foreground">
            {t('plugins.history_empty')}
          </div>
        ) : (
          <div className="flex flex-col gap-3">
            {actionHistory.map((item) => (
              <div
                key={item.id}
                data-testid="plugins-history-entry"
                className="flex flex-col gap-2 rounded-xl border border-border/70 bg-muted/20 p-4"
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-2">
                    <span
                      className={cn(
                        'rounded-sm px-2 py-1 font-mono text-[10px] font-medium',
                        item.error_message
                          ? 'bg-destructive/15 text-destructive'
                          : item.action === 'exec'
                            ? 'bg-primary/15 text-primary'
                            : item.action === 'load'
                              ? 'bg-status-ok/15 text-status-ok'
                              : 'bg-status-warn/15 text-status-warn'
                      )}
                    >
                      {actionLabel(item.action)}
                    </span>
                    <code className="font-mono text-xs font-semibold text-foreground select-text">
                      {item.plugin_id}
                    </code>
                    {item.plugin_ver && (
                      <span className="font-mono text-[11px] text-muted-foreground">
                        v{item.plugin_ver}
                      </span>
                    )}
                  </div>
                  <div className="flex items-center gap-3 font-mono text-[11px] text-muted-foreground">
                    <span className="tabular-nums">{item.duration_ms} ms</span>
                    <span>{formatLocalDateTime(item.created_at)}</span>
                  </div>
                </div>

                {item.request && Object.keys(item.request).length > 0 && (
                  <div className="flex flex-col gap-1">
                    <span className="text-[11px] font-medium text-muted-foreground">
                      {t('plugins.history_request')}
                    </span>
                    <ScrollArea
                      as="pre"
                      orientation="both"
                      className="max-h-40 rounded-md bg-background/80"
                      viewportClassName="noone-log-text p-2 pr-4 pb-4 text-[11px] whitespace-pre-wrap wrap-anywhere text-foreground"
                      padContent={false}
                    >
                      {JSON.stringify(item.request, null, 2)}
                    </ScrollArea>
                  </div>
                )}

                {item.error_message ? (
                  <div className="flex flex-col gap-1">
                    <span className="text-[11px] font-medium text-destructive">
                      {t('plugins.history_error')}
                    </span>
                    <ScrollArea
                      as="pre"
                      orientation="both"
                      className="max-h-40 rounded-md bg-destructive/10"
                      viewportClassName="noone-log-text p-2 pr-4 pb-4 text-[11px] whitespace-pre-wrap wrap-anywhere text-destructive"
                      padContent={false}
                    >
                      {item.error_message}
                    </ScrollArea>
                  </div>
                ) : (
                  item.response &&
                  Object.keys(item.response).length > 0 && (
                    <div className="flex flex-col gap-1">
                      <span className="text-[11px] font-medium text-muted-foreground">
                        {t('plugins.history_response')}
                      </span>
                      <ScrollArea
                        as="pre"
                        orientation="both"
                        className="max-h-60 rounded-md bg-background/80"
                        viewportClassName="noone-log-text p-2 pr-4 pb-4 text-[11px] whitespace-pre-wrap wrap-anywhere text-foreground"
                        padContent={false}
                      >
                        {JSON.stringify(item.response, null, 2)}
                      </ScrollArea>
                    </div>
                  )
                )}
              </div>
            ))}
          </div>
        )}
      </section>

      {/* Load Custom Plugin Modal */}
      <Dialog
        open={loadOpen}
        onOpenChange={(nextOpen) => {
          setLoadOpen(nextOpen);
          if (!nextOpen) {
            setCustomPluginId('');
            setCustomPluginVer('1.0.0');
            setCustomEntry(site.runtime === 'dotnet' ? 'NoOnePlugin' : '');
            setCustomFileName('');
            setCustomPayloadB64('');
            setCustomPayloadBytes(0);
            setLoadCustomError('');
          }
        }}
      >
        <DialogContent className="sm:max-w-md" data-testid="load-custom-plugin-modal">
          <DialogHeader>
            <DialogTitle>{t('plugins.load_modal_title')}</DialogTitle>
          </DialogHeader>
          {loadCustomError && (
            <Alert variant="destructive" data-testid="load-custom-plugin-error">
              <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
              <AlertDescription>{loadCustomError}</AlertDescription>
            </Alert>
          )}
          <form onSubmit={handleLoadCustomSubmit} className="flex flex-col gap-4">
            <FieldGroup>
              <Field>
                <FieldLabel htmlFor="custom-plugin-file">{t('plugins.artifact_file')}</FieldLabel>
                <Input
                  id="custom-plugin-file"
                  type="file"
                  accept={
                    site.runtime === 'java'
                      ? '.class,.jar'
                      : site.runtime === 'dotnet'
                        ? '.dll'
                        : site.runtime === 'php'
                          ? '.php'
                          : '.js,.cjs,.mjs'
                  }
                  onChange={handleFileSelect}
                />
                {customFileName && (
                  <span className="font-mono text-[11px] text-muted-foreground">
                    {customFileName} · {formatBytes(customPayloadBytes)}
                  </span>
                )}
              </Field>
              <div className="grid grid-cols-2 gap-3">
                <Field>
                  <FieldLabel htmlFor="custom-plugin-id">{t('plugins.col_id')}</FieldLabel>
                  <Input
                    id="custom-plugin-id"
                    className="font-mono"
                    value={customPluginId}
                    onChange={(e) => setCustomPluginId(e.target.value)}
                    placeholder={t('plugins.id_placeholder')}
                    required
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="custom-plugin-ver">{t('plugins.col_version')}</FieldLabel>
                  <Input
                    id="custom-plugin-ver"
                    className="font-mono"
                    value={customPluginVer}
                    onChange={(e) => setCustomPluginVer(e.target.value)}
                    placeholder={t('plugins.ver_placeholder')}
                    required
                  />
                </Field>
              </div>
              {(site.runtime === 'java' || site.runtime === 'dotnet') && (
                <Field>
                  <FieldLabel htmlFor="custom-plugin-entry">{t('plugins.entry_class')}</FieldLabel>
                  <Input
                    id="custom-plugin-entry"
                    className="font-mono"
                    value={customEntry}
                    onChange={(e) => setCustomEntry(e.target.value)}
                    placeholder={
                      site.runtime === 'dotnet'
                        ? t('plugins.entry_dotnet_placeholder')
                        : t('plugins.entry_auto_placeholder')
                    }
                  />
                </Field>
              )}
            </FieldGroup>
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setLoadOpen(false)}>
                {t('common.cancel')}
              </Button>
              <Button
                type="submit"
                disabled={busyKey === 'load:custom' || !customPayloadB64 || !customPluginId.trim()}
              >
                {spinnerBusyKey === 'load:custom' && <Spinner data-icon="inline-start" />}
                {t('plugins.load_to_target')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Invoke Plugin Modal */}
      <Dialog
        open={Boolean(invokeTarget)}
        onOpenChange={(open) => {
          if (!open) setInvokeTarget(null);
        }}
      >
        <DialogContent className="max-h-[88vh] sm:max-w-lg" data-testid="invoke-plugin-modal">
          <DialogHeader>
            <DialogTitle className="font-mono text-sm">
              {t('plugins.invoke_modal_title')} · {invokeTarget?.id}@{invokeTarget?.ver}
            </DialogTitle>
          </DialogHeader>
          <form onSubmit={handleInvokeSubmit} className="flex flex-col gap-4">
            <div className="flex flex-col gap-2">
              <div className="flex items-center justify-between text-xs text-muted-foreground">
                <span>{t('plugins.kv_args')}</span>
                <button
                  type="button"
                  className="inline-flex items-center gap-1 text-primary hover:underline"
                  onClick={() =>
                    setInvokeArgs((prev) => [...prev, { id: Date.now(), key: '', value: '' }])
                  }
                >
                  <HugeiconsIcon icon={Add01Icon} strokeWidth={2} className="size-3" />
                  {t('plugins.add_arg')}
                </button>
              </div>
              {invokeArgs.length === 0 ? (
                <EmptyState size="row" title={t('empty.plugin_args')} />
              ) : (
                invokeArgs.map((row) => (
                  <div key={row.id} className="flex items-center gap-2">
                    <Input
                      className="h-7 w-36 font-mono text-xs"
                      placeholder={t('plugins.arg_key_placeholder')}
                      value={row.key}
                      onChange={(e) =>
                        setInvokeArgs((prev) =>
                          prev.map((x) => (x.id === row.id ? { ...x, key: e.target.value } : x))
                        )
                      }
                    />
                    <Input
                      className="h-7 min-w-0 flex-1 font-mono text-xs"
                      placeholder={t('plugins.arg_value_placeholder')}
                      value={row.value}
                      onChange={(e) =>
                        setInvokeArgs((prev) =>
                          prev.map((x) => (x.id === row.id ? { ...x, value: e.target.value } : x))
                        )
                      }
                    />
                    <Button
                      type="button"
                      size="icon-xs"
                      variant="ghost"
                      onClick={() => setInvokeArgs((prev) => prev.filter((x) => x.id !== row.id))}
                    >
                      <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} className="size-3.5" />
                    </Button>
                  </div>
                ))
              )}
            </div>

            {invokeError && (
              <Alert variant="destructive">
                <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                <AlertDescription>{invokeError}</AlertDescription>
              </Alert>
            )}

            {invokeResult && (
              <div className="flex flex-col gap-2">
                <div className="flex items-center justify-between font-mono text-[11px] text-muted-foreground">
                  <span>
                    cache_hit={invokeResult.cache_hit ? '1' : '0'} · {invokeResult.duration_ms} ms
                  </span>
                  <span>
                    {t('plugins.result_keys', { count: Object.keys(invokeResult.result).length })}
                  </span>
                </div>
                <ScrollArea
                  as="pre"
                  orientation="both"
                  className="max-h-60 rounded-md bg-muted/40"
                  viewportClassName="p-3 pr-4 pb-4 font-mono text-[11px] leading-relaxed text-foreground"
                  padContent={false}
                >
                  {JSON.stringify(invokeResult.result, null, 2)}
                </ScrollArea>
              </div>
            )}

            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => setInvokeTarget(null)}>
                {t('common.close')}
              </Button>
              <Button type="submit" disabled={invoking} data-testid="invoke-plugin-submit">
                {showInvokeSpinner && <Spinner data-icon="inline-start" />}
                {t('plugins.execute')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Unload Single Plugin Confirmation */}
      <AlertDialog
        open={Boolean(unloadTarget)}
        onOpenChange={(open) => {
          if (!open && !busyKey) setUnloadTarget(null);
        }}
      >
        <AlertDialogContent data-testid="plugins-unload-one-dialog">
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t('plugins.unload_one_title', { id: unloadTarget || '' })}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {t('plugins.unload_one_desc', {
                id: unloadTarget || '',
                name: site.name,
              })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={Boolean(busyKey)} onClick={() => setUnloadTarget(null)}>
              {t('common.cancel')}
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={Boolean(busyKey)}
              data-testid="plugins-confirm-unload-one-btn"
              onClick={() => {
                if (unloadTarget) void handleUnload(unloadTarget);
              }}
            >
              {Boolean(busyKey) && <Spinner data-icon="inline-start" />}
              {t('plugins.unload')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      {/* Unload All Confirmation */}
      <AlertDialog
        open={unloadAllConfirm}
        onOpenChange={(open) => {
          if (!open && !busyKey) setUnloadAllConfirm(false);
        }}
      >
        <AlertDialogContent data-testid="plugins-unload-all-dialog">
          <AlertDialogHeader>
            <AlertDialogTitle>{t('plugins.unload_all_title')}</AlertDialogTitle>
            <AlertDialogDescription>
              {t('plugins.unload_all_desc', {
                count: data?.cache_count ?? 0,
                name: site.name,
              })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={Boolean(busyKey)}>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={Boolean(busyKey)}
              data-testid="plugins-confirm-unload-all-btn"
              onClick={() => void handleUnload('*')}
            >
              {busyKey === 'unload:*' && <Spinner data-icon="inline-start" />}
              {t('plugins.unload_all')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
};
