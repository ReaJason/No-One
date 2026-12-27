import React, { useCallback, useEffect, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  Delete02Icon,
  PlayIcon,
  PlusSignIcon,
  RefreshIcon,
  Upload01Icon,
} from '@hugeicons/core-free-icons';

import { api, formatErrorHint } from '@/api';
import { formatBytes } from '@/components/diagnostics/formatters';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Field, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Spinner } from '@/components/ui/spinner';
import { Switch } from '@/components/ui/switch';
import { pushToast } from '@/components/ui/toast';
import { useI18n } from '@/lib/i18n';
import { bytesToBase64, type JavaTargetEnv } from '@/lib/java/javaExecHelpers';
import type { JavaExecEnvelope, JavaFFMCallArg } from '@/types';

interface Props {
  siteId: string;
  offlineCachedMode: boolean;
  targetEnv: JavaTargetEnv;
  probeData?: Record<string, unknown> | null;
  onEnvelope: (env: JavaExecEnvelope) => void;
  onError: (msg: string | null) => void;
  onAfterRun?: () => void;
  onBusyChange?: (busy: boolean) => void;
}

const FFM_TYPES = ['cstr', 'i32', 'u32', 'i64', 'u64', 'i16', 'i8', 'f32', 'f64', 'ptr', 'bool'];
const FFM_RET_TYPES = ['i32', 'void', 'i64', 'u32', 'u64', 'cstr', 'ptr', 'f32', 'f64', 'bool'];
const MAX_INLINE_SO_BYTES = 4 * 1024 * 1024;

function flagValue(raw: unknown): boolean {
  return raw === true || raw === '1' || raw === 'true';
}

function asText(raw: unknown): string {
  if (typeof raw === 'string') return raw;
  if (typeof raw === 'number' || typeof raw === 'boolean') return String(raw);
  return '';
}

export const JavaExecFfmPanel: React.FC<Props> = ({
  siteId,
  offlineCachedMode,
  targetEnv,
  probeData,
  onEnvelope,
  onError,
  onAfterRun,
  onBusyChange,
}) => {
  const { t, locale } = useI18n();
  const [busy, setBusy] = useState(false);
  const [ffmProbe, setFfmProbe] = useState<Record<string, unknown> | null>(null);
  const [output, setOutput] = useState<Record<string, unknown> | null>(null);

  const [library, setLibrary] = useState('');
  const [libId, setLibId] = useState('');
  const [symbol, setSymbol] = useState('getpid');
  const [retType, setRetType] = useState('i32');
  const [captureErrno, setCaptureErrno] = useState(true);
  const [callArgs, setCallArgs] = useState<Array<{ type: string; value: string }>>([]);

  const [memfdName, setMemfdName] = useState('memlib.so');
  const [memfdSymbol, setMemfdSymbol] = useState('');
  const [memfdSoB64, setMemfdSoB64] = useState('');
  const [memfdFileLabel, setMemfdFileLabel] = useState('');

  const soInputRef = useRef<HTMLInputElement | null>(null);
  const mountedRef = useRef(true);
  const siteGenRef = useRef(0);
  const activeOpsRef = useRef(0);
  const onBusyChangeRef = useRef(onBusyChange);
  onBusyChangeRef.current = onBusyChange;

  useEffect(() => {
    mountedRef.current = true;
    siteGenRef.current += 1;
    activeOpsRef.current = 0;
    setBusy(false);
    setFfmProbe(null);
    setOutput(null);
    setLibId('');
    setMemfdSoB64('');
    setMemfdFileLabel('');
    return () => {
      mountedRef.current = false;
      siteGenRef.current += 1;
      activeOpsRef.current = 0;
      onBusyChangeRef.current?.(false);
    };
  }, [siteId]);

  const beginOp = useCallback(() => {
    const gen = siteGenRef.current;
    activeOpsRef.current += 1;
    if (activeOpsRef.current === 1) {
      if (mountedRef.current) setBusy(true);
      onBusyChangeRef.current?.(true);
    }
    return {
      isCurrent: () => mountedRef.current && siteGenRef.current === gen,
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

  const hostFfmSupported = flagValue(probeData?.ffm_supported);
  const hostFfmAvailable = flagValue(probeData?.ffm_available);
  const hostFfmStatus = asText(probeData?.ffm_status);

  const probeFfm = useCallback(async () => {
    if (offlineCachedMode) return;
    const op = beginOp();
    onError(null);
    try {
      const env = await api.javaExecFFMProbe(siteId);
      if (!op.isCurrent()) return;
      onEnvelope(env);
      const data = env.data || null;
      setFfmProbe(data);
      setOutput(data);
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

  const handleCall = async () => {
    if (controlsDisabled || !symbol.trim()) return;
    const op = beginOp();
    onError(null);
    try {
      const parsedArgs: JavaFFMCallArg[] = callArgs.map((row) => {
        if (row.type === 'cstr' || row.type === 'ptr') {
          return { type: row.type, value: row.value };
        }
        const n = Number(row.value);
        return {
          type: row.type,
          value: Number.isFinite(n) && row.value.trim() !== '' ? n : row.value,
        };
      });
      const env = await api.javaExecFFMCall(siteId, {
        library: library.trim() || undefined,
        lib_id: libId.trim() || undefined,
        symbol: symbol.trim(),
        ret_type: retType,
        arg_types_csv: parsedArgs.map((a) => a.type).join(','),
        native_args: parsedArgs,
        capture_errno: captureErrno,
      });
      if (!op.isCurrent()) return;
      onEnvelope(env);
      setOutput(env.data || null);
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

  const handleLoadSoFile = async (file: File) => {
    if (controlsDisabled) return;
    if (file.size > MAX_INLINE_SO_BYTES) {
      pushToast(
        t('je.inline_file_too_large', {
          max: formatBytes(MAX_INLINE_SO_BYTES),
          size: formatBytes(file.size),
        }),
        'error',
        4500
      );
      return;
    }
    const buf = new Uint8Array(await file.arrayBuffer());
    if (!mountedRef.current) return;
    setMemfdSoB64(bytesToBase64(buf));
    setMemfdName(file.name || 'memlib.so');
    setMemfdFileLabel(`${file.name} (${formatBytes(buf.byteLength)})`);
  };

  const handleDlopenMemfd = async () => {
    if (controlsDisabled || !memfdSoB64.trim()) return;
    const op = beginOp();
    onError(null);
    try {
      const env = await api.javaExecFFMDlopenMemfd(siteId, {
        so_b64: memfdSoB64.trim(),
        name: memfdName.trim() || 'memlib.so',
        symbol: memfdSymbol.trim() || undefined,
      });
      if (!op.isCurrent()) return;
      onEnvelope(env);
      const data = env.data || null;
      setOutput(data);
      if (data && typeof data.lib_id === 'string' && data.lib_id) {
        setLibId(data.lib_id);
      }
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

  const handleListHandles = async () => {
    if (controlsDisabled) return;
    const op = beginOp();
    onError(null);
    try {
      const env = await api.javaExecFFMListHandles(siteId);
      if (!op.isCurrent()) return;
      onEnvelope(env);
      setOutput(env.data || null);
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
  };

  const ffmSupported = ffmProbe ? flagValue(ffmProbe.supported) : hostFfmSupported;
  const ffmPermitted = ffmProbe ? flagValue(ffmProbe.native_access_permitted) : hostFfmAvailable;
  const memfdAvailable = ffmProbe ? flagValue(ffmProbe.memfd_available) : false;

  return (
    <div className="flex flex-col gap-3" data-testid="java-exec-ffm-panel">
      {/* FFM Status & Probe */}
      <section className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-col gap-1">
            <h3 className="text-sm font-semibold text-foreground">{t('je.ffm_title')}</h3>
            <p className="text-xs text-muted-foreground">{t('je.ffm_desc')}</p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Badge variant={ffmSupported ? 'default' : 'outline'}>
              <span>{ffmSupported ? t('je.ffm_supported') : t('je.ffm_unsupported')}</span>
            </Badge>
            <Badge variant={ffmPermitted ? 'secondary' : 'outline'}>
              <span>{ffmPermitted ? t('je.ffm_permitted') : t('je.ffm_restricted')}</span>
            </Badge>
            {memfdAvailable && (
              <Badge variant="info">
                <span>{t('je.ffm_memfd_ready')}</span>
              </Badge>
            )}
            {hostFfmStatus && (
              <Badge variant="outline" className="font-mono text-2xs">
                <span>{hostFfmStatus}</span>
              </Badge>
            )}
          </div>
        </div>

        {!ffmPermitted && ffmSupported && (
          <Alert variant="warning">
            <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} />
            <AlertDescription className="font-mono text-xs">
              {asText(ffmProbe?.hint) || t('je.ffm_enable_native_access_hint')}
            </AlertDescription>
          </Alert>
        )}

        <div className="flex flex-wrap items-center gap-2">
          <Button
            type="button"
            size="sm"
            variant="outline"
            data-testid="ffm-probe-btn"
            disabled={controlsDisabled}
            onClick={() => void probeFfm()}
          >
            {busy ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
            )}
            <span>{t('je.ffm_probe_btn')}</span>
          </Button>
          <Button
            type="button"
            size="sm"
            variant="outline"
            data-testid="ffm-list-handles-btn"
            disabled={controlsDisabled}
            onClick={() => void handleListHandles()}
          >
            <span>{t('je.ffm_list_handles_btn')}</span>
          </Button>
          {targetEnv.osFamily && (
            <span className="font-mono text-2xs text-muted-foreground">
              {targetEnv.osFamily}/{targetEnv.normalizedArch || targetEnv.osArch || '-'}
            </span>
          )}
        </div>
      </section>

      {/* FFM Downcall Invocation */}
      <section className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
        <span className="text-xs font-semibold text-foreground">{t('je.ffm_call_title')}</span>
        <div className="grid grid-cols-1 gap-3 md:grid-cols-4">
          <Field>
            <FieldLabel htmlFor="ffm-library">{t('je.jna_library_label')}</FieldLabel>
            <Input
              id="ffm-library"
              size="sm"
              className="font-mono"
              data-testid="ffm-library-input"
              value={library}
              onChange={(e) => setLibrary(e.target.value)}
              placeholder={t('je.ffm_library_ph')}
              disabled={controlsDisabled}
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="ffm-lib-id">{t('je.ffm_lib_id_label')}</FieldLabel>
            <Input
              id="ffm-lib-id"
              size="sm"
              className="font-mono"
              data-testid="ffm-lib-id-input"
              value={libId}
              onChange={(e) => setLibId(e.target.value)}
              placeholder="lib_..."
              disabled={controlsDisabled}
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="ffm-symbol">{t('je.jna_symbol_label')}</FieldLabel>
            <Input
              id="ffm-symbol"
              size="sm"
              className="font-mono"
              data-testid="ffm-symbol-input"
              value={symbol}
              onChange={(e) => setSymbol(e.target.value)}
              placeholder={t('je.ffm_symbol_ph')}
              disabled={controlsDisabled}
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="ffm-ret-type">{t('je.jna_return_type')}</FieldLabel>
            <NativeSelect
              id="ffm-ret-type"
              size="sm"
              className="w-full font-mono"
              data-testid="ffm-ret-type-select"
              disabled={controlsDisabled}
              value={retType}
              onChange={(e) => setRetType(e.target.value)}
            >
              {FFM_RET_TYPES.map((rt) => (
                <NativeSelectOption key={rt} value={rt}>
                  {rt}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          </Field>
        </div>

        <div className="flex flex-wrap items-center justify-between gap-2">
          <Field orientation="horizontal" className="w-auto">
            <Switch
              id="ffm-capture-errno-switch"
              checked={captureErrno}
              onCheckedChange={setCaptureErrno}
              disabled={controlsDisabled}
              data-testid="ffm-capture-errno-switch"
            />
            <FieldLabel htmlFor="ffm-capture-errno-switch" className="font-normal">
              {t('je.ffm_capture_errno')}
            </FieldLabel>
          </Field>
          <Button
            type="button"
            size="sm"
            variant="outline"
            data-testid="ffm-add-arg-btn"
            disabled={controlsDisabled}
            onClick={() => setCallArgs([...callArgs, { type: 'cstr', value: '' }])}
          >
            <HugeiconsIcon icon={PlusSignIcon} strokeWidth={2} data-icon="inline-start" />
            <span>{t('je.jna_add_arg')}</span>
          </Button>
        </div>

        {callArgs.map((arg, idx) => (
          <div key={idx} className="flex flex-wrap items-center gap-2">
            <NativeSelect
              size="sm"
              className="w-40 shrink-0 font-mono"
              aria-label={t('je.jna_arg_type')}
              disabled={controlsDisabled}
              value={arg.type}
              onChange={(e) => {
                const next = callArgs.slice();
                next[idx] = { ...arg, type: e.target.value };
                setCallArgs(next);
              }}
            >
              {FFM_TYPES.map((ft) => (
                <NativeSelectOption key={ft} value={ft}>
                  {ft}
                </NativeSelectOption>
              ))}
            </NativeSelect>
            <Input
              size="sm"
              className="min-w-40 flex-1 font-mono"
              aria-label={t('je.jna_call_once_arg_value')}
              disabled={controlsDisabled}
              value={arg.value}
              onChange={(e) => {
                const next = callArgs.slice();
                next[idx] = { ...arg, value: e.target.value };
                setCallArgs(next);
              }}
            />
            <Button
              type="button"
              size="icon-sm"
              variant="ghost"
              aria-label={t('common.delete')}
              disabled={controlsDisabled}
              onClick={() => setCallArgs(callArgs.filter((_, i) => i !== idx))}
            >
              <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} />
            </Button>
          </div>
        ))}

        <div>
          <Button
            type="button"
            size="sm"
            data-testid="ffm-call-btn"
            disabled={controlsDisabled || !symbol.trim()}
            onClick={() => void handleCall()}
          >
            {busy ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <HugeiconsIcon icon={PlayIcon} strokeWidth={2} data-icon="inline-start" />
            )}
            <span>{t('je.ffm_call_btn')}</span>
          </Button>
        </div>
      </section>

      {/* Linux memfd dlopen */}
      <section className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-col gap-1">
            <span className="text-xs font-semibold text-foreground">{t('je.ffm_memfd_title')}</span>
            <span className="text-2xs text-muted-foreground">{t('je.ffm_memfd_desc')}</span>
          </div>
          <div className="flex items-center gap-2">
            <input
              ref={soInputRef}
              type="file"
              accept=".so"
              className="hidden"
              disabled={controlsDisabled}
              onChange={(e) => {
                const file = e.target.files?.[0];
                e.target.value = '';
                if (file) void handleLoadSoFile(file);
              }}
            />
            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={controlsDisabled}
              onClick={() => soInputRef.current?.click()}
            >
              <HugeiconsIcon icon={Upload01Icon} strokeWidth={2} data-icon="inline-start" />
              <span>{t('je.ffm_select_so_btn')}</span>
            </Button>
          </div>
        </div>
        {memfdFileLabel && (
          <span className="font-mono text-2xs text-muted-foreground">{memfdFileLabel}</span>
        )}
        <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
          <Field>
            <FieldLabel htmlFor="ffm-memfd-name">{t('je.ffm_memfd_name')}</FieldLabel>
            <Input
              id="ffm-memfd-name"
              size="sm"
              className="font-mono"
              value={memfdName}
              onChange={(e) => setMemfdName(e.target.value)}
              disabled={controlsDisabled}
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="ffm-memfd-symbol">{t('je.ffm_memfd_symbol')}</FieldLabel>
            <Input
              id="ffm-memfd-symbol"
              size="sm"
              className="font-mono"
              value={memfdSymbol}
              onChange={(e) => setMemfdSymbol(e.target.value)}
              placeholder={t('je.ffm_memfd_symbol_ph')}
              disabled={controlsDisabled}
            />
          </Field>
        </div>
        <div>
          <Button
            type="button"
            size="sm"
            variant="outline"
            data-testid="ffm-dlopen-memfd-btn"
            disabled={controlsDisabled || !memfdSoB64.trim()}
            onClick={() => void handleDlopenMemfd()}
          >
            <span>{t('je.ffm_dlopen_memfd_btn')}</span>
          </Button>
        </div>
      </section>

      {output && (
        <section
          data-testid="ffm-output"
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
            <pre className="whitespace-pre-wrap break-all font-mono text-2xs">
              {JSON.stringify(output, null, 2)}
            </pre>
          </ScrollArea>
        </section>
      )}
    </div>
  );
};
