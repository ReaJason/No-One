package store

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestSiteCacheTablesPersistenceSummaryAndCascadeDelete(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "site-cache.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	site := Site{
		ID:            "site-cache-1",
		Name:          "Cache Test Site",
		Runtime:       "php",
		PSKHex:        strings.Repeat("ab", 32),
		CredentialRef: "cred-1",
		CreatedAt:     "2026-01-01T00:00:00Z",
	}
	if err := s.CreateSite(ctx, site); err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	// 1. FS dir cache upsert + Windows/POSIX path normalization + cap
	if err := s.UpsertFSDirCache(ctx, CachedFSDirEntry{
		SiteID:       site.ID,
		ResolvedPath: "/sandbox/",
		CachedAt:     "2026-01-01T00:01:00Z",
		Listing:      json.RawMessage(`{"resolved_path":"/sandbox","entries":[{"name":"a.txt","type":"file"}]}`),
	}, 2); err != nil {
		t.Fatalf("UpsertFSDirCache 1: %v", err)
	}
	if err := s.UpsertFSDirCache(ctx, CachedFSDirEntry{
		SiteID:       site.ID,
		ResolvedPath: "/sandbox",
		CachedAt:     "2026-01-01T00:02:00Z",
		Listing:      json.RawMessage(`{"resolved_path":"/sandbox","entries":[{"name":"b.txt","type":"file"}]}`),
	}, 2); err != nil {
		t.Fatalf("UpsertFSDirCache overwrite: %v", err)
	}
	dirs, err := s.ListFSDirCache(ctx, site.ID, 10)
	if err != nil || len(dirs) != 1 || !strings.Contains(string(dirs[0].Listing), "b.txt") {
		t.Fatalf("ListFSDirCache = %+v err=%v", dirs, err)
	}

	// 2. FS file cache multiple chunks for same path
	if err := s.UpsertFSFileCache(ctx, CachedFSFileEntry{
		ID:           "fsf-1",
		SiteID:       site.ID,
		ResolvedPath: "/sandbox/large.log",
		Mode:         "bytes",
		Offset:       0,
		StartLine:    1,
		ChunkLimit:   65536,
		FileSize:     100000,
		CachedAt:     "2026-01-01T00:03:00Z",
		Response:     json.RawMessage(`{"resolved_path":"/sandbox/large.log","content_text":"head"}`),
	}, 10); err != nil {
		t.Fatalf("UpsertFSFileCache head: %v", err)
	}
	if err := s.UpsertFSFileCache(ctx, CachedFSFileEntry{
		ID:           "fsf-2",
		SiteID:       site.ID,
		ResolvedPath: "/sandbox/large.log",
		Mode:         "bytes",
		Offset:       34464,
		StartLine:    1,
		ChunkLimit:   65536,
		FileSize:     100000,
		CachedAt:     "2026-01-01T00:04:00Z",
		Response:     json.RawMessage(`{"resolved_path":"/sandbox/large.log","content_text":"tail"}`),
	}, 10); err != nil {
		t.Fatalf("UpsertFSFileCache tail: %v", err)
	}
	fileSummaries, err := s.ListFSFileCacheSummary(ctx, site.ID, 10)
	if err != nil || len(fileSummaries) != 1 {
		t.Fatalf("ListFSFileCacheSummary = %+v err=%v", fileSummaries, err)
	}
	if len(fileSummaries[0].Response) != 0 {
		t.Fatalf("expected summary response to be omitted")
	}
	chunks, err := s.ListFSFileCacheByPath(ctx, site.ID, "/sandbox/large.log")
	if err != nil || len(chunks) != 2 || !strings.Contains(string(chunks[0].Response), "tail") {
		t.Fatalf("ListFSFileCacheByPath = %+v err=%v", chunks, err)
	}

	// 3. File transfers persistence
	if err := s.UpsertFileTransfer(ctx, FileTransferRecord{
		ID:        "xfer-1",
		SiteID:    site.ID,
		CreatedAt: "2026-01-01T00:05:00Z",
		UpdatedAt: "2026-01-01T00:05:05Z",
		Task:      json.RawMessage(`{"id":"xfer-1","site_id":"site-cache-1","status":"completed"}`),
	}, 10); err != nil {
		t.Fatalf("UpsertFileTransfer: %v", err)
	}
	xfers, err := s.ListAllFileTransfers(ctx)
	if err != nil || len(xfers) != 1 {
		t.Fatalf("ListAllFileTransfers = %+v err=%v", xfers, err)
	}

	// 4. Port scan history
	if _, err := s.AppendPortScanHistory(ctx, PortScanHistoryEntry{
		ID:            "pscan-1",
		SiteID:        site.ID,
		CreatedAt:     "2026-01-01T00:06:00Z",
		TargetIP:      "127.0.0.1",
		IncludeCommon: true,
		OpenCount:     2,
		CheckedCount:  38,
		DurationMS:    120,
		Response:      json.RawMessage(`{"ip":"127.0.0.1","open_ports":[22,80]}`),
	}, 10); err != nil {
		t.Fatalf("AppendPortScanHistory: %v", err)
	}
	pscans, err := s.ListPortScanHistory(ctx, site.ID, 10)
	if err != nil || len(pscans) != 1 || pscans[0].OpenCount != 2 {
		t.Fatalf("ListPortScanHistory = %+v err=%v", pscans, err)
	}

	// 5. ProcNet history
	if _, err := s.AppendProcNetHistory(ctx, ProcNetHistoryEntry{
		ID:               "pnet-1",
		SiteID:           site.ID,
		CreatedAt:        "2026-01-01T00:07:00Z",
		Mode:             "all",
		OSName:           "linux",
		Backend:          "procfs",
		ProcessCount:     12,
		PortCount:        5,
		ListeningCount:   3,
		EstablishedCount: 2,
		DurationMS:       45,
		Response:         json.RawMessage(`{"os":"linux","processes":[],"ports":[]}`),
	}, 10); err != nil {
		t.Fatalf("AppendProcNetHistory: %v", err)
	}
	pnets, err := s.ListProcNetHistory(ctx, site.ID, 10)
	if err != nil || len(pnets) != 1 || pnets[0].ProcessCount != 12 {
		t.Fatalf("ListProcNetHistory = %+v err=%v", pnets, err)
	}

	// 6. HTTP repeater history with full response & error_message
	sc := 200
	if _, err := s.AppendHTTPRepeaterHistory(ctx, HTTPRepeaterHistoryEntry{
		ID:         "hrep-1",
		SiteID:     site.ID,
		CreatedAt:  "2026-01-01T00:08:00Z",
		Method:     "GET",
		URL:        "http://127.0.0.1/health",
		StatusCode: &sc,
		StatusText: "200 OK",
		Draft:      json.RawMessage(`{"method":"GET","url":"http://127.0.0.1/health"}`),
		Response:   json.RawMessage(`{"status_code":200,"body_text":"{\"ok\":true}"}`),
	}, 10); err != nil {
		t.Fatalf("AppendHTTPRepeaterHistory: %v", err)
	}
	hreps, err := s.ListHTTPRepeaterHistory(ctx, site.ID, 10)
	if err != nil || len(hreps) != 1 || !strings.Contains(string(hreps[0].Response), `"status_code":200`) {
		t.Fatalf("ListHTTPRepeaterHistory = %+v err=%v", hreps, err)
	}

	// 7. Plugin snapshot + action history
	if err := s.UpsertPluginSnapshotCache(ctx, PluginSnapshotCacheEntry{
		SiteID:   site.ID,
		CachedAt: "2026-01-01T00:09:00Z",
		Snapshot: json.RawMessage(`{"runtime":"php","cache_mode":"apcu","plugins":[]}`),
	}); err != nil {
		t.Fatalf("UpsertPluginSnapshotCache: %v", err)
	}
	if _, err := s.AppendPluginActionHistory(ctx, PluginActionHistoryEntry{
		ID:         "plgh-1",
		SiteID:     site.ID,
		CreatedAt:  "2026-01-01T00:10:00Z",
		Action:     "exec",
		PluginID:   "diag.sys_info",
		PluginVer:  "1.0.0",
		DurationMS: 18,
		Request:    json.RawMessage(`{"args":{"scope":"handshake"}}`),
		Response:   json.RawMessage(`{"result":{"runtime":"php"}}`),
	}, 10); err != nil {
		t.Fatalf("AppendPluginActionHistory: %v", err)
	}

	// 8. Aggregated summary
	summary, err := s.GetSiteCacheSummary(ctx, site.ID)
	if err != nil {
		t.Fatalf("GetSiteCacheSummary: %v", err)
	}
	if summary.FSDirs != 1 || summary.FSFiles != 1 || summary.FSTransfers != 1 ||
		summary.PortScans != 1 || summary.ProcNet != 1 || summary.HTTPRepeater != 1 ||
		!summary.PluginsSnapshot || summary.PluginActions != 1 || summary.TotalRecords != 8 {
		t.Fatalf("unexpected SiteCacheSummary: %+v", summary)
	}

	// 9. Cascade delete site removes all cached records
	if err := s.DeleteSite(ctx, site.ID); err != nil {
		t.Fatalf("DeleteSite: %v", err)
	}
	summaryAfter, err := s.GetSiteCacheSummary(ctx, site.ID)
	if err != nil {
		t.Fatalf("GetSiteCacheSummary after delete: %v", err)
	}
	if summaryAfter.TotalRecords != 0 {
		t.Fatalf("expected 0 cached records after site delete, got %+v", summaryAfter)
	}
}
