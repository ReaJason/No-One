import type {
  CmdExecBackend,
  CmdExecEncoding,
  RuntimeType,
  TunnelPolicyMode,
  TunnelPolicyRule,
} from './core.ts';
import type { TrafficProfile } from './traffic.ts';
import type { RelayPipelineSpec } from './relay.ts';
import type { SiteDatabasePreferences } from './database.ts';
import type {
  ChecksumAlgorithm,
  RemoteStagingMode,
  TransferConflictPolicy,
  TransferTransportMode,
} from './fs.ts';
import type { JavaGenOptions, JavaGenProbeResult } from './java.ts';
import type { DotNetGenOptions, DotNetTargetVersion } from './dotnet.ts';

export const DEFAULT_GROUP_ID = 'default';

export interface SiteGroup {
  id: string;
  name: string;
  parent_id?: string | null;
  sort_order: number;
  is_default: boolean;
  created_at: string;
  site_count: number;
}

export interface EndpointCapabilities {
  status: string;
  boot_instance_id?: string;
  runtime: {
    language: string;
    version: string;
    container?: string;
    os?: string;
    arch?: string;
    work_dir?: string;
    path_sep?: string;
    worker_model?: string;
    reactive?: boolean;
  };
  capabilities: {
    memory_resident: boolean;
    local_cache_store: string;
    websocket_upgrade: boolean;
    http2_trailers: boolean;
    chunked_streaming: boolean;
    reverse_outbound?: boolean;
    stream_staged?: boolean;
    host_track?: string;
  };
  limits?: {
    max_payload_bytes: number;
    max_cache_bytes: number;
    max_cached_plugins: number;
  };
  cached_plugins?: string[];
  builtin_apis?: string[];
}

export interface SiteHostOS {
  os_family?: string;
  os_name?: string;
  os_version?: string;
  kernel_version?: string;
  arch?: string;
  is_container?: boolean;
  container_runtime?: string;
  k8s_detected?: boolean;
}

export interface SiteRuntimeInfo {
  version?: string;
  container?: string;
  sapi_or_host?: string;
}

export type ScriptTargetTier =
  | 'java5_baseline'
  | 'jdk8_modern'
  | 'net35_baseline'
  | 'net45_iis_ws'
  | 'net8_modern'
  | 'node_modern'
  | 'php_openssl'
  | 'stateless_fallback';

export type SiteProxyMode = 'direct' | 'external_proxy' | 'site_proxy';

export interface Site {
  id: string;
  group_id: string;
  group_name?: string;
  name: string;
  runtime: RuntimeType;
  endpoint: string;
  proxy_mode?: SiteProxyMode;
  proxy_url?: string;
  proxy_site_id?: string;
  proxy_chain_depth?: number;
  proxy_chain_ids?: string[];
  proxy_has_auth?: boolean;
  proxy_display?: string;
  tls_verify: boolean;
  ca_cert_pem?: string;
  tls_fingerprint?: string;
  tls_ja3?: string;
  effective_tls_fingerprint?: string;
  effective_tls_ja3_hash?: string;
  custom_header_names?: string[];
  custom_headers?: Record<string, string>;
  custom_query_param_names?: string[];
  custom_query_params?: Record<string, string>;
  psk_hex?: string;
  traffic_profile?: TrafficProfile;
  traffic_profile_id?: string;
  traffic_profile_hash?: string;
  relay_pipeline_id?: string;
  relay_pipeline?: RelayPipelineSpec;
  relay_vars?: Record<string, string>;
  pending_hash?: string;
  deployed_traffic_hash?: string;
  credential_ref: string;
  credential_bound: boolean;
  site_base_id_hex?: string;
  mount_type?: string;
  capabilities?: EndpointCapabilities;
  preferred_stream_mode?: string;
  active_transport?: string;
  candidate_transports?: string[];
  lifecycle_status?: string;
  last_connected_at?: string;
  last_error?: string;
  created_at: string;
  archived_at?: string;
  protocol: 'none' | 'http' | 'https' | 'ws' | 'wss' | 'dubbo';
  tls_mode:
    | 'none'
    | 'http'
    | 'https_insecure'
    | 'https_custom_ca'
    | 'https_strict'
    | 'ws'
    | 'wss_insecure'
    | 'wss_custom_ca'
    | 'wss_strict'
    | 'dubbo';
  status: 'pending_deploy' | 'connected' | 'offline' | 'archived' | 'credential_unbound';
  latest_snapshot_at?: string;
  latest_run_status?: string;
  latest_run_error?: string;
  snapshot_count: number;
  host_os?: SiteHostOS;
  runtime_info?: SiteRuntimeInfo;
}

export interface ScriptProfile {
  id: string;
  label: string;
  filename: string;
}

export interface ScriptArtifact {
  filename: string;
  content_type: string;
  encoding: 'utf8' | 'base64';
  content: string;
  sha256: string;
}

export interface ConnectionPatch {
  suggested_headers?: Record<string, string>;
  suggested_query_params?: Record<string, string>;
}

export interface GeneratedScript {
  runtime: RuntimeType;
  profile?: string;
  filename: string;
  content_type: string;
  content: string;
  deploy_guide: string;
  rollback_guide: string;
  sha256: string;
  connector_sha256?: string;
  artifacts?: ScriptArtifact[];
  connection_patch?: ConnectionPatch;
  traffic_profile?: TrafficProfile;
  traffic_profile_id?: string;
  traffic_profile_hash?: string;
  relay_pipeline_id?: string;
  relay_pipeline?: RelayPipelineSpec;
  relay_vars?: Record<string, string>;
  probe?: JavaGenProbeResult;
  available_profiles?: ScriptProfile[];
  target_tier?: ScriptTargetTier;
  preferred_cipher_suite?: number;
}

export interface CollectionRun {
  id: string;
  site_id: string;
  client_id: string;
  idempotency_key?: string;
  status: 'running' | 'succeeded' | 'failed' | 'interrupted';
  started_at: string;
  finished_at?: string;
  error_code?: string;
  error_detail?: string;
}

export interface Snapshot {
  run_id: string;
  site_id: string;
  observed_at: string;
  received_at: string;
  schema_version: string;
  collector_version: string;
  runtime: string;
  summary_text: string;
  body_json?: string;
}

export interface ConnectResult {
  site: Site;
  runtime_reported: string;
  rtt_ms?: number;
  auto_collected: boolean;
  initial_snapshot?: Snapshot;
  auto_collect_error?: string;
}

export interface CheckConnectionResult {
  ok: boolean;
  runtime_reported: string;
  rtt_ms?: number;
  site: Site;
}

export interface DraftScriptPreview {
  draft_id: string;
  script: GeneratedScript;
  matched_site_id?: string;
  matched_site_name?: string;
  matched_traffic_profile_id?: string;
  matched_traffic_profile_hash?: string;
}

export interface GeneratorHistoryEntry {
  id: string;
  created_at: string;
  runtime: RuntimeType;
  mode: 'builtin' | 'javagen' | 'dotnetgen';
  profile_id?: string;
  traffic_profile_id?: string;
  traffic_profile_name?: string;
  traffic_profile_hash?: string;
  filename: string;
  sha256: string;
  byte_size: number;
  java_options?: JavaGenOptions;
  dotnet_options?: DotNetGenOptions;
  script: GeneratedScript;
}

export interface GeneratorHistoryAppendInput {
  runtime: RuntimeType;
  mode: 'builtin' | 'javagen' | 'dotnetgen';
  profile_id?: string;
  traffic_profile_id?: string;
  traffic_profile_name?: string;
  traffic_profile_hash?: string;
  filename: string;
  sha256: string;
  byte_size: number;
  java_options?: JavaGenOptions;
  dotnet_options?: DotNetGenOptions;
  script: GeneratedScript;
}

export interface GeneratorSessionSnapshot {
  selectedProfileId: string;
  runtime: RuntimeType;
  scriptProfile: string;
  dotnetTargetVersion?: DotNetTargetVersion;
  dotnetGenMode: 'builtin' | 'advanced';
  dotnetOpts: DotNetGenOptions;
  javaGenMode: 'builtin' | 'advanced';
  javaOpts: JavaGenOptions;
  script: GeneratedScript | null;
  generatedBuiltinKey: string | null;
  generatedJavaOptsKey: string | null;
  generatedDotNetOptsKey: string | null;
  draftState: { id: string; profileKey: string } | null;
  activeHistoryId: string | null;
  outputTab?: 'result' | 'history';
  appliedProfileJumpNonce: number;
}

export interface DraftConnectionResult {
  ok: boolean;
  runtime_reported: string;
  rtt_ms: number;
  runtime_match: boolean;
  probe_token?: string;
}

export interface CreateSiteInput {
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
  relay_pipeline_id?: string;
  relay_pipeline?: RelayPipelineSpec;
  relay_vars?: Record<string, string>;
  draft_id?: string;
  probe_token?: string;
}

export type SiteTab =
  | 'diagnostics'
  | 'files'
  | 'terminal'
  | 'portscan'
  | 'recon'
  | 'procnet'
  | 'http_repeater'
  | 'container'
  | 'dotnet_exec'
  | 'java_exec'
  | 'java_inspector'
  | 'plugins'
  | 'database';

export type DiagnosticsDetailTab = 'props' | 'env' | 'caps' | 'linux_audit' | 'raw';

export interface SiteDiagnosticsPreferences {
  active_tab?: DiagnosticsDetailTab;
}

export interface SiteTransferPreferences {
  enabled?: boolean;
  chunk_size_kib?: number;
  random_chunk_size?: boolean;
  min_chunk_size_kib?: number;
  max_chunk_size_kib?: number;
  delay_enabled?: boolean;
  min_delay_ms?: number;
  max_delay_ms?: number;
  transport_mode?: TransferTransportMode;
  max_rate_kibps?: number;
  max_concurrent_transfers?: number;
  checksum_algorithm?: ChecksumAlgorithm;
  verify_per_chunk?: boolean;
  separate_hash_threshold_mib?: number;
  chunk_max_retries?: number;
  chunk_timeout_sec?: number;
  retry_backoff_base_ms?: number;
  retry_backoff_max_ms?: number;
  retry_backoff_jitter?: boolean;
  adaptive_chunk_downgrade?: boolean;
  pin_upload_endpoint?: boolean;
  node_affinity_retries?: number;
  remote_staging_mode?: RemoteStagingMode;
  remote_temp_dir?: string;
  direct_transfer_threshold_kib?: number;
  conflict_policy?: TransferConflictPolicy;
  persist_part_on_restart?: boolean;
  preserve_mtime?: boolean;
}

export interface SiteFilesPreferences {
  tree_open?: boolean;
  sort_by?: 'name' | 'size' | 'mtime';
  order?: 'asc' | 'desc';
  page_size?: number;
  read_mode?: 'bytes' | 'lines';
  bytes_chunk_limit?: number;
  lines_chunk_limit?: number;
  transfer?: SiteTransferPreferences;
}

export interface SiteTerminalPreferences {
  shell?: 'auto' | 'sh' | 'bash' | 'cmd' | 'powershell';
  shell_path?: string;
  command_template?: string;
  encoding?: CmdExecEncoding;
  backend?: CmdExecBackend;
  timeout_ms?: number;
  wrap_lines?: boolean;
  cwd?: string;
}

export interface SitePortScanPreferences {
  target_ip?: string;
  include_common?: boolean;
  ports_expr?: string;
  timeout_ms?: number;
  concurrency?: number;
}

export interface SiteProcNetPreferences {
  view_layout?: 'split' | 'proc' | 'port';
  split_ratio?: number;
  inspector_height?: number;
  proc_sort_key?: 'risk' | 'pid' | 'name' | 'user' | 'ports';
  proc_sort_dir?: 'asc' | 'desc';
  port_sort_key?: 'default' | 'protocol' | 'local' | 'remote' | 'state' | 'pid';
  port_sort_dir?: 'asc' | 'desc';
  only_with_ports?: boolean;
  only_anomalous?: boolean;
  port_state_filter?: 'all' | 'LISTEN' | 'ESTABLISHED';
  only_unknown_pid_ports?: boolean;
  compare_with_previous?: boolean;
  diff_only_changes?: boolean;
}

export interface SiteHTTPRepeaterPreferences {
  timeout_ms?: number;
  follow_redirects?: boolean;
  insecure_tls?: boolean;
  history_open?: boolean;
  req_tab?: 'params' | 'headers' | 'body' | 'auth' | 'raw';
  resp_tab?: 'body' | 'headers' | 'raw';
}

export interface SiteConnectionPreferences {
  operation_urls?: string[];
  upload_urls?: string[];
  strategy?: 'random' | 'round_robin';
  payload_split_bytes?: number;
}

export interface SiteWorkspacePreferences {
  site_id?: string;
  diagnostics?: SiteDiagnosticsPreferences;
  files?: SiteFilesPreferences;
  terminal?: SiteTerminalPreferences;
  portscan?: SitePortScanPreferences;
  procnet?: SiteProcNetPreferences;
  http_repeater?: SiteHTTPRepeaterPreferences;
  database?: SiteDatabasePreferences;
  connection?: SiteConnectionPreferences;
  updated_at?: string;
}

export interface SiteCacheSummary {
  site_id: string;
  snapshots: number;
  fs_dirs: number;
  fs_files: number;
  fs_transfers: number;
  cmd_history: number;
  port_scans: number;
  port_scan_cidr_tasks?: number;
  proc_net: number;
  http_repeater: number;
  java_container: number;
  dotnet_container: number;
  dotnet_exec?: number;
  java_exec?: number;
  java_inspector?: number;
  plugins_snapshot: boolean;
  plugin_actions: number;
  database_history?: number;
  database_saved_queries?: number;
  database_exports?: number;
  total_records: number;
  latest_at?: string;
}

export type SiteShareConflictPolicy = 'update_existing' | 'skip_existing' | 'create';

export type SiteShareProxyMode = 'keep' | 'clear' | 'override';

export interface SiteShareLinkItem {
  site_id: string;
  site_name: string;
  runtime: RuntimeType;
  endpoint: string;
  has_proxy: boolean;
  has_site_proxy?: boolean;
  is_loopback_proxy: boolean;
  share_link: string;
}

export interface SiteSharePayloadPreview {
  v: number;
  name: string;
  runtime: RuntimeType;
  endpoint: string;
  psk_hex: string;
  site_base_id_hex?: string;
  traffic_profile: TrafficProfile;
  deployed_traffic_hash?: string;
  proxy_url?: string;
  tls_verify?: boolean;
  ca_cert_pem?: string;
  tls_fingerprint?: string;
  tls_ja3?: string;
  custom_headers?: Record<string, string>;
  custom_query_params?: Record<string, string>;
  preferred_stream_mode?: string;
  group_path?: string[];
  env_tags?: string[];
}

export interface SiteTunnelPolicy {
  site_id: string;
  policy_mode: TunnelPolicyMode;
  rules: TunnelPolicyRule[];
  max_concurrent_streams: number;
  max_streams_per_client: number;
  updated_at?: string;
}
