package store

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"noone/internal/comm/handshake"
)

func TestCapabilityAndAuditSchemaHashChain(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "capability_audit.db"))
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
}

func TestSiteBaseIDUniquenessAndStatusConstraints(t *testing.T) {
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

func TestSitePreferredStreamModePersistenceAndMigration(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "stream_pref.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	if err := s.CreateSite(ctx, Site{
		ID:            "s-pref",
		Name:          "Stream Pref Site",
		Runtime:       "java",
		Endpoint:      "http://127.0.0.1:8080/agent",
		CredentialRef: "noone:site:s-pref",
		CreatedAt:     "2026-12-16T00:00:00Z",
	}); err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	if err := s.SetSitePreferredStreamMode(ctx, "s-pref", "invalid_mode"); err == nil {
		t.Fatal("expected SetSitePreferredStreamMode to reject invalid mode")
	}
	if err := s.SetSitePreferredStreamMode(ctx, "missing", "auto"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SetSitePreferredStreamMode(missing) = %v, want ErrNotFound", err)
	}
	if err := s.SetSitePreferredStreamMode(ctx, "s-pref", "auto"); err != nil {
		t.Fatalf("SetSitePreferredStreamMode(auto): %v", err)
	}

	got, err := s.GetSite(ctx, "s-pref")
	if err != nil || got.PreferredStreamMode != "auto" {
		t.Fatalf("GetSite after set auto: site=%+v err=%v", got, err)
	}

	// Updating regular site config must preserve preferred_stream_mode.
	got.Name = "Renamed Site"
	if err := s.UpdateSiteConfig(ctx, *got); err != nil {
		t.Fatalf("UpdateSiteConfig: %v", err)
	}
	got, err = s.GetSite(ctx, "s-pref")
	if err != nil || got.PreferredStreamMode != "auto" || got.Name != "Renamed Site" {
		t.Fatalf("GetSite after UpdateSiteConfig: site=%+v err=%v", got, err)
	}

	sites, err := s.ListSites(ctx, true)
	if err != nil || len(sites) != 1 || sites[0].PreferredStreamMode != "auto" {
		t.Fatalf("ListSites: sites=%+v err=%v", sites, err)
	}

	if err := s.SetSitePreferredStreamMode(ctx, "s-pref", string(handshake.TransportHTTPDuplex)); err != nil {
		t.Fatalf("SetSitePreferredStreamMode(http_duplex): %v", err)
	}
	got, err = s.GetSite(ctx, "s-pref")
	if err != nil || got.PreferredStreamMode != string(handshake.TransportHTTPDuplex) {
		t.Fatalf("GetSite after set http_duplex: site=%+v err=%v", got, err)
	}

	if err := s.SetSitePreferredStreamMode(ctx, "s-pref", ""); err != nil {
		t.Fatalf("SetSitePreferredStreamMode(clear): %v", err)
	}
	got, err = s.GetSite(ctx, "s-pref")
	if err != nil || got.PreferredStreamMode != "" {
		t.Fatalf("GetSite after clear: site=%+v err=%v", got, err)
	}

	// Simulate an existing v8 DB that predates preferred_stream_mode column.
	if _, err := s.db.Exec(`ALTER TABLE sites DROP COLUMN preferred_stream_mode`); err != nil {
		t.Fatalf("drop preferred_stream_mode: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened, err := Open(dbPath)
	if err != nil {
		t.Fatalf("reopen Open: %v", err)
	}
	defer reopened.Close()

	got, err = reopened.GetSite(ctx, "s-pref")
	if err != nil || got.PreferredStreamMode != "" {
		t.Fatalf("GetSite after additive migration: site=%+v err=%v", got, err)
	}
	if err := reopened.SetSitePreferredStreamMode(ctx, "s-pref", string(handshake.TransportWebSocket)); err != nil {
		t.Fatalf("SetSitePreferredStreamMode after reopen: %v", err)
	}
	got, err = reopened.GetSite(ctx, "s-pref")
	if err != nil || got.PreferredStreamMode != string(handshake.TransportWebSocket) {
		t.Fatalf("GetSite after reopen set: site=%+v err=%v", got, err)
	}
}

func TestMCPSitePermissionCorruptJSONFailsClosed(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "mcp_perm_corrupt.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	if err := s.CreateSite(ctx, Site{
		ID:            "s-perm",
		Name:          "Perm Site",
		Runtime:       "php",
		CredentialRef: "noone:site:s-perm",
		CreatedAt:     "2026-12-16T00:00:00Z",
	}); err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	// Valid explicit empty array preserves unrestricted roots semantics.
	if err := s.UpsertMCPSitePermission(ctx, MCPSitePermission{
		SiteID:       "s-perm",
		Scopes:       []string{"file:read"},
		AllowedRoots: []string{},
		UpdatedAt:    "2026-12-16T00:00:00Z",
	}); err != nil {
		t.Fatalf("UpsertMCPSitePermission: %v", err)
	}
	got, err := s.GetMCPSitePermission(ctx, "s-perm")
	if err != nil {
		t.Fatalf("GetMCPSitePermission valid empty roots: %v", err)
	}
	if got.AllowedRoots == nil || len(got.AllowedRoots) != 0 {
		t.Fatalf("expected non-nil empty AllowedRoots, got %#v", got.AllowedRoots)
	}

	// Corrupt allowed_roots_json must fail closed instead of degenerating to unrestricted [].
	for _, bad := range []string{"{broken", "null", `"not-an-array"`} {
		if _, err := s.db.Exec(`UPDATE mcp_site_permissions SET allowed_roots_json = ? WHERE site_id = 's-perm'`, bad); err != nil {
			t.Fatalf("corrupt update (%s): %v", bad, err)
		}
		if _, err := s.GetMCPSitePermission(ctx, "s-perm"); err == nil {
			t.Fatalf("GetMCPSitePermission accepted corrupt allowed_roots_json=%q", bad)
		}
		if _, err := s.ListMCPSitePermissions(ctx); err == nil {
			t.Fatalf("ListMCPSitePermissions accepted corrupt allowed_roots_json=%q", bad)
		}
	}

	// Restore valid roots and corrupt scopes_json.
	if _, err := s.db.Exec(`UPDATE mcp_site_permissions SET allowed_roots_json = '["/srv"]', scopes_json = '{broken' WHERE site_id = 's-perm'`); err != nil {
		t.Fatalf("corrupt scopes update: %v", err)
	}
	if _, err := s.GetMCPSitePermission(ctx, "s-perm"); err == nil {
		t.Fatal("GetMCPSitePermission accepted corrupt scopes_json")
	}
}

func TestAppendActivityAtomicWithCausalAudit(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "atomic_audit.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	if _, err := s.db.Exec(`
		CREATE TRIGGER fail_causal_audit_insert
		BEFORE INSERT ON causal_audit_logs
		BEGIN
			SELECT RAISE(ABORT, 'simulated causal audit failure');
		END;
	`); err != nil {
		t.Fatalf("create trigger: %v", err)
	}

	err = s.AppendActivity(ctx, ActivityEntry{
		ID:         "act-atomic-1",
		CreatedAt:  "2026-12-16T00:00:00Z",
		ActorType:  "admin",
		RequestID:  "req-atomic-1",
		Action:     "site.create",
		Decision:   "allow",
		ResultCode: "ok",
	})
	if err == nil {
		t.Fatal("expected AppendActivity to fail when causal_audit_logs insert fails")
	}

	var actCount, auditCount int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM activity_log`).Scan(&actCount); err != nil {
		t.Fatalf("count activity_log: %v", err)
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM causal_audit_logs`).Scan(&auditCount); err != nil {
		t.Fatalf("count causal_audit_logs: %v", err)
	}
	if actCount != 0 || auditCount != 0 {
		t.Fatalf("expected rollback to keep both tables empty, got activity_log=%d causal_audit_logs=%d", actCount, auditCount)
	}
}

func upsertTestCapability(ctx context.Context, s *Store, entry CapabilityRegistryEntry) error {
	if strings.TrimSpace(entry.PluginID) == "" || strings.TrimSpace(entry.Version) == "" {
		return errors.New("store: plugin_id and version are required")
	}
	if strings.TrimSpace(entry.AIToolSchemaJSON) == "" {
		entry.AIToolSchemaJSON = "{}"
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO capability_registry
		 (plugin_id, version, risk_level, execution_mode, required_capabilities, supported_runtimes, ai_tool_schema_json)
		 VALUES (?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(plugin_id, version) DO UPDATE SET
		   risk_level = excluded.risk_level,
		   execution_mode = excluded.execution_mode,
		   required_capabilities = excluded.required_capabilities,
		   supported_runtimes = excluded.supported_runtimes,
		   ai_tool_schema_json = excluded.ai_tool_schema_json`,
		entry.PluginID, entry.Version, entry.RiskLevel, entry.ExecutionMode,
		encodeStringSliceJSON(entry.RequiredCapabilities),
		encodeStringSliceJSON(entry.SupportedRuntimes),
		entry.AIToolSchemaJSON,
	)
	return err
}

func TestSeedBuiltinCapabilitiesPrunesStaleVersionsAndPreservesCustomEntries(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "cap_upgrade.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := upsertTestCapability(ctx, s, CapabilityRegistryEntry{
		PluginID: "fs.manager", Version: "1.1.0",
		RiskLevel: "mutating", ExecutionMode: "in_process_payload",
		SupportedRuntimes: []string{"php"},
		AIToolSchemaJSON:  `{"type":"object"}`,
	}); err != nil {
		t.Fatalf("seed stale fs.manager: %v", err)
	}
	if err := upsertTestCapability(ctx, s, CapabilityRegistryEntry{
		PluginID: "custom.audit_probe", Version: "0.3.0",
		RiskLevel: "read_only", ExecutionMode: "in_process_payload",
		SupportedRuntimes: []string{"nodejs"},
		AIToolSchemaJSON:  `{"type":"object"}`,
	}); err != nil {
		t.Fatalf("seed custom capability: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Reopen: %v", err)
	}
	defer reopened.Close()

	caps, err := reopened.ListCapabilities(ctx)
	if err != nil {
		t.Fatalf("ListCapabilities: %v", err)
	}
	var fsVersions []string
	foundCustom := false
	for _, c := range caps {
		if c.PluginID == "fs.manager" {
			fsVersions = append(fsVersions, c.Version)
		}
		if c.PluginID == "custom.audit_probe" && c.Version == "0.3.0" {
			foundCustom = true
		}
	}
	if len(fsVersions) != 1 || fsVersions[0] != "1.3.0" {
		t.Fatalf("fs.manager versions after reopen = %v, want [1.3.0]", fsVersions)
	}
	if !foundCustom {
		t.Fatal("custom capability custom.audit_probe@0.3.0 was removed during builtin capability seeding")
	}
}
