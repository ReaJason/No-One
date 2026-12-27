package mcpserver_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/sessiontest"
	"noone/internal/diag"
	"noone/internal/dotnetexec"
	"noone/internal/mcpserver"
	"noone/internal/opsec"
	"noone/internal/store"
)

func TestDotNetCodeExecMCPProjectionScopesAndAllowedRoots(t *testing.T) {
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

	dotNetTools := []string{
		"inspect_dotnet_code_exec",
		"inspect_dotnet_assembly",
		"run_dotnet_assembly",
		"run_dotnet_snippet",
		"manage_dotnet_compiler",
		"manage_dotnet_interop_tool",
		"invoke_dotnet_native",
		"load_dotnet_bundle",
		"inspect_dotnet_bundle",
		"invoke_dotnet_bundle",
		"unload_dotnet_bundle",
	}

	javaSite, err := svc.CreateSite(ctx, app.CreateSiteInput{Name: "Java-Proj", Runtime: "java"})
	if err != nil {
		t.Fatalf("CreateSite java: %v", err)
	}
	rawJava := callToolOK(t, ctx, sess, "get_site", map[string]any{"site_id": javaSite.ID})
	var javaGet struct {
		Site struct {
			SupportedTools []string `json:"supported_tools"`
		} `json:"site"`
	}
	if err := json.Unmarshal([]byte(rawJava), &javaGet); err != nil {
		t.Fatalf("decode java get_site: %v", err)
	}
	for _, toolName := range dotNetTools {
		if slices.Contains(javaGet.Site.SupportedTools, toolName) {
			t.Fatalf("java site unexpectedly projected dotnet tool %q", toolName)
		}
	}

	dnSite, err := svc.CreateSite(ctx, app.CreateSiteInput{Name: "DotNet-Proj", Runtime: "dotnet"})
	if err != nil {
		t.Fatalf("CreateSite dotnet: %v", err)
	}
	snapBody, _ := json.Marshal(&diag.SysInfoSnapshot{
		SchemaVersion: "1.0",
		Runtime:       diag.RuntimeInfo{Language: "dotnet", LanguageVersion: ".NET 8.0", Framework: "ASP.NET Core", SAPIOrHost: "kestrel"},
		Host:          diag.HostInfo{Hostname: "dn-mcp", OSFamily: "linux", Arch: "amd64"},
	})
	var remoteHits atomic.Int32
	var trackHits atomic.Bool
	srv, _ := sessiontest.NewServer(t, mustDecodePSK(t, dnSite.PSKHex), func(_ context.Context, req map[string]any) map[string]any {
		if trackHits.Load() {
			remoteHits.Add(1)
		}
		if ntlv.ScalarString(req["plugin_id"]) == dotnetexec.SnippetPluginID {
			return map[string]any{
				"status":     "ok",
				"runtime":    "dotnet",
				"plugin_id":  dotnetexec.SnippetPluginID,
				"plugin_ver": dotnetexec.PluginVersion,
				"data": map[string]any{
					"ok":               true,
					"installed":        false,
					"backend":          "roslyn",
					"compiler_version": "4.8.0",
				},
			}
		}
		if ntlv.ScalarString(req["plugin_id"]) == assets.PluginIDDiagSysInfo {
			return map[string]any{
				"status":     "ok",
				"runtime":    "dotnet",
				"plugin_id":  assets.PluginIDDiagSysInfo,
				"plugin_ver": "1.0.0",
				"cache_mode": "inline",
				"data": map[string]any{
					"schema": "1.0",
					"data":   snapBody,
				},
			}
		}
		return map[string]any{"status": "ok"}
	})
	if _, err := svc.UpdateSite(ctx, dnSite.ID, app.UpdateSiteInput{Endpoint: &srv.URL}); err != nil {
		t.Fatalf("UpdateSite: %v", err)
	}

	rawDN := callToolOK(t, ctx, sess, "get_site", map[string]any{"site_id": dnSite.ID})
	var dnGet struct {
		Site struct {
			SupportedTools []string `json:"supported_tools"`
		} `json:"site"`
	}
	if err := json.Unmarshal([]byte(rawDN), &dnGet); err != nil {
		t.Fatalf("decode dotnet get_site: %v", err)
	}
	for _, toolName := range dotNetTools {
		if !slices.Contains(dnGet.Site.SupportedTools, toolName) {
			t.Fatalf("dotnet site missing projected tool %q", toolName)
		}
	}

	if _, _, err := svc.CollectSnapshot(ctx, app.AdminActor(), dnSite.ID, ""); err != nil {
		t.Fatalf("CollectSnapshot: %v", err)
	}
	trackHits.Store(true)

	// 1. Grant codeexec:read WITHOUT diag:read -> snapshot_omitted=true, 0 remote calls.
	if _, err := svc.SetMCPSitePermission(ctx, dnSite.ID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopeCodeExecRead, app.ScopeCodeExecManage, app.ScopeNativeExecute},
		AllowedRoots: []string{"/sandbox/allowed"},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission: %v", err)
	}
	noDiagText := callToolOK(t, ctx, sess, "inspect_dotnet_code_exec", map[string]any{"site_id": dnSite.ID})
	var noDiagOut struct {
		SnapshotOmitted    bool   `json:"snapshot_omitted"`
		SnapshotObservedAt string `json:"snapshot_observed_at"`
	}
	if err := json.Unmarshal([]byte(noDiagText), &noDiagOut); err != nil {
		t.Fatalf("decode inspect_dotnet_code_exec: %v", err)
	}
	if !noDiagOut.SnapshotOmitted || noDiagOut.SnapshotObservedAt != "" {
		t.Fatalf("expected snapshot_omitted=true without diag:read, got %+v", noDiagOut)
	}
	if remoteHits.Load() != 0 {
		t.Fatalf("inspect_dotnet_code_exec made %d remote calls, want 0", remoteHits.Load())
	}

	// 2. Grant diag:read -> snapshot summary included, still 0 remote calls.
	if _, err := svc.SetMCPSitePermission(ctx, dnSite.ID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopeCodeExecRead, app.ScopeCodeExecManage, app.ScopeNativeExecute, app.ScopeDiagRead},
		AllowedRoots: []string{"/sandbox/allowed"},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission diag:read: %v", err)
	}
	withDiagText := callToolOK(t, ctx, sess, "inspect_dotnet_code_exec", map[string]any{"site_id": dnSite.ID})
	var withDiagOut struct {
		SnapshotOmitted    bool   `json:"snapshot_omitted"`
		SnapshotObservedAt string `json:"snapshot_observed_at"`
	}
	if err := json.Unmarshal([]byte(withDiagText), &withDiagOut); err != nil {
		t.Fatalf("decode inspect_dotnet_code_exec with diag:read: %v", err)
	}
	if withDiagOut.SnapshotOmitted || withDiagOut.SnapshotObservedAt == "" {
		t.Fatalf("expected snapshot summary with diag:read, got %+v", withDiagOut)
	}
	if remoteHits.Load() != 0 {
		t.Fatalf("inspect_dotnet_code_exec made %d remote calls, want 0", remoteHits.Load())
	}

	// 3. Path traversal / outside allowed_roots denied (and audited) for load_dotnet_bundle, run_dotnet_snippet (including bare relative refs), and invoke_dotnet_native.
	assertToolErrorContains(t, ctx, sess, "load_dotnet_bundle", map[string]any{
		"site_id": dnSite.ID,
		"mode":    "disk",
		"path":    "/etc/evil.zip",
	}, "path_not_allowed")
	bundleDenies, err := svc.CountActivityFiltered(ctx, store.ActivityFilter{SiteID: dnSite.ID, Action: "mcp.load_dotnet_bundle", Decision: "deny"})
	if err != nil || bundleDenies == 0 {
		t.Fatalf("expected mcp.load_dotnet_bundle deny audit record, count=%d err=%v", bundleDenies, err)
	}
	assertToolErrorContains(t, ctx, sess, "run_dotnet_snippet", map[string]any{
		"site_id":    dnSite.ID,
		"mode":       "body",
		"body":       "return 1;",
		"references": []string{"secret.dll"},
	}, "path_not_allowed")
	snippetDenies, err := svc.CountActivityFiltered(ctx, store.ActivityFilter{SiteID: dnSite.ID, Action: "mcp.run_dotnet_snippet", Decision: "deny"})
	if err != nil || snippetDenies == 0 {
		t.Fatalf("expected mcp.run_dotnet_snippet deny audit record for bare ref, count=%d err=%v", snippetDenies, err)
	}
	assertToolErrorContains(t, ctx, sess, "invoke_dotnet_native", map[string]any{
		"site_id": dnSite.ID,
		"action":  "load_library",
		"library": "/etc/evil.so",
	}, "path_not_allowed")
	for _, relLib := range []string{"./evil.dll", `..\EVIL.DLL`, "./libevil.so", "sub/libc.so.6", "C:Evil.DYLIB"} {
		assertToolErrorContains(t, ctx, sess, "invoke_dotnet_native", map[string]any{
			"site_id": dnSite.ID,
			"action":  "load_library",
			"library": relLib,
		}, "path_not_allowed")
	}

	// 4. Scope boundary enforcement:
	// - inspect_dotnet_assembly rejects unload; run_dotnet_assembly handles unload.
	assertToolErrorContains(t, ctx, sess, "inspect_dotnet_assembly", map[string]any{
		"site_id": dnSite.ID,
		"action":  "unload",
		"asm_id":  "asm_1",
	}, "invalid_input")
	// - manage_dotnet_interop_tool rejects load_library & release_library.
	for _, forbidden := range []string{"load_library", "release_library", "unload_library"} {
		assertToolErrorContains(t, ctx, sess, "manage_dotnet_interop_tool", map[string]any{
			"site_id": dnSite.ID,
			"action":  forbidden,
		}, "invalid_input")
	}

	// 5. manage_dotnet_compiler(status) succeeds with codeexec:read only, while install/uninstall require codeexec:manage;
	//    inspect_dotnet_assembly rejects >512 KiB inline payload under codeexec:read;
	//    inspect_dotnet_code_exec supports include_history & probe_live.
	if _, err := svc.SetMCPSitePermission(ctx, dnSite.ID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopeCodeExecRead},
		AllowedRoots: []string{"/sandbox/allowed"},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission codeexec:read only: %v", err)
	}
	compStatusText := callToolOK(t, ctx, sess, "manage_dotnet_compiler", map[string]any{
		"site_id": dnSite.ID,
		"action":  "status",
	})
	var compStatusOut struct {
		OpsecOperation string `json:"opsec_operation"`
	}
	if err := json.Unmarshal([]byte(compStatusText), &compStatusOut); err != nil {
		t.Fatalf("decode manage_dotnet_compiler status: %v", err)
	}
	if compStatusOut.OpsecOperation != opsec.OperationDotNetCodeExecInspect {
		t.Fatalf("manage_dotnet_compiler(status) opsec_operation = %q, want %q", compStatusOut.OpsecOperation, opsec.OperationDotNetCodeExecInspect)
	}
	assertToolErrorContains(t, ctx, sess, "manage_dotnet_compiler", map[string]any{
		"site_id": dnSite.ID,
		"action":  "uninstall",
	}, "authorization_required")

	histStatusText := callToolOK(t, ctx, sess, "inspect_dotnet_code_exec", map[string]any{
		"site_id":         dnSite.ID,
		"include_history": true,
		"panel":           "snippet",
		"limit":           5,
	})
	var histStatusOut struct {
		History []store.DotNetExecHistoryEntry `json:"history"`
	}
	if err := json.Unmarshal([]byte(histStatusText), &histStatusOut); err != nil {
		t.Fatalf("decode inspect_dotnet_code_exec include_history: %v", err)
	}
	if len(histStatusOut.History) == 0 {
		t.Fatalf("expected non-empty history after manage_dotnet_compiler(status), got %s", histStatusText)
	}

	// Restore full scopes for native shellcode test.
	if _, err := svc.SetMCPSitePermission(ctx, dnSite.ID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopeCodeExecRead, app.ScopeCodeExecManage, app.ScopeNativeExecute, app.ScopeDiagRead},
		AllowedRoots: []string{"/sandbox/allowed"},
	}); err != nil {
		t.Fatalf("restore scopes: %v", err)
	}

	// 6. execute_dotnet_native_shellcode rejects in_process without confirm_in_process=true.
	res, callErr := sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "execute_dotnet_native_shellcode",
		Arguments: map[string]any{
			"site_id":        dnSite.ID,
			"payload_hex":    "90",
			"declared_os":    "linux",
			"declared_arch":  "x86_64",
			"declared_bits":  "64",
			"execution_mode": "in_process",
		},
	})
	if callErr != nil {
		t.Fatalf("CallTool transport err: %v", callErr)
	}
	if res == nil || !res.IsError || !strings.Contains(extractText(res), "invalid_argument") {
		t.Fatalf("expected invalid_argument for unconfirmed in_process, got %+v", res)
	}
}
