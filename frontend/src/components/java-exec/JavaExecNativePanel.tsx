import React, { useCallback, useEffect, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Delete02Icon, PlusSignIcon, Upload01Icon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, formatErrorHint } from '@/api';
import { formatBytes } from '@/components/diagnostics/formatters';
import { NativePEForm } from '@/components/native-exec/NativePEForm';
import { NativeShellcodeForm } from '@/components/native-exec/NativeShellcodeForm';
import { useNativePayloadState } from '@/components/native-exec/useNativePayloadState';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Field, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { ScrollArea } from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Textarea } from '@/components/ui/textarea';
import { pushToast } from '@/components/ui/toast';
import { useExecPanelOp } from '@/hooks/useExecPanelOp';
import { asString, buildInlinePayloadRequest, bytesToBase64 } from '@/lib/execHelpers';
import { type I18nKey, useI18n } from '@/lib/i18n';
import type { JavaTargetEnv } from '@/lib/java/javaExecHelpers';
import type { BOFArg, BOFArgType, JavaExecEnvelope, MemoryLoadMode } from '@/types';
import type { JavaExecConfirmState } from './JavaExecConfirmDialog';

export interface NativePanelPrefill {
  nonce: number;
  mode: 'shellcode' | 'pe' | 'bof';
  declaredOs?: string;
  declaredArch?: string;
  declaredBits?: string;
  executionMode?: 'helper' | 'in_process';
  payloadPath?: string;
  exportName?: string;
  argText?: string;
  bofEntry?: string;
}

interface Props {
  siteId: string;
  activeMode: 'shellcode' | 'pe' | 'bof';
  offlineCachedMode: boolean;
  targetEnv: JavaTargetEnv;
  onEnvelope: (env: JavaExecEnvelope) => void;
  onError: (msg: string | null) => void;
  onRequestConfirm: (state: JavaExecConfirmState) => void;
  onAfterRun?: () => void;
  onBusyChange?: (busy: boolean) => void;
  prefill?: NativePanelPrefill | null;
}

interface MemoryLoadModeFieldProps {
  id: string;
  testId: string;
  value: MemoryLoadMode;
  disabled: boolean;
  onChange: (mode: MemoryLoadMode) => void;
}

const BOF_ARG_TYPES: BOFArgType[] = ['z', 'Z', 'i', 's', 'b'];
const BOF_ARG_TYPE_LABEL_KEYS: Readonly<Record<BOFArgType, I18nKey>> = {
  z: 'je.bof_arg_type_z',
  Z: 'je.bof_arg_type_wide',
  i: 'je.bof_arg_type_i',
  s: 'je.bof_arg_type_s',
  b: 'je.bof_arg_type_b',
};
const MAX_INLINE_BOF_BYTES = 256 * 1024;
const MAX_INLINE_PAYLOAD_BYTES = 4 * 1024 * 1024;

const MemoryLoadModeField: React.FC<MemoryLoadModeFieldProps> = ({
  id,
  testId,
  value,
  disabled,
  onChange,
}) => {
  const { t } = useI18n();
  return (
    <Field>
      <FieldLabel htmlFor={id}>{t('je.native_memory_load_mode')}</FieldLabel>
      <NativeSelect
        id={id}
        size="sm"
        className="w-full font-mono"
        data-testid={testId}
        disabled={disabled}
        value={value}
        onChange={(e) => onChange(e.target.value as MemoryLoadMode)}
      >
        <NativeSelectOption value="auto">{t('je.memory_load_auto')}</NativeSelectOption>
        <NativeSelectOption value="memfd">{t('je.memory_load_memfd')}</NativeSelectOption>
        <NativeSelectOption value="disk">{t('je.memory_load_disk')}</NativeSelectOption>
      </NativeSelect>
    </Field>
  );
};

export const JavaExecNativePanel: React.FC<Props> = ({
  siteId,
  activeMode,
  offlineCachedMode,
  targetEnv,
  onEnvelope,
  onError,
  onRequestConfirm,
  onAfterRun,
  onBusyChange,
  prefill,
}) => {
  const { t, locale } = useI18n();
  const { busy, mountedRef, beginOp } = useExecPanelOp(siteId, onBusyChange);
  const [helperVerifyResult, setHelperVerifyResult] = useState<Record<string, unknown> | null>(
    null
  );

  const controlsDisabled = offlineCachedMode || busy;
  const payload = useNativePayloadState({
    siteId,
    targetEnv,
    controlsDisabled,
    mountedRef,
    prefill,
    maxInlineBytes: MAX_INLINE_PAYLOAD_BYTES,
    resetOnSiteChange: true,
    clearMismatchedExportOnLoad: true,
  });

  // BOF (COFF) state
  const [bofPayloadPath, setBofPayloadPath] = useState('');
  const [bofPayloadRaw, setBofPayloadRaw] = useState('');
  const [bofFileLabel, setBofFileLabel] = useState('');
  const [bofDragActive, setBofDragActive] = useState(false);
  const [bofEntry, setBofEntry] = useState('go');
  const [bofArgMode, setBofArgMode] = useState<'structured' | 'b64'>('structured');
  const [bofArgs, setBofArgs] = useState<BOFArg[]>([]);
  const [bofArgsB64, setBofArgsB64] = useState('');

  const [memoryLoadMode, setMemoryLoadMode] = useState<MemoryLoadMode>('auto');
  const [stagingPath, setStagingPath] = useState('');
  const [helperOut, setHelperOut] = useState<Record<string, unknown> | null>(null);

  const bofFileInputRef = useRef<HTMLInputElement | null>(null);

  useEffect(() => {
    setHelperVerifyResult(null);
    setHelperOut(null);
    setBofPayloadPath('');
    setBofPayloadRaw('');
    setBofFileLabel('');
  }, [siteId]);

  useEffect(() => {
    if (!prefill || prefill.mode !== 'bof') return;
    if (prefill.payloadPath !== undefined) setBofPayloadPath(prefill.payloadPath);
    if (prefill.bofEntry !== undefined) setBofEntry(prefill.bofEntry);
  }, [prefill]);

  const handleVerifyHelper = useCallback(async () => {
    if (offlineCachedMode) return;
    const op = beginOp();
    onError(null);
    try {
      const env = await api.javaExecNativeProbe(siteId, { verify_helper: true });
      if (!op.isCurrent()) return;
      onEnvelope(env);
      setHelperVerifyResult(env.data || null);
      if (env.status !== 'ok') {
        onError(`${env.error_code}: ${env.error_message}`);
      }
    } catch (err) {
      if (op.isCurrent()) {
        onError(formatErrorHint(err, locale));
      }
    } finally {
      op.end();
    }
  }, [beginOp, locale, offlineCachedMode, onEnvelope, onError, siteId]);

  const handleLoadBOFFile = async (file: File) => {
    if (controlsDisabled) return;
    if (file.size > MAX_INLINE_BOF_BYTES) {
      pushToast(
        t('je.inline_file_too_large', {
          max: formatBytes(MAX_INLINE_BOF_BYTES),
          size: formatBytes(file.size),
        }),
        'error',
        4500
      );
      return;
    }
    const buf = new Uint8Array(await file.arrayBuffer());
    if (!mountedRef.current) return;
    setBofPayloadRaw(bytesToBase64(buf));
    setBofPayloadPath('');
    setBofFileLabel(`${file.name} (${formatBytes(buf.byteLength)})`);
  };

  const handleRunShellcode = () => {
    if (controlsDisabled) return;
    const triple = `${payload.declOS}/${payload.declArch}/${payload.declBits}`;
    onRequestConfirm({
      title: t('je.confirm_shellcode_title'),
      description: t('je.confirm_shellcode_desc', { mode: payload.execMode, triple }),
      requireCheckboxLabel:
        payload.execMode === 'in_process' ? t('je.confirm_in_process_ack') : undefined,
      destructive: true,
      onConfirm: async () => {
        if (offlineCachedMode) return;
        const op = beginOp();
        onError(null);
        try {
          const env = await api.javaExecNativeShellcode(siteId, {
            ...buildInlinePayloadRequest(payload.scPayloadPath, payload.scPayloadRaw),
            declared_os: payload.declOS.trim(),
            declared_arch: payload.declArch.trim(),
            declared_bits: payload.declBits.trim(),
            entry_offset: Number(payload.entryOffset) || 0,
            arg_text: payload.scArgText.trim() || undefined,
            execution_mode: payload.execMode,
            confirm_in_process: payload.execMode === 'in_process',
            staging_path: stagingPath.trim() || undefined,
            memory_load_mode: memoryLoadMode,
            timeout_ms: Number(payload.timeoutMs) || 10000,
          });
          if (!op.isCurrent()) return;
          onEnvelope(env);
          setHelperOut(env.data || null);
          onAfterRun?.();
          if (env.status !== 'ok') {
            onError(`${env.error_code}: ${env.error_message}`);
          }
        } catch (err) {
          if (op.isCurrent()) {
            onError(formatErrorHint(err, locale));
          }
        } finally {
          op.end();
        }
      },
    });
  };

  const handleRunPE = () => {
    if (controlsDisabled) return;
    onRequestConfirm({
      title: t('je.confirm_pe_title'),
      description: t('je.confirm_pe_desc'),
      destructive: true,
      onConfirm: async () => {
        if (offlineCachedMode) return;
        const op = beginOp();
        onError(null);
        try {
          const env = await api.javaExecNativePE(siteId, {
            ...buildInlinePayloadRequest(payload.pePayloadPath, payload.pePayloadRaw),
            export_name: payload.exportName.trim() || undefined,
            arg_text: payload.peArgText.trim() || undefined,
            staging_path: stagingPath.trim() || undefined,
            memory_load_mode: memoryLoadMode,
            timeout_ms: Number(payload.timeoutMs) || 10000,
          });
          if (!op.isCurrent()) return;
          onEnvelope(env);
          setHelperOut(env.data || null);
          onAfterRun?.();
          if (env.status !== 'ok') {
            onError(`${env.error_code}: ${env.error_message}`);
          }
        } catch (err) {
          if (op.isCurrent()) {
            onError(formatErrorHint(err, locale));
          }
        } finally {
          op.end();
        }
      },
    });
  };

  const handleRunBOF = () => {
    if (controlsDisabled) return;
    const entry = bofEntry.trim() || 'go';
    onRequestConfirm({
      title: t('je.confirm_bof_title'),
      description: t('je.confirm_bof_desc', { entry }),
      destructive: true,
      onConfirm: async () => {
        if (offlineCachedMode) return;
        const op = beginOp();
        onError(null);
        try {
          const bofPayload = buildInlinePayloadRequest(bofPayloadPath, bofPayloadRaw);
          const env = await api.javaExecNativeBOF(siteId, {
            bof_path: bofPayload.payload_path,
            bof_bytes_hex: bofPayload.payload_hex,
            bof_bytes_b64: bofPayload.payload_b64,
            bof_entry: entry,
            args: bofArgMode === 'structured' && bofArgs.length > 0 ? bofArgs : undefined,
            bof_args_b64: bofArgMode === 'b64' ? bofArgsB64.trim() || undefined : undefined,
            staging_path: stagingPath.trim() || undefined,
            memory_load_mode: memoryLoadMode,
            timeout_ms: Number(payload.timeoutMs) || 10000,
          });
          if (!op.isCurrent()) return;
          onEnvelope(env);
          setHelperOut(env.data || null);
          onAfterRun?.();
          if (env.status !== 'ok') {
            onError(`${env.error_code}: ${env.error_message}`);
          }
        } catch (err) {
          if (op.isCurrent()) {
            onError(formatErrorHint(err, locale));
          }
        } finally {
          op.end();
        }
      },
    });
  };

  return (
    <div className="flex flex-col gap-3" data-testid="java-exec-native-panel">
      {activeMode === 'shellcode' ? (
        <NativeShellcodeForm
          payload={payload}
          asSection
          testIdPrefix="native"
          controlsDisabled={controlsDisabled}
          modeHelperLabel={t('je.native_mode_helper')}
          modeInProcLabel={t('je.native_mode_inproc')}
          headerActions={
            <>
              {payload.execMode === 'helper' && (
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  data-testid="native-verify-helper-btn"
                  disabled={controlsDisabled}
                  onClick={() => void handleVerifyHelper()}
                >
                  {t('je.native_verify_btn')}
                </Button>
              )}
              {helperVerifyResult && (
                <Badge
                  variant={helperVerifyResult.helper_available ? 'secondary' : 'destructive'}
                  className="font-mono text-2xs"
                >
                  <span className="truncate">
                    {asString(helperVerifyResult.stdout).trim() ||
                      asString(helperVerifyResult.helper_platform_id) ||
                      'helper'}
                  </span>
                </Badge>
              )}
            </>
          }
          memoryLoadModeSlot={
            <MemoryLoadModeField
              id="native-sc-memory-load-mode"
              testId="native-memory-load-mode"
              value={memoryLoadMode}
              disabled={controlsDisabled}
              onChange={setMemoryLoadMode}
            />
          }
          argTextId="native-shellcode-arg-text"
          argTextTestId="native-shellcode-arg-text"
          onRun={handleRunShellcode}
        />
      ) : activeMode === 'pe' ? (
        <NativePEForm
          payload={payload}
          asSection
          testIdPrefix="native"
          payloadInputTestId="native-payload-input"
          controlsDisabled={controlsDisabled}
          showNonWindowsNote
          enableDragDrop
          showHeaderBadges
          showTimeout
          memoryLoadModeSlot={
            <MemoryLoadModeField
              id="native-pe-memory-load-mode"
              testId="native-pe-memory-load-mode"
              value={memoryLoadMode}
              disabled={controlsDisabled}
              onChange={setMemoryLoadMode}
            />
          }
          onRun={handleRunPE}
        />
      ) : (
        <section
          data-testid="native-bof-section"
          className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4"
        >
          <p className="text-xs text-muted-foreground">{t('je.native_bof_desc')}</p>

          <div
            onDragOver={(e) => {
              e.preventDefault();
              if (!controlsDisabled) setBofDragActive(true);
            }}
            onDragLeave={() => setBofDragActive(false)}
            onDrop={(e) => {
              e.preventDefault();
              setBofDragActive(false);
              if (controlsDisabled) return;
              const file = e.dataTransfer.files?.[0];
              if (file) void handleLoadBOFFile(file);
            }}
            data-testid="native-bof-dropzone"
            className={cn(
              'flex flex-wrap items-center justify-between gap-3 rounded-lg border border-dashed p-3 text-xs transition-colors',
              bofDragActive ? 'border-primary bg-primary/5' : 'border-border bg-muted/20'
            )}
          >
            <div className="flex min-w-0 items-center gap-2">
              <HugeiconsIcon
                icon={Upload01Icon}
                strokeWidth={2}
                className="size-4 shrink-0 text-muted-foreground"
              />
              <div className="flex min-w-0 flex-col gap-1">
                <span className="font-medium text-foreground">{t('je.native_bof_drop_title')}</span>
                {bofFileLabel && (
                  <span className="truncate font-mono text-2xs text-muted-foreground">
                    {bofFileLabel}
                  </span>
                )}
              </div>
            </div>
            <input
              ref={bofFileInputRef}
              type="file"
              accept=".o,.obj"
              className="hidden"
              disabled={controlsDisabled}
              onChange={(e) => {
                const file = e.target.files?.[0];
                e.target.value = '';
                if (file) void handleLoadBOFFile(file);
              }}
              data-testid="native-bof-file-input"
            />
            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={controlsDisabled}
              onClick={() => bofFileInputRef.current?.click()}
            >
              {t('je.native_bof_file_btn')}
            </Button>
          </div>

          <div className="grid grid-cols-1 gap-3 md:grid-cols-4">
            <Field>
              <FieldLabel htmlFor="native-bof-entry">{t('je.native_bof_entry')}</FieldLabel>
              <Input
                id="native-bof-entry"
                data-testid="native-bof-entry"
                className="font-mono"
                value={bofEntry}
                onChange={(e) => setBofEntry(e.target.value)}
                placeholder="go"
                disabled={controlsDisabled}
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="native-bof-path">{t('je.native_bof_path')}</FieldLabel>
              <Input
                id="native-bof-path"
                className="font-mono"
                value={bofPayloadPath}
                onChange={(e) => setBofPayloadPath(e.target.value)}
                placeholder={t('je.native_bof_path_ph')}
                disabled={controlsDisabled}
              />
            </Field>
            <MemoryLoadModeField
              id="native-bof-memory-load-mode"
              testId="native-bof-memory-load-mode"
              value={memoryLoadMode}
              disabled={controlsDisabled}
              onChange={setMemoryLoadMode}
            />
            <Field>
              <FieldLabel htmlFor="native-bof-timeout">{t('je.native_timeout_ms')}</FieldLabel>
              <Input
                id="native-bof-timeout"
                className="font-mono"
                value={payload.timeoutMs}
                onChange={(e) => payload.setTimeoutMs(e.target.value)}
                disabled={controlsDisabled}
              />
            </Field>
          </div>

          <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
            <Field>
              <FieldLabel htmlFor="native-bof-staging">{t('je.jna_staging_label')}</FieldLabel>
              <Input
                id="native-bof-staging"
                className="font-mono"
                value={stagingPath}
                onChange={(e) => setStagingPath(e.target.value)}
                placeholder={t('je.native_bof_staging_ph')}
                disabled={controlsDisabled}
              />
            </Field>
            <Field>
              <FieldLabel>{t('je.native_bof_args_mode')}</FieldLabel>
              <SegmentedControl
                size="sm"
                value={bofArgMode}
                disabled={controlsDisabled}
                onValueChange={(v) => setBofArgMode(v === 'b64' ? 'b64' : 'structured')}
              >
                <SegmentedControlItem value="structured" data-testid="bof-arg-mode-structured">
                  {t('je.native_bof_args_structured')}
                </SegmentedControlItem>
                <SegmentedControlItem value="b64" data-testid="bof-arg-mode-b64">
                  {t('je.native_bof_args_b64')}
                </SegmentedControlItem>
              </SegmentedControl>
            </Field>
          </div>

          {bofArgMode === 'structured' ? (
            <div className="flex flex-col gap-2 rounded-lg border border-border/70 bg-muted/20 p-3">
              <div className="flex items-center justify-between gap-2">
                <span className="text-xs font-medium text-foreground">
                  {t('je.native_bof_args_builder')}
                </span>
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  data-testid="bof-add-arg-btn"
                  disabled={controlsDisabled}
                  onClick={() => setBofArgs([...bofArgs, { type: 'z', value: '' }])}
                >
                  <HugeiconsIcon icon={PlusSignIcon} strokeWidth={2} data-icon="inline-start" />
                  {t('je.jna_add_arg')}
                </Button>
              </div>
              {bofArgs.length === 0 ? (
                <p className="text-2xs text-muted-foreground">{t('je.native_bof_args_empty')}</p>
              ) : (
                bofArgs.map((arg, idx) => (
                  <div
                    key={idx}
                    data-testid={`bof-arg-row-${idx}`}
                    className="flex flex-wrap items-center gap-2"
                  >
                    <NativeSelect
                      size="sm"
                      className="w-52 shrink-0 font-mono"
                      aria-label={t('je.jna_arg_type')}
                      data-testid={`bof-arg-type-${idx}`}
                      disabled={controlsDisabled}
                      value={arg.type}
                      onChange={(e) => {
                        const next = bofArgs.slice();
                        next[idx] = { ...arg, type: e.target.value as BOFArgType };
                        setBofArgs(next);
                      }}
                    >
                      {BOF_ARG_TYPES.map((bt) => (
                        <NativeSelectOption key={bt} value={bt}>
                          {t(BOF_ARG_TYPE_LABEL_KEYS[bt])}
                        </NativeSelectOption>
                      ))}
                    </NativeSelect>
                    <Input
                      size="sm"
                      className="min-w-40 flex-1 font-mono"
                      aria-label={t('je.jna_call_once_arg_value')}
                      data-testid={`bof-arg-value-${idx}`}
                      value={arg.value}
                      placeholder={
                        arg.type === 'b'
                          ? t('je.native_bof_bin_ph')
                          : t('je.jna_call_once_arg_value')
                      }
                      disabled={controlsDisabled}
                      onChange={(e) => {
                        const next = bofArgs.slice();
                        next[idx] = { ...arg, value: e.target.value };
                        setBofArgs(next);
                      }}
                    />
                    <Button
                      type="button"
                      size="icon-sm"
                      variant="ghost"
                      aria-label={t('common.delete')}
                      disabled={controlsDisabled}
                      onClick={() => setBofArgs(bofArgs.filter((_, i) => i !== idx))}
                    >
                      <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} />
                    </Button>
                  </div>
                ))
              )}
            </div>
          ) : (
            <Field>
              <FieldLabel htmlFor="native-bof-args-b64">{t('je.native_bof_args_b64')}</FieldLabel>
              <Input
                id="native-bof-args-b64"
                data-testid="native-bof-args-b64"
                className="font-mono text-xs"
                value={bofArgsB64}
                onChange={(e) => setBofArgsB64(e.target.value)}
                placeholder={t('je.native_bof_args_b64_ph')}
                disabled={controlsDisabled}
              />
            </Field>
          )}

          <Field>
            <FieldLabel htmlFor="native-bof-payload">{t('je.native_bof_bytes_label')}</FieldLabel>
            <Textarea
              id="native-bof-payload"
              data-testid="native-bof-payload-input"
              rows={3}
              className="font-mono text-xs"
              value={bofPayloadRaw}
              onChange={(e) => setBofPayloadRaw(e.target.value)}
              disabled={controlsDisabled}
            />
          </Field>

          <div>
            <Button
              type="button"
              data-testid="native-run-bof-btn"
              disabled={controlsDisabled || (!bofPayloadPath.trim() && !bofPayloadRaw.trim())}
              onClick={handleRunBOF}
            >
              {t('je.native_run_bof_btn')}
            </Button>
          </div>
        </section>
      )}

      {helperOut && (
        <section
          data-testid="native-helper-output"
          className="flex flex-col gap-2 rounded-xl border border-border bg-card p-4"
        >
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-xs font-semibold text-foreground">
              {t('je.native_output_title')}
            </span>
            {helperOut.exit_code !== undefined && (
              <Badge variant="outline">
                <span className="truncate">
                  {t('je.native_exit_badge', { code: asString(helperOut.exit_code) })}
                </span>
              </Badge>
            )}
            {Boolean(asString(helperOut.load_method)) && (
              <Badge
                variant="secondary"
                className="font-mono text-2xs"
                data-testid="native-load-method-badge"
              >
                <span className="truncate">
                  {t('je.native_load_method_badge', { method: asString(helperOut.load_method) })}
                </span>
              </Badge>
            )}
            {(helperOut.noexec_bypassed === true || helperOut.noexec_bypassed === '1') && (
              <Badge variant="info" className="text-2xs" data-testid="native-noexec-bypassed-badge">
                <span className="truncate">{t('je.native_noexec_bypassed')}</span>
              </Badge>
            )}
            {helperOut.crashed === '1' && (
              <Badge variant="destructive" data-testid="native-crash-badge">
                <span className="truncate">{t('je.native_crash_badge')}</span>
              </Badge>
            )}
          </div>
          {Boolean(asString(helperOut.output)) && (
            <ScrollArea
              variant="compact"
              className="max-h-48 rounded-md border border-border bg-background"
              viewportClassName="p-2"
            >
              <pre
                data-testid="native-bof-output-text"
                className="whitespace-pre-wrap break-all font-mono text-xs text-foreground"
              >
                {asString(helperOut.output)}
              </pre>
            </ScrollArea>
          )}
          {helperOut.arg_text_supported === '0' && Boolean(helperOut.arg_text_note) && (
            <Alert variant="info">
              <AlertDescription>
                {t('je.native_arg_text_note_label')}: {asString(helperOut.arg_text_note)}
              </AlertDescription>
            </Alert>
          )}
          <ScrollArea
            variant="compact"
            className="max-h-48 rounded-md border border-border bg-muted/30"
            viewportClassName="p-2"
          >
            <pre className="whitespace-pre-wrap break-all font-mono text-2xs">
              {JSON.stringify(helperOut, null, 2)}
            </pre>
          </ScrollArea>
        </section>
      )}
    </div>
  );
};
