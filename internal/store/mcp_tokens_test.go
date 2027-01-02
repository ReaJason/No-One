package store

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
)

func TestMCPTokensMigrationSyncAndCRUD(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "mcp_tokens.db")

	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	// Simulate legacy v20 database with mcp_config(id=1) populated and mcp_tokens dropped.
	rot := "2026-02-01T00:00:00Z"
	lastUsed := "2026-02-02T00:00:00Z"
	if _, err := s.db.Exec(`
		DROP TABLE mcp_tokens;
		INSERT INTO mcp_config (id, token, token_hash, status, created_at, rotated_at, last_used_at)
		VALUES (1, 'noone_legacy_secret', 'legacy_hash_123', 'active', '2026-01-01T00:00:00Z', ?, ?);
		PRAGMA user_version = 20;
	`, rot, lastUsed); err != nil {
		t.Fatalf("seed legacy mcp_config: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close before reopen: %v", err)
	}

	reopened, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open after downgrade to v20: %v", err)
	}
	defer func() { _ = reopened.Close() }()

	primary, err := reopened.GetMCPToken(ctx, PrimaryMCPTokenID)
	if err != nil {
		t.Fatalf("GetMCPToken(platform): %v", err)
	}
	if !primary.IsPrimary || primary.Name != PrimaryMCPTokenName {
		t.Fatalf("unexpected primary metadata: %+v", primary)
	}
	if primary.Token != "noone_legacy_secret" || primary.TokenHash != "legacy_hash_123" || primary.Status != MCPTokenStatusActive {
		t.Fatalf("unexpected primary secret/status: %+v", primary)
	}
	if primary.GrantMode != MCPGrantModeSitePolicy || primary.SiteScope != MCPSiteScopeAll {
		t.Fatalf("unexpected primary grant_mode/site_scope: %+v", primary)
	}
	wantControlScopes := []string{
		"site:read", "site:connect", "site:manage", "site:share", "traffic:read", "tunnel:manage", "mcp:token_issue",
	}
	if !reflect.DeepEqual(primary.ControlScopes, wantControlScopes) {
		t.Fatalf("primary ControlScopes = %v, want %v", primary.ControlScopes, wantControlScopes)
	}
	if primary.RotatedAt == nil || *primary.RotatedAt != rot || primary.LastUsedAt == nil || *primary.LastUsedAt != lastUsed {
		t.Fatalf("primary timestamps mismatch: rotated=%v lastUsed=%v", primary.RotatedAt, primary.LastUsedAt)
	}

	byHash, err := reopened.GetMCPTokenByHash(ctx, "legacy_hash_123")
	if err != nil || byHash.ID != PrimaryMCPTokenID {
		t.Fatalf("GetMCPTokenByHash = %+v, %v", byHash, err)
	}

	// Verify SetMCPConfigStatus & UpsertMCPConfig synchronize with primary row in mcp_tokens.
	if err := reopened.SetMCPConfigStatus(ctx, MCPTokenStatusDisabled); err != nil {
		t.Fatalf("SetMCPConfigStatus(disabled): %v", err)
	}
	primaryAfterDisable, err := reopened.GetMCPToken(ctx, PrimaryMCPTokenID)
	if err != nil || primaryAfterDisable.Status != MCPTokenStatusDisabled {
		t.Fatalf("primary status after SetMCPConfigStatus = %+v, %v", primaryAfterDisable, err)
	}

	// Verify SetMCPTokenStatus & RotateMCPTokenSecret synchronize back to mcp_config.
	if err := reopened.SetMCPTokenStatus(ctx, PrimaryMCPTokenID, MCPTokenStatusActive); err != nil {
		t.Fatalf("SetMCPTokenStatus(active): %v", err)
	}
	cfgAfterEnable, err := reopened.GetMCPConfig(ctx)
	if err != nil || cfgAfterEnable.Status != MCPTokenStatusActive {
		t.Fatalf("mcp_config after SetMCPTokenStatus = %+v, %v", cfgAfterEnable, err)
	}

	rotTok, err := reopened.RotateMCPTokenSecret(ctx, PrimaryMCPTokenID, "noone_rot_secret", "rot_hash_456", "2026-03-01T00:00:00Z")
	if err != nil || rotTok.Token != "noone_rot_secret" {
		t.Fatalf("RotateMCPTokenSecret(platform): %+v, %v", rotTok, err)
	}
	cfgAfterRotate, err := reopened.GetMCPConfig(ctx)
	if err != nil || cfgAfterRotate.Token != "noone_rot_secret" || cfgAfterRotate.TokenHash != "rot_hash_456" {
		t.Fatalf("mcp_config after RotateMCPTokenSecret = %+v, %v", cfgAfterRotate, err)
	}

	// Create named orchestrator token + child sub-token and test AppendMCPTokenAllowedSite & cascading delete.
	orch := MCPToken{
		ID:                   "tok_orch_1",
		Name:                 "Orchestrator A",
		Token:                "noone_orch_secret",
		TokenHash:            "orch_hash_1",
		Status:               MCPTokenStatusActive,
		GrantMode:            MCPGrantModeTokenDirect,
		SiteScope:            MCPSiteScopeSites,
		AllowedGroupIDs:      []string{},
		AllowedSiteIDs:       []string{"site_1"},
		ControlScopes:        []string{"site:connect", "mcp:token_issue"},
		PluginScopes:         []string{"cmd:exec", "file:read"},
		AllowedRoots:         []string{"/var/www"},
		AutoBindCreatedSites: true,
		CreatedAt:            "2026-03-02T00:00:00Z",
	}
	if err := reopened.CreateMCPToken(ctx, orch); err != nil {
		t.Fatalf("CreateMCPToken(orch): %v", err)
	}

	if err := reopened.AppendMCPTokenAllowedSite(ctx, orch.ID, "site_2"); err != nil {
		t.Fatalf("AppendMCPTokenAllowedSite: %v", err)
	}
	if err := reopened.AppendMCPTokenAllowedSite(ctx, orch.ID, "site_1"); err != nil {
		t.Fatalf("AppendMCPTokenAllowedSite(idempotent): %v", err)
	}
	orchReloaded, err := reopened.GetMCPToken(ctx, orch.ID)
	if err != nil || !reflect.DeepEqual(orchReloaded.AllowedSiteIDs, []string{"site_1", "site_2"}) {
		t.Fatalf("AllowedSiteIDs after append = %+v, %v", orchReloaded, err)
	}

	parentID := orch.ID
	exp := "2026-03-02T01:00:00Z"
	sub := MCPToken{
		ID:             "tok_sub_1",
		Name:           "Worker Sub 1",
		ParentTokenID:  &parentID,
		Token:          "noone_sub_secret",
		TokenHash:      "sub_hash_1",
		Status:         MCPTokenStatusActive,
		GrantMode:      MCPGrantModeTokenDirect,
		SiteScope:      MCPSiteScopeSites,
		AllowedSiteIDs: []string{"site_1"},
		ControlScopes:  []string{"site:connect"},
		PluginScopes:   []string{"cmd:exec"},
		AllowedRoots:   []string{"/var/www/app"},
		ExpiresAt:      &exp,
		CreatedAt:      "2026-03-02T00:05:00Z",
	}
	if err := reopened.CreateMCPToken(ctx, sub); err != nil {
		t.Fatalf("CreateMCPToken(sub): %v", err)
	}

	subs, err := reopened.ListMCPSubTokens(ctx, orch.ID)
	if err != nil || len(subs) != 1 || subs[0].ID != sub.ID {
		t.Fatalf("ListMCPSubTokens = %+v, %v", subs, err)
	}

	allToks, err := reopened.ListMCPTokens(ctx)
	if err != nil || len(allToks) != 3 || !allToks[0].IsPrimary {
		t.Fatalf("ListMCPTokens = %+v, %v", allToks, err)
	}

	if err := reopened.DeleteMCPToken(ctx, orch.ID); err != nil {
		t.Fatalf("DeleteMCPToken(orch): %v", err)
	}
	if _, err := reopened.GetMCPToken(ctx, orch.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected parent deleted, got %v", err)
	}
	if _, err := reopened.GetMCPToken(ctx, sub.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected child sub-token deleted with parent, got %v", err)
	}
}
