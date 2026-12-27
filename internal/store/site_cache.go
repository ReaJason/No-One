package store

import (
	"context"
	"encoding/json"
	"strings"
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
