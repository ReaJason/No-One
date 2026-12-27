package dotnet

import (
	"context"
	"sync"
	"time"

	"noone/internal/app/hostdeps"
	"noone/internal/dotnetexec"
	"noone/internal/store"
)

const (
	dotNetExecArtifactTTL               = 1 * time.Hour
	maxDotNetExecArtifactsPerSite       = 16
	roslynPackEnvVar                    = "NOONE_DOTNET_ROSLYN_PACK"
	dotNetSnippetMaxInlineAssemblyBytes = 120 * 1024
	dotNetSnippetMaxDataBytes           = 160 * 1024
)

// Host defines the narrow control-plane dependencies required by the .NET execution domain.
type Host interface {
	hostdeps.CoreHost
	hostdeps.ActivityHost
	hostdeps.SessionHost
	InspectDotNetBundleList(ctx context.Context, actor hostdeps.Actor, siteID string) (*DotNetExecEnvelope, error)
	InspectDotNetInteropStatus(ctx context.Context, actor hostdeps.Actor, siteID string) (*DotNetExecEnvelope, error)
}

// Service owns .NET execution runtime state, artifact caching, and orchestration.
type Service struct {
	host      Host
	mu        sync.Mutex
	runtimes  map[string]*siteRuntime
	artifacts map[string]map[string]*CachedArtifact
}

// New constructs a new .NET execution domain service.
func New(host Host) *Service {
	return &Service{
		host:      host,
		runtimes:  make(map[string]*siteRuntime),
		artifacts: make(map[string]map[string]*CachedArtifact),
	}
}

// Close clears all cached runtime state and compiled artifacts.
func (s *Service) Close() {
	s.mu.Lock()
	clear(s.runtimes)
	clear(s.artifacts)
	s.mu.Unlock()
}

// CachedArtifact represents an in-memory compiled .NET assembly artifact.
type CachedArtifact struct {
	ID           string
	SiteID       string
	CreatedAt    time.Time
	ExpiresAt    time.Time
	AssemblyName string
	PrimaryType  string
	SHA256       string
	Bytes        []byte
}

type DotNetExecEnvelope struct {
	EntryID       string                       `json:"entry_id,omitempty"`
	Panel         string                       `json:"panel"`
	Action        string                       `json:"action"`
	Source        string                       `json:"source,omitempty"`
	PluginID      string                       `json:"plugin_id"`
	LayerID       string                       `json:"layer_id,omitempty"`
	PluginVer     string                       `json:"plugin_ver"`
	RunID         string                       `json:"run_id,omitempty"`
	HostID        string                       `json:"host_id,omitempty"`
	Status        string                       `json:"status"` // ok | error
	TargetSummary string                       `json:"target_summary,omitempty"`
	CacheHit      bool                         `json:"cache_hit"`
	DurationMS    int64                        `json:"duration_ms"`
	Truncated     bool                         `json:"truncated"`
	ErrorCode     string                       `json:"error_code,omitempty"`
	ErrorMessage  string                       `json:"error_message,omitempty"`
	Data          any                          `json:"data,omitempty"`
	Logs          []hostdeps.PluginRunLogEntry `json:"logs,omitempty"`
}

type DotNetExecConnectorPrimitives struct {
	HostCtx   bool `json:"host_ctx"`
	BlobStage bool `json:"blob_stage"`
	PluginPin bool `json:"plugin_pin"`
}

type DotNetExecCompilerStatus struct {
	Available       bool   `json:"available"`
	Engine          string `json:"engine"`
	Installed       bool   `json:"installed"`
	CompilerVersion string `json:"compiler_version,omitempty"`
	AssemblyCount   int    `json:"assembly_count,omitempty"`
	LoadedBytes     int64  `json:"loaded_bytes,omitempty"`
	PackAvailable   bool   `json:"pack_available,omitempty"`
	PackPath        string `json:"pack_path,omitempty"`
	PackSHA256      string `json:"pack_sha256,omitempty"`
	Reason          string `json:"reason,omitempty"`
}

type DotNetExecStatusData struct {
	SiteID               string                         `json:"site_id"`
	Runtime              string                         `json:"runtime"`
	RuntimeTier          string                         `json:"runtime_tier,omitempty"`
	RuntimeVersion       string                         `json:"runtime_version,omitempty"`
	HostTrack            string                         `json:"host_track,omitempty"`
	HostID               string                         `json:"host_id,omitempty"`
	OSName               string                         `json:"os_name,omitempty"`
	OSFamily             string                         `json:"os_family,omitempty"`
	OSArch               string                         `json:"os_arch,omitempty"`
	Bits                 string                         `json:"bits,omitempty"`
	LibcFamily           string                         `json:"libc_family,omitempty"`
	FullyTrusted         *bool                          `json:"fully_trusted,omitempty"`
	DynamicCodeSupported *bool                          `json:"dynamic_code_supported,omitempty"`
	DynamicCodeCompiled  *bool                          `json:"dynamic_code_compiled,omitempty"`
	CodeDomAvailable     *bool                          `json:"codedom_available,omitempty"`
	ShadowCopyEnabled    *bool                          `json:"shadow_copy_enabled,omitempty"`
	StagingDir           string                         `json:"staging_dir,omitempty"`
	StagingNoExec        string                         `json:"staging_noexec,omitempty"`
	ConnectorPrimitives  DotNetExecConnectorPrimitives  `json:"connector_primitives"`
	Compiler             DotNetExecCompilerStatus       `json:"compiler"`
	HelperAvailable      bool                           `json:"helper_available"`
	HelperPlatformID     string                         `json:"helper_platform_id,omitempty"`
	ActiveAssemblies     int                            `json:"active_assemblies,omitempty"`
	ActiveBundles        int                            `json:"active_bundles,omitempty"`
	ActiveInteropHandles int                            `json:"active_interop_handles,omitempty"`
	ActiveInteropLeases  int                            `json:"active_interop_leases,omitempty"`
	PinnedPlugins        []string                       `json:"pinned_plugins,omitempty"`
	SnapshotObservedAt   string                         `json:"snapshot_observed_at,omitempty"`
	SnapshotOmitted      bool                           `json:"snapshot_omitted,omitempty"`
	LiveProbed           bool                           `json:"live_probed,omitempty"`
	History              []store.DotNetExecHistoryEntry `json:"history,omitempty"`
	Warnings             []string                       `json:"warnings,omitempty"`
}

type DotNetAssemblyInspectInput struct {
	Action          string                 `json:"action"`
	AsmID           string                 `json:"asm_id,omitempty"`
	PayloadBase64   string                 `json:"payload_base64,omitempty"`
	PayloadHex      string                 `json:"payload_hex,omitempty"`
	ArtifactID      string                 `json:"artifact_id,omitempty"`
	Parent          *dotnetexec.ParentSpec `json:"parent,omitempty"`
	ParentKind      string                 `json:"parent_kind,omitempty"`
	ParentBundleID  string                 `json:"parent_bundle_id,omitempty"`
	ParentBundleIDs []string               `json:"parent_bundle_ids,omitempty"`
	Offset          int                    `json:"offset,omitempty"`
	Limit           int                    `json:"limit,omitempty"`
	Query           string                 `json:"query,omitempty"`
	IncludeMethods  *bool                  `json:"include_methods,omitempty"`
	Force           bool                   `json:"force,omitempty"`
}

type DotNetAssemblyInvokeInput struct {
	Action          string                 `json:"action"`
	AsmID           string                 `json:"asm_id,omitempty"`
	PayloadBase64   string                 `json:"payload_base64,omitempty"`
	PayloadHex      string                 `json:"payload_hex,omitempty"`
	ArtifactID      string                 `json:"artifact_id,omitempty"`
	TypeName        string                 `json:"type_name,omitempty"`
	Method          string                 `json:"method,omitempty"`
	Args            []string               `json:"args,omitempty"`
	Parent          *dotnetexec.ParentSpec `json:"parent,omitempty"`
	ParentKind      string                 `json:"parent_kind,omitempty"`
	ParentBundleID  string                 `json:"parent_bundle_id,omitempty"`
	ParentBundleIDs []string               `json:"parent_bundle_ids,omitempty"`
	CaptureConsole  *bool                  `json:"capture_console,omitempty"`
	TimeoutMS       uint32                 `json:"timeout_ms,omitempty"`
	Force           bool                   `json:"force,omitempty"`
}

type DotNetSnippetCompileInput struct {
	Mode                 string   `json:"mode"`
	Source               string   `json:"source,omitempty"`
	Body                 string   `json:"body,omitempty"`
	Imports              []string `json:"imports,omitempty"`
	References           []string `json:"references,omitempty"`
	IncludeAppReferences *bool    `json:"include_app_references,omitempty"`
	ClassName            string   `json:"class_name,omitempty"`
	TimeoutMS            uint32   `json:"timeout_ms,omitempty"`
}

type DotNetSnippetRunInput struct {
	Mode                 string            `json:"mode"`
	Source               string            `json:"source,omitempty"`
	Body                 string            `json:"body,omitempty"`
	Imports              []string          `json:"imports,omitempty"`
	References           []string          `json:"references,omitempty"`
	IncludeAppReferences *bool             `json:"include_app_references,omitempty"`
	ClassName            string            `json:"class_name,omitempty"`
	TimeoutMS            uint32            `json:"timeout_ms,omitempty"`
	Method               string            `json:"method,omitempty"`
	Args                 []string          `json:"args,omitempty"`
	Params               map[string]string `json:"params,omitempty"`
	AllowDefaultToString bool              `json:"allow_default_to_string,omitempty"`
	CaptureConsole       *bool             `json:"capture_console,omitempty"`
	ExecTimeoutMS        uint32            `json:"exec_timeout_ms,omitempty"`
}

type DotNetSnippetDiagnostic struct {
	Severity string `json:"severity"`
	ID       string `json:"id,omitempty"`
	Line     int    `json:"line"`
	UserLine int    `json:"user_line,omitempty"`
	Column   int    `json:"column"`
	Message  string `json:"message"`
}

type DotNetSnippetCompileData struct {
	Mode             string                    `json:"mode"`
	CompilerEngine   string                    `json:"compiler_engine"`
	ArtifactID       string                    `json:"artifact_id,omitempty"`
	AssemblyName     string                    `json:"assembly_name,omitempty"`
	PrimaryType      string                    `json:"primary_type,omitempty"`
	SizeBytes        int                       `json:"size_bytes,omitempty"`
	SHA256           string                    `json:"sha256,omitempty"`
	AssemblyBytesB64 string                    `json:"assembly_bytes_b64,omitempty"`
	BodyStartLine    int                       `json:"body_start_line,omitempty"`
	BodyLineCount    int                       `json:"body_line_count,omitempty"`
	GeneratedSource  string                    `json:"generated_source,omitempty"`
	Diagnostics      []DotNetSnippetDiagnostic `json:"diagnostics"`
	CompileMS        int64                     `json:"compile_ms"`
}

type DotNetSnippetRunData struct {
	Compile          DotNetSnippetCompileData `json:"compile"`
	TypeName         string                   `json:"type_name,omitempty"`
	Method           string                   `json:"method,omitempty"`
	TimedOut         bool                     `json:"timed_out"`
	Result           string                   `json:"result,omitempty"`
	ResultType       string                   `json:"result_type,omitempty"`
	BufferedOutput   string                   `json:"buffered_output,omitempty"`
	Stdout           string                   `json:"stdout,omitempty"`
	Stderr           string                   `json:"stderr,omitempty"`
	Truncated        bool                     `json:"truncated,omitempty"`
	ExceptionType    string                   `json:"exception_type,omitempty"`
	ExceptionMessage string                   `json:"exception_message,omitempty"`
	StackTrace       string                   `json:"stack_trace,omitempty"`
	ExecMS           int64                    `json:"exec_ms"`
}

type DotNetCompilerManageInput struct {
	Action     string `json:"action"`
	PackBase64 string `json:"pack_base64,omitempty"`
	PackPath   string `json:"pack_path,omitempty"`
	Force      bool   `json:"force,omitempty"`
}

type DotNetExecArtifactDownload struct {
	ArtifactID string `json:"artifact_id"`
	Filename   string `json:"filename"`
	SHA256     string `json:"sha256"`
	Bytes      []byte `json:"-"`
}
