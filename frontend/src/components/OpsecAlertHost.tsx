import React, { useEffect, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Alert02Icon, Cancel01Icon } from '@hugeicons/core-free-icons';

import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { useI18n } from '@/lib/i18n';
import {
  OPSEC_OPERATION_LABEL_KEYS,
  OPSEC_OPERATION_WARNING_KEYS,
  OPSEC_WARNING_EVENT,
  type OpsecWarningDetail,
} from '@/lib/opsec';

/** Global explicit NO OPSEC warning host. API responses carrying the backend
 * X-NoOne-OPSEC header dispatch an event that is rendered here. */
export function OpsecAlertHost(): React.JSX.Element | null {
  const { t } = useI18n();
  const [warning, setWarning] = useState<OpsecWarningDetail | null>(null);
  const [nonce, setNonce] = useState(0);

  useEffect(() => {
    const onWarning = (event: Event) => {
      const detail = (event as CustomEvent<OpsecWarningDetail>).detail;
      if (!detail?.operation) return;
      setWarning({ operation: detail.operation });
      setNonce((n) => n + 1);
    };
    window.addEventListener(OPSEC_WARNING_EVENT, onWarning);
    return () => window.removeEventListener(OPSEC_WARNING_EVENT, onWarning);
  }, []);

  useEffect(() => {
    if (!warning) return;
    const timer = window.setTimeout(() => setWarning(null), 6000);
    return () => window.clearTimeout(timer);
  }, [warning, nonce]);

  if (!warning) return null;
  const labelKey = OPSEC_OPERATION_LABEL_KEYS[warning.operation];
  const warningKey = OPSEC_OPERATION_WARNING_KEYS[warning.operation];
  const label = labelKey ? t(labelKey) : warning.operation;
  const body = warningKey
    ? t('opsec.warning_body_detail', { operation: label, detail: t(warningKey) })
    : t('opsec.warning_body', { operation: label });
  return (
    <div
      key={nonce}
      role="alert"
      aria-live="assertive"
      data-testid="opsec-no-opsec-alert"
      className="fixed right-4 bottom-12 z-[120] flex w-[min(92vw,28rem)] items-start gap-3 rounded-lg border border-status-warn bg-card p-3 shadow-lg"
    >
      <HugeiconsIcon
        icon={Alert02Icon}
        strokeWidth={2}
        className="mt-0 size-5 shrink-0 text-status-warn"
      />
      <div className="flex min-w-0 flex-1 flex-col gap-1">
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-sm font-semibold text-foreground">{t('opsec.warning_title')}</span>
          <Badge variant="destructive">{t('opsec.no_opsec_badge')}</Badge>
        </div>
        <p className="text-xs leading-relaxed text-muted-foreground">{body}</p>
      </div>
      <Button
        size="icon-sm"
        variant="ghost"
        aria-label={t('opsec.warning_dismiss')}
        data-testid="opsec-alert-dismiss"
        onClick={() => setWarning(null)}
      >
        <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} />
      </Button>
    </div>
  );
}
