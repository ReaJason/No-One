export type HttpDownloadStatus =
  | 'queued'
  | 'running'
  | 'completed'
  | 'failed'
  | 'canceling'
  | 'canceled';

export interface HttpDownloadHeader {
  name: string;
  value: string;
}

export interface HttpDownloadRedirect {
  url: string;
  status_code: number;
  location: string;
}

export interface HttpDownloadEvent {
  timestamp: string;
  level: string;
  kind: string;
  message: string;
  data?: Record<string, string>;
}

export interface HttpDownloadRequestSnapshot {
  action: string;
  task_id: string;
  url: string;
  dest_path?: string;
  overwrite: boolean;
  create_parents: boolean;
  headers?: HttpDownloadHeader[];
  follow_redirects: boolean;
  max_redirects: number;
  connect_timeout_ms: number;
  read_timeout_ms: number;
  verify_tls: boolean;
  proxy_url?: string;
  proxy_username?: string;
  proxy_password?: string;
  max_bytes: number;
  expected_sha256?: string;
  resume: boolean;
  restart: boolean;
  resume_etag?: string;
  resume_last_modified?: string;
  expected_total_bytes?: number;
  slice_bytes: number;
  slice_ms: number;
  allowed_roots?: string[];
}

export type HttpDownloadChecksumStatus =
  | 'unconfigured'
  | 'pending'
  | 'verified'
  | 'mismatch'
  | 'not_run';

export interface HttpDownloadTask {
  id: string;
  site_id?: string;
  status: HttpDownloadStatus;
  mode: string;
  request: HttpDownloadRequestSnapshot;
  part_path?: string;
  bytes_downloaded: number;
  total_bytes: number;
  total_bytes_known: boolean;
  next_offset: number;
  slice_completed: boolean;
  can_retry: boolean;
  resume_invalidated: boolean;
  http_status?: number;
  final_url?: string;
  response_headers?: HttpDownloadHeader[];
  redirects?: HttpDownloadRedirect[];
  accept_ranges: boolean;
  etag?: string;
  last_modified?: string;
  sha256?: string;
  checksum_verified: boolean;
  checksum_status?: HttpDownloadChecksumStatus;
  error_code?: string;
  error_message?: string;
  events?: HttpDownloadEvent[];
  speed_bytes_per_sec: number;
  created_at: string;
  started_at?: string;
  finished_at?: string;
  updated_at: string;
  retry_count: number;
  deleted?: boolean;
}

export interface HttpDownloadSummary {
  total: number;
  active: number;
  queued: number;
  running: number;
  completed: number;
  failed: number;
  canceled: number;
  canceling: number;
  interrupted: number;
}

export interface HttpDownloadListResponse {
  tasks: HttpDownloadTask[];
  summary: HttpDownloadSummary;
  total: number;
  limit: number;
  offset: number;
}

export interface HttpDownloadProbeResult {
  url: string;
  final_url: string;
  status_code: number;
  headers?: HttpDownloadHeader[];
  redirects?: HttpDownloadRedirect[];
  content_length: number;
  accept_ranges: boolean;
  etag?: string;
  last_modified?: string;
  filename_hint?: string;
  duration_ms: number;
  error_code?: string;
  error_message?: string;
  events?: HttpDownloadEvent[];
  response_headers?: HttpDownloadHeader[];
}

export type HttpDownloadArgValue = string | number | boolean;

export type HttpDownloadArgs = Record<string, HttpDownloadArgValue>;

export interface HttpDownloadRetryRequest {
  restart?: boolean;
  max_bytes?: number;
}

export interface HttpDownloadListParams {
  status?: string;
  limit?: number;
  offset?: number;
}

export type HttpRepeaterMethod = 'GET' | 'POST' | 'PUT' | 'DELETE' | 'PATCH' | 'HEAD' | 'OPTIONS';

export type HttpRepeaterBodyType = 'none' | 'json' | 'form_data' | 'urlencoded' | 'raw' | 'xml';

export type HttpRepeaterAuthType = 'none' | 'basic' | 'bearer' | 'api_key';

export interface HttpRepeaterKeyValue {
  id?: string;
  key: string;
  value: string;
  enabled: boolean;
}

export interface HttpRepeaterFormDataItem {
  id?: string;
  key: string;
  type: 'text' | 'file';
  value?: string;
  file_name?: string;
  content_type?: string;
  content_base64?: string;
  file_size?: number;
  enabled: boolean;
}

export interface HttpRepeaterAuthConfig {
  type: HttpRepeaterAuthType;
  username?: string;
  password?: string;
  token?: string;
  key?: string;
  value?: string;
  in?: 'header' | 'query';
}

export interface HttpRepeaterSendRequest {
  method: HttpRepeaterMethod;
  url: string;
  query_params?: Array<{ key: string; value: string; enabled: boolean }>;
  headers?: Array<{ key: string; value: string; enabled: boolean }>;
  body_type?: HttpRepeaterBodyType;
  body_text?: string;
  form_data?: Array<{
    key: string;
    type: 'text' | 'file';
    value?: string;
    file_name?: string;
    content_type?: string;
    content_base64?: string;
    enabled: boolean;
  }>;
  urlencoded?: Array<{ key: string; value: string; enabled: boolean }>;
  auth?: HttpRepeaterAuthConfig;
  timeout_ms?: number;
  follow_redirects?: boolean;
  insecure_tls?: boolean;
  max_body_bytes?: number;
}

export interface HttpRepeaterHeaderEntry {
  key: string;
  value: string;
}

export interface HttpRepeaterSendResponse {
  method: string;
  url: string;
  final_url: string;
  status_code: number;
  status_text: string;
  protocol: string;
  headers: HttpRepeaterHeaderEntry[];
  content_type: string;
  body_text: string;
  body_base64?: string;
  body_hex?: string;
  is_binary: boolean;
  body_size: number;
  truncated?: boolean;
  duration_ms: number;
  backend: string;
  raw_request: string;
  raw_response: string;
  decoded_raw_response?: string;
  decompressed?: boolean;
}

export interface HttpRepeaterPreviewResponse {
  method: string;
  url: string;
  raw_request: string;
}

export interface HttpRepeaterHistoryRecord {
  id: string;
  site_id: string;
  created_at: string;
  method: HttpRepeaterMethod;
  url: string;
  status_code?: number;
  status_text?: string;
  duration_ms?: number;
  body_size?: number;
  error_code?: string;
  error_message?: string;
  draft: unknown;
  has_response?: boolean;
  response?: HttpRepeaterSendResponse;
}
