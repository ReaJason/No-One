package app

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"noone/internal/comm/sessiontest"
	"noone/internal/portscan"
	"noone/internal/store"
)

func openCIDRUpdateAuditDB(tb testing.TB, workspaceDir string) *sql.DB {
	tb.Helper()
	dbFiles, err := filepath.Glob(filepath.Join(workspaceDir, "*.db"))
	if err != nil || len(dbFiles) != 1 {
		tb.Fatalf("locate workspace db: files=%v err=%v", dbFiles, err)
	}
	rawDB, err := sql.Open("sqlite", "file:"+dbFiles[0]+"?_pragma=busy_timeout(5000)")
	if err != nil {
		tb.Fatalf("open raw sqlite: %v", err)
	}
	tb.Cleanup(func() { _ = rawDB.Close() })
	if _, err := rawDB.Exec(`
		CREATE TABLE IF NOT EXISTS test_cidr_update_audit (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			task_id TEXT NOT NULL,
			results_bytes INTEGER NOT NULL
		);
		CREATE TRIGGER IF NOT EXISTS trg_test_cidr_update_audit
		AFTER UPDATE ON site_port_scan_cidr_tasks
		BEGIN
			INSERT INTO test_cidr_update_audit (task_id, results_bytes)
			VALUES (NEW.id, LENGTH(CAST(NEW.results_json AS BLOB)));
		END;
	`); err != nil {
		tb.Fatalf("install update audit trigger: %v", err)
	}
	return rawDB
}

func queryCIDRUpdateStats(tb testing.TB, rawDB *sql.DB, taskID string) (count, totalBytes int64) {
	tb.Helper()
	if err := rawDB.QueryRow(
		`SELECT COUNT(*), COALESCE(SUM(results_bytes), 0) FROM test_cidr_update_audit WHERE task_id = ?`,
		taskID,
	).Scan(&count, &totalBytes); err != nil {
		tb.Fatalf("query update audit stats: %v", err)
	}
	return count, totalBytes
}

func TestAppPortScanCIDRSlash24BoundedConcurrencyDeterministicOrderAndThrottledUpdates(t *testing.T) {
	ctx := context.Background()
	workspace := t.TempDir()
	svc, err := Open(Options{WorkspaceDir: workspace})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	rawDB := openCIDRUpdateAuditDB(t, workspace)

	const cidr = "10.20.30.0/24"
	_, expectedHosts, err := portscan.ExpandCIDR(cidr)
	if err != nil {
		t.Fatalf("ExpandCIDR: %v", err)
	}
	if len(expectedHosts) != 254 {
		t.Fatalf("expected 254 hosts for /24, got %d", len(expectedHosts))
	}

	var inFlight atomic.Int32
	var maxInFlight atomic.Int32
	handler := newPSAppPortScanHandler(func(_ context.Context, ip string, _ map[string]any, ports []int) map[string]any {
		cur := inFlight.Add(1)
		for {
			prev := maxInFlight.Load()
			if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		defer inFlight.Add(-1)

		// Vary delay by last octet so hosts complete out of order.
		parts := strings.Split(ip, ".")
		delay := time.Millisecond
		if len(parts) == 4 && parts[3] != "" {
			last := int(parts[3][len(parts[3])-1] - '0')
			delay = time.Duration((9-last)%4+1) * time.Millisecond
		}
		time.Sleep(delay)

		var openPorts []int
		if strings.HasSuffix(ip, ".1") || strings.HasSuffix(ip, ".10") {
			openPorts = []int{80}
		}
		return psAppScanPluginOK(openPorts, len(ports), nil, nil, nil)
	})
	site := createPSAppSite(t, svc, "nodejs", handler)

	created, err := svc.StartPortScanCIDRTask(ctx, AdminActor(), site.ID, PortScanCIDRRequest{
		CIDR:        cidr,
		Ports:       []int{80, 443},
		TimeoutMS:   200,
		Concurrency: 2,
	})
	if err != nil {
		t.Fatalf("StartPortScanCIDRTask: %v", err)
	}

	task := waitPSAppCIDRTaskTerminal(t, svc, site.ID, created.ID)
	if task.Status != store.PortScanCIDRStatusCompleted {
		t.Fatalf("task status = %s (err=%q), want completed", task.Status, task.ErrorMessage)
	}
	if task.HostCount != len(expectedHosts) || task.CompletedHosts != len(expectedHosts) {
		t.Fatalf("host counts = %d/%d, want %d/%d", task.CompletedHosts, task.HostCount, len(expectedHosts), len(expectedHosts))
	}

	observedMax := int(maxInFlight.Load())
	if observedMax < 2 {
		t.Fatalf("expected concurrent host scanning (>1 in-flight), maxInFlight=%d", observedMax)
	}
	if observedMax > defaultPortScanCIDRHostConcurrency {
		t.Fatalf("maxInFlight=%d exceeded worker bound %d", observedMax, defaultPortScanCIDRHostConcurrency)
	}

	var results []PortScanCIDRHostResult
	if err := json.Unmarshal(task.Results, &results); err != nil {
		t.Fatalf("unmarshal results: %v", err)
	}
	if len(results) != len(expectedHosts) {
		t.Fatalf("results len = %d, want %d", len(results), len(expectedHosts))
	}
	for i, wantHost := range expectedHosts {
		if results[i].Host != wantHost {
			t.Fatalf("results[%d].Host = %q, want %q (deterministic ExpandCIDR order)", i, results[i].Host, wantHost)
		}
	}

	// Verify updates did not scale linearly with every host (254).
	// Expected: 1 (running) + ceil(254/16)=15..16 (batch flushes) + 1 (finalize) <= 30.
	updateCount, _ := queryCIDRUpdateStats(t, rawDB, created.ID)
	if updateCount <= 1 {
		t.Fatalf("expected at least 2 updates (running + finalize), got %d", updateCount)
	}
	maxAllowedUpdates := int64(len(expectedHosts)/defaultPortScanCIDRFlushBatch + 10)
	if updateCount > maxAllowedUpdates {
		t.Fatalf("SQLite UPDATE count = %d for %d hosts (max allowed %d); progress writes are not throttled",
			updateCount, len(expectedHosts), maxAllowedUpdates)
	}

	// Verify ListPortScanCIDRTasks omits results while GetPortScanCIDRTask returns full results.
	listed, err := svc.ListPortScanCIDRTasks(ctx, site.ID, 10)
	if err != nil || len(listed) != 1 || listed[0].ID != task.ID {
		t.Fatalf("ListPortScanCIDRTasks = %+v err=%v", listed, err)
	}
	if len(listed[0].Results) != 0 {
		t.Fatalf("ListPortScanCIDRTasks should omit results, got %d bytes", len(listed[0].Results))
	}
	fetched, err := svc.GetPortScanCIDRTask(ctx, site.ID, task.ID)
	if err != nil || len(fetched.Results) == 0 {
		t.Fatalf("GetPortScanCIDRTask = %+v err=%v, want full results", fetched, err)
	}
}

func TestAppPortScanCIDRCancelAndShutdownPersistCompletedHosts(t *testing.T) {
	runCase := func(t *testing.T, triggerShutdown bool) {
		ctx := context.Background()
		svc := openPSAppService(t)
		svc.cidrHostConcurrency = 4
		svc.cidrFlushBatch = 100 // Ensure completed hosts are buffered in memory until finalization.
		svc.cidrFlushInterval = time.Hour

		const totalHosts = 6 // 10.30.0.0/29: .1 .. .6
		fastHosts := map[string]bool{
			"10.30.0.1": true,
			"10.30.0.3": true,
		}
		const totalSlowHosts = totalHosts - 2 // Matches svc.cidrHostConcurrency so all workers park on slow hosts once both fast hosts enqueue results.

		thirdSlowStarted := make(chan struct{})
		allSlowStarted := make(chan struct{})
		releaseSlow := make(chan struct{})
		var releaseOnce sync.Once
		releaseSlowWorkers := func() {
			releaseOnce.Do(func() { close(releaseSlow) })
		}
		t.Cleanup(releaseSlowWorkers)

		var slowMu sync.Mutex
		seenSlow := make(map[string]bool, totalSlowHosts)

		handler := newPSAppPortScanHandler(func(rctx context.Context, ip string, _ map[string]any, ports []int) map[string]any {
			if fastHosts[ip] {
				if ip == "10.30.0.1" {
					// Wait until the worker that completed .3 loops to the 3rd slow host,
					// ensuring .3 enters doneCh before .1 to test deterministic compaction order.
					select {
					case <-thirdSlowStarted:
					case <-releaseSlow:
					case <-rctx.Done():
					}
				}
				return psAppScanPluginOK([]int{80}, len(ports), nil, nil, nil)
			}
			if ip != "" {
				slowMu.Lock()
				if !seenSlow[ip] {
					seenSlow[ip] = true
					if len(seenSlow) == 3 {
						close(thirdSlowStarted)
					}
					if len(seenSlow) == totalSlowHosts {
						close(allSlowStarted)
					}
				}
				slowMu.Unlock()
			}
			select {
			case <-releaseSlow:
			case <-rctx.Done():
			}
			return map[string]any{"status": "error", "error_code": "request_cancelled", "error_message": "cancelled"}
		})
		site := createPSAppSite(t, svc, "nodejs", handler)

		created, err := svc.StartPortScanCIDRTask(ctx, AdminActor(), site.ID, PortScanCIDRRequest{
			CIDR:        "10.30.0.0/29", // 6 hosts: .1 .. .6
			Ports:       []int{80},
			TimeoutMS:   500,
			Concurrency: 2,
		})
		if err != nil {
			t.Fatalf("StartPortScanCIDRTask: %v", err)
		}

		select {
		case <-allSlowStarted:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for all slow host workers to start")
		}

		var finalTask *store.PortScanCIDRTask
		if triggerShutdown {
			svc.closePortScanCIDRTasks(5 * time.Second)
			releaseSlowWorkers()
			finalTask, err = svc.GetPortScanCIDRTask(ctx, site.ID, created.ID)
			if err != nil {
				t.Fatalf("GetPortScanCIDRTask after shutdown: %v", err)
			}
			if finalTask.Status != store.PortScanCIDRStatusInterrupted {
				t.Fatalf("status = %s, want interrupted", finalTask.Status)
			}
		} else {
			finalTask, err = svc.CancelPortScanCIDRTask(ctx, AdminActor(), site.ID, created.ID)
			releaseSlowWorkers()
			if err != nil {
				t.Fatalf("CancelPortScanCIDRTask: %v", err)
			}
			if finalTask.Status != store.PortScanCIDRStatusCancelled {
				t.Fatalf("status = %s, want cancelled", finalTask.Status)
			}
		}

		var results []PortScanCIDRHostResult
		if err := json.Unmarshal(finalTask.Results, &results); err != nil {
			t.Fatalf("unmarshal results: %v", err)
		}
		if finalTask.CompletedHosts != 2 || len(results) != 2 {
			t.Fatalf("completed=%d results=%+v, want 2 persisted hosts", finalTask.CompletedHosts, results)
		}
		if results[0].Host != "10.30.0.1" || results[1].Host != "10.30.0.3" {
			t.Fatalf("results order = [%s, %s], want [10.30.0.1, 10.30.0.3]", results[0].Host, results[1].Host)
		}
		if finalTask.HistoryEntryID == "" {
			t.Fatalf("expected HistoryEntryID to be populated on %s task", finalTask.Status)
		}
	}

	t.Run("CancelPortScanCIDRTask", func(t *testing.T) { runCase(t, false) })
	t.Run("closePortScanCIDRTasks", func(t *testing.T) { runCase(t, true) })
}

func BenchmarkPortScanCIDR256Hosts(b *testing.B) {
	const cidr = "fd00::/120" // Exactly 256 hosts (MaxCIDRHosts).
	_, hosts, err := portscan.ExpandCIDR(cidr)
	if err != nil || len(hosts) != portscan.MaxCIDRHosts {
		b.Fatalf("ExpandCIDR(%s) len=%d err=%v", cidr, len(hosts), err)
	}

	modes := []struct {
		name        string
		concurrency int
		flushBatch  int
		flushEvery  time.Duration
	}{
		{
			name:        "Before_SequentialPerHostWrite",
			concurrency: 1,
			flushBatch:  1,
			flushEvery:  time.Hour,
		},
		{
			name:        "After_BoundedWorkersThrottledFlush",
			concurrency: defaultPortScanCIDRHostConcurrency,
			flushBatch:  defaultPortScanCIDRFlushBatch,
			flushEvery:  defaultPortScanCIDRFlushInterval,
		},
	}

	for _, mode := range modes {
		b.Run(mode.name, func(b *testing.B) {
			ctx := context.Background()
			workspace := b.TempDir()
			svc, err := Open(Options{WorkspaceDir: workspace})
			if err != nil {
				b.Fatalf("Open: %v", err)
			}
			b.Cleanup(func() { _ = svc.Close() })
			svc.cidrHostConcurrency = mode.concurrency
			svc.cidrFlushBatch = mode.flushBatch
			svc.cidrFlushInterval = mode.flushEvery

			rawDB := openCIDRUpdateAuditDB(b, workspace)

			site, err := svc.CreateSite(ctx, CreateSiteInput{Name: "Bench CIDR", Runtime: "nodejs"})
			if err != nil {
				b.Fatalf("CreateSite: %v", err)
			}
			psk, err := hex.DecodeString(site.PSKHex)
			if err != nil {
				b.Fatalf("decode PSK: %v", err)
			}
			handler := newPSAppPortScanHandler(func(_ context.Context, ip string, _ map[string]any, ports []int) map[string]any {
				// Simulate modest 2ms per-host network probe latency.
				time.Sleep(2 * time.Millisecond)
				return psAppScanPluginOK([]int{22, 80, 443}, len(ports), []portscan.BannerCapture{
					{Port: 22, Banner: fmt.Sprintf("SSH-2.0-OpenSSH_9.6 %s", ip), BytesRead: 32},
				}, nil, nil)
			})
			srv, _ := sessiontest.NewServer(b, psk, handler)
			endpoint := srv.URL
			if _, err := svc.UpdateSite(ctx, site.ID, UpdateSiteInput{Endpoint: &endpoint}); err != nil {
				b.Fatalf("UpdateSite: %v", err)
			}

			var totalUpdates int64
			var totalBytes int64
			var totalDuration time.Duration

			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				start := time.Now()
				created, err := svc.StartPortScanCIDRTask(ctx, AdminActor(), site.ID, PortScanCIDRRequest{
					CIDR:        cidr,
					Ports:       []int{22, 80, 443, 8080},
					TimeoutMS:   200,
					Concurrency: 4,
				})
				if err != nil {
					b.Fatalf("StartPortScanCIDRTask: %v", err)
				}
				deadline := time.Now().Add(30 * time.Second)
				for {
					task, getErr := svc.GetPortScanCIDRTask(ctx, site.ID, created.ID)
					if getErr != nil {
						b.Fatalf("GetPortScanCIDRTask: %v", getErr)
					}
					if isPortScanCIDRTerminalStatus(task.Status) {
						if task.Status != store.PortScanCIDRStatusCompleted || task.CompletedHosts != 256 {
							b.Fatalf("unexpected task: status=%s completed=%d err=%q", task.Status, task.CompletedHosts, task.ErrorMessage)
						}
						break
					}
					if time.Now().After(deadline) {
						b.Fatalf("timed out waiting for CIDR task %s", created.ID)
					}
					time.Sleep(5 * time.Millisecond)
				}
				totalDuration += time.Since(start)
				updates, bytesWritten := queryCIDRUpdateStats(b, rawDB, created.ID)
				totalUpdates += updates
				totalBytes += bytesWritten
			}
			b.StopTimer()

			if b.N > 0 {
				b.ReportMetric(float64(totalUpdates)/float64(b.N), "updates/scan")
				b.ReportMetric(float64(totalBytes)/float64(b.N), "sqlite_bytes/scan")
				b.ReportMetric(float64(totalDuration.Milliseconds())/float64(b.N), "ms/scan")
			}
		})
	}
}
