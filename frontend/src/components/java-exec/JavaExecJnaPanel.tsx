import React, { useCallback, useEffect, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  ArrowDown01Icon,
  ArrowRight01Icon,
  Copy01Icon,
  PlayIcon,
  Wrench01Icon,
} from '@hugeicons/core-free-icons';

import { api, formatErrorHint } from '@/api';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible';
import { Field, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Spinner } from '@/components/ui/spinner';
import { Switch } from '@/components/ui/switch';
import { pushToast } from '@/components/ui/toast';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import type {
  JavaExecEnvelope,
  JavaJNAArgSpec,
  JavaJNACallOnceData,
  JavaJNACallOnceOutParam,
  MemoryLoadMode,
} from '@/types';
import type { JavaExecConfirmState } from './JavaExecConfirmDialog';

interface Props {
  siteId: string;
  offlineCachedMode: boolean;
  onEnvelope: (env: JavaExecEnvelope) => void;
  onError: (msg: string | null) => void;
  onRequestConfirm: (state: JavaExecConfirmState) => void;
  onAfterRun?: () => void;
  onBusyChange?: (busy: boolean) => void;
  initialAction?: 'jna_status';
  onInitialActionHandled?: () => void;
}

interface OneShotArgRow {
  type: string;
  value: string;
  size: string;
  wide: boolean;
}

const ONE_SHOT_QUICK_LIBS = ['c', 'libc', 'kernel32', 'user32', 'ntdll'] as const;

const ONE_SHOT_ARG_TYPES = [
  'int32',
  'int64',
  'string',
  'wide_string',
  'pointer',
  'out_buffer',
  'out_string',
  'uint32',
  'int16',
  'int8',
  'float',
  'double',
  'bool',
  'bytes',
  'null',
] as const;

const LEGACY_ARG_TYPES = [
  'string',
  'wide_string',
  'int32',
  'int64',
  'uint32',
  'int16',
  'int8',
  'float',
  'double',
  'bool',
  'pointer',
  'bytes',
  'null',
];

const RET_TYPES = [
  'int32',
  'void',
  'int64',
  'uint32',
  'uint64',
  'string',
  'wide_string',
  'float',
  'double',
  'bool',
  'pointer',
  'bytes',
];

function displayText(value: unknown, fallback = '-'): string {
  if (typeof value === 'string') return value.length > 0 ? value : fallback;
  if (typeof value === 'number' || typeof value === 'boolean') return String(value);
  if (value !== null && value !== undefined) {
    try {
      return JSON.stringify(value);
    } catch {
      return fallback;
    }
  }
  return fallback;
}

function isOutParamType(type: string): boolean {
  return type === 'out_buffer' || type === 'out_string';
}

export const JavaExecJnaPanel: React.FC<Props> = ({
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
  const [busy, setBusy] = useState(false);

  // Default One-Shot Call (call_once) state
  const [onceLibrary, setOnceLibrary] = useState('c');
  const [onceSymbol, setOnceSymbol] = useState('getpid');
  const [onceRetType, setOnceRetType] = useState('int32');
  const [onceCaptureLastErr, setOnceCaptureLastErr] = useState(true);
  const [onceAutoInstall, setOnceAutoInstall] = useState(true);
  const [onceStagingPath, setOnceStagingPath] = useState('');
  const [onceArgs, setOnceArgs] = useState<OneShotArgRow[]>([]);
  const [onceResult, setOnceResult] = useState<JavaJNACallOnceData | null>(null);

  // Advanced Stateful Handle Session Mode (collapsed by default)
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const [stagingPath, setStagingPath] = useState('');
  const [memoryLoadMode, setMemoryLoadMode] = useState<MemoryLoadMode>('auto');
  const [statusData, setStatusData] = useState<Record<string, unknown> | null>(null);
  const [library, setLibrary] = useState('c');
  const [libId, setLibId] = useState('');
  const [symbol, setSymbol] = useState('strlen');
  const [fnId, setFnId] = useState('');
  const [retType, setRetType] = useState('int32');
  const [captureLastErr, setCaptureLastErr] = useState(true);
  const [nativeArgs, setNativeArgs] = useState<Array<{ type: string; value: string }>>([
    { type: 'string', value: 'hello' },
  ]);
  const [output, setOutput] = useState<Record<string, unknown> | null>(null);

  const [allocSize, setAllocSize] = useState('64');
  const [allocStr, setAllocStr] = useState('noone-mem');
  const [wide, setWide] = useState(false);
  const [memHandle, setMemHandle] = useState('');
  const [writeVal, setWriteVal] = useState('');

  const mountedRef = useRef(true);
  const siteGenRef = useRef(0);
  const reqSeqRef = useRef(0);
  const activeOpsRef = useRef(0);
  const onBusyChangeRef = useRef(onBusyChange);
  onBusyChangeRef.current = onBusyChange;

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
    if (activeOpsRef.current === 1) {
      if (mountedRef.current) setBusy(true);
      onBusyChangeRef.current?.(true);
    }
    return {
      isCurrent: () =>
        mountedRef.current && siteGenRef.current === gen && reqSeqRef.current === seq,
      end: () => {
        activeOpsRef.current = Math.max(0, activeOpsRef.current - 1);
        if (activeOpsRef.current === 0 && mountedRef.current) {
          setBusy(false);
          onBusyChangeRef.current?.(false);
        }
      },
    };
  }, []);

  const controlsDisabled = offlineCachedMode || busy;

  const handleCopy = async (text: string) => {
    if (!text) return;
    const ok = await copyText(text);
    if (ok) pushToast(t('common.copied'), 'success', 1600);
  };

  const runRuntime = useCallback(
    async (action: 'status' | 'install' | 'uninstall' | 'bridge_status', force = false) => {
      if (offlineCachedMode) return;
      const op = beginOp();
      onError(null);
      try {
        const env = await api.javaExecJNARuntime(siteId, {
          action,
          staging_path: stagingPath.trim() || undefined,
          memory_load_mode: action === 'install' ? memoryLoadMode : undefined,
          force,
        });
        if (!op.isCurrent()) return;
        onEnvelope(env);
        setStatusData(env.data || null);
        if (env.status === 'ok') {
          onAfterRun?.();
        } else {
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
    [
      beginOp,
      locale,
      memoryLoadMode,
      offlineCachedMode,
      onAfterRun,
      onEnvelope,
      onError,
      siteId,
      stagingPath,
    ]
  );

  useEffect(() => {
    if (initialAction !== 'jna_status') return;
    onInitialActionHandled?.();
    setAdvancedOpen(true);
    if (!offlineCachedMode) {
      void runRuntime('status');
    }
  }, [initialAction, offlineCachedMode, onInitialActionHandled, runRuntime]);

  const handleUninstall = (force: boolean) => {
    if (controlsDisabled) return;
    if (force) {
      onRequestConfirm({
        title: t('je.confirm_jna_uninstall_title'),
        description: t('je.confirm_jna_uninstall_desc'),
        destructive: true,
        onConfirm: () => runRuntime('uninstall', true),
      });
      return;
    }
    void runRuntime('uninstall', false);
  };

  const handleCallOnce = async () => {
    if (controlsDisabled || !onceLibrary.trim() || !onceSymbol.trim()) return;
    const op = beginOp();
    onError(null);
    try {
      const argsPayload: JavaJNAArgSpec[] = onceArgs.map((row) => {
        if (row.type === 'out_buffer') {
          const parsedSize = Number.parseInt(row.size, 10);
          return {
            type: 'out_buffer',
            size: Number.isFinite(parsedSize) && parsedSize > 0 ? parsedSize : 256,
          };
        }
        if (row.type === 'out_string') {
          const parsedSize = Number.parseInt(row.size, 10);
          return {
            type: 'out_string',
            size: Number.isFinite(parsedSize) && parsedSize > 0 ? parsedSize : 256,
            wide: row.wide || undefined,
          };
        }
        if (row.type === 'null') {
          return { type: 'null' };
        }
        return {
          type: row.type,
          value: row.value,
        };
      });

      const env = await api.invokeJavaNative(siteId, {
        action: 'call_once',
        library: onceLibrary.trim(),
        symbol: onceSymbol.trim(),
        return_type: onceRetType,
        capture_last_error: onceCaptureLastErr,
        auto_install: onceAutoInstall,
        staging_path: onceStagingPath.trim() || undefined,
        args: argsPayload,
      });
      if (!op.isCurrent()) return;
      onEnvelope(env);
      setOnceResult(env.data ?? null);
      if (env.status === 'ok') {
        onAfterRun?.();
      } else {
        onError(`${env.error_code}: ${env.error_message}`);
      }
    } catch (err) {
      if (op.isCurrent()) {
        onError(formatErrorHint(err, locale));
      }
    } finally {
      op.end();
    }
  };

  const runNative = async (body: Parameters<typeof api.javaExecJNANative>[1]) => {
    if (offlineCachedMode) return;
    const op = beginOp();
    onError(null);
    try {
      const env = await api.javaExecJNANative(siteId, body);
      if (!op.isCurrent()) return;
      onEnvelope(env);
      setOutput(env.data || null);
      if (env.status === 'ok') {
        const nextLibId = displayText(env.data?.lib_id, '');
        if (nextLibId) setLibId(nextLibId);
        const nextFnId = displayText(env.data?.fn_id, '');
        if (nextFnId) setFnId(nextFnId);
        const nextHandleId = displayText(env.data?.handle_id, '');
        if (nextHandleId) setMemHandle(nextHandleId);
        onAfterRun?.();
      } else {
        onError(`${env.error_code}: ${env.error_message}`);
      }
    } catch (err) {
      if (op.isCurrent()) {
        onError(formatErrorHint(err, locale));
      }
    } finally {
      op.end();
    }
  };

  const handleInvoke = () => {
    if (controlsDisabled || !fnId.trim()) return;
    void runNative({
      action: 'invoke',
      fn_id: fnId.trim(),
      return_type: retType,
      args: nativeArgs,
      capture_last_error: captureLastErr,
    });
  };

  const outParams: JavaJNACallOnceOutParam[] = Array.isArray(onceResult?.out_params)
    ? onceResult.out_params
    : [];

  return (
    <div className="flex flex-col gap-3" data-testid="java-exec-jna-panel">
      {/* Default One-Shot Call (call_once) Section */}
      <section
        className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4"
        data-testid="jna-call-once-section"
      >
        <div className="flex flex-col gap-1">
          <h3 className="text-sm font-semibold text-foreground">{t('je.jna_call_once_title')}</h3>
          <p className="text-xs text-muted-foreground">{t('je.jna_call_once_desc')}</p>
        </div>

        <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
          <Field>
            <FieldLabel htmlFor="jna-once-library">{t('je.jna_library_label')}</FieldLabel>
            <Input
              id="jna-once-library"
              size="sm"
              className="font-mono"
              data-testid="jna-call-once-library"
              value={onceLibrary}
              onChange={(e) => setOnceLibrary(e.target.value)}
              placeholder={t('je.jna_call_once_lib_ph')}
              disabled={controlsDisabled}
            />
            <div className="flex flex-wrap items-center gap-1 pt-1">
              <span className="text-3xs text-muted-foreground">
                {t('je.jna_call_once_quick_libs')}:
              </span>
              {ONE_SHOT_QUICK_LIBS.map((preset) => (
                <button
                  key={preset}
                  type="button"
                  disabled={controlsDisabled}
                  data-testid={`jna-quick-lib-${preset}`}
                  onClick={() => setOnceLibrary(preset)}
                  className="rounded-sm border border-border bg-background px-1 font-mono text-3xs text-muted-foreground transition-colors hover:bg-muted hover:text-foreground disabled:opacity-50"
                >
                  {preset}
                </button>
              ))}
            </div>
          </Field>

          <Field>
            <FieldLabel htmlFor="jna-once-symbol">{t('je.jna_symbol_label')}</FieldLabel>
            <Input
              id="jna-once-symbol"
              size="sm"
              className="font-mono"
              data-testid="jna-call-once-symbol"
              value={onceSymbol}
              onChange={(e) => setOnceSymbol(e.target.value)}
              placeholder={t('je.jna_call_once_sym_ph')}
              disabled={controlsDisabled}
            />
          </Field>

          <Field>
            <FieldLabel htmlFor="jna-once-return-type">{t('je.jna_return_type')}</FieldLabel>
            <NativeSelect
              id="jna-once-return-type"
              size="sm"
              className="w-full font-mono"
              data-testid="jna-call-once-return-type"
              disabled={controlsDisabled}
              value={onceRetType}
              onChange={(e) => setOnceRetType(e.target.value)}
            >
              {RET_TYPES.map((rt) => (
                <NativeSelectOption key={rt} value={rt}>
                  {rt}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          </Field>
        </div>

        <div className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-border/70 bg-muted/20 px-3 py-2">
          <div className="flex flex-wrap items-center gap-4">
            <label className="flex items-center gap-2 text-xs text-foreground">
              <Switch
                checked={onceCaptureLastErr}
                onCheckedChange={setOnceCaptureLastErr}
                disabled={controlsDisabled}
                data-testid="jna-call-once-last-error-switch"
              />
              <span>{t('je.jna_last_error')}</span>
            </label>
            <label className="flex items-center gap-2 text-xs text-foreground">
              <Switch
                checked={onceAutoInstall}
                onCheckedChange={setOnceAutoInstall}
                disabled={controlsDisabled}
                data-testid="jna-call-once-auto-install-switch"
              />
              <span>{t('je.jna_call_once_auto_install')}</span>
            </label>
          </div>
          <div className="flex items-center gap-2">
            <Input
              size="sm"
              className="w-44 font-mono"
              aria-label={t('je.jna_staging_label')}
              value={onceStagingPath}
              onChange={(e) => setOnceStagingPath(e.target.value)}
              placeholder="/tmp"
              disabled={controlsDisabled}
            />
          </div>
        </div>

        {/* Dynamic One-Shot Argument Rows */}
        <div className="flex flex-col gap-2">
          <div className="flex items-center justify-between gap-2">
            <span className="text-xs font-medium text-foreground">{t('je.jna_native_args')}</span>
            <Button
              type="button"
              size="sm"
              variant="outline"
              data-testid="jna-call-once-add-arg-btn"
              disabled={controlsDisabled}
              onClick={() =>
                setOnceArgs([...onceArgs, { type: 'string', value: '', size: '256', wide: false }])
              }
            >
              {t('je.jna_add_arg')}
            </Button>
          </div>

          {onceArgs.map((arg, idx) => {
            const isOut = isOutParamType(arg.type);
            const isNull = arg.type === 'null';
            return (
              <div
                key={idx}
                data-testid={`jna-call-once-arg-row-${idx}`}
                className="flex flex-wrap items-center gap-2"
              >
                <NativeSelect
                  size="sm"
                  className="w-56 shrink-0 font-mono"
                  aria-label={t('je.jna_arg_type')}
                  data-testid={`jna-call-once-arg-type-${idx}`}
                  disabled={controlsDisabled}
                  value={arg.type}
                  onChange={(e) => {
                    const nextType = e.target.value;
                    const next = onceArgs.slice();
                    next[idx] = {
                      ...arg,
                      type: nextType,
                      size: isOutParamType(nextType) ? arg.size || '256' : arg.size,
                    };
                    setOnceArgs(next);
                  }}
                >
                  {ONE_SHOT_ARG_TYPES.map((at) => (
                    <NativeSelectOption key={at} value={at}>
                      {at === 'out_buffer'
                        ? t('je.jna_call_once_arg_out_buffer')
                        : at === 'out_string'
                          ? t('je.jna_call_once_arg_out_string')
                          : at === 'wide_string'
                            ? t('je.jna_call_once_arg_wstring')
                            : at}
                    </NativeSelectOption>
                  ))}
                </NativeSelect>

                {isOut ? (
                  <>
                    <Input
                      size="sm"
                      type="number"
                      min={1}
                      max={1048576}
                      className="w-36 font-mono"
                      aria-label={t('je.jna_call_once_arg_size')}
                      placeholder={t('je.jna_call_once_arg_size')}
                      data-testid={`jna-call-once-arg-size-${idx}`}
                      disabled={controlsDisabled}
                      value={arg.size}
                      onChange={(e) => {
                        const next = onceArgs.slice();
                        next[idx] = { ...arg, size: e.target.value };
                        setOnceArgs(next);
                      }}
                    />
                    {arg.type === 'out_string' && (
                      <label className="flex items-center gap-2 text-xs text-muted-foreground">
                        <Checkbox
                          checked={arg.wide}
                          disabled={controlsDisabled}
                          onCheckedChange={(checked) => {
                            const next = onceArgs.slice();
                            next[idx] = { ...arg, wide: checked };
                            setOnceArgs(next);
                          }}
                        />
                        <span>{t('je.jna_call_once_arg_wide')}</span>
                      </label>
                    )}
                  </>
                ) : (
                  <Input
                    size="sm"
                    className="min-w-40 flex-1 font-mono"
                    aria-label={t('je.jna_call_once_arg_value')}
                    placeholder={isNull ? 'NULL' : t('je.jna_call_once_arg_value')}
                    data-testid={`jna-call-once-arg-val-${idx}`}
                    disabled={controlsDisabled || isNull}
                    value={isNull ? '' : arg.value}
                    onChange={(e) => {
                      const next = onceArgs.slice();
                      next[idx] = { ...arg, value: e.target.value };
                      setOnceArgs(next);
                    }}
                  />
                )}

                <Button
                  type="button"
                  size="sm"
                  variant="ghost"
                  data-testid={`jna-call-once-remove-arg-${idx}`}
                  aria-label={t('je.jna_remove_arg', { index: String(idx + 1) })}
                  disabled={controlsDisabled}
                  onClick={() => setOnceArgs(onceArgs.filter((_, i) => i !== idx))}
                >
                  ×
                </Button>
              </div>
            );
          })}
        </div>

        <div className="flex items-center justify-end gap-2">
          <Button
            type="button"
            size="sm"
            data-testid="jna-call-once-btn"
            disabled={controlsDisabled || !onceLibrary.trim() || !onceSymbol.trim()}
            onClick={() => void handleCallOnce()}
          >
            {busy ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <HugeiconsIcon icon={PlayIcon} strokeWidth={2} data-icon="inline-start" />
            )}
            <span>{busy ? t('je.jna_call_once_running') : t('je.jna_call_once_btn')}</span>
          </Button>
        </div>

        {/* Structured One-Shot Result Card */}
        {onceResult && (
          <div
            data-testid="jna-call-once-result"
            className="flex flex-col gap-3 rounded-lg border border-border bg-muted/20 p-4 text-xs"
          >
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-2">
                <span className="font-semibold text-foreground">
                  {t('je.jna_call_once_result_title')}
                </span>
                <Badge variant="outline" className="font-mono text-3xs">
                  <span className="truncate">
                    {displayText(onceResult.library, onceLibrary)}!
                    {displayText(onceResult.symbol, onceSymbol)}
                  </span>
                </Badge>
                {onceResult.return_type && (
                  <Badge variant="secondary" className="font-mono text-3xs">
                    <span>{onceResult.return_type}</span>
                  </Badge>
                )}
                {onceResult.auto_installed && (
                  <Badge variant="info" className="text-3xs">
                    <span>{t('je.jna_call_once_auto_installed')}</span>
                  </Badge>
                )}
                {onceResult.last_error !== undefined && onceResult.last_error !== null && (
                  <Badge variant="outline" className="font-mono text-3xs">
                    <span>
                      {t('je.jna_call_once_last_error')}: {String(onceResult.last_error)}
                    </span>
                  </Badge>
                )}
              </div>
              <Button
                type="button"
                size="xs"
                variant="ghost"
                onClick={() => void handleCopy(displayText(onceResult.return_value, ''))}
              >
                <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
                <span>{t('je.copy_output')}</span>
              </Button>
            </div>

            <div className="flex flex-col gap-1">
              <span className="text-2xs font-medium text-muted-foreground">
                {t('je.jna_call_once_return_val')}
              </span>
              <pre
                data-testid="jna-call-once-return-value"
                className="whitespace-pre-wrap break-all rounded-md border border-border/60 bg-background p-2 font-mono text-xs text-foreground"
              >
                {displayText(onceResult.return_value, t('je.jna_call_once_void'))}
              </pre>
            </div>

            {outParams.length > 0 && (
              <div className="flex flex-col gap-2" data-testid="jna-call-once-out-params">
                <span className="text-2xs font-semibold text-foreground">
                  {t('je.jna_call_once_out_params', { count: String(outParams.length) })}
                </span>
                {outParams.map((op) => (
                  <div
                    key={`${op.index}-${op.type}`}
                    data-testid={`jna-call-once-out-param-${op.index}`}
                    className="flex flex-col gap-2 rounded-md border border-border/70 bg-background p-3"
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <span className="font-mono text-2xs font-semibold text-foreground">
                        {t('je.jna_call_once_out_param_header', {
                          index: String(op.index),
                          type: op.type,
                          size: String(op.size),
                        })}
                      </span>
                    </div>

                    {op.value !== undefined && (
                      <div className="flex flex-col gap-1">
                        <div className="flex items-center justify-between gap-2">
                          <span className="text-3xs text-muted-foreground">
                            {t('je.jna_call_once_string_val')}
                          </span>
                          <Button
                            type="button"
                            size="icon-xs"
                            variant="ghost"
                            aria-label={t('common.copy')}
                            onClick={() => void handleCopy(op.value || '')}
                          >
                            <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
                          </Button>
                        </div>
                        <pre className="whitespace-pre-wrap break-all rounded-sm bg-muted/40 p-2 font-mono text-2xs text-foreground">
                          {op.value}
                        </pre>
                      </div>
                    )}

                    {op.utf8_preview !== undefined && (
                      <div className="flex flex-col gap-1">
                        <div className="flex items-center justify-between gap-2">
                          <span className="text-3xs text-muted-foreground">
                            {t('je.jna_call_once_utf8_preview')}
                          </span>
                          <Button
                            type="button"
                            size="icon-xs"
                            variant="ghost"
                            aria-label={t('common.copy')}
                            onClick={() => void handleCopy(op.utf8_preview || '')}
                          >
                            <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
                          </Button>
                        </div>
                        <pre className="whitespace-pre-wrap break-all rounded-sm bg-muted/40 p-2 font-mono text-2xs text-foreground">
                          {op.utf8_preview}
                        </pre>
                      </div>
                    )}

                    {op.hex !== undefined && (
                      <div className="flex flex-col gap-1">
                        <div className="flex items-center justify-between gap-2">
                          <span className="text-3xs text-muted-foreground">
                            {t('je.jna_call_once_hex')}
                          </span>
                          <Button
                            type="button"
                            size="icon-xs"
                            variant="ghost"
                            aria-label={t('common.copy')}
                            onClick={() => void handleCopy(op.hex || '')}
                          >
                            <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
                          </Button>
                        </div>
                        <pre className="whitespace-pre-wrap break-all rounded-sm bg-muted/40 p-2 font-mono text-3xs text-foreground">
                          {op.hex}
                        </pre>
                      </div>
                    )}

                    {op.bytes_base64 !== undefined && (
                      <div className="flex flex-col gap-1">
                        <div className="flex items-center justify-between gap-2">
                          <span className="text-3xs text-muted-foreground">
                            {t('je.jna_call_once_base64')}
                          </span>
                          <Button
                            type="button"
                            size="icon-xs"
                            variant="ghost"
                            aria-label={t('common.copy')}
                            onClick={() => void handleCopy(op.bytes_base64 || '')}
                          >
                            <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
                          </Button>
                        </div>
                        <pre className="whitespace-pre-wrap break-all rounded-sm bg-muted/40 p-2 font-mono text-3xs text-foreground">
                          {op.bytes_base64}
                        </pre>
                      </div>
                    )}
                  </div>
                ))}
              </div>
            )}

            <details className="text-2xs text-muted-foreground">
              <summary className="cursor-pointer select-none font-medium text-foreground">
                {t('je.jna_call_once_raw_json')}
              </summary>
              <ScrollArea
                variant="compact"
                className="mt-2 max-h-48 rounded-md border border-border bg-background"
                viewportClassName="p-2"
              >
                <pre className="whitespace-pre-wrap break-all font-mono text-3xs text-foreground">
                  {JSON.stringify(onceResult, null, 2)}
                </pre>
              </ScrollArea>
            </details>
          </div>
        )}
      </section>

      {/* Collapsible Advanced Stateful Handle Session Mode */}
      <Collapsible open={advancedOpen} onOpenChange={setAdvancedOpen}>
        <div className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
          <CollapsibleTrigger
            data-testid="jna-advanced-session-toggle"
            className="flex w-full items-center justify-between gap-2 text-left"
          >
            <div className="flex min-w-0 items-center gap-2">
              <HugeiconsIcon
                icon={advancedOpen ? ArrowDown01Icon : ArrowRight01Icon}
                strokeWidth={2}
                className="size-4 shrink-0 text-muted-foreground"
              />
              <HugeiconsIcon
                icon={Wrench01Icon}
                strokeWidth={2}
                className="size-4 shrink-0 text-muted-foreground"
              />
              <div className="flex min-w-0 flex-col">
                <span className="text-xs font-semibold text-foreground">
                  {t('je.jna_advanced_session_title')}
                </span>
                <span className="text-2xs text-muted-foreground">
                  {t('je.jna_advanced_session_desc')}
                </span>
              </div>
            </div>
            <Badge variant="outline" className="font-mono text-3xs">
              <span>{displayText(statusData?.status)}</span>
            </Badge>
          </CollapsibleTrigger>

          <CollapsibleContent className="flex flex-col gap-4 border-t border-border/60 pt-3">
            {/* JNA Runtime Management */}
            <div className="flex flex-col gap-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <h4 className="text-xs font-semibold text-foreground">
                  {t('je.jna_runtime_title')}
                </h4>
                <div className="flex items-center gap-2">
                  <Badge variant={statusData?.installed === '1' ? 'default' : 'outline'}>
                    <span className="truncate">{displayText(statusData?.status)}</span>
                  </Badge>
                  <Badge variant="outline">
                    <span className="truncate">
                      {t('je.jna_active_leases', {
                        count: displayText(statusData?.active_leases ?? 0),
                      })}
                    </span>
                  </Badge>
                  <Badge variant="outline">
                    <span className="truncate">
                      {t('je.jna_active_leases', {
                        count: displayText(statusData?.active_leases ?? 0),
                      })}
                    </span>
                  </Badge>
                  {typeof statusData?.load_method === 'string' && statusData.load_method && (
                    <Badge variant="secondary" className="font-mono text-3xs">
                      <span>{statusData.load_method}</span>
                    </Badge>
                  )}
                </div>
              </div>
              <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
                <Field>
                  <FieldLabel>{t('je.jna_staging_label')}</FieldLabel>
                  <Input
                    value={stagingPath}
                    onChange={(e) => setStagingPath(e.target.value)}
                    placeholder="/tmp"
                    disabled={controlsDisabled}
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="jna-memory-load-mode">
                    {t('je.native_memory_load_mode')}
                  </FieldLabel>
                  <NativeSelect
                    id="jna-memory-load-mode"
                    size="sm"
                    className="w-full font-mono"
                    data-testid="jna-memory-load-mode"
                    disabled={controlsDisabled}
                    value={memoryLoadMode}
                    onChange={(e) => setMemoryLoadMode(e.target.value as MemoryLoadMode)}
                  >
                    <NativeSelectOption value="auto">{t('je.memory_load_auto')}</NativeSelectOption>
                    <NativeSelectOption value="memfd">
                      {t('je.memory_load_memfd')}
                    </NativeSelectOption>
                    <NativeSelectOption value="disk">{t('je.memory_load_disk')}</NativeSelectOption>
                  </NativeSelect>
                </Field>
              </div>
              <div className="flex flex-wrap items-center gap-2">
                <Button
                  type="button"
                  data-testid="jna-install-btn"
                  disabled={controlsDisabled}
                  onClick={() => void runRuntime('install')}
                >
                  {t('je.jna_install_btn')}
                </Button>
                <Button
                  type="button"
                  variant="outline"
                  data-testid="jna-status-btn"
                  disabled={controlsDisabled}
                  onClick={() => void runRuntime('status')}
                >
                  {t('je.jna_status_btn')}
                </Button>
                <Button
                  type="button"
                  variant="outline"
                  disabled={controlsDisabled}
                  onClick={() => void runRuntime('bridge_status')}
                >
                  {t('je.jna_bridge_btn')}
                </Button>
                <Button
                  type="button"
                  variant="outline"
                  data-testid="jna-uninstall-btn"
                  disabled={controlsDisabled}
                  onClick={() => handleUninstall(false)}
                >
                  {t('je.jna_uninstall_btn')}
                </Button>
                <Button
                  type="button"
                  variant="destructive-ghost"
                  disabled={controlsDisabled}
                  onClick={() => handleUninstall(true)}
                >
                  {t('je.jna_force_uninstall_btn')}
                </Button>
              </div>
              {statusData && (
                <ScrollArea
                  variant="compact"
                  className="max-h-32 rounded-md border border-border bg-muted/30"
                  viewportClassName="p-2"
                >
                  <pre className="whitespace-pre-wrap break-all font-mono text-3xs">
                    {JSON.stringify(statusData, null, 2)}
                  </pre>
                </ScrollArea>
              )}
            </div>

            {/* Stateful Library & Function Handles */}
            <div className="flex flex-col gap-3 border-t border-border/60 pt-3">
              <h4 className="text-xs font-semibold text-foreground">{t('je.jna_lib_title')}</h4>
              <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
                <Field>
                  <FieldLabel>{t('je.jna_library_label')}</FieldLabel>
                  <div className="flex items-center gap-2">
                    <Input
                      data-testid="jna-library-input"
                      value={library}
                      onChange={(e) => setLibrary(e.target.value)}
                      disabled={controlsDisabled}
                    />
                    <Button
                      type="button"
                      variant="outline"
                      data-testid="jna-load-lib-btn"
                      disabled={controlsDisabled}
                      onClick={() =>
                        void runNative({ action: 'load_library', library: library.trim() })
                      }
                    >
                      {t('je.jna_load_lib_btn')}
                    </Button>
                  </div>
                </Field>
                <Field>
                  <FieldLabel>{t('je.jna_symbol_label')}</FieldLabel>
                  <div className="flex items-center gap-2">
                    <Input
                      data-testid="jna-symbol-input"
                      value={symbol}
                      onChange={(e) => setSymbol(e.target.value)}
                      disabled={controlsDisabled}
                    />
                    <Button
                      type="button"
                      variant="outline"
                      data-testid="jna-get-fn-btn"
                      disabled={controlsDisabled || !libId}
                      onClick={() =>
                        void runNative({
                          action: 'get_function',
                          lib_id: libId,
                          symbol: symbol.trim(),
                        })
                      }
                    >
                      {t('je.jna_get_fn_btn')}
                    </Button>
                  </div>
                </Field>
              </div>

              <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
                <Field>
                  <FieldLabel htmlFor="jna-lib-id">lib_id</FieldLabel>
                  <Input
                    id="jna-lib-id"
                    value={libId}
                    onChange={(e) => setLibId(e.target.value)}
                    className="font-mono text-xs"
                    disabled={controlsDisabled}
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="jna-fn-id">fn_id</FieldLabel>
                  <Input
                    id="jna-fn-id"
                    value={fnId}
                    onChange={(e) => setFnId(e.target.value)}
                    className="font-mono text-xs"
                    disabled={controlsDisabled}
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="jna-return-type">{t('je.jna_return_type')}</FieldLabel>
                  <NativeSelect
                    id="jna-return-type"
                    size="sm"
                    className="w-full"
                    aria-label={t('je.jna_return_type')}
                    data-testid="jna-return-type-select"
                    disabled={controlsDisabled}
                    value={retType}
                    onChange={(e) => setRetType(e.target.value)}
                  >
                    {RET_TYPES.map((rt) => (
                      <NativeSelectOption key={rt} value={rt}>
                        {rt}
                      </NativeSelectOption>
                    ))}
                  </NativeSelect>
                </Field>
              </div>

              <div className="flex flex-col gap-2">
                <div className="flex items-center justify-between">
                  <span className="text-xs font-medium text-muted-foreground">
                    {t('je.jna_native_args')}
                  </span>
                  <div className="flex items-center gap-2">
                    <Switch
                      checked={captureLastErr}
                      onCheckedChange={setCaptureLastErr}
                      disabled={controlsDisabled}
                    />
                    <span className="text-xs">{t('je.jna_last_error')}</span>
                    <Button
                      type="button"
                      size="sm"
                      variant="outline"
                      data-testid="jna-add-arg-btn"
                      disabled={controlsDisabled}
                      onClick={() => setNativeArgs([...nativeArgs, { type: 'string', value: '' }])}
                    >
                      {t('je.jna_add_arg')}
                    </Button>
                  </div>
                </div>
                {nativeArgs.map((arg, idx) => (
                  <div key={idx} className="flex items-center gap-2">
                    <NativeSelect
                      size="sm"
                      className="w-36 shrink-0"
                      aria-label={t('je.jna_arg_type')}
                      data-testid={`jna-arg-type-${idx}`}
                      disabled={controlsDisabled}
                      value={arg.type}
                      onChange={(e) => {
                        const next = nativeArgs.slice();
                        next[idx] = { ...arg, type: e.target.value };
                        setNativeArgs(next);
                      }}
                    >
                      {LEGACY_ARG_TYPES.map((at) => (
                        <NativeSelectOption key={at} value={at}>
                          {at}
                        </NativeSelectOption>
                      ))}
                    </NativeSelect>
                    <Input
                      aria-label={t('je.jna_native_args')}
                      disabled={controlsDisabled}
                      value={arg.value}
                      onChange={(e) => {
                        const next = nativeArgs.slice();
                        next[idx] = { ...arg, value: e.target.value };
                        setNativeArgs(next);
                      }}
                    />
                    <Button
                      type="button"
                      size="sm"
                      variant="ghost"
                      data-testid={`jna-remove-arg-${idx}`}
                      aria-label={t('je.jna_remove_arg', { index: String(idx + 1) })}
                      disabled={controlsDisabled}
                      onClick={() => setNativeArgs(nativeArgs.filter((_, i) => i !== idx))}
                    >
                      ×
                    </Button>
                  </div>
                ))}
              </div>

              <div className="flex flex-wrap items-center gap-2">
                <Button
                  type="button"
                  data-testid="jna-invoke-btn"
                  disabled={controlsDisabled || !fnId}
                  onClick={handleInvoke}
                >
                  {t('je.jna_invoke_btn')}
                </Button>
                <Button
                  type="button"
                  variant="outline"
                  disabled={controlsDisabled || !libId}
                  onClick={() => void runNative({ action: 'release_library', lib_id: libId })}
                >
                  {t('je.jna_release_lib_btn')}
                </Button>
                <Button
                  type="button"
                  variant="outline"
                  disabled={controlsDisabled}
                  onClick={() => void runNative({ action: 'list_handles' })}
                >
                  {t('je.jna_list_handles_btn')}
                </Button>
              </div>
            </div>

            {/* Native Heap Memory Handles */}
            <div className="flex flex-col gap-3 border-t border-border/60 pt-3">
              <h4 className="text-xs font-semibold text-foreground">{t('je.jna_mem_title')}</h4>
              <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
                <Field>
                  <FieldLabel>{t('je.jna_alloc_size')}</FieldLabel>
                  <Input
                    value={allocSize}
                    onChange={(e) => setAllocSize(e.target.value)}
                    disabled={controlsDisabled}
                  />
                </Field>
                <Field>
                  <FieldLabel>{t('je.jna_alloc_str')}</FieldLabel>
                  <Input
                    value={allocStr}
                    onChange={(e) => setAllocStr(e.target.value)}
                    disabled={controlsDisabled}
                  />
                </Field>
                <div className="flex items-end gap-2">
                  <Button
                    type="button"
                    variant="outline"
                    disabled={controlsDisabled}
                    onClick={() =>
                      void runNative({ action: 'alloc', size: Number(allocSize) || 64 })
                    }
                  >
                    {t('je.jna_alloc_btn')}
                  </Button>
                  <Button
                    type="button"
                    variant="outline"
                    disabled={controlsDisabled}
                    onClick={() =>
                      void runNative({ action: 'alloc_string', value: allocStr, wide })
                    }
                  >
                    {t('je.jna_alloc_str_btn')}
                  </Button>
                </div>
              </div>
              <div className="flex items-center gap-2 text-xs">
                <Switch checked={wide} onCheckedChange={setWide} disabled={controlsDisabled} />
                <span>{t('je.jna_wide_label')}</span>
              </div>
              <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
                <Field>
                  <FieldLabel>{t('je.jna_mem_handle')}</FieldLabel>
                  <Input
                    value={memHandle}
                    onChange={(e) => setMemHandle(e.target.value)}
                    className="font-mono text-xs"
                    disabled={controlsDisabled}
                  />
                </Field>
                <Field>
                  <FieldLabel>{t('je.jna_write_val_label')}</FieldLabel>
                  <Input
                    value={writeVal}
                    onChange={(e) => setWriteVal(e.target.value)}
                    disabled={controlsDisabled}
                  />
                </Field>
              </div>
              <div className="flex flex-wrap items-center gap-2">
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  disabled={controlsDisabled || !memHandle}
                  onClick={() =>
                    void runNative({ action: 'read_string', handle_id: memHandle, wide })
                  }
                >
                  {t('je.jna_read_str_btn')}
                </Button>
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  disabled={controlsDisabled || !memHandle}
                  onClick={() =>
                    void runNative({ action: 'read_memory', handle_id: memHandle, length: 64 })
                  }
                >
                  {t('je.jna_read_mem_btn')}
                </Button>
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  disabled={controlsDisabled || !memHandle}
                  onClick={() =>
                    void runNative({
                      action: 'write_string',
                      handle_id: memHandle,
                      value: writeVal,
                      wide,
                    })
                  }
                >
                  {t('je.jna_write_str_btn')}
                </Button>
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  disabled={controlsDisabled || !memHandle}
                  onClick={() =>
                    void runNative({ action: 'write_memory', handle_id: memHandle, hex: writeVal })
                  }
                >
                  {t('je.jna_write_mem_btn')}
                </Button>
                <Button
                  type="button"
                  size="sm"
                  variant="destructive"
                  disabled={controlsDisabled || !memHandle}
                  onClick={() => void runNative({ action: 'free', handle_id: memHandle })}
                >
                  {t('je.jna_free_btn')}
                </Button>
              </div>
            </div>

            {output && (
              <ScrollArea
                variant="compact"
                className="max-h-48 rounded-md border border-border bg-muted/30"
                viewportClassName="p-3"
              >
                <pre
                  data-testid="jna-output"
                  className="whitespace-pre-wrap break-all font-mono text-2xs"
                >
                  {JSON.stringify(output, null, 2)}
                </pre>
              </ScrollArea>
            )}
          </CollapsibleContent>
        </div>
      </Collapsible>
    </div>
  );
};
