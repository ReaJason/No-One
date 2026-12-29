import type { LocaleMode } from '@/lib/locale';

export class ApiError extends Error {
  code: string;
  status: number;
  failedIndex?: number;
  sqlState?: string;
  vendorCode?: string;
  details?: Record<string, unknown>;

  constructor(
    code: string,
    message: string,
    status: number,
    meta?: {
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
  title: string;
  summary: string;
  nextStep: string;
  nextSteps: string[];
  recommendedActions: ErrorActionKind[];
  technicalDetail: string;
  retryable: boolean;
}

export interface ErrorLike {
  code?: string;
  message?: string;
  detail?: string;
  status?: number;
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
  sqlState?: string;
  vendorCode?: string;
}

const BARE_CODE_RE = /^[a-z][a-z0-9_]*$/;
const BRACKET_CODE_RE = /^\[([a-z][a-z0-9_]*)\]\s*(.*)$/s;

function extractError(input: ErrorInput): ExtractedError {
  if (input instanceof ApiError) {
    return {
      code: input.code.trim(),
      message: input.message.trim(),
      status: input.status,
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
    return { code: code || 'unknown', message: rawMsg.trim(), status };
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

const EXACT_CODE_CATEGORY: Record<string, ErrorCategory> = {
  canceled: 'canceled',
  cancelled: 'canceled',
  export_cancelled: 'canceled',
  aborted: 'canceled',
  runtime_mismatch: 'runtime_mismatch',
  credential_unbound: 'credential_rebind',
  site_archived: 'site_archived',
  redirect_blocked: 'redirect_blocked',
  payload_exceeds_carrier_limit: 'carrier_limit',
  proxy_failed: 'proxy_failed',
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
  proxy_carrier_capacity_insufficient: 'carrier_limit',
  tunnel_proxy_listen_conflict: 'invalid_config',
  tunnel_denied: 'permission_denied',
  mcp_proxy_site_unauthorized: 'permission_denied',
  opsec_blocked: 'permission_denied',
  dns_failed: 'dns_failed',
  connection_refused: 'connection_refused',
  timeout: 'timeout',
  javagen_timeout: 'timeout',
  tls_verify_failed: 'tls_failed',
  tls_failed: 'tls_failed',
  invalid_tls_fingerprint: 'invalid_config',
  invalid_ca_cert: 'tls_failed',
  script_not_deployed: 'script_not_deployed',
  unauthenticated_response: 'auth_failed',
  credential_missing: 'auth_failed',
  unauthorized: 'auth_failed',
  forbidden_origin: 'permission_denied',
  forbidden_host: 'permission_denied',
  auth_failed: 'auth_failed',
  permission_denied: 'permission_denied',
  access_denied: 'permission_denied',
  scope_denied: 'permission_denied',
  authorization_required: 'permission_denied',
  authorization_expired: 'permission_denied',
  read_only_violation: 'permission_denied',
  invalid_endpoint: 'invalid_config',
  invalid_headers: 'invalid_config',
  invalid_input: 'invalid_config',
  invalid_argument: 'invalid_config',
  invalid_ip: 'invalid_config',
  invalid_ports: 'invalid_config',
  port_scan_failed: 'plugin_error',
  conflict: 'invalid_config',
  constraint_violation: 'invalid_config',
  sql_syntax_error: 'invalid_config',
  data_type_error: 'invalid_config',
  object_not_found: 'invalid_config',
  transaction_state_error: 'invalid_config',
  transaction_conflict: 'invalid_config',
  traffic_profile_in_use: 'invalid_config',
  already_running: 'invalid_config',
  idempotency_conflict: 'invalid_config',
  mcp_key_not_configured: 'invalid_config',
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
  unsupported_format: 'invalid_config',
  invalid_shell_path: 'invalid_config',
  invalid_command_template: 'invalid_config',
  payload_too_large: 'filesystem_error',
  checksum_mismatch: 'filesystem_error',
  io_error: 'filesystem_error',
  not_found: 'filesystem_error',
  exec_disabled: 'command_error',
  exec_timeout: 'command_error',
  invalid_cwd: 'command_error',
  exec_failed: 'command_error',
  unsupported_runtime: 'plugin_error',
  cache_unsupported: 'plugin_error',
  javagen_unavailable: 'plugin_error',
  javagen_integrity_error: 'plugin_error',
  abi_mismatch: 'plugin_error',
  operation_denied: 'plugin_error',
  result_too_large: 'plugin_error',
  driver_missing: 'plugin_error',
  driver_load_failed: 'plugin_error',
  driver_jvm_incompatible: 'plugin_error',
  provider_missing: 'plugin_error',
  cli_missing: 'plugin_error',
  engine_unsupported: 'plugin_error',
  capability_unsupported: 'plugin_error',
  container_not_detected: 'plugin_error',
  component_not_found: 'invalid_config',
  cannot_remove_basic_valve: 'invalid_config',
  cannot_remove_active_endpoint: 'invalid_config',
  unsupported_operation: 'plugin_error',
  remove_failed: 'plugin_error',
  network_error: 'network_error',
  connection_failed: 'network_error',
  connect_failed: 'network_error',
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

function resolveCategory(code: string, message: string, status: number): ErrorCategory {
  const lower = message.toLowerCase();

  if (code === 'unauthenticated_response' && /\bhttp\s+(404|405|410)\b/i.test(lower)) {
    return 'script_not_deployed';
  }

  const fromCode = EXACT_CODE_CATEGORY[code];
  if (fromCode && fromCode !== 'network_error') {
    return fromCode;
  }

  const fromMessage = matchMessageCategory(lower);
  if (fromMessage) {
    return fromMessage;
  }

  if (fromCode) return fromCode;
  if (status === 401) return 'auth_failed';
  if (status === 403) return 'permission_denied';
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
      summary: 'The target did not complete NNEP/4.0 authentication.',
      nextSteps: ['Check PSK/profile or redeploy.'],
    },
    zh: {
      title: '认证失败',
      summary: '目标未通过 NNEP/4.0 协议认证握手。',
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
    recommendedActions: ['open_settings'],
    retryable: false,
    en: {
      title: 'Permission Denied',
      summary: 'Denied by target or MCP policy.',
      nextSteps: ['Check target perms and MCP scopes.'],
    },
    zh: {
      title: '权限不足',
      summary: '目标权限或 MCP 策略拒绝。',
      nextSteps: ['核对权限与 MCP 范围。'],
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
    recommendedActions: ['open_settings', 'retry'],
    retryable: false,
    en: {
      title: 'Plugin Failed',
      summary: 'Plugin action failed.',
      nextSteps: ['Check compatibility or refresh.'],
    },
    zh: {
      title: '插件失败',
      summary: '插件操作失败。',
      nextSteps: ['核对兼容性或刷新。'],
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
    recommendedActions: ['retry', 'open_settings'],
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
      summary: 'Archive output exists.',
      nextSteps: ['Change path or enable overwrite.'],
    },
    zh: {
      title: '输出已存在',
      summary: '归档已存在且未开覆盖。',
      nextSteps: ['改路径或启用覆盖。'],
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
      title: 'File Too Large',
      summary: 'Exceeds single-write limit.',
      nextSteps: ['Use chunked upload.'],
    },
    zh: {
      title: '文件过大',
      summary: '超出单次直写上限。',
      nextSteps: ['改用分片上传。'],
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
  unsupported_runtime: {
    en: {
      title: 'Unsupported Runtime',
      summary: 'Not supported on runtime.',
      nextSteps: ['Pick compatible plugin.'],
    },
    zh: {
      title: '运行时不支持',
      summary: '当前运行时不支持。',
      nextSteps: ['改选兼容插件。'],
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
      nextSteps: ['Use Builtin or check JRE.'],
    },
    zh: {
      title: 'JavaGen 不可用',
      summary: '缺少本地 JavaGen 环境。',
      nextSteps: ['改用内置或检查 JRE。'],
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
      summary: 'Remote TCP probe failed.',
      nextSteps: ['Reduce ports/concurrency and retry.'],
    },
    zh: {
      title: '扫描失败',
      summary: 'TCP 探测失败。',
      nextSteps: ['减少端口或并发后重试。'],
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
};

const DATABASE_EXEC_FAILED_COPY: { en: LocalizedCopy; zh: LocalizedCopy } = {
  en: {
    title: 'DB Query Failed',
    summary: 'Statement rejected by DB.',
    nextSteps: ['Check SQL and details.'],
  },
  zh: {
    title: '语句失败',
    summary: '数据库执行出错。',
    nextSteps: ['检查 SQL 与详情。'],
  },
};

const DATABASE_EXEC_MSG_RE =
  /sql|sqlite|jdbc|odbc|pdo|ora-\d+|mysql|postgres|sqlserver|hsqldb|derby|notadb|statement #\d+|syntax near|incomplete input|not a database|cannot commit|constraint|column "|relation "|table "/i;

function isDatabaseExecFailure(extracted: ExtractedError): boolean {
  if (extracted.code !== 'exec_failed') return false;
  if (extracted.sqlState || extracted.vendorCode) return true;
  return DATABASE_EXEC_MSG_RE.test(extracted.message);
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

export function classifyError(input: ErrorInput, locale: LocaleMode): AppError {
  const extracted = extractError(input);
  const category = resolveCategory(extracted.code, extracted.message, extracted.status);
  const descriptor = CATEGORY_DESCRIPTORS[category];
  const override = isDatabaseExecFailure(extracted)
    ? DATABASE_EXEC_FAILED_COPY
    : CODE_COPY_OVERRIDES[extracted.code];
  const localized = (override ?? descriptor)[locale];

  let summary = localized.summary;
  if (
    extracted.code === 'invalid_argument' &&
    extracted.message &&
    extracted.message !== extracted.code &&
    !/^HTTP\s+\d+$/i.test(extracted.message)
  ) {
    summary =
      locale === 'zh'
        ? `${localized.summary.replace(/。$/, '')}：${extracted.message}。`
        : `${localized.summary.replace(/\.$/, '')}: ${extracted.message}.`;
  }

  return {
    category,
    code: extracted.code || category,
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
    title,
    summary: description,
    nextStep: '',
    nextSteps: [],
    recommendedActions: ['retry'],
    technicalDetail,
    retryable: true,
  };
}

export function formatErrorMessage(error: AppError, locale: LocaleMode): string {
  if (!error.nextStep) {
    return error.summary;
  }
  const separator = locale === 'zh' ? '' : ' ';
  return `${error.summary}${separator}${error.nextStep}`;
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
