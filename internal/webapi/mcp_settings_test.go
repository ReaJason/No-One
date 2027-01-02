package webapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"noone/internal/app"
	"noone/internal/store"
)

func TestMCPNetworkSettingsWebAPIAndProtectedPort(t *testing.T) {
	ctx := context.Background()
	srv, svc, sessionToken := newTestServer(t)
	h := srv.Handler()

	sendJSON := func(method, path string, payload any) *httptest.ResponseRecorder {
		t.Helper()
		var body []byte
		if payload != nil {
			var err error
			body, err = json.Marshal(payload)
			if err != nil {
				t.Fatalf("marshal payload: %v", err)
			}
		}
		req := httptest.NewRequest(method, "http://127.0.0.1:18760"+path, bytes.NewReader(body))
		req.Header.Set("X-NoOne-Token", sessionToken)
		if payload != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 1. GET /api/mcp/settings returns defaults
	rec := sendJSON(http.MethodGet, "/api/mcp/settings", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/mcp/settings status = %d: %s", rec.Code, rec.Body.String())
	}
	var getResp struct {
		Settings store.MCPNetworkSettings `json:"settings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &getResp); err != nil {
		t.Fatalf("decode GET /api/mcp/settings: %v", err)
	}
	if getResp.Settings.ListenAddr != "127.0.0.1:18765" || !getResp.Settings.AutoStart {
		t.Fatalf("unexpected default settings: %+v", getResp.Settings)
	}

	// 2. PUT /api/mcp/settings while stopped updates ConfiguredAddr and status.network_settings
	lnFree, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve free port: %v", err)
	}
	freeAddr := lnFree.Addr().String()
	_ = lnFree.Close()

	rec = sendJSON(http.MethodPut, "/api/mcp/settings", store.MCPNetworkSettings{
		ListenAddr:          freeAddr,
		AutoStart:           false,
		AllowContainerHosts: true,
		AllowedHosts:        []string{"Bridge.Internal"},
		AllowedOrigins:      []string{"HTTP://Bridge.Internal:3000/"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/mcp/settings status = %d: %s", rec.Code, rec.Body.String())
	}

	statusRec := sendJSON(http.MethodGet, "/api/mcp/status", nil)
	if statusRec.Code != http.StatusOK {
		t.Fatalf("GET /api/mcp/status = %d: %s", statusRec.Code, statusRec.Body.String())
	}
	var statusPayload struct {
		Running         bool                     `json:"running"`
		ConfiguredAddr  string                   `json:"configured_addr"`
		NetworkSettings store.MCPNetworkSettings `json:"network_settings"`
	}
	if err := json.Unmarshal(statusRec.Body.Bytes(), &statusPayload); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if statusPayload.ConfiguredAddr != freeAddr {
		t.Fatalf("configured_addr = %q, want %q", statusPayload.ConfiguredAddr, freeAddr)
	}
	if !statusPayload.NetworkSettings.AllowContainerHosts || statusPayload.NetworkSettings.AutoStart {
		t.Fatalf("unexpected status network_settings: %+v", statusPayload.NetworkSettings)
	}

	// 3. Starting on :0 must NOT overwrite persisted ListenAddr, while starting on explicit non-:0 persists it
	startZero := sendJSON(http.MethodPost, "/api/mcp/start", map[string]string{"address": "127.0.0.1:0"})
	if startZero.Code != http.StatusOK {
		t.Fatalf("POST /api/mcp/start(:0) = %d: %s", startZero.Code, startZero.Body.String())
	}
	persistedAfterZero, err := svc.GetMCPNetworkSettings(ctx)
	if err != nil {
		t.Fatalf("GetMCPNetworkSettings: %v", err)
	}
	if persistedAfterZero.ListenAddr != freeAddr {
		t.Fatalf("starting on :0 overwrote ListenAddr to %q, want %q", persistedAfterZero.ListenAddr, freeAddr)
	}
	_ = sendJSON(http.MethodPost, "/api/mcp/stop", nil)

	lnFree2, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve free port 2: %v", err)
	}
	freeAddr2 := lnFree2.Addr().String()
	_ = lnFree2.Close()

	startExplicit := sendJSON(http.MethodPost, "/api/mcp/start", map[string]string{"address": freeAddr2})
	if startExplicit.Code != http.StatusOK {
		t.Fatalf("POST /api/mcp/start(%s) = %d: %s", freeAddr2, startExplicit.Code, startExplicit.Body.String())
	}
	persistedAfterExplicit, err := svc.GetMCPNetworkSettings(ctx)
	if err != nil {
		t.Fatalf("GetMCPNetworkSettings: %v", err)
	}
	if persistedAfterExplicit.ListenAddr != freeAddr2 {
		t.Fatalf("ListenAddr after explicit start = %q, want %q", persistedAfterExplicit.ListenAddr, freeAddr2)
	}
	_ = sendJSON(http.MethodPost, "/api/mcp/stop", nil)

	// 4. Non-loopback running MCP port (0.0.0.0:<port>) is registered in protected control-plane ports!
	if _, err := svc.RotateMCPKey(ctx); err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}
	rec = sendJSON(http.MethodPut, "/api/mcp/settings", store.MCPNetworkSettings{
		ListenAddr:           "0.0.0.0:18765",
		AutoStart:            true,
		AllowContainerHosts:  true,
		AllowNonLoopbackBind: true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/mcp/settings(0.0.0.0) = %d: %s", rec.Code, rec.Body.String())
	}
	startBridge := sendJSON(http.MethodPost, "/api/mcp/start", map[string]string{"address": "0.0.0.0:0"})
	if startBridge.Code != http.StatusOK {
		t.Fatalf("POST /api/mcp/start(0.0.0.0:0) = %d: %s", startBridge.Code, startBridge.Body.String())
	}
	var bridgeStatus struct {
		Address string `json:"address"`
	}
	_ = json.Unmarshal(startBridge.Body.Bytes(), &bridgeStatus)
	_, portStr, err := net.SplitHostPort(bridgeStatus.Address)
	if err != nil {
		t.Fatalf("SplitHostPort(%q): %v", bridgeStatus.Address, err)
	}
	bridgePort, _ := strconv.Atoi(portStr)
	if bridgePort <= 0 {
		t.Fatalf("invalid bound port in %q", bridgeStatus.Address)
	}
	defer func() { _ = sendJSON(http.MethodPost, "/api/mcp/stop", nil) }()

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:     "ProtectedPortSite",
		Runtime:  "nodejs",
		Endpoint: "http://127.0.0.1:19991/node",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	_, rtErr := svc.CreateReverseTunnel(ctx, app.AdminActor(), app.ReverseTunnelInput{
		Name:            "AttemptHitMCPBridgePort",
		SiteID:          site.ID,
		RemoteBindHost:  "127.0.0.1",
		RemoteBindPort:  18899,
		LocalTargetHost: "127.0.0.1",
		LocalTargetPort: bridgePort,
	})
	if rtErr == nil || !strings.Contains(strings.ToLower(rtErr.Error()), "control-plane port") {
		t.Fatalf("expected non-loopback MCP port %d to be protected from reverse tunnel targeting, got err=%v", bridgePort, rtErr)
	}
}
