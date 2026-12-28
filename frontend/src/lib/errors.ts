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
      summary: 'The target host actively refused the connection.',
      nextSteps: [
        'Verify the target web service is running and listening on the configured port.',
        'Check the Endpoint URL host and port in Connection Settings.',
        'Confirm local or target firewall rules allow access to this port.',
      ],
    },
    zh: {
      title: '连接被拒绝',
      summary: '目标主机拒绝了当前连接请求。',
      nextSteps: [
        '确认目标 Web 服务已启动，并正在监听配置的端口。',
        '在连接设置中核对接入地址（Endpoint URL）的主机名与端口。',
        '检查本机或目标侧防火墙、安全组是否已放行该端口。',
      ],
    },
  },
  dns_failed: {
    category: 'dns_failed',
    recommendedActions: ['open_settings', 'check_proxy', 'retry'],
    retryable: true,
    en: {
      title: 'DNS Lookup Failed',
      summary: 'Unable to resolve the target hostname.',
      nextSteps: [
        'Check the domain spelling in Endpoint URL.',
        'Verify local DNS resolution or switch to an IP address.',
        'If the target is on an internal network, configure an HTTP or SOCKS5h proxy.',
      ],
    },
    zh: {
      title: 'DNS 解析失败',
      summary: '无法解析目标接入地址中的域名。',
      nextSteps: [
        '核对接入地址（Endpoint URL）中的域名拼写是否正确。',
        '检查本机 DNS 配置，或改用目标 IP 地址连接。',
        '若目标位于内网环境，请配置 HTTP 或 SOCKS5h 代理。',
      ],
    },
  },
  timeout: {
    category: 'timeout',
    recommendedActions: ['retry', 'open_settings', 'view_cached'],
    retryable: true,
    en: {
      title: 'Connection Timed Out',
      summary: 'The target did not respond before the request timeout.',
      nextSteps: [
        'Check network reachability, routing, and firewall policies between this host and the target.',
        'Confirm whether a proxy is required to reach this environment.',
        'Retry after verifying the target server is not overloaded.',
      ],
    },
    zh: {
      title: '连接超时',
      summary: '目标服务在超时时间内未返回响应。',
      nextSteps: [
        '检查当前主机到目标地址的网络连通性、路由与防火墙策略。',
        '确认访问该环境是否需要配置代理。',
        '确认目标服务未过载后重新尝试连接。',
      ],
    },
  },
  tls_failed: {
    category: 'tls_failed',
    recommendedActions: ['check_tls', 'open_settings', 'retry'],
    retryable: true,
    en: {
      title: 'TLS Verification Failed',
      summary: 'HTTPS certificate validation or TLS handshake failed.',
      nextSteps: [
        'Upload the matching Custom CA Certificate (PEM) in Connection Settings.',
        'Verify the endpoint hostname matches the certificate subject and has not expired.',
        'For isolated self-signed targets, disable strict TLS verification in Connection Settings.',
      ],
    },
    zh: {
      title: 'TLS 证书校验失败',
      summary: 'HTTPS 证书验证或 TLS 握手未能通过。',
      nextSteps: [
        '在连接设置中导入对应的自定义 CA 证书（PEM）。',
        '核对目标域名是否与证书匹配且证书未过期。',
        '若为隔离环境的自签名证书，可在连接设置中关闭严格 TLS 校验。',
      ],
    },
  },
  auth_failed: {
    category: 'auth_failed',
    recommendedActions: ['redeploy_script', 'open_settings', 'retry'],
    retryable: false,
    en: {
      title: 'Authentication Failed',
      summary: 'The target did not complete NNEP/4.0 authentication.',
      nextSteps: [
        'Confirm the deployed connector script uses the current site PSK.',
        'Check that the Traffic Profile and custom headers/query parameters match the deployed script.',
        'Regenerate and redeploy the connector script if the key or traffic profile changed.',
      ],
    },
    zh: {
      title: '认证失败',
      summary: '目标未通过 NNEP/4.0 协议认证握手。',
      nextSteps: [
        '确认目标服务器部署的连接器脚本使用的是当前站点 PSK。',
        '核对流量模板（Traffic Profile）与自定义请求头/Query 参数是否与已部署脚本一致。',
        '若密钥或流量模板已修改，请重新生成并部署连接器脚本。',
      ],
    },
  },
  runtime_mismatch: {
    category: 'runtime_mismatch',
    recommendedActions: ['open_settings', 'redeploy_script'],
    retryable: false,
    en: {
      title: 'Runtime Mismatch',
      summary: 'The remote connector reported a different runtime than configured for this site.',
      nextSteps: [
        'Update the site Runtime setting in Connection Settings to match the reported environment.',
        'Or redeploy the connector script matching the intended runtime.',
      ],
    },
    zh: {
      title: '运行时不匹配',
      summary: '目标连接器实际回报的运行时环境与站点配置不一致。',
      nextSteps: [
        '在连接设置中将站点「运行时环境」修改为目标实际环境。',
        '或按预期运行时重新生成并部署对应的连接器脚本。',
      ],
    },
  },
  script_not_deployed: {
    category: 'script_not_deployed',
    recommendedActions: ['redeploy_script', 'open_settings', 'retry'],
    retryable: false,
    en: {
      title: 'Connector Script Not Deployed',
      summary: 'The endpoint returned HTTP 404/405 and no active connector responded at this path.',
      nextSteps: [
        'Verify the connector script has been uploaded and loaded on the target server.',
        'Double-check the Endpoint URL path and HTTP method in Connection Settings.',
        'If Traffic Profile gate rules return 404 on mismatch, verify custom headers and query parameters.',
      ],
    },
    zh: {
      title: '连接器脚本未部署',
      summary: '接入地址返回 HTTP 404/405，当前路径未检测到生效的连接器。',
      nextSteps: [
        '确认连接器脚本已上传至目标服务器并成功加载。',
        '在连接设置中核对接入地址（Endpoint URL）路径及请求方法是否正确。',
        '若流量模板门控在未命中时返回 404，请核对自定义请求头与 Query 参数。',
      ],
    },
  },
  proxy_failed: {
    category: 'proxy_failed',
    recommendedActions: ['check_proxy', 'open_settings', 'retry'],
    retryable: true,
    en: {
      title: 'Proxy Connection Failed',
      summary: 'Unable to connect or authenticate through the configured proxy.',
      nextSteps: [
        'Verify the proxy service is running and reachable from this machine.',
        'Check the proxy scheme (http/https/socks5/socks5h), host, port, and credentials.',
        'Clear the proxy setting to test a direct connection if no proxy is needed.',
      ],
    },
    zh: {
      title: '代理连接失败',
      summary: '无法连接到已配置的代理服务器，或代理认证未通过。',
      nextSteps: [
        '确认代理服务已启动且本机可访问该代理地址。',
        '检查代理协议（http/https/socks5/socks5h）、主机、端口及认证凭据。',
        '若无需代理，请在连接设置中清空代理地址后重试。',
      ],
    },
  },
  redirect_blocked: {
    category: 'redirect_blocked',
    recommendedActions: ['open_settings'],
    retryable: false,
    en: {
      title: 'Redirect Blocked',
      summary: 'The endpoint returned an HTTP redirect, which is disabled for security.',
      nextSteps: [
        'Update the Endpoint URL to the final destination URL (for example, HTTPS or trailing path).',
        'Confirm no login gateway or reverse-proxy rule is redirecting connector traffic.',
      ],
    },
    zh: {
      title: '重定向已拦截',
      summary: '目标地址返回了 HTTP 重定向，平台已出于安全策略禁止自动跟随。',
      nextSteps: [
        '将接入地址修改为最终目标 URL（例如切换为 HTTPS 或补全完整路径）。',
        '确认反向代理或登录网关未将连接器请求重定向至其他页面。',
      ],
    },
  },
  credential_rebind: {
    category: 'credential_rebind',
    recommendedActions: ['confirm_credential', 'open_settings'],
    retryable: false,
    en: {
      title: 'Credential Binding Required',
      summary: 'The endpoint URL changed and credential rebinding has not been confirmed yet.',
      nextSteps: [
        'Click "Confirm Credential Binding" to authorize sending the existing PSK to the new URL.',
        'Or rotate the site key and deploy a new connector script if moving to a different host.',
      ],
    },
    zh: {
      title: '需确认凭证绑定',
      summary: '站点接入地址已变更，尚未确认将现有 PSK 绑定到新地址。',
      nextSteps: [
        '点击「确认凭证绑定」以允许向新地址发送当前 PSK。',
        '若已迁移至新主机，建议轮换密钥并重新部署连接器脚本。',
      ],
    },
  },
  site_archived: {
    category: 'site_archived',
    recommendedActions: ['view_cached'],
    retryable: false,
    en: {
      title: 'Site Archived',
      summary: 'Remote operations are disabled while this site is archived.',
      nextSteps: [
        'Unarchive the site from the Sites list to restore live operations.',
        'Or continue inspecting offline snapshot history in Diagnostics.',
      ],
    },
    zh: {
      title: '站点已归档',
      summary: '站点处于归档状态，所有远端操作均已禁用。',
      nextSteps: [
        '在站点列表中取消归档以恢复远端连接与操作。',
        '或继续在系统诊断中查看离线历史快照。',
      ],
    },
  },
  carrier_limit: {
    category: 'carrier_limit',
    recommendedActions: ['open_settings'],
    retryable: false,
    en: {
      title: 'Request Exceeds Carrier Limit',
      summary: 'The encoded payload exceeds the 4 KiB limit of non-body carriers.',
      nextSteps: [
        'Switch the Traffic Profile request carrier to a body carrier (raw_body, template, form_field, or multipart_field).',
        'Or use a preinstalled plugin that fits within the non-body carrier limit.',
      ],
    },
    zh: {
      title: '请求超出载体上限',
      summary: '编码后的请求数据超过非 Body 载体（Header/Cookie/Query）的 4 KiB 限制。',
      nextSteps: [
        '在流量模板中将请求载体切换为 Body 类型（raw_body、template、form_field 或 multipart_field）。',
        '或改用预装插件以减少单次传输负载。',
      ],
    },
  },
  invalid_config: {
    category: 'invalid_config',
    recommendedActions: ['open_settings'],
    retryable: false,
    en: {
      title: 'Invalid Configuration',
      summary: 'One or more configuration fields are invalid or conflict with current state.',
      nextSteps: ['Review the highlighted settings and fix invalid values before retrying.'],
    },
    zh: {
      title: '配置无效',
      summary: '部分配置参数不符合要求或与当前状态冲突。',
      nextSteps: ['请检查并修正相关配置项后重试。'],
    },
  },
  permission_denied: {
    category: 'permission_denied',
    recommendedActions: ['open_settings'],
    retryable: false,
    en: {
      title: 'Permission Denied',
      summary: 'The operation is not permitted by target permissions or MCP authorization policy.',
      nextSteps: [
        'Verify the target process has access to the requested resource or path.',
        'If invoked via MCP, verify the site authorization scopes, allowed roots, and expiry.',
      ],
    },
    zh: {
      title: '权限不足',
      summary: '目标主机权限或平台授权策略拒绝了此次操作。',
      nextSteps: [
        '确认目标进程对所访问的资源或路径具有相应权限。',
        '若通过 MCP 调用，请检查站点授权范围、允许根目录及有效期设置。',
      ],
    },
  },
  filesystem_error: {
    category: 'filesystem_error',
    recommendedActions: ['retry'],
    retryable: false,
    en: {
      title: 'File Operation Failed',
      summary: 'The remote filesystem rejected the requested operation.',
      nextSteps: [
        'Verify the target path exists and matches the expected file or directory type.',
        'Refresh the directory listing and retry the operation.',
      ],
    },
    zh: {
      title: '文件操作失败',
      summary: '远端文件系统无法完成当前操作。',
      nextSteps: ['确认目标路径存在且文件/目录类型匹配。', '刷新目录列表后重试。'],
    },
  },
  command_error: {
    category: 'command_error',
    recommendedActions: ['retry'],
    retryable: false,
    en: {
      title: 'Command Execution Failed',
      summary: 'The remote command could not complete successfully.',
      nextSteps: [
        'Check whether command execution is permitted in this runtime environment.',
        'Verify the working directory and command syntax, or increase the timeout.',
      ],
    },
    zh: {
      title: '命令执行失败',
      summary: '远端命令未能正常执行完成。',
      nextSteps: [
        '确认当前运行时环境允许执行系统命令。',
        '核对工作目录与命令参数，或适当调大超时时间后重试。',
      ],
    },
  },
  plugin_error: {
    category: 'plugin_error',
    recommendedActions: ['open_settings', 'retry'],
    retryable: false,
    en: {
      title: 'Plugin Operation Failed',
      summary: 'The target runtime or plugin generator could not complete this plugin action.',
      nextSteps: [
        'Verify the selected plugin is compatible with the target runtime.',
        'Refresh plugin state or inspect the runtime capabilities in Diagnostics.',
      ],
    },
    zh: {
      title: '插件操作失败',
      summary: '目标运行时或插件生成器未能完成此次插件操作。',
      nextSteps: [
        '确认所选插件与当前目标运行时环境兼容。',
        '刷新插件状态，或在系统诊断中查看运行时能力说明。',
      ],
    },
  },
  canceled: {
    category: 'canceled',
    recommendedActions: ['retry'],
    retryable: true,
    en: {
      title: 'Operation Canceled',
      summary: 'The operation was canceled before completion.',
      nextSteps: ['Click Retry whenever you are ready to run it again.'],
    },
    zh: {
      title: '操作已取消',
      summary: '当前操作在完成前已被取消。',
      nextSteps: ['如需继续，点击重试即可重新执行。'],
    },
  },
  network_error: {
    category: 'network_error',
    recommendedActions: ['retry', 'open_settings', 'view_cached'],
    retryable: true,
    en: {
      title: 'Network Connection Error',
      summary: 'The network connection was interrupted or could not be established.',
      nextSteps: [
        'Check network connectivity between this host and the target endpoint.',
        'Verify endpoint address, proxy settings, and firewall rules in Connection Settings.',
        'Retry the connection or enter Cached Mode to view saved snapshots.',
      ],
    },
    zh: {
      title: '网络连接异常',
      summary: '网络连接中断或未能成功建立。',
      nextSteps: [
        '检查当前主机与目标服务之间的网络连通性。',
        '在连接设置中核对接入地址、代理配置与防火墙策略。',
        '稍后重试连接，或进入离线缓存模式查看历史快照。',
      ],
    },
  },
  unknown: {
    category: 'unknown',
    recommendedActions: ['retry', 'open_settings'],
    retryable: true,
    en: {
      title: 'Request Failed',
      summary: 'The operation could not be completed due to an unexpected error.',
      nextSteps: [
        'Retry the operation.',
        'Inspect Connection Settings or review Technical Details for diagnostics.',
      ],
    },
    zh: {
      title: '操作失败',
      summary: '发生未预期的异常，当前操作未能完成。',
      nextSteps: ['请重试当前操作。', '核对连接配置，或查看技术详情中的诊断信息。'],
    },
  },
};

const CODE_COPY_OVERRIDES: Record<string, { en: LocalizedCopy; zh: LocalizedCopy }> = {
  unauthorized: {
    en: {
      title: 'Session Token Missing or Expired',
      summary:
        'Your NoOne desktop or dev browser session token is missing, invalid, or has expired.',
      nextSteps: [
        'Re-establish the dev browser session or reload from the NoOne desktop window.',
        'If the local backend restarted, refresh the page to obtain a new session token.',
      ],
    },
    zh: {
      title: '会话令牌缺失或已过期',
      summary: '当前 NoOne 桌面或开发浏览器会话令牌缺失、无效或已过期。',
      nextSteps: [
        '请重新建立开发浏览器会话，或从 NoOne 桌面窗口重新打开页面。',
        '若本地后端已重启，请刷新页面以重新获取会话令牌。',
      ],
    },
  },
  forbidden_origin: {
    en: {
      title: 'Browser Origin Rejected',
      summary: 'The backend rejected this browser page Origin under the loopback/dev-url policy.',
      nextSteps: [
        'Open the page using the exact loopback origin (dev_url) printed by the backend.',
        'Avoid mixing localhost and 127.0.0.1 or accessing through an unregistered dev port.',
      ],
    },
    zh: {
      title: '浏览器页面来源（Origin）被拒绝',
      summary: '后端依据本机回环 / dev-url 策略拒绝了当前浏览器页面的 Origin。',
      nextSteps: [
        '请使用后端启动日志中输出的精确回环地址（dev_url）打开页面。',
        '避免混用 localhost 与 127.0.0.1，或使用未登记的开发端口访问。',
      ],
    },
  },
  forbidden_host: {
    en: {
      title: 'Non-Loopback Host Rejected',
      summary: 'The backend rejected the HTTP Host header because only loopback hosts are allowed.',
      nextSteps: ['Access the local control plane via 127.0.0.1, localhost, or [::1].'],
    },
    zh: {
      title: '非回环 Host 请求被拒绝',
      summary: '后端拒绝了当前请求的 Host 头，本地控制面仅允许回环地址访问。',
      nextSteps: ['请通过 127.0.0.1、localhost 或 [::1] 访问本地控制面。'],
    },
  },
  credential_missing: {
    en: {
      title: 'Local Credentials Missing',
      summary: 'The site PSK was not found in the local workspace database.',
      nextSteps: [
        'Open Connection Settings and rotate the site key to generate a new PSK.',
        'Redeploy the newly generated connector script to the target server.',
      ],
    },
    zh: {
      title: '本地凭证缺失',
      summary: '本地工作区数据库中未找到该站点的 PSK。',
      nextSteps: [
        '打开连接设置并执行「轮换密钥」以生成新的 PSK。',
        '将新生成的连接器脚本重新部署至目标服务器。',
      ],
    },
  },
  tunnel_proxy_listen_conflict: {
    en: {
      title: 'Listen Port Conflict',
      summary: 'The configured loopback listen host and port are already in use.',
      nextSteps: [
        'Choose another loopback port or set port to 0 for an automatic free port, then retry.',
      ],
    },
    zh: {
      title: '监听端口冲突',
      summary: '指定的本机回环监听地址和端口已被占用。',
      nextSteps: ['请更换其他本机空闲端口，或将端口设为 0 自动分配空闲端口后重试。'],
    },
  },
  tunnel_denied: {
    en: {
      title: 'Blocked by Upstream Tunnel Policy',
      summary: 'The upstream proxy hop rejected this target according to its tunnel egress policy.',
      nextSteps: [
        'Review the upstream hop site Tunnel Policy (allowlist/denylist target and port rules).',
      ],
    },
    zh: {
      title: '被上游隧道出口策略拒绝',
      summary: '上游跳板站点依据其隧道出口策略拒绝了本次目标连接。',
      nextSteps: ['请检查上游跳板站点的隧道出口策略（白名单/黑名单目标与端口规则）。'],
    },
  },
  invalid_proxy: {
    en: {
      title: 'Invalid Proxy URL',
      summary: 'The configured proxy address format is invalid.',
      nextSteps: [
        'Use http://, https://, socks5://, or socks5h:// with a valid host and port.',
        'Remove any trailing path, query string, or fragment from the proxy URL.',
      ],
    },
    zh: {
      title: '代理地址格式无效',
      summary: '配置的代理地址不符合协议或格式规范。',
      nextSteps: [
        '请使用 http://、https://、socks5:// 或 socks5h:// 开头并包含有效主机与端口。',
        '确认代理地址中不包含路径、Query 参数或锚点。',
      ],
    },
  },
  invalid_ca_cert: {
    en: {
      title: 'Invalid CA Certificate',
      summary: 'The custom CA certificate PEM could not be parsed.',
      nextSteps: [
        'Paste a valid PEM-encoded X.509 certificate including BEGIN/END CERTIFICATE markers.',
        'Or clear the custom CA field to use system root certificates.',
      ],
    },
    zh: {
      title: '自定义 CA 证书无效',
      summary: '无法解析提供的自定义 CA 证书 PEM 内容。',
      nextSteps: [
        '请粘贴完整的 PEM 格式 X.509 证书（包含 BEGIN/END CERTIFICATE 标记）。',
        '或清空自定义 CA 字段以使用系统根证书。',
      ],
    },
  },
  invalid_endpoint: {
    en: {
      title: 'Invalid Endpoint URL',
      summary: 'The configured Endpoint URL is missing or malformed.',
      nextSteps: [
        'Enter a complete URL starting with http://, https://, ws://, or wss:// in Connection Settings.',
      ],
    },
    zh: {
      title: '接入地址无效',
      summary: '接入地址（Endpoint URL）为空或格式不正确。',
      nextSteps: ['请在连接设置中填写以 http://、https://、ws:// 或 wss:// 开头的完整地址。'],
    },
  },
  invalid_headers: {
    en: {
      title: 'Invalid Custom Headers or Query Params',
      summary: 'Custom HTTP headers or query parameters contain invalid names or reserved fields.',
      nextSteps: [
        'Check header and parameter names for illegal characters or line breaks.',
        'Do not override reserved headers such as Content-Type, Content-Length, or Transfer-Encoding.',
      ],
    },
    zh: {
      title: '自定义请求头或参数无效',
      summary: '自定义 HTTP 请求头或 Query 参数包含非法字符或保留字段。',
      nextSteps: [
        '检查请求头及参数名称是否包含非法字符或换行符。',
        '请勿覆盖 Content-Type、Content-Length、Transfer-Encoding 等保留请求头。',
      ],
    },
  },
  conflict: {
    en: {
      title: 'Resource Conflict',
      summary: 'An item with the same name or identifier already exists.',
      nextSteps: ['Choose a different name and submit again.'],
    },
    zh: {
      title: '名称或资源冲突',
      summary: '当前层级已存在同名或冲突的资源。',
      nextSteps: ['请更换名称后重新提交。'],
    },
  },
  already_running: {
    en: {
      title: 'Task Already Running',
      summary: 'Another collection task is already running for this site.',
      nextSteps: ['Wait for the active collection run to finish, then refresh.'],
    },
    zh: {
      title: '任务正在执行中',
      summary: '该站点已有正在进行的诊断采集任务。',
      nextSteps: ['请等待当前任务完成后再刷新或重新采集。'],
    },
  },
  path_not_found: {
    en: {
      title: 'Path Not Found',
      summary: 'The requested file or directory does not exist on the target host.',
      nextSteps: ['Verify the path spelling or refresh the parent directory.'],
    },
    zh: {
      title: '路径不存在',
      summary: '目标主机上不存在指定的文件或目录。',
      nextSteps: ['核对路径拼写，或刷新上级目录列表。'],
    },
  },
  dir_not_empty: {
    en: {
      title: 'Directory Not Empty',
      summary: 'The directory still contains files or subdirectories.',
      nextSteps: ['Enable recursive deletion if you intend to remove the entire directory.'],
    },
    zh: {
      title: '目录非空',
      summary: '目标目录中仍包含文件或子目录。',
      nextSteps: ['如需删除整个目录及其内容，请勾选「递归删除」后重试。'],
    },
  },
  not_a_file: {
    en: {
      title: 'Target Is a Directory',
      summary: 'The selected path is a directory, not a regular file.',
      nextSteps: ['Open the directory instead, or select a regular file.'],
    },
    zh: {
      title: '目标是目录而非文件',
      summary: '所选路径是一个目录，无法按文件打开或读取。',
      nextSteps: ['请直接进入该目录，或选择普通文件。'],
    },
  },
  not_a_directory: {
    en: {
      title: 'Target Is Not a Directory',
      summary: 'The specified path is not a directory.',
      nextSteps: ['Enter a valid directory path or navigate to its parent directory.'],
    },
    zh: {
      title: '目标不是目录',
      summary: '指定路径不是目录，无法列出子项。',
      nextSteps: ['请输入有效的目录路径，或返回上级目录。'],
    },
  },
  already_exists: {
    en: {
      title: 'Target Already Exists',
      summary:
        'A file or directory already exists at the destination path and overwrite is disabled.',
      nextSteps: ['Choose another destination path, or enable overwrite before retrying.'],
    },
    zh: {
      title: '目标已存在',
      summary: '目标路径已存在同名文件或目录，且当前未开启覆盖选项。',
      nextSteps: ['更换目标路径，或启用「覆盖已有目标」后重试。'],
    },
  },
  output_exists: {
    en: {
      title: 'Archive Output Already Exists',
      summary: 'The target archive path already exists and overwrite is disabled.',
      nextSteps: ['Choose a different output path, or enable overwrite before retrying.'],
    },
    zh: {
      title: '归档输出路径已存在',
      summary: '目标归档文件已存在，且当前未开启覆盖选项。',
      nextSteps: ['更换输出路径，或开启「覆盖已存在的输出文件」后重试。'],
    },
  },
  unsafe_archive_entry: {
    en: {
      title: 'Unsafe Archive Entry Blocked',
      summary:
        'Pre-extraction validation detected unsafe archive entries (such as absolute paths, path traversal, symlink escape, control characters, or case conflicts) and aborted before writing to disk.',
      nextSteps: [
        'Inspect the archive entries to review each flagged violation.',
        'Repackage the archive with clean relative paths before extracting.',
      ],
    },
    zh: {
      title: '归档安全预检拦截了不安全条目',
      summary:
        '解压前安全检查发现不安全归档条目（如绝对路径、目录穿越、符号链接逃逸、文件名控制字符或大小写冲突），已在写入磁盘前中止解压。',
      nextSteps: ['在归档检查器中查看每条违规原因。', '重新打包为规范相对路径的归档后再执行解压。'],
    },
  },
  corrupt_archive: {
    en: {
      title: 'Corrupt or Invalid Archive',
      summary: 'The archive header, central directory, or compressed stream could not be verified.',
      nextSteps: [
        'Verify the file is a complete, standard ZIP archive.',
        'Re-upload or re-create the archive and retry.',
      ],
    },
    zh: {
      title: '归档文件损坏或格式无效',
      summary: '归档头、中央目录或压缩数据流校验失败，无法解析或解压。',
      nextSteps: ['确认目标文件为完整标准的 ZIP 归档。', '重新上传或重新生成归档后重试。'],
    },
  },
  password_required: {
    en: {
      title: 'Archive Password Required',
      summary: 'This ZIP archive contains encrypted entries and requires a password to extract.',
      nextSteps: ['Enter the archive password and retry extraction.'],
    },
    zh: {
      title: '需要输入归档密码',
      summary: '该 ZIP 归档包含加密条目，需要提供密码后才能解压。',
      nextSteps: ['填写归档密码后重新执行解压。'],
    },
  },
  invalid_password: {
    en: {
      title: 'Incorrect Archive Password',
      summary: 'The provided password failed ZipCrypto verification for one or more entries.',
      nextSteps: ['Verify the archive password and retry extraction.'],
    },
    zh: {
      title: '归档密码错误',
      summary: '所提供的密码未通过 ZipCrypto 校验，无法解密归档条目。',
      nextSteps: ['核对归档密码后重新尝试解压。'],
    },
  },
  invalid_shell_path: {
    en: {
      title: 'Invalid Custom Shell Path',
      summary:
        'The custom shell path must be an absolute path without control characters and at most 1024 bytes.',
      nextSteps: ['Update or clear the custom shell path in Terminal Options and retry.'],
    },
    zh: {
      title: '自定义 Shell 路径无效',
      summary: '自定义 Shell 路径必须为不含控制字符的绝对路径，且不超过 1024 字节。',
      nextSteps: ['在终端选项中修正或清空自定义 Shell 路径后重试。'],
    },
  },
  invalid_command_template: {
    en: {
      title: 'Invalid Command Template',
      summary:
        'The command template must contain {{command}} or {{cmd}} and not exceed 8192 bytes.',
      nextSteps: ['Update or clear the command template in Terminal Options and retry.'],
    },
    zh: {
      title: '命令执行模板无效',
      summary: '命令执行模板必须包含 {{command}} 或 {{cmd}} 占位符，且不超过 8192 字节。',
      nextSteps: ['在终端选项中修正或清空命令执行模板后重试。'],
    },
  },
  unsupported_format: {
    en: {
      title: 'Unsupported Archive Format',
      summary:
        'The archive uses an unsupported format, compression method, encryption scheme, or ZIP64 layout.',
      nextSteps: [
        'Use a standard ZIP archive with Store or Deflate compression (plain or traditional ZipCrypto).',
      ],
    },
    zh: {
      title: '不支持的归档格式',
      summary: '该归档使用了不支持的格式、压缩算法、加密方案或 ZIP64 结构。',
      nextSteps: ['请使用标准的 Store/Deflate ZIP 归档（支持明文或传统 ZipCrypto 加密）。'],
    },
  },
  payload_too_large: {
    en: {
      title: 'File Too Large for Single Write',
      summary: 'The content exceeds the single-write size limit.',
      nextSteps: ['Use chunked file upload instead of direct text save.'],
    },
    zh: {
      title: '文件体积超过单次写入上限',
      summary: '待写入内容超过单次保存的大小限制。',
      nextSteps: ['请使用分片上传功能上传该文件。'],
    },
  },
  checksum_mismatch: {
    en: {
      title: 'Checksum Verification Failed',
      summary: 'The transferred content failed SHA-256 integrity verification and was aborted.',
      nextSteps: ['Retry the upload or download over a stable network connection.'],
    },
    zh: {
      title: '文件校验和不匹配',
      summary: '传输内容的 SHA-256 完整性校验未通过，写入已中止。',
      nextSteps: ['请检查网络稳定性后重新上传或下载。'],
    },
  },
  exec_disabled: {
    en: {
      title: 'Command Execution Disabled',
      summary: 'The target runtime restricts system command execution.',
      nextSteps: ['Use Diagnostics or File Manager, or check target runtime security policies.'],
    },
    zh: {
      title: '命令执行受限',
      summary: '目标运行时安全策略禁用了系统命令执行功能。',
      nextSteps: ['请改用系统诊断或文件管理，或检查目标运行时的执行限制。'],
    },
  },
  exec_timeout: {
    en: {
      title: 'Command Timed Out',
      summary: 'The command exceeded the configured execution timeout.',
      nextSteps: ['Increase the timeout value or run a shorter non-blocking command.'],
    },
    zh: {
      title: '命令执行超时',
      summary: '远端命令超过了设定的执行超时时间。',
      nextSteps: ['调大超时时间，或改用耗时更短的非阻塞命令。'],
    },
  },
  invalid_cwd: {
    en: {
      title: 'Invalid Working Directory',
      summary: 'The specified working directory does not exist on the target host.',
      nextSteps: ['Switch to an existing directory (such as App Root) and run the command again.'],
    },
    zh: {
      title: '工作目录无效',
      summary: '目标主机上不存在指定的工作目录。',
      nextSteps: ['切换到有效目录（如应用根目录）后重新执行命令。'],
    },
  },
  unsupported_runtime: {
    en: {
      title: 'Unsupported Runtime',
      summary: 'This plugin or capability is not supported on the target runtime.',
      nextSteps: ['Select a plugin compatible with the site runtime.'],
    },
    zh: {
      title: '当前运行时不支持',
      summary: '该插件或功能暂不支持当前目标运行时环境。',
      nextSteps: ['请选择与该站点运行时匹配的插件。'],
    },
  },
  cache_unsupported: {
    en: {
      title: 'Plugin Cache Not Supported',
      summary:
        'The target runtime runs in stateless ephemeral mode without persistent plugin caching.',
      nextSteps: ['Invoke plugins directly without pre-staging them in remote memory.'],
    },
    zh: {
      title: '不支持常驻插件缓存',
      summary: '目标运行时处于无状态（ephemeral）模式，不支持远端内存常驻缓存。',
      nextSteps: ['可直接调用插件，无需预先驻留到远端内存。'],
    },
  },
  javagen_unavailable: {
    en: {
      title: 'Advanced Java Generator Unavailable',
      summary: 'The local advanced Java generator runtime is not available.',
      nextSteps: ['Switch to Builtin Template mode or verify the bundled JRE/javagen runtime.'],
    },
    zh: {
      title: '高级 Java 生成器不可用',
      summary: '未检测到可用的本地高级 Java 生成器运行环境。',
      nextSteps: ['切换为「内置模板」模式，或检查本地 JRE/javagen 组件完整性。'],
    },
  },
  invalid_ip: {
    en: {
      title: 'Invalid Scan Target',
      summary: 'The target IP address or hostname is empty or malformed.',
      nextSteps: [
        'Enter a valid IPv4, IPv6, or hostname without protocol prefix or path (for example 127.0.0.1 or 10.0.0.12).',
      ],
    },
    zh: {
      title: '目标地址无效',
      summary: '扫描目标 IP 或主机名为空或格式不正确。',
      nextSteps: [
        '请输入合法的 IPv4、IPv6 或主机名，勿包含协议前缀或路径（例如 127.0.0.1 或 10.0.0.12）。',
      ],
    },
  },
  invalid_ports: {
    en: {
      title: 'Invalid Port Expression',
      summary:
        'The port list contains invalid syntax, out-of-range numbers, or exceeds the 1024-port limit.',
      nextSteps: [
        'Use comma-separated ports or ascending ranges between 1 and 65535 (for example 22, 80, 8000-8010) within 1024 unique ports.',
      ],
    },
    zh: {
      title: '端口表达式无效',
      summary: '端口列表中存在非法字符、越界端口号，或去重后超过 1024 个端口上限。',
      nextSteps: [
        '请使用逗号分隔的端口或升序区间（1-65535，例如 22, 80, 8000-8010），且总端口数不超过 1024。',
      ],
    },
  },
  port_scan_failed: {
    en: {
      title: 'Risk Port Scan Failed',
      summary: 'The remote site could not complete the TCP port probe.',
      nextSteps: [
        'Verify the target host is reachable from the site and retry with fewer ports or lower concurrency.',
        'Check whether host firewall rules or runtime execution limits interrupted the probe.',
      ],
    },
    zh: {
      title: '风险端口检测失败',
      summary: '受管站点未能完成本次 TCP 端口探测。',
      nextSteps: [
        '确认目标主机可从该站点网络连通，并尝试缩小端口范围或降低并发数后重试。',
        '检查目标防火墙策略或运行时单次执行上限是否中断了探测任务。',
      ],
    },
  },
  traffic_profile_in_use: {
    en: {
      title: 'Traffic Profile In Use',
      summary:
        'This traffic profile is referenced by existing sites and cannot be modified, rotated, or deleted.',
      nextSteps: [
        'Clone this profile to create a modifiable copy, or switch referencing sites to another profile first.',
      ],
    },
    zh: {
      title: '流量模板已被站点引用',
      summary: '该流量模板当前已被站点引用，配置、连接密码与删除操作均已锁定。',
      nextSteps: ['请克隆为新的自定义模板后再修改，或先将关联站点切换至其他模板。'],
    },
  },
  connection_lost: {
    en: {
      title: 'Database Connection Lost',
      summary: 'The active database connection was closed or interrupted by the remote server.',
      nextSteps: [
        'Click Reconnect Database to open a fresh session and reload the catalog.',
        'Verify the database server is running and reachable from the target host.',
      ],
    },
    zh: {
      title: '数据库连接已断开',
      summary: '当前数据库连接已被远端关闭或网络中断。',
      nextSteps: [
        '点击「重新连接数据库」以重建会话并刷新目录。',
        '确认数据库服务运行正常且受管主机可正常连通。',
      ],
    },
  },
  driver_missing: {
    en: {
      title: 'Database Driver Missing',
      summary: 'No matching database driver was found on the target runtime.',
      nextSteps: [
        'Open Driver Diagnostics to inspect detected runtimes and upload a compatible driver JAR.',
        'Or specify explicit driver paths in the connection advanced settings.',
      ],
    },
    zh: {
      title: '缺少数据库驱动',
      summary: '目标运行时环境中未找到匹配的数据库驱动。',
      nextSteps: [
        '打开「驱动诊断」查看环境检测结果并上传兼容的驱动 JAR。',
        '或在连接高级配置中显式指定驱动路径。',
      ],
    },
  },
  driver_load_failed: {
    en: {
      title: 'Database Driver Load Failed',
      summary: 'The configured database driver JAR or class could not be loaded.',
      nextSteps: [
        'Verify the JAR path exists on the target host and matches the configured driver class name.',
        'Open Driver Diagnostics to inspect JAR compatibility and upload a valid driver.',
      ],
    },
    zh: {
      title: '数据库驱动加载失败',
      summary: '无法加载已配置的数据库驱动 JAR 或驱动类。',
      nextSteps: [
        '确认目标主机上存在对应 JAR 文件且驱动类名拼写正确。',
        '打开「驱动诊断」检查 JAR 兼容性并重新上传有效驱动。',
      ],
    },
  },
  driver_jvm_incompatible: {
    en: {
      title: 'Driver Incompatible with Target JVM',
      summary:
        'The JDBC driver bytecode version is newer than the JVM running on the target server.',
      nextSteps: [
        'Upload an older JDBC driver build whose class major version matches the target JVM.',
        'Check the target JVM class major version in Driver Diagnostics.',
      ],
    },
    zh: {
      title: '驱动与目标 JVM 不兼容',
      summary: '所选 JDBC 驱动的字节码版本高于目标服务器的 JVM 版本。',
      nextSteps: [
        '上传与目标 JVM 主版本号兼容的 JDBC 驱动版本。',
        '在「驱动诊断」中核对目标 JVM 支持的最高字节码主版本。',
      ],
    },
  },
  provider_missing: {
    en: {
      title: 'Database Provider Missing',
      summary:
        'The required database provider assembly or extension is not installed on the target.',
      nextSteps: [
        'Inspect available providers in Driver Diagnostics.',
        'Configure an alternate provider or specify provider assembly paths in advanced settings.',
      ],
    },
    zh: {
      title: '缺少数据库提供程序',
      summary: '目标环境中未安装所需的数据库 Provider 程序集或扩展。',
      nextSteps: [
        '在「驱动诊断」中查看目标环境已检测到的可用 Provider。',
        '更换可用 Provider 或在连接高级设置中指定程序集路径。',
      ],
    },
  },
  cli_missing: {
    en: {
      title: 'Database CLI Tool Missing',
      summary: 'The required local database CLI binary was not found on the target host.',
      nextSteps: [
        'Specify the absolute CLI binary path in connection advanced settings.',
        'Or switch to a driver/wire backend supported by the target runtime.',
      ],
    },
    zh: {
      title: '缺少数据库 CLI 工具',
      summary: '目标主机上未找到所需的数据库命令行工具。',
      nextSteps: [
        '在连接高级设置中指定 CLI 可执行文件的绝对路径。',
        '或改用目标运行时支持的原生协议/驱动后端。',
      ],
    },
  },
  constraint_violation: {
    en: {
      title: 'Database Constraint Violation',
      summary:
        'The change violated a primary key, unique, foreign key, or not-null database constraint.',
      nextSteps: [
        'Review the highlighted row, fix conflicting or missing values, and commit again.',
        'Inspect Technical Details for the exact SQLSTATE and vendor error code.',
      ],
    },
    zh: {
      title: '违反数据库约束',
      summary: '本次变更违反了主键、唯一键、外键或非空等数据库约束。',
      nextSteps: [
        '检查高亮标记的变更行，修正冲突或缺失字段后重新提交。',
        '在技术详情中查看具体的 SQLSTATE 与数据库错误码。',
      ],
    },
  },
  transaction_state_error: {
    en: {
      title: 'Session Busy or Invalid Transaction State',
      summary:
        'Another statement is currently running on this session, or the transaction state does not allow this operation.',
      nextSteps: [
        'Wait for the active statement to finish, or roll back a failed transaction before retrying.',
        'If the session remains stuck, click Reconnect Database to open a fresh session.',
      ],
    },
    zh: {
      title: '会话忙或事务状态异常',
      summary: '当前有状态会话正在执行其他语句，或事务状态不允许执行此操作。',
      nextSteps: [
        '等待当前语句完成，或先回滚失败事务后再重试。',
        '若会话持续异常，请点击「重新连接数据库」建立新会话。',
      ],
    },
  },
  worker_affinity_lost: {
    en: {
      title: 'Remote Worker Affinity Lost',
      summary:
        'The request was routed to a different remote worker that does not hold this session.',
      nextSteps: [
        'Click Reconnect Database to open a new session.',
        'Any uncommitted interactive transaction on the previous worker has been discarded.',
      ],
    },
    zh: {
      title: '远端工作进程亲和性失效',
      summary: '请求被路由至其他远端工作进程，原数据库会话已不可达。',
      nextSteps: [
        '点击「重新连接数据库」以重建新的数据库会话。',
        '原工作进程上未提交的交互事务已失效，请确认数据状态后继续操作。',
      ],
    },
  },
  session_not_found: {
    en: {
      title: 'Database Session Not Found',
      summary: 'The database session no longer exists or belongs to a different connection.',
      nextSteps: [
        'Click Reconnect Database to establish a fresh session.',
        'Retry the query or reload the table after reconnecting.',
      ],
    },
    zh: {
      title: '数据库会话不存在',
      summary: '目标数据库会话已关闭、被回收或不属于当前连接。',
      nextSteps: ['点击「重新连接数据库」以建立新的会话。', '重连后重新执行查询或刷新数据表。'],
    },
  },
  session_expired: {
    en: {
      title: 'Database Session Expired',
      summary: 'The database session timed out due to inactivity and was closed.',
      nextSteps: ['Click Reconnect Database to open a new session and continue working.'],
    },
    zh: {
      title: '数据库会话已过期',
      summary: '数据库会话因长时间空闲已自动过期关闭。',
      nextSteps: ['点击「重新连接数据库」建立新会话后继续操作。'],
    },
  },
  read_only_violation: {
    en: {
      title: 'Read-Only Mode Active',
      summary: 'Write statements and row mutations are blocked on a read-only database connection.',
      nextSteps: [
        'Edit the connection settings and disable Read-Only mode if writes are intended.',
      ],
    },
    zh: {
      title: '只读模式已阻止写入',
      summary: '当前数据库连接处于只读模式，禁止执行写语句或行变更。',
      nextSteps: ['如确需写入数据，请在连接设置中关闭「只读模式」。'],
    },
  },
  cancelled: {
    en: {
      title: 'Operation Cancelled',
      summary: 'The database operation was cancelled before completion.',
      nextSteps: ['Run the statement again when ready.'],
    },
    zh: {
      title: '操作已取消',
      summary: '数据库操作在完成前已被取消。',
      nextSteps: ['需要时可重新执行该语句。'],
    },
  },
  export_cancelled: {
    en: {
      title: 'Export Cancelled',
      summary: 'The background database export task was cancelled.',
      nextSteps: ['Start a new export task if you still need the exported file.'],
    },
    zh: {
      title: '导出任务已取消',
      summary: '后台数据库导出任务已取消。',
      nextSteps: ['如仍需导出数据，请重新发起导出任务。'],
    },
  },
  result_too_large: {
    en: {
      title: 'Result Exceeds Size Budget',
      summary:
        'A single row or result payload exceeded the configured byte budget for safe transport.',
      nextSteps: [
        'Narrow the SELECT column list or filter rows with WHERE / LIMIT.',
        'Avoid fetching oversized BLOB or TEXT columns in a single page.',
      ],
    },
    zh: {
      title: '结果体积超出传输预算',
      summary: '单行数据或结果集大小超过了安全传输字节上限。',
      nextSteps: [
        '减少 SELECT 查询列或增加 WHERE / LIMIT 条件缩小结果集。',
        '避免在单次分页中直接读取超大 BLOB 或长文本字段。',
      ],
    },
  },
  sql_syntax_error: {
    en: {
      title: 'SQL Syntax or Type Error',
      summary:
        'The database rejected the SQL statement due to a syntax error, type mismatch, or invalid expression.',
      nextSteps: [
        'Review the SQL syntax, dialect keywords, and column value types near the reported position.',
        'Inspect Technical Details for the exact SQLSTATE and database error message.',
      ],
    },
    zh: {
      title: 'SQL 语法或类型错误',
      summary: '数据库因语法错误、类型不匹配或无效表达式拒绝了该 SQL 语句。',
      nextSteps: [
        '检查报错位置附近的 SQL 语法、方言关键字及字段值类型。',
        '展开技术详情查看具体的 SQLSTATE 与数据库原始报错信息。',
      ],
    },
  },
  data_type_error: {
    en: {
      title: 'Invalid Data Type or Value',
      summary: 'One or more values could not be converted to the target column data type.',
      nextSteps: [
        'Verify boolean, numeric, date/time, and JSON values match the column definition.',
        'Inspect Technical Details for the exact column name and SQLSTATE reported by the database.',
      ],
    },
    zh: {
      title: '数据类型或格式无效',
      summary: '部分字段值无法转换为目标列的数据类型。',
      nextSteps: [
        '核对布尔值、数值、日期时间或 JSON 字段是否符合列定义要求。',
        '展开技术详情查看数据库返回的具体列名与 SQLSTATE。',
      ],
    },
  },
  object_not_found: {
    en: {
      title: 'Database Object Not Found',
      summary:
        'The referenced table, view, schema, or column does not exist in the active database context.',
      nextSteps: [
        'Verify the active database and schema in the top context bar and refresh the catalog.',
        'Check identifier spelling and case sensitivity for the target database dialect.',
      ],
    },
    zh: {
      title: '数据库对象不存在',
      summary: '当前数据库上下文中不存在指定的表、视图、模式或列。',
      nextSteps: [
        '在顶部上下文栏核对当前数据库与模式，并刷新对象目录。',
        '检查标识符拼写以及目标数据库方言的大小写规则。',
      ],
    },
  },
  capability_unsupported: {
    en: {
      title: 'Operation Unsupported by Database Driver',
      summary:
        'The active database engine, driver, or session mode does not support this operation.',
      nextSteps: [
        'Inspect Session Capabilities in the Diagnostics panel to verify supported features.',
        'If cancelling an active query is unsupported, reconnect or reset the database session instead.',
      ],
    },
    zh: {
      title: '当前数据库驱动不支持该操作',
      summary: '当前数据库引擎、驱动或会话模式不支持执行此操作。',
      nextSteps: [
        '在右侧「诊断」面板中查看当前后端支持的会话能力。',
        '若驱动不支持取消运行中的查询，请改为重新连接或重置会话。',
      ],
    },
  },
  invalid_argument: {
    en: {
      title: 'Invalid Request Parameters',
      summary: 'One or more request parameters or field values are missing or invalid.',
      nextSteps: [
        'Review the highlighted inputs or SQL parameters and correct invalid values before retrying.',
      ],
    },
    zh: {
      title: '请求参数无效',
      summary: '一个或多个请求参数或字段值缺失或不符合格式要求。',
      nextSteps: ['请核对并修正相关输入项或 SQL 参数后重试。'],
    },
  },
};

const DATABASE_EXEC_FAILED_COPY: { en: LocalizedCopy; zh: LocalizedCopy } = {
  en: {
    title: 'Database Query Execution Failed',
    summary: 'The database returned an error while executing the statement.',
    nextSteps: [
      'Review the SQL statement, target database/schema, and column values for dialect or runtime errors.',
      'Inspect Technical Details for the vendor error code, SQLSTATE, and driver message.',
    ],
  },
  zh: {
    title: '数据库语句执行失败',
    summary: '数据库在执行该语句时返回了错误。',
    nextSteps: [
      '检查 SQL 语句、目标库/模式及字段值是否符合目标数据库方言要求。',
      '展开技术详情查看数据库错误码、SQLSTATE 及驱动原始报错。',
    ],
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
