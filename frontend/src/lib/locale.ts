export const LOCALE_STORAGE_KEY = 'noone-locale';

export type LocaleMode = 'en' | 'zh';
export type LocalePreference = 'system' | LocaleMode;

export const DEFAULT_LOCALE_PREFERENCE: LocalePreference = 'system';

export function normalizeLocalePreference(raw: string | null | undefined): LocalePreference {
  if (raw === 'en' || raw === 'zh' || raw === 'system') return raw;
  return DEFAULT_LOCALE_PREFERENCE;
}

export function matchSupportedLocale(tag: string | null | undefined): LocaleMode | null {
  if (!tag) return null;
  const primary = tag.trim().toLowerCase().split(/[-_]/)[0];
  if (primary === 'zh') return 'zh';
  if (primary === 'en') return 'en';
  return null;
}

export function detectSystemLocale(
  candidates?: readonly (string | null | undefined)[]
): LocaleMode {
  const list =
    candidates ??
    (typeof navigator !== 'undefined'
      ? navigator.languages && navigator.languages.length > 0
        ? navigator.languages
        : navigator.language
          ? [navigator.language]
          : []
      : []);

  for (const tag of list) {
    const matched = matchSupportedLocale(tag);
    if (matched) return matched;
  }
  return 'en';
}

export function resolveLocale(
  preference: LocalePreference,
  systemLocale: LocaleMode = detectSystemLocale()
): LocaleMode {
  return preference === 'system' ? systemLocale : preference;
}

export function toHtmlLang(locale: LocaleMode): 'zh-CN' | 'en' {
  return locale === 'zh' ? 'zh-CN' : 'en';
}

let currentActiveLocale: LocaleMode = 'en';

export function getCurrentLocale(): LocaleMode {
  return currentActiveLocale;
}

export function setCurrentLocale(locale: LocaleMode): void {
  currentActiveLocale = locale;
}
