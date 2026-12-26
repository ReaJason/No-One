package mcpserver_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/cmdexec"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/sessiontest"
	"noone/internal/dbmanager"
	"noone/internal/fsmanager"
	"noone/internal/httprepeater"
	"noone/internal/mcpserver"
	"noone/internal/opsec"
	"noone/internal/portscan"
	"noone/internal/procnet"
	"noone/internal/recon"
	"noone/internal/store"
)

type execPluginConnectorFixture struct {
	siteID   string
	runtime  string
	requests atomic.Int32
	execs    atomic.Int32

	mu         sync.Mutex
	lastPlugin string
	lastArgs   map[string]string
}

func (f *execPluginConnectorFixture) handle(_ context.Context, request map[string]any) map[string]any {
	op, _ := ntlv.GetString(request, "op")
	switch op {
	case "plugin_load":
		pluginID, _ := ntlv.GetString(request, "plugin_id")
		pluginVer, _ := ntlv.GetString(request, "plugin_ver")
		return map[string]any{
			"status":     "ok",
			"runtime":    f.runtime,
			"plugin_id":  pluginID,
			"plugin_ver": pluginVer,
		}
	case "plugin_exec":
		f.execs.Add(1)
		pluginID, _ := ntlv.GetString(request, "plugin_id")
		pluginVer, _ := ntlv.GetString(request, "plugin_ver")
		rawArgs, _ := ntlv.GetMap(request, "args")
		args := make(map[string]string, len(rawArgs))
		for k, v := range rawArgs {
			args[k] = ntlv.ScalarString(v)
		}
		f.mu.Lock()
		f.lastPlugin = pluginID
		f.lastArgs = args
		f.mu.Unlock()
		return map[string]any{
			"status":      "ok",
			"runtime":     f.runtime,
			"plugin_id":   pluginID,
			"plugin_ver":  pluginVer,
			"duration_ms": int64(3),
			"data": map[string]any{
				"ok":     "1",
				"stdout": "uid=1000(operator)",
			},
		}
	default:
		return map[string]any{"status": "ok"}
	}
}

func (f *execPluginConnectorFixture) capturedArgs() (string, map[string]string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	copied := make(map[string]string, len(f.lastArgs))
	maps.Copy(copied, f.lastArgs)
	return f.lastPlugin, copied
}

func newExecPluginConnectorFixture(t *testing.T, svc *app.Service, runtimeName, osName, pathSep, version string) *execPluginConnectorFixture {
	t.Helper()
	psk := bytes.Repeat([]byte{0x5a}, envelope.KeySize)
	tier := handshake.RuntimeTierNode16
	switch runtimeName {
	case "java":
		tier = handshake.RuntimeTierJava8
	case "dotnet":
		tier = handshake.RuntimeTierNet8
	}
	fixture := &execPluginConnectorFixture{runtime: runtimeName}
	fs := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
		PSK:             psk,
		RuntimeTier:     tier,
		RuntimeLanguage: runtimeName,
		RuntimeVersion:  version,
		RuntimeOS:       osName,
		RuntimeArch:     "amd64",
		RuntimePathSep:  pathSep,
		Handler:         fixture.handle,
	})
	origHandler := fs.HTTPServer.Config.Handler
	fs.HTTPServer.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fixture.requests.Add(1)
		origHandler.ServeHTTP(w, r)
	})

	site, err := svc.CreateSite(context.Background(), app.CreateSiteInput{
		Name:     "exec-plugin-auth-" + runtimeName + "-" + strings.ToLower(osName) + "-" + strings.ReplaceAll(t.Name(), "/", "-"),
		Runtime:  runtimeName,
		Endpoint: fs.HTTPServer.URL,
		PSKHex:   hex.EncodeToString(psk),
	})
	if err != nil {
		t.Fatalf("CreateSite(%s/%s): %v", runtimeName, osName, err)
	}
	fixture.siteID = site.ID
	if _, err := svc.CheckConnection(context.Background(), app.AdminActor(), site.ID); err != nil {
		t.Fatalf("CheckConnection(%s/%s): %v", runtimeName, osName, err)
	}
	fixture.requests.Store(0)
	fixture.execs.Store(0)
	return fixture
}

func TestMCPExecPluginSecondaryScopeAndAllowedRootsEnforcement(t *testing.T) {
	ctx := context.Background()
	svc := openTestApp(t)
	fixture := newExecPluginConnectorFixture(t, svc, "dotnet", "Linux", "/", "8.0.0")
	if _, err := svc.SetMCPSitePermission(ctx, fixture.siteID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopePluginManage},
		AllowedRoots: []string{"/sandbox"},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission(plugin:manage): %v", err)
	}
	sess := startTestMCPSession(t, svc)

	deniedCases := []struct {
		name      string
		pluginID  string
		args      map[string]string
		wantScope string
	}{
		{
			name:      "cmd.exec without cmd:exec",
			pluginID:  cmdexec.PluginID,
			args:      map[string]string{"cmd": "id"},
			wantScope: app.ScopeCmdExec,
		},
		{
			name:      "fs.manager write without file:write",
			pluginID:  fsmanager.PluginID,
			args:      map[string]string{"action": "write", "path": "/sandbox/a.txt", "content": "x"},
			wantScope: app.ScopeFileWrite,
		},
		{
			name:      "fs.manager list without file:read",
			pluginID:  fsmanager.PluginID,
			args:      map[string]string{"action": "list", "path": "/sandbox"},
			wantScope: app.ScopeFileRead,
		},
		{
			name:      "archive.pack compress without file:write",
			pluginID:  assets.PluginIDArchivePack,
			args:      map[string]string{"action": "compress", "paths": "/sandbox/a.txt", "output": "/sandbox/out.zip"},
			wantScope: app.ScopeFileWrite,
		},
		{
			name:      "archive.pack list without file:read",
			pluginID:  assets.PluginIDArchivePack,
			args:      map[string]string{"action": "list", "archive": "/sandbox/out.zip"},
			wantScope: app.ScopeFileRead,
		},
		{
			name:      "db.inspector without db:read",
			pluginID:  assets.PluginIDDBInspector,
			args:      map[string]string{"a": "inspect", "scan_roots": "/sandbox"},
			wantScope: app.ScopeDBRead,
		},
		{
			name:      "db.manager query without db:read",
			pluginID:  dbmanager.PluginID,
			args:      map[string]string{"a": "query", "path": "/sandbox/app.sqlite"},
			wantScope: app.ScopeDBRead,
		},
		{
			name:      "db.manager execute without db:write",
			pluginID:  dbmanager.PluginID,
			args:      map[string]string{"action": "execute", "path": "/sandbox/app.sqlite"},
			wantScope: app.ScopeDBWrite,
		},
		{
			name:      "db.manager unknown action fails closed to db:write",
			pluginID:  dbmanager.PluginID,
			args:      map[string]string{"a": "custom_mut", "path": "/sandbox/app.sqlite"},
			wantScope: app.ScopeDBWrite,
		},
		{
			name:      "net.port_scan without port:scan",
			pluginID:  portscan.PluginID,
			args:      map[string]string{"ip": "127.0.0.1"},
			wantScope: app.ScopePortScan,
		},
		{
			name:      "net.recon without port:scan",
			pluginID:  recon.PluginID,
			args:      map[string]string{"a": recon.ActionDNSQuery, "n": "example.com"},
			wantScope: app.ScopePortScan,
		},
		{
			name:      "sys.proc_net without proc:read",
			pluginID:  procnet.PluginID,
			args:      map[string]string{"mode": "all"},
			wantScope: app.ScopeProcNet,
		},
		{
			name:      "net.http_repeater without http:send",
			pluginID:  httprepeater.PluginID,
			args:      map[string]string{"u": "http://127.0.0.1:8080/health"},
			wantScope: app.ScopeHTTPRepeater,
		},
	}

	for _, tc := range deniedCases {
		t.Run(tc.name, func(t *testing.T) {
			beforeDeny, err := svc.CountActivityFiltered(ctx, store.ActivityFilter{
				SiteID:   fixture.siteID,
				Action:   "mcp.exec_plugin",
				Decision: "deny",
			})
			if err != nil {
				t.Fatalf("CountActivityFiltered before: %v", err)
			}
			res, err := sess.CallTool(ctx, &mcp.CallToolParams{
				Name: "exec_plugin",
				Arguments: map[string]any{
					"site_id":   fixture.siteID,
					"plugin_id": tc.pluginID,
					"args":      tc.args,
				},
			})
			if err != nil {
				t.Fatalf("CallTool(exec_plugin) protocol error: %v", err)
			}
			text := extractText(res)
			if !res.IsError || !strings.Contains(text, "authorization_required") || !strings.Contains(text, tc.wantScope) {
				t.Fatalf("IsError=%v text=%q, want authorization_required mentioning %q", res.IsError, text, tc.wantScope)
			}
			afterDeny, err := svc.CountActivityFiltered(ctx, store.ActivityFilter{
				SiteID:   fixture.siteID,
				Action:   "mcp.exec_plugin",
				Decision: "deny",
			})
			if err != nil {
				t.Fatalf("CountActivityFiltered after: %v", err)
			}
			if afterDeny != beforeDeny+1 {
				t.Fatalf("deny audit count = %d, want %d", afterDeny, beforeDeny+1)
			}
		})
	}
	if fixture.requests.Load() != 0 || fixture.execs.Load() != 0 {
		t.Fatalf("secondary-scope denials dispatched target requests=%d execs=%d, want 0", fixture.requests.Load(), fixture.execs.Load())
	}

	if _, err := svc.SetMCPSitePermission(ctx, fixture.siteID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopePluginManage, app.ScopeFileRead, app.ScopeDBRead},
		AllowedRoots: []string{"/sandbox"},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission(read scopes): %v", err)
	}

	for _, tc := range []struct {
		pluginID string
		args     map[string]string
		wantText string
	}{
		{fsmanager.PluginID, map[string]string{"action": "write", "path": "/sandbox/a.txt"}, app.ScopeFileWrite},
		{dbmanager.PluginID, map[string]string{"action": "execute", "path": "/sandbox/app.sqlite"}, app.ScopeDBWrite},
		{assets.PluginIDDBInspector, map[string]string{"a": "inspect", "scan_roots": "/sandbox\n/etc"}, "permission_denied"},
		{dbmanager.PluginID, map[string]string{"a": "query", "db_path": "/etc/secret.sqlite"}, "permission_denied"},
		{dbmanager.PluginID, map[string]string{"a": "drivers", "provider_paths": "/sandbox/ok.dll;/opt/evil.dll"}, "permission_denied"},
	} {
		assertToolErrorContains(t, ctx, sess, "exec_plugin", map[string]any{
			"site_id":   fixture.siteID,
			"plugin_id": tc.pluginID,
			"args":      tc.args,
		}, tc.wantText)
	}
	if fixture.requests.Load() != 0 || fixture.execs.Load() != 0 {
		t.Fatalf("write/path denials dispatched target requests=%d execs=%d, want 0", fixture.requests.Load(), fixture.execs.Load())
	}

	readText := callToolOK(t, ctx, sess, "exec_plugin", map[string]any{
		"site_id":   fixture.siteID,
		"plugin_id": fsmanager.PluginID,
		"args": map[string]string{
			"action":        "list",
			"path":          "/sandbox",
			"allowed_roots": "/",
		},
	})
	if strings.Contains(readText, "opsec_warning") {
		t.Fatalf("read-only fs.manager(list) unexpectedly emitted opsec_warning: %s", readText)
	}
	_, gotFSArgs := fixture.capturedArgs()
	if gotFSArgs["allowed_roots"] != "/sandbox" {
		t.Fatalf("fs.manager allowed_roots = %q, want /sandbox", gotFSArgs["allowed_roots"])
	}

	dbQueryText := callToolOK(t, ctx, sess, "exec_plugin", map[string]any{
		"site_id":   fixture.siteID,
		"plugin_id": dbmanager.PluginID,
		"args": map[string]string{
			"a":             "query",
			"path":          "/sandbox/app.sqlite",
			"libs":          "/sandbox/driver.dll",
			"allowed_roots": "/",
		},
	})
	if !strings.Contains(dbQueryText, `"opsec_operation":"`+opsec.OperationDatabaseQuery+`"`) {
		t.Fatalf("db.manager(query) missing opsec_operation %q: %s", opsec.OperationDatabaseQuery, dbQueryText)
	}
	_, gotDBArgs := fixture.capturedArgs()
	if gotDBArgs["allowed_roots"] != "/sandbox" {
		t.Fatalf("db.manager allowed_roots = %q, want /sandbox", gotDBArgs["allowed_roots"])
	}
}

func TestMCPExecPluginOpsecCommandGate(t *testing.T) {
	ctx := context.Background()
	svc := openTestApp(t)
	fixture := newExecPluginConnectorFixture(t, svc, "dotnet", "Linux", "/", "8.0.0")
	if _, err := svc.SetMCPSitePermission(ctx, fixture.siteID, app.MCPSitePermissionInput{
		Scopes: []string{app.ScopePluginManage, app.ScopeCmdExec},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission(plugin:manage+cmd:exec): %v", err)
	}
	sess := startTestMCPSession(t, svc)

	res, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "exec_plugin",
		Arguments: map[string]any{
			"site_id":   fixture.siteID,
			"plugin_id": cmdexec.PluginID,
			"args":      map[string]string{"cmd": "whoami"},
		},
	})
	if err != nil {
		t.Fatalf("CallTool(exec_plugin cmd.exec) protocol error: %v", err)
	}
	text := extractText(res)
	if !res.IsError || !strings.Contains(text, cmdexec.CodeOpsecBlocked) {
		t.Fatalf("IsError=%v text=%q, want %s", res.IsError, text, cmdexec.CodeOpsecBlocked)
	}
	if fixture.requests.Load() != 0 || fixture.execs.Load() != 0 {
		t.Fatalf("OPSEC-blocked exec_plugin(cmd.exec) dispatched requests=%d execs=%d, want 0", fixture.requests.Load(), fixture.execs.Load())
	}
	requireDeniedActivity(t, svc, fixture.siteID, "mcp.exec_plugin", cmdexec.CodeOpsecBlocked, "")

	if _, err := svc.SetOpsecEnabled(ctx, app.AdminActor(), false); err != nil {
		t.Fatalf("SetOpsecEnabled(false): %v", err)
	}
	allowedText := callToolOK(t, ctx, sess, "exec_plugin", map[string]any{
		"site_id":   fixture.siteID,
		"plugin_id": cmdexec.PluginID,
		"args":      map[string]string{"cmd": "whoami"},
	})
	if fixture.execs.Load() != 1 {
		t.Fatalf("execs after OPSEC disabled = %d, want 1", fixture.execs.Load())
	}
	if strings.Contains(allowedText, "opsec_warning") {
		t.Fatalf("OPSEC-disabled exec_plugin(cmd.exec) unexpectedly carried opsec_warning: %s", allowedText)
	}

	fixture.requests.Store(0)
	fixture.execs.Store(0)
	if _, err := svc.SetOpsecEnabled(ctx, app.AdminActor(), true); err != nil {
		t.Fatalf("SetOpsecEnabled(true): %v", err)
	}
	assertToolErrorContains(t, ctx, sess, "exec_plugin", map[string]any{
		"site_id":   fixture.siteID,
		"plugin_id": cmdexec.PluginID,
		"args":      map[string]string{"cmd": "whoami"},
	}, cmdexec.CodeOpsecBlocked)
	if fixture.requests.Load() != 0 || fixture.execs.Load() != 0 {
		t.Fatalf("re-enabled OPSEC gate dispatched requests=%d execs=%d, want 0", fixture.requests.Load(), fixture.execs.Load())
	}
}

func TestMCPPrivilegeOSProjectionPreservesCaptureDesktopContract(t *testing.T) {
	ctx := context.Background()
	svc := openTestApp(t)
	issued, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}
	mcpSrv := mcpserver.New(svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("start MCP server: %v", err)
	}
	defer func() { _ = mcpSrv.Stop(ctx) }()
	sess := connectMCP(t, st.URL, issued.Token)

	listToolNames := func(endpointURL, siteHeader string) map[string]bool {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpointURL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`))
		if err != nil {
			t.Fatalf("new tools/list request: %v", err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Authorization", "Bearer "+issued.Token)
		if siteHeader != "" {
			req.Header.Set("X-NoOne-Site-ID", siteHeader)
		}
		resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
		if err != nil {
			t.Fatalf("tools/list request: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("tools/list status = %d, want 200", resp.StatusCode)
		}
		var rpc struct {
			Result struct {
				Tools []struct {
					Name string `json:"name"`
				} `json:"tools"`
			} `json:"result"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&rpc); err != nil {
			t.Fatalf("decode tools/list: %v", err)
		}
		names := make(map[string]bool, len(rpc.Result.Tools))
		for _, tool := range rpc.Result.Tools {
			names[tool.Name] = true
		}
		return names
	}

	supportedToolsForSite := func(siteID string) []string {
		t.Helper()
		raw := callToolOK(t, ctx, sess, "get_site", map[string]any{"site_id": siteID})
		var payload struct {
			Site struct {
				SupportedTools []string `json:"supported_tools"`
			} `json:"site"`
		}
		if err := json.Unmarshal([]byte(raw), &payload); err != nil {
			t.Fatalf("decode get_site(%s): %v", siteID, err)
		}
		return payload.Site.SupportedTools
	}

	privilegeTools := []string{"get_site_privilege_status", "elevate_site", "unelevate_site"}

	linuxDotNet := newExecPluginConnectorFixture(t, svc, "dotnet", "Linux", "/", "8.0.0")
	darwinDotNet := newExecPluginConnectorFixture(t, svc, "dotnet", "Darwin", "/", "8.0.0")
	linuxJava := newExecPluginConnectorFixture(t, svc, "java", "Linux", "/", "17.0.10")

	nonWinWorkspaceTools := listToolNames(st.URL, "")
	for _, privTool := range privilegeTools {
		if nonWinWorkspaceTools[privTool] {
			t.Fatalf("workspace with only Linux/Darwin sites unexpectedly projected %q in tools/list", privTool)
		}
	}
	if !nonWinWorkspaceTools["capture_desktop"] {
		t.Fatalf("workspace with .NET/Java sites must still project capture_desktop in tools/list")
	}

	for _, siteID := range []string{linuxDotNet.siteID, darwinDotNet.siteID, linuxJava.siteID} {
		supported := supportedToolsForSite(siteID)
		scopedQuery := listToolNames(st.URL+"?site_id="+siteID, "")
		scopedHeader := listToolNames(st.URL, siteID)
		for _, privTool := range privilegeTools {
			if slices.Contains(supported, privTool) {
				t.Fatalf("site %s get_site.supported_tools unexpectedly contains %q", siteID, privTool)
			}
			if scopedQuery[privTool] || scopedHeader[privTool] {
				t.Fatalf("site %s scoped tools/list unexpectedly contains %q", siteID, privTool)
			}
		}
		if !slices.Contains(supported, "capture_desktop") || !scopedQuery["capture_desktop"] || !scopedHeader["capture_desktop"] {
			t.Fatalf("site %s lost capture_desktop runtime projection", siteID)
		}
	}

	unknownOSDotNet, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:    "dotnet-unknown-os",
		Runtime: "dotnet",
	})
	if err != nil {
		t.Fatalf("CreateSite(unknownOSDotNet): %v", err)
	}

	winDotNet := newExecPluginConnectorFixture(t, svc, "dotnet", "Windows", `\`, "8.0.0")

	winWorkspaceTools := listToolNames(st.URL, "")
	for _, privTool := range privilegeTools {
		if !winWorkspaceTools[privTool] {
			t.Fatalf("workspace with Windows/unknown-OS .NET sites omitted %q from tools/list", privTool)
		}
	}

	for _, siteID := range []string{unknownOSDotNet.ID, winDotNet.siteID} {
		supported := supportedToolsForSite(siteID)
		scopedQuery := listToolNames(st.URL+"?site_id="+siteID, "")
		scopedHeader := listToolNames(st.URL, siteID)
		for _, privTool := range privilegeTools {
			if !slices.Contains(supported, privTool) {
				t.Fatalf("site %s get_site.supported_tools omitted %q", siteID, privTool)
			}
			if !scopedQuery[privTool] || !scopedHeader[privTool] {
				t.Fatalf("site %s scoped tools/list omitted %q", siteID, privTool)
			}
		}
		if !slices.Contains(supported, "capture_desktop") || !scopedQuery["capture_desktop"] || !scopedHeader["capture_desktop"] {
			t.Fatalf("site %s lost capture_desktop projection", siteID)
		}
	}
}
