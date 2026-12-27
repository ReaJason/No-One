import React, { useEffect, useState } from 'react';

import { Progress } from '@/components/ui/progress';
import { Spinner } from '@/components/ui/spinner';
import { useI18n } from '@/lib/i18n';
import {
  PROBE_ELAPSED_TICK_MS,
  formatProbeElapsedSeconds,
  shouldShowSlowProbeHint,
} from '@/lib/probeElapsed';

interface ProbeElapsedIndicatorProps {
  siteName: string;
  endpoint: string;
  proxyDisplay?: string;
}

export const ProbeElapsedIndicator: React.FC<ProbeElapsedIndicatorProps> = ({
  siteName,
  endpoint,
  proxyDisplay,
}) => {
  const { t } = useI18n();
  const [elapsedMs, setElapsedMs] = useState(0);

  useEffect(() => {
    const started = Date.now();
    const id = window.setInterval(() => {
      setElapsedMs(Date.now() - started);
    }, PROBE_ELAPSED_TICK_MS);
    return () => window.clearInterval(id);
  }, []);

  return (
    <>
      <div className="flex items-baseline justify-between gap-3">
        <div className="flex min-w-0 flex-col gap-1">
          <div className="flex items-center gap-2 font-heading text-base font-semibold text-foreground">
            <Spinner className="size-4 text-primary" />
            {t('ws.connecting_to', { name: siteName })}
          </div>
          <div className="font-mono text-xs wrap-anywhere text-muted-foreground">{endpoint}</div>
        </div>
        <span className="shrink-0 font-mono text-xs tabular-nums text-muted-foreground">
          {formatProbeElapsedSeconds(elapsedMs)}
        </span>
      </div>

      <Progress
        value={null}
        indicatorClassName="w-1/3 animate-pulse motion-reduce:animate-none"
        aria-label={t('ws.connecting')}
      />

      <div className="flex flex-col gap-1 text-xs">
        <div className="font-medium text-foreground">
          {proxyDisplay
            ? t('ws.probing_status_proxy', { proxy: proxyDisplay })
            : t('ws.probing_status')}
        </div>
        {shouldShowSlowProbeHint(elapsedMs) && (
          <div className="text-muted-foreground">{t('ws.probing_slow_hint')}</div>
        )}
      </div>
    </>
  );
};
