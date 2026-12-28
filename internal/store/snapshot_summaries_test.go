package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func insertTestSiteAndGroup(t *testing.T, s *Store, groupID, groupName, siteID, siteName string, archived bool) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if groupID != DefaultGroupID {
		_, err := s.db.ExecContext(ctx,
			`INSERT OR IGNORE INTO site_groups (id, name, parent_id, sort_order, is_default, created_at)
			 VALUES (?, ?, NULL, 1, 0, ?)`,
			groupID, groupName, now,
		)
		if err != nil {
			t.Fatalf("insert group %s: %v", groupID, err)
		}
	}
	var archivedAt *string
	if archived {
		ts := now
		archivedAt = &ts
	}
	if err := s.CreateSite(ctx, Site{
		ID:            siteID,
		GroupID:       groupID,
		Name:          siteName,
		Runtime:       "php",
		Endpoint:      "https://example.local/" + siteID,
		CredentialRef: "cred-" + siteID,
		CreatedAt:     now,
		ArchivedAt:    archivedAt,
	}); err != nil {
		t.Fatalf("CreateSite %s: %v", siteID, err)
	}
}

func completeTestSnapshot(t *testing.T, s *Store, siteID, runID, at, bodyJSON string) {
	t.Helper()
	ctx := context.Background()
	if _, _, err := s.StartCollectionRun(ctx, CollectionRun{
		ID:        runID,
		SiteID:    siteID,
		ClientID:  "test",
		Status:    "running",
		StartedAt: at,
	}); err != nil {
		t.Fatalf("StartCollectionRun %s: %v", runID, err)
	}
	if err := s.CompleteCollectionRun(ctx, Snapshot{
		RunID:            runID,
		SiteID:           siteID,
		ObservedAt:       at,
		ReceivedAt:       at,
		SchemaVersion:    "1.0",
		CollectorVersion: "1.0.0",
		Runtime:          "php",
		SummaryText:      "ok",
		BodyJSON:         bodyJSON,
	}, ActivityEntry{
		ID:           "act-" + runID,
		CreatedAt:    at,
		ActorType:    "admin",
		ClientID:     "test",
		RequestID:    "req-" + runID,
		Action:       "diag.collect",
		TargetSiteID: siteID,
		Decision:     "allow",
		ResultCode:   "ok",
	}); err != nil {
		t.Fatalf("CompleteCollectionRun %s: %v", runID, err)
	}
}

func TestMaterializedSummaryParityWithExtractSnapshotSummaryFromBody(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "parity.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	cases := []struct {
		name     string
		bodyJSON string
	}{
		{
			name:     "empty_body",
			bodyJSON: "   ",
		},
		{
			name:     "unknown_os_and_none_container",
			bodyJSON: `{"host":{"os_family":"  Unknown  ","arch":"amd64"},"container":{"is_container":false,"runtime":"none","k8s_detected":false},"runtime":{"language_version":"  "}}`,
		},
		{
			name:     "k8s_container_with_unknown_runtime",
			bodyJSON: `{"host":{"os_family":"unknown"},"container":{"is_container":false,"runtime":"unknown","k8s_detected":true},"runtime":{"language_version":" 21.0.2 ","container":" tomcat ","sapi_or_host":" servlet "}}`,
		},
		{
			name:     "full_linux_docker_metadata",
			bodyJSON: `{"host":{"os_family":" linux ","os_name":" Debian 12 ","os_version":" 6.8.0 ","kernel_version":" 6.8.0-45 ","arch":" arm64 "},"container":{"is_container":true,"runtime":" docker ","k8s_detected":true},"runtime":{"language_version":" 8.3.6 ","container":" php-fpm ","sapi_or_host":" fpm-fcgi "}}`,
		},
	}

	base := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	for idx, tc := range cases {
		siteID := "site-" + tc.name
		insertTestSiteAndGroup(t, s, DefaultGroupID, DefaultGroupName, siteID, tc.name, false)
		at := base.Add(time.Duration(idx) * time.Minute).Format(time.RFC3339Nano)
		completeTestSnapshot(t, s, siteID, "run-"+tc.name, at, tc.bodyJSON)

		wantHost, wantRT, err := extractSnapshotSummaryFromBody(tc.bodyJSON)
		if err != nil {
			t.Fatalf("%s: extractSnapshotSummaryFromBody: %v", tc.name, err)
		}

		gotSingle, err := s.GetSiteSnapshotStat(ctx, siteID)
		if err != nil {
			t.Fatalf("%s: GetSiteSnapshotStat: %v", tc.name, err)
		}
		if gotSingle.Count != 1 || gotSingle.LatestAt != at {
			t.Fatalf("%s: single stat count=%d latest=%q, want 1 / %q", tc.name, gotSingle.Count, gotSingle.LatestAt, at)
		}
		if !reflect.DeepEqual(gotSingle.HostOS, wantHost) {
			t.Fatalf("%s: HostOS = %+v, want %+v", tc.name, gotSingle.HostOS, wantHost)
		}
		if !reflect.DeepEqual(gotSingle.RuntimeInfo, wantRT) {
			t.Fatalf("%s: RuntimeInfo = %+v, want %+v", tc.name, gotSingle.RuntimeInfo, wantRT)
		}
	}

	allStats, err := s.GetAllSiteSnapshotStats(ctx)
	if err != nil {
		t.Fatalf("GetAllSiteSnapshotStats: %v", err)
	}
	if len(allStats) != len(cases) {
		t.Fatalf("len(allStats) = %d, want %d", len(allStats), len(cases))
	}
	for _, tc := range cases {
		siteID := "site-" + tc.name
		wantHost, wantRT, _ := extractSnapshotSummaryFromBody(tc.bodyJSON)
		got := allStats[siteID]
		if !reflect.DeepEqual(got.HostOS, wantHost) || !reflect.DeepEqual(got.RuntimeInfo, wantRT) {
			t.Fatalf("%s: GetAllSiteSnapshotStats mismatch: got=%+v wantHost=%+v wantRT=%+v", tc.name, got, wantHost, wantRT)
		}
	}

	// Out-of-order snapshot insertion keeps newer snapshot metadata while incrementing count.
	siteOO := "site-out-of-order"
	insertTestSiteAndGroup(t, s, DefaultGroupID, DefaultGroupName, siteOO, "Out of order", false)
	tNew := base.Add(10 * time.Minute).Format(time.RFC3339Nano)
	tOld := base.Add(5 * time.Minute).Format(time.RFC3339Nano)
	completeTestSnapshot(t, s, siteOO, "run-new", tNew, `{"host":{"os_family":"linux","os_name":"Ubuntu 24.04"},"runtime":{"language_version":"8.3.6"}}`)
	completeTestSnapshot(t, s, siteOO, "run-old", tOld, `{"host":{"os_family":"windows","os_name":"Windows Server"},"runtime":{"language_version":"8.1.0"}}`)

	ooStat, err := s.GetSiteSnapshotStat(ctx, siteOO)
	if err != nil {
		t.Fatalf("GetSiteSnapshotStat out-of-order: %v", err)
	}
	if ooStat.Count != 2 || ooStat.LatestAt != tNew {
		t.Fatalf("out-of-order count=%d latest=%q, want 2 / %q", ooStat.Count, ooStat.LatestAt, tNew)
	}
	if ooStat.HostOS == nil || ooStat.HostOS.OSName != "Ubuntu 24.04" || ooStat.RuntimeInfo == nil || ooStat.RuntimeInfo.Version != "8.3.6" {
		t.Fatalf("out-of-order summary overwritten by older snapshot: %+v", ooStat)
	}
}

func TestLegacyDatabaseBackfillIsIdempotentAndSafe(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "legacy.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	insertTestSiteAndGroup(t, s, DefaultGroupID, DefaultGroupName, "site-rich", "Rich", false)
	insertTestSiteAndGroup(t, s, DefaultGroupID, DefaultGroupName, "site-empty", "Empty", false)
	insertTestSiteAndGroup(t, s, DefaultGroupID, DefaultGroupName, "site-corrupt", "Corrupt", false)
	insertTestSiteAndGroup(t, s, DefaultGroupID, DefaultGroupName, "site-nosnap", "NoSnap", false)

	base := time.Date(2026, 4, 1, 10, 0, 0, 0, time.UTC)
	t1 := base.Format(time.RFC3339Nano)
	t2 := base.Add(time.Minute).Format(time.RFC3339Nano)

	// Simulate a pre-v17 legacy database: drop site_snapshot_summaries and insert raw snapshots directly.
	if _, err := s.db.Exec(`DROP TRIGGER IF EXISTS trg_snapshots_after_delete`); err != nil {
		t.Fatalf("drop trigger: %v", err)
	}
	if _, err := s.db.Exec(`DROP TABLE IF EXISTS site_snapshot_summaries`); err != nil {
		t.Fatalf("drop summary table: %v", err)
	}
	for _, r := range []struct {
		siteID, runID, ts, body string
	}{
		{"site-rich", "r1", t1, `{"host":{"os_family":"linux","os_name":"Old Linux"},"runtime":{"language_version":"8.1.0"}}`},
		{"site-rich", "r2", t2, `{"host":{"os_family":"linux","os_name":"Alpine 3.20","arch":"amd64"},"container":{"is_container":true,"runtime":"containerd","k8s_detected":true},"runtime":{"language_version":"8.3.8","sapi_or_host":"fpm-fcgi"}}`},
		{"site-empty", "r3", t1, ""},
		{"site-corrupt", "r4", t1, "{not-valid-json"},
	} {
		if _, err := s.db.Exec(
			`INSERT INTO collection_runs (id, site_id, client_id, status, started_at, finished_at) VALUES (?, ?, 'legacy', 'succeeded', ?, ?)`,
			r.runID, r.siteID, r.ts, r.ts,
		); err != nil {
			t.Fatalf("insert run %s: %v", r.runID, err)
		}
		if _, err := s.db.Exec(
			`INSERT INTO snapshots (run_id, site_id, observed_at, received_at, schema_version, collector_version, runtime, summary_text, body_json)
			 VALUES (?, ?, ?, ?, '1.0', '1.0.0', 'php', 'ok', ?)`,
			r.runID, r.siteID, r.ts, r.ts, r.body,
		); err != nil {
			t.Fatalf("insert snapshot %s: %v", r.runID, err)
		}
	}
	if _, err := s.db.Exec(`PRAGMA user_version = 16`); err != nil {
		t.Fatalf("downgrade user_version: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// First reopen triggers migration and backfill.
	reopened, err := Open(dbPath)
	if err != nil {
		t.Fatalf("reopen for backfill: %v", err)
	}
	stats, err := reopened.GetAllSiteSnapshotStats(ctx)
	if err != nil {
		t.Fatalf("GetAllSiteSnapshotStats after backfill: %v", err)
	}
	if len(stats) != 3 {
		t.Fatalf("len(stats) = %d, want 3 (site-nosnap excluded)", len(stats))
	}
	rich := stats["site-rich"]
	if rich.Count != 2 || rich.LatestAt != t2 || rich.HostOS == nil || rich.HostOS.OSName != "Alpine 3.20" || !rich.HostOS.K8sDetected || rich.HostOS.ContainerRuntime != "containerd" || rich.RuntimeInfo == nil || rich.RuntimeInfo.Version != "8.3.8" {
		t.Fatalf("unexpected backfilled site-rich stat: %+v", rich)
	}
	empty := stats["site-empty"]
	if empty.Count != 1 || empty.LatestAt != t1 || empty.HostOS != nil || empty.RuntimeInfo != nil {
		t.Fatalf("unexpected backfilled site-empty stat: %+v", empty)
	}
	corrupt := stats["site-corrupt"]
	if corrupt.Count != 1 || corrupt.LatestAt != t1 || corrupt.HostOS != nil || corrupt.RuntimeInfo != nil {
		t.Fatalf("unexpected backfilled site-corrupt stat: %+v", corrupt)
	}
	noSnap, err := reopened.GetSiteSnapshotStat(ctx, "site-nosnap")
	if err != nil || noSnap.Count != 0 || noSnap.HostOS != nil || noSnap.RuntimeInfo != nil {
		t.Fatalf("unexpected site-nosnap stat: %+v err=%v", noSnap, err)
	}
	if err := reopened.Close(); err != nil {
		t.Fatalf("Close reopened: %v", err)
	}

	// Second reopen must be idempotent.
	reopened2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("second reopen: %v", err)
	}
	defer reopened2.Close()
	stats2, err := reopened2.GetAllSiteSnapshotStats(ctx)
	if err != nil {
		t.Fatalf("GetAllSiteSnapshotStats after second reopen: %v", err)
	}
	if !reflect.DeepEqual(stats, stats2) {
		t.Fatalf("backfill not idempotent: first=%+v second=%+v", stats, stats2)
	}
}

func rebuildSiteSnapshotSummaryTx(ctx context.Context, tx *sql.Tx, siteID string) error {
	var cnt int
	var latestAt sql.NullString
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*), MAX(received_at) FROM snapshots WHERE site_id = ?`, siteID,
	).Scan(&cnt, &latestAt); err != nil {
		return err
	}
	if cnt == 0 {
		_, err := tx.ExecContext(ctx, `DELETE FROM site_snapshot_summaries WHERE site_id = ?`, siteID)
		return err
	}
	var latestRunID, bodyJSON string
	if err := tx.QueryRowContext(ctx,
		`SELECT run_id, body_json
		 FROM snapshots
		 WHERE site_id = ?
		 ORDER BY received_at DESC, run_id DESC
		 LIMIT 1`, siteID,
	).Scan(&latestRunID, &bodyJSON); err != nil {
		return err
	}
	hostOS, runtimeInfo, err := extractSnapshotSummaryFromBody(bodyJSON)
	if err != nil {
		return err
	}
	args := summaryInsertArgs(siteID, cnt, latestAt.String, latestRunID, hostOS, runtimeInfo)
	_, err = tx.ExecContext(ctx,
		`INSERT OR REPLACE INTO site_snapshot_summaries (
			site_id, snapshot_count, latest_received_at, latest_run_id,
			has_host_os, os_family, os_name, os_version, kernel_version, arch,
			is_container, container_runtime, k8s_detected,
			has_runtime_info, runtime_version, runtime_container, runtime_sapi_or_host
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		args...,
	)
	return err
}

func deleteTestSnapshot(ctx context.Context, s *Store, runID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var siteID string
	err = tx.QueryRowContext(ctx, `SELECT site_id FROM snapshots WHERE run_id = ?`, runID).Scan(&siteID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM snapshots WHERE run_id = ?`, runID); err != nil {
		return err
	}
	if err := rebuildSiteSnapshotSummaryTx(ctx, tx, siteID); err != nil {
		return err
	}
	return tx.Commit()
}

func pruneTestSiteSnapshots(ctx context.Context, s *Store, siteID string, keepLatest int) (int64, error) {
	if keepLatest < 0 {
		keepLatest = 0
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	var res sql.Result
	if keepLatest == 0 {
		res, err = tx.ExecContext(ctx, `DELETE FROM snapshots WHERE site_id = ?`, siteID)
	} else {
		res, err = tx.ExecContext(ctx,
			`DELETE FROM snapshots
			 WHERE site_id = ?
			   AND run_id NOT IN (
				SELECT run_id FROM snapshots
				WHERE site_id = ?
				ORDER BY received_at DESC, run_id DESC
				LIMIT ?
			   )`,
			siteID, siteID, keepLatest,
		)
	}
	if err != nil {
		return 0, err
	}
	deleted, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	if deleted > 0 {
		if err := rebuildSiteSnapshotSummaryTx(ctx, tx, siteID); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return deleted, nil
}

func TestSnapshotSummarySynchronizationOnDeleteAndPrune(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "sync.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	insertTestSiteAndGroup(t, s, DefaultGroupID, DefaultGroupName, "site-a", "Site A", false)
	insertTestSiteAndGroup(t, s, DefaultGroupID, DefaultGroupName, "site-b", "Site B", false)

	base := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	t1 := base.Format(time.RFC3339Nano)
	t2 := base.Add(time.Minute).Format(time.RFC3339Nano)
	t3 := base.Add(2 * time.Minute).Format(time.RFC3339Nano)

	completeTestSnapshot(t, s, "site-a", "a1", t1, `{"host":{"os_family":"linux","os_name":"Debian 11"},"runtime":{"language_version":"8.1"}}`)
	completeTestSnapshot(t, s, "site-a", "a2", t2, `{"host":{"os_family":"linux","os_name":"Debian 12"},"runtime":{"language_version":"8.2"}}`)
	completeTestSnapshot(t, s, "site-a", "a3", t3, `{"host":{"os_family":"linux","os_name":"Debian 13"},"runtime":{"language_version":"8.3"}}`)
	completeTestSnapshot(t, s, "site-b", "b1", t1, `{"host":{"os_family":"windows","os_name":"Windows 11"},"runtime":{"language_version":"8.0"}}`)

	// 1. Delete latest snapshot -> summary falls back to a2.
	if err := deleteTestSnapshot(ctx, s, "a3"); err != nil {
		t.Fatalf("deleteTestSnapshot a3: %v", err)
	}
	st, err := s.GetSiteSnapshotStat(ctx, "site-a")
	if err != nil {
		t.Fatalf("GetSiteSnapshotStat after delete latest: %v", err)
	}
	if st.Count != 2 || st.LatestAt != t2 || st.HostOS == nil || st.HostOS.OSName != "Debian 12" || st.RuntimeInfo == nil || st.RuntimeInfo.Version != "8.2" {
		t.Fatalf("after deleting a3: got %+v", st)
	}

	// 2. Prune site-a keeping only 1 latest -> count becomes 1, still Debian 12.
	pruned, err := pruneTestSiteSnapshots(ctx, s, "site-a", 1)
	if err != nil || pruned != 1 {
		t.Fatalf("pruneTestSiteSnapshots = %d err=%v, want 1", pruned, err)
	}
	st, err = s.GetSiteSnapshotStat(ctx, "site-a")
	if err != nil || st.Count != 1 || st.LatestAt != t2 || st.HostOS == nil || st.HostOS.OSName != "Debian 12" {
		t.Fatalf("after prune(1): got %+v err=%v", st, err)
	}

	// 3. Delete last remaining snapshot -> summary row removed, count=0.
	if err := deleteTestSnapshot(ctx, s, "a2"); err != nil {
		t.Fatalf("deleteTestSnapshot a2: %v", err)
	}
	st, err = s.GetSiteSnapshotStat(ctx, "site-a")
	if err != nil || st.Count != 0 || st.LatestAt != "" || st.HostOS != nil || st.RuntimeInfo != nil {
		t.Fatalf("after deleting last snapshot: got %+v err=%v", st, err)
	}

	// 4. Deleting site-b cascades site_snapshot_summaries via ON DELETE CASCADE.
	if err := s.DeleteSite(ctx, "site-b"); err != nil {
		t.Fatalf("DeleteSite site-b: %v", err)
	}
	var remaining int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM site_snapshot_summaries WHERE site_id = 'site-b'`).Scan(&remaining); err != nil {
		t.Fatalf("count site-b summaries: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("expected ON DELETE CASCADE to remove site-b summary, got %d rows", remaining)
	}
}

func TestSiteListSQLFiltersScopeStatsAndRuns(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "filters.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	insertTestSiteAndGroup(t, s, "grp-a", "Group A", "site-a-active", "A Active", false)
	insertTestSiteAndGroup(t, s, "grp-a", "Group A", "site-a-arch", "A Archived", true)
	insertTestSiteAndGroup(t, s, "grp-b", "Group B", "site-b-active", "B Active", false)

	now := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	completeTestSnapshot(t, s, "site-a-active", "r-aa", now.Format(time.RFC3339Nano), `{"host":{"os_family":"linux","os_name":"Linux A"}}`)
	completeTestSnapshot(t, s, "site-a-arch", "r-aar", now.Add(time.Second).Format(time.RFC3339Nano), `{"host":{"os_family":"linux","os_name":"Linux Arch"}}`)
	completeTestSnapshot(t, s, "site-b-active", "r-ba", now.Add(2*time.Second).Format(time.RFC3339Nano), `{"host":{"os_family":"windows","os_name":"Win B"}}`)

	// Group A including archived -> 2 sites, 2 stats, 2 latest runs.
	fAllA := SiteListFilter{GroupID: "grp-a", IncludeArchived: true}
	sitesA, err := s.ListSitesFiltered(ctx, fAllA)
	if err != nil || len(sitesA) != 2 {
		t.Fatalf("ListSitesFiltered(grp-a, archived=true) = %d err=%v, want 2", len(sitesA), err)
	}
	statsA, err := s.GetAllSiteSnapshotStats(ctx, fAllA)
	if err != nil || len(statsA) != 2 || statsA["site-b-active"].Count != 0 {
		t.Fatalf("GetAllSiteSnapshotStats(grp-a, archived=true) = %+v err=%v", statsA, err)
	}
	runsA, err := s.GetAllSiteLatestRuns(ctx, fAllA)
	if err != nil || len(runsA) != 2 {
		t.Fatalf("GetAllSiteLatestRuns(grp-a, archived=true) = %+v err=%v", runsA, err)
	}
	if _, ok := runsA["site-b-active"]; ok {
		t.Fatalf("excluded group site-b-active leaked into GetAllSiteLatestRuns")
	}

	// Group A excluding archived -> 1 site, 1 stat, 1 latest run.
	fActiveA := SiteListFilter{GroupID: "grp-a", IncludeArchived: false}
	sitesActiveA, err := s.ListSitesFiltered(ctx, fActiveA)
	if err != nil || len(sitesActiveA) != 1 || sitesActiveA[0].ID != "site-a-active" {
		t.Fatalf("ListSitesFiltered(grp-a, archived=false) = %+v err=%v", sitesActiveA, err)
	}
	statsActiveA, err := s.GetAllSiteSnapshotStats(ctx, fActiveA)
	if err != nil || len(statsActiveA) != 1 || statsActiveA["site-a-active"].Count != 1 {
		t.Fatalf("GetAllSiteSnapshotStats(grp-a, archived=false) = %+v err=%v", statsActiveA, err)
	}
	runsActiveA, err := s.GetAllSiteLatestRuns(ctx, fActiveA)
	if err != nil || len(runsActiveA) != 1 || runsActiveA["site-a-active"].ID != "r-aa" {
		t.Fatalf("GetAllSiteLatestRuns(grp-a, archived=false) = %+v err=%v", runsActiveA, err)
	}
}

func explainQueryPlan(t *testing.T, s *Store, query string, args ...any) string {
	t.Helper()
	rows, err := s.db.Query("EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatalf("EXPLAIN QUERY PLAN failed: %v\nquery: %s", err, query)
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatalf("scan query plan: %v", err)
		}
		lines = append(lines, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate query plan: %v", err)
	}
	return strings.Join(lines, "\n")
}

func TestExplainQueryPlanDoesNotScanSnapshotsTable(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "eqp.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	// 1. Unfiltered GetAllSiteSnapshotStats query
	unfilteredPlan := explainQueryPlan(t, s,
		`SELECT site_id, snapshot_count, latest_received_at,
		        has_host_os, os_family, os_name, os_version, kernel_version, arch,
		        is_container, container_runtime, k8s_detected,
		        has_runtime_info, runtime_version, runtime_container, runtime_sapi_or_host
		 FROM site_snapshot_summaries`,
	)
	if strings.Contains(strings.ToLower(unfilteredPlan), "snapshots ") || strings.HasSuffix(strings.ToLower(unfilteredPlan), "snapshots") {
		t.Fatalf("unfiltered site stats query plan must not reference snapshots table:\n%s", unfilteredPlan)
	}

	// 2. Group-filtered GetAllSiteSnapshotStats query
	filteredPlan := explainQueryPlan(t, s,
		`SELECT ss.site_id, ss.snapshot_count, ss.latest_received_at,
		        ss.has_host_os, ss.os_family, ss.os_name, ss.os_version, ss.kernel_version, ss.arch,
		        ss.is_container, ss.container_runtime, ss.k8s_detected,
		        ss.has_runtime_info, ss.runtime_version, ss.runtime_container, ss.runtime_sapi_or_host
		 FROM sites s
		 JOIN site_snapshot_summaries ss ON ss.site_id = s.id
		 WHERE s.group_id = ? AND s.archived_at IS NULL`,
		"grp-1",
	)
	if strings.Contains(strings.ToLower(filteredPlan), " snapshots") {
		t.Fatalf("filtered site stats query plan must not reference snapshots table:\n%s", filteredPlan)
	}
	if !strings.Contains(filteredPlan, "idx_sites_group") {
		t.Fatalf("filtered site stats query plan expected idx_sites_group:\n%s", filteredPlan)
	}

	// 3. Single-site GetSiteSnapshotStat query
	singlePlan := explainQueryPlan(t, s,
		`SELECT snapshot_count, latest_received_at,
		        has_host_os, os_family, os_name, os_version, kernel_version, arch,
		        is_container, container_runtime, k8s_detected,
		        has_runtime_info, runtime_version, runtime_container, runtime_sapi_or_host
		 FROM site_snapshot_summaries
		 WHERE site_id = ?`,
		"site-1",
	)
	if strings.Contains(strings.ToLower(singlePlan), " snapshots") {
		t.Fatalf("single site stat query plan must not reference snapshots table:\n%s", singlePlan)
	}

	// 4. Filtered GetAllSiteLatestRuns query uses idx_sites_group and idx_runs_site_started
	runsPlan := explainQueryPlan(t, s,
		`SELECT r.id, r.site_id, r.client_id, r.idempotency_key, r.params_hash,
		        r.status, r.started_at, r.finished_at, r.error_code, r.error_detail
		 FROM sites s
		 JOIN collection_runs r
		   ON r.id = (
		     SELECT cr.id
		     FROM collection_runs cr
		     WHERE cr.site_id = s.id
		     ORDER BY cr.started_at DESC, cr.id DESC
		     LIMIT 1
		   )
		 WHERE s.group_id = ?`,
		"grp-1",
	)
	if !strings.Contains(runsPlan, "idx_sites_group") || !strings.Contains(runsPlan, "idx_runs_site_started") {
		t.Fatalf("filtered latest runs query plan expected idx_sites_group and idx_runs_site_started:\n%s", runsPlan)
	}
}
