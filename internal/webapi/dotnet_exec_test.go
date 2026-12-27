package webapi_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"noone/internal/app"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/sessiontest"
	"noone/internal/dotnetexec"
	"noone/internal/opsec"
	"noone/internal/store"
)

func TestWebAPIDotNetExecRoutesStatusHistoryArtifactAndLegacyUpgrade(t *testing.T) {
	ctx := context.Background()
	srv, svc, token := newTestServer(t)
	h := srv.Handler()

	send := func(method, path string, body []byte) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://127.0.0.1:18760"+path, bytes.NewReader(body))
		req.Header.Set("X-NoOne-Token", token)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	psk := make([]byte, 32)
	for i := range psk {
		psk[i] = byte(0x41 + i)
	}
	var legacyHandlerCalls atomic.Int32
	legacyRealSrv, _ := sessiontest.NewServer(t, psk, func(_ context.Context, req map[string]any) map[string]any {
		legacyHandlerCalls.Add(1)
		if ntlv.ScalarString(req["plugin_id"]) == dotnetexec.SnippetPluginID {
			return map[string]any{
				"status":     "ok",
				"runtime":    "dotnet",
				"plugin_id":  dotnetexec.SnippetPluginID,
				"plugin_ver": dotnetexec.PluginVersion,
				"data": map[string]any{
					"ok":               true,
					"backend":          "roslyn",
					"mode":             "body",
					"assembly_name":    "Snippet../evil\r\n",
					"entry_class":      "NoOneSnippetBody",
					"assembly_bytes":   []byte("MZ\x90\x00snippet-dll"),
					"user_line_offset": 10,
					"diagnostics":      []any{},
				},
			}
		}
		return map[string]any{"status": "ok"}
	})

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:             "WebAPI-DotNet-Exec",
		Runtime:          "dotnet",
		Endpoint:         legacyRealSrv.URL,
		PSKHex:           "4142434445464748494a4b4c4d4e4f505152535455565758595a5b5c5d5e5f60",
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	// 1. Open site window supports tab=dotnet_exec.
	winRec := send(http.MethodPost, "/api/windows/site/"+site.ID, []byte(`{"tab":"dotnet_exec"}`))
	if winRec.Code != http.StatusOK {
		t.Fatalf("POST window tab=dotnet_exec status=%d body=%s", winRec.Code, winRec.Body.String())
	}

	// 2. GET /dotnet-exec/status works locally with zero remote RPCs.
	statusRec := send(http.MethodGet, "/api/sites/"+site.ID+"/dotnet-exec/status", nil)
	if statusRec.Code != http.StatusOK {
		t.Fatalf("GET status=%d body=%s", statusRec.Code, statusRec.Body.String())
	}
	if legacyHandlerCalls.Load() != 0 {
		t.Fatalf("GET /dotnet-exec/status made %d remote calls, want 0", legacyHandlerCalls.Load())
	}

	// 3. Oversized inline assembly (>512 KiB) returns 412 connector_upgrade_required on legacy connector.
	largeAsm := bytes.Repeat([]byte{0x41}, dotnetexec.MaxInlineAssemblyBytes+128)
	asmBody, _ := json.Marshal(map[string]any{
		"action":         "inspect",
		"payload_base64": base64.StdEncoding.EncodeToString(largeAsm),
	})
	asmRec := send(http.MethodPost, "/api/sites/"+site.ID+"/dotnet-exec/assembly/inspect", asmBody)
	if asmRec.Code != http.StatusPreconditionFailed {
		t.Fatalf("large asm on legacy status=%d want 412, body=%s", asmRec.Code, asmRec.Body.String())
	}
	if errBody := decodeAPIError(t, asmRec); errBody.ErrorCode != "connector_upgrade_required" {
		t.Fatalf("large asm error_code=%q, want connector_upgrade_required", errBody.ErrorCode)
	}

	// 4. Roslyn compiler install on legacy connector returns 412 connector_upgrade_required.
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	f, _ := zw.Create("dummy.dll")
	_, _ = f.Write([]byte("MZ"))
	_ = zw.Close()
	compBody, _ := json.Marshal(map[string]any{
		"action":      "install",
		"pack_base64": base64.StdEncoding.EncodeToString(zipBuf.Bytes()),
	})
	compRec := send(http.MethodPost, "/api/sites/"+site.ID+"/dotnet-exec/compiler/install", compBody)
	if compRec.Code != http.StatusPreconditionFailed {
		t.Fatalf("compiler install on legacy status=%d want 412, body=%s", compRec.Code, compRec.Body.String())
	}
	if errBody := decodeAPIError(t, compRec); errBody.ErrorCode != "connector_upgrade_required" {
		t.Fatalf("compiler install error_code=%q, want connector_upgrade_required", errBody.ErrorCode)
	}

	// 5. Snippet compile caches artifact and GET /artifacts/{artifactId} returns safe Content-Disposition.
	compileRec := send(http.MethodPost, "/api/sites/"+site.ID+"/dotnet-exec/snippet/compile", []byte(`{"mode":"body","body":"return 42;"}`))
	if compileRec.Code != http.StatusOK {
		t.Fatalf("compile status=%d body=%s", compileRec.Code, compileRec.Body.String())
	}
	var compileEnv struct {
		EntryID string `json:"entry_id"`
		Status  string `json:"status"`
		Data    struct {
			ArtifactID string `json:"artifact_id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(compileRec.Body.Bytes(), &compileEnv); err != nil {
		t.Fatalf("unmarshal compile response: %v", err)
	}
	if compileEnv.EntryID == "" || compileEnv.Data.ArtifactID == "" {
		t.Fatalf("missing entry_id or artifact_id: %+v", compileEnv)
	}

	artRec := send(http.MethodGet, "/api/sites/"+site.ID+"/dotnet-exec/artifacts/"+compileEnv.Data.ArtifactID, nil)
	if artRec.Code != http.StatusOK {
		t.Fatalf("GET artifact status=%d body=%s", artRec.Code, artRec.Body.String())
	}
	if cd := artRec.Header().Get("Content-Disposition"); !strings.Contains(cd, "attachment") || strings.ContainsAny(cd, "\r\n") {
		t.Fatalf("unsafe Content-Disposition header %q", cd)
	}
	if artRec.Body.String() != "MZ\x90\x00snippet-dll" {
		t.Fatalf("artifact bytes mismatch: %q", artRec.Body.Bytes())
	}

	// 6. GET /dotnet-exec/history returns persisted append-only entry.
	histRec := send(http.MethodGet, "/api/sites/"+site.ID+"/dotnet-exec/history?panel=snippet&limit=10", nil)
	if histRec.Code != http.StatusOK {
		t.Fatalf("GET history status=%d body=%s", histRec.Code, histRec.Body.String())
	}
	var histResp struct {
		Entries []store.DotNetExecHistoryEntry `json:"entries"`
	}
	if err := json.Unmarshal(histRec.Body.Bytes(), &histResp); err != nil {
		t.Fatalf("unmarshal history: %v", err)
	}
	if len(histResp.Entries) != 1 || histResp.Entries[0].ID != compileEnv.EntryID {
		t.Fatalf("unexpected history entries: %+v", histResp.Entries)
	}

	// 7. Cross-site artifact ownership check returns 404 artifact_not_found.
	otherSite, err := svc.CreateSite(ctx, app.CreateSiteInput{Name: "Other-DotNet", Runtime: "dotnet"})
	if err != nil {
		t.Fatalf("CreateSite other: %v", err)
	}
	crossRec := send(http.MethodGet, "/api/sites/"+otherSite.ID+"/dotnet-exec/artifacts/"+compileEnv.Data.ArtifactID, nil)
	if crossRec.Code != http.StatusNotFound {
		t.Fatalf("cross-site artifact status=%d want 404, body=%s", crossRec.Code, crossRec.Body.String())
	}

	// 8. compiler/install rejects action=status with 400 invalid_input and 412 skips OPSEC header.
	badCompRec := send(http.MethodPost, "/api/sites/"+site.ID+"/dotnet-exec/compiler/install", []byte(`{"action":"status"}`))
	if badCompRec.Code != http.StatusBadRequest {
		t.Fatalf("compiler/install action=status code=%d want 400, body=%s", badCompRec.Code, badCompRec.Body.String())
	}
	if got := asmRec.Header().Get(opsec.HeaderOpsec); got != "" {
		t.Fatalf("412 pre-execution rejection emitted OPSEC header %q", got)
	}

	// 9. history rejects invalid include_response with 400 invalid_input and supports entry_id detail lookup.
	badHistRec := send(http.MethodGet, "/api/sites/"+site.ID+"/dotnet-exec/history?include_response=bogus", nil)
	if badHistRec.Code != http.StatusBadRequest {
		t.Fatalf("history invalid include_response code=%d want 400, body=%s", badHistRec.Code, badHistRec.Body.String())
	}
	noneHistRec := send(http.MethodGet, "/api/sites/"+site.ID+"/dotnet-exec/history?include_response=none&limit=10", nil)
	if noneHistRec.Code != http.StatusOK {
		t.Fatalf("GET history include_response=none status=%d body=%s", noneHistRec.Code, noneHistRec.Body.String())
	}
	var noneHistResp struct {
		Entries []store.DotNetExecHistoryEntry `json:"entries"`
	}
	if err := json.Unmarshal(noneHistRec.Body.Bytes(), &noneHistResp); err != nil {
		t.Fatalf("unmarshal history none: %v", err)
	}
	if len(noneHistResp.Entries) != 1 || len(noneHistResp.Entries[0].Response) != 0 {
		t.Fatalf("expected omitted response with include_response=none, got %+v", noneHistResp.Entries)
	}
	entryRec := send(http.MethodGet, "/api/sites/"+site.ID+"/dotnet-exec/history?entry_id="+compileEnv.EntryID+"&include_response=none", nil)
	if entryRec.Code != http.StatusOK {
		t.Fatalf("GET history entry_id status=%d body=%s", entryRec.Code, entryRec.Body.String())
	}
	var entryResp struct {
		Entries []store.DotNetExecHistoryEntry `json:"entries"`
	}
	if err := json.Unmarshal(entryRec.Body.Bytes(), &entryResp); err != nil {
		t.Fatalf("unmarshal history entry_id: %v", err)
	}
	if len(entryResp.Entries) != 1 || entryResp.Entries[0].ID != compileEnv.EntryID || len(entryResp.Entries[0].Response) == 0 {
		t.Fatalf("expected full response for entry_id=%q, got %+v", compileEnv.EntryID, entryResp.Entries)
	}
}
