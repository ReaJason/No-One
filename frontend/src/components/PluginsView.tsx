import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  AlertCircleIcon,
  ArrowDown01Icon,
  Cancel01Icon,
  CheckmarkCircle02Icon,
  Copy01Icon,
  Delete02Icon,
  Download01Icon,
  PencilEdit01Icon,
  PlusSignIcon,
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
import { CustomPluginArgsForm } from '@/components/plugins/CustomPluginArgsForm';
import { HttpDownloadPanel } from '@/components/plugins/HttpDownloadPanel';
import { PluginActionHistoryList } from '@/components/plugins/PluginActionHistoryList';
import { PluginExecutionResultCard } from '@/components/plugins/PluginExecutionResultCard';
import { PluginLiveRunStatus, PluginRunLogPanel } from '@/components/plugins/PluginRunLogPanel';
import { PluginSchemaForm } from '@/components/plugins/PluginSchemaForm';
import {
  EXTENSION_PLUGIN_META,
  SHIRO_KEY_FALLBACK_SCHEMA,
  computeConnectorCacheWatermark,
  filterManagedHistory,
  generateRandomAes128Base64,
  getCustomPlugins,
  getExtensionPlugins,
  isBuiltinSidebarPlugin,
  isExtensionPluginId,
  isWorkbenchOwnedPlugin,
  unsupportedReasonKey,
} from '@/components/plugins/pluginCatalog';
import type { PluginFormSubmitPayload } from '@/components/plugins/pluginForm';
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
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { Progress } from '@/components/ui/progress';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Skeleton } from '@/components/ui/skeleton';
import { Spinner } from '@/components/ui/spinner';
import { Textarea } from '@/components/ui/textarea';
import { pushToast } from '@/components/ui/toast';
import { ZhHeadingText } from '@/components/ui/zh-heading-text';
import { useDelayedAction, useDelayedLoading } from '@/hooks/useDelayedLoading';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import {
  buildJavaExecParentSpec,
  extractUiParentStateFromSpec,
  type JavaExecUiParentMode,
} from '@/lib/javaExecHelpers';
import {
  SCRIPTED_PLUGINS_CHANGED_EVENT,
  SCRIPTED_PLUGINS_STORAGE_KEY,
  exportScriptedPluginsJson,
  notifyScriptedPluginsChanged,
  parseScriptedPluginsImportJson,
  type JavaScriptedPlugin,
} from '@/lib/javaRecipes';
import { saveFileWithPicker } from '@/lib/saveFile';
import { formatLocalDateTime } from '@/lib/time';
import { isSiteNonBodyCarrier, isSiteNonBodyResponseCarrier } from '@/lib/trafficProfile';
import type {
  JavaExecEnvelope,
  JavaSnippetRunData,
  PluginActionHistoryEntry,
  PluginArgType,
  PluginExecResponse,
  Site,
  SitePluginsResponse,
} from '@/types';

const SCRIPTED_PLUGIN_PREFIX = 'script:';

interface EditScriptParamDraft {
  key: string;
  label: string;
  type: PluginArgType;
  defaultValue: string;
  options: string;
  placeholder?: string;
  description?: string;
  required: boolean;
}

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
  const [slotsOpen, setSlotsOpen] = useState(false);
  const [unloadTarget, setUnloadTarget] = useState<string | null>(null);
  const [executingPluginId, setExecutingPluginId] = useState<string | null>(null);
  const [liveRun, setLiveRun] = useState<{ pluginId: string; startedAtMs: number } | null>(null);
  const [execErrorByPlugin, setExecErrorByPlugin] = useState<Record<string, string>>({});
  const [execCancelledByPlugin, setExecCancelledByPlugin] = useState<Record<string, boolean>>({});
  const [lastResultByPlugin, setLastResultByPlugin] = useState<Record<string, PluginExecResponse>>(
    {}
  );
  const [lastScriptedResultById, setLastScriptedResultById] = useState<
    Record<string, JavaExecEnvelope<JavaSnippetRunData>>
  >({});
  const [scriptedPlugins, setScriptedPlugins] = useState<JavaScriptedPlugin[]>([]);
  const [deleteScriptedTarget, setDeleteScriptedTarget] = useState<JavaScriptedPlugin | null>(null);
  const [editScriptedTarget, setEditScriptedTarget] = useState<JavaScriptedPlugin | null>(null);
  const [editScriptName, setEditScriptName] = useState('');
  const [editScriptDesc, setEditScriptDesc] = useState('');
  const [editScriptMethod, setEditScriptMethod] = useState('');
  const [editScriptSource, setEditScriptSource] = useState('');
  const [editScriptParentKind, setEditScriptParentKind] = useState<JavaExecUiParentMode>('tccl');
  const [editScriptParentLoaderId, setEditScriptParentLoaderId] = useState('');
  const [editScriptParentJarIds, setEditScriptParentJarIds] = useState('');
  const [editScriptTargetRelease, setEditScriptTargetRelease] = useState('auto');
  const [editScriptParams, setEditScriptParams] = useState<EditScriptParamDraft[]>([]);
  const [editScriptError, setEditScriptError] = useState('');
  const scriptImportInputRef = useRef<HTMLInputElement | null>(null);
  const [shiroAction, setShiroAction] = useState<'show' | 'set'>('show');
  const [shiroGeneratedKey, setShiroGeneratedKey] = useState('');
  const [shiroFormNonce, setShiroFormNonce] = useState(0);
  const [pendingShiroSetPayload, setPendingShiroSetPayload] =
    useState<PluginFormSubmitPayload | null>(null);
  const execAbortRef = useRef<AbortController | null>(null);
  const listAbortRef = useRef<AbortController | null>(null);
  // Load Custom Plugin dialog
  const [loadOpen, setLoadOpen] = useState(false);
  const [customPluginId, setCustomPluginId] = useState('');
  const [customPluginVer, setCustomPluginVer] = useState('1.0.0');
  const [customEntry, setCustomEntry] = useState(site.runtime === 'dotnet' ? 'NoOnePlugin' : '');
  const [customFileName, setCustomFileName] = useState('');
  const [customPayloadB64, setCustomPayloadB64] = useState('');
  const [customPayloadBytes, setCustomPayloadBytes] = useState(0);
  const [loadCustomError, setLoadCustomError] = useState('');

  const loadPluginsCache = useCallback(
    async (signal?: AbortSignal) => {
      try {
        const cache = await api.getSitePluginsCache(site.id, { includeResponse: 'none' }, signal);
        if (signal?.aborted) return;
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
    },
    [offlineCachedMode, site.id]
  );

  const loadPlugins = useCallback(
    async (showSpinner = false) => {
      if (site.archived_at && !offlineCachedMode) {
        setLoading(false);
        return;
      }
      listAbortRef.current?.abort();
      const ctrl = new AbortController();
      listAbortRef.current = ctrl;
      if (offlineCachedMode) {
        if (showSpinner) setLoading(true);
        await loadPluginsCache(ctrl.signal);
        if (listAbortRef.current !== ctrl || ctrl.signal.aborted) return;
        listAbortRef.current = null;
        setErrorRaw(null);
        setLoading(false);
        return;
      }
      if (showSpinner) setLoading(true);
      try {
        const [res] = await Promise.all([
          api.listSitePlugins(site.id, ctrl.signal),
          loadPluginsCache(ctrl.signal),
        ]);
        if (listAbortRef.current !== ctrl || ctrl.signal.aborted) return;
        setData(res);
        setCachedSnapshotAt('');
        setErrorRaw(null);
      } catch (err) {
        if (listAbortRef.current !== ctrl || ctrl.signal.aborted) return;
        setErrorRaw(err);
      } finally {
        if (listAbortRef.current === ctrl) {
          listAbortRef.current = null;
          setLoading(false);
        }
      }
    },
    [loadPluginsCache, offlineCachedMode, site.archived_at, site.id]
  );

  useEffect(() => {
    execAbortRef.current?.abort();
    execAbortRef.current = null;
    listAbortRef.current?.abort();
    listAbortRef.current = null;
    setData(null);
    setCachedSnapshotAt('');
    setActionHistory([]);
    setSlotsOpen(false);
    setSelectedPluginId(null);
    setExecutingPluginId(null);
    setLiveRun(null);
    setExecErrorByPlugin({});
    setExecCancelledByPlugin({});
    setLastResultByPlugin({});
    setLastScriptedResultById({});
    setShiroAction('show');
    setShiroGeneratedKey('');
    setShiroFormNonce(0);
    setPendingShiroSetPayload(null);
    setErrorRaw(null);
    void loadPlugins(true);
    return () => {
      execAbortRef.current?.abort();
      execAbortRef.current = null;
      listAbortRef.current?.abort();
      listAbortRef.current = null;
    };
  }, [loadPlugins]);

  const isJavaSite = site.runtime === 'java';

  const refreshScriptedPlugins = useCallback(async () => {
    if (!isJavaSite) {
      setScriptedPlugins([]);
      return;
    }
    try {
      const items = await api.syncAndListJavaScriptedPlugins();
      setScriptedPlugins(items);
    } catch {
      // non-blocking scripted plugin load
    }
  }, [isJavaSite]);

  useEffect(() => {
    if (!isJavaSite) {
      setScriptedPlugins([]);
      return;
    }
    void refreshScriptedPlugins();
    const onChanged = () => {
      void refreshScriptedPlugins();
    };
    const onStorage = (e: StorageEvent) => {
      if (e.key === SCRIPTED_PLUGINS_STORAGE_KEY || e.key === null) {
        void refreshScriptedPlugins();
      }
    };
    window.addEventListener(SCRIPTED_PLUGINS_CHANGED_EVENT, onChanged);
    window.addEventListener('storage', onStorage);
    return () => {
      window.removeEventListener(SCRIPTED_PLUGINS_CHANGED_EVENT, onChanged);
      window.removeEventListener('storage', onStorage);
    };
  }, [isJavaSite, refreshScriptedPlugins]);

  const extensionPlugins = useMemo(() => getExtensionPlugins(data), [data]);
  const customPlugins = useMemo(() => getCustomPlugins(data, actionHistory), [data, actionHistory]);

  useEffect(() => {
    const validIds = new Set<string>([
      ...extensionPlugins.map((item) => item.plugin_id),
      ...customPlugins.map((item) => item.pluginId),
      ...scriptedPlugins.map((item) => `${SCRIPTED_PLUGIN_PREFIX}${item.id}`),
    ]);
    if (selectedPluginId && validIds.has(selectedPluginId)) return;
    if (extensionPlugins.length > 0) {
      setSelectedPluginId(extensionPlugins[0].plugin_id);
    } else if (scriptedPlugins.length > 0) {
      setSelectedPluginId(`${SCRIPTED_PLUGIN_PREFIX}${scriptedPlugins[0].id}`);
    } else if (customPlugins.length > 0) {
      setSelectedPluginId(customPlugins[0].pluginId);
    } else {
      setSelectedPluginId(null);
    }
  }, [customPlugins, extensionPlugins, scriptedPlugins, selectedPluginId]);

  const selectedExtension = useMemo(
    () => extensionPlugins.find((item) => item.plugin_id === selectedPluginId) ?? null,
    [extensionPlugins, selectedPluginId]
  );
  const selectedCustom = useMemo(
    () => customPlugins.find((item) => item.pluginId === selectedPluginId) ?? null,
    [customPlugins, selectedPluginId]
  );
  const selectedScripted = useMemo(
    () =>
      scriptedPlugins.find((item) => `${SCRIPTED_PLUGIN_PREFIX}${item.id}` === selectedPluginId) ??
      null,
    [scriptedPlugins, selectedPluginId]
  );

  useEffect(() => {
    if (selectedPluginId !== 'java.shiro_key') {
      setShiroAction('show');
      setShiroGeneratedKey('');
      setShiroFormNonce(0);
      setPendingShiroSetPayload(null);
    }
  }, [selectedPluginId]);

  const effectiveShiroSchema = useMemo(() => {
    const base =
      selectedExtension?.plugin_id === 'java.shiro_key' &&
      selectedExtension.args_schema &&
      selectedExtension.args_schema.length > 0
        ? selectedExtension.args_schema
        : SHIRO_KEY_FALLBACK_SCHEMA;
    if (shiroFormNonce === 0) return base;
    return base.map((field) => {
      if (field.key === 'action') return { ...field, default: shiroAction };
      if (field.key === 'key') return { ...field, default: shiroGeneratedKey };
      return field;
    });
  }, [selectedExtension, shiroAction, shiroFormNonce, shiroGeneratedKey]);

  const cacheWatermark = useMemo(() => computeConnectorCacheWatermark(data), [data]);
  const residentPlugins = useMemo(
    () => (data?.plugins ?? []).slice().sort((a, b) => a.PluginID.localeCompare(b.PluginID)),
    [data?.plugins]
  );
  const internalSlotCount = useMemo(
    () => (cacheWatermark ? Math.max(0, cacheWatermark.used - residentPlugins.length) : 0),
    [cacheWatermark, residentPlugins.length]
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
  const nonBodyResponseCarrier = isSiteNonBodyResponseCarrier(site);
  const requestCarrierType = site.traffic_profile?.request.carrier.type || '';
  const responseCarrierType = site.traffic_profile?.response.carrier.type || '';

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
    const maxPayloadBytes = data?.max_payload_bytes ?? 0;
    if (maxPayloadBytes > 0 && file.size > maxPayloadBytes) {
      setCustomFileName('');
      setCustomPayloadB64('');
      setCustomPayloadBytes(0);
      setLoadCustomError(
        t('plugins.file_too_large', {
          actual: formatBytes(file.size),
          limit: formatBytes(maxPayloadBytes),
        })
      );
      return;
    }
    setLoadCustomError('');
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
    const maxPayloadBytes = data?.max_payload_bytes ?? 0;
    if (maxPayloadBytes > 0 && customPayloadBytes > maxPayloadBytes) {
      setLoadCustomError(
        t('plugins.file_too_large', {
          actual: formatBytes(customPayloadBytes),
          limit: formatBytes(maxPayloadBytes),
        })
      );
      return;
    }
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
      setSelectedPluginId(res.PluginID);
      onCacheSummaryChange?.();
    } catch (err) {
      setLoadCustomError(formatErrorHint(err));
    } finally {
      setBusyKey('');
    }
  }

  function handleCancelExecute() {
    const activeTargetId = executingPluginId ?? liveRun?.pluginId ?? selectedPluginId;
    const activeController = execAbortRef.current;
    execAbortRef.current = null;
    activeController?.abort();
    setExecutingPluginId(null);
    setLiveRun(null);
    if (activeTargetId) {
      setExecErrorByPlugin((prev) => ({ ...prev, [activeTargetId]: '' }));
      setExecCancelledByPlugin((prev) => ({ ...prev, [activeTargetId]: true }));
    }
    pushToast(t('plugins.request_cancelled'), 'info');
  }

  async function handleExecutePlugin(payload: PluginFormSubmitPayload) {
    if (offlineCachedMode) return;
    const targetId = selectedExtension?.plugin_id ?? selectedCustom?.pluginId;
    if (!targetId) return;

    execAbortRef.current?.abort();
    const controller = new AbortController();
    execAbortRef.current = controller;

    setExecutingPluginId(targetId);
    setLiveRun({ pluginId: targetId, startedAtMs: Date.now() });
    setExecErrorByPlugin((prev) => ({ ...prev, [targetId]: '' }));
    setExecCancelledByPlugin((prev) => ({ ...prev, [targetId]: false }));
    try {
      const res = selectedExtension
        ? await api.execSitePlugin(
            site.id,
            {
              builtin_id: selectedExtension.plugin_id,
              plugin_id: selectedExtension.plugin_id,
              plugin_ver: selectedExtension.plugin_ver,
              cache: true,
              args: payload.args,
              ...(payload.timeoutMS ? { timeout_ms: payload.timeoutMS } : {}),
            },
            { signal: controller.signal }
          )
        : await api.execSitePlugin(
            site.id,
            {
              plugin_id: selectedCustom!.pluginId,
              plugin_ver: selectedCustom!.pluginVer,
              cache: true,
              args: payload.args,
              ...(payload.timeoutMS ? { timeout_ms: payload.timeoutMS } : {}),
            },
            { signal: controller.signal }
          );
      if (execAbortRef.current !== controller || controller.signal.aborted) return;
      setLastResultByPlugin((prev) => ({ ...prev, [targetId]: res }));
      setLiveRun(null);
      await loadPlugins(false);
      onCacheSummaryChange?.();
    } catch (err) {
      if (execAbortRef.current !== controller || controller.signal.aborted) return;
      setExecErrorByPlugin((prev) => ({ ...prev, [targetId]: formatErrorHint(err) }));
      setLiveRun(null);
      await loadPluginsCache();
      onCacheSummaryChange?.();
    } finally {
      if (execAbortRef.current === controller) {
        execAbortRef.current = null;
        setExecutingPluginId(null);
        setLiveRun((prev) => (prev && prev.pluginId === targetId ? null : prev));
      }
    }
  }

  function handleShiroFormChange(event: React.FormEvent<HTMLDivElement>) {
    const target = event.target;
    if (
      target instanceof HTMLSelectElement &&
      (target.dataset.testid === 'plugin-schema-input-action' || target.id.endsWith('-action'))
    ) {
      setShiroAction(target.value === 'set' ? 'set' : 'show');
    }
  }

  function handleGenerateShiroKey() {
    setShiroAction('set');
    setShiroGeneratedKey(generateRandomAes128Base64());
    setShiroFormNonce((nonce) => nonce + 1);
  }

  function handleShiroExecute(payload: PluginFormSubmitPayload) {
    const withTimeout: PluginFormSubmitPayload = {
      ...payload,
      timeoutMS: payload.timeoutMS ?? EXTENSION_PLUGIN_META['java.shiro_key'].defaultTimeoutMS,
    };
    if (withTimeout.args.action === 'set') {
      setPendingShiroSetPayload(withTimeout);
      return;
    }
    void handleExecutePlugin(withTimeout);
  }

  async function handleExecuteScriptedPlugin(payload: PluginFormSubmitPayload) {
    if (offlineCachedMode || !selectedScripted) return;
    const targetKey = `${SCRIPTED_PLUGIN_PREFIX}${selectedScripted.id}`;

    execAbortRef.current?.abort();
    const controller = new AbortController();
    execAbortRef.current = controller;

    setExecutingPluginId(targetKey);
    setLiveRun({ pluginId: selectedScripted.name, startedAtMs: Date.now() });
    setExecErrorByPlugin((prev) => ({ ...prev, [targetKey]: '' }));
    setExecCancelledByPlugin((prev) => ({ ...prev, [targetKey]: false }));
    try {
      const env = await api.runJavaScriptedPlugin(
        site.id,
        selectedScripted.id,
        {
          params: payload.args,
          ...(payload.timeoutMS ? { timeout_ms: payload.timeoutMS } : {}),
        },
        controller.signal
      );
      if (execAbortRef.current !== controller || controller.signal.aborted) return;
      setLastScriptedResultById((prev) => ({ ...prev, [targetKey]: env }));
      if (env.status === 'error' && env.error_message) {
        setExecErrorByPlugin((prev) => ({ ...prev, [targetKey]: env.error_message || '' }));
      }
      setLiveRun(null);
      await loadPluginsCache();
      onCacheSummaryChange?.();
    } catch (err) {
      if (execAbortRef.current !== controller || controller.signal.aborted) return;
      setExecErrorByPlugin((prev) => ({ ...prev, [targetKey]: formatErrorHint(err) }));
      setLiveRun(null);
      await loadPluginsCache();
      onCacheSummaryChange?.();
    } finally {
      if (execAbortRef.current === controller) {
        execAbortRef.current = null;
        setExecutingPluginId(null);
        setLiveRun((prev) => (prev && prev.pluginId === selectedScripted.name ? null : prev));
      }
    }
  }

  function openEditScriptedModal(item: JavaScriptedPlugin) {
    setEditScriptedTarget(item);
    setEditScriptName(item.name);
    setEditScriptDesc(item.description);
    setEditScriptMethod(item.method ?? '');
    setEditScriptSource(item.source);
    const parentState = extractUiParentStateFromSpec(item.parent_spec);
    setEditScriptParentKind(parentState.mode);
    setEditScriptParentLoaderId(parentState.loaderId);
    setEditScriptParentJarIds(parentState.jarIds.join(', '));
    setEditScriptTargetRelease(
      item.target_release && item.target_release > 0 ? String(item.target_release) : 'auto'
    );
    setEditScriptParams(
      item.args_schema.map((arg) => ({
        key: arg.key,
        label: arg.label,
        type: arg.type,
        defaultValue: arg.default ?? '',
        options: (arg.options ?? [])
          .map((opt) => (typeof opt === 'string' ? opt : opt.value))
          .map((val) => val.trim())
          .filter((val) => val.length > 0)
          .join(', '),
        placeholder: arg.placeholder,
        description: arg.description,
        required: Boolean(arg.required),
      }))
    );
    setEditScriptError('');
  }

  async function handleSaveEditedScripted(event: React.FormEvent) {
    event.preventDefault();
    if (!editScriptedTarget) return;
    const trimmedName = editScriptName.trim();
    if (!trimmedName) {
      setEditScriptError(t('je.script_plugin_name_required'));
      return;
    }
    const parentBuild = buildJavaExecParentSpec({
      mode: editScriptParentKind,
      manualJarIds: editScriptParentJarIds,
      loaderId: editScriptParentLoaderId,
    });
    if (!parentBuild.spec) {
      setEditScriptError(
        parentBuild.error === 'missing_loader_id'
          ? t('je.script_parent_loader_required')
          : t('je.script_parent_jars_required')
      );
      return;
    }
    const targetRel =
      editScriptTargetRelease === 'auto' ? 0 : Number.parseInt(editScriptTargetRelease, 10) || 0;
    try {
      const res = await api.updateJavaScriptedPlugin(editScriptedTarget.id, {
        name: trimmedName,
        description: editScriptDesc.trim(),
        source: editScriptSource,
        method: editScriptMethod.trim() || undefined,
        parent_spec: parentBuild.spec,
        target_release: targetRel > 0 ? targetRel : 0,
        args_schema: editScriptParams
          .filter((row) => row.key.trim().length > 0)
          .map((row) => {
            const parsedOptions =
              row.type === 'select'
                ? row.options
                    .split(',')
                    .map((opt) => opt.trim())
                    .filter((opt) => opt.length > 0)
                : undefined;
            return {
              key: row.key.trim(),
              label: row.label.trim() || row.key.trim(),
              type: row.type,
              default: row.defaultValue.trim() || undefined,
              required: row.required || undefined,
              placeholder: row.placeholder?.trim() || undefined,
              description: row.description?.trim() || undefined,
              ...(parsedOptions && parsedOptions.length > 0 ? { options: parsedOptions } : {}),
            };
          }),
      });
      await refreshScriptedPlugins();
      notifyScriptedPluginsChanged();
      setEditScriptedTarget(null);
      pushToast(t('je.script_plugin_saved_toast', { name: res.plugin.name }), 'success', 2400);
    } catch (err) {
      setEditScriptError(formatErrorHint(err));
    }
  }

  async function handleConfirmDeleteScripted() {
    if (!deleteScriptedTarget) return;
    const removed = deleteScriptedTarget;
    try {
      await api.deleteJavaScriptedPlugin(removed.id);
      const next = await api.syncAndListJavaScriptedPlugins();
      setScriptedPlugins(next);
      notifyScriptedPluginsChanged();
      if (selectedPluginId === `${SCRIPTED_PLUGIN_PREFIX}${removed.id}`) {
        setSelectedPluginId(
          next.length > 0
            ? `${SCRIPTED_PLUGIN_PREFIX}${next[0].id}`
            : (extensionPlugins[0]?.plugin_id ?? customPlugins[0]?.pluginId ?? null)
        );
      }
      setDeleteScriptedTarget(null);
      pushToast(t('plugins.ext_scripted_deleted_toast', { name: removed.name }), 'info', 2200);
    } catch (err) {
      pushToast(formatErrorHint(err), 'error', 3200);
    }
  }

  async function handleExportScriptedPlugins() {
    if (scriptedPlugins.length === 0) return;
    const content = exportScriptedPluginsJson(scriptedPlugins);
    try {
      const res = await saveFileWithPicker({
        filename: 'noone-java-scripted-plugins.json',
        content,
        encoding: 'utf8',
        contentType: 'application/json;charset=utf-8',
      });
      if (res.status === 'saved') {
        pushToast(
          t('plugins.ext_scripted_exported_toast', { count: scriptedPlugins.length }),
          'success',
          2400
        );
      }
    } catch (err) {
      pushToast(formatErrorHint(err), 'error', 3600);
    }
  }

  async function handleImportScriptedPlugins(event: React.ChangeEvent<HTMLInputElement>) {
    const file = event.target.files?.[0];
    event.target.value = '';
    if (!file) return;
    try {
      const raw = await file.text();
      const parsed = parseScriptedPluginsImportJson(raw);
      if (parsed.error) {
        pushToast(t('plugins.ext_scripted_import_failed'), 'error', 3200);
        return;
      }
      const imported = await api.importJavaScriptedPlugins(
        parsed.plugins.map((item) => ({
          id: item.id,
          name: item.name,
          description: item.description,
          source: item.source,
          method: item.method,
          parent_spec: item.parent_spec ?? { kind: 'tccl' },
          target_release: item.target_release ?? 0,
          args_schema: item.args_schema,
          created_at: item.created_at,
        })),
        true
      );
      setScriptedPlugins(imported.plugins ?? []);
      notifyScriptedPluginsChanged();
      const appliedCount = (imported.imported ?? 0) + (imported.updated ?? 0);
      pushToast(t('plugins.ext_scripted_imported_toast', { count: appliedCount }), 'success', 2400);
    } catch {
      pushToast(t('plugins.ext_scripted_import_failed'), 'error', 3200);
    }
  }

  async function handleCopyPlaintext(text: string) {
    if (!text) return;
    if (await copyText(text)) {
      pushToast(t('common.copied'), 'success', 1600);
    }
  }

  function renderSelectedForm() {
    if (!selectedPluginId) return null;
    const isExecuting = executingPluginId === selectedPluginId;
    if (selectedExtension) {
      const formDisabled = offlineCachedMode || !selectedExtension.supported || Boolean(busyKey);
      switch (selectedExtension.plugin_id) {
        case 'java.shiro_key':
          return (
            <div className="flex flex-col gap-3" onChange={handleShiroFormChange}>
              <PluginSchemaForm
                key={`${selectedExtension.plugin_id}-${shiroFormNonce}`}
                pluginId={selectedExtension.plugin_id}
                schema={effectiveShiroSchema}
                disabled={formDisabled}
                executing={isExecuting}
                onExecute={handleShiroExecute}
              />
              {shiroAction === 'set' && (
                <div className="flex items-center justify-end">
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    disabled={formDisabled || isExecuting}
                    data-testid="plugin-shiro-generate-btn"
                    onClick={handleGenerateShiroKey}
                  >
                    <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
                    {t('plugins.shiroGenerateKey')}
                  </Button>
                </div>
              )}
            </div>
          );
        case 'net.http_download':
          return (
            <HttpDownloadPanel
              key={`${site.id}-${selectedExtension.plugin_id}`}
              siteId={site.id}
              schema={selectedExtension.args_schema ?? []}
              disabled={formDisabled}
              offlineCachedMode={offlineCachedMode}
              onOpenPathInFiles={onOpenPathInFiles}
            />
          );
        default:
          if (selectedExtension.args_schema && selectedExtension.args_schema.length > 0) {
            return (
              <PluginSchemaForm
                key={selectedExtension.plugin_id}
                pluginId={selectedExtension.plugin_id}
                schema={selectedExtension.args_schema}
                disabled={formDisabled}
                executing={isExecuting}
                onExecute={handleExecutePlugin}
              />
            );
          }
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
    if (selectedScripted) {
      const formDisabled = offlineCachedMode || Boolean(busyKey);
      return (
        <div className="flex flex-col gap-3">
          <PluginSchemaForm
            key={`${selectedScripted.id}-${JSON.stringify(selectedScripted.args_schema)}`}
            pluginId={selectedScripted.id}
            schema={selectedScripted.args_schema}
            disabled={formDisabled}
            executing={isExecuting}
            onExecute={handleExecuteScriptedPlugin}
          />
          <details className="rounded-lg border border-border/60 bg-muted/20 p-2 text-2xs">
            <summary className="cursor-pointer select-none font-medium text-muted-foreground">
              {t('plugins.ext_scripted_source_preview')}
            </summary>
            <ScrollArea
              variant="compact"
              className="mt-2 max-h-56 rounded-md border border-border/60 bg-background"
              viewportClassName="p-2"
            >
              <pre className="whitespace-pre-wrap break-all font-mono text-2xs text-foreground">
                {selectedScripted.source}
              </pre>
            </ScrollArea>
          </details>
        </div>
      );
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
    : selectedScripted
      ? selectedScripted.name
      : selectedCustom?.pluginId || '';

  const activeDesc = selectedExtension
    ? isExtensionPluginId(selectedExtension.plugin_id)
      ? t(EXTENSION_PLUGIN_META[selectedExtension.plugin_id].descKey)
      : selectedExtension.description
    : selectedScripted
      ? selectedScripted.description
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
  const activeExecCancelled = selectedPluginId !== null && execCancelledByPlugin[selectedPluginId];
  const activeExecResult = selectedPluginId ? lastResultByPlugin[selectedPluginId] : undefined;
  const activeScriptedResult = selectedPluginId
    ? lastScriptedResultById[selectedPluginId]
    : undefined;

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

      {nonBodyResponseCarrier && (
        <Alert variant="warning" data-testid="plugins-desktop-non-body-response-warning">
          <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} />
          <AlertDescription>
            {t('plugins.desktop_non_body_response_warning', { carrier: responseCarrierType })}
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

      {cacheWatermark && (
        <Collapsible
          open={slotsOpen}
          onOpenChange={setSlotsOpen}
          data-testid="plugins-cache-watermark"
          data-warning={cacheWatermark.warning ? '1' : '0'}
          className={cn(
            'flex flex-col gap-2 rounded-xl border p-3',
            cacheWatermark.warning
              ? 'border-status-warn-border bg-status-warn-subtle'
              : 'border-border/70 bg-muted/20'
          )}
        >
          <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
            <div className="flex flex-wrap items-center gap-2">
              {cacheWatermark.warning && (
                <HugeiconsIcon
                  icon={Alert02Icon}
                  strokeWidth={2}
                  className="size-4 shrink-0 text-status-warn-fg"
                />
              )}
              <span
                className={cn(
                  'font-medium',
                  cacheWatermark.warning ? 'text-status-warn-fg' : 'text-foreground'
                )}
              >
                {t('plugins.cache_slots_label')}
              </span>
              {cacheWatermark.warning && (
                <span className="text-2xs text-status-warn-fg">
                  {t('plugins.cache_slots_near_cap')}
                </span>
              )}
            </div>
            <div className="flex flex-wrap items-center gap-3 font-mono text-2xs tabular-nums">
              <span
                data-testid="plugins-cache-slots-count"
                className={cn(
                  'font-semibold',
                  cacheWatermark.warning ? 'text-status-warn-fg' : 'text-foreground'
                )}
              >
                {t('plugins.cache_slots_value', {
                  used: cacheWatermark.used,
                  cap: cacheWatermark.cap,
                })}
              </span>
              {(cacheWatermark.maxBytes > 0 || cacheWatermark.bytes > 0) && (
                <span
                  data-testid="plugins-cache-bytes-usage"
                  className={cn(
                    cacheWatermark.warning ? 'text-status-warn-fg' : 'text-muted-foreground'
                  )}
                >
                  {cacheWatermark.maxBytes > 0
                    ? t('plugins.cache_bytes_usage', {
                        used: formatBytes(cacheWatermark.bytes),
                        max: formatBytes(cacheWatermark.maxBytes),
                      })
                    : formatBytes(cacheWatermark.bytes)}
                </span>
              )}
              <CollapsibleTrigger
                data-testid="plugins-cache-slots-toggle"
                className="inline-flex items-center gap-1 rounded-md border border-border/70 bg-background/80 px-2 py-1 font-sans text-2xs font-medium text-foreground transition-colors hover:bg-muted"
              >
                <span>
                  {slotsOpen ? t('plugins.cache_slots_hide') : t('plugins.cache_slots_inspect')}
                </span>
                <HugeiconsIcon
                  icon={ArrowDown01Icon}
                  size={12}
                  strokeWidth={2}
                  className={cn(
                    'shrink-0 text-muted-foreground transition-transform duration-150',
                    slotsOpen && 'rotate-180'
                  )}
                />
              </CollapsibleTrigger>
            </div>
          </div>
          <Progress
            value={cacheWatermark.percent}
            aria-label={t('plugins.cache_slots_label')}
            data-testid="plugins-cache-slots-progress"
            indicatorClassName={cacheWatermark.warning ? 'bg-status-warn' : 'bg-primary'}
          />
          <CollapsibleContent
            data-testid="plugins-cache-slots-panel"
            className="flex flex-col gap-2 border-t border-border/60 pt-2"
          >
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-2xs text-muted-foreground">
                {t('plugins.cached_count', {
                  loaded: cacheWatermark.used,
                  cap: cacheWatermark.cap,
                })}
              </span>
              {!offlineCachedMode && !isEphemeral && cacheWatermark.used > 0 && (
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  data-testid="plugins-unload-all-slots-btn"
                  disabled={loading || Boolean(busyKey)}
                  onClick={() => setUnloadTarget('*')}
                >
                  <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} data-icon="inline-start" />
                  {t('plugins.cache_slots_unload_all')}
                </Button>
              )}
            </div>
            {residentPlugins.length === 0 && internalSlotCount === 0 ? (
              <div className="rounded-md border border-border/60 bg-background/70 px-3 py-2 text-2xs text-muted-foreground">
                {t('plugins.cache_slots_empty')}
              </div>
            ) : (
              <div className="flex flex-col gap-1">
                {residentPlugins.length > 0 && (
                  <ScrollArea
                    variant="compact"
                    className="max-h-56 rounded-md border border-border/60 bg-background/70"
                    viewportClassName="flex flex-col divide-y divide-border/50"
                  >
                    {residentPlugins.map((slot) => {
                      const catLabel = isExtensionPluginId(slot.PluginID)
                        ? t('plugins.cache_slot_cat_extension')
                        : isBuiltinSidebarPlugin(slot.PluginID) ||
                            isWorkbenchOwnedPlugin(slot.PluginID)
                          ? t('plugins.cache_slot_cat_builtin')
                          : t('plugins.cache_slot_cat_custom');
                      return (
                        <div
                          key={slot.PluginID}
                          data-testid={`plugins-cache-slot-row-${slot.PluginID}`}
                          className="flex flex-wrap items-center justify-between gap-2 px-3 py-2 text-xs"
                        >
                          <div className="flex min-w-0 flex-wrap items-center gap-2">
                            <span className="truncate font-mono text-xs font-medium text-foreground">
                              {slot.PluginID}
                            </span>
                            {slot.PluginVer && (
                              <span className="font-mono text-2xs text-muted-foreground">
                                @{slot.PluginVer}
                              </span>
                            )}
                            <Badge variant="outline" className="text-3xs">
                              {catLabel}
                            </Badge>
                          </div>
                          <div className="flex shrink-0 items-center gap-2 font-mono text-2xs text-muted-foreground tabular-nums">
                            <span>{formatBytes(slot.SizeBytes)}</span>
                            <span>
                              {t('plugins.col_hits')}: {slot.Hits}
                            </span>
                            {!offlineCachedMode && !isEphemeral && (
                              <Button
                                type="button"
                                size="xs"
                                variant="ghost"
                                data-testid={`plugins-cache-slot-unload-${slot.PluginID}`}
                                disabled={loading || Boolean(busyKey)}
                                onClick={() => setUnloadTarget(slot.PluginID)}
                              >
                                {t('plugins.unload')}
                              </Button>
                            )}
                          </div>
                        </div>
                      );
                    })}
                  </ScrollArea>
                )}
                {internalSlotCount > 0 && (
                  <p className="text-2xs text-muted-foreground">
                    {t('plugins.cache_slots_internal_note', { count: internalSlotCount })}
                  </p>
                )}
              </div>
            )}
          </CollapsibleContent>
        </Collapsible>
      )}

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
                <span className="font-mono text-2xs text-muted-foreground">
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
                              'shrink-0 rounded-sm px-2 py-1 font-mono text-3xs',
                              !item.supported
                                ? 'bg-status-warn-subtle text-status-warn-fg'
                                : item.loaded
                                  ? 'bg-status-ok-subtle text-status-ok-fg'
                                  : 'bg-muted text-muted-foreground'
                            )}
                          >
                            {!item.supported
                              ? t('plugins.unsupported_badge')
                              : item.loaded
                                ? t('plugins.staged')
                                : t('plugins.not_loaded')}
                          </span>
                        </div>
                        <code className="truncate font-mono text-2xs text-muted-foreground">
                          {item.plugin_id}
                        </code>
                      </button>
                    );
                  })}
                </div>
              )}
            </section>

            {isJavaSite && (
              <section className="flex flex-col gap-2" data-testid="plugins-scripted-list">
                <div className="flex items-center justify-between gap-2 px-1">
                  <div className="flex items-center gap-2">
                    <span className="text-xs font-semibold text-muted-foreground">
                      {t('plugins.ext_section_scripted')}
                    </span>
                    <span className="font-mono text-2xs text-muted-foreground">
                      {scriptedPlugins.length}
                    </span>
                  </div>
                  <div className="flex items-center gap-1">
                    <input
                      ref={scriptImportInputRef}
                      type="file"
                      accept=".json,application/json"
                      className="hidden"
                      onChange={handleImportScriptedPlugins}
                    />
                    <Button
                      type="button"
                      size="icon-xs"
                      variant="ghost"
                      title={t('plugins.ext_scripted_import')}
                      aria-label={t('plugins.ext_scripted_import')}
                      data-testid="plugins-scripted-import-btn"
                      onClick={() => scriptImportInputRef.current?.click()}
                    >
                      <HugeiconsIcon icon={Upload01Icon} strokeWidth={2} />
                    </Button>
                    <Button
                      type="button"
                      size="icon-xs"
                      variant="ghost"
                      disabled={scriptedPlugins.length === 0}
                      title={t('plugins.ext_scripted_export')}
                      aria-label={t('plugins.ext_scripted_export')}
                      data-testid="plugins-scripted-export-btn"
                      onClick={() => void handleExportScriptedPlugins()}
                    >
                      <HugeiconsIcon icon={Download01Icon} strokeWidth={2} />
                    </Button>
                  </div>
                </div>
                {scriptedPlugins.length === 0 ? (
                  <div className="rounded-xl border border-border/70 bg-muted/20 p-3 text-xs text-muted-foreground">
                    {t('plugins.ext_scripted_empty')}
                  </div>
                ) : (
                  <div className="flex flex-col gap-2">
                    {scriptedPlugins.map((item) => {
                      const selectionKey = `${SCRIPTED_PLUGIN_PREFIX}${item.id}`;
                      const isSelected = selectedPluginId === selectionKey;
                      return (
                        <button
                          key={item.id}
                          type="button"
                          data-testid={`scripted-plugin-${item.id}`}
                          onClick={() => setSelectedPluginId(selectionKey)}
                          className={cn(
                            'flex flex-col gap-1 rounded-xl border p-3 text-left transition-colors',
                            isSelected
                              ? 'border-primary/60 bg-primary/8'
                              : 'border-border/70 bg-card hover:bg-muted/40'
                          )}
                        >
                          <div className="flex items-center justify-between gap-2">
                            <span className="truncate text-xs font-semibold text-foreground">
                              {item.name}
                            </span>
                            <span className="shrink-0 rounded-sm bg-muted px-2 py-1 font-mono text-3xs text-muted-foreground">
                              {t('plugins.ext_scripted_badge')}
                            </span>
                          </div>
                          <span className="truncate text-2xs text-muted-foreground">
                            {item.description || item.id}
                          </span>
                        </button>
                      );
                    })}
                  </div>
                )}
              </section>
            )}

            <section className="flex flex-col gap-2" data-testid="plugins-custom-list">
              <div className="flex items-center justify-between px-1">
                <span className="text-xs font-semibold text-muted-foreground">
                  {t('plugins.ext_section_custom')}
                </span>
                <span className="font-mono text-2xs text-muted-foreground">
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
                              'shrink-0 rounded-sm px-2 py-1 font-mono text-3xs',
                              item.loaded
                                ? 'bg-status-ok-subtle text-status-ok-fg'
                                : 'bg-muted text-muted-foreground'
                            )}
                          >
                            {item.loaded ? t('plugins.staged') : t('plugins.not_loaded')}
                          </span>
                        </div>
                        <span className="font-mono text-2xs text-muted-foreground">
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
                <div className="flex flex-col gap-3 rounded-3xl border border-border bg-card p-4">
                  <div className="flex flex-wrap items-start justify-between gap-3">
                    <div className="flex min-w-0 flex-col gap-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <h3 className="text-sm font-semibold text-foreground">{activeTitle}</h3>
                        <Badge variant="outline" className="font-mono text-2xs">
                          <span>{selectedScripted ? 'java.snippet' : selectedPluginId}</span>
                        </Badge>
                        {selectedScripted?.method && (
                          <Badge variant="outline" className="font-mono text-2xs">
                            <span>#{selectedScripted.method}</span>
                          </Badge>
                        )}
                        {activeVersion && (
                          <span className="font-mono text-xs text-muted-foreground">
                            v{activeVersion}
                          </span>
                        )}
                        {selectedScripted ? (
                          <Badge variant="secondary">
                            <span>{t('plugins.ext_scripted_badge')}</span>
                          </Badge>
                        ) : selectedExtension && !selectedExtension.supported ? (
                          <Badge
                            variant="secondary"
                            className="bg-status-warn-subtle text-status-warn-fg"
                          >
                            {t('plugins.unsupported_badge')}
                          </Badge>
                        ) : (
                          <Badge variant={activeLoaded ? 'secondary' : 'outline'}>
                            {activeLoaded ? t('plugins.staged') : t('plugins.not_loaded')}
                          </Badge>
                        )}
                      </div>
                      <p className="text-xs leading-relaxed text-muted-foreground">{activeDesc}</p>
                      {(selectedExtension?.variant || activeCachedInfo) && (
                        <div className="flex flex-wrap items-center gap-3 font-mono text-2xs text-muted-foreground">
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

                    {selectedScripted ? (
                      <div className="flex items-center gap-1">
                        <Button
                          size="xs"
                          variant="outline"
                          data-testid={`edit-scripted-plugin-${selectedScripted.id}`}
                          onClick={() => openEditScriptedModal(selectedScripted)}
                        >
                          <HugeiconsIcon
                            icon={PencilEdit01Icon}
                            strokeWidth={2}
                            data-icon="inline-start"
                          />
                          {t('plugins.ext_scripted_edit')}
                        </Button>
                        <Button
                          size="xs"
                          variant="destructive-ghost"
                          data-testid={`delete-scripted-plugin-${selectedScripted.id}`}
                          onClick={() => setDeleteScriptedTarget(selectedScripted)}
                        >
                          <HugeiconsIcon
                            icon={Delete02Icon}
                            strokeWidth={2}
                            data-icon="inline-start"
                          />
                          {t('plugins.ext_scripted_delete')}
                        </Button>
                      </div>
                    ) : (
                      !offlineCachedMode &&
                      !isEphemeral &&
                      activeLoaded &&
                      selectedExtension?.supported !== false && (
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
                      )
                    )}
                  </div>

                  <div className="border-t border-border/70 pt-3">
                    {selectedExtension && !selectedExtension.supported ? (
                      <Alert variant="warning" data-testid="extension-plugin-unsupported">
                        <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} />
                        <AlertDescription>
                          {t(unsupportedReasonKey(selectedExtension.unsupported_reason))}
                        </AlertDescription>
                      </Alert>
                    ) : (
                      renderSelectedForm()
                    )}
                  </div>
                </div>

                {liveRun &&
                  (liveRun.pluginId === selectedPluginId ||
                    (selectedScripted && liveRun.pluginId === selectedScripted.name)) && (
                    <PluginLiveRunStatus
                      pluginId={liveRun.pluginId}
                      startedAtMs={liveRun.startedAtMs}
                      onCancel={handleCancelExecute}
                    />
                  )}

                {activeExecCancelled && !activeExecError && (
                  <Alert
                    role="status"
                    className="border-status-warn-border bg-status-warn-subtle"
                    data-testid="plugin-exec-cancelled"
                  >
                    <HugeiconsIcon
                      icon={Cancel01Icon}
                      strokeWidth={2}
                      className="text-status-warn-fg"
                    />
                    <AlertDescription className="text-xs text-status-warn-fg">
                      {t('plugins.request_cancelled')}
                    </AlertDescription>
                  </Alert>
                )}

                {activeExecError && (
                  <Alert variant="destructive" data-testid="plugin-exec-error">
                    <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                    <AlertDescription className="text-xs">{activeExecError}</AlertDescription>
                  </Alert>
                )}

                {activeScriptedResult && (
                  <>
                    <div
                      data-testid="plugin-scripted-result-card"
                      className="flex flex-col gap-3 rounded-3xl border border-border bg-card p-4 text-xs"
                    >
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <div className="flex items-center gap-2">
                          <HugeiconsIcon
                            icon={
                              activeScriptedResult.status === 'ok'
                                ? CheckmarkCircle02Icon
                                : AlertCircleIcon
                            }
                            strokeWidth={2}
                            className={cn(
                              'size-4',
                              activeScriptedResult.status === 'ok'
                                ? 'text-status-ok'
                                : 'text-destructive'
                            )}
                          />
                          <span className="font-semibold text-foreground">
                            {t('plugins.ext_latest_result')}
                          </span>
                          {activeScriptedResult.data?.class_name && (
                            <code className="font-mono text-2xs text-muted-foreground">
                              {activeScriptedResult.data.class_name}
                              {activeScriptedResult.data.method
                                ? `#${activeScriptedResult.data.method}`
                                : ''}
                            </code>
                          )}
                        </div>
                        <span className="font-mono text-2xs text-muted-foreground">
                          cache_hit={activeScriptedResult.cache_hit ? '1' : '0'} ·{' '}
                          {activeScriptedResult.duration_ms} ms
                        </span>
                      </div>

                      {activeScriptedResult.data?.result !== undefined &&
                        activeScriptedResult.data.result !== '' && (
                          <div className="flex flex-col gap-1">
                            <div className="flex items-center justify-between gap-2">
                              <span className="text-2xs font-medium text-muted-foreground">
                                {t('je.result_return_value')}
                              </span>
                              <Button
                                type="button"
                                size="xs"
                                variant="ghost"
                                onClick={() =>
                                  void handleCopyPlaintext(activeScriptedResult.data?.result ?? '')
                                }
                              >
                                <HugeiconsIcon
                                  icon={Copy01Icon}
                                  strokeWidth={2}
                                  data-icon="inline-start"
                                />
                                {t('je.copy_output')}
                              </Button>
                            </div>
                            <ScrollArea
                              variant="compact"
                              className="max-h-64 rounded-md border border-border/60 bg-background"
                              viewportClassName="p-2"
                            >
                              <pre
                                data-testid="plugin-scripted-result-value"
                                className="whitespace-pre-wrap break-all font-mono text-xs text-foreground"
                              >
                                {activeScriptedResult.data.result}
                              </pre>
                            </ScrollArea>
                          </div>
                        )}

                      <div className="grid grid-cols-1 gap-2 md:grid-cols-2">
                        <div
                          className="flex flex-col gap-1 rounded-md border border-border/60 bg-background/70 p-2"
                          data-testid="plugin-scripted-result-stdout"
                        >
                          <div className="flex items-center justify-between gap-2">
                            <span className="font-mono text-3xs font-medium text-muted-foreground">
                              {t('je.result_stdout')}
                            </span>
                            {(activeScriptedResult.data?.stdout ??
                              activeScriptedResult.data?.buffered_output) && (
                              <Button
                                type="button"
                                size="xs"
                                variant="ghost"
                                onClick={() =>
                                  void handleCopyPlaintext(
                                    activeScriptedResult.data?.stdout ??
                                      activeScriptedResult.data?.buffered_output ??
                                      ''
                                  )
                                }
                              >
                                <HugeiconsIcon
                                  icon={Copy01Icon}
                                  strokeWidth={2}
                                  data-icon="inline-start"
                                />
                                {t('je.copy_output')}
                              </Button>
                            )}
                          </div>
                          {(activeScriptedResult.data?.stdout ??
                          activeScriptedResult.data?.buffered_output) ? (
                            <ScrollArea
                              variant="compact"
                              className="max-h-56"
                              viewportClassName="p-1"
                            >
                              <pre className="whitespace-pre-wrap break-all font-mono text-2xs text-foreground">
                                {activeScriptedResult.data?.stdout ??
                                  activeScriptedResult.data?.buffered_output}
                              </pre>
                            </ScrollArea>
                          ) : (
                            <span className="font-mono text-3xs text-muted-foreground">
                              {t('je.result_stream_empty')}
                            </span>
                          )}
                        </div>

                        <div
                          className="flex flex-col gap-1 rounded-md border border-border/60 bg-background/70 p-2"
                          data-testid="plugin-scripted-result-stderr"
                        >
                          <div className="flex items-center justify-between gap-2">
                            <span className="font-mono text-3xs font-medium text-muted-foreground">
                              {t('je.result_stderr')}
                            </span>
                            {activeScriptedResult.data?.stderr && (
                              <Button
                                type="button"
                                size="xs"
                                variant="ghost"
                                onClick={() =>
                                  void handleCopyPlaintext(activeScriptedResult.data?.stderr ?? '')
                                }
                              >
                                <HugeiconsIcon
                                  icon={Copy01Icon}
                                  strokeWidth={2}
                                  data-icon="inline-start"
                                />
                                {t('je.copy_output')}
                              </Button>
                            )}
                          </div>
                          {activeScriptedResult.data?.stderr ? (
                            <ScrollArea
                              variant="compact"
                              className="max-h-56"
                              viewportClassName="p-1"
                            >
                              <pre className="whitespace-pre-wrap break-all font-mono text-2xs text-destructive">
                                {activeScriptedResult.data.stderr}
                              </pre>
                            </ScrollArea>
                          ) : (
                            <span className="font-mono text-3xs text-muted-foreground">
                              {t('je.result_stream_empty')}
                            </span>
                          )}
                        </div>
                      </div>

                      {(activeScriptedResult.data?.exception_class ||
                        activeScriptedResult.data?.stack_trace) && (
                        <div className="flex flex-col gap-1">
                          <span className="font-semibold text-destructive">
                            {t('je.exception_title')}: {activeScriptedResult.data.exception_class}{' '}
                            {activeScriptedResult.data.exception_message}
                          </span>
                          {activeScriptedResult.data.stack_trace && (
                            <ScrollArea
                              variant="compact"
                              className="max-h-56 rounded-md bg-status-danger-subtle"
                              viewportClassName="p-2"
                            >
                              <pre className="whitespace-pre-wrap break-all font-mono text-2xs text-status-danger-fg">
                                {activeScriptedResult.data.stack_trace}
                              </pre>
                            </ScrollArea>
                          )}
                        </div>
                      )}

                      {(activeScriptedResult.data?.compile?.diagnostics?.length ?? 0) > 0 && (
                        <div className="flex flex-col gap-1">
                          <span className="font-semibold text-foreground">
                            {t('je.diagnostics_title')}
                          </span>
                          <ul className="flex flex-col gap-1 font-mono text-2xs">
                            {activeScriptedResult.data!.compile.diagnostics.map((d, idx) => (
                              <li
                                key={`${d.line}-${d.column}-${idx}`}
                                className={cn(
                                  'rounded-sm px-2 py-1',
                                  d.kind === 'ERROR'
                                    ? 'bg-status-danger-subtle text-status-danger-fg'
                                    : 'bg-muted text-muted-foreground'
                                )}
                              >
                                [{d.kind}] L{d.user_line || d.line}:{d.column} {d.message}
                              </li>
                            ))}
                          </ul>
                        </div>
                      )}
                    </div>
                    {activeScriptedResult.logs && activeScriptedResult.logs.length > 0 && (
                      <PluginRunLogPanel
                        logs={activeScriptedResult.logs}
                        status={activeScriptedResult.status === 'ok' ? 'success' : 'error'}
                        runId={activeScriptedResult.run_id}
                      />
                    )}
                  </>
                )}

                {activeExecResult && (
                  <>
                    <PluginExecutionResultCard
                      response={activeExecResult}
                      siteId={site.id}
                      onOpenPathInFiles={onOpenPathInFiles}
                    />
                    {activeExecResult.logs && activeExecResult.logs.length > 0 && (
                      <PluginRunLogPanel
                        logs={activeExecResult.logs}
                        status={activeExecResult.status}
                        runId={activeExecResult.run_id}
                        startedAt={activeExecResult.started_at}
                      />
                    )}
                  </>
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
              siteId={site.id}
              hasSelectedPlugin={Boolean(selectedPluginId)}
              scope={historyScope}
              onScopeChange={setHistoryScope}
              onOpenPathInFiles={onOpenPathInFiles}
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
                  <span className="font-mono text-2xs text-muted-foreground">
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

      {/* Unload Single or All Cached Plugins Confirmation */}
      <AlertDialog
        open={Boolean(unloadTarget)}
        onOpenChange={(open) => {
          if (!open && !busyKey) setUnloadTarget(null);
        }}
      >
        <AlertDialogContent data-testid="plugins-unload-one-dialog">
          <AlertDialogHeader>
            <AlertDialogTitle>
              {unloadTarget === '*'
                ? t('plugins.unload_all_title')
                : t('plugins.unload_one_title', { id: unloadTarget || '' })}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {unloadTarget === '*'
                ? t('plugins.unload_all_desc', {
                    count: cacheWatermark?.used ?? data?.plugins.length ?? 0,
                    name: site.name,
                  })
                : t('plugins.unload_one_desc', {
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
              {unloadTarget === '*' ? t('plugins.unload_all') : t('plugins.unload')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      {/* Edit Scripted Plugin Dialog */}
      <Dialog
        open={Boolean(editScriptedTarget)}
        onOpenChange={(open) => {
          if (!open) setEditScriptedTarget(null);
        }}
      >
        <DialogContent className="sm:max-w-2xl" data-testid="plugins-edit-scripted-dialog">
          <DialogHeader>
            <DialogTitle>{t('plugins.ext_scripted_edit_title')}</DialogTitle>
          </DialogHeader>
          <form onSubmit={handleSaveEditedScripted} className="flex flex-col gap-4">
            {editScriptError && (
              <Alert variant="destructive">
                <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                <AlertDescription>{editScriptError}</AlertDescription>
              </Alert>
            )}
            <FieldGroup>
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Field>
                  <FieldLabel htmlFor="edit-script-name">{t('je.script_plugin_name')}</FieldLabel>
                  <Input
                    id="edit-script-name"
                    size="sm"
                    value={editScriptName}
                    onChange={(e) => {
                      setEditScriptName(e.target.value);
                      setEditScriptError('');
                    }}
                    required
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="edit-script-method">
                    {t('je.script_plugin_method')}
                  </FieldLabel>
                  <Input
                    id="edit-script-method"
                    size="sm"
                    className="font-mono"
                    value={editScriptMethod}
                    onChange={(e) => setEditScriptMethod(e.target.value)}
                  />
                </Field>
              </div>
              <Field>
                <FieldLabel htmlFor="edit-script-desc">{t('je.script_plugin_desc')}</FieldLabel>
                <Input
                  id="edit-script-desc"
                  size="sm"
                  value={editScriptDesc}
                  onChange={(e) => setEditScriptDesc(e.target.value)}
                />
              </Field>
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Field>
                  <FieldLabel htmlFor="edit-script-parent-kind">{t('je.parent_loader')}</FieldLabel>
                  <NativeSelect
                    id="edit-script-parent-kind"
                    size="sm"
                    className="w-full"
                    data-testid="plugins-edit-script-parent-kind"
                    value={editScriptParentKind}
                    onChange={(e) => {
                      setEditScriptParentKind(e.target.value as JavaExecUiParentMode);
                      setEditScriptError('');
                    }}
                  >
                    <NativeSelectOption value="tccl">
                      {t('je.parent_tccl_short')}
                    </NativeSelectOption>
                    <NativeSelectOption value="system">
                      {t('je.parent_system_short')}
                    </NativeSelectOption>
                    <NativeSelectOption value="jdk_only">
                      {t('je.parent_jdk_only_short')}
                    </NativeSelectOption>
                    <NativeSelectOption value="loader">
                      {t('je.parent_loader_id_tab')}
                    </NativeSelectOption>
                    <NativeSelectOption value="jars">
                      {t('je.parent_jars_label')}
                    </NativeSelectOption>
                  </NativeSelect>
                </Field>
                <Field>
                  <FieldLabel htmlFor="edit-script-target-release">
                    {t('je.target_release')}
                  </FieldLabel>
                  <NativeSelect
                    id="edit-script-target-release"
                    size="sm"
                    className="w-full font-mono"
                    data-testid="plugins-edit-script-target-release"
                    value={editScriptTargetRelease}
                    onChange={(e) => setEditScriptTargetRelease(e.target.value)}
                  >
                    <NativeSelectOption value="auto">
                      {t('je.script_target_auto')}
                    </NativeSelectOption>
                    {[5, 6, 7, 8, 11, 17, 21].map((rel) => (
                      <NativeSelectOption key={rel} value={String(rel)}>
                        {t('je.java_release_option', { release: String(rel) })}
                      </NativeSelectOption>
                    ))}
                  </NativeSelect>
                </Field>
              </div>
              {editScriptParentKind === 'loader' && (
                <Field>
                  <FieldLabel htmlFor="edit-script-parent-loader-id">
                    {t('je.parent_loader_id_label')}
                  </FieldLabel>
                  <Input
                    id="edit-script-parent-loader-id"
                    size="sm"
                    className="font-mono"
                    data-testid="plugins-edit-script-parent-loader-id"
                    placeholder={t('je.parent_loader_id_ph')}
                    value={editScriptParentLoaderId}
                    onChange={(e) => {
                      setEditScriptParentLoaderId(e.target.value);
                      setEditScriptError('');
                    }}
                  />
                </Field>
              )}
              {editScriptParentKind === 'jars' && (
                <Field>
                  <FieldLabel htmlFor="edit-script-parent-jar-ids">
                    {t('je.parent_jar_id_label')}
                  </FieldLabel>
                  <Input
                    id="edit-script-parent-jar-ids"
                    size="sm"
                    className="font-mono"
                    data-testid="plugins-edit-script-parent-jar-ids"
                    placeholder={t('je.parent_jars_manual_ph')}
                    value={editScriptParentJarIds}
                    onChange={(e) => {
                      setEditScriptParentJarIds(e.target.value);
                      setEditScriptError('');
                    }}
                  />
                </Field>
              )}
              <Field>
                <FieldLabel htmlFor="edit-script-source">
                  {t('plugins.ext_scripted_source_label')}
                </FieldLabel>
                <Textarea
                  id="edit-script-source"
                  rows={6}
                  className="font-mono text-xs"
                  value={editScriptSource}
                  onChange={(e) => setEditScriptSource(e.target.value)}
                  required
                />
              </Field>
            </FieldGroup>

            <div className="flex flex-col gap-2">
              <div className="flex items-center justify-between gap-2">
                <span className="text-xs font-medium text-foreground">
                  {t('je.script_plugin_params_title')}
                </span>
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  onClick={() =>
                    setEditScriptParams((prev) => [
                      ...prev,
                      {
                        key: '',
                        label: '',
                        type: 'string',
                        defaultValue: '',
                        options: '',
                        required: false,
                      },
                    ])
                  }
                >
                  <HugeiconsIcon icon={PlusSignIcon} strokeWidth={2} data-icon="inline-start" />
                  <span>{t('je.script_plugin_add_param')}</span>
                </Button>
              </div>
              {editScriptParams.length > 0 && (
                <ScrollArea
                  variant="compact"
                  className="max-h-44 rounded-md border border-border/70"
                  viewportClassName="flex flex-col gap-2 p-2"
                >
                  {editScriptParams.map((row, idx) => (
                    <div
                      key={idx}
                      className="grid grid-cols-1 gap-2 rounded-md border border-border/60 bg-background p-2 sm:grid-cols-[1fr_1fr_104px_1fr_auto_auto]"
                    >
                      <Input
                        size="sm"
                        className="font-mono"
                        aria-label={t('je.script_plugin_param_key')}
                        placeholder={t('je.script_plugin_param_key')}
                        value={row.key}
                        onChange={(e) => {
                          const next = editScriptParams.slice();
                          next[idx] = { ...row, key: e.target.value };
                          setEditScriptParams(next);
                        }}
                      />
                      <Input
                        size="sm"
                        aria-label={t('je.script_plugin_param_label')}
                        placeholder={t('je.script_plugin_param_label')}
                        value={row.label}
                        onChange={(e) => {
                          const next = editScriptParams.slice();
                          next[idx] = { ...row, label: e.target.value };
                          setEditScriptParams(next);
                        }}
                      />
                      <NativeSelect
                        size="sm"
                        aria-label={t('je.script_plugin_param_type')}
                        value={row.type}
                        onChange={(e) => {
                          const next = editScriptParams.slice();
                          next[idx] = { ...row, type: e.target.value as PluginArgType };
                          setEditScriptParams(next);
                        }}
                      >
                        <NativeSelectOption value="string">
                          {t('je.script_param_type_string')}
                        </NativeSelectOption>
                        <NativeSelectOption value="textarea">
                          {t('je.script_param_type_textarea')}
                        </NativeSelectOption>
                        <NativeSelectOption value="number">
                          {t('je.script_param_type_number')}
                        </NativeSelectOption>
                        <NativeSelectOption value="boolean">
                          {t('je.script_param_type_boolean')}
                        </NativeSelectOption>
                        <NativeSelectOption value="select">
                          {t('je.script_param_type_select')}
                        </NativeSelectOption>
                      </NativeSelect>
                      <Input
                        size="sm"
                        className="font-mono"
                        aria-label={t('je.script_plugin_param_default')}
                        placeholder={t('je.script_plugin_param_default')}
                        value={row.defaultValue}
                        onChange={(e) => {
                          const next = editScriptParams.slice();
                          next[idx] = { ...row, defaultValue: e.target.value };
                          setEditScriptParams(next);
                        }}
                      />
                      <label className="flex items-center gap-1 px-1 text-2xs text-foreground">
                        <Checkbox
                          checked={row.required}
                          onCheckedChange={(checked) => {
                            const next = editScriptParams.slice();
                            next[idx] = { ...row, required: checked };
                            setEditScriptParams(next);
                          }}
                        />
                        <span>{t('je.script_plugin_param_required')}</span>
                      </label>
                      <Button
                        type="button"
                        size="icon-xs"
                        variant="ghost"
                        aria-label={t('je.script_plugin_param_remove')}
                        onClick={() =>
                          setEditScriptParams(editScriptParams.filter((_, i) => i !== idx))
                        }
                      >
                        <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} />
                      </Button>
                      {row.type === 'select' && (
                        <Input
                          size="sm"
                          className="font-mono sm:col-span-full"
                          aria-label={t('je.script_plugin_param_options')}
                          placeholder={t('je.script_plugin_param_options')}
                          data-testid={`plugins-edit-script-param-options-${idx}`}
                          value={row.options}
                          onChange={(e) => {
                            const next = editScriptParams.slice();
                            next[idx] = { ...row, options: e.target.value };
                            setEditScriptParams(next);
                          }}
                        />
                      )}
                    </div>
                  ))}
                </ScrollArea>
              )}
            </div>

            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => setEditScriptedTarget(null)}
              >
                {t('common.cancel')}
              </Button>
              <Button type="submit" size="sm" data-testid="plugins-edit-scripted-submit">
                {t('common.save')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Delete Scripted Plugin Confirmation */}
      <AlertDialog
        open={Boolean(deleteScriptedTarget)}
        onOpenChange={(open) => {
          if (!open) setDeleteScriptedTarget(null);
        }}
      >
        <AlertDialogContent data-testid="plugins-delete-scripted-dialog">
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t('plugins.ext_scripted_delete_title', {
                name: deleteScriptedTarget?.name || '',
              })}
            </AlertDialogTitle>
            <AlertDialogDescription>{t('plugins.ext_scripted_delete_desc')}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel onClick={() => setDeleteScriptedTarget(null)}>
              {t('common.cancel')}
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              data-testid="plugins-confirm-delete-scripted-btn"
              onClick={handleConfirmDeleteScripted}
            >
              {t('plugins.ext_scripted_delete')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      {/* Shiro Key Set Confirmation */}
      <AlertDialog
        open={Boolean(pendingShiroSetPayload)}
        onOpenChange={(open) => {
          if (!open && executingPluginId !== 'java.shiro_key') {
            setPendingShiroSetPayload(null);
          }
        }}
      >
        <AlertDialogContent data-testid="plugin-shiro-set-confirm-dialog">
          <AlertDialogHeader>
            <AlertDialogTitle>{t('plugins.shiro_set_confirm_title')}</AlertDialogTitle>
            <AlertDialogDescription>{t('plugins.shiro_set_confirm_desc')}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel
              disabled={executingPluginId === 'java.shiro_key'}
              onClick={() => setPendingShiroSetPayload(null)}
            >
              {t('common.cancel')}
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={executingPluginId === 'java.shiro_key' || !pendingShiroSetPayload}
              data-testid="plugin-shiro-set-confirm-btn"
              onClick={() => {
                const payload = pendingShiroSetPayload;
                setPendingShiroSetPayload(null);
                if (payload) void handleExecutePlugin(payload);
              }}
            >
              {t('plugins.shiro_set_confirm_action')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
};
