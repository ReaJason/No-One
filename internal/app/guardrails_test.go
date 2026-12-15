package app

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"noone/internal/comm/traffic"
	"noone/internal/secrets"
)

func TestCredentialsNeverPersistedInSQLiteOrExport(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	secStore, err := secrets.NewFileStore(filepath.Join(ws, "keyring"))
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	svc, err := Open(Options{WorkspaceDir: ws, SecretStore: secStore})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer svc.Close()

	// Create a custom traffic profile with non-sensitive gate metadata and bind it to the site alongside secret credentials.
	customTP, err := svc.CreateTrafficProfile(ctx, traffic.TrafficProfile{
		Name: "Canary Custom JSON",
		Request: traffic.RequestSpec{
			Method:      "POST",
			ContentType: "application/json",
			Headers:     map[string]string{"X-Channel": "canary"},
			Cookies:     map[string]string{"locale": "en-US"},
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
	site, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:             "Canary Site",
		Runtime:          "php",
		Endpoint:         "http://127.0.0.1:18080/noone.php",
		TrafficProfileID: customTP.ID,
		CustomHeaders: map[string]string{
			"Authorization": headerSecretCanary,
			"User-Agent":    "NoOne-Test-UA",
		},
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	rawPSK, err := secStore.Get(site.CredentialRef)
	if err != nil {
		t.Fatalf("secStore.Get: %v", err)
	}
	pskCanary := hex.EncodeToString(rawPSK)
	if len(site.CustomHeaderNames) != 2 {
		t.Fatalf("expected 2 non-secret custom header names persisted, got %v", site.CustomHeaderNames)
	}
	loadedHeaders, err := svc.GetSiteCustomHeaders(ctx, site.ID)
	if err != nil || loadedHeaders["Authorization"] != headerSecretCanary {
		t.Fatalf("GetSiteCustomHeaders mismatch: %+v err=%v", loadedHeaders, err)
	}
	if _, err := svc.GenerateScript(ctx, site.ID); err != nil {
		t.Fatalf("GenerateScript: %v", err)
	}

	if _, err := svc.RotateSiteKey(ctx, site.ID); err != nil {
		t.Fatalf("RotateSiteKey: %v", err)
	}
	rotatedPSK, err := secStore.Get(site.CredentialRef)
	if err != nil {
		t.Fatalf("secStore.Get rotated: %v", err)
	}
	rotatedPSKCanary := hex.EncodeToString(rotatedPSK)

	issued, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}
	mcpCanary := issued.Token
	if len(mcpCanary) < 16 {
		t.Fatalf("unexpected short MCP token: %q", mcpCanary)
	}

	exportPath := filepath.Join(ws, "exported.db")
	if _, err := svc.ExportDatabase(ctx, exportPath); err != nil {
		t.Fatalf("ExportDatabase: %v", err)
	}

	// Check raw SQLite files (main DB, WAL, and VACUUM INTO export) for zero plaintext secrets.
	canaries := []struct {
		name  string
		value []byte
	}{
		{"site PSK", []byte(pskCanary)},
		{"site PSK uppercase", []byte(strings.ToUpper(pskCanary))},
		{"rotated site PSK", []byte(rotatedPSKCanary)},
		{"rotated site PSK uppercase", []byte(strings.ToUpper(rotatedPSKCanary))},
		{"platform MCP key", []byte(mcpCanary)},
		{"custom header secret", []byte(headerSecretCanary)},
	}
	for _, f := range []string{svc.DBPath(), svc.DBPath() + "-wal", exportPath} {
		data, err := os.ReadFile(f)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		for _, c := range canaries {
			if bytes.Contains(data, c.value) {
				t.Errorf("%s leaked plaintext %s", filepath.Base(f), c.name)
			}
		}
	}

	// Verify activity_log entries (including structured details) contain zero plaintext secrets.
	entries, err := svc.ListActivity(ctx, 200)
	if err != nil {
		t.Fatalf("ListActivity: %v", err)
	}
	for _, e := range entries {
		rawEntry, err := json.Marshal(e)
		if err != nil {
			t.Fatalf("marshal activity entry: %v", err)
		}
		lower := strings.ToLower(string(rawEntry))
		if strings.Contains(lower, pskCanary) || strings.Contains(lower, rotatedPSKCanary) || strings.Contains(string(rawEntry), mcpCanary) || strings.Contains(string(rawEntry), headerSecretCanary) {
			t.Errorf("activity_log entry %s leaked plaintext credential", e.ID)
		}
	}
}
