import React from 'react';

import { TransferSettingsFields } from '@/components/file-manager/TransferSettingsFields';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { ScrollArea } from '@/components/ui/scroll-area';
import { pushToast } from '@/components/ui/toast';
import { useI18n } from '@/lib/i18n';
import { isDefaultTransferSettings } from '@/lib/transferSettings';
import type { FileTransferSettings } from '@/types';

interface Props {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  settings: FileTransferSettings;
  onChange: (patch: Partial<FileTransferSettings>) => void;
  onReset: () => void;
  activeCarrier?: string;
  siteScopeEnabled?: boolean;
  onToggleSiteScope?: (enabled: boolean) => void;
  payloadSplitBytes?: number;
}

export const TransferSettingsDialog: React.FC<Props> = ({
  open,
  onOpenChange,
  settings,
  onChange,
  onReset,
  activeCarrier,
  siteScopeEnabled = false,
  onToggleSiteScope,
  payloadSplitBytes = 0,
}) => {
  const { t } = useI18n();
  const atDefaults = isDefaultTransferSettings(settings);

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-2xl" data-testid="fs-transfer-settings-modal">
        <DialogHeader>
          <DialogTitle>{t('fm.transfer_settings_title')}</DialogTitle>
          <DialogDescription>{t('fm.transfer_settings_desc')}</DialogDescription>
        </DialogHeader>
        <ScrollArea className="max-h-[70vh]" viewportClassName="pr-4">
          <TransferSettingsFields
            settings={settings}
            onChange={onChange}
            idPrefix="fm-xfer"
            activeCarrier={activeCarrier}
            siteScopeEnabled={siteScopeEnabled}
            onToggleSiteScope={onToggleSiteScope}
            payloadSplitBytes={payloadSplitBytes}
          />
        </ScrollArea>
        <DialogFooter className="sm:justify-between">
          <Button
            type="button"
            variant="ghost"
            size="sm"
            data-testid="fm-xfer-reset-btn"
            disabled={atDefaults}
            onClick={() => {
              onReset();
              pushToast(t('xfer.toast_settings_reset'), 'info');
            }}
          >
            {t('xfer.settings_reset')}
          </Button>
          <Button
            type="button"
            size="sm"
            data-testid="fm-xfer-done-btn"
            onClick={() => onOpenChange(false)}
          >
            {t('common.close')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
};
