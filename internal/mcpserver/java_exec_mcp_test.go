package mcpserver_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"noone/internal/app"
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

	// 3. codeexec:manage + native:execute with allowed_roots enforcement + audit trail
	if _, err := svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopeCodeExecManage, app.ScopeNativeExecute},
		AllowedRoots: []string{allowedRoot},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission(codeexec:manage+native:execute): %v", err)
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
		"tool_id":     "jna",
		"tool_action": "install",
		"call_args":   map[string]any{"staging_dir": outsideRoot},
	}, outsideRoot)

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
