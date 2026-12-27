import type { I18nKey } from './i18n/en.ts';
import type { LocaleMode } from './locale.ts';
import { isZhHeadingSegmenterReady, preloadZhHeadingSegmenter } from './zhHeadingBreak.ts';

export type LocaleMessages = Readonly<Record<I18nKey, string>>;

export interface LocaleBundle {
  locale: LocaleMode;
  messages: LocaleMessages;
}

export interface LocaleLoaderDeps {
  importEn: () => Promise<LocaleMessages>;
  importZh: () => Promise<LocaleMessages>;
  preloadZhSegmenter: () => Promise<boolean>;
  isZhSegmenterReady: () => boolean;
}

export interface LocaleLoader {
  getCachedMessages: (locale: LocaleMode) => LocaleMessages | undefined;
  loadMessages: (locale: LocaleMode) => Promise<LocaleMessages>;
  resetForTest: () => void;
}

export function createLocaleLoader(deps: LocaleLoaderDeps): LocaleLoader {
  const messageCache = new Map<LocaleMode, LocaleMessages>();
  const inflightLoads = new Map<LocaleMode, Promise<LocaleMessages>>();

  function getCachedMessages(locale: LocaleMode): LocaleMessages | undefined {
    return messageCache.get(locale);
  }

  function loadMessages(locale: LocaleMode): Promise<LocaleMessages> {
    const cached = messageCache.get(locale);
    if (cached) {
      if (locale === 'zh' && !deps.isZhSegmenterReady()) {
        return deps.preloadZhSegmenter().then(() => cached);
      }
      return Promise.resolve(cached);
    }

    let inflight = inflightLoads.get(locale);
    if (!inflight) {
      inflight = (async () => {
        if (locale === 'zh') {
          const [messages] = await Promise.all([deps.importZh(), deps.preloadZhSegmenter()]);
          messageCache.set('zh', messages);
          return messages;
        }
        const messages = await deps.importEn();
        messageCache.set('en', messages);
        return messages;
      })().finally(() => {
        inflightLoads.delete(locale);
      });
      inflightLoads.set(locale, inflight);
    }
    return inflight;
  }

  function resetForTest(): void {
    messageCache.clear();
    inflightLoads.clear();
  }

  return {
    getCachedMessages,
    loadMessages,
    resetForTest,
  };
}

const defaultLocaleLoader = createLocaleLoader({
  importEn: () => import('./i18n/en.ts').then((mod) => mod.EN_MESSAGES),
  importZh: () => import('./i18n/zh.ts').then((mod) => mod.ZH_MESSAGES),
  preloadZhSegmenter: preloadZhHeadingSegmenter,
  isZhSegmenterReady: isZhHeadingSegmenterReady,
});

export function getCachedLocaleMessages(locale: LocaleMode): LocaleMessages | undefined {
  return defaultLocaleLoader.getCachedMessages(locale);
}

export function loadLocaleMessages(locale: LocaleMode): Promise<LocaleMessages> {
  return defaultLocaleLoader.loadMessages(locale);
}

/** @internal Exposed for deterministic unit tests. */
export function resetLocaleLoaderForTest(): void {
  defaultLocaleLoader.resetForTest();
}
