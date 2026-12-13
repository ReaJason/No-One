package webapi_test

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"noone/internal/nnep"
)

func TestTrafficProfileCRUDAndStatusCodes(t *testing.T) {
	srv, _, token := newTestServer(t)
	h := srv.Handler()

	// 1. List built-in profiles
	rec := doAuthedJSON(t, h, token, http.MethodGet, "/api/traffic-profiles", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/traffic-profiles = %d: %s", rec.Code, rec.Body.String())
	}
	var listRes struct {
		TrafficProfiles []nnep.TrafficProfile `json:"traffic_profiles"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listRes); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(listRes.TrafficProfiles) < 5 {
		t.Fatalf("expected at least 5 builtin profiles, got %d", len(listRes.TrafficProfiles))
	}

	// 2. Reject invalid custom profile with 400 (not 500)
	invalid := nnep.TrafficProfile{
		Name: "Invalid Header Base64",
		Request: nnep.RequestSpec{
			Method:   http.MethodGet,
			Carrier:  nnep.CarrierSpec{Type: nnep.CarrierHeader, FieldName: "X-Data"},
			Encoding: nnep.EncodingBase64,
		},
		Response: nnep.ResponseSpec{
			StatusCode:  http.StatusOK,
			ContentType: "text/plain",
			Carrier:     nnep.CarrierSpec{Type: nnep.CarrierRawBody},
			Encoding:    nnep.EncodingRaw,
		},
	}
	rec = doAuthedJSON(t, h, token, http.MethodPost, "/api/traffic-profiles", invalid)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("POST invalid profile = %d, want 400: %s", rec.Code, rec.Body.String())
	}

	// 3. Create valid custom profile
	valid := nnep.TrafficProfile{
		Name:        "Custom JSON Sync",
		Description: "Custom profile",
		Request: nnep.RequestSpec{
			Method:      http.MethodPost,
			ContentType: "application/json",
			Match:       []nnep.MatchRule{{Location: "header", Name: "X-Sync-Mode", Op: "exact", Value: "v2"}},
			Headers:     map[string]string{"X-Sync-Mode": "v2"},
			Carrier:     nnep.CarrierSpec{Type: nnep.CarrierTemplate, Template: `{"payload":"{{payload}}"}`},
			Encoding:    nnep.EncodingBase64URL,
		},
		Response: nnep.ResponseSpec{
			StatusCode:  http.StatusOK,
			ContentType: "application/json",
			Carrier:     nnep.CarrierSpec{Type: nnep.CarrierTemplate, Template: `{"ok":true,"payload":"{{payload}}"}`},
			Encoding:    nnep.EncodingBase64URL,
		},
	}
	rec = doAuthedJSON(t, h, token, http.MethodPost, "/api/traffic-profiles", valid)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST valid profile = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	var createdRes struct {
		TrafficProfile nnep.TrafficProfile `json:"traffic_profile"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &createdRes); err != nil {
		t.Fatalf("decode create: %v", err)
	}
	createdID := createdRes.TrafficProfile.ID
	if createdID == "" || createdRes.TrafficProfile.Hash == "" {
		t.Fatalf("unexpected created profile: %+v", createdRes.TrafficProfile)
	}

	// 4. Duplicate name returns 409 Conflict
	rec = doAuthedJSON(t, h, token, http.MethodPost, "/api/traffic-profiles", valid)
	if rec.Code != http.StatusConflict {
		t.Fatalf("POST duplicate name = %d, want 409: %s", rec.Code, rec.Body.String())
	}

	// 5. Builtin profiles cannot be modified or deleted (403 Forbidden)
	rec = doAuthedJSON(t, h, token, http.MethodPatch, "/api/traffic-profiles/nnep-json-api-v1", valid)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("PATCH builtin = %d, want 403: %s", rec.Code, rec.Body.String())
	}
	rec = doAuthedJSON(t, h, token, http.MethodDelete, "/api/traffic-profiles/nnep-json-api-v1", nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("DELETE builtin = %d, want 403: %s", rec.Code, rec.Body.String())
	}

	// 6. Preview with empty sample renders non-empty default sample payload
	rec = doAuthedJSON(t, h, token, http.MethodPost, "/api/traffic-profiles/preview", map[string]any{
		"traffic_profile_id": "nnep-json-api-v1",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST preview = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var previewRes nnep.HTTPExchangePreview
	if err := json.Unmarshal(rec.Body.Bytes(), &previewRes); err != nil {
		t.Fatalf("decode preview: %v", err)
	}
	if !previewRes.JSONValid || strings.Contains(previewRes.RequestText, `"data":""`) {
		t.Fatalf("expected non-empty valid JSON preview: %+v", previewRes)
	}

	// 7. Update & Delete custom profile
	valid.Name = "Custom JSON Sync Updated"
	rec = doAuthedJSON(t, h, token, http.MethodPatch, "/api/traffic-profiles/"+createdID, valid)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH custom = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	rec = doAuthedJSON(t, h, token, http.MethodDelete, "/api/traffic-profiles/"+createdID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE custom = %d, want 200: %s", rec.Code, rec.Body.String())
	}
}

func TestScriptGenerationAndRotateKeyPreserveActiveSiteProfile(t *testing.T) {
	srv, _, token := newTestServer(t)
	h := srv.Handler()

	rec := doAuthedJSON(t, h, token, http.MethodPost, "/api/sites", map[string]any{
		"name":               "Lifecycle Site",
		"runtime":            "php",
		"traffic_profile_id": "nnep-json-api-v1",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create site = %d: %s", rec.Code, rec.Body.String())
	}
	var siteRes struct {
		Site struct {
			ID                  string `json:"id"`
			TrafficProfileID    string `json:"traffic_profile_id"`
			TrafficProfileHash  string `json:"traffic_profile_hash"`
			PendingHash         string `json:"pending_hash"`
			DeployedTrafficHash string `json:"deployed_traffic_hash"`
		} `json:"site"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &siteRes); err != nil {
		t.Fatalf("decode site: %v", err)
	}
	siteID := siteRes.Site.ID
	origHash := siteRes.Site.TrafficProfileHash

	// Generate script for a different profile: active site snapshot must remain unchanged, deployed_traffic_hash must update.
	rec = doAuthedJSON(t, h, token, http.MethodPost, "/api/sites/"+siteID+"/script", map[string]any{
		"profile":            "standalone",
		"traffic_profile_id": "nnep-form-submit-v1",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("generate script = %d: %s", rec.Code, rec.Body.String())
	}
	var genRes struct {
		TrafficProfileID   string `json:"traffic_profile_id"`
		TrafficProfileHash string `json:"traffic_profile_hash"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &genRes); err != nil {
		t.Fatalf("decode gen: %v", err)
	}
	if genRes.TrafficProfileID != "nnep-form-submit-v1" || genRes.TrafficProfileHash == "" {
		t.Fatalf("unexpected gen metadata: %+v", genRes)
	}

	rec = doAuthedJSON(t, h, token, http.MethodGet, "/api/sites/"+siteID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get site = %d: %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &siteRes); err != nil {
		t.Fatalf("decode reloaded site: %v", err)
	}
	if siteRes.Site.TrafficProfileID != "nnep-json-api-v1" || siteRes.Site.TrafficProfileHash != origHash {
		t.Fatalf("active site profile mutated by script generation: %+v", siteRes.Site)
	}
	if siteRes.Site.PendingHash != genRes.TrafficProfileHash || siteRes.Site.DeployedTrafficHash != "" {
		t.Fatalf("pending/deployed hashes = %q/%q, want %q/empty", siteRes.Site.PendingHash, siteRes.Site.DeployedTrafficHash, genRes.TrafficProfileHash)
	}

	// Rotate key with another target profile: active snapshot must still remain unchanged.
	rec = doAuthedJSON(t, h, token, http.MethodPost, "/api/sites/"+siteID+"/rotate-key", map[string]any{
		"profile":            "standalone",
		"traffic_profile_id": "nnep-http-raw-v1",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("rotate key = %d: %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &genRes); err != nil {
		t.Fatalf("decode rotate: %v", err)
	}
	rec = doAuthedJSON(t, h, token, http.MethodGet, "/api/sites/"+siteID, nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &siteRes); err != nil {
		t.Fatalf("decode reloaded site after rotate: %v", err)
	}
	if siteRes.Site.TrafficProfileID != "nnep-json-api-v1" || siteRes.Site.TrafficProfileHash != origHash {
		t.Fatalf("active site profile mutated by rotate-key: %+v", siteRes.Site)
	}
	if siteRes.Site.PendingHash != genRes.TrafficProfileHash || siteRes.Site.DeployedTrafficHash != "" {
		t.Fatalf("pending/deployed hashes after rotate = %q/%q, want %q/empty", siteRes.Site.PendingHash, siteRes.Site.DeployedTrafficHash, genRes.TrafficProfileHash)
	}
}

func TestSiteTrafficProfileValidationPreviewAndDraftConnection(t *testing.T) {
	srv, _, token := newTestServer(t)
	h := srv.Handler()

	// 1. Site creation and update reject traffic profiles containing sensitive credential headers or cookies with 400
	sensitiveHeaderProfile := nnep.DefaultTrafficProfile()
	sensitiveHeaderProfile.Hash = ""
	sensitiveHeaderProfile.Request.Headers = map[string]string{"Authorization": "Bearer secret-should-reject"}
	rec := doAuthedJSON(t, h, token, http.MethodPost, "/api/sites", map[string]any{
		"name":            "Bad Header Site",
		"runtime":         "nodejs",
		"traffic_profile": sensitiveHeaderProfile,
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("POST site with sensitive header profile = %d, want 400: %s", rec.Code, rec.Body.String())
	}

	sensitiveCookieProfile := nnep.DefaultTrafficProfile()
	sensitiveCookieProfile.Hash = ""
	sensitiveCookieProfile.Request.Cookies = map[string]string{"session_id": "secret-session"}
	rec = doAuthedJSON(t, h, token, http.MethodPost, "/api/sites", map[string]any{
		"name":            "Bad Cookie Site",
		"runtime":         "nodejs",
		"traffic_profile": sensitiveCookieProfile,
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("POST site with sensitive cookie profile = %d, want 400: %s", rec.Code, rec.Body.String())
	}

	// 2. Preview endpoint rejects invalid profile with 400
	badPreview := nnep.DefaultTrafficProfile()
	badPreview.Hash = ""
	badPreview.Request.Carrier = nnep.CarrierSpec{Type: nnep.CarrierTemplate, Template: `{"no_placeholder":true}`}
	badPreview.Request.Encoding = nnep.EncodingBase64URL
	rec = doAuthedJSON(t, h, token, http.MethodPost, "/api/traffic-profiles/preview", map[string]any{
		"traffic_profile": badPreview,
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("POST invalid preview = %d, want 400: %s", rec.Code, rec.Body.String())
	}

	// 3. /api/scripts/preview compiles script with explicit traffic_profile_id and server-generated draft_id
	rec = doAuthedJSON(t, h, token, http.MethodPost, "/api/scripts/preview", map[string]any{
		"runtime":            "nodejs",
		"profile":            "cjs",
		"traffic_profile_id": "nnep-json-api-v1",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/scripts/preview = %d: %s", rec.Code, rec.Body.String())
	}
	var scriptPreviewRes struct {
		DraftID string `json:"draft_id"`
		Script  struct {
			Content            string `json:"content"`
			PreviewContent     string `json:"preview_content"`
			TrafficProfileID   string `json:"traffic_profile_id"`
			TrafficProfileHash string `json:"traffic_profile_hash"`
		} `json:"script"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &scriptPreviewRes); err != nil {
		t.Fatalf("decode script preview: %v", err)
	}
	if scriptPreviewRes.DraftID == "" || scriptPreviewRes.Script.TrafficProfileID != "nnep-json-api-v1" || scriptPreviewRes.Script.TrafficProfileHash == "" || !strings.Contains(scriptPreviewRes.Script.Content, "X-Api-Channel") {
		t.Fatalf("unexpected script preview output: draft=%q id=%q hash=%q", scriptPreviewRes.DraftID, scriptPreviewRes.Script.TrafficProfileID, scriptPreviewRes.Script.TrafficProfileHash)
	}

	// 4. /api/sites/test-draft performs real NNEP ping with nnep-json-api-v1 traffic profile using draft_id
	pskHex := reInlineHex64.FindString(scriptPreviewRes.Script.Content)
	if len(pskHex) != 64 {
		t.Fatalf("expected 64-hex inlined PSK in generated nodejs script")
	}
	if strings.Contains(scriptPreviewRes.Script.PreviewContent, pskHex) {
		t.Fatalf("preview_content must redact inlined PSK")
	}
	pskRaw, _ := hex.DecodeString(pskHex)
	keys, err := nnep.DeriveKeys(pskRaw)
	if err != nil {
		t.Fatal(err)
	}
	var jsonPreset nnep.TrafficProfile
	for _, p := range nnep.BuiltinTrafficProfiles() {
		if p.ID == "nnep-json-api-v1" {
			jsonPreset = p
			break
		}
	}
	codec := nnep.HTTPFrameCodec{Profile: jsonPreset}
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !codec.MatchRequest(r) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		rawBody, _ := io.ReadAll(r.Body)
		var env struct {
			Data string `json:"data"`
		}
		if err := json.Unmarshal(rawBody, &env); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		reqWire, err := base64.RawURLEncoding.DecodeString(env.Data)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		now := uint32(time.Now().Unix())
		if _, _, err := nnep.UnpackFrame(keys, false, reqWire, now); err != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		respWire, err := nnep.PackFrame(keys, true, map[string][]byte{
			"status":  []byte("ok"),
			"pong":    []byte("1"),
			"runtime": []byte("nodejs 22.0.0"),
		}, now, nil)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"code":0,"msg":"ok","data":"` + base64.RawURLEncoding.EncodeToString(respWire) + `"}`))
	}))
	defer targetSrv.Close()

	rec = doAuthedJSON(t, h, token, http.MethodPost, "/api/sites/test-draft", map[string]any{
		"runtime":            "nodejs",
		"endpoint":           targetSrv.URL,
		"draft_id":           scriptPreviewRes.DraftID,
		"traffic_profile_id": "nnep-json-api-v1",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/sites/test-draft = %d: %s", rec.Code, rec.Body.String())
	}
	var draftRes struct {
		OK              bool   `json:"ok"`
		RuntimeReported string `json:"runtime_reported"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &draftRes); err != nil {
		t.Fatalf("decode test-draft: %v", err)
	}
	if !draftRes.OK || !strings.Contains(draftRes.RuntimeReported, "nodejs") {
		t.Fatalf("unexpected test-draft result: %+v", draftRes)
	}
}
