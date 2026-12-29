package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"noone/internal/cmdexec"
)

type SiteDiagnosticsPreferences struct {
	ActiveTab *string `json:"active_tab,omitempty"`
}

type SiteFilesPreferences struct {
	TreeOpen        *bool   `json:"tree_open,omitempty"`
	SortBy          *string `json:"sort_by,omitempty"`
	Order           *string `json:"order,omitempty"`
	PageSize        *int    `json:"page_size,omitempty"`
	ReadMode        *string `json:"read_mode,omitempty"`
	BytesChunkLimit *int    `json:"bytes_chunk_limit,omitempty"`
	LinesChunkLimit *int    `json:"lines_chunk_limit,omitempty"`
}

type SiteTerminalPreferences struct {
	Shell           *string `json:"shell,omitempty"`
	ShellPath       *string `json:"shell_path,omitempty"`
	CommandTemplate *string `json:"command_template,omitempty"`
	Encoding        *string `json:"encoding,omitempty"`
	TimeoutMS       *int    `json:"timeout_ms,omitempty"`
	WrapLines       *bool   `json:"wrap_lines,omitempty"`
	Cwd             *string `json:"cwd,omitempty"`
}

type SitePortScanPreferences struct {
	TargetIP      *string `json:"target_ip,omitempty"`
	IncludeCommon *bool   `json:"include_common,omitempty"`
	PortsExpr     *string `json:"ports_expr,omitempty"`
	TimeoutMS     *int    `json:"timeout_ms,omitempty"`
	Concurrency   *int    `json:"concurrency,omitempty"`
}

type SiteProcNetPreferences struct {
	ViewLayout          *string `json:"view_layout,omitempty"`
	SplitRatio          *int    `json:"split_ratio,omitempty"`
	InspectorHeight     *int    `json:"inspector_height,omitempty"`
	ProcSortKey         *string `json:"proc_sort_key,omitempty"`
	ProcSortDir         *string `json:"proc_sort_dir,omitempty"`
	PortSortKey         *string `json:"port_sort_key,omitempty"`
	PortSortDir         *string `json:"port_sort_dir,omitempty"`
	OnlyWithPorts       *bool   `json:"only_with_ports,omitempty"`
	OnlyAnomalous       *bool   `json:"only_anomalous,omitempty"`
	PortStateFilter     *string `json:"port_state_filter,omitempty"`
	OnlyUnknownPidPorts *bool   `json:"only_unknown_pid_ports,omitempty"`
	CompareWithPrevious *bool   `json:"compare_with_previous,omitempty"`
	DiffOnlyChanges     *bool   `json:"diff_only_changes,omitempty"`
}

// SiteConnectionPreferences configures classified connection endpoints and
// upload payload splitting for one site. An empty URL list falls back to the
// site Endpoint (operation) or the operation URL list (upload).
type SiteConnectionPreferences struct {
	OperationURLs     []string `json:"operation_urls,omitempty"`
	UploadURLs        []string `json:"upload_urls,omitempty"`
	Strategy          string   `json:"strategy,omitempty"`
	PayloadSplitBytes int      `json:"payload_split_bytes,omitempty"`
}

const (
	SiteConnectionMaxURLs          = 16
	SiteConnectionMaxURLLength     = 2048
	SiteConnectionMinSplitBytes    = 1024
	SiteConnectionMaxSplitBytes    = 1024 * 1024
	SiteConnectionStrategyRandom   = "random"
	SiteConnectionStrategyRoundRob = "round_robin"
)

type SiteHTTPRepeaterPreferences struct {
	TimeoutMS       *int    `json:"timeout_ms,omitempty"`
	FollowRedirects *bool   `json:"follow_redirects,omitempty"`
	InsecureTLS     *bool   `json:"insecure_tls,omitempty"`
	HistoryOpen     *bool   `json:"history_open,omitempty"`
	ReqTab          *string `json:"req_tab,omitempty"`
	RespTab         *string `json:"resp_tab,omitempty"`
}

type SiteDatabaseConnContext struct {
	Database string `json:"database,omitempty"`
	Schema   string `json:"schema,omitempty"`
}

const maxDatabaseConnectionContexts = 128

type SiteDatabasePreferences struct {
	ActiveConnectionID *string                            `json:"active_connection_id,omitempty"`
	SelectedDatabase   *string                            `json:"selected_database,omitempty"`
	SelectedSchema     *string                            `json:"selected_schema,omitempty"`
	ConnectionContexts map[string]SiteDatabaseConnContext `json:"connection_contexts,omitempty"`
	SidebarOpen        *bool                              `json:"sidebar_open,omitempty"`
	SidebarWidth       *int                               `json:"sidebar_width,omitempty"`
	InspectorOpen      *bool                              `json:"inspector_open,omitempty"`
	InspectorWidth     *int                               `json:"inspector_width,omitempty"`
	QuerySplitRatio    *int                               `json:"query_split_ratio,omitempty"`
	EditorFontSize     *int                               `json:"editor_font_size,omitempty"`
	DefaultPageSize    *int                               `json:"default_page_size,omitempty"`
	ExportFormat       *string                            `json:"export_format,omitempty"`
}

type SiteWorkspacePreferences struct {
	SiteID       string                       `json:"site_id,omitempty"`
	Diagnostics  *SiteDiagnosticsPreferences  `json:"diagnostics,omitempty"`
	Files        *SiteFilesPreferences        `json:"files,omitempty"`
	Terminal     *SiteTerminalPreferences     `json:"terminal,omitempty"`
	PortScan     *SitePortScanPreferences     `json:"portscan,omitempty"`
	ProcNet      *SiteProcNetPreferences      `json:"procnet,omitempty"`
	HTTPRepeater *SiteHTTPRepeaterPreferences `json:"http_repeater,omitempty"`
	Database     *SiteDatabasePreferences     `json:"database,omitempty"`
	Connection   *SiteConnectionPreferences   `json:"connection,omitempty"`
	UpdatedAt    string                       `json:"updated_at,omitempty"`
}

type siteWorkspacePreferencesPayload struct {
	Diagnostics  *SiteDiagnosticsPreferences  `json:"diagnostics,omitempty"`
	Files        *SiteFilesPreferences        `json:"files,omitempty"`
	Terminal     *SiteTerminalPreferences     `json:"terminal,omitempty"`
	PortScan     *SitePortScanPreferences     `json:"portscan,omitempty"`
	ProcNet      *SiteProcNetPreferences      `json:"procnet,omitempty"`
	HTTPRepeater *SiteHTTPRepeaterPreferences `json:"http_repeater,omitempty"`
	Database     *SiteDatabasePreferences     `json:"database,omitempty"`
	Connection   *SiteConnectionPreferences   `json:"connection,omitempty"`
}

func validateEnum(field, val string, allowed ...string) error {
	if slices.Contains(allowed, val) {
		return nil
	}
	return fmt.Errorf("%s must be one of %s", field, strings.Join(allowed, ", "))
}

func validateIntEnum(field string, val int, allowed ...int) error {
	if slices.Contains(allowed, val) {
		return nil
	}
	return fmt.Errorf("%s has unsupported value %d", field, val)
}

func validateIntRange(field string, val, minVal, maxVal int) error {
	if val < minVal || val > maxVal {
		return fmt.Errorf("%s must be between %d and %d", field, minVal, maxVal)
	}
	return nil
}

func ValidateSiteWorkspacePreferencesPatch(patch SiteWorkspacePreferences) error {
	if patch.Diagnostics != nil {
		if err := validateDiagnosticsPreferences(patch.Diagnostics); err != nil {
			return err
		}
	}
	if patch.Files != nil {
		if err := validateFilesPreferences(patch.Files); err != nil {
			return err
		}
	}
	if patch.Terminal != nil {
		if err := validateTerminalPreferences(patch.Terminal); err != nil {
			return err
		}
	}
	if patch.PortScan != nil {
		if err := validatePortScanPreferences(patch.PortScan); err != nil {
			return err
		}
	}
	if patch.ProcNet != nil {
		if err := validateProcNetPreferences(patch.ProcNet); err != nil {
			return err
		}
	}
	if patch.HTTPRepeater != nil {
		if err := validateHTTPRepeaterPreferences(patch.HTTPRepeater); err != nil {
			return err
		}
	}
	if patch.Database != nil {
		if err := validateDatabasePreferences(patch.Database); err != nil {
			return err
		}
	}
	if patch.Connection != nil {
		if err := ValidateSiteConnectionPreferences(*patch.Connection); err != nil {
			return err
		}
	}
	return nil
}

func validateDiagnosticsPreferences(p *SiteDiagnosticsPreferences) error {
	if p.ActiveTab != nil {
		if err := validateEnum("diagnostics.active_tab", *p.ActiveTab, "props", "env", "caps", "linux_audit", "raw"); err != nil {
			return err
		}
	}
	return nil
}

func validateFilesPreferences(p *SiteFilesPreferences) error {
	if p.SortBy != nil {
		if err := validateEnum("files.sort_by", *p.SortBy, "name", "size", "mtime"); err != nil {
			return err
		}
	}
	if p.Order != nil {
		if err := validateEnum("files.order", *p.Order, "asc", "desc"); err != nil {
			return err
		}
	}
	if p.PageSize != nil {
		if err := validateIntEnum("files.page_size", *p.PageSize, 20, 50, 100, 200); err != nil {
			return err
		}
	}
	if p.ReadMode != nil {
		if err := validateEnum("files.read_mode", *p.ReadMode, "bytes", "lines"); err != nil {
			return err
		}
	}
	if p.BytesChunkLimit != nil {
		if err := validateIntEnum("files.bytes_chunk_limit", *p.BytesChunkLimit, 4096, 16384, 65536, 131072, 262144, 524288); err != nil {
			return err
		}
	}
	if p.LinesChunkLimit != nil {
		if err := validateIntEnum("files.lines_chunk_limit", *p.LinesChunkLimit, 100, 200, 500, 1000); err != nil {
			return err
		}
	}
	return nil
}

func validateTerminalPreferences(p *SiteTerminalPreferences) error {
	if p.Shell != nil {
		shell := strings.TrimSpace(*p.Shell)
		if err := validateEnum("terminal.shell", shell, "auto", "sh", "bash", "cmd", "powershell"); err != nil {
			// Absolute POSIX paths are accepted as a convenience alias; the
			// dedicated terminal.shell_path field is preferred by the UI.
			if pathErr := cmdexec.ValidateShellPath(shell); pathErr != nil {
				return err
			}
		}
	}
	if p.ShellPath != nil {
		if err := cmdexec.ValidateShellPath(*p.ShellPath); err != nil {
			return fmt.Errorf("terminal.shell_path: %w", err)
		}
	}
	if p.CommandTemplate != nil {
		if err := cmdexec.ValidateCommandTemplate(*p.CommandTemplate); err != nil {
			return fmt.Errorf("terminal.command_template: %w", err)
		}
	}
	if p.Encoding != nil {
		if err := validateEnum(
			"terminal.encoding",
			*p.Encoding,
			"auto", "utf-8", "utf-16le", "gbk", "gb18030", "big5", "shift_jis", "euc-kr", "windows-1252",
		); err != nil {
			return err
		}
	}
	if p.TimeoutMS != nil {
		if err := validateIntEnum("terminal.timeout_ms", *p.TimeoutMS, 5000, 10000, 25000, 60000); err != nil {
			return err
		}
	}
	if p.Cwd != nil && len(*p.Cwd) > 4096 {
		return fmt.Errorf("terminal.cwd exceeds maximum length")
	}
	return nil
}

func validatePortScanPreferences(p *SitePortScanPreferences) error {
	if p.TargetIP != nil && len(*p.TargetIP) > 256 {
		return fmt.Errorf("portscan.target_ip exceeds maximum length")
	}
	if p.PortsExpr != nil && len(*p.PortsExpr) > 4096 {
		return fmt.Errorf("portscan.ports_expr exceeds maximum length")
	}
	if p.TimeoutMS != nil {
		if err := validateIntRange("portscan.timeout_ms", *p.TimeoutMS, 100, 5000); err != nil {
			return err
		}
	}
	if p.Concurrency != nil {
		if err := validateIntRange("portscan.concurrency", *p.Concurrency, 1, 128); err != nil {
			return err
		}
	}
	return nil
}

func validateProcNetPreferences(p *SiteProcNetPreferences) error {
	if p.ViewLayout != nil {
		if err := validateEnum("procnet.view_layout", *p.ViewLayout, "split", "proc", "port"); err != nil {
			return err
		}
	}
	if p.SplitRatio != nil {
		if err := validateIntRange("procnet.split_ratio", *p.SplitRatio, 25, 75); err != nil {
			return err
		}
	}
	if p.InspectorHeight != nil {
		if err := validateIntRange("procnet.inspector_height", *p.InspectorHeight, 120, 600); err != nil {
			return err
		}
	}
	if p.ProcSortKey != nil {
		if err := validateEnum("procnet.proc_sort_key", *p.ProcSortKey, "risk", "pid", "name", "user", "ports"); err != nil {
			return err
		}
	}
	if p.ProcSortDir != nil {
		if err := validateEnum("procnet.proc_sort_dir", *p.ProcSortDir, "asc", "desc"); err != nil {
			return err
		}
	}
	if p.PortSortKey != nil {
		if err := validateEnum("procnet.port_sort_key", *p.PortSortKey, "default", "protocol", "local", "remote", "state", "pid"); err != nil {
			return err
		}
	}
	if p.PortSortDir != nil {
		if err := validateEnum("procnet.port_sort_dir", *p.PortSortDir, "asc", "desc"); err != nil {
			return err
		}
	}
	if p.PortStateFilter != nil {
		if err := validateEnum("procnet.port_state_filter", *p.PortStateFilter, "all", "LISTEN", "ESTABLISHED"); err != nil {
			return err
		}
	}
	return nil
}

func validateHTTPRepeaterPreferences(p *SiteHTTPRepeaterPreferences) error {
	if p.TimeoutMS != nil {
		if err := validateIntRange("http_repeater.timeout_ms", *p.TimeoutMS, 500, 25000); err != nil {
			return err
		}
	}
	if p.ReqTab != nil {
		if err := validateEnum("http_repeater.req_tab", *p.ReqTab, "params", "headers", "body", "auth", "raw"); err != nil {
			return err
		}
	}
	if p.RespTab != nil {
		if err := validateEnum("http_repeater.resp_tab", *p.RespTab, "body", "headers", "raw"); err != nil {
			return err
		}
	}
	return nil
}

func validateDatabasePreferences(p *SiteDatabasePreferences) error {
	if p.ActiveConnectionID != nil && len(*p.ActiveConnectionID) > 128 {
		return fmt.Errorf("database.active_connection_id exceeds maximum length")
	}
	if p.SelectedDatabase != nil && len(*p.SelectedDatabase) > 256 {
		return fmt.Errorf("database.selected_database exceeds maximum length")
	}
	if p.SelectedSchema != nil && len(*p.SelectedSchema) > 256 {
		return fmt.Errorf("database.selected_schema exceeds maximum length")
	}
	if len(p.ConnectionContexts) > maxDatabaseConnectionContexts {
		return fmt.Errorf("database.connection_contexts exceeds maximum entries (%d)", maxDatabaseConnectionContexts)
	}
	for connID, connCtx := range p.ConnectionContexts {
		trimmedID := strings.TrimSpace(connID)
		if trimmedID == "" || len(trimmedID) > 128 {
			return fmt.Errorf("database.connection_contexts key must be 1..128 characters")
		}
		if len(connCtx.Database) > 256 {
			return fmt.Errorf("database.connection_contexts[%s].database exceeds maximum length", trimmedID)
		}
		if len(connCtx.Schema) > 256 {
			return fmt.Errorf("database.connection_contexts[%s].schema exceeds maximum length", trimmedID)
		}
	}
	if p.SidebarWidth != nil {
		if err := validateIntRange("database.sidebar_width", *p.SidebarWidth, 160, 600); err != nil {
			return err
		}
	}
	if p.InspectorWidth != nil {
		if err := validateIntRange("database.inspector_width", *p.InspectorWidth, 200, 720); err != nil {
			return err
		}
	}
	if p.QuerySplitRatio != nil {
		if err := validateIntRange("database.query_split_ratio", *p.QuerySplitRatio, 20, 80); err != nil {
			return err
		}
	}
	if p.EditorFontSize != nil {
		if err := validateIntRange("database.editor_font_size", *p.EditorFontSize, 11, 24); err != nil {
			return err
		}
	}
	if p.DefaultPageSize != nil {
		if err := validateIntEnum("database.default_page_size", *p.DefaultPageSize, 50, 100, 200, 500, 1000); err != nil {
			return err
		}
	}
	if p.ExportFormat != nil {
		if err := validateEnum("database.export_format", *p.ExportFormat, "csv", "json", "jsonl", "sql", "ddl"); err != nil {
			return err
		}
	}
	return nil
}

func cloneStringPtr(v *string) *string {
	if v == nil {
		return nil
	}
	c := *v
	return &c
}

func cloneBoolPtr(v *bool) *bool {
	if v == nil {
		return nil
	}
	c := *v
	return &c
}

func cloneIntPtr(v *int) *int {
	if v == nil {
		return nil
	}
	c := *v
	return &c
}

func mergeSiteWorkspacePreferencesPayload(dst *siteWorkspacePreferencesPayload, patch SiteWorkspacePreferences) {
	if patch.Connection != nil {
		copied := *patch.Connection
		copied.OperationURLs = append([]string(nil), patch.Connection.OperationURLs...)
		copied.UploadURLs = append([]string(nil), patch.Connection.UploadURLs...)
		dst.Connection = &copied
	}
	if patch.Diagnostics != nil {
		if dst.Diagnostics == nil {
			dst.Diagnostics = &SiteDiagnosticsPreferences{}
		}
		if patch.Diagnostics.ActiveTab != nil {
			dst.Diagnostics.ActiveTab = cloneStringPtr(patch.Diagnostics.ActiveTab)
		}
	}
	if patch.Files != nil {
		if dst.Files == nil {
			dst.Files = &SiteFilesPreferences{}
		}
		if patch.Files.TreeOpen != nil {
			dst.Files.TreeOpen = cloneBoolPtr(patch.Files.TreeOpen)
		}
		if patch.Files.SortBy != nil {
			dst.Files.SortBy = cloneStringPtr(patch.Files.SortBy)
		}
		if patch.Files.Order != nil {
			dst.Files.Order = cloneStringPtr(patch.Files.Order)
		}
		if patch.Files.PageSize != nil {
			dst.Files.PageSize = cloneIntPtr(patch.Files.PageSize)
		}
		if patch.Files.ReadMode != nil {
			dst.Files.ReadMode = cloneStringPtr(patch.Files.ReadMode)
		}
		if patch.Files.BytesChunkLimit != nil {
			dst.Files.BytesChunkLimit = cloneIntPtr(patch.Files.BytesChunkLimit)
		}
		if patch.Files.LinesChunkLimit != nil {
			dst.Files.LinesChunkLimit = cloneIntPtr(patch.Files.LinesChunkLimit)
		}
	}
	if patch.Terminal != nil {
		if dst.Terminal == nil {
			dst.Terminal = &SiteTerminalPreferences{}
		}
		if patch.Terminal.Shell != nil {
			dst.Terminal.Shell = cloneStringPtr(patch.Terminal.Shell)
		}
		if patch.Terminal.ShellPath != nil {
			dst.Terminal.ShellPath = cloneStringPtr(patch.Terminal.ShellPath)
		}
		if patch.Terminal.CommandTemplate != nil {
			dst.Terminal.CommandTemplate = cloneStringPtr(patch.Terminal.CommandTemplate)
		}
		if patch.Terminal.Encoding != nil {
			dst.Terminal.Encoding = cloneStringPtr(patch.Terminal.Encoding)
		}
		if patch.Terminal.TimeoutMS != nil {
			dst.Terminal.TimeoutMS = cloneIntPtr(patch.Terminal.TimeoutMS)
		}
		if patch.Terminal.WrapLines != nil {
			dst.Terminal.WrapLines = cloneBoolPtr(patch.Terminal.WrapLines)
		}
		if patch.Terminal.Cwd != nil {
			dst.Terminal.Cwd = cloneStringPtr(patch.Terminal.Cwd)
		}
	}
	if patch.PortScan != nil {
		if dst.PortScan == nil {
			dst.PortScan = &SitePortScanPreferences{}
		}
		if patch.PortScan.TargetIP != nil {
			dst.PortScan.TargetIP = cloneStringPtr(patch.PortScan.TargetIP)
		}
		if patch.PortScan.IncludeCommon != nil {
			dst.PortScan.IncludeCommon = cloneBoolPtr(patch.PortScan.IncludeCommon)
		}
		if patch.PortScan.PortsExpr != nil {
			dst.PortScan.PortsExpr = cloneStringPtr(patch.PortScan.PortsExpr)
		}
		if patch.PortScan.TimeoutMS != nil {
			dst.PortScan.TimeoutMS = cloneIntPtr(patch.PortScan.TimeoutMS)
		}
		if patch.PortScan.Concurrency != nil {
			dst.PortScan.Concurrency = cloneIntPtr(patch.PortScan.Concurrency)
		}
	}
	if patch.ProcNet != nil {
		if dst.ProcNet == nil {
			dst.ProcNet = &SiteProcNetPreferences{}
		}
		if patch.ProcNet.ViewLayout != nil {
			dst.ProcNet.ViewLayout = cloneStringPtr(patch.ProcNet.ViewLayout)
		}
		if patch.ProcNet.SplitRatio != nil {
			dst.ProcNet.SplitRatio = cloneIntPtr(patch.ProcNet.SplitRatio)
		}
		if patch.ProcNet.InspectorHeight != nil {
			dst.ProcNet.InspectorHeight = cloneIntPtr(patch.ProcNet.InspectorHeight)
		}
		if patch.ProcNet.ProcSortKey != nil {
			dst.ProcNet.ProcSortKey = cloneStringPtr(patch.ProcNet.ProcSortKey)
		}
		if patch.ProcNet.ProcSortDir != nil {
			dst.ProcNet.ProcSortDir = cloneStringPtr(patch.ProcNet.ProcSortDir)
		}
		if patch.ProcNet.PortSortKey != nil {
			dst.ProcNet.PortSortKey = cloneStringPtr(patch.ProcNet.PortSortKey)
		}
		if patch.ProcNet.PortSortDir != nil {
			dst.ProcNet.PortSortDir = cloneStringPtr(patch.ProcNet.PortSortDir)
		}
		if patch.ProcNet.OnlyWithPorts != nil {
			dst.ProcNet.OnlyWithPorts = cloneBoolPtr(patch.ProcNet.OnlyWithPorts)
		}
		if patch.ProcNet.OnlyAnomalous != nil {
			dst.ProcNet.OnlyAnomalous = cloneBoolPtr(patch.ProcNet.OnlyAnomalous)
		}
		if patch.ProcNet.PortStateFilter != nil {
			dst.ProcNet.PortStateFilter = cloneStringPtr(patch.ProcNet.PortStateFilter)
		}
		if patch.ProcNet.OnlyUnknownPidPorts != nil {
			dst.ProcNet.OnlyUnknownPidPorts = cloneBoolPtr(patch.ProcNet.OnlyUnknownPidPorts)
		}
		if patch.ProcNet.CompareWithPrevious != nil {
			dst.ProcNet.CompareWithPrevious = cloneBoolPtr(patch.ProcNet.CompareWithPrevious)
		}
		if patch.ProcNet.DiffOnlyChanges != nil {
			dst.ProcNet.DiffOnlyChanges = cloneBoolPtr(patch.ProcNet.DiffOnlyChanges)
		}
	}
	if patch.HTTPRepeater != nil {
		if dst.HTTPRepeater == nil {
			dst.HTTPRepeater = &SiteHTTPRepeaterPreferences{}
		}
		if patch.HTTPRepeater.TimeoutMS != nil {
			dst.HTTPRepeater.TimeoutMS = cloneIntPtr(patch.HTTPRepeater.TimeoutMS)
		}
		if patch.HTTPRepeater.FollowRedirects != nil {
			dst.HTTPRepeater.FollowRedirects = cloneBoolPtr(patch.HTTPRepeater.FollowRedirects)
		}
		if patch.HTTPRepeater.InsecureTLS != nil {
			dst.HTTPRepeater.InsecureTLS = cloneBoolPtr(patch.HTTPRepeater.InsecureTLS)
		}
		if patch.HTTPRepeater.HistoryOpen != nil {
			dst.HTTPRepeater.HistoryOpen = cloneBoolPtr(patch.HTTPRepeater.HistoryOpen)
		}
		if patch.HTTPRepeater.ReqTab != nil {
			dst.HTTPRepeater.ReqTab = cloneStringPtr(patch.HTTPRepeater.ReqTab)
		}
		if patch.HTTPRepeater.RespTab != nil {
			dst.HTTPRepeater.RespTab = cloneStringPtr(patch.HTTPRepeater.RespTab)
		}
	}
	if patch.Database != nil {
		if dst.Database == nil {
			dst.Database = &SiteDatabasePreferences{}
		}
		if patch.Database.ActiveConnectionID != nil {
			dst.Database.ActiveConnectionID = cloneStringPtr(patch.Database.ActiveConnectionID)
		}
		if patch.Database.SelectedDatabase != nil {
			dst.Database.SelectedDatabase = cloneStringPtr(patch.Database.SelectedDatabase)
		}
		if patch.Database.SelectedSchema != nil {
			dst.Database.SelectedSchema = cloneStringPtr(patch.Database.SelectedSchema)
		}
		if patch.Database.ConnectionContexts != nil {
			if dst.Database.ConnectionContexts == nil {
				dst.Database.ConnectionContexts = make(map[string]SiteDatabaseConnContext, len(patch.Database.ConnectionContexts))
			}
			for rawID, rawCtx := range patch.Database.ConnectionContexts {
				connID := strings.TrimSpace(rawID)
				if connID == "" {
					continue
				}
				norm := SiteDatabaseConnContext{
					Database: strings.TrimSpace(rawCtx.Database),
					Schema:   strings.TrimSpace(rawCtx.Schema),
				}
				if norm.Database == "" && norm.Schema == "" {
					delete(dst.Database.ConnectionContexts, connID)
					continue
				}
				dst.Database.ConnectionContexts[connID] = norm
			}
			if len(dst.Database.ConnectionContexts) == 0 {
				dst.Database.ConnectionContexts = nil
			}
		}
		if patch.Database.SidebarOpen != nil {
			dst.Database.SidebarOpen = cloneBoolPtr(patch.Database.SidebarOpen)
		}
		if patch.Database.SidebarWidth != nil {
			dst.Database.SidebarWidth = cloneIntPtr(patch.Database.SidebarWidth)
		}
		if patch.Database.InspectorOpen != nil {
			dst.Database.InspectorOpen = cloneBoolPtr(patch.Database.InspectorOpen)
		}
		if patch.Database.InspectorWidth != nil {
			dst.Database.InspectorWidth = cloneIntPtr(patch.Database.InspectorWidth)
		}
		if patch.Database.QuerySplitRatio != nil {
			dst.Database.QuerySplitRatio = cloneIntPtr(patch.Database.QuerySplitRatio)
		}
		if patch.Database.EditorFontSize != nil {
			dst.Database.EditorFontSize = cloneIntPtr(patch.Database.EditorFontSize)
		}
		if patch.Database.DefaultPageSize != nil {
			dst.Database.DefaultPageSize = cloneIntPtr(patch.Database.DefaultPageSize)
		}
		if patch.Database.ExportFormat != nil {
			dst.Database.ExportFormat = cloneStringPtr(patch.Database.ExportFormat)
		}
	}
}

func (s *Store) GetSiteWorkspacePreferences(ctx context.Context, siteID string) (*SiteWorkspacePreferences, error) {
	if strings.TrimSpace(siteID) == "" {
		return nil, fmt.Errorf("site workspace preferences site_id is required")
	}
	row := s.reader().QueryRowContext(
		ctx,
		`SELECT preferences_json, updated_at FROM site_workspace_preferences WHERE site_id = ?`,
		siteID,
	)
	var rawJSON, updatedAt string
	if err := row.Scan(&rawJSON, &updatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return &SiteWorkspacePreferences{SiteID: siteID}, nil
		}
		return nil, err
	}
	var payload siteWorkspacePreferencesPayload
	if strings.TrimSpace(rawJSON) != "" {
		if err := json.Unmarshal([]byte(rawJSON), &payload); err != nil {
			return nil, fmt.Errorf("decode site workspace preferences for %s: %w", siteID, err)
		}
	}
	return &SiteWorkspacePreferences{
		SiteID:       siteID,
		Diagnostics:  payload.Diagnostics,
		Files:        payload.Files,
		Terminal:     payload.Terminal,
		PortScan:     payload.PortScan,
		ProcNet:      payload.ProcNet,
		HTTPRepeater: payload.HTTPRepeater,
		Database:     payload.Database,
		Connection:   payload.Connection,
		UpdatedAt:    updatedAt,
	}, nil
}

// ListAllSiteConnectionPreferences loads the connection preferences block for
// every site in a single query. Rows with missing, empty, or malformed
// preferences_json are skipped so callers fall back to an empty
// SiteConnectionPreferences without aborting the batch load.
func (s *Store) ListAllSiteConnectionPreferences(ctx context.Context) (map[string]SiteConnectionPreferences, error) {
	rows, err := s.reader().QueryContext(
		ctx,
		`SELECT site_id, preferences_json FROM site_workspace_preferences`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make(map[string]SiteConnectionPreferences)
	for rows.Next() {
		var siteID, rawJSON string
		if err := rows.Scan(&siteID, &rawJSON); err != nil {
			return nil, err
		}
		if strings.TrimSpace(rawJSON) == "" {
			continue
		}
		var payload struct {
			Connection *SiteConnectionPreferences `json:"connection,omitempty"`
		}
		if err := json.Unmarshal([]byte(rawJSON), &payload); err != nil {
			continue
		}
		if payload.Connection != nil {
			result[siteID] = *payload.Connection
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Store) PatchSiteWorkspacePreferences(
	ctx context.Context,
	siteID string,
	patch SiteWorkspacePreferences,
) (*SiteWorkspacePreferences, error) {
	if strings.TrimSpace(siteID) == "" {
		return nil, fmt.Errorf("site workspace preferences site_id is required")
	}
	if err := ValidateSiteWorkspacePreferencesPatch(patch); err != nil {
		return nil, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = tx.Rollback()
	}()

	var existingJSON string
	err = tx.QueryRowContext(
		ctx,
		`SELECT preferences_json FROM site_workspace_preferences WHERE site_id = ?`,
		siteID,
	).Scan(&existingJSON)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}

	var payload siteWorkspacePreferencesPayload
	if strings.TrimSpace(existingJSON) != "" {
		if err := json.Unmarshal([]byte(existingJSON), &payload); err != nil {
			return nil, fmt.Errorf("decode site workspace preferences for %s: %w", siteID, err)
		}
	}

	mergeSiteWorkspacePreferencesPayload(&payload, patch)
	if payload.Database != nil && len(payload.Database.ConnectionContexts) > maxDatabaseConnectionContexts {
		return nil, fmt.Errorf("database.connection_contexts exceeds maximum entries (%d)", maxDatabaseConnectionContexts)
	}

	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("encode site workspace preferences for %s: %w", siteID, err)
	}
	updatedAt := normalizeSQLiteTimestamp(time.Now().UTC().Format(time.RFC3339Nano))

	_, err = tx.ExecContext(
		ctx,
		`INSERT INTO site_workspace_preferences (site_id, preferences_json, updated_at)
		 VALUES (?, ?, ?)
		 ON CONFLICT(site_id) DO UPDATE SET
		   preferences_json = excluded.preferences_json,
		   updated_at = excluded.updated_at`,
		siteID, string(encoded), updatedAt,
	)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}

	return &SiteWorkspacePreferences{
		SiteID:       siteID,
		Diagnostics:  payload.Diagnostics,
		Files:        payload.Files,
		Terminal:     payload.Terminal,
		PortScan:     payload.PortScan,
		ProcNet:      payload.ProcNet,
		HTTPRepeater: payload.HTTPRepeater,
		Database:     payload.Database,
		Connection:   payload.Connection,
		UpdatedAt:    updatedAt,
	}, nil
}

// ValidateSiteConnectionPreferences checks classified connection endpoints and
// upload payload splitting bounds before persisting the preference block.
func ValidateSiteConnectionPreferences(p SiteConnectionPreferences) error {
	if err := validateConnectionURLs("connection.operation_urls", p.OperationURLs); err != nil {
		return err
	}
	if err := validateConnectionURLs("connection.upload_urls", p.UploadURLs); err != nil {
		return err
	}
	switch p.Strategy {
	case "", SiteConnectionStrategyRandom, SiteConnectionStrategyRoundRob:
	default:
		return fmt.Errorf("connection.strategy must be %q or %q", SiteConnectionStrategyRandom, SiteConnectionStrategyRoundRob)
	}
	if p.PayloadSplitBytes != 0 && (p.PayloadSplitBytes < SiteConnectionMinSplitBytes || p.PayloadSplitBytes > SiteConnectionMaxSplitBytes) {
		return fmt.Errorf("connection.payload_split_bytes must be 0 or between %d and %d", SiteConnectionMinSplitBytes, SiteConnectionMaxSplitBytes)
	}
	return nil
}

func urlSchemeFamily(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https":
		return "http"
	case "ws", "wss":
		return "ws"
	case "dubbo":
		return "dubbo"
	default:
		return ""
	}
}

// ValidateSiteConnectionPreferencesForEndpoint verifies that configured URL
// pools belong to the same scheme family as the site's primary endpoint.
func ValidateSiteConnectionPreferencesForEndpoint(p SiteConnectionPreferences, primaryEndpoint string) error {
	if err := ValidateSiteConnectionPreferences(p); err != nil {
		return err
	}
	baseFamily := urlSchemeFamily(primaryEndpoint)
	if baseFamily == "" {
		return nil
	}
	for _, group := range []struct {
		field string
		urls  []string
	}{
		{"connection.operation_urls", p.OperationURLs},
		{"connection.upload_urls", p.UploadURLs},
	} {
		for index, raw := range group.urls {
			if urlSchemeFamily(raw) != baseFamily {
				return fmt.Errorf("%s[%d] scheme family must match site endpoint (%s)", group.field, index, baseFamily)
			}
		}
	}
	return nil
}

func validateConnectionURLs(field string, urls []string) error {
	if len(urls) > SiteConnectionMaxURLs {
		return fmt.Errorf("%s allows at most %d URLs", field, SiteConnectionMaxURLs)
	}
	seen := make(map[string]struct{}, len(urls))
	poolFamily := ""
	for index, raw := range urls {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return fmt.Errorf("%s[%d] must not be empty", field, index)
		}
		if len(trimmed) > SiteConnectionMaxURLLength {
			return fmt.Errorf("%s[%d] exceeds %d bytes", field, index, SiteConnectionMaxURLLength)
		}
		parsed, err := url.Parse(trimmed)
		if err != nil {
			return fmt.Errorf("%s[%d] is not a valid URL", field, index)
		}
		scheme := strings.ToLower(parsed.Scheme)
		if scheme != "http" && scheme != "https" && scheme != "ws" && scheme != "wss" && scheme != "dubbo" {
			return fmt.Errorf("%s[%d] must use http, https, ws, wss or dubbo", field, index)
		}
		itemFamily := "http"
		switch scheme {
		case "ws", "wss":
			itemFamily = "ws"
		case "dubbo":
			itemFamily = "dubbo"
		}
		if poolFamily == "" {
			poolFamily = itemFamily
		} else if poolFamily != itemFamily {
			return fmt.Errorf("%s[%d] must not mix URL scheme families in the same pool", field, index)
		}
		if parsed.Host == "" || parsed.Hostname() == "" {
			return fmt.Errorf("%s[%d] must include a host", field, index)
		}
		if parsed.User != nil {
			return fmt.Errorf("%s[%d] must not embed credentials", field, index)
		}
		if parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
			return fmt.Errorf("%s[%d] must not include query parameters or fragments", field, index)
		}
		if scheme == "dubbo" {
			portText := parsed.Port()
			if portText == "" {
				return fmt.Errorf("%s[%d] must include an explicit port", field, index)
			}
			port, parseErr := strconv.Atoi(portText)
			if parseErr != nil || port < 1 || port > 65535 {
				return fmt.Errorf("%s[%d] port must be between 1 and 65535", field, index)
			}
			if parsed.Path != "" && parsed.Path != "/" {
				return fmt.Errorf("%s[%d] must not include a path", field, index)
			}
		}
		if _, dup := seen[trimmed]; dup {
			return fmt.Errorf("%s[%d] duplicates an earlier URL", field, index)
		}
		seen[trimmed] = struct{}{}
	}
	return nil
}
