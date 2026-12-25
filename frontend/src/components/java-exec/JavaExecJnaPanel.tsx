import React, { useState } from 'react';
import { api, formatErrorHint } from '@/api';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Field, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Switch } from '@/components/ui/switch';
import { useI18n } from '@/lib/i18n';
import type { JavaExecEnvelope, JavaJNAArgSpec } from '@/types';
import type { JavaExecConfirmState } from './JavaExecConfirmDialog';

interface Props {
  siteId: string;
  offlineCachedMode: boolean;
  onEnvelope: (env: JavaExecEnvelope) => void;
  onError: (msg: string | null) => void;
  onRequestConfirm: (state: JavaExecConfirmState) => void;
  onAfterRun?: () => void;
  compactMode?: boolean;
}

const ARG_TYPES = [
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
  return fallback;
}

export const JavaExecJnaPanel: React.FC<Props> = ({
  siteId,
  offlineCachedMode,
  onEnvelope,
  onError,
  onRequestConfirm,
  onAfterRun,
  compactMode = false,
}) => {
  const { t, locale } = useI18n();
  const [busy, setBusy] = useState(false);
  const [stagingPath, setStagingPath] = useState('');
  const [statusData, setStatusData] = useState<Record<string, unknown> | null>(null);
  const [library, setLibrary] = useState('c');
  const [libId, setLibId] = useState('');
  const [symbol, setSymbol] = useState('strlen');
  const [fnId, setFnId] = useState('');
  const [retType, setRetType] = useState('int32');
  const [captureLastErr, setCaptureLastErr] = useState(true);
  const [nativeArgs, setNativeArgs] = useState<JavaJNAArgSpec[]>([
    { type: 'string', value: 'hello' },
  ]);
  const [output, setOutput] = useState<Record<string, unknown> | null>(null);

  const [allocSize, setAllocSize] = useState('64');
  const [allocStr, setAllocStr] = useState('noone-mem');
  const [wide, setWide] = useState(false);
  const [memHandle, setMemHandle] = useState('');
  const [writeVal, setWriteVal] = useState('');

  const runRuntime = async (
    action: 'status' | 'install' | 'uninstall' | 'bridge_status',
    force = false
  ) => {
    setBusy(true);
    onError(null);
    try {
      const env = await api.javaExecJNARuntime(siteId, {
        action,
        staging_path: stagingPath.trim() || undefined,
        force,
      });
      onEnvelope(env);
      setStatusData(env.data || null);
      if (env.status === 'ok') {
        onAfterRun?.();
      } else {
        onError(`${env.error_code}: ${env.error_message}`);
      }
    } catch (err) {
      onError(formatErrorHint(err, locale));
    } finally {
      setBusy(false);
    }
  };

  const confirmUninstall = (force: boolean) => {
    onRequestConfirm({
      title: t('je.confirm_jna_uninstall_title'),
      description: t('je.confirm_jna_uninstall_desc'),
      destructive: true,
      onConfirm: () => runRuntime('uninstall', force),
    });
  };

  const runNative = async (body: Parameters<typeof api.javaExecJNANative>[1]) => {
    setBusy(true);
    onError(null);
    try {
      const env = await api.javaExecJNANative(siteId, body);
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
      onError(formatErrorHint(err, locale));
    } finally {
      setBusy(false);
    }
  };

  const handleInvoke = () => {
    if (!fnId.trim()) return;
    onRequestConfirm({
      title: t('je.confirm_native_invoke_title'),
      description: t('je.confirm_native_invoke_desc', { target: symbol || fnId }),
      destructive: true,
      onConfirm: () =>
        runNative({
          action: 'invoke',
          fn_id: fnId.trim(),
          return_type: retType,
          args: nativeArgs,
          capture_last_error: captureLastErr,
        }),
    });
  };

  return (
    <div className="flex flex-col gap-4" data-testid="java-exec-jna-panel">
      {!compactMode && (
        <section className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h3 className="text-sm font-semibold text-foreground">{t('je.jna_runtime_title')}</h3>
            <div className="flex items-center gap-2">
              <Badge variant={statusData?.installed === '1' ? 'default' : 'outline'}>
                {displayText(statusData?.status)}
              </Badge>
              <Badge variant="outline">
                {t('je.jna_active_leases', {
                  count: displayText(statusData?.active_leases ?? 0),
                })}
              </Badge>
            </div>
          </div>
          <Field>
            <FieldLabel>{t('je.jna_staging_label')}</FieldLabel>
            <Input
              value={stagingPath}
              onChange={(e) => setStagingPath(e.target.value)}
              placeholder="/tmp"
              disabled={offlineCachedMode}
            />
          </Field>
          <div className="flex flex-wrap items-center gap-2">
            <Button
              data-testid="jna-install-btn"
              disabled={offlineCachedMode || busy}
              onClick={() => void runRuntime('install')}
            >
              {t('je.jna_install_btn')}
            </Button>
            <Button
              variant="outline"
              data-testid="jna-status-btn"
              disabled={offlineCachedMode || busy}
              onClick={() => void runRuntime('status')}
            >
              {t('je.jna_status_btn')}
            </Button>
            <Button
              variant="outline"
              disabled={offlineCachedMode || busy}
              onClick={() => void runRuntime('bridge_status')}
            >
              {t('je.jna_bridge_btn')}
            </Button>
            <Button
              variant="destructive"
              data-testid="jna-uninstall-btn"
              disabled={offlineCachedMode || busy}
              onClick={() => confirmUninstall(false)}
            >
              {t('je.jna_uninstall_btn')}
            </Button>
            <Button
              variant="ghost"
              disabled={offlineCachedMode || busy}
              onClick={() => confirmUninstall(true)}
            >
              {t('je.jna_force_uninstall_btn')}
            </Button>
          </div>
          {statusData && (
            <ScrollArea className="max-h-32 rounded-md border border-border bg-muted/30 p-2">
              <pre className="whitespace-pre-wrap break-all font-mono text-[10px]">
                {JSON.stringify(statusData, null, 2)}
              </pre>
            </ScrollArea>
          )}
        </section>
      )}

      <section className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
        <h3 className="text-sm font-semibold text-foreground">{t('je.jna_lib_title')}</h3>
        <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
          <Field>
            <FieldLabel>{t('je.jna_library_label')}</FieldLabel>
            <div className="flex items-center gap-2">
              <Input
                data-testid="jna-library-input"
                value={library}
                onChange={(e) => setLibrary(e.target.value)}
                disabled={offlineCachedMode}
              />
              <Button
                variant="outline"
                data-testid="jna-load-lib-btn"
                disabled={offlineCachedMode || busy}
                onClick={() => void runNative({ action: 'load_library', library: library.trim() })}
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
                disabled={offlineCachedMode}
              />
              <Button
                variant="outline"
                data-testid="jna-get-fn-btn"
                disabled={offlineCachedMode || busy || !libId}
                onClick={() =>
                  void runNative({ action: 'get_function', lib_id: libId, symbol: symbol.trim() })
                }
              >
                {t('je.jna_get_fn_btn')}
              </Button>
            </div>
          </Field>
        </div>

        <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
          <Field>
            <FieldLabel>lib_id</FieldLabel>
            <Input
              value={libId}
              onChange={(e) => setLibId(e.target.value)}
              className="font-mono text-xs"
            />
          </Field>
          <Field>
            <FieldLabel>fn_id</FieldLabel>
            <Input
              value={fnId}
              onChange={(e) => setFnId(e.target.value)}
              className="font-mono text-xs"
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="jna-return-type">{t('je.jna_return_type')}</FieldLabel>
            <select
              id="jna-return-type"
              aria-label={t('je.jna_return_type')}
              className="h-9 rounded-md border border-input bg-background px-2 text-xs"
              value={retType}
              onChange={(e) => setRetType(e.target.value)}
            >
              {RET_TYPES.map((rt) => (
                <option key={rt} value={rt}>
                  {rt}
                </option>
              ))}
            </select>
          </Field>
        </div>

        <div className="flex flex-col gap-2">
          <div className="flex items-center justify-between">
            <span className="text-xs font-medium text-muted-foreground">
              {t('je.jna_native_args')}
            </span>
            <div className="flex items-center gap-2">
              <Switch checked={captureLastErr} onCheckedChange={setCaptureLastErr} />
              <span className="text-xs">{t('je.jna_last_error')}</span>
              <Button
                size="sm"
                variant="outline"
                onClick={() => setNativeArgs([...nativeArgs, { type: 'string', value: '' }])}
              >
                {t('je.jna_add_arg')}
              </Button>
            </div>
          </div>
          {nativeArgs.map((arg, idx) => (
            <div key={idx} className="flex items-center gap-2">
              <select
                aria-label={t('je.jna_arg_type')}
                className="h-9 rounded-md border border-input bg-background px-2 text-xs"
                value={arg.type}
                onChange={(e) => {
                  const next = nativeArgs.slice();
                  next[idx] = { ...arg, type: e.target.value };
                  setNativeArgs(next);
                }}
              >
                {ARG_TYPES.map((at) => (
                  <option key={at} value={at}>
                    {at}
                  </option>
                ))}
              </select>
              <Input
                aria-label={t('je.jna_native_args')}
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
                onClick={() => setNativeArgs(nativeArgs.filter((_, i) => i !== idx))}
              >
                ×
              </Button>
            </div>
          ))}
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <Button
            data-testid="jna-invoke-btn"
            disabled={offlineCachedMode || busy || !fnId}
            onClick={handleInvoke}
          >
            {t('je.jna_invoke_btn')}
          </Button>
          <Button
            variant="outline"
            disabled={offlineCachedMode || busy || !libId}
            onClick={() => void runNative({ action: 'release_library', lib_id: libId })}
          >
            {t('je.jna_release_lib_btn')}
          </Button>
          <Button
            variant="outline"
            disabled={offlineCachedMode || busy}
            onClick={() => void runNative({ action: 'list_handles' })}
          >
            {t('je.jna_list_handles_btn')}
          </Button>
        </div>
      </section>

      {!compactMode && (
        <section className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
          <h3 className="text-sm font-semibold text-foreground">{t('je.jna_mem_title')}</h3>
          <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
            <Field>
              <FieldLabel>{t('je.jna_alloc_size')}</FieldLabel>
              <Input value={allocSize} onChange={(e) => setAllocSize(e.target.value)} />
            </Field>
            <Field>
              <FieldLabel>{t('je.jna_alloc_str')}</FieldLabel>
              <Input value={allocStr} onChange={(e) => setAllocStr(e.target.value)} />
            </Field>
            <div className="flex items-end gap-2">
              <Button
                variant="outline"
                disabled={offlineCachedMode || busy}
                onClick={() => void runNative({ action: 'alloc', size: Number(allocSize) || 64 })}
              >
                {t('je.jna_alloc_btn')}
              </Button>
              <Button
                variant="outline"
                disabled={offlineCachedMode || busy}
                onClick={() => void runNative({ action: 'alloc_string', value: allocStr, wide })}
              >
                {t('je.jna_alloc_str_btn')}
              </Button>
            </div>
          </div>
          <div className="flex items-center gap-2 text-xs">
            <Switch checked={wide} onCheckedChange={setWide} />
            <span>{t('je.jna_wide_label')}</span>
          </div>
          <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
            <Field>
              <FieldLabel>{t('je.jna_mem_handle')}</FieldLabel>
              <Input
                value={memHandle}
                onChange={(e) => setMemHandle(e.target.value)}
                className="font-mono text-xs"
              />
            </Field>
            <Field>
              <FieldLabel>{t('je.jna_write_val_label')}</FieldLabel>
              <Input value={writeVal} onChange={(e) => setWriteVal(e.target.value)} />
            </Field>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Button
              size="sm"
              variant="outline"
              disabled={offlineCachedMode || busy || !memHandle}
              onClick={() => void runNative({ action: 'read_string', handle_id: memHandle, wide })}
            >
              {t('je.jna_read_str_btn')}
            </Button>
            <Button
              size="sm"
              variant="outline"
              disabled={offlineCachedMode || busy || !memHandle}
              onClick={() =>
                void runNative({ action: 'read_memory', handle_id: memHandle, length: 64 })
              }
            >
              {t('je.jna_read_mem_btn')}
            </Button>
            <Button
              size="sm"
              variant="outline"
              disabled={offlineCachedMode || busy || !memHandle}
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
              size="sm"
              variant="outline"
              disabled={offlineCachedMode || busy || !memHandle}
              onClick={() =>
                void runNative({ action: 'write_memory', handle_id: memHandle, hex: writeVal })
              }
            >
              {t('je.jna_write_mem_btn')}
            </Button>
            <Button
              size="sm"
              variant="destructive"
              disabled={offlineCachedMode || busy || !memHandle}
              onClick={() => void runNative({ action: 'free', handle_id: memHandle })}
            >
              {t('je.jna_free_btn')}
            </Button>
          </div>
        </section>
      )}

      {output && (
        <ScrollArea className="max-h-48 rounded-md border border-border bg-muted/30 p-3">
          <pre
            data-testid="jna-output"
            className="whitespace-pre-wrap break-all font-mono text-[11px]"
          >
            {JSON.stringify(output, null, 2)}
          </pre>
        </ScrollArea>
      )}
    </div>
  );
};
