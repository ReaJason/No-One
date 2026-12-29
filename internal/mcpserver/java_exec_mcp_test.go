package mcpserver_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/sessiontest"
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
	ctx := t.Context()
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
	t.Cleanup(func() { _ = mcpSrv.Stop(context.Background()) }) //nolint:usetesting // t.Context() is already canceled during t.Cleanup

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
	ctx := t.Context()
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
			app.ScopeContainerRead,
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

func TestJavaExecMCPAllowedRootsBytecodeTransitiveJarsAndScriptedAudit(t *testing.T) {
	ctx := t.Context()
	svc := openTestApp(t)
	issued, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}

	allowedRoot := filepath.Join(t.TempDir(), "allowed-root")
	outsideRoot := filepath.Join(t.TempDir(), "outside-root")
	if err := os.MkdirAll(allowedRoot, 0o700); err != nil {
		t.Fatalf("mkdir allowedRoot: %v", err)
	}
	if err := os.MkdirAll(outsideRoot, 0o700); err != nil {
		t.Fatalf("mkdir outsideRoot: %v", err)
	}
	allowedJarPath := filepath.Join(allowedRoot, "ok.jar")
	outsideJarPath := filepath.Join(outsideRoot, "secret.jar")

	var (
		mu                    sync.Mutex
		lastBytecodeAllowedRt string
		failListJars          bool
		loadJarCalls          int
		unloadJarCalls        int
		invokeJarCalls        int
		bytecodeLayerCalls    int
	)

	psk := bytes.Repeat([]byte{0x7d}, 32)
	nnepSrv := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
		PSK:             psk,
		RuntimeLanguage: "java",
		RuntimeVersion:  "17.0.10",
		Handler: func(_ context.Context, req map[string]any) map[string]any {
			op, _ := ntlv.GetString(req, "op")
			switch op {
			case "plugin_list":
				return map[string]any{
					"status":          "ok",
					"runtime":         "java",
					"cache_mode":      "memory",
					"cache_count":     int64(1),
					"cache_cap":       int64(16),
					"cache_bytes":     int64(1024),
					"cache_max_bytes": int64(2097152),
					"plugins": []any{
						map[string]any{"plugin_id": assets.PluginIDJavaCodeExecHost, "plugin_ver": "1.0.0", "size_bytes": int64(1024), "hits": int64(1)},
					},
				}
			case "plugin_load":
				pid, _ := ntlv.GetString(req, "plugin_id")
				pver, _ := ntlv.GetString(req, "plugin_ver")
				return map[string]any{"status": "ok", "runtime": "java", "plugin_id": pid, "plugin_ver": pver}
			case "plugin_exec":
				pid, _ := ntlv.GetString(req, "plugin_id")
				args, _ := req["args"].(map[string]any)
				if pid == assets.PluginIDBytecodeLoader {
					mu.Lock()
					lastBytecodeAllowedRt = ntlv.ScalarString(args["allowed_roots"])
					bytecodeLayerCalls++
					mu.Unlock()
					return map[string]any{"status": "ok", "runtime": "java", "data": map[string]any{"ok": "1", "result": "ok"}}
				}
				if pid == assets.PluginIDJavaCodeExecHost {
					act := ntlv.ScalarString(args["action"])
					if act == "probe" {
						return map[string]any{
							"status":  "ok",
							"runtime": "java",
							"data": map[string]any{
								"ok":              "1",
								"host_id":         "host_mcp_sec",
								"java_version":    "17.0.10",
								"class_major":     "61",
								"staging_dir":     allowedRoot,
								"jakarta_servlet": "0",
								"javax_servlet":   "1",
							},
						}
					}
					if act == "layer_exec" {
						lid := ntlv.ScalarString(args["layer_id"])
						largs, _ := args["layer_args"].(map[string]any)
						switch lid {
						case javaexec.JARHostLayerID:
							sub := ntlv.ScalarString(largs["action"])
							switch sub {
							case "list_jars":
								mu.Lock()
								shouldFail := failListJars
								mu.Unlock()
								if shouldFail {
									return map[string]any{"status": "ok", "runtime": "java", "data": map[string]any{"ok": "0", "host_id": "host_mcp_sec", "error_code": "jar_inspect_failed", "error_message": "simulated host error"}}
								}
								return map[string]any{
									"status":  "ok",
									"runtime": "java",
									"data": map[string]any{
										"ok":      "1",
										"host_id": "host_mcp_sec",
										"count":   "3",
										"jars": []any{
											map[string]any{
												"jar_id":        "jar_allowed_disk",
												"mode":          "disk",
												"path":          allowedJarPath,
												"sha256":        strings.Repeat("a", 64),
												"parent_kind":   "jdk_only",
												"parent_jar_id": "",
											},
											map[string]any{
												"jar_id":        "jar_outside_disk",
												"mode":          "disk",
												"path":          outsideJarPath,
												"sha256":        strings.Repeat("b", 64),
												"parent_kind":   "jdk_only",
												"parent_jar_id": "",
											},
											map[string]any{
												"jar_id":        "jar_mem_child_of_outside",
												"mode":          "memory",
												"path":          "",
												"sha256":        strings.Repeat("c", 64),
												"parent_kind":   "jar",
												"parent_jar_id": "jar_outside_disk",
											},
										},
									},
								}
							case "load_memory", "load_disk":
								mu.Lock()
								loadJarCalls++
								mu.Unlock()
								return map[string]any{"status": "ok", "runtime": "java", "data": map[string]any{"ok": "1", "host_id": "host_mcp_sec", "jar_id": "jar_new"}}
							case "invoke":
								mu.Lock()
								invokeJarCalls++
								mu.Unlock()
								return map[string]any{"status": "ok", "runtime": "java", "data": map[string]any{"ok": "1", "host_id": "host_mcp_sec", "result": "invoked"}}
							case "unload":
								mu.Lock()
								unloadJarCalls++
								mu.Unlock()
								return map[string]any{"status": "ok", "runtime": "java", "data": map[string]any{"ok": "1", "host_id": "host_mcp_sec"}}
							}
						case assets.PluginIDBytecodeLoader:
							mu.Lock()
							lastBytecodeAllowedRt = ntlv.ScalarString(largs["allowed_roots"])
							bytecodeLayerCalls++
							mu.Unlock()
							return map[string]any{"status": "ok", "runtime": "java", "data": map[string]any{"ok": "1", "host_id": "host_mcp_sec", "result": "bc-ok"}}
						case assets.PluginIDJavaCodeExecSnippetRunner:
							return map[string]any{"status": "ok", "runtime": "java", "data": map[string]any{"ok": "1", "host_id": "host_mcp_sec", "result": "script-ok", "class_name": "Snippet"}}
						}
					}
				}
			}
			return map[string]any{"status": "error", "error_code": "unexpected_op"}
		},
	})
	defer nnepSrv.HTTPServer.Close()

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:             "Java-MCP-AllowedRoots-Live",
		Runtime:          "java",
		Endpoint:         nnepSrv.HTTPServer.URL,
		PSKHex:           hex.EncodeToString(psk),
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	if _, err := svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopePluginManage, app.ScopeCodeExecRead, app.ScopeCodeExecManage},
		AllowedRoots: []string{allowedRoot},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission: %v", err)
	}

	mcpSrv := mcpserver.New(svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("start mcp server: %v", err)
	}
	t.Cleanup(func() { _ = mcpSrv.Stop(context.Background()) }) //nolint:usetesting // t.Context() is already canceled during t.Cleanup
	sess := connectMCP(t, st.URL, issued.Token)

	minClassB64 := base64.StdEncoding.EncodeToString([]byte{0xca, 0xfe, 0xba, 0xbe, 0x00, 0x00, 0x00, 0x34})
	minJarB64 := base64.StdEncoding.EncodeToString([]byte("PK\x05\x06" + strings.Repeat("\x00", 18)))

	// 1. run_target_toolkit & exec_plugin inject allowed_roots for java.bytecode and deny outside-root parent_jar_id / parent JSON.
	tkRes, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "run_target_toolkit",
		Arguments: map[string]any{
			"site_id":   site.ID,
			"plugin_id": assets.PluginIDBytecodeLoader,
			"args": map[string]string{
				"class_bytes_b64": minClassB64,
				"method":          "run",
			},
		},
	})
	if err != nil || tkRes.IsError {
		t.Fatalf("run_target_toolkit(java.bytecode) failed: err=%v isErr=%v text=%s", err, tkRes.IsError, extractText(tkRes))
	}
	mu.Lock()
	gotRoots := lastBytecodeAllowedRt
	mu.Unlock()
	if gotRoots != allowedRoot {
		t.Fatalf("java.bytecode did not receive injected allowed_roots: got %q, want %q", gotRoots, allowedRoot)
	}

	// Deny direct outside-root parent_jar_id via run_target_toolkit and transitive memory->outside-disk parent via exec_plugin (JSON parent).
	assertJavaMCPErrorContains(t, ctx, sess, "run_target_toolkit", map[string]any{
		"site_id":   site.ID,
		"plugin_id": assets.PluginIDBytecodeLoader,
		"args": map[string]string{
			"class_bytes_b64": minClassB64,
			"parent_kind":     "jar",
			"parent_jar_id":   "jar_outside_disk",
		},
	}, "path_not_allowed")
	assertJavaMCPErrorContains(t, ctx, sess, "exec_plugin", map[string]any{
		"site_id":   site.ID,
		"plugin_id": assets.PluginIDBytecodeLoader,
		"args": map[string]string{
			"class_bytes_b64": minClassB64,
			"parent":          `{"kind":"jar","jar_id":"jar_mem_child_of_outside"}`,
		},
	}, "path_not_allowed")

	// 2. load_java_jar with direct or transitive outside-root parent_jar_id(s) must be denied before sending load RPC.
	assertJavaMCPErrorContains(t, ctx, sess, "load_java_jar", map[string]any{
		"site_id":       site.ID,
		"action":        "load_memory",
		"jar_bytes_b64": minJarB64,
		"parent_kind":   "jar",
		"parent_jar_id": "jar_outside_disk",
	}, "path_not_allowed")
	assertJavaMCPErrorContains(t, ctx, sess, "load_java_jar", map[string]any{
		"site_id":        site.ID,
		"action":         "load_memory",
		"jar_bytes_b64":  minJarB64,
		"parent_kind":    "jars",
		"parent_jar_ids": []string{"jar_allowed_disk", "jar_mem_child_of_outside"},
	}, "path_not_allowed")

	// 3. jar_list filters out outside disk JAR and its transitive memory child JAR.
	listRes, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "inspect_java_code_exec",
		Arguments: map[string]any{
			"site_id": site.ID,
			"action":  "jar_list",
		},
	})
	if err != nil || listRes.IsError {
		t.Fatalf("inspect_java_code_exec(jar_list) failed: err=%v text=%s", err, extractText(listRes))
	}
	listText := extractText(listRes)
	if !strings.Contains(listText, "jar_allowed_disk") || strings.Contains(listText, "jar_outside_disk") || strings.Contains(listText, "jar_mem_child_of_outside") {
		t.Fatalf("jar_list failed to filter outside/transitive JAR handles: %s", listText)
	}

	// 4. invoke_java_jar, unload_java_jar, and run_java_bytecode all deny transitive memory->outside-disk JAR.
	assertJavaMCPErrorContains(t, ctx, sess, "invoke_java_jar", map[string]any{
		"site_id":    site.ID,
		"jar_id":     "jar_mem_child_of_outside",
		"class_name": "Demo",
		"method":     "run",
	}, "path_not_allowed")
	assertJavaMCPErrorContains(t, ctx, sess, "unload_java_jar", map[string]any{
		"site_id": site.ID,
		"jar_id":  "jar_mem_child_of_outside",
	}, "path_not_allowed")
	assertJavaMCPErrorContains(t, ctx, sess, "run_java_bytecode", map[string]any{
		"site_id":         site.ID,
		"class_bytes_b64": minClassB64,
		"parent_kind":     "jar",
		"parent_jar_id":   "jar_mem_child_of_outside",
	}, "path_not_allowed")

	// Verify run_java_bytecode fails closed when list_jars errors for an uncached handle under allowed_roots.
	mu.Lock()
	failListJars = true
	beforeBcCalls := bytecodeLayerCalls
	mu.Unlock()
	assertJavaMCPErrorContains(t, ctx, sess, "run_java_bytecode", map[string]any{
		"site_id":         site.ID,
		"class_bytes_b64": minClassB64,
		"parent_kind":     "jar",
		"parent_jar_id":   "jar_uncached_unknown",
	}, "jar_inspect_failed")
	mu.Lock()
	if bytecodeLayerCalls != beforeBcCalls || loadJarCalls != 0 || invokeJarCalls != 0 || unloadJarCalls != 0 {
		t.Fatalf("restricted RPCs leaked to target: bc=%d->%d load=%d invoke=%d unload=%d",
			beforeBcCalls, bytecodeLayerCalls, loadJarCalls, invokeJarCalls, unloadJarCalls)
	}
	failListJars = false
	mu.Unlock()

	// 5. run_java_snippet with compile_only=true passes Parent directly so parent.kind="tccl" ignores stale parent_jar_id.
	compRes, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "run_java_snippet",
		Arguments: map[string]any{
			"site_id":       site.ID,
			"compile_only":  true,
			"template":      "body",
			"body":          `return "ok";`,
			"parent":        map[string]any{"kind": "tccl"},
			"parent_jar_id": "jar_outside_disk",
		},
	})
	if err != nil {
		t.Fatalf("CallTool(run_java_snippet compile_only): %v", err)
	}
	if strings.Contains(strings.ToLower(extractText(compRes)), "path_not_allowed") {
		t.Fatalf("compile_only with parent.kind=tccl must ignore stale parent_jar_id, got: %s", extractText(compRes))
	}

	// 6. run_java_script_plugin via MCP records single mcp.run_java_script_plugin audit log (no mcp.run_java_snippet duplicate),
	//    PluginsView action history, and site_java_exec_history source="run_java_script_plugin".
	sp, err := svc.CreateJavaScriptedPlugin(ctx, app.AdminActor(), app.JavaScriptedPluginInput{
		ID:     "sp_mcp_single_audit",
		Name:   "MCP Single Audit Script",
		Source: `return "ok";`,
	})
	if err != nil {
		t.Fatalf("CreateJavaScriptedPlugin: %v", err)
	}
	beforeScriptAudit, _ := svc.CountActivityFiltered(ctx, store.ActivityFilter{Action: "mcp.run_java_script_plugin", SiteID: site.ID})
	beforeSnippetAudit, _ := svc.CountActivityFiltered(ctx, store.ActivityFilter{Action: "mcp.run_java_snippet", SiteID: site.ID})
	spRes, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "run_java_script_plugin",
		Arguments: map[string]any{
			"site_id":   site.ID,
			"plugin_id": sp.ID,
		},
	})
	if err != nil {
		t.Fatalf("CallTool(run_java_script_plugin): %v", err)
	}
	afterScriptAudit, _ := svc.CountActivityFiltered(ctx, store.ActivityFilter{Action: "mcp.run_java_script_plugin", SiteID: site.ID})
	afterSnippetAudit, _ := svc.CountActivityFiltered(ctx, store.ActivityFilter{Action: "mcp.run_java_snippet", SiteID: site.ID})
	if afterScriptAudit != beforeScriptAudit+1 {
		t.Fatalf("mcp.run_java_script_plugin audit count = %d, want %d (text=%s)", afterScriptAudit, beforeScriptAudit+1, extractText(spRes))
	}
	if afterSnippetAudit != beforeSnippetAudit {
		t.Fatalf("run_java_script_plugin emitted duplicate mcp.run_java_snippet audit row (%d -> %d)", beforeSnippetAudit, afterSnippetAudit)
	}
	plgCache, err := svc.QuerySitePluginsCache(ctx, site.ID, store.PluginActionHistoryQuery{Limit: 20})
	if err != nil {
		t.Fatalf("QuerySitePluginsCache: %v", err)
	}
	foundScriptHist := false
	for _, item := range plgCache.History {
		if item.Action == "exec" && item.PluginID == "script:"+sp.ID {
			foundScriptHist = true
			break
		}
	}
	if !foundScriptHist {
		t.Fatalf("PluginsView history missing script:%s after MCP run_java_script_plugin", sp.ID)
	}
}
