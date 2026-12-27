import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  ArrowDataTransferVerticalIcon,
  Database01Icon,
  Wifi01Icon,
} from '@hugeicons/core-free-icons';

import { fmtSize } from '@/components/file-manager/pathUtils';
import { Alert, AlertAction, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Progress } from '@/components/ui/progress';
import { Spinner } from '@/components/ui/spinner';
import { useSiteTransferSelector, type SiteTransfersController } from '@/hooks/useSiteTransfers';
import { useI18n } from '@/lib/i18n';
import { formatRelativeTime } from '@/lib/time';
import { formatTransferSpeed } from '@/lib/transferSettings';
import type { FileTransferTask } from '@/types';

interface Props {
  offlineCachedMode: boolean;
  cachedAt: string | null;
  onReconnect?: () => void;
  transfers?: SiteTransfersController;
  onOpenTransfers?: () => void;
}

interface BannerTransferSlice {
  activeCount: number;
  lead: FileTransferTask | null;
}

function selectBannerTransferSlice(state: {
  transfers: FileTransferTask[];
  summary: { active: number };
}): BannerTransferSlice {
  const activeCount = state.summary.active;
  if (activeCount <= 0) {
    return { activeCount: 0, lead: null };
  }
  let lead: FileTransferTask | null = null;
  for (let i = 0; i < state.transfers.length; i++) {
    const item = state.transfers[i];
    if (item.status === 'running') {
      lead = item;
      break;
    }
    if (!lead && item.status === 'queued') {
      lead = item;
    }
  }
  return { activeCount, lead };
}

function areBannerSlicesEqual(a: BannerTransferSlice, b: BannerTransferSlice): boolean {
  return a.activeCount === b.activeCount && a.lead === b.lead;
}

export const TransferStatusBanner: React.FC<Props> = ({
  offlineCachedMode,
  cachedAt,
  onReconnect,
  transfers,
  onOpenTransfers,
}) => {
  const { t, locale } = useI18n();
  const { activeCount, lead } = useSiteTransferSelector(
    transfers,
    selectBannerTransferSlice,
    areBannerSlicesEqual
  );
  const pct =
    lead && lead.total_bytes > 0
      ? Math.min(100, Math.round((lead.transferred_bytes / lead.total_bytes) * 100))
      : lead && lead.total_chunks > 0
        ? Math.min(100, Math.round((lead.completed_chunks / lead.total_chunks) * 100))
        : 0;

  return (
    <>
      {offlineCachedMode && (
        <Alert className="border-status-warn/40 bg-status-warn/5" data-testid="fs-cached-notice">
          <HugeiconsIcon icon={Database01Icon} strokeWidth={2} className="text-status-warn" />
          <AlertDescription>
            {t('fm.cached_view')}
            {cachedAt ? ` · ${formatRelativeTime(cachedAt, locale)}` : ''}
          </AlertDescription>
          {onReconnect && (
            <AlertAction>
              <Button size="xs" onClick={onReconnect}>
                <HugeiconsIcon icon={Wifi01Icon} strokeWidth={2} data-icon="inline-start" />
                {t('ws.reconnect')}
              </Button>
            </AlertAction>
          )}
        </Alert>
      )}

      {lead && activeCount > 0 && (
        <Alert
          data-testid="fs-transfer-active-banner"
          className="border-primary/30 bg-primary/5 py-2"
        >
          <Spinner className="size-4 text-primary" />
          <AlertDescription className="flex w-full flex-col gap-2">
            <span className="truncate font-mono text-xs">
              {activeCount === 1
                ? t('fm.banner_active_single', {
                    action:
                      lead.direction === 'upload'
                        ? t('fm.banner_action_upload')
                        : t('fm.banner_action_download'),
                    name: lead.file_name,
                    pct,
                    transferred: fmtSize(lead.transferred_bytes, false),
                    total: lead.total_bytes > 0 ? fmtSize(lead.total_bytes, false) : '…',
                    chunks:
                      lead.total_chunks > 0
                        ? `${lead.completed_chunks}/${lead.total_chunks}`
                        : String(lead.completed_chunks),
                    speed: formatTransferSpeed(lead.speed_bytes_per_sec),
                  })
                : t('fm.banner_active_many', {
                    active: activeCount,
                    name: lead.file_name,
                    pct,
                    speed: formatTransferSpeed(lead.speed_bytes_per_sec),
                  })}
            </span>
            <Progress value={pct} aria-label={t('nav.transfers')} />
          </AlertDescription>
          <AlertAction>
            <div className="flex items-center gap-2">
              {onOpenTransfers && (
                <Button
                  type="button"
                  size="xs"
                  variant="secondary"
                  data-testid="fs-banner-manage-transfers-btn"
                  onClick={onOpenTransfers}
                >
                  <HugeiconsIcon
                    icon={ArrowDataTransferVerticalIcon}
                    strokeWidth={2}
                    data-icon="inline-start"
                  />
                  {t('fm.banner_manage_btn')}
                </Button>
              )}
              {activeCount === 1 && transfers && (
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  data-testid="fs-cancel-upload-btn"
                  onClick={() => void transfers.cancelTask(lead.id)}
                >
                  {t('fm.banner_cancel_btn')}
                </Button>
              )}
            </div>
          </AlertAction>
        </Alert>
      )}
    </>
  );
};
