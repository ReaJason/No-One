import type { HubAction, HubTab } from '@/lib/hubRoute';
import { LOCALE_STORAGE_KEY, normalizeLocalePreference, type LocalePreference } from '@/lib/locale';

const CHANNEL_NAME = 'noone-control-sync';
export const THEME_STORAGE_KEY = 'noone-theme';
const SYNC_EVENT_STORAGE_KEY = 'noone-control-sync-event';
const MAX_SEEN_SYNC_IDS = 64;

export type ThemeMode = 'system' | 'light' | 'dark';

export interface ControlHubTarget {
  tab: HubTab;
  groupId?: string | null;
  settingsTab?: string;
  action?: HubAction;
}

export type SyncMessage =
  | { type: 'sites-changed'; siteId?: string }
  | { type: 'transfers-changed'; siteId: string }
  | { type: 'transfer-exported'; siteId: string; taskId: string }
  | { type: 'site-deleted'; siteId: string }
  | { type: 'theme-mode-changed'; mode: ThemeMode }
  | { type: 'locale-changed'; locale: LocalePreference }
  | { type: 'appearance-changed' }
  | { type: 'portscan-presets-changed' }
  | { type: 'proxy-presets-changed' }
  | { type: 'process-tag-rules-changed' }
  | { type: 'privilege-changed'; siteId: string }
  | { type: 'site-preferences-changed'; siteId: string }
  | { type: 'app-update-changed' }
  | {
      type: 'navigate-control-hub';
      tab: HubTab;
      groupId?: string | null;
      settingsTab?: string;
      action?: HubAction;
    }
  | { type: 'site-window-hello'; siteId: string }
  | { type: 'site-window-bye'; siteId: string }
  | { type: 'site-window-query' }
  | { type: 'site-window-ping'; nonce: number }
  | { type: 'site-window-pong'; siteId: string; nonce: number };

let sharedChannel: BroadcastChannel | null | undefined;
let syncIdCounter = 0;

function getChannel(): BroadcastChannel | null {
  if (sharedChannel !== undefined) return sharedChannel;
  if (typeof BroadcastChannel === 'undefined') {
    sharedChannel = null;
    return null;
  }
  try {
    sharedChannel = new BroadcastChannel(CHANNEL_NAME);
  } catch {
    sharedChannel = null;
  }
  return sharedChannel;
}

function shouldMirrorToStorage(msg: SyncMessage): boolean {
  return (
    msg.type === 'sites-changed' ||
    msg.type === 'site-deleted' ||
    msg.type === 'transfers-changed' ||
    msg.type === 'transfer-exported' ||
    msg.type === 'privilege-changed' ||
    msg.type === 'site-preferences-changed' ||
    msg.type === 'app-update-changed' ||
    msg.type === 'navigate-control-hub'
  );
}

function nextSyncId(): string {
  syncIdCounter += 1;
  return `${Date.now()}-${syncIdCounter}-${Math.random().toString(36).slice(2, 8)}`;
}

function stripSyncEnvelope(raw: unknown): { msg: SyncMessage; syncId?: string } | null {
  if (!raw || typeof raw !== 'object') return null;
  const candidate = raw as Record<string, unknown>;
  if (typeof candidate.type !== 'string') return null;
  const syncId = typeof candidate._syncId === 'string' ? candidate._syncId : undefined;
  if (!syncId) {
    return { msg: candidate as unknown as SyncMessage };
  }
  const rest = { ...candidate };
  delete rest._syncId;
  return { msg: rest as unknown as SyncMessage, syncId };
}

export function postSyncMessage(msg: SyncMessage): void {
  const mirror = shouldMirrorToStorage(msg);
  const syncId = mirror ? nextSyncId() : undefined;
  const ch = getChannel();
  if (ch) {
    try {
      // BroadcastChannel.postMessage accepts a single message argument (unlike Window.postMessage).
      // oxlint-disable-next-line unicorn/require-post-message-target-origin
      ch.postMessage(syncId ? { ...msg, _syncId: syncId } : msg);
    } catch {
      // ignore closed channel errors
    }
  }
  if (mirror && syncId) {
    try {
      localStorage.setItem(SYNC_EVENT_STORAGE_KEY, JSON.stringify({ _syncId: syncId, msg }));
    } catch {
      // ignore storage errors
    }
  }
}

export function normalizeThemeMode(raw: string | null | undefined): ThemeMode {
  if (raw === 'light' || raw === 'dark' || raw === 'system') return raw;
  return 'system';
}

export function subscribeSyncMessages(handler: (msg: SyncMessage) => void): () => void {
  const ch = getChannel();
  const seenSyncIds = new Set<string>();
  const dispatchOnce = (msg: SyncMessage, syncId?: string) => {
    if (syncId) {
      if (seenSyncIds.has(syncId)) return;
      seenSyncIds.add(syncId);
      if (seenSyncIds.size > MAX_SEEN_SYNC_IDS) {
        const oldest = seenSyncIds.values().next().value;
        if (oldest) seenSyncIds.delete(oldest);
      }
    }
    handler(msg);
  };
  const onMessage = (ev: MessageEvent) => {
    const parsed = stripSyncEnvelope(ev.data);
    if (parsed) {
      dispatchOnce(parsed.msg, parsed.syncId);
    }
  };
  const onStorage = (ev: StorageEvent) => {
    if (ev.key === THEME_STORAGE_KEY) {
      handler({ type: 'theme-mode-changed', mode: normalizeThemeMode(ev.newValue) });
    } else if (ev.key === LOCALE_STORAGE_KEY) {
      handler({ type: 'locale-changed', locale: normalizeLocalePreference(ev.newValue) });
    } else if (ev.key === SYNC_EVENT_STORAGE_KEY && ev.newValue) {
      try {
        const parsed = JSON.parse(ev.newValue) as { _syncId?: unknown; msg?: unknown };
        const envelope = stripSyncEnvelope(parsed?.msg);
        if (envelope) {
          const syncId = typeof parsed._syncId === 'string' ? parsed._syncId : envelope.syncId;
          dispatchOnce(envelope.msg, syncId);
        }
      } catch {
        // ignore malformed storage sync payloads
      }
    }
  };
  const onNativeSitesChanged = (ev: Event) => {
    const detail = (ev as CustomEvent<{ siteId?: string }>).detail;
    const siteId =
      typeof detail?.siteId === 'string' && detail.siteId.trim() ? detail.siteId.trim() : undefined;
    handler({ type: 'sites-changed', siteId });
  };
  ch?.addEventListener('message', onMessage);
  window.addEventListener('storage', onStorage);
  window.addEventListener('noone:sites-changed', onNativeSitesChanged);
  return () => {
    ch?.removeEventListener('message', onMessage);
    window.removeEventListener('storage', onStorage);
    window.removeEventListener('noone:sites-changed', onNativeSitesChanged);
  };
}
