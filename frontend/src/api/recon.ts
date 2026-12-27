import {
  buildPortScanHistoryQuery,
  parseContentDispositionFilename,
} from '../lib/portscan/portScanHistory.ts';
import type { ApiTransport } from './transport.ts';
import type {
  CmdExecHistoryEntry,
  CmdExecRequest,
  CmdExecResponse,
  DNSBulkResult,
  DNSQueryResult,
  ICMPProbeResult,
  LinuxAuditHistoryEntry,
  LinuxAuditReport,
  LinuxAuditRequest,
  MS17ProbeResult,
  NetBIOSProbeResult,
  OXIDProbeResult,
  PTYOpenParams,
  PTYResizeRequest,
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
  PrivilegeElevateRequest,
  PrivilegeElevateResponse,
  PrivilegePreferences,
  PrivilegePreferencesUpdate,
  PrivilegeView,
  ProcNetHistoryEntry,
  ProcNetRequest,
  ProcNetResponse,
  ReconDNSBulkRequest,
  ReconDNSQueryRequest,
  ReconHostPortRequest,
  ReconICMPProbeRequest,
  ReconTCPProbeRequest,
  ReconUDPProbeRequest,
  RiskPortPreset,
  SMBProbeResult,
  TCPProbeResult,
  UDPProbeResult,
} from '../types.ts';

export function createReconApi(t: ApiTransport) {
  return {
    runLinuxAudit: (siteId: string, body: LinuxAuditRequest = {}, signal?: AbortSignal) =>
      t.req<LinuxAuditReport>(t.sitePath(siteId, '/linux-audit'), {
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
      const res = await t.req<{ entries?: LinuxAuditHistoryEntry[] } | LinuxAuditHistoryEntry[]>(
        t.sitePath(siteId, `/linux-audit/history${qs}`),
        signal ? { signal } : undefined
      );
      return Array.isArray(res) ? { entries: res } : { entries: res.entries ?? [] };
    },
    cmdExec: (siteId: string, body: CmdExecRequest, signal?: AbortSignal) =>
      t.req<CmdExecResponse>(t.sitePath(siteId, '/cmd/exec'), {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }),
    listCmdExecHistory: (siteId: string, limit?: number) =>
      t.req<{ entries: CmdExecHistoryEntry[] }>(
        t.sitePath(siteId, `/cmd/history${limit ? `?limit=${limit}` : ''}`)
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
      const token = t.getSessionToken();
      if (token) q.set('token', token);
      const qs = q.toString();
      const httpUrl = t.apiURL(t.sitePath(siteId, `/terminal/pty${qs ? `?${qs}` : ''}`));
      if (httpUrl.startsWith('https://')) return `wss://${httpUrl.slice('https://'.length)}`;
      if (httpUrl.startsWith('http://')) return `ws://${httpUrl.slice('http://'.length)}`;
      if (typeof window !== 'undefined' && window.location.host) {
        const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
        return `${proto}//${window.location.host}${httpUrl}`;
      }
      return httpUrl;
    },
    resizeTerminalPty: (siteId: string, ptyId: string, body: PTYResizeRequest) =>
      t.req<{ ok?: boolean }>(
        t.sitePath(siteId, `/terminal/pty/${encodeURIComponent(ptyId)}/resize`),
        {
          method: 'POST',
          body: JSON.stringify(body),
        }
      ),
    closeTerminalPty: (siteId: string, ptyId: string) =>
      t.req<{ ok?: boolean; closed?: boolean }>(
        t.sitePath(siteId, `/terminal/pty/${encodeURIComponent(ptyId)}`),
        { method: 'DELETE' }
      ),
    getSitePrivilege: (siteId: string) => t.req<PrivilegeView>(t.sitePath(siteId, '/privilege')),
    elevateSitePrivilege: (siteId: string, body: PrivilegeElevateRequest) =>
      t.req<PrivilegeElevateResponse>(t.sitePath(siteId, '/privilege/elevate'), {
        method: 'POST',
        body: JSON.stringify(body),
      }),
    unelevateSitePrivilege: (siteId: string) =>
      t.req<PrivilegeView>(t.sitePath(siteId, '/privilege/unelevate'), {
        method: 'POST',
      }),
    updateSitePrivilegePreferences: (siteId: string, body: PrivilegePreferencesUpdate) =>
      t.req<PrivilegePreferences>(t.sitePath(siteId, '/privilege/preferences'), {
        method: 'PUT',
        body: JSON.stringify(body),
      }),
    getPortScanCatalog: () => t.req<PortScanCatalogResponse>('/api/portscan/catalog'),
    listPortScanPresets: () => t.req<{ presets: RiskPortPreset[] }>('/api/portscan/presets'),
    createPortScanPreset: (body: PortScanPresetInput) =>
      t.req<{ preset: RiskPortPreset }>('/api/portscan/presets', {
        method: 'POST',
        body: JSON.stringify(body),
      }),
    updatePortScanPreset: (id: string, body: PortScanPresetInput) =>
      t.req<{ preset: RiskPortPreset }>(`/api/portscan/presets/${encodeURIComponent(id)}`, {
        method: 'PATCH',
        body: JSON.stringify(body),
      }),
    deletePortScanPreset: (id: string) =>
      t.req<{ deleted: boolean }>(`/api/portscan/presets/${encodeURIComponent(id)}`, {
        method: 'DELETE',
      }),
    resetPortScanPresets: () =>
      t.req<{ presets: RiskPortPreset[] }>('/api/portscan/presets/reset', {
        method: 'POST',
      }),
    scanSitePorts: (siteId: string, body: PortScanRequest, signal?: AbortSignal) =>
      t.req<PortScanResponse>(t.sitePath(siteId, '/portscan'), {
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
      return t.req<{ entries: PortScanHistoryEntry[] }>(
        t.sitePath(siteId, `/portscan/history${qs ? `?${qs}` : ''}`),
        signal ? { signal } : undefined
      );
    },
    listSitePortScanHistoryFiltered: (
      siteId: string,
      filter?: PortScanHistoryFilter,
      signal?: AbortSignal
    ) => {
      const qs = buildPortScanHistoryQuery(filter);
      return t.req<{ entries: PortScanHistoryEntry[] }>(
        t.sitePath(siteId, `/portscan/history${qs ? `?${qs}` : ''}`),
        { signal }
      );
    },
    getSitePortScanHistoryEntry: (siteId: string, entryId: string, signal?: AbortSignal) =>
      t.req<{ entry: PortScanHistoryEntry }>(
        t.sitePath(siteId, `/portscan/history/${encodeURIComponent(entryId)}`),
        { signal }
      ),
    startSitePortScanCIDR: (siteId: string, body: PortScanCIDRRequest, signal?: AbortSignal) =>
      t.req<{ task: PortScanCIDRTask }>(t.sitePath(siteId, '/portscan/cidr'), {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }),
    listSitePortScanCIDRTasks: (siteId: string, limit?: number, signal?: AbortSignal) =>
      t.req<{ tasks: PortScanCIDRTask[] }>(
        t.sitePath(siteId, `/portscan/cidr${limit ? `?limit=${limit}` : ''}`),
        { signal }
      ),
    getSitePortScanCIDRTask: (siteId: string, taskId: string, signal?: AbortSignal) =>
      t.req<{ task: PortScanCIDRTask }>(
        t.sitePath(siteId, `/portscan/cidr/${encodeURIComponent(taskId)}`),
        { signal }
      ),
    cancelSitePortScanCIDRTask: (siteId: string, taskId: string) =>
      t.req<{ task: PortScanCIDRTask }>(
        t.sitePath(siteId, `/portscan/cidr/${encodeURIComponent(taskId)}/cancel`),
        { method: 'POST' }
      ),
    exportSitePortScanHistory: async (
      siteId: string,
      filter: PortScanHistoryFilter,
      format: PortScanExportFormat
    ): Promise<PortScanHistoryExportResult> => {
      const params = new URLSearchParams(buildPortScanHistoryQuery(filter));
      params.set('format', format);
      const { blob, headers } = await t.reqBlobResponse(
        t.sitePath(siteId, `/portscan/history/export?${params.toString()}`)
      );
      const filename = parseContentDispositionFilename(
        headers.get('content-disposition'),
        `portscan-history-${siteId}.${format}`
      );
      const parsedCount = Number(headers.get('x-export-count') || '0');
      const count = Number.isFinite(parsedCount) ? parsedCount : 0;
      const saved = await t.saveBlobWithPicker(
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
      const { blob, headers } = await t.reqBlobResponse(
        t.sitePath(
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
      const saved = await t.saveBlobWithPicker(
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
      t.req<DNSBulkResult>(t.sitePath(siteId, '/recon/dns-bulk'), {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }),
    reconDNSQuery: (siteId: string, body: ReconDNSQueryRequest, signal?: AbortSignal) =>
      t.req<DNSQueryResult>(t.sitePath(siteId, '/recon/dns-query'), {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }),
    reconUDPProbe: (siteId: string, body: ReconUDPProbeRequest, signal?: AbortSignal) =>
      t.req<UDPProbeResult>(t.sitePath(siteId, '/recon/udp-probe'), {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }),
    reconTCPProbe: (siteId: string, body: ReconTCPProbeRequest, signal?: AbortSignal) =>
      t.req<TCPProbeResult>(t.sitePath(siteId, '/recon/tcp-probe'), {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }),
    reconICMPProbe: (siteId: string, body: ReconICMPProbeRequest, signal?: AbortSignal) =>
      t.req<ICMPProbeResult>(t.sitePath(siteId, '/recon/icmp-probe'), {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }),
    reconSMBProbe: (siteId: string, body: ReconHostPortRequest, signal?: AbortSignal) =>
      t.req<SMBProbeResult>(t.sitePath(siteId, '/recon/smb-probe'), {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }),
    reconNetBIOSProbe: (siteId: string, body: ReconHostPortRequest, signal?: AbortSignal) =>
      t.req<NetBIOSProbeResult>(t.sitePath(siteId, '/recon/netbios-probe'), {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }),
    reconOXIDProbe: (siteId: string, body: ReconHostPortRequest, signal?: AbortSignal) =>
      t.req<OXIDProbeResult>(t.sitePath(siteId, '/recon/oxid-probe'), {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }),
    reconMS17Probe: (siteId: string, body: ReconHostPortRequest, signal?: AbortSignal) =>
      t.req<MS17ProbeResult>(t.sitePath(siteId, '/recon/ms17-probe'), {
        method: 'POST',
        body: JSON.stringify(body),
        signal,
      }),
    collectSiteProcNet: (
      siteId: string,
      body: ProcNetRequest = { mode: 'all' },
      signal?: AbortSignal
    ) =>
      t.req<ProcNetResponse>(t.sitePath(siteId, '/procnet'), {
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
      return t.req<{ entries: ProcNetHistoryEntry[] }>(
        t.sitePath(siteId, `/procnet/history${qs ? `?${qs}` : ''}`),
        signal ? { signal } : undefined
      );
    },
    deleteSiteProcNetHistory: (siteId: string, entryId: string) =>
      t.req<{ ok: boolean }>(
        t.sitePath(siteId, `/procnet/history/${encodeURIComponent(entryId)}`),
        {
          method: 'DELETE',
        }
      ),
  };
}
