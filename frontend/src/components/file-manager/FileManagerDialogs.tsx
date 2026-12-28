import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { AlertCircleIcon } from '@hugeicons/core-free-icons';

import {
  hasParentTraversalSegment,
  isAbsoluteRemotePath,
  isPathOutsideDirectory,
  normalizeRemotePathPreview,
} from '@/components/file-manager/pathUtils';
import { Alert, AlertDescription } from '@/components/ui/alert';
import {
  ARCHIVE_PREFLIGHT_MESSAGE_KEYS,
  analyzeArchivePlan,
  hasBlockingArchiveIssue,
  type ArchivePreflightIssue,
} from '@/components/file-manager/archivePreflight';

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
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { Spinner } from '@/components/ui/spinner';
import { Textarea } from '@/components/ui/textarea';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { useI18n, type I18nKey } from '@/lib/i18n';
import type { FsEntry } from '@/types';

export interface OverwriteConfirmState {
  title: string;
  description: string;
  onConfirm: () => Promise<void>;
}

interface Props {
  busy: boolean;
  resolvedPath: string;
  activeFilePath?: string;

  mkdirModal: boolean;
  onMkdirModalChange: (open: boolean) => void;
  mkdirError?: string;
  mkdirPath: string;
  onMkdirPathChange: (val: string) => void;
  mkdirCreateParents: boolean;
  onMkdirCreateParentsChange: (val: boolean) => void;
  onMkdirSubmit: (e: React.FormEvent) => void;

  renameTarget: FsEntry | null;
  onCloseRename: () => void;
  renameError?: string;
  renameNewPath: string;
  onRenameNewPathChange: (val: string) => void;
  renameOverwrite: boolean;
  onRenameOverwriteChange: (val: boolean) => void;
  onRenameSubmit: (e: React.FormEvent) => void;

  copyTarget: FsEntry | null;
  onCloseCopy: () => void;
  copyError?: string;
  copyNewPath: string;
  onCopyNewPathChange: (val: string) => void;
  copyOverwrite: boolean;
  onCopyOverwriteChange: (val: boolean) => void;
  copyCreateParents: boolean;
  onCopyCreateParentsChange: (val: boolean) => void;
  copyRecursive: boolean;
  onCopyRecursiveChange: (val: boolean) => void;
  onCopySubmit: (e: React.FormEvent) => void;

  newFileModal: boolean;
  onNewFileModalChange: (open: boolean) => void;
  newFileError?: string;
  newFilePath: string;
  onNewFilePathChange: (val: string) => void;
  newFileContent: string;
  onNewFileContentChange: (val: string) => void;
  createParents: boolean;
  onCreateParentsChange: (val: boolean) => void;
  onCreateFileSubmit: (e: React.FormEvent) => void;

  pendingDiscardOpen: boolean;
  onKeepEditing: () => void;
  onDiscardChanges: () => void;

  overwriteConfirm: OverwriteConfirmState | null;
  onCloseOverwriteConfirm: () => void;

  deleteTarget: FsEntry | null;
  onCloseDeleteTarget: () => void;
  deleteError?: string;
  deleteRecursive: boolean;
  onDeleteRecursiveChange: (val: boolean) => void;
  onConfirmDelete: () => void;

  batchDeleteModal: boolean;
  onBatchDeleteModalChange: (open: boolean) => void;
  selectedEntries: FsEntry[];
  batchDeleteRecursive: boolean;
  onBatchDeleteRecursiveChange: (val: boolean) => void;
  onConfirmBatchDelete: () => void;

  archiveTargets: FsEntry[];
  onCloseArchive: () => void;
  archiveError?: string;
  archiveOutput: string;
  onArchiveOutputChange: (val: string) => void;
  archiveLevel: number;
  onArchiveLevelChange: (val: number) => void;
  archivePassword: string;
  onArchivePasswordChange: (val: string) => void;
  archiveIncludeRoot: boolean;
  onArchiveIncludeRootChange: (val: boolean) => void;
  archiveOverwrite: boolean;
  onArchiveOverwriteChange: (val: boolean) => void;
  onArchiveSubmit: (e: React.FormEvent) => void;
}

export const FileManagerDialogs: React.FC<Props> = ({
  busy,
  resolvedPath,
  activeFilePath,
  mkdirModal,
  onMkdirModalChange,
  mkdirError,
  mkdirPath,
  onMkdirPathChange,
  mkdirCreateParents,
  onMkdirCreateParentsChange,
  onMkdirSubmit,
  renameTarget,
  onCloseRename,
  renameError,
  renameNewPath,
  onRenameNewPathChange,
  renameOverwrite,
  onRenameOverwriteChange,
  onRenameSubmit,
  copyTarget,
  onCloseCopy,
  copyError,
  copyNewPath,
  onCopyNewPathChange,
  copyOverwrite,
  onCopyOverwriteChange,
  copyCreateParents,
  onCopyCreateParentsChange,
  copyRecursive,
  onCopyRecursiveChange,
  onCopySubmit,
  newFileModal,
  onNewFileModalChange,
  newFileError,
  newFilePath,
  onNewFilePathChange,
  newFileContent,
  onNewFileContentChange,
  createParents,
  onCreateParentsChange,
  onCreateFileSubmit,
  pendingDiscardOpen,
  onKeepEditing,
  onDiscardChanges,
  overwriteConfirm,
  onCloseOverwriteConfirm,
  deleteTarget,
  onCloseDeleteTarget,
  deleteError,
  deleteRecursive,
  onDeleteRecursiveChange,
  onConfirmDelete,
  batchDeleteModal,
  onBatchDeleteModalChange,
  selectedEntries,
  batchDeleteRecursive,
  onBatchDeleteRecursiveChange,
  onConfirmBatchDelete,
  archiveTargets,
  onCloseArchive,
  archiveError,
  archiveOutput,
  onArchiveOutputChange,
  archiveLevel,
  onArchiveLevelChange,
  archivePassword,
  onArchivePasswordChange,
  archiveIncludeRoot,
  onArchiveIncludeRootChange,
  archiveOverwrite,
  onArchiveOverwriteChange,
  onArchiveSubmit,
}) => {
  const { t } = useI18n();
  const showBusySpinner = useDelayedLoading(busy);
  const [mkdirCrossDirConfirmed, setMkdirCrossDirConfirmed] = React.useState(false);
  const [newFileCrossDirConfirmed, setNewFileCrossDirConfirmed] = React.useState(false);

  React.useEffect(() => {
    setMkdirCrossDirConfirmed(false);
  }, [mkdirModal, mkdirPath]);

  React.useEffect(() => {
    setNewFileCrossDirConfirmed(false);
  }, [newFileModal, newFilePath]);

  const mkdirTrimmed = mkdirPath.trim();
  const mkdirIsAbsolute = isAbsoluteRemotePath(mkdirTrimmed);
  const mkdirHasRelativeTraversal = !mkdirIsAbsolute && hasParentTraversalSegment(mkdirTrimmed);
  const mkdirPreviewPath = mkdirTrimmed
    ? normalizeRemotePathPreview(resolvedPath, mkdirTrimmed)
    : resolvedPath
      ? normalizeRemotePathPreview(resolvedPath, '')
      : '';
  const mkdirIsCrossDir = Boolean(
    mkdirTrimmed &&
    mkdirIsAbsolute &&
    resolvedPath &&
    isPathOutsideDirectory(resolvedPath, mkdirPreviewPath)
  );
  const mkdirSubmitDisabled =
    busy ||
    !mkdirTrimmed ||
    mkdirHasRelativeTraversal ||
    (mkdirIsCrossDir && !mkdirCrossDirConfirmed);

  const newFileTrimmed = newFilePath.trim();
  const newFileIsAbsolute = isAbsoluteRemotePath(newFileTrimmed);
  const newFileHasRelativeTraversal =
    !newFileIsAbsolute && hasParentTraversalSegment(newFileTrimmed);
  const newFilePreviewPath = newFileTrimmed
    ? normalizeRemotePathPreview(resolvedPath, newFileTrimmed)
    : resolvedPath
      ? normalizeRemotePathPreview(resolvedPath, '')
      : '';
  const newFileIsCrossDir = Boolean(
    newFileTrimmed &&
    newFileIsAbsolute &&
    resolvedPath &&
    isPathOutsideDirectory(resolvedPath, newFilePreviewPath)
  );
  const newFileSubmitDisabled =
    busy ||
    !newFileTrimmed ||
    newFileHasRelativeTraversal ||
    (newFileIsCrossDir && !newFileCrossDirConfirmed);

  const archivePlanIssues = React.useMemo(
    () =>
      analyzeArchivePlan(
        archiveTargets.map((item) => item.path),
        archiveOutput
      ),
    [archiveTargets, archiveOutput]
  );
  const archiveBlocking = hasBlockingArchiveIssue(archivePlanIssues);

  function archiveIssueText(issue: ArchivePreflightIssue): string {
    let params: Record<string, string | number> = { path: issue.paths[0] ?? '' };
    if (issue.code === 'output_inside_source') params = { source: issue.paths[0] ?? '' };
    if (issue.code === 'overlapping_sources') params = { paths: issue.paths.join(' ↔ ') };
    return t(ARCHIVE_PREFLIGHT_MESSAGE_KEYS[issue.code] as I18nKey, params);
  }

  return (
    <>
      {/* New Folder Dialog */}
      <Dialog open={mkdirModal} onOpenChange={onMkdirModalChange}>
        <DialogContent className="sm:max-w-md" data-testid="fs-mkdir-modal">
          <DialogHeader>
            <DialogTitle>{t('fm.new_folder')}</DialogTitle>
          </DialogHeader>
          {mkdirError && (
            <Alert variant="destructive" data-testid="fs-mkdir-error">
              <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
              <AlertDescription>{mkdirError}</AlertDescription>
            </Alert>
          )}
          <form onSubmit={onMkdirSubmit} className="flex flex-col gap-4">
            <FieldGroup>
              <Field>
                <FieldLabel htmlFor="fs-mkdir-path-input">{t('fm.folder_path')}</FieldLabel>
                <Input
                  id="fs-mkdir-path-input"
                  size="sm"
                  className="font-mono"
                  data-testid="fs-mkdir-path"
                  aria-invalid={mkdirHasRelativeTraversal || undefined}
                  value={mkdirPath}
                  onChange={(e) => onMkdirPathChange(e.target.value)}
                  placeholder={t('fm.folder_placeholder')}
                  required
                />
                {mkdirPreviewPath && !mkdirHasRelativeTraversal && (
                  <p
                    className="font-mono text-2xs break-all text-muted-foreground"
                    data-testid="fs-mkdir-path-preview"
                  >
                    {t('fm.target_path_preview', { path: mkdirPreviewPath })}
                  </p>
                )}
                {mkdirHasRelativeTraversal && (
                  <p
                    role="alert"
                    className="text-2xs text-destructive"
                    data-testid="fs-mkdir-path-error"
                  >
                    {t('fm.path_traversal_error')}
                  </p>
                )}
              </Field>
              {mkdirIsCrossDir && (
                <div className="flex flex-col gap-2">
                  <Alert
                    className="border-status-warn/40 bg-status-warn/10 text-status-warn"
                    data-testid="fs-mkdir-cross-dir-notice"
                  >
                    <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                    <AlertDescription className="text-2xs break-all text-status-warn">
                      {t('fm.cross_dir_notice', {
                        currentDir: resolvedPath,
                        targetPath: mkdirPreviewPath,
                      })}
                    </AlertDescription>
                  </Alert>
                  <Field orientation="horizontal">
                    <Checkbox
                      id="fs-mkdir-cross-dir-confirm"
                      data-testid="fs-mkdir-cross-dir-confirm"
                      checked={mkdirCrossDirConfirmed}
                      onCheckedChange={(checked) => setMkdirCrossDirConfirmed(checked)}
                    />
                    <FieldLabel htmlFor="fs-mkdir-cross-dir-confirm" className="font-normal">
                      {t('fm.cross_dir_confirm_label')}
                    </FieldLabel>
                  </Field>
                </div>
              )}
              <Field orientation="horizontal">
                <Checkbox
                  id="fs-mkdir-parents-check"
                  checked={mkdirCreateParents}
                  onCheckedChange={(checked) => onMkdirCreateParentsChange(checked)}
                />
                <FieldLabel htmlFor="fs-mkdir-parents-check" className="font-normal">
                  {t('fm.create_parents')}
                </FieldLabel>
              </Field>
            </FieldGroup>
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => onMkdirModalChange(false)}
              >
                {t('common.cancel')}
              </Button>
              <Button
                type="submit"
                size="sm"
                data-testid="fs-mkdir-submit"
                disabled={mkdirSubmitDisabled}
              >
                {showBusySpinner && <Spinner data-icon="inline-start" />}
                {t('fm.create_folder')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Rename / Move Dialog */}
      <Dialog
        open={Boolean(renameTarget)}
        onOpenChange={(open) => {
          if (!open) onCloseRename();
        }}
      >
        <DialogContent className="sm:max-w-md" data-testid="fs-rename-modal">
          <DialogHeader>
            <DialogTitle>{t('fm.rename_move')}</DialogTitle>
          </DialogHeader>
          {renameError && (
            <Alert variant="destructive" data-testid="fs-rename-error">
              <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
              <AlertDescription>{renameError}</AlertDescription>
            </Alert>
          )}
          <form onSubmit={onRenameSubmit} className="flex flex-col gap-4">
            <FieldGroup>
              <Field>
                <FieldLabel htmlFor="fs-rename-input">{t('fm.dest_path')}</FieldLabel>
                <Input
                  id="fs-rename-input"
                  size="sm"
                  className="font-mono"
                  data-testid="fs-rename-input"
                  value={renameNewPath}
                  onChange={(e) => onRenameNewPathChange(e.target.value)}
                  required
                />
              </Field>
              <Field orientation="horizontal">
                <Checkbox
                  id="fs-rename-overwrite-check"
                  data-testid="fs-rename-overwrite"
                  checked={renameOverwrite}
                  onCheckedChange={(checked) => onRenameOverwriteChange(checked)}
                />
                <FieldLabel htmlFor="fs-rename-overwrite-check" className="font-normal">
                  {t('fm.overwrite_dest')}
                </FieldLabel>
              </Field>
            </FieldGroup>
            <DialogFooter>
              <Button type="button" variant="outline" size="sm" onClick={onCloseRename}>
                {t('common.cancel')}
              </Button>
              <Button type="submit" size="sm" data-testid="fs-rename-submit" disabled={busy}>
                {showBusySpinner && <Spinner data-icon="inline-start" />}
                {t('fm.rename_move')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Copy File / Directory Dialog */}
      <Dialog
        open={Boolean(copyTarget)}
        onOpenChange={(open) => {
          if (!open && !busy) onCloseCopy();
        }}
      >
        <DialogContent className="sm:max-w-md" data-testid="fs-copy-modal">
          <DialogHeader>
            <DialogTitle>{t('fm.copy_title')}</DialogTitle>
          </DialogHeader>
          {copyError && (
            <Alert variant="destructive" data-testid="fs-copy-error">
              <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
              <AlertDescription>{copyError}</AlertDescription>
            </Alert>
          )}
          <form onSubmit={onCopySubmit} className="flex flex-col gap-4">
            <div className="rounded-lg border border-border bg-muted/40 p-3 text-xs text-muted-foreground">
              <div className="font-medium text-foreground">{t('fm.copy_source')}</div>
              <div className="mt-1 truncate font-mono text-2xs">{copyTarget?.path || ''}</div>
            </div>
            <FieldGroup>
              <Field>
                <FieldLabel htmlFor="fs-copy-input">{t('fm.copy_dest')}</FieldLabel>
                <Input
                  id="fs-copy-input"
                  size="sm"
                  className="font-mono"
                  data-testid="fs-copy-input"
                  value={copyNewPath}
                  onChange={(e) => onCopyNewPathChange(e.target.value)}
                  required
                />
              </Field>
              {copyTarget?.type === 'dir' && (
                <Field orientation="horizontal">
                  <Checkbox
                    id="fs-copy-recursive-check"
                    data-testid="fs-copy-recursive"
                    checked={copyRecursive}
                    onCheckedChange={(checked) => onCopyRecursiveChange(checked)}
                  />
                  <FieldLabel htmlFor="fs-copy-recursive-check" className="font-normal">
                    {t('fm.copy_recursive')}
                  </FieldLabel>
                </Field>
              )}
              <Field orientation="horizontal">
                <Checkbox
                  id="fs-copy-parents-check"
                  data-testid="fs-copy-create-parents"
                  checked={copyCreateParents}
                  onCheckedChange={(checked) => onCopyCreateParentsChange(checked)}
                />
                <FieldLabel htmlFor="fs-copy-parents-check" className="font-normal">
                  {t('fm.create_parents')}
                </FieldLabel>
              </Field>
              <Field orientation="horizontal">
                <Checkbox
                  id="fs-copy-overwrite-check"
                  data-testid="fs-copy-overwrite"
                  checked={copyOverwrite}
                  onCheckedChange={(checked) => onCopyOverwriteChange(checked)}
                />
                <FieldLabel htmlFor="fs-copy-overwrite-check" className="font-normal">
                  {t('fm.overwrite_dest')}
                </FieldLabel>
              </Field>
            </FieldGroup>
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={busy}
                onClick={onCloseCopy}
              >
                {t('common.cancel')}
              </Button>
              <Button type="submit" size="sm" data-testid="fs-copy-submit" disabled={busy}>
                {showBusySpinner && <Spinner data-icon="inline-start" />}
                {t('fm.copy_submit')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* New File Dialog */}
      <Dialog open={newFileModal} onOpenChange={onNewFileModalChange}>
        <DialogContent
          className="flex h-[min(640px,88vh)] flex-col overflow-hidden sm:max-w-3xl"
          data-testid="fs-new-file-modal"
        >
          <DialogHeader className="shrink-0">
            <DialogTitle>{t('fm.new_file')}</DialogTitle>
          </DialogHeader>
          {newFileError && (
            <Alert variant="destructive" className="shrink-0" data-testid="fs-new-file-error">
              <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
              <AlertDescription>{newFileError}</AlertDescription>
            </Alert>
          )}
          <form onSubmit={onCreateFileSubmit} className="flex min-h-0 flex-1 flex-col gap-4">
            <FieldGroup className="min-h-0 flex-1">
              <Field className="shrink-0">
                <FieldLabel htmlFor="fs-new-file-path-input">{t('fm.file_path')}</FieldLabel>
                <Input
                  id="fs-new-file-path-input"
                  size="sm"
                  className="font-mono"
                  data-testid="fs-new-file-path"
                  aria-invalid={newFileHasRelativeTraversal || undefined}
                  value={newFilePath}
                  onChange={(e) => onNewFilePathChange(e.target.value)}
                  placeholder={t('fm.file_placeholder')}
                  required
                />
                {newFilePreviewPath && !newFileHasRelativeTraversal && (
                  <p
                    className="font-mono text-2xs break-all text-muted-foreground"
                    data-testid="fs-new-file-path-preview"
                  >
                    {t('fm.target_path_preview', { path: newFilePreviewPath })}
                  </p>
                )}
                {newFileHasRelativeTraversal && (
                  <p
                    role="alert"
                    className="text-2xs text-destructive"
                    data-testid="fs-new-file-path-error"
                  >
                    {t('fm.path_traversal_error')}
                  </p>
                )}
              </Field>
              {newFileIsCrossDir && (
                <div className="flex shrink-0 flex-col gap-2">
                  <Alert
                    className="border-status-warn/40 bg-status-warn/10 text-status-warn"
                    data-testid="fs-new-file-cross-dir-notice"
                  >
                    <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                    <AlertDescription className="text-2xs break-all text-status-warn">
                      {t('fm.cross_dir_notice', {
                        currentDir: resolvedPath,
                        targetPath: newFilePreviewPath,
                      })}
                    </AlertDescription>
                  </Alert>
                  <Field orientation="horizontal">
                    <Checkbox
                      id="fs-new-file-cross-dir-confirm"
                      data-testid="fs-new-file-cross-dir-confirm"
                      checked={newFileCrossDirConfirmed}
                      onCheckedChange={(checked) => setNewFileCrossDirConfirmed(checked)}
                    />
                    <FieldLabel htmlFor="fs-new-file-cross-dir-confirm" className="font-normal">
                      {t('fm.cross_dir_confirm_label')}
                    </FieldLabel>
                  </Field>
                </div>
              )}
              <Field className="min-h-0 flex-1">
                <FieldLabel htmlFor="fs-new-file-content-input" className="shrink-0">
                  {t('fm.file_content')}
                </FieldLabel>
                <Textarea
                  id="fs-new-file-content-input"
                  className="field-sizing-fixed min-h-0 flex-1 resize-none overflow-y-auto font-mono leading-relaxed"
                  data-testid="fs-new-file-content"
                  value={newFileContent}
                  onChange={(e) => onNewFileContentChange(e.target.value)}
                />
              </Field>
              <Field orientation="horizontal" className="shrink-0">
                <Checkbox
                  id="fs-create-parents-check"
                  checked={createParents}
                  onCheckedChange={(checked) => onCreateParentsChange(checked)}
                />
                <FieldLabel htmlFor="fs-create-parents-check" className="font-normal">
                  {t('fm.create_parents')}
                </FieldLabel>
              </Field>
            </FieldGroup>
            <DialogFooter className="shrink-0">
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => onNewFileModalChange(false)}
              >
                {t('common.cancel')}
              </Button>
              <Button
                type="submit"
                size="sm"
                data-testid="fs-new-file-submit"
                disabled={newFileSubmitDisabled}
              >
                {showBusySpinner && <Spinner data-icon="inline-start" />}
                {t('fm.write_file')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Unsaved Editor Guard */}
      <AlertDialog
        open={pendingDiscardOpen}
        onOpenChange={(open) => {
          if (!open) onKeepEditing();
        }}
      >
        <AlertDialogContent data-testid="fs-unsaved-modal">
          <AlertDialogHeader>
            <AlertDialogTitle>{t('fm.discard_title')}</AlertDialogTitle>
            <AlertDialogDescription>
              {t('fm.discard_desc', { path: activeFilePath || '' })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel data-testid="fs-unsaved-keep-btn" onClick={onKeepEditing}>
              {t('fm.keep_editing')}
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              data-testid="fs-unsaved-discard-btn"
              onClick={onDiscardChanges}
            >
              {t('fm.discard_changes')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      {/* Overwrite Confirmation */}
      <AlertDialog
        open={Boolean(overwriteConfirm)}
        onOpenChange={(open) => {
          if (!open) onCloseOverwriteConfirm();
        }}
      >
        <AlertDialogContent data-testid="fs-overwrite-modal">
          <AlertDialogHeader>
            <AlertDialogTitle>{overwriteConfirm?.title}</AlertDialogTitle>
            <AlertDialogDescription>{overwriteConfirm?.description}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel onClick={onCloseOverwriteConfirm}>
              {t('common.cancel')}
            </AlertDialogCancel>
            <AlertDialogAction variant="destructive" onClick={() => overwriteConfirm?.onConfirm()}>
              {t('common.overwrite')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      {/* Single Delete Confirmation */}
      <AlertDialog
        open={Boolean(deleteTarget)}
        onOpenChange={(open) => {
          if (!open) onCloseDeleteTarget();
        }}
      >
        <AlertDialogContent data-testid="fs-delete-modal">
          <AlertDialogHeader>
            <AlertDialogTitle>{t('fm.delete_title')}</AlertDialogTitle>
            <AlertDialogDescription>
              {t('fm.delete_desc', { path: deleteTarget?.path || '' })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          {deleteError && (
            <Alert variant="destructive" data-testid="fs-delete-error">
              <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
              <AlertDescription>{deleteError}</AlertDescription>
            </Alert>
          )}
          {deleteTarget?.type === 'dir' && (
            <Field orientation="horizontal">
              <Checkbox
                id="fs-delete-recursive-check"
                data-testid="fs-delete-recursive"
                disabled={busy}
                checked={deleteRecursive}
                onCheckedChange={(checked) => onDeleteRecursiveChange(checked)}
              />
              <FieldLabel htmlFor="fs-delete-recursive-check" className="font-normal">
                {t('fm.delete_recursive')}
              </FieldLabel>
            </Field>
          )}
          <AlertDialogFooter>
            <AlertDialogCancel onClick={onCloseDeleteTarget}>
              {t('common.cancel')}
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              data-testid="fs-confirm-delete-btn"
              onClick={onConfirmDelete}
              disabled={busy}
            >
              {showBusySpinner && <Spinner data-icon="inline-start" />}
              {t('common.confirm_delete')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      {/* Batch Delete Confirmation */}
      <AlertDialog
        open={batchDeleteModal}
        onOpenChange={(open) => {
          if (!open && !busy) onBatchDeleteModalChange(false);
        }}
      >
        <AlertDialogContent data-testid="fs-batch-delete-modal">
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t('fm.batch_delete_title', { count: selectedEntries.length })}
            </AlertDialogTitle>
            <AlertDialogDescription>
              <span className="font-mono text-foreground">{resolvedPath}</span>:{' '}
              <span className="font-mono text-foreground">
                {selectedEntries
                  .slice(0, 5)
                  .map((e) => e.name)
                  .join(', ')}
                {selectedEntries.length > 5 ? ` (+${selectedEntries.length - 5})` : ''}
              </span>
            </AlertDialogDescription>
          </AlertDialogHeader>
          {selectedEntries.some((e) => e.type === 'dir') && (
            <Field orientation="horizontal">
              <Checkbox
                id="fs-batch-delete-recursive-check"
                data-testid="fs-batch-delete-recursive"
                disabled={busy}
                checked={batchDeleteRecursive}
                onCheckedChange={(checked) => onBatchDeleteRecursiveChange(checked)}
              />
              <FieldLabel htmlFor="fs-batch-delete-recursive-check" className="font-normal">
                {t('fm.batch_delete_recursive')}
              </FieldLabel>
            </Field>
          )}
          <AlertDialogFooter>
            <AlertDialogCancel disabled={busy} onClick={() => onBatchDeleteModalChange(false)}>
              {t('common.cancel')}
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              data-testid="fs-confirm-batch-delete-btn"
              onClick={(e) => {
                e.preventDefault();
                onConfirmBatchDelete();
              }}
              disabled={busy}
            >
              {showBusySpinner && <Spinner data-icon="inline-start" />}
              {t('common.confirm_delete')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      {/* Pack ZIP Archive Dialog */}
      <Dialog
        open={archiveTargets.length > 0}
        onOpenChange={(open) => {
          if (!open && !busy) onCloseArchive();
        }}
      >
        <DialogContent className="sm:max-w-md" data-testid="fs-archive-modal">
          <DialogHeader>
            <DialogTitle>{t('fm.archive_title')}</DialogTitle>
          </DialogHeader>
          {archiveError && (
            <Alert variant="destructive" data-testid="fs-archive-error">
              <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
              <AlertDescription>{archiveError}</AlertDescription>
            </Alert>
          )}
          <form onSubmit={onArchiveSubmit} className="flex flex-col gap-4">
            <div className="rounded-lg border border-border bg-muted/40 p-3 text-xs text-muted-foreground">
              <div className="font-medium text-foreground">
                {t('fm.archive_sources_label', { count: archiveTargets.length })}
              </div>
              <div className="mt-1 truncate font-mono text-2xs">
                {archiveTargets
                  .slice(0, 4)
                  .map((item) => item.name)
                  .join(', ')}
                {archiveTargets.length > 4 ? ` (+${archiveTargets.length - 4})` : ''}
              </div>
            </div>
            <FieldGroup>
              <Field>
                <FieldLabel htmlFor="fs-archive-output-input">{t('fm.archive_output')}</FieldLabel>
                <Input
                  id="fs-archive-output-input"
                  size="sm"
                  className="font-mono"
                  data-testid="fs-archive-output"
                  value={archiveOutput}
                  onChange={(e) => onArchiveOutputChange(e.target.value)}
                  placeholder="/tmp/archive.zip"
                  required
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="fs-archive-password-input">
                  {t('fm.archive_password')}
                </FieldLabel>
                <Input
                  id="fs-archive-password-input"
                  size="sm"
                  type="text"
                  autoComplete="off"
                  className="font-mono"
                  data-testid="fs-archive-password"
                  value={archivePassword}
                  onChange={(e) => onArchivePasswordChange(e.target.value)}
                  placeholder={t('fm.archive_password_placeholder')}
                />
                <span className="text-2xs leading-relaxed text-muted-foreground">
                  {t('fm.archive_password_hint')}
                </span>
              </Field>
              <Field>
                <FieldLabel htmlFor="fs-archive-level-select">{t('fm.archive_level')}</FieldLabel>
                <NativeSelect
                  id="fs-archive-level-select"
                  size="sm"
                  data-testid="fs-archive-level"
                  value={archiveLevel}
                  onChange={(e) => onArchiveLevelChange(Number(e.target.value))}
                >
                  <NativeSelectOption value={0}>
                    0 · {t('fm.archive_level_store')}
                  </NativeSelectOption>
                  <NativeSelectOption value={1}>
                    1 · {t('fm.archive_level_fastest')}
                  </NativeSelectOption>
                  <NativeSelectOption value={2}>2</NativeSelectOption>
                  <NativeSelectOption value={3}>3</NativeSelectOption>
                  <NativeSelectOption value={4}>4</NativeSelectOption>
                  <NativeSelectOption value={5}>5</NativeSelectOption>
                  <NativeSelectOption value={6}>
                    6 · {t('fm.archive_level_default')}
                  </NativeSelectOption>
                  <NativeSelectOption value={7}>7</NativeSelectOption>
                  <NativeSelectOption value={8}>8</NativeSelectOption>
                  <NativeSelectOption value={9}>
                    9 · {t('fm.archive_level_best')}
                  </NativeSelectOption>
                </NativeSelect>
              </Field>
              <Field orientation="horizontal">
                <Checkbox
                  id="fs-archive-include-root-check"
                  data-testid="fs-archive-include-root"
                  checked={archiveIncludeRoot}
                  onCheckedChange={(checked) => onArchiveIncludeRootChange(checked)}
                />
                <FieldLabel htmlFor="fs-archive-include-root-check" className="font-normal">
                  {t('fm.archive_include_root')}
                </FieldLabel>
              </Field>
              <Field orientation="horizontal">
                <Checkbox
                  id="fs-archive-overwrite-check"
                  data-testid="fs-archive-overwrite"
                  checked={archiveOverwrite}
                  onCheckedChange={(checked) => onArchiveOverwriteChange(checked)}
                />
                <FieldLabel htmlFor="fs-archive-overwrite-check" className="font-normal">
                  {t('fm.archive_overwrite')}
                </FieldLabel>
              </Field>
              {archivePlanIssues.length > 0 && (
                <Alert
                  variant={archiveBlocking ? 'destructive' : undefined}
                  data-testid="fs-archive-preflight-alert"
                >
                  <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                  <AlertDescription>
                    <div className="text-xs font-medium">{t('fm.archive_preflight_title')}</div>
                    <ul className="list-disc ps-4 text-xs">
                      {archivePlanIssues.map((issue, index) => (
                        <li key={`${issue.code}-${index}`}>{archiveIssueText(issue)}</li>
                      ))}
                    </ul>
                  </AlertDescription>
                </Alert>
              )}
            </FieldGroup>
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={busy}
                onClick={onCloseArchive}
              >
                {t('common.cancel')}
              </Button>
              <Button
                type="submit"
                size="sm"
                data-testid="fs-archive-submit"
                disabled={busy || archiveBlocking}
              >
                {showBusySpinner && <Spinner data-icon="inline-start" />}
                {t('fm.archive_submit')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </>
  );
};
