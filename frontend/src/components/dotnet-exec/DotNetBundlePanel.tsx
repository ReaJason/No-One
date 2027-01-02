import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { PlayIcon, RefreshIcon, Upload01Icon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, formatErrorHint } from '@/api';
import { formatBytes } from '@/components/diagnostics/formatters';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Field, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { ScrollArea } from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Switch } from '@/components/ui/switch';
import { Textarea } from '@/components/ui/textarea';
import { DisabledTooltipWrapper } from '@/components/ui/tooltip';
import {
  buildDotNetExecParentSpec,
  bytesToBase64,
  parseNonEmptyLines,
} from '@/lib/dotnet/dotnetExecHelpers';
import { useI18n } from '@/lib/i18n';
import type {
  DotNetBundleAssemblyItem,
  DotNetBundleHandle,
  DotNetBundleResourceItem,
  DotNetBundleTypeItem,
  DotNetExecEnvelope,
  DotNetExecParentKind,
} from '@/types';
import { useExecPanelOp } from '@/hooks/useExecPanelOp';
import type { DotNetExecConfirmState } from './DotNetExecConfirmDialog';

export interface BundlePrefill {
  nonce: number;
  bundleId?: string;
  assemblyName?: string;
  typeName?: string;
  method?: string;
  argsText?: string;
  stagedArtifactId?: string;
  stagedBytesB64?: string;
  stagedLabel?: string;
}

interface Props {
  siteId: string;
  offlineCachedMode: boolean;
  handles: DotNetBundleHandle[];
  isDotNetFramework?: boolean;
  isWindowsTarget?: boolean;
  onHandlesChange: (handles: DotNetBundleHandle[]) => void;
  onEnvelope: (env: DotNetExecEnvelope) => void;
  onError: (msg: string | null) => void;
  onRequestConfirm: (state: DotNetExecConfirmState) => void;
  onAfterRun?: () => void;
  onBusyChange?: (busy: boolean) => void;
  initialAction?: 'bundle_list';
  onInitialActionHandled?: () => void;
  prefill?: BundlePrefill | null;
}

export const DotNetBundlePanel: React.FC<Props> = ({
  siteId,
  offlineCachedMode,
  handles,
  isDotNetFramework = false,
  isWindowsTarget = false,
  onHandlesChange,
  onEnvelope,
  onError,
  onRequestConfirm,
  onAfterRun,
  onBusyChange,
  initialAction,
  onInitialActionHandled,
  prefill,
}) => {
  const { t, locale } = useI18n();
  const { busy, mountedRef, beginOp } = useExecPanelOp(siteId, onBusyChange);
  const [mode, setMode] = useState<'memory' | 'disk'>('memory');
  const [diskPath, setDiskPath] = useState('');
  const [bundleB64, setBundleB64] = useState('');
  const [stagedArtifactId, setStagedArtifactId] = useState('');
  const [label, setLabel] = useState('');
  const [tfm, setTfm] = useState('');
  const [dragActive, setDragActive] = useState(false);
  const [fileInfo, setFileInfo] = useState('');

  const [parentKind, setParentKind] = useState<DotNetExecParentKind>('target_default');

  useEffect(() => {
    if (isDotNetFramework && parentKind === 'bcl_only') {
      setParentKind('target_default');
    }
  }, [isDotNetFramework, parentKind]);
  const [manualParentBundleIds, setManualParentBundleIds] = useState('');

  const [selectedBundleId, setSelectedBundleId] = useState('');
  const [query, setQuery] = useState('');
  const [offset, setOffset] = useState(0);
  const [limit] = useState(200);
  const [assemblies, setAssemblies] = useState<Array<string | DotNetBundleAssemblyItem>>([]);
  const [types, setTypes] = useState<Array<string | DotNetBundleTypeItem>>([]);
  const [resources, setResources] = useState<Array<string | DotNetBundleResourceItem>>([]);

  const [invokeAssembly, setInvokeAssembly] = useState('');
  const [invokeType, setInvokeType] = useState('');
  const [invokeMethod, setInvokeMethod] = useState('');
  const [invokeArgs, setInvokeArgs] = useState('');
  const [captureConsole, setCaptureConsole] = useState(true);
  const [timeoutMs, setTimeoutMs] = useState('15000');
  const [invokeResult, setInvokeResult] = useState<Record<string, unknown> | null>(null);

  const fileInputRef = useRef<HTMLInputElement | null>(null);

  useEffect(() => {
    if (handles.length === 0) {
      setSelectedBundleId('');
      return;
    }
    setSelectedBundleId((prev) =>
      handles.some((h) => h.bundle_id === prev) ? prev : handles[0].bundle_id
    );
  }, [handles]);

  useEffect(() => {
    if (!prefill) return;
    if (prefill.bundleId) setSelectedBundleId(prefill.bundleId);
    if (prefill.assemblyName !== undefined) setInvokeAssembly(prefill.assemblyName);
    if (prefill.typeName !== undefined) setInvokeType(prefill.typeName);
    if (prefill.method !== undefined) setInvokeMethod(prefill.method);
    if (prefill.argsText !== undefined) setInvokeArgs(prefill.argsText);
    if (prefill.stagedArtifactId) setStagedArtifactId(prefill.stagedArtifactId);
    if (prefill.stagedBytesB64) {
      setMode('memory');
      setBundleB64(prefill.stagedBytesB64);
    }
    if (prefill.stagedLabel) setLabel(prefill.stagedLabel);
  }, [prefill]);

  const controlsDisabled = offlineCachedMode || busy;
  const resolvedParent = useMemo(
    () =>
      buildDotNetExecParentSpec({
        kind: parentKind,
        manualBundleIds: manualParentBundleIds,
      }),
    [manualParentBundleIds, parentKind]
  );

  const refreshBundles = useCallback(async () => {
    if (offlineCachedMode) return;
    const op = beginOp();
    onError(null);
    try {
      const env = await api.inspectDotNetBundle(siteId, { action: 'list_bundles' });
      if (!op.isCurrent()) return;
      onEnvelope(env);
      const list = (env.data?.bundles as DotNetBundleHandle[] | undefined) ?? [];
      onHandlesChange(list);
      if (env.status !== 'ok' && env.error_message) {
        onError(`${env.error_code ?? 'error'}: ${env.error_message}`);
      }
    } catch (err) {
      if (op.isCurrent()) {
        onError(formatErrorHint(err, locale));
      }
    } finally {
      op.end();
    }
  }, [beginOp, locale, offlineCachedMode, onEnvelope, onError, onHandlesChange, siteId]);

  useEffect(() => {
    if (initialAction !== 'bundle_list') return;
    onInitialActionHandled?.();
    if (!offlineCachedMode) {
      void refreshBundles();
    }
  }, [initialAction, offlineCachedMode, onInitialActionHandled, refreshBundles]);

  const handleFileLoad = async (file: File) => {
    if (controlsDisabled) return;
    const buf = new Uint8Array(await file.arrayBuffer());
    if (!mountedRef.current) return;
    setMode('memory');
    setBundleB64(bytesToBase64(buf));
    setStagedArtifactId('');
    if (!label.trim()) setLabel(file.name);
    setFileInfo(`${file.name} (${formatBytes(buf.byteLength)})`);
  };

  const executeLoad = async (useArtifactOnly: boolean) => {
    if (offlineCachedMode || !resolvedParent.spec) return;
    const op = beginOp();
    onError(null);
    try {
      const env = await api.loadDotNetBundle(siteId, {
        mode: useArtifactOnly ? 'memory' : mode,
        path: mode === 'disk' && !useArtifactOnly ? diskPath.trim() : undefined,
        bundle_bytes_b64:
          mode === 'memory' && !useArtifactOnly && bundleB64.trim() ? bundleB64.trim() : undefined,
        artifact_id: useArtifactOnly ? stagedArtifactId : undefined,
        label: label.trim() || undefined,
        tfm: tfm.trim() || undefined,
        parent: resolvedParent.spec,
      });
      if (!op.isCurrent()) return;
      onEnvelope(env);
      if (env.status === 'ok') {
        const bid = typeof env.data?.bundle_id === 'string' ? env.data.bundle_id : '';
        if (bid) setSelectedBundleId(bid);
        await refreshBundles();
        if (!op.isAlive()) return;
        onAfterRun?.();
      } else if (env.error_message) {
        onError(`${env.error_code ?? 'error'}: ${env.error_message}`);
      }
    } catch (err) {
      if (op.isCurrent()) {
        onError(formatErrorHint(err, locale));
      }
    } finally {
      op.end();
    }
  };

  const handleLoadClick = (useArtifactOnly = false) => {
    if (controlsDisabled || resolvedParent.error) return;
    const target = useArtifactOnly
      ? stagedArtifactId
      : mode === 'disk'
        ? diskPath.trim()
        : label.trim() || 'memory bundle';
    onRequestConfirm({
      title: t('de.bundle_confirm_load_title'),
      description: t('de.bundle_confirm_load_desc', { target, mode }),
      opsecOperation: 'dotnet.code_exec.bundle_load',
      destructive: mode === 'disk',
      onConfirm: () => executeLoad(useArtifactOnly),
    });
  };

  const handleInspect = async (
    action: 'list_assemblies' | 'list_types' | 'list_resources',
    bundleIdOverride?: string
  ) => {
    const target = bundleIdOverride || selectedBundleId;
    if (controlsDisabled || !target) return;
    const op = beginOp();
    onError(null);
    try {
      const env = await api.inspectDotNetBundle(siteId, {
        action,
        bundle_id: target,
        assembly_name: invokeAssembly.trim() || undefined,
        query: query.trim() || undefined,
        offset,
        limit,
      });
      if (!op.isCurrent()) return;
      onEnvelope(env);
      setSelectedBundleId(target);
      if (Array.isArray(env.data?.assemblies)) {
        setAssemblies((env.data.assemblies as Array<string | DotNetBundleAssemblyItem>).slice());
      }
      if (Array.isArray(env.data?.types)) {
        setTypes((env.data.types as Array<string | DotNetBundleTypeItem>).slice());
      }
      if (Array.isArray(env.data?.resources)) {
        setResources((env.data.resources as Array<string | DotNetBundleResourceItem>).slice());
      }
      if (env.status !== 'ok' && env.error_message) {
        onError(`${env.error_code ?? 'error'}: ${env.error_message}`);
      }
    } catch (err) {
      if (op.isCurrent()) {
        onError(formatErrorHint(err, locale));
      }
    } finally {
      op.end();
    }
  };

  const handleInvoke = async (action: 'invoke' | 'run_main') => {
    if (controlsDisabled || !selectedBundleId) return;
    const op = beginOp();
    onError(null);
    try {
      const timeoutVal = Number.parseInt(timeoutMs, 10);
      const env = await api.invokeDotNetBundle(siteId, {
        action,
        bundle_id: selectedBundleId,
        assembly_name: invokeAssembly.trim() || undefined,
        type_name: invokeType.trim() || undefined,
        method: action === 'invoke' ? invokeMethod.trim() || undefined : undefined,
        args: parseNonEmptyLines(invokeArgs),
        capture_console: captureConsole,
        timeout_ms: Number.isFinite(timeoutVal) && timeoutVal > 0 ? timeoutVal : undefined,
      });
      if (!op.isCurrent()) return;
      onEnvelope(env);
      setInvokeResult(env.data ?? null);
      if (env.status !== 'ok' && env.error_message) {
        onError(`${env.error_code ?? 'error'}: ${env.error_message}`);
      }
      onAfterRun?.();
    } catch (err) {
      if (op.isCurrent()) {
        onError(formatErrorHint(err, locale));
      }
    } finally {
      op.end();
    }
  };

  const executeUnload = async (bundleId: string, force: boolean) => {
    if (offlineCachedMode) return;
    const op = beginOp();
    onError(null);
    try {
      const env = await api.unloadDotNetBundle(siteId, { bundle_id: bundleId, force });
      if (!op.isCurrent()) return;
      onEnvelope(env);
      if (env.status === 'ok') {
        await refreshBundles();
        if (!op.isAlive()) return;
        onAfterRun?.();
      } else if (env.error_message) {
        onError(`${env.error_code ?? 'error'}: ${env.error_message}`);
      }
    } catch (err) {
      if (op.isCurrent()) {
        onError(formatErrorHint(err, locale));
      }
    } finally {
      op.end();
    }
  };

  const handleUnload = (bundleId: string, force: boolean) => {
    if (controlsDisabled) return;
    onRequestConfirm({
      title: force
        ? t('de.bundle_confirm_force_unload_title')
        : t('de.bundle_confirm_unload_title'),
      description: force
        ? t('de.bundle_confirm_force_unload_desc', { bundleId })
        : t('de.bundle_confirm_unload_desc', { bundleId }),
      opsecOperation: 'dotnet.code_exec.bundle_unload',
      destructive: force,
      onConfirm: () => executeUnload(bundleId, force),
    });
  };

  const loadMissing = mode === 'disk' ? !diskPath.trim() : !bundleB64.trim();

  return (
    <div className="flex flex-col gap-3" data-testid="dotnet-exec-bundle-panel">
      <section className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex min-w-0 flex-col gap-1">
            <h3 className="text-sm font-semibold text-foreground">{t('de.bundle_title')}</h3>
            <p className="text-xs text-muted-foreground">{t('de.bundle_desc')}</p>
          </div>
          <SegmentedControl
            size="sm"
            value={mode}
            disabled={controlsDisabled}
            onValueChange={(v) => setMode(v === 'disk' ? 'disk' : 'memory')}
          >
            <SegmentedControlItem value="memory" data-testid="dotnet-bundle-mode-memory">
              {t('de.bundle_mode_memory')}
            </SegmentedControlItem>
            <SegmentedControlItem value="disk" data-testid="dotnet-bundle-mode-disk">
              {t('de.bundle_mode_disk')}
            </SegmentedControlItem>
          </SegmentedControl>
        </div>

        {mode === 'disk' ? (
          <Field>
            <FieldLabel htmlFor="dotnet-bundle-disk-path">{t('de.bundle_disk_path')}</FieldLabel>
            <Input
              id="dotnet-bundle-disk-path"
              data-testid="dotnet-bundle-disk-path-input"
              className="font-mono"
              value={diskPath}
              onChange={(e) => setDiskPath(e.target.value)}
              placeholder={
                isWindowsTarget ? t('de.bundle_disk_ph_windows') : t('de.bundle_disk_ph')
              }
              disabled={controlsDisabled}
            />
          </Field>
        ) : (
          <div className="flex flex-col gap-3">
            <div
              onDragOver={(e) => {
                e.preventDefault();
                if (!controlsDisabled) setDragActive(true);
              }}
              onDragLeave={() => setDragActive(false)}
              onDrop={(e) => {
                e.preventDefault();
                setDragActive(false);
                if (controlsDisabled) return;
                const file = e.dataTransfer.files?.[0];
                if (file) void handleFileLoad(file);
              }}
              data-testid="dotnet-bundle-dropzone"
              className={cn(
                'flex flex-wrap items-center justify-between gap-3 rounded-lg border border-dashed p-3 text-xs transition-colors',
                dragActive ? 'border-primary bg-primary/5' : 'border-border bg-muted/20'
              )}
            >
              <div className="flex min-w-0 items-center gap-2">
                <HugeiconsIcon
                  icon={Upload01Icon}
                  strokeWidth={2}
                  className="size-4 shrink-0 text-muted-foreground"
                />
                <div className="flex min-w-0 flex-col gap-1">
                  <span className="font-medium text-foreground">{t('de.bundle_drop_title')}</span>
                  <span className="text-2xs text-muted-foreground">
                    {fileInfo || t('de.bundle_drop_desc')}
                  </span>
                </div>
              </div>
              <input
                ref={fileInputRef}
                type="file"
                accept=".dll,.zip,.nupkg"
                className="hidden"
                disabled={controlsDisabled}
                onChange={(e) => {
                  const file = e.target.files?.[0];
                  e.target.value = '';
                  if (file) void handleFileLoad(file);
                }}
                data-testid="dotnet-bundle-file-input"
              />
              <Button
                type="button"
                size="sm"
                variant="outline"
                disabled={controlsDisabled}
                onClick={() => fileInputRef.current?.click()}
              >
                {t('de.bundle_pick_file')}
              </Button>
            </div>

            <Field>
              <FieldLabel htmlFor="dotnet-bundle-b64">{t('de.bundle_b64_label')}</FieldLabel>
              <Textarea
                id="dotnet-bundle-b64"
                data-testid="dotnet-bundle-b64-input"
                rows={3}
                className="font-mono text-xs"
                value={bundleB64}
                onChange={(e) => setBundleB64(e.target.value)}
                disabled={controlsDisabled}
              />
            </Field>
          </div>
        )}

        <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
          <Field>
            <FieldLabel htmlFor="dotnet-bundle-label">{t('de.bundle_label_opt')}</FieldLabel>
            <Input
              id="dotnet-bundle-label"
              className="font-mono"
              value={label}
              onChange={(e) => setLabel(e.target.value)}
              disabled={controlsDisabled}
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="dotnet-bundle-tfm">{t('de.bundle_tfm_opt')}</FieldLabel>
            <Input
              id="dotnet-bundle-tfm"
              className="font-mono"
              value={tfm}
              onChange={(e) => setTfm(e.target.value)}
              placeholder={t('de.bundle_tfm_ph')}
              disabled={controlsDisabled}
            />
          </Field>
          <Field>
            <FieldLabel>{t('de.parent_kind_label')}</FieldLabel>
            <SegmentedControl
              size="sm"
              value={parentKind}
              disabled={controlsDisabled}
              onValueChange={setParentKind}
            >
              <SegmentedControlItem value="target_default">
                {t('de.parent_target_default')}
              </SegmentedControlItem>
              <DisabledTooltipWrapper
                reason={isDotNetFramework ? t('de.parent_bcl_only_net8_only') : undefined}
              >
                <SegmentedControlItem
                  value="bcl_only"
                  disabled={controlsDisabled || isDotNetFramework}
                >
                  {t('de.parent_bcl_only')}
                </SegmentedControlItem>
              </DisabledTooltipWrapper>
              <SegmentedControlItem value="bundle">{t('de.parent_bundle')}</SegmentedControlItem>
            </SegmentedControl>
          </Field>
        </div>

        {parentKind === 'bundle' && (
          <Field>
            <FieldLabel htmlFor="dotnet-bundle-parent-ids">
              {t('de.parent_bundle_ids_label')}
            </FieldLabel>
            <Input
              id="dotnet-bundle-parent-ids"
              className="font-mono"
              value={manualParentBundleIds}
              onChange={(e) => setManualParentBundleIds(e.target.value)}
              placeholder={t('de.parent_bundle_ids_ph')}
              disabled={controlsDisabled}
            />
          </Field>
        )}

        <div className="flex flex-wrap items-center gap-2">
          <Button
            type="button"
            data-testid="dotnet-bundle-load-btn"
            disabled={controlsDisabled || loadMissing || Boolean(resolvedParent.error)}
            onClick={() => handleLoadClick(false)}
          >
            {t('de.bundle_load_btn')}
          </Button>
          {stagedArtifactId && (
            <Button
              type="button"
              variant="secondary"
              data-testid="dotnet-bundle-load-staged-btn"
              disabled={controlsDisabled || Boolean(resolvedParent.error)}
              onClick={() => handleLoadClick(true)}
            >
              {t('de.bundle_load_staged_btn')}
            </Button>
          )}
          <Button
            type="button"
            variant="outline"
            data-testid="dotnet-bundle-refresh-btn"
            disabled={controlsDisabled}
            onClick={() => void refreshBundles()}
          >
            <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
            {t('de.bundle_refresh_btn')}
          </Button>
        </div>
      </section>

      {/* Active Bundles */}
      <section className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
        <div className="flex items-center justify-between gap-2">
          <h4 className="text-xs font-semibold text-foreground">
            {t('de.bundle_handles_title', { count: handles.length })}
          </h4>
        </div>
        {handles.length === 0 ? (
          <p className="text-xs text-muted-foreground">{t('de.bundle_no_handles')}</p>
        ) : (
          <div className="flex flex-col gap-2">
            {handles.map((h) => {
              const selected = h.bundle_id === selectedBundleId;
              return (
                <div
                  key={h.bundle_id}
                  data-testid={`dotnet-bundle-handle-${h.bundle_id}`}
                  className={cn(
                    'flex flex-wrap items-center justify-between gap-2 rounded-lg border p-2 text-xs',
                    selected ? 'border-primary bg-primary/5' : 'border-border bg-background'
                  )}
                >
                  <div className="flex min-w-0 flex-wrap items-center gap-2">
                    <code className="font-mono text-2xs font-semibold text-foreground">
                      {h.bundle_id}
                    </code>
                    <Badge variant="secondary" className="font-mono text-3xs">
                      <span className="truncate">{h.label}</span>
                    </Badge>
                    {h.selected_tfm && (
                      <Badge variant="outline" className="font-mono text-3xs">
                        <span className="truncate">{h.selected_tfm}</span>
                      </Badge>
                    )}
                    {typeof h.lease_count === 'number' && h.lease_count > 0 && (
                      <Badge variant="outline" className="font-mono text-3xs">
                        <span>{t('de.bundle_leases_badge', { count: h.lease_count })}</span>
                      </Badge>
                    )}
                  </div>
                  <div className="flex shrink-0 items-center gap-1">
                    <Button
                      type="button"
                      size="xs"
                      variant="outline"
                      disabled={controlsDisabled}
                      onClick={() => void handleInspect('list_assemblies', h.bundle_id)}
                    >
                      {t('de.bundle_inspect_btn')}
                    </Button>
                    <Button
                      type="button"
                      size="xs"
                      variant="ghost"
                      disabled={controlsDisabled}
                      onClick={() => handleUnload(h.bundle_id, false)}
                    >
                      {t('de.bundle_unload_btn')}
                    </Button>
                    <Button
                      type="button"
                      size="xs"
                      variant="destructive"
                      disabled={controlsDisabled}
                      onClick={() => handleUnload(h.bundle_id, true)}
                    >
                      {t('de.bundle_force_unload_btn')}
                    </Button>
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </section>

      {/* Inspect & Invoke Mounted Bundle */}
      <section className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
        <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
          <Field>
            <FieldLabel htmlFor="dotnet-bundle-query">{t('de.bundle_query_label')}</FieldLabel>
            <Input
              id="dotnet-bundle-query"
              className="font-mono"
              value={query}
              onChange={(e) => {
                setQuery(e.target.value);
                setOffset(0);
              }}
              placeholder={t('de.bundle_query_ph')}
              disabled={controlsDisabled}
            />
          </Field>
          <div className="flex flex-wrap items-end gap-2 md:col-span-2">
            <Button
              type="button"
              size="sm"
              variant="outline"
              data-testid="dotnet-bundle-list-assemblies-btn"
              disabled={controlsDisabled || !selectedBundleId}
              onClick={() => void handleInspect('list_assemblies')}
            >
              {t('de.bundle_list_assemblies_btn')}
            </Button>
            <Button
              type="button"
              size="sm"
              variant="outline"
              data-testid="dotnet-bundle-list-types-btn"
              disabled={controlsDisabled || !selectedBundleId}
              onClick={() => void handleInspect('list_types')}
            >
              {t('de.bundle_list_types_btn')}
            </Button>
            <Button
              type="button"
              size="sm"
              variant="outline"
              data-testid="dotnet-bundle-list-resources-btn"
              disabled={controlsDisabled || !selectedBundleId}
              onClick={() => void handleInspect('list_resources')}
            >
              {t('de.bundle_list_resources_btn')}
            </Button>
          </div>
        </div>

        {(assemblies.length > 0 || types.length > 0 || resources.length > 0) && (
          <ScrollArea
            variant="compact"
            className="max-h-48 rounded-md border border-border bg-muted/20"
            viewportClassName="flex flex-col gap-2 p-2"
          >
            {assemblies.map((a, idx) => {
              const name = typeof a === 'string' ? a : a.name;
              const entryPath = typeof a === 'string' ? undefined : a.entry_path;
              const sizeBytes = typeof a === 'string' ? undefined : a.size_bytes;
              return (
                <button
                  key={`${name}:${entryPath ?? idx}`}
                  type="button"
                  onClick={() => setInvokeAssembly(name)}
                  className="flex flex-wrap items-center justify-between gap-2 rounded-sm border border-border/60 bg-background px-2 py-1 text-start font-mono text-2xs hover:bg-muted"
                >
                  <span className="font-semibold text-foreground">{name}</span>
                  {(entryPath || typeof sizeBytes === 'number') && (
                    <span className="text-3xs text-muted-foreground">
                      {[entryPath, typeof sizeBytes === 'number' ? formatBytes(sizeBytes) : null]
                        .filter(Boolean)
                        .join(' · ')}
                    </span>
                  )}
                </button>
              );
            })}
            {types.map((tp, idx) => {
              const fullName = typeof tp === 'string' ? tp : tp.full_name || tp.name;
              const asmName = typeof tp === 'string' ? undefined : tp.assembly_name;
              return (
                <button
                  key={`${asmName ?? ''}:${fullName}:${idx}`}
                  type="button"
                  onClick={() => {
                    setInvokeType(fullName);
                    if (asmName && !invokeAssembly.trim()) {
                      setInvokeAssembly(asmName);
                    }
                  }}
                  className="flex flex-wrap items-center justify-between gap-2 rounded-sm border border-border/60 bg-background px-2 py-1 text-start font-mono text-2xs hover:bg-muted"
                >
                  <span className="text-foreground">{fullName}</span>
                  {asmName && <span className="text-3xs text-muted-foreground">{asmName}</span>}
                </button>
              );
            })}
            {resources.map((r, idx) => {
              const name = typeof r === 'string' ? r : r.name;
              const meta =
                typeof r === 'string'
                  ? ''
                  : [
                      r.kind,
                      r.source,
                      typeof r.size === 'number' && r.size > 0 ? formatBytes(r.size) : null,
                    ]
                      .filter(Boolean)
                      .join(' · ');
              return (
                <div
                  key={`${name}:${typeof r === 'string' ? idx : `${r.kind ?? ''}:${r.source ?? ''}:${idx}`}`}
                  className="flex flex-wrap items-center justify-between gap-2 font-mono text-2xs text-muted-foreground"
                >
                  <span className="text-foreground">{name}</span>
                  {meta && <span className="text-3xs text-muted-foreground">{meta}</span>}
                </div>
              );
            })}
          </ScrollArea>
        )}

        <div className="grid grid-cols-1 gap-3 md:grid-cols-4">
          <Field>
            <FieldLabel htmlFor="dotnet-bundle-asm">{t('de.bundle_assembly_label')}</FieldLabel>
            <Input
              id="dotnet-bundle-asm"
              className="font-mono"
              value={invokeAssembly}
              onChange={(e) => setInvokeAssembly(e.target.value)}
              disabled={controlsDisabled}
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="dotnet-bundle-type">{t('de.bundle_type_label')}</FieldLabel>
            <Input
              id="dotnet-bundle-type"
              className="font-mono"
              value={invokeType}
              onChange={(e) => setInvokeType(e.target.value)}
              disabled={controlsDisabled}
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="dotnet-bundle-method">{t('de.bundle_method_label')}</FieldLabel>
            <Input
              id="dotnet-bundle-method"
              className="font-mono"
              value={invokeMethod}
              onChange={(e) => setInvokeMethod(e.target.value)}
              disabled={controlsDisabled}
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="dotnet-bundle-timeout">{t('de.timeout_ms')}</FieldLabel>
            <Input
              id="dotnet-bundle-timeout"
              className="font-mono"
              value={timeoutMs}
              onChange={(e) => setTimeoutMs(e.target.value)}
              disabled={controlsDisabled}
            />
          </Field>
        </div>

        <Field>
          <FieldLabel htmlFor="dotnet-bundle-args">{t('de.bundle_args_label')}</FieldLabel>
          <Textarea
            id="dotnet-bundle-args"
            rows={2}
            className="font-mono text-xs"
            value={invokeArgs}
            onChange={(e) => setInvokeArgs(e.target.value)}
            disabled={controlsDisabled}
          />
        </Field>

        <div className="flex flex-wrap items-center justify-between gap-2">
          <Field orientation="horizontal" className="w-auto">
            <Switch
              id="dotnet-bundle-capture-console"
              checked={captureConsole}
              onCheckedChange={setCaptureConsole}
              disabled={controlsDisabled}
            />
            <FieldLabel
              htmlFor="dotnet-bundle-capture-console"
              className="cursor-pointer font-normal"
            >
              {t('de.capture_console')}
            </FieldLabel>
          </Field>
          <div className="flex items-center gap-2">
            <Button
              type="button"
              data-testid="dotnet-bundle-invoke-btn"
              disabled={controlsDisabled || !selectedBundleId}
              onClick={() => void handleInvoke('invoke')}
            >
              <HugeiconsIcon icon={PlayIcon} strokeWidth={2} data-icon="inline-start" />
              {t('de.bundle_invoke_btn')}
            </Button>
            <Button
              type="button"
              variant="secondary"
              data-testid="dotnet-bundle-run-main-btn"
              disabled={controlsDisabled || !selectedBundleId}
              onClick={() => void handleInvoke('run_main')}
            >
              {t('de.bundle_run_main_btn')}
            </Button>
          </div>
        </div>

        {invokeResult && (
          <ScrollArea
            variant="compact"
            className="max-h-48 rounded-md border border-border bg-muted/30"
            viewportClassName="p-2"
          >
            <pre
              data-testid="dotnet-bundle-result-json"
              className="whitespace-pre-wrap break-all font-mono text-2xs text-foreground"
            >
              {JSON.stringify(invokeResult, null, 2)}
            </pre>
          </ScrollArea>
        )}
      </section>
    </div>
  );
};
