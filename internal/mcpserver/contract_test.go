package mcpserver_test

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"noone/internal/app"
	"noone/internal/mcpserver"
	"noone/internal/store"
)

func TestToolRegistryIntegrity(t *testing.T) {
	svc := openTestApp(t)
	mcpSrv := mcpserver.New(svc)
	specs := mcpSrv.Tools()
	if len(specs) < 18 {
		t.Fatalf("expected >= 18 registered MCP tools, got %d", len(specs))
	}

	reSnake := regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	validCategories := map[string]bool{
		"site_onboarding":     true,
		"traffic_profile":     true,
		"diagnostics":         true,
		"diag_sys_info":       true,
		"port_scan":           true,
		"recon":               true,
		"proc_net":            true,
		"http_repeater":       true,
		"http_download":       true,
		"java_container":      true,
		"dotnet_container":    true,
		"dotnet_config_audit": true,
		"dotnet_native":       true,
		"dotnet_code_exec":    true,
		"java_inspector":      true,
		"target_toolkit":      true,
		"file_read":           true,
		"file_write":          true,
		"cmd_exec":            true,
		"privilege":           true,
		"plugin_manage":       true,
		"database":            true,
		"java_code_exec":      true,
		"tunnel":              true,
		"mcp_admin":           true,
	}
	validScopes := map[string]bool{
		app.ScopeSiteRead:            true,
		app.ScopeSiteConnect:         true,
		app.ScopeSiteManage:          true,
		app.ScopeSiteShare:           true,
		app.ScopeTrafficRead:         true,
		app.ScopeTunnelManage:        true,
		app.ScopeMCPTokenIssue:       true,
		app.ScopeDiagRead:            true,
		app.ScopePortScan:            true,
		app.ScopeProcNet:             true,
		app.ScopeHTTPRepeater:        true,
		app.ScopeContainerRead:       true,
		app.ScopeContainerManage:     true,
		app.ScopeCodeExecRead:        true,
		app.ScopeCodeExecManage:      true,
		app.ScopeNativeExecute:       true,
		app.ScopeJavaInspectorRead:   true,
		app.ScopeJavaInspectorManage: true,
		app.ScopeFileRead:            true,
		app.ScopeFileWrite:           true,
		app.ScopeCmdExec:             true,
		app.ScopePrivRead:            true,
		app.ScopePrivManage:          true,
		app.ScopePluginManage:        true,
		app.ScopeDBRead:              true,
		app.ScopeDBWrite:             true,
	}

	seen := make(map[string]bool, len(specs))
	for _, spec := range specs {
		if !reSnake.MatchString(spec.Name) {
			t.Errorf("tool %q must be snake_case", spec.Name)
		}
		if seen[spec.Name] {
			t.Errorf("duplicate MCP tool registration %q", spec.Name)
		}
		seen[spec.Name] = true
		if strings.TrimSpace(spec.Description) == "" {
			t.Errorf("tool %q missing description", spec.Name)
		}
		if !validCategories[spec.Category] {
			t.Errorf("tool %q has invalid category %q", spec.Name, spec.Category)
		}
		if !validScopes[spec.RequiredScope] {
			t.Errorf("tool %q has invalid required scope %q", spec.Name, spec.RequiredScope)
		}
		if spec.Register == nil {
			t.Errorf("tool %q missing Register implementation", spec.Name)
		}
		if spec.InputType == nil || spec.InputType.Kind() != reflect.Struct {
			t.Errorf("tool %q InputType must be a struct, got %v", spec.Name, spec.InputType)
		} else {
			for field := range spec.InputType.Fields() {
				if !field.IsExported() {
					continue
				}
				jsonTag, _, _ := strings.Cut(field.Tag.Get("json"), ",")
				if jsonTag == "" || jsonTag == "-" {
					t.Errorf("tool %q arg field %s missing json tag", spec.Name, field.Name)
				}
				if strings.TrimSpace(field.Tag.Get("jsonschema")) == "" {
					t.Errorf("tool %q arg field %s missing jsonschema description tag", spec.Name, field.Name)
				}
			}
		}
		if app.IsMCPPluginScope(spec.RequiredScope) || len(spec.AuditActions) > 0 {
			denyAction := "mcp." + spec.Name
			if !slices.Contains(spec.AuditActions, denyAction) {
				t.Errorf("tool %q must declare deny audit action %q in AuditActions=%v", spec.Name, denyAction, spec.AuditActions)
			}
		}
	}

	meta := mcpSrv.ToolMetadata()
	if len(meta) != len(specs) {
		t.Fatalf("ToolMetadata len = %d, Tools len = %d", len(meta), len(specs))
	}
	for i, m := range meta {
		if m.Name != specs[i].Name || m.Description != specs[i].Description || m.Category != specs[i].Category || m.RequiredScope != specs[i].RequiredScope {
			t.Errorf("ToolMetadata[%d] = %+v, want {%s %s %s %s}", i, m, specs[i].Name, specs[i].Description, specs[i].Category, specs[i].RequiredScope)
		}
	}

	// Enforce statically that mcp.AddTool is only called inside newToolSpec so no tool bypasses ToolSpec.
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("readdir internal/mcpserver: %v", err)
	}
	fset := token.NewFileSet()
	addToolCallCount := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(".", name), nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "AddTool" {
					return true
				}
				ident, ok := sel.X.(*ast.Ident)
				if !ok || ident.Name != "mcp" {
					return true
				}
				addToolCallCount++
				if fn.Name.Name != "newToolSpec" {
					pos := fset.Position(call.Pos())
					t.Errorf("%s:%d calls mcp.AddTool in %s outside newToolSpec registry factory", name, pos.Line, fn.Name.Name)
				}
				return true
			})
		}
	}
	if addToolCallCount != 1 {
		t.Fatalf("expected exactly 1 mcp.AddTool call inside newToolSpec, found %d", addToolCallCount)
	}
}

func TestMCPToolsContractListSchemaAndExecution(t *testing.T) {
	ctx := context.Background()
	svc := openTestApp(t)
	issued, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}

	mcpSrv := mcpserver.New(svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("start mcp server: %v", err)
	}
	defer func() { _ = mcpSrv.Stop(ctx) }()

	sess := connectMCP(t, st.URL, issued.Token)
	listRes, err := sess.ListTools(ctx, &mcp.ListToolsParams{})
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}

	specs := mcpSrv.Tools()
	specByName := make(map[string]mcpserver.ToolSpec, len(specs))
	for _, spec := range specs {
		specByName[spec.Name] = spec
	}

	listedByName := make(map[string]*mcp.Tool, len(listRes.Tools))
	for _, tool := range listRes.Tools {
		listedByName[tool.Name] = tool
	}

	if len(listedByName) != len(specs) {
		t.Fatalf("ListTools returned %d tools, ToolSpec registry has %d", len(listedByName), len(specs))
	}

	for _, spec := range specs {
		tool, ok := listedByName[spec.Name]
		if !ok {
			t.Errorf("ToolSpec %q missing from ListTools", spec.Name)
			continue
		}
		if tool.Description != spec.Description {
			t.Errorf("tool %q description drift: ListTools=%q ToolSpec=%q", spec.Name, tool.Description, spec.Description)
		}
		if tool.InputSchema == nil {
			t.Errorf("tool %q missing InputSchema", spec.Name)
			continue
		}
		rawSchema, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Errorf("tool %q marshal InputSchema: %v", spec.Name, err)
			continue
		}
		var schemaDoc struct {
			Type       string                    `json:"type"`
			Properties map[string]map[string]any `json:"properties"`
		}
		if err := json.Unmarshal(rawSchema, &schemaDoc); err != nil {
			t.Errorf("tool %q decode InputSchema: %v", spec.Name, err)
			continue
		}
		if schemaDoc.Type != "object" {
			t.Errorf("tool %q InputSchema.type = %q, want object", spec.Name, schemaDoc.Type)
		}
		for field := range spec.InputType.Fields() {
			if !field.IsExported() {
				continue
			}
			jsonName, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			prop, ok := schemaDoc.Properties[jsonName]
			if !ok {
				t.Errorf("tool %q InputSchema missing property %q", spec.Name, jsonName)
				continue
			}
			desc, _ := prop["description"].(string)
			if strings.TrimSpace(desc) == "" {
				t.Errorf("tool %q InputSchema property %q missing description", spec.Name, jsonName)
			}
		}
	}

	countActivity := func() int {
		n, err := svc.CountActivityFiltered(ctx, store.ActivityFilter{})
		if err != nil {
			t.Fatalf("CountActivityFiltered: %v", err)
		}
		return n
	}

	latestActivityActions := func(limit int) []string {
		items, err := svc.ListActivityFiltered(ctx, store.ActivityFilter{Limit: limit})
		if err != nil {
			t.Fatalf("ListActivityFiltered: %v", err)
		}
		out := make([]string, 0, len(items))
		for _, item := range items {
			out = append(out, item.Action)
		}
		return out
	}

	callTool := func(name string, args map[string]any) *mcp.CallToolResult {
		res, err := sess.CallTool(ctx, &mcp.CallToolParams{
			Name:      name,
			Arguments: args,
		})
		if err != nil {
			t.Fatalf("CallTool(%s) protocol error: %v", name, err)
		}
		return res
	}

	assertAudited := func(toolName string, before int) {
		spec := specByName[toolName]
		if len(spec.AuditActions) == 0 {
			return
		}
		delta := countActivity() - before
		if delta <= 0 {
			t.Errorf("tool %q recorded no activity log entry (expected one of %v)", toolName, spec.AuditActions)
			return
		}
		recent := latestActivityActions(delta)
		for _, act := range recent {
			if slices.Contains(spec.AuditActions, act) {
				return
			}
		}
		t.Errorf("tool %q logged actions %v, want at least one of %v", toolName, recent, spec.AuditActions)
	}

	executed := make(map[string]bool, len(specs))

	// 1. Create a site first so all subsequent site-scoped tools have a real fixture.
	before := countActivity()
	createRes := callTool("create_site", map[string]any{
		"name":    "MCP-Contract-Site",
		"runtime": "php",
	})
	if createRes.IsError {
		t.Fatalf("create_site returned error: %s", extractText(createRes))
	}
	assertAudited("create_site", before)
	executed["create_site"] = true

	var created struct {
		Site struct {
			ID string `json:"id"`
		} `json:"site"`
	}
	if err := json.Unmarshal([]byte(extractText(createRes)), &created); err != nil || created.Site.ID == "" {
		t.Fatalf("decode create_site payload: %v (%s)", err, extractText(createRes))
	}
	siteID := created.Site.ID

	baseProbes := map[string]struct {
		args      map[string]any
		wantError bool
	}{
		"list_sites":               {args: map[string]any{}},
		"get_site":                 {args: map[string]any{"site_id": siteID}},
		"update_site":              {args: map[string]any{"site_id": siteID, "name": "MCP-Contract-Site-Updated"}},
		"export_site_share_links":  {args: map[string]any{"site_ids": []string{siteID}}, wantError: true},
		"import_site_share_links":  {args: map[string]any{"raw_text": "noone://site/v1/invalid!"}, wantError: true},
		"download_script":          {args: map[string]any{"site_id": siteID}},
		"confirm_deployment":       {args: map[string]any{"site_id": siteID, "traffic_profile_hash": "invalid"}, wantError: true},
		"list_traffic_profiles":    {args: map[string]any{}},
		"preview_traffic_profile":  {args: map[string]any{"traffic_profile_id": "nnep-json-api-v1"}},
		"connect_site":             {args: map[string]any{"site_id": siteID}, wantError: true},
		"check_connection":         {args: map[string]any{"site_id": siteID}, wantError: true},
		"upgrade_site_transport":   {args: map[string]any{"site_id": siteID}, wantError: true},
		"downgrade_site_transport": {args: map[string]any{"site_id": siteID}, wantError: true},
		"list_snapshots":           {args: map[string]any{"site_id": siteID}},
		"get_snapshot":             {args: map[string]any{"site_id": siteID}, wantError: true},
		"tunnel_proxy_manage":      {args: map[string]any{"action": "create", "name": "probe", "outlet_site_id": siteID}, wantError: true},
		"reverse_tunnel_manage":    {args: map[string]any{"action": "create", "name": "probe", "site_id": siteID, "remote_bind_port": 0, "local_target_host": "127.0.0.1", "local_target_port": 8080}, wantError: true},
		"mcp_subtoken_manage":      {args: map[string]any{"action": "create", "name": "contract-sub", "allowed_site_ids": []string{siteID}, "ttl_seconds": 60}},
	}

	for name, probe := range baseProbes {
		before = countActivity()
		res := callTool(name, probe.args)
		if res.IsError != probe.wantError {
			t.Errorf("tool %q IsError = %v, want %v (text=%s)", name, res.IsError, probe.wantError, extractText(res))
		}
		assertAudited(name, before)
		executed[name] = true
	}

	// 2. Every plugin tool (RequiredScope != "") must deny by default and emit mcp.<tool> audit log.
	pluginArgs := map[string]map[string]any{
		"collect_snapshot":                {"site_id": siteID},
		"scan_risk_ports":                 {"site_id": siteID, "ip": "127.0.0.1", "ports": []int{22, 80}},
		"inspect_process_ports":           {"site_id": siteID, "mode": "all"},
		"send_http_request":               {"site_id": siteID, "url": "http://127.0.0.1:8080/health"},
		"start_http_download":             {"site_id": siteID, "url": "http://127.0.0.1:8080/a.txt", "dest_path": "/tmp/a.txt"},
		"probe_http_download":             {"site_id": siteID, "url": "http://127.0.0.1:8080/a.txt"},
		"manage_http_download":            {"site_id": siteID, "action": "list"},
		"capture_desktop":                 {"site_id": siteID},
		"list_java_components":            {"site_id": siteID},
		"remove_java_component":           {"site_id": siteID, "type": "filter", "context_path": "/", "name": "TestFilter"},
		"list_dotnet_components":          {"site_id": siteID},
		"remove_dotnet_component":         {"site_id": siteID, "type": "mvc_route", "application_path": "/", "route_pattern": "/api/test"},
		"audit_dotnet_config":             {"site_id": siteID},
		"inspect_dotnet_native":           {"site_id": siteID},
		"execute_dotnet_native_shellcode": {"site_id": siteID, "payload_hex": "90", "declared_os": "linux", "declared_arch": "x86_64", "declared_bits": "64"},
		"execute_dotnet_native_pe":        {"site_id": siteID, "payload_hex": "4d5a"},
		"inspect_dotnet_code_exec":        {"site_id": siteID},
		"inspect_dotnet_assembly":         {"site_id": siteID, "action": "list_handles"},
		"run_dotnet_assembly":             {"site_id": siteID, "asm_id": "asm_1", "type_name": "A", "method": "Run"},
		"run_dotnet_snippet":              {"site_id": siteID, "mode": "body", "body": "return 1;"},
		"manage_dotnet_compiler":          {"site_id": siteID, "action": "status"},
		"manage_dotnet_interop_tool":      {"site_id": siteID, "action": "status"},
		"invoke_dotnet_native":            {"site_id": siteID, "action": "list_handles"},
		"load_dotnet_bundle":              {"site_id": siteID, "mode": "disk", "path": "/tmp/a.dll"},
		"inspect_dotnet_bundle":           {"site_id": siteID, "action": "list_bundles"},
		"invoke_dotnet_bundle":            {"site_id": siteID, "bundle_id": "bnd_1", "type_name": "A", "method": "Run"},
		"unload_dotnet_bundle":            {"site_id": siteID, "bundle_id": "bnd_1"},
		"inspect_java_code_exec":          {"site_id": siteID},
		"run_java_bytecode":               {"site_id": siteID, "class_bytes_b64": "yv66vg==", "method": "run"},
		"run_java_snippet":                {"site_id": siteID, "template": "body", "body": "return \"ok\";"},
		"list_java_script_plugins":        {"site_id": siteID},
		"run_java_script_plugin":          {"site_id": siteID, "plugin_id": "sp_demo"},
		"manage_java_jna_tool":            {"site_id": siteID, "action": "status"},
		"invoke_java_native":              {"site_id": siteID, "action": "list_handles"},
		"load_java_jar":                   {"site_id": siteID, "action": "load_disk", "path": "/tmp/a.jar"},
		"invoke_java_jar":                 {"site_id": siteID, "jar_id": "jar_1", "class_name": "A", "method": "run"},
		"unload_java_jar":                 {"site_id": siteID, "jar_id": "jar_1"},
		"execute_native_shellcode":        {"site_id": siteID, "payload_hex": "90", "declared_os": "linux", "declared_arch": "x86_64", "declared_bits": "64"},
		"execute_native_pe":               {"site_id": siteID, "payload_hex": "4d5a"},
		"java_exec_native_bof":            {"site_id": siteID, "bof_bytes_hex": "90"},
		"inspect_java_instrumentation":    {"site_id": siteID},
		"manage_java_instrumentation":     {"site_id": siteID, "action": "jpms_open"},
		"harvest_java_secrets":            {"site_id": siteID},
		"inspect_java_redis":              {"site_id": siteID, "command": "PING"},
		"exec_java_redis":                 {"site_id": siteID, "command": "SET", "args": []string{"k", "v"}},
		"inspect_java_runtime":            {"site_id": siteID},
		"inspect_java_threads":            {"site_id": siteID, "action": "list"},
		"interrupt_java_thread":           {"site_id": siteID, "thread_id": 123},
		"search_java_objects":             {"site_id": siteID, "action": "roots"},
		"search_java_classes":             {"site_id": siteID, "action": "search", "pattern": "java.lang.String"},
		"inspect_java_classloaders":       {"site_id": siteID},
		"inspect_java_heap":               {"site_id": siteID},
		"histogram_java_heap":             {"site_id": siteID, "top": 20},
		"dump_java_heap":                  {"site_id": siteID, "path": "/tmp/dump.hprof"},
		"run_target_toolkit":              {"site_id": siteID, "plugin_id": "archive.pack"},
		"file_list":                       {"site_id": siteID, "path": "/tmp"},
		"file_read":                       {"site_id": siteID, "path": "/tmp/a.txt"},
		"file_download":                   {"site_id": siteID, "path": "/tmp/a.txt"},
		"file_archive_list":               {"site_id": siteID, "archive": "/tmp/out.zip"},
		"file_write":                      {"site_id": siteID, "path": "/tmp/a.txt", "content": "x"},
		"file_upload":                     {"site_id": siteID, "path": "/tmp/a.txt", "content_base64": "aGk="},
		"file_delete":                     {"site_id": siteID, "path": "/tmp/a.txt"},
		"file_copy":                       {"site_id": siteID, "path": "/tmp/a.txt", "new_path": "/tmp/b.txt"},
		"file_archive":                    {"site_id": siteID, "paths": []any{"/tmp/a.txt"}, "output": "/tmp/out.zip"},
		"file_archive_extract":            {"site_id": siteID, "archive": "/tmp/out.zip", "output": "/tmp/extracted"},
		"exec_command":                    {"site_id": siteID, "cmd": "id"},
		"get_site_privilege_status":       {"site_id": siteID},
		"elevate_site":                    {"site_id": siteID},
		"unelevate_site":                  {"site_id": siteID},
		"linux_priv_audit":                {"site_id": siteID},
		"list_plugins":                    {"site_id": siteID},
		"load_plugin":                     {"site_id": siteID, "builtin_id": "diag.sys_info"},
		"exec_plugin":                     {"site_id": siteID, "plugin_id": "custom.probe"},
		"unload_plugin":                   {"site_id": siteID, "plugin_id": "custom.probe"},
		"db_list_connections":             {"site_id": siteID},
		"db_inspect":                      {"site_id": siteID, "connection_id": "conn-1", "action": "objects"},
		"db_query":                        {"site_id": siteID, "connection_id": "conn-1", "sql": "SELECT 1"},
		"db_execute":                      {"site_id": siteID, "connection_id": "conn-1", "sql": "DELETE FROM t WHERE id = 1"},
		"dns_bulk":                        {"site_id": siteID, "names": []string{"example.com"}},
		"dns_query":                       {"site_id": siteID, "name": "example.com"},
		"tcp_probe":                       {"site_id": siteID, "host": "127.0.0.1", "port": 443},
		"icmp_probe":                      {"site_id": siteID, "host": "127.0.0.1"},
		"udp_probe":                       {"site_id": siteID, "host": "127.0.0.1", "port": 53},
		"smb_probe":                       {"site_id": siteID, "host": "127.0.0.1", "port": 445},
		"netbios_probe":                   {"site_id": siteID, "host": "127.0.0.1", "port": 137},
		"oxid_probe":                      {"site_id": siteID, "host": "127.0.0.1", "port": 135},
		"ms17_probe":                      {"site_id": siteID, "host": "127.0.0.1", "port": 445},
	}

	for _, spec := range specs {
		if !app.IsMCPPluginScope(spec.RequiredScope) {
			continue
		}
		args, ok := pluginArgs[spec.Name]
		if !ok {
			t.Fatalf("plugin tool %q is missing a contract probe", spec.Name)
		}
		before = countActivity()
		res := callTool(spec.Name, args)
		if !res.IsError || !strings.Contains(extractText(res), "authorization_required") {
			t.Errorf("plugin tool %q without site authorization: IsError=%v text=%q, want authorization_required", spec.Name, res.IsError, extractText(res))
		}
		assertAudited(spec.Name, before)
		executed[spec.Name] = true
	}

	for _, spec := range specs {
		if !executed[spec.Name] {
			t.Errorf("ToolSpec %q was not covered by live execution contract test", spec.Name)
		}
	}
}

func TestMCPTransportAuthAndAuditContract(t *testing.T) {
	ctx := context.Background()
	svc := openTestApp(t)
	issued, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}

	mcpSrv := mcpserver.New(svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("start mcp server: %v", err)
	}
	defer func() { _ = mcpSrv.Stop(ctx) }()

	httpCli := &http.Client{Timeout: 5 * time.Second}
	listReq := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`

	cases := []struct {
		name       string
		token      string
		origin     string
		mcpMethod  string
		mcpName    string
		wantStatus int
		wantAction string
	}{
		{
			name:       "missing bearer token",
			wantStatus: http.StatusUnauthorized,
			wantAction: "mcp.auth",
		},
		{
			name:       "invalid bearer token",
			token:      "noone_invalid_token",
			wantStatus: http.StatusUnauthorized,
			wantAction: "mcp.auth",
		},
		{
			name:       "non-loopback origin",
			token:      issued.Token,
			origin:     "https://evil.example",
			wantStatus: http.StatusForbidden,
			wantAction: "mcp.origin",
		},
		{
			name:       "header method mismatch",
			token:      issued.Token,
			origin:     "http://127.0.0.1:18760",
			mcpMethod:  "tools/call",
			wantStatus: http.StatusBadRequest,
			wantAction: "mcp.header_check",
		},
		{
			name:       "header name invalid for method",
			token:      issued.Token,
			origin:     "http://127.0.0.1:18760",
			mcpMethod:  "tools/list",
			mcpName:    "list_sites",
			wantStatus: http.StatusBadRequest,
			wantAction: "mcp.header_check",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before, err := svc.CountActivityFiltered(ctx, store.ActivityFilter{Action: tc.wantAction, Decision: "deny"})
			if err != nil {
				t.Fatalf("CountActivityFiltered before: %v", err)
			}

			req, _ := http.NewRequest(http.MethodPost, st.URL, strings.NewReader(listReq))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if tc.mcpMethod != "" {
				req.Header.Set("Mcp-Method", tc.mcpMethod)
			}
			if tc.mcpName != "" {
				req.Header.Set("Mcp-Name", tc.mcpName)
			}

			resp, err := httpCli.Do(req)
			if err != nil {
				t.Fatalf("HTTP request: %v", err)
			}
			_ = resp.Body.Close()

			if resp.StatusCode != tc.wantStatus {
				t.Fatalf("status = %d, want %d", resp.StatusCode, tc.wantStatus)
			}

			after, err := svc.CountActivityFiltered(ctx, store.ActivityFilter{Action: tc.wantAction, Decision: "deny"})
			if err != nil {
				t.Fatalf("CountActivityFiltered after: %v", err)
			}
			if after != before+1 {
				t.Fatalf("deny audit count for %q = %d, want %d", tc.wantAction, after, before+1)
			}
		})
	}
}
