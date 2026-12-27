package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestReadWritePoolConfiguration(t *testing.T) {
	t.Run("file-backed store opens bounded read-only pool", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "pools.db")
		s, err := Open(dbPath)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}

		if s.db == nil || s.readDB == nil {
			t.Fatalf("expected both db and readDB to be initialized")
		}
		if s.readDB == s.db {
			t.Fatalf("expected file-backed store to use distinct readDB and db pools")
		}
		if got := s.db.Stats().MaxOpenConnections; got != 1 {
			t.Fatalf("writer MaxOpenConnections = %d, want 1", got)
		}
		wantReadMax := max(4, runtime.NumCPU())
		if got := s.readDB.Stats().MaxOpenConnections; got != wantReadMax {
			t.Fatalf("reader MaxOpenConnections = %d, want %d", got, wantReadMax)
		}

		var queryOnly int
		if err := s.readDB.QueryRow(`PRAGMA query_only`).Scan(&queryOnly); err != nil {
			t.Fatalf("PRAGMA query_only on readDB: %v", err)
		}
		if queryOnly != 1 {
			t.Fatalf("readDB query_only = %d, want 1", queryOnly)
		}

		if _, err := s.readDB.Exec(`INSERT INTO app_settings (key, value, updated_at) VALUES ('ro_test', '1', '2026-01-01T00:00:00Z')`); err == nil {
			t.Fatalf("expected write on readDB to fail, got nil error")
		}

		if err := s.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if err := s.db.Ping(); err == nil {
			t.Fatalf("expected writer db.Ping() to fail after Close")
		}
		if err := s.readDB.Ping(); err == nil {
			t.Fatalf("expected reader readDB.Ping() to fail after Close")
		}
	})

	for _, memPath := range []string{":memory:", "file::memory:"} {
		t.Run("in-memory "+memPath+" aliases readDB to db", func(t *testing.T) {
			ctx := context.Background()
			s, err := Open(memPath)
			if err != nil {
				t.Fatalf("Open(%q): %v", memPath, err)
			}
			if s.readDB != s.db {
				t.Fatalf("expected in-memory store %q to alias readDB to db", memPath)
			}
			if got := s.db.Stats().MaxOpenConnections; got != 1 {
				t.Fatalf("MaxOpenConnections = %d, want 1", got)
			}
			if err := s.CreateSite(ctx, Site{
				ID:            "mem-site",
				Name:          "Mem Site",
				Runtime:       "php",
				PSKHex:        strings.Repeat("ab", 32),
				CredentialRef: "mem-key",
				CreatedAt:     "2026-01-01T00:00:00Z",
			}); err != nil {
				t.Fatalf("CreateSite: %v", err)
			}
			got, err := s.GetSite(ctx, "mem-site")
			if err != nil || got.Name != "Mem Site" {
				t.Fatalf("GetSite = %+v, err=%v", got, err)
			}
			if err := s.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}
		})
	}
}

func TestConcurrentReadsDuringActiveWriteTransaction(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "concurrent-reads.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	if err := s.CreateSite(ctx, Site{
		ID:            "site-1",
		Name:          "Site One",
		Runtime:       "php",
		PSKHex:        strings.Repeat("11", 32),
		CredentialRef: "cred-1",
		CreatedAt:     "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	const initialRows = 20
	baseTime := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i := range initialRows {
		if err := s.AppendActivity(ctx, ActivityEntry{
			ID:           fmt.Sprintf("act-%03d", i),
			CreatedAt:    baseTime.Add(time.Duration(i) * time.Second).Format(time.RFC3339Nano),
			ActorType:    "admin",
			RequestID:    fmt.Sprintf("req-%03d", i),
			Action:       "site.list",
			TargetSiteID: "site-1",
			Decision:     "allow",
			ResultCode:   "ok",
		}); err != nil {
			t.Fatalf("AppendActivity %d: %v", i, err)
		}
	}

	if _, err := s.CreatePortScanCIDRTask(ctx, PortScanCIDRTask{
		ID:         "cidr-1",
		SiteID:     "site-1",
		Status:     PortScanCIDRStatusRunning,
		CIDR:       "10.0.0.0/24",
		Network:    "10.0.0.0/24",
		HostCount:  254,
		TotalPorts: 10,
		Request:    json.RawMessage(`{"cidr":"10.0.0.0/24"}`),
		Results:    json.RawMessage(`[]`),
	}, 0); err != nil {
		t.Fatalf("CreatePortScanCIDRTask: %v", err)
	}

	if _, err := s.PatchSiteWorkspacePreferences(ctx, "site-1", SiteWorkspacePreferences{
		Connection: &SiteConnectionPreferences{
			OperationURLs: []string{"https://example.com/op"},
		},
	}); err != nil {
		t.Fatalf("PatchSiteWorkspacePreferences: %v", err)
	}

	// Acquire the single writer connection and hold an uncommitted write transaction open.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("BeginTx: %v", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO activity_log (id, created_at, actor_type, client_id, request_id, action, target_site_id, target_path, decision, result_code, details_json)
		 VALUES ('act-uncommitted', ?, 'admin', '', 'req-uncommitted', 'site.update', 'site-1', '', 'allow', 'ok', '')`,
		baseTime.Add(time.Hour).Format(time.RFC3339Nano),
	); err != nil {
		t.Fatalf("tx insert: %v", err)
	}

	// While the writer transaction is held open, concurrent read queries must complete
	// immediately via readDB without blocking on the writer.
	readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	errCh := make(chan error, 16)

	runRead := func(name string, fn func() error) {
		wg.Go(func() {
			if err := fn(); err != nil {
				errCh <- fmt.Errorf("%s: %w", name, err)
			}
		})
	}

	runRead("CountActivityFiltered", func() error {
		total, err := s.CountActivityFiltered(readCtx, ActivityFilter{Actor: "admin"})
		if err != nil {
			return err
		}
		if total != initialRows {
			return fmt.Errorf("got %d rows, want %d", total, initialRows)
		}
		return nil
	})
	runRead("ListActivityFiltered", func() error {
		items, err := s.ListActivityFiltered(readCtx, ActivityFilter{Actor: "admin", Limit: 50})
		if err != nil {
			return err
		}
		if len(items) != initialRows {
			return fmt.Errorf("got %d items, want %d", len(items), initialRows)
		}
		return nil
	})
	runRead("ListActivityExport", func() error {
		items, truncated, err := s.ListActivityExport(readCtx, ActivityFilter{Actor: "admin"}, 100)
		if err != nil {
			return err
		}
		if len(items) != initialRows || truncated {
			return fmt.Errorf("got len=%d truncated=%v, want %d false", len(items), truncated, initialRows)
		}
		return nil
	})
	runRead("ListActivityActions", func() error {
		actions, err := s.ListActivityActions(readCtx)
		if err != nil {
			return err
		}
		if len(actions) != 1 || actions[0] != "site.list" {
			return fmt.Errorf("got actions %v, want [site.list]", actions)
		}
		return nil
	})
	runRead("GetSite", func() error {
		site, err := s.GetSite(readCtx, "site-1")
		if err != nil {
			return err
		}
		if site.Name != "Site One" {
			return fmt.Errorf("got site %q, want Site One", site.Name)
		}
		return nil
	})
	runRead("ListSites", func() error {
		sites, err := s.ListSites(readCtx, false)
		if err != nil {
			return err
		}
		if len(sites) != 1 {
			return fmt.Errorf("got %d sites, want 1", len(sites))
		}
		return nil
	})
	runRead("GetPortScanCIDRTask", func() error {
		task, err := s.GetPortScanCIDRTask(readCtx, "site-1", "cidr-1")
		if err != nil {
			return err
		}
		if task.CIDR != "10.0.0.0/24" {
			return fmt.Errorf("got CIDR %q, want 10.0.0.0/24", task.CIDR)
		}
		return nil
	})
	runRead("ListPortScanCIDRTask", func() error {
		tasks, err := s.ListPortScanCIDRTask(readCtx, "site-1", 10)
		if err != nil {
			return err
		}
		if len(tasks) != 1 || tasks[0].ID != "cidr-1" || len(tasks[0].Results) != 0 {
			return fmt.Errorf("got tasks %+v, want 1 summary task without results", tasks)
		}
		return nil
	})
	runRead("ListAllSiteConnectionPreferences", func() error {
		prefs, err := s.ListAllSiteConnectionPreferences(readCtx)
		if err != nil {
			return err
		}
		if len(prefs) != 1 || len(prefs["site-1"].OperationURLs) != 1 {
			return fmt.Errorf("got prefs %+v, want site-1 connection prefs", prefs)
		}
		return nil
	})
	runRead("GetSiteSnapshotStat", func() error {
		if _, err := s.GetSiteSnapshotStat(readCtx, "site-1"); err != nil {
			return err
		}
		return nil
	})
	runRead("GetAllSiteSnapshotStats", func() error {
		if _, err := s.GetAllSiteSnapshotStats(readCtx, SiteListFilter{IncludeArchived: false}); err != nil {
			return err
		}
		return nil
	})
	runRead("GetAllSiteLatestRuns", func() error {
		if _, err := s.GetAllSiteLatestRuns(readCtx, SiteListFilter{IncludeArchived: false}); err != nil {
			return err
		}
		return nil
	})
	runRead("UserVersion", func() error {
		v, err := s.UserVersion()
		if err != nil {
			return err
		}
		if v != SchemaVersion {
			return fmt.Errorf("got version %d, want %d", v, SchemaVersion)
		}
		return nil
	})

	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}

	// Commit the writer transaction and confirm readDB immediately sees the new row.
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	total, err := s.CountActivityFiltered(ctx, ActivityFilter{Actor: "admin"})
	if err != nil {
		t.Fatalf("CountActivityFiltered after commit: %v", err)
	}
	if total != initialRows+1 {
		t.Fatalf("CountActivityFiltered after commit = %d, want %d", total, initialRows+1)
	}
}

func TestVacuumIntoConcurrentlyWithReadsAndWrites(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "vacuum-concurrent.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	if err := s.CreateSite(ctx, Site{
		ID:            "site-vac",
		Name:          "Vacuum Site",
		Runtime:       "php",
		PSKHex:        strings.Repeat("22", 32),
		CredentialRef: "cred-vac",
		CreatedAt:     "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("BeginTx: %v", err)
	}
	stmt, err := tx.PrepareContext(ctx,
		`INSERT INTO activity_log (id, created_at, actor_type, client_id, request_id, action, target_site_id, target_path, decision, result_code, details_json)
		 VALUES (?, ?, 'admin', '', ?, 'site.list', 'site-vac', '', 'allow', 'ok', ?)`,
	)
	if err != nil {
		_ = tx.Rollback()
		t.Fatalf("PrepareContext: %v", err)
	}
	defer stmt.Close()
	payload := fmt.Sprintf(`{"summary":%q}`, strings.Repeat("x", 512))
	baseTime := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for i := range 200 {
		if _, err := stmt.ExecContext(ctx,
			fmt.Sprintf("vac-act-%04d", i),
			baseTime.Add(time.Duration(i)*time.Second).Format(time.RFC3339Nano),
			fmt.Sprintf("vac-req-%04d", i),
			payload,
		); err != nil {
			_ = tx.Rollback()
			t.Fatalf("seed row %d: %v", i, err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit: %v", err)
	}

	stop := make(chan struct{})
	var wg sync.WaitGroup
	errCh := make(chan error, 8)
	var readOps atomic.Int64
	var writeOps atomic.Int64

	// Concurrent readers
	for r := range 4 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					if _, err := s.CountActivityFiltered(ctx, ActivityFilter{Actor: "admin"}); err != nil {
						errCh <- fmt.Errorf("reader %d count: %w", id, err)
						return
					}
					if _, err := s.ListActivityFiltered(ctx, ActivityFilter{Limit: 25}); err != nil {
						errCh <- fmt.Errorf("reader %d list: %w", id, err)
						return
					}
					if _, err := s.GetSite(ctx, "site-vac"); err != nil {
						errCh <- fmt.Errorf("reader %d site: %w", id, err)
						return
					}
					readOps.Add(1)
				}
			}
		}(r)
	}

	// Concurrent writer
	wg.Go(func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
				if err := s.SetAppSetting(ctx, "vacuum_writer_tick", fmt.Sprintf("%d", i)); err != nil {
					errCh <- fmt.Errorf("writer tick %d: %w", i, err)
					return
				}
				writeOps.Add(1)
			}
		}
	})

	exportPath := filepath.Join(dir, "exported.db")
	if err := s.VacuumInto(ctx, exportPath); err != nil {
		close(stop)
		wg.Wait()
		t.Fatalf("VacuumInto: %v", err)
	}
	close(stop)
	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatal(err)
	}
	if readOps.Load() == 0 {
		t.Fatalf("expected concurrent reads to execute during VacuumInto")
	}

	if err := verifySQLiteIntegrityReadOnly(exportPath); err != nil {
		t.Fatalf("exported DB integrity check failed: %v", err)
	}
	exportRO := openSQLiteReadOnly(t, exportPath)
	var gotName string
	if err := exportRO.QueryRow(`SELECT name FROM sites WHERE id = 'site-vac'`).Scan(&gotName); err != nil || gotName != "Vacuum Site" {
		t.Fatalf("exported DB site name = %q, err=%v, want Vacuum Site", gotName, err)
	}
}

func TestSQLiteFileURISpecialCharacters(t *testing.T) {
	uriCases := []struct {
		name  string
		path  string
		query string
		want  string
	}{
		{
			name:  "unix path with special chars",
			path:  "/tmp/dir#1?q%20 space/noone#db?1%25.sqlite",
			query: "mode=ro&_pragma=query_only(1)",
			want:  "file:/tmp/dir%231%3Fq%2520%20space/noone%23db%3F1%2525.sqlite?mode=ro&_pragma=query_only(1)",
		},
		{
			name:  "windows drive path with special chars",
			path:  "C:/Users/demo/ws#1?q%20 space/noone#db?1%25.sqlite",
			query: "mode=ro&_pragma=query_only(1)",
			want:  "file:C:/Users/demo/ws%231%3Fq%2520%20space/noone%23db%3F1%2525.sqlite?mode=ro&_pragma=query_only(1)",
		},
	}
	for _, tc := range uriCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sqliteFileURI(tc.path, tc.query); got != tc.want {
				t.Fatalf("sqliteFileURI(%q, %q) = %q, want %q", tc.path, tc.query, got, tc.want)
			}
		})
	}

	ctx := context.Background()
	dirName := "ws#1?q%20 space"
	dbName := "noone#test?1%25.db"
	exportName := "export#1?q%25.db"
	if runtime.GOOS == "windows" {
		dirName = "ws#1%20 space"
		dbName = "noone#test%25.db"
		exportName = "export#1%25.db"
	}

	specialDir := filepath.Join(t.TempDir(), dirName)
	dbPath := filepath.Join(specialDir, dbName)
	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open(%q): %v", dbPath, err)
	}
	defer s.Close()

	if err := s.CreateSite(ctx, Site{
		ID:            "site-special",
		Name:          "Special URI Site",
		Runtime:       "php",
		PSKHex:        strings.Repeat("44", 32),
		CredentialRef: "cred-special",
		CreatedAt:     "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	got, err := s.GetSite(ctx, "site-special")
	if err != nil || got.Name != "Special URI Site" {
		t.Fatalf("GetSite = %+v, err=%v", got, err)
	}

	if err := rejectNewerSchemaVersion(dbPath); err != nil {
		t.Fatalf("rejectNewerSchemaVersion: %v", err)
	}
	if err := verifySQLiteIntegrityReadOnly(dbPath); err != nil {
		t.Fatalf("verifySQLiteIntegrityReadOnly: %v", err)
	}

	exportPath := filepath.Join(specialDir, exportName)
	if err := s.VacuumInto(ctx, exportPath); err != nil {
		t.Fatalf("VacuumInto: %v", err)
	}
	if err := verifySQLiteIntegrityReadOnly(exportPath); err != nil {
		t.Fatalf("verifySQLiteIntegrityReadOnly(export): %v", err)
	}
}

func BenchmarkConcurrentReadsDuringWrites(b *testing.B) {
	runCase := func(b *testing.B, singlePool bool) {
		ctx := context.Background()
		dbPath := filepath.Join(b.TempDir(), "bench.db")
		s, err := Open(dbPath)
		if err != nil {
			b.Fatalf("Open: %v", err)
		}
		defer s.Close()

		if err := s.CreateSite(ctx, Site{
			ID:            "bench-site",
			Name:          "Bench Site",
			Runtime:       "php",
			PSKHex:        strings.Repeat("33", 32),
			CredentialRef: "bench-cred",
			CreatedAt:     "2026-01-01T00:00:00Z",
		}); err != nil {
			b.Fatalf("CreateSite: %v", err)
		}

		if _, err := s.CreatePortScanCIDRTask(ctx, PortScanCIDRTask{
			ID:         "bench-cidr",
			SiteID:     "bench-site",
			Status:     PortScanCIDRStatusRunning,
			CIDR:       "10.0.0.0/24",
			Network:    "10.0.0.0/24",
			HostCount:  254,
			TotalPorts: 100,
			Request:    json.RawMessage(`{"cidr":"10.0.0.0/24"}`),
			Results:    json.RawMessage(`[]`),
		}, 0); err != nil {
			b.Fatalf("CreatePortScanCIDRTask: %v", err)
		}

		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			b.Fatalf("BeginTx: %v", err)
		}
		stmt, err := tx.PrepareContext(ctx,
			`INSERT INTO activity_log (id, created_at, actor_type, client_id, request_id, action, target_site_id, target_path, decision, result_code, details_json)
			 VALUES (?, ?, 'admin', '', ?, 'site.list', 'bench-site', '', 'allow', 'ok', '')`,
		)
		if err != nil {
			_ = tx.Rollback()
			b.Fatalf("PrepareContext: %v", err)
		}
		defer stmt.Close()
		baseTime := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
		for i := range 500 {
			if _, err := stmt.ExecContext(ctx,
				fmt.Sprintf("bench-act-%04d", i),
				baseTime.Add(time.Duration(i)*time.Second).Format(time.RFC3339Nano),
				fmt.Sprintf("bench-req-%04d", i),
			); err != nil {
				_ = tx.Rollback()
				b.Fatalf("seed row %d: %v", i, err)
			}
		}
		if err := tx.Commit(); err != nil {
			b.Fatalf("Commit: %v", err)
		}

		var origReadDB *sql.DB
		if singlePool {
			origReadDB = s.readDB
			s.readDB = s.db
			defer func() {
				s.readDB = origReadDB
			}()
		}

		// Background writer holding short write transactions to simulate CIDR scan progress updates.
		stopWriter := make(chan struct{})
		var writerWg sync.WaitGroup
		writerWg.Go(func() {
			for i := 1; ; i++ {
				select {
				case <-stopWriter:
					return
				default:
					wtx, err := s.db.BeginTx(ctx, nil)
					if err != nil {
						return
					}
					_, _ = wtx.ExecContext(ctx,
						`UPDATE site_port_scan_cidr_tasks SET completed_hosts = ?, updated_at = ? WHERE site_id = 'bench-site' AND id = 'bench-cidr'`,
						i%254, time.Now().UTC().Format(time.RFC3339Nano),
					)
					time.Sleep(5 * time.Millisecond)
					_ = wtx.Commit()
				}
			}
		})

		var mu sync.Mutex
		latencies := make([]time.Duration, 0, b.N)

		b.ResetTimer()
		b.RunParallel(func(pb *testing.PB) {
			local := make([]time.Duration, 0, 256)
			for pb.Next() {
				start := time.Now()
				if _, err := s.CountActivityFiltered(ctx, ActivityFilter{Actor: "admin"}); err != nil {
					b.Errorf("CountActivityFiltered: %v", err)
					return
				}
				if _, err := s.ListActivityFiltered(ctx, ActivityFilter{Actor: "admin", Limit: 20}); err != nil {
					b.Errorf("ListActivityFiltered: %v", err)
					return
				}
				local = append(local, time.Since(start))
			}
			mu.Lock()
			latencies = append(latencies, local...)
			mu.Unlock()
		})
		b.StopTimer()

		close(stopWriter)
		writerWg.Wait()

		if len(latencies) > 0 {
			slices.Sort(latencies)
			p50 := latencies[len(latencies)/2]
			p95 := latencies[(len(latencies)*95)/100]
			maxLat := latencies[len(latencies)-1]
			b.ReportMetric(float64(p50.Microseconds()), "p50_us")
			b.ReportMetric(float64(p95.Microseconds()), "p95_us")
			b.ReportMetric(float64(maxLat.Microseconds()), "max_us")
		}
	}

	b.Run("SinglePoolBaseline", func(b *testing.B) {
		runCase(b, true)
	})
	b.Run("SplitPools", func(b *testing.B) {
		runCase(b, false)
	})
}
