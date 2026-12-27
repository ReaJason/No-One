import React, { useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Alert02Icon } from '@hugeicons/core-free-icons';

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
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
import { useI18n } from '@/lib/i18n';
import { OPSEC_OPERATION_LABEL_KEYS, OPSEC_OPERATION_WARNING_KEYS } from '@/lib/opsec';

export interface DotNetExecConfirmState {
  title: string;
  description: string;
  opsecOperation?: string;
  requireCheckboxLabel?: string;
  destructive?: boolean;
  onConfirm: () => Promise<void> | void;
}

interface Props {
  state: DotNetExecConfirmState | null;
  busy?: boolean;
  onClose: () => void;
}

export const DotNetExecConfirmDialog: React.FC<Props> = ({ state, busy = false, onClose }) => {
  const { t } = useI18n();
  const [checkedState, setCheckedState] = useState<{
    state: DotNetExecConfirmState | null;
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

  const opsecOp = state?.opsecOperation;
  const opsecLabelKey = opsecOp ? OPSEC_OPERATION_LABEL_KEYS[opsecOp] : undefined;
  const opsecWarningKey = opsecOp ? OPSEC_OPERATION_WARNING_KEYS[opsecOp] : undefined;

  return (
    <AlertDialog open={Boolean(state)} onOpenChange={handleOpenChange}>
      <AlertDialogContent data-testid="dotnet-exec-confirm-dialog">
        <AlertDialogHeader>
          <AlertDialogTitle>{state?.title}</AlertDialogTitle>
          <AlertDialogDescription>{state?.description}</AlertDialogDescription>
        </AlertDialogHeader>
        {opsecWarningKey && (
          <Alert variant="warning" data-testid="dotnet-exec-confirm-opsec-warning">
            <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} />
            {opsecLabelKey && <AlertTitle>{t(opsecLabelKey)}</AlertTitle>}
            <AlertDescription>{t(opsecWarningKey)}</AlertDescription>
          </Alert>
        )}
        {state?.requireCheckboxLabel && (
          <Field
            orientation="horizontal"
            className="items-start rounded-md border border-destructive/40 bg-destructive/10 p-3"
          >
            <Checkbox
              id="dotnet-exec-confirm-ack"
              data-testid="dotnet-exec-confirm-checkbox"
              checked={checked}
              onCheckedChange={(v) => setCheckedState({ state, checked: v })}
            />
            <FieldLabel
              htmlFor="dotnet-exec-confirm-ack"
              className="cursor-pointer text-xs font-normal leading-snug text-foreground"
            >
              {state.requireCheckboxLabel}
            </FieldLabel>
          </Field>
        )}
        <AlertDialogFooter>
          <AlertDialogCancel size="sm" disabled={busy}>
            {t('de.confirm_cancel')}
          </AlertDialogCancel>
          <AlertDialogAction
            size="sm"
            data-testid="dotnet-exec-confirm-proceed"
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
            {t('de.confirm_proceed')}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
};
