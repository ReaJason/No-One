package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestLegacyQueryParamMetadataRecovery(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO sites (id, name, runtime, credential_ref, created_at) VALUES ('legacy', 'Legacy', 'php', 'legacy-key', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`ALTER TABLE sites DROP COLUMN custom_query_param_names`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`PRAGMA user_version = 5`); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	version, err := s.UserVersion()
	if err != nil || version != 5 {
		t.Fatalf("legacy metadata marked recovered: version=%d err=%v", version, err)
	}
	ids, err := s.SitesMissingQueryParamMetadata()
	if err != nil || len(ids) != 1 || ids[0] != "legacy" {
		t.Fatalf("legacy recovery sites=%v err=%v", ids, err)
	}
	if err := s.MarkQueryParamMetadataRecovered(); err == nil {
		t.Fatal("incomplete recovery advanced schema version")
	}
	if err := s.CreateSite(ctx, Site{
		ID: "empty", Name: "Empty", Runtime: "php",
		CredentialRef: "empty-key", CreatedAt: "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	if ids, err := s.SitesMissingQueryParamMetadata(); err != nil || len(ids) != 1 || ids[0] != "legacy" {
		t.Fatalf("new site requires recovery: %v %v", ids, err)
	}
	if err := s.RecoverQueryParamMetadata(ctx, "legacy", []string{"a", "z"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE sites SET custom_query_param_names = '[]' WHERE id = 'empty'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`PRAGMA user_version = 5`); err != nil {
		t.Fatal(err)
	}
	if ids, err := s.SitesMissingQueryParamMetadata(); err != nil || len(ids) != 0 {
		t.Fatalf("recovered empty metadata requires recovery: %v %v", ids, err)
	}
	if err := s.MarkQueryParamMetadataRecovered(); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkQueryParamMetadataRecovered(); err != nil {
		t.Fatal(err)
	}
	site, err := s.GetSite(ctx, "legacy")
	if err != nil || len(site.CustomQueryParamNames) != 2 || site.CustomQueryParamNames[0] != "a" {
		t.Fatalf("recovered metadata=%v err=%v", site.CustomQueryParamNames, err)
	}
	if ids, err := s.SitesMissingQueryParamMetadata(); err != nil || len(ids) != 0 {
		t.Fatalf("recovered sites still pending: %v %v", ids, err)
	}
	if _, err := s.db.Exec(`ALTER TABLE sites DROP COLUMN custom_query_param_names`); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if version, err := s2.UserVersion(); err != nil || version != SchemaVersion {
		t.Fatalf("completed migration repeated: version=%d err=%v", version, err)
	}
	if err := s2.RecoverQueryParamMetadata(ctx, "legacy", nil); err != nil {
		t.Fatal(err)
	}
	if err := s2.MarkQueryParamMetadataRecovered(); err != nil {
		t.Fatal(err)
	}
}

func TestSQLiteInvariants(t *testing.T) {

	dbPath := filepath.Join(t.TempDir(), "noone.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	if got := s.db.Stats().MaxOpenConnections; got != 1 {
		t.Fatalf("MaxOpenConnections = %d, want 1", got)
	}

	var journalMode string
	if err := s.db.QueryRow(`PRAGMA journal_mode`).Scan(&journalMode); err != nil {
		t.Fatalf("PRAGMA journal_mode: %v", err)
	}
	if !strings.EqualFold(journalMode, "wal") {
		t.Fatalf("journal_mode = %q, want wal", journalMode)
	}

	var foreignKeys int
	if err := s.db.QueryRow(`PRAGMA foreign_keys`).Scan(&foreignKeys); err != nil {
		t.Fatalf("PRAGMA foreign_keys: %v", err)
	}
	if foreignKeys != 1 {
		t.Fatalf("foreign_keys = %d, want 1", foreignKeys)
	}
}

func TestV6DatabaseMigratesToV7(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "v6.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSite(ctx, Site{
		ID: "s1", Name: "V6 Site", Runtime: "php",
		CredentialRef: "s1-key", CreatedAt: "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`PRAGMA user_version = 6`); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	version, err := reopened.UserVersion()
	if err != nil || version != SchemaVersion {
		t.Fatalf("v6 database user_version = %d (err=%v), want %d", version, err, SchemaVersion)
	}
	site, err := reopened.GetSite(ctx, "s1")
	if err != nil || site.TrafficProfileID != "nnep-http-raw-v1" {
		t.Fatalf("migrated site = %+v err=%v", site, err)
	}
}

func TestSchema8MigrationCreatesReadableBackup(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "schema8.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSite(ctx, Site{ID: "s8", Name: "Schema8", Runtime: "php", CredentialRef: "s8-key", CreatedAt: "2026-01-01T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`PRAGMA user_version = 7`); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if version, err := reopened.UserVersion(); err != nil || version != SchemaVersion {
		t.Fatalf("schema version = %d err=%v", version, err)
	}
	backups, err := filepath.Glob(path + ".schema8.*.bak")
	if err != nil || len(backups) != 1 {
		t.Fatalf("migration backups = %v err=%v", backups, err)
	}
	if info, err := os.Stat(backups[0]); err != nil {
		t.Fatalf("stat backup: %v", err)
	} else if perm := info.Mode().Perm(); runtime.GOOS != "windows" && perm != 0o600 {
		t.Fatalf("backup permissions = %04o, want 0600", perm)
	}
	backup, err := Open(backups[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := backup.GetSite(ctx, "s8"); err != nil {
		_ = backup.Close()
		t.Fatalf("backup site read: %v", err)
	}
	if err := backup.Close(); err != nil {
		t.Fatalf("close backup: %v", err)
	}

	// Simulate an older stale backup and a second migration: Open prunes older backups to keep only latest 1.
	stalePath := path + ".schema7.1.bak"
	if err := os.WriteFile(stalePath, []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-2 * time.Hour)
	_ = os.Chtimes(stalePath, oldTime, oldTime)
	if _, err := reopened.db.Exec(`PRAGMA user_version = 7`); err != nil {
		t.Fatal(err)
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
	reopened2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened2.Close()

	allBackups, err := filepath.Glob(path + ".schema*.bak")
	if err != nil || len(allBackups) != 1 {
		t.Fatalf("after second migration backups = %v err=%v, want 1 retained", allBackups, err)
	}
	if _, err := os.Stat(stalePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected stale backup %s to be pruned, stat err=%v", stalePath, err)
	}
	removed, err := reopened2.PruneMigrationBackups(0)
	if err != nil || removed != 1 {
		t.Fatalf("PruneMigrationBackups(0) = %d err=%v, want 1", removed, err)
	}
	remaining, _ := filepath.Glob(path + ".schema*.bak")
	if len(remaining) != 0 {
		t.Fatalf("remaining backups after prune(0) = %v, want 0", remaining)
	}
}

func TestV5DatabaseMigratesToV7EndToEnd(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "v5-to-v7.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO sites (id, name, runtime, credential_ref, created_at) VALUES ('v5site', 'V5 Site', 'php', 'v5-key', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	for _, col := range []string{"custom_query_param_names", "traffic_profile_id", "traffic_profile_json", "traffic_profile_hash", "deployed_traffic_hash"} {
		if _, err := s.db.Exec(`ALTER TABLE sites DROP COLUMN ` + col); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec(`DROP TABLE traffic_profiles`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`PRAGMA user_version = 5`); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()

	ids, err := reopened.SitesMissingQueryParamMetadata()
	if err != nil || len(ids) != 1 || ids[0] != "v5site" {
		t.Fatalf("expected v5site pending query recovery, got %v err=%v", ids, err)
	}
	if err := reopened.RecoverQueryParamMetadata(ctx, "v5site", []string{"gate"}); err != nil {
		t.Fatal(err)
	}
	if err := reopened.MarkQueryParamMetadataRecovered(); err != nil {
		t.Fatal(err)
	}
	if err := reopened.MarkSchemaMigrationComplete(); err != nil {
		t.Fatal(err)
	}

	version, err := reopened.UserVersion()
	if err != nil || version != SchemaVersion {
		t.Fatalf("v5->v7 user_version = %d (err=%v), want %d", version, err, SchemaVersion)
	}
	site, err := reopened.GetSite(ctx, "v5site")
	if err != nil || site.TrafficProfileID != "nnep-http-raw-v1" || len(site.CustomQueryParamNames) != 1 || site.CustomQueryParamNames[0] != "gate" {
		t.Fatalf("migrated v5 site = %+v err=%v", site, err)
	}
	if err := reopened.CreateTrafficProfile(ctx, TrafficProfileRecord{
		ID:           "custom-after-v5",
		Name:         "Custom After V5",
		SpecJSON:     `{}`,
		ContractHash: "abc",
		CreatedAt:    "2026-01-01T00:00:00Z",
		UpdatedAt:    "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatalf("CreateTrafficProfile after v5->v7 migration: %v", err)
	}
}
