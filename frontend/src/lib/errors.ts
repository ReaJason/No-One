import type { LocaleMode } from '@/lib/locale';

export type ErrorContext =
  | 'site'
  | 'database'
  | 'filesystem'
  | 'privilege'
  | 'dotnet_exec'
  | 'java_exec'
  | 'java_inspector'
  | 'container'
  | 'terminal'
  | 'portscan'
  | 'recon'
  | 'http_repeater'
  | 'http_download'
  | 'javagen'
  | 'mcp'
  | 'generic';

export class ApiError extends Error {
  code: string;
  status: number;
  path?: string;
  context?: ErrorContext;
  failedIndex?: number;
  sqlState?: string;
  vendorCode?: string;
  details?: Record<string, unknown>;

  constructor(
    code: string,
    message: string,
    status: number,
    meta?: {
      path?: string;
      context?: ErrorContext;
      failedIndex?: number;
      sqlState?: string;
      vendorCode?: string;
      details?: Record<string, unknown>;
    }
  ) {
    super(message);
    this.name = 'ApiError';
    this.code = code;
    this.status = status;
    this.path = meta?.path;
    this.context = meta?.context;
    this.failedIndex = meta?.failedIndex;
    this.sqlState = meta?.sqlState;
    this.vendorCode = meta?.vendorCode;
    this.details = meta?.details;
  }
}

export type ErrorCategory =
  | 'connection_refused'
  | 'dns_failed'
  | 'timeout'
  | 'tls_failed'
  | 'auth_failed'
  | 'runtime_mismatch'
  | 'script_not_deployed'
  | 'proxy_failed'
  | 'redirect_blocked'
  | 'credential_rebind'
  | 'site_archived'
  | 'carrier_limit'
  | 'invalid_config'
  | 'permission_denied'
  | 'filesystem_error'
  | 'command_error'
  | 'plugin_error'
  | 'canceled'
  | 'network_error'
  | 'unknown';

export type ErrorActionKind =
  | 'retry'
  | 'open_settings'
  | 'confirm_credential'
  | 'redeploy_script'
  | 'check_proxy'
  | 'check_tls'
  | 'view_cached';

export interface AppError {
  category: ErrorCategory;
  code: string;
  context?: ErrorContext;
  isSiteTransportError?: boolean;
  title: string;
  summary: string;
  nextStep: string;
  nextSteps: string[];
  recommendedActions: ErrorActionKind[];
  technicalDetail: string;
  rawMessage?: string;
  retryable: boolean;
}

export interface ErrorLike {
  code?: string;
  message?: string;
  detail?: string;
  status?: number;
  path?: string;
  context?: ErrorContext;
  sqlState?: string;
  vendorCode?: string;
  sql_state?: string;
  vendor_code?: string;
}

export interface ClassifyErrorOptions {
  context?: ErrorContext;
}

export type ErrorInput = unknown;

interface LocalizedCopy {
  title: string;
  summary: string;
  nextSteps: string[];
}

interface ErrorDescriptor {
  category: ErrorCategory;
  recommendedActions: ErrorActionKind[];
  retryable: boolean;
  en: LocalizedCopy;
  zh: LocalizedCopy;
}

interface ExtractedError {
  code: string;
  message: string;
  status: number;
  path?: string;
  context?: ErrorContext;
  sqlState?: string;
  vendorCode?: string;
}

const BARE_CODE_RE = /^[a-z][a-z0-9_]*$/;
const BRACKET_CODE_RE = /^\[([a-z][a-z0-9_]*)\]\s*(.*)$/s;
const COLON_CODE_RE = /^([a-z][a-z0-9_]{2,}):\s+(.+)$/s;

export function deriveErrorContextFromPath(path?: string): ErrorContext | undefined {
  if (!path) return undefined;
  const clean = path.split('?')[0].toLowerCase();
  if (/\/sites\/[^/]+\/database(?:\/|$)/.test(clean)) return 'database';
  if (/\/sites\/[^/]+\/(?:files|fs|transfers)(?:\/|$)/.test(clean)) return 'filesystem';
  if (/\/sites\/[^/]+\/privilege(?:\/|$)/.test(clean)) return 'privilege';
  if (/\/sites\/[^/]+\/dotnet-exec(?:\/|$)/.test(clean)) return 'dotnet_exec';
  if (/\/sites\/[^/]+\/java-exec(?:\/|$)/.test(clean)) return 'java_exec';
  if (/\/sites\/[^/]+\/java-inspector(?:\/|$)/.test(clean)) return 'java_inspector';
  if (/\/sites\/[^/]+\/(?:java-container|dotnet-container)(?:\/|$)/.test(clean)) {
    return 'container';
  }
  if (/\/sites\/[^/]+\/(?:cmd|terminal)(?:\/|$)/.test(clean)) return 'terminal';
  if (/\/sites\/[^/]+\/portscan(?:\/|$)/.test(clean)) return 'portscan';
  if (/\/sites\/[^/]+\/(?:recon|procnet)(?:\/|$)/.test(clean)) return 'recon';
  if (/\/sites\/[^/]+\/http-repeater(?:\/|$)/.test(clean)) return 'http_repeater';
  if (/\/sites\/[^/]+\/http-download(?:\/|$)/.test(clean)) return 'http_download';
  if (/\/(?:generate|javagen|file-to-memory)(?:\/|$)/.test(clean)) return 'javagen';
  if (/\/mcp(?:\/|$)/.test(clean)) return 'mcp';
  if (/\/sites\/[^/]+(?:\/|$)/.test(clean)) return 'site';
  return undefined;
}

function extractError(input: ErrorInput): ExtractedError {
  if (input instanceof ApiError) {
    return {
      code: input.code.trim(),
      message: input.message.trim(),
      status: input.status,
      path: input.path,
      context: input.context,
      sqlState: input.sqlState,
      vendorCode: input.vendorCode,
    };
  }
  if (input instanceof Error) {
    if (input.name === 'AbortError') {
      return { code: 'canceled', message: input.message.trim(), status: 0 };
    }
    const msg = input.message.trim();
    if (input instanceof TypeError && /failed to fetch|networkerror|load failed/i.test(msg)) {
      return { code: 'network_error', message: msg, status: 0 };
    }
    return { code: 'unknown', message: msg, status: 0 };
  }
  if (typeof input === 'string') {
    const trimmed = input.trim();
    if (!trimmed) {
      return { code: 'unknown', message: '', status: 0 };
    }
    if (BARE_CODE_RE.test(trimmed)) {
      return { code: trimmed, message: '', status: 0 };
    }
    const bracketed = trimmed.match(BRACKET_CODE_RE);
    if (bracketed) {
      return { code: bracketed[1], message: bracketed[2].trim(), status: 0 };
    }
    const colonCoded = trimmed.match(COLON_CODE_RE);
    if (colonCoded && (EXACT_CODE_CATEGORY[colonCoded[1]] || CODE_COPY_OVERRIDES[colonCoded[1]])) {
      return { code: colonCoded[1], message: colonCoded[2].trim(), status: 0 };
    }
    return { code: 'unknown', message: trimmed, status: 0 };
  }
  if (input && typeof input === 'object') {
    const obj = input as ErrorLike;
    const code = typeof obj.code === 'string' ? obj.code.trim() : '';
    const rawMsg =
      typeof obj.message === 'string'
        ? obj.message
        : typeof obj.detail === 'string'
          ? obj.detail
          : '';
    const status = typeof obj.status === 'number' ? obj.status : 0;
    const sqlState =
      typeof obj.sqlState === 'string'
        ? obj.sqlState
        : typeof obj.sql_state === 'string'
          ? obj.sql_state
          : undefined;
    const vendorCode =
      typeof obj.vendorCode === 'string'
        ? obj.vendorCode
        : typeof obj.vendor_code === 'string'
          ? obj.vendor_code
          : undefined;
    return {
      code: code || 'unknown',
      message: rawMsg.trim(),
      status,
      path: typeof obj.path === 'string' ? obj.path : undefined,
      context: obj.context,
      sqlState,
      vendorCode,
    };
  }
  const message =
    typeof input === 'number' ||
    typeof input === 'boolean' ||
    typeof input === 'bigint' ||
    typeof input === 'symbol'
      ? String(input).trim()
      : '';
  return { code: 'unknown', message, status: 0 };
}

const DATABASE_AUTH_MSG_RE =
  /sqlexception|access denied for user|ora-01017|password authentication failed|public key retrieval|login failed for user|28000|28p01|sqlstate=/i;

const DATABASE_CONNECT_MSG_RE =
  /sqlexception|jdbc|odbc|pdo|ora-\d+|mysql|postgres|sqlserver|sqlite|notadb|database|communications link failure|connection to .+ refused/i;

const DATABASE_EXEC_MSG_RE =
  /sql|sqlite|jdbc|odbc|pdo|ora-\d+|mysql|postgres|sqlserver|hsqldb|derby|notadb|statement #\d+|syntax near|incomplete input|not a database|cannot commit|constraint|column "|relation "|table "|database session|active database sessions/i;

const NON_SITE_TRANSPORT_CONTEXTS: ReadonlySet<ErrorContext> = new Set([
  'database',
  'javagen',
  'recon',
  'portscan',
  'http_download',
  'http_repeater',
  'privilege',
]);

const NON_OFFLINE_CODES: ReadonlySet<string> = new Set([
  'javagen_timeout',
  'javagen_unavailable',
  'javagen_integrity_error',
  'connect_failed',
  'connection_lost',
  'session_not_found',
  'session_expired',
  'worker_affinity_lost',
  'scan_timeout',
  'dns_timeout',
  'query_timeout',
  'read_timeout',
  'exec_timeout',
  'elevation_timeout',
  'proxy_connect_failed',
  'http_status_error',
  'redirect_limit_exceeded',
]);

const EXACT_CODE_CATEGORY: Record<string, ErrorCategory> = {
  // Cancellation
  canceled: 'canceled',
  cancelled: 'canceled',
  export_cancelled: 'canceled',
  aborted: 'canceled',
  interrupted: 'canceled',

  // Site / Connector / Carrier / Proxy / Tunnel transport
  runtime_mismatch: 'runtime_mismatch',
  credential_unbound: 'credential_rebind',
  site_archived: 'site_archived',
  redirect_blocked: 'redirect_blocked',
  relay_redirect_blocked: 'redirect_blocked',
  payload_exceeds_carrier_limit: 'carrier_limit',
  proxy_carrier_capacity_insufficient: 'carrier_limit',
  proxy_failed: 'proxy_failed',
  proxy_connect_failed: 'proxy_failed',
  invalid_proxy: 'proxy_failed',
  proxy_conflict: 'invalid_config',
  proxy_site_not_found: 'invalid_config',
  proxy_site_unavailable: 'proxy_failed',
  proxy_site_unsupported: 'invalid_config',
  proxy_chain_cycle: 'invalid_config',
  proxy_chain_too_deep: 'invalid_config',
  site_in_use_as_proxy: 'invalid_config',
  proxy_hop_not_staged: 'proxy_failed',
  tunnel_hop_upgrade_required: 'proxy_failed',
  tunnel_proxy_listen_conflict: 'invalid_config',
  tunnel_denied: 'permission_denied',
  tunnel_route_blocked: 'permission_denied',
  tunnel_unsupported: 'plugin_error',
  tunnel_protocol_error: 'network_error',
  tunnel_invalid_argument: 'invalid_config',
  tunnel_dns_failed: 'dns_failed',
  tunnel_connect_timeout: 'timeout',
  tunnel_connect_refused: 'connection_refused',
  tunnel_network_unreachable: 'network_error',
  tunnel_host_unreachable: 'network_error',
  tunnel_connect_failed: 'network_error',
  tunnel_connection_reset: 'network_error',
  tunnel_io_failed: 'network_error',
  tunnel_idle_timeout: 'timeout',
  tunnel_stream_limit: 'plugin_error',
  tunnel_busy: 'plugin_error',
  tunnel_resource_exhausted: 'plugin_error',
  tunnel_queue_timeout: 'timeout',
  relay_pipeline_in_use: 'invalid_config',
  relay_invalid_pipeline: 'invalid_config',
  relay_step_failed: 'plugin_error',
  relay_extract_not_found: 'plugin_error',
  relay_http_failed: 'network_error',
  relay_response_too_large: 'plugin_error',
  relay_retry_exhausted: 'network_error',

  // Network / DNS / TLS / Timeout
  dns_failed: 'dns_failed',
  dns_error: 'dns_failed',
  resolve_failed: 'dns_failed',
  connection_refused: 'connection_refused',
  timeout: 'timeout',
  javagen_timeout: 'timeout',
  scan_timeout: 'timeout',
  dns_timeout: 'timeout',
  query_timeout: 'timeout',
  read_timeout: 'timeout',
  elevation_timeout: 'timeout',
  tls_verify_failed: 'tls_failed',
  tls_failed: 'tls_failed',
  tls_error: 'tls_failed',
  invalid_tls_ca: 'tls_failed',
  invalid_ca_cert: 'tls_failed',
  invalid_tls_fingerprint: 'invalid_config',

  // Auth & Permissions & Policy
  script_not_deployed: 'script_not_deployed',
  unauthenticated_response: 'auth_failed',
  credential_missing: 'auth_failed',
  unauthorized: 'auth_failed',
  auth_failed: 'auth_failed',
  forbidden_origin: 'permission_denied',
  forbidden_host: 'permission_denied',
  permission_denied: 'permission_denied',
  access_denied: 'permission_denied',
  scope_denied: 'permission_denied',
  authorization_required: 'permission_denied',
  authorization_expired: 'permission_denied',
  read_only_violation: 'permission_denied',
  mcp_proxy_site_unauthorized: 'permission_denied',
  opsec_blocked: 'permission_denied',
  path_outside_allowed_roots: 'permission_denied',
  allowed_roots_required: 'permission_denied',
  path_not_allowed: 'permission_denied',
  site_revoked: 'permission_denied',
  internal_plugin: 'permission_denied',

  // Validation / Config / Conflict
  invalid_endpoint: 'invalid_config',
  invalid_headers: 'invalid_config',
  invalid_query_params: 'invalid_config',
  invalid_input: 'invalid_config',
  invalid_argument: 'invalid_config',
  invalid_action: 'invalid_config',
  invalid_payload: 'invalid_config',
  invalid_path: 'invalid_config',
  invalid_range: 'invalid_config',
  invalid_type: 'invalid_config',
  invalid_scope: 'invalid_config',
  invalid_ip: 'invalid_config',
  invalid_ports: 'invalid_config',
  invalid_source: 'invalid_config',
  invalid_source_name: 'invalid_config',
  invalid_class_bytes: 'invalid_config',
  unsupported_target_release: 'invalid_config',
  source_too_large: 'invalid_config',
  too_many_classes: 'invalid_config',
  artifact_too_large: 'invalid_config',
  confirmation_required: 'invalid_config',
  platform_mismatch: 'invalid_config',
  unsupported_parent_context: 'invalid_config',
  unsupported_format: 'invalid_config',
  invalid_shell_path: 'invalid_config',
  invalid_command_template: 'invalid_config',
  conflict: 'invalid_config',
  constraint_violation: 'invalid_config',
  sql_syntax_error: 'invalid_config',
  data_type_error: 'invalid_config',
  object_not_found: 'invalid_config',
  transaction_state_error: 'invalid_config',
  transaction_conflict: 'plugin_error',
  traffic_profile_in_use: 'invalid_config',
  already_running: 'invalid_config',
  task_in_progress: 'invalid_config',
  too_many_tasks: 'plugin_error',
  idempotency_conflict: 'invalid_config',
  mcp_key_not_configured: 'invalid_config',
  mcp_start_failed: 'plugin_error',

  // Filesystem
  path_not_found: 'filesystem_error',
  dir_not_empty: 'filesystem_error',
  not_a_file: 'filesystem_error',
  not_a_directory: 'filesystem_error',
  already_exists: 'filesystem_error',
  output_exists: 'filesystem_error',
  unsafe_archive_entry: 'filesystem_error',
  corrupt_archive: 'filesystem_error',
  password_required: 'filesystem_error',
  invalid_password: 'filesystem_error',
  payload_too_large: 'filesystem_error',
  checksum_mismatch: 'filesystem_error',
  chunk_corrupted: 'filesystem_error',
  node_mismatch: 'filesystem_error',
  io_error: 'filesystem_error',
  max_bytes_exceeded: 'filesystem_error',
  resume_invalidated: 'filesystem_error',
  not_found: 'plugin_error',

  // Command / Terminal / PTY
  exec_disabled: 'command_error',
  exec_timeout: 'command_error',
  invalid_cwd: 'command_error',
  exec_failed: 'command_error',
  stream_unsupported: 'plugin_error',
  stream_not_upgraded: 'plugin_error',
  cmd_backend_jna_unavailable: 'plugin_error',

  // Privilege subsystem
  elevation_unsupported: 'plugin_error',
  elevation_required: 'permission_denied',
  capability_expired: 'plugin_error',
  token_stale: 'plugin_error',
  executor_lost: 'plugin_error',
  already_elevated: 'invalid_config',
  worker_busy: 'plugin_error',
  cannot_unelevate_existing_root: 'invalid_config',
  all_chains_failed: 'plugin_error',
  no_impersonation_privilege: 'permission_denied',
  spooler_stopped: 'plugin_error',
  efsrpc_unavailable: 'plugin_error',
  appx_service_unavailable: 'plugin_error',
  appx_unsupported_build: 'plugin_error',
  appx_unsupported_architecture: 'plugin_error',
  appx_rpc_unavailable: 'plugin_error',
  elevation_failed: 'plugin_error',

  // .NET Exec / Java Exec / Java Inspector
  connector_upgrade_required: 'plugin_error',
  roslyn_not_installed: 'plugin_error',
  compiler_unavailable: 'plugin_error',
  artifact_not_found: 'plugin_error',
  handle_not_found: 'plugin_error',
  bundle_not_found: 'plugin_error',
  handle_in_use: 'plugin_error',
  bundle_in_use: 'plugin_error',
  too_many_active_executions: 'plugin_error',
  zip_bomb_suspected: 'plugin_error',
  helper_staging_unavailable: 'plugin_error',
  helper_not_available: 'plugin_error',
  compile_failed: 'plugin_error',
  invoke_failed: 'plugin_error',
  thread_not_found: 'plugin_error',
  loader_not_found: 'plugin_error',
  class_not_found: 'plugin_error',
  root_not_found: 'plugin_error',
  path_not_resolvable: 'plugin_error',
  protected_thread: 'plugin_error',
  ambiguous_loader: 'plugin_error',
  ambiguous_thread: 'plugin_error',
  bytecode_too_large: 'plugin_error',
  unsupported: 'plugin_error',
  capability_unavailable: 'plugin_error',
  bytecode_unavailable: 'plugin_error',

  // Database
  driver_missing: 'plugin_error',
  driver_load_failed: 'plugin_error',
  driver_jvm_incompatible: 'plugin_error',
  driver_native_load_failed: 'plugin_error',
  driver_native_already_loaded: 'plugin_error',
  provider_missing: 'plugin_error',
  cli_missing: 'plugin_error',
  engine_unsupported: 'plugin_error',
  capability_unsupported: 'plugin_error',
  export_failed: 'plugin_error',
  connection_not_found: 'plugin_error',
  cursor_not_found: 'plugin_error',
  cursor_expired: 'plugin_error',

  // Containers
  container_not_detected: 'plugin_error',
  component_not_found: 'plugin_error',
  context_not_found: 'plugin_error',
  cannot_remove_basic_valve: 'plugin_error',
  cannot_remove_active_endpoint: 'plugin_error',
  immutable_component: 'plugin_error',
  protected_component: 'plugin_error',
  active_connector_component: 'plugin_error',
  unsupported_container_type: 'plugin_error',
  unsupported_operation: 'plugin_error',
  remove_failed: 'plugin_error',
  reaggregate_failed: 'plugin_error',
  container_error: 'plugin_error',
  decode_failed: 'plugin_error',

  // Plugins / Recon / PortScan / HTTP Download / Misc
  unsupported_runtime: 'plugin_error',
  unsupported_platform: 'plugin_error',
  unsupported_feature: 'plugin_error',
  net_disabled: 'plugin_error',
  com_unavailable: 'plugin_error',
  cache_unsupported: 'plugin_error',
  javagen_unavailable: 'plugin_error',
  javagen_integrity_error: 'plugin_error',
  abi_mismatch: 'plugin_error',
  operation_denied: 'plugin_error',
  result_too_large: 'plugin_error',
  port_scan_failed: 'plugin_error',
  scan_failed: 'plugin_error',
  plugin_not_staged: 'plugin_error',
  plugin_not_found: 'plugin_error',
  plugin_version_mismatch: 'plugin_error',
  plugin_exec_failed: 'plugin_error',
  digest_mismatch: 'plugin_error',
  shiro_not_detected: 'plugin_error',
  unsupported_session: 'plugin_error',
  display_not_found: 'plugin_error',
  collect_failed: 'plugin_error',
  audit_failed: 'plugin_error',
  request_failed: 'plugin_error',
  empty_response: 'plugin_error',
  http_status_error: 'plugin_error',
  redirect_limit_exceeded: 'plugin_error',
  task_not_found: 'plugin_error',
  no_route: 'plugin_error',
  unreachable: 'plugin_error',
  probe_failed: 'plugin_error',
  read_failed: 'plugin_error',
  write_failed: 'plugin_error',
  socket_error: 'plugin_error',
  ping_failed: 'plugin_error',
  desktop_unavailable: 'plugin_error',
  internal_error: 'unknown',

  // Transport / Session
  network_error: 'network_error',
  connection_failed: 'network_error',
  connect_failed: 'plugin_error',
  connection_lost: 'network_error',
  session_not_found: 'network_error',
  session_expired: 'network_error',
  worker_affinity_lost: 'network_error',
};

const MESSAGE_CATEGORY_RULES: ReadonlyArray<{
  category: ErrorCategory;
  test: (lower: string) => boolean;
}> = [
  {
    category: 'proxy_failed',
    test: (lower) =>
      /proxyconnect|proxy authentication required|407 proxy|bad proxy|error connecting to proxy/i.test(
        lower
      ) ||
      (/socks connect/i.test(lower) &&
        (!/connection refused/i.test(lower) || /dial tcp/i.test(lower))),
  },
  {
    category: 'dns_failed',
    test: (lower) =>
      /no such host|name or service not known|temporary failure in name resolution|server misbehaving|lookup .+:/i.test(
        lower
      ),
  },
  {
    category: 'connection_refused',
    test: (lower) => /connection refused|actively refused|econnrefused/i.test(lower),
  },
  {
    category: 'timeout',
    test: (lower) =>
      /deadline exceeded|client\.timeout|i\/o timeout|timed out|etimedout/i.test(lower),
  },
  {
    category: 'tls_failed',
    test: (lower) => /x509:|tls:|certificate|unknown authority|record header/i.test(lower),
  },
  {
    category: 'network_error',
    test: (lower) =>
      /connection reset by peer|broken pipe|unexpected eof|network is unreachable|host is unreachable|no route to host|failed to fetch|socket is closed|connection lost|server closed the connection/i.test(
        lower
      ),
  },
];

function matchMessageCategory(lower: string): ErrorCategory | null {
  if (!lower) return null;
  for (const rule of MESSAGE_CATEGORY_RULES) {
    if (rule.test(lower)) return rule.category;
  }
  return null;
}

function resolveContext(extracted: ExtractedError, explicit?: ErrorContext): ErrorContext {
  if (explicit) return explicit;
  if (extracted.context) return extracted.context;
  const fromPath = deriveErrorContextFromPath(extracted.path);
  if (fromPath) return fromPath;
  if (extracted.sqlState || extracted.vendorCode) return 'database';
  if (extracted.code === 'auth_failed' && DATABASE_AUTH_MSG_RE.test(extracted.message)) {
    return 'database';
  }
  if (extracted.code === 'connect_failed' && DATABASE_CONNECT_MSG_RE.test(extracted.message)) {
    return 'database';
  }
  if (extracted.code === 'exec_failed' && DATABASE_EXEC_MSG_RE.test(extracted.message)) {
    return 'database';
  }
  if (extracted.code.startsWith('javagen_')) return 'javagen';
  return 'generic';
}

function resolveCategory(
  code: string,
  message: string,
  status: number,
  context: ErrorContext
): ErrorCategory {
  const lower = message.toLowerCase();

  if (code === 'unauthenticated_response' && /\bhttp\s+(404|405|410)\b/i.test(lower)) {
    return 'script_not_deployed';
  }

  if (code === 'not_found' && context === 'filesystem') {
    return 'filesystem_error';
  }

  if (code === 'payload_too_large' && context !== 'filesystem' && context !== 'generic') {
    return 'plugin_error';
  }

  const fromCode = EXACT_CODE_CATEGORY[code];
  if (fromCode && fromCode !== 'network_error') {
    return fromCode;
  }

  if (code === 'network_error' || code === 'connection_failed' || !fromCode) {
    const fromMessage = matchMessageCategory(lower);
    if (fromMessage) {
      return fromMessage;
    }
  }

  if (fromCode) return fromCode;
  if (status === 401) return 'auth_failed';
  if (status === 403 && (!code || code === 'unknown' || code === 'http_error')) {
    return 'permission_denied';
  }
  return 'unknown';
}

const CATEGORY_DESCRIPTORS: Record<ErrorCategory, ErrorDescriptor> = {
  connection_refused: {
    category: 'connection_refused',
    recommendedActions: ['retry', 'open_settings', 'view_cached'],
    retryable: true,
    en: {
      title: 'Connection Refused',
      summary: 'Target refused connection.',
      nextSteps: ['Check service, port, and firewall.'],
    },
    zh: {
      title: '连接被拒绝',
      summary: '目标拒绝连接。',
      nextSteps: ['检查服务、端口与防火墙。'],
    },
  },
  dns_failed: {
    category: 'dns_failed',
    recommendedActions: ['open_settings', 'check_proxy', 'retry'],
    retryable: true,
    en: {
      title: 'DNS Failed',
      summary: 'Hostname unresolved.',
      nextSteps: ['Check host, use IP, or set proxy.'],
    },
    zh: {
      title: 'DNS 失败',
      summary: '域名无法解析。',
      nextSteps: ['核对域名、改用 IP 或配代理。'],
    },
  },
  timeout: {
    category: 'timeout',
    recommendedActions: ['retry', 'open_settings', 'view_cached'],
    retryable: true,
    en: {
      title: 'Timed Out',
      summary: 'Target timed out.',
      nextSteps: ['Check network, proxy, and retry.'],
    },
    zh: {
      title: '连接超时',
      summary: '目标响应超时。',
      nextSteps: ['检查网络与代理后重试。'],
    },
  },
  tls_failed: {
    category: 'tls_failed',
    recommendedActions: ['check_tls', 'open_settings', 'retry'],
    retryable: true,
    en: {
      title: 'TLS Failed',
      summary: 'Cert or TLS handshake failed.',
      nextSteps: ['Import CA PEM or relax TLS verify.'],
    },
    zh: {
      title: 'TLS 失败',
      summary: '证书或握手失败。',
      nextSteps: ['导入 CA 或关闭严格校验。'],
    },
  },
  auth_failed: {
    category: 'auth_failed',
    recommendedActions: ['redeploy_script', 'open_settings', 'retry'],
    retryable: false,
    en: {
      title: 'Auth Failed',
      summary: 'The target did not complete NNEP/5.0 authentication.',
      nextSteps: ['Check PSK/profile or redeploy.'],
    },
    zh: {
      title: '认证失败',
      summary: '目标未通过 NNEP/5.0 协议认证握手。',
      nextSteps: ['核对 PSK/模板或重部署。'],
    },
  },
  runtime_mismatch: {
    category: 'runtime_mismatch',
    recommendedActions: ['open_settings', 'redeploy_script'],
    retryable: false,
    en: {
      title: 'Runtime Mismatch',
      summary: 'Reported runtime differs.',
      nextSteps: ['Fix runtime or redeploy.'],
    },
    zh: {
      title: '运行时不符',
      summary: '目标运行时与配置不符。',
      nextSteps: ['修改运行时或重部署。'],
    },
  },
  script_not_deployed: {
    category: 'script_not_deployed',
    recommendedActions: ['redeploy_script', 'open_settings', 'retry'],
    retryable: false,
    en: {
      title: 'Connector Missing',
      summary: 'HTTP 404/405; no connector.',
      nextSteps: ['Check deploy, URL, and gate.'],
    },
    zh: {
      title: '连接器未部署',
      summary: '返回 404/405，未命中连接器。',
      nextSteps: ['核对部署、路径与门控。'],
    },
  },
  proxy_failed: {
    category: 'proxy_failed',
    recommendedActions: ['check_proxy', 'open_settings', 'retry'],
    retryable: true,
    en: {
      title: 'Proxy Failed',
      summary: 'Proxy unreachable or auth failed.',
      nextSteps: ['Check or clear proxy settings.'],
    },
    zh: {
      title: '代理失败',
      summary: '代理不可达或认证失败。',
      nextSteps: ['核对或清空代理。'],
    },
  },
  redirect_blocked: {
    category: 'redirect_blocked',
    recommendedActions: ['open_settings'],
    retryable: false,
    en: {
      title: 'Redirect Blocked',
      summary: 'HTTP redirect blocked.',
      nextSteps: ['Use final destination URL.'],
    },
    zh: {
      title: '重定向拦截',
      summary: '已禁止 HTTP 重定向。',
      nextSteps: ['改用最终地址。'],
    },
  },
  credential_rebind: {
    category: 'credential_rebind',
    recommendedActions: ['confirm_credential', 'open_settings'],
    retryable: false,
    en: {
      title: 'Rebind Required',
      summary: 'URL changed; PSK unconfirmed.',
      nextSteps: ['Confirm binding or rotate key.'],
    },
    zh: {
      title: '需重绑凭据',
      summary: '地址已变，PSK 未确认。',
      nextSteps: ['确认绑定或轮换密钥。'],
    },
  },
  site_archived: {
    category: 'site_archived',
    recommendedActions: ['view_cached'],
    retryable: false,
    en: {
      title: 'Site Archived',
      summary: 'Live ops disabled.',
      nextSteps: ['Unarchive or view cache.'],
    },
    zh: {
      title: '站点已归档',
      summary: '已禁用远端操作。',
      nextSteps: ['取消归档或看缓存。'],
    },
  },
  carrier_limit: {
    category: 'carrier_limit',
    recommendedActions: ['open_settings'],
    retryable: false,
    en: {
      title: 'Carrier Limit',
      summary: 'Payload > 4 KiB non-body limit.',
      nextSteps: ['Use body carrier or preinstalled plugin.'],
    },
    zh: {
      title: '超出载体上限',
      summary: '载荷超非 Body 4 KiB 上限。',
      nextSteps: ['改用 Body 载体或预装插件。'],
    },
  },
  invalid_config: {
    category: 'invalid_config',
    recommendedActions: ['open_settings'],
    retryable: false,
    en: {
      title: 'Invalid Config',
      summary: 'Invalid or conflicting settings.',
      nextSteps: ['Fix highlighted fields.'],
    },
    zh: {
      title: '配置无效',
      summary: '参数无效或冲突。',
      nextSteps: ['修正高亮项。'],
    },
  },
  permission_denied: {
    category: 'permission_denied',
    recommendedActions: [],
    retryable: false,
    en: {
      title: 'Permission Denied',
      summary: 'Access denied by target or system.',
      nextSteps: ['Check target permissions and ownership.'],
    },
    zh: {
      title: '权限不足',
      summary: '目标或系统拒绝访问。',
      nextSteps: ['核对目标权限与访问控制。'],
    },
  },
  filesystem_error: {
    category: 'filesystem_error',
    recommendedActions: ['retry'],
    retryable: false,
    en: {
      title: 'File Error',
      summary: 'Remote FS rejected action.',
      nextSteps: ['Check path, refresh, retry.'],
    },
    zh: {
      title: '文件错误',
      summary: '远端文件系统拒绝操作。',
      nextSteps: ['核对路径并刷新重试。'],
    },
  },
  command_error: {
    category: 'command_error',
    recommendedActions: ['retry'],
    retryable: false,
    en: {
      title: 'Command Execution Failed',
      summary: 'Remote command failed.',
      nextSteps: ['Check perms, cwd, or timeout.'],
    },
    zh: {
      title: '命令执行失败',
      summary: '远端命令失败。',
      nextSteps: ['检查权限、目录或超时。'],
    },
  },
  plugin_error: {
    category: 'plugin_error',
    recommendedActions: ['retry'],
    retryable: false,
    en: {
      title: 'Plugin Failed',
      summary: 'Plugin action failed.',
      nextSteps: ['Check compatibility or details.'],
    },
    zh: {
      title: '插件失败',
      summary: '插件操作失败。',
      nextSteps: ['核对兼容性或查看详情。'],
    },
  },
  canceled: {
    category: 'canceled',
    recommendedActions: ['retry'],
    retryable: true,
    en: {
      title: 'Canceled',
      summary: 'Operation canceled.',
      nextSteps: ['Retry when ready.'],
    },
    zh: {
      title: '已取消',
      summary: '操作已中止。',
      nextSteps: ['需要时重试。'],
    },
  },
  network_error: {
    category: 'network_error',
    recommendedActions: ['retry', 'open_settings', 'view_cached'],
    retryable: true,
    en: {
      title: 'Network Error',
      summary: 'Connection lost.',
      nextSteps: ['Check network/proxy or view cache.'],
    },
    zh: {
      title: '网络连接异常',
      summary: '连接中断。',
      nextSteps: ['检查网络/代理或看缓存。'],
    },
  },
  unknown: {
    category: 'unknown',
    recommendedActions: ['retry'],
    retryable: true,
    en: {
      title: 'Request Failed',
      summary: 'Unexpected error.',
      nextSteps: ['Retry or check details.'],
    },
    zh: {
      title: '操作失败',
      summary: '未知错误。',
      nextSteps: ['重试或查看详情。'],
    },
  },
};

const CODE_COPY_OVERRIDES: Record<string, { en: LocalizedCopy; zh: LocalizedCopy }> = {
  unauthorized: {
    en: {
      title: 'Session Expired',
      summary: 'Session token missing or expired.',
      nextSteps: ['Reload or restart dev session.'],
    },
    zh: {
      title: '会话失效',
      summary: '会话令牌缺失或过期。',
      nextSteps: ['刷新或重建会话。'],
    },
  },
  forbidden_origin: {
    en: {
      title: 'Origin Rejected',
      summary: 'Page Origin blocked.',
      nextSteps: ['Use backend loopback dev_url.'],
    },
    zh: {
      title: '来源被拒',
      summary: '页面 Origin 被拒绝。',
      nextSteps: ['改用后端回环地址。'],
    },
  },
  forbidden_host: {
    en: {
      title: 'Host Rejected',
      summary: 'Non-loopback Host blocked.',
      nextSteps: ['Use 127.0.0.1, localhost, or [::1].'],
    },
    zh: {
      title: 'Host 被拒',
      summary: '仅限回环 Host 访问。',
      nextSteps: ['使用 127.0.0.1 / localhost。'],
    },
  },
  credential_missing: {
    en: {
      title: 'PSK Missing',
      summary: 'Site PSK not in local DB.',
      nextSteps: ['Rotate key and redeploy.'],
    },
    zh: {
      title: '凭据缺失',
      summary: '本地库缺少站点 PSK。',
      nextSteps: ['轮换密钥并重部署。'],
    },
  },
  scope_denied: {
    en: {
      title: 'MCP Scope Denied',
      summary: 'Denied by MCP scope policy.',
      nextSteps: ['Check MCP token scopes for this site.'],
    },
    zh: {
      title: 'MCP 范围受限',
      summary: 'MCP 授权范围拒绝此操作。',
      nextSteps: ['核对该站点的 MCP 令牌范围。'],
    },
  },
  authorization_required: {
    en: {
      title: 'Authorization Required',
      summary: 'Explicit authorization is required for this action.',
      nextSteps: ['Grant the required permission or scope and retry.'],
    },
    zh: {
      title: '需要授权',
      summary: '此操作需要显式授权。',
      nextSteps: ['授予所需权限或范围后重试。'],
    },
  },
  authorization_expired: {
    en: {
      title: 'Authorization Expired',
      summary: 'Temporary authorization has expired.',
      nextSteps: ['Re-authorize and retry.'],
    },
    zh: {
      title: '授权已过期',
      summary: '临时授权已过期。',
      nextSteps: ['重新授权后重试。'],
    },
  },
  mcp_proxy_site_unauthorized: {
    en: {
      title: 'MCP Proxy Unauthorized',
      summary: 'MCP policy does not allow using this site as a proxy.',
      nextSteps: ['Authorize the proxy site in MCP settings.'],
    },
    zh: {
      title: 'MCP 代理未授权',
      summary: 'MCP 策略未授权将该站点作为代理。',
      nextSteps: ['在 MCP 设置中授权该代理站点。'],
    },
  },
  opsec_blocked: {
    en: {
      title: 'Blocked by OPSEC Policy',
      summary: 'Action blocked by local OPSEC guard.',
      nextSteps: ['Adjust local OPSEC rules or run after confirming.'],
    },
    zh: {
      title: 'OPSEC 策略拦截',
      summary: '本地 OPSEC 防护策略拦截了此操作。',
      nextSteps: ['调整本地 OPSEC 规则或确认后执行。'],
    },
  },
  path_outside_allowed_roots: {
    en: {
      title: 'Path Outside Allowed Roots',
      summary: 'Target path is outside configured allowed_roots.',
      nextSteps: ['Use an allowed path or update allowed_roots policy.'],
    },
    zh: {
      title: '路径超出白名单',
      summary: '目标路径超出已配置的 allowed_roots 范围。',
      nextSteps: ['改用允许目录或更新 allowed_roots 配置。'],
    },
  },
  allowed_roots_required: {
    en: {
      title: 'Allowed Roots Required',
      summary: 'Policy requires allowed_roots to be configured first.',
      nextSteps: ['Configure allowed_roots for this site and retry.'],
    },
    zh: {
      title: '需配置目录白名单',
      summary: '当前策略要求先配置 allowed_roots。',
      nextSteps: ['为该站点配置 allowed_roots 后重试。'],
    },
  },
  path_not_allowed: {
    en: {
      title: 'Path Not Allowed',
      summary: 'Access to this path is restricted by policy.',
      nextSteps: ['Choose an allowed path and retry.'],
    },
    zh: {
      title: '路径受限',
      summary: '当前策略不允许访问该路径。',
      nextSteps: ['改选允许范围内的路径重试。'],
    },
  },
  site_revoked: {
    en: {
      title: 'Site Revoked',
      summary: 'Site access has been revoked.',
      nextSteps: ['Re-enable or redeploy the site connector.'],
    },
    zh: {
      title: '站点已吊销',
      summary: '该站点访问已被吊销。',
      nextSteps: ['重新启用或重新部署站点连接器。'],
    },
  },
  internal_plugin: {
    en: {
      title: 'Internal Plugin Protected',
      summary: 'Internal system plugin cannot be invoked directly.',
      nextSteps: ['Use the dedicated feature panel instead.'],
    },
    zh: {
      title: '内部插件受保护',
      summary: '内部系统插件不允许通过通用接口直接调用。',
      nextSteps: ['请使用对应的专用功能入口。'],
    },
  },
  tunnel_proxy_listen_conflict: {
    en: {
      title: 'Port Conflict',
      summary: 'Listen address in use.',
      nextSteps: ['Change port or set 0.'],
    },
    zh: {
      title: '端口冲突',
      summary: '监听端口已被占用。',
      nextSteps: ['换端口或填 0 自动分配。'],
    },
  },
  tunnel_denied: {
    en: {
      title: 'Tunnel Denied',
      summary: 'Blocked by hop egress policy.',
      nextSteps: ['Check hop allow/deny rules.'],
    },
    zh: {
      title: '出口拦截',
      summary: '上游隧道策略拒绝。',
      nextSteps: ['核对上游黑白名单。'],
    },
  },
  tunnel_route_blocked: {
    en: {
      title: 'Route Blocked',
      summary: 'Target route blocked by egress policy.',
      nextSteps: ['Check hop allow/deny rules.'],
    },
    zh: {
      title: '路由被拦截',
      summary: '目标路由被出口策略拒绝。',
      nextSteps: ['核对出口黑白名单规则。'],
    },
  },
  invalid_proxy: {
    en: {
      title: 'Invalid Proxy',
      summary: 'Malformed proxy URL.',
      nextSteps: ['Use http/https/socks5(h)://host:port.'],
    },
    zh: {
      title: '代理无效',
      summary: '代理地址格式错误。',
      nextSteps: ['填协议与主机端口。'],
    },
  },
  invalid_ca_cert: {
    en: {
      title: 'Invalid CA',
      summary: 'Cannot parse CA PEM.',
      nextSteps: ['Paste X.509 PEM or clear.'],
    },
    zh: {
      title: 'CA 无效',
      summary: '无法解析 CA PEM。',
      nextSteps: ['粘贴有效 PEM 或清空。'],
    },
  },
  invalid_endpoint: {
    en: {
      title: 'Invalid URL',
      summary: 'Endpoint URL malformed.',
      nextSteps: ['Use full http(s)/ws(s) URL.'],
    },
    zh: {
      title: '地址无效',
      summary: '接入地址格式错误。',
      nextSteps: ['填完整 http(s)/ws(s) 地址。'],
    },
  },
  invalid_headers: {
    en: {
      title: 'Invalid Headers',
      summary: 'Bad name or reserved header.',
      nextSteps: ['Fix names; avoid reserved headers.'],
    },
    zh: {
      title: '请求头无效',
      summary: '含非法字符或保留头。',
      nextSteps: ['修正名称，勿覆写保留头。'],
    },
  },
  conflict: {
    en: {
      title: 'Conflict',
      summary: 'Name already exists.',
      nextSteps: ['Use another name.'],
    },
    zh: {
      title: '资源冲突',
      summary: '名称已存在。',
      nextSteps: ['更换名称。'],
    },
  },
  already_running: {
    en: {
      title: 'Already Running',
      summary: 'Task already active.',
      nextSteps: ['Wait and refresh.'],
    },
    zh: {
      title: '任务运行中',
      summary: '已有进行中任务。',
      nextSteps: ['完成后刷新。'],
    },
  },
  path_not_found: {
    en: {
      title: 'Path Not Found',
      summary: 'Path does not exist.',
      nextSteps: ['Check path or refresh.'],
    },
    zh: {
      title: '路径不存在',
      summary: '目标路径不存在。',
      nextSteps: ['核对路径或刷新。'],
    },
  },
  not_found: {
    en: {
      title: 'Not Found',
      summary: 'Requested resource or object was not found.',
      nextSteps: ['Check target path, asset, or handle and retry.'],
    },
    zh: {
      title: '未找到资源',
      summary: '请求的资源、句柄或对象不存在。',
      nextSteps: ['核对路径、资源或句柄后重试。'],
    },
  },
  dir_not_empty: {
    en: {
      title: 'Dir Not Empty',
      summary: 'Directory has items.',
      nextSteps: ['Enable recursive delete.'],
    },
    zh: {
      title: '目录非空',
      summary: '目录内仍有文件。',
      nextSteps: ['勾选递归删除。'],
    },
  },
  not_a_file: {
    en: {
      title: 'Is Directory',
      summary: 'Path is a directory.',
      nextSteps: ['Open dir or pick file.'],
    },
    zh: {
      title: '目标为目录',
      summary: '所选路径为目录。',
      nextSteps: ['进入目录或改选文件。'],
    },
  },
  not_a_directory: {
    en: {
      title: 'Not Directory',
      summary: 'Path is not a directory.',
      nextSteps: ['Enter a directory path.'],
    },
    zh: {
      title: '目标非目录',
      summary: '路径不是目录。',
      nextSteps: ['输入有效目录路径。'],
    },
  },
  already_exists: {
    en: {
      title: 'Already Exists',
      summary: 'Destination exists.',
      nextSteps: ['Change path or enable overwrite.'],
    },
    zh: {
      title: '目标已存在',
      summary: '目标存在且未开覆盖。',
      nextSteps: ['改路径或启用覆盖。'],
    },
  },
  output_exists: {
    en: {
      title: 'Output Exists',
      summary: 'Output file already exists.',
      nextSteps: ['Change output path or enable overwrite.'],
    },
    zh: {
      title: '输出文件已存在',
      summary: '输出文件已存在且未开启覆盖。',
      nextSteps: ['更换输出路径或启用覆盖。'],
    },
  },
  unsafe_archive_entry: {
    en: {
      title: 'Unsafe Archive',
      summary: 'Unsafe entries blocked extraction.',
      nextSteps: ['Repackage with relative paths.'],
    },
    zh: {
      title: '归档不安全',
      summary: '检测到越界或非法条目。',
      nextSteps: ['改用相对路径重打包。'],
    },
  },
  corrupt_archive: {
    en: {
      title: 'Corrupt Archive',
      summary: 'Invalid ZIP structure.',
      nextSteps: ['Verify or re-upload ZIP.'],
    },
    zh: {
      title: '归档损坏',
      summary: 'ZIP 校验失败。',
      nextSteps: ['核对或重新上传。'],
    },
  },
  password_required: {
    en: {
      title: 'Password Required',
      summary: 'Encrypted ZIP needs password.',
      nextSteps: ['Enter password and retry.'],
    },
    zh: {
      title: '需要密码',
      summary: '加密 ZIP 需密码。',
      nextSteps: ['输入密码后重试。'],
    },
  },
  invalid_password: {
    en: {
      title: 'Wrong Password',
      summary: 'ZipCrypto check failed.',
      nextSteps: ['Check password and retry.'],
    },
    zh: {
      title: '密码错误',
      summary: 'ZipCrypto 校验失败。',
      nextSteps: ['核对密码重试。'],
    },
  },
  invalid_shell_path: {
    en: {
      title: 'Invalid Shell Path',
      summary: 'Need absolute path ≤ 1024 B.',
      nextSteps: ['Fix in Terminal Options.'],
    },
    zh: {
      title: 'Shell 路径无效',
      summary: '须绝对路径且 ≤ 1024 B。',
      nextSteps: ['在终端选项中修正。'],
    },
  },
  invalid_command_template: {
    en: {
      title: 'Invalid Template',
      summary: 'Need {{command}}/{{cmd}} ≤ 8192 B.',
      nextSteps: ['Fix in Terminal Options.'],
    },
    zh: {
      title: '模板无效',
      summary: '须含 {{command}}/{{cmd}} 且 ≤ 8192 B。',
      nextSteps: ['在终端选项中修正。'],
    },
  },
  unsupported_format: {
    en: {
      title: 'Unsupported Format',
      summary: 'Unsupported ZIP codec/layout.',
      nextSteps: ['Use Store/Deflate ZIP.'],
    },
    zh: {
      title: '格式不支持',
      summary: '不支持该压缩/加密格式。',
      nextSteps: ['改用标准 Store/Deflate ZIP。'],
    },
  },
  payload_too_large: {
    en: {
      title: 'Payload Too Large',
      summary: 'Content or payload exceeds size limit.',
      nextSteps: ['Reduce size or check details for guidance.'],
    },
    zh: {
      title: '载荷过大',
      summary: '内容或请求载荷超出大小限制。',
      nextSteps: ['缩小体积或查看详情中的建议。'],
    },
  },
  checksum_mismatch: {
    en: {
      title: 'Checksum Mismatch',
      summary: 'SHA-256 check failed.',
      nextSteps: ['Retry transfer.'],
    },
    zh: {
      title: '校验失败',
      summary: 'SHA-256 校验失败。',
      nextSteps: ['重新传输。'],
    },
  },
  exec_disabled: {
    en: {
      title: 'Exec Disabled',
      summary: 'Shell exec blocked.',
      nextSteps: ['Check runtime policy.'],
    },
    zh: {
      title: '命令受限',
      summary: '运行时禁用命令执行。',
      nextSteps: ['检查安全策略。'],
    },
  },
  exec_timeout: {
    en: {
      title: 'Command Timeout',
      summary: 'Exceeded timeout.',
      nextSteps: ['Raise timeout or shorten cmd.'],
    },
    zh: {
      title: '命令超时',
      summary: '执行超出时限。',
      nextSteps: ['调大超时或缩短命令。'],
    },
  },
  invalid_cwd: {
    en: {
      title: 'Invalid CWD',
      summary: 'Directory not found.',
      nextSteps: ['Switch to valid path.'],
    },
    zh: {
      title: '目录无效',
      summary: '工作目录不存在。',
      nextSteps: ['切换有效目录。'],
    },
  },
  stream_unsupported: {
    en: {
      title: 'Streaming Unsupported',
      summary: 'Target connector does not support interactive streaming.',
      nextSteps: ['Use command mode or upgrade connector transport.'],
    },
    zh: {
      title: '不支持流式通道',
      summary: '当前连接器不支持交互式流式传输。',
      nextSteps: ['改用命令模式或升级连接器传输通道。'],
    },
  },
  stream_not_upgraded: {
    en: {
      title: 'Stream Not Upgraded',
      summary: 'Interactive stream failed to upgrade.',
      nextSteps: ['Retry or switch to command mode.'],
    },
    zh: {
      title: '流式升级失败',
      summary: '交互式流通道未成功升级。',
      nextSteps: ['重试或切换至命令模式。'],
    },
  },
  cmd_backend_jna_unavailable: {
    en: {
      title: 'JNA Backend Unavailable',
      summary: 'Target JVM lacks JNA classes for this command backend.',
      nextSteps: ['Switch command backend to ProcessBuilder or Runtime.exec.'],
    },
    zh: {
      title: 'JNA 后端不可用',
      summary: '目标 JVM 缺少 JNA 依赖，无法使用该命令执行后端。',
      nextSteps: ['切换回 ProcessBuilder 或 Runtime.exec 后端。'],
    },
  },
  unsupported_runtime: {
    en: {
      title: 'Unsupported Runtime',
      summary: 'Not supported on this runtime.',
      nextSteps: ['Pick a compatible runtime or plugin.'],
    },
    zh: {
      title: '运行时不支持',
      summary: '当前运行时不支持此功能。',
      nextSteps: ['改选兼容的运行时或插件。'],
    },
  },
  unsupported_platform: {
    en: {
      title: 'Unsupported Platform',
      summary: 'Not supported on target operating system.',
      nextSteps: ['Run this feature only on supported target platforms.'],
    },
    zh: {
      title: '目标平台不支持',
      summary: '当前目标操作系统不支持此功能。',
      nextSteps: ['仅在支持的操作系统目标上执行。'],
    },
  },
  unsupported_feature: {
    en: {
      title: 'Feature Unsupported',
      summary: 'Target connector or runtime does not support this feature.',
      nextSteps: ['Check target capabilities or upgrade connector.'],
    },
    zh: {
      title: '功能不支持',
      summary: '当前连接器或目标运行时不支持此特性。',
      nextSteps: ['检查目标能力或升级连接器。'],
    },
  },
  net_disabled: {
    en: {
      title: 'Network Capability Disabled',
      summary: 'Outbound network calls are disabled on target runtime.',
      nextSteps: ['Check target runtime network restrictions.'],
    },
    zh: {
      title: '网络能力受限',
      summary: '目标运行时禁用了出网网络能力。',
      nextSteps: ['检查目标运行时网络限制策略。'],
    },
  },
  com_unavailable: {
    en: {
      title: 'COM Component Unavailable',
      summary: 'Required Windows COM component is unavailable on target.',
      nextSteps: ['Check target COM availability or use another method.'],
    },
    zh: {
      title: 'COM 组件不可用',
      summary: '目标缺少所需的 Windows COM 组件。',
      nextSteps: ['检查目标 COM 环境或改用其他方式。'],
    },
  },
  cache_unsupported: {
    en: {
      title: 'Cache Unsupported',
      summary: 'Stateless runtime has no cache.',
      nextSteps: ['Invoke directly.'],
    },
    zh: {
      title: '不支持缓存',
      summary: '无状态运行时无常驻缓存。',
      nextSteps: ['直接调用即可。'],
    },
  },
  javagen_unavailable: {
    en: {
      title: 'JavaGen Missing',
      summary: 'Local JavaGen unavailable.',
      nextSteps: ['Use Builtin or check local JRE.'],
    },
    zh: {
      title: 'JavaGen 不可用',
      summary: '缺少本地 JavaGen 环境。',
      nextSteps: ['改用内置或检查本地 JRE。'],
    },
  },
  javagen_timeout: {
    en: {
      title: 'JavaGen Timed Out',
      summary: 'Local JavaGen process timed out.',
      nextSteps: ['Retry or check local JRE performance.'],
    },
    zh: {
      title: 'JavaGen 超时',
      summary: '本地 JavaGen 生成超时。',
      nextSteps: ['重试或检查本地 JRE 运行状态。'],
    },
  },
  javagen_integrity_error: {
    en: {
      title: 'JavaGen Integrity Error',
      summary: 'Local JavaGen binary integrity verification failed.',
      nextSteps: ['Rebuild or reinstall JavaGen assets.'],
    },
    zh: {
      title: 'JavaGen 校验失败',
      summary: '本地 JavaGen 完整性校验未通过。',
      nextSteps: ['重新构建或修复 JavaGen 资源。'],
    },
  },
  invalid_ip: {
    en: {
      title: 'Invalid Target',
      summary: 'Bad IP or hostname.',
      nextSteps: ['Enter IP/host without scheme.'],
    },
    zh: {
      title: '目标无效',
      summary: 'IP 或主机名无效。',
      nextSteps: ['输入纯 IP 或主机名。'],
    },
  },
  invalid_ports: {
    en: {
      title: 'Invalid Ports',
      summary: 'Bad syntax or > 1024 ports.',
      nextSteps: ['Use 1–65535 list (≤ 1024).'],
    },
    zh: {
      title: '端口无效',
      summary: '语法错或超 1024 端口。',
      nextSteps: ['1–65535 区间，最多 1024 个。'],
    },
  },
  port_scan_failed: {
    en: {
      title: 'Scan Failed',
      summary: 'Remote port scan failed.',
      nextSteps: ['Reduce ports/concurrency and retry.'],
    },
    zh: {
      title: '扫描失败',
      summary: '远端端口探测失败。',
      nextSteps: ['减少端口或并发后重试。'],
    },
  },
  scan_failed: {
    en: {
      title: 'Scan Failed',
      summary: 'Remote target probe failed.',
      nextSteps: ['Check target address, reduce concurrency, and retry.'],
    },
    zh: {
      title: '扫描失败',
      summary: '远端探测执行失败。',
      nextSteps: ['核对目标地址，降低并发后重试。'],
    },
  },
  scan_timeout: {
    en: {
      title: 'Scan Timed Out',
      summary: 'Remote scan exceeded timeout budget.',
      nextSteps: ['Increase timeout or reduce target ports.'],
    },
    zh: {
      title: '扫描超时',
      summary: '远端扫描超出超时限制。',
      nextSteps: ['调大超时时间或缩减端口范围。'],
    },
  },
  resolve_failed: {
    en: {
      title: 'Target DNS Failed',
      summary: 'Target host failed to resolve hostname.',
      nextSteps: ['Use IP address or check target DNS configuration.'],
    },
    zh: {
      title: '目标域名解析失败',
      summary: '目标端无法解析该域名。',
      nextSteps: ['改用 IP 地址或检查目标端 DNS 配置。'],
    },
  },
  traffic_profile_in_use: {
    en: {
      title: 'Profile In Use',
      summary: 'Bound by sites; locked.',
      nextSteps: ['Clone or rebind sites first.'],
    },
    zh: {
      title: '模板使用中',
      summary: '已被引用，操作已锁。',
      nextSteps: ['克隆修改或先解绑站点。'],
    },
  },
  relay_pipeline_in_use: {
    en: {
      title: 'Relay In Use',
      summary: 'Relay pipeline is referenced by active sites.',
      nextSteps: ['Unbind referencing sites first.'],
    },
    zh: {
      title: '中继链路使用中',
      summary: '该中继链路仍被站点引用。',
      nextSteps: ['请先解绑引用站点。'],
    },
  },

  // Database specific overrides
  connect_failed: {
    en: {
      title: 'Target Connect Failed',
      summary: 'Target failed to connect to downstream service.',
      nextSteps: ['Check target host, port, and reachability from target.'],
    },
    zh: {
      title: '下游连接失败',
      summary: '目标端无法连接到目标服务。',
      nextSteps: ['核对服务主机、端口及目标端网络可达性。'],
    },
  },
  connection_lost: {
    en: {
      title: 'DB Disconnected',
      summary: 'DB session dropped.',
      nextSteps: ['Reconnect database.'],
    },
    zh: {
      title: '数据库断连',
      summary: '会话已断开。',
      nextSteps: ['重新连接数据库。'],
    },
  },
  driver_missing: {
    en: {
      title: 'Driver Missing',
      summary: 'No matching DB driver.',
      nextSteps: ['Upload JAR or set path.'],
    },
    zh: {
      title: '缺少驱动',
      summary: '未找到匹配驱动。',
      nextSteps: ['上传 JAR 或指定路径。'],
    },
  },
  driver_load_failed: {
    en: {
      title: 'Driver Load Failed',
      summary: 'Failed to load driver.',
      nextSteps: ['Check JAR and class name.'],
    },
    zh: {
      title: '驱动加载失败',
      summary: '无法加载驱动 JAR/类。',
      nextSteps: ['核对 JAR 与类名。'],
    },
  },
  driver_jvm_incompatible: {
    en: {
      title: 'Driver JVM Mismatch',
      summary: 'Driver newer than target JVM.',
      nextSteps: ['Upload older JDBC build.'],
    },
    zh: {
      title: 'JVM 不兼容',
      summary: '驱动版本高于目标 JVM。',
      nextSteps: ['换低版本驱动。'],
    },
  },
  driver_native_load_failed: {
    en: {
      title: 'Native Driver Load Failed',
      summary: 'Failed to load native library for DB driver.',
      nextSteps: ['Check target OS/architecture compatibility or use a pure-managed driver.'],
    },
    zh: {
      title: '原生驱动加载失败',
      summary: '数据库驱动的原生库加载失败。',
      nextSteps: ['核对目标系统/架构兼容性或改用纯托管驱动。'],
    },
  },
  driver_native_already_loaded: {
    en: {
      title: 'Native Library Conflict',
      summary: 'Driver native library is already loaded in another classloader.',
      nextSteps: ['Reuse the existing driver loader or restart target JVM.'],
    },
    zh: {
      title: '原生库已加载冲突',
      summary: '该驱动的原生库已被其他类加载器加载。',
      nextSteps: ['复用现有驱动加载器或重启目标进程。'],
    },
  },
  provider_missing: {
    en: {
      title: 'Provider Missing',
      summary: 'DB provider not installed.',
      nextSteps: ['Check diagnostics or set path.'],
    },
    zh: {
      title: '缺少提供程序',
      summary: '未安装所需 Provider。',
      nextSteps: ['查看诊断或指定路径。'],
    },
  },
  cli_missing: {
    en: {
      title: 'DB CLI Missing',
      summary: 'CLI binary not found.',
      nextSteps: ['Set path or use driver.'],
    },
    zh: {
      title: '缺少 CLI',
      summary: '未找到数据库 CLI。',
      nextSteps: ['指定路径或改用驱动。'],
    },
  },
  export_failed: {
    en: {
      title: 'Export Failed',
      summary: 'Database export failed.',
      nextSteps: ['Check query, disk space, and details.'],
    },
    zh: {
      title: '导出失败',
      summary: '数据库导出执行失败。',
      nextSteps: ['检查查询语句、磁盘空间与详情。'],
    },
  },
  connection_not_found: {
    en: {
      title: 'Connection Not Found',
      summary: 'Database connection profile does not exist.',
      nextSteps: ['Refresh connections list.'],
    },
    zh: {
      title: '连接不存在',
      summary: '未找到对应的数据库连接配置。',
      nextSteps: ['刷新连接列表。'],
    },
  },
  cursor_not_found: {
    en: {
      title: 'Cursor Not Found',
      summary: 'Result cursor is no longer active.',
      nextSteps: ['Re-run the query.'],
    },
    zh: {
      title: '游标不存在',
      summary: '查询结果游标已关闭或不存在。',
      nextSteps: ['重新执行查询。'],
    },
  },
  cursor_expired: {
    en: {
      title: 'Cursor Expired',
      summary: 'Result cursor expired after idle timeout.',
      nextSteps: ['Re-run the query.'],
    },
    zh: {
      title: '游标已过期',
      summary: '查询游标空闲超时已失效。',
      nextSteps: ['重新执行查询。'],
    },
  },
  constraint_violation: {
    en: {
      title: 'Constraint Error',
      summary: 'Key/unique/not-null violated.',
      nextSteps: ['Fix row or check SQLSTATE.'],
    },
    zh: {
      title: '违反约束',
      summary: '违反键或非空约束。',
      nextSteps: ['修正字段或看 SQLSTATE。'],
    },
  },
  transaction_state_error: {
    en: {
      title: 'Tx State Error',
      summary: 'Session busy or bad tx state.',
      nextSteps: ['Wait, rollback, or reconnect.'],
    },
    zh: {
      title: '事务状态异常',
      summary: '会话忙或事务异常。',
      nextSteps: ['等待、回滚或重连。'],
    },
  },
  transaction_conflict: {
    en: {
      title: 'Transaction Lock Conflict',
      summary: 'Database lock contention or deadlock occurred.',
      nextSteps: ['Retry shortly or check concurrent transactions.'],
    },
    zh: {
      title: '数据库锁冲突',
      summary: '发生数据库锁等待或死锁冲突。',
      nextSteps: ['稍后重试或检查并发事务。'],
    },
  },
  worker_affinity_lost: {
    en: {
      title: 'Affinity Lost',
      summary: 'Hit different worker.',
      nextSteps: ['Reconnect; pending tx dropped.'],
    },
    zh: {
      title: '亲和性失效',
      summary: '落到其他进程。',
      nextSteps: ['重连；未提交事务已丢弃。'],
    },
  },
  session_not_found: {
    en: {
      title: 'Session Missing',
      summary: 'DB session closed.',
      nextSteps: ['Reconnect and retry.'],
    },
    zh: {
      title: '会话不存在',
      summary: '会话已关闭。',
      nextSteps: ['重连后重试。'],
    },
  },
  session_expired: {
    en: {
      title: 'Session Expired',
      summary: 'Closed after idle timeout.',
      nextSteps: ['Reconnect to continue.'],
    },
    zh: {
      title: '会话已过期',
      summary: '空闲超时关闭。',
      nextSteps: ['重连继续。'],
    },
  },
  read_only_violation: {
    en: {
      title: 'Read-Only',
      summary: 'Writes blocked.',
      nextSteps: ['Disable Read-Only mode.'],
    },
    zh: {
      title: '只读模式',
      summary: '禁止写入。',
      nextSteps: ['关闭只读模式。'],
    },
  },
  cancelled: {
    en: {
      title: 'DB Cancelled',
      summary: 'Operation cancelled.',
      nextSteps: ['Re-run when ready.'],
    },
    zh: {
      title: '已取消',
      summary: '操作已中止。',
      nextSteps: ['需要时重跑。'],
    },
  },
  export_cancelled: {
    en: {
      title: 'Export Cancelled',
      summary: 'Export aborted.',
      nextSteps: ['Start a new export.'],
    },
    zh: {
      title: '导出已取消',
      summary: '导出已中止。',
      nextSteps: ['重新发起导出。'],
    },
  },
  result_too_large: {
    en: {
      title: 'Result Too Large',
      summary: 'Exceeds byte budget.',
      nextSteps: ['Add WHERE/LIMIT or fewer cols.'],
    },
    zh: {
      title: '结果超限',
      summary: '超出传输上限。',
      nextSteps: ['加 WHERE/LIMIT 或减列。'],
    },
  },
  sql_syntax_error: {
    en: {
      title: 'SQL Error',
      summary: 'Invalid SQL syntax or type.',
      nextSteps: ['Check SQL and SQLSTATE.'],
    },
    zh: {
      title: 'SQL 错误',
      summary: '语法或类型无效。',
      nextSteps: ['核对 SQL 与详情。'],
    },
  },
  data_type_error: {
    en: {
      title: 'Type Error',
      summary: 'Value type mismatch.',
      nextSteps: ['Match column type.'],
    },
    zh: {
      title: '类型无效',
      summary: '值与列类型不符。',
      nextSteps: ['核对列定义。'],
    },
  },
  object_not_found: {
    en: {
      title: 'Object Missing',
      summary: 'Table, view, or col not found.',
      nextSteps: ['Check DB/schema and refresh.'],
    },
    zh: {
      title: '对象不存在',
      summary: '表、视图或列不存在。',
      nextSteps: ['核对库/模式并刷新。'],
    },
  },
  capability_unsupported: {
    en: {
      title: 'Unsupported Op',
      summary: 'DB driver lacks this feature.',
      nextSteps: ['Check capabilities or reconnect.'],
    },
    zh: {
      title: '驱动不支持',
      summary: '驱动不支持此操作。',
      nextSteps: ['查能力或重连。'],
    },
  },
  invalid_argument: {
    en: {
      title: 'Invalid Args',
      summary: 'Parameters missing or invalid.',
      nextSteps: ['Fix inputs and retry.'],
    },
    zh: {
      title: '参数无效',
      summary: '参数缺失或无效。',
      nextSteps: ['修正后重试。'],
    },
  },
  invalid_input: {
    en: {
      title: 'Invalid Input',
      summary: 'Input validation failed.',
      nextSteps: ['Check the parameters and retry.'],
    },
    zh: {
      title: '输入无效',
      summary: '输入参数校验未通过。',
      nextSteps: ['核对参数后重试。'],
    },
  },

  // Privilege subsystem overrides
  elevation_unsupported: {
    en: {
      title: 'Elevation Unsupported',
      summary: 'Privilege elevation is only supported on Windows .NET / Java targets.',
      nextSteps: ['Check target OS and runtime.'],
    },
    zh: {
      title: '不支持提权',
      summary: '当前仅支持 Windows .NET / Java 目标提权。',
      nextSteps: ['核对目标操作系统与运行时。'],
    },
  },
  elevation_required: {
    en: {
      title: 'Elevation Required',
      summary: 'No active elevated session is available.',
      nextSteps: ['Elevate first or switch command identity to original.'],
    },
    zh: {
      title: '需先提权',
      summary: '当前没有活跃的提权会话。',
      nextSteps: ['先执行提权，或切换回原始身份执行。'],
    },
  },
  capability_expired: {
    en: {
      title: 'Elevation Expired',
      summary: 'Elevated capability expired or target restarted.',
      nextSteps: ['Run elevation again to acquire a new token.'],
    },
    zh: {
      title: '提权会话已失效',
      summary: '提权能力已过期或目标进程已重启。',
      nextSteps: ['请重新执行提权。'],
    },
  },
  token_stale: {
    en: {
      title: 'Token Stale',
      summary: 'Elevated token is no longer valid.',
      nextSteps: ['Re-elevate to obtain a fresh token.'],
    },
    zh: {
      title: '提权令牌失效',
      summary: '当前提权令牌已失效。',
      nextSteps: ['重新执行提权以获取新令牌。'],
    },
  },
  executor_lost: {
    en: {
      title: 'Elevated Executor Lost',
      summary: 'Elevated helper process exited unexpectedly.',
      nextSteps: ['Re-elevate to restore elevated execution.'],
    },
    zh: {
      title: '提权执行器丢失',
      summary: '提权执行辅助进程已异常退出。',
      nextSteps: ['重新提权以恢复高权限执行。'],
    },
  },
  already_elevated: {
    en: {
      title: 'Already Elevated',
      summary: 'Target already runs with an elevated identity.',
      nextSteps: ['No further elevation is needed.'],
    },
    zh: {
      title: '已处于高权限',
      summary: '目标进程已具备高权限身份。',
      nextSteps: ['无需重复提权。'],
    },
  },
  worker_busy: {
    en: {
      title: 'Privilege Worker Busy',
      summary: 'Another privilege operation is already running on this target.',
      nextSteps: ['Wait for the current operation to finish and retry.'],
    },
    zh: {
      title: '提权任务进行中',
      summary: '该目标已有正在执行的提权操作。',
      nextSteps: ['等待当前操作完成后再试。'],
    },
  },
  cannot_unelevate_existing_root: {
    en: {
      title: 'Cannot Drop Native Privilege',
      summary: 'Target process originally started as root/SYSTEM.',
      nextSteps: ['Native elevated process identity cannot be dropped.'],
    },
    zh: {
      title: '无法撤销原生高权限',
      summary: '目标宿主进程本身即为 root / SYSTEM 权限。',
      nextSteps: ['原生高权限身份无法降权撤销。'],
    },
  },
  elevation_timeout: {
    en: {
      title: 'Elevation Timed Out',
      summary: 'Privilege elevation exceeded the time budget.',
      nextSteps: ['Try selecting a specific chain or retry.'],
    },
    zh: {
      title: '提权超时',
      summary: '提权链执行超出时间上限。',
      nextSteps: ['尝试指定单条提权链后重试。'],
    },
  },
  all_chains_failed: {
    en: {
      title: 'Elevation Chains Failed',
      summary: 'All eligible privilege elevation chains failed.',
      nextSteps: ['Inspect per-chain attempt details below.'],
    },
    zh: {
      title: '提权链全部失败',
      summary: '所有可用提权链均未成功。',
      nextSteps: ['查看下方各提权链的详细报错。'],
    },
  },
  no_impersonation_privilege: {
    en: {
      title: 'Missing Impersonation Privilege',
      summary: 'Current token lacks SeImpersonatePrivilege.',
      nextSteps: ['Check process token privileges before retrying.'],
    },
    zh: {
      title: '缺少模拟特权',
      summary: '当前进程令牌缺少 SeImpersonatePrivilege。',
      nextSteps: ['请核对当前进程令牌特权。'],
    },
  },
  spooler_stopped: {
    en: {
      title: 'Print Spooler Stopped',
      summary: 'Windows Print Spooler service is not running.',
      nextSteps: ['Try another elevation chain.'],
    },
    zh: {
      title: 'Spooler 服务未运行',
      summary: '目标 Windows Print Spooler 服务未启动。',
      nextSteps: ['请改选其他提权链。'],
    },
  },
  efsrpc_unavailable: {
    en: {
      title: 'EFSRPC Unavailable',
      summary: 'EFSRPC named pipe is unavailable on target.',
      nextSteps: ['Try another elevation chain.'],
    },
    zh: {
      title: 'EFSRPC 不可用',
      summary: '目标主机 EFSRPC 管道不可用。',
      nextSteps: ['请改选其他提权链。'],
    },
  },
  appx_service_unavailable: {
    en: {
      title: 'AppX Service Unavailable',
      summary: 'AppX Deployment Service is unavailable on target.',
      nextSteps: ['Try another elevation chain.'],
    },
    zh: {
      title: 'AppX 服务不可用',
      summary: '目标主机 AppX 部署服务不可用。',
      nextSteps: ['请改选其他提权链。'],
    },
  },
  appx_unsupported_build: {
    en: {
      title: 'Unsupported Windows Build',
      summary: 'Target Windows build is not supported by this AppX chain.',
      nextSteps: ['Select a chain compatible with this Windows build.'],
    },
    zh: {
      title: 'Windows 版本不兼容',
      summary: '当前 AppX 提权链不支持目标 Windows 版本。',
      nextSteps: ['请改选适配当前系统版本的提权链。'],
    },
  },
  appx_unsupported_architecture: {
    en: {
      title: 'Unsupported Architecture',
      summary: 'Target CPU architecture is not supported by this AppX chain.',
      nextSteps: ['Select a compatible elevation chain.'],
    },
    zh: {
      title: '目标架构不支持',
      summary: '当前 AppX 提权链不支持目标系统架构。',
      nextSteps: ['请改选兼容的提权链。'],
    },
  },
  appx_rpc_unavailable: {
    en: {
      title: 'AppX RPC Unavailable',
      summary: 'AppX RPC endpoint could not be reached on target.',
      nextSteps: ['Try another elevation chain.'],
    },
    zh: {
      title: 'AppX RPC 不可用',
      summary: '目标主机 AppX RPC 接口不可达。',
      nextSteps: ['请改选其他提权链。'],
    },
  },
  elevation_failed: {
    en: {
      title: 'Elevation Failed',
      summary: 'Privilege elevation failed.',
      nextSteps: ['Check details and chain attempt logs.'],
    },
    zh: {
      title: '提权失败',
      summary: '提权执行失败。',
      nextSteps: ['查看错误详情与提权链尝试记录。'],
    },
  },

  // Container management overrides
  container_not_detected: {
    en: {
      title: 'Container Not Detected',
      summary: 'No supported web container was detected in target process.',
      nextSteps: ['Verify target host runtime and rescan.'],
    },
    zh: {
      title: '未检测到容器',
      summary: '目标进程中未识别到受支持的 Web 容器。',
      nextSteps: ['确认目标宿主类型后重新扫描。'],
    },
  },
  component_not_found: {
    en: {
      title: 'Component Not Found',
      summary: 'Target container component no longer exists.',
      nextSteps: ['Rescan the container snapshot to refresh components.'],
    },
    zh: {
      title: '组件不存在',
      summary: '目标容器组件不存在或已被移除。',
      nextSteps: ['重新扫描容器快照以刷新列表。'],
    },
  },
  context_not_found: {
    en: {
      title: 'Context Not Found',
      summary: 'Target web application context was not found.',
      nextSteps: ['Rescan the container to refresh active contexts.'],
    },
    zh: {
      title: '上下文不存在',
      summary: '未找到对应的 Web 应用上下文。',
      nextSteps: ['重新扫描容器以刷新上下文列表。'],
    },
  },
  cannot_remove_basic_valve: {
    en: {
      title: 'Protected Container Component',
      summary: 'Container basic valve is protected and cannot be removed.',
      nextSteps: ['Only non-core custom valves or filters can be removed.'],
    },
    zh: {
      title: '受保护的基础组件',
      summary: '容器基础 Valve 受保护，不允许移除。',
      nextSteps: ['仅可移除非核心的自定义组件。'],
    },
  },
  cannot_remove_active_endpoint: {
    en: {
      title: 'Active Connector Protected',
      summary: 'Cannot remove the component serving the active NoOne connector.',
      nextSteps: ['Removing this endpoint would disconnect the current session.'],
    },
    zh: {
      title: '活跃连接器不可移除',
      summary: '不能移除当前 NoOne 连接器所依赖的活跃入口组件。',
      nextSteps: ['移除该组件会导致当前会话立即断开。'],
    },
  },
  immutable_component: {
    en: {
      title: 'Immutable Component',
      summary: 'This container component is immutable and cannot be removed at runtime.',
      nextSteps: ['Check the rollback guide or modify host configuration directly.'],
    },
    zh: {
      title: '组件不可变更',
      summary: '该容器组件在运行时不可直接移除。',
      nextSteps: ['请参考回滚指引或调整宿主配置。'],
    },
  },
  protected_component: {
    en: {
      title: 'Protected Component',
      summary: 'This built-in container component is protected from removal.',
      nextSteps: ['Only user-registered or non-core components can be removed.'],
    },
    zh: {
      title: '受保护组件',
      summary: '该内置容器组件受保护，禁止移除。',
      nextSteps: ['仅支持移除非核心的自定义组件。'],
    },
  },
  active_connector_component: {
    en: {
      title: 'Active Connector Component',
      summary: 'Cannot remove the component currently handling NoOne traffic.',
      nextSteps: ['Keep this component active to preserve connectivity.'],
    },
    zh: {
      title: '当前连接器组件受保护',
      summary: '该组件正在承载当前 NoOne 连接器流量，不可移除。',
      nextSteps: ['请保留该组件以维持连接。'],
    },
  },
  unsupported_container_type: {
    en: {
      title: 'Unsupported Container Type',
      summary: 'This operation is not supported for the detected container type.',
      nextSteps: ['Check container details and supported actions.'],
    },
    zh: {
      title: '不支持的容器类型',
      summary: '当前容器类型不支持此操作。',
      nextSteps: ['请核对容器类型与支持的操作范围。'],
    },
  },
  unsupported_operation: {
    en: {
      title: 'Unsupported Operation',
      summary: 'This operation is not supported by the target.',
      nextSteps: ['Check target capabilities and details.'],
    },
    zh: {
      title: '不支持的操作',
      summary: '当前目标不支持此操作。',
      nextSteps: ['核对目标能力与详情。'],
    },
  },
  remove_failed: {
    en: {
      title: 'Remove Failed',
      summary: 'Failed to remove the target component.',
      nextSteps: ['Check error details and rescan container state.'],
    },
    zh: {
      title: '移除失败',
      summary: '目标组件移除失败。',
      nextSteps: ['查看错误详情并重新扫描容器状态。'],
    },
  },

  // .NET Exec / Java Exec / Java Inspector overrides
  unsupported_parent_context: {
    en: {
      title: 'Unsupported Parent Context',
      summary: 'Selected parent load context is not supported on this runtime.',
      nextSteps: ['Switch Parent to Target Default or use a .NET 8+ target.'],
    },
    zh: {
      title: '不支持的父加载上下文',
      summary: '当前目标运行时不支持所选的父加载上下文。',
      nextSteps: ['请切换为目标默认上下文，或在 .NET 8+ 目标上使用。'],
    },
  },
  connector_upgrade_required: {
    en: {
      title: 'Connector Upgrade Required',
      summary: 'Current connector lacks required host capabilities for this action.',
      nextSteps: ['Regenerate and redeploy a newer connector.'],
    },
    zh: {
      title: '需升级连接器',
      summary: '当前连接器缺少此操作所需的宿主能力。',
      nextSteps: ['请重新生成并部署新版连接器。'],
    },
  },
  roslyn_not_installed: {
    en: {
      title: 'Roslyn Not Installed',
      summary: 'Roslyn compiler pack is not installed on target.',
      nextSteps: ['Install the Roslyn pack in the Snippet panel first.'],
    },
    zh: {
      title: '未安装 Roslyn',
      summary: '目标端尚未安装 Roslyn 编译器包。',
      nextSteps: ['请先在代码片段面板安装 Roslyn 编译器包。'],
    },
  },
  compiler_unavailable: {
    en: {
      title: 'Compiler Unavailable',
      summary: 'No usable compiler is available for this target.',
      nextSteps: ['Check compiler status or compile locally first.'],
    },
    zh: {
      title: '编译器不可用',
      summary: '当前目标缺少可用的编译器环境。',
      nextSteps: ['检查编译器状态或改用本地预编译。'],
    },
  },
  handle_not_found: {
    en: {
      title: 'Handle Not Found',
      summary: 'In-memory assembly or object handle was not found.',
      nextSteps: ['Refresh active handles or reload the target.'],
    },
    zh: {
      title: '句柄不存在',
      summary: '未找到对应的内存程序集或对象句柄。',
      nextSteps: ['刷新句柄列表或重新加载。'],
    },
  },
  bundle_not_found: {
    en: {
      title: 'Bundle Not Found',
      summary: 'Referenced dependency bundle handle was not found.',
      nextSteps: ['Refresh bundles or reload the bundle.'],
    },
    zh: {
      title: '依赖包不存在',
      summary: '未找到引用的依赖包句柄。',
      nextSteps: ['刷新依赖包列表或重新加载。'],
    },
  },
  artifact_not_found: {
    en: {
      title: 'Artifact Not Found',
      summary: 'Compiled artifact was not found or has expired.',
      nextSteps: ['Recompile the snippet to generate a fresh artifact.'],
    },
    zh: {
      title: '产物不存在',
      summary: '编译产物不存在或已过期。',
      nextSteps: ['重新编译以生成新产物。'],
    },
  },
  handle_in_use: {
    en: {
      title: 'Handle In Use',
      summary: 'Handle is currently referenced and cannot be unloaded.',
      nextSteps: ['Unload dependent handles or wait for active runs.'],
    },
    zh: {
      title: '句柄使用中',
      summary: '该句柄正在被引用，暂无法卸载。',
      nextSteps: ['请先卸载依赖项或等待当前任务结束。'],
    },
  },
  bundle_in_use: {
    en: {
      title: 'Bundle In Use',
      summary: 'Bundle is still referenced by active assemblies.',
      nextSteps: ['Unload dependent assemblies before unloading the bundle.'],
    },
    zh: {
      title: '依赖包使用中',
      summary: '该依赖包仍被活跃程序集引用。',
      nextSteps: ['请先卸载依赖它的程序集后再卸载。'],
    },
  },
  too_many_active_executions: {
    en: {
      title: 'Too Many Active Executions',
      summary: 'Concurrent execution limit reached on target.',
      nextSteps: ['Wait for running executions to complete and retry.'],
    },
    zh: {
      title: '并发执行达上限',
      summary: '目标端同时执行的任务数已达上限。',
      nextSteps: ['等待现有任务结束后再试。'],
    },
  },
  helper_staging_unavailable: {
    en: {
      title: 'Staging Directory Unavailable',
      summary: 'Target staging directory cannot be written or executed.',
      nextSteps: ['Specify a writable executable staging directory.'],
    },
    zh: {
      title: '暂存目录不可用',
      summary: '目标暂存目录不可写或禁止执行。',
      nextSteps: ['请指定可写且允许执行的暂存目录。'],
    },
  },
  helper_not_available: {
    en: {
      title: 'Helper Not Available',
      summary: 'Required native helper binary is not available for this target.',
      nextSteps: ['Check target OS/architecture support.'],
    },
    zh: {
      title: '辅助组件不可用',
      summary: '当前目标平台缺少所需的原生辅助组件。',
      nextSteps: ['核对目标系统与架构支持情况。'],
    },
  },
  thread_not_found: {
    en: {
      title: 'Thread Not Found',
      summary: 'Target JVM thread no longer exists.',
      nextSteps: ['Refresh the thread list.'],
    },
    zh: {
      title: '线程不存在',
      summary: '目标 JVM 线程已结束或不存在。',
      nextSteps: ['刷新线程列表。'],
    },
  },
  loader_not_found: {
    en: {
      title: 'ClassLoader Not Found',
      summary: 'Target ClassLoader was not found.',
      nextSteps: ['Refresh ClassLoaders and retry.'],
    },
    zh: {
      title: '类加载器不存在',
      summary: '未找到目标 ClassLoader。',
      nextSteps: ['刷新类加载器列表后重试。'],
    },
  },
  class_not_found: {
    en: {
      title: 'Class Not Found',
      summary: 'Target class was not found in the selected ClassLoader.',
      nextSteps: ['Check class name or switch ClassLoader.'],
    },
    zh: {
      title: '类不存在',
      summary: '在所选类加载器中未找到目标类。',
      nextSteps: ['核对类名或切换类加载器。'],
    },
  },
  root_not_found: {
    en: {
      title: 'Root Object Not Found',
      summary: 'Target root object handle was not found.',
      nextSteps: ['Refresh root objects and retry.'],
    },
    zh: {
      title: '根对象不存在',
      summary: '未找到目标根对象句柄。',
      nextSteps: ['刷新对象列表后重试。'],
    },
  },
  path_not_resolvable: {
    en: {
      title: 'Object Path Unresolvable',
      summary: 'Field or index path could not be resolved on target object.',
      nextSteps: ['Check the object graph path and refresh.'],
    },
    zh: {
      title: '对象路径无法解析',
      summary: '无法在目标对象上解析该字段或索引路径。',
      nextSteps: ['核对属性路径并刷新对象视图。'],
    },
  },
  protected_thread: {
    en: {
      title: 'Protected Thread',
      summary: 'System or active request thread cannot be interrupted or stopped.',
      nextSteps: ['Only non-critical worker threads can be signaled.'],
    },
    zh: {
      title: '受保护线程',
      summary: '系统线程或当前请求线程受保护，禁止操作。',
      nextSteps: ['仅可操作非核心业务线程。'],
    },
  },
  ambiguous_loader: {
    en: {
      title: 'Ambiguous ClassLoader',
      summary: 'Multiple ClassLoaders matched the query.',
      nextSteps: ['Specify an exact ClassLoader ID.'],
    },
    zh: {
      title: '类加载器不唯一',
      summary: '匹配到多个类加载器。',
      nextSteps: ['请指定精确的 ClassLoader ID。'],
    },
  },
  ambiguous_thread: {
    en: {
      title: 'Ambiguous Thread',
      summary: 'Multiple threads matched the selector.',
      nextSteps: ['Specify an exact thread ID.'],
    },
    zh: {
      title: '线程不唯一',
      summary: '匹配到多个线程。',
      nextSteps: ['请指定精确的线程 ID。'],
    },
  },
  bytecode_too_large: {
    en: {
      title: 'Bytecode Too Large',
      summary: 'Class bytecode exceeds transfer limit.',
      nextSteps: ['Inspect a smaller class or check details.'],
    },
    zh: {
      title: '字节码过大',
      summary: '类字节码超出传输限制。',
      nextSteps: ['请查看详情或选择较小的类。'],
    },
  },
  bytecode_unavailable: {
    en: {
      title: 'Bytecode Unavailable',
      summary: 'Class bytecode cannot be read from target JVM.',
      nextSteps: ['Generated/proxy classes may require Instrumentation access.'],
    },
    zh: {
      title: '字节码不可读取',
      summary: '无法从目标 JVM 读取该类的字节码。',
      nextSteps: ['动态生成类可能需要 Instrumentation 支持。'],
    },
  },
  capability_unavailable: {
    en: {
      title: 'Capability Unavailable',
      summary: 'Target runtime lacks the required introspection capability.',
      nextSteps: ['Check target JVM/runtime permissions and diagnostics.'],
    },
    zh: {
      title: '能力不可用',
      summary: '目标运行时缺少此操作所需的自省能力。',
      nextSteps: ['检查目标运行时权限与诊断能力列表。'],
    },
  },
  shiro_not_detected: {
    en: {
      title: 'Shiro Not Detected',
      summary: 'Apache Shiro was not detected in target runtime.',
      nextSteps: ['Verify target uses Apache Shiro.'],
    },
    zh: {
      title: '未检测到 Shiro',
      summary: '目标运行时未检测到 Apache Shiro。',
      nextSteps: ['确认目标应用是否集成 Apache Shiro。'],
    },
  },
  unsupported_session: {
    en: {
      title: 'Unsupported Session',
      summary: 'Target session type is not supported by this plugin.',
      nextSteps: ['Check target session compatibility.'],
    },
    zh: {
      title: '会话类型不支持',
      summary: '该插件不支持当前目标的会话类型。',
      nextSteps: ['核对目标会话兼容性。'],
    },
  },
  display_not_found: {
    en: {
      title: 'Display Not Found',
      summary: 'No interactive desktop display is available on target.',
      nextSteps: ['Headless or Session 0 services cannot capture desktop screenshots.'],
    },
    zh: {
      title: '未找到桌面会话',
      summary: '目标主机无可用的交互式桌面显示会话。',
      nextSteps: ['无头环境或 Windows Session 0 服务无法截取桌面画面。'],
    },
  },
};

const DATABASE_AUTH_FAILED_COPY: { en: LocalizedCopy; zh: LocalizedCopy } = {
  en: {
    title: 'DB Auth Failed',
    summary: 'Database rejected the supplied credentials.',
    nextSteps: ['Check database username, password, or authentication options.'],
  },
  zh: {
    title: '数据库认证失败',
    summary: '数据库拒绝了当前凭据。',
    nextSteps: ['核对数据库用户名、密码或认证参数。'],
  },
};

const DATABASE_CONNECT_FAILED_COPY: { en: LocalizedCopy; zh: LocalizedCopy } = {
  en: {
    title: 'DB Connect Failed',
    summary: 'Target failed to connect to the database server.',
    nextSteps: ['Check database host, port, service name, and target network access.'],
  },
  zh: {
    title: '数据库连接失败',
    summary: '目标端无法连接到数据库服务。',
    nextSteps: ['核对数据库主机、端口、库名及目标端网络可达性。'],
  },
};

const DATABASE_TIMEOUT_COPY: { en: LocalizedCopy; zh: LocalizedCopy } = {
  en: {
    title: 'DB Timed Out',
    summary: 'Database connection or query timed out.',
    nextSteps: ['Increase timeout or optimize the SQL statement.'],
  },
  zh: {
    title: '数据库超时',
    summary: '数据库连接或查询执行超时。',
    nextSteps: ['调大超时时间或优化 SQL 语句。'],
  },
};

const DATABASE_PERMISSION_DENIED_COPY: { en: LocalizedCopy; zh: LocalizedCopy } = {
  en: {
    title: 'DB Permission Denied',
    summary: 'Database user lacks privilege for this action.',
    nextSteps: ['Check database grants and object permissions.'],
  },
  zh: {
    title: '数据库权限不足',
    summary: '数据库账号缺少执行该操作的权限。',
    nextSteps: ['核对数据库账号授权与表/库权限。'],
  },
};

const DATABASE_EXEC_FAILED_COPY: { en: LocalizedCopy; zh: LocalizedCopy } = {
  en: {
    title: 'DB Query Failed',
    summary: 'Statement rejected by database.',
    nextSteps: ['Check SQL and details.'],
  },
  zh: {
    title: '数据库执行失败',
    summary: '数据库拒绝或未能完成该操作。',
    nextSteps: ['检查 SQL 与错误详情。'],
  },
};

const REMOTE_OUTBOUND_TIMEOUT_COPY: { en: LocalizedCopy; zh: LocalizedCopy } = {
  en: {
    title: 'Remote Request Timed Out',
    summary: 'Outbound request from target timed out.',
    nextSteps: ['Check target egress connectivity or raise timeout.'],
  },
  zh: {
    title: '远端请求超时',
    summary: '目标端发起的出网请求超时。',
    nextSteps: ['检查目标端出网连通性或调大超时时间。'],
  },
};

const FS_SINGLE_WRITE_PAYLOAD_TOO_LARGE_COPY: { en: LocalizedCopy; zh: LocalizedCopy } = {
  en: {
    title: 'File Too Large',
    summary: 'Exceeds single-write limit.',
    nextSteps: ['Use chunked upload.'],
  },
  zh: {
    title: '文件过大',
    summary: '超出单次直写上限。',
    nextSteps: ['改用分片上传。'],
  },
};

function isDatabaseExecFailure(extracted: ExtractedError, context: ErrorContext): boolean {
  if (extracted.code !== 'exec_failed') return false;
  if (context === 'database') return true;
  if (extracted.sqlState || extracted.vendorCode) return true;
  return DATABASE_EXEC_MSG_RE.test(extracted.message);
}

function resolveContextualOverride(
  extracted: ExtractedError,
  context: ErrorContext
): { en: LocalizedCopy; zh: LocalizedCopy } | undefined {
  const { code, message } = extracted;

  if (code === 'auth_failed' && (context === 'database' || DATABASE_AUTH_MSG_RE.test(message))) {
    return DATABASE_AUTH_FAILED_COPY;
  }

  if (
    code === 'connect_failed' &&
    (context === 'database' || DATABASE_CONNECT_MSG_RE.test(message))
  ) {
    return DATABASE_CONNECT_FAILED_COPY;
  }

  if (code === 'timeout') {
    if (context === 'database') return DATABASE_TIMEOUT_COPY;
    if (context === 'http_download' || context === 'http_repeater' || context === 'recon') {
      return REMOTE_OUTBOUND_TIMEOUT_COPY;
    }
  }

  if ((code === 'permission_denied' || code === 'access_denied') && context === 'database') {
    return DATABASE_PERMISSION_DENIED_COPY;
  }

  if (isDatabaseExecFailure(extracted, context)) {
    return DATABASE_EXEC_FAILED_COPY;
  }

  if (code === 'payload_too_large') {
    const lower = message.toLowerCase();
    const isReadOrListingLimit =
      /line exceeds|use bytes mode|directory exceeds|entry listing cap|inline payload|assembly|body exceeds/i.test(
        lower
      );
    if (context === 'filesystem' && !isReadOrListingLimit) {
      return FS_SINGLE_WRITE_PAYLOAD_TOO_LARGE_COPY;
    }
    return CODE_COPY_OVERRIDES.payload_too_large;
  }

  if (code === 'not_found' && context === 'filesystem') {
    return CODE_COPY_OVERRIDES.path_not_found;
  }

  return CODE_COPY_OVERRIDES[code];
}

function isMeaningfulUserMessage(code: string, message: string): boolean {
  if (!message) return false;
  if (message === code) return false;
  if (/^HTTP\s+\d+$/i.test(message)) return false;
  return true;
}

const SUMMARY_INLINE_DETAIL_CODES: ReadonlySet<string> = new Set([
  'invalid_argument',
  'invalid_input',
  'invalid_action',
  'invalid_payload',
  'invalid_path',
  'invalid_range',
  'unsupported_parent_context',
  'unsupported_platform',
  'platform_mismatch',
]);

const TRANSPORT_NOISE_RE =
  /dial tcp|lookup .+?:|proxyconnect|socks connect|client\.timeout|context deadline exceeded|x509:|unexpected eof/i;

function computeSiteTransportError(
  category: ErrorCategory,
  code: string,
  context: ErrorContext
): boolean {
  if (NON_OFFLINE_CODES.has(code)) return false;
  if (NON_SITE_TRANSPORT_CONTEXTS.has(context)) {
    // Only treat as site transport error when the site carrier itself failed rather than downstream target/tool.
    if (
      code === 'unauthenticated_response' ||
      code === 'script_not_deployed' ||
      code === 'credential_unbound'
    ) {
      return true;
    }
    return false;
  }
  return (
    category === 'connection_refused' ||
    category === 'dns_failed' ||
    category === 'timeout' ||
    category === 'tls_failed' ||
    category === 'proxy_failed' ||
    category === 'network_error'
  );
}

function buildTechnicalDetail(
  code: string,
  message: string,
  sqlState?: string,
  vendorCode?: string
): string {
  const parts: string[] = [];
  if (code && code !== 'unknown' && message) {
    parts.push(`[${code}] ${message}`);
  } else if (message) {
    parts.push(message);
  } else if (code && code !== 'unknown') {
    parts.push(code);
  }
  const dbMeta: string[] = [];
  if (sqlState) dbMeta.push(`SQLSTATE=${sqlState}`);
  if (vendorCode) dbMeta.push(`vendor=${vendorCode}`);
  if (dbMeta.length > 0) {
    parts.push(`(${dbMeta.join(', ')})`);
  }
  return parts.join(' ');
}

function truncateSingleLine(raw: string, maxLen = 180): string {
  const collapsed = raw.replace(/\s+/g, ' ').trim();
  if (collapsed.length <= maxLen) return collapsed;
  return `${collapsed.slice(0, maxLen - 1)}…`;
}

export function classifyError(
  input: ErrorInput,
  locale: LocaleMode,
  options?: ClassifyErrorOptions
): AppError {
  const extracted = extractError(input);
  const context = resolveContext(extracted, options?.context);
  const category = resolveCategory(extracted.code, extracted.message, extracted.status, context);
  const descriptor = CATEGORY_DESCRIPTORS[category];
  const override = resolveContextualOverride(extracted, context);
  const localized = (override ?? descriptor)[locale];

  let summary = localized.summary;
  if (
    SUMMARY_INLINE_DETAIL_CODES.has(extracted.code) &&
    isMeaningfulUserMessage(extracted.code, extracted.message) &&
    !TRANSPORT_NOISE_RE.test(extracted.message)
  ) {
    const cleanMsg = truncateSingleLine(extracted.message, 200);
    summary =
      locale === 'zh'
        ? `${localized.summary.replace(/。$/, '')}：${cleanMsg}。`
        : `${localized.summary.replace(/\.$/, '')}: ${cleanMsg}.`;
  }

  return {
    category,
    code: extracted.code || category,
    context,
    isSiteTransportError: computeSiteTransportError(category, extracted.code, context),
    title: localized.title,
    summary,
    nextStep: localized.nextSteps[0] ?? '',
    nextSteps: localized.nextSteps,
    recommendedActions: descriptor.recommendedActions,
    technicalDetail: buildTechnicalDetail(
      extracted.code,
      extracted.message,
      extracted.sqlState,
      extracted.vendorCode
    ),
    rawMessage: extracted.message || undefined,
    retryable: descriptor.retryable,
  };
}

export function buildBoundaryAppError(error: Error, title: string, description: string): AppError {
  const message = error.message || '';
  const stack = error.stack || '';
  const technicalDetail =
    stack && message && !stack.includes(message)
      ? `${message}\n${stack}`
      : stack || message || error.name || String(error);

  return {
    category: 'unknown',
    code: 'RENDER_ERROR',
    context: 'generic',
    isSiteTransportError: false,
    title,
    summary: description,
    nextStep: '',
    nextSteps: [],
    recommendedActions: ['retry'],
    technicalDetail,
    rawMessage: message || undefined,
    retryable: true,
  };
}

const HINT_APPEND_DETAIL_CODES: ReadonlySet<string> = new Set([
  'permission_denied',
  'access_denied',
  'not_found',
  'path_not_found',
  'payload_too_large',
  'connect_failed',
  'auth_failed',
  'exec_failed',
  'sql_syntax_error',
  'object_not_found',
  'constraint_violation',
  'transaction_conflict',
  'data_type_error',
  'driver_load_failed',
  'driver_native_load_failed',
  'export_failed',
  'all_chains_failed',
  'elevation_failed',
  'handle_not_found',
  'bundle_not_found',
  'artifact_not_found',
  'compile_failed',
  'invoke_failed',
  'remove_failed',
  'plugin_exec_failed',
  'scan_failed',
  'audit_failed',
  'request_failed',
  'io_error',
  'internal_error',
]);

export function formatErrorMessage(
  error: AppError,
  locale: LocaleMode,
  options?: { includeDetail?: boolean }
): string {
  const base = !error.nextStep
    ? error.summary
    : `${error.summary}${locale === 'zh' ? '' : ' '}${error.nextStep}`;

  if (!options?.includeDetail) {
    return base;
  }

  const rawMsg = (error.rawMessage || '').trim();
  if (!isMeaningfulUserMessage(error.code, rawMsg)) {
    return base;
  }
  if (TRANSPORT_NOISE_RE.test(rawMsg) && error.isSiteTransportError) {
    return base;
  }
  if (base.includes(rawMsg)) {
    return base;
  }

  const shouldAppend =
    error.category === 'unknown' ||
    HINT_APPEND_DETAIL_CODES.has(error.code) ||
    error.context === 'database' ||
    error.context === 'privilege' ||
    error.context === 'dotnet_exec' ||
    error.context === 'java_exec' ||
    error.context === 'java_inspector';

  if (!shouldAppend) {
    return base;
  }

  const snippet = truncateSingleLine(rawMsg, 180);
  if (base.includes(snippet)) {
    return base;
  }
  return locale === 'zh' ? `${base}（${snippet}）` : `${base} (${snippet})`;
}

export function formatErrorInline(error: AppError, locale: LocaleMode): string {
  if (!error.nextStep) {
    return error.title;
  }
  const separator = locale === 'zh' ? '：' : ' — ';
  return `${error.title}${separator}${error.nextStep}`;
}

export function normalizeRuntimeFamily(value: string): string {
  const s = value.trim().toLowerCase();
  if (s.startsWith('node')) return 'nodejs';
  if (s.startsWith('dotnet') || s.startsWith('.net') || s.startsWith('csharp')) return 'dotnet';
  if (s.startsWith('php')) return 'php';
  if (s.startsWith('java') || s.startsWith('jsp')) return 'java';
  if (s.startsWith('asp') || s.includes('jscript')) return 'asp';
  return s;
}

const BARE_VERSION_RE = /^\d[0-9a-zA-Z._+-]*$/;

export function runtimesMatch(expected: string, reported: string): boolean {
  const e = normalizeRuntimeFamily(expected);
  const r = normalizeRuntimeFamily(reported);
  if (e === '' || r === '' || e === r) return true;
  // Legacy Java and PHP connectors reported bare version strings without a runtime prefix.
  return (e === 'java' || e === 'php') && BARE_VERSION_RE.test(r);
}
