package webapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"noone/internal/store"
)

func TestJavaInspectorWebAPIEnvelopeHistoryAndRuntimeGuard(t *testing.T) {
	srv, svc, token := newTestServer(t)
	h := srv.Handler()
	send := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://127.0.0.1:18760"+path, bytes.NewBufferString(body))
		req.Header.Set("X-NoOne-Token", token)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// Offline non-Java site must immediately return 400 unsupported_runtime on all 10 routes.
	phpRec := send(http.MethodPost, "/api/sites", `{"name":"ji-webapi-php","runtime":"php"}`)
	if phpRec.Code != http.StatusCreated {
		t.Fatalf("create php site status=%d body=%s", phpRec.Code, phpRec.Body.String())
	}
	var phpCreated struct {
		Site struct {
			ID string `json:"id"`
		} `json:"site"`
	}
	if err := json.Unmarshal(phpRec.Body.Bytes(), &phpCreated); err != nil || phpCreated.Site.ID == "" {
		t.Fatalf("decode php site: %v body=%s", err, phpRec.Body.String())
	}
	phpID := phpCreated.Site.ID

	for _, ep := range []struct {
		method string
		suffix string
		body   string
	}{
		{http.MethodPost, "/java-inspector/probe", `{}`},
		{http.MethodPost, "/java-inspector/threads", `{"action":"list","args":{"name_contains":"main"}}`},
		{http.MethodPost, "/java-inspector/threads", `{"action":"list","name_contains":"main"}`},
		{http.MethodPost, "/java-inspector/threads/interrupt", `{"thread_id":42}`},
		{http.MethodPost, "/java-inspector/objects", `{"action":"search","args":{"root_kind":"thread","thread_id":1}}`},
		{http.MethodPost, "/java-inspector/classes", `{"action":"search","args":{"pattern":"java.lang.String"}}`},
		{http.MethodPost, "/java-inspector/classloaders", `{}`},
		{http.MethodPost, "/java-inspector/heap/info", `{}`},
		{http.MethodPost, "/java-inspector/heap/histogram", `{"top":10}`},
		{http.MethodPost, "/java-inspector/heap/dump", `{}`},
		{http.MethodGet, "/java-inspector/history", ""},
	} {
		rec := send(ep.method, "/api/sites/"+phpID+ep.suffix, ep.body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s %s status=%d, want 400; body=%s", ep.method, ep.suffix, rec.Code, rec.Body.String())
		}
		if errBody := decodeAPIError(t, rec); errBody.ErrorCode != "unsupported_runtime" {
			t.Fatalf("%s %s error_code=%q, want unsupported_runtime", ep.method, ep.suffix, errBody.ErrorCode)
		}
	}

	// Java site: invalid action logs denied activity and returns 400 invalid_action.
	javaRec := send(http.MethodPost, "/api/sites", `{"name":"ji-webapi-java","runtime":"java"}`)
	if javaRec.Code != http.StatusCreated {
		t.Fatalf("create java site status=%d body=%s", javaRec.Code, javaRec.Body.String())
	}
	var javaCreated struct {
		Site struct {
			ID string `json:"id"`
		} `json:"site"`
	}
	if err := json.Unmarshal(javaRec.Body.Bytes(), &javaCreated); err != nil || javaCreated.Site.ID == "" {
		t.Fatalf("decode java site: %v body=%s", err, javaRec.Body.String())
	}
	javaID := javaCreated.Site.ID

	for _, tc := range []struct {
		suffix string
		action string
	}{
		{"/java-inspector/threads", "java.inspector.threads"},
		{"/java-inspector/objects", "java.inspector.objects"},
		{"/java-inspector/classes", "java.inspector.classes"},
	} {
		rec := send(http.MethodPost, "/api/sites/"+javaID+tc.suffix, `{"action":"bogus"}`)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("invalid action %s status=%d, want 400", tc.suffix, rec.Code)
		}
		if errBody := decodeAPIError(t, rec); errBody.ErrorCode != "invalid_action" {
			t.Fatalf("invalid action %s error_code=%q, want invalid_action", tc.suffix, errBody.ErrorCode)
		}
		cnt, err := svc.CountActivityFiltered(context.Background(), store.ActivityFilter{
			Action:   tc.action,
			SiteID:   javaID,
			Decision: "deny",
		})
		if err != nil || cnt == 0 {
			t.Fatalf("expected denied activity for %s invalid action, got cnt=%d err=%v", tc.action, cnt, err)
		}
	}

	// Trigger a failed offline probe on Java site to persist a history entry, then query by entry_id.
	_ = send(http.MethodPost, "/api/sites/"+javaID+"/java-inspector/probe", `{}`)
	listRec := send(http.MethodGet, "/api/sites/"+javaID+"/java-inspector/history?limit=10", "")
	if listRec.Code != http.StatusOK {
		t.Fatalf("history list status=%d body=%s", listRec.Code, listRec.Body.String())
	}
	var listBody struct {
		Entries []store.JavaInspectorHistoryEntry `json:"entries"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listBody); err != nil || len(listBody.Entries) == 0 {
		t.Fatalf("expected persisted failed probe history entry, got len=%d err=%v", len(listBody.Entries), err)
	}
	wantID := listBody.Entries[0].ID
	byIDRec := send(http.MethodGet, "/api/sites/"+javaID+"/java-inspector/history?entry_id="+wantID, "")
	if byIDRec.Code != http.StatusOK {
		t.Fatalf("history entry_id status=%d body=%s", byIDRec.Code, byIDRec.Body.String())
	}
	var byIDBody struct {
		Entries []store.JavaInspectorHistoryEntry `json:"entries"`
	}
	if err := json.Unmarshal(byIDRec.Body.Bytes(), &byIDBody); err != nil || len(byIDBody.Entries) != 1 || byIDBody.Entries[0].ID != wantID {
		t.Fatalf("history entry_id mismatch: got %+v err=%v", byIDBody.Entries, err)
	}
}
