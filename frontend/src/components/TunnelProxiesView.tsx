import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Activity01Icon,
  AlertCircleIcon,
  Delete02Icon,
  PencilEdit01Icon,
  PlayIcon,
  PlusSignIcon,
  RefreshIcon,
  Route01Icon,
  Settings01Icon,
  StopIcon,
} from '@hugeicons/core-free-icons';

import { api, classifyError, formatErrorHint } from '@/api';
import { formatBytes } from '@/components/diagnostics/formatters';
import { EmptyState } from '@/components/empty/EmptyState';
import { FailedState } from '@/components/empty/FailedState';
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
import { Checkbox } from '@/components/ui/checkbox';
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { Skeleton } from '@/components/ui/skeleton';
import { Spinner } from '@/components/ui/spinner';
import { Switch } from '@/components/ui/switch';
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
import { useI18n } from '@/lib/i18n';
import {
  DEFAULT_TUNNEL_SETTINGS,
  formatCipherSuiteLabel,
  formatListenAddress,
  isValidLoopbackListenHost,
  supportsSiteProxyOutlet,
} from '@/lib/siteProxy';
import type {
  Site,
  TunnelMetricsSnapshot,
  TunnelProxyConfig,
  TunnelProxyInput,
  TunnelSettings,
} from '@/types';

interface Props {
  sites: Site[];
}

interface ProxyFormState {
  name: string;
  outlet_site_id: string;
  listen_host: string;
  listen_port: string;
  auto_start: boolean;
  connect_timeout_ms: string;
  idle_timeout_ms: string;
  max_concurrent_streams: string;
}

function defaultProxyForm(
  outletSiteId = '',
  settings: TunnelSettings = DEFAULT_TUNNEL_SETTINGS
): ProxyFormState {
  return {
    name: '',
    outlet_site_id: outletSiteId,
    listen_host: '127.0.0.1',
    listen_port: '0',
    auto_start: false,
    connect_timeout_ms: String(settings.default_connect_timeout_ms || 15000),
    idle_timeout_ms: String(settings.default_idle_timeout_ms || 300000),
    max_concurrent_streams: '64',
  };
}

export const TunnelProxiesView: React.FC<Props> = ({ sites }) => {
  const { t, locale } = useI18n();

  const [loading, setLoading] = useState(true);
  const [loadErrorRaw, setLoadErrorRaw] = useState<unknown>(null);
  const [proxies, setProxies] = useState<TunnelProxyConfig[]>([]);
  const [metrics, setMetrics] = useState<TunnelMetricsSnapshot>({ by_site: [], by_proxy: [] });
  const [settings, setSettings] = useState<TunnelSettings>(DEFAULT_TUNNEL_SETTINGS);
  const [settingsSaving, setSettingsSaving] = useState(false);
  const [settingsError, setSettingsError] = useState('');

  const [modalOpen, setModalOpen] = useState(false);
  const [editingProxy, setEditingProxy] = useState<TunnelProxyConfig | null>(null);
  const [form, setForm] = useState<ProxyFormState>(() => defaultProxyForm());
  const [formError, setFormError] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [busyProxyIds, setBusyProxyIds] = useState<Set<string>>(() => new Set());
  const busyProxyIdsRef = useRef<Set<string>>(new Set());
  const refreshSeqRef = useRef(0);
  const [deleteTarget, setDeleteTarget] = useState<TunnelProxyConfig | null>(null);
  const [deleting, setDeleting] = useState(false);

  const outletCandidates = useMemo(
    () => sites.filter((site) => supportsSiteProxyOutlet(site)),
    [sites]
  );

  const siteById = useMemo(() => new Map(sites.map((s) => [s.id, s])), [sites]);

  const metricByProxyId = useMemo(
    () => new Map(metrics.by_proxy.map((m) => [m.proxy_id, m])),
    [metrics.by_proxy]
  );

  const refreshAll = useCallback(async (showSpinner = false, includeSettings = true) => {
    const seq = ++refreshSeqRef.current;
    if (showSpinner) setLoading(true);
    setLoadErrorRaw(null);
    try {
      const [proxyList, loadedMetrics, loadedSettings] = await Promise.all([
        api.listTunnelProxies(),
        api.getTunnelMetrics(),
        includeSettings ? api.getTunnelSettings() : Promise.resolve(null),
      ]);
      if (seq !== refreshSeqRef.current) return;
      setProxies(proxyList);
      setMetrics(loadedMetrics);
      if (loadedSettings) {
        setSettings(loadedSettings);
      }
    } catch (err) {
      if (seq !== refreshSeqRef.current) return;
      setLoadErrorRaw(err);
    } finally {
      if (seq === refreshSeqRef.current) {
        setLoading(false);
      }
    }
  }, []);

  useEffect(() => {
    void refreshAll(true);
  }, [refreshAll]);

  const loadError = useMemo(
    () => (loadErrorRaw ? classifyError(loadErrorRaw, locale) : null),
    [loadErrorRaw, locale]
  );

  const openCreateModal = () => {
    setEditingProxy(null);
    setForm(defaultProxyForm(outletCandidates[0]?.id || '', settings));
    setFormError('');
    setModalOpen(true);
  };

  const openEditModal = (proxy: TunnelProxyConfig) => {
    setEditingProxy(proxy);
    setForm({
      name: proxy.name,
      outlet_site_id: proxy.outlet_site_id,
      listen_host: proxy.listen_host,
      listen_port: String(proxy.listen_port),
      auto_start: proxy.auto_start,
      connect_timeout_ms: String(proxy.connect_timeout_ms),
      idle_timeout_ms: String(proxy.idle_timeout_ms),
      max_concurrent_streams: String(proxy.max_concurrent_streams),
    });
    setFormError('');
    setModalOpen(true);
  };

  const listenHostValid = isValidLoopbackListenHost(form.listen_host);
  const parsedPort = Number.parseInt(form.listen_port, 10);
  const listenPortValid =
    /^\d+$/.test(form.listen_port.trim()) &&
    Number.isFinite(parsedPort) &&
    parsedPort >= 0 &&
    parsedPort <= 65535;

  const handleSubmitProxy = async (e: React.FormEvent) => {
    e.preventDefault();
    setFormError('');
    if (!form.name.trim()) {
      setFormError(t('tunnel_proxies.field_name_required'));
      return;
    }
    if (!form.outlet_site_id.trim()) {
      setFormError(t('tunnel_proxies.field_outlet_required'));
      return;
    }
    if (!listenHostValid) {
      setFormError(t('tunnel_proxies.field_listen_host_error'));
      return;
    }
    if (!listenPortValid) {
      setFormError(t('tunnel_proxies.field_listen_port_error'));
      return;
    }

    const payload: TunnelProxyInput = {
      name: form.name.trim(),
      outlet_site_id: form.outlet_site_id.trim(),
      listen_host: form.listen_host.trim(),
      listen_port: parsedPort,
      auto_start: form.auto_start,
      connect_timeout_ms: Math.max(1000, Number.parseInt(form.connect_timeout_ms, 10) || 15000),
      idle_timeout_ms: Math.max(10000, Number.parseInt(form.idle_timeout_ms, 10) || 300000),
      max_concurrent_streams: Math.max(1, Number.parseInt(form.max_concurrent_streams, 10) || 64),
    };

    setSubmitting(true);
    try {
      if (editingProxy) {
        const updated = await api.updateTunnelProxy(editingProxy.id, payload);
        pushToast(t('tunnel_proxies.toast_updated', { name: updated.name }), 'success');
      } else {
        const created = await api.createTunnelProxy(payload);
        pushToast(t('tunnel_proxies.toast_created', { name: created.name }), 'success');
      }
      setModalOpen(false);
      await refreshAll(false, false);
    } catch (err) {
      setFormError(formatErrorHint(err));
    } finally {
      setSubmitting(false);
    }
  };

  const handleToggleRunning = async (proxy: TunnelProxyConfig) => {
    if (busyProxyIdsRef.current.has(proxy.id)) return;
    busyProxyIdsRef.current.add(proxy.id);
    setBusyProxyIds(new Set(busyProxyIdsRef.current));
    try {
      if (proxy.running) {
        await api.stopTunnelProxy(proxy.id);
        pushToast(t('tunnel_proxies.toast_stopped', { name: proxy.name }), 'info');
      } else {
        await api.startTunnelProxy(proxy.id);
        pushToast(t('tunnel_proxies.toast_started', { name: proxy.name }), 'success');
      }
      await refreshAll(false, false);
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      busyProxyIdsRef.current.delete(proxy.id);
      setBusyProxyIds(new Set(busyProxyIdsRef.current));
    }
  };

  const handleConfirmDelete = async () => {
    if (!deleteTarget) return;
    setDeleting(true);
    try {
      await api.deleteTunnelProxy(deleteTarget.id);
      pushToast(t('tunnel_proxies.toast_deleted', { name: deleteTarget.name }), 'info');
      setDeleteTarget(null);
      await refreshAll(false, false);
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setDeleting(false);
    }
  };

  const handleSaveSettings = async (e: React.FormEvent) => {
    e.preventDefault();
    setSettingsError('');
    if (
      settings.default_connect_timeout_ms < 1000 ||
      settings.default_connect_timeout_ms > 120000 ||
      settings.default_idle_timeout_ms < 10000 ||
      settings.default_idle_timeout_ms > 3600000 ||
      settings.max_hop_depth < 1 ||
      settings.max_hop_depth > 8 ||
      settings.global_max_streams < 16 ||
      settings.global_max_streams > 4096 ||
      settings.drain_timeout_ms < 1000 ||
      settings.drain_timeout_ms > 120000
    ) {
      setSettingsError(t('tunnel_proxies.settings_range_error'));
      return;
    }

    setSettingsSaving(true);
    try {
      const updated = await api.updateTunnelSettings(settings);
      setSettings(updated);
      pushToast(t('tunnel_proxies.settings_saved'), 'success');
    } catch (err) {
      setSettingsError(formatErrorHint(err));
    } finally {
      setSettingsSaving(false);
    }
  };

  const summary = useMemo(() => {
    const runningCount = proxies.filter((p) => p.running).length;
    const proxyActiveStreams = proxies.reduce(
      (sum, p) => sum + (metricByProxyId.get(p.id)?.active_streams ?? p.active_streams ?? 0),
      0
    );
    const siteActiveStreams = metrics.by_site.reduce((sum, s) => sum + s.active_streams, 0);
    // Avoid double counting: local proxy streams traverse an outlet site, so total active streams is max(proxy, site).
    const activeStreams = Math.max(proxyActiveStreams, siteActiveStreams);
    const totalDials = proxies.reduce(
      (sum, p) => sum + (metricByProxyId.get(p.id)?.total_dials ?? p.total_dials ?? 0),
      0
    );
    const failedDials = proxies.reduce(
      (sum, p) => sum + (metricByProxyId.get(p.id)?.failed_dials ?? p.failed_dials ?? 0),
      0
    );
    const totalBytes = proxies.reduce((sum, p) => {
      const m = metricByProxyId.get(p.id);
      return sum + (m?.bytes_in ?? p.bytes_in ?? 0) + (m?.bytes_out ?? p.bytes_out ?? 0);
    }, 0);
    return { runningCount, activeStreams, totalDials, failedDials, totalBytes };
  }, [proxies, metrics, metricByProxyId]);

  if (loading) {
    return (
      <div className="flex flex-col gap-4" data-testid="tunnel-proxies-loading">
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-4">
          {Array.from({ length: 4 }, (_, idx) => (
            <Skeleton key={idx} className="h-24 w-full rounded-2xl" />
          ))}
        </div>
        <Skeleton className="h-64 w-full rounded-2xl" />
      </div>
    );
  }

  if (loadError) {
    return (
      <FailedState
        size="page"
        error={loadError}
        title={t('tunnel_proxies.title')}
        onRetry={() => void refreshAll(true)}
        retrying={loading}
      />
    );
  }

  return (
    <div className="flex flex-col gap-6" data-testid="tunnel-proxies-view">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex flex-col gap-1">
          <h2 className="flex items-center gap-2 font-heading text-base font-semibold text-foreground">
            <HugeiconsIcon icon={Route01Icon} strokeWidth={2} className="size-4 text-primary" />
            <ZhHeadingText>{t('tunnel_proxies.title')}</ZhHeadingText>
          </h2>
          <p className="text-xs text-muted-foreground">{t('tunnel_proxies.subtitle')}</p>
        </div>
        <div className="flex items-center gap-2">
          <Button
            type="button"
            size="sm"
            variant="outline"
            data-testid="tunnel-proxies-refresh-btn"
            onClick={() => void refreshAll(false)}
          >
            <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
            {t('common.refresh')}
          </Button>
          <Button
            type="button"
            size="sm"
            data-testid="tunnel-proxies-create-btn"
            onClick={openCreateModal}
          >
            <HugeiconsIcon icon={PlusSignIcon} strokeWidth={2} data-icon="inline-start" />
            {t('tunnel_proxies.create_btn')}
          </Button>
        </div>
      </div>

      {/* Live metrics KPI cards */}
      <div
        className="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-4"
        data-testid="tunnel-metrics-summary"
      >
        <div className="flex flex-col gap-2 rounded-2xl border border-border bg-card p-4">
          <span className="text-xs text-muted-foreground">
            {t('tunnel_proxies.metrics_running')}
          </span>
          <span className="font-heading text-xl font-semibold tabular-nums text-foreground">
            {summary.runningCount} / {proxies.length}
          </span>
        </div>
        <div className="flex flex-col gap-2 rounded-2xl border border-border bg-card p-4">
          <span className="text-xs text-muted-foreground">
            {t('tunnel_proxies.metrics_active_streams')}
          </span>
          <span className="font-heading text-xl font-semibold tabular-nums text-foreground">
            {summary.activeStreams}
          </span>
        </div>
        <div className="flex flex-col gap-2 rounded-2xl border border-border bg-card p-4">
          <span className="text-xs text-muted-foreground">{t('tunnel_proxies.metrics_dials')}</span>
          <span className="font-heading text-xl font-semibold tabular-nums text-foreground">
            {summary.totalDials} ({summary.failedDials})
          </span>
        </div>
        <div className="flex flex-col gap-2 rounded-2xl border border-border bg-card p-4">
          <span className="text-xs text-muted-foreground">
            {t('tunnel_proxies.metrics_traffic')}
          </span>
          <span className="font-heading text-xl font-semibold tabular-nums text-foreground">
            {formatBytes(summary.totalBytes)}
          </span>
        </div>
      </div>

      {/* Local proxy listeners list */}
      {proxies.length === 0 ? (
        <div className="rounded-2xl border border-dashed border-border bg-card p-6">
          <EmptyState
            size="card"
            data-testid="tunnel-proxies-empty"
            title={t('tunnel_proxies.empty_title')}
            description={t('tunnel_proxies.empty_desc')}
            actions={[
              {
                label: t('tunnel_proxies.create_btn'),
                onClick: openCreateModal,
                variant: 'primary',
                icon: PlusSignIcon,
              },
            ]}
          />
        </div>
      ) : (
        <div className="flex flex-col gap-3" data-testid="tunnel-proxies-list">
          {proxies.map((proxy) => {
            const metric = metricByProxyId.get(proxy.id);
            const outlet = siteById.get(proxy.outlet_site_id);
            const activePort =
              proxy.running && proxy.bound_port ? proxy.bound_port : proxy.listen_port;
            const addr =
              !proxy.running && proxy.listen_port === 0
                ? `${proxy.listen_host.includes(':') ? `[${proxy.listen_host}]` : proxy.listen_host}:auto`
                : formatListenAddress(proxy.listen_host, activePort);
            const activeStreams = metric?.active_streams ?? proxy.active_streams ?? 0;
            const totalDials = metric?.total_dials ?? proxy.total_dials ?? 0;
            const failedDials = metric?.failed_dials ?? proxy.failed_dials ?? 0;
            const bytesIn = metric?.bytes_in ?? proxy.bytes_in ?? 0;
            const bytesOut = metric?.bytes_out ?? proxy.bytes_out ?? 0;
            const cipherLabel = formatCipherSuiteLabel(metric?.cipher_suite);
            const isBusy = busyProxyIds.has(proxy.id);

            return (
              <div
                key={proxy.id}
                data-testid={`tunnel-proxy-card-${proxy.id}`}
                className="flex flex-col gap-3 rounded-2xl border border-border bg-card p-4"
              >
                <div className="flex flex-wrap items-center justify-between gap-3">
                  <div className="flex min-w-0 flex-wrap items-center gap-2">
                    <span className="truncate font-heading text-sm font-semibold text-foreground">
                      {proxy.name}
                    </span>
                    <Badge
                      variant={proxy.running ? 'default' : 'secondary'}
                      data-testid={`tunnel-proxy-status-${proxy.id}`}
                    >
                      <span>
                        {proxy.running
                          ? t('tunnel_proxies.status_running')
                          : t('tunnel_proxies.status_stopped')}
                      </span>
                    </Badge>
                    {proxy.auto_start && (
                      <Badge variant="outline">
                        <span>{t('tunnel_proxies.auto_start_badge')}</span>
                      </Badge>
                    )}
                    {cipherLabel && (
                      <Badge variant="outline">
                        <span className="font-mono">{cipherLabel}</span>
                      </Badge>
                    )}
                    {metric?.carrier_mode && (
                      <Badge variant="outline">
                        <span className="font-mono">{metric.carrier_mode}</span>
                      </Badge>
                    )}
                  </div>

                  <div className="flex shrink-0 items-center gap-2">
                    <Button
                      type="button"
                      size="xs"
                      variant={proxy.running ? 'outline' : 'default'}
                      disabled={isBusy}
                      data-testid={`tunnel-proxy-toggle-${proxy.id}`}
                      onClick={() => void handleToggleRunning(proxy)}
                    >
                      {isBusy ? (
                        <Spinner data-icon="inline-start" />
                      ) : (
                        <HugeiconsIcon
                          icon={proxy.running ? StopIcon : PlayIcon}
                          strokeWidth={2}
                          data-icon="inline-start"
                        />
                      )}
                      {proxy.running ? t('tunnel_proxies.stop_btn') : t('tunnel_proxies.start_btn')}
                    </Button>
                    <Button
                      type="button"
                      size="xs"
                      variant="ghost"
                      disabled={isBusy}
                      data-testid={`tunnel-proxy-edit-${proxy.id}`}
                      onClick={() => openEditModal(proxy)}
                    >
                      <HugeiconsIcon
                        icon={PencilEdit01Icon}
                        strokeWidth={2}
                        data-icon="inline-start"
                      />
                      {t('common.edit')}
                    </Button>
                    <Button
                      type="button"
                      size="icon-xs"
                      variant="ghost"
                      aria-label={t('common.delete')}
                      disabled={isBusy}
                      data-testid={`tunnel-proxy-delete-${proxy.id}`}
                      onClick={() => setDeleteTarget(proxy)}
                    >
                      <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} />
                    </Button>
                  </div>
                </div>

                <div className="grid grid-cols-2 gap-3 text-xs sm:grid-cols-5">
                  <div className="flex flex-col gap-1">
                    <span className="text-[11px] text-muted-foreground">
                      {t('tunnel_proxies.listen_label')}
                    </span>
                    <code
                      className="font-mono text-foreground select-text"
                      data-testid={`tunnel-proxy-addr-${proxy.id}`}
                    >
                      {addr}
                    </code>
                  </div>
                  <div className="flex flex-col gap-1">
                    <span className="text-[11px] text-muted-foreground">
                      {t('tunnel_proxies.outlet_label')}
                    </span>
                    <span className="truncate font-medium text-foreground">
                      {outlet?.name || proxy.outlet_site_id}
                    </span>
                  </div>
                  <div className="flex flex-col gap-1">
                    <span className="text-[11px] text-muted-foreground">
                      {t('tunnel_proxies.streams_label')}
                    </span>
                    <span className="font-mono tabular-nums text-foreground">
                      {activeStreams} / {proxy.max_concurrent_streams}
                    </span>
                  </div>
                  <div className="flex flex-col gap-1">
                    <span className="text-[11px] text-muted-foreground">
                      {t('tunnel_proxies.dials_label')}
                    </span>
                    <span className="font-mono tabular-nums text-foreground">
                      {totalDials} / {failedDials}
                    </span>
                  </div>
                  <div className="flex flex-col gap-1">
                    <span className="text-[11px] text-muted-foreground">
                      {t('tunnel_proxies.traffic_label')}
                    </span>
                    <span className="font-mono tabular-nums text-foreground">
                      {formatBytes(bytesIn)} / {formatBytes(bytesOut)}
                    </span>
                  </div>
                </div>

                {proxy.last_error && (
                  <Alert variant="destructive">
                    <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                    <AlertDescription className="font-mono text-xs">
                      {proxy.last_error}
                    </AlertDescription>
                  </Alert>
                )}
              </div>
            );
          })}
        </div>
      )}

      {/* Per-site telemetry table */}
      <section
        className="flex flex-col gap-3 rounded-2xl border border-border bg-card p-4"
        data-testid="tunnel-site-metrics-section"
      >
        <div className="flex items-center gap-2 text-xs font-semibold text-foreground">
          <HugeiconsIcon icon={Activity01Icon} strokeWidth={2} className="size-4 text-primary" />
          <span>{t('tunnel_proxies.site_metrics_title')}</span>
        </div>
        {metrics.by_site.length === 0 ? (
          <p className="text-xs text-muted-foreground">{t('tunnel_proxies.site_metrics_empty')}</p>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t('tunnel_proxies.col_site')}</TableHead>
                <TableHead>{t('tunnel_proxies.col_streams')}</TableHead>
                <TableHead>{t('tunnel_proxies.col_dials')}</TableHead>
                <TableHead>{t('tunnel_proxies.col_traffic')}</TableHead>
                <TableHead>{t('tunnel_proxies.col_latency')}</TableHead>
                <TableHead>{t('tunnel_proxies.col_protocol')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {metrics.by_site.map((row) => {
                const st = siteById.get(row.site_id);
                const cipher = formatCipherSuiteLabel(row.cipher_suite);
                return (
                  <TableRow key={row.site_id}>
                    <TableCell className="font-medium">
                      {row.site_name || st?.name || row.site_id}
                    </TableCell>
                    <TableCell className="font-mono tabular-nums">{row.active_streams}</TableCell>
                    <TableCell className="font-mono tabular-nums">
                      {row.total_dials} / {row.failed_dials}
                    </TableCell>
                    <TableCell className="font-mono tabular-nums">
                      {formatBytes(row.bytes_in)} / {formatBytes(row.bytes_out)}
                    </TableCell>
                    <TableCell className="font-mono tabular-nums">
                      {row.p50_first_byte_ms ?? 0} / {row.p95_first_byte_ms ?? 0} ms
                    </TableCell>
                    <TableCell className="font-mono text-xs">
                      {[cipher, row.carrier_mode].filter(Boolean).join(' · ') || '—'}
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        )}
      </section>

      {/* Workspace tunnel_settings card */}
      <form
        onSubmit={(e) => void handleSaveSettings(e)}
        className="flex flex-col gap-4 rounded-2xl border border-border bg-card p-6"
        data-testid="tunnel-settings-section"
      >
        <div className="flex flex-col gap-1">
          <h3 className="flex items-center gap-2 font-heading text-sm font-semibold text-foreground">
            <HugeiconsIcon icon={Settings01Icon} strokeWidth={2} className="size-4 text-primary" />
            <span>{t('tunnel_proxies.settings_title')}</span>
          </h3>
          <p className="text-xs text-muted-foreground">{t('tunnel_proxies.settings_subtitle')}</p>
        </div>

        {settingsError && (
          <Alert variant="destructive" data-testid="tunnel-settings-error">
            <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
            <AlertDescription>{settingsError}</AlertDescription>
          </Alert>
        )}

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
          <Field>
            <FieldLabel htmlFor="tunnel-setting-connect-timeout">
              {t('tunnel_proxies.setting_connect_timeout')}
            </FieldLabel>
            <Input
              id="tunnel-setting-connect-timeout"
              size="sm"
              type="number"
              min={1000}
              max={120000}
              className="font-mono"
              data-testid="tunnel-setting-connect-timeout"
              value={String(settings.default_connect_timeout_ms)}
              onChange={(e) =>
                setSettings((prev) => ({
                  ...prev,
                  default_connect_timeout_ms: Number.parseInt(e.target.value, 10) || 0,
                }))
              }
            />
          </Field>

          <Field>
            <FieldLabel htmlFor="tunnel-setting-idle-timeout">
              {t('tunnel_proxies.setting_idle_timeout')}
            </FieldLabel>
            <Input
              id="tunnel-setting-idle-timeout"
              size="sm"
              type="number"
              min={10000}
              max={3600000}
              className="font-mono"
              data-testid="tunnel-setting-idle-timeout"
              value={String(settings.default_idle_timeout_ms)}
              onChange={(e) =>
                setSettings((prev) => ({
                  ...prev,
                  default_idle_timeout_ms: Number.parseInt(e.target.value, 10) || 0,
                }))
              }
            />
          </Field>

          <Field>
            <FieldLabel htmlFor="tunnel-setting-max-hop-depth">
              {t('tunnel_proxies.setting_max_hop_depth')}
            </FieldLabel>
            <Input
              id="tunnel-setting-max-hop-depth"
              size="sm"
              type="number"
              min={1}
              max={8}
              className="font-mono"
              data-testid="tunnel-setting-max-hop-depth"
              value={String(settings.max_hop_depth)}
              onChange={(e) =>
                setSettings((prev) => ({
                  ...prev,
                  max_hop_depth: Number.parseInt(e.target.value, 10) || 0,
                }))
              }
            />
          </Field>

          <Field>
            <FieldLabel htmlFor="tunnel-setting-global-max-streams">
              {t('tunnel_proxies.setting_global_max_streams')}
            </FieldLabel>
            <Input
              id="tunnel-setting-global-max-streams"
              size="sm"
              type="number"
              min={16}
              max={4096}
              className="font-mono"
              data-testid="tunnel-setting-global-max-streams"
              value={String(settings.global_max_streams)}
              onChange={(e) =>
                setSettings((prev) => ({
                  ...prev,
                  global_max_streams: Number.parseInt(e.target.value, 10) || 0,
                }))
              }
            />
          </Field>

          <Field>
            <FieldLabel htmlFor="tunnel-setting-drain-timeout">
              {t('tunnel_proxies.setting_drain_timeout')}
            </FieldLabel>
            <Input
              id="tunnel-setting-drain-timeout"
              size="sm"
              type="number"
              min={1000}
              max={120000}
              className="font-mono"
              data-testid="tunnel-setting-drain-timeout"
              value={String(settings.drain_timeout_ms)}
              onChange={(e) =>
                setSettings((prev) => ({
                  ...prev,
                  drain_timeout_ms: Number.parseInt(e.target.value, 10) || 0,
                }))
              }
            />
          </Field>

          <Field>
            <FieldLabel htmlFor="tunnel-setting-auto-upgrade">
              {t('tunnel_proxies.setting_auto_upgrade')}
            </FieldLabel>
            <div className="flex items-center gap-2 pt-1">
              <Switch
                id="tunnel-setting-auto-upgrade"
                data-testid="tunnel-setting-auto-upgrade"
                checked={settings.auto_upgrade_site_proxy}
                onCheckedChange={(checked) =>
                  setSettings((prev) => ({ ...prev, auto_upgrade_site_proxy: checked }))
                }
              />
              <span className="text-xs text-muted-foreground">
                {t('tunnel_proxies.setting_auto_upgrade_desc')}
              </span>
            </div>
          </Field>
        </div>

        <div className="flex justify-end border-t border-border/60 pt-4">
          <Button
            type="submit"
            size="sm"
            disabled={settingsSaving}
            data-testid="tunnel-settings-save-btn"
          >
            {settingsSaving && <Spinner data-icon="inline-start" />}
            {t('tunnel_proxies.settings_save_btn')}
          </Button>
        </div>
      </form>

      {/* Create / Edit local proxy dialog */}
      <Dialog
        open={modalOpen}
        onOpenChange={(nextOpen) => {
          if (!submitting) setModalOpen(nextOpen);
        }}
      >
        <DialogContent className="sm:max-w-lg" data-testid="tunnel-proxy-modal">
          <DialogHeader>
            <DialogTitle>
              {editingProxy
                ? t('tunnel_proxies.modal_edit_title')
                : t('tunnel_proxies.modal_create_title')}
            </DialogTitle>
          </DialogHeader>

          {formError && (
            <Alert variant="destructive" data-testid="tunnel-proxy-form-error">
              <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
              <AlertDescription>{formError}</AlertDescription>
            </Alert>
          )}

          <form onSubmit={(e) => void handleSubmitProxy(e)} className="flex flex-col gap-4">
            <FieldGroup className="gap-3">
              <Field>
                <FieldLabel htmlFor="tunnel-proxy-name">
                  {t('tunnel_proxies.field_name')}
                </FieldLabel>
                <Input
                  id="tunnel-proxy-name"
                  size="sm"
                  data-testid="tunnel-proxy-name-input"
                  value={form.name}
                  placeholder={t('tunnel_proxies.field_name_placeholder')}
                  onChange={(e) => setForm((prev) => ({ ...prev, name: e.target.value }))}
                />
              </Field>

              <Field>
                <FieldLabel htmlFor="tunnel-proxy-outlet">
                  {t('tunnel_proxies.field_outlet')}
                </FieldLabel>
                <NativeSelect
                  id="tunnel-proxy-outlet"
                  size="sm"
                  className="w-full"
                  data-testid="tunnel-proxy-outlet-select"
                  value={form.outlet_site_id}
                  onChange={(e) => setForm((prev) => ({ ...prev, outlet_site_id: e.target.value }))}
                >
                  <NativeSelectOption value="">
                    {t('tunnel_proxies.field_outlet_placeholder')}
                  </NativeSelectOption>
                  {outletCandidates.map((st) => (
                    <NativeSelectOption key={st.id} value={st.id}>
                      {st.name} ({st.runtime})
                    </NativeSelectOption>
                  ))}
                </NativeSelect>
                {outletCandidates.length === 0 && (
                  <FieldDescription>{t('tunnel_proxies.field_outlet_empty')}</FieldDescription>
                )}
              </Field>

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Field>
                  <FieldLabel htmlFor="tunnel-proxy-listen-host">
                    {t('tunnel_proxies.field_listen_host')}
                  </FieldLabel>
                  <Input
                    id="tunnel-proxy-listen-host"
                    size="sm"
                    className="font-mono"
                    data-testid="tunnel-proxy-listen-host-input"
                    aria-invalid={!listenHostValid || undefined}
                    value={form.listen_host}
                    onChange={(e) => setForm((prev) => ({ ...prev, listen_host: e.target.value }))}
                  />
                  {!listenHostValid ? (
                    <FieldError data-testid="tunnel-proxy-listen-host-error">
                      {t('tunnel_proxies.field_listen_host_error')}
                    </FieldError>
                  ) : (
                    <FieldDescription>
                      {t('tunnel_proxies.field_listen_host_hint')}
                    </FieldDescription>
                  )}
                </Field>

                <Field>
                  <FieldLabel htmlFor="tunnel-proxy-listen-port">
                    {t('tunnel_proxies.field_listen_port')}
                  </FieldLabel>
                  <Input
                    id="tunnel-proxy-listen-port"
                    size="sm"
                    type="number"
                    min={0}
                    max={65535}
                    className="font-mono"
                    data-testid="tunnel-proxy-listen-port-input"
                    aria-invalid={!listenPortValid || undefined}
                    value={form.listen_port}
                    onChange={(e) => setForm((prev) => ({ ...prev, listen_port: e.target.value }))}
                  />
                  {!listenPortValid ? (
                    <FieldError data-testid="tunnel-proxy-listen-port-error">
                      {t('tunnel_proxies.field_listen_port_error')}
                    </FieldError>
                  ) : (
                    <FieldDescription>
                      {t('tunnel_proxies.field_listen_port_hint')}
                    </FieldDescription>
                  )}
                </Field>
              </div>

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
                <Field>
                  <FieldLabel htmlFor="tunnel-proxy-connect-timeout">
                    {t('tunnel_proxies.field_connect_timeout')}
                  </FieldLabel>
                  <Input
                    id="tunnel-proxy-connect-timeout"
                    size="sm"
                    type="number"
                    min={1000}
                    max={120000}
                    className="font-mono"
                    value={form.connect_timeout_ms}
                    onChange={(e) =>
                      setForm((prev) => ({ ...prev, connect_timeout_ms: e.target.value }))
                    }
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="tunnel-proxy-idle-timeout">
                    {t('tunnel_proxies.field_idle_timeout')}
                  </FieldLabel>
                  <Input
                    id="tunnel-proxy-idle-timeout"
                    size="sm"
                    type="number"
                    min={10000}
                    max={3600000}
                    className="font-mono"
                    value={form.idle_timeout_ms}
                    onChange={(e) =>
                      setForm((prev) => ({ ...prev, idle_timeout_ms: e.target.value }))
                    }
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="tunnel-proxy-max-streams">
                    {t('tunnel_proxies.field_max_streams')}
                  </FieldLabel>
                  <Input
                    id="tunnel-proxy-max-streams"
                    size="sm"
                    type="number"
                    min={1}
                    max={4096}
                    className="font-mono"
                    value={form.max_concurrent_streams}
                    onChange={(e) =>
                      setForm((prev) => ({ ...prev, max_concurrent_streams: e.target.value }))
                    }
                  />
                </Field>
              </div>

              <Field orientation="horizontal">
                <Checkbox
                  id="tunnel-proxy-auto-start"
                  data-testid="tunnel-proxy-auto-start-checkbox"
                  checked={form.auto_start}
                  onCheckedChange={(checked) =>
                    setForm((prev) => ({ ...prev, auto_start: checked }))
                  }
                />
                <FieldLabel htmlFor="tunnel-proxy-auto-start" className="font-normal">
                  {t('tunnel_proxies.field_auto_start')}
                </FieldLabel>
              </Field>
            </FieldGroup>

            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={submitting}
                onClick={() => setModalOpen(false)}
              >
                {t('common.cancel')}
              </Button>
              <Button
                type="submit"
                size="sm"
                disabled={submitting || !listenHostValid || !listenPortValid}
                data-testid="tunnel-proxy-submit-btn"
              >
                {submitting && <Spinner data-icon="inline-start" />}
                {editingProxy ? t('common.save') : t('common.create')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Delete local proxy confirmation */}
      <AlertDialog
        open={Boolean(deleteTarget)}
        onOpenChange={(nextOpen) => {
          if (!nextOpen && !deleting) setDeleteTarget(null);
        }}
      >
        <AlertDialogContent data-testid="delete-tunnel-proxy-modal">
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t('tunnel_proxies.delete_title', { name: deleteTarget?.name || '' })}
            </AlertDialogTitle>
            <AlertDialogDescription>{t('tunnel_proxies.delete_desc')}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deleting}>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={deleting}
              data-testid="confirm-delete-tunnel-proxy-btn"
              onClick={(e) => {
                e.preventDefault();
                void handleConfirmDelete();
              }}
            >
              {deleting && <Spinner data-icon="inline-start" />}
              {t('common.delete')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
};
