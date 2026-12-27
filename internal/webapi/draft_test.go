package webapi_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

var reInlineHex64 = regexp.MustCompile(`[0-9a-f]{64}`)

func TestPreviewScriptAndCreateWithDraftID(t *testing.T) {
	srv, _, token := newTestServer(t)
	h := srv.Handler()

	// 1. Preview script generates a server-held draft_id without exposing raw psk_hex in JSON
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/scripts/preview", bytes.NewBufferString(`{"runtime":"php"}`))
	req.Header.Set("X-NoOne-Token", token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("preview status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var rawMap map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &rawMap); err != nil {
		t.Fatalf("decode preview map: %v", err)
	}
	if _, leaked := rawMap["psk_hex"]; leaked {
		t.Fatalf("preview response must not expose psk_hex")
	}

	var preview struct {
		DraftID string `json:"draft_id"`
		Script  struct {
			Runtime  string `json:"runtime"`
			Filename string `json:"filename"`
			Content  string `json:"content"`
			SHA256   string `json:"sha256"`
		} `json:"script"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &preview); err != nil {
		t.Fatalf("decode preview: %v", err)
	}
	if !strings.HasPrefix(preview.DraftID, "draft_") {
		t.Fatalf("expected opaque draft_id, got %q", preview.DraftID)
	}
	if preview.Script.Filename != "noone.php" {
		t.Fatalf("expected noone.php, got %q", preview.Script.Filename)
	}
	inlinedPSK := reInlineHex64.FindString(preview.Script.Content)
	if len(inlinedPSK) != 64 {
		t.Fatalf("expected 64-hex inlined PSK in deployable script")
	}

	// 2. Preview for another runtime reusing the same draft_id keeps the same server-held PSK
	req2 := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/scripts/preview", bytes.NewBufferString(`{"runtime":"nodejs","draft_id":"`+preview.DraftID+`"}`))
	req2.Header.Set("X-NoOne-Token", token)
	req2.Header.Set("Content-Type", "application/json")
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("preview2 status = %d, body = %s", rec2.Code, rec2.Body.String())
	}
	var preview2 struct {
		DraftID string `json:"draft_id"`
		Script  struct {
			Content string `json:"content"`
		} `json:"script"`
	}
	if err := json.Unmarshal(rec2.Body.Bytes(), &preview2); err != nil {
		t.Fatalf("decode preview2: %v", err)
	}
	if preview2.DraftID != preview.DraftID || !strings.Contains(preview2.Script.Content, inlinedPSK) {
		t.Fatalf("expected preview2 to reuse server-held draft PSK")
	}

	// 3. Create site passing the draft_id, then verify GenerateScriptWithRequest produces the exact same SHA-256
	createBody, _ := json.Marshal(map[string]any{
		"name":     "Draft PHP Site",
		"runtime":  "php",
		"draft_id": preview.DraftID,
	})
	reqCreate := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/sites", bytes.NewReader(createBody))
	reqCreate.Header.Set("X-NoOne-Token", token)
	reqCreate.Header.Set("Content-Type", "application/json")
	recCreate := httptest.NewRecorder()
	h.ServeHTTP(recCreate, reqCreate)
	if recCreate.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body = %s", recCreate.Code, recCreate.Body.String())
	}
	var created struct {
		Site struct {
			ID string `json:"id"`
		} `json:"site"`
	}
	if err := json.Unmarshal(recCreate.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create: %v", err)
	}

	reqGen := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/sites/"+created.Site.ID+"/script", bytes.NewBufferString(`{}`))
	reqGen.Header.Set("X-NoOne-Token", token)
	reqGen.Header.Set("Content-Type", "application/json")
	recGen := httptest.NewRecorder()
	h.ServeHTTP(recGen, reqGen)
	if recGen.Code != http.StatusOK {
		t.Fatalf("generate status = %d, body = %s", recGen.Code, recGen.Body.String())
	}
	var generated struct {
		SHA256 string `json:"sha256"`
	}
	if err := json.Unmarshal(recGen.Body.Bytes(), &generated); err != nil {
		t.Fatalf("decode gen: %v", err)
	}
	if generated.SHA256 != preview.Script.SHA256 {
		t.Fatalf("expected generated script SHA256 %s to match preview %s", generated.SHA256, preview.Script.SHA256)
	}

	// 4. Reusing consumed draft_id must be rejected
	reqReuse := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/sites", bytes.NewReader(createBody))
	reqReuse.Header.Set("X-NoOne-Token", token)
	reqReuse.Header.Set("Content-Type", "application/json")
	recReuse := httptest.NewRecorder()
	h.ServeHTTP(recReuse, reqReuse)
	if recReuse.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when reusing consumed draft_id, got %d (%s)", recReuse.Code, recReuse.Body.String())
	}
}

func TestDraftConnectionValidation(t *testing.T) {
	srv, _, token := newTestServer(t)
	h := srv.Handler()

	// Create a valid server-held draft first
	reqPrev := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/scripts/preview", bytes.NewBufferString(`{"runtime":"php"}`))
	reqPrev.Header.Set("X-NoOne-Token", token)
	reqPrev.Header.Set("Content-Type", "application/json")
	recPrev := httptest.NewRecorder()
	h.ServeHTTP(recPrev, reqPrev)
	if recPrev.Code != http.StatusOK {
		t.Fatalf("preview status = %d, body = %s", recPrev.Code, recPrev.Body.String())
	}
	var prev struct {
		DraftID string `json:"draft_id"`
	}
	if err := json.Unmarshal(recPrev.Body.Bytes(), &prev); err != nil {
		t.Fatalf("decode preview: %v", err)
	}

	// Missing endpoint should fail with 400
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/sites/test-draft", bytes.NewBufferString(`{"runtime":"php","draft_id":"`+prev.DraftID+`"}`))
	req.Header.Set("X-NoOne-Token", token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing endpoint, got %d (%s)", rec.Code, rec.Body.String())
	}

	// Non-NNEP endpoint should fail cleanly with unauthenticated_response (502)
	dummy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("hello world"))
	}))
	defer dummy.Close()

	body, _ := json.Marshal(map[string]any{
		"runtime":  "php",
		"endpoint": dummy.URL,
		"draft_id": prev.DraftID,
	})
	req2 := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/sites/test-draft", bytes.NewReader(body))
	req2.Header.Set("X-NoOne-Token", token)
	req2.Header.Set("Content-Type", "application/json")
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 for non-NNEP response, got %d (%s)", rec2.Code, rec2.Body.String())
	}
}

func TestPreviewScriptWithBuiltinProfiles(t *testing.T) {
	srv, _, token := newTestServer(t)
	h := srv.Handler()

	cases := []struct {
		runtime      string
		profile      string
		wantFilename string
	}{
		{runtime: "java", profile: "jsp", wantFilename: "noone.jsp"},
		{runtime: "java", profile: "jspx", wantFilename: "noone.jspx"},
		{runtime: "php", profile: "standalone", wantFilename: "noone.php"},
		{runtime: "php", profile: "prepend", wantFilename: "noone-prepend.php"},
		{runtime: "dotnet", profile: "aspnet-core", wantFilename: "NoOneMiddleware.cs"},
		{runtime: "dotnet", profile: "iis-ashx", wantFilename: "noone.ashx"},
		{runtime: "dotnet", profile: "iis-aspx", wantFilename: "noone.aspx"},
		{runtime: "nodejs", profile: "cjs", wantFilename: "noone-middleware.js"},
		{runtime: "nodejs", profile: "esm", wantFilename: "noone-middleware.mjs"},
		{runtime: "asp", profile: "standalone", wantFilename: "noone.asp"},
	}

	var draftID string
	for _, tc := range cases {
		payload := map[string]any{
			"runtime": tc.runtime,
			"profile": tc.profile,
		}
		if draftID != "" {
			payload["draft_id"] = draftID
		}
		body, _ := json.Marshal(payload)
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/scripts/preview", bytes.NewReader(body))
		req.Header.Set("X-NoOne-Token", token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("preview %s/%s status = %d, body = %s", tc.runtime, tc.profile, rec.Code, rec.Body.String())
		}
		var out struct {
			DraftID string `json:"draft_id"`
			Script  struct {
				Profile     string `json:"profile"`
				Filename    string `json:"filename"`
				DeployGuide string `json:"deploy_guide"`
			} `json:"script"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode %s/%s: %v", tc.runtime, tc.profile, err)
		}
		if draftID == "" {
			draftID = out.DraftID
		} else if out.DraftID != draftID {
			t.Fatalf("expected shared draft_id %q, got %q", draftID, out.DraftID)
		}
		if out.Script.Filename != tc.wantFilename {
			t.Fatalf("preview %s/%s filename = %q, want %q", tc.runtime, tc.profile, out.Script.Filename, tc.wantFilename)
		}
		if strings.TrimSpace(out.Script.DeployGuide) == "" {
			t.Fatalf("preview %s/%s returned empty deploy_guide", tc.runtime, tc.profile)
		}
	}
}

func TestPreviewASMXRequiresSOAPTrafficProfile(t *testing.T) {
	srv, _, token := newTestServer(t)
	h := srv.Handler()

	send := func(payload map[string]any) *httptest.ResponseRecorder {
		body, _ := json.Marshal(payload)
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18760/api/scripts/preview", bytes.NewReader(body))
		req.Header.Set("X-NoOne-Token", token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	ok := send(map[string]any{
		"runtime":            "dotnet",
		"profile":            "iis-asmx",
		"traffic_profile_id": "nnep-soap-v1",
	})
	if ok.Code != http.StatusOK {
		t.Fatalf("ASMX SOAP preview status = %d, body = %s", ok.Code, ok.Body.String())
	}
	var out struct {
		Script struct {
			Profile  string `json:"profile"`
			Filename string `json:"filename"`
			Content  string `json:"content"`
		} `json:"script"`
	}
	if err := json.Unmarshal(ok.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode ASMX preview: %v", err)
	}
	if out.Script.Profile != "iis-asmx" || out.Script.Filename != "noone.asmx" {
		t.Fatalf("ASMX preview profile/filename = %q/%q", out.Script.Profile, out.Script.Filename)
	}
	for _, marker := range []string{"WebService", "SoapExtension", "SOAPAction"} {
		if !strings.Contains(out.Script.Content, marker) {
			t.Fatalf("ASMX preview content missing %q", marker)
		}
	}

	raw := send(map[string]any{
		"runtime":            "dotnet",
		"profile":            "iis-asmx",
		"traffic_profile_id": "nnep-http-raw-v1",
	})
	if raw.Code != http.StatusBadRequest {
		t.Fatalf("ASMX raw preview status = %d, want 400, body = %s", raw.Code, raw.Body.String())
	}
}

func TestCustomQueryParamsCRUDPersistence(t *testing.T) {
	srv, _, token := newTestServer(t)
	h := srv.Handler()

	sendJSON := func(method, path string, payload any) *httptest.ResponseRecorder {
		t.Helper()
		b, _ := json.Marshal(payload)
		req := httptest.NewRequest(method, "http://127.0.0.1:18760"+path, bytes.NewReader(b))
		req.Header.Set("X-NoOne-Token", token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	createRec := sendJSON(http.MethodPost, "/api/sites", map[string]any{
		"name":                "QueryParam-Site",
		"runtime":             "java",
		"custom_query_params": map[string]string{"nn_gate": "v1+special"},
	})
	if createRec.Code != http.StatusCreated {
		t.Fatalf("POST /api/sites = %d body=%s", createRec.Code, createRec.Body.String())
	}
	var created struct {
		Site struct {
			ID                    string   `json:"id"`
			CustomQueryParamNames []string `json:"custom_query_param_names"`
		} `json:"site"`
	}
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if len(created.Site.CustomQueryParamNames) != 1 || created.Site.CustomQueryParamNames[0] != "nn_gate" {
		t.Fatalf("created custom_query_param_names = %+v", created.Site.CustomQueryParamNames)
	}

	var siteResp struct {
		Site struct {
			ID                string            `json:"id"`
			CustomQueryParams map[string]string `json:"custom_query_params"`
		} `json:"site"`
	}
	initGetRec := sendJSON(http.MethodGet, "/api/sites/"+created.Site.ID, nil)
	if initGetRec.Code != http.StatusOK {
		t.Fatalf("initial GET /api/sites = %d body=%s", initGetRec.Code, initGetRec.Body.String())
	}
	if err := json.Unmarshal(initGetRec.Body.Bytes(), &siteResp); err != nil {
		t.Fatal(err)
	}
	if siteResp.Site.CustomQueryParams["nn_gate"] != "v1+special" {
		t.Fatalf("initial GET custom_query_params = %+v", siteResp.Site.CustomQueryParams)
	}

	// Update custom query params
	patchRec := sendJSON(http.MethodPatch, "/api/sites/"+siteResp.Site.ID, map[string]any{
		"custom_query_params": map[string]string{"nn_gate": "v2&ok"},
	})
	if patchRec.Code != http.StatusOK {
		t.Fatalf("PATCH /api/sites = %d body=%s", patchRec.Code, patchRec.Body.String())
	}
	getRec := sendJSON(http.MethodGet, "/api/sites/"+siteResp.Site.ID, nil)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET /api/sites = %d body=%s", getRec.Code, getRec.Body.String())
	}
	siteResp.Site.CustomQueryParams = nil
	if err := json.Unmarshal(getRec.Body.Bytes(), &siteResp); err != nil {
		t.Fatal(err)
	}
	if siteResp.Site.CustomQueryParams["nn_gate"] != "v2&ok" {
		t.Fatalf("updated custom_query_params = %+v", siteResp.Site.CustomQueryParams)
	}

	// Clear custom query params
	clearRec := sendJSON(http.MethodPatch, "/api/sites/"+siteResp.Site.ID, map[string]any{
		"custom_query_params": map[string]string{},
	})
	if clearRec.Code != http.StatusOK {
		t.Fatalf("clear PATCH = %d body=%s", clearRec.Code, clearRec.Body.String())
	}
	getRec2 := sendJSON(http.MethodGet, "/api/sites/"+siteResp.Site.ID, nil)
	siteResp.Site.CustomQueryParams = nil
	_ = json.Unmarshal(getRec2.Body.Bytes(), &siteResp)
	if len(siteResp.Site.CustomQueryParams) != 0 {
		t.Fatalf("expected empty custom_query_params after clear, got %+v", siteResp.Site.CustomQueryParams)
	}
}
