package app

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"noone/internal/assets"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/session"
	"noone/internal/diag"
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

type DotNetExecEnvelope struct {
	EntryID       string              `json:"entry_id,omitempty"`
	Panel         string              `json:"panel"`
	Action        string              `json:"action"`
	Source        string              `json:"source,omitempty"`
	PluginID      string              `json:"plugin_id"`
	LayerID       string              `json:"layer_id,omitempty"`
	PluginVer     string              `json:"plugin_ver"`
	RunID         string              `json:"run_id,omitempty"`
	HostID        string              `json:"host_id,omitempty"`
	Status        string              `json:"status"` // ok | error
	TargetSummary string              `json:"target_summary,omitempty"`
	CacheHit      bool                `json:"cache_hit"`
	DurationMS    int64               `json:"duration_ms"`
	Truncated     bool                `json:"truncated"`
	ErrorCode     string              `json:"error_code,omitempty"`
	ErrorMessage  string              `json:"error_message,omitempty"`
	Data          any                 `json:"data,omitempty"`
	Logs          []PluginRunLogEntry `json:"logs,omitempty"`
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

func dotNetExecActorSource(actor Actor, mcpName string) string {
	if actor.Type == "mcp" {
		return mcpName
	}
	return "dotnet_exec"
}

func activityDecisionForExecCode(errCode string) string {
	switch strings.TrimSpace(errCode) {
	case "path_not_allowed", "authorization_required":
		return "deny"
	default:
		return "allow"
	}
}

func normalizeNTLVByteMap(raw map[string]any) map[string]any {
	if raw == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		if b, ok := v.([]byte); ok {
			out[k] = string(b)
		} else {
			out[k] = v
		}
	}
	return out
}

func applyDotNetAllowedRootsArg(args map[string]any, allowedRoots []string) {
	if len(allowedRoots) > 0 && args != nil {
		args["allowed_roots"] = strings.Join(allowedRoots, "\n")
	}
}

func blobChunkCount(sizeBytes int) int {
	if sizeBytes <= 0 {
		return 0
	}
	return (sizeBytes + session.DefaultBlobChunkBytes - 1) / session.DefaultBlobChunkBytes
}

func (s *Service) hasActiveMCPScope(ctx context.Context, siteID, scope string) bool {
	scopes, _, _, expired := s.EffectiveSitePluginPermission(ctx, siteID)
	return !expired && slices.Contains(scopes, scope)
}

func randomDotNetToken(prefix string) string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%s%d", prefix, time.Now().UnixNano())
	}
	return prefix + hex.EncodeToString(b[:])
}

func (s *Service) logDotNetExecDeny(ctx context.Context, actor Actor, actName, siteID, target string, authScope *store.ActivityAuthScope, summary string, err error) {
	s.logActivityWithDetails(ctx, actor, actName, siteID, target, "deny", errorCodeOf(err), &store.ActivityDetails{
		Summary:   summary,
		AuthScope: authScope,
		Result:    errorResultDetails(err),
	})
}

func (s *Service) ensureDotNetSite(ctx context.Context, siteID string) (*store.Site, error) {
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(site.Runtime, "dotnet") {
		return nil, dotnetexec.NewError("unsupported_runtime", fmt.Sprintf("dotnet_exec is only available for dotnet sites (got %q)", site.Runtime))
	}
	return site, nil
}

func (s *Service) getOrCreateDotNetRuntimeLocked(siteID string) *dotNetExecSiteRuntime {
	if s.dotNetExecRuntimes == nil {
		s.dotNetExecRuntimes = make(map[string]*dotNetExecSiteRuntime)
	}
	rt := s.dotNetExecRuntimes[siteID]
	if rt == nil {
		rt = &dotNetExecSiteRuntime{
			pinnedPlugins: make(map[string]bool),
			loadedBundles: make(map[string]bool),
		}
		s.dotNetExecRuntimes[siteID] = rt
	}
	return rt
}

func (s *Service) resetDotNetRuntimeStateLocked(siteID string, rt *dotNetExecSiteRuntime) {
	rt.roslynInstalled = false
	rt.pinnedPlugins = make(map[string]bool)
	rt.loadedBundles = make(map[string]bool)
	rt.activeAssemblies = 0
	rt.activeInteropHndls = 0
	rt.activeInteropLease = 0
	if s.dotNetExecArtifacts != nil {
		delete(s.dotNetExecArtifacts, siteID)
	}
}

func (s *Service) resetDotNetSiteRuntimeOnHostOrBootChange(siteID, hostID, bootInstanceID string) {
	hostID = strings.TrimSpace(hostID)
	bootInstanceID = strings.TrimSpace(bootInstanceID)
	if hostID == "" && bootInstanceID == "" {
		return
	}
	s.dotNetExecMu.Lock()
	defer s.dotNetExecMu.Unlock()
	rt := s.getOrCreateDotNetRuntimeLocked(siteID)
	hostChanged := hostID != "" && rt.hostID != "" && rt.hostID != hostID
	bootChanged := bootInstanceID != "" && rt.bootInstanceID != "" && rt.bootInstanceID != bootInstanceID
	if hostChanged || bootChanged {
		s.resetDotNetRuntimeStateLocked(siteID, rt)
		if bootChanged && hostID == "" {
			rt.hostID = ""
		}
	}
	if hostID != "" {
		rt.hostID = hostID
	}
	if bootInstanceID != "" {
		rt.bootInstanceID = bootInstanceID
	}
}

func dotNetRuntimeTierName(tier uint8) string {
	switch tier {
	case handshake.RuntimeTierNet35:
		return "net35"
	case handshake.RuntimeTierNet45:
		return "net45"
	case handshake.RuntimeTierNet8:
		return "net8"
	default:
		return ""
	}
}

func applyDotNetCapsToRuntimeCopy(rtCopy *dotNetExecSiteRuntime, caps *handshake.EndpointCapabilities) {
	if rtCopy == nil || caps == nil {
		return
	}
	if rtCopy.hostID == "" && caps.Capabilities.HostID != "" {
		rtCopy.hostID = caps.Capabilities.HostID
	}
	if rtCopy.bootInstanceID == "" && caps.BootInstanceID != "" {
		rtCopy.bootInstanceID = caps.BootInstanceID
	}
	if rtCopy.runtimeTier == "" {
		if tierName := dotNetRuntimeTierName(caps.Capabilities.RuntimeTier); tierName != "" {
			rtCopy.runtimeTier = tierName
		}
	}
	if rtCopy.hostTrack == "" && caps.Capabilities.HostTrack != "" {
		rtCopy.hostTrack = caps.Capabilities.HostTrack
	}
	rtCopy.hostCtxKnown = true
	rtCopy.hostCtx = caps.Capabilities.HostCtx
	rtCopy.blobStage = caps.Capabilities.BlobStage
	rtCopy.pluginPin = caps.Capabilities.PluginPin
}

func cleanMountMatchPath(raw string) string {
	s := filepath.ToSlash(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	if s == "/" {
		return "/"
	}
	s = strings.TrimRight(s, "/")
	if s == "" {
		return "/"
	}
	return s
}

func (s *Service) defaultDotNetCompilerEngine(siteID string, caps *handshake.EndpointCapabilities) string {
	if caps != nil && dotNetRuntimeTierName(caps.Capabilities.RuntimeTier) == "net8" {
		return "roslyn"
	}
	s.dotNetExecMu.Lock()
	var tier string
	if rt := s.dotNetExecRuntimes[siteID]; rt != nil {
		tier = rt.runtimeTier
	}
	s.dotNetExecMu.Unlock()
	if strings.EqualFold(tier, "net8") {
		return "roslyn"
	}
	return "codedom"
}

func (s *Service) observeDotNetSiteCaps(siteID string, caps *handshake.EndpointCapabilities) {
	if caps == nil {
		return
	}
	s.resetDotNetSiteRuntimeOnHostOrBootChange(siteID, caps.Capabilities.HostID, caps.BootInstanceID)
	s.dotNetExecMu.Lock()
	defer s.dotNetExecMu.Unlock()
	rt := s.getOrCreateDotNetRuntimeLocked(siteID)
	if caps.Capabilities.HostID != "" {
		rt.hostID = caps.Capabilities.HostID
	}
	if caps.BootInstanceID != "" {
		rt.bootInstanceID = caps.BootInstanceID
	}
	if tierName := dotNetRuntimeTierName(caps.Capabilities.RuntimeTier); tierName != "" {
		rt.runtimeTier = tierName
	}
	if caps.Capabilities.HostTrack != "" {
		rt.hostTrack = caps.Capabilities.HostTrack
	}
	rt.hostCtxKnown = true
	rt.hostCtx = caps.Capabilities.HostCtx
	rt.blobStage = caps.Capabilities.BlobStage
	rt.pluginPin = caps.Capabilities.PluginPin
}

func (s *Service) cleanupSiteDotNetExecState(siteID string) {
	s.dotNetExecMu.Lock()
	if s.dotNetExecRuntimes != nil {
		delete(s.dotNetExecRuntimes, siteID)
	}
	if s.dotNetExecArtifacts != nil {
		delete(s.dotNetExecArtifacts, siteID)
	}
	s.dotNetExecMu.Unlock()
}

func (s *Service) unpinDotNetExecPluginBeforeUnload(ctx context.Context, pc session.EndpointSession, pid string) {
	if pc == nil {
		return
	}
	caps, err := pc.Capabilities(ctx)
	if err != nil || caps == nil || !caps.Capabilities.PluginPin {
		return
	}
	targets := []string{pid}
	if pid == "*" {
		targets = []string{
			dotnetexec.AssemblyPluginID,
			dotnetexec.SnippetPluginID,
			dotnetexec.InteropPluginID,
			dotnetexec.BundlePluginID,
		}
	}
	for _, target := range targets {
		switch target {
		case dotnetexec.AssemblyPluginID, dotnetexec.SnippetPluginID, dotnetexec.InteropPluginID, dotnetexec.BundlePluginID:
			_, _ = pc.PluginPin(ctx, target, false)
		}
	}
}

func (s *Service) resetDotNetExecStateOnUnload(siteID, pid string) {
	s.dotNetExecMu.Lock()
	defer s.dotNetExecMu.Unlock()
	if pid == "*" {
		if s.dotNetExecRuntimes != nil {
			if rt := s.dotNetExecRuntimes[siteID]; rt != nil {
				rt.roslynInstalled = false
				rt.pinnedPlugins = make(map[string]bool)
				rt.loadedBundles = make(map[string]bool)
				rt.activeAssemblies = 0
				rt.activeInteropHndls = 0
				rt.activeInteropLease = 0
			}
		}
		if s.dotNetExecArtifacts != nil {
			delete(s.dotNetExecArtifacts, siteID)
		}
		return
	}
	rt := s.dotNetExecRuntimes[siteID]
	if rt == nil {
		return
	}
	delete(rt.pinnedPlugins, pid)
	switch pid {
	case dotnetexec.AssemblyPluginID:
		rt.activeAssemblies = 0
	case dotnetexec.SnippetPluginID:
		rt.roslynInstalled = false
		if s.dotNetExecArtifacts != nil {
			delete(s.dotNetExecArtifacts, siteID)
		}
	case dotnetexec.InteropPluginID:
		rt.activeInteropHndls = 0
		rt.activeInteropLease = 0
	case dotnetexec.BundlePluginID:
		rt.loadedBundles = make(map[string]bool)
	}
}

func (s *Service) setDotNetPluginPinned(ctx context.Context, siteID string, pc session.EndpointSession, caps *handshake.EndpointCapabilities, pluginID string, pinned bool) {
	s.dotNetExecMu.Lock()
	rt := s.getOrCreateDotNetRuntimeLocked(siteID)
	prev := rt.pinnedPlugins[pluginID]
	if pinned {
		rt.pinnedPlugins[pluginID] = true
	} else {
		delete(rt.pinnedPlugins, pluginID)
	}
	s.dotNetExecMu.Unlock()

	if pc != nil && caps != nil && caps.Capabilities.PluginPin && prev != pinned {
		_, _ = pc.PluginPin(ctx, pluginID, pinned)
	}
}

func (s *Service) invokeDotNetExecPlugin(
	ctx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	pluginID string,
	args map[string]any,
	timeoutMS uint32,
) (*session.PluginExecResponse, *handshake.EndpointCapabilities, error) {
	caps, err := pc.Capabilities(ctx)
	if err != nil {
		return nil, nil, err
	}
	s.observeDotNetSiteCaps(site.ID, caps)

	payload, entry, pluginVer, _, err := s.resolveBuiltinPluginArtifact(ctx, site, keys, pc, pluginID)
	if err != nil {
		return nil, caps, err
	}
	if timeoutMS == 0 {
		timeoutMS = dotnetexec.DefaultExecTimeoutMS
	}
	s.dotNetExecMu.Lock()
	pinned := false
	if rt := s.dotNetExecRuntimes[site.ID]; rt != nil {
		pinned = rt.pinnedPlugins[pluginID]
	}
	s.dotNetExecMu.Unlock()

	resp, err := pc.InvokePlugin(ctx, session.PluginExecRequest{
		PluginID:  pluginID,
		PluginVer: pluginVer,
		Payload:   payload,
		Entry:     entry,
		Args:      args,
		TimeoutMS: timeoutMS,
		Pinned:    pinned,
	})
	if err != nil {
		return nil, caps, err
	}
	s.resetDotNetSiteRuntimeOnHostOrBootChange(site.ID, ntlvString(resp.Data, "host_id"), resp.BootInstanceID)
	return resp, caps, nil
}

func (s *Service) stageOptionalDotNetNativeBlob(
	ctx context.Context,
	pc session.EndpointSession,
	trace *pluginRunTrace,
	args map[string]any,
	inlineKey, blobIDKey string,
	data []byte,
) error {
	if len(data) <= dotnetexec.MaxInlineAssemblyBytes {
		args[inlineKey] = data
		return nil
	}
	caps, err := pc.Capabilities(ctx)
	if err == nil && caps != nil && caps.Capabilities.BlobStage && caps.Capabilities.HostCtx {
		blobID, uerr := pc.UploadBlob(ctx, data, session.ComputePluginSHA256(data), 300000)
		if uerr != nil {
			if trace != nil {
				trace.add("error", "error", "Native blob staging failed", map[string]any{
					"key":        blobIDKey,
					"size_bytes": len(data),
					"error":      uerr.Error(),
				})
			}
			return uerr
		}
		if trace != nil {
			trace.add("stage", "info", "Staged native payload via blob_stage", map[string]any{
				"key":        blobIDKey,
				"blob_id":    blobID,
				"size_bytes": len(data),
				"chunks":     blobChunkCount(len(data)),
			})
		}
		args[blobIDKey] = []byte(blobID)
		return nil
	}
	return dotnetexec.NewError("connector_upgrade_required", fmt.Sprintf("native payload (%d bytes > %d bytes inline limit) requires blob_stage and host_ctx on connector", len(data), dotnetexec.MaxInlineAssemblyBytes))
}

func (s *Service) persistDotNetNativeHistory(ctx context.Context, siteID string, env *DotNetNativeEnvelope, reqSummary map[string]any) {
	if env == nil {
		return
	}
	generic := &DotNetExecEnvelope{
		Panel:         env.Panel,
		Action:        env.Action,
		Source:        env.Source,
		PluginID:      env.PluginID,
		LayerID:       env.LayerID,
		PluginVer:     env.PluginVer,
		RunID:         env.RunID,
		HostID:        env.HostID,
		Status:        env.Status,
		TargetSummary: env.TargetSummary,
		CacheHit:      env.CacheHit,
		DurationMS:    env.DurationMS,
		Truncated:     env.Truncated,
		ErrorCode:     env.ErrorCode,
		ErrorMessage:  env.ErrorMessage,
		Data:          env.Data,
		Logs:          env.Logs,
	}
	s.persistDotNetExecHistory(ctx, siteID, generic, reqSummary)
	env.EntryID = generic.EntryID
}

func (s *Service) persistDotNetExecHistory(ctx context.Context, siteID string, env *DotNetExecEnvelope, reqSummary any) {
	if env == nil || strings.TrimSpace(siteID) == "" {
		return
	}
	entryID := randomDotNetToken("dne_")
	env.EntryID = entryID
	var reqRaw, respRaw json.RawMessage
	if reqSummary != nil {
		if b, err := json.Marshal(reqSummary); err == nil {
			reqRaw = b
		}
	}
	if b, err := json.Marshal(env); err == nil {
		respRaw = b
	}
	_, _ = s.store.AppendDotNetExecHistory(ctx, store.DotNetExecHistoryEntry{
		ID:            entryID,
		SiteID:        siteID,
		CreatedAt:     time.Now().UTC().Format(time.RFC3339Nano),
		Panel:         env.Panel,
		Action:        env.Action,
		Source:        firstNonEmpty(env.Source, "dotnet_exec"),
		PluginID:      env.PluginID,
		LayerID:       env.LayerID,
		PluginVer:     env.PluginVer,
		RunID:         env.RunID,
		HostID:        env.HostID,
		Status:        env.Status,
		TargetSummary: env.TargetSummary,
		CacheHit:      env.CacheHit,
		DurationMS:    env.DurationMS,
		Truncated:     env.Truncated,
		ErrorCode:     env.ErrorCode,
		ErrorMessage:  env.ErrorMessage,
		Request:       reqRaw,
		Response:      respRaw,
	}, store.DefaultDotNetExecHistoryLimit)
}

func defaultRoslynPackPath() string {
	if envPath := strings.TrimSpace(os.Getenv(roslynPackEnvVar)); envPath != "" {
		return envPath
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	return filepath.Join(home, ".noone", "assets", "dotnet-code-exec", "roslyn-net8", "roslyn-net8.zip")
}

func inspectLocalRoslynPack(packPath string) (available bool, resolvedPath, sha256Hex string, data []byte, err error) {
	candidate := strings.TrimSpace(packPath)
	if candidate == "" {
		candidate = defaultRoslynPackPath()
	}
	if candidate == "" {
		return false, "", "", nil, nil
	}
	info, statErr := os.Stat(candidate)
	if statErr != nil || info.IsDir() {
		return false, candidate, "", nil, statErr
	}
	if info.Size() <= 0 || info.Size() > dotnetexec.MaxRoslynPackBytes {
		return false, candidate, "", nil, dotnetexec.NewError("invalid_input", fmt.Sprintf("Roslyn compiler pack size %d bytes is out of range", info.Size()))
	}
	raw, readErr := os.ReadFile(candidate)
	if readErr != nil {
		return false, candidate, "", nil, readErr
	}
	return true, candidate, dotnetexec.SHA256Hex(raw), raw, nil
}

func (s *Service) cacheDotNetExecArtifact(siteID, asmName, primaryType string, raw []byte) *dotNetExecCachedArtifact {
	now := time.Now().UTC()
	sha := dotnetexec.SHA256Hex(raw)
	art := &dotNetExecCachedArtifact{
		ID:           randomDotNetToken("dna_"),
		SiteID:       siteID,
		CreatedAt:    now,
		ExpiresAt:    now.Add(dotNetExecArtifactTTL),
		AssemblyName: firstNonEmpty(asmName, "snippet-assembly"),
		PrimaryType:  primaryType,
		SHA256:       sha,
		Bytes:        append([]byte(nil), raw...),
	}

	s.dotNetExecMu.Lock()
	defer s.dotNetExecMu.Unlock()
	if s.dotNetExecArtifacts == nil {
		s.dotNetExecArtifacts = make(map[string]map[string]*dotNetExecCachedArtifact)
	}
	bucket := s.dotNetExecArtifacts[siteID]
	if bucket == nil {
		bucket = make(map[string]*dotNetExecCachedArtifact)
		s.dotNetExecArtifacts[siteID] = bucket
	}
	for id, item := range bucket {
		if item == nil || !item.ExpiresAt.After(now) {
			delete(bucket, id)
		}
	}
	for len(bucket) >= maxDotNetExecArtifactsPerSite {
		var oldestID string
		var oldestTime time.Time
		for id, item := range bucket {
			if oldestID == "" || item.CreatedAt.Before(oldestTime) {
				oldestID = id
				oldestTime = item.CreatedAt
			}
		}
		if oldestID == "" {
			break
		}
		delete(bucket, oldestID)
	}
	bucket[art.ID] = art
	return art
}

func (s *Service) lookupDotNetExecArtifact(siteID, artifactID string) (*dotNetExecCachedArtifact, error) {
	id := strings.TrimSpace(artifactID)
	if id == "" {
		return nil, dotnetexec.NewError("invalid_input", "artifact_id is required")
	}
	now := time.Now().UTC()
	s.dotNetExecMu.Lock()
	defer s.dotNetExecMu.Unlock()
	bucket := s.dotNetExecArtifacts[siteID]
	if bucket == nil {
		return nil, dotnetexec.NewError("artifact_not_found", "compiled .NET artifact not found or expired")
	}
	art := bucket[id]
	if art == nil || art.SiteID != siteID || !art.ExpiresAt.After(now) {
		delete(bucket, id)
		return nil, dotnetexec.NewError("artifact_not_found", "compiled .NET artifact not found or expired")
	}
	cp := *art
	cp.Bytes = append([]byte(nil), art.Bytes...)
	return &cp, nil
}

func (s *Service) GetDotNetExecArtifact(ctx context.Context, actor Actor, siteID, artifactID string) (*DotNetExecArtifactDownload, error) {
	if _, err := s.ensureDotNetSite(ctx, siteID); err != nil {
		return nil, err
	}
	art, err := s.lookupDotNetExecArtifact(siteID, artifactID)
	if err != nil {
		return nil, err
	}
	return &DotNetExecArtifactDownload{
		ArtifactID: art.ID,
		Filename:   dotnetexec.SanitizeArtifactFilename(art.AssemblyName),
		SHA256:     art.SHA256,
		Bytes:      art.Bytes,
	}, nil
}

func (s *Service) ListDotNetExecHistory(ctx context.Context, actor Actor, siteID string, q store.DotNetExecHistoryQuery) ([]store.DotNetExecHistoryEntry, error) {
	if _, err := s.ensureDotNetSite(ctx, siteID); err != nil {
		return nil, err
	}
	return s.store.ListDotNetExecHistory(ctx, siteID, q)
}

func (s *Service) GetDotNetExecStatus(ctx context.Context, actor Actor, siteID string) (*DotNetExecStatusData, error) {
	return s.GetDotNetExecStatusWithOptions(ctx, actor, siteID, true)
}

func (s *Service) ProbeDotNetExecLiveStatus(ctx context.Context, actor Actor, siteID string, includeSnapshot bool) (*DotNetExecStatusData, error) {
	if _, err := s.ensureDotNetSite(ctx, siteID); err != nil {
		return nil, err
	}
	var (
		liveWarnings []string
		compData     map[string]any
	)
	if _, err := s.InspectDotNetAssembly(ctx, actor, siteID, DotNetAssemblyInspectInput{Action: "list_handles"}); err != nil {
		liveWarnings = append(liveWarnings, "live assembly probe failed: "+err.Error())
	}
	if _, err := s.InspectDotNetBundle(ctx, actor, siteID, DotNetBundleInspectInput{Action: "list_bundles"}); err != nil {
		liveWarnings = append(liveWarnings, "live bundle probe failed: "+err.Error())
	}
	if _, err := s.InspectDotNetInterop(ctx, actor, siteID, DotNetInteropInspectInput{Action: "status"}); err != nil {
		liveWarnings = append(liveWarnings, "live interop probe failed: "+err.Error())
	}
	if compEnv, err := s.ManageDotNetCompiler(ctx, actor, siteID, DotNetCompilerManageInput{Action: "status"}); err != nil {
		liveWarnings = append(liveWarnings, "live compiler probe failed: "+err.Error())
	} else if compEnv != nil {
		compData, _ = compEnv.Data.(map[string]any)
	}

	out, err := s.GetDotNetExecStatusWithOptions(ctx, actor, siteID, includeSnapshot)
	if err != nil {
		return nil, err
	}
	out.LiveProbed = true
	if compData != nil {
		if ver := ntlvString(compData, "compiler_version"); ver != "" {
			out.Compiler.CompilerVersion = ver
		}
		if cnt := ntlvAnyInt(compData["assembly_count"]); cnt > 0 {
			out.Compiler.AssemblyCount = cnt
		}
		if loaded := ntlvAnyInt64(compData["loaded_bytes"]); loaded > 0 {
			out.Compiler.LoadedBytes = loaded
		}
	}
	if len(liveWarnings) > 0 {
		out.Warnings = append(out.Warnings, liveWarnings...)
	}
	return out, nil
}

func (s *Service) GetDotNetExecStatusWithOptions(ctx context.Context, actor Actor, siteID string, includeSnapshot bool) (*DotNetExecStatusData, error) {
	site, err := s.ensureDotNetSite(ctx, siteID)
	if err != nil {
		return nil, err
	}

	s.dotNetExecMu.Lock()
	rt := s.getOrCreateDotNetRuntimeLocked(siteID)
	rtCopy := dotNetExecSiteRuntime{
		hostID:             rt.hostID,
		bootInstanceID:     rt.bootInstanceID,
		runtimeTier:        rt.runtimeTier,
		hostTrack:          rt.hostTrack,
		hostCtxKnown:       rt.hostCtxKnown,
		hostCtx:            rt.hostCtx,
		blobStage:          rt.blobStage,
		pluginPin:          rt.pluginPin,
		roslynInstalled:    rt.roslynInstalled,
		activeAssemblies:   rt.activeAssemblies,
		activeInteropHndls: rt.activeInteropHndls,
		activeInteropLease: rt.activeInteropLease,
	}
	bundleCount := len(rt.loadedBundles)
	pinned := make([]string, 0, len(rt.pinnedPlugins))
	for pid, ok := range rt.pinnedPlugins {
		if ok {
			pinned = append(pinned, pid)
		}
	}
	s.dotNetExecMu.Unlock()
	slices.Sort(pinned)

	if !rtCopy.hostCtxKnown {
		if sess, ok := s.sessions.GetSession(site.ID); ok && sess != nil {
			if cc, ok := sess.(interface {
				CachedCapabilities() *handshake.EndpointCapabilities
			}); ok {
				if liveCaps := cc.CachedCapabilities(); liveCaps != nil {
					applyDotNetCapsToRuntimeCopy(&rtCopy, liveCaps)
				}
			}
		}
	}
	if !rtCopy.hostCtxKnown && site.Capabilities != nil {
		applyDotNetCapsToRuntimeCopy(&rtCopy, site.Capabilities)
	}

	out := &DotNetExecStatusData{
		SiteID:               site.ID,
		Runtime:              site.Runtime,
		RuntimeTier:          firstNonEmpty(rtCopy.runtimeTier, site.Runtime),
		HostTrack:            rtCopy.hostTrack,
		HostID:               rtCopy.hostID,
		ActiveAssemblies:     rtCopy.activeAssemblies,
		ActiveBundles:        bundleCount,
		ActiveInteropHandles: rtCopy.activeInteropHndls,
		ActiveInteropLeases:  rtCopy.activeInteropLease,
		PinnedPlugins:        pinned,
		ConnectorPrimitives: DotNetExecConnectorPrimitives{
			HostCtx:   rtCopy.hostCtx,
			BlobStage: rtCopy.blobStage,
			PluginPin: rtCopy.pluginPin,
		},
	}

	if !includeSnapshot {
		out.SnapshotOmitted = true
	} else {
		snapRecord, serr := s.store.GetLatestSnapshot(ctx, site.ID)
		if serr == nil && snapRecord != nil && strings.TrimSpace(snapRecord.BodyJSON) != "" {
			out.SnapshotObservedAt = snapRecord.ReceivedAt
			var snap diag.SysInfoSnapshot
			if jerr := json.Unmarshal([]byte(snapRecord.BodyJSON), &snap); jerr == nil {
				out.RuntimeVersion = firstNonEmpty(snap.Runtime.LanguageVersion, snap.Runtime.Framework)
				var dn *diag.DotNetDetails
				if snap.Runtime.Details != nil {
					dn = snap.Runtime.Details.DotNet
				}
				if out.RuntimeVersion == "" && dn != nil {
					if dn.FrameworkDesc != nil {
						out.RuntimeVersion = *dn.FrameworkDesc
					}
					if out.RuntimeVersion == "" {
						out.RuntimeVersion = dn.CLRVersion
					}
				}
				if out.RuntimeTier == "" || out.RuntimeTier == site.Runtime {
					if (dn != nil && dn.IsCore) || strings.Contains(strings.ToLower(out.RuntimeVersion), ".net 8") || strings.HasPrefix(strings.TrimSpace(out.RuntimeVersion), "8.") {
						out.RuntimeTier = "net8"
					} else if strings.TrimSpace(out.RuntimeVersion) != "" {
						out.RuntimeTier = "net35"
					}
				}
				if snap.Host.OSName != nil && *snap.Host.OSName != "" {
					out.OSName = *snap.Host.OSName
				} else {
					out.OSName = snap.Host.OSFamily
				}
				pathSep := ""
				if snap.Filesystem != nil {
					pathSep = snap.Filesystem.PathSeparator
				}
				out.OSFamily = assets.NormalizeOSFamily(firstNonEmpty(snap.Host.OSFamily, out.OSName), pathSep)
				out.OSArch = snap.Host.Arch
				if snap.Runtime.Bitness != nil {
					out.Bits = strconv.Itoa(*snap.Runtime.Bitness)
				}
				if snap.Host.LibcFamily != nil {
					out.LibcFamily = *snap.Host.LibcFamily
				}
				if snap.SecurityContext != nil && snap.SecurityContext.FullyTrusted != nil {
					ft := *snap.SecurityContext.FullyTrusted
					out.FullyTrusted = &ft
				}
				if dn != nil {
					if dn.DynamicCodeSupported != nil {
						v := *dn.DynamicCodeSupported
						out.DynamicCodeSupported = &v
					}
					if dn.DynamicCodeCompiled != nil {
						v := *dn.DynamicCodeCompiled
						out.DynamicCodeCompiled = &v
					}
					if dn.CodeDomAvailable != nil {
						v := *dn.CodeDomAvailable
						out.CodeDomAvailable = &v
					}
					if dn.ShadowCopyEnabled != nil {
						v := *dn.ShadowCopyEnabled
						out.ShadowCopyEnabled = &v
					}
				}
				if snap.Filesystem != nil && snap.Filesystem.TempDir != nil && *snap.Filesystem.TempDir != "" {
					out.StagingDir = *snap.Filesystem.TempDir
					cleanStagingDir := cleanMountMatchPath(out.StagingDir)
					bestLen := -1
					for _, m := range snap.Filesystem.Mounts {
						if m.NoExec == nil || strings.TrimSpace(m.Path) == "" {
							continue
						}
						cleanMount := cleanMountMatchPath(m.Path)
						if cleanMount == "" {
							continue
						}
						matched := (cleanMount == "/" && strings.HasPrefix(cleanStagingDir, "/")) ||
							cleanStagingDir == cleanMount ||
							strings.HasPrefix(cleanStagingDir, cleanMount+"/")
						if matched && len(cleanMount) > bestLen {
							bestLen = len(cleanMount)
							if *m.NoExec {
								out.StagingNoExec = "true"
							} else {
								out.StagingNoExec = "false"
							}
						}
					}
				} else if snap.Env != nil && snap.Env["TMPDIR"] != "" {
					out.StagingDir = snap.Env["TMPDIR"]
				}
			}
		}
	}

	packAvail, packPath, packSHA, _, _ := inspectLocalRoslynPack("")
	isModern := strings.HasPrefix(strings.ToLower(out.RuntimeTier), "net8") ||
		strings.Contains(strings.ToLower(out.RuntimeVersion), ".net 8") ||
		strings.Contains(strings.ToLower(out.RuntimeVersion), ".net core") ||
		strings.HasPrefix(strings.TrimSpace(out.RuntimeVersion), "8.")
	if isModern {
		out.Compiler = DotNetExecCompilerStatus{
			Available:     rtCopy.roslynInstalled || packAvail,
			Engine:        "roslyn",
			Installed:     rtCopy.roslynInstalled,
			PackAvailable: packAvail,
			PackPath:      packPath,
			PackSHA256:    packSHA,
		}
		if !rtCopy.roslynInstalled && !packAvail {
			out.Compiler.Reason = "Roslyn pack not found locally; set NOONE_DOTNET_ROSLYN_PACK or place roslyn-net8.zip under ~/.noone/assets/dotnet-code-exec/roslyn-net8/"
		}
	} else {
		codedomAvail := true
		if out.CodeDomAvailable != nil {
			codedomAvail = *out.CodeDomAvailable
		}
		out.Compiler = DotNetExecCompilerStatus{
			Available:     codedomAvail,
			Engine:        "codedom",
			Installed:     codedomAvail,
			PackAvailable: packAvail,
			PackPath:      packPath,
			PackSHA256:    packSHA,
		}
		if !codedomAvail {
			out.Compiler.Reason = "CodeDom compiler is unavailable on this .NET Framework target"
		}
	}

	if out.OSName != "" && out.OSArch != "" {
		if _, platID, _, herr := assets.ResolveNativeHelperBinary(out.OSName, out.OSArch, ""); herr == nil {
			out.HelperAvailable = true
			out.HelperPlatformID = platID
		}
	}

	var warnings []string
	if rtCopy.hostCtxKnown && !rtCopy.hostCtx {
		warnings = append(warnings, "Legacy connector detected (host_ctx=false); blob_stage, bundle parents, and Roslyn pack install require connector upgrade.")
	}
	if out.DynamicCodeSupported != nil && !*out.DynamicCodeSupported {
		warnings = append(warnings, "Target reports RuntimeFeature.IsDynamicCodeSupported=false; DynamicMethod EmitCalli and dynamic compilation may fail.")
	}
	if out.CodeDomAvailable != nil && !*out.CodeDomAvailable && !isModern {
		warnings = append(warnings, "CodeDom provider unavailable on target.")
	}
	if strings.EqualFold(out.StagingNoExec, "1") || strings.EqualFold(out.StagingNoExec, "true") {
		warnings = append(warnings, "Staging mount reports noexec.")
	}
	out.Warnings = warnings
	return out, nil
}

func ntlvAnyString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []byte:
		return string(x)
	case bool:
		if x {
			return "true"
		}
		return "false"
	case int:
		return strconv.Itoa(x)
	case int32:
		return strconv.FormatInt(int64(x), 10)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	default:
		return fmt.Sprint(x)
	}
}

func ntlvAnyBool(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case int:
		return x != 0
	case int32:
		return x != 0
	case int64:
		return x != 0
	case string:
		return dotnetexec.ParseBoolString(x)
	case []byte:
		return dotnetexec.ParseBoolString(string(x))
	default:
		return false
	}
}

func ntlvAnyInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int32:
		return int(x)
	case int64:
		return int(x)
	case float64:
		return int(x)
	case string:
		return dotnetexec.ParseIntString(x)
	case []byte:
		return dotnetexec.ParseIntString(string(x))
	default:
		return 0
	}
}

func ntlvAnyInt64(v any) int64 {
	switch x := v.(type) {
	case int:
		return int64(x)
	case int32:
		return int64(x)
	case int64:
		return x
	case float64:
		return int64(x)
	case string:
		return dotnetexec.ParseInt64String(x)
	case []byte:
		return dotnetexec.ParseInt64String(string(x))
	default:
		return 0
	}
}

func ntlvString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	return ntlvAnyString(m[key])
}

func ntlvMapSlice(v any) []map[string]any {
	items, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func normalizeDotNetAssemblyData(raw map[string]any) map[string]any {
	out := normalizeNTLVByteMap(raw)
	if raw == nil {
		return out
	}
	if ec := ntlvString(raw, "exception_class"); ec != "" && ntlvString(out, "exception_type") == "" {
		out["exception_type"] = ec
	}
	if epType, epMethod := ntlvString(raw, "entry_point_type"), ntlvString(raw, "entry_point_method"); (epType != "" || epMethod != "") && ntlvString(out, "entry_point") == "" {
		if epType != "" && epMethod != "" {
			out["entry_point"] = epType + "." + epMethod
		} else {
			out["entry_point"] = firstNonEmpty(epType, epMethod)
		}
	}
	if rawTypes := ntlvMapSlice(raw["types"]); len(rawTypes) > 0 {
		normTypes := make([]map[string]any, 0, len(rawTypes))
		for _, item := range rawTypes {
			t := make(map[string]any, len(item)+1)
			maps.Copy(t, item)
			if _, exists := t["has_default_ctor"]; !exists {
				if v, ok := t["has_parameterless_ctor"]; ok {
					t["has_default_ctor"] = v
				}
			}
			normTypes = append(normTypes, t)
		}
		out["types"] = normTypes
	}
	if rawHandles := ntlvMapSlice(raw["handles"]); len(rawHandles) > 0 {
		normHandles := make([]map[string]any, 0, len(rawHandles))
		for _, item := range rawHandles {
			h := make(map[string]any, len(item)+1)
			maps.Copy(h, item)
			if _, exists := h["parent_bundle_id"]; !exists {
				if bids, ok := h["bundle_ids"].([]any); ok && len(bids) > 0 {
					h["parent_bundle_id"] = ntlvAnyString(bids[0])
				} else if bid := ntlvString(h, "bundle_id"); bid != "" {
					h["parent_bundle_id"] = bid
				}
			}
			normHandles = append(normHandles, h)
		}
		out["handles"] = normHandles
	}
	return out
}

func (s *Service) resolveDotNetAssemblyBytes(
	ctx context.Context,
	siteID string,
	pc session.EndpointSession,
	caps *handshake.EndpointCapabilities,
	trace *pluginRunTrace,
	allowBlobStage bool,
	asmID, artifactID, payloadB64, payloadHex string,
	args map[string]any,
) (targetSummary string, err error) {
	asmID = strings.TrimSpace(asmID)
	artifactID = strings.TrimSpace(artifactID)
	if asmID != "" {
		args["asm_id"] = asmID
		return asmID, nil
	}

	var raw []byte
	if artifactID != "" {
		art, lerr := s.lookupDotNetExecArtifact(siteID, artifactID)
		if lerr != nil {
			return "", lerr
		}
		raw = art.Bytes
		targetSummary = firstNonEmpty(art.PrimaryType, art.AssemblyName, artifactID)
	} else {
		raw, err = dotnetexec.DecodePayload(payloadB64, payloadHex, dotnetexec.MaxAssemblyBytes)
		if err != nil {
			return "", err
		}
		targetSummary = fmt.Sprintf("inline(%dB)", len(raw))
	}

	sha := dotnetexec.SHA256Hex(raw)
	args["sha256"] = sha
	if len(raw) <= dotnetexec.MaxInlineAssemblyBytes {
		args["payload"] = raw
		return targetSummary, nil
	}
	if !allowBlobStage {
		return "", dotnetexec.NewError("payload_too_large", fmt.Sprintf("inspect_dotnet_assembly inline payload (%d bytes > %d bytes limit) is not permitted under codeexec:read; use run_dotnet_assembly or pass asm_id/artifact_id", len(raw), dotnetexec.MaxInlineAssemblyBytes))
	}
	if caps == nil || !caps.Capabilities.BlobStage || !caps.Capabilities.HostCtx {
		return "", dotnetexec.NewError("connector_upgrade_required", fmt.Sprintf("assembly payload (%d bytes > %d bytes inline limit) requires blob_stage and host_ctx on connector", len(raw), dotnetexec.MaxInlineAssemblyBytes))
	}
	blobID, uerr := pc.UploadBlob(ctx, raw, session.ComputePluginSHA256(raw), 300000)
	if uerr != nil {
		if trace != nil {
			trace.add("error", "error", "Assembly blob staging failed", map[string]any{
				"size_bytes": len(raw),
				"error":      uerr.Error(),
			})
		}
		return "", uerr
	}
	if trace != nil {
		trace.add("stage", "info", "Staged assembly payload via blob_stage", map[string]any{
			"blob_id":    blobID,
			"size_bytes": len(raw),
			"chunks":     blobChunkCount(len(raw)),
		})
	}
	args["blob_id"] = blobID
	return targetSummary, nil
}

func (s *Service) updateDotNetAssemblyStateOnUnload(ctx context.Context, siteID string, pc session.EndpointSession, caps *handshake.EndpointCapabilities, asmID string, data map[string]any) {
	unloaded := ntlvAnyInt(data["unloaded"])
	trimmed := strings.TrimSpace(asmID)
	if trimmed == "" || trimmed == "*" {
		s.dotNetExecMu.Lock()
		rt := s.getOrCreateDotNetRuntimeLocked(siteID)
		rt.activeAssemblies = 0
		s.dotNetExecMu.Unlock()
		s.setDotNetPluginPinned(ctx, siteID, pc, caps, dotnetexec.AssemblyPluginID, false)
	} else if unloaded > 0 {
		s.dotNetExecMu.Lock()
		rt := s.getOrCreateDotNetRuntimeLocked(siteID)
		rt.activeAssemblies = max(0, rt.activeAssemblies-unloaded)
		rem := rt.activeAssemblies
		s.dotNetExecMu.Unlock()
		if rem == 0 {
			s.setDotNetPluginPinned(ctx, siteID, pc, caps, dotnetexec.AssemblyPluginID, false)
		}
	}
}

func (s *Service) InspectDotNetAssembly(ctx context.Context, actor Actor, siteID string, in DotNetAssemblyInspectInput) (*DotNetExecEnvelope, error) {
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "" {
		action = "inspect"
	}
	switch action {
	case "inspect", "list_handles", "unload":
	default:
		return nil, dotnetexec.NewError("invalid_input", fmt.Sprintf("unsupported assembly inspect action %q", action))
	}

	actName := "dotnet.code_exec.inspect"
	if actor.Type == "mcp" {
		actName = "mcp.inspect_dotnet_assembly"
	}
	reqScope := ScopeCodeExecRead
	if action == "unload" {
		reqScope = ScopeCodeExecManage
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, reqScope, nil)
	if _, err := s.ensureDotNetSite(ctx, siteID); err != nil {
		s.logDotNetExecDeny(ctx, actor, actName, siteID, in.AsmID, authScope, ".NET assembly inspect rejected", err)
		return nil, err
	}
	if action == "unload" && actor.Type == "mcp" && !s.hasActiveMCPScope(ctx, siteID, ScopeCodeExecManage) {
		err := dotnetexec.NewError("authorization_required", "unloading assembly handles requires codeexec:manage; use run_dotnet_assembly")
		s.logDotNetExecDeny(ctx, actor, actName, siteID, in.AsmID, authScope, ".NET assembly unload denied without codeexec:manage", err)
		return nil, err
	}

	parent, err := dotnetexec.NormalizeParentSpec(in.Parent, in.ParentKind, in.ParentBundleID, in.ParentBundleIDs)
	if err != nil {
		s.logDotNetExecDeny(ctx, actor, actName, siteID, in.AsmID, authScope, ".NET assembly inspect invalid parent", err)
		return nil, err
	}

	trace := newPluginRunTrace()
	trace.add("prepare", "info", "Preparing .NET assembly "+action, map[string]any{
		"action":      action,
		"asm_id":      strings.TrimSpace(in.AsmID),
		"artifact_id": strings.TrimSpace(in.ArtifactID),
		"parent_kind": parent.Kind,
	})

	call, err := s.newRemotePluginClient(ctx, siteID, max(s.pingTimeout, 30*time.Second))
	if err != nil {
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	caps, err := pc.Capabilities(reqCtx)
	if err != nil {
		return nil, err
	}
	s.observeDotNetSiteCaps(site.ID, caps)

	if parent.Kind == dotnetexec.ParentBundle && !caps.Capabilities.HostCtx {
		return nil, dotnetexec.NewError("connector_upgrade_required", "parent.kind='bundle' requires host_ctx support on connector")
	}

	args := map[string]any{
		"action": action,
	}
	applyDotNetAllowedRootsArg(args, allowedRootsFromScope(authScope))

	targetSummary := action
	switch action {
	case "inspect":
		cacheHandle := true
		allowBlobStage := true
		if actor.Type == "mcp" && !s.hasActiveMCPScope(ctx, site.ID, ScopeCodeExecManage) {
			cacheHandle = false
			allowBlobStage = false
			tier := dotNetRuntimeTierName(caps.Capabilities.RuntimeTier)
			if tier == "" {
				s.dotNetExecMu.Lock()
				if rt := s.dotNetExecRuntimes[site.ID]; rt != nil {
					tier = rt.runtimeTier
				}
				s.dotNetExecMu.Unlock()
			}
			if (tier == "net35" || tier == "net45") && strings.TrimSpace(in.AsmID) == "" {
				err := dotnetexec.NewError("authorization_required", "inspecting raw assembly bytes on net35/net45 permanently loads into AppDomain and requires codeexec:manage; use list_handles, asm_id, or a net8 target")
				s.logDotNetExecDeny(ctx, actor, actName, site.ID, targetSummary, authScope, ".NET assembly raw inspect denied on net35/net45 without codeexec:manage", err)
				return nil, err
			}
		}
		args["cache"] = cacheHandle
		summary, perr := s.resolveDotNetAssemblyBytes(reqCtx, site.ID, pc, caps, trace, allowBlobStage, in.AsmID, in.ArtifactID, in.PayloadBase64, in.PayloadHex, args)
		if perr != nil {
			return nil, perr
		}
		targetSummary = summary
		args["parent"] = parent.ToWireMap()
		if in.Offset > 0 {
			args["offset"] = in.Offset
		}
		if in.Limit > 0 {
			args["limit"] = in.Limit
		}
		if strings.TrimSpace(in.Query) != "" {
			args["query"] = strings.TrimSpace(in.Query)
		}
		if in.IncludeMethods != nil {
			args["include_methods"] = *in.IncludeMethods
		}
	case "unload":
		if strings.TrimSpace(in.AsmID) != "" {
			args["asm_id"] = strings.TrimSpace(in.AsmID)
			targetSummary = strings.TrimSpace(in.AsmID)
		}
		if in.Force {
			args["force"] = true
		}
	}

	trace.add("dispatch", "info", "Dispatching dotnet.assembly plugin", map[string]any{
		"plugin_id": dotnetexec.AssemblyPluginID,
		"action":    action,
	})
	started := time.Now()
	resp, _, err := s.invokeDotNetExecPlugin(reqCtx, site, keys, pc, dotnetexec.AssemblyPluginID, args, dotnetexec.DefaultExecTimeoutMS)
	if err != nil {
		return nil, err
	}
	durationMS := time.Since(started).Milliseconds()

	data := normalizeDotNetAssemblyData(resp.Data)
	status := "ok"
	errCode, errMsg := "", ""
	if !resp.OK || (resp.Data != nil && !ntlvAnyBool(resp.Data["ok"]) && ntlvString(resp.Data, "error_code") != "") {
		status = "error"
		errCode = firstNonEmpty(resp.ErrorCode, ntlvString(resp.Data, "error_code"), "plugin_failed")
		errMsg = firstNonEmpty(resp.ErrorMessage, ntlvString(resp.Data, "error_message"))
	}
	respLevel := "success"
	if status != "ok" {
		respLevel = "error"
	}
	trace.add("response", respLevel, "Received dotnet.assembly response", map[string]any{
		"status":      status,
		"cache_hit":   resp.CacheHit,
		"duration_ms": durationMS,
		"error_code":  errCode,
	})

	if status == "ok" {
		switch action {
		case "inspect":
			if ntlvString(data, "asm_id") != "" {
				s.dotNetExecMu.Lock()
				rt := s.getOrCreateDotNetRuntimeLocked(site.ID)
				if rt.activeAssemblies == 0 {
					rt.activeAssemblies = 1
				}
				s.dotNetExecMu.Unlock()
				s.setDotNetPluginPinned(reqCtx, site.ID, pc, caps, dotnetexec.AssemblyPluginID, true)
			}
		case "list_handles":
			handles := ntlvMapSlice(data["handles"])
			s.dotNetExecMu.Lock()
			rt := s.getOrCreateDotNetRuntimeLocked(site.ID)
			rt.activeAssemblies = len(handles)
			s.dotNetExecMu.Unlock()
			s.setDotNetPluginPinned(reqCtx, site.ID, pc, caps, dotnetexec.AssemblyPluginID, len(handles) > 0)
		case "unload":
			s.updateDotNetAssemblyStateOnUnload(reqCtx, site.ID, pc, caps, in.AsmID, data)
		}
		trace.add("complete", "success", ".NET assembly "+action+" completed", map[string]any{
			"target":      targetSummary,
			"duration_ms": durationMS,
		})
	} else {
		trace.add("error", "error", ".NET assembly "+action+" failed", map[string]any{
			"error_code":    errCode,
			"error_message": errMsg,
		})
	}

	env := &DotNetExecEnvelope{
		Panel:         dotnetexec.PanelAssembly,
		Action:        action,
		Source:        dotNetExecActorSource(actor, "inspect_dotnet_assembly"),
		PluginID:      dotnetexec.AssemblyPluginID,
		PluginVer:     dotnetexec.PluginVersion,
		RunID:         trace.runID,
		HostID:        ntlvString(data, "host_id"),
		Status:        status,
		TargetSummary: targetSummary,
		CacheHit:      resp.CacheHit,
		DurationMS:    durationMS,
		Truncated:     ntlvAnyBool(data["truncated"]),
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		Data:          data,
		Logs:          trace.logs(),
	}
	s.persistDotNetExecHistory(ctx, site.ID, env, map[string]any{
		"action":      action,
		"asm_id":      in.AsmID,
		"artifact_id": in.ArtifactID,
		"parent":      parent,
	})
	s.logActivityWithDetails(ctx, actor, actName, site.ID, targetSummary, activityDecisionForExecCode(errCode), firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary:   ".NET assembly " + action,
		Params:    map[string]any{"action": action, "asm_id": in.AsmID},
		AuthScope: authScope,
		Result:    map[string]any{"status": status, "error_code": errCode},
	})
	return env, nil
}

func (s *Service) InvokeDotNetAssembly(ctx context.Context, actor Actor, siteID string, in DotNetAssemblyInvokeInput) (*DotNetExecEnvelope, error) {
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "" {
		action = "invoke"
	}
	switch action {
	case "invoke", "run_main", "unload":
	default:
		return nil, dotnetexec.NewError("invalid_input", fmt.Sprintf("unsupported assembly invoke action %q: must be invoke, run_main, or unload", action))
	}

	actName := "dotnet.code_exec.assembly"
	if actor.Type == "mcp" {
		actName = "mcp.run_dotnet_assembly"
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeCodeExecManage, nil)
	if _, err := s.ensureDotNetSite(ctx, siteID); err != nil {
		s.logDotNetExecDeny(ctx, actor, actName, siteID, firstNonEmpty(in.TypeName, in.AsmID), authScope, ".NET assembly invoke rejected", err)
		return nil, err
	}

	parent, err := dotnetexec.NormalizeParentSpec(in.Parent, in.ParentKind, in.ParentBundleID, in.ParentBundleIDs)
	if err != nil {
		s.logDotNetExecDeny(ctx, actor, actName, siteID, firstNonEmpty(in.TypeName, in.AsmID), authScope, ".NET assembly invoke invalid parent", err)
		return nil, err
	}
	timeoutMS := dotnetexec.ClampExecTimeoutMS(in.TimeoutMS)

	trace := newPluginRunTrace()
	trace.add("prepare", "info", "Preparing .NET assembly "+action, map[string]any{
		"action":      action,
		"asm_id":      strings.TrimSpace(in.AsmID),
		"type_name":   strings.TrimSpace(in.TypeName),
		"method":      strings.TrimSpace(in.Method),
		"parent_kind": parent.Kind,
		"timeout_ms":  timeoutMS,
	})

	call, err := s.newRemotePluginClient(ctx, siteID, max(s.pingTimeout, time.Duration(timeoutMS)*time.Millisecond+15*time.Second))
	if err != nil {
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	caps, err := pc.Capabilities(reqCtx)
	if err != nil {
		return nil, err
	}
	s.observeDotNetSiteCaps(site.ID, caps)

	if action != "unload" && parent.Kind == dotnetexec.ParentBundle && !caps.Capabilities.HostCtx {
		return nil, dotnetexec.NewError("connector_upgrade_required", "parent.kind='bundle' requires host_ctx support on connector")
	}

	args := map[string]any{
		"action": action,
	}
	applyDotNetAllowedRootsArg(args, allowedRootsFromScope(authScope))

	var summary string
	if action == "unload" {
		summary = firstNonEmpty(strings.TrimSpace(in.AsmID), "*")
		if strings.TrimSpace(in.AsmID) != "" {
			args["asm_id"] = strings.TrimSpace(in.AsmID)
		}
		if in.Force {
			args["force"] = true
		}
	} else {
		args["parent"] = parent.ToWireMap()
		args["timeout_ms"] = int(timeoutMS)
		summary, err = s.resolveDotNetAssemblyBytes(reqCtx, site.ID, pc, caps, trace, true, in.AsmID, in.ArtifactID, in.PayloadBase64, in.PayloadHex, args)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(in.TypeName) != "" {
			args["type_name"] = strings.TrimSpace(in.TypeName)
		}
		if strings.TrimSpace(in.Method) != "" {
			args["method"] = strings.TrimSpace(in.Method)
		}
		if len(in.Args) > 0 {
			args["args"] = in.Args
		}
		if in.CaptureConsole != nil {
			args["capture_console"] = *in.CaptureConsole
		} else {
			args["capture_console"] = true
		}
	}

	trace.add("dispatch", "info", "Dispatching dotnet.assembly plugin", map[string]any{
		"plugin_id":  dotnetexec.AssemblyPluginID,
		"action":     action,
		"timeout_ms": timeoutMS,
	})
	started := time.Now()
	resp, _, err := s.invokeDotNetExecPlugin(reqCtx, site, keys, pc, dotnetexec.AssemblyPluginID, args, timeoutMS+5000)
	if err != nil {
		return nil, err
	}
	durationMS := time.Since(started).Milliseconds()

	data := normalizeDotNetAssemblyData(resp.Data)
	status := "ok"
	errCode, errMsg := "", ""
	if !resp.OK || (resp.Data != nil && !ntlvAnyBool(resp.Data["ok"])) {
		status = "error"
		errCode = firstNonEmpty(resp.ErrorCode, ntlvString(resp.Data, "error_code"), "invocation_failed")
		errMsg = firstNonEmpty(resp.ErrorMessage, ntlvString(resp.Data, "error_message"))
	}
	respLevel := "success"
	if status != "ok" {
		respLevel = "error"
	}
	trace.add("response", respLevel, "Received dotnet.assembly response", map[string]any{
		"status":      status,
		"cache_hit":   resp.CacheHit,
		"duration_ms": durationMS,
		"error_code":  errCode,
	})

	if action == "unload" {
		if status == "ok" {
			s.updateDotNetAssemblyStateOnUnload(reqCtx, site.ID, pc, caps, in.AsmID, data)
		}
	} else if ntlvString(data, "asm_id") != "" {
		s.dotNetExecMu.Lock()
		rt := s.getOrCreateDotNetRuntimeLocked(site.ID)
		if rt.activeAssemblies == 0 {
			rt.activeAssemblies = 1
		}
		s.dotNetExecMu.Unlock()
		s.setDotNetPluginPinned(reqCtx, site.ID, pc, caps, dotnetexec.AssemblyPluginID, true)
	}

	targetSummary := firstNonEmpty(in.TypeName, summary)
	if action != "unload" && in.Method != "" && in.TypeName != "" {
		targetSummary = in.TypeName + "." + in.Method
	}
	if status == "ok" {
		trace.add("complete", "success", ".NET assembly "+action+" completed", map[string]any{
			"target":      targetSummary,
			"duration_ms": durationMS,
		})
	} else {
		trace.add("error", "error", ".NET assembly "+action+" failed", map[string]any{
			"error_code":    errCode,
			"error_message": errMsg,
		})
	}
	env := &DotNetExecEnvelope{
		Panel:         dotnetexec.PanelAssembly,
		Action:        action,
		Source:        dotNetExecActorSource(actor, "run_dotnet_assembly"),
		PluginID:      dotnetexec.AssemblyPluginID,
		PluginVer:     dotnetexec.PluginVersion,
		RunID:         trace.runID,
		HostID:        ntlvString(data, "host_id"),
		Status:        status,
		TargetSummary: targetSummary,
		CacheHit:      resp.CacheHit,
		DurationMS:    durationMS,
		Truncated:     ntlvAnyBool(data["truncated"]),
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		Data:          data,
		Logs:          trace.logs(),
	}
	s.persistDotNetExecHistory(ctx, site.ID, env, map[string]any{
		"action":      action,
		"asm_id":      in.AsmID,
		"artifact_id": in.ArtifactID,
		"type_name":   in.TypeName,
		"method":      in.Method,
		"args":        in.Args,
		"parent":      parent,
		"force":       in.Force,
	})
	s.logActivityWithDetails(ctx, actor, actName, site.ID, targetSummary, activityDecisionForExecCode(errCode), firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary:   ".NET assembly " + action,
		Params:    map[string]any{"action": action, "asm_id": in.AsmID, "type_name": in.TypeName, "method": in.Method, "force": in.Force},
		AuthScope: authScope,
		Result:    map[string]any{"status": status, "error_code": errCode},
		HighRisk:  true,
	})
	return env, nil
}

func decodeSnippetDiagnostics(raw any) []DotNetSnippetDiagnostic {
	items := ntlvMapSlice(raw)
	out := make([]DotNetSnippetDiagnostic, 0, len(items))
	for _, m := range items {
		out = append(out, DotNetSnippetDiagnostic{
			Severity: strings.ToLower(firstNonEmpty(ntlvString(m, "severity"), "error")),
			ID:       firstNonEmpty(ntlvString(m, "id"), ntlvString(m, "code")),
			Line:     ntlvAnyInt(m["line"]),
			UserLine: ntlvAnyInt(m["user_line"]),
			Column:   ntlvAnyInt(m["column"]),
			Message:  ntlvString(m, "message"),
		})
	}
	return out
}

func (s *Service) prepareSnippetPluginArgs(
	action string,
	mode string,
	source string,
	body string,
	imports []string,
	references []string,
	includeAppRefs *bool,
	className string,
	compileTimeoutMS uint32,
	allowedRoots []string,
) (map[string]any, error) {
	normMode := strings.ToLower(strings.TrimSpace(mode))
	if normMode == "" {
		normMode = "body"
	}
	if normMode != "body" && normMode != "class" {
		return nil, dotnetexec.NewError("invalid_input", fmt.Sprintf("unsupported snippet mode %q: must be body or class", mode))
	}

	effectiveSource := source
	if normMode == "body" && strings.TrimSpace(effectiveSource) == "" {
		effectiveSource = body
	}
	if strings.TrimSpace(effectiveSource) == "" {
		return nil, dotnetexec.NewError("invalid_input", "snippet source is required")
	}

	cleanImports, err := dotnetexec.NormalizeImports(imports)
	if err != nil {
		return nil, err
	}

	var cleanRefs []string
	for _, r := range references {
		ref := strings.TrimSpace(r)
		if ref == "" {
			continue
		}
		if !strings.HasPrefix(strings.ToLower(ref), "bnd_") {
			if cerr := dotnetexec.CheckAllowedRoots(ref, allowedRoots); cerr != nil {
				return nil, cerr
			}
		}
		cleanRefs = append(cleanRefs, ref)
	}

	args := map[string]any{
		"action":             action,
		"mode":               normMode,
		"source":             effectiveSource,
		"compile_timeout_ms": int(dotnetexec.ClampSnippetCompileTimeoutMS(compileTimeoutMS)),
	}
	if len(cleanImports) > 0 {
		args["imports"] = cleanImports
	}
	if len(cleanRefs) > 0 {
		args["references"] = cleanRefs
	}
	if includeAppRefs != nil {
		args["include_app_references"] = *includeAppRefs
	}
	if strings.TrimSpace(className) != "" {
		args["entry_class"] = strings.TrimSpace(className)
	}
	applyDotNetAllowedRootsArg(args, allowedRoots)
	return args, nil
}

func extractSnippetAssemblyBytes(dataMap map[string]any) []byte {
	if dataMap == nil {
		return nil
	}
	if b, ok := dataMap["assembly_bytes"].([]byte); ok && len(b) > 0 {
		return b
	}
	if b64 := ntlvString(dataMap, "assembly_bytes_b64"); b64 != "" {
		if decoded, derr := base64.StdEncoding.DecodeString(b64); derr == nil && len(decoded) > 0 {
			return decoded
		}
	}
	return nil
}

func (s *Service) CompileDotNetSnippet(ctx context.Context, actor Actor, siteID string, in DotNetSnippetCompileInput) (*DotNetExecEnvelope, error) {
	actName := "dotnet.code_exec.snippet"
	if actor.Type == "mcp" {
		actName = "mcp.compile_dotnet_snippet"
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeCodeExecManage, nil)
	if _, err := s.ensureDotNetSite(ctx, siteID); err != nil {
		s.logDotNetExecDeny(ctx, actor, actName, siteID, in.ClassName, authScope, ".NET snippet compile rejected", err)
		return nil, err
	}
	allowedRoots := allowedRootsFromScope(authScope)
	args, err := s.prepareSnippetPluginArgs("compile", in.Mode, in.Source, in.Body, in.Imports, in.References, in.IncludeAppReferences, in.ClassName, in.TimeoutMS, allowedRoots)
	if err != nil {
		s.logDotNetExecDeny(ctx, actor, actName, siteID, in.ClassName, authScope, ".NET snippet compile invalid input", err)
		return nil, err
	}

	compileTimeout := dotnetexec.ClampSnippetCompileTimeoutMS(in.TimeoutMS)
	trace := newPluginRunTrace()
	trace.add("prepare", "info", "Preparing .NET snippet compilation", map[string]any{
		"mode":               args["mode"],
		"compile_timeout_ms": compileTimeout,
		"reference_count":    len(in.References),
	})

	call, err := s.newRemotePluginClient(ctx, siteID, max(s.pingTimeout, time.Duration(compileTimeout)*time.Millisecond+15*time.Second))
	if err != nil {
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	trace.add("dispatch", "info", "Dispatching dotnet.snippet compile", map[string]any{
		"plugin_id":  dotnetexec.SnippetPluginID,
		"timeout_ms": compileTimeout,
	})
	started := time.Now()
	resp, caps, err := s.invokeDotNetExecPlugin(reqCtx, site, keys, pc, dotnetexec.SnippetPluginID, args, compileTimeout+5000)
	if err != nil {
		return nil, err
	}
	durationMS := time.Since(started).Milliseconds()

	dataMap := resp.Data
	engine := firstNonEmpty(ntlvString(dataMap, "backend"), s.defaultDotNetCompilerEngine(site.ID, caps))

	status := "ok"
	errCode, errMsg := "", ""
	if !resp.OK || !ntlvAnyBool(dataMap["ok"]) {
		status = "error"
		errCode = firstNonEmpty(resp.ErrorCode, ntlvString(dataMap, "error_code"), "compile_failed")
		errMsg = firstNonEmpty(resp.ErrorMessage, ntlvString(dataMap, "error_message"))
	}
	if errCode == "roslyn_not_installed" || errCode == "compiler_unavailable" {
		s.dotNetExecMu.Lock()
		rt := s.getOrCreateDotNetRuntimeLocked(site.ID)
		rt.roslynInstalled = false
		s.dotNetExecMu.Unlock()
	} else if engine == "roslyn" {
		s.dotNetExecMu.Lock()
		rt := s.getOrCreateDotNetRuntimeLocked(site.ID)
		rt.roslynInstalled = true
		s.dotNetExecMu.Unlock()
	}
	if caps != nil && engine == "roslyn" && status == "ok" {
		s.setDotNetPluginPinned(reqCtx, site.ID, pc, caps, dotnetexec.SnippetPluginID, true)
	}

	asmBytes := extractSnippetAssemblyBytes(dataMap)
	truncated := ntlvAnyBool(dataMap["truncated"])

	compileData := DotNetSnippetCompileData{
		Mode:            firstNonEmpty(ntlvString(dataMap, "mode"), ntlvAnyString(args["mode"])),
		CompilerEngine:  engine,
		AssemblyName:    ntlvString(dataMap, "assembly_name"),
		PrimaryType:     ntlvString(dataMap, "entry_class"),
		SizeBytes:       ntlvAnyInt(dataMap["size_bytes"]),
		SHA256:          ntlvString(dataMap, "sha256"),
		BodyStartLine:   ntlvAnyInt(dataMap["user_line_offset"]) + 1,
		GeneratedSource: ntlvString(dataMap, "generated_source"),
		Diagnostics:     decodeSnippetDiagnostics(dataMap["diagnostics"]),
		CompileMS:       firstNonZeroInt64(ntlvAnyInt64(dataMap["compile_ms"]), durationMS),
	}
	if len(asmBytes) > 0 {
		if compileData.SizeBytes == 0 {
			compileData.SizeBytes = len(asmBytes)
		}
		if compileData.SHA256 == "" {
			compileData.SHA256 = dotnetexec.SHA256Hex(asmBytes)
		}
		art := s.cacheDotNetExecArtifact(site.ID, compileData.AssemblyName, compileData.PrimaryType, asmBytes)
		compileData.ArtifactID = art.ID
		if len(asmBytes) <= dotNetSnippetMaxInlineAssemblyBytes {
			compileData.AssemblyBytesB64 = base64.StdEncoding.EncodeToString(asmBytes)
			if encoded, merr := json.Marshal(compileData); merr == nil && len(encoded) > dotNetSnippetMaxDataBytes {
				compileData.AssemblyBytesB64 = ""
				truncated = true
			}
		} else {
			truncated = true
		}
	}

	respLevel := "success"
	if status != "ok" {
		respLevel = "error"
	}
	trace.add("response", respLevel, "Received dotnet.snippet compile response", map[string]any{
		"status":      status,
		"cache_hit":   resp.CacheHit,
		"duration_ms": durationMS,
		"error_code":  errCode,
	})
	trace.add("compile", respLevel, "Compiled C# snippet ("+engine+")", map[string]any{
		"engine":      engine,
		"mode":        compileData.Mode,
		"compile_ms":  compileData.CompileMS,
		"size_bytes":  compileData.SizeBytes,
		"artifact_id": compileData.ArtifactID,
		"diagnostics": len(compileData.Diagnostics),
		"truncated":   truncated,
	})
	if status == "ok" {
		trace.add("complete", "success", ".NET snippet compilation completed", map[string]any{
			"artifact_id": compileData.ArtifactID,
			"duration_ms": durationMS,
		})
	} else {
		trace.add("error", "error", ".NET snippet compilation failed", map[string]any{
			"error_code":    errCode,
			"error_message": errMsg,
		})
	}

	targetSummary := firstNonEmpty(compileData.PrimaryType, compileData.Mode, "snippet")
	env := &DotNetExecEnvelope{
		Panel:         dotnetexec.PanelSnippet,
		Action:        "compile",
		Source:        dotNetExecActorSource(actor, "compile_dotnet_snippet"),
		PluginID:      dotnetexec.SnippetPluginID,
		PluginVer:     dotnetexec.PluginVersion,
		RunID:         trace.runID,
		HostID:        ntlvString(dataMap, "host_id"),
		Status:        status,
		TargetSummary: targetSummary,
		CacheHit:      resp.CacheHit,
		DurationMS:    durationMS,
		Truncated:     truncated,
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		Data:          compileData,
		Logs:          trace.logs(),
	}
	s.persistDotNetExecHistory(ctx, site.ID, env, map[string]any{
		"mode":   args["mode"],
		"source": args["source"],
	})
	s.logActivityWithDetails(ctx, actor, actName, site.ID, targetSummary, activityDecisionForExecCode(errCode), firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary:   "Compiled .NET C# snippet (" + engine + ")",
		Params:    map[string]any{"mode": args["mode"], "class_name": in.ClassName},
		AuthScope: authScope,
		Result:    map[string]any{"status": status, "artifact_id": compileData.ArtifactID, "error_code": errCode},
	})
	return env, nil
}

func firstNonZeroInt64(vals ...int64) int64 {
	for _, v := range vals {
		if v != 0 {
			return v
		}
	}
	return 0
}

func (s *Service) RunDotNetSnippet(ctx context.Context, actor Actor, siteID string, in DotNetSnippetRunInput) (*DotNetExecEnvelope, error) {
	actName := "dotnet.code_exec.snippet"
	if actor.Type == "mcp" {
		actName = "mcp.run_dotnet_snippet"
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, ScopeCodeExecManage, nil)
	if _, err := s.ensureDotNetSite(ctx, siteID); err != nil {
		s.logDotNetExecDeny(ctx, actor, actName, siteID, in.ClassName, authScope, ".NET snippet run rejected", err)
		return nil, err
	}
	allowedRoots := allowedRootsFromScope(authScope)
	args, err := s.prepareSnippetPluginArgs("run", in.Mode, in.Source, in.Body, in.Imports, in.References, in.IncludeAppReferences, in.ClassName, in.TimeoutMS, allowedRoots)
	if err != nil {
		s.logDotNetExecDeny(ctx, actor, actName, siteID, in.ClassName, authScope, ".NET snippet run invalid input", err)
		return nil, err
	}
	execTimeout := dotnetexec.ClampSnippetExecTimeoutMS(firstNonZeroUint32(in.ExecTimeoutMS, in.TimeoutMS))
	args["timeout_ms"] = int(execTimeout)
	if strings.TrimSpace(in.Method) != "" {
		args["method"] = strings.TrimSpace(in.Method)
	}
	if len(in.Args) > 0 {
		args["args"] = in.Args
	}
	if len(in.Params) > 0 {
		args["params"] = in.Params
	}
	if in.AllowDefaultToString {
		args["allow_default_to_string"] = true
	}
	switch {
	case in.CaptureConsole != nil:
		args["capture_console"] = *in.CaptureConsole
	case args["mode"] != "body":
		args["capture_console"] = true
	default:
		args["capture_console"] = strings.Contains(in.Body, "Console.") || strings.Contains(in.Source, "Console.")
	}

	compileTimeout := dotnetexec.ClampSnippetCompileTimeoutMS(in.TimeoutMS)
	trace := newPluginRunTrace()
	trace.add("prepare", "info", "Preparing .NET snippet run", map[string]any{
		"mode":               args["mode"],
		"method":             strings.TrimSpace(in.Method),
		"capture_console":    args["capture_console"],
		"compile_timeout_ms": compileTimeout,
		"exec_timeout_ms":    execTimeout,
	})

	totalWait := max(s.pingTimeout, time.Duration(compileTimeout+execTimeout)*time.Millisecond+15*time.Second)
	call, err := s.newRemotePluginClient(ctx, siteID, totalWait)
	if err != nil {
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	trace.add("dispatch", "info", "Dispatching dotnet.snippet run", map[string]any{
		"plugin_id":  dotnetexec.SnippetPluginID,
		"timeout_ms": compileTimeout + execTimeout,
	})
	started := time.Now()
	resp, caps, err := s.invokeDotNetExecPlugin(reqCtx, site, keys, pc, dotnetexec.SnippetPluginID, args, compileTimeout+execTimeout+5000)
	if err != nil {
		return nil, err
	}
	durationMS := time.Since(started).Milliseconds()

	dataMap := resp.Data
	engine := firstNonEmpty(ntlvString(dataMap, "backend"), s.defaultDotNetCompilerEngine(site.ID, caps))

	status := "ok"
	errCode, errMsg := "", ""
	if !resp.OK || !ntlvAnyBool(dataMap["ok"]) {
		status = "error"
		errCode = firstNonEmpty(resp.ErrorCode, ntlvString(dataMap, "error_code"), "invocation_failed")
		errMsg = firstNonEmpty(resp.ErrorMessage, ntlvString(dataMap, "error_message"))
	}
	if errCode == "roslyn_not_installed" || errCode == "compiler_unavailable" {
		s.dotNetExecMu.Lock()
		rt := s.getOrCreateDotNetRuntimeLocked(site.ID)
		rt.roslynInstalled = false
		s.dotNetExecMu.Unlock()
	} else if engine == "roslyn" {
		s.dotNetExecMu.Lock()
		rt := s.getOrCreateDotNetRuntimeLocked(site.ID)
		rt.roslynInstalled = true
		s.dotNetExecMu.Unlock()
		if caps != nil {
			s.setDotNetPluginPinned(reqCtx, site.ID, pc, caps, dotnetexec.SnippetPluginID, true)
		}
	}

	compileData := DotNetSnippetCompileData{
		Mode:            firstNonEmpty(ntlvString(dataMap, "mode"), ntlvAnyString(args["mode"])),
		CompilerEngine:  engine,
		AssemblyName:    ntlvString(dataMap, "assembly_name"),
		PrimaryType:     ntlvString(dataMap, "entry_class"),
		SizeBytes:       ntlvAnyInt(dataMap["size_bytes"]),
		SHA256:          ntlvString(dataMap, "sha256"),
		BodyStartLine:   ntlvAnyInt(dataMap["user_line_offset"]) + 1,
		GeneratedSource: ntlvString(dataMap, "generated_source"),
		Diagnostics:     decodeSnippetDiagnostics(dataMap["diagnostics"]),
		CompileMS:       ntlvAnyInt64(dataMap["compile_ms"]),
	}
	asmBytes := extractSnippetAssemblyBytes(dataMap)
	truncated := ntlvAnyBool(dataMap["truncated"])
	if len(asmBytes) > 0 {
		if compileData.SizeBytes == 0 {
			compileData.SizeBytes = len(asmBytes)
		}
		if compileData.SHA256 == "" {
			compileData.SHA256 = dotnetexec.SHA256Hex(asmBytes)
		}
		art := s.cacheDotNetExecArtifact(site.ID, compileData.AssemblyName, compileData.PrimaryType, asmBytes)
		compileData.ArtifactID = art.ID
		if len(asmBytes) <= dotNetSnippetMaxInlineAssemblyBytes {
			compileData.AssemblyBytesB64 = base64.StdEncoding.EncodeToString(asmBytes)
		} else {
			truncated = true
		}
	}

	runData := DotNetSnippetRunData{
		Compile:          compileData,
		TypeName:         firstNonEmpty(ntlvString(dataMap, "type_name"), ntlvString(dataMap, "entry_class")),
		Method:           firstNonEmpty(ntlvString(dataMap, "method"), in.Method),
		TimedOut:         errCode == "timeout" || ntlvAnyBool(dataMap["timed_out"]),
		Result:           ntlvString(dataMap, "result"),
		ResultType:       ntlvString(dataMap, "result_type"),
		BufferedOutput:   firstNonEmpty(ntlvString(dataMap, "output"), ntlvString(dataMap, "buffered_output")),
		Stdout:           ntlvString(dataMap, "stdout"),
		Stderr:           ntlvString(dataMap, "stderr"),
		Truncated:        truncated,
		ExceptionType:    firstNonEmpty(ntlvString(dataMap, "exception_type"), ntlvString(dataMap, "exception_class")),
		ExceptionMessage: ntlvString(dataMap, "exception_message"),
		StackTrace:       ntlvString(dataMap, "stack_trace"),
		ExecMS:           firstNonZeroInt64(ntlvAnyInt64(dataMap["exec_ms"]), durationMS),
	}
	if runData.Compile.AssemblyBytesB64 != "" {
		if encoded, merr := json.Marshal(runData); merr == nil && len(encoded) > dotNetSnippetMaxDataBytes {
			runData.Compile.AssemblyBytesB64 = ""
			runData.Truncated = true
		}
	}

	respLevel := "success"
	if status != "ok" {
		respLevel = "error"
	}
	trace.add("compile", respLevel, "Compiled C# snippet ("+engine+")", map[string]any{
		"engine":      engine,
		"mode":        runData.Compile.Mode,
		"compile_ms":  runData.Compile.CompileMS,
		"artifact_id": runData.Compile.ArtifactID,
		"diagnostics": len(runData.Compile.Diagnostics),
	})
	trace.add("response", respLevel, "Received dotnet.snippet run response", map[string]any{
		"status":      status,
		"cache_hit":   resp.CacheHit,
		"duration_ms": durationMS,
		"exec_ms":     runData.ExecMS,
		"timed_out":   runData.TimedOut,
		"error_code":  errCode,
	})
	if status == "ok" {
		trace.add("complete", "success", ".NET snippet execution completed", map[string]any{
			"type_name":   runData.TypeName,
			"method":      runData.Method,
			"duration_ms": durationMS,
		})
	} else {
		trace.add("error", "error", ".NET snippet execution failed", map[string]any{
			"error_code":    errCode,
			"error_message": errMsg,
		})
	}

	targetSummary := firstNonEmpty(runData.TypeName, compileData.Mode, "snippet")
	env := &DotNetExecEnvelope{
		Panel:         dotnetexec.PanelSnippet,
		Action:        "run",
		Source:        dotNetExecActorSource(actor, "run_dotnet_snippet"),
		PluginID:      dotnetexec.SnippetPluginID,
		PluginVer:     dotnetexec.PluginVersion,
		RunID:         trace.runID,
		HostID:        ntlvString(dataMap, "host_id"),
		Status:        status,
		TargetSummary: targetSummary,
		CacheHit:      resp.CacheHit,
		DurationMS:    durationMS,
		Truncated:     runData.Truncated,
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		Data:          runData,
		Logs:          trace.logs(),
	}
	s.persistDotNetExecHistory(ctx, site.ID, env, map[string]any{
		"mode":   args["mode"],
		"source": args["source"],
		"method": in.Method,
		"args":   in.Args,
		"params": in.Params,
	})
	s.logActivityWithDetails(ctx, actor, actName, site.ID, targetSummary, activityDecisionForExecCode(errCode), firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary:   "Executed .NET C# snippet (" + engine + ")",
		Params:    map[string]any{"mode": args["mode"], "method": in.Method},
		AuthScope: authScope,
		Result:    map[string]any{"status": status, "error_code": errCode},
		HighRisk:  true,
	})
	return env, nil
}

func firstNonZeroUint32(vals ...uint32) uint32 {
	for _, v := range vals {
		if v != 0 {
			return v
		}
	}
	return 0
}

func (s *Service) ManageDotNetCompiler(ctx context.Context, actor Actor, siteID string, in DotNetCompilerManageInput) (*DotNetExecEnvelope, error) {
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "" {
		action = "status"
	}
	var pluginAction string
	switch action {
	case "status", "compiler_status":
		action = "status"
		pluginAction = "compiler_status"
	case "install", "compiler_install":
		action = "install"
		pluginAction = "compiler_install"
	case "uninstall", "compiler_uninstall":
		action = "uninstall"
		pluginAction = "compiler_uninstall"
	default:
		return nil, dotnetexec.NewError("invalid_input", fmt.Sprintf("unsupported compiler action %q: must be status, install, or uninstall", in.Action))
	}

	actName := "dotnet.code_exec.inspect"
	scope := ScopeCodeExecRead
	if action != "status" {
		actName = "dotnet.code_exec.compiler_install"
		scope = ScopeCodeExecManage
	}
	if actor.Type == "mcp" {
		actName = "mcp.manage_dotnet_compiler"
	}
	authScope := s.buildActivityAuthScope(ctx, actor, siteID, scope, nil)
	if _, err := s.ensureDotNetSite(ctx, siteID); err != nil {
		s.logDotNetExecDeny(ctx, actor, actName, siteID, action, authScope, ".NET compiler manage rejected", err)
		return nil, err
	}

	trace := newPluginRunTrace()
	trace.add("prepare", "info", "Preparing .NET compiler "+action, map[string]any{
		"action": action,
		"force":  in.Force,
	})

	call, err := s.newRemotePluginClient(ctx, siteID, max(s.fileTimeout, 60*time.Second))
	if err != nil {
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	caps, err := pc.Capabilities(reqCtx)
	if err != nil {
		return nil, err
	}
	s.observeDotNetSiteCaps(site.ID, caps)

	args := map[string]any{"action": pluginAction}
	packAvail, packPath, packSHA, _, _ := inspectLocalRoslynPack(in.PackPath)

	if action == "install" {
		if !caps.Capabilities.BlobStage || !caps.Capabilities.HostCtx {
			return nil, dotnetexec.NewError("connector_upgrade_required", "Roslyn compiler pack install requires blob_stage and host_ctx on connector")
		}
		var packBytes []byte
		if strings.TrimSpace(in.PackBase64) != "" {
			packBytes, err = dotnetexec.DecodePayload(in.PackBase64, "", dotnetexec.MaxRoslynPackBytes)
			if err != nil {
				return nil, err
			}
			packAvail = true
			packSHA = dotnetexec.SHA256Hex(packBytes)
		} else {
			avail, p, sha, raw, ierr := inspectLocalRoslynPack(in.PackPath)
			if ierr != nil || !avail || len(raw) == 0 {
				if derr, ok := errors.AsType[*dotnetexec.Error](ierr); ok {
					return nil, derr
				}
				return nil, dotnetexec.NewError("not_found", fmt.Sprintf("Roslyn compiler pack not found (set %s or place roslyn-net8.zip under ~/.noone/assets/dotnet-code-exec/roslyn-net8/)", roslynPackEnvVar))
			}
			packAvail, packPath, packSHA, packBytes = avail, p, sha, raw
		}
		blobID, uerr := pc.UploadBlob(reqCtx, packBytes, session.ComputePluginSHA256(packBytes), 300000)
		if uerr != nil {
			trace.add("error", "error", "Roslyn compiler pack blob staging failed", map[string]any{
				"size_bytes": len(packBytes),
				"error":      uerr.Error(),
			})
			return nil, uerr
		}
		trace.add("stage", "info", "Staged Roslyn compiler pack via blob_stage", map[string]any{
			"blob_id":    blobID,
			"size_bytes": len(packBytes),
			"chunks":     blobChunkCount(len(packBytes)),
			"sha256":     packSHA,
		})
		args["blob_id"] = blobID
		args["sha256"] = packSHA
		if in.Force {
			args["force"] = true
		}
	} else if action == "uninstall" && in.Force {
		args["force"] = true
	}

	trace.add("dispatch", "info", "Dispatching dotnet.snippet "+pluginAction, map[string]any{
		"plugin_id": dotnetexec.SnippetPluginID,
		"action":    pluginAction,
	})
	started := time.Now()
	resp, caps, err := s.invokeDotNetExecPlugin(reqCtx, site, keys, pc, dotnetexec.SnippetPluginID, args, 60000)
	if err != nil {
		return nil, err
	}
	durationMS := time.Since(started).Milliseconds()

	dataMap := resp.Data
	status := "ok"
	errCode, errMsg := "", ""
	if !resp.OK || !ntlvAnyBool(dataMap["ok"]) {
		status = "error"
		errCode = firstNonEmpty(resp.ErrorCode, ntlvString(dataMap, "error_code"), "compiler_manage_failed")
		errMsg = firstNonEmpty(resp.ErrorMessage, ntlvString(dataMap, "error_message"))
	}

	installed := ntlvAnyBool(dataMap["installed"])
	engine := firstNonEmpty(ntlvString(dataMap, "backend"), s.defaultDotNetCompilerEngine(site.ID, caps))
	respLevel := "success"
	if status != "ok" {
		respLevel = "error"
	}
	trace.add("response", respLevel, "Received dotnet.snippet "+pluginAction+" response", map[string]any{
		"status":      status,
		"engine":      engine,
		"installed":   installed,
		"cache_hit":   resp.CacheHit,
		"duration_ms": durationMS,
		"error_code":  errCode,
	})
	if status == "ok" {
		if engine == "roslyn" || action != "status" {
			s.dotNetExecMu.Lock()
			rt := s.getOrCreateDotNetRuntimeLocked(site.ID)
			rt.roslynInstalled = installed
			s.dotNetExecMu.Unlock()
			if engine == "roslyn" {
				s.setDotNetPluginPinned(reqCtx, site.ID, pc, caps, dotnetexec.SnippetPluginID, installed)
			}
		}
		trace.add("complete", "success", ".NET compiler "+action+" completed", map[string]any{
			"engine":      engine,
			"installed":   installed,
			"duration_ms": durationMS,
		})
	} else {
		trace.add("error", "error", ".NET compiler "+action+" failed", map[string]any{
			"error_code":    errCode,
			"error_message": errMsg,
		})
	}

	outData := map[string]any{
		"installed":        installed,
		"compiler_engine":  engine,
		"compiler_version": ntlvString(dataMap, "compiler_version"),
		"assembly_count":   ntlvAnyInt(dataMap["assembly_count"]),
		"loaded_bytes":     ntlvAnyInt64(dataMap["loaded_bytes"]),
		"pack_available":   packAvail,
		"pack_path":        packPath,
		"pack_sha256":      packSHA,
		"unloaded":         action == "uninstall" && status == "ok",
	}

	env := &DotNetExecEnvelope{
		Panel:         dotnetexec.PanelSnippet,
		Action:        "compiler_" + action,
		Source:        dotNetExecActorSource(actor, "manage_dotnet_compiler"),
		PluginID:      dotnetexec.SnippetPluginID,
		PluginVer:     dotnetexec.PluginVersion,
		RunID:         trace.runID,
		HostID:        ntlvString(dataMap, "host_id"),
		Status:        status,
		TargetSummary: engine + ":" + action,
		CacheHit:      resp.CacheHit,
		DurationMS:    durationMS,
		ErrorCode:     errCode,
		ErrorMessage:  errMsg,
		Data:          outData,
		Logs:          trace.logs(),
	}
	s.persistDotNetExecHistory(ctx, site.ID, env, map[string]any{
		"action":    action,
		"pack_path": packPath,
		"force":     in.Force,
	})
	s.logActivityWithDetails(ctx, actor, actName, site.ID, env.TargetSummary, activityDecisionForExecCode(errCode), firstNonEmpty(errCode, "ok"), &store.ActivityDetails{
		Summary:   ".NET compiler " + action,
		Params:    map[string]any{"action": action},
		AuthScope: authScope,
		Result:    map[string]any{"status": status, "installed": installed, "error_code": errCode},
		HighRisk:  action != "status",
	})
	return env, nil
}
