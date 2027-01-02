package webapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"noone/internal/app"
	"noone/internal/store"
)

func doTunnelJSON(t *testing.T, h http.Handler, token, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}
	req := httptest.NewRequest(method, "http://127.0.0.1:18760"+path, &buf)
	req.Header.Set("X-NoOne-Token", token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestTunnelSettingsPolicyProxiesAndMetricsWebAPI(t *testing.T) {
	ctx := context.Background()
	srv, svc, token := newTestServer(t)
	h := srv.Handler()

	outlet, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:     "OutletNode",
		Runtime:  "nodejs",
		Endpoint: "http://127.0.0.1:19801/node",
	})
	if err != nil {
		t.Fatalf("CreateSite outlet: %v", err)
	}

	// 1. Tunnel settings GET & PUT
	rec := doTunnelJSON(t, h, token, http.MethodGet, "/api/tunnel/settings", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/tunnel/settings status = %d: %s", rec.Code, rec.Body.String())
	}
	var getSettingsResp struct {
		Settings store.TunnelSettings `json:"settings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &getSettingsResp); err != nil {
		t.Fatalf("decode settings: %v", err)
	}
	if getSettingsResp.Settings.MaxHopDepth != 4 {
		t.Fatalf("default max_hop_depth = %d, want 4", getSettingsResp.Settings.MaxHopDepth)
	}

	rec = doTunnelJSON(t, h, token, http.MethodPut, "/api/tunnel/settings", map[string]any{
		"default_connect_timeout_ms": 12000,
		"default_idle_timeout_ms":    240000,
		"max_hop_depth":              2,
		"global_max_streams":         256,
		"auto_upgrade_site_proxy":    false,
		"drain_timeout_ms":           15000,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/tunnel/settings status = %d: %s", rec.Code, rec.Body.String())
	}

	// 2. Site tunnel policy GET / PUT (UI format & legacy format) / DELETE
	rec = doTunnelJSON(t, h, token, http.MethodGet, "/api/sites/"+outlet.ID+"/tunnel-policy", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET tunnel-policy status = %d: %s", rec.Code, rec.Body.String())
	}

	rec = doTunnelJSON(t, h, token, http.MethodPut, "/api/sites/"+outlet.ID+"/tunnel-policy", map[string]any{
		"policy_mode": "allowlist",
		"rules": []map[string]any{
			{"action": "allow", "target": "10.0.0.0/8", "ports": "80,443", "note": "internal web"},
			{"action": "deny", "type": "ip", "value": "10.0.0.1"},
		},
		"max_concurrent_streams": 32,
		"max_streams_per_client": 16,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT tunnel-policy status = %d: %s", rec.Code, rec.Body.String())
	}
	var polResp struct {
		Policy app.SiteTunnelPolicy `json:"policy"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &polResp); err != nil {
		t.Fatalf("decode policy: %v", err)
	}
	if polResp.Policy.PolicyMode != "allowlist" || len(polResp.Policy.Rules) != 2 {
		t.Fatalf("unexpected saved policy: %+v", polResp.Policy)
	}
	if polResp.Policy.Rules[1].Target != "10.0.0.1" {
		t.Fatalf("legacy rule should normalize target=10.0.0.1, got %+v", polResp.Policy.Rules[1])
	}

	rec = doTunnelJSON(t, h, token, http.MethodDelete, "/api/sites/"+outlet.ID+"/tunnel-policy", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE tunnel-policy status = %d: %s", rec.Code, rec.Body.String())
	}

	// 3. Local tunnel proxy CRUD, listen host check, listen conflict 409, start/stop, site_in_use_as_proxy 409
	rec = doTunnelJSON(t, h, token, http.MethodPost, "/api/tunnel-proxies", map[string]any{
		"name":                   "BadHost",
		"outlet_site_id":         outlet.ID,
		"listen_host":            "0.0.0.0",
		"listen_port":            0,
		"auto_start":             false,
		"connect_timeout_ms":     15000,
		"idle_timeout_ms":        300000,
		"max_concurrent_streams": 64,
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("non-loopback listen_host status = %d, want 400 (body=%s)", rec.Code, rec.Body.String())
	}

	// Occupy a loopback port to verify 409 tunnel_proxy_listen_conflict.
	occupiedLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen occupied port: %v", err)
	}
	defer occupiedLn.Close()
	occupiedAddr, ok := occupiedLn.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("unexpected addr type %T", occupiedLn.Addr())
	}
	occupiedPort := occupiedAddr.Port

	rec = doTunnelJSON(t, h, token, http.MethodPost, "/api/tunnel-proxies", map[string]any{
		"name":                   "ConflictProxy",
		"outlet_site_id":         outlet.ID,
		"listen_host":            "127.0.0.1",
		"listen_port":            occupiedPort,
		"auto_start":             false,
		"connect_timeout_ms":     15000,
		"idle_timeout_ms":        300000,
		"max_concurrent_streams": 64,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create conflict proxy status = %d: %s", rec.Code, rec.Body.String())
	}
	var createdConflict struct {
		Proxy app.TunnelProxyView `json:"proxy"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &createdConflict)

	rec = doTunnelJSON(t, h, token, http.MethodPost, "/api/tunnel-proxies/"+createdConflict.Proxy.ID+"/start", map[string]any{})
	if rec.Code != http.StatusConflict {
		t.Fatalf("start on occupied port status = %d, want 409 (body=%s)", rec.Code, rec.Body.String())
	}
	if errBody := decodeAPIError(t, rec); errBody.ErrorCode != "tunnel_proxy_listen_conflict" {
		t.Fatalf("start conflict error_code = %q, want tunnel_proxy_listen_conflict", errBody.ErrorCode)
	}

	// Update to port 0 and start.
	rec = doTunnelJSON(t, h, token, http.MethodPut, "/api/tunnel-proxies/"+createdConflict.Proxy.ID, map[string]any{
		"name":                   "LoopbackProxy",
		"outlet_site_id":         outlet.ID,
		"listen_host":            "127.0.0.1",
		"listen_port":            0,
		"auto_start":             false,
		"connect_timeout_ms":     15000,
		"idle_timeout_ms":        300000,
		"max_concurrent_streams": 32,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT tunnel-proxy status = %d: %s", rec.Code, rec.Body.String())
	}

	rec = doTunnelJSON(t, h, token, http.MethodPost, "/api/tunnel-proxies/"+createdConflict.Proxy.ID+"/start", map[string]any{})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST start tunnel-proxy status = %d: %s", rec.Code, rec.Body.String())
	}
	var startedResp struct {
		Proxy app.TunnelProxyView `json:"proxy"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &startedResp)
	if !startedResp.Proxy.Running || startedResp.Proxy.BoundPort == 0 {
		t.Fatalf("expected running proxy with bound_port > 0, got %+v", startedResp.Proxy)
	}

	// Metrics endpoint must return {captured_at, by_site, by_proxy}.
	rec = doTunnelJSON(t, h, token, http.MethodGet, "/api/tunnel/metrics", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/tunnel/metrics status = %d: %s", rec.Code, rec.Body.String())
	}
	var metricsResp app.TunnelMetricsSnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &metricsResp); err != nil {
		t.Fatalf("decode metrics: %v", err)
	}
	if metricsResp.CapturedAt == "" || len(metricsResp.ByProxy) != 1 || metricsResp.ByProxy[0].ProxyID != createdConflict.Proxy.ID {
		t.Fatalf("unexpected metrics snapshot: %+v", metricsResp)
	}

	// Deleting outlet site while referenced by proxy must fail with 409 site_in_use_as_proxy.
	rec = doTunnelJSON(t, h, token, http.MethodDelete, "/api/sites/"+outlet.ID, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("DELETE referenced outlet site status = %d, want 409 (body=%s)", rec.Code, rec.Body.String())
	}
	var inUseBody struct {
		ErrorCode string `json:"error_code"`
		Details   struct {
			ReferencingSites   []store.SiteRef  `json:"referencing_sites"`
			ReferencingProxies []store.ProxyRef `json:"referencing_proxies"`
		} `json:"details"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &inUseBody)
	if inUseBody.ErrorCode != "site_in_use_as_proxy" || len(inUseBody.Details.ReferencingProxies) != 1 {
		t.Fatalf("unexpected site_in_use_as_proxy payload: %s", rec.Body.String())
	}

	// Switching outlet site runtime to php via GenerateScriptWithRequest must also fail with 409 site_in_use_as_proxy.
	rec = doTunnelJSON(t, h, token, http.MethodPost, "/api/sites/"+outlet.ID+"/script", map[string]any{
		"runtime": "php",
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("switch runtime to php while in use status = %d, want 409 (body=%s)", rec.Code, rec.Body.String())
	}
	if errBody := decodeAPIError(t, rec); errBody.ErrorCode != "site_in_use_as_proxy" {
		t.Fatalf("runtime switch error_code = %q, want site_in_use_as_proxy", errBody.ErrorCode)
	}

	// Stop & delete proxy.
	rec = doTunnelJSON(t, h, token, http.MethodPost, "/api/tunnel-proxies/"+createdConflict.Proxy.ID+"/stop", map[string]any{})
	if rec.Code != http.StatusOK {
		t.Fatalf("stop proxy status = %d: %s", rec.Code, rec.Body.String())
	}
	rec = doTunnelJSON(t, h, token, http.MethodDelete, "/api/tunnel-proxies/"+createdConflict.Proxy.ID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete proxy status = %d: %s", rec.Code, rec.Body.String())
	}

	// 4. AllowedListenHosts settings validation & round-trip + TunnelProxy auth/URL/owner_token_id round-trip.
	rec = doTunnelJSON(t, h, token, http.MethodPut, "/api/tunnel/settings", map[string]any{
		"default_connect_timeout_ms": 12000,
		"default_idle_timeout_ms":    240000,
		"max_hop_depth":              2,
		"global_max_streams":         256,
		"auto_upgrade_site_proxy":    false,
		"drain_timeout_ms":           15000,
		"allowed_listen_hosts":       []string{"host.docker.internal"},
	})
	if rec.Code != http.StatusBadRequest || decodeAPIError(t, rec).ErrorCode != "invalid_input" {
		t.Fatalf("invalid hostname in allowed_listen_hosts got %d %s, want 400 invalid_input", rec.Code, rec.Body.String())
	}

	rec = doTunnelJSON(t, h, token, http.MethodPut, "/api/tunnel/settings", map[string]any{
		"default_connect_timeout_ms": 12000,
		"default_idle_timeout_ms":    240000,
		"max_hop_depth":              2,
		"global_max_streams":         256,
		"auto_upgrade_site_proxy":    false,
		"drain_timeout_ms":           15000,
		"allowed_listen_hosts":       []string{"10.0.0.0/8"},
	})
	if rec.Code != http.StatusBadRequest || decodeAPIError(t, rec).ErrorCode != "invalid_input" {
		t.Fatalf("invalid CIDR in allowed_listen_hosts got %d %s, want 400 invalid_input", rec.Code, rec.Body.String())
	}

	rec = doTunnelJSON(t, h, token, http.MethodPut, "/api/tunnel/settings", map[string]any{
		"default_connect_timeout_ms": 12000,
		"default_idle_timeout_ms":    240000,
		"max_hop_depth":              2,
		"global_max_streams":         256,
		"auto_upgrade_site_proxy":    false,
		"drain_timeout_ms":           15000,
		"allowed_listen_hosts":       []string{" 127.0.0.2 ", "127.0.0.1", "FD00::1"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/tunnel/settings with allowed_listen_hosts status = %d: %s", rec.Code, rec.Body.String())
	}
	var putAllowedResp struct {
		Settings store.TunnelSettings `json:"settings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &putAllowedResp); err != nil {
		t.Fatalf("decode updated tunnel settings: %v", err)
	}
	if len(putAllowedResp.Settings.AllowedListenHosts) != 2 ||
		putAllowedResp.Settings.AllowedListenHosts[0] != "127.0.0.2" ||
		putAllowedResp.Settings.AllowedListenHosts[1] != "fd00::1" {
		t.Fatalf("unexpected normalized allowed_listen_hosts: %#v", putAllowedResp.Settings.AllowedListenHosts)
	}

	rec = doTunnelJSON(t, h, token, http.MethodGet, "/api/tunnel/settings", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/tunnel/settings after allowlist update status = %d: %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &getSettingsResp); err != nil {
		t.Fatalf("decode GET tunnel settings: %v", err)
	}
	if len(getSettingsResp.Settings.AllowedListenHosts) != 2 ||
		getSettingsResp.Settings.AllowedListenHosts[0] != "127.0.0.2" ||
		getSettingsResp.Settings.AllowedListenHosts[1] != "fd00::1" {
		t.Fatalf("GET allowed_listen_hosts = %#v, want [127.0.0.2 fd00::1]", getSettingsResp.Settings.AllowedListenHosts)
	}

	// Loopback proxy with generate_auth=true & auto_start=true returns plaintext credentials and computed URLs.
	rec = doTunnelJSON(t, h, token, http.MethodPost, "/api/tunnel-proxies", map[string]any{
		"name":           "LoopbackGenAuth",
		"outlet_site_id": outlet.ID,
		"listen_port":    0,
		"auto_start":     true,
		"generate_auth":  true,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/tunnel-proxies generate_auth status = %d: %s", rec.Code, rec.Body.String())
	}
	var genAuthResp struct {
		Proxy app.TunnelProxyView `json:"proxy"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &genAuthResp); err != nil {
		t.Fatalf("decode genAuth proxy: %v", err)
	}
	if !genAuthResp.Proxy.Running || genAuthResp.Proxy.BoundPort == 0 ||
		!strings.HasPrefix(genAuthResp.Proxy.ProxyUsername, "noone_") ||
		len(genAuthResp.Proxy.ProxyPassword) != 32 ||
		genAuthResp.Proxy.ListenAddr == "" ||
		!strings.HasPrefix(genAuthResp.Proxy.SOCKS5URL, "socks5h://"+genAuthResp.Proxy.ProxyUsername+":"+genAuthResp.Proxy.ProxyPassword+"@127.0.0.1:") ||
		!strings.HasPrefix(genAuthResp.Proxy.HTTPProxyURL, "http://"+genAuthResp.Proxy.ProxyUsername+":"+genAuthResp.Proxy.ProxyPassword+"@127.0.0.1:") {
		t.Fatalf("unexpected generated auth proxy response: %+v", genAuthResp.Proxy)
	}

	// Unlisted non-loopback IP still rejected with 400 invalid_input.
	rec = doTunnelJSON(t, h, token, http.MethodPost, "/api/tunnel-proxies", map[string]any{
		"name":           "UnlistedBridge",
		"outlet_site_id": outlet.ID,
		"listen_host":    "172.17.0.1",
		"listen_port":    10880,
		"auto_start":     false,
	})
	if rec.Code != http.StatusBadRequest || decodeAPIError(t, rec).ErrorCode != "invalid_input" {
		t.Fatalf("unlisted non-loopback host got %d %s, want 400 invalid_input", rec.Code, rec.Body.String())
	}

	// Allowlisted non-loopback IP (127.0.0.2) auto-generates credentials and preserves owner_token_id & credentials on PUT.
	rec = doTunnelJSON(t, h, token, http.MethodPost, "/api/tunnel-proxies", map[string]any{
		"name":           "BridgeProxyV4",
		"outlet_site_id": outlet.ID,
		"listen_host":    "127.0.0.2",
		"listen_port":    10880,
		"auto_start":     false,
		"owner_token_id": "tok_webapi_1",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST allowlisted bridge proxy status = %d: %s", rec.Code, rec.Body.String())
	}
	var bridgeResp struct {
		Proxy app.TunnelProxyView `json:"proxy"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &bridgeResp); err != nil {
		t.Fatalf("decode bridge proxy: %v", err)
	}
	if !strings.HasPrefix(bridgeResp.Proxy.ProxyUsername, "noone_") ||
		len(bridgeResp.Proxy.ProxyPassword) != 32 ||
		bridgeResp.Proxy.OwnerTokenID != "tok_webapi_1" ||
		bridgeResp.Proxy.ListenAddr != "127.0.0.2:10880" ||
		bridgeResp.Proxy.SOCKS5URL != "socks5h://"+bridgeResp.Proxy.ProxyUsername+":"+bridgeResp.Proxy.ProxyPassword+"@127.0.0.2:10880" ||
		bridgeResp.Proxy.HTTPProxyURL != "http://"+bridgeResp.Proxy.ProxyUsername+":"+bridgeResp.Proxy.ProxyPassword+"@127.0.0.2:10880" {
		t.Fatalf("unexpected allowlisted bridge proxy response: %+v", bridgeResp.Proxy)
	}

	// PUT omitting credentials and owner_token_id preserves both.
	rec = doTunnelJSON(t, h, token, http.MethodPut, "/api/tunnel-proxies/"+bridgeResp.Proxy.ID, map[string]any{
		"name":           "BridgeProxyV4Renamed",
		"outlet_site_id": outlet.ID,
		"listen_host":    "127.0.0.2",
		"listen_port":    10881,
		"auto_start":     false,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT allowlisted bridge proxy status = %d: %s", rec.Code, rec.Body.String())
	}
	var updBridgeResp struct {
		Proxy app.TunnelProxyView `json:"proxy"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &updBridgeResp); err != nil {
		t.Fatalf("decode updated bridge proxy: %v", err)
	}
	if updBridgeResp.Proxy.ProxyUsername != bridgeResp.Proxy.ProxyUsername ||
		updBridgeResp.Proxy.ProxyPassword != bridgeResp.Proxy.ProxyPassword ||
		updBridgeResp.Proxy.OwnerTokenID != "tok_webapi_1" ||
		updBridgeResp.Proxy.ListenAddr != "127.0.0.2:10881" {
		t.Fatalf("PUT did not preserve credentials/owner_token_id: got %+v, want user=%q pass=%q",
			updBridgeResp.Proxy, bridgeResp.Proxy.ProxyUsername, bridgeResp.Proxy.ProxyPassword)
	}

	// GET /api/tunnel-proxies returns all plaintext credentials and URLs verbatim.
	rec = doTunnelJSON(t, h, token, http.MethodGet, "/api/tunnel-proxies", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/tunnel-proxies status = %d: %s", rec.Code, rec.Body.String())
	}
	var listResp struct {
		Proxies []app.TunnelProxyView `json:"proxies"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode GET /api/tunnel-proxies: %v", err)
	}
	if len(listResp.Proxies) != 2 {
		t.Fatalf("GET /api/tunnel-proxies len = %d, want 2: %+v", len(listResp.Proxies), listResp.Proxies)
	}

	// Clean up test proxies.
	for _, pid := range []string{genAuthResp.Proxy.ID, bridgeResp.Proxy.ID} {
		rec = doTunnelJSON(t, h, token, http.MethodDelete, "/api/tunnel-proxies/"+pid, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("DELETE /api/tunnel-proxies/%s status = %d: %s", pid, rec.Code, rec.Body.String())
		}
	}
}

func TestSiteProxyValidationDraftUpgradeAndDotNetOptions(t *testing.T) {
	ctx := context.Background()
	srv, svc, token := newTestServer(t)
	h := srv.Handler()

	// Set max_hop_depth=2 for depth testing.
	_, err := svc.UpdateTunnelSettings(ctx, app.AdminActor(), store.TunnelSettings{
		DefaultConnectTimeoutMS: 15000,
		DefaultIdleTimeoutMS:    300000,
		MaxHopDepth:             2,
		GlobalMaxStreams:        512,
		AutoUpgradeSiteProxy:    true,
		DrainTimeoutMS:          30000,
	})
	if err != nil {
		t.Fatalf("UpdateTunnelSettings: %v", err)
	}

	hop1, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:     "HopOne",
		Runtime:  "java",
		Endpoint: "http://127.0.0.1:19811/hop1",
	})
	if err != nil {
		t.Fatalf("CreateSite hop1: %v", err)
	}
	phpSite, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:     "PhpSite",
		Runtime:  "php",
		Endpoint: "http://127.0.0.1:19812/php",
	})
	if err != nil {
		t.Fatalf("CreateSite phpSite: %v", err)
	}

	// Conflict: both proxy_url and proxy_site_id -> 400 proxy_conflict.
	rec := doTunnelJSON(t, h, token, http.MethodPost, "/api/sites", map[string]any{
		"name":          "ConflictSite",
		"runtime":       "java",
		"endpoint":      "http://127.0.0.1:19813/c",
		"proxy_url":     "http://127.0.0.1:8080",
		"proxy_site_id": hop1.ID,
	})
	if rec.Code != http.StatusBadRequest || decodeAPIError(t, rec).ErrorCode != "proxy_conflict" {
		t.Fatalf("proxy conflict got %d %s", rec.Code, rec.Body.String())
	}

	// Unsupported runtime php as proxy hop -> 400 proxy_site_unsupported.
	rec = doTunnelJSON(t, h, token, http.MethodPost, "/api/sites", map[string]any{
		"name":          "ViaPhp",
		"runtime":       "java",
		"endpoint":      "http://127.0.0.1:19813/p",
		"proxy_mode":    "site_proxy",
		"proxy_site_id": phpSite.ID,
	})
	if rec.Code != http.StatusBadRequest || decodeAPIError(t, rec).ErrorCode != "proxy_site_unsupported" {
		t.Fatalf("php hop got %d %s", rec.Code, rec.Body.String())
	}

	// Valid hop2 -> hop1.
	rec = doTunnelJSON(t, h, token, http.MethodPost, "/api/sites", map[string]any{
		"name":          "HopTwo",
		"runtime":       "dotnet",
		"endpoint":      "http://127.0.0.1:19814/hop2",
		"proxy_mode":    "site_proxy",
		"proxy_site_id": hop1.ID,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create hop2 status = %d: %s", rec.Code, rec.Body.String())
	}
	var hop2Resp struct {
		Site struct {
			ID              string   `json:"id"`
			ProxyMode       string   `json:"proxy_mode"`
			ProxyChainDepth int      `json:"proxy_chain_depth"`
			ProxyChainIDs   []string `json:"proxy_chain_ids"`
		} `json:"site"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &hop2Resp)
	if hop2Resp.Site.ProxyMode != "site_proxy" || hop2Resp.Site.ProxyChainDepth != 1 || len(hop2Resp.Site.ProxyChainIDs) != 1 || hop2Resp.Site.ProxyChainIDs[0] != hop1.ID {
		t.Fatalf("unexpected hop2 view: %+v", hop2Resp.Site)
	}

	// Cycle: hop1 -> hop2 -> 400 proxy_chain_cycle.
	rec = doTunnelJSON(t, h, token, http.MethodPatch, "/api/sites/"+hop1.ID, map[string]any{
		"proxy_mode":    "site_proxy",
		"proxy_site_id": hop2Resp.Site.ID,
	})
	if rec.Code != http.StatusBadRequest || decodeAPIError(t, rec).ErrorCode != "proxy_chain_cycle" {
		t.Fatalf("cycle got %d %s", rec.Code, rec.Body.String())
	}

	// Valid hop3 -> hop2 -> hop1 (depth 2 == max_hop_depth).
	rec = doTunnelJSON(t, h, token, http.MethodPost, "/api/sites", map[string]any{
		"name":          "HopThree",
		"runtime":       "nodejs",
		"endpoint":      "http://127.0.0.1:19815/hop3",
		"proxy_mode":    "site_proxy",
		"proxy_site_id": hop2Resp.Site.ID,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create hop3 status = %d: %s", rec.Code, rec.Body.String())
	}
	var hop3Resp struct {
		Site struct {
			ID              string   `json:"id"`
			ProxyChainDepth int      `json:"proxy_chain_depth"`
			ProxyChainIDs   []string `json:"proxy_chain_ids"`
		} `json:"site"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &hop3Resp)
	if hop3Resp.Site.ProxyChainDepth != 2 {
		t.Fatalf("hop3 depth = %d, want 2", hop3Resp.Site.ProxyChainDepth)
	}

	// Too deep: hop4 -> hop3 (depth 3 > 2) -> 400 proxy_chain_too_deep.
	rec = doTunnelJSON(t, h, token, http.MethodPost, "/api/sites", map[string]any{
		"name":          "HopFour",
		"runtime":       "nodejs",
		"endpoint":      "http://127.0.0.1:19816/hop4",
		"proxy_mode":    "site_proxy",
		"proxy_site_id": hop3Resp.Site.ID,
	})
	if rec.Code != http.StatusBadRequest || decodeAPIError(t, rec).ErrorCode != "proxy_chain_too_deep" {
		t.Fatalf("too deep got %d %s", rec.Code, rec.Body.String())
	}

	// TestDraftConnection with allow_hop_upgrade=false must return 409 tunnel_hop_upgrade_required.
	rec = doTunnelJSON(t, h, token, http.MethodPost, "/api/sites/test-draft", map[string]any{
		"runtime":            "java",
		"endpoint":           "http://127.0.0.1:19820/target",
		"proxy_mode":         "site_proxy",
		"proxy_site_id":      hop2Resp.Site.ID,
		"allow_hop_upgrade":  false,
		"traffic_profile_id": "nnep-http-raw-v1",
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("test-draft without hop upgrade status = %d, want 409 (body=%s)", rec.Code, rec.Body.String())
	}
	var hopUpErr struct {
		ErrorCode                string   `json:"error_code"`
		UpgradeRequiredSiteIDs   []string `json:"upgrade_required_site_ids"`
		UpgradeRequiredSiteNames []string `json:"upgrade_required_site_names"`
		Details                  struct {
			UpgradeRequiredSiteIDs   []string `json:"upgrade_required_site_ids"`
			UpgradeRequiredSiteNames []string `json:"upgrade_required_site_names"`
		} `json:"details"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &hopUpErr)
	if hopUpErr.ErrorCode != "tunnel_hop_upgrade_required" || len(hopUpErr.UpgradeRequiredSiteIDs) != 2 || len(hopUpErr.Details.UpgradeRequiredSiteNames) != 2 {
		t.Fatalf("unexpected tunnel_hop_upgrade_required body: %s", rec.Body.String())
	}

	// DotNetOptions preview & invalid combination check.
	rec = doTunnelJSON(t, h, token, http.MethodPost, "/api/scripts/preview", map[string]any{
		"runtime":        "dotnet",
		"profile":        "aspnet-core",
		"dotnet_options": map[string]any{"target_version": "net8"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("preview dotnet net8 status = %d: %s", rec.Code, rec.Body.String())
	}
	var previewResp struct {
		Script struct {
			TargetTier           string `json:"target_tier"`
			PreferredCipherSuite uint8  `json:"preferred_cipher_suite"`
		} `json:"script"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &previewResp)
	if previewResp.Script.TargetTier != "net8_modern" || previewResp.Script.PreferredCipherSuite != 1 {
		t.Fatalf("unexpected dotnet net8 preview metadata: %+v", previewResp.Script)
	}

	rec = doTunnelJSON(t, h, token, http.MethodPost, "/api/scripts/preview", map[string]any{
		"runtime":        "dotnet",
		"profile":        "iis-ashx",
		"dotnet_options": map[string]any{"target_version": "net8"},
	})
	if rec.Code != http.StatusBadRequest || decodeAPIError(t, rec).ErrorCode != "invalid_input" {
		t.Fatalf("iis-ashx+net8 got %d %s", rec.Code, rec.Body.String())
	}

	// Site share export & overwrite import marks has_site_proxy / clears_site_proxy / site_proxy_cleared.
	rec = doTunnelJSON(t, h, token, http.MethodPost, "/api/sites/share-links", map[string]any{
		"site_ids":      []string{hop2Resp.Site.ID},
		"include_proxy": true,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("share-links status = %d: %s", rec.Code, rec.Body.String())
	}
	var shareResp struct {
		Items []app.SiteShareLinkItem `json:"items"`
		Links []string                `json:"links"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &shareResp)
	if len(shareResp.Items) != 1 || !shareResp.Items[0].HasSiteProxy || strings.Contains(shareResp.Items[0].ShareLink, hop1.ID) {
		t.Fatalf("unexpected share link item: %+v", shareResp.Items)
	}

	rec = doTunnelJSON(t, h, token, http.MethodPost, "/api/sites/share-links/parse", map[string]any{
		"links": shareResp.Links,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("parse share-links status = %d: %s", rec.Code, rec.Body.String())
	}
	var parseResp struct {
		Items []app.ParsedSiteShareItem `json:"items"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &parseResp)
	if len(parseResp.Items) != 1 || !parseResp.Items[0].ClearsSiteProxy {
		t.Fatalf("expected clears_site_proxy=true, got %+v", parseResp.Items)
	}

	rec = doTunnelJSON(t, h, token, http.MethodPost, "/api/sites/share-links/import", map[string]any{
		"links":           shareResp.Links,
		"conflict_policy": "update_existing",
		"proxy_mode":      "clear",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("import share-links status = %d: %s", rec.Code, rec.Body.String())
	}
	var impResp struct {
		SiteProxyCleared bool `json:"site_proxy_cleared"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &impResp)
	if !impResp.SiteProxyCleared {
		t.Fatalf("expected site_proxy_cleared=true, got %s", rec.Body.String())
	}
}
