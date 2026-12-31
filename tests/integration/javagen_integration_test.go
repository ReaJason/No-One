package integration_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/comm/carrier"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/javagen"
	"noone/internal/scriptgen"
	_ "noone/internal/sqlitedb"
)

func startNNEPHandshakeFixtureServer(t *testing.T, pskHex string, gateCheck func(r *http.Request) bool) *httptest.Server {
	t.Helper()
	pskRaw, err := hex.DecodeString(pskHex)
	if err != nil {
		t.Fatalf("decode psk: %v", err)
	}
	baseID, err := envelope.DefaultSiteBaseID(pskRaw)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(pskRaw, baseID)
	if err != nil {
		t.Fatal(err)
	}
	endpointID := envelope.MakeEndpointID(baseID, [envelope.WorkerSubIDSize]byte{})
	replay := envelope.NewReplayCache()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if gateCheck != nil && !gateCheck(r) {
			http.NotFound(w, r)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "read error", http.StatusBadRequest)
			return
		}
		header, _, err := envelope.UnpackFrame(keys, body, envelope.UnpackOptions{
			NowUnix: uint32(time.Now().Unix()), ReplayCache: replay,
		})
		if err != nil || header.Mode != envelope.ModeHandshake {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		plain, err := handshake.EncodeResponse(&handshake.EndpointCapabilities{
			Status:         "ok",
			BootInstanceID: "integration-handshake",
			Runtime:        handshake.RuntimeInfo{Language: "java", WorkerModel: "resident"},
			Capabilities:   handshake.Capabilities{MemoryResident: true, LocalCacheStore: handshake.CacheCollectibleLoader},
			BuiltinAPIs:    []string{"sys.env_probe", "fs.stat_read", "log.tail"},
		})
		if err != nil {
			http.Error(w, "handshake error", http.StatusInternalServerError)
			return
		}
		nonce, err := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		if err != nil {
			http.Error(w, "nonce error", http.StatusInternalServerError)
			return
		}
		respWire, err := envelope.PackFrame(keys, envelope.Header{
			Mode: header.Mode, Flags: envelope.FlagResponse, EndpointID: endpointID,
			Nonce: nonce, TraceID: header.TraceID,
		}, plain)
		if err != nil {
			http.Error(w, "pack error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(respWire)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// javaAdapterMatchesQuery mirrors NoOne*Adapter.matchesTraffic query-string parsing
// (split("&") -> indexOf('=') -> URLDecoder.decode(k/v, "UTF-8")).
func javaAdapterMatchesQuery(rawQuery, name, expected string) bool {
	if rawQuery == "" {
		return false
	}
	for pair := range strings.SplitSeq(rawQuery, "&") {
		before, after, ok := strings.Cut(pair, "=")
		var k, v string
		if ok {
			k = before
			v = after
		} else {
			k = pair
		}
		dk, err := url.QueryUnescape(k)
		if err != nil {
			return false
		}
		dv, err := url.QueryUnescape(v)
		if err != nil {
			return false
		}
		if dk == name {
			return expected == "" || dv == expected
		}
	}
	return false
}

var (
	reJavaStringConcat = regexp.MustCompile(`"\)?\s*(?:\+|\.concat\()\s*"`)
	reBase64Run        = regexp.MustCompile(`[A-Za-z0-9+/]{64,}={0,2}`)
)

func decodeEmbeddedBase64(match []byte) ([]byte, bool) {
	// Class UTF-8 length bytes can prepend one or two Base64-alphabet characters to the string constant.
	for skip := 0; skip < 3 && skip < len(match); skip++ {
		decoded, err := base64.StdEncoding.DecodeString(string(match[skip:]))
		if err == nil && len(decoded) > 0 {
			return decoded, true
		}
	}
	return nil, false
}

// containsEmbeddedPSK inspects generated JSP/class payloads (including chunked Java string literals,
// nested Base64, and GZIP layers) for the bound 64-hex PSK independent of randomized Java class names.
func containsEmbeddedPSK(blob []byte, pskHex string, depth int) bool {
	if len(blob) == 0 || pskHex == "" {
		return false
	}
	needle := []byte(strings.ToLower(strings.TrimSpace(pskHex)))
	if bytes.Contains(bytes.ToLower(blob), needle) {
		return true
	}
	if depth <= 0 {
		return false
	}
	normalized := reJavaStringConcat.ReplaceAll(blob, nil)
	for _, match := range reBase64Run.FindAll(normalized, -1) {
		decoded, ok := decodeEmbeddedBase64(match)
		if !ok {
			continue
		}
		if len(decoded) >= 2 && decoded[0] == 0x1f && decoded[1] == 0x8b {
			if gr, gerr := gzip.NewReader(bytes.NewReader(decoded)); gerr == nil {
				if unzipped, rerr := io.ReadAll(gr); rerr == nil && containsEmbeddedPSK(unzipped, pskHex, depth-1) {
					_ = gr.Close()
					return true
				}
				_ = gr.Close()
			}
		}
		if containsEmbeddedPSK(decoded, pskHex, depth-1) {
			return true
		}
	}
	return false
}

func TestContainsEmbeddedPSKBehindClassUTF8LengthPrefix(t *testing.T) {
	const pskHex = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"
	var compressed bytes.Buffer
	zw := gzip.NewWriter(&compressed)
	if _, err := zw.Write([]byte("class-prefix-" + pskHex)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	encoded := base64.StdEncoding.EncodeToString(compressed.Bytes())
	for _, tc := range []struct {
		name   string
		prefix []byte
	}{
		{name: "one Base64 length byte", prefix: []byte{0x01, 0x96, 0x70}},
		{name: "two Base64 length bytes", prefix: []byte{0x01, 0x75, 0x70}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			classBytes := append(append([]byte(nil), tc.prefix...), encoded...)
			if !containsEmbeddedPSK(classBytes, pskHex, 2) {
				t.Fatal("embedded PSK was not found behind class UTF-8 length prefix")
			}
		})
	}
}

func TestJavaGenWebAPIAndMCPIntegration(t *testing.T) {
	requireJavaGenRuntime(t)
	env := newTestEnv(t)
	svc, mcpSrv, ts, token := env.svc, env.mcpSrv, env.ts, env.token
	reqCtx := context.Background()

	stStatus, _, stBody := getJSONWebAPI(t, reqCtx, ts.URL+"/api/javagen/status", token)
	if stStatus != http.StatusOK {
		t.Fatalf("GET /api/javagen/status = %d", stStatus)
	}
	var st javagen.Status
	if err := json.Unmarshal(stBody, &st); err != nil {
		t.Fatal(err)
	}
	if !st.Available {
		t.Fatalf("expected javagen status available=true, got %+v", st)
	}

	connBytes, err := assets.ConnectorArtifact("java")
	if err != nil {
		t.Fatal(err)
	}
	connSum := sha256.Sum256(connBytes)
	wantConnSHA := hex.EncodeToString(connSum[:])
	if st.ConnectorSHA256 != wantConnSHA {
		t.Fatalf("connector sha mismatch: got %s, want %s", st.ConnectorSHA256, wantConnSHA)
	}

	prevStatus, _, prevBody := postJSONWebAPI(t, reqCtx, ts.URL+"/api/scripts/preview", token, map[string]any{
		"runtime": "java",
		"java_options": map[string]any{
			"container":   "tomcat",
			"component":   "JakartaFilter",
			"target_jdk":  17,
			"packer":      "jsp",
			"url_pattern": "/*",
			"traffic_match": map[string]any{
				"mode":  "header",
				"name":  "X-NoOne-Gate",
				"value": "integ-token-1",
			},
		},
	})
	if prevStatus != http.StatusOK {
		t.Fatalf("POST /api/scripts/preview = %d", prevStatus)
	}
	var prev app.PreviewScriptResult
	if err := json.Unmarshal(prevBody, &prev); err != nil {
		t.Fatal(err)
	}
	if prev.Script == nil || prev.Script.ConnectorSHA256 != wantConnSHA {
		t.Fatalf("unexpected preview script: %+v", prev.Script)
	}
	if prev.Script.ConnectionPatch == nil || prev.Script.ConnectionPatch.SuggestedHeaders["X-NoOne-Gate"] != "integ-token-1" {
		t.Fatalf("expected suggested_headers in connection_patch, got %+v", prev.Script.ConnectionPatch)
	}
	if !strings.Contains(prev.Script.Content, "<%") {
		t.Fatalf("expected JSP content")
	}

	if prev.DraftID == "" {
		t.Fatalf("expected non-empty draft_id from /api/scripts/preview")
	}
	createStatus, _, createBody := postJSONWebAPI(t, reqCtx, ts.URL+"/api/sites", token, map[string]any{
		"name":                "JavaGen Valve Site",
		"runtime":             "java",
		"draft_id":            prev.DraftID,
		"custom_headers":      map[string]string{"X-NoOne-Gate": "integ-token-1"},
		"custom_query_params": map[string]string{"nn_gate": "q123"},
	})
	if createStatus != http.StatusCreated && createStatus != http.StatusOK {
		t.Fatalf("POST /api/sites = %d", createStatus)
	}
	var created struct {
		Site struct {
			ID                string            `json:"id"`
			CustomHeaders     map[string]string `json:"custom_headers"`
			CustomQueryParams map[string]string `json:"custom_query_params"`
		} `json:"site"`
	}
	if err := json.Unmarshal(createBody, &created); err != nil {
		t.Fatal(err)
	}

	sameGenStatus, _, sameGenBody := postJSONWebAPI(t, reqCtx, ts.URL+"/api/sites/"+created.Site.ID+"/script", token, map[string]any{
		"java_options": map[string]any{
			"container":   "tomcat",
			"component":   "JakartaFilter",
			"target_jdk":  17,
			"packer":      "jsp",
			"url_pattern": "/*",
			"traffic_match": map[string]any{
				"mode":  "header",
				"name":  "X-NoOne-Gate",
				"value": "integ-token-1",
			},
		},
	})
	if sameGenStatus != http.StatusOK {
		t.Fatalf("POST /api/sites/{id}/script (matching preview) = %d", sameGenStatus)
	}
	var sameGen scriptgen.GeneratedScript
	if err := json.Unmarshal(sameGenBody, &sameGen); err != nil {
		t.Fatal(err)
	}
	boundSite, err := svc.GetSite(reqCtx, created.Site.ID)
	if err != nil {
		t.Fatalf("GetSite(%s): %v", created.Site.ID, err)
	}
	boundPSKHex := boundSite.PSKHex
	if sameGen.ConnectorSHA256 != prev.Script.ConnectorSHA256 {
		t.Fatalf("site script ConnectorSHA256 = %s, want preview ConnectorSHA256 %s", sameGen.ConnectorSHA256, prev.Script.ConnectorSHA256)
	}
	if sameGen.SiteBaseIDHex != prev.Script.SiteBaseIDHex {
		t.Fatalf("site script SiteBaseIDHex = %s, want preview SiteBaseIDHex %s", sameGen.SiteBaseIDHex, prev.Script.SiteBaseIDHex)
	}
	if !containsEmbeddedPSK([]byte(prev.Script.Content), boundPSKHex, 3) {
		t.Fatalf("preview script does not embed bound site PSK (draft_id PSK was not bound)")
	}
	if !containsEmbeddedPSK([]byte(sameGen.Content), boundPSKHex, 3) {
		t.Fatalf("regenerated site script does not embed bound site PSK")
	}

	reuseStatus, _, _ := postJSONWebAPI(t, reqCtx, ts.URL+"/api/sites", token, map[string]any{
		"name":     "JavaGen Reuse Draft Should Fail",
		"runtime":  "java",
		"draft_id": prev.DraftID,
	})
	if reuseStatus != http.StatusBadRequest {
		t.Fatalf("reusing consumed draft_id: status = %d, want 400", reuseStatus)
	}

	genStatus, _, genBody := postJSONWebAPI(t, reqCtx, ts.URL+"/api/sites/"+created.Site.ID+"/script", token, map[string]any{
		"java_options": map[string]any{
			"container":  "tomcat",
			"component":  "jakarta_valve",
			"target_jdk": 17,
			"packer":     "class",
			"traffic_match": map[string]any{
				"mode":  "req_param",
				"name":  "nn_gate",
				"value": "q123",
			},
		},
	})
	if genStatus != http.StatusOK {
		t.Fatalf("POST /api/sites/{id}/script = %d", genStatus)
	}
	var gen scriptgen.GeneratedScript
	if err := json.Unmarshal(genBody, &gen); err != nil {
		t.Fatal(err)
	}
	if len(gen.Artifacts) != 1 || gen.Artifacts[0].Encoding != "base64" {
		t.Fatalf("expected 1 base64 class artifact, got %+v", gen.Artifacts)
	}
	decodedClass, err := base64.StdEncoding.DecodeString(gen.Artifacts[0].Content)
	if err != nil || len(decodedClass) < 100 || decodedClass[0] != 0xCA || decodedClass[1] != 0xFE {
		t.Fatalf("expected valid CAFEBABE .class bytes")
	}
	if gen.ConnectionPatch == nil || gen.ConnectionPatch.SuggestedQueryParams["nn_gate"] != "q123" {
		t.Fatalf("expected suggested_query_params in connection_patch, got %+v", gen.ConnectionPatch)
	}

	rotStatus, _, _ := postJSONWebAPI(t, reqCtx, ts.URL+"/api/sites/"+created.Site.ID+"/rotate-key", token, map[string]any{
		"java_options": map[string]any{
			"container":  "spring_mvc",
			"component":  "spring_interceptor",
			"target_jdk": 8,
			"packer":     "base64",
			"traffic_match": map[string]any{
				"mode":  "header",
				"name":  "X-Spring-Gate",
				"value": "s123",
			},
		},
	})
	if rotStatus != http.StatusOK {
		t.Fatalf("POST /api/sites/{id}/rotate-key = %d", rotStatus)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	mcpStatus, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("mcpSrv.Start: %v", err)
	}
	defer func() { _ = mcpSrv.Stop(context.Background()) }()

	issued, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}
	session := connectTestMCP(t, mcpStatus.URL, issued.Token)

	dlText, dlIsErr := callTestMCPTool(t, ctx, session, "download_script", map[string]any{
		"site_id": created.Site.ID,
		"java_options": map[string]any{
			"container":  "tomcat",
			"component":  "jakarta_valve",
			"target_jdk": 17,
			"packer":     "class",
			"traffic_match": map[string]any{
				"mode":  "req_param",
				"name":  "nn_gate",
				"value": "q123",
			},
		},
	})
	if dlIsErr {
		t.Fatalf("MCP download_script failed: %s", dlText)
	}
	var dlOut map[string]any
	if err := json.Unmarshal([]byte(dlText), &dlOut); err != nil {
		t.Fatal(err)
	}
	localPath, _ := dlOut["local_path"].(string)
	diskBytes, err := os.ReadFile(localPath)
	if err != nil {
		t.Fatalf("read downloaded artifact %s: %v", localPath, err)
	}
	if len(diskBytes) < 100 || diskBytes[0] != 0xCA || diskBytes[1] != 0xFE {
		t.Fatalf("expected binary CAFEBABE .class on disk, got %x", diskBytes[:4])
	}
}

func newTestAuthenticatedUnaryResponse(t *testing.T) (envelope.DerivedKeys, []byte) {
	t.Helper()
	psk := make([]byte, 32)
	siteBaseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatalf("DefaultSiteBaseID: %v", err)
	}
	keys, err := envelope.DeriveKeys(psk, siteBaseID)
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
	}
	var endpointID [16]byte
	copy(endpointID[:12], siteBaseID[:])
	respWire, err := envelope.PackFrame(keys, envelope.Header{
		Version:     envelope.ProtocolVer,
		Mode:        envelope.ModeUnaryRPC,
		Flags:       envelope.FlagResponse,
		CipherSuite: envelope.SuiteAES128GCM,
		EndpointID:  endpointID,
	}, nil)
	if err != nil {
		t.Fatalf("PackFrame: %v", err)
	}
	return keys, respWire
}

func TestCustomQueryParamsTransport(t *testing.T) {
	keys, respWire := newTestAuthenticatedUnaryResponse(t)

	var gotQuery string
	var gotHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		gotHeader = r.Header.Get("X-NoOne-Gate")
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(respWire)
	}))
	defer srv.Close()

	tr, err := carrier.NewUnaryHTTPCarrier(carrier.EndpointConfig{
		Endpoint:          srv.URL + "/api/test",
		Keys:              keys,
		CustomHeaders:     map[string]string{"X-NoOne-Gate": "hdr-val"},
		CustomQueryParams: map[string]string{"nn_gate": "qry-val"},
	})
	if err != nil {
		t.Fatalf("NewUnaryHTTPCarrier: %v", err)
	}

	if _, err := tr.Exchange(context.Background(), []byte("hello")); err != nil {
		t.Fatalf("Exchange: %v", err)
	}
	if gotHeader != "hdr-val" {
		t.Fatalf("expected X-NoOne-Gate=hdr-val, got %q", gotHeader)
	}
	if gotQuery != "nn_gate=qry-val" {
		t.Fatalf("expected RawQuery nn_gate=qry-val, got %q", gotQuery)
	}
}

func TestRotateSiteKeyWithOptionsFailurePreservesPSK(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t)

	const oldPSKHex = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	targetSrv := startNNEPHandshakeFixtureServer(t, oldPSKHex, nil)

	site, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
		Name:     "Rotate Atomicity Site",
		Runtime:  "java",
		Endpoint: targetSrv.URL,
		PSKHex:   oldPSKHex,
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	origPSKHex := site.PSKHex
	origScript, err := env.svc.GenerateScriptWithRequest(ctx, app.AdminActor(), site.ID, app.GenerateScriptRequest{})
	if err != nil {
		t.Fatalf("GenerateScriptWithRequest before: %v", err)
	}
	if rt, err := env.svc.CheckConnection(ctx, app.AdminActor(), site.ID); err != nil || rt != "java" {
		t.Fatalf("initial CheckConnection failed: rt=%q err=%v", rt, err)
	}

	assertOldPSKIntact := func(stage string) {
		t.Helper()
		curSite, gerr := env.svc.GetSite(ctx, site.ID)
		if gerr != nil {
			t.Fatalf("%s: GetSite failed: %v", stage, gerr)
		}
		if curSite.PSKHex != origPSKHex {
			t.Fatalf("%s: PSK was mutated on failed rotation: got %s want %s", stage, curSite.PSKHex, origPSKHex)
		}
		curScript, serr := env.svc.GenerateScriptWithRequest(ctx, app.AdminActor(), site.ID, app.GenerateScriptRequest{})
		if serr != nil {
			t.Fatalf("%s: GenerateScriptWithRequest failed: %v", stage, serr)
		}
		if curScript.ConnectorSHA256 != origScript.ConnectorSHA256 {
			t.Fatalf("%s: connector sha changed after failed rotation: got %s want %s", stage, curScript.ConnectorSHA256, origScript.ConnectorSHA256)
		}
		if !strings.Contains(curScript.Content, `NN_PSK_HEX = "`+oldPSKHex+`"`) {
			t.Fatalf("%s: generated script no longer embeds original PSK after failed rotation", stage)
		}
		if rt, cerr := env.svc.CheckConnection(ctx, app.AdminActor(), site.ID); cerr != nil || rt != "java" {
			t.Fatalf("%s: CheckConnection with old PSK failed: rt=%q err=%v", stage, rt, cerr)
		}
	}

	// 1. Failure via invalid java_options (service call & HTTP API)
	badOpts := &javagen.JavaOptions{
		Container:    "jetty",
		Component:    "jakarta_valve",
		TargetJDK:    17,
		Packer:       "jsp",
		TrafficMatch: &javagen.TrafficMatch{Mode: "header", Name: "X-Gate", Value: "v"},
	}
	if _, err := env.svc.RotateSiteKeyWithAllOptions(ctx, site.ID, "", "", badOpts, nil, nil); !errors.Is(err, app.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for bad options, got %v", err)
	}
	assertOldPSKIntact("invalid_options_service")

	badStatus, _, _ := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/rotate-key", env.token, map[string]any{
		"java_options": badOpts,
	})
	if badStatus != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid java_options rotate-key, got %d", badStatus)
	}
	assertOldPSKIntact("invalid_options_http")

	t.Setenv("NOONE_JAVAGEN_DIR", filepath.Join(t.TempDir(), "missing-javagen"))
	validOpts := &javagen.JavaOptions{
		Container:    "tomcat",
		Component:    "jakarta_filter",
		TargetJDK:    17,
		Packer:       "jsp",
		TrafficMatch: &javagen.TrafficMatch{Mode: "header", Name: "X-Gate", Value: "v"},
	}
	if _, err := env.svc.RotateSiteKeyWithAllOptions(ctx, site.ID, "", "", validOpts, nil, nil); !errors.Is(err, javagen.ErrUnavailable) {
		t.Fatalf("expected javagen.ErrUnavailable, got %v", err)
	}
	assertOldPSKIntact("unavailable_runtime")

	unavailStatus, _, _ := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/rotate-key", env.token, map[string]any{
		"java_options": validOpts,
	})
	if unavailStatus != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 for unavailable javagen rotate-key, got %d", unavailStatus)
	}
	assertOldPSKIntact("unavailable_runtime_http")

	// 3. Failure via tampered/missing manifest.json integrity error
	brokenDir := t.TempDir()
	jreBin := filepath.Join(brokenDir, "jre", "bin")
	if err := os.MkdirAll(jreBin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(brokenDir, "javagen-cli.jar"), []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(jreBin, "java"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(jreBin, "java.exe"), []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NOONE_JAVAGEN_DIR", brokenDir)

	if _, err := env.svc.RotateSiteKeyWithAllOptions(ctx, site.ID, "", "", validOpts, nil, nil); !errors.Is(err, javagen.ErrIntegrity) {
		t.Fatalf("expected javagen.ErrIntegrity, got %v", err)
	}
	assertOldPSKIntact("integrity_failure")
}

func TestCustomQueryParamsDraftAndSiteCRUDPersistence(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t)

	const draftPSKHex = "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
	var gateMu sync.RWMutex
	expectedGate := "draft-gate-1"
	setExpectedGate := func(v string) {
		gateMu.Lock()
		expectedGate = v
		gateMu.Unlock()
	}

	targetSrv := startNNEPHandshakeFixtureServer(t, draftPSKHex, func(r *http.Request) bool {
		gateMu.RLock()
		want := expectedGate
		gateMu.RUnlock()
		return javaAdapterMatchesQuery(r.URL.RawQuery, "nn_gate", want)
	})

	if _, err := env.svc.TestDraftConnection(ctx, app.DraftConnectionInput{
		Runtime:  "java",
		Endpoint: targetSrv.URL,
		PSKHex:   draftPSKHex,
	}); err == nil {
		t.Fatal("expected TestDraftConnection without custom_query_params to fail against gated endpoint")
	}

	draftFailStatus, _, _ := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/test-draft", env.token, map[string]any{
		"runtime":             "java",
		"endpoint":            targetSrv.URL,
		"psk_hex":             draftPSKHex,
		"custom_query_params": map[string]string{"nn_gate": "wrong-value"},
	})
	if draftFailStatus == http.StatusOK {
		t.Fatalf("expected /api/sites/test-draft with wrong custom_query_params to fail, got 200")
	}

	draftOKStatus, _, draftOKBody := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/test-draft", env.token, map[string]any{
		"runtime":             "java",
		"endpoint":            targetSrv.URL,
		"psk_hex":             draftPSKHex,
		"custom_query_params": map[string]string{"nn_gate": "draft-gate-1"},
	})
	if draftOKStatus != http.StatusOK {
		t.Fatalf("POST /api/sites/test-draft = %d (%s)", draftOKStatus, string(draftOKBody))
	}
	var draftRes app.DraftConnectionResult
	if err := json.Unmarshal(draftOKBody, &draftRes); err != nil {
		t.Fatal(err)
	}
	if !draftRes.OK || draftRes.RuntimeReported != "java" || !draftRes.RuntimeMatch {
		t.Fatalf("unexpected TestDraftConnection result: %+v", draftRes)
	}

	setExpectedGate("gate-v1")
	createStatus, _, createBody := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites", env.token, map[string]any{
		"name":                "Query CRUD Site",
		"runtime":             "java",
		"endpoint":            targetSrv.URL,
		"psk_hex":             draftPSKHex,
		"custom_query_params": map[string]string{"nn_gate": "gate-v1", "extra": "alpha"},
	})
	if createStatus != http.StatusCreated {
		t.Fatalf("POST /api/sites = %d (%s)", createStatus, string(createBody))
	}
	var created struct {
		Site struct {
			ID                    string   `json:"id"`
			CustomQueryParamNames []string `json:"custom_query_param_names"`
		} `json:"site"`
	}
	if err := json.Unmarshal(createBody, &created); err != nil {
		t.Fatal(err)
	}
	siteID := created.Site.ID

	fetchSiteView := func() (map[string]string, []string) {
		t.Helper()
		status, _, body := getJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+siteID, env.token)
		if status != http.StatusOK {
			t.Fatalf("GET /api/sites/%s = %d", siteID, status)
		}
		var out struct {
			Site struct {
				CustomQueryParams     map[string]string `json:"custom_query_params"`
				CustomQueryParamNames []string          `json:"custom_query_param_names"`
			} `json:"site"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatal(err)
		}
		return out.Site.CustomQueryParams, out.Site.CustomQueryParamNames
	}

	gotParams, gotNames := fetchSiteView()
	if len(gotParams) != 2 || gotParams["nn_gate"] != "gate-v1" || gotParams["extra"] != "alpha" {
		t.Fatalf("GetSite custom_query_params after create = %+v", gotParams)
	}
	if len(gotNames) != 2 || gotNames[0] != "extra" || gotNames[1] != "nn_gate" {
		t.Fatalf("GetSite custom_query_param_names after create = %+v", gotNames)
	}
	if rt, err := env.svc.CheckConnection(ctx, app.AdminActor(), siteID); err != nil || rt != "java" {
		t.Fatalf("CheckConnection after create failed: rt=%q err=%v", rt, err)
	}

	keepStatus, _, _ := callWebAPI(t, ctx, http.MethodPatch, env.ts.URL+"/api/sites/"+siteID, env.token, map[string]any{
		"name": "Query CRUD Site Renamed",
	})
	if keepStatus != http.StatusOK {
		t.Fatalf("PATCH /api/sites/%s (preserve) = %d", siteID, keepStatus)
	}
	gotParams, gotNames = fetchSiteView()
	if len(gotParams) != 2 || gotParams["nn_gate"] != "gate-v1" || gotParams["extra"] != "alpha" {
		t.Fatalf("omitting custom_query_params did not preserve values: %+v", gotParams)
	}
	if len(gotNames) != 2 || gotNames[0] != "extra" || gotNames[1] != "nn_gate" {
		t.Fatalf("omitting custom_query_params did not preserve names: %+v", gotNames)
	}

	setExpectedGate("gate-v2")
	updStatus, _, _ := callWebAPI(t, ctx, http.MethodPatch, env.ts.URL+"/api/sites/"+siteID, env.token, map[string]any{
		"custom_query_params": map[string]string{"nn_gate": "gate-v2"},
	})
	if updStatus != http.StatusOK {
		t.Fatalf("PATCH /api/sites/%s (update) = %d", siteID, updStatus)
	}
	gotParams, gotNames = fetchSiteView()
	if len(gotParams) != 1 || gotParams["nn_gate"] != "gate-v2" {
		t.Fatalf("GetSite custom_query_params after update = %+v", gotParams)
	}
	if len(gotNames) != 1 || gotNames[0] != "nn_gate" {
		t.Fatalf("GetSite custom_query_param_names after update = %+v", gotNames)
	}
	if rt, err := env.svc.CheckConnection(ctx, app.AdminActor(), siteID); err != nil || rt != "java" {
		t.Fatalf("CheckConnection after update failed: rt=%q err=%v", rt, err)
	}

	// Verify persistence across reopening app.Service on the same workspace
	reopened, err := app.Open(app.Options{
		WorkspaceDir: env.ws,
		SkipLock:     true,
	})
	if err != nil {
		t.Fatalf("reopen app.Service: %v", err)
	}
	reopenedSite, err := reopened.GetSite(ctx, siteID)
	if err != nil {
		_ = reopened.Close()
		t.Fatalf("reopened.GetSite: %v", err)
	}
	reopenedParams, err := reopened.GetSiteCustomQueryParams(ctx, siteID)
	_ = reopened.Close()
	if err != nil {
		t.Fatalf("reopened.GetSiteCustomQueryParams: %v", err)
	}
	if len(reopenedSite.CustomQueryParamNames) != 1 || reopenedSite.CustomQueryParamNames[0] != "nn_gate" || reopenedParams["nn_gate"] != "gate-v2" {
		t.Fatalf("persisted query params mismatch after reopen: names=%v params=%v", reopenedSite.CustomQueryParamNames, reopenedParams)
	}

	clearStatus, _, _ := callWebAPI(t, ctx, http.MethodPatch, env.ts.URL+"/api/sites/"+siteID, env.token, map[string]any{
		"custom_query_params": map[string]string{},
	})
	if clearStatus != http.StatusOK {
		t.Fatalf("PATCH /api/sites/%s (clear) = %d", siteID, clearStatus)
	}
	gotParams, gotNames = fetchSiteView()
	if len(gotParams) != 0 || len(gotNames) != 0 {
		t.Fatalf("expected cleared custom_query_params, got params=%+v names=%+v", gotParams, gotNames)
	}
	svcParams, err := env.svc.GetSiteCustomQueryParams(ctx, siteID)
	if err != nil || len(svcParams) != 0 {
		t.Fatalf("expected empty GetSiteCustomQueryParams after clear, got params=%+v err=%v", svcParams, err)
	}
	if _, err := env.svc.CheckConnection(ctx, app.AdminActor(), siteID); err == nil {
		t.Fatal("expected CheckConnection to fail after clearing required custom_query_params")
	}
}

func TestCustomQueryParamsSpecialCharsJavaURLDecoderInterop(t *testing.T) {
	testCases := []struct {
		name      string
		endpointQ string
		params    map[string]string
		checkKey  string
		checkVal  string
	}{
		{
			name:      "value with space plus amp eq percent and literal percent-zz",
			endpointQ: "existing=1",
			params: map[string]string{
				"nn_gate": "hello world+plus&amp=eq%20pct%zz",
			},
			checkKey: "nn_gate",
			checkVal: "hello world+plus&amp=eq%20pct%zz",
		},
		{
			name:      "multiple params with special symbols",
			endpointQ: "",
			params: map[string]string{
				"a_param": "x&y=z+1 2%3",
				"nn_gate": "token + & = %2B %26 %3D end",
			},
			checkKey: "nn_gate",
			checkVal: "token + & = %2B %26 %3D end",
		},
		{
			name:      "key with space plus percent and special value",
			endpointQ: "mode=test",
			params: map[string]string{
				"gate key+1%2": "val=a&b+c d%25",
			},
			checkKey: "gate key+1%2",
			checkVal: "val=a&b+c d%25",
		},
	}

	keys, respWire := newTestAuthenticatedUnaryResponse(t)

	var mu sync.Mutex
	var lastRawQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		lastRawQuery = r.URL.RawQuery
		mu.Unlock()
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(respWire)
	}))
	defer srv.Close()

	// Collect actual wire RawQuery values sent by carrier.UnaryHTTPCarrier for JVM verification.
	type capturedCase struct {
		name     string
		rawQuery string
		key      string
		val      string
	}
	captured := make([]capturedCase, 0, len(testCases))

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ep := srv.URL + "/api/test"
			if tc.endpointQ != "" {
				ep += "?" + tc.endpointQ
			}
			tr, err := carrier.NewUnaryHTTPCarrier(carrier.EndpointConfig{
				Endpoint:          ep,
				Keys:              keys,
				CustomQueryParams: tc.params,
			})
			if err != nil {
				t.Fatalf("NewUnaryHTTPCarrier: %v", err)
			}

			if _, err := tr.Exchange(context.Background(), []byte("hello")); err != nil {
				t.Fatalf("Exchange: %v", err)
			}

			mu.Lock()
			rawQ := lastRawQuery
			mu.Unlock()

			if !javaAdapterMatchesQuery(rawQ, tc.checkKey, tc.checkVal) {
				t.Fatalf("Go mirror of Java adapter failed to match key=%q val=%q in RawQuery=%q", tc.checkKey, tc.checkVal, rawQ)
			}
			// Negative check: wrong value must not match
			if javaAdapterMatchesQuery(rawQ, tc.checkKey, tc.checkVal+"-mismatch") {
				t.Fatalf("unexpected match for wrong value against RawQuery=%q", rawQ)
			}
			if tc.endpointQ == "existing=1" && !javaAdapterMatchesQuery(rawQ, "existing", "1") {
				t.Fatalf("existing endpoint query param was lost in RawQuery=%q", rawQ)
			}

			captured = append(captured, capturedCase{
				name:     tc.name,
				rawQuery: rawQ,
				key:      tc.checkKey,
				val:      tc.checkVal,
			})
		})
	}

	// Execute real Java java.net.URLDecoder.decode(..., "UTF-8") using the exact
	// query-matching algorithm from NoOne*Adapter.java when javac + java are available.
	javacBin, javacErr := exec.LookPath("javac")
	javaBin, javaErr := exec.LookPath("java")
	if javacErr != nil || javaErr != nil {
		t.Logf("javac/java not in PATH (javac=%v java=%v); skipping live JVM URLDecoder check", javacErr, javaErr)
		return
	}

	probeDir := t.TempDir()
	probeSrc := filepath.Join(probeDir, "QueryMatchProbe.java")
	const javaCode = `import java.net.URLDecoder;

public class QueryMatchProbe {
    private static boolean matchesReqParam(String query, String name, String expected) {
        if (query == null || query.isEmpty()) {
            return false;
        }
        String[] pairs = query.split("&");
        for (String pair : pairs) {
            int idx = pair.indexOf('=');
            String k = idx >= 0 ? pair.substring(0, idx) : pair;
            String v = idx >= 0 ? pair.substring(idx + 1) : "";
            try {
                k = URLDecoder.decode(k, "UTF-8");
                v = URLDecoder.decode(v, "UTF-8");
            } catch (Exception ignored) {
                return false;
            }
            if (name.equals(k)) {
                return expected == null || expected.isEmpty() || expected.equals(v);
            }
        }
        return false;
    }

    public static void main(String[] args) {
        String rawQuery = args[0];
        String name = args[1];
        String expected = args[2];
        if (!matchesReqParam(rawQuery, name, expected)) {
            System.err.println("URLDecoder mismatch for query=" + rawQuery + " name=" + name + " expected=" + expected);
            System.exit(1);
        }
        if (matchesReqParam(rawQuery, name, expected + "-wrong")) {
            System.err.println("URLDecoder falsely matched wrong value");
            System.exit(2);
        }
    }
}
`
	if err := os.WriteFile(probeSrc, []byte(javaCode), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(javacBin, probeSrc).CombinedOutput(); err != nil {
		t.Fatalf("compile QueryMatchProbe.java: %v\n%s", err, string(out))
	}

	for _, c := range captured {
		out, err := exec.Command(javaBin, "-cp", probeDir, "QueryMatchProbe", c.rawQuery, c.key, c.val).CombinedOutput()
		if err != nil {
			t.Fatalf("JVM URLDecoder interop failed for %q (RawQuery=%q): %v\n%s", c.name, c.rawQuery, err, string(out))
		}
	}
}

func TestMCPDownloadUpdateAndConnectSiteFlow(t *testing.T) {
	requireJavaGenRuntime(t)
	env := newTestEnv(t)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	mcpStatus, err := env.mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("mcpSrv.Start: %v", err)
	}
	defer func() { _ = env.mcpSrv.Stop(context.Background()) }()

	issued, err := env.svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}
	session := connectTestMCP(t, mcpStatus.URL, issued.Token)

	callToolJSON := func(t *testing.T, name string, args map[string]any) (map[string]any, bool, string) {
		t.Helper()
		raw, isErr := callTestMCPTool(t, ctx, session, name, args)
		var parsed map[string]any
		_ = json.Unmarshal([]byte(raw), &parsed)
		return parsed, isErr, raw
	}

	subtests := []struct {
		name      string
		javaOpts  map[string]any
		patchKey  string
		updateKey string
		gateName  string
		gateVal   string
		gateCheck func(r *http.Request) bool
	}{
		{
			name: "header_traffic_gate",
			javaOpts: map[string]any{
				"container":   "tomcat",
				"component":   "jakarta_filter",
				"target_jdk":  17,
				"packer":      "jsp",
				"url_pattern": "/*",
				"traffic_match": map[string]any{
					"mode":  "header",
					"name":  "X-NoOne-Gate",
					"value": "mcp-hdr-secret",
				},
			},
			patchKey:  "suggested_headers",
			updateKey: "custom_headers",
			gateName:  "X-NoOne-Gate",
			gateVal:   "mcp-hdr-secret",
			gateCheck: func(r *http.Request) bool {
				return r.Header.Get("X-NoOne-Gate") == "mcp-hdr-secret"
			},
		},
		{
			name: "req_param_traffic_gate",
			javaOpts: map[string]any{
				"container":  "tomcat",
				"component":  "jakarta_valve",
				"target_jdk": 17,
				"packer":     "class",
				"traffic_match": map[string]any{
					"mode":  "req_param",
					"name":  "nn_gate",
					"value": "mcp gate+val&1=2%3",
				},
			},
			patchKey:  "suggested_query_params",
			updateKey: "custom_query_params",
			gateName:  "nn_gate",
			gateVal:   "mcp gate+val&1=2%3",
			gateCheck: func(r *http.Request) bool {
				return javaAdapterMatchesQuery(r.URL.RawQuery, "nn_gate", "mcp gate+val&1=2%3")
			},
		},
	}

	for _, tc := range subtests {
		t.Run(tc.name, func(t *testing.T) {
			// 1. create_site (no endpoint, no traffic gate headers/query yet)
			createOut, isErr, raw := callToolJSON(t, "create_site", map[string]any{
				"name":    "MCP Flow " + tc.name,
				"runtime": "java",
			})
			if isErr {
				t.Fatalf("create_site failed: %s", raw)
			}
			siteObj, ok := createOut["site"].(map[string]any)
			if !ok {
				t.Fatalf("create_site missing site object: %s", raw)
			}
			siteID, ok := siteObj["id"].(string)
			if !ok {
				t.Fatalf("create_site missing site id: %s", raw)
			}

			storedSite, err := env.svc.GetSite(ctx, siteID)
			if err != nil {
				t.Fatalf("GetSite: %v", err)
			}
			targetSrv := startNNEPHandshakeFixtureServer(t, storedSite.PSKHex, tc.gateCheck)

			// 2. download_script -> artifact saved on disk + connection_patch returned
			dlOut, isErr, raw := callToolJSON(t, "download_script", map[string]any{
				"site_id":      siteID,
				"java_options": tc.javaOpts,
			})
			if isErr {
				t.Fatalf("download_script failed: %s", raw)
			}
			localPath, _ := dlOut["local_path"].(string)
			if _, statErr := os.Stat(localPath); statErr != nil {
				t.Fatalf("downloaded artifact missing at %q: %v", localPath, statErr)
			}
			patchObj, ok := dlOut["connection_patch"].(map[string]any)
			if !ok {
				t.Fatalf("expected connection_patch in download_script output: %s", raw)
			}
			suggestedRaw, ok := patchObj[tc.patchKey].(map[string]any)
			if !ok || suggestedRaw[tc.gateName] != tc.gateVal {
				t.Fatalf("expected %s[%q]=%q in connection_patch, got %+v", tc.patchKey, tc.gateName, tc.gateVal, patchObj)
			}
			suggestedMap := make(map[string]string, len(suggestedRaw))
			for k, v := range suggestedRaw {
				suggestedMap[k], _ = v.(string)
			}

			// 3. update_site with endpoint only -> connect_site must fail because traffic gate is missing
			_, isErr, raw = callToolJSON(t, "update_site", map[string]any{
				"site_id":  siteID,
				"endpoint": targetSrv.URL,
			})
			if isErr {
				t.Fatalf("update_site(endpoint) failed: %s", raw)
			}
			_, isErr, raw = callToolJSON(t, "connect_site", map[string]any{
				"site_id": siteID,
			})
			if !isErr {
				t.Fatalf("expected connect_site to fail before applying traffic gate patch, got: %s", raw)
			}

			// 4. update_site applying custom_headers / custom_query_params from connection_patch
			_, isErr, raw = callToolJSON(t, "update_site", map[string]any{
				"site_id":    siteID,
				tc.updateKey: suggestedMap,
			})
			if isErr {
				t.Fatalf("update_site(%s) failed: %s", tc.updateKey, raw)
			}

			// 5. connect_site now succeeds end-to-end
			connOut, isErr, raw := callToolJSON(t, "connect_site", map[string]any{
				"site_id": siteID,
			})
			if isErr {
				t.Fatalf("connect_site after applying %s failed: %s", tc.updateKey, raw)
			}
			if connOut["ok"] != true || connOut["runtime_reported"] != "java" {
				t.Fatalf("unexpected connect_site response: %s", raw)
			}
		})
	}
}
