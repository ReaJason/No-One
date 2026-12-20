package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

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

func openSQLiteReadOnly(t *testing.T, dbPath string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", fmt.Sprintf("file:%s?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(5000)", dbPath))
	if err != nil {
		t.Fatalf("open read-only %s: %v", dbPath, err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestSchemaMigrationCreatesReadableBackup(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "schema8.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSite(ctx, Site{
		ID: "s8", Name: "Schema8", Runtime: "php",
		PSKHex:        strings.Repeat("ab", 32),
		CustomHeaders: map[string]string{"Authorization": "Bearer direct-token"},
		CredentialRef: "s8-key", CreatedAt: "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`PRAGMA user_version = 8`); err != nil {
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
	backups, err := filepath.Glob(fmt.Sprintf("%s.schema%d.*.bak", path, SchemaVersion))
	if err != nil || len(backups) != 1 {
		t.Fatalf("migration backups = %v err=%v", backups, err)
	}
	if info, err := os.Stat(backups[0]); err != nil {
		t.Fatalf("stat backup: %v", err)
	} else if perm := info.Mode().Perm(); runtime.GOOS != "windows" && perm != 0o600 {
		t.Fatalf("backup permissions = %04o, want 0600", perm)
	}

	// Inspect the backup strictly read-only so verification does not mutate or migrate the backup itself.
	backupRO := openSQLiteReadOnly(t, backups[0])
	var backupVersion int
	if err := backupRO.QueryRow(`PRAGMA user_version`).Scan(&backupVersion); err != nil {
		t.Fatalf("read backup user_version: %v", err)
	}
	if backupVersion != 8 {
		t.Fatalf("backup user_version = %d, want 8", backupVersion)
	}
	var gotPSK, gotHeaders string
	if err := backupRO.QueryRow(`SELECT psk_hex, custom_headers_json FROM sites WHERE id = 's8'`).Scan(&gotPSK, &gotHeaders); err != nil {
		t.Fatalf("read backup site row: %v", err)
	}
	if gotPSK != strings.Repeat("ab", 32) || !strings.Contains(gotHeaders, "Bearer direct-token") {
		t.Fatalf("backup site missing plaintext credentials: psk=%q headers=%q", gotPSK, gotHeaders)
	}
	if err := backupRO.Close(); err != nil {
		t.Fatalf("close backup: %v", err)
	}

	// Simulate an older stale backup and a second migration: Open prunes older backups to keep only latest 1.
	stalePath := path + ".schema7.1.bak"
	if err := os.WriteFile(stalePath, []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-2 * time.Hour)
	_ = os.Chtimes(stalePath, oldTime, oldTime)
	if _, err := reopened.db.Exec(`PRAGMA user_version = 8`); err != nil {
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

func TestV5DatabaseMigratesToLatestEndToEnd(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "v5-to-v9.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO sites (id, name, runtime, credential_ref, created_at) VALUES ('v5site', 'V5 Site', 'php', 'v5-key', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	for _, col := range []string{"custom_query_param_names", "custom_headers_json", "custom_query_params_json", "psk_hex", "traffic_profile_id", "traffic_profile_json", "traffic_profile_hash", "deployed_traffic_hash"} {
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

	version, err := reopened.UserVersion()
	if err != nil || version != SchemaVersion {
		t.Fatalf("v5->v9 user_version = %d (err=%v), want %d", version, err, SchemaVersion)
	}
	site, err := reopened.GetSite(ctx, "v5site")
	if err != nil || site.TrafficProfileID != "nnep-http-raw-v1" {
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
		t.Fatalf("CreateTrafficProfile after v5->v9 migration: %v", err)
	}
}

func TestOpenRejectsNewerSchemaVersionWithoutMutatingDatabase(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "future.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSite(ctx, Site{
		ID: "future-site", Name: "Future Site", Runtime: "php",
		PSKHex: strings.Repeat("cd", 32), CredentialRef: "future-key", CreatedAt: "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	const futureVersion = 99
	if _, err := s.db.Exec(`PRAGMA user_version = 99`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	beforeBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(path)
	if err == nil {
		_ = reopened.Close()
		t.Fatal("expected Open to reject newer schema version")
	}
	if !errors.Is(err, ErrUnsupportedSchemaVersion) {
		t.Fatalf("Open error = %v, want ErrUnsupportedSchemaVersion", err)
	}
	backups, err := filepath.Glob(path + ".schema*.bak")
	if err != nil || len(backups) != 0 {
		t.Fatalf("unexpected migration backups created for newer schema: %v err=%v", backups, err)
	}
	afterBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(beforeBytes, afterBytes) {
		t.Fatal("newer schema database bytes were modified on rejected Open")
	}
	ro := openSQLiteReadOnly(t, path)
	var gotVersion int
	if err := ro.QueryRow(`PRAGMA user_version`).Scan(&gotVersion); err != nil || gotVersion != futureVersion {
		t.Fatalf("post-reject user_version = %d err=%v, want %d", gotVersion, err, futureVersion)
	}
	var gotName string
	if err := ro.QueryRow(`SELECT name FROM sites WHERE id = 'future-site'`).Scan(&gotName); err != nil || gotName != "Future Site" {
		t.Fatalf("post-reject site name = %q err=%v, want Future Site", gotName, err)
	}
}

func TestMigrationFailureRestoresOriginalDatabaseAndRetainsBackup(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "fail-migrate.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	wantPSK := strings.Repeat("ef", 32)
	wantProxy := "http://user:pass@127.0.0.1:8080"
	wantMCPToken := "mcp_token_restore_check_123456"
	if err := s.CreateSite(ctx, Site{
		ID:                "keep-site",
		Name:              "Keep Intact",
		Runtime:           "php",
		Endpoint:          "http://127.0.0.1:8080/noone.php",
		ProxyURL:          wantProxy,
		PSKHex:            wantPSK,
		CustomHeaders:     map[string]string{"X-Gate": "alpha"},
		CustomQueryParams: map[string]string{"token": "beta"},
		CredentialRef:     "keep-key",
		CreatedAt:         "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertMCPConfig(ctx, MCPConfig{
		Token:     wantMCPToken,
		TokenHash: "hash-restore-check",
		Status:    "active",
		CreatedAt: "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	// Trigger a real SQLite failure mid-migration when normalizing short activity_log timestamps.
	if _, err := s.db.Exec(
		`INSERT INTO activity_log (id, created_at, actor_type, request_id, action, decision, result_code)
		 VALUES ('act-short', '2026-01-01T00:00:00Z', 'admin', 'req-1', 'site.create', 'allow', 'ok')`,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(
		`CREATE TRIGGER abort_activity_norm BEFORE UPDATE ON activity_log
		 BEGIN SELECT RAISE(ABORT, 'simulated migration failure'); END;`,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`PRAGMA user_version = 8`); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(path)
	if err == nil {
		_ = reopened.Close()
		t.Fatal("expected Open to fail during migration")
	}
	if !strings.Contains(err.Error(), "simulated migration failure") {
		t.Fatalf("Open error = %v, want simulated migration failure", err)
	}

	backups, err := filepath.Glob(fmt.Sprintf("%s.schema%d.*.bak", path, SchemaVersion))
	if err != nil || len(backups) != 1 {
		t.Fatalf("expected backup retained after failed migration, got %v err=%v", backups, err)
	}
	ro := openSQLiteReadOnly(t, path)
	var gotVersion int
	if err := ro.QueryRow(`PRAGMA user_version`).Scan(&gotVersion); err != nil || gotVersion != 8 {
		t.Fatalf("restored user_version = %d err=%v, want 8", gotVersion, err)
	}
	var gotPSK, gotProxy, gotHeaders, gotQuery, gotMCPToken string
	if err := ro.QueryRow(`SELECT psk_hex, proxy_url, custom_headers_json, custom_query_params_json FROM sites WHERE id = 'keep-site'`).
		Scan(&gotPSK, &gotProxy, &gotHeaders, &gotQuery); err != nil {
		t.Fatalf("scan restored site: %v", err)
	}
	if gotPSK != wantPSK || gotProxy != wantProxy || !strings.Contains(gotHeaders, "alpha") || !strings.Contains(gotQuery, "beta") {
		t.Fatalf("restored site plaintext fields mismatch: psk=%q proxy=%q hdr=%q q=%q", gotPSK, gotProxy, gotHeaders, gotQuery)
	}
	if err := ro.QueryRow(`SELECT token FROM mcp_config WHERE id = 1`).Scan(&gotMCPToken); err != nil || gotMCPToken != wantMCPToken {
		t.Fatalf("restored mcp token = %q err=%v, want %q", gotMCPToken, err, wantMCPToken)
	}
	_ = ro.Close()

	// Admin fixes the blocking trigger via raw SQLite and reopens the database to finish upgrading to SchemaVersion.
	rawDB, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open raw sqlite for repair: %v", err)
	}
	if _, err := rawDB.Exec(`DROP TRIGGER abort_activity_norm`); err != nil {
		_ = rawDB.Close()
		t.Fatalf("drop trigger: %v", err)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatalf("close raw sqlite: %v", err)
	}

	recovered, err := Open(path)
	if err != nil {
		t.Fatalf("Open after repair failed: %v", err)
	}
	defer recovered.Close()

	var upgradedVersion int
	if err := recovered.db.QueryRow(`PRAGMA user_version`).Scan(&upgradedVersion); err != nil || upgradedVersion != SchemaVersion {
		t.Fatalf("upgraded user_version = %d err=%v, want %d", upgradedVersion, err, SchemaVersion)
	}
	site, err := recovered.GetSite(ctx, "keep-site")
	if err != nil {
		t.Fatalf("GetSite after recovery: %v", err)
	}
	if site.PSKHex != wantPSK || site.ProxyURL != wantProxy || site.CustomHeaders["X-Gate"] != "alpha" || site.CustomQueryParams["token"] != "beta" {
		t.Fatalf("recovered site fields mismatch: %+v", site)
	}
	mcpCfg, err := recovered.GetMCPConfig(ctx)
	if err != nil || mcpCfg == nil || mcpCfg.Token != wantMCPToken {
		t.Fatalf("recovered MCP config mismatch: %+v err=%v", mcpCfg, err)
	}
	if err := recovered.CreateSite(ctx, Site{
		ID: "post-recover", Name: "Post Recover", Runtime: "nodejs",
		PSKHex: strings.Repeat("aa", 32), CredentialRef: "post-key", CreatedAt: "2026-01-02T00:00:00Z",
	}); err != nil {
		t.Fatalf("write after recovery failed: %v", err)
	}

	// Retained backup must remain readable in read-only mode.
	retainedBackups, err := filepath.Glob(fmt.Sprintf("%s.schema%d.*.bak", path, SchemaVersion))
	if err != nil || len(retainedBackups) == 0 {
		t.Fatalf("expected retained backup after recovery, got %v err=%v", retainedBackups, err)
	}
	bakRO := openSQLiteReadOnly(t, retainedBackups[len(retainedBackups)-1])
	var bakPSK string
	if err := bakRO.QueryRow(`SELECT psk_hex FROM sites WHERE id = 'keep-site'`).Scan(&bakPSK); err != nil || bakPSK != wantPSK {
		t.Fatalf("backup read-only verification failed: psk=%q err=%v", bakPSK, err)
	}
}

func TestRestoreDatabaseBackupFailurePreservesExistingDatabase(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "live.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateSite(ctx, Site{
		ID: "orig", Name: "Original", Runtime: "php",
		PSKHex: strings.Repeat("12", 32), CredentialRef: "orig-key", CreatedAt: "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	beforeBytes, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}

	corruptBackup := filepath.Join(dir, "corrupt.bak")
	if err := os.WriteFile(corruptBackup, []byte("not-a-sqlite-file"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := restoreDatabaseBackup(dbPath, corruptBackup); err == nil {
		t.Fatal("expected restoreDatabaseBackup to fail for corrupt backup")
	}
	afterBytes, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(beforeBytes, afterBytes) {
		t.Fatal("existing database bytes were altered when backup restore failed")
	}
}

func TestListActivityFilteredAndExportLimits(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "activity-limits.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("BeginTx: %v", err)
	}
	stmt, err := tx.PrepareContext(
		ctx,
		`INSERT INTO activity_log (id, created_at, actor_type, client_id, request_id, action, target_site_id, target_path, decision, result_code, details_json)
		 VALUES (?, ?, 'admin', '', ?, 'site.list', '', '', 'allow', 'ok', '')`,
	)
	if err != nil {
		_ = tx.Rollback()
		t.Fatalf("PrepareContext: %v", err)
	}
	defer stmt.Close()

	baseTime := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i := range 505 {
		id := fmt.Sprintf("act-%04d", i)
		ts := baseTime.Add(time.Duration(i) * time.Second).Format(time.RFC3339Nano)
		reqID := fmt.Sprintf("req-%04d", i)
		if _, err := stmt.ExecContext(ctx, id, ts, reqID); err != nil {
			_ = tx.Rollback()
			t.Fatalf("insert row %d: %v", i, err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit: %v", err)
	}

	// ListActivityFiltered clamps limit > 500 back to 100 and negative offset to 0.
	clamped, err := s.ListActivityFiltered(ctx, ActivityFilter{Limit: 501, Offset: -5})
	if err != nil {
		t.Fatalf("ListActivityFiltered(501): %v", err)
	}
	if len(clamped) != 100 || clamped[0].ID != "act-0504" {
		t.Fatalf("clamped = len %d first=%v, want len 100 first=act-0504", len(clamped), clamped[0].ID)
	}

	paged, err := s.ListActivityFiltered(ctx, ActivityFilter{Limit: 500, Offset: 500})
	if err != nil {
		t.Fatalf("ListActivityFiltered(500, 500): %v", err)
	}
	if len(paged) != 5 || paged[0].ID != "act-0004" || paged[4].ID != "act-0000" {
		t.Fatalf("paged = len %d, want 5 trailing rows", len(paged))
	}

	// ListActivityExport preserves >500 export capacity (default 10000) and truncated detection.
	allExport, truncated, err := s.ListActivityExport(ctx, ActivityFilter{Actor: "admin"}, 0)
	if err != nil {
		t.Fatalf("ListActivityExport(default): %v", err)
	}
	if len(allExport) != 505 || truncated {
		t.Fatalf("ListActivityExport(default) = len %d truncated=%v, want 505 false", len(allExport), truncated)
	}

	cappedExport, truncated, err := s.ListActivityExport(ctx, ActivityFilter{Actor: "admin"}, 502)
	if err != nil {
		t.Fatalf("ListActivityExport(502): %v", err)
	}
	if len(cappedExport) != 502 || !truncated || cappedExport[0].ID != "act-0504" {
		t.Fatalf("ListActivityExport(502) = len %d truncated=%v, want 502 true", len(cappedExport), truncated)
	}
}

func TestSchema10To11MigrationPreservesLegacySitePSKAndDeleteHistoryErrNotFound(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "schema10-legacy.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open initial: %v", err)
	}

	customLegacyPSK := strings.Repeat("1a", 32)
	sharedSiteAPSK := strings.Repeat("2b", 32)
	sharedSiteBPSK := strings.Repeat("3c", 32)

	if err := s.CreateTrafficProfile(ctx, TrafficProfileRecord{
		ID:           "tp-custom-legacy",
		Name:         "Custom Legacy Profile",
		SpecJSON:     `{"id":"tp-custom-legacy","name":"Custom Legacy Profile"}`,
		ContractHash: "hash-v1",
		CreatedAt:    "2026-01-01T00:00:00Z",
		UpdatedAt:    "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatalf("CreateTrafficProfile custom: %v", err)
	}
	if err := s.CreateTrafficProfile(ctx, TrafficProfileRecord{
		ID:           "tp-shared-legacy",
		Name:         "Shared Legacy Profile",
		SpecJSON:     `{"id":"tp-shared-legacy","name":"Shared Legacy Profile"}`,
		ContractHash: "hash-shared-v1",
		CreatedAt:    "2026-01-01T00:00:00Z",
		UpdatedAt:    "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatalf("CreateTrafficProfile shared: %v", err)
	}
	for _, st := range []Site{
		{ID: "s-custom", Name: "Custom Legacy", Runtime: "php", PSKHex: customLegacyPSK, TrafficProfileID: "tp-custom-legacy", CredentialRef: "ref-1", CreatedAt: "2026-01-01T00:00:00Z"},
		{ID: "s-shared-a", Name: "Shared A", Runtime: "php", PSKHex: sharedSiteAPSK, TrafficProfileID: "tp-shared-legacy", CredentialRef: "ref-2", CreatedAt: "2026-01-01T00:00:00Z"},
		{ID: "s-shared-b", Name: "Shared B", Runtime: "nodejs", PSKHex: sharedSiteBPSK, TrafficProfileID: "tp-shared-legacy", CredentialRef: "ref-3", CreatedAt: "2026-01-01T00:00:00Z"},
	} {
		if err := s.CreateSite(ctx, st); err != nil {
			t.Fatalf("CreateSite %s: %v", st.ID, err)
		}
	}

	// Simulate a baseline Schema 10 workspace prior to profile-owned credentials.
	if _, err := s.db.Exec(`UPDATE traffic_profiles SET password = '', psk_hex = ''`); err != nil {
		t.Fatalf("clear profile credentials: %v", err)
	}
	if _, err := s.db.Exec(`PRAGMA user_version = 10`); err != nil {
		t.Fatalf("set user_version = 10: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	reopened, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Reopen Schema 10 -> 11: %v", err)
	}
	defer reopened.Close()

	ver, err := reopened.UserVersion()
	if err != nil || ver != SchemaVersion {
		t.Fatalf("UserVersion = %d err=%v, want %d", ver, err, SchemaVersion)
	}
	backups, err := filepath.Glob(fmt.Sprintf("%s.schema%d.*.bak", dbPath, SchemaVersion))
	if err != nil || len(backups) != 1 {
		t.Fatalf("expected 1 schema%d backup when upgrading from schema 10, got %v err=%v", SchemaVersion, backups, err)
	}

	// 1:1 custom profile adopts its single bound site's legacy PSK so both remain aligned.
	tpCustom, err := reopened.GetTrafficProfile(ctx, "tp-custom-legacy")
	if err != nil {
		t.Fatalf("GetTrafficProfile custom: %v", err)
	}
	if tpCustom.PSKHex != customLegacyPSK {
		t.Fatalf("1:1 custom profile PSKHex = %q, want adopted %q", tpCustom.PSKHex, customLegacyPSK)
	}

	// Shared profile has two sites with distinct legacy PSKs; non-password metadata sync must NOT clobber them.
	tpShared, err := reopened.GetTrafficProfile(ctx, "tp-shared-legacy")
	if err != nil {
		t.Fatalf("GetTrafficProfile shared: %v", err)
	}
	if _, err := reopened.SyncSitesForTrafficProfile(ctx, "tp-shared-legacy", tpShared.PSKHex, tpShared.PSKHex, `{"id":"tp-shared-legacy","name":"Renamed"}`, "hash-shared-v2", false); err != nil {
		t.Fatalf("SyncSitesForTrafficProfile(forcePSK=false): %v", err)
	}
	gotA, err := reopened.GetSite(ctx, "s-shared-a")
	if err != nil || gotA.PSKHex != sharedSiteAPSK || gotA.TrafficProfileHash != "hash-shared-v2" {
		t.Fatalf("s-shared-a after metadata sync = %+v err=%v, want PSK %q", gotA, err, sharedSiteAPSK)
	}
	gotB, err := reopened.GetSite(ctx, "s-shared-b")
	if err != nil || gotB.PSKHex != sharedSiteBPSK || gotB.TrafficProfileHash != "hash-shared-v2" {
		t.Fatalf("s-shared-b after metadata sync = %+v err=%v, want PSK %q", gotB, err, sharedSiteBPSK)
	}

	// DeleteJavaContainerHistory on missing entry returns store.ErrNotFound (not sql.ErrNoRows).
	if err := reopened.DeleteJavaContainerHistory(ctx, "s-custom", "missing-entry"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("DeleteJavaContainerHistory missing = %v, want ErrNotFound", err)
	}
}
