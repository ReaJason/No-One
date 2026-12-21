import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  AlertCircleIcon,
  Delete02Icon,
  PuzzleIcon,
  RefreshIcon,
  Upload01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, classifyError, formatErrorHint, type AppError } from '@/api';
import { ErrorFeedbackPanel } from '@/components/ErrorFeedbackPanel';
import { formatBytes } from '@/components/diagnostics/formatters';
import { EmptyState, type EmptyAction, type EmptyStateProps } from '@/components/empty/EmptyState';
import { PluginsWireframe } from '@/components/empty/EmptyWireframes';
import { FailedState } from '@/components/empty/FailedState';
import { BytecodeLoaderForm } from '@/components/plugins/BytecodeLoaderForm';
import { CustomPluginArgsForm } from '@/components/plugins/CustomPluginArgsForm';
import {
  EgressProbeForm,
  type PluginFormSubmitPayload,
} from '@/components/plugins/EgressProbeForm';
import { MemoryDumpForm } from '@/components/plugins/MemoryDumpForm';
import { PluginActionHistoryList } from '@/components/plugins/PluginActionHistoryList';
import { PluginExecutionResultCard } from '@/components/plugins/PluginExecutionResultCard';
import { ReconForm, type ReconFormSubmitPayload } from '@/components/plugins/ReconForm';
import { ReconResultCard, type ReconResultState } from '@/components/plugins/ReconResultCard';
import { ShiroKeyForm } from '@/components/plugins/ShiroKeyForm';
import {
  EXTENSION_PLUGIN_META,
  filterManagedHistory,
  getCustomPlugins,
  getExtensionPlugins,
  isExtensionPluginId,
} from '@/components/plugins/pluginCatalog';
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
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { Skeleton } from '@/components/ui/skeleton';
import { Spinner } from '@/components/ui/spinner';
import { pushToast } from '@/components/ui/toast';
import { ZhHeadingText } from '@/components/ui/zh-heading-text';
import { useDelayedAction, useDelayedLoading } from '@/hooks/useDelayedLoading';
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
  onCacheSummaryChange?: () => void;
  onOpenPathInFiles?: (dirPath: string) => void;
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
  onCacheSummaryChange,
  onOpenPathInFiles,
  onOpenSettings,
  onBackToDiagnostics,
  onReconnect,
  reconnecting = false,
}) => {
  const { t, locale } = useI18n();
  const [data, setData] = useState<SitePluginsResponse | null>(null);
  const [cachedSnapshotAt, setCachedSnapshotAt] = useState<string>('');
  const [actionHistory, setActionHistory] = useState<PluginActionHistoryEntry[]>([]);
  const [historyScope, setHistoryScope] = useState<'selected' | 'all'>('selected');
  const [loading, setLoading] = useState(true);
  const [busyKey, setBusyKey] = useState('');
  const showRefreshSpin = useDelayedLoading(loading);
  const spinnerBusyKey = useDelayedAction(busyKey, '');
  const [errorRaw, setErrorRaw] = useState<unknown>(null);
  const error: AppError | null = useMemo(
    () => (errorRaw ? classifyError(errorRaw, locale) : null),
    [errorRaw, locale]
  );

  const [selectedPluginId, setSelectedPluginId] = useState<string | null>(null);
  const [unloadTarget, setUnloadTarget] = useState<string | null>(null);
  const [executingPluginId, setExecutingPluginId] = useState<string | null>(null);
  const [execErrorByPlugin, setExecErrorByPlugin] = useState<Record<string, string>>({});
  const [lastResultByPlugin, setLastResultByPlugin] = useState<Record<string, PluginExecResponse>>(
    {}
  );
  const [lastReconResult, setLastReconResult] = useState<ReconResultState | null>(null);
  const reconAbortRef = useRef<AbortController | null>(null);

  // Load Custom Plugin dialog
  const [loadOpen, setLoadOpen] = useState(false);
  const [customPluginId, setCustomPluginId] = useState('');
  const [customPluginVer, setCustomPluginVer] = useState('1.0.0');
  const [customEntry, setCustomEntry] = useState(site.runtime === 'dotnet' ? 'NoOnePlugin' : '');
  const [customFileName, setCustomFileName] = useState('');
  const [customPayloadB64, setCustomPayloadB64] = useState('');
  const [customPayloadBytes, setCustomPayloadBytes] = useState(0);
  const [loadCustomError, setLoadCustomError] = useState('');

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
    reconAbortRef.current?.abort();
    reconAbortRef.current = null;
    setData(null);
    setCachedSnapshotAt('');
    setActionHistory([]);
    setSelectedPluginId(null);
    setExecutingPluginId(null);
    setExecErrorByPlugin({});
    setLastResultByPlugin({});
    setLastReconResult(null);
    setErrorRaw(null);
    void loadPlugins(true);
  }, [loadPlugins]);

  useEffect(() => {
    return () => {
      reconAbortRef.current?.abort();
    };
  }, [site.id]);

  const extensionPlugins = useMemo(
    () => getExtensionPlugins(data).filter((item) => item.supported),
    [data]
  );
  const customPlugins = useMemo(() => getCustomPlugins(data, actionHistory), [data, actionHistory]);

  useEffect(() => {
    const validIds = new Set<string>([
      ...extensionPlugins.map((item) => item.plugin_id),
      ...customPlugins.map((item) => item.pluginId),
    ]);
    if (selectedPluginId && validIds.has(selectedPluginId)) return;
    if (extensionPlugins.length > 0) {
      setSelectedPluginId(extensionPlugins[0].plugin_id);
    } else if (customPlugins.length > 0) {
      setSelectedPluginId(customPlugins[0].pluginId);
    } else {
      setSelectedPluginId(null);
    }
  }, [customPlugins, extensionPlugins, selectedPluginId]);

  const selectedExtension = useMemo(
    () => extensionPlugins.find((item) => item.plugin_id === selectedPluginId) ?? null,
    [extensionPlugins, selectedPluginId]
  );
  const selectedCustom = useMemo(
    () => customPlugins.find((item) => item.pluginId === selectedPluginId) ?? null,
    [customPlugins, selectedPluginId]
  );

  const visibleHistory = useMemo(
    () => filterManagedHistory(actionHistory, selectedPluginId, historyScope),
    [actionHistory, historyScope, selectedPluginId]
  );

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

  async function handleUnload(pluginId: string) {
    setBusyKey(`unload:${pluginId}`);
    try {
      const res = await api.unloadSitePlugin(site.id, pluginId);
      pushToast(t('plugins.toast_unloaded_one', { id: pluginId, count: res.Unloaded }), 'info');
      setUnloadTarget(null);
      await loadPlugins(false);
      onCacheSummaryChange?.();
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
      setSelectedPluginId(res.PluginID);
      await loadPlugins(false);
      onCacheSummaryChange?.();
    } catch (err) {
      setLoadCustomError(formatErrorHint(err));
    } finally {
      setBusyKey('');
    }
  }

  async function handleExecutePlugin(payload: PluginFormSubmitPayload) {
    if (offlineCachedMode) return;
    const targetId = selectedExtension?.plugin_id ?? selectedCustom?.pluginId;
    if (!targetId) return;

    setExecutingPluginId(targetId);
    setExecErrorByPlugin((prev) => ({ ...prev, [targetId]: '' }));
    try {
      const res = selectedExtension
        ? await api.execSitePlugin(site.id, {
            builtin_id: selectedExtension.plugin_id,
            plugin_id: selectedExtension.plugin_id,
            plugin_ver: selectedExtension.plugin_ver,
            cache: true,
            args: payload.args,
            ...(payload.timeoutMS ? { timeout_ms: payload.timeoutMS } : {}),
          })
        : await api.execSitePlugin(site.id, {
            plugin_id: selectedCustom!.pluginId,
            plugin_ver: selectedCustom!.pluginVer,
            cache: true,
            args: payload.args,
            ...(payload.timeoutMS ? { timeout_ms: payload.timeoutMS } : {}),
          });
      setLastResultByPlugin((prev) => ({ ...prev, [targetId]: res }));
      await loadPlugins(false);
      onCacheSummaryChange?.();
    } catch (err) {
      setExecErrorByPlugin((prev) => ({ ...prev, [targetId]: formatErrorHint(err) }));
      await loadPluginsCache();
      onCacheSummaryChange?.();
    } finally {
      setExecutingPluginId(null);
    }
  }

  async function handleExecuteRecon(payload: ReconFormSubmitPayload) {
    if (offlineCachedMode) return;
    const targetId = 'net.recon';
    reconAbortRef.current?.abort();
    const ctrl = new AbortController();
    reconAbortRef.current = ctrl;
    setExecutingPluginId(targetId);
    setExecErrorByPlugin((prev) => ({ ...prev, [targetId]: '' }));
    try {
      let nextState: ReconResultState;
      switch (payload.action) {
        case 'dns_bulk':
          nextState = {
            action: 'dns_bulk',
            response: await api.reconDNSBulk(site.id, payload.request, ctrl.signal),
          };
          break;
        case 'dns_query':
          nextState = {
            action: 'dns_query',
            response: await api.reconDNSQuery(site.id, payload.request, ctrl.signal),
          };
          break;
        case 'udp_probe':
          nextState = {
            action: 'udp_probe',
            response: await api.reconUDPProbe(site.id, payload.request, ctrl.signal),
          };
          break;
        case 'smb_probe':
          nextState = {
            action: 'smb_probe',
            response: await api.reconSMBProbe(site.id, payload.request, ctrl.signal),
          };
          break;
        case 'netbios_probe':
          nextState = {
            action: 'netbios_probe',
            response: await api.reconNetBIOSProbe(site.id, payload.request, ctrl.signal),
          };
          break;
        case 'oxid_probe':
          nextState = {
            action: 'oxid_probe',
            response: await api.reconOXIDProbe(site.id, payload.request, ctrl.signal),
          };
          break;
        case 'ms17_probe':
          nextState = {
            action: 'ms17_probe',
            response: await api.reconMS17Probe(site.id, payload.request, ctrl.signal),
          };
          break;
      }
      if (!ctrl.signal.aborted) {
        setLastReconResult(nextState);
      }
    } catch (err) {
      if (!(err instanceof DOMException && err.name === 'AbortError')) {
        setExecErrorByPlugin((prev) => ({ ...prev, [targetId]: formatErrorHint(err) }));
      }
    } finally {
      if (reconAbortRef.current === ctrl) {
        reconAbortRef.current = null;
      }
      setExecutingPluginId((prev) => (prev === targetId ? null : prev));
    }
  }

  function renderSelectedForm() {
    if (!selectedPluginId) return null;
    const isExecuting = executingPluginId === selectedPluginId;
    if (selectedExtension) {
      const formDisabled = offlineCachedMode || !selectedExtension.supported || Boolean(busyKey);
      switch (selectedExtension.plugin_id) {
        case 'net.egress_probe':
          return (
            <EgressProbeForm
              key={selectedExtension.plugin_id}
              disabled={formDisabled}
              executing={isExecuting}
              onExecute={handleExecutePlugin}
            />
          );
        case 'java.memory_dump':
          return (
            <MemoryDumpForm
              key={selectedExtension.plugin_id}
              disabled={formDisabled}
              executing={isExecuting}
              onExecute={handleExecutePlugin}
            />
          );
        case 'java.shiro_key':
          return (
            <ShiroKeyForm
              key={selectedExtension.plugin_id}
              disabled={formDisabled}
              executing={isExecuting}
              onExecute={handleExecutePlugin}
            />
          );
        case 'java.bytecode':
          return (
            <BytecodeLoaderForm
              key={selectedExtension.plugin_id}
              disabled={formDisabled}
              executing={isExecuting}
              onExecute={handleExecutePlugin}
            />
          );
        case 'net.recon':
          return (
            <ReconForm
              key={selectedExtension.plugin_id}
              disabled={formDisabled}
              executing={isExecuting}
              onExecute={handleExecuteRecon}
            />
          );
        default:
          return (
            <CustomPluginArgsForm
              key={selectedExtension.plugin_id}
              disabled={formDisabled}
              executing={isExecuting}
              onExecute={handleExecutePlugin}
            />
          );
      }
    }
    if (selectedCustom) {
      const formDisabled = offlineCachedMode || !selectedCustom.loaded || Boolean(busyKey);
      return (
        <div className="flex flex-col gap-3">
          {!selectedCustom.loaded && (
            <Alert className="border-status-warn/40 bg-status-warn/10">
              <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="text-status-warn" />
              <AlertDescription className="text-xs text-status-warn">
                {t('plugins.ext_custom_not_loaded_hint')}
              </AlertDescription>
            </Alert>
          )}
          <CustomPluginArgsForm
            key={selectedCustom.pluginId}
            disabled={formDisabled}
            executing={isExecuting}
            onExecute={handleExecutePlugin}
          />
        </div>
      );
    }
    return null;
  }

  const activeTitle = selectedExtension
    ? isExtensionPluginId(selectedExtension.plugin_id)
      ? t(EXTENSION_PLUGIN_META[selectedExtension.plugin_id].titleKey)
      : selectedExtension.plugin_id
    : selectedCustom?.pluginId || '';

  const activeDesc = selectedExtension
    ? isExtensionPluginId(selectedExtension.plugin_id)
      ? t(EXTENSION_PLUGIN_META[selectedExtension.plugin_id].descKey)
      : selectedExtension.description
    : t('plugins.ext_custom_desc');

  const activeVersion = selectedExtension?.plugin_ver ?? selectedCustom?.pluginVer ?? '';
  const activeLoaded = selectedExtension
    ? selectedExtension.loaded
    : Boolean(selectedCustom?.loaded);
  const activeCachedInfo =
    selectedCustom?.cachedInfo ??
    (selectedExtension
      ? data?.plugins.find((item) => item.PluginID === selectedExtension.plugin_id)
      : undefined);
  const activeExecError = selectedPluginId ? execErrorByPlugin[selectedPluginId] : '';
  const activeExecResult = selectedPluginId ? lastResultByPlugin[selectedPluginId] : undefined;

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

      {isEphemeral && (
        <Alert className="border-primary/30">
          <HugeiconsIcon icon={PuzzleIcon} strokeWidth={2} className="text-primary" />
          <AlertDescription>{t('plugins.ephemeral_note')}</AlertDescription>
        </Alert>
      )}

      {/* Top Header */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-col gap-1">
          <h2 className="font-heading text-sm font-semibold text-foreground">
            <ZhHeadingText>{t('plugins.ext_workbench_title')}</ZhHeadingText>
          </h2>
          <p className="text-xs text-muted-foreground">{t('plugins.ext_workbench_desc')}</p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button
            size="sm"
            variant="ghost"
            data-testid="plugins-refresh-btn"
            disabled={offlineCachedMode || loading || Boolean(busyKey)}
            onClick={() => void loadPlugins(true)}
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
        </div>
      </div>

      {loading && !data && !error ? (
        <div className="flex flex-col gap-2 py-4" data-testid="plugins-loading">
          <Skeleton className="h-10 w-full rounded-md" />
          <Skeleton className="h-10 w-full rounded-md" />
          <Skeleton className="h-10 w-full rounded-md" />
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
      ) : (
        <div className="grid grid-cols-1 items-start gap-6 lg:grid-cols-[280px_minmax(0,1fr)]">
          {/* Left Catalog */}
          <aside className="flex flex-col gap-4">
            <section className="flex flex-col gap-2" data-testid="plugins-ext-list">
              <div className="flex items-center justify-between px-1">
                <span className="text-xs font-semibold text-muted-foreground">
                  {t('plugins.ext_section_official')}
                </span>
                <span className="font-mono text-[11px] text-muted-foreground">
                  {extensionPlugins.length}
                </span>
              </div>
              {extensionPlugins.length === 0 ? (
                <div className="rounded-xl border border-border/70 bg-muted/20 p-3 text-xs text-muted-foreground">
                  {t('plugins.ext_no_supported')}
                </div>
              ) : (
                <div className="flex flex-col gap-2">
                  {extensionPlugins.map((item) => {
                    const isSelected = selectedPluginId === item.plugin_id;
                    const title = isExtensionPluginId(item.plugin_id)
                      ? t(EXTENSION_PLUGIN_META[item.plugin_id].titleKey)
                      : item.plugin_id;
                    return (
                      <button
                        key={item.plugin_id}
                        type="button"
                        data-testid={`extension-plugin-${item.plugin_id}`}
                        onClick={() => setSelectedPluginId(item.plugin_id)}
                        className={cn(
                          'flex flex-col gap-1 rounded-xl border p-3 text-left transition-colors',
                          isSelected
                            ? 'border-primary/60 bg-primary/8'
                            : 'border-border/70 bg-card hover:bg-muted/40'
                        )}
                      >
                        <div className="flex items-center justify-between gap-2">
                          <span className="truncate text-xs font-semibold text-foreground">
                            {title}
                          </span>
                          <span
                            className={cn(
                              'shrink-0 rounded-sm px-2 py-1 font-mono text-[10px]',
                              item.loaded
                                ? 'bg-status-ok/15 text-status-ok'
                                : 'bg-muted text-muted-foreground'
                            )}
                          >
                            {item.loaded ? t('plugins.staged') : t('plugins.not_loaded')}
                          </span>
                        </div>
                        <code className="truncate font-mono text-[11px] text-muted-foreground">
                          {item.plugin_id}
                        </code>
                      </button>
                    );
                  })}
                </div>
              )}
            </section>

            <section className="flex flex-col gap-2" data-testid="plugins-custom-list">
              <div className="flex items-center justify-between px-1">
                <span className="text-xs font-semibold text-muted-foreground">
                  {t('plugins.ext_section_custom')}
                </span>
                <span className="font-mono text-[11px] text-muted-foreground">
                  {customPlugins.length}
                </span>
              </div>
              {customPlugins.length === 0 ? (
                <div className="rounded-xl border border-border/70 bg-muted/20 p-3 text-xs text-muted-foreground">
                  {t('plugins.ext_custom_empty')}
                </div>
              ) : (
                <div className="flex flex-col gap-2">
                  {customPlugins.map((item) => {
                    const isSelected = selectedPluginId === item.pluginId;
                    return (
                      <button
                        key={item.pluginId}
                        type="button"
                        data-testid={`custom-plugin-${item.pluginId}`}
                        onClick={() => setSelectedPluginId(item.pluginId)}
                        className={cn(
                          'flex flex-col gap-1 rounded-xl border p-3 text-left transition-colors',
                          isSelected
                            ? 'border-primary/60 bg-primary/8'
                            : 'border-border/70 bg-card hover:bg-muted/40'
                        )}
                      >
                        <div className="flex items-center justify-between gap-2">
                          <code className="truncate font-mono text-xs font-semibold text-foreground">
                            {item.pluginId}
                          </code>
                          <span
                            className={cn(
                              'shrink-0 rounded-sm px-2 py-1 font-mono text-[10px]',
                              item.loaded
                                ? 'bg-status-ok/15 text-status-ok'
                                : 'bg-muted text-muted-foreground'
                            )}
                          >
                            {item.loaded ? t('plugins.staged') : t('plugins.not_loaded')}
                          </span>
                        </div>
                        <span className="font-mono text-[11px] text-muted-foreground">
                          v{item.pluginVer}
                          {item.cachedInfo ? ` · ${formatBytes(item.cachedInfo.SizeBytes)}` : ''}
                        </span>
                      </button>
                    );
                  })}
                </div>
              )}
            </section>
          </aside>

          {/* Right Execution & History Workbench */}
          <div className="flex min-w-0 flex-col gap-4">
            {selectedPluginId ? (
              <>
                <div className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
                  <div className="flex flex-wrap items-start justify-between gap-3">
                    <div className="flex min-w-0 flex-col gap-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <h3 className="text-sm font-semibold text-foreground">{activeTitle}</h3>
                        <Badge variant="outline" className="font-mono text-[11px]">
                          {selectedPluginId}
                        </Badge>
                        {activeVersion && (
                          <span className="font-mono text-xs text-muted-foreground">
                            v{activeVersion}
                          </span>
                        )}
                        <Badge variant={activeLoaded ? 'secondary' : 'outline'}>
                          {activeLoaded ? t('plugins.staged') : t('plugins.not_loaded')}
                        </Badge>
                      </div>
                      <p className="text-xs leading-relaxed text-muted-foreground">{activeDesc}</p>
                      {(selectedExtension?.variant || activeCachedInfo) && (
                        <div className="flex flex-wrap items-center gap-3 font-mono text-[11px] text-muted-foreground">
                          {selectedExtension?.variant && <span>{selectedExtension.variant}</span>}
                          {selectedExtension && selectedExtension.size_bytes > 0 && (
                            <span>{formatBytes(selectedExtension.size_bytes)}</span>
                          )}
                          {activeCachedInfo && (
                            <span>
                              {t('plugins.col_hits')}: {activeCachedInfo.Hits}
                            </span>
                          )}
                        </div>
                      )}
                    </div>

                    {!offlineCachedMode && !isEphemeral && activeLoaded && (
                      <Button
                        size="xs"
                        variant="destructive-ghost"
                        data-testid={`unload-plugin-${selectedPluginId}`}
                        disabled={Boolean(busyKey)}
                        onClick={() => setUnloadTarget(selectedPluginId)}
                      >
                        <HugeiconsIcon
                          icon={Delete02Icon}
                          strokeWidth={2}
                          data-icon="inline-start"
                        />
                        {t('plugins.unload')}
                      </Button>
                    )}
                  </div>

                  <div className="border-t border-border/70 pt-3">{renderSelectedForm()}</div>
                </div>

                {activeExecError && (
                  <Alert variant="destructive" data-testid="plugin-exec-error">
                    <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                    <AlertDescription className="text-xs">{activeExecError}</AlertDescription>
                  </Alert>
                )}

                {activeExecResult && (
                  <PluginExecutionResultCard
                    response={activeExecResult}
                    onOpenPathInFiles={onOpenPathInFiles}
                  />
                )}
                {selectedPluginId === 'net.recon' && lastReconResult && (
                  <ReconResultCard state={lastReconResult} />
                )}
              </>
            ) : (
              <EmptyState
                size="card"
                data-testid="plugins-empty-custom"
                icon={{ name: 'puzzle', tone: isEphemeral ? 'neutral' : 'accent' }}
                title={t('plugins.ext_empty_title')}
                description={t('plugins.ext_empty_desc')}
                actions={
                  !offlineCachedMode && !isEphemeral
                    ? [
                        {
                          label: t('plugins.load_custom'),
                          onClick: () => setLoadOpen(true),
                          variant: 'primary',
                        },
                      ]
                    : undefined
                }
              />
            )}

            <PluginActionHistoryList
              entries={visibleHistory}
              hasSelectedPlugin={Boolean(selectedPluginId)}
              scope={historyScope}
              onScopeChange={setHistoryScope}
            />
          </div>
        </div>
      )}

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
                  size="sm"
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
                {data && data.max_payload_bytes > 0 && (
                  <FieldDescription>
                    {t('plugins.max_payload_limit', {
                      size: formatBytes(data.max_payload_bytes),
                    })}
                  </FieldDescription>
                )}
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
                    size="sm"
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
                    size="sm"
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
                    size="sm"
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
              <Button type="button" variant="outline" size="sm" onClick={() => setLoadOpen(false)}>
                {t('common.cancel')}
              </Button>
              <Button
                type="submit"
                size="sm"
                data-testid="load-custom-plugin-submit"
                disabled={busyKey === 'load:custom' || !customPayloadB64 || !customPluginId.trim()}
              >
                {spinnerBusyKey === 'load:custom' && <Spinner data-icon="inline-start" />}
                {t('plugins.load_to_target')}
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
    </div>
  );
};
