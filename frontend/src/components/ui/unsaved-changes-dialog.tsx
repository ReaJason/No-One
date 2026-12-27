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

export interface UnsavedChangesDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onConfirmDiscard: () => void;
  contentTestId?: string;
  keepTestId?: string;
  discardTestId?: string;
}

export const UnsavedChangesDialog: React.FC<UnsavedChangesDialogProps> = ({
  open,
  onOpenChange,
  onConfirmDiscard,
  contentTestId = 'unsaved-changes-dialog',
  keepTestId = 'unsaved-changes-keep-btn',
  discardTestId = 'unsaved-changes-discard-btn',
}) => {
  const { t } = useI18n();

  return (
    <AlertDialog open={open} onOpenChange={onOpenChange}>
      <AlertDialogContent data-testid={contentTestId}>
        <AlertDialogHeader>
          <AlertDialogTitle>{t('modal.unsaved_title')}</AlertDialogTitle>
          <AlertDialogDescription>{t('modal.unsaved_desc')}</AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel data-testid={keepTestId}>{t('modal.unsaved_keep')}</AlertDialogCancel>
          <AlertDialogAction
            variant="destructive"
            data-testid={discardTestId}
            onClick={onConfirmDiscard}
          >
            {t('modal.unsaved_discard')}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
};
