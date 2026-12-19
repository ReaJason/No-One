package webapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDesktopOriginCORSAndAuthentication(t *testing.T) {
	srv, _, token := newTestServer(t)
	h := srv.Handler()
	for _, origin := range []string{"mygo://localhost", "http://mygo.localhost"} {
		t.Run(origin, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/sites", http.NoBody)
			req.Header.Set("Origin", origin)
			req.Header.Set("Sec-Fetch-Site", "cross-site")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("without token: status = %d", rec.Code)
			}
			if got := rec.Header().Get("Access-Control-Allow-Origin"); got != origin {
				t.Fatalf("Access-Control-Allow-Origin = %q, want %q", got, origin)
			}

			req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/sites", http.NoBody)
			req.Header.Set("Origin", origin)
			req.Header.Set("Sec-Fetch-Site", "cross-site")
			req.Header.Set("X-NoOne-Token", token)
			rec = httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("with token: status = %d, body = %s", rec.Code, rec.Body.String())
			}
			if got := rec.Header().Get("Access-Control-Allow-Origin"); got != origin {
				t.Fatalf("Access-Control-Allow-Origin = %q, want %q", got, origin)
			}
		})
	}
}

func TestDesktopOriginPreflight(t *testing.T) {
	srv, _, _ := newTestServer(t)
	h := srv.Handler()
	for _, origin := range []string{"mygo://localhost", "http://mygo.localhost"} {
		t.Run(origin, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodOptions, "http://127.0.0.1/api/sites", http.NoBody)
			req.Header.Set("Origin", origin)
			req.Header.Set("Sec-Fetch-Site", "cross-site")
			req.Header.Set("Access-Control-Request-Method", "POST")
			req.Header.Set("Access-Control-Request-Headers", "content-type,x-noone-token")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusNoContent {
				t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
			}
			if got := rec.Header().Get("Access-Control-Allow-Origin"); got != origin {
				t.Fatalf("Access-Control-Allow-Origin = %q, want %q", got, origin)
			}
		})
	}
}

func TestForeignOriginsRejected(t *testing.T) {
	srv, _, token := newTestServer(t)
	h := srv.Handler()
	for _, origin := range []string{
		"https://example.com",
		"mygo://evil.test",
		"https://mygo.localhost",
		"http://evil.mygo.localhost",
		"http://mygo.localhost:8080",
		"null",
	} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/sites", http.NoBody)
		req.Header.Set("Origin", origin)
		req.Header.Set("X-NoOne-Token", token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("origin %q: status = %d", origin, rec.Code)
		}
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
			t.Errorf("origin %q: unexpected CORS header %q", origin, got)
		}
	}
}

func TestNonLoopbackHostHeaderRejected(t *testing.T) {
	srv, _, token := newTestServer(t)
	h := srv.Handler()
	for _, host := range []string{"example.com", "evil.test:18760", "192.168.1.5:18760", "0.0.0.0:18760"} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/sites", http.NoBody)
		req.Host = host
		req.Header.Set("X-NoOne-Token", token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("host %q: status = %d, want 403", host, rec.Code)
			continue
		}
		var body struct {
			ErrorCode string `json:"error_code"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.ErrorCode != "forbidden_host" {
			t.Errorf("host %q: error_code = %q (body=%s), want forbidden_host", host, body.ErrorCode, rec.Body.String())
		}
	}
}

func TestCrossSiteSecFetchSiteRejectedOnAPI(t *testing.T) {
	srv, _, token := newTestServer(t)
	h := srv.Handler()
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/sites", http.NoBody)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Header.Set("X-NoOne-Token", token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("Sec-Fetch-Site: cross-site status = %d, want 403 (body=%s)", rec.Code, rec.Body.String())
	}
}

func TestSessionCookieAllowsGETOnlyAndRejectsWriteMethods(t *testing.T) {
	srv, _, token := newTestServer(t)
	h := srv.Handler()

	// GET with only noone_session cookie succeeds
	getReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/sites", http.NoBody)
	getReq.AddCookie(&http.Cookie{Name: "noone_session", Value: token})
	getRec := httptest.NewRecorder()
	h.ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET with session cookie = %d, want 200 (body=%s)", getRec.Code, getRec.Body.String())
	}

	// Mutating methods with only noone_session cookie (no X-NoOne-Token header) must return 401
	cases := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/api/sites", `{"name":"csrf","runtime":"php"}`},
		{http.MethodPatch, "/api/sites/nonexistent", `{"name":"csrf"}`},
		{http.MethodPut, "/api/mcp/sites/nonexistent/permission", `{"scopes":["file:read"]}`},
		{http.MethodDelete, "/api/sites/nonexistent", ""},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(tc.method, "http://127.0.0.1"+tc.path, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(&http.Cookie{Name: "noone_session", Value: token})
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s with cookie-only auth: status = %d, want 401 (body=%s)", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}
