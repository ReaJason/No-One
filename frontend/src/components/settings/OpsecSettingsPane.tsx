import React, { useEffect, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Alert02Icon } from '@hugeicons/core-free-icons';

import { api, formatErrorHint } from '@/api';
import { Badge } from '@/components/ui/badge';
import { Spinner } from '@/components/ui/spinner';
import { Switch } from '@/components/ui/switch';
import { pushToast } from '@/components/ui/toast';
import { useI18n } from '@/lib/i18n';
import { OPSEC_OPERATION_LABEL_KEYS, OPSEC_STATUS_CHANGED_EVENT } from '@/lib/opsec';
import type { OpsecStatus } from '@/types';

export function OpsecSettingsPane(): React.JSX.Element {
  const { t } = useI18n();
  const [status, setStatus] = useState<OpsecStatus | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    let active = true;
    void (async () => {
      try {
        const next = await api.getOpsecStatus();
        if (active) setStatus(next);
      } catch (err) {
        if (active) setError(formatErrorHint(err));
      }
    })();
    return () => {
      active = false;
    };
  }, []);

  async function toggle(next: boolean) {
    if (busy) return;
    setBusy(true);
    setError('');
    try {
      const updated = await api.setOpsecEnabled(next);
      setStatus(updated);
      window.dispatchEvent(
        new CustomEvent(OPSEC_STATUS_CHANGED_EVENT, { detail: { enabled: updated.enabled } })
      );
      pushToast(
        t(updated.enabled ? 'settings.opsec_saved_on' : 'settings.opsec_saved_off'),
        'success'
      );
    } catch (err) {
      setError(formatErrorHint(err));
      pushToast(t('settings.opsec_save_failed'), 'error');
    } finally {
      setBusy(false);
    }
  }

  const noOpsecOperations = status?.operations.filter((op) => op.no_opsec) ?? [];

  return (
    <section data-testid="settings-pane-opsec" className="flex max-w-[652px] flex-col gap-6">
      <div className="flex flex-col gap-1">
        <h2 className="font-heading text-base font-semibold tracking-tight text-foreground">
          {t('settings.opsec_title')}
        </h2>
        <p className="text-xs leading-relaxed text-muted-foreground">{t('settings.opsec_desc')}</p>
      </div>

      {!status && !error && (
        <div className="flex items-center gap-2 text-xs text-muted-foreground">
          <Spinner className="size-3" />
          {t('settings.opsec_loading')}
        </div>
      )}
      {error && (
        <div className="rounded-md border border-destructive/40 bg-destructive/10 p-3 text-xs text-destructive">
          {t('settings.opsec_load_failed')}: {error}
        </div>
      )}

      {status && (
        <>
          <div className="flex flex-col gap-2 rounded-lg border border-border/70 bg-muted/20 p-4">
            <div className="flex flex-wrap items-center justify-between gap-3">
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
          </div>

          <div className="flex flex-col gap-2">
            <div className="flex flex-col gap-1">
              <h3 className="text-sm font-semibold text-foreground">
                {t('settings.opsec_list_title')}
              </h3>
              <p className="text-xs leading-relaxed text-muted-foreground">
                {t('settings.opsec_list_desc')}
              </p>
            </div>
            <div className="flex flex-col gap-2">
              {noOpsecOperations.map((op) => {
                const labelKey = OPSEC_OPERATION_LABEL_KEYS[op.id];
                return (
                  <div
                    key={op.id}
                    data-testid={`opsec-operation-${op.id}`}
                    className="flex items-start gap-2 rounded-md border border-border/70 bg-card p-2"
                  >
                    <HugeiconsIcon
                      icon={Alert02Icon}
                      strokeWidth={2}
                      className="mt-0 size-3.5 shrink-0 text-status-warn"
                    />
                    <div className="flex min-w-0 flex-1 flex-col gap-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="text-xs font-semibold text-foreground">
                          {labelKey ? t(labelKey) : op.title}
                        </span>
                        <Badge variant="destructive">{t('opsec.no_opsec_badge')}</Badge>
                        <code className="font-mono text-[10px] text-muted-foreground">{op.id}</code>
                      </div>
                      <span className="text-xs text-muted-foreground">
                        {t('opsec.op_warning_generic')}
                      </span>
                    </div>
                  </div>
                );
              })}
            </div>
          </div>
        </>
      )}
    </section>
  );
}
