package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestDatabaseSchema12CRUDCascadePruneAndBackup(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "db12.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	ver, err := s.UserVersion()
	if err != nil || ver != SchemaVersion {
		t.Fatalf("UserVersion = %d err=%v, want %d", ver, err, SchemaVersion)
	}

	site := Site{
		ID:            "site-db-1",
		Name:          "DB Site",
		Runtime:       "java",
		PSKHex:        strings.Repeat("ab", 32),
		CredentialRef: "site-db-1-key",
		CreatedAt:     "2026-01-01T00:00:00Z",
	}
	if err := s.CreateSite(ctx, site); err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	// Verify capability_registry contains db.manager and db.inspector across all 5 runtimes.
	caps, err := s.ListCapabilities(ctx)
	if err != nil {
		t.Fatalf("ListCapabilities: %v", err)
	}
	foundMgrCap := false
	foundInspCap := false
	for _, c := range caps {
		if c.PluginID == "db.manager" {
			foundMgrCap = true
			if c.Version != "1.0.0" || c.RiskLevel != "mutating" || c.ExecutionMode != "in_process_payload" || len(c.SupportedRuntimes) != 5 {
				t.Fatalf("unexpected db.manager capability entry: %+v", c)
			}
		}
		if c.PluginID == "db.inspector" {
			foundInspCap = true
			if c.Version != "1.0.0" || c.RiskLevel != "read_only" || c.ExecutionMode != "in_process_payload" || len(c.SupportedRuntimes) != 5 {
				t.Fatalf("unexpected db.inspector capability entry: %+v", c)
			}
		}
	}
	if !foundMgrCap {
		t.Fatalf("db.manager missing from capability_registry")
	}
	if !foundInspCap {
		t.Fatalf("db.inspector missing from capability_registry")
	}

	// Create connection & verify unique name conflict.
	conn, err := s.CreateDatabaseConnection(ctx, DatabaseConnectionRecord{
		ID:         "dbconn-1",
		SiteID:     site.ID,
		Name:       "prod-pg",
		Engine:     "postgresql",
		ConfigJSON: `{"name":"prod-pg","engine":"postgresql","host":"127.0.0.1","port":5432,"username":"admin","password":"plain-secret-password"}`,
	})
	if err != nil {
		t.Fatalf("CreateDatabaseConnection: %v", err)
	}
	if _, err := s.CreateDatabaseConnection(ctx, DatabaseConnectionRecord{
		ID:         "dbconn-dup",
		SiteID:     site.ID,
		Name:       "prod-pg",
		Engine:     "postgresql",
		ConfigJSON: `{"name":"prod-pg","engine":"postgresql"}`,
	}); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate connection name error = %v, want ErrConflict", err)
	}

	// Saved query & unique name conflict.
	sq, err := s.CreateDatabaseSavedQuery(ctx, DatabaseSavedQuery{
		ID:           "dbsq-1",
		SiteID:       site.ID,
		ConnectionID: conn.ID,
		Name:         "active users",
		SQLText:      "SELECT * FROM users WHERE active = 1",
	})
	if err != nil {
		t.Fatalf("CreateDatabaseSavedQuery: %v", err)
	}
	if _, err := s.CreateDatabaseSavedQuery(ctx, DatabaseSavedQuery{
		ID:      "dbsq-dup",
		SiteID:  site.ID,
		Name:    "active users",
		SQLText: "SELECT 1",
	}); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate saved query error = %v, want ErrConflict", err)
	}

	// History pruning at DefaultDatabaseHistoryLimit (200).
	for i := range 205 {
		ts := fmt.Sprintf("2026-01-01T00:%02d:%02d.000000000Z", i/60, i%60)
		_, err := s.AppendDatabaseQueryHistory(ctx, DatabaseQueryHistoryEntry{
			ID:                fmt.Sprintf("dbhist-%03d", i),
			SiteID:            site.ID,
			ConnectionID:      conn.ID,
			ConnectionName:    conn.Name,
			Engine:            conn.Engine,
			SQLText:           fmt.Sprintf("SELECT %d", i),
			Kind:              "rows",
			Status:            "succeeded",
			RowCount:          1,
			ResultPreviewJSON: json.RawMessage(`{"columns":[],"rows":[["1"]]}`),
			ExecutedAt:        ts,
		}, DefaultDatabaseHistoryLimit)
		if err != nil {
			t.Fatalf("AppendDatabaseQueryHistory(%d): %v", i, err)
		}
	}
	hist, err := s.ListDatabaseQueryHistory(ctx, site.ID, DatabaseQueryHistoryFilter{Limit: 300})
	if err != nil {
		t.Fatalf("ListDatabaseQueryHistory: %v", err)
	}
	if len(hist) != DefaultDatabaseHistoryLimit {
		t.Fatalf("history len = %d, want %d", len(hist), DefaultDatabaseHistoryLimit)
	}
	if hist[0].ID != "dbhist-204" {
		t.Fatalf("newest history id = %q, want dbhist-204", hist[0].ID)
	}

	// Export job + interrupted recovery.
	job, err := s.CreateDatabaseExportJob(ctx, DatabaseExportJobRecord{
		ID:             "dbexp-1",
		SiteID:         site.ID,
		ConnectionID:   conn.ID,
		ConnectionName: conn.Name,
		Engine:         conn.Engine,
		Format:         "csv",
		SourceSQL:      "SELECT * FROM users",
		Status:         "running",
	})
	if err != nil {
		t.Fatalf("CreateDatabaseExportJob: %v", err)
	}
	recovered, err := s.RecoverInterruptedDatabaseExportJobs(ctx)
	if err != nil || recovered != 1 {
		t.Fatalf("RecoverInterruptedDatabaseExportJobs = %d err=%v, want 1", recovered, err)
	}
	gotJob, err := s.GetDatabaseExportJob(ctx, site.ID, job.ID)
	if err != nil || gotJob.Status != "failed" || gotJob.ErrorCode != "interrupted" {
		t.Fatalf("recovered job = %+v err=%v, want failed/interrupted", gotJob, err)
	}

	// Cache summary includes all 3 database counts.
	summary, err := s.GetSiteCacheSummary(ctx, site.ID)
	if err != nil {
		t.Fatalf("GetSiteCacheSummary: %v", err)
	}
	if summary.DatabaseHistory != 200 || summary.DatabaseSavedQueries != 1 || summary.DatabaseExports != 1 {
		t.Fatalf("summary database counts = %+v, want 200/1/1", summary)
	}
	if summary.TotalRecords != 202 {
		t.Fatalf("summary TotalRecords = %d, want 202", summary.TotalRecords)
	}

	// Deleting connection sets connection_id to NULL on saved queries, history, and export jobs via FK ON DELETE SET NULL.
	if err := s.DeleteDatabaseConnection(ctx, site.ID, conn.ID); err != nil {
		t.Fatalf("DeleteDatabaseConnection: %v", err)
	}
	gotSQ, err := s.GetDatabaseSavedQuery(ctx, site.ID, sq.ID)
	if err != nil || gotSQ.ConnectionID != "" {
		t.Fatalf("saved query after connection delete = %+v err=%v, want empty connection_id", gotSQ, err)
	}
	gotJob, err = s.GetDatabaseExportJob(ctx, site.ID, job.ID)
	if err != nil || gotJob.ConnectionID != "" || gotJob.ConnectionName != "prod-pg" {
		t.Fatalf("export job after connection delete = %+v err=%v", gotJob, err)
	}

	// SiteDatabasePreferences validation & merge.
	prefs, err := s.PatchSiteWorkspacePreferences(ctx, site.ID, SiteWorkspacePreferences{
		Database: &SiteDatabasePreferences{
			ActiveConnectionID: new("dbconn-1"),
			SelectedDatabase:   new("app"),
			SelectedSchema:     new("public"),
			SidebarOpen:        new(true),
			SidebarWidth:       new(260),
			InspectorOpen:      new(false),
			InspectorWidth:     new(320),
			QuerySplitRatio:    new(50),
			EditorFontSize:     new(13),
			DefaultPageSize:    new(200),
			ExportFormat:       new("csv"),
		},
	})
	if err != nil {
		t.Fatalf("PatchSiteWorkspacePreferences(database): %v", err)
	}
	if prefs.Database == nil || *prefs.Database.ExportFormat != "csv" || *prefs.Database.DefaultPageSize != 200 {
		t.Fatalf("unexpected database prefs: %+v", prefs.Database)
	}
	if _, err := s.PatchSiteWorkspacePreferences(ctx, site.ID, SiteWorkspacePreferences{
		Database: &SiteDatabasePreferences{ExportFormat: new("xml")},
	}); err == nil {
		t.Fatal("expected invalid database.export_format error")
	}

	// Single delete and clear history.
	if err := s.DeleteDatabaseQueryHistoryEntry(ctx, site.ID, "dbhist-204"); err != nil {
		t.Fatalf("DeleteDatabaseQueryHistoryEntry: %v", err)
	}
	cleared, err := s.ClearDatabaseQueryHistory(ctx, site.ID)
	if err != nil || cleared != 199 {
		t.Fatalf("ClearDatabaseQueryHistory = %d err=%v, want 199", cleared, err)
	}

	// VACUUM INTO export preserves database tables.
	exportPath := filepath.Join(t.TempDir(), "export.db")
	if err := s.VacuumInto(ctx, exportPath); err != nil {
		t.Fatalf("VacuumInto: %v", err)
	}
	expStore, err := Open(exportPath)
	if err != nil {
		t.Fatalf("Open exported db: %v", err)
	}
	defer expStore.Close()
	expQueries, err := expStore.ListDatabaseSavedQueries(ctx, site.ID)
	if err != nil || len(expQueries) != 1 || expQueries[0].Name != "active users" {
		t.Fatalf("exported saved queries = %+v err=%v", expQueries, err)
	}

	// Deleting site cascades all database rows.
	if err := s.DeleteSite(ctx, site.ID); err != nil {
		t.Fatalf("DeleteSite: %v", err)
	}
	if jobs, err := s.ListDatabaseExportJobs(ctx, site.ID, 10); err != nil || len(jobs) != 0 {
		t.Fatalf("export jobs after site delete = %+v err=%v", jobs, err)
	}
}

func TestDatabaseSchema11To12UpgradeBackup(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "v11.db")
	s1, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open initial: %v", err)
	}
	// Simulate an existing schema 11 database by dropping schema 12 tables and rewinding user_version.
	for _, stmt := range []string{
		`DROP TABLE database_export_jobs`,
		`DROP TABLE database_query_history`,
		`DROP TABLE database_saved_queries`,
		`DROP TABLE database_connections`,
		`PRAGMA user_version = 11`,
	} {
		if _, err := s1.db.Exec(stmt); err != nil {
			t.Fatalf("setup v11 %s: %v", stmt, err)
		}
	}
	_ = s1.Close()

	s2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("reopen v11->v12: %v", err)
	}
	defer s2.Close()

	ver, err := s2.UserVersion()
	if err != nil || ver != SchemaVersion {
		t.Fatalf("upgraded user_version = %d err=%v, want %d", ver, err, SchemaVersion)
	}
	backups, err := filepath.Glob(fmt.Sprintf("%s.schema%d.*.bak", dbPath, SchemaVersion))
	if err != nil || len(backups) != 1 {
		t.Fatalf("expected 1 schema%d backup, got %v err=%v", SchemaVersion, backups, err)
	}
}

func TestDatabaseSchema12ToCurrentMigrationBackupAndRollback(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "v12.db")
	s1, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open initial: %v", err)
	}
	if err := s1.CreateSite(ctx, Site{
		ID:            "v12-site",
		Name:          "V12 Site",
		Runtime:       "java",
		Endpoint:      "http://127.0.0.1:8080/agent",
		PSKHex:        strings.Repeat("ab", 32),
		CredentialRef: "v12-key",
		CreatedAt:     "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	if _, err := s1.AppendGeneratorHistory(ctx, GeneratorHistoryEntry{
		ID:        "gen-v12",
		CreatedAt: "2026-01-01T00:00:00Z",
		Runtime:   "dotnet",
		Mode:      "builtin",
		ProfileID: "iis-ashx",
		Filename:  "noone.ashx",
		SHA256:    "abcd1234",
		ByteSize:  128,
		Script:    json.RawMessage(`{"runtime":"dotnet","filename":"noone.ashx"}`),
	}, 10); err != nil {
		t.Fatalf("AppendGeneratorHistory: %v", err)
	}
	// Rewind database to exact Schema 12 layout.
	for _, stmt := range []string{
		`DROP TABLE tunnel_proxies`,
		`DROP TABLE tunnel_settings`,
		`DROP TABLE site_tunnel_policies`,
		`DROP TABLE site_http_download_tasks`,
		`DROP INDEX IF EXISTS idx_sites_proxy_site_id`,
		`ALTER TABLE sites DROP COLUMN proxy_site_id`,
		`ALTER TABLE generator_history DROP COLUMN dotnet_options_json`,
		`PRAGMA user_version = 12`,
	} {
		if _, err := s1.db.Exec(stmt); err != nil {
			t.Fatalf("setup v12 %s: %v", stmt, err)
		}
	}
	if err := s1.Close(); err != nil {
		t.Fatalf("close v12: %v", err)
	}

	s2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open v12->current: %v", err)
	}
	defer s2.Close()

	ver, err := s2.UserVersion()
	if err != nil || ver != SchemaVersion {
		t.Fatalf("upgraded user_version = %d err=%v, want %d", ver, err, SchemaVersion)
	}
	backups, err := filepath.Glob(fmt.Sprintf("%s.schema%d.*.bak", dbPath, SchemaVersion))
	if err != nil || len(backups) != 1 {
		t.Fatalf("expected 1 schema%d backup, got %v err=%v", SchemaVersion, backups, err)
	}
	bakRO := openSQLiteReadOnly(t, backups[0])
	var bakVer int
	if err := bakRO.QueryRow(`PRAGMA user_version`).Scan(&bakVer); err != nil || bakVer != 12 {
		t.Fatalf("backup user_version = %d err=%v, want 12", bakVer, err)
	}
	_ = bakRO.Close()

	gotSite, err := s2.GetSite(ctx, "v12-site")
	if err != nil || gotSite.ProxySiteID != "" || gotSite.ProxyMode() != SiteProxyModeDirect {
		t.Fatalf("migrated site = %+v err=%v", gotSite, err)
	}
	settings, err := s2.GetTunnelSettings(ctx)
	if err != nil || settings.DefaultConnectTimeoutMS != DefaultTunnelConnectTimeoutMS || settings.MaxHopDepth != DefaultTunnelMaxHopDepth {
		t.Fatalf("default tunnel settings after migration = %+v err=%v", settings, err)
	}
	hist, err := s2.ListGeneratorHistory(ctx, 10)
	if err != nil || len(hist) != 1 || hist[0].ID != "gen-v12" || len(hist[0].DotNetOptions) != 0 {
		t.Fatalf("migrated generator history = %+v err=%v", hist, err)
	}

	if _, err := s2.db.Exec(`SELECT COUNT(*) FROM site_http_download_tasks`); err != nil {
		t.Fatalf("http download task table missing after migration: %v", err)
	}

	// Verify a migration failure caught by PRAGMA foreign_key_check rolls back to the v12 backup.
	failPath := filepath.Join(t.TempDir(), "v12-fk-fail.db")
	sf, err := Open(failPath)
	if err != nil {
		t.Fatalf("Open failPath: %v", err)
	}
	if err := sf.CreateSite(ctx, Site{
		ID:            "fk-keep",
		Name:          "Keep",
		Runtime:       "java",
		PSKHex:        strings.Repeat("cd", 32),
		CredentialRef: "fk-keep-key",
		CreatedAt:     "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatalf("CreateSite failPath: %v", err)
	}
	for _, stmt := range []string{
		`PRAGMA foreign_keys = OFF`,
		`INSERT INTO collection_runs (id, site_id, status, started_at) VALUES ('orphan-run', 'missing-site', 'failed', '2026-01-01T00:00:00Z')`,
		`DROP TABLE tunnel_proxies`,
		`DROP TABLE tunnel_settings`,
		`DROP TABLE site_tunnel_policies`,
		`DROP TABLE site_http_download_tasks`,
		`DROP INDEX IF EXISTS idx_sites_proxy_site_id`,
		`ALTER TABLE sites DROP COLUMN proxy_site_id`,
		`PRAGMA user_version = 12`,
	} {
		if _, err := sf.db.Exec(stmt); err != nil {
			t.Fatalf("setup fk-fail %s: %v", stmt, err)
		}
	}
	if err := sf.Close(); err != nil {
		t.Fatalf("close failPath: %v", err)
	}

	reopened, err := Open(failPath)
	if err == nil {
		_ = reopened.Close()
		t.Fatal("expected Open to fail on foreign_key_check violation")
	}
	if !strings.Contains(err.Error(), "foreign key check failed") {
		t.Fatalf("Open error = %v, want foreign key check failed", err)
	}
	failBackups, err := filepath.Glob(fmt.Sprintf("%s.schema%d.*.bak", failPath, SchemaVersion))
	if err != nil || len(failBackups) != 1 {
		t.Fatalf("expected 1 retained schema%d backup after failed migration, got %v err=%v", SchemaVersion, failBackups, err)
	}
	ro := openSQLiteReadOnly(t, failPath)
	var restoredVer int
	if err := ro.QueryRow(`PRAGMA user_version`).Scan(&restoredVer); err != nil || restoredVer != 12 {
		t.Fatalf("restored user_version = %d err=%v, want 12", restoredVer, err)
	}
	var migratedTables int
	if err := ro.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name IN ('site_tunnel_policies','tunnel_settings','tunnel_proxies','site_http_download_tasks')`).Scan(&migratedTables); err != nil || migratedTables != 0 {
		t.Fatalf("restored db still has %d migrated tables, want 0 (err=%v)", migratedTables, err)
	}
	_ = ro.Close()
}

func TestEnsureSitesRuntimeSupportsASPPreservesAll34ColumnsIndexesTriggers(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "legacy-pre-asp.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	// Replace sites with a legacy pre-ASP CHECK constraint while preserving all 34 columns + child rows.
	if _, err := s.db.Exec(`PRAGMA foreign_keys = OFF;`); err != nil {
		t.Fatalf("disable fk: %v", err)
	}
	legacyDDL := `
		DROP TABLE sites;
		CREATE TABLE sites (
			id TEXT PRIMARY KEY,
			group_id TEXT NOT NULL DEFAULT 'default',
			name TEXT NOT NULL,
			runtime TEXT NOT NULL CHECK(runtime IN ('java','php','dotnet','nodejs')),
			endpoint TEXT NOT NULL DEFAULT '',
			proxy_url TEXT NOT NULL DEFAULT '',
			proxy_has_auth INTEGER NOT NULL DEFAULT 0,
			tls_verify INTEGER NOT NULL DEFAULT 0,
			ca_cert_pem TEXT NOT NULL DEFAULT '',
			tls_fingerprint TEXT NOT NULL DEFAULT '',
			tls_ja3 TEXT NOT NULL DEFAULT '',
			custom_header_names TEXT NOT NULL DEFAULT '[]',
			custom_query_param_names TEXT,
			custom_headers_json TEXT NOT NULL DEFAULT '{}',
			custom_query_params_json TEXT NOT NULL DEFAULT '{}',
			psk_hex TEXT NOT NULL DEFAULT '',
			credential_ref TEXT NOT NULL,
			credential_bound INTEGER NOT NULL DEFAULT 1,
			last_connected_at TEXT,
			last_error TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			archived_at TEXT,
			traffic_profile_id TEXT NOT NULL DEFAULT 'nnep-http-raw-v1',
			traffic_profile_json TEXT NOT NULL DEFAULT '',
			traffic_profile_hash TEXT NOT NULL DEFAULT '',
			pending_hash TEXT NOT NULL DEFAULT '',
			deployed_traffic_hash TEXT NOT NULL DEFAULT '',
			site_base_id_hex TEXT NOT NULL DEFAULT '',
			mount_type TEXT NOT NULL DEFAULT '',
			capabilities_json TEXT NOT NULL DEFAULT '{}',
			preferred_stream_mode TEXT NOT NULL DEFAULT '',
			env_tags_json TEXT NOT NULL DEFAULT '[]',
			status TEXT NOT NULL DEFAULT 'active' CHECK(status IN ('active','revoked','maintenance','archived')),
			proxy_site_id TEXT DEFAULT NULL REFERENCES sites(id) ON DELETE RESTRICT
		);
	`
	if _, err := s.db.Exec(legacyDDL); err != nil {
		t.Fatalf("create legacy pre-ASP sites table: %v", err)
	}
	if _, err := s.db.Exec(`
		INSERT INTO sites (
			id, group_id, name, runtime, endpoint, proxy_url, proxy_has_auth, tls_verify,
			ca_cert_pem, tls_fingerprint, tls_ja3, custom_header_names, custom_query_param_names,
			custom_headers_json, custom_query_params_json, psk_hex, credential_ref, credential_bound,
			last_connected_at, last_error, created_at, archived_at, traffic_profile_id,
			traffic_profile_json, traffic_profile_hash, pending_hash, deployed_traffic_hash,
			site_base_id_hex, mount_type, capabilities_json, preferred_stream_mode,
			env_tags_json, status, proxy_site_id
		) VALUES
		(
			'hop-1', 'default', 'Hop One', 'java', 'https://hop1.local/agent', '', 0, 1,
			'CA-PEM', 'chrome', 'ja3-str', '["X-A"]', '["q1"]',
			'{"X-A":"1"}', '{"q1":"v1"}', '` + strings.Repeat("11", 32) + `', 'ref-hop-1', 1,
			'2026-01-01T01:00:00Z', '', '2026-01-01T00:00:00Z', NULL, 'nnep-http-raw-v1',
			'', 'hash-1', 'pend-1', 'dep-1',
			'00112233445566778899aabb', 'servlet_filter', '{"status":"ok","boot_instance_id":"boot-1"}', 'websocket',
			'["edge","lab"]', 'maintenance', NULL
		),
		(
			'leaf-1', 'default', 'Leaf One', 'nodejs', 'https://leaf1.local/agent', '', 0, 0,
			'', '', '', '[]', '[]',
			'{}', '{}', '` + strings.Repeat("22", 32) + `', 'ref-leaf-1', 1,
			NULL, 'none', '2026-01-01T00:01:00Z', NULL, 'nnep-http-raw-v1',
			'', 'hash-2', '', 'dep-2',
			'aabbccddeeff001122334455', 'node_http', '{"status":"ok","boot_instance_id":"boot-2"}', 'http_duplex',
			'["internal"]', 'active', 'hop-1'
		);
	`); err != nil {
		t.Fatalf("insert legacy rows: %v", err)
	}
	if _, err := s.db.Exec(
		`INSERT INTO collection_runs (id, site_id, status, started_at) VALUES ('run-keep', 'hop-1', 'succeeded', '2026-01-01T02:00:00Z')`,
	); err != nil {
		t.Fatalf("insert child collection_run: %v", err)
	}
	if _, err := s.db.Exec(
		`INSERT INTO site_tunnel_policies (site_id, policy_mode, rules_json, max_concurrent_streams, max_streams_per_client, updated_at)
		 VALUES ('hop-1', 'denylist', '[{"cidr":"10.0.0.0/8"}]', 48, 16, '2026-01-01T02:00:00Z')`,
	); err != nil {
		t.Fatalf("insert child site_tunnel_policies: %v", err)
	}
	if _, err := s.db.Exec(`PRAGMA user_version = 12;`); err != nil {
		t.Fatalf("set user_version = 12: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close legacy db: %v", err)
	}

	reopened, err := Open(dbPath)
	if err != nil {
		t.Fatalf("reopen legacy pre-ASP db: %v", err)
	}
	defer reopened.Close()

	// Verify 36 columns exist on rebuilt sites table.
	colRows, err := reopened.db.Query(`PRAGMA table_info(sites)`)
	if err != nil {
		t.Fatalf("PRAGMA table_info(sites): %v", err)
	}
	defer colRows.Close()
	colCount := 0
	for colRows.Next() {
		var cid, notnull, pk int
		var name, ctype string
		var dflt sql.NullString
		if err := colRows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			t.Fatalf("scan table_info: %v", err)
		}
		colCount++
	}
	if err := colRows.Err(); err != nil {
		t.Fatalf("rows table_info: %v", err)
	}
	if colCount != 36 {
		t.Fatalf("rebuilt sites column count = %d, want 36", colCount)
	}

	// Verify all NNEP/3.0 columns and proxy_site_id survived intact.
	hop, err := reopened.GetSite(ctx, "hop-1")
	if err != nil {
		t.Fatalf("GetSite(hop-1): %v", err)
	}
	if hop.SiteBaseIDHex != "00112233445566778899aabb" ||
		hop.MountType != "servlet_filter" ||
		hop.PreferredStreamMode != "websocket" ||
		hop.LifecycleStatus != "maintenance" ||
		hop.Capabilities == nil || hop.Capabilities.BootInstanceID != "boot-1" ||
		len(hop.EnvTags) != 2 || hop.EnvTags[0] != "edge" {
		t.Fatalf("hop-1 NNEP fields lost during ASP rebuild: %+v", hop)
	}
	leaf, err := reopened.GetSite(ctx, "leaf-1")
	if err != nil {
		t.Fatalf("GetSite(leaf-1): %v", err)
	}
	if leaf.ProxySiteID != "hop-1" || leaf.ProxyMode() != SiteProxyModeSiteProxy ||
		leaf.SiteBaseIDHex != "aabbccddeeff001122334455" || leaf.PreferredStreamMode != "http_duplex" {
		t.Fatalf("leaf-1 fields lost during ASP rebuild: %+v", leaf)
	}

	// Verify child rows were NOT cascade-deleted during sites table rebuild.
	if _, err := reopened.GetRun(ctx, "run-keep"); err != nil {
		t.Fatalf("child collection_run lost during ASP rebuild: %v", err)
	}
	pol, err := reopened.GetSiteTunnelPolicy(ctx, "hop-1")
	if err != nil || pol.PolicyMode != TunnelPolicyModeDenylist || pol.MaxConcurrentStreams != 48 {
		t.Fatalf("child site_tunnel_policy lost during ASP rebuild: %+v err=%v", pol, err)
	}

	// Verify all secondary indexes and triggers were recreated.
	for _, wantIdx := range []string{"idx_sites_group", "idx_sites_site_base_id_hex", "idx_sites_proxy_site_id", "idx_sites_relay_pipeline_id"} {
		var found int
		if err := reopened.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND tbl_name = 'sites' AND name = ?`, wantIdx).Scan(&found); err != nil || found != 1 {
			t.Fatalf("index %s missing after ASP rebuild: found=%d err=%v", wantIdx, found, err)
		}
	}
	for _, wantTrg := range []string{"trg_sites_status_insert", "trg_sites_status_update"} {
		var found int
		if err := reopened.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'trigger' AND tbl_name = 'sites' AND name = ?`, wantTrg).Scan(&found); err != nil || found != 1 {
			t.Fatalf("trigger %s missing after ASP rebuild: found=%d err=%v", wantTrg, found, err)
		}
	}
	// Verify recreated triggers enforce status values and new CHECK accepts 'asp'.
	if _, err := reopened.db.Exec(`UPDATE sites SET status = 'invalid_status' WHERE id = 'hop-1'`); err == nil {
		t.Fatal("expected recreated status trigger/CHECK to reject invalid status")
	}
	if err := reopened.CreateSite(ctx, Site{
		ID:            "asp-after-rebuild",
		Name:          "ASP Site",
		Runtime:       "asp",
		PSKHex:        strings.Repeat("33", 32),
		CredentialRef: "ref-asp",
		CreatedAt:     "2026-01-02T00:00:00Z",
	}); err != nil {
		t.Fatalf("CreateSite(asp) after rebuild failed: %v", err)
	}
}
