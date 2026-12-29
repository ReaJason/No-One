import { useCallback, useEffect, useMemo, useRef, useSyncExternalStore } from 'react';

import { ApiError, MAX_ASYNC_UPLOAD_BYTES, api, formatErrorHint } from '@/api';
import {
  fmtSize,
  getParentRemotePath,
  getRemoteBaseName,
} from '@/components/file-manager/pathUtils';
import { dismissNotificationFromScreen, pushNotification } from '@/components/ui/notifications';
import { pushToast } from '@/components/ui/toast';
import { useI18n, type LocaleMode, type TranslateFn } from '@/lib/i18n';
import {
  EMPTY_TRANSFER_STATE,
  SiteTransferStore,
  areTransferBadgeCountsEqual,
  createMemoizedSelector,
  selectTransferBadgeCounts,
  type SiteTransferState,
  type TransferBadgeCounts,
} from '@/lib/site/siteTransferStore';
import {
  TRANSFER_SETTINGS_CHANGED_EVENT,
  TRANSFER_SETTINGS_STORAGE_KEY,
  buildTransferWireOptions,
  effectiveChecksumAlgorithm,
  formatChunkRange,
  formatChunkSize,
  isEffectiveForceUnary,
} from '@/lib/transferSettings';
import { postSyncMessage, subscribeSyncMessages } from '@/lib/windowSync';
import type {
  ChecksumAlgorithm,
  FileTransferSettings,
  FileTransferTask,
  Site,
  SiteTransferPreferences,
  TransferConflictPolicy,
  TransferDestination,
} from '@/types';

export {
  EMPTY_TRANSFER_STATE,
  areTransferBadgeCountsEqual,
  selectTransferBadgeCounts,
  type SiteTransferState,
  type TransferBadgeCounts,
};

export interface UploadQueueItem {
  remotePath: string;
  file: File;
  overwrite?: boolean;
  conflictPolicy?: TransferConflictPolicy;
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
const NOOP_UNSUBSCRIBE = () => {};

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
    const trimmed =
      ids.length > MAX_STORED_AUTO_EXPORTED_IDS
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

export function checksumLabel(algo: ChecksumAlgorithm, t: TranslateFn): string {
  if (algo === 'md5') return t('fm.checksum_md5');
  if (algo === 'sha256') return t('fm.checksum_sha256');
  return t('fm.checksum_none');
}

export function formatTransferConfigSummary(
  settings: FileTransferSettings,
  t: TranslateFn
): string {
  const chunkPart = settings.randomChunkSize
    ? formatChunkRange(settings.minChunkSizeKiB * 1024, settings.maxChunkSizeKiB * 1024)
    : formatChunkSize(settings.chunkSizeKiB * 1024);
  const retriesSummary =
    settings.chunkMaxRetries > 0
      ? t('xfer.config_retries_badge', { count: settings.chunkMaxRetries })
      : t('xfer.config_retries_off');
  const parts = [chunkPart, checksumLabel(effectiveChecksumAlgorithm(settings), t), retriesSummary];
  if (settings.delayEnabled) {
    parts.push(`${settings.minDelayMs}~${settings.maxDelayMs}ms`);
  }
  if (isEffectiveForceUnary(settings)) {
    parts.push('Unary');
  }
  if (settings.maxRateKiBps > 0) {
    parts.push(`${settings.maxRateKiBps} KiB/s`);
  }
  return parts.join(' · ');
}

function formatTaskErrorHint(
  task: Pick<FileTransferTask, 'error_code' | 'error_message'>,
  locale: LocaleMode
): string {
  const code = task.error_code || 'unknown';
  const msg = task.error_message || task.error_code || 'unknown';
  return formatErrorHint(new ApiError(code, msg, 0), locale);
}

export interface SiteTransfersController {
  subscribe: (listener: () => void) => () => void;
  getSnapshot: () => SiteTransferState;
  updateSettings: (patch: Partial<FileTransferSettings>) => void;
  resetSettings: () => void;
  setSiteOverrideEnabled: (enabled: boolean) => void;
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
  cancelTask: (taskId: string) => Promise<boolean>;
  retryTask: (taskId: string, useCurrentSettings?: boolean, restart?: boolean) => Promise<boolean>;
  deleteTask: (taskId: string) => Promise<boolean>;
  clearFinished: () => Promise<boolean>;
  exportArtifact: (task: FileTransferTask, autoTrigger?: boolean) => Promise<void>;
}

export function useSiteTransferSelector<T>(
  transfers: SiteTransfersController | undefined,
  selector: (state: SiteTransferState) => T,
  isEqual: (a: T, b: T) => boolean = Object.is
): T {
  const selectorRef = useRef(selector);
  selectorRef.current = selector;
  const isEqualRef = useRef(isEqual);
  isEqualRef.current = isEqual;

  const memoizedRef = useRef<((state: SiteTransferState) => T) | null>(null);
  if (memoizedRef.current === null) {
    memoizedRef.current = createMemoizedSelector(
      (state) => selectorRef.current(state),
      (a, b) => isEqualRef.current(a, b)
    );
  }

  const subscribe = useCallback(
    (listener: () => void) => (transfers ? transfers.subscribe(listener) : NOOP_UNSUBSCRIBE),
    [transfers]
  );

  const getSnapshot = useCallback((): T => {
    const state = transfers ? transfers.getSnapshot() : EMPTY_TRANSFER_STATE;
    return memoizedRef.current!(state);
  }, [transfers]);

  return useSyncExternalStore(subscribe, getSnapshot, getSnapshot);
}

export function useSiteTransferState(
  transfers: SiteTransfersController | undefined
): SiteTransferState {
  const subscribe = useCallback(
    (listener: () => void) => (transfers ? transfers.subscribe(listener) : NOOP_UNSUBSCRIBE),
    [transfers]
  );

  const getSnapshot = useCallback(
    (): SiteTransferState => (transfers ? transfers.getSnapshot() : EMPTY_TRANSFER_STATE),
    [transfers]
  );

  return useSyncExternalStore(subscribe, getSnapshot, getSnapshot);
}

export interface UseSiteTransfersOptions {
  siteTransferPreferences?: SiteTransferPreferences;
  payloadSplitBytes?: number;
  onUpdateSiteTransferPreferences?: (patch: SiteTransferPreferences) => void;
}

export function useSiteTransfers(
  site: Site | null,
  offlineCachedMode: boolean,
  onOpenTransfersPage?: () => void,
  isOnTransferSurface = true,
  hookOptions?: UseSiteTransfersOptions
): SiteTransfersController {
  const { t, locale } = useI18n();

  const siteId = site?.id || '';
  const canLoadHistory = Boolean(
    siteId && site?.runtime !== 'asp' && (!site?.archived_at || offlineCachedMode)
  );
  const canPoll = canLoadHistory && !offlineCachedMode;

  const tRef = useRef(t);
  tRef.current = t;
  const localeRef = useRef(locale);
  localeRef.current = locale;
  const siteIdRef = useRef(siteId);
  siteIdRef.current = siteId;
  const openTransfersRef = useRef(onOpenTransfersPage);
  openTransfersRef.current = onOpenTransfersPage;
  const onTransferSurfaceRef = useRef(isOnTransferSurface);
  onTransferSurfaceRef.current = isOnTransferSurface;

  const batchesRef = useRef<Map<string, UploadBatchTracker>>(new Map());
  const taskToBatchRef = useRef<Map<string, string>>(new Map());
  const autoExportedRef = useRef<Set<string>>(new Set());

  const storeRef = useRef<SiteTransferStore | null>(null);
  if (storeRef.current === null) {
    storeRef.current = new SiteTransferStore({
      listFileTransfers: (targetSiteId) => api.listFileTransfers(targetSiteId),
      locale,
    });
  }
  const store = storeRef.current;

  const retryTaskRef = useRef<
    (taskId: string, useCurrentSettings?: boolean, restart?: boolean) => Promise<boolean>
  >(async () => false);

  const exportArtifact = useCallback(async (task: FileTransferTask, autoTrigger = false) => {
    const targetSiteId = siteIdRef.current;
    if (!targetSiteId) return;
    const filename = getRemoteBaseName(task.save_as || task.file_name || 'download.bin');
    try {
      const res = await api.exportFileTransferArtifact(targetSiteId, task.id, filename, {
        autoTrigger,
      });
      if (res.status === 'canceled') {
        return;
      }
      if (res.path) {
        pushToast(
          tRef.current('xfer.toast_saved_local', { name: filename, path: res.path }),
          'success'
        );
      } else {
        pushToast(tRef.current('fm.toast_downloaded', { name: filename }), 'success');
      }
    } catch (err) {
      pushToast(formatErrorHint(err), 'error', 5000);
    }
  }, []);

  const shouldUseNotification = useCallback(() => {
    const hidden = typeof document !== 'undefined' && document.hidden;
    return hidden || !onTransferSurfaceRef.current;
  }, []);

  const emitSingleUploadFinishedToast = useCallback(
    (task: FileTransferTask) => {
      const translate = tRef.current;
      const curLocale = localeRef.current;
      if (task.status === 'completed') {
        const message =
          task.checksum_verified && task.checksum
            ? translate('fm.toast_uploaded_one', {
                path: task.resolved_remote_path || task.remote_path,
                chunks: task.completed_chunks,
                bytes: task.total_bytes,
                algo: checksumLabel(task.checksum_algorithm, translate),
                hash: task.checksum.slice(0, 16),
              })
            : translate('fm.toast_uploaded_one_noverify', {
                path: task.resolved_remote_path || task.remote_path,
                chunks: task.completed_chunks,
                bytes: task.total_bytes,
              });

        if (shouldUseNotification()) {
          pushNotification({
            id: `xfer-done-${task.id}`,
            title: translate('xfer.notif_upload_done_title'),
            body: message,
            tone: 'success',
            actions: openTransfersRef.current
              ? [
                  {
                    label: translate('xfer.toast_open_transfers_btn'),
                    primary: true,
                    onClick: () => openTransfersRef.current?.(),
                  },
                ]
              : undefined,
          });
        } else {
          pushToast(message, 'success', 4500);
        }
        return;
      }

      if (task.status === 'failed') {
        const errHint = formatTaskErrorHint(task, curLocale);
        const actions = [];
        if (openTransfersRef.current) {
          actions.push({
            label: translate('xfer.toast_open_transfers_btn'),
            onClick: () => openTransfersRef.current?.(),
          });
        }
        if (task.can_retry) {
          actions.push({
            label: task.resumable
              ? translate('xfer.action_resume')
              : translate('xfer.action_retry'),
            primary: true,
            onClick: () => void retryTaskRef.current(task.id, true, false),
          });
        }
        pushNotification({
          id: `xfer-failed-${task.id}`,
          title: translate('xfer.notif_transfer_failed_title'),
          body: translate('xfer.toast_transfer_failed', { name: task.file_name, error: errHint }),
          tone: 'error',
          requiresDecision: true,
          actions,
        });
      }
    },
    [shouldUseNotification]
  );

  const tryFinalizeBatch = useCallback(
    (batchId: string): boolean => {
      const translate = tRef.current;
      const curLocale = localeRef.current;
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
          ? translate('fm.toast_upload_partial_suffix', { count: batch.succeeded.length })
          : '';
      if (batch.failed.length > 0) {
        pushNotification({
          id: `xfer-batch-failed-${batchId}`,
          title: translate('xfer.notif_transfer_failed_title'),
          body: translate('fm.toast_upload_batch_failed', {
            failed: batch.failed.length,
            total: batch.total,
            error: formatTaskErrorHint(batch.failed[0], curLocale),
            partial: partialSuffix,
          }),
          tone: 'error',
          requiresDecision: true,
          actions: openTransfersRef.current
            ? [
                {
                  label: translate('xfer.toast_open_transfers_btn'),
                  primary: true,
                  onClick: () => openTransfersRef.current?.(),
                },
              ]
            : undefined,
        });
      } else if (batch.canceled > 0) {
        pushToast(translate('fm.toast_upload_cancelled', { partial: partialSuffix }), 'info', 4000);
      } else {
        const message = translate('fm.toast_uploaded_many', {
          ok: batch.succeeded.length,
          total: batch.total,
          names: batch.succeeded.map((s) => s.file_name).join(', '),
        });
        if (shouldUseNotification()) {
          pushNotification({
            id: `xfer-batch-done-${batchId}`,
            title: translate('xfer.notif_upload_done_title'),
            body: message,
            tone: 'success',
            actions: openTransfersRef.current
              ? [
                  {
                    label: translate('xfer.toast_open_transfers_btn'),
                    primary: true,
                    onClick: () => openTransfersRef.current?.(),
                  },
                ]
              : undefined,
          });
        } else {
          pushToast(message, 'success', 4500);
        }
      }
      return true;
    },
    [emitSingleUploadFinishedToast, shouldUseNotification]
  );

  const handleTaskFinished = useCallback(
    (task: FileTransferTask) => {
      const translate = tRef.current;
      const batchId = taskToBatchRef.current.get(task.id);
      if (task.direction === 'upload' && task.status === 'completed') {
        store.setLastUploadCompletion({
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
        dismissNotificationFromScreen(`xfer-failed-${task.id}`);
        if (task.direction === 'upload') {
          emitSingleUploadFinishedToast(task);
          return;
        }

        if (task.destination === 'workspace') {
          const message =
            task.checksum_verified && task.checksum
              ? translate('fm.toast_saved_workspace', {
                  path: task.local_path || task.save_as || task.file_name,
                  chunks: task.completed_chunks,
                  algo: checksumLabel(task.checksum_algorithm, translate),
                  hash: task.checksum.slice(0, 16),
                })
              : translate('fm.toast_saved_workspace_noverify', {
                  path: task.local_path || task.save_as || task.file_name,
                  chunks: task.completed_chunks,
                });
          if (shouldUseNotification()) {
            pushNotification({
              id: `xfer-ws-done-${task.id}`,
              title: translate('xfer.notif_download_done_title'),
              body: message,
              tone: 'success',
              actions: openTransfersRef.current
                ? [
                    {
                      label: translate('xfer.toast_open_transfers_btn'),
                      primary: true,
                      onClick: () => openTransfersRef.current?.(),
                    },
                  ]
                : undefined,
            });
          } else {
            pushToast(message, 'success', 4500);
          }
          return;
        }

        if (task.destination === 'browser' && task.artifact_available) {
          if (store.getSnapshot().settings.autoSaveBrowserDownloads) {
            if (!autoExportedRef.current.has(task.id) && claimStoredAutoExport(task.id)) {
              autoExportedRef.current.add(task.id);
              postSyncMessage({
                type: 'transfer-exported',
                siteId: siteIdRef.current,
                taskId: task.id,
              });
              void exportArtifact(task, true);
            }
          } else {
            const actions = [];
            if (openTransfersRef.current) {
              actions.push({
                label: translate('xfer.toast_open_transfers_btn'),
                onClick: () => openTransfersRef.current?.(),
              });
            }
            actions.push({
              label: translate('xfer.toast_save_local_btn'),
              primary: true,
              onClick: () => void exportArtifact(task, false),
            });
            pushNotification({
              id: `xfer-dl-ready-${task.id}`,
              title: translate('xfer.notif_download_ready_title'),
              body: translate('xfer.toast_download_ready', { name: task.file_name }),
              tone: 'success',
              requiresDecision: true,
              actions,
            });
          }
        }
        return;
      }

      if (task.status === 'failed') {
        emitSingleUploadFinishedToast(task);
      }
    },
    [emitSingleUploadFinishedToast, exportArtifact, shouldUseNotification, store, tryFinalizeBatch]
  );

  store.setOnTaskFinished(handleTaskFinished);

  useEffect(() => {
    store.attach();
    return () => {
      store.detach();
    };
  }, [store]);

  useEffect(() => {
    batchesRef.current.clear();
    taskToBatchRef.current.clear();
    autoExportedRef.current.clear();
  }, [siteId]);

  const siteTransferPrefs = hookOptions?.siteTransferPreferences;
  const payloadSplitBytes = hookOptions?.payloadSplitBytes ?? 0;
  const onUpdateSiteTransferPreferences = hookOptions?.onUpdateSiteTransferPreferences;

  useEffect(() => {
    store.syncSitePreferences(
      siteTransferPrefs,
      payloadSplitBytes,
      onUpdateSiteTransferPreferences
    );
  }, [onUpdateSiteTransferPreferences, payloadSplitBytes, siteTransferPrefs, store]);

  useEffect(() => {
    store.configure({
      siteId,
      canLoadHistory,
      canPoll,
      isOnTransferSurface,
      locale,
    });
  }, [canLoadHistory, canPoll, isOnTransferSurface, locale, siteId, store]);

  useEffect(() => {
    store.ensureInitialLoad();
  }, [canLoadHistory, siteId, store]);

  useEffect(() => {
    const onChanged = () => {
      store.reloadSettingsFromStorage();
    };
    const onStorage = (ev: StorageEvent) => {
      if (ev.key === TRANSFER_SETTINGS_STORAGE_KEY) {
        onChanged();
      }
    };
    window.addEventListener('storage', onStorage);
    window.addEventListener(TRANSFER_SETTINGS_CHANGED_EVENT, onChanged);
    return () => {
      window.removeEventListener('storage', onStorage);
      window.removeEventListener(TRANSFER_SETTINGS_CHANGED_EVENT, onChanged);
    };
  }, [store]);

  useEffect(() => {
    if (!canPoll) return;
    const unsub = subscribeSyncMessages((msg) => {
      if (msg.type === 'site-deleted' && msg.siteId === siteId) {
        store.markDeleted();
      } else if (msg.type === 'transfers-changed' && msg.siteId === siteId) {
        void store.refresh(true);
      } else if (msg.type === 'transfer-exported' && msg.siteId === siteId) {
        autoExportedRef.current.add(msg.taskId);
      }
    });
    const onFocus = () => {
      if (typeof document !== 'undefined' && document.hidden) return;
      void store.refresh(true);
    };
    window.addEventListener('focus', onFocus);
    return () => {
      unsub();
      window.removeEventListener('focus', onFocus);
    };
  }, [canPoll, siteId, store]);

  const updateSettings = useCallback(
    (patch: Partial<FileTransferSettings>) => {
      store.updateSettings(patch);
    },
    [store]
  );

  const resetSettings = useCallback(() => {
    store.resetSettings();
  }, [store]);

  const setSiteOverrideEnabled = useCallback(
    (enabled: boolean) => {
      store.setSiteOverrideEnabled(enabled);
    },
    [store]
  );

  const refresh = useCallback(
    async (silent = true) => {
      await store.refresh(silent);
    },
    [store]
  );

  const enqueueUploads = useCallback(
    async (
      items: UploadQueueItem[],
      options?: {
        overrideSettings?: FileTransferSettings;
        onConflict?: (conflict: UploadConflict) => void;
      }
    ): Promise<FileTransferTask[]> => {
      const targetSiteId = siteIdRef.current;
      const translate = tRef.current;
      if (!targetSiteId || items.length === 0) return [];
      const eligibleItems: UploadQueueItem[] = [];
      for (const item of items) {
        if (item.file.size > MAX_ASYNC_UPLOAD_BYTES) {
          pushToast(
            translate('fm.toast_upload_too_large', { name: item.file.name }),
            'error',
            5000
          );
          continue;
        }
        eligibleItems.push(item);
      }
      if (eligibleItems.length === 0) return [];

      const activeSettings = options?.overrideSettings || store.getSnapshot().settings;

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
        const effectiveConflictPolicy: TransferConflictPolicy =
          item.overwrite === true
            ? 'overwrite'
            : (item.conflictPolicy ??
              (item.overwrite === false ? 'ask' : activeSettings.conflictPolicy));
        const wire = buildTransferWireOptions(activeSettings, {
          conflictPolicy: effectiveConflictPolicy,
          sourceMtimeSec: item.file.lastModified > 0 ? item.file.lastModified / 1000 : undefined,
          includeUploadOnly: true,
        });
        try {
          const { transfer } = await api.startFileUploadTransfer(
            targetSiteId,
            item.remotePath,
            item.file,
            {
              createParents: activeSettings.createParents,
              overwrite: effectiveConflictPolicy === 'overwrite',
              wire,
            }
          );
          created.push(transfer);
          store.markTaskEnqueued(transfer);
          if (batchId) {
            const batch = batchesRef.current.get(batchId);
            if (batch) {
              batch.taskIds.add(transfer.id);
              taskToBatchRef.current.set(transfer.id, batchId);
            }
          }
        } catch (err) {
          if (
            effectiveConflictPolicy === 'ask' &&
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
        const startedLabel =
          created.length === 1
            ? translate('xfer.toast_upload_started_one', { name: created[0].file_name })
            : translate('xfer.toast_upload_started_many', { count: created.length });
        pushToast(startedLabel, 'info');
        postSyncMessage({ type: 'transfers-changed', siteId: targetSiteId });
        await store.refresh(true);
      }
      return created;
    },
    [store, tryFinalizeBatch]
  );

  const enqueueDownload = useCallback(
    async (params: {
      remotePath: string;
      destination: Exclude<TransferDestination, 'remote'>;
      saveAs?: string;
      overrideSettings?: FileTransferSettings;
    }): Promise<FileTransferTask | null> => {
      const targetSiteId = siteIdRef.current;
      const translate = tRef.current;
      if (!targetSiteId) return null;
      const activeSettings = params.overrideSettings || store.getSnapshot().settings;
      const wire = buildTransferWireOptions(activeSettings, {
        conflictPolicy: activeSettings.conflictPolicy,
        includeUploadOnly: false,
      });

      try {
        const { transfer } = await api.startFileDownloadTransfer(targetSiteId, {
          path: params.remotePath,
          destination: params.destination,
          save_as: params.saveAs,
          ...wire,
        });
        store.markTaskEnqueued(transfer);
        pushToast(translate('xfer.toast_download_started', { name: transfer.file_name }), 'info');
        postSyncMessage({ type: 'transfers-changed', siteId: targetSiteId });
        await store.refresh(true);
        return transfer;
      } catch (err) {
        pushToast(formatErrorHint(err), 'error', 5000);
        return null;
      }
    },
    [store]
  );

  const cancelTask = useCallback(
    async (taskId: string): Promise<boolean> => {
      const targetSiteId = siteIdRef.current;
      if (!targetSiteId) return false;
      try {
        const { transfer } = await api.cancelFileTransfer(targetSiteId, taskId);
        pushToast(
          tRef.current('xfer.toast_transfer_canceled', { name: transfer.file_name }),
          'info'
        );
        postSyncMessage({ type: 'transfers-changed', siteId: targetSiteId });
        await store.refresh(true);
        return true;
      } catch (err) {
        pushToast(formatErrorHint(err), 'error');
        return false;
      }
    },
    [store]
  );

  const retryTask = useCallback(
    async (taskId: string, useCurrentSettings = true, restart = false): Promise<boolean> => {
      const targetSiteId = siteIdRef.current;
      const translate = tRef.current;
      if (!targetSiteId) return false;
      const activeSettings = store.getSnapshot().settings;
      const wire = buildTransferWireOptions(activeSettings, {
        includeUploadOnly: true,
      });
      const payload = useCurrentSettings
        ? {
            ...wire,
            ...(restart ? { restart: true } : {}),
          }
        : restart
          ? { restart: true }
          : undefined;
      try {
        const { transfer } = await api.retryFileTransfer(targetSiteId, taskId, payload);
        dismissNotificationFromScreen(`xfer-failed-${taskId}`);
        store.markTaskRetried(transfer.id);
        autoExportedRef.current.delete(transfer.id);
        releaseStoredAutoExport(transfer.id);
        const resumedOffset = transfer.resume_offset || 0;
        pushToast(
          !restart && resumedOffset > 0
            ? translate('xfer.toast_transfer_resumed_short', {
                name: transfer.file_name,
                offset: fmtSize(resumedOffset, false),
              })
            : translate('xfer.toast_transfer_retried_short', {
                name: transfer.file_name,
              }),
          'info'
        );
        postSyncMessage({ type: 'transfers-changed', siteId: targetSiteId });
        await store.refresh(true);
        return true;
      } catch (err) {
        pushToast(formatErrorHint(err), 'error', 5000);
        return false;
      }
    },
    [store]
  );

  retryTaskRef.current = retryTask;

  const deleteTask = useCallback(
    async (taskId: string): Promise<boolean> => {
      const targetSiteId = siteIdRef.current;
      if (!targetSiteId) return false;
      try {
        await api.deleteFileTransfer(targetSiteId, taskId);
        dismissNotificationFromScreen(`xfer-failed-${taskId}`);
        store.forgetTask(taskId);
        autoExportedRef.current.delete(taskId);
        releaseStoredAutoExport(taskId);
        postSyncMessage({ type: 'transfers-changed', siteId: targetSiteId });
        await store.refresh(true);
        return true;
      } catch (err) {
        pushToast(formatErrorHint(err), 'error');
        return false;
      }
    },
    [store]
  );

  const clearFinished = useCallback(async (): Promise<boolean> => {
    const targetSiteId = siteIdRef.current;
    if (!targetSiteId) return false;
    try {
      const res = await api.clearFinishedFileTransfers(targetSiteId);
      if (res.removed_count > 0) {
        pushToast(tRef.current('xfer.toast_cleared', { count: res.removed_count }), 'info');
      }
      postSyncMessage({ type: 'transfers-changed', siteId: targetSiteId });
      await store.refresh(true);
      return true;
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
      return false;
    }
  }, [store]);

  return useMemo(
    () => ({
      subscribe: store.subscribe,
      getSnapshot: store.getSnapshot,
      updateSettings,
      resetSettings,
      setSiteOverrideEnabled,
      refresh,
      enqueueUploads,
      enqueueDownload,
      cancelTask,
      retryTask,
      deleteTask,
      clearFinished,
      exportArtifact,
    }),
    [
      cancelTask,
      clearFinished,
      deleteTask,
      enqueueDownload,
      enqueueUploads,
      exportArtifact,
      refresh,
      resetSettings,
      retryTask,
      setSiteOverrideEnabled,
      store,
      updateSettings,
    ]
  );
}
