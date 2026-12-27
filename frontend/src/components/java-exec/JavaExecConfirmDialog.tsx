import React, { useState } from 'react';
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
import { Checkbox } from '@/components/ui/checkbox';
import { useI18n } from '@/lib/i18n';

export interface JavaExecConfirmState {
  title: string;
  description: string;
  requireCheckboxLabel?: string;
  destructive?: boolean;
  onConfirm: () => Promise<void> | void;
}

interface Props {
  state: JavaExecConfirmState | null;
  busy?: boolean;
  onClose: () => void;
}

export const JavaExecConfirmDialog: React.FC<Props> = ({ state, busy = false, onClose }) => {
  const { t } = useI18n();
  const [checkedState, setCheckedState] = useState<{
    state: JavaExecConfirmState | null;
    checked: boolean;
  }>({ state, checked: false });
  const checked = checkedState.state === state ? checkedState.checked : false;

  const handleOpenChange = (open: boolean) => {
    if (!open && !busy) {
      setCheckedState({ state, checked: false });
      onClose();
    }
  };

  const handleConfirm = async () => {
    if (!state) return;
    if (state.requireCheckboxLabel && !checked) return;
    try {
      await state.onConfirm();
    } finally {
      setCheckedState({ state, checked: false });
      onClose();
    }
  };

  return (
    <AlertDialog open={Boolean(state)} onOpenChange={handleOpenChange}>
      <AlertDialogContent data-testid="java-exec-confirm-dialog">
        <AlertDialogHeader>
          <AlertDialogTitle>{state?.title}</AlertDialogTitle>
          <AlertDialogDescription>{state?.description}</AlertDialogDescription>
        </AlertDialogHeader>
        {state?.requireCheckboxLabel && (
          <label className="flex cursor-pointer items-start gap-2 rounded-md border border-destructive/40 bg-destructive/10 p-3 text-xs text-foreground">
            <Checkbox
              data-testid="java-exec-confirm-checkbox"
              checked={checked}
              onCheckedChange={(v) => setCheckedState({ state, checked: v })}
            />
            <span>{state.requireCheckboxLabel}</span>
          </label>
        )}
        <AlertDialogFooter>
          <AlertDialogCancel disabled={busy}>{t('je.confirm_cancel')}</AlertDialogCancel>
          <AlertDialogAction
            data-testid="java-exec-confirm-proceed"
            disabled={busy || Boolean(state?.requireCheckboxLabel && !checked)}
            className={
              state?.destructive
                ? 'bg-destructive text-destructive-foreground hover:bg-destructive/90'
                : undefined
            }
            onClick={(e) => {
              e.preventDefault();
              void handleConfirm();
            }}
          >
            {t('je.confirm_proceed')}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
};
