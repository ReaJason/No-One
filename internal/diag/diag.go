package diag

import (
	"strings"
	"time"
)

const (
	DiagPluginID      = "diag.sys_info"
	DiagPluginVersion = "1.0.0"
	DiagSchemaVersion = "1.0"
)

// ProbeScope controls diagnostic depth and latency budget.
type ProbeScope string

const (
	ProbeScopeHandshake ProbeScope = "handshake"
	ProbeScopeBasic     ProbeScope = "basic"
	ProbeScopeFull      ProbeScope = "full"
	ProbeScopeCustom    ProbeScope = "custom"
)

// MemoryModel isolates process-level heap metrics from request-scoped PHP-FPM allocations.
type MemoryModel string

const (
	MemoryModelProcessHeap   MemoryModel = "process_heap"
	MemoryModelRequestScoped MemoryModel = "request_scoped"
	MemoryModelUnavailable   MemoryModel = "unavailable"
)

// ProbeArgs configures an invocation of diag.sys_info.
type ProbeArgs struct {
	Scope                 ProbeScope
	Sections              []string
	IncludeEnv            *bool
	IncludeProperties     *bool
	IncludeNetwork        *bool
	IncludeExtensions     *bool
	IncludeMounts         *bool
	IncludeRuntimeDetails *bool
	IncludeGCThreads      *bool
}

// EncodeProbeArgsKV encodes ProbeArgs into flat NNEP binary KV pairs.
func EncodeProbeArgsKV(a ProbeArgs) map[string][]byte {
	kv := make(map[string][]byte)
	scope := a.Scope
	if scope == "" {
		scope = ProbeScopeBasic
	}
	kv["scope"] = []byte(scope)
	if len(a.Sections) > 0 {
		kv["sections"] = []byte(strings.Join(a.Sections, ","))
	}
	setBool := func(k string, v *bool) {
		if v == nil {
			return
		}
		if *v {
			kv[k] = []byte("1")
		} else {
			kv[k] = []byte("0")
		}
	}
	setBool("include_env", a.IncludeEnv)
	setBool("include_properties", a.IncludeProperties)
	setBool("include_network", a.IncludeNetwork)
	setBool("include_extensions", a.IncludeExtensions)
	setBool("include_mounts", a.IncludeMounts)
	setBool("include_runtime_details", a.IncludeRuntimeDetails)
	setBool("include_gc_threads", a.IncludeGCThreads)
	return kv
}

// RawLinuxFiles carries unparsed small Linux /proc and /sys/fs/cgroup snapshots collected by thin plugins.
// Go parses them centrally so target-side plugins never duplicate Linux text parsers.
type RawLinuxFiles struct {
	DockerEnv  bool   `json:"dockerenv,omitempty"`
	Cgroup1    string `json:"cgroup1,omitempty"`
	CgV2Max    string `json:"cg_v2_max,omitempty"`
	CgV2Cur    string `json:"cg_v2_cur,omitempty"`
	CgV1Max    string `json:"cg_v1_max,omitempty"`
	CgV1Cur    string `json:"cg_v1_cur,omitempty"`
	K8sNsFile  string `json:"k8s_ns_file,omitempty"`
	LoadAvg    string `json:"loadavg,omitempty"`
	MemInfo    string `json:"meminfo,omitempty"`
	Uptime     string `json:"uptime,omitempty"`
	CPUInfo    string `json:"cpuinfo,omitempty"`
	SelfStatus string `json:"self_status,omitempty"`
}

// RawPHPIni carries raw PHP ini size strings parsed centrally by Go.
type RawPHPIni struct {
	MemoryLimit       string `json:"memory_limit,omitempty"`
	PostMaxSize       string `json:"post_max_size,omitempty"`
	UploadMaxFilesize string `json:"upload_max_filesize,omitempty"`
}

// SysInfoSnapshot is the unified v1.0 cross-language diagnostic telemetry schema.
type SysInfoSnapshot struct {
	SchemaVersion   string            `json:"schema_version"`
	Meta            ProbeMeta         `json:"meta"`
	Identity        NodeIdentity      `json:"identity"`
	Runtime         RuntimeInfo       `json:"runtime"`
	Host            HostInfo          `json:"host"`
	Process         *ProcessInfo      `json:"process,omitempty"`
	Container       *ContainerInfo    `json:"container,omitempty"`
	Memory          *MemoryInfo       `json:"memory,omitempty"`
	Capabilities    Capabilities      `json:"capabilities"`
	Filesystem      *FilesystemInfo   `json:"filesystem,omitempty"`
	Network         *NetworkInfo      `json:"network,omitempty"`
	Extensions      *ExtensionsInfo   `json:"extensions,omitempty"`
	Env             map[string]string `json:"env,omitempty"`
	Properties      map[string]string `json:"properties,omitempty"`
	SecurityContext *SecurityContext  `json:"security_context,omitempty"`

	// Raw transport-only fields emitted by thin target plugins and consumed/cleared by NormalizeSnapshot.
	RawLinux  *RawLinuxFiles `json:"raw_linux,omitempty"`
	RawPHPIni *RawPHPIni     `json:"raw_php_ini,omitempty"`
	Warnings  []string       `json:"warnings,omitempty"`
}

type ProbeMeta struct {
	SampleID         string     `json:"sample_id"`
	ObservedAt       *time.Time `json:"observed_at"`
	ProbeScope       ProbeScope `json:"probe_scope"`
	SectionsIncluded []string   `json:"sections_included"`
	ProbeDurationMS  int64      `json:"probe_duration_ms"`
	PluginID         string     `json:"plugin_id"`
	PluginVersion    string     `json:"plugin_version"`
	ProbeWarnings    []string   `json:"probe_warnings,omitempty"`
}

type NodeIdentity struct {
	InstanceFingerprint string  `json:"instance_fingerprint"`
	HostInstanceID      *string `json:"host_instance_id,omitempty"`
	WorkerID            *string `json:"worker_id,omitempty"`
}

type RuntimeInfo struct {
	Language        string          `json:"language"`
	LanguageVersion string          `json:"language_version"`
	Major           int             `json:"major"`
	Minor           *int            `json:"minor,omitempty"`
	Patch           *int            `json:"patch,omitempty"`
	Implementation  *string         `json:"implementation,omitempty"`
	Vendor          *string         `json:"vendor,omitempty"`
	Framework       string          `json:"framework"`
	Container       *string         `json:"container,omitempty"`
	SAPIOrHost      string          `json:"sapi_or_host"`
	Bitness         *int            `json:"bitness,omitempty"`
	Reactive        bool            `json:"reactive"`
	Charset         *string         `json:"charset,omitempty"`
	Timezone        *string         `json:"timezone,omitempty"`
	ConfigPaths     []string        `json:"config_paths,omitempty"`
	Details         *RuntimeDetails `json:"details,omitempty"`
}

type RuntimeDetails struct {
	JVM    *JVMDetails    `json:"jvm,omitempty"`
	PHP    *PHPDetails    `json:"php,omitempty"`
	DotNet *DotNetDetails `json:"dotnet,omitempty"`
	Node   *NodeDetails   `json:"node,omitempty"`
	ASP    *ASPDetails    `json:"asp,omitempty"`
}

type JVMDetails struct {
	VMVersion                  *string  `json:"vm_version,omitempty"`
	ClassVersion               *string  `json:"class_version,omitempty"`
	LoadedClassCount           *int64   `json:"loaded_class_count,omitempty"`
	ThreadPeak                 *int     `json:"thread_peak,omitempty"`
	ThreadDaemon               *int     `json:"thread_daemon,omitempty"`
	DeadlockedThreadCount      *int     `json:"deadlocked_thread_count,omitempty"`
	ServletAPI                 *string  `json:"servlet_api,omitempty"`
	ContainerVariant           *string  `json:"container_variant,omitempty"`
	DubboDetected              bool     `json:"dubbo_detected"`
	WebFluxDetected            bool     `json:"webflux_detected"`
	GrpcDetected               bool     `json:"grpc_detected"`
	GrpcVersion                *string  `json:"grpc_version,omitempty"`
	SCGDetected                bool     `json:"scg_detected"`
	SCGVersion                 *string  `json:"scg_version,omitempty"`
	XXLJobDetected             bool     `json:"xxljob_detected"`
	XXLJobVersion              *string  `json:"xxljob_version,omitempty"`
	QuartzDetected             bool     `json:"quartz_detected"`
	QuartzVersion              *string  `json:"quartz_version,omitempty"`
	NettyDetected              bool     `json:"netty_detected,omitempty"`
	ModuleAccessRestricted     *bool    `json:"module_access_restricted,omitempty"`
	ClassloaderClassesReadable *bool    `json:"classloader_classes_readable,omitempty"`
	ThreadLocalsReadable       *bool    `json:"thread_locals_readable,omitempty"`
	DiagnosticCommand          *bool    `json:"diagnostic_command,omitempty"`
	HeapDump                   *bool    `json:"heap_dump,omitempty"`
	DeadlockDetection          *bool    `json:"deadlock_detection,omitempty"`
	LockDetails                *bool    `json:"lock_details,omitempty"`
	ThreadCPUTime              *bool    `json:"thread_cpu_time,omitempty"`
	InputArgs                  []string `json:"input_args,omitempty"`
}

type PHPDetails struct {
	SAPI                   string      `json:"sapi"`
	ZendVersion            *string     `json:"zend_version,omitempty"`
	IniLoadedFile          *string     `json:"ini_loaded_file,omitempty"`
	IniScannedCount        *int        `json:"ini_scanned_count,omitempty"`
	ErrorLogPath           *string     `json:"error_log_path,omitempty"`
	Opcache                *CacheStats `json:"opcache,omitempty"`
	APCu                   *CacheStats `json:"apcu,omitempty"`
	PostMaxSizeBytes       *int64      `json:"post_max_size_bytes,omitempty"`
	UploadMaxFilesizeBytes *int64      `json:"upload_max_filesize_bytes,omitempty"`
	AllowURLFopen          *bool       `json:"allow_url_fopen,omitempty"`
}

type CacheStats struct {
	Enabled       bool     `json:"enabled"`
	JITEnabled    *bool    `json:"jit_enabled,omitempty"`
	MemTotalBytes *int64   `json:"mem_total_bytes,omitempty"`
	MemUsedBytes  *int64   `json:"mem_used_bytes,omitempty"`
	MemFreeBytes  *int64   `json:"mem_free_bytes,omitempty"`
	HitRatePct    *float64 `json:"hit_rate_pct,omitempty"`
	EntryCount    *int64   `json:"entry_count,omitempty"`
}

type DotNetDetails struct {
	CLRVersion           string  `json:"clr_version"`
	FrameworkDesc        *string `json:"framework_description,omitempty"`
	IsCore               bool    `json:"is_core"`
	AppDomainName        *string `json:"app_domain_name,omitempty"`
	IsIISHosted          bool    `json:"is_iis_hosted"`
	IsAspNetCore         bool    `json:"is_aspnet_core"`
	WorkerAvail          *int    `json:"threadpool_worker_avail,omitempty"`
	WorkerMax            *int    `json:"threadpool_worker_max,omitempty"`
	IOAvail              *int    `json:"threadpool_io_avail,omitempty"`
	IOMax                *int    `json:"threadpool_io_max,omitempty"`
	GCLatencyMode        *string `json:"gc_latency_mode,omitempty"`
	CollectibleALC       bool    `json:"assembly_load_context_collectible"`
	DynamicCodeSupported *bool   `json:"dynamic_code_supported,omitempty"`
	DynamicCodeCompiled  *bool   `json:"dynamic_code_compiled,omitempty"`
	CodeDomAvailable     *bool   `json:"codedom_available,omitempty"`
	ShadowCopyEnabled    *bool   `json:"shadow_copy_enabled,omitempty"`
}

type NodeDetails struct {
	V8Version           *string  `json:"v8_version,omitempty"`
	UVVersion           *string  `json:"uv_version,omitempty"`
	OpenSSLVersion      *string  `json:"openssl_version,omitempty"`
	ModulesABI          *string  `json:"modules_abi,omitempty"`
	WorkerThreadsAvail  bool     `json:"worker_threads_available"`
	VMAvailable         bool     `json:"vm_available"`
	ExternalBytes       *int64   `json:"external_bytes,omitempty"`
	ArrayBuffersBytes   *int64   `json:"array_buffers_bytes,omitempty"`
	EventLoopDelayP99MS *float64 `json:"event_loop_delay_ms_p99,omitempty"`
	ActiveHandlesCount  *int     `json:"active_handles_count,omitempty"`
	ActiveRequestsCount *int     `json:"active_requests_count,omitempty"`
}

type ASPDetails struct {
	ScriptEngine          string   `json:"script_engine"`
	ScriptEngineBuild     *int     `json:"script_engine_build,omitempty"`
	IISVersion            *string  `json:"iis_version,omitempty"`
	ApplMDPath            *string  `json:"appl_md_path,omitempty"`
	IISInstanceID         *string  `json:"iis_instance_id,omitempty"`
	AuthType              *string  `json:"auth_type,omitempty"`
	ResponseBufferEnabled *bool    `json:"response_buffer_enabled,omitempty"`
	ApplicationStateAvail bool     `json:"application_state_available"`
	COMAvailable          []string `json:"com_available,omitempty"`
}

type HostInfo struct {
	Hostname         string    `json:"hostname"`
	OSFamily         string    `json:"os_family"`
	OSName           *string   `json:"os_name,omitempty"`
	OSVersion        *string   `json:"os_version,omitempty"`
	OSBuild          *int      `json:"os_build,omitempty"`
	KernelVersion    *string   `json:"kernel_version,omitempty"`
	Arch             string    `json:"arch"`
	OSArch           *string   `json:"os_arch,omitempty"`
	PEArch           *string   `json:"pe_arch,omitempty"`
	LibcFamily       *string   `json:"libc_family,omitempty"`
	CPUCores         *int      `json:"cpu_cores,omitempty"`
	LoadAvg          []float64 `json:"load_avg,omitempty"`
	TotalMemoryBytes *int64    `json:"total_memory_bytes,omitempty"`
	FreeMemoryBytes  *int64    `json:"free_memory_bytes,omitempty"`
	UptimeSec        *int64    `json:"uptime_sec,omitempty"`
}

type ProcessInfo struct {
	PID                 *int       `json:"pid,omitempty"`
	PPID                *int       `json:"ppid,omitempty"`
	User                *string    `json:"user,omitempty"`
	Group               *string    `json:"group,omitempty"`
	UID                 *int       `json:"uid,omitempty"`
	GID                 *int       `json:"gid,omitempty"`
	IsPrivileged        *bool      `json:"is_privileged,omitempty"`
	StartTime           *time.Time `json:"start_time,omitempty"`
	StartTimeUnixMS     *int64     `json:"start_time_unix_ms,omitempty"`
	UptimeSec           *int64     `json:"uptime_sec,omitempty"`
	ThreadCount         *int       `json:"thread_count,omitempty"`
	HandleCount         *int       `json:"handle_count,omitempty"`
	MaxExecutionTimeSec *int       `json:"max_execution_time_sec,omitempty"`
	CPUTimeMS           *int64     `json:"cpu_time_ms,omitempty"`
}

type ContainerInfo struct {
	IsContainer         bool     `json:"is_container"`
	Runtime             string   `json:"runtime"`
	ContainerID         *string  `json:"container_id,omitempty"`
	K8sDetected         bool     `json:"k8s_detected"`
	K8sNamespace        *string  `json:"k8s_namespace,omitempty"`
	K8sPodName          *string  `json:"k8s_pod_name,omitempty"`
	CgroupVersion       *int     `json:"cgroup_version,omitempty"`
	CgroupMemLimitBytes *int64   `json:"cgroup_mem_limit_bytes,omitempty"`
	CgroupMemUsageBytes *int64   `json:"cgroup_mem_usage_bytes,omitempty"`
	CgroupCPUQuotaCores *float64 `json:"cgroup_cpu_quota_cores,omitempty"`
}

type MemoryInfo struct {
	Model                 MemoryModel `json:"model"`
	HeapUsedBytes         *int64      `json:"heap_used_bytes,omitempty"`
	HeapCommittedBytes    *int64      `json:"heap_committed_bytes,omitempty"`
	HeapMaxBytes          *int64      `json:"heap_max_bytes,omitempty"`
	HeapUtilizationPct    *float64    `json:"heap_utilization_pct,omitempty"`
	NonHeapUsedBytes      *int64      `json:"non_heap_used_bytes,omitempty"`
	RSSBytes              *int64      `json:"rss_bytes,omitempty"`
	RequestAllocatedBytes *int64      `json:"request_allocated_bytes,omitempty"`
	RequestPeakBytes      *int64      `json:"request_peak_bytes,omitempty"`
	RequestLimitBytes     *int64      `json:"request_limit_bytes,omitempty"`
	GC                    *GCInfo     `json:"gc,omitempty"`
}

type GCInfo struct {
	Collectors   []string `json:"collectors,omitempty"`
	TotalCount   *int64   `json:"total_count,omitempty"`
	TotalPauseMS *int64   `json:"total_pause_ms,omitempty"`
	Gen0Count    *int64   `json:"gen0_count,omitempty"`
	Gen1Count    *int64   `json:"gen1_count,omitempty"`
	Gen2Count    *int64   `json:"gen2_count,omitempty"`
	ServerGC     *bool    `json:"server_gc,omitempty"`
}

type Capabilities struct {
	CapabilitiesHash           string   `json:"capabilities_hash"`
	ConnectionMode             string   `json:"connection_mode"`
	MemoryResident             bool     `json:"memory_resident"`
	CollectiblePluginLoader    bool     `json:"collectible_plugin_loader"`
	NonBlockingOnly            bool     `json:"non_blocking_only"`
	StagingMode                string   `json:"staging_mode"`
	LocalCacheStore            string   `json:"local_cache_store"`
	SharedMemory               *string  `json:"shared_memory,omitempty"`
	WebSocketUpgrade           bool     `json:"websocket_upgrade"`
	HTTP2Supported             bool     `json:"http2_supported"`
	HTTP2Trailers              bool     `json:"http2_trailers"`
	DownstreamChunkedStreaming bool     `json:"downstream_chunked_streaming"`
	UpstreamRequestUnbuffered  *bool    `json:"upstream_request_unbuffered,omitempty"`
	OutboundHTTP               bool     `json:"outbound_http"`
	OutboundTCP                bool     `json:"outbound_tcp"`
	DNSResolve                 bool     `json:"dns_resolve"`
	ExecSubprocess             bool     `json:"exec_subprocess"`
	FSRead                     bool     `json:"fs_read"`
	FSWriteTemp                bool     `json:"fs_write_temp"`
	CryptoNative               []string `json:"crypto_native,omitempty"`
	CachedPlugins              []string `json:"cached_plugins,omitempty"`
}

type FilesystemInfo struct {
	PathSeparator string      `json:"path_separator"`
	LineSeparator string      `json:"line_separator"`
	WorkingDir    *string     `json:"working_dir,omitempty"`
	AppRoot       *string     `json:"app_root,omitempty"`
	TempDir       *string     `json:"temp_dir,omitempty"`
	TempWritable  *bool       `json:"temp_writable,omitempty"`
	OpenBasedir   *string     `json:"open_basedir,omitempty"`
	KnownLogDirs  []string    `json:"known_log_dirs,omitempty"`
	FileRoots     []string    `json:"file_roots,omitempty"`
	Mounts        []MountInfo `json:"mounts,omitempty"`
}

type MountInfo struct {
	Path       string `json:"path"`
	TotalBytes *int64 `json:"total_bytes,omitempty"`
	FreeBytes  *int64 `json:"free_bytes,omitempty"`
	Writable   *bool  `json:"writable,omitempty"`
	NoExec     *bool  `json:"noexec,omitempty"`
}

type NetworkInfo struct {
	LocalIPs                []string        `json:"local_ips,omitempty"`
	Interfaces              []InterfaceInfo `json:"interfaces,omitempty"`
	HTTPServerSoftware      *string         `json:"http_server_software,omitempty"`
	HTTPProtocol            *string         `json:"http_protocol,omitempty"`
	HTTPListenPort          *int            `json:"http_listen_port,omitempty"`
	ProxyDetected           bool            `json:"proxy_detected"`
	ProxyHeaderNames        []string        `json:"proxy_header_names,omitempty"`
	AffinityCookieNames     []string        `json:"affinity_cookie_names,omitempty"`
	OutboundProxyConfigured bool            `json:"outbound_proxy_configured"`
	OutboundProxy           *string         `json:"outbound_proxy,omitempty"`
}

type InterfaceInfo struct {
	Name       string   `json:"name"`
	IPs        []string `json:"ips,omitempty"`
	IsLoopback bool     `json:"is_loopback"`
	IsUp       bool     `json:"is_up"`
}

type ExtensionsInfo struct {
	LoadedCount       int      `json:"loaded_count"`
	DBDrivers         []string `json:"db_drivers,omitempty"`
	WebFrameworks     []string `json:"web_frameworks,omitempty"`
	DisabledFunctions []string `json:"disabled_functions,omitempty"`
	Modules           []string `json:"modules,omitempty"`
}

type SecurityContext struct {
	SandboxRestrictions  []string          `json:"sandbox_restrictions,omitempty"`
	TokenPrivileges      []string          `json:"token_privileges,omitempty"`
	TokenPrivilegesKnown bool              `json:"token_privileges_known,omitempty"`
	IntegrityLevel       *string           `json:"integrity_level,omitempty"`
	FullyTrusted         *bool             `json:"fully_trusted,omitempty"`
	SuggestedEnvHints    map[string]string `json:"suggested_env_hints,omitempty"`
}

// ParseDiagOptions passes control-plane metadata (scope, connector duration, observed time) into normalization.
type ParseDiagOptions struct {
	Scope      ProbeScope
	DurationMS int64
	Now        time.Time
}

// DiagResult wraps the parsed and normalized result of diag.sys_info.
type DiagResult struct {
	SchemaVersion    string
	CapabilitiesHash string
	Snapshot         *SysInfoSnapshot
}

// EndpointContext is the normalized read-only projection injected into AI/MCP orchestration and tool pruning.
type EndpointContext struct {
	InstanceFingerprint  string            `json:"instance_fingerprint"`
	Language             string            `json:"language"`
	LanguageVersion      string            `json:"language_version"`
	RuntimeMajor         int               `json:"runtime_major"`
	Framework            string            `json:"framework"`
	SAPIOrHost           string            `json:"sapi_or_host"`
	Reactive             bool              `json:"reactive"`
	OSFamily             string            `json:"os_family"`
	OSBuild              int               `json:"os_build,omitempty"`
	Arch                 string            `json:"arch"`
	OSArch               string            `json:"os_arch,omitempty"`
	PEArch               string            `json:"pe_arch,omitempty"`
	PathSeparator        string            `json:"path_separator"`
	WorkingDir           string            `json:"working_dir,omitempty"`
	AppRoot              string            `json:"app_root,omitempty"`
	KnownLogDirs         []string          `json:"known_log_dirs,omitempty"`
	StagingMode          string            `json:"staging_mode"`
	MemoryResident       bool              `json:"memory_resident"`
	CollectibleLoader    bool              `json:"collectible_loader"`
	WebSocketUpgrade     bool              `json:"websocket_upgrade"`
	OutboundRelayReady   bool              `json:"outbound_relay_ready"`
	DBDrivers            []string          `json:"db_drivers,omitempty"`
	DisabledFunctions    []string          `json:"disabled_functions,omitempty"`
	TokenPrivileges      []string          `json:"token_privileges,omitempty"`
	TokenPrivilegesKnown bool              `json:"token_privileges_known,omitempty"`
	EnvHints             map[string]string `json:"env_hints,omitempty"`
	CapabilitiesHash     string            `json:"capabilities_hash"`
}
