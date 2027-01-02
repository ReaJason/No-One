import {
  ApiError,
  classifyError,
  formatErrorInline,
  formatErrorMessage,
  runtimesMatch,
  type AppError,
  type ClassifyErrorOptions,
  type ErrorActionKind,
  type ErrorCategory,
  type ErrorContext,
  type ErrorInput,
  type ErrorLike,
} from './lib/errors.ts';
import { registerDesktopClipboard } from './lib/clipboard.ts';
import {
  registerDesktopNotifications,
  setDesktopNotificationsSupported,
} from './lib/desktopNotifications.ts';
import { getCurrentLocale, type LocaleMode } from './lib/locale.ts';
import { notifyOpsecResponse } from './lib/opsec.ts';
import { registerDesktopFileSaver, saveBlobWithPicker } from './lib/saveFile.ts';
import { createDatabaseApi } from './api/database.ts';
import { createDotNetApi } from './api/dotnet.ts';
import { createFilesApi } from './api/files.ts';
import { createHttpApi } from './api/http.ts';
import { createJavaApi } from './api/java.ts';
import { createPluginsApi } from './api/plugins.ts';
import { createReconApi } from './api/recon.ts';
import { createRelayApi } from './api/relay.ts';
import { createSitesApi } from './api/sites.ts';
import { createSystemApi } from './api/system.ts';
import { createTrafficApi } from './api/traffic.ts';
import type { ApiTransport, JavaRecipesModule } from './api/transport.ts';

let javaRecipesModulePromise: Promise<JavaRecipesModule> | null = null;
let javaRecipesModuleLoaded = false;

function loadJavaRecipesModule(): Promise<JavaRecipesModule> {
  if (!javaRecipesModulePromise) {
    javaRecipesModulePromise = import('./lib/java/javaRecipes.ts')
      .then((mod) => {
        javaRecipesModuleLoaded = true;
        return mod;
      })
      .catch((err) => {
        javaRecipesModulePromise = null;
        throw err;
      });
  }
  return javaRecipesModulePromise;
}

/** @internal Exposed for unit tests verifying lazy loading of javaRecipes.ts. */
export function isJavaRecipesModuleLoadedForTest(): boolean {
  return javaRecipesModuleLoaded;
}

export const MAX_ASYNC_UPLOAD_BYTES = 512 * 1024 * 1024;

declare global {
  interface Window {
    __NOONE__?: { apiBaseURL: string; token: string };
  }
}

export {
  ApiError,
  classifyError,
  formatErrorInline,
  formatErrorMessage,
  runtimesMatch,
  type AppError,
  type ClassifyErrorOptions,
  type ErrorActionKind,
  type ErrorCategory,
  type ErrorContext,
  type ErrorInput,
  type ErrorLike,
};

export type SessionSource = 'desktop' | 'meta' | 'dev_browser' | 'none';

export type UnauthorizedHandler = (err: ApiError) => void;
let unauthorizedHandler: UnauthorizedHandler | null = null;

export function setUnauthorizedHandler(handler: UnauthorizedHandler | null): void {
  unauthorizedHandler = handler;
}

function notifyUnauthorizedIfNeeded(path: string, err: ApiError): void {
  if (err.status !== 401 || err.code !== 'unauthorized') return;
  if (path === '/api/dev/session' || path.startsWith('/api/dev/session?')) return;
  unauthorizedHandler?.(err);
}

export function isDesktopRuntime(): boolean {
  return typeof window !== 'undefined' && Boolean(window.__NOONE__);
}

const DEV_BROWSER_TOKEN_KEY = 'noone-dev-session-token';
const DEV_HASH_TOKEN_PARAM = 'noone-dev-token';

function isLoopbackHostname(hostname: string): boolean {
  const h = hostname.trim().toLowerCase();
  return h === '127.0.0.1' || h === 'localhost' || h === '::1' || h === '[::1]';
}

function readDevBrowserSessionToken(): string {
  if (typeof window === 'undefined' || !isLoopbackHostname(window.location.hostname)) {
    return '';
  }
  try {
    return sessionStorage.getItem(DEV_BROWSER_TOKEN_KEY)?.trim() || '';
  } catch {
    return '';
  }
}

export function setDevBrowserSessionToken(token: string): void {
  if (typeof window === 'undefined' || !isLoopbackHostname(window.location.hostname)) {
    return;
  }
  const clean = token.trim();
  if (!clean) return;
  try {
    sessionStorage.setItem(DEV_BROWSER_TOKEN_KEY, clean);
  } catch {
    // ignore storage errors
  }
}

export function clearDevBrowserSessionToken(): void {
  if (typeof window === 'undefined') return;
  try {
    sessionStorage.removeItem(DEV_BROWSER_TOKEN_KEY);
  } catch {
    // ignore storage errors
  }
}

export function bootstrapDevBrowserSessionFromHash(): boolean {
  if (typeof window === 'undefined' || !isLoopbackHostname(window.location.hostname)) {
    return false;
  }
  const rawHash = window.location.hash.replace(/^#/, '');
  if (!rawHash) return false;
  const params = new URLSearchParams(rawHash);
  const token = params.get(DEV_HASH_TOKEN_PARAM)?.trim() || '';
  if (!token) return false;

  setDevBrowserSessionToken(token);
  params.delete(DEV_HASH_TOKEN_PARAM);
  const remainingHash = params.toString();
  const nextURL = `${window.location.pathname}${window.location.search}${remainingHash ? `#${remainingHash}` : ''}`;
  try {
    window.history.replaceState(null, '', nextURL);
  } catch {
    // ignore history errors
  }
  return true;
}

bootstrapDevBrowserSessionFromHash();

export function getSessionSource(): SessionSource {
  if (typeof document !== 'undefined') {
    const meta = document.querySelector('meta[name="noone-token"]');
    if (meta?.getAttribute('content')?.trim()) return 'meta';
  }
  if (typeof window !== 'undefined' && window.__NOONE__?.token?.trim()) {
    return 'desktop';
  }
  if (readDevBrowserSessionToken()) {
    return 'dev_browser';
  }
  return 'none';
}

export function isDesktopSession(): boolean {
  return getSessionSource() === 'desktop';
}

function getSessionToken(): string {
  const meta =
    typeof document !== 'undefined' ? document.querySelector('meta[name="noone-token"]') : null;
  return (
    meta?.getAttribute('content')?.trim() ||
    (typeof window !== 'undefined' ? window.__NOONE__?.token?.trim() : '') ||
    readDevBrowserSessionToken()
  );
}

export function hasSessionToken(): boolean {
  return getSessionToken().length > 0;
}

export function apiURL(path: string): string {
  if (!path.startsWith('/api/')) {
    throw new Error(`Invalid API path: ${path}`);
  }
  const base = typeof window !== 'undefined' ? window.__NOONE__?.apiBaseURL || '' : '';
  return `${base}${path}`;
}

function sitePath(id: string, suffix = ''): string {
  return `/api/sites/${encodeURIComponent(id)}${suffix}`;
}

async function reqBlobResponse(path: string): Promise<{ blob: Blob; headers: Headers }> {
  const token = getSessionToken();
  const url = apiURL(path);
  const res = await fetch(url, {
    headers: token ? { 'X-NoOne-Token': token } : undefined,
  });
  if (res.ok) notifyOpsecResponse(res);
  if (!res.ok) {
    let data: any = {};
    try {
      data = await res.json();
    } catch {
      data = {};
    }
    const apiErr = new ApiError(
      data.error_code || 'http_error',
      data.error_message || `HTTP ${res.status}`,
      res.status,
      { path }
    );
    notifyUnauthorizedIfNeeded(path, apiErr);
    throw apiErr;
  }
  return { blob: await res.blob(), headers: res.headers };
}

function uploadFormData<T>(
  path: string,
  formData: FormData,
  onProgress?: (loaded: number, total: number) => void,
  signal?: AbortSignal
): Promise<T> {
  return new Promise((resolve, reject) => {
    if (signal?.aborted) {
      reject(new ApiError('aborted', 'Upload cancelled', 0));
      return;
    }
    const xhr = new XMLHttpRequest();
    const onAbortSignal = () => {
      xhr.abort();
    };
    const cleanup = () => {
      signal?.removeEventListener('abort', onAbortSignal);
    };
    signal?.addEventListener('abort', onAbortSignal, { once: true });
    xhr.open('POST', apiURL(path));
    const token = getSessionToken();
    if (token) xhr.setRequestHeader('X-NoOne-Token', token);
    xhr.upload.onprogress = (ev) => {
      if (onProgress && ev.lengthComputable) onProgress(ev.loaded, ev.total);
    };
    xhr.onload = () => {
      cleanup();
      let data: any = {};
      try {
        data = xhr.responseText ? JSON.parse(xhr.responseText) : {};
      } catch {
        data = { error_message: xhr.responseText };
      }
      if (xhr.status >= 200 && xhr.status < 300) {
        resolve(data as T);
      } else {
        const apiErr = new ApiError(
          data.error_code || 'http_error',
          data.error_message || `HTTP ${xhr.status}`,
          xhr.status,
          { path }
        );
        notifyUnauthorizedIfNeeded(path, apiErr);
        reject(apiErr);
      }
    };
    xhr.onerror = () => {
      cleanup();
      reject(new ApiError('network_error', 'Upload connection interrupted', 0));
    };
    xhr.onabort = () => {
      cleanup();
      reject(new ApiError('aborted', 'Upload cancelled', 0));
    };
    xhr.send(formData);
  });
}

export async function requestJson<T>(path: string, init?: RequestInit): Promise<T> {
  return req<T>(path, init);
}

async function req<T>(path: string, init?: RequestInit): Promise<T> {
  const token = getSessionToken();
  const headers = new Headers(init?.headers);
  if (token && !headers.has('X-NoOne-Token')) {
    headers.set('X-NoOne-Token', token);
  }
  if (!(init?.body instanceof FormData) && !headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json');
  }
  const res = await fetch(apiURL(path), {
    ...init,
    headers,
  });
  if (res.ok) notifyOpsecResponse(res);
  const text = await res.text();
  let data: any = {};
  let jsonParseFailed = false;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      jsonParseFailed = true;
      data = { error_message: text };
    }
  }
  if (!res.ok) {
    const nestedErr = data && typeof data.error === 'object' && data.error ? data.error : null;
    const errorCode =
      (typeof data.error_code === 'string' && data.error_code) ||
      (typeof nestedErr?.code === 'string' && nestedErr.code) ||
      'http_error';
    const errorMessage =
      (typeof data.error_message === 'string' && data.error_message) ||
      (typeof nestedErr?.message === 'string' && nestedErr.message) ||
      `HTTP ${res.status}`;
    const mergedDetails: Record<string, unknown> = {};
    if (nestedErr?.details && typeof nestedErr.details === 'object') {
      Object.assign(mergedDetails, nestedErr.details as Record<string, unknown>);
    }
    if (data.details && typeof data.details === 'object') {
      Object.assign(mergedDetails, data.details as Record<string, unknown>);
    }
    for (const key of [
      'upgrade_required_site_ids',
      'upgrade_required_site_names',
      'referencing_sites',
      'referencing_proxies',
      'rollback_guide',
    ]) {
      if (data[key] !== undefined && mergedDetails[key] === undefined) {
        mergedDetails[key] = data[key];
      }
    }
    const apiErr = new ApiError(errorCode, errorMessage, res.status, {
      path,
      failedIndex: typeof data.failed_index === 'number' ? data.failed_index : undefined,
      sqlState: typeof data.sql_state === 'string' ? data.sql_state : undefined,
      vendorCode:
        data.vendor_code !== undefined && data.vendor_code !== null
          ? String(data.vendor_code)
          : undefined,
      details: Object.keys(mergedDetails).length > 0 ? mergedDetails : undefined,
    });
    notifyUnauthorizedIfNeeded(path, apiErr);
    throw apiErr;
  }
  if (jsonParseFailed) {
    throw new ApiError('invalid_json', `Unexpected non-JSON response from ${path}`, res.status);
  }
  return data as T;
}

const transport: ApiTransport = {
  req,
  reqBlobResponse,
  uploadFormData,
  sitePath,
  apiURL,
  getSessionToken,
  isDesktopRuntime,
  loadJavaRecipesModule,
  saveBlobWithPicker,
};

const systemApi = createSystemApi(transport);

export const api = {
  ...systemApi,
  getWorkspace: async () => {
    const ws = await systemApi.getWorkspace();
    if (typeof ws.native_notifications === 'boolean') {
      setDesktopNotificationsSupported(ws.native_notifications);
    }
    return ws;
  },
  ...createTrafficApi(transport),
  ...createRelayApi(transport),
  ...createSitesApi(transport),
  ...createFilesApi(transport),
  ...createHttpApi(transport),
  ...createDatabaseApi(transport),
  ...createJavaApi(transport),
  ...createDotNetApi(transport),
  ...createPluginsApi(transport),
  ...createReconApi(transport),
};

export function formatErrorHint(
  err: unknown,
  locale?: LocaleMode,
  options?: ClassifyErrorOptions
): string {
  const activeLocale = locale ?? getCurrentLocale();
  return formatErrorMessage(classifyError(err, activeLocale, options), activeLocale, {
    includeDetail: true,
  });
}

registerDesktopFileSaver({
  isDesktopRuntime,
  saveDesktopFile: (body) => api.saveDesktopFile(body),
});

registerDesktopClipboard({
  isDesktopRuntime,
  readDesktopClipboard: () => api.readDesktopClipboard(),
  writeDesktopClipboard: (text) => api.writeDesktopClipboard(text),
});

registerDesktopNotifications({
  isDesktopRuntime,
  sendDesktopNotification: (body) => api.sendDesktopNotification(body),
});
