package mcpserver_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"noone/internal/app"
	"noone/internal/cmdexec"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/sessiontest"
	"noone/internal/fsmanager"
	"noone/internal/mcpserver"
	"noone/internal/store"
)

func newMockExecAndFileServer(t *testing.T, psk []byte) *sessiontest.FullServer {
	t.Helper()
	srv := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
		PSK:              psk,
		RuntimeLanguage:  "java",
		RuntimeOS:        "Linux",
		RuntimeArch:      "x86_64",
		EnableWebSocket:  true,
		EnableHTTPDuplex: true,
		StreamStaged:     true,
		Handler: func(_ context.Context, req map[string]any) map[string]any {
			switch ntlv.ScalarString(req["plugin_id"]) {
			case cmdexec.PluginID:
				return map[string]any{
					"status":     "ok",
					"runtime":    "java",
					"cache_mode": "collectible_loader",
					"data": map[string]any{
						"ok":        "1",
						"exit_code": "0",
						"stdout":    []byte("uid=1000(worker)\n"),
						"stderr":    []byte(""),
						"cwd":       "/var/www",
						"backend":   "process",
					},
				}
			case fsmanager.PluginID:
				args, _ := req["args"].(map[string]any)
				reqPath := ntlv.ScalarString(args["path"])
				return map[string]any{
					"status":     "ok",
					"runtime":    "java",
					"cache_mode": "collectible_loader",
					"data": map[string]any{
						"ok":            "1",
						"resolved_path": reqPath,
						"content":       []byte("hello from " + reqPath),
						"size":          "16",
						"eof":           "1",
					},
				}
			default:
				return map[string]any{"status": "ok", "runtime": "java"}
			}
		},
	})
	t.Cleanup(srv.HTTPServer.Close)
	return srv
}

func TestMultiTokenSiteIsolationAndClientIDAudit(t *testing.T) {
	ctx := context.Background()
	svc := openTestApp(t)
	if _, err := svc.SetOpsecEnabled(ctx, app.AdminActor(), false); err != nil {
		t.Fatalf("SetOpsecEnabled(false): %v", err)
	}

	siteA, err := svc.CreateSite(ctx, app.CreateSiteInput{Name: "Site-Alpha", Runtime: "java"})
	if err != nil {
		t.Fatalf("CreateSite(A): %v", err)
	}
	srvA := newMockExecAndFileServer(t, mustDecodePSK(t, siteA.PSKHex))
	if _, err := svc.UpdateSite(ctx, siteA.ID, app.UpdateSiteInput{Endpoint: &srvA.HTTPServer.URL}); err != nil {
		t.Fatalf("UpdateSite(A): %v", err)
	}

	siteB, err := svc.CreateSite(ctx, app.CreateSiteInput{Name: "Site-Beta", Runtime: "java"})
	if err != nil {
		t.Fatalf("CreateSite(B): %v", err)
	}
	srvB := newMockExecAndFileServer(t, mustDecodePSK(t, siteB.PSKHex))
	if _, err := svc.UpdateSite(ctx, siteB.ID, app.UpdateSiteInput{Endpoint: &srvB.HTTPServer.URL}); err != nil {
		t.Fatalf("UpdateSite(B): %v", err)
	}

	tokenA, err := svc.CreateMCPToken(ctx, app.CreateMCPTokenInput{
		Name:           "Token Alpha",
		GrantMode:      store.MCPGrantModeTokenDirect,
		SiteScope:      store.MCPSiteScopeSites,
		AllowedSiteIDs: []string{siteA.ID},
		ControlScopes:  []string{app.ScopeSiteRead, app.ScopeSiteConnect, app.ScopeSiteManage, app.ScopeSiteShare},
		PluginScopes:   []string{app.ScopeCmdExec},
	})
	if err != nil {
		t.Fatalf("CreateMCPToken(A): %v", err)
	}
	tokenB, err := svc.CreateMCPToken(ctx, app.CreateMCPTokenInput{
		Name:           "Token Beta",
		GrantMode:      store.MCPGrantModeTokenDirect,
		SiteScope:      store.MCPSiteScopeSites,
		AllowedSiteIDs: []string{siteB.ID},
		ControlScopes:  []string{app.ScopeSiteRead, app.ScopeSiteConnect, app.ScopeSiteManage, app.ScopeSiteShare},
		PluginScopes:   []string{app.ScopeCmdExec},
	})
	if err != nil {
		t.Fatalf("CreateMCPToken(B): %v", err)
	}

	mcpSrv := mcpserver.New(svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = mcpSrv.Stop(ctx) }()

	sessA := connectMCP(t, st.URL, tokenA.Token)
	sessB := connectMCP(t, st.URL, tokenB.Token)

	// 1. list_sites strictly isolates SiteA vs SiteB
	listAText := callToolOK(t, ctx, sessA, "list_sites", map[string]any{})
	if !strings.Contains(listAText, siteA.ID) || strings.Contains(listAText, siteB.ID) {
		t.Fatalf("TokenA list_sites leaked SiteB or missed SiteA: %s", listAText)
	}
	listBText := callToolOK(t, ctx, sessB, "list_sites", map[string]any{})
	if !strings.Contains(listBText, siteB.ID) || strings.Contains(listBText, siteA.ID) {
		t.Fatalf("TokenB list_sites leaked SiteA or missed SiteB: %s", listBText)
	}

	// 2. Own site operations succeed; cross-site operations fail closed
	_ = callToolOK(t, ctx, sessA, "get_site", map[string]any{"site_id": siteA.ID})
	_ = callToolOK(t, ctx, sessA, "export_site_share_links", map[string]any{"site_ids": []string{siteA.ID}})
	_ = callToolOK(t, ctx, sessA, "update_site", map[string]any{"site_id": siteA.ID, "name": "Site-Alpha-Renamed"})
	_ = callToolOK(t, ctx, sessA, "download_script", map[string]any{"site_id": siteA.ID, "profile": "jsp"})
	_ = callToolOK(t, ctx, sessA, "exec_command", map[string]any{"site_id": siteA.ID, "cmd": "id"})

	for _, crossCall := range []struct {
		tool string
		args map[string]any
	}{
		{"get_site", map[string]any{"site_id": siteB.ID}},
		{"export_site_share_links", map[string]any{"site_ids": []string{siteB.ID}}},
		{"update_site", map[string]any{"site_id": siteB.ID, "name": "Hijacked"}},
		{"download_script", map[string]any{"site_id": siteB.ID}},
		{"exec_command", map[string]any{"site_id": siteB.ID, "cmd": "id"}},
	} {
		assertToolErrorContains(t, ctx, sessA, crossCall.tool, crossCall.args, "access denied")
	}

	_ = callToolOK(t, ctx, sessB, "exec_command", map[string]any{"site_id": siteB.ID, "cmd": "id"})
	assertToolErrorContains(t, ctx, sessB, "exec_command", map[string]any{"site_id": siteA.ID, "cmd": "id"}, "access denied")

	// 3. activity_log.client_id attributes entries distinctly to tokenA.ID vs tokenB.ID
	entries, err := svc.ListActivityFiltered(ctx, store.ActivityFilter{Actor: "mcp", Limit: 100})
	if err != nil {
		t.Fatalf("ListActivityFiltered: %v", err)
	}
	var sawAllowA, sawDenyA, sawAllowB, sawDenyB bool
	for _, entry := range entries {
		if entry.ClientID == tokenA.ID && entry.Decision == "allow" && entry.TargetSiteID == siteA.ID {
			sawAllowA = true
		}
		if entry.ClientID == tokenA.ID && entry.Decision == "deny" && entry.TargetSiteID == siteB.ID {
			sawDenyA = true
		}
		if entry.ClientID == tokenB.ID && entry.Decision == "allow" && entry.TargetSiteID == siteB.ID {
			sawAllowB = true
		}
		if entry.ClientID == tokenB.ID && entry.Decision == "deny" && entry.TargetSiteID == siteA.ID {
			sawDenyB = true
		}
	}
	if !sawAllowA || !sawDenyA || !sawAllowB || !sawDenyB {
		t.Fatalf("missing distinct client_id attribution: allowA=%v denyA=%v allowB=%v denyB=%v", sawAllowA, sawDenyA, sawAllowB, sawDenyB)
	}
}

func TestWorkerTokenWithoutCredentialScopesNeverLeaksPSK(t *testing.T) {
	ctx := context.Background()
	svc := openTestApp(t)
	if _, err := svc.SetOpsecEnabled(ctx, app.AdminActor(), false); err != nil {
		t.Fatalf("SetOpsecEnabled(false): %v", err)
	}

	siteA, err := svc.CreateSite(ctx, app.CreateSiteInput{Name: "Worker-Target", Runtime: "java"})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	srvA := newMockExecAndFileServer(t, mustDecodePSK(t, siteA.PSKHex))
	if _, err := svc.UpdateSite(ctx, siteA.ID, app.UpdateSiteInput{Endpoint: &srvA.HTTPServer.URL}); err != nil {
		t.Fatalf("UpdateSite: %v", err)
	}

	// Prime resident Java capabilities as admin so transport control tools are eligible for projection.
	if _, err := svc.CheckConnection(ctx, app.AdminActor(), siteA.ID); err != nil {
		t.Fatalf("CheckConnection(admin): %v", err)
	}

	workerTok, err := svc.CreateMCPToken(ctx, app.CreateMCPTokenInput{
		Name:           "Blind Worker",
		GrantMode:      store.MCPGrantModeTokenDirect,
		SiteScope:      store.MCPSiteScopeSites,
		AllowedSiteIDs: []string{siteA.ID},
		ControlScopes:  []string{app.ScopeSiteConnect},
		PluginScopes:   []string{app.ScopeCmdExec},
	})
	if err != nil {
		t.Fatalf("CreateMCPToken(worker): %v", err)
	}

	mcpSrv := mcpserver.New(svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = mcpSrv.Stop(ctx) }()

	workerSess := connectMCP(t, st.URL, workerTok.Token)

	// 1. tools/list hides all site:read / site:manage / site:share / traffic:read / ungranted plugin tools
	listed, err := workerSess.ListTools(ctx, &mcp.ListToolsParams{})
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	toolNames := make([]string, 0, len(listed.Tools))
	for _, tool := range listed.Tools {
		toolNames = append(toolNames, tool.Name)
	}
	for _, hidden := range []string{
		"list_sites",
		"get_site",
		"create_site",
		"update_site",
		"export_site_share_links",
		"import_site_share_links",
		"download_script",
		"confirm_deployment",
		"list_traffic_profiles",
		"preview_traffic_profile",
		"list_snapshots",
		"get_snapshot",
		"mcp_subtoken_manage",
		"tunnel_proxy_manage",
		"reverse_tunnel_manage",
		"file_read",
		"collect_snapshot",
	} {
		if slices.Contains(toolNames, hidden) {
			t.Errorf("worker tools/list unexpectedly exposed %q (got %v)", hidden, toolNames)
		}
	}
	for _, visible := range []string{"connect_site", "check_connection", "upgrade_site_transport", "downgrade_site_transport", "exec_command"} {
		if !slices.Contains(toolNames, visible) {
			t.Errorf("worker tools/list omitted authorized tool %q (got %v)", visible, toolNames)
		}
	}

	// 2. Direct tools/call attempts on hidden credential tools fail closed with authorization_required
	for _, forbidden := range []struct {
		tool string
		args map[string]any
	}{
		{"list_sites", map[string]any{}},
		{"get_site", map[string]any{"site_id": siteA.ID}},
		{"export_site_share_links", map[string]any{"site_ids": []string{siteA.ID}}},
		{"download_script", map[string]any{"site_id": siteA.ID}},
		{"list_traffic_profiles", map[string]any{}},
		{"list_snapshots", map[string]any{"site_id": siteA.ID}},
	} {
		assertToolErrorContains(t, ctx, workerSess, forbidden.tool, forbidden.args, "authorization_required")
	}

	// 3. connect_site, upgrade_site_transport, downgrade_site_transport, and exec_command succeed WITHOUT leaking psk_hex!
	connectText := callToolOK(t, ctx, workerSess, "connect_site", map[string]any{"site_id": siteA.ID})
	if strings.Contains(strings.ToLower(connectText), strings.ToLower(siteA.PSKHex)) || strings.Contains(connectText, "psk_hex") {
		t.Fatalf("connect_site leaked psk_hex to worker without site:read: %s", connectText)
	}

	upgradeText := callToolOK(t, ctx, workerSess, "upgrade_site_transport", map[string]any{"site_id": siteA.ID})
	if strings.Contains(strings.ToLower(upgradeText), strings.ToLower(siteA.PSKHex)) || strings.Contains(upgradeText, `"site"`) || strings.Contains(upgradeText, "psk_hex") {
		t.Fatalf("upgrade_site_transport leaked site metadata / psk_hex to worker without site:read: %s", upgradeText)
	}

	downgradeText := callToolOK(t, ctx, workerSess, "downgrade_site_transport", map[string]any{"site_id": siteA.ID})
	if strings.Contains(strings.ToLower(downgradeText), strings.ToLower(siteA.PSKHex)) || strings.Contains(downgradeText, `"site"`) || strings.Contains(downgradeText, "psk_hex") {
		t.Fatalf("downgrade_site_transport leaked site metadata / psk_hex to worker without site:read: %s", downgradeText)
	}

	execText := callToolOK(t, ctx, workerSess, "exec_command", map[string]any{"site_id": siteA.ID, "cmd": "id"})
	if !strings.Contains(execText, "uid=1000(worker)") {
		t.Fatalf("exec_command unexpected output: %s", execText)
	}
}

func TestAutoBindCreatedSitesAndImportConflictBoundary(t *testing.T) {
	ctx := context.Background()
	svc := openTestApp(t)
	if _, err := svc.SetOpsecEnabled(ctx, app.AdminActor(), false); err != nil {
		t.Fatalf("SetOpsecEnabled(false): %v", err)
	}

	// Seed an existing site NOT owned by the orchestrator token to verify import update_existing cannot overwrite it.
	unownedTemplate, err := svc.CreateSite(ctx, app.CreateSiteInput{Name: "Unowned", Runtime: "java"})
	if err != nil {
		t.Fatalf("CreateSite(unowned): %v", err)
	}
	unownedSrv := newMockExecAndFileServer(t, mustDecodePSK(t, unownedTemplate.PSKHex))
	if _, err := svc.UpdateSite(ctx, unownedTemplate.ID, app.UpdateSiteInput{Endpoint: &unownedSrv.HTTPServer.URL}); err != nil {
		t.Fatalf("UpdateSite(unowned): %v", err)
	}
	unownedLinks, err := svc.BuildSiteShareLinks(ctx, app.CreateSiteShareLinksInput{SiteIDs: []string{unownedTemplate.ID}})
	if err != nil || len(unownedLinks) != 1 {
		t.Fatalf("BuildSiteShareLinks(unowned): %v", err)
	}

	// Prepare a share link for a brand-new site that does not exist in the workspace yet.
	seedForShare, err := svc.CreateSite(ctx, app.CreateSiteInput{Name: "Shared-Import-Target", Runtime: "java"})
	if err != nil {
		t.Fatalf("CreateSite(seed): %v", err)
	}
	shareSrv := newMockExecAndFileServer(t, mustDecodePSK(t, seedForShare.PSKHex))
	if _, err := svc.UpdateSite(ctx, seedForShare.ID, app.UpdateSiteInput{Endpoint: &shareSrv.HTTPServer.URL}); err != nil {
		t.Fatalf("UpdateSite(seed): %v", err)
	}
	shareLinks, err := svc.BuildSiteShareLinks(ctx, app.CreateSiteShareLinksInput{SiteIDs: []string{seedForShare.ID}})
	if err != nil || len(shareLinks) != 1 {
		t.Fatalf("BuildSiteShareLinks(seed): %v", err)
	}
	if err := svc.DeleteSite(ctx, seedForShare.ID); err != nil {
		t.Fatalf("DeleteSite(seed): %v", err)
	}

	autoTok, err := svc.CreateMCPToken(ctx, app.CreateMCPTokenInput{
		Name:                 "Onboarding Agent",
		GrantMode:            store.MCPGrantModeTokenDirect,
		SiteScope:            store.MCPSiteScopeSites,
		AllowedSiteIDs:       []string{},
		ControlScopes:        []string{app.ScopeSiteManage, app.ScopeSiteConnect, app.ScopeSiteRead},
		PluginScopes:         []string{app.ScopeCmdExec},
		AutoBindCreatedSites: true,
	})
	if err != nil {
		t.Fatalf("CreateMCPToken(auto): %v", err)
	}

	mcpSrv := mcpserver.New(svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = mcpSrv.Stop(ctx) }()

	sess := connectMCP(t, st.URL, autoTok.Token)

	// 1. Overwriting an existing inaccessible site via import_site_share_links(update_existing) MUST be rejected.
	assertToolErrorContains(t, ctx, sess, "import_site_share_links", map[string]any{
		"links":           []string{unownedLinks[0].ShareLink},
		"conflict_policy": "update_existing",
	}, "access denied")

	// 2. Importing a new share link auto-binds it and immediately allows exec_command without authorization_required.
	importText := callToolOK(t, ctx, sess, "import_site_share_links", map[string]any{
		"links": []string{shareLinks[0].ShareLink},
	})
	var imported struct {
		Created []struct {
			ID string `json:"id"`
		} `json:"created"`
	}
	if err := json.Unmarshal([]byte(importText), &imported); err != nil || len(imported.Created) != 1 {
		t.Fatalf("decode import_site_share_links: %v (%s)", err, importText)
	}
	importedSiteID := imported.Created[0].ID
	execImported := callToolOK(t, ctx, sess, "exec_command", map[string]any{"site_id": importedSiteID, "cmd": "id"})
	if !strings.Contains(execImported, "uid=1000(worker)") {
		t.Fatalf("exec_command on auto-bound imported site failed: %s", execImported)
	}

	// 3. Creating a site via create_site auto-binds it and immediately allows update_site + exec_command.
	createText := callToolOK(t, ctx, sess, "create_site", map[string]any{
		"name":    "Created-By-Agent",
		"runtime": "java",
	})
	var created struct {
		Site struct {
			ID     string `json:"id"`
			PSKHex string `json:"psk_hex"`
		} `json:"site"`
	}
	if err := json.Unmarshal([]byte(createText), &created); err != nil || created.Site.ID == "" {
		t.Fatalf("decode create_site: %v (%s)", err, createText)
	}
	createdSrv := newMockExecAndFileServer(t, mustDecodePSK(t, created.Site.PSKHex))
	_ = callToolOK(t, ctx, sess, "update_site", map[string]any{
		"site_id":  created.Site.ID,
		"endpoint": createdSrv.HTTPServer.URL,
	})
	execCreated := callToolOK(t, ctx, sess, "exec_command", map[string]any{"site_id": created.Site.ID, "cmd": "id"})
	if !strings.Contains(execCreated, "uid=1000(worker)") {
		t.Fatalf("exec_command on auto-bound created site failed: %s", execCreated)
	}
}

func TestDualLayerAllowedRootsDisjointFailsClosed(t *testing.T) {
	ctx := context.Background()
	svc := openTestApp(t)

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{Name: "Roots-Conjunction-Site", Runtime: "java"})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	srv := newMockExecAndFileServer(t, mustDecodePSK(t, site.PSKHex))
	if _, err := svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &srv.HTTPServer.URL}); err != nil {
		t.Fatalf("UpdateSite: %v", err)
	}

	// Site policy allows /app2, while token allows /app1 (disjoint!).
	if _, err := svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopeFileRead},
		AllowedRoots: []string{"/app2"},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission(disjoint): %v", err)
	}

	tok, err := svc.CreateMCPToken(ctx, app.CreateMCPTokenInput{
		Name:           "Scoped Roots Token",
		GrantMode:      store.MCPGrantModeSitePolicy,
		SiteScope:      store.MCPSiteScopeSites,
		AllowedSiteIDs: []string{site.ID},
		PluginScopes:   []string{app.ScopeFileRead},
		AllowedRoots:   []string{"/app1"},
	})
	if err != nil {
		t.Fatalf("CreateMCPToken: %v", err)
	}

	mcpSrv := mcpserver.New(svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = mcpSrv.Stop(ctx) }()

	sess := connectMCP(t, st.URL, tok.Token)

	// Disjoint roots MUST deny every path instead of degrading to empty unrestricted [].
	for _, p := range []string{"/app1/a.txt", "/app2/a.txt", "/etc/passwd"} {
		assertToolErrorContains(t, ctx, sess, "file_read", map[string]any{
			"site_id": site.ID,
			"path":    p,
		}, "overlap")
	}

	// Update site roots to overlap at /app1/sub -> only /app1/sub/* is permitted.
	if _, err := svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopeFileRead},
		AllowedRoots: []string{"/app1/sub", "/app2"},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission(overlap): %v", err)
	}
	okRead := callToolOK(t, ctx, sess, "file_read", map[string]any{
		"site_id": site.ID,
		"path":    "/app1/sub/readme.txt",
	})
	if !strings.Contains(okRead, "/app1/sub/readme.txt") {
		t.Fatalf("expected successful read under conjoined root /app1/sub, got %s", okRead)
	}
	assertToolErrorContains(t, ctx, sess, "file_read", map[string]any{
		"site_id": site.ID,
		"path":    "/app1/outside.txt",
	}, "permission_denied")
	assertToolErrorContains(t, ctx, sess, "file_read", map[string]any{
		"site_id": site.ID,
		"path":    "/app2/outside.txt",
	}, "permission_denied")
}

func TestMCPSubtokenManageAttenuationAndParentCascade(t *testing.T) {
	ctx := context.Background()
	svc := openTestApp(t)
	if _, err := svc.SetOpsecEnabled(ctx, app.AdminActor(), false); err != nil {
		t.Fatalf("SetOpsecEnabled(false): %v", err)
	}

	siteA, err := svc.CreateSite(ctx, app.CreateSiteInput{Name: "Subtoken-Site-A", Runtime: "java"})
	if err != nil {
		t.Fatalf("CreateSite(A): %v", err)
	}
	srvA := newMockExecAndFileServer(t, mustDecodePSK(t, siteA.PSKHex))
	if _, err := svc.UpdateSite(ctx, siteA.ID, app.UpdateSiteInput{Endpoint: &srvA.HTTPServer.URL}); err != nil {
		t.Fatalf("UpdateSite(A): %v", err)
	}
	siteB, err := svc.CreateSite(ctx, app.CreateSiteInput{Name: "Subtoken-Site-B", Runtime: "java"})
	if err != nil {
		t.Fatalf("CreateSite(B): %v", err)
	}

	parentExp := time.Now().UTC().Add(10 * time.Minute).Format(time.RFC3339)
	parentTok, err := svc.CreateMCPToken(ctx, app.CreateMCPTokenInput{
		Name:           "Orchestrator Parent",
		GrantMode:      store.MCPGrantModeTokenDirect,
		SiteScope:      store.MCPSiteScopeSites,
		AllowedSiteIDs: []string{siteA.ID},
		ControlScopes:  []string{app.ScopeSiteConnect, app.ScopeMCPTokenIssue},
		PluginScopes:   []string{app.ScopeCmdExec, app.ScopeFileRead},
		AllowedRoots:   []string{"/var/www"},
		ExpiresAt:      &parentExp,
	})
	if err != nil {
		t.Fatalf("CreateMCPToken(parent): %v", err)
	}

	mcpSrv := mcpserver.New(svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = mcpSrv.Stop(ctx) }()

	parentSess := connectMCP(t, st.URL, parentTok.Token)

	// 1. Escalation attempts fail closed
	for _, bad := range []struct {
		name string
		args map[string]any
		want string
	}{
		{
			name: "unowned_site",
			args: map[string]any{
				"action":           "create",
				"name":             "esc-site",
				"allowed_site_ids": []string{siteB.ID},
				"allowed_roots":    []string{"/var/www"},
			},
			want: "not accessible",
		},
		{
			name: "extra_control_scope_site_read",
			args: map[string]any{
				"action":           "create",
				"name":             "esc-ctrl",
				"allowed_site_ids": []string{siteA.ID},
				"control_scopes":   []string{app.ScopeSiteRead},
				"allowed_roots":    []string{"/var/www"},
			},
			want: "exceeds parent",
		},
		{
			name: "forbidden_token_issue_on_subtoken",
			args: map[string]any{
				"action":           "create",
				"name":             "esc-issue",
				"allowed_site_ids": []string{siteA.ID},
				"control_scopes":   []string{app.ScopeMCPTokenIssue},
				"allowed_roots":    []string{"/var/www"},
			},
			want: "cannot be granted",
		},
		{
			name: "extra_plugin_scope",
			args: map[string]any{
				"action":           "create",
				"name":             "esc-plug",
				"allowed_site_ids": []string{siteA.ID},
				"plugin_scopes":    []string{app.ScopeFileWrite},
				"allowed_roots":    []string{"/var/www"},
			},
			want: "exceeds parent",
		},
		{
			name: "omitted_roots_when_parent_restricted",
			args: map[string]any{
				"action":           "create",
				"name":             "esc-empty-roots",
				"allowed_site_ids": []string{siteA.ID},
				"plugin_scopes":    []string{app.ScopeFileRead},
			},
			want: "allowed_roots must be non-empty",
		},
		{
			name: "wider_roots_than_parent",
			args: map[string]any{
				"action":           "create",
				"name":             "esc-wide-roots",
				"allowed_site_ids": []string{siteA.ID},
				"plugin_scopes":    []string{app.ScopeFileRead},
				"allowed_roots":    []string{"/var"},
			},
			want: "escapes parent",
		},
	} {
		assertToolErrorContains(t, ctx, parentSess, "mcp_subtoken_manage", bad.args, bad.want)
	}

	// 2. Valid attenuated sub-token issuance (TTL 3600s capped to parent's 10m expiry)
	issueText := callToolOK(t, ctx, parentSess, "mcp_subtoken_manage", map[string]any{
		"action":           "create",
		"name":             "worker-1",
		"allowed_site_ids": []string{siteA.ID},
		"control_scopes":   []string{app.ScopeSiteConnect},
		"plugin_scopes":    []string{app.ScopeCmdExec, app.ScopeFileRead},
		"allowed_roots":    []string{"/var/www/sub"},
		"ttl_seconds":      3600,
	})
	var issued struct {
		Token    string `json:"token"`
		Subtoken struct {
			ID        string `json:"id"`
			ExpiresAt string `json:"expires_at"`
		} `json:"subtoken"`
	}
	if err := json.Unmarshal([]byte(issueText), &issued); err != nil || !strings.HasPrefix(issued.Token, "noone_sub_") {
		t.Fatalf("decode mcp_subtoken_manage(create): %v (%s)", err, issueText)
	}
	if issued.Subtoken.ExpiresAt != parentExp {
		t.Fatalf("subtoken expires_at = %q, want capped to parent %q", issued.Subtoken.ExpiresAt, parentExp)
	}

	// 3. Worker sub-token executes within attenuated scope/roots and cannot issue depth-2 sub-tokens
	childSess := connectMCP(t, st.URL, issued.Token)
	_ = callToolOK(t, ctx, childSess, "exec_command", map[string]any{"site_id": siteA.ID, "cmd": "id"})
	_ = callToolOK(t, ctx, childSess, "file_read", map[string]any{"site_id": siteA.ID, "path": "/var/www/sub/ok.txt"})
	assertToolErrorContains(t, ctx, childSess, "file_read", map[string]any{"site_id": siteA.ID, "path": "/var/www/outside.txt"}, "permission_denied")
	assertToolErrorContains(t, ctx, childSess, "mcp_subtoken_manage", map[string]any{"action": "list"}, "authorization_required")

	// 4. Disabling parent immediately invalidates child sub-token at HTTP transport auth layer
	disabled := store.MCPTokenStatusDisabled
	if _, err := svc.UpdateMCPToken(ctx, parentTok.ID, app.UpdateMCPTokenInput{Status: &disabled}); err != nil {
		t.Fatalf("UpdateMCPToken(disable parent): %v", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, st.URL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+issued.Token)
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("Do child request after parent disable: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("child status after parent disable = %d, want 401", resp.StatusCode)
	}
}
