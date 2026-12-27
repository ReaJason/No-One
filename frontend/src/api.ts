import {
  ApiError,
  classifyError,
  formatErrorInline,
  formatErrorMessage,
  runtimesMatch,
  type AppError,
  type ErrorActionKind,
  type ErrorCategory,
  type ErrorInput,
  type ErrorLike,
} from './lib/errors.ts';
import { getRemoteBaseName } from './components/file-manager/pathUtils.ts';
import { getCurrentLocale, type LocaleMode } from './lib/locale.ts';
import { notifyOpsecResponse } from './lib/opsec.ts';
import {
  registerDesktopFileSaver,
  saveBlobWithPicker,
  type SaveFileResult,
} from './lib/saveFile.ts';
import {
  buildPortScanHistoryQuery,
  parseContentDispositionFilename,
} from './lib/portScanHistory.ts';
import type { JavaScriptedPlugin } from './lib/javaRecipes.ts';

const SCRIPTED_PLUGINS_STORAGE_KEY = 'noone:java_scripted_plugins:v1';
const LEGACY_TYPO_SCRIPTED_PLUGINS_STORAGE_KEY = 'noone:scripted_plugins:v1';
const SCRIPTED_PLUGINS_SKIPPED_BACKUP_KEY = 'noone:java_scripted_plugins:skipped_backup_v1';

type JavaRecipesModule = typeof import('./lib/javaRecipes.ts');
let javaRecipesModulePromise: Promise<JavaRecipesModule> | null = null;
let javaRecipesModuleLoaded = false;

function loadJavaRecipesModule(): Promise<JavaRecipesModule> {
  if (!javaRecipesModulePromise) {
    javaRecipesModulePromise = import('./lib/javaRecipes.ts')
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
import type {
  ActivityExportFormat,
  ActivityExportResult,
  ActivityFilterParams,
  ActivityListParams,
  ActivityListResponse,
  CachedFSDirEntry,
  CachedFSFileEntry,
  CheckConnectionResult,
  ChecksumAlgorithm,
  CmdExecHistoryEntry,
  CmdExecRequest,
  CmdExecResponse,
  CollectionRun,
  ConnectResult,
  CreateSiteShareLinksResponse,
  DatabaseCatalogResult,
  DatabaseConnection,
  DatabaseConnectionInput,
  DatabaseEngine,
  DatabaseEnginePreset,
  DatabaseExportFormat,
  DatabaseExportJob,
  DatabaseExportOptions,
  DatabaseHistoryEntry,
  DatabaseInspectionResult,
  DatabaseMutateResult,
  DatabaseMutationOp,
  DatabaseResult,
  DatabaseSavedQuery,
  DatabaseSession,
  DatabaseSessionResult,
  DevBrowserSessionResult,
  DNSBulkResult,
  DNSQueryResult,
  DotNetAssemblyData,
  DotNetAssemblyInspectRequest,
  DotNetAssemblyInvokeRequest,
  DotNetBundleInspectRequest,
  DotNetBundleInvokeRequest,
  DotNetBundleLoadRequest,
  DotNetBundleUnloadRequest,
  DotNetCompilerManageRequest,
  DotNetCompilerStatusData,
  DotNetContainerHistoryEntry,
  DotNetContainerSnapshotResponse,
  DotNetExecEnvelope,
  DotNetExecHistoryEntry,
  DotNetExecStatusData,
  DotNetGenCatalog,
  DotNetGenOptions,
  DotNetInteropInspectRequest,
  DotNetInteropNativeRequest,
  DotNetInteropRuntimeRequest,
  DotNetNativePERequest,
  DotNetNativeProbeRequest,
  DotNetNativeShellcodeRequest,
  DotNetSnippetCompileData,
  DotNetSnippetCompileRequest,
  DotNetSnippetRunData,
  DotNetSnippetRunRequest,
  InspectDotNetContainerInput,
  RemoveDotNetComponentInput,
  DraftConnectionResult,
  DraftScriptPreview,
  ExportResult,
  FileTransferListResponse,
  FileTransferTask,
  FsArchiveExtractRequest,
  FsArchiveExtractResponse,
  FsArchiveListRequest,
  FsArchiveListResponse,
  FsArchiveRequest,
  FsArchiveResponse,
  FsCopyRequest,
  FsCopyResponse,
  FsDeleteResponse,
  FsDownloadResponse,
  FsListResponse,
  FsMkdirResponse,
  FsReadResponse,
  FsRenameResponse,
  FsSetAttributesResponse,
  FsUploadResponse,
  FsWriteResponse,
  GeneratedScript,
  GeneratorHistoryAppendInput,
  GeneratorHistoryEntry,
  HttpDownloadArgs,
  HttpDownloadListParams,
  JavaScriptedPluginImportResponse,
  JavaScriptedPluginInput,
  JavaScriptedPluginRecord,
  JavaScriptedPluginRunRequest,
  HttpDownloadListResponse,
  HttpDownloadProbeResult,
  HttpDownloadRetryRequest,
  HttpDownloadTask,
  HttpRepeaterHistoryRecord,
  HttpRepeaterPreviewResponse,
  HttpRepeaterSendRequest,
  HttpRepeaterSendResponse,
  ICMPProbeResult,
  ImportSiteShareInput,
  ImportSiteShareResponse,
  IssuedMCPKey,
  JavaContainerHistoryEntry,
  JavaContainerSnapshotResponse,
  JavaBytecodeRunData,
  JavaBytecodeRunRequest,
  JavaExecEnvelope,
  JavaExecHistoryEntry,
  JavaExecProbeData,
  JavaInstrumentActionData,
  JavaInstrumentActionRequest,
  JavaInstrumentStatusData,
  JavaInstrumentStatusRequest,
  JavaFFMCallRequest,
  JavaFFMDlopenMemfdRequest,
  JavaFFMProbeData,
  JavaJARInspectRequest,
  JavaJARInvokeRequest,
  JavaJARLoadRequest,
  JavaJARUnloadRequest,
  JavaJNANativeRequest,
  JavaJNARuntimeRequest,
  JavaNativeBOFData,
  JavaNativeBOFRequest,
  JavaNativePERequest,
  JavaNativeProbeRequest,
  JavaNativeShellcodeRequest,
  JavaRedisExecData,
  JavaRedisExecRequest,
  JavaSecretsScanData,
  JavaSecretsScanRequest,
  LinuxAuditHistoryEntry,
  LinuxAuditReport,
  LinuxAuditRequest,
  JavaInspectorClassBytecodeData,
  JavaInspectorClassDecompileData,
  JavaInspectorClassDecompileRequest,
  JavaInspectorClassInfoData,
  JavaInspectorClassItem,
  JavaInspectorClassTamperCheckData,
  JavaInspectorClassloadersTreeData,
  JavaInspectorDeadlockData,
  JavaInspectorEnvelope,
  JavaInspectorHeapDumpData,
  JavaInspectorHeapHistogramData,
  JavaInspectorHeapInfoData,
  JavaInspectorHistoryEntry,
  JavaInspectorObjectFieldItem,
  JavaInspectorObjectPathSegment,
  JavaInspectorObjectRootItem,
  JavaInspectorObjectSearchHit,
  JavaInspectorProbeData,
  JavaInspectorThreadInterruptData,
  JavaInspectorThreadStackData,
  JavaInspectorThreadsListData,
  JavaSnippetCompileData,
  JavaSnippetCompileRequest,
  JavaSnippetRunData,
  JavaSnippetRunRequest,
  RemoveJavaComponentInput,
  JavaGenOptions,
  JavaGenStatus,
  MCPKeyConfig,
  MCPSitePermission,
  MCPStatus,
  MS17ProbeResult,
  NetBIOSProbeResult,
  OpenWindowResult,
  OpsecStatus,
  OXIDProbeResult,
  ParseSiteShareLinksResponse,
  PluginExecResponse,
  PluginLoadResponse,
  PluginUnloadResponse,
  PortScanCIDRRequest,
  PortScanCIDRTask,
  PortScanCatalogResponse,
  PortScanExportFormat,
  PortScanHistoryEntry,
  PortScanHistoryExportResult,
  PortScanHistoryFilter,
  PortScanPresetInput,
  PortScanRequest,
  PortScanResponse,
  PTYOpenParams,
  PTYResizeRequest,
  PrivilegeElevateRequest,
  PrivilegeElevateResponse,
  PrivilegePreferences,
  PrivilegePreferencesUpdate,
  PrivilegeView,
  ReverseTunnelInput,
  ReverseTunnelStatus,
  RiskPortPreset,
  ProcNetHistoryEntry,
  ProcNetRequest,
  ProcNetResponse,
  ReconDNSBulkRequest,
  ReconDNSQueryRequest,
  ReconHostPortRequest,
  ReconICMPProbeRequest,
  ReconTCPProbeRequest,
  ReconUDPProbeRequest,
  RuntimeType,
  Site,
  SiteCacheSummary,
  SiteDatabaseInspectionResult,
  SiteGroup,
  SitePluginsCacheResponse,
  SitePluginsResponse,
  SiteProxyMode,
  SiteTab,
  SiteTunnelPolicy,
  SiteWorkspacePreferences,
  SMBProbeResult,
  Snapshot,
  TCPProbeResult,
  TrafficProfile,
  TrafficProfilePreview,
  TransferDestination,
  TunnelMetricsSnapshot,
  TunnelProxyConfig,
  TunnelProxyInput,
  TunnelSettings,
  UDPProbeResult,
  UpdateChannel,
  UpdateInstallResult,
  UpdateStatus,
  WindowsStatus,
  WorkspaceInfo,
} from './types';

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
  type ErrorActionKind,
  type ErrorCategory,
  type ErrorInput,
  type ErrorLike,
};

export type SessionSource = 'desktop' | 'meta' | 'dev_browser' | 'none';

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
    throw new ApiError(
      data.error_code || 'http_error',
      data.error_message || `HTTP ${res.status}`,
      res.status
    );
  }
  return { blob: await res.blob(), headers: res.headers };
}

async function fetchSiteFileBlob(
  siteId: string,
  remotePath: string
): Promise<{ blob: Blob; filename: string; contentType?: string }> {
  const q = new URLSearchParams({ path: remotePath });
  const { blob, headers } = await reqBlobResponse(
    sitePath(siteId, `/files/download?${q.toString()}`)
  );
  return {
    blob,
    filename: getRemoteBaseName(remotePath),
    contentType: headers.get('content-type') || undefined,
  };
}

function buildActivityQuery(params?: ActivityListParams): URLSearchParams {
  const q = new URLSearchParams();
  if (params?.limit !== undefined) q.set('limit', String(params.limit));
  if (params?.page !== undefined) q.set('page', String(params.page));
  if (params?.page_size !== undefined) q.set('page_size', String(params.page_size));
  if (params?.offset !== undefined) q.set('offset', String(params.offset));
  if (params?.actor) q.set('actor', params.actor);
  if (params?.site_id) q.set('site_id', params.site_id);
  if (params?.decision) q.set('decision', params.decision);
  if (params?.action) q.set('action', params.action);
  if (params?.request_id) q.set('request_id', params.request_id);
  if (params?.q) q.set('q', params.q);
  if (params?.high_risk) q.set('high_risk', '1');
  if (params?.from) q.set('from', params.from);
  if (params?.to) q.set('to', params.to);
  return q;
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
    throw new ApiError(errorCode, errorMessage, res.status, {
      failedIndex: typeof data.failed_index === 'number' ? data.failed_index : undefined,
      sqlState: typeof data.sql_state === 'string' ? data.sql_state : undefined,
      vendorCode:
        data.vendor_code !== undefined && data.vendor_code !== null
          ? String(data.vendor_code)
          : undefined,
      details: Object.keys(mergedDetails).length > 0 ? mergedDetails : undefined,
    });
  }
  if (jsonParseFailed) {
    throw new ApiError('invalid_json', `Unexpected non-JSON response from ${path}`, res.status);
  }
  return data as T;
}

async function normalizeJavaScriptedPluginRecord(
  rec: JavaScriptedPluginRecord
): Promise<JavaScriptedPluginRecord> {
  const { normalizeScriptedPluginArgsSchema } = await loadJavaRecipesModule();
  return {
    ...rec,
    args_schema: normalizeScriptedPluginArgsSchema(rec.args_schema),
  };
}

async function normalizeJavaScriptedPluginRecords(
  records: readonly JavaScriptedPluginRecord[] | undefined
): Promise<JavaScriptedPluginRecord[]> {
  if (!records || records.length === 0) {
    return [];
  }
  const { normalizeScriptedPluginArgsSchema } = await loadJavaRecipesModule();
  return records.map((rec) => ({
    ...rec,
    args_schema: normalizeScriptedPluginArgsSchema(rec.args_schema),
  }));
}

let pendingLegacyScriptedPluginsSync: Promise<JavaScriptedPluginImportResponse | null> | null =
  null;

function readRawLegacyScriptedPluginsStorage(): {
  rawPrimary: string | null;
  rawTypo: string | null;
} {
  let rawPrimary: string | null = null;
  let rawTypo: string | null = null;
  if (typeof globalThis !== 'undefined' && 'localStorage' in globalThis) {
    try {
      rawPrimary = globalThis.localStorage.getItem(SCRIPTED_PLUGINS_STORAGE_KEY);
      rawTypo = globalThis.localStorage.getItem(LEGACY_TYPO_SCRIPTED_PLUGINS_STORAGE_KEY);
    } catch {
      // ignore storage read errors
    }
  }
  return { rawPrimary, rawTypo };
}

function readLegacyScriptedPluginsFromStorage(
  javaRecipes: JavaRecipesModule,
  rawPrimary: string | null,
  rawTypo: string | null
): JavaScriptedPlugin[] {
  const primary = javaRecipes.loadScriptedPlugins();
  let typoPlugins: JavaScriptedPlugin[] = [];
  if (rawTypo) {
    const parsed = javaRecipes.parseScriptedPluginsImportJson(rawTypo);
    if (!parsed.error) {
      typoPlugins = parsed.plugins;
    }
  }
  const byId = new Map<string, JavaScriptedPlugin>();
  for (const item of primary) {
    byId.set(item.id, item);
  }
  for (const item of typoPlugins) {
    if (!byId.has(item.id)) {
      byId.set(item.id, item);
    }
  }
  return Array.from(byId.values());
}

function saveSkippedLegacyScriptedPluginsBackup(
  rawPrimary: string | null,
  rawTypo: string | null,
  skippedCount: number
): void {
  if (typeof globalThis === 'undefined' || !('localStorage' in globalThis)) return;
  try {
    globalThis.localStorage.setItem(
      SCRIPTED_PLUGINS_SKIPPED_BACKUP_KEY,
      JSON.stringify({
        backed_up_at: new Date().toISOString(),
        skipped: skippedCount,
        primary: rawPrimary,
        legacy_typo: rawTypo,
      })
    );
  } catch {
    // ignore storage quota errors
  }
}

async function listJavaScriptedPluginsImpl(
  query?: string,
  signal?: AbortSignal
): Promise<{ plugins: JavaScriptedPluginRecord[] }> {
  const qs = query && query.trim() ? `?q=${encodeURIComponent(query.trim())}` : '';
  const res = await req<{ plugins: JavaScriptedPluginRecord[] }>(
    `/api/java-script-plugins${qs}`,
    signal ? { signal } : undefined
  );
  return {
    plugins: await normalizeJavaScriptedPluginRecords(res.plugins),
  };
}

async function syncLegacyJavaScriptedPluginsImpl(
  signal?: AbortSignal
): Promise<JavaScriptedPluginImportResponse | null> {
  if (signal?.aborted) {
    throw new DOMException('Aborted', 'AbortError');
  }
  if (pendingLegacyScriptedPluginsSync) {
    return pendingLegacyScriptedPluginsSync;
  }
  const { rawPrimary, rawTypo } = readRawLegacyScriptedPluginsStorage();
  if (rawPrimary === null && rawTypo === null) {
    return null;
  }
  const task = (async () => {
    const javaRecipes = await loadJavaRecipesModule();
    if (signal?.aborted) {
      throw new DOMException('Aborted', 'AbortError');
    }
    const legacy = readLegacyScriptedPluginsFromStorage(javaRecipes, rawPrimary, rawTypo);
    if (legacy.length === 0) {
      if ((rawPrimary && rawPrimary.trim() !== '[]') || (rawTypo && rawTypo.trim() !== '[]')) {
        saveSkippedLegacyScriptedPluginsBackup(rawPrimary, rawTypo, 0);
      }
      javaRecipes.clearLegacyScriptedPluginsStorage();
      return null;
    }
    const imported = await req<JavaScriptedPluginImportResponse>(
      '/api/java-script-plugins/import',
      {
        method: 'POST',
        body: JSON.stringify({
          plugins: legacy.map((item) => ({
            id: item.id,
            name: item.name,
            description: item.description,
            source: item.source,
            method: item.method,
            parent_spec: item.parent_spec ?? { kind: 'tccl' },
            target_release: item.target_release ?? 0,
            args_schema: item.args_schema,
            created_at: item.created_at,
          })),
          overwrite: false,
        }),
      }
    );
    if ((imported.skipped ?? 0) > 0) {
      saveSkippedLegacyScriptedPluginsBackup(rawPrimary, rawTypo, imported.skipped);
    }
    javaRecipes.clearLegacyScriptedPluginsStorage();
    return {
      ...imported,
      plugins: (imported.plugins ?? []).map((rec) => ({
        ...rec,
        args_schema: javaRecipes.normalizeScriptedPluginArgsSchema(rec.args_schema),
      })),
    };
  })();
  pendingLegacyScriptedPluginsSync = task;
  try {
    return await task;
  } finally {
    if (pendingLegacyScriptedPluginsSync === task) {
      pendingLegacyScriptedPluginsSync = null;
    }
  }
}

export const api = {
  getOpsecStatus: () => req<OpsecStatus>('/api/opsec'),
  setOpsecEnabled: (enabled: boolean) =>
    req<OpsecStatus>('/api/opsec', {
      method: 'PUT',
      body: JSON.stringify({ enabled }),
    }),
  listTrafficProfiles: () => req<{ traffic_profiles: TrafficProfile[] }>('/api/traffic-profiles'),
  createTrafficProfile: (trafficProfile: TrafficProfile) =>
    req<{ traffic_profile: TrafficProfile }>('/api/traffic-profiles', {
      method: 'POST',
      body: JSON.stringify(trafficProfile),
    }),
  updateTrafficProfile: (id: string, trafficProfile: TrafficProfile) =>
    req<{ traffic_profile: TrafficProfile }>(`/api/traffic-profiles/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify(trafficProfile),
    }),
  updateTrafficProfilePassword: (id: string, body: { password?: string; rotate?: boolean }) =>
    req<{ traffic_profile: TrafficProfile }>(
      `/api/traffic-profiles/${encodeURIComponent(id)}/password`,
      {
        method: 'PATCH',
        body: JSON.stringify(body),
      }
    ),
  deleteTrafficProfile: (id: string) =>
    req<{ ok: boolean }>(`/api/traffic-profiles/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  previewTrafficProfile: (body: {
    traffic_profile?: TrafficProfile;
    traffic_profile_id?: string;
    sample?: string;
  }) =>
    req<TrafficProfilePreview>('/api/traffic-profiles/preview', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  getWorkspace: () => req<WorkspaceInfo>('/api/workspace'),
  createDevBrowserSession: () =>
    req<DevBrowserSessionResult>('/api/dev/session', {
      method: 'POST',
      headers: { 'X-NoOne-Dev-Entry': '1' },
    }),
  listWindows: () => req<WindowsStatus>('/api/windows'),
  openSiteWindow: (siteId: string, tab?: SiteTab, mode?: 'cached') =>
    req<OpenWindowResult>(`/api/windows/site/${encodeURIComponent(siteId)}`, {
      method: 'POST',
      body: JSON.stringify({
        ...(tab ? { tab } : {}),
        ...(mode ? { mode } : {}),
      }),
    }),
  focusMainWindow: () =>
    req<{ ok: boolean; mode: 'desktop' | 'browser' }>('/api/windows/main', { method: 'POST' }),
  setTheme: (mode: 'system' | 'light' | 'dark') =>
    req<{ ok: boolean; mode: string }>('/api/theme', {
      method: 'POST',
      body: JSON.stringify({ mode }),
    }),
  setTextSize: (size: number) =>
    req<{ ok: boolean; size: number }>('/api/text-size', {
      method: 'POST',
      body: JSON.stringify({ size }),
    }),
  exportDatabase: (destPath?: string) =>
    req<ExportResult>('/api/workspace/export', {
      method: 'POST',
      body: JSON.stringify(destPath ? { dest_path: destPath } : {}),
    }),
  listActivity: (params?: ActivityListParams) => {
    const q = buildActivityQuery(params);
    return req<ActivityListResponse>(`/api/activity?${q.toString()}`);
  },
  exportActivity: async (
    format: ActivityExportFormat,
    params?: ActivityFilterParams
  ): Promise<ActivityExportResult> => {
    const q = buildActivityQuery(params);
    q.set('format', format);
    const { blob, headers } = await reqBlobResponse(`/api/activity/export?${q.toString()}`);
    const disposition = headers.get('content-disposition') || '';
    const match = disposition.match(/filename="?([^";]+)"?/i);
    const filename = match?.[1] || `noone-audit.${format}`;
    const count = Number(headers.get('x-export-count') || '0');
    const truncated = headers.get('x-export-truncated') === 'true';

    const saveResult = await saveBlobWithPicker(
      filename,
      blob,
      headers.get('content-type') || undefined
    );

    return { filename, count, truncated, status: saveResult.status };
  },

  javagenStatus: () => req<JavaGenStatus>('/api/javagen/status'),
  updateJavagenConfig: (javaPath: string) =>
    req<JavaGenStatus>('/api/javagen/config', {
      method: 'PUT',
      body: JSON.stringify({ java_path: javaPath }),
    }),

  getUpdateStatus: () => req<UpdateStatus>('/api/updates/status'),
  saveUpdateSettings: (body: { channel: UpdateChannel; auto_check?: boolean }) =>
    req<UpdateStatus>('/api/updates/settings', {
      method: 'PUT',
      body: JSON.stringify(body),
    }),
  checkUpdates: (manual = true) =>
    req<UpdateStatus>('/api/updates/check', {
      method: 'POST',
      body: JSON.stringify({ manual }),
    }),
  installUpdate: (body: { version: string; relaunch: boolean }) =>
    req<UpdateInstallResult>('/api/updates/install', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  startInstallUpdate: (version: string) =>
    req<UpdateStatus>('/api/updates/install', {
      method: 'POST',
      body: JSON.stringify({ version, relaunch: false, async: true }),
    }),
  relaunchUpdate: () =>
    req<{ relaunching: boolean }>('/api/updates/relaunch', {
      method: 'POST',
      body: JSON.stringify({}),
    }),

  saveDesktopFile: (body: { filename: string; content: string; encoding: 'utf8' | 'base64' }) =>
    req<{ saved: boolean; canceled: boolean; path?: string }>('/api/desktop/save-file', {
      method: 'POST',
      body: JSON.stringify(body),
    }),

  previewScript: (
    runtime: RuntimeType,
    draftId?: string,
    signal?: AbortSignal,
    profile?: string,
    javaOptions?: JavaGenOptions,
    trafficProfile?: TrafficProfile,
    trafficProfileId?: string,
    dotnetOptions?: DotNetGenOptions
  ) =>
    req<DraftScriptPreview>('/api/scripts/preview', {
      method: 'POST',
      body: JSON.stringify({
        runtime,
        ...(profile ? { profile } : {}),
        ...(draftId ? { draft_id: draftId } : {}),
        ...(javaOptions ? { java_options: javaOptions } : {}),
        ...(dotnetOptions ? { dotnet_options: dotnetOptions } : {}),
        ...(trafficProfile ? { traffic_profile: trafficProfile } : {}),
        ...(trafficProfileId ? { traffic_profile_id: trafficProfileId } : {}),
      }),
      signal,
    }),
  listGeneratorHistory: (limit = 50) =>
    req<{ entries: GeneratorHistoryEntry[] }>(
      `/api/generator/history?limit=${encodeURIComponent(String(limit))}`
    ),
  appendGeneratorHistory: (entry: GeneratorHistoryAppendInput) =>
    req<{ entry: GeneratorHistoryEntry }>('/api/generator/history', {
      method: 'POST',
      body: JSON.stringify(entry),
    }),
  deleteGeneratorHistory: (entryId: string) =>
    req<{ ok: boolean }>(`/api/generator/history/${encodeURIComponent(entryId)}`, {
      method: 'DELETE',
    }),
  dotnetgenCatalog: (signal?: AbortSignal) =>
    req<DotNetGenCatalog>('/api/dotnetgen/catalog', signal ? { signal } : undefined),
  convertFileToMemory: (body: {
    runtime: 'java';
    profile?: string;
    source_script: string;
    java_options: JavaGenOptions;
    traffic_profile_id?: string;
  }) =>
    req<DraftScriptPreview>('/api/scripts/file-to-memory', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  testDraftConnection: (
    body: {
      runtime: RuntimeType;
      endpoint: string;
      proxy_mode?: SiteProxyMode;
      proxy_url?: string;
      proxy_site_id?: string;
      allow_hop_upgrade?: boolean;
      tls_verify?: boolean;
      ca_cert_pem?: string;
      tls_fingerprint?: string;
      tls_ja3?: string;
      custom_headers?: Record<string, string>;
      custom_query_params?: Record<string, string>;
      traffic_profile?: TrafficProfile;
      traffic_profile_id?: string;
      draft_id?: string;
    },
    signal?: AbortSignal
  ) =>
    req<DraftConnectionResult>('/api/sites/test-draft', {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),

  listGroups: () => req<{ groups: SiteGroup[] }>('/api/groups'),
  createGroup: (body: { name: string; parent_id?: string | null }) =>
    req<{ group: SiteGroup }>('/api/groups', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  updateGroup: (
    id: string,
    body: { name?: string; parent_id?: string | null; sort_order?: number }
  ) =>
    req<{ group: SiteGroup }>(`/api/groups/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify(body),
    }),
  deleteGroup: (id: string) =>
    req<{
      ok: boolean;
      deleted_group_id: string;
      deleted_group_ids: string[];
      moved_sites_count: number;
    }>(`/api/groups/${encodeURIComponent(id)}`, { method: 'DELETE' }),

  listSites: (includeArchived = true) =>
    req<{ sites: Site[] }>(`/api/sites?include_archived=${includeArchived ? '1' : '0'}`),
  createSite: (body: {
    group_id?: string;
    name: string;
    runtime: RuntimeType;
    endpoint?: string;
    proxy_mode?: SiteProxyMode;
    proxy_url?: string;
    proxy_site_id?: string;
    tls_verify?: boolean;
    ca_cert_pem?: string;
    tls_fingerprint?: string;
    tls_ja3?: string;
    custom_headers?: Record<string, string>;
    custom_query_params?: Record<string, string>;
    traffic_profile?: TrafficProfile;
    traffic_profile_id?: string;
    draft_id?: string;
  }) => req<{ site: Site }>('/api/sites', { method: 'POST', body: JSON.stringify(body) }),
  createSiteShareLinks: (body: { site_ids: string[]; include_proxy?: boolean }) =>
    req<CreateSiteShareLinksResponse>('/api/sites/share-links', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  parseSiteShareLinks: (body: { raw_text?: string; links?: string[] }, signal?: AbortSignal) =>
    req<ParseSiteShareLinksResponse>('/api/sites/share-links/parse', {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  importSiteShareLinks: (body: ImportSiteShareInput) =>
    req<ImportSiteShareResponse>('/api/sites/share-links/import', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  getSite: (id: string) => req<{ site: Site }>(sitePath(id)),
  updateSite: (
    id: string,
    body: {
      group_id?: string;
      name?: string;
      runtime?: RuntimeType;
      endpoint?: string;
      proxy_mode?: SiteProxyMode;
      proxy_url?: string;
      proxy_site_id?: string;
      tls_verify?: boolean;
      ca_cert_pem?: string;
      tls_fingerprint?: string;
      tls_ja3?: string;
      custom_headers?: Record<string, string>;
      custom_query_params?: Record<string, string>;
      traffic_profile?: TrafficProfile;
      traffic_profile_id?: string;
    }
  ) => req<{ site: Site }>(sitePath(id), { method: 'PATCH', body: JSON.stringify(body) }),
  archiveSite: (id: string) => req<{ site: Site }>(sitePath(id, '/archive'), { method: 'POST' }),
  unarchiveSite: (id: string) =>
    req<{ site: Site }>(sitePath(id, '/unarchive'), { method: 'POST' }),
  deleteSite: (id: string) =>
    req<{ ok: boolean; deleted_site_id: string }>(sitePath(id), { method: 'DELETE' }),
  confirmCredential: (id: string) =>
    req<{ site: Site }>(sitePath(id, '/confirm-credential'), { method: 'POST' }),
  generateScript: (
    id: string,
    runtime?: RuntimeType,
    profile?: string,
    javaOptions?: JavaGenOptions,
    trafficProfile?: TrafficProfile,
    trafficProfileId?: string,
    dotnetOptions?: DotNetGenOptions
  ) =>
    req<GeneratedScript>(sitePath(id, '/script'), {
      method: 'POST',
      body: JSON.stringify({
        ...(runtime ? { runtime } : {}),
        ...(profile ? { profile } : {}),
        ...(javaOptions ? { java_options: javaOptions } : {}),
        ...(dotnetOptions ? { dotnet_options: dotnetOptions } : {}),
        ...(trafficProfile ? { traffic_profile: trafficProfile } : {}),
        ...(trafficProfileId ? { traffic_profile_id: trafficProfileId } : {}),
      }),
    }),
  rotateKey: (
    id: string,
    runtime?: RuntimeType,
    profile?: string,
    javaOptions?: JavaGenOptions,
    trafficProfile?: TrafficProfile,
    trafficProfileId?: string,
    dotnetOptions?: DotNetGenOptions
  ) =>
    req<GeneratedScript>(sitePath(id, '/rotate-key'), {
      method: 'POST',
      body: JSON.stringify({
        ...(runtime ? { runtime } : {}),
        ...(profile ? { profile } : {}),
        ...(javaOptions ? { java_options: javaOptions } : {}),
        ...(dotnetOptions ? { dotnet_options: dotnetOptions } : {}),
        ...(trafficProfile ? { traffic_profile: trafficProfile } : {}),
        ...(trafficProfileId ? { traffic_profile_id: trafficProfileId } : {}),
      }),
    }),

  getTunnelSettings: async (): Promise<TunnelSettings> => {
    const res = await req<TunnelSettings | { settings: TunnelSettings }>('/api/tunnel/settings');
    return 'settings' in res && res.settings ? res.settings : (res as TunnelSettings);
  },
  updateTunnelSettings: async (settings: TunnelSettings): Promise<TunnelSettings> => {
    const { updated_at: _omitUpdatedAt, ...payload } = settings as TunnelSettings & {
      updated_at?: string;
    };
    const res = await req<TunnelSettings | { settings: TunnelSettings }>('/api/tunnel/settings', {
      method: 'PUT',
      body: JSON.stringify(payload),
    });
    return 'settings' in res && res.settings ? res.settings : (res as TunnelSettings);
  },
  getSiteTunnelPolicy: async (siteId: string): Promise<SiteTunnelPolicy> => {
    const res = await req<SiteTunnelPolicy | { policy: SiteTunnelPolicy }>(
      sitePath(siteId, '/tunnel-policy')
    );
    return 'policy' in res && res.policy ? res.policy : (res as SiteTunnelPolicy);
  },
  updateSiteTunnelPolicy: async (
    siteId: string,
    body: Pick<
      SiteTunnelPolicy,
      'policy_mode' | 'rules' | 'max_concurrent_streams' | 'max_streams_per_client'
    >
  ): Promise<SiteTunnelPolicy> => {
    const res = await req<SiteTunnelPolicy | { policy: SiteTunnelPolicy }>(
      sitePath(siteId, '/tunnel-policy'),
      {
        method: 'PUT',
        body: JSON.stringify(body),
      }
    );
    return 'policy' in res && res.policy ? res.policy : (res as SiteTunnelPolicy);
  },
  deleteSiteTunnelPolicy: async (siteId: string): Promise<SiteTunnelPolicy | null> => {
    const res = await req<SiteTunnelPolicy | { policy?: SiteTunnelPolicy; ok?: boolean }>(
      sitePath(siteId, '/tunnel-policy'),
      { method: 'DELETE' }
    );
    if ('policy' in res && res.policy) return res.policy;
    if ('policy_mode' in res) return res;
    return null;
  },
  listTunnelProxies: async (): Promise<TunnelProxyConfig[]> => {
    const res = await req<{ proxies?: TunnelProxyConfig[] } | TunnelProxyConfig[]>(
      '/api/tunnel-proxies'
    );
    return Array.isArray(res) ? res : res.proxies || [];
  },
  createTunnelProxy: async (body: TunnelProxyInput): Promise<TunnelProxyConfig> => {
    const res = await req<{ proxy: TunnelProxyConfig } | TunnelProxyConfig>('/api/tunnel-proxies', {
      method: 'POST',
      body: JSON.stringify(body),
    });
    return 'proxy' in res && res.proxy ? res.proxy : (res as TunnelProxyConfig);
  },
  updateTunnelProxy: async (id: string, body: TunnelProxyInput): Promise<TunnelProxyConfig> => {
    const res = await req<{ proxy: TunnelProxyConfig } | TunnelProxyConfig>(
      `/api/tunnel-proxies/${encodeURIComponent(id)}`,
      {
        method: 'PUT',
        body: JSON.stringify(body),
      }
    );
    return 'proxy' in res && res.proxy ? res.proxy : (res as TunnelProxyConfig);
  },
  deleteTunnelProxy: (id: string) =>
    req<{ ok: boolean }>(`/api/tunnel-proxies/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  startTunnelProxy: async (id: string): Promise<TunnelProxyConfig> => {
    const res = await req<{ proxy: TunnelProxyConfig } | TunnelProxyConfig>(
      `/api/tunnel-proxies/${encodeURIComponent(id)}/start`,
      {
        method: 'POST',
        body: JSON.stringify({}),
      }
    );
    return 'proxy' in res && res.proxy ? res.proxy : (res as TunnelProxyConfig);
  },
  stopTunnelProxy: async (id: string): Promise<TunnelProxyConfig> => {
    const res = await req<{ proxy: TunnelProxyConfig } | TunnelProxyConfig>(
      `/api/tunnel-proxies/${encodeURIComponent(id)}/stop`,
      {
        method: 'POST',
        body: JSON.stringify({}),
      }
    );
    return 'proxy' in res && res.proxy ? res.proxy : (res as TunnelProxyConfig);
  },
  getTunnelMetrics: async (): Promise<TunnelMetricsSnapshot> => {
    const res = await req<Partial<TunnelMetricsSnapshot>>('/api/tunnel/metrics');
    return {
      captured_at: res.captured_at,
      by_site: Array.isArray(res.by_site) ? res.by_site : [],
      by_proxy: Array.isArray(res.by_proxy) ? res.by_proxy : [],
    };
  },
  listReverseTunnels: async (signal?: AbortSignal): Promise<ReverseTunnelStatus[]> => {
    const res = await req<
      | ReverseTunnelStatus[]
      | { reverse_tunnels?: ReverseTunnelStatus[]; tunnels?: ReverseTunnelStatus[] }
    >('/api/reverse-tunnels', signal ? { signal } : undefined);
    if (Array.isArray(res)) return res;
    return res.reverse_tunnels || res.tunnels || [];
  },
  createReverseTunnel: async (body: ReverseTunnelInput): Promise<ReverseTunnelStatus> => {
    const res = await req<
      ReverseTunnelStatus | { reverse_tunnel?: ReverseTunnelStatus; tunnel?: ReverseTunnelStatus }
    >('/api/reverse-tunnels', {
      method: 'POST',
      body: JSON.stringify(body),
    });
    if ('reverse_tunnel' in res && res.reverse_tunnel) return res.reverse_tunnel;
    if ('tunnel' in res && res.tunnel) return res.tunnel;
    return res as ReverseTunnelStatus;
  },
  deleteReverseTunnel: (id: string) =>
    req<{ ok?: boolean; deleted?: boolean }>(`/api/reverse-tunnels/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  startReverseTunnel: async (id: string): Promise<ReverseTunnelStatus> => {
    const res = await req<
      ReverseTunnelStatus | { reverse_tunnel?: ReverseTunnelStatus; tunnel?: ReverseTunnelStatus }
    >(`/api/reverse-tunnels/${encodeURIComponent(id)}/start`, {
      method: 'POST',
      body: JSON.stringify({}),
    });
    if ('reverse_tunnel' in res && res.reverse_tunnel) return res.reverse_tunnel;
    if ('tunnel' in res && res.tunnel) return res.tunnel;
    return res as ReverseTunnelStatus;
  },
  stopReverseTunnel: async (id: string): Promise<ReverseTunnelStatus> => {
    const res = await req<
      ReverseTunnelStatus | { reverse_tunnel?: ReverseTunnelStatus; tunnel?: ReverseTunnelStatus }
    >(`/api/reverse-tunnels/${encodeURIComponent(id)}/stop`, {
      method: 'POST',
      body: JSON.stringify({}),
    });
    if ('reverse_tunnel' in res && res.reverse_tunnel) return res.reverse_tunnel;
    if ('tunnel' in res && res.tunnel) return res.tunnel;
    return res as ReverseTunnelStatus;
  },

  connectSite: (id: string, signal?: AbortSignal) =>
    req<ConnectResult>(sitePath(id, '/connect'), { method: 'POST', signal }),
  checkConnection: (id: string, signal?: AbortSignal, options?: { allowHopUpgrade?: boolean }) =>
    req<CheckConnectionResult>(sitePath(id, '/check'), {
      method: 'POST',
      signal,
      ...(options?.allowHopUpgrade ? { body: JSON.stringify({ allow_hop_upgrade: true }) } : {}),
    }),
  upgradeSiteTransport: (id: string, preferred = 'auto') =>
    req<{ site: Site; active_transport: string; candidate_transports: string[] }>(
      sitePath(id, '/transport/upgrade'),
      { method: 'POST', body: JSON.stringify({ preferred }) }
    ),
  downgradeSiteTransport: (id: string) =>
    req<{ site: Site; active_transport: string; candidate_transports: string[] }>(
      sitePath(id, '/transport/downgrade'),
      { method: 'POST', body: JSON.stringify({}) }
    ),
  collectSnapshot: (id: string) =>
    req<{ snapshot: Snapshot; run: CollectionRun }>(sitePath(id, '/collect'), {
      method: 'POST',
      body: JSON.stringify({}),
    }),
  listSnapshots: (id: string, signal?: AbortSignal) =>
    req<{ snapshots: Snapshot[] }>(sitePath(id, '/snapshots'), signal ? { signal } : undefined),
  getSnapshot: (id: string, runId: string, signal?: AbortSignal) =>
    req<{ snapshot: Snapshot }>(
      sitePath(id, `/snapshots/${encodeURIComponent(runId)}`),
      signal ? { signal } : undefined
    ),
  listRuns: (id: string, signal?: AbortSignal) =>
    req<{ runs: CollectionRun[] }>(sitePath(id, '/runs'), signal ? { signal } : undefined),
  runLinuxAudit: (siteId: string, body: LinuxAuditRequest = {}, signal?: AbortSignal) =>
    req<LinuxAuditReport>(sitePath(siteId, '/linux-audit'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  listLinuxAuditHistory: async (
    siteId: string,
    limit?: number,
    signal?: AbortSignal
  ): Promise<{ entries: LinuxAuditHistoryEntry[] }> => {
    const qs = limit && limit > 0 ? `?limit=${limit}` : '';
    const res = await req<{ entries?: LinuxAuditHistoryEntry[] } | LinuxAuditHistoryEntry[]>(
      sitePath(siteId, `/linux-audit/history${qs}`),
      signal ? { signal } : undefined
    );
    return Array.isArray(res) ? { entries: res } : { entries: res.entries ?? [] };
  },

  fileList: (
    siteId: string,
    params: {
      path?: string;
      page?: number;
      page_size?: number;
      sort?: string;
      order?: string;
      include_attributes?: boolean;
    },
    signal?: AbortSignal
  ) => {
    const q = new URLSearchParams();
    if (params.path) q.set('path', params.path);
    if (params.page) q.set('page', String(params.page));
    if (params.page_size) q.set('page_size', String(params.page_size));
    if (params.sort) q.set('sort', params.sort);
    if (params.order) q.set('order', params.order);
    if (params.include_attributes) q.set('include_attributes', '1');
    return req<FsListResponse>(
      sitePath(siteId, `/files/list?${q.toString()}`),
      signal ? { signal } : undefined
    );
  },
  fileRead: (
    siteId: string,
    params: {
      path: string;
      mode?: 'bytes' | 'lines';
      offset?: number;
      start_line?: number;
      limit?: number;
    }
  ) => {
    const q = new URLSearchParams();
    q.set('path', params.path);
    if (params.mode) q.set('mode', params.mode);
    if (params.offset !== undefined) q.set('offset', String(params.offset));
    if (params.start_line !== undefined) q.set('start_line', String(params.start_line));
    if (params.limit !== undefined) q.set('limit', String(params.limit));
    return req<FsReadResponse>(sitePath(siteId, `/files/read?${q.toString()}`));
  },
  fileWrite: (
    siteId: string,
    body: { path: string; content: string; create_parents?: boolean; overwrite?: boolean }
  ) =>
    req<FsWriteResponse>(sitePath(siteId, '/files/write'), {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  fileUpload: (
    siteId: string,
    remotePath: string,
    file: File,
    createParents = true,
    onProgress?: (loaded: number, total: number) => void,
    options?: { overwrite?: boolean; signal?: AbortSignal }
  ): Promise<FsUploadResponse> => {
    return new Promise((resolve, reject) => {
      if (options?.signal?.aborted) {
        reject(new ApiError('aborted', 'Upload cancelled', 0));
        return;
      }
      const fd = new FormData();
      fd.append('path', remotePath);
      fd.append('create_parents', createParents ? '1' : '0');
      fd.append('overwrite', options?.overwrite === false ? '0' : '1');
      fd.append('file', file);
      const xhr = new XMLHttpRequest();
      const onAbortSignal = () => {
        xhr.abort();
      };
      const cleanup = () => {
        options?.signal?.removeEventListener('abort', onAbortSignal);
      };
      options?.signal?.addEventListener('abort', onAbortSignal, { once: true });
      xhr.open('POST', apiURL(sitePath(siteId, '/files/upload')));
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
          resolve(data as FsUploadResponse);
        } else {
          reject(
            new ApiError(
              data.error_code || 'http_error',
              data.error_message || `HTTP ${xhr.status}`,
              xhr.status
            )
          );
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
      xhr.send(fd);
    });
  },
  confirmDeployment: (siteId: string, trafficProfileHash: string) =>
    req<{ site: Site }>(sitePath(siteId, '/deployment/confirm'), {
      method: 'POST',
      body: JSON.stringify({ traffic_profile_hash: trafficProfileHash }),
    }),
  fileDownloadSave: (siteId: string, remotePath: string, saveAs?: string) =>
    req<FsDownloadResponse>(sitePath(siteId, '/files/download-to-workspace'), {
      method: 'POST',
      body: JSON.stringify({ path: remotePath, save_as: saveAs }),
    }),
  fileDownloadBlob: (siteId: string, remotePath: string) => fetchSiteFileBlob(siteId, remotePath),
  fileDownloadBrowser: async (siteId: string, remotePath: string): Promise<SaveFileResult> => {
    const { blob, filename, contentType } = await fetchSiteFileBlob(siteId, remotePath);
    return saveBlobWithPicker(filename, blob, contentType);
  },
  fileDelete: (siteId: string, path: string, recursive: boolean) =>
    req<FsDeleteResponse>(sitePath(siteId, '/files/delete'), {
      method: 'POST',
      body: JSON.stringify({ path, recursive }),
    }),
  fileMkdir: (siteId: string, path: string, createParents = true) =>
    req<FsMkdirResponse>(sitePath(siteId, '/files/mkdir'), {
      method: 'POST',
      body: JSON.stringify({ path, create_parents: createParents }),
    }),
  fileRename: (siteId: string, path: string, newPath: string, overwrite = false) =>
    req<FsRenameResponse>(sitePath(siteId, '/files/rename'), {
      method: 'POST',
      body: JSON.stringify({ path, new_path: newPath, overwrite }),
    }),
  fileCopy: (siteId: string, body: FsCopyRequest) =>
    req<FsCopyResponse>(sitePath(siteId, '/files/copy'), {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  fileSetAttributes: (
    siteId: string,
    path: string,
    attrs: { mode?: number; mtime?: number; atime?: number }
  ) =>
    req<FsSetAttributesResponse>(sitePath(siteId, '/files/attributes'), {
      method: 'POST',
      body: JSON.stringify({ path, ...attrs }),
    }),
  fileArchive: (siteId: string, body: FsArchiveRequest) =>
    req<FsArchiveResponse>(sitePath(siteId, '/files/archive'), {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  fileArchiveList: (siteId: string, body: FsArchiveListRequest) =>
    req<FsArchiveListResponse>(sitePath(siteId, '/files/archive/list'), {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  fileArchiveExtract: (siteId: string, body: FsArchiveExtractRequest) =>
    req<FsArchiveExtractResponse>(sitePath(siteId, '/files/archive/extract'), {
      method: 'POST',
      body: JSON.stringify(body),
    }),

  listFileTransfers: (
    siteId: string,
    params?: { direction?: 'upload' | 'download'; status?: string }
  ) => {
    const q = new URLSearchParams();
    if (params?.direction) q.set('direction', params.direction);
    if (params?.status) q.set('status', params.status);
    const suffix = q.toString() ? `/files/transfers?${q.toString()}` : '/files/transfers';
    return req<FileTransferListResponse>(sitePath(siteId, suffix));
  },
  getFileTransfer: (siteId: string, taskId: string) =>
    req<{ transfer: FileTransferTask }>(
      sitePath(siteId, `/files/transfers/${encodeURIComponent(taskId)}`)
    ),
  startFileUploadTransfer: (
    siteId: string,
    remotePath: string,
    file: File,
    options: {
      createParents?: boolean;
      overwrite?: boolean;
      chunkSize?: number;
      chunkMaxRetries?: number;
      checksumAlgorithm?: ChecksumAlgorithm;
      verifyChecksum?: boolean;
    }
  ) => {
    const fd = new FormData();
    fd.append('path', remotePath);
    fd.append('create_parents', options.createParents === false ? '0' : '1');
    fd.append('overwrite', options.overwrite === false ? '0' : '1');
    if (options.chunkSize !== undefined) {
      fd.append('chunk_size', String(options.chunkSize));
    }
    if (options.chunkMaxRetries !== undefined) {
      fd.append('chunk_max_retries', String(options.chunkMaxRetries));
    }
    if (options.checksumAlgorithm !== undefined) {
      fd.append('checksum_algorithm', options.checksumAlgorithm);
    }
    if (options.verifyChecksum !== undefined) {
      fd.append('verify_checksum', options.verifyChecksum ? '1' : '0');
    }
    fd.append('file', file);
    return req<{ transfer: FileTransferTask }>(sitePath(siteId, '/files/transfers/upload'), {
      method: 'POST',
      body: fd,
    });
  },
  startFileDownloadTransfer: (
    siteId: string,
    body: {
      path: string;
      destination: Exclude<TransferDestination, 'remote'>;
      save_as?: string;
      chunk_size?: number;
      chunk_max_retries?: number;
      checksum_algorithm?: ChecksumAlgorithm;
      verify_checksum?: boolean;
    }
  ) =>
    req<{ transfer: FileTransferTask }>(sitePath(siteId, '/files/transfers/download'), {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  cancelFileTransfer: (siteId: string, taskId: string) =>
    req<{ transfer: FileTransferTask }>(
      sitePath(siteId, `/files/transfers/${encodeURIComponent(taskId)}/cancel`),
      { method: 'POST' }
    ),
  retryFileTransfer: (
    siteId: string,
    taskId: string,
    body?: {
      chunk_size?: number;
      chunk_max_retries?: number;
      checksum_algorithm?: ChecksumAlgorithm;
      verify_checksum?: boolean;
      restart?: boolean;
    }
  ) =>
    req<{ transfer: FileTransferTask }>(
      sitePath(siteId, `/files/transfers/${encodeURIComponent(taskId)}/retry`),
      {
        method: 'POST',
        body: JSON.stringify(body || {}),
      }
    ),
  deleteFileTransfer: (siteId: string, taskId: string) =>
    req<{ ok: boolean; deleted_transfer_id: string }>(
      sitePath(siteId, `/files/transfers/${encodeURIComponent(taskId)}`),
      { method: 'DELETE' }
    ),
  clearFinishedFileTransfers: (siteId: string) =>
    req<{ ok: boolean; removed_count: number }>(sitePath(siteId, '/files/transfers/clear'), {
      method: 'POST',
    }),
  exportFileTransferArtifact: async (
    siteId: string,
    taskId: string,
    filename: string,
    options?: { autoTrigger?: boolean }
  ): Promise<{ status: 'saved' | 'canceled'; path?: string }> => {
    let skipDesktopBridge = false;
    if (isDesktopRuntime()) {
      try {
        const res = await req<{ saved: boolean; canceled: boolean; path?: string }>(
          sitePath(siteId, `/files/transfers/${encodeURIComponent(taskId)}/save-desktop`),
          { method: 'POST' }
        );
        if (res.canceled || !res.saved) {
          return { status: 'canceled' };
        }
        return { status: 'saved', path: res.path };
      } catch (err) {
        if (!(err instanceof ApiError && err.code === 'desktop_unavailable')) {
          throw err;
        }
        skipDesktopBridge = true;
      }
    }
    const { blob, headers } = await reqBlobResponse(
      sitePath(siteId, `/files/transfers/${encodeURIComponent(taskId)}/artifact`)
    );
    return saveBlobWithPicker(
      getRemoteBaseName(filename),
      blob,
      headers.get('content-type') || undefined,
      {
        preferAnchorFallback: Boolean(options?.autoTrigger),
        skipDesktopBridge,
      }
    );
  },

  cmdExec: (siteId: string, body: CmdExecRequest, signal?: AbortSignal) =>
    req<CmdExecResponse>(sitePath(siteId, '/cmd/exec'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  listCmdExecHistory: (siteId: string, limit?: number) =>
    req<{ entries: CmdExecHistoryEntry[] }>(
      sitePath(siteId, `/cmd/history${limit ? `?limit=${limit}` : ''}`)
    ),
  terminalPtyWebSocketURL: (siteId: string, params: PTYOpenParams = {}): string => {
    const q = new URLSearchParams();
    if (params.cols && params.cols > 0) q.set('cols', String(params.cols));
    if (params.rows && params.rows > 0) q.set('rows', String(params.rows));
    if (params.shell && params.shell !== 'auto') q.set('shell', params.shell);
    if (params.cwd?.trim()) q.set('cwd', params.cwd.trim());
    if (params.term?.trim()) q.set('term', params.term.trim());
    if (params.allow_pipe_fallback !== undefined) {
      q.set('allow_pipe_fallback', params.allow_pipe_fallback ? '1' : '0');
    }
    const token = getSessionToken();
    if (token) q.set('token', token);
    const qs = q.toString();
    const httpUrl = apiURL(sitePath(siteId, `/terminal/pty${qs ? `?${qs}` : ''}`));
    if (httpUrl.startsWith('https://')) return `wss://${httpUrl.slice('https://'.length)}`;
    if (httpUrl.startsWith('http://')) return `ws://${httpUrl.slice('http://'.length)}`;
    if (typeof window !== 'undefined' && window.location.host) {
      const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
      return `${proto}//${window.location.host}${httpUrl}`;
    }
    return httpUrl;
  },
  resizeTerminalPty: (siteId: string, ptyId: string, body: PTYResizeRequest) =>
    req<{ ok?: boolean }>(sitePath(siteId, `/terminal/pty/${encodeURIComponent(ptyId)}/resize`), {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  closeTerminalPty: (siteId: string, ptyId: string) =>
    req<{ ok?: boolean; closed?: boolean }>(
      sitePath(siteId, `/terminal/pty/${encodeURIComponent(ptyId)}`),
      { method: 'DELETE' }
    ),
  getSitePrivilege: (siteId: string) => req<PrivilegeView>(sitePath(siteId, '/privilege')),
  elevateSitePrivilege: (siteId: string, body: PrivilegeElevateRequest) =>
    req<PrivilegeElevateResponse>(sitePath(siteId, '/privilege/elevate'), {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  unelevateSitePrivilege: (siteId: string) =>
    req<PrivilegeView>(sitePath(siteId, '/privilege/unelevate'), {
      method: 'POST',
    }),
  updateSitePrivilegePreferences: (siteId: string, body: PrivilegePreferencesUpdate) =>
    req<PrivilegePreferences>(sitePath(siteId, '/privilege/preferences'), {
      method: 'PUT',
      body: JSON.stringify(body),
    }),
  getSitePreferences: (siteId: string) =>
    req<{ preferences: SiteWorkspacePreferences }>(sitePath(siteId, '/preferences')),
  updateSitePreferences: (siteId: string, body: SiteWorkspacePreferences) =>
    req<{ preferences: SiteWorkspacePreferences }>(sitePath(siteId, '/preferences'), {
      method: 'PUT',
      body: JSON.stringify(body),
    }),

  getPortScanCatalog: () => req<PortScanCatalogResponse>('/api/portscan/catalog'),
  listPortScanPresets: () => req<{ presets: RiskPortPreset[] }>('/api/portscan/presets'),
  createPortScanPreset: (body: PortScanPresetInput) =>
    req<{ preset: RiskPortPreset }>('/api/portscan/presets', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  updatePortScanPreset: (id: string, body: PortScanPresetInput) =>
    req<{ preset: RiskPortPreset }>(`/api/portscan/presets/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify(body),
    }),
  deletePortScanPreset: (id: string) =>
    req<{ deleted: boolean }>(`/api/portscan/presets/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),
  resetPortScanPresets: () =>
    req<{ presets: RiskPortPreset[] }>('/api/portscan/presets/reset', {
      method: 'POST',
    }),
  getSiteCacheSummary: (siteId: string) =>
    req<{ summary: SiteCacheSummary }>(sitePath(siteId, '/cache/summary')),
  listCachedFileDirs: (siteId: string, limit?: number) =>
    req<{ dirs: CachedFSDirEntry[] }>(
      sitePath(siteId, `/files/cache/dirs${limit ? `?limit=${limit}` : ''}`)
    ),
  listCachedFiles: (siteId: string, limit?: number) =>
    req<{ files: CachedFSFileEntry[] }>(
      sitePath(siteId, `/files/cache/files${limit ? `?limit=${limit}` : ''}`)
    ),
  getCachedFileReads: (siteId: string, remotePath: string) =>
    req<{ entries: CachedFSFileEntry[] }>(
      sitePath(siteId, `/files/cache/files?path=${encodeURIComponent(remotePath)}`)
    ),
  clearSiteFilesCache: (siteId: string) =>
    req<{ ok: boolean }>(sitePath(siteId, '/files/cache'), { method: 'DELETE' }),

  scanSitePorts: (siteId: string, body: PortScanRequest, signal?: AbortSignal) =>
    req<PortScanResponse>(sitePath(siteId, '/portscan'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  listSitePortScanHistory: (
    siteId: string,
    options?:
      | number
      | {
          limit?: number;
          includeResponse?: 'all' | 'latest' | 'none';
        },
    signal?: AbortSignal
  ) => {
    const params = new URLSearchParams();
    if (typeof options === 'number') {
      if (options > 0) params.set('limit', String(options));
    } else if (options) {
      if (options.limit && options.limit > 0) params.set('limit', String(options.limit));
      if (options.includeResponse) params.set('include_response', options.includeResponse);
    }
    const qs = params.toString();
    return req<{ entries: PortScanHistoryEntry[] }>(
      sitePath(siteId, `/portscan/history${qs ? `?${qs}` : ''}`),
      signal ? { signal } : undefined
    );
  },
  listSitePortScanHistoryFiltered: (
    siteId: string,
    filter?: PortScanHistoryFilter,
    signal?: AbortSignal
  ) => {
    const qs = buildPortScanHistoryQuery(filter);
    return req<{ entries: PortScanHistoryEntry[] }>(
      sitePath(siteId, `/portscan/history${qs ? `?${qs}` : ''}`),
      { signal }
    );
  },
  getSitePortScanHistoryEntry: (siteId: string, entryId: string, signal?: AbortSignal) =>
    req<{ entry: PortScanHistoryEntry }>(
      sitePath(siteId, `/portscan/history/${encodeURIComponent(entryId)}`),
      { signal }
    ),
  startSitePortScanCIDR: (siteId: string, body: PortScanCIDRRequest, signal?: AbortSignal) =>
    req<{ task: PortScanCIDRTask }>(sitePath(siteId, '/portscan/cidr'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  listSitePortScanCIDRTasks: (siteId: string, limit?: number, signal?: AbortSignal) =>
    req<{ tasks: PortScanCIDRTask[] }>(
      sitePath(siteId, `/portscan/cidr${limit ? `?limit=${limit}` : ''}`),
      { signal }
    ),
  getSitePortScanCIDRTask: (siteId: string, taskId: string, signal?: AbortSignal) =>
    req<{ task: PortScanCIDRTask }>(
      sitePath(siteId, `/portscan/cidr/${encodeURIComponent(taskId)}`),
      { signal }
    ),
  cancelSitePortScanCIDRTask: (siteId: string, taskId: string) =>
    req<{ task: PortScanCIDRTask }>(
      sitePath(siteId, `/portscan/cidr/${encodeURIComponent(taskId)}/cancel`),
      { method: 'POST' }
    ),
  exportSitePortScanHistory: async (
    siteId: string,
    filter: PortScanHistoryFilter,
    format: PortScanExportFormat
  ): Promise<PortScanHistoryExportResult> => {
    const params = new URLSearchParams(buildPortScanHistoryQuery(filter));
    params.set('format', format);
    const { blob, headers } = await reqBlobResponse(
      sitePath(siteId, `/portscan/history/export?${params.toString()}`)
    );
    const filename = parseContentDispositionFilename(
      headers.get('content-disposition'),
      `portscan-history-${siteId}.${format}`
    );
    const parsedCount = Number(headers.get('x-export-count') || '0');
    const count = Number.isFinite(parsedCount) ? parsedCount : 0;
    const saved = await saveBlobWithPicker(
      filename,
      blob,
      headers.get('content-type') || undefined
    );
    return {
      filename,
      count,
      format,
      status: saved.status,
      ...(saved.status === 'saved' && saved.path ? { path: saved.path } : {}),
    };
  },
  exportSitePortScanHistoryEntry: async (
    siteId: string,
    entryId: string,
    format: PortScanExportFormat
  ): Promise<PortScanHistoryExportResult> => {
    const params = new URLSearchParams({ format });
    const { blob, headers } = await reqBlobResponse(
      sitePath(
        siteId,
        `/portscan/history/${encodeURIComponent(entryId)}/export?${params.toString()}`
      )
    );
    const filename = parseContentDispositionFilename(
      headers.get('content-disposition'),
      `portscan-report-${entryId}.${format}`
    );
    const parsedCount = Number(headers.get('x-export-count') || '0');
    const count = Number.isFinite(parsedCount) ? parsedCount : 0;
    const saved = await saveBlobWithPicker(
      filename,
      blob,
      headers.get('content-type') || undefined
    );
    return {
      filename,
      count,
      format,
      status: saved.status,
      ...(saved.status === 'saved' && saved.path ? { path: saved.path } : {}),
    };
  },

  reconDNSBulk: (siteId: string, body: ReconDNSBulkRequest, signal?: AbortSignal) =>
    req<DNSBulkResult>(sitePath(siteId, '/recon/dns-bulk'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  reconDNSQuery: (siteId: string, body: ReconDNSQueryRequest, signal?: AbortSignal) =>
    req<DNSQueryResult>(sitePath(siteId, '/recon/dns-query'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  reconUDPProbe: (siteId: string, body: ReconUDPProbeRequest, signal?: AbortSignal) =>
    req<UDPProbeResult>(sitePath(siteId, '/recon/udp-probe'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  reconTCPProbe: (siteId: string, body: ReconTCPProbeRequest, signal?: AbortSignal) =>
    req<TCPProbeResult>(sitePath(siteId, '/recon/tcp-probe'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  reconICMPProbe: (siteId: string, body: ReconICMPProbeRequest, signal?: AbortSignal) =>
    req<ICMPProbeResult>(sitePath(siteId, '/recon/icmp-probe'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  reconSMBProbe: (siteId: string, body: ReconHostPortRequest, signal?: AbortSignal) =>
    req<SMBProbeResult>(sitePath(siteId, '/recon/smb-probe'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  reconNetBIOSProbe: (siteId: string, body: ReconHostPortRequest, signal?: AbortSignal) =>
    req<NetBIOSProbeResult>(sitePath(siteId, '/recon/netbios-probe'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  reconOXIDProbe: (siteId: string, body: ReconHostPortRequest, signal?: AbortSignal) =>
    req<OXIDProbeResult>(sitePath(siteId, '/recon/oxid-probe'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  reconMS17Probe: (siteId: string, body: ReconHostPortRequest, signal?: AbortSignal) =>
    req<MS17ProbeResult>(sitePath(siteId, '/recon/ms17-probe'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),

  collectSiteProcNet: (
    siteId: string,
    body: ProcNetRequest = { mode: 'all' },
    signal?: AbortSignal
  ) =>
    req<ProcNetResponse>(sitePath(siteId, '/procnet'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  listSiteProcNetHistory: (
    siteId: string,
    options?:
      | number
      | {
          limit?: number;
          entryId?: string;
          includeResponse?: 'all' | 'latest_pair' | 'latest' | 'none';
        },
    signal?: AbortSignal
  ) => {
    const params = new URLSearchParams();
    if (typeof options === 'number') {
      if (options > 0) params.set('limit', String(options));
    } else if (options) {
      if (options.limit && options.limit > 0) params.set('limit', String(options.limit));
      if (options.entryId) params.set('entry_id', options.entryId);
      if (options.includeResponse) params.set('include_response', options.includeResponse);
    }
    const qs = params.toString();
    return req<{ entries: ProcNetHistoryEntry[] }>(
      sitePath(siteId, `/procnet/history${qs ? `?${qs}` : ''}`),
      signal ? { signal } : undefined
    );
  },
  deleteSiteProcNetHistory: (siteId: string, entryId: string) =>
    req<{ ok: boolean }>(sitePath(siteId, `/procnet/history/${encodeURIComponent(entryId)}`), {
      method: 'DELETE',
    }),

  inspectJavaContainer: (siteId: string, contextPath?: string, signal?: AbortSignal) =>
    req<JavaContainerSnapshotResponse>(sitePath(siteId, '/java-container'), {
      method: 'POST',
      body: JSON.stringify(contextPath ? { context_path: contextPath } : {}),
      signal,
    }),
  removeJavaComponent: (siteId: string, body: RemoveJavaComponentInput) =>
    req<JavaContainerSnapshotResponse>(sitePath(siteId, '/java-container/remove'), {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  listJavaContainerHistory: (
    siteId: string,
    options?:
      | number
      | {
          limit?: number;
          entryId?: string;
          includeResponse?: 'all' | 'latest' | 'none';
        },
    signal?: AbortSignal
  ) => {
    const params = new URLSearchParams();
    if (typeof options === 'number') {
      if (options > 0) params.set('limit', String(options));
    } else if (options) {
      if (options.limit && options.limit > 0) params.set('limit', String(options.limit));
      if (options.entryId) params.set('entry_id', options.entryId);
      if (options.includeResponse) params.set('include_response', options.includeResponse);
    }
    const qs = params.toString();
    return req<{ entries: JavaContainerHistoryEntry[] }>(
      sitePath(siteId, `/java-container/history${qs ? `?${qs}` : ''}`),
      signal ? { signal } : undefined
    );
  },
  inspectDotNetContainer: (
    siteId: string,
    body: InspectDotNetContainerInput = {},
    signal?: AbortSignal
  ) =>
    req<DotNetContainerSnapshotResponse>(sitePath(siteId, '/dotnet-container'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  removeDotNetComponent: (siteId: string, body: RemoveDotNetComponentInput) =>
    req<DotNetContainerSnapshotResponse>(sitePath(siteId, '/dotnet-container/remove'), {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  listDotNetContainerHistory: (
    siteId: string,
    options?:
      | number
      | {
          limit?: number;
          entryId?: string;
          includeResponse?: 'all' | 'latest' | 'none';
        },
    signal?: AbortSignal
  ) => {
    const params = new URLSearchParams();
    if (typeof options === 'number') {
      if (options > 0) params.set('limit', String(options));
    } else if (options) {
      if (options.limit && options.limit > 0) params.set('limit', String(options.limit));
      if (options.entryId) params.set('entry_id', options.entryId);
      if (options.includeResponse) params.set('include_response', options.includeResponse);
    }
    const qs = params.toString();
    return req<{ entries: DotNetContainerHistoryEntry[] }>(
      sitePath(siteId, `/dotnet-container/history${qs ? `?${qs}` : ''}`),
      signal ? { signal } : undefined
    );
  },

  probeJavaExec: (siteId: string, stagingPath?: string, signal?: AbortSignal) =>
    req<JavaExecEnvelope<JavaExecProbeData>>(sitePath(siteId, '/java-exec/probe'), {
      method: 'POST',
      body: JSON.stringify(stagingPath ? { staging_path: stagingPath } : {}),
      signal,
    }),
  runJavaBytecode: (siteId: string, body: JavaBytecodeRunRequest, signal?: AbortSignal) =>
    req<JavaExecEnvelope<JavaBytecodeRunData>>(sitePath(siteId, '/java-exec/bytecode'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  compileJavaSnippet: (siteId: string, body: JavaSnippetCompileRequest, signal?: AbortSignal) =>
    req<JavaExecEnvelope<JavaSnippetCompileData>>(sitePath(siteId, '/java-exec/snippet/compile'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  runJavaSnippet: (siteId: string, body: JavaSnippetRunRequest, signal?: AbortSignal) =>
    req<JavaExecEnvelope<JavaSnippetRunData>>(sitePath(siteId, '/java-exec/snippet/run'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  listJavaScriptedPlugins: (query?: string, signal?: AbortSignal) =>
    listJavaScriptedPluginsImpl(query, signal),
  createJavaScriptedPlugin: async (body: JavaScriptedPluginInput) => {
    const res = await req<{ plugin: JavaScriptedPluginRecord }>('/api/java-script-plugins', {
      method: 'POST',
      body: JSON.stringify(body),
    });
    return { plugin: await normalizeJavaScriptedPluginRecord(res.plugin) };
  },
  updateJavaScriptedPlugin: async (pluginId: string, body: JavaScriptedPluginInput) => {
    const res = await req<{ plugin: JavaScriptedPluginRecord }>(
      `/api/java-script-plugins/${encodeURIComponent(pluginId)}`,
      {
        method: 'PUT',
        body: JSON.stringify(body),
      }
    );
    return { plugin: await normalizeJavaScriptedPluginRecord(res.plugin) };
  },
  importJavaScriptedPlugins: async (plugins: JavaScriptedPluginInput[], overwrite = false) => {
    const res = await req<JavaScriptedPluginImportResponse>('/api/java-script-plugins/import', {
      method: 'POST',
      body: JSON.stringify({ plugins, overwrite }),
    });
    return {
      ...res,
      plugins: await normalizeJavaScriptedPluginRecords(res.plugins),
    };
  },
  deleteJavaScriptedPlugin: (pluginId: string) =>
    req<{ status: string }>(`/api/java-script-plugins/${encodeURIComponent(pluginId)}`, {
      method: 'DELETE',
    }),
  runJavaScriptedPlugin: (
    siteId: string,
    pluginId: string,
    body: JavaScriptedPluginRunRequest = {},
    signal?: AbortSignal
  ) =>
    req<JavaExecEnvelope<JavaSnippetRunData>>(
      sitePath(siteId, `/java-exec/script-plugins/${encodeURIComponent(pluginId)}/run`),
      {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }
    ),
  syncLegacyJavaScriptedPlugins: (signal?: AbortSignal) =>
    syncLegacyJavaScriptedPluginsImpl(signal),
  syncAndListJavaScriptedPlugins: async (
    query?: string,
    signal?: AbortSignal
  ): Promise<JavaScriptedPluginRecord[]> => {
    const imported = await syncLegacyJavaScriptedPluginsImpl(signal);
    if (imported && (!query || !query.trim())) {
      return imported.plugins ?? [];
    }
    const res = await listJavaScriptedPluginsImpl(query, signal);
    return res.plugins ?? [];
  },
  javaExecJNARuntime: (siteId: string, body: JavaJNARuntimeRequest, signal?: AbortSignal) =>
    req<JavaExecEnvelope<Record<string, unknown>>>(sitePath(siteId, '/java-exec/jna/runtime'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  javaExecJNANative: (siteId: string, body: JavaJNANativeRequest, signal?: AbortSignal) =>
    req<JavaExecEnvelope<Record<string, unknown>>>(sitePath(siteId, '/java-exec/jna/native'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  invokeJavaNative: (siteId: string, body: JavaJNANativeRequest, signal?: AbortSignal) =>
    req<JavaExecEnvelope<Record<string, unknown>>>(sitePath(siteId, '/java-exec/jna/native'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  javaExecJARLoad: (siteId: string, body: JavaJARLoadRequest, signal?: AbortSignal) =>
    req<JavaExecEnvelope<Record<string, unknown>>>(sitePath(siteId, '/java-exec/jar/load'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  javaExecJARInspect: (siteId: string, body: JavaJARInspectRequest, signal?: AbortSignal) =>
    req<JavaExecEnvelope<Record<string, unknown>>>(sitePath(siteId, '/java-exec/jar/inspect'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  inspectJavaJAR: (siteId: string, body: JavaJARInspectRequest, signal?: AbortSignal) =>
    req<JavaExecEnvelope<Record<string, unknown>>>(sitePath(siteId, '/java-exec/jar/inspect'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  javaExecJARInvoke: (siteId: string, body: JavaJARInvokeRequest, signal?: AbortSignal) =>
    req<JavaExecEnvelope<Record<string, unknown>>>(sitePath(siteId, '/java-exec/jar/invoke'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  javaExecJARUnload: (siteId: string, body: JavaJARUnloadRequest, signal?: AbortSignal) =>
    req<JavaExecEnvelope<Record<string, unknown>>>(sitePath(siteId, '/java-exec/jar/unload'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  javaExecNativeProbe: (siteId: string, body: JavaNativeProbeRequest, signal?: AbortSignal) =>
    req<JavaExecEnvelope<Record<string, unknown>>>(sitePath(siteId, '/java-exec/native/probe'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  javaExecNativeShellcode: (
    siteId: string,
    body: JavaNativeShellcodeRequest,
    signal?: AbortSignal
  ) =>
    req<JavaExecEnvelope<Record<string, unknown>>>(
      sitePath(siteId, '/java-exec/native/shellcode'),
      {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }
    ),
  javaExecNativePE: (siteId: string, body: JavaNativePERequest, signal?: AbortSignal) =>
    req<JavaExecEnvelope<Record<string, unknown>>>(sitePath(siteId, '/java-exec/native/pe'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  javaExecNativeBOF: (siteId: string, body: JavaNativeBOFRequest, signal?: AbortSignal) =>
    req<JavaExecEnvelope<JavaNativeBOFData>>(sitePath(siteId, '/java-exec/native/bof'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  javaExecFFMProbe: (siteId: string, signal?: AbortSignal) =>
    req<JavaExecEnvelope<JavaFFMProbeData>>(sitePath(siteId, '/java-exec/jna/runtime'), {
      method: 'POST',
      body: JSON.stringify({
        action: 'bridge_invoke',
        tool_id: 'ffm',
        tool_action: 'probe',
      }),
      signal,
    }),
  javaExecFFMCall: (siteId: string, body: JavaFFMCallRequest, signal?: AbortSignal) =>
    req<JavaExecEnvelope<Record<string, unknown>>>(sitePath(siteId, '/java-exec/jna/runtime'), {
      method: 'POST',
      body: JSON.stringify({
        action: 'bridge_invoke',
        tool_id: 'ffm',
        tool_action: 'call',
        call_args: body,
      }),
      signal,
    }),
  javaExecFFMDlopenMemfd: (siteId: string, body: JavaFFMDlopenMemfdRequest, signal?: AbortSignal) =>
    req<JavaExecEnvelope<Record<string, unknown>>>(sitePath(siteId, '/java-exec/jna/runtime'), {
      method: 'POST',
      body: JSON.stringify({
        action: 'bridge_invoke',
        tool_id: 'ffm',
        tool_action: 'dlopen_memfd',
        call_args: body,
      }),
      signal,
    }),
  javaExecFFMListHandles: (siteId: string, signal?: AbortSignal) =>
    req<JavaExecEnvelope<Record<string, unknown>>>(sitePath(siteId, '/java-exec/jna/runtime'), {
      method: 'POST',
      body: JSON.stringify({
        action: 'bridge_invoke',
        tool_id: 'ffm',
        tool_action: 'list_handles',
      }),
      signal,
    }),
  inspectJavaExecInstrumentStatus: (
    siteId: string,
    body?: JavaInstrumentStatusRequest,
    signal?: AbortSignal
  ) =>
    req<JavaExecEnvelope<JavaInstrumentStatusData>>(
      sitePath(siteId, '/java-exec/instrument/status'),
      {
        method: 'POST',
        body: JSON.stringify(body ?? {}),
        signal,
      }
    ),
  manageJavaExecInstrument: (
    siteId: string,
    body: JavaInstrumentActionRequest,
    signal?: AbortSignal
  ) =>
    req<JavaExecEnvelope<JavaInstrumentActionData>>(sitePath(siteId, '/java-exec/instrument'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  harvestJavaExecSecrets: (siteId: string, body?: JavaSecretsScanRequest, signal?: AbortSignal) =>
    req<JavaExecEnvelope<JavaSecretsScanData>>(sitePath(siteId, '/java-exec/secrets'), {
      method: 'POST',
      body: JSON.stringify(body ?? {}),
      signal,
    }),
  inspectJavaExecRedis: (siteId: string, body: JavaRedisExecRequest, signal?: AbortSignal) =>
    req<JavaExecEnvelope<JavaRedisExecData>>(sitePath(siteId, '/java-exec/redis/read'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  execJavaExecRedis: (siteId: string, body: JavaRedisExecRequest, signal?: AbortSignal) =>
    req<JavaExecEnvelope<JavaRedisExecData>>(sitePath(siteId, '/java-exec/redis/exec'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  listJavaExecHistory: (
    siteId: string,
    options?: {
      limit?: number;
      panel?: string;
      includeResponse?: 'all' | 'latest' | 'none';
    },
    signal?: AbortSignal
  ) => {
    const params = new URLSearchParams();
    if (options?.limit && options.limit > 0) params.set('limit', String(options.limit));
    if (options?.panel && options.panel !== 'all') params.set('panel', options.panel);
    if (options?.includeResponse) params.set('include_response', options.includeResponse);
    const qs = params.toString();
    return req<{ entries: JavaExecHistoryEntry[] }>(
      sitePath(siteId, `/java-exec/history${qs ? `?${qs}` : ''}`),
      signal ? { signal } : undefined
    );
  },
  downloadJavaExecArtifact: async (
    siteId: string,
    artifactId: string,
    fallbackFilename: string,
    className?: string
  ): Promise<SaveFileResult> => {
    const qs = className ? `?class=${encodeURIComponent(className)}` : '';
    const { blob, headers } = await reqBlobResponse(
      sitePath(siteId, `/java-exec/artifacts/${encodeURIComponent(artifactId)}${qs}`)
    );
    const disposition = headers.get('content-disposition') || '';
    const match = disposition.match(/filename="?([^";]+)"?/i);
    const filename = match?.[1] || fallbackFilename;
    return saveBlobWithPicker(filename, blob, headers.get('content-type') || undefined);
  },

  getDotNetExecStatus: (siteId: string, signal?: AbortSignal) =>
    req<DotNetExecStatusData>(sitePath(siteId, '/dotnet-exec/status'), { signal }),
  inspectDotNetAssembly: (
    siteId: string,
    body: DotNetAssemblyInspectRequest,
    signal?: AbortSignal
  ) =>
    req<DotNetExecEnvelope<DotNetAssemblyData>>(sitePath(siteId, '/dotnet-exec/assembly/inspect'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  invokeDotNetAssembly: (siteId: string, body: DotNetAssemblyInvokeRequest, signal?: AbortSignal) =>
    req<DotNetExecEnvelope<DotNetAssemblyData>>(sitePath(siteId, '/dotnet-exec/assembly/invoke'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  compileDotNetSnippet: (siteId: string, body: DotNetSnippetCompileRequest, signal?: AbortSignal) =>
    req<DotNetExecEnvelope<DotNetSnippetCompileData>>(
      sitePath(siteId, '/dotnet-exec/snippet/compile'),
      {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }
    ),
  runDotNetSnippet: (siteId: string, body: DotNetSnippetRunRequest, signal?: AbortSignal) =>
    req<DotNetExecEnvelope<DotNetSnippetRunData>>(sitePath(siteId, '/dotnet-exec/snippet/run'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  getDotNetCompilerStatus: (siteId: string, signal?: AbortSignal) =>
    req<DotNetExecEnvelope<DotNetCompilerStatusData>>(
      sitePath(siteId, '/dotnet-exec/compiler/status'),
      {
        method: 'POST',
        body: JSON.stringify({ action: 'status' }),
        signal,
      }
    ),
  manageDotNetCompiler: (siteId: string, body: DotNetCompilerManageRequest, signal?: AbortSignal) =>
    req<DotNetExecEnvelope<DotNetCompilerStatusData>>(
      sitePath(siteId, '/dotnet-exec/compiler/install'),
      {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }
    ),
  inspectDotNetInterop: (siteId: string, body: DotNetInteropInspectRequest, signal?: AbortSignal) =>
    req<DotNetExecEnvelope<Record<string, unknown>>>(
      sitePath(siteId, '/dotnet-exec/interop/inspect'),
      {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }
    ),
  manageDotNetInteropRuntime: (
    siteId: string,
    body: DotNetInteropRuntimeRequest,
    signal?: AbortSignal
  ) =>
    req<DotNetExecEnvelope<Record<string, unknown>>>(
      sitePath(siteId, '/dotnet-exec/interop/runtime'),
      {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }
    ),
  invokeDotNetInteropNative: (
    siteId: string,
    body: DotNetInteropNativeRequest,
    signal?: AbortSignal
  ) =>
    req<DotNetExecEnvelope<Record<string, unknown>>>(
      sitePath(siteId, '/dotnet-exec/interop/native'),
      {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }
    ),
  loadDotNetBundle: (siteId: string, body: DotNetBundleLoadRequest, signal?: AbortSignal) =>
    req<DotNetExecEnvelope<Record<string, unknown>>>(sitePath(siteId, '/dotnet-exec/bundle/load'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  inspectDotNetBundle: (siteId: string, body: DotNetBundleInspectRequest, signal?: AbortSignal) =>
    req<DotNetExecEnvelope<Record<string, unknown>>>(
      sitePath(siteId, '/dotnet-exec/bundle/inspect'),
      {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }
    ),
  invokeDotNetBundle: (siteId: string, body: DotNetBundleInvokeRequest, signal?: AbortSignal) =>
    req<DotNetExecEnvelope<Record<string, unknown>>>(
      sitePath(siteId, '/dotnet-exec/bundle/invoke'),
      {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }
    ),
  unloadDotNetBundle: (siteId: string, body: DotNetBundleUnloadRequest, signal?: AbortSignal) =>
    req<DotNetExecEnvelope<Record<string, unknown>>>(
      sitePath(siteId, '/dotnet-exec/bundle/unload'),
      {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }
    ),
  listDotNetExecHistory: (
    siteId: string,
    options?: {
      limit?: number;
      panel?: string;
      status?: string;
      entryId?: string;
      entry_id?: string;
      includeResponse?: 'all' | 'latest' | 'none';
    },
    signal?: AbortSignal
  ) => {
    const params = new URLSearchParams();
    if (options?.limit && options.limit > 0) params.set('limit', String(options.limit));
    if (options?.panel && options.panel !== 'all') params.set('panel', options.panel);
    if (options?.status && options.status !== 'all') params.set('status', options.status);
    const entryId = options?.entryId ?? options?.entry_id;
    if (entryId) params.set('entry_id', entryId);
    if (options?.includeResponse) params.set('include_response', options.includeResponse);
    const qs = params.toString();
    return req<{ entries: DotNetExecHistoryEntry[] }>(
      sitePath(siteId, `/dotnet-exec/history${qs ? `?${qs}` : ''}`),
      signal ? { signal } : undefined
    );
  },
  downloadDotNetExecArtifact: async (
    siteId: string,
    artifactId: string,
    fallbackFilename: string
  ): Promise<SaveFileResult> => {
    const { blob, headers } = await reqBlobResponse(
      sitePath(siteId, `/dotnet-exec/artifacts/${encodeURIComponent(artifactId)}`)
    );
    const disposition = headers.get('content-disposition') || '';
    const match = disposition.match(/filename="?([^";]+)"?/i);
    const filename = match?.[1] || fallbackFilename;
    return saveBlobWithPicker(filename, blob, headers.get('content-type') || undefined);
  },
  probeDotNetNative: (siteId: string, body?: DotNetNativeProbeRequest, signal?: AbortSignal) =>
    req<DotNetExecEnvelope<Record<string, unknown>>>(sitePath(siteId, '/dotnet-native/probe'), {
      method: 'POST',
      body: JSON.stringify(body ?? {}),
      signal,
    }),
  executeDotNetNativeShellcode: (
    siteId: string,
    body: DotNetNativeShellcodeRequest,
    signal?: AbortSignal
  ) =>
    req<DotNetExecEnvelope<Record<string, unknown>>>(sitePath(siteId, '/dotnet-native/shellcode'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  executeDotNetNativePE: (siteId: string, body: DotNetNativePERequest, signal?: AbortSignal) =>
    req<DotNetExecEnvelope<Record<string, unknown>>>(sitePath(siteId, '/dotnet-native/pe'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),

  probeJavaInspector: (siteId: string, signal?: AbortSignal) =>
    req<JavaInspectorEnvelope<JavaInspectorProbeData>>(sitePath(siteId, '/java-inspector/probe'), {
      method: 'POST',
      body: JSON.stringify({}),
      signal,
    }),
  inspectJavaThreads: (siteId: string, body: Record<string, unknown>, signal?: AbortSignal) =>
    req<
      JavaInspectorEnvelope<
        JavaInspectorThreadsListData | JavaInspectorThreadStackData | JavaInspectorDeadlockData
      >
    >(sitePath(siteId, '/java-inspector/threads'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  interruptJavaThread: (
    siteId: string,
    body: { thread_id: number; reason?: string },
    signal?: AbortSignal
  ) =>
    req<JavaInspectorEnvelope<JavaInspectorThreadInterruptData>>(
      sitePath(siteId, '/java-inspector/threads/interrupt'),
      {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }
    ),
  inspectJavaObjects: (siteId: string, body: Record<string, unknown>, signal?: AbortSignal) =>
    req<
      JavaInspectorEnvelope<{
        roots?: JavaInspectorObjectRootItem[];
        hits?: JavaInspectorObjectSearchHit[];
        results?: JavaInspectorObjectSearchHit[];
        fields?: JavaInspectorObjectFieldItem[];
        class_name?: string;
        value?: string;
        preview?: string;
        path?: JavaInspectorObjectPathSegment[];
        inaccessible?: boolean;
        [key: string]: unknown;
      }>
    >(sitePath(siteId, '/java-inspector/objects'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  inspectJavaClasses: (siteId: string, body: Record<string, unknown>, signal?: AbortSignal) =>
    req<
      JavaInspectorEnvelope<
        | { items?: JavaInspectorClassItem[]; total?: number; [key: string]: unknown }
        | JavaInspectorClassInfoData
        | JavaInspectorClassBytecodeData
        | JavaInspectorClassDecompileData
        | JavaInspectorClassTamperCheckData
      >
    >(sitePath(siteId, '/java-inspector/classes'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  tamperCheckJavaClass: (
    siteId: string,
    body: { class_name: string; loader_id?: string; max_bytes?: number },
    signal?: AbortSignal
  ) =>
    req<JavaInspectorEnvelope<JavaInspectorClassTamperCheckData>>(
      sitePath(siteId, '/java-inspector/classes'),
      {
        method: 'POST',
        body: JSON.stringify({ action: 'tamper_check', ...body }),
        signal,
      }
    ),
  decompileJavaClass: (
    siteId: string,
    body: JavaInspectorClassDecompileRequest,
    signal?: AbortSignal
  ) =>
    req<JavaInspectorEnvelope<JavaInspectorClassDecompileData>>(
      sitePath(siteId, '/java-inspector/classes'),
      {
        method: 'POST',
        body: JSON.stringify({ action: 'decompile', ...body }),
        signal,
      }
    ),
  inspectJavaClassloaders: (
    siteId: string,
    body?: {
      focus_loader_id?: string;
      include_urls?: boolean;
      include_thread_refs?: boolean;
      include_context_refs?: boolean;
      max_depth?: number;
      max_nodes?: number;
      max_urls_per_loader?: number;
    },
    signal?: AbortSignal
  ) =>
    req<JavaInspectorEnvelope<JavaInspectorClassloadersTreeData>>(
      sitePath(siteId, '/java-inspector/classloaders'),
      {
        method: 'POST',
        body: JSON.stringify(body ?? {}),
        signal,
      }
    ),
  inspectJavaHeapInfo: (siteId: string, signal?: AbortSignal) =>
    req<JavaInspectorEnvelope<JavaInspectorHeapInfoData>>(
      sitePath(siteId, '/java-inspector/heap/info'),
      {
        method: 'POST',
        body: JSON.stringify({}),
        signal,
      }
    ),
  histogramJavaHeap: (
    siteId: string,
    body?: { top?: number; all_objects?: boolean; class_filter?: string },
    signal?: AbortSignal
  ) =>
    req<JavaInspectorEnvelope<JavaInspectorHeapHistogramData>>(
      sitePath(siteId, '/java-inspector/heap/histogram'),
      {
        method: 'POST',
        body: JSON.stringify(body ?? {}),
        signal,
      }
    ),
  dumpJavaHeap: (
    siteId: string,
    body?: { path?: string; live?: boolean; overwrite?: boolean; timeout_ms?: number },
    signal?: AbortSignal
  ) =>
    req<JavaInspectorEnvelope<JavaInspectorHeapDumpData>>(
      sitePath(siteId, '/java-inspector/heap/dump'),
      {
        method: 'POST',
        body: JSON.stringify(body ?? {}),
        signal,
      }
    ),
  listJavaInspectorHistory: (
    siteId: string,
    options?: {
      limit?: number;
      panel?: string;
      action?: string;
      entryId?: string;
      includeResponse?: 'all' | 'latest' | 'none';
    },
    signal?: AbortSignal
  ) => {
    const params = new URLSearchParams();
    if (options?.limit && options.limit > 0) params.set('limit', String(options.limit));
    if (options?.panel && options.panel !== 'all') params.set('panel', options.panel);
    if (options?.action) params.set('action', options.action);
    if (options?.entryId) params.set('entry_id', options.entryId);
    if (options?.includeResponse) params.set('include_response', options.includeResponse);
    const qs = params.toString();
    return req<{ entries: JavaInspectorHistoryEntry[] }>(
      sitePath(siteId, `/java-inspector/history${qs ? `?${qs}` : ''}`),
      signal ? { signal } : undefined
    );
  },

  sendSiteHttpRequest: (siteId: string, body: HttpRepeaterSendRequest, signal?: AbortSignal) =>
    req<HttpRepeaterSendResponse>(sitePath(siteId, '/http-repeater'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  previewSiteHttpRequest: (siteId: string, body: HttpRepeaterSendRequest, signal?: AbortSignal) =>
    req<HttpRepeaterPreviewResponse>(sitePath(siteId, '/http-repeater/preview'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  listSiteHttpRepeaterHistory: (
    siteId: string,
    options?:
      | number
      | {
          limit?: number;
          entryId?: string;
          includeResponse?: 'all' | 'latest' | 'none';
        },
    signal?: AbortSignal
  ) => {
    const params = new URLSearchParams();
    if (typeof options === 'number') {
      if (options > 0) params.set('limit', String(options));
    } else if (options) {
      if (options.limit && options.limit > 0) {
        params.set('limit', String(options.limit));
      } else if (!options.entryId) {
        params.set('limit', '50');
      }
      if (options.entryId) params.set('entry_id', options.entryId);
      if (options.includeResponse) params.set('include_response', options.includeResponse);
    } else {
      params.set('limit', '50');
    }
    const qs = params.toString();
    return req<{ entries: HttpRepeaterHistoryRecord[] }>(
      sitePath(siteId, `/http-repeater/history${qs ? `?${qs}` : ''}`),
      signal ? { signal } : undefined
    );
  },
  appendSiteHttpRepeaterHistory: (
    siteId: string,
    body: Omit<HttpRepeaterHistoryRecord, 'id' | 'site_id' | 'created_at'> & { id?: string }
  ) =>
    req<{ entry: HttpRepeaterHistoryRecord }>(sitePath(siteId, '/http-repeater/history'), {
      method: 'POST',
      body: JSON.stringify(body),
    }),

  startSiteHttpDownload: (siteId: string, args: HttpDownloadArgs) =>
    req<{ task: HttpDownloadTask }>(sitePath(siteId, '/http-downloads'), {
      method: 'POST',
      body: JSON.stringify(args),
    }),
  probeSiteHttpDownload: (siteId: string, args: HttpDownloadArgs, signal?: AbortSignal) =>
    req<HttpDownloadProbeResult>(sitePath(siteId, '/http-downloads/probe'), {
      method: 'POST',
      body: JSON.stringify(args),
      signal,
    }),
  listSiteHttpDownloads: (
    siteId: string,
    params: HttpDownloadListParams = {},
    signal?: AbortSignal
  ) => {
    const query = new URLSearchParams();
    if (params.status) query.set('status', params.status);
    if (params.limit !== undefined) query.set('limit', String(params.limit));
    if (params.offset !== undefined) query.set('offset', String(params.offset));
    const qs = query.toString();
    return req<HttpDownloadListResponse>(
      sitePath(siteId, `/http-downloads${qs ? `?${qs}` : ''}`),
      signal ? { signal } : undefined
    );
  },
  getSiteHttpDownload: (siteId: string, taskId: string, signal?: AbortSignal) =>
    req<{ task: HttpDownloadTask }>(
      sitePath(siteId, `/http-downloads/${encodeURIComponent(taskId)}`),
      signal ? { signal } : undefined
    ),
  cancelSiteHttpDownload: (siteId: string, taskId: string) =>
    req<{ task: HttpDownloadTask }>(
      sitePath(siteId, `/http-downloads/${encodeURIComponent(taskId)}/cancel`),
      { method: 'POST' }
    ),
  retrySiteHttpDownload: (siteId: string, taskId: string, body: HttpDownloadRetryRequest = {}) =>
    req<{ task: HttpDownloadTask }>(
      sitePath(siteId, `/http-downloads/${encodeURIComponent(taskId)}/retry`),
      { method: 'POST', body: JSON.stringify(body) }
    ),
  deleteSiteHttpDownload: (siteId: string, taskId: string) =>
    req<{ deleted: boolean }>(sitePath(siteId, `/http-downloads/${encodeURIComponent(taskId)}`), {
      method: 'DELETE',
    }),
  clearSiteHttpDownloads: (siteId: string) =>
    req<{ cleared: number }>(sitePath(siteId, '/http-downloads/clear'), { method: 'POST' }),

  listSitePlugins: (siteId: string, signal?: AbortSignal) =>
    req<SitePluginsResponse>(sitePath(siteId, '/plugins'), signal ? { signal } : undefined),
  getSitePluginsCache: (
    siteId: string,
    options?:
      | number
      | {
          limit?: number;
          entryId?: string;
          includeResponse?: 'all' | 'latest' | 'none';
        },
    signal?: AbortSignal
  ) => {
    const params = new URLSearchParams();
    if (typeof options === 'number') {
      if (options > 0) params.set('limit', String(options));
    } else if (options) {
      if (options.limit && options.limit > 0) params.set('limit', String(options.limit));
      if (options.entryId) params.set('entry_id', options.entryId);
      if (options.includeResponse) params.set('include_response', options.includeResponse);
    }
    const qs = params.toString();
    return req<SitePluginsCacheResponse>(
      sitePath(siteId, `/plugins/cache${qs ? `?${qs}` : ''}`),
      signal ? { signal } : undefined
    );
  },
  loadSitePlugin: (
    siteId: string,
    body: {
      builtin_id?: string;
      plugin_id?: string;
      plugin_ver?: string;
      entry?: string;
      payload_base64?: string;
    }
  ) =>
    req<PluginLoadResponse>(sitePath(siteId, '/plugins/load'), {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  unloadSitePlugin: (siteId: string, pluginId: string) =>
    req<PluginUnloadResponse>(sitePath(siteId, '/plugins/unload'), {
      method: 'POST',
      body: JSON.stringify({ plugin_id: pluginId }),
    }),
  execSitePlugin: (
    siteId: string,
    body: {
      builtin_id?: string;
      plugin_id: string;
      plugin_ver?: string;
      entry?: string;
      payload_base64?: string;
      cache?: boolean;
      args?: Record<string, string>;
      timeout_ms?: number;
    },
    options?: { signal?: AbortSignal }
  ) =>
    req<PluginExecResponse>(sitePath(siteId, '/plugins/exec'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal: options?.signal,
    }),

  mcpStatus: () => req<MCPStatus>('/api/mcp/status'),
  mcpStart: (address?: string) =>
    req<MCPStatus>('/api/mcp/start', {
      method: 'POST',
      body: JSON.stringify(address ? { address } : {}),
    }),
  mcpStop: () => req<MCPStatus>('/api/mcp/stop', { method: 'POST' }),
  getMCPKey: () => req<{ key: MCPKeyConfig }>('/api/mcp/key'),
  rotateMCPKey: () => req<IssuedMCPKey>('/api/mcp/key/rotate', { method: 'POST' }),
  setMCPKeyStatus: (status: 'active' | 'disabled') =>
    req<{ key: MCPKeyConfig }>('/api/mcp/key', {
      method: 'PATCH',
      body: JSON.stringify({ status }),
    }),
  listMCPPermissions: () => req<{ permissions: MCPSitePermission[] }>('/api/mcp/permissions'),
  setMCPSitePermission: (
    siteId: string,
    body: {
      scopes: string[];
      allowed_roots: string[];
      expires_at?: string | null;
      clear_expires_at?: boolean;
    }
  ) =>
    req<{ permission: MCPSitePermission }>(`/api/mcp/permissions/${encodeURIComponent(siteId)}`, {
      method: 'PUT',
      body: JSON.stringify(body),
    }),
  revokeMCPSitePermission: (siteId: string) =>
    req<{ ok: boolean }>(`/api/mcp/permissions/${encodeURIComponent(siteId)}`, {
      method: 'DELETE',
    }),

  listDatabaseEngines: (runtime?: string, signal?: AbortSignal) => {
    const qs = runtime ? `?runtime=${encodeURIComponent(runtime)}` : '';
    return req<{ engines: DatabaseEnginePreset[] }>(`/api/database/engines${qs}`, { signal });
  },

  listSiteDatabaseEngines: (siteId: string, signal?: AbortSignal) =>
    req<{ engines: DatabaseEnginePreset[] }>(sitePath(siteId, '/database/engines'), { signal }),

  listDatabaseConnections: (siteId: string, signal?: AbortSignal) =>
    req<{ connections: DatabaseConnection[] }>(sitePath(siteId, '/database/connections'), {
      signal,
    }),
  createDatabaseConnection: (siteId: string, body: DatabaseConnectionInput) =>
    req<{ connection: DatabaseConnection }>(sitePath(siteId, '/database/connections'), {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  getDatabaseConnection: (siteId: string, connId: string, signal?: AbortSignal) =>
    req<{ connection: DatabaseConnection }>(
      sitePath(siteId, `/database/connections/${encodeURIComponent(connId)}`),
      { signal }
    ),
  updateDatabaseConnection: (siteId: string, connId: string, body: DatabaseConnectionInput) =>
    req<{ connection: DatabaseConnection }>(
      sitePath(siteId, `/database/connections/${encodeURIComponent(connId)}`),
      {
        method: 'PUT',
        body: JSON.stringify(body),
      }
    ),
  deleteDatabaseConnection: (siteId: string, connId: string) =>
    req<{ ok: boolean }>(sitePath(siteId, `/database/connections/${encodeURIComponent(connId)}`), {
      method: 'DELETE',
    }),
  testDatabaseConnection: (siteId: string, connId: string, signal?: AbortSignal) =>
    req<{ result: DatabaseSessionResult }>(
      sitePath(siteId, `/database/connections/${encodeURIComponent(connId)}/test`),
      {
        method: 'POST',
        body: JSON.stringify({}),
        signal,
      }
    ),
  openDatabaseSession: (
    siteId: string,
    connId: string,
    body?: { database?: string; schema?: string; read_only?: boolean },
    signal?: AbortSignal
  ) =>
    req<{ result: DatabaseSessionResult }>(
      sitePath(siteId, `/database/connections/${encodeURIComponent(connId)}/open`),
      {
        method: 'POST',
        body: JSON.stringify(body ?? {}),
        signal,
      }
    ),
  closeDatabaseSession: (siteId: string, connId: string, body?: { session_id?: string }) =>
    req<{ ok: boolean }>(
      sitePath(siteId, `/database/connections/${encodeURIComponent(connId)}/close`),
      {
        method: 'POST',
        body: JSON.stringify(body ?? {}),
      }
    ),
  loadDatabaseCatalog: (
    siteId: string,
    connId: string,
    body: {
      action:
        | 'databases'
        | 'schemas'
        | 'objects'
        | 'columns'
        | 'indexes'
        | 'constraints'
        | 'foreign_keys'
        | 'triggers'
        | 'routines'
        | 'ddl';
      session_id?: string;
      database?: string;
      schema?: string;
      table?: string;
      name_pattern?: string;
      limit?: number;
      refresh?: boolean;
      params?: Record<string, unknown>;
    },
    signal?: AbortSignal
  ) =>
    req<{ catalog: DatabaseCatalogResult }>(
      sitePath(siteId, `/database/connections/${encodeURIComponent(connId)}/catalog`),
      {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }
    ),
  queryDatabase: (
    siteId: string,
    connId: string,
    body: {
      sql: string;
      session_id?: string;
      database?: string;
      schema?: string;
      max_rows?: number;
      max_bytes?: number;
      preview_bytes?: number;
      timeout_ms?: number;
      read_only?: boolean;
    },
    signal?: AbortSignal
  ) =>
    req<{ result: DatabaseResult }>(
      sitePath(siteId, `/database/connections/${encodeURIComponent(connId)}/query`),
      {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }
    ),
  executeDatabase: (
    siteId: string,
    connId: string,
    body: {
      sql?: string;
      statements?: string[];
      atomic?: boolean;
      session_id?: string;
      database?: string;
      schema?: string;
      max_rows?: number;
      max_bytes?: number;
      preview_bytes?: number;
      timeout_ms?: number;
    },
    signal?: AbortSignal
  ) =>
    req<{ result: DatabaseResult }>(
      sitePath(siteId, `/database/connections/${encodeURIComponent(connId)}/execute`),
      {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }
    ),
  fetchDatabaseCursor: (
    siteId: string,
    connId: string,
    body: {
      session_id?: string;
      cursor_id: string;
      max_rows?: number;
      max_bytes?: number;
      preview_bytes?: number;
    },
    signal?: AbortSignal
  ) =>
    req<{ result: DatabaseResult }>(
      sitePath(siteId, `/database/connections/${encodeURIComponent(connId)}/fetch`),
      {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }
    ),
  closeDatabaseCursor: (
    siteId: string,
    connId: string,
    body: { session_id?: string; cursor_id: string }
  ) =>
    req<{ ok: boolean }>(
      sitePath(siteId, `/database/connections/${encodeURIComponent(connId)}/cursor/close`),
      {
        method: 'POST',
        body: JSON.stringify(body),
      }
    ),
  cancelDatabaseQuery: (siteId: string, connId: string, body?: { session_id?: string }) =>
    req<{ ok?: boolean; cancelled?: boolean; message?: string }>(
      sitePath(siteId, `/database/connections/${encodeURIComponent(connId)}/cancel`),
      {
        method: 'POST',
        body: JSON.stringify(body ?? {}),
      }
    ),
  mutateDatabaseRows: (
    siteId: string,
    connId: string,
    body: {
      session_id?: string;
      database?: string;
      schema?: string;
      table?: string;
      operations: DatabaseMutationOp[];
    },
    signal?: AbortSignal
  ) =>
    req<{ result: DatabaseMutateResult }>(
      sitePath(siteId, `/database/connections/${encodeURIComponent(connId)}/mutate`),
      {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }
    ),
  databaseTransaction: (
    siteId: string,
    connId: string,
    body: {
      op: 'begin' | 'commit' | 'rollback';
      session_id?: string;
      read_only?: boolean;
    }
  ) =>
    req<{
      ok?: boolean;
      committed?: boolean;
      outcome?: string;
      error_code?: string;
      error_message?: string;
      session: DatabaseSession;
    }>(sitePath(siteId, `/database/connections/${encodeURIComponent(connId)}/transaction`), {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  inspectDatabaseDrivers: (
    siteId: string,
    body: {
      engine?: DatabaseEngine;
      connection_id?: string;
      libs?: string[];
    },
    signal?: AbortSignal
  ) =>
    req<{ inspection: DatabaseInspectionResult }>(sitePath(siteId, '/database/drivers/inspect'), {
      method: 'POST',
      body: JSON.stringify(body),
      signal,
    }),
  inspectSiteDatabases: (
    siteId: string,
    body?: { roots?: string[] },
    signal?: AbortSignal
  ): Promise<{ result: SiteDatabaseInspectionResult }> =>
    req<{ result: SiteDatabaseInspectionResult }>(sitePath(siteId, '/database/inspect-site'), {
      method: 'POST',
      body: JSON.stringify(body ?? {}),
      signal,
    }),
  listDatabaseHistory: (
    siteId: string,
    params?: { connection_id?: string; status?: string; limit?: number; offset?: number },
    signal?: AbortSignal
  ) => {
    const q = new URLSearchParams();
    if (params?.connection_id) q.set('connection_id', params.connection_id);
    if (params?.status) q.set('status', params.status);
    if (params?.limit !== undefined) q.set('limit', String(params.limit));
    if (params?.offset !== undefined) q.set('offset', String(params.offset));
    const suffix = q.toString() ? `/database/history?${q.toString()}` : '/database/history';
    return req<{ entries: DatabaseHistoryEntry[] }>(sitePath(siteId, suffix), { signal });
  },
  deleteDatabaseHistoryEntry: (siteId: string, entryId: string) =>
    req<{ ok: boolean }>(sitePath(siteId, `/database/history/${encodeURIComponent(entryId)}`), {
      method: 'DELETE',
    }),
  clearDatabaseHistory: (siteId: string, confirm = true) =>
    req<{ ok: boolean; removed_count?: number }>(sitePath(siteId, '/database/history'), {
      method: 'DELETE',
      body: JSON.stringify({ confirm }),
    }),
  listDatabaseSavedQueries: (
    siteId: string,
    params?: { connection_id?: string },
    signal?: AbortSignal
  ) => {
    const q = new URLSearchParams();
    if (params?.connection_id) q.set('connection_id', params.connection_id);
    const suffix = q.toString()
      ? `/database/saved-queries?${q.toString()}`
      : '/database/saved-queries';
    return req<{ queries: DatabaseSavedQuery[] }>(sitePath(siteId, suffix), { signal });
  },
  createDatabaseSavedQuery: (
    siteId: string,
    body: { connection_id?: string | null; name: string; sql_text: string }
  ) =>
    req<{ query: DatabaseSavedQuery }>(sitePath(siteId, '/database/saved-queries'), {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  updateDatabaseSavedQuery: (
    siteId: string,
    queryId: string,
    body: { connection_id?: string | null; name: string; sql_text: string }
  ) =>
    req<{ query: DatabaseSavedQuery }>(
      sitePath(siteId, `/database/saved-queries/${encodeURIComponent(queryId)}`),
      {
        method: 'PUT',
        body: JSON.stringify(body),
      }
    ),
  deleteDatabaseSavedQuery: (siteId: string, queryId: string) =>
    req<{ ok: boolean }>(
      sitePath(siteId, `/database/saved-queries/${encodeURIComponent(queryId)}`),
      {
        method: 'DELETE',
      }
    ),
  listDatabaseExports: (siteId: string, signal?: AbortSignal) =>
    req<{ jobs: DatabaseExportJob[] }>(sitePath(siteId, '/database/exports'), { signal }),
  getDatabaseExport: (siteId: string, jobId: string, signal?: AbortSignal) =>
    req<{ job: DatabaseExportJob }>(
      sitePath(siteId, `/database/exports/${encodeURIComponent(jobId)}`),
      { signal }
    ),
  startDatabaseExport: (
    siteId: string,
    body: {
      connection_id: string;
      format: DatabaseExportFormat;
      source_sql?: string;
      database?: string;
      schema?: string;
      table?: string;
      options?: DatabaseExportOptions;
    }
  ) => {
    const tableRef =
      body.table || body.database || body.schema || body.options?.order_by?.length
        ? {
            database: body.database,
            schema: body.schema,
            table: body.table,
            order_cols: body.options?.order_by,
          }
        : undefined;
    const options = body.options
      ? {
          ...body.options,
          include_bom: body.options.include_bom ?? body.options.bom,
        }
      : undefined;
    return req<{ job: DatabaseExportJob }>(sitePath(siteId, '/database/exports'), {
      method: 'POST',
      body: JSON.stringify({
        connection_id: body.connection_id,
        format: body.format,
        source_sql: body.source_sql,
        database: body.database,
        schema: body.schema,
        table: body.table,
        table_ref: tableRef,
        options,
      }),
    });
  },
  cancelDatabaseExport: (siteId: string, jobId: string) =>
    req<{ job: DatabaseExportJob }>(
      sitePath(siteId, `/database/exports/${encodeURIComponent(jobId)}/cancel`),
      { method: 'POST' }
    ),
  deleteDatabaseExport: (siteId: string, jobId: string) =>
    req<{ ok: boolean }>(sitePath(siteId, `/database/exports/${encodeURIComponent(jobId)}`), {
      method: 'DELETE',
    }),
  downloadDatabaseExportArtifact: async (
    siteId: string,
    jobId: string,
    fallbackFilename: string
  ): Promise<{ status: 'saved' | 'canceled'; path?: string }> => {
    if (isDesktopRuntime()) {
      const res = await req<{ saved: boolean; canceled: boolean; path?: string }>(
        sitePath(siteId, `/database/exports/${encodeURIComponent(jobId)}/save-desktop`),
        { method: 'POST' }
      );
      if (res.canceled || !res.saved) {
        return { status: 'canceled' };
      }
      return { status: 'saved', path: res.path };
    }
    const { blob, headers } = await reqBlobResponse(
      sitePath(siteId, `/database/exports/${encodeURIComponent(jobId)}/artifact`)
    );
    const disposition = headers.get('content-disposition') || '';
    const match = disposition.match(/filename="?([^";]+)"?/i);
    const filename = match?.[1] || fallbackFilename;
    return saveBlobWithPicker(filename, blob, headers.get('content-type') || undefined);
  },
  logTailUrl: (
    siteId: string,
    params: { path: string; offset?: number; limit?: number; follow?: boolean }
  ) => {
    const q = new URLSearchParams({ path: params.path });
    if (params.offset !== undefined) q.set('offset', String(params.offset));
    if (params.limit !== undefined) q.set('limit', String(params.limit));
    if (params.follow) q.set('follow', '1');
    const base = window.__NOONE__?.apiBaseURL || '';
    return `${base}/api/sites/${encodeURIComponent(siteId)}/logs/tail?${q.toString()}`;
  },
};

export function formatErrorHint(err: unknown, locale?: LocaleMode): string {
  const activeLocale = locale ?? getCurrentLocale();
  return formatErrorMessage(classifyError(err, activeLocale), activeLocale);
}

registerDesktopFileSaver({
  isDesktopRuntime,
  saveDesktopFile: (body) => api.saveDesktopFile(body),
});
