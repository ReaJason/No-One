import { useCallback, useEffect, useRef, useState } from 'react';

import { ApiError, MAX_ASYNC_UPLOAD_BYTES, api, formatErrorHint } from '@/api';
import { getParentRemotePath, getRemoteBaseName } from '@/components/file-manager/pathUtils';
import { pushToast } from '@/components/ui/toast';
import { useI18n, type TranslateFn } from '@/lib/i18n';
import {
  DEFAULT_TRANSFER_SETTINGS,
  TRANSFER_SETTINGS_STORAGE_KEY,
  chunkSizeBytesFromKiB,
  effectiveChecksumAlgorithm,
  formatChunkSize,
  loadTransferSettings,
  normalizeTransferSettings,
  saveTransferSettings,
} from '@/lib/transferSettings';
import { postSyncMessage, subscribeSyncMessages } from '@/lib/windowSync';
import type {
  ChecksumAlgorithm,
  FileTransferSettings,
  FileTransferSummary,
  FileTransferTask,
  Site,
  TransferDestination,
} from '@/types';

const EMPTY_SUMMARY: FileTransferSummary = {
  total: 0,
  active: 0,
  queued: 0,
  running: 0,
  completed: 0,
  failed: 0,
  canceled: 0,
};

export interface UploadQueueItem {
  remotePath: string;
  file: File;
  overwrite?: boolean;
}

export interface UploadConflict {
  item: UploadQueueItem;
  remaining: UploadQueueItem[];
}

interface UploadBatchTracker {
  total: number;
  taskIds: Set<string>;
  succeeded: FileTransferTask[];
  failed: FileTransferTask[];
  canceled: number;
}

const AUTO_EXPORTED_STORAGE_KEY = 'noone-auto-exported-transfers';
const MAX_STORED_AUTO_EXPORTED_IDS = 200;

function readStoredAutoExportedIds(): string[] {
  try {
    const raw = localStorage.getItem(AUTO_EXPORTED_STORAGE_KEY);
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    return parsed.filter((item): item is string => typeof item === 'string');
  } catch {
    return [];
  }
}

function claimStoredAutoExport(taskId: string): boolean {
  try {
    const ids = readStoredAutoExportedIds();
    if (ids.includes(taskId)) return false;
    ids.push(taskId);
    const trimmed = ids.length > MAX_STORED_AUTO_EXPORTED_IDS
      ? ids.slice(ids.length - MAX_STORED_AUTO_EXPORTED_IDS)
      : ids;
    localStorage.setItem(AUTO_EXPORTED_STORAGE_KEY, JSON.stringify(trimmed));
    return true;
  } catch {
    return true;
  }
}

function releaseStoredAutoExport(taskId: string): void {
  try {
    const ids = readStoredAutoExportedIds();
    const next = ids.filter((id) => id !== taskId);
    if (next.length !== ids.length) {
      localStorage.setItem(AUTO_EXPORTED_STORAGE_KEY, JSON.stringify(next));
    }
  } catch {
    // ignore storage errors
  }
}

function isTerminal(status: FileTransferTask['status']): boolean {
  return status === 'completed' || status === 'failed' || status === 'canceled';
}

export function checksumLabel(algo: ChecksumAlgorithm, t: TranslateFn): string {
  if (algo === 'md5') return t('fm.checksum_md5');
  if (algo === 'sha256') return t('fm.checksum_sha256');
  return t('fm.checksum_none');
}

export interface SiteTransfersController {
  transfers: FileTransferTask[];
  summary: FileTransferSummary;
  loading: boolean;
  settings: FileTransferSettings;
  lastUploadCompletion: { dir: string; nonce: number } | null;
  updateSettings: (patch: Partial<FileTransferSettings>) => void;
  resetSettings: () => void;
  refresh: (silent?: boolean) => Promise<void>;
  enqueueUploads: (
    items: UploadQueueItem[],
    options?: {
      overrideSettings?: FileTransferSettings;
      onConflict?: (conflict: UploadConflict) => void;
    }
  ) => Promise<FileTransferTask[]>;
  enqueueDownload: (params: {
    remotePath: string;
    destination: Exclude<TransferDestination, 'remote'>;
    saveAs?: string;
    overrideSettings?: FileTransferSettings;
  }) => Promise<FileTransferTask | null>;
  cancelTask: (taskId: string) => Promise<void>;
  retryTask: (taskId: string, useCurrentSettings?: boolean) => Promise<void>;
  deleteTask: (taskId: string) => Promise<void>;
  clearFinished: () => Promise<void>;
  exportArtifact: (task: FileTransferTask, autoTrigger?: boolean) => Promise<void>;
}

export function useSiteTransfers(
  site: Site | null,
  offlineCachedMode: boolean,
  onOpenTransfersPage?: () => void
): SiteTransfersController {
  const { t } = useI18n();
  const [transfers, setTransfers] = useState<FileTransferTask[]>([]);
  const [summary, setSummary] = useState<FileTransferSummary>(EMPTY_SUMMARY);
  const [loading, setLoading] = useState(false);
  const [settings, setSettings] = useState<FileTransferSettings>(loadTransferSettings);
  const [lastUploadCompletion, setLastUploadCompletion] = useState<{
    dir: string;
    nonce: number;
  } | null>(null);

  const siteId = site?.id || '';
  const canPoll = Boolean(siteId && !site?.archived_at && site?.runtime !== 'asp' && !offlineCachedMode);

  const prevStatusRef = useRef<Map<string, FileTransferTask['status']>>(new Map());
  const localEnqueuedRef = useRef<Set<string>>(new Set());
  const initializedRef = useRef(false);
  const batchesRef = useRef<Map<string, UploadBatchTracker>>(new Map());
  const taskToBatchRef = useRef<Map<string, string>>(new Map());
  const autoExportedRef = useRef<Set<string>>(new Set());
  const settingsRef = useRef(settings);
  settingsRef.current = settings;
  const openTransfersRef = useRef(onOpenTransfersPage);
  openTransfersRef.current = onOpenTransfersPage;
  const pollTimerRef = useRef<number | null>(null);
  const activeCountRef = useRef(0);
  const refreshSeqRef = useRef(0);
  const siteIdRef = useRef(siteId);
  siteIdRef.current = siteId;
  const deletedRef = useRef(false);

  useEffect(() => {
    deletedRef.current = false;
    refreshSeqRef.current++;
    setTransfers([]);
    setSummary(EMPTY_SUMMARY);
    setLastUploadCompletion(null);
    prevStatusRef.current.clear();
    localEnqueuedRef.current.clear();
    initializedRef.current = false;
    batchesRef.current.clear();
    taskToBatchRef.current.clear();
    autoExportedRef.current.clear();
  }, [siteId]);

  useEffect(() => {
    const onStorage = (ev: StorageEvent) => {
      if (ev.key === TRANSFER_SETTINGS_STORAGE_KEY) {
        setSettings(loadTransferSettings());
      }
    };
    window.addEventListener('storage', onStorage);
    return () => window.removeEventListener('storage', onStorage);
  }, []);

  const updateSettings = useCallback((patch: Partial<FileTransferSettings>) => {
    setSettings((prev) => {
      const next = normalizeTransferSettings({ ...prev, ...patch });
      saveTransferSettings(next);
      return next;
    });
  }, []);

  const resetSettings = useCallback(() => {
    const next = { ...DEFAULT_TRANSFER_SETTINGS };
    saveTransferSettings(next);
    setSettings(next);
  }, []);

  const exportArtifact = useCallback(
    async (task: FileTransferTask, autoTrigger = false) => {
      if (!siteId) return;
      const filename = getRemoteBaseName(task.save_as || task.file_name || 'download.bin');
      try {
        const res = await api.exportFileTransferArtifact(siteId, task.id, filename, {
          autoTrigger,
        });
        if (res.status === 'canceled') {
          pushToast(t('xfer.toast_save_canceled', { name: filename }), 'info');
          return;
        }
        if (res.path) {
          pushToast(t('xfer.toast_saved_local', { name: filename, path: res.path }), 'success');
        } else {
          pushToast(t('fm.toast_downloaded', { name: filename }), 'success');
        }
      } catch (err) {
        pushToast(formatErrorHint(err), 'error', 5000);
      }
    },
    [siteId, t]
  );

  const emitSingleUploadFinishedToast = useCallback(
    (task: FileTransferTask) => {
      if (task.status === 'completed') {
        if (task.checksum_verified && task.checksum) {
          pushToast(
            t('fm.toast_uploaded_one', {
              path: task.resolved_remote_path || task.remote_path,
              chunks: task.completed_chunks,
              bytes: task.total_bytes,
              algo: checksumLabel(task.checksum_algorithm, t),
              hash: task.checksum.slice(0, 16),
            }),
            'success',
            4500
          );
        } else {
          pushToast(
            t('fm.toast_uploaded_one_noverify', {
              path: task.resolved_remote_path || task.remote_path,
              chunks: task.completed_chunks,
              bytes: task.total_bytes,
            }),
            'success',
            4500
          );
        }
        return;
      }
      if (task.status === 'failed') {
        const errHint = task.error_code
          ? formatErrorHint(new ApiError(task.error_code, task.error_message || task.error_code, 0))
          : task.error_message || 'transfer failed';
        pushToast(
          t('xfer.toast_transfer_failed', { name: task.file_name, error: errHint }),
          'error',
          6500,
          openTransfersRef.current
            ? {
                label: t('xfer.toast_open_transfers_btn'),
                onClick: () => openTransfersRef.current?.(),
              }
            : undefined
        );
      }
    },
    [t]
  );

  const tryFinalizeBatch = useCallback(
    (batchId: string): boolean => {
      const batch = batchesRef.current.get(batchId);
      if (!batch) return false;
      if (batch.total <= 0) {
        batchesRef.current.delete(batchId);
        return true;
      }
      const doneCount = batch.succeeded.length + batch.failed.length + batch.canceled;
      if (doneCount < batch.total) {
        return false;
      }
      batchesRef.current.delete(batchId);
      if (batch.total === 1) {
        const onlyTask = batch.succeeded[0] || batch.failed[0];
        if (onlyTask) {
          emitSingleUploadFinishedToast(onlyTask);
        }
        return true;
      }
      const partialSuffix =
        batch.succeeded.length > 0
          ? t('fm.toast_upload_partial_suffix', { count: batch.succeeded.length })
          : '';
      if (batch.failed.length > 0) {
        pushToast(
          t('fm.toast_upload_batch_failed', {
            failed: batch.failed.length,
            total: batch.total,
            error: batch.failed[0].error_message || batch.failed[0].error_code || '',
            partial: partialSuffix,
          }),
          'error',
          6500,
          openTransfersRef.current
            ? {
                label: t('xfer.toast_open_transfers_btn'),
                onClick: () => openTransfersRef.current?.(),
              }
            : undefined
        );
      } else if (batch.canceled > 0) {
        pushToast(t('fm.toast_upload_cancelled', { partial: partialSuffix }), 'info', 4000);
      } else {
        pushToast(
          t('fm.toast_uploaded_many', {
            ok: batch.succeeded.length,
            total: batch.total,
            names: batch.succeeded.map((s) => s.file_name).join(', '),
          }),
          'success',
          4500
        );
      }
      return true;
    },
    [emitSingleUploadFinishedToast, t]
  );

  const handleTaskFinished = useCallback(
    (task: FileTransferTask) => {
      const batchId = taskToBatchRef.current.get(task.id);
      if (task.direction === 'upload' && task.status === 'completed') {
        setLastUploadCompletion({
          dir: getParentRemotePath(task.resolved_remote_path || task.remote_path),
          nonce: Date.now() + Math.random(),
        });
      }

      if (batchId) {
        taskToBatchRef.current.delete(task.id);
        const batch = batchesRef.current.get(batchId);
        if (batch) {
          if (task.status === 'completed') batch.succeeded.push(task);
          else if (task.status === 'failed') batch.failed.push(task);
          else if (task.status === 'canceled') batch.canceled++;
          tryFinalizeBatch(batchId);
          return;
        }
      }

      if (task.status === 'completed') {
        if (task.direction === 'upload') {
          emitSingleUploadFinishedToast(task);
          return;
        }

        if (task.destination === 'workspace') {
          if (task.checksum_verified && task.checksum) {
            pushToast(
              t('fm.toast_saved_workspace', {
                path: task.local_path || task.save_as || task.file_name,
                chunks: task.completed_chunks,
                algo: checksumLabel(task.checksum_algorithm, t),
                hash: task.checksum.slice(0, 16),
              }),
              'success',
              4500
            );
          } else {
            pushToast(
              t('fm.toast_saved_workspace_noverify', {
                path: task.local_path || task.save_as || task.file_name,
                chunks: task.completed_chunks,
              }),
              'success',
              4500
            );
          }
          return;
        }

        if (task.destination === 'browser' && task.artifact_available) {
          if (settingsRef.current.autoSaveBrowserDownloads) {
            if (!autoExportedRef.current.has(task.id) && claimStoredAutoExport(task.id)) {
              autoExportedRef.current.add(task.id);
              postSyncMessage({ type: 'transfer-exported', siteId: siteIdRef.current, taskId: task.id });
              void exportArtifact(task, true);
            }
          } else {
            pushToast(
              t('xfer.toast_download_ready', { name: task.file_name }),
              'success',
              6000,
              {
                label: t('xfer.toast_save_local_btn'),
                onClick: () => void exportArtifact(task, false),
              }
            );
          }
        }
        return;
      }

      if (task.status === 'failed') {
        emitSingleUploadFinishedToast(task);
      }
    },
    [emitSingleUploadFinishedToast, exportArtifact, t, tryFinalizeBatch]
  );

  const applyListResponse = useCallback(
    (res: { transfers: FileTransferTask[]; summary: FileTransferSummary }) => {
      const nextList = res.transfers || [];
      const nextSummary = res.summary || EMPTY_SUMMARY;

      for (const task of nextList) {
        const prev = prevStatusRef.current.get(task.id);
        const shouldNotify = initializedRef.current || localEnqueuedRef.current.has(task.id);
        if (shouldNotify && prev && !isTerminal(prev) && isTerminal(task.status)) {
          localEnqueuedRef.current.delete(task.id);
          handleTaskFinished(task);
        }
      }
      const nextMap = new Map<string, FileTransferTask['status']>();
      for (const task of nextList) {
        nextMap.set(task.id, task.status);
      }
      prevStatusRef.current = nextMap;
      initializedRef.current = true;
      activeCountRef.current = nextSummary.active;
      setTransfers(nextList);
      setSummary(nextSummary);
    },
    [handleTaskFinished]
  );

  const refresh = useCallback(
    async (silent = true) => {
      if (!canPoll || deletedRef.current) return;
      const targetSiteId = siteId;
      const seq = ++refreshSeqRef.current;
      if (!silent) setLoading(true);
      try {
        const res = await api.listFileTransfers(targetSiteId);
        if (seq !== refreshSeqRef.current || siteIdRef.current !== targetSiteId) return;
        applyListResponse(res);
      } catch {
        // ignore transient poll failures
      } finally {
        if (!silent && seq === refreshSeqRef.current) setLoading(false);
      }
    },
    [applyListResponse, canPoll, siteId]
  );

  useEffect(() => {
    if (!canPoll) return;
    void refresh(false);
  }, [canPoll, refresh]);

  // Adaptive chained polling: wait for the current poll to finish before scheduling the next 400ms tick.
  useEffect(() => {
    if (pollTimerRef.current !== null) {
      window.clearTimeout(pollTimerRef.current);
      pollTimerRef.current = null;
    }
    if (!canPoll || summary.active <= 0) return;
    let cancelled = false;
    const schedule = () => {
      pollTimerRef.current = window.setTimeout(async () => {
        pollTimerRef.current = null;
        if (cancelled) return;
        await refresh(true);
        if (!cancelled && activeCountRef.current > 0) {
          schedule();
        }
      }, 400);
    };
    schedule();
    return () => {
      cancelled = true;
      if (pollTimerRef.current !== null) {
        window.clearTimeout(pollTimerRef.current);
        pollTimerRef.current = null;
      }
    };
  }, [canPoll, refresh, summary.active]);

  useEffect(() => {
    if (!canPoll) return;
    const unsub = subscribeSyncMessages((msg) => {
      if (msg.type === 'site-deleted' && msg.siteId === siteId) {
        deletedRef.current = true;
        refreshSeqRef.current++;
        if (pollTimerRef.current !== null) {
          window.clearTimeout(pollTimerRef.current);
          pollTimerRef.current = null;
        }
      } else if (msg.type === 'transfers-changed' && msg.siteId === siteId) {
        void refresh(true);
      } else if (msg.type === 'transfer-exported' && msg.siteId === siteId) {
        autoExportedRef.current.add(msg.taskId);
      }
    });
    const onFocus = () => {
      void refresh(true);
    };
    window.addEventListener('focus', onFocus);
    return () => {
      unsub();
      window.removeEventListener('focus', onFocus);
    };
  }, [canPoll, refresh, siteId]);

  const enqueueUploads = useCallback(
    async (
      items: UploadQueueItem[],
      options?: {
        overrideSettings?: FileTransferSettings;
        onConflict?: (conflict: UploadConflict) => void;
      }
    ): Promise<FileTransferTask[]> => {
      if (!siteId || items.length === 0) return [];
      const eligibleItems: UploadQueueItem[] = [];
      for (const item of items) {
        if (item.file.size > MAX_ASYNC_UPLOAD_BYTES) {
          pushToast(t('fm.toast_upload_too_large', { name: item.file.name }), 'error', 5000);
          continue;
        }
        eligibleItems.push(item);
      }
      if (eligibleItems.length === 0) return [];

      const activeSettings = options?.overrideSettings || settingsRef.current;
      const chunkSize = chunkSizeBytesFromKiB(activeSettings.chunkSizeKiB);
      const checksumAlgorithm = effectiveChecksumAlgorithm(activeSettings);

      const batchId = eligibleItems.length > 1 ? `batch-${Date.now()}-${Math.random()}` : '';
      const created: FileTransferTask[] = [];

      if (batchId) {
        batchesRef.current.set(batchId, {
          total: eligibleItems.length,
          taskIds: new Set(),
          succeeded: [],
          failed: [],
          canceled: 0,
        });
      }

      for (let i = 0; i < eligibleItems.length; i++) {
        const item = eligibleItems[i];
        try {
          const { transfer } = await api.startFileUploadTransfer(siteId, item.remotePath, item.file, {
            createParents: activeSettings.createParents,
            overwrite: item.overwrite ?? true,
            chunkSize,
            checksumAlgorithm,
            verifyChecksum: activeSettings.verifyChecksum,
          });
          created.push(transfer);
          localEnqueuedRef.current.add(transfer.id);
          if (!prevStatusRef.current.has(transfer.id)) {
            prevStatusRef.current.set(transfer.id, isTerminal(transfer.status) ? 'running' : transfer.status);
          }
          if (batchId) {
            const batch = batchesRef.current.get(batchId);
            if (batch) {
              batch.taskIds.add(transfer.id);
              taskToBatchRef.current.set(transfer.id, batchId);
            }
          }
        } catch (err) {
          if (
            !(item.overwrite ?? true) &&
            err instanceof ApiError &&
            err.code === 'already_exists' &&
            options?.onConflict
          ) {
            if (batchId) {
              const batch = batchesRef.current.get(batchId);
              if (batch) {
                batch.total = created.length;
                tryFinalizeBatch(batchId);
              }
            }
            options.onConflict({ item, remaining: eligibleItems.slice(i + 1) });
            break;
          }
          pushToast(formatErrorHint(err), 'error', 5000);
          if (batchId) {
            const batch = batchesRef.current.get(batchId);
            if (batch) {
              batch.total = Math.max(0, batch.total - 1);
              tryFinalizeBatch(batchId);
            }
          }
        }
      }

      if (created.length > 0) {
        postSyncMessage({ type: 'transfers-changed', siteId });
        await refresh(true);
      }
      return created;
    },
    [refresh, siteId, t, tryFinalizeBatch]
  );

  const enqueueDownload = useCallback(
    async (params: {
      remotePath: string;
      destination: Exclude<TransferDestination, 'remote'>;
      saveAs?: string;
      overrideSettings?: FileTransferSettings;
    }): Promise<FileTransferTask | null> => {
      if (!siteId) return null;
      const activeSettings = params.overrideSettings || settingsRef.current;
      const chunkSize = chunkSizeBytesFromKiB(activeSettings.chunkSizeKiB);
      const checksumAlgorithm = effectiveChecksumAlgorithm(activeSettings);

      try {
        const { transfer } = await api.startFileDownloadTransfer(siteId, {
          path: params.remotePath,
          destination: params.destination,
          save_as: params.saveAs,
          chunk_size: chunkSize,
          checksum_algorithm: checksumAlgorithm,
          verify_checksum: activeSettings.verifyChecksum,
        });
        localEnqueuedRef.current.add(transfer.id);
        if (!prevStatusRef.current.has(transfer.id)) {
          prevStatusRef.current.set(transfer.id, isTerminal(transfer.status) ? 'running' : transfer.status);
        }
        postSyncMessage({ type: 'transfers-changed', siteId });
        await refresh(true);
        return transfer;
      } catch (err) {
        pushToast(formatErrorHint(err), 'error', 5000);
        return null;
      }
    },
    [refresh, siteId]
  );

  const cancelTask = useCallback(
    async (taskId: string) => {
      if (!siteId) return;
      try {
        const { transfer } = await api.cancelFileTransfer(siteId, taskId);
        pushToast(t('xfer.toast_transfer_canceled', { name: transfer.file_name }), 'info');
        postSyncMessage({ type: 'transfers-changed', siteId });
        await refresh(true);
      } catch (err) {
        pushToast(formatErrorHint(err), 'error');
      }
    },
    [refresh, siteId, t]
  );

  const retryTask = useCallback(
    async (taskId: string, useCurrentSettings = true) => {
      if (!siteId) return;
      const activeSettings = settingsRef.current;
      const chunkSize = chunkSizeBytesFromKiB(activeSettings.chunkSizeKiB);
      const checksumAlgorithm = effectiveChecksumAlgorithm(activeSettings);
      try {
        const { transfer } = await api.retryFileTransfer(
          siteId,
          taskId,
          useCurrentSettings
            ? {
                chunk_size: chunkSize,
                checksum_algorithm: checksumAlgorithm,
                verify_checksum: activeSettings.verifyChecksum,
              }
            : undefined
        );
        localEnqueuedRef.current.add(transfer.id);
        prevStatusRef.current.set(transfer.id, 'queued');
        autoExportedRef.current.delete(transfer.id);
        releaseStoredAutoExport(transfer.id);
        pushToast(
          t('xfer.toast_transfer_retried', {
            name: transfer.file_name,
            chunk: formatChunkSize(transfer.chunk_size),
            checksum: checksumLabel(transfer.checksum_algorithm, t),
          }),
          'info'
        );
        postSyncMessage({ type: 'transfers-changed', siteId });
        await refresh(true);
      } catch (err) {
        pushToast(formatErrorHint(err), 'error', 5000);
      }
    },
    [refresh, siteId, t]
  );

  const deleteTask = useCallback(
    async (taskId: string) => {
      if (!siteId) return;
      try {
        await api.deleteFileTransfer(siteId, taskId);
        prevStatusRef.current.delete(taskId);
        localEnqueuedRef.current.delete(taskId);
        autoExportedRef.current.delete(taskId);
        releaseStoredAutoExport(taskId);
        postSyncMessage({ type: 'transfers-changed', siteId });
        await refresh(true);
      } catch (err) {
        pushToast(formatErrorHint(err), 'error');
      }
    },
    [refresh, siteId]
  );

  const clearFinished = useCallback(async () => {
    if (!siteId) return;
    try {
      const res = await api.clearFinishedFileTransfers(siteId);
      if (res.removed_count > 0) {
        pushToast(t('xfer.toast_cleared', { count: res.removed_count }), 'info');
      }
      postSyncMessage({ type: 'transfers-changed', siteId });
      await refresh(true);
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    }
  }, [refresh, siteId, t]);

  return {
    transfers,
    summary,
    loading,
    settings,
    lastUploadCompletion,
    updateSettings,
    resetSettings,
    refresh,
    enqueueUploads,
    enqueueDownload,
    cancelTask,
    retryTask,
    deleteTask,
    clearFinished,
    exportArtifact,
  };
}
