import type { ScriptTargetTier } from './site.ts';
import type { PluginRunLogEntry } from './plugins.ts';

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
