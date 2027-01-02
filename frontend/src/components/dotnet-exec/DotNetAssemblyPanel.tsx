import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  Copy01Icon,
  PlayIcon,
  RefreshIcon,
  Upload01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, formatErrorHint } from '@/api';
import { formatBytes } from '@/components/diagnostics/formatters';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Field, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { ScrollArea } from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Switch } from '@/components/ui/switch';
import { Textarea } from '@/components/ui/textarea';
import { DisabledTooltipWrapper } from '@/components/ui/tooltip';
import { pushToast } from '@/components/ui/toast';
import { copyText } from '@/lib/clipboard';
import {
  buildDotNetExecParentSpec,
  bytesToBase64,
  decodeBase64Bytes,
  decodeHexBytes,
  inspectDotNetPEHeader,
  parseNonEmptyLines,
  type DotNetPEHeaderInfo,
} from '@/lib/dotnet/dotnetExecHelpers';
import { useI18n } from '@/lib/i18n';
import type {
  DotNetAssemblyData,
  DotNetAssemblyHandle,
  DotNetBundleHandle,
  DotNetExecEnvelope,
  DotNetExecParentKind,
} from '@/types';
import { useExecPanelOp } from '@/hooks/useExecPanelOp';
import type { DotNetExecConfirmState } from './DotNetExecConfirmDialog';

export interface AssemblyPrefill {
  nonce: number;
  asmId?: string;
  payloadB64?: string;
  payloadHex?: string;
  artifactId?: string;
  typeName?: string;
  method?: string;
  argsText?: string;
  timeoutMs?: string;
  parentKind?: DotNetExecParentKind;
  bundleIds?: string[];
}

interface Props {
  siteId: string;
  offlineCachedMode: boolean;
  bundleHandles: DotNetBundleHandle[];
  isDotNetFramework?: boolean;
  onEnvelope: (env: DotNetExecEnvelope) => void;
  onError: (msg: string | null) => void;
  onRequestConfirm: (state: DotNetExecConfirmState) => void;
  onAfterRun?: () => void;
  onBusyChange?: (busy: boolean) => void;
  initialAction?: 'assembly_list';
  onInitialActionHandled?: () => void;
  prefill?: AssemblyPrefill | null;
}

export const DotNetAssemblyPanel: React.FC<Props> = ({
  siteId,
  offlineCachedMode,
  bundleHandles,
  isDotNetFramework = false,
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
  const [dragActive, setDragActive] = useState(false);
  const [encoding, setEncoding] = useState<'b64' | 'hex'>('b64');
  const [payload, setPayload] = useState('');
  const [fileLabel, setFileLabel] = useState('');
  const [artifactId, setArtifactId] = useState('');
  const [asmId, setAsmId] = useState('');
  const [parentKind, setParentKind] = useState<DotNetExecParentKind>('target_default');

  useEffect(() => {
    if (isDotNetFramework && parentKind === 'bcl_only') {
      setParentKind('target_default');
    }
  }, [isDotNetFramework, parentKind]);
  const [selectedBundleIds, setSelectedBundleIds] = useState<string[]>([]);
  const [manualBundleIds, setManualBundleIds] = useState('');
  const [typeName, setTypeName] = useState('');
  const [method, setMethod] = useState('');
  const [argsText, setArgsText] = useState('');
  const [timeoutMs, setTimeoutMs] = useState('15000');
  const [captureConsole, setCaptureConsole] = useState(true);
  const [query, setQuery] = useState('');
  const [includeMethods, setIncludeMethods] = useState(true);

  const [handles, setHandles] = useState<DotNetAssemblyHandle[]>([]);
  const [result, setResult] = useState<DotNetAssemblyData | null>(null);

  const fileInputRef = useRef<HTMLInputElement | null>(null);

  useEffect(() => {
    if (!prefill) return;
    if (prefill.asmId !== undefined) setAsmId(prefill.asmId);
    if (prefill.artifactId !== undefined) setArtifactId(prefill.artifactId);
    if (prefill.payloadB64) {
      setEncoding('b64');
      setPayload(prefill.payloadB64);
    } else if (prefill.payloadHex) {
      setEncoding('hex');
      setPayload(prefill.payloadHex);
    }
    if (prefill.typeName !== undefined) setTypeName(prefill.typeName);
    if (prefill.method !== undefined) setMethod(prefill.method);
    if (prefill.argsText !== undefined) setArgsText(prefill.argsText);
    if (prefill.timeoutMs) setTimeoutMs(prefill.timeoutMs);
    if (prefill.parentKind) setParentKind(prefill.parentKind);
    if (prefill.bundleIds) setSelectedBundleIds(prefill.bundleIds);
  }, [prefill]);

  const controlsDisabled = offlineCachedMode || busy;
  const resolvedParent = useMemo(
    () =>
      buildDotNetExecParentSpec({
        kind: parentKind,
        bundleIds: selectedBundleIds,
        manualBundleIds,
      }),
    [manualBundleIds, parentKind, selectedBundleIds]
  );

  const pePreflight = useMemo<DotNetPEHeaderInfo | null>(() => {
    const clean = payload.trim();
    if (!clean) return null;
    const bytes = encoding === 'hex' ? decodeHexBytes(clean) : decodeBase64Bytes(clean);
    if (!bytes) return null;
    return inspectDotNetPEHeader(bytes);
  }, [encoding, payload]);

  const handleFileLoad = async (file: File) => {
    if (controlsDisabled) return;
    const buf = new Uint8Array(await file.arrayBuffer());
    if (!mountedRef.current) return;
    setEncoding('b64');
    setPayload(bytesToBase64(buf));
    setArtifactId('');
    setFileLabel(`${file.name} (${formatBytes(buf.byteLength)})`);
  };

  const refreshHandles = useCallback(async () => {
    if (offlineCachedMode) return;
    const op = beginOp();
    onError(null);
    try {
      const env = await api.inspectDotNetAssembly(siteId, { action: 'list_handles' });
      if (!op.isCurrent()) return;
      onEnvelope(env);
      if (Array.isArray(env.data?.handles)) {
        setHandles(env.data.handles);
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
  }, [beginOp, locale, offlineCachedMode, onEnvelope, onError, siteId]);

  useEffect(() => {
    if (initialAction !== 'assembly_list') return;
    onInitialActionHandled?.();
    if (!offlineCachedMode) {
      void refreshHandles();
    }
  }, [initialAction, offlineCachedMode, onInitialActionHandled, refreshHandles]);

  const buildPayloadFields = () => ({
    asm_id: asmId.trim() || undefined,
    payload_base64: encoding === 'b64' && payload.trim() ? payload.trim() : undefined,
    payload_hex: encoding === 'hex' && payload.trim() ? payload.trim() : undefined,
    artifact_id: !payload.trim() && artifactId.trim() ? artifactId.trim() : undefined,
    parent: resolvedParent.spec ?? undefined,
  });

  const handleInspect = async () => {
    if (controlsDisabled || !resolvedParent.spec) return;
    const op = beginOp();
    onError(null);
    try {
      const env = await api.inspectDotNetAssembly(siteId, {
        action: 'inspect',
        ...buildPayloadFields(),
        query: query.trim() || undefined,
        include_methods: includeMethods,
        limit: 200,
      });
      if (!op.isCurrent()) return;
      onEnvelope(env);
      setResult(env.data ?? null);
      if (env.data?.asm_id) setAsmId(env.data.asm_id);
      const returnedHandles = Array.isArray(env.data?.handles) ? env.data.handles : null;
      if (returnedHandles) setHandles(returnedHandles);
      if (env.status !== 'ok' && env.error_message) {
        onError(`${env.error_code ?? 'error'}: ${env.error_message}`);
      } else if (
        env.data?.asm_id &&
        (!returnedHandles || !returnedHandles.some((h) => h.asm_id === env.data?.asm_id))
      ) {
        void api
          .inspectDotNetAssembly(siteId, { action: 'list_handles' })
          .then((listEnv) => {
            if (mountedRef.current && Array.isArray(listEnv.data?.handles)) {
              setHandles(listEnv.data.handles);
            }
          })
          .catch(() => {});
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

  const handleInvoke = async (action: 'invoke' | 'run_main') => {
    if (controlsDisabled || !resolvedParent.spec) return;
    const op = beginOp();
    onError(null);
    try {
      const timeoutVal = Number.parseInt(timeoutMs, 10);
      const env = await api.invokeDotNetAssembly(siteId, {
        action,
        ...buildPayloadFields(),
        type_name: typeName.trim() || undefined,
        method: action === 'invoke' ? method.trim() || undefined : undefined,
        args: parseNonEmptyLines(argsText),
        capture_console: captureConsole,
        timeout_ms: Number.isFinite(timeoutVal) && timeoutVal > 0 ? timeoutVal : undefined,
      });
      if (!op.isCurrent()) return;
      onEnvelope(env);
      setResult(env.data ?? null);
      if (env.data?.asm_id) setAsmId(env.data.asm_id);
      const returnedHandles = Array.isArray(env.data?.handles) ? env.data.handles : null;
      if (returnedHandles) setHandles(returnedHandles);
      if (env.status !== 'ok' && env.error_message) {
        onError(`${env.error_code ?? 'error'}: ${env.error_message}`);
      } else if (
        env.data?.asm_id &&
        (!returnedHandles || !returnedHandles.some((h) => h.asm_id === env.data?.asm_id))
      ) {
        void api
          .inspectDotNetAssembly(siteId, { action: 'list_handles' })
          .then((listEnv) => {
            if (mountedRef.current && Array.isArray(listEnv.data?.handles)) {
              setHandles(listEnv.data.handles);
            }
          })
          .catch(() => {});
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

  const executeUnload = async (targetAsmId: string, force: boolean) => {
    if (offlineCachedMode || !targetAsmId) return;
    const op = beginOp();
    onError(null);
    try {
      const env = await api.invokeDotNetAssembly(siteId, {
        action: 'unload',
        asm_id: targetAsmId,
        force,
      });
      if (!op.isCurrent()) return;
      onEnvelope(env);
      if (env.status === 'ok') {
        if (asmId === targetAsmId) setAsmId('');
        await refreshHandles();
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

  const handleUnload = (targetAsmId: string, force = false) => {
    if (controlsDisabled || !targetAsmId) return;
    if (force) {
      onRequestConfirm({
        title: t('de.asm_confirm_force_unload_title'),
        description: t('de.asm_confirm_force_unload_desc', { asmId: targetAsmId }),
        opsecOperation: 'dotnet.code_exec.assembly',
        destructive: true,
        onConfirm: () => executeUnload(targetAsmId, true),
      });
      return;
    }
    void executeUnload(targetAsmId, false);
  };

  const hasInputSource = Boolean(asmId.trim() || payload.trim() || artifactId.trim());

  return (
    <div className="flex flex-col gap-3" data-testid="dotnet-exec-assembly-panel">
      <section className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex min-w-0 flex-col gap-1">
            <h3 className="text-sm font-semibold text-foreground">{t('de.asm_title')}</h3>
            <p className="text-xs text-muted-foreground">{t('de.asm_desc')}</p>
          </div>
          <SegmentedControl
            size="sm"
            value={encoding}
            disabled={controlsDisabled}
            onValueChange={(v) => setEncoding(v === 'hex' ? 'hex' : 'b64')}
          >
            <SegmentedControlItem value="b64">{t('de.asm_encoding_b64')}</SegmentedControlItem>
            <SegmentedControlItem value="hex">{t('de.asm_encoding_hex')}</SegmentedControlItem>
          </SegmentedControl>
        </div>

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
          data-testid="dotnet-asm-dropzone"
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
              <span className="font-medium text-foreground">{t('de.asm_drop_title')}</span>
              <span className="text-2xs text-muted-foreground">
                {fileLabel || t('de.asm_drop_desc')}
              </span>
            </div>
          </div>
          <input
            ref={fileInputRef}
            type="file"
            accept=".dll,.exe"
            className="hidden"
            disabled={controlsDisabled}
            onChange={(e) => {
              const file = e.target.files?.[0];
              e.target.value = '';
              if (file) void handleFileLoad(file);
            }}
            data-testid="dotnet-asm-file-input"
          />
          <Button
            type="button"
            size="sm"
            variant="outline"
            disabled={controlsDisabled}
            onClick={() => fileInputRef.current?.click()}
          >
            {t('de.asm_pick_file')}
          </Button>
        </div>

        {pePreflight && (
          <div data-testid="dotnet-asm-preflight">
            {pePreflight.valid ? (
              <Badge variant="secondary" className="font-mono text-2xs">
                <span className="truncate">
                  {t('de.asm_preflight_valid', {
                    format: pePreflight.format ?? 'PE',
                    arch: pePreflight.arch,
                    size: formatBytes(pePreflight.sizeBytes),
                  })}
                </span>
              </Badge>
            ) : (
              <Alert variant={pePreflight.isMixedMode ? 'warning' : 'destructive'}>
                <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} />
                <AlertDescription>
                  {pePreflight.errorReason === 'mixed_mode'
                    ? t('de.asm_preflight_mixed')
                    : pePreflight.errorReason === 'native_image'
                      ? t('de.asm_preflight_native')
                      : t('de.asm_preflight_invalid')}
                </AlertDescription>
              </Alert>
            )}
          </div>
        )}

        <Field>
          <FieldLabel htmlFor="dotnet-asm-payload">{t('de.asm_payload_label')}</FieldLabel>
          <Textarea
            id="dotnet-asm-payload"
            data-testid="dotnet-asm-payload-input"
            rows={3}
            className="font-mono text-xs"
            value={payload}
            onChange={(e) => setPayload(e.target.value)}
            placeholder={t('de.asm_payload_ph')}
            disabled={controlsDisabled}
          />
        </Field>

        <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
          <Field>
            <FieldLabel htmlFor="dotnet-asm-id">{t('de.asm_id_label')}</FieldLabel>
            <Input
              id="dotnet-asm-id"
              data-testid="dotnet-asm-id-input"
              className="font-mono"
              value={asmId}
              onChange={(e) => setAsmId(e.target.value)}
              placeholder={t('de.asm_id_ph')}
              disabled={controlsDisabled}
            />
          </Field>
          <Field className="md:col-span-2">
            <FieldLabel>{t('de.parent_kind_label')}</FieldLabel>
            <SegmentedControl
              size="sm"
              value={parentKind}
              disabled={controlsDisabled}
              onValueChange={setParentKind}
            >
              <SegmentedControlItem value="target_default" data-testid="dotnet-asm-parent-default">
                {t('de.parent_target_default')}
              </SegmentedControlItem>
              <DisabledTooltipWrapper
                reason={isDotNetFramework ? t('de.parent_bcl_only_net8_only') : undefined}
              >
                <SegmentedControlItem
                  value="bcl_only"
                  data-testid="dotnet-asm-parent-bcl"
                  disabled={controlsDisabled || isDotNetFramework}
                >
                  {t('de.parent_bcl_only')}
                </SegmentedControlItem>
              </DisabledTooltipWrapper>
              <SegmentedControlItem value="bundle" data-testid="dotnet-asm-parent-bundle">
                {t('de.parent_bundle')}
              </SegmentedControlItem>
            </SegmentedControl>
          </Field>
        </div>

        {parentKind === 'bundle' && (
          <Field>
            <FieldLabel htmlFor="dotnet-asm-bundle-ids">
              {t('de.parent_bundle_ids_label')}
            </FieldLabel>
            {bundleHandles.length > 0 && (
              <div className="flex flex-wrap items-center gap-1 pb-1">
                {bundleHandles.map((b) => {
                  const selected = selectedBundleIds.includes(b.bundle_id);
                  return (
                    <Button
                      key={b.bundle_id}
                      type="button"
                      size="xs"
                      variant={selected ? 'default' : 'outline'}
                      disabled={controlsDisabled}
                      onClick={() =>
                        setSelectedBundleIds((prev) =>
                          prev.includes(b.bundle_id)
                            ? prev.filter((id) => id !== b.bundle_id)
                            : [...prev, b.bundle_id]
                        )
                      }
                    >
                      <span className="font-mono">{b.label || b.bundle_id}</span>
                    </Button>
                  );
                })}
              </div>
            )}
            <Input
              id="dotnet-asm-bundle-ids"
              data-testid="dotnet-asm-bundle-ids-input"
              className="font-mono"
              value={manualBundleIds}
              onChange={(e) => setManualBundleIds(e.target.value)}
              placeholder={t('de.parent_bundle_ids_ph')}
              disabled={controlsDisabled}
            />
            {resolvedParent.error && (
              <span className="text-2xs text-destructive">{t('de.parent_bundle_required')}</span>
            )}
          </Field>
        )}

        <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
          <Field>
            <FieldLabel htmlFor="dotnet-asm-type">{t('de.asm_type_name')}</FieldLabel>
            <Input
              id="dotnet-asm-type"
              data-testid="dotnet-asm-type-input"
              className="font-mono"
              value={typeName}
              onChange={(e) => setTypeName(e.target.value)}
              placeholder={t('de.asm_type_name_ph')}
              disabled={controlsDisabled}
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="dotnet-asm-method">{t('de.asm_method_name')}</FieldLabel>
            <Input
              id="dotnet-asm-method"
              data-testid="dotnet-asm-method-input"
              className="font-mono"
              value={method}
              onChange={(e) => setMethod(e.target.value)}
              placeholder={t('de.asm_method_ph')}
              disabled={controlsDisabled}
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="dotnet-asm-timeout">{t('de.timeout_ms')}</FieldLabel>
            <Input
              id="dotnet-asm-timeout"
              className="font-mono"
              value={timeoutMs}
              onChange={(e) => setTimeoutMs(e.target.value)}
              disabled={controlsDisabled}
            />
          </Field>
        </div>

        <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
          <Field>
            <FieldLabel htmlFor="dotnet-asm-args">{t('de.asm_args_label')}</FieldLabel>
            <Textarea
              id="dotnet-asm-args"
              data-testid="dotnet-asm-args-input"
              rows={2}
              className="font-mono text-xs"
              value={argsText}
              onChange={(e) => setArgsText(e.target.value)}
              disabled={controlsDisabled}
            />
          </Field>
          <div className="flex flex-col gap-3">
            <Field>
              <FieldLabel htmlFor="dotnet-asm-query">{t('de.asm_query_label')}</FieldLabel>
              <Input
                id="dotnet-asm-query"
                className="font-mono"
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                placeholder={t('de.asm_query_ph')}
                disabled={controlsDisabled}
              />
            </Field>
            <div className="flex flex-wrap items-center gap-4">
              <Field orientation="horizontal" className="w-auto">
                <Switch
                  id="dotnet-asm-include-methods"
                  checked={includeMethods}
                  onCheckedChange={setIncludeMethods}
                  disabled={controlsDisabled}
                />
                <FieldLabel
                  htmlFor="dotnet-asm-include-methods"
                  className="cursor-pointer font-normal"
                >
                  {t('de.asm_include_methods')}
                </FieldLabel>
              </Field>
              <Field orientation="horizontal" className="w-auto">
                <Switch
                  id="dotnet-asm-capture-console"
                  checked={captureConsole}
                  onCheckedChange={setCaptureConsole}
                  disabled={controlsDisabled}
                />
                <FieldLabel
                  htmlFor="dotnet-asm-capture-console"
                  className="cursor-pointer font-normal"
                >
                  {t('de.capture_console')}
                </FieldLabel>
              </Field>
            </div>
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <Button
            type="button"
            variant="outline"
            data-testid="dotnet-asm-inspect-btn"
            disabled={controlsDisabled || !hasInputSource || Boolean(resolvedParent.error)}
            onClick={() => void handleInspect()}
          >
            {t('de.asm_inspect_btn')}
          </Button>
          <Button
            type="button"
            data-testid="dotnet-asm-invoke-btn"
            disabled={controlsDisabled || !hasInputSource || Boolean(resolvedParent.error)}
            onClick={() => void handleInvoke('invoke')}
          >
            <HugeiconsIcon icon={PlayIcon} strokeWidth={2} data-icon="inline-start" />
            {t('de.asm_invoke_btn')}
          </Button>
          <Button
            type="button"
            variant="secondary"
            data-testid="dotnet-asm-run-main-btn"
            disabled={controlsDisabled || !hasInputSource || Boolean(resolvedParent.error)}
            onClick={() => void handleInvoke('run_main')}
          >
            {t('de.asm_run_main_btn')}
          </Button>
          <Button
            type="button"
            variant="ghost"
            data-testid="dotnet-asm-list-handles-btn"
            disabled={controlsDisabled}
            onClick={() => void refreshHandles()}
          >
            <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
            {t('de.asm_list_handles_btn')}
          </Button>
        </div>
      </section>

      <section className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
        <div className="flex items-center justify-between gap-2">
          <h4 className="text-xs font-semibold text-foreground">{t('de.asm_handles_title')}</h4>
          <Badge variant="outline" className="font-mono text-3xs">
            <span>{handles.length}</span>
          </Badge>
        </div>
        {handles.length === 0 ? (
          <p className="text-xs text-muted-foreground">{t('de.asm_no_handles')}</p>
        ) : (
          <div className="flex flex-col gap-2">
            {handles.map((h) => (
              <div
                key={h.asm_id}
                data-testid={`dotnet-asm-handle-${h.asm_id}`}
                className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-background p-2 text-xs"
              >
                <div className="flex min-w-0 flex-wrap items-center gap-2">
                  <code className="font-mono text-2xs font-semibold text-foreground">
                    {h.asm_id}
                  </code>
                  {h.assembly_name && (
                    <Badge variant="secondary" className="font-mono text-3xs">
                      <span className="truncate">{h.assembly_name}</span>
                    </Badge>
                  )}
                  {h.resident_until_recycle && (
                    <Badge variant="outline" className="text-3xs">
                      <span className="truncate">{t('de.asm_resident_badge')}</span>
                    </Badge>
                  )}
                </div>
                <div className="flex shrink-0 items-center gap-1">
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    disabled={controlsDisabled}
                    onClick={() => setAsmId(h.asm_id)}
                  >
                    {t('de.asm_use_type')}
                  </Button>
                  <Button
                    type="button"
                    size="xs"
                    variant="ghost"
                    disabled={controlsDisabled || h.unload_supported === false}
                    onClick={() => handleUnload(h.asm_id, false)}
                  >
                    {t('de.asm_unload_btn')}
                  </Button>
                  <Button
                    type="button"
                    size="xs"
                    variant="destructive"
                    disabled={controlsDisabled || h.unload_supported === false}
                    onClick={() => handleUnload(h.asm_id, true)}
                  >
                    {t('de.asm_force_unload_btn')}
                  </Button>
                </div>
              </div>
            ))}
          </div>
        )}
      </section>

      {result && (
        <section
          data-testid="dotnet-asm-result"
          className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-xs font-semibold text-foreground">{t('de.output_title')}</span>
              {result.asm_id && (
                <Badge variant="outline" className="font-mono text-3xs">
                  <span className="truncate">{result.asm_id}</span>
                </Badge>
              )}
              {result.result_type && (
                <Badge variant="secondary" className="font-mono text-3xs">
                  <span className="truncate">{result.result_type}</span>
                </Badge>
              )}
              {result.resident_until_recycle && (
                <Badge variant="outline" className="text-3xs">
                  <span className="truncate">{t('de.asm_resident_badge')}</span>
                </Badge>
              )}
            </div>
            {result.result !== undefined && (
              <Button
                type="button"
                size="xs"
                variant="ghost"
                onClick={async () => {
                  if (await copyText(result.result ?? '')) {
                    pushToast(t('common.copied'), 'success', 1500);
                  }
                }}
              >
                <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
                {t('de.copy_output')}
              </Button>
            )}
          </div>

          {result.result !== undefined && (
            <pre
              data-testid="dotnet-asm-return-value"
              className="whitespace-pre-wrap break-all rounded-md border border-border bg-muted/30 p-3 font-mono text-xs text-foreground"
            >
              {result.result}
            </pre>
          )}

          {result.stdout && (
            <div className="flex flex-col gap-1">
              <span className="text-2xs font-medium text-muted-foreground">
                {t('de.console_stdout')}
              </span>
              <pre
                data-testid="dotnet-asm-stdout"
                className="whitespace-pre-wrap break-all rounded-md border border-border bg-muted/30 p-2 font-mono text-2xs text-foreground"
              >
                {result.stdout}
              </pre>
            </div>
          )}

          {result.stderr && (
            <div className="flex flex-col gap-1">
              <span className="text-2xs font-medium text-destructive">
                {t('de.console_stderr')}
              </span>
              <pre className="whitespace-pre-wrap break-all rounded-md border border-destructive/30 bg-destructive/5 p-2 font-mono text-2xs text-destructive">
                {result.stderr}
              </pre>
            </div>
          )}

          {(result.exception_type || result.stack_trace) && (
            <div className="flex flex-col gap-1 rounded-md border border-destructive/40 bg-destructive/5 p-3">
              <span className="text-2xs font-semibold text-destructive">
                {t('de.exception_title')}: {result.exception_type} {result.exception_message}
              </span>
              {result.stack_trace && (
                <pre className="whitespace-pre-wrap break-all font-mono text-3xs text-destructive">
                  {result.stack_trace}
                </pre>
              )}
            </div>
          )}

          {Array.isArray(result.types) && result.types.length > 0 && (
            <div className="flex flex-col gap-2">
              <span className="text-2xs font-semibold text-foreground">
                {t('de.asm_types_title', { count: result.total_types ?? result.types.length })}
              </span>
              <ScrollArea
                variant="compact"
                className="max-h-60 rounded-lg border border-border"
                viewportClassName="flex flex-col gap-2 p-2"
              >
                {result.types.map((item) => (
                  <div
                    key={item.full_name}
                    className="flex flex-col gap-1 rounded-md border border-border/60 bg-background p-2 text-xs"
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <code className="font-mono text-2xs font-semibold text-foreground">
                        {item.full_name}
                      </code>
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        onClick={() => {
                          setTypeName(item.full_name);
                          if (item.methods && item.methods.length > 0 && !method) {
                            const firstMethod = item.methods[0];
                            setMethod(
                              typeof firstMethod === 'string' ? firstMethod : firstMethod.name
                            );
                          }
                        }}
                      >
                        {t('de.asm_use_type')}
                      </Button>
                    </div>
                    {item.methods && item.methods.length > 0 && (
                      <div className="flex flex-wrap gap-1">
                        {item.methods.map((m, idx) => {
                          const methodName = typeof m === 'string' ? m : m.name;
                          const methodDisplay = typeof m === 'string' ? m : m.signature || m.name;
                          const methodKey = `${methodName}:${typeof m === 'string' ? idx : (m.signature ?? idx)}`;
                          return (
                            <button
                              key={methodKey}
                              type="button"
                              onClick={() => {
                                setTypeName(item.full_name);
                                setMethod(methodName);
                              }}
                              className="rounded-sm border border-border bg-muted/40 px-2 font-mono text-3xs text-foreground hover:bg-muted"
                            >
                              {methodDisplay}
                            </button>
                          );
                        })}
                      </div>
                    )}
                  </div>
                ))}
              </ScrollArea>
            </div>
          )}
        </section>
      )}
    </div>
  );
};
