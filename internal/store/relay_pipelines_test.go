package store

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"noone/internal/comm/relay"
)

func TestSchema19To20MigrationAddsRelayPipelinesAndColumns(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "schema19-to-20.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open initial: %v", err)
	}
	if err := s.CreateSite(ctx, Site{
		ID:            "s19",
		Name:          "Legacy Schema19 Site",
		Runtime:       "php",
		Endpoint:      "http://127.0.0.1:8080/app.php",
		PSKHex:        strings.Repeat("ab", 32),
		CredentialRef: "noone:site:s19",
		CreatedAt:     "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatalf("CreateSite s19: %v", err)
	}

	// Simulate a Schema 19 database prior to relay_pipelines.
	if _, err := s.db.Exec(`PRAGMA foreign_keys = OFF;`); err != nil {
		t.Fatalf("disable fk: %v", err)
	}
	if _, err := s.db.Exec(`DROP INDEX IF EXISTS idx_sites_relay_pipeline_id`); err != nil {
		t.Fatalf("drop idx: %v", err)
	}
	for _, col := range []string{"relay_pipeline_id", "relay_vars_json"} {
		if _, err := s.db.Exec(`ALTER TABLE sites DROP COLUMN ` + col); err != nil {
			t.Fatalf("drop column %s: %v", col, err)
		}
	}
	if _, err := s.db.Exec(`DROP TABLE IF EXISTS relay_pipelines`); err != nil {
		t.Fatalf("drop relay_pipelines: %v", err)
	}
	if _, err := s.db.Exec(`PRAGMA user_version = 19`); err != nil {
		t.Fatalf("set user_version=19: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Reopen Schema 19->20: %v", err)
	}
	defer reopened.Close()

	ver, err := reopened.UserVersion()
	if err != nil || ver != SchemaVersion {
		t.Fatalf("UserVersion = %d (err=%v), want %d", ver, err, SchemaVersion)
	}

	site, err := reopened.GetSite(ctx, "s19")
	if err != nil {
		t.Fatalf("GetSite s19 after migration: %v", err)
	}
	if site.RelayPipelineID != "" || site.RelayPipeline != nil || len(site.RelayVars) != 0 {
		t.Fatalf("expected empty relay fields on migrated site, got id=%q rp=%v vars=%v", site.RelayPipelineID, site.RelayPipeline, site.RelayVars)
	}

	created, err := reopened.CreateRelayPipeline(ctx, relay.PipelineSpec{
		ID:          "rp-after-mig",
		Name:        "Post Migration Relay",
		Concurrency: relay.ConcurrencySerial,
	})
	if err != nil {
		t.Fatalf("CreateRelayPipeline after migration: %v", err)
	}
	site.RelayPipelineID = created.ID
	site.RelayVars = map[string]string{"token_path": "/csrf", "secret": "plaintext-secret-value"}
	if err := reopened.UpdateSiteConfig(ctx, *site); err != nil {
		t.Fatalf("UpdateSiteConfig with relay after migration: %v", err)
	}
	hydrated, err := reopened.GetSite(ctx, "s19")
	if err != nil {
		t.Fatalf("GetSite hydrated: %v", err)
	}
	if hydrated.RelayPipelineID != created.ID || hydrated.RelayPipeline == nil || hydrated.RelayPipeline.Name != "Post Migration Relay" {
		t.Fatalf("unexpected hydrated relay pipeline: id=%q rp=%+v", hydrated.RelayPipelineID, hydrated.RelayPipeline)
	}
	if hydrated.RelayVars["secret"] != "plaintext-secret-value" {
		t.Fatalf("relay_vars not preserved verbatim: %+v", hydrated.RelayVars)
	}
}

func TestRelayPipelinesStoreLifecycleAndRestrict(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "relay.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	builtins := relay.BuiltinPipelines()
	if err := s.SeedBuiltinRelayPipelines(ctx, builtins); err != nil {
		t.Fatalf("SeedBuiltinRelayPipelines first: %v", err)
	}

	custom, err := s.CreateRelayPipeline(ctx, relay.PipelineSpec{
		ID:          "rp-custom-1",
		Name:        "Custom CSRF Relay",
		Description: "Fetches CSRF token",
		Concurrency: relay.ConcurrencySerial,
		Inputs: []relay.InputFieldSpec{
			{Key: "token_url", Label: "Token URL", Required: true},
		},
	})
	if err != nil {
		t.Fatalf("CreateRelayPipeline: %v", err)
	}
	if custom.SpecHash == "" || custom.IsBuiltin {
		t.Fatalf("unexpected created custom pipeline: %+v", custom)
	}

	// Re-seeding built-ins must be idempotent and preserve custom pipelines.
	if err := s.SeedBuiltinRelayPipelines(ctx, builtins); err != nil {
		t.Fatalf("SeedBuiltinRelayPipelines second: %v", err)
	}
	listed, err := s.ListRelayPipelines(ctx)
	if err != nil {
		t.Fatalf("ListRelayPipelines: %v", err)
	}
	if len(listed) != len(builtins)+1 {
		t.Fatalf("ListRelayPipelines len = %d, want %d", len(listed), len(builtins)+1)
	}

	// Built-ins reject edit and delete.
	builtinID := builtins[0].ID
	if _, err := s.UpdateRelayPipeline(ctx, relay.PipelineSpec{
		ID:          builtinID,
		Name:        "Tampered Builtin",
		Concurrency: relay.ConcurrencySerial,
	}); !errors.Is(err, ErrBuiltinRelayPipeline) {
		t.Fatalf("UpdateRelayPipeline(builtin) err = %v, want ErrBuiltinRelayPipeline", err)
	}
	if err := s.DeleteRelayPipeline(ctx, builtinID); !errors.Is(err, ErrBuiltinRelayPipeline) {
		t.Fatalf("DeleteRelayPipeline(builtin) err = %v, want ErrBuiltinRelayPipeline", err)
	}

	// FindRelayPipelineByHash finds exact match.
	found, err := s.FindRelayPipelineByHash(ctx, custom.SpecHash)
	if err != nil || found.ID != custom.ID {
		t.Fatalf("FindRelayPipelineByHash = %+v err=%v, want %s", found, err, custom.ID)
	}

	// Bind a site to custom pipeline and verify SiteCount, ListSiteIDsByRelayPipeline, and ON DELETE RESTRICT.
	if err := s.CreateSite(ctx, Site{
		ID:              "site-relay-1",
		Name:            "Relay Bound Site",
		Runtime:         "php",
		Endpoint:        "http://127.0.0.1:8080/a.php",
		PSKHex:          strings.Repeat("11", 32),
		CredentialRef:   "ref-1",
		CredentialBound: true,
		CreatedAt:       "2026-01-01T00:00:00Z",
		RelayPipelineID: custom.ID,
		RelayVars:       map[string]string{"token_url": "/form"},
	}); err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	got, err := s.GetRelayPipeline(ctx, custom.ID)
	if err != nil || got.SiteCount != 1 {
		t.Fatalf("GetRelayPipeline site_count = %d (err=%v), want 1", got.SiteCount, err)
	}
	siteIDs, err := s.ListSiteIDsByRelayPipeline(ctx, custom.ID)
	if err != nil || len(siteIDs) != 1 || siteIDs[0] != "site-relay-1" {
		t.Fatalf("ListSiteIDsByRelayPipeline = %v err=%v, want [site-relay-1]", siteIDs, err)
	}

	// DeleteRelayPipeline rejects in-use pipeline with ErrRelayPipelineInUse.
	if err := s.DeleteRelayPipeline(ctx, custom.ID); !errors.Is(err, ErrRelayPipelineInUse) {
		t.Fatalf("DeleteRelayPipeline(in-use) err = %v, want ErrRelayPipelineInUse", err)
	}
	// Verify SQLite ON DELETE RESTRICT enforces FK constraint even on raw SQL DELETE.
	if _, rawErr := s.db.ExecContext(ctx, `DELETE FROM relay_pipelines WHERE id = ?`, custom.ID); rawErr == nil {
		t.Fatalf("expected raw SQL DELETE on referenced relay_pipeline to fail via ON DELETE RESTRICT")
	}

	// Custom pipeline CAN be updated in-place even while referenced by sites.
	updated, err := s.UpdateRelayPipeline(ctx, relay.PipelineSpec{
		ID:          custom.ID,
		Name:        "Custom CSRF Relay v2",
		Description: "Updated description",
		Concurrency: relay.ConcurrencyIndependent,
		Inputs: []relay.InputFieldSpec{
			{Key: "token_url", Label: "Token URL", Required: true},
		},
	})
	if err != nil {
		t.Fatalf("UpdateRelayPipeline in-place: %v", err)
	}
	if updated.SpecHash == custom.SpecHash || updated.SiteCount != 1 {
		t.Fatalf("expected updated SpecHash and SiteCount=1, got %+v", updated)
	}

	// Site read hydrates the updated pipeline spec automatically.
	reloadedSite, err := s.GetSite(ctx, "site-relay-1")
	if err != nil || reloadedSite.RelayPipeline == nil || reloadedSite.RelayPipeline.Name != "Custom CSRF Relay v2" {
		t.Fatalf("reloadedSite did not hydrate updated pipeline: %+v err=%v", reloadedSite, err)
	}

	// Unbind site, then deletion succeeds.
	reloadedSite.RelayPipelineID = ""
	reloadedSite.RelayVars = nil
	if err := s.UpdateSiteConfig(ctx, *reloadedSite); err != nil {
		t.Fatalf("UpdateSiteConfig unbind: %v", err)
	}
	if err := s.DeleteRelayPipeline(ctx, custom.ID); err != nil {
		t.Fatalf("DeleteRelayPipeline after unbind: %v", err)
	}
	if _, err := s.GetRelayPipeline(ctx, custom.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetRelayPipeline after delete err = %v, want ErrNotFound", err)
	}
}
