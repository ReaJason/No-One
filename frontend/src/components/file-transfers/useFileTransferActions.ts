import { useCallback, useRef } from 'react';

import { joinRemotePath } from '@/components/file-manager/pathUtils';
import { pushToast } from '@/components/ui/toast';
import { usePendingAction, usePendingItemActions } from '@/hooks/usePendingAction';
import type { SiteTransfersController, UploadQueueItem } from '@/hooks/useSiteTransfers';
import type { TranslateFn } from '@/lib/i18n';
import type { FileTransferTask } from '@/types';

import type { TransferDialogState, TransferUiAction } from './transferDialogReducer';

interface UseFileTransferActionsParams {
  transfers: SiteTransfersController;
  readyForTransfers: boolean;
  retryableFailedTasks: FileTransferTask[];
  selectedFinishedIds: string[];
  dialog: TransferDialogState;
  dispatch: React.Dispatch<TransferUiAction>;
  setSelectedTaskIds: React.Dispatch<React.SetStateAction<Set<string>>>;
  t: TranslateFn;
}

export function useFileTransferActions({
  transfers,
  readyForTransfers,
  retryableFailedTasks,
  selectedFinishedIds,
  dialog,
  dispatch,
  setSelectedTaskIds,
  t,
}: UseFileTransferActionsParams) {
  const retryFailedBatchAction = usePendingAction();
  const submitUploadAction = usePendingAction();
  const submitDownloadAction = usePendingAction();
  const deleteTaskAction = usePendingAction();
  const deleteSelectedAction = usePendingAction();
  const clearFinishedAction = usePendingAction();
  const cancelTaskActions = usePendingItemActions();
  const retryTaskActions = usePendingItemActions();
  const conflictHandledRef = useRef(false);

  const handleRetrySingleTask = useCallback(
    async (taskId: string, useCurrentSettings = true, restart = false) => {
      if (!readyForTransfers) return;
      await retryTaskActions.run(taskId, () =>
        transfers.retryTask(taskId, useCurrentSettings, restart)
      );
    },
    [readyForTransfers, retryTaskActions, transfers]
  );

  const handleRetryAllFailed = useCallback(async () => {
    if (!readyForTransfers || retryableFailedTasks.length === 0) return;
    await retryFailedBatchAction.run(async () => {
      let succeededCount = 0;
      for (const task of retryableFailedTasks) {
        const ok = await transfers.retryTask(task.id, true, false);
        if (ok) succeededCount++;
      }
      if (succeededCount > 0) {
        pushToast(t('xfer.retry_failed_started', { count: succeededCount }), 'info');
      }
    });
  }, [readyForTransfers, retryFailedBatchAction, retryableFailedTasks, t, transfers]);

  const handleDeleteSingleTask = useCallback(async () => {
    if (dialog.kind !== 'delete-task') return;
    const targetId = dialog.task.id;
    await deleteTaskAction.run(async () => {
      const ok = await transfers.deleteTask(targetId);
      if (ok) {
        dispatch({ type: 'CLOSE_DIALOG', expectedKind: 'delete-task' });
      }
    });
  }, [deleteTaskAction, dialog, dispatch, transfers]);

  const handleDeleteSelected = useCallback(async () => {
    if (selectedFinishedIds.length === 0) return;
    await deleteSelectedAction.run(async () => {
      const targetIds = [...selectedFinishedIds];
      const deletedIds: string[] = [];
      for (const id of targetIds) {
        const ok = await transfers.deleteTask(id);
        if (ok) deletedIds.push(id);
      }
      if (deletedIds.length > 0) {
        setSelectedTaskIds((prev) => {
          const next = new Set(prev);
          for (const id of deletedIds) next.delete(id);
          return next;
        });
        pushToast(t('xfer.toast_removed_selected', { count: deletedIds.length }), 'success');
      }
      if (deletedIds.length === targetIds.length) {
        dispatch({ type: 'CLOSE_DIALOG', expectedKind: 'delete-selected' });
      }
    });
  }, [deleteSelectedAction, dispatch, selectedFinishedIds, setSelectedTaskIds, t, transfers]);

  const handleClearFinished = useCallback(async () => {
    await clearFinishedAction.run(async () => {
      const ok = await transfers.clearFinished();
      if (ok) {
        setSelectedTaskIds(new Set());
        dispatch({ type: 'CLOSE_DIALOG', expectedKind: 'clear-finished' });
      }
    });
  }, [clearFinishedAction, dispatch, setSelectedTaskIds, transfers]);

  const queueUploadItems = useCallback(
    async (items: UploadQueueItem[]): Promise<{ handled: boolean; hadConflict: boolean }> => {
      if (items.length === 0) return { handled: false, hadConflict: false };
      let hadConflict = false;
      const created = await submitUploadAction.run(() =>
        transfers.enqueueUploads(items, {
          onConflict: (conflict) => {
            hadConflict = true;
            conflictHandledRef.current = false;
            dispatch({ type: 'OPEN_UPLOAD_CONFLICT', conflict });
          },
        })
      );
      return { handled: (created?.length ?? 0) > 0 || hadConflict, hadConflict };
    },
    [dispatch, submitUploadAction, transfers]
  );

  const handleSubmitUpload = useCallback(
    async (e: React.FormEvent) => {
      e.preventDefault();
      if (dialog.kind !== 'upload') return;
      const dir = dialog.targetDir.trim();
      if (!dir || dialog.files.length === 0) return;
      const items: UploadQueueItem[] = dialog.files.map((file) => ({
        remotePath: joinRemotePath(dir, file.name),
        file,
        overwrite: dialog.overwrite,
      }));
      const { handled, hadConflict } = await queueUploadItems(items);
      if (handled && !hadConflict) {
        dispatch({ type: 'CLOSE_DIALOG', expectedKind: 'upload' });
      }
    },
    [dialog, dispatch, queueUploadItems]
  );

  const handleSubmitDownload = useCallback(
    async (e: React.FormEvent) => {
      e.preventDefault();
      if (dialog.kind !== 'download') return;
      const remotePath = dialog.remotePath.trim();
      if (!remotePath) return;
      await submitDownloadAction.run(async () => {
        const task = await transfers.enqueueDownload({
          remotePath,
          destination: dialog.destination,
          saveAs: dialog.saveAs.trim() || undefined,
        });
        if (task) {
          dispatch({ type: 'CLOSE_DIALOG', expectedKind: 'download' });
        }
      });
    },
    [dialog, dispatch, submitDownloadAction, transfers]
  );

  return {
    retryingFailedBatch: retryFailedBatchAction.pending,
    submittingUpload: submitUploadAction.pending,
    submittingDownload: submitDownloadAction.pending,
    deletingTask: deleteTaskAction.pending,
    deletingSelected: deleteSelectedAction.pending,
    clearingFinished: clearFinishedAction.pending,
    cancelTaskActions,
    retryTaskActions,
    conflictHandledRef,
    handleRetrySingleTask,
    handleRetryAllFailed,
    handleDeleteSingleTask,
    handleDeleteSelected,
    handleClearFinished,
    queueUploadItems,
    handleSubmitUpload,
    handleSubmitDownload,
  };
}
