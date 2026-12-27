import type { ApiTransport } from './transport.ts';
import type {
  HttpDownloadArgs,
  HttpDownloadListParams,
  HttpDownloadListResponse,
  HttpDownloadProbeResult,
  HttpDownloadRetryRequest,
  HttpDownloadTask,
  HttpRepeaterHistoryRecord,
  HttpRepeaterPreviewResponse,
  HttpRepeaterSendRequest,
  HttpRepeaterSendResponse,
} from '../types.ts';

export function createHttpApi(t: ApiTransport) {
  return {
    sendSiteHttpRequest: (siteId: string, body: HttpRepeaterSendRequest, signal?: AbortSignal) =>
      t.req<HttpRepeaterSendResponse>(t.sitePath(siteId, '/http-repeater'), {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }),
    previewSiteHttpRequest: (siteId: string, body: HttpRepeaterSendRequest, signal?: AbortSignal) =>
      t.req<HttpRepeaterPreviewResponse>(t.sitePath(siteId, '/http-repeater/preview'), {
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
      return t.req<{ entries: HttpRepeaterHistoryRecord[] }>(
        t.sitePath(siteId, `/http-repeater/history${qs ? `?${qs}` : ''}`),
        signal ? { signal } : undefined
      );
    },
    appendSiteHttpRepeaterHistory: (
      siteId: string,
      body: Omit<HttpRepeaterHistoryRecord, 'id' | 'site_id' | 'created_at'> & { id?: string }
    ) =>
      t.req<{ entry: HttpRepeaterHistoryRecord }>(t.sitePath(siteId, '/http-repeater/history'), {
        method: 'POST',
        body: JSON.stringify(body),
      }),
    startSiteHttpDownload: (siteId: string, args: HttpDownloadArgs) =>
      t.req<{ task: HttpDownloadTask }>(t.sitePath(siteId, '/http-downloads'), {
        method: 'POST',
        body: JSON.stringify(args),
      }),
    probeSiteHttpDownload: (siteId: string, args: HttpDownloadArgs, signal?: AbortSignal) =>
      t.req<HttpDownloadProbeResult>(t.sitePath(siteId, '/http-downloads/probe'), {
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
      return t.req<HttpDownloadListResponse>(
        t.sitePath(siteId, `/http-downloads${qs ? `?${qs}` : ''}`),
        signal ? { signal } : undefined
      );
    },
    getSiteHttpDownload: (siteId: string, taskId: string, signal?: AbortSignal) =>
      t.req<{ task: HttpDownloadTask }>(
        t.sitePath(siteId, `/http-downloads/${encodeURIComponent(taskId)}`),
        signal ? { signal } : undefined
      ),
    cancelSiteHttpDownload: (siteId: string, taskId: string) =>
      t.req<{ task: HttpDownloadTask }>(
        t.sitePath(siteId, `/http-downloads/${encodeURIComponent(taskId)}/cancel`),
        { method: 'POST' }
      ),
    retrySiteHttpDownload: (siteId: string, taskId: string, body: HttpDownloadRetryRequest = {}) =>
      t.req<{ task: HttpDownloadTask }>(
        t.sitePath(siteId, `/http-downloads/${encodeURIComponent(taskId)}/retry`),
        { method: 'POST', body: JSON.stringify(body) }
      ),
    deleteSiteHttpDownload: (siteId: string, taskId: string) =>
      t.req<{ deleted: boolean }>(
        t.sitePath(siteId, `/http-downloads/${encodeURIComponent(taskId)}`),
        {
          method: 'DELETE',
        }
      ),
    clearSiteHttpDownloads: (siteId: string) =>
      t.req<{ cleared: number }>(t.sitePath(siteId, '/http-downloads/clear'), { method: 'POST' }),
  };
}
