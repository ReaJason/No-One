import React, { createContext, useCallback, useContext, useEffect, useState } from 'react';

import { EN_MESSAGES, type I18nKey, type TranslateFn } from '@/lib/i18n/en';
import { ZH_MESSAGES } from '@/lib/i18n/zh';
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

export { EN_MESSAGES, ZH_MESSAGES, getCurrentLocale };
export type { I18nKey, LocaleMode, LocalePreference, TranslateFn };

const MESSAGES: Record<LocaleMode, Record<I18nKey, string>> = {
  en: EN_MESSAGES,
  zh: ZH_MESSAGES,
};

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

setCurrentLocale(resolveLocale(loadInitialLocalePreference()));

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
  t: (key, params) => interpolate(EN_MESSAGES[key], params),
});

export const I18nProvider: React.FC<{ children: React.ReactNode }> = ({ children }) => {
  const [localePreference, setLocalePreferenceState] = useState<LocalePreference>(
    loadInitialLocalePreference
  );
  const [systemLocale, setSystemLocale] = useState<LocaleMode>(detectSystemLocale);

  const locale = resolveLocale(localePreference, systemLocale);

  useEffect(() => {
    if (typeof window === 'undefined') return;
    const onLanguageChange = () => {
      setSystemLocale(detectSystemLocale());
    };
    window.addEventListener('languagechange', onLanguageChange);
    return () => window.removeEventListener('languagechange', onLanguageChange);
  }, []);

  useEffect(() => {
    setCurrentLocale(locale);
    document.documentElement.lang = toHtmlLang(locale);
  }, [locale]);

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
    setLocale(locale === 'en' ? 'zh' : 'en');
  }, [locale, setLocale]);

  const t = useCallback<TranslateFn>(
    (key, params) => interpolate(MESSAGES[locale][key], params),
    [locale]
  );

  return (
    <I18nContext.Provider value={{ locale, localePreference, setLocale, toggleLocale, t }}>
      {children}
    </I18nContext.Provider>
  );
};

export function useI18n(): I18nContextValue {
  return useContext(I18nContext);
}
