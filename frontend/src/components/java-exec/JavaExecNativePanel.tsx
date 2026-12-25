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
import { useI18n } from '@/lib/i18n';
import { bytesToBase64 } from '@/lib/javaExecHelpers';
import { checkPEArchMismatch, parsePEHeader, type PEHeaderInfo } from '@/lib/peParser';
import type { JavaExecEnvelope, JavaExecProbeData } from '@/types';
import type { JavaExecConfirmState } from './JavaExecConfirmDialog';

export interface NativePanelPrefill {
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
  activeMode: 'shellcode' | 'pe';
  offlineCachedMode: boolean;
  probeData: JavaExecProbeData | null;
  onEnvelope: (env: JavaExecEnvelope) => void;
  onError: (msg: string | null) => void;
  onRequestConfirm: (state: JavaExecConfirmState) => void;
  onAfterRun?: () => void;
  onBusyChange?: (busy: boolean) => void;
  initialAction?: 'native_probe';
  onInitialActionHandled?: () => void;
  prefill?: NativePanelPrefill | null;
}

interface ProbeDefaults {
  os?: string;
  arch?: string;
  bits?: string;
}

function asText(value: unknown): string {
  if (typeof value === 'string') return value;
  if (typeof value === 'number' || typeof value === 'boolean') return String(value);
  return '';
}

function deriveProbeDefaults(
  src: Record<string, unknown> | JavaExecProbeData | null
): ProbeDefaults {
  if (!src) return {};
  const rec = src as Record<string, unknown>;
  const probe = src as JavaExecProbeData;
  const osRaw = (asText(rec.target_os) || probe.os_name || '').toLowerCase();
  const archRaw = (asText(rec.target_arch) || probe.os_arch || '').toLowerCase();
  const bitsRaw = asText(rec.target_bits) || probe.bits || '64';
  const out: ProbeDefaults = {};
  if (osRaw.includes('mac') || osRaw.includes('darwin') || osRaw.includes('os x')) {
    out.os = 'darwin';
  } else if (osRaw.includes('win')) {
    out.os = 'windows';
  } else if (osRaw.includes('linux')) {
    out.os = 'linux';
  }
  if (archRaw.includes('arm64') || archRaw.includes('aarch64')) out.arch = 'aarch64';
  else if (archRaw.includes('64') || archRaw.includes('amd64')) out.arch = 'x86_64';
  else if (archRaw.includes('86')) out.arch = 'x86';
  if (bitsRaw) out.bits = bitsRaw;
  return out;
}

function isHexLike(raw: string): boolean {
  const clean = raw.replace(/^0x/i, '').replace(/\s+/g, '');
  return clean.length > 0 && clean.length % 2 === 0 && /^[0-9a-fA-F]+$/.test(clean);
}

export const JavaExecNativePanel: React.FC<Props> = ({
  siteId,
  activeMode,
  offlineCachedMode,
  probeData,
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
  const [busy, setBusy] = useState(false);
  const [probeResult, setProbeResult] = useState<Record<string, unknown> | null>(null);

  // Shellcode state
  const [execMode, setExecMode] = useState<'helper' | 'in_process'>('helper');
  const [declOS, setDeclOS] = useState('darwin');
  const [declArch, setDeclArch] = useState('aarch64');
  const [declBits, setDeclBits] = useState('64');
  const osEditedRef = useRef(false);
  const archEditedRef = useRef(false);
  const bitsEditedRef = useRef(false);
  const [entryOffset, setEntryOffset] = useState('0');
  const [scPayloadPath, setScPayloadPath] = useState('');
  const [scPayloadRaw, setScPayloadRaw] = useState('');
  const [scArgText, setScArgText] = useState('');

  // Windows PE state
  const [pePayloadPath, setPePayloadPath] = useState('');
  const [pePayloadRaw, setPePayloadRaw] = useState('');
  const [peFileLabel, setPeFileLabel] = useState('');
  const [peInfo, setPeInfo] = useState<PEHeaderInfo | null>(null);
  const [peParseFailed, setPeParseFailed] = useState(false);
  const [peDragActive, setPeDragActive] = useState(false);
  const [exportName, setExportName] = useState('');
  const [peArgText, setPeArgText] = useState('');

  const [timeoutMS, setTimeoutMS] = useState('10000');
  const [helperOut, setHelperOut] = useState<Record<string, unknown> | null>(null);

  const peFileInputRef = useRef<HTMLInputElement | null>(null);
  const scFileInputRef = useRef<HTMLInputElement | null>(null);
  const mountedRef = useRef(true);
  const siteGenRef = useRef(0);
  const reqSeqRef = useRef(0);
  const activeOpsRef = useRef(0);
  const onBusyChangeRef = useRef(onBusyChange);
  onBusyChangeRef.current = onBusyChange;

  const controlsDisabled = offlineCachedMode || busy;

  useEffect(() => {
    if (mountedRef.current) {
      onBusyChangeRef.current?.(busy);
    }
  }, [busy]);

  useEffect(() => {
    mountedRef.current = true;
    siteGenRef.current += 1;
    return () => {
      mountedRef.current = false;
      siteGenRef.current += 1;
      reqSeqRef.current += 1;
      activeOpsRef.current = 0;
      onBusyChangeRef.current?.(false);
    };
  }, [siteId]);

  useEffect(() => {
    if (!prefill) return;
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

  const beginOp = useCallback(() => {
    const gen = siteGenRef.current;
    const seq = ++reqSeqRef.current;
    activeOpsRef.current += 1;
    if (activeOpsRef.current === 1 && mountedRef.current) {
      setBusy(true);
    }
    return {
      isCurrent: () =>
        mountedRef.current && siteGenRef.current === gen && reqSeqRef.current === seq,
      end: () => {
        activeOpsRef.current = Math.max(0, activeOpsRef.current - 1);
        if (activeOpsRef.current === 0 && mountedRef.current) {
          setBusy(false);
        }
      },
    };
  }, []);

  useEffect(() => {
    if (!probeData) return;
    const defaults = deriveProbeDefaults(probeData);
    if (defaults.os && !osEditedRef.current) setDeclOS(defaults.os);
    if (defaults.arch && !archEditedRef.current) setDeclArch(defaults.arch);
    if (defaults.bits && !bitsEditedRef.current) setDeclBits(defaults.bits);
  }, [probeData]);

  const fillFromProbe = useCallback((src: Record<string, unknown> | JavaExecProbeData | null) => {
    const defaults = deriveProbeDefaults(src);
    if (defaults.os) {
      setDeclOS(defaults.os);
      osEditedRef.current = false;
    }
    if (defaults.arch) {
      setDeclArch(defaults.arch);
      archEditedRef.current = false;
    }
    if (defaults.bits) {
      setDeclBits(defaults.bits);
      bitsEditedRef.current = false;
    }
  }, []);

  const runProbe = useCallback(
    async (verify: boolean) => {
      if (offlineCachedMode) return;
      const op = beginOp();
      onError(null);
      try {
        const env = await api.javaExecNativeProbe(siteId, { verify_helper: verify });
        if (!op.isCurrent()) return;
        onEnvelope(env);
        setProbeResult(env.data || null);
        if (env.data) fillFromProbe(env.data);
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
    [beginOp, fillFromProbe, locale, offlineCachedMode, onEnvelope, onError, siteId]
  );

  useEffect(() => {
    if (initialAction !== 'native_probe') return;
    onInitialActionHandled?.();
    if (!offlineCachedMode) {
      void runProbe(false);
    }
  }, [initialAction, offlineCachedMode, onInitialActionHandled, runProbe]);

  const targetJvmBits = asText(probeResult?.target_bits) || probeData?.bits || '';
  const targetJvmArch = asText(probeResult?.target_arch) || probeData?.os_arch || '';
  const peMismatch = useMemo(
    () => checkPEArchMismatch(peInfo, targetJvmBits, targetJvmArch),
    [peInfo, targetJvmArch, targetJvmBits]
  );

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
    if (parsed && parsed.exports.length > 0 && !parsed.exports.includes(exportName)) {
      setExportName('');
    }
  };

  const handleLoadShellcodeFile = async (file: File) => {
    if (controlsDisabled) return;
    const buf = new Uint8Array(await file.arrayBuffer());
    if (!mountedRef.current) return;
    setScPayloadRaw(bytesToBase64(buf));
    setScPayloadPath('');
  };

  const handleRunShellcode = () => {
    if (controlsDisabled) return;
    const triple = `${declOS}/${declArch}/${declBits}`;
    onRequestConfirm({
      title: t('je.confirm_shellcode_title'),
      description: t('je.confirm_shellcode_desc', { mode: execMode, triple }),
      requireCheckboxLabel: execMode === 'in_process' ? t('je.confirm_in_process_ack') : undefined,
      destructive: true,
      onConfirm: async () => {
        if (offlineCachedMode) return;
        const op = beginOp();
        onError(null);
        try {
          const raw = scPayloadRaw.trim();
          const env = await api.javaExecNativeShellcode(siteId, {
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
            timeout_ms: Number(timeoutMS) || 10000,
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
          const raw = pePayloadRaw.trim();
          const env = await api.javaExecNativePE(siteId, {
            payload_path: pePayloadPath.trim() || undefined,
            payload_hex: !pePayloadPath.trim() && isHexLike(raw) ? raw : undefined,
            payload_b64: !pePayloadPath.trim() && !isHexLike(raw) ? raw : undefined,
            export_name: exportName.trim() || undefined,
            arg_text: peArgText.trim() || undefined,
            timeout_ms: Number(timeoutMS) || 10000,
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
      <section className="flex flex-col gap-2 rounded-xl border border-border bg-card p-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h3 className="text-sm font-semibold text-foreground">{t('je.native_probe_title')}</h3>
          <div className="flex flex-wrap items-center gap-2">
            <Button
              type="button"
              size="sm"
              variant="outline"
              data-testid="native-probe-btn"
              disabled={controlsDisabled}
              onClick={() => void runProbe(false)}
            >
              {t('je.native_probe_btn')}
            </Button>
            <Button
              type="button"
              size="sm"
              variant="outline"
              data-testid="native-verify-helper-btn"
              disabled={controlsDisabled}
              onClick={() => void runProbe(true)}
            >
              {t('je.native_verify_btn')}
            </Button>
          </div>
        </div>
        {probeResult && (
          <div className="flex flex-wrap items-center gap-2 font-mono text-2xs text-muted-foreground">
            <Badge variant={probeResult.helper_available ? 'default' : 'destructive'}>
              <span className="truncate">{asText(probeResult.helper_platform_id) || 'helper'}</span>
            </Badge>
            <span>
              {asText(probeResult.target_os)}/{asText(probeResult.target_arch)}-
              {asText(probeResult.target_bits)}
            </span>
            {probeResult.stdout ? (
              <span className="text-foreground">{asText(probeResult.stdout).trim()}</span>
            ) : null}
          </div>
        )}
      </section>

      {activeMode === 'shellcode' ? (
        <section className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <SegmentedControl
              size="sm"
              value={execMode}
              disabled={controlsDisabled}
              onValueChange={(v) => setExecMode(v === 'in_process' ? 'in_process' : 'helper')}
            >
              <SegmentedControlItem value="helper" data-testid="native-mode-helper">
                {t('je.native_mode_helper')}
              </SegmentedControlItem>
              <SegmentedControlItem value="in_process" data-testid="native-mode-inproc">
                {t('je.native_mode_inproc')}
              </SegmentedControlItem>
            </SegmentedControl>
            <div className="flex items-center gap-2">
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
              <Button
                type="button"
                size="sm"
                variant="outline"
                data-testid="native-fill-probe-btn"
                disabled={controlsDisabled}
                onClick={() => fillFromProbe(probeResult || probeData)}
              >
                {t('je.native_fill_probe')}
              </Button>
            </div>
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
              <FieldLabel htmlFor="native-shellcode-arg-text">
                {t('je.native_arg_text_label')}
              </FieldLabel>
              <Input
                id="native-shellcode-arg-text"
                data-testid="native-shellcode-arg-text"
                value={scArgText}
                onChange={(e) => setScArgText(e.target.value)}
                placeholder={t('je.native_arg_text_ph')}
                disabled={controlsDisabled}
              />
            </Field>
            <Field>
              <FieldLabel>{t('je.native_timeout_ms')}</FieldLabel>
              <Input
                value={timeoutMS}
                onChange={(e) => setTimeoutMS(e.target.value)}
                disabled={controlsDisabled}
              />
            </Field>
          </div>

          <Field>
            <FieldLabel>{t('je.native_payload_hex')}</FieldLabel>
            <Textarea
              data-testid="native-payload-input"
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
              data-testid="native-run-shellcode-btn"
              disabled={controlsDisabled}
              onClick={handleRunShellcode}
            >
              {t('je.native_run_shellcode_btn')}
            </Button>
          </div>
        </section>
      ) : (
        <section className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
          <p className="text-xs text-muted-foreground">{t('je.native_non_win_note')}</p>

          <div
            onDragOver={(e) => {
              e.preventDefault();
              if (!controlsDisabled) setPeDragActive(true);
            }}
            onDragLeave={() => setPeDragActive(false)}
            onDrop={(e) => {
              e.preventDefault();
              setPeDragActive(false);
              if (controlsDisabled) return;
              const file = e.dataTransfer.files?.[0];
              if (file) void handleLoadPEFile(file);
            }}
            data-testid="native-pe-dropzone"
            className={cn(
              'flex flex-wrap items-center justify-between gap-3 rounded-lg border border-dashed p-3 text-xs transition-colors',
              peDragActive ? 'border-primary bg-primary/5' : 'border-border bg-muted/20'
            )}
          >
            <div className="flex min-w-0 items-center gap-2">
              <HugeiconsIcon
                icon={Upload01Icon}
                strokeWidth={2}
                className="size-4 shrink-0 text-muted-foreground"
              />
              <div className="flex min-w-0 flex-col gap-1">
                <span className="font-medium text-foreground">{t('je.native_pe_drop_title')}</span>
                {peFileLabel && (
                  <span className="truncate font-mono text-2xs text-muted-foreground">
                    {peFileLabel}
                  </span>
                )}
              </div>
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
              data-testid="native-pe-file-input"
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
            <Alert variant="destructive" data-testid="native-pe-parse-error">
              <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} />
              <AlertDescription>{t('je.native_pe_parsed_invalid')}</AlertDescription>
            </Alert>
          )}

          {peInfo && (
            <div
              className="flex flex-wrap items-center gap-2"
              data-testid="native-pe-header-badges"
            >
              <Badge variant="secondary" className="font-mono text-2xs">
                <span className="truncate">{peInfo.format}</span>
              </Badge>
              <Badge variant="default" className="font-mono text-2xs">
                <span className="truncate">
                  {peInfo.arch}
                  {peInfo.bits ? ` (${t('je.arch_bits', { bits: String(peInfo.bits) })})` : ''}
                </span>
              </Badge>
              <Badge variant="outline" className="font-mono text-2xs">
                <span className="truncate">{peInfo.imageType}</span>
              </Badge>
              {peInfo.dllName && (
                <Badge variant="outline" className="font-mono text-2xs">
                  <span className="truncate">{peInfo.dllName}</span>
                </Badge>
              )}
              {peInfo.exports.length > 0 && (
                <Badge variant="secondary" className="font-mono text-2xs">
                  <span className="truncate">
                    {t('je.native_pe_exports_count', { count: String(peInfo.exports.length) })}
                  </span>
                </Badge>
              )}
            </div>
          )}

          {peInfo && peMismatch.mismatch && (
            <Alert variant="warning" data-testid="native-pe-arch-warning">
              <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} />
              <AlertDescription>
                {peMismatch.reason === 'bits'
                  ? t('je.native_pe_mismatch_bits', {
                      peBits: String(peInfo.bits),
                      peArch: peInfo.arch,
                      jvmBits: peMismatch.targetBits || targetJvmBits,
                    })
                  : t('je.native_pe_mismatch_arch', {
                      peArch: peInfo.arch,
                      jvmArch: targetJvmArch,
                    })}
              </AlertDescription>
            </Alert>
          )}

          <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
            <Field>
              <FieldLabel>{t('je.native_payload_path')}</FieldLabel>
              <Input
                value={pePayloadPath}
                onChange={(e) => setPePayloadPath(e.target.value)}
                disabled={controlsDisabled}
              />
            </Field>
            <Field>
              <FieldLabel>{t('je.native_timeout_ms')}</FieldLabel>
              <Input
                value={timeoutMS}
                onChange={(e) => setTimeoutMS(e.target.value)}
                disabled={controlsDisabled}
              />
            </Field>
          </div>

          <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
            {peInfo && peInfo.exports.length > 0 && (
              <Field>
                <FieldLabel htmlFor="native-pe-export-select">
                  {t('je.native_pe_exports_select', { count: String(peInfo.exports.length) })}
                </FieldLabel>
                <NativeSelect
                  id="native-pe-export-select"
                  size="sm"
                  className="w-full font-mono"
                  data-testid="native-pe-export-select"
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
            )}

            <Field>
              <FieldLabel htmlFor="native-pe-export-name">{t('je.native_export_name')}</FieldLabel>
              <Input
                id="native-pe-export-name"
                data-testid="native-pe-export-name"
                value={exportName}
                onChange={(e) => setExportName(e.target.value)}
                disabled={controlsDisabled}
              />
            </Field>

            <Field className={peInfo && peInfo.exports.length > 0 ? 'md:col-span-2' : undefined}>
              <FieldLabel htmlFor="native-pe-arg-text">{t('je.native_arg_text_label')}</FieldLabel>
              <Input
                id="native-pe-arg-text"
                data-testid="native-pe-arg-text"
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
              data-testid="native-payload-input"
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
              data-testid="native-run-pe-btn"
              disabled={controlsDisabled}
              onClick={handleRunPE}
            >
              {t('je.native_run_pe_btn')}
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
                  {t('je.native_exit_badge', { code: asText(helperOut.exit_code) })}
                </span>
              </Badge>
            )}
            {helperOut.crashed === '1' && (
              <Badge variant="destructive" data-testid="native-crash-badge">
                <span className="truncate">{t('je.native_crash_badge')}</span>
              </Badge>
            )}
          </div>
          {helperOut.arg_text_supported === '0' && Boolean(helperOut.arg_text_note) && (
            <Alert variant="info">
              <AlertDescription>
                {t('je.native_arg_text_note_label')}: {asText(helperOut.arg_text_note)}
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
