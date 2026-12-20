package store

import (
	"context"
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
	if err != nil || ver != 12 {
		t.Fatalf("UserVersion = %d err=%v, want 12", ver, err)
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
	if err != nil || ver != 12 {
		t.Fatalf("upgraded user_version = %d err=%v, want 12", ver, err)
	}
	backups, err := filepath.Glob(fmt.Sprintf("%s.schema12.*.bak", dbPath))
	if err != nil || len(backups) != 1 {
		t.Fatalf("expected 1 schema12 backup, got %v err=%v", backups, err)
	}
}
