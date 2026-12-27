import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Alert02Icon } from '@hugeicons/core-free-icons';

import { ExecConfirmDialog, type ExecConfirmState } from '@/components/ExecConfirmDialog';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { useI18n } from '@/lib/i18n';
import { OPSEC_OPERATION_LABEL_KEYS, OPSEC_OPERATION_WARNING_KEYS } from '@/lib/opsec';

export interface DotNetExecConfirmState extends ExecConfirmState {
  opsecOperation?: string;
}

interface Props {
  state: DotNetExecConfirmState | null;
  busy?: boolean;
  onClose: () => void;
}

export const DotNetExecConfirmDialog: React.FC<Props> = ({ state, busy = false, onClose }) => {
  const { t } = useI18n();

  const opsecOp = state?.opsecOperation;
  const opsecLabelKey = opsecOp ? OPSEC_OPERATION_LABEL_KEYS[opsecOp] : undefined;
  const opsecWarningKey = opsecOp ? OPSEC_OPERATION_WARNING_KEYS[opsecOp] : undefined;

  return (
    <ExecConfirmDialog
      state={state}
      busy={busy}
      onClose={onClose}
      dialogTestId="dotnet-exec-confirm-dialog"
      checkboxTestId="dotnet-exec-confirm-checkbox"
      checkboxId="dotnet-exec-confirm-ack"
      proceedTestId="dotnet-exec-confirm-proceed"
      cancelLabel={t('de.confirm_cancel')}
      confirmLabel={t('de.confirm_proceed')}
      buttonSize="sm"
      warningSlot={
        opsecWarningKey ? (
          <Alert variant="warning" data-testid="dotnet-exec-confirm-opsec-warning">
            <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} />
            {opsecLabelKey && <AlertTitle>{t(opsecLabelKey)}</AlertTitle>}
            <AlertDescription>{t(opsecWarningKey)}</AlertDescription>
          </Alert>
        ) : undefined
      }
    />
  );
};
