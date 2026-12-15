import React from 'react';
import { cn } from 'cn';

import { useI18n } from '@/lib/i18n';

export interface DonutMetric {
  label: string;
  used: number;
  total: number;
  usagePercent: string;
  strokeColor: string;
  testId: string;
}

export interface MemoryChartsProps {
  primary: DonutMetric;
  secondary?: DonutMetric | null;
}

const MemoryDonut: React.FC<Readonly<DonutMetric & { compact?: boolean }>> = ({
  label,
  used,
  total,
  usagePercent,
  strokeColor,
  testId,
  compact = false,
}) => {
  const { t } = useI18n();
  const usedRatio = total > 0 ? Math.max(0, Math.min(1, used / total)) : 0;
  const hasPercent = usagePercent !== '-';
  const displayPercent = hasPercent ? `${usagePercent}%` : '—';
  const accessibleLabel = hasPercent
    ? t('diag.memory_usage_aria', { label, pct: usagePercent })
    : `${label}: —`;

  return (
    <div className="flex flex-col items-center gap-1">
      <div className={cn('relative', compact ? 'size-20' : 'size-24')}>
        <svg
          viewBox="0 0 96 96"
          className="size-full -rotate-90"
          role="img"
          aria-label={accessibleLabel}
        >
          <circle
            cx="48"
            cy="48"
            r="37.5"
            fill="none"
            strokeWidth="12"
            className="stroke-muted"
          />
          <circle
            data-testid={testId}
            cx="48"
            cy="48"
            r="37.5"
            pathLength={100}
            fill="none"
            strokeWidth="12"
            strokeDasharray={`${usedRatio * 100} 100`}
            style={{ stroke: strokeColor }}
          />
        </svg>
        <div className="pointer-events-none absolute inset-0 flex items-center justify-center">
          <span className="font-mono text-xs font-semibold tabular-nums text-foreground">{displayPercent}</span>
        </div>
      </div>
      <span className="text-[11px] font-medium text-muted-foreground">
        {label}
      </span>
    </div>
  );
};

export const MemoryCharts: React.FC<Readonly<MemoryChartsProps>> = ({ primary, secondary }) => {
  return (
    <div className="flex shrink-0 flex-col items-center justify-center gap-3">
      <MemoryDonut {...primary} compact={Boolean(secondary)} />
      {secondary ? <MemoryDonut {...secondary} compact /> : null}
    </div>
  );
};
