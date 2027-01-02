package mcpserver_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"noone/internal/mcpserver"
	"noone/internal/store"
)

func TestMCPContainerHostsAllowlistLiveReloadAndNonLoopbackGuardrails(t *testing.T) {
	ctx := context.Background()
	svc := openTestApp(t)
	mcpSrv := mcpserver.New(svc)

	// 1. Non-loopback bind without allow_non_loopback_bind is refused.
	if _, err := mcpSrv.Start("0.0.0.0:0"); err == nil || !strings.Contains(err.Error(), "refusing to bind MCP server to non-loopback host") {
		_ = mcpSrv.Stop(ctx)
		t.Fatalf("expected non-loopback bind refusal, got err=%v", err)
	}

	// 2. Non-loopback wildcard bind without allow_container_hosts or allowed_hosts is refused.
	mcpSrv.SetNetworkSettings(store.MCPNetworkSettings{
		ListenAddr:           "0.0.0.0:0",
		AutoStart:            true,
		AllowNonLoopbackBind: true,
	})
	if _, err := mcpSrv.Start("0.0.0.0:0"); err == nil {
		_ = mcpSrv.Stop(ctx)
		t.Fatal("expected wildcard non-loopback bind without allowlist to fail")
	}

	// 3. Non-loopback bind without active MCP token is refused.
	if _, err := svc.UpdateMCPNetworkSettings(ctx, store.MCPNetworkSettings{
		ListenAddr:           "0.0.0.0:0",
		AutoStart:            true,
		AllowContainerHosts:  true,
		AllowNonLoopbackBind: true,
	}); err != nil {
		t.Fatalf("UpdateMCPNetworkSettings: %v", err)
	}
	if _, err := mcpSrv.Start("0.0.0.0:0"); err == nil || !strings.Contains(err.Error(), "without an active MCP token") {
		_ = mcpSrv.Stop(ctx)
		t.Fatalf("expected refusal without active MCP token, got err=%v", err)
	}

	// Generate token, then disable it -> still refused!
	issued, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}
	if _, err := svc.SetMCPKeyStatus(ctx, "disabled"); err != nil {
		t.Fatalf("SetMCPKeyStatus(disabled): %v", err)
	}
	if _, err := mcpSrv.Start("0.0.0.0:0"); err == nil || !strings.Contains(err.Error(), "without an active MCP token") {
		_ = mcpSrv.Stop(ctx)
		t.Fatalf("expected refusal with disabled MCP token, got err=%v", err)
	}

	// Re-enable token -> non-loopback bind succeeds!
	if _, err := svc.SetMCPKeyStatus(ctx, "active"); err != nil {
		t.Fatalf("SetMCPKeyStatus(active): %v", err)
	}
	stWild, err := mcpSrv.Start("0.0.0.0:0")
	if err != nil {
		t.Fatalf("Start(0.0.0.0:0) with active token & container hosts: %v", err)
	}
	if !stWild.Running || !stWild.NetworkSettings.AllowContainerHosts {
		t.Fatalf("unexpected running status: %+v", stWild)
	}
	if err := mcpSrv.Stop(ctx); err != nil {
		t.Fatalf("Stop wildcard server: %v", err)
	}

	// 4. Start on 127.0.0.1:0 with default loopback-only settings, and verify live dynamic reload of Host & Origin policies!
	if _, err := svc.UpdateMCPNetworkSettings(ctx, store.DefaultMCPNetworkSettings()); err != nil {
		t.Fatalf("reset network settings: %v", err)
	}
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("Start(127.0.0.1:0): %v", err)
	}
	defer func() { _ = mcpSrv.Stop(ctx) }()

	httpCli := &http.Client{
		Timeout:   5 * time.Second,
		Transport: &http.Transport{DisableKeepAlives: true},
	}
	listBody := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`

	sendReq := func(hostHdr, originHdr string) int {
		t.Helper()
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, st.URL, strings.NewReader(listBody))
		if reqErr != nil {
			t.Fatalf("NewRequest: %v", reqErr)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Authorization", "Bearer "+issued.Token)
		if hostHdr != "" {
			req.Host = hostHdr
		}
		if originHdr != "" {
			req.Header.Set("Origin", originHdr)
		}
		resp, doErr := httpCli.Do(req)
		if doErr != nil {
			t.Fatalf("Do(host=%q origin=%q): %v", hostHdr, originHdr, doErr)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}

	// Default: container hosts and custom origins are denied (403)
	for _, h := range []string{"host.docker.internal:18765", "host.containers.internal:18765", "bridge.dev.local:18765"} {
		if code := sendReq(h, ""); code != http.StatusForbidden {
			t.Fatalf("default Host=%q status = %d, want 403", h, code)
		}
	}
	for _, o := range []string{"http://host.docker.internal:3000", "https://host.containers.internal", "https://console.dev.local:8443"} {
		if code := sendReq("", o); code != http.StatusForbidden {
			t.Fatalf("default Origin=%q status = %d, want 403", o, code)
		}
	}

	// Live toggle allow_container_hosts=true WITHOUT restarting mcpSrv -> takes effect immediately!
	if _, err := svc.UpdateMCPNetworkSettings(ctx, store.MCPNetworkSettings{
		ListenAddr:          "127.0.0.1:18765",
		AutoStart:           true,
		AllowContainerHosts: true,
	}); err != nil {
		t.Fatalf("enable AllowContainerHosts: %v", err)
	}
	for _, h := range []string{"host.docker.internal:18765", "HOST.DOCKER.INTERNAL", "host.containers.internal:18765"} {
		if code := sendReq(h, ""); code != http.StatusOK {
			t.Fatalf("container Host=%q status = %d, want 200", h, code)
		}
	}
	for _, o := range []string{"http://host.docker.internal:3000", "https://host.containers.internal"} {
		if code := sendReq("host.docker.internal:18765", o); code != http.StatusOK {
			t.Fatalf("container Origin=%q status = %d, want 200", o, code)
		}
	}
	// Unlisted host/origin still rejected!
	if code := sendReq("bridge.dev.local:18765", ""); code != http.StatusForbidden {
		t.Fatalf("unlisted Host status = %d, want 403", code)
	}

	// Live toggle custom AllowedHosts + AllowedOrigins and turn AllowContainerHosts=false
	if _, err := svc.UpdateMCPNetworkSettings(ctx, store.MCPNetworkSettings{
		ListenAddr:          "127.0.0.1:18765",
		AutoStart:           true,
		AllowContainerHosts: false,
		AllowedHosts:        []string{"bridge.dev.local", "[fd00::10]"},
		AllowedOrigins:      []string{"https://console.dev.local:8443"},
	}); err != nil {
		t.Fatalf("set AllowedHosts/AllowedOrigins: %v", err)
	}
	if code := sendReq("host.docker.internal:18765", ""); code != http.StatusForbidden {
		t.Fatalf("container host after disable status = %d, want 403", code)
	}
	if code := sendReq("BRIDGE.DEV.LOCAL:18765", "https://CONSOLE.DEV.LOCAL:8443"); code != http.StatusOK {
		t.Fatalf("allowed custom host+origin status = %d, want 200", code)
	}
	if code := sendReq("[fd00:0::10]:18765", ""); code != http.StatusOK {
		t.Fatalf("allowed IPv6 host status = %d, want 200", code)
	}

	// 5. Verify specific non-unspecified boundHost matching in Handler() when AllowNonLoopbackBind=true
	specificSrv := mcpserver.New(nil)
	specificSrv.SetConfiguredAddr("172.17.0.1:18765")
	specificSrv.SetNetworkSettings(store.MCPNetworkSettings{
		ListenAddr:           "172.17.0.1:18765",
		AutoStart:            true,
		AllowNonLoopbackBind: true,
	})
	handler := specificSrv.Handler()

	// Matching bound IP passes Host check (then hits 401 auth check since no Bearer header is supplied)
	reqMatch := httptest.NewRequest(http.MethodPost, "http://172.17.0.1:18765/mcp", strings.NewReader(listBody))
	reqMatch.Host = "172.17.0.1:18765"
	recMatch := httptest.NewRecorder()
	handler.ServeHTTP(recMatch, reqMatch)
	if recMatch.Code != http.StatusUnauthorized {
		t.Fatalf("matching specific bound IP expected 401 (passed host check), got %d (%s)", recMatch.Code, recMatch.Body.String())
	}

	// Different non-allowlisted IP fails Host check with 403
	reqOther := httptest.NewRequest(http.MethodPost, "http://172.17.0.2:18765/mcp", strings.NewReader(listBody))
	reqOther.Host = "172.17.0.2:18765"
	recOther := httptest.NewRecorder()
	handler.ServeHTTP(recOther, reqOther)
	if recOther.Code != http.StatusForbidden {
		t.Fatalf("non-matching IP expected 403, got %d", recOther.Code)
	}
}
