import React, { useRef } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Alert02Icon, Cancel01Icon, Upload01Icon } from '@hugeicons/core-free-icons';

import { MAX_ASYNC_UPLOAD_BYTES } from '@/api';
import {
  fmtSize,
  getParentRemotePath,
  getRemoteBaseName,
} from '@/components/file-manager/pathUtils';
import { TransferSettingsFields } from '@/components/file-manager/TransferSettingsFields';
import { Alert, AlertDescription } from '@/components/ui/alert';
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
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Field, FieldGroup, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { RadioGroup, RadioOption } from '@/components/ui/radio-group';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Spinner } from '@/components/ui/spinner';
import { Switch } from '@/components/ui/switch';
import { pushToast } from '@/components/ui/toast';
import type { UploadQueueItem } from '@/hooks/useSiteTransfers';
import { useI18n } from '@/lib/i18n';
import { estimateChunkCountRange } from '@/lib/transferSettings';
import type { FileTransferSettings } from '@/types';

import type { TransferDialogState, TransferUiAction } from './transferDialogReducer';

interface TransferDialogsProps {
  dialog: TransferDialogState;
  dispatch: React.Dispatch<TransferUiAction>;
  activeSettings: FileTransferSettings;
  activeCarrier?: string;
  payloadSplitBytes?: number;
  selectedFinishedCount: number;
  finishedCount: number;
  submittingUpload: boolean;
  submittingDownload: boolean;
  deletingTask: boolean;
  deletingSelected: boolean;
  clearingFinished: boolean;
  conflictHandledRef: React.RefObject<boolean>;
  onSubmitUpload: (e: React.FormEvent) => Promise<void>;
  onSubmitDownload: (e: React.FormEvent) => Promise<void>;
  onDeleteSingleTask: () => Promise<void>;
  onDeleteSelected: () => Promise<void>;
  onClearFinished: () => Promise<void>;
  onQueueUploadItems: (
    items: UploadQueueItem[]
  ) => Promise<{ handled: boolean; hadConflict: boolean }>;
}

export const TransferDialogs: React.FC<TransferDialogsProps> = ({
  dialog,
  dispatch,
  activeSettings,
  activeCarrier,
  payloadSplitBytes = 0,
  selectedFinishedCount,
  finishedCount,
  submittingUpload,
  submittingDownload,
  deletingTask,
  deletingSelected,
  clearingFinished,
  conflictHandledRef,
  onSubmitUpload,
  onSubmitDownload,
  onDeleteSingleTask,
  onDeleteSelected,
  onClearFinished,
  onQueueUploadItems,
}) => {
  const { t } = useI18n();
  const dialogUploadInputRef = useRef<HTMLInputElement | null>(null);

  const uploadState = dialog.kind === 'upload' ? dialog : null;
  const downloadState = dialog.kind === 'download' ? dialog : null;
  const deleteTarget = dialog.kind === 'delete-task' ? dialog.task : null;
  const uploadConflict = dialog.kind === 'upload-conflict' ? dialog.conflict : null;
  const conflictRemotePath = uploadConflict?.item.remotePath || '';
  const uploadEffectiveSettings = uploadState?.overrideEnabled
    ? uploadState.overrideSettings
    : activeSettings;
  const uploadTotalBytes = (uploadState?.files ?? []).reduce((sum, f) => sum + f.size, 0);
  const uploadEst =
    (uploadState?.files.length ?? 0) > 0
      ? estimateChunkCountRange(uploadTotalBytes, uploadEffectiveSettings, payloadSplitBytes)
      : null;

  return (
    <>
      {/* Queue Async Upload Dialog */}
      <Dialog
        open={Boolean(uploadState)}
        onOpenChange={(open) => {
          if (!open) dispatch({ type: 'CLOSE_DIALOG', expectedKind: 'upload' });
        }}
      >
        <DialogContent className="sm:max-w-2xl" data-testid="xfer-upload-modal">
          <DialogHeader>
            <DialogTitle>{t('xfer.upload_dialog_title')}</DialogTitle>
          </DialogHeader>
          <form onSubmit={(e) => void onSubmitUpload(e)} className="flex flex-col gap-4">
            <ScrollArea className="max-h-[68vh]" viewportClassName="pr-4">
              <FieldGroup>
                <Field>
                  <FieldLabel htmlFor="xfer-upload-dir-input">
                    {t('xfer.upload_remote_dir')}
                  </FieldLabel>
                  <Input
                    id="xfer-upload-dir-input"
                    size="sm"
                    className="font-mono"
                    data-testid="xfer-upload-dir-input"
                    value={uploadState?.targetDir ?? ''}
                    onChange={(e) =>
                      dispatch({ type: 'SET_UPLOAD_TARGET_DIR', value: e.target.value })
                    }
                    placeholder={t('xfer.upload_remote_dir_placeholder')}
                    required
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="xfer-upload-file-input">
                    {t('xfer.upload_pick_files')}
                  </FieldLabel>
                  <div className="flex items-center gap-2">
                    <Button
                      type="button"
                      size="sm"
                      variant="outline"
                      data-testid="xfer-upload-pick-btn"
                      onClick={() => dialogUploadInputRef.current?.click()}
                    >
                      <HugeiconsIcon icon={Upload01Icon} strokeWidth={2} data-icon="inline-start" />
                      {(uploadState?.files.length ?? 0) > 0
                        ? t('xfer.add_more_files')
                        : t('xfer.upload_pick_files')}
                    </Button>
                    <span className="text-xs text-muted-foreground">
                      {(uploadState?.files.length ?? 0) > 0
                        ? t('xfer.upload_selected_files', { count: uploadState?.files.length ?? 0 })
                        : t('common.none')}
                    </span>
                    <input
                      id="xfer-upload-file-input"
                      ref={dialogUploadInputRef}
                      type="file"
                      multiple
                      data-testid="xfer-upload-file-input"
                      className="hidden"
                      onChange={(e) => {
                        const picked = Array.from(e.target.files || []);
                        const valid: File[] = [];
                        const rejected: string[] = [];
                        for (const file of picked) {
                          if (file.size > MAX_ASYNC_UPLOAD_BYTES) {
                            rejected.push(file.name);
                            continue;
                          }
                          valid.push(file);
                        }
                        dispatch({ type: 'MERGE_UPLOAD_FILES', valid, rejected });
                        e.target.value = '';
                      }}
                    />
                  </div>
                  {(uploadState?.rejectedNames.length ?? 0) > 0 && (
                    <Alert
                      variant="destructive"
                      className="mt-2"
                      data-testid="xfer-upload-rejected-alert"
                    >
                      <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} />
                      <AlertDescription>
                        {t('fm.toast_upload_too_large', {
                          name: (uploadState?.rejectedNames ?? []).join(', '),
                        })}
                      </AlertDescription>
                    </Alert>
                  )}
                  {(uploadState?.files.length ?? 0) > 0 && (
                    <ScrollArea className="mt-1 max-h-32" variant="menu">
                      <div className="flex flex-wrap gap-1" data-testid="xfer-upload-file-list">
                        {(uploadState?.files ?? []).map((f, idx) => (
                          <Badge
                            key={`${f.name}-${f.size}-${f.lastModified}-${idx}`}
                            variant="secondary"
                            className="max-w-full gap-1 pe-1 font-mono text-2xs"
                            title={`${f.name} (${fmtSize(f.size, false)})`}
                          >
                            <span className="truncate">{f.name}</span>
                            <span className="shrink-0">({fmtSize(f.size, false)})</span>
                            <button
                              type="button"
                              aria-label={t('xfer.remove_file')}
                              data-testid={`xfer-upload-remove-${idx}`}
                              onClick={() => dispatch({ type: 'REMOVE_UPLOAD_FILE', index: idx })}
                              className="inline-flex size-4 shrink-0 cursor-pointer items-center justify-center rounded-sm text-muted-foreground hover:bg-muted hover:text-destructive focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
                            >
                              <HugeiconsIcon
                                icon={Cancel01Icon}
                                strokeWidth={2}
                                className="size-3"
                              />
                            </button>
                          </Badge>
                        ))}
                      </div>
                    </ScrollArea>
                  )}
                  {uploadEst && (
                    <div className="mt-1 flex items-center gap-2">
                      <Badge
                        variant="outline"
                        className="font-mono text-2xs tabular-nums"
                        data-testid="xfer-upload-est-chunks"
                      >
                        {uploadEst.minChunks === uploadEst.maxChunks
                          ? t('xfer.est_chunks_fixed', { count: uploadEst.minChunks })
                          : t('xfer.est_chunks_range', {
                              min: uploadEst.minChunks,
                              max: uploadEst.maxChunks,
                            })}
                      </Badge>
                    </div>
                  )}
                </Field>
                <Field>
                  <div className="flex items-center gap-2">
                    <Checkbox
                      id="xfer-upload-overwrite-check"
                      data-testid="xfer-upload-overwrite-check"
                      checked={uploadState?.overwrite ?? false}
                      onCheckedChange={(checked) =>
                        dispatch({ type: 'SET_UPLOAD_OVERWRITE', value: checked })
                      }
                    />
                    <FieldLabel htmlFor="xfer-upload-overwrite-check" className="font-normal">
                      {t('xfer.upload_overwrite_label')}
                    </FieldLabel>
                  </div>
                  {uploadState?.overwrite && (
                    <p
                      className="text-2xs text-status-warn"
                      data-testid="xfer-upload-overwrite-warn"
                    >
                      {t('xfer.upload_overwrite_warn')}
                    </p>
                  )}
                </Field>
                <div className="flex flex-col gap-2 rounded-md border bg-muted/20 p-3">
                  <div className="flex items-center justify-between gap-2">
                    <FieldLabel
                      htmlFor="xfer-upload-override-toggle"
                      className="cursor-pointer text-xs font-medium"
                    >
                      {t('xfer.per_task_override_label')}
                    </FieldLabel>
                    <Switch
                      id="xfer-upload-override-toggle"
                      data-testid="xfer-upload-override-toggle"
                      checked={uploadState?.overrideEnabled ?? false}
                      onCheckedChange={(checked) =>
                        dispatch({ type: 'SET_DIALOG_OVERRIDE_ENABLED', value: checked })
                      }
                    />
                  </div>
                  {uploadState?.overrideEnabled && (
                    <div className="border-t pt-3">
                      <TransferSettingsFields
                        settings={uploadState.overrideSettings}
                        onChange={(patch) =>
                          dispatch({ type: 'PATCH_DIALOG_OVERRIDE_SETTINGS', patch })
                        }
                        idPrefix="xfer-task-up"
                        activeCarrier={activeCarrier}
                        payloadSplitBytes={payloadSplitBytes}
                        hideConcurrency
                      />
                    </div>
                  )}
                </div>
              </FieldGroup>
            </ScrollArea>
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => dispatch({ type: 'CLOSE_DIALOG', expectedKind: 'upload' })}
              >
                {t('common.cancel')}
              </Button>
              <Button
                type="submit"
                size="sm"
                data-testid="xfer-upload-submit-btn"
                disabled={
                  submittingUpload ||
                  (uploadState?.files.length ?? 0) === 0 ||
                  !(uploadState?.targetDir ?? '').trim()
                }
              >
                {submittingUpload && <Spinner data-icon="inline-start" />}
                {t('xfer.upload_submit')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Queue Async Download Dialog */}
      <Dialog
        open={Boolean(downloadState)}
        onOpenChange={(open) => {
          if (!open) dispatch({ type: 'CLOSE_DIALOG', expectedKind: 'download' });
        }}
      >
        <DialogContent className="sm:max-w-2xl" data-testid="xfer-download-modal">
          <DialogHeader>
            <DialogTitle>{t('xfer.download_dialog_title')}</DialogTitle>
          </DialogHeader>
          <form onSubmit={(e) => void onSubmitDownload(e)} className="flex flex-col gap-4">
            <ScrollArea className="max-h-[68vh]" viewportClassName="pr-4">
              <FieldGroup>
                <Field>
                  <FieldLabel htmlFor="xfer-download-path-input">
                    {t('xfer.download_remote_path')}
                  </FieldLabel>
                  <Input
                    id="xfer-download-path-input"
                    size="sm"
                    className="font-mono"
                    data-testid="xfer-download-path-input"
                    value={downloadState?.remotePath ?? ''}
                    onChange={(e) =>
                      dispatch({ type: 'SET_DOWNLOAD_REMOTE_PATH', value: e.target.value })
                    }
                    placeholder={t('xfer.download_remote_path_placeholder')}
                    required
                  />
                </Field>
                <Field>
                  <FieldLabel id="xfer-download-dest-label">
                    {t('xfer.download_destination')}
                  </FieldLabel>
                  <RadioGroup
                    aria-labelledby="xfer-download-dest-label"
                    data-testid="xfer-download-dest-select"
                    value={downloadState?.destination ?? 'workspace'}
                    onValueChange={(val) =>
                      dispatch({
                        type: 'SET_DOWNLOAD_DESTINATION',
                        value: val === 'browser' ? 'browser' : 'workspace',
                      })
                    }
                  >
                    <RadioOption
                      value="workspace"
                      testId="xfer-download-dest-workspace"
                      label={t('xfer.dest_workspace')}
                      description={t('xfer.download_dest_workspace_desc')}
                    />
                    <RadioOption
                      value="browser"
                      testId="xfer-download-dest-browser"
                      label={t('xfer.dest_browser')}
                      description={t('xfer.download_dest_browser_desc')}
                    />
                  </RadioGroup>
                </Field>
                <Field>
                  <FieldLabel htmlFor="xfer-download-saveas-input">
                    {t('xfer.download_save_as')}
                  </FieldLabel>
                  <Input
                    id="xfer-download-saveas-input"
                    size="sm"
                    className="font-mono"
                    data-testid="xfer-download-saveas-input"
                    value={downloadState?.saveAs ?? ''}
                    onChange={(e) =>
                      dispatch({ type: 'SET_DOWNLOAD_SAVE_AS', value: e.target.value })
                    }
                    placeholder={t('xfer.download_save_as_placeholder')}
                  />
                </Field>
                <div className="flex flex-col gap-2 rounded-md border bg-muted/20 p-3">
                  <div className="flex items-center justify-between gap-2">
                    <FieldLabel
                      htmlFor="xfer-download-override-toggle"
                      className="cursor-pointer text-xs font-medium"
                    >
                      {t('xfer.per_task_override_label')}
                    </FieldLabel>
                    <Switch
                      id="xfer-download-override-toggle"
                      data-testid="xfer-download-override-toggle"
                      checked={downloadState?.overrideEnabled ?? false}
                      onCheckedChange={(checked) =>
                        dispatch({ type: 'SET_DIALOG_OVERRIDE_ENABLED', value: checked })
                      }
                    />
                  </div>
                  {downloadState?.overrideEnabled && (
                    <div className="border-t pt-3">
                      <TransferSettingsFields
                        settings={downloadState.overrideSettings}
                        onChange={(patch) =>
                          dispatch({ type: 'PATCH_DIALOG_OVERRIDE_SETTINGS', patch })
                        }
                        idPrefix="xfer-task-dl"
                        activeCarrier={activeCarrier}
                        hideConcurrency
                      />
                    </div>
                  )}
                </div>
              </FieldGroup>
            </ScrollArea>
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => dispatch({ type: 'CLOSE_DIALOG', expectedKind: 'download' })}
              >
                {t('common.cancel')}
              </Button>
              <Button
                type="submit"
                size="sm"
                data-testid="xfer-download-submit-btn"
                disabled={submittingDownload || !(downloadState?.remotePath ?? '').trim()}
              >
                {submittingDownload && <Spinner data-icon="inline-start" />}
                {t('xfer.download_submit')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Delete Single Transfer Confirmation */}
      <AlertDialog
        open={Boolean(deleteTarget)}
        onOpenChange={(open) => {
          if (!open && !deletingTask) {
            dispatch({ type: 'CLOSE_DIALOG', expectedKind: 'delete-task' });
          }
        }}
      >
        <AlertDialogContent data-testid="xfer-delete-modal">
          <AlertDialogHeader>
            <AlertDialogTitle>{t('xfer.delete_title')}</AlertDialogTitle>
            <AlertDialogDescription>
              {t('xfer.delete_desc', { name: deleteTarget?.file_name || '' })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel
              disabled={deletingTask}
              onClick={() => dispatch({ type: 'CLOSE_DIALOG', expectedKind: 'delete-task' })}
            >
              {t('common.cancel')}
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={deletingTask}
              data-testid="xfer-confirm-delete-btn"
              onClick={() => void onDeleteSingleTask()}
            >
              {deletingTask && <Spinner data-icon="inline-start" />}
              {t('common.confirm_delete')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      {/* Delete Selected Transfers Confirmation */}
      <AlertDialog
        open={dialog.kind === 'delete-selected'}
        onOpenChange={(open) => {
          if (!open && !deletingSelected) {
            dispatch({ type: 'CLOSE_DIALOG', expectedKind: 'delete-selected' });
          }
        }}
      >
        <AlertDialogContent data-testid="xfer-delete-selected-modal">
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t('xfer.delete_selected_title', { count: selectedFinishedCount })}
            </AlertDialogTitle>
            <AlertDialogDescription>{t('xfer.delete_selected_desc')}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel
              disabled={deletingSelected}
              onClick={() => dispatch({ type: 'CLOSE_DIALOG', expectedKind: 'delete-selected' })}
            >
              {t('common.cancel')}
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={deletingSelected}
              data-testid="xfer-confirm-delete-selected-btn"
              onClick={() => void onDeleteSelected()}
            >
              {deletingSelected && <Spinner data-icon="inline-start" />}
              {t('common.confirm_delete')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      {/* Clear Finished Transfers Confirmation */}
      <AlertDialog
        open={dialog.kind === 'clear-finished'}
        onOpenChange={(open) => {
          if (!open && !clearingFinished) {
            dispatch({ type: 'CLOSE_DIALOG', expectedKind: 'clear-finished' });
          }
        }}
      >
        <AlertDialogContent data-testid="xfer-clear-finished-modal">
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t('xfer.clear_finished_title', { count: finishedCount })}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {t('xfer.clear_finished_desc', { count: finishedCount })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel
              disabled={clearingFinished}
              onClick={() => dispatch({ type: 'CLOSE_DIALOG', expectedKind: 'clear-finished' })}
            >
              {t('common.cancel')}
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={clearingFinished}
              data-testid="xfer-confirm-clear-finished-btn"
              onClick={() => void onClearFinished()}
            >
              {clearingFinished && <Spinner data-icon="inline-start" />}
              {t('xfer.clear_finished_btn')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      {/* Upload Overwrite Conflict Confirmation */}
      <AlertDialog
        open={Boolean(uploadConflict)}
        onOpenChange={(open) => {
          if (!open) {
            const remainingCount = conflictHandledRef.current
              ? 0
              : uploadConflict?.remaining.length || 0;
            conflictHandledRef.current = false;
            dispatch({ type: 'CLOSE_DIALOG', expectedKind: 'upload-conflict' });
            if (remainingCount > 0) {
              pushToast(
                t('xfer.toast_conflict_canceled_remaining', { count: remainingCount }),
                'info'
              );
            }
          }
        }}
      >
        <AlertDialogContent data-testid="xfer-overwrite-modal">
          <AlertDialogHeader>
            <AlertDialogTitle>{t('xfer.upload_conflict_title')}</AlertDialogTitle>
            <AlertDialogDescription>
              {t('xfer.upload_conflict_desc', {
                name: getRemoteBaseName(conflictRemotePath),
                dir: getParentRemotePath(conflictRemotePath),
              })}
            </AlertDialogDescription>
            {conflictRemotePath && (
              <code className="mt-2 block select-text break-all rounded-md border bg-muted/40 px-3 py-2 font-mono text-xs text-foreground">
                {conflictRemotePath}
              </code>
            )}
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel
              onClick={() => {
                const remainingCount = conflictHandledRef.current
                  ? 0
                  : uploadConflict?.remaining.length || 0;
                conflictHandledRef.current = true;
                dispatch({ type: 'CLOSE_DIALOG', expectedKind: 'upload-conflict' });
                if (remainingCount > 0) {
                  pushToast(
                    t('xfer.toast_conflict_canceled_remaining', { count: remainingCount }),
                    'info'
                  );
                }
              }}
            >
              {t('common.cancel')}
            </AlertDialogCancel>
            {uploadConflict && uploadConflict.remaining.length > 0 && (
              <Button
                type="button"
                variant="outline"
                size="sm"
                data-testid="xfer-skip-overwrite-btn"
                onClick={() => {
                  const remaining = uploadConflict.remaining;
                  conflictHandledRef.current = true;
                  dispatch({ type: 'CLOSE_DIALOG', expectedKind: 'upload-conflict' });
                  void onQueueUploadItems(remaining);
                }}
              >
                {t('xfer.upload_conflict_skip')}
              </Button>
            )}
            <AlertDialogAction
              variant="destructive"
              data-testid="xfer-confirm-overwrite-btn"
              onClick={() => {
                const conflict = uploadConflict;
                conflictHandledRef.current = true;
                dispatch({ type: 'CLOSE_DIALOG', expectedKind: 'upload-conflict' });
                if (conflict) {
                  void onQueueUploadItems([
                    { ...conflict.item, overwrite: true, conflictPolicy: 'overwrite' },
                    ...conflict.remaining,
                  ]);
                }
              }}
            >
              {t('common.overwrite')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
};
