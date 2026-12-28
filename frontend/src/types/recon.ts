export type ReconAction =
  | 'dns_bulk'
  | 'dns_query'
  | 'udp_probe'
  | 'tcp_probe'
  | 'icmp_probe'
  | 'smb_probe'
  | 'netbios_probe'
  | 'oxid_probe'
  | 'ms17_probe';

export type ReconResolverMode = 'dns' | 'system';

export interface ReconDNSQueryRequest {
  name: string;
  record_type?: string;
  resolver_mode?: ReconResolverMode;
  server?: string;
  server_port?: number;
  timeout_ms?: number;
}

export interface ReconDNSBulkRequest {
  names: string[];
  record_type?: string;
  resolver_mode?: ReconResolverMode;
  server?: string;
  server_port?: number;
  timeout_ms?: number;
  concurrency?: number;
}

export interface ReconUDPProbeRequest {
  host: string;
  port: number;
  payload_hex?: string;
  payload_text?: string;
  expect_response?: boolean;
  timeout_ms?: number;
  max_bytes?: number;
}

export interface ReconTCPProbeRequest {
  host: string;
  port: number;
  payload_hex?: string;
  payload_text?: string;
  read_response?: boolean;
  timeout_ms?: number;
  max_bytes?: number;
}

export interface ReconICMPProbeRequest {
  host: string;
  timeout_ms?: number;
}

export interface ReconHostPortRequest {
  host: string;
  port?: number;
  timeout_ms?: number;
}

export interface DNSRecord {
  name: string;
  type: string;
  class?: string;
  ttl: number;
  data: string;
  raw_hex?: string;
}

export interface DNSQueryResult {
  action: string;
  backend?: string;
  query: string;
  record_type: string;
  resolver_mode?: ReconResolverMode;
  method?: string;
  server: string;
  server_port: number;
  status: string;
  rcode: number;
  rcode_name: string;
  answers: DNSRecord[];
  addresses?: string[];
  address_count?: number;
  authorities: DNSRecord[];
  additionals: DNSRecord[];
  truncated: boolean;
  duration_ms: number;
  raw_response_hex?: string;
  error_code?: string;
  error_message?: string;
}

export interface DNSBulkItem {
  name: string;
  status: string;
  rcode?: number;
  rcode_name?: string;
  answers?: DNSRecord[];
  addresses?: string[];
  address_count?: number;
  error_code?: string;
  error_message?: string;
  duration_ms?: number;
}

export interface DNSBulkResult {
  action: string;
  backend?: string;
  record_type: string;
  resolver_mode?: ReconResolverMode;
  method?: string;
  server: string;
  server_port: number;
  total: number;
  resolved: number;
  failed: number;
  duration_ms: number;
  results: DNSBulkItem[];
}

export interface TCPProbeResult {
  action?: string;
  backend?: string;
  host?: string;
  port: number;
  status: string;
  reachable: boolean;
  connected: boolean;
  latency_ms: number;
  local_address?: string;
  sent_hex?: string;
  sent_bytes: number;
  read_response: boolean;
  response_hex?: string;
  response_base64?: string;
  response_text?: string;
  response_bytes: number;
  response_truncated: boolean;
  duration_ms: number;
  error_code?: string;
  error_message?: string;
}

export interface ICMPProbeResult {
  action?: string;
  backend?: string;
  host?: string;
  status: string;
  reachable: boolean;
  method?: string;
  output?: string;
  output_truncated: boolean;
  exit_code?: number;
  latency_ms: number;
  duration_ms: number;
  error_code?: string;
  error_message?: string;
}

export interface SMBProbeResult {
  action: string;
  backend?: string;
  host: string;
  port: number;
  status: string;
  smb_version?: string;
  dialect?: string;
  dialect_id?: number;
  smb_status?: number;
  smb_status_hex?: string;
  signing_enabled: boolean;
  signing_required: boolean;
  server_guid?: string;
  capabilities?: number;
  max_transact_size?: number;
  max_read_size?: number;
  max_write_size?: number;
  server_time?: string;
  security_blob_hex?: string;
  request_hex?: string;
  response_hex?: string;
  evidence?: string[];
  duration_ms: number;
  error_code?: string;
  error_message?: string;
}

export interface NetBIOSName {
  name: string;
  suffix: number;
  flags: number;
  group: boolean;
}

export interface NetBIOSProbeResult {
  action: string;
  backend?: string;
  host: string;
  port: number;
  status: string;
  transaction_id?: number;
  flags?: number;
  name_count: number;
  netbios_name?: string;
  workgroup?: string;
  names?: NetBIOSName[];
  mac_address?: string;
  statistics?: number[];
  source_ip?: string;
  request_hex?: string;
  response_hex?: string;
  evidence?: string[];
  duration_ms: number;
  error_code?: string;
  error_message?: string;
}

export interface OXIDBinding {
  protocol?: string;
  network_address?: string;
  port?: number;
  annotation?: string;
  raw_tower?: string;
}

export interface OXIDProbeResult {
  action: string;
  backend?: string;
  host: string;
  port: number;
  status: string;
  endpoint?: string;
  interface_uuid?: string;
  interface_version: string;
  binding_ack_result: number;
  binding_ack_reason?: string;
  server_alive: boolean;
  bindings?: OXIDBinding[];
  security_bindings?: string[];
  request_hex?: string;
  response_hex?: string;
  evidence?: string[];
  duration_ms: number;
  error_code?: string;
  error_message?: string;
}

export interface MS17Frame {
  step: string;
  request_hex?: string;
  response_hex?: string;
  status: number;
  status_hex?: string;
  detail?: string;
}

export interface MS17ProbeResult {
  action: string;
  backend?: string;
  host: string;
  port: number;
  status: string;
  vulnerable?: boolean | null;
  access_denied: boolean;
  nt_status?: number | null;
  nt_status_hex?: string;
  nt_status_name?: string;
  smb1_negotiated: boolean;
  session_setup: boolean;
  tree_connect: boolean;
  pipe_probe_sent: boolean;
  frames?: MS17Frame[];
  request_hex?: string;
  response_hex?: string;
  evidence?: string[];
  duration_ms: number;
  error_code?: string;
  error_message?: string;
}

export type ProcNetMode = 'all' | 'proc' | 'net';

export interface ProcNetRequest {
  mode?: ProcNetMode;
  timeout_ms?: number;
}

export interface ProcessEntry {
  pid: number;
  ppid: number;
  name: string;
  user?: string;
  state?: string;
  command?: string;
  port_count: number;
}

export interface PortEntry {
  id: string;
  protocol: string;
  local_addr: string;
  local_port: number;
  remote_addr?: string;
  remote_port?: number;
  state: string;
  pid: number;
  process?: string;
}

export interface ProcNetSummary {
  process_count: number;
  port_count: number;
  listening_count: number;
  established_count: number;
  correlated_pid_count: number;
}

export interface ProcNetResponse {
  os: string;
  mode: ProcNetMode;
  backend: string;
  duration_ms: number;
  truncated?: boolean;
  warnings?: string[];
  processes: ProcessEntry[];
  ports: PortEntry[];
  summary: ProcNetSummary;
}

export interface ProcNetHistoryEntry {
  id: string;
  site_id: string;
  created_at: string;
  mode: string;
  os_name?: string;
  backend?: string;
  process_count: number;
  port_count: number;
  listening_count: number;
  established_count: number;
  duration_ms: number;
  error_message?: string;
  has_response?: boolean;
  response?: ProcNetResponse;
}
