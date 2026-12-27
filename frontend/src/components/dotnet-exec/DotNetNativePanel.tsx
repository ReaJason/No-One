import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Alert02Icon, Upload01Icon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, formatErrorHint } from '@/api';
import { formatBytes } from '@/components/diagnostics/formatters';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Field, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { ScrollArea } from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Textarea } from '@/components/ui/textarea';
import { asString, bytesToBase64, type DotNetTargetEnv } from '@/lib/dotnet/dotnetExecHelpers';
import { useI18n } from '@/lib/i18n';
import { checkPEArchMismatch, parsePEHeader, type PEHeaderInfo } from '@/lib/peParser';
import type { DotNetExecEnvelope } from '@/types';
import type { DotNetExecConfirmState } from './DotNetExecConfirmDialog';
import { useDotNetPanelOp } from './useDotNetPanelOp';

export interface DotNetNativePrefill {
  nonce: number;
  mode: 'shellcode' | 'pe';
  declaredOs?: string;
  declaredArch?: string;
  declaredBits?: string;
  executionMode?: 'helper' | 'in_process';
  payloadPath?: string;
  exportName?: string;
  argText?: string;
}

interface Props {
  siteId: string;
  offlineCachedMode: boolean;
  targetEnv: DotNetTargetEnv;
  onEnvelope: (env: DotNetExecEnvelope) => void;
  onError: (msg: string | null) => void;
  onRequestConfirm: (state: DotNetExecConfirmState) => void;
  onJumpToInterop: () => void;
  onAfterRun?: () => void;
  onBusyChange?: (busy: boolean) => void;
  initialAction?: 'native_probe';
  onInitialActionHandled?: () => void;
  prefill?: DotNetNativePrefill | null;
}

function isHexLike(raw: string): boolean {
  const clean = raw.replace(/^0x/i, '').replace(/\s+/g, '');
  return clean.length > 0 && clean.length % 2 === 0 && /^[0-9a-fA-F]+$/.test(clean);
}

export const DotNetNativePanel: React.FC<Props> = ({
  siteId,
  offlineCachedMode,
  targetEnv,
  onEnvelope,
  onError,
  onRequestConfirm,
  onJumpToInterop,
  onAfterRun,
  onBusyChange,
  initialAction,
  onInitialActionHandled,
  prefill,
}) => {
  const { t, locale } = useI18n();
  const { busy, mountedRef, beginOp } = useDotNetPanelOp(siteId, onBusyChange);
  const [subMode, setSubMode] = useState<'shellcode' | 'pe'>('shellcode');
  const [execMode, setExecMode] = useState<'helper' | 'in_process'>('helper');
  const [declOS, setDeclOS] = useState<string>(targetEnv.osFamily || 'linux');
  const [declArch, setDeclArch] = useState<string>(targetEnv.normalizedArch || 'x86_64');
  const [declBits, setDeclBits] = useState<string>(targetEnv.bits || '64');
  const osEditedRef = useRef(false);
  const archEditedRef = useRef(false);
  const bitsEditedRef = useRef(false);
  const [entryOffset, setEntryOffset] = useState('0');
  const [scPayloadPath, setScPayloadPath] = useState('');
  const [scPayloadRaw, setScPayloadRaw] = useState('');
  const [scArgText, setScArgText] = useState('');

  const [pePayloadPath, setPePayloadPath] = useState('');
  const [pePayloadRaw, setPePayloadRaw] = useState('');
  const [peFileLabel, setPeFileLabel] = useState('');
  const [peInfo, setPeInfo] = useState<PEHeaderInfo | null>(null);
  const [peParseFailed, setPeParseFailed] = useState(false);
  const [exportName, setExportName] = useState('');
  const [peArgText, setPeArgText] = useState('');
  const [timeoutMs, setTimeoutMs] = useState('10000');

  const [probeOut, setProbeOut] = useState<Record<string, unknown> | null>(null);
  const [helperOut, setHelperOut] = useState<Record<string, unknown> | null>(null);

  const peFileInputRef = useRef<HTMLInputElement | null>(null);
  const scFileInputRef = useRef<HTMLInputElement | null>(null);

  useEffect(() => {
    if (targetEnv.osFamily && !osEditedRef.current) setDeclOS(targetEnv.osFamily);
    if (targetEnv.normalizedArch && !archEditedRef.current) setDeclArch(targetEnv.normalizedArch);
    if (targetEnv.bits && !bitsEditedRef.current) setDeclBits(targetEnv.bits);
  }, [targetEnv.bits, targetEnv.normalizedArch, targetEnv.osFamily]);

  useEffect(() => {
    if (!prefill) return;
    setSubMode(prefill.mode);
    if (prefill.mode === 'shellcode') {
      if (prefill.declaredOs) {
        setDeclOS(prefill.declaredOs);
        osEditedRef.current = true;
      }
      if (prefill.declaredArch) {
        setDeclArch(prefill.declaredArch);
        archEditedRef.current = true;
      }
      if (prefill.declaredBits) {
        setDeclBits(prefill.declaredBits);
        bitsEditedRef.current = true;
      }
      if (prefill.executionMode) setExecMode(prefill.executionMode);
      if (prefill.payloadPath !== undefined) setScPayloadPath(prefill.payloadPath);
      if (prefill.argText !== undefined) setScArgText(prefill.argText);
    } else {
      if (prefill.payloadPath !== undefined) setPePayloadPath(prefill.payloadPath);
      if (prefill.exportName !== undefined) setExportName(prefill.exportName);
      if (prefill.argText !== undefined) setPeArgText(prefill.argText);
    }
  }, [prefill]);

  const controlsDisabled = offlineCachedMode || busy;

  const handleProbe = useCallback(async () => {
    if (offlineCachedMode) return;
    const op = beginOp();
    onError(null);
    try {
      const env = await api.probeDotNetNative(siteId, { verify_helper: true });
      if (!op.isCurrent()) return;
      onEnvelope(env);
      setProbeOut(env.data ?? null);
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
  }, [beginOp, locale, offlineCachedMode, onAfterRun, onEnvelope, onError, siteId]);

  useEffect(() => {
    if (initialAction !== 'native_probe') return;
    onInitialActionHandled?.();
    if (!offlineCachedMode) {
      void handleProbe();
    }
  }, [handleProbe, initialAction, offlineCachedMode, onInitialActionHandled]);

  const peMismatch = useMemo(
    () => checkPEArchMismatch(peInfo, targetEnv.bits, targetEnv.osArch || targetEnv.normalizedArch),
    [peInfo, targetEnv.bits, targetEnv.normalizedArch, targetEnv.osArch]
  );

  const handleLoadShellcodeFile = async (file: File) => {
    if (controlsDisabled) return;
    const buf = new Uint8Array(await file.arrayBuffer());
    if (!mountedRef.current) return;
    setScPayloadRaw(bytesToBase64(buf));
    setScPayloadPath('');
  };

  const handleLoadPEFile = async (file: File) => {
    if (controlsDisabled) return;
    const buf = new Uint8Array(await file.arrayBuffer());
    if (!mountedRef.current) return;
    setPePayloadRaw(bytesToBase64(buf));
    setPePayloadPath('');
    setPeFileLabel(`${file.name} (${formatBytes(buf.byteLength)})`);
    const parsed = parsePEHeader(buf);
    setPeInfo(parsed);
    setPeParseFailed(parsed === null);
  };

  const handleRunShellcode = () => {
    if (controlsDisabled) return;
    const triple = `${declOS}/${declArch}/${declBits}`;
    onRequestConfirm({
      title: t('de.native_confirm_shellcode_title'),
      description: t('de.native_confirm_shellcode_desc', { mode: execMode, triple }),
      opsecOperation: 'dotnet.native.payload',
      requireCheckboxLabel: execMode === 'in_process' ? t('de.confirm_in_process_ack') : undefined,
      destructive: true,
      onConfirm: async () => {
        if (offlineCachedMode) return;
        const op = beginOp();
        onError(null);
        try {
          const raw = scPayloadRaw.trim();
          const env = await api.executeDotNetNativeShellcode(siteId, {
            payload_path: scPayloadPath.trim() || undefined,
            payload_hex: !scPayloadPath.trim() && isHexLike(raw) ? raw : undefined,
            payload_b64: !scPayloadPath.trim() && !isHexLike(raw) ? raw : undefined,
            declared_os: declOS.trim(),
            declared_arch: declArch.trim(),
            declared_bits: declBits.trim(),
            entry_offset: Number(entryOffset) || 0,
            arg_text: scArgText.trim() || undefined,
            execution_mode: execMode,
            confirm_in_process: execMode === 'in_process',
            timeout_ms: Number(timeoutMs) || 10000,
          });
          if (!op.isCurrent()) return;
          onEnvelope(env);
          setHelperOut(env.data ?? null);
          onAfterRun?.();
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
      },
    });
  };

  const handleRunPE = () => {
    if (controlsDisabled) return;
    onRequestConfirm({
      title: t('de.native_confirm_pe_title'),
      description: t('de.native_confirm_pe_desc'),
      opsecOperation: 'dotnet.native.payload',
      destructive: true,
      onConfirm: async () => {
        if (offlineCachedMode) return;
        const op = beginOp();
        onError(null);
        try {
          const raw = pePayloadRaw.trim();
          const env = await api.executeDotNetNativePE(siteId, {
            payload_path: pePayloadPath.trim() || undefined,
            payload_hex: !pePayloadPath.trim() && isHexLike(raw) ? raw : undefined,
            payload_b64: !pePayloadPath.trim() && !isHexLike(raw) ? raw : undefined,
            export_name: exportName.trim() || undefined,
            arg_text: peArgText.trim() || undefined,
            timeout_ms: Number(timeoutMs) || 10000,
          });
          if (!op.isCurrent()) return;
          onEnvelope(env);
          setHelperOut(env.data ?? null);
          onAfterRun?.();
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
      },
    });
  };

  return (
    <div className="flex flex-col gap-3" data-testid="dotnet-exec-native-panel">
      <section className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex min-w-0 flex-col gap-1">
            <h3 className="text-sm font-semibold text-foreground">{t('de.native_title')}</h3>
            <p className="text-xs text-muted-foreground">{t('de.native_desc')}</p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Button
              type="button"
              size="sm"
              variant="outline"
              data-testid="dotnet-native-jump-interop-btn"
              onClick={onJumpToInterop}
            >
              {t('de.native_jump_interop')}
            </Button>
            <Button
              type="button"
              size="sm"
              variant="outline"
              data-testid="dotnet-native-probe-btn"
              disabled={controlsDisabled}
              onClick={() => void handleProbe()}
            >
              {t('de.native_probe_btn')}
            </Button>
          </div>
        </div>

        <div className="flex flex-wrap items-center justify-between gap-2">
          <SegmentedControl
            size="sm"
            value={subMode}
            disabled={controlsDisabled}
            onValueChange={(v) => setSubMode(v === 'pe' ? 'pe' : 'shellcode')}
          >
            <SegmentedControlItem value="shellcode" data-testid="dotnet-native-submode-shellcode">
              {t('de.native_submode_shellcode')}
            </SegmentedControlItem>
            <SegmentedControlItem value="pe" data-testid="dotnet-native-submode-pe">
              {t('de.native_submode_pe')}
            </SegmentedControlItem>
          </SegmentedControl>

          {probeOut && (
            <Badge
              variant={probeOut.helper_available ? 'secondary' : 'destructive'}
              className="font-mono text-2xs"
            >
              <span className="truncate">
                {asString(probeOut.helper_platform_id) || asString(probeOut.os_arch) || 'helper'}
              </span>
            </Badge>
          )}
        </div>

        {subMode === 'shellcode' ? (
          <div className="flex flex-col gap-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <SegmentedControl
                size="sm"
                value={execMode}
                disabled={controlsDisabled}
                onValueChange={(v) => setExecMode(v === 'in_process' ? 'in_process' : 'helper')}
              >
                <SegmentedControlItem value="helper" data-testid="dotnet-native-mode-helper">
                  {t('de.native_mode_helper')}
                </SegmentedControlItem>
                <SegmentedControlItem value="in_process" data-testid="dotnet-native-mode-inproc">
                  {t('de.native_mode_inproc')}
                </SegmentedControlItem>
              </SegmentedControl>

              <input
                ref={scFileInputRef}
                type="file"
                className="hidden"
                disabled={controlsDisabled}
                onChange={(e) => {
                  const file = e.target.files?.[0];
                  e.target.value = '';
                  if (file) void handleLoadShellcodeFile(file);
                }}
              />
              <Button
                type="button"
                size="sm"
                variant="outline"
                disabled={controlsDisabled}
                onClick={() => scFileInputRef.current?.click()}
              >
                <HugeiconsIcon icon={Upload01Icon} strokeWidth={2} data-icon="inline-start" />
                {t('je.native_shellcode_file_btn')}
              </Button>
            </div>

            <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
              <Field>
                <FieldLabel>{t('je.native_decl_os')}</FieldLabel>
                <Input
                  disabled={controlsDisabled}
                  value={declOS}
                  onChange={(e) => {
                    osEditedRef.current = true;
                    setDeclOS(e.target.value);
                  }}
                />
              </Field>
              <Field>
                <FieldLabel>{t('je.native_decl_arch')}</FieldLabel>
                <Input
                  disabled={controlsDisabled}
                  value={declArch}
                  onChange={(e) => {
                    archEditedRef.current = true;
                    setDeclArch(e.target.value);
                  }}
                />
              </Field>
              <Field>
                <FieldLabel>{t('je.native_decl_bits')}</FieldLabel>
                <Input
                  disabled={controlsDisabled}
                  value={declBits}
                  onChange={(e) => {
                    bitsEditedRef.current = true;
                    setDeclBits(e.target.value);
                  }}
                />
              </Field>
              <Field>
                <FieldLabel>{t('je.native_entry_offset')}</FieldLabel>
                <Input
                  disabled={controlsDisabled}
                  value={entryOffset}
                  onChange={(e) => setEntryOffset(e.target.value)}
                />
              </Field>
            </div>

            <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
              <Field>
                <FieldLabel>{t('je.native_payload_path')}</FieldLabel>
                <Input
                  value={scPayloadPath}
                  onChange={(e) => setScPayloadPath(e.target.value)}
                  disabled={controlsDisabled}
                />
              </Field>
              <Field>
                <FieldLabel>{t('je.native_arg_text_label')}</FieldLabel>
                <Input
                  value={scArgText}
                  onChange={(e) => setScArgText(e.target.value)}
                  placeholder={t('je.native_arg_text_ph')}
                  disabled={controlsDisabled}
                />
              </Field>
              <Field>
                <FieldLabel>{t('je.native_timeout_ms')}</FieldLabel>
                <Input
                  value={timeoutMs}
                  onChange={(e) => setTimeoutMs(e.target.value)}
                  disabled={controlsDisabled}
                />
              </Field>
            </div>

            <Field>
              <FieldLabel>{t('je.native_payload_hex')}</FieldLabel>
              <Textarea
                data-testid="dotnet-native-payload-input"
                rows={3}
                className="font-mono text-xs"
                value={scPayloadRaw}
                onChange={(e) => setScPayloadRaw(e.target.value)}
                placeholder={declArch === 'aarch64' ? '40058052c0035fd6' : 'b82a000000c3'}
                disabled={controlsDisabled}
              />
            </Field>

            <div>
              <Button
                type="button"
                data-testid="dotnet-native-run-shellcode-btn"
                disabled={controlsDisabled}
                onClick={handleRunShellcode}
              >
                {t('je.native_run_shellcode_btn')}
              </Button>
            </div>
          </div>
        ) : (
          <div className="flex flex-col gap-3">
            <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-dashed border-border bg-muted/20 p-3 text-xs">
              <div className="flex min-w-0 items-center gap-2">
                <HugeiconsIcon
                  icon={Upload01Icon}
                  strokeWidth={2}
                  className="size-4 shrink-0 text-muted-foreground"
                />
                <span
                  className={cn('truncate', peFileLabel ? 'font-mono' : 'text-muted-foreground')}
                >
                  {peFileLabel || t('je.native_pe_drop_title')}
                </span>
              </div>
              <input
                ref={peFileInputRef}
                type="file"
                accept=".exe,.dll,.bin"
                className="hidden"
                disabled={controlsDisabled}
                onChange={(e) => {
                  const file = e.target.files?.[0];
                  e.target.value = '';
                  if (file) void handleLoadPEFile(file);
                }}
              />
              <Button
                type="button"
                size="sm"
                variant="outline"
                disabled={controlsDisabled}
                onClick={() => peFileInputRef.current?.click()}
              >
                {t('je.native_pe_file_btn')}
              </Button>
            </div>

            {peParseFailed && (
              <Alert variant="destructive">
                <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} />
                <AlertDescription>{t('je.native_pe_parsed_invalid')}</AlertDescription>
              </Alert>
            )}

            {peInfo && peMismatch.mismatch && (
              <Alert variant="warning">
                <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} />
                <AlertDescription>
                  {peMismatch.reason === 'bits'
                    ? t('je.native_pe_mismatch_bits', {
                        peBits: String(peInfo.bits),
                        peArch: peInfo.arch,
                        jvmBits: peMismatch.targetBits || targetEnv.bits,
                      })
                    : t('je.native_pe_mismatch_arch', {
                        peArch: peInfo.arch,
                        jvmArch: targetEnv.osArch || targetEnv.normalizedArch,
                      })}
                </AlertDescription>
              </Alert>
            )}

            <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
              <Field>
                <FieldLabel>{t('je.native_payload_path')}</FieldLabel>
                <Input
                  value={pePayloadPath}
                  onChange={(e) => setPePayloadPath(e.target.value)}
                  disabled={controlsDisabled}
                />
              </Field>
              {peInfo && peInfo.exports.length > 0 ? (
                <Field>
                  <FieldLabel>
                    {t('je.native_pe_exports_select', { count: String(peInfo.exports.length) })}
                  </FieldLabel>
                  <NativeSelect
                    size="sm"
                    className="w-full font-mono"
                    disabled={controlsDisabled}
                    value={peInfo.exports.includes(exportName) ? exportName : ''}
                    onChange={(e) => setExportName(e.target.value)}
                  >
                    <NativeSelectOption value="">
                      {t('je.native_pe_export_default')}
                    </NativeSelectOption>
                    {peInfo.exports.map((exp) => (
                      <NativeSelectOption key={exp} value={exp}>
                        {exp}
                      </NativeSelectOption>
                    ))}
                  </NativeSelect>
                </Field>
              ) : (
                <Field>
                  <FieldLabel>{t('je.native_export_name')}</FieldLabel>
                  <Input
                    value={exportName}
                    onChange={(e) => setExportName(e.target.value)}
                    disabled={controlsDisabled}
                  />
                </Field>
              )}
              <Field>
                <FieldLabel>{t('je.native_arg_text_label')}</FieldLabel>
                <Input
                  value={peArgText}
                  onChange={(e) => setPeArgText(e.target.value)}
                  placeholder={t('je.native_arg_text_ph')}
                  disabled={controlsDisabled}
                />
              </Field>
            </div>

            <Field>
              <FieldLabel>{t('je.native_payload_hex')}</FieldLabel>
              <Textarea
                data-testid="dotnet-native-pe-payload-input"
                rows={3}
                className="font-mono text-xs"
                value={pePayloadRaw}
                onChange={(e) => {
                  setPePayloadRaw(e.target.value);
                  setPeInfo(null);
                  setPeParseFailed(false);
                }}
                disabled={controlsDisabled}
              />
            </Field>

            <div>
              <Button
                type="button"
                data-testid="dotnet-native-run-pe-btn"
                disabled={controlsDisabled}
                onClick={handleRunPE}
              >
                {t('je.native_run_pe_btn')}
              </Button>
            </div>
          </div>
        )}
      </section>

      {helperOut && (
        <section
          data-testid="dotnet-native-output"
          className="flex flex-col gap-2 rounded-xl border border-border bg-card p-4"
        >
          <span className="text-xs font-semibold text-foreground">
            {t('je.native_output_title')}
          </span>
          <ScrollArea
            variant="compact"
            className="max-h-48 rounded-md border border-border bg-muted/30"
            viewportClassName="p-2"
          >
            <pre className="whitespace-pre-wrap break-all font-mono text-2xs text-foreground">
              {JSON.stringify(helperOut, null, 2)}
            </pre>
          </ScrollArea>
        </section>
      )}
    </div>
  );
};
