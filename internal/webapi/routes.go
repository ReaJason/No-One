package webapi

import "net/http"

type RouteAuth string

const (
	RouteAuthSession   RouteAuth = "session"
	RouteAuthPublic    RouteAuth = "public"
	RouteAuthDevOrigin RouteAuth = "dev_origin"
)

type RouteAudit string

const (
	RouteAuditNone     RouteAudit = "none"
	RouteAuditRecorded RouteAudit = "recorded"
)

type RouteSpec struct {
	Method       string
	Path         string
	Category     string
	Auth         RouteAuth
	Audit        RouteAudit
	AuditActions []string
	Handler      http.HandlerFunc
}

func (r RouteSpec) Pattern() string {
	return r.Method + " " + r.Path
}

func (s *Server) allowsUnauthenticated(auth RouteAuth) bool {
	switch auth {
	case RouteAuthPublic:
		return true
	case RouteAuthDevOrigin:
		return s.devOrigin != ""
	default:
		return false
	}
}

func (s *Server) registerRoutes(mux *http.ServeMux) map[string]RouteAuth {
	routes := s.Routes()
	routeAuth := make(map[string]RouteAuth, len(routes))
	for _, rt := range routes {
		mux.HandleFunc(rt.Pattern(), rt.Handler)
		routeAuth[rt.Pattern()] = rt.Auth
	}
	return routeAuth
}

func (s *Server) Routes() []RouteSpec {
	return []RouteSpec{
		{Method: http.MethodGet, Path: "/api/workspace", Category: "workspace", Auth: RouteAuthPublic, Audit: RouteAuditNone, Handler: s.handleGetWorkspace},
		{Method: http.MethodPost, Path: "/api/dev/session", Category: "workspace", Auth: RouteAuthDevOrigin, Audit: RouteAuditNone, Handler: s.handleDevBrowserSession},
		{Method: http.MethodPost, Path: "/api/workspace/export", Category: "workspace", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"workspace.export_db"}, Handler: s.handleExportDatabase},
		{Method: http.MethodGet, Path: "/api/activity", Category: "activity", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleListActivity},
		{Method: http.MethodGet, Path: "/api/activity/export", Category: "activity", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"activity.export"}, Handler: s.handleExportActivity},

		{Method: http.MethodGet, Path: "/api/windows", Category: "desktop", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleListWindows},
		{Method: http.MethodPost, Path: "/api/windows/main", Category: "desktop", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleFocusMainWindow},
		{Method: http.MethodPost, Path: "/api/windows/site/{id}", Category: "desktop", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleOpenSiteWindow},
		{Method: http.MethodGet, Path: "/api/opsec", Category: "opsec", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleGetOpsec},
		{Method: http.MethodPut, Path: "/api/opsec", Category: "opsec", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"settings.opsec.update"}, Handler: s.handleSetOpsec},
		{Method: http.MethodPost, Path: "/api/theme", Category: "desktop", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleSetTheme},
		{Method: http.MethodPost, Path: "/api/text-size", Category: "desktop", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleSetTextSize},
		{Method: http.MethodPost, Path: "/api/desktop/save-file", Category: "desktop", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleSaveDesktopFile},

		{Method: http.MethodGet, Path: "/api/updates/status", Category: "updates", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleGetUpdateStatus},
		{Method: http.MethodPut, Path: "/api/updates/settings", Category: "updates", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"settings.updates.update"}, Handler: s.handleSaveUpdateSettings},
		{Method: http.MethodPost, Path: "/api/updates/check", Category: "updates", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleCheckForUpdates},
		{Method: http.MethodPost, Path: "/api/updates/install", Category: "updates", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"updates.install"}, Handler: s.handleInstallUpdate},
		{Method: http.MethodPost, Path: "/api/updates/relaunch", Category: "updates", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"updates.relaunch"}, Handler: s.handleRelaunchUpdate},

		{Method: http.MethodGet, Path: "/api/groups", Category: "groups", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleListGroups},
		{Method: http.MethodPost, Path: "/api/groups", Category: "groups", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"group.create"}, Handler: s.handleCreateGroup},
		{Method: http.MethodPatch, Path: "/api/groups/{id}", Category: "groups", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"group.update"}, Handler: s.handleUpdateGroup},
		{Method: http.MethodDelete, Path: "/api/groups/{id}", Category: "groups", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"group.delete"}, Handler: s.handleDeleteGroup},

		{Method: http.MethodGet, Path: "/api/traffic-profiles", Category: "traffic_profiles", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleListTrafficProfiles},
		{Method: http.MethodPost, Path: "/api/traffic-profiles", Category: "traffic_profiles", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"traffic_profile.create"}, Handler: s.handleCreateTrafficProfile},
		{Method: http.MethodPatch, Path: "/api/traffic-profiles/{id}", Category: "traffic_profiles", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"traffic_profile.update"}, Handler: s.handleUpdateTrafficProfile},
		{Method: http.MethodPatch, Path: "/api/traffic-profiles/{id}/password", Category: "traffic_profiles", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"traffic_profile.update_password"}, Handler: s.handleUpdateTrafficProfilePassword},
		{Method: http.MethodDelete, Path: "/api/traffic-profiles/{id}", Category: "traffic_profiles", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"traffic_profile.delete"}, Handler: s.handleDeleteTrafficProfile},
		{Method: http.MethodPost, Path: "/api/traffic-profiles/preview", Category: "traffic_profiles", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handlePreviewTrafficProfile},

		{Method: http.MethodGet, Path: "/api/javagen/status", Category: "sites", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleJavaGenStatus},
		{Method: http.MethodPut, Path: "/api/javagen/config", Category: "sites", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"settings.javagen.update"}, Handler: s.handleUpdateJavaGenConfig},
		{Method: http.MethodGet, Path: "/api/dotnetgen/catalog", Category: "sites", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleDotNetGenCatalog},
		{Method: http.MethodPost, Path: "/api/scripts/preview", Category: "sites", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handlePreviewScript},
		{Method: http.MethodPost, Path: "/api/scripts/file-to-memory", Category: "sites", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleConvertFileToMemory},
		{Method: http.MethodGet, Path: "/api/generator/history", Category: "sites", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleListGeneratorHistory},
		{Method: http.MethodPost, Path: "/api/generator/history", Category: "sites", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleAppendGeneratorHistory},
		{Method: http.MethodDelete, Path: "/api/generator/history/{entryId}", Category: "sites", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleDeleteGeneratorHistory},
		{Method: http.MethodPost, Path: "/api/sites/test-draft", Category: "sites", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleTestDraftConnection},
		{Method: http.MethodGet, Path: "/api/sites", Category: "sites", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleListSites},
		{Method: http.MethodPost, Path: "/api/sites", Category: "sites", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"site.create"}, Handler: s.handleCreateSite},
		{Method: http.MethodPost, Path: "/api/sites/share-links", Category: "sites", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"site.share"}, Handler: s.handleCreateSiteShareLinks},
		{Method: http.MethodPost, Path: "/api/sites/share-links/parse", Category: "sites", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleParseSiteShareLinks},
		{Method: http.MethodPost, Path: "/api/sites/share-links/import", Category: "sites", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"site.import"}, Handler: s.handleImportSiteShareLinks},
		{Method: http.MethodGet, Path: "/api/sites/{id}", Category: "sites", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleGetSite},
		{Method: http.MethodGet, Path: "/api/sites/{id}/preferences", Category: "sites", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleGetSitePreferences},
		{Method: http.MethodPut, Path: "/api/sites/{id}/preferences", Category: "sites", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleUpdateSitePreferences},
		{Method: http.MethodPatch, Path: "/api/sites/{id}", Category: "sites", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"site.update"}, Handler: s.handleUpdateSite},
		{Method: http.MethodDelete, Path: "/api/sites/{id}", Category: "sites", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"site.delete"}, Handler: s.handleDeleteSite},
		{Method: http.MethodPost, Path: "/api/sites/{id}/archive", Category: "sites", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"site.archive"}, Handler: s.handleArchiveSite},
		{Method: http.MethodPost, Path: "/api/sites/{id}/unarchive", Category: "sites", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"site.unarchive"}, Handler: s.handleUnarchiveSite},
		{Method: http.MethodPost, Path: "/api/sites/{id}/confirm-credential", Category: "sites", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"site.bind_credential"}, Handler: s.handleConfirmCredential},
		{Method: http.MethodPost, Path: "/api/sites/{id}/script", Category: "sites", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"site.generate_script"}, Handler: s.handleGenerateScript},
		{Method: http.MethodPost, Path: "/api/sites/{id}/deployment/confirm", Category: "sites", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"site.deployment.confirm"}, Handler: s.handleConfirmDeployment},
		{Method: http.MethodPost, Path: "/api/sites/{id}/rotate-key", Category: "sites", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"site.rotate_key"}, Handler: s.handleRotateKey},

		{Method: http.MethodPost, Path: "/api/sites/{id}/connect", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"site.check_connection", "diag.collect"}, Handler: s.handleConnectSite},
		{Method: http.MethodPost, Path: "/api/sites/{id}/check", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"site.check_connection"}, Handler: s.handleCheckConnection},
		{Method: http.MethodPost, Path: "/api/sites/{id}/transport/upgrade", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"site.transport.upgrade"}, Handler: s.handleUpgradeSiteTransport},
		{Method: http.MethodPost, Path: "/api/sites/{id}/transport/downgrade", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"site.transport.downgrade"}, Handler: s.handleDowngradeSiteTransport},
		{Method: http.MethodPost, Path: "/api/sites/{id}/collect", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"diag.collect"}, Handler: s.handleCollectSnapshot},
		{Method: http.MethodGet, Path: "/api/portscan/catalog", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handlePortScanCatalog},
		{Method: http.MethodGet, Path: "/api/portscan/presets", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleListPortScanPresets},
		{Method: http.MethodPost, Path: "/api/portscan/presets", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"portscan.preset.create"}, Handler: s.handleCreatePortScanPreset},
		{Method: http.MethodPatch, Path: "/api/portscan/presets/{id}", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"portscan.preset.update"}, Handler: s.handleUpdatePortScanPreset},
		{Method: http.MethodDelete, Path: "/api/portscan/presets/{id}", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"portscan.preset.delete"}, Handler: s.handleDeletePortScanPreset},
		{Method: http.MethodPost, Path: "/api/portscan/presets/reset", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"portscan.preset.reset"}, Handler: s.handleResetPortScanPresets},
		{Method: http.MethodPost, Path: "/api/sites/{id}/portscan", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"net.port_scan"}, Handler: s.handlePortScan},
		{Method: http.MethodGet, Path: "/api/sites/{id}/portscan/history", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleListPortScanHistory},
		{Method: http.MethodGet, Path: "/api/sites/{id}/portscan/history/export", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"portscan.history.export"}, Handler: s.handleExportPortScanHistory},
		{Method: http.MethodGet, Path: "/api/sites/{id}/portscan/history/{entryId}", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleGetPortScanHistory},
		{Method: http.MethodGet, Path: "/api/sites/{id}/portscan/history/{entryId}/export", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"portscan.history.export"}, Handler: s.handleExportPortScanHistoryEntry},
		{Method: http.MethodPost, Path: "/api/sites/{id}/portscan/cidr", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"net.port_scan"}, Handler: s.handleStartPortScanCIDR},
		{Method: http.MethodGet, Path: "/api/sites/{id}/portscan/cidr", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleListPortScanCIDRTasks},
		{Method: http.MethodGet, Path: "/api/sites/{id}/portscan/cidr/{taskId}", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleGetPortScanCIDRTask},
		{Method: http.MethodPost, Path: "/api/sites/{id}/portscan/cidr/{taskId}/cancel", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"net.port_scan"}, Handler: s.handleCancelPortScanCIDRTask},
		{Method: http.MethodPost, Path: "/api/sites/{id}/recon/dns-bulk", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"net.dns_bulk"}, Handler: s.handleReconDNSBulk},
		{Method: http.MethodPost, Path: "/api/sites/{id}/recon/dns-query", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"net.dns_query"}, Handler: s.handleReconDNSQuery},
		{Method: http.MethodPost, Path: "/api/sites/{id}/recon/udp-probe", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"net.udp_probe"}, Handler: s.handleReconUDPProbe},
		{Method: http.MethodPost, Path: "/api/sites/{id}/recon/tcp-probe", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"net.tcp_probe"}, Handler: s.handleReconTCPProbe},
		{Method: http.MethodPost, Path: "/api/sites/{id}/recon/icmp-probe", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"net.icmp_probe"}, Handler: s.handleReconICMPProbe},
		{Method: http.MethodPost, Path: "/api/sites/{id}/recon/smb-probe", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"net.smb_probe"}, Handler: s.handleReconSMBProbe},
		{Method: http.MethodPost, Path: "/api/sites/{id}/recon/netbios-probe", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"net.netbios_probe"}, Handler: s.handleReconNetBIOSProbe},
		{Method: http.MethodPost, Path: "/api/sites/{id}/recon/oxid-probe", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"net.oxid_probe"}, Handler: s.handleReconOXIDProbe},
		{Method: http.MethodPost, Path: "/api/sites/{id}/recon/ms17-probe", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"net.ms17_probe"}, Handler: s.handleReconMS17Probe},
		{Method: http.MethodPost, Path: "/api/sites/{id}/procnet", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"sys.proc_net"}, Handler: s.handleCollectProcNet},
		{Method: http.MethodGet, Path: "/api/sites/{id}/procnet/history", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleListProcNetHistory},
		{Method: http.MethodDelete, Path: "/api/sites/{id}/procnet/history/{entryId}", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleDeleteProcNetHistory},
		{Method: http.MethodPost, Path: "/api/sites/{id}/java-container", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"java.container.list"}, Handler: s.handleInspectJavaContainer},
		{Method: http.MethodPost, Path: "/api/sites/{id}/java-container/remove", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"java.container.remove"}, Handler: s.handleRemoveJavaComponent},
		{Method: http.MethodGet, Path: "/api/sites/{id}/java-container/history", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleListJavaContainerHistory},
		{Method: http.MethodPost, Path: "/api/sites/{id}/linux-audit", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"linux.priv_audit"}, Handler: s.handleRunLinuxPrivAudit},
		{Method: http.MethodGet, Path: "/api/sites/{id}/linux-audit/history", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleListLinuxPrivAuditHistory},
		{Method: http.MethodPost, Path: "/api/sites/{id}/dotnet-container", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"dotnet.container.list"}, Handler: s.handleInspectDotNetContainer},
		{Method: http.MethodPost, Path: "/api/sites/{id}/dotnet-container/remove", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"dotnet.container.remove"}, Handler: s.handleRemoveDotNetComponent},
		{Method: http.MethodGet, Path: "/api/sites/{id}/dotnet-container/history", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleListDotNetContainerHistory},
		{Method: http.MethodPost, Path: "/api/sites/{id}/dotnet-native/probe", Category: "dotnet_native", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"dotnet.native.probe"}, Handler: s.handleDotNetNativeProbe},
		{Method: http.MethodPost, Path: "/api/sites/{id}/dotnet-native/shellcode", Category: "dotnet_native", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"dotnet.native.payload"}, Handler: s.handleDotNetNativeShellcode},
		{Method: http.MethodPost, Path: "/api/sites/{id}/dotnet-native/pe", Category: "dotnet_native", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"dotnet.native.payload"}, Handler: s.handleDotNetNativePE},
		{Method: http.MethodGet, Path: "/api/sites/{id}/dotnet-exec/status", Category: "dotnet_exec", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleDotNetExecStatus},
		{Method: http.MethodPost, Path: "/api/sites/{id}/dotnet-exec/assembly/inspect", Category: "dotnet_exec", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"dotnet.code_exec.inspect"}, Handler: s.handleDotNetExecAssemblyInspect},
		{Method: http.MethodPost, Path: "/api/sites/{id}/dotnet-exec/assembly/invoke", Category: "dotnet_exec", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"dotnet.code_exec.assembly"}, Handler: s.handleDotNetExecAssemblyInvoke},
		{Method: http.MethodPost, Path: "/api/sites/{id}/dotnet-exec/snippet/compile", Category: "dotnet_exec", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"dotnet.code_exec.snippet"}, Handler: s.handleDotNetExecSnippetCompile},
		{Method: http.MethodPost, Path: "/api/sites/{id}/dotnet-exec/snippet/run", Category: "dotnet_exec", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"dotnet.code_exec.snippet"}, Handler: s.handleDotNetExecSnippetRun},
		{Method: http.MethodPost, Path: "/api/sites/{id}/dotnet-exec/compiler/status", Category: "dotnet_exec", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"dotnet.code_exec.inspect"}, Handler: s.handleDotNetExecCompilerStatus},
		{Method: http.MethodPost, Path: "/api/sites/{id}/dotnet-exec/compiler/install", Category: "dotnet_exec", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"dotnet.code_exec.compiler_install"}, Handler: s.handleDotNetExecCompilerInstall},
		{Method: http.MethodPost, Path: "/api/sites/{id}/dotnet-exec/interop/inspect", Category: "dotnet_exec", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"dotnet.code_exec.inspect"}, Handler: s.handleDotNetExecInteropInspect},
		{Method: http.MethodPost, Path: "/api/sites/{id}/dotnet-exec/interop/runtime", Category: "dotnet_exec", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"dotnet.code_exec.interop_runtime"}, Handler: s.handleDotNetExecInteropRuntime},
		{Method: http.MethodPost, Path: "/api/sites/{id}/dotnet-exec/interop/native", Category: "dotnet_exec", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"dotnet.code_exec.native_library"}, Handler: s.handleDotNetExecInteropNative},
		{Method: http.MethodPost, Path: "/api/sites/{id}/dotnet-exec/bundle/load", Category: "dotnet_exec", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"dotnet.code_exec.bundle_load"}, Handler: s.handleDotNetExecBundleLoad},
		{Method: http.MethodPost, Path: "/api/sites/{id}/dotnet-exec/bundle/inspect", Category: "dotnet_exec", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"dotnet.code_exec.inspect"}, Handler: s.handleDotNetExecBundleInspect},
		{Method: http.MethodPost, Path: "/api/sites/{id}/dotnet-exec/bundle/invoke", Category: "dotnet_exec", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"dotnet.code_exec.bundle_invoke"}, Handler: s.handleDotNetExecBundleInvoke},
		{Method: http.MethodPost, Path: "/api/sites/{id}/dotnet-exec/bundle/unload", Category: "dotnet_exec", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"dotnet.code_exec.bundle_unload"}, Handler: s.handleDotNetExecBundleUnload},
		{Method: http.MethodGet, Path: "/api/sites/{id}/dotnet-exec/history", Category: "dotnet_exec", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleListDotNetExecHistory},
		{Method: http.MethodGet, Path: "/api/sites/{id}/dotnet-exec/artifacts/{artifactId}", Category: "dotnet_exec", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleGetDotNetExecArtifact},
		{Method: http.MethodPost, Path: "/api/sites/{id}/java-inspector/probe", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"java.inspector.probe"}, Handler: s.handleProbeJavaInspector},
		{Method: http.MethodPost, Path: "/api/sites/{id}/java-inspector/threads", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"java.inspector.threads"}, Handler: s.handleJavaInspectorThreads},
		{Method: http.MethodPost, Path: "/api/sites/{id}/java-inspector/threads/interrupt", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"java.inspector.thread_interrupt"}, Handler: s.handleJavaInspectorThreadInterrupt},
		{Method: http.MethodPost, Path: "/api/sites/{id}/java-inspector/objects", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"java.inspector.objects"}, Handler: s.handleJavaInspectorObjects},
		{Method: http.MethodPost, Path: "/api/sites/{id}/java-inspector/classes", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"java.inspector.classes"}, Handler: s.handleJavaInspectorClasses},
		{Method: http.MethodPost, Path: "/api/sites/{id}/java-inspector/classloaders", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"java.inspector.classloaders"}, Handler: s.handleJavaInspectorClassloaders},
		{Method: http.MethodPost, Path: "/api/sites/{id}/java-inspector/heap/info", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"java.inspector.heap_info"}, Handler: s.handleJavaInspectorHeapInfo},
		{Method: http.MethodPost, Path: "/api/sites/{id}/java-inspector/heap/histogram", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"java.inspector.heap_histogram"}, Handler: s.handleJavaInspectorHeapHistogram},
		{Method: http.MethodPost, Path: "/api/sites/{id}/java-inspector/heap/dump", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"java.inspector.heap_dump"}, Handler: s.handleJavaInspectorHeapDump},
		{Method: http.MethodGet, Path: "/api/sites/{id}/java-inspector/history", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleListJavaInspectorHistory},
		{Method: http.MethodPost, Path: "/api/sites/{id}/java-exec/probe", Category: "java_exec", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"java.code_exec.probe"}, Handler: s.handleProbeJavaCodeExec},
		{Method: http.MethodPost, Path: "/api/sites/{id}/java-exec/bytecode", Category: "java_exec", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"java.code_exec.bytecode"}, Handler: s.handleRunJavaBytecode},
		{Method: http.MethodPost, Path: "/api/sites/{id}/java-exec/snippet/compile", Category: "java_exec", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"java.code_exec.snippet.compile"}, Handler: s.handleCompileJavaSnippet},
		{Method: http.MethodPost, Path: "/api/sites/{id}/java-exec/snippet/run", Category: "java_exec", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"java.code_exec.snippet.run"}, Handler: s.handleRunJavaSnippet},
		{Method: http.MethodPost, Path: "/api/sites/{id}/java-exec/script-plugins/{pluginId}/run", Category: "java_exec", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"java.code_exec.script_plugin.run"}, Handler: s.handleRunJavaScriptedPlugin},
		{Method: http.MethodGet, Path: "/api/java-script-plugins", Category: "plugins", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleListJavaScriptedPlugins},
		{Method: http.MethodPost, Path: "/api/java-script-plugins", Category: "plugins", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"java.script_plugin.create"}, Handler: s.handleCreateJavaScriptedPlugin},
		{Method: http.MethodPost, Path: "/api/java-script-plugins/import", Category: "plugins", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"java.script_plugin.import"}, Handler: s.handleImportJavaScriptedPlugins},
		{Method: http.MethodPut, Path: "/api/java-script-plugins/{pluginId}", Category: "plugins", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"java.script_plugin.update"}, Handler: s.handleUpdateJavaScriptedPlugin},
		{Method: http.MethodDelete, Path: "/api/java-script-plugins/{pluginId}", Category: "plugins", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"java.script_plugin.delete"}, Handler: s.handleDeleteJavaScriptedPlugin},
		{Method: http.MethodPost, Path: "/api/sites/{id}/java-exec/jna/runtime", Category: "java_exec", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"java.code_exec.jna_runtime"}, Handler: s.handleJavaExecJNARuntime},
		{Method: http.MethodPost, Path: "/api/sites/{id}/java-exec/jna/native", Category: "java_exec", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"java.code_exec.native_library"}, Handler: s.handleJavaExecJNANative},
		{Method: http.MethodPost, Path: "/api/sites/{id}/java-exec/jar/load", Category: "java_exec", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"java.code_exec.jar_load"}, Handler: s.handleJavaExecJARLoad},
		{Method: http.MethodPost, Path: "/api/sites/{id}/java-exec/jar/inspect", Category: "java_exec", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"java.code_exec.jar_inspect"}, Handler: s.handleJavaExecJARInspect},
		{Method: http.MethodPost, Path: "/api/sites/{id}/java-exec/jar/invoke", Category: "java_exec", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"java.code_exec.jar_invoke"}, Handler: s.handleJavaExecJARInvoke},
		{Method: http.MethodPost, Path: "/api/sites/{id}/java-exec/jar/unload", Category: "java_exec", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"java.code_exec.jar_unload"}, Handler: s.handleJavaExecJARUnload},
		{Method: http.MethodPost, Path: "/api/sites/{id}/java-exec/native/probe", Category: "java_exec", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"java.code_exec.native_probe"}, Handler: s.handleJavaExecNativeProbe},
		{Method: http.MethodPost, Path: "/api/sites/{id}/java-exec/native/shellcode", Category: "java_exec", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"java.code_exec.native_payload"}, Handler: s.handleJavaExecNativeShellcode},
		{Method: http.MethodPost, Path: "/api/sites/{id}/java-exec/native/pe", Category: "java_exec", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"java.code_exec.native_payload"}, Handler: s.handleJavaExecNativePE},
		{Method: http.MethodPost, Path: "/api/sites/{id}/java-exec/native/bof", Category: "java_exec", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"java.code_exec.native_bof"}, Handler: s.handleJavaExecNativeBOF},
		{Method: http.MethodPost, Path: "/api/sites/{id}/java-exec/instrument/status", Category: "java_exec", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"java.code_exec.instrument.status"}, Handler: s.handleJavaExecInstrumentStatus},
		{Method: http.MethodPost, Path: "/api/sites/{id}/java-exec/instrument", Category: "java_exec", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"java.code_exec.instrument.bootstrap", "java.code_exec.instrument.jpms_open", "java.code_exec.instrument.hotswap", "java.code_exec.instrument.transformers_list", "java.code_exec.instrument.transformers_remove"}, Handler: s.handleJavaExecInstrument},
		{Method: http.MethodPost, Path: "/api/sites/{id}/java-exec/secrets", Category: "java_exec", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"java.code_exec.secrets.scan"}, Handler: s.handleJavaExecSecrets},
		{Method: http.MethodPost, Path: "/api/sites/{id}/java-exec/redis/read", Category: "java_exec", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"java.code_exec.redis.read"}, Handler: s.handleJavaExecRedisRead},
		{Method: http.MethodPost, Path: "/api/sites/{id}/java-exec/redis/exec", Category: "java_exec", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"java.code_exec.redis.exec"}, Handler: s.handleJavaExecRedisExec},
		{Method: http.MethodGet, Path: "/api/sites/{id}/java-exec/history", Category: "java_exec", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleListJavaExecHistory},
		{Method: http.MethodGet, Path: "/api/sites/{id}/java-exec/artifacts/{artifactId}", Category: "java_exec", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleGetJavaExecArtifact},
		{Method: http.MethodGet, Path: "/api/sites/{id}/cache/summary", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleGetSiteCacheSummary},
		{Method: http.MethodPost, Path: "/api/sites/{id}/http-repeater", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"net.http_repeater"}, Handler: s.handleHTTPRepeater},
		{Method: http.MethodPost, Path: "/api/sites/{id}/http-repeater/preview", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handlePreviewHTTPRepeater},
		{Method: http.MethodGet, Path: "/api/sites/{id}/http-repeater/history", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleListHTTPRepeaterHistory},
		{Method: http.MethodPost, Path: "/api/sites/{id}/http-repeater/history", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleAppendHTTPRepeaterHistory},
		{Method: http.MethodPost, Path: "/api/sites/{id}/http-downloads", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"net.http_download"}, Handler: s.handleStartHTTPDownload},
		{Method: http.MethodPost, Path: "/api/sites/{id}/http-downloads/probe", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"net.http_download"}, Handler: s.handleProbeHTTPDownload},
		{Method: http.MethodPost, Path: "/api/sites/{id}/http-downloads/{taskId}/cancel", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"net.http_download"}, Handler: s.handleCancelHTTPDownload},
		{Method: http.MethodPost, Path: "/api/sites/{id}/http-downloads/{taskId}/retry", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"net.http_download"}, Handler: s.handleRetryHTTPDownload},
		{Method: http.MethodGet, Path: "/api/sites/{id}/http-downloads", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleListHTTPDownloads},
		{Method: http.MethodGet, Path: "/api/sites/{id}/http-downloads/{taskId}", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleGetHTTPDownload},
		{Method: http.MethodDelete, Path: "/api/sites/{id}/http-downloads/{taskId}", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleDeleteHTTPDownload},
		{Method: http.MethodPost, Path: "/api/sites/{id}/http-downloads/clear", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleClearHTTPDownloads},
		{Method: http.MethodGet, Path: "/api/sites/{id}/snapshots", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleListSnapshots},
		{Method: http.MethodGet, Path: "/api/sites/{id}/snapshots/{runId}", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleGetSnapshot},
		{Method: http.MethodGet, Path: "/api/sites/{id}/runs", Category: "diagnostics", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleListRuns},

		{Method: http.MethodGet, Path: "/api/sites/{id}/files/list", Category: "files", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"file.list"}, Handler: s.handleFileList},
		{Method: http.MethodGet, Path: "/api/sites/{id}/files/read", Category: "files", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"file.read"}, Handler: s.handleFileRead},
		{Method: http.MethodGet, Path: "/api/sites/{id}/files/cache/dirs", Category: "files", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleListCachedFSDirs},
		{Method: http.MethodGet, Path: "/api/sites/{id}/files/cache/files", Category: "files", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleListCachedFSFiles},
		{Method: http.MethodDelete, Path: "/api/sites/{id}/files/cache", Category: "files", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleClearSiteFSCache},
		{Method: http.MethodPost, Path: "/api/sites/{id}/files/write", Category: "files", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"file.write"}, Handler: s.handleFileWrite},
		{Method: http.MethodPost, Path: "/api/sites/{id}/files/upload", Category: "files", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"file.upload"}, Handler: s.handleFileUpload},
		{Method: http.MethodGet, Path: "/api/sites/{id}/files/download", Category: "files", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"file.download"}, Handler: s.handleFileDownload},
		{Method: http.MethodPost, Path: "/api/sites/{id}/files/download-to-workspace", Category: "files", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"file.download"}, Handler: s.handleFileDownloadToWorkspace},
		{Method: http.MethodPost, Path: "/api/sites/{id}/files/delete", Category: "files", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"file.delete"}, Handler: s.handleFileDelete},
		{Method: http.MethodPost, Path: "/api/sites/{id}/files/mkdir", Category: "files", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"file.mkdir"}, Handler: s.handleFileMkdir},
		{Method: http.MethodPost, Path: "/api/sites/{id}/files/rename", Category: "files", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"file.rename"}, Handler: s.handleFileRename},
		{Method: http.MethodPost, Path: "/api/sites/{id}/files/copy", Category: "files", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"file.copy"}, Handler: s.handleFileCopy},
		{Method: http.MethodPost, Path: "/api/sites/{id}/files/attributes", Category: "files", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"file.setattr"}, Handler: s.handleFileSetAttributes},
		{Method: http.MethodPost, Path: "/api/sites/{id}/files/archive", Category: "files", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"file.archive"}, Handler: s.handleFileArchive},
		{Method: http.MethodPost, Path: "/api/sites/{id}/files/archive/list", Category: "files", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"file.archive.list"}, Handler: s.handleFileArchiveList},
		{Method: http.MethodPost, Path: "/api/sites/{id}/files/archive/extract", Category: "files", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"file.archive.extract"}, Handler: s.handleFileArchiveExtract},
		{Method: http.MethodGet, Path: "/api/sites/{id}/files/transfers", Category: "files", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleListFileTransfers},
		{Method: http.MethodGet, Path: "/api/sites/{id}/files/transfers/{taskId}", Category: "files", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleGetFileTransfer},
		{Method: http.MethodPost, Path: "/api/sites/{id}/files/transfers/upload", Category: "files", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"file.upload"}, Handler: s.handleStartFileUploadTransfer},
		{Method: http.MethodPost, Path: "/api/sites/{id}/files/transfers/download", Category: "files", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"file.download"}, Handler: s.handleStartFileDownloadTransfer},
		{Method: http.MethodPost, Path: "/api/sites/{id}/files/transfers/{taskId}/cancel", Category: "files", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"file.transfer.cancel"}, Handler: s.handleCancelFileTransfer},
		{Method: http.MethodPost, Path: "/api/sites/{id}/files/transfers/{taskId}/retry", Category: "files", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"file.upload", "file.download"}, Handler: s.handleRetryFileTransfer},
		{Method: http.MethodDelete, Path: "/api/sites/{id}/files/transfers/{taskId}", Category: "files", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleDeleteFileTransfer},
		{Method: http.MethodPost, Path: "/api/sites/{id}/files/transfers/clear", Category: "files", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleClearFinishedFileTransfers},
		{Method: http.MethodGet, Path: "/api/sites/{id}/files/transfers/{taskId}/artifact", Category: "files", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleDownloadFileTransferArtifact},
		{Method: http.MethodPost, Path: "/api/sites/{id}/files/transfers/{taskId}/save-desktop", Category: "files", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleSaveFileTransferArtifactDesktop},

		{Method: http.MethodPost, Path: "/api/sites/{id}/cmd/exec", Category: "terminal", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"cmd.exec"}, Handler: s.handleCmdExec},
		{Method: http.MethodGet, Path: "/api/sites/{id}/cmd/history", Category: "terminal", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleListCmdExecHistory},
		{Method: http.MethodGet, Path: "/api/sites/{id}/terminal/pty", Category: "terminal", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"cmd.pty"}, Handler: s.handleTerminalPTY},
		{Method: http.MethodPost, Path: "/api/sites/{id}/terminal/pty/{ptyId}/resize", Category: "terminal", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"cmd.pty"}, Handler: s.handleResizeTerminalPTY},
		{Method: http.MethodDelete, Path: "/api/sites/{id}/terminal/pty/{ptyId}", Category: "terminal", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"cmd.pty"}, Handler: s.handleCloseTerminalPTY},
		{Method: http.MethodGet, Path: "/api/sites/{id}/logs/tail", Category: "terminal", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"log.tail"}, Handler: s.handleLogTail},
		{Method: http.MethodGet, Path: "/api/sites/{id}/privilege", Category: "privilege", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"privilege.status"}, Handler: s.handleGetSitePrivilege},
		{Method: http.MethodPost, Path: "/api/sites/{id}/privilege/elevate", Category: "privilege", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"privilege.elevate"}, Handler: s.handleElevateSite},
		{Method: http.MethodPost, Path: "/api/sites/{id}/privilege/unelevate", Category: "privilege", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"privilege.unelevate"}, Handler: s.handleUnelevateSite},
		{Method: http.MethodPut, Path: "/api/sites/{id}/privilege/preferences", Category: "privilege", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"privilege.preferences"}, Handler: s.handleUpdateSitePrivilegePreferences},
		{Method: http.MethodGet, Path: "/api/sites/{id}/plugins", Category: "plugins", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"plugin.list"}, Handler: s.handleListSitePlugins},
		{Method: http.MethodGet, Path: "/api/sites/{id}/plugins/cache", Category: "plugins", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleGetSitePluginsCache},
		{Method: http.MethodPost, Path: "/api/sites/{id}/plugins/load", Category: "plugins", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"plugin.load"}, Handler: s.handleLoadSitePlugin},
		{Method: http.MethodPost, Path: "/api/sites/{id}/plugins/unload", Category: "plugins", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"plugin.unload"}, Handler: s.handleUnloadSitePlugin},
		{Method: http.MethodPost, Path: "/api/sites/{id}/plugins/exec", Category: "plugins", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"plugin.exec"}, Handler: s.handleExecSitePlugin},

		{Method: http.MethodGet, Path: "/api/database/engines", Category: "database", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleListDatabaseEngines},
		{Method: http.MethodGet, Path: "/api/sites/{id}/database/engines", Category: "database", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleListSiteDatabaseEngines},
		{Method: http.MethodGet, Path: "/api/sites/{id}/database/connections", Category: "database", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleListDatabaseConnections},
		{Method: http.MethodPost, Path: "/api/sites/{id}/database/connections", Category: "database", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"database.connection.create"}, Handler: s.handleCreateDatabaseConnection},
		{Method: http.MethodGet, Path: "/api/sites/{id}/database/connections/{connId}", Category: "database", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleGetDatabaseConnection},
		{Method: http.MethodPut, Path: "/api/sites/{id}/database/connections/{connId}", Category: "database", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"database.connection.update"}, Handler: s.handleUpdateDatabaseConnection},
		{Method: http.MethodDelete, Path: "/api/sites/{id}/database/connections/{connId}", Category: "database", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"database.connection.delete"}, Handler: s.handleDeleteDatabaseConnection},
		{Method: http.MethodPost, Path: "/api/sites/{id}/database/connections/{connId}/test", Category: "database", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"database.test"}, Handler: s.handleTestDatabaseConnection},
		{Method: http.MethodPost, Path: "/api/sites/{id}/database/connections/{connId}/open", Category: "database", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"database.open"}, Handler: s.handleOpenDatabaseSession},
		{Method: http.MethodPost, Path: "/api/sites/{id}/database/connections/{connId}/close", Category: "database", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"database.close"}, Handler: s.handleCloseDatabaseSession},
		{Method: http.MethodPost, Path: "/api/sites/{id}/database/connections/{connId}/catalog", Category: "database", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"database.catalog"}, Handler: s.handleLoadDatabaseCatalog},
		{Method: http.MethodPost, Path: "/api/sites/{id}/database/connections/{connId}/query", Category: "database", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"database.query", "database.exec"}, Handler: s.handleQueryDatabase},
		{Method: http.MethodPost, Path: "/api/sites/{id}/database/connections/{connId}/execute", Category: "database", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"database.exec"}, Handler: s.handleExecuteDatabase},
		{Method: http.MethodPost, Path: "/api/sites/{id}/database/connections/{connId}/fetch", Category: "database", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"database.fetch"}, Handler: s.handleFetchDatabaseCursor},
		{Method: http.MethodPost, Path: "/api/sites/{id}/database/connections/{connId}/cursor/close", Category: "database", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleCloseDatabaseCursor},
		{Method: http.MethodPost, Path: "/api/sites/{id}/database/connections/{connId}/cancel", Category: "database", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"database.cancel"}, Handler: s.handleCancelDatabaseQuery},
		{Method: http.MethodPost, Path: "/api/sites/{id}/database/connections/{connId}/mutate", Category: "database", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"database.mutate"}, Handler: s.handleMutateDatabaseRows},
		{Method: http.MethodPost, Path: "/api/sites/{id}/database/connections/{connId}/transaction", Category: "database", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"database.transaction"}, Handler: s.handleDatabaseTransaction},
		{Method: http.MethodPost, Path: "/api/sites/{id}/database/drivers/inspect", Category: "database", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"database.drivers.inspect"}, Handler: s.handleInspectDatabaseDrivers},
		{Method: http.MethodPost, Path: "/api/sites/{id}/database/inspect-site", Category: "database", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"database.site_inspect"}, Handler: s.handleInspectSiteDatabases},
		{Method: http.MethodGet, Path: "/api/sites/{id}/database/history", Category: "database", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleListDatabaseHistory},
		{Method: http.MethodDelete, Path: "/api/sites/{id}/database/history/{entryId}", Category: "database", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleDeleteDatabaseHistoryEntry},
		{Method: http.MethodDelete, Path: "/api/sites/{id}/database/history", Category: "database", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"database.history.clear"}, Handler: s.handleClearDatabaseHistory},
		{Method: http.MethodGet, Path: "/api/sites/{id}/database/saved-queries", Category: "database", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleListDatabaseSavedQueries},
		{Method: http.MethodPost, Path: "/api/sites/{id}/database/saved-queries", Category: "database", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"database.saved_query.create"}, Handler: s.handleCreateDatabaseSavedQuery},
		{Method: http.MethodPut, Path: "/api/sites/{id}/database/saved-queries/{queryId}", Category: "database", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"database.saved_query.update"}, Handler: s.handleUpdateDatabaseSavedQuery},
		{Method: http.MethodDelete, Path: "/api/sites/{id}/database/saved-queries/{queryId}", Category: "database", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"database.saved_query.delete"}, Handler: s.handleDeleteDatabaseSavedQuery},
		{Method: http.MethodPost, Path: "/api/sites/{id}/database/exports", Category: "database", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"database.export.start"}, Handler: s.handleStartDatabaseExport},
		{Method: http.MethodGet, Path: "/api/sites/{id}/database/exports", Category: "database", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleListDatabaseExports},
		{Method: http.MethodGet, Path: "/api/sites/{id}/database/exports/{jobId}", Category: "database", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleGetDatabaseExport},
		{Method: http.MethodPost, Path: "/api/sites/{id}/database/exports/{jobId}/cancel", Category: "database", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"database.export.cancel"}, Handler: s.handleCancelDatabaseExport},
		{Method: http.MethodGet, Path: "/api/sites/{id}/database/exports/{jobId}/artifact", Category: "database", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"database.export.download"}, Handler: s.handleDownloadDatabaseExportArtifact},
		{Method: http.MethodPost, Path: "/api/sites/{id}/database/exports/{jobId}/save-desktop", Category: "database", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleSaveDatabaseExportDesktop},
		{Method: http.MethodDelete, Path: "/api/sites/{id}/database/exports/{jobId}", Category: "database", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"database.export.delete"}, Handler: s.handleDeleteDatabaseExport},

		{Method: http.MethodGet, Path: "/api/tunnel/settings", Category: "tunnel", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleGetTunnelSettings},
		{Method: http.MethodPut, Path: "/api/tunnel/settings", Category: "tunnel", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"tunnel.settings.update"}, Handler: s.handleUpdateTunnelSettings},
		{Method: http.MethodGet, Path: "/api/sites/{id}/tunnel-policy", Category: "tunnel", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleGetSiteTunnelPolicy},
		{Method: http.MethodPut, Path: "/api/sites/{id}/tunnel-policy", Category: "tunnel", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"site.tunnel_policy.update"}, Handler: s.handleUpdateSiteTunnelPolicy},
		{Method: http.MethodDelete, Path: "/api/sites/{id}/tunnel-policy", Category: "tunnel", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"site.tunnel_policy.delete"}, Handler: s.handleDeleteSiteTunnelPolicy},
		{Method: http.MethodGet, Path: "/api/tunnel-proxies", Category: "tunnel", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleListTunnelProxies},
		{Method: http.MethodPost, Path: "/api/tunnel-proxies", Category: "tunnel", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"tunnel_proxy.create"}, Handler: s.handleCreateTunnelProxy},
		{Method: http.MethodPut, Path: "/api/tunnel-proxies/{id}", Category: "tunnel", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"tunnel_proxy.update"}, Handler: s.handleUpdateTunnelProxy},
		{Method: http.MethodDelete, Path: "/api/tunnel-proxies/{id}", Category: "tunnel", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"tunnel_proxy.delete"}, Handler: s.handleDeleteTunnelProxy},
		{Method: http.MethodPost, Path: "/api/tunnel-proxies/{id}/start", Category: "tunnel", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"tunnel_proxy.start"}, Handler: s.handleStartTunnelProxy},
		{Method: http.MethodPost, Path: "/api/tunnel-proxies/{id}/stop", Category: "tunnel", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"tunnel_proxy.stop"}, Handler: s.handleStopTunnelProxy},
		{Method: http.MethodGet, Path: "/api/tunnel/metrics", Category: "tunnel", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleGetTunnelMetrics},
		{Method: http.MethodGet, Path: "/api/reverse-tunnels", Category: "tunnel", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleListReverseTunnels},
		{Method: http.MethodPost, Path: "/api/reverse-tunnels", Category: "tunnel", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"reverse_tunnel.create"}, Handler: s.handleCreateReverseTunnel},
		{Method: http.MethodDelete, Path: "/api/reverse-tunnels/{id}", Category: "tunnel", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"reverse_tunnel.delete"}, Handler: s.handleDeleteReverseTunnel},
		{Method: http.MethodPost, Path: "/api/reverse-tunnels/{id}/start", Category: "tunnel", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"reverse_tunnel.start"}, Handler: s.handleStartReverseTunnel},
		{Method: http.MethodPost, Path: "/api/reverse-tunnels/{id}/stop", Category: "tunnel", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"reverse_tunnel.stop"}, Handler: s.handleStopReverseTunnel},

		{Method: http.MethodGet, Path: "/api/mcp/status", Category: "mcp", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleMCPStatus},
		{Method: http.MethodPost, Path: "/api/mcp/start", Category: "mcp", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"mcp.start"}, Handler: s.handleMCPStart},
		{Method: http.MethodPost, Path: "/api/mcp/stop", Category: "mcp", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"mcp.stop"}, Handler: s.handleMCPStop},
		{Method: http.MethodGet, Path: "/api/mcp/key", Category: "mcp", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleGetMCPKey},
		{Method: http.MethodPost, Path: "/api/mcp/key/rotate", Category: "mcp", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"mcp_key.generate", "mcp_key.rotate"}, Handler: s.handleRotateMCPKey},
		{Method: http.MethodPatch, Path: "/api/mcp/key", Category: "mcp", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"mcp_key.enable", "mcp_key.disable"}, Handler: s.handleUpdateMCPKey},
		{Method: http.MethodGet, Path: "/api/mcp/permissions", Category: "mcp", Auth: RouteAuthSession, Audit: RouteAuditNone, Handler: s.handleListMCPPermissions},
		{Method: http.MethodPut, Path: "/api/mcp/permissions/{siteId}", Category: "mcp", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"mcp_site_perm.update", "mcp_site_perm.revoke"}, Handler: s.handleSetMCPPermission},
		{Method: http.MethodDelete, Path: "/api/mcp/permissions/{siteId}", Category: "mcp", Auth: RouteAuthSession, Audit: RouteAuditRecorded, AuditActions: []string{"mcp_site_perm.revoke"}, Handler: s.handleRevokeMCPPermission},
	}
}
