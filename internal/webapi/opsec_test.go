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
	if rec.Header().Get(opsec.HeaderOpsec) != "" {
		t.Fatalf("400 pre-execution response unexpectedly carried NO OPSEC header: %q/%q", rec.Header().Get(opsec.HeaderOpsec), rec.Header().Get(opsec.HeaderOpsecOperation))
	}

	rec = send(http.MethodPost, "/api/sites/missing-site/cmd/exec", `{"cmd":"id"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cmd exec with OPSEC enabled status = %d, want 403 blocked, body=%s", rec.Code, rec.Body.String())
	}
	if errBody := decodeAPIError(t, rec); errBody.ErrorCode != "opsec_blocked" {
		t.Fatalf("blocked cmd exec error_code = %q, want opsec_blocked", errBody.ErrorCode)
	}
	if rec.Header().Get(opsec.HeaderOpsec) != "" {
		t.Fatalf("blocked pre-execution response unexpectedly carried NO OPSEC header: %q/%q", rec.Header().Get(opsec.HeaderOpsec), rec.Header().Get(opsec.HeaderOpsecOperation))
	}

	// Test opsecResponseWriter via an actual executed NO OPSEC route (unreachable endpoint returns 502/500 after dispatch).
	createRec := send(http.MethodPost, "/api/sites", `{"name":"opsec-test","runtime":"php","endpoint":"http://127.0.0.1:1/shell.php"}`)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create site status = %d, body=%s", createRec.Code, createRec.Body.String())
	}
	var created struct {
		Site struct {
			ID string `json:"id"`
		} `json:"site"`
	}
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil || created.Site.ID == "" {
		t.Fatalf("decode created site: %v, body=%s", err, createRec.Body.String())
	}
	// A JSON body cannot opt out of the gate (EnforceOpsec is json:"-").
	rec = send(http.MethodPost, "/api/sites/"+created.Site.ID+"/cmd/exec", `{"cmd":"id","EnforceOpsec":false}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("blocked cmd.exec status = %d, want 403 (body=%s)", rec.Code, rec.Body.String())
	}
	if errBody := decodeAPIError(t, rec); errBody.ErrorCode != "opsec_blocked" {
		t.Fatalf("blocked cmd.exec error_code = %q, want opsec_blocked", errBody.ErrorCode)
	}
	if rec.Header().Get(opsec.HeaderOpsec) != "" {
		t.Fatalf("blocked cmd.exec unexpectedly carried NO OPSEC header: %q/%q", rec.Header().Get(opsec.HeaderOpsec), rec.Header().Get(opsec.HeaderOpsecOperation))
	}

	// Other NO OPSEC operations remain warning-only (not intercepted) while OPSEC is on.
	rec = send(http.MethodPost, "/api/sites/"+created.Site.ID+"/files/mkdir", `{"path":"/tmp/noone-opsec-test-dir"}`)
	if rec.Code == http.StatusBadRequest || rec.Code == http.StatusNotFound || rec.Code == http.StatusForbidden {
		t.Fatalf("expected remote mkdir attempt status, got %d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get(opsec.HeaderOpsec) != opsec.HeaderValueNoOpsec || rec.Header().Get(opsec.HeaderOpsecOperation) != opsec.OperationFileMkdir {
		t.Fatalf("executed file.mkdir status=%d warning headers = %q/%q", rec.Code, rec.Header().Get(opsec.HeaderOpsec), rec.Header().Get(opsec.HeaderOpsecOperation))
	}

	rec = send(http.MethodGet, "/api/sites/"+created.Site.ID+"/files/list", "")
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
	rec = send(http.MethodPost, "/api/sites/"+created.Site.ID+"/cmd/exec", `{"cmd":"id"}`)
	if rec.Code == http.StatusForbidden {
		t.Fatalf("OPSEC-disabled cmd.exec was still blocked: %s", rec.Body.String())
	}
	if rec.Header().Get(opsec.HeaderOpsec) != "" {
		t.Fatalf("OPSEC-disabled response still carried NO OPSEC header: %q", rec.Header().Get(opsec.HeaderOpsec))
	}

	// Re-enabling OPSEC restores the command interception gate.
	rec = send(http.MethodPut, "/api/opsec", `{"enabled":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("re-enable OPSEC status = %d, body=%s", rec.Code, rec.Body.String())
	}
	rec = send(http.MethodPost, "/api/sites/"+created.Site.ID+"/cmd/exec", `{"cmd":"id"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("re-enabled OPSEC did not restore cmd.exec blocking: %d %s", rec.Code, rec.Body.String())
	}

	rec = send(http.MethodPut, "/api/opsec", `{}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT /api/opsec missing enabled status = %d, want 400", rec.Code)
	}
}
