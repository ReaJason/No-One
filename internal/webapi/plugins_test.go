package webapi_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"noone/internal/app"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/comm/sessiontest"
	"noone/internal/javaclass"
)

func generateTestPSK(t *testing.T) []byte {
	t.Helper()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	return b
}

func newSiteWithLocalNNEPServer(
	t *testing.T,
	svc *app.Service,
	handler func(keys envelope.DerivedKeys, hdr envelope.Header, req map[string][]byte) (map[string][]byte, error),
) (string, string) {
	t.Helper()
	psk := generateTestPSK(t)
	ts, _ := sessiontest.NewServer(t, psk, func(_ context.Context, request map[string]any) map[string]any {
		req := make(map[string][]byte, len(request))
		for key, value := range request {
			req[key] = []byte(ntlv.ScalarString(value))
		}
		if payload, ok := request["payload"].([]byte); ok {
			req["payload"] = payload
		}
		if args, ok := request["args"].(map[string]any); ok {
			legacyArgs := make(map[string][]byte, len(args))
			for key, value := range args {
				legacyArgs[key] = []byte(ntlv.ScalarString(value))
			}
			req["args"], _ = ntlv.EncodeLegacyMap(legacyArgs)
		}
		respKV, err := handler(envelope.DerivedKeys{}, envelope.Header{}, req)
		if err != nil {
			return map[string]any{"status": "error", "error": err.Error()}
		}
		resp := ntlv.LegacyArgs(respKV)
		if result, ok := respKV["result"]; ok {
			if kv, decodeErr := ntlv.DecodeLegacyMap(result); decodeErr == nil {
				resp["data"] = ntlv.LegacyArgs(kv)
			}
		}
		return resp
	})

	site, err := svc.CreateSite(context.Background(), app.CreateSiteInput{
		Name:     "Local-NNEP-Site",
		Runtime:  "nodejs",
		Endpoint: ts.URL,
		PSKHex:   hex.EncodeToString(psk),
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	return site.ID, ts.URL
}

func TestPluginAPILifecycleAndArchivedGuard(t *testing.T) {
	srv, svc, token := newTestServer(t)
	h := srv.Handler()

	var mu sync.Mutex
	type stagedPlugin struct {
		ver  string
		size int
		hits int
		sha  string
	}
	staged := map[string]*stagedPlugin{}

	siteID, _ := newSiteWithLocalNNEPServer(t, svc, func(_ envelope.DerivedKeys, _ envelope.Header, req map[string][]byte) (map[string][]byte, error) {
		mu.Lock()
		defer mu.Unlock()
		switch string(req["op"]) {
		case session.OpPluginLoad:
			id := string(req["plugin_id"])
			ver := string(req["plugin_ver"])
			payload := req["payload"]
			sum := sha256.Sum256(payload)
			staged[id] = &stagedPlugin{
				ver:  ver,
				size: len(payload),
				hits: 0,
				sha:  hex.EncodeToString(sum[:]),
			}
			return map[string][]byte{
				"status":     []byte("ok"),
				"runtime":    []byte("node"),
				"cache_mode": []byte(session.CacheModeVMContext),
			}, nil
		case session.OpPluginList:
			var lines []string
			totalBytes := 0
			for id, p := range staged {
				totalBytes += p.size
				lines = append(lines, fmt.Sprintf("%s\t%s\t%d\t%d\t%s", id, p.ver, p.size, p.hits, p.sha))
			}
			return map[string][]byte{
				"status":            []byte("ok"),
				"runtime":           []byte("node"),
				"cache_mode":        []byte(session.CacheModeVMContext),
				"cache_count":       []byte(fmt.Sprintf("%d", len(staged))),
				"cache_cap":         []byte("16"),
				"cache_bytes":       []byte(fmt.Sprintf("%d", totalBytes)),
				"cache_max_bytes":   []byte("1048576"),
				"max_payload_bytes": []byte("262144"),
				"plugins":           []byte(strings.Join(lines, "\n")),
			}, nil
		case session.OpPluginExec:
			id := string(req["plugin_id"])
			if len(req["payload"]) == 0 {
				if cacheFlag, ok := req["cache"]; ok && (string(cacheFlag) == "false" || string(cacheFlag) == "0") {
					return map[string][]byte{
						"status":       []byte("error"),
						"error_code":   []byte(session.ErrCodePluginNotStaged),
						"error_detail": []byte("cached exec must not send cache=false"),
						"runtime":      []byte("node"),
						"cache_mode":   []byte(session.CacheModeVMContext),
					}, nil
				}
			}
			p, ok := staged[id]
			if !ok {
				return map[string][]byte{
					"status":     []byte("error"),
					"error":      []byte(session.ErrCodePluginNotFound),
					"runtime":    []byte("node"),
					"cache_mode": []byte(session.CacheModeVMContext),
				}, nil
			}
			p.hits++
			args, _ := ntlv.DecodeLegacyMap(req["args"])
			resBytes, _ := ntlv.EncodeLegacyMap(map[string][]byte{
				"ok":   []byte("1"),
				"echo": args["msg"],
			})
			return map[string][]byte{
				"status":      []byte("ok"),
				"runtime":     []byte("node"),
				"cache_mode":  []byte(session.CacheModeVMContext),
				"cache_hit":   []byte("1"),
				"duration_ms": []byte("7"),
				"result":      resBytes,
			}, nil
		case session.OpPluginUnload:
			id := string(req["plugin_id"])
			if id == "*" {
				staged = map[string]*stagedPlugin{}
			} else {
				delete(staged, id)
			}
			return map[string][]byte{
				"status":     []byte("ok"),
				"runtime":    []byte("node"),
				"cache_mode": []byte(session.CacheModeVMContext),
			}, nil
		default:
			return map[string][]byte{"status": []byte("error"), "error": []byte("unknown_op")}, nil
		}
	})

	doReq := func(method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
		req := httptest.NewRequest(method, "http://127.0.0.1:18760"+path, rdr)
		req.Header.Set("X-NoOne-Token", token)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 1. Load custom plugin
	loadRec := doReq(http.MethodPost, "/api/sites/"+siteID+"/plugins/load", map[string]any{
		"plugin_id":      "custom.echo",
		"plugin_ver":     "1.0.0",
		"payload_base64": base64.StdEncoding.EncodeToString([]byte("module.exports = () => {};")),
	})
	if loadRec.Code != http.StatusOK {
		t.Fatalf("POST /plugins/load = %d body=%s", loadRec.Code, loadRec.Body.String())
	}

	// 2. List plugins -> contains custom.echo
	listRec := doReq(http.MethodGet, "/api/sites/"+siteID+"/plugins", nil)
	if listRec.Code != http.StatusOK || !strings.Contains(listRec.Body.String(), "custom.echo") {
		t.Fatalf("GET /plugins = %d body=%s", listRec.Code, listRec.Body.String())
	}

	// 3. Exec loaded plugin
	execRec := doReq(http.MethodPost, "/api/sites/"+siteID+"/plugins/exec", map[string]any{
		"plugin_id":  "custom.echo",
		"plugin_ver": "1.0.0",
		"args":       map[string]string{"msg": "ping-plugin"},
	})
	if execRec.Code != http.StatusOK || !strings.Contains(execRec.Body.String(), "ping-plugin") || !strings.Contains(execRec.Body.String(), `"cache_hit":true`) {
		t.Fatalf("POST /plugins/exec = %d body=%s", execRec.Code, execRec.Body.String())
	}

	// 4. Unload plugin and verify subsequent exec fails
	unloadRec := doReq(http.MethodPost, "/api/sites/"+siteID+"/plugins/unload", map[string]any{
		"plugin_id": "custom.echo",
	})
	if unloadRec.Code != http.StatusOK {
		t.Fatalf("POST /plugins/unload = %d body=%s", unloadRec.Code, unloadRec.Body.String())
	}
	missingExecRec := doReq(http.MethodPost, "/api/sites/"+siteID+"/plugins/exec", map[string]any{
		"plugin_id":  "custom.echo",
		"plugin_ver": "1.0.0",
	})
	if missingExecRec.Code != http.StatusBadGateway {
		t.Fatalf("exec unloaded plugin = %d, want 502 (body=%s)", missingExecRec.Code, missingExecRec.Body.String())
	}

	// 5. Archived site blocks all plugin endpoints with 409 site_archived
	if _, err := svc.ArchiveSite(context.Background(), siteID); err != nil {
		t.Fatalf("ArchiveSite: %v", err)
	}
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/sites/" + siteID + "/plugins", nil},
		{http.MethodPost, "/api/sites/" + siteID + "/plugins/load", map[string]any{"plugin_id": "x", "payload_base64": "YWJj"}},
		{http.MethodPost, "/api/sites/" + siteID + "/plugins/exec", map[string]any{"plugin_id": "x"}},
		{http.MethodPost, "/api/sites/" + siteID + "/plugins/unload", map[string]any{"plugin_id": "x"}},
	} {
		rec := doReq(tc.method, tc.path, tc.body)
		if rec.Code != http.StatusConflict {
			t.Errorf("%s %s on archived site = %d, want 409 (body=%s)", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}

func TestJavaBuiltinPluginPayloadsUseRandomPluginClassNames(t *testing.T) {
	srv, svc, token := newTestServer(t)
	h := srv.Handler()

	var mu sync.Mutex
	var receivedClasses []string
	var receivedSHAs []string

	psk := generateTestPSK(t)

	ts, _ := sessiontest.NewServer(t, psk, func(_ context.Context, req map[string]any) map[string]any {
		switch ntlv.ScalarString(req["op"]) {
		case session.OpPluginLoad:
			payload, _ := req["payload"].([]byte)
			clsName, err := javaclass.ReadClassName(payload)
			if err != nil {
				return map[string]any{"status": "error", "error": err.Error()}
			}
			sum := sha256.Sum256(payload)
			mu.Lock()
			receivedClasses = append(receivedClasses, clsName)
			receivedSHAs = append(receivedSHAs, hex.EncodeToString(sum[:]))
			mu.Unlock()
			return map[string]any{
				"status": "ok", "runtime": "java 17",
				"plugin_id": req["plugin_id"], "plugin_ver": req["plugin_ver"],
				"already_loaded": false,
			}
		case session.OpPluginUnload:
			return map[string]any{"status": "ok", "runtime": "java 17", "unloaded": int32(1)}
		default:
			return map[string]any{"status": "error", "error": "unknown_op"}
		}
	})

	site, err := svc.CreateSite(context.Background(), app.CreateSiteInput{
		Name:     "Java-Plugin-Random-Site",
		Runtime:  "java",
		Endpoint: ts.URL,
		PSKHex:   hex.EncodeToString(psk),
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	doReq := func(method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		b, _ := json.Marshal(body)
		req := httptest.NewRequest(method, "http://127.0.0.1:18760"+path, bytes.NewReader(b))
		req.Header.Set("X-NoOne-Token", token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 1. Load fs.manager twice before unload -> same randomized plugin class reused for session idempotency
	for i := range 2 {
		rec := doReq(http.MethodPost, "/api/sites/"+site.ID+"/plugins/load", map[string]any{"builtin_id": "fs.manager"})
		if rec.Code != http.StatusOK {
			t.Fatalf("load #%d = %d body=%s", i+1, rec.Code, rec.Body.String())
		}
	}

	// 2. Unload fs.manager, then load again -> fresh randomized plugin class sampled
	unloadRec := doReq(http.MethodPost, "/api/sites/"+site.ID+"/plugins/unload", map[string]any{"plugin_id": "fs.manager"})
	if unloadRec.Code != http.StatusOK {
		t.Fatalf("unload = %d body=%s", unloadRec.Code, unloadRec.Body.String())
	}
	reloadRec := doReq(http.MethodPost, "/api/sites/"+site.ID+"/plugins/load", map[string]any{"builtin_id": "fs.manager"})
	if reloadRec.Code != http.StatusOK {
		t.Fatalf("reload = %d body=%s", reloadRec.Code, reloadRec.Body.String())
	}

	// 3. Load diag.sys_info, cmd.exec, net.port_scan, sys.proc_net, and net.http_repeater -> also randomized *Plugin FQCNs
	for _, bid := range []string{"diag.sys_info", "cmd.exec", "net.port_scan", "sys.proc_net", "net.http_repeater"} {
		rec := doReq(http.MethodPost, "/api/sites/"+site.ID+"/plugins/load", map[string]any{"builtin_id": bid})
		if rec.Code != http.StatusOK {
			t.Fatalf("load %s = %d body=%s", bid, rec.Code, rec.Body.String())
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if len(receivedClasses) != 8 {
		t.Fatalf("received %d plugin loads, want 8", len(receivedClasses))
	}
	for i, cls := range receivedClasses {
		if !strings.HasSuffix(cls, "Plugin") || !strings.Contains(cls, ".") {
			t.Fatalf("load[%d] class = %q, want randomized *Plugin FQCN", i, cls)
		}
		if cls == "FsManagerPlugin" || cls == "DiagSysInfoPlugin" || cls == "CmdExecPlugin" || cls == "PortScanPlugin" || cls == "ProcNetPlugin" || cls == "HttpRepeaterPlugin" {
			t.Fatalf("load[%d] retained fixed class name %q", i, cls)
		}
	}
	if receivedClasses[0] != receivedClasses[1] || receivedSHAs[0] != receivedSHAs[1] {
		t.Fatalf("expected session reuse before unload: got %q/%q vs %q/%q", receivedClasses[0], receivedSHAs[0], receivedClasses[1], receivedSHAs[1])
	}
	if receivedClasses[2] == receivedClasses[0] {
		t.Fatalf("expected fresh random plugin class after unload, got duplicate %q", receivedClasses[2])
	}
}

func TestBuiltinPluginVariantSelectionAcrossRuntimes(t *testing.T) {
	srv, svc, token := newTestServer(t)
	h := srv.Handler()

	doReq := func(method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
		req := httptest.NewRequest(method, "http://127.0.0.1:18760"+path, rdr)
		req.Header.Set("X-NoOne-Token", token)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	type variantExpectation struct {
		pluginID      string
		wantVariant   string
		wantJavaMajor uint16
	}
	cases := []struct {
		name         string
		siteRuntime  string
		caps         handshake.EndpointCapabilities
		expectations []variantExpectation
	}{
		{
			name:        "java17_linux_selects_jdk11_variants",
			siteRuntime: "java",
			caps: handshake.EndpointCapabilities{
				Status:         "ok",
				BootInstanceID: "java17-linux",
				Runtime:        handshake.RuntimeInfo{Language: "java", Version: "17.0.10", OS: "Linux", PathSep: "/"},
				Capabilities:   handshake.Capabilities{MemoryResident: true, LocalCacheStore: "classloader_lru"},
			},
			expectations: []variantExpectation{
				{pluginID: "diag.sys_info", wantVariant: "java5-universal", wantJavaMajor: 49},
				{pluginID: "fs.manager", wantVariant: "java8-unix", wantJavaMajor: 52},
				{pluginID: "cmd.exec", wantVariant: "java11-unix", wantJavaMajor: 55},
				{pluginID: "net.port_scan", wantVariant: "java5-universal", wantJavaMajor: 49},
				{pluginID: "sys.proc_net", wantVariant: "java11-linux", wantJavaMajor: 55},
				{pluginID: "net.http_repeater", wantVariant: "java8-universal", wantJavaMajor: 52},
			},
		},
		{
			name:        "java6_windows_falls_back_to_java5_universal",
			siteRuntime: "java",
			caps: handshake.EndpointCapabilities{
				Status:         "ok",
				BootInstanceID: "java6-win",
				Runtime:        handshake.RuntimeInfo{Language: "java", Version: "1.6.0_45", OS: "Windows Server 2008", PathSep: `\`},
				Capabilities:   handshake.Capabilities{MemoryResident: true, LocalCacheStore: "classloader_lru"},
			},
			expectations: []variantExpectation{
				{pluginID: "fs.manager", wantVariant: "java5-universal", wantJavaMajor: 49},
				{pluginID: "cmd.exec", wantVariant: "java5-universal", wantJavaMajor: 49},
			},
		},
		{
			name:        "dotnet8_windows_selects_net8_variants",
			siteRuntime: "dotnet",
			caps: handshake.EndpointCapabilities{
				Status:         "ok",
				BootInstanceID: "net8-win",
				Runtime:        handshake.RuntimeInfo{Language: "dotnet", Version: "8.0.11", OS: "Microsoft Windows NT 10.0.20348.0", PathSep: `\`},
				Capabilities:   handshake.Capabilities{MemoryResident: true, LocalCacheStore: "collectible_alc"},
			},
			expectations: []variantExpectation{
				{pluginID: "diag.sys_info", wantVariant: "net35-universal"},
				{pluginID: "fs.manager", wantVariant: "net8-windows"},
				{pluginID: "cmd.exec", wantVariant: "net8-windows"},
				{pluginID: "net.port_scan", wantVariant: "net8-universal"},
				{pluginID: "sys.proc_net", wantVariant: "net8-windows"},
				{pluginID: "net.http_repeater", wantVariant: "net8-universal"},
			},
		},
		{
			name:        "php82_linux_selects_php80_variants",
			siteRuntime: "php",
			caps: handshake.EndpointCapabilities{
				Status:         "ok",
				BootInstanceID: "php82-linux",
				Runtime:        handshake.RuntimeInfo{Language: "php", Version: "8.2.18", OS: "Linux", PathSep: "/"},
				Capabilities:   handshake.Capabilities{MemoryResident: true, LocalCacheStore: "process_mem"},
			},
			expectations: []variantExpectation{
				{pluginID: "diag.sys_info", wantVariant: "php53-universal"},
				{pluginID: "fs.manager", wantVariant: "php80-unix"},
				{pluginID: "cmd.exec", wantVariant: "php80-unix"},
				{pluginID: "net.port_scan", wantVariant: "php53-universal"},
				{pluginID: "sys.proc_net", wantVariant: "php80-linux"},
				{pluginID: "net.http_repeater", wantVariant: "php53-universal"},
			},
		},
		{
			name:        "node20_linux_selects_node20_variants",
			siteRuntime: "nodejs",
			caps: handshake.EndpointCapabilities{
				Status:         "ok",
				BootInstanceID: "node20-linux",
				Runtime:        handshake.RuntimeInfo{Language: "nodejs", Version: "v20.12.2", OS: "linux", PathSep: "/"},
				Capabilities:   handshake.Capabilities{MemoryResident: true, LocalCacheStore: handshake.CacheVMContext},
			},
			expectations: []variantExpectation{
				{pluginID: "diag.sys_info", wantVariant: "node16-universal"},
				{pluginID: "fs.manager", wantVariant: "node20-unix"},
				{pluginID: "cmd.exec", wantVariant: "node20-unix"},
				{pluginID: "net.port_scan", wantVariant: "node16-universal"},
				{pluginID: "sys.proc_net", wantVariant: "node20-linux"},
				{pluginID: "net.http_repeater", wantVariant: "node16-universal"},
			},
		},
		{
			name:        "asp_jscript58_selects_jscript58_windows_variants",
			siteRuntime: "asp",
			caps: handshake.EndpointCapabilities{
				Status:         "ok",
				BootInstanceID: "asp-iis10",
				Runtime:        handshake.RuntimeInfo{Language: "asp", Version: "5.8.16384", OS: "Windows_NT", PathSep: `\`},
				Capabilities:   handshake.Capabilities{MemoryResident: true, LocalCacheStore: "process_mem"},
			},
			expectations: []variantExpectation{
				{pluginID: "diag.sys_info", wantVariant: "asp-universal"},
				{pluginID: "net.port_scan", wantVariant: "jscript58-windows"},
				{pluginID: "sys.proc_net", wantVariant: "jscript58-windows"},
				{pluginID: "net.http_repeater", wantVariant: "asp-universal"},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			psk := generateTestPSK(t)
			baseID, err := envelope.DefaultSiteBaseID(psk)
			if err != nil {
				t.Fatalf("DefaultSiteBaseID: %v", err)
			}
			keys, err := envelope.DeriveKeys(psk, baseID)
			if err != nil {
				t.Fatalf("DeriveKeys: %v", err)
			}
			endpointID := envelope.MakeEndpointID(baseID, [envelope.WorkerSubIDSize]byte{0, 0, 0, 1})
			replay := envelope.NewReplayCache()

			var mu sync.Mutex
			loadedPayloads := make(map[string][]byte)

			capsCopy := tc.caps
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, rerr := io.ReadAll(r.Body)
				if rerr != nil {
					http.Error(w, rerr.Error(), http.StatusBadRequest)
					return
				}
				header, plain, uerr := envelope.UnpackFrame(keys, raw, envelope.UnpackOptions{
					NowUnix:     uint32(time.Now().Unix()),
					ReplayCache: replay,
				})
				if uerr != nil {
					http.Error(w, uerr.Error(), http.StatusBadRequest)
					return
				}
				var respPlain []byte
				if header.Mode == envelope.ModeHandshake {
					respPlain, err = handshake.EncodeResponse(&capsCopy)
				} else {
					var reqMap map[string]any
					reqMap, err = ntlv.DecodeMap(plain)
					if err == nil {
						switch ntlv.ScalarString(reqMap["op"]) {
						case session.OpPluginList:
							respPlain, err = ntlv.EncodeMap(map[string]any{
								"status":            "ok",
								"runtime":           capsCopy.Runtime.Language,
								"cache_mode":        capsCopy.Capabilities.LocalCacheStore,
								"cache_count":       int64(0),
								"cache_cap":         int64(16),
								"cache_bytes":       int64(0),
								"cache_max_bytes":   int64(1048576),
								"max_payload_bytes": int64(262144),
								"plugins":           "",
							})
						case session.OpPluginLoad:
							pid := ntlv.ScalarString(reqMap["plugin_id"])
							pver := ntlv.ScalarString(reqMap["plugin_ver"])
							payload, _ := reqMap["payload"].([]byte)
							mu.Lock()
							loadedPayloads[pid] = append([]byte(nil), payload...)
							mu.Unlock()
							respPlain, err = ntlv.EncodeMap(map[string]any{
								"status":         "ok",
								"runtime":        capsCopy.Runtime.Language,
								"plugin_id":      pid,
								"plugin_ver":     pver,
								"already_loaded": false,
							})
						default:
							respPlain, err = ntlv.EncodeMap(map[string]any{"status": "error", "error": "unknown_op"})
						}
					}
				}
				if err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}
				nonce, nerr := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
				if nerr != nil {
					http.Error(w, nerr.Error(), http.StatusInternalServerError)
					return
				}
				wire, perr := envelope.PackFrame(keys, envelope.Header{
					Mode:       header.Mode,
					Flags:      envelope.FlagResponse,
					EndpointID: endpointID,
					Nonce:      nonce,
					TraceID:    header.TraceID,
				}, respPlain)
				if perr != nil {
					http.Error(w, perr.Error(), http.StatusInternalServerError)
					return
				}
				w.Header().Set("Content-Type", "application/octet-stream")
				_, _ = w.Write(wire)
			}))
			t.Cleanup(ts.Close)

			site, err := svc.CreateSite(context.Background(), app.CreateSiteInput{
				Name:     "Variant-" + tc.name,
				Runtime:  tc.siteRuntime,
				Endpoint: ts.URL,
				PSKHex:   hex.EncodeToString(psk),
			})
			if err != nil {
				t.Fatalf("CreateSite: %v", err)
			}

			listRec := doReq(http.MethodGet, "/api/sites/"+site.ID+"/plugins", nil)
			if listRec.Code != http.StatusOK {
				t.Fatalf("GET /plugins = %d body=%s", listRec.Code, listRec.Body.String())
			}
			var listResp app.SitePluginsResponse
			if err := json.Unmarshal(listRec.Body.Bytes(), &listResp); err != nil {
				t.Fatalf("decode SitePluginsResponse: %v", err)
			}
			builtinByID := make(map[string]app.BuiltinPluginDescriptor, len(listResp.Builtins))
			for _, b := range listResp.Builtins {
				builtinByID[b.PluginID] = b
			}

			for _, exp := range tc.expectations {
				desc, ok := builtinByID[exp.pluginID]
				if !ok || !desc.Supported {
					t.Fatalf("plugin %s missing or unsupported in builtins: %+v", exp.pluginID, desc)
				}
				if desc.Variant != exp.wantVariant {
					t.Fatalf("plugin %s variant = %q, want %q", exp.pluginID, desc.Variant, exp.wantVariant)
				}
				if desc.SizeBytes <= 0 {
					t.Fatalf("plugin %s reported non-positive size %d", exp.pluginID, desc.SizeBytes)
				}

				loadRec := doReq(http.MethodPost, "/api/sites/"+site.ID+"/plugins/load", map[string]any{"builtin_id": exp.pluginID})
				if loadRec.Code != http.StatusOK {
					t.Fatalf("load %s = %d body=%s", exp.pluginID, loadRec.Code, loadRec.Body.String())
				}

				mu.Lock()
				raw := loadedPayloads[exp.pluginID]
				mu.Unlock()
				if len(raw) == 0 {
					t.Fatalf("plugin %s load delivered empty payload", exp.pluginID)
				}
				if exp.wantJavaMajor > 0 {
					if len(raw) < 8 || binary.BigEndian.Uint32(raw[:4]) != 0xCAFEBABE {
						t.Fatalf("plugin %s payload is not a valid Java ClassFile", exp.pluginID)
					}
					gotMajor := binary.BigEndian.Uint16(raw[6:8])
					if gotMajor != exp.wantJavaMajor {
						t.Fatalf("plugin %s Java bytecode major = %d, want %d", exp.pluginID, gotMajor, exp.wantJavaMajor)
					}
					clsName, cerr := javaclass.ReadClassName(raw)
					if cerr != nil || !strings.HasSuffix(clsName, "Plugin") || !strings.Contains(clsName, ".") {
						t.Fatalf("plugin %s randomized class name = %q (err=%v)", exp.pluginID, clsName, cerr)
					}
				} else if len(raw) != desc.SizeBytes {
					t.Fatalf("plugin %s loaded size %d != listed size %d", exp.pluginID, len(raw), desc.SizeBytes)
				}
			}
		})
	}
}

func TestPluginCategoriesAndBuiltinExecHistory(t *testing.T) {
	srv, svc, token := newTestServer(t)
	h := srv.Handler()

	psk := generateTestPSK(t)
	ts, _ := sessiontest.NewServer(t, psk, func(_ context.Context, req map[string]any) map[string]any {
		switch ntlv.ScalarString(req["op"]) {
		case session.OpPluginList:
			return map[string]any{
				"status":            "ok",
				"runtime":           "java",
				"cache_mode":        "classloader_lru",
				"cache_count":       int64(0),
				"cache_cap":         int64(16),
				"cache_bytes":       int64(0),
				"cache_max_bytes":   int64(1048576),
				"max_payload_bytes": int64(262144),
				"plugins":           "",
			}
		case session.OpPluginExec:
			pid := ntlv.ScalarString(req["plugin_id"])
			payload, _ := req["payload"].([]byte)
			if len(payload) == 0 {
				return map[string]any{"status": "error", "error_code": session.ErrCodePluginNotStaged, "error": "missing payload"}
			}
			args, _ := req["args"].(map[string]any)
			return map[string]any{
				"status":      "ok",
				"runtime":     "java",
				"plugin_id":   pid,
				"plugin_ver":  ntlv.ScalarString(req["plugin_ver"]),
				"cache_hit":   false,
				"duration_ms": int64(12),
				"data": map[string]any{
					"ok":        "1",
					"action":    ntlv.ScalarString(args["action"]),
					"heap_used": "1048576",
					"heap_max":  "67108864",
					"vm_name":   "OpenJDK 64-Bit Server VM",
				},
			}
		default:
			return map[string]any{"status": "error", "error": "unknown_op"}
		}
	})

	site, err := svc.CreateSite(context.Background(), app.CreateSiteInput{
		Name:     "Java-Extension-Plugin-Site",
		Runtime:  "java",
		Endpoint: ts.URL,
		PSKHex:   hex.EncodeToString(psk),
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	doReq := func(method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
		req := httptest.NewRequest(method, "http://127.0.0.1:18760"+path, rdr)
		req.Header.Set("X-NoOne-Token", token)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	listRec := doReq(http.MethodGet, "/api/sites/"+site.ID+"/plugins", nil)
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET /plugins = %d body=%s", listRec.Code, listRec.Body.String())
	}
	var listResp app.SitePluginsResponse
	if err := json.Unmarshal(listRec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode SitePluginsResponse: %v", err)
	}
	catByID := make(map[string]string, len(listResp.Builtins))
	for _, b := range listResp.Builtins {
		catByID[b.PluginID] = b.Category
	}
	for _, extID := range []string{"java.memory_dump", "java.shiro_key", "java.bytecode", "archive.pack"} {
		if catByID[extID] != app.PluginCategoryExtension {
			t.Errorf("plugin %s category = %q, want %q", extID, catByID[extID], app.PluginCategoryExtension)
		}
	}
	for _, builtinID := range []string{"net.recon", "diag.sys_info", "fs.manager", "cmd.exec", "java.container", "db.manager", "db.inspector"} {
		if catByID[builtinID] != app.PluginCategoryBuiltin {
			t.Errorf("plugin %s category = %q, want %q", builtinID, catByID[builtinID], app.PluginCategoryBuiltin)
		}
	}

	// Single-step builtin_id exec stages + executes and persists action history
	execRec := doReq(http.MethodPost, "/api/sites/"+site.ID+"/plugins/exec", map[string]any{
		"builtin_id": "java.memory_dump",
		"args":       map[string]string{"action": "info"},
	})
	if execRec.Code != http.StatusOK {
		t.Fatalf("POST /plugins/exec builtin_id = %d body=%s", execRec.Code, execRec.Body.String())
	}
	var execResp app.ExecSitePluginResponse
	if err := json.Unmarshal(execRec.Body.Bytes(), &execResp); err != nil {
		t.Fatalf("decode exec response: %v", err)
	}
	if execResp.PluginID != "java.memory_dump" || execResp.Result["ok"] != "1" || execResp.Result["heap_used"] != "1048576" {
		t.Fatalf("unexpected exec response: %+v", execResp)
	}
	if execResp.RunID == "" || execResp.Status != "success" || len(execResp.Logs) < 4 || execResp.StartedAt == "" || execResp.FinishedAt == "" {
		t.Fatalf("missing run log observability fields: %+v", execResp)
	}
	phases := make([]string, 0, len(execResp.Logs))
	for _, entry := range execResp.Logs {
		phases = append(phases, entry.Phase)
	}
	for _, want := range []string{"prepare", "dispatch", "response", "complete"} {
		found := false
		for _, phase := range phases {
			if phase == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("run log missing phase %q: %v", want, phases)
		}
	}
	// The archive.pack extension exposes its typed/conditional args schema.
	var archiveDesc *app.BuiltinPluginDescriptor
	for i := range listResp.Builtins {
		if listResp.Builtins[i].PluginID == "archive.pack" {
			archiveDesc = &listResp.Builtins[i]
		}
	}
	if archiveDesc == nil || len(archiveDesc.ArgsSchema) == 0 {
		t.Fatalf("archive.pack args schema missing from descriptor: %+v", archiveDesc)
	}

	cacheRec := doReq(http.MethodGet, "/api/sites/"+site.ID+"/plugins/cache", nil)
	if cacheRec.Code != http.StatusOK {
		t.Fatalf("GET /plugins/cache = %d body=%s", cacheRec.Code, cacheRec.Body.String())
	}
	var cacheResp app.SitePluginsCacheResponse
	if err := json.Unmarshal(cacheRec.Body.Bytes(), &cacheResp); err != nil {
		t.Fatalf("decode cache response: %v", err)
	}
	if len(cacheResp.History) != 1 || cacheResp.History[0].PluginID != "java.memory_dump" || cacheResp.History[0].Action != "exec" {
		t.Fatalf("unexpected plugin history: %+v", cacheResp.History)
	}

	// Typed schema validation rejects bad arguments locally (no remote plugin_exec),
	// and still persists a run_log for the failed attempt.
	badRec := doReq(http.MethodPost, "/api/sites/"+site.ID+"/plugins/exec", map[string]any{
		"builtin_id": "archive.pack",
		"args": map[string]string{
			"action": "compress",
			"paths":  "/tmp/one.txt",
			"output": "/tmp/one.zip",
			"level":  "99",
		},
	})
	if badRec.Code != http.StatusBadRequest || !(strings.Contains(badRec.Body.String(), "level") && strings.Contains(badRec.Body.String(), "must be")) {
		t.Fatalf("invalid archive args = %d body=%s", badRec.Code, badRec.Body.String())
	}
	cacheRec = doReq(http.MethodGet, "/api/sites/"+site.ID+"/plugins/cache", nil)
	if err := json.Unmarshal(cacheRec.Body.Bytes(), &cacheResp); err != nil {
		t.Fatalf("decode cache after invalid exec: %v", err)
	}
	if len(cacheResp.History) != 2 || cacheResp.History[0].PluginID != "archive.pack" || cacheResp.History[0].Action != "exec" {
		t.Fatalf("failed exec history missing: %+v", cacheResp.History)
	}
	if !strings.Contains(string(cacheResp.History[0].Request), `"run_log"`) || !strings.Contains(string(cacheResp.History[0].Request), `"error"`) {
		t.Fatalf("failed exec run_log missing: %s", cacheResp.History[0].Request)
	}
}
