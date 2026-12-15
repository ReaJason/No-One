package app

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"noone/internal/comm/traffic"
	"noone/internal/secrets"
	"noone/internal/store"
)

func TestSiteTrafficProfileStoredOnlyInSQLite(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	sec, err := secrets.NewFileStore(filepath.Join(ws, "keyring"))
	if err != nil {
		t.Fatal(err)
	}
	svc, err := Open(Options{WorkspaceDir: ws, SecretStore: sec, SkipLock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()

	site, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:             "SQLite Single Source",
		Runtime:          "php",
		TrafficProfileID: "nnep-json-api-v1",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	if site.TrafficProfileID != "nnep-json-api-v1" || site.TrafficProfile == nil {
		t.Fatalf("expected sqlite traffic profile snapshot, got %+v", site)
	}
	if _, err := sec.GetSecret("noone:site-traffic-profile:" + site.ID); !errors.Is(err, secrets.ErrNotFound) {
		t.Fatalf("unexpected redundant traffic profile secret in secret store: err=%v", err)
	}

	loaded, err := svc.GetSiteTrafficProfile(ctx, site.ID)
	if err != nil {
		t.Fatalf("GetSiteTrafficProfile: %v", err)
	}
	if loaded.ID != "nnep-json-api-v1" {
		t.Fatalf("loaded traffic profile ID = %q, want nnep-json-api-v1", loaded.ID)
	}
}

func TestGenerateScriptDoesNotMutateActiveSiteTrafficProfile(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	sec, err := secrets.NewFileStore(filepath.Join(ws, "keyring"))
	if err != nil {
		t.Fatal(err)
	}
	svc, err := Open(Options{WorkspaceDir: ws, SecretStore: sec, SkipLock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()

	site, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:             "Active Snapshot",
		Runtime:          "php",
		TrafficProfileID: "nnep-json-api-v1",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	origHash := site.TrafficProfileHash

	defaultProfile := traffic.DefaultTrafficProfile()
	gen, err := svc.GenerateScriptWithTrafficProfile(ctx, AdminActor(), site.ID, "standalone", nil, &defaultProfile)
	if err != nil {
		t.Fatalf("GenerateScriptWithTrafficProfile(default): %v", err)
	}
	if gen.TrafficProfileHash != defaultProfile.Hash {
		t.Fatalf("generated TrafficProfileHash = %q, want %q", gen.TrafficProfileHash, defaultProfile.Hash)
	}

	reloaded, err := svc.GetSite(ctx, site.ID)
	if err != nil {
		t.Fatalf("GetSite: %v", err)
	}
	if reloaded.TrafficProfileID != "nnep-json-api-v1" || reloaded.TrafficProfileHash != origHash {
		t.Fatalf("script generation mutated active site traffic profile: id=%q hash=%q (want nnep-json-api-v1 / %q)",
			reloaded.TrafficProfileID, reloaded.TrafficProfileHash, origHash)
	}
	if reloaded.PendingTrafficHash != defaultProfile.Hash || reloaded.DeployedTrafficHash != "" {
		t.Fatalf("pending/deployed hashes = %q/%q, want %q/empty", reloaded.PendingTrafficHash, reloaded.DeployedTrafficHash, defaultProfile.Hash)
	}
	if _, err := svc.ConfirmDeployment(ctx, AdminActor(), site.ID, defaultProfile.Hash); err != nil {
		t.Fatalf("ConfirmDeployment: %v", err)
	}
	reloaded, err = svc.GetSite(ctx, site.ID)
	if err != nil || reloaded.DeployedTrafficHash != defaultProfile.Hash || reloaded.PendingTrafficHash != "" {
		t.Fatalf("confirmed hashes = %q/%q err=%v", reloaded.DeployedTrafficHash, reloaded.PendingTrafficHash, err)
	}
}

func TestSyncBuiltinTrafficProfilesRefreshesExistingRecords(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	sec, err := secrets.NewFileStore(filepath.Join(ws, "keyring"))
	if err != nil {
		t.Fatal(err)
	}
	svc, err := Open(Options{WorkspaceDir: ws, SecretStore: sec, SkipLock: true})
	if err != nil {
		t.Fatal(err)
	}

	// Simulate a stale builtin profile left over from an older version.
	stale := traffic.TrafficProfile{
		ID:      "nnep-json-api-v1",
		Name:    "Stale JSON Preset",
		Builtin: true,
		Request: traffic.RequestSpec{
			Method:      "POST",
			ContentType: "application/json",
			Carrier:     traffic.CarrierSpec{Type: traffic.CarrierTemplate, Template: `{"legacy":"{{payload}}"}`},
			Encoding:    traffic.EncodingBase64URL,
		},
		Response: traffic.ResponseSpec{
			StatusCode:  200,
			ContentType: "application/json",
			Carrier:     traffic.CarrierSpec{Type: traffic.CarrierTemplate, Template: `{"legacy":"{{payload}}"}`},
			Encoding:    traffic.EncodingBase64URL,
		},
	}
	staleWithHash, err := stale.WithHash()
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Store().UpsertBuiltinTrafficProfile(ctx, store.TrafficProfileRecord{
		ID:           staleWithHash.ID,
		Name:         staleWithHash.Name,
		Builtin:      true,
		SpecJSON:     `{"id":"nnep-json-api-v1","name":"Stale JSON Preset"}`,
		ContractHash: staleWithHash.Hash,
		CreatedAt:    "2026-01-01T00:00:00Z",
		UpdatedAt:    "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopening the service must refresh the builtin profile to the current contract.
	reopened, err := Open(Options{WorkspaceDir: ws, SecretStore: sec, SkipLock: true})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()

	refreshed, err := reopened.GetTrafficProfile(ctx, "nnep-json-api-v1")
	if err != nil {
		t.Fatal(err)
	}
	if refreshed.Hash == staleWithHash.Hash {
		t.Fatalf("builtin profile was not refreshed on startup: hash still %q", refreshed.Hash)
	}
	if refreshed.Request.Headers["X-Api-Channel"] != "sync" {
		t.Fatalf("refreshed builtin profile missing expected header X-Api-Channel=sync: %+v", refreshed.Request.Headers)
	}
}
