package webapi_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"noone/internal/opsec"
)

func TestOpsecModeDefaultWarningsAndToggle(t *testing.T) {
	srv, _, token := newTestServer(t)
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

	rec := send(http.MethodGet, "/api/opsec", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/opsec status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var status struct {
		Enabled       bool              `json:"enabled"`
		PolicyVersion int               `json:"policy_version"`
		Operations    []opsec.Operation `json:"operations"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
		t.Fatalf("decode opsec status: %v", err)
	}
	if !status.Enabled {
		t.Fatal("OPSEC mode should default to enabled")
	}
	if status.PolicyVersion != opsec.PolicyVersion {
		t.Fatalf("policy_version = %d, want %d", status.PolicyVersion, opsec.PolicyVersion)
	}
	foundCommand := false
	for _, op := range status.Operations {
		if op.ID == opsec.OperationCommandExec {
			foundCommand = op.NoOpsec
		}
	}
	if !foundCommand {
		t.Fatal("OPSEC catalog must mark cmd.exec as NO OPSEC")
	}

	rec = send(http.MethodPost, "/api/sites/missing-site/cmd/exec", "{")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("cmd exec missing-site status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get(opsec.HeaderOpsec) != opsec.HeaderValueNoOpsec || rec.Header().Get(opsec.HeaderOpsecOperation) != opsec.OperationCommandExec {
		t.Fatalf("cmd.exec warning headers = %q/%q", rec.Header().Get(opsec.HeaderOpsec), rec.Header().Get(opsec.HeaderOpsecOperation))
	}

	rec = send(http.MethodGet, "/api/sites/missing-site/files/list", "")
	if rec.Header().Get(opsec.HeaderOpsec) != "" {
		t.Fatalf("read-only file list unexpectedly carried NO OPSEC header: %q", rec.Header().Get(opsec.HeaderOpsec))
	}

	rec = send(http.MethodPut, "/api/opsec", `{"enabled":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("disable OPSEC status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil || status.Enabled {
		t.Fatalf("disable OPSEC response = %s (err=%v)", rec.Body.String(), err)
	}
	rec = send(http.MethodPost, "/api/sites/missing-site/cmd/exec", "{")
	if rec.Header().Get(opsec.HeaderOpsec) != "" {
		t.Fatalf("OPSEC-disabled response still carried NO OPSEC header: %q", rec.Header().Get(opsec.HeaderOpsec))
	}

	rec = send(http.MethodPut, "/api/opsec", `{}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT /api/opsec missing enabled status = %d, want 400", rec.Code)
	}
}
