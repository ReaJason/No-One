package webapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"testing/fstest"

	"noone/internal/app"
	"noone/internal/mcpserver"
	"noone/internal/store"
	"noone/internal/webapi"
)

func TestSiteCacheEndpointsAndHTTPRepeaterFullResponseReplay(t *testing.T) {
	srv, svc, token := newTestServer(t)
	h := srv.Handler()

	site, err := svc.CreateSite(context.Background(), app.CreateSiteInput{
		Name:    "Offline Replay PHP",
		Runtime: "php",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	doReq := func(method, path string, body any) *httptest.ResponseRecorder {
		var rdr *bytes.Reader
		if body != nil {
			raw, mErr := json.Marshal(body)
			if mErr != nil {
				t.Fatalf("marshal body: %v", mErr)
			}
			rdr = bytes.NewReader(raw)
		} else {
			rdr = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, "http://127.0.0.1:18760"+path, rdr)
		req.Header.Set("X-NoOne-Token", token)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// Append HTTP repeater history with full response JSON
	sc := 200
	dur := int64(34)
	bs := 11
	rec := doReq(http.MethodPost, "/api/sites/"+site.ID+"/http-repeater/history", store.HTTPRepeaterHistoryEntry{
		Method:     "POST",
		URL:        "http://127.0.0.1:8080/api/ping",
		StatusCode: &sc,
		StatusText: "200 OK",
		DurationMS: &dur,
		BodySize:   &bs,
		Draft:      json.RawMessage(`{"method":"POST","url":"http://127.0.0.1:8080/api/ping"}`),
		Response:   json.RawMessage(`{"status_code":200,"status_text":"200 OK","body_text":"{\"ok\":true}","raw_request":"POST /api/ping HTTP/1.1\r\n","raw_response":"HTTP/1.1 200 OK\r\n\r\n{\"ok\":true}"}`),
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("append http repeater history: %d %s", rec.Code, rec.Body.String())
	}

	// Verify list returns full response JSON intact
	rec = doReq(http.MethodGet, "/api/sites/"+site.ID+"/http-repeater/history", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list http repeater history: %d %s", rec.Code, rec.Body.String())
	}
	var listResp struct {
		Entries []store.HTTPRepeaterHistoryEntry `json:"entries"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("unmarshal history: %v", err)
	}
	if len(listResp.Entries) != 1 || len(listResp.Entries[0].Response) == 0 {
		t.Fatalf("expected response json preserved, got %+v", listResp.Entries)
	}

	// Cache summary reflects http_repeater = 1
	rec = doReq(http.MethodGet, "/api/sites/"+site.ID+"/cache/summary", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("cache summary: %d %s", rec.Code, rec.Body.String())
	}
	var sumResp struct {
		Summary store.SiteCacheSummary `json:"summary"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &sumResp); err != nil {
		t.Fatalf("unmarshal summary: %v", err)
	}
	if sumResp.Summary.HTTPRepeater != 1 || sumResp.Summary.TotalRecords != 1 {
		t.Fatalf("unexpected cache summary: %+v", sumResp.Summary)
	}

	// Open site window with mode=cached produces ?mode=cached
	rec = doReq(http.MethodPost, "/api/windows/site/"+site.ID, map[string]string{"tab": "terminal", "mode": "cached"})
	if rec.Code != http.StatusOK {
		t.Fatalf("open site window cached: %d %s", rec.Code, rec.Body.String())
	}
	var winResp struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &winResp); err != nil {
		t.Fatalf("unmarshal win resp: %v", err)
	}
	if winResp.URL != "/sites/"+site.ID+"?mode=cached&tab=terminal" {
		t.Fatalf("unexpected cached window url = %q", winResp.URL)
	}

	// All cache listing endpoints return 200 empty arrays cleanly
	for _, ep := range []string{
		"/api/sites/" + site.ID + "/files/cache/dirs",
		"/api/sites/" + site.ID + "/files/cache/files",
		"/api/sites/" + site.ID + "/files/cache/files?path=/sandbox/missing.txt",
		"/api/sites/" + site.ID + "/portscan/history",
		"/api/sites/" + site.ID + "/procnet/history",
		"/api/sites/" + site.ID + "/plugins/cache",
	} {
		rec = doReq(http.MethodGet, ep, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d %s", ep, rec.Code, rec.Body.String())
		}
	}

	for _, ep := range []string{
		"/api/sites/" + site.ID + "/portscan/history/entry-id",
		"/api/sites/" + site.ID + "/portscan/history",
		"/api/sites/" + site.ID + "/procnet/history",
		"/api/sites/" + site.ID + "/http-repeater/history",
		"/api/sites/" + site.ID + "/http-repeater/history/entry-id",
		"/api/sites/" + site.ID + "/java-container/history",
		"/api/sites/" + site.ID + "/java-container/history/entry-id",
		"/api/sites/" + site.ID + "/plugins/cache",
	} {
		rec = doReq(http.MethodDelete, ep, nil)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("DELETE %s = %d %s", ep, rec.Code, rec.Body.String())
		}
	}
}

func TestJavaContainerHistoryResponseModesAndEntryLookup(t *testing.T) {
	wsDir := t.TempDir()
	svc, err := app.Open(app.Options{WorkspaceDir: wsDir})
	if err != nil {
		t.Fatalf("open app: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	mcpSrv := mcpserver.New(svc)
	staticFS := fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<!doctype html>")}}
	token := "jc-history-test-token"
	srv := webapi.NewWithToken(svc, mcpSrv, staticFS, "", token)
	h := srv.Handler()

	site, err := svc.CreateSite(context.Background(), app.CreateSiteInput{
		Name:    "Java History Modes",
		Runtime: "java",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	st, err := store.Open(filepath.Join(wsDir, "noone.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	snap1 := json.RawMessage(`{"container_type":"tomcat","server_info":"Tomcat/9","duration_ms":10,"contexts":[],"components":[],"summary":{"context_count":0,"total_count":1,"servlet_count":1,"filter_count":0,"listener_count":0,"valve_count":0,"suspicious_count":0}}`)
	snap2 := json.RawMessage(`{"container_type":"tomcat","server_info":"Tomcat/9","duration_ms":12,"contexts":[],"components":[],"summary":{"context_count":0,"total_count":2,"servlet_count":2,"filter_count":0,"listener_count":0,"valve_count":0,"suspicious_count":0}}`)

	seed := []store.JavaContainerHistoryEntry{
		{ID: "hist-1", SiteID: site.ID, CreatedAt: "2026-12-22T01:00:00Z", Action: "list", TotalCount: 1, Response: snap1},
		{ID: "hist-2", SiteID: site.ID, CreatedAt: "2026-12-22T02:00:00Z", Action: "list", TotalCount: 2, Response: snap2},
		{ID: "hist-3", SiteID: site.ID, CreatedAt: "2026-12-22T03:00:00Z", Action: "list", TotalCount: 0, ErrorMessage: "probe timeout"},
	}
	for _, entry := range seed {
		if _, err := st.AppendJavaContainerHistory(context.Background(), entry, store.DefaultJavaContainerHistoryLimit); err != nil {
			t.Fatalf("AppendJavaContainerHistory(%s): %v", entry.ID, err)
		}
	}

	doGet := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18760"+path, http.NoBody)
		req.Header.Set("X-NoOne-Token", token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	type historyResp struct {
		Entries []store.JavaContainerHistoryEntry `json:"entries"`
	}

	// include_response=none strips all response blobs while reporting has_response accurately
	rec := doGet("/api/sites/" + site.ID + "/java-container/history?limit=50&include_response=none")
	if rec.Code != http.StatusOK {
		t.Fatalf("include_response=none status = %d %s", rec.Code, rec.Body.String())
	}
	var noneResp historyResp
	if err := json.Unmarshal(rec.Body.Bytes(), &noneResp); err != nil {
		t.Fatalf("unmarshal noneResp: %v", err)
	}
	if len(noneResp.Entries) != 3 {
		t.Fatalf("expected 3 entries, got %d", len(noneResp.Entries))
	}
	if noneResp.Entries[0].ID != "hist-3" || noneResp.Entries[0].HasResponse || len(noneResp.Entries[0].Response) != 0 {
		t.Fatalf("unexpected hist-3 in none mode: %+v", noneResp.Entries[0])
	}
	if noneResp.Entries[1].ID != "hist-2" || !noneResp.Entries[1].HasResponse || len(noneResp.Entries[1].Response) != 0 {
		t.Fatalf("unexpected hist-2 in none mode: %+v", noneResp.Entries[1])
	}
	if noneResp.Entries[2].ID != "hist-1" || !noneResp.Entries[2].HasResponse || len(noneResp.Entries[2].Response) != 0 {
		t.Fatalf("unexpected hist-1 in none mode: %+v", noneResp.Entries[2])
	}

	// include_response=latest populates only the newest entry that has a response (hist-2)
	rec = doGet("/api/sites/" + site.ID + "/java-container/history?limit=50&include_response=latest")
	if rec.Code != http.StatusOK {
		t.Fatalf("include_response=latest status = %d %s", rec.Code, rec.Body.String())
	}
	var latestResp historyResp
	if err := json.Unmarshal(rec.Body.Bytes(), &latestResp); err != nil {
		t.Fatalf("unmarshal latestResp: %v", err)
	}
	if len(latestResp.Entries) != 3 {
		t.Fatalf("expected 3 entries, got %d", len(latestResp.Entries))
	}
	if len(latestResp.Entries[0].Response) != 0 || latestResp.Entries[0].HasResponse {
		t.Fatalf("expected hist-3 without response, got %+v", latestResp.Entries[0])
	}
	if string(latestResp.Entries[1].Response) != string(snap2) || !latestResp.Entries[1].HasResponse {
		t.Fatalf("expected hist-2 to include snap2, got %+v", latestResp.Entries[1])
	}
	if len(latestResp.Entries[2].Response) != 0 || !latestResp.Entries[2].HasResponse {
		t.Fatalf("expected hist-1 metadata only in latest mode, got %+v", latestResp.Entries[2])
	}

	// entry_id loads a specific historical snapshot on demand
	rec = doGet("/api/sites/" + site.ID + "/java-container/history?entry_id=hist-1")
	if rec.Code != http.StatusOK {
		t.Fatalf("entry_id=hist-1 status = %d %s", rec.Code, rec.Body.String())
	}
	var singleResp historyResp
	if err := json.Unmarshal(rec.Body.Bytes(), &singleResp); err != nil {
		t.Fatalf("unmarshal singleResp: %v", err)
	}
	if len(singleResp.Entries) != 1 || singleResp.Entries[0].ID != "hist-1" || string(singleResp.Entries[0].Response) != string(snap1) {
		t.Fatalf("unexpected entry_id=hist-1 response: %+v", singleResp.Entries)
	}

	// Missing entry_id returns 404
	rec = doGet("/api/sites/" + site.ID + "/java-container/history?entry_id=missing-id")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing entry_id status = %d %s", rec.Code, rec.Body.String())
	}

	// Invalid include_response returns 400
	rec = doGet("/api/sites/" + site.ID + "/java-container/history?include_response=invalid")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid include_response status = %d %s", rec.Code, rec.Body.String())
	}
}

func TestDotNetContainerHistoryResponseModesAndEntryLookup(t *testing.T) {
	wsDir := t.TempDir()
	svc, err := app.Open(app.Options{WorkspaceDir: wsDir})
	if err != nil {
		t.Fatalf("open app: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	mcpSrv := mcpserver.New(svc)
	staticFS := fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<!doctype html>")}}
	token := "dotnet-history-token"
	srv := webapi.NewWithToken(svc, mcpSrv, staticFS, "", token)
	h := srv.Handler()

	site, err := svc.CreateSite(context.Background(), app.CreateSiteInput{
		Name:    ".NET History Modes",
		Runtime: "dotnet",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	st, err := store.Open(filepath.Join(wsDir, "noone.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	snap1 := json.RawMessage(`{"container_type":"iis_aspnet","server_info":"IIS/10","duration_ms":10,"contexts":[],"components":[],"summary":{"context_count":0,"total_count":1,"http_module_count":1,"suspicious_count":0}}`)
	snap2 := json.RawMessage(`{"container_type":"aspnet_core","server_info":"Kestrel/8","duration_ms":12,"contexts":[],"components":[],"summary":{"context_count":0,"total_count":2,"middleware_count":2,"suspicious_count":0}}`)
	seed := []store.DotNetContainerHistoryEntry{
		{ID: "dn-1", SiteID: site.ID, CreatedAt: "2026-12-22T01:00:00Z", Action: "list", TotalCount: 1, Response: snap1},
		{ID: "dn-2", SiteID: site.ID, CreatedAt: "2026-12-22T02:00:00Z", Action: "remove", TotalCount: 2, Response: snap2},
		{ID: "dn-3", SiteID: site.ID, CreatedAt: "2026-12-22T03:00:00Z", Action: "list", ErrorMessage: "probe timeout"},
	}
	for _, entry := range seed {
		if _, err := st.AppendDotNetContainerHistory(context.Background(), entry, store.DefaultDotNetContainerHistoryLimit); err != nil {
			t.Fatalf("AppendDotNetContainerHistory(%s): %v", entry.ID, err)
		}
	}

	doGet := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18760"+path, http.NoBody)
		req.Header.Set("X-NoOne-Token", token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	decodeEntries := func(path string) []store.DotNetContainerHistoryEntry {
		t.Helper()
		rec := doGet(path)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d: %s", path, rec.Code, rec.Body.String())
		}
		var body struct {
			Entries []store.DotNetContainerHistoryEntry `json:"entries"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode %s: %v", path, err)
		}
		return body.Entries
	}

	none := decodeEntries("/api/sites/" + site.ID + "/dotnet-container/history?include_response=none")
	if len(none) != 3 || none[0].HasResponse || !none[1].HasResponse || len(none[1].Response) != 0 {
		t.Fatalf("unexpected include_response=none entries: %+v", none)
	}

	latest := decodeEntries("/api/sites/" + site.ID + "/dotnet-container/history?include_response=latest")
	if len(latest) != 3 || len(latest[0].Response) != 0 || string(latest[1].Response) != string(snap2) || len(latest[2].Response) != 0 {
		t.Fatalf("unexpected include_response=latest entries: %+v", latest)
	}

	one := decodeEntries("/api/sites/" + site.ID + "/dotnet-container/history?entry_id=dn-1")
	if len(one) != 1 || one[0].ID != "dn-1" || string(one[0].Response) != string(snap1) {
		t.Fatalf("unexpected entry lookup response: %+v", one)
	}

	missing := doGet("/api/sites/" + site.ID + "/dotnet-container/history?entry_id=missing-id")
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing entry status = %d, want 404", missing.Code)
	}
	invalid := doGet("/api/sites/" + site.ID + "/dotnet-container/history?include_response=invalid")
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("invalid include_response status = %d, want 400", invalid.Code)
	}
}

func TestProcNetRepeaterAndPortScanHistoryResponseModes(t *testing.T) {
	wsDir := t.TempDir()
	svc, err := app.Open(app.Options{WorkspaceDir: wsDir})
	if err != nil {
		t.Fatalf("open app: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	mcpSrv := mcpserver.New(svc)
	staticFS := fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<!doctype html>")}}
	token := "multi-history-test-token"
	srv := webapi.NewWithToken(svc, mcpSrv, staticFS, "", token)
	h := srv.Handler()

	site, err := svc.CreateSite(context.Background(), app.CreateSiteInput{
		Name:    "History Modes Site",
		Runtime: "java",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	st, err := store.Open(filepath.Join(wsDir, "noone.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	doGet := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18760"+path, http.NoBody)
		req.Header.Set("X-NoOne-Token", token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 1. ProcNet history: 3 valid snapshots + 1 newest failed snapshot -> latest_pair populates #2 and #3
	pnResp1 := json.RawMessage(`{"os":"linux","backend":"procfs","processes":[{"pid":1,"name":"init"}],"ports":[],"summary":{"process_count":1,"port_count":0,"listening_count":0,"established_count":0},"duration_ms":5}`)
	pnResp2 := json.RawMessage(`{"os":"linux","backend":"procfs","processes":[{"pid":2,"name":"java"}],"ports":[],"summary":{"process_count":1,"port_count":0,"listening_count":0,"established_count":0},"duration_ms":6}`)
	pnResp3 := json.RawMessage(`{"os":"linux","backend":"procfs","processes":[{"pid":3,"name":"nginx"}],"ports":[],"summary":{"process_count":1,"port_count":0,"listening_count":0,"established_count":0},"duration_ms":7}`)
	for _, entry := range []store.ProcNetHistoryEntry{
		{ID: "pn-1", SiteID: site.ID, CreatedAt: "2026-12-22T01:00:00Z", Mode: "all", ProcessCount: 1, Response: pnResp1},
		{ID: "pn-2", SiteID: site.ID, CreatedAt: "2026-12-22T02:00:00Z", Mode: "all", ProcessCount: 1, Response: pnResp2},
		{ID: "pn-3", SiteID: site.ID, CreatedAt: "2026-12-22T03:00:00Z", Mode: "all", ProcessCount: 1, Response: pnResp3},
		{ID: "pn-4", SiteID: site.ID, CreatedAt: "2026-12-22T04:00:00Z", Mode: "all", ErrorMessage: "timeout"},
	} {
		if _, err := st.AppendProcNetHistory(context.Background(), entry, store.DefaultProcNetHistoryLimit); err != nil {
			t.Fatalf("AppendProcNetHistory(%s): %v", entry.ID, err)
		}
	}

	var pnList struct {
		Entries []store.ProcNetHistoryEntry `json:"entries"`
	}
	rec := doGet("/api/sites/" + site.ID + "/procnet/history?include_response=latest_pair")
	if rec.Code != http.StatusOK {
		t.Fatalf("procnet latest_pair status = %d %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &pnList); err != nil {
		t.Fatalf("unmarshal procnet latest_pair: %v", err)
	}
	if len(pnList.Entries) != 4 || pnList.Entries[0].HasResponse || len(pnList.Entries[1].Response) == 0 || len(pnList.Entries[2].Response) == 0 || len(pnList.Entries[3].Response) != 0 || !pnList.Entries[3].HasResponse {
		t.Fatalf("unexpected procnet latest_pair result: %+v", pnList.Entries)
	}
	rec = doGet("/api/sites/" + site.ID + "/procnet/history?entry_id=pn-1")
	if rec.Code != http.StatusOK {
		t.Fatalf("procnet entry_id status = %d %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &pnList); err != nil || len(pnList.Entries) != 1 || string(pnList.Entries[0].Response) != string(pnResp1) {
		t.Fatalf("unexpected procnet entry_id=pn-1: %+v err=%v", pnList.Entries, err)
	}
	if rec = doGet("/api/sites/" + site.ID + "/procnet/history?entry_id=missing"); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing procnet entry_id, got %d", rec.Code)
	}
	if rec = doGet("/api/sites/" + site.ID + "/procnet/history?include_response=bogus"); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid procnet include_response, got %d", rec.Code)
	}

	// 2. HTTP Repeater history: none strips response while keeping draft; latest returns newest response; entry_id fetches single
	draft := json.RawMessage(`{"method":"GET","url":"http://127.0.0.1/ping"}`)
	hrResp1 := json.RawMessage(`{"status_code":200,"body_text":"one"}`)
	hrResp2 := json.RawMessage(`{"status_code":200,"body_text":"two"}`)
	for _, entry := range []store.HTTPRepeaterHistoryEntry{
		{ID: "hr-1", SiteID: site.ID, CreatedAt: "2026-12-22T01:00:00Z", Method: "GET", URL: "http://127.0.0.1/1", Draft: draft, Response: hrResp1},
		{ID: "hr-2", SiteID: site.ID, CreatedAt: "2026-12-22T02:00:00Z", Method: "GET", URL: "http://127.0.0.1/2", Draft: draft, Response: hrResp2},
	} {
		if _, err := st.AppendHTTPRepeaterHistory(context.Background(), entry, store.DefaultHTTPRepeaterHistoryLimit); err != nil {
			t.Fatalf("AppendHTTPRepeaterHistory(%s): %v", entry.ID, err)
		}
	}
	var hrList struct {
		Entries []store.HTTPRepeaterHistoryEntry `json:"entries"`
	}
	rec = doGet("/api/sites/" + site.ID + "/http-repeater/history?include_response=none")
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &hrList) != nil || len(hrList.Entries) != 2 {
		t.Fatalf("repeater none failed: %d %s", rec.Code, rec.Body.String())
	}
	if !hrList.Entries[0].HasResponse || len(hrList.Entries[0].Response) != 0 || len(hrList.Entries[0].Draft) == 0 {
		t.Fatalf("unexpected repeater none entry[0]: %+v", hrList.Entries[0])
	}
	rec = doGet("/api/sites/" + site.ID + "/http-repeater/history?include_response=latest")
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &hrList) != nil {
		t.Fatalf("repeater latest failed: %d %s", rec.Code, rec.Body.String())
	}
	if string(hrList.Entries[0].Response) != string(hrResp2) || len(hrList.Entries[1].Response) != 0 || !hrList.Entries[1].HasResponse {
		t.Fatalf("unexpected repeater latest result: %+v", hrList.Entries)
	}
	rec = doGet("/api/sites/" + site.ID + "/http-repeater/history?entry_id=hr-1")
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &hrList) != nil || len(hrList.Entries) != 1 || string(hrList.Entries[0].Response) != string(hrResp1) {
		t.Fatalf("unexpected repeater entry_id=hr-1: %d %s", rec.Code, rec.Body.String())
	}
	if rec = doGet("/api/sites/" + site.ID + "/http-repeater/history?entry_id=missing"); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing repeater entry_id, got %d", rec.Code)
	}

	// 3. PortScan history: none & latest modes
	psResp1 := json.RawMessage(`{"ip":"127.0.0.1","open_ports":[80],"findings":[{"port":80,"service":"http","category":"web","risk_level":"info","common_risk":false}],"summary":{"total_requested":1,"checked_count":1,"open_count":1,"critical_count":0,"high_count":0,"medium_count":0,"info_count":1},"duration_ms":5}`)
	psResp2 := json.RawMessage(`{"ip":"127.0.0.1","open_ports":[443],"findings":[{"port":443,"service":"https","category":"web","risk_level":"info","common_risk":false}],"summary":{"total_requested":1,"checked_count":1,"open_count":1,"critical_count":0,"high_count":0,"medium_count":0,"info_count":1},"duration_ms":6}`)
	for _, entry := range []store.PortScanHistoryEntry{
		{ID: "ps-1", SiteID: site.ID, CreatedAt: "2026-12-22T01:00:00Z", TargetIP: "127.0.0.1", OpenCount: 1, CheckedCount: 1, Response: psResp1},
		{ID: "ps-2", SiteID: site.ID, CreatedAt: "2026-12-22T02:00:00Z", TargetIP: "127.0.0.1", OpenCount: 1, CheckedCount: 1, Response: psResp2},
	} {
		if _, err := st.AppendPortScanHistory(context.Background(), entry, store.DefaultPortScanHistoryLimit); err != nil {
			t.Fatalf("AppendPortScanHistory(%s): %v", entry.ID, err)
		}
	}
	var psList struct {
		Entries []store.PortScanHistoryEntry `json:"entries"`
	}
	rec = doGet("/api/sites/" + site.ID + "/portscan/history?include_response=none")
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &psList) != nil || len(psList.Entries) != 2 {
		t.Fatalf("portscan none failed: %d %s", rec.Code, rec.Body.String())
	}
	if !psList.Entries[0].HasResponse || len(psList.Entries[0].Response) != 0 {
		t.Fatalf("unexpected portscan none entry[0]: %+v", psList.Entries[0])
	}
	rec = doGet("/api/sites/" + site.ID + "/portscan/history?include_response=latest")
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &psList) != nil {
		t.Fatalf("portscan latest failed: %d %s", rec.Code, rec.Body.String())
	}
	if string(psList.Entries[0].Response) != string(psResp2) || len(psList.Entries[1].Response) != 0 || !psList.Entries[1].HasResponse {
		t.Fatalf("unexpected portscan latest result: %+v", psList.Entries)
	}
	if rec = doGet("/api/sites/" + site.ID + "/portscan/history?include_response=invalid"); rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid portscan include_response, got %d", rec.Code)
	}
}
