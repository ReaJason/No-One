package mcpserver_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"noone/internal/app"
	"noone/internal/javaexec"
	"noone/internal/mcpserver"
	"noone/internal/store"
)

func assertJavaMCPErrorContains(t *testing.T, ctx context.Context, sess *mcp.ClientSession, name string, args map[string]any, want string) {
	t.Helper()
	res, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("CallTool(%s) protocol error: %v", name, err)
	}
	text := extractText(res)
	if !res.IsError || !strings.Contains(strings.ToLower(text), strings.ToLower(want)) {
		t.Fatalf("tool %q: IsError=%v text=%q, want error containing %q", name, res.IsError, text, want)
	}
}

func assertJavaMCPPathNotAllowed(t *testing.T, ctx context.Context, svc *app.Service, sess *mcp.ClientSession, siteID, toolName string, args map[string]any, wantTarget string) {
	t.Helper()
	action := "mcp." + toolName
	before, err := svc.CountActivityFiltered(ctx, store.ActivityFilter{Action: action, SiteID: siteID, Decision: "deny"})
	if err != nil {
		t.Fatalf("CountActivityFiltered before %s: %v", action, err)
	}
	res, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: toolName, Arguments: args})
	if err != nil {
		t.Fatalf("CallTool(%s) protocol error: %v", toolName, err)
	}
	text := extractText(res)
	lower := strings.ToLower(text)
	if !res.IsError || !strings.Contains(lower, "path outside allowed_roots") {
		t.Fatalf("tool %q: IsError=%v text=%q, want path outside allowed_roots denial", toolName, res.IsError, text)
	}
	after, err := svc.CountActivityFiltered(ctx, store.ActivityFilter{Action: action, SiteID: siteID, Decision: "deny"})
	if err != nil {
		t.Fatalf("CountActivityFiltered after %s: %v", action, err)
	}
	if after != before+1 {
		t.Fatalf("tool %q deny audit count = %d, want %d", toolName, after, before+1)
	}
	items, err := svc.ListActivityFiltered(ctx, store.ActivityFilter{Action: action, SiteID: siteID, Decision: "deny", Limit: 200})
	if err != nil {
		t.Fatalf("ListActivityFiltered %s: %v", action, err)
	}
	foundAudit := false
	for _, item := range items {
		if item.ResultCode == "path_not_allowed" && item.TargetPath == wantTarget {
			foundAudit = true
			break
		}
	}
	if !foundAudit {
		t.Fatalf("tool %q path_not_allowed denial for %q not recorded in activity audit log", toolName, wantTarget)
	}
}

func TestJavaCodeExecMCP(t *testing.T) {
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
	t.Cleanup(func() { _ = mcpSrv.Stop(ctx) })

	// Site is intentionally unconnected (no endpoint deployed) so scoped calls that
	// pass authorization reach the target connection error instead of access denial.
	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:    "MCP-Java-CodeExec-Auth",
		Runtime: "java",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	sess := connectMCP(t, st.URL, issued.Token)

	allowedRoot := filepath.Join(t.TempDir(), "allowed-root")
	outsideRoot := filepath.Join(t.TempDir(), "outside-root")
	if err := os.MkdirAll(allowedRoot, 0o700); err != nil {
		t.Fatalf("mkdir allowed root: %v", err)
	}
	if err := os.MkdirAll(outsideRoot, 0o700); err != nil {
		t.Fatalf("mkdir outside root: %v", err)
	}
	outsideJar := filepath.Join(outsideRoot, "evil.jar")
	outsidePayload := filepath.Join(outsideRoot, "evil.bin")
	outsideLibrary := filepath.Join(outsideRoot, "evil.so")

	// 1. codeexec:read only
	if _, err := svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopeCodeExecRead},
		AllowedRoots: []string{allowedRoot},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission(codeexec:read): %v", err)
	}

	// inspect_java_code_exec within allowed_roots passes authorization and reaches
	// the unconnected target error (not access denied / path denied).
	inspectRes, inspectErr := sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "inspect_java_code_exec",
		Arguments: map[string]any{
			"site_id":      site.ID,
			"staging_path": allowedRoot,
		},
	})
	if inspectErr != nil {
		t.Fatalf("CallTool(inspect_java_code_exec) protocol error: %v", inspectErr)
	}
	inspectText := extractText(inspectRes)
	inspectLower := strings.ToLower(inspectText)
	if strings.Contains(inspectLower, "authorization_required") || strings.Contains(inspectLower, "access_denied") ||
		strings.Contains(inspectLower, "path_not_allowed") || strings.Contains(inspectLower, "permission_denied") {
		t.Fatalf("inspect_java_code_exec with codeexec:read should pass scope/root check, got: %s", inspectText)
	}
	if !inspectRes.IsError {
		t.Fatalf("inspect_java_code_exec on unconnected site expected target error, got success: %s", inspectText)
	}

	shellcodeArgs := map[string]any{
		"site_id":       site.ID,
		"payload_hex":   "90",
		"declared_os":   "linux",
		"declared_arch": "x86_64",
		"declared_bits": "64",
	}
	assertJavaMCPErrorContains(t, ctx, sess, "load_java_jar", map[string]any{
		"site_id": site.ID,
		"action":  "load_disk",
		"path":    outsideJar,
	}, "authorization_required")
	assertJavaMCPErrorContains(t, ctx, sess, "manage_java_jna_tool", map[string]any{
		"site_id": site.ID,
		"action":  "status",
	}, "authorization_required")
	assertJavaMCPErrorContains(t, ctx, sess, "invoke_java_native", map[string]any{
		"site_id": site.ID,
		"action":  "list_handles",
	}, "authorization_required")
	assertJavaMCPErrorContains(t, ctx, sess, "execute_native_shellcode", shellcodeArgs, "authorization_required")

	// 2. codeexec:manage without native:execute
	if _, err := svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopeCodeExecManage},
		AllowedRoots: []string{allowedRoot},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission(codeexec:manage): %v", err)
	}
	assertJavaMCPErrorContains(t, ctx, sess, "invoke_java_native", map[string]any{
		"site_id": site.ID,
		"action":  "list_handles",
	}, "authorization_required")
	assertJavaMCPErrorContains(t, ctx, sess, "execute_native_shellcode", shellcodeArgs, "authorization_required")
	assertJavaMCPErrorContains(t, ctx, sess, "execute_native_pe", map[string]any{
		"site_id":     site.ID,
		"payload_hex": "4d5a",
	}, "authorization_required")
	assertJavaMCPErrorContains(t, ctx, sess, "manage_java_jna_tool", map[string]any{
		"site_id":     site.ID,
		"action":      "bridge_invoke",
		"tool_id":     "jna",
		"tool_action": "load_library",
		"call_args":   map[string]any{"library": "c"},
	}, "authorization_required")
	// N4 regression: non-jna/spoofed tool_id + lease_id must NOT bypass ScopeNativeExecute!
	assertJavaMCPErrorContains(t, ctx, sess, "manage_java_jna_tool", map[string]any{
		"site_id":     site.ID,
		"action":      "bridge_invoke",
		"tool_id":     "custom_alias",
		"lease_id":    "lease_spoofed",
		"tool_action": "load_library",
		"call_args":   map[string]any{"library": "c"},
	}, "authorization_required")
	assertJavaMCPErrorContains(t, ctx, sess, "manage_java_jna_tool", map[string]any{
		"site_id":     site.ID,
		"action":      "bridge_invoke",
		"tool_id":     "other",
		"lease_id":    "lease_spoofed",
		"tool_action": "invoke",
	}, "authorization_required")
	// Read-only bridge_invoke status / list_handles remain accessible with codeexec:manage.
	for _, roAct := range []string{"status", "list_handles"} {
		roRes, roErr := sess.CallTool(ctx, &mcp.CallToolParams{
			Name: "manage_java_jna_tool",
			Arguments: map[string]any{
				"site_id":     site.ID,
				"action":      "bridge_invoke",
				"tool_id":     "jna",
				"tool_action": roAct,
			},
		})
		if roErr != nil {
			t.Fatalf("CallTool(manage_java_jna_tool %s) protocol error: %v", roAct, roErr)
		}
		roLower := strings.ToLower(extractText(roRes))
		if strings.Contains(roLower, "authorization_required") || strings.Contains(roLower, "invalid_input") {
			t.Fatalf("read-only bridge_invoke %q should pass scope & allowlist check, got: %s", roAct, roLower)
		}
	}

	// 3. codeexec:manage + native:execute with allowed_roots enforcement + audit trail
	if _, err := svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopeCodeExecManage, app.ScopeNativeExecute},
		AllowedRoots: []string{allowedRoot},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission(codeexec:manage+native:execute): %v", err)
	}

	// N5 regression: bridge_invoke strict tool_action allowlist blocks install, uninstall, exec_in_process_shellcode, and unknown actions.
	for _, forbiddenAct := range []string{"install", "uninstall", "exec_in_process_shellcode", "", "arbitrary_internal"} {
		assertJavaMCPErrorContains(t, ctx, sess, "manage_java_jna_tool", map[string]any{
			"site_id":     site.ID,
			"action":      "bridge_invoke",
			"tool_id":     "jna",
			"tool_action": forbiddenAct,
			"call_args":   map[string]any{"staging_dir": allowedRoot},
		}, "invalid_input")
	}

	// N5 regression: non-string call_args path fields must be rejected immediately with invalid_input.
	for _, badField := range []struct {
		key string
		val any
	}{
		{"library", 12345},
		{"name", []any{"evil.dll"}},
		{"staging_dir", true},
		{"path", map[string]any{"p": outsideRoot}},
	} {
		assertJavaMCPErrorContains(t, ctx, sess, "manage_java_jna_tool", map[string]any{
			"site_id":     site.ID,
			"action":      "bridge_invoke",
			"tool_id":     "jna",
			"tool_action": "load_library",
			"call_args":   map[string]any{badField.key: badField.val},
		}, "invalid_input")
	}

	assertJavaMCPPathNotAllowed(t, ctx, svc, sess, site.ID, "load_java_jar", map[string]any{
		"site_id": site.ID,
		"action":  "load_disk",
		"path":    outsideJar,
	}, outsideJar)

	assertJavaMCPPathNotAllowed(t, ctx, svc, sess, site.ID, "manage_java_jna_tool", map[string]any{
		"site_id":      site.ID,
		"action":       "status",
		"staging_path": outsideRoot,
	}, outsideRoot)

	assertJavaMCPPathNotAllowed(t, ctx, svc, sess, site.ID, "manage_java_jna_tool", map[string]any{
		"site_id":     site.ID,
		"action":      "bridge_invoke",
		"tool_id":     "jna",
		"tool_action": "load_library",
		"call_args":   map[string]any{"library": outsideLibrary},
	}, outsideLibrary)

	assertJavaMCPPathNotAllowed(t, ctx, svc, sess, site.ID, "manage_java_jna_tool", map[string]any{
		"site_id":     site.ID,
		"action":      "bridge_invoke",
		"tool_id":     "other_tool",
		"lease_id":    "lease_1",
		"tool_action": "load_library",
		"call_args":   map[string]any{"staging_dir": outsideRoot},
	}, outsideRoot)

	assertJavaMCPPathNotAllowed(t, ctx, svc, sess, site.ID, "manage_java_jna_tool", map[string]any{
		"site_id":     site.ID,
		"action":      "bridge_invoke",
		"tool_id":     "jna",
		"tool_action": "load_library",
		"call_args":   map[string]any{"path": outsidePayload},
	}, outsidePayload)

	// N6 regression: bare shared-library filenames (.dll/.so/.dylib, case-insensitive) require allowed_roots containment!
	for _, bareLib := range []string{"evil.dll", "EVIL.DLL", "evil.so", "Evil.DYLIB"} {
		assertJavaMCPPathNotAllowed(t, ctx, svc, sess, site.ID, "manage_java_jna_tool", map[string]any{
			"site_id":     site.ID,
			"action":      "bridge_invoke",
			"tool_id":     "jna",
			"tool_action": "load_library",
			"call_args":   map[string]any{"library": bareLib},
		}, bareLib)
		assertJavaMCPPathNotAllowed(t, ctx, svc, sess, site.ID, "invoke_java_native", map[string]any{
			"site_id": site.ID,
			"action":  "load_library",
			"library": bareLib,
		}, bareLib)
	}
	assertJavaMCPPathNotAllowed(t, ctx, svc, sess, site.ID, "manage_java_jna_tool", map[string]any{
		"site_id":     site.ID,
		"action":      "bridge_invoke",
		"tool_id":     "jna",
		"tool_action": "load_library",
		"call_args":   map[string]any{"name": "hook.dll"},
	}, "hook.dll")

	assertJavaMCPPathNotAllowed(t, ctx, svc, sess, site.ID, "invoke_java_native", map[string]any{
		"site_id": site.ID,
		"action":  "load_library",
		"library": "/etc/evil.so",
	}, "/etc/evil.so")

	assertJavaMCPPathNotAllowed(t, ctx, svc, sess, site.ID, "execute_native_shellcode", map[string]any{
		"site_id":       site.ID,
		"payload_path":  outsidePayload,
		"declared_os":   "linux",
		"declared_arch": "x86_64",
		"declared_bits": "64",
	}, outsidePayload)

	assertJavaMCPPathNotAllowed(t, ctx, svc, sess, site.ID, "execute_native_shellcode", map[string]any{
		"site_id":       site.ID,
		"payload_hex":   "90",
		"declared_os":   "linux",
		"declared_arch": "x86_64",
		"declared_bits": "64",
		"staging_path":  outsideRoot,
	}, outsideRoot)

	assertJavaMCPPathNotAllowed(t, ctx, svc, sess, site.ID, "execute_native_pe", map[string]any{
		"site_id":      site.ID,
		"payload_path": outsidePayload,
	}, outsidePayload)
}

func TestJavaExecMCPExtendedParentMethodAndScriptedPluginTools(t *testing.T) {
	ctx := context.Background()
	svc := openTestApp(t)
	issued, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}
	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:     "Java-MCP-Extended",
		Runtime:  "java",
		Endpoint: "http://127.0.0.1:18080/agent",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	if _, err := svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
		Scopes: []string{
			app.ScopeCodeExecRead,
			app.ScopeCodeExecManage,
			app.ScopeJavaContainerRead,
		},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission: %v", err)
	}

	created, err := svc.CreateJavaScriptedPlugin(ctx, app.AdminActor(), app.JavaScriptedPluginInput{
		Name:          "Inspect Loader Env",
		Description:   "Reads an env key using a bound loader",
		Source:        `return params.get("target_key");`,
		Method:        "execute",
		ParentSpec:    &javaexec.ParentSpec{Kind: "loader", LoaderID: "webapp@1:0"},
		TargetRelease: 11,
		ArgsSchema: []app.JavaScriptedPluginArg{
			{Key: "target_key", Label: "Target Key", Type: "string", Required: true},
		},
	})
	if err != nil {
		t.Fatalf("CreateJavaScriptedPlugin: %v", err)
	}

	mcpSrv := mcpserver.New(svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("start mcp server: %v", err)
	}
	defer func() { _ = mcpSrv.Stop(ctx) }()

	sess := connectMCP(t, st.URL, issued.Token)

	// Verify tool schemas expose parent_loader_id, parent_jar_ids, method, object_handle, and container filters.
	toolsRes, err := sess.ListTools(ctx, &mcp.ListToolsParams{})
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	schemaProps := func(toolName string) map[string]any {
		for _, tool := range toolsRes.Tools {
			if tool.Name != toolName {
				continue
			}
			b, _ := json.Marshal(tool.InputSchema)
			var schema map[string]any
			_ = json.Unmarshal(b, &schema)
			props, _ := schema["properties"].(map[string]any)
			return props
		}
		t.Fatalf("tool %q not found in tools/list", toolName)
		return nil
	}
	for _, prop := range []string{"parent", "parent_loader_id", "parent_jar_ids", "method", "object_handle"} {
		if _, ok := schemaProps("run_java_snippet")[prop]; !ok {
			t.Errorf("run_java_snippet missing input property %q", prop)
		}
	}
	for _, prop := range []string{"parent", "parent_loader_id", "parent_jar_ids"} {
		if _, ok := schemaProps("run_java_bytecode")[prop]; !ok {
			t.Errorf("run_java_bytecode missing input property %q", prop)
		}
		if _, ok := schemaProps("load_java_jar")[prop]; !ok {
			t.Errorf("load_java_jar missing input property %q", prop)
		}
	}
	for _, prop := range []string{"suspicious_only", "types", "query"} {
		if _, ok := schemaProps("list_java_components")[prop]; !ok {
			t.Errorf("list_java_components missing input property %q", prop)
		}
	}

	// list_java_components rejects unknown component type cleanly before hitting endpoint.
	assertJavaMCPErrorContains(t, ctx, sess, "list_java_components", map[string]any{
		"site_id": site.ID,
		"types":   []string{"unknown_component_kind"},
	}, "invalid_type")

	// list_java_script_plugins returns the SQLite scripted plugin with persisted parent_spec and target_release.
	listRes, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "list_java_script_plugins",
		Arguments: map[string]any{"site_id": site.ID, "query": "Loader Env"},
	})
	if err != nil {
		t.Fatalf("CallTool(list_java_script_plugins): %v", err)
	}
	if listRes.IsError {
		t.Fatalf("list_java_script_plugins returned error: %s", extractText(listRes))
	}
	listText := extractText(listRes)
	if !strings.Contains(listText, created.ID) || !strings.Contains(listText, "webapp@1:0") {
		t.Fatalf("list_java_script_plugins missing expected plugin payload: %s", listText)
	}

	// run_java_script_plugin validates required args_schema parameters and missing plugin IDs.
	assertJavaMCPErrorContains(t, ctx, sess, "run_java_script_plugin", map[string]any{
		"site_id":   site.ID,
		"plugin_id": created.ID,
		"params":    map[string]string{},
	}, "invalid_input")
	assertJavaMCPErrorContains(t, ctx, sess, "run_java_script_plugin", map[string]any{
		"site_id":   site.ID,
		"plugin_id": "sp_nonexistent",
	}, "not_found")
}
