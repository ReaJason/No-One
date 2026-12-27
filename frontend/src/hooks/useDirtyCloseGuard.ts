import { useCallback, useEffect, useState } from 'react';

import { resolveDirtyCloseDecision } from '@/lib/asyncPrimitives';

export interface UseDirtyCloseGuardOptions {
  isDirty: boolean;
  busy?: boolean;
  onClose: () => void;
}

export interface DirtyCloseGuardController {
  confirmOpen: boolean;
  setConfirmOpen: (open: boolean) => void;
  requestClose: () => void;
  handleOpenChange: (nextOpen: boolean) => void;
  confirmDiscard: () => void;
  keepEditing: () => void;
}

export function useDirtyCloseGuard({
  isDirty,
  busy = false,
  onClose,
}: UseDirtyCloseGuardOptions): DirtyCloseGuardController {
  const [confirmOpen, setConfirmOpen] = useState(false);

  useEffect(() => {
    if (!isDirty && confirmOpen) {
      setConfirmOpen(false);
    }
  }, [isDirty, confirmOpen]);

  const requestClose = useCallback(() => {
    const decision = resolveDirtyCloseDecision({ isDirty, busy });
    if (decision === 'block') {
      return;
    }
    if (decision === 'confirm') {
      setConfirmOpen(true);
      return;
    }
    setConfirmOpen(false);
    onClose();
  }, [busy, isDirty, onClose]);

  const handleOpenChange = useCallback(
    (nextOpen: boolean) => {
      if (nextOpen) return;
      requestClose();
    },
    [requestClose]
  );

  const confirmDiscard = useCallback(() => {
    if (busy) return;
    setConfirmOpen(false);
    onClose();
  }, [busy, onClose]);

  const keepEditing = useCallback(() => {
    setConfirmOpen(false);
  }, []);

  return {
    confirmOpen,
    setConfirmOpen,
    requestClose,
    handleOpenChange,
    confirmDiscard,
    keepEditing,
  };
}
