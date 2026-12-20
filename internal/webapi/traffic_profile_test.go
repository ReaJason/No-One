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

	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/traffic"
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
		TrafficProfiles []traffic.TrafficProfile `json:"traffic_profiles"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listRes); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(listRes.TrafficProfiles) < 5 {
		t.Fatalf("expected at least 5 builtin profiles, got %d", len(listRes.TrafficProfiles))
	}

	// 2. Reject invalid custom profile with 400 (not 500)
	invalid := traffic.TrafficProfile{
		Name: "Invalid Header Base64",
		Request: traffic.RequestSpec{
			Method:   http.MethodGet,
			Carrier:  traffic.CarrierSpec{Type: traffic.CarrierHeader, FieldName: "X-Data"},
			Encoding: traffic.EncodingBase64,
		},
		Response: traffic.ResponseSpec{
			StatusCode:  http.StatusOK,
			ContentType: "text/plain",
			Carrier:     traffic.CarrierSpec{Type: traffic.CarrierRawBody},
			Encoding:    traffic.EncodingRaw,
		},
	}
	rec = doAuthedJSON(t, h, token, http.MethodPost, "/api/traffic-profiles", invalid)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("POST invalid profile = %d, want 400: %s", rec.Code, rec.Body.String())
	}

	// 3. Create valid custom profile
	valid := traffic.TrafficProfile{
		Name:        "Custom JSON Sync",
		Description: "Custom profile",
		Request: traffic.RequestSpec{
			Method:      http.MethodPost,
			ContentType: "application/json",
			Match:       []traffic.MatchRule{{Location: "header", Name: "X-Sync-Mode", Op: "exact", Value: "v2"}},
			Headers:     map[string]string{"X-Sync-Mode": "v2"},
			Carrier:     traffic.CarrierSpec{Type: traffic.CarrierTemplate, Template: `{"payload":"{{payload}}"}`},
			Encoding:    traffic.EncodingBase64URL,
		},
		Response: traffic.ResponseSpec{
			StatusCode:  http.StatusOK,
			ContentType: "application/json",
			Carrier:     traffic.CarrierSpec{Type: traffic.CarrierTemplate, Template: `{"ok":true,"payload":"{{payload}}"}`},
			Encoding:    traffic.EncodingBase64URL,
		},
	}
	rec = doAuthedJSON(t, h, token, http.MethodPost, "/api/traffic-profiles", valid)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST valid profile = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	var createdRes struct {
		TrafficProfile traffic.TrafficProfile `json:"traffic_profile"`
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
	var previewRes traffic.HTTPExchangePreview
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

	// 1. Site creation accepts traffic profiles containing Authorization headers and session cookies.
	headerProfile := traffic.DefaultTrafficProfile()
	headerProfile.Hash = ""
	headerProfile.Request.Headers = map[string]string{"Authorization": "Bearer direct-token"}
	rec := doAuthedJSON(t, h, token, http.MethodPost, "/api/sites", map[string]any{
		"name":            "Auth Header Site",
		"runtime":         "nodejs",
		"traffic_profile": headerProfile,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST site with Authorization header profile = %d, want 201: %s", rec.Code, rec.Body.String())
	}

	cookieProfile := traffic.DefaultTrafficProfile()
	cookieProfile.Hash = ""
	cookieProfile.Request.Cookies = map[string]string{"session_id": "direct-session"}
	rec = doAuthedJSON(t, h, token, http.MethodPost, "/api/sites", map[string]any{
		"name":            "Cookie Site",
		"runtime":         "nodejs",
		"traffic_profile": cookieProfile,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST site with session cookie profile = %d, want 201: %s", rec.Code, rec.Body.String())
	}

	// 2. Preview endpoint rejects invalid profile with 400
	badPreview := traffic.DefaultTrafficProfile()
	badPreview.Hash = ""
	badPreview.Request.Carrier = traffic.CarrierSpec{Type: traffic.CarrierTemplate, Template: `{"no_placeholder":true}`}
	badPreview.Request.Encoding = traffic.EncodingBase64URL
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
	pskRaw, _ := hex.DecodeString(pskHex)
	baseID, err := envelope.DefaultSiteBaseID(pskRaw)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(pskRaw, baseID)
	if err != nil {
		t.Fatal(err)
	}
	var jsonPreset traffic.TrafficProfile
	for _, p := range traffic.BuiltinTrafficProfiles() {
		if p.ID == "nnep-json-api-v1" {
			jsonPreset = p
			break
		}
	}
	codec := traffic.HTTPFrameCodec{Profile: jsonPreset}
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
		requestHeader, _, err := envelope.UnpackFrame(keys, reqWire, envelope.UnpackOptions{NowUnix: now})
		if err != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		responsePlain, err := handshake.EncodeResponse(&handshake.EndpointCapabilities{
			Status: "ok", BootInstanceID: "draft-test",
			Runtime:      handshake.RuntimeInfo{Language: "nodejs", Version: "22.0.0", WorkerModel: "resident"},
			Capabilities: handshake.Capabilities{MemoryResident: true, LocalCacheStore: handshake.CacheVMContext},
		})
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		nonce, err := envelope.MakeStatelessNonce(now)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		respWire, err := envelope.PackFrame(keys, envelope.Header{
			Mode: requestHeader.Mode, Flags: envelope.FlagResponse,
			EndpointID: requestHeader.EndpointID, Nonce: nonce, TraceID: requestHeader.TraceID,
		}, responsePlain)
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

func TestASMXSOAPScriptAndSiteFlow(t *testing.T) {
	srv, _, token := newTestServer(t)
	h := srv.Handler()

	rec := doAuthedJSON(t, h, token, http.MethodPost, "/api/scripts/preview", map[string]any{
		"runtime":            "dotnet",
		"profile":            "iis-asmx",
		"traffic_profile_id": "nnep-soap-v1",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("ASMX SOAP preview = %d: %s", rec.Code, rec.Body.String())
	}
	var previewRes struct {
		DraftID string `json:"draft_id"`
		Script  struct {
			Profile  string `json:"profile"`
			Filename string `json:"filename"`
			Content  string `json:"content"`
		} `json:"script"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &previewRes); err != nil {
		t.Fatalf("decode ASMX preview: %v", err)
	}
	if previewRes.DraftID == "" || previewRes.Script.Profile != "iis-asmx" || previewRes.Script.Filename != "noone.asmx" {
		t.Fatalf("unexpected ASMX preview: draft=%q profile=%q filename=%q", previewRes.DraftID, previewRes.Script.Profile, previewRes.Script.Filename)
	}
	for _, marker := range []string{"WebService", "SoapExtension", "ProcessCurrentRequest", "SOAPAction"} {
		if !strings.Contains(previewRes.Script.Content, marker) {
			t.Fatalf("ASMX preview missing %q", marker)
		}
	}

	rec = doAuthedJSON(t, h, token, http.MethodPost, "/api/scripts/preview", map[string]any{
		"runtime":            "dotnet",
		"profile":            "iis-asmx",
		"traffic_profile_id": "nnep-http-raw-v1",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("ASMX raw preview = %d, want 400: %s", rec.Code, rec.Body.String())
	}

	rec = doAuthedJSON(t, h, token, http.MethodPost, "/api/sites", map[string]any{
		"name":               "ASMX SOAP Site",
		"runtime":            "dotnet",
		"traffic_profile_id": "nnep-soap-v1",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create ASMX site = %d: %s", rec.Code, rec.Body.String())
	}
	var siteRes struct {
		Site struct {
			ID               string `json:"id"`
			TrafficProfileID string `json:"traffic_profile_id"`
		} `json:"site"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &siteRes); err != nil {
		t.Fatalf("decode ASMX site: %v", err)
	}
	if siteRes.Site.ID == "" || siteRes.Site.TrafficProfileID != "nnep-soap-v1" {
		t.Fatalf("unexpected ASMX site: %+v", siteRes.Site)
	}

	rec = doAuthedJSON(t, h, token, http.MethodPost, "/api/sites/"+siteRes.Site.ID+"/script", map[string]any{
		"profile":            "iis-asmx",
		"traffic_profile_id": "nnep-soap-v1",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("generate ASMX site script = %d: %s", rec.Code, rec.Body.String())
	}
	var genRes struct {
		Profile  string `json:"profile"`
		Filename string `json:"filename"`
		Content  string `json:"content"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &genRes); err != nil {
		t.Fatalf("decode ASMX script: %v", err)
	}
	if genRes.Profile != "iis-asmx" || genRes.Filename != "noone.asmx" || !strings.Contains(genRes.Content, "SoapExtensionAttribute") {
		t.Fatalf("unexpected ASMX generated script: profile=%q filename=%q", genRes.Profile, genRes.Filename)
	}

	rec = doAuthedJSON(t, h, token, http.MethodPost, "/api/sites/"+siteRes.Site.ID+"/script", map[string]any{
		"profile":            "iis-asmx",
		"traffic_profile_id": "nnep-http-raw-v1",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("generate ASMX with raw profile = %d, want 400: %s", rec.Code, rec.Body.String())
	}
}

func TestProfileOwnsPasswordAndPairsMultipleSites(t *testing.T) {
	srv, _, token := newTestServer(t)
	h := srv.Handler()

	// 1. Builtin profiles receive workspace-unique non-empty password & 64-hex PSK.
	rec := doAuthedJSON(t, h, token, http.MethodGet, "/api/traffic-profiles", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/traffic-profiles = %d: %s", rec.Code, rec.Body.String())
	}
	var listRes struct {
		TrafficProfiles []traffic.TrafficProfile `json:"traffic_profiles"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listRes); err != nil {
		t.Fatalf("decode profiles: %v", err)
	}
	var builtinRaw, builtinJSON traffic.TrafficProfile
	for _, p := range listRes.TrafficProfiles {
		if p.Password == "" || len(p.PSKHex) != 64 {
			t.Fatalf("profile %s missing generated credentials: pw=%q psk_len=%d", p.ID, p.Password, len(p.PSKHex))
		}
		if p.ID == "nnep-http-raw-v1" {
			builtinRaw = p
		}
		if p.ID == "nnep-json-api-v1" {
			builtinJSON = p
		}
	}
	if builtinRaw.PSKHex == "" || builtinJSON.PSKHex == "" || builtinRaw.PSKHex == builtinJSON.PSKHex {
		t.Fatalf("expected distinct workspace-generated PSKs for builtin profiles: raw=%q json=%q", builtinRaw.PSKHex, builtinJSON.PSKHex)
	}

	// 2. Updating a builtin profile's password succeeds without altering its wire contract hash.
	rec = doAuthedJSON(t, h, token, http.MethodPatch, "/api/traffic-profiles/nnep-json-api-v1/password", map[string]any{
		"password": "team-shared-password",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH builtin password = %d: %s", rec.Code, rec.Body.String())
	}
	var pwRes struct {
		TrafficProfile traffic.TrafficProfile `json:"traffic_profile"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &pwRes); err != nil {
		t.Fatalf("decode password update: %v", err)
	}
	if pwRes.TrafficProfile.Password != "team-shared-password" || pwRes.TrafficProfile.Hash != builtinJSON.Hash {
		t.Fatalf("unexpected updated builtin profile: %+v (want hash %s)", pwRes.TrafficProfile, builtinJSON.Hash)
	}
	_, wantPSKHex, err := traffic.DerivePSKFromPassword("team-shared-password")
	if err != nil || pwRes.TrafficProfile.PSKHex != wantPSKHex {
		t.Fatalf("derived PSKHex = %q, want %q (err=%v)", pwRes.TrafficProfile.PSKHex, wantPSKHex, err)
	}

	// 3. Script preview for that profile embeds the profile's deterministic PSK.
	rec = doAuthedJSON(t, h, token, http.MethodPost, "/api/scripts/preview", map[string]any{
		"runtime":            "nodejs",
		"profile":            "cjs",
		"traffic_profile_id": "nnep-json-api-v1",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/scripts/preview = %d: %s", rec.Code, rec.Body.String())
	}
	var prevRes struct {
		Script struct {
			Content string `json:"content"`
		} `json:"script"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &prevRes); err != nil {
		t.Fatalf("decode preview: %v", err)
	}
	if !strings.Contains(strings.ToLower(prevRes.Script.Content), wantPSKHex) {
		t.Fatalf("generated script did not embed profile PSK %s", wantPSKHex)
	}

	// 4. Two sites paired with the same profile share its PSK, and test-draft works without draft_id.
	var siteIDs []string
	var sitePSKs []string
	for _, ep := range []string{"http://127.0.0.1:18081/a", "http://127.0.0.1:18082/b"} {
		rec = doAuthedJSON(t, h, token, http.MethodPost, "/api/sites", map[string]any{
			"name":               "Pair " + ep,
			"runtime":            "nodejs",
			"endpoint":           ep,
			"traffic_profile_id": "nnep-json-api-v1",
		})
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST /api/sites = %d: %s", rec.Code, rec.Body.String())
		}
		var sRes struct {
			Site struct {
				ID     string `json:"id"`
				PSKHex string `json:"psk_hex"`
			} `json:"site"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &sRes); err != nil {
			t.Fatalf("decode site: %v", err)
		}
		siteIDs = append(siteIDs, sRes.Site.ID)
		sitePSKs = append(sitePSKs, sRes.Site.PSKHex)
	}
	if sitePSKs[0] != wantPSKHex || sitePSKs[1] != wantPSKHex {
		t.Fatalf("sites did not inherit profile PSK %s: got %v", wantPSKHex, sitePSKs)
	}

	// 5. Once bound to sites, rotating the profile password is rejected with 409 traffic_profile_in_use and preserves site PSKs.
	rec = doAuthedJSON(t, h, token, http.MethodPatch, "/api/traffic-profiles/nnep-json-api-v1/password", map[string]any{
		"rotate": true,
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("PATCH rotate password on referenced builtin = %d, want 409: %s", rec.Code, rec.Body.String())
	}
	if errBody := decodeAPIError(t, rec); errBody.ErrorCode != "traffic_profile_in_use" {
		t.Fatalf("error_code = %q, want traffic_profile_in_use", errBody.ErrorCode)
	}
	for _, sid := range siteIDs {
		rec = doAuthedJSON(t, h, token, http.MethodGet, "/api/sites/"+sid, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/sites/%s = %d: %s", sid, rec.Code, rec.Body.String())
		}
		var sRes struct {
			Site struct {
				PSKHex string `json:"psk_hex"`
			} `json:"site"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &sRes); err != nil {
			t.Fatalf("decode site: %v", err)
		}
		if sRes.Site.PSKHex != wantPSKHex {
			t.Fatalf("site %s PSKHex = %q, want unchanged %q", sid, sRes.Site.PSKHex, wantPSKHex)
		}
	}

	// 6. test-draft succeeds using only traffic_profile_id + endpoint (no draft_id).
	pskRaw, _ := hex.DecodeString(wantPSKHex)
	baseID, err := envelope.DefaultSiteBaseID(pskRaw)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(pskRaw, baseID)
	if err != nil {
		t.Fatal(err)
	}
	codec := traffic.HTTPFrameCodec{Profile: pwRes.TrafficProfile}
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
		requestHeader, _, err := envelope.UnpackFrame(keys, reqWire, envelope.UnpackOptions{NowUnix: now})
		if err != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		responsePlain, _ := handshake.EncodeResponse(&handshake.EndpointCapabilities{
			Status: "ok", BootInstanceID: "pair-test",
			Runtime:      handshake.RuntimeInfo{Language: "nodejs", Version: "22.0.0", WorkerModel: "resident"},
			Capabilities: handshake.Capabilities{MemoryResident: true, LocalCacheStore: handshake.CacheVMContext},
		})
		nonce, _ := envelope.MakeStatelessNonce(now)
		respWire, _ := envelope.PackFrame(keys, envelope.Header{
			Mode: requestHeader.Mode, Flags: envelope.FlagResponse,
			EndpointID: requestHeader.EndpointID, Nonce: nonce, TraceID: requestHeader.TraceID,
		}, responsePlain)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"code":0,"msg":"ok","data":"` + base64.RawURLEncoding.EncodeToString(respWire) + `"}`))
	}))
	defer targetSrv.Close()

	rec = doAuthedJSON(t, h, token, http.MethodPost, "/api/sites/test-draft", map[string]any{
		"runtime":            "nodejs",
		"endpoint":           targetSrv.URL,
		"traffic_profile_id": "nnep-json-api-v1",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/sites/test-draft without draft_id = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestReferencedTrafficProfileLockedUntilSitesDetachedOrDeleted(t *testing.T) {
	srv, _, token := newTestServer(t)
	h := srv.Handler()

	custom := traffic.TrafficProfile{
		Name:        "Lock Guard Custom",
		Description: "Before site reference",
		Request: traffic.RequestSpec{
			Method:      http.MethodPost,
			ContentType: "application/json",
			Match:       []traffic.MatchRule{{Location: "header", Name: "X-Lock-Test", Op: "exact", Value: "v1"}},
			Headers:     map[string]string{"X-Lock-Test": "v1"},
			Carrier:     traffic.CarrierSpec{Type: traffic.CarrierTemplate, Template: `{"payload":"{{payload}}"}`},
			Encoding:    traffic.EncodingBase64URL,
		},
		Response: traffic.ResponseSpec{
			StatusCode:  http.StatusOK,
			ContentType: "application/json",
			Carrier:     traffic.CarrierSpec{Type: traffic.CarrierTemplate, Template: `{"payload":"{{payload}}"}`},
			Encoding:    traffic.EncodingBase64URL,
		},
	}

	rec := doAuthedJSON(t, h, token, http.MethodPost, "/api/traffic-profiles", custom)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/traffic-profiles = %d: %s", rec.Code, rec.Body.String())
	}
	var createdRes struct {
		TrafficProfile traffic.TrafficProfile `json:"traffic_profile"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &createdRes); err != nil {
		t.Fatalf("decode created profile: %v", err)
	}
	profileID := createdRes.TrafficProfile.ID

	// Unreferenced profile remains editable and password-mutable.
	custom.Description = "Updated while unreferenced"
	rec = doAuthedJSON(t, h, token, http.MethodPatch, "/api/traffic-profiles/"+profileID, custom)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH unreferenced custom profile = %d: %s", rec.Code, rec.Body.String())
	}
	rec = doAuthedJSON(t, h, token, http.MethodPatch, "/api/traffic-profiles/"+profileID+"/password", map[string]any{
		"password": "initial-lock-password",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH unreferenced custom password = %d: %s", rec.Code, rec.Body.String())
	}

	// Bind a site to the custom profile.
	rec = doAuthedJSON(t, h, token, http.MethodPost, "/api/sites", map[string]any{
		"name":               "Lock Guard Site",
		"runtime":            "nodejs",
		"endpoint":           "http://127.0.0.1:18090/lock",
		"traffic_profile_id": profileID,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/sites = %d: %s", rec.Code, rec.Body.String())
	}
	var siteRes struct {
		Site struct {
			ID string `json:"id"`
		} `json:"site"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &siteRes); err != nil {
		t.Fatalf("decode created site: %v", err)
	}
	siteID := siteRes.Site.ID

	assertLocked := func(label string) {
		t.Helper()
		custom.Name = "Should Be Rejected"
		rec = doAuthedJSON(t, h, token, http.MethodPatch, "/api/traffic-profiles/"+profileID, custom)
		if rec.Code != http.StatusConflict || decodeAPIError(t, rec).ErrorCode != "traffic_profile_in_use" {
			t.Fatalf("%s PATCH profile = %d body=%s, want 409 traffic_profile_in_use", label, rec.Code, rec.Body.String())
		}
		rec = doAuthedJSON(t, h, token, http.MethodPatch, "/api/traffic-profiles/"+profileID+"/password", map[string]any{
			"password": "should-be-rejected",
		})
		if rec.Code != http.StatusConflict || decodeAPIError(t, rec).ErrorCode != "traffic_profile_in_use" {
			t.Fatalf("%s PATCH password = %d body=%s, want 409 traffic_profile_in_use", label, rec.Code, rec.Body.String())
		}
		rec = doAuthedJSON(t, h, token, http.MethodPatch, "/api/traffic-profiles/"+profileID+"/password", map[string]any{
			"rotate": true,
		})
		if rec.Code != http.StatusConflict || decodeAPIError(t, rec).ErrorCode != "traffic_profile_in_use" {
			t.Fatalf("%s PATCH rotate password = %d body=%s, want 409 traffic_profile_in_use", label, rec.Code, rec.Body.String())
		}
		rec = doAuthedJSON(t, h, token, http.MethodDelete, "/api/traffic-profiles/"+profileID, nil)
		if rec.Code != http.StatusConflict || decodeAPIError(t, rec).ErrorCode != "traffic_profile_in_use" {
			t.Fatalf("%s DELETE profile = %d body=%s, want 409 traffic_profile_in_use", label, rec.Code, rec.Body.String())
		}
		// Input validation precedence still returns 400.
		rec = doAuthedJSON(t, h, token, http.MethodPatch, "/api/traffic-profiles/"+profileID+"/password", map[string]any{
			"password": "   ",
		})
		if rec.Code != http.StatusBadRequest || decodeAPIError(t, rec).ErrorCode != "invalid_input" {
			t.Fatalf("%s PATCH empty password = %d body=%s, want 400 invalid_input", label, rec.Code, rec.Body.String())
		}
	}

	assertLocked("active site")

	// Archiving the referencing site still keeps the profile locked.
	rec = doAuthedJSON(t, h, token, http.MethodPost, "/api/sites/"+siteID+"/archive", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST archive site = %d: %s", rec.Code, rec.Body.String())
	}
	assertLocked("archived site")

	// Detaching the site unlocks update, password change, and deletion.
	rec = doAuthedJSON(t, h, token, http.MethodPatch, "/api/sites/"+siteID, map[string]any{
		"traffic_profile_id": "nnep-http-raw-v1",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH site detach profile = %d: %s", rec.Code, rec.Body.String())
	}
	custom.Name = "Lock Guard Custom Unlocked"
	rec = doAuthedJSON(t, h, token, http.MethodPatch, "/api/traffic-profiles/"+profileID, custom)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH unlocked profile = %d: %s", rec.Code, rec.Body.String())
	}
	rec = doAuthedJSON(t, h, token, http.MethodPatch, "/api/traffic-profiles/"+profileID+"/password", map[string]any{
		"password": "unlocked-password",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH unlocked password = %d: %s", rec.Code, rec.Body.String())
	}
	rec = doAuthedJSON(t, h, token, http.MethodDelete, "/api/traffic-profiles/"+profileID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE unlocked profile = %d: %s", rec.Code, rec.Body.String())
	}
}
