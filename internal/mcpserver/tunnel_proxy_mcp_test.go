package mcpserver_test

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"noone/internal/app"
	"noone/internal/comm/sessiontest"
	"noone/internal/mcpserver"
	"noone/internal/opsec"
	"noone/internal/store"
)

func createTunnelCapableMCPSite(t *testing.T, svc *app.Service, name string) *store.Site {
	t.Helper()
	ctx := context.Background()
	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:    name,
		Runtime: "java",
	})
	if err != nil {
		t.Fatalf("CreateSite(%s): %v", name, err)
	}
	srv := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
		PSK:             mustDecodePSK(t, site.PSKHex),
		EnableWebSocket: true,
		EnableTunnel:    true,
		StreamStaged:    true,
		RuntimeLanguage: "java",
		RuntimeVersion:  "17.0.10",
		RuntimeOS:       "Linux",
		RuntimeArch:     "x86_64",
	})
	t.Cleanup(srv.HTTPServer.Close)
	if _, err := svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &srv.HTTPServer.URL}); err != nil {
		t.Fatalf("UpdateSite(%s): %v", name, err)
	}
	return site
}

func startLocalHTTPProbeTarget(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen http probe target: %v", err)
	}
	httpSrv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Proxy-Authorization") != "" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, "leaked_proxy_authorization")
				return
			}
			_, _ = io.WriteString(w, "mcp-tunnel-proxy-ok:"+r.URL.Path)
		}),
	}
	go func() { _ = httpSrv.Serve(ln) }()
	t.Cleanup(func() { _ = httpSrv.Close() })
	return "http://" + ln.Addr().String() + "/health"
}

type mcpTunnelProxyPayload struct {
	Proxy          app.TunnelProxyView `json:"proxy"`
	OpsecOperation string              `json:"opsec_operation"`
	OpsecWarning   string              `json:"opsec_warning"`
}

type mcpTunnelProxyListPayload struct {
	Proxies        []app.TunnelProxyView `json:"proxies"`
	OpsecOperation string                `json:"opsec_operation"`
	OpsecWarning   string                `json:"opsec_warning"`
}

func TestTunnelProxyManageLifecyclePlaintextAuthAndOpsec(t *testing.T) {
	ctx := context.Background()
	svc := openTestApp(t)
	issued, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}

	siteA := createTunnelCapableMCPSite(t, svc, "Tunnel-Outlet-A")
	siteUnauthorized := createTunnelCapableMCPSite(t, svc, "Tunnel-Outlet-Unauth")

	// Authorize siteA under default site_policy grant mode; leave siteUnauthorized without permission.
	if _, err := svc.SetMCPSitePermission(ctx, siteA.ID, app.MCPSitePermissionInput{
		Scopes: []string{app.ScopeDiagRead},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission(siteA): %v", err)
	}

	if _, err := svc.SetOpsecEnabled(ctx, app.AdminActor(), true); err != nil {
		t.Fatalf("SetOpsecEnabled(true): %v", err)
	}

	mcpSrv := mcpserver.New(svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("mcpSrv.Start: %v", err)
	}
	defer func() { _ = mcpSrv.Stop(ctx) }()

	sess := connectMCP(t, st.URL, issued.Token)

	// Verify OPSEC tool description prefix on tools/list.
	listedTools, err := sess.ListTools(ctx, &mcp.ListToolsParams{})
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	var sawToolDesc bool
	for _, tool := range listedTools.Tools {
		if tool.Name == "tunnel_proxy_manage" {
			sawToolDesc = true
			if !strings.HasPrefix(tool.Description, "[NO OPSEC] ") {
				t.Fatalf("expected [NO OPSEC] prefix on tunnel_proxy_manage description, got %q", tool.Description)
			}
		}
	}
	if !sawToolDesc {
		t.Fatal("tunnel_proxy_manage missing from ListTools")
	}

	// 1. create with default auto_start (true), default listen_port (0), and generate_auth: true
	createText := callToolOK(t, ctx, sess, "tunnel_proxy_manage", map[string]any{
		"action":         "create",
		"name":           "MCP-Auto-Proxy",
		"outlet_site_id": siteA.ID,
		"generate_auth":  true,
	})
	var created mcpTunnelProxyPayload
	if err := json.Unmarshal([]byte(createText), &created); err != nil {
		t.Fatalf("decode create response: %v (%s)", err, createText)
	}
	p := created.Proxy
	if p.ID == "" || !p.Running || !p.AutoStart || p.ListenPort != 0 || p.BoundPort <= 0 {
		t.Fatalf("expected running auto-started ephemeral proxy, got %+v", p)
	}
	if !strings.HasPrefix(p.ProxyUsername, "noone_") || len(p.ProxyPassword) != 32 {
		t.Fatalf("expected plaintext generated credentials, got user=%q pass=%q", p.ProxyUsername, p.ProxyPassword)
	}
	wantSOCKS := "socks5h://" + p.ProxyUsername + ":" + p.ProxyPassword + "@" + p.ListenAddr
	wantHTTP := "http://" + p.ProxyUsername + ":" + p.ProxyPassword + "@" + p.ListenAddr
	if p.SOCKS5URL != wantSOCKS || p.HTTPProxyURL != wantHTTP {
		t.Fatalf("unexpected proxy URLs: socks5=%q (want %q), http=%q (want %q)", p.SOCKS5URL, wantSOCKS, p.HTTPProxyURL, wantHTTP)
	}
	if created.OpsecOperation != opsec.OperationTunnelProxyManage || !strings.HasPrefix(created.OpsecWarning, "NO OPSEC: ") {
		t.Fatalf("create missing OPSEC annotation: op=%q warn=%q", created.OpsecOperation, created.OpsecWarning)
	}

	// Verify real HTTP traffic forwards end-to-end through the returned plaintext http_proxy_url!
	targetURL := startLocalHTTPProbeTarget(t)
	parsedProxyURL, err := url.Parse(p.HTTPProxyURL)
	if err != nil {
		t.Fatalf("parse HTTPProxyURL %q: %v", p.HTTPProxyURL, err)
	}
	proxyClient := &http.Client{
		Timeout:   8 * time.Second,
		Transport: &http.Transport{Proxy: http.ProxyURL(parsedProxyURL)},
	}
	defer proxyClient.CloseIdleConnections()
	httpResp, err := proxyClient.Get(targetURL)
	if err != nil {
		t.Fatalf("GET via tunnel_proxy_manage HTTPProxyURL: %v", err)
	}
	bodyBytes, _ := io.ReadAll(httpResp.Body)
	_ = httpResp.Body.Close()
	if httpResp.StatusCode != http.StatusOK || string(bodyBytes) != "mcp-tunnel-proxy-ok:/health" {
		t.Fatalf("unexpected forwarded HTTP response: status=%d body=%q", httpResp.StatusCode, string(bodyBytes))
	}

	// 2. list has NO OPSEC warning and returns full plaintext credentials
	listText := callToolOK(t, ctx, sess, "tunnel_proxy_manage", map[string]any{"action": "list"})
	if strings.Contains(listText, "opsec_warning") || strings.Contains(listText, "opsec_operation") {
		t.Fatalf("list unexpectedly emitted OPSEC annotation: %s", listText)
	}
	var listed mcpTunnelProxyListPayload
	if err := json.Unmarshal([]byte(listText), &listed); err != nil || len(listed.Proxies) != 1 {
		t.Fatalf("decode list response: %v (%s)", err, listText)
	}
	if listed.Proxies[0].ProxyPassword != p.ProxyPassword || listed.Proxies[0].SOCKS5URL != wantSOCKS {
		t.Fatalf("list did not preserve plaintext credentials/URLs: %+v", listed.Proxies[0])
	}

	// 3. update preserves omitted fields & credentials, and denies switching outlet to unauthorized site
	assertToolErrorContains(t, ctx, sess, "tunnel_proxy_manage", map[string]any{
		"action":         "update",
		"id":             p.ID,
		"outlet_site_id": siteUnauthorized.ID,
	}, "mcp_proxy_site_unauthorized")

	updateText := callToolOK(t, ctx, sess, "tunnel_proxy_manage", map[string]any{
		"action":                 "update",
		"id":                     p.ID,
		"name":                   "MCP-Auto-Proxy-Renamed",
		"max_concurrent_streams": 48,
	})
	var updated mcpTunnelProxyPayload
	if err := json.Unmarshal([]byte(updateText), &updated); err != nil {
		t.Fatalf("decode update response: %v (%s)", err, updateText)
	}
	if updated.Proxy.Name != "MCP-Auto-Proxy-Renamed" ||
		updated.Proxy.MaxConcurrentStreams != 48 ||
		updated.Proxy.ProxyUsername != p.ProxyUsername ||
		updated.Proxy.ProxyPassword != p.ProxyPassword ||
		!updated.Proxy.Running {
		t.Fatalf("unexpected updated proxy: %+v", updated.Proxy)
	}
	if updated.OpsecOperation != opsec.OperationTunnelProxyManage {
		t.Fatalf("update missing OPSEC operation: %s", updateText)
	}

	// 4. stop -> start -> delete
	stopText := callToolOK(t, ctx, sess, "tunnel_proxy_manage", map[string]any{
		"action": "stop",
		"id":     p.ID,
	})
	var stopped mcpTunnelProxyPayload
	if err := json.Unmarshal([]byte(stopText), &stopped); err != nil || stopped.Proxy.Running {
		t.Fatalf("expected stopped proxy, err=%v text=%s", err, stopText)
	}
	if stopped.OpsecOperation != opsec.OperationTunnelProxyManage {
		t.Fatalf("stop missing OPSEC operation: %s", stopText)
	}

	startText := callToolOK(t, ctx, sess, "tunnel_proxy_manage", map[string]any{
		"action": "start",
		"id":     p.ID,
	})
	var started mcpTunnelProxyPayload
	if err := json.Unmarshal([]byte(startText), &started); err != nil || !started.Proxy.Running || started.Proxy.BoundPort <= 0 {
		t.Fatalf("expected restarted proxy, err=%v text=%s", err, startText)
	}
	if started.OpsecOperation != opsec.OperationTunnelProxyManage {
		t.Fatalf("start missing OPSEC operation: %s", startText)
	}

	deleteText := callToolOK(t, ctx, sess, "tunnel_proxy_manage", map[string]any{
		"action": "delete",
		"id":     p.ID,
	})
	if !strings.Contains(deleteText, `"deleted":true`) || !strings.Contains(deleteText, opsec.OperationTunnelProxyManage) {
		t.Fatalf("unexpected delete response: %s", deleteText)
	}

	afterList := callToolOK(t, ctx, sess, "tunnel_proxy_manage", map[string]any{"action": "list"})
	if strings.Contains(afterList, p.ID) {
		t.Fatalf("deleted proxy %s still present in list: %s", p.ID, afterList)
	}
}

func TestTunnelProxyManageAuthBoundariesSubtokenIsolationAndTokenCleanup(t *testing.T) {
	ctx := context.Background()
	svc := openTestApp(t)
	if _, err := svc.SetOpsecEnabled(ctx, app.AdminActor(), false); err != nil {
		t.Fatalf("SetOpsecEnabled(false): %v", err)
	}

	siteA := createTunnelCapableMCPSite(t, svc, "Iso-Site-A")
	siteB := createTunnelCapableMCPSite(t, svc, "Iso-Site-B")

	// Seed an admin-created proxy on siteB to verify siteA-scoped tokens never see or touch it.
	proxyOnB, err := svc.CreateTunnelProxy(ctx, app.AdminActor(), app.TunnelProxyInput{
		Name:         "Admin-SiteB-Proxy",
		OutletSiteID: siteB.ID,
		ListenHost:   "127.0.0.1",
		ListenPort:   0,
		AutoStart:    true,
	})
	if err != nil {
		t.Fatalf("CreateTunnelProxy(siteB): %v", err)
	}

	// Token without tunnel:manage scope -> denied.
	noTunnelScopeTok, err := svc.CreateMCPToken(ctx, app.CreateMCPTokenInput{
		Name:           "No Tunnel Scope",
		GrantMode:      store.MCPGrantModeTokenDirect,
		SiteScope:      store.MCPSiteScopeSites,
		AllowedSiteIDs: []string{siteA.ID},
		ControlScopes:  []string{app.ScopeSiteRead, app.ScopeSiteConnect},
		PluginScopes:   []string{app.ScopeDiagRead},
	})
	if err != nil {
		t.Fatalf("CreateMCPToken(noTunnelScope): %v", err)
	}

	// Orchestrator parent token scoped ONLY to siteA, with tunnel:manage and mcp:token_issue.
	orchestratorTok, err := svc.CreateMCPToken(ctx, app.CreateMCPTokenInput{
		Name:           "SiteA Orchestrator",
		GrantMode:      store.MCPGrantModeTokenDirect,
		SiteScope:      store.MCPSiteScopeSites,
		AllowedSiteIDs: []string{siteA.ID},
		ControlScopes:  []string{app.ScopeTunnelManage, app.ScopeMCPTokenIssue, app.ScopeSiteConnect},
		PluginScopes:   []string{app.ScopeDiagRead},
	})
	if err != nil {
		t.Fatalf("CreateMCPToken(orchestrator): %v", err)
	}

	mcpSrv := mcpserver.New(svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("mcpSrv.Start: %v", err)
	}
	defer func() { _ = mcpSrv.Stop(ctx) }()

	// 1. Token without tunnel:manage is denied and audited.
	noScopeSess := connectMCP(t, st.URL, noTunnelScopeTok.Token)
	noScopeTools, err := noScopeSess.ListTools(ctx, &mcp.ListToolsParams{})
	if err != nil {
		t.Fatalf("ListTools(noScope): %v", err)
	}
	for _, tool := range noScopeTools.Tools {
		if tool.Name == "tunnel_proxy_manage" {
			t.Fatal("tunnel_proxy_manage must be hidden from token without tunnel:manage")
		}
	}
	assertToolErrorContains(t, ctx, noScopeSess, "tunnel_proxy_manage", map[string]any{"action": "list"}, "authorization_required")

	// 2. Orchestrator scoped to siteA cannot see, create, or mutate proxies on siteB.
	orchSess := connectMCP(t, st.URL, orchestratorTok.Token)
	orchListText := callToolOK(t, ctx, orchSess, "tunnel_proxy_manage", map[string]any{"action": "list"})
	if strings.Contains(orchListText, proxyOnB.ID) {
		t.Fatalf("siteA-scoped token saw siteB proxy %s: %s", proxyOnB.ID, orchListText)
	}
	for _, crossSiteArgs := range []map[string]any{
		{"action": "create", "name": "CrossCreate", "outlet_site_id": siteB.ID},
		{"action": "stop", "id": proxyOnB.ID},
		{"action": "start", "id": proxyOnB.ID},
		{"action": "update", "id": proxyOnB.ID, "name": "CrossHijack"},
		{"action": "delete", "id": proxyOnB.ID},
	} {
		beforeDeny, countErr := svc.CountActivityFiltered(ctx, store.ActivityFilter{Action: "mcp.tunnel_proxy_manage", Decision: "deny"})
		if countErr != nil {
			t.Fatalf("CountActivityFiltered before: %v", countErr)
		}
		assertToolErrorContains(t, ctx, orchSess, "tunnel_proxy_manage", crossSiteArgs, "access denied")
		afterDeny, countErr := svc.CountActivityFiltered(ctx, store.ActivityFilter{Action: "mcp.tunnel_proxy_manage", Decision: "deny"})
		if countErr != nil {
			t.Fatalf("CountActivityFiltered after: %v", countErr)
		}
		if afterDeny != beforeDeny+1 {
			t.Fatalf("expected mcp.tunnel_proxy_manage deny audit increment for %v, got %d -> %d", crossSiteArgs, beforeDeny, afterDeny)
		}
	}

	// 3. Issue two sibling worker sub-tokens (subA and subB) under orchestratorTok.
	issueSub := func(name string) (tokenSecret, tokenID string) {
		raw := callToolOK(t, ctx, orchSess, "mcp_subtoken_manage", map[string]any{
			"action":           "create",
			"name":             name,
			"allowed_site_ids": []string{siteA.ID},
			"control_scopes":   []string{app.ScopeTunnelManage},
			"plugin_scopes":    []string{app.ScopeDiagRead},
			"ttl_seconds":      600,
		})
		var res struct {
			Token    string `json:"token"`
			Subtoken struct {
				ID string `json:"id"`
			} `json:"subtoken"`
		}
		if err := json.Unmarshal([]byte(raw), &res); err != nil || res.Token == "" || res.Subtoken.ID == "" {
			t.Fatalf("decode subtoken %s: %v (%s)", name, err, raw)
		}
		return res.Token, res.Subtoken.ID
	}

	subASecret, subAID := issueSub("worker-sub-a")
	subBSecret, subBID := issueSub("worker-sub-b")

	subASess := connectMCP(t, st.URL, subASecret)
	subBSess := connectMCP(t, st.URL, subBSecret)

	var createdA, createdB mcpTunnelProxyPayload
	if err := json.Unmarshal([]byte(callToolOK(t, ctx, subASess, "tunnel_proxy_manage", map[string]any{
		"action":         "create",
		"name":           "SubA-Proxy",
		"outlet_site_id": siteA.ID,
		"generate_auth":  true,
	})), &createdA); err != nil {
		t.Fatalf("decode SubA-Proxy: %v", err)
	}
	if err := json.Unmarshal([]byte(callToolOK(t, ctx, subBSess, "tunnel_proxy_manage", map[string]any{
		"action":         "create",
		"name":           "SubB-Proxy",
		"outlet_site_id": siteA.ID,
		"generate_auth":  true,
	})), &createdB); err != nil {
		t.Fatalf("decode SubB-Proxy: %v", err)
	}

	if createdA.Proxy.OwnerTokenID != subAID || !createdA.Proxy.Running || createdA.Proxy.BoundPort <= 0 {
		t.Fatalf("unexpected SubA-Proxy: %+v (want owner %s)", createdA.Proxy, subAID)
	}
	if createdB.Proxy.OwnerTokenID != subBID || !createdB.Proxy.Running || createdB.Proxy.BoundPort <= 0 {
		t.Fatalf("unexpected SubB-Proxy: %+v (want owner %s)", createdB.Proxy, subBID)
	}

	// Sub-token A CANNOT update, stop, start, or delete Sub-token B's proxy!
	for _, peerMutate := range []map[string]any{
		{"action": "update", "id": createdB.Proxy.ID, "name": "Hijacked-By-SubA"},
		{"action": "stop", "id": createdB.Proxy.ID},
		{"action": "delete", "id": createdB.Proxy.ID},
	} {
		assertToolErrorContains(t, ctx, subASess, "tunnel_proxy_manage", peerMutate, "access denied")
	}

	// Sub-token A CAN update its own proxy.
	_ = callToolOK(t, ctx, subASess, "tunnel_proxy_manage", map[string]any{
		"action": "update",
		"id":     createdA.Proxy.ID,
		"name":   "SubA-Proxy-SelfUpdated",
	})

	// 4. Revoking sub-token A via mcp_subtoken_manage automatically stops and deletes SubA-Proxy!
	portAAddr := createdA.Proxy.ListenAddr
	_ = callToolOK(t, ctx, orchSess, "mcp_subtoken_manage", map[string]any{
		"action":   "revoke",
		"token_id": subAID,
	})
	if _, err := svc.GetTunnelProxy(ctx, createdA.Proxy.ID); err == nil {
		t.Fatalf("expected SubA-Proxy %s to be deleted upon sub-token A revocation", createdA.Proxy.ID)
	}
	if c, dialErr := net.DialTimeout("tcp", portAAddr, 300*time.Millisecond); dialErr == nil {
		_ = c.Close()
		t.Fatalf("expected SubA-Proxy listener %s to be closed after sub-token revocation", portAAddr)
	}

	// 5. Disabling parent orchestrator token cascades and automatically stops & deletes active child SubB-Proxy!
	portBAddr := createdB.Proxy.ListenAddr
	disabled := store.MCPTokenStatusDisabled
	if _, err := svc.UpdateMCPToken(ctx, orchestratorTok.ID, app.UpdateMCPTokenInput{Status: &disabled}); err != nil {
		t.Fatalf("disable orchestrator parent token: %v", err)
	}
	if _, err := svc.GetTunnelProxy(ctx, createdB.Proxy.ID); err == nil {
		t.Fatalf("expected child SubB-Proxy %s to be deleted when parent orchestrator token was disabled", createdB.Proxy.ID)
	}
	if c, dialErr := net.DialTimeout("tcp", portBAddr, 300*time.Millisecond); dialErr == nil {
		_ = c.Close()
		t.Fatalf("expected SubB-Proxy listener %s to be closed after parent disable", portBAddr)
	}

	// Re-enable orchestrator, issue subC, create proxyC, then REVOKE parent orchestrator -> also cleans up child proxyC!
	active := store.MCPTokenStatusActive
	if _, err := svc.UpdateMCPToken(ctx, orchestratorTok.ID, app.UpdateMCPTokenInput{Status: &active}); err != nil {
		t.Fatalf("re-enable orchestrator parent token: %v", err)
	}
	orchSess2 := connectMCP(t, st.URL, orchestratorTok.Token)
	subCRaw := callToolOK(t, ctx, orchSess2, "mcp_subtoken_manage", map[string]any{
		"action":           "create",
		"name":             "worker-sub-c",
		"allowed_site_ids": []string{siteA.ID},
		"control_scopes":   []string{app.ScopeTunnelManage},
		"plugin_scopes":    []string{app.ScopeDiagRead},
		"ttl_seconds":      600,
	})
	var issuedC struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal([]byte(subCRaw), &issuedC)
	subCSess := connectMCP(t, st.URL, issuedC.Token)
	var createdC mcpTunnelProxyPayload
	if err := json.Unmarshal([]byte(callToolOK(t, ctx, subCSess, "tunnel_proxy_manage", map[string]any{
		"action":         "create",
		"name":           "SubC-Proxy",
		"outlet_site_id": siteA.ID,
	})), &createdC); err != nil {
		t.Fatalf("decode SubC-Proxy: %v", err)
	}
	portCAddr := createdC.Proxy.ListenAddr
	if err := svc.RevokeMCPToken(ctx, orchestratorTok.ID); err != nil {
		t.Fatalf("RevokeMCPToken(orchestrator): %v", err)
	}
	if _, err := svc.GetTunnelProxy(ctx, createdC.Proxy.ID); err == nil {
		t.Fatalf("expected child SubC-Proxy %s to be deleted when parent orchestrator token was revoked", createdC.Proxy.ID)
	}
	if c, dialErr := net.DialTimeout("tcp", portCAddr, 300*time.Millisecond); dialErr == nil {
		_ = c.Close()
		t.Fatalf("expected SubC-Proxy listener %s to be closed after parent revocation", portCAddr)
	}

	// 6. Lazy expiry cleanup in AuthenticateMCPPrincipal: expired token attempting auth triggers proxy cleanup!
	shortExp := time.Now().UTC().Add(2 * time.Second).Format(time.RFC3339)
	expiringTok, err := svc.CreateMCPToken(ctx, app.CreateMCPTokenInput{
		Name:           "Short-Lived Token",
		GrantMode:      store.MCPGrantModeTokenDirect,
		SiteScope:      store.MCPSiteScopeSites,
		AllowedSiteIDs: []string{siteA.ID},
		ControlScopes:  []string{app.ScopeTunnelManage},
		PluginScopes:   []string{app.ScopeDiagRead},
		ExpiresAt:      &shortExp,
	})
	if err != nil {
		t.Fatalf("CreateMCPToken(expiring): %v", err)
	}
	expSess := connectMCP(t, st.URL, expiringTok.Token)
	var expCreated mcpTunnelProxyPayload
	if err := json.Unmarshal([]byte(callToolOK(t, ctx, expSess, "tunnel_proxy_manage", map[string]any{
		"action":         "create",
		"name":           "Expiring-Proxy",
		"outlet_site_id": siteA.ID,
	})), &expCreated); err != nil {
		t.Fatalf("decode Expiring-Proxy: %v", err)
	}
	expPortAddr := expCreated.Proxy.ListenAddr

	// Backdate expiry in store via past RFC3339 timestamp or wait past 2s window.
	time.Sleep(2200 * time.Millisecond)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, st.URL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`))
	if err != nil {
		t.Fatalf("NewRequest(expired): %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+expiringTok.Token)
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("Do(expired): %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expired token HTTP status = %d, want 401", resp.StatusCode)
	}
	if _, err := svc.GetTunnelProxy(ctx, expCreated.Proxy.ID); err == nil {
		t.Fatalf("expected Expiring-Proxy %s to be lazily cleaned up on expired token auth", expCreated.Proxy.ID)
	}
	if c, dialErr := net.DialTimeout("tcp", expPortAddr, 300*time.Millisecond); dialErr == nil {
		_ = c.Close()
		t.Fatalf("expected Expiring-Proxy listener %s to be closed after lazy expiry cleanup", expPortAddr)
	}

	// Admin-created proxy on siteB must remain completely untouched throughout!
	remaining, err := svc.ListTunnelProxies(ctx)
	if err != nil {
		t.Fatalf("ListTunnelProxies: %v", err)
	}
	remainingIDs := make([]string, 0, len(remaining))
	for _, item := range remaining {
		remainingIDs = append(remainingIDs, item.ID)
	}
	if !slices.Contains(remainingIDs, proxyOnB.ID) {
		t.Fatalf("admin proxy on siteB (%s) should remain intact, got %v", proxyOnB.ID, remainingIDs)
	}
}
