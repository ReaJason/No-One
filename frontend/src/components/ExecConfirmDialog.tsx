import React, { useId, useState } from 'react';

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
import { Field, FieldLabel } from '@/components/ui/field';

export interface ExecConfirmState {
  title: string;
  description: string;
  requireCheckboxLabel?: string;
  destructive?: boolean;
  onConfirm: () => Promise<void> | void;
}

export interface ExecConfirmDialogProps {
  state: ExecConfirmState | null;
  busy?: boolean;
  onClose: () => void;
  dialogTestId: string;
  checkboxTestId: string;
  checkboxId?: string;
  proceedTestId: string;
  cancelLabel: string;
  confirmLabel: string;
  buttonSize?: React.ComponentProps<typeof AlertDialogAction>['size'];
  warningSlot?: React.ReactNode;
}

export const ExecConfirmDialog: React.FC<ExecConfirmDialogProps> = ({
  state,
  busy = false,
  onClose,
  dialogTestId,
  checkboxTestId,
  checkboxId,
  proceedTestId,
  cancelLabel,
  confirmLabel,
  buttonSize,
  warningSlot,
}) => {
  const generatedCheckboxId = useId();
  const resolvedCheckboxId = checkboxId ?? generatedCheckboxId;
  const [checkedState, setCheckedState] = useState<{
    state: ExecConfirmState | null;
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
      <AlertDialogContent data-testid={dialogTestId}>
        <AlertDialogHeader>
          <AlertDialogTitle>{state?.title}</AlertDialogTitle>
          <AlertDialogDescription>{state?.description}</AlertDialogDescription>
        </AlertDialogHeader>
        {warningSlot}
        {state?.requireCheckboxLabel && (
          <Field
            orientation="horizontal"
            className="items-start rounded-md border border-destructive/40 bg-destructive/10 p-3"
          >
            <Checkbox
              id={resolvedCheckboxId}
              data-testid={checkboxTestId}
              checked={checked}
              onCheckedChange={(v) => setCheckedState({ state, checked: v })}
            />
            <FieldLabel
              htmlFor={resolvedCheckboxId}
              className="cursor-pointer text-xs font-normal leading-snug text-foreground"
            >
              {state.requireCheckboxLabel}
            </FieldLabel>
          </Field>
        )}
        <AlertDialogFooter>
          <AlertDialogCancel size={buttonSize} disabled={busy}>
            {cancelLabel}
          </AlertDialogCancel>
          <AlertDialogAction
            size={buttonSize}
            data-testid={proceedTestId}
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
            {confirmLabel}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
};
