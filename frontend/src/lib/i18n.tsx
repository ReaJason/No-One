import React, { createContext, useCallback, useContext, useEffect, useState } from 'react';

import type { I18nKey, TranslateFn } from '@/lib/i18n/en';
import {
  getCachedLocaleMessages,
  loadLocaleMessages,
  type LocaleBundle,
  type LocaleMessages,
} from '@/lib/i18nLoader';
import {
  DEFAULT_LOCALE_PREFERENCE,
  LOCALE_STORAGE_KEY,
  detectSystemLocale,
  getCurrentLocale,
  normalizeLocalePreference,
  resolveLocale,
  setCurrentLocale,
  toHtmlLang,
  type LocaleMode,
  type LocalePreference,
} from '@/lib/locale';
import { postSyncMessage, subscribeSyncMessages } from '@/lib/windowSyncCore';

export { getCurrentLocale, loadLocaleMessages };
export type { I18nKey, LocaleMode, LocalePreference, TranslateFn };

function loadInitialLocalePreference(): LocalePreference {
  try {
    if (typeof localStorage !== 'undefined') {
      return normalizeLocalePreference(localStorage.getItem(LOCALE_STORAGE_KEY));
    }
  } catch {
    // ignore storage errors
  }
  return DEFAULT_LOCALE_PREFERENCE;
}

const initialResolvedLocale = resolveLocale(loadInitialLocalePreference());
setCurrentLocale(initialResolvedLocale);

export async function preloadInitialLocale(): Promise<LocaleMessages> {
  const initialLocale = resolveLocale(loadInitialLocalePreference());
  setCurrentLocale(initialLocale);
  if (typeof document !== 'undefined') {
    document.documentElement.lang = toHtmlLang(initialLocale);
  }
  return loadLocaleMessages(initialLocale);
}

export function interpolate(template: string, params?: Record<string, string | number>): string {
  if (!params) return template;
  return template.replace(/\{(\w+)\}/g, (_, key: string) =>
    params[key] !== undefined ? String(params[key]) : `{${key}}`
  );
}

interface I18nContextValue {
  locale: LocaleMode;
  localePreference: LocalePreference;
  setLocale: (next: LocalePreference) => void;
  toggleLocale: () => void;
  t: TranslateFn;
}

const I18nContext = createContext<I18nContextValue>({
  locale: 'en',
  localePreference: DEFAULT_LOCALE_PREFERENCE,
  setLocale: () => {},
  toggleLocale: () => {},
  t: (key, params) => {
    const cached = getCachedLocaleMessages(getCurrentLocale()) ?? getCachedLocaleMessages('en');
    return interpolate(cached ? cached[key] : key, params);
  },
});

export const I18nProvider: React.FC<{ children: React.ReactNode }> = ({ children }) => {
  const [localePreference, setLocalePreferenceState] = useState<LocalePreference>(
    loadInitialLocalePreference
  );
  const [systemLocale, setSystemLocale] = useState<LocaleMode>(detectSystemLocale);

  const requestedLocale = resolveLocale(localePreference, systemLocale);
  const [activeBundle, setActiveBundle] = useState<LocaleBundle | null>(() => {
    const cached = getCachedLocaleMessages(requestedLocale);
    return cached ? { locale: requestedLocale, messages: cached } : null;
  });

  useEffect(() => {
    if (typeof window === 'undefined') return;
    const onLanguageChange = () => {
      setSystemLocale(detectSystemLocale());
    };
    window.addEventListener('languagechange', onLanguageChange);
    return () => window.removeEventListener('languagechange', onLanguageChange);
  }, []);

  useEffect(() => {
    if (activeBundle?.locale === requestedLocale) return;

    const cached = getCachedLocaleMessages(requestedLocale);
    if (cached && requestedLocale !== 'zh') {
      setActiveBundle({ locale: requestedLocale, messages: cached });
      return;
    }

    let cancelled = false;
    void loadLocaleMessages(requestedLocale)
      .then((messages) => {
        if (!cancelled) {
          setActiveBundle({ locale: requestedLocale, messages });
        }
      })
      .catch(() => {
        // Keep previous messages visible if dynamic import fails.
      });
    return () => {
      cancelled = true;
    };
  }, [activeBundle?.locale, requestedLocale]);

  const activeLocale = activeBundle?.locale ?? requestedLocale;

  useEffect(() => {
    setCurrentLocale(activeLocale);
    if (typeof document !== 'undefined') {
      document.documentElement.lang = toHtmlLang(activeLocale);
    }
  }, [activeLocale]);

  useEffect(() => {
    return subscribeSyncMessages((msg) => {
      if (msg.type === 'locale-changed') {
        const nextPref = normalizeLocalePreference(msg.locale);
        setCurrentLocale(resolveLocale(nextPref));
        setLocalePreferenceState(nextPref);
      }
    });
  }, []);

  const setLocale = useCallback((next: LocalePreference) => {
    const normalized = normalizeLocalePreference(next);
    setCurrentLocale(resolveLocale(normalized));
    setLocalePreferenceState(normalized);
    try {
      localStorage.setItem(LOCALE_STORAGE_KEY, normalized);
    } catch {
      // ignore storage errors
    }
    postSyncMessage({ type: 'locale-changed', locale: normalized });
  }, []);

  const toggleLocale = useCallback(() => {
    setLocale(requestedLocale === 'en' ? 'zh' : 'en');
  }, [requestedLocale, setLocale]);

  const t = useCallback<TranslateFn>(
    (key, params) => interpolate(activeBundle ? activeBundle.messages[key] : key, params),
    [activeBundle]
  );

  if (!activeBundle) {
    return null;
  }

  return (
    <I18nContext.Provider
      value={{ locale: activeBundle.locale, localePreference, setLocale, toggleLocale, t }}
    >
      {children}
    </I18nContext.Provider>
  );
};

export function useI18n(): I18nContextValue {
  return useContext(I18nContext);
}
