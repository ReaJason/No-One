package webapi_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/sessiontest"
	"noone/internal/opsec"
)

func installCodeExecPhase2TestOverride(t *testing.T) {
	t.Helper()
	hostBytes, err := assets.ResolveCodeExecLayer(assets.PluginIDJavaCodeExecHost)
	if err != nil {
		t.Fatalf("resolve %s: %v", assets.PluginIDJavaCodeExecHost, err)
	}
	restore := app.SetCodeExecLayerOverrideForTest(func(layerID string) ([]byte, error) {
		raw, rerr := assets.ResolveCodeExecLayer(layerID)
		if rerr == nil && len(raw) > 0 {
			return raw, nil
		}
		if errors.Is(rerr, fs.ErrNotExist) {
			return append([]byte(nil), hostBytes...), nil
		}
		return nil, rerr
	})
	t.Cleanup(restore)
}

func decodeHexPSK(t *testing.T, pskHex string) []byte {
	t.Helper()
	raw, err := hex.DecodeString(pskHex)
	if err != nil {
		t.Fatalf("decode psk hex: %v", err)
	}
	return raw
}

func TestPhase2WebAPIInstrumentSecretsRedisRoutesAndOpsecHeaders(t *testing.T) {
	installCodeExecPhase2TestOverride(t)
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

	// 1. Non-Java site rejects all 5 Phase 2 routes with 400 unsupported_runtime.
	nodeRec := send(http.MethodPost, "/api/sites", `{"name":"p2-node","runtime":"nodejs","endpoint":"http://127.0.0.1:1/node"}`)
	if nodeRec.Code != http.StatusCreated {
		t.Fatalf("create nodejs site status = %d: %s", nodeRec.Code, nodeRec.Body.String())
	}
	var nodeCreated struct {
		Site struct {
			ID string `json:"id"`
		} `json:"site"`
	}
	_ = json.Unmarshal(nodeRec.Body.Bytes(), &nodeCreated)

	for _, tc := range []struct {
		path string
		body string
	}{
		{"/java-exec/instrument/status", `{}`},
		{"/java-exec/instrument", `{"action":"bootstrap"}`},
		{"/java-exec/secrets", `{}`},
		{"/java-exec/redis/read", `{"command":"PING"}`},
		{"/java-exec/redis/exec", `{"command":"SET","args":["k","v"]}`},
	} {
		rec := send(http.MethodPost, "/api/sites/"+nodeCreated.Site.ID+tc.path, tc.body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s on nodejs site status=%d, want 400 (body=%s)", tc.path, rec.Code, rec.Body.String())
		}
		if errBody := decodeAPIError(t, rec); errBody.ErrorCode != "unsupported_runtime" {
			t.Fatalf("%s on nodejs site error_code=%q, want unsupported_runtime", tc.path, errBody.ErrorCode)
		}
	}

	// 2. Java site wired to mock NNEP server verifying OPSEC headers, read-only guards, and plaintext visibility.
	javaRec := send(http.MethodPost, "/api/sites", `{"name":"p2-java","runtime":"java"}`)
	if javaRec.Code != http.StatusCreated {
		t.Fatalf("create java site status = %d: %s", javaRec.Code, javaRec.Body.String())
	}
	var javaCreated struct {
		Site struct {
			ID     string `json:"id"`
			PSKHex string `json:"psk_hex"`
		} `json:"site"`
	}
	_ = json.Unmarshal(javaRec.Body.Bytes(), &javaCreated)
	siteID := javaCreated.Site.ID
	psk := decodeHexPSK(t, javaCreated.Site.PSKHex)

	var mu sync.Mutex
	var recordedCalls []string

	nnepSrv, _ := sessiontest.NewServer(t, psk, func(_ context.Context, req map[string]any) map[string]any {
		pid := ntlv.ScalarString(req["plugin_id"])
		args, _ := req["args"].(map[string]any)
		if pid != assets.PluginIDJavaCodeExecHost {
			return map[string]any{"status": "error", "error_code": "unexpected_plugin"}
		}
		if ntlv.ScalarString(args["action"]) != "layer_exec" {
			return map[string]any{
				"status": "ok", "runtime": "java", "cache_mode": "cached",
				"data": map[string]any{"ok": "1", "host_id": "host-p2-1"},
			}
		}
		layerID := ntlv.ScalarString(args["layer_id"])
		layerArgs, _ := args["layer_args"].(map[string]any)
		lAct := ntlv.ScalarString(layerArgs["action"])
		mu.Lock()
		recordedCalls = append(recordedCalls, layerID+":"+lAct)
		mu.Unlock()

		switch layerID {
		case assets.PluginIDJavaCodeExecInstrument:
			switch lAct {
			case "status":
				return map[string]any{
					"status": "ok", "runtime": "java", "cache_mode": "cached",
					"data": map[string]any{
						"ok":           "1",
						"host_id":      "host-p2-1",
						"control_kind": "instrumentation",
						"channel":      "attach_self",
					},
				}
			case "bootstrap", "jpms_open", "hotswap":
				return map[string]any{
					"status": "ok", "runtime": "java", "cache_mode": "cached",
					"data": map[string]any{
						"ok":           "1",
						"host_id":      "host-p2-1",
						"control_kind": "instrumentation",
						"channel":      "attach",
					},
				}
			}
		case assets.PluginIDJavaCodeExecSecrets:
			switch lAct {
			case "scan":
				return map[string]any{
					"status": "ok", "runtime": "java", "cache_mode": "cached",
					"data": map[string]any{
						"ok":          "1",
						"host_id":     "host-p2-1",
						"total_items": "2",
						"max_items":   "500",
						"counts": map[string]any{
							"config_center": int32(1),
							"cloud_aksk":    int32(1),
						},
						"items": []any{
							map[string]any{
								"category": "config_center",
								"source":   "nacos",
								"key":      "spring.datasource.password",
								"value":    "NacosPlainSecretPass99!",
							},
							map[string]any{
								"category": "cloud_aksk",
								"source":   "aliyun",
								"key":      "accessKeySecret",
								"value":    "AliyunSKPlainValueXYZ!",
							},
						},
						"redis_handles": []any{
							map[string]any{"redis_handle_id": "redis_1", "host": "127.0.0.1", "port": "6379", "password": "RedisPlainPassword!"},
						},
					},
				}
			case "redis_read":
				return map[string]any{
					"status": "ok", "runtime": "java", "cache_mode": "cached",
					"data": map[string]any{
						"ok":              "1",
						"host_id":         "host-p2-1",
						"execution_mode":  "handle_reuse",
						"redis_handle_id": "redis_1",
						"command":         ntlv.ScalarString(layerArgs["command"]),
						"reply_type":      "bulk_string",
						"reply_text":      "redis_version:7.2.0\r\nrequirepass:RedisPlainPassword!",
					},
				}
			case "redis_exec":
				return map[string]any{
					"status": "ok", "runtime": "java", "cache_mode": "cached",
					"data": map[string]any{
						"ok":             "1",
						"host_id":        "host-p2-1",
						"execution_mode": "resp2_socket",
						"command":        ntlv.ScalarString(layerArgs["command"]),
						"reply_type":     "simple_string",
						"reply_text":     "OK",
					},
				}
			}
		}
		return map[string]any{"status": "error", "error_code": "unexpected_layer"}
	})

	updRec := send(http.MethodPatch, "/api/sites/"+siteID, `{"endpoint":"`+nnepSrv.URL+`"}`)
	if updRec.Code != http.StatusOK {
		t.Fatalf("update endpoint status=%d: %s", updRec.Code, updRec.Body.String())
	}

	// 2a. instrument/status -> 200 with OPSEC java.code_exec.read
	stRec := send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/instrument/status", `{}`)
	if stRec.Code != http.StatusOK {
		t.Fatalf("instrument/status status=%d: %s", stRec.Code, stRec.Body.String())
	}
	if got := stRec.Header().Get(opsec.HeaderOpsec); got != opsec.HeaderValueNoOpsec {
		t.Fatalf("instrument/status %s = %q, want %q", opsec.HeaderOpsec, got, opsec.HeaderValueNoOpsec)
	}
	if got := stRec.Header().Get(opsec.HeaderOpsecOperation); got != opsec.OperationJavaCodeExecRead {
		t.Fatalf("instrument/status %s = %q, want %q", opsec.HeaderOpsecOperation, got, opsec.OperationJavaCodeExecRead)
	}

	// 2b. instrument bootstrap & jpms_open -> 200 with OPSEC java.code_exec.instrument
	for _, body := range []string{
		`{"action":"bootstrap","channel":"auto"}`,
		`{"action":"jpms_open","module":"java.base","package":"java.lang"}`,
	} {
		rec := send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/instrument", body)
		if rec.Code != http.StatusOK {
			t.Fatalf("instrument %s status=%d: %s", body, rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get(opsec.HeaderOpsecOperation); got != opsec.OperationJavaCodeExecInstrument {
			t.Fatalf("instrument %s = %q, want %q", opsec.HeaderOpsecOperation, got, opsec.OperationJavaCodeExecInstrument)
		}
	}

	// 2c. secrets -> 200 with OPSEC java.code_exec.secrets_read and full plaintext visibility
	secRec := send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/secrets", `{}`)
	if secRec.Code != http.StatusOK {
		t.Fatalf("secrets status=%d: %s", secRec.Code, secRec.Body.String())
	}
	if got := secRec.Header().Get(opsec.HeaderOpsecOperation); got != opsec.OperationJavaCodeExecSecretsRead {
		t.Fatalf("secrets %s = %q, want %q", opsec.HeaderOpsecOperation, got, opsec.OperationJavaCodeExecSecretsRead)
	}
	secBody := secRec.Body.String()
	for _, secret := range []string{"NacosPlainSecretPass99!", "AliyunSKPlainValueXYZ!", "RedisPlainPassword!"} {
		if !strings.Contains(secBody, secret) {
			t.Fatalf("secrets response omitted plaintext credential %q: %s", secret, secBody)
		}
	}

	// 2d. redis/read rejects write command with 403 read_only_violation BEFORE hitting remote target & without OPSEC header.
	mu.Lock()
	callsBefore := len(recordedCalls)
	mu.Unlock()
	roDeny := send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/redis/read", `{"command":"SET","args":["k","v"]}`)
	if roDeny.Code != http.StatusForbidden {
		t.Fatalf("redis/read write command status=%d, want 403 (body=%s)", roDeny.Code, roDeny.Body.String())
	}
	if errBody := decodeAPIError(t, roDeny); errBody.ErrorCode != "read_only_violation" {
		t.Fatalf("redis/read write command error_code=%q, want read_only_violation", errBody.ErrorCode)
	}
	if got := roDeny.Header().Get(opsec.HeaderOpsec); got != "" {
		t.Fatalf("403 pre-execution rejection must not emit OPSEC header, got %q", got)
	}
	mu.Lock()
	callsAfter := len(recordedCalls)
	mu.Unlock()
	if callsAfter != callsBefore {
		t.Fatalf("rejected redis/read sent remote RPC call")
	}

	// 2e. redis/read allows INFO -> 200 with OPSEC java.code_exec.redis_read & plaintext reply
	roOK := send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/redis/read", `{"redis_handle_id":"redis_1","command":"INFO"}`)
	if roOK.Code != http.StatusOK {
		t.Fatalf("redis/read INFO status=%d: %s", roOK.Code, roOK.Body.String())
	}
	if got := roOK.Header().Get(opsec.HeaderOpsecOperation); got != opsec.OperationJavaCodeExecRedisRead {
		t.Fatalf("redis/read %s = %q, want %q", opsec.HeaderOpsecOperation, got, opsec.OperationJavaCodeExecRedisRead)
	}
	if !strings.Contains(roOK.Body.String(), "RedisPlainPassword!") {
		t.Fatalf("redis/read omitted plaintext reply: %s", roOK.Body.String())
	}

	// 2f. redis/exec executes SET -> 200 with OPSEC java.code_exec.redis_exec
	rwOK := send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/redis/exec", `{"command":"SET","args":["k","v"]}`)
	if rwOK.Code != http.StatusOK {
		t.Fatalf("redis/exec SET status=%d: %s", rwOK.Code, rwOK.Body.String())
	}
	if got := rwOK.Header().Get(opsec.HeaderOpsecOperation); got != opsec.OperationJavaCodeExecRedisExec {
		t.Fatalf("redis/exec %s = %q, want %q", opsec.HeaderOpsecOperation, got, opsec.OperationJavaCodeExecRedisExec)
	}

	// 2g. History is append-only (no DELETE route) and records instrument + secrets panels.
	delHist := send(http.MethodDelete, "/api/sites/"+siteID+"/java-exec/history", "")
	if delHist.Code != http.StatusNotFound && delHist.Code != http.StatusMethodNotAllowed {
		t.Fatalf("DELETE java-exec/history status=%d, want 404 or 405", delHist.Code)
	}
	for _, panel := range []string{"instrument", "secrets"} {
		hist := send(http.MethodGet, "/api/sites/"+siteID+"/java-exec/history?panel="+panel, "")
		if hist.Code != http.StatusOK {
			t.Fatalf("GET history panel=%s status=%d: %s", panel, hist.Code, hist.Body.String())
		}
		var out struct {
			Entries []any `json:"entries"`
		}
		_ = json.Unmarshal(hist.Body.Bytes(), &out)
		if len(out.Entries) == 0 {
			t.Fatalf("expected >= 1 history entry for panel=%s", panel)
		}
	}
}

func TestPhase2WebAPIJavaInspectorAndSnippetAutoStub(t *testing.T) {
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

	javaRec := send(http.MethodPost, "/api/sites", `{"name":"p2-insp-java","runtime":"java"}`)
	if javaRec.Code != http.StatusCreated {
		t.Fatalf("create java site status=%d: %s", javaRec.Code, javaRec.Body.String())
	}
	var javaCreated struct {
		Site struct {
			ID     string `json:"id"`
			PSKHex string `json:"psk_hex"`
		} `json:"site"`
	}
	_ = json.Unmarshal(javaRec.Body.Bytes(), &javaCreated)
	siteID := javaCreated.Site.ID
	psk := decodeHexPSK(t, javaCreated.Site.PSKHex)

	// Compile a real tiny .class if javac is available, otherwise synthesize minimal valid bytes for chunking.
	memClassBytes := []byte{0xCA, 0xFE, 0xBA, 0xBE, 0x00, 0x00, 0x00, 0x34, 0x00, 0x01, 0x00, 0x00}
	diskClassBytes := []byte{0xCA, 0xFE, 0xBA, 0xBE, 0x00, 0x00, 0x00, 0x34, 0x00, 0x02, 0x00, 0x00}
	memSum := sha256.Sum256(memClassBytes)
	diskSum := sha256.Sum256(diskClassBytes)
	memSHA := hex.EncodeToString(memSum[:])
	diskSHA := hex.EncodeToString(diskSum[:])

	var seenBytecodeSources []string
	var stubMetaRequested bool

	nnepSrv, _ := sessiontest.NewServer(t, psk, func(_ context.Context, req map[string]any) map[string]any {
		pid := ntlv.ScalarString(req["plugin_id"])
		args, _ := req["args"].(map[string]any)
		if pid != assets.PluginIDJavaCodeExecHost {
			return map[string]any{"status": "error", "error_code": "unexpected_plugin"}
		}
		if ntlv.ScalarString(args["action"]) != "layer_exec" {
			return map[string]any{
				"status": "ok", "runtime": "java", "cache_mode": "cached",
				"data": map[string]any{"ok": "1", "host_id": "host-insp-1"},
			}
		}
		layerID := ntlv.ScalarString(args["layer_id"])
		layerArgs, _ := args["layer_args"].(map[string]any)
		if layerID == assets.PluginIDJavaInspector+".classes" {
			act := ntlv.ScalarString(layerArgs["action"])
			switch act {
			case "bytecode":
				bs := ntlv.ScalarString(layerArgs["bytecode_source"])
				seenBytecodeSources = append(seenBytecodeSources, bs)
				payload := diskClassBytes
				sha := diskSHA
				eff := "disk"
				if bs == "memory" {
					payload = memClassBytes
					sha = memSHA
					eff = "memory"
				}
				return map[string]any{
					"status": "ok", "runtime": "java", "cache_mode": "cached",
					"data": map[string]any{
						"ok":               "1",
						"class_name":       "com.example.DemoService",
						"loader_id":        "app@1",
						"bytecode_source":  bs,
						"effective_source": eff,
						"memory_engine":    "instrumentation",
						"bytes":            payload,
						"size":             "12",
						"total_size":       "12",
						"offset":           "0",
						"chunk_len":        "12",
						"has_more":         "0",
						"sha256":           sha,
					},
				}
			case "tamper_check":
				metaJSON, _ := json.Marshal(map[string]any{
					"class_name":       "com.example.DemoService",
					"loader_id":        "app@1",
					"memory_available": true,
					"disk_available":   true,
					"memory_sha256":    memSHA,
					"disk_sha256":      diskSHA,
					"memory_bytes_len": len(memClassBytes),
					"disk_bytes_len":   len(diskClassBytes),
					"tampered":         true,
				})
				return map[string]any{
					"status": "ok", "runtime": "java", "cache_mode": "cached",
					"data": map[string]any{"ok": "1", "z": "0", "d": metaJSON},
				}
			case "stub_metadata":
				stubMetaRequested = true
				stubJSON, _ := json.Marshal(map[string]any{
					"classes": []map[string]any{
						{
							"class_name": "com.acme.MissingDep",
							"modifiers":  1,
							"super_name": "java.lang.Object",
							"interfaces": []string{},
							"fields":     []any{},
							"constructors": []map[string]any{
								{"modifiers": 1, "descriptor": "()V"},
							},
							"methods": []map[string]any{
								{
									"name":       "greet",
									"modifiers":  1,
									"descriptor": "()Ljava/lang/String;",
								},
							},
						},
					},
				})
				return map[string]any{
					"status": "ok", "runtime": "java", "cache_mode": "cached",
					"data": map[string]any{"ok": "1", "z": "0", "d": stubJSON},
				}
			case "search":
				searchJSON, _ := json.Marshal(map[string]any{"classes": []any{}})
				return map[string]any{
					"status": "ok", "runtime": "java", "cache_mode": "cached",
					"data": map[string]any{"ok": "1", "z": "0", "d": searchJSON},
				}
			}
		}
		return map[string]any{"status": "error", "error_code": "unexpected_layer"}
	})

	if upd := send(http.MethodPatch, "/api/sites/"+siteID, `{"endpoint":"`+nnepSrv.URL+`"}`); upd.Code != http.StatusOK {
		t.Fatalf("update site endpoint status=%d: %s", upd.Code, upd.Body.String())
	}

	// 1. java-inspector/classes bytecode with bytecode_source=memory
	bcRec := send(http.MethodPost, "/api/sites/"+siteID+"/java-inspector/classes",
		`{"action":"bytecode","class_name":"com.example.DemoService","bytecode_source":"memory"}`)
	if bcRec.Code != http.StatusOK {
		t.Fatalf("classes bytecode status=%d: %s", bcRec.Code, bcRec.Body.String())
	}
	if !strings.Contains(bcRec.Body.String(), `"effective_source":"memory"`) {
		t.Fatalf("classes bytecode missing effective_source=memory: %s", bcRec.Body.String())
	}

	// 2. java-inspector/classes tamper_check
	tcRec := send(http.MethodPost, "/api/sites/"+siteID+"/java-inspector/classes",
		`{"action":"tamper_check","class_name":"com.example.DemoService"}`)
	if tcRec.Code != http.StatusOK {
		t.Fatalf("classes tamper_check status=%d: %s", tcRec.Code, tcRec.Body.String())
	}
	if !strings.Contains(tcRec.Body.String(), `"tampered":true`) || !strings.Contains(tcRec.Body.String(), memSHA) || !strings.Contains(tcRec.Body.String(), diskSHA) {
		t.Fatalf("classes tamper_check missing expected metadata: %s", tcRec.Body.String())
	}
	if len(seenBytecodeSources) < 3 {
		t.Fatalf("expected bytecode_source probes for bytecode + tamper_check memory/disk, got %v", seenBytecodeSources)
	}

	// 3. java-inspector/classes stub_metadata
	smRec := send(http.MethodPost, "/api/sites/"+siteID+"/java-inspector/classes",
		`{"action":"stub_metadata","class_name":"com.acme.MissingDep"}`)
	if smRec.Code != http.StatusOK {
		t.Fatalf("classes stub_metadata status=%d: %s", smRec.Code, smRec.Body.String())
	}
	if !strings.Contains(smRec.Body.String(), "com.acme.MissingDep") || !stubMetaRequested {
		t.Fatalf("classes stub_metadata missing com.acme.MissingDep: %s", smRec.Body.String())
	}

	// 4. snippet/compile auto_stub end-to-end when javagen-cli.jar is built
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
		t.Skip("javagen-cli.jar not present; skipping WebAPI snippet auto_stub compile check")
	}
	t.Setenv("NOONE_JAVAGEN_DIR", javagenDir)
	if p, err := exec.LookPath("javac"); err == nil {
		if resolved, rerr := filepath.EvalSymlinks(p); rerr == nil {
			p = resolved
		}
		t.Setenv("JAVA_HOME", filepath.Dir(filepath.Dir(p)))
	}

	noStubRec := send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/snippet/compile",
		`{"template":"body","imports":["com.acme.MissingDep"],"body":"return new MissingDep().greet();","auto_stub":false}`)
	if noStubRec.Code != http.StatusOK {
		t.Fatalf("snippet compile auto_stub=false status=%d: %s", noStubRec.Code, noStubRec.Body.String())
	}
	if !strings.Contains(noStubRec.Body.String(), `"unresolved_types"`) || !strings.Contains(noStubRec.Body.String(), "MissingDep") {
		t.Fatalf("snippet compile auto_stub=false expected unresolved_types with MissingDep, got: %s", noStubRec.Body.String())
	}

	stubRec := send(http.MethodPost, "/api/sites/"+siteID+"/java-exec/snippet/compile",
		`{"template":"body","imports":["com.acme.MissingDep"],"body":"return new MissingDep().greet();","auto_stub":true}`)
	if stubRec.Code != http.StatusOK {
		t.Fatalf("snippet compile auto_stub=true status=%d: %s", stubRec.Code, stubRec.Body.String())
	}
	if !strings.Contains(stubRec.Body.String(), `"status":"ok"`) || !strings.Contains(stubRec.Body.String(), `"generated_stub_classes":["com.acme.MissingDep"]`) {
		t.Fatalf("snippet compile auto_stub=true expected ok with generated_stub_classes, got: %s", stubRec.Body.String())
	}
}
