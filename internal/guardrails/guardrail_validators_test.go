package guardrails

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"noone/internal/assets"
	"noone/internal/mcpserver"
	"noone/internal/store"
	"noone/internal/webapi"
)

func TestClassicASPES3ValidatorPositiveAndNegative(t *testing.T) {
	positives := []struct {
		name      string
		src       string
		allowJSON bool
	}{
		{
			name:      "es3_regex_comma_and_indexof",
			src:       `<%@ Language="JScript" %><% var toks = csv.split(/[\s,]+/); if (toks[0].indexOf(":") >= 0) { var x = 10 / 2; } %>`,
			allowJSON: false,
		},
		{
			name:      "es3_comments_and_strings_ignored",
			src:       `// const x = () => {};` + "\n" + `var s = "let a = [1, ]; JSON.parse()"; /* class Foo {} */`,
			allowJSON: false,
		},
		{
			name:      "jscript58_allows_json",
			src:       `var out = JSON.stringify({ ok: 1 }); var obj = JSON.parse(out);`,
			allowJSON: true,
		},
	}
	for _, tc := range positives {
		t.Run("ok_"+tc.name, func(t *testing.T) {
			if err := checkClassicASPES3Source("proc_net_js58_win.asp.js", tc.src, tc.allowJSON); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}

	negatives := []struct {
		name      string
		src       string
		allowJSON bool
	}{
		{name: "const_keyword", src: `const x = 1;`, allowJSON: true},
		{name: "arrow_fn", src: `var f = function() {}; var g = (x) => x;`, allowJSON: true},
		{name: "template_literal", src: "var s = `hello ${x}`;", allowJSON: true},
		{name: "trailing_comma_object", src: `var o = { a: 1, };`, allowJSON: true},
		{name: "es5_object_keys", src: `var k = Object.keys(o);`, allowJSON: true},
		{name: "es5_array_foreach", src: `arr.forEach(function(x) {});`, allowJSON: true},
		{name: "json_in_universal", src: `var s = JSON.stringify({});`, allowJSON: false},
	}
	for _, tc := range negatives {
		t.Run("fail_"+tc.name, func(t *testing.T) {
			if err := checkClassicASPES3Source("sample.asp.js", tc.src, tc.allowJSON); err == nil {
				t.Fatalf("expected ES3 violation for %s, got nil", tc.src)
			}
		})
	}
}

func TestDocLinkAnchorAndSymbolValidatorPositiveAndNegative(t *testing.T) {
	root := t.TempDir()
	mustWrite := func(rel, content string) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	mustWrite("internal/webapi/routes.go", "package webapi\ntype Server struct{}\nfunc (s *Server) Routes() {}\n")
	mustWrite("frontend/scripts/check-i18n.mjs", "export default function check() {}\n")
	mustWrite("docs/subsystems/connectors-plugins.md", "# 连接器\n\n### 4. 新增内置插件规范\n\n## 约束\n")

	okCases := []struct {
		name   string
		relDoc string
		doc    string
		ref    markdownLinkRef
	}{
		{
			name:   "cjk_anchor_resolves",
			relDoc: "docs/code-standards.md",
			doc:    "",
			ref:    markdownLinkRef{label: "新增内置插件规范", target: "subsystems/connectors-plugins.md#4-新增内置插件规范", line: 3},
		},
		{
			name:   "qualified_symbol_resolves",
			relDoc: "docs/a.md",
			doc:    "",
			ref:    markdownLinkRef{label: "`Server.Routes`", target: "../internal/webapi/routes.go", line: 5},
		},
		{
			name:   "special_filename_label_allowed",
			relDoc: "docs/a.md",
			doc:    "",
			ref:    markdownLinkRef{label: "`check-i18n.mjs`", target: "../frontend/scripts/check-i18n.mjs", line: 7},
		},
		{
			name:   "external_github_line_anchor_exempt",
			relDoc: "docs/a.md",
			doc:    "",
			ref:    markdownLinkRef{label: "`routes.go`", target: "https://github.com/org/repo/blob/main/routes.go#L12", line: 9},
		},
		{
			name:   "plan_ref_to_pruned_subsystem_doc_allowed",
			relDoc: "docs/plans/future.md",
			doc:    "",
			ref:    markdownLinkRef{label: "webapi", target: "../subsystems/webapi-mcp.md", line: 2},
		},
	}
	for _, tc := range okCases {
		t.Run("ok_"+tc.name, func(t *testing.T) {
			if vs := validateDocLinkAnchorAndSymbol(tc.relDoc, tc.doc, tc.ref, root); len(vs) > 0 {
				t.Fatalf("unexpected violations: %v", vs)
			}
		})
	}

	failCases := []struct {
		name string
		ref  markdownLinkRef
		want string
	}{
		{
			name: "hardcoded_line_anchor",
			ref:  markdownLinkRef{label: "`routes.go`", target: "../internal/webapi/routes.go#L10-L20", line: 4},
			want: "hardcoded line anchor",
		},
		{
			name: "missing_markdown_anchor",
			ref:  markdownLinkRef{label: "bad", target: "subsystems/connectors-plugins.md#nonexistent-heading", line: 6},
			want: "missing markdown anchor",
		},
		{
			name: "missing_symbol",
			ref:  markdownLinkRef{label: "`NonExistentHandler`", target: "../internal/webapi/routes.go", line: 8},
			want: "missing symbol",
		},
	}
	for _, tc := range failCases {
		t.Run("fail_"+tc.name, func(t *testing.T) {
			vs := validateDocLinkAnchorAndSymbol("docs/a.md", "", tc.ref, root)
			if len(vs) == 0 || !strings.Contains(strings.Join(vs, "\n"), tc.want) {
				t.Fatalf("violations = %v, want substring %q", vs, tc.want)
			}
		})
	}
}

func TestCrossLayerValidatorsPositiveAndNegative(t *testing.T) {
	t.Run("opsec_integrity", func(t *testing.T) {
		okInput := opsecIntegrityInput{
			catalogIDs:     map[string]bool{"cmd.exec": true, "file.setattr": true},
			routeMappings:  map[string]string{"POST /api/sites/{id}/cmd/exec": "cmd.exec", "POST /api/sites/{id}/files/attributes": "file.setattr"},
			toolMappings:   map[string]string{"exec_command": "cmd.exec"},
			webapiPatterns: map[string]bool{"POST /api/sites/{id}/cmd/exec": true, "POST /api/sites/{id}/files/attributes": true},
			mcpTools:       map[string]bool{"exec_command": true},
		}
		if vs := validateOpsecCrossLayerIntegrity(okInput); len(vs) > 0 {
			t.Fatalf("unexpected opsec violations: %v", vs)
		}
		badInput := okInput
		badInput.toolMappings = map[string]string{"collect_proc_net": "unknown.op"}
		if vs := validateOpsecCrossLayerIntegrity(badInput); len(vs) < 3 {
			t.Fatalf("expected missing tool, unknown op, and unmapped op violations, got %v", vs)
		}
	})

	t.Run("capability_parity_with_prerelease_and_priv_core_exemption", func(t *testing.T) {
		okInput := builtinCapabilityParityInput{
			variantsByPlugin: map[string][]assets.PluginVariantSpec{
				"fs.manager": {
					{VariantID: "php53-universal", PluginID: "fs.manager", Runtime: "php", DistPath: "plugins/fs_manager.php"},
				},
				assets.PluginIDPrivCore: {
					{VariantID: "net8-windows", PluginID: assets.PluginIDPrivCore, Runtime: "dotnet", DistPath: "priv/PrivCorePlugin_net8_win.dll"},
				},
			},
			pluginVersions: map[string]string{
				"fs.manager":            "1.2.0-rc.1",
				assets.PluginIDPrivCore: "1.0.0-beta.2",
			},
			capabilities: []store.CapabilityRegistryEntry{
				{PluginID: "fs.manager", Version: "1.2.0-rc.1", RiskLevel: "mutating", ExecutionMode: "in_process_payload", SupportedRuntimes: []string{"php"}, AIToolSchemaJSON: `{"type":"object"}`},
				{PluginID: assets.PluginIDPrivCore, Version: "1.0.0-beta.2", RiskLevel: "critical", ExecutionMode: "in_process_payload", SupportedRuntimes: []string{"dotnet"}, AIToolSchemaJSON: `{"type":"object"}`},
			},
			payloadSizes: map[string]int{
				"plugins/fs_manager.php":           12000,
				"priv/PrivCorePlugin_net8_win.dll": 65000,
			},
			listPluginVers: map[string]string{"fs.manager": "1.2.0-rc.1"},
			interopTextByRT: map[string]string{
				"php": "fs_manager.php",
			},
		}
		if vs := validateBuiltinCapabilityParity(okInput); len(vs) > 0 {
			t.Fatalf("unexpected parity violations: %v", vs)
		}
		badInput := okInput
		badInput.pluginVersions = map[string]string{"fs.manager": "1.2.0", assets.PluginIDPrivCore: "1.0.0-beta.2"}
		badInput.listPluginVers = map[string]string{"fs.manager": "1.2.0-rc.1", assets.PluginIDPrivCore: "1.0.0-beta.2"}
		badInput.payloadSizes = map[string]int{"plugins/fs_manager.php": 300000, "priv/PrivCorePlugin_net8_win.dll": 140000}
		if vs := validateBuiltinCapabilityParity(badInput); len(vs) < 5 {
			t.Fatalf("expected version/priv.core/size violations, got %v", vs)
		}
	})

	t.Run("frontend_mcp_catalog_parity", func(t *testing.T) {
		feSrc := `
const HIGH_RISK_SCOPES = new Set([
  'cmd:exec',
]);
const PLUGIN_SCOPES = [
  { id: 'cmd:exec', label: 'cmd:exec', descKey: 'x', highRisk: true },
];
const FALLBACK_MCP_TOOLS: MCPToolInfo[] = [
  { name: 'list_sites', description: 'd', category: 'site_onboarding' },
  { name: 'exec_command', description: 'd', category: 'cmd_exec', required_scope: 'cmd:exec' },
];
`
		beTools := []mcpserver.ToolSpec{
			{Name: "list_sites", Category: "site_onboarding"},
			{Name: "exec_command", Category: "cmd_exec", RequiredScope: "cmd:exec"},
		}
		isHigh := func(s string) bool { return s == "cmd:exec" }
		if vs := validateFrontendMCPParity(feSrc, beTools, []string{"cmd:exec"}, isHigh); len(vs) > 0 {
			t.Fatalf("unexpected frontend MCP parity violations: %v", vs)
		}
		beToolsWithExtra := make([]mcpserver.ToolSpec, 0, len(beTools)+1)
		beToolsWithExtra = append(beToolsWithExtra, beTools...)
		beToolsWithExtra = append(beToolsWithExtra, mcpserver.ToolSpec{Name: "export_site_share_links", Category: "site_onboarding"})
		if vs := validateFrontendMCPParity(feSrc, beToolsWithExtra, []string{"cmd:exec", "file:read"}, isHigh); len(vs) < 2 {
			t.Fatalf("expected missing tool and scope violations, got %v", vs)
		}
	})

	t.Run("history_and_frontend_storage_boundaries", func(t *testing.T) {
		routes := []webapi.RouteSpec{
			{Method: http.MethodDelete, Path: "/api/sites/{id}/files/cache"},
			{Method: http.MethodDelete, Path: "/api/sites/{id}/procnet/history/{entryId}"},
			{Method: http.MethodDelete, Path: "/api/sites/{id}/database/history/{entryId}"},
			{Method: http.MethodDelete, Path: "/api/sites/{id}/database/history"},
		}
		lazy := map[string]string{"App.tsx": "const X = lazy(() => import('./X')); return <RouteErrorBoundary />;"}
		rep := map[string]string{"HttpRepeaterView.tsx": "localStorage.getItem(REPEATER_SPLIT_STORAGE_KEY);"}
		if vs := validateHistoryAndFrontendBoundaries([]string{"DeleteProcNetHistory", "ListPortScanHistory"}, routes, lazy, rep); len(vs) > 0 {
			t.Fatalf("unexpected boundary violations: %v", vs)
		}
		badRoutes := []webapi.RouteSpec{{Method: http.MethodDelete, Path: "/api/sites/{id}/http-repeater/history"}}
		badLazy := map[string]string{"App.tsx": "const X = lazy(() => import('./X'));"}
		badRep := map[string]string{"HttpRepeaterView.tsx": "localStorage.setItem('repeater-history', '[]');"}
		if vs := validateHistoryAndFrontendBoundaries([]string{"DeletePortScanHistory", "ClearGeneratorHistory"}, badRoutes, badLazy, badRep); len(vs) < 5 {
			t.Fatalf("expected 5 boundary violations, got %v", vs)
		}
	})

	t.Run("mcp_tool_projection_and_scope_parity", func(t *testing.T) {
		tools := []mcpserver.ToolSpec{
			{Name: "list_sites", Category: "site_onboarding"},
			{Name: "list_traffic_profiles", Category: "traffic_profile"},
			{Name: "get_site", Category: "site_onboarding"},
			{Name: "connect_site", Category: "diagnostics"},
			{Name: "list_java_components", Category: "java_container"},
		}
		okProj := map[string][]string{
			"java": {"connect_site", "list_java_components", "api:sys.env_probe"},
			"php":  {"connect_site"},
		}
		okScoped := map[string][]string{
			"java": {"list_sites", "list_traffic_profiles", "get_site", "connect_site", "list_java_components"},
			"php":  {"list_sites", "list_traffic_profiles", "get_site", "connect_site"},
		}
		if vs := validateMCPToolProjectionAndScopeParity(tools, okProj, okScoped); len(vs) > 0 {
			t.Fatalf("unexpected projection parity violations: %v", vs)
		}
		badProj := map[string][]string{
			"java": {"get_site"},
			"php":  {"connect_site"},
		}
		badScoped := map[string][]string{
			"java": {"list_sites", "list_traffic_profiles", "get_site", "connect_site"},
			"php":  {"list_sites", "list_traffic_profiles", "get_site", "connect_site", "list_java_components"},
		}
		if vs := validateMCPToolProjectionAndScopeParity(tools, badProj, badScoped); len(vs) < 4 {
			t.Fatalf("expected control-plane, unprojected, and scope-mismatch violations, got %v", vs)
		}
	})

	t.Run("frontend_empty_state_duplicate_live_regions", func(t *testing.T) {
		okFiles := map[string]string{
			"frontend/src/components/empty/EmptyState.tsx": `<div role="status" aria-live="polite" />`,
			"frontend/src/components/A.tsx":                `<div className="sr-only" aria-live="polite">{msg}</div><EmptyState size="row" announce title="x" />`,
			"frontend/src/components/B.tsx":                `<span aria-live={q && items.length > 0 ? 'polite' : 'off'}>{n}</span><EmptyState size="row" announce title="x" />`,
			"frontend/src/components/C.tsx":                `<span aria-live="polite">{n}</span><EmptyState size="row" title="x" />`,
		}
		if vs := validateFrontendEmptyStateLiveRegions(okFiles); len(vs) > 0 {
			t.Fatalf("unexpected duplicate aria-live violations: %v", vs)
		}
		badFiles := map[string]string{
			"frontend/src/components/StaticBadge.tsx":  `<Badge aria-live="polite">{n}</Badge><EmptyState size="row" announce title="x" />`,
			"frontend/src/components/UngatedCount.tsx": `<span aria-live={q ? 'polite' : 'off'}>{n}</span><EmptyState size="row" announce title="x" />`,
		}
		if vs := validateFrontendEmptyStateLiveRegions(badFiles); len(vs) != 2 {
			t.Fatalf("expected 2 duplicate aria-live violations, got %v", vs)
		}
	})

	t.Run("frontend_mcp_desc_catalog_parity", func(t *testing.T) {
		okDesc := "export const MCP_TOOL_DESC_KEYS: Readonly<Record<string, I18nKey>> = {\n  list_sites: 'mcp.tool.list_sites',\n};\n"
		beTools := []mcpserver.ToolSpec{{Name: "list_sites", Category: "site_onboarding"}}
		en := map[string]string{"mcp.tool.list_sites": "List sites"}
		zh := map[string]string{"mcp.tool.list_sites": "列出站点"}
		if vs := validateFrontendMCPDescCatalogParity(okDesc, beTools, en, zh); len(vs) > 0 {
			t.Fatalf("unexpected desc catalog violations: %v", vs)
		}
		badDesc := "export const MCP_TOOL_DESC_KEYS: Readonly<Record<string, I18nKey>> = {\n  orphan_tool: 'mcp.tool.missing',\n};\n"
		if vs := validateFrontendMCPDescCatalogParity(badDesc, beTools, en, zh); len(vs) < 2 {
			t.Fatalf("expected missing & orphan tool violations, got %v", vs)
		}
	})

	t.Run("frontend_mcp_category_canonicalization", func(t *testing.T) {
		mcpViewStub := `const FALLBACK_MCP_TOOLS: MCPToolInfo[] = [
  { name: 'list_sites', description: '', category: 'site_onboarding' },
];
const PLUGIN_SCOPES = [
  { id: 'file:read', labelKey: 'mcp.scope_file_read', highRisk: false },
];
const HIGH_RISK_SCOPES = new Set([]);
`
		okTools := []mcpserver.ToolSpec{{Name: "list_sites", Category: "site_onboarding"}}
		if vs := validateFrontendMCPParity(mcpViewStub, okTools, []string{"file:read"}, func(string) bool { return false }); len(vs) > 0 {
			t.Fatalf("unexpected parity violations: %v", vs)
		}
		for _, badCat := range []string{"", " site_onboarding ", "plugin-manage", "Database"} {
			badTools := []mcpserver.ToolSpec{{Name: "list_sites", Category: badCat}}
			vs := validateFrontendMCPParity(mcpViewStub, badTools, []string{"file:read"}, func(string) bool { return false })
			if !slices.ContainsFunc(vs, func(s string) bool { return strings.Contains(s, "non-canonical snake_case category") }) {
				t.Fatalf("expected non-canonical category violation for %q, got %v", badCat, vs)
			}
		}
	})
}

func TestDotNetConnectorSourceValidatorPositiveAndNegative(t *testing.T) {
	okSrc := `// x => x + 1; yield return 1; new { a = 1 }; delegate() {}
public sealed class NoOneConnector {
    private const string S = "a => b; new { x = 1 }";
    private const string V = @"yield return 0; delegate() {}";
    public int Add(int a, int b) { return a + b; }
}`
	if err := checkDotNetConnectorSource("ok.cs", okSrc); err != nil {
		t.Fatalf("unexpected violation on valid C# 3.0 source: %v", err)
	}
	for _, tc := range []struct {
		name string
		src  string
	}{
		{"lambda", `class C { void F() { Action a = () => {}; } }`},
		{"anon_delegate", `class C { void F() { Action a = delegate() {}; } }`},
		{"yield_return", `class C { IEnumerable F() { yield return 1; } }`},
		{"yield_break", `class C { IEnumerable F() { yield break; } }`},
		{"anon_type", `class C { object F() { return new { Id = 1 }; } }`},
	} {
		t.Run("fail_"+tc.name, func(t *testing.T) {
			if err := checkDotNetConnectorSource(tc.name+".cs", tc.src); err == nil {
				t.Fatalf("expected violation for %s, got nil", tc.src)
			}
		})
	}
}
