package app

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"noone/internal/store"
)

func TestMCPNetworkSettingsValidationNormalizationAndAudit(t *testing.T) {
	ctx := context.Background()
	svc, err := Open(Options{WorkspaceDir: t.TempDir()})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = svc.Close() }()

	// Default settings on fresh workspace
	def, err := svc.GetMCPNetworkSettings(ctx)
	if err != nil {
		t.Fatalf("GetMCPNetworkSettings: %v", err)
	}
	if !reflect.DeepEqual(def, store.DefaultMCPNetworkSettings()) {
		t.Fatalf("default = %+v, want %+v", def, store.DefaultMCPNetworkSettings())
	}

	// HasActiveMCPToken transitions
	hasToken, err := svc.HasActiveMCPToken(ctx)
	if err != nil || hasToken {
		t.Fatalf("HasActiveMCPToken(unconfigured) = %v, %v; want false, nil", hasToken, err)
	}
	if _, err := svc.RotateMCPKey(ctx); err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}
	hasToken, err = svc.HasActiveMCPToken(ctx)
	if err != nil || !hasToken {
		t.Fatalf("HasActiveMCPToken(active) = %v, %v; want true, nil", hasToken, err)
	}
	if _, err := svc.SetMCPKeyStatus(ctx, "disabled"); err != nil {
		t.Fatalf("SetMCPKeyStatus(disabled): %v", err)
	}
	hasToken, err = svc.HasActiveMCPToken(ctx)
	if err != nil || hasToken {
		t.Fatalf("HasActiveMCPToken(disabled) = %v, %v; want false, nil", hasToken, err)
	}
	if _, err := svc.SetMCPKeyStatus(ctx, "active"); err != nil {
		t.Fatalf("SetMCPKeyStatus(active): %v", err)
	}

	// Invalid listen_addr cases
	for _, badAddr := range []string{
		"",
		"127.0.0.1",
		":18765",
		"127.0.0.1:70000",
		"127.0.0.1:-1",
		"127.0.0.1:abc",
	} {
		_, err := svc.UpdateMCPNetworkSettings(ctx, store.MCPNetworkSettings{
			ListenAddr: badAddr,
			AutoStart:  true,
		})
		if !errors.Is(err, ErrInvalidInput) {
			t.Errorf("UpdateMCPNetworkSettings(ListenAddr=%q) err = %v, want ErrInvalidInput", badAddr, err)
		}
	}

	// Non-loopback without allow_non_loopback_bind is rejected with exact message
	_, err = svc.UpdateMCPNetworkSettings(ctx, store.MCPNetworkSettings{
		ListenAddr:           "172.17.0.1:18765",
		AutoStart:            true,
		AllowNonLoopbackBind: false,
	})
	if !errors.Is(err, ErrInvalidInput) || !strings.Contains(err.Error(), `non-loopback listen address "172.17.0.1:18765" requires allow_non_loopback_bind`) {
		t.Fatalf("expected non-loopback rejection, got %v", err)
	}

	// Wildcard with allow_non_loopback_bind requires allow_container_hosts or allowed_hosts
	for _, wildcard := range []string{"0.0.0.0:18765", "[::]:18765"} {
		_, err := svc.UpdateMCPNetworkSettings(ctx, store.MCPNetworkSettings{
			ListenAddr:           wildcard,
			AutoStart:            true,
			AllowNonLoopbackBind: true,
		})
		if !errors.Is(err, ErrInvalidInput) || !strings.Contains(err.Error(), "wildcard non-loopback listen address requires explicit allowed_hosts or allow_container_hosts") {
			t.Errorf("wildcard %q without allowlist err = %v, want wildcard allowlist error", wildcard, err)
		}
	}

	// Invalid AllowedHosts entries
	for _, badHost := range []string{
		"http://host.docker.internal",
		"host.docker.internal:18765",
		"[::1]:18765",
		"*.docker.internal",
		"host/path",
		"host name",
		"host\x00name",
		"host\nname",
	} {
		_, err := svc.UpdateMCPNetworkSettings(ctx, store.MCPNetworkSettings{
			ListenAddr:   "127.0.0.1:18765",
			AutoStart:    true,
			AllowedHosts: []string{badHost},
		})
		if !errors.Is(err, ErrInvalidInput) {
			t.Errorf("AllowedHosts=[%q] err = %v, want ErrInvalidInput", badHost, err)
		}
	}

	// Invalid AllowedOrigins entries
	for _, badOrigin := range []string{
		"ws://localhost:3000",
		"file://localhost",
		"http://example.com/mcp",
		"http://example.com?foo=bar",
		"http://example.com#frag",
		"http://user:pass@example.com",
		"http://*.example.com",
		"not-a-url",
	} {
		_, err := svc.UpdateMCPNetworkSettings(ctx, store.MCPNetworkSettings{
			ListenAddr:     "127.0.0.1:18765",
			AutoStart:      true,
			AllowedOrigins: []string{badOrigin},
		})
		if !errors.Is(err, ErrInvalidInput) {
			t.Errorf("AllowedOrigins=[%q] err = %v, want ErrInvalidInput", badOrigin, err)
		}
	}

	// Valid loopback update (HighRisk=false) + normalization
	updatedLoopback, err := svc.UpdateMCPNetworkSettings(ctx, store.MCPNetworkSettings{
		ListenAddr:           "LOCALHOST:18765",
		AutoStart:            false,
		AllowContainerHosts:  true,
		AllowedHosts:         []string{" My-Bridge.Local ", "[FD00::1]", "my-bridge.local", "fd00:0::1"},
		AllowedOrigins:       []string{"HTTP://Host.Docker.Internal:3000/", "https://DEV.EXAMPLE.COM", "http://host.docker.internal:3000"},
		AllowNonLoopbackBind: false,
	})
	if err != nil {
		t.Fatalf("UpdateMCPNetworkSettings(loopback): %v", err)
	}
	if updatedLoopback.ListenAddr != "localhost:18765" {
		t.Fatalf("ListenAddr = %q, want localhost:18765", updatedLoopback.ListenAddr)
	}
	wantHosts := []string{"my-bridge.local", "fd00::1"}
	if !reflect.DeepEqual(updatedLoopback.AllowedHosts, wantHosts) {
		t.Fatalf("AllowedHosts = %v, want %v", updatedLoopback.AllowedHosts, wantHosts)
	}
	wantOrigins := []string{"http://host.docker.internal:3000", "https://dev.example.com"}
	if !reflect.DeepEqual(updatedLoopback.AllowedOrigins, wantOrigins) {
		t.Fatalf("AllowedOrigins = %v, want %v", updatedLoopback.AllowedOrigins, wantOrigins)
	}

	// Check audit entry HighRisk=false for loopback bind
	entries, err := svc.ListActivityFiltered(ctx, store.ActivityFilter{Action: "settings.mcp_network.update", Limit: 10})
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected 1 settings.mcp_network.update audit entry, got %d (err=%v)", len(entries), err)
	}
	if entries[0].Details == nil || entries[0].Details.HighRisk {
		t.Fatalf("expected HighRisk=false for loopback update, got %+v", entries[0].Details)
	}

	// Valid non-loopback wildcard update (HighRisk=true)
	updatedBridge, err := svc.UpdateMCPNetworkSettings(ctx, store.MCPNetworkSettings{
		ListenAddr:           "0.0.0.0:18765",
		AutoStart:            true,
		AllowContainerHosts:  true,
		AllowNonLoopbackBind: true,
	})
	if err != nil {
		t.Fatalf("UpdateMCPNetworkSettings(wildcard+container): %v", err)
	}
	if updatedBridge.ListenAddr != "0.0.0.0:18765" || !updatedBridge.AllowNonLoopbackBind {
		t.Fatalf("unexpected updatedBridge: %+v", updatedBridge)
	}

	entries, err = svc.ListActivityFiltered(ctx, store.ActivityFilter{Action: "settings.mcp_network.update", Limit: 10})
	if err != nil || len(entries) != 2 {
		t.Fatalf("expected 2 settings.mcp_network.update audit entries, got %d (err=%v)", len(entries), err)
	}
	if entries[0].Details == nil || !entries[0].Details.HighRisk {
		t.Fatalf("expected HighRisk=true for non-loopback update, got %+v", entries[0].Details)
	}

	// PersistMCPListenAddr: ignores :0, updates non-zero valid port
	if err := svc.PersistMCPListenAddr(ctx, "127.0.0.1:0"); err != nil {
		t.Fatalf("PersistMCPListenAddr(:0): %v", err)
	}
	afterZero, _ := svc.GetMCPNetworkSettings(ctx)
	if afterZero.ListenAddr != "0.0.0.0:18765" {
		t.Fatalf("PersistMCPListenAddr(:0) overwrote ListenAddr to %q", afterZero.ListenAddr)
	}

	if err := svc.PersistMCPListenAddr(ctx, "127.0.0.1:19123"); err != nil {
		t.Fatalf("PersistMCPListenAddr(19123): %v", err)
	}
	afterNonZero, _ := svc.GetMCPNetworkSettings(ctx)
	if afterNonZero.ListenAddr != "127.0.0.1:19123" {
		t.Fatalf("ListenAddr after PersistMCPListenAddr = %q, want 127.0.0.1:19123", afterNonZero.ListenAddr)
	}
}
