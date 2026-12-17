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

export function formatTimestamp(ts?: string | null): string {
  if (!ts) return '-';
  const d = new Date(ts);
  if (Number.isNaN(d.getTime())) return ts;
  return d.toLocaleString('en-US', {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hour12: false,
  });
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
