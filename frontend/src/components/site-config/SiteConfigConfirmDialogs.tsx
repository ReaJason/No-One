import React from 'react';

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog';
import { useI18n } from '@/lib/i18n';

interface Props {
  rotateConfirmOpen: boolean;
  onRotateConfirmOpenChange: (open: boolean) => void;
  onConfirmRotateKey: () => void;
  discardConfirmOpen: boolean;
  onDiscardConfirmOpenChange: (open: boolean) => void;
  onConfirmDiscard: () => void;
}

export const SiteConfigConfirmDialogs: React.FC<Props> = ({
  rotateConfirmOpen,
  onRotateConfirmOpenChange,
  onConfirmRotateKey,
  discardConfirmOpen,
  onDiscardConfirmOpenChange,
  onConfirmDiscard,
}) => {
  const { t } = useI18n();

  return (
    <>
      <AlertDialog open={rotateConfirmOpen} onOpenChange={onRotateConfirmOpenChange}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('modal.rotate_key_title')}</AlertDialogTitle>
            <AlertDialogDescription>{t('modal.rotate_key_desc')}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction variant="destructive" onClick={onConfirmRotateKey}>
              {t('modal.rotate_key_confirm')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog open={discardConfirmOpen} onOpenChange={onDiscardConfirmOpenChange}>
        <AlertDialogContent data-testid="site-config-unsaved-modal">
          <AlertDialogHeader>
            <AlertDialogTitle>{t('modal.unsaved_title')}</AlertDialogTitle>
            <AlertDialogDescription>{t('modal.unsaved_desc')}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel data-testid="site-config-keep-btn">
              {t('modal.unsaved_keep')}
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              data-testid="site-config-discard-btn"
              onClick={onConfirmDiscard}
            >
              {t('modal.unsaved_discard')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
};
