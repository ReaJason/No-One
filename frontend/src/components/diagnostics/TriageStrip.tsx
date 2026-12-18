import React, { memo, useMemo } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Alert02Icon, AlertCircleIcon, InformationCircleIcon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import {
  extractTriageSignals,
  type SysInfoSnapshotData,
  type TriageSignal,
} from '@/components/diagnostics/formatters';
import { useI18n, type TranslateFn } from '@/lib/i18n';

function formatSignalLabel(signal: TriageSignal, t: TranslateFn): string {
  switch (signal.kind) {
    case 'privileged':
      return t('diag.triage_privileged', { detail: signal.detail });
    case 'deadlock':
      return t('diag.triage_deadlock', { detail: signal.detail });
    case 'memory_pressure':
      return t('diag.triage_memory', { detail: signal.detail });
    case 'disk_pressure':
      return t('diag.triage_disk', { detail: signal.detail });
    case 'probe_warnings':
      return t('diag.triage_probe_warnings', {
        count: signal.count ?? 1,
        detail: signal.detail,
      });
    case 'proxy':
      return t('diag.triage_proxy', { detail: signal.detail });
    case 'sandbox_restrictions':
      return t('diag.triage_sandbox', {
        count: signal.count ?? 1,
        detail: signal.detail,
      });
  }
}

export const TriageStrip = memo(function TriageStrip({ data }: { data: SysInfoSnapshotData }) {
  const { t } = useI18n();
  const signals = useMemo(() => extractTriageSignals(data), [data]);

  if (signals.length === 0) return null;

  const hasDanger = signals.some((s) => s.severity === 'danger');
  const hasWarn = signals.some((s) => s.severity === 'warn');

  return (
    <section
      aria-label={t('diag.triage_title')}
      data-testid="diag-triage-strip"
      className={cn(
        'flex flex-col gap-2 rounded-lg border px-4 py-3',
        hasDanger
          ? 'border-destructive/35 bg-destructive/5'
          : hasWarn
            ? 'border-status-warn/35 bg-status-warn/5'
            : 'border-border/70 bg-card/50'
      )}
    >
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        {signals.map((signal) => {
          const Icon =
            signal.severity === 'danger'
              ? AlertCircleIcon
              : signal.severity === 'warn'
                ? Alert02Icon
                : InformationCircleIcon;
          const toneClass =
            signal.severity === 'danger'
              ? 'text-destructive'
              : signal.severity === 'warn'
                ? 'text-status-warn'
                : 'text-foreground';
          return (
            <div key={signal.id} className="flex min-w-0 items-center gap-2 text-xs">
              <HugeiconsIcon
                icon={Icon}
                strokeWidth={2}
                className={cn('size-3.5 shrink-0', toneClass)}
                aria-hidden="true"
              />
              <span className={cn('min-w-0 wrap-anywhere', toneClass)}>
                {formatSignalLabel(signal, t)}
              </span>
            </div>
          );
        })}
      </div>
    </section>
  );
});
