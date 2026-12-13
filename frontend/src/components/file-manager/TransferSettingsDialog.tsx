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
import { useI18n } from '@/lib/i18n';
import type { FileTransferSettings } from '@/types';

interface Props {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  settings: FileTransferSettings;
  onChange: (patch: Partial<FileTransferSettings>) => void;
  onReset: () => void;
}

export const TransferSettingsDialog: React.FC<Props> = ({
  open,
  onOpenChange,
  settings,
  onChange,
  onReset,
}) => {
  const { t } = useI18n();

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg" data-testid="fs-transfer-settings-modal">
        <DialogHeader>
          <DialogTitle>{t('fm.transfer_settings_title')}</DialogTitle>
          <DialogDescription>{t('fm.transfer_settings_desc')}</DialogDescription>
        </DialogHeader>
        <TransferSettingsFields settings={settings} onChange={onChange} idPrefix="fm-xfer" />
        <DialogFooter className="sm:justify-between">
          <Button
            type="button"
            variant="ghost"
            size="sm"
            data-testid="fm-xfer-reset-btn"
            onClick={onReset}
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
