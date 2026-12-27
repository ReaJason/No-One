package app

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"noone/internal/comm/traffic"
)

func TestCredentialsPersistedPlaintextInSQLiteAndExport(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	svc, err := Open(Options{WorkspaceDir: ws})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer svc.Close()

	customTP, err := svc.CreateTrafficProfile(ctx, traffic.TrafficProfile{
		Name: "Canary Custom JSON",
		Request: traffic.RequestSpec{
			Method:      "POST",
			ContentType: "application/json",
			Headers:     map[string]string{"Authorization": "Bearer profile-token-canary", "X-Channel": "canary"},
			Cookies:     map[string]string{"session_id": "sid-canary"},
			Match:       []traffic.MatchRule{{Location: "header", Name: "X-Channel", Op: "exact", Value: "canary"}},
			Carrier:     traffic.CarrierSpec{Type: traffic.CarrierTemplate, Template: `{"data":"{{payload}}"}`},
			Encoding:    traffic.EncodingBase64URL,
		},
		Response: traffic.ResponseSpec{
			StatusCode:  200,
			ContentType: "application/json",
			Carrier:     traffic.CarrierSpec{Type: traffic.CarrierTemplate, Template: `{"data":"{{payload}}"}`},
			Encoding:    traffic.EncodingBase64URL,
		},
	})
	if err != nil {
		t.Fatalf("CreateTrafficProfile: %v", err)
	}

	headerSecretCanary := "Bearer super-secret-gateway-canary-987654321"
	proxyCanary := "socks5://proxyuser:proxypass@127.0.0.1:1080"
	site, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:              "Canary Site",
		Runtime:           "php",
		Endpoint:          "http://127.0.0.1:18080/noone.php",
		ProxyURL:          proxyCanary,
		TrafficProfileID:  customTP.ID,
		CustomHeaders:     map[string]string{"Authorization": headerSecretCanary, "User-Agent": "NoOne-Test-UA"},
		CustomQueryParams: map[string]string{"token": "query-canary-123"},
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	if len(site.PSKHex) != 64 {
		t.Fatalf("expected 64-hex PSK stored directly on site, got %q", site.PSKHex)
	}
	if site.ProxyURL != proxyCanary {
		t.Fatalf("site.ProxyURL = %q, want %q", site.ProxyURL, proxyCanary)
	}
	loadedHeaders, err := svc.GetSiteCustomHeaders(ctx, site.ID)
	if err != nil || loadedHeaders["Authorization"] != headerSecretCanary {
		t.Fatalf("GetSiteCustomHeaders mismatch: %+v err=%v", loadedHeaders, err)
	}

	gen, err := svc.GenerateScriptWithRequest(ctx, AdminActor(), site.ID, GenerateScriptRequest{})
	if err != nil {
		t.Fatalf("GenerateScriptWithRequest: %v", err)
	}
	if !strings.Contains(strings.ToLower(gen.Content), site.PSKHex) {
		t.Fatalf("generated script missing raw PSK")
	}

	if _, err := svc.RotateSiteKeyWithAllOptions(ctx, site.ID, "", "", nil, nil, nil); err != nil {
		t.Fatalf("RotateSiteKeyWithAllOptions: %v", err)
	}
	rotatedSite, err := svc.GetSite(ctx, site.ID)
	if err != nil {
		t.Fatalf("GetSite after rotate: %v", err)
	}
	if rotatedSite.PSKHex == "" || rotatedSite.PSKHex == site.PSKHex {
		t.Fatalf("expected rotated PSK persisted in SQLite, got %q", rotatedSite.PSKHex)
	}

	issued, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}
	mcpCfg, err := svc.GetMCPConfig(ctx)
	if err != nil || mcpCfg.Token != issued.Token {
		t.Fatalf("GetMCPConfig plaintext token = %q (err=%v), want %q", mcpCfg.Token, err, issued.Token)
	}

	exportPath := filepath.Join(ws, "exported.db")
	if _, err := svc.ExportDatabase(ctx, exportPath); err != nil {
		t.Fatalf("ExportDatabase: %v", err)
	}
	exportedBytes, err := os.ReadFile(exportPath)
	if err != nil {
		t.Fatalf("read exported db: %v", err)
	}
	for _, want := range []string{rotatedSite.PSKHex, issued.Token, headerSecretCanary, proxyCanary, "query-canary-123"} {
		if !bytes.Contains(exportedBytes, []byte(want)) {
			t.Errorf("exported database missing plaintext value %q", want)
		}
	}
}
