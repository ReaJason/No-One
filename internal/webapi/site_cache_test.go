package webapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"noone/internal/app"
	"noone/internal/store"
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
