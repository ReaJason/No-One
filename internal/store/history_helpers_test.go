package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func openHistoryHelperTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "history-helpers.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestWithTxCommitAndRollback(t *testing.T) {
	ctx := context.Background()
	s := openHistoryHelperTestStore(t)
	insertTestSiteAndGroup(t, s, DefaultGroupID, DefaultGroupName, "site-tx", "Site TX", false)

	sentinel := errors.New("abort tx")
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		if _, execErr := tx.ExecContext(ctx,
			`INSERT INTO cmd_exec_history (id, site_id, created_at, cmd, cwd_before) VALUES (?, ?, ?, ?, ?)`,
			"tx-rollback", "site-tx", "2026-01-01T00:00:01.000000000Z", "id", "/",
		); execErr != nil {
			return execErr
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("withTx rollback error = %v, want %v", err, sentinel)
	}

	entries, err := s.ListCmdExecHistory(ctx, "site-tx", 10)
	if err != nil {
		t.Fatalf("ListCmdExecHistory after rollback: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected 0 entries after rollback, got %d", len(entries))
	}

	if err := s.withTx(ctx, func(tx *sql.Tx) error {
		_, execErr := tx.ExecContext(ctx,
			`INSERT INTO cmd_exec_history (id, site_id, created_at, cmd, cwd_before) VALUES (?, ?, ?, ?, ?)`,
			"tx-commit", "site-tx", "2026-01-01T00:00:02.000000000Z", "whoami", "/",
		)
		return execErr
	}); err != nil {
		t.Fatalf("withTx commit: %v", err)
	}

	entries, err = s.ListCmdExecHistory(ctx, "site-tx", 10)
	if err != nil {
		t.Fatalf("ListCmdExecHistory after commit: %v", err)
	}
	if len(entries) != 1 || entries[0].ID != "tx-commit" {
		t.Fatalf("entries after commit = %+v, want [tx-commit]", entries)
	}
}

func TestPruneSiteHistoryPlainOrderColumnsAndIsolation(t *testing.T) {
	ctx := context.Background()
	s := openHistoryHelperTestStore(t)
	insertTestSiteAndGroup(t, s, DefaultGroupID, DefaultGroupName, "site-a", "Site A", false)
	insertTestSiteAndGroup(t, s, DefaultGroupID, DefaultGroupName, "site-b", "Site B", false)

	// 1. created_at ordering with identical timestamp id tie-breaking + cross-site isolation.
	for _, row := range []CmdExecHistoryEntry{
		{ID: "c1", SiteID: "site-a", CreatedAt: "2026-01-01T00:00:01Z", Cmd: "echo 1"},
		{ID: "c2", SiteID: "site-a", CreatedAt: "2026-01-01T00:00:02Z", Cmd: "echo 2"},
		{ID: "c3", SiteID: "site-a", CreatedAt: "2026-01-01T00:00:02Z", Cmd: "echo 3"},
		{ID: "b1", SiteID: "site-b", CreatedAt: "2026-01-01T00:00:01Z", Cmd: "echo b1"},
	} {
		if _, err := s.AppendCmdExecHistory(ctx, row, 2); err != nil {
			t.Fatalf("AppendCmdExecHistory %s: %v", row.ID, err)
		}
	}
	gotCmdA, err := s.ListCmdExecHistory(ctx, "site-a", 10)
	if err != nil {
		t.Fatalf("ListCmdExecHistory site-a: %v", err)
	}
	if len(gotCmdA) != 2 || gotCmdA[0].ID != "c2" || gotCmdA[1].ID != "c3" {
		t.Fatalf("site-a cmd history = %+v, want [c2, c3]", gotCmdA)
	}
	gotCmdB, err := s.ListCmdExecHistory(ctx, "site-b", 10)
	if err != nil {
		t.Fatalf("ListCmdExecHistory site-b: %v", err)
	}
	if len(gotCmdB) != 1 || gotCmdB[0].ID != "b1" {
		t.Fatalf("site-b cmd history = %+v, want [b1]", gotCmdB)
	}

	// 2. executed_at ordering on database_query_history.
	for _, row := range []DatabaseQueryHistoryEntry{
		{ID: "q1", SiteID: "site-a", Engine: "mysql", SQLText: "SELECT 1", ExecutedAt: "2026-01-01T00:00:01Z"},
		{ID: "q2", SiteID: "site-a", Engine: "mysql", SQLText: "SELECT 2", ExecutedAt: "2026-01-01T00:00:02Z"},
		{ID: "q3", SiteID: "site-a", Engine: "mysql", SQLText: "SELECT 3", ExecutedAt: "2026-01-01T00:00:03Z"},
	} {
		if _, err := s.AppendDatabaseQueryHistory(ctx, row, 2); err != nil {
			t.Fatalf("AppendDatabaseQueryHistory %s: %v", row.ID, err)
		}
	}
	gotDB, err := s.ListDatabaseQueryHistory(ctx, "site-a", DatabaseQueryHistoryFilter{Limit: 10})
	if err != nil {
		t.Fatalf("ListDatabaseQueryHistory: %v", err)
	}
	if len(gotDB) != 2 || gotDB[0].ID != "q3" || gotDB[1].ID != "q2" {
		t.Fatalf("database query history = %+v, want [q3, q2]", gotDB)
	}

	// 3. cached_at ordering on site_fs_file_cache.
	for _, row := range []CachedFSFileEntry{
		{ID: "f1", SiteID: "site-a", PathKey: "/a", ResolvedPath: "/a", Mode: "text", CachedAt: "2026-01-01T00:00:01Z", Response: json.RawMessage(`{"ok":1}`)},
		{ID: "f2", SiteID: "site-a", PathKey: "/b", ResolvedPath: "/b", Mode: "text", CachedAt: "2026-01-01T00:00:02Z", Response: json.RawMessage(`{"ok":2}`)},
		{ID: "f3", SiteID: "site-a", PathKey: "/c", ResolvedPath: "/c", Mode: "text", CachedAt: "2026-01-01T00:00:03Z", Response: json.RawMessage(`{"ok":3}`)},
	} {
		if err := s.UpsertFSFileCache(ctx, row, 2); err != nil {
			t.Fatalf("UpsertFSFileCache %s: %v", row.ID, err)
		}
	}
	gotFS, err := s.ListFSFileCacheSummary(ctx, "site-a", 10)
	if err != nil {
		t.Fatalf("ListFSFileCacheSummary: %v", err)
	}
	if len(gotFS) != 2 || gotFS[0].ID != "f3" || gotFS[1].ID != "f2" {
		t.Fatalf("fs file cache = %+v, want [f3, f2]", gotFS)
	}
}

func TestPruneGlobalHistoryGenerator(t *testing.T) {
	ctx := context.Background()
	s := openHistoryHelperTestStore(t)

	for _, row := range []GeneratorHistoryEntry{
		{ID: "g1", CreatedAt: "2026-01-01T00:00:01Z", Runtime: "php", Mode: "builtin", Filename: "a.php", SHA256: "111", Script: json.RawMessage(`{"a":1}`)},
		{ID: "g2", CreatedAt: "2026-01-01T00:00:02Z", Runtime: "php", Mode: "builtin", Filename: "b.php", SHA256: "222", Script: json.RawMessage(`{"a":2}`)},
		{ID: "g3", CreatedAt: "2026-01-01T00:00:03Z", Runtime: "php", Mode: "builtin", Filename: "c.php", SHA256: "333", Script: json.RawMessage(`{"a":3}`)},
	} {
		if _, err := s.AppendGeneratorHistory(ctx, row, 2); err != nil {
			t.Fatalf("AppendGeneratorHistory %s: %v", row.ID, err)
		}
	}
	got, err := s.ListGeneratorHistory(ctx, 10)
	if err != nil {
		t.Fatalf("ListGeneratorHistory: %v", err)
	}
	if len(got) != 2 || got[0].ID != "g3" || got[1].ID != "g2" {
		t.Fatalf("generator history = %+v, want [g3, g2]", got)
	}

	// Verify spec guardrail rejects mismatched site-scoped spec.
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		return pruneGlobalHistoryTx(ctx, tx, historySpecCmdExec, 2)
	})
	if err == nil {
		t.Fatal("expected pruneGlobalHistoryTx to reject site-scoped spec")
	}
}

func TestPruneSiteHistoryWithStatusFilters(t *testing.T) {
	ctx := context.Background()
	s := openHistoryHelperTestStore(t)
	insertTestSiteAndGroup(t, s, DefaultGroupID, DefaultGroupName, "site-st", "Site Status", false)

	// 1. site_http_download_tasks prunes only terminal statuses (completed/failed/canceled) while keeping running/queued.
	for _, rec := range []HTTPDownloadTaskRecord{
		{ID: "dl-run", SiteID: "site-st", Status: "running", CreatedAt: "2026-01-01T00:00:01Z", Task: json.RawMessage(`{"s":"running"}`)},
		{ID: "dl-term-1", SiteID: "site-st", Status: "completed", CreatedAt: "2026-01-01T00:00:02Z", Task: json.RawMessage(`{"s":"completed"}`)},
		{ID: "dl-term-2", SiteID: "site-st", Status: "failed", CreatedAt: "2026-01-01T00:00:03Z", Task: json.RawMessage(`{"s":"failed"}`)},
		{ID: "dl-term-3", SiteID: "site-st", Status: "canceled", CreatedAt: "2026-01-01T00:00:04Z", Task: json.RawMessage(`{"s":"canceled"}`)},
	} {
		if err := s.UpsertHTTPDownloadTask(ctx, rec, 2); err != nil {
			t.Fatalf("UpsertHTTPDownloadTask %s: %v", rec.ID, err)
		}
	}
	dlTasks, _, err := s.ListAndSummarizeHTTPDownloadTasks(ctx, "site-st", "", 10, 0)
	if err != nil {
		t.Fatalf("ListAndSummarizeHTTPDownloadTasks: %v", err)
	}
	if len(dlTasks) != 3 {
		t.Fatalf("download tasks len = %d (%+v), want 3 (running + 2 newest terminal)", len(dlTasks), dlTasks)
	}
	seenDL := map[string]bool{}
	for _, rec := range dlTasks {
		seenDL[rec.ID] = true
	}
	if !seenDL["dl-run"] || !seenDL["dl-term-2"] || !seenDL["dl-term-3"] || seenDL["dl-term-1"] {
		t.Fatalf("unexpected retained download tasks: %+v", seenDL)
	}

	// 2. site_port_scan_cidr_tasks prunes only non-active statuses (NOT IN queued, running).
	for _, task := range []PortScanCIDRTask{
		{ID: "ps-queued", SiteID: "site-st", Status: PortScanCIDRStatusQueued, CIDR: "10.0.0.0/24", CreatedAt: "2026-01-01T00:00:01Z"},
		{ID: "ps-done-1", SiteID: "site-st", Status: PortScanCIDRStatusCompleted, CIDR: "10.0.1.0/24", CreatedAt: "2026-01-01T00:00:02Z"},
		{ID: "ps-done-2", SiteID: "site-st", Status: PortScanCIDRStatusFailed, CIDR: "10.0.2.0/24", CreatedAt: "2026-01-01T00:00:03Z"},
		{ID: "ps-done-3", SiteID: "site-st", Status: PortScanCIDRStatusCancelled, CIDR: "10.0.3.0/24", CreatedAt: "2026-01-01T00:00:04Z"},
	} {
		if _, err := s.CreatePortScanCIDRTask(ctx, task, 2); err != nil {
			t.Fatalf("CreatePortScanCIDRTask %s: %v", task.ID, err)
		}
	}
	psTasks, err := s.ListPortScanCIDRTask(ctx, "site-st", 10)
	if err != nil {
		t.Fatalf("ListPortScanCIDRTask: %v", err)
	}
	if len(psTasks) != 3 {
		t.Fatalf("port scan cidr tasks len = %d (%+v), want 3 (queued + 2 newest non-active)", len(psTasks), psTasks)
	}
	seenPS := map[string]bool{}
	for _, task := range psTasks {
		seenPS[task.ID] = true
	}
	if !seenPS["ps-queued"] || !seenPS["ps-done-2"] || !seenPS["ps-done-3"] || seenPS["ps-done-1"] {
		t.Fatalf("unexpected retained port scan cidr tasks: %+v", seenPS)
	}
}

func TestGetHistoryResponseJSON(t *testing.T) {
	ctx := context.Background()
	s := openHistoryHelperTestStore(t)
	insertTestSiteAndGroup(t, s, DefaultGroupID, DefaultGroupName, "site-resp", "Site Resp", false)

	// Missing row returns sql.ErrNoRows.
	if _, err := s.getHistoryResponseJSON(ctx, historySpecHTTPRepeater, "site-resp", "missing"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing row err = %v, want sql.ErrNoRows", err)
	}

	// Empty response returns nil, nil.
	if _, err := s.AppendHTTPRepeaterHistory(ctx, HTTPRepeaterHistoryEntry{
		ID: "hr-empty", SiteID: "site-resp", Method: "GET", URL: "http://example.local",
		Draft: json.RawMessage(`{"method":"GET"}`),
	}, 10); err != nil {
		t.Fatalf("AppendHTTPRepeaterHistory empty: %v", err)
	}
	raw, err := s.getHistoryResponseJSON(ctx, historySpecHTTPRepeater, "site-resp", "hr-empty")
	if err != nil || raw != nil {
		t.Fatalf("empty response = (%q, %v), want (nil, nil)", string(raw), err)
	}

	// Valid response returns raw JSON.
	if _, err := s.AppendHTTPRepeaterHistory(ctx, HTTPRepeaterHistoryEntry{
		ID: "hr-ok", SiteID: "site-resp", Method: "GET", URL: "http://example.local",
		Draft: json.RawMessage(`{"method":"GET"}`), Response: json.RawMessage(`{"status":200}`),
	}, 10); err != nil {
		t.Fatalf("AppendHTTPRepeaterHistory ok: %v", err)
	}
	raw, err = s.getHistoryResponseJSON(ctx, historySpecHTTPRepeater, "site-resp", "hr-ok")
	if err != nil || string(raw) != `{"status":200}` {
		t.Fatalf("valid response = (%q, %v), want (%q, nil)", string(raw), err, `{"status":200}`)
	}

	// Corrupt JSON formats error with "entry " prefix for http_repeater_history and without for other tables.
	if _, err := s.db.ExecContext(ctx, `UPDATE http_repeater_history SET response_json = '{bad' WHERE id = 'hr-ok'`); err != nil {
		t.Fatalf("corrupt http_repeater_history: %v", err)
	}
	_, err = s.getHistoryResponseJSON(ctx, historySpecHTTPRepeater, "site-resp", "hr-ok")
	if err == nil || !strings.Contains(err.Error(), "invalid http_repeater_history response_json for entry hr-ok") {
		t.Fatalf("corrupt http_repeater_history err = %v", err)
	}

	if _, err := s.AppendProcNetHistory(ctx, ProcNetHistoryEntry{
		ID: "pn-bad", SiteID: "site-resp", Response: json.RawMessage(`{"ok":true}`),
	}, 10); err != nil {
		t.Fatalf("AppendProcNetHistory: %v", err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE site_proc_net_history SET response_json = '{bad' WHERE id = 'pn-bad'`); err != nil {
		t.Fatalf("corrupt site_proc_net_history: %v", err)
	}
	_, err = s.getHistoryResponseJSON(ctx, historySpecProcNet, "site-resp", "pn-bad")
	if err == nil || !strings.Contains(err.Error(), "invalid site_proc_net_history response_json for pn-bad") {
		t.Fatalf("corrupt site_proc_net_history err = %v", err)
	}
}

func TestQueryHistoryResponseModesLatestAndLatestPair(t *testing.T) {
	ctx := context.Background()
	s := openHistoryHelperTestStore(t)
	insertTestSiteAndGroup(t, s, DefaultGroupID, DefaultGroupName, "site-mode", "Site Mode", false)

	for _, e := range []ProcNetHistoryEntry{
		{ID: "p1", SiteID: "site-mode", CreatedAt: "2026-01-01T00:00:01Z", Response: json.RawMessage(`{"n":1}`)},
		{ID: "p2", SiteID: "site-mode", CreatedAt: "2026-01-01T00:00:02Z", Response: json.RawMessage(`{"n":2}`)},
		{ID: "p3", SiteID: "site-mode", CreatedAt: "2026-01-01T00:00:03Z", Response: json.RawMessage(`{"n":3}`)},
		{ID: "p4", SiteID: "site-mode", CreatedAt: "2026-01-01T00:00:04Z"}, // no response
	} {
		if _, err := s.AppendProcNetHistory(ctx, e, 10); err != nil {
			t.Fatalf("AppendProcNetHistory %s: %v", e.ID, err)
		}
	}

	latest, err := s.QueryProcNetHistory(ctx, "site-mode", ProcNetHistoryQuery{
		Limit:        10,
		ResponseMode: ProcNetHistoryResponseLatest,
	})
	if err != nil {
		t.Fatalf("QueryProcNetHistory(latest): %v", err)
	}
	if len(latest) != 4 || len(latest[0].Response) != 0 || string(latest[1].Response) != `{"n":3}` || len(latest[2].Response) != 0 {
		t.Fatalf("latest mode unexpected responses: %+v", latest)
	}

	pair, err := s.QueryProcNetHistory(ctx, "site-mode", ProcNetHistoryQuery{
		Limit:        10,
		ResponseMode: ProcNetHistoryResponseLatestPair,
	})
	if err != nil {
		t.Fatalf("QueryProcNetHistory(latest_pair): %v", err)
	}
	if len(pair) != 4 || len(pair[0].Response) != 0 || string(pair[1].Response) != `{"n":3}` || string(pair[2].Response) != `{"n":2}` || len(pair[3].Response) != 0 {
		t.Fatalf("latest_pair mode unexpected responses: %+v", pair)
	}

	// Non-procnet tables must reject latest_pair with their own mode label.
	if _, err := s.QueryHTTPRepeaterHistory(ctx, "site-mode", HTTPRepeaterHistoryQuery{
		Limit:        10,
		ResponseMode: HTTPRepeaterHistoryResponseMode("latest_pair"),
	}); err == nil || !strings.Contains(err.Error(), `unsupported http repeater history response mode "latest_pair"`) {
		t.Fatalf("expected unsupported mode error for http repeater latest_pair, got %v", err)
	}
}

func TestSnapshotSummarySharedScanner(t *testing.T) {
	ctx := context.Background()
	s := openHistoryHelperTestStore(t)
	insertTestSiteAndGroup(t, s, DefaultGroupID, DefaultGroupName, "site-snap-1", "Snap 1", false)
	insertTestSiteAndGroup(t, s, DefaultGroupID, DefaultGroupName, "site-snap-2", "Snap 2", false)

	completeTestSnapshot(t, s, "site-snap-1", "run-1", "2026-01-01T00:00:01Z",
		`{"host":{"os_family":"linux","os_name":"Ubuntu","os_version":"24.04","kernel_version":"6.8","arch":"amd64"},"container":{"is_container":true,"runtime":"docker","k8s_detected":false},"runtime":{"language_version":"8.3","container":"fpm","sapi_or_host":"fpm-fcgi"}}`)
	completeTestSnapshot(t, s, "site-snap-2", "run-2", "2026-01-01T00:00:02Z", `{}`)

	single, err := s.GetSiteSnapshotStat(ctx, "site-snap-1")
	if err != nil {
		t.Fatalf("GetSiteSnapshotStat: %v", err)
	}
	if single.Count != 1 || single.HostOS == nil || single.HostOS.OSName != "Ubuntu" || !single.HostOS.IsContainer || single.RuntimeInfo == nil || single.RuntimeInfo.Version != "8.3" {
		t.Fatalf("unexpected single summary: %+v", single)
	}

	all, err := s.GetAllSiteSnapshotStats(ctx)
	if err != nil {
		t.Fatalf("GetAllSiteSnapshotStats: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("GetAllSiteSnapshotStats len = %d, want 2", len(all))
	}
	if all["site-snap-1"].HostOS == nil || all["site-snap-1"].HostOS.OSName != "Ubuntu" {
		t.Fatalf("multi-site summary site-snap-1 mismatch: %+v", all["site-snap-1"])
	}
	if all["site-snap-2"].Count != 1 || all["site-snap-2"].HostOS != nil || all["site-snap-2"].RuntimeInfo != nil {
		t.Fatalf("multi-site summary site-snap-2 mismatch: %+v", all["site-snap-2"])
	}
}
