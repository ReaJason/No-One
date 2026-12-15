package store

import (
	"context"
	"path/filepath"
	"testing"

	"noone/internal/comm/handshake"
)

func TestNNEP2SchemaCapabilitiesAndCausalAuditHashChain(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "nnep2.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	// 1. Seeded capability_registry
	capsList, err := s.ListCapabilities(ctx)
	if err != nil {
		t.Fatalf("ListCapabilities: %v", err)
	}
	if len(capsList) < 6 {
		t.Fatalf("expected >= 6 builtin capabilities, got %d", len(capsList))
	}

	// 2. Site capabilities_json persistence & lifecycle status
	err = s.CreateSite(ctx, Site{
		ID:            "s-cap",
		Name:          "Cap Site",
		Runtime:       "java",
		CredentialRef: "noone:site:s-cap",
		SiteBaseIDHex: "0102030405060708090a0b0c",
		MountType:     "servlet_filter",
		EnvTags:       []string{"lab", "blue"},
		CreatedAt:     "2026-12-14T00:00:00Z",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	ec := &handshake.EndpointCapabilities{
		Status:         "ok",
		BootInstanceID: "boot-abc",
		Runtime:        handshake.RuntimeInfo{Language: "java", Version: "17.0.17", WorkerModel: "resident", Reactive: true},
		Capabilities:   handshake.Capabilities{MemoryResident: true, LocalCacheStore: handshake.CacheCollectibleLoader, WebSocketUpgrade: true},
		BuiltinAPIs:    []string{"sys.env_probe", "fs.stat_read", "log.tail"},
	}
	if err := s.UpdateSiteCapabilities(ctx, "s-cap", ec); err != nil {
		t.Fatalf("UpdateSiteCapabilities: %v", err)
	}
	if err := s.SetSiteLifecycleStatus(ctx, "s-cap", "revoked"); err != nil {
		t.Fatalf("SetSiteLifecycleStatus: %v", err)
	}

	got, err := s.GetSite(ctx, "s-cap")
	if err != nil {
		t.Fatalf("GetSite: %v", err)
	}
	if got.SiteBaseIDHex != "0102030405060708090a0b0c" || got.MountType != "servlet_filter" || got.LifecycleStatus != "revoked" {
		t.Fatalf("site metadata mismatch: %+v", got)
	}
	if got.Capabilities == nil || !got.Capabilities.Runtime.Reactive || got.Capabilities.BootInstanceID != "boot-abc" {
		t.Fatalf("site capabilities mismatch: %+v", got.Capabilities)
	}

	// 3. Causal audit hash chain verification + tamper detection
	for i, action := range []string{"site.create", "site.check_connection", "file.read"} {
		err := s.AppendActivity(ctx, ActivityEntry{
			ID:           "act-" + string(rune('1'+i)),
			CreatedAt:    "2026-12-14T00:00:0" + string(rune('1'+i)) + "Z",
			ActorType:    "admin",
			RequestID:    "req-" + string(rune('1'+i)),
			Action:       action,
			TargetSiteID: "s-cap",
			Decision:     "allow",
			ResultCode:   "ok",
		})
		if err != nil {
			t.Fatalf("AppendActivity %d: %v", i, err)
		}
	}
	count, err := s.VerifyCausalAuditChain(ctx)
	if err != nil || count != 3 {
		t.Fatalf("VerifyCausalAuditChain: count=%d err=%v", count, err)
	}

	// Tamper with middle record and confirm hash chain catches it
	if _, err := s.db.Exec(`UPDATE causal_audit_logs SET action = 'tampered.action' WHERE seq_id = 2`); err != nil {
		t.Fatalf("tamper update: %v", err)
	}
	if _, err := s.VerifyCausalAuditChain(ctx); err == nil {
		t.Fatal("expected VerifyCausalAuditChain to detect tampered record")
	}

	// 4. MemoryStreamRouter
	router := NewMemoryStreamRouter()
	router.Bind("s-cap", "local", "websocket")
	node, tr, ok := router.Lookup("s-cap")
	if !ok || node != "local" || tr != "websocket" {
		t.Fatalf("StreamRouter lookup mismatch: %v %s %s", ok, node, tr)
	}
	router.Unbind("s-cap")
	if _, _, ok := router.Lookup("s-cap"); ok {
		t.Fatal("expected unbound site to be absent")
	}
}

func TestNNEP2SiteBaseIDUniquenessAndStatusConstraints(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "constraints.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	// Multiple sites without an assigned site_base_id_hex remain allowed for legacy compatibility.
	for _, id := range []string{"s-empty-1", "s-empty-2"} {
		if err := s.CreateSite(ctx, Site{
			ID: id, Name: id, Runtime: "php", CredentialRef: "noone:site:" + id, CreatedAt: "2026-12-15T00:00:00Z",
		}); err != nil {
			t.Fatalf("CreateSite(%s): %v", id, err)
		}
	}

	// Non-empty site_base_id_hex is normalized to lowercase and enforced unique by partial unique index.
	if err := s.CreateSite(ctx, Site{
		ID: "s-id-1", Name: "One", Runtime: "java", CredentialRef: "noone:site:s-id-1",
		SiteBaseIDHex: "AABBCCDDEEFF001122334455", CreatedAt: "2026-12-15T00:00:00Z",
	}); err != nil {
		t.Fatalf("CreateSite(s-id-1): %v", err)
	}
	got, err := s.GetSite(ctx, "s-id-1")
	if err != nil || got.SiteBaseIDHex != "aabbccddeeff001122334455" {
		t.Fatalf("GetSite(s-id-1) = %+v, err=%v", got, err)
	}
	if err := s.CreateSite(ctx, Site{
		ID: "s-id-2", Name: "Dup", Runtime: "java", CredentialRef: "noone:site:s-id-2",
		SiteBaseIDHex: "aabbccddeeff001122334455", CreatedAt: "2026-12-15T00:00:00Z",
	}); err == nil {
		t.Fatal("expected duplicate non-empty site_base_id_hex to be rejected")
	}

	// Invalid lifecycle status is rejected by CreateSite, SetSiteLifecycleStatus, and raw SQLite triggers/CHECK.
	if err := s.CreateSite(ctx, Site{
		ID: "s-bad-status", Name: "Bad", Runtime: "php", CredentialRef: "noone:site:s-bad-status",
		LifecycleStatus: "bogus", CreatedAt: "2026-12-15T00:00:00Z",
	}); err == nil {
		t.Fatal("expected CreateSite with invalid status to fail")
	}
	if err := s.SetSiteLifecycleStatus(ctx, "s-id-1", "bogus"); err == nil {
		t.Fatal("expected SetSiteLifecycleStatus with invalid status to fail")
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE sites SET status = 'bogus' WHERE id = 's-id-1'`); err == nil {
		t.Fatal("expected direct SQL UPDATE with invalid sites.status to be rejected by DB constraint")
	}
}
