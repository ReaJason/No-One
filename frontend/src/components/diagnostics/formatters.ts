export interface SysInfoSnapshotData {
  schema_version?: string;
  meta?: {
    sample_id?: string;
    observed_at?: string;
    probe_scope?: string;
    sections_included?: string[];
    probe_duration_ms?: number;
    plugin_id?: string;
    plugin_version?: string;
    probe_warnings?: string[];
  };
  identity?: {
    instance_fingerprint?: string;
    host_instance_id?: string;
    worker_id?: string;
  };
  runtime?: {
    language?: string;
    language_version?: string;
    major?: number;
    minor?: number;
    patch?: number;
    implementation?: string;
    vendor?: string;
    framework?: string;
    container?: string;
    sapi_or_host?: string;
    bitness?: number;
    reactive?: boolean;
    charset?: string;
    timezone?: string;
    config_paths?: string[];
    details?: {
      jvm?: {
        vm_version?: string;
        class_version?: string;
        loaded_class_count?: number;
        thread_peak?: number;
        thread_daemon?: number;
        deadlocked_thread_count?: number;
        servlet_api?: string;
        dubbo_detected?: boolean;
        webflux_detected?: boolean;
        grpc_detected?: boolean;
        grpc_version?: string;
        scg_detected?: boolean;
        scg_version?: string;
        xxljob_detected?: boolean;
        xxljob_version?: string;
        quartz_detected?: boolean;
        quartz_version?: string;
        module_access_restricted?: boolean;
        classloader_classes_readable?: boolean;
        thread_locals_readable?: boolean;
        diagnostic_command?: boolean;
        heap_dump?: boolean;
        deadlock_detection?: boolean;
        lock_details?: boolean;
        thread_cpu_time?: boolean;
        input_args?: string[];
      };
      php?: {
        sapi?: string;
        zend_version?: string;
        ini_loaded_file?: string;
        ini_scanned_count?: number;
        error_log_path?: string;
        opcache?: {
          enabled?: boolean;
          jit_enabled?: boolean;
          mem_total_bytes?: number;
          mem_used_bytes?: number;
          mem_free_bytes?: number;
          hit_rate_pct?: number;
          entry_count?: number;
        };
        apcu?: {
          enabled?: boolean;
          mem_total_bytes?: number;
          mem_used_bytes?: number;
          mem_free_bytes?: number;
        };
        post_max_size_bytes?: number;
        upload_max_filesize_bytes?: number;
        allow_url_fopen?: boolean;
      };
      dotnet?: {
        clr_version?: string;
        framework_description?: string;
        is_core?: boolean;
        app_domain_name?: string;
        is_iis_hosted?: boolean;
        is_aspnet_core?: boolean;
        threadpool_worker_avail?: number;
        threadpool_worker_max?: number;
        threadpool_io_avail?: number;
        threadpool_io_max?: number;
        gc_latency_mode?: string;
        assembly_load_context_collectible?: boolean;
      };
      node?: {
        v8_version?: string;
        uv_version?: string;
        openssl_version?: string;
        modules_abi?: string;
        worker_threads_available?: boolean;
        vm_available?: boolean;
        external_bytes?: number;
        array_buffers_bytes?: number;
        event_loop_delay_ms_p99?: number;
        active_handles_count?: number;
        active_requests_count?: number;
      };
      asp?: Record<string, unknown>;
    };
  };
  host?: {
    hostname?: string;
    os_family?: string;
    os_name?: string;
    os_version?: string;
    kernel_version?: string;
    arch?: string;
    cpu_cores?: number;
    load_avg?: number[];
    total_memory_bytes?: number;
    free_memory_bytes?: number;
    uptime_sec?: number;
  };
  process?: {
    pid?: number;
    ppid?: number;
    user?: string;
    group?: string;
    uid?: number;
    gid?: number;
    is_privileged?: boolean;
    start_time?: string;
    uptime_sec?: number;
    thread_count?: number;
    handle_count?: number;
    max_execution_time_sec?: number;
    cpu_time_ms?: number;
  };
  container?: {
    is_container?: boolean;
    runtime?: string;
    container_id?: string;
    k8s_detected?: boolean;
    k8s_namespace?: string;
    k8s_pod_name?: string;
    cgroup_version?: number;
    cgroup_mem_limit_bytes?: number;
    cgroup_mem_usage_bytes?: number;
    cgroup_cpu_quota_cores?: number;
  };
  memory?: {
    model?: string;
    heap_used_bytes?: number;
    heap_committed_bytes?: number;
    heap_max_bytes?: number;
    heap_utilization_pct?: number;
    non_heap_used_bytes?: number;
    rss_bytes?: number;
    request_allocated_bytes?: number;
    request_peak_bytes?: number;
    request_limit_bytes?: number;
    gc?: {
      collectors?: string[];
      total_count?: number;
      total_pause_ms?: number;
      gen0_count?: number;
      gen1_count?: number;
      gen2_count?: number;
      server_gc?: boolean;
    };
  };
  capabilities?: {
    capabilities_hash?: string;
    connection_mode?: string;
    memory_resident?: boolean;
    collectible_plugin_loader?: boolean;
    non_blocking_only?: boolean;
    staging_mode?: string;
    local_cache_store?: string;
    shared_memory?: string;
    websocket_upgrade?: boolean;
    http2_supported?: boolean;
    http2_trailers?: boolean;
    downstream_chunked_streaming?: boolean;
    upstream_request_unbuffered?: boolean;
    outbound_http?: boolean;
    outbound_tcp?: boolean;
    dns_resolve?: boolean;
    exec_subprocess?: boolean;
    fs_read?: boolean;
    fs_write_temp?: boolean;
    crypto_native?: string[];
    cached_plugins?: string[];
  };
  filesystem?: {
    path_separator?: string;
    line_separator?: string;
    working_dir?: string;
    app_root?: string;
    temp_dir?: string;
    temp_writable?: boolean;
    open_basedir?: string;
    known_log_dirs?: string[];
    file_roots?: string[];
    mounts?: Array<{
      path: string;
      total_bytes?: number;
      free_bytes?: number;
      writable?: boolean;
    }>;
  };
  network?: {
    local_ips?: string[];
    interfaces?: Array<{
      name: string;
      ips?: string[];
      is_loopback?: boolean;
      is_up?: boolean;
    }>;
    http_server_software?: string;
    http_protocol?: string;
    http_listen_port?: number;
    proxy_detected?: boolean;
    proxy_header_names?: string[];
    affinity_cookie_names?: string[];
    outbound_proxy_configured?: boolean;
  };
  extensions?: {
    loaded_count?: number;
    db_drivers?: string[];
    web_frameworks?: string[];
    disabled_functions?: string[];
    modules?: string[];
  };
  env?: Record<string, string>;
  properties?: Record<string, string>;
  security_context?: {
    sandbox_restrictions?: string[];
    suggested_env_hints?: Record<string, string>;
  };
}

export function formatBytes(bytes?: number | null): string {
  if (bytes === undefined || bytes === null || Number.isNaN(bytes) || bytes < 0) {
    return '-';
  }
  if (bytes === 0) return '0\u00A0B';
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];
  const exp = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
  const val = bytes / Math.pow(1024, exp);
  return `${val >= 100 || exp === 0 ? val.toFixed(0) : val >= 10 ? val.toFixed(1) : val.toFixed(2)}\u00A0${units[exp]}`;
}

export function formatUptimeSeconds(sec?: number | null): string {
  if (sec === undefined || sec === null || Number.isNaN(sec) || sec < 0) {
    return '-';
  }
  const total = Math.floor(sec);
  const days = Math.floor(total / 86400);
  const hours = Math.floor((total % 86400) / 3600);
  const mins = Math.floor((total % 3600) / 60);
  const secs = total % 60;
  if (days > 0) return `${days}d ${hours}h ${mins}m`;
  if (hours > 0) return `${hours}h ${mins}m ${secs}s`;
  if (mins > 0) return `${mins}m ${secs}s`;
  return `${secs}s`;
}

export function getUsageThresholdLevel(pct: number): 'ok' | 'warn' | 'danger' {
  if (pct >= 90) return 'danger';
  if (pct >= 75) return 'warn';
  return 'ok';
}

export function formatDurationMs(ms?: number | null): string {
  if (ms === undefined || ms === null || Number.isNaN(ms) || ms < 0) return '-';
  if (ms >= 1000) return `${(ms / 1000).toFixed(2)}\u00A0s`;
  return `${Math.round(ms).toLocaleString()}\u00A0ms`;
}

export type DiagnosticsFormatterTranslate = (
  key:
    | 'diag.rel_just_now'
    | 'diag.rel_mins_ago'
    | 'diag.rel_hours_ago'
    | 'diag.rel_days_ago'
    | 'diag.rel_months_ago'
    | 'diag.rel_years_ago'
    | 'diag.mem_model_jvm_gen'
    | 'diag.mem_model_req_scoped'
    | 'diag.mem_model_clr'
    | 'diag.mem_model_v8'
    | 'diag.mem_model_unavailable',
  vars?: Record<string, string | number>
) => string;

const MEMORY_MODEL_KEY_MAP: Record<
  string,
  | 'diag.mem_model_jvm_gen'
  | 'diag.mem_model_req_scoped'
  | 'diag.mem_model_clr'
  | 'diag.mem_model_v8'
  | 'diag.mem_model_unavailable'
> = {
  'jvm-generational': 'diag.mem_model_jvm_gen',
  jvm_generational: 'diag.mem_model_jvm_gen',
  request_scoped: 'diag.mem_model_req_scoped',
  'request-scoped': 'diag.mem_model_req_scoped',
  'clr-managed': 'diag.mem_model_clr',
  clr_managed: 'diag.mem_model_clr',
  'v8-heap': 'diag.mem_model_v8',
  v8_heap: 'diag.mem_model_v8',
  unavailable: 'diag.mem_model_unavailable',
};

export function formatMemoryModel(
  model?: string | null,
  t?: DiagnosticsFormatterTranslate
): string {
  if (!model) return '';
  const i18nKey = MEMORY_MODEL_KEY_MAP[model.toLowerCase()];
  if (i18nKey && t) return t(i18nKey);
  return model.replace(/[_-]+/g, ' ');
}

export function formatTimestamp(ts?: string | null): string {
  if (!ts) return '-';
  const d = new Date(ts);
  if (Number.isNaN(d.getTime())) return ts;
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

export function formatTimestampWithZone(ts?: string | null): string {
  if (!ts) return '-';
  const d = new Date(ts);
  if (Number.isNaN(d.getTime())) return ts;
  const tzOffsetMin = -d.getTimezoneOffset();
  const sign = tzOffsetMin >= 0 ? '+' : '-';
  const absMin = Math.abs(tzOffsetMin);
  const hh = String(Math.floor(absMin / 60)).padStart(2, '0');
  const mm = String(absMin % 60).padStart(2, '0');
  return `${formatTimestamp(ts)} (UTC${sign}${hh}:${mm})`;
}

export function formatRelativeTime(
  ts: string | null | undefined,
  t: DiagnosticsFormatterTranslate,
  nowMs: number = Date.now()
): string {
  if (!ts) return '';
  const d = new Date(ts);
  if (Number.isNaN(d.getTime())) return '';
  const diffSec = Math.round((nowMs - d.getTime()) / 1000);
  if (diffSec < 45) return t('diag.rel_just_now');
  const mins = Math.floor(diffSec / 60);
  if (mins < 60) return t('diag.rel_mins_ago', { count: mins });
  const hours = Math.floor(mins / 60);
  if (hours < 24) return t('diag.rel_hours_ago', { count: hours });
  const days = Math.floor(hours / 24);
  if (days < 30) return t('diag.rel_days_ago', { count: days });
  const months = Math.floor(days / 30);
  if (months < 12) return t('diag.rel_months_ago', { count: months });
  return t('diag.rel_years_ago', { count: Math.floor(months / 12) });
}

export function flattenRuntimeProperties(data: SysInfoSnapshotData): Record<string, string> {
  const out: Record<string, string> = {};
  const put = (key: string, val: unknown) => {
    if (val === undefined || val === null || val === '') return;
    if (Array.isArray(val)) {
      if (val.length > 0) out[key] = val.join(', ');
      return;
    }
    if (typeof val === 'boolean') {
      out[key] = val ? 'true' : 'false';
      return;
    }
    if (typeof val === 'string' || typeof val === 'number' || typeof val === 'bigint') {
      out[key] = String(val);
      return;
    }
    try {
      out[key] = JSON.stringify(val);
    } catch {
      out[key] = Object.prototype.toString.call(val);
    }
  };

  const rt = data.runtime;
  if (rt) {
    put('runtime.language', rt.language);
    put('runtime.language_version', rt.language_version);
    put('runtime.implementation', rt.implementation);
    put('runtime.vendor', rt.vendor);
    put('runtime.framework', rt.framework);
    put('runtime.container', rt.container);
    put('runtime.sapi_or_host', rt.sapi_or_host);
    put('runtime.bitness', rt.bitness ? `${rt.bitness}-bit` : undefined);
    put('runtime.reactive', rt.reactive);
    put('runtime.charset', rt.charset);
    put('runtime.timezone', rt.timezone);
    put('runtime.config_paths', rt.config_paths);

    const det = rt.details;
    if (det?.jvm) {
      const j = det.jvm;
      put('jvm.vm_version', j.vm_version);
      put('jvm.class_version', j.class_version);
      put('jvm.loaded_class_count', j.loaded_class_count);
      put('jvm.thread_peak', j.thread_peak);
      put('jvm.thread_daemon', j.thread_daemon);
      put('jvm.deadlocked_thread_count', j.deadlocked_thread_count);
      put('jvm.servlet_api', j.servlet_api);
      put('jvm.dubbo_detected', j.dubbo_detected);
      put('jvm.webflux_detected', j.webflux_detected);
      put('jvm.grpc_detected', j.grpc_detected);
      put('jvm.grpc_version', j.grpc_version);
      put('jvm.scg_detected', j.scg_detected);
      put('jvm.scg_version', j.scg_version);
      put('jvm.xxljob_detected', j.xxljob_detected);
      put('jvm.xxljob_version', j.xxljob_version);
      put('jvm.quartz_detected', j.quartz_detected);
      put('jvm.quartz_version', j.quartz_version);
    }
    if (det?.php) {
      const p = det.php;
      put('php.sapi', p.sapi);
      put('php.zend_version', p.zend_version);
      put('php.ini_loaded_file', p.ini_loaded_file);
      put('php.ini_scanned_count', p.ini_scanned_count);
      put('php.error_log_path', p.error_log_path);
      put(
        'php.post_max_size',
        p.post_max_size_bytes !== undefined ? formatBytes(p.post_max_size_bytes) : undefined
      );
      put(
        'php.upload_max_filesize',
        p.upload_max_filesize_bytes !== undefined
          ? formatBytes(p.upload_max_filesize_bytes)
          : undefined
      );
      put('php.allow_url_fopen', p.allow_url_fopen);
      if (p.opcache) {
        put('php.opcache.enabled', p.opcache.enabled);
        put('php.opcache.jit_enabled', p.opcache.jit_enabled);
        put(
          'php.opcache.hit_rate_pct',
          p.opcache.hit_rate_pct !== undefined ? `${p.opcache.hit_rate_pct}%` : undefined
        );
        put('php.opcache.entry_count', p.opcache.entry_count);
        put(
          'php.opcache.mem_used',
          p.opcache.mem_used_bytes !== undefined ? formatBytes(p.opcache.mem_used_bytes) : undefined
        );
      }
      if (p.apcu) {
        put('php.apcu.enabled', p.apcu.enabled);
        put(
          'php.apcu.mem_total',
          p.apcu.mem_total_bytes !== undefined ? formatBytes(p.apcu.mem_total_bytes) : undefined
        );
      }
    }
    if (det?.dotnet) {
      const d = det.dotnet;
      put('dotnet.clr_version', d.clr_version);
      put('dotnet.framework_description', d.framework_description);
      put('dotnet.is_core', d.is_core);
      put('dotnet.app_domain_name', d.app_domain_name);
      put('dotnet.is_iis_hosted', d.is_iis_hosted);
      put('dotnet.is_aspnet_core', d.is_aspnet_core);
      if (d.threadpool_worker_avail !== undefined && d.threadpool_worker_max !== undefined) {
        put(
          'dotnet.threadpool.worker',
          `${d.threadpool_worker_avail} / ${d.threadpool_worker_max}`
        );
      }
      if (d.threadpool_io_avail !== undefined && d.threadpool_io_max !== undefined) {
        put('dotnet.threadpool.io', `${d.threadpool_io_avail} / ${d.threadpool_io_max}`);
      }
      put('dotnet.gc_latency_mode', d.gc_latency_mode);
      put('dotnet.assembly_load_context_collectible', d.assembly_load_context_collectible);
    }
    if (det?.node) {
      const n = det.node;
      put('node.v8_version', n.v8_version);
      put('node.uv_version', n.uv_version);
      put('node.openssl_version', n.openssl_version);
      put('node.modules_abi', n.modules_abi);
      put('node.worker_threads_available', n.worker_threads_available);
      put('node.vm_available', n.vm_available);
      put(
        'node.external',
        n.external_bytes !== undefined ? formatBytes(n.external_bytes) : undefined
      );
      put(
        'node.array_buffers',
        n.array_buffers_bytes !== undefined ? formatBytes(n.array_buffers_bytes) : undefined
      );
      put('node.active_handles_count', n.active_handles_count);
      put('node.active_requests_count', n.active_requests_count);
    }
  }

  const c = data.container;
  if (c) {
    put('container.is_container', c.is_container);
    put('container.runtime', c.runtime);
    put('container.container_id', c.container_id);
    put('container.k8s_detected', c.k8s_detected);
    put('container.k8s_namespace', c.k8s_namespace);
    put('container.k8s_pod_name', c.k8s_pod_name);
    put('container.cgroup_version', c.cgroup_version ? `v${c.cgroup_version}` : undefined);
    put(
      'container.cgroup_mem_usage',
      c.cgroup_mem_usage_bytes !== undefined ? formatBytes(c.cgroup_mem_usage_bytes) : undefined
    );
    put(
      'container.cgroup_mem_limit',
      c.cgroup_mem_limit_bytes !== undefined ? formatBytes(c.cgroup_mem_limit_bytes) : undefined
    );
    put('container.cgroup_cpu_quota_cores', c.cgroup_cpu_quota_cores);
  }

  const id = data.identity;
  if (id) {
    put('identity.instance_fingerprint', id.instance_fingerprint);
    put('identity.host_instance_id', id.host_instance_id);
    put('identity.worker_id', id.worker_id);
  }

  const sec = data.security_context;
  if (sec) {
    put('security.sandbox_restrictions', sec.sandbox_restrictions);
    if (sec.suggested_env_hints) {
      for (const [k, v] of Object.entries(sec.suggested_env_hints)) {
        put(`security.hint.${k}`, v);
      }
    }
  }

  const meta = data.meta;
  if (meta) {
    put('meta.sample_id', meta.sample_id);
    put('meta.probe_scope', meta.probe_scope);
    put(
      'meta.probe_duration_ms',
      meta.probe_duration_ms !== undefined ? `${meta.probe_duration_ms}\u00A0ms` : undefined
    );
    put(
      'meta.plugin',
      meta.plugin_id && meta.plugin_version ? `${meta.plugin_id}@${meta.plugin_version}` : undefined
    );
    put('meta.probe_warnings', meta.probe_warnings);
  }

  if (data.properties) {
    for (const [k, v] of Object.entries(data.properties).sort(([a], [b]) => a.localeCompare(b))) {
      if (!(k in out)) {
        out[k] = v;
      }
    }
  }

  return out;
}

export const DIFF_EXCLUDED_META_KEYS = [
  'meta.sample_id',
  'meta.probe_duration_ms',
  'meta.observed_at',
] as const;

const VOLATILE_DIFF_KEYS = new Set<string>([
  'host.load_avg',
  'host.free_memory',
  'host.uptime',
  'process.thread_count',
  'process.handle_count',
  'process.cpu_time',
  'process.uptime',
  'jvm.loaded_class_count',
  'jvm.thread_peak',
  'jvm.thread_daemon',
  'node.active_handles_count',
  'node.active_requests_count',
  'node.external',
  'node.array_buffers',
  'container.cgroup_mem_usage',
  'memory.heap_used',
  'memory.heap_committed',
  'memory.heap_utilization_pct',
  'memory.non_heap_used',
  'memory.rss',
  'memory.request_allocated',
  'memory.request_peak',
  'memory.gc.total_count',
  'memory.gc.total_pause',
  'memory.gc.gen0_count',
  'memory.gc.gen1_count',
  'memory.gc.gen2_count',
]);

export type SnapshotDiffCategory = 'config' | 'volatile';

export interface SnapshotDiffRow {
  key: string;
  before?: string;
  after?: string;
  kind: 'added' | 'removed' | 'changed';
  category: SnapshotDiffCategory;
}

export function isVolatileDiffKey(key: string): boolean {
  if (VOLATILE_DIFF_KEYS.has(key)) return true;
  if (key.startsWith('fs.mount.') && key.endsWith('.free')) return true;
  return false;
}

export function flattenSnapshotForDiff(data: SysInfoSnapshotData): Record<string, string> {
  const out: Record<string, string> = { ...flattenRuntimeProperties(data) };

  const host = data.host;
  if (host) {
    if (host.hostname) out['host.hostname'] = host.hostname;
    if (host.os_name) out['host.os_name'] = host.os_name;
    if (host.kernel_version) out['host.kernel_version'] = host.kernel_version;
    if (host.arch) out['host.arch'] = host.arch;
    if (host.cpu_cores !== undefined) out['host.cpu_cores'] = String(host.cpu_cores);
    if (host.load_avg && host.load_avg.length > 0) {
      out['host.load_avg'] = host.load_avg.map((n) => n.toFixed(2)).join(' / ');
    }
    if (host.total_memory_bytes !== undefined) {
      out['host.total_memory'] = formatBytes(host.total_memory_bytes);
    }
    if (host.free_memory_bytes !== undefined) {
      out['host.free_memory'] = formatBytes(host.free_memory_bytes);
    }
    if (host.uptime_sec !== undefined) {
      out['host.uptime'] = formatUptimeSeconds(host.uptime_sec);
    }
  }

  const proc = data.process;
  if (proc) {
    if (proc.pid !== undefined) out['process.pid'] = String(proc.pid);
    if (proc.ppid !== undefined) out['process.ppid'] = String(proc.ppid);
    if (proc.user) out['process.user'] = proc.user;
    if (proc.group) out['process.group'] = proc.group;
    if (proc.is_privileged !== undefined) {
      out['process.is_privileged'] = String(proc.is_privileged);
    }
    if (proc.thread_count !== undefined) out['process.thread_count'] = String(proc.thread_count);
    if (proc.handle_count !== undefined) out['process.handle_count'] = String(proc.handle_count);
    if (proc.cpu_time_ms !== undefined)
      out['process.cpu_time'] = formatDurationMs(proc.cpu_time_ms);
    if (proc.uptime_sec !== undefined) out['process.uptime'] = formatUptimeSeconds(proc.uptime_sec);
  }

  const jvmArgs = data.runtime?.details?.jvm?.input_args;
  if (jvmArgs && jvmArgs.length > 0) {
    out['jvm.input_args'] = jvmArgs.join(' ');
  }

  const mem = data.memory;
  if (mem) {
    if (mem.model) out['memory.model'] = mem.model;
    if (mem.heap_used_bytes !== undefined)
      out['memory.heap_used'] = formatBytes(mem.heap_used_bytes);
    if (mem.heap_committed_bytes !== undefined) {
      out['memory.heap_committed'] = formatBytes(mem.heap_committed_bytes);
    }
    if (mem.heap_max_bytes !== undefined) out['memory.heap_max'] = formatBytes(mem.heap_max_bytes);
    if (mem.heap_utilization_pct !== undefined) {
      out['memory.heap_utilization_pct'] = `${mem.heap_utilization_pct.toFixed(1)}%`;
    }
    if (mem.non_heap_used_bytes !== undefined) {
      out['memory.non_heap_used'] = formatBytes(mem.non_heap_used_bytes);
    }
    if (mem.rss_bytes !== undefined) out['memory.rss'] = formatBytes(mem.rss_bytes);
    if (mem.request_allocated_bytes !== undefined) {
      out['memory.request_allocated'] = formatBytes(mem.request_allocated_bytes);
    }
    if (mem.request_peak_bytes !== undefined) {
      out['memory.request_peak'] = formatBytes(mem.request_peak_bytes);
    }
    if (mem.request_limit_bytes !== undefined) {
      out['memory.request_limit'] = formatBytes(mem.request_limit_bytes);
    }
    if (mem.gc) {
      if (mem.gc.collectors && mem.gc.collectors.length > 0) {
        out['memory.gc.collectors'] = [...mem.gc.collectors].sort().join(', ');
      }
      if (mem.gc.total_count !== undefined) {
        out['memory.gc.total_count'] = String(mem.gc.total_count);
      }
      if (mem.gc.total_pause_ms !== undefined) {
        out['memory.gc.total_pause'] = formatDurationMs(mem.gc.total_pause_ms);
      }
      if (mem.gc.gen0_count !== undefined) out['memory.gc.gen0_count'] = String(mem.gc.gen0_count);
      if (mem.gc.gen1_count !== undefined) out['memory.gc.gen1_count'] = String(mem.gc.gen1_count);
      if (mem.gc.gen2_count !== undefined) out['memory.gc.gen2_count'] = String(mem.gc.gen2_count);
    }
  }

  const fs = data.filesystem;
  if (fs) {
    if (fs.working_dir) out['fs.working_dir'] = fs.working_dir;
    if (fs.app_root) out['fs.app_root'] = fs.app_root;
    if (fs.temp_dir) out['fs.temp_dir'] = fs.temp_dir;
    if (fs.temp_writable !== undefined) out['fs.temp_writable'] = String(fs.temp_writable);
    if (fs.open_basedir) out['fs.open_basedir'] = fs.open_basedir;
    if (fs.known_log_dirs && fs.known_log_dirs.length > 0) {
      out['fs.known_log_dirs'] = [...fs.known_log_dirs].sort().join(', ');
    }
    if (fs.mounts && fs.mounts.length > 0) {
      const sortedMounts = [...fs.mounts].sort((a, b) => a.path.localeCompare(b.path));
      for (const m of sortedMounts) {
        const prefix = `fs.mount.${m.path}`;
        const parts: string[] = [];
        if (m.total_bytes !== undefined) parts.push(`total ${formatBytes(m.total_bytes)}`);
        if (m.writable !== undefined) parts.push(m.writable ? 'rw' : 'ro');
        out[prefix] = parts.join(' · ') || 'mounted';
        if (m.free_bytes !== undefined) {
          out[`${prefix}.free`] = formatBytes(m.free_bytes);
        }
      }
    }
  }

  const net = data.network;
  if (net) {
    if (net.http_server_software) out['network.http_server'] = net.http_server_software;
    if (net.http_protocol) out['network.http_protocol'] = net.http_protocol;
    if (net.http_listen_port !== undefined) {
      out['network.http_listen_port'] = String(net.http_listen_port);
    }
    if (net.proxy_detected !== undefined) {
      out['network.proxy_detected'] = String(net.proxy_detected);
    }
    if (net.proxy_header_names && net.proxy_header_names.length > 0) {
      out['network.proxy_headers'] = [...net.proxy_header_names].sort().join(', ');
    }
    if (net.affinity_cookie_names && net.affinity_cookie_names.length > 0) {
      out['network.affinity_cookies'] = [...net.affinity_cookie_names].sort().join(', ');
    }
    if (net.outbound_proxy_configured !== undefined) {
      out['network.outbound_proxy'] = String(net.outbound_proxy_configured);
    }
    if (net.interfaces && net.interfaces.length > 0) {
      const sortedIfaces = [...net.interfaces].sort((a, b) => a.name.localeCompare(b.name));
      for (const ni of sortedIfaces) {
        const state = ni.is_up === false ? 'DOWN' : 'UP';
        const ips = [...(ni.ips ?? [])].sort().join(', ');
        out[`network.iface.${ni.name}`] = ips ? `${state} (${ips})` : state;
      }
    } else if (net.local_ips && net.local_ips.length > 0) {
      out['network.local_ips'] = [...net.local_ips].sort().join(', ');
    }
  }

  const caps = data.capabilities;
  if (caps) {
    if (caps.capabilities_hash) out['capabilities.hash'] = caps.capabilities_hash;
    if (caps.connection_mode) out['capabilities.connection_mode'] = caps.connection_mode;
    if (caps.staging_mode) out['capabilities.staging_mode'] = caps.staging_mode;
    if (caps.local_cache_store) out['capabilities.local_cache_store'] = caps.local_cache_store;
    const boolCaps: Array<[string, boolean | undefined]> = [
      ['memory_resident', caps.memory_resident],
      ['collectible_plugin_loader', caps.collectible_plugin_loader],
      ['non_blocking_only', caps.non_blocking_only],
      ['websocket_upgrade', caps.websocket_upgrade],
      ['http2_supported', caps.http2_supported],
      ['downstream_chunked_streaming', caps.downstream_chunked_streaming],
      ['outbound_http', caps.outbound_http],
      ['outbound_tcp', caps.outbound_tcp],
      ['dns_resolve', caps.dns_resolve],
      ['exec_subprocess', caps.exec_subprocess],
      ['fs_read', caps.fs_read],
      ['fs_write_temp', caps.fs_write_temp],
    ];
    for (const [k, v] of boolCaps) {
      if (v !== undefined) out[`capabilities.${k}`] = String(v);
    }
    if (caps.crypto_native && caps.crypto_native.length > 0) {
      out['capabilities.crypto_native'] = [...caps.crypto_native].sort().join(', ');
    }
    if (caps.cached_plugins && caps.cached_plugins.length > 0) {
      out['capabilities.cached_plugins'] = [...caps.cached_plugins].sort().join(', ');
    }
  }

  const ext = data.extensions;
  if (ext) {
    if (ext.loaded_count !== undefined) out['extensions.loaded_count'] = String(ext.loaded_count);
    if (ext.db_drivers && ext.db_drivers.length > 0) {
      out['extensions.db_drivers'] = [...ext.db_drivers].sort().join(', ');
    }
    if (ext.web_frameworks && ext.web_frameworks.length > 0) {
      out['extensions.web_frameworks'] = [...ext.web_frameworks].sort().join(', ');
    }
    if (ext.disabled_functions && ext.disabled_functions.length > 0) {
      out['extensions.disabled_functions'] = [...ext.disabled_functions].sort().join(', ');
    }
    if (ext.modules && ext.modules.length > 0) {
      out['extensions.modules'] = [...ext.modules].sort().join(', ');
    }
  }

  if (data.env) {
    for (const [k, v] of Object.entries(data.env)) {
      out[`env.${k}`] = v;
    }
  }

  return out;
}

const EXCLUDED_DIFF_KEY_SET = new Set<string>(DIFF_EXCLUDED_META_KEYS);

export function computeSnapshotDiff(
  baseRunId: string,
  currRunId: string,
  baseData: SysInfoSnapshotData | null,
  currData: SysInfoSnapshotData | null
): SnapshotDiffRow[] {
  if (!baseRunId || !currRunId || baseRunId === currRunId || !baseData || !currData) {
    return [];
  }
  const baseMap = flattenSnapshotForDiff(baseData);
  const currMap = flattenSnapshotForDiff(currData);
  const keys = Array.from(new Set([...Object.keys(baseMap), ...Object.keys(currMap)])).sort();
  const diffs: SnapshotDiffRow[] = [];
  for (const k of keys) {
    if (EXCLUDED_DIFF_KEY_SET.has(k)) continue;
    const b = baseMap[k];
    const a = currMap[k];
    if (b === a) continue;
    const category: SnapshotDiffCategory = isVolatileDiffKey(k) ? 'volatile' : 'config';
    if (b === undefined) diffs.push({ key: k, after: a, kind: 'added', category });
    else if (a === undefined) diffs.push({ key: k, before: b, kind: 'removed', category });
    else diffs.push({ key: k, before: b, after: a, kind: 'changed', category });
  }
  return diffs;
}

export function reconcileCompareBaseRunId(
  snapshots: ReadonlyArray<{ run_id: string }>,
  selectedRunId: string,
  currentBaseRunId: string
): string {
  if (snapshots.length < 2) return '';
  if (
    currentBaseRunId &&
    currentBaseRunId !== selectedRunId &&
    snapshots.some((s) => s.run_id === currentBaseRunId)
  ) {
    return currentBaseRunId;
  }
  const fallback = snapshots.find((s) => s.run_id !== selectedRunId);
  return fallback?.run_id ?? '';
}

export interface TriageSignal {
  id: string;
  severity: 'danger' | 'warn' | 'info';
  kind:
    | 'privileged'
    | 'deadlock'
    | 'disk_pressure'
    | 'memory_pressure'
    | 'proxy'
    | 'probe_warnings'
    | 'sandbox_restrictions';
  detail: string;
  count?: number;
}

export function extractTriageSignals(data: SysInfoSnapshotData): TriageSignal[] {
  const signals: TriageSignal[] = [];

  if (data.process?.is_privileged === true) {
    signals.push({
      id: 'privileged',
      severity: 'danger',
      kind: 'privileged',
      detail: data.process.user || 'root',
    });
  }

  const deadlocks = data.runtime?.details?.jvm?.deadlocked_thread_count ?? 0;
  if (deadlocks > 0) {
    signals.push({
      id: 'deadlock',
      severity: 'danger',
      kind: 'deadlock',
      detail: String(deadlocks),
      count: deadlocks,
    });
  }

  const mem = data.memory;
  if (mem) {
    let memPct = 0;
    if (mem.model === 'request_scoped') {
      const peak = mem.request_peak_bytes ?? mem.request_allocated_bytes ?? 0;
      const limit = mem.request_limit_bytes ?? 0;
      memPct = limit > 0 ? (peak / limit) * 100 : 0;
    } else {
      const used = mem.heap_used_bytes ?? 0;
      const max = mem.heap_max_bytes ?? mem.heap_committed_bytes ?? mem.rss_bytes ?? 0;
      memPct = mem.heap_utilization_pct ?? (max > 0 ? (used / max) * 100 : 0);
    }
    const level = getUsageThresholdLevel(memPct);
    if (level !== 'ok') {
      signals.push({
        id: 'memory_pressure',
        severity: level,
        kind: 'memory_pressure',
        detail: `${memPct.toFixed(1)}%`,
      });
    }
  }

  const mounts = data.filesystem?.mounts ?? [];
  const pressuredMounts = mounts
    .filter((m) => (m.total_bytes ?? 0) > 0)
    .map((m) => {
      const total = m.total_bytes ?? 0;
      const free = m.free_bytes ?? 0;
      const pct = Math.min(100, Math.round((Math.max(0, total - free) / total) * 100));
      return { path: m.path, pct, level: getUsageThresholdLevel(pct) };
    })
    .filter((m) => m.level !== 'ok')
    .sort((a, b) => b.pct - a.pct);

  if (pressuredMounts.length > 0) {
    const worst = pressuredMounts[0];
    signals.push({
      id: 'disk_pressure',
      severity: worst.level === 'danger' ? 'danger' : 'warn',
      kind: 'disk_pressure',
      detail: pressuredMounts.map((m) => `${m.path} (${m.pct}%)`).join(', '),
      count: pressuredMounts.length,
    });
  }

  const warnings = data.meta?.probe_warnings ?? [];
  if (warnings.length > 0) {
    signals.push({
      id: 'probe_warnings',
      severity: 'warn',
      kind: 'probe_warnings',
      detail: warnings.join(' · '),
      count: warnings.length,
    });
  }

  if (data.network?.proxy_detected) {
    const headers = data.network.proxy_header_names?.join(', ');
    signals.push({
      id: 'proxy',
      severity: 'warn',
      kind: 'proxy',
      detail: headers || 'HTTP proxy',
    });
  }

  const restrictions = data.security_context?.sandbox_restrictions ?? [];
  if (restrictions.length > 0) {
    signals.push({
      id: 'sandbox_restrictions',
      severity: 'info',
      kind: 'sandbox_restrictions',
      detail: restrictions.join(', '),
      count: restrictions.length,
    });
  }

  return signals;
}
