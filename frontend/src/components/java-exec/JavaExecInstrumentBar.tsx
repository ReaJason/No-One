import React, { useCallback, useEffect, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  CheckmarkCircle02Icon,
  RefreshIcon,
  Settings01Icon,
} from '@hugeicons/core-free-icons';

import { cn } from 'cn';

import { api, classifyError, formatErrorMessage } from '@/api';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { Spinner } from '@/components/ui/spinner';
import { pushToast } from '@/components/ui/toast';
import { useI18n } from '@/lib/i18n';
import type { JavaExecEnvelope, JavaInstrumentStatusData } from '@/types';

function isNtlvTrue(value: unknown): boolean {
  return value === true || value === '1' || value === 'true';
}

interface Props {
  siteId: string;
  offlineCachedMode: boolean;
  onEnvelope?: (env: JavaExecEnvelope) => void;
  onError?: (msg: string | null) => void;
}

export const JavaExecInstrumentBar: React.FC<Props> = ({
  siteId,
  offlineCachedMode,
  onEnvelope,
  onError,
}) => {
  const { t, locale } = useI18n();
  const [status, setStatus] = useState<JavaInstrumentStatusData | null>(null);
  const [loadingStatus, setLoadingStatus] = useState(false);
  const [bootstrapping, setBootstrapping] = useState(false);
  const [bootstrapNotice, setBootstrapNotice] = useState<{
    tone: 'success' | 'info' | 'warning';
    text: string;
  } | null>(null);
  const [channel, setChannel] = useState<'auto' | 'attach' | 'jvmti_jna'>('auto');
  const [jpmsOpenExpanded, setJpmsOpenExpanded] = useState(false);
  const [jpmsModule, setJpmsModule] = useState('java.base');
  const [jpmsPackage, setJpmsPackage] = useState('java.lang');
  const [openingJpms, setOpeningJpms] = useState(false);

  const mountedRef = useRef(true);
  const siteEpochRef = useRef(0);
  const statusAbortRef = useRef<AbortController | null>(null);
  const actionAbortRef = useRef<AbortController | null>(null);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      statusAbortRef.current?.abort();
      actionAbortRef.current?.abort();
    };
  }, []);

  const refreshStatus = useCallback(async () => {
    if (offlineCachedMode) return;
    statusAbortRef.current?.abort();
    const ctrl = new AbortController();
    statusAbortRef.current = ctrl;
    const epoch = siteEpochRef.current;
    setLoadingStatus(true);
    try {
      const env = await api.inspectJavaExecInstrumentStatus(siteId, {}, ctrl.signal);
      if (!mountedRef.current || ctrl.signal.aborted || epoch !== siteEpochRef.current) return;
      onEnvelope?.(env);
      if (env.status === 'ok' && env.data) {
        setStatus(env.data);
      } else if (env.error_message) {
        onError?.(env.error_message);
      }
    } catch (err) {
      if (mountedRef.current && !ctrl.signal.aborted && epoch === siteEpochRef.current) {
        onError?.(formatErrorMessage(classifyError(err, locale), locale));
      }
    } finally {
      if (mountedRef.current && !ctrl.signal.aborted && epoch === siteEpochRef.current) {
        setLoadingStatus(false);
      }
    }
  }, [locale, offlineCachedMode, onEnvelope, onError, siteId]);

  useEffect(() => {
    siteEpochRef.current += 1;
    statusAbortRef.current?.abort();
    actionAbortRef.current?.abort();
    setStatus(null);
    setBootstrapNotice(null);
    setLoadingStatus(false);
    setBootstrapping(false);
    setOpeningJpms(false);
    if (!offlineCachedMode) {
      void refreshStatus();
    }
    return () => {
      statusAbortRef.current?.abort();
      actionAbortRef.current?.abort();
    };
  }, [offlineCachedMode, refreshStatus, siteId]);

  const handleBootstrap = async () => {
    if (offlineCachedMode || bootstrapping) return;
    actionAbortRef.current?.abort();
    const ctrl = new AbortController();
    actionAbortRef.current = ctrl;
    const epoch = siteEpochRef.current;
    setBootstrapping(true);
    onError?.(null);
    try {
      const env = await api.manageJavaExecInstrument(
        siteId,
        {
          action: 'bootstrap',
          channel,
        },
        ctrl.signal
      );
      if (!mountedRef.current || ctrl.signal.aborted || epoch !== siteEpochRef.current) return;
      onEnvelope?.(env);
      if (env.status === 'ok' && env.data) {
        const data = env.data;
        setStatus((prev) => ({
          ...prev,
          control_kind: data.control_kind ?? prev?.control_kind,
          channel: data.channel ?? prev?.channel,
          has_instrumentation: data.has_instrumentation ?? prev?.has_instrumentation,
          jvmti_env_ptr: data.jvmti_env_ptr ?? prev?.jvmti_env_ptr,
          jpms_active: data.jpms_active ?? prev?.jpms_active,
          pid: data.pid ?? prev?.pid,
          can_retransform_classes: data.can_retransform_classes ?? prev?.can_retransform_classes,
          can_redefine_classes: data.can_redefine_classes ?? prev?.can_redefine_classes,
        }));
        const alreadyBootstrapped = isNtlvTrue(data.already_bootstrapped);
        const effectiveChannel = data.channel || channel;
        const effectiveKind = data.control_kind || 'ready';
        const requestedChannel = (data.requested_channel || channel || '').trim();
        const reuseReason = (data.reuse_reason || '').trim() || t('je.inst_reuse_reason_default');
        const fallbackReason = (data.attach_fallback_reason || '').trim();

        if (alreadyBootstrapped) {
          const channelDiffers =
            requestedChannel !== '' &&
            requestedChannel !== 'auto' &&
            effectiveChannel !== '' &&
            requestedChannel !== effectiveChannel;
          const msg = channelDiffers
            ? t('je.inst_bootstrap_reused_mismatch', {
                requested: requestedChannel,
                channel: effectiveChannel,
                kind: effectiveKind,
                reason: reuseReason,
              })
            : t('je.inst_bootstrap_reused', {
                channel: effectiveChannel,
                kind: effectiveKind,
              });
          setBootstrapNotice({ tone: channelDiffers ? 'warning' : 'info', text: msg });
          pushToast(msg, 'info', 3600);
        } else if (fallbackReason) {
          const msg = t('je.inst_bootstrap_fallback', {
            channel: effectiveChannel,
            kind: effectiveKind,
            reason: fallbackReason,
          });
          setBootstrapNotice({ tone: 'warning', text: msg });
          pushToast(msg, 'info', 3800);
        } else {
          const msg = t('je.inst_bootstrap_ok', {
            channel: effectiveChannel,
            kind: effectiveKind,
          });
          setBootstrapNotice({ tone: 'success', text: msg });
          pushToast(msg, 'success', 2800);
        }
        void refreshStatus();
      } else if (env.error_message) {
        onError?.(env.error_message);
      }
    } catch (err) {
      if (mountedRef.current && !ctrl.signal.aborted && epoch === siteEpochRef.current) {
        onError?.(formatErrorMessage(classifyError(err, locale), locale));
      }
    } finally {
      if (mountedRef.current && !ctrl.signal.aborted && epoch === siteEpochRef.current) {
        setBootstrapping(false);
      }
    }
  };

  const handleOpenJpms = async () => {
    if (offlineCachedMode || openingJpms) return;
    const mod = jpmsModule.trim();
    const pkg = jpmsPackage.trim();
    if (!mod || !pkg) {
      onError?.(t('je.inst_jpms_required'));
      return;
    }
    actionAbortRef.current?.abort();
    const ctrl = new AbortController();
    actionAbortRef.current = ctrl;
    const epoch = siteEpochRef.current;
    setOpeningJpms(true);
    onError?.(null);
    try {
      const env = await api.manageJavaExecInstrument(
        siteId,
        {
          action: 'jpms_open',
          module: mod,
          package: pkg,
        },
        ctrl.signal
      );
      if (!mountedRef.current || ctrl.signal.aborted || epoch !== siteEpochRef.current) return;
      onEnvelope?.(env);
      if (env.status === 'ok') {
        pushToast(t('je.inst_jpms_open_ok', { module: mod, pkg }), 'success', 2600);
        void refreshStatus();
      } else if (env.error_message) {
        onError?.(env.error_message);
      }
    } catch (err) {
      if (mountedRef.current && !ctrl.signal.aborted && epoch === siteEpochRef.current) {
        onError?.(formatErrorMessage(classifyError(err, locale), locale));
      }
    } finally {
      if (mountedRef.current && !ctrl.signal.aborted && epoch === siteEpochRef.current) {
        setOpeningJpms(false);
      }
    }
  };

  const controlReady =
    Boolean(status?.control_kind && status.control_kind !== 'none') ||
    isNtlvTrue(status?.has_instrumentation);
  const busy = loadingStatus || bootstrapping || openingJpms;

  return (
    <div
      className="flex flex-col gap-2 rounded-xl border border-border bg-card p-3"
      data-testid="java-exec-instrument-bar"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-xs font-semibold text-foreground">{t('je.inst_bar_title')}</span>
          {status ? (
            controlReady ? (
              <Badge variant="success" className="gap-1 text-3xs">
                <HugeiconsIcon icon={CheckmarkCircle02Icon} strokeWidth={2} className="size-3" />
                <span>{t('je.inst_ready')}</span>
              </Badge>
            ) : (
              <Badge variant="warning" className="gap-1 text-3xs">
                <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="size-3" />
                <span>{t('je.inst_not_ready')}</span>
              </Badge>
            )
          ) : null}

          {status?.control_kind && (
            <Badge variant="outline" className="font-mono text-3xs">
              <span>{status.control_kind}</span>
            </Badge>
          )}
          {status?.channel && (
            <Badge variant="secondary" className="font-mono text-3xs">
              <span>{status.channel}</span>
            </Badge>
          )}
          {status?.pid && (
            <Badge variant="outline" className="font-mono text-3xs">
              <span>{`PID ${status.pid}`}</span>
            </Badge>
          )}
          {status?.jpms_active !== undefined && (
            <Badge variant="outline" className="font-mono text-3xs">
              <span>
                {isNtlvTrue(status.jpms_active)
                  ? t('je.inst_jpms_active')
                  : t('je.inst_jpms_legacy')}
              </span>
            </Badge>
          )}
          {status?.jvmti_env_ptr && status.jvmti_env_ptr !== '0' && (
            <Badge variant="outline" className="font-mono text-3xs">
              <span>{status.jvmti_env_ptr}</span>
            </Badge>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <NativeSelect
            size="sm"
            aria-label={t('je.inst_channel_label')}
            value={channel}
            disabled={offlineCachedMode || busy}
            onChange={(e) => {
              const next = e.target.value;
              if (next === 'auto' || next === 'attach' || next === 'jvmti_jna') {
                setChannel(next);
              }
            }}
            data-testid="java-exec-inst-channel-select"
          >
            <NativeSelectOption value="auto">{t('je.inst_channel_auto')}</NativeSelectOption>
            <NativeSelectOption value="attach">{t('je.inst_channel_attach')}</NativeSelectOption>
            <NativeSelectOption value="jvmti_jna">
              {t('je.inst_channel_jvmti_jna')}
            </NativeSelectOption>
          </NativeSelect>

          <Button
            type="button"
            size="xs"
            variant="outline"
            disabled={offlineCachedMode || busy}
            onClick={() => void handleBootstrap()}
            data-testid="java-exec-inst-bootstrap-btn"
          >
            {bootstrapping && <Spinner data-icon="inline-start" />}
            <span>{bootstrapping ? t('je.inst_bootstrapping') : t('je.inst_bootstrap_btn')}</span>
          </Button>

          <Button
            type="button"
            size="xs"
            variant="outline"
            disabled={offlineCachedMode || busy}
            onClick={() => setJpmsOpenExpanded((v) => !v)}
            data-testid="java-exec-inst-jpms-toggle"
          >
            <HugeiconsIcon icon={Settings01Icon} strokeWidth={2} data-icon="inline-start" />
            <span>{t('je.inst_jpms_toggle')}</span>
          </Button>

          <Button
            type="button"
            size="xs"
            variant="ghost"
            disabled={offlineCachedMode || busy}
            onClick={() => void refreshStatus()}
            data-testid="java-exec-inst-refresh-btn"
            aria-label={t('je.inst_refresh')}
            title={t('je.inst_refresh')}
          >
            {loadingStatus ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
            )}
            <span>{t('je.inst_refresh')}</span>
          </Button>
        </div>
      </div>

      {bootstrapNotice && (
        <div
          role="status"
          data-testid="java-exec-inst-notice"
          className={cn(
            'rounded-md border px-3 py-2 text-2xs',
            bootstrapNotice.tone === 'warning'
              ? 'border-status-warn-border bg-status-warn-subtle text-status-warn-fg'
              : bootstrapNotice.tone === 'success'
                ? 'border-status-ok-border bg-status-ok-subtle text-status-ok-fg'
                : 'border-border bg-muted/40 text-foreground'
          )}
        >
          {bootstrapNotice.text}
        </div>
      )}

      <Collapsible open={jpmsOpenExpanded} onOpenChange={setJpmsOpenExpanded}>
        <CollapsibleTrigger className="hidden" />
        <CollapsibleContent>
          <div className="flex flex-wrap items-center gap-2 border-t border-border/60 pt-2">
            <Input
              size="sm"
              className="w-44 font-mono text-xs"
              value={jpmsModule}
              onChange={(e) => setJpmsModule(e.target.value)}
              aria-label={t('je.inst_jpms_module_ph')}
              placeholder={t('je.inst_jpms_module_ph')}
              disabled={offlineCachedMode || openingJpms}
              data-testid="java-exec-jpms-module-input"
            />
            <Input
              size="sm"
              className="w-48 font-mono text-xs"
              value={jpmsPackage}
              onChange={(e) => setJpmsPackage(e.target.value)}
              aria-label={t('je.inst_jpms_package_ph')}
              placeholder={t('je.inst_jpms_package_ph')}
              disabled={offlineCachedMode || openingJpms}
              data-testid="java-exec-jpms-package-input"
            />
            <Button
              type="button"
              size="xs"
              disabled={offlineCachedMode || openingJpms}
              onClick={() => void handleOpenJpms()}
              data-testid="java-exec-jpms-open-btn"
            >
              {openingJpms && <Spinner data-icon="inline-start" />}
              <span>{openingJpms ? t('je.inst_jpms_opening') : t('je.inst_jpms_open_btn')}</span>
            </Button>
          </div>
        </CollapsibleContent>
      </Collapsible>
    </div>
  );
};
