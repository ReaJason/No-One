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

	"github.com/modelcontextprotocol/go-sdk/mcp"

	_ "noone/internal/sqlitedb"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/comm/carrier"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/javagen"
	"noone/internal/mcpserver"
	"noone/internal/scriptgen"
	"noone/internal/secrets"
	"noone/internal/webapi"
)

func requireRealJavaGenDir(t *testing.T) string {
	t.Helper()
	if env := strings.TrimSpace(os.Getenv("NOONE_JAVAGEN_DIR")); env != "" {
		if _, err := os.Stat(filepath.Join(env, "javagen-cli.jar")); err == nil {
			return env
		}
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	dir := wd
	for {
		candidate := filepath.Join(dir, "build", "javagen")
		if _, err := os.Stat(filepath.Join(candidate, "javagen-cli.jar")); err == nil {
			t.Setenv("NOONE_JAVAGEN_DIR", candidate)
			return candidate
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			if requireLabMode() {
				t.Fatal("build/javagen/javagen-cli.jar not staged while NOONE_REQUIRE_LAB=1; run ./scripts/build-javagen.sh && ./scripts/build-jre.sh")
			}
			t.Skip("build/javagen/javagen-cli.jar not staged; run ./scripts/build-javagen.sh && ./scripts/build-jre.sh")
		}
		dir = parent
	}
}

type testEnv struct {
	ws     string
	sec    *secrets.FileStore
	svc    *app.Service
	mcpSrv *mcpserver.Server
	ts     *httptest.Server
	token  string
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	ws := t.TempDir()
	sec, err := secrets.NewFileStore(filepath.Join(ws, "keyring"))
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	svc, err := app.Open(app.Options{
		WorkspaceDir: ws,
		SecretStore:  sec,
	})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	mcpSrv := mcpserver.New(svc)
	const token = "test-javagen-token"
	srv := webapi.NewWithToken(svc, mcpSrv, nil, "", token)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return &testEnv{
		ws:     ws,
		sec:    sec,
		svc:    svc,
		mcpSrv: mcpSrv,
		ts:     ts,
		token:  token,
	}
}

func newMockNNEPPingServer(t *testing.T, pskHex string, gateCheck func(r *http.Request) bool) *httptest.Server {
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

func doJSONReq(t *testing.T, ts *httptest.Server, token, method, path string, body any) *http.Response {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}
	req, err := http.NewRequest(method, ts.URL+path, &buf)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("X-NoOne-Token", token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("HTTP %s %s: %v", method, path, err)
	}
	return resp
}

type authRoundTripper struct {
	token string
	base  http.RoundTripper
}

func (a authRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	r2 := r.Clone(r.Context())
	r2.Header.Set("Authorization", "Bearer "+a.token)
	return a.base.RoundTrip(r2)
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
	requireRealJavaGenDir(t)
	env := newTestEnv(t)
	svc, mcpSrv, ts, token := env.svc, env.mcpSrv, env.ts, env.token

	// 1. Verify /api/javagen/status
	stResp := doJSONReq(t, ts, token, http.MethodGet, "/api/javagen/status", nil)
	defer stResp.Body.Close()
	if stResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/javagen/status = %d", stResp.StatusCode)
	}
	var st javagen.Status
	if err := json.NewDecoder(stResp.Body).Decode(&st); err != nil {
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

	// 2. Preview Tomcat Jakarta Filter JSP via /api/scripts/preview
	prevResp := doJSONReq(t, ts, token, http.MethodPost, "/api/scripts/preview", map[string]any{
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
	defer prevResp.Body.Close()
	if prevResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/scripts/preview = %d", prevResp.StatusCode)
	}
	var prev app.PreviewScriptResult
	if err := json.NewDecoder(prevResp.Body).Decode(&prev); err != nil {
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

	// 3. Create site using draft_id from preview so the previewed PSK is bound to the site
	if prev.DraftID == "" {
		t.Fatalf("expected non-empty draft_id from /api/scripts/preview")
	}
	createResp := doJSONReq(t, ts, token, http.MethodPost, "/api/sites", map[string]any{
		"name":                "JavaGen Valve Site",
		"runtime":             "java",
		"draft_id":            prev.DraftID,
		"custom_headers":      map[string]string{"X-NoOne-Gate": "integ-token-1"},
		"custom_query_params": map[string]string{"nn_gate": "q123"},
	})
	defer createResp.Body.Close()
	if createResp.StatusCode != http.StatusCreated && createResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/sites = %d", createResp.StatusCode)
	}
	var created struct {
		Site struct {
			ID                string            `json:"id"`
			CustomHeaders     map[string]string `json:"custom_headers"`
			CustomQueryParams map[string]string `json:"custom_query_params"`
		} `json:"site"`
	}
	if err := json.NewDecoder(createResp.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}

	// Verify previewed PSK was bound to the created site (both preview and regenerated script embed the site's bound PSK,
	// while class names are randomized independently per generation).
	sameGenResp := doJSONReq(t, ts, token, http.MethodPost, "/api/sites/"+created.Site.ID+"/script", map[string]any{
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
	defer sameGenResp.Body.Close()
	if sameGenResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/sites/{id}/script (matching preview) = %d", sameGenResp.StatusCode)
	}
	var sameGen scriptgen.GeneratedScript
	if err := json.NewDecoder(sameGenResp.Body).Decode(&sameGen); err != nil {
		t.Fatal(err)
	}
	boundSite, err := svc.GetSite(context.Background(), created.Site.ID)
	if err != nil {
		t.Fatalf("GetSite(%s): %v", created.Site.ID, err)
	}
	boundPSKBytes, err := env.sec.Get(boundSite.CredentialRef)
	if err != nil {
		t.Fatalf("sec.Get bound site PSK: %v", err)
	}
	boundPSKHex := hex.EncodeToString(boundPSKBytes)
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

	// Reusing the consumed draft_id must be rejected
	reuseResp := doJSONReq(t, ts, token, http.MethodPost, "/api/sites", map[string]any{
		"name":     "JavaGen Reuse Draft Should Fail",
		"runtime":  "java",
		"draft_id": prev.DraftID,
	})
	defer reuseResp.Body.Close()
	if reuseResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("reusing consumed draft_id: status = %d, want 400", reuseResp.StatusCode)
	}

	genResp := doJSONReq(t, ts, token, http.MethodPost, "/api/sites/"+created.Site.ID+"/script", map[string]any{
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
	defer genResp.Body.Close()
	if genResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/sites/{id}/script = %d", genResp.StatusCode)
	}
	var gen scriptgen.GeneratedScript
	if err := json.NewDecoder(genResp.Body).Decode(&gen); err != nil {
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

	// 4. Rotate key with java_options
	rotResp := doJSONReq(t, ts, token, http.MethodPost, "/api/sites/"+created.Site.ID+"/rotate-key", map[string]any{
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
	defer rotResp.Body.Close()
	if rotResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/sites/{id}/rotate-key = %d", rotResp.StatusCode)
	}

	// 5. MCP download_script with java_options writes binary .class file to disk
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
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   mcpStatus.URL,
		HTTPClient: &http.Client{Transport: authRoundTripper{token: issued.Token, base: http.DefaultTransport}},
	}, nil)
	if err != nil {
		t.Fatalf("MCP Connect: %v", err)
	}
	defer session.Close()

	res, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "download_script",
		Arguments: map[string]any{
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
		},
	})
	if err != nil || res.IsError {
		t.Fatalf("MCP download_script failed: err=%v res=%+v", err, res)
	}
	var dlOut map[string]any
	textContent, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("unexpected MCP content type %T", res.Content[0])
	}
	if err := json.Unmarshal([]byte(textContent.Text), &dlOut); err != nil {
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

func TestCustomQueryParamsTransport(t *testing.T) {
	var gotQuery string
	var gotHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		gotHeader = r.Header.Get("X-NoOne-Gate")
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(make([]byte, envelope.MinFrameSize))
	}))
	defer srv.Close()

	tr, err := carrier.NewUnaryHTTPCarrier(carrier.EndpointConfig{
		Endpoint:          srv.URL + "/api/test",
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
	mockSrv := newMockNNEPPingServer(t, oldPSKHex, nil)

	site, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
		Name:     "Rotate Atomicity Site",
		Runtime:  "java",
		Endpoint: mockSrv.URL,
		PSKHex:   oldPSKHex,
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	origPSKBytes, err := env.sec.Get(site.CredentialRef)
	if err != nil {
		t.Fatalf("sec.Get before: %v", err)
	}
	origScript, err := env.svc.GenerateScript(ctx, site.ID)
	if err != nil {
		t.Fatalf("GenerateScript before: %v", err)
	}
	if rt, err := env.svc.CheckConnection(ctx, app.AdminActor(), site.ID); err != nil || rt != "java" {
		t.Fatalf("initial CheckConnection failed: rt=%q err=%v", rt, err)
	}

	assertOldPSKIntact := func(stage string) {
		t.Helper()
		curPSKBytes, gerr := env.sec.Get(site.CredentialRef)
		if gerr != nil {
			t.Fatalf("%s: sec.Get failed: %v", stage, gerr)
		}
		if !bytes.Equal(curPSKBytes, origPSKBytes) {
			t.Fatalf("%s: PSK was mutated on failed rotation: got %x want %x", stage, curPSKBytes, origPSKBytes)
		}
		curScript, serr := env.svc.GenerateScript(ctx, site.ID)
		if serr != nil {
			t.Fatalf("%s: GenerateScript failed: %v", stage, serr)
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
	if _, err := env.svc.RotateSiteKeyWithOptions(ctx, site.ID, "", badOpts); !errors.Is(err, app.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for bad options, got %v", err)
	}
	assertOldPSKIntact("invalid_options_service")

	badResp := doJSONReq(t, env.ts, env.token, http.MethodPost, "/api/sites/"+site.ID+"/rotate-key", map[string]any{
		"java_options": badOpts,
	})
	_ = badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid java_options rotate-key, got %d", badResp.StatusCode)
	}
	assertOldPSKIntact("invalid_options_http")

	// 2. Failure via unavailable javagen runtime
	t.Setenv("NOONE_JAVAGEN_DIR", filepath.Join(t.TempDir(), "missing-javagen"))
	validOpts := &javagen.JavaOptions{
		Container:    "tomcat",
		Component:    "jakarta_filter",
		TargetJDK:    17,
		Packer:       "jsp",
		TrafficMatch: &javagen.TrafficMatch{Mode: "header", Name: "X-Gate", Value: "v"},
	}
	if _, err := env.svc.RotateSiteKeyWithOptions(ctx, site.ID, "", validOpts); !errors.Is(err, javagen.ErrUnavailable) {
		t.Fatalf("expected javagen.ErrUnavailable, got %v", err)
	}
	assertOldPSKIntact("unavailable_runtime")

	unavailResp := doJSONReq(t, env.ts, env.token, http.MethodPost, "/api/sites/"+site.ID+"/rotate-key", map[string]any{
		"java_options": validOpts,
	})
	_ = unavailResp.Body.Close()
	if unavailResp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 for unavailable javagen rotate-key, got %d", unavailResp.StatusCode)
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

	if _, err := env.svc.RotateSiteKeyWithOptions(ctx, site.ID, "", validOpts); !errors.Is(err, javagen.ErrIntegrity) {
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

	mockSrv := newMockNNEPPingServer(t, draftPSKHex, func(r *http.Request) bool {
		gateMu.RLock()
		want := expectedGate
		gateMu.RUnlock()
		return javaAdapterMatchesQuery(r.URL.RawQuery, "nn_gate", want)
	})

	// 1. TestDraftConnection: fails without matching custom_query_params, succeeds with matching params
	if _, err := env.svc.TestDraftConnection(ctx, app.DraftConnectionInput{
		Runtime:  "java",
		Endpoint: mockSrv.URL,
		PSKHex:   draftPSKHex,
	}); err == nil {
		t.Fatal("expected TestDraftConnection without custom_query_params to fail against gated endpoint")
	}

	draftFailResp := doJSONReq(t, env.ts, env.token, http.MethodPost, "/api/sites/test-draft", map[string]any{
		"runtime":             "java",
		"endpoint":            mockSrv.URL,
		"psk_hex":             draftPSKHex,
		"custom_query_params": map[string]string{"nn_gate": "wrong-value"},
	})
	_ = draftFailResp.Body.Close()
	if draftFailResp.StatusCode == http.StatusOK {
		t.Fatalf("expected /api/sites/test-draft with wrong custom_query_params to fail, got 200")
	}

	draftOKResp := doJSONReq(t, env.ts, env.token, http.MethodPost, "/api/sites/test-draft", map[string]any{
		"runtime":             "java",
		"endpoint":            mockSrv.URL,
		"psk_hex":             draftPSKHex,
		"custom_query_params": map[string]string{"nn_gate": "draft-gate-1"},
	})
	defer draftOKResp.Body.Close()
	if draftOKResp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(draftOKResp.Body)
		t.Fatalf("POST /api/sites/test-draft = %d (%s)", draftOKResp.StatusCode, string(body))
	}
	var draftRes app.DraftConnectionResult
	if err := json.NewDecoder(draftOKResp.Body).Decode(&draftRes); err != nil {
		t.Fatal(err)
	}
	if !draftRes.OK || draftRes.RuntimeReported != "java" || !draftRes.RuntimeMatch {
		t.Fatalf("unexpected TestDraftConnection result: %+v", draftRes)
	}

	// 2. CreateSite with custom_query_params and verify via GetSite (HTTP + Service)
	setExpectedGate("gate-v1")
	createResp := doJSONReq(t, env.ts, env.token, http.MethodPost, "/api/sites", map[string]any{
		"name":                "Query CRUD Site",
		"runtime":             "java",
		"endpoint":            mockSrv.URL,
		"psk_hex":             draftPSKHex,
		"custom_query_params": map[string]string{"nn_gate": "gate-v1", "extra": "alpha"},
	})
	defer createResp.Body.Close()
	if createResp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(createResp.Body)
		t.Fatalf("POST /api/sites = %d (%s)", createResp.StatusCode, string(body))
	}
	var created struct {
		Site struct {
			ID                    string   `json:"id"`
			CustomQueryParamNames []string `json:"custom_query_param_names"`
		} `json:"site"`
	}
	if err := json.NewDecoder(createResp.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}
	siteID := created.Site.ID

	fetchSiteView := func() (map[string]string, []string) {
		t.Helper()
		resp := doJSONReq(t, env.ts, env.token, http.MethodGet, "/api/sites/"+siteID, nil)
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/sites/%s = %d", siteID, resp.StatusCode)
		}
		var out struct {
			Site struct {
				CustomQueryParams     map[string]string `json:"custom_query_params"`
				CustomQueryParamNames []string          `json:"custom_query_param_names"`
			} `json:"site"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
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

	// 3. UpdateSite omitting custom_query_params preserves existing params
	keepResp := doJSONReq(t, env.ts, env.token, http.MethodPatch, "/api/sites/"+siteID, map[string]any{
		"name": "Query CRUD Site Renamed",
	})
	_ = keepResp.Body.Close()
	if keepResp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH /api/sites/%s (preserve) = %d", siteID, keepResp.StatusCode)
	}
	gotParams, gotNames = fetchSiteView()
	if len(gotParams) != 2 || gotParams["nn_gate"] != "gate-v1" || gotParams["extra"] != "alpha" {
		t.Fatalf("omitting custom_query_params did not preserve values: %+v", gotParams)
	}
	if len(gotNames) != 2 || gotNames[0] != "extra" || gotNames[1] != "nn_gate" {
		t.Fatalf("omitting custom_query_params did not preserve names: %+v", gotNames)
	}

	// 4. UpdateSite replacing custom_query_params updates values and names
	setExpectedGate("gate-v2")
	updResp := doJSONReq(t, env.ts, env.token, http.MethodPatch, "/api/sites/"+siteID, map[string]any{
		"custom_query_params": map[string]string{"nn_gate": "gate-v2"},
	})
	_ = updResp.Body.Close()
	if updResp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH /api/sites/%s (update) = %d", siteID, updResp.StatusCode)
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
		SecretStore:  env.sec,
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

	// 5. UpdateSite with empty {} clears custom_query_params completely
	clearResp := doJSONReq(t, env.ts, env.token, http.MethodPatch, "/api/sites/"+siteID, map[string]any{
		"custom_query_params": map[string]string{},
	})
	_ = clearResp.Body.Close()
	if clearResp.StatusCode != http.StatusOK {
		t.Fatalf("PATCH /api/sites/%s (clear) = %d", siteID, clearResp.StatusCode)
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

	var mu sync.Mutex
	var lastRawQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		lastRawQuery = r.URL.RawQuery
		mu.Unlock()
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(make([]byte, envelope.MinFrameSize))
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
	requireRealJavaGenDir(t)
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
	client := mcp.NewClient(&mcp.Implementation{Name: "test-mcp-flow", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   mcpStatus.URL,
		HTTPClient: &http.Client{Transport: authRoundTripper{token: issued.Token, base: http.DefaultTransport}},
	}, nil)
	if err != nil {
		t.Fatalf("MCP Connect: %v", err)
	}
	defer session.Close()

	callToolJSON := func(t *testing.T, name string, args map[string]any) (map[string]any, bool, string) {
		t.Helper()
		res, callErr := session.CallTool(ctx, &mcp.CallToolParams{
			Name:      name,
			Arguments: args,
		})
		if callErr != nil {
			t.Fatalf("MCP %s transport error: %v", name, callErr)
		}
		tc, ok := res.Content[0].(*mcp.TextContent)
		if !ok {
			t.Fatalf("MCP %s unexpected content type %T", name, res.Content[0])
		}
		raw := tc.Text
		var parsed map[string]any
		_ = json.Unmarshal([]byte(raw), &parsed)
		return parsed, res.IsError, raw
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
			pskBytes, err := env.sec.Get(storedSite.CredentialRef)
			if err != nil {
				t.Fatalf("sec.Get: %v", err)
			}
			mockSrv := newMockNNEPPingServer(t, hex.EncodeToString(pskBytes), tc.gateCheck)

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
				"endpoint": mockSrv.URL,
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
