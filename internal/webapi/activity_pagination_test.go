package webapi_test

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"noone/internal/app"
	"noone/internal/cmdexec"
	"noone/internal/fsmanager"
	"noone/internal/store"
)

func TestActivityPaginationAndFilters(t *testing.T) {
	srv, svc, token := newTestServer(t)

	st := svc.Store()

	ctx := context.Background()
	baseTime := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	for i := 1; i <= 45; i++ {
		actor := "admin"
		decision := "allow"
		siteID := "site-a"
		if i%3 == 0 {
			actor = "mcp"
		}
		if i%5 == 0 {
			decision = "deny"
		}
		if i%2 == 0 {
			siteID = "site-b"
		}
		err := st.AppendActivity(ctx, store.ActivityEntry{
			ID:           fmt.Sprintf("act-%03d", i),
			CreatedAt:    baseTime.Add(time.Duration(i) * time.Second).Format(time.RFC3339),
			ActorType:    actor,
			ClientID:     "",
			RequestID:    fmt.Sprintf("req-%03d", i),
			Action:       fmt.Sprintf("test.action.%02d", i),
			TargetSiteID: siteID,
			Decision:     decision,
			ResultCode:   "ok",
		})
		if err != nil {
			t.Fatalf("append activity %d: %v", i, err)
		}
	}

	type activityPageResp struct {
		Items    []store.ActivityEntry `json:"items"`
		Total    int                   `json:"total"`
		Page     int                   `json:"page"`
		PageSize int                   `json:"page_size"`
		Offset   int                   `json:"offset"`
		HasMore  bool                  `json:"has_more"`
	}

	fetch := func(query string) activityPageResp {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18760/api/activity?"+query, http.NoBody)
		req.Header.Set("X-NoOne-Token", token)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/activity?%s status=%d body=%s", query, rec.Code, rec.Body.String())
		}
		var out activityPageResp
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		return out
	}

	// Page 1 of 3 (20 / page)
	p1 := fetch("page=1&page_size=20")
	if p1.Total != 45 || p1.Page != 1 || p1.PageSize != 20 || p1.Offset != 0 || !p1.HasMore {
		t.Fatalf("unexpected page 1 metadata: %+v", p1)
	}
	if len(p1.Items) != 20 || p1.Items[0].ID != "act-045" || p1.Items[19].ID != "act-026" {
		t.Fatalf("unexpected page 1 items: len=%d first=%s last=%s", len(p1.Items), p1.Items[0].ID, p1.Items[len(p1.Items)-1].ID)
	}

	// Page 2 of 3
	p2 := fetch("page=2&page_size=20")
	if p2.Total != 45 || p2.Page != 2 || p2.Offset != 20 || !p2.HasMore {
		t.Fatalf("unexpected page 2 metadata: %+v", p2)
	}
	if len(p2.Items) != 20 || p2.Items[0].ID != "act-025" || p2.Items[19].ID != "act-006" {
		t.Fatalf("unexpected page 2 items: len=%d first=%s last=%s", len(p2.Items), p2.Items[0].ID, p2.Items[len(p2.Items)-1].ID)
	}

	// Page 3 of 3 (remaining 5)
	p3 := fetch("page=3&page_size=20")
	if p3.Total != 45 || p3.Page != 3 || p3.Offset != 40 || p3.HasMore {
		t.Fatalf("unexpected page 3 metadata: %+v", p3)
	}
	if len(p3.Items) != 5 || p3.Items[0].ID != "act-005" || p3.Items[4].ID != "act-001" {
		t.Fatalf("unexpected page 3 items: len=%d", len(p3.Items))
	}

	// Filtered pagination: actor=mcp (multiples of 3 in 1..45 => 15 items)
	mcpP1 := fetch("page=1&page_size=10&actor=mcp")
	if mcpP1.Total != 15 || len(mcpP1.Items) != 10 || !mcpP1.HasMore {
		t.Fatalf("unexpected mcp page 1: total=%d len=%d has_more=%v", mcpP1.Total, len(mcpP1.Items), mcpP1.HasMore)
	}
	mcpP2 := fetch("page=2&page_size=10&actor=mcp")
	if mcpP2.Total != 15 || len(mcpP2.Items) != 5 || mcpP2.HasMore {
		t.Fatalf("unexpected mcp page 2: total=%d len=%d has_more=%v", mcpP2.Total, len(mcpP2.Items), mcpP2.HasMore)
	}

	// Combined filter: actor=mcp & decision=deny (multiples of 15 in 1..45 => 3 items: 45, 30, 15)
	combo := fetch("page=1&page_size=20&actor=mcp&decision=deny")
	if combo.Total != 3 || len(combo.Items) != 3 || combo.HasMore {
		t.Fatalf("unexpected combined filter result: total=%d len=%d has_more=%v", combo.Total, len(combo.Items), combo.HasMore)
	}
	if combo.Items[0].ID != "act-045" || combo.Items[1].ID != "act-030" || combo.Items[2].ID != "act-015" {
		t.Fatalf("unexpected combined filter order: %+v", combo.Items)
	}

	// Legacy limit + offset parameters continue working
	legacy := fetch("limit=5&offset=10")
	if legacy.Total != 45 || legacy.PageSize != 5 || legacy.Offset != 10 || legacy.Page != 3 || len(legacy.Items) != 5 {
		t.Fatalf("unexpected legacy limit+offset result: %+v", legacy)
	}
}

func TestActivityInvestigationFiltersDetailsAndExport(t *testing.T) {
	srv, svc, token := newTestServer(t)
	ctx := context.Background()
	st := svc.Store()

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:     "Audit Target Site",
		Runtime:  "php",
		Endpoint: "http://127.0.0.1:19999/noone.php",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	if _, err := svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopeFileRead, app.ScopeFileWrite},
		AllowedRoots: []string{"/var/www/app"},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission: %v", err)
	}

	if _, err := svc.RotateSiteKeyWithAllOptions(ctx, site.ID, "", "", nil, nil, nil); err != nil {
		t.Fatalf("RotateSiteKeyWithAllOptions: %v", err)
	}
	if _, err := svc.RotateMCPKey(ctx); err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}

	// Trigger high-risk file write and command exec against unreachable endpoint to verify error + params + auth_scope details.
	mcpActor := app.Actor{Type: "mcp", ClientID: app.PlatformMCPClientID, RequestID: "req-mcp-write-77"}
	_, _ = svc.FileWrite(ctx, mcpActor, site.ID, fsmanager.WriteRequest{
		Path:          "/var/www/app/config.php",
		Content:       []byte("<?php echo 'ok';"),
		CreateParents: true,
		Overwrite:     true,
		AllowedRoots:  []string{"/var/www/app"},
	})

	adminCmdActor := app.Actor{Type: "admin", RequestID: "req-cmd-exec-88"}
	_, _ = svc.ExecCommand(ctx, adminCmdActor, site.ID, cmdexec.ExecRequest{
		Cmd:       "uname -a && id",
		Cwd:       "/var/www/app",
		Shell:     "sh",
		TimeoutMS: 5000,
	})

	// Seed deterministic timestamps with sub-second and whole-second precision to verify time range boundaries.
	tBase := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	seeded := []store.ActivityEntry{
		{
			ID:           "act-time-1",
			CreatedAt:    tBase.Add(1 * time.Second).Format(time.RFC3339),
			ActorType:    "mcp",
			ClientID:     app.PlatformMCPClientID,
			RequestID:    "req-search-ALPHA-01",
			Action:       "file.write",
			TargetSiteID: site.ID,
			TargetPath:   "/var/www/app/a.txt",
			Decision:     "allow",
			ResultCode:   "ok",
			Details: &store.ActivityDetails{
				Summary:    "Wrote remote file",
				TargetPath: "/var/www/app/a.txt",
				Params:     map[string]any{"requested_path": "/var/www/app/a.txt", "content_bytes": 12},
				AuthScope: &store.ActivityAuthScope{
					RequiredScope: app.ScopeFileWrite,
					Scopes:        []string{app.ScopeFileRead, app.ScopeFileWrite},
					AllowedRoots:  []string{"/var/www/app"},
				},
				Result:   map[string]any{"bytes_written": 12},
				HighRisk: true,
			},
		},
		{
			ID:           "act-time-2",
			CreatedAt:    tBase.Add(1*time.Second + 500*time.Millisecond).Format(time.RFC3339Nano),
			ActorType:    "mcp",
			ClientID:     app.PlatformMCPClientID,
			RequestID:    "req-search-beta-02",
			Action:       "file.delete",
			TargetSiteID: site.ID,
			TargetPath:   "/var/www/app/old.tmp",
			Decision:     "deny",
			ResultCode:   "permission_denied",
			Details: &store.ActivityDetails{
				Summary:    "File delete denied",
				TargetPath: "/var/www/app/old.tmp",
				Params:     map[string]any{"requested_path": "/var/www/app/old.tmp", "recursive": false},
				AuthScope: &store.ActivityAuthScope{
					RequiredScope: app.ScopeFileWrite,
					Scopes:        []string{app.ScopeFileRead},
					AllowedRoots:  []string{"/var/www/app"},
				},
				Result:   map[string]any{"error_code": "permission_denied"},
				HighRisk: true,
			},
		},
	}
	for _, entry := range seeded {
		if err := st.AppendActivity(ctx, entry); err != nil {
			t.Fatalf("AppendActivity %s: %v", entry.ID, err)
		}
	}

	doGet := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18760"+path, http.NoBody)
		req.Header.Set("X-NoOne-Token", token)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		return rec
	}

	type activityPageResp struct {
		Items   []store.ActivityEntry `json:"items"`
		Total   int                   `json:"total"`
		Actions []string              `json:"actions"`
	}

	// 1. Time range boundary: whole-second `to` must NOT include +500ms record, while `from` at whole-second includes both.
	qRange := url.Values{}
	qRange.Set("from", tBase.Add(1*time.Second).Format(time.RFC3339))
	qRange.Set("to", tBase.Add(1*time.Second).Format(time.RFC3339))
	rec := doGet("/api/activity?" + qRange.Encode())
	if rec.Code != http.StatusOK {
		t.Fatalf("time range status=%d body=%s", rec.Code, rec.Body.String())
	}
	var rangeResp activityPageResp
	if err := json.Unmarshal(rec.Body.Bytes(), &rangeResp); err != nil {
		t.Fatalf("decode range resp: %v", err)
	}
	if rangeResp.Total != 1 || len(rangeResp.Items) != 1 || rangeResp.Items[0].ID != "act-time-1" {
		t.Fatalf("expected only act-time-1 at exact whole-second bound, got %+v", rangeResp.Items)
	}
	if len(rangeResp.Actions) == 0 {
		t.Fatalf("expected non-empty actions list in activity response")
	}

	// Wider time range includes sub-second entry.
	qWide := url.Values{}
	qWide.Set("from", tBase.Add(1*time.Second).Format(time.RFC3339))
	qWide.Set("to", tBase.Add(2*time.Second).Format(time.RFC3339))
	rec = doGet("/api/activity?" + qWide.Encode())
	var wideResp activityPageResp
	if err := json.Unmarshal(rec.Body.Bytes(), &wideResp); err != nil {
		t.Fatalf("decode wide resp: %v", err)
	}
	if wideResp.Total != 2 {
		t.Fatalf("expected 2 entries in wider time window, got %d", wideResp.Total)
	}

	// 2. Invalid time range parameters return 400.
	if bad := doGet("/api/activity?from=not-a-timestamp"); bad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid from timestamp, got %d", bad.Code)
	}
	qInverted := url.Values{}
	qInverted.Set("from", tBase.Add(10*time.Second).Format(time.RFC3339))
	qInverted.Set("to", tBase.Add(1*time.Second).Format(time.RFC3339))
	if bad := doGet("/api/activity?" + qInverted.Encode()); bad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for from > to, got %d", bad.Code)
	}

	// 3. Action exact & prefix filter.
	rec = doGet("/api/activity?action=site.rotate_key")
	var rotResp activityPageResp
	if err := json.Unmarshal(rec.Body.Bytes(), &rotResp); err != nil {
		t.Fatalf("decode rotate resp: %v", err)
	}
	if rotResp.Total != 1 || rotResp.Items[0].Details == nil || !rotResp.Items[0].Details.HighRisk {
		t.Fatalf("expected high-risk details on site.rotate_key, got %+v", rotResp.Items)
	}
	if rotResp.Items[0].Details.Params["credential_ref"] == nil || rotResp.Items[0].Details.AuthScope == nil {
		t.Fatalf("expected credential_ref param and auth_scope on site.rotate_key: %+v", rotResp.Items[0].Details)
	}

	rec = doGet("/api/activity?action=" + url.QueryEscape("file.*"))
	var filePrefixResp activityPageResp
	if err := json.Unmarshal(rec.Body.Bytes(), &filePrefixResp); err != nil {
		t.Fatalf("decode file.* resp: %v", err)
	}
	if filePrefixResp.Total < 3 {
		t.Fatalf("expected at least 3 file.* entries, got %d", filePrefixResp.Total)
	}
	for _, it := range filePrefixResp.Items {
		if !strings.HasPrefix(it.Action, "file.") {
			t.Fatalf("unexpected non-file action in file.* filter: %s", it.Action)
		}
	}

	// 4. Request ID search (case-insensitive substring) + inspect structured details.
	rec = doGet("/api/activity?request_id=alpha-01")
	var reqIDResp activityPageResp
	if err := json.Unmarshal(rec.Body.Bytes(), &reqIDResp); err != nil {
		t.Fatalf("decode request_id resp: %v", err)
	}
	if reqIDResp.Total != 1 || reqIDResp.Items[0].ID != "act-time-1" {
		t.Fatalf("expected act-time-1 for request_id=alpha-01, got %+v", reqIDResp.Items)
	}

	rec = doGet("/api/activity?request_id=req-mcp-write-77")
	var mcpWriteResp activityPageResp
	if err := json.Unmarshal(rec.Body.Bytes(), &mcpWriteResp); err != nil {
		t.Fatalf("decode mcp write resp: %v", err)
	}
	if mcpWriteResp.Total != 1 || mcpWriteResp.Items[0].Details == nil {
		t.Fatalf("expected 1 mcp file.write entry with details, got %+v", mcpWriteResp.Items)
	}
	mwDetails := mcpWriteResp.Items[0].Details
	if !mwDetails.HighRisk || mwDetails.TargetPath != "/var/www/app/config.php" || mwDetails.AuthScope == nil || mwDetails.AuthScope.RequiredScope != app.ScopeFileWrite {
		t.Fatalf("unexpected file.write details: %+v", mwDetails)
	}
	if mwDetails.Params["content_sha256"] == nil || mwDetails.Result["error_code"] == nil {
		t.Fatalf("expected content_sha256 and error_code in file.write details: %+v", mwDetails)
	}

	rec = doGet("/api/activity?request_id=req-cmd-exec-88")
	var cmdResp activityPageResp
	if err := json.Unmarshal(rec.Body.Bytes(), &cmdResp); err != nil {
		t.Fatalf("decode cmd resp: %v", err)
	}
	if cmdResp.Total != 1 || cmdResp.Items[0].Details == nil || cmdResp.Items[0].Details.Params["cmd_summary"] != "uname -a && id" {
		t.Fatalf("expected cmd.exec summary in details, got %+v", cmdResp.Items)
	}

	// 5. Export JSON with active filters.
	expJSON := doGet("/api/activity/export?format=json&actor=mcp&action=" + url.QueryEscape("file.*"))
	if expJSON.Code != http.StatusOK {
		t.Fatalf("export json status=%d body=%s", expJSON.Code, expJSON.Body.String())
	}
	if !strings.Contains(expJSON.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("unexpected json export content-type: %s", expJSON.Header().Get("Content-Type"))
	}
	if !strings.Contains(expJSON.Header().Get("Content-Disposition"), ".json") {
		t.Fatalf("unexpected json export content-disposition: %s", expJSON.Header().Get("Content-Disposition"))
	}
	var exportedDoc struct {
		ExportedAt    string         `json:"exported_at"`
		Filters       map[string]any `json:"filters"`
		Total         int            `json:"total"`
		ExportedCount int            `json:"exported_count"`
		Truncated     bool           `json:"truncated"`
		Items         []struct {
			store.ActivityEntry
			TargetSiteName string `json:"target_site_name"`
		} `json:"items"`
	}
	if err := json.Unmarshal(expJSON.Body.Bytes(), &exportedDoc); err != nil {
		t.Fatalf("decode exported json: %v", err)
	}
	if exportedDoc.ExportedCount != 3 || exportedDoc.Total != 3 || exportedDoc.Truncated {
		t.Fatalf("unexpected exported json counts: %+v", exportedDoc)
	}
	if exportedDoc.Items[0].TargetSiteName != "Audit Target Site" {
		t.Fatalf("expected enriched target_site_name in json export, got %q", exportedDoc.Items[0].TargetSiteName)
	}

	// 6. Export CSV with filter.
	expCSV := doGet("/api/activity/export?format=csv&request_id=req-search-")
	if expCSV.Code != http.StatusOK {
		t.Fatalf("export csv status=%d body=%s", expCSV.Code, expCSV.Body.String())
	}
	if !strings.Contains(expCSV.Header().Get("Content-Type"), "text/csv") {
		t.Fatalf("unexpected csv export content-type: %s", expCSV.Header().Get("Content-Type"))
	}
	rows, err := csv.NewReader(strings.NewReader(expCSV.Body.String())).ReadAll()
	if err != nil {
		t.Fatalf("parse exported csv: %v", err)
	}
	if len(rows) != 3 { // header + 2 seeded entries
		t.Fatalf("expected 3 csv rows (header+2), got %d", len(rows))
	}
	if rows[0][0] != "id" || rows[0][11] != "high_risk" || rows[0][13] != "auth_scope_json" {
		t.Fatalf("unexpected csv header: %+v", rows[0])
	}

	// 7. Invalid export format returns 400.
	if badFmt := doGet("/api/activity/export?format=xml"); badFmt.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid export format, got %d", badFmt.Code)
	}

	// 8. Export action itself is audited.
	rec = doGet("/api/activity?action=activity.export")
	var expAuditResp activityPageResp
	if err := json.Unmarshal(rec.Body.Bytes(), &expAuditResp); err != nil {
		t.Fatalf("decode export audit resp: %v", err)
	}
	if expAuditResp.Total != 2 {
		t.Fatalf("expected 2 activity.export audit entries, got %d", expAuditResp.Total)
	}

	// 9. Broad query `q` searches path, summary, and request ID, and `high_risk=1` returns only high-risk items.
	rec = doGet("/api/activity?q=" + url.QueryEscape("config.php"))
	var qPathResp activityPageResp
	if err := json.Unmarshal(rec.Body.Bytes(), &qPathResp); err != nil {
		t.Fatalf("decode q path resp: %v", err)
	}
	if qPathResp.Total != 1 || qPathResp.Items[0].RequestID != "req-mcp-write-77" {
		t.Fatalf("expected q=config.php to match req-mcp-write-77, got %+v", qPathResp.Items)
	}

	rec = doGet("/api/activity?high_risk=1")
	var hrResp activityPageResp
	if err := json.Unmarshal(rec.Body.Bytes(), &hrResp); err != nil {
		t.Fatalf("decode high_risk resp: %v", err)
	}
	if hrResp.Total < 3 {
		t.Fatalf("expected >= 3 high_risk entries, got %d", hrResp.Total)
	}
	for _, it := range hrResp.Items {
		if it.Details == nil || !it.Details.HighRisk {
			t.Fatalf("non-high-risk entry returned for high_risk=1: %+v", it)
		}
	}

	// 10. Export records q and high_risk filters in both exported JSON and activity.export audit entry.
	expFiltered := doGet("/api/activity/export?format=json&q=" + url.QueryEscape("config.php") + "&high_risk=1")
	if expFiltered.Code != http.StatusOK {
		t.Fatalf("filtered export status=%d body=%s", expFiltered.Code, expFiltered.Body.String())
	}
	var filteredDoc struct {
		Filters       map[string]any `json:"filters"`
		ExportedCount int            `json:"exported_count"`
	}
	if err := json.Unmarshal(expFiltered.Body.Bytes(), &filteredDoc); err != nil {
		t.Fatalf("decode filtered export json: %v", err)
	}
	if filteredDoc.Filters["q"] != "config.php" || filteredDoc.Filters["high_risk"] != true {
		t.Fatalf("exported JSON filters = %+v, want q=config.php and high_risk=true", filteredDoc.Filters)
	}
	if filteredDoc.ExportedCount != 1 {
		t.Fatalf("filtered export count = %d, want 1", filteredDoc.ExportedCount)
	}
	auditRec := doGet("/api/activity?action=activity.export&limit=1")
	var latestExpAudit activityPageResp
	if err := json.Unmarshal(auditRec.Body.Bytes(), &latestExpAudit); err != nil {
		t.Fatalf("decode latest export audit: %v", err)
	}
	if len(latestExpAudit.Items) == 0 || latestExpAudit.Items[0].Details == nil {
		t.Fatalf("missing activity.export audit item: %+v", latestExpAudit)
	}
	auditFilters, _ := latestExpAudit.Items[0].Details.Params["filters"].(map[string]any)
	if auditFilters["q"] != "config.php" || auditFilters["high_risk"] != true {
		t.Fatalf("activity.export audit params.filters = %+v, want q=config.php and high_risk=true", auditFilters)
	}
}
