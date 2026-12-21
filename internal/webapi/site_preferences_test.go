package webapi_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"noone/internal/store"
)

func TestSitePreferencesRoundTripAndValidation(t *testing.T) {
	srv, _, sessionToken := newTestServer(t)
	h := srv.Handler()

	send := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://127.0.0.1:18760"+path, bytes.NewBufferString(body))
		req.Header.Set("X-NoOne-Token", sessionToken)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	createRec := send(http.MethodPost, "/api/sites", `{"name":"Pref WebAPI Site","runtime":"nodejs"}`)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create site status = %d: %s", createRec.Code, createRec.Body.String())
	}
	var created struct {
		Site struct {
			ID string `json:"id"`
		} `json:"site"`
	}
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create site: %v", err)
	}
	siteID := created.Site.ID

	getEmpty := send(http.MethodGet, "/api/sites/"+siteID+"/preferences", "")
	if getEmpty.Code != http.StatusOK {
		t.Fatalf("GET preferences status = %d: %s", getEmpty.Code, getEmpty.Body.String())
	}

	put1 := send(http.MethodPut, "/api/sites/"+siteID+"/preferences", `{
		"terminal": {"shell": "bash", "shell_path": "/bin/bash", "command_template": "{{command}} 2>&1", "encoding": "gbk", "timeout_ms": 25000, "wrap_lines": true},
		"files": {"tree_open": false, "sort_by": "size", "order": "desc", "page_size": 100}
	}`)
	if put1.Code != http.StatusOK {
		t.Fatalf("PUT preferences (1) status = %d: %s", put1.Code, put1.Body.String())
	}

	// Partial update of another tool section must preserve earlier terminal & files preferences.
	put2 := send(http.MethodPut, "/api/sites/"+siteID+"/preferences", `{
		"portscan": {"target_ip": "127.0.0.1", "include_common": false, "ports_expr": "22,80", "timeout_ms": 1200, "concurrency": 24},
		"http_repeater": {"timeout_ms": 15000, "follow_redirects": true, "insecure_tls": true, "history_open": false, "req_tab": "body", "resp_tab": "headers"}
	}`)
	if put2.Code != http.StatusOK {
		t.Fatalf("PUT preferences (2) status = %d: %s", put2.Code, put2.Body.String())
	}

	getFinal := send(http.MethodGet, "/api/sites/"+siteID+"/preferences", "")
	if getFinal.Code != http.StatusOK {
		t.Fatalf("GET preferences (final) status = %d: %s", getFinal.Code, getFinal.Body.String())
	}
	var resp struct {
		Preferences store.SiteWorkspacePreferences `json:"preferences"`
	}
	if err := json.Unmarshal(getFinal.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode preferences: %v", err)
	}
	if resp.Preferences.Terminal == nil || *resp.Preferences.Terminal.Shell != "bash" ||
		*resp.Preferences.Terminal.ShellPath != "/bin/bash" ||
		*resp.Preferences.Terminal.CommandTemplate != "{{command}} 2>&1" ||
		*resp.Preferences.Terminal.Encoding != "gbk" ||
		*resp.Preferences.Terminal.TimeoutMS != 25000 || !*resp.Preferences.Terminal.WrapLines {
		t.Fatalf("unexpected terminal preferences: %+v", resp.Preferences.Terminal)
	}
	if resp.Preferences.Files == nil || *resp.Preferences.Files.TreeOpen || *resp.Preferences.Files.SortBy != "size" ||
		*resp.Preferences.Files.Order != "desc" || *resp.Preferences.Files.PageSize != 100 {
		t.Fatalf("unexpected files preferences: %+v", resp.Preferences.Files)
	}
	if resp.Preferences.PortScan == nil || *resp.Preferences.PortScan.IncludeCommon || *resp.Preferences.PortScan.PortsExpr != "22,80" ||
		*resp.Preferences.PortScan.TimeoutMS != 1200 || *resp.Preferences.PortScan.Concurrency != 24 {
		t.Fatalf("unexpected portscan preferences: %+v", resp.Preferences.PortScan)
	}
	if resp.Preferences.HTTPRepeater == nil || *resp.Preferences.HTTPRepeater.TimeoutMS != 15000 ||
		!*resp.Preferences.HTTPRepeater.FollowRedirects || !*resp.Preferences.HTTPRepeater.InsecureTLS ||
		*resp.Preferences.HTTPRepeater.HistoryOpen || *resp.Preferences.HTTPRepeater.ReqTab != "body" || *resp.Preferences.HTTPRepeater.RespTab != "headers" {
		t.Fatalf("unexpected http_repeater preferences: %+v", resp.Preferences.HTTPRepeater)
	}

	// Invalid field returns structured 400 invalid_input.
	badPut := send(http.MethodPut, "/api/sites/"+siteID+"/preferences", `{"terminal":{"shell":"fish"}}`)
	if badPut.Code != http.StatusBadRequest {
		t.Fatalf("invalid PUT preferences status = %d, want 400 (body=%s)", badPut.Code, badPut.Body.String())
	}
	if errBody := decodeAPIError(t, badPut); errBody.ErrorCode != "invalid_input" {
		t.Fatalf("invalid PUT error_code = %q, want invalid_input", errBody.ErrorCode)
	}
	badTemplate := send(http.MethodPut, "/api/sites/"+siteID+"/preferences", `{"terminal":{"command_template":"echo no-placeholder"}}`)
	if badTemplate.Code != http.StatusBadRequest {
		t.Fatalf("invalid command template PUT status = %d, want 400 (body=%s)", badTemplate.Code, badTemplate.Body.String())
	}

	// Missing site returns 404 not_found.
	missingPut := send(http.MethodPut, "/api/sites/missing-site/preferences", `{"terminal":{"shell":"bash"}}`)
	if missingPut.Code != http.StatusNotFound {
		t.Fatalf("missing site PUT status = %d, want 404 (body=%s)", missingPut.Code, missingPut.Body.String())
	}
}
