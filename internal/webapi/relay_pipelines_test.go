package webapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"noone/internal/comm/relay"
)

func TestRelayPipelinesRESTContract(t *testing.T) {
	srv, _, token := newTestServer(t)
	h := srv.Handler()

	// 1. GET /api/relay-pipelines lists seeded built-ins.
	rec := doAuthedJSON(t, h, token, http.MethodGet, "/api/relay-pipelines", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/relay-pipelines status = %d: %s", rec.Code, rec.Body.String())
	}
	var listRes struct {
		RelayPipelines []relay.PipelineSpec `json:"relay_pipelines"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listRes); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(listRes.RelayPipelines) < 5 {
		t.Fatalf("expected >= 5 builtin relay pipelines, got %d", len(listRes.RelayPipelines))
	}
	builtinID := listRes.RelayPipelines[0].ID

	// 2. POST /api/relay-pipelines rejects invalid pipeline with 400 relay_invalid_pipeline.
	rec = doAuthedJSON(t, h, token, http.MethodPost, "/api/relay-pipelines", map[string]any{
		"name":        "",
		"concurrency": "serial",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("POST invalid status = %d, want 400: %s", rec.Code, rec.Body.String())
	}
	if errBody := decodeAPIError(t, rec); errBody.ErrorCode != relay.ErrCodeInvalidPipeline {
		t.Fatalf("POST invalid error_code = %q, want %q", errBody.ErrorCode, relay.ErrCodeInvalidPipeline)
	}

	// 3. POST /api/relay-pipelines creates custom pipeline (201 Created).
	rec = doAuthedJSON(t, h, token, http.MethodPost, "/api/relay-pipelines", relay.PipelineSpec{
		Name:        "API Custom Relay",
		Description: "REST test pipeline",
		Concurrency: relay.ConcurrencySerial,
		Inputs: []relay.InputFieldSpec{
			{Key: "csrf_path", Label: "CSRF Path", Required: true},
		},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/relay-pipelines status = %d: %s", rec.Code, rec.Body.String())
	}
	var createdRes struct {
		RelayPipeline relay.PipelineSpec `json:"relay_pipeline"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &createdRes); err != nil {
		t.Fatalf("decode created: %v", err)
	}
	customID := createdRes.RelayPipeline.ID
	if customID == "" || createdRes.RelayPipeline.IsBuiltin {
		t.Fatalf("unexpected created relay pipeline: %+v", createdRes.RelayPipeline)
	}

	// 4. PUT & DELETE built-in pipeline rejected with 403 Forbidden.
	rec = doAuthedJSON(t, h, token, http.MethodPut, "/api/relay-pipelines/"+builtinID, relay.PipelineSpec{
		Name:        "Overwrite Builtin",
		Concurrency: relay.ConcurrencySerial,
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("PUT builtin status = %d, want 403: %s", rec.Code, rec.Body.String())
	}
	rec = doAuthedJSON(t, h, token, http.MethodDelete, "/api/relay-pipelines/"+builtinID, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("DELETE builtin status = %d, want 403: %s", rec.Code, rec.Body.String())
	}

	// 5. Bind custom pipeline to a site via POST /api/sites.
	rec = doAuthedJSON(t, h, token, http.MethodPost, "/api/sites", map[string]any{
		"name":              "Relay Site",
		"runtime":           "php",
		"endpoint":          "http://127.0.0.1:8080/r.php",
		"relay_pipeline_id": customID,
		"relay_vars":        map[string]string{"csrf_path": "/secret-csrf-path"},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/sites with relay status = %d: %s", rec.Code, rec.Body.String())
	}
	var siteRes struct {
		Site struct {
			ID              string              `json:"id"`
			RelayPipelineID string              `json:"relay_pipeline_id"`
			RelayPipeline   *relay.PipelineSpec `json:"relay_pipeline"`
			RelayVars       map[string]string   `json:"relay_vars"`
		} `json:"site"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &siteRes); err != nil {
		t.Fatalf("decode site: %v", err)
	}
	if siteRes.Site.RelayPipelineID != customID || siteRes.Site.RelayPipeline == nil || siteRes.Site.RelayVars["csrf_path"] != "/secret-csrf-path" {
		t.Fatalf("site missing relay fields: %+v", siteRes.Site)
	}

	// 6. PUT /api/relay-pipelines/{id} updates bound custom pipeline in-place (200 OK).
	rec = doAuthedJSON(t, h, token, http.MethodPut, "/api/relay-pipelines/"+customID, relay.PipelineSpec{
		Name:        "API Custom Relay v2",
		Concurrency: relay.ConcurrencyIndependent,
		Inputs: []relay.InputFieldSpec{
			{Key: "csrf_path", Label: "CSRF Path", Required: true},
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT custom status = %d: %s", rec.Code, rec.Body.String())
	}

	// 7. DELETE /api/relay-pipelines/{id} while bound returns 409 Conflict with relay_pipeline_in_use.
	rec = doAuthedJSON(t, h, token, http.MethodDelete, "/api/relay-pipelines/"+customID, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("DELETE in-use status = %d, want 409: %s", rec.Code, rec.Body.String())
	}
	if errBody := decodeAPIError(t, rec); errBody.ErrorCode != "relay_pipeline_in_use" {
		t.Fatalf("DELETE in-use error_code = %q, want relay_pipeline_in_use", errBody.ErrorCode)
	}

	// 8. POST /api/relay-pipelines/import returns 201 Created.
	rec = doAuthedJSON(t, h, token, http.MethodPost, "/api/relay-pipelines/import", relay.PipelineSpec{
		ID:          customID,
		Name:        "Imported Relay",
		Concurrency: relay.ConcurrencySerial,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/relay-pipelines/import status = %d: %s", rec.Code, rec.Body.String())
	}
	var importedRes struct {
		RelayPipeline relay.PipelineSpec `json:"relay_pipeline"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &importedRes); err != nil {
		t.Fatalf("decode imported: %v", err)
	}
	if importedRes.RelayPipeline.ID == "" || importedRes.RelayPipeline.ID == customID {
		t.Fatalf("expected fresh ID on colliding import, got %+v", importedRes.RelayPipeline)
	}

	// 9. POST /api/relay-pipelines/test executes against a real HTTP server and returns { result }.
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer ts.Close()

	rec = doAuthedJSON(t, h, token, http.MethodPost, "/api/relay-pipelines/test", map[string]any{
		"pipeline_id":   customID,
		"endpoint":      ts.URL + "/target.php",
		"relay_vars":    map[string]string{"csrf_path": "/csrf"},
		"sample_method": "POST",
		"sample_body":   "hello",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/relay-pipelines/test status = %d: %s", rec.Code, rec.Body.String())
	}
	var testRes struct {
		Result relay.TestRunResult `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &testRes); err != nil {
		t.Fatalf("decode test result: %v", err)
	}
	if !testRes.Result.OK {
		t.Fatalf("expected test result OK, got %+v", testRes.Result)
	}

	// 10. PATCH /api/sites/{id} clears relay binding, then DELETE succeeds (200 OK { ok: true }).
	rec = doAuthedJSON(t, h, token, http.MethodPatch, "/api/sites/"+siteRes.Site.ID, map[string]any{
		"relay_pipeline_id": "",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH site clear relay status = %d: %s", rec.Code, rec.Body.String())
	}
	rec = doAuthedJSON(t, h, token, http.MethodDelete, "/api/relay-pipelines/"+customID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE unbound status = %d: %s", rec.Code, rec.Body.String())
	}
}
