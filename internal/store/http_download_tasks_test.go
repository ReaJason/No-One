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

func createHTTPDownloadTestSite(t *testing.T, s *Store, id string) {
	t.Helper()
	err := s.CreateSite(context.Background(), Site{
		ID:            id,
		Name:          "HTTP Download " + id,
		Runtime:       "java",
		PSKHex:        strings.Repeat("cd", 32),
		CredentialRef: "ref-" + id,
		CreatedAt:     "2026-01-01T00:00:00Z",
	})
	if err != nil {
		t.Fatalf("CreateSite(%s): %v", id, err)
	}
}

func TestHTTPDownloadTaskStorageCRUDAndPlaintextJSON(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "http-download-tasks.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()
	createHTTPDownloadTestSite(t, s, "site-httpdl")

	var version int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil || version != SchemaVersion {
		t.Fatalf("user_version = %d err=%v, want %d", version, err, SchemaVersion)
	}
	for _, indexName := range []string{
		"idx_site_http_download_tasks_site_status_created",
		"idx_site_http_download_tasks_site_created",
	} {
		var count int
		if err := s.db.QueryRow(
			`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, indexName,
		).Scan(&count); err != nil || count != 1 {
			t.Fatalf("index %s count = %d err=%v, want 1", indexName, count, err)
		}
	}

	taskJSON := json.RawMessage(`{
		"id":"httpdl_plain",
		"status":"failed",
		"request":{
			"url":"http://10.0.0.8/private.tar.gz?token=plain-token",
			"headers":[{"name":"Authorization","value":"header-plain-value"}],
			"proxy_username":"proxy-user",
			"proxy_password":"proxy-password"
		},
		"error_code":"interrupted",
		"error_message":"connection reset by peer"
	}`)
	record := HTTPDownloadTaskRecord{
		ID:        "httpdl_plain",
		SiteID:    "site-httpdl",
		Status:    "failed",
		DestPath:  "/tmp/private.tar.gz",
		CreatedAt: "2026-01-01T00:00:00Z",
		UpdatedAt: "2026-01-01T00:01:00Z",
		Task:      taskJSON,
	}
	if err := s.UpsertHTTPDownloadTask(ctx, record, DefaultHTTPDownloadTaskLimit); err != nil {
		t.Fatalf("UpsertHTTPDownloadTask: %v", err)
	}
	got, err := s.GetHTTPDownloadTask(ctx, "site-httpdl", "httpdl_plain")
	if err != nil {
		t.Fatalf("GetHTTPDownloadTask: %v", err)
	}
	if got.Status != "failed" || got.DestPath != "/tmp/private.tar.gz" {
		t.Fatalf("unexpected task record: %+v", *got)
	}
	for _, plaintext := range []string{
		"plain-token",
		"header-plain-value",
		"proxy-user",
		"proxy-password",
		"connection reset by peer",
	} {
		if !strings.Contains(string(got.Task), plaintext) {
			t.Fatalf("stored task JSON lost plaintext %q: %s", plaintext, got.Task)
		}
	}
	if _, err := s.GetHTTPDownloadTask(ctx, "site-httpdl", "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get missing error = %v, want ErrNotFound", err)
	}

	if err := s.UpsertHTTPDownloadTask(ctx, HTTPDownloadTaskRecord{
		ID:     "bad-json",
		SiteID: "site-httpdl",
		Status: "running",
		Task:   json.RawMessage(`{"status":`),
	}, 200); err == nil {
		t.Fatal("expected invalid task JSON rejection")
	}

	updated := record
	updated.Status = "completed"
	updated.UpdatedAt = "2026-01-01T00:02:00Z"
	updated.Task = json.RawMessage(`{"id":"httpdl_plain","status":"completed","sha256":"abcd"}`)
	if err := s.UpsertHTTPDownloadTask(ctx, updated, DefaultHTTPDownloadTaskLimit); err != nil {
		t.Fatalf("update UpsertHTTPDownloadTask: %v", err)
	}
	got, err = s.GetHTTPDownloadTask(ctx, "site-httpdl", "httpdl_plain")
	if err != nil || got.Status != "completed" || got.CreatedAt != "2026-01-01T00:00:00.000000000Z" {
		t.Fatalf("updated record = %+v err=%v", got, err)
	}
	if err := s.DeleteHTTPDownloadTask(ctx, "site-httpdl", "httpdl_plain"); err != nil {
		t.Fatalf("DeleteHTTPDownloadTask: %v", err)
	}
	if err := s.DeleteHTTPDownloadTask(ctx, "site-httpdl", "httpdl_plain"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete error = %v, want ErrNotFound", err)
	}
}

func TestHTTPDownloadTaskRetentionSummaryAndPagination(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "http-download-retention.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()
	createHTTPDownloadTestSite(t, s, "site-a")
	createHTTPDownloadTestSite(t, s, "site-b")

	for idx := range 205 {
		id := fmt.Sprintf("terminal-%03d", idx)
		status := "completed"
		errorCode := ""
		if idx%2 == 1 {
			status = "failed"
			errorCode = "network_error"
		}
		if idx%10 == 9 {
			status = "failed"
			errorCode = "interrupted"
		}
		created := fmt.Sprintf("2026-01-01T00:%02d:%02dZ", idx/60, idx%60)
		body, _ := json.Marshal(map[string]any{
			"id":         id,
			"status":     status,
			"error_code": errorCode,
		})
		if err := s.UpsertHTTPDownloadTask(ctx, HTTPDownloadTaskRecord{
			ID:        id,
			SiteID:    "site-a",
			Status:    status,
			DestPath:  "/tmp/" + id,
			CreatedAt: created,
			UpdatedAt: created,
			Task:      body,
		}, DefaultHTTPDownloadTaskLimit); err != nil {
			t.Fatalf("Upsert terminal %d: %v", idx, err)
		}
	}
	for idx, status := range []string{"queued", "running", "canceling"} {
		id := fmt.Sprintf("active-%d", idx)
		body, _ := json.Marshal(map[string]any{"id": id, "status": status})
		if err := s.UpsertHTTPDownloadTask(ctx, HTTPDownloadTaskRecord{
			ID:        id,
			SiteID:    "site-a",
			Status:    status,
			DestPath:  "/tmp/" + id,
			CreatedAt: "2025-12-31T00:00:00Z",
			UpdatedAt: "2025-12-31T00:00:00Z",
			Task:      body,
		}, DefaultHTTPDownloadTaskLimit); err != nil {
			t.Fatalf("Upsert active %s: %v", status, err)
		}
	}

	all, err := s.ListHTTPDownloadTasks(ctx, "site-a", "", 500, 0)
	if err != nil {
		t.Fatalf("ListHTTPDownloadTasks: %v", err)
	}
	if len(all) != DefaultHTTPDownloadTaskLimit+3 {
		t.Fatalf("retained records = %d, want %d", len(all), DefaultHTTPDownloadTaskLimit+3)
	}
	if found, err := s.GetHTTPDownloadTask(ctx, "site-a", "terminal-005"); err != nil || found == nil {
		t.Fatalf("unexpected pruning of terminal-005: %v", err)
	}
	if _, err := s.GetHTTPDownloadTask(ctx, "site-a", "terminal-004"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("terminal-004 error = %v, want ErrNotFound after pruning", err)
	}
	if _, err := s.GetHTTPDownloadTask(ctx, "site-a", "terminal-005"); err != nil {
		t.Fatalf("terminal-005 should remain: %v", err)
	}

	failed, err := s.ListHTTPDownloadTasks(ctx, "site-a", "failed", 10, 1)
	if err != nil {
		t.Fatalf("ListHTTPDownloadTasks failed: %v", err)
	}
	if len(failed) != 10 {
		t.Fatalf("failed page size = %d, want 10", len(failed))
	}
	for _, rec := range failed {
		if rec.Status != "failed" {
			t.Fatalf("filter leaked status %q", rec.Status)
		}
	}

	summary, err := s.SummarizeHTTPDownloadTasks(ctx, "site-a")
	if err != nil {
		t.Fatalf("SummarizeHTTPDownloadTasks: %v", err)
	}
	if summary.Total != 203 || summary.Active != 3 || summary.Queued != 1 || summary.Running != 1 || summary.Canceling != 1 {
		t.Fatalf("unexpected active summary: %+v", summary)
	}
	if summary.Failed == 0 || summary.Interrupted == 0 || summary.Completed == 0 {
		t.Fatalf("terminal counters missing: %+v", summary)
	}
	if summary.Interrupted > summary.Failed {
		t.Fatalf("interrupted=%d exceeds failed=%d", summary.Interrupted, summary.Failed)
	}

	otherBody := json.RawMessage(`{"id":"other-task","status":"completed"}`)
	if err := s.UpsertHTTPDownloadTask(ctx, HTTPDownloadTaskRecord{
		ID:        "other-task",
		SiteID:    "site-b",
		Status:    "completed",
		DestPath:  "/tmp/other-task",
		CreatedAt: "2026-01-02T00:00:00Z",
		UpdatedAt: "2026-01-02T00:00:00Z",
		Task:      otherBody,
	}, DefaultHTTPDownloadTaskLimit); err != nil {
		t.Fatalf("Upsert site-b: %v", err)
	}

	cleared, err := s.ClearTerminalHTTPDownloadTasks(ctx, "site-a")
	if err != nil || cleared != 200 {
		t.Fatalf("ClearTerminalHTTPDownloadTasks = %d err=%v, want 200", cleared, err)
	}
	remaining, err := s.ListHTTPDownloadTasks(ctx, "site-a", "", 500, 0)
	if err != nil || len(remaining) != 3 {
		t.Fatalf("remaining after clear = %d err=%v, want 3 active", len(remaining), err)
	}
	if _, err := s.GetHTTPDownloadTask(ctx, "site-b", "other-task"); err != nil {
		t.Fatalf("site-b task was affected by site-a clear: %v", err)
	}
}

func TestHTTPDownloadTasksCascadeDeleteSite(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "http-download-cascade.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()
	createHTTPDownloadTestSite(t, s, "site-delete")
	createHTTPDownloadTestSite(t, s, "site-keep")

	for _, siteID := range []string{"site-delete", "site-keep"} {
		body, _ := json.Marshal(map[string]any{"id": siteID + "-task", "status": "running"})
		if err := s.UpsertHTTPDownloadTask(ctx, HTTPDownloadTaskRecord{
			ID:        siteID + "-task",
			SiteID:    siteID,
			Status:    "running",
			DestPath:  "/tmp/" + siteID,
			CreatedAt: "2026-01-01T00:00:00Z",
			UpdatedAt: "2026-01-01T00:00:00Z",
			Task:      body,
		}, DefaultHTTPDownloadTaskLimit); err != nil {
			t.Fatalf("Upsert %s: %v", siteID, err)
		}
	}
	if err := s.DeleteSite(ctx, "site-delete"); err != nil {
		t.Fatalf("DeleteSite: %v", err)
	}
	if _, err := s.GetHTTPDownloadTask(ctx, "site-delete", "site-delete-task"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted site task error = %v, want ErrNotFound", err)
	}
	if _, err := s.GetHTTPDownloadTask(ctx, "site-keep", "site-keep-task"); err != nil {
		t.Fatalf("kept site task missing: %v", err)
	}
}

func TestDatabaseSchema14To15MigrationBackup(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "v14.db")
	s1, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open initial: %v", err)
	}
	if _, err := s1.db.Exec(`DROP TABLE site_http_download_tasks`); err != nil {
		t.Fatalf("drop site_http_download_tasks: %v", err)
	}
	if _, err := s1.db.Exec(`PRAGMA user_version = 14`); err != nil {
		t.Fatalf("set user_version=14: %v", err)
	}
	if err := s1.Close(); err != nil {
		t.Fatalf("close v14 db: %v", err)
	}

	s2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open v14->v15: %v", err)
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
	if _, err := s2.db.Exec(`SELECT COUNT(*) FROM site_http_download_tasks`); err != nil {
		t.Fatalf("site_http_download_tasks missing after v14->v15 migration: %v", err)
	}
}
