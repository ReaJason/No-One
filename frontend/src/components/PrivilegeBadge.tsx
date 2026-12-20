import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { ShieldAlertIcon, ShieldCheckIcon, ShieldIcon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { useI18n } from '@/lib/i18n';
import type { PrivilegeStatus, PrivilegeView } from '@/types';

interface PrivilegeBadgeProps {
  view?: Pick<PrivilegeView, 'status' | 'identity' | 'scope' | 'executor_kind'> | null;
  className?: string;
}

function badgeTone(status: PrivilegeStatus | undefined): string {
  switch (status) {
    case 'elevated':
      return 'border-status-ok/35 bg-status-ok/12 text-status-ok';
    case 'elevating':
      return 'border-status-warn/35 bg-status-warn/12 text-status-warn';
    case 'expired':
      return 'border-destructive/35 bg-destructive/10 text-destructive';
    default:
      return 'border-border/70 bg-muted/45 text-muted-foreground';
  }
}

export const PrivilegeBadge: React.FC<PrivilegeBadgeProps> = ({ view, className }) => {
  const { t } = useI18n();
  const status = view?.status;
  let label = t('priv.badge_unsupported');
  let icon = ShieldIcon;

  switch (status) {
    case 'none':
      label = t('priv.badge_none');
      break;
    case 'elevating':
      label = t('priv.badge_elevating');
      break;
    case 'elevated':
      if (view?.executor_kind === 'existing_root') {
        label = t('priv.badge_existing_root');
      } else if (view?.identity) {
        label = view.identity;
      } else {
        label = t('priv.badge_elevated');
      }
      icon = ShieldCheckIcon;
      break;
    case 'expired':
      label = t('priv.badge_expired');
      icon = ShieldAlertIcon;
      break;
    case 'unsupported':
      label = t('priv.badge_unsupported');
      break;
  }

  return (
    <span
      data-testid="privilege-badge"
      data-status={status ?? 'none'}
      className={cn(
        'inline-flex h-6 max-w-full items-center gap-2 rounded-md border px-2 text-[11px] font-medium',
        badgeTone(status),
        className
      )}
    >
      <HugeiconsIcon icon={icon} strokeWidth={2} className="size-3.5 shrink-0" />
      <span className="truncate">{label}</span>
    </span>
  );
};
