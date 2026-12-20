package guardrails

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"noone/internal/app"
	"noone/internal/assets"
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
		opsec.OperationFileMkdir:    true,
		opsec.OperationFileRename:   true,
		opsec.OperationFileSetAttr:  true,
		opsec.OperationFileTransfer: true,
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

		if pluginID == assets.PluginIDPrivCore {
			if _, exposed := in.listPluginVers[pluginID]; exposed {
				violations = append(violations, "internal plugin priv.core must be excluded from ListSitePlugins")
			}
		} else {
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
			if pluginID != assets.PluginIDPrivCore && !coveredRTs[v.Runtime] {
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
		if (strings.Contains(lower, "generatorhistory") || strings.Contains(lower, "procnethistory") || strings.Contains(lower, "javacontainerhistory")) &&
			(strings.Contains(lower, "clear") || strings.Contains(lower, "purge") || strings.Contains(lower, "deleteall")) {
			violations = append(violations, fmt.Sprintf("store method %s violates no-bulk-clear history policy", name))
		}
	}

	allowedSingleDeleteHistories := map[string]bool{
		"DELETE /api/generator/history/{entryId}":                 true,
		"DELETE /api/sites/{id}/procnet/history/{entryId}":        true,
		"DELETE /api/sites/{id}/java-container/history/{entryId}": true,
	}
	for _, rt := range routes {
		if rt.Method != http.MethodDelete {
			continue
		}
		pat := rt.Pattern()
		if strings.Contains(rt.Path, "/history") && !allowedSingleDeleteHistories[pat] {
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
	sort.Strings(violations)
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
