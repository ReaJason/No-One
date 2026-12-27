package store

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func seedBenchmarkSnapshots(b *testing.B, siteCount, snapshotsPerSite int) (*Store, string) {
	b.Helper()
	ctx := context.Background()
	dbPath := filepath.Join(b.TempDir(), "bench.db")
	s, err := Open(dbPath)
	if err != nil {
		b.Fatalf("Open: %v", err)
	}
	b.Cleanup(func() { _ = s.Close() })

	const groupCount = 5
	groupIDs := make([]string, groupCount)
	now := time.Now().UTC()
	for g := range groupCount {
		gid := fmt.Sprintf("grp-%d", g)
		groupIDs[g] = gid
		if _, err := s.db.ExecContext(ctx,
			`INSERT INTO site_groups (id, name, parent_id, sort_order, is_default, created_at) VALUES (?, ?, NULL, ?, 0, ?)`,
			gid, fmt.Sprintf("Group %d", g), g+1, now.Format(time.RFC3339Nano),
		); err != nil {
			b.Fatalf("insert site_group %s: %v", gid, err)
		}
	}

	// Realistic diagnostic snapshot JSON (~8 KB per snapshot) with host, container, runtime, and extra diagnostic payload.
	padding := strings.Repeat(`"entry_value_abcdefghijklmnopqrstuvwxyz0123456789",`, 140)
	bodyTemplate := `{"schema_version":"1.0","host":{"os_family":"linux","os_name":"Debian GNU/Linux 12 (bookworm)","os_version":"6.8.0-45-generic","kernel_version":"6.8.0-45-generic","arch":"amd64"},"container":{"is_container":true,"runtime":"docker","k8s_detected":false},"runtime":{"language":"php","language_version":"8.3.6","container":"php-fpm","sapi_or_host":"fpm-fcgi"},"env":[` + padding + `"end"]}`

	// Seed sites and historical snapshots in a single transaction for fast fixture setup.
	func() {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			b.Fatalf("BeginTx: %v", err)
		}
		defer func() { _ = tx.Rollback() }()

		siteStmt, err := tx.PrepareContext(ctx,
			`INSERT INTO sites (id, group_id, name, runtime, endpoint, credential_ref, created_at)
		 VALUES (?, ?, ?, 'php', ?, ?, ?)`,
		)
		if err != nil {
			b.Fatalf("prepare site: %v", err)
		}
		defer siteStmt.Close()

		runStmt, err := tx.PrepareContext(ctx,
			`INSERT INTO collection_runs (id, site_id, client_id, status, started_at, finished_at)
		 VALUES (?, ?, 'bench', 'succeeded', ?, ?)`,
		)
		if err != nil {
			b.Fatalf("prepare run: %v", err)
		}
		defer runStmt.Close()

		snapStmt, err := tx.PrepareContext(ctx,
			`INSERT INTO snapshots (run_id, site_id, observed_at, received_at, schema_version, collector_version, runtime, summary_text, body_json)
		 VALUES (?, ?, ?, ?, '1.0', '1.0.0', 'php', 'ok', ?)`,
		)
		if err != nil {
			b.Fatalf("prepare snap: %v", err)
		}
		defer snapStmt.Close()

		baseTime := now.Add(-time.Duration(snapshotsPerSite) * time.Minute)
		for i := range siteCount {
			siteID := fmt.Sprintf("site-%03d", i)
			gid := groupIDs[i%groupCount]
			if _, err := siteStmt.ExecContext(ctx, siteID, gid, fmt.Sprintf("Site %03d", i), fmt.Sprintf("https://site-%03d.local/api", i), "cred-"+siteID, baseTime.Format(time.RFC3339Nano)); err != nil {
				b.Fatalf("insert site %s: %v", siteID, err)
			}
			for j := range snapshotsPerSite {
				ts := baseTime.Add(time.Duration(j) * time.Minute).Format(time.RFC3339Nano)
				runID := fmt.Sprintf("run-%03d-%04d", i, j)
				if _, err := runStmt.ExecContext(ctx, runID, siteID, ts, ts); err != nil {
					b.Fatalf("insert run %s: %v", runID, err)
				}
				if _, err := snapStmt.ExecContext(ctx, runID, siteID, ts, ts, bodyTemplate); err != nil {
					b.Fatalf("insert snap %s: %v", runID, err)
				}
			}
		}
		if err := tx.Commit(); err != nil {
			b.Fatalf("commit seed: %v", err)
		}
	}()

	// Reopen so any startup backfill runs against the seeded database.
	if err := s.Close(); err != nil {
		b.Fatalf("close seeded store: %v", err)
	}
	reopened, err := Open(dbPath)
	if err != nil {
		b.Fatalf("reopen seeded store: %v", err)
	}
	b.Cleanup(func() { _ = reopened.Close() })
	return reopened, groupIDs[0]
}

func BenchmarkGetAllSiteSnapshotStats(b *testing.B) {
	ctx := context.Background()
	s, _ := seedBenchmarkSnapshots(b, 50, 500)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		stats, err := s.GetAllSiteSnapshotStats(ctx)
		if err != nil {
			b.Fatalf("GetAllSiteSnapshotStats: %v", err)
		}
		if len(stats) != 50 {
			b.Fatalf("len(stats) = %d, want 50", len(stats))
		}
	}
}

func BenchmarkGetAllSiteSnapshotStatsFilteredByGroup(b *testing.B) {
	ctx := context.Background()
	s, groupID := seedBenchmarkSnapshots(b, 50, 500)
	filter := SiteListFilter{GroupID: groupID, IncludeArchived: false}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		stats, err := s.GetAllSiteSnapshotStats(ctx, filter)
		if err != nil {
			b.Fatalf("GetAllSiteSnapshotStats(filtered): %v", err)
		}
		if len(stats) != 10 {
			b.Fatalf("len(stats) = %d, want 10", len(stats))
		}
	}
}

func BenchmarkGetAllSiteLatestRunsFilteredByGroup(b *testing.B) {
	ctx := context.Background()
	s, groupID := seedBenchmarkSnapshots(b, 50, 500)
	filter := SiteListFilter{GroupID: groupID, IncludeArchived: false}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		runs, err := s.GetAllSiteLatestRuns(ctx, filter)
		if err != nil {
			b.Fatalf("GetAllSiteLatestRuns(filtered): %v", err)
		}
		if len(runs) != 10 {
			b.Fatalf("len(runs) = %d, want 10", len(runs))
		}
	}
}
