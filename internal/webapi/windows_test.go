package webapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"noone/internal/app"
	"noone/internal/mcpserver"
	"noone/internal/secrets"
	"noone/internal/store"
	"noone/internal/webapi"
)

type stubWindowManager struct {
	openOrder    []string
	openSet      map[string]bool
	closedIDs    []string
	lastTitle    string
	lastTab      string
	focusMainHit int
}

func (s *stubWindowManager) CloseSiteWindow(siteID string) {
	if s.openSet != nil {
		delete(s.openSet, siteID)
	}
	s.closedIDs = append(s.closedIDs, siteID)
}

func (s *stubWindowManager) OpenSiteWindow(siteID, title, tab string) (bool, error) {
	if s.openSet == nil {
		s.openSet = make(map[string]bool)
	}
	s.lastTitle = title
	s.lastTab = tab
	if s.openSet[siteID] {
		return true, nil
	}
	s.openSet[siteID] = true
	s.openOrder = append(s.openOrder, siteID)
	return false, nil
}

func (s *stubWindowManager) FocusMainWindow() error {
	s.focusMainHit++
	return nil
}

func (s *stubWindowManager) OpenSiteIDs() []string {
	out := make([]string, 0, len(s.openOrder))
	for _, id := range s.openOrder {
		if s.openSet[id] {
			out = append(out, id)
		}
	}
	return out
}

func newTestServer(t *testing.T) (*webapi.Server, *app.Service, string) {
	t.Helper()
	wsDir := t.TempDir()
	secStore, err := secrets.NewFileStore(wsDir + "/keyring")
	if err != nil {
		t.Fatalf("new file secret store: %v", err)
	}
	svc, err := app.Open(app.Options{
		WorkspaceDir: wsDir,
		SecretStore:  secStore,
	})
	if err != nil {
		t.Fatalf("open app: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	mcpSrv := mcpserver.New(svc)
	staticFS := fstest.MapFS{
		"index.html": &fstest.MapFile{
			Data: []byte("<!doctype html><html><head><title>NoOne</title></head><body>ok</body></html>"),
		},
	}
	token := "test-session-token-123"
	srv := webapi.NewWithToken(svc, mcpSrv, staticFS, "", token)
	return srv, svc, token
}

func TestWindowEndpointsAndSiteSPARoute(t *testing.T) {
	srv, svc, token := newTestServer(t)
	handler := srv.Handler()

	site, err := svc.CreateSite(context.Background(), app.CreateSiteInput{
		Name:    "Lab PHP",
		Runtime: "php",
	})
	if err != nil {
		t.Fatalf("create site: %v", err)
	}

	// 1. SPA route /sites/{id} injects session token meta and cookie
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18760/sites/"+site.ID, http.NoBody)
	req.Host = "127.0.0.1:18760"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /sites/{id} status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `<meta name="noone-token" content="`+token+`" />`) {
		t.Fatalf("GET /sites/{id} missing injected session token meta: %s", rec.Body.String())
	}

	// 2. Unauthenticated POST /api/windows/site/{id} is rejected with 401
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/windows/site/"+site.ID, http.NoBody)
	req.Host = "127.0.0.1:18760"
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth POST /api/windows/site status = %d, want 401", rec.Code)
	}

	// 3. Headless mode returns mode=browser and desktop_mode=false
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18760/api/workspace", http.NoBody)
	req.Host = "127.0.0.1:18760"
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	var ws map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &ws); err != nil {
		t.Fatalf("decode workspace: %v", err)
	}
	if ws["desktop_mode"] != false {
		t.Fatalf("expected desktop_mode=false in headless mode, got %v", ws["desktop_mode"])
	}

	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/windows/site/"+site.ID, bytes.NewBufferString(`{"tab":"diagnostics"}`))
	req.Host = "127.0.0.1:18760"
	req.Header.Set("X-NoOne-Token", token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("headless open site window status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var openResp map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &openResp)
	if openResp["mode"] != "browser" || openResp["url"] != "/sites/"+site.ID+"?tab=diagnostics" {
		t.Fatalf("unexpected headless open response: %+v", openResp)
	}

	// 4. Desktop mode uses WindowManager, deduplicates existing window, and validates tab/site
	wm := &stubWindowManager{}
	srv.SetWindowManager(wm)

	// Invalid tab -> 400
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/windows/site/"+site.ID, bytes.NewBufferString(`{"tab":"invalid"}`))
	req.Host = "127.0.0.1:18760"
	req.Header.Set("X-NoOne-Token", token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid tab status = %d, want 400", rec.Code)
	}

	// Unknown site -> 404
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/windows/site/site_missing", http.NoBody)
	req.Host = "127.0.0.1:18760"
	req.Header.Set("X-NoOne-Token", token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing site status = %d, want 404", rec.Code)
	}

	// First desktop open -> focused_existing=false
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/windows/site/"+site.ID, bytes.NewBufferString(`{"tab":"files"}`))
	req.Host = "127.0.0.1:18760"
	req.Header.Set("X-NoOne-Token", token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("desktop open status = %d, body = %s", rec.Code, rec.Body.String())
	}
	openResp = map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &openResp)
	if openResp["mode"] != "desktop" || openResp["focused_existing"] != false {
		t.Fatalf("unexpected first desktop open response: %+v", openResp)
	}
	if wm.lastTitle != "Lab PHP [PHP] — NoOne" || wm.lastTab != "files" {
		t.Fatalf("unexpected window manager call: title=%q tab=%q", wm.lastTitle, wm.lastTab)
	}

	// Second desktop open -> focused_existing=true
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/windows/site/"+site.ID, http.NoBody)
	req.Host = "127.0.0.1:18760"
	req.Header.Set("X-NoOne-Token", token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	openResp = map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &openResp)
	if openResp["focused_existing"] != true {
		t.Fatalf("expected focused_existing=true on second open, got %+v", openResp)
	}

	// GET /api/windows lists open site IDs
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18760/api/windows", http.NoBody)
	req.Host = "127.0.0.1:18760"
	req.Header.Set("X-NoOne-Token", token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	var winStatus struct {
		DesktopMode bool     `json:"desktop_mode"`
		OpenSiteIDs []string `json:"open_site_ids"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &winStatus)
	if !winStatus.DesktopMode || len(winStatus.OpenSiteIDs) != 1 || winStatus.OpenSiteIDs[0] != site.ID {
		t.Fatalf("unexpected GET /api/windows: %+v", winStatus)
	}

	// POST /api/windows/main focuses main window
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/windows/main", http.NoBody)
	req.Host = "127.0.0.1:18760"
	req.Header.Set("X-NoOne-Token", token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || wm.focusMainHit != 1 {
		t.Fatalf("POST /api/windows/main code=%d hits=%d", rec.Code, wm.focusMainHit)
	}
}

func TestGenerateScriptSupportsRuntimeSwitching(t *testing.T) {
	srv, svc, token := newTestServer(t)
	handler := srv.Handler()

	site, err := svc.CreateSite(context.Background(), app.CreateSiteInput{
		Name:    "Polyglot Site",
		Runtime: "java",
	})
	if err != nil {
		t.Fatalf("create site: %v", err)
	}

	cases := []struct {
		runtime  string
		filename string
		marker   string
	}{
		{runtime: "java", filename: "noone.jsp", marker: "NN_PSK_HEX"},
		{runtime: "php", filename: "noone.php", marker: "<?php"},
		{runtime: "nodejs", filename: "noone-middleware.js", marker: "NOONE_PSK_HEX"},
		{runtime: "dotnet", filename: "NoOneMiddleware.cs", marker: "UseNoOneManagement"},
	}

	for _, tc := range cases {
		req := httptest.NewRequest(
			http.MethodPost,
			"http://127.0.0.1:18760/api/sites/"+site.ID+"/script",
			bytes.NewBufferString(`{"runtime":"`+tc.runtime+`"}`),
		)
		req.Host = "127.0.0.1:18760"
		req.Header.Set("X-NoOne-Token", token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("generate %s script status=%d body=%s", tc.runtime, rec.Code, rec.Body.String())
		}
		var gen struct {
			Runtime  string `json:"runtime"`
			Filename string `json:"filename"`
			Content  string `json:"content"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &gen); err != nil {
			t.Fatalf("decode %s script: %v", tc.runtime, err)
		}
		if gen.Runtime != tc.runtime || gen.Filename != tc.filename || !strings.Contains(gen.Content, tc.marker) {
			t.Fatalf("unexpected %s script output: runtime=%q filename=%q", tc.runtime, gen.Runtime, gen.Filename)
		}

		updated, err := svc.GetSite(context.Background(), site.ID)
		if err != nil {
			t.Fatalf("reload site: %v", err)
		}
		if updated.Runtime != tc.runtime {
			t.Fatalf("expected persisted site.Runtime=%q, got %q", tc.runtime, updated.Runtime)
		}
	}
}

func TestDeleteSiteCascadesSecretAndClosesWindow(t *testing.T) {
	srv, svc, token := newTestServer(t)
	wm := &stubWindowManager{}
	srv.SetWindowManager(wm)
	handler := srv.Handler()

	site, err := svc.CreateSite(context.Background(), app.CreateSiteInput{
		Name:    "Disposable PHP",
		Runtime: "php",
	})
	if err != nil {
		t.Fatalf("create site: %v", err)
	}
	if _, err := svc.SetMCPSitePermission(context.Background(), site.ID, app.MCPSitePermissionInput{
		Scopes:       []string{"file:read"},
		AllowedRoots: []string{"/sandbox"},
	}); err != nil {
		t.Fatalf("set mcp permission: %v", err)
	}
	_, _ = wm.OpenSiteWindow(site.ID, "Disposable PHP [PHP] — NoOne", "")

	// Unauthenticated DELETE rejected
	req := httptest.NewRequest(http.MethodDelete, "http://127.0.0.1:18760/api/sites/"+site.ID, http.NoBody)
	req.Host = "127.0.0.1:18760"
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauth DELETE status = %d, want 401", rec.Code)
	}

	// Authenticated DELETE removes site, cascades MCP permissions, closes open window, logs audit
	req = httptest.NewRequest(http.MethodDelete, "http://127.0.0.1:18760/api/sites/"+site.ID, http.NoBody)
	req.Host = "127.0.0.1:18760"
	req.Header.Set("X-NoOne-Token", token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/sites/{id} status = %d, body = %s", rec.Code, rec.Body.String())
	}

	if _, err := svc.GetSite(context.Background(), site.ID); err == nil {
		t.Fatalf("expected deleted site to be missing")
	}
	perms, err := svc.ListMCPSitePermissions(context.Background())
	if err != nil {
		t.Fatalf("list mcp permissions: %v", err)
	}
	for _, p := range perms {
		if p.SiteID == site.ID {
			t.Fatalf("expected MCP permission for deleted site to cascade-delete")
		}
	}
	if len(wm.closedIDs) != 1 || wm.closedIDs[0] != site.ID {
		t.Fatalf("expected CloseSiteWindow(%q), got %+v", site.ID, wm.closedIDs)
	}
	if len(wm.OpenSiteIDs()) != 0 {
		t.Fatalf("expected no open windows remaining, got %+v", wm.OpenSiteIDs())
	}

	// Deleting again returns 404
	req = httptest.NewRequest(http.MethodDelete, "http://127.0.0.1:18760/api/sites/"+site.ID, http.NoBody)
	req.Host = "127.0.0.1:18760"
	req.Header.Set("X-NoOne-Token", token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("second DELETE status = %d, want 404", rec.Code)
	}

	// Activity log preserves site.delete record
	acts, err := svc.ListActivityFiltered(context.Background(), store.ActivityFilter{SiteID: site.ID, Limit: 20})
	if err != nil {
		t.Fatalf("list activity: %v", err)
	}
	foundDelete := false
	for _, a := range acts {
		if a.Action == "site.delete" && a.Decision == "allow" {
			foundDelete = true
			break
		}
	}
	if !foundDelete {
		t.Fatalf("expected site.delete activity entry for %s", site.ID)
	}
}

func TestSiteProxyConfigAPIAndRedaction(t *testing.T) {
	srv, svc, token := newTestServer(t)
	handler := srv.Handler()

	// Create site with authenticated SOCKS5 proxy: SQLite must store credential-free proxy_url + proxy_has_auth=true!
	req := httptest.NewRequest(
		http.MethodPost,
		"http://127.0.0.1:18760/api/sites",
		bytes.NewBufferString(`{"name":"Proxied PHP","runtime":"php","endpoint":"http://10.0.0.5/noone.php","proxy_url":"socks5://alice:supersecretpass@127.0.0.1:1080"}`),
	)
	req.Host = "127.0.0.1:18760"
	req.Header.Set("X-NoOne-Token", token)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create site with proxy status=%d body=%s", rec.Code, rec.Body.String())
	}
	var createResp struct {
		Site struct {
			ID           string `json:"id"`
			ProxyURL     string `json:"proxy_url"`
			ProxyHasAuth bool   `json:"proxy_has_auth"`
			ProxyDisplay string `json:"proxy_display"`
		} `json:"site"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &createResp)
	if createResp.Site.ProxyURL != "socks5://127.0.0.1:1080" || !createResp.Site.ProxyHasAuth || createResp.Site.ProxyDisplay != "socks5://127.0.0.1:1080" {
		t.Fatalf("unexpected proxy fields on create: %+v", createResp.Site)
	}
	if strings.Contains(rec.Body.String(), "supersecretpass") {
		t.Fatalf("proxy password leaked in API response: %s", rec.Body.String())
	}

	// Verify VACUUM INTO export contains ZERO plaintext proxy password!
	exportPath, err := svc.ExportDatabase(context.Background(), "")
	if err != nil {
		t.Fatalf("export database: %v", err)
	}
	exportedBytes, err := os.ReadFile(exportPath)
	if err != nil {
		t.Fatalf("read exported db: %v", err)
	}
	if bytes.Contains(exportedBytes, []byte("supersecretpass")) {
		t.Fatalf("plaintext proxy password leaked into exported SQLite database!")
	}

	// Updating site name while passing back credential-free proxy_url preserves stored proxy_has_auth
	req = httptest.NewRequest(
		http.MethodPatch,
		"http://127.0.0.1:18760/api/sites/"+createResp.Site.ID,
		bytes.NewBufferString(`{"name":"Renamed Proxied PHP","proxy_url":"socks5://127.0.0.1:1080"}`),
	)
	req.Host = "127.0.0.1:18760"
	req.Header.Set("X-NoOne-Token", token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"proxy_has_auth":true`) {
		t.Fatalf("expected proxy_has_auth preserved on same-host update: %d %s", rec.Code, rec.Body.String())
	}

	// Reject invalid proxy URL with 400 invalid_proxy
	req = httptest.NewRequest(
		http.MethodPatch,
		"http://127.0.0.1:18760/api/sites/"+createResp.Site.ID,
		bytes.NewBufferString(`{"proxy_url":"ftp://127.0.0.1:21"}`),
	)
	req.Host = "127.0.0.1:18760"
	req.Header.Set("X-NoOne-Token", token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"invalid_proxy"`) {
		t.Fatalf("expected 400 invalid_proxy, got %d body=%s", rec.Code, rec.Body.String())
	}

	// Switching to a different proxy host without userinfo clears proxy_has_auth
	req = httptest.NewRequest(
		http.MethodPatch,
		"http://127.0.0.1:18760/api/sites/"+createResp.Site.ID,
		bytes.NewBufferString(`{"proxy_url":"http://127.0.0.1:8080"}`),
	)
	req.Host = "127.0.0.1:18760"
	req.Header.Set("X-NoOne-Token", token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"proxy_display":"http://127.0.0.1:8080"`) || !strings.Contains(rec.Body.String(), `"proxy_has_auth":false`) {
		t.Fatalf("update HTTP proxy failed: %d body=%s", rec.Code, rec.Body.String())
	}

	// Clearing proxy removes proxy_display and proxy_has_auth
	req = httptest.NewRequest(
		http.MethodPatch,
		"http://127.0.0.1:18760/api/sites/"+createResp.Site.ID,
		bytes.NewBufferString(`{"proxy_url":""}`),
	)
	req.Host = "127.0.0.1:18760"
	req.Header.Set("X-NoOne-Token", token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `"proxy_display"`) {
		t.Fatalf("clear proxy failed: %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestSnapshotListOmitsBodyAndAtomicUpdatesPreserveRuntimeStatus(t *testing.T) {
	srv, svc, token := newTestServer(t)
	handler := srv.Handler()
	ctx := context.Background()

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:     "Status Safety Site",
		Runtime:  "php",
		Endpoint: "http://127.0.0.1:28081/noone.php",
	})
	if err != nil {
		t.Fatalf("create site: %v", err)
	}

	// Record a connected timestamp & snapshot directly in store
	connAt := "2026-12-10T08:00:00Z"
	if err := svc.Store().RecordSiteConnectionResult(ctx, site.ID, site.Endpoint, &connAt, ""); err != nil {
		t.Fatalf("record connection: %v", err)
	}
	run, _, err := svc.Store().StartCollectionRun(ctx, store.CollectionRun{
		ID:        "run_test_1",
		SiteID:    site.ID,
		StartedAt: connAt,
	})
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	if err := svc.Store().CompleteCollectionRun(ctx, store.Snapshot{
		RunID:            run.ID,
		SiteID:           site.ID,
		ObservedAt:       connAt,
		ReceivedAt:       connAt,
		SchemaVersion:    "1.0",
		CollectorVersion: "1.0.0",
		Runtime:          "php",
		SummaryText:      "run_id=run_test_1 summary",
		BodyJSON:         `{"host":{"hostname":"demo-host"}}`,
	}, store.ActivityEntry{
		ID:           "act_1",
		CreatedAt:    connAt,
		ActorType:    "admin",
		RequestID:    "req_1",
		Action:       "diag.collect",
		TargetSiteID: site.ID,
		Decision:     "allow",
		ResultCode:   "ok",
	}); err != nil {
		t.Fatalf("complete run: %v", err)
	}

	// 1. UpdateSiteConfig & Archive/Unarchive must preserve last_connected_at!
	newName := "Renamed Safely"
	if _, err := svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Name: &newName}); err != nil {
		t.Fatalf("update site: %v", err)
	}
	if _, err := svc.ArchiveSite(ctx, site.ID); err != nil {
		t.Fatalf("archive site: %v", err)
	}
	if _, err := svc.UnarchiveSite(ctx, site.ID); err != nil {
		t.Fatalf("unarchive site: %v", err)
	}
	reloaded, err := svc.GetSite(ctx, site.ID)
	if err != nil {
		t.Fatalf("get site: %v", err)
	}
	if reloaded.LastConnectedAt == nil || *reloaded.LastConnectedAt != connAt {
		t.Fatalf("expected last_connected_at=%q preserved across atomic updates, got %v", connAt, reloaded.LastConnectedAt)
	}

	// 2. GET /api/sites/{id} omits unused latest_snapshot and latest_run
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18760/api/sites/"+site.ID, http.NoBody)
	req.Host = "127.0.0.1:18760"
	req.Header.Set("X-NoOne-Token", token)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/sites/{id} status=%d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), `"latest_snapshot"`) || strings.Contains(rec.Body.String(), `"latest_run"`) {
		t.Fatalf("GET /api/sites/{id} should omit unused latest_snapshot/latest_run: %s", rec.Body.String())
	}

	// 3. GET /api/sites/{id}/snapshots omits body_json; GET /api/sites/{id}/snapshots/{runId} includes it
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18760/api/sites/"+site.ID+"/snapshots", http.NoBody)
	req.Host = "127.0.0.1:18760"
	req.Header.Set("X-NoOne-Token", token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET snapshots list status=%d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), `"body_json"`) || !strings.Contains(rec.Body.String(), `"summary_text"`) {
		t.Fatalf("GET snapshots list should return summary_text without body_json: %s", rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18760/api/sites/"+site.ID+"/snapshots/"+run.ID, http.NoBody)
	req.Host = "127.0.0.1:18760"
	req.Header.Set("X-NoOne-Token", token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `demo-host`) {
		t.Fatalf("GET single snapshot should return full body_json: %d %s", rec.Code, rec.Body.String())
	}
}
