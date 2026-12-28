package webapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDevBrowserSessionDisabledByDefault(t *testing.T) {
	srv, svc, token := newTestServer(t)
	srv.SetAPIURL("http://127.0.0.1:18760")
	h := srv.Handler()

	// Unauthenticated /api/workspace reports api_url, workspace_dir, dev_mode=false, authenticated=false
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18760/api/workspace", http.NoBody)
	req.Host = "127.0.0.1:18760"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/workspace status = %d, want 200", rec.Code)
	}
	var ws map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &ws); err != nil {
		t.Fatalf("decode workspace: %v", err)
	}
	if ws["api_url"] != "http://127.0.0.1:18760" {
		t.Fatalf("api_url = %v, want http://127.0.0.1:18760", ws["api_url"])
	}
	if ws["workspace_dir"] != svc.WorkspaceDir() {
		t.Fatalf("workspace_dir = %v, want %q", ws["workspace_dir"], svc.WorkspaceDir())
	}
	if ws["dev_mode"] != false || ws["dev_browser_entry"] != false || ws["authenticated"] != false || ws["dev_url"] != "" {
		t.Fatalf("unexpected non-dev workspace flags: dev_mode=%v dev_url=%v dev_browser_entry=%v authenticated=%v",
			ws["dev_mode"], ws["dev_url"], ws["dev_browser_entry"], ws["authenticated"])
	}

	// Authenticated /api/workspace reports authenticated=true
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18760/api/workspace", http.NoBody)
	req.Host = "127.0.0.1:18760"
	req.Header.Set("X-NoOne-Token", token)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	ws = map[string]any{}
	if err := json.Unmarshal(rec.Body.Bytes(), &ws); err != nil {
		t.Fatalf("decode authenticated workspace: %v", err)
	}
	if ws["authenticated"] != true {
		t.Fatalf("authenticated = %v, want true", ws["authenticated"])
	}

	// POST /api/dev/session without token is rejected with 401 when dev mode is disabled
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/dev/session", http.NoBody)
	req.Host = "127.0.0.1:18760"
	req.Header.Set("X-NoOne-Dev-Entry", "1")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("non-dev unauth POST /api/dev/session status = %d, want 401", rec.Code)
	}

	// POST /api/dev/session even with valid token returns 404 when dev mode is disabled
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/dev/session", http.NoBody)
	req.Host = "127.0.0.1:18760"
	req.Header.Set("X-NoOne-Token", token)
	req.Header.Set("X-NoOne-Dev-Entry", "1")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("non-dev auth POST /api/dev/session status = %d, want 404", rec.Code)
	}
}

func TestDevBrowserSessionEnabledWithDevOrigin(t *testing.T) {
	srv, svc, expectedToken := newTestServer(t)
	srv.SetAPIURL("http://127.0.0.1:18760")
	srv.SetDevOrigin("http://127.0.0.1:5173")
	h := srv.Handler()

	// 1. /api/workspace advertises dev_mode & dev_browser_entry
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:5173/api/workspace", http.NoBody)
	req.Host = "127.0.0.1:5173"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/workspace status = %d", rec.Code)
	}
	var ws map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &ws); err != nil {
		t.Fatalf("decode dev workspace: %v", err)
	}
	if ws["dev_mode"] != true || ws["dev_browser_entry"] != true || ws["api_url"] != "http://127.0.0.1:18760" || ws["dev_url"] != "http://127.0.0.1:5173" {
		t.Fatalf("unexpected dev workspace metadata: %+v", ws)
	}

	// 2. Reject foreign origin, cross-site Sec-Fetch-Site, mismatched loopback port, and missing header
	for _, tc := range []struct {
		name      string
		origin    string
		secFetch  string
		devHeader string
		wantCode  int
	}{
		{name: "foreign origin", origin: "https://evil.example", devHeader: "1", wantCode: http.StatusForbidden},
		{name: "cross-site fetch", origin: "http://127.0.0.1:5173", secFetch: "cross-site", devHeader: "1", wantCode: http.StatusForbidden},
		{name: "other loopback port", origin: "http://127.0.0.1:9999", devHeader: "1", wantCode: http.StatusForbidden},
		{name: "missing entry header", origin: "http://127.0.0.1:5173", devHeader: "", wantCode: http.StatusBadRequest},
	} {
		req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:5173/api/dev/session", http.NoBody)
		req.Host = "127.0.0.1:5173"
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		if tc.secFetch != "" {
			req.Header.Set("Sec-Fetch-Site", tc.secFetch)
		}
		if tc.devHeader != "" {
			req.Header.Set("X-NoOne-Dev-Entry", tc.devHeader)
		}
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != tc.wantCode {
			t.Errorf("%s: status = %d, want %d (body=%s)", tc.name, rec.Code, tc.wantCode, rec.Body.String())
		}
	}

	// 3. Valid dev browser entry from configured dev origin returns token + sets cookie
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:5173/api/dev/session", http.NoBody)
	req.Host = "127.0.0.1:5173"
	req.Header.Set("Origin", "http://127.0.0.1:5173")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("X-NoOne-Dev-Entry", "1")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid POST /api/dev/session status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var sessionResp struct {
		Token        string `json:"token"`
		APIURL       string `json:"api_url"`
		DevURL       string `json:"dev_url"`
		WorkspaceDir string `json:"workspace_dir"`
		SessionMode  string `json:"session_mode"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &sessionResp); err != nil {
		t.Fatalf("decode dev session response: %v", err)
	}
	if sessionResp.Token != expectedToken {
		t.Fatalf("token = %q, want %q", sessionResp.Token, expectedToken)
	}
	if sessionResp.APIURL != "http://127.0.0.1:18760" || sessionResp.DevURL != "http://127.0.0.1:5173" {
		t.Fatalf("unexpected urls in response: %+v", sessionResp)
	}
	if sessionResp.WorkspaceDir != svc.WorkspaceDir() || sessionResp.SessionMode != "dev_browser" {
		t.Fatalf("unexpected metadata in response: %+v", sessionResp)
	}
	setCookie := rec.Header().Get("Set-Cookie")
	if !strings.Contains(setCookie, "noone_session="+expectedToken) || !strings.Contains(setCookie, "HttpOnly") {
		t.Fatalf("expected HttpOnly noone_session cookie, got %q", setCookie)
	}

	// 4. Returned token authenticates protected API calls
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:5173/api/sites", http.NoBody)
	req.Host = "127.0.0.1:5173"
	req.Header.Set("X-NoOne-Token", sessionResp.Token)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/sites with dev session token status = %d, body = %s", rec.Code, rec.Body.String())
	}
}
