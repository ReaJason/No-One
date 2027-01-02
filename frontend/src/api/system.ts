import type { ApiTransport } from './transport.ts';
import type {
  ActivityExportFormat,
  ActivityExportResult,
  ActivityFilterParams,
  ActivityListParams,
  ActivityListResponse,
  CreateMCPTokenPayload,
  DesktopNotificationResult,
  DevBrowserSessionResult,
  DotNetGenCatalog,
  DotNetGenOptions,
  DraftConnectionResult,
  DraftScriptPreview,
  ExportResult,
  GeneratorHistoryAppendInput,
  GeneratorHistoryEntry,
  IssuedMCPKey,
  JavaExecEnvelope,
  JavaFFMCallRequest,
  JavaFFMDlopenMemfdRequest,
  JavaFFMProbeData,
  JavaGenOptions,
  JavaGenStatus,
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
  MCPKeyConfig,
  MCPNetworkSettings,
  MCPSitePermission,
  MCPStatus,
  MCPTokenRecord,
  OpenWindowResult,
  OpsecStatus,
  RelayPipelineSpec,
  ReverseTunnelInput,
  ReverseTunnelStatus,
  RuntimeType,
  SiteProxyMode,
  SiteTab,
  SiteTunnelPolicy,
  SiteWindowCloseGuardInput,
  TrafficProfile,
  TunnelMetricsSnapshot,
  TunnelProxyConfig,
  TunnelProxyInput,
  TunnelSettings,
  UpdateChannel,
  UpdateInstallResult,
  UpdateMCPTokenPayload,
  UpdateStatus,
  WindowsStatus,
  WorkspaceInfo,
} from '../types.ts';

const ACTIVITY_NUMERIC_FIELDS = ['limit', 'page', 'page_size', 'offset'] as const;
const ACTIVITY_STRING_FIELDS = [
  'actor',
  'site_id',
  'decision',
  'action',
  'request_id',
  'q',
  'from',
  'to',
] as const;

export function buildActivityQuery(params?: ActivityListParams): URLSearchParams {
  const q = new URLSearchParams();
  if (!params) return q;
  for (const key of ACTIVITY_NUMERIC_FIELDS) {
    const value = params[key];
    if (value !== undefined) q.set(key, String(value));
  }
  for (const key of ACTIVITY_STRING_FIELDS) {
    const value = params[key];
    if (value) q.set(key, value);
  }
  if (params.high_risk) q.set('high_risk', '1');
  return q;
}

export function createSystemApi(t: ApiTransport) {
  return {
    getOpsecStatus: () => t.req<OpsecStatus>('/api/opsec'),
    setOpsecEnabled: (enabled: boolean) =>
      t.req<OpsecStatus>('/api/opsec', {
        method: 'PUT',
        body: JSON.stringify({ enabled }),
      }),
    getWorkspace: () => t.req<WorkspaceInfo>('/api/workspace'),
    createDevBrowserSession: () =>
      t.req<DevBrowserSessionResult>('/api/dev/session', {
        method: 'POST',
        headers: { 'X-NoOne-Dev-Entry': '1' },
      }),
    listWindows: () => t.req<WindowsStatus>('/api/windows'),
    openSiteWindow: (siteId: string, tab?: SiteTab, mode?: 'cached') =>
      t.req<OpenWindowResult>(`/api/windows/site/${encodeURIComponent(siteId)}`, {
        method: 'POST',
        body: JSON.stringify({
          ...(tab ? { tab } : {}),
          ...(mode ? { mode } : {}),
        }),
      }),
    setSiteWindowCloseGuard: (siteId: string, body: SiteWindowCloseGuardInput) =>
      t.req<{ ok: boolean; mode: 'desktop' | 'browser'; dirty: boolean }>(
        `/api/windows/site/${encodeURIComponent(siteId)}/close-guard`,
        {
          method: 'PUT',
          body: JSON.stringify(body),
        }
      ),
    focusMainWindow: () =>
      t.req<{ ok: boolean; mode: 'desktop' | 'browser' }>('/api/windows/main', { method: 'POST' }),
    setTheme: (mode: 'system' | 'light' | 'dark') =>
      t.req<{ ok: boolean; mode: string }>('/api/theme', {
        method: 'POST',
        body: JSON.stringify({ mode }),
      }),
    setTextSize: (size: number) =>
      t.req<{ ok: boolean; size: number }>('/api/text-size', {
        method: 'POST',
        body: JSON.stringify({ size }),
      }),
    exportDatabase: (destPath?: string) =>
      t.req<ExportResult>('/api/workspace/export', {
        method: 'POST',
        body: JSON.stringify(destPath ? { dest_path: destPath } : {}),
      }),
    listActivity: (params?: ActivityListParams) => {
      const q = buildActivityQuery(params);
      return t.req<ActivityListResponse>(`/api/activity?${q.toString()}`);
    },
    exportActivity: async (
      format: ActivityExportFormat,
      params?: ActivityFilterParams
    ): Promise<ActivityExportResult> => {
      const q = buildActivityQuery(params);
      q.set('format', format);
      const { blob, headers } = await t.reqBlobResponse(`/api/activity/export?${q.toString()}`);
      const disposition = headers.get('content-disposition') || '';
      const match = disposition.match(/filename="?([^";]+)"?/i);
      const filename = match?.[1] || `noone-audit.${format}`;
      const count = Number(headers.get('x-export-count') || '0');
      const truncated = headers.get('x-export-truncated') === 'true';

      const saveResult = await t.saveBlobWithPicker(
        filename,
        blob,
        headers.get('content-type') || undefined
      );
      const savedPath = saveResult.status === 'saved' ? saveResult.path?.trim() : undefined;
      const savedBasename = savedPath
        ? savedPath.replace(/\\/g, '/').split('/').filter(Boolean).pop()
        : undefined;
      const resolvedFilename = savedBasename || filename;

      return {
        filename: resolvedFilename,
        ...(savedPath ? { path: savedPath } : {}),
        count,
        truncated,
        status: saveResult.status,
      };
    },
    javagenStatus: () => t.req<JavaGenStatus>('/api/javagen/status'),
    updateJavagenConfig: (javaPath: string) =>
      t.req<JavaGenStatus>('/api/javagen/config', {
        method: 'PUT',
        body: JSON.stringify({ java_path: javaPath }),
      }),
    getUpdateStatus: () => t.req<UpdateStatus>('/api/updates/status'),
    saveUpdateSettings: (body: { channel: UpdateChannel; auto_check?: boolean }) =>
      t.req<UpdateStatus>('/api/updates/settings', {
        method: 'PUT',
        body: JSON.stringify(body),
      }),
    checkUpdates: (manual = true) =>
      t.req<UpdateStatus>('/api/updates/check', {
        method: 'POST',
        body: JSON.stringify({ manual }),
      }),
    installUpdate: (body: { version: string; relaunch: boolean }) =>
      t.req<UpdateInstallResult>('/api/updates/install', {
        method: 'POST',
        body: JSON.stringify(body),
      }),
    startInstallUpdate: (version: string) =>
      t.req<UpdateStatus>('/api/updates/install', {
        method: 'POST',
        body: JSON.stringify({ version, relaunch: false, async: true }),
      }),
    relaunchUpdate: () =>
      t.req<{ relaunching: boolean }>('/api/updates/relaunch', {
        method: 'POST',
        body: JSON.stringify({}),
      }),
    saveDesktopFile: (body: { filename: string; content: string; encoding: 'utf8' | 'base64' }) =>
      t.req<{ saved: boolean; canceled: boolean; path?: string }>('/api/desktop/save-file', {
        method: 'POST',
        body: JSON.stringify(body),
      }),
    readDesktopClipboard: () => t.req<{ text: string }>('/api/desktop/clipboard'),
    writeDesktopClipboard: (text: string) =>
      t.req<{ ok: boolean }>('/api/desktop/clipboard', {
        method: 'POST',
        body: JSON.stringify({ text }),
      }),
    sendDesktopNotification: (body: {
      id?: string;
      title: string;
      body: string;
      site_id?: string;
    }) =>
      t.req<DesktopNotificationResult>('/api/desktop/notifications', {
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
      t.req<DraftScriptPreview>('/api/scripts/preview', {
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
      t.req<{ entries: GeneratorHistoryEntry[] }>(
        `/api/generator/history?limit=${encodeURIComponent(String(limit))}`
      ),
    appendGeneratorHistory: (entry: GeneratorHistoryAppendInput) =>
      t.req<{ entry: GeneratorHistoryEntry }>('/api/generator/history', {
        method: 'POST',
        body: JSON.stringify(entry),
      }),
    deleteGeneratorHistory: (entryId: string) =>
      t.req<{ ok: boolean }>(`/api/generator/history/${encodeURIComponent(entryId)}`, {
        method: 'DELETE',
      }),
    dotnetgenCatalog: (signal?: AbortSignal) =>
      t.req<DotNetGenCatalog>('/api/dotnetgen/catalog', signal ? { signal } : undefined),
    convertFileToMemory: (body: {
      runtime: 'java';
      profile?: string;
      source_script: string;
      java_options: JavaGenOptions;
      traffic_profile_id?: string;
    }) =>
      t.req<DraftScriptPreview>('/api/scripts/file-to-memory', {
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
        relay_pipeline_id?: string;
        relay_pipeline?: RelayPipelineSpec;
        relay_vars?: Record<string, string>;
        draft_id?: string;
      },
      signal?: AbortSignal
    ) =>
      t.req<DraftConnectionResult>('/api/sites/test-draft', {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }),
    getTunnelSettings: async (): Promise<TunnelSettings> => {
      const res = await t.req<TunnelSettings | { settings: TunnelSettings }>(
        '/api/tunnel/settings'
      );
      return 'settings' in res && res.settings ? res.settings : (res as TunnelSettings);
    },
    updateTunnelSettings: async (settings: TunnelSettings): Promise<TunnelSettings> => {
      const { updated_at: _omitUpdatedAt, ...payload } = settings as TunnelSettings & {
        updated_at?: string;
      };
      const res = await t.req<TunnelSettings | { settings: TunnelSettings }>(
        '/api/tunnel/settings',
        {
          method: 'PUT',
          body: JSON.stringify(payload),
        }
      );
      return 'settings' in res && res.settings ? res.settings : (res as TunnelSettings);
    },
    getSiteTunnelPolicy: async (siteId: string): Promise<SiteTunnelPolicy> => {
      const res = await t.req<SiteTunnelPolicy | { policy: SiteTunnelPolicy }>(
        t.sitePath(siteId, '/tunnel-policy')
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
      const res = await t.req<SiteTunnelPolicy | { policy: SiteTunnelPolicy }>(
        t.sitePath(siteId, '/tunnel-policy'),
        {
          method: 'PUT',
          body: JSON.stringify(body),
        }
      );
      return 'policy' in res && res.policy ? res.policy : (res as SiteTunnelPolicy);
    },
    deleteSiteTunnelPolicy: async (siteId: string): Promise<SiteTunnelPolicy | null> => {
      const res = await t.req<SiteTunnelPolicy | { policy?: SiteTunnelPolicy; ok?: boolean }>(
        t.sitePath(siteId, '/tunnel-policy'),
        { method: 'DELETE' }
      );
      if ('policy' in res && res.policy) return res.policy;
      if ('policy_mode' in res) return res;
      return null;
    },
    listTunnelProxies: async (): Promise<TunnelProxyConfig[]> => {
      const res = await t.req<{ proxies?: TunnelProxyConfig[] } | TunnelProxyConfig[]>(
        '/api/tunnel-proxies'
      );
      return Array.isArray(res) ? res : res.proxies || [];
    },
    createTunnelProxy: async (body: TunnelProxyInput): Promise<TunnelProxyConfig> => {
      const res = await t.req<{ proxy: TunnelProxyConfig } | TunnelProxyConfig>(
        '/api/tunnel-proxies',
        {
          method: 'POST',
          body: JSON.stringify(body),
        }
      );
      return 'proxy' in res && res.proxy ? res.proxy : (res as TunnelProxyConfig);
    },
    updateTunnelProxy: async (id: string, body: TunnelProxyInput): Promise<TunnelProxyConfig> => {
      const res = await t.req<{ proxy: TunnelProxyConfig } | TunnelProxyConfig>(
        `/api/tunnel-proxies/${encodeURIComponent(id)}`,
        {
          method: 'PUT',
          body: JSON.stringify(body),
        }
      );
      return 'proxy' in res && res.proxy ? res.proxy : (res as TunnelProxyConfig);
    },
    deleteTunnelProxy: (id: string) =>
      t.req<{ ok: boolean }>(`/api/tunnel-proxies/${encodeURIComponent(id)}`, { method: 'DELETE' }),
    startTunnelProxy: async (id: string): Promise<TunnelProxyConfig> => {
      const res = await t.req<{ proxy: TunnelProxyConfig } | TunnelProxyConfig>(
        `/api/tunnel-proxies/${encodeURIComponent(id)}/start`,
        {
          method: 'POST',
          body: JSON.stringify({}),
        }
      );
      return 'proxy' in res && res.proxy ? res.proxy : (res as TunnelProxyConfig);
    },
    stopTunnelProxy: async (id: string): Promise<TunnelProxyConfig> => {
      const res = await t.req<{ proxy: TunnelProxyConfig } | TunnelProxyConfig>(
        `/api/tunnel-proxies/${encodeURIComponent(id)}/stop`,
        {
          method: 'POST',
          body: JSON.stringify({}),
        }
      );
      return 'proxy' in res && res.proxy ? res.proxy : (res as TunnelProxyConfig);
    },
    getTunnelMetrics: async (): Promise<TunnelMetricsSnapshot> => {
      const res = await t.req<Partial<TunnelMetricsSnapshot>>('/api/tunnel/metrics');
      return {
        captured_at: res.captured_at,
        by_site: Array.isArray(res.by_site) ? res.by_site : [],
        by_proxy: Array.isArray(res.by_proxy) ? res.by_proxy : [],
      };
    },
    listReverseTunnels: async (signal?: AbortSignal): Promise<ReverseTunnelStatus[]> => {
      const res = await t.req<
        | ReverseTunnelStatus[]
        | { reverse_tunnels?: ReverseTunnelStatus[]; tunnels?: ReverseTunnelStatus[] }
      >('/api/reverse-tunnels', signal ? { signal } : undefined);
      if (Array.isArray(res)) return res;
      return res.reverse_tunnels || res.tunnels || [];
    },
    createReverseTunnel: async (body: ReverseTunnelInput): Promise<ReverseTunnelStatus> => {
      const res = await t.req<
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
      t.req<{ ok?: boolean; deleted?: boolean }>(`/api/reverse-tunnels/${encodeURIComponent(id)}`, {
        method: 'DELETE',
      }),
    startReverseTunnel: async (id: string): Promise<ReverseTunnelStatus> => {
      const res = await t.req<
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
      const res = await t.req<
        ReverseTunnelStatus | { reverse_tunnel?: ReverseTunnelStatus; tunnel?: ReverseTunnelStatus }
      >(`/api/reverse-tunnels/${encodeURIComponent(id)}/stop`, {
        method: 'POST',
        body: JSON.stringify({}),
      });
      if ('reverse_tunnel' in res && res.reverse_tunnel) return res.reverse_tunnel;
      if ('tunnel' in res && res.tunnel) return res.tunnel;
      return res as ReverseTunnelStatus;
    },
    javaExecJNARuntime: (siteId: string, body: JavaJNARuntimeRequest, signal?: AbortSignal) =>
      t.req<JavaExecEnvelope<Record<string, unknown>>>(
        t.sitePath(siteId, '/java-exec/jna/runtime'),
        {
          method: 'POST',
          body: JSON.stringify(body),
          signal,
        }
      ),
    javaExecJNANative: (siteId: string, body: JavaJNANativeRequest, signal?: AbortSignal) =>
      t.req<JavaExecEnvelope<Record<string, unknown>>>(
        t.sitePath(siteId, '/java-exec/jna/native'),
        {
          method: 'POST',
          body: JSON.stringify(body),
          signal,
        }
      ),
    javaExecJARLoad: (siteId: string, body: JavaJARLoadRequest, signal?: AbortSignal) =>
      t.req<JavaExecEnvelope<Record<string, unknown>>>(t.sitePath(siteId, '/java-exec/jar/load'), {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }),
    javaExecJARInspect: (siteId: string, body: JavaJARInspectRequest, signal?: AbortSignal) =>
      t.req<JavaExecEnvelope<Record<string, unknown>>>(
        t.sitePath(siteId, '/java-exec/jar/inspect'),
        {
          method: 'POST',
          body: JSON.stringify(body),
          signal,
        }
      ),
    javaExecJARInvoke: (siteId: string, body: JavaJARInvokeRequest, signal?: AbortSignal) =>
      t.req<JavaExecEnvelope<Record<string, unknown>>>(
        t.sitePath(siteId, '/java-exec/jar/invoke'),
        {
          method: 'POST',
          body: JSON.stringify(body),
          signal,
        }
      ),
    javaExecJARUnload: (siteId: string, body: JavaJARUnloadRequest, signal?: AbortSignal) =>
      t.req<JavaExecEnvelope<Record<string, unknown>>>(
        t.sitePath(siteId, '/java-exec/jar/unload'),
        {
          method: 'POST',
          body: JSON.stringify(body),
          signal,
        }
      ),
    javaExecNativeProbe: (siteId: string, body: JavaNativeProbeRequest, signal?: AbortSignal) =>
      t.req<JavaExecEnvelope<Record<string, unknown>>>(
        t.sitePath(siteId, '/java-exec/native/probe'),
        {
          method: 'POST',
          body: JSON.stringify(body),
          signal,
        }
      ),
    javaExecNativeShellcode: (
      siteId: string,
      body: JavaNativeShellcodeRequest,
      signal?: AbortSignal
    ) =>
      t.req<JavaExecEnvelope<Record<string, unknown>>>(
        t.sitePath(siteId, '/java-exec/native/shellcode'),
        {
          method: 'POST',
          body: JSON.stringify(body),
          signal,
        }
      ),
    javaExecNativePE: (siteId: string, body: JavaNativePERequest, signal?: AbortSignal) =>
      t.req<JavaExecEnvelope<Record<string, unknown>>>(t.sitePath(siteId, '/java-exec/native/pe'), {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }),
    javaExecNativeBOF: (siteId: string, body: JavaNativeBOFRequest, signal?: AbortSignal) =>
      t.req<JavaExecEnvelope<JavaNativeBOFData>>(t.sitePath(siteId, '/java-exec/native/bof'), {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }),
    javaExecFFMProbe: (siteId: string, signal?: AbortSignal) =>
      t.req<JavaExecEnvelope<JavaFFMProbeData>>(t.sitePath(siteId, '/java-exec/jna/runtime'), {
        method: 'POST',
        body: JSON.stringify({
          action: 'bridge_invoke',
          tool_id: 'ffm',
          tool_action: 'probe',
        }),
        signal,
      }),
    javaExecFFMCall: (siteId: string, body: JavaFFMCallRequest, signal?: AbortSignal) =>
      t.req<JavaExecEnvelope<Record<string, unknown>>>(
        t.sitePath(siteId, '/java-exec/jna/runtime'),
        {
          method: 'POST',
          body: JSON.stringify({
            action: 'bridge_invoke',
            tool_id: 'ffm',
            tool_action: 'call',
            call_args: body,
          }),
          signal,
        }
      ),
    javaExecFFMDlopenMemfd: (
      siteId: string,
      body: JavaFFMDlopenMemfdRequest,
      signal?: AbortSignal
    ) =>
      t.req<JavaExecEnvelope<Record<string, unknown>>>(
        t.sitePath(siteId, '/java-exec/jna/runtime'),
        {
          method: 'POST',
          body: JSON.stringify({
            action: 'bridge_invoke',
            tool_id: 'ffm',
            tool_action: 'dlopen_memfd',
            call_args: body,
          }),
          signal,
        }
      ),
    javaExecFFMListHandles: (siteId: string, signal?: AbortSignal) =>
      t.req<JavaExecEnvelope<Record<string, unknown>>>(
        t.sitePath(siteId, '/java-exec/jna/runtime'),
        {
          method: 'POST',
          body: JSON.stringify({
            action: 'bridge_invoke',
            tool_id: 'ffm',
            tool_action: 'list_handles',
          }),
          signal,
        }
      ),
    mcpStatus: () => t.req<MCPStatus>('/api/mcp/status'),
    getMCPSettings: async (): Promise<MCPNetworkSettings> => {
      const res = await t.req<MCPNetworkSettings | { settings: MCPNetworkSettings }>(
        '/api/mcp/settings'
      );
      return 'settings' in res && res.settings ? res.settings : (res as MCPNetworkSettings);
    },
    updateMCPSettings: async (settings: MCPNetworkSettings): Promise<MCPNetworkSettings> => {
      const res = await t.req<MCPNetworkSettings | { settings: MCPNetworkSettings }>(
        '/api/mcp/settings',
        {
          method: 'PUT',
          body: JSON.stringify(settings),
        }
      );
      return 'settings' in res && res.settings ? res.settings : (res as MCPNetworkSettings);
    },
    mcpStart: (address?: string) =>
      t.req<MCPStatus>('/api/mcp/start', {
        method: 'POST',
        body: JSON.stringify(address ? { address } : {}),
      }),
    mcpStop: () => t.req<MCPStatus>('/api/mcp/stop', { method: 'POST' }),
    getMCPKey: () => t.req<{ key: MCPKeyConfig }>('/api/mcp/key'),
    rotateMCPKey: () => t.req<IssuedMCPKey>('/api/mcp/key/rotate', { method: 'POST' }),
    setMCPKeyStatus: (status: 'active' | 'disabled') =>
      t.req<{ key: MCPKeyConfig }>('/api/mcp/key', {
        method: 'PATCH',
        body: JSON.stringify({ status }),
      }),
    listMCPTokens: () => t.req<{ tokens: MCPTokenRecord[] }>('/api/mcp/tokens'),
    createMCPToken: (body: CreateMCPTokenPayload) =>
      t.req<{ token: MCPTokenRecord }>('/api/mcp/tokens', {
        method: 'POST',
        body: JSON.stringify(body),
      }),
    updateMCPToken: (tokenId: string, body: UpdateMCPTokenPayload) =>
      t.req<{ token: MCPTokenRecord }>(`/api/mcp/tokens/${encodeURIComponent(tokenId)}`, {
        method: 'PATCH',
        body: JSON.stringify(body),
      }),
    rotateMCPToken: (tokenId: string) =>
      t.req<{ token: MCPTokenRecord }>(`/api/mcp/tokens/${encodeURIComponent(tokenId)}/rotate`, {
        method: 'POST',
      }),
    revokeMCPToken: (tokenId: string) =>
      t.req<{ ok: boolean; revoked: boolean }>(`/api/mcp/tokens/${encodeURIComponent(tokenId)}`, {
        method: 'DELETE',
      }),
    listMCPPermissions: () => t.req<{ permissions: MCPSitePermission[] }>('/api/mcp/permissions'),
    setMCPSitePermission: (
      siteId: string,
      body: {
        scopes: string[];
        allowed_roots: string[];
        expires_at?: string | null;
        clear_expires_at?: boolean;
      }
    ) =>
      t.req<{ permission: MCPSitePermission }>(
        `/api/mcp/permissions/${encodeURIComponent(siteId)}`,
        {
          method: 'PUT',
          body: JSON.stringify(body),
        }
      ),
    revokeMCPSitePermission: (siteId: string) =>
      t.req<{ ok: boolean }>(`/api/mcp/permissions/${encodeURIComponent(siteId)}`, {
        method: 'DELETE',
      }),
  };
}
