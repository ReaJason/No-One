import type { ApiTransport } from './transport.ts';
import type {
  PluginExecResponse,
  PluginLoadResponse,
  PluginUnloadResponse,
  SitePluginsCacheResponse,
  SitePluginsResponse,
} from '../types.ts';

export function createPluginsApi(t: ApiTransport) {
  return {
    listSitePlugins: (siteId: string, signal?: AbortSignal) =>
      t.req<SitePluginsResponse>(t.sitePath(siteId, '/plugins'), signal ? { signal } : undefined),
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
      return t.req<SitePluginsCacheResponse>(
        t.sitePath(siteId, `/plugins/cache${qs ? `?${qs}` : ''}`),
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
      t.req<PluginLoadResponse>(t.sitePath(siteId, '/plugins/load'), {
        method: 'POST',
        body: JSON.stringify(body),
      }),
    unloadSitePlugin: (siteId: string, pluginId: string) =>
      t.req<PluginUnloadResponse>(t.sitePath(siteId, '/plugins/unload'), {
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
      t.req<PluginExecResponse>(t.sitePath(siteId, '/plugins/exec'), {
        method: 'POST',
        body: JSON.stringify(body),
        signal: options?.signal,
      }),
  };
}
