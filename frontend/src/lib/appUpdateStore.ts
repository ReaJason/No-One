import { useSyncExternalStore } from 'react';

import { api } from '../api.ts';
import type { UpdateStatus } from '../types.ts';
import { isSafeHttpUrl } from './releaseNotesMarkdown.ts';

export type AppUpdatePhase =
  | 'idle'
  | 'checking'
  | 'available'
  | 'downloading'
  | 'verifying'
  | 'installing'
  | 'ready'
  | 'latest'
  | 'error';

export interface AppUpdateState {
  phase: AppUpdatePhase;
  version: string;
  notes: string;
  percent: number;
  downloadedBytes: number;
  totalBytes: number;
  hasAvailableUpdate: boolean;
  signed: boolean;
  assetName: string;
  checkedAt: string;
  error: string;
  manual: boolean;
  canSelfUpdate: boolean;
  disabledReason: string;
  managedBy: string;
  managedUpgradeCommand: string;
  releaseUrl: string;
  serverStatus: UpdateStatus | null;
}

const IDLE_STATE: AppUpdateState = {
  phase: 'idle',
  version: '',
  notes: '',
  percent: 0,
  downloadedBytes: 0,
  totalBytes: 0,
  hasAvailableUpdate: false,
  signed: false,
  assetName: '',
  checkedAt: '',
  error: '',
  manual: false,
  canSelfUpdate: false,
  disabledReason: '',
  managedBy: '',
  managedUpgradeCommand: '',
  releaseUrl: '',
  serverStatus: null,
};

let state: AppUpdateState = IDLE_STATE;
let pollTimer: ReturnType<typeof setTimeout> | null = null;
const listeners = new Set<() => void>();

function emit() {
  for (const listener of listeners) {
    listener();
  }
}

function clearPollTimer() {
  if (pollTimer !== null) {
    clearTimeout(pollTimer);
    pollTimer = null;
  }
}

function normalizeServerPhase(raw?: string): AppUpdatePhase {
  switch (raw) {
    case 'checking':
    case 'available':
    case 'downloading':
    case 'verifying':
    case 'installing':
    case 'ready':
    case 'latest':
    case 'error':
      return raw;
    case 'staged':
      return 'ready';
    default:
      return 'idle';
  }
}

export function isUpdatePhaseBusy(phase: AppUpdatePhase): boolean {
  return (
    phase === 'checking' ||
    phase === 'downloading' ||
    phase === 'verifying' ||
    phase === 'installing'
  );
}

export function getAppUpdateState(): AppUpdateState {
  return state;
}

export function subscribeAppUpdate(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

export function useAppUpdate(): AppUpdateState {
  return useSyncExternalStore(subscribeAppUpdate, getAppUpdateState, getAppUpdateState);
}

function scheduleServerPoll() {
  clearPollTimer();
  pollTimer = setTimeout(() => {
    pollTimer = null;
    void syncUpdateStatusFromServer();
  }, 450);
}

export function applyServerUpdateStatus(status: UpdateStatus): void {
  const progress = status.progress;
  const lastCheck = status.last_check;
  let phase = normalizeServerPhase(progress?.phase);
  if (phase === 'idle' && lastCheck?.update_available) {
    phase = 'available';
  }

  const percent =
    typeof progress?.percent === 'number'
      ? Math.max(0, Math.min(100, Math.round(progress.percent)))
      : progress?.total_bytes && progress.total_bytes > 0 && progress.downloaded_bytes
        ? Math.max(
            0,
            Math.min(100, Math.round((progress.downloaded_bytes * 100) / progress.total_bytes))
          )
        : phase === 'ready' || phase === 'verifying' || phase === 'installing'
          ? 100
          : 0;

  state = {
    phase,
    version: progress?.version || lastCheck?.latest_version || '',
    notes: progress?.notes || lastCheck?.notes || '',
    percent,
    downloadedBytes: Math.max(0, progress?.downloaded_bytes ?? 0),
    totalBytes: Math.max(0, progress?.total_bytes ?? 0),
    hasAvailableUpdate: Boolean(lastCheck?.update_available),
    signed: Boolean(lastCheck?.signed),
    assetName: lastCheck?.asset_name || '',
    checkedAt: lastCheck?.checked_at || '',
    error: progress?.error || '',
    manual: Boolean(progress?.manual),
    canSelfUpdate: status.target.can_self_update,
    disabledReason: status.target.self_update_disabled_reason || '',
    managedBy: status.target.managed_by || '',
    managedUpgradeCommand: status.target.managed_upgrade_command || '',
    releaseUrl: isSafeHttpUrl(lastCheck?.release_url ?? '')
      ? (lastCheck?.release_url ?? '').trim()
      : '',
    serverStatus: status,
  };
  emit();

  if (isUpdatePhaseBusy(phase)) {
    scheduleServerPoll();
  } else {
    clearPollTimer();
  }
}

export async function syncUpdateStatusFromServer(): Promise<UpdateStatus | null> {
  try {
    const status = await api.getUpdateStatus();
    applyServerUpdateStatus(status);
    return status;
  } catch {
    return null;
  }
}

export async function startAppUpdateDownload(version?: string): Promise<void> {
  const targetVersion = (
    version ||
    state.version ||
    state.serverStatus?.last_check?.latest_version ||
    ''
  ).trim();
  if (!targetVersion) {
    return;
  }
  const status = await api.startInstallUpdate(targetVersion);
  applyServerUpdateStatus(status);
}

export async function restartAppUpdate(beforeRestart?: () => Promise<void>): Promise<{
  ok: boolean;
  version: string;
}> {
  if (state.phase !== 'ready') {
    return { ok: false, version: state.version };
  }
  await beforeRestart?.();

  const targetVersion = state.version;
  await api.relaunchUpdate();
  return { ok: true, version: targetVersion };
}

export function resetAppUpdateStoreForTest(): void {
  clearPollTimer();
  state = IDLE_STATE;
  emit();
}
