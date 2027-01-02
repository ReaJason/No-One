import type {
  Site,
  SiteShareConflictPolicy,
  SiteShareLinkItem,
  SiteSharePayloadPreview,
  SiteShareProxyMode,
} from './site.ts';
import type { CommandIdentity, CommandPrivilege } from './privilege.ts';

export type RuntimeType = 'java' | 'php' | 'dotnet' | 'nodejs' | 'asp';

export interface MCPToolInfo {
  name: string;
  description: string;
  category?: string;
  required_scope?: string;
}

export interface MCPNetworkSettings {
  listen_addr: string;
  auto_start: boolean;
  allow_container_hosts: boolean;
  allowed_hosts: string[];
  allowed_origins: string[];
  allow_non_loopback_bind: boolean;
}

export interface MCPStatus {
  running: boolean;
  address: string;
  url: string;
  configured_addr?: string;
  network_settings?: MCPNetworkSettings;
  tools?: MCPToolInfo[];
}

export interface MCPKeyConfig {
  configured: boolean;
  token?: string;
  status: 'active' | 'disabled';
  created_at?: string;
  rotated_at?: string | null;
  last_used_at?: string | null;
}

export interface IssuedMCPKey {
  key: MCPKeyConfig;
  token: string;
}

export type MCPGrantMode = 'site_policy' | 'token_direct';
export type MCPSiteScope = 'all' | 'groups' | 'sites';

export interface MCPTokenRecord {
  id: string;
  name: string;
  parent_token_id?: string | null;
  is_primary: boolean;
  token?: string;
  status: 'active' | 'disabled';
  grant_mode: MCPGrantMode;
  site_scope: MCPSiteScope;
  allowed_group_ids: string[];
  allowed_site_ids: string[];
  control_scopes: string[];
  plugin_scopes: string[];
  allowed_roots: string[];
  default_group_id?: string;
  auto_bind_created_sites: boolean;
  expires_at?: string | null;
  created_at: string;
  rotated_at?: string | null;
  last_used_at?: string | null;
}

export interface CreateMCPTokenPayload {
  name: string;
  grant_mode?: MCPGrantMode;
  site_scope?: MCPSiteScope;
  allowed_group_ids?: string[];
  allowed_site_ids?: string[];
  control_scopes?: string[];
  plugin_scopes?: string[];
  allowed_roots?: string[];
  default_group_id?: string;
  auto_bind_created_sites?: boolean;
  expires_at?: string | null;
}

export interface UpdateMCPTokenPayload {
  name?: string;
  status?: 'active' | 'disabled';
  grant_mode?: MCPGrantMode;
  site_scope?: MCPSiteScope;
  allowed_group_ids?: string[];
  allowed_site_ids?: string[];
  control_scopes?: string[];
  plugin_scopes?: string[];
  allowed_roots?: string[];
  default_group_id?: string;
  auto_bind_created_sites?: boolean;
  expires_at?: string | null;
  clear_expires_at?: boolean;
}

export interface MCPSitePermission {
  site_id: string;
  scopes: string[];
  allowed_roots: string[];
  expires_at?: string | null;
  updated_at?: string;
}

export interface WorkspaceInfo {
  workspace_dir: string;
  db_path: string;
  downloads_dir: string;
  user_version: number;
  mcp_status: MCPStatus;
  desktop_mode?: boolean;
  native_save_dialog?: boolean;
  native_clipboard?: boolean;
  native_notifications?: boolean;
  open_site_windows?: string[];
  api_url?: string;
  dev_url?: string;
  dev_mode?: boolean;
  dev_browser_entry?: boolean;
  authenticated?: boolean;
  app_version?: string;
  git_commit?: string;
  prerelease?: boolean;
  released?: boolean;
}

export type UpdateChannel = 'stable' | 'preview';

export interface UpdateInstallTarget {
  os: string;
  arch: string;
  surface: string;
  bundled_jre: boolean;
  executable_path?: string;
  target_path?: string;
  managed_by?: string;
  managed_upgrade_command?: string;
  can_self_update: boolean;
  self_update_disabled_reason?: string;
}

export interface UpdateReleaseNoteEntry {
  version: string;
  tag?: string;
  published_at?: string;
  url?: string;
  notes: string;
}

export interface UpdateCheckResult {
  checked_at: string;
  channel: UpdateChannel;
  current_version: string;
  latest_version?: string;
  latest_tag?: string;
  prerelease: boolean;
  update_available: boolean;
  release_url?: string;
  published_at?: string;
  notes?: string;
  changelog_entries?: UpdateReleaseNoteEntry[];
  total_releases?: number;
  asset_name?: string;
  asset_url?: string;
  asset_sha256?: string;
  signature_checked: boolean;
  signed: boolean;
  no_release?: boolean;
}

export interface UpdateProgress {
  phase: string;
  version?: string;
  notes?: string;
  percent?: number;
  downloaded_bytes?: number;
  total_bytes?: number;
  error?: string;
  manual?: boolean;
}

export interface UpdateStatus {
  current_version: string;
  git_commit?: string;
  prerelease: boolean;
  released: boolean;
  channel: UpdateChannel;
  auto_check: boolean;
  public_key_configured: boolean;
  target: UpdateInstallTarget;
  last_check?: UpdateCheckResult;
  progress: UpdateProgress;
}

export interface UpdateInstallResult {
  installed_version: string;
  asset_name: string;
  target_path: string;
  staged_after_exit: boolean;
  restart_required: boolean;
}

export interface DevBrowserSessionResult {
  token: string;
  api_url: string;
  dev_url: string;
  workspace_dir: string;
  session_mode: 'dev_browser';
}

export type CmdExecEncoding =
  | 'auto'
  | 'utf-8'
  | 'gbk'
  | 'gb18030'
  | 'big5'
  | 'shift_jis'
  | 'euc-kr'
  | 'utf-16le'
  | 'windows-1252';

export type CmdExecBackend =
  | 'auto'
  | 'process_builder'
  | 'fork_and_exec'
  | 'jna'
  | 'ffm'
  | 'native_helper';

export interface CmdExecRequest {
  cmd: string;
  cwd?: string;
  shell?: 'auto' | 'sh' | 'bash' | 'cmd' | 'powershell';
  shell_path?: string;
  command_template?: string;
  encoding?: CmdExecEncoding;
  backend?: CmdExecBackend;
  timeout_ms?: number;
  identity?: CommandIdentity;
}

export interface CmdExecResponse {
  exit_code: number;
  stdout: string;
  stderr: string;
  cwd: string;
  shell?: string;
  backend: string;
  fallback_reason?: string;
  encoding?: string;
  duration_ms: number;
  truncated: boolean;
  timed_out?: boolean;
  privilege?: CommandPrivilege;
}

export interface CmdExecHistoryEntry {
  id: string;
  site_id: string;
  created_at: string;
  cmd: string;
  cwd_before: string;
  cwd_after?: string;
  shell?: string;
  encoding?: string;
  exit_code?: number;
  stdout?: string;
  stderr?: string;
  backend?: string;
  fallback_reason?: string;
  duration_ms?: number;
  truncated?: boolean;
  timed_out?: boolean;
  error_message?: string;
  privilege?: CommandPrivilege;
}

export interface PTYOpenParams {
  cols?: number;
  rows?: number;
  shell?: string;
  cwd?: string;
  term?: string;
  allow_pipe_fallback?: boolean;
}

export interface PTYResizeRequest {
  cols: number;
  rows: number;
}

export type PTYMessageType =
  | 'ready'
  | 'input'
  | 'output'
  | 'resize'
  | 'signal'
  | 'exit'
  | 'error'
  | 'close'
  | 'ping'
  | 'pong';

export interface PTYMessage {
  type: PTYMessageType;
  pty_id?: string;
  data?: string;
  data_b64?: string;
  cols?: number;
  rows?: number;
  signal?: number;
  signal_name?: string;
  exit_code?: number;
  pty_mode?: string;
  pid?: number;
  shell?: string;
  error_code?: string;
  error?: string;
}

export interface OpenWindowResult {
  mode: 'desktop' | 'browser';
  site_id: string;
  url: string;
  focused_existing: boolean;
}

export interface WindowsStatus {
  desktop_mode: boolean;
  open_site_ids: string[];
}

export type DesktopNotificationStatus = 'delivered' | 'denied' | 'unsupported';

export interface DesktopNotificationResult {
  delivered: boolean;
  status: DesktopNotificationStatus;
}

export interface SiteWindowCloseGuardInput {
  dirty: boolean;
  title?: string;
  detail?: string;
  keep_label?: string;
  discard_label?: string;
}

export interface ActivityAuthScope {
  required_scope?: string;
  scopes?: string[];
  allowed_roots?: string[];
  expires_at?: string;
  expired?: boolean;
}

export interface ActivityDetails {
  summary?: string;
  params?: Record<string, unknown>;
  target_path?: string;
  auth_scope?: ActivityAuthScope;
  result?: Record<string, unknown>;
  high_risk?: boolean;
}

export interface ActivityEntry {
  id: string;
  created_at: string;
  actor_type: 'admin' | 'mcp';
  client_id?: string;
  request_id: string;
  action: string;
  target_site_id?: string;
  target_path?: string;
  decision: 'allow' | 'deny';
  result_code: string;
  details?: ActivityDetails;
}

export type ActivityExportFormat = 'json' | 'csv';

export interface ActivityListParams {
  limit?: number;
  page?: number;
  page_size?: number;
  offset?: number;
  actor?: string;
  site_id?: string;
  decision?: string;
  action?: string;
  request_id?: string;
  q?: string;
  high_risk?: boolean;
  from?: string;
  to?: string;
}

export type ActivityFilterParams = Omit<
  ActivityListParams,
  'limit' | 'page' | 'page_size' | 'offset'
>;

export interface ActivityListResponse {
  items: ActivityEntry[];
  total: number;
  page: number;
  page_size: number;
  offset?: number;
  has_more: boolean;
  actions?: string[];
}

export interface ActivityExportResult {
  filename: string;
  path?: string;
  count: number;
  truncated: boolean;
  status: 'saved' | 'canceled';
}

export interface ExportResult {
  path: string;
  size_bytes: number;
  notice: string;
}

export interface CreateSiteShareLinksResponse {
  items: SiteShareLinkItem[];
  links: string[];
  text: string;
}

export interface ConflictSiteSummary {
  id: string;
  name: string;
  group_id: string;
  archived: boolean;
  same_credential: boolean;
}

export interface ParsedSiteShareItem {
  index: number;
  raw_link: string;
  valid: boolean;
  error_code?: string;
  error_message?: string;
  payload?: SiteSharePayloadPreview;
  has_proxy: boolean;
  is_loopback_proxy: boolean;
  clears_site_proxy?: boolean;
  traffic_profile_name?: string;
  contract_hash?: string;
  matched_local_profile_id?: string;
  conflict_site?: ConflictSiteSummary;
}

export interface ParseSiteShareLinksResponse {
  items: ParsedSiteShareItem[];
  total_count: number;
  valid_count: number;
  invalid_count: number;
  conflict_count: number;
  loopback_proxy_count: number;
  group_path_count: number;
}

export interface ImportSiteShareInput {
  raw_text?: string;
  links?: string[];
  group_id?: string;
  preserve_group_path?: boolean;
  conflict_policy?: SiteShareConflictPolicy;
  proxy_mode?: SiteShareProxyMode;
  override_proxy_url?: string;
  name_override?: string;
}

export interface ImportedSiteShareItem {
  index: number;
  action: 'created' | 'updated' | 'skipped';
  site: Site;
  site_proxy_cleared?: boolean;
}

export interface ImportSiteShareResponse {
  created: Site[];
  updated: Site[];
  skipped: Site[];
  items: ImportedSiteShareItem[];
  site_proxy_cleared?: boolean;
}

export interface TunnelSettings {
  default_connect_timeout_ms: number;
  default_idle_timeout_ms: number;
  max_hop_depth: number;
  global_max_streams: number;
  auto_upgrade_site_proxy: boolean;
  drain_timeout_ms: number;
  allowed_listen_hosts?: string[];
}

export type TunnelPolicyMode = 'allow_all' | 'allowlist' | 'denylist';

export interface TunnelPolicyRule {
  action: 'allow' | 'deny';
  target: string;
  ports?: string;
  note?: string;
}

export interface TunnelProxyInput {
  name: string;
  outlet_site_id: string;
  listen_host: string;
  listen_port: number;
  auto_start: boolean;
  connect_timeout_ms: number;
  idle_timeout_ms: number;
  max_concurrent_streams: number;
  proxy_username?: string;
  proxy_password?: string;
  generate_auth?: boolean;
}

export interface TunnelProxyConfig extends TunnelProxyInput {
  id: string;
  bound_port?: number;
  listen_addr?: string;
  socks5_url?: string;
  http_proxy_url?: string;
  owner_token_id?: string;
  running: boolean;
  active_streams?: number;
  total_dials?: number;
  failed_dials?: number;
  bytes_in?: number;
  bytes_out?: number;
  last_error?: string;
  created_at?: string;
  updated_at?: string;
}

export interface ReverseTunnelInput {
  name: string;
  site_id: string;
  remote_bind_host: string;
  remote_bind_port: number;
  local_target_host: string;
  local_target_port: number;
  enabled?: boolean;
}

export interface ReverseTunnelStatus {
  id: string;
  site_id: string;
  name: string;
  remote_bind_host: string;
  remote_bind_port: number;
  bound_port: number;
  local_target_host: string;
  local_target_port: number;
  running: boolean;
  active_conns: number;
  total_conns: number;
  bytes_in: number;
  bytes_out: number;
  last_error: string;
  started_at?: string;
}

export interface TunnelSiteMetric {
  site_id: string;
  site_name?: string;
  active_streams: number;
  total_dials: number;
  failed_dials: number;
  bytes_in: number;
  bytes_out: number;
  p50_first_byte_ms?: number;
  p95_first_byte_ms?: number;
  cipher_suite?: number;
  carrier_mode?: string;
}

export interface TunnelProxyMetric {
  proxy_id: string;
  proxy_name?: string;
  outlet_site_id?: string;
  running?: boolean;
  active_streams: number;
  total_dials: number;
  failed_dials: number;
  bytes_in: number;
  bytes_out: number;
  p50_first_byte_ms?: number;
  p95_first_byte_ms?: number;
  cipher_suite?: number;
  carrier_mode?: string;
}

export interface TunnelMetricsSnapshot {
  captured_at?: string;
  by_site: TunnelSiteMetric[];
  by_proxy: TunnelProxyMetric[];
}

export interface OpsecOperation {
  id: string;
  title: string;
  warning: string;
  no_opsec: boolean;
}

export interface OpsecStatus {
  enabled: boolean;
  policy_version: number;
  operations: OpsecOperation[];
}
