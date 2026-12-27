package store

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func openPortScanStoreTest(t *testing.T) (*Store, Site) {
	t.Helper()
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "portscan.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	site := Site{
		ID:            "site-scan-store",
		Name:          "Scan Store Site",
		Runtime:       "nodejs",
		PSKHex:        strings.Repeat("ab", 32),
		CredentialRef: "cred-scan-store",
		CreatedAt:     "2026-01-01T00:00:00Z",
	}
	if err := s.CreateSite(ctx, site); err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	return s, site
}

func TestPortScanCIDRTaskStoreCRUDValidationAndRecovery(t *testing.T) {
	ctx := context.Background()
	s, site := openPortScanStoreTest(t)

	if _, err := s.CreatePortScanCIDRTask(ctx, PortScanCIDRTask{SiteID: site.ID, CIDR: "10.0.0.0/30"}, 10); err == nil {
		t.Fatal("expected missing task ID error")
	}
	if _, err := s.CreatePortScanCIDRTask(ctx, PortScanCIDRTask{ID: "bad-cidr-request", SiteID: site.ID, CIDR: "10.0.0.0/30", Request: json.RawMessage("{")}, 10); err == nil {
		t.Fatal("expected invalid request JSON error")
	}
	if _, err := s.CreatePortScanCIDRTask(ctx, PortScanCIDRTask{ID: "bad-results", SiteID: site.ID, CIDR: "10.0.0.0/30", Results: json.RawMessage("not json")}, 10); err == nil {
		t.Fatal("expected invalid results JSON error")
	}

	created, err := s.CreatePortScanCIDRTask(ctx, PortScanCIDRTask{
		ID:        "task-crud",
		SiteID:    site.ID,
		CreatedAt: "2026-01-01T16:00:00+08:00",
		Status:    PortScanCIDRStatusQueued,
		CIDR:      "10.0.0.0/30",
		Network:   "10.0.0.0/30",
		HostCount: 2,
		Request:   json.RawMessage(`{"cidr":"10.0.0.0/30"}`),
		Results:   json.RawMessage(`[]`),
	}, 10)
	if err != nil {
		t.Fatalf("CreatePortScanCIDRTask: %v", err)
	}
	if created.CreatedAt != "2026-01-01T08:00:00.000000000Z" || created.UpdatedAt != created.CreatedAt || created.Status != PortScanCIDRStatusQueued {
		t.Fatalf("unexpected created task: %+v", created)
	}
	created.Status = PortScanCIDRStatusRunning
	created.CompletedHosts = 1
	created.CheckedPorts = 4
	created.OpenHostCount = 1
	created.OpenPortCount = 1
	created.Results = json.RawMessage(`[{"host":"10.0.0.1","status":"ok","open_ports":[80],"open_count":1,"checked_count":4}]`)
	created.UpdatedAt = "2026-01-01T08:00:05Z"
	if err := s.UpdatePortScanCIDRTask(ctx, *created); err != nil {
		t.Fatalf("UpdatePortScanCIDRTask: %v", err)
	}
	fetched, err := s.GetPortScanCIDRTask(ctx, site.ID, "task-crud")
	if err != nil {
		t.Fatalf("GetPortScanCIDRTask: %v", err)
	}
	if fetched.Status != PortScanCIDRStatusRunning || fetched.CompletedHosts != 1 || fetched.OpenPortCount != 1 ||
		!strings.Contains(string(fetched.Results), "10.0.0.1") || fetched.UpdatedAt != "2026-01-01T08:00:05.000000000Z" {
		t.Fatalf("unexpected fetched task: %+v", fetched)
	}
	if _, err := s.GetPortScanCIDRTask(ctx, "other-site", "task-crud"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-site get err=%v, want ErrNotFound", err)
	}
	if _, err := s.GetPortScanCIDRTask(ctx, site.ID, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing get err=%v, want ErrNotFound", err)
	}
	missing := *fetched
	missing.ID = "missing"
	if err := s.UpdatePortScanCIDRTask(ctx, missing); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing update err=%v, want ErrNotFound", err)
	}

	if _, err := s.CreatePortScanCIDRTask(ctx, PortScanCIDRTask{
		ID: "task-queued", SiteID: site.ID, CreatedAt: "2026-01-01T09:00:00Z", Status: PortScanCIDRStatusQueued,
		CIDR: "10.0.0.4/31",
	}, 10); err != nil {
		t.Fatalf("create queued: %v", err)
	}
	if _, err := s.CreatePortScanCIDRTask(ctx, PortScanCIDRTask{
		ID: "task-done", SiteID: site.ID, CreatedAt: "2026-01-01T10:00:00Z", Status: PortScanCIDRStatusCompleted,
		CIDR: "10.0.0.6/32",
	}, 10); err != nil {
		t.Fatalf("create completed: %v", err)
	}

	recovered, err := s.RecoverInterruptedPortScanCIDRTaskRecords(ctx)
	if err != nil {
		t.Fatalf("RecoverInterruptedPortScanCIDRTaskRecords: %v", err)
	}
	if len(recovered) != 2 || recovered[0].ID != "task-crud" || recovered[1].ID != "task-queued" {
		t.Fatalf("unexpected recovered tasks: %+v", recovered)
	}
	for _, task := range recovered {
		if task.Status != PortScanCIDRStatusInterrupted || task.FinishedAt == "" || task.UpdatedAt != task.FinishedAt ||
			task.ErrorMessage != "interrupted by service restart" {
			t.Fatalf("unexpected recovered task state: %+v", task)
		}
	}
	storedRunning, err := s.GetPortScanCIDRTask(ctx, site.ID, "task-crud")
	if err != nil || storedRunning.Status != PortScanCIDRStatusInterrupted || storedRunning.ErrorMessage != "interrupted by service restart" {
		t.Fatalf("stored recovered task = %+v err=%v", storedRunning, err)
	}
	storedDone, err := s.GetPortScanCIDRTask(ctx, site.ID, "task-done")
	if err != nil || storedDone.Status != PortScanCIDRStatusCompleted {
		t.Fatalf("completed task mutated: %+v err=%v", storedDone, err)
	}
	secondRecovery, err := s.RecoverInterruptedPortScanCIDRTaskRecords(ctx)
	if err != nil || len(secondRecovery) != 0 {
		t.Fatalf("second recovery = %+v err=%v", secondRecovery, err)
	}
	count, err := s.RecoverInterruptedPortScanCIDRTask(ctx)
	if err != nil || count != 0 {
		t.Fatalf("RecoverInterruptedPortScanCIDRTask count=%d err=%v", count, err)
	}
}

func TestPortScanCIDRTaskStorePreservesActiveTasksDuringPrune(t *testing.T) {
	ctx := context.Background()
	s, site := openPortScanStoreTest(t)

	mustCreate := func(id, createdAt, status string) {
		t.Helper()
		if _, err := s.CreatePortScanCIDRTask(ctx, PortScanCIDRTask{
			ID: id, SiteID: site.ID, CreatedAt: createdAt, Status: status, CIDR: "10.0.0.0/30",
		}, 2); err != nil {
			t.Fatalf("create %s: %v", id, err)
		}
	}
	mustCreate("done-1", "2026-01-01T00:00:01Z", PortScanCIDRStatusCompleted)
	mustCreate("done-2", "2026-01-01T00:00:02Z", PortScanCIDRStatusCompleted)
	mustCreate("active-queued", "2026-01-01T00:00:03Z", PortScanCIDRStatusQueued)
	mustCreate("active-running", "2026-01-01T00:00:04Z", PortScanCIDRStatusRunning)

	tasks, err := s.ListPortScanCIDRTask(ctx, site.ID, 10)
	if err != nil {
		t.Fatalf("ListPortScanCIDRTask: %v", err)
	}
	if len(tasks) != 4 {
		t.Fatalf("after active tasks count = %d, want 4", len(tasks))
	}
	mustCreate("done-3", "2026-01-01T00:00:05Z", PortScanCIDRStatusCompleted)

	tasks, err = s.ListPortScanCIDRTask(ctx, site.ID, 10)
	if err != nil || len(tasks) != 4 {
		t.Fatalf("after done-3 list len=%d err=%v, want 4", len(tasks), err)
	}
	if _, err := s.GetPortScanCIDRTask(ctx, site.ID, "done-1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("done-1 should be pruned, err=%v", err)
	}
	for _, id := range []string{"done-2", "done-3", "active-queued", "active-running"} {
		if _, err := s.GetPortScanCIDRTask(ctx, site.ID, id); err != nil {
			t.Fatalf("task %s should remain: %v", id, err)
		}
	}
	limited, err := s.ListPortScanCIDRTask(ctx, site.ID, 2)
	if err != nil || len(limited) != 2 || limited[0].ID != "done-3" {
		t.Fatalf("limited list = %+v err=%v", limited, err)
	}
	defaulted, err := s.ListPortScanCIDRTask(ctx, site.ID, 0)
	if err != nil || len(defaulted) != 4 {
		t.Fatalf("default list len=%d err=%v", len(defaulted), err)
	}
}

func TestPortScanCIDRTasksNeedingHistory(t *testing.T) {
	ctx := context.Background()
	s, site := openPortScanStoreTest(t)
	seed := []PortScanCIDRTask{
		{ID: "queued", Status: PortScanCIDRStatusQueued, CIDR: "10.0.0.0/30", CreatedAt: "2026-01-01T00:00:01Z"},
		{ID: "running", Status: PortScanCIDRStatusRunning, CIDR: "10.0.0.0/30", CreatedAt: "2026-01-01T00:00:02Z"},
		{ID: "done-with-history", Status: PortScanCIDRStatusCompleted, CIDR: "10.0.0.0/30", CreatedAt: "2026-01-01T00:00:03Z", HistoryEntryID: "pscan-1"},
		{ID: "failed-pending", Status: PortScanCIDRStatusFailed, CIDR: "10.0.0.0/30", CreatedAt: "2026-01-01T00:00:04Z"},
		{ID: "cancelled-pending", Status: PortScanCIDRStatusCancelled, CIDR: "10.0.0.0/30", CreatedAt: "2026-01-01T00:00:05Z"},
		{ID: "interrupted-pending", Status: PortScanCIDRStatusInterrupted, CIDR: "10.0.0.0/30", CreatedAt: "2026-01-01T00:00:06Z"},
	}
	for _, task := range seed {
		task.SiteID = site.ID
		if _, err := s.CreatePortScanCIDRTask(ctx, task, 20); err != nil {
			t.Fatalf("create %s: %v", task.ID, err)
		}
	}
	pending, err := s.ListPortScanCIDRTasksNeedingHistory(ctx)
	if err != nil {
		t.Fatalf("ListPortScanCIDRTasksNeedingHistory: %v", err)
	}
	if len(pending) != 3 || pending[0].ID != "failed-pending" || pending[1].ID != "cancelled-pending" || pending[2].ID != "interrupted-pending" {
		t.Fatalf("unexpected pending tasks: %+v", pending)
	}
}

func TestPortScanHistoryStoreFiltersPaginationAndValidation(t *testing.T) {
	ctx := context.Background()
	s, site := openPortScanStoreTest(t)
	entries := []PortScanHistoryEntry{
		{ID: "e1", SiteID: site.ID, CreatedAt: "2026-01-01T18:00:00+08:00", TargetIP: "10.0.0.1", PortsExpr: "22,80", OpenCount: 1, CheckedCount: 2, DurationMS: 10, Response: json.RawMessage(`{"ip":"10.0.0.1"}`)},
		{ID: "e2", SiteID: site.ID, CreatedAt: "2026-01-02T11:00:00Z", TargetIP: "10.0.0.0", TargetCIDR: "10.0.0.0/30", TaskID: "task-1", Enhanced: true, BannerCount: 1, FingerprintCount: 1, UDPProbeCount: 2, UDPRespondedCount: 1, ErrorMessage: "all hosts failed", Response: json.RawMessage(`{"task_id":"task-1"}`)},
		{ID: "e3", SiteID: site.ID, CreatedAt: "2026-01-03T12:00:00Z", TargetIP: "example.internal", Enhanced: true, OpenCount: 2, CheckedCount: 4},
		{ID: "e4", SiteID: site.ID, CreatedAt: "2026-01-04T13:00:00Z", TargetIP: "192.168.1.0", TargetCIDR: "192.168.1.0/30", TaskID: "task-2", OpenCount: 1},
		{ID: "e5", SiteID: site.ID, CreatedAt: "2026-01-05T14:30:00Z", TargetIP: "172.16.0.1", Enhanced: true, ErrorMessage: "timeout"},
	}
	for _, entry := range entries {
		if _, err := s.AppendPortScanHistory(ctx, entry, 100); err != nil {
			t.Fatalf("AppendPortScanHistory(%s): %v", entry.ID, err)
		}
	}
	if _, err := s.AppendPortScanHistory(ctx, PortScanHistoryEntry{ID: "", SiteID: site.ID}, 10); err == nil {
		t.Fatal("expected missing id error")
	}
	if _, err := s.AppendPortScanHistory(ctx, PortScanHistoryEntry{ID: "bad-site", SiteID: "", TargetIP: "x"}, 10); err == nil {
		t.Fatal("expected missing site error")
	}
	if _, err := s.AppendPortScanHistory(ctx, PortScanHistoryEntry{ID: "bad-json", SiteID: site.ID, TargetIP: "x", Response: json.RawMessage("{")}, 10); err == nil {
		t.Fatal("expected invalid response JSON error")
	}

	all, err := s.ListPortScanHistoryFiltered(ctx, site.ID, PortScanHistoryFilter{})
	if err != nil {
		t.Fatalf("ListPortScanHistoryFiltered all: %v", err)
	}
	wantOrder := []string{"e5", "e4", "e3", "e2", "e1"}
	if len(all) != len(wantOrder) {
		t.Fatalf("all len=%d, want %d", len(all), len(wantOrder))
	}
	for i, id := range wantOrder {
		if all[i].ID != id {
			t.Fatalf("all[%d] = %s, want %s", i, all[i].ID, id)
		}
	}
	if all[0].Enhanced != true || all[1].TargetCIDR != "192.168.1.0/30" || all[4].CreatedAt != "2026-01-01T10:00:00.000000000Z" || all[4].IncludeCommon {
		t.Fatalf("unexpected decoded entries: %+v", all)
	}

	page, err := s.ListPortScanHistoryFiltered(ctx, site.ID, PortScanHistoryFilter{Limit: 2, Offset: 1})
	if err != nil || len(page) != 2 || page[0].ID != "e4" || page[1].ID != "e3" {
		t.Fatalf("page = %+v err=%v", page, err)
	}
	negativeOffset, err := s.ListPortScanHistoryFiltered(ctx, site.ID, PortScanHistoryFilter{Limit: 1, Offset: -4})
	if err != nil || len(negativeOffset) != 1 || negativeOffset[0].ID != "e5" {
		t.Fatalf("negative offset = %+v err=%v", negativeOffset, err)
	}
	clampedDefault, err := s.ListPortScanHistoryFiltered(ctx, site.ID, PortScanHistoryFilter{Limit: MaxPortScanHistoryLimit + 1})
	if err != nil || len(clampedDefault) != 5 {
		t.Fatalf("clamped limit len=%d err=%v", len(clampedDefault), err)
	}

	filterCases := []struct {
		name   string
		filter PortScanHistoryFilter
		want   []string
	}{
		{name: "status success", filter: PortScanHistoryFilter{Status: "success"}, want: []string{"e4", "e3", "e1"}},
		{name: "status ok alias", filter: PortScanHistoryFilter{Status: "OK"}, want: []string{"e4", "e3", "e1"}},
		{name: "status error", filter: PortScanHistoryFilter{Status: "error"}, want: []string{"e5", "e2"}},
		{name: "status failed alias", filter: PortScanHistoryFilter{Status: "failed"}, want: []string{"e5", "e2"}},
		{name: "mode cidr", filter: PortScanHistoryFilter{Mode: "cidr"}, want: []string{"e4", "e2"}},
		{name: "mode task alias", filter: PortScanHistoryFilter{Mode: "task"}, want: []string{"e4", "e2"}},
		{name: "mode single", filter: PortScanHistoryFilter{Mode: "single"}, want: []string{"e5", "e3", "e1"}},
		{name: "mode host alias", filter: PortScanHistoryFilter{Mode: "host"}, want: []string{"e5", "e3", "e1"}},
		{name: "mode enhanced", filter: PortScanHistoryFilter{Mode: "enhanced"}, want: []string{"e5", "e3", "e2"}},
		{name: "mode basic", filter: PortScanHistoryFilter{Mode: "basic"}, want: []string{"e4", "e1"}},
		{name: "query target", filter: PortScanHistoryFilter{Query: "example.internal"}, want: []string{"e3"}},
		{name: "query id", filter: PortScanHistoryFilter{Query: "e3"}, want: []string{"e3"}},
		{name: "query task id", filter: PortScanHistoryFilter{Query: "task-2"}, want: []string{"e4"}},
		{name: "query cidr", filter: PortScanHistoryFilter{Query: "10.0.0.0/30"}, want: []string{"e2"}},
		{name: "query ports", filter: PortScanHistoryFilter{Query: "22,80"}, want: []string{"e1"}},
		{name: "query error", filter: PortScanHistoryFilter{Query: "timeout"}, want: []string{"e5"}},
		{name: "task id", filter: PortScanHistoryFilter{TaskID: "task-1"}, want: []string{"e2"}},
		{name: "from to inclusive", filter: PortScanHistoryFilter{From: "2026-01-02T00:00:00Z", To: "2026-01-04T23:59:59Z"}, want: []string{"e4", "e3", "e2"}},
		{name: "from offset timestamp", filter: PortScanHistoryFilter{From: "2026-01-03T08:00:00+08:00"}, want: []string{"e5", "e4", "e3"}},
		{name: "combined status mode", filter: PortScanHistoryFilter{Status: "success", Mode: "enhanced"}, want: []string{"e3"}},
		{name: "limit with filter", filter: PortScanHistoryFilter{Status: "success", Limit: 1, Offset: 1}, want: []string{"e3"}},
	}
	for _, tc := range filterCases {
		t.Run(tc.name, func(t *testing.T) {
			got, listErr := s.ListPortScanHistoryFiltered(ctx, site.ID, tc.filter)
			if listErr != nil {
				t.Fatalf("list: %v", listErr)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("got %d entries (%+v), want %v", len(got), got, tc.want)
			}
			for i := range tc.want {
				if got[i].ID != tc.want[i] {
					t.Fatalf("got[%d]=%s, want %s", i, got[i].ID, tc.want[i])
				}
			}
		})
	}

	byID, err := s.GetPortScanHistory(ctx, site.ID, "e2")
	if err != nil || byID.TaskID != "task-1" || !byID.Enhanced || string(byID.Response) != `{"task_id":"task-1"}` {
		t.Fatalf("GetPortScanHistory e2 = %+v err=%v", byID, err)
	}
	if _, err := s.GetPortScanHistory(ctx, "missing-site", "e2"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-site history err=%v", err)
	}
	if _, err := s.GetPortScanHistory(ctx, site.ID, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing history err=%v", err)
	}
	byTask, err := s.GetPortScanHistoryByTaskID(ctx, site.ID, "task-2")
	if err != nil || byTask.ID != "e4" {
		t.Fatalf("GetPortScanHistoryByTaskID = %+v err=%v", byTask, err)
	}
	if _, err := s.GetPortScanHistoryByTaskID(ctx, site.ID, "missing-task"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing task history err=%v", err)
	}
}

func TestPortScanHistoryStorePrunesOldestEntries(t *testing.T) {
	ctx := context.Background()
	s, site := openPortScanStoreTest(t)
	for i, id := range []string{"h1", "h2", "h3"} {
		if _, err := s.AppendPortScanHistory(ctx, PortScanHistoryEntry{
			ID: id, SiteID: site.ID, CreatedAt: "2026-01-0" + string(rune('1'+i)) + "T00:00:00Z", TargetIP: "127.0.0.1",
		}, 2); err != nil {
			t.Fatalf("append %s: %v", id, err)
		}
	}
	entries, err := s.ListPortScanHistory(ctx, site.ID, 10)
	if err != nil || len(entries) != 2 || entries[0].ID != "h3" || entries[1].ID != "h2" {
		t.Fatalf("pruned entries = %+v err=%v", entries, err)
	}
	if entries, err = s.ListPortScanHistory(ctx, site.ID, MaxPortScanHistoryLimit+10); err != nil || len(entries) != 2 {
		t.Fatalf("clamped ListPortScanHistory len=%d err=%v", len(entries), err)
	}
	latest, err := s.GetPortScanHistoryByTaskID(ctx, site.ID, "")
	if err != nil || latest == nil || latest.ID != "h3" {
		t.Fatalf("empty task id lookup = %+v err=%v", latest, err)
	}
}

func TestUpdatePortScanCIDRTaskWithActivityIsAtomic(t *testing.T) {
	ctx := context.Background()
	s, site := openPortScanStoreTest(t)
	created, err := s.CreatePortScanCIDRTask(ctx, PortScanCIDRTask{
		ID:        "task-atomic",
		SiteID:    site.ID,
		Status:    PortScanCIDRStatusRunning,
		CIDR:      "127.0.0.1/32",
		Network:   "127.0.0.1/32",
		HostCount: 1,
	}, 10)
	if err != nil {
		t.Fatalf("CreatePortScanCIDRTask: %v", err)
	}
	if _, err := s.db.Exec(`
		CREATE TRIGGER fail_causal_audit_insert
		BEFORE INSERT ON causal_audit_logs
		BEGIN
			SELECT RAISE(ABORT, 'simulated causal audit failure');
		END;
	`); err != nil {
		t.Fatalf("create trigger: %v", err)
	}
	updated := *created
	updated.Status = PortScanCIDRStatusFailed
	updated.ErrorMessage = "all hosts failed"
	updated.FinishedAt = "2026-01-02T00:00:00Z"
	updated.UpdatedAt = updated.FinishedAt
	act := ActivityEntry{
		ID:           "act-cidr-final",
		CreatedAt:    "2026-01-02T00:00:00Z",
		ActorType:    "admin",
		RequestID:    "req-cidr-final",
		Action:       "net.port_scan",
		TargetSiteID: site.ID,
		TargetPath:   "127.0.0.1/32",
		Decision:     "allow",
		ResultCode:   PortScanCIDRStatusFailed,
	}
	if err := s.UpdatePortScanCIDRTaskWithActivity(ctx, updated, act); err == nil {
		t.Fatal("expected transactional update to fail when causal audit insert fails")
	}
	stored, err := s.GetPortScanCIDRTask(ctx, site.ID, created.ID)
	if err != nil || stored.Status != PortScanCIDRStatusRunning {
		t.Fatalf("task changed after rollback: %+v err=%v", stored, err)
	}
	var activityCount int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM activity_log`).Scan(&activityCount); err != nil || activityCount != 0 {
		t.Fatalf("activity count after rollback = %d err=%v", activityCount, err)
	}
	if _, err := s.db.Exec(`DROP TRIGGER fail_causal_audit_insert`); err != nil {
		t.Fatalf("drop trigger: %v", err)
	}
	if err := s.UpdatePortScanCIDRTaskWithActivity(ctx, updated, act); err != nil {
		t.Fatalf("UpdatePortScanCIDRTaskWithActivity: %v", err)
	}
	stored, err = s.GetPortScanCIDRTask(ctx, site.ID, created.ID)
	if err != nil || stored.Status != PortScanCIDRStatusFailed || stored.ErrorMessage != "all hosts failed" {
		t.Fatalf("updated task = %+v err=%v", stored, err)
	}
	activities, err := s.ListActivityFiltered(ctx, ActivityFilter{SiteID: site.ID, Action: "net.port_scan", Limit: 10})
	if err != nil || len(activities) != 1 || activities[0].ID != act.ID || activities[0].ResultCode != PortScanCIDRStatusFailed {
		t.Fatalf("final activity = %+v err=%v", activities, err)
	}
}

func TestListPortScanCIDRTaskOmitsAndSkipsValidatingResultsJSON(t *testing.T) {
	ctx := context.Background()
	s, site := openPortScanStoreTest(t)

	validResults := json.RawMessage(`[{"host":"10.0.0.1","status":"ok","open_ports":[80,443],"open_count":2,"checked_count":10}]`)
	if _, err := s.CreatePortScanCIDRTask(ctx, PortScanCIDRTask{
		ID:             "task-valid",
		SiteID:         site.ID,
		CreatedAt:      "2026-01-01T00:00:01Z",
		Status:         PortScanCIDRStatusCompleted,
		CIDR:           "10.0.0.0/30",
		Network:        "10.0.0.0/30",
		HostCount:      2,
		CompletedHosts: 2,
		TotalPorts:     10,
		CheckedPorts:   20,
		OpenHostCount:  1,
		OpenPortCount:  2,
		Request:        json.RawMessage(`{"cidr":"10.0.0.0/30"}`),
		Results:        validResults,
		HistoryEntryID: "pscan-1",
	}, 10); err != nil {
		t.Fatalf("CreatePortScanCIDRTask valid: %v", err)
	}
	if _, err := s.CreatePortScanCIDRTask(ctx, PortScanCIDRTask{
		ID:        "task-corrupt-results",
		SiteID:    site.ID,
		CreatedAt: "2026-01-01T00:00:02Z",
		Status:    PortScanCIDRStatusCompleted,
		CIDR:      "10.0.1.0/30",
		Network:   "10.0.1.0/30",
		HostCount: 2,
		Request:   json.RawMessage(`{"cidr":"10.0.1.0/30"}`),
		Results:   json.RawMessage(`[]`),
	}, 10); err != nil {
		t.Fatalf("CreatePortScanCIDRTask corrupt seed: %v", err)
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE site_port_scan_cidr_tasks SET results_json = '{not-valid-json' WHERE site_id = ? AND id = ?`,
		site.ID, "task-corrupt-results",
	); err != nil {
		t.Fatalf("corrupt results_json: %v", err)
	}

	// ListPortScanCIDRTask must succeed without selecting or validating results_json.
	listed, err := s.ListPortScanCIDRTask(ctx, site.ID, 10)
	if err != nil {
		t.Fatalf("ListPortScanCIDRTask should omit and skip validating results_json, got err: %v", err)
	}
	if len(listed) != 2 {
		t.Fatalf("listed len = %d, want 2", len(listed))
	}
	if listed[0].ID != "task-corrupt-results" || len(listed[0].Results) != 0 {
		t.Fatalf("listed[0] = %+v, want task-corrupt-results with empty Results", listed[0])
	}
	if listed[1].ID != "task-valid" || len(listed[1].Results) != 0 ||
		listed[1].CompletedHosts != 2 || listed[1].OpenPortCount != 2 || listed[1].HistoryEntryID != "pscan-1" ||
		string(listed[1].Request) != `{"cidr":"10.0.0.0/30"}` {
		t.Fatalf("listed[1] = %+v, want task-valid summary without Results", listed[1])
	}

	// GetPortScanCIDRTask continues to return full validated results.
	fullValid, err := s.GetPortScanCIDRTask(ctx, site.ID, "task-valid")
	if err != nil {
		t.Fatalf("GetPortScanCIDRTask valid: %v", err)
	}
	if string(fullValid.Results) != string(validResults) {
		t.Fatalf("GetPortScanCIDRTask results = %s, want %s", string(fullValid.Results), string(validResults))
	}
	if _, err := s.GetPortScanCIDRTask(ctx, site.ID, "task-corrupt-results"); err == nil || !strings.Contains(err.Error(), "results_json") {
		t.Fatalf("GetPortScanCIDRTask corrupt err = %v, want results_json validation error", err)
	}
}

func TestUpdatePortScanCIDRTaskProgressValidation(t *testing.T) {
	ctx := context.Background()
	s, site := openPortScanStoreTest(t)

	created, err := s.CreatePortScanCIDRTask(ctx, PortScanCIDRTask{
		ID:        "task-progress",
		SiteID:    site.ID,
		Status:    PortScanCIDRStatusQueued,
		CIDR:      "10.0.0.0/30",
		HostCount: 2,
		Results:   json.RawMessage(`[]`),
	}, 10)
	if err != nil {
		t.Fatalf("CreatePortScanCIDRTask: %v", err)
	}

	// External UpdatePortScanCIDRTask still rejects invalid JSON.
	badExternal := *created
	badExternal.Results = json.RawMessage("{invalid")
	if err := s.UpdatePortScanCIDRTask(ctx, badExternal); err == nil {
		t.Fatal("expected UpdatePortScanCIDRTask to reject invalid results JSON")
	}

	// UpdatePortScanCIDRTaskProgress still validates metadata.
	if err := s.UpdatePortScanCIDRTaskProgress(ctx, PortScanCIDRTask{SiteID: site.ID, CIDR: "10.0.0.0/30"}); err == nil {
		t.Fatal("expected UpdatePortScanCIDRTaskProgress to require task ID")
	}

	updated := *created
	updated.Status = PortScanCIDRStatusRunning
	updated.CompletedHosts = 1
	updated.CheckedPorts = 8
	updated.OpenHostCount = 1
	updated.OpenPortCount = 2
	updated.Results = json.RawMessage(`[{"host":"10.0.0.1","status":"ok","open_ports":[22,80],"open_count":2,"checked_count":8}]`)
	if err := s.UpdatePortScanCIDRTaskProgress(ctx, updated); err != nil {
		t.Fatalf("UpdatePortScanCIDRTaskProgress: %v", err)
	}
	fetched, err := s.GetPortScanCIDRTask(ctx, site.ID, created.ID)
	if err != nil {
		t.Fatalf("GetPortScanCIDRTask: %v", err)
	}
	if fetched.Status != PortScanCIDRStatusRunning || fetched.CompletedHosts != 1 || fetched.OpenPortCount != 2 ||
		!strings.Contains(string(fetched.Results), "10.0.0.1") {
		t.Fatalf("unexpected fetched task after progress update: %+v", fetched)
	}

	missing := updated
	missing.ID = "does-not-exist"
	if err := s.UpdatePortScanCIDRTaskProgress(ctx, missing); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing progress update err = %v, want ErrNotFound", err)
	}
}
