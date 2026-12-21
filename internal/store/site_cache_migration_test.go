package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func TestSitePortScanHistoryOldSchemaMigratesBeforeTaskIndex(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "legacy-site-cache.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open fresh: %v", err)
	}

	// Turn the freshly-created table back into the schema shipped by older
	// workspaces: no target_cidr/task_id/enhanced columns yet.
	if _, err := s.db.Exec(`DROP INDEX IF EXISTS idx_site_port_scan_history_task`); err != nil {
		t.Fatalf("drop task index: %v", err)
	}
	for _, col := range []string{
		"target_cidr",
		"task_id",
		"enhanced",
		"banner_count",
		"fingerprint_count",
		"udp_probe_count",
		"udp_responded_count",
	} {
		if _, err := s.db.Exec(`ALTER TABLE site_port_scan_history DROP COLUMN ` + col); err != nil {
			t.Fatalf("drop column %s: %v", col, err)
		}
	}
	if _, err := s.db.Exec(`INSERT INTO sites
		(id, name, runtime, endpoint, credential_ref, created_at)
		VALUES ('legacy-site', 'Legacy', 'php', 'http://127.0.0.1/shell.php', 'legacy-cred', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatalf("insert legacy site: %v", err)
	}
	if _, err := s.db.Exec(`INSERT INTO site_port_scan_history
		(id, site_id, created_at, target_ip, ports_expr, include_common, timeout_ms, concurrency,
		 open_count, checked_count, duration_ms, error_message, response_json)
		VALUES ('legacy-scan', 'legacy-site', '2026-01-01T00:00:01Z', '127.0.0.1', '22,80',
			1, 1000, 4, 1, 2, 15, '', '{}')`); err != nil {
		t.Fatalf("insert legacy scan row: %v", err)
	}
	if _, err := s.db.Exec(`PRAGMA user_version = 11`); err != nil {
		t.Fatalf("set legacy schema version: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("close fresh store: %v", err)
	}

	reopened, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open legacy workspace: %v", err)
	}
	defer reopened.Close()

	columns := map[string]bool{}
	rows, err := reopened.db.Query(`PRAGMA table_info(site_port_scan_history)`)
	if err != nil {
		t.Fatalf("table_info: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var cid, notNull, pk int
		var name, columnType string
		var defaultValue sql.NullString
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &pk); err != nil {
			t.Fatalf("scan table_info: %v", err)
		}
		columns[name] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate table_info rows: %v", err)
	}
	for _, col := range []string{"target_cidr", "task_id", "enhanced", "banner_count", "fingerprint_count", "udp_probe_count", "udp_responded_count"} {
		if !columns[col] {
			t.Fatalf("migration did not add column %q", col)
		}
	}
	var indexName string
	if err := reopened.db.QueryRow(`SELECT name FROM sqlite_master WHERE type='index' AND name='idx_site_port_scan_history_task'`).Scan(&indexName); err != nil {
		t.Fatalf("task index was not created after additive migration: %v", err)
	}
	var count int
	if err := reopened.db.QueryRow(`SELECT COUNT(*) FROM site_port_scan_history WHERE id='legacy-scan'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("legacy port scan row count=%d err=%v, want preserved row", count, err)
	}
	if _, err := reopened.AppendPortScanHistory(ctx, PortScanHistoryEntry{
		ID:        "new-scan",
		SiteID:    "legacy-site",
		CreatedAt: "2026-01-01T00:00:02Z",
		TargetIP:  "127.0.0.1",
		TaskID:    "task-from-new-schema",
		Response:  []byte(`{}`),
	}, DefaultPortScanHistoryLimit); err != nil {
		t.Fatalf("AppendPortScanHistory after migration: %v", err)
	}
}
