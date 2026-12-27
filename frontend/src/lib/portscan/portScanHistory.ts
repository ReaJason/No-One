import type {
  PortScanCIDRReport,
  PortScanHistoryEntry,
  PortScanHistoryFilter,
  PortScanReportResponse,
  PortScanResponse,
} from '@/types';

export const DEFAULT_PORT_SCAN_HISTORY_LIMIT = 100;
export const MAX_PORT_SCAN_HISTORY_LIMIT = 300;

export function buildPortScanHistoryQuery(filter: PortScanHistoryFilter = {}): string {
  const params = new URLSearchParams();
  if (filter.limit !== undefined && Number.isFinite(filter.limit) && filter.limit > 0) {
    params.set('limit', String(Math.floor(filter.limit)));
  }
  if (filter.offset !== undefined && Number.isFinite(filter.offset) && filter.offset > 0) {
    params.set('offset', String(Math.floor(filter.offset)));
  }
  const query = filter.query?.trim();
  if (query) params.set('q', query);
  const status = filter.status?.trim();
  if (status && status.toLowerCase() !== 'all') params.set('status', status);
  const mode = filter.mode?.trim();
  if (mode && mode.toLowerCase() !== 'all') params.set('mode', mode);
  const taskId = filter.task_id?.trim();
  if (taskId) params.set('task_id', taskId);
  const from = filter.from?.trim();
  if (from) params.set('from', from);
  const to = filter.to?.trim();
  if (to) params.set('to', to);
  if (filter.include_response) params.set('include_response', filter.include_response);
  return params.toString();
}

export function isPortScanCIDRReport(value: unknown): value is PortScanCIDRReport {
  if (!value || typeof value !== 'object') return false;
  const record = value as Record<string, unknown>;
  return (
    typeof record.task_id === 'string' &&
    typeof record.cidr === 'string' &&
    typeof record.network === 'string' &&
    typeof record.host_count === 'number' &&
    Array.isArray(record.results)
  );
}

export function isPortScanResponse(value: unknown): value is PortScanResponse {
  if (!value || typeof value !== 'object') return false;
  const record = value as Record<string, unknown>;
  return (
    typeof record.ip === 'string' &&
    Array.isArray(record.open_ports) &&
    Array.isArray(record.findings) &&
    typeof record.summary === 'object' &&
    record.summary !== null
  );
}

export function isPortScanReportResponse(value: unknown): value is PortScanReportResponse {
  return isPortScanCIDRReport(value) || isPortScanResponse(value);
}

export function isEnhancedScanResponse(result: PortScanResponse | null | undefined): boolean {
  if (!result) return false;
  return (
    Boolean(result.enhanced) ||
    (result.banners?.length ?? 0) > 0 ||
    (result.fingerprints?.length ?? 0) > 0 ||
    (result.udp_probes?.length ?? 0) > 0
  );
}

export function isHistoryCIDREntry(entry: PortScanHistoryEntry): boolean {
  return Boolean(
    entry.target_cidr?.trim() || entry.task_id?.trim() || isPortScanCIDRReport(entry.response)
  );
}

export function historyCriticalCount(entry: PortScanHistoryEntry): number {
  const response = entry.response;
  if (!response || isPortScanCIDRReport(response)) return 0;
  return response.summary?.critical_count ?? 0;
}

export function historyTargetLabel(entry: PortScanHistoryEntry): string {
  const cidr = entry.target_cidr?.trim();
  if (cidr) return cidr;
  const ip = entry.target_ip?.trim();
  return ip || '-';
}

export function parseContentDispositionFilename(
  header: string | null | undefined,
  fallback: string
): string {
  const match = (header || '').match(/filename="?([^";]+)"?/i);
  const value = match?.[1]?.trim();
  return value || fallback;
}
