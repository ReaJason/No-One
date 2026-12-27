package guardrails

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/sessiontest"
	"noone/internal/mcpserver"
	"noone/internal/opsec"
	"noone/internal/store"
	"noone/internal/webapi"
)

type opsecIntegrityInput struct {
	catalogIDs     map[string]bool
	routeMappings  map[string]string
	toolMappings   map[string]string
	webapiPatterns map[string]bool
	mcpTools       map[string]bool
}

func validateOpsecCrossLayerIntegrity(in opsecIntegrityInput) []string {
	var violations []string
	usedOpsByRoute := make(map[string]bool, len(in.catalogIDs))
	usedOpsByTool := make(map[string]bool, len(in.catalogIDs))

	for pattern, opID := range in.routeMappings {
		if !in.webapiPatterns[pattern] {
			violations = append(violations, fmt.Sprintf("opsec route mapping %q is not registered in webapi.Server.Routes()", pattern))
		}
		if !in.catalogIDs[opID] {
			violations = append(violations, fmt.Sprintf("opsec route mapping %q references unknown operation %q", pattern, opID))
		}
		usedOpsByRoute[opID] = true
	}

	for toolName, opID := range in.toolMappings {
		if !in.mcpTools[toolName] {
			violations = append(violations, fmt.Sprintf("opsec tool mapping %q is not registered in mcpserver tools", toolName))
		}
		if !in.catalogIDs[opID] {
			violations = append(violations, fmt.Sprintf("opsec tool mapping %q references unknown operation %q", toolName, opID))
		}
		usedOpsByTool[opID] = true
	}

	// File transfer retry and directory/rename/setattr currently expose WebAPI routes only.
	webapiOnlyOps := map[string]bool{
		opsec.OperationFileMkdir:          true,
		opsec.OperationFileRename:         true,
		opsec.OperationFileSetAttr:        true,
		opsec.OperationFileTransfer:       true,
		opsec.OperationCmdPTY:             true,
		opsec.OperationTunnelPolicyManage: true,
		opsec.OperationTunnelProxyManage:  true,
	}
	for _, opID := range sortedMapKeys(in.catalogIDs) {
		if !usedOpsByRoute[opID] {
			violations = append(violations, fmt.Sprintf("opsec catalog operation %q has no WebAPI route mapping", opID))
		}
		if !webapiOnlyOps[opID] && !usedOpsByTool[opID] {
			violations = append(violations, fmt.Sprintf("opsec catalog operation %q has no MCP tool mapping", opID))
		}
	}
	return violations
}

func TestOpsecRouteAndMCPToolMappingsIntegrity(t *testing.T) {
	mcpSrv := mcpserver.New(nil)
	webSrv := webapi.New(nil, mcpSrv, nil, "")

	webapiPatterns := make(map[string]bool)
	for _, rt := range webSrv.Routes() {
		webapiPatterns[rt.Pattern()] = true
	}
	mcpTools := make(map[string]bool)
	for _, spec := range mcpSrv.Tools() {
		mcpTools[spec.Name] = true
	}
	catalogIDs := make(map[string]bool)
	for _, op := range opsec.Catalog() {
		catalogIDs[op.ID] = true
	}

	violations := validateOpsecCrossLayerIntegrity(opsecIntegrityInput{
		catalogIDs:     catalogIDs,
		routeMappings:  opsec.RouteMappings(),
		toolMappings:   opsec.ToolMappings(),
		webapiPatterns: webapiPatterns,
		mcpTools:       mcpTools,
	})
	for _, v := range violations {
		t.Error(v)
	}
}

type builtinCapabilityParityInput struct {
	variantsByPlugin map[string][]assets.PluginVariantSpec
	pluginVersions   map[string]string
	capabilities     []store.CapabilityRegistryEntry
	payloadSizes     map[string]int
	listPluginVers   map[string]string
	interopTextByRT  map[string]string
}

func validateBuiltinCapabilityParity(in builtinCapabilityParityInput) []string {
	var violations []string
	validRisks := map[string]bool{
		"read_only": true,
		"mutating":  true,
		"critical":  true,
	}

	capByPlugin := make(map[string][]store.CapabilityRegistryEntry)
	for _, entry := range in.capabilities {
		if entry.ExecutionMode == "in_process_payload" {
			capByPlugin[entry.PluginID] = append(capByPlugin[entry.PluginID], entry)
		}
	}

	for _, pluginID := range sortedMapKeys(in.variantsByPlugin) {
		variants := in.variantsByPlugin[pluginID]
		wantVer, ok := in.pluginVersions[pluginID]
		if !ok || strings.TrimSpace(wantVer) == "" {
			violations = append(violations, fmt.Sprintf("builtin plugin %q missing version in app.BuiltinPluginVersion", pluginID))
		}

		entries := capByPlugin[pluginID]
		if len(entries) != 1 {
			violations = append(violations, fmt.Sprintf("builtin plugin %q expected exactly 1 in_process_payload capability_registry entry, got %d", pluginID, len(entries)))
		} else {
			entry := entries[0]
			if wantVer != "" && entry.Version != wantVer {
				violations = append(violations, fmt.Sprintf("capability_registry %q version = %q, want %q", pluginID, entry.Version, wantVer))
			}
			if !validRisks[entry.RiskLevel] {
				violations = append(violations, fmt.Sprintf("capability_registry %q has invalid risk_level %q", pluginID, entry.RiskLevel))
			}
			var schemaObj map[string]any
			if err := json.Unmarshal([]byte(entry.AIToolSchemaJSON), &schemaObj); err != nil {
				violations = append(violations, fmt.Sprintf("capability_registry %q has invalid ai_tool_schema_json: %v", pluginID, err))
			} else if schemaType, _ := schemaObj["type"].(string); schemaType != "object" {
				violations = append(violations, fmt.Sprintf("capability_registry %q ai_tool_schema_json type = %q, want object", pluginID, schemaType))
			}

			wantRTs := make(map[string]bool)
			for _, v := range variants {
				wantRTs[v.Runtime] = true
			}
			gotRTs := make(map[string]bool, len(entry.SupportedRuntimes))
			for _, rt := range entry.SupportedRuntimes {
				gotRTs[rt] = true
			}
			wantList := sortedMapKeys(wantRTs)
			gotList := sortedMapKeys(gotRTs)
			if !slices.Equal(wantList, gotList) {
				violations = append(violations, fmt.Sprintf("capability_registry %q supported_runtimes = %v, want %v", pluginID, gotList, wantList))
			}
		}

		switch {
		case pluginID == assets.PluginIDPrivCore:
			if _, exposed := in.listPluginVers[pluginID]; exposed {
				violations = append(violations, "internal plugin priv.core must be excluded from ListSitePlugins")
			}
		case isInternalDotNetContainerPlugin(pluginID):
			if _, exposed := in.listPluginVers[pluginID]; exposed {
				violations = append(violations, fmt.Sprintf("internal plugin %q must be excluded from ListSitePlugins", pluginID))
			}
		default:
			listedVer, exposed := in.listPluginVers[pluginID]
			if !exposed {
				violations = append(violations, fmt.Sprintf("business builtin plugin %q missing from ListSitePlugins", pluginID))
			} else if wantVer != "" && listedVer != wantVer {
				violations = append(violations, fmt.Sprintf("ListSitePlugins %q version = %q, want %q", pluginID, listedVer, wantVer))
			}
		}

		coveredRTs := make(map[string]bool)
		for _, v := range variants {
			limit := 262144
			if pluginID == assets.PluginIDJavaContainer {
				limit = 28672
			}
			if pluginID == assets.PluginIDPrivCore {
				limit = 131072
			}
			size, hasSize := in.payloadSizes[v.DistPath]
			if !hasSize || size <= 0 {
				violations = append(violations, fmt.Sprintf("variant %s (%s) has empty or missing payload", v.VariantID, v.DistPath))
			} else if size > limit {
				violations = append(violations, fmt.Sprintf("variant %s (%s) payload size %d exceeds %d bytes", v.VariantID, v.DistPath, size, limit))
			}
			if pluginID != assets.PluginIDPrivCore && !isInternalDotNetContainerPlugin(pluginID) && !coveredRTs[v.Runtime] {
				coveredRTs[v.Runtime] = true
				interopCorpus := in.interopTextByRT[v.Runtime]
				baseFile := filepath.Base(v.DistPath)
				if !strings.Contains(interopCorpus, pluginID) && !strings.Contains(interopCorpus, baseFile) {
					violations = append(violations, fmt.Sprintf("builtin plugin %q for runtime %q is not referenced in tests/interop/%s or scripts/run-interop.sh", pluginID, v.Runtime, v.Runtime))
				}
			}
		}
	}
	return violations
}

func isInternalDotNetContainerPlugin(pluginID string) bool {
	return strings.HasPrefix(pluginID, assets.PluginIDDotNetContainer+".")
}

func collectInteropCorpus(t *testing.T, root string) map[string]string {
	t.Helper()
	runInteropRaw, err := os.ReadFile(filepath.Join(root, "scripts", "run-interop.sh"))
	if err != nil {
		t.Fatalf("read scripts/run-interop.sh: %v", err)
	}
	shared := string(runInteropRaw)
	if raw, readErr := os.ReadFile(filepath.Join(root, "tests", "interop", "plugin_interop_test.go")); readErr == nil {
		shared += "\n" + string(raw)
	}
	runtimeDirs := map[string]string{
		"java":   "java",
		"dotnet": "dotnet",
		"nodejs": "node",
		"php":    "php",
		"asp":    "asp",
	}
	corpus := make(map[string]string, len(runtimeDirs))
	for rt, dirName := range runtimeDirs {
		var b strings.Builder
		b.WriteString(shared)
		base := filepath.Join(root, "tests", "interop", dirName)
		walkErr := filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			raw, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			b.WriteByte('\n')
			b.Write(raw)
			return nil
		})
		if walkErr != nil {
			t.Fatalf("walk %s: %v", base, walkErr)
		}
		corpus[rt] = b.String()
	}
	return corpus
}

func TestBuiltinPluginRegistryVersionRuntimeAndInteropParity(t *testing.T) {
	ctx := context.Background()
	root := repoRoot(t)

	variantsByPlugin := make(map[string][]assets.PluginVariantSpec)
	payloadSizes := make(map[string]int)
	for _, spec := range assets.AllPluginVariants() {
		variantsByPlugin[spec.PluginID] = append(variantsByPlugin[spec.PluginID], spec)
		data, err := os.ReadFile(filepath.Join(root, "internal", "assets", filepath.FromSlash(spec.DistPath)))
		if err != nil {
			t.Fatalf("read dist %s: %v", spec.DistPath, err)
		}
		payloadSizes[spec.DistPath] = len(data)
	}

	pluginVersions := make(map[string]string, len(variantsByPlugin))
	for pluginID := range variantsByPlugin {
		ver, err := app.BuiltinPluginVersion(pluginID)
		if err == nil {
			pluginVersions[pluginID] = ver
		}
	}

	capStore, err := store.Open(filepath.Join(t.TempDir(), "caps.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer func() { _ = capStore.Close() }()
	caps, err := capStore.ListCapabilities(ctx)
	if err != nil {
		t.Fatalf("ListCapabilities: %v", err)
	}

	svc, err := app.Open(app.Options{WorkspaceDir: t.TempDir()})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	defer func() { _ = svc.Close() }()

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{Name: "parity-site", Runtime: "java"})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	psk := make([]byte, 32)
	if _, err := fmt.Sscanf(site.PSKHex, "%x", &psk); err != nil {
		t.Fatalf("decode PSKHex: %v", err)
	}
	srv, _ := sessiontest.NewServer(t, psk, func(_ context.Context, req map[string]any) map[string]any {
		if req["op"] == "plugin_list" {
			return map[string]any{"status": "ok", "cache_mode": "collectible_loader", "plugins": []any{}}
		}
		return map[string]any{"status": "error", "error_code": "unexpected_op"}
	})
	if _, err := svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &srv.URL}); err != nil {
		t.Fatalf("UpdateSite endpoint: %v", err)
	}
	listed, err := svc.ListSitePlugins(ctx, app.AdminActor(), site.ID)
	if err != nil {
		t.Fatalf("ListSitePlugins: %v", err)
	}
	listPluginVers := make(map[string]string, len(listed.Builtins))
	for _, b := range listed.Builtins {
		listPluginVers[b.PluginID] = b.PluginVer
	}

	violations := validateBuiltinCapabilityParity(builtinCapabilityParityInput{
		variantsByPlugin: variantsByPlugin,
		pluginVersions:   pluginVersions,
		capabilities:     caps,
		payloadSizes:     payloadSizes,
		listPluginVers:   listPluginVers,
		interopTextByRT:  collectInteropCorpus(t, root),
	})
	for _, v := range violations {
		t.Error(v)
	}
}

type parsedFrontendTool struct {
	name          string
	category      string
	requiredScope string
}

type parsedFrontendScope struct {
	id       string
	highRisk bool
}

func parseFrontendMCPCatalog(src string) ([]parsedFrontendTool, []parsedFrontendScope, map[string]bool, error) {
	_, restFB, ok := strings.Cut(src, "const FALLBACK_MCP_TOOLS: MCPToolInfo[] = [")
	if !ok {
		return nil, nil, nil, fmt.Errorf("missing FALLBACK_MCP_TOOLS declaration")
	}
	fbBlock, _, ok := strings.Cut(restFB, "];")
	if !ok {
		return nil, nil, nil, fmt.Errorf("unterminated FALLBACK_MCP_TOOLS array")
	}
	reObj := regexp.MustCompile(`\{[^{}]*\}`)
	reName := regexp.MustCompile(`name:\s*'([a-z0-9_]+)'`)
	reCat := regexp.MustCompile(`category:\s*'([a-z0-9_]+)'`)
	reScope := regexp.MustCompile(`required_scope:\s*'([a-z0-9:_]+)'`)
	var tools []parsedFrontendTool
	for _, raw := range reObj.FindAllString(fbBlock, -1) {
		nm := reName.FindStringSubmatch(raw)
		cat := reCat.FindStringSubmatch(raw)
		if nm == nil || cat == nil {
			continue
		}
		sc := ""
		if sm := reScope.FindStringSubmatch(raw); sm != nil {
			sc = sm[1]
		}
		tools = append(tools, parsedFrontendTool{name: nm[1], category: cat[1], requiredScope: sc})
	}

	_, restPS, ok := strings.Cut(src, "const PLUGIN_SCOPES")
	if !ok {
		return nil, nil, nil, fmt.Errorf("missing PLUGIN_SCOPES declaration")
	}
	_, restPSArr, ok := strings.Cut(restPS, "= [")
	if !ok {
		return nil, nil, nil, fmt.Errorf("malformed PLUGIN_SCOPES array")
	}
	psBlock, _, ok := strings.Cut(restPSArr, "];")
	if !ok {
		return nil, nil, nil, fmt.Errorf("unterminated PLUGIN_SCOPES array")
	}
	reScopeID := regexp.MustCompile(`id:\s*'([a-z0-9:_]+)'`)
	reHighRisk := regexp.MustCompile(`highRisk:\s*(true|false)`)
	var scopes []parsedFrontendScope
	for _, raw := range reObj.FindAllString(psBlock, -1) {
		id := reScopeID.FindStringSubmatch(raw)
		hr := reHighRisk.FindStringSubmatch(raw)
		if id == nil || hr == nil {
			continue
		}
		scopes = append(scopes, parsedFrontendScope{id: id[1], highRisk: hr[1] == "true"})
	}

	_, restHR, ok := strings.Cut(src, "const HIGH_RISK_SCOPES = new Set([")
	if !ok {
		return nil, nil, nil, fmt.Errorf("missing HIGH_RISK_SCOPES declaration")
	}
	hrBlock, _, ok := strings.Cut(restHR, "]);")
	if !ok {
		return nil, nil, nil, fmt.Errorf("unterminated HIGH_RISK_SCOPES set")
	}
	highRiskSet := make(map[string]bool)
	for _, m := range regexp.MustCompile(`'([a-z0-9:_]+)'`).FindAllStringSubmatch(hrBlock, -1) {
		highRiskSet[m[1]] = true
	}
	return tools, scopes, highRiskSet, nil
}

func validateFrontendMCPParity(mcpViewSrc string, backendTools []mcpserver.ToolSpec, backendScopes []string, isHighRisk func(string) bool) []string {
	feTools, feScopes, feHighRisk, err := parseFrontendMCPCatalog(mcpViewSrc)
	if err != nil {
		return []string{err.Error()}
	}
	var violations []string
	feToolByName := make(map[string]parsedFrontendTool, len(feTools))
	for _, ft := range feTools {
		if _, dup := feToolByName[ft.name]; dup {
			violations = append(violations, fmt.Sprintf("MCPView.tsx FALLBACK_MCP_TOOLS duplicates tool %q", ft.name))
		}
		feToolByName[ft.name] = ft
	}
	beToolByName := make(map[string]mcpserver.ToolSpec, len(backendTools))
	for _, bt := range backendTools {
		beToolByName[bt.Name] = bt
		ft, ok := feToolByName[bt.Name]
		if !ok {
			violations = append(violations, fmt.Sprintf("MCPView.tsx FALLBACK_MCP_TOOLS missing backend tool %q", bt.Name))
			continue
		}
		if ft.category != bt.Category {
			violations = append(violations, fmt.Sprintf("MCPView.tsx tool %q category = %q, want %q", bt.Name, ft.category, bt.Category))
		}
		if ft.requiredScope != bt.RequiredScope {
			violations = append(violations, fmt.Sprintf("MCPView.tsx tool %q required_scope = %q, want %q", bt.Name, ft.requiredScope, bt.RequiredScope))
		}
	}
	for name := range feToolByName {
		if _, ok := beToolByName[name]; !ok {
			violations = append(violations, fmt.Sprintf("MCPView.tsx FALLBACK_MCP_TOOLS has extra tool %q not in mcpserver", name))
		}
	}

	feScopeByID := make(map[string]bool, len(feScopes))
	beScopeSet := make(map[string]bool, len(backendScopes))
	for _, bs := range backendScopes {
		beScopeSet[bs] = true
	}
	for _, fs := range feScopes {
		if feScopeByID[fs.id] {
			violations = append(violations, fmt.Sprintf("MCPView.tsx PLUGIN_SCOPES duplicates %q", fs.id))
		}
		feScopeByID[fs.id] = true
		if !beScopeSet[fs.id] {
			violations = append(violations, fmt.Sprintf("MCPView.tsx PLUGIN_SCOPES has unknown scope %q", fs.id))
		}
		wantHigh := isHighRisk(fs.id)
		if fs.highRisk != wantHigh {
			violations = append(violations, fmt.Sprintf("MCPView.tsx PLUGIN_SCOPES[%q].highRisk = %v, want %v", fs.id, fs.highRisk, wantHigh))
		}
		if feHighRisk[fs.id] != wantHigh {
			violations = append(violations, fmt.Sprintf("MCPView.tsx HIGH_RISK_SCOPES[%q] = %v, want %v", fs.id, feHighRisk[fs.id], wantHigh))
		}
	}
	for _, bs := range backendScopes {
		if !feScopeByID[bs] {
			violations = append(violations, fmt.Sprintf("MCPView.tsx PLUGIN_SCOPES missing backend scope %q", bs))
		}
	}
	for s := range feHighRisk {
		if !beScopeSet[s] {
			violations = append(violations, fmt.Sprintf("MCPView.tsx HIGH_RISK_SCOPES has unknown scope %q", s))
		}
	}
	return violations
}

func TestFrontendMCPCatalogAndScopesMatchBackend(t *testing.T) {
	root := repoRoot(t)
	raw, err := os.ReadFile(filepath.Join(root, "frontend", "src", "components", "MCPView.tsx"))
	if err != nil {
		t.Fatalf("read MCPView.tsx: %v", err)
	}
	mcpSrv := mcpserver.New(nil)
	violations := validateFrontendMCPParity(string(raw), mcpSrv.Tools(), app.AllMCPPluginScopes(), app.IsHighRiskMCPScope)
	for _, v := range violations {
		t.Error(v)
	}
}

func validateHistoryAndFrontendBoundaries(storeMethods []string, routes []webapi.RouteSpec, lazyFiles, repeaterFiles map[string]string) []string {
	var violations []string
	for _, name := range storeMethods {
		lower := strings.ToLower(name)
		if strings.Contains(lower, "portscan") && strings.Contains(lower, "history") && (strings.Contains(lower, "delete") || strings.Contains(lower, "clear") || strings.Contains(lower, "purge")) {
			violations = append(violations, fmt.Sprintf("store method %s violates append-only port scan history policy", name))
		}
		if strings.Contains(lower, "httprepeater") && strings.Contains(lower, "history") && (strings.Contains(lower, "delete") || strings.Contains(lower, "clear") || strings.Contains(lower, "purge")) {
			violations = append(violations, fmt.Sprintf("store method %s violates append-only HTTP repeater history policy", name))
		}
		if strings.Contains(lower, "javacontainer") && strings.Contains(lower, "history") && (strings.Contains(lower, "delete") || strings.Contains(lower, "clear") || strings.Contains(lower, "purge")) {
			violations = append(violations, fmt.Sprintf("store method %s violates append-only Java container history policy", name))
		}
		if strings.Contains(lower, "dotnetcontainer") && strings.Contains(lower, "history") && (strings.Contains(lower, "delete") || strings.Contains(lower, "clear") || strings.Contains(lower, "purge")) {
			violations = append(violations, fmt.Sprintf("store method %s violates append-only .NET container history policy", name))
		}
		if strings.Contains(lower, "javaexec") && strings.Contains(lower, "history") && (strings.Contains(lower, "delete") || strings.Contains(lower, "clear") || strings.Contains(lower, "purge")) {
			violations = append(violations, fmt.Sprintf("store method %s violates append-only Java code exec history policy", name))
		}
		if strings.Contains(lower, "dotnetexec") && strings.Contains(lower, "history") && (strings.Contains(lower, "delete") || strings.Contains(lower, "clear") || strings.Contains(lower, "purge")) {
			violations = append(violations, fmt.Sprintf("store method %s violates append-only .NET code exec history policy", name))
		}
		if strings.Contains(lower, "javainspector") && strings.Contains(lower, "history") && (strings.Contains(lower, "delete") || strings.Contains(lower, "clear") || strings.Contains(lower, "purge")) {
			violations = append(violations, fmt.Sprintf("store method %s violates append-only Java inspector history policy", name))
		}
		if strings.Contains(lower, "plugin") && (strings.Contains(lower, "history") || strings.Contains(lower, "cache")) && (strings.Contains(lower, "delete") || strings.Contains(lower, "clear") || strings.Contains(lower, "purge")) {
			violations = append(violations, fmt.Sprintf("store method %s violates append-only plugin history policy", name))
		}
		if (strings.Contains(lower, "generatorhistory") || strings.Contains(lower, "procnethistory")) &&
			(strings.Contains(lower, "clear") || strings.Contains(lower, "purge") || strings.Contains(lower, "deleteall")) {
			violations = append(violations, fmt.Sprintf("store method %s violates no-bulk-clear history policy", name))
		}
	}

	allowedSingleDeleteHistories := map[string]bool{
		"DELETE /api/generator/history/{entryId}":           true,
		"DELETE /api/sites/{id}/procnet/history/{entryId}":  true,
		"DELETE /api/sites/{id}/database/history/{entryId}": true,
		"DELETE /api/sites/{id}/database/history":           true,
	}
	for _, rt := range routes {
		if rt.Method != http.MethodDelete {
			continue
		}
		pat := rt.Pattern()
		if (strings.Contains(rt.Path, "/history") || strings.Contains(rt.Path, "/plugins/cache")) && !allowedSingleDeleteHistories[pat] {
			violations = append(violations, fmt.Sprintf("route %q violates history deletion boundary", pat))
		}
	}

	for rel, src := range lazyFiles {
		if strings.Contains(src, "lazy(") && !strings.Contains(src, "RouteErrorBoundary") {
			violations = append(violations, fmt.Sprintf("%s uses lazy() without RouteErrorBoundary", rel))
		}
	}

	reLocalStorage := regexp.MustCompile(`localStorage\.(?:getItem|setItem|removeItem)\s*\(([^)]*)\)`)
	for rel, src := range repeaterFiles {
		for _, m := range reLocalStorage.FindAllStringSubmatch(src, -1) {
			arg := strings.TrimSpace(m[1])
			if !strings.HasPrefix(arg, "REPEATER_SPLIT_STORAGE_KEY") {
				violations = append(violations, fmt.Sprintf("%s accesses localStorage with non-exempt key %q (HTTP repeater history must use SQLite API)", rel, arg))
			}
		}
	}
	slices.Sort(violations)
	return violations
}

func TestHistoryDeletionBoundariesAndFrontendLazyStorageGuardrail(t *testing.T) {
	root := repoRoot(t)
	storeType := reflect.TypeFor[*store.Store]()
	storeMethods := make([]string, 0, storeType.NumMethod())
	for m := range storeType.Methods() {
		storeMethods = append(storeMethods, m.Name)
	}

	webSrv := webapi.New(nil, mcpserver.New(nil), nil, "")
	lazyFiles := make(map[string]string)
	for _, rel := range []string{"frontend/src/App.tsx", "frontend/src/components/SiteWorkspaceWindow.tsx"} {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		lazyFiles[rel] = string(raw)
	}

	repeaterFiles := make(map[string]string)
	repeaterMain := filepath.Join(root, "frontend", "src", "components", "HttpRepeaterView.tsx")
	mainRaw, err := os.ReadFile(repeaterMain)
	if err != nil {
		t.Fatalf("read HttpRepeaterView.tsx: %v", err)
	}
	repeaterFiles["frontend/src/components/HttpRepeaterView.tsx"] = string(mainRaw)

	subDir := filepath.Join(root, "frontend", "src", "components", "http-repeater")
	if err := filepath.WalkDir(subDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() || (!strings.HasSuffix(path, ".ts") && !strings.HasSuffix(path, ".tsx")) {
			return walkErr
		}
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		rel, _ := filepath.Rel(root, path)
		repeaterFiles[filepath.ToSlash(rel)] = string(raw)
		return nil
	}); err != nil {
		t.Fatalf("walk http-repeater: %v", err)
	}

	violations := validateHistoryAndFrontendBoundaries(storeMethods, webSrv.Routes(), lazyFiles, repeaterFiles)
	for _, v := range violations {
		t.Error(v)
	}
}

func validateMCPToolProjectionAndScopeParity(
	registered []mcpserver.ToolSpec,
	projectedByRT map[string][]string,
	scopedListByRT map[string][]string,
) []string {
	var violations []string
	controlPlane := make(map[string]bool)
	siteBound := make(map[string]bool)
	for _, spec := range registered {
		if mcpserver.IsWorkspaceControlPlaneToolCategory(spec.Category) {
			controlPlane[spec.Name] = true
		} else {
			siteBound[spec.Name] = true
		}
	}

	projectedAnywhere := make(map[string]bool)
	for _, rt := range sortedMapKeys(projectedByRT) {
		projSet := make(map[string]bool)
		for _, name := range projectedByRT[rt] {
			if strings.HasPrefix(name, "api:") {
				continue
			}
			projSet[name] = true
			projectedAnywhere[name] = true
			if controlPlane[name] {
				violations = append(violations, fmt.Sprintf("runtime %q projectedToolsForSite must not include workspace control-plane tool %q", rt, name))
			}
		}

		if scoped, hasScoped := scopedListByRT[rt]; hasScoped {
			want := make(map[string]bool, len(controlPlane)+len(projSet))
			for name := range controlPlane {
				want[name] = true
			}
			for name := range projSet {
				want[name] = true
			}
			got := make(map[string]bool, len(scoped))
			for _, name := range scoped {
				got[name] = true
			}
			for _, name := range sortedMapKeys(want) {
				if !got[name] {
					violations = append(violations, fmt.Sprintf("runtime %q tools/list?site_id omitted tool %q present in control-plane ∪ projectedToolsForSite", rt, name))
				}
			}
			for _, name := range sortedMapKeys(got) {
				if !want[name] {
					violations = append(violations, fmt.Sprintf("runtime %q tools/list?site_id exposed tool %q absent from control-plane ∪ projectedToolsForSite", rt, name))
				}
			}
		}
	}

	for _, name := range sortedMapKeys(siteBound) {
		if !projectedAnywhere[name] {
			violations = append(violations, fmt.Sprintf("site-bound MCP tool %q is registered but never projected in projectedToolsForSite for any runtime", name))
		}
	}
	slices.Sort(violations)
	return violations
}

func mcpJSONRPCPost(t *testing.T, endpointURL, token, siteHeader, body string) []byte {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, endpointURL, strings.NewReader(body))
	if err != nil {
		t.Fatalf("new mcp request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+token)
	if siteHeader != "" {
		req.Header.Set("X-NoOne-Site-ID", siteHeader)
	}
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("mcp request failed: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("mcp status = %d, want 200", resp.StatusCode)
	}
	var buf strings.Builder
	chunk := make([]byte, 4096)
	for {
		n, readErr := resp.Body.Read(chunk)
		if n > 0 {
			buf.Write(chunk[:n])
		}
		if readErr != nil {
			break
		}
	}
	return []byte(buf.String())
}

func TestMCPProjectedToolsAndScopeFilterParity(t *testing.T) {
	ctx := context.Background()
	svc, err := app.Open(app.Options{WorkspaceDir: t.TempDir()})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	defer func() { _ = svc.Close() }()
	issued, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}
	mcpSrv := mcpserver.New(svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("mcpSrv.Start: %v", err)
	}
	defer func() { _ = mcpSrv.Stop(ctx) }()

	runtimes := []string{"java", "php", "dotnet", "nodejs", "asp"}
	projectedByRT := make(map[string][]string, len(runtimes))
	scopedListByRT := make(map[string][]string, len(runtimes))

	for _, rt := range runtimes {
		site, createErr := svc.CreateSite(ctx, app.CreateSiteInput{Name: "ProjParity-" + rt, Runtime: rt})
		if createErr != nil {
			t.Fatalf("CreateSite(%s): %v", rt, createErr)
		}
		if rt == "java" {
			var javaKeys envelope.DerivedKeys
			var javaEpID [envelope.EndpointIDSize]byte
			javaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				hdr, _, unpackErr := envelope.UnpackFrame(javaKeys, raw, envelope.UnpackOptions{NowUnix: uint32(time.Now().Unix())})
				if unpackErr != nil {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				respPlain, _ := handshake.EncodeResponse(&handshake.EndpointCapabilities{
					Status:         "ok",
					BootInstanceID: "boot-java-guardrail",
					Runtime:        handshake.RuntimeInfo{Language: "java", Version: "17", WorkerModel: "resident"},
					Capabilities: handshake.Capabilities{
						MemoryResident:   true,
						WebSocketUpgrade: true,
						ChunkedStreaming: true,
						HostTrack:        "java_servlet",
					},
					BuiltinAPIs: []string{"fs.stat_read"},
				})
				nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
				wire, _ := envelope.PackFrame(javaKeys, envelope.Header{
					Mode: hdr.Mode, Flags: envelope.FlagResponse, EndpointID: javaEpID, Nonce: nonce, TraceID: hdr.TraceID,
				}, respPlain)
				w.Header().Set("Content-Type", "application/octet-stream")
				_, _ = w.Write(wire)
			}))
			t.Cleanup(javaSrv.Close)
			psk, decErr := hex.DecodeString(site.PSKHex)
			if decErr != nil {
				t.Fatalf("decode java site PSK: %v", decErr)
			}
			siteBaseID, baseErr := envelope.DefaultSiteBaseID(psk)
			if baseErr != nil {
				t.Fatalf("DefaultSiteBaseID: %v", baseErr)
			}
			javaKeys, err = envelope.DeriveKeys(psk, siteBaseID)
			if err != nil {
				t.Fatalf("DeriveKeys: %v", err)
			}
			javaEpID = envelope.MakeEndpointID(siteBaseID, [envelope.WorkerSubIDSize]byte{0, 0, 0, 7})
			if _, updErr := svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &javaSrv.URL}); updErr != nil {
				t.Fatalf("UpdateSite java endpoint: %v", updErr)
			}
			if _, chkErr := svc.CheckConnection(ctx, app.AdminActor(), site.ID); chkErr != nil {
				t.Fatalf("CheckConnection resident java site: %v", chkErr)
			}
		}

		getSiteBody := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_site","arguments":{"site_id":%q}}}`, site.ID)
		getSiteRaw := mcpJSONRPCPost(t, st.URL, issued.Token, "", getSiteBody)
		var callResp struct {
			Result struct {
				IsError bool `json:"isError"`
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"result"`
		}
		if err := json.Unmarshal(getSiteRaw, &callResp); err != nil || callResp.Result.IsError || len(callResp.Result.Content) == 0 {
			t.Fatalf("get_site(%s) decode failed: err=%v raw=%s", rt, err, string(getSiteRaw))
		}
		var sitePayload struct {
			Site struct {
				SupportedTools []string `json:"supported_tools"`
			} `json:"site"`
		}
		if err := json.Unmarshal([]byte(callResp.Result.Content[0].Text), &sitePayload); err != nil {
			t.Fatalf("decode get_site(%s) payload: %v", rt, err)
		}
		projectedByRT[rt] = sitePayload.Site.SupportedTools

		listRaw := mcpJSONRPCPost(t, st.URL, issued.Token, site.ID, `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`)
		var listResp struct {
			Result struct {
				Tools []struct {
					Name string `json:"name"`
				} `json:"tools"`
			} `json:"result"`
		}
		if err := json.Unmarshal(listRaw, &listResp); err != nil {
			t.Fatalf("decode tools/list(%s): %v", rt, err)
		}
		names := make([]string, 0, len(listResp.Result.Tools))
		for _, tool := range listResp.Result.Tools {
			names = append(names, tool.Name)
		}
		scopedListByRT[rt] = names

		if rt != "java" && (slices.Contains(names, "list_java_components") || slices.Contains(names, "remove_java_component") ||
			slices.Contains(names, "inspect_java_code_exec") || slices.Contains(names, "run_java_bytecode") || slices.Contains(names, "run_java_snippet") ||
			slices.Contains(names, "list_java_script_plugins") || slices.Contains(names, "run_java_script_plugin") ||
			slices.Contains(names, "manage_java_jna_tool") || slices.Contains(names, "invoke_java_native") ||
			slices.Contains(names, "load_java_jar") || slices.Contains(names, "invoke_java_jar") || slices.Contains(names, "unload_java_jar") ||
			slices.Contains(names, "execute_native_shellcode") || slices.Contains(names, "execute_native_pe")) {
			t.Errorf("non-java runtime %q leaked java tools in tools/list: %v", rt, names)
		}
		if rt != "dotnet" && (slices.Contains(names, "list_dotnet_components") || slices.Contains(names, "remove_dotnet_component") ||
			slices.Contains(names, "audit_dotnet_config") || slices.Contains(names, "inspect_dotnet_native") ||
			slices.Contains(names, "execute_dotnet_native_shellcode") || slices.Contains(names, "execute_dotnet_native_pe")) {
			t.Errorf("non-dotnet runtime %q leaked dotnet tools in tools/list: %v", rt, names)
		}
		if rt == "dotnet" {
			for _, wantTool := range []string{
				"list_dotnet_components",
				"remove_dotnet_component",
				"audit_dotnet_config",
				"inspect_dotnet_native",
				"execute_dotnet_native_shellcode",
				"execute_dotnet_native_pe",
			} {
				if !slices.Contains(names, wantTool) {
					t.Errorf("dotnet runtime omitted expected tool %q in tools/list: %v", wantTool, names)
				}
			}
			for _, javaOnlyTool := range []string{"execute_native_shellcode", "execute_native_pe"} {
				if slices.Contains(names, javaOnlyTool) {
					t.Errorf("dotnet runtime leaked Java-only tool %q in tools/list: %v", javaOnlyTool, names)
				}
			}
		}
	}

	for _, v := range validateMCPToolProjectionAndScopeParity(mcpSrv.Tools(), projectedByRT, scopedListByRT) {
		t.Error(v)
	}
}

func extractAllJSXOpeningTags(src string) []string {
	var tags []string
	for i := 0; i < len(src); i++ {
		if src[i] != '<' || i+1 >= len(src) {
			continue
		}
		next := src[i+1]
		if (next < 'a' || next > 'z') && (next < 'A' || next > 'Z') {
			continue
		}
		j := i + 1
		braceDepth := 0
		quote := byte(0)
		for j < len(src) {
			ch := src[j]
			if quote != 0 {
				if ch == '\\' {
					j += 2
					continue
				}
				if ch == quote {
					quote = 0
				}
				j++
				continue
			}
			if ch == '"' || ch == '\'' || ch == '`' {
				quote = ch
				j++
				continue
			}
			if ch == '{' {
				braceDepth++
				j++
				continue
			}
			if ch == '}' && braceDepth > 0 {
				braceDepth--
				j++
				continue
			}
			if ch == '>' && braceDepth == 0 {
				tags = append(tags, src[i:j+1])
				i = j
				break
			}
			j++
		}
	}
	return tags
}

var (
	reEmptyStateAnnounceAttr = regexp.MustCompile(`\bannounce(?:\s*=\s*\{\s*true\s*\})?(?:\s|/?>)`)
	reStaticAriaLive         = regexp.MustCompile(`\baria-live\s*=\s*["'](polite|assertive)["']`)
	reDynamicAriaLive        = regexp.MustCompile(`\baria-live\s*=\s*\{([^}]*)\}`)
	reAriaLiveZeroGate       = regexp.MustCompile(`(?:length|count)\s*(?:>|!==)\s*0`)
	reSrOnlyClass            = regexp.MustCompile(`\bsr-only\b`)
)

func validateFrontendEmptyStateLiveRegions(files map[string]string) []string {
	var violations []string
	for _, rel := range sortedMapKeys(files) {
		if strings.HasSuffix(rel, "/EmptyState.tsx") || rel == "EmptyState.tsx" {
			continue
		}
		emptyTags := extractJSXOpeningTags(files[rel], "EmptyState")
		hasAnnouncingEmpty := false
		for _, tag := range emptyTags {
			if reEmptyStateAnnounceAttr.MatchString(tag.raw) {
				hasAnnouncingEmpty = true
				break
			}
		}
		if !hasAnnouncingEmpty {
			continue
		}
		for _, tag := range extractAllJSXOpeningTags(files[rel]) {
			if reSrOnlyClass.MatchString(tag) {
				continue
			}
			if m := reStaticAriaLive.FindStringSubmatch(tag); m != nil {
				violations = append(violations, fmt.Sprintf("%s declares non-sr-only static aria-live=%q alongside <EmptyState announce>", rel, m[1]))
				continue
			}
			if m := reDynamicAriaLive.FindStringSubmatch(tag); m != nil {
				expr := m[1]
				if (strings.Contains(expr, "polite") || strings.Contains(expr, "assertive")) && !reAriaLiveZeroGate.MatchString(expr) {
					violations = append(violations, fmt.Sprintf("%s declares dynamic aria-live={%s} alongside <EmptyState announce> without a > 0 count gate", rel, strings.TrimSpace(expr)))
				}
			}
		}
	}
	return violations
}

func TestFrontendEmptyStateNoDuplicateLiveRegions(t *testing.T) {
	root := repoRoot(t)
	files := make(map[string]string)
	base := filepath.Join(root, "frontend", "src")
	err := filepath.WalkDir(base, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() || !strings.HasSuffix(path, ".tsx") || strings.HasSuffix(path, ".test.tsx") {
			return walkErr
		}
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		rel, _ := filepath.Rel(root, path)
		files[filepath.ToSlash(rel)] = string(raw)
		return nil
	})
	if err != nil {
		t.Fatalf("walk frontend/src: %v", err)
	}
	for _, v := range validateFrontendEmptyStateLiveRegions(files) {
		t.Error(v)
	}
}
