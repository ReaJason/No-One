export type RiskPortLevel = 'critical' | 'high' | 'medium' | 'info';

export interface RiskPortSpec {
  port: number;
  service: string;
  category: string;
  risk_level: Exclude<RiskPortLevel, 'info'>;
}

export interface RiskPortPreset {
  id: string;
  name: string;
  description?: string;
  risk_level: Exclude<RiskPortLevel, 'info'>;
  ports: number[];
  builtin: boolean;
  sort_order: number;
  created_at?: string;
  updated_at?: string;
}

export interface PortScanPresetInput {
  name: string;
  description?: string;
  risk_level: Exclude<RiskPortLevel, 'info'>;
  ports?: number[];
  ports_expr?: string;
}

export interface PortScanCatalogResponse {
  ports: RiskPortSpec[];
  presets: RiskPortPreset[];
  default_ip: string;
  default_timeout: number;
  max_ports: number;
}

export interface PortScanRequest {
  ip?: string;
  ports?: number[];
  ports_expr?: string;
  include_common_risk_ports?: boolean;
  timeout_ms?: number;
  concurrency?: number;
  grab_banners?: boolean;
  fingerprint?: boolean;
  banner_timeout_ms?: number;
  banner_max_bytes?: number;
  udp_probe_ports?: number[];
  udp_payload_hex?: string;
  udp_payload_text?: string;
  udp_timeout_ms?: number;
  udp_max_bytes?: number;
  enhanced_budget_ms?: number;
}

export interface PortScanCIDRRequest extends Omit<PortScanRequest, 'ip'> {
  cidr: string;
}

export interface BannerCapture {
  port: number;
  banner: string;
  raw_hex?: string;
  bytes_read: number;
  duration_ms: number;
  error_code?: string;
  error_message?: string;
}

export interface ServiceFingerprint {
  port: number;
  service: string;
  product?: string;
  version?: string;
  confidence: string;
  evidence?: string[];
}

export interface UDPProbeResult {
  action?: string;
  backend?: string;
  host?: string;
  port: number;
  status: string;
  expect_response?: boolean;
  response_received?: boolean;
  sent_hex?: string;
  sent_bytes: number;
  response_hex?: string;
  response_base64?: string;
  response_text?: string;
  response_bytes: number;
  source?: string;
  service?: string;
  duration_ms: number;
  error_code?: string;
  error_message?: string;
}

export interface PortScanFinding {
  port: number;
  service: string;
  category: string;
  risk_level: RiskPortLevel;
  common_risk: boolean;
}

export interface PortScanSummary {
  total_requested: number;
  checked_count: number;
  open_count: number;
  critical_count: number;
  high_count: number;
  medium_count: number;
  info_count: number;
  banner_count?: number;
  fingerprint_count?: number;
  udp_probe_count?: number;
  udp_responded_count?: number;
}

export interface PortScanResponse {
  ip: string;
  open_ports: number[];
  findings: PortScanFinding[];
  summary: PortScanSummary;
  backend: string;
  duration_ms: number;
  truncated?: boolean;
  enhanced?: boolean;
  banners?: BannerCapture[];
  fingerprints?: ServiceFingerprint[];
  udp_probes?: UDPProbeResult[];
  responded_udp_ports?: number[];
}

export type PortScanCIDRStatus =
  | 'queued'
  | 'running'
  | 'completed'
  | 'failed'
  | 'cancelled'
  | 'interrupted';

export interface PortScanCIDRHostResult {
  host: string;
  status: string;
  open_ports?: number[];
  open_count: number;
  checked_count: number;
  backend?: string;
  duration_ms: number;
  enhanced?: boolean;
  banner_count?: number;
  fingerprint_count?: number;
  udp_probe_count?: number;
  udp_responded_count?: number;
  error_code?: string;
  error_message?: string;
  response?: PortScanResponse;
}

export interface PortScanCIDRReport {
  task_id: string;
  cidr: string;
  network: string;
  host_count: number;
  completed_hosts: number;
  failed_hosts: number;
  open_host_count: number;
  open_port_count: number;
  checked_ports: number;
  duration_ms: number;
  enhanced: boolean;
  banner_count: number;
  fingerprint_count: number;
  udp_probe_count: number;
  udp_responded_count: number;
  results: PortScanCIDRHostResult[];
}

export interface PortScanCIDRTask {
  id: string;
  site_id: string;
  created_at: string;
  updated_at: string;
  finished_at?: string;
  status: PortScanCIDRStatus;
  cidr: string;
  network?: string;
  host_count: number;
  completed_hosts: number;
  total_ports: number;
  checked_ports: number;
  open_host_count: number;
  open_port_count: number;
  request?: PortScanCIDRRequest;
  results?: PortScanCIDRHostResult[];
  error_message?: string;
  history_entry_id?: string;
}

export type PortScanReportResponse = PortScanResponse | PortScanCIDRReport;

export type PortScanExportFormat = 'json' | 'csv' | 'html';

export interface PortScanHistoryExportResult {
  filename: string;
  count: number;
  format: PortScanExportFormat;
  status: 'saved' | 'canceled';
  path?: string;
}

export interface PortScanHistoryEntry {
  id: string;
  site_id: string;
  created_at: string;
  target_ip: string;
  target_cidr?: string;
  task_id?: string;
  ports_expr?: string;
  include_common: boolean;
  timeout_ms?: number;
  concurrency?: number;
  open_count: number;
  checked_count: number;
  duration_ms: number;
  enhanced?: boolean;
  banner_count?: number;
  fingerprint_count?: number;
  udp_probe_count?: number;
  udp_responded_count?: number;
  error_message?: string;
  has_response?: boolean;
  response?: PortScanReportResponse;
}

export interface PortScanHistoryFilter {
  limit?: number;
  offset?: number;
  query?: string;
  status?: string;
  mode?: string;
  task_id?: string;
  from?: string;
  to?: string;
  include_response?: 'all' | 'latest' | 'none';
}
