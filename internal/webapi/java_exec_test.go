package webapi_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"noone/internal/opsec"
)

func TestJavaExecWebAPIEnvelopeAndHistory(t *testing.T) {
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

	// Non-Java site rejects probe & bytecode with unsupported_runtime (proving envelope parsing succeeded).
	createRec := send(http.MethodPost, "/api/sites", `{"name":"je-webapi-node","runtime":"nodejs","endpoint":"http://127.0.0.1:1/node"}`)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create site status = %d, body=%s", createRec.Code, createRec.Body.String())
	}
	var created struct {
		Site struct {
			ID string `json:"id"`
		} `json:"site"`
	}
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil || created.Site.ID == "" {
		t.Fatalf("decode site: %v body=%s", err, createRec.Body.String())
	}
	siteID := created.Site.ID

	// /probe accepts empty body, flat JSON, and {"action":"probe","args":{...}} envelope; malformed JSON is 400 invalid_input.
	if rec := send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/probe", "{"); rec.Code != http.StatusBadRequest {
		t.Fatalf("probe malformed status = %d, body=%s", rec.Code, rec.Body.String())
	} else if errBody := decodeAPIError(t, rec); errBody.ErrorCode != "invalid_input" {
		t.Fatalf("probe malformed error_code = %q, want invalid_input", errBody.ErrorCode)
	}
	for _, tc := range []struct {
		name string
		body string
	}{
		{"empty body", ""},
		{"flat json", `{"staging_path":"/tmp"}`},
		{"action envelope", `{"action":"probe","args":{"staging_path":"/tmp"}}`},
	} {
		rec := send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/probe", tc.body)
		if errBody := decodeAPIError(t, rec); errBody.ErrorCode != "unsupported_runtime" {
			t.Fatalf("probe (%s) status=%d error_code=%q, want unsupported_runtime (body=%s)", tc.name, rec.Code, errBody.ErrorCode, rec.Body.String())
		}
	}

	// /bytecode accepts both {"action":"exec","args":{...}} envelope and flat JSON.
	for _, tc := range []struct {
		name string
		body string
	}{
		{"flat json", `{"class_bytes_hex":"cafebabe","method":"run"}`},
		{"action envelope", `{"action":"exec","args":{"class_bytes_hex":"cafebabe","method":"run"}}`},
	} {
		rec := send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/bytecode", tc.body)
		if errBody := decodeAPIError(t, rec); errBody.ErrorCode != "unsupported_runtime" {
			t.Fatalf("bytecode (%s) status=%d error_code=%q, want unsupported_runtime (body=%s)", tc.name, rec.Code, errBody.ErrorCode, rec.Body.String())
		}
	}

	// /history validates include_response and returns entries list.
	if rec := send(http.MethodGet, "/api/sites/"+siteID+"/java-exec/history?include_response=bogus", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("history bogus include_response status = %d, want 400", rec.Code)
	}
	for _, mode := range []string{"all", "latest", "none"} {
		rec := send(http.MethodGet, "/api/sites/"+siteID+"/java-exec/history?panel=bytecode&include_response="+mode, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("history mode=%s status=%d body=%s", mode, rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get(opsec.HeaderOpsec); got != "" {
			t.Fatalf("GET history must not emit %s header, got %q", opsec.HeaderOpsec, got)
		}
		var out struct {
			Entries []any `json:"entries"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode history: %v", err)
		}
	}
}

func TestJavaExecWebAPISnippetModeAndOpsecHeaders(t *testing.T) {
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

	createRec := send(http.MethodPost, "/api/sites", `{"name":"je-webapi-java","runtime":"java","endpoint":"http://127.0.0.1:1/nnep"}`)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create java site status = %d, body=%s", createRec.Code, createRec.Body.String())
	}
	var created struct {
		Site struct {
			ID string `json:"id"`
		} `json:"site"`
	}
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil || created.Site.ID == "" {
		t.Fatalf("decode site: %v body=%s", err, createRec.Body.String())
	}
	siteID := created.Site.ID

	// Conflicting template and mode -> pre-execution 400 invalid_input without OPSEC header
	rec := send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/snippet/compile", `{"template":"body","mode":"class","body":"return \"x\";"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("conflicting template/mode status = %d, want 400 (body=%s)", rec.Code, rec.Body.String())
	}
	if errBody := decodeAPIError(t, rec); errBody.ErrorCode != "invalid_input" {
		t.Fatalf("conflicting template/mode error_code = %q, want invalid_input", errBody.ErrorCode)
	}
	if got := rec.Header().Get(opsec.HeaderOpsec); got != "" {
		t.Fatalf("400 response must not emit %s header, got %q", opsec.HeaderOpsec, got)
	}

	// Unsupported mode value -> pre-execution 400 invalid_input without OPSEC header
	rec = send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/snippet/run", `{"mode":"invalid_mode","body":"return \"x\";"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid mode status = %d, want 400 (body=%s)", rec.Code, rec.Body.String())
	}
	if errBody := decodeAPIError(t, rec); errBody.ErrorCode != "invalid_input" {
		t.Fatalf("invalid mode error_code = %q, want invalid_input", errBody.ErrorCode)
	}
	if got := rec.Header().Get(opsec.HeaderOpsec); got != "" {
		t.Fatalf("400 response must not emit %s header, got %q", opsec.HeaderOpsec, got)
	}

	// Read-only history GET must never carry OPSEC headers
	rec = send(http.MethodGet, "/api/sites/"+siteID+"/java-exec/history", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("history status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get(opsec.HeaderOpsec); got != "" {
		t.Fatalf("GET history must not emit %s header, got %q", opsec.HeaderOpsec, got)
	}

	// Valid mode="body" passes pre-execution validation (returns 200 compile_error or 503 if javagen absent)
	// and emits X-NoOne-OPSEC: no-opsec with operation java.code_exec.snippet while OPSEC is enabled.
	rec = send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/snippet/compile", `{"mode":"body","body":"int broken = ;"}`)
	if rec.Code != http.StatusOK && rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("snippet compile with mode=body status = %d, want 200 or 503 (body=%s)", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get(opsec.HeaderOpsec); got != opsec.HeaderValueNoOpsec {
		t.Fatalf("%s = %q, want %q (status=%d)", opsec.HeaderOpsec, got, opsec.HeaderValueNoOpsec, rec.Code)
	}
	if got := rec.Header().Get(opsec.HeaderOpsecOperation); got != opsec.OperationJavaCodeExecSnippet {
		t.Fatalf("%s = %q, want %q", opsec.HeaderOpsecOperation, got, opsec.OperationJavaCodeExecSnippet)
	}

	// Disabling OPSEC removes the response warning headers.
	rec = send(http.MethodPut, "/api/opsec", `{"enabled":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("disable opsec status = %d, body=%s", rec.Code, rec.Body.String())
	}
	rec = send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/snippet/compile", `{"mode":"body","body":"int broken = ;"}`)
	if rec.Code != http.StatusOK && rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("snippet compile (opsec off) status = %d, want 200 or 503 (body=%s)", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get(opsec.HeaderOpsec); got != "" {
		t.Fatalf("OPSEC-disabled response must not emit %s header, got %q", opsec.HeaderOpsec, got)
	}
}
