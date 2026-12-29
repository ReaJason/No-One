import React, { useCallback, useEffect, useState } from 'react';

import { api, formatErrorHint } from '@/api';
import { NativePEForm } from '@/components/native-exec/NativePEForm';
import { NativeShellcodeForm } from '@/components/native-exec/NativeShellcodeForm';
import { useNativePayloadState } from '@/components/native-exec/useNativePayloadState';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { ScrollArea } from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { useExecPanelOp } from '@/hooks/useExecPanelOp';
import { asString, type DotNetTargetEnv } from '@/lib/dotnet/dotnetExecHelpers';
import { buildInlinePayloadRequest } from '@/lib/execHelpers';
import { useI18n } from '@/lib/i18n';
import type { DotNetExecEnvelope } from '@/types';
import type { DotNetExecConfirmState } from './DotNetExecConfirmDialog';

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
  const { busy, mountedRef, beginOp } = useExecPanelOp(siteId, onBusyChange);
  const [subMode, setSubMode] = useState<'shellcode' | 'pe'>('shellcode');
  const [probeOut, setProbeOut] = useState<Record<string, unknown> | null>(null);
  const [helperOut, setHelperOut] = useState<Record<string, unknown> | null>(null);

  const controlsDisabled = offlineCachedMode || busy;
  const payload = useNativePayloadState({
    siteId,
    targetEnv,
    controlsDisabled,
    mountedRef,
    prefill,
  });

  useEffect(() => {
    if (!prefill) return;
    setSubMode(prefill.mode);
  }, [prefill]);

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

  const handleRunShellcode = () => {
    if (controlsDisabled) return;
    const triple = `${payload.declOS}/${payload.declArch}/${payload.declBits}`;
    onRequestConfirm({
      title: t('de.native_confirm_shellcode_title'),
      description: t('de.native_confirm_shellcode_desc', { mode: payload.execMode, triple }),
      opsecOperation: 'dotnet.native.payload',
      requireCheckboxLabel:
        payload.execMode === 'in_process' ? t('de.confirm_in_process_ack') : undefined,
      destructive: true,
      onConfirm: async () => {
        if (offlineCachedMode) return;
        const op = beginOp();
        onError(null);
        try {
          const env = await api.executeDotNetNativeShellcode(siteId, {
            ...buildInlinePayloadRequest(payload.scPayloadPath, payload.scPayloadRaw),
            declared_os: payload.declOS.trim(),
            declared_arch: payload.declArch.trim(),
            declared_bits: payload.declBits.trim(),
            entry_offset: Number(payload.entryOffset) || 0,
            arg_text: payload.scArgText.trim() || undefined,
            execution_mode: payload.execMode,
            confirm_in_process: payload.execMode === 'in_process',
            timeout_ms: Number(payload.timeoutMs) || 10000,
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
          const env = await api.executeDotNetNativePE(siteId, {
            ...buildInlinePayloadRequest(payload.pePayloadPath, payload.pePayloadRaw),
            export_name: payload.exportName.trim() || undefined,
            arg_text: payload.peArgText.trim() || undefined,
            timeout_ms: Number(payload.timeoutMs) || 10000,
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
          <NativeShellcodeForm
            payload={payload}
            testIdPrefix="dotnet-native"
            controlsDisabled={controlsDisabled}
            modeHelperLabel={t('de.native_mode_helper')}
            modeInProcLabel={t('de.native_mode_inproc')}
            onRun={handleRunShellcode}
          />
        ) : (
          <NativePEForm
            payload={payload}
            testIdPrefix="dotnet-native"
            payloadInputTestId="dotnet-native-pe-payload-input"
            controlsDisabled={controlsDisabled}
            onRun={handleRunPE}
          />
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
