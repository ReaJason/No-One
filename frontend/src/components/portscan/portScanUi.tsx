import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Alert02Icon, AlertCircleIcon, InformationCircleIcon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { Badge } from '@/components/ui/badge';
import { Skeleton } from '@/components/ui/skeleton';
import type { I18nKey, TranslateFn } from '@/lib/i18n';
import {
  MAX_UDP_PAYLOAD_BYTES,
  MAX_UDP_PROBE_PORTS,
  type BuildPortScanEnhanceResult,
  type PortScanEnhanceErrorField,
} from '@/lib/portscan/portScanEnhanced';
import type { RiskPortLevel } from '@/types';

export const RISK_LABEL_KEY = {
  critical: 'portscan.risk_critical',
  high: 'portscan.risk_high',
  medium: 'portscan.risk_medium',
  info: 'portscan.risk_info',
} as const satisfies Record<RiskPortLevel, I18nKey>;

export const CATEGORY_LABEL_KEY: Record<string, I18nKey> = {
  remote_access: 'portscan.cat_remote_access',
  file_sharing: 'portscan.cat_file_sharing',
  database: 'portscan.cat_database',
  middleware: 'portscan.cat_middleware',
  container: 'portscan.cat_container',
  directory: 'portscan.cat_directory',
  web: 'portscan.cat_web',
  custom: 'portscan.cat_custom',
};

export const RISK_SORT_WEIGHT = {
  critical: 0,
  high: 1,
  medium: 2,
  info: 3,
} as const satisfies Record<RiskPortLevel, number>;

export function riskBadgeClass(level: RiskPortLevel): string {
  switch (level) {
    case 'critical':
      return 'border-destructive/30 bg-destructive/10 text-destructive';
    case 'high':
      return 'border-status-warn/35 bg-status-warn/10 text-status-warn';
    case 'medium':
      return 'border-status-info/30 bg-status-info/10 text-status-info';
    default:
      return 'border-border bg-muted/60 text-muted-foreground';
  }
}

export function RiskLevelIcon({ level }: { level: RiskPortLevel }) {
  switch (level) {
    case 'critical':
      return (
        <HugeiconsIcon icon={Alert02Icon} strokeWidth={2.2} aria-hidden="true" className="size-3" />
      );
    case 'high':
      return (
        <HugeiconsIcon
          icon={AlertCircleIcon}
          strokeWidth={2.2}
          aria-hidden="true"
          className="size-3"
        />
      );
    case 'medium':
      return (
        <HugeiconsIcon
          icon={InformationCircleIcon}
          strokeWidth={2.2}
          aria-hidden="true"
          className="size-3"
        />
      );
    default:
      return <span className="size-2 rounded-full bg-muted-foreground/70" aria-hidden="true" />;
  }
}

export function RiskLevelBadge({
  level,
  t,
  className,
}: {
  level: RiskPortLevel;
  t: TranslateFn;
  className?: string;
}) {
  return (
    <Badge
      variant="outline"
      className={cn(
        'inline-flex items-center gap-1 text-2xs font-medium',
        riskBadgeClass(level),
        className
      )}
    >
      <RiskLevelIcon level={level} />
      <span>{t(RISK_LABEL_KEY[level])}</span>
    </Badge>
  );
}

export function PortScanSkeleton() {
  return (
    <div
      className="flex min-h-0 flex-1 flex-col gap-3 overflow-hidden"
      data-testid="portscan-skeleton"
    >
      <div className="relative grid shrink-0 grid-cols-2 overflow-hidden rounded-lg sm:grid-cols-5">
        <div
          aria-hidden="true"
          className="pointer-events-none absolute inset-0 z-10 grid grid-cols-2 sm:grid-cols-5"
        >
          <span className="border-e border-b border-border/60 sm:border-b-0" />
          <span className="border-b border-border/60 sm:border-e sm:border-b-0" />
          <span className="border-e border-b border-border/60 sm:border-b-0" />
          <span className="border-b border-border/60 sm:border-e sm:border-b-0" />
        </div>
        <Skeleton className="h-9 w-full rounded-none bg-background" />
        <Skeleton className="h-9 w-full rounded-none bg-background" />
        <Skeleton className="h-9 w-full rounded-none bg-background" />
        <Skeleton className="h-9 w-full rounded-none bg-background" />
        <Skeleton className="col-span-2 h-9 w-full rounded-none bg-background sm:col-span-1" />
      </div>
      <div className="flex min-h-0 flex-1 flex-col gap-2 py-3">
        <Skeleton className="h-7 w-full rounded-md" />
        <Skeleton className="min-h-0 w-full flex-1 rounded-lg" />
      </div>
    </div>
  );
}

export const ENHANCE_ERROR_FIELD_KEY: Record<PortScanEnhanceErrorField, I18nKey> = {
  banner_timeout_ms: 'portscan.enh_field_banner_timeout_ms',
  banner_max_bytes: 'portscan.enh_field_banner_max_bytes',
  udp_timeout_ms: 'portscan.enh_field_udp_timeout_ms',
  udp_max_bytes: 'portscan.enh_field_udp_max_bytes',
  enhanced_budget_ms: 'portscan.enh_field_enhanced_budget_ms',
};

export function formatPortScanEnhanceError(
  result: BuildPortScanEnhanceResult,
  t: TranslateFn
): string | null {
  if (result.ok) return null;
  switch (result.errorCode) {
    case 'invalid_udp_ports':
      return t('portscan.enh_error_invalid_udp_ports', { token: result.invalidToken ?? '' });
    case 'too_many_udp_ports':
      return t('portscan.enh_error_too_many_udp_ports', { max: MAX_UDP_PROBE_PORTS });
    case 'invalid_udp_payload':
      return t('portscan.enh_error_invalid_udp_payload');
    case 'udp_payload_too_large':
      return t('portscan.enh_error_udp_payload_too_large', { max: MAX_UDP_PAYLOAD_BYTES });
    case 'udp_payload_requires_ports':
      return t('portscan.enh_error_udp_payload_requires_ports');
    case 'invalid_parameter': {
      if (!result.invalidField) {
        return t('portscan.enh_error_invalid_parameter_generic');
      }
      return t('portscan.enh_error_invalid_parameter', {
        field: t(ENHANCE_ERROR_FIELD_KEY[result.invalidField]),
      });
    }
  }
}
