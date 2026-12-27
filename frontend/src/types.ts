export type RuntimeType = 'java' | 'php' | 'dotnet' | 'nodejs' | 'asp';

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

export type DotNetTargetVersion = 'net35' | 'net45' | 'net8';
export type DotNetGenMode = 'builtin' | 'advanced';
export type DotNetContainer = 'iis_aspnet' | 'aspnet_core';
export type DotNetPacker = 'aspx' | 'ashx' | 'cs';
export type DotNetComponent =
  | 'http_module'
  | 'http_handler'
  | 'mvc_route'
  | 'mvc_controller'
  | 'mvc_filter'
  | 'virtual_path_provider'
  | 'middleware'
  | 'endpoint'
  | 'startup_filter';

export interface DotNetGenOptions {
  mode?: DotNetGenMode;
  container?: DotNetContainer;
  component?: DotNetComponent;
  target_version?: DotNetTargetVersion;
  packer?: DotNetPacker;
  async?: boolean;
  url_pattern?: string;
  route_pattern?: string;
  http_methods?: string[];
  action_name?: string;
  namespace?: string;
  class_name?: string;
  assembly_name?: string;
}

export interface DotNetGenPackerDefinition {
  id: DotNetPacker;
  label: string;
  extension: string;
  description: string;
  default?: boolean;
}

export interface DotNetGenTargetVersion {
  version: DotNetTargetVersion;
  default: boolean;
  target_tier: ScriptTargetTier;
  preferred_cipher_suite: number;
  connector_variant: string;
  fallback?: boolean;
  description: string;
}

export interface DotNetGenParameterDefinition {
  name: string;
  type: string;
  required?: boolean;
  default?: unknown;
  choices?: string[];
  description: string;
  applies_to?: string[];
}

export interface DotNetGenTemplateDefinition {
  id: string;
  container: DotNetContainer;
  component: DotNetComponent;
  display_name: string;
  description: string;
  target_versions: DotNetGenTargetVersion[];
  default_target_version: DotNetTargetVersion;
  packers: DotNetGenPackerDefinition[];
  default_packer: DotNetPacker;
  parameters: DotNetGenParameterDefinition[];
  artifacts: string[];
  deploy_guide_template: string;
  rollback_guide_template: string;
}

export interface DotNetGenContainerDefinition {
  id: DotNetContainer;
  label: string;
  default_target_version: DotNetTargetVersion;
  target_versions: DotNetGenTargetVersion[];
  components: DotNetGenTemplateDefinition[];
}

export interface DotNetGenCatalog {
  schema_version: string;
  mode: DotNetGenMode;
  containers: DotNetGenContainerDefinition[];
  templates: DotNetGenTemplateDefinition[];
  packers: DotNetGenPackerDefinition[];
  parameters: DotNetGenParameterDefinition[];
  artifacts: string[];
  deploy_guide_template: string;
  rollback_guide_template: string;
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
  protocol: 'none' | 'http' | 'https' | 'ws' | 'wss';
  tls_mode:
    | 'none'
    | 'http'
    | 'https_insecure'
    | 'https_custom_ca'
    | 'https_strict'
    | 'ws'
    | 'wss_insecure'
    | 'wss_custom_ca'
    | 'wss_strict';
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

export type JavaContainer =
  | 'tomcat'
  | 'spring_mvc'
  | 'spring_webflux'
  | 'spring_cloud_gateway'
  | 'jetty'
  | 'jetty5'
  | 'undertow'
  | 'jboss'
  | 'resin'
  | 'resin2'
  | 'weblogic'
  | 'websphere'
  | 'glassfish'
  | 'tongweb'
  | 'bes'
  | 'inforsuite'
  | 'apusic'
  | 'xxljob'
  | 'dubbo'
  | 'grpc'
  | 'quartz';
export type JavaComponent =
  | 'filter'
  | 'jakarta_filter'
  | 'valve'
  | 'jakarta_valve'
  | 'proxy_valve'
  | 'jakarta_proxy_valve'
  | 'listener'
  | 'jakarta_listener'
  | 'servlet'
  | 'jakarta_servlet'
  | 'upgrade'
  | 'handler'
  | 'jakarta_handler'
  | 'agent_filter_chain'
  | 'catalina_agent_context_valve'
  | 'weblogic_agent_servlet_context'
  | 'was_agent_filter_manager'
  | 'websocket'
  | 'jakarta_websocket'
  | 'raw_websocket'
  | 'jakarta_raw_websocket'
  | 'spring_interceptor'
  | 'spring_jakarta_interceptor'
  | 'spring_controller'
  | 'spring_jakarta_controller'
  | 'spring_agent_framework_servlet'
  | 'spring_webflux_filter'
  | 'spring_webflux_netty_handler'
  | 'spring_webflux_handler_method'
  | 'spring_webflux_handler_function'
  | 'scg_global_filter'
  | 'customizer'
  | 'jetty_agent_handler'
  | 'undertow_agent_servlet_handler'
  | 'xxljob_netty_handler'
  | 'xxljob_job_handler'
  | 'dubbo_filter'
  | 'triple_service'
  | 'grpc_interceptor'
  | 'grpc_service'
  | 'quartz_job';
export type JavaPacker = string;
export type JavaTrafficMatchMode = 'header' | 'req_param' | 'none';
export type JavaGenProbeMethod = 'ResponseBody' | 'ResponseHeader';

export interface JavaGenProbeOptions {
  enabled: boolean;
  method?: JavaGenProbeMethod;
  resp_header_name?: string;
}

export interface JavaGenProbeResult {
  enabled: boolean;
  method?: JavaGenProbeMethod;
  resp_header_name?: string;
}

export interface JavaTrafficMatch {
  mode: JavaTrafficMatchMode;
  name?: string;
  value?: string;
}

export interface JavaGenOptions {
  container: JavaContainer;
  component: JavaComponent;
  server_version?: string;
  target_jdk: number;
  debug?: boolean;
  by_pass_java_module?: boolean;
  shrink?: boolean;
  lambda_suffix?: boolean;
  static_initialize?: boolean;
  injector_helper_class_name?: string;
  obfuscation?: { enabled: boolean };
  obfuscation_scope?: 'ALL' | 'MEMSHELL_INJECTOR' | 'INJECTOR' | 'MEMSHELL';
  packer: JavaPacker;
  shell_tool?: 'noone' | 'suo5';
  suo5_header_name?: string;
  suo5_header_value?: string;
  url_pattern?: string;
  class_name?: string;
  traffic_match?: JavaTrafficMatch;
  traffic_profile?: TrafficProfile;
  probe?: JavaGenProbeOptions;
}

export interface JavaPackerCategory {
  name: string;
  children: string[];
}

export interface JavaGenServer {
  name: string;
  minimum_target_jre_version: number;
  shell_types: string[];
  suo5_shell_types?: string[];
}

export interface JavaGenStatus {
  available: boolean;
  dir?: string;
  connector_sha256?: string;
  java_bin?: string;
  java_version?: string;
  java_major?: number;
  java_source?: string;
  configured_java_path?: string;
  bundled_jre?: boolean;
  reason?: string;
  packers?: JavaPackerCategory[];
  servers?: JavaGenServer[];
  packers_error?: string;
  servers_error?: string;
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

export type TrafficCarrierType =
  | 'raw_body'
  | 'template'
  | 'form_field'
  | 'multipart_field'
  | 'header'
  | 'cookie'
  | 'query';
export type TrafficEncoding = 'raw' | 'base64' | 'base64url' | 'hex';
export type TrafficMatchLocation = 'header' | 'query' | 'cookie' | 'content_type' | 'path';
export type TrafficMatchOp = 'exact' | 'prefix' | 'contains' | 'exists';

export interface TrafficMatchRule {
  location: TrafficMatchLocation;
  name: string;
  op: TrafficMatchOp;
  value?: string;
}

export interface TrafficCarrier {
  type: TrafficCarrierType;
  template?: string;
  left_anchor?: string;
  right_anchor?: string;
  field_name?: string;
  file_name?: string;
  part_content_type?: string;
  extra_fields?: Record<string, string>;
}

export interface TrafficRandomSpec {
  enabled: boolean;
  query_params?: number;
  headers?: number;
  cookies?: number;
  name_length?: number;
  value_length?: number;
  alphabet?: string;
}

export interface TrafficRequestSpec {
  method: 'POST' | 'PUT' | 'PATCH' | 'GET';
  content_type?: string;
  match?: TrafficMatchRule[];
  carrier: TrafficCarrier;
  encoding: TrafficEncoding;
  headers?: Record<string, string>;
  query_params?: Record<string, string>;
  cookies?: Record<string, string>;
  random?: TrafficRandomSpec;
}

export interface TrafficResponseSpec {
  status_code: number;
  content_type: string;
  headers?: Record<string, string>;
  carrier: TrafficCarrier;
  encoding: TrafficEncoding;
  fallback_status?: number;
  fallback_content_type?: string;
  fallback_body?: string;
}

export type TrafficProfileProtocol = 'http' | 'ws';

export interface TrafficProfile {
  id: string;
  name: string;
  description?: string;
  protocol?: TrafficProfileProtocol;
  password?: string;
  psk_hex?: string;
  tls_fingerprint?: string;
  tls_ja3?: string;
  builtin: boolean;
  hash: string;
  request: TrafficRequestSpec;
  response: TrafficResponseSpec;
}

export interface TrafficProfilePreview {
  request_text: string;
  response_text: string;
  contract_hash: string;
  max_encoded_request_bytes: number;
  max_encoded_response_bytes: number;
  json_valid: boolean;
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
}

export interface FsEntry {
  name: string;
  path: string;
  type: 'dir' | 'file' | 'symlink' | 'other';
  size: number;
  mtime: number;
  readable: boolean;
  writable: boolean;
  executable?: boolean;
  mode?: number;
  atime?: number;
  symlink_target?: string;
}

export interface FsSetAttributesResponse {
  resolved_path: string;
  mode: number;
  mtime: number;
  atime: number;
}

export interface FsListResponse {
  resolved_path: string;
  parent_path: string;
  total: number;
  page: number;
  page_size: number;
  has_more: boolean;
  entries: FsEntry[];
}

export interface FsReadResponse {
  resolved_path: string;
  file_size: number;
  offset: number;
  next_offset: number;
  eof: boolean;
  is_binary: boolean;
  encoding: string;
  content_text?: string;
  content_hex?: string;
  bytes_read: number;
}

export interface FsWriteResponse {
  resolved_path: string;
  bytes_written: number;
  mtime: number;
}

export type ChecksumAlgorithm = 'sha256' | 'md5' | 'none';
export type TransferDirection = 'upload' | 'download';
export type TransferDestination = 'remote' | 'workspace' | 'browser';
export type TransferStatus = 'queued' | 'running' | 'completed' | 'failed' | 'canceled';

export interface FileTransferSettings {
  chunkSizeKiB: number;
  chunkMaxRetries: number;
  verifyChecksum: boolean;
  checksumAlgorithm: 'sha256' | 'md5';
  createParents: boolean;
  autoSaveBrowserDownloads: boolean;
}

export interface FileTransferTask {
  id: string;
  site_id: string;
  site_name?: string;
  direction: TransferDirection;
  destination: TransferDestination;
  status: TransferStatus;
  file_name: string;
  remote_path: string;
  resolved_remote_path?: string;
  local_path?: string;
  save_as?: string;
  create_parents?: boolean;
  overwrite?: boolean;
  chunk_size: number;
  chunk_max_retries?: number;
  checksum_algorithm: ChecksumAlgorithm;
  verify_checksum: boolean;
  checksum?: string;
  sha256?: string;
  md5?: string;
  checksum_verified: boolean;
  total_bytes: number;
  transferred_bytes: number;
  total_chunks: number;
  completed_chunks: number;
  speed_bytes_per_sec: number;
  error_code?: string;
  error_message?: string;
  artifact_available: boolean;
  can_retry: boolean;
  resumable?: boolean;
  resume_offset?: number;
  retry_count?: number;
  created_at: string;
  started_at?: string;
  finished_at?: string;
  updated_at: string;
}

export interface FileTransferSummary {
  total: number;
  active: number;
  queued: number;
  running: number;
  completed: number;
  failed: number;
  canceled: number;
}

export interface FileTransferListResponse {
  transfers: FileTransferTask[];
  summary: FileTransferSummary;
}

export interface FsUploadResponse {
  resolved_path: string;
  received_bytes: number;
  sha256?: string;
  md5?: string;
  checksum_algorithm?: ChecksumAlgorithm;
  checksum?: string;
  checksum_verified?: boolean;
  chunks: number;
}

export interface FsDownloadResponse {
  resolved_path: string;
  local_path: string;
  file_size: number;
  mtime: number;
  sha256?: string;
  md5?: string;
  checksum_algorithm?: ChecksumAlgorithm;
  checksum?: string;
  checksum_verified?: boolean;
  chunks: number;
}

export interface FsDeleteResponse {
  resolved_path: string;
  deleted_count: number;
}

export interface FsMkdirResponse {
  resolved_path: string;
}

export interface FsRenameResponse {
  resolved_path: string;
}

export interface FsCopyRequest {
  path: string;
  new_path: string;
  overwrite?: boolean;
  recursive?: boolean;
  create_parents?: boolean;
}

export interface FsCopyResponse {
  resolved_path: string;
  copied_files: number;
  copied_dirs: number;
  bytes_copied: number;
}

export interface FsArchiveRequest {
  paths: string[];
  output: string;
  format?: 'zip';
  level?: number;
  password?: string;
  overwrite?: boolean;
  include_root?: boolean;
}

export interface FsArchiveResponse {
  archive: string;
  format: string;
  files: number;
  directories: number;
  skipped: number;
  size: number;
  sha256: string;
  duration_ms: number;
  encrypted?: boolean;
  warnings?: string[];
}

export interface FsArchiveEntry {
  name: string;
  type: string;
  size: number;
  compressed_size: number;
  mtime: number;
  crc32: string;
  method: string;
  mode: number;
  symlink_target?: string;
  unsafe_reason?: string;
  encrypted?: boolean;
}

export interface FsArchiveListRequest {
  archive: string;
  format?: 'zip';
  page?: number;
  page_size?: number;
  filter?: string;
  password?: string;
}

export interface FsArchiveListResponse {
  archive: string;
  format: string;
  size: number;
  total_entries: number;
  filtered_entries: number;
  files: number;
  directories: number;
  symlinks: number;
  total_uncompressed_bytes: number;
  safe: boolean;
  violation_count: number;
  first_violation?: string;
  page: number;
  page_size: number;
  has_more: boolean;
  entries: FsArchiveEntry[];
}

export interface FsArchiveExtractRequest {
  archive: string;
  output: string;
  format?: 'zip';
  overwrite?: boolean;
  max_files?: number;
  max_total_bytes?: number;
  password?: string;
}

export interface FsArchiveExtractResponse {
  archive: string;
  output: string;
  format: string;
  files: number;
  directories: number;
  symlinks: number;
  bytes_extracted: number;
  duration_ms: number;
}

export interface MCPToolInfo {
  name: string;
  description: string;
  category?: string;
  required_scope?: string;
}

export interface MCPStatus {
  running: boolean;
  address: string;
  url: string;
  configured_addr?: string;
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
  open_site_windows?: string[];
  api_url?: string;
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

export type FileManagerSubView = 'browser' | 'transfers';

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

export type CommandIdentity = 'original' | 'elevated';

export type PrivilegeStatus = 'unsupported' | 'none' | 'elevating' | 'elevated' | 'expired';

export interface PrivilegeChainCandidate {
  chain_id: string;
  technique: string;
  risk_class: string;
  priority: number;
  min_build: number;
  max_build: number;
  supported_builds?: number[];
  runtime_build_discovery?: boolean;
  eligible: boolean;
  reason?: string;
}

export interface PrivilegeChainAttempt {
  chain_id: string;
  technique: string;
  risk_class: string;
  status: string;
  error_code?: string;
  error_message?: string;
  duration_ms: number;
}

export interface PrivilegePreferences {
  command_identity: CommandIdentity;
  selected_chains: string[];
  allow_file_drop: boolean;
  updated_at?: string;
}

export interface PrivilegePreferencesUpdate {
  command_identity?: CommandIdentity;
  selected_chains?: string[];
  allow_file_drop?: boolean;
}

export type DiagnosticsDetailTab = 'props' | 'env' | 'caps' | 'linux_audit' | 'raw';

export interface SiteDiagnosticsPreferences {
  active_tab?: DiagnosticsDetailTab;
}

export type LinuxAuditAction =
  | 'all'
  | 'capabilities'
  | 'mounts'
  | 'suid_sudo'
  | 'k8s_rbac'
  | 'cloud_imds';

export interface LinuxAuditRequest {
  action?: LinuxAuditAction;
  checks?: LinuxAuditAction[];
  timeout_ms?: number;
  probe_k8s_api?: boolean;
  probe_imds?: boolean;
  imds_url?: string;
  k8s_api_url?: string;
}

export interface LinuxAuditFinding {
  id: string;
  category: string;
  severity: string;
  title: string;
  description: string;
  evidence?: string;
  vector?: string;
  target?: string;
  details?: Record<string, unknown>;
}

export interface LinuxAuditSummary {
  overall_risk: string;
  risk_score: number;
  finding_count: number;
  critical_count: number;
  high_count: number;
  medium_count: number;
  low_count: number;
  info_count: number;
  high_risk_caps?: string[];
  escape_vectors?: string[];
  container_runtime?: string;
  is_container: boolean;
  k8s_detected: boolean;
  imds_providers?: string[];
}

export interface LinuxAuditCapabilitiesAnalysis {
  status_raw?: string;
  uid?: number;
  euid?: number;
  suid?: number;
  fsuid?: number;
  gid?: number;
  egid?: number;
  groups?: number[];
  cap_inh_hex?: string;
  cap_prm_hex?: string;
  cap_eff_hex?: string;
  cap_bnd_hex?: string;
  cap_amb_hex?: string;
  cap_inh?: string[];
  cap_prm?: string[];
  cap_eff?: string[];
  cap_bnd?: string[];
  cap_amb?: string[];
  high_risk_caps?: string[];
  no_new_privs?: number;
  seccomp?: number;
  seccomp_filters?: number;
  is_container: boolean;
  container_runtime?: string;
  lsm_current?: string;
  cgroup1?: string;
  cgroup_self?: string;
}

export interface LinuxAuditMountEntry {
  mount_id?: number;
  parent_id?: number;
  major_minor?: string;
  root: string;
  mount_point: string;
  mount_options?: string;
  optional_fields?: string;
  fs_type: string;
  mount_source?: string;
  super_options?: string;
  writable: boolean;
  sensitive: boolean;
  reason?: string;
}

export interface LinuxAuditSocketCheck {
  path: string;
  exists: boolean;
  readable: boolean;
  writable: boolean;
  kind: string;
}

export interface LinuxAuditMountsAnalysis {
  mountinfo_raw?: string;
  entries?: LinuxAuditMountEntry[];
  sensitive_mounts?: LinuxAuditMountEntry[];
  sockets?: LinuxAuditSocketCheck[];
  dev_node_count?: number;
  privileged_container: boolean;
}

export interface LinuxAuditSUIDBinary {
  path: string;
  mode_octal?: string;
  kind: string;
  size?: number;
  owner?: string;
  gtfobin: boolean;
}

export interface LinuxAuditSudoRule {
  source: string;
  raw_line: string;
  nopasswd: boolean;
  all_commands: boolean;
  env_keep?: string[];
}

export interface LinuxAuditContentFile {
  path: string;
  content: string;
}

export interface LinuxAuditSuidSudoAnalysis {
  suid_files?: LinuxAuditSUIDBinary[];
  sgid_files?: LinuxAuditSUIDBinary[];
  gtfobins?: LinuxAuditSUIDBinary[];
  sudoers_raw?: string;
  sudoers_d?: LinuxAuditContentFile[];
  risky_sudo_rules?: LinuxAuditSudoRule[];
  passwd_shells?: string[];
  crontab_raw?: string;
  cron_d?: LinuxAuditContentFile[];
  ld_so_preload?: string;
}

export interface LinuxAuditK8sResourceRule {
  verbs?: string[];
  api_groups?: string[];
  resources?: string[];
  resource_names?: string[];
  non_resource_urls?: string[];
  high_risk: boolean;
  reason?: string;
}

export interface LinuxAuditK8sAccessCheck {
  resource: string;
  subresource?: string;
  verb: string;
  group?: string;
  namespace?: string;
  allowed: boolean;
  reason?: string;
  response_json?: string;
}

export interface LinuxAuditK8sRBACAnalysis {
  detected: boolean;
  api_host?: string;
  api_port?: string;
  namespace?: string;
  token?: string;
  ca_crt?: string;
  api_reachable: boolean;
  cluster_version?: string;
  rules?: LinuxAuditK8sResourceRule[];
  access_checks?: LinuxAuditK8sAccessCheck[];
  high_risk_allowed?: LinuxAuditK8sAccessCheck[];
  self_subject_rules_review?: string;
  error?: string;
}

export interface LinuxAuditIMDSAnalysis {
  probed: boolean;
  provider: string;
  version?: string;
  reachable: boolean;
  imdsv2_token?: string;
  instance_id?: string;
  iam_role?: string;
  access_key_id?: string;
  secret_access_key?: string;
  session_token?: string;
  expiration?: string;
  credentials_json?: string;
  user_data?: string;
  metadata_raw?: Record<string, string>;
  error?: string;
}

export interface LinuxAuditReport {
  id?: string;
  site_id?: string;
  created_at?: string;
  plugin_id: string;
  plugin_ver: string;
  action: string;
  checks?: string[];
  duration_ms: number;
  summary: LinuxAuditSummary;
  capabilities?: LinuxAuditCapabilitiesAnalysis;
  mounts?: LinuxAuditMountsAnalysis;
  suid_sudo?: LinuxAuditSuidSudoAnalysis;
  k8s_rbac?: LinuxAuditK8sRBACAnalysis;
  cloud_imds?: LinuxAuditIMDSAnalysis[];
  findings: LinuxAuditFinding[];
  raw_json?: string;
  warnings?: string[];
}

export interface LinuxAuditHistoryEntry {
  id: string;
  site_id: string;
  action: string;
  created_at: string;
  duration_ms: number;
  summary?: LinuxAuditSummary;
  findings?: LinuxAuditFinding[];
  report?: LinuxAuditReport;
  raw_json?: string;
}

export interface SiteFilesPreferences {
  tree_open?: boolean;
  sort_by?: 'name' | 'size' | 'mtime';
  order?: 'asc' | 'desc';
  page_size?: number;
  read_mode?: 'bytes' | 'lines';
  bytes_chunk_limit?: number;
  lines_chunk_limit?: number;
}

export type CmdExecBackend =
  | 'auto'
  | 'process_builder'
  | 'fork_and_exec'
  | 'jna'
  | 'ffm'
  | 'native_helper';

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

export interface SiteDatabasePreferences {
  active_connection_id?: string;
  selected_database?: string;
  selected_schema?: string;
  connection_contexts?: Record<string, { database?: string; schema?: string }>;
  sidebar_open?: boolean;
  sidebar_width?: number;
  inspector_open?: boolean;
  inspector_width?: number;
  query_split_ratio?: number;
  editor_font_size?: number;
  default_page_size?: number;
  export_format?: DatabaseExportFormat;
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

export interface PrivilegeView {
  site_id?: string;
  status: PrivilegeStatus;
  identity?: string;
  scope?: string;
  technique?: string;
  chain_id?: string;
  executor_kind?: string;
  capability_id?: string;
  idle_expires_at?: number;
  boot_instance_id?: string;
  last_error_code?: string;
  last_error_message?: string;
  updated_at?: string;
  windows_build?: number;
  candidates: PrivilegeChainCandidate[];
  preferences?: PrivilegePreferences;
}

export interface PrivilegeElevateRequest {
  allow_file_drop?: boolean;
  chains?: string[];
}

export interface PrivilegeElevateResponse extends PrivilegeView {
  attempts: PrivilegeChainAttempt[];
  error_code?: string;
}

export interface CommandPrivilege {
  requested_identity: CommandIdentity;
  effective_identity: CommandIdentity | '';
  identity_label?: string;
  elevated: boolean;
  scope?: string;
  executor_kind?: string;
}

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
  vulnerable: boolean;
  access_denied: boolean;
  nt_status: number;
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

export interface CachedPluginInfo {
  PluginID: string;
  PluginVer: string;
  SizeBytes: number;
  Hits: number;
  SHA256Hex: string;
}

export interface BuiltinPluginDescriptor {
  plugin_id: string;
  plugin_ver: string;
  category?: 'builtin' | 'extension';
  variant?: string;
  description: string;
  supported: boolean;
  unsupported_reason?: string;
  size_bytes: number;
  loaded: boolean;
  args_schema?: PluginArgDefinition[];
}

export type PluginArgType = 'string' | 'textarea' | 'select' | 'number' | 'boolean';

export interface PluginArgOption {
  value: string;
  label?: string;
}

export interface PluginArgVisibility {
  key: string;
  equals?: string[];
  not_equals?: string[];
}

export interface PluginArgDefinition {
  key: string;
  type: PluginArgType;
  label: string;
  description?: string;
  placeholder?: string;
  required?: boolean;
  default?: string;
  options?: PluginArgOption[];
  minimum?: number;
  maximum?: number;
  step?: number;
  integer?: boolean;
  visible_when?: PluginArgVisibility[];
}

export interface SitePluginsResponse {
  runtime: string;
  cache_mode: string;
  cache_count: number;
  connector_cache_count?: number;
  cache_cap: number;
  cache_bytes: number;
  cache_max_bytes: number;
  max_payload_bytes: number;
  plugins: CachedPluginInfo[];
  builtins: BuiltinPluginDescriptor[];
}

export interface PluginLoadResponse {
  Runtime: string;
  PluginID: string;
  PluginVer: string;
  AlreadyLoaded: boolean;
  Evicted?: string[];
}

export interface PluginUnloadResponse {
  Runtime: string;
  Unloaded: number;
}

export interface PluginExecResponse {
  runtime: string;
  plugin_id: string;
  plugin_ver: string;
  cache_hit: boolean;
  duration_ms: number;
  result: Record<string, string>;
  run_id?: string;
  status?: 'success' | 'error';
  started_at?: string;
  finished_at?: string;
  logs?: PluginRunLogEntry[];
}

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

export interface PluginRunLogEntry {
  seq: number;
  at: string;
  phase: string;
  level: string;
  message: string;
  data?: Record<string, unknown>;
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

export type JavaExecParentKind =
  | 'tccl'
  | 'target_tccl'
  | 'system'
  | 'target_system'
  | 'jdk_only'
  | 'jar'
  | 'jars'
  | 'loader'
  | 'object';

export interface JavaExecParentSpec {
  kind: JavaExecParentKind;
  jar_id?: string;
  jar_ids?: string[];
  loader_id?: string;
}

export type JavaExecPanelId = 'code' | 'jar' | 'native';

export interface JavaExecEnvelope<T = unknown> {
  entry_id?: string;
  panel: string;
  action: string;
  source?: string;
  plugin_id: string;
  layer_id?: string;
  plugin_ver: string;
  run_id?: string;
  host_id?: string;
  status: 'ok' | 'error';
  target_summary?: string;
  cache_hit: boolean;
  duration_ms: number;
  truncated: boolean;
  error_code?: string;
  error_message?: string;
  data?: T;
  logs?: PluginRunLogEntry[];
}

export interface JavaExecCompilerMatrix {
  available: boolean;
  engine: string;
  supported_releases: number[];
  max_source_bytes: number;
  max_classes: number;
  max_artifact_bytes: number;
  reason?: string;
}

export interface JavaExecProbeData {
  host_id?: string;
  java_version?: string;
  java_vm_version?: string;
  java_vendor?: string;
  java_vm_name?: string;
  java_home?: string;
  start_time_ms?: number;
  uptime_ms?: number;
  class_version?: string;
  class_major?: number;
  recommended_target_release: number;
  pid?: string;
  os_name?: string;
  os_arch?: string;
  bits?: string;
  endian?: string;
  tmp_dir?: string;
  work_dir?: string;
  staging_dir?: string;
  staging_writable: boolean;
  staging_noexec?: string;
  jna_status?: string;
  active_jars: number;
  active_uploads: number;
  active_jna_handles?: number;
  active_tool_leases?: number;
  active_object_handles?: number;
  jakarta_servlet?: boolean;
  javax_servlet?: boolean;
  helper_available: boolean;
  helper_staged?: boolean;
  hung_exec_threads?: number;
  bytecode_loaded: boolean;
  runner_loaded: boolean;
  capabilities?: Record<string, boolean>;
  compiler: JavaExecCompilerMatrix;
}

export interface JavaBytecodeRunRequest {
  class_bytes_b64?: string;
  class_bytes_hex?: string;
  artifact_id?: string;
  artifact_class_name?: string;
  class_name?: string;
  method?: string;
  args?: string;
  parent?: JavaExecParentSpec;
  timeout_ms?: number;
}

export interface JavaBytecodeRunData {
  class_name?: string;
  method?: string;
  method_signature?: string;
  static: boolean;
  parent_kind?: string;
  class_major?: number;
  target_class_major?: number;
  class_bytes_len: number;
  chunked_upload: boolean;
  upload_id?: string;
  result?: string;
  stdout?: string;
  stderr?: string;
  stdout_truncated?: boolean;
  stderr_truncated?: boolean;
  result_encoding?: string;
  result_type?: string;
  result_total_bytes?: number;
  truncated: boolean;
  exception_class?: string;
  exception_message?: string;
  stack_trace?: string;
  stack_truncated: boolean;
  available_methods?: string;
  expected?: string;
  actual?: string;
  source_artifact_id?: string;
}

export interface JavaSnippetDiagnostic {
  kind: string;
  line: number;
  user_line?: number;
  column: number;
  code?: string;
  message: string;
}

export interface JavaSnippetCompiledClass {
  class_name: string;
  simple_name: string;
  major_version: number;
  size_bytes: number;
  sha256: string;
  is_public: boolean;
  is_interface_or_abstract: boolean;
  has_no_arg_constructor: boolean;
  overrides_to_string: boolean;
  class_bytes_b64?: string;
}

export interface JavaSnippetCompileRequest {
  template?: 'body' | 'class' | 'auto';
  mode?: 'auto' | 'body' | 'class';
  source?: string;
  source_name?: string;
  class_name?: string;
  imports?: string[];
  body?: string;
  target_release?: number;
  classpath_jar_b64?: string;
  parent_jar_id?: string;
  parent_jar_ids?: string[];
  auto_stub?: boolean;
}

export interface JavaSnippetCompileData {
  template: 'body' | 'class';
  compiler_engine: string;
  target_release: number;
  artifact_id?: string;
  primary_class?: string;
  class_count: number;
  total_bytes: number;
  body_start_line?: number;
  body_line_count?: number;
  generated_source?: string;
  diagnostics: JavaSnippetDiagnostic[];
  classes: JavaSnippetCompiledClass[];
  compile_ms: number;
  unresolved_types?: string[];
  generated_stub_classes?: string[];
  stub_fetch_ms?: number;
}

export interface JavaSnippetRunRequest extends JavaSnippetCompileRequest {
  method?: string;
  args?: string[];
  params?: Record<string, string>;
  parent?: JavaExecParentSpec;
  object_handle?: string;
  allow_default_to_string?: boolean;
  timeout_ms?: number;
}

export interface JavaScriptedPluginArgInput extends Omit<PluginArgDefinition, 'options'> {
  options?: Array<string | PluginArgOption>;
}

export interface JavaScriptedPluginInput {
  id?: string;
  name: string;
  description?: string;
  source: string;
  method?: string;
  parent_spec?: JavaExecParentSpec;
  target_release?: number;
  args_schema?: JavaScriptedPluginArgInput[];
  created_at?: string;
}

export interface JavaScriptedPluginRecord {
  id: string;
  name: string;
  description: string;
  source: string;
  method?: string;
  parent_spec?: JavaExecParentSpec;
  target_release?: number;
  args_schema: PluginArgDefinition[];
  created_at: string;
  updated_at?: string;
}

export interface JavaScriptedPluginImportResponse {
  imported: number;
  updated?: number;
  existing: number;
  skipped: number;
  plugins: JavaScriptedPluginRecord[];
}

export interface JavaScriptedPluginRunRequest {
  params?: Record<string, string>;
  args?: string[];
  method?: string;
  parent?: JavaExecParentSpec;
  target_release?: number;
  object_handle?: string;
  timeout_ms?: number;
}

export interface JavaSnippetRunData {
  compile: JavaSnippetCompileData;
  class_name?: string;
  method?: string;
  method_signature?: string;
  parent_kind?: string;
  object_handle_status?: string;
  class_major?: number;
  target_class_major?: number;
  timed_out: boolean;
  result?: string;
  buffered_output?: string;
  stdout?: string;
  stderr?: string;
  stdout_truncated?: boolean;
  stderr_truncated?: boolean;
  result_type?: string;
  result_total_bytes?: number;
  truncated: boolean;
  exception_class?: string;
  exception_message?: string;
  stack_trace?: string;
  stack_truncated: boolean;
  exec_ms: number;
}

export interface JavaExecHistoryEntry {
  id: string;
  site_id: string;
  created_at: string;
  panel: string;
  action: string;
  source?: string;
  plugin_id?: string;
  layer_id?: string;
  plugin_ver?: string;
  run_id?: string;
  host_id?: string;
  status: string;
  target_summary?: string;
  cache_hit: boolean;
  duration_ms: number;
  truncated: boolean;
  error_code?: string;
  error_message?: string;
  request?: Record<string, unknown>;
  response?: JavaExecEnvelope;
}

export interface JavaInstrumentTransformerItem {
  class_name: string;
  name?: string;
  classloader?: string;
  code_source?: string;
  class_on_disk?: string | boolean;
  class_sha256?: string;
  class_size?: string | number;
  class_major_version?: string | number;
  retransformable?: string | boolean;
  transformer_hash?: string;
  can_remove?: string | boolean;
  native_prefix?: string;
  [key: string]: unknown;
}

export interface JavaInstrumentStatusRequest {
  staging_path?: string;
}

export interface JavaInstrumentStatusData {
  ok?: string | boolean;
  control_kind?: string;
  channel?: string;
  has_instrumentation?: string | boolean;
  jvmti_env_ptr?: string;
  pid?: string;
  os_name?: string;
  os_arch?: string;
  bits?: string;
  jvm_feature_version?: string;
  jpms_active?: string | boolean;
  attach_api_available?: string | boolean;
  tools_jar_path?: string;
  jna_available?: string | boolean;
  capabilities?: Record<string, string | boolean>;
  can_retransform_classes?: string | boolean;
  can_redefine_classes?: string | boolean;
  can_redefine_module?: string | boolean;
  can_remove_transformer?: string | boolean;
  can_capture_memory_bytecode?: string | boolean;
  can_hotswap?: string | boolean;
  transformers?: JavaInstrumentTransformerItem[];
  [key: string]: unknown;
}

export interface JavaInstrumentActionRequest {
  action:
    | 'bootstrap'
    | 'jpms_open'
    | 'transformers_list'
    | 'transformers_remove'
    | 'hotswap'
    | 'redefine';
  channel?: 'auto' | 'attach' | 'jvmti_jna';
  staging_path?: string;
  module?: string;
  package?: string;
  packages?: string[];
  target_class?: string;
  class_name?: string;
  name?: string;
  loader_id?: string;
  class_bytes_b64?: string;
  class_bytes_hex?: string;
  artifact_id?: string;
  transformer_hash?: string;
  retransform_classes?: string[];
  force?: boolean;
  timeout_ms?: number;
}

export interface JavaInstrumentActionData {
  ok?: string | boolean;
  already_bootstrapped?: string | boolean;
  attach_fallback_reason?: string;
  control_kind?: string;
  channel?: string;
  has_instrumentation?: string | boolean;
  jvmti_env_ptr?: string;
  pid?: string;
  jpms_active?: string | boolean;
  capabilities?: Record<string, string | boolean>;
  can_retransform_classes?: string | boolean;
  can_redefine_classes?: string | boolean;
  can_redefine_module?: string | boolean;
  can_remove_transformer?: string | boolean;
  can_capture_memory_bytecode?: string | boolean;
  can_hotswap?: string | boolean;
  transformers?: JavaInstrumentTransformerItem[];
  count?: string | number;
  removed?: string | boolean;
  removed_count?: string | number;
  retransformed_classes?: string[];
  class_name?: string;
  loader_id?: string;
  bytes_len?: string | number;
  sha256?: string;
  [key: string]: unknown;
}

export type JavaSecretsScanCategory =
  | 'env'
  | 'config_center'
  | 'jwt'
  | 'session'
  | 'cloud_aksk'
  | 'redis';

export interface JavaSecretsScanRequest {
  categories?: Array<JavaSecretsScanCategory | (string & {})>;
  max_items?: number;
  filter?: string;
  timeout_ms?: number;
}

export interface JavaSecretItem {
  category?: string;
  source?: string;
  provider?: string;
  kind?: string;
  context?: string;
  object_path?: string;
  key?: string;
  value?: string;
  property_source?: string;
  data_id?: string;
  group?: string;
  namespace?: string;
  app_id?: string;
  entries?: Record<string, string>;
  content?: string;
  uri?: string;
  server_addr?: string;
  algorithm?: string;
  token_name?: string;
  client_id?: string;
  client_secret?: string;
  secret?: string;
  key_base64?: string;
  key_hex?: string;
  key_utf8?: string;
  session_id?: string;
  principal?: string;
  attributes?: Record<string, string>;
  access_key?: string;
  secret_key?: string;
  session_token?: string;
  endpoint?: string;
  redis_handle_id?: string;
  client_type?: string;
  bean_name?: string;
  host?: string;
  port?: string | number;
  database?: string | number;
  username?: string;
  password?: string;
  ssl?: string | boolean;
  url?: string;
  properties?: Record<string, string>;
  decrypted_via?: string;
  raw_value?: string;
  [key: string]: unknown;
}

export interface JavaRedisHandle {
  redis_handle_id: string;
  client_type?: string;
  class_name?: string;
  bean_name?: string;
  host?: string;
  port?: number | string;
  database?: number | string;
  username?: string;
  password?: string;
  ssl?: boolean | string;
  nodes?: string[];
  uri?: string;
  [key: string]: unknown;
}

export interface JavaSecretsScanData {
  ok?: boolean;
  total_items?: number;
  max_items?: number;
  truncated?: boolean;
  counts?: Record<string, number>;
  items?: JavaSecretItem[];
  by_category?: Record<string, JavaSecretItem[]>;
  redis_handles?: JavaRedisHandle[];
  warnings?: string[];
  discovered_contexts?: number;
  discovered_loaders?: number;
  discovered_beans?: number;
  [key: string]: unknown;
}

export interface JavaRedisExecRequest {
  redis_handle_id?: string;
  host?: string;
  port?: number;
  username?: string;
  password?: string;
  database?: number;
  ssl?: boolean;
  command: string;
  args?: string[];
  timeout_ms?: number;
}

export interface JavaRedisExecData {
  ok?: boolean;
  read_only?: boolean;
  execution_mode?: string;
  redis_handle_id?: string;
  host?: string;
  port?: number;
  database?: number;
  command?: string;
  args?: string[];
  reply_type?: string;
  reply?: unknown;
  reply_text?: string;
  [key: string]: unknown;
}

export interface JavaJARHandle {
  jar_id: string;
  mode: string;
  label: string;
  path?: string;
  sha256?: string;
  size_bytes?: string;
  class_count?: string;
  resource_count?: string;
  main_class?: string;
  multi_release?: string;
  parent_kind?: string;
  parent_jar_id?: string;
  loaded_at_ms?: string;
}

export type JavaJARParentKind =
  | 'jdk_only'
  | 'target_tccl'
  | 'target_system'
  | 'jar'
  | 'jars'
  | 'loader';

export interface JavaJARParentSpec {
  kind: JavaJARParentKind;
  jar_id?: string;
  jar_ids?: string[];
  loader_id?: string;
}

export interface JavaJARLoadRequest {
  action?:
    | 'load_disk'
    | 'load_memory'
    | 'assemble_begin'
    | 'assemble_append'
    | 'assemble_commit'
    | 'assemble_abort';
  path?: string;
  jar_bytes_b64?: string;
  artifact_id?: string;
  label?: string;
  parent?: JavaJARParentSpec;
  upload_id?: string;
  total_bytes?: number;
  sha256?: string;
  chunk_b64?: string;
  timeout_ms?: number;
}

export interface JavaJARInspectRequest {
  action: 'list_jars' | 'list_classes' | 'describe';
  jar_id?: string;
  offset?: number;
  limit?: number;
  query?: string;
  include_resources?: boolean;
  class_name?: string;
  resource_name?: string;
}

export interface JavaJARInvokeRequest {
  action: 'invoke' | 'run_main';
  jar_id: string;
  class_name?: string;
  method?: string;
  args?: string;
  invoke_args?: string[];
  timeout_ms?: number;
}

export interface JavaJARUnloadRequest {
  jar_id: string;
  force?: boolean;
}

export type MemoryLoadMode = 'auto' | 'memfd' | 'disk';

export interface JavaJNARuntimeRequest {
  action:
    | 'status'
    | 'install'
    | 'uninstall'
    | 'bridge_has'
    | 'bridge_describe'
    | 'bridge_acquire'
    | 'bridge_invoke'
    | 'bridge_release'
    | 'bridge_status';
  staging_path?: string;
  memory_load_mode?: MemoryLoadMode;
  force?: boolean;
  tool_id?: string;
  consumer_id?: string;
  lease_id?: string;
  tool_action?: string;
  call_args?: Record<string, unknown>;
}

export interface JavaJNAArgSpec {
  type: string;
  value?: unknown;
  size?: number;
  wide?: boolean;
}

export interface JavaJNACallOnceOutParam {
  index: number;
  type: string;
  size: number;
  value?: string;
  bytes_base64?: string;
  hex?: string;
  utf8_preview?: string;
}

export interface JavaJNACallOnceData {
  ok?: boolean;
  library?: string;
  symbol?: string;
  return_type?: string;
  return_value?: unknown;
  last_error?: number;
  auto_installed?: boolean;
  out_params?: JavaJNACallOnceOutParam[];
  [key: string]: unknown;
}

export interface JavaJNANativeRequest {
  action:
    | 'call_once'
    | 'load_library'
    | 'get_function'
    | 'invoke'
    | 'alloc'
    | 'alloc_string'
    | 'read_memory'
    | 'write_memory'
    | 'read_string'
    | 'write_string'
    | 'free'
    | 'release_library'
    | 'list_handles';
  library?: string;
  lib_id?: string;
  symbol?: string;
  call_flags?: number;
  fn_id?: string;
  return_type?: string;
  return_length?: number;
  args?: JavaJNAArgSpec[];
  capture_last_error?: boolean;
  auto_install?: boolean;
  staging_path?: string;
  size?: number;
  wide?: boolean;
  value?: string;
  handle_id?: string;
  mem_id?: string;
  str_id?: string;
  address?: string;
  offset?: number;
  length?: number;
  data_b64?: string;
  hex?: string;
}

export type JavaExecBridgeTarget =
  | {
      kind: 'use_loader';
      loaderId: string;
      nonce: number;
    }
  | {
      kind: 'construct_call';
      source: string;
      loaderId?: string;
      method?: string;
      objectHandle?: string;
      nonce: number;
    };

export type JavaInspectorBridgeTarget =
  | {
      kind: 'decompile_class';
      className: string;
      loaderId?: string;
      nonce: number;
    }
  | {
      kind: 'inspect_object';
      classFilter: string;
      nonce: number;
    };

export interface JavaNativeProbeRequest {
  staging_path?: string;
  verify_helper?: boolean;
  memory_load_mode?: MemoryLoadMode;
}

export interface JavaNativeShellcodeRequest {
  payload_b64?: string;
  payload_hex?: string;
  payload_path?: string;
  declared_os: string;
  declared_arch: string;
  declared_bits: string;
  entry_offset?: number;
  arg_text?: string;
  execution_mode?: 'helper' | 'in_process';
  confirm_in_process?: boolean;
  staging_path?: string;
  memory_load_mode?: MemoryLoadMode;
  timeout_ms?: number;
}

export interface JavaNativePERequest {
  payload_b64?: string;
  payload_hex?: string;
  payload_path?: string;
  export_name?: string;
  arg_text?: string;
  staging_path?: string;
  memory_load_mode?: MemoryLoadMode;
  timeout_ms?: number;
}

export type BOFArgType = 'i' | 's' | 'z' | 'Z' | 'b';

export interface BOFArg {
  type: BOFArgType;
  value: string;
}

export interface JavaNativeBOFRequest {
  bof_bytes_b64?: string;
  bof_bytes_hex?: string;
  bof_path?: string;
  bof_entry?: string;
  args?: BOFArg[];
  bof_args_b64?: string;
  timeout_ms?: number;
  memory_load_mode?: MemoryLoadMode;
  staging_path?: string;
}

export interface JavaNativeBOFData {
  ok?: boolean;
  exit_code?: number;
  output?: string;
  stdout?: string;
  stderr?: string;
  load_method?: string;
  noexec_bypassed?: boolean;
  duration_ms?: number;
  truncated?: boolean;
  error_code?: string;
  error_message?: string;
  [key: string]: unknown;
}

export interface JavaFFMProbeData {
  ok?: string | boolean;
  supported?: string | boolean;
  java_major?: string | number;
  native_access_permitted?: string | boolean;
  os?: string;
  arch?: string;
  memfd_available?: string | boolean;
  hint?: string;
  [key: string]: unknown;
}

export interface JavaFFMCallArg {
  type: string;
  value?: unknown;
}

export interface JavaFFMCallRequest {
  library?: string;
  lib_id?: string;
  symbol: string;
  ret_type?: string;
  arg_types_csv?: string;
  args_json?: string;
  native_args?: JavaFFMCallArg[];
  capture_errno?: boolean;
}

export interface JavaFFMDlopenMemfdRequest {
  so_b64?: string;
  name?: string;
  symbol?: string;
}

export type DotNetExecPanelId = 'assembly' | 'snippet' | 'interop' | 'bundle' | 'native';

export type DotNetExecParentKind = 'target_default' | 'bcl_only' | 'bundle';

export interface DotNetExecParentSpec {
  kind: DotNetExecParentKind;
  bundle_id?: string;
  bundle_ids?: string[];
}

export interface DotNetExecEnvelope<T = unknown> {
  entry_id?: string;
  panel: string;
  action: string;
  source?: string;
  plugin_id: string;
  layer_id?: string;
  plugin_ver: string;
  run_id?: string;
  host_id?: string;
  status: 'ok' | 'error';
  target_summary?: string;
  cache_hit: boolean;
  duration_ms: number;
  truncated: boolean;
  error_code?: string;
  error_message?: string;
  data?: T;
  logs?: PluginRunLogEntry[];
}

export interface DotNetExecCompilerStatus {
  available: boolean;
  engine: string;
  installed: boolean;
  compiler_version?: string;
  assembly_count?: number;
  loaded_bytes?: number;
  pack_available?: boolean;
  pack_path?: string;
  pack_sha256?: string;
  reason?: string;
}

export interface DotNetExecStatusData {
  site_id: string;
  runtime: string;
  runtime_tier?: string;
  runtime_version?: string;
  host_track?: string;
  host_id?: string;
  os_name?: string;
  os_family?: string;
  os_arch?: string;
  bits?: string;
  libc_family?: string;
  fully_trusted?: boolean;
  dynamic_code_supported?: boolean;
  dynamic_code_compiled?: boolean;
  codedom_available?: boolean;
  shadow_copy_enabled?: boolean;
  staging_dir?: string;
  staging_noexec?: string;
  connector_primitives: {
    host_ctx: boolean;
    blob_stage: boolean;
    plugin_pin: boolean;
  };
  compiler: DotNetExecCompilerStatus;
  helper_available: boolean;
  helper_platform_id?: string;
  active_assemblies?: number;
  active_bundles?: number;
  active_interop_handles?: number;
  active_interop_leases?: number;
  pinned_plugins?: string[];
  snapshot_observed_at?: string;
  snapshot_omitted?: boolean;
  warnings?: string[];
}

export interface DotNetAssemblyInspectRequest {
  action: 'inspect' | 'list_handles';
  asm_id?: string;
  payload_base64?: string;
  payload_hex?: string;
  artifact_id?: string;
  parent?: DotNetExecParentSpec;
  offset?: number;
  limit?: number;
  query?: string;
  include_methods?: boolean;
}

export interface DotNetAssemblyInvokeRequest {
  action: 'invoke' | 'run_main' | 'unload';
  asm_id?: string;
  payload_base64?: string;
  payload_hex?: string;
  artifact_id?: string;
  type_name?: string;
  method?: string;
  args?: string[];
  parent?: DotNetExecParentSpec;
  capture_console?: boolean;
  timeout_ms?: number;
  force?: boolean;
}

export interface DotNetAssemblyMethodParamInfo {
  name?: string;
  type?: string;
  has_default?: boolean;
}

export interface DotNetAssemblyMethodInfo {
  name: string;
  signature?: string;
  is_static?: boolean;
  is_public?: boolean;
  return_type?: string;
  parameters?: DotNetAssemblyMethodParamInfo[];
}

export interface DotNetAssemblyTypeInfo {
  full_name: string;
  namespace?: string;
  name: string;
  is_public?: boolean;
  is_static?: boolean;
  is_abstract?: boolean;
  has_default_ctor?: boolean;
  methods?: Array<string | DotNetAssemblyMethodInfo>;
}

export interface DotNetAssemblyHandle {
  asm_id: string;
  assembly_name?: string;
  full_name?: string;
  parent_kind?: string;
  parent_bundle_id?: string;
  unload_supported?: boolean;
  resident_until_recycle?: boolean;
  size_bytes?: number;
  sha256?: string;
  loaded_at_ms?: number;
}

export interface DotNetAssemblyData {
  asm_id?: string;
  assembly_name?: string;
  full_name?: string;
  entry_point?: string;
  parent_kind?: string;
  unload_supported?: boolean;
  resident_until_recycle?: boolean;
  types?: DotNetAssemblyTypeInfo[];
  total_types?: number;
  handles?: DotNetAssemblyHandle[];
  type_name?: string;
  method?: string;
  result?: string;
  result_type?: string;
  stdout?: string;
  stderr?: string;
  stdout_truncated?: boolean;
  stderr_truncated?: boolean;
  truncated?: boolean;
  timed_out?: boolean;
  exception_type?: string;
  exception_message?: string;
  stack_trace?: string;
  unloaded?: boolean;
  [key: string]: unknown;
}

export interface DotNetSnippetDiagnostic {
  severity: string;
  id?: string;
  line: number;
  user_line?: number;
  column: number;
  message: string;
}

export interface DotNetSnippetCompileRequest {
  mode: 'body' | 'class';
  source?: string;
  body?: string;
  imports?: string[];
  references?: string[];
  include_app_references?: boolean;
  class_name?: string;
  timeout_ms?: number;
}

export interface DotNetSnippetRunRequest extends DotNetSnippetCompileRequest {
  method?: string;
  args?: string[];
  params?: Record<string, string>;
  allow_default_to_string?: boolean;
  capture_console?: boolean;
  exec_timeout_ms?: number;
}

export interface DotNetSnippetCompileData {
  mode: 'body' | 'class';
  compiler_engine: string;
  artifact_id?: string;
  assembly_name?: string;
  primary_type?: string;
  size_bytes?: number;
  sha256?: string;
  assembly_bytes_b64?: string;
  body_start_line?: number;
  body_line_count?: number;
  generated_source?: string;
  diagnostics: DotNetSnippetDiagnostic[];
  compile_ms: number;
}

export interface DotNetSnippetRunData {
  compile: DotNetSnippetCompileData;
  type_name?: string;
  method?: string;
  timed_out: boolean;
  result?: string;
  buffered_output?: string;
  stdout?: string;
  stderr?: string;
  truncated?: boolean;
  exception_type?: string;
  exception_message?: string;
  stack_trace?: string;
  exec_ms: number;
}

export interface DotNetCompilerManageRequest {
  action: 'status' | 'install' | 'uninstall';
  pack_base64?: string;
  pack_path?: string;
  force?: boolean;
}

export interface DotNetCompilerStatusData {
  installed: boolean;
  compiler_engine?: string;
  compiler_version?: string;
  assembly_count?: number;
  loaded_bytes?: number;
  pack_available?: boolean;
  pack_path?: string;
  pack_sha256?: string;
  unloaded?: boolean;
  [key: string]: unknown;
}

export interface DotNetInteropInspectRequest {
  action: 'status' | 'list_handles' | 'bridge_status' | 'get_export' | 'get_last_error';
  lib_id?: string;
  symbol?: string;
}

export interface DotNetInteropRuntimeRequest {
  action:
    | 'status'
    | 'load_library'
    | 'release_library'
    | 'bridge_status'
    | 'bridge_release'
    | 'cleanup';
  library?: string;
  lib_id?: string;
  lease_id?: string;
  force?: boolean;
}

export interface DotNetInteropArgSpec {
  type: string;
  value?: unknown;
}

export interface DotNetInteropNativeRequest {
  action:
    | 'call'
    | 'load_library'
    | 'get_export'
    | 'release_library'
    | 'alloc'
    | 'free'
    | 'alloc_string'
    | 'read_memory'
    | 'write_memory'
    | 'read_string'
    | 'write_string'
    | 'read_cstring'
    | 'write_cstring'
    | 'get_last_error'
    | 'list_handles';
  library?: string;
  lib_id?: string;
  symbol?: string;
  fn_ptr?: string;
  calling_conv?: 'cdecl' | 'stdcall';
  return_type?: string;
  args?: DotNetInteropArgSpec[];
  capture_last_error?: boolean;
  size?: number;
  wide?: boolean;
  value?: string;
  handle_id?: string;
  mem_id?: string;
  address?: string;
  offset?: number;
  length?: number;
  data_b64?: string;
  hex?: string;
  force?: boolean;
}

export interface DotNetInteropHandleItem {
  handle_id: string;
  kind: 'library' | 'memory' | 'lease' | (string & {});
  label?: string;
  address?: string;
  size?: number;
  lease_count?: number;
  consumer_id?: string;
  [key: string]: unknown;
}

export interface DotNetBundleHandle {
  bundle_id: string;
  mode: 'disk' | 'memory' | (string & {});
  label: string;
  path?: string;
  sha256?: string;
  size_bytes?: number;
  assembly_count?: number;
  resource_count?: number;
  selected_tfm?: string;
  entry_assembly?: string;
  parent_kind?: string;
  parent_bundle_id?: string;
  lease_count?: number;
  unload_supported?: boolean;
  resident_until_recycle?: boolean;
  resolver_scope?: string;
  loaded_at_ms?: number;
}

export interface DotNetBundleAssemblyItem {
  name: string;
  entry_path?: string;
  size_bytes?: number;
  sha256?: string;
  full_name?: string;
  has_entry_point?: boolean;
  entry_point?: string;
}

export interface DotNetBundleTypeItem {
  assembly_name?: string;
  full_name: string;
  namespace?: string;
  name: string;
  is_public?: boolean;
  is_abstract?: boolean;
  is_static?: boolean;
  has_default_ctor?: boolean;
  methods?: Array<string | DotNetAssemblyMethodInfo>;
}

export interface DotNetBundleResourceItem {
  name: string;
  size?: number;
  source?: string;
  kind?: string;
}

export interface DotNetBundleLoadRequest {
  mode: 'disk' | 'memory';
  path?: string;
  bundle_bytes_b64?: string;
  artifact_id?: string;
  label?: string;
  tfm?: string;
  parent?: DotNetExecParentSpec;
}

export interface DotNetBundleInspectRequest {
  action:
    | 'list_bundles'
    | 'inspect'
    | 'list_assemblies'
    | 'list_types'
    | 'list_resources'
    | 'describe';
  bundle_id?: string;
  assembly_name?: string;
  type_name?: string;
  resource_name?: string;
  query?: string;
  offset?: number;
  limit?: number;
}

export interface DotNetBundleInvokeRequest {
  action: 'invoke' | 'run_main';
  bundle_id: string;
  assembly_name?: string;
  type_name?: string;
  method?: string;
  args?: string[];
  capture_console?: boolean;
  timeout_ms?: number;
}

export interface DotNetBundleUnloadRequest {
  bundle_id: string;
  force?: boolean;
}

export interface DotNetNativeProbeRequest {
  staging_path?: string;
  verify_helper?: boolean;
}

export interface DotNetNativeShellcodeRequest {
  payload_b64?: string;
  payload_hex?: string;
  payload_path?: string;
  declared_os: string;
  declared_arch: string;
  declared_bits: string;
  entry_offset?: number;
  arg_text?: string;
  execution_mode?: 'helper' | 'in_process';
  confirm_in_process?: boolean;
  staging_path?: string;
  timeout_ms?: number;
}

export interface DotNetNativePERequest {
  payload_b64?: string;
  payload_hex?: string;
  payload_path?: string;
  export_name?: string;
  arg_text?: string;
  staging_path?: string;
  timeout_ms?: number;
}

export interface DotNetExecHistoryEntry {
  id: string;
  site_id: string;
  created_at: string;
  panel: string;
  action: string;
  source?: string;
  plugin_id?: string;
  layer_id?: string;
  plugin_ver?: string;
  run_id?: string;
  host_id?: string;
  status: string;
  target_summary?: string;
  cache_hit: boolean;
  duration_ms: number;
  truncated: boolean;
  error_code?: string;
  error_message?: string;
  request?: Record<string, unknown>;
  response?: DotNetExecEnvelope;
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
  count: number;
  truncated: boolean;
  status: 'saved' | 'canceled';
}

export interface ExportResult {
  path: string;
  size_bytes: number;
  notice: string;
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

export type JavaContainerComponentType =
  | 'servlet'
  | 'filter'
  | 'listener'
  | 'valve'
  | 'customizer'
  | 'websocket'
  | 'upgrade'
  | 'handler'
  | 'interceptor'
  | 'controller'
  | 'webflux_filter'
  | 'webflux_handler_method'
  | 'webflux_handler_function'
  | 'scg_global_filter'
  | 'netty_handler'
  | 'dubbo_filter'
  | 'triple_service'
  | 'grpc_interceptor'
  | 'grpc_service'
  | 'xxljob_job_handler'
  | 'quartz_job'
  | 'agent';

export interface JavaContainerContextInfo {
  path: string;
  doc_base?: string;
  state?: string;
  display_name?: string;
  init_params?: Record<string, string>;
  attributes?: Record<string, string>;
  welcome_files?: string[];
  effective_major_version?: number;
  effective_minor_version?: number;
}

export type DotNetContainerComponentType =
  | 'http_module'
  | 'http_handler'
  | 'http_handler_factory'
  | 'mvc_route'
  | 'mvc_controller'
  | 'mvc_action'
  | 'mvc_filter'
  | 'virtual_path_provider'
  | 'middleware'
  | 'endpoint'
  | 'startup_filter';

export interface DotNetContainerContextInfo {
  application_path: string;
  state?: string;
  display_name?: string;
  framework?: string;
  version?: string;
  app_domain?: string;
  attributes?: Record<string, string>;
}

export interface DotNetContainerComponent {
  id: string;
  type: DotNetContainerComponentType;
  application_path: string;
  scope: string;
  name: string;
  class_name: string;
  assembly_name?: string;
  assembly_path?: string;
  assembly_on_disk: boolean;
  declared: boolean;
  runtime_registered: boolean;
  is_dynamic: boolean;
  order: number;
  url_pattern?: string;
  route_pattern?: string;
  http_methods?: string[];
  removal_mode: 'remove' | 'disable' | 'readonly';
  active_endpoint: boolean;
  suspicious: boolean;
  anomaly_reasons?: string[];
}

export interface DotNetContainerSummary {
  context_count: number;
  total_count: number;
  http_module_count: number;
  http_handler_count: number;
  http_handler_factory_count: number;
  mvc_route_count: number;
  mvc_controller_count: number;
  mvc_action_count: number;
  mvc_filter_count: number;
  virtual_path_provider_count: number;
  middleware_count: number;
  endpoint_count: number;
  startup_filter_count: number;
  suspicious_count: number;
  counts_by_type: Record<string, number>;
}

export interface DotNetContainerSnapshotResponse {
  container_type: DotNetContainer | 'unknown';
  server_info: string;
  duration_ms: number;
  removed?: boolean;
  contexts: DotNetContainerContextInfo[];
  components: DotNetContainerComponent[];
  summary: DotNetContainerSummary;
}

export interface InspectDotNetContainerInput {
  application_path?: string;
  container_type?: DotNetContainer | 'unknown';
}

export interface RemoveDotNetComponentInput {
  type: DotNetContainerComponentType;
  application_path: string;
  scope?: string;
  name?: string;
  class_name?: string;
  url_pattern?: string;
  route_pattern?: string;
  force?: boolean;
}

export interface DotNetContainerHistoryEntry {
  id: string;
  site_id: string;
  created_at: string;
  action: string;
  target_summary?: string;
  container_type?: string;
  server_info?: string;
  total_count: number;
  http_module_count: number;
  http_handler_count: number;
  http_handler_factory_count: number;
  mvc_route_count: number;
  mvc_controller_count: number;
  mvc_action_count: number;
  mvc_filter_count: number;
  virtual_path_provider_count: number;
  middleware_count: number;
  endpoint_count: number;
  startup_filter_count: number;
  suspicious_count: number;
  duration_ms: number;
  error_message?: string;
  has_response?: boolean;
  response?: DotNetContainerSnapshotResponse;
}

export interface JavaContainerComponent {
  id: string;
  type: JavaContainerComponentType;
  context_path: string;
  scope: string;
  name: string;
  class_name: string;
  instance_class?: string;
  order: number;
  url_patterns?: string[];
  servlet_names?: string[];
  dispatchers?: string[];
  interfaces?: string[];
  init_params?: Record<string, string>;
  load_on_startup: number;
  async_supported: boolean;
  declared: boolean;
  is_basic: boolean;
  listener_kind?: string;
  class_loader?: string;
  code_source?: string;
  class_on_disk: boolean;
  active_endpoint?: boolean;
  class_sha256?: string;
  class_size?: number;
  class_major_version?: number;
  suspicious: boolean;
  anomaly_reasons?: string[];
}

export interface JavaContainerSummary {
  context_count: number;
  total_count: number;
  servlet_count: number;
  filter_count: number;
  listener_count: number;
  valve_count: number;
  customizer_count?: number;
  websocket_count?: number;
  upgrade_count?: number;
  handler_count?: number;
  interceptor_count?: number;
  controller_count?: number;
  webflux_filter_count?: number;
  webflux_handler_count?: number;
  scg_global_filter_count?: number;
  netty_handler_count?: number;
  dubbo_filter_count?: number;
  triple_service_count?: number;
  grpc_interceptor_count?: number;
  grpc_service_count?: number;
  xxljob_job_handler_count?: number;
  quartz_job_count?: number;
  agent_count?: number;
  transformer_count?: number;
  suspicious_count: number;
}

export interface JavaContainerSnapshotResponse {
  container_type: string;
  server_info: string;
  duration_ms: number;
  removed?: boolean;
  contexts: JavaContainerContextInfo[];
  components: JavaContainerComponent[];
  summary: JavaContainerSummary;
}

export interface JavaContainerHistoryEntry {
  id: string;
  site_id: string;
  created_at: string;
  action: string;
  target_summary?: string;
  container_type?: string;
  server_info?: string;
  total_count: number;
  servlet_count: number;
  filter_count: number;
  listener_count: number;
  valve_count: number;
  suspicious_count: number;
  duration_ms: number;
  error_message?: string;
  has_response?: boolean;
  response?: JavaContainerSnapshotResponse;
}

export interface RemoveJavaComponentInput {
  type: JavaContainerComponentType | 'transformer';
  context_path: string;
  scope?: string;
  name?: string;
  class_name?: string;
  filter_context_path?: string;
  retransform_classes?: string[];
  force?: boolean;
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

export type JavaInspectorPanelId = 'threads' | 'objects' | 'classes' | 'heap' | 'classloaders';
export type JavaInspectorPrimaryView = 'classes' | 'objects' | 'threads' | 'heap';

export interface JavaInspectorEnvelope<T = Record<string, unknown>> {
  entry_id?: string;
  panel: string;
  action: string;
  plugin_id: string;
  layer_id?: string;
  plugin_ver: string;
  run_id?: string;
  status: 'ok' | 'error';
  cache_hit: boolean;
  started_at?: string;
  finished_at?: string;
  duration_ms: number;
  truncated: boolean;
  truncated_reason?: string;
  error_code?: string;
  error_message?: string;
  data?: T;
  logs?: PluginRunLogEntry[];
}

export interface JavaInspectorHistoryEntry {
  id: string;
  site_id: string;
  created_at: string;
  panel: string;
  action: string;
  plugin_id: string;
  layer_id?: string;
  plugin_ver: string;
  run_id?: string;
  status: string;
  target_summary?: string;
  cache_hit: boolean;
  duration_ms: number;
  truncated: boolean;
  truncated_reason?: string;
  error_code?: string;
  error_message?: string;
  request?: Record<string, unknown>;
  response?: JavaInspectorEnvelope;
}

export interface JavaInspectorProbeData {
  java_version?: string;
  java_spec_version?: string;
  java_vm_name?: string;
  java_vendor?: string;
  vm_name?: string;
  vm_vendor?: string;
  runtime_name?: string;
  pid?: string;
  start_time_ms?: number;
  uptime_ms?: number;
  os_name?: string;
  os_arch?: string;
  capabilities?: Record<string, boolean>;
  notes?: string[];
  [key: string]: unknown;
}

export interface JavaInspectorThreadItem {
  id: number;
  name: string;
  state: string;
  daemon?: boolean;
  priority?: number;
  alive?: boolean;
  interrupted?: boolean;
  group?: string;
  tccl_class?: string;
  tccl_loader_id?: string;
  cpu_time_ns?: number;
  protected?: boolean;
  protected_reason?: string;
  [key: string]: unknown;
}

export interface JavaInspectorThreadsListData {
  total?: number;
  filtered_total?: number;
  page?: number;
  page_size?: number;
  items?: JavaInspectorThreadItem[];
  threads?: JavaInspectorThreadItem[];
  state_counts?: Record<string, number>;
  truncated?: boolean;
  truncated_reason?: string;
  [key: string]: unknown;
}

export interface JavaInspectorThreadStackData {
  thread?: JavaInspectorThreadItem & {
    lock_name?: string;
    lock_owner_id?: number;
    lock_owner_name?: string;
    frames?: Array<{
      class_name?: string;
      method_name?: string;
      file_name?: string;
      line_number?: number;
      native?: boolean;
      [key: string]: unknown;
    }>;
    locked_monitors?: Array<Record<string, unknown>>;
    locked_synchronizers?: Array<Record<string, unknown>>;
  };
  [key: string]: unknown;
}

export interface JavaInspectorDeadlockData {
  deadlocked_ids?: number[];
  deadlocked_count?: number;
  detection_mode?: string;
  cycles?: number[][];
  threads?: Array<
    JavaInspectorThreadItem & {
      lock_name?: string;
      lock_owner_id?: number;
      lock_owner_name?: string;
      frames?: Array<Record<string, unknown>>;
    }
  >;
  deadlocks?: Array<Record<string, unknown>>;
  count?: number;
  [key: string]: unknown;
}

export interface JavaInspectorThreadInterruptData {
  id: number;
  name?: string;
  previous_state?: string;
  current_state?: string;
  interrupted?: boolean;
  alive?: boolean;
  reason?: string;
  monitor_block_note?: string;
  [key: string]: unknown;
}

export interface JavaInspectorObjectPathSegment {
  type: string;
  name?: string;
  index?: number;
  key_type?: string;
  value?: string;
  side?: string;
  unstable?: boolean;
}

export interface JavaInspectorObjectRootItem {
  kind: string;
  id?: string;
  label?: string;
  class_name?: string;
  context_path?: string;
  thread_id?: number;
  thread_name?: string;
  state?: string;
  group?: string;
  tccl_loader_id?: string;
  loader_id?: string;
  jar_id?: string;
  jar_label?: string;
  sources?: string[];
  available?: boolean;
  inaccessible?: boolean;
  note?: string;
  [key: string]: unknown;
}

export interface JavaInspectorObjectSearchHit {
  class_name?: string;
  loader_id?: string;
  identity_hash?: string;
  identity_hash_hex?: string;
  object_handle?: string;
  object_handle_expires_at_ms?: number;
  preview?: string;
  depth?: number;
  path?: JavaInspectorObjectPathSegment[];
  path_display?: string;
  matched_field?: string;
  matched_value?: string;
  [key: string]: unknown;
}

export interface JavaInspectorObjectFieldItem {
  name: string;
  declaring_class?: string;
  type?: string;
  value?: string;
  kind?: string;
  static?: boolean;
  inaccessible?: boolean;
  expandable?: boolean;
  segment?: JavaInspectorObjectPathSegment;
  [key: string]: unknown;
}

export interface JavaInspectorClassItem {
  class_name: string;
  loader_id?: string;
  loader_class?: string;
  source?: string;
  index_source?: string;
  location?: string;
  code_source?: string;
  jar_id?: string;
  jar_label?: string;
  is_interface?: boolean;
  is_array?: boolean;
  is_proxy?: boolean;
  [key: string]: unknown;
}

export interface JavaInspectorStaticFieldItem {
  name: string;
  type: string;
  modifiers: string;
  value_preview: string;
  is_null: boolean;
  value_class?: string;
}

export interface JavaInspectorClassInfoData {
  class_name: string;
  package_name?: string;
  super_class?: string;
  superclass?: string;
  interfaces?: string[];
  annotations?: string[];
  modifiers?: string;
  loader_id?: string;
  loader_class?: string;
  resource_path?: string;
  code_source?: string;
  protection_domain?: string;
  bytecode_available?: boolean;
  class_size?: number;
  classfile_major?: number;
  classfile_minor?: number;
  sha256?: string;
  is_proxy?: boolean;
  is_interface?: boolean;
  is_enum?: boolean;
  is_annotation?: boolean;
  constructors?: Array<{ modifiers?: string; params?: string[]; [key: string]: unknown }>;
  fields?: Array<{ name: string; type?: string; modifiers?: string; [key: string]: unknown }>;
  static_fields?: JavaInspectorStaticFieldItem[];
  methods?: Array<{
    name: string;
    return_type?: string;
    params?: string[];
    modifiers?: string;
    [key: string]: unknown;
  }>;
  linkage_errors?: string[];
  [key: string]: unknown;
}

export interface JavaInspectorClassDecompileRequest {
  class_name: string;
  loader_id?: string;
  max_bytes?: number;
  bytecode_source?: 'auto' | 'memory' | 'disk';
}

export interface JavaInspectorClassDecompileData {
  class_name: string;
  loader_id?: string;
  size: number;
  sha256: string;
  decompiler: string;
  source_code: string;
  bytecode_source?: string;
  effective_source?: string;
  memory_engine?: string;
  memory_unavailable_reason?: string;
  warnings?: string[];
  inner_classes?: string[];
  bytes_base64?: string;
  [key: string]: unknown;
}

export interface JavaInspectorClassBytecodeData {
  class_name: string;
  loader_id?: string;
  bytes_base64: string;
  size: number;
  sha256?: string;
  code_source?: string;
  resource_path?: string;
  encoding?: string;
  classfile_major?: number;
  classfile_minor?: number;
  bytecode_source?: string;
  effective_source?: string;
  memory_engine?: string;
  memory_unavailable_reason?: string;
  [key: string]: unknown;
}

export interface JavaInspectorClassTamperCheckData {
  class_name: string;
  loader_id?: string;
  memory_available: boolean;
  disk_available: boolean;
  memory_sha256?: string;
  disk_sha256?: string;
  memory_bytes_len?: number;
  disk_bytes_len?: number;
  tampered: boolean;
  memory_engine?: string;
  memory_unavailable_reason?: string;
  memory_source?: string;
  disk_source?: string;
  decompiler?: string;
  warnings?: string[];
  [key: string]: unknown;
}

export interface JavaInspectorClassloaderNode {
  loader_id: string;
  class_name: string;
  name?: string;
  display_name?: string;
  parent_id?: string;
  parent_loader_id?: string;
  depth?: number;
  label?: string;
  jar_id?: string;
  jar_label?: string;
  sources?: string[];
  loaded_classes_count?: number;
  loaded_classes_readable?: boolean;
  is_bootstrap?: boolean;
  urls?: string[];
  thread_refs?:
    | Array<{ id?: number; name?: string; [key: string]: unknown }>
    | { count?: number; threads?: Array<{ id?: number; name?: string; [key: string]: unknown }> };
  context_refs?: Array<string | { context_path?: string; type?: string; [key: string]: unknown }>;
  children?: JavaInspectorClassloaderNode[];
  [key: string]: unknown;
}

export interface JavaInspectorClassloadersTreeData {
  roots?: JavaInspectorClassloaderNode[];
  total_loaders?: number;
  truncated?: boolean;
  truncated_reason?: string;
  [key: string]: unknown;
}

export interface JavaInspectorHeapInfoData {
  heap_used?: string;
  heap_committed?: string;
  heap_max?: string;
  non_heap_used?: string;
  non_heap_committed?: string;
  non_heap_max?: string;
  object_pending_finalization_count?: string;
  jvm?: string;
  vm_name?: string;
  pools?: Array<Record<string, unknown>>;
  gc?: Array<Record<string, unknown>>;
  [key: string]: unknown;
}

export interface JavaInspectorHeapHistogramRow {
  rank?: number;
  class_name: string;
  display_name?: string;
  module?: string;
  instances: number;
  bytes: number;
  [key: string]: unknown;
}

export interface JavaInspectorHeapHistogramData {
  classes?: JavaInspectorHeapHistogramRow[];
  entries?: JavaInspectorHeapHistogramRow[];
  rows?: JavaInspectorHeapHistogramRow[];
  total_instances?: number;
  total_bytes?: number;
  all_objects?: boolean;
  class_filter?: string;
  elapsed_ms?: number;
  duration_ms?: number;
  [key: string]: unknown;
}

export interface JavaInspectorHeapDumpData {
  path?: string;
  file_size?: string;
  sha256?: string;
  live?: boolean;
  [key: string]: unknown;
}

export interface CachedFSDirEntry {
  site_id: string;
  path_key: string;
  resolved_path: string;
  cached_at: string;
  listing: FsListResponse;
}

export interface CachedFSFileEntry {
  id: string;
  site_id: string;
  path_key: string;
  resolved_path: string;
  mode: string;
  offset: number;
  start_line: number;
  chunk_limit: number;
  file_size: number;
  is_binary: boolean;
  cached_at: string;
  response?: FsReadResponse;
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

export interface PluginSnapshotCacheEntry {
  site_id: string;
  cached_at: string;
  snapshot: SitePluginsResponse;
}

export interface PluginActionHistoryEntry {
  id: string;
  site_id: string;
  created_at: string;
  action: string;
  plugin_id: string;
  plugin_ver?: string;
  duration_ms: number;
  error_message?: string;
  has_response?: boolean;
  result_ok?: string;
  result_status?: string;
  result_error_code?: string;
  result_error_message?: string;
  request?: Record<string, unknown>;
  response?: Record<string, unknown>;
}

export interface SitePluginsCacheResponse {
  snapshot: PluginSnapshotCacheEntry | null;
  history: PluginActionHistoryEntry[];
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

export interface CreateSiteShareLinksResponse {
  items: SiteShareLinkItem[];
  links: string[];
  text: string;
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
}

export type TunnelPolicyMode = 'allow_all' | 'allowlist' | 'denylist';

export interface TunnelPolicyRule {
  action: 'allow' | 'deny';
  target: string;
  ports?: string;
  note?: string;
}

export interface SiteTunnelPolicy {
  site_id: string;
  policy_mode: TunnelPolicyMode;
  rules: TunnelPolicyRule[];
  max_concurrent_streams: number;
  max_streams_per_client: number;
  updated_at?: string;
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
}

export interface TunnelProxyConfig extends TunnelProxyInput {
  id: string;
  bound_port?: number;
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

export type DatabaseEngine =
  | 'mysql'
  | 'mariadb'
  | 'postgresql'
  | 'oracle'
  | 'dm'
  | 'opengauss'
  | 'gaussdb'
  | 'gaussdb_mysql'
  | 'sqlite'
  | 'kingbase'
  | 'sqlserver'
  | 'generic';

export type DatabaseDialectFamily = 'mysql' | 'postgresql' | 'oracle' | 'sqlite' | 'sqlserver';

export interface DatabaseOracleOptions {
  address_mode?: 'service' | 'sid';
  login_mode?: 'normal' | 'sysdba' | 'sysoper';
}

export interface DatabasePoolLocator {
  source_type?: string;
  context_label?: string;
  bean_name?: string;
  pool_class?: string;
  jdbc_url?: string;
  driver_class?: string;
  identity_hash?: string;
}

export interface DatabaseJavaOptions {
  driver_class?: string;
  driver_libs?: string[];
  /** @deprecated Use `DatabaseOracleOptions.login_mode` (`oracle.login_mode`) instead. */
  oracle_login_mode?: 'normal' | 'sysdba' | 'sysoper';
  /** @deprecated Use `DatabaseOracleOptions.address_mode` (`oracle.address_mode`) instead. */
  oracle_address_mode?: 'service' | 'sid';
  borrow_from_pool?: boolean;
  pool_locator?: DatabasePoolLocator;
}

export interface DatabasePhpOptions {
  backend_order?: string[];
  odbc_dsn?: string;
  odbc_driver?: string;
}

export interface DatabaseDotNetOptions {
  provider?: string;
  provider_paths?: string[];
}

export interface DatabaseNodeOptions {
  backend?: string;
  cli_path?: string;
  cli_args?: string[];
  allow_public_key_retrieval?: boolean;
  tls_verify?: boolean;
}

export interface DatabaseAspOptions {
  provider?: string;
  connection_string_override?: string;
  command_timeout_sec?: number;
}

export interface DatabaseSQLSnippet {
  label: string;
  sql: string;
}

export interface DatabaseRuntimeEngineSupport {
  runtime: string;
  supported: boolean;
  backends?: string[];
  default_backend?: string;
  requires_cli_path?: boolean;
  supports_ssl: boolean;
  supports_ca_cert: boolean;
  supports_oracle_mode?: boolean;
  note?: string;
}

export interface DatabaseEnginePreset {
  id: DatabaseEngine;
  aliases?: string[];
  display_name: string;
  short_name?: string;
  family: DatabaseDialectFamily;
  file_based?: boolean;
  default_host?: string;
  default_port: number;
  default_database?: string;
  default_charset?: string;
  default_connect_timeout_ms: number;
  default_query_timeout_ms: number;
  ssl_modes?: string[];
  default_sql?: string;
  common_sql?: DatabaseSQLSnippet[];
  java_drivers?: string[];
  dotnet_providers?: string[];
  php_backends?: string[];
  node_backends?: string[];
  asp_providers?: string[];
  runtime_support?: DatabaseRuntimeEngineSupport;
}

export interface DatabaseConnectionConfig {
  name: string;
  engine: DatabaseEngine;
  dialect_family?: DatabaseDialectFamily;
  host?: string;
  port?: number;
  path?: string;
  database?: string;
  schema?: string;
  username?: string;
  password?: string;
  charset?: string;
  ssl_mode?: string;
  ssl_verify?: boolean;
  ca_cert_path?: string;
  connect_timeout_ms?: number;
  query_timeout_ms?: number;
  read_only?: boolean;
  url_override?: string;
  connection_string_override?: string;
  properties?: Record<string, string>;
  oracle?: DatabaseOracleOptions;
  java?: DatabaseJavaOptions;
  php?: DatabasePhpOptions;
  dotnet?: DatabaseDotNetOptions;
  nodejs?: DatabaseNodeOptions;
  asp?: DatabaseAspOptions;
  notes?: string;
}

export type DatabaseConnectionInput = DatabaseConnectionConfig;

export interface DatabaseConnection extends DatabaseConnectionConfig {
  id: string;
  site_id: string;
  created_at?: string;
  updated_at?: string;
}

export interface DatabaseCapabilities {
  transactions_interactive?: boolean;
  transactions_batch?: boolean;
  cursors?: boolean;
  cancel?: boolean;
  ddl_extract?: boolean;
  binary_cells?: boolean;
  read_only_session?: boolean;
  structured_mutate?: boolean;
  meta_fallback?: boolean;
}

export interface DatabaseServerInfo {
  product?: string;
  version?: string;
  driver?: string;
  driver_version?: string;
  backend?: string;
  flavor?: string;
}

export interface DatabaseBackendInfo {
  name: string;
  version?: string;
  available?: boolean;
  engines?: string[];
  detail?: string;
  reason?: string;
}

export interface DatabaseSession {
  session_id?: string;
  mode?: 'stateful' | 'stateless';
  transaction?: 'none' | 'active' | 'failed';
  read_only?: boolean;
  database?: string;
  schema?: string;
  endpoint_id?: string;
  boot_instance_id?: string;
  borrowed_from_pool?: boolean;
}

export interface DatabaseSessionResult {
  ok?: boolean;
  session_id?: string;
  mode?: 'stateful' | 'stateless';
  latency_ms?: number;
  elapsed_ms?: number;
  server?: DatabaseServerInfo;
  session?: DatabaseSession;
  capabilities?: DatabaseCapabilities;
  backends?: DatabaseBackendInfo[];
  warnings?: string[];
  error_code?: string;
  error_message?: string;
}

export type DatabaseColumnKind =
  | 'int'
  | 'float'
  | 'decimal'
  | 'bool'
  | 'text'
  | 'json'
  | 'date'
  | 'time'
  | 'timestamp'
  | 'timestamp_tz'
  | 'binary'
  | 'uuid'
  | 'geometry'
  | 'array'
  | 'unknown';

export interface DatabaseColumnMeta {
  name: string;
  label?: string;
  kind?: DatabaseColumnKind;
  native_type?: string;
  precision?: number;
  scale?: number;
  nullable?: boolean;
  auto_increment?: boolean;
  primary_key?: boolean;
  foreign_key?: boolean;
  default_value?: string | null;
  comment?: string;
  schema?: string;
  table?: string;
}

export interface DatabaseBinaryCell {
  $bin: string;
  size: number;
  truncated?: boolean;
}

export type DatabaseCellValue = string | number | boolean | null | DatabaseBinaryCell;

export interface DatabaseResult {
  kind?: 'rows' | 'update' | 'raw_text' | 'drivers' | 'empty' | 'error';
  sql?: string;
  server?: DatabaseServerInfo;
  session?: DatabaseSession;
  columns?: DatabaseColumnMeta[];
  rows?: DatabaseCellValue[][];
  row_count?: number;
  affected_rows?: number;
  raw_text?: string;
  has_more?: boolean;
  cursor_id?: string;
  truncated?: boolean;
  budget_exhausted?: boolean;
  elapsed_ms?: number;
  warnings?: string[];
  capabilities?: DatabaseCapabilities;
  results?: DatabaseResult[];
  error_code?: string;
  error_message?: string;
  sql_state?: string;
  vendor_code?: string | number;
}

export interface DatabaseCatalogItem {
  name: string;
  schema?: string;
  database?: string;
  type: string;
  comment?: string;
  row_count?: number;
  row_estimate?: number;
  has_primary_key?: boolean;
  primary_keys?: string[];
}

export interface DatabaseIndexMeta {
  name: string;
  columns: string[];
  unique?: boolean;
  primary?: boolean;
  type?: string;
  ddl?: string;
  definition?: string;
}

export interface DatabaseConstraintMeta {
  name: string;
  type: string;
  columns?: string[];
  ref_schema?: string;
  ref_table?: string;
  ref_columns?: string[];
  definition?: string;
}

export interface DatabaseTriggerMeta {
  name: string;
  event?: string;
  timing?: string;
  definition?: string;
}

export interface DatabaseCatalogResult {
  action?: string;
  database?: string;
  schema?: string;
  table?: string;
  flavor?: string;
  items?: DatabaseCatalogItem[];
  databases?: string[];
  schemas?: string[];
  objects?: DatabaseCatalogItem[];
  tables?: DatabaseCatalogItem[];
  views?: DatabaseCatalogItem[];
  routines?: DatabaseCatalogItem[];
  triggers?: DatabaseTriggerMeta[];
  columns?: DatabaseColumnMeta[];
  indexes?: DatabaseIndexMeta[];
  constraints?: DatabaseConstraintMeta[];
  foreign_keys?: DatabaseConstraintMeta[];
  ddl?: string;
  server?: DatabaseServerInfo;
  capabilities?: DatabaseCapabilities;
  source?: string;
  cached?: boolean;
  warnings?: string[];
}

export interface DatabaseMutationOp {
  op: 'insert' | 'update' | 'delete';
  schema?: string;
  table: string;
  keys?: Record<string, DatabaseCellValue>;
  values?: Record<string, DatabaseCellValue>;
  column_types?: Record<string, string>;
}

export interface DatabaseMutateResult {
  affected_rows: number;
  failed_index?: number;
  error_code?: string;
  error_message?: string;
  sql_state?: string;
  vendor_code?: string | number;
  elapsed_ms?: number;
}

export interface DatabaseDriverJarInfo {
  path: string;
  size?: number;
  manifest_version?: string;
  services?: string[];
  class_majors?: Record<string, number>;
  compatible?: boolean;
  errors?: string[];
}

export interface DatabaseDriverCandidate {
  driver: string;
  loaded?: boolean;
  source?: string;
  compatible?: boolean;
  version?: string;
  error?: string;
  notes?: string;
}

export interface DatabaseInspectionResult {
  runtime?: {
    language?: string;
    version?: string;
    class_major?: number;
    bits?: number;
    arch?: string;
  };
  jars?: DatabaseDriverJarInfo[];
  candidates?: DatabaseDriverCandidate[];
  backends?: DatabaseBackendInfo[];
  warnings?: string[];
}

export interface DiscoveredDriverInfo {
  driver_class?: string;
  jar_path?: string;
  engine_hint?: string;
  provider?: string;
  backend?: string;
}

export interface DiscoveredDatabaseCandidate {
  id: string;
  source_type:
    | 'memory_pool'
    | 'jndi'
    | 'framework_config'
    | 'env_var'
    | 'config_file'
    | 'local_db_file'
    | (string & {});
  source_detail: string;
  confidence: 'high' | 'medium' | 'low' | (string & {});
  engine: DatabaseEngine;
  name_hint: string;
  host?: string;
  port?: number;
  database?: string;
  schema?: string;
  path?: string;
  username?: string;
  password?: string;
  url?: string;
  connection_string?: string;
  driver_class?: string;
  driver_libs?: string[];
  pool_type?: string;
  properties?: Record<string, string>;
  borrowable?: boolean;
  pool_locator?: DatabasePoolLocator;
  decrypted_via?: string;
  raw_encrypted_value?: string;
  suggested_config: DatabaseConnectionInput;
  already_saved: boolean;
  matched_connection_id?: string;
}

export interface SiteDatabaseInspectionResult {
  site_id: string;
  runtime?: { language?: string; version?: string; os?: string };
  candidates: DiscoveredDatabaseCandidate[];
  available_drivers?: DiscoveredDriverInfo[];
  warnings?: string[];
  elapsed_ms?: number;
}

export interface DatabaseHistoryEntry {
  id: string;
  site_id: string;
  connection_id?: string | null;
  connection_name?: string;
  engine?: string;
  sql_text: string;
  kind?: string;
  status: string;
  error_code?: string;
  error_message?: string;
  sql_state?: string;
  vendor_code?: string | number;
  elapsed_ms?: number;
  row_count?: number;
  affected_rows?: number;
  truncated?: boolean;
  result_preview?: string | DatabaseResult;
  result_preview_json?: string | DatabaseResult;
  executed_at: string;
}

export interface DatabaseSavedQuery {
  id: string;
  site_id: string;
  connection_id?: string | null;
  name: string;
  sql_text: string;
  created_at: string;
  updated_at: string;
}

export type DatabaseExportFormat = 'csv' | 'json' | 'jsonl' | 'sql' | 'ddl';

export interface DatabaseExportOptions {
  include_header?: boolean;
  include_bom?: boolean;
  bom?: boolean;
  delimiter?: string;
  null_marker?: string;
  batch_size?: number;
  include_ddl?: boolean;
  order_by?: string[];
  max_rows?: number;
}

export interface DatabaseExportJob {
  id: string;
  site_id: string;
  connection_id?: string | null;
  connection_name?: string;
  engine?: string;
  format: DatabaseExportFormat;
  source_sql?: string;
  table_ref?: {
    database?: string;
    schema?: string;
    table?: string;
    order_cols?: string[];
  };
  table_ref_json?: string;
  options?: DatabaseExportOptions;
  options_json?: string;
  status: 'queued' | 'running' | 'succeeded' | 'failed' | 'cancelled';
  rows_written: number;
  bytes_written: number;
  truncated_cells: number;
  artifact_path?: string;
  file_name?: string;
  error_code?: string;
  error_message?: string;
  created_at: string;
  updated_at: string;
  finished_at?: string;
}

export type DatabaseFilterOperator =
  | '='
  | '!='
  | '>'
  | '>='
  | '<'
  | '<='
  | 'LIKE'
  | 'NOT LIKE'
  | 'IN'
  | 'IS NULL'
  | 'IS NOT NULL';

export interface DatabaseFilterCondition {
  id: string;
  column: string;
  operator: DatabaseFilterOperator;
  value: string;
  enabled: boolean;
}

export interface DatabaseStagedMutation {
  id: string;
  op: 'insert' | 'update' | 'delete';
  rowKey?: string;
  rowIndex?: number;
  keys?: Record<string, DatabaseCellValue>;
  values: Record<string, DatabaseCellValue>;
  originalRow?: Record<string, DatabaseCellValue>;
}

export type DatabaseWorkspaceTab =
  | {
      id: string;
      kind: 'table';
      title: string;
      pinned: boolean;
      connectionId: string;
      database?: string;
      schema?: string;
      table: string;
      objectType: string;
      subView: 'data' | 'structure' | 'ddl';
    }
  | {
      id: string;
      kind: 'query';
      title: string;
      pinned: boolean;
      connectionId: string;
      database?: string;
      schema?: string;
      sql: string;
      savedQueryId?: string;
      initialHistoryEntry?: DatabaseHistoryEntry;
    };
