package webapi_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestGeneratorHistoryWebAPICRUD(t *testing.T) {
	srv, _, token := newTestServer(t)
	h := srv.Handler()

	rec := doAuthedJSON(t, h, token, http.MethodGet, "/api/generator/history", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/generator/history = %d: %s", rec.Code, rec.Body.String())
	}

	inlinePSK := strings.Repeat("b2", 32)
	createRec := doAuthedJSON(t, h, token, http.MethodPost, "/api/generator/history", map[string]any{
		"runtime":              "nodejs",
		"mode":                 "builtin",
		"profile_id":           "esm",
		"traffic_profile_id":   "nnep-http-raw-v1",
		"traffic_profile_name": "NNEP HTTP raw body",
		"traffic_profile_hash": "73ebfda97532",
		"filename":             "noone-middleware.mjs",
		"sha256":               "abcd1234",
		"byte_size":            640,
		"script": map[string]any{
			"runtime":  "nodejs",
			"profile":  "esm",
			"filename": "noone-middleware.mjs",
			"content":  "export const PSK = '" + inlinePSK + "';",
			"sha256":   "abcd1234",
		},
	})
	if createRec.Code != http.StatusCreated {
		t.Fatalf("POST /api/generator/history = %d: %s", createRec.Code, createRec.Body.String())
	}

	var created struct {
		Entry struct {
			ID       string          `json:"id"`
			Filename string          `json:"filename"`
			Script   json.RawMessage `json:"script"`
		} `json:"entry"`
	}
	if err := json.Unmarshal(createRec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created entry: %v", err)
	}
	if !strings.HasPrefix(created.Entry.ID, "gen_") {
		t.Fatalf("expected gen_ prefix id, got %q", created.Entry.ID)
	}
	if !strings.Contains(string(created.Entry.Script), inlinePSK) {
		t.Fatalf("expected verbatim plaintext inline PSK in stored script: %s", string(created.Entry.Script))
	}

	listRec := doAuthedJSON(t, h, token, http.MethodGet, "/api/generator/history?limit=10", nil)
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET /api/generator/history?limit=10 = %d: %s", listRec.Code, listRec.Body.String())
	}
	var listed struct {
		Entries []struct {
			ID       string `json:"id"`
			Filename string `json:"filename"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode listed entries: %v", err)
	}
	if len(listed.Entries) != 1 || listed.Entries[0].ID != created.Entry.ID {
		t.Fatalf("listed entries = %+v", listed.Entries)
	}

	delRec := doAuthedJSON(t, h, token, http.MethodDelete, "/api/generator/history/"+created.Entry.ID, nil)
	if delRec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/generator/history/%s = %d: %s", created.Entry.ID, delRec.Code, delRec.Body.String())
	}

	delAgainRec := doAuthedJSON(t, h, token, http.MethodDelete, "/api/generator/history/"+created.Entry.ID, nil)
	if delAgainRec.Code != http.StatusNotFound {
		t.Fatalf("second DELETE = %d, want 404: %s", delAgainRec.Code, delAgainRec.Body.String())
	}
}
