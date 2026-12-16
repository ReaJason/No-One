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
import {
  PROCESS_TAG_RULES_STORAGE_KEY,
  cloneDefaultProcessTagRules,
  loadProcessTagRules,
  saveProcessTagRules,
  type ProcessTagRule,
} from '@/lib/processTagRules';
import type { FileManagerSubView, Site, SiteTab } from '@/types';

const CHANNEL_NAME = 'noone-control-sync';
const THEME_STORAGE_KEY = 'noone-theme';
export const LOCALE_STORAGE_KEY = 'noone-locale';

export type ThemeMode = 'system' | 'light' | 'dark';
export type LocaleMode = 'en' | 'zh';

export type SyncMessage =
  | { type: 'sites-changed'; siteId?: string }
  | { type: 'transfers-changed'; siteId: string }
  | { type: 'transfer-exported'; siteId: string; taskId: string }
  | { type: 'site-deleted'; siteId: string }
  | { type: 'theme-mode-changed'; mode: ThemeMode }
  | { type: 'locale-changed'; locale: LocaleMode }
  | { type: 'appearance-changed' }
  | { type: 'portscan-presets-changed' }
  | { type: 'process-tag-rules-changed' }
  | { type: 'navigate-control-hub'; tab: 'settings'; settingsTab?: string }
  | { type: 'site-window-hello'; siteId: string }
  | { type: 'site-window-bye'; siteId: string }
  | { type: 'site-window-query' }
  | { type: 'site-window-ping'; nonce: number }
  | { type: 'site-window-pong'; siteId: string; nonce: number };

let sharedChannel: BroadcastChannel | null | undefined;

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

export function postSyncMessage(msg: SyncMessage): void {
  const ch = getChannel();
  if (!ch) return;
  try {
    // BroadcastChannel.postMessage accepts a single message argument (unlike Window.postMessage).
    // oxlint-disable-next-line unicorn/require-post-message-target-origin
    ch.postMessage(msg);
  } catch {
    // ignore closed channel errors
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
  const onMessage = (ev: MessageEvent) => {
    if (ev.data && typeof ev.data === 'object' && typeof ev.data.type === 'string') {
      handler(ev.data as SyncMessage);
    }
  };
  const onStorage = (ev: StorageEvent) => {
    if (ev.key === THEME_STORAGE_KEY) {
      handler({ type: 'theme-mode-changed', mode: normalizeThemeMode(ev.newValue) });
    } else if (ev.key === LOCALE_STORAGE_KEY) {
      handler({ type: 'locale-changed', locale: ev.newValue === 'zh' ? 'zh' : 'en' });
    }
  };
  ch?.addEventListener('message', onMessage);
  window.addEventListener('storage', onStorage);
  return () => {
    ch?.removeEventListener('message', onMessage);
    window.removeEventListener('storage', onStorage);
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

export function buildSiteWindowUrl(
  siteId: string,
  tab?: SiteTab,
  filesView?: FileManagerSubView
): string {
  const base = `/sites/${encodeURIComponent(siteId)}`;
  if (!tab) return base;
  const params = new URLSearchParams({ tab });
  if (tab === 'files' && filesView === 'transfers') {
    params.set('view', 'transfers');
  }
  return `${base}?${params.toString()}`;
}

export async function openSiteManagementWindow(
  site: Pick<Site, 'id'>,
  options: { desktopMode?: boolean; tab?: SiteTab } = {}
): Promise<{ url: string; blocked: boolean }> {
  const url = buildSiteWindowUrl(site.id, options.tab);
  if (options.desktopMode) {
    await api.openSiteWindow(site.id, options.tab);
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
  const params = new URLSearchParams();
  if (target?.tab) params.set('tab', target.tab);
  if (target?.settingsTab) params.set('settingsTab', target.settingsTab);
  const query = params.toString();
  const nextUrl = query ? `/?${query}` : '/';
  if (window.location.pathname !== '/' || (query && window.location.search !== `?${query}`)) {
    window.location.assign(nextUrl);
  }
}
