import React, { useCallback, useEffect, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Copy01Icon, PlayIcon } from '@hugeicons/core-free-icons';

import { api, formatErrorHint } from '@/api';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Field, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Switch } from '@/components/ui/switch';
import { pushToast } from '@/components/ui/toast';
import { copyText } from '@/lib/clipboard';
import { asString } from '@/lib/dotnet/dotnetExecHelpers';
import { useI18n } from '@/lib/i18n';
import type { DotNetExecEnvelope, DotNetInteropArgSpec } from '@/types';
import { useExecPanelOp } from '@/hooks/useExecPanelOp';
import type { DotNetExecConfirmState } from './DotNetExecConfirmDialog';

interface Props {
  siteId: string;
  offlineCachedMode: boolean;
  onEnvelope: (env: DotNetExecEnvelope) => void;
  onError: (msg: string | null) => void;
  onRequestConfirm: (state: DotNetExecConfirmState) => void;
  onAfterRun?: () => void;
  onBusyChange?: (busy: boolean) => void;
  initialAction?: 'interop_status';
  onInitialActionHandled?: () => void;
}

const INTEROP_ARG_TYPES = [
  'int32',
  'uint32',
  'int64',
  'uint64',
  'int16',
  'uint16',
  'int8',
  'uint8',
  'float',
  'double',
  'bool',
  'bool32',
  'cstring',
  'wide_string',
  'bytes',
  'pointer',
  'intptr',
] as const;

const INTEROP_RET_TYPES = [
  'void',
  ...INTEROP_ARG_TYPES.filter((type) => type !== 'bytes'),
] as const;
const CALLING_CONVS = ['cdecl', 'stdcall'] as const;

export const DotNetInteropPanel: React.FC<Props> = ({
  siteId,
  offlineCachedMode,
  onEnvelope,
  onError,
  onRequestConfirm,
  onAfterRun,
  onBusyChange,
  initialAction,
  onInitialActionHandled,
}) => {
  const { t, locale } = useI18n();
  const { busy, beginOp } = useExecPanelOp(siteId, onBusyChange);

  const [library, setLibrary] = useState('libc.so.6');
  const [libId, setLibId] = useState('');
  const [symbol, setSymbol] = useState('strlen');
  const [fnPtr, setFnPtr] = useState('');
  const [callingConv, setCallingConv] = useState<'cdecl' | 'stdcall'>('cdecl');
  const [retType, setRetType] = useState('int32');
  const [captureLastError, setCaptureLastError] = useState(true);
  const [callArgs, setCallArgs] = useState<Array<{ type: string; value: string }>>([
    { type: 'cstring', value: 'hello' },
  ]);

  const [allocSize, setAllocSize] = useState('64');
  const [allocStr, setAllocStr] = useState('noone-interop');
  const [wideStr, setWideStr] = useState(false);
  const [memHandle, setMemHandle] = useState('');
  const [readLength, setReadLength] = useState('64');
  const [writeHex, setWriteHex] = useState('');

  const [statusData, setStatusData] = useState<Record<string, unknown> | null>(null);
  const [outputData, setOutputData] = useState<Record<string, unknown> | null>(null);

  const controlsDisabled = offlineCachedMode || busy;

  const inspectStatus = useCallback(async () => {
    if (offlineCachedMode) return;
    const op = beginOp();
    onError(null);
    try {
      const env = await api.inspectDotNetInterop(siteId, { action: 'status' });
      if (!op.isCurrent()) return;
      onEnvelope(env);
      setStatusData(env.data ?? null);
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
    if (initialAction !== 'interop_status') return;
    onInitialActionHandled?.();
    if (!offlineCachedMode) {
      void inspectStatus();
    }
  }, [initialAction, inspectStatus, offlineCachedMode, onInitialActionHandled]);

  const runRuntime = async (body: Parameters<typeof api.manageDotNetInteropRuntime>[1]) => {
    if (offlineCachedMode) return;
    const op = beginOp();
    onError(null);
    try {
      const env = await api.manageDotNetInteropRuntime(siteId, body);
      if (!op.isCurrent()) return;
      onEnvelope(env);
      setStatusData(env.data ?? null);
      const nextLibId = asString(env.data?.lib_id);
      if (nextLibId) setLibId(nextLibId);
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

  const runNative = async (body: Parameters<typeof api.invokeDotNetInteropNative>[1]) => {
    if (offlineCachedMode) return;
    const op = beginOp();
    onError(null);
    try {
      const env = await api.invokeDotNetInteropNative(siteId, body);
      if (!op.isCurrent()) return;
      onEnvelope(env);
      setOutputData(env.data ?? null);
      const nextLibId = asString(env.data?.lib_id);
      if (nextLibId) setLibId(nextLibId);
      const nextFnPtr = asString(env.data?.fn_ptr);
      if (nextFnPtr) setFnPtr(nextFnPtr);
      const nextHandle = asString(env.data?.handle_id) || asString(env.data?.mem_id);
      if (nextHandle) setMemHandle(nextHandle);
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

  const handleLoadLibrary = () => {
    if (controlsDisabled || !library.trim()) return;
    onRequestConfirm({
      title: t('de.interop_confirm_load_title'),
      description: t('de.interop_confirm_load_desc', { library: library.trim() }),
      opsecOperation: 'dotnet.code_exec.native_library',
      destructive: true,
      onConfirm: () => runNative({ action: 'load_library', library: library.trim() }),
    });
  };

  const handleReleaseLibrary = () => {
    if (controlsDisabled || !libId.trim()) return;
    onRequestConfirm({
      title: t('de.interop_confirm_unload_title'),
      description: t('de.interop_confirm_unload_desc'),
      opsecOperation: 'dotnet.code_exec.native_library',
      destructive: true,
      onConfirm: () => runNative({ action: 'release_library', lib_id: libId.trim(), force: true }),
    });
  };

  const handleCleanupAll = () => {
    if (controlsDisabled) return;
    onRequestConfirm({
      title: t('de.interop_confirm_unload_title'),
      description: t('de.interop_confirm_unload_desc'),
      opsecOperation: 'dotnet.code_exec.interop_runtime',
      destructive: true,
      onConfirm: () => runRuntime({ action: 'cleanup', force: true }),
    });
  };

  const handleCall = () => {
    if (controlsDisabled || (!library.trim() && !libId.trim() && !fnPtr.trim())) return;
    const argsPayload: DotNetInteropArgSpec[] = callArgs.map((item) => ({
      type: item.type,
      value: item.value,
    }));
    const executeCall = () =>
      runNative({
        action: 'call',
        library: library.trim() || undefined,
        lib_id: libId.trim() || undefined,
        symbol: symbol.trim() || undefined,
        fn_ptr: fnPtr.trim() || undefined,
        calling_conv: callingConv,
        return_type: retType,
        capture_last_error: captureLastError,
        args: argsPayload,
      });
    if (library.trim() && !libId.trim() && !fnPtr.trim()) {
      onRequestConfirm({
        title: t('de.interop_confirm_load_title'),
        description: t('de.interop_confirm_load_desc', { library: library.trim() }),
        opsecOperation: 'dotnet.code_exec.native_library',
        destructive: true,
        onConfirm: executeCall,
      });
      return;
    }
    void executeCall();
  };

  return (
    <div className="flex flex-col gap-3" data-testid="dotnet-exec-interop-panel">
      {/* Status & Bridge Leases Card */}
      <section className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex min-w-0 flex-col gap-1">
            <h3 className="text-sm font-semibold text-foreground">{t('de.interop_title')}</h3>
            <p className="text-xs text-muted-foreground">{t('de.interop_desc')}</p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Button
              type="button"
              size="sm"
              variant="outline"
              data-testid="dotnet-interop-status-btn"
              disabled={controlsDisabled}
              onClick={() => void inspectStatus()}
            >
              {t('de.interop_status_btn')}
            </Button>
            <Button
              type="button"
              size="sm"
              variant="destructive"
              data-testid="dotnet-interop-cleanup-btn"
              disabled={controlsDisabled}
              onClick={handleCleanupAll}
            >
              {t('de.interop_cleanup_btn')}
            </Button>
          </div>
        </div>

        {statusData && (
          <ScrollArea
            variant="compact"
            className="max-h-40 rounded-md border border-border bg-muted/30"
            viewportClassName="p-2"
          >
            <pre
              data-testid="dotnet-interop-status-json"
              className="whitespace-pre-wrap break-all font-mono text-2xs text-foreground"
            >
              {JSON.stringify(statusData, null, 2)}
            </pre>
          </ScrollArea>
        )}
      </section>

      {/* Library Load & EmitCalli Invocation Builder */}
      <section className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
        <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
          <Field>
            <FieldLabel htmlFor="dotnet-interop-lib">{t('de.interop_lib_label')}</FieldLabel>
            <Input
              id="dotnet-interop-lib"
              data-testid="dotnet-interop-library-input"
              className="font-mono"
              value={library}
              onChange={(e) => setLibrary(e.target.value)}
              placeholder={t('de.interop_lib_ph')}
              disabled={controlsDisabled}
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="dotnet-interop-lib-id">{t('de.interop_lib_id_label')}</FieldLabel>
            <Input
              id="dotnet-interop-lib-id"
              data-testid="dotnet-interop-lib-id-input"
              className="font-mono"
              value={libId}
              onChange={(e) => setLibId(e.target.value)}
              disabled={controlsDisabled}
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="dotnet-interop-symbol">{t('de.interop_symbol_label')}</FieldLabel>
            <Input
              id="dotnet-interop-symbol"
              data-testid="dotnet-interop-symbol-input"
              className="font-mono"
              value={symbol}
              onChange={(e) => setSymbol(e.target.value)}
              placeholder={t('de.interop_symbol_ph')}
              disabled={controlsDisabled}
            />
          </Field>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <Button
            type="button"
            size="sm"
            variant="outline"
            data-testid="dotnet-interop-load-lib-btn"
            disabled={controlsDisabled || !library.trim()}
            onClick={handleLoadLibrary}
          >
            {t('de.interop_load_lib_btn')}
          </Button>
          <Button
            type="button"
            size="sm"
            variant="outline"
            data-testid="dotnet-interop-get-export-btn"
            disabled={controlsDisabled || !libId.trim() || !symbol.trim()}
            onClick={() =>
              void runNative({
                action: 'get_export',
                lib_id: libId.trim(),
                symbol: symbol.trim(),
              })
            }
          >
            {t('de.interop_get_export_btn')}
          </Button>
          <Button
            type="button"
            size="sm"
            variant="ghost"
            data-testid="dotnet-interop-unload-lib-btn"
            disabled={controlsDisabled || !libId.trim()}
            onClick={handleReleaseLibrary}
          >
            {t('de.interop_unload_lib_btn')}
          </Button>
        </div>

        <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
          <Field>
            <FieldLabel htmlFor="dotnet-interop-cconv">{t('de.interop_calling_conv')}</FieldLabel>
            <NativeSelect
              id="dotnet-interop-cconv"
              size="sm"
              className="w-full font-mono"
              disabled={controlsDisabled}
              value={callingConv}
              onChange={(e) => setCallingConv(e.target.value === 'stdcall' ? 'stdcall' : 'cdecl')}
            >
              <NativeSelectOption value="cdecl">{CALLING_CONVS[0]}</NativeSelectOption>
              <NativeSelectOption value="stdcall">{CALLING_CONVS[1]}</NativeSelectOption>
            </NativeSelect>
          </Field>
          <Field>
            <FieldLabel htmlFor="dotnet-interop-ret">{t('de.interop_return_type')}</FieldLabel>
            <NativeSelect
              id="dotnet-interop-ret"
              size="sm"
              className="w-full font-mono"
              data-testid="dotnet-interop-ret-select"
              disabled={controlsDisabled}
              value={retType}
              onChange={(e) => setRetType(e.target.value)}
            >
              {INTEROP_RET_TYPES.map((rt) => (
                <NativeSelectOption key={rt} value={rt}>
                  {rt}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          </Field>
          <div className="flex items-end pb-1">
            <Field orientation="horizontal" className="w-auto">
              <Switch
                id="dotnet-interop-last-error"
                checked={captureLastError}
                onCheckedChange={setCaptureLastError}
                disabled={controlsDisabled}
                data-testid="dotnet-interop-last-error-switch"
              />
              <FieldLabel
                htmlFor="dotnet-interop-last-error"
                className="cursor-pointer font-normal"
              >
                {t('de.interop_capture_last_error')}
              </FieldLabel>
            </Field>
          </div>
        </div>

        <div className="flex flex-col gap-2">
          <div className="flex items-center justify-between gap-2">
            <span className="text-xs font-medium text-foreground">
              {t('de.interop_args_title')}
            </span>
            <Button
              type="button"
              size="xs"
              variant="outline"
              data-testid="dotnet-interop-add-arg-btn"
              disabled={controlsDisabled || callArgs.length >= 16}
              onClick={() => setCallArgs([...callArgs, { type: 'int32', value: '0' }])}
            >
              {t('de.interop_add_arg')}
            </Button>
          </div>

          {callArgs.map((arg, idx) => (
            <div key={idx} className="flex flex-wrap items-center gap-2">
              <NativeSelect
                size="sm"
                className="w-40 font-mono"
                aria-label={t('de.interop_arg_type')}
                disabled={controlsDisabled}
                value={arg.type}
                onChange={(e) => {
                  const next = callArgs.slice();
                  next[idx] = { ...arg, type: e.target.value };
                  setCallArgs(next);
                }}
              >
                {INTEROP_ARG_TYPES.map((at) => (
                  <NativeSelectOption key={at} value={at}>
                    {at}
                  </NativeSelectOption>
                ))}
              </NativeSelect>
              <Input
                size="sm"
                className="min-w-40 flex-1 font-mono"
                aria-label={t('de.interop_arg_val')}
                value={arg.value}
                onChange={(e) => {
                  const next = callArgs.slice();
                  next[idx] = { ...arg, value: e.target.value };
                  setCallArgs(next);
                }}
                disabled={controlsDisabled}
              />
              <Button
                type="button"
                size="icon-sm"
                variant="ghost"
                aria-label={t('de.interop_remove_arg')}
                disabled={controlsDisabled}
                onClick={() => setCallArgs(callArgs.filter((_, i) => i !== idx))}
              >
                ×
              </Button>
            </div>
          ))}
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <Button
            type="button"
            data-testid="dotnet-interop-call-btn"
            disabled={controlsDisabled || (!library.trim() && !libId.trim() && !fnPtr.trim())}
            onClick={handleCall}
          >
            <HugeiconsIcon icon={PlayIcon} strokeWidth={2} data-icon="inline-start" />
            {t('de.interop_call_btn')}
          </Button>
          <Button
            type="button"
            variant="outline"
            data-testid="dotnet-interop-last-err-btn"
            disabled={controlsDisabled}
            onClick={() => void runNative({ action: 'get_last_error' })}
          >
            {t('de.interop_last_err_btn')}
          </Button>
        </div>
      </section>

      {/* Unmanaged Memory Operations */}
      <section className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
        <h4 className="text-xs font-semibold text-foreground">{t('de.interop_mem_title')}</h4>
        <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
          <Field>
            <FieldLabel htmlFor="dotnet-interop-mem-size">{t('de.interop_mem_size')}</FieldLabel>
            <Input
              id="dotnet-interop-mem-size"
              className="font-mono"
              value={allocSize}
              onChange={(e) => setAllocSize(e.target.value)}
              disabled={controlsDisabled}
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="dotnet-interop-mem-str">{t('de.interop_mem_string')}</FieldLabel>
            <Input
              id="dotnet-interop-mem-str"
              className="font-mono"
              value={allocStr}
              onChange={(e) => setAllocStr(e.target.value)}
              disabled={controlsDisabled}
            />
          </Field>
          <div className="flex items-end pb-1">
            <Field orientation="horizontal" className="w-auto">
              <Switch
                id="dotnet-interop-wide-str"
                checked={wideStr}
                onCheckedChange={setWideStr}
                disabled={controlsDisabled}
              />
              <FieldLabel htmlFor="dotnet-interop-wide-str" className="cursor-pointer font-normal">
                {t('de.interop_mem_wide')}
              </FieldLabel>
            </Field>
          </div>
        </div>

        <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
          <Field>
            <FieldLabel htmlFor="dotnet-interop-mem-handle">
              {t('de.interop_mem_handle')}
            </FieldLabel>
            <Input
              id="dotnet-interop-mem-handle"
              className="font-mono"
              value={memHandle}
              onChange={(e) => setMemHandle(e.target.value)}
              disabled={controlsDisabled}
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="dotnet-interop-mem-len">{t('de.interop_mem_length')}</FieldLabel>
            <Input
              id="dotnet-interop-mem-len"
              className="font-mono"
              value={readLength}
              onChange={(e) => setReadLength(e.target.value)}
              disabled={controlsDisabled}
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="dotnet-interop-mem-hex">{t('de.interop_mem_hex')}</FieldLabel>
            <Input
              id="dotnet-interop-mem-hex"
              className="font-mono"
              value={writeHex}
              onChange={(e) => setWriteHex(e.target.value)}
              disabled={controlsDisabled}
            />
          </Field>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <Button
            type="button"
            size="xs"
            variant="outline"
            disabled={controlsDisabled}
            onClick={() =>
              void runNative({ action: 'alloc', size: Number.parseInt(allocSize, 10) || 64 })
            }
          >
            {t('de.interop_alloc_btn')}
          </Button>
          <Button
            type="button"
            size="xs"
            variant="outline"
            disabled={controlsDisabled}
            onClick={() =>
              void runNative({ action: 'alloc_string', value: allocStr, wide: wideStr })
            }
          >
            {t('de.interop_alloc_str_btn')}
          </Button>
          <Button
            type="button"
            size="xs"
            variant="outline"
            disabled={controlsDisabled || !memHandle.trim()}
            onClick={() =>
              void runNative({
                action: 'read_memory',
                handle_id: memHandle.trim(),
                length: Number.parseInt(readLength, 10) || 64,
              })
            }
          >
            {t('de.interop_read_mem_btn')}
          </Button>
          <Button
            type="button"
            size="xs"
            variant="outline"
            disabled={controlsDisabled || !memHandle.trim() || !writeHex.trim()}
            onClick={() =>
              void runNative({
                action: 'write_memory',
                handle_id: memHandle.trim(),
                hex: writeHex.trim(),
              })
            }
          >
            {t('de.interop_write_mem_btn')}
          </Button>
          <Button
            type="button"
            size="xs"
            variant="outline"
            disabled={controlsDisabled || !memHandle.trim()}
            onClick={() =>
              void runNative({
                action: wideStr ? 'read_string' : 'read_cstring',
                handle_id: memHandle.trim(),
                wide: wideStr,
              })
            }
          >
            {t('de.interop_read_str_btn')}
          </Button>
          <Button
            type="button"
            size="xs"
            variant="ghost"
            disabled={controlsDisabled || !memHandle.trim()}
            onClick={() => void runNative({ action: 'free', handle_id: memHandle.trim() })}
          >
            {t('de.interop_free_btn')}
          </Button>
        </div>
      </section>

      {outputData && (
        <section
          data-testid="dotnet-interop-output"
          className="flex flex-col gap-2 rounded-xl border border-border bg-card p-4"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-xs font-semibold text-foreground">{t('de.output_title')}</span>
              {outputData.result !== undefined && (
                <Badge variant="secondary" className="font-mono text-3xs">
                  <span className="truncate">
                    {asString(outputData.result) || JSON.stringify(outputData.result)}
                  </span>
                </Badge>
              )}
              {outputData.last_error !== undefined && (
                <Badge variant="outline" className="font-mono text-3xs">
                  <span>{`${t('de.interop_last_err_badge')}: ${asString(outputData.last_error, '-')}`}</span>
                </Badge>
              )}
            </div>
            <Button
              type="button"
              size="xs"
              variant="ghost"
              onClick={async () => {
                if (await copyText(JSON.stringify(outputData, null, 2))) {
                  pushToast(t('common.copied'), 'success', 1500);
                }
              }}
            >
              <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
              {t('de.copy_output')}
            </Button>
          </div>
          <ScrollArea
            variant="compact"
            className="max-h-56 rounded-md border border-border bg-muted/30"
            viewportClassName="p-2"
          >
            <pre className="whitespace-pre-wrap break-all font-mono text-2xs text-foreground">
              {JSON.stringify(outputData, null, 2)}
            </pre>
          </ScrollArea>
        </section>
      )}
    </div>
  );
};
