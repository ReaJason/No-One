import type React from 'react';
import { useEffect, useRef, useState } from 'react';

import { MAX_ASYNC_UPLOAD_BYTES, api, formatErrorHint } from '@/api';
import type { OverwriteConfirmState } from '@/components/file-manager/FileManagerDialogs';
import { isSameRemotePath, joinRemotePath } from '@/components/file-manager/pathUtils';
import { pushToast } from '@/components/ui/toast';
import {
  useSiteTransferSelector,
  type SiteTransfersController,
  type UploadQueueItem,
} from '@/hooks/useSiteTransfers';
import type { TranslateFn } from '@/lib/i18n';
import type { FsEntry, FsListResponse } from '@/types';
import { formatCollisionPreview } from './controllerHelpers';

export interface UseFileManagerTransfersParams {
  siteId: string;
  offlineCachedMode: boolean;
  transfers: SiteTransfersController | undefined;
  listing: FsListResponse | null;
  page: number;
  pageSize: number;
  sortBy: 'name' | 'size' | 'mtime';
  order: 'asc' | 'desc';
  setInlineNoticeError: React.Dispatch<React.SetStateAction<string>>;
  setOverwriteConfirm: React.Dispatch<React.SetStateAction<OverwriteConfirmState | null>>;
  loadDir: (
    targetPath?: string,
    targetPage?: number,
    targetPageSize?: number,
    targetSort?: 'name' | 'size' | 'mtime',
    targetOrder?: 'asc' | 'desc',
    isAutoInit?: boolean,
    silent?: boolean
  ) => Promise<void>;
  t: TranslateFn;
}

export function useFileManagerTransfers({
  siteId,
  offlineCachedMode,
  transfers,
  listing,
  page,
  pageSize,
  sortBy,
  order,
  setInlineNoticeError,
  setOverwriteConfirm,
  loadDir,
  t,
}: UseFileManagerTransfersParams) {
  const uploadInputRef = useRef<HTMLInputElement | null>(null);
  const [dragOver, setDragOver] = useState(false);
  const [transferSettingsOpen, setTransferSettingsOpen] = useState(false);

  const lastUploadCompletion = useSiteTransferSelector(
    transfers,
    (state) => state.lastUploadCompletion
  );

  const refreshContextRef = useRef({
    loadDir,
    listingResolvedPath: listing?.resolved_path,
    page,
    pageSize,
    sortBy,
    order,
    offlineCachedMode,
    lastUploadCompletion,
  });
  refreshContextRef.current = {
    loadDir,
    listingResolvedPath: listing?.resolved_path,
    page,
    pageSize,
    sortBy,
    order,
    offlineCachedMode,
    lastUploadCompletion,
  };

  useEffect(() => {
    const cur = refreshContextRef.current;
    if (!cur.lastUploadCompletion || cur.offlineCachedMode || !cur.listingResolvedPath) return;
    if (isSameRemotePath(cur.listingResolvedPath, cur.lastUploadCompletion.dir)) {
      void cur.loadDir(
        cur.listingResolvedPath,
        cur.page,
        cur.pageSize,
        cur.sortBy,
        cur.order,
        false,
        true
      );
    }
  }, [lastUploadCompletion?.nonce]);

  async function downloadFileToBrowser(entry: FsEntry) {
    try {
      const res = await api.fileDownloadBrowser(siteId, entry.path);
      if (res.status === 'saved') {
        pushToast(t('fm.toast_downloaded', { name: entry.name }), 'success');
      }
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    }
  }

  function handleBrowserDownload(entry: FsEntry) {
    if (offlineCachedMode) return;
    if (transfers) {
      void transfers.enqueueDownload({
        remotePath: entry.path,
        destination: 'browser',
        saveAs: entry.name,
      });
      return;
    }
    void downloadFileToBrowser(entry);
  }

  async function downloadFileToWorkspace(entry: FsEntry) {
    try {
      const res = await api.fileDownloadSave(siteId, entry.path, entry.name);
      pushToast(
        t('fm.toast_saved_workspace', {
          path: res.local_path,
          chunks: res.chunks,
          algo: t('fm.checksum_sha256'),
          hash: (res.sha256 || '').slice(0, 16),
        }),
        'success',
        4500
      );
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    }
  }

  function handleSaveDownloadToWorkspace(entry: FsEntry) {
    if (offlineCachedMode) return;
    if (transfers) {
      void transfers.enqueueDownload({
        remotePath: entry.path,
        destination: 'workspace',
        saveAs: entry.name,
      });
      return;
    }
    void downloadFileToWorkspace(entry);
  }

  async function uploadItemsSequentially(items: UploadQueueItem[]) {
    for (const item of items) {
      try {
        const res = await api.fileUpload(siteId, item.remotePath, item.file, true, undefined, {
          overwrite: item.overwrite ?? true,
        });
        pushToast(
          t('fm.toast_uploaded_one', {
            path: res.resolved_path,
            chunks: res.chunks,
            bytes: res.received_bytes,
            algo: t('fm.checksum_sha256'),
            hash: (res.sha256 || '').slice(0, 16),
          }),
          'success',
          4500
        );
      } catch (err) {
        pushToast(formatErrorHint(err), 'error', 5000);
      }
    }
    if (listing?.resolved_path) {
      await loadDir(listing.resolved_path, page, pageSize, sortBy, order, false, true);
    }
  }

  function dispatchAsyncUploads(items: UploadQueueItem[]) {
    if (items.length === 0) return;
    if (!transfers) {
      void uploadItemsSequentially(items);
      return;
    }
    void transfers.enqueueUploads(items, {
      onConflict: ({ item, remaining }) => {
        setOverwriteConfirm({
          title: t('fm.overwrite_remote_one'),
          description: t('fm.overwrite_remote_desc', {
            names: item.file.name,
            dir: listing?.resolved_path || '',
          }),
          onConfirm: async () => {
            setOverwriteConfirm(null);
            dispatchAsyncUploads([
              { ...item, overwrite: true, conflictPolicy: 'overwrite' },
              ...remaining,
            ]);
          },
        });
      },
    });
  }

  function queueMultiUpload(files: File[]) {
    if (!listing || offlineCachedMode || files.length === 0) return;
    const validFiles: File[] = [];
    const oversizedNames: string[] = [];
    for (const file of files) {
      if (file.size > MAX_ASYNC_UPLOAD_BYTES) {
        oversizedNames.push(file.name);
        continue;
      }
      validFiles.push(file);
    }
    if (oversizedNames.length > 0) {
      setInlineNoticeError(t('fm.toast_upload_too_large', { name: oversizedNames.join(', ') }));
    }
    if (validFiles.length === 0) return;

    const activeConflictPolicy = transfers?.getSnapshot().settings.conflictPolicy ?? 'ask';
    const existingNames = new Set(listing.entries.map((it) => it.name));
    if (activeConflictPolicy !== 'ask') {
      const items: UploadQueueItem[] = validFiles.map((file) => ({
        remotePath: joinRemotePath(listing.resolved_path, file.name),
        file,
        conflictPolicy: activeConflictPolicy,
        overwrite: activeConflictPolicy === 'overwrite',
      }));
      dispatchAsyncUploads(items);
      return;
    }

    const items: UploadQueueItem[] = validFiles.map((file) => ({
      remotePath: joinRemotePath(listing.resolved_path, file.name),
      file,
      overwrite: existingNames.has(file.name),
    }));
    const collisions = items.filter((it) => it.overwrite);
    if (collisions.length > 0) {
      const displayNames = formatCollisionPreview(collisions.map((c) => c.file.name));
      setOverwriteConfirm({
        title:
          collisions.length === 1
            ? t('fm.overwrite_remote_one')
            : t('fm.overwrite_remote_many', { count: collisions.length }),
        description: t('fm.overwrite_remote_desc', {
          names: displayNames,
          dir: listing.resolved_path,
        }),
        onConfirm: async () => {
          setOverwriteConfirm(null);
          dispatchAsyncUploads(items);
        },
      });
      return;
    }
    dispatchAsyncUploads(items);
  }

  function handleUploadChange(e: React.ChangeEvent<HTMLInputElement>) {
    const files = Array.from(e.target.files || []);
    e.target.value = '';
    if (files.length > 0) queueMultiUpload(files);
  }

  function handleDrop(e: React.DragEvent) {
    e.preventDefault();
    setDragOver(false);
    if (offlineCachedMode || !listing) return;
    const rawItems = Array.from(e.dataTransfer.items || []);
    if (rawItems.length > 0) {
      const files: File[] = [];
      let skippedDirectory = false;
      for (const dtItem of rawItems) {
        if (dtItem.kind !== 'file') continue;
        const entry = (
          dtItem as DataTransferItem & { webkitGetAsEntry?: () => { isDirectory?: boolean } | null }
        ).webkitGetAsEntry?.();
        if (entry?.isDirectory) {
          skippedDirectory = true;
          continue;
        }
        const f = dtItem.getAsFile();
        if (f) files.push(f);
      }
      if (skippedDirectory) {
        setInlineNoticeError(t('fm.toast_upload_dir_unsupported'));
      }
      if (files.length > 0) queueMultiUpload(files);
      return;
    }
    const files = Array.from(e.dataTransfer.files || []);
    if (files.length > 0) queueMultiUpload(files);
  }

  return {
    dragOver,
    setDragOver,
    transferSettingsOpen,
    setTransferSettingsOpen,
    uploadInputRef,
    handleBrowserDownload,
    handleSaveDownloadToWorkspace,
    handleUploadChange,
    handleDrop,
  };
}
