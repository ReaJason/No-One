package webapi_test

import (
	"bytes"
	"encoding/json"
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"noone/internal/opsec"
	"noone/internal/webapi"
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

	// All 15 /java-exec/* endpoints on an offline non-Java site must immediately return 400 unsupported_runtime (L2, N7).
	for _, ep := range []struct {
		method string
		suffix string
		body   string
	}{
		{http.MethodPost, "/java-exec/probe", `{"staging_path":"/tmp"}`},
		{http.MethodPost, "/java-exec/bytecode", `{"class_bytes_hex":"cafebabe","method":"run"}`},
		{http.MethodPost, "/java-exec/snippet/compile", `{"template":"body","body":"return \"x\";"}`},
		{http.MethodPost, "/java-exec/snippet/run", `{"template":"body","body":"return \"x\";"}`},
		{http.MethodPost, "/java-exec/jna/runtime", `{"action":"status"}`},
		{http.MethodPost, "/java-exec/jna/native", `{"action":"list_handles"}`},
		{http.MethodPost, "/java-exec/jar/load", `{"action":"load_disk","path":"/tmp/a.jar"}`},
		{http.MethodPost, "/java-exec/jar/inspect", `{"action":"list_jars"}`},
		{http.MethodPost, "/java-exec/jar/invoke", `{"jar_id":"jar_1","class_name":"A","method":"run"}`},
		{http.MethodPost, "/java-exec/jar/unload", `{"jar_id":"jar_1"}`},
		{http.MethodPost, "/java-exec/native/probe", `{}`},
		{http.MethodPost, "/java-exec/native/shellcode", `{"payload_hex":"90","declared_os":"linux","declared_arch":"x86_64","declared_bits":"64"}`},
		{http.MethodPost, "/java-exec/native/pe", `{"payload_path":"/tmp/a.exe"}`},
		{http.MethodGet, "/java-exec/history?panel=bytecode&include_response=all", ""},
		{http.MethodGet, "/java-exec/artifacts/jeart_123", ""},
	} {
		rec := send(ep.method, "/api/sites/"+siteID+ep.suffix, ep.body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s %s on non-Java site status=%d, want 400 (body=%s)", ep.method, ep.suffix, rec.Code, rec.Body.String())
		}
		if errBody := decodeAPIError(t, rec); errBody.ErrorCode != "unsupported_runtime" {
			t.Fatalf("%s %s on non-Java site error_code=%q, want unsupported_runtime", ep.method, ep.suffix, errBody.ErrorCode)
		}
	}

	// Create a Java site to verify /history query modes.
	javaCreateRec := send(http.MethodPost, "/api/sites", `{"name":"je-webapi-java-hist","runtime":"java","endpoint":"http://127.0.0.1:1/java"}`)
	if javaCreateRec.Code != http.StatusCreated {
		t.Fatalf("create java site status = %d, body=%s", javaCreateRec.Code, javaCreateRec.Body.String())
	}
	var createdJava struct {
		Site struct {
			ID string `json:"id"`
		} `json:"site"`
	}
	if err := json.Unmarshal(javaCreateRec.Body.Bytes(), &createdJava); err != nil || createdJava.Site.ID == "" {
		t.Fatalf("decode java site: %v", err)
	}
	javaSiteID := createdJava.Site.ID

	if rec := send(http.MethodGet, "/api/sites/"+javaSiteID+"/java-exec/history?include_response=bogus", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("history bogus include_response status = %d, want 400", rec.Code)
	}
	for _, mode := range []string{"all", "latest", "none"} {
		rec := send(http.MethodGet, "/api/sites/"+javaSiteID+"/java-exec/history?panel=bytecode&include_response="+mode, "")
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

func TestJavaExecWebAPIArtifactContentDispositionAndHistoryEntryID(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want string
	}{
		{"../evil\\dir/\x00\x1f\x7fDemo\r\n.class", "..evildirDemo.class"},
		{"/\\\r\n\x00\x7f", "artifact.class"},
		{"..", "artifact.class"},
		{"测试产物.class", "测试产物.class"},
	} {
		if got := webapi.SanitizeJavaExecArtifactFilename(tc.in); got != tc.want {
			t.Fatalf("SanitizeJavaExecArtifactFilename(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	repoRoot := filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", ".."))
	javagenDir := strings.TrimSpace(os.Getenv("NOONE_JAVAGEN_DIR"))
	if javagenDir == "" {
		candidate := filepath.Join(repoRoot, "build", "javagen")
		if _, err := os.Stat(filepath.Join(candidate, "javagen-cli.jar")); err == nil {
			javagenDir = candidate
		}
	}
	if javagenDir == "" {
		t.Skip("javagen-cli.jar not present; skipping real ECJ WebAPI artifact header test")
	}
	t.Setenv("NOONE_JAVAGEN_DIR", javagenDir)
	if p, err := exec.LookPath("javac"); err == nil {
		if resolved, rerr := filepath.EvalSymlinks(p); rerr == nil {
			p = resolved
		}
		t.Setenv("JAVA_HOME", filepath.Dir(filepath.Dir(p)))
	}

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

	createRec := send(http.MethodPost, "/api/sites", `{"name":"je-webapi-artifact","runtime":"java","endpoint":"http://127.0.0.1:1/java"}`)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create site status = %d: %s", createRec.Code, createRec.Body.String())
	}
	var created struct {
		Site struct {
			ID string `json:"id"`
		} `json:"site"`
	}
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode site: %v", err)
	}
	siteID := created.Site.ID

	// Compile a package-private class with non-ASCII identifier (valid in Snippet.java) to verify mime.FormatMediaType (no \uXXXX Go escape) & entry_id in history.
	compRec := send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/snippet/compile",
		`{"template":"class","source":"class 测试产物 { public String toString() { return \"ok\"; } }"}`)
	if compRec.Code != http.StatusOK {
		t.Fatalf("compile status = %d: %s", compRec.Code, compRec.Body.String())
	}
	var compEnv struct {
		EntryID string `json:"entry_id"`
		Status  string `json:"status"`
		Data    struct {
			ArtifactID string `json:"artifact_id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(compRec.Body.Bytes(), &compEnv); err != nil || compEnv.Status != "ok" || compEnv.Data.ArtifactID == "" || compEnv.EntryID == "" {
		t.Fatalf("unexpected compile response: err=%v body=%s", err, compRec.Body.String())
	}

	artRec := send(http.MethodGet, "/api/sites/"+siteID+"/java-exec/artifacts/"+compEnv.Data.ArtifactID, "")
	if artRec.Code != http.StatusOK {
		t.Fatalf("get artifact status = %d: %s", artRec.Code, artRec.Body.String())
	}
	disp := artRec.Header().Get("Content-Disposition")
	if strings.Contains(disp, `\u`) {
		t.Fatalf("Content-Disposition leaked Go \\uXXXX escape literal: %q", disp)
	}
	mediaType, params, err := mime.ParseMediaType(disp)
	if err != nil || mediaType != "attachment" || params["filename"] != "测试产物.class" {
		t.Fatalf("ParseMediaType(%q) = (%q, %+v, %v), want filename=测试产物.class", disp, mediaType, params, err)
	}

	// Verify persisted history response_json embeds matching entry_id (L2).
	histRec := send(http.MethodGet, "/api/sites/"+siteID+"/java-exec/history?include_response=all", "")
	if histRec.Code != http.StatusOK {
		t.Fatalf("history status = %d: %s", histRec.Code, histRec.Body.String())
	}
	var histOut struct {
		Entries []struct {
			ID       string `json:"id"`
			Response struct {
				EntryID string `json:"entry_id"`
			} `json:"response"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(histRec.Body.Bytes(), &histOut); err != nil || len(histOut.Entries) == 0 {
		t.Fatalf("decode history failed: err=%v body=%s", err, histRec.Body.String())
	}
	if histOut.Entries[0].ID != compEnv.EntryID || histOut.Entries[0].Response.EntryID != histOut.Entries[0].ID {
		t.Fatalf("history entry_id mismatch: row.ID=%q resp.EntryID=%q compEnv.EntryID=%q",
			histOut.Entries[0].ID, histOut.Entries[0].Response.EntryID, compEnv.EntryID)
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
