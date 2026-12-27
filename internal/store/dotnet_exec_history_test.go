package store

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestDotNetExecHistoryAppendFilterRetentionAndSummary(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "dotnet_exec_history.db"))
	if err != nil {
		t.Fatalf("Open store: %v", err)
	}
	defer func() { _ = s.Close() }()

	if ver, err := s.UserVersion(); err != nil {
		t.Fatalf("UserVersion: %v", err)
	} else if ver != SchemaVersion {
		t.Fatalf("schema version = %d, want %d", ver, SchemaVersion)
	}

	site := Site{
		ID:       "site-dotnet-hist",
		Name:     "DotNetSite",
		Endpoint: "http://127.0.0.1:9001/noone",
		PSKHex:   "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		Runtime:  "dotnet",
	}
	if err := s.CreateSite(ctx, site); err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	baseTS := time.Date(2026, 12, 27, 1, 0, 0, 0, time.UTC)
	for i := range DefaultDotNetExecHistoryLimit + 5 {
		panel := "assembly"
		status := "ok"
		if i%2 == 1 {
			panel = "snippet"
			status = "error"
		}
		_, err := s.AppendDotNetExecHistory(ctx, DotNetExecHistoryEntry{
			ID:            fmt.Sprintf("dn-%03d", i),
			SiteID:        site.ID,
			CreatedAt:     baseTS.Add(time.Duration(i) * time.Second).Format(time.RFC3339Nano),
			Panel:         panel,
			Action:        "run",
			PluginID:      "dotnet." + panel,
			PluginVer:     "1.0.0",
			Status:        status,
			TargetSummary: fmt.Sprintf("target-%03d", i),
			Request:       json.RawMessage(`{"secret":"keep-plaintext"}`),
			Response:      json.RawMessage(fmt.Sprintf(`{"idx":%d}`, i)),
		}, DefaultDotNetExecHistoryLimit)
		if err != nil {
			t.Fatalf("AppendDotNetExecHistory(%d): %v", i, err)
		}
	}

	all, err := s.ListDotNetExecHistory(ctx, site.ID, DotNetExecHistoryQuery{Limit: MaxDotNetExecHistoryLimit})
	if err != nil {
		t.Fatalf("ListDotNetExecHistory all: %v", err)
	}
	if len(all) != DefaultDotNetExecHistoryLimit {
		t.Fatalf("retained rows = %d, want %d", len(all), DefaultDotNetExecHistoryLimit)
	}
	if all[0].ID != "dn-054" {
		t.Fatalf("newest entry = %q, want dn-054", all[0].ID)
	}
	if string(all[0].Request) != `{"secret":"keep-plaintext"}` {
		t.Fatalf("unexpected request json: %s", all[0].Request)
	}

	latestOnly, err := s.ListDotNetExecHistory(ctx, site.ID, DotNetExecHistoryQuery{
		Panel:           "snippet",
		IncludeResponse: "latest",
	})
	if err != nil {
		t.Fatalf("ListDotNetExecHistory snippet/latest: %v", err)
	}
	if len(latestOnly) == 0 {
		t.Fatal("expected filtered snippet entries")
	}
	for i, item := range latestOnly {
		if item.Panel != "snippet" {
			t.Fatalf("item %d panel = %q, want snippet", i, item.Panel)
		}
		if i == 0 && len(item.Response) == 0 {
			t.Fatal("expected latest response present")
		}
		if i > 0 && len(item.Response) != 0 {
			t.Fatalf("item %d should omit response when include_response=latest", i)
		}
	}

	single, err := s.ListDotNetExecHistory(ctx, site.ID, DotNetExecHistoryQuery{
		EntryID:         "dn-050",
		IncludeResponse: "none",
	})
	if err != nil {
		t.Fatalf("ListDotNetExecHistory by entry_id: %v", err)
	}
	if len(single) != 1 || single[0].ID != "dn-050" || len(single[0].Response) == 0 {
		t.Fatalf("expected single entry with full response for entry_id=dn-050, got %+v", single)
	}
	otherSiteSingle, err := s.ListDotNetExecHistory(ctx, "other-site", DotNetExecHistoryQuery{
		EntryID: "dn-050",
	})
	if err != nil {
		t.Fatalf("ListDotNetExecHistory cross-site entry_id: %v", err)
	}
	if len(otherSiteSingle) != 0 {
		t.Fatalf("expected cross-site entry_id query to return 0 rows, got %d", len(otherSiteSingle))
	}

	summary, err := s.GetSiteCacheSummary(ctx, site.ID)
	if err != nil {
		t.Fatalf("GetSiteCacheSummary: %v", err)
	}
	if summary.DotNetExec != DefaultDotNetExecHistoryLimit {
		t.Fatalf("summary.DotNetExec = %d, want %d", summary.DotNetExec, DefaultDotNetExecHistoryLimit)
	}

	caps, err := s.ListCapabilities(ctx)
	if err != nil {
		t.Fatalf("ListCapabilities: %v", err)
	}
	capMap := make(map[string]CapabilityRegistryEntry, len(caps))
	for _, c := range caps {
		capMap[c.PluginID] = c
	}
	for _, pid := range []string{"dotnet.assembly", "dotnet.snippet", "dotnet.interop", "dotnet.bundle"} {
		rec, ok := capMap[pid]
		if !ok {
			t.Fatalf("missing seeded capability %s", pid)
		}
		if rec.Version != "1.0.0" || rec.ExecutionMode != "in_process_payload" {
			t.Fatalf("unexpected capability %s: %+v", pid, rec)
		}
	}

	if err := s.DeleteSite(ctx, site.ID); err != nil {
		t.Fatalf("DeleteSite: %v", err)
	}
	afterDelete, err := s.ListDotNetExecHistory(ctx, site.ID, DotNetExecHistoryQuery{})
	if err != nil {
		t.Fatalf("ListDotNetExecHistory after delete: %v", err)
	}
	if len(afterDelete) != 0 {
		t.Fatalf("expected cascade delete to remove history, got %d", len(afterDelete))
	}
}

func TestMigrateV17ToV18DotNetCodeExec(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "v17_upgrade.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open initial: %v", err)
	}

	site := Site{
		ID:       "site-v17",
		Name:     "V17DotNet",
		Endpoint: "http://127.0.0.1:9002/noone",
		PSKHex:   "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		Runtime:  "dotnet",
	}
	if err := s.CreateSite(ctx, site); err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	ts := time.Date(2026, 12, 27, 2, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
	if _, err := s.db.Exec(
		`INSERT INTO collection_runs (id, site_id, client_id, status, started_at, finished_at) VALUES ('run-v17', ?, 'test', 'succeeded', ?, ?)`,
		site.ID, ts, ts,
	); err != nil {
		t.Fatalf("insert collection_run: %v", err)
	}
	if _, err := s.db.Exec(
		`INSERT INTO snapshots (run_id, site_id, observed_at, received_at, schema_version, collector_version, runtime, summary_text, body_json)
		 VALUES ('run-v17', ?, ?, ?, '1.0', '1.0.0', 'dotnet', 'ok', '{"host":{"os_family":"linux","os_name":"Debian"},"runtime":{"language_version":".NET 8.0"}}')`,
		site.ID, ts, ts,
	); err != nil {
		t.Fatalf("insert snapshot: %v", err)
	}
	if _, err := s.db.Exec(
		`INSERT OR REPLACE INTO site_snapshot_summaries (site_id, snapshot_count, latest_received_at, latest_run_id, has_host_os, os_family, os_name, has_runtime_info, runtime_version)
		 VALUES (?, 1, ?, 'run-v17', 1, 'linux', 'Debian', 1, '.NET 8.0')`,
		site.ID, ts,
	); err != nil {
		t.Fatalf("seed site_snapshot_summaries: %v", err)
	}

	// Simulate a schema v18 DB prior to dotnet_code_exec additions.
	if _, err := s.db.Exec(`DROP TABLE IF EXISTS site_dotnet_exec_history`); err != nil {
		t.Fatalf("drop site_dotnet_exec_history: %v", err)
	}
	if _, err := s.db.Exec(`DELETE FROM capability_registry WHERE plugin_id IN ('dotnet.assembly','dotnet.snippet','dotnet.interop','dotnet.bundle')`); err != nil {
		t.Fatalf("delete dotnet capability_registry rows: %v", err)
	}
	if _, err := s.db.Exec(`PRAGMA user_version = 18`); err != nil {
		t.Fatalf("set user_version=18: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close v18 db: %v", err)
	}

	upgraded, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open upgraded v19 db: %v", err)
	}
	defer func() { _ = upgraded.Close() }()

	if ver, err := upgraded.UserVersion(); err != nil {
		t.Fatalf("UserVersion after upgrade: %v", err)
	} else if ver != SchemaVersion {
		t.Fatalf("upgraded version = %d, want %d", ver, SchemaVersion)
	}

	backups, err := filepath.Glob(fmt.Sprintf("%s.schema%d.*.bak", dbPath, SchemaVersion))
	if err != nil {
		t.Fatalf("glob schema%d backups: %v", SchemaVersion, err)
	}
	if len(backups) != 1 {
		t.Fatalf("expected 1 schema%d migration backup, got %v", SchemaVersion, backups)
	}

	stats, err := upgraded.GetAllSiteSnapshotStats(ctx)
	if err != nil {
		t.Fatalf("GetAllSiteSnapshotStats: %v", err)
	}
	if stat, ok := stats[site.ID]; !ok || stat.Count != 1 {
		t.Fatalf("expected site_snapshot_summaries preserved across v18->v19 upgrade, got %+v", stats)
	}

	if _, err := upgraded.AppendDotNetExecHistory(ctx, DotNetExecHistoryEntry{
		ID:       "dn-v18-1",
		SiteID:   site.ID,
		Panel:    "assembly",
		Action:   "inspect",
		PluginID: "dotnet.assembly",
		Status:   "ok",
		Response: json.RawMessage(`{"ok":true}`),
	}, DefaultDotNetExecHistoryLimit); err != nil {
		t.Fatalf("AppendDotNetExecHistory after upgrade: %v", err)
	}
	items, err := upgraded.ListDotNetExecHistory(ctx, site.ID, DotNetExecHistoryQuery{EntryID: "dn-v18-1"})
	if err != nil || len(items) != 1 {
		t.Fatalf("ListDotNetExecHistory after upgrade: len=%d err=%v", len(items), err)
	}

	caps, err := upgraded.ListCapabilities(ctx)
	if err != nil {
		t.Fatalf("ListCapabilities after upgrade: %v", err)
	}
	capMap := make(map[string]CapabilityRegistryEntry, len(caps))
	for _, c := range caps {
		capMap[c.PluginID] = c
	}
	for _, pid := range []string{"dotnet.assembly", "dotnet.snippet", "dotnet.interop", "dotnet.bundle"} {
		if _, ok := capMap[pid]; !ok {
			t.Fatalf("missing seeded capability %s after v18->v19 upgrade", pid)
		}
	}
}
