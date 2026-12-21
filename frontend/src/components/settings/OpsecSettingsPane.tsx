import React, { useCallback, useEffect, useMemo, useState } from 'react';

import { api, classifyError, type AppError } from '@/api';
import { FailedState } from '@/components/empty/FailedState';
import { Badge } from '@/components/ui/badge';
import { HairlineList, HairlineListItem } from '@/components/ui/hairline-list';
import { Skeleton } from '@/components/ui/skeleton';
import { Switch } from '@/components/ui/switch';
import { pushToast } from '@/components/ui/toast';
import { ZhHeadingText } from '@/components/ui/zh-heading-text';
import { useI18n } from '@/lib/i18n';
import {
  OPSEC_OPERATION_LABEL_KEYS,
  OPSEC_OPERATION_WARNING_KEYS,
  OPSEC_STATUS_CHANGED_EVENT,
  notifyOpsecStatusChanged,
} from '@/lib/opsec';
import type { OpsecStatus } from '@/types';

export function OpsecSettingsPane(): React.JSX.Element {
  const { t, locale } = useI18n();
  const [status, setStatus] = useState<OpsecStatus | null>(null);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [loadErrorRaw, setLoadErrorRaw] = useState<unknown>(null);

  const loadError: AppError | null = useMemo(
    () => (loadErrorRaw ? classifyError(loadErrorRaw, locale) : null),
    [loadErrorRaw, locale]
  );

  const loadStatus = useCallback(async (showSkeleton = false) => {
    if (showSkeleton) setLoading(true);
    try {
      const next = await api.getOpsecStatus();
      setStatus(next);
      setLoadErrorRaw(null);
    } catch (err) {
      setLoadErrorRaw(err);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadStatus(true);
  }, [loadStatus]);

  useEffect(() => {
    const onStatusChanged = (event: Event) => {
      const detail = (event as CustomEvent<{ enabled?: boolean }>).detail;
      if (typeof detail?.enabled !== 'boolean') return;
      setStatus((prev) => (prev ? { ...prev, enabled: detail.enabled! } : prev));
    };
    window.addEventListener(OPSEC_STATUS_CHANGED_EVENT, onStatusChanged);
    return () => window.removeEventListener(OPSEC_STATUS_CHANGED_EVENT, onStatusChanged);
  }, []);

  async function toggle(next: boolean) {
    if (busy) return;
    setBusy(true);
    try {
      const updated = await api.setOpsecEnabled(next);
      setStatus(updated);
      notifyOpsecStatusChanged(updated.enabled);
      pushToast(
        t(updated.enabled ? 'settings.opsec_saved_on' : 'settings.opsec_saved_off'),
        'success'
      );
    } catch {
      pushToast(t('settings.opsec_save_failed'), 'error');
    } finally {
      setBusy(false);
    }
  }

  const noOpsecOperations = status?.operations.filter((op) => op.no_opsec) ?? [];

  return (
    <section data-testid="settings-pane-opsec" className="flex max-w-[652px] flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h2 className="flex min-h-7 items-center font-heading text-base font-semibold tracking-tight text-foreground">
          <ZhHeadingText>{t('settings.opsec_title')}</ZhHeadingText>
        </h2>
        <p className="text-xs leading-relaxed text-muted-foreground">{t('settings.opsec_desc')}</p>
      </div>

      {loading && !status && (
        <div className="flex flex-col gap-6">
          <Skeleton className="h-20 w-full rounded-lg" />
          <div className="flex flex-col gap-2">
            <Skeleton className="h-4 w-48" />
            <Skeleton className="h-64 w-full rounded-lg" />
          </div>
        </div>
      )}

      {!loading && !status && loadError && (
        <FailedState
          size="card"
          title={loadError.title}
          error={loadError}
          onRetry={() => void loadStatus(true)}
          retrying={loading}
        />
      )}

      {status && (
        <>
          <div className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-border/70 bg-muted/20 p-4">
            <div className="flex min-w-0 flex-col gap-1">
              <span className="text-xs font-semibold text-foreground">
                {t('settings.opsec_toggle_label')}
              </span>
              <p className="text-xs text-muted-foreground">
                {t(status.enabled ? 'settings.opsec_on_desc' : 'settings.opsec_off_desc')}
              </p>
            </div>
            <div className="flex items-center gap-2">
              <Badge variant={status.enabled ? 'default' : 'outline'}>
                {t(status.enabled ? 'opsec.status_enabled' : 'opsec.status_disabled')}
              </Badge>
              <Switch
                checked={status.enabled}
                onCheckedChange={(checked) => void toggle(checked)}
                disabled={busy}
                data-testid="opsec-mode-switch"
                aria-label={t('settings.opsec_toggle_label')}
              />
            </div>
          </div>

          <div className="flex flex-col gap-3">
            <div className="flex flex-col gap-1">
              <div className="flex items-center gap-2">
                <h3 className="text-sm font-semibold text-foreground">
                  {t('settings.opsec_list_title')}
                </h3>
                <Badge variant="outline" className="font-mono text-[10px] tabular-nums">
                  {noOpsecOperations.length}
                </Badge>
              </div>
              <p className="text-xs leading-relaxed text-muted-foreground">
                {t('settings.opsec_list_desc')}
              </p>
            </div>
            <HairlineList className="rounded-lg border border-border/70 bg-card">
              {noOpsecOperations.map((op) => {
                const labelKey = OPSEC_OPERATION_LABEL_KEYS[op.id];
                const warningKey = OPSEC_OPERATION_WARNING_KEYS[op.id];
                const label = labelKey ? t(labelKey) : op.title;
                const description = warningKey
                  ? t(warningKey)
                  : op.warning || t('opsec.op_warning_generic');
                return (
                  <HairlineListItem
                    key={op.id}
                    data-testid={`opsec-operation-${op.id}`}
                    className="flex flex-col gap-1 px-4 py-2"
                  >
                    <div className="flex flex-wrap items-baseline gap-2">
                      <span className="text-xs font-semibold text-foreground">{label}</span>
                      <code className="font-mono text-[11px] text-muted-foreground">{op.id}</code>
                    </div>
                    <p className="text-xs leading-relaxed text-muted-foreground">{description}</p>
                  </HairlineListItem>
                );
              })}
            </HairlineList>
          </div>
        </>
      )}
    </section>
  );
}
