import React from 'react';

import { SidebarMenuBadge } from '@/components/ui/sidebar';
import {
  areTransferBadgeCountsEqual,
  selectTransferBadgeCounts,
  useSiteTransferSelector,
  type SiteTransfersController,
} from '@/hooks/useSiteTransfers';
import { useI18n } from '@/lib/i18n';

interface FilesNavTransferBadgeProps {
  transfers: SiteTransfersController;
}

export const FilesNavTransferBadge: React.FC<FilesNavTransferBadgeProps> = ({ transfers }) => {
  const { t } = useI18n();
  const { active, failed, pendingBrowserExportCount } = useSiteTransferSelector(
    transfers,
    selectTransferBadgeCounts,
    areTransferBadgeCountsEqual
  );

  const badgeCount = active > 0 ? active : failed > 0 ? failed : pendingBrowserExportCount;
  if (badgeCount <= 0) {
    return null;
  }

  let label = t('ws.badge_transfers_export', { count: badgeCount });
  let badgeClass = 'bg-status-warn/15 font-semibold text-status-warn';
  if (failed > 0) {
    label = t('ws.badge_transfers_failed', { count: badgeCount });
    badgeClass = 'bg-destructive/15 font-semibold text-destructive';
  } else if (active > 0) {
    label = t('ws.badge_transfers_active', { count: badgeCount });
    badgeClass = 'bg-primary/15 font-semibold text-primary';
  }

  return (
    <SidebarMenuBadge
      aria-label={label}
      data-testid="site-nav-files-transfers-badge"
      className={badgeClass}
    >
      {badgeCount}
    </SidebarMenuBadge>
  );
};
