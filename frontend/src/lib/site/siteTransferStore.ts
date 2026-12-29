import { classifyError, type AppError } from '../errors.ts';
import type { LocaleMode } from '../locale.ts';
import {
  DEFAULT_TRANSFER_SETTINGS,
  loadTransferSettings,
  normalizeTransferSettings,
  resolveEffectiveSiteTransferSettings,
  saveTransferSettings,
  toSiteTransferPreferences,
} from '../transferSettings.ts';
import type {
  FileTransferListResponse,
  FileTransferSettings,
  FileTransferSummary,
  FileTransferTask,
  SiteTransferPreferences,
} from '../../types.ts';

export const FILES_TAB_POLL_INTERVAL_MS = 400;
export const BACKGROUND_TAB_POLL_INTERVAL_MS = 2000;

export const EMPTY_TRANSFER_SUMMARY: FileTransferSummary = {
  total: 0,
  active: 0,
  queued: 0,
  running: 0,
  completed: 0,
  failed: 0,
  canceled: 0,
};

export interface SiteTransferState {
  transfers: FileTransferTask[];
  summary: FileTransferSummary;
  pendingBrowserExportCount: number;
  loading: boolean;
  initialLoading: boolean;
  loadErrorRaw: unknown;
  loadError: AppError | null;
  retrying: boolean;
  settings: FileTransferSettings;
  globalSettings: FileTransferSettings;
  siteOverrideEnabled: boolean;
  payloadSplitBytes: number;
  lastUploadCompletion: { dir: string; nonce: number } | null;
}

export interface TransferBadgeCounts {
  active: number;
  failed: number;
  pendingBrowserExportCount: number;
}

export const EMPTY_TRANSFER_STATE: SiteTransferState = {
  transfers: [],
  summary: EMPTY_TRANSFER_SUMMARY,
  pendingBrowserExportCount: 0,
  loading: false,
  initialLoading: false,
  loadErrorRaw: null,
  loadError: null,
  retrying: false,
  settings: DEFAULT_TRANSFER_SETTINGS,
  globalSettings: DEFAULT_TRANSFER_SETTINGS,
  siteOverrideEnabled: false,
  payloadSplitBytes: 0,
  lastUploadCompletion: null,
};

export function isTerminalTransferStatus(status: FileTransferTask['status']): boolean {
  return status === 'completed' || status === 'failed' || status === 'canceled';
}

export function countPendingBrowserExports(transfers: readonly FileTransferTask[]): number {
  let count = 0;
  for (let i = 0; i < transfers.length; i++) {
    const item = transfers[i];
    if (
      item.direction === 'download' &&
      item.destination === 'browser' &&
      item.status === 'completed' &&
      item.artifact_available
    ) {
      count++;
    }
  }
  return count;
}

export function areTransferSummariesEqual(a: FileTransferSummary, b: FileTransferSummary): boolean {
  if (a === b) return true;
  return (
    a.total === b.total &&
    a.active === b.active &&
    a.queued === b.queued &&
    a.running === b.running &&
    a.completed === b.completed &&
    a.failed === b.failed &&
    a.canceled === b.canceled
  );
}

export function areTransferTasksEqual(a: FileTransferTask, b: FileTransferTask): boolean {
  if (a === b) return true;
  return (
    a.id === b.id &&
    a.site_id === b.site_id &&
    a.site_name === b.site_name &&
    a.direction === b.direction &&
    a.destination === b.destination &&
    a.status === b.status &&
    a.file_name === b.file_name &&
    a.remote_path === b.remote_path &&
    a.resolved_remote_path === b.resolved_remote_path &&
    a.local_path === b.local_path &&
    a.save_as === b.save_as &&
    a.create_parents === b.create_parents &&
    a.overwrite === b.overwrite &&
    a.conflict_policy === b.conflict_policy &&
    a.chunk_size === b.chunk_size &&
    a.random_chunk_size === b.random_chunk_size &&
    a.min_chunk_size === b.min_chunk_size &&
    a.max_chunk_size === b.max_chunk_size &&
    a.effective_chunk_size === b.effective_chunk_size &&
    a.effective_split_cap_bytes === b.effective_split_cap_bytes &&
    a.node_affinity_mismatches === b.node_affinity_mismatches &&
    (a.chunk_events?.length ?? 0) === (b.chunk_events?.length ?? 0) &&
    a.chunk_max_retries === b.chunk_max_retries &&
    a.checksum_algorithm === b.checksum_algorithm &&
    a.verify_checksum === b.verify_checksum &&
    a.checksum === b.checksum &&
    a.sha256 === b.sha256 &&
    a.md5 === b.md5 &&
    a.checksum_verified === b.checksum_verified &&
    a.total_bytes === b.total_bytes &&
    a.transferred_bytes === b.transferred_bytes &&
    a.total_chunks === b.total_chunks &&
    a.completed_chunks === b.completed_chunks &&
    a.speed_bytes_per_sec === b.speed_bytes_per_sec &&
    a.error_code === b.error_code &&
    a.error_message === b.error_message &&
    a.artifact_available === b.artifact_available &&
    a.can_retry === b.can_retry &&
    a.resumable === b.resumable &&
    a.resume_offset === b.resume_offset &&
    a.retry_count === b.retry_count &&
    a.created_at === b.created_at &&
    a.started_at === b.started_at &&
    a.finished_at === b.finished_at &&
    a.updated_at === b.updated_at
  );
}

export function reconcileTransferList(
  prev: FileTransferTask[],
  next: FileTransferTask[]
): FileTransferTask[] {
  if (prev === next) return prev;
  if (prev.length === 0 && next.length === 0) return prev;

  const prevById = new Map<string, FileTransferTask>();
  for (let i = 0; i < prev.length; i++) {
    prevById.set(prev[i].id, prev[i]);
  }

  let allSameAtIndex = prev.length === next.length;
  const reconciled: FileTransferTask[] = [];

  for (let i = 0; i < next.length; i++) {
    const nextTask = next[i];
    const prevSameIndex = i < prev.length ? prev[i] : undefined;
    if (prevSameIndex && areTransferTasksEqual(prevSameIndex, nextTask)) {
      reconciled.push(prevSameIndex);
      continue;
    }
    allSameAtIndex = false;
    const prevMatch = prevById.get(nextTask.id);
    reconciled.push(prevMatch && areTransferTasksEqual(prevMatch, nextTask) ? prevMatch : nextTask);
  }

  return allSameAtIndex ? prev : reconciled;
}

export function areTransferSettingsEqual(
  a: FileTransferSettings,
  b: FileTransferSettings
): boolean {
  if (a === b) return true;
  return (
    a.chunkSizeKiB === b.chunkSizeKiB &&
    a.randomChunkSize === b.randomChunkSize &&
    a.minChunkSizeKiB === b.minChunkSizeKiB &&
    a.maxChunkSizeKiB === b.maxChunkSizeKiB &&
    a.delayEnabled === b.delayEnabled &&
    a.minDelayMs === b.minDelayMs &&
    a.maxDelayMs === b.maxDelayMs &&
    a.transportMode === b.transportMode &&
    a.maxRateKiBps === b.maxRateKiBps &&
    a.maxConcurrentTransfers === b.maxConcurrentTransfers &&
    a.chunkMaxRetries === b.chunkMaxRetries &&
    a.chunkTimeoutSec === b.chunkTimeoutSec &&
    a.retryBackoffBaseMs === b.retryBackoffBaseMs &&
    a.retryBackoffMaxMs === b.retryBackoffMaxMs &&
    a.retryBackoffJitter === b.retryBackoffJitter &&
    a.adaptiveChunkDowngrade === b.adaptiveChunkDowngrade &&
    a.verifyChecksum === b.verifyChecksum &&
    a.checksumAlgorithm === b.checksumAlgorithm &&
    a.verifyPerChunk === b.verifyPerChunk &&
    a.separateHashThresholdMiB === b.separateHashThresholdMiB &&
    a.pinUploadEndpoint === b.pinUploadEndpoint &&
    a.nodeAffinityRetries === b.nodeAffinityRetries &&
    a.remoteStagingMode === b.remoteStagingMode &&
    a.remoteTempDir === b.remoteTempDir &&
    a.directTransferThresholdKiB === b.directTransferThresholdKiB &&
    a.createParents === b.createParents &&
    a.autoSaveBrowserDownloads === b.autoSaveBrowserDownloads &&
    a.conflictPolicy === b.conflictPolicy &&
    a.persistPartOnRestart === b.persistPartOnRestart &&
    a.preserveMtime === b.preserveMtime
  );
}

export function selectTransferBadgeCounts(state: SiteTransferState): TransferBadgeCounts {
  return {
    active: state.summary.active,
    failed: state.summary.failed,
    pendingBrowserExportCount: state.pendingBrowserExportCount,
  };
}

export function areTransferBadgeCountsEqual(
  a: TransferBadgeCounts,
  b: TransferBadgeCounts
): boolean {
  return (
    a.active === b.active &&
    a.failed === b.failed &&
    a.pendingBrowserExportCount === b.pendingBrowserExportCount
  );
}

export function createMemoizedSelector<T>(
  selector: (state: SiteTransferState) => T,
  isEqual: (a: T, b: T) => boolean = Object.is
): (state: SiteTransferState) => T {
  let hasValue = false;
  let lastState: SiteTransferState | null = null;
  let lastValue: T;

  return (state: SiteTransferState): T => {
    if (hasValue && lastState === state) {
      return lastValue;
    }
    const nextValue = selector(state);
    if (hasValue && isEqual(lastValue, nextValue)) {
      lastState = state;
      return lastValue;
    }
    hasValue = true;
    lastState = state;
    lastValue = nextValue;
    return nextValue;
  };
}

export interface VisibilityDocumentLike {
  readonly hidden: boolean;
  addEventListener: (type: 'visibilitychange', listener: () => void) => void;
  removeEventListener: (type: 'visibilitychange', listener: () => void) => void;
}

export type TransferTimerHandle = ReturnType<typeof setTimeout> | number;

export interface SiteTransferStoreOptions {
  listFileTransfers: (siteId: string) => Promise<FileTransferListResponse>;
  initialSettings?: FileTransferSettings;
  locale?: LocaleMode;
  onTaskFinished?: (task: FileTransferTask) => void;
  visibilityDocument?: VisibilityDocumentLike | null;
  setTimer?: (fn: () => void, ms: number) => TransferTimerHandle;
  clearTimer?: (id: TransferTimerHandle) => void;
  classifyErrorFn?: (err: unknown, locale: LocaleMode) => AppError;
}

export interface SiteTransferStoreConfig {
  siteId: string;
  canLoadHistory: boolean;
  canPoll: boolean;
  isOnTransferSurface: boolean;
  locale: LocaleMode;
}

export class SiteTransferStore {
  private state: SiteTransferState;
  private listeners = new Set<() => void>();

  private siteId = '';
  private canLoadHistory = false;
  private canPoll = false;
  private isOnTransferSurface = true;
  private locale: LocaleMode;
  private deleted = false;
  private disposed = false;

  private prevStatusMap = new Map<string, FileTransferTask['status']>();
  private localEnqueued = new Set<string>();
  private initialized = false;
  private hasAttempted = false;
  private refreshSeq = 0;

  private pollTimer: TransferTimerHandle | null = null;
  private pollInFlight = false;
  private scheduledIntervalMs: number | null = null;

  private readonly listFileTransfers: (siteId: string) => Promise<FileTransferListResponse>;
  private onTaskFinished?: (task: FileTransferTask) => void;
  private readonly visibilityDoc: VisibilityDocumentLike | null;
  private readonly setTimerFn: (fn: () => void, ms: number) => TransferTimerHandle;
  private readonly clearTimerFn: (id: TransferTimerHandle) => void;
  private readonly classifyErrorFn: (err: unknown, locale: LocaleMode) => AppError;
  private visibilityListenerAttached = false;
  private globalSettings: FileTransferSettings;
  private siteTransferPrefs: SiteTransferPreferences | null = null;
  private onPersistSiteTransferPrefs?: (patch: SiteTransferPreferences) => void;

  constructor(options: SiteTransferStoreOptions) {
    this.listFileTransfers = options.listFileTransfers;
    this.onTaskFinished = options.onTaskFinished;
    this.locale = options.locale ?? 'en';
    this.visibilityDoc =
      options.visibilityDocument !== undefined
        ? options.visibilityDocument
        : typeof document !== 'undefined'
          ? document
          : null;
    this.setTimerFn = options.setTimer ?? ((fn, ms) => globalThis.setTimeout(fn, ms));
    this.clearTimerFn = options.clearTimer ?? ((id) => globalThis.clearTimeout(id));
    this.classifyErrorFn = options.classifyErrorFn ?? classifyError;

    const initialGlobal = options.initialSettings ?? loadTransferSettings();
    this.globalSettings = initialGlobal;
    this.state = {
      ...EMPTY_TRANSFER_STATE,
      settings: initialGlobal,
      globalSettings: initialGlobal,
    };

    this.attachVisibilityListener();
  }

  private readonly handleVisibilityChange = (): void => {
    if (this.disposed) return;
    if (this.isDocumentHidden()) {
      this.clearPollTimer();
      return;
    }
    if (this.canPoll && !this.deleted && this.state.summary.active > 0) {
      this.clearPollTimer();
      void this.runVisibilityResumeRefresh();
    }
  };

  private attachVisibilityListener(): void {
    if (this.visibilityListenerAttached || !this.visibilityDoc) return;
    this.visibilityDoc.addEventListener('visibilitychange', this.handleVisibilityChange);
    this.visibilityListenerAttached = true;
  }

  private detachVisibilityListener(): void {
    if (!this.visibilityListenerAttached || !this.visibilityDoc) return;
    this.visibilityDoc.removeEventListener('visibilitychange', this.handleVisibilityChange);
    this.visibilityListenerAttached = false;
  }

  private isDocumentHidden(): boolean {
    return Boolean(this.visibilityDoc?.hidden);
  }

  private getPollIntervalMs(): number {
    return this.isOnTransferSurface ? FILES_TAB_POLL_INTERVAL_MS : BACKGROUND_TAB_POLL_INTERVAL_MS;
  }

  private clearPollTimer(): void {
    if (this.pollTimer !== null) {
      this.clearTimerFn(this.pollTimer);
      this.pollTimer = null;
      this.scheduledIntervalMs = null;
    }
  }

  private syncPollingSchedule(forceReschedule = false): void {
    if (
      this.disposed ||
      !this.canPoll ||
      this.deleted ||
      this.state.summary.active <= 0 ||
      this.isDocumentHidden()
    ) {
      this.clearPollTimer();
      return;
    }
    if (this.pollInFlight) {
      return;
    }
    const desiredInterval = this.getPollIntervalMs();
    if (
      !forceReschedule &&
      this.pollTimer !== null &&
      this.scheduledIntervalMs === desiredInterval
    ) {
      return;
    }
    this.clearPollTimer();
    this.scheduledIntervalMs = desiredInterval;
    this.pollTimer = this.setTimerFn(() => {
      this.pollTimer = null;
      this.scheduledIntervalMs = null;
      if (
        this.disposed ||
        !this.canPoll ||
        this.deleted ||
        this.state.summary.active <= 0 ||
        this.isDocumentHidden()
      ) {
        return;
      }
      void this.runPollTick();
    }, desiredInterval);
  }

  private async runPollTick(): Promise<void> {
    this.pollInFlight = true;
    try {
      await this.refresh(true);
    } finally {
      this.pollInFlight = false;
      this.syncPollingSchedule();
    }
  }

  private async runVisibilityResumeRefresh(): Promise<void> {
    this.pollInFlight = true;
    try {
      await this.refresh(true);
    } finally {
      this.pollInFlight = false;
      this.syncPollingSchedule();
    }
  }

  private emit(): void {
    for (const listener of this.listeners) {
      listener();
    }
  }

  private patchState(patch: Partial<SiteTransferState>): boolean {
    let changed = false;
    const next: SiteTransferState = { ...this.state };
    for (const key of Object.keys(patch) as (keyof SiteTransferState)[]) {
      const value = patch[key];
      if (!Object.is(this.state[key], value)) {
        (next as Record<keyof SiteTransferState, unknown>)[key] = value;
        changed = true;
      }
    }
    if (!changed) return false;
    this.state = next;
    this.emit();
    return true;
  }

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  getSnapshot = (): SiteTransferState => {
    return this.state;
  };

  setOnTaskFinished(cb: ((task: FileTransferTask) => void) | undefined): void {
    this.onTaskFinished = cb;
  }

  configure(config: SiteTransferStoreConfig): void {
    if (this.disposed) return;

    const siteChanged = config.siteId !== this.siteId;
    const surfaceChanged = config.isOnTransferSurface !== this.isOnTransferSurface;
    const canPollChanged = config.canPoll !== this.canPoll;
    const localeChanged = config.locale !== this.locale;

    this.siteId = config.siteId;
    this.canLoadHistory = config.canLoadHistory;
    this.canPoll = config.canPoll;
    this.isOnTransferSurface = config.isOnTransferSurface;
    this.locale = config.locale;

    if (siteChanged) {
      this.resetSiteState(config.canLoadHistory);
    } else {
      if (!config.canLoadHistory) {
        this.patchState({ initialLoading: false, retrying: false });
      }
      if (localeChanged && this.state.loadErrorRaw) {
        this.patchState({
          loadError: this.classifyErrorFn(this.state.loadErrorRaw, this.locale),
        });
      }
    }

    if (siteChanged || surfaceChanged || canPollChanged) {
      this.syncPollingSchedule(surfaceChanged);
    }
  }

  resetSiteState(initialLoading: boolean): void {
    this.clearPollTimer();
    this.deleted = false;
    this.refreshSeq++;
    this.hasAttempted = false;
    this.initialized = false;
    this.prevStatusMap.clear();
    this.localEnqueued.clear();
    this.patchState({
      transfers: EMPTY_TRANSFER_STATE.transfers,
      summary: EMPTY_TRANSFER_SUMMARY,
      pendingBrowserExportCount: 0,
      loading: false,
      initialLoading,
      loadErrorRaw: null,
      loadError: null,
      retrying: false,
      lastUploadCompletion: null,
    });
  }

  markDeleted(): void {
    this.deleted = true;
    this.refreshSeq++;
    this.clearPollTimer();
  }

  markTaskEnqueued(task: FileTransferTask): void {
    this.localEnqueued.add(task.id);
    if (!this.prevStatusMap.has(task.id)) {
      this.prevStatusMap.set(
        task.id,
        isTerminalTransferStatus(task.status) ? 'running' : task.status
      );
    }
  }

  markTaskRetried(taskId: string): void {
    this.localEnqueued.add(taskId);
    this.prevStatusMap.set(taskId, 'queued');
  }

  forgetTask(taskId: string): void {
    this.prevStatusMap.delete(taskId);
    this.localEnqueued.delete(taskId);
  }

  setLastUploadCompletion(val: { dir: string; nonce: number } | null): void {
    this.patchState({ lastUploadCompletion: val });
  }

  syncSitePreferences(
    siteTransferPrefs: SiteTransferPreferences | null | undefined,
    payloadSplitBytes: number,
    onPersist?: (patch: SiteTransferPreferences) => void
  ): void {
    this.siteTransferPrefs = siteTransferPrefs ?? null;
    this.onPersistSiteTransferPrefs = onPersist;
    const enabled = Boolean(this.siteTransferPrefs?.enabled);
    const effective = resolveEffectiveSiteTransferSettings(
      this.globalSettings,
      this.siteTransferPrefs
    );
    const splitBytes =
      Number.isFinite(payloadSplitBytes) && payloadSplitBytes > 0 ? payloadSplitBytes : 0;
    const patch: Partial<SiteTransferState> = {};
    if (!areTransferSettingsEqual(this.state.settings, effective)) {
      patch.settings = effective;
    }
    if (this.state.siteOverrideEnabled !== enabled) {
      patch.siteOverrideEnabled = enabled;
    }
    if (this.state.payloadSplitBytes !== splitBytes) {
      patch.payloadSplitBytes = splitBytes;
    }
    if (Object.keys(patch).length > 0) {
      this.patchState(patch);
    }
  }

  setSiteOverrideEnabled(enabled: boolean): void {
    if (!this.onPersistSiteTransferPrefs) return;
    if (enabled) {
      const nextPrefs = toSiteTransferPreferences(this.state.settings, true);
      this.siteTransferPrefs = nextPrefs;
      const effective = resolveEffectiveSiteTransferSettings(this.globalSettings, nextPrefs);
      this.patchState({
        siteOverrideEnabled: true,
        ...(areTransferSettingsEqual(this.state.settings, effective)
          ? {}
          : { settings: effective }),
      });
      this.onPersistSiteTransferPrefs(nextPrefs);
      return;
    }
    const nextPrefs: SiteTransferPreferences = {
      ...this.siteTransferPrefs,
      enabled: false,
    };
    this.siteTransferPrefs = nextPrefs;
    const effective = this.globalSettings;
    this.patchState({
      siteOverrideEnabled: false,
      ...(areTransferSettingsEqual(this.state.settings, effective) ? {} : { settings: effective }),
    });
    this.onPersistSiteTransferPrefs({ enabled: false });
  }

  updateSettings(patch: Partial<FileTransferSettings>): void {
    if (this.state.siteOverrideEnabled && this.onPersistSiteTransferPrefs) {
      const next = normalizeTransferSettings({ ...this.state.settings, ...patch });
      const nextPrefs = toSiteTransferPreferences(next, true);
      this.siteTransferPrefs = nextPrefs;
      if (!areTransferSettingsEqual(this.state.settings, next)) {
        this.patchState({ settings: next, siteOverrideEnabled: true });
      }
      this.onPersistSiteTransferPrefs(nextPrefs);
      return;
    }
    const next = normalizeTransferSettings({ ...this.globalSettings, ...patch });
    this.globalSettings = next;
    saveTransferSettings(next);
    if (!areTransferSettingsEqual(this.state.settings, next)) {
      this.patchState({ settings: next, globalSettings: next });
    }
  }

  resetSettings(): void {
    const next = { ...DEFAULT_TRANSFER_SETTINGS };
    if (this.state.siteOverrideEnabled && this.onPersistSiteTransferPrefs) {
      const nextPrefs = toSiteTransferPreferences(next, true);
      this.siteTransferPrefs = nextPrefs;
      if (!areTransferSettingsEqual(this.state.settings, next)) {
        this.patchState({ settings: next, siteOverrideEnabled: true });
      }
      this.onPersistSiteTransferPrefs(nextPrefs);
      return;
    }
    this.globalSettings = next;
    saveTransferSettings(next);
    if (!areTransferSettingsEqual(this.state.settings, next)) {
      this.patchState({ settings: next, globalSettings: next });
    }
  }

  reloadSettingsFromStorage(): void {
    const nextGlobal = loadTransferSettings();
    this.globalSettings = nextGlobal;
    const effective = resolveEffectiveSiteTransferSettings(nextGlobal, this.siteTransferPrefs);
    const patch: Partial<SiteTransferState> = {};
    if (!areTransferSettingsEqual(this.state.globalSettings, nextGlobal)) {
      patch.globalSettings = nextGlobal;
    }
    if (!areTransferSettingsEqual(this.state.settings, effective)) {
      patch.settings = effective;
    }
    if (Object.keys(patch).length > 0) {
      this.patchState(patch);
    }
  }

  applyListResponse(
    res: FileTransferListResponse,
    extraPatch?: Partial<Pick<SiteTransferState, 'initialLoading' | 'loadErrorRaw' | 'loadError'>>
  ): boolean {
    const rawList = res.transfers || [];
    const rawSummary = res.summary || EMPTY_TRANSFER_SUMMARY;

    const finishedTasks: FileTransferTask[] = [];
    for (let i = 0; i < rawList.length; i++) {
      const task = rawList[i];
      const prev = this.prevStatusMap.get(task.id);
      const shouldNotify = this.initialized || this.localEnqueued.has(task.id);
      if (
        shouldNotify &&
        prev &&
        !isTerminalTransferStatus(prev) &&
        isTerminalTransferStatus(task.status)
      ) {
        this.localEnqueued.delete(task.id);
        finishedTasks.push(task);
      }
    }

    const nextMap = new Map<string, FileTransferTask['status']>();
    for (let i = 0; i < rawList.length; i++) {
      nextMap.set(rawList[i].id, rawList[i].status);
    }
    this.prevStatusMap = nextMap;
    this.initialized = true;

    const nextList = reconcileTransferList(this.state.transfers, rawList);
    const nextSummary = areTransferSummariesEqual(this.state.summary, rawSummary)
      ? this.state.summary
      : rawSummary;
    const nextPendingExportCount =
      nextList === this.state.transfers
        ? this.state.pendingBrowserExportCount
        : countPendingBrowserExports(nextList);

    const changed = this.patchState({
      ...extraPatch,
      transfers: nextList,
      summary: nextSummary,
      pendingBrowserExportCount: nextPendingExportCount,
    });

    for (let i = 0; i < finishedTasks.length; i++) {
      this.onTaskFinished?.(finishedTasks[i]);
    }

    this.syncPollingSchedule();
    return changed;
  }

  async refresh(silent = true): Promise<void> {
    if (this.disposed || !this.canLoadHistory || this.deleted || !this.siteId) return;
    const targetSiteId = this.siteId;
    const seq = ++this.refreshSeq;

    if (!silent) {
      this.patchState({
        loading: true,
        ...(this.hasAttempted ? { retrying: true } : {}),
      });
    }

    try {
      const res = await this.listFileTransfers(targetSiteId);
      if (this.disposed || seq !== this.refreshSeq || this.siteId !== targetSiteId) return;
      this.hasAttempted = true;
      this.applyListResponse(res, {
        initialLoading: false,
        loadErrorRaw: null,
        loadError: null,
      });
    } catch (err) {
      if (this.disposed || seq !== this.refreshSeq || this.siteId !== targetSiteId) return;
      this.hasAttempted = true;
      if (!silent) {
        const patch: Partial<SiteTransferState> = { initialLoading: false };
        if (this.state.transfers.length === 0) {
          patch.loadErrorRaw = err;
          patch.loadError = this.classifyErrorFn(err, this.locale);
        }
        this.patchState(patch);
      }
    } finally {
      if (!this.disposed && !silent && seq === this.refreshSeq) {
        this.patchState({ loading: false, retrying: false });
      }
    }
  }

  ensureInitialLoad(): void {
    if (this.disposed) return;
    if (!this.canLoadHistory) {
      this.patchState({ initialLoading: false, retrying: false });
      return;
    }
    if (!this.hasAttempted) {
      this.patchState({ initialLoading: true });
    }
    void this.refresh(false);
  }

  attach(): void {
    this.disposed = false;
    this.attachVisibilityListener();
    this.syncPollingSchedule();
  }

  detach(): void {
    this.disposed = true;
    this.refreshSeq++;
    this.clearPollTimer();
    this.detachVisibilityListener();
  }

  dispose(): void {
    this.detach();
    this.listeners.clear();
    this.prevStatusMap.clear();
    this.localEnqueued.clear();
  }
}
