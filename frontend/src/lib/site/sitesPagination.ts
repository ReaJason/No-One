export const SITE_PAGE_SIZE_OPTIONS = [20, 50, 100, 200] as const;

export type SitePageSize = (typeof SITE_PAGE_SIZE_OPTIONS)[number];

export const DEFAULT_SITE_PAGE_SIZE: SitePageSize = 20;

export const SITE_PAGE_SIZE_STORAGE_KEY = 'noone-sites-page-size';

export interface SitesPaginationResult<T> {
  currentPage: number;
  totalPages: number;
  totalItems: number;
  pagedItems: T[];
}

export function normalizeSitePageSize(value: unknown, fallback: SitePageSize): SitePageSize {
  const numeric = typeof value === 'number' ? value : Number(value);
  if (!Number.isFinite(numeric)) {
    return fallback;
  }
  const matched = SITE_PAGE_SIZE_OPTIONS.find((option) => option === numeric);
  return matched ?? fallback;
}

export function loadStoredSitePageSize(
  storage: Pick<Storage, 'getItem'> | null,
  key: string,
  fallback: SitePageSize
): SitePageSize {
  if (!storage) {
    return fallback;
  }
  try {
    return normalizeSitePageSize(storage.getItem(key), fallback);
  } catch {
    return fallback;
  }
}

export function saveStoredSitePageSize(
  storage: Pick<Storage, 'setItem'> | null,
  key: string,
  pageSize: SitePageSize
): void {
  if (!storage) {
    return;
  }
  try {
    storage.setItem(key, String(pageSize));
  } catch {
    // ignore storage errors
  }
}

export function computeSitesPagination<T>(
  items: readonly T[],
  requestedPage: number,
  pageSize: SitePageSize
): SitesPaginationResult<T> {
  const totalItems = items.length;
  const totalPages = Math.max(1, Math.ceil(totalItems / pageSize));
  const parsedPage = Number.isFinite(requestedPage) ? Math.trunc(requestedPage) : 1;
  const currentPage = Math.min(Math.max(1, parsedPage || 1), totalPages);
  const start = (currentPage - 1) * pageSize;
  return {
    currentPage,
    totalPages,
    totalItems,
    pagedItems: items.slice(start, start + pageSize),
  };
}
