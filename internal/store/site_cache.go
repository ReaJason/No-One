package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	DefaultFSDirCacheLimit             = 200
	MaxFSDirCacheLimit                 = 500
	DefaultFSFileCacheLimit            = 200
	MaxFSFileCacheLimit                = 500
	DefaultFileTransferLimit           = 200
	DefaultPortScanHistoryLimit        = 100
	MaxPortScanHistoryLimit            = 300
	DefaultPortScanCIDRTaskLimit       = 50
	MaxPortScanCIDRTaskLimit           = 200
	DefaultProcNetHistoryLimit         = 50
	MaxProcNetHistoryLimit             = 200
	DefaultJavaContainerHistoryLimit   = 50
	MaxJavaContainerHistoryLimit       = 200
	DefaultDotNetContainerHistoryLimit = 50
	MaxDotNetContainerHistoryLimit     = 200
	DefaultJavaExecHistoryLimit        = 50
	MaxJavaExecHistoryLimit            = 200
	DefaultDotNetExecHistoryLimit      = 50
	MaxDotNetExecHistoryLimit          = 200
	DefaultJavaInspectorHistoryLimit   = 50
	MaxJavaInspectorHistoryLimit       = 200
	DefaultPluginHistoryLimit          = 100
	MaxPluginHistoryLimit              = 300
)

type CachedFSDirEntry struct {
	SiteID       string          `json:"site_id"`
	PathKey      string          `json:"path_key"`
	ResolvedPath string          `json:"resolved_path"`
	CachedAt     string          `json:"cached_at"`
	Listing      json.RawMessage `json:"listing"`
}

type CachedFSFileEntry struct {
	ID           string          `json:"id"`
	SiteID       string          `json:"site_id"`
	PathKey      string          `json:"path_key"`
	ResolvedPath string          `json:"resolved_path"`
	Mode         string          `json:"mode"`
	Offset       int64           `json:"offset"`
	StartLine    int             `json:"start_line"`
	ChunkLimit   int             `json:"chunk_limit"`
	FileSize     int64           `json:"file_size"`
	IsBinary     bool            `json:"is_binary"`
	CachedAt     string          `json:"cached_at"`
	Response     json.RawMessage `json:"response,omitempty"`
}

type FileTransferRecord struct {
	ID        string          `json:"id"`
	SiteID    string          `json:"site_id"`
	CreatedAt string          `json:"created_at"`
	UpdatedAt string          `json:"updated_at"`
	Task      json.RawMessage `json:"task"`
}

type PortScanHistoryEntry struct {
	ID                string          `json:"id"`
	SiteID            string          `json:"site_id"`
	CreatedAt         string          `json:"created_at"`
	TargetIP          string          `json:"target_ip"`
	TargetCIDR        string          `json:"target_cidr,omitempty"`
	TaskID            string          `json:"task_id,omitempty"`
	PortsExpr         string          `json:"ports_expr,omitempty"`
	IncludeCommon     bool            `json:"include_common"`
	TimeoutMS         int             `json:"timeout_ms,omitempty"`
	Concurrency       int             `json:"concurrency,omitempty"`
	OpenCount         int             `json:"open_count"`
	CheckedCount      int             `json:"checked_count"`
	DurationMS        int64           `json:"duration_ms"`
	Enhanced          bool            `json:"enhanced,omitempty"`
	BannerCount       int             `json:"banner_count,omitempty"`
	FingerprintCount  int             `json:"fingerprint_count,omitempty"`
	UDPProbeCount     int             `json:"udp_probe_count,omitempty"`
	UDPRespondedCount int             `json:"udp_responded_count,omitempty"`
	ErrorMessage      string          `json:"error_message,omitempty"`
	HasResponse       bool            `json:"has_response"`
	Response          json.RawMessage `json:"response,omitempty"`
}

type PortScanHistoryFilter struct {
	Limit           int
	Offset          int
	Query           string
	Status          string
	Mode            string
	TaskID          string
	From            string
	To              string
	IncludeResponse string
}

type ProcNetHistoryResponseMode string

const (
	ProcNetHistoryResponseAll        ProcNetHistoryResponseMode = "all"
	ProcNetHistoryResponseLatestPair ProcNetHistoryResponseMode = "latest_pair"
	ProcNetHistoryResponseLatest     ProcNetHistoryResponseMode = "latest"
	ProcNetHistoryResponseNone       ProcNetHistoryResponseMode = "none"
)

type ProcNetHistoryQuery struct {
	Limit        int
	EntryID      string
	ResponseMode ProcNetHistoryResponseMode
}

type ProcNetHistoryEntry struct {
	ID               string          `json:"id"`
	SiteID           string          `json:"site_id"`
	CreatedAt        string          `json:"created_at"`
	Mode             string          `json:"mode"`
	OSName           string          `json:"os_name,omitempty"`
	Backend          string          `json:"backend,omitempty"`
	ProcessCount     int             `json:"process_count"`
	PortCount        int             `json:"port_count"`
	ListeningCount   int             `json:"listening_count"`
	EstablishedCount int             `json:"established_count"`
	DurationMS       int64           `json:"duration_ms"`
	ErrorMessage     string          `json:"error_message,omitempty"`
	HasResponse      bool            `json:"has_response"`
	Response         json.RawMessage `json:"response,omitempty"`
}

type PluginSnapshotCacheEntry struct {
	SiteID   string          `json:"site_id"`
	CachedAt string          `json:"cached_at"`
	Snapshot json.RawMessage `json:"snapshot"`
}

type PluginActionHistoryEntry struct {
	ID                 string          `json:"id"`
	SiteID             string          `json:"site_id"`
	CreatedAt          string          `json:"created_at"`
	Action             string          `json:"action"` // load | exec | unload
	PluginID           string          `json:"plugin_id"`
	PluginVer          string          `json:"plugin_ver,omitempty"`
	DurationMS         int64           `json:"duration_ms"`
	ErrorMessage       string          `json:"error_message,omitempty"`
	HasResponse        bool            `json:"has_response"`
	ResultOK           string          `json:"result_ok,omitempty"`
	ResultStatus       string          `json:"result_status,omitempty"`
	ResultErrorCode    string          `json:"result_error_code,omitempty"`
	ResultErrorMessage string          `json:"result_error_message,omitempty"`
	Request            json.RawMessage `json:"request,omitempty"`
	Response           json.RawMessage `json:"response,omitempty"`
}

type PluginHistoryResponseMode string

const (
	PluginHistoryResponseAll    PluginHistoryResponseMode = "all"
	PluginHistoryResponseLatest PluginHistoryResponseMode = "latest"
	PluginHistoryResponseNone   PluginHistoryResponseMode = "none"
)

type PluginActionHistoryQuery struct {
	Limit        int
	EntryID      string
	ResponseMode PluginHistoryResponseMode
}

type JavaContainerHistoryResponseMode string

const (
	JavaContainerHistoryResponseAll    JavaContainerHistoryResponseMode = "all"
	JavaContainerHistoryResponseLatest JavaContainerHistoryResponseMode = "latest"
	JavaContainerHistoryResponseNone   JavaContainerHistoryResponseMode = "none"
)

type JavaContainerHistoryQuery struct {
	Limit        int
	EntryID      string
	ResponseMode JavaContainerHistoryResponseMode
}

type JavaContainerHistoryEntry struct {
	ID              string          `json:"id"`
	SiteID          string          `json:"site_id"`
	CreatedAt       string          `json:"created_at"`
	Action          string          `json:"action"` // list | remove
	TargetSummary   string          `json:"target_summary,omitempty"`
	ContainerType   string          `json:"container_type,omitempty"`
	ServerInfo      string          `json:"server_info,omitempty"`
	TotalCount      int             `json:"total_count"`
	ServletCount    int             `json:"servlet_count"`
	FilterCount     int             `json:"filter_count"`
	ListenerCount   int             `json:"listener_count"`
	ValveCount      int             `json:"valve_count"`
	SuspiciousCount int             `json:"suspicious_count"`
	DurationMS      int64           `json:"duration_ms"`
	ErrorMessage    string          `json:"error_message,omitempty"`
	HasResponse     bool            `json:"has_response"`
	Response        json.RawMessage `json:"response,omitempty"`
}

type DotNetContainerHistoryResponseMode string

const (
	DotNetContainerHistoryResponseAll    DotNetContainerHistoryResponseMode = "all"
	DotNetContainerHistoryResponseLatest DotNetContainerHistoryResponseMode = "latest"
	DotNetContainerHistoryResponseNone   DotNetContainerHistoryResponseMode = "none"
)

type DotNetContainerHistoryQuery struct {
	Limit        int
	EntryID      string
	ResponseMode DotNetContainerHistoryResponseMode
}

type DotNetContainerHistoryEntry struct {
	ID                       string          `json:"id"`
	SiteID                   string          `json:"site_id"`
	CreatedAt                string          `json:"created_at"`
	Action                   string          `json:"action"`
	TargetSummary            string          `json:"target_summary,omitempty"`
	ContainerType            string          `json:"container_type,omitempty"`
	ServerInfo               string          `json:"server_info,omitempty"`
	TotalCount               int             `json:"total_count"`
	HTTPModuleCount          int             `json:"http_module_count"`
	HTTPHandlerCount         int             `json:"http_handler_count"`
	HTTPHandlerFactoryCount  int             `json:"http_handler_factory_count"`
	MVCRouteCount            int             `json:"mvc_route_count"`
	MVCControllerCount       int             `json:"mvc_controller_count"`
	MVCActionCount           int             `json:"mvc_action_count"`
	MVCFilterCount           int             `json:"mvc_filter_count"`
	VirtualPathProviderCount int             `json:"virtual_path_provider_count"`
	MiddlewareCount          int             `json:"middleware_count"`
	EndpointCount            int             `json:"endpoint_count"`
	StartupFilterCount       int             `json:"startup_filter_count"`
	SuspiciousCount          int             `json:"suspicious_count"`
	DurationMS               int64           `json:"duration_ms"`
	ErrorMessage             string          `json:"error_message,omitempty"`
	HasResponse              bool            `json:"has_response"`
	Response                 json.RawMessage `json:"response,omitempty"`
}

type JavaExecHistoryEntry struct {
	ID            string          `json:"id"`
	SiteID        string          `json:"site_id"`
	CreatedAt     string          `json:"created_at"`
	Panel         string          `json:"panel"`
	Action        string          `json:"action"`
	Source        string          `json:"source,omitempty"`
	PluginID      string          `json:"plugin_id,omitempty"`
	LayerID       string          `json:"layer_id,omitempty"`
	PluginVer     string          `json:"plugin_ver,omitempty"`
	RunID         string          `json:"run_id,omitempty"`
	HostID        string          `json:"host_id,omitempty"`
	Status        string          `json:"status"`
	TargetSummary string          `json:"target_summary,omitempty"`
	CacheHit      bool            `json:"cache_hit"`
	DurationMS    int64           `json:"duration_ms"`
	Truncated     bool            `json:"truncated"`
	ErrorCode     string          `json:"error_code,omitempty"`
	ErrorMessage  string          `json:"error_message,omitempty"`
	Request       json.RawMessage `json:"request,omitempty"`
	Response      json.RawMessage `json:"response,omitempty"`
}

type JavaExecHistoryQuery struct {
	Limit           int
	Panel           string
	IncludeResponse string // all | latest | none
}

type DotNetExecHistoryEntry struct {
	ID            string          `json:"id"`
	SiteID        string          `json:"site_id"`
	CreatedAt     string          `json:"created_at"`
	Panel         string          `json:"panel"`
	Action        string          `json:"action"`
	Source        string          `json:"source,omitempty"`
	PluginID      string          `json:"plugin_id,omitempty"`
	LayerID       string          `json:"layer_id,omitempty"`
	PluginVer     string          `json:"plugin_ver,omitempty"`
	RunID         string          `json:"run_id,omitempty"`
	HostID        string          `json:"host_id,omitempty"`
	Status        string          `json:"status"`
	TargetSummary string          `json:"target_summary,omitempty"`
	CacheHit      bool            `json:"cache_hit"`
	DurationMS    int64           `json:"duration_ms"`
	Truncated     bool            `json:"truncated"`
	ErrorCode     string          `json:"error_code,omitempty"`
	ErrorMessage  string          `json:"error_message,omitempty"`
	Request       json.RawMessage `json:"request,omitempty"`
	Response      json.RawMessage `json:"response,omitempty"`
}

type DotNetExecHistoryQuery struct {
	Limit           int
	Panel           string
	Status          string
	EntryID         string
	IncludeResponse string // all | latest | none
}

type JavaInspectorHistoryEntry struct {
	ID              string          `json:"id"`
	SiteID          string          `json:"site_id"`
	CreatedAt       string          `json:"created_at"`
	Panel           string          `json:"panel"`
	Action          string          `json:"action"`
	PluginID        string          `json:"plugin_id,omitempty"`
	LayerID         string          `json:"layer_id,omitempty"`
	PluginVer       string          `json:"plugin_ver,omitempty"`
	RunID           string          `json:"run_id,omitempty"`
	Status          string          `json:"status"`
	TargetSummary   string          `json:"target_summary,omitempty"`
	CacheHit        bool            `json:"cache_hit"`
	DurationMS      int64           `json:"duration_ms"`
	Truncated       bool            `json:"truncated"`
	TruncatedReason string          `json:"truncated_reason,omitempty"`
	ErrorCode       string          `json:"error_code,omitempty"`
	ErrorMessage    string          `json:"error_message,omitempty"`
	Request         json.RawMessage `json:"request,omitempty"`
	Response        json.RawMessage `json:"response,omitempty"`
}

type JavaInspectorHistoryQuery struct {
	Limit           int
	Panel           string
	Action          string
	EntryID         string
	IncludeResponse string // all | latest | none
}

type SiteCacheSummary struct {
	SiteID               string `json:"site_id"`
	Snapshots            int    `json:"snapshots"`
	FSDirs               int    `json:"fs_dirs"`
	FSFiles              int    `json:"fs_files"`
	FSTransfers          int    `json:"fs_transfers"`
	CmdHistory           int    `json:"cmd_history"`
	PortScans            int    `json:"port_scans"`
	PortScanCIDRTasks    int    `json:"port_scan_cidr_tasks"`
	ProcNet              int    `json:"proc_net"`
	HTTPRepeater         int    `json:"http_repeater"`
	JavaContainer        int    `json:"java_container"`
	DotNetContainer      int    `json:"dotnet_container"`
	JavaExec             int    `json:"java_exec"`
	DotNetExec           int    `json:"dotnet_exec"`
	JavaInspector        int    `json:"java_inspector"`
	PluginsSnapshot      bool   `json:"plugins_snapshot"`
	PluginActions        int    `json:"plugin_actions"`
	DatabaseHistory      int    `json:"database_history"`
	DatabaseSavedQueries int    `json:"database_saved_queries"`
	DatabaseExports      int    `json:"database_exports"`
	TotalRecords         int    `json:"total_records"`
	LatestAt             string `json:"latest_at,omitempty"`
}

func NormalizeRemotePathKey(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	isWindows := len(trimmed) >= 2 &&
		((trimmed[0] >= 'a' && trimmed[0] <= 'z') || (trimmed[0] >= 'A' && trimmed[0] <= 'Z')) &&
		trimmed[1] == ':'
	if isWindows || strings.HasPrefix(trimmed, `\\`) {
		norm := strings.ReplaceAll(trimmed, `\`, `/`)
		for len(norm) > 3 && strings.HasSuffix(norm, "/") {
			norm = strings.TrimSuffix(norm, "/")
		}
		if len(norm) == 2 && norm[1] == ':' {
			norm += "/"
		}
		return strings.ToLower(norm)
	}
	norm := trimmed
	for len(norm) > 1 && strings.HasSuffix(norm, "/") {
		norm = strings.TrimSuffix(norm, "/")
	}
	return norm
}

func (s *Store) migrateSiteCacheTables() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS site_fs_dir_cache (
			site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			path_key TEXT NOT NULL,
			resolved_path TEXT NOT NULL,
			cached_at TEXT NOT NULL,
			listing_json TEXT NOT NULL,
			PRIMARY KEY (site_id, path_key)
		);`,
		`CREATE INDEX IF NOT EXISTS idx_site_fs_dir_cache_site_time
			ON site_fs_dir_cache(site_id, cached_at DESC, path_key ASC);`,
		`CREATE TABLE IF NOT EXISTS site_fs_file_cache (
			id TEXT PRIMARY KEY,
			site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			path_key TEXT NOT NULL,
			resolved_path TEXT NOT NULL,
			mode TEXT NOT NULL DEFAULT 'bytes',
			offset INTEGER NOT NULL DEFAULT 0,
			start_line INTEGER NOT NULL DEFAULT 1,
			chunk_limit INTEGER NOT NULL DEFAULT 0,
			file_size INTEGER NOT NULL DEFAULT 0,
			is_binary INTEGER NOT NULL DEFAULT 0,
			cached_at TEXT NOT NULL,
			response_json TEXT NOT NULL
		);`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_site_fs_file_cache_key
			ON site_fs_file_cache(site_id, path_key, mode, offset, start_line, chunk_limit);`,
		`CREATE INDEX IF NOT EXISTS idx_site_fs_file_cache_site_time
			ON site_fs_file_cache(site_id, cached_at DESC, id DESC);`,
		`CREATE INDEX IF NOT EXISTS idx_site_fs_file_cache_site_path
			ON site_fs_file_cache(site_id, path_key, cached_at DESC);`,
		`CREATE TABLE IF NOT EXISTS site_file_transfers (
			id TEXT PRIMARY KEY,
			site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			task_json TEXT NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_site_file_transfers_site_created
			ON site_file_transfers(site_id, created_at DESC, id DESC);`,
		`CREATE TABLE IF NOT EXISTS site_port_scan_history (
			id TEXT PRIMARY KEY,
			site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			created_at TEXT NOT NULL,
			target_ip TEXT NOT NULL,
			target_cidr TEXT NOT NULL DEFAULT '',
			task_id TEXT NOT NULL DEFAULT '',
			ports_expr TEXT NOT NULL DEFAULT '',
			include_common INTEGER NOT NULL DEFAULT 1,
			timeout_ms INTEGER NOT NULL DEFAULT 0,
			concurrency INTEGER NOT NULL DEFAULT 0,
			open_count INTEGER NOT NULL DEFAULT 0,
			checked_count INTEGER NOT NULL DEFAULT 0,
			duration_ms INTEGER NOT NULL DEFAULT 0,
			enhanced INTEGER NOT NULL DEFAULT 0,
			banner_count INTEGER NOT NULL DEFAULT 0,
			fingerprint_count INTEGER NOT NULL DEFAULT 0,
			udp_probe_count INTEGER NOT NULL DEFAULT 0,
			udp_responded_count INTEGER NOT NULL DEFAULT 0,
			error_message TEXT NOT NULL DEFAULT '',
			response_json TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE INDEX IF NOT EXISTS idx_site_port_scan_history_site_created
			ON site_port_scan_history(site_id, created_at DESC, id DESC);`,
		`CREATE TABLE IF NOT EXISTS site_port_scan_cidr_tasks (
			id TEXT PRIMARY KEY,
			site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			finished_at TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'queued',
			cidr TEXT NOT NULL,
			network TEXT NOT NULL DEFAULT '',
			host_count INTEGER NOT NULL DEFAULT 0,
			completed_hosts INTEGER NOT NULL DEFAULT 0,
			total_ports INTEGER NOT NULL DEFAULT 0,
			checked_port_count INTEGER NOT NULL DEFAULT 0,
			open_host_count INTEGER NOT NULL DEFAULT 0,
			open_port_count INTEGER NOT NULL DEFAULT 0,
			request_json TEXT NOT NULL DEFAULT '',
			results_json TEXT NOT NULL DEFAULT '',
			error_message TEXT NOT NULL DEFAULT '',
			history_entry_id TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE INDEX IF NOT EXISTS idx_site_port_scan_cidr_tasks_site_created
			ON site_port_scan_cidr_tasks(site_id, created_at DESC, id DESC);`,
		`CREATE TABLE IF NOT EXISTS site_proc_net_history (
			id TEXT PRIMARY KEY,
			site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			created_at TEXT NOT NULL,
			mode TEXT NOT NULL DEFAULT 'all',
			os_name TEXT NOT NULL DEFAULT '',
			backend TEXT NOT NULL DEFAULT '',
			process_count INTEGER NOT NULL DEFAULT 0,
			port_count INTEGER NOT NULL DEFAULT 0,
			listening_count INTEGER NOT NULL DEFAULT 0,
			established_count INTEGER NOT NULL DEFAULT 0,
			duration_ms INTEGER NOT NULL DEFAULT 0,
			error_message TEXT NOT NULL DEFAULT '',
			response_json TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE INDEX IF NOT EXISTS idx_site_proc_net_history_site_created
			ON site_proc_net_history(site_id, created_at DESC, id DESC);`,
		`CREATE TABLE IF NOT EXISTS site_plugin_snapshots (
			site_id TEXT PRIMARY KEY REFERENCES sites(id) ON DELETE CASCADE,
			cached_at TEXT NOT NULL,
			snapshot_json TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS site_plugin_history (
			id TEXT PRIMARY KEY,
			site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			created_at TEXT NOT NULL,
			action TEXT NOT NULL,
			plugin_id TEXT NOT NULL DEFAULT '',
			plugin_ver TEXT NOT NULL DEFAULT '',
			duration_ms INTEGER NOT NULL DEFAULT 0,
			error_message TEXT NOT NULL DEFAULT '',
			request_json TEXT NOT NULL DEFAULT '',
			response_json TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE INDEX IF NOT EXISTS idx_site_plugin_history_site_created
			ON site_plugin_history(site_id, created_at DESC, id DESC);`,
		`CREATE TABLE IF NOT EXISTS site_java_container_history (
			id TEXT PRIMARY KEY,
			site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			created_at TEXT NOT NULL,
			action TEXT NOT NULL DEFAULT 'list',
			target_summary TEXT NOT NULL DEFAULT '',
			container_type TEXT NOT NULL DEFAULT '',
			server_info TEXT NOT NULL DEFAULT '',
			total_count INTEGER NOT NULL DEFAULT 0,
			servlet_count INTEGER NOT NULL DEFAULT 0,
			filter_count INTEGER NOT NULL DEFAULT 0,
			listener_count INTEGER NOT NULL DEFAULT 0,
			valve_count INTEGER NOT NULL DEFAULT 0,
			suspicious_count INTEGER NOT NULL DEFAULT 0,
			duration_ms INTEGER NOT NULL DEFAULT 0,
			error_message TEXT NOT NULL DEFAULT '',
			response_json TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE INDEX IF NOT EXISTS idx_site_java_container_history_site_created
			ON site_java_container_history(site_id, created_at DESC, id DESC);`,
		`CREATE TABLE IF NOT EXISTS site_dotnet_container_history (
			id TEXT PRIMARY KEY,
			site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			created_at TEXT NOT NULL,
			action TEXT NOT NULL DEFAULT 'list',
			target_summary TEXT NOT NULL DEFAULT '',
			container_type TEXT NOT NULL DEFAULT '',
			server_info TEXT NOT NULL DEFAULT '',
			total_count INTEGER NOT NULL DEFAULT 0,
			http_module_count INTEGER NOT NULL DEFAULT 0,
			http_handler_count INTEGER NOT NULL DEFAULT 0,
			http_handler_factory_count INTEGER NOT NULL DEFAULT 0,
			mvc_route_count INTEGER NOT NULL DEFAULT 0,
			mvc_controller_count INTEGER NOT NULL DEFAULT 0,
			mvc_action_count INTEGER NOT NULL DEFAULT 0,
			mvc_filter_count INTEGER NOT NULL DEFAULT 0,
			virtual_path_provider_count INTEGER NOT NULL DEFAULT 0,
			middleware_count INTEGER NOT NULL DEFAULT 0,
			endpoint_count INTEGER NOT NULL DEFAULT 0,
			startup_filter_count INTEGER NOT NULL DEFAULT 0,
			suspicious_count INTEGER NOT NULL DEFAULT 0,
			duration_ms INTEGER NOT NULL DEFAULT 0,
			error_message TEXT NOT NULL DEFAULT '',
			response_json TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE INDEX IF NOT EXISTS idx_site_dotnet_container_history_site_created
			ON site_dotnet_container_history(site_id, created_at DESC, id DESC);`,
		`CREATE TABLE IF NOT EXISTS site_java_exec_history (
			id TEXT PRIMARY KEY,
			site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			created_at TEXT NOT NULL,
			panel TEXT NOT NULL DEFAULT '',
			action TEXT NOT NULL DEFAULT '',
			source TEXT NOT NULL DEFAULT 'java_exec',
			plugin_id TEXT NOT NULL DEFAULT '',
			layer_id TEXT NOT NULL DEFAULT '',
			plugin_ver TEXT NOT NULL DEFAULT '',
			run_id TEXT NOT NULL DEFAULT '',
			host_id TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'ok',
			target_summary TEXT NOT NULL DEFAULT '',
			cache_hit INTEGER NOT NULL DEFAULT 0,
			duration_ms INTEGER NOT NULL DEFAULT 0,
			truncated INTEGER NOT NULL DEFAULT 0,
			error_code TEXT NOT NULL DEFAULT '',
			error_message TEXT NOT NULL DEFAULT '',
			request_json TEXT NOT NULL DEFAULT '',
			response_json TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE INDEX IF NOT EXISTS idx_site_java_exec_history_site_created
			ON site_java_exec_history(site_id, created_at DESC, id DESC);`,
		`CREATE TABLE IF NOT EXISTS site_dotnet_exec_history (
			id TEXT PRIMARY KEY,
			site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			created_at TEXT NOT NULL,
			panel TEXT NOT NULL DEFAULT '',
			action TEXT NOT NULL DEFAULT '',
			source TEXT NOT NULL DEFAULT 'dotnet_exec',
			plugin_id TEXT NOT NULL DEFAULT '',
			layer_id TEXT NOT NULL DEFAULT '',
			plugin_ver TEXT NOT NULL DEFAULT '',
			run_id TEXT NOT NULL DEFAULT '',
			host_id TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'ok',
			target_summary TEXT NOT NULL DEFAULT '',
			cache_hit INTEGER NOT NULL DEFAULT 0,
			duration_ms INTEGER NOT NULL DEFAULT 0,
			truncated INTEGER NOT NULL DEFAULT 0,
			error_code TEXT NOT NULL DEFAULT '',
			error_message TEXT NOT NULL DEFAULT '',
			request_json TEXT NOT NULL DEFAULT '',
			response_json TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE INDEX IF NOT EXISTS idx_site_dotnet_exec_history_site_created
			ON site_dotnet_exec_history(site_id, created_at DESC, id DESC);`,
		`CREATE TABLE IF NOT EXISTS site_java_inspector_history (
			id TEXT PRIMARY KEY,
			site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
			created_at TEXT NOT NULL,
			panel TEXT NOT NULL DEFAULT '',
			action TEXT NOT NULL DEFAULT '',
			plugin_id TEXT NOT NULL DEFAULT '',
			layer_id TEXT NOT NULL DEFAULT '',
			plugin_ver TEXT NOT NULL DEFAULT '',
			run_id TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'ok',
			target_summary TEXT NOT NULL DEFAULT '',
			cache_hit INTEGER NOT NULL DEFAULT 0,
			duration_ms INTEGER NOT NULL DEFAULT 0,
			truncated INTEGER NOT NULL DEFAULT 0,
			truncated_reason TEXT NOT NULL DEFAULT '',
			error_code TEXT NOT NULL DEFAULT '',
			error_message TEXT NOT NULL DEFAULT '',
			request_json TEXT NOT NULL DEFAULT '',
			response_json TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE INDEX IF NOT EXISTS idx_site_java_inspector_history_site_created
			ON site_java_inspector_history(site_id, created_at DESC, id DESC);`,
	}
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate site cache tables failed on %q: %w", stmt[:min(48, len(stmt))], err)
		}
	}
	portScanColumns := [][2]string{
		{"target_cidr", `TEXT NOT NULL DEFAULT ''`},
		{"task_id", `TEXT NOT NULL DEFAULT ''`},
		{"enhanced", `INTEGER NOT NULL DEFAULT 0`},
		{"banner_count", `INTEGER NOT NULL DEFAULT 0`},
		{"fingerprint_count", `INTEGER NOT NULL DEFAULT 0`},
		{"udp_probe_count", `INTEGER NOT NULL DEFAULT 0`},
		{"udp_responded_count", `INTEGER NOT NULL DEFAULT 0`},
	}
	for _, col := range portScanColumns {
		if err := s.ensureColumn("site_port_scan_history", col[0], col[1]); err != nil {
			return err
		}
	}
	if _, err := s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_site_port_scan_history_task
		ON site_port_scan_history(site_id, task_id)`); err != nil {
		return fmt.Errorf("create idx_site_port_scan_history_task: %w", err)
	}
	return nil
}

// ==================== File Manager Dir & File Cache ====================

func (s *Store) UpsertFSDirCache(ctx context.Context, entry CachedFSDirEntry, maxPerSite int) error {
	if strings.TrimSpace(entry.SiteID) == "" {
		return fmt.Errorf("fs dir cache site_id is required")
	}
	if strings.TrimSpace(entry.ResolvedPath) == "" {
		return fmt.Errorf("fs dir cache resolved_path is required")
	}
	if !json.Valid(entry.Listing) {
		return fmt.Errorf("fs dir cache listing must be valid JSON")
	}
	pathKey := NormalizeRemotePathKey(entry.ResolvedPath)
	if pathKey == "" {
		return fmt.Errorf("fs dir cache path_key is required")
	}
	if maxPerSite <= 0 || maxPerSite > MaxFSDirCacheLimit {
		maxPerSite = DefaultFSDirCacheLimit
	}
	if strings.TrimSpace(entry.CachedAt) == "" {
		entry.CachedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	entry.CachedAt = normalizeSQLiteTimestamp(entry.CachedAt)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO site_fs_dir_cache (site_id, path_key, resolved_path, cached_at, listing_json)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(site_id, path_key) DO UPDATE SET
		     resolved_path = excluded.resolved_path,
		     cached_at = excluded.cached_at,
		     listing_json = excluded.listing_json`,
		entry.SiteID, pathKey, entry.ResolvedPath, entry.CachedAt, string(entry.Listing),
	); err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM site_fs_dir_cache
		 WHERE site_id = ?
		   AND path_key NOT IN (
		       SELECT path_key FROM site_fs_dir_cache
		       WHERE site_id = ?
		       ORDER BY cached_at DESC, path_key ASC
		       LIMIT ?
		   )`,
		entry.SiteID, entry.SiteID, maxPerSite,
	); err != nil {
		return err
	}

	return tx.Commit()
}

func (s *Store) ListFSDirCache(ctx context.Context, siteID string, limit int) ([]CachedFSDirEntry, error) {
	if limit <= 0 || limit > MaxFSDirCacheLimit {
		limit = DefaultFSDirCacheLimit
	}
	rows, err := s.reader().QueryContext(ctx,
		`SELECT site_id, path_key, resolved_path, cached_at, listing_json
		 FROM site_fs_dir_cache
		 WHERE site_id = ?
		 ORDER BY cached_at DESC, path_key ASC
		 LIMIT ?`,
		siteID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []CachedFSDirEntry{}
	for rows.Next() {
		var (
			item        CachedFSDirEntry
			listingJSON string
		)
		if err := rows.Scan(&item.SiteID, &item.PathKey, &item.ResolvedPath, &item.CachedAt, &listingJSON); err != nil {
			return nil, err
		}
		if !json.Valid([]byte(listingJSON)) {
			return nil, fmt.Errorf("invalid site_fs_dir_cache listing_json for %s", item.PathKey)
		}
		item.Listing = json.RawMessage(listingJSON)
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) UpsertFSFileCache(ctx context.Context, entry CachedFSFileEntry, maxPerSite int) error {
	if strings.TrimSpace(entry.ID) == "" {
		return fmt.Errorf("fs file cache id is required")
	}
	if strings.TrimSpace(entry.SiteID) == "" {
		return fmt.Errorf("fs file cache site_id is required")
	}
	if strings.TrimSpace(entry.ResolvedPath) == "" {
		return fmt.Errorf("fs file cache resolved_path is required")
	}
	if !json.Valid(entry.Response) {
		return fmt.Errorf("fs file cache response must be valid JSON")
	}
	pathKey := NormalizeRemotePathKey(entry.ResolvedPath)
	if pathKey == "" {
		return fmt.Errorf("fs file cache path_key is required")
	}
	if strings.TrimSpace(entry.Mode) == "" {
		entry.Mode = "bytes"
	}
	if maxPerSite <= 0 || maxPerSite > MaxFSFileCacheLimit {
		maxPerSite = DefaultFSFileCacheLimit
	}
	if strings.TrimSpace(entry.CachedAt) == "" {
		entry.CachedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	entry.CachedAt = normalizeSQLiteTimestamp(entry.CachedAt)
	isBin := 0
	if entry.IsBinary {
		isBin = 1
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO site_fs_file_cache
		 (id, site_id, path_key, resolved_path, mode, offset, start_line, chunk_limit, file_size, is_binary, cached_at, response_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(site_id, path_key, mode, offset, start_line, chunk_limit) DO UPDATE SET
		     resolved_path = excluded.resolved_path,
		     file_size = excluded.file_size,
		     is_binary = excluded.is_binary,
		     cached_at = excluded.cached_at,
		     response_json = excluded.response_json`,
		entry.ID, entry.SiteID, pathKey, entry.ResolvedPath, entry.Mode,
		entry.Offset, entry.StartLine, entry.ChunkLimit, entry.FileSize, isBin,
		entry.CachedAt, string(entry.Response),
	); err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM site_fs_file_cache
		 WHERE site_id = ?
		   AND id NOT IN (
		       SELECT id FROM site_fs_file_cache
		       WHERE site_id = ?
		       ORDER BY cached_at DESC, id DESC
		       LIMIT ?
		   )`,
		entry.SiteID, entry.SiteID, maxPerSite,
	); err != nil {
		return err
	}

	return tx.Commit()
}

// ListFSFileCacheSummary returns one latest metadata row per cached file path (omitting response body).
func (s *Store) ListFSFileCacheSummary(ctx context.Context, siteID string, limit int) ([]CachedFSFileEntry, error) {
	if limit <= 0 || limit > MaxFSFileCacheLimit {
		limit = DefaultFSFileCacheLimit
	}
	rows, err := s.reader().QueryContext(ctx,
		`SELECT f.id, f.site_id, f.path_key, f.resolved_path, f.mode, f.offset, f.start_line, f.chunk_limit, f.file_size, f.is_binary, f.cached_at
		 FROM site_fs_file_cache f
		 INNER JOIN (
		     SELECT path_key, MAX(cached_at) AS max_cached_at
		     FROM site_fs_file_cache
		     WHERE site_id = ?
		     GROUP BY path_key
		 ) latest
		   ON f.site_id = ? AND f.path_key = latest.path_key AND f.cached_at = latest.max_cached_at
		 GROUP BY f.path_key
		 ORDER BY f.cached_at DESC, f.path_key ASC
		 LIMIT ?`,
		siteID, siteID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []CachedFSFileEntry{}
	for rows.Next() {
		var (
			item  CachedFSFileEntry
			isBin int
		)
		if err := rows.Scan(
			&item.ID, &item.SiteID, &item.PathKey, &item.ResolvedPath, &item.Mode,
			&item.Offset, &item.StartLine, &item.ChunkLimit, &item.FileSize, &isBin, &item.CachedAt,
		); err != nil {
			return nil, err
		}
		item.IsBinary = isBin != 0
		out = append(out, item)
	}
	return out, rows.Err()
}

// ListFSFileCacheByPath returns all cached chunks for a file path, newest first.
func (s *Store) ListFSFileCacheByPath(ctx context.Context, siteID, remotePath string) ([]CachedFSFileEntry, error) {
	pathKey := NormalizeRemotePathKey(remotePath)
	if pathKey == "" {
		return []CachedFSFileEntry{}, nil
	}
	rows, err := s.reader().QueryContext(ctx,
		`SELECT id, site_id, path_key, resolved_path, mode, offset, start_line, chunk_limit, file_size, is_binary, cached_at, response_json
		 FROM site_fs_file_cache
		 WHERE site_id = ? AND path_key = ?
		 ORDER BY cached_at DESC, id DESC`,
		siteID, pathKey,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []CachedFSFileEntry{}
	for rows.Next() {
		var (
			item     CachedFSFileEntry
			isBin    int
			respJSON string
		)
		if err := rows.Scan(
			&item.ID, &item.SiteID, &item.PathKey, &item.ResolvedPath, &item.Mode,
			&item.Offset, &item.StartLine, &item.ChunkLimit, &item.FileSize, &isBin, &item.CachedAt, &respJSON,
		); err != nil {
			return nil, err
		}
		if !json.Valid([]byte(respJSON)) {
			return nil, fmt.Errorf("invalid site_fs_file_cache response_json for %s", item.ID)
		}
		item.IsBinary = isBin != 0
		item.Response = json.RawMessage(respJSON)
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) ClearSiteFSCache(ctx context.Context, siteID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM site_fs_dir_cache WHERE site_id = ?`, siteID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM site_fs_file_cache WHERE site_id = ?`, siteID); err != nil {
		return err
	}
	return tx.Commit()
}

// ==================== File Transfers Persistence ====================

func (s *Store) UpsertFileTransfer(ctx context.Context, rec FileTransferRecord, maxPerSite int) error {
	if strings.TrimSpace(rec.ID) == "" || strings.TrimSpace(rec.SiteID) == "" {
		return fmt.Errorf("file transfer id and site_id are required")
	}
	if !json.Valid(rec.Task) {
		return fmt.Errorf("file transfer task must be valid JSON")
	}
	if maxPerSite <= 0 {
		maxPerSite = DefaultFileTransferLimit
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if strings.TrimSpace(rec.CreatedAt) == "" {
		rec.CreatedAt = now
	}
	if strings.TrimSpace(rec.UpdatedAt) == "" {
		rec.UpdatedAt = now
	}
	rec.CreatedAt = normalizeSQLiteTimestamp(rec.CreatedAt)
	rec.UpdatedAt = normalizeSQLiteTimestamp(rec.UpdatedAt)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO site_file_transfers (id, site_id, created_at, updated_at, task_json)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET
		     updated_at = excluded.updated_at,
		     task_json = excluded.task_json`,
		rec.ID, rec.SiteID, rec.CreatedAt, rec.UpdatedAt, string(rec.Task),
	); err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM site_file_transfers
		 WHERE site_id = ?
		   AND id NOT IN (
		       SELECT id FROM site_file_transfers
		       WHERE site_id = ?
		       ORDER BY created_at DESC, id DESC
		       LIMIT ?
		   )`,
		rec.SiteID, rec.SiteID, maxPerSite,
	); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ListAllFileTransfers(ctx context.Context) ([]FileTransferRecord, error) {
	rows, err := s.reader().QueryContext(ctx,
		`SELECT id, site_id, created_at, updated_at, task_json
		 FROM site_file_transfers
		 ORDER BY created_at ASC, id ASC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []FileTransferRecord{}
	for rows.Next() {
		var (
			rec      FileTransferRecord
			taskJSON string
		)
		if err := rows.Scan(&rec.ID, &rec.SiteID, &rec.CreatedAt, &rec.UpdatedAt, &taskJSON); err != nil {
			return nil, err
		}
		if !json.Valid([]byte(taskJSON)) {
			return nil, fmt.Errorf("invalid site_file_transfers task_json for %s", rec.ID)
		}
		rec.Task = json.RawMessage(taskJSON)
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (s *Store) DeleteFileTransfer(ctx context.Context, siteID, taskID string) error {
	_, err := s.db.ExecContext(ctx,
		`DELETE FROM site_file_transfers WHERE site_id = ? AND id = ?`,
		siteID, taskID,
	)
	return err
}

func (s *Store) DeleteFileTransfersByIDs(ctx context.Context, siteID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM site_file_transfers WHERE site_id = ? AND id = ?`,
			siteID, id,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ==================== Port Scan History ====================

func (s *Store) AppendPortScanHistory(ctx context.Context, entry PortScanHistoryEntry, maxPerSite int) (*PortScanHistoryEntry, error) {
	if strings.TrimSpace(entry.ID) == "" || strings.TrimSpace(entry.SiteID) == "" {
		return nil, fmt.Errorf("port scan history id and site_id are required")
	}
	if len(entry.Response) > 0 && !json.Valid(entry.Response) {
		return nil, fmt.Errorf("port scan history response must be valid JSON")
	}
	if maxPerSite <= 0 || maxPerSite > MaxPortScanHistoryLimit {
		maxPerSite = DefaultPortScanHistoryLimit
	}
	if strings.TrimSpace(entry.CreatedAt) == "" {
		entry.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	entry.CreatedAt = normalizeSQLiteTimestamp(entry.CreatedAt)
	inc := 0
	if entry.IncludeCommon {
		inc = 1
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	enhanced := 0
	if entry.Enhanced {
		enhanced = 1
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO site_port_scan_history
		 (id, site_id, created_at, target_ip, target_cidr, task_id, ports_expr, include_common, timeout_ms, concurrency,
		  open_count, checked_count, duration_ms, enhanced, banner_count, fingerprint_count,
		  udp_probe_count, udp_responded_count, error_message, response_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.ID, entry.SiteID, entry.CreatedAt, entry.TargetIP, entry.TargetCIDR, entry.TaskID, entry.PortsExpr, inc,
		entry.TimeoutMS, entry.Concurrency, entry.OpenCount, entry.CheckedCount,
		entry.DurationMS, enhanced, entry.BannerCount, entry.FingerprintCount,
		entry.UDPProbeCount, entry.UDPRespondedCount, entry.ErrorMessage, string(entry.Response),
	); err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM site_port_scan_history
		 WHERE site_id = ?
		   AND id NOT IN (
		       SELECT id FROM site_port_scan_history
		       WHERE site_id = ?
		       ORDER BY created_at DESC, id DESC
		       LIMIT ?
		   )`,
		entry.SiteID, entry.SiteID, maxPerSite,
	); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &entry, nil
}

const portScanHistorySelectColumns = `id, site_id, created_at, target_ip, target_cidr, task_id, ports_expr, include_common,
	timeout_ms, concurrency, open_count, checked_count, duration_ms, enhanced, banner_count,
	fingerprint_count, udp_probe_count, udp_responded_count, error_message, response_json`

const portScanHistoryMetaSelectColumns = `id, site_id, created_at, target_ip, target_cidr, task_id, ports_expr, include_common,
	timeout_ms, concurrency, open_count, checked_count, duration_ms, enhanced, banner_count,
	fingerprint_count, udp_probe_count, udp_responded_count, error_message, CASE WHEN response_json != '' THEN 1 ELSE 0 END`

func scanPortScanHistoryRow(rows *sql.Rows) (PortScanHistoryEntry, error) {
	var (
		item     PortScanHistoryEntry
		inc      int
		enhanced int
		respJSON string
	)
	if err := rows.Scan(
		&item.ID, &item.SiteID, &item.CreatedAt, &item.TargetIP, &item.TargetCIDR, &item.TaskID,
		&item.PortsExpr, &inc, &item.TimeoutMS, &item.Concurrency, &item.OpenCount,
		&item.CheckedCount, &item.DurationMS, &enhanced, &item.BannerCount,
		&item.FingerprintCount, &item.UDPProbeCount, &item.UDPRespondedCount,
		&item.ErrorMessage, &respJSON,
	); err != nil {
		return PortScanHistoryEntry{}, err
	}
	item.IncludeCommon = inc != 0
	item.Enhanced = enhanced != 0
	if respJSON != "" {
		if !json.Valid([]byte(respJSON)) {
			return PortScanHistoryEntry{}, fmt.Errorf("invalid site_port_scan_history response_json for %s", item.ID)
		}
		item.HasResponse = true
		item.Response = json.RawMessage(respJSON)
	}
	return item, nil
}

func scanPortScanHistoryMetaRow(rows *sql.Rows) (PortScanHistoryEntry, error) {
	var (
		item       PortScanHistoryEntry
		inc        int
		enhanced   int
		hasRespInt int
	)
	if err := rows.Scan(
		&item.ID, &item.SiteID, &item.CreatedAt, &item.TargetIP, &item.TargetCIDR, &item.TaskID,
		&item.PortsExpr, &inc, &item.TimeoutMS, &item.Concurrency, &item.OpenCount,
		&item.CheckedCount, &item.DurationMS, &enhanced, &item.BannerCount,
		&item.FingerprintCount, &item.UDPProbeCount, &item.UDPRespondedCount,
		&item.ErrorMessage, &hasRespInt,
	); err != nil {
		return PortScanHistoryEntry{}, err
	}
	item.IncludeCommon = inc != 0
	item.Enhanced = enhanced != 0
	item.HasResponse = hasRespInt != 0
	return item, nil
}

func (s *Store) getPortScanHistoryResponseJSON(ctx context.Context, siteID, entryID string) (json.RawMessage, error) {
	var respJSON string
	err := s.reader().QueryRowContext(ctx,
		`SELECT response_json FROM site_port_scan_history WHERE site_id = ? AND id = ? LIMIT 1`,
		siteID, entryID,
	).Scan(&respJSON)
	if err != nil {
		return nil, err
	}
	if respJSON == "" {
		return nil, nil
	}
	if !json.Valid([]byte(respJSON)) {
		return nil, fmt.Errorf("invalid site_port_scan_history response_json for %s", entryID)
	}
	return json.RawMessage(respJSON), nil
}

func (s *Store) ListPortScanHistory(ctx context.Context, siteID string, limit int) ([]PortScanHistoryEntry, error) {
	if limit <= 0 || limit > MaxPortScanHistoryLimit {
		limit = DefaultPortScanHistoryLimit
	}
	return s.ListPortScanHistoryFiltered(ctx, siteID, PortScanHistoryFilter{Limit: limit})
}

func (s *Store) ListPortScanHistoryFiltered(ctx context.Context, siteID string, filter PortScanHistoryFilter) ([]PortScanHistoryEntry, error) {
	limit := filter.Limit
	if limit <= 0 || limit > MaxPortScanHistoryLimit {
		limit = DefaultPortScanHistoryLimit
	}
	offset := max(filter.Offset, 0)
	var conds []string
	args := []any{siteID}
	conds = append(conds, "site_id = ?")
	if q := strings.TrimSpace(filter.Query); q != "" {
		like := "%" + q + "%"
		conds = append(conds, "(id LIKE ? OR task_id LIKE ? OR target_ip LIKE ? OR target_cidr LIKE ? OR ports_expr LIKE ? OR error_message LIKE ?)")
		args = append(args, like, like, like, like, like, like)
	}
	switch strings.ToLower(strings.TrimSpace(filter.Status)) {
	case "success", "ok":
		conds = append(conds, "TRIM(error_message) = ''")
	case "error", "failed":
		conds = append(conds, "TRIM(error_message) <> ''")
	}
	switch strings.ToLower(strings.TrimSpace(filter.Mode)) {
	case "cidr", "task":
		conds = append(conds, "(TRIM(target_cidr) <> '' OR TRIM(task_id) <> '')")
	case "single", "host":
		conds = append(conds, "TRIM(target_cidr) = '' AND TRIM(task_id) = ''")
	case "enhanced":
		conds = append(conds, "enhanced <> 0")
	case "basic":
		conds = append(conds, "enhanced = 0")
	}
	if taskID := strings.TrimSpace(filter.TaskID); taskID != "" {
		conds = append(conds, "task_id = ?")
		args = append(args, taskID)
	}
	if from := strings.TrimSpace(filter.From); from != "" {
		conds = append(conds, "created_at >= ?")
		args = append(args, normalizeSQLiteTimestamp(from))
	}
	if to := strings.TrimSpace(filter.To); to != "" {
		conds = append(conds, "created_at <= ?")
		args = append(args, normalizeSQLiteTimestamp(to))
	}
	includeMode := strings.ToLower(strings.TrimSpace(filter.IncludeResponse))
	selectCols := portScanHistorySelectColumns
	metaOnly := includeMode == "none" || includeMode == "latest"
	if metaOnly {
		selectCols = portScanHistoryMetaSelectColumns
	}
	query := `SELECT ` + selectCols + `
		 FROM site_port_scan_history
		 WHERE ` + strings.Join(conds, " AND ") + `
		 ORDER BY created_at DESC, id DESC
		 LIMIT ? OFFSET ?`
	args = append(args, limit, offset)
	rows, err := s.reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PortScanHistoryEntry{}
	for rows.Next() {
		var (
			item    PortScanHistoryEntry
			scanErr error
		)
		if metaOnly {
			item, scanErr = scanPortScanHistoryMetaRow(rows)
		} else {
			item, scanErr = scanPortScanHistoryRow(rows)
		}
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if includeMode == "latest" {
		for i := range out {
			if !out[i].HasResponse {
				continue
			}
			raw, rErr := s.getPortScanHistoryResponseJSON(ctx, siteID, out[i].ID)
			if rErr != nil {
				return nil, rErr
			}
			out[i].Response = raw
			break
		}
	}
	return out, nil
}

func (s *Store) GetPortScanHistoryByTaskID(ctx context.Context, siteID, taskID string) (*PortScanHistoryEntry, error) {
	rows, err := s.reader().QueryContext(ctx,
		`SELECT `+portScanHistorySelectColumns+`
		 FROM site_port_scan_history
		 WHERE site_id = ? AND task_id = ?
		 ORDER BY created_at DESC, id DESC
		 LIMIT 1`,
		siteID, taskID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, ErrNotFound
	}
	item, err := scanPortScanHistoryRow(rows)
	if err != nil {
		return nil, err
	}
	return &item, nil
}

func (s *Store) GetPortScanHistory(ctx context.Context, siteID, entryID string) (*PortScanHistoryEntry, error) {
	rows, err := s.reader().QueryContext(ctx,
		`SELECT `+portScanHistorySelectColumns+`
		 FROM site_port_scan_history
		 WHERE site_id = ? AND id = ?`,
		siteID, entryID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, ErrNotFound
	}
	item, err := scanPortScanHistoryRow(rows)
	if err != nil {
		return nil, err
	}
	return &item, nil
}

// ==================== ProcNet History ====================

func (s *Store) AppendProcNetHistory(ctx context.Context, entry ProcNetHistoryEntry, maxPerSite int) (*ProcNetHistoryEntry, error) {
	if strings.TrimSpace(entry.ID) == "" || strings.TrimSpace(entry.SiteID) == "" {
		return nil, fmt.Errorf("procnet history id and site_id are required")
	}
	if len(entry.Response) > 0 && !json.Valid(entry.Response) {
		return nil, fmt.Errorf("procnet history response must be valid JSON")
	}
	if maxPerSite <= 0 || maxPerSite > MaxProcNetHistoryLimit {
		maxPerSite = DefaultProcNetHistoryLimit
	}
	if strings.TrimSpace(entry.CreatedAt) == "" {
		entry.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	entry.CreatedAt = normalizeSQLiteTimestamp(entry.CreatedAt)
	if strings.TrimSpace(entry.Mode) == "" {
		entry.Mode = "all"
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO site_proc_net_history
		 (id, site_id, created_at, mode, os_name, backend, process_count, port_count,
		  listening_count, established_count, duration_ms, error_message, response_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.ID, entry.SiteID, entry.CreatedAt, entry.Mode, entry.OSName, entry.Backend,
		entry.ProcessCount, entry.PortCount, entry.ListeningCount, entry.EstablishedCount,
		entry.DurationMS, entry.ErrorMessage, string(entry.Response),
	); err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM site_proc_net_history
		 WHERE site_id = ?
		   AND id NOT IN (
		       SELECT id FROM site_proc_net_history
		       WHERE site_id = ?
		       ORDER BY created_at DESC, id DESC
		       LIMIT ?
		   )`,
		entry.SiteID, entry.SiteID, maxPerSite,
	); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &entry, nil
}

func (s *Store) ListProcNetHistory(ctx context.Context, siteID string, limit int) ([]ProcNetHistoryEntry, error) {
	if limit <= 0 || limit > MaxProcNetHistoryLimit {
		limit = DefaultProcNetHistoryLimit
	}
	rows, err := s.reader().QueryContext(ctx,
		`SELECT id, site_id, created_at, mode, os_name, backend, process_count, port_count,
		        listening_count, established_count, duration_ms, error_message, response_json
		 FROM site_proc_net_history
		 WHERE site_id = ?
		 ORDER BY created_at DESC, id DESC
		 LIMIT ?`,
		siteID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []ProcNetHistoryEntry{}
	for rows.Next() {
		var (
			item     ProcNetHistoryEntry
			respJSON string
		)
		if err := rows.Scan(
			&item.ID, &item.SiteID, &item.CreatedAt, &item.Mode, &item.OSName, &item.Backend,
			&item.ProcessCount, &item.PortCount, &item.ListeningCount, &item.EstablishedCount,
			&item.DurationMS, &item.ErrorMessage, &respJSON,
		); err != nil {
			return nil, err
		}
		if respJSON != "" {
			if !json.Valid([]byte(respJSON)) {
				return nil, fmt.Errorf("invalid site_proc_net_history response_json for %s", item.ID)
			}
			item.HasResponse = true
			item.Response = json.RawMessage(respJSON)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) QueryProcNetHistory(ctx context.Context, siteID string, q ProcNetHistoryQuery) ([]ProcNetHistoryEntry, error) {
	entryID := strings.TrimSpace(q.EntryID)
	if entryID != "" {
		return s.getProcNetHistoryByID(ctx, siteID, entryID)
	}
	switch q.ResponseMode {
	case "", ProcNetHistoryResponseAll:
		return s.ListProcNetHistory(ctx, siteID, q.Limit)
	case ProcNetHistoryResponseNone:
		return s.listProcNetHistoryMetas(ctx, siteID, q.Limit)
	case ProcNetHistoryResponseLatest, ProcNetHistoryResponseLatestPair:
		entries, err := s.listProcNetHistoryMetas(ctx, siteID, q.Limit)
		if err != nil {
			return nil, err
		}
		want := 1
		if q.ResponseMode == ProcNetHistoryResponseLatestPair {
			want = 2
		}
		loaded := 0
		for i := range entries {
			if !entries[i].HasResponse {
				continue
			}
			raw, rErr := s.getProcNetHistoryResponseJSON(ctx, siteID, entries[i].ID)
			if rErr != nil {
				return nil, rErr
			}
			entries[i].Response = raw
			loaded++
			if loaded >= want {
				break
			}
		}
		return entries, nil
	default:
		return nil, fmt.Errorf("unsupported procnet history response mode %q", q.ResponseMode)
	}
}

func (s *Store) getProcNetHistoryByID(ctx context.Context, siteID, entryID string) ([]ProcNetHistoryEntry, error) {
	var (
		item     ProcNetHistoryEntry
		respJSON string
	)
	err := s.reader().QueryRowContext(ctx,
		`SELECT id, site_id, created_at, mode, os_name, backend, process_count, port_count,
		        listening_count, established_count, duration_ms, error_message, response_json
		 FROM site_proc_net_history
		 WHERE site_id = ? AND id = ?
		 LIMIT 1`,
		siteID, entryID,
	).Scan(
		&item.ID, &item.SiteID, &item.CreatedAt, &item.Mode, &item.OSName, &item.Backend,
		&item.ProcessCount, &item.PortCount, &item.ListeningCount, &item.EstablishedCount,
		&item.DurationMS, &item.ErrorMessage, &respJSON,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if respJSON != "" {
		if !json.Valid([]byte(respJSON)) {
			return nil, fmt.Errorf("invalid site_proc_net_history response_json for %s", item.ID)
		}
		item.HasResponse = true
		item.Response = json.RawMessage(respJSON)
	}
	return []ProcNetHistoryEntry{item}, nil
}

func (s *Store) listProcNetHistoryMetas(ctx context.Context, siteID string, limit int) ([]ProcNetHistoryEntry, error) {
	if limit <= 0 || limit > MaxProcNetHistoryLimit {
		limit = DefaultProcNetHistoryLimit
	}
	rows, err := s.reader().QueryContext(ctx,
		`SELECT id, site_id, created_at, mode, os_name, backend, process_count, port_count,
		        listening_count, established_count, duration_ms, error_message, CASE WHEN response_json != '' THEN 1 ELSE 0 END
		 FROM site_proc_net_history
		 WHERE site_id = ?
		 ORDER BY created_at DESC, id DESC
		 LIMIT ?`,
		siteID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []ProcNetHistoryEntry{}
	for rows.Next() {
		var (
			item       ProcNetHistoryEntry
			hasRespInt int
		)
		if err := rows.Scan(
			&item.ID, &item.SiteID, &item.CreatedAt, &item.Mode, &item.OSName, &item.Backend,
			&item.ProcessCount, &item.PortCount, &item.ListeningCount, &item.EstablishedCount,
			&item.DurationMS, &item.ErrorMessage, &hasRespInt,
		); err != nil {
			return nil, err
		}
		item.HasResponse = hasRespInt != 0
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) getProcNetHistoryResponseJSON(ctx context.Context, siteID, entryID string) (json.RawMessage, error) {
	var respJSON string
	err := s.reader().QueryRowContext(ctx,
		`SELECT response_json
		 FROM site_proc_net_history
		 WHERE site_id = ? AND id = ?
		 LIMIT 1`,
		siteID, entryID,
	).Scan(&respJSON)
	if err != nil {
		return nil, err
	}
	if respJSON == "" {
		return nil, nil
	}
	if !json.Valid([]byte(respJSON)) {
		return nil, fmt.Errorf("invalid site_proc_net_history response_json for %s", entryID)
	}
	return json.RawMessage(respJSON), nil
}

func (s *Store) GetLatestSuccessfulProcNetHistory(ctx context.Context, siteID string) (*ProcNetHistoryEntry, error) {
	var (
		item     ProcNetHistoryEntry
		respJSON string
	)
	err := s.reader().QueryRowContext(ctx,
		`SELECT id, site_id, created_at, mode, os_name, backend, process_count, port_count,
		        listening_count, established_count, duration_ms, error_message, response_json
		 FROM site_proc_net_history
		 WHERE site_id = ? AND error_message = '' AND response_json <> ''
		 ORDER BY created_at DESC, id DESC
		 LIMIT 1`,
		siteID,
	).Scan(
		&item.ID, &item.SiteID, &item.CreatedAt, &item.Mode, &item.OSName, &item.Backend,
		&item.ProcessCount, &item.PortCount, &item.ListeningCount, &item.EstablishedCount,
		&item.DurationMS, &item.ErrorMessage, &respJSON,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !json.Valid([]byte(respJSON)) {
		return nil, fmt.Errorf("invalid site_proc_net_history response_json for %s", item.ID)
	}
	item.HasResponse = true
	item.Response = json.RawMessage(respJSON)
	return &item, nil
}

func (s *Store) DeleteProcNetHistory(ctx context.Context, siteID, entryID string) error {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM site_proc_net_history WHERE site_id = ? AND id = ?`,
		siteID, entryID,
	)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// ==================== Plugins Snapshot & Action History ====================

func (s *Store) UpsertPluginSnapshotCache(ctx context.Context, entry PluginSnapshotCacheEntry) error {
	if strings.TrimSpace(entry.SiteID) == "" {
		return fmt.Errorf("plugin snapshot cache site_id is required")
	}
	if !json.Valid(entry.Snapshot) {
		return fmt.Errorf("plugin snapshot cache must be valid JSON")
	}
	if strings.TrimSpace(entry.CachedAt) == "" {
		entry.CachedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	entry.CachedAt = normalizeSQLiteTimestamp(entry.CachedAt)
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO site_plugin_snapshots (site_id, cached_at, snapshot_json)
		 VALUES (?, ?, ?)
		 ON CONFLICT(site_id) DO UPDATE SET
		     cached_at = excluded.cached_at,
		     snapshot_json = excluded.snapshot_json`,
		entry.SiteID, entry.CachedAt, string(entry.Snapshot),
	)
	return err
}

func (s *Store) GetPluginSnapshotCache(ctx context.Context, siteID string) (*PluginSnapshotCacheEntry, error) {
	var (
		item     PluginSnapshotCacheEntry
		snapJSON string
	)
	err := s.reader().QueryRowContext(ctx,
		`SELECT site_id, cached_at, snapshot_json
		 FROM site_plugin_snapshots
		 WHERE site_id = ?`,
		siteID,
	).Scan(&item.SiteID, &item.CachedAt, &snapJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !json.Valid([]byte(snapJSON)) {
		return nil, fmt.Errorf("invalid site_plugin_snapshots snapshot_json for %s", siteID)
	}
	item.Snapshot = json.RawMessage(snapJSON)
	return &item, nil
}

func (s *Store) AppendPluginActionHistory(ctx context.Context, entry PluginActionHistoryEntry, maxPerSite int) (*PluginActionHistoryEntry, error) {
	if strings.TrimSpace(entry.ID) == "" || strings.TrimSpace(entry.SiteID) == "" {
		return nil, fmt.Errorf("plugin action history id and site_id are required")
	}
	if len(entry.Request) > 0 && !json.Valid(entry.Request) {
		return nil, fmt.Errorf("plugin action history request must be valid JSON")
	}
	if len(entry.Response) > 0 && !json.Valid(entry.Response) {
		return nil, fmt.Errorf("plugin action history response must be valid JSON")
	}
	if maxPerSite <= 0 || maxPerSite > MaxPluginHistoryLimit {
		maxPerSite = DefaultPluginHistoryLimit
	}
	if strings.TrimSpace(entry.CreatedAt) == "" {
		entry.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	entry.CreatedAt = normalizeSQLiteTimestamp(entry.CreatedAt)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO site_plugin_history
		 (id, site_id, created_at, action, plugin_id, plugin_ver, duration_ms, error_message, request_json, response_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.ID, entry.SiteID, entry.CreatedAt, entry.Action, entry.PluginID, entry.PluginVer,
		entry.DurationMS, entry.ErrorMessage, string(entry.Request), string(entry.Response),
	); err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM site_plugin_history
		 WHERE site_id = ?
		   AND id NOT IN (
		       SELECT id FROM site_plugin_history
		       WHERE site_id = ?
		       ORDER BY created_at DESC, id DESC
		       LIMIT ?
		   )`,
		entry.SiteID, entry.SiteID, maxPerSite,
	); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &entry, nil
}

const pluginHistorySummarySelectColumns = `
		        CASE WHEN response_json != '' AND json_valid(response_json) THEN COALESCE(CAST(json_extract(response_json, '$.result.ok') AS TEXT), '') ELSE '' END,
		        CASE WHEN response_json != '' AND json_valid(response_json) THEN COALESCE(CAST(json_extract(response_json, '$.result.status') AS TEXT), '') ELSE '' END,
		        CASE WHEN response_json != '' AND json_valid(response_json) THEN COALESCE(CAST(json_extract(response_json, '$.result.error_code') AS TEXT), '') ELSE '' END,
		        CASE WHEN response_json != '' AND json_valid(response_json) THEN COALESCE(CAST(json_extract(response_json, '$.result.error_message') AS TEXT), CAST(json_extract(response_json, '$.result.error') AS TEXT), '') ELSE '' END`

func (s *Store) ListPluginActionHistory(ctx context.Context, siteID string, limit int) ([]PluginActionHistoryEntry, error) {
	if limit <= 0 || limit > MaxPluginHistoryLimit {
		limit = DefaultPluginHistoryLimit
	}
	rows, err := s.reader().QueryContext(ctx,
		`SELECT id, site_id, created_at, action, plugin_id, plugin_ver, duration_ms, error_message, request_json, response_json,`+pluginHistorySummarySelectColumns+`
		 FROM site_plugin_history
		 WHERE site_id = ?
		 ORDER BY created_at DESC, id DESC
		 LIMIT ?`,
		siteID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []PluginActionHistoryEntry{}
	for rows.Next() {
		var (
			item     PluginActionHistoryEntry
			reqJSON  string
			respJSON string
		)
		if err := rows.Scan(
			&item.ID, &item.SiteID, &item.CreatedAt, &item.Action, &item.PluginID,
			&item.PluginVer, &item.DurationMS, &item.ErrorMessage, &reqJSON, &respJSON,
			&item.ResultOK, &item.ResultStatus, &item.ResultErrorCode, &item.ResultErrorMessage,
		); err != nil {
			return nil, err
		}
		if reqJSON != "" {
			if !json.Valid([]byte(reqJSON)) {
				return nil, fmt.Errorf("invalid site_plugin_history request_json for %s", item.ID)
			}
			item.Request = json.RawMessage(reqJSON)
		}
		if respJSON != "" {
			if !json.Valid([]byte(respJSON)) {
				return nil, fmt.Errorf("invalid site_plugin_history response_json for %s", item.ID)
			}
			item.HasResponse = true
			item.Response = json.RawMessage(respJSON)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) QueryPluginActionHistory(ctx context.Context, siteID string, q PluginActionHistoryQuery) ([]PluginActionHistoryEntry, error) {
	entryID := strings.TrimSpace(q.EntryID)
	if entryID != "" {
		return s.getPluginActionHistoryByID(ctx, siteID, entryID)
	}
	switch q.ResponseMode {
	case "", PluginHistoryResponseAll:
		return s.ListPluginActionHistory(ctx, siteID, q.Limit)
	case PluginHistoryResponseNone:
		return s.listPluginActionHistoryMetas(ctx, siteID, q.Limit)
	case PluginHistoryResponseLatest:
		entries, err := s.listPluginActionHistoryMetas(ctx, siteID, q.Limit)
		if err != nil {
			return nil, err
		}
		for i := range entries {
			if !entries[i].HasResponse {
				continue
			}
			raw, err := s.getPluginActionHistoryResponseJSON(ctx, siteID, entries[i].ID)
			if err != nil {
				return nil, err
			}
			entries[i].Response = raw
			break
		}
		return entries, nil
	default:
		return nil, fmt.Errorf("unsupported plugin history response mode %q", q.ResponseMode)
	}
}

func (s *Store) getPluginActionHistoryByID(ctx context.Context, siteID, entryID string) ([]PluginActionHistoryEntry, error) {
	var (
		item     PluginActionHistoryEntry
		reqJSON  string
		respJSON string
	)
	err := s.reader().QueryRowContext(ctx,
		`SELECT id, site_id, created_at, action, plugin_id, plugin_ver, duration_ms, error_message, request_json, response_json,`+pluginHistorySummarySelectColumns+`
		 FROM site_plugin_history
		 WHERE site_id = ? AND id = ?
		 LIMIT 1`,
		siteID, entryID,
	).Scan(
		&item.ID, &item.SiteID, &item.CreatedAt, &item.Action, &item.PluginID,
		&item.PluginVer, &item.DurationMS, &item.ErrorMessage, &reqJSON, &respJSON,
		&item.ResultOK, &item.ResultStatus, &item.ResultErrorCode, &item.ResultErrorMessage,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if reqJSON != "" {
		if !json.Valid([]byte(reqJSON)) {
			return nil, fmt.Errorf("invalid site_plugin_history request_json for %s", item.ID)
		}
		item.Request = json.RawMessage(reqJSON)
	}
	if respJSON != "" {
		if !json.Valid([]byte(respJSON)) {
			return nil, fmt.Errorf("invalid site_plugin_history response_json for %s", item.ID)
		}
		item.HasResponse = true
		item.Response = json.RawMessage(respJSON)
	}
	return []PluginActionHistoryEntry{item}, nil
}

func (s *Store) listPluginActionHistoryMetas(ctx context.Context, siteID string, limit int) ([]PluginActionHistoryEntry, error) {
	if limit <= 0 || limit > MaxPluginHistoryLimit {
		limit = DefaultPluginHistoryLimit
	}
	rows, err := s.reader().QueryContext(ctx,
		`SELECT id, site_id, created_at, action, plugin_id, plugin_ver, duration_ms, error_message, request_json,
		        CASE WHEN response_json != '' THEN 1 ELSE 0 END,`+pluginHistorySummarySelectColumns+`
		 FROM site_plugin_history
		 WHERE site_id = ?
		 ORDER BY created_at DESC, id DESC
		 LIMIT ?`,
		siteID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []PluginActionHistoryEntry{}
	for rows.Next() {
		var (
			item       PluginActionHistoryEntry
			reqJSON    string
			hasRespInt int
		)
		if err := rows.Scan(
			&item.ID, &item.SiteID, &item.CreatedAt, &item.Action, &item.PluginID,
			&item.PluginVer, &item.DurationMS, &item.ErrorMessage, &reqJSON, &hasRespInt,
			&item.ResultOK, &item.ResultStatus, &item.ResultErrorCode, &item.ResultErrorMessage,
		); err != nil {
			return nil, err
		}
		item.HasResponse = hasRespInt != 0
		if reqJSON != "" {
			if !json.Valid([]byte(reqJSON)) {
				return nil, fmt.Errorf("invalid site_plugin_history request_json for %s", item.ID)
			}
			item.Request = json.RawMessage(reqJSON)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) getPluginActionHistoryResponseJSON(ctx context.Context, siteID, entryID string) (json.RawMessage, error) {
	var respJSON string
	err := s.reader().QueryRowContext(ctx,
		`SELECT response_json
		 FROM site_plugin_history
		 WHERE site_id = ? AND id = ?
		 LIMIT 1`,
		siteID, entryID,
	).Scan(&respJSON)
	if err != nil {
		return nil, err
	}
	if respJSON == "" {
		return nil, nil
	}
	if !json.Valid([]byte(respJSON)) {
		return nil, fmt.Errorf("invalid site_plugin_history response_json for %s", entryID)
	}
	return json.RawMessage(respJSON), nil
}

// ==================== Java Container History ====================

func (s *Store) AppendJavaContainerHistory(ctx context.Context, entry JavaContainerHistoryEntry, maxPerSite int) (*JavaContainerHistoryEntry, error) {
	if strings.TrimSpace(entry.ID) == "" || strings.TrimSpace(entry.SiteID) == "" {
		return nil, fmt.Errorf("java container history id and site_id are required")
	}
	if len(entry.Response) > 0 && !json.Valid(entry.Response) {
		return nil, fmt.Errorf("java container history response must be valid JSON")
	}
	if maxPerSite <= 0 || maxPerSite > MaxJavaContainerHistoryLimit {
		maxPerSite = DefaultJavaContainerHistoryLimit
	}
	if strings.TrimSpace(entry.CreatedAt) == "" {
		entry.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	entry.CreatedAt = normalizeSQLiteTimestamp(entry.CreatedAt)
	if strings.TrimSpace(entry.Action) == "" {
		entry.Action = "list"
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO site_java_container_history
		 (id, site_id, created_at, action, target_summary, container_type, server_info,
		  total_count, servlet_count, filter_count, listener_count, valve_count, suspicious_count,
		  duration_ms, error_message, response_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.ID, entry.SiteID, entry.CreatedAt, entry.Action, entry.TargetSummary, entry.ContainerType, entry.ServerInfo,
		entry.TotalCount, entry.ServletCount, entry.FilterCount, entry.ListenerCount, entry.ValveCount, entry.SuspiciousCount,
		entry.DurationMS, entry.ErrorMessage, string(entry.Response),
	); err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM site_java_container_history
		 WHERE site_id = ?
		   AND id NOT IN (
		       SELECT id FROM site_java_container_history
		       WHERE site_id = ?
		       ORDER BY created_at DESC, id DESC
		       LIMIT ?
		   )`,
		entry.SiteID, entry.SiteID, maxPerSite,
	); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &entry, nil
}

func (s *Store) ListJavaContainerHistory(ctx context.Context, siteID string, limit int) ([]JavaContainerHistoryEntry, error) {
	if limit <= 0 || limit > MaxJavaContainerHistoryLimit {
		limit = DefaultJavaContainerHistoryLimit
	}
	rows, err := s.reader().QueryContext(ctx,
		`SELECT id, site_id, created_at, action, target_summary, container_type, server_info,
		        total_count, servlet_count, filter_count, listener_count, valve_count, suspicious_count,
		        duration_ms, error_message, response_json
		 FROM site_java_container_history
		 WHERE site_id = ?
		 ORDER BY created_at DESC, id DESC
		 LIMIT ?`,
		siteID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []JavaContainerHistoryEntry{}
	for rows.Next() {
		var (
			item     JavaContainerHistoryEntry
			respJSON string
		)
		if err := rows.Scan(
			&item.ID, &item.SiteID, &item.CreatedAt, &item.Action, &item.TargetSummary, &item.ContainerType, &item.ServerInfo,
			&item.TotalCount, &item.ServletCount, &item.FilterCount, &item.ListenerCount, &item.ValveCount, &item.SuspiciousCount,
			&item.DurationMS, &item.ErrorMessage, &respJSON,
		); err != nil {
			return nil, err
		}
		if respJSON != "" {
			if !json.Valid([]byte(respJSON)) {
				return nil, fmt.Errorf("invalid site_java_container_history response_json for %s", item.ID)
			}
			item.HasResponse = true
			item.Response = json.RawMessage(respJSON)
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) QueryJavaContainerHistory(ctx context.Context, siteID string, q JavaContainerHistoryQuery) ([]JavaContainerHistoryEntry, error) {
	entryID := strings.TrimSpace(q.EntryID)
	if entryID != "" {
		return s.getJavaContainerHistoryByID(ctx, siteID, entryID)
	}
	switch q.ResponseMode {
	case "", JavaContainerHistoryResponseAll:
		return s.ListJavaContainerHistory(ctx, siteID, q.Limit)
	case JavaContainerHistoryResponseNone:
		return s.listJavaContainerHistoryMetas(ctx, siteID, q.Limit)
	case JavaContainerHistoryResponseLatest:
		entries, err := s.listJavaContainerHistoryMetas(ctx, siteID, q.Limit)
		if err != nil {
			return nil, err
		}
		for i := range entries {
			if !entries[i].HasResponse {
				continue
			}
			raw, rErr := s.getJavaContainerHistoryResponseJSON(ctx, siteID, entries[i].ID)
			if rErr != nil {
				return nil, rErr
			}
			entries[i].Response = raw
			break
		}
		return entries, nil
	default:
		return nil, fmt.Errorf("unsupported java container history response mode %q", q.ResponseMode)
	}
}

func (s *Store) getJavaContainerHistoryByID(ctx context.Context, siteID, entryID string) ([]JavaContainerHistoryEntry, error) {
	var (
		item     JavaContainerHistoryEntry
		respJSON string
	)
	err := s.reader().QueryRowContext(ctx,
		`SELECT id, site_id, created_at, action, target_summary, container_type, server_info,
		        total_count, servlet_count, filter_count, listener_count, valve_count, suspicious_count,
		        duration_ms, error_message, response_json
		 FROM site_java_container_history
		 WHERE site_id = ? AND id = ?
		 LIMIT 1`,
		siteID, entryID,
	).Scan(
		&item.ID, &item.SiteID, &item.CreatedAt, &item.Action, &item.TargetSummary, &item.ContainerType, &item.ServerInfo,
		&item.TotalCount, &item.ServletCount, &item.FilterCount, &item.ListenerCount, &item.ValveCount, &item.SuspiciousCount,
		&item.DurationMS, &item.ErrorMessage, &respJSON,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if respJSON != "" {
		if !json.Valid([]byte(respJSON)) {
			return nil, fmt.Errorf("invalid site_java_container_history response_json for %s", item.ID)
		}
		item.HasResponse = true
		item.Response = json.RawMessage(respJSON)
	}
	return []JavaContainerHistoryEntry{item}, nil
}

func (s *Store) listJavaContainerHistoryMetas(ctx context.Context, siteID string, limit int) ([]JavaContainerHistoryEntry, error) {
	if limit <= 0 || limit > MaxJavaContainerHistoryLimit {
		limit = DefaultJavaContainerHistoryLimit
	}
	rows, err := s.reader().QueryContext(ctx,
		`SELECT id, site_id, created_at, action, target_summary, container_type, server_info,
		        total_count, servlet_count, filter_count, listener_count, valve_count, suspicious_count,
		        duration_ms, error_message, CASE WHEN response_json != '' THEN 1 ELSE 0 END
		 FROM site_java_container_history
		 WHERE site_id = ?
		 ORDER BY created_at DESC, id DESC
		 LIMIT ?`,
		siteID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []JavaContainerHistoryEntry{}
	for rows.Next() {
		var (
			item       JavaContainerHistoryEntry
			hasRespInt int
		)
		if err := rows.Scan(
			&item.ID, &item.SiteID, &item.CreatedAt, &item.Action, &item.TargetSummary, &item.ContainerType, &item.ServerInfo,
			&item.TotalCount, &item.ServletCount, &item.FilterCount, &item.ListenerCount, &item.ValveCount, &item.SuspiciousCount,
			&item.DurationMS, &item.ErrorMessage, &hasRespInt,
		); err != nil {
			return nil, err
		}
		item.HasResponse = hasRespInt != 0
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) getJavaContainerHistoryResponseJSON(ctx context.Context, siteID, entryID string) (json.RawMessage, error) {
	var respJSON string
	err := s.reader().QueryRowContext(ctx,
		`SELECT response_json
		 FROM site_java_container_history
		 WHERE site_id = ? AND id = ?
		 LIMIT 1`,
		siteID, entryID,
	).Scan(&respJSON)
	if err != nil {
		return nil, err
	}
	if respJSON == "" {
		return nil, nil
	}
	if !json.Valid([]byte(respJSON)) {
		return nil, fmt.Errorf("invalid site_java_container_history response_json for %s", entryID)
	}
	return json.RawMessage(respJSON), nil
}

// ==================== Java Code Exec History (append-only) ====================

func (s *Store) AppendJavaExecHistory(ctx context.Context, entry JavaExecHistoryEntry, maxPerSite int) (*JavaExecHistoryEntry, error) {
	if strings.TrimSpace(entry.ID) == "" || strings.TrimSpace(entry.SiteID) == "" {
		return nil, fmt.Errorf("java exec history id and site_id are required")
	}
	if len(entry.Request) > 0 && !json.Valid(entry.Request) {
		return nil, fmt.Errorf("java exec history request must be valid JSON")
	}
	if len(entry.Response) > 0 && !json.Valid(entry.Response) {
		return nil, fmt.Errorf("java exec history response must be valid JSON")
	}
	if maxPerSite <= 0 || maxPerSite > MaxJavaExecHistoryLimit {
		maxPerSite = DefaultJavaExecHistoryLimit
	}
	if strings.TrimSpace(entry.CreatedAt) == "" {
		entry.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	entry.CreatedAt = normalizeSQLiteTimestamp(entry.CreatedAt)
	if strings.TrimSpace(entry.Source) == "" {
		entry.Source = "java_exec"
	}
	if strings.TrimSpace(entry.Status) == "" {
		if entry.ErrorCode != "" || entry.ErrorMessage != "" {
			entry.Status = "error"
		} else {
			entry.Status = "ok"
		}
	}
	cacheHitInt := 0
	if entry.CacheHit {
		cacheHitInt = 1
	}
	truncInt := 0
	if entry.Truncated {
		truncInt = 1
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO site_java_exec_history
		 (id, site_id, created_at, panel, action, source, plugin_id, layer_id, plugin_ver,
		  run_id, host_id, status, target_summary, cache_hit, duration_ms, truncated,
		  error_code, error_message, request_json, response_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.ID, entry.SiteID, entry.CreatedAt, entry.Panel, entry.Action, entry.Source,
		entry.PluginID, entry.LayerID, entry.PluginVer, entry.RunID, entry.HostID, entry.Status,
		entry.TargetSummary, cacheHitInt, entry.DurationMS, truncInt,
		entry.ErrorCode, entry.ErrorMessage, string(entry.Request), string(entry.Response),
	); err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM site_java_exec_history
		 WHERE site_id = ?
		   AND id NOT IN (
		       SELECT id FROM site_java_exec_history
		       WHERE site_id = ?
		       ORDER BY created_at DESC, id DESC
		       LIMIT ?
		   )`,
		entry.SiteID, entry.SiteID, maxPerSite,
	); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &entry, nil
}

func (s *Store) ListJavaExecHistory(ctx context.Context, siteID string, q JavaExecHistoryQuery) ([]JavaExecHistoryEntry, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = DefaultJavaExecHistoryLimit
	}
	if limit > MaxJavaExecHistoryLimit {
		limit = MaxJavaExecHistoryLimit
	}
	inc := strings.ToLower(strings.TrimSpace(q.IncludeResponse))
	if inc == "" {
		inc = "all"
	}
	panel := strings.ToLower(strings.TrimSpace(q.Panel))

	var (
		rows *sql.Rows
		err  error
	)
	if panel != "" {
		rows, err = s.reader().QueryContext(ctx,
			`SELECT id, site_id, created_at, panel, action, source, plugin_id, layer_id, plugin_ver,
			        run_id, host_id, status, target_summary, cache_hit, duration_ms, truncated,
			        error_code, error_message, request_json, response_json
			 FROM site_java_exec_history
			 WHERE site_id = ? AND panel = ?
			 ORDER BY created_at DESC, id DESC
			 LIMIT ?`,
			siteID, panel, limit,
		)
	} else {
		rows, err = s.reader().QueryContext(ctx,
			`SELECT id, site_id, created_at, panel, action, source, plugin_id, layer_id, plugin_ver,
			        run_id, host_id, status, target_summary, cache_hit, duration_ms, truncated,
			        error_code, error_message, request_json, response_json
			 FROM site_java_exec_history
			 WHERE site_id = ?
			 ORDER BY created_at DESC, id DESC
			 LIMIT ?`,
			siteID, limit,
		)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []JavaExecHistoryEntry{}
	idx := 0
	for rows.Next() {
		var (
			item        JavaExecHistoryEntry
			cacheHitInt int
			truncInt    int
			reqJSON     string
			respJSON    string
		)
		if err := rows.Scan(
			&item.ID, &item.SiteID, &item.CreatedAt, &item.Panel, &item.Action, &item.Source,
			&item.PluginID, &item.LayerID, &item.PluginVer, &item.RunID, &item.HostID, &item.Status,
			&item.TargetSummary, &cacheHitInt, &item.DurationMS, &truncInt,
			&item.ErrorCode, &item.ErrorMessage, &reqJSON, &respJSON,
		); err != nil {
			return nil, err
		}
		item.CacheHit = cacheHitInt != 0
		item.Truncated = truncInt != 0
		if reqJSON != "" {
			if !json.Valid([]byte(reqJSON)) {
				return nil, fmt.Errorf("invalid site_java_exec_history request_json for %s", item.ID)
			}
			item.Request = json.RawMessage(reqJSON)
		}
		includeThisResp := inc == "all" || (inc == "latest" && idx == 0)
		if includeThisResp && respJSON != "" {
			if !json.Valid([]byte(respJSON)) {
				return nil, fmt.Errorf("invalid site_java_exec_history response_json for %s", item.ID)
			}
			item.Response = json.RawMessage(respJSON)
		}
		out = append(out, item)
		idx++
	}
	return out, rows.Err()
}

// ==================== .NET Code Exec History (append-only) ====================

func (s *Store) AppendDotNetExecHistory(ctx context.Context, entry DotNetExecHistoryEntry, maxPerSite int) (*DotNetExecHistoryEntry, error) {
	if strings.TrimSpace(entry.ID) == "" || strings.TrimSpace(entry.SiteID) == "" {
		return nil, fmt.Errorf("dotnet exec history id and site_id are required")
	}
	if len(entry.Request) > 0 && !json.Valid(entry.Request) {
		return nil, fmt.Errorf("dotnet exec history request must be valid JSON")
	}
	if len(entry.Response) > 0 && !json.Valid(entry.Response) {
		return nil, fmt.Errorf("dotnet exec history response must be valid JSON")
	}
	if maxPerSite <= 0 || maxPerSite > MaxDotNetExecHistoryLimit {
		maxPerSite = DefaultDotNetExecHistoryLimit
	}
	if strings.TrimSpace(entry.CreatedAt) == "" {
		entry.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	entry.CreatedAt = normalizeSQLiteTimestamp(entry.CreatedAt)
	if strings.TrimSpace(entry.Source) == "" {
		entry.Source = "dotnet_exec"
	}
	if strings.TrimSpace(entry.Status) == "" {
		if entry.ErrorCode != "" || entry.ErrorMessage != "" {
			entry.Status = "error"
		} else {
			entry.Status = "ok"
		}
	}
	cacheHitInt := 0
	if entry.CacheHit {
		cacheHitInt = 1
	}
	truncInt := 0
	if entry.Truncated {
		truncInt = 1
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO site_dotnet_exec_history
		 (id, site_id, created_at, panel, action, source, plugin_id, layer_id, plugin_ver,
		  run_id, host_id, status, target_summary, cache_hit, duration_ms, truncated,
		  error_code, error_message, request_json, response_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.ID, entry.SiteID, entry.CreatedAt, entry.Panel, entry.Action, entry.Source,
		entry.PluginID, entry.LayerID, entry.PluginVer, entry.RunID, entry.HostID, entry.Status,
		entry.TargetSummary, cacheHitInt, entry.DurationMS, truncInt,
		entry.ErrorCode, entry.ErrorMessage, string(entry.Request), string(entry.Response),
	); err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM site_dotnet_exec_history
		 WHERE site_id = ?
		   AND id NOT IN (
		       SELECT id FROM site_dotnet_exec_history
		       WHERE site_id = ?
		       ORDER BY created_at DESC, id DESC
		       LIMIT ?
		   )`,
		entry.SiteID, entry.SiteID, maxPerSite,
	); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &entry, nil
}

func (s *Store) ListDotNetExecHistory(ctx context.Context, siteID string, q DotNetExecHistoryQuery) ([]DotNetExecHistoryEntry, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = DefaultDotNetExecHistoryLimit
	}
	if limit > MaxDotNetExecHistoryLimit {
		limit = MaxDotNetExecHistoryLimit
	}
	inc := strings.ToLower(strings.TrimSpace(q.IncludeResponse))
	if inc == "" {
		inc = "all"
	}
	panel := strings.ToLower(strings.TrimSpace(q.Panel))
	statusFilter := strings.ToLower(strings.TrimSpace(q.Status))
	entryID := strings.TrimSpace(q.EntryID)

	conds := []string{"site_id = ?"}
	args := []any{siteID}
	if entryID != "" {
		conds = append(conds, "id = ?")
		args = append(args, entryID)
	}
	if panel != "" {
		conds = append(conds, "panel = ?")
		args = append(args, panel)
	}
	if statusFilter != "" {
		conds = append(conds, "status = ?")
		args = append(args, statusFilter)
	}
	args = append(args, limit)

	// #nosec G201 -- WHERE clauses are static column checks with bound parameters.
	querySQL := `SELECT id, site_id, created_at, panel, action, source, plugin_id, layer_id, plugin_ver,
	        run_id, host_id, status, target_summary, cache_hit, duration_ms, truncated,
	        error_code, error_message, request_json, response_json
	 FROM site_dotnet_exec_history
	 WHERE ` + strings.Join(conds, " AND ") + `
	 ORDER BY created_at DESC, id DESC
	 LIMIT ?`

	rows, err := s.reader().QueryContext(ctx, querySQL, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []DotNetExecHistoryEntry{}
	idx := 0
	for rows.Next() {
		var (
			item        DotNetExecHistoryEntry
			cacheHitInt int
			truncInt    int
			reqJSON     string
			respJSON    string
		)
		if err := rows.Scan(
			&item.ID, &item.SiteID, &item.CreatedAt, &item.Panel, &item.Action, &item.Source,
			&item.PluginID, &item.LayerID, &item.PluginVer, &item.RunID, &item.HostID, &item.Status,
			&item.TargetSummary, &cacheHitInt, &item.DurationMS, &truncInt,
			&item.ErrorCode, &item.ErrorMessage, &reqJSON, &respJSON,
		); err != nil {
			return nil, err
		}
		item.CacheHit = cacheHitInt != 0
		item.Truncated = truncInt != 0
		if reqJSON != "" {
			if !json.Valid([]byte(reqJSON)) {
				return nil, fmt.Errorf("invalid site_dotnet_exec_history request_json for %s", item.ID)
			}
			item.Request = json.RawMessage(reqJSON)
		}
		includeThisResp := entryID != "" || inc == "all" || (inc == "latest" && idx == 0)
		if includeThisResp && respJSON != "" {
			if !json.Valid([]byte(respJSON)) {
				return nil, fmt.Errorf("invalid site_dotnet_exec_history response_json for %s", item.ID)
			}
			item.Response = json.RawMessage(respJSON)
		}
		out = append(out, item)
		idx++
	}
	return out, rows.Err()
}

// ==================== Java Inspector History (append-only) ====================

func (s *Store) AppendJavaInspectorHistory(ctx context.Context, entry JavaInspectorHistoryEntry, maxPerSite int) (*JavaInspectorHistoryEntry, error) {
	if strings.TrimSpace(entry.ID) == "" || strings.TrimSpace(entry.SiteID) == "" {
		return nil, fmt.Errorf("java inspector history id and site_id are required")
	}
	if len(entry.Request) > 0 && !json.Valid(entry.Request) {
		return nil, fmt.Errorf("java inspector history request must be valid JSON")
	}
	if len(entry.Response) > 0 && !json.Valid(entry.Response) {
		return nil, fmt.Errorf("java inspector history response must be valid JSON")
	}
	if maxPerSite <= 0 || maxPerSite > MaxJavaInspectorHistoryLimit {
		maxPerSite = DefaultJavaInspectorHistoryLimit
	}
	if strings.TrimSpace(entry.CreatedAt) == "" {
		entry.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	entry.CreatedAt = normalizeSQLiteTimestamp(entry.CreatedAt)
	if strings.TrimSpace(entry.Status) == "" {
		if entry.ErrorCode != "" || entry.ErrorMessage != "" {
			entry.Status = "error"
		} else {
			entry.Status = "ok"
		}
	}
	cacheHitInt := 0
	if entry.CacheHit {
		cacheHitInt = 1
	}
	truncInt := 0
	if entry.Truncated {
		truncInt = 1
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO site_java_inspector_history
		 (id, site_id, created_at, panel, action, plugin_id, layer_id, plugin_ver,
		  run_id, status, target_summary, cache_hit, duration_ms, truncated,
		  truncated_reason, error_code, error_message, request_json, response_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.ID, entry.SiteID, entry.CreatedAt, entry.Panel, entry.Action,
		entry.PluginID, entry.LayerID, entry.PluginVer, entry.RunID, entry.Status,
		entry.TargetSummary, cacheHitInt, entry.DurationMS, truncInt,
		entry.TruncatedReason, entry.ErrorCode, entry.ErrorMessage,
		string(entry.Request), string(entry.Response),
	); err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM site_java_inspector_history
		 WHERE site_id = ?
		   AND id NOT IN (
		       SELECT id FROM site_java_inspector_history
		       WHERE site_id = ?
		       ORDER BY created_at DESC, id DESC
		       LIMIT ?
		   )`,
		entry.SiteID, entry.SiteID, maxPerSite,
	); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &entry, nil
}

func (s *Store) ListJavaInspectorHistory(ctx context.Context, siteID string, q JavaInspectorHistoryQuery) ([]JavaInspectorHistoryEntry, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = DefaultJavaInspectorHistoryLimit
	}
	if limit > MaxJavaInspectorHistoryLimit {
		limit = MaxJavaInspectorHistoryLimit
	}
	inc := strings.ToLower(strings.TrimSpace(q.IncludeResponse))
	if inc == "" {
		inc = "all"
	}
	panel := strings.ToLower(strings.TrimSpace(q.Panel))
	action := strings.ToLower(strings.TrimSpace(q.Action))
	entryID := strings.TrimSpace(q.EntryID)

	var conds []string
	args := []any{siteID}
	conds = append(conds, "site_id = ?")
	if entryID != "" {
		conds = append(conds, "id = ?")
		args = append(args, entryID)
	}
	if panel != "" {
		conds = append(conds, "panel = ?")
		args = append(args, panel)
	}
	if action != "" {
		conds = append(conds, "action = ?")
		args = append(args, action)
	}
	args = append(args, limit)
	// #nosec G201 -- WHERE clauses are static column checks with bound parameters.
	query := `SELECT id, site_id, created_at, panel, action, plugin_id, layer_id, plugin_ver,
		        run_id, status, target_summary, cache_hit, duration_ms, truncated,
		        truncated_reason, error_code, error_message, request_json, response_json
		 FROM site_java_inspector_history
		 WHERE ` + strings.Join(conds, " AND ") + `
		 ORDER BY created_at DESC, id DESC
		 LIMIT ?`

	rows, err := s.reader().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []JavaInspectorHistoryEntry{}
	idx := 0
	for rows.Next() {
		var (
			item        JavaInspectorHistoryEntry
			cacheHitInt int
			truncInt    int
			reqJSON     string
			respJSON    string
		)
		if err := rows.Scan(
			&item.ID, &item.SiteID, &item.CreatedAt, &item.Panel, &item.Action,
			&item.PluginID, &item.LayerID, &item.PluginVer, &item.RunID, &item.Status,
			&item.TargetSummary, &cacheHitInt, &item.DurationMS, &truncInt,
			&item.TruncatedReason, &item.ErrorCode, &item.ErrorMessage, &reqJSON, &respJSON,
		); err != nil {
			return nil, err
		}
		item.CacheHit = cacheHitInt != 0
		item.Truncated = truncInt != 0
		if reqJSON != "" {
			if !json.Valid([]byte(reqJSON)) {
				return nil, fmt.Errorf("invalid site_java_inspector_history request_json for %s", item.ID)
			}
			item.Request = json.RawMessage(reqJSON)
		}
		includeThisResp := entryID != "" || inc == "all" || (inc == "latest" && idx == 0)
		if includeThisResp && respJSON != "" {
			if !json.Valid([]byte(respJSON)) {
				return nil, fmt.Errorf("invalid site_java_inspector_history response_json for %s", item.ID)
			}
			item.Response = json.RawMessage(respJSON)
		}
		out = append(out, item)
		idx++
	}
	return out, rows.Err()
}

// ==================== Aggregated Cache Summary ====================

func (s *Store) GetSiteCacheSummary(ctx context.Context, siteID string) (*SiteCacheSummary, error) {
	summary := &SiteCacheSummary{SiteID: siteID}

	type countQuery struct {
		sql    string
		dest   *int
		tsDest *string
	}
	var (
		snapTS, dirTS, fileTS, xferTS, cmdTS, portTS, portCIDRTS, procTS, httpTS, javaContTS, dotNetContTS, javaExecTS, dotNetExecTS, javaInspTS, plugSnapTS, plugActTS string
		dbHistTS, dbSavedTS, dbExpTS                                                                                                                                    string
		plugSnapCount                                                                                                                                                   int
	)
	queries := []countQuery{
		{`SELECT COUNT(*), COALESCE(MAX(received_at), '') FROM snapshots WHERE site_id = ?`, &summary.Snapshots, &snapTS},
		{`SELECT COUNT(*), COALESCE(MAX(cached_at), '') FROM site_fs_dir_cache WHERE site_id = ?`, &summary.FSDirs, &dirTS},
		{`SELECT COUNT(DISTINCT path_key), COALESCE(MAX(cached_at), '') FROM site_fs_file_cache WHERE site_id = ?`, &summary.FSFiles, &fileTS},
		{`SELECT COUNT(*), COALESCE(MAX(updated_at), '') FROM site_file_transfers WHERE site_id = ?`, &summary.FSTransfers, &xferTS},
		{`SELECT COUNT(*), COALESCE(MAX(created_at), '') FROM cmd_exec_history WHERE site_id = ?`, &summary.CmdHistory, &cmdTS},
		{`SELECT COUNT(*), COALESCE(MAX(created_at), '') FROM site_port_scan_history WHERE site_id = ?`, &summary.PortScans, &portTS},
		{`SELECT COUNT(*), COALESCE(MAX(created_at), '') FROM site_port_scan_cidr_tasks WHERE site_id = ?`, &summary.PortScanCIDRTasks, &portCIDRTS},
		{`SELECT COUNT(*), COALESCE(MAX(created_at), '') FROM site_proc_net_history WHERE site_id = ?`, &summary.ProcNet, &procTS},
		{`SELECT COUNT(*), COALESCE(MAX(created_at), '') FROM http_repeater_history WHERE site_id = ?`, &summary.HTTPRepeater, &httpTS},
		{`SELECT COUNT(*), COALESCE(MAX(created_at), '') FROM site_java_container_history WHERE site_id = ?`, &summary.JavaContainer, &javaContTS},
		{`SELECT COUNT(*), COALESCE(MAX(created_at), '') FROM site_dotnet_container_history WHERE site_id = ?`, &summary.DotNetContainer, &dotNetContTS},
		{`SELECT COUNT(*), COALESCE(MAX(created_at), '') FROM site_java_exec_history WHERE site_id = ?`, &summary.JavaExec, &javaExecTS},
		{`SELECT COUNT(*), COALESCE(MAX(created_at), '') FROM site_dotnet_exec_history WHERE site_id = ?`, &summary.DotNetExec, &dotNetExecTS},
		{`SELECT COUNT(*), COALESCE(MAX(created_at), '') FROM site_java_inspector_history WHERE site_id = ?`, &summary.JavaInspector, &javaInspTS},
		{`SELECT COUNT(*), COALESCE(MAX(cached_at), '') FROM site_plugin_snapshots WHERE site_id = ?`, &plugSnapCount, &plugSnapTS},
		{`SELECT COUNT(*), COALESCE(MAX(created_at), '') FROM site_plugin_history WHERE site_id = ?`, &summary.PluginActions, &plugActTS},
		{`SELECT COUNT(*), COALESCE(MAX(executed_at), '') FROM database_query_history WHERE site_id = ?`, &summary.DatabaseHistory, &dbHistTS},
		{`SELECT COUNT(*), COALESCE(MAX(updated_at), '') FROM database_saved_queries WHERE site_id = ?`, &summary.DatabaseSavedQueries, &dbSavedTS},
		{`SELECT COUNT(*), COALESCE(MAX(updated_at), '') FROM database_export_jobs WHERE site_id = ?`, &summary.DatabaseExports, &dbExpTS},
	}

	for _, q := range queries {
		if err := s.reader().QueryRowContext(ctx, q.sql, siteID).Scan(q.dest, q.tsDest); err != nil {
			return nil, err
		}
	}
	summary.PluginsSnapshot = plugSnapCount > 0
	summary.TotalRecords = summary.Snapshots + summary.FSDirs + summary.FSFiles + summary.FSTransfers +
		summary.CmdHistory + summary.PortScans + summary.PortScanCIDRTasks + summary.ProcNet + summary.HTTPRepeater +
		summary.JavaContainer + summary.DotNetContainer + summary.JavaExec + summary.DotNetExec + summary.JavaInspector + plugSnapCount + summary.PluginActions +
		summary.DatabaseHistory + summary.DatabaseSavedQueries + summary.DatabaseExports

	for _, ts := range []string{snapTS, dirTS, fileTS, xferTS, cmdTS, portTS, portCIDRTS, procTS, httpTS, javaContTS, dotNetContTS, javaExecTS, dotNetExecTS, javaInspTS, plugSnapTS, plugActTS, dbHistTS, dbSavedTS, dbExpTS} {
		if ts != "" && ts > summary.LatestAt {
			summary.LatestAt = ts
		}
	}
	return summary, nil
}
