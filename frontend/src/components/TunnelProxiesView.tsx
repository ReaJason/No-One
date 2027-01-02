import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Activity01Icon,
  AlertCircleIcon,
  ArrowDown01Icon,
  ArrowRight01Icon,
  Copy01Icon,
  Delete02Icon,
  PencilEdit01Icon,
  PlayIcon,
  PlusSignIcon,
  RefreshIcon,
  Route01Icon,
  Settings01Icon,
  StopIcon,
} from '@hugeicons/core-free-icons';

import { api, classifyError, formatErrorHint, formatErrorInline } from '@/api';
import { formatBytes } from '@/components/diagnostics/formatters';
import { EmptyState } from '@/components/empty/EmptyState';
import { FailedState } from '@/components/empty/FailedState';
import { copyText } from '@/lib/clipboard';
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
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible';
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
  InputGroupText,
} from '@/components/ui/input-group';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { ScrollArea } from '@/components/ui/scroll-area';
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet';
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
import { ToolPageHeader } from '@/components/ui/tool-page-header';
import { DisabledTooltipWrapper } from '@/components/ui/tooltip';
import { useI18n } from '@/lib/i18n';
import {
  DEFAULT_TUNNEL_SETTINGS,
  formatCipherSuiteLabel,
  formatListenAddress,
  isTunnelCapableRuntime,
  isValidLoopbackListenHost,
  isValidTunnelListenHost,
  msToSecondsDraft,
  parseAllowedListenHostsInput,
  secondsToMs,
  supportsSiteProxyOutlet,
  validateIntegerRange,
  validateTunnelProxyCredentialsDraft,
} from '@/lib/site/siteProxy';
import type {
  ReverseTunnelInput,
  ReverseTunnelStatus,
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
  auto_assign_port: boolean;
  listen_port: string;
  auto_start: boolean;
  generate_auth: boolean;
  proxy_username: string;
  proxy_password: string;
  connect_timeout_s: string;
  idle_timeout_s: string;
  max_concurrent_streams: string;
}

interface TunnelSettingsDraft {
  default_connect_timeout_s: string;
  default_idle_timeout_s: string;
  max_hop_depth: string;
  global_max_streams: string;
  drain_timeout_s: string;
  auto_upgrade_site_proxy: boolean;
  allowed_listen_hosts: string;
}

interface ReverseFormState {
  name: string;
  site_id: string;
  remote_bind_host: string;
  remote_bind_port: string;
  local_target_host: string;
  local_target_port: string;
  enabled: boolean;
}

const SETTING_BOUNDS = {
  default_connect_timeout_s: { min: 1, max: 120 },
  default_idle_timeout_s: { min: 10, max: 3600 },
  max_hop_depth: { min: 1, max: 8 },
  global_max_streams: { min: 16, max: 4096 },
  drain_timeout_s: { min: 1, max: 120 },
} as const;

const PROXY_FIELD_BOUNDS = {
  listen_port: { min: 1, max: 65535 },
  connect_timeout_s: { min: 1, max: 120 },
  idle_timeout_s: { min: 10, max: 3600 },
  max_concurrent_streams: { min: 1, max: 4096 },
} as const;

function settingsToDraft(s: TunnelSettings): TunnelSettingsDraft {
  return {
    default_connect_timeout_s: msToSecondsDraft(s.default_connect_timeout_ms),
    default_idle_timeout_s: msToSecondsDraft(s.default_idle_timeout_ms),
    max_hop_depth: String(s.max_hop_depth),
    global_max_streams: String(s.global_max_streams),
    drain_timeout_s: msToSecondsDraft(s.drain_timeout_ms),
    auto_upgrade_site_proxy: s.auto_upgrade_site_proxy,
    allowed_listen_hosts: (s.allowed_listen_hosts ?? []).join(', '),
  };
}

function defaultProxyForm(
  outletSiteId = '',
  settings: TunnelSettings = DEFAULT_TUNNEL_SETTINGS
): ProxyFormState {
  return {
    name: '',
    outlet_site_id: outletSiteId,
    listen_host: '127.0.0.1',
    auto_assign_port: true,
    listen_port: '1080',
    auto_start: false,
    generate_auth: false,
    proxy_username: '',
    proxy_password: '',
    connect_timeout_s: msToSecondsDraft(settings.default_connect_timeout_ms || 15000),
    idle_timeout_s: msToSecondsDraft(settings.default_idle_timeout_ms || 300000),
    max_concurrent_streams: '64',
  };
}

export const TunnelProxiesView: React.FC<Props> = ({ sites }) => {
  const { t, locale } = useI18n();

  const [loading, setLoading] = useState(true);
  const [loadErrorRaw, setLoadErrorRaw] = useState<unknown>(null);
  const [proxies, setProxies] = useState<TunnelProxyConfig[]>([]);
  const [metrics, setMetrics] = useState<TunnelMetricsSnapshot>({ by_site: [], by_proxy: [] });
  const [savedSettings, setSavedSettings] = useState<TunnelSettings>(DEFAULT_TUNNEL_SETTINGS);
  const [settingsDraft, setSettingsDraft] = useState<TunnelSettingsDraft>(() =>
    settingsToDraft(DEFAULT_TUNNEL_SETTINGS)
  );
  const [settingsSaving, setSettingsSaving] = useState(false);
  const [settingsError, setSettingsError] = useState('');
  const [settingsDrawerOpen, setSettingsDrawerOpen] = useState(false);

  const [modalOpen, setModalOpen] = useState(false);
  const [advancedOverridesOpen, setAdvancedOverridesOpen] = useState(false);
  const [editingProxy, setEditingProxy] = useState<TunnelProxyConfig | null>(null);
  const [form, setForm] = useState<ProxyFormState>(() => defaultProxyForm());
  const [formError, setFormError] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [busyProxyIds, setBusyProxyIds] = useState<Set<string>>(() => new Set());
  const busyProxyIdsRef = useRef<Set<string>>(new Set());
  const refreshSeqRef = useRef(0);
  const [deleteTarget, setDeleteTarget] = useState<TunnelProxyConfig | null>(null);
  const [deleting, setDeleting] = useState(false);

  const [reverseTunnels, setReverseTunnels] = useState<ReverseTunnelStatus[]>([]);
  const [reverseModalOpen, setReverseModalOpen] = useState(false);
  const [reverseForm, setReverseForm] = useState<ReverseFormState>(() => ({
    name: '',
    site_id: '',
    remote_bind_host: '0.0.0.0',
    remote_bind_port: '0',
    local_target_host: '127.0.0.1',
    local_target_port: '8080',
    enabled: true,
  }));
  const [reverseFormError, setReverseFormError] = useState('');
  const [reverseSubmitting, setReverseSubmitting] = useState(false);
  const [busyReverseIds, setBusyReverseIds] = useState<Set<string>>(() => new Set());
  const busyReverseIdsRef = useRef<Set<string>>(new Set());
  const localeRef = useRef(locale);
  localeRef.current = locale;
  const [deleteReverseTarget, setDeleteReverseTarget] = useState<ReverseTunnelStatus | null>(null);
  const [deletingReverse, setDeletingReverse] = useState(false);

  const outletCandidates = useMemo(
    () => sites.filter((site) => supportsSiteProxyOutlet(site)),
    [sites]
  );

  const unsupportedStatelessSites = useMemo(
    () =>
      sites.filter(
        (site) =>
          !site.archived_at &&
          site.credential_bound &&
          Boolean(site.endpoint?.trim()) &&
          !isTunnelCapableRuntime(site.runtime)
      ),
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
      let reverseError: unknown = null;
      const [proxyList, loadedMetrics, loadedSettings, reverseList] = await Promise.all([
        api.listTunnelProxies(),
        api.getTunnelMetrics(),
        includeSettings ? api.getTunnelSettings() : Promise.resolve(null),
        api.listReverseTunnels().catch((err: unknown) => {
          reverseError = err;
          return null;
        }),
      ]);
      if (seq !== refreshSeqRef.current) return;
      setProxies(proxyList);
      setMetrics(loadedMetrics);
      if (reverseList !== null) {
        setReverseTunnels(reverseList);
      } else if (reverseError !== null) {
        pushToast(formatErrorHint(reverseError, localeRef.current), 'error', 4500);
      }
      if (loadedSettings) {
        setSavedSettings(loadedSettings);
        setSettingsDraft(settingsToDraft(loadedSettings));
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

  const openReverseCreateModal = () => {
    setReverseForm({
      name: '',
      site_id: outletCandidates[0]?.id || '',
      remote_bind_host: '0.0.0.0',
      remote_bind_port: '0',
      local_target_host: '127.0.0.1',
      local_target_port: '8080',
      enabled: true,
    });
    setReverseFormError('');
    setReverseModalOpen(true);
  };

  const handleSubmitReverseTunnel = async (e: React.FormEvent) => {
    e.preventDefault();
    setReverseFormError('');
    const remotePortRaw = reverseForm.remote_bind_port.trim();
    const localPortRaw = reverseForm.local_target_port.trim();
    if (!reverseForm.name.trim()) {
      setReverseFormError(t('tunnel_proxies.reverse_name_required'));
      return;
    }
    if (!reverseForm.site_id.trim()) {
      setReverseFormError(t('tunnel_proxies.reverse_site_required'));
      return;
    }
    if (!/^\d+$/.test(remotePortRaw)) {
      setReverseFormError(t('tunnel_proxies.reverse_remote_port_error'));
      return;
    }
    const remotePort = Number.parseInt(remotePortRaw, 10);
    if (!Number.isFinite(remotePort) || remotePort < 0 || remotePort > 65535) {
      setReverseFormError(t('tunnel_proxies.reverse_remote_port_error'));
      return;
    }
    if (!reverseForm.local_target_host.trim()) {
      setReverseFormError(t('tunnel_proxies.reverse_local_host_required'));
      return;
    }
    if (!/^\d+$/.test(localPortRaw)) {
      setReverseFormError(t('tunnel_proxies.reverse_local_port_error'));
      return;
    }
    const localPort = Number.parseInt(localPortRaw, 10);
    if (!Number.isFinite(localPort) || localPort < 1 || localPort > 65535) {
      setReverseFormError(t('tunnel_proxies.reverse_local_port_error'));
      return;
    }
    setReverseSubmitting(true);
    try {
      const payload: ReverseTunnelInput = {
        name: reverseForm.name.trim(),
        site_id: reverseForm.site_id.trim(),
        remote_bind_host: reverseForm.remote_bind_host.trim() || '0.0.0.0',
        remote_bind_port: remotePort,
        local_target_host: reverseForm.local_target_host.trim(),
        local_target_port: localPort,
        enabled: reverseForm.enabled,
      };
      const created = await api.createReverseTunnel(payload);
      setReverseModalOpen(false);
      pushToast(t('tunnel_proxies.reverse_toast_created', { name: created.name }), 'success');
      await refreshAll(false, false);
    } catch (err) {
      setReverseFormError(formatErrorHint(err, locale));
    } finally {
      setReverseSubmitting(false);
    }
  };

  const handleToggleReverseRunning = async (rule: ReverseTunnelStatus) => {
    if (busyReverseIdsRef.current.has(rule.id)) return;
    busyReverseIdsRef.current.add(rule.id);
    setBusyReverseIds(new Set(busyReverseIdsRef.current));
    try {
      if (rule.running) {
        await api.stopReverseTunnel(rule.id);
        pushToast(t('tunnel_proxies.reverse_toast_stopped', { name: rule.name }), 'success');
      } else {
        await api.startReverseTunnel(rule.id);
        pushToast(t('tunnel_proxies.reverse_toast_started', { name: rule.name }), 'success');
      }
      await refreshAll(false, false);
    } catch (err) {
      pushToast(formatErrorHint(err, locale), 'error', 4500);
    } finally {
      busyReverseIdsRef.current.delete(rule.id);
      setBusyReverseIds(new Set(busyReverseIdsRef.current));
    }
  };

  const handleConfirmDeleteReverse = async () => {
    if (!deleteReverseTarget) return;
    setDeletingReverse(true);
    try {
      await api.deleteReverseTunnel(deleteReverseTarget.id);
      pushToast(
        t('tunnel_proxies.reverse_toast_deleted', { name: deleteReverseTarget.name }),
        'success'
      );
      setDeleteReverseTarget(null);
      await refreshAll(false, false);
    } catch (err) {
      pushToast(formatErrorHint(err, locale), 'error', 4500);
    } finally {
      setDeletingReverse(false);
    }
  };

  const openCreateModal = () => {
    setEditingProxy(null);
    setForm(defaultProxyForm(outletCandidates[0]?.id || '', savedSettings));
    setAdvancedOverridesOpen(false);
    setFormError('');
    setModalOpen(true);
  };

  const openEditModal = (proxy: TunnelProxyConfig) => {
    setEditingProxy(proxy);
    setForm({
      name: proxy.name,
      outlet_site_id: proxy.outlet_site_id,
      listen_host: proxy.listen_host,
      auto_assign_port: proxy.listen_port === 0,
      listen_port: proxy.listen_port === 0 ? '1080' : String(proxy.listen_port),
      auto_start: proxy.auto_start,
      generate_auth: false,
      proxy_username: proxy.proxy_username ?? '',
      proxy_password: proxy.proxy_password ?? '',
      connect_timeout_s: msToSecondsDraft(proxy.connect_timeout_ms),
      idle_timeout_s: msToSecondsDraft(proxy.idle_timeout_ms),
      max_concurrent_streams: String(proxy.max_concurrent_streams),
    });
    setAdvancedOverridesOpen(false);
    setFormError('');
    setModalOpen(true);
  };

  const allowedListenHosts = useMemo(
    () => savedSettings.allowed_listen_hosts ?? [],
    [savedSettings.allowed_listen_hosts]
  );
  const listenHostValid = isValidTunnelListenHost(form.listen_host, allowedListenHosts);
  const isNonLoopbackListenHost =
    form.listen_host.trim() !== '' && !isValidLoopbackListenHost(form.listen_host);
  const hasExplicitProxyCreds = form.proxy_username.trim() !== '' || form.proxy_password !== '';
  const proxyCredsValid = validateTunnelProxyCredentialsDraft(
    form.proxy_username,
    form.proxy_password
  );
  const effectiveGenerateAuth =
    form.generate_auth || (isNonLoopbackListenHost && !hasExplicitProxyCreds);
  const manualPortValidation = validateIntegerRange(
    form.listen_port,
    PROXY_FIELD_BOUNDS.listen_port.min,
    PROXY_FIELD_BOUNDS.listen_port.max
  );
  const listenPortValid = form.auto_assign_port || manualPortValidation.valid;
  const proxyConnectTimeoutValidation = validateIntegerRange(
    form.connect_timeout_s,
    PROXY_FIELD_BOUNDS.connect_timeout_s.min,
    PROXY_FIELD_BOUNDS.connect_timeout_s.max
  );
  const proxyIdleTimeoutValidation = validateIntegerRange(
    form.idle_timeout_s,
    PROXY_FIELD_BOUNDS.idle_timeout_s.min,
    PROXY_FIELD_BOUNDS.idle_timeout_s.max
  );
  const proxyMaxStreamsValidation = validateIntegerRange(
    form.max_concurrent_streams,
    PROXY_FIELD_BOUNDS.max_concurrent_streams.min,
    PROXY_FIELD_BOUNDS.max_concurrent_streams.max
  );
  const hasProxyAdvancedError =
    !proxyConnectTimeoutValidation.valid ||
    !proxyIdleTimeoutValidation.valid ||
    !proxyMaxStreamsValidation.valid;
  const hasProxyValidationError =
    !listenHostValid || !listenPortValid || !proxyCredsValid || hasProxyAdvancedError;

  const handleCopyProxyUrl = async (rawUrl: string) => {
    const ok = await copyText(rawUrl);
    if (ok) {
      pushToast(t('tunnel_proxies.toast_copied_url'), 'success');
    }
  };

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
      setFormError(
        allowedListenHosts.length > 0
          ? t('tunnel_proxies.field_listen_host_allowed_error')
          : t('tunnel_proxies.field_listen_host_error')
      );
      return;
    }
    if (!listenPortValid) {
      setFormError(t('tunnel_proxies.field_listen_port_error'));
      return;
    }
    if (!proxyCredsValid) {
      setFormError(t('tunnel_proxies.field_proxy_auth_pair_error'));
      return;
    }
    if (
      !proxyConnectTimeoutValidation.valid ||
      !proxyIdleTimeoutValidation.valid ||
      !proxyMaxStreamsValidation.valid ||
      proxyConnectTimeoutValidation.value === null ||
      proxyIdleTimeoutValidation.value === null ||
      proxyMaxStreamsValidation.value === null
    ) {
      setAdvancedOverridesOpen(true);
      setFormError(t('tunnel_proxies.settings_range_error'));
      return;
    }

    const resolvedPort = form.auto_assign_port ? 0 : (manualPortValidation.value ?? 0);
    const trimmedProxyUsername = form.proxy_username.trim();

    const payload: TunnelProxyInput = {
      name: form.name.trim(),
      outlet_site_id: form.outlet_site_id.trim(),
      listen_host: form.listen_host.trim(),
      listen_port: resolvedPort,
      auto_start: form.auto_start,
      connect_timeout_ms: secondsToMs(proxyConnectTimeoutValidation.value),
      idle_timeout_ms: secondsToMs(proxyIdleTimeoutValidation.value),
      max_concurrent_streams: proxyMaxStreamsValidation.value,
      generate_auth: effectiveGenerateAuth,
      ...(trimmedProxyUsername
        ? {
            proxy_username: trimmedProxyUsername,
            proxy_password: form.proxy_password,
          }
        : {}),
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

  const allowedListenHostsValidation = useMemo(
    () => parseAllowedListenHostsInput(settingsDraft.allowed_listen_hosts),
    [settingsDraft.allowed_listen_hosts]
  );

  const isSettingsDirty = useMemo(() => {
    const savedHostsKey = (savedSettings.allowed_listen_hosts ?? []).join(',');
    const draftHostsKey = allowedListenHostsValidation.valid
      ? allowedListenHostsValidation.hosts.join(',')
      : settingsDraft.allowed_listen_hosts.trim();
    return (
      settingsDraft.default_connect_timeout_s.trim() !==
        msToSecondsDraft(savedSettings.default_connect_timeout_ms) ||
      settingsDraft.default_idle_timeout_s.trim() !==
        msToSecondsDraft(savedSettings.default_idle_timeout_ms) ||
      settingsDraft.max_hop_depth.trim() !== String(savedSettings.max_hop_depth) ||
      settingsDraft.global_max_streams.trim() !== String(savedSettings.global_max_streams) ||
      settingsDraft.drain_timeout_s.trim() !== msToSecondsDraft(savedSettings.drain_timeout_ms) ||
      settingsDraft.auto_upgrade_site_proxy !== savedSettings.auto_upgrade_site_proxy ||
      draftHostsKey !== savedHostsKey
    );
  }, [settingsDraft, savedSettings, allowedListenHostsValidation]);

  const isSettingsAtDefaults = useMemo(() => {
    return (
      settingsDraft.default_connect_timeout_s.trim() ===
        msToSecondsDraft(DEFAULT_TUNNEL_SETTINGS.default_connect_timeout_ms) &&
      settingsDraft.default_idle_timeout_s.trim() ===
        msToSecondsDraft(DEFAULT_TUNNEL_SETTINGS.default_idle_timeout_ms) &&
      settingsDraft.max_hop_depth.trim() === String(DEFAULT_TUNNEL_SETTINGS.max_hop_depth) &&
      settingsDraft.global_max_streams.trim() ===
        String(DEFAULT_TUNNEL_SETTINGS.global_max_streams) &&
      settingsDraft.drain_timeout_s.trim() ===
        msToSecondsDraft(DEFAULT_TUNNEL_SETTINGS.drain_timeout_ms) &&
      settingsDraft.auto_upgrade_site_proxy === DEFAULT_TUNNEL_SETTINGS.auto_upgrade_site_proxy &&
      settingsDraft.allowed_listen_hosts.trim() === ''
    );
  }, [settingsDraft]);

  const settingConnectValidation = validateIntegerRange(
    settingsDraft.default_connect_timeout_s,
    SETTING_BOUNDS.default_connect_timeout_s.min,
    SETTING_BOUNDS.default_connect_timeout_s.max
  );
  const settingIdleValidation = validateIntegerRange(
    settingsDraft.default_idle_timeout_s,
    SETTING_BOUNDS.default_idle_timeout_s.min,
    SETTING_BOUNDS.default_idle_timeout_s.max
  );
  const settingDrainValidation = validateIntegerRange(
    settingsDraft.drain_timeout_s,
    SETTING_BOUNDS.drain_timeout_s.min,
    SETTING_BOUNDS.drain_timeout_s.max
  );
  const settingMaxHopValidation = validateIntegerRange(
    settingsDraft.max_hop_depth,
    SETTING_BOUNDS.max_hop_depth.min,
    SETTING_BOUNDS.max_hop_depth.max
  );
  const settingGlobalStreamsValidation = validateIntegerRange(
    settingsDraft.global_max_streams,
    SETTING_BOUNDS.global_max_streams.min,
    SETTING_BOUNDS.global_max_streams.max
  );
  const hasSettingsValidationError =
    !settingConnectValidation.valid ||
    !settingIdleValidation.valid ||
    !settingDrainValidation.valid ||
    !settingMaxHopValidation.valid ||
    !settingGlobalStreamsValidation.valid ||
    !allowedListenHostsValidation.valid;

  const handleResetSettingsDefaults = () => {
    setSettingsError('');
    setSettingsDraft(settingsToDraft(DEFAULT_TUNNEL_SETTINGS));
  };

  const handleSaveSettings = async (e: React.FormEvent) => {
    e.preventDefault();
    setSettingsError('');
    if (!allowedListenHostsValidation.valid) {
      setSettingsError(
        t('tunnel_proxies.setting_allowed_listen_hosts_error', {
          ip: allowedListenHostsValidation.invalidEntry ?? '',
        })
      );
      return;
    }
    if (
      !settingConnectValidation.valid ||
      !settingIdleValidation.valid ||
      !settingDrainValidation.valid ||
      !settingMaxHopValidation.valid ||
      !settingGlobalStreamsValidation.valid ||
      settingConnectValidation.value === null ||
      settingIdleValidation.value === null ||
      settingDrainValidation.value === null ||
      settingMaxHopValidation.value === null ||
      settingGlobalStreamsValidation.value === null
    ) {
      setSettingsError(t('tunnel_proxies.settings_range_error'));
      return;
    }

    const nextSettings: TunnelSettings = {
      default_connect_timeout_ms: secondsToMs(settingConnectValidation.value),
      default_idle_timeout_ms: secondsToMs(settingIdleValidation.value),
      max_hop_depth: settingMaxHopValidation.value,
      global_max_streams: settingGlobalStreamsValidation.value,
      drain_timeout_ms: secondsToMs(settingDrainValidation.value),
      auto_upgrade_site_proxy: settingsDraft.auto_upgrade_site_proxy,
      allowed_listen_hosts: allowedListenHostsValidation.hosts,
    };

    setSettingsSaving(true);
    try {
      const updated = await api.updateTunnelSettings(nextSettings);
      setSavedSettings(updated);
      setSettingsDraft(settingsToDraft(updated));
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
            <Skeleton key={idx} className="h-24 w-full rounded-xl" />
          ))}
        </div>
        <Skeleton className="h-64 w-full rounded-xl" />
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
      <ToolPageHeader
        icon={Route01Icon}
        title={t('tunnel_proxies.title')}
        actions={
          <>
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
              variant="outline"
              data-testid="tunnel-proxies-settings-btn"
              onClick={() => setSettingsDrawerOpen(true)}
            >
              <HugeiconsIcon icon={Settings01Icon} strokeWidth={2} data-icon="inline-start" />
              {t('tunnel_proxies.settings_btn')}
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
          </>
        }
      />

      {/* Live metrics KPI cards */}
      <div
        className="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-4"
        data-testid="tunnel-metrics-summary"
      >
        <div className="flex flex-col gap-2 rounded-xl border border-border bg-card p-4">
          <span className="text-xs text-muted-foreground">
            {t('tunnel_proxies.metrics_running')}
          </span>
          <span className="font-heading text-xl font-semibold tabular-nums text-foreground">
            {summary.runningCount} / {proxies.length}
          </span>
        </div>
        <div className="flex flex-col gap-2 rounded-xl border border-border bg-card p-4">
          <span className="text-xs text-muted-foreground">
            {t('tunnel_proxies.metrics_active_streams')}
          </span>
          <span className="font-heading text-xl font-semibold tabular-nums text-foreground">
            {summary.activeStreams}
          </span>
        </div>
        <div className="flex flex-col gap-2 rounded-xl border border-border bg-card p-4">
          <span className="text-xs text-muted-foreground">{t('tunnel_proxies.metrics_dials')}</span>
          <span className="font-heading text-xl font-semibold tabular-nums text-foreground">
            {summary.totalDials} ({summary.failedDials})
          </span>
        </div>
        <div className="flex flex-col gap-2 rounded-xl border border-border bg-card p-4">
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
        <div className="rounded-xl border border-dashed border-border bg-card p-6">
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
                className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4"
              >
                <div className="flex flex-wrap items-center justify-between gap-3">
                  <div className="flex min-w-0 flex-wrap items-center gap-2">
                    <span className="truncate font-heading text-sm font-semibold text-foreground">
                      {proxy.name}
                    </span>
                    <Badge
                      variant={proxy.running ? 'success' : 'secondary'}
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
                    <Badge
                      variant="info"
                      className="font-mono text-3xs"
                      data-testid={`tunnel-proxy-socks-caps-${proxy.id}`}
                    >
                      <span>{t('tunnel_proxies.socks5_caps_badge')}</span>
                    </Badge>
                    {proxy.proxy_username && (
                      <Badge variant="outline" data-testid={`tunnel-proxy-auth-badge-${proxy.id}`}>
                        <span>{t('tunnel_proxies.auth_badge')}</span>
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
                    <span className="text-2xs text-muted-foreground">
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
                    <span className="text-2xs text-muted-foreground">
                      {t('tunnel_proxies.outlet_label')}
                    </span>
                    <span className="truncate font-medium text-foreground">
                      {outlet?.name || proxy.outlet_site_id}
                    </span>
                  </div>
                  <div className="flex flex-col gap-1">
                    <span className="text-2xs text-muted-foreground">
                      {t('tunnel_proxies.streams_label')}
                    </span>
                    <span className="font-mono tabular-nums text-foreground">
                      {activeStreams} / {proxy.max_concurrent_streams}
                    </span>
                  </div>
                  <div className="flex flex-col gap-1">
                    <span className="text-2xs text-muted-foreground">
                      {t('tunnel_proxies.dials_label')}
                    </span>
                    <span className="font-mono tabular-nums text-foreground">
                      {totalDials} / {failedDials}
                    </span>
                  </div>
                  <div className="flex flex-col gap-1">
                    <span className="text-2xs text-muted-foreground">
                      {t('tunnel_proxies.traffic_label')}
                    </span>
                    <span className="font-mono tabular-nums text-foreground">
                      {formatBytes(bytesIn)} / {formatBytes(bytesOut)}
                    </span>
                  </div>
                </div>

                {(proxy.socks5_url || proxy.http_proxy_url || proxy.proxy_username) && (
                  <div
                    className="flex flex-col gap-2 rounded-lg border border-border/70 bg-muted/20 p-3 text-xs"
                    data-testid={`tunnel-proxy-urls-${proxy.id}`}
                  >
                    {proxy.socks5_url && (
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2">
                          <span className="shrink-0 text-2xs text-muted-foreground">
                            {t('tunnel_proxies.socks5_url_label')}
                          </span>
                          <code
                            className="font-mono text-foreground break-all select-text"
                            data-testid={`tunnel-proxy-socks5-url-${proxy.id}`}
                          >
                            {proxy.socks5_url}
                          </code>
                        </div>
                        <Button
                          type="button"
                          size="xs"
                          variant="ghost"
                          data-testid={`tunnel-proxy-copy-socks5-${proxy.id}`}
                          onClick={() => void handleCopyProxyUrl(proxy.socks5_url!)}
                        >
                          <HugeiconsIcon
                            icon={Copy01Icon}
                            strokeWidth={2}
                            data-icon="inline-start"
                          />
                          {t('tunnel_proxies.copy_socks5_btn')}
                        </Button>
                      </div>
                    )}
                    {proxy.http_proxy_url && (
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2">
                          <span className="shrink-0 text-2xs text-muted-foreground">
                            {t('tunnel_proxies.http_proxy_url_label')}
                          </span>
                          <code
                            className="font-mono text-foreground break-all select-text"
                            data-testid={`tunnel-proxy-http-url-${proxy.id}`}
                          >
                            {proxy.http_proxy_url}
                          </code>
                        </div>
                        <Button
                          type="button"
                          size="xs"
                          variant="ghost"
                          data-testid={`tunnel-proxy-copy-http-${proxy.id}`}
                          onClick={() => void handleCopyProxyUrl(proxy.http_proxy_url!)}
                        >
                          <HugeiconsIcon
                            icon={Copy01Icon}
                            strokeWidth={2}
                            data-icon="inline-start"
                          />
                          {t('tunnel_proxies.copy_http_btn')}
                        </Button>
                      </div>
                    )}
                    {!proxy.socks5_url && proxy.proxy_username && (
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="shrink-0 text-2xs text-muted-foreground">
                          {t('tunnel_proxies.credentials_label')}
                        </span>
                        <code
                          className="font-mono text-foreground break-all select-text"
                          data-testid={`tunnel-proxy-credentials-${proxy.id}`}
                        >
                          {`${proxy.proxy_username}:${proxy.proxy_password ?? ''}`}
                        </code>
                      </div>
                    )}
                  </div>
                )}

                {proxy.last_error && (
                  <Alert variant="destructive">
                    <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                    <AlertDescription className="flex flex-col gap-1 text-xs">
                      <span className="font-medium">
                        {formatErrorInline(classifyError(proxy.last_error, locale), locale)}
                      </span>
                      <span className="font-mono text-2xs wrap-anywhere opacity-90 select-text">
                        {proxy.last_error}
                      </span>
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
        className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4"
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

      {/* Reverse Port Forward section */}
      <section
        className="flex flex-col gap-3 rounded-3xl border border-border bg-card p-4"
        data-testid="reverse-tunnels-section"
      >
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2 text-xs font-semibold text-foreground">
            <HugeiconsIcon icon={Route01Icon} strokeWidth={2} className="size-4 text-primary" />
            <span>{t('tunnel_proxies.reverse_title')}</span>
          </div>
          <Button
            type="button"
            size="sm"
            data-testid="reverse-tunnels-create-btn"
            onClick={openReverseCreateModal}
          >
            <HugeiconsIcon icon={PlusSignIcon} strokeWidth={2} data-icon="inline-start" />
            <span>{t('tunnel_proxies.reverse_create_btn')}</span>
          </Button>
        </div>

        {reverseTunnels.length === 0 ? (
          <p className="text-xs text-muted-foreground">{t('tunnel_proxies.reverse_empty')}</p>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t('tunnel_proxies.reverse_col_name')}</TableHead>
                <TableHead>{t('tunnel_proxies.reverse_col_site')}</TableHead>
                <TableHead>{t('tunnel_proxies.reverse_col_remote_bind')}</TableHead>
                <TableHead>{t('tunnel_proxies.reverse_col_local_target')}</TableHead>
                <TableHead>{t('tunnel_proxies.reverse_col_stats')}</TableHead>
                <TableHead>{t('tunnel_proxies.reverse_col_status')}</TableHead>
                <TableHead>{t('sites.col_actions')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {reverseTunnels.map((rule) => {
                const targetSite = siteById.get(rule.site_id);
                const activeRemotePort =
                  rule.running && rule.bound_port ? rule.bound_port : rule.remote_bind_port;
                const ruleBusy = busyReverseIds.has(rule.id);
                return (
                  <TableRow key={rule.id} data-testid={`reverse-tunnel-row-${rule.id}`}>
                    <TableCell className="font-medium">{rule.name}</TableCell>
                    <TableCell className="text-xs">{targetSite?.name || rule.site_id}</TableCell>
                    <TableCell className="font-mono text-xs">
                      {formatListenAddress(rule.remote_bind_host || '0.0.0.0', activeRemotePort)}
                    </TableCell>
                    <TableCell className="font-mono text-xs">
                      {formatListenAddress(rule.local_target_host, rule.local_target_port)}
                    </TableCell>
                    <TableCell className="font-mono text-xs tabular-nums">
                      {`${rule.active_conns} / ${rule.total_conns} · ${formatBytes(rule.bytes_in)} / ${formatBytes(rule.bytes_out)}`}
                    </TableCell>
                    <TableCell>
                      <div className="flex flex-col gap-1">
                        <Badge
                          variant={rule.running ? 'default' : 'secondary'}
                          data-testid={`reverse-tunnel-status-${rule.id}`}
                        >
                          <span>
                            {rule.running
                              ? t('tunnel_proxies.status_running')
                              : t('tunnel_proxies.status_stopped')}
                          </span>
                        </Badge>
                        {rule.last_error && (
                          <span className="font-mono text-3xs text-destructive">
                            {rule.last_error}
                          </span>
                        )}
                      </div>
                    </TableCell>
                    <TableCell>
                      <div className="flex items-center gap-1">
                        <Button
                          type="button"
                          size="xs"
                          variant={rule.running ? 'outline' : 'default'}
                          disabled={ruleBusy}
                          data-testid={`reverse-tunnel-toggle-${rule.id}`}
                          onClick={() => void handleToggleReverseRunning(rule)}
                        >
                          {ruleBusy ? (
                            <Spinner data-icon="inline-start" />
                          ) : (
                            <HugeiconsIcon
                              icon={rule.running ? StopIcon : PlayIcon}
                              strokeWidth={2}
                              data-icon="inline-start"
                            />
                          )}
                          <span>
                            {rule.running
                              ? t('tunnel_proxies.stop_btn')
                              : t('tunnel_proxies.start_btn')}
                          </span>
                        </Button>
                        <Button
                          type="button"
                          size="icon-xs"
                          variant="ghost"
                          aria-label={t('common.delete')}
                          disabled={ruleBusy}
                          data-testid={`reverse-tunnel-delete-${rule.id}`}
                          onClick={() => setDeleteReverseTarget(rule)}
                        >
                          <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} />
                        </Button>
                      </div>
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        )}
      </section>

      {/* Workspace tunnel_settings slide-over drawer */}
      <Sheet
        open={settingsDrawerOpen}
        onOpenChange={(nextOpen) => {
          if (!settingsSaving) setSettingsDrawerOpen(nextOpen);
        }}
      >
        <SheetContent
          side="right"
          className="w-full gap-0 p-0 sm:max-w-[420px]"
          data-testid="tunnel-settings-drawer"
        >
          <form
            onSubmit={(e) => void handleSaveSettings(e)}
            className="flex h-full min-h-0 flex-col"
            data-testid="tunnel-settings-section"
          >
            <SheetHeader className="shrink-0 border-b border-border px-6 py-4 pr-12">
              <div className="flex flex-wrap items-center gap-2">
                <SheetTitle>{t('tunnel_proxies.settings_title')}</SheetTitle>
                {isSettingsDirty && (
                  <Badge variant="warning" data-testid="tunnel-settings-unsaved-badge">
                    {t('common.unsaved_changes')}
                  </Badge>
                )}
              </div>
              <SheetDescription>{t('tunnel_proxies.settings_subtitle')}</SheetDescription>
            </SheetHeader>

            <ScrollArea className="min-h-0 flex-1">
              <div className="flex flex-col gap-6 px-6 py-4">
                {settingsError && (
                  <Alert variant="destructive" data-testid="tunnel-settings-error">
                    <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                    <AlertDescription>{settingsError}</AlertDescription>
                  </Alert>
                )}

                <Field>
                  <FieldLabel htmlFor="tunnel-setting-connect-timeout">
                    {t('tunnel_proxies.setting_connect_timeout')}
                  </FieldLabel>
                  <InputGroup size="default">
                    <InputGroupInput
                      id="tunnel-setting-connect-timeout"
                      type="number"
                      min={SETTING_BOUNDS.default_connect_timeout_s.min}
                      max={SETTING_BOUNDS.default_connect_timeout_s.max}
                      className="font-mono"
                      data-testid="tunnel-setting-connect-timeout"
                      aria-invalid={!settingConnectValidation.valid || undefined}
                      value={settingsDraft.default_connect_timeout_s}
                      onChange={(e) =>
                        setSettingsDraft((prev) => ({
                          ...prev,
                          default_connect_timeout_s: e.target.value,
                        }))
                      }
                    />
                    <InputGroupAddon align="inline-end">
                      <InputGroupText>s</InputGroupText>
                    </InputGroupAddon>
                  </InputGroup>
                  {!settingConnectValidation.valid ? (
                    <FieldError data-testid="tunnel-setting-connect-timeout-error">
                      {t('tunnel_proxies.range_seconds_error', {
                        min: SETTING_BOUNDS.default_connect_timeout_s.min,
                        max: SETTING_BOUNDS.default_connect_timeout_s.max,
                      })}
                    </FieldError>
                  ) : (
                    <FieldDescription>
                      {t('tunnel_proxies.range_seconds_hint', {
                        min: SETTING_BOUNDS.default_connect_timeout_s.min,
                        max: SETTING_BOUNDS.default_connect_timeout_s.max,
                      })}
                    </FieldDescription>
                  )}
                </Field>

                <Field>
                  <FieldLabel htmlFor="tunnel-setting-idle-timeout">
                    {t('tunnel_proxies.setting_idle_timeout')}
                  </FieldLabel>
                  <InputGroup size="default">
                    <InputGroupInput
                      id="tunnel-setting-idle-timeout"
                      type="number"
                      min={SETTING_BOUNDS.default_idle_timeout_s.min}
                      max={SETTING_BOUNDS.default_idle_timeout_s.max}
                      className="font-mono"
                      data-testid="tunnel-setting-idle-timeout"
                      aria-invalid={!settingIdleValidation.valid || undefined}
                      value={settingsDraft.default_idle_timeout_s}
                      onChange={(e) =>
                        setSettingsDraft((prev) => ({
                          ...prev,
                          default_idle_timeout_s: e.target.value,
                        }))
                      }
                    />
                    <InputGroupAddon align="inline-end">
                      <InputGroupText>s</InputGroupText>
                    </InputGroupAddon>
                  </InputGroup>
                  {!settingIdleValidation.valid ? (
                    <FieldError data-testid="tunnel-setting-idle-timeout-error">
                      {t('tunnel_proxies.range_seconds_error', {
                        min: SETTING_BOUNDS.default_idle_timeout_s.min,
                        max: SETTING_BOUNDS.default_idle_timeout_s.max,
                      })}
                    </FieldError>
                  ) : (
                    <FieldDescription>
                      {t('tunnel_proxies.range_seconds_hint', {
                        min: SETTING_BOUNDS.default_idle_timeout_s.min,
                        max: SETTING_BOUNDS.default_idle_timeout_s.max,
                      })}
                    </FieldDescription>
                  )}
                </Field>

                <Field>
                  <FieldLabel htmlFor="tunnel-setting-drain-timeout">
                    {t('tunnel_proxies.setting_drain_timeout')}
                  </FieldLabel>
                  <InputGroup size="default">
                    <InputGroupInput
                      id="tunnel-setting-drain-timeout"
                      type="number"
                      min={SETTING_BOUNDS.drain_timeout_s.min}
                      max={SETTING_BOUNDS.drain_timeout_s.max}
                      className="font-mono"
                      data-testid="tunnel-setting-drain-timeout"
                      aria-invalid={!settingDrainValidation.valid || undefined}
                      value={settingsDraft.drain_timeout_s}
                      onChange={(e) =>
                        setSettingsDraft((prev) => ({
                          ...prev,
                          drain_timeout_s: e.target.value,
                        }))
                      }
                    />
                    <InputGroupAddon align="inline-end">
                      <InputGroupText>s</InputGroupText>
                    </InputGroupAddon>
                  </InputGroup>
                  {!settingDrainValidation.valid ? (
                    <FieldError data-testid="tunnel-setting-drain-timeout-error">
                      {t('tunnel_proxies.range_seconds_error', {
                        min: SETTING_BOUNDS.drain_timeout_s.min,
                        max: SETTING_BOUNDS.drain_timeout_s.max,
                      })}
                    </FieldError>
                  ) : (
                    <FieldDescription>
                      {t('tunnel_proxies.range_seconds_hint', {
                        min: SETTING_BOUNDS.drain_timeout_s.min,
                        max: SETTING_BOUNDS.drain_timeout_s.max,
                      })}
                    </FieldDescription>
                  )}
                </Field>

                <Field>
                  <FieldLabel htmlFor="tunnel-setting-max-hop-depth">
                    {t('tunnel_proxies.setting_max_hop_depth')}
                  </FieldLabel>
                  <Input
                    id="tunnel-setting-max-hop-depth"
                    type="number"
                    min={SETTING_BOUNDS.max_hop_depth.min}
                    max={SETTING_BOUNDS.max_hop_depth.max}
                    className="font-mono"
                    data-testid="tunnel-setting-max-hop-depth"
                    aria-invalid={!settingMaxHopValidation.valid || undefined}
                    value={settingsDraft.max_hop_depth}
                    onChange={(e) =>
                      setSettingsDraft((prev) => ({
                        ...prev,
                        max_hop_depth: e.target.value,
                      }))
                    }
                  />
                  {!settingMaxHopValidation.valid ? (
                    <FieldError data-testid="tunnel-setting-max-hop-depth-error">
                      {t('tunnel_proxies.range_hops_error', {
                        min: SETTING_BOUNDS.max_hop_depth.min,
                        max: SETTING_BOUNDS.max_hop_depth.max,
                      })}
                    </FieldError>
                  ) : (
                    <FieldDescription>
                      {t('tunnel_proxies.range_hops_hint', {
                        min: SETTING_BOUNDS.max_hop_depth.min,
                        max: SETTING_BOUNDS.max_hop_depth.max,
                      })}
                    </FieldDescription>
                  )}
                </Field>

                <Field>
                  <FieldLabel htmlFor="tunnel-setting-global-max-streams">
                    {t('tunnel_proxies.setting_global_max_streams')}
                  </FieldLabel>
                  <Input
                    id="tunnel-setting-global-max-streams"
                    type="number"
                    min={SETTING_BOUNDS.global_max_streams.min}
                    max={SETTING_BOUNDS.global_max_streams.max}
                    className="font-mono"
                    data-testid="tunnel-setting-global-max-streams"
                    aria-invalid={!settingGlobalStreamsValidation.valid || undefined}
                    value={settingsDraft.global_max_streams}
                    onChange={(e) =>
                      setSettingsDraft((prev) => ({
                        ...prev,
                        global_max_streams: e.target.value,
                      }))
                    }
                  />
                  {!settingGlobalStreamsValidation.valid ? (
                    <FieldError data-testid="tunnel-setting-global-max-streams-error">
                      {t('tunnel_proxies.range_streams_error', {
                        min: SETTING_BOUNDS.global_max_streams.min,
                        max: SETTING_BOUNDS.global_max_streams.max,
                      })}
                    </FieldError>
                  ) : (
                    <FieldDescription>
                      {t('tunnel_proxies.range_streams_hint', {
                        min: SETTING_BOUNDS.global_max_streams.min,
                        max: SETTING_BOUNDS.global_max_streams.max,
                      })}
                    </FieldDescription>
                  )}
                </Field>

                <Field>
                  <FieldLabel htmlFor="tunnel-setting-auto-upgrade">
                    {t('tunnel_proxies.setting_auto_upgrade')}
                  </FieldLabel>
                  <div className="flex items-start gap-3 pt-1">
                    <Switch
                      id="tunnel-setting-auto-upgrade"
                      data-testid="tunnel-setting-auto-upgrade"
                      checked={settingsDraft.auto_upgrade_site_proxy}
                      onCheckedChange={(checked) =>
                        setSettingsDraft((prev) => ({ ...prev, auto_upgrade_site_proxy: checked }))
                      }
                    />
                    <span className="text-xs leading-relaxed text-muted-foreground">
                      {t('tunnel_proxies.setting_auto_upgrade_desc')}
                    </span>
                  </div>
                </Field>

                <Field>
                  <FieldLabel htmlFor="tunnel-allowed-listen-hosts">
                    {t('tunnel_proxies.setting_allowed_listen_hosts')}
                  </FieldLabel>
                  <Input
                    id="tunnel-allowed-listen-hosts"
                    className="font-mono"
                    data-testid="tunnel-allowed-listen-hosts-input"
                    placeholder={t('tunnel_proxies.setting_allowed_listen_hosts_placeholder')}
                    aria-invalid={!allowedListenHostsValidation.valid || undefined}
                    value={settingsDraft.allowed_listen_hosts}
                    onChange={(e) =>
                      setSettingsDraft((prev) => ({
                        ...prev,
                        allowed_listen_hosts: e.target.value,
                      }))
                    }
                  />
                  {!allowedListenHostsValidation.valid ? (
                    <FieldError data-testid="tunnel-allowed-listen-hosts-error">
                      {t('tunnel_proxies.setting_allowed_listen_hosts_error', {
                        ip: allowedListenHostsValidation.invalidEntry ?? '',
                      })}
                    </FieldError>
                  ) : (
                    <FieldDescription>
                      {t('tunnel_proxies.setting_allowed_listen_hosts_desc')}
                    </FieldDescription>
                  )}
                </Field>
              </div>
            </ScrollArea>

            <SheetFooter className="shrink-0 flex-row items-center justify-end gap-2 border-t border-border px-6 py-4">
              <Button
                type="button"
                size="sm"
                variant="outline"
                disabled={settingsSaving || isSettingsAtDefaults}
                data-testid="tunnel-settings-reset-defaults-btn"
                onClick={handleResetSettingsDefaults}
              >
                {t('common.reset_defaults')}
              </Button>
              <Button
                type="submit"
                size="sm"
                disabled={settingsSaving || !isSettingsDirty || hasSettingsValidationError}
                data-testid="tunnel-settings-save-btn"
              >
                {settingsSaving && <Spinner data-icon="inline-start" />}
                {t('tunnel_proxies.settings_save_btn')}
              </Button>
            </SheetFooter>
          </form>
        </SheetContent>
      </Sheet>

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
                <FieldDescription data-testid="tunnel-proxy-outlet-capability-hint">
                  {t('tunnel.outlet_capability_hint')}
                </FieldDescription>
                {unsupportedStatelessSites.length > 0 && (
                  <FieldDescription
                    className="text-status-warn"
                    data-testid="tunnel-proxy-stateless-filtered-hint"
                  >
                    {t('tunnel.outlet_stateless_filtered', {
                      count: unsupportedStatelessSites.length,
                    })}
                  </FieldDescription>
                )}
              </Field>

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
                    {allowedListenHosts.length > 0
                      ? t('tunnel_proxies.field_listen_host_allowed_error')
                      : t('tunnel_proxies.field_listen_host_error')}
                  </FieldError>
                ) : (
                  <FieldDescription>
                    {allowedListenHosts.length > 0
                      ? t('tunnel_proxies.field_listen_host_allowed_hint', {
                          hosts: allowedListenHosts.join(', '),
                        })
                      : t('tunnel_proxies.field_listen_host_hint')}
                  </FieldDescription>
                )}
              </Field>

              <div className="flex flex-col gap-3 rounded-lg border border-border/70 bg-muted/20 p-4">
                <div className="flex items-center justify-between gap-3">
                  <div className="flex min-w-0 flex-col gap-1">
                    <FieldLabel htmlFor="tunnel-proxy-auto-assign-port">
                      {t('tunnel_proxies.field_auto_assign_port')}
                    </FieldLabel>
                    <span className="text-xs text-muted-foreground">
                      {t('tunnel_proxies.field_auto_assign_port_desc')}
                    </span>
                  </div>
                  <Switch
                    id="tunnel-proxy-auto-assign-port"
                    data-testid="tunnel-proxy-auto-assign-port-switch"
                    checked={form.auto_assign_port}
                    onCheckedChange={(checked) =>
                      setForm((prev) => ({
                        ...prev,
                        auto_assign_port: checked,
                        listen_port:
                          !checked && prev.listen_port === '0' ? '1080' : prev.listen_port,
                      }))
                    }
                  />
                </div>

                {!form.auto_assign_port && (
                  <Field>
                    <FieldLabel htmlFor="tunnel-proxy-listen-port">
                      {t('tunnel_proxies.field_listen_port')}
                    </FieldLabel>
                    <Input
                      id="tunnel-proxy-listen-port"
                      size="sm"
                      type="number"
                      min={PROXY_FIELD_BOUNDS.listen_port.min}
                      max={PROXY_FIELD_BOUNDS.listen_port.max}
                      className="font-mono"
                      data-testid="tunnel-proxy-listen-port-input"
                      aria-invalid={!listenPortValid || undefined}
                      value={form.listen_port}
                      onChange={(e) =>
                        setForm((prev) => ({ ...prev, listen_port: e.target.value }))
                      }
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
                )}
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

              <div className="flex flex-col gap-3 rounded-lg border border-border/70 bg-muted/20 p-4">
                <Field orientation="horizontal">
                  <Checkbox
                    id="tunnel-proxy-generate-auth"
                    data-testid="tunnel-proxy-generate-auth"
                    checked={effectiveGenerateAuth}
                    disabled={isNonLoopbackListenHost && !hasExplicitProxyCreds}
                    onCheckedChange={(checked) =>
                      setForm((prev) => ({
                        ...prev,
                        generate_auth: checked,
                        ...(checked ? { proxy_username: '', proxy_password: '' } : {}),
                      }))
                    }
                  />
                  <FieldLabel htmlFor="tunnel-proxy-generate-auth" className="font-normal">
                    {t('tunnel_proxies.field_generate_auth')}
                  </FieldLabel>
                </Field>
                {isNonLoopbackListenHost && (
                  <FieldDescription data-testid="tunnel-proxy-auth-forced-hint">
                    {t('tunnel_proxies.field_generate_auth_forced_hint')}
                  </FieldDescription>
                )}
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <Field>
                    <FieldLabel htmlFor="tunnel-proxy-username">
                      {t('tunnel_proxies.field_proxy_username')}
                    </FieldLabel>
                    <Input
                      id="tunnel-proxy-username"
                      size="sm"
                      type="text"
                      className="font-mono"
                      data-testid="tunnel-proxy-username-input"
                      placeholder={t('tunnel_proxies.field_proxy_username_placeholder')}
                      aria-invalid={!proxyCredsValid || undefined}
                      value={form.proxy_username}
                      onChange={(e) =>
                        setForm((prev) => ({
                          ...prev,
                          proxy_username: e.target.value,
                          ...(e.target.value.trim() ? { generate_auth: false } : {}),
                        }))
                      }
                    />
                  </Field>
                  <Field>
                    <FieldLabel htmlFor="tunnel-proxy-password">
                      {t('tunnel_proxies.field_proxy_password')}
                    </FieldLabel>
                    <Input
                      id="tunnel-proxy-password"
                      size="sm"
                      type="text"
                      className="font-mono"
                      data-testid="tunnel-proxy-password-input"
                      placeholder={t('tunnel_proxies.field_proxy_password_placeholder')}
                      aria-invalid={!proxyCredsValid || undefined}
                      value={form.proxy_password}
                      onChange={(e) =>
                        setForm((prev) => ({
                          ...prev,
                          proxy_password: e.target.value,
                          ...(e.target.value ? { generate_auth: false } : {}),
                        }))
                      }
                    />
                  </Field>
                </div>
                {!proxyCredsValid && (
                  <FieldError data-testid="tunnel-proxy-auth-error">
                    {t('tunnel_proxies.field_proxy_auth_pair_error')}
                  </FieldError>
                )}
              </div>

              <Collapsible open={advancedOverridesOpen} onOpenChange={setAdvancedOverridesOpen}>
                <CollapsibleTrigger
                  type="button"
                  data-testid="tunnel-proxy-advanced-toggle"
                  className="flex w-full items-center justify-between rounded-lg border border-border/70 bg-muted/20 px-3 py-2 text-xs font-medium text-foreground transition-colors hover:bg-muted/40"
                >
                  <span className="flex items-center gap-2">
                    <HugeiconsIcon
                      icon={advancedOverridesOpen ? ArrowDown01Icon : ArrowRight01Icon}
                      strokeWidth={2}
                      className="size-4 text-muted-foreground"
                    />
                    <span>{t('tunnel_proxies.advanced_overrides')}</span>
                  </span>
                  {hasProxyAdvancedError && (
                    <Badge variant="destructive" data-testid="tunnel-proxy-advanced-error-badge">
                      !
                    </Badge>
                  )}
                </CollapsibleTrigger>
                <CollapsibleContent className="pt-3">
                  <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
                    <Field>
                      <FieldLabel htmlFor="tunnel-proxy-connect-timeout">
                        {t('tunnel_proxies.field_connect_timeout')}
                      </FieldLabel>
                      <InputGroup size="sm">
                        <InputGroupInput
                          id="tunnel-proxy-connect-timeout"
                          type="number"
                          min={PROXY_FIELD_BOUNDS.connect_timeout_s.min}
                          max={PROXY_FIELD_BOUNDS.connect_timeout_s.max}
                          className="font-mono"
                          data-testid="tunnel-proxy-connect-timeout-input"
                          aria-invalid={!proxyConnectTimeoutValidation.valid || undefined}
                          value={form.connect_timeout_s}
                          onChange={(e) =>
                            setForm((prev) => ({ ...prev, connect_timeout_s: e.target.value }))
                          }
                        />
                        <InputGroupAddon align="inline-end">
                          <InputGroupText>s</InputGroupText>
                        </InputGroupAddon>
                      </InputGroup>
                      {!proxyConnectTimeoutValidation.valid ? (
                        <FieldError data-testid="tunnel-proxy-connect-timeout-error">
                          {t('tunnel_proxies.range_seconds_error', {
                            min: PROXY_FIELD_BOUNDS.connect_timeout_s.min,
                            max: PROXY_FIELD_BOUNDS.connect_timeout_s.max,
                          })}
                        </FieldError>
                      ) : (
                        <FieldDescription>
                          {t('tunnel_proxies.range_seconds_hint', {
                            min: PROXY_FIELD_BOUNDS.connect_timeout_s.min,
                            max: PROXY_FIELD_BOUNDS.connect_timeout_s.max,
                          })}
                        </FieldDescription>
                      )}
                    </Field>
                    <Field>
                      <FieldLabel htmlFor="tunnel-proxy-idle-timeout">
                        {t('tunnel_proxies.field_idle_timeout')}
                      </FieldLabel>
                      <InputGroup size="sm">
                        <InputGroupInput
                          id="tunnel-proxy-idle-timeout"
                          type="number"
                          min={PROXY_FIELD_BOUNDS.idle_timeout_s.min}
                          max={PROXY_FIELD_BOUNDS.idle_timeout_s.max}
                          className="font-mono"
                          data-testid="tunnel-proxy-idle-timeout-input"
                          aria-invalid={!proxyIdleTimeoutValidation.valid || undefined}
                          value={form.idle_timeout_s}
                          onChange={(e) =>
                            setForm((prev) => ({ ...prev, idle_timeout_s: e.target.value }))
                          }
                        />
                        <InputGroupAddon align="inline-end">
                          <InputGroupText>s</InputGroupText>
                        </InputGroupAddon>
                      </InputGroup>
                      {!proxyIdleTimeoutValidation.valid ? (
                        <FieldError data-testid="tunnel-proxy-idle-timeout-error">
                          {t('tunnel_proxies.range_seconds_error', {
                            min: PROXY_FIELD_BOUNDS.idle_timeout_s.min,
                            max: PROXY_FIELD_BOUNDS.idle_timeout_s.max,
                          })}
                        </FieldError>
                      ) : (
                        <FieldDescription>
                          {t('tunnel_proxies.range_seconds_hint', {
                            min: PROXY_FIELD_BOUNDS.idle_timeout_s.min,
                            max: PROXY_FIELD_BOUNDS.idle_timeout_s.max,
                          })}
                        </FieldDescription>
                      )}
                    </Field>
                    <Field>
                      <FieldLabel htmlFor="tunnel-proxy-max-streams">
                        {t('tunnel_proxies.field_max_streams')}
                      </FieldLabel>
                      <Input
                        id="tunnel-proxy-max-streams"
                        size="sm"
                        type="number"
                        min={PROXY_FIELD_BOUNDS.max_concurrent_streams.min}
                        max={PROXY_FIELD_BOUNDS.max_concurrent_streams.max}
                        className="font-mono"
                        data-testid="tunnel-proxy-max-streams-input"
                        aria-invalid={!proxyMaxStreamsValidation.valid || undefined}
                        value={form.max_concurrent_streams}
                        onChange={(e) =>
                          setForm((prev) => ({ ...prev, max_concurrent_streams: e.target.value }))
                        }
                      />
                      {!proxyMaxStreamsValidation.valid ? (
                        <FieldError data-testid="tunnel-proxy-max-streams-error">
                          {t('tunnel_proxies.range_streams_error', {
                            min: PROXY_FIELD_BOUNDS.max_concurrent_streams.min,
                            max: PROXY_FIELD_BOUNDS.max_concurrent_streams.max,
                          })}
                        </FieldError>
                      ) : (
                        <FieldDescription>
                          {t('tunnel_proxies.range_streams_hint', {
                            min: PROXY_FIELD_BOUNDS.max_concurrent_streams.min,
                            max: PROXY_FIELD_BOUNDS.max_concurrent_streams.max,
                          })}
                        </FieldDescription>
                      )}
                    </Field>
                  </div>
                </CollapsibleContent>
              </Collapsible>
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
              <DisabledTooltipWrapper
                reason={
                  !editingProxy && outletCandidates.length === 0
                    ? t('tunnel_proxies.field_outlet_empty')
                    : undefined
                }
              >
                <Button
                  type="submit"
                  size="sm"
                  disabled={
                    submitting ||
                    hasProxyValidationError ||
                    (!editingProxy && outletCandidates.length === 0)
                  }
                  data-testid="tunnel-proxy-submit-btn"
                >
                  {submitting && <Spinner data-icon="inline-start" />}
                  {editingProxy ? t('common.save') : t('common.create')}
                </Button>
              </DisabledTooltipWrapper>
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

      {/* Create Reverse Port Forward modal */}
      <Dialog
        open={reverseModalOpen}
        onOpenChange={(nextOpen) => {
          if (!reverseSubmitting) setReverseModalOpen(nextOpen);
        }}
      >
        <DialogContent className="sm:max-w-lg" data-testid="reverse-tunnel-modal">
          <DialogHeader>
            <DialogTitle>{t('tunnel_proxies.reverse_modal_title')}</DialogTitle>
          </DialogHeader>
          <form onSubmit={(e) => void handleSubmitReverseTunnel(e)} className="flex flex-col gap-4">
            {reverseFormError && (
              <Alert variant="destructive">
                <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                <AlertDescription>{reverseFormError}</AlertDescription>
              </Alert>
            )}
            <FieldGroup>
              <Field>
                <FieldLabel htmlFor="reverse-tunnel-name">
                  {t('tunnel_proxies.reverse_col_name')}
                </FieldLabel>
                <Input
                  id="reverse-tunnel-name"
                  size="sm"
                  data-testid="reverse-tunnel-name-input"
                  value={reverseForm.name}
                  onChange={(e) => setReverseForm((p) => ({ ...p, name: e.target.value }))}
                  placeholder={t('tunnel_proxies.reverse_name_ph')}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="reverse-tunnel-site">
                  {t('tunnel_proxies.reverse_col_site')}
                </FieldLabel>
                <NativeSelect
                  id="reverse-tunnel-site"
                  size="sm"
                  className="w-full"
                  data-testid="reverse-tunnel-site-select"
                  value={reverseForm.site_id}
                  onChange={(e) => setReverseForm((p) => ({ ...p, site_id: e.target.value }))}
                >
                  {outletCandidates.length === 0 ? (
                    <NativeSelectOption value="">
                      {t('tunnel_proxies.field_outlet_empty')}
                    </NativeSelectOption>
                  ) : (
                    outletCandidates.map((site) => (
                      <NativeSelectOption key={site.id} value={site.id}>
                        {site.name} ({site.runtime})
                      </NativeSelectOption>
                    ))
                  )}
                </NativeSelect>
                <FieldDescription data-testid="reverse-tunnel-outlet-capability-hint">
                  {t('tunnel.outlet_capability_hint')}
                </FieldDescription>
                {unsupportedStatelessSites.length > 0 && (
                  <FieldDescription
                    className="text-status-warn"
                    data-testid="reverse-tunnel-stateless-filtered-hint"
                  >
                    {t('tunnel.outlet_stateless_filtered', {
                      count: unsupportedStatelessSites.length,
                    })}
                  </FieldDescription>
                )}
              </Field>
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Field>
                  <FieldLabel htmlFor="reverse-bind-host">
                    {t('tunnel_proxies.reverse_bind_host')}
                  </FieldLabel>
                  <Input
                    id="reverse-bind-host"
                    size="sm"
                    className="font-mono"
                    value={reverseForm.remote_bind_host}
                    onChange={(e) =>
                      setReverseForm((p) => ({ ...p, remote_bind_host: e.target.value }))
                    }
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="reverse-bind-port">
                    {t('tunnel_proxies.reverse_bind_port')}
                  </FieldLabel>
                  <Input
                    id="reverse-bind-port"
                    size="sm"
                    type="number"
                    min={0}
                    max={65535}
                    className="font-mono"
                    value={reverseForm.remote_bind_port}
                    onChange={(e) =>
                      setReverseForm((p) => ({ ...p, remote_bind_port: e.target.value }))
                    }
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="reverse-local-host">
                    {t('tunnel_proxies.reverse_local_host')}
                  </FieldLabel>
                  <Input
                    id="reverse-local-host"
                    size="sm"
                    className="font-mono"
                    value={reverseForm.local_target_host}
                    onChange={(e) =>
                      setReverseForm((p) => ({ ...p, local_target_host: e.target.value }))
                    }
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="reverse-local-port">
                    {t('tunnel_proxies.reverse_local_port')}
                  </FieldLabel>
                  <Input
                    id="reverse-local-port"
                    size="sm"
                    type="number"
                    min={1}
                    max={65535}
                    className="font-mono"
                    value={reverseForm.local_target_port}
                    onChange={(e) =>
                      setReverseForm((p) => ({ ...p, local_target_port: e.target.value }))
                    }
                  />
                </Field>
              </div>
              <Field orientation="horizontal">
                <Checkbox
                  id="reverse-tunnel-enabled"
                  checked={reverseForm.enabled}
                  onCheckedChange={(checked) => setReverseForm((p) => ({ ...p, enabled: checked }))}
                />
                <FieldLabel htmlFor="reverse-tunnel-enabled" className="font-normal">
                  {t('tunnel_proxies.reverse_enabled_label')}
                </FieldLabel>
              </Field>
            </FieldGroup>
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={reverseSubmitting}
                onClick={() => setReverseModalOpen(false)}
              >
                {t('common.cancel')}
              </Button>
              <Button
                type="submit"
                size="sm"
                disabled={reverseSubmitting || outletCandidates.length === 0}
                data-testid="reverse-tunnel-submit-btn"
              >
                {reverseSubmitting && <Spinner data-icon="inline-start" />}
                <span>{t('common.create')}</span>
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Delete Reverse Port Forward confirmation */}
      <AlertDialog
        open={Boolean(deleteReverseTarget)}
        onOpenChange={(nextOpen) => {
          if (!nextOpen && !deletingReverse) setDeleteReverseTarget(null);
        }}
      >
        <AlertDialogContent data-testid="delete-reverse-tunnel-modal">
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t('tunnel_proxies.reverse_delete_title', {
                name: deleteReverseTarget?.name || '',
              })}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {t('tunnel_proxies.reverse_delete_desc')}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deletingReverse}>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={deletingReverse}
              data-testid="confirm-delete-reverse-tunnel-btn"
              onClick={(e) => {
                e.preventDefault();
                void handleConfirmDeleteReverse();
              }}
            >
              {deletingReverse && <Spinner data-icon="inline-start" />}
              {t('common.delete')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
};
