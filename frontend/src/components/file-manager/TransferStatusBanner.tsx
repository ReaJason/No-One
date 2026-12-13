import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Database01Icon,
  InformationCircleIcon,
  Wifi01Icon,
} from '@hugeicons/core-free-icons';

import { Alert, AlertAction, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Progress } from '@/components/ui/progress';
import { useI18n } from '@/lib/i18n';
import { formatRelativeTime } from '@/lib/time';

interface Props {
  offlineCachedMode: boolean;
  cachedAt: string | null;
  onReconnect?: () => void;
  uploadProgress: { text: string; pct: number } | null;
  onCancelUpload?: () => void;
}

export const TransferStatusBanner: React.FC<Props> = ({
  offlineCachedMode,
  cachedAt,
  onReconnect,
  uploadProgress,
  onCancelUpload,
}) => {
  const { t, locale } = useI18n();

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

      {uploadProgress && (
        <Alert data-testid="fs-upload-progress" className="py-2">
          <HugeiconsIcon icon={InformationCircleIcon} strokeWidth={2} />
          <AlertDescription className="flex w-full flex-col gap-1.5">
            <span>{uploadProgress.text}</span>
            <Progress value={uploadProgress.pct} aria-label={t('fm.upload')} />
          </AlertDescription>
          {onCancelUpload && (
            <AlertAction>
              <Button
                type="button"
                size="xs"
                variant="outline"
                data-testid="fs-cancel-upload-btn"
                onClick={onCancelUpload}
              >
                {t('fm.cancel_upload')}
              </Button>
            </AlertAction>
          )}
        </Alert>
      )}
    </>
  );
};
