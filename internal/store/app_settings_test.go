package store

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
)

func TestOpsecModeDefaultsOnAndPersists(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "opsec.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = s.Close() }()

	enabled, err := s.GetOpsecEnabled(ctx)
	if err != nil {
		t.Fatalf("GetOpsecEnabled(default): %v", err)
	}
	if !enabled {
		t.Fatal("OPSEC mode must default to enabled")
	}
	if err := s.SetOpsecEnabled(ctx, false); err != nil {
		t.Fatalf("SetOpsecEnabled(false): %v", err)
	}
	enabled, err = s.GetOpsecEnabled(ctx)
	if err != nil || enabled {
		t.Fatalf("GetOpsecEnabled(after disable) = %v, %v; want false", enabled, err)
	}
	if err := s.SetOpsecEnabled(ctx, true); err != nil {
		t.Fatalf("SetOpsecEnabled(true): %v", err)
	}
	enabled, err = s.GetOpsecEnabled(ctx)
	if err != nil || !enabled {
		t.Fatalf("GetOpsecEnabled(after enable) = %v, %v; want true", enabled, err)
	}
}

func TestMCPNetworkSettingsDefaultsAndRoundTrip(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "mcp_settings.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = s.Close() }()

	gotDefault, err := s.GetMCPNetworkSettings(ctx)
	if err != nil {
		t.Fatalf("GetMCPNetworkSettings(missing): %v", err)
	}
	wantDefault := DefaultMCPNetworkSettings()
	if !reflect.DeepEqual(gotDefault, wantDefault) {
		t.Fatalf("GetMCPNetworkSettings(missing) = %+v, want %+v", gotDefault, wantDefault)
	}
	if gotDefault.AllowedHosts == nil || gotDefault.AllowedOrigins == nil {
		t.Fatal("default AllowedHosts and AllowedOrigins must be non-nil empty slices")
	}

	custom := MCPNetworkSettings{
		ListenAddr:           "0.0.0.0:19876",
		AutoStart:            false,
		AllowContainerHosts:  true,
		AllowedHosts:         []string{"172.17.0.1", "my-bridge.internal"},
		AllowedOrigins:       []string{"http://host.docker.internal:3000"},
		AllowNonLoopbackBind: true,
	}
	if err := s.SetMCPNetworkSettings(ctx, custom); err != nil {
		t.Fatalf("SetMCPNetworkSettings: %v", err)
	}

	got, err := s.GetMCPNetworkSettings(ctx)
	if err != nil {
		t.Fatalf("GetMCPNetworkSettings(saved): %v", err)
	}
	if !reflect.DeepEqual(got, custom) {
		t.Fatalf("GetMCPNetworkSettings(saved) = %+v, want %+v", got, custom)
	}

	// Verify nil slices serialize and deserialize as non-nil []string{}.
	if err := s.SetMCPNetworkSettings(ctx, MCPNetworkSettings{
		ListenAddr: "127.0.0.1:18765",
		AutoStart:  true,
	}); err != nil {
		t.Fatalf("SetMCPNetworkSettings(nil slices): %v", err)
	}
	gotEmpty, err := s.GetMCPNetworkSettings(ctx)
	if err != nil {
		t.Fatalf("GetMCPNetworkSettings(nil slices): %v", err)
	}
	if gotEmpty.AllowedHosts == nil || len(gotEmpty.AllowedHosts) != 0 {
		t.Fatalf("AllowedHosts = %#v, want non-nil empty slice", gotEmpty.AllowedHosts)
	}
	if gotEmpty.AllowedOrigins == nil || len(gotEmpty.AllowedOrigins) != 0 {
		t.Fatalf("AllowedOrigins = %#v, want non-nil empty slice", gotEmpty.AllowedOrigins)
	}
}
