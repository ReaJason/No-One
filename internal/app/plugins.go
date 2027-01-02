package app

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"time"

	"noone/internal/assets"
	"noone/internal/cmdexec"
	"noone/internal/comm/envelope"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/dbmanager"
	"noone/internal/desktopscreenshot"
	"noone/internal/diag"
	"noone/internal/dotnetcontainer"
	"noone/internal/dotnetexec"
	"noone/internal/fsmanager"
	"noone/internal/httpdownload"
	"noone/internal/httprepeater"
	"noone/internal/javacontainer"
	"noone/internal/javaexec"
	"noone/internal/javainspector"
	"noone/internal/linuxaudit"
	"noone/internal/portscan"
	"noone/internal/privilege"
	"noone/internal/procnet"
	"noone/internal/recon"
	"noone/internal/store"
)

const ArchivePackPluginVer = "1.1.0"

func BuiltinPluginVersion(pluginID string) (string, error) {
	return builtinPluginVersion(pluginID)
}

func isKnownBuiltinPlugin(pluginID string) bool {
	_, err := builtinPluginVersion(pluginID)
	return err == nil
}

func builtinPluginVersion(pluginID string) (string, error) {
	switch pluginID {
	case diag.DiagPluginID:
		return diag.DiagPluginVersion, nil
	case fsmanager.PluginID:
		return fsmanager.PluginVer, nil
	case cmdexec.PluginID:
		return cmdexec.PluginVer, nil
	case portscan.PluginID:
		return portscan.PluginVer, nil
	case recon.PluginID:
		return recon.PluginVer, nil
	case procnet.PluginID:
		return procnet.PluginVer, nil
	case httprepeater.PluginID:
		return httprepeater.PluginVer, nil
	case httpdownload.PluginID:
		return httpdownload.PluginVer, nil
	case javacontainer.PluginID:
		return javacontainer.PluginVer, nil
	case dotnetcontainer.PluginID,
		dotnetcontainer.InternalProbePluginID,
		dotnetcontainer.InternalAspNetFrameworkID,
		dotnetcontainer.InternalMVCID,
		dotnetcontainer.InternalAspNetCoreID:
		return dotnetcontainer.PluginVer, nil
	case assets.PluginIDDotNetConfigAudit:
		return "1.0.0", nil
	case dotnetexec.AssemblyPluginID,
		dotnetexec.SnippetPluginID,
		dotnetexec.InteropPluginID,
		dotnetexec.BundlePluginID:
		return dotnetexec.PluginVersion, nil
	case javainspector.PluginID:
		return javainspector.PluginVer, nil
	case assets.PluginIDArchivePack:
		return ArchivePackPluginVer, nil
	case assets.PluginIDDesktopScreenshot:
		return desktopscreenshot.PluginVer, nil
	case assets.PluginIDBytecodeLoader:
		return javaexec.BytecodePluginVer, nil
	case assets.PluginIDMemoryDump:
		return javainspector.MemoryDumpPluginVer, nil
	case assets.PluginIDShiroKey:
		return "1.0.0", nil
	case privilege.PluginID:
		return privilege.PluginVer, nil
	case assets.PluginIDLinuxPrivAudit:
		return linuxaudit.PluginVer, nil
	case dbmanager.PluginID:
		return dbmanager.PluginVer, nil
	case dbmanager.InspectorPluginID:
		return dbmanager.InspectorPluginVer, nil
	default:
		return "", fmt.Errorf("%w: unknown builtin plugin %q", ErrInvalidInput, pluginID)
	}
}

func desktopScreenshotTargetSupportError(runtime string, target assets.TargetProfile) error {
	runtimeName := strings.ToLower(strings.TrimSpace(runtime))
	switch runtimeName {
	case "java":
		return nil
	case "dotnet":
		if target.OSFamily != assets.OSWindows {
			return desktopscreenshot.NewUnsupportedPlatform(runtime, target.OSFamily)
		}
		return nil
	default:
		return desktopscreenshot.NewUnsupportedRuntime(runtime)
	}
}

func desktopScreenshotDescriptorUnsupportedReason(runtime string, target assets.TargetProfile) string {
	switch strings.ToLower(strings.TrimSpace(runtime)) {
	case "java":
		return ""
	case "dotnet":
		switch target.OSFamily {
		case assets.OSWindows:
			return ""
		case "":
			return desktopscreenshot.ReasonTargetOSUnknown
		default:
			return desktopscreenshot.CodeUnsupportedPlatform
		}
	default:
		return desktopscreenshot.CodeUnsupportedRuntime
	}
}

func (s *Service) preflightDesktopScreenshotExec(ctx context.Context, siteID, pluginID string) error {
	if pluginID != assets.PluginIDDesktopScreenshot {
		return nil
	}
	site, err := s.store.GetSite(ctx, siteID)
	if err != nil {
		return err
	}
	runtimeName := strings.ToLower(strings.TrimSpace(site.Runtime))
	if runtimeName != "java" && runtimeName != "dotnet" {
		return desktopscreenshot.NewUnsupportedRuntime(site.Runtime)
	}
	target, err := s.resolveSiteTargetProfile(ctx, site, nil)
	if err != nil {
		return err
	}
	if err := desktopScreenshotTargetSupportError(site.Runtime, target); err != nil {
		return err
	}
	if _, err := assets.ResolvePluginArtifact(pluginID, target); err != nil {
		if errors.Is(err, assets.ErrUnsupportedRuntime) {
			if targetErr := desktopScreenshotTargetSupportError(site.Runtime, target); targetErr != nil {
				return targetErr
			}
			if runtimeName == "dotnet" {
				return desktopscreenshot.NewUnsupportedPlatform(site.Runtime, target.OSFamily)
			}
			return desktopscreenshot.NewUnsupportedRuntime(site.Runtime)
		}
		return err
	}
	return nil
}

func (s *Service) resolveBuiltinPluginArtifact(ctx context.Context, site *store.Site, keys envelope.DerivedKeys, sess session.EndpointSession, pluginID string) (payload []byte, entry, pluginVer, variantID string, err error) {
	pluginVer, err = builtinPluginVersion(pluginID)
	if err != nil {
		return nil, "", "", "", err
	}
	var resolved assets.ResolvedPluginArtifact
	if pluginID == diag.DiagPluginID {
		// diag.sys_info always uses the minimum-version universal baseline; skip extra capability probe and snapshot lookup.
		resolved, err = assets.ResolveBaselinePluginArtifact(pluginID, site.Runtime)
	} else {
		var target assets.TargetProfile
		target, err = s.resolveSiteTargetProfile(ctx, site, sess)
		if err != nil {
			return nil, "", "", "", err
		}
		resolved, err = assets.ResolvePluginArtifact(pluginID, target)
	}
	if err != nil {
		return nil, "", "", "", err
	}
	payload = resolved.Payload
	entry = resolved.Spec.Entry
	variantID = resolved.Spec.VariantID

	if !strings.EqualFold(site.Runtime, "java") {
		return payload, entry, pluginVer, variantID, nil
	}
	payload, err = s.getOrRandomizeJavaPayload(site, keys, pluginID, variantID, payload)
	if err != nil {
		return nil, "", "", "", err
	}
	return payload, entry, pluginVer, variantID, nil
}

const (
	PluginCategoryBuiltin   = "builtin"
	PluginCategoryExtension = "extension"
)

func BuiltinPluginCategory(pluginID string) string {
	switch strings.TrimSpace(pluginID) {
	case assets.PluginIDMemoryDump,
		assets.PluginIDBytecodeLoader,
		assets.PluginIDShiroKey,
		assets.PluginIDArchivePack,
		assets.PluginIDHTTPDownload,
		assets.PluginIDDesktopScreenshot,
		assets.PluginIDDotNetConfigAudit,
		assets.PluginIDLinuxPrivAudit:
		return PluginCategoryExtension
	default:
		return PluginCategoryBuiltin
	}
}

type BuiltinPluginDescriptor struct {
	PluginID          string `json:"plugin_id"`
	PluginVer         string `json:"plugin_ver"`
	Category          string `json:"category"`
	Variant           string `json:"variant,omitempty"`
	Description       string `json:"description"`
	Supported         bool   `json:"supported"`
	UnsupportedReason string `json:"unsupported_reason,omitempty"`
	SizeBytes         int    `json:"size_bytes"`
	Loaded            bool   `json:"loaded"`
	// ArgsSchema drives typed, conditional plugin forms and local argument
	// validation. It is absent for legacy plugins that keep bespoke forms.
	ArgsSchema []PluginArgDefinition `json:"args_schema,omitempty"`
}

type SitePluginsResponse struct {
	Runtime             string                     `json:"runtime"`
	CacheMode           string                     `json:"cache_mode"`
	CacheCount          int                        `json:"cache_count"`
	ConnectorCacheCount int                        `json:"connector_cache_count"`
	CacheCap            int                        `json:"cache_cap"`
	CacheBytes          int64                      `json:"cache_bytes"`
	CacheMaxBytes       int64                      `json:"cache_max_bytes"`
	MaxPayloadBytes     int64                      `json:"max_payload_bytes"`
	Plugins             []session.CachedPluginInfo `json:"plugins"`
	Builtins            []BuiltinPluginDescriptor  `json:"builtins"`
}

type LoadSitePluginInput struct {
	BuiltinID     string `json:"builtin_id,omitempty"`
	PluginID      string `json:"plugin_id,omitempty"`
	PluginVer     string `json:"plugin_ver,omitempty"`
	Entry         string `json:"entry,omitempty"`
	PayloadBase64 string `json:"payload_base64,omitempty"`
}

type ExecSitePluginInput struct {
	BuiltinID     string            `json:"builtin_id,omitempty"`
	PluginID      string            `json:"plugin_id"`
	PluginVer     string            `json:"plugin_ver,omitempty"`
	Entry         string            `json:"entry,omitempty"`
	PayloadBase64 string            `json:"payload_base64,omitempty"`
	Cache         bool              `json:"cache,omitempty"`
	Args          map[string]string `json:"args,omitempty"`
	TimeoutMS     uint32            `json:"timeout_ms,omitempty"`
}

type ExecSitePluginResponse struct {
	Runtime    string              `json:"runtime"`
	PluginID   string              `json:"plugin_id"`
	PluginVer  string              `json:"plugin_ver"`
	CacheHit   bool                `json:"cache_hit"`
	DurationMS int64               `json:"duration_ms"`
	Result     map[string]string   `json:"result"`
	RunID      string              `json:"run_id,omitempty"`
	Status     string              `json:"status,omitempty"`
	StartedAt  string              `json:"started_at,omitempty"`
	FinishedAt string              `json:"finished_at,omitempty"`
	Logs       []PluginRunLogEntry `json:"logs,omitempty"`
}

func (s *Service) ListSitePlugins(ctx context.Context, actor Actor, siteID string) (*SitePluginsResponse, error) {
	call, err := s.newRemotePluginClient(ctx, siteID, s.pingTimeout)
	if err != nil {
		s.logActivity(ctx, actor, "plugin.list", siteID, "", "deny", errorCodeOf(err))
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, pc := call.ctx, call.site, call.sess

	resp, err := pc.PluginList(reqCtx)
	if err != nil {
		s.logActivity(ctx, actor, "plugin.list", site.ID, "", "allow", errorCodeOf(err))
		return nil, err
	}
	loadedSet := make(map[string]bool, len(resp.Plugins))
	for _, p := range resp.Plugins {
		loadedSet[p.PluginID] = true
		if javainspector.IsInternalPluginID(p.PluginID) {
			loadedSet[javainspector.PluginID] = true
		}
	}
	if loadedSet[assets.PluginIDJavaCodeExecHost] {
		kh := hex.EncodeToString(call.keys.Magic[:])
		s.mu.Lock()
		if cur := s.pluginClients[site.ID]; cur != nil && cur.keyHash == kh && cur.ep == site.Endpoint {
			for layerID := range cur.stagedHostLayers {
				if javainspector.IsInternalPluginID(layerID) {
					loadedSet[javainspector.PluginID] = true
				}
				if layerID == assets.PluginIDMemoryDump {
					loadedSet[assets.PluginIDMemoryDump] = true
				}
				if layerID == assets.PluginIDBytecodeLoader {
					loadedSet[assets.PluginIDBytecodeLoader] = true
				}
			}
		}
		s.mu.Unlock()
	}

	target, err := s.resolveSiteTargetProfile(reqCtx, site, pc)
	if err != nil {
		s.logActivity(ctx, actor, "plugin.list", site.ID, "", "allow", errorCodeOf(err))
		return nil, err
	}
	builtins := []BuiltinPluginDescriptor{}
	type bSpec struct {
		id   string
		ver  string
		desc string
	}
	specs := []bSpec{
		{diag.DiagPluginID, diag.DiagPluginVersion, "Cross-language host, runtime, memory, network, and environment telemetry"},
		{fsmanager.PluginID, fsmanager.PluginVer, "Remote directory listing, chunked upload/download, text/binary read & write"},
		{cmdexec.PluginID, cmdexec.PluginVer, "Remote command execution with working directory tracking and timeout enforcement"},
		{portscan.PluginID, portscan.PluginVer, "High-concurrency TCP risk port detection with compact binary wire encoding across all 5 runtimes"},
		{recon.PluginID, recon.PluginVer, "Unified DNS resolution (UDP/TCP or system resolver), TCP/UDP/ICMP probes, and SMB, NetBIOS, OXID, and MS17 protocol probes across all 5 runtimes"},
		{procnet.PluginID, procnet.PluginVer, "Process list and network port collection with PID correlation and gzip transport across all 5 runtimes"},
		{httprepeater.PluginID, httprepeater.PluginVer, "HTTP/HTTPS request builder and repeater executing from target host across all 5 runtimes"},
		{assets.PluginIDHTTPDownload, httpdownload.PluginVer, "Stream downloads to target disk with progress, cancellation, resume, proxy, TLS control, and SHA-256 verification across Java, PHP, .NET, and Node.js"},
		{javacontainer.PluginID, javacontainer.PluginVer, "Per-middleware Java container & framework component inspector and live unloader across Servlet containers, Spring MVC/WebFlux, Netty, and JVM Agents"},
		{dotnetcontainer.PluginID, dotnetcontainer.PluginVer, "Layered .NET IIS, ASP.NET Core, and MVC container component inspector and runtime remover"},
		{assets.PluginIDDotNetConfigAudit, "1.0.0", "Pure-managed .NET configuration, ProtectedConfiguration, machineKey, IDataProtection KeyRing, IIS app pool, and cloud/K8s posture audit"},
		{assets.PluginIDLinuxPrivAudit, linuxaudit.PluginVer, "Inspect Linux process capabilities, sensitive mounts, container sockets, SUID/sudoers, Kubernetes RBAC, and cloud IMDS endpoints"},
		{dotnetexec.AssemblyPluginID, dotnetexec.PluginVersion, "In-memory .NET assembly inspector, reflection invoker, and Main entry executor with collectible net8 ALC isolation"},
		{dotnetexec.SnippetPluginID, dotnetexec.PluginVersion, "Dynamic C# snippet compiler and executor using CodeDom on net35/net45 or staged Roslyn compiler pack on net8"},
		{dotnetexec.InteropPluginID, dotnetexec.PluginVersion, "DynamicMethod EmitCalli native library interop, unmanaged memory manager, and shared tools:interop lease bridge"},
		{dotnetexec.BundlePluginID, dotnetexec.PluginVersion, "Disk and in-memory .dll/.zip/.nupkg bundle loader, inspector, and cross-plugin resolver"},
		{javainspector.PluginID, javainspector.PluginVer, "Java runtime inspector for threads, bounded object graph search, classes & bytecode, heap diagnostics, and classloader hierarchy"},
		{assets.PluginIDArchivePack, ArchivePackPluginVer, "Compress, list, and safely extract ZIP archives across Java, PHP, .NET, and Node.js"},
		{assets.PluginIDDesktopScreenshot, desktopscreenshot.PluginVer, "Probe target graphical sessions and capture desktop PNG screenshots on Java and Windows .NET"},
		{assets.PluginIDMemoryDump, javainspector.MemoryDumpPluginVer, "Inspect Java memory/pools, capture HotSpot class histograms, and write HPROF heap dumps"},
		{assets.PluginIDBytecodeLoader, javaexec.BytecodePluginVer, "Load supplied class bytecode purely in memory and invoke a method, returning the result or exception"},
		{assets.PluginIDShiroKey, "1.0.0", "Read the live Apache Shiro rememberMe cipher key from memory and optionally replace it"},
		{dbmanager.PluginID, dbmanager.PluginVer, "Cross-language database management, query console, catalog inspection, row mutations, and exports across all 5 runtimes"},
		{dbmanager.InspectorPluginID, dbmanager.InspectorPluginVer, "Cross-language site database discovery for pools, framework configs, environment credentials, JDBC drivers, and local database files"},
	}
	for _, sp := range specs {
		if sp.id == dotnetcontainer.PluginID {
			supported := strings.EqualFold(site.Runtime, "dotnet")
			unsupportedReason := ""
			if !supported {
				unsupportedReason = "unsupported_runtime"
			}
			builtins = append(builtins, BuiltinPluginDescriptor{
				PluginID:          sp.id,
				PluginVer:         sp.ver,
				Category:          BuiltinPluginCategory(sp.id),
				Description:       sp.desc,
				Supported:         supported,
				UnsupportedReason: unsupportedReason,
				Loaded:            supported,
			})
			continue
		}
		var (
			resolvedArt       assets.ResolvedPluginArtifact
			aerr              error
			unsupportedReason string
		)
		if sp.id == assets.PluginIDDesktopScreenshot {
			unsupportedReason = desktopScreenshotDescriptorUnsupportedReason(site.Runtime, target)
		}
		if unsupportedReason == "" {
			resolvedArt, aerr = assets.ResolvePluginArtifact(sp.id, target)
		} else {
			aerr = assets.ErrUnsupportedRuntime
		}
		if aerr != nil && !errors.Is(aerr, assets.ErrUnsupportedRuntime) {
			s.logActivity(ctx, actor, "plugin.list", site.ID, "", "allow", errorCodeOf(aerr))
			return nil, aerr
		}
		if unsupportedReason == "" && errors.Is(aerr, assets.ErrUnsupportedRuntime) {
			unsupportedReason = "unsupported_runtime"
		}
		var variantID string
		var sizeBytes int
		if aerr == nil {
			variantID = resolvedArt.Spec.VariantID
			sizeBytes = len(resolvedArt.Payload)
		}
		builtins = append(builtins, BuiltinPluginDescriptor{
			PluginID:          sp.id,
			PluginVer:         sp.ver,
			Category:          BuiltinPluginCategory(sp.id),
			Variant:           variantID,
			Description:       sp.desc,
			Supported:         unsupportedReason == "" && aerr == nil,
			UnsupportedReason: unsupportedReason,
			SizeBytes:         sizeBytes,
			Loaded:            loadedSet[sp.id],
			ArgsSchema:        pluginArgsSchemaFor(sp.id),
		})
	}

	hiddenCount := 0
	var hiddenBytes int64
	plugins := make([]session.CachedPluginInfo, 0, len(resp.Plugins))
	for _, plugin := range resp.Plugins {
		if privilege.IsInternalPluginID(plugin.PluginID) || javacontainer.IsInternalPluginID(plugin.PluginID) || dotnetcontainer.IsInternalPluginID(plugin.PluginID) || javaexec.IsInternalPluginID(plugin.PluginID) || javainspector.IsInternalPluginID(plugin.PluginID) || isInternalDotNetNativePluginID(plugin.PluginID) {
			hiddenCount++
			hiddenBytes += plugin.SizeBytes
			continue
		}
		plugins = append(plugins, plugin)
	}
	cacheCount := resp.CacheCount
	if hiddenCount > 0 {
		cacheCount = max(0, cacheCount-hiddenCount)
	}
	cacheBytes := resp.CacheBytes
	if hiddenBytes > 0 {
		cacheBytes = max(0, cacheBytes-hiddenBytes)
	}
	s.logActivity(ctx, actor, "plugin.list", site.ID, "", "allow", "ok")
	out := &SitePluginsResponse{
		Runtime:             resp.Runtime,
		CacheMode:           resp.CacheMode,
		CacheCount:          cacheCount,
		ConnectorCacheCount: resp.CacheCount,
		CacheCap:            resp.CacheCap,
		CacheBytes:          cacheBytes,
		CacheMaxBytes:       resp.CacheMaxBytes,
		MaxPayloadBytes:     resp.MaxPayloadBytes,
		Plugins:             plugins,
		Builtins:            builtins,
	}
	s.recordPluginSnapshotCache(site.ID, out)
	return out, nil
}

func (s *Service) LoadSitePlugin(ctx context.Context, actor Actor, siteID string, in LoadSitePluginInput) (*session.PluginLoadResponse, error) {
	bid := strings.TrimSpace(in.BuiltinID)
	pid := strings.TrimSpace(in.PluginID)
	if privilege.IsInternalPluginID(bid) || privilege.IsInternalPluginID(pid) {
		err := internalPrivilegePluginError()
		s.logActivity(ctx, actor, "plugin.load", siteID, privilege.PluginID, "deny", err.Code)
		return nil, err
	}
	if javacontainer.IsInternalPluginID(bid) || javacontainer.IsInternalPluginID(pid) {
		err := fmt.Errorf("%w: internal java.container layer plugin cannot be loaded directly", ErrInvalidInput)
		s.logActivity(ctx, actor, "plugin.load", siteID, pid, "deny", errorCodeOf(err))
		return nil, err
	}
	if dotnetcontainer.IsInternalPluginID(bid) || dotnetcontainer.IsInternalPluginID(pid) {
		err := fmt.Errorf("%w: internal dotnet.container layer plugin cannot be loaded directly", ErrInvalidInput)
		targetID := pid
		if targetID == "" {
			targetID = bid
		}
		s.logActivity(ctx, actor, "plugin.load", siteID, targetID, "deny", errorCodeOf(err))
		return nil, err
	}
	if bid == dotnetcontainer.PluginID || pid == dotnetcontainer.PluginID {
		err := fmt.Errorf("%w: dotnet.container uses the dedicated .NET container API", ErrInvalidInput)
		s.logActivity(ctx, actor, "plugin.load", siteID, dotnetcontainer.PluginID, "deny", errorCodeOf(err))
		return nil, err
	}
	if javaexec.IsInternalPluginID(bid) || javaexec.IsInternalPluginID(pid) {
		err := &javaexec.Error{Code: "invalid_input", Message: "internal java.code_exec layer plugin cannot be loaded directly"}
		s.logActivity(ctx, actor, "plugin.load", siteID, pid, "deny", errorCodeOf(err))
		return nil, err
	}
	if isInternalDotNetNativePluginID(bid) || isInternalDotNetNativePluginID(pid) {
		err := fmt.Errorf("%w: internal dotnet.native_loader plugin cannot be loaded directly", ErrInvalidInput)
		s.logActivity(ctx, actor, "plugin.load", siteID, firstNonEmpty(pid, bid), "deny", errorCodeOf(err))
		return nil, err
	}
	if bid == "" && strings.TrimSpace(in.PayloadBase64) == "" && isKnownBuiltinPlugin(pid) {
		bid = pid
	}
	if javainspector.IsInternalPluginID(bid) || javainspector.IsInternalPluginID(pid) {
		err := &javainspector.Error{Code: "invalid_input", Message: "internal java.inspector layer plugin cannot be loaded directly"}
		s.logActivity(ctx, actor, "plugin.load", siteID, firstNonEmpty(pid, bid), "deny", errorCodeOf(err))
		return nil, err
	}
	if bid != "" {
		if preErr := s.preflightDesktopScreenshotExec(ctx, siteID, bid); preErr != nil {
			pluginVer, _ := builtinPluginVersion(bid)
			loadParams := map[string]any{
				"plugin_id":  bid,
				"plugin_ver": pluginVer,
				"builtin_id": bid,
			}
			s.recordPluginActionHistory(siteID, "load", bid, pluginVer, 0, loadParams, nil, preErr)
			s.logActivityWithDetails(ctx, actor, "plugin.load", siteID, bid, "deny", errorCodeOf(preErr), &store.ActivityDetails{
				Summary:    "Plugin load unsupported for target",
				Params:     loadParams,
				TargetPath: bid,
				Result:     errorResultDetails(preErr),
				HighRisk:   true,
			})
			return nil, preErr
		}
	}
	call, err := s.newRemotePluginClient(ctx, siteID, s.fileTimeout)
	if err != nil {
		s.logActivity(ctx, actor, "plugin.load", siteID, "", "deny", errorCodeOf(err))
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	var pluginID, pluginVer, entry, variantID string
	var payload []byte

	if bid != "" {
		pluginID = bid
		payload, entry, pluginVer, variantID, err = s.resolveBuiltinPluginArtifact(reqCtx, site, keys, pc, bid)
		if err != nil {
			if errors.Is(err, ErrInvalidInput) {
				return nil, err
			}
			if errors.Is(err, assets.ErrUnsupportedRuntime) {
				if bid == assets.PluginIDDesktopScreenshot {
					if targetErr := desktopScreenshotTargetSupportError(site.Runtime, assets.TargetProfile{}); targetErr != nil {
						return nil, targetErr
					}
					return nil, desktopscreenshot.NewUnsupportedPlatform(site.Runtime, "")
				}
				return nil, fmt.Errorf("%w: builtin %s not supported for runtime %s", ErrInvalidInput, bid, site.Runtime)
			}
			return nil, err
		}
	} else {
		pluginID = pid
		pluginVer = strings.TrimSpace(in.PluginVer)
		entry = strings.TrimSpace(in.Entry)
		if pluginID == "" || pluginVer == "" {
			return nil, fmt.Errorf("%w: plugin_id and plugin_ver are required", ErrInvalidInput)
		}
		rawB64 := strings.TrimSpace(in.PayloadBase64)
		if rawB64 == "" {
			return nil, fmt.Errorf("%w: payload_base64 is required", ErrInvalidInput)
		}
		payload, err = base64.StdEncoding.DecodeString(rawB64)
		if err != nil || len(payload) == 0 {
			return nil, fmt.Errorf("%w: invalid payload_base64", ErrInvalidInput)
		}
	}

	loadStarted := time.Now()
	resp, err := pc.PluginLoad(reqCtx, session.PluginLoadRequest{
		PluginID:  pluginID,
		PluginVer: pluginVer,
		Payload:   payload,
		Entry:     entry,
	})
	loadDurMS := time.Since(loadStarted).Milliseconds()
	loadParams := map[string]any{
		"plugin_id":     pluginID,
		"plugin_ver":    pluginVer,
		"builtin_id":    strings.TrimSpace(in.BuiltinID),
		"payload_bytes": len(payload),
	}
	if variantID != "" {
		loadParams["variant"] = variantID
	}
	if err != nil {
		s.recordPluginActionHistory(site.ID, "load", pluginID, pluginVer, loadDurMS, loadParams, nil, err)
		s.logActivityWithDetails(ctx, actor, "plugin.load", site.ID, pluginID, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Failed to load remote plugin",
			Params:     loadParams,
			TargetPath: pluginID,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	s.recordPluginActionHistory(site.ID, "load", resp.PluginID, resp.PluginVer, loadDurMS, loadParams, resp, nil)
	s.logActivityWithDetails(ctx, actor, "plugin.load", site.ID, pluginID, "allow", "ok", &store.ActivityDetails{
		Summary:    "Loaded remote plugin",
		Params:     loadParams,
		TargetPath: pluginID,
		Result: map[string]any{
			"plugin_id":      resp.PluginID,
			"plugin_ver":     resp.PluginVer,
			"already_loaded": resp.AlreadyLoaded,
			"evicted_count":  len(resp.Evicted),
		},
		HighRisk: true,
	})
	return resp, nil
}

func (s *Service) UnloadSitePlugin(ctx context.Context, actor Actor, siteID, pluginID string) (*session.PluginUnloadResponse, error) {
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return nil, fmt.Errorf("%w: plugin_id is required (or '*' to unload all)", ErrInvalidInput)
	}
	if privilege.IsInternalPluginID(pid) {
		err := internalPrivilegePluginError()
		s.logActivity(ctx, actor, "plugin.unload", siteID, pid, "deny", err.Code)
		return nil, err
	}
	if javacontainer.IsInternalPluginID(pid) {
		err := fmt.Errorf("%w: internal java.container layer plugin cannot be unloaded directly", ErrInvalidInput)
		s.logActivity(ctx, actor, "plugin.unload", siteID, pid, "deny", errorCodeOf(err))
		return nil, err
	}
	if dotnetcontainer.IsInternalPluginID(pid) {
		err := fmt.Errorf("%w: internal dotnet.container layer plugin cannot be unloaded directly", ErrInvalidInput)
		s.logActivity(ctx, actor, "plugin.unload", siteID, pid, "deny", errorCodeOf(err))
		return nil, err
	}
	if pid == dotnetcontainer.PluginID {
		err := fmt.Errorf("%w: dotnet.container uses the dedicated .NET container API", ErrInvalidInput)
		s.logActivity(ctx, actor, "plugin.unload", siteID, pid, "deny", errorCodeOf(err))
		return nil, err
	}
	if javaexec.IsInternalPluginID(pid) {
		err := &javaexec.Error{Code: "invalid_input", Message: "internal java.code_exec layer plugin cannot be unloaded directly"}
		s.logActivity(ctx, actor, "plugin.unload", siteID, pid, "deny", errorCodeOf(err))
		return nil, err
	}
	if javainspector.IsInternalPluginID(pid) {
		err := &javainspector.Error{Code: "invalid_input", Message: "internal java.inspector layer plugin cannot be unloaded directly"}
		s.logActivity(ctx, actor, "plugin.unload", siteID, pid, "deny", errorCodeOf(err))
		return nil, err
	}
	if pid == assets.PluginIDDotNetNativeHelper {
		err := fmt.Errorf("%w: internal dotnet.native_loader.helper plugin cannot be unloaded directly", ErrInvalidInput)
		s.logActivity(ctx, actor, "plugin.unload", siteID, pid, "deny", errorCodeOf(err))
		return nil, err
	}
	call, err := s.newRemotePluginClient(ctx, siteID, s.pingTimeout)
	if err != nil {
		s.logActivityWithDetails(ctx, actor, "plugin.unload", siteID, pid, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Plugin unload denied or failed",
			Params:     map[string]any{"plugin_id": pid},
			TargetPath: pid,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	if pid == dbmanager.PluginID || pid == "*" {
		s.closeRemoteSiteDatabaseSessions(ctx, site.ID)
	}

	s.mu.Lock()
	var hadRunner, hadHost bool
	if cached := s.pluginClients[site.ID]; cached != nil && cached.ep == site.Endpoint {
		_, hadRunner = cached.javaPayloads[assets.PluginIDJavaCodeExecSnippetRunner]
		_, hadHost = cached.javaPayloads[assets.PluginIDJavaCodeExecHost]
		if cached.codeExecHostID != "" {
			hadHost = true
		}
	}
	s.mu.Unlock()

	s.unpinDotNetExecPluginBeforeUnload(reqCtx, pc, pid)

	unloadStarted := time.Now()
	resp, err := pc.PluginUnload(reqCtx, pid)
	unloadDurMS := time.Since(unloadStarted).Milliseconds()
	if err == nil {
		s.resetDotNetExecStateOnUnload(site.ID, pid)
		if pid == dbmanager.PluginID || pid == "*" {
			s.cleanupSiteDatabaseLocal(site.ID)
		}
		if pid == javacontainer.PluginID {
			for _, auxID := range javacontainer.AllInternalPluginIDs {
				_, _ = pc.PluginUnload(reqCtx, auxID)
			}
		}
		if pid == "*" {
			for _, auxID := range dotnetcontainer.AllInternalPluginIDs {
				_, _ = pc.PluginUnload(reqCtx, auxID)
			}
			_, _ = pc.PluginUnload(reqCtx, assets.PluginIDDotNetNativeHelper)
			for _, auxID := range javainspector.AllInternalPluginIDs {
				_, _ = pc.PluginUnload(reqCtx, auxID)
			}
			s.cleanupSiteJavaExecArtifacts(site.ID)
		}
		switch pid {
		case javainspector.PluginID:
			for _, auxID := range javainspector.AllInternalPluginIDs {
				if auxResp, aerr := pc.PluginUnload(reqCtx, auxID); aerr == nil && auxResp != nil {
					resp.Unloaded += auxResp.Unloaded
				}
			}
			resp.Unloaded += s.unloadJavaExecHostLayersAndReclaimIfEmpty(reqCtx, site, keys, pc, hadHost, javainspector.AllInternalPluginIDs)
			s.mu.Lock()
			if cached := s.pluginClients[site.ID]; cached != nil {
				delete(cached.javaPayloads, javainspector.PluginID)
			}
			s.mu.Unlock()
		case assets.PluginIDMemoryDump:
			resp.Unloaded += s.unloadJavaExecHostLayersAndReclaimIfEmpty(reqCtx, site, keys, pc, hadHost, []string{assets.PluginIDMemoryDump})
		case javaexec.SnippetPluginID:
			if hadRunner {
				_, _ = pc.PluginUnload(reqCtx, assets.PluginIDJavaCodeExecSnippetRunner)
			}
			if hadHost {
				_, _ = s.invokeJavaExecHost(reqCtx, site, keys, pc, map[string]any{
					"action":   []byte("layer_unload"),
					"layer_id": []byte(javaexec.RunnerLayerID),
				}, 10000)
			}
			s.cleanupSiteJavaExecArtifacts(site.ID)
		case javaexec.JARPluginID:
			if hadHost {
				_, _ = s.invokeJavaExecHost(reqCtx, site, keys, pc, map[string]any{
					"action":   []byte("layer_unload"),
					"layer_id": []byte(javaexec.JARHostLayerID),
					"force":    []byte("1"),
				}, 10000)
			}
		case javaexec.JNAPluginID:
			if hadHost {
				_, _ = s.invokeJavaExecHost(reqCtx, site, keys, pc, map[string]any{
					"action":   []byte("layer_unload"),
					"layer_id": []byte(javaexec.JNAAdapterLayerID),
					"force":    []byte("1"),
				}, 15000)
			}
		case javaexec.NativeLoaderPluginID:
			if hadHost {
				_, _ = s.invokeJavaExecHost(reqCtx, site, keys, pc, map[string]any{
					"action":   []byte("layer_unload"),
					"layer_id": []byte(javaexec.NativeHelperID),
					"force":    []byte("1"),
				}, 15000)
			}
		case assets.PluginIDBytecodeLoader:
			resp.Unloaded += s.unloadJavaExecHostLayersAndReclaimIfEmpty(reqCtx, site, keys, pc, hadHost, []string{assets.PluginIDBytecodeLoader})
		case assets.PluginIDDotNetNativeLoader:
			if auxResp, aerr := pc.PluginUnload(reqCtx, assets.PluginIDDotNetNativeHelper); aerr == nil && auxResp != nil {
				resp.Unloaded += auxResp.Unloaded
			}
		default:
			if pid != "*" && strings.EqualFold(site.Runtime, "java") && hadHost {
				s.notifyJavaExecConsumerUnloaded(reqCtx, site, keys, pc, pid)
			}
		}
		s.mu.Lock()
		if cached := s.pluginClients[site.ID]; cached != nil {
			switch pid {
			case "*":
				clear(cached.javaPayloads)
				cached.probedJavaContainer = ""
				cached.probedJavaLayers = nil
				clear(cached.dotnetPayloads)
				cached.probedDotNetContainer = ""
				cached.probedDotNetLayers = nil
				cached.codeExecHostID = ""
				clear(cached.stagedHostLayers)
				clear(cached.loadedJarBytes)
				clear(cached.loadedJarSHA)
				clear(cached.loadedJarDiskPath)
				clear(cached.loadedJarMeta)
				s.javaExec.ClearPendingJarUploads(site.ID)
			case javaexec.SnippetPluginID:
				delete(cached.javaPayloads, pid)
				delete(cached.javaPayloads, assets.PluginIDJavaCodeExecSnippetRunner)
				delete(cached.stagedHostLayers, javaexec.RunnerLayerID)
			case javaexec.JARPluginID:
				delete(cached.javaPayloads, pid)
				delete(cached.javaPayloads, javaexec.JARHostLayerID)
				delete(cached.stagedHostLayers, javaexec.JARHostLayerID)
				clear(cached.loadedJarBytes)
				clear(cached.loadedJarSHA)
				clear(cached.loadedJarDiskPath)
				clear(cached.loadedJarMeta)
				s.javaExec.ClearPendingJarUploads(site.ID)
			case javaexec.JNAPluginID:
				delete(cached.javaPayloads, pid)
				delete(cached.javaPayloads, javaexec.JNAAdapterLayerID)
				delete(cached.stagedHostLayers, javaexec.JNAAdapterLayerID)
			case javaexec.NativeLoaderPluginID:
				delete(cached.javaPayloads, pid)
				delete(cached.javaPayloads, javaexec.NativeHelperID)
				delete(cached.stagedHostLayers, javaexec.NativeHelperID)
			case assets.PluginIDDotNetNativeLoader:
				delete(cached.dotnetPayloads, assets.PluginIDDotNetNativeLoader)
				delete(cached.dotnetPayloads, assets.PluginIDDotNetNativeHelper)
			case dotnetexec.AssemblyPluginID, dotnetexec.SnippetPluginID, dotnetexec.InteropPluginID, dotnetexec.BundlePluginID:
				delete(cached.dotnetPayloads, pid)
			case assets.PluginIDBytecodeLoader, javainspector.PluginID, assets.PluginIDMemoryDump:
				// Handled above with conditional empty-host reclamation.
			default:
				delete(cached.javaPayloads, pid)
				if pid == javacontainer.PluginID {
					for _, auxID := range javacontainer.AllInternalPluginIDs {
						delete(cached.javaPayloads, auxID)
					}
				}
			}
		}
		s.mu.Unlock()
	}
	if err != nil {
		s.recordPluginActionHistory(site.ID, "unload", pid, "", unloadDurMS, map[string]any{"plugin_id": pid}, nil, err)
		s.logActivityWithDetails(ctx, actor, "plugin.unload", site.ID, pid, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Plugin unload failed",
			Params:     map[string]any{"plugin_id": pid},
			TargetPath: pid,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	s.recordPluginActionHistory(site.ID, "unload", pid, "", unloadDurMS, map[string]any{"plugin_id": pid}, resp, nil)
	s.logActivityWithDetails(ctx, actor, "plugin.unload", site.ID, pid, "allow", "ok", &store.ActivityDetails{
		Summary:    "Unloaded remote plugin",
		Params:     map[string]any{"plugin_id": pid},
		TargetPath: pid,
		Result: map[string]any{
			"unloaded_count": resp.Unloaded,
		},
		HighRisk: true,
	})
	return resp, nil
}

func (s *Service) unloadJavaExecHostLayersAndReclaimIfEmpty(
	reqCtx context.Context,
	site *store.Site,
	keys envelope.DerivedKeys,
	pc session.EndpointSession,
	hadHost bool,
	layerIDs []string,
) int {
	unloadedCount := 0
	var hostEmptyReported bool
	if hadHost {
		for _, lid := range layerIDs {
			luResp, luErr := s.invokeJavaExecHost(reqCtx, site, keys, pc, map[string]any{
				"action":   []byte("layer_unload"),
				"layer_id": []byte(lid),
			}, 10000)
			if luErr == nil && luResp != nil && luResp.OK {
				luMap := ntlvStringMap(luResp.Data)
				if luMap["unloaded"] == "1" {
					unloadedCount++
				}
				hostEmptyReported = luMap["ok"] == "1" &&
					luMap["remaining_layers"] == "0" &&
					luMap["active_jars"] == "0" &&
					luMap["active_uploads"] == "0" &&
					luMap["active_tools"] == "0" &&
					(luMap["active_object_handles"] == "" || luMap["active_object_handles"] == "0")
			} else {
				hostEmptyReported = false
			}
		}
	}
	var unloadEmptyHost bool
	s.mu.Lock()
	if cached := s.pluginClients[site.ID]; cached != nil {
		for _, lid := range layerIDs {
			delete(cached.javaPayloads, lid)
			delete(cached.stagedHostLayers, lid)
		}
		if hostEmptyReported {
			unloadEmptyHost = len(cached.stagedHostLayers) == 0 &&
				len(cached.loadedJarBytes) == 0 &&
				len(cached.loadedJarSHA) == 0 &&
				!s.javaExec.HasPendingJarUploads(site.ID)
		}
	} else if hostEmptyReported {
		unloadEmptyHost = true
	}
	s.mu.Unlock()

	if unloadEmptyHost {
		_, _ = pc.PluginUnload(reqCtx, assets.PluginIDJavaCodeExecHost)
		s.mu.Lock()
		if cached := s.pluginClients[site.ID]; cached != nil {
			delete(cached.javaPayloads, assets.PluginIDJavaCodeExecHost)
			cached.codeExecHostID = ""
			clear(cached.stagedHostLayers)
			clear(cached.loadedJarBytes)
			clear(cached.loadedJarSHA)
			clear(cached.loadedJarDiskPath)
			clear(cached.loadedJarMeta)
			s.javaExec.ClearPendingJarUploads(site.ID)
		}
		s.mu.Unlock()
	}
	return unloadedCount
}

func execBytecodeParentKind(args map[string]string) string {
	pk := strings.ToLower(strings.TrimSpace(args["parent_kind"]))
	if pk != "" {
		return pk
	}
	rawParent := strings.TrimSpace(args["parent"])
	if rawParent == "" {
		return ""
	}
	if strings.HasPrefix(rawParent, "{") {
		var parsed javaexec.ParentSpec
		if json.Unmarshal([]byte(rawParent), &parsed) == nil {
			return strings.ToLower(strings.TrimSpace(parsed.Kind))
		}
		return ""
	}
	return strings.ToLower(rawParent)
}

func execBytecodeParentJarIDs(args map[string]string) []string {
	var list []string
	if v := strings.TrimSpace(args["parent_jar_ids"]); v != "" {
		list = append(list, v)
	}
	if rawParent := strings.TrimSpace(args["parent"]); strings.HasPrefix(rawParent, "{") {
		var parsed javaexec.ParentSpec
		if json.Unmarshal([]byte(rawParent), &parsed) == nil {
			list = append(list, parsed.EffectiveJarIDs()...)
		}
	}
	return javaexec.SplitJarIDRefs(args["parent_jar_id"], list)
}

func (s *Service) rejectInternalDirectPluginID(ctx context.Context, actor Actor, siteID, id string) error {
	var err error
	switch {
	case privilege.IsInternalPluginID(id):
		pErr := internalPrivilegePluginError()
		s.logActivity(ctx, actor, "plugin.exec", siteID, id, "deny", pErr.Code)
		return pErr
	case javacontainer.IsInternalPluginID(id):
		err = fmt.Errorf("%w: internal java.container layer plugin cannot be executed directly", ErrInvalidInput)
	case dotnetcontainer.IsInternalPluginID(id) || id == dotnetcontainer.PluginID:
		err = fmt.Errorf("%w: dotnet.container plugins cannot be executed through the generic plugin API", ErrInvalidInput)
	case javaexec.IsInternalPluginID(id):
		err = &javaexec.Error{Code: "invalid_input", Message: "internal java.code_exec layer plugin cannot be executed directly"}
	case javainspector.IsInternalPluginID(id):
		err = &javainspector.Error{Code: "invalid_input", Message: "internal java.inspector layer plugin cannot be executed directly"}
	case isInternalDotNetNativePluginID(id):
		err = fmt.Errorf("%w: internal dotnet.native_loader plugin cannot be executed directly", ErrInvalidInput)
	default:
		return nil
	}
	s.logActivity(ctx, actor, "plugin.exec", siteID, id, "deny", errorCodeOf(err))
	return err
}

func (s *Service) resolveAndValidateDirectPluginID(ctx context.Context, actor Actor, siteID, builtinID, pluginID string) (string, string, error) {
	bid := strings.TrimSpace(builtinID)
	pid := strings.TrimSpace(pluginID)
	if bid != "" {
		if pid == "" {
			pid = bid
		} else if pid != bid {
			if err := s.rejectInternalDirectPluginID(ctx, actor, siteID, bid); err != nil {
				return "", "", err
			}
			return "", "", fmt.Errorf("%w: plugin_id %q must match builtin_id %q", ErrInvalidInput, pid, bid)
		}
	}
	if pid == "" {
		return "", "", fmt.Errorf("%w: plugin_id is required", ErrInvalidInput)
	}
	if err := s.rejectInternalDirectPluginID(ctx, actor, siteID, pid); err != nil {
		return "", "", err
	}
	return bid, pid, nil
}

type pluginExecPlan struct {
	bid                 string
	pid                 string
	pluginVer           string
	entry               string
	payload             []byte
	hasInlinePayload    bool
	effectiveCache      bool
	forceInline         bool
	timeoutMS           uint32
	args                map[string]string
	nonBodyInlineForced bool
	bytecodeOnHost      bool
	memDumpOnHost       bool
	stagedUploadID      string
	stagedOnHost        bool
	bytecodeAuthScope   *store.ActivityAuthScope
}

func buildPluginExecPlan(in ExecSitePluginInput, bid, pid string) (*pluginExecPlan, error) {
	var payload []byte
	rawPayload := strings.TrimSpace(in.PayloadBase64)
	if bid == "" {
		if rawPayload != "" {
			var err error
			payload, err = base64.StdEncoding.DecodeString(rawPayload)
			if err != nil {
				return nil, fmt.Errorf("%w: invalid payload_base64", ErrInvalidInput)
			}
		} else if isKnownBuiltinPlugin(pid) {
			bid = pid
		}
	}
	hasInlinePayload := len(payload) > 0
	timeoutMS := in.TimeoutMS
	if timeoutMS == 0 && (pid == assets.PluginIDBytecodeLoader || pid == assets.PluginIDMemoryDump) {
		if rawTO := strings.TrimSpace(in.Args["timeout_ms"]); rawTO != "" {
			if parsed, perr := strconv.ParseUint(rawTO, 10, 32); perr == nil && parsed > 0 {
				timeoutMS = uint32(parsed)
			}
		}
	}
	if timeoutMS == 0 && (bid != "" || pid == assets.PluginIDBytecodeLoader) {
		timeoutMS = builtinPluginExecDefaultTimeoutMS(pid)
	}
	if timeoutMS == 0 {
		timeoutMS = 10000
	}
	if pid == assets.PluginIDBytecodeLoader && timeoutMS < 100 {
		timeoutMS = 100
	}
	if timeoutMS > maxPluginExecTimeoutMS(pid) {
		timeoutMS = maxPluginExecTimeoutMS(pid)
	}
	return &pluginExecPlan{
		bid:              bid,
		pid:              pid,
		pluginVer:        strings.TrimSpace(in.PluginVer),
		entry:            strings.TrimSpace(in.Entry),
		payload:          payload,
		hasInlinePayload: hasInlinePayload,
		effectiveCache:   bid != "" || in.Cache || !hasInlinePayload,
		forceInline:      hasInlinePayload && !in.Cache,
		timeoutMS:        timeoutMS,
		args:             in.Args,
	}, nil
}

func (s *Service) recordRejectedPluginExec(ctx context.Context, actor Actor, siteID string, plan *pluginExecPlan, trace *pluginRunTrace, targetPath, summary string, authScope *store.ActivityAuthScope, extraParams map[string]any, rejErr error) {
	params := map[string]any{
		"builtin_id": plan.bid,
		"plugin_id":  plan.pid,
		"plugin_ver": plan.pluginVer,
		"arg_keys":   sortedMapKeys(plan.args),
		"run_id":     trace.runID,
	}
	maps.Copy(params, extraParams)
	s.recordPluginActionHistory(siteID, "exec", plan.pid, plan.pluginVer, 0, map[string]any{
		"plugin_id":  plan.pid,
		"plugin_ver": plan.pluginVer,
		"builtin_id": plan.bid,
		"args":       plan.args,
		"cache":      plan.effectiveCache,
		"timeout_ms": plan.timeoutMS,
		"run_id":     trace.runID,
		"run_log":    trace.logs(),
	}, nil, rejErr)
	s.logActivityWithDetails(ctx, actor, "plugin.exec", siteID, targetPath, "deny", errorCodeOf(rejErr), &store.ActivityDetails{
		Summary:    summary,
		Params:     params,
		TargetPath: targetPath,
		AuthScope:  authScope,
		Result:     errorResultDetails(rejErr),
		HighRisk:   true,
	})
}

func (s *Service) preflightSitePluginExec(ctx context.Context, actor Actor, siteID string, plan *pluginExecPlan, trace *pluginRunTrace) error {
	normalizedArgs, normErr := normalizePluginArgs(plan.pid, plan.args)
	if normErr != nil {
		trace.add("error", "error", "Plugin arguments rejected", map[string]any{
			"error_code":    errorCodeOf(normErr),
			"error_message": normErr.Error(),
		})
		denyParams := map[string]any{
			"plugin_id":     plan.pid,
			"plugin_ver":    plan.pluginVer,
			"arg_keys":      sortedMapKeys(plan.args),
			"payload_bytes": len(plan.payload),
			"cache":         plan.effectiveCache,
			"timeout_ms":    plan.timeoutMS,
			"arg_error":     normErr.Error(),
		}
		if plan.bid != "" {
			denyParams["builtin_id"] = plan.bid
		}
		s.recordPluginActionHistory(siteID, "exec", plan.pid, plan.pluginVer, 0, map[string]any{
			"plugin_id":  plan.pid,
			"plugin_ver": plan.pluginVer,
			"args":       plan.args,
			"run_id":     trace.runID,
			"run_log":    trace.logs(),
		}, nil, normErr)
		s.logActivityWithDetails(ctx, actor, "plugin.exec", siteID, plan.pid, "deny", errorCodeOf(normErr), &store.ActivityDetails{
			Summary:    "Plugin argument validation failed",
			Params:     denyParams,
			TargetPath: plan.pid,
			Result:     errorResultDetails(normErr),
			HighRisk:   true,
		})
		return normErr
	}
	plan.args = normalizedArgs

	if plan.bid != "" {
		if preErr := s.preflightDesktopScreenshotExec(ctx, siteID, plan.bid); preErr != nil {
			trace.add("error", "error", "Plugin execution rejected before target dispatch", map[string]any{
				"builtin_id":    plan.bid,
				"error_code":    errorCodeOf(preErr),
				"error_message": preErr.Error(),
			})
			s.recordRejectedPluginExec(ctx, actor, siteID, plan, trace, plan.pid, "Plugin execution unsupported for target", nil, nil, preErr)
			return preErr
		}
	}
	if plan.bid == assets.PluginIDDesktopScreenshot {
		allowedRoots := desktopscreenshot.ParseAllowedRoots(plan.args["allowed_roots"])
		if pathErr := desktopscreenshot.ValidateCaptureAllowedRoots(plan.args["action"], plan.args["output_path"], allowedRoots); pathErr != nil {
			trace.add("error", "error", "Desktop screenshot path rejected before target dispatch", map[string]any{
				"builtin_id":    plan.bid,
				"error_code":    errorCodeOf(pathErr),
				"reason_code":   desktopscreenshot.ReasonCodeOf(pathErr),
				"error_message": pathErr.Error(),
			})
			outputPath := strings.TrimSpace(plan.args["output_path"])
			s.recordRejectedPluginExec(
				ctx, actor, siteID, plan, trace, outputPath,
				"Desktop screenshot path rejected by allowed_roots boundary",
				s.buildActivityAuthScope(ctx, actor, siteID, ScopePluginManage, allowedRoots),
				map[string]any{
					"output_path":   outputPath,
					"reason_code":   desktopscreenshot.ReasonCodeOf(pathErr),
					"error_message": pathErr.Error(),
				},
				pathErr,
			)
			return pathErr
		}
	}
	if plan.pid == assets.PluginIDDotNetConfigAudit {
		configPath := strings.TrimSpace(plan.args["config_path"])
		if configPath != "" && strings.TrimSpace(plan.args["allowed_roots"]) != "" {
			allowedRoots := parseCommaNewlineAllowedRoots(plan.args["allowed_roots"])
			if len(allowedRoots) > 0 {
				if pathErr := fsmanager.CheckAllowedRoots(configPath, allowedRoots); pathErr != nil {
					trace.add("error", "error", ".NET config audit config_path rejected before target dispatch", map[string]any{
						"builtin_id":    plan.bid,
						"config_path":   configPath,
						"error_code":    errorCodeOf(pathErr),
						"error_message": pathErr.Error(),
					})
					s.recordRejectedPluginExec(
						ctx, actor, siteID, plan, trace, configPath,
						".NET config audit config_path rejected by allowed_roots boundary",
						s.buildActivityAuthScope(ctx, actor, siteID, ScopePluginManage, allowedRoots),
						map[string]any{
							"config_path":   configPath,
							"error_message": pathErr.Error(),
						},
						pathErr,
					)
					return pathErr
				}
			}
		}
	}
	return nil
}

func (s *Service) resolveBuiltinExecArtifact(ctx, reqCtx context.Context, actor Actor, site *store.Site, keys envelope.DerivedKeys, pc session.EndpointSession, plan *pluginExecPlan, execParams map[string]any, trace *pluginRunTrace) error {
	if plan.bid == "" {
		return nil
	}
	payload, entry, pluginVer, variantID, err := s.resolveBuiltinPluginArtifact(reqCtx, site, keys, pc, plan.bid)
	if err != nil {
		if errors.Is(err, assets.ErrUnsupportedRuntime) {
			if plan.bid == assets.PluginIDDesktopScreenshot {
				if targetErr := desktopScreenshotTargetSupportError(site.Runtime, assets.TargetProfile{}); targetErr != nil {
					err = targetErr
				} else {
					err = desktopscreenshot.NewUnsupportedPlatform(site.Runtime, "")
				}
			} else {
				err = fmt.Errorf("%w: builtin %s not supported for runtime %s", ErrInvalidInput, plan.bid, site.Runtime)
			}
		}
		trace.add("error", "error", "Failed to resolve builtin plugin artifact", map[string]any{
			"builtin_id":    plan.bid,
			"runtime":       site.Runtime,
			"error_code":    errorCodeOf(err),
			"error_message": err.Error(),
		})
		s.recordPluginActionHistory(site.ID, "exec", plan.pid, plan.pluginVer, 0, map[string]any{
			"plugin_id":  plan.pid,
			"plugin_ver": plan.pluginVer,
			"builtin_id": plan.bid,
			"args":       plan.args,
			"cache":      plan.effectiveCache,
			"timeout_ms": plan.timeoutMS,
			"run_id":     trace.runID,
			"run_log":    trace.logs(),
		}, nil, err)
		s.logActivityWithDetails(ctx, actor, "plugin.exec", site.ID, plan.pid, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Plugin execution failed to resolve builtin artifact",
			Params:     execParams,
			TargetPath: plan.pid,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return err
	}
	plan.payload = payload
	plan.entry = entry
	plan.pluginVer = pluginVer
	plan.effectiveCache = true
	plan.forceInline = false
	if plan.bid == javainspector.PluginID {
		plan.effectiveCache = false
		plan.forceInline = true
	}
	execParams["plugin_ver"] = pluginVer
	execParams["payload_bytes"] = len(payload)
	if variantID != "" {
		execParams["variant"] = variantID
	}
	trace.add("artifact", "info", "Plugin artifact ready", map[string]any{
		"plugin_id":     plan.pid,
		"plugin_ver":    pluginVer,
		"variant":       variantID,
		"payload_bytes": len(payload),
		"builtin_id":    plan.bid,
	})
	return nil
}

func decodeLargeBytecodeForChunking(rawB64, rawHex string) []byte {
	decoded, _, err := javaexec.DecodeClassBytes(rawB64, rawHex, javaexec.MaxBytecodeTotalBytes)
	if err != nil || len(decoded) <= javaexec.MaxBytecodeInlineBytes {
		return nil
	}
	return decoded
}

func (s *Service) prepareBytecodeAndHostExec(ctx, reqCtx context.Context, actor Actor, site *store.Site, keys envelope.DerivedKeys, pc session.EndpointSession, plan *pluginExecPlan, args, execParams, execReqRecord map[string]any, trace *pluginRunTrace) (uint32, error) {
	bytecodeParentKind := ""
	if plan.pid == assets.PluginIDBytecodeLoader {
		bytecodeParentKind = execBytecodeParentKind(plan.args)
	}
	parentNeedsHost := plan.pid == assets.PluginIDBytecodeLoader && (bytecodeParentKind == "jar" || bytecodeParentKind == "jars" || bytecodeParentKind == "loader")
	kh := hex.EncodeToString(keys.Magic[:])
	s.mu.Lock()
	curClient := s.pluginClients[site.ID]
	hostResident := curClient != nil && curClient.keyHash == kh && curClient.ep == site.Endpoint && curClient.codeExecHostID != ""
	s.mu.Unlock()
	plan.bytecodeOnHost = parentNeedsHost || (plan.bid == assets.PluginIDBytecodeLoader && !plan.hasInlinePayload && strings.EqualFold(site.Runtime, "java") && hostResident)
	plan.memDumpOnHost = plan.bid == assets.PluginIDMemoryDump && !plan.hasInlinePayload && strings.EqualFold(site.Runtime, "java")

	if plan.pid != assets.PluginIDBytecodeLoader {
		return plan.timeoutMS, nil
	}
	rpcTimeoutMS := plan.timeoutMS + 4000
	plan.bytecodeAuthScope = s.buildActivityAuthScope(ctx, actor, site.ID, ScopePluginManage, nil)
	allowedRoots := allowedRootsFromScope(plan.bytecodeAuthScope)
	if len(allowedRoots) > 0 {
		args["allowed_roots"] = []byte(strings.Join(allowedRoots, "\n"))
	}
	actionVal := strings.ToLower(strings.TrimSpace(plan.args["action"]))
	if actionVal != "" && actionVal != "exec" && actionVal != "invoke" && actionVal != "run" {
		return rpcTimeoutMS, nil
	}
	args["timeout_ms"] = []byte(strconv.FormatUint(uint64(plan.timeoutMS), 10))
	jarIDs := execBytecodeParentJarIDs(plan.args)
	if bytecodeParentKind == "jar" || bytecodeParentKind == "jars" || (bytecodeParentKind == "" && len(jarIDs) > 0 && len(allowedRoots) > 0) {
		if args["parent_kind"] == nil && bytecodeParentKind != "" {
			args["parent_kind"] = []byte(bytecodeParentKind)
		}
		if len(jarIDs) > 0 {
			args["parent_jar_id"] = []byte(strings.Join(jarIDs, ","))
			shas := make([]string, len(jarIDs))
			hasSHA := false
			for i, jid := range jarIDs {
				if len(allowedRoots) > 0 {
					if cerr := s.checkCachedDiskJarAllowedRoots(site.ID, jid, allowedRoots); cerr != nil {
						trace.add("error", "error", "Bytecode parent JAR outside allowed_roots", map[string]any{
							"jar_id":        jid,
							"error_code":    errorCodeOf(cerr),
							"error_message": cerr.Error(),
						})
						s.recordRejectedPluginExec(ctx, actor, site.ID, plan, trace, jid, "Java bytecode parent JAR outside allowed_roots", plan.bytecodeAuthScope, map[string]any{"parent_jar_id": jid}, cerr)
						s.recordMirroredBytecodeExecHistory(site.ID, actor, plan.pluginVer, trace.runID, plan.args, nil, cerr)
						return 0, cerr
					}
				}
				expectedSHA := s.lookupLoadedJarSHA(site.ID, jid)
				if len(allowedRoots) > 0 && (expectedSHA == "" || !s.isKnownAllowedJarHandle(site.ID, jid, allowedRoots)) {
					hostSHA, herr := s.lookupParentJarSHAFromHost(reqCtx, site, keys, pc, jid, allowedRoots)
					if herr != nil {
						code := errorCodeOf(herr)
						trace.add("error", "error", "Bytecode parent JAR validation failed", map[string]any{
							"jar_id":        jid,
							"error_code":    code,
							"error_message": herr.Error(),
						})
						if code == "path_not_allowed" {
							s.recordRejectedPluginExec(ctx, actor, site.ID, plan, trace, jid, "Java bytecode parent JAR outside allowed_roots", plan.bytecodeAuthScope, map[string]any{"parent_jar_id": jid}, herr)
						} else {
							execReqRecord["run_log"] = trace.logs()
							s.recordPluginActionHistory(site.ID, "exec", plan.pid, plan.pluginVer, 0, execReqRecord, nil, herr)
							s.logActivityWithDetails(ctx, actor, "plugin.exec", site.ID, jid, "allow", code, &store.ActivityDetails{
								Summary:    "Java bytecode parent JAR validation failed",
								Params:     execParams,
								TargetPath: jid,
								AuthScope:  plan.bytecodeAuthScope,
								Result:     errorResultDetails(herr),
								HighRisk:   true,
							})
						}
						s.recordMirroredBytecodeExecHistory(site.ID, actor, plan.pluginVer, trace.runID, plan.args, nil, herr)
						return 0, herr
					}
					if hostSHA != "" {
						expectedSHA = hostSHA
					}
				}
				if expectedSHA != "" {
					shas[i] = expectedSHA
					hasSHA = true
				}
			}
			if args["expected_parent_jar_sha256"] == nil && hasSHA {
				args["expected_parent_jar_sha256"] = []byte(strings.Join(shas, ","))
			}
		}
	}
	rawB64 := strings.TrimSpace(plan.args["class_bytes_b64"])
	rawHex := strings.TrimSpace(plan.args["class_bytes_hex"])
	if rawB64 == "" && rawHex == "" {
		return rpcTimeoutMS, nil
	}
	decoded := decodeLargeBytecodeForChunking(rawB64, rawHex)
	if len(decoded) == 0 {
		return rpcTimeoutMS, nil
	}
	var (
		uid   string
		upErr error
	)
	if plan.bytecodeOnHost {
		uid, upErr = s.uploadChunkedBytecodeHostLayer(reqCtx, site, keys, pc, plan.pluginVer, decoded, plan.timeoutMS)
	} else {
		uid, upErr = s.uploadChunkedBytecode(reqCtx, pc, plan.pluginVer, plan.payload, plan.entry, plan.forceInline, decoded, plan.timeoutMS)
	}
	if upErr != nil {
		trace.add("error", "error", "Chunked bytecode upload failed", map[string]any{
			"error_code":    errorCodeOf(upErr),
			"error_message": upErr.Error(),
		})
		execReqRecord["run_log"] = trace.logs()
		s.recordPluginActionHistory(site.ID, "exec", plan.pid, plan.pluginVer, 0, execReqRecord, nil, upErr)
		s.recordMirroredBytecodeExecHistory(site.ID, actor, plan.pluginVer, trace.runID, plan.args, nil, upErr)
		s.logActivityWithDetails(ctx, actor, "plugin.exec", site.ID, plan.pid, "allow", errorCodeOf(upErr), &store.ActivityDetails{
			Summary:    "Plugin execution failed during chunked bytecode upload",
			Params:     execParams,
			TargetPath: plan.pid,
			Result:     errorResultDetails(upErr),
			HighRisk:   true,
		})
		return 0, upErr
	}
	plan.stagedUploadID = uid
	plan.stagedOnHost = plan.bytecodeOnHost
	delete(args, "class_bytes_b64")
	delete(args, "class_bytes_hex")
	args["upload_id"] = []byte(uid)
	trace.add("artifact", "info", "Staged large bytecode via chunked assembly", map[string]any{
		"upload_id":   uid,
		"total_bytes": len(decoded),
		"chunk_bytes": javaexec.BytecodeChunkBytes,
	})
	return rpcTimeoutMS, nil
}

func (s *Service) invokeSitePluginRemote(ctx, reqCtx context.Context, actor Actor, site *store.Site, keys envelope.DerivedKeys, pc session.EndpointSession, plan *pluginExecPlan, args map[string]any, rpcTimeoutMS uint32, execParams, execReqRecord map[string]any, trace *pluginRunTrace) (*session.PluginExecResponse, error) {
	execStarted := time.Now()
	var (
		resp *session.PluginExecResponse
		err  error
	)
	switch {
	case plan.bytecodeOnHost:
		resp, err = s.invokeJavaExecHostLayer(reqCtx, site, keys, pc, assets.PluginIDBytecodeLoader, plan.pluginVer, args, rpcTimeoutMS)
	case plan.memDumpOnHost:
		resp, err = s.invokeJavaExecHostLayer(reqCtx, site, keys, pc, assets.PluginIDMemoryDump, plan.pluginVer, args, rpcTimeoutMS)
	default:
		resp, err = pc.InvokePlugin(reqCtx, session.PluginExecRequest{
			PluginID:    plan.pid,
			PluginVer:   plan.pluginVer,
			Payload:     plan.payload,
			ForceInline: plan.forceInline,
			Entry:       plan.entry,
			Args:        args,
			TimeoutMS:   rpcTimeoutMS,
		})
	}
	execWallMS := time.Since(execStarted).Milliseconds()
	if err == nil {
		return resp, nil
	}
	if plan.stagedUploadID != "" {
		if plan.stagedOnHost {
			s.abortChunkedBytecodeHostLayer(reqCtx, site, keys, pc, plan.pluginVer, plan.stagedUploadID)
		} else {
			s.abortChunkedBytecode(reqCtx, pc, plan.pluginVer, plan.payload, plan.entry, plan.forceInline, plan.stagedUploadID)
		}
	}
	trace.add("response", "error", "Target request failed", map[string]any{
		"error_code":    errorCodeOf(err),
		"error_message": err.Error(),
		"duration_ms":   execWallMS,
	})
	trace.add("error", "error", "Plugin execution failed", map[string]any{
		"error_code":    errorCodeOf(err),
		"error_message": err.Error(),
	})
	execReqRecord["run_log"] = trace.logs()
	s.recordPluginActionHistory(site.ID, "exec", plan.pid, plan.pluginVer, execWallMS, execReqRecord, nil, err)
	if plan.pid == assets.PluginIDBytecodeLoader {
		s.recordMirroredBytecodeExecHistory(site.ID, actor, plan.pluginVer, trace.runID, plan.args, nil, err)
	}
	s.logActivityWithDetails(ctx, actor, "plugin.exec", site.ID, plan.pid, "allow", errorCodeOf(err), &store.ActivityDetails{
		Summary:    "Plugin execution failed",
		Params:     execParams,
		TargetPath: plan.pid,
		Result:     errorResultDetails(err),
		HighRisk:   true,
	})
	return nil, err
}

func (s *Service) finalizeSitePluginExec(ctx context.Context, actor Actor, site *store.Site, plan *pluginExecPlan, resp *session.PluginExecResponse, execParams, execReqRecord map[string]any, trace *pluginRunTrace) (*ExecSitePluginResponse, error) {
	if !resp.OK {
		err := &session.PluginError{Code: resp.ErrorCode, Detail: resp.ErrorMessage, Runtime: resp.Runtime}
		trace.add("response", "error", "Target returned a plugin error", map[string]any{
			"runtime":       resp.Runtime,
			"error_code":    resp.ErrorCode,
			"error_message": resp.ErrorMessage,
			"duration_ms":   resp.DurationMS,
			"cache_hit":     resp.CacheHit,
		})
		trace.add("error", "error", "Plugin execution failed", map[string]any{
			"error_code":    resp.ErrorCode,
			"error_message": resp.ErrorMessage,
		})
		execReqRecord["run_log"] = trace.logs()
		s.recordPluginActionHistory(site.ID, "exec", plan.pid, plan.pluginVer, resp.DurationMS, execReqRecord, nil, err)
		if plan.pid == assets.PluginIDBytecodeLoader {
			s.recordMirroredBytecodeExecHistory(site.ID, actor, plan.pluginVer, trace.runID, plan.args, nil, err)
		}
		s.logActivityWithDetails(ctx, actor, "plugin.exec", site.ID, plan.pid, "allow", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Plugin execution failed",
			Params:     execParams,
			TargetPath: plan.pid,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	outMap := make(map[string]string, len(resp.Data))
	gzipDecompressed := false
	if strings.TrimSpace(ntlv.ScalarString(resp.Data["z"])) == "g" {
		if rawD, ok := resp.Data["d"].([]byte); ok && len(rawD) > 0 {
			if unpacked, derr := javainspector.DecompressGzipJSON(rawD); derr == nil {
				outMap["d"] = string(unpacked)
				outMap["z"] = "raw"
				gzipDecompressed = true
			}
		}
	}
	for key, value := range resp.Data {
		if gzipDecompressed && (key == "d" || key == "z") {
			continue
		}
		outMap[key] = ntlv.ScalarString(value)
		switch value.(type) {
		case map[string]any, []any:
			raw, marshalErr := json.Marshal(value)
			if marshalErr != nil {
				return nil, marshalErr
			}
			outMap[key] = string(raw)
		}
	}
	if plan.nonBodyInlineForced && outMap["ok"] == "1" {
		outMap["inline_included"] = "0"
		outMap["inline_skipped_reason"] = "non_body_response_carrier"
		delete(outMap, "image_base64")
	}
	if plan.pid == assets.PluginIDBytecodeLoader && outMap["ok"] == "0" && outMap["error_code"] == "path_not_allowed" {
		pErr := &javaexec.Error{
			Code:    "path_not_allowed",
			Message: firstNonEmpty(outMap["error_message"], "path outside allowed_roots"),
		}
		trace.add("response", "error", "Bytecode execution denied outside allowed_roots", map[string]any{
			"error_code":    "path_not_allowed",
			"error_message": pErr.Message,
		})
		s.recordRejectedPluginExec(ctx, actor, site.ID, plan, trace, plan.pid, "Java bytecode execution denied outside allowed_roots", plan.bytecodeAuthScope, nil, pErr)
		s.recordMirroredBytecodeExecHistory(site.ID, actor, plan.pluginVer, trace.runID, plan.args, nil, pErr)
		return nil, pErr
	}
	effectivePluginID := resp.PluginID
	effectivePluginVer := resp.PluginVer
	effectiveCacheHit := resp.CacheHit
	if plan.bytecodeOnHost || plan.memDumpOnHost {
		effectivePluginID = plan.pid
		if plan.pluginVer != "" {
			effectivePluginVer = plan.pluginVer
		}
		effectiveCacheHit = strings.TrimSpace(ntlv.ScalarString(resp.Data["layer_cache_hit"])) == "1" || resp.CacheHit
	}
	responseLog := map[string]any{
		"runtime":     resp.Runtime,
		"cache_hit":   effectiveCacheHit,
		"duration_ms": resp.DurationMS,
		"result_keys": sortedMapKeys(outMap),
	}
	if plan.bid == assets.PluginIDDesktopScreenshot && outMap["image_base64"] != "" {
		// Avoid duplicating large inline PNG Base64 inside logs; the verbatim image_base64 remains in Result.
		logResult := make(map[string]string, len(outMap)-1)
		for k, v := range outMap {
			if k == "image_base64" {
				continue
			}
			logResult[k] = v
		}
		responseLog["result"] = logResult
	} else {
		responseLog["result"] = outMap
	}
	trace.add("response", "success", "Received response from target", responseLog)
	trace.add("complete", "success", "Plugin invocation completed", map[string]any{
		"duration_ms": resp.DurationMS,
	})
	execOut := &ExecSitePluginResponse{
		Runtime:    resp.Runtime,
		PluginID:   effectivePluginID,
		PluginVer:  effectivePluginVer,
		CacheHit:   effectiveCacheHit,
		DurationMS: resp.DurationMS,
		Result:     outMap,
		RunID:      trace.runID,
		Status:     "success",
		StartedAt:  trace.startedAtText(),
		FinishedAt: trace.finishedAtText(),
		Logs:       trace.logs(),
	}
	s.recordPluginActionHistory(site.ID, "exec", effectivePluginID, effectivePluginVer, resp.DurationMS, execReqRecord, execOut, nil)
	if plan.pid == assets.PluginIDBytecodeLoader {
		s.recordMirroredBytecodeExecHistory(site.ID, actor, effectivePluginVer, trace.runID, plan.args, execOut, nil)
	}
	s.logActivityWithDetails(ctx, actor, "plugin.exec", site.ID, plan.pid, "allow", "ok", &store.ActivityDetails{
		Summary:    "Executed remote plugin",
		Params:     execParams,
		TargetPath: plan.pid,
		Result: map[string]any{
			"plugin_id":   effectivePluginID,
			"plugin_ver":  effectivePluginVer,
			"cache_hit":   effectiveCacheHit,
			"duration_ms": resp.DurationMS,
			"result_keys": sortedMapKeys(outMap),
		},
		HighRisk: true,
	})
	return execOut, nil
}

func (s *Service) ExecSitePlugin(ctx context.Context, actor Actor, siteID string, in ExecSitePluginInput) (*ExecSitePluginResponse, error) {
	bid, pid, err := s.resolveAndValidateDirectPluginID(ctx, actor, siteID, in.BuiltinID, in.PluginID)
	if err != nil {
		return nil, err
	}
	if pid == javainspector.PluginID {
		act := strings.ToLower(strings.TrimSpace(in.Args["action"]))
		if act != "" && act != "probe" {
			err := &javainspector.Error{Code: "invalid_input", Message: "generic plugins/exec on java.inspector only allows read-only action 'probe'"}
			s.logActivity(ctx, actor, "plugin.exec", siteID, pid, "deny", errorCodeOf(err))
			return nil, err
		}
	}
	plan, err := buildPluginExecPlan(in, bid, pid)
	if err != nil {
		return nil, err
	}
	trace := newPluginRunTrace()
	trace.add("prepare", "info", "Preparing plugin invocation", map[string]any{
		"plugin_id":     plan.pid,
		"plugin_ver":    plan.pluginVer,
		"arg_keys":      sortedMapKeys(plan.args),
		"payload_bytes": len(plan.payload),
		"timeout_ms":    plan.timeoutMS,
	})
	if err := s.preflightSitePluginExec(ctx, actor, siteID, plan, trace); err != nil {
		return nil, err
	}
	execParams := map[string]any{
		"plugin_id":     plan.pid,
		"plugin_ver":    plan.pluginVer,
		"arg_keys":      sortedMapKeys(plan.args),
		"payload_bytes": len(plan.payload),
		"cache":         plan.effectiveCache,
		"timeout_ms":    plan.timeoutMS,
		"run_id":        trace.runID,
	}
	if plan.bid != "" {
		execParams["builtin_id"] = plan.bid
	}
	timeout := max(s.fileTimeout, time.Duration(plan.timeoutMS)*time.Millisecond+8*time.Second)
	call, err := s.newRemotePluginClient(ctx, siteID, timeout)
	if err != nil {
		trace.add("error", "error", "Failed to initialize remote plugin client", map[string]any{
			"error_code":    errorCodeOf(err),
			"error_message": err.Error(),
		})
		s.recordPluginActionHistory(siteID, "exec", plan.pid, plan.pluginVer, 0, map[string]any{
			"plugin_id":  plan.pid,
			"plugin_ver": plan.pluginVer,
			"args":       plan.args,
			"cache":      plan.effectiveCache,
			"timeout_ms": plan.timeoutMS,
			"run_id":     trace.runID,
			"run_log":    trace.logs(),
		}, nil, err)
		s.logActivityWithDetails(ctx, actor, "plugin.exec", siteID, plan.pid, "deny", errorCodeOf(err), &store.ActivityDetails{
			Summary:    "Plugin execution denied or failed",
			Params:     execParams,
			TargetPath: plan.pid,
			Result:     errorResultDetails(err),
			HighRisk:   true,
		})
		return nil, err
	}
	defer call.cancel()
	reqCtx, site, keys, pc := call.ctx, call.site, call.keys, call.sess

	if err := s.resolveBuiltinExecArtifact(ctx, reqCtx, actor, site, keys, pc, plan, execParams, trace); err != nil {
		return nil, err
	}
	if plan.bid == assets.PluginIDDesktopScreenshot &&
		strings.EqualFold(strings.TrimSpace(plan.args["action"]), "capture") &&
		isNonBodyResponseCarrier(effectiveSiteTrafficProfile(site)) {
		plan.args = maps.Clone(plan.args)
		plan.args["inline"] = "0"
		plan.nonBodyInlineForced = true
		trace.add("carrier", "info", "Non-body response carrier forces inline capture off", map[string]any{
			"response_carrier": effectiveSiteTrafficProfile(site).Response.Carrier.Type,
			"inline":           "0",
		})
	}
	args := make(map[string]any, len(plan.args))
	for k, v := range plan.args {
		if strings.TrimSpace(k) != "" {
			args[k] = []byte(v)
		}
	}
	execReqRecord := map[string]any{
		"plugin_id":  plan.pid,
		"plugin_ver": plan.pluginVer,
		"args":       plan.args,
		"cache":      plan.effectiveCache,
		"timeout_ms": plan.timeoutMS,
		"run_id":     trace.runID,
	}
	if plan.bid != "" {
		execReqRecord["builtin_id"] = plan.bid
	}
	trace.add("dispatch", "info", "Sending plugin_exec request to target", map[string]any{
		"plugin_id":  plan.pid,
		"plugin_ver": plan.pluginVer,
		"runtime":    site.Runtime,
		"timeout_ms": plan.timeoutMS,
		"cache":      plan.effectiveCache,
		"arguments":  plan.args,
	})
	rpcTimeoutMS, err := s.prepareBytecodeAndHostExec(ctx, reqCtx, actor, site, keys, pc, plan, args, execParams, execReqRecord, trace)
	if err != nil {
		return nil, err
	}
	resp, err := s.invokeSitePluginRemote(ctx, reqCtx, actor, site, keys, pc, plan, args, rpcTimeoutMS, execParams, execReqRecord, trace)
	if err != nil {
		return nil, err
	}
	return s.finalizeSitePluginExec(ctx, actor, site, plan, resp, execParams, execReqRecord, trace)
}

// maxAdvancedPluginExecTimeoutMS raises the generic plugin execution ceiling so
// long-running toolkit actions such as a Java heap dump can be requested. Each
// legacy plugin still applies its own smaller validation limits.
const maxAdvancedPluginExecTimeoutMS uint32 = 180000

func maxPluginExecTimeoutMS(pluginID string) uint32 {
	if pluginID == assets.PluginIDMemoryDump {
		return javainspector.MaxHeapDumpTimeoutMS
	}
	return maxAdvancedPluginExecTimeoutMS
}

// builtinPluginExecDefaultTimeoutMS returns a generous per-plugin timeout for
// toolkit calls that may legitimately take longer than the generic 10s default.
func builtinPluginExecDefaultTimeoutMS(pluginID string) uint32 {
	switch pluginID {
	case assets.PluginIDHTTPDownload:
		return 30000
	case assets.PluginIDArchivePack:
		return 60000
	case assets.PluginIDDesktopScreenshot:
		return 60000
	case assets.PluginIDMemoryDump:
		return 180000
	case assets.PluginIDBytecodeLoader:
		return 30000
	case assets.PluginIDShiroKey:
		return 15000
	case assets.PluginIDDotNetConfigAudit:
		return 30000
	case recon.PluginID:
		return 30000
	default:
		return 0
	}
}

// ExecBuiltinPlugin stages a builtin plugin if needed and executes it with
// caller-supplied plugin arguments. It is the shared control-plane entry used
// by the advanced target toolkit MCP tool.
func (s *Service) ExecBuiltinPlugin(ctx context.Context, actor Actor, siteID, pluginID string, args map[string]string, timeoutMS uint32) (*ExecSitePluginResponse, error) {
	pid := strings.TrimSpace(pluginID)
	if pid == "" {
		return nil, fmt.Errorf("%w: plugin_id is required", ErrInvalidInput)
	}
	ver, err := builtinPluginVersion(pid)
	if err != nil {
		return nil, err
	}
	skipStandaloneLoad := pid == assets.PluginIDMemoryDump
	if pid == assets.PluginIDBytecodeLoader {
		pk := execBytecodeParentKind(args)
		if pk == "jar" || pk == "jars" || pk == "loader" {
			skipStandaloneLoad = true
		} else {
			s.mu.Lock()
			if cur := s.pluginClients[siteID]; cur != nil && cur.codeExecHostID != "" {
				skipStandaloneLoad = true
			}
			s.mu.Unlock()
		}
	}
	if !skipStandaloneLoad {
		if _, err := s.LoadSitePlugin(ctx, actor, siteID, LoadSitePluginInput{BuiltinID: pid}); err != nil {
			if se, ok := errors.AsType[*session.SessionError](err); !ok || se.Code != session.ErrCodeCacheUnsupported {
				return nil, err
			}
		}
	}
	if timeoutMS == 0 {
		timeoutMS = builtinPluginExecDefaultTimeoutMS(pid)
	}
	return s.ExecSitePlugin(ctx, actor, siteID, ExecSitePluginInput{
		BuiltinID: pid,
		PluginID:  pid,
		PluginVer: ver,
		Cache:     true,
		Args:      args,
		TimeoutMS: timeoutMS,
	})
}
