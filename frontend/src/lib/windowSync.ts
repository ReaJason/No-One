import { useCallback, useEffect, useRef, useState } from 'react';
import { flushSync } from 'react-dom';

import { api, hasSessionToken, isDesktopSession } from '@/api';
import {
  APPEARANCE_STORAGE_KEY,
  DEFAULT_APPEARANCE_SETTINGS,
  applyAppearanceSettingsToDOM,
  loadAppearanceSettings,
  saveAppearanceSettings,
  stepTextSize,
  type AppearanceSettings,
} from '@/lib/appearanceSettings';
import { buildHubRouteUrl } from '@/lib/hubRoute';
import { isSettingsTab } from '@/lib/settingsTabs';
import {
  LOCALE_STORAGE_KEY,
  normalizeLocalePreference,
  type LocaleMode,
  type LocalePreference,
} from '@/lib/locale';
import {
  PROCESS_TAG_RULES_STORAGE_KEY,
  cloneDefaultProcessTagRules,
  loadProcessTagRules,
  saveProcessTagRules,
  type ProcessTagRule,
} from '@/lib/processTagRules';
import {
  PROXY_PRESETS_STORAGE_KEY,
  cloneDefaultProxyPresets,
  loadProxyPresets,
  readLatestProxyPresets,
  saveProxyPresets,
  type ProxyPreset,
  type ProxyPresetsLoadResult,
  type SaveProxyPresetsResult,
} from '@/lib/proxyPresets';
import type { FileManagerSubView, Site, SiteTab } from '@/types';

const CHANNEL_NAME = 'noone-control-sync';
const THEME_STORAGE_KEY = 'noone-theme';
const SYNC_EVENT_STORAGE_KEY = 'noone-control-sync-event';
const MAX_SEEN_SYNC_IDS = 64;

export { LOCALE_STORAGE_KEY, normalizeLocalePreference, type LocaleMode, type LocalePreference };

export type ThemeMode = 'system' | 'light' | 'dark';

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
  | { type: 'navigate-control-hub'; tab: 'settings'; settingsTab?: string }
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
    msg.type === 'site-preferences-changed'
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

function normalizeThemeMode(raw: string | null | undefined): ThemeMode {
  if (raw === 'light' || raw === 'dark' || raw === 'system') return raw;
  return 'system';
}

function getSystemPrefersDark(): boolean {
  if (typeof window === 'undefined' || !window.matchMedia) return false;
  return window.matchMedia('(prefers-color-scheme: dark)').matches;
}

function prefersReducedMotion(): boolean {
  if (typeof window === 'undefined' || !window.matchMedia) return false;
  return window.matchMedia('(prefers-reduced-motion: reduce)').matches;
}

function applyDomTheme(isDark: boolean): void {
  const root = document.documentElement;
  root.classList.toggle('dark', isDark);
  root.style.colorScheme = isDark ? 'dark' : 'light';
}

type ViewTransitionLike = {
  finished: Promise<void>;
};

type DocumentWithViewTransition = Document & {
  startViewTransition?: (updateCallback: () => void) => ViewTransitionLike;
};

let themeTransitionSeq = 0;
let fallbackFadeTimer: ReturnType<typeof setTimeout> | null = null;

function applyThemeWithFade(nextDark: boolean, syncUpdate?: () => void): void {
  if (typeof document === 'undefined') {
    syncUpdate?.();
    return;
  }

  const root = document.documentElement;
  const alreadyMatches = root.classList.contains('dark') === nextDark;

  if (alreadyMatches || prefersReducedMotion() || document.visibilityState === 'hidden') {
    applyDomTheme(nextDark);
    syncUpdate?.();
    return;
  }

  const seq = ++themeTransitionSeq;
  if (fallbackFadeTimer !== null) {
    clearTimeout(fallbackFadeTimer);
    fallbackFadeTimer = null;
  }
  root.classList.remove('theme-fading');

  const doc = document as DocumentWithViewTransition;
  if (typeof doc.startViewTransition === 'function') {
    try {
      const vt = doc.startViewTransition(() => {
        root.classList.add('theme-vt-snap');
        applyDomTheme(nextDark);
        syncUpdate?.();
        // Force computed style flush so the new snapshot captures final colors
        root.getBoundingClientRect();
      });
      vt.finished
        .catch(() => {})
        .finally(() => {
          if (seq === themeTransitionSeq) {
            root.classList.remove('theme-vt-snap');
          }
        });
      return;
    } catch {
      root.classList.remove('theme-vt-snap');
    }
  }

  // Fallback for older engines without View Transitions API
  root.classList.add('theme-fading');
  root.getBoundingClientRect();
  applyDomTheme(nextDark);
  syncUpdate?.();
  fallbackFadeTimer = setTimeout(() => {
    fallbackFadeTimer = null;
    if (seq === themeTransitionSeq) {
      root.classList.remove('theme-fading');
    }
  }, 240);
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

export function useSyncedTheme(): {
  themeMode: ThemeMode;
  resolvedDark: boolean;
  setThemeMode: (mode: ThemeMode) => void;
} {
  const [themeMode, setThemeModeState] = useState<ThemeMode>(() => {
    try {
      return normalizeThemeMode(localStorage.getItem(THEME_STORAGE_KEY));
    } catch {
      return 'system';
    }
  });
  const [systemDark, setSystemDark] = useState<boolean>(getSystemPrefersDark);

  const resolvedDark = themeMode === 'dark' || (themeMode === 'system' && systemDark);

  // Listen for live macOS / OS appearance changes
  useEffect(() => {
    if (typeof window === 'undefined' || !window.matchMedia) return;
    const mq = window.matchMedia('(prefers-color-scheme: dark)');
    const onChange = (ev: MediaQueryListEvent) => setSystemDark(ev.matches);
    setSystemDark(mq.matches);
    mq.addEventListener('change', onChange);
    return () => mq.removeEventListener('change', onChange);
  }, []);

  const didInitThemeRef = useRef(false);

  // Apply resolved dark class & native color-scheme (animated on subsequent changes)
  useEffect(() => {
    if (!didInitThemeRef.current) {
      didInitThemeRef.current = true;
      applyDomTheme(resolvedDark);
      return;
    }
    applyThemeWithFade(resolvedDark);
  }, [resolvedDark]);

  // Keep native macOS window appearance in sync on initial load & changes
  useEffect(() => {
    if (!hasSessionToken()) return;
    api.setTheme(themeMode).catch(() => {});
  }, [themeMode]);

  useEffect(() => {
    return subscribeSyncMessages((msg) => {
      if (msg.type === 'theme-mode-changed') {
        setThemeModeState(msg.mode);
      }
    });
  }, []);

  const setThemeMode = useCallback((next: ThemeMode) => {
    const nextDark = next === 'dark' || (next === 'system' && getSystemPrefersDark());
    applyThemeWithFade(nextDark, () => {
      flushSync(() => {
        setThemeModeState(next);
      });
    });
    try {
      localStorage.setItem(THEME_STORAGE_KEY, next);
    } catch {
      // ignore storage errors
    }
    postSyncMessage({ type: 'theme-mode-changed', mode: next });
  }, []);

  return { themeMode, resolvedDark, setThemeMode };
}

export function useSyncedAppearance(resolvedDark: boolean): {
  appearance: AppearanceSettings;
  updateAppearance: (patch: Partial<AppearanceSettings>) => void;
  resetAppearance: () => void;
} {
  const [appearance, setAppearance] = useState<AppearanceSettings>(loadAppearanceSettings);
  const desktopMode = isDesktopSession();

  useEffect(() => {
    applyAppearanceSettingsToDOM(appearance, { desktopMode, resolvedDark });
  }, [appearance, desktopMode, resolvedDark]);

  useEffect(() => {
    if (!desktopMode || !hasSessionToken()) return;
    api.setTextSize(appearance.textSize).catch(() => {});
  }, [appearance.textSize, desktopMode]);

  useEffect(() => {
    const unsub = subscribeSyncMessages((msg) => {
      if (msg.type === 'appearance-changed') {
        setAppearance(loadAppearanceSettings());
      }
    });
    const onStorage = (ev: StorageEvent) => {
      if (ev.key === APPEARANCE_STORAGE_KEY) {
        setAppearance(loadAppearanceSettings());
      }
    };
    window.addEventListener('storage', onStorage);
    return () => {
      unsub();
      window.removeEventListener('storage', onStorage);
    };
  }, []);

  const updateAppearance = useCallback(
    (patch: Partial<AppearanceSettings>) => {
      setAppearance((prev) => {
        const next = saveAppearanceSettings({ ...prev, ...patch });
        applyAppearanceSettingsToDOM(next, { desktopMode, resolvedDark });
        postSyncMessage({ type: 'appearance-changed' });
        return next;
      });
    },
    [desktopMode, resolvedDark]
  );

  const resetAppearance = useCallback(() => {
    const next = saveAppearanceSettings(DEFAULT_APPEARANCE_SETTINGS);
    applyAppearanceSettingsToDOM(next, { desktopMode, resolvedDark });
    setAppearance(next);
    postSyncMessage({ type: 'appearance-changed' });
  }, [desktopMode, resolvedDark]);

  // Step text size with Cmd/Ctrl + / - / 0 in native desktop windows; leave browser tabs to browser zoom.
  useEffect(() => {
    if (!desktopMode) return;
    const isMac = /mac/i.test(navigator.platform || navigator.userAgent);
    const onKeyDown = (e: KeyboardEvent) => {
      const mod = isMac ? e.metaKey && !e.ctrlKey : e.ctrlKey && !e.metaKey;
      if (!mod || e.altKey) return;
      let delta: -1 | 0 | 1 | null = null;
      if (e.code === 'NumpadAdd' || e.key === '=' || e.key === '+') {
        delta = 1;
      } else if (e.code === 'NumpadSubtract' || e.key === '-' || e.key === '_') {
        delta = -1;
      } else if (e.code === 'Digit0' || e.code === 'Numpad0' || e.key === '0') {
        delta = 0;
      }
      if (delta === null) return;
      e.preventDefault();
      setAppearance((prev) => {
        const nextSize = stepTextSize(prev.textSize, delta);
        if (nextSize === prev.textSize) return prev;
        const next = saveAppearanceSettings({ ...prev, textSize: nextSize });
        applyAppearanceSettingsToDOM(next, { desktopMode: true, resolvedDark });
        postSyncMessage({ type: 'appearance-changed' });
        return next;
      });
    };
    window.addEventListener('keydown', onKeyDown, true);
    return () => window.removeEventListener('keydown', onKeyDown, true);
  }, [desktopMode, resolvedDark]);

  return { appearance, updateAppearance, resetAppearance };
}

export function useSyncedProcessTagRules(): {
  rules: ProcessTagRule[];
  setRules: (updater: ProcessTagRule[] | ((prev: ProcessTagRule[]) => ProcessTagRule[])) => void;
  resetRules: () => void;
} {
  const [rules, setRulesState] = useState<ProcessTagRule[]>(loadProcessTagRules);

  useEffect(() => {
    const unsub = subscribeSyncMessages((msg) => {
      if (msg.type === 'process-tag-rules-changed') {
        setRulesState(loadProcessTagRules());
      }
    });
    const onStorage = (ev: StorageEvent) => {
      if (ev.key === PROCESS_TAG_RULES_STORAGE_KEY) {
        setRulesState(loadProcessTagRules());
      }
    };
    window.addEventListener('storage', onStorage);
    return () => {
      unsub();
      window.removeEventListener('storage', onStorage);
    };
  }, []);

  const setRules = useCallback(
    (updater: ProcessTagRule[] | ((prev: ProcessTagRule[]) => ProcessTagRule[])) => {
      setRulesState((prev) => {
        const draft = typeof updater === 'function' ? updater(prev) : updater;
        const saved = saveProcessTagRules(draft);
        postSyncMessage({ type: 'process-tag-rules-changed' });
        return saved;
      });
    },
    []
  );

  const resetRules = useCallback(() => {
    const saved = saveProcessTagRules(cloneDefaultProcessTagRules());
    setRulesState(saved);
    postSyncMessage({ type: 'process-tag-rules-changed' });
  }, []);

  return { rules, setRules, resetRules };
}

const localProxyPresetsListeners = new Set<() => void>();

function notifyLocalProxyPresetsListeners() {
  for (const listener of localProxyPresetsListeners) {
    listener();
  }
}

export function useSyncedProxyPresets() {
  const [loadState, setLoadState] = useState<ProxyPresetsLoadResult>(loadProxyPresets);
  const loadStateRef = useRef(loadState);

  useEffect(() => {
    const syncFromStorage = () => {
      const next = loadProxyPresets();
      if (
        next.error === 'invalid_json' ||
        next.error === 'invalid_root' ||
        next.error === 'storage_unavailable'
      ) {
        const preserved: ProxyPresetsLoadResult = {
          presets: loadStateRef.current.presets,
          error: next.error,
          invalidCount: next.invalidCount,
          corrupted: next.corrupted,
        };
        loadStateRef.current = preserved;
        setLoadState(preserved);
        return;
      }
      loadStateRef.current = next;
      setLoadState(next);
    };
    localProxyPresetsListeners.add(syncFromStorage);
    const unsub = subscribeSyncMessages((msg) => {
      if (msg.type === 'proxy-presets-changed') {
        syncFromStorage();
      }
    });
    const onStorage = (ev: StorageEvent) => {
      if (ev.key === PROXY_PRESETS_STORAGE_KEY) {
        syncFromStorage();
      }
    };
    window.addEventListener('storage', onStorage);
    return () => {
      localProxyPresetsListeners.delete(syncFromStorage);
      unsub();
      window.removeEventListener('storage', onStorage);
    };
  }, []);

  const setPresets = useCallback(
    (updater: ProxyPreset[] | ((prev: ProxyPreset[]) => ProxyPreset[])): SaveProxyPresetsResult => {
      const latest = readLatestProxyPresets(loadStateRef.current.presets);
      if (latest.error) {
        const preserved: ProxyPresetsLoadResult = {
          presets:
            latest.error === 'partial_invalid' ? latest.presets : loadStateRef.current.presets,
          error: latest.error,
          invalidCount: latest.invalidCount,
          corrupted: latest.corrupted,
        };
        loadStateRef.current = preserved;
        setLoadState(preserved);
        return {
          ok: false,
          error: latest.corrupted ? 'corrupted_storage' : 'storage_unavailable',
        };
      }
      const nextDraft = typeof updater === 'function' ? updater(latest.presets) : updater;
      const result = saveProxyPresets(nextDraft);
      if (!result.ok) {
        return result;
      }
      const cleanState: ProxyPresetsLoadResult = {
        presets: result.presets,
        invalidCount: 0,
        corrupted: false,
      };
      loadStateRef.current = cleanState;
      setLoadState(cleanState);
      postSyncMessage({ type: 'proxy-presets-changed' });
      queueMicrotask(notifyLocalProxyPresetsListeners);
      return result;
    },
    []
  );

  const resetPresets = useCallback((): SaveProxyPresetsResult => {
    const result = saveProxyPresets(cloneDefaultProxyPresets());
    if (!result.ok) {
      return result;
    }
    const cleanState: ProxyPresetsLoadResult = {
      presets: result.presets,
      invalidCount: 0,
      corrupted: false,
    };
    loadStateRef.current = cleanState;
    setLoadState(cleanState);
    postSyncMessage({ type: 'proxy-presets-changed' });
    queueMicrotask(notifyLocalProxyPresetsListeners);
    return result;
  }, []);

  return {
    presets: loadState.presets,
    loadState,
    setPresets,
    resetPresets,
  };
}

export function buildSiteWindowUrl(
  siteId: string,
  tab?: SiteTab,
  filesView?: FileManagerSubView,
  mode?: 'cached'
): string {
  const base = `/sites/${encodeURIComponent(siteId)}`;
  const params = new URLSearchParams();
  if (tab) {
    params.set('tab', tab);
    if (tab === 'files' && filesView === 'transfers') {
      params.set('view', 'transfers');
    }
  }
  if (mode === 'cached') {
    params.set('mode', 'cached');
  }
  const qs = params.toString();
  return qs ? `${base}?${qs}` : base;
}

export async function openSiteManagementWindow(
  site: Pick<Site, 'id'>,
  options: { desktopMode?: boolean; tab?: SiteTab; mode?: 'cached' } = {}
): Promise<{ url: string; blocked: boolean }> {
  const url = buildSiteWindowUrl(site.id, options.tab, undefined, options.mode);
  if (options.desktopMode) {
    await api.openSiteWindow(site.id, options.tab, options.mode);
    return { url, blocked: false };
  }
  const win = window.open(url, `noone-site-${site.id}`);
  if (win) {
    win.focus();
    return { url, blocked: false };
  }
  return { url, blocked: true };
}

export function openSiteInNewTab(siteId: string, tab?: SiteTab): void {
  window.open(buildSiteWindowUrl(siteId, tab), '_blank', 'noopener,noreferrer');
}

export async function focusControlHubWindow(
  desktopMode?: boolean,
  target?: { tab: 'settings'; settingsTab?: string }
): Promise<void> {
  if (target) {
    postSyncMessage({
      type: 'navigate-control-hub',
      tab: target.tab,
      settingsTab: target.settingsTab,
    });
  }
  if (desktopMode) {
    try {
      await api.focusMainWindow();
      return;
    } catch {
      // fall through to direct navigation if native focus fails
    }
  }
  const nextUrl = target
    ? buildHubRouteUrl({
        tab: target.tab,
        groupId: null,
        settingsTab: isSettingsTab(target.settingsTab) ? target.settingsTab : 'appearance',
      })
    : '/';
  const currentUrl = `${window.location.pathname}${window.location.search}`;
  if (currentUrl !== nextUrl) {
    window.location.assign(nextUrl);
  }
}
