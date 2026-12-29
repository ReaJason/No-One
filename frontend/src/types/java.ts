import type { TrafficProfile } from './traffic.ts';
import type { PluginArgDefinition, PluginArgOption, PluginRunLogEntry } from './plugins.ts';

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
  | 'dubbo_exporter'
  | 'dubbo_service'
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
  requested_channel?: string;
  reuse_reason?: string;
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
  | 'dubbo_exporter'
  | 'dubbo_service'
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

export interface JavaContainerComponent {
  id: string;
  type: JavaContainerComponentType;
  context_path: string;
  scope: string;
  name: string;
  detail?: string;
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
  dubbo_exporter_count?: number;
  dubbo_service_count?: number;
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

export type JavaInspectorTamperStatus =
  | 'clean'
  | 'reconstituted_equivalent'
  | 'tampered'
  | 'partial';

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
  tamper_status?: JavaInspectorTamperStatus;
  raw_bytes_differ?: boolean;
  semantic_match?: boolean;
  checked_at?: string;
  disk_source_kind?: string;
  disk_source_path?: string;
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
