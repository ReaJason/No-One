package nnep

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPluginKVRoundTripAndErrors(t *testing.T) {
	payload := []byte("fake-plugin-bytes")
	loadKV := EncodePluginLoadKV(PluginLoadRequest{
		PluginID:  "diag.sys_info",
		PluginVer: "1.0.0",
		Payload:   payload,
		Entry:     "NoOnePlugin",
	})
	if string(loadKV["op"]) != OpPluginLoad || len(loadKV["sha256"]) != 32 {
		t.Fatalf("unexpected loadKV: %+v", loadKV)
	}

	execKV, err := EncodePluginExecKV(PluginExecRequest{
		PluginID:  "diag.sys_info",
		PluginVer: "1.0.0",
		Payload:   payload,
		Cache:     true,
		Args:      map[string][]byte{"scope": []byte("full")},
		TimeoutMS: 3000,
	})
	if err != nil {
		t.Fatalf("EncodePluginExecKV: %v", err)
	}
	if string(execKV["cache"]) != "1" || string(execKV["timeout_ms"]) != "3000" {
		t.Fatalf("unexpected execKV: %+v", execKV)
	}

	// Canonical signing message includes runtime family separator to prevent cross-runtime replay
	mJava := CanonicalPluginSignMessage("java", "diag.sys_info", "1.0.0", payload)
	mNode := CanonicalPluginSignMessage("node", "diag.sys_info", "1.0.0", payload)
	if bytes.Equal(mJava, mNode) {
		t.Fatal("canonical signing message must bind runtime_family")
	}

	// TSV list decode
	shaHex := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	listResp, err := DecodePluginListKV(map[string][]byte{
		"status":            []byte("ok"),
		"runtime":           []byte("test"),
		"cache_mode":        []byte(CacheModeCollectibleLoader),
		"cache_count":       []byte("1"),
		"cache_cap":         []byte("16"),
		"cache_bytes":       []byte("1024"),
		"cache_max_bytes":   []byte("2097152"),
		"max_payload_bytes": []byte("262144"),
		"plugins":           []byte("diag.sys_info\t1.0.0\t1024\t3\t" + shaHex),
	})
	if err != nil {
		t.Fatalf("DecodePluginListKV: %v", err)
	}
	if listResp.CacheCount != 1 || len(listResp.Plugins) != 1 || listResp.Plugins[0].Hits != 3 {
		t.Fatalf("unexpected listResp: %+v", listResp)
	}

	// Error response decode
	_, err = DecodePluginExecKV(map[string][]byte{
		"status":       []byte("error"),
		"error":        []byte(ErrCodeDigestMismatch),
		"error_detail": []byte("bad sha256"),
		"runtime":      []byte("test"),
	})
	var pe *PluginError
	if !errors.As(err, &pe) || pe.Code != ErrCodeDigestMismatch {
		t.Fatalf("expected PluginError(%s), got %v", ErrCodeDigestMismatch, err)
	}
}

func TestPluginClientAdaptiveOrchestrator(t *testing.T) {
	psk := bytes.Repeat([]byte{0x33}, KeySize)
	keys, _ := DeriveKeys(psk)
	now := uint32(1796800000)

	// Mock stateful endpoint that can simulate cold restart and ephemeral mode
	staged := map[string]string{}
	ephemeralMode := false
	payloadUploads := 0

	transport := FrameTransportFunc(func(reqWire []byte) ([]byte, error) {
		_, req, err := UnpackFrame(keys, false, reqWire, now)
		if err != nil {
			return nil, err
		}
		id := string(req["plugin_id"])
		ver := string(req["plugin_ver"])
		hasPayload := len(req["payload"]) > 0
		if hasPayload {
			payloadUploads++
		}
		var resp map[string][]byte
		switch string(req["op"]) {
		case OpPluginExec:
			if hasPayload && string(req["cache"]) == "1" {
				if ephemeralMode {
					resp = map[string][]byte{"status": []byte("error"), "error": []byte(ErrCodeCacheUnsupported)}
				} else {
					staged[id] = ver
					resKV, _ := EncodeKV(map[string][]byte{"ok": []byte("1")})
					resp = map[string][]byte{"status": []byte("ok"), "cache_hit": []byte("0"), "duration_ms": []byte("1"), "result": resKV}
				}
			} else if hasPayload {
				resKV, _ := EncodeKV(map[string][]byte{"ok": []byte("1")})
				resp = map[string][]byte{"status": []byte("ok"), "cache_hit": []byte("0"), "duration_ms": []byte("1"), "result": resKV}
			} else {
				if staged[id] != ver {
					resp = map[string][]byte{"status": []byte("error"), "error": []byte(ErrCodePluginNotFound)}
				} else {
					resKV, _ := EncodeKV(map[string][]byte{"ok": []byte("1")})
					resp = map[string][]byte{"status": []byte("ok"), "cache_hit": []byte("1"), "duration_ms": []byte("1"), "result": resKV}
				}
			}
		}
		return PackFrame(keys, true, resp, now, nil)
	})

	client := NewPluginClient(keys, transport)
	req := PluginExecRequest{PluginID: "diag.sys_info", PluginVer: "1.0.0", Payload: []byte("abc")}

	// 1. Cold call -> uploads payload with cache=1
	r1, err := client.InvokePlugin(req, now)
	if err != nil || r1.CacheHit || payloadUploads != 1 {
		t.Fatalf("cold call failed: r1=%+v err=%v uploads=%d", r1, err, payloadUploads)
	}
	// 2. Warm call -> zero payload upload, cache_hit=true
	r2, err := client.InvokePlugin(req, now)
	if err != nil || !r2.CacheHit || payloadUploads != 1 {
		t.Fatalf("warm call failed: r2=%+v err=%v uploads=%d", r2, err, payloadUploads)
	}
	// 3. Simulate pod restart -> transparent 1-RTT reload
	staged = map[string]string{}
	r3, err := client.InvokePlugin(req, now)
	if err != nil || r3.CacheHit || payloadUploads != 2 {
		t.Fatalf("restart recovery failed: r3=%+v err=%v uploads=%d", r3, err, payloadUploads)
	}

	// 4. Ephemeral endpoint -> automatic fallback to Stageless
	ephemeralMode = true
	epClient := NewPluginClient(keys, transport)
	r4, err := epClient.InvokePlugin(req, now)
	if err != nil || r4.CacheHit || epClient.CacheMode() != CacheModeEphemeral {
		t.Fatalf("ephemeral fallback failed: r4=%+v mode=%s err=%v", r4, epClient.CacheMode(), err)
	}
}

func TestDiagValidationScrubbingAndProjections(t *testing.T) {
	used := int64(900)
	max := int64(1000)
	wd := "/opt/app"

	// Thin raw snapshot emitted by a target plugin (no major/os_family/arch norm/heap_pct/capHash/fingerprint/sample_id)
	rawSnap := map[string]any{
		"runtime": map[string]any{
			"language":         "java",
			"language_version": "1.8.0_381",
			"sapi_or_host":     "servlet-jakarta",
		},
		"host": map[string]any{
			"hostname": "web-01\x1b[31m",
			"os_name":  "Linux",
			"arch":     "x86_64",
		},
		"network":   map[string]any{},
		"container": map[string]any{"is_container": false, "runtime": "none"},
		"memory": map[string]any{
			"model":           "process_heap",
			"heap_used_bytes": used,
			"heap_max_bytes":  max,
		},
		"capabilities": map[string]any{
			"memory_resident":              true,
			"collectible_plugin_loader":    true,
			"websocket_upgrade":            true,
			"downstream_chunked_streaming": true,
			"outbound_http":                true,
			"fs_read":                      true,
			"fs_write_temp":                true,
			"crypto_native":                []string{"hmac-sha256", "aes-256-gcm"},
		},
		"filesystem": map[string]any{"path_separator": "/", "line_separator": "\n", "working_dir": wd},
		"env": map[string]string{
			"SPRING_PROFILES_ACTIVE":  "prod",
			"CUSTOM_VAR":              "raw-value-123",
			"HTTPS_PROXY":             "https://user:raw-value-123@proxy.test",
			"KUBERNETES_SERVICE_HOST": "10.96.0.1",
			"POD_NAMESPACE":           "prod-orders",
		},
		"raw_linux": map[string]any{
			"dockerenv": true,
			"cg_v2_max": "4294967296",
			"cg_v2_cur": "1073741824",
			"loadavg":   "0.42 0.38 0.31 1/128 99",
		},
		"security_context": map[string]any{"sandbox_restrictions": []string{}},
	}

	raw, _ := json.Marshal(rawSnap)
	res, err := ParseAndValidateSysInfo(map[string][]byte{"data": raw}, ParseDiagOptions{
		Scope:      ProbeScopeBasic,
		DurationMS: 4,
		Now:        time.Unix(1796800000, 0).UTC(),
	})
	if err != nil {
		t.Fatalf("ParseAndValidateSysInfo: %v", err)
	}
	s := res.Snapshot
	if s.Runtime.Major != 8 || s.Host.OSFamily != "linux" || s.Host.Arch != "amd64" {
		t.Fatalf("Go normalization failed: runtime=%+v host=%+v", s.Runtime, s.Host)
	}
	if strings.Contains(s.Host.Hostname, "\x1b") {
		t.Fatalf("ANSI escape was not stripped: %q", s.Host.Hostname)
	}
	if s.Env["SPRING_PROFILES_ACTIVE"] != "prod" || s.Env["CUSTOM_VAR"] != "raw-value-123" || s.Env["HTTPS_PROXY"] != "https://user:raw-value-123@proxy.test" {
		t.Fatalf("expected all environment variables to be preserved, got %+v", s.Env)
	}
	if !s.Network.OutboundProxyConfigured || s.Network.OutboundProxy != nil {
		t.Fatal("proxy presence was lost or outbound_proxy was not cleared")
	}
	if !s.Container.K8sDetected || s.Container.K8sNamespace == nil || *s.Container.K8sNamespace != "prod-orders" || s.Container.CgroupMemLimitBytes == nil || *s.Container.CgroupMemLimitBytes != 4294967296 {
		t.Fatalf("Go raw_linux/env container derivation failed: %+v", s.Container)
	}
	if s.Memory.HeapUtilizationPct == nil || *s.Memory.HeapUtilizationPct != 90.0 {
		t.Fatalf("Go heap_utilization_pct calculation failed: %+v", s.Memory)
	}
	if !ShouldTripMemoryBreaker(s, 88.0) {
		t.Fatal("expected 90% heap utilization to trip 88% circuit breaker")
	}

	compact, err := BuildLLMCompactView(s, 2048)
	if err != nil || len(compact) > 2048 {
		t.Fatalf("BuildLLMCompactView failed: len=%d err=%v", len(compact), err)
	}
	legacy := ToLegacySnapshot(s)
	if legacy.Runtime != "java" || legacy.Major != 8 || legacy.HeapUsedBytes == nil || *legacy.HeapUsedBytes != 900 || legacy.RequestAllocatedBytes != nil {
		t.Fatalf("unexpected legacy projection: %+v", legacy)
	}

	// Memory model invariant rejection: request_scoped must not carry heap_used_bytes
	badSnap := *s
	badSnap.Memory = &MemoryInfo{Model: MemoryModelRequestScoped, HeapUsedBytes: &used}
	if err := ValidateSysInfo(&badSnap); err == nil {
		t.Fatal("expected ValidateSysInfo to reject request_scoped with heap_used_bytes")
	}
}

func TestPluginClientConcurrentInvokeUnloadList(t *testing.T) {
	psk := bytes.Repeat([]byte{0x66}, KeySize)
	keys, err := DeriveKeys(psk)
	if err != nil {
		t.Fatal(err)
	}
	now := uint32(1796800000)

	var mu sync.Mutex
	staged := map[string]bool{}
	transport := FrameTransportFunc(func(reqWire []byte) ([]byte, error) {
		hdr, req, err := UnpackFrame(keys, false, reqWire, now)
		if err != nil {
			return nil, err
		}
		mu.Lock()
		defer mu.Unlock()
		switch string(req["op"]) {
		case OpPluginLoad:
			staged[string(req["plugin_id"])] = true
			return PackFrame(keys, true, map[string][]byte{
				"status":     []byte("ok"),
				"runtime":    []byte("node"),
				"cache_mode": []byte(CacheModeVMContext),
			}, now, &hdr.Nonce)
		case OpPluginExec:
			pid := string(req["plugin_id"])
			if len(req["payload"]) > 0 {
				staged[pid] = true
			} else if !staged[pid] {
				return PackFrame(keys, true, map[string][]byte{
					"status":     []byte("error"),
					"error":      []byte(ErrCodePluginNotFound),
					"runtime":    []byte("node"),
					"cache_mode": []byte(CacheModeVMContext),
				}, now, &hdr.Nonce)
			}
			resKV, _ := EncodeKV(map[string][]byte{"ok": []byte("1")})
			return PackFrame(keys, true, map[string][]byte{
				"status":     []byte("ok"),
				"runtime":    []byte("node"),
				"cache_mode": []byte(CacheModeVMContext),
				"result":     resKV,
			}, now, &hdr.Nonce)
		case OpPluginUnload:
			delete(staged, string(req["plugin_id"]))
			return PackFrame(keys, true, map[string][]byte{
				"status":     []byte("ok"),
				"runtime":    []byte("node"),
				"cache_mode": []byte(CacheModeVMContext),
			}, now, &hdr.Nonce)
		case OpPluginList:
			return PackFrame(keys, true, map[string][]byte{
				"status":            []byte("ok"),
				"runtime":           []byte("node"),
				"cache_mode":        []byte(CacheModeVMContext),
				"cache_count":       []byte("0"),
				"cache_cap":         []byte("16"),
				"cache_bytes":       []byte("0"),
				"cache_max_bytes":   []byte("1048576"),
				"max_payload_bytes": []byte("262144"),
			}, now, &hdr.Nonce)
		default:
			return nil, errors.New("unexpected op")
		}
	})

	pc := NewPluginClient(keys, transport)
	payload := []byte("concurrent-plugin-payload")
	sha := ComputePluginSHA256(payload)

	var wg sync.WaitGroup
	errCh := make(chan error, 64)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				if _, err := pc.InvokePlugin(PluginExecRequest{
					PluginID:  "diag.sys_info",
					PluginVer: "1.0.0",
					Payload:   payload,
					SHA256:    sha,
				}, now); err != nil {
					errCh <- err
					return
				}
				if j%3 == 0 {
					if _, err := pc.ListPlugins(now); err != nil {
						errCh <- err
						return
					}
				}
				if id%2 == 0 && j%4 == 0 {
					if _, err := pc.UnloadPlugin("diag.sys_info", now); err != nil {
						errCh <- err
						return
					}
				}
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent PluginClient error: %v", err)
	}
}
