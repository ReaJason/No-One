package diag

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"regexp"
	"sort"
	"strconv"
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
	CLRVersion     string  `json:"clr_version"`
	FrameworkDesc  *string `json:"framework_description,omitempty"`
	IsCore         bool    `json:"is_core"`
	AppDomainName  *string `json:"app_domain_name,omitempty"`
	IsIISHosted    bool    `json:"is_iis_hosted"`
	IsAspNetCore   bool    `json:"is_aspnet_core"`
	WorkerAvail    *int    `json:"threadpool_worker_avail,omitempty"`
	WorkerMax      *int    `json:"threadpool_worker_max,omitempty"`
	IOAvail        *int    `json:"threadpool_io_avail,omitempty"`
	IOMax          *int    `json:"threadpool_io_max,omitempty"`
	GCLatencyMode  *string `json:"gc_latency_mode,omitempty"`
	CollectibleALC bool    `json:"assembly_load_context_collectible"`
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

// LegacySnapshot bridges diag.sys_info to the existing poc/snapshot collector schema.
type LegacySnapshot struct {
	Sample                string     `json:"sample"`
	ObservedAt            *time.Time `json:"observed_at"`
	Runtime               string     `json:"runtime"`
	Major                 int        `json:"major"`
	HeapUsedBytes         *int64     `json:"heap_used_bytes,omitempty"`
	RequestAllocatedBytes *int64     `json:"request_allocated_bytes,omitempty"`
}

var (
	reANSIEscape = regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]`)
	reCapHashHex = regexp.MustCompile(`^[0-9a-f]{16}$`)
	reDigits     = regexp.MustCompile(`\d+`)
	reMemTotal   = regexp.MustCompile(`(?m)^MemTotal:\s+(\d+)\s+kB`)
	reMemAvail   = regexp.MustCompile(`(?m)^MemAvailable:\s+(\d+)\s+kB`)
)

var validLanguages = map[string]bool{
	"java": true, "dotnet": true, "php": true, "nodejs": true, "asp": true, "python": true,
}

var validOSFamilies = map[string]bool{
	"linux": true, "windows": true, "darwin": true, "bsd": true, "unknown": true,
}

var validStagingModes = map[string]bool{
	"memory": true, "shared_memory": true, "stageless": true,
}

// SanitizeControlChars strips ANSI escape sequences and NUL/C0 control bytes from telemetry strings.
func SanitizeControlChars(s string, preserveNewline bool) string {
	s = reANSIEscape.ReplaceAllString(s, "")
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == 0 {
			continue
		}
		if c < 0x20 && c != '\t' && (!preserveNewline || (c != '\n' && c != '\r')) {
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

func sanitizePtr(p *string) {
	if p != nil {
		*p = SanitizeControlChars(*p, false)
	}
}

func sanitizeSlice(ss []string) {
	for i := range ss {
		ss[i] = SanitizeControlChars(ss[i], false)
	}
}

func canonicalizeIP(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	addr, zone, hasZone := strings.Cut(s, "%")
	if ip := net.ParseIP(addr); ip != nil {
		canon := ip.String()
		if hasZone && zone != "" {
			return canon + "%" + zone
		}
		return canon
	}
	return s
}

func isLinuxPseudoMount(p string) bool {
	return p == "/proc" || strings.HasPrefix(p, "/proc/") ||
		p == "/sys" || strings.HasPrefix(p, "/sys/") ||
		p == "/dev" || strings.HasPrefix(p, "/dev/") ||
		p == "/run" || strings.HasPrefix(p, "/run/") ||
		strings.HasPrefix(p, "/etc/")
}

func normalizeMounts(mounts []MountInfo, osFamily string) []MountInfo {
	if len(mounts) == 0 {
		return mounts
	}
	isLinux := osFamily == "linux"
	type sizeKey struct {
		total int64
		free  int64
	}
	// First filter Linux pseudo/virtual mounts
	filtered := make([]MountInfo, 0, len(mounts))
	for _, m := range mounts {
		p := strings.TrimSpace(m.Path)
		if p == "" {
			continue
		}
		if isLinux && isLinuxPseudoMount(p) {
			continue
		}
		m.Path = p
		filtered = append(filtered, m)
	}
	if !isLinux || len(filtered) <= 1 {
		return filtered
	}
	// Deduplicate identical bind mounts sharing the exact same (total, free) capacity,
	// preferring "/" and otherwise the shortest mount path.
	bestIdx := make(map[sizeKey]int, len(filtered))
	out := make([]MountInfo, 0, len(filtered))
	for _, m := range filtered {
		if m.TotalBytes == nil || m.FreeBytes == nil || *m.TotalBytes <= 0 {
			out = append(out, m)
			continue
		}
		k := sizeKey{total: *m.TotalBytes, free: *m.FreeBytes}
		if prevIdx, exists := bestIdx[k]; exists {
			prev := out[prevIdx]
			if m.Path == "/" || (prev.Path != "/" && len(m.Path) < len(prev.Path)) {
				out[prevIdx] = m
			}
			continue
		}
		bestIdx[k] = len(out)
		out = append(out, m)
	}
	return out
}

func canonicalFileRoot(raw string) (string, bool) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", false
	}
	if len(p) >= 2 && p[1] == ':' && ((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z')) {
		return strings.ToUpper(p[:1]) + `:\`, true
	}
	if p == "/" {
		return "/", true
	}
	return "", false
}

func normalizeFileRoots(fs *FilesystemInfo, osFamily string) {
	if fs == nil {
		return
	}
	isWindows := osFamily == "windows" || fs.PathSeparator == `\`
	seen := make(map[string]struct{})
	out := make([]string, 0, len(fs.FileRoots)+len(fs.Mounts))
	add := func(raw string) {
		root, ok := canonicalFileRoot(raw)
		if !ok {
			return
		}
		if isWindows && root == "/" {
			return
		}
		if !isWindows && root != "/" {
			return
		}
		if _, dup := seen[root]; dup {
			return
		}
		seen[root] = struct{}{}
		out = append(out, root)
	}
	for _, r := range fs.FileRoots {
		add(r)
	}
	if len(out) == 0 {
		for _, m := range fs.Mounts {
			add(m.Path)
		}
		if isWindows {
			if fs.WorkingDir != nil {
				add(*fs.WorkingDir)
			}
			if fs.AppRoot != nil {
				add(*fs.AppRoot)
			}
			if fs.TempDir != nil {
				add(*fs.TempDir)
			}
		} else if len(out) == 0 && (len(fs.Mounts) > 0 || fs.PathSeparator == "/" || (fs.WorkingDir != nil && strings.HasPrefix(*fs.WorkingDir, "/"))) {
			out = append(out, "/")
		}
	}
	sort.Strings(out)
	if len(out) > 0 {
		fs.FileRoots = out
	} else {
		fs.FileRoots = nil
	}
}

func dedupSort(ss []string) []string {
	if len(ss) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(ss))
	out := make([]string, 0, len(ss))
	for _, s := range ss {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

func parseVersionNumbers(lang, raw string) (int, int, int) {
	matches := reDigits.FindAllString(raw, 4)
	nums := make([]int, 0, len(matches))
	for _, m := range matches {
		if n, err := strconv.Atoi(m); err == nil {
			nums = append(nums, n)
		}
	}
	if len(nums) == 0 {
		return 1, 0, 0
	}
	// Legacy Java "1.8.0_381" -> major=8, minor=0, patch=381
	if lang == "java" && len(nums) >= 2 && nums[0] == 1 {
		maj := nums[1]
		minor, pat := 0, 0
		if len(nums) >= 3 {
			minor = nums[2]
		}
		if len(nums) >= 4 {
			pat = nums[3]
		}
		if maj < 1 {
			maj = 1
		}
		return maj, minor, pat
	}
	maj := nums[0]
	minor, pat := 0, 0
	if len(nums) >= 2 {
		minor = nums[1]
	}
	if len(nums) >= 3 {
		pat = nums[2]
	}
	if maj < 1 {
		maj = 1
	}
	return maj, minor, pat
}

func normalizeOSFamily(osFamily, osName string) string {
	l := strings.ToLower(strings.TrimSpace(osFamily))
	if validOSFamilies[l] && l != "unknown" {
		return l
	}
	n := strings.ToLower(osName)
	switch {
	case strings.Contains(n, "darwin") || strings.Contains(n, "macos") || strings.Contains(n, "mac os"):
		return "darwin"
	case strings.Contains(n, "linux"):
		return "linux"
	case strings.Contains(n, "win"):
		return "windows"
	case strings.Contains(n, "bsd"):
		return "bsd"
	default:
		return "unknown"
	}
}

func normalizeArch(raw string) string {
	l := strings.ToLower(strings.TrimSpace(raw))
	switch l {
	case "x86_64", "amd64", "x64":
		return "amd64"
	case "aarch64", "arm64":
		return "arm64"
	case "x86", "i386", "i686", "ia32":
		return "386"
	}
	if strings.HasPrefix(l, "arm") {
		return "arm"
	}
	if l == "" {
		return "unknown"
	}
	return l
}

func normalizePlatformArch(raw string) string {
	l := strings.ToLower(strings.TrimSpace(raw))
	switch l {
	case "amd64", "x86_64", "x64":
		return "x86_64"
	case "aarch64", "arm64":
		return "aarch64"
	case "386", "x86", "i386", "i486", "i586", "i686", "ia32":
		return "x86"
	default:
		return l
	}
}

func ParseWindowsBuild(raw string) int {
	parts := strings.FieldsFunc(strings.TrimSpace(raw), func(r rune) bool {
		return r < '0' || r > '9'
	})
	numbers := make([]int, 0, len(parts))
	for _, part := range parts {
		if value, err := strconv.Atoi(part); err == nil {
			numbers = append(numbers, value)
		}
	}
	if len(numbers) == 0 {
		return 0
	}
	if len(numbers) == 1 {
		return numbers[0]
	}
	if len(numbers) >= 3 {
		return numbers[2]
	}
	return 0
}

func (s *SysInfoSnapshot) WindowsBuild() int {
	if s == nil {
		return 0
	}
	if s.Host.OSBuild != nil && *s.Host.OSBuild > 0 {
		return *s.Host.OSBuild
	}
	if s.Host.KernelVersion != nil {
		if build := ParseWindowsBuild(*s.Host.KernelVersion); build > 0 {
			return build
		}
	}
	if s.Host.OSVersion != nil {
		return ParseWindowsBuild(*s.Host.OSVersion)
	}
	return 0
}

func (s *SysInfoSnapshot) EffectiveOSArch() string {
	if s == nil {
		return ""
	}
	if s.Host.OSArch != nil && strings.TrimSpace(*s.Host.OSArch) != "" {
		return normalizePlatformArch(*s.Host.OSArch)
	}
	return normalizePlatformArch(s.Host.Arch)
}

func (s *SysInfoSnapshot) EffectivePEArch() string {
	if s == nil {
		return ""
	}
	if s.Host.PEArch != nil && strings.TrimSpace(*s.Host.PEArch) != "" {
		return normalizePlatformArch(*s.Host.PEArch)
	}
	if s.Runtime.Bitness != nil {
		switch *s.Runtime.Bitness {
		case 32:
			return "x86"
		case 64:
			return "x86_64"
		}
	}
	if s.Host.OSFamily == "windows" {
		if osArch := s.EffectiveOSArch(); osArch == "x86" || osArch == "x86_64" {
			return osArch
		}
	}
	return ""
}

func normalizeTokenPrivilegeList(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	var expanded []string
	for _, item := range items {
		for tok := range strings.SplitSeq(item, ",") {
			cleaned := SanitizeControlChars(strings.TrimSpace(tok), false)
			if cleaned != "" {
				expanded = append(expanded, cleaned)
			}
		}
	}
	return dedupSort(expanded)
}

func parseSizeStringBytes(raw string) *int64 {
	s := strings.TrimSpace(raw)
	if s == "" || s == "-1" {
		return nil
	}
	last := strings.ToLower(s[len(s)-1:])
	mult := int64(1)
	numPart := s
	switch last {
	case "g":
		mult = 1073741824
		numPart = s[:len(s)-1]
	case "m":
		mult = 1048576
		numPart = s[:len(s)-1]
	case "k":
		mult = 1024
		numPart = s[:len(s)-1]
	}
	v, err := strconv.ParseInt(strings.TrimSpace(numPart), 10, 64)
	if err != nil || v < 0 {
		return nil
	}
	res := v * mult
	return &res
}

func applyRawLinux(snap *SysInfoSnapshot) {
	rl := snap.RawLinux
	if rl == nil {
		return
	}
	// Host metrics from /proc
	if rl.LoadAvg != "" && len(snap.Host.LoadAvg) == 0 {
		parts := strings.Fields(rl.LoadAvg)
		if len(parts) >= 3 {
			l1, e1 := strconv.ParseFloat(parts[0], 64)
			l2, e2 := strconv.ParseFloat(parts[1], 64)
			l3, e3 := strconv.ParseFloat(parts[2], 64)
			if e1 == nil && e2 == nil && e3 == nil {
				snap.Host.LoadAvg = []float64{math.Round(l1*100) / 100, math.Round(l2*100) / 100, math.Round(l3*100) / 100}
			}
		}
	}
	if rl.MemInfo != "" {
		if snap.Host.TotalMemoryBytes == nil {
			if m := reMemTotal.FindStringSubmatch(rl.MemInfo); len(m) == 2 {
				if kb, err := strconv.ParseInt(m[1], 10, 64); err == nil {
					b := kb * 1024
					snap.Host.TotalMemoryBytes = &b
				}
			}
		}
		if snap.Host.FreeMemoryBytes == nil {
			if m := reMemAvail.FindStringSubmatch(rl.MemInfo); len(m) == 2 {
				if kb, err := strconv.ParseInt(m[1], 10, 64); err == nil {
					b := kb * 1024
					snap.Host.FreeMemoryBytes = &b
				}
			}
		}
	}
	if rl.Uptime != "" && snap.Host.UptimeSec == nil {
		parts := strings.Fields(rl.Uptime)
		if len(parts) >= 1 {
			if f, err := strconv.ParseFloat(parts[0], 64); err == nil && f >= 0 {
				sec := int64(f)
				snap.Host.UptimeSec = &sec
			}
		}
	}
	if rl.CPUInfo != "" && snap.Host.CPUCores == nil {
		c := strings.Count(rl.CPUInfo, "processor\t:")
		if c == 0 {
			c = strings.Count(rl.CPUInfo, "processor :")
		}
		if c > 0 {
			snap.Host.CPUCores = &c
		}
	}

	// Process metrics from /proc/self/status
	if rl.SelfStatus != "" && snap.Process != nil {
		for line := range strings.SplitSeq(rl.SelfStatus, "\n") {
			switch {
			case strings.HasPrefix(line, "PPid:") && snap.Process.PPID == nil:
				if f := strings.Fields(strings.TrimPrefix(line, "PPid:")); len(f) > 0 {
					if v, err := strconv.Atoi(f[0]); err == nil {
						snap.Process.PPID = &v
					}
				}
			case strings.HasPrefix(line, "Uid:") && snap.Process.UID == nil:
				if f := strings.Fields(strings.TrimPrefix(line, "Uid:")); len(f) > 0 {
					if v, err := strconv.Atoi(f[0]); err == nil {
						snap.Process.UID = &v
						priv := v == 0
						snap.Process.IsPrivileged = &priv
					}
				}
			case strings.HasPrefix(line, "Gid:") && snap.Process.GID == nil:
				if f := strings.Fields(strings.TrimPrefix(line, "Gid:")); len(f) > 0 {
					if v, err := strconv.Atoi(f[0]); err == nil {
						snap.Process.GID = &v
					}
				}
			}
		}
	}

	// Container / cgroup detection
	if snap.Container != nil {
		c := snap.Container
		if rl.DockerEnv {
			c.IsContainer = true
			if c.Runtime == "" || c.Runtime == "none" {
				c.Runtime = "docker"
			}
		}
		if rl.Cgroup1 != "" {
			switch {
			case strings.Contains(rl.Cgroup1, "kubepods"):
				c.IsContainer = true
				c.Runtime = "kubernetes"
				c.K8sDetected = true
			case strings.Contains(rl.Cgroup1, "docker"):
				c.IsContainer = true
				if c.Runtime == "" || c.Runtime == "none" {
					c.Runtime = "docker"
				}
			case strings.Contains(rl.Cgroup1, "containerd"):
				c.IsContainer = true
				if c.Runtime == "" || c.Runtime == "none" {
					c.Runtime = "containerd"
				}
			}
		}
		if strings.TrimSpace(rl.CgV2Max) != "" {
			v := 2
			c.CgroupVersion = &v
			if lim, err := strconv.ParseInt(strings.TrimSpace(rl.CgV2Max), 10, 64); err == nil && lim > 0 {
				c.CgroupMemLimitBytes = &lim
			}
			if cur, err := strconv.ParseInt(strings.TrimSpace(rl.CgV2Cur), 10, 64); err == nil && cur >= 0 {
				c.CgroupMemUsageBytes = &cur
			}
		} else if strings.TrimSpace(rl.CgV1Max) != "" {
			v := 1
			c.CgroupVersion = &v
			if lim, err := strconv.ParseInt(strings.TrimSpace(rl.CgV1Max), 10, 64); err == nil && lim > 0 && lim < (1<<50) {
				c.CgroupMemLimitBytes = &lim
			}
			if cur, err := strconv.ParseInt(strings.TrimSpace(rl.CgV1Cur), 10, 64); err == nil && cur >= 0 {
				c.CgroupMemUsageBytes = &cur
			}
		}
		if ns := strings.TrimSpace(rl.K8sNsFile); ns != "" && c.K8sNamespace == nil {
			c.K8sNamespace = &ns
		}
	}
}

func envLookup(env map[string]string, keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(env[k]); v != "" {
			return v
		}
	}
	return ""
}

func deriveDriversAndFrameworks(snap *SysInfoSnapshot) {
	if snap.Extensions == nil {
		return
	}
	ext := snap.Extensions
	drivers := append([]string(nil), ext.DBDrivers...)
	frameworks := append([]string(nil), ext.WebFrameworks...)

	switch snap.Runtime.Language {
	case "dotnet":
		for _, m := range ext.Modules {
			l := strings.ToLower(m)
			switch {
			case strings.Contains(l, "sqlclient"):
				drivers = append(drivers, "sqlserver")
			case strings.Contains(l, "mysql"):
				drivers = append(drivers, "mysql")
			case strings.Contains(l, "npgsql"):
				drivers = append(drivers, "postgresql")
			case strings.Contains(l, "oracle"):
				drivers = append(drivers, "oracle")
			case strings.Contains(l, "redis"):
				drivers = append(drivers, "redis")
			case strings.Contains(l, "mongodb"):
				drivers = append(drivers, "mongodb")
			}
			if strings.HasPrefix(l, "microsoft.aspnetcore") {
				frameworks = append(frameworks, "aspnet-core")
			} else if l == "system.web" {
				frameworks = append(frameworks, "aspnet")
			}
		}
	case "php":
		phpDB := map[string]string{
			"pdo_mysql": "mysql", "mysqli": "mysql", "mysql": "mysql",
			"pdo_pgsql": "postgresql", "pgsql": "postgresql",
			"pdo_sqlite": "sqlite", "sqlite3": "sqlite",
			"sqlsrv": "sqlserver", "pdo_sqlsrv": "sqlserver",
			"oci8": "oracle", "redis": "redis", "memcached": "memcached", "mongodb": "mongodb",
		}
		for _, m := range ext.Modules {
			if d, ok := phpDB[strings.ToLower(m)]; ok {
				drivers = append(drivers, d)
			}
		}
		if snap.Runtime.Framework != "" && snap.Runtime.Framework != "standalone" {
			frameworks = append(frameworks, snap.Runtime.Framework)
		}
	case "nodejs":
		nodeDB := map[string]string{
			"mysql": "mysql", "mysql2": "mysql", "pg": "postgresql", "postgres": "postgresql",
			"ioredis": "redis", "redis": "redis", "mongodb": "mongodb", "mongoose": "mongodb",
			"mssql": "sqlserver", "tedious": "sqlserver", "sqlite3": "sqlite", "better-sqlite3": "sqlite",
		}
		nodeFW := map[string]bool{
			"express": true, "fastify": true, "koa": true, "next": true, "@nestjs/core": true,
		}
		for _, m := range ext.Modules {
			if d, ok := nodeDB[m]; ok {
				drivers = append(drivers, d)
			}
			if nodeFW[m] {
				frameworks = append(frameworks, m)
			}
		}
		if len(frameworks) > 0 && (snap.Runtime.Framework == "" || snap.Runtime.Framework == "standalone") {
			snap.Runtime.Framework = frameworks[0]
		}
	case "asp":
		for _, m := range ext.Modules {
			if m == "ADODB.Connection" {
				drivers = append(drivers, "adodb")
			}
		}
		frameworks = append(frameworks, "classic-asp")
	}

	ext.DBDrivers = dedupSort(drivers)
	ext.WebFrameworks = dedupSort(frameworks)
	ext.DisabledFunctions = dedupSort(ext.DisabledFunctions)
	ext.Modules = dedupSort(ext.Modules)
	if ext.LoadedCount == 0 && len(ext.Modules) > 0 {
		ext.LoadedCount = len(ext.Modules)
	}
}

// NormalizeSnapshot performs ALL control-plane calculations, parsing, derivation, and hashing
// so target-side plugins remain ultra-thin raw collectors.
func NormalizeSnapshot(snap *SysInfoSnapshot, opts ParseDiagOptions) {
	now := opts.Now.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}
	now = now.Truncate(time.Millisecond)

	// 1. Apply raw Linux /proc & cgroup & PHP ini strings
	applyRawLinux(snap)
	if snap.RawPHPIni != nil {
		if snap.Memory != nil && snap.RawPHPIni.MemoryLimit != "" {
			if lim := parseSizeStringBytes(snap.RawPHPIni.MemoryLimit); lim != nil {
				if snap.Memory.Model == MemoryModelProcessHeap {
					snap.Memory.HeapMaxBytes = lim
				} else {
					snap.Memory.RequestLimitBytes = lim
				}
			}
		}
		if snap.Runtime.Details != nil && snap.Runtime.Details.PHP != nil {
			if snap.RawPHPIni.PostMaxSize != "" {
				snap.Runtime.Details.PHP.PostMaxSizeBytes = parseSizeStringBytes(snap.RawPHPIni.PostMaxSize)
			}
			if snap.RawPHPIni.UploadMaxFilesize != "" {
				snap.Runtime.Details.PHP.UploadMaxFilesizeBytes = parseSizeStringBytes(snap.RawPHPIni.UploadMaxFilesize)
			}
		}
	}
	snap.RawLinux = nil
	snap.RawPHPIni = nil
	SanitizeSnapshot(snap)

	// 2. Normalize Runtime version, OS family, arch, bitness
	if snap.Runtime.Major < 1 {
		maj, minor, pat := parseVersionNumbers(snap.Runtime.Language, snap.Runtime.LanguageVersion)
		snap.Runtime.Major = maj
		snap.Runtime.Minor = &minor
		snap.Runtime.Patch = &pat
	}
	osNameStr := ""
	if snap.Host.OSName != nil {
		osNameStr = *snap.Host.OSName
	}
	snap.Host.OSFamily = normalizeOSFamily(snap.Host.OSFamily, osNameStr)
	snap.Host.Arch = normalizeArch(snap.Host.Arch)
	if snap.Runtime.Bitness == nil {
		switch snap.Host.Arch {
		case "amd64", "arm64":
			b := 64
			snap.Runtime.Bitness = &b
		case "386", "arm":
			b := 32
			snap.Runtime.Bitness = &b
		}
	}
	if snap.Host.OSArch != nil {
		normOSArch := normalizePlatformArch(*snap.Host.OSArch)
		if normOSArch != "" {
			snap.Host.OSArch = &normOSArch
		} else {
			snap.Host.OSArch = nil
		}
	} else if snap.Host.OSFamily == "windows" {
		wow64 := envLookup(snap.Env, "PROCESSOR_ARCHITEW6432", "PROCESSOR_ARCHITECTURE")
		inferred := normalizePlatformArch(wow64)
		if inferred == "" {
			inferred = normalizePlatformArch(snap.Host.Arch)
		}
		if inferred != "" && inferred != "unknown" {
			snap.Host.OSArch = &inferred
		}
	}
	if snap.Host.PEArch != nil {
		normPE := normalizePlatformArch(*snap.Host.PEArch)
		if normPE != "" {
			snap.Host.PEArch = &normPE
		} else {
			snap.Host.PEArch = nil
		}
	} else if snap.Host.OSFamily == "windows" {
		if pe := snap.EffectivePEArch(); pe != "" {
			snap.Host.PEArch = &pe
		}
	}
	if snap.Host.OSFamily == "windows" && (snap.Host.OSBuild == nil || *snap.Host.OSBuild <= 0) {
		if build := snap.WindowsBuild(); build > 0 {
			snap.Host.OSBuild = &build
		}
	}
	if snap.Host.Hostname == "" {
		if h := envLookup(snap.Env, "HOSTNAME", "COMPUTERNAME"); h != "" {
			snap.Host.Hostname = h
		} else {
			snap.Host.Hostname = "unknown"
		}
	}
	if snap.Runtime.Framework == "" {
		snap.Runtime.Framework = "standalone"
	}

	// 3. Process start_time conversion from unix ms
	if snap.Process != nil && snap.Process.StartTime == nil && snap.Process.StartTimeUnixMS != nil && *snap.Process.StartTimeUnixMS > 0 {
		st := time.UnixMilli(*snap.Process.StartTimeUnixMS).UTC()
		snap.Process.StartTime = &st
		snap.Process.StartTimeUnixMS = nil
	}

	// 4. Memory utilization calculation
	if snap.Memory != nil && snap.Memory.Model == MemoryModelProcessHeap {
		if snap.Memory.HeapUtilizationPct == nil && snap.Memory.HeapUsedBytes != nil && snap.Memory.HeapMaxBytes != nil && *snap.Memory.HeapMaxBytes > 0 {
			pct := math.Round((float64(*snap.Memory.HeapUsedBytes)*10000.0)/float64(*snap.Memory.HeapMaxBytes)) / 100.0
			snap.Memory.HeapUtilizationPct = &pct
		}
	}

	// 5. Env-derived container, identity, network proxy, and security hints
	if snap.Container != nil {
		if snap.Container.Runtime == "" {
			snap.Container.Runtime = "none"
		}
		if envLookup(snap.Env, "KUBERNETES_SERVICE_HOST") != "" {
			snap.Container.IsContainer = true
			snap.Container.K8sDetected = true
			snap.Container.Runtime = "kubernetes"
		}
		if ns := envLookup(snap.Env, "POD_NAMESPACE"); ns != "" && snap.Container.K8sNamespace == nil {
			snap.Container.K8sNamespace = &ns
		}
		if pod := envLookup(snap.Env, "POD_NAME"); pod != "" && snap.Container.K8sPodName == nil {
			snap.Container.K8sPodName = &pod
		}
		if cid := envLookup(snap.Env, "CONTAINER_ID"); cid != "" {
			snap.Container.IsContainer = true
			if snap.Container.Runtime == "none" {
				snap.Container.Runtime = "container"
			}
			if snap.Container.ContainerID == nil {
				snap.Container.ContainerID = &cid
			}
		}
	}
	if snap.Filesystem != nil {
		if len(snap.Filesystem.Mounts) > 0 {
			snap.Filesystem.Mounts = normalizeMounts(snap.Filesystem.Mounts, snap.Host.OSFamily)
		}
		normalizeFileRoots(snap.Filesystem, snap.Host.OSFamily)
	}
	if snap.Network != nil {
		snap.Network.OutboundProxyConfigured = snap.Network.OutboundProxyConfigured || snap.Network.OutboundProxy != nil || envLookup(snap.Env, "HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy") != ""
		snap.Network.OutboundProxy = nil
		for i, ip := range snap.Network.LocalIPs {
			snap.Network.LocalIPs[i] = canonicalizeIP(ip)
		}
		snap.Network.LocalIPs = dedupSort(snap.Network.LocalIPs)
		for i := range snap.Network.Interfaces {
			for j, ip := range snap.Network.Interfaces[i].IPs {
				snap.Network.Interfaces[i].IPs[j] = canonicalizeIP(ip)
			}
			snap.Network.Interfaces[i].IPs = dedupSort(snap.Network.Interfaces[i].IPs)
		}
		if len(snap.Network.ProxyHeaderNames) > 0 {
			snap.Network.ProxyDetected = true
		}
	}
	if snap.SecurityContext != nil {
		snap.SecurityContext.TokenPrivileges = normalizeTokenPrivilegeList(snap.SecurityContext.TokenPrivileges)
		if len(snap.SecurityContext.TokenPrivileges) > 0 {
			snap.SecurityContext.TokenPrivilegesKnown = true
		}
		if snap.SecurityContext.SuggestedEnvHints == nil {
			snap.SecurityContext.SuggestedEnvHints = map[string]string{}
		}
		if _, ok := snap.SecurityContext.SuggestedEnvHints["runtime_env"]; !ok {
			if v := envLookup(snap.Env, "SPRING_PROFILES_ACTIVE", "ASPNETCORE_ENVIRONMENT", "DOTNET_ENVIRONMENT", "NODE_ENV", "APP_ENV"); v != "" {
				snap.SecurityContext.SuggestedEnvHints["runtime_env"] = v
			}
		}
		if _, ok := snap.SecurityContext.SuggestedEnvHints["k8s_namespace"]; !ok {
			if v := envLookup(snap.Env, "POD_NAMESPACE"); v != "" {
				snap.SecurityContext.SuggestedEnvHints["k8s_namespace"] = v
			}
		}
	}

	// 6. Extensions DB drivers & frameworks derivation
	deriveDriversAndFrameworks(snap)

	// 7. Capabilities normalization & deterministic CapabilitiesHash
	if snap.Capabilities.ConnectionMode == "" {
		snap.Capabilities.ConnectionMode = "inbound_mount"
	}
	if snap.Capabilities.StagingMode == "" {
		switch {
		case snap.Capabilities.MemoryResident:
			snap.Capabilities.StagingMode = "memory"
		case snap.Capabilities.SharedMemory != nil && *snap.Capabilities.SharedMemory != "":
			snap.Capabilities.StagingMode = "shared_memory"
		default:
			snap.Capabilities.StagingMode = "stageless"
		}
	}
	if snap.Capabilities.LocalCacheStore == "" {
		switch snap.Runtime.Language {
		case "java":
			snap.Capabilities.LocalCacheStore = "jvm_concurrent_map"
		case "dotnet":
			snap.Capabilities.LocalCacheStore = "dotnet_memory_cache"
		case "nodejs":
			snap.Capabilities.LocalCacheStore = "node_memory_map"
		case "php":
			if snap.Capabilities.SharedMemory != nil && *snap.Capabilities.SharedMemory == "apcu" {
				snap.Capabilities.LocalCacheStore = "apcu"
			} else {
				snap.Capabilities.LocalCacheStore = "none"
			}
		default:
			snap.Capabilities.LocalCacheStore = "none"
		}
	}
	snap.Capabilities.CryptoNative = dedupSort(snap.Capabilities.CryptoNative)
	snap.Capabilities.CapabilitiesHash = ComputeCapabilitiesHash(snap.Capabilities)

	// 8. Identity fingerprint & worker_id
	if snap.Identity.HostInstanceID == nil {
		if h := envLookup(snap.Env, "POD_NAME", "HOSTNAME", "COMPUTERNAME"); h != "" {
			snap.Identity.HostInstanceID = &h
		}
	}
	if snap.Identity.WorkerID == nil && snap.Process != nil && snap.Process.PID != nil && *snap.Process.PID > 0 {
		w := fmt.Sprintf("pid:%d", *snap.Process.PID)
		snap.Identity.WorkerID = &w
	}
	if snap.Identity.InstanceFingerprint == "" {
		wd := ""
		if snap.Filesystem != nil && snap.Filesystem.WorkingDir != nil {
			wd = *snap.Filesystem.WorkingDir
		}
		pidStr := ""
		if snap.Process != nil && snap.Process.PID != nil {
			pidStr = strconv.Itoa(*snap.Process.PID)
		}
		fpSeed := fmt.Sprintf("%s|%s|%s|%s|%s", snap.Host.Hostname, snap.Runtime.Language, snap.Runtime.LanguageVersion, wd, pidStr)
		sum := sha256.Sum256([]byte(fpSeed))
		snap.Identity.InstanceFingerprint = hex.EncodeToString(sum[:8])
	}

	// 9. Populate Meta centrally
	snap.SchemaVersion = DiagSchemaVersion
	if snap.Meta.PluginID == "" {
		snap.Meta.PluginID = DiagPluginID
	}
	if snap.Meta.PluginVersion == "" {
		snap.Meta.PluginVersion = DiagPluginVersion
	}
	if snap.Meta.ProbeScope == "" {
		if opts.Scope != "" {
			snap.Meta.ProbeScope = opts.Scope
		} else {
			snap.Meta.ProbeScope = ProbeScopeBasic
		}
	}
	if snap.Meta.ObservedAt == nil {
		snap.Meta.ObservedAt = &now
	}
	if snap.Meta.ProbeDurationMS == 0 && opts.DurationMS > 0 {
		snap.Meta.ProbeDurationMS = opts.DurationMS
	}
	if snap.Meta.SampleID == "" {
		var rnd [6]byte
		_, _ = rand.Read(rnd[:])
		snap.Meta.SampleID = fmt.Sprintf("%s-%s", snap.Runtime.Language, hex.EncodeToString(rnd[:]))
	}
	if len(snap.Warnings) > 0 {
		snap.Meta.ProbeWarnings = dedupSort(append(snap.Meta.ProbeWarnings, snap.Warnings...))
		snap.Warnings = nil
	}
	SanitizeSnapshot(snap)
	sections := []string{"meta", "identity", "runtime", "host"}
	if snap.Process != nil {
		sections = append(sections, "process")
	}
	if snap.Container != nil {
		sections = append(sections, "container")
	}
	if snap.Memory != nil {
		sections = append(sections, "memory")
	}
	sections = append(sections, "capabilities")
	if snap.Filesystem != nil {
		sections = append(sections, "filesystem")
	}
	if snap.Network != nil {
		sections = append(sections, "network")
	}
	if snap.Extensions != nil {
		sections = append(sections, "extensions")
	}
	if len(snap.Env) > 0 {
		sections = append(sections, "env")
	}
	if len(snap.Properties) > 0 {
		sections = append(sections, "properties")
	}
	if snap.SecurityContext != nil {
		sections = append(sections, "security_context")
	}
	snap.Meta.SectionsIncluded = sections

}

// SanitizeSnapshot strips control characters from a snapshot.
func SanitizeSnapshot(snap *SysInfoSnapshot) {
	if snap == nil {
		return
	}
	snap.Meta.SampleID = SanitizeControlChars(snap.Meta.SampleID, false)
	sanitizeSlice(snap.Meta.ProbeWarnings)

	snap.Identity.InstanceFingerprint = SanitizeControlChars(snap.Identity.InstanceFingerprint, false)
	sanitizePtr(snap.Identity.HostInstanceID)
	sanitizePtr(snap.Identity.WorkerID)

	snap.Runtime.LanguageVersion = SanitizeControlChars(snap.Runtime.LanguageVersion, false)
	sanitizePtr(snap.Runtime.Implementation)
	sanitizePtr(snap.Runtime.Vendor)
	snap.Runtime.Framework = SanitizeControlChars(snap.Runtime.Framework, false)
	sanitizePtr(snap.Runtime.Container)
	snap.Runtime.SAPIOrHost = SanitizeControlChars(snap.Runtime.SAPIOrHost, false)
	sanitizePtr(snap.Runtime.Charset)
	sanitizePtr(snap.Runtime.Timezone)
	sanitizeSlice(snap.Runtime.ConfigPaths)

	if snap.Runtime.Details != nil && snap.Runtime.Details.JVM != nil {
		sanitizePtr(snap.Runtime.Details.JVM.ContainerVariant)
		sanitizeSlice(snap.Runtime.Details.JVM.InputArgs)
	}

	snap.Host.Hostname = SanitizeControlChars(snap.Host.Hostname, false)
	sanitizePtr(snap.Host.OSName)
	sanitizePtr(snap.Host.OSVersion)
	sanitizePtr(snap.Host.KernelVersion)
	sanitizePtr(snap.Host.OSArch)
	sanitizePtr(snap.Host.PEArch)

	if snap.Process != nil {
		sanitizePtr(snap.Process.User)
		sanitizePtr(snap.Process.Group)
	}
	if snap.Container != nil {
		sanitizePtr(snap.Container.ContainerID)
		sanitizePtr(snap.Container.K8sNamespace)
		sanitizePtr(snap.Container.K8sPodName)
	}
	if snap.Filesystem != nil {
		snap.Filesystem.PathSeparator = SanitizeControlChars(snap.Filesystem.PathSeparator, false)
		snap.Filesystem.LineSeparator = SanitizeControlChars(snap.Filesystem.LineSeparator, true)
		sanitizePtr(snap.Filesystem.WorkingDir)
		sanitizePtr(snap.Filesystem.AppRoot)
		sanitizePtr(snap.Filesystem.TempDir)
		sanitizePtr(snap.Filesystem.OpenBasedir)
		sanitizeSlice(snap.Filesystem.KnownLogDirs)
		sanitizeSlice(snap.Filesystem.FileRoots)
		for i := range snap.Filesystem.Mounts {
			snap.Filesystem.Mounts[i].Path = SanitizeControlChars(snap.Filesystem.Mounts[i].Path, false)
		}
	}
	if snap.Network != nil {
		sanitizeSlice(snap.Network.LocalIPs)
		sanitizePtr(snap.Network.HTTPServerSoftware)
		sanitizePtr(snap.Network.HTTPProtocol)
		sanitizeSlice(snap.Network.ProxyHeaderNames)
		sanitizeSlice(snap.Network.AffinityCookieNames)
		snap.Network.OutboundProxy = nil
		for i := range snap.Network.Interfaces {
			snap.Network.Interfaces[i].Name = SanitizeControlChars(snap.Network.Interfaces[i].Name, false)
			sanitizeSlice(snap.Network.Interfaces[i].IPs)
		}
	}
	if snap.Extensions != nil {
		sanitizeSlice(snap.Extensions.DBDrivers)
		sanitizeSlice(snap.Extensions.WebFrameworks)
		sanitizeSlice(snap.Extensions.DisabledFunctions)
		sanitizeSlice(snap.Extensions.Modules)
	}
	if len(snap.Env) > 0 {
		cleaned := make(map[string]string, len(snap.Env))
		for k, v := range snap.Env {
			ck := SanitizeControlChars(k, false)
			if ck == "" {
				continue
			}
			cleaned[ck] = SanitizeControlChars(v, false)
		}
		snap.Env = cleaned
	}
	if len(snap.Properties) > 0 {
		cleaned := make(map[string]string, len(snap.Properties))
		for k, v := range snap.Properties {
			ck := SanitizeControlChars(k, false)
			if ck == "" {
				continue
			}
			cleaned[ck] = SanitizeControlChars(v, ck == "line.separator")
		}
		snap.Properties = cleaned
	}
	if snap.SecurityContext != nil {
		sanitizeSlice(snap.SecurityContext.SandboxRestrictions)
		snap.SecurityContext.TokenPrivileges = normalizeTokenPrivilegeList(snap.SecurityContext.TokenPrivileges)
		sanitizePtr(snap.SecurityContext.IntegrityLevel)
		for k, v := range snap.SecurityContext.SuggestedEnvHints {
			switch k {
			case "runtime_env", "k8s_namespace":
				snap.SecurityContext.SuggestedEnvHints[k] = SanitizeControlChars(v, false)
			default:
				delete(snap.SecurityContext.SuggestedEnvHints, k)
			}
		}
	}
}

// ComputeCapabilitiesHash derives a deterministic 16-hex-char fingerprint for capability drift detection.
func ComputeCapabilitiesHash(c Capabilities) string {
	crypto := dedupSort(c.CryptoNative)
	canonical := fmt.Sprintf("mode=%s|res=%t|col=%t|nb=%t|stg=%s|cache=%s|ws=%t|h2=%t|h2t=%t|chunk=%t|http=%t|tcp=%t|dns=%t|exec=%t|fsr=%t|fsw=%t|crypto=%s",
		c.ConnectionMode, c.MemoryResident, c.CollectiblePluginLoader, c.NonBlockingOnly,
		c.StagingMode, c.LocalCacheStore, c.WebSocketUpgrade, c.HTTP2Supported, c.HTTP2Trailers,
		c.DownstreamChunkedStreaming, c.OutboundHTTP, c.OutboundTCP, c.DNSResolve,
		c.ExecSubprocess, c.FSRead, c.FSWriteTemp, strings.Join(crypto, ","))
	sum := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(sum[:8])
}

// ParseAndValidateSysInfo parses raw diag.sys_info plugin JSON, runs Go-side normalization & computation, and validates invariants.
func ParseAndValidateSysInfo(resultKV map[string][]byte, opts ...ParseDiagOptions) (*DiagResult, error) {
	raw := resultKV["data"]
	if len(raw) == 0 {
		return nil, errors.New("diag: empty data payload")
	}
	var snap SysInfoSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return nil, fmt.Errorf("diag: invalid JSON payload: %w", err)
	}
	applyTopLevelWindowsProbeFields(raw, &snap)
	var opt ParseDiagOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	NormalizeSnapshot(&snap, opt)
	if err := ValidateSysInfo(&snap); err != nil {
		return nil, err
	}
	return &DiagResult{
		SchemaVersion:    snap.SchemaVersion,
		CapabilitiesHash: snap.Capabilities.CapabilitiesHash,
		Snapshot:         &snap,
	}, nil
}

func applyTopLevelWindowsProbeFields(raw []byte, snap *SysInfoSnapshot) {
	if snap == nil || len(raw) == 0 {
		return
	}
	var aux struct {
		OSBuild              *int            `json:"os_build,omitempty"`
		OSArch               *string         `json:"os_arch,omitempty"`
		PEArch               *string         `json:"pe_arch,omitempty"`
		TokenPrivileges      json.RawMessage `json:"token_privileges,omitempty"`
		TokenPrivilegesKnown *bool           `json:"token_privileges_known,omitempty"`
		IntegrityLevel       *string         `json:"integrity_level,omitempty"`
	}
	if err := json.Unmarshal(raw, &aux); err != nil {
		return
	}
	if aux.OSBuild != nil && *aux.OSBuild > 0 && (snap.Host.OSBuild == nil || *snap.Host.OSBuild <= 0) {
		snap.Host.OSBuild = aux.OSBuild
	}
	if aux.OSArch != nil && strings.TrimSpace(*aux.OSArch) != "" && snap.Host.OSArch == nil {
		snap.Host.OSArch = aux.OSArch
	}
	if aux.PEArch != nil && strings.TrimSpace(*aux.PEArch) != "" && snap.Host.PEArch == nil {
		snap.Host.PEArch = aux.PEArch
	}
	if len(aux.TokenPrivileges) > 0 || aux.TokenPrivilegesKnown != nil || aux.IntegrityLevel != nil {
		if snap.SecurityContext == nil {
			snap.SecurityContext = &SecurityContext{}
		}
		if len(aux.TokenPrivileges) > 0 && len(snap.SecurityContext.TokenPrivileges) == 0 {
			var arr []string
			if err := json.Unmarshal(aux.TokenPrivileges, &arr); err == nil {
				snap.SecurityContext.TokenPrivileges = arr
			} else {
				var s string
				if err := json.Unmarshal(aux.TokenPrivileges, &s); err == nil && strings.TrimSpace(s) != "" {
					snap.SecurityContext.TokenPrivileges = []string{s}
				}
			}
		}
		if aux.TokenPrivilegesKnown != nil && *aux.TokenPrivilegesKnown {
			snap.SecurityContext.TokenPrivilegesKnown = true
		}
		if aux.IntegrityLevel != nil && strings.TrimSpace(*aux.IntegrityLevel) != "" && snap.SecurityContext.IntegrityLevel == nil {
			snap.SecurityContext.IntegrityLevel = aux.IntegrityLevel
		}
	}
}

// ValidateSysInfo enforces mandatory cross-language schema invariants.
func ValidateSysInfo(s *SysInfoSnapshot) error {
	if s.SchemaVersion != DiagSchemaVersion {
		return fmt.Errorf("diag: schema_version %q != %q", s.SchemaVersion, DiagSchemaVersion)
	}
	if s.Meta.SampleID == "" {
		return errors.New("diag: missing meta.sample_id")
	}
	if s.Meta.PluginID != DiagPluginID {
		return fmt.Errorf("diag: unexpected plugin_id %q", s.Meta.PluginID)
	}
	if s.Identity.InstanceFingerprint == "" {
		return errors.New("diag: missing identity.instance_fingerprint")
	}
	if !validLanguages[s.Runtime.Language] {
		return fmt.Errorf("diag: invalid runtime.language %q", s.Runtime.Language)
	}
	if s.Runtime.Major < 1 || s.Runtime.Major > 1000 {
		return fmt.Errorf("diag: invalid runtime.major %d", s.Runtime.Major)
	}
	if !validOSFamilies[s.Host.OSFamily] {
		return fmt.Errorf("diag: invalid host.os_family %q", s.Host.OSFamily)
	}
	if s.Host.Arch == "" {
		return errors.New("diag: missing host.arch")
	}
	if !reCapHashHex.MatchString(s.Capabilities.CapabilitiesHash) {
		return fmt.Errorf("diag: invalid capabilities.capabilities_hash %q", s.Capabilities.CapabilitiesHash)
	}
	if !validStagingModes[s.Capabilities.StagingMode] {
		return fmt.Errorf("diag: invalid capabilities.staging_mode %q", s.Capabilities.StagingMode)
	}
	if s.Memory != nil {
		switch s.Memory.Model {
		case MemoryModelProcessHeap:
			if s.Runtime.Language == "php" && strings.Contains(strings.ToLower(s.Runtime.SAPIOrHost), "fpm") {
				return errors.New("diag: php-fpm runtime must use request_scoped memory model, not process_heap")
			}
			if s.Memory.RequestAllocatedBytes != nil {
				return errors.New("diag: process_heap model must not set request_allocated_bytes")
			}
		case MemoryModelRequestScoped:
			if s.Memory.HeapUsedBytes != nil {
				return errors.New("diag: request_scoped model must not set heap_used_bytes")
			}
		case MemoryModelUnavailable:
		default:
			return fmt.Errorf("diag: invalid memory.model %q", s.Memory.Model)
		}
	}
	return nil
}

// BuildEndpointContext projects a SysInfoSnapshot into a compact EndpointContext for MCP tool pruning & AI orchestration.
func BuildEndpointContext(s *SysInfoSnapshot) EndpointContext {
	ctx := EndpointContext{
		InstanceFingerprint: s.Identity.InstanceFingerprint,
		Language:            s.Runtime.Language,
		LanguageVersion:     s.Runtime.LanguageVersion,
		RuntimeMajor:        s.Runtime.Major,
		Framework:           s.Runtime.Framework,
		SAPIOrHost:          s.Runtime.SAPIOrHost,
		Reactive:            s.Runtime.Reactive,
		OSFamily:            s.Host.OSFamily,
		OSBuild:             s.WindowsBuild(),
		Arch:                s.Host.Arch,
		OSArch:              s.EffectiveOSArch(),
		PEArch:              s.EffectivePEArch(),
		StagingMode:         s.Capabilities.StagingMode,
		MemoryResident:      s.Capabilities.MemoryResident,
		CollectibleLoader:   s.Capabilities.CollectiblePluginLoader,
		WebSocketUpgrade:    s.Capabilities.WebSocketUpgrade,
		OutboundRelayReady:  s.Capabilities.OutboundHTTP || s.Capabilities.OutboundTCP,
		CapabilitiesHash:    s.Capabilities.CapabilitiesHash,
	}
	if s.Filesystem != nil {
		ctx.PathSeparator = s.Filesystem.PathSeparator
		if s.Filesystem.WorkingDir != nil {
			ctx.WorkingDir = *s.Filesystem.WorkingDir
		}
		if s.Filesystem.AppRoot != nil {
			ctx.AppRoot = *s.Filesystem.AppRoot
		}
		ctx.KnownLogDirs = s.Filesystem.KnownLogDirs
	}
	if s.Extensions != nil {
		ctx.DBDrivers = s.Extensions.DBDrivers
		ctx.DisabledFunctions = s.Extensions.DisabledFunctions
	}
	if s.SecurityContext != nil {
		if len(s.SecurityContext.SuggestedEnvHints) > 0 {
			ctx.EnvHints = s.SecurityContext.SuggestedEnvHints
		}
		ctx.TokenPrivileges = s.SecurityContext.TokenPrivileges
		ctx.TokenPrivilegesKnown = s.SecurityContext.TokenPrivilegesKnown
	}
	return ctx
}

// BuildLLMCompactView serializes a high-signal view strictly bounded to maxBytes (default 2048).
func BuildLLMCompactView(s *SysInfoSnapshot, maxBytes int) ([]byte, error) {
	if maxBytes <= 0 {
		maxBytes = 2048
	}
	view := map[string]any{
		"untrusted_telemetry": true,
		"context":             BuildEndpointContext(s),
		"host": map[string]any{
			"hostname":  s.Host.Hostname,
			"cpu_cores": s.Host.CPUCores,
		},
	}
	if s.Memory != nil {
		view["memory"] = map[string]any{
			"model":                   s.Memory.Model,
			"heap_used_bytes":         s.Memory.HeapUsedBytes,
			"heap_max_bytes":          s.Memory.HeapMaxBytes,
			"heap_utilization_pct":    s.Memory.HeapUtilizationPct,
			"request_allocated_bytes": s.Memory.RequestAllocatedBytes,
		}
	}
	if s.Container != nil && s.Container.IsContainer {
		view["container"] = map[string]any{
			"runtime":                s.Container.Runtime,
			"k8s_namespace":          s.Container.K8sNamespace,
			"cgroup_mem_limit_bytes": s.Container.CgroupMemLimitBytes,
		}
	}
	if s.Network != nil {
		view["network"] = map[string]any{
			"proxy_detected":        s.Network.ProxyDetected,
			"affinity_cookie_names": s.Network.AffinityCookieNames,
		}
	}
	if len(s.Meta.ProbeWarnings) > 0 {
		w := s.Meta.ProbeWarnings
		if len(w) > 6 {
			w = w[:6]
		}
		view["warnings"] = w
	}

	b, err := json.Marshal(view)
	if err != nil {
		return nil, err
	}
	if len(b) <= maxBytes {
		return b, nil
	}
	delete(view, "warnings")
	delete(view, "network")
	b, err = json.Marshal(view)
	if err != nil {
		return nil, err
	}
	if len(b) <= maxBytes {
		return b, nil
	}
	minimal := map[string]any{
		"untrusted_telemetry": true,
		"language":            s.Runtime.Language,
		"major":               s.Runtime.Major,
		"os":                  s.Host.OSFamily + "/" + s.Host.Arch,
		"staging_mode":        s.Capabilities.StagingMode,
		"capabilities_hash":   s.Capabilities.CapabilitiesHash,
	}
	return json.Marshal(minimal)
}

// ToLegacySnapshot bridges SysInfoSnapshot to the existing poc/snapshot collector record.
func ToLegacySnapshot(s *SysInfoSnapshot) LegacySnapshot {
	out := LegacySnapshot{
		Sample:     s.Meta.SampleID,
		ObservedAt: s.Meta.ObservedAt,
		Runtime:    s.Runtime.Language,
		Major:      s.Runtime.Major,
	}
	if s.Memory != nil {
		switch s.Memory.Model {
		case MemoryModelProcessHeap:
			out.HeapUsedBytes = s.Memory.HeapUsedBytes
		case MemoryModelRequestScoped:
			out.RequestAllocatedBytes = s.Memory.RequestAllocatedBytes
		}
	}
	return out
}

// ShouldTripMemoryBreaker evaluates the fail-safe memory watermark circuit breaker (default 88%).
func ShouldTripMemoryBreaker(s *SysInfoSnapshot, thresholdPct float64) bool {
	if thresholdPct <= 0 {
		thresholdPct = 88.0
	}
	if s.Memory != nil && s.Memory.HeapUtilizationPct != nil && *s.Memory.HeapUtilizationPct >= thresholdPct {
		return true
	}
	if s.Container != nil && s.Container.CgroupMemLimitBytes != nil && s.Container.CgroupMemUsageBytes != nil && *s.Container.CgroupMemLimitBytes > 0 {
		pct := (float64(*s.Container.CgroupMemUsageBytes) * 100.0) / float64(*s.Container.CgroupMemLimitBytes)
		if pct >= thresholdPct {
			return true
		}
	}
	return false
}
