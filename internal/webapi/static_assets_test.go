package webapi_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"noone/internal/app"
	"noone/internal/mcpserver"
	"noone/internal/webapi"
)

func TestNestedStaticAssetServedWithSlashPaths(t *testing.T) {
	svc, err := app.Open(app.Options{WorkspaceDir: t.TempDir()})
	if err != nil {
		t.Fatalf("open app: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	staticFS := fstest.MapFS{
		"index.html":         &fstest.MapFile{Data: []byte("<!doctype html><html><head></head><body>ok</body></html>")},
		"assets/index.js":    &fstest.MapFile{Data: []byte("console.log('ok')")},
		"assets/style.css":   &fstest.MapFile{Data: []byte("body{color:red}")},
		"assets/icon.svg":    &fstest.MapFile{Data: []byte("<svg></svg>")},
		"nested/page/app.js": &fstest.MapFile{Data: []byte("nested")},
	}
	srv := webapi.NewWithToken(svc, mcpserver.New(svc), staticFS, "", "{{SECRET_test_token}}")
	handler := srv.Handler()

	for assetPath, wantBody := range map[string]string{
		"/assets/index.js":    "console.log('ok')",
		"/assets/style.css":   "body{color:red}",
		"/assets/icon.svg":    "<svg></svg>",
		"/nested/page/app.js": "nested",
	} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18760"+assetPath, http.NoBody)
		req.Host = "127.0.0.1:18760"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200 (body=%q)", assetPath, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), wantBody) {
			t.Fatalf("GET %s body = %q, want %q", assetPath, rec.Body.String(), wantBody)
		}
	}
}
