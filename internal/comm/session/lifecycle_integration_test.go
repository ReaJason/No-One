package session

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/ntlv"
)

type pluginTestRequest struct {
	op        string
	flags     uint8
	payload   []byte
	cache     any
	pluginID  string
	pluginVer string
	entry     string
	sha256    []byte
	timeoutMS int64
}

type pluginTestServer struct {
	server     *httptest.Server
	baseID     [envelope.SiteBaseIDSize]byte
	endpointID [envelope.EndpointIDSize]byte
	keys       envelope.DerivedKeys

	mu            sync.Mutex
	cachedPlugins []string
	requests      []pluginTestRequest
	responses     map[string][]map[string]any
}

func newPluginTestServer(t *testing.T) *pluginTestServer {
	t.Helper()
	psk := bytes.Repeat([]byte{0x37}, envelope.KeySize)
	baseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(psk, baseID)
	if err != nil {
		t.Fatal(err)
	}
	state := &pluginTestServer{
		baseID:     baseID,
		endpointID: envelope.MakeEndpointID(baseID, [envelope.WorkerSubIDSize]byte{0, 0, 0, 7}),
		keys:       keys,
		responses:  make(map[string][]map[string]any),
	}
	replay := envelope.NewReplayCache()
	state.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wire, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		header, plain, err := envelope.UnpackFrame(keys, wire, envelope.UnpackOptions{
			NowUnix:     uint32(time.Now().Unix()),
			ReplayCache: replay,
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		response := map[string]any{"status": "ok", "boot_instance_id": "boot-plugin"}
		if header.Mode == envelope.ModeHandshake {
			state.mu.Lock()
			cached := append([]string(nil), state.cachedPlugins...)
			state.mu.Unlock()
			response, err = handshakeResponse(cached)
		} else {
			var request map[string]any
			request, err = ntlv.DecodeMap(plain)
			if err == nil {
				response = state.handle(request, header.Flags)
			}
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		responsePlain, err := ntlv.EncodeMap(response)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		nonce, err := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		flags := envelope.FlagResponse
		if status, _ := ntlv.GetString(response, "status"); status == "error" {
			flags |= envelope.FlagError
		}
		responseWire, err := envelope.PackFrame(keys, envelope.Header{
			Mode: header.Mode, Flags: flags, EndpointID: state.endpointID,
			Nonce: nonce, TraceID: header.TraceID,
		}, responsePlain)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(responseWire)
	}))
	t.Cleanup(state.server.Close)
	return state
}

func handshakeResponse(cachedPlugins []string) (map[string]any, error) {
	raw, err := handshake.EncodeResponse(&handshake.EndpointCapabilities{
		Status:         "ok",
		BootInstanceID: "boot-plugin",
		Runtime:        handshake.RuntimeInfo{Language: "nodejs", Version: "22.0.0", WorkerModel: "resident"},
		Capabilities:   handshake.Capabilities{MemoryResident: true, LocalCacheStore: handshake.CacheVMContext},
		Limits:         handshake.Limits{MaxPayloadBytes: 262144, MaxCacheBytes: 2097152, MaxCachedPlugins: 16},
		CachedPlugins:  cachedPlugins,
	})
	if err != nil {
		return nil, err
	}
	return ntlv.DecodeMap(raw)
}

func (s *pluginTestServer) handle(request map[string]any, flags uint8) map[string]any {
	op, _ := ntlv.GetString(request, "op")
	entry := pluginTestRequest{op: op, flags: flags, cache: request["cache"]}
	entry.pluginID, _ = ntlv.GetString(request, "plugin_id")
	entry.pluginVer, _ = ntlv.GetString(request, "plugin_ver")
	entry.entry, _ = ntlv.GetString(request, "entry")
	entry.payload, _ = ntlv.GetBytes(request, "payload")
	entry.sha256, _ = ntlv.GetBytes(request, "sha256")
	entry.timeoutMS, _ = ntlv.GetInt64(request, "timeout_ms")
	s.mu.Lock()
	s.requests = append(s.requests, entry)
	responses := s.responses[op]
	var response map[string]any
	if len(responses) > 0 {
		response = responses[0]
		s.responses[op] = responses[1:]
	}
	s.mu.Unlock()
	if response != nil {
		return response
	}
	return map[string]any{"status": "ok", "boot_instance_id": "boot-plugin"}
}

func (s *pluginTestServer) respond(op string, response map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.responses[op] = append(s.responses[op], response)
}

func (s *pluginTestServer) request(t *testing.T, index int) pluginTestRequest {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if index >= len(s.requests) {
		t.Fatalf("request %d missing; recorded %d", index, len(s.requests))
	}
	return s.requests[index]
}

func (s *pluginTestServer) session(t *testing.T) EndpointSession {
	t.Helper()
	mgr := NewManager()
	sess, err := mgr.RegisterSite(SiteSpec{
		SiteID: "plugin-site", SiteBaseID: s.baseID, PSK: bytes.Repeat([]byte{0x37}, envelope.KeySize),
		Endpoint: s.server.URL, Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	return sess
}

func TestPluginLifecycleMetadataAndInlineExecution(t *testing.T) {
	srv := newPluginTestServer(t)
	srv.respond("plugin_load", map[string]any{
		"status": "ok", "boot_instance_id": "boot-plugin", "runtime": "nodejs/22.0.0",
		"plugin_id": "fs.manager", "plugin_ver": "2.0.0", "already_loaded": true,
		"evicted": []any{"old.a", "old.b"},
	})
	srv.respond("plugin_list", map[string]any{
		"status": "ok", "boot_instance_id": "boot-plugin", "runtime": "nodejs/22.0.0",
		"cache_mode": "vm_context", "cache_count": int32(1), "cache_cap": int32(16),
		"cache_bytes": int64(128), "cache_max_bytes": int64(4096), "max_payload_bytes": int64(8192),
		"plugins": []any{map[string]any{
			"plugin_id": "fs.manager", "plugin_ver": "2.0.0", "size_bytes": int64(128),
			"hits": int64(3), "sha256": strings.Repeat("a", 64),
		}},
	})
	srv.respond("plugin_exec", map[string]any{
		"status": "ok", "boot_instance_id": "boot-plugin", "runtime": "nodejs/22.0.0",
		"plugin_id": "fs.manager", "plugin_ver": "2.0.0", "cache_hit": true,
		"duration_ms": int64(7), "data": map[string]any{"ok": true},
	})
	srv.respond("plugin_unload", map[string]any{
		"status": "ok", "runtime": "nodejs/22.0.0", "unloaded": int32(1),
	})
	srv.respond("plugin_exec", map[string]any{
		"status": "ok", "boot_instance_id": "boot-plugin", "runtime": "nodejs/22.0.0",
		"plugin_id": "fs.manager", "plugin_ver": "2.0.0", "data": map[string]any{"after_unload": true},
	})
	srv.respond("plugin_exec", map[string]any{
		"status": "ok", "boot_instance_id": "boot-plugin", "runtime": "nodejs/22.0.0",
		"plugin_id": "diag.sys_info", "plugin_ver": "2.0.0", "data": map[string]any{"inline": true},
	})
	srv.respond("plugin_exec", map[string]any{
		"status": "ok", "boot_instance_id": "boot-plugin", "runtime": "nodejs/22.0.0",
		"plugin_id": "fs.manager", "plugin_ver": "2.0.0", "cache_hit": true,
		"data": map[string]any{"cached_force_inline": true},
	})
	srv.respond("plugin_exec", map[string]any{
		"status": "ok", "boot_instance_id": "boot-plugin", "runtime": "nodejs/22.0.0",
		"plugin_id": "fs.manager", "plugin_ver": "2.0.0", "cache_hit": true,
		"data": map[string]any{"sha_preserved": true},
	})
	sess := srv.session(t)
	ctx := context.Background()
	loaded, err := sess.PluginLoad(ctx, PluginLoadRequest{
		PluginID: "fs.manager", PluginVer: "2.0.0", Payload: []byte("payload"),
		SHA256: []byte("digest"), Entry: "PluginMain",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.AlreadyLoaded || loaded.Runtime != "nodejs/22.0.0" || loaded.PluginID != "fs.manager" || loaded.PluginVer != "2.0.0" {
		t.Fatalf("unexpected load metadata: %+v", loaded)
	}
	if fmt.Sprint(loaded.Evicted) != "[old.a old.b]" {
		t.Fatalf("unexpected evicted plugins: %v", loaded.Evicted)
	}
	loadRequest := srv.request(t, 0)
	if !bytes.Equal(loadRequest.payload, []byte("payload")) || !bytes.Equal(loadRequest.sha256, []byte("digest")) || loadRequest.entry != "PluginMain" {
		t.Fatalf("load request fields lost: %+v", loadRequest)
	}

	listed, err := sess.PluginList(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if listed.CacheMode != "vm_context" || listed.CacheCount != 1 || listed.CacheCap != 16 || listed.CacheBytes != 128 || listed.CacheMaxBytes != 4096 || listed.MaxPayloadBytes != 8192 {
		t.Fatalf("unexpected list metadata: %+v", listed)
	}
	if len(listed.Plugins) != 1 || listed.Plugins[0].PluginID != "fs.manager" || listed.Plugins[0].Hits != 3 || listed.Plugins[0].SizeBytes != 128 || listed.Plugins[0].SHA256Hex != strings.Repeat("a", 64) {
		t.Fatalf("unexpected plugin details: %+v", listed.Plugins)
	}

	cached, err := sess.InvokePlugin(ctx, PluginExecRequest{PluginID: "fs.manager", PluginVer: "2.0.0", Payload: []byte("payload")})
	if err != nil || !cached.OK || !cached.CacheHit || cached.DurationMS != 7 || cached.Data["ok"] != true {
		t.Fatalf("unexpected cached exec: %+v %v", cached, err)
	}
	if request := srv.request(t, 2); len(request.payload) != 0 {
		t.Fatalf("cached exec retransmitted payload: %+v", request)
	}
	unloaded, err := sess.PluginUnload(ctx, "fs.manager")
	if err != nil || unloaded.Runtime != "nodejs/22.0.0" || unloaded.Unloaded != 1 {
		t.Fatalf("unexpected unload response: %+v %v", unloaded, err)
	}
	afterUnload, err := sess.InvokePlugin(ctx, PluginExecRequest{PluginID: "fs.manager", PluginVer: "2.0.0", Payload: []byte("payload")})
	if err != nil || !afterUnload.OK || afterUnload.CacheHit || afterUnload.Data["after_unload"] != true {
		t.Fatalf("unexpected post-unload exec: %+v %v", afterUnload, err)
	}
	if request := srv.request(t, 4); !bytes.Equal(request.payload, []byte("payload")) || request.cache != true {
		t.Fatalf("post-unload exec did not restage: %+v", request)
	}

	inline, err := sess.InvokePlugin(ctx, PluginExecRequest{
		PluginID: "diag.sys_info", PluginVer: "2.0.0", Payload: []byte("inline-payload"),
		Args: map[string]any{"nested": map[string]any{"enabled": true}}, TimeoutMS: 1500, ForceInline: true,
	})
	if err != nil || !inline.OK || inline.CacheHit || inline.Data["inline"] != true {
		t.Fatalf("unexpected inline exec: %+v %v", inline, err)
	}
	request := srv.request(t, 5)
	if request.flags&envelope.FlagInlinePayload == 0 || request.cache != false || !bytes.Equal(request.payload, []byte("inline-payload")) || request.timeoutMS != 1500 {
		t.Fatalf("invalid inline request: %+v", request)
	}

	cachedNoPayload, err := sess.InvokePlugin(ctx, PluginExecRequest{
		PluginID: "fs.manager", PluginVer: "2.0.0", ForceInline: true,
	})
	if err != nil || !cachedNoPayload.OK || !cachedNoPayload.CacheHit || cachedNoPayload.Data["cached_force_inline"] != true {
		t.Fatalf("unexpected cached exec with ForceInline and nil payload: %+v %v", cachedNoPayload, err)
	}
	noPayloadReq := srv.request(t, 6)
	if noPayloadReq.flags&envelope.FlagInlinePayload != 0 || noPayloadReq.cache != nil || len(noPayloadReq.payload) != 0 {
		t.Fatalf("cached exec with nil payload must omit inline flag and cache=false: %+v", noPayloadReq)
	}

	afterNoPayload, err := sess.InvokePlugin(ctx, PluginExecRequest{
		PluginID: "fs.manager", PluginVer: "2.0.0", Payload: []byte("payload"),
	})
	if err != nil || !afterNoPayload.OK || !afterNoPayload.CacheHit || afterNoPayload.Data["sha_preserved"] != true {
		t.Fatalf("expected verified SHA256Hex preserved after nil-payload exec: %+v %v", afterNoPayload, err)
	}
	if req := srv.request(t, 7); len(req.payload) != 0 {
		t.Fatalf("nil-payload exec cleared verified SHA256Hex and forced re-upload: %+v", req)
	}
}

func TestPluginErrorMetadataAndConcurrentRegistration(t *testing.T) {
	srv := newPluginTestServer(t)
	srv.respond("plugin_exec", map[string]any{
		"status": "error", "boot_instance_id": "boot-plugin", "runtime": "nodejs/22.0.0",
		"error_code": "exec_failed", "error_detail": "plugin returned exit status 7",
	})
	sess := srv.session(t)
	failed, err := sess.InvokePlugin(context.Background(), PluginExecRequest{
		PluginID: "cmd.exec", PluginVer: "2.0.0", Payload: []byte("payload"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if failed.OK || failed.ErrorCode != "exec_failed" || failed.ErrorMessage != "plugin returned exit status 7" || failed.Runtime != "nodejs/22.0.0" {
		t.Fatalf("plugin error metadata lost: %+v", failed)
	}
	firstRequest := srv.request(t, 0)
	if firstRequest.flags&envelope.FlagInlinePayload != 0 {
		t.Fatal("initial cacheable request must not set inline flag")
	}

	mgr := NewManager()
	spec := SiteSpec{SiteID: "concurrent", SiteBaseID: srv.baseID, PSK: bytes.Repeat([]byte{0x37}, envelope.KeySize), Endpoint: srv.server.URL}
	const goroutines = 12
	sessions := make([]EndpointSession, goroutines)
	errs := make([]error, goroutines)
	var wg sync.WaitGroup
	for i := range sessions {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			sessions[index], errs[index] = mgr.RegisterSite(spec)
		}(i)
	}
	wg.Wait()
	for i, sess := range sessions {
		if errs[i] != nil {
			t.Fatal(errs[i])
		}
		if sess != sessions[0] {
			t.Fatalf("concurrent registration created distinct sessions at %d", i)
		}
	}
	replacementSpec := spec
	replacementSpec.Endpoint = srv.server.URL + "/replacement"
	replaced, err := mgr.RegisterSite(replacementSpec)
	if err != nil {
		t.Fatal(err)
	}
	if replaced == sessions[0] {
		t.Fatal("changed endpoint must replace session")
	}
	old, ok := sessions[0].(*endpointSession)
	if !ok {
		t.Fatalf("unexpected session type %T", sessions[0])
	}
	newSession, ok := replaced.(*endpointSession)
	if !ok {
		t.Fatalf("unexpected replacement session type %T", replaced)
	}
	if old.instances == newSession.instances {
		t.Fatal("replacement must not retain the old instance cache")
	}
}

func TestPluginListFallbacksFromPluginsAndHandshakeLimits(t *testing.T) {
	srv := newPluginTestServer(t)
	srv.respond("plugin_list", map[string]any{
		"status":      "ok",
		"cache_mode":  "collectible_loader",
		"cache_bytes": int32(57753),
		"plugins":     []any{"diag.sys_info@1.0.0", "cmd.exec@1.0.0"},
	})
	sess := srv.session(t)
	ctx := context.Background()
	if _, err := sess.Handshake(ctx); err != nil {
		t.Fatalf("handshake failed: %v", err)
	}
	listed, err := sess.PluginList(ctx)
	if err != nil {
		t.Fatalf("PluginList failed: %v", err)
	}
	if listed.CacheCount != 2 || listed.CacheCap != 16 || listed.CacheBytes != 57753 || listed.CacheMaxBytes != 2097152 || listed.MaxPayloadBytes != 262144 {
		t.Fatalf("unexpected fallback metrics: %+v", listed)
	}
	if len(listed.Plugins) != 2 || listed.Plugins[0].PluginID != "diag.sys_info" || listed.Plugins[1].PluginID != "cmd.exec" {
		t.Fatalf("unexpected plugins: %+v", listed.Plugins)
	}
}

func TestInvokePluginReplacesPreexistingAndChangedDigestPlugins(t *testing.T) {
	srv := newPluginTestServer(t)
	srv.cachedPlugins = []string{"sys.proc_net@1.0.0"}

	// 1) Long-lived worker already reported sys.proc_net@1.0.0 in handshake:
	// control plane must explicitly plugin_load before executing instead of skipping upload.
	srv.respond("plugin_load", map[string]any{
		"status": "ok", "boot_instance_id": "boot-plugin", "runtime": "dotnet 4.0",
		"plugin_id": "sys.proc_net", "plugin_ver": "1.0.0", "already_loaded": false,
	})
	srv.respond("plugin_exec", map[string]any{
		"status": "ok", "boot_instance_id": "boot-plugin", "runtime": "dotnet 4.0",
		"plugin_id": "sys.proc_net", "plugin_ver": "1.0.0", "cache_hit": true,
		"data": map[string]any{"gen": "v1"},
	})
	// 2) Second call with same digest hits cache directly (no plugin_load, no payload).
	srv.respond("plugin_exec", map[string]any{
		"status": "ok", "boot_instance_id": "boot-plugin", "runtime": "dotnet 4.0",
		"plugin_id": "sys.proc_net", "plugin_ver": "1.0.0", "cache_hit": true,
		"data": map[string]any{"gen": "v1-cached"},
	})
	// 3) Third call with updated payload but same version 1.0.0 must trigger plugin_load replacement.
	srv.respond("plugin_load", map[string]any{
		"status": "ok", "boot_instance_id": "boot-plugin", "runtime": "dotnet 4.0",
		"plugin_id": "sys.proc_net", "plugin_ver": "1.0.0", "already_loaded": false,
	})
	srv.respond("plugin_exec", map[string]any{
		"status": "ok", "boot_instance_id": "boot-plugin", "runtime": "dotnet 4.0",
		"plugin_id": "sys.proc_net", "plugin_ver": "1.0.0", "cache_hit": true,
		"data": map[string]any{"gen": "v2"},
	})

	sess := srv.session(t)
	ctx := context.Background()
	payloadV1 := []byte("procnet-dll-v1")
	shaV1 := ComputePluginSHA256(payloadV1)
	payloadV2 := []byte("procnet-dll-v2-rebuilt")
	shaV2 := ComputePluginSHA256(payloadV2)

	res1, err := sess.InvokePlugin(ctx, PluginExecRequest{
		PluginID: "sys.proc_net", PluginVer: "1.0.0", Payload: payloadV1, SHA256: shaV1,
	})
	if err != nil || !res1.OK || res1.Data["gen"] != "v1" {
		t.Fatalf("first invoke failed: %+v %v", res1, err)
	}
	if req := srv.request(t, 0); req.op != "plugin_load" || !bytes.Equal(req.payload, payloadV1) || !bytes.Equal(req.sha256, shaV1) {
		t.Fatalf("expected plugin_load replacement on preexisting worker plugin, got %+v", req)
	}
	if req := srv.request(t, 1); req.op != "plugin_exec" || len(req.payload) != 0 || !bytes.Equal(req.sha256, shaV1) {
		t.Fatalf("expected payload-less exec with sha256 after plugin_load, got %+v", req)
	}

	res2, err := sess.InvokePlugin(ctx, PluginExecRequest{
		PluginID: "sys.proc_net", PluginVer: "1.0.0", Payload: payloadV1, SHA256: shaV1,
	})
	if err != nil || !res2.OK || !res2.CacheHit || res2.Data["gen"] != "v1-cached" {
		t.Fatalf("second invoke failed: %+v %v", res2, err)
	}
	if req := srv.request(t, 2); req.op != "plugin_exec" || len(req.payload) != 0 {
		t.Fatalf("expected cached plugin_exec on matching digest, got %+v", req)
	}

	res3, err := sess.InvokePlugin(ctx, PluginExecRequest{
		PluginID: "sys.proc_net", PluginVer: "1.0.0", Payload: payloadV2, SHA256: shaV2,
	})
	if err != nil || !res3.OK || res3.Data["gen"] != "v2" {
		t.Fatalf("third invoke failed: %+v %v", res3, err)
	}
	if req := srv.request(t, 3); req.op != "plugin_load" || !bytes.Equal(req.payload, payloadV2) || !bytes.Equal(req.sha256, shaV2) {
		t.Fatalf("expected plugin_load replacement when digest changed, got %+v", req)
	}
	if req := srv.request(t, 4); req.op != "plugin_exec" || len(req.payload) != 0 || !bytes.Equal(req.sha256, shaV2) {
		t.Fatalf("expected exec with new sha256 after replacement, got %+v", req)
	}
}
