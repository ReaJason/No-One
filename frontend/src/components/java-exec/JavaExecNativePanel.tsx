import React, { useCallback, useEffect, useRef, useState } from 'react';
import { api, formatErrorHint } from '@/api';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Field, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { ScrollArea } from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Textarea } from '@/components/ui/textarea';
import { useI18n } from '@/lib/i18n';
import type { JavaExecEnvelope, JavaExecProbeData } from '@/types';
import type { JavaExecConfirmState } from './JavaExecConfirmDialog';
import { JavaExecJnaPanel } from './JavaExecJnaPanel';

interface Props {
  siteId: string;
  offlineCachedMode: boolean;
  probeData: JavaExecProbeData | null;
  onEnvelope: (env: JavaExecEnvelope) => void;
  onError: (msg: string | null) => void;
  onRequestConfirm: (state: JavaExecConfirmState) => void;
  onAfterRun?: () => void;
  onBusyChange?: (busy: boolean) => void;
  initialAction?: 'native_probe';
  onInitialActionHandled?: () => void;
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
  if (osRaw.includes('mac') || osRaw.includes('darwin') || osRaw.includes('os x'))
    out.os = 'darwin';
  else if (osRaw.includes('win')) out.os = 'windows';
  else if (osRaw.includes('linux')) out.os = 'linux';
  if (archRaw.includes('arm64') || archRaw.includes('aarch64')) out.arch = 'aarch64';
  else if (archRaw.includes('64') || archRaw.includes('amd64')) out.arch = 'x86_64';
  else if (archRaw.includes('86')) out.arch = 'x86';
  if (bitsRaw) out.bits = bitsRaw;
  return out;
}

export const JavaExecNativePanel: React.FC<Props> = ({
  siteId,
  offlineCachedMode,
  probeData,
  onEnvelope,
  onError,
  onRequestConfirm,
  onAfterRun,
  onBusyChange,
  initialAction,
  onInitialActionHandled,
}) => {
  const { t, locale } = useI18n();
  const [subTab, setSubTab] = useState<'lib' | 'shellcode' | 'pe'>('shellcode');
  const [busy, setBusy] = useState(false);
  const [embeddedJnaBusy, setEmbeddedJnaBusy] = useState(false);
  const [probeResult, setProbeResult] = useState<Record<string, unknown> | null>(null);
  const [execMode, setExecMode] = useState<'helper' | 'in_process'>('helper');
  const [declOS, setDeclOS] = useState('darwin');
  const [declArch, setDeclArch] = useState('aarch64');
  const [declBits, setDeclBits] = useState('64');
  const osEditedRef = useRef(false);
  const archEditedRef = useRef(false);
  const bitsEditedRef = useRef(false);
  const [entryOffset, setEntryOffset] = useState('0');
  const [payloadPath, setPayloadPath] = useState('');
  const [payloadRaw, setPayloadRaw] = useState('');
  const [exportName, setExportName] = useState('');
  const [timeoutMS, setTimeoutMS] = useState('10000');
  const [helperOut, setHelperOut] = useState<Record<string, unknown> | null>(null);

  const mountedRef = useRef(true);
  const siteGenRef = useRef(0);
  const reqSeqRef = useRef(0);
  const activeOpsRef = useRef(0);
  const onBusyChangeRef = useRef(onBusyChange);
  onBusyChangeRef.current = onBusyChange;

  const panelBusy = busy || embeddedJnaBusy;
  const controlsDisabled = offlineCachedMode || panelBusy;

  useEffect(() => {
    if (mountedRef.current) {
      onBusyChangeRef.current?.(panelBusy);
    }
  }, [panelBusy]);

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

  const isHexLike = (raw: string) => {
    const clean = raw.replace(/^0x/i, '').replace(/\s+/g, '');
    return clean.length > 0 && clean.length % 2 === 0 && /^[0-9a-fA-F]+$/.test(clean);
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
          const raw = payloadRaw.trim();
          const env = await api.javaExecNativeShellcode(siteId, {
            payload_path: payloadPath.trim() || undefined,
            payload_hex: !payloadPath.trim() && isHexLike(raw) ? raw : undefined,
            payload_b64: !payloadPath.trim() && !isHexLike(raw) ? raw : undefined,
            declared_os: declOS.trim(),
            declared_arch: declArch.trim(),
            declared_bits: declBits.trim(),
            entry_offset: Number(entryOffset) || 0,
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
          const raw = payloadRaw.trim();
          const env = await api.javaExecNativePE(siteId, {
            payload_path: payloadPath.trim() || undefined,
            payload_hex: !payloadPath.trim() && isHexLike(raw) ? raw : undefined,
            payload_b64: !payloadPath.trim() && !isHexLike(raw) ? raw : undefined,
            export_name: exportName.trim() || undefined,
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
    <div className="flex flex-col gap-4" data-testid="java-exec-native-panel">
      <section className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h3 className="text-sm font-semibold text-foreground">{t('je.native_probe_title')}</h3>
          <div className="flex flex-wrap items-center gap-2">
            <Button
              size="sm"
              variant="outline"
              data-testid="native-probe-btn"
              disabled={controlsDisabled}
              onClick={() => void runProbe(false)}
            >
              {t('je.native_probe_btn')}
            </Button>
            <Button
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
              {asText(probeResult.helper_platform_id) || 'helper'}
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

      <SegmentedControl
        value={subTab}
        disabled={controlsDisabled}
        onValueChange={(v) => setSubTab(v)}
      >
        <SegmentedControlItem value="lib" data-testid="native-tab-lib">
          {t('je.native_tab_lib')}
        </SegmentedControlItem>
        <SegmentedControlItem value="shellcode" data-testid="native-tab-shellcode">
          {t('je.native_tab_shellcode')}
        </SegmentedControlItem>
        <SegmentedControlItem value="pe" data-testid="native-tab-pe">
          {t('je.native_tab_pe')}
        </SegmentedControlItem>
      </SegmentedControl>

      {subTab === 'lib' && (
        <div className="flex flex-col gap-3">
          <p className="text-xs text-muted-foreground">{t('je.native_lib_note')}</p>
          <JavaExecJnaPanel
            siteId={siteId}
            offlineCachedMode={offlineCachedMode}
            onEnvelope={onEnvelope}
            onError={onError}
            onRequestConfirm={onRequestConfirm}
            onAfterRun={onAfterRun}
            onBusyChange={setEmbeddedJnaBusy}
            compactMode
          />
        </div>
      )}

      {(subTab === 'shellcode' || subTab === 'pe') && (
        <section className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
          {subTab === 'pe' && (
            <p className="text-xs text-muted-foreground">{t('je.native_non_win_note')}</p>
          )}
          {subTab === 'shellcode' && (
            <>
              <div className="flex flex-wrap items-center justify-between gap-2">
                <SegmentedControl
                  value={execMode}
                  disabled={controlsDisabled}
                  onValueChange={(v) => setExecMode(v)}
                >
                  <SegmentedControlItem value="helper" data-testid="native-mode-helper">
                    {t('je.native_mode_helper')}
                  </SegmentedControlItem>
                  <SegmentedControlItem value="in_process" data-testid="native-mode-inproc">
                    {t('je.native_mode_inproc')}
                  </SegmentedControlItem>
                </SegmentedControl>
                <Button
                  size="sm"
                  variant="outline"
                  data-testid="native-fill-probe-btn"
                  disabled={controlsDisabled}
                  onClick={() => fillFromProbe(probeResult || probeData)}
                >
                  {t('je.native_fill_probe')}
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
            </>
          )}

          <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
            <Field>
              <FieldLabel>{t('je.native_payload_path')}</FieldLabel>
              <Input
                value={payloadPath}
                onChange={(e) => setPayloadPath(e.target.value)}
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

          {subTab === 'pe' && (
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
            <FieldLabel>{t('je.native_payload_hex')}</FieldLabel>
            <Textarea
              data-testid="native-payload-input"
              rows={3}
              className="font-mono text-xs"
              value={payloadRaw}
              onChange={(e) => setPayloadRaw(e.target.value)}
              placeholder={declArch === 'aarch64' ? '40058052c0035fd6' : 'b82a000000c3'}
              disabled={controlsDisabled}
            />
          </Field>

          <Button
            data-testid={subTab === 'shellcode' ? 'native-run-shellcode-btn' : 'native-run-pe-btn'}
            disabled={controlsDisabled}
            onClick={subTab === 'shellcode' ? handleRunShellcode : handleRunPE}
          >
            {subTab === 'shellcode' ? t('je.native_run_shellcode_btn') : t('je.native_run_pe_btn')}
          </Button>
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
                {t('je.native_exit_badge', { code: asText(helperOut.exit_code) })}
              </Badge>
            )}
            {helperOut.crashed === '1' && (
              <Badge variant="destructive" data-testid="native-crash-badge">
                {t('je.native_crash_badge')}
              </Badge>
            )}
          </div>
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
