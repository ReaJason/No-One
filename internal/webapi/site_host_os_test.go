package webapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"noone/internal/app"
	"noone/internal/comm/handshake"
	"noone/internal/mcpserver"
	"noone/internal/store"
	"noone/internal/webapi"
)

func TestSitesAPIProjectsHostOSFromLatestSnapshotOrCapabilities(t *testing.T) {
	wsDir := t.TempDir()
	svc, err := app.Open(app.Options{WorkspaceDir: wsDir})
	if err != nil {
		t.Fatalf("open app: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	ctx := context.Background()
	pendingSite, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:    "Pending Site",
		Runtime: "java",
	})
	if err != nil {
		t.Fatalf("create pending site: %v", err)
	}
	capOnlySite, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:    "Handshake Only Site",
		Runtime: "dotnet",
	})
	if err != nil {
		t.Fatalf("create cap-only site: %v", err)
	}
	snapSite, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:    "Snapshot Site",
		Runtime: "php",
	})
	if err != nil {
		t.Fatalf("create snapshot site: %v", err)
	}

	st, err := store.Open(filepath.Join(wsDir, "noone.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	if err := st.UpdateSiteCapabilities(ctx, capOnlySite.ID, &handshake.EndpointCapabilities{
		Status: "ok",
		Runtime: handshake.RuntimeInfo{
			Language: "dotnet",
			Version:  "8.0.0",
			OS:       "Microsoft Windows NT 10.0.20348.0",
			Arch:     "amd64",
			PathSep:  `\`,
		},
	}); err != nil {
		t.Fatalf("update capOnlySite capabilities: %v", err)
	}

	if err := st.UpdateSiteCapabilities(ctx, snapSite.ID, &handshake.EndpointCapabilities{
		Status: "ok",
		Runtime: handshake.RuntimeInfo{
			Language: "php",
			Version:  "8.3.0",
			OS:       "Linux",
			Arch:     "amd64",
			PathSep:  "/",
		},
	}); err != nil {
		t.Fatalf("update snapSite capabilities: %v", err)
	}

	now := time.Now().UTC()
	olderAt := now.Add(-time.Minute).Format(time.RFC3339Nano)
	newerAt := now.Format(time.RFC3339Nano)

	for _, rec := range []struct {
		runID    string
		at       string
		bodyJSON string
	}{
		{
			runID:    "run-old",
			at:       olderAt,
			bodyJSON: `{"host":{"os_family":"linux","os_name":"Linux","os_version":"5.15.0","arch":"amd64"},"runtime":{"language":"php","language_version":"8.2.1","sapi_or_host":"cli"}}`,
		},
		{
			runID:    "run-new",
			at:       newerAt,
			bodyJSON: `{"host":{"os_family":"linux","os_name":"Debian GNU/Linux 12 (bookworm)","os_version":"6.8.0-45-generic","kernel_version":"6.8.0-45-generic","arch":"arm64"},"container":{"is_container":true,"runtime":"docker","k8s_detected":false},"runtime":{"language":"php","language_version":"8.3.6","sapi_or_host":"fpm-fcgi"}}`,
		},
	} {
		if _, _, err := st.StartCollectionRun(ctx, store.CollectionRun{
			ID:        rec.runID,
			SiteID:    snapSite.ID,
			ClientID:  "test",
			Status:    "running",
			StartedAt: rec.at,
		}); err != nil {
			t.Fatalf("start run %s: %v", rec.runID, err)
		}
		if err := st.CompleteCollectionRun(ctx, store.Snapshot{
			RunID:            rec.runID,
			SiteID:           snapSite.ID,
			ObservedAt:       rec.at,
			ReceivedAt:       rec.at,
			SchemaVersion:    "1.0",
			CollectorVersion: "1.0.0",
			Runtime:          "php",
			SummaryText:      "ok",
			BodyJSON:         rec.bodyJSON,
		}, store.ActivityEntry{
			ID:           "act-" + rec.runID,
			CreatedAt:    rec.at,
			ActorType:    "admin",
			ClientID:     "test",
			RequestID:    "req-" + rec.runID,
			Action:       "diag.collect",
			TargetSiteID: snapSite.ID,
			Decision:     "allow",
			ResultCode:   "ok",
		}); err != nil {
			t.Fatalf("complete run %s: %v", rec.runID, err)
		}
	}

	mcpSrv := mcpserver.New(svc)
	staticFS := fstest.MapFS{
		"index.html": &fstest.MapFile{
			Data: []byte("<!doctype html><html><head><title>NoOne</title></head><body>ok</body></html>"),
		},
	}
	token := "test-session-token-host-os"
	srv := webapi.NewWithToken(svc, mcpSrv, staticFS, "", token)
	h := srv.Handler()

	rec := doAuthedJSON(t, h, token, http.MethodGet, "/api/sites", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/sites = %d: %s", rec.Code, rec.Body.String())
	}

	var listBody struct {
		Sites []struct {
			ID          string                 `json:"id"`
			HostOS      *store.SiteHostOS      `json:"host_os"`
			RuntimeInfo *store.SiteRuntimeInfo `json:"runtime_info"`
		} `json:"sites"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listBody); err != nil {
		t.Fatalf("decode sites: %v", err)
	}

	byID := make(map[string]*store.SiteHostOS, len(listBody.Sites))
	rtByID := make(map[string]*store.SiteRuntimeInfo, len(listBody.Sites))
	for _, s := range listBody.Sites {
		byID[s.ID] = s.HostOS
		rtByID[s.ID] = s.RuntimeInfo
	}

	if byID[pendingSite.ID] != nil || rtByID[pendingSite.ID] != nil {
		t.Fatalf("expected nil host_os and runtime_info for unconnected site, got host=%+v rt=%+v", byID[pendingSite.ID], rtByID[pendingSite.ID])
	}

	capOS := byID[capOnlySite.ID]
	if capOS == nil || capOS.OSFamily != "windows" || capOS.OSName != "Microsoft Windows NT 10.0.20348.0" || capOS.Arch != "amd64" {
		t.Fatalf("unexpected capabilities fallback host_os: %+v", capOS)
	}
	capRT := rtByID[capOnlySite.ID]
	if capRT == nil || capRT.Version != "8.0.0" {
		t.Fatalf("unexpected capabilities fallback runtime_info: %+v", capRT)
	}

	snapOS := byID[snapSite.ID]
	if snapOS == nil || snapOS.OSFamily != "linux" || snapOS.OSName != "Debian GNU/Linux 12 (bookworm)" || snapOS.OSVersion != "6.8.0-45-generic" || snapOS.Arch != "arm64" || !snapOS.IsContainer || snapOS.ContainerRuntime != "docker" {
		t.Fatalf("unexpected latest snapshot host_os: %+v", snapOS)
	}
	snapRT := rtByID[snapSite.ID]
	if snapRT == nil || snapRT.Version != "8.3.6" || snapRT.SAPIOrHost != "fpm-fcgi" {
		t.Fatalf("unexpected latest snapshot runtime_info: %+v", snapRT)
	}

	singleRec := doAuthedJSON(t, h, token, http.MethodGet, "/api/sites/"+snapSite.ID, nil)
	if singleRec.Code != http.StatusOK {
		t.Fatalf("GET /api/sites/%s = %d: %s", snapSite.ID, singleRec.Code, singleRec.Body.String())
	}
	var singleBody struct {
		Site struct {
			HostOS      *store.SiteHostOS      `json:"host_os"`
			RuntimeInfo *store.SiteRuntimeInfo `json:"runtime_info"`
		} `json:"site"`
	}
	if err := json.Unmarshal(singleRec.Body.Bytes(), &singleBody); err != nil {
		t.Fatalf("decode single site: %v", err)
	}
	if singleBody.Site.HostOS == nil || singleBody.Site.HostOS.OSName != "Debian GNU/Linux 12 (bookworm)" || !singleBody.Site.HostOS.IsContainer || singleBody.Site.HostOS.ContainerRuntime != "docker" {
		t.Fatalf("unexpected single site host_os: %+v", singleBody.Site.HostOS)
	}
	if singleBody.Site.RuntimeInfo == nil || singleBody.Site.RuntimeInfo.Version != "8.3.6" {
		t.Fatalf("unexpected single site runtime_info: %+v", singleBody.Site.RuntimeInfo)
	}
}

func TestSitesAPIGroupAndArchiveSQLFiltering(t *testing.T) {
	srv, svc, token := newTestServer(t)
	h := srv.Handler()
	ctx := context.Background()

	// Create a custom group.
	grpRec := doAuthedJSON(t, h, token, http.MethodPost, "/api/groups", map[string]any{"name": "Prod"})
	if grpRec.Code != http.StatusCreated {
		t.Fatalf("create group = %d: %s", grpRec.Code, grpRec.Body.String())
	}
	var grpResp struct {
		Group struct {
			ID string `json:"id"`
		} `json:"group"`
	}
	if err := json.Unmarshal(grpRec.Body.Bytes(), &grpResp); err != nil {
		t.Fatalf("decode group: %v", err)
	}
	prodGroupID := grpResp.Group.ID

	prodActive, err := svc.CreateSite(ctx, app.CreateSiteInput{Name: "Prod Active", Runtime: "php", GroupID: prodGroupID})
	if err != nil {
		t.Fatalf("create prodActive: %v", err)
	}
	prodArchived, err := svc.CreateSite(ctx, app.CreateSiteInput{Name: "Prod Archived", Runtime: "php", GroupID: prodGroupID})
	if err != nil {
		t.Fatalf("create prodArchived: %v", err)
	}
	defaultActive, err := svc.CreateSite(ctx, app.CreateSiteInput{Name: "Default Active", Runtime: "php"})
	if err != nil {
		t.Fatalf("create defaultActive: %v", err)
	}
	if _, err := svc.ArchiveSite(ctx, prodArchived.ID); err != nil {
		t.Fatalf("archive prodArchived: %v", err)
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, item := range []struct {
		siteID, runID, osName string
	}{
		{prodActive.ID, "run-pa", "Debian Prod"},
		{prodArchived.ID, "run-par", "Debian Archived"},
		{defaultActive.ID, "run-da", "Ubuntu Default"},
	} {
		if _, _, err := svc.Store().StartCollectionRun(ctx, store.CollectionRun{
			ID:        item.runID,
			SiteID:    item.siteID,
			ClientID:  "test",
			Status:    "running",
			StartedAt: now,
		}); err != nil {
			t.Fatalf("start run %s: %v", item.runID, err)
		}
		if err := svc.Store().CompleteCollectionRun(ctx, store.Snapshot{
			RunID:            item.runID,
			SiteID:           item.siteID,
			ObservedAt:       now,
			ReceivedAt:       now,
			SchemaVersion:    "1.0",
			CollectorVersion: "1.0.0",
			Runtime:          "php",
			SummaryText:      "ok",
			BodyJSON:         `{"host":{"os_family":"linux","os_name":"` + item.osName + `"},"runtime":{"language_version":"8.3.6"}}`,
		}, store.ActivityEntry{
			ID:           "act-" + item.runID,
			CreatedAt:    now,
			ActorType:    "admin",
			ClientID:     "test",
			RequestID:    "req-" + item.runID,
			Action:       "diag.collect",
			TargetSiteID: item.siteID,
			Decision:     "allow",
			ResultCode:   "ok",
		}); err != nil {
			t.Fatalf("complete run %s: %v", item.runID, err)
		}
	}

	type siteListResp struct {
		Sites []struct {
			ID              string                 `json:"id"`
			GroupID         string                 `json:"group_id"`
			SnapshotCount   int                    `json:"snapshot_count"`
			LatestRunStatus string                 `json:"latest_run_status"`
			HostOS          *store.SiteHostOS      `json:"host_os"`
			RuntimeInfo     *store.SiteRuntimeInfo `json:"runtime_info"`
		} `json:"sites"`
	}

	// Filter by group_id (default includes archived).
	recAllProd := doAuthedJSON(t, h, token, http.MethodGet, "/api/sites?group_id="+prodGroupID, nil)
	if recAllProd.Code != http.StatusOK {
		t.Fatalf("GET /api/sites?group_id=%s = %d: %s", prodGroupID, recAllProd.Code, recAllProd.Body.String())
	}
	var allProd siteListResp
	if err := json.Unmarshal(recAllProd.Body.Bytes(), &allProd); err != nil {
		t.Fatalf("decode allProd: %v", err)
	}
	if len(allProd.Sites) != 2 {
		t.Fatalf("len(allProd.Sites) = %d, want 2", len(allProd.Sites))
	}
	for _, st := range allProd.Sites {
		if st.GroupID != prodGroupID || st.SnapshotCount != 1 || st.LatestRunStatus != "succeeded" || st.HostOS == nil {
			t.Fatalf("unexpected filtered site payload: %+v", st)
		}
	}

	// Filter by group_id and include_archived=0.
	recActiveProd := doAuthedJSON(t, h, token, http.MethodGet, "/api/sites?group_id="+prodGroupID+"&include_archived=0", nil)
	if recActiveProd.Code != http.StatusOK {
		t.Fatalf("GET /api/sites?group_id=%s&include_archived=0 = %d: %s", prodGroupID, recActiveProd.Code, recActiveProd.Body.String())
	}
	var activeProd siteListResp
	if err := json.Unmarshal(recActiveProd.Body.Bytes(), &activeProd); err != nil {
		t.Fatalf("decode activeProd: %v", err)
	}
	if len(activeProd.Sites) != 1 || activeProd.Sites[0].ID != prodActive.ID || activeProd.Sites[0].HostOS == nil || activeProd.Sites[0].HostOS.OSName != "Debian Prod" {
		t.Fatalf("unexpected activeProd response: %+v", activeProd.Sites)
	}
}
