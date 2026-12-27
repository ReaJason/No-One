package webapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"noone/internal/app"
	"noone/internal/mcpserver"
	"noone/internal/store"
	"noone/internal/webapi"
)

type stubWindowManager struct {
	openOrder      []string
	openSet        map[string]bool
	closedIDs      []string
	siteChangedIDs []string
	lastTitle      string
	lastTab        string
	focusMainHit   int
}

func (s *stubWindowManager) NotifySitesChanged(siteID string) {
	s.siteChangedIDs = append(s.siteChangedIDs, siteID)
}

func (s *stubWindowManager) CloseSiteWindow(siteID string) {
	if s.openSet != nil {
		delete(s.openSet, siteID)
	}
	s.closedIDs = append(s.closedIDs, siteID)
}

func (s *stubWindowManager) OpenSiteWindow(siteID, title, tab, _ string) (bool, error) {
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
	svc, err := app.Open(app.Options{
		WorkspaceDir: wsDir,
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
		{runtime: "dotnet", filename: "noone.aspx", marker: "Page_Load"},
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
	_, _ = wm.OpenSiteWindow(site.ID, "Disposable PHP [PHP] — NoOne", "", "")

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

func TestSiteProxyConfigAPIAndPlaintext(t *testing.T) {
	srv, svc, token := newTestServer(t)
	handler := srv.Handler()

	// Create site with authenticated SOCKS5 proxy: SQLite and API store and return full proxy_url verbatim.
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
	wantProxy := "socks5://alice:supersecretpass@127.0.0.1:1080"
	if createResp.Site.ProxyURL != wantProxy || !createResp.Site.ProxyHasAuth || createResp.Site.ProxyDisplay != wantProxy {
		t.Fatalf("unexpected proxy fields on create: %+v", createResp.Site)
	}

	// Verify VACUUM INTO export preserves full plaintext proxy URL.
	exportPath, err := svc.ExportDatabase(context.Background(), "")
	if err != nil {
		t.Fatalf("export database: %v", err)
	}
	exportedBytes, err := os.ReadFile(exportPath)
	if err != nil {
		t.Fatalf("read exported db: %v", err)
	}
	if !bytes.Contains(exportedBytes, []byte("supersecretpass")) {
		t.Fatalf("exported SQLite database missing plaintext proxy password")
	}

	// Updating site name without changing proxy_url preserves full proxy URL and proxy_has_auth.
	req = httptest.NewRequest(
		http.MethodPatch,
		"http://127.0.0.1:18760/api/sites/"+createResp.Site.ID,
		bytes.NewBufferString(`{"name":"Renamed Proxied PHP"}`),
	)
	req.Host = "127.0.0.1:18760"
	req.Header.Set("X-NoOne-Token", token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"proxy_has_auth":true`) || !strings.Contains(rec.Body.String(), wantProxy) {
		t.Fatalf("expected full proxy_url preserved on rename: %d %s", rec.Code, rec.Body.String())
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

func TestOpenSiteWindowAcceptsAllFrontendSiteTabsAndMissingAssetsReturn404(t *testing.T) {
	srv, svc, token := newTestServer(t)
	handler := srv.Handler()

	site, err := svc.CreateSite(context.Background(), app.CreateSiteInput{
		Name:    "Tab Contract Site",
		Runtime: "nodejs",
	})
	if err != nil {
		t.Fatalf("create site: %v", err)
	}

	typesSrc, err := os.ReadFile(filepath.Join("..", "..", "frontend", "src", "types", "site.ts"))
	if err != nil {
		t.Fatalf("read frontend/src/types/site.ts: %v", err)
	}
	blockRe := regexp.MustCompile(`(?s)export type SiteTab\s*=\s*(.*?);`)
	match := blockRe.FindSubmatch(typesSrc)
	if len(match) < 2 {
		t.Fatal("failed to locate SiteTab union in frontend/src/types/site.ts")
	}
	tabRe := regexp.MustCompile(`'([a-z_]+)'`)
	tabMatches := tabRe.FindAllSubmatch(match[1], -1)
	if len(tabMatches) == 0 {
		t.Fatal("SiteTab union contained no literals")
	}

	for _, tm := range tabMatches {
		tab := string(tm[1])
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/windows/site/"+site.ID, bytes.NewBufferString(`{"tab":"`+tab+`"}`))
		req.Host = "127.0.0.1:18760"
		req.Header.Set("X-NoOne-Token", token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST /api/windows/site/{id} tab=%q status = %d, want 200 (body=%s)", tab, rec.Code, rec.Body.String())
		}
	}

	// Missing JS/CSS static assets must return 404 rather than SPA HTML fallback.
	for _, missingPath := range []string{"/assets/LocalDataView-missing.js", "/assets/index-missing.css", "/chunk.js"} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18760"+missingPath, http.NoBody)
		req.Host = "127.0.0.1:18760"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s status = %d, want 404 (content-type=%q)", missingPath, rec.Code, rec.Header().Get("Content-Type"))
		}
	}
}

func TestSiteConnectionFailureTransitionsConnectedToOfflineAndNotifiesWindows(t *testing.T) {
	srv, svc, token := newTestServer(t)
	wm := &stubWindowManager{}
	srv.SetWindowManager(wm)
	handler := srv.Handler()
	ctx := context.Background()

	// Allocate and immediately close a loopback listener so the endpoint reliably refuses connections.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen free port: %v", err)
	}
	deadAddr := ln.Addr().String()
	_ = ln.Close()

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:     "Flaky Site",
		Runtime:  "php",
		Endpoint: "http://" + deadAddr + "/noone.php",
	})
	if err != nil {
		t.Fatalf("create site: %v", err)
	}

	// Simulate a previously connected site.
	connAt := "2026-12-10T08:00:00Z"
	if err := svc.Store().RecordSiteConnectionResult(ctx, site.ID, site.Endpoint, &connAt, ""); err != nil {
		t.Fatalf("record initial connection: %v", err)
	}

	getListSite := func() (string, string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18760/api/sites?include_archived=1", http.NoBody)
		req.Host = "127.0.0.1:18760"
		req.Header.Set("X-NoOne-Token", token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/sites status=%d body=%s", rec.Code, rec.Body.String())
		}
		var payload struct {
			Sites []struct {
				ID        string `json:"id"`
				Status    string `json:"status"`
				LastError string `json:"last_error"`
			} `json:"sites"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode /api/sites: %v", err)
		}
		for _, item := range payload.Sites {
			if item.ID == site.ID {
				return item.Status, item.LastError
			}
		}
		t.Fatalf("site %s missing from /api/sites", site.ID)
		return "", ""
	}

	if status, lastErr := getListSite(); status != "connected" || lastErr != "" {
		t.Fatalf("initial site list status=%q last_error=%q, want connected and empty", status, lastErr)
	}

	for _, path := range []string{"/api/sites/" + site.ID + "/connect", "/api/sites/" + site.ID + "/check"} {
		// Reset back to connected before each endpoint failure check.
		if err := svc.Store().RecordSiteConnectionResult(ctx, site.ID, site.Endpoint, &connAt, ""); err != nil {
			t.Fatalf("reset connected state for %s: %v", path, err)
		}
		wm.siteChangedIDs = nil

		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760"+path, http.NoBody)
		req.Host = "127.0.0.1:18760"
		req.Header.Set("X-NoOne-Token", token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code == http.StatusOK {
			t.Fatalf("POST %s unexpectedly succeeded: %s", path, rec.Body.String())
		}

		status, lastErr := getListSite()
		if status != "offline" || lastErr == "" {
			t.Fatalf("after failed POST %s: status=%q last_error=%q, want offline with non-empty last_error", path, status, lastErr)
		}
		if len(wm.siteChangedIDs) == 0 || wm.siteChangedIDs[len(wm.siteChangedIDs)-1] != site.ID {
			t.Fatalf("after failed POST %s: window notifier got %v, want notification for %s", path, wm.siteChangedIDs, site.ID)
		}
	}

	// Precheck failure (e.g. local PSK missing) on a previously connected site must also transition to offline and notify windows.
	if err := svc.Store().RecordSiteConnectionResult(ctx, site.ID, site.Endpoint, &connAt, ""); err != nil {
		t.Fatalf("reset connected state for credential_missing check: %v", err)
	}
	if err := svc.DeleteSiteCredential(ctx, site.ID); err != nil {
		t.Fatalf("delete site credential: %v", err)
	}
	wm.siteChangedIDs = nil

	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/sites/"+site.ID+"/check", http.NoBody)
	req.Host = "127.0.0.1:18760"
	req.Header.Set("X-NoOne-Token", token)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusPreconditionFailed {
		t.Fatalf("POST /check with missing credential status=%d body=%s, want 412", rec.Code, rec.Body.String())
	}
	if status, lastErr := getListSite(); status != "offline" || lastErr != "credential_missing" {
		t.Fatalf("after credential_missing POST /check: status=%q last_error=%q, want offline / credential_missing", status, lastErr)
	}
	if len(wm.siteChangedIDs) == 0 || wm.siteChangedIDs[len(wm.siteChangedIDs)-1] != site.ID {
		t.Fatalf("after credential_missing POST /check: window notifier got %v, want notification for %s", wm.siteChangedIDs, site.ID)
	}
}
