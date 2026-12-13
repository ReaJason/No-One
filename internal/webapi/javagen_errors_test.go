package webapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"noone/internal/app"
	"noone/internal/mcpserver"
	"noone/internal/secrets"
)

func TestPreviewAndScriptEndpointsReturn503WhenJavaGenUnavailable(t *testing.T) {
	ws := t.TempDir()
	sec, err := secrets.NewFileStore(filepath.Join(ws, "keyring"))
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	svc, err := app.Open(app.Options{WorkspaceDir: ws, SecretStore: sec})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	site, err := svc.CreateSite(context.Background(), app.CreateSiteInput{
		Name:    "Java503Site",
		Runtime: "java",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	t.Setenv("NOONE_JAVAGEN_DIR", filepath.Join(t.TempDir(), "missing"))
	const tok = "test-token"
	srv := NewWithToken(svc, mcpserver.New(svc), nil, "", tok)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	validJavaOpts := map[string]any{
		"container":  "tomcat",
		"component":  "jakarta_filter",
		"target_jdk": 17,
		"packer":     "jsp",
		"traffic_match": map[string]any{
			"mode":  "header",
			"name":  "X-Gate",
			"value": "tok",
		},
	}

	post := func(path string, payload any) *http.Response {
		b, _ := json.Marshal(payload)
		req, _ := http.NewRequest(http.MethodPost, ts.URL+path, bytes.NewReader(b))
		req.Header.Set("X-NoOne-Token", tok)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("POST %s: %v", path, err)
		}
		return resp
	}

	for _, tc := range []struct {
		path    string
		payload map[string]any
	}{
		{"/api/scripts/preview", map[string]any{"runtime": "java", "java_options": validJavaOpts}},
		{"/api/sites/" + site.ID + "/script", map[string]any{"java_options": validJavaOpts}},
		{"/api/sites/" + site.ID + "/rotate-key", map[string]any{"java_options": validJavaOpts}},
	} {
		resp := post(tc.path, tc.payload)
		var body struct {
			ErrorCode string `json:"error_code"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("POST %s status = %d, want 503 (code=%s)", tc.path, resp.StatusCode, body.ErrorCode)
		}
		if body.ErrorCode != "javagen_unavailable" {
			t.Fatalf("POST %s error_code = %q, want javagen_unavailable", tc.path, body.ErrorCode)
		}
	}
}
