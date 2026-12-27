import type { ApiTransport } from './transport.ts';
import type {
  CheckConnectionResult,
  CollectionRun,
  ConnectResult,
  CreateSiteShareLinksResponse,
  DotNetGenOptions,
  GeneratedScript,
  ImportSiteShareInput,
  ImportSiteShareResponse,
  JavaGenOptions,
  ParseSiteShareLinksResponse,
  RuntimeType,
  Site,
  SiteCacheSummary,
  SiteGroup,
  SiteProxyMode,
  SiteWorkspacePreferences,
  Snapshot,
  TrafficProfile,
} from '../types.ts';

export function createSitesApi(t: ApiTransport) {
  return {
    listGroups: () => t.req<{ groups: SiteGroup[] }>('/api/groups'),
    createGroup: (body: { name: string; parent_id?: string | null }) =>
      t.req<{ group: SiteGroup }>('/api/groups', {
        method: 'POST',
        body: JSON.stringify(body),
      }),
    updateGroup: (
      id: string,
      body: { name?: string; parent_id?: string | null; sort_order?: number }
    ) =>
      t.req<{ group: SiteGroup }>(`/api/groups/${encodeURIComponent(id)}`, {
        method: 'PATCH',
        body: JSON.stringify(body),
      }),
    deleteGroup: (id: string) =>
      t.req<{
        ok: boolean;
        deleted_group_id: string;
        deleted_group_ids: string[];
        moved_sites_count: number;
      }>(`/api/groups/${encodeURIComponent(id)}`, { method: 'DELETE' }),
    listSites: (includeArchived = true) =>
      t.req<{ sites: Site[] }>(`/api/sites?include_archived=${includeArchived ? '1' : '0'}`),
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
    }) => t.req<{ site: Site }>('/api/sites', { method: 'POST', body: JSON.stringify(body) }),
    createSiteShareLinks: (body: { site_ids: string[]; include_proxy?: boolean }) =>
      t.req<CreateSiteShareLinksResponse>('/api/sites/share-links', {
        method: 'POST',
        body: JSON.stringify(body),
      }),
    parseSiteShareLinks: (body: { raw_text?: string; links?: string[] }, signal?: AbortSignal) =>
      t.req<ParseSiteShareLinksResponse>('/api/sites/share-links/parse', {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }),
    importSiteShareLinks: (body: ImportSiteShareInput) =>
      t.req<ImportSiteShareResponse>('/api/sites/share-links/import', {
        method: 'POST',
        body: JSON.stringify(body),
      }),
    getSite: (id: string) => t.req<{ site: Site }>(t.sitePath(id)),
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
    ) => t.req<{ site: Site }>(t.sitePath(id), { method: 'PATCH', body: JSON.stringify(body) }),
    archiveSite: (id: string) =>
      t.req<{ site: Site }>(t.sitePath(id, '/archive'), { method: 'POST' }),
    unarchiveSite: (id: string) =>
      t.req<{ site: Site }>(t.sitePath(id, '/unarchive'), { method: 'POST' }),
    deleteSite: (id: string) =>
      t.req<{ ok: boolean; deleted_site_id: string }>(t.sitePath(id), { method: 'DELETE' }),
    confirmCredential: (id: string) =>
      t.req<{ site: Site }>(t.sitePath(id, '/confirm-credential'), { method: 'POST' }),
    generateScript: (
      id: string,
      runtime?: RuntimeType,
      profile?: string,
      javaOptions?: JavaGenOptions,
      trafficProfile?: TrafficProfile,
      trafficProfileId?: string,
      dotnetOptions?: DotNetGenOptions
    ) =>
      t.req<GeneratedScript>(t.sitePath(id, '/script'), {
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
      t.req<GeneratedScript>(t.sitePath(id, '/rotate-key'), {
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
    connectSite: (id: string, signal?: AbortSignal) =>
      t.req<ConnectResult>(t.sitePath(id, '/connect'), { method: 'POST', signal }),
    checkConnection: (id: string, signal?: AbortSignal, options?: { allowHopUpgrade?: boolean }) =>
      t.req<CheckConnectionResult>(t.sitePath(id, '/check'), {
        method: 'POST',
        signal,
        ...(options?.allowHopUpgrade ? { body: JSON.stringify({ allow_hop_upgrade: true }) } : {}),
      }),
    upgradeSiteTransport: (id: string, preferred = 'auto') =>
      t.req<{ site: Site; active_transport: string; candidate_transports: string[] }>(
        t.sitePath(id, '/transport/upgrade'),
        { method: 'POST', body: JSON.stringify({ preferred }) }
      ),
    downgradeSiteTransport: (id: string) =>
      t.req<{ site: Site; active_transport: string; candidate_transports: string[] }>(
        t.sitePath(id, '/transport/downgrade'),
        { method: 'POST', body: JSON.stringify({}) }
      ),
    collectSnapshot: (id: string) =>
      t.req<{ snapshot: Snapshot; run: CollectionRun }>(t.sitePath(id, '/collect'), {
        method: 'POST',
        body: JSON.stringify({}),
      }),
    listSnapshots: (id: string, signal?: AbortSignal) =>
      t.req<{ snapshots: Snapshot[] }>(
        t.sitePath(id, '/snapshots'),
        signal ? { signal } : undefined
      ),
    getSnapshot: (id: string, runId: string, signal?: AbortSignal) =>
      t.req<{ snapshot: Snapshot }>(
        t.sitePath(id, `/snapshots/${encodeURIComponent(runId)}`),
        signal ? { signal } : undefined
      ),
    listRuns: (id: string, signal?: AbortSignal) =>
      t.req<{ runs: CollectionRun[] }>(t.sitePath(id, '/runs'), signal ? { signal } : undefined),
    confirmDeployment: (siteId: string, trafficProfileHash: string) =>
      t.req<{ site: Site }>(t.sitePath(siteId, '/deployment/confirm'), {
        method: 'POST',
        body: JSON.stringify({ traffic_profile_hash: trafficProfileHash }),
      }),
    getSitePreferences: (siteId: string) =>
      t.req<{ preferences: SiteWorkspacePreferences }>(t.sitePath(siteId, '/preferences')),
    updateSitePreferences: (siteId: string, body: SiteWorkspacePreferences) =>
      t.req<{ preferences: SiteWorkspacePreferences }>(t.sitePath(siteId, '/preferences'), {
        method: 'PUT',
        body: JSON.stringify(body),
      }),
    getSiteCacheSummary: (siteId: string) =>
      t.req<{ summary: SiteCacheSummary }>(t.sitePath(siteId, '/cache/summary')),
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
}
