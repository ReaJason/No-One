import React from 'react';

import { ExecConfirmDialog, type ExecConfirmState } from '@/components/ExecConfirmDialog';
import { useI18n } from '@/lib/i18n';

export type JavaExecConfirmState = ExecConfirmState;

interface Props {
  state: JavaExecConfirmState | null;
  busy?: boolean;
  onClose: () => void;
}

export const JavaExecConfirmDialog: React.FC<Props> = ({ state, busy = false, onClose }) => {
  const { t } = useI18n();

  return (
    <ExecConfirmDialog
      state={state}
      busy={busy}
      onClose={onClose}
      dialogTestId="java-exec-confirm-dialog"
      checkboxTestId="java-exec-confirm-checkbox"
      proceedTestId="java-exec-confirm-proceed"
      cancelLabel={t('je.confirm_cancel')}
      confirmLabel={t('je.confirm_proceed')}
    />
  );
};
