import type React from 'react';
import { useRef, useState } from 'react';

import { ApiError, api, classifyError, formatErrorHint } from '@/api';
import type { InlineErrorValue } from '@/components/InlineErrorAlert';
import type { OverwriteConfirmState } from '@/components/file-manager/FileManagerDialogs';
import {
  formatPermissionOctal,
  hasKnownPermissionMode,
  localInputToUnixSeconds,
  unixSecondsToLocalInput,
} from '@/components/file-manager/fileAttributes';
import {
  fmtSize,
  getParentRemotePath,
  hasParentTraversalSegment,
  isAbsoluteRemotePath,
  isSameRemotePath,
  isWindowsPath,
  joinRemotePath,
  normalizeRemotePathPreview,
} from '@/components/file-manager/pathUtils';
import { pushToast } from '@/components/ui/toast';
import type { TranslateFn } from '@/lib/i18n';
import type { LocaleMode } from '@/lib/locale';
import type { FsEntry, FsListResponse, FsReadResponse } from '@/types';
import {
  buildDefaultArchiveName,
  buildNonCollidingCopyName,
  formatCollisionPreview,
  remainingClipboardAfterMove,
  type FsClipboardState,
} from './controllerHelpers';

export interface UseFileManagerDialogsParams {
  siteId: string;
  offlineCachedMode: boolean;
  listing: FsListResponse | null;
  pathInput: string;
  page: number;
  pageSize: number;
  sortBy: 'name' | 'size' | 'mtime';
  order: 'asc' | 'desc';
  selectedPaths: Set<string>;
  setSelectedPaths: React.Dispatch<React.SetStateAction<Set<string>>>;
  activeFile: FsReadResponse | null;
  setActiveFile: React.Dispatch<React.SetStateAction<FsReadResponse | null>>;
  closeViewer: () => void;
  setBusy: React.Dispatch<React.SetStateAction<boolean>>;
  setInlineNoticeError: React.Dispatch<React.SetStateAction<string>>;
  loadDir: (targetPath?: string, targetPage?: number) => Promise<void>;
  onDeletedPaths?: (paths: readonly string[]) => void;
  locale: LocaleMode;
  t: TranslateFn;
}

export function useFileManagerDialogs({
  siteId,
  offlineCachedMode,
  listing,
  pathInput,
  page,
  pageSize,
  sortBy,
  order,
  selectedPaths,
  setSelectedPaths,
  activeFile,
  setActiveFile,
  closeViewer,
  setBusy,
  setInlineNoticeError,
  loadDir,
  onDeletedPaths,
  locale,
  t,
}: UseFileManagerDialogsParams) {
  const [newFileModal, setNewFileModal] = useState(false);
  const [newFilePath, setNewFilePath] = useState('');
  const [newFileContent, setNewFileContent] = useState('');
  const [createParents, setCreateParents] = useState(true);
  const [newFileError, setNewFileError] = useState<InlineErrorValue>('');

  const [mkdirModal, setMkdirModal] = useState(false);
  const [mkdirPath, setMkdirPath] = useState('');
  const [mkdirCreateParents, setMkdirCreateParents] = useState(true);
  const [mkdirError, setMkdirError] = useState<InlineErrorValue>('');

  const [renameTarget, setRenameTarget] = useState<FsEntry | null>(null);
  const [renameNewPath, setRenameNewPath] = useState('');
  const [renameOverwrite, setRenameOverwrite] = useState(false);
  const [renameError, setRenameError] = useState<InlineErrorValue>('');

  const [copyTarget, setCopyTarget] = useState<FsEntry | null>(null);
  const [copyNewPath, setCopyNewPath] = useState('');
  const [copyOverwrite, setCopyOverwrite] = useState(false);
  const [copyCreateParents, setCopyCreateParents] = useState(true);
  const [copyRecursive, setCopyRecursive] = useState(true);
  const [copyError, setCopyError] = useState<InlineErrorValue>('');

  const [clipboard, setClipboard] = useState<FsClipboardState | null>(null);
  const [archiveInspectPath, setArchiveInspectPath] = useState<string | null>(null);

  const [attrTarget, setAttrTarget] = useState<FsEntry | null>(null);
  const [attrMode, setAttrMode] = useState('');
  const [attrWindowsReadOnly, setAttrWindowsReadOnly] = useState(false);
  const [attrMtime, setAttrMtime] = useState('');
  const [attrAtime, setAttrAtime] = useState('');
  const [attrError, setAttrError] = useState<InlineErrorValue>('');
  const attrTargetPathRef = useRef('');
  const attrEditedRef = useRef({ mode: false, atime: false, windowsReadOnly: false });

  const [overwriteConfirm, setOverwriteConfirm] = useState<OverwriteConfirmState | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<FsEntry | null>(null);
  const [deleteRecursive, setDeleteRecursive] = useState(false);
  const [deleteError, setDeleteError] = useState<InlineErrorValue>('');
  const [batchDeleteModal, setBatchDeleteModal] = useState(false);
  const [batchDeleteRecursive, setBatchDeleteRecursive] = useState(false);

  const [archiveTargets, setArchiveTargets] = useState<FsEntry[]>([]);
  const [archiveOutput, setArchiveOutput] = useState('');
  const [archiveLevel, setArchiveLevel] = useState(6);
  const [archivePassword, setArchivePassword] = useState('');
  const [archiveIncludeRoot, setArchiveIncludeRoot] = useState(true);
  const [archiveOverwrite, setArchiveOverwrite] = useState(false);
  const [archiveError, setArchiveError] = useState<InlineErrorValue>('');
  const [archiveFromBatch, setArchiveFromBatch] = useState(false);

  function resetDialogSessionState() {
    setClipboard(null);
    setArchiveInspectPath(null);
  }

  async function commitWriteNewFile(fullPath: string, overwrite: boolean) {
    setBusy(true);
    setNewFileError('');
    try {
      const res = await api.fileWrite(siteId, {
        path: fullPath,
        content: newFileContent,
        create_parents: createParents,
        overwrite,
      });
      setNewFileModal(false);
      setNewFilePath('');
      setNewFileContent('');
      setNewFileError('');
      pushToast(
        t('fm.toast_created_file', { path: res.resolved_path, bytes: res.bytes_written }),
        'success'
      );
      await loadDir(listing?.resolved_path || pathInput, 1);
    } catch (err) {
      if (!overwrite && err instanceof ApiError && err.code === 'already_exists') {
        setOverwriteConfirm({
          title: t('fm.overwrite_file_title'),
          description: t('fm.overwrite_file_desc', { path: fullPath }),
          onConfirm: async () => {
            setOverwriteConfirm(null);
            await commitWriteNewFile(fullPath, true);
          },
        });
        return;
      }
      setNewFileError(classifyError(err, locale, { context: 'filesystem' }));
    } finally {
      setBusy(false);
    }
  }

  async function handleCreateFile(e: React.FormEvent) {
    e.preventDefault();
    const trimmed = newFilePath.trim();
    if (!trimmed) return;
    if (!isAbsoluteRemotePath(trimmed) && hasParentTraversalSegment(trimmed)) {
      setNewFileError(t('fm.path_traversal_error'));
      return;
    }
    const fullPath = normalizeRemotePathPreview(listing?.resolved_path || '', trimmed);
    await commitWriteNewFile(fullPath, false);
  }

  async function handleMkdirSubmit(e: React.FormEvent) {
    e.preventDefault();
    const trimmed = mkdirPath.trim();
    if (!trimmed) return;
    if (!isAbsoluteRemotePath(trimmed) && hasParentTraversalSegment(trimmed)) {
      setMkdirError(t('fm.path_traversal_error'));
      return;
    }
    setBusy(true);
    setMkdirError('');
    try {
      const fullPath = normalizeRemotePathPreview(listing?.resolved_path || '', trimmed);
      const res = await api.fileMkdir(siteId, fullPath, mkdirCreateParents);
      setMkdirModal(false);
      setMkdirPath('');
      setMkdirError('');
      pushToast(t('fm.toast_created_folder', { path: res.resolved_path }), 'success');
      await loadDir(listing?.resolved_path || pathInput, page);
    } catch (err) {
      setMkdirError(classifyError(err, locale, { context: 'filesystem' }));
    } finally {
      setBusy(false);
    }
  }

  function openRenameDialog(entry: FsEntry) {
    setRenameTarget(entry);
    setRenameNewPath(entry.path);
    setRenameOverwrite(false);
    setRenameError('');
  }

  async function handleRenameSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (!renameTarget || !renameNewPath.trim()) return;
    const destPath = joinRemotePath(listing?.resolved_path || '', renameNewPath);
    setBusy(true);
    setRenameError('');
    try {
      const res = await api.fileRename(siteId, renameTarget.path, destPath, renameOverwrite);
      const oldPath = renameTarget.path;
      setRenameTarget(null);
      setRenameNewPath('');
      setRenameOverwrite(false);
      setRenameError('');
      pushToast(t('fm.toast_renamed', { oldPath, newPath: res.resolved_path }), 'success');
      if (activeFile?.resolved_path === oldPath) {
        setActiveFile((prev) => (prev ? { ...prev, resolved_path: res.resolved_path } : null));
      }
      await loadDir(listing?.resolved_path || pathInput, page);
    } catch (err) {
      setRenameError(classifyError(err, locale, { context: 'filesystem' }));
    } finally {
      setBusy(false);
    }
  }

  function openCopyDialog(entry: FsEntry) {
    const dirPath = getParentRemotePath(entry.path);
    const caseInsensitive = isWindowsPath(dirPath);
    const used = new Set(
      (listing?.entries || []).map((e) => (caseInsensitive ? e.name.toLowerCase() : e.name))
    );
    const suggestedName = buildNonCollidingCopyName(
      entry.name,
      entry.type === 'dir',
      used,
      caseInsensitive
    );
    setCopyTarget(entry);
    setCopyNewPath(joinRemotePath(dirPath, suggestedName));
    setCopyOverwrite(false);
    setCopyCreateParents(true);
    setCopyRecursive(true);
    setCopyError('');
  }

  function closeCopyDialog() {
    setCopyTarget(null);
    setCopyError('');
  }

  async function handleCopySubmit(e: React.FormEvent) {
    e.preventDefault();
    if (!copyTarget || !copyNewPath.trim()) return;
    const destPath = joinRemotePath(listing?.resolved_path || '', copyNewPath);
    setBusy(true);
    setCopyError('');
    try {
      const res = await api.fileCopy(siteId, {
        path: copyTarget.path,
        new_path: destPath,
        overwrite: copyOverwrite,
        recursive: copyTarget.type === 'dir' ? copyRecursive : true,
        create_parents: copyCreateParents,
      });
      const srcPath = copyTarget.path;
      setCopyTarget(null);
      setCopyNewPath('');
      setCopyOverwrite(false);
      setCopyError('');
      pushToast(
        t('fm.toast_copied_item', {
          src: srcPath,
          dest: res.resolved_path,
          files: res.copied_files,
          size: fmtSize(res.bytes_copied, false),
        }),
        'success',
        4000
      );
      await loadDir(listing?.resolved_path || pathInput, page);
    } catch (err) {
      setCopyError(classifyError(err, locale, { context: 'filesystem' }));
    } finally {
      setBusy(false);
    }
  }

  function stageClipboard(mode: 'copy' | 'move', items: FsEntry[], fromBatch = false) {
    if (items.length === 0 || offlineCachedMode) return;
    setClipboard({ mode, items: [...items] });
    if (fromBatch) {
      setSelectedPaths(new Set());
    }
    pushToast(
      t(mode === 'copy' ? 'fm.clipboard_toast_staged_copy' : 'fm.clipboard_toast_staged_move', {
        count: items.length,
      }),
      'info'
    );
  }

  function clearClipboard() {
    setClipboard(null);
  }

  async function pasteClipboardHere(itemsOverride?: FsEntry[], overwrite = false) {
    if (!clipboard || offlineCachedMode) return;
    const destDir = listing?.resolved_path || pathInput;
    if (!destDir) return;
    const activeItems = itemsOverride ?? clipboard.items;
    if (activeItems.length === 0) return;

    const caseInsensitive = isWindowsPath(destDir);
    const usedNames = new Set(
      (listing?.entries || []).map((e) => (caseInsensitive ? e.name.toLowerCase() : e.name))
    );

    setBusy(true);
    let succeeded = 0;
    const conflicts: FsEntry[] = [];
    const failures: string[] = [];
    const completedPaths = new Set<string>();

    try {
      for (const item of activeItems) {
        let destName = item.name;
        const sameDir = isSameRemotePath(getParentRemotePath(item.path), destDir);
        if (clipboard.mode === 'copy' && sameDir) {
          destName = buildNonCollidingCopyName(
            item.name,
            item.type === 'dir',
            usedNames,
            caseInsensitive
          );
          usedNames.add(caseInsensitive ? destName.toLowerCase() : destName);
        }
        const destPath = joinRemotePath(destDir, destName);
        if (clipboard.mode === 'move' && isSameRemotePath(item.path, destPath)) {
          completedPaths.add(item.path);
          continue;
        }
        try {
          if (clipboard.mode === 'copy') {
            await api.fileCopy(siteId, {
              path: item.path,
              new_path: destPath,
              overwrite,
              recursive: true,
              create_parents: false,
            });
          } else {
            const res = await api.fileRename(siteId, item.path, destPath, overwrite);
            if (activeFile?.resolved_path === item.path) {
              setActiveFile((prev) =>
                prev ? { ...prev, resolved_path: res.resolved_path } : null
              );
            }
          }
          succeeded++;
          completedPaths.add(item.path);
        } catch (err) {
          if (!overwrite && err instanceof ApiError && err.code === 'already_exists') {
            conflicts.push(item);
          } else {
            failures.push(`${item.name}: ${formatErrorHint(err)}`);
          }
        }
      }

      if (clipboard.mode === 'move') {
        setClipboard(remainingClipboardAfterMove(clipboard, completedPaths));
      }

      if (succeeded > 0) {
        pushToast(
          t(
            clipboard.mode === 'copy'
              ? 'fm.clipboard_toast_pasted_copy'
              : 'fm.clipboard_toast_pasted_move',
            { count: succeeded, dir: destDir }
          ),
          'success',
          4000
        );
        await loadDir(destDir, page);
      }
      if (failures.length > 0) {
        setInlineNoticeError(failures.join('\n'));
      }
      if (conflicts.length > 0) {
        setOverwriteConfirm({
          title: t('fm.clipboard_overwrite_title'),
          description: t('fm.clipboard_overwrite_desc', {
            names: formatCollisionPreview(conflicts.map((c) => c.name)),
            dir: destDir,
          }),
          onConfirm: async () => {
            setOverwriteConfirm(null);
            await pasteClipboardHere(conflicts, true);
          },
        });
      }
    } finally {
      setBusy(false);
    }
  }

  function openArchiveInspector(archivePath: string) {
    if (!archivePath || offlineCachedMode) return;
    setArchiveInspectPath(archivePath);
  }

  function closeArchiveInspector() {
    setArchiveInspectPath(null);
  }

  async function hydrateMissingEntryAttributes(targetPath: string, dirPath: string) {
    try {
      const res = await api.fileList(siteId, {
        path: dirPath,
        page,
        page_size: pageSize,
        sort: sortBy,
        order,
        include_attributes: true,
      });
      if (attrTargetPathRef.current !== targetPath) return;
      const fresh = res.entries.find((item) => item.path === targetPath);
      if (!fresh) return;
      setAttrTarget(fresh);
      if (!attrEditedRef.current.mode && hasKnownPermissionMode(fresh.mode)) {
        setAttrMode(formatPermissionOctal(fresh.mode));
      }
      if (!attrEditedRef.current.atime && typeof fresh.atime === 'number' && fresh.atime > 0) {
        setAttrAtime(unixSecondsToLocalInput(fresh.atime));
      }
    } catch {
      // Attribute hydration is best-effort; user can still edit manually.
    }
  }

  function openAttrDialog(entry: FsEntry) {
    setAttrTarget(entry);
    attrTargetPathRef.current = entry.path;
    attrEditedRef.current = { mode: false, atime: false, windowsReadOnly: false };
    setAttrMode(hasKnownPermissionMode(entry.mode) ? formatPermissionOctal(entry.mode) : '');
    setAttrWindowsReadOnly(!entry.writable);
    setAttrMtime(unixSecondsToLocalInput(entry.mtime));
    setAttrAtime(unixSecondsToLocalInput(entry.atime ?? entry.mtime));
    setAttrError('');
    if (entry.mode === undefined && !offlineCachedMode) {
      const dirPath = listing?.resolved_path || pathInput;
      void hydrateMissingEntryAttributes(entry.path, dirPath);
    }
  }

  function closeAttrDialog() {
    attrTargetPathRef.current = '';
    setAttrTarget(null);
    setAttrError('');
  }

  function handleAttrModeChange(value: string) {
    attrEditedRef.current.mode = true;
    setAttrMode(value);
  }

  function handleAttrWindowsReadOnlyChange(readOnly: boolean) {
    attrEditedRef.current.windowsReadOnly = true;
    setAttrWindowsReadOnly(readOnly);
  }

  function handleAttrAtimeChange(value: string) {
    attrEditedRef.current.atime = true;
    setAttrAtime(value);
  }

  async function handleAttrSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (!attrTarget) return;
    const isWindowsAttrTarget =
      !hasKnownPermissionMode(attrTarget.mode) && isWindowsPath(attrTarget.path);
    const trimmedMode = attrMode.trim();
    let modeNum: number | undefined;
    if (isWindowsAttrTarget) {
      if (attrEditedRef.current.windowsReadOnly) {
        modeNum = attrWindowsReadOnly ? 0o444 : 0o666;
      }
    } else if (trimmedMode !== '') {
      const parsed = Number.parseInt(trimmedMode, 8);
      if (!/^[0-7]{1,4}$/.test(trimmedMode) || !Number.isFinite(parsed) || parsed > 0o7777) {
        setAttrError(t('fm.attr_invalid_mode'));
        return;
      }
      modeNum = parsed;
    }
    const mtimeNum = localInputToUnixSeconds(attrMtime);
    const atimeNum = localInputToUnixSeconds(attrAtime);
    if (mtimeNum === null || atimeNum === null) {
      setAttrError(t('fm.attr_invalid_time'));
      return;
    }
    setBusy(true);
    setAttrError('');
    try {
      const payload: { mode?: number; mtime?: number; atime?: number } = {
        mtime: mtimeNum,
        atime: atimeNum,
      };
      if (modeNum !== undefined) payload.mode = modeNum;
      const res = await api.fileSetAttributes(siteId, attrTarget.path, payload);
      attrTargetPathRef.current = '';
      setAttrTarget(null);
      pushToast(
        hasKnownPermissionMode(res.mode)
          ? t('fm.attr_toast_success', {
              path: res.resolved_path,
              mode: formatPermissionOctal(res.mode),
            })
          : t('fm.attr_toast_success_simple', {
              path: res.resolved_path,
            }),
        'success'
      );
      await loadDir(listing?.resolved_path || pathInput, page);
    } catch (err) {
      setAttrError(classifyError(err, locale, { context: 'filesystem' }));
    } finally {
      setBusy(false);
    }
  }

  async function handleConfirmDelete() {
    if (!deleteTarget) return;
    setBusy(true);
    setDeleteError('');
    try {
      const res = await api.fileDelete(siteId, deleteTarget.path, deleteRecursive);
      onDeletedPaths?.([deleteTarget.path, res.resolved_path].filter(Boolean));
      pushToast(
        t('fm.toast_deleted_item', { path: res.resolved_path, count: res.deleted_count }),
        'info'
      );
      if (activeFile?.resolved_path === deleteTarget.path) {
        closeViewer();
      }
      setDeleteTarget(null);
      setDeleteRecursive(false);
      setDeleteError('');
      await loadDir(listing?.resolved_path || pathInput, page);
    } catch (err) {
      setDeleteError(classifyError(err, locale, { context: 'filesystem' }));
    } finally {
      setBusy(false);
    }
  }

  async function handleConfirmBatchDelete() {
    const targets = (listing?.entries || []).filter((e) => selectedPaths.has(e.path));
    if (targets.length === 0) {
      setBatchDeleteModal(false);
      return;
    }
    setBusy(true);
    let deletedTotal = 0;
    let deletedItems = 0;
    const deletedPaths: string[] = [];
    const failures: string[] = [];
    try {
      for (const entry of targets) {
        try {
          const res = await api.fileDelete(
            siteId,
            entry.path,
            entry.type === 'dir' ? batchDeleteRecursive : false
          );
          deletedItems++;
          deletedTotal += res.deleted_count;
          deletedPaths.push(entry.path);
          if (res.resolved_path) deletedPaths.push(res.resolved_path);
          if (activeFile?.resolved_path === entry.path) {
            closeViewer();
          }
        } catch (err) {
          failures.push(`${entry.name}: ${formatErrorHint(err)}`);
        }
      }
      setBatchDeleteModal(false);
      setSelectedPaths(new Set());
      if (deletedItems > 0) {
        onDeletedPaths?.(deletedPaths);
        pushToast(
          t('fm.toast_batch_deleted', { items: deletedItems, total: deletedTotal }),
          'info'
        );
        await loadDir(listing?.resolved_path || pathInput, page);
      }
      if (failures.length > 0) {
        setInlineNoticeError(failures.join('\n'));
      }
    } finally {
      setBusy(false);
    }
  }

  function openArchiveDialog(targets: FsEntry[], fromBatch = false) {
    if (targets.length === 0 || offlineCachedMode) return;
    const baseDir = listing?.resolved_path || pathInput || '/';
    setArchiveTargets(targets);
    setArchiveOutput(joinRemotePath(baseDir, buildDefaultArchiveName(targets)));
    setArchiveLevel(6);
    setArchivePassword('');
    setArchiveIncludeRoot(true);
    setArchiveOverwrite(false);
    setArchiveError('');
    setArchiveFromBatch(fromBatch);
  }

  function closeArchiveDialog() {
    setArchiveTargets([]);
    setArchiveError('');
    setArchivePassword('');
    setArchiveFromBatch(false);
  }

  async function handleArchiveSubmit(e: React.FormEvent) {
    e.preventDefault();
    const trimmedOutput = archiveOutput.trim();
    if (archiveTargets.length === 0 || !trimmedOutput) return;
    setBusy(true);
    setArchiveError('');
    try {
      const res = await api.fileArchive(siteId, {
        paths: archiveTargets.map((item) => item.path),
        output: trimmedOutput,
        format: 'zip',
        level: archiveLevel,
        ...(archivePassword.length > 0 ? { password: archivePassword } : {}),
        include_root: archiveIncludeRoot,
        overwrite: archiveOverwrite,
      });
      pushToast(
        t('fm.archive_toast_success', {
          path: res.archive,
          files: res.files,
          size: fmtSize(res.size, false),
        }),
        'success',
        4000
      );
      const clearSelectionAfter = archiveFromBatch;
      closeArchiveDialog();
      if (clearSelectionAfter) {
        setSelectedPaths(new Set());
      }
      await loadDir(listing?.resolved_path || pathInput, page);
    } catch (err) {
      setArchiveError(classifyError(err, locale, { context: 'filesystem' }));
    } finally {
      setBusy(false);
    }
  }

  return {
    resetDialogSessionState,
    mkdirModal,
    setMkdirModal,
    mkdirPath,
    setMkdirPath,
    mkdirCreateParents,
    setMkdirCreateParents,
    mkdirError,
    setMkdirError,
    handleMkdirSubmit,
    renameTarget,
    setRenameTarget,
    renameNewPath,
    setRenameNewPath,
    renameOverwrite,
    setRenameOverwrite,
    renameError,
    setRenameError,
    openRenameDialog,
    handleRenameSubmit,
    copyTarget,
    copyNewPath,
    setCopyNewPath,
    copyOverwrite,
    setCopyOverwrite,
    copyCreateParents,
    setCopyCreateParents,
    copyRecursive,
    setCopyRecursive,
    copyError,
    openCopyDialog,
    closeCopyDialog,
    handleCopySubmit,
    clipboard,
    stageClipboard,
    clearClipboard,
    pasteClipboardHere,
    archiveInspectPath,
    openArchiveInspector,
    closeArchiveInspector,
    attrTarget,
    setAttrTarget,
    attrMode,
    setAttrMode: handleAttrModeChange,
    attrWindowsReadOnly,
    setAttrWindowsReadOnly: handleAttrWindowsReadOnlyChange,
    attrMtime,
    setAttrMtime,
    attrAtime,
    setAttrAtime: handleAttrAtimeChange,
    attrError,
    openAttrDialog,
    closeAttrDialog,
    handleAttrSubmit,
    newFileModal,
    setNewFileModal,
    newFilePath,
    setNewFilePath,
    newFileContent,
    setNewFileContent,
    createParents,
    setCreateParents,
    newFileError,
    setNewFileError,
    handleCreateFile,
    overwriteConfirm,
    setOverwriteConfirm,
    deleteTarget,
    setDeleteTarget,
    deleteRecursive,
    setDeleteRecursive,
    deleteError,
    setDeleteError,
    handleConfirmDelete,
    batchDeleteModal,
    setBatchDeleteModal,
    batchDeleteRecursive,
    setBatchDeleteRecursive,
    handleConfirmBatchDelete,
    archiveTargets,
    archiveOutput,
    setArchiveOutput,
    archiveLevel,
    setArchiveLevel,
    archivePassword,
    setArchivePassword,
    archiveIncludeRoot,
    setArchiveIncludeRoot,
    archiveOverwrite,
    setArchiveOverwrite,
    archiveError,
    openArchiveDialog,
    closeArchiveDialog,
    handleArchiveSubmit,
  };
}
