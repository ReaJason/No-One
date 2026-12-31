package session

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"noone/internal/comm/bootstrap"
	"noone/internal/comm/carrier"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/mux"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/traffic"
)

func TestSessionDegradationCooldownAndWorkerRestart(t *testing.T) {
	psk := make([]byte, envelope.KeySize)
	for i := range psk {
		psk[i] = byte(0x55 + i)
	}
	var base [envelope.SiteBaseIDSize]byte
	for i := range base {
		base[i] = byte(0xaa + i)
	}
	keys, _ := envelope.DeriveKeys(psk, base)
	epWorker1 := envelope.MakeEndpointID(base, [envelope.WorkerSubIDSize]byte{0, 0, 0, 1})

	var wsAttempts atomic.Int32
	var bootID atomic.Value
	bootID.Store("boot-1")
	getBootID := func() string {
		v, _ := bootID.Load().(string)
		return v
	}
	var staged sync.Map
	var channels sync.Map

	handleUnary := func(isHandshake bool, reqMap map[string]any) (map[string]any, uint8) {
		if isHandshake {
			raw, _ := handshake.EncodeResponse(&handshake.EndpointCapabilities{
				Status:         "ok",
				BootInstanceID: getBootID(),
				Runtime:        handshake.RuntimeInfo{Language: "java", WorkerModel: "resident"},
				Capabilities: handshake.Capabilities{
					MemoryResident:   true,
					LocalCacheStore:  handshake.CacheCollectibleLoader,
					WebSocketUpgrade: true, // advertised by endpoint, blocked by proxy
					HTTP2Trailers:    false,
					ChunkedStreaming: true,
					StreamStaged:     true,
					HostTrack:        "test",
				},
				BuiltinAPIs: []string{"sys.env_probe"},
			})
			m, _ := ntlv.DecodeMap(raw)
			return m, 0
		}
		op, _ := ntlv.GetString(reqMap, "op")
		switch op {
		case "transport_stage", "transport_unstage":
			st := op == "transport_stage"
			return map[string]any{
				"status": "ok", "stream_staged": st,
				"boot_instance_id": getBootID(),
				"capabilities":     map[string]any{"memory_resident": true, "stream_staged": st, "host_track": "test", "websocket_upgrade": true, "chunked_streaming": true},
			}, 0
		case "api.call":
			method, _ := ntlv.GetString(reqMap, "method")
			return map[string]any{
				"status":           "ok",
				"boot_instance_id": getBootID(),
				"data":             map[string]any{"method": method},
			}, 0
		case "plugin_exec":
			pid, _ := ntlv.GetString(reqMap, "plugin_id")
			payload, hasPayload := ntlv.GetBytes(reqMap, "payload")
			if hasPayload && len(payload) > 0 {
				staged.Store(pid, true)
			}
			if _, ok := staged.Load(pid); !ok {
				return map[string]any{
					"status":           "error",
					"error_code":       ErrCodePluginNotStaged,
					"boot_instance_id": getBootID(),
				}, envelope.FlagError
			}
			return map[string]any{
				"status":           "ok",
				"boot_instance_id": getBootID(),
				"data":             map[string]any{"staged_payload_sent": hasPayload},
			}, 0
		default:
			return map[string]any{"status": "ok"}, 0
		}
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") != "" {
			wsAttempts.Add(1)
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		raw, control, isDuplex := decodeTestDuplexControl(r, keys)
		if isDuplex && handleTestHTTPDuplex(w, r, &channels, keys, epWorker1, control, func(r *http.Request, tr mux.FrameTransport, codec *envelope.SessionCodec) {
			ms, err := mux.NewSession(tr, mux.Config{
				Role:  mux.RoleServer,
				Codec: codec,
				UnaryHandler: func(ctx context.Context, req map[string]any) (map[string]any, uint8, error) {
					resp, flags := handleUnary(false, req)
					var sessFlags uint8
					if flags&envelope.FlagError != 0 {
						sessFlags = envelope.SessFlagError
					}
					return resp, sessFlags, nil
				},
			})
			if err != nil {
				return
			}
			if st, err := ms.AcceptStream(r.Context()); err == nil {
				b, _ := io.ReadAll(st)
				_, _ = st.Write(append([]byte("ok:"), b...))
				_ = st.CloseWrite()
				_ = st.Close()
			}
			<-r.Context().Done()
			_ = ms.Close()
			ms.Wait()
		}) {
			return
		}

		hdr, plain, err := envelope.UnpackFrame(keys, raw, envelope.UnpackOptions{
			ExpectResponse: false,
			NowUnix:        uint32(time.Now().Unix()),
		})
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		reqMap, _ := ntlv.DecodeMap(plain)
		respMap, extraFlags := handleUnary(hdr.Mode == envelope.ModeHandshake, reqMap)
		respPlain, _ := ntlv.EncodeMap(respMap)
		respFlags := envelope.FlagResponse | extraFlags

		respNonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		respWire, _ := envelope.PackFrame(keys, envelope.Header{
			Mode:        hdr.Mode,
			Flags:       respFlags,
			CipherSuite: hdr.CipherSuite,
			EndpointID:  epWorker1,
			Nonce:       respNonce,
			TraceID:     hdr.TraceID,
		}, respPlain)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(respWire)
	}))
	defer srv.Close()

	mgr := NewManager()
	defer mgr.Close()
	sess, err := mgr.RegisterSite(SiteSpec{
		SiteID:     "site-1",
		SiteBaseID: base,
		PSK:        psk,
		Endpoint:   srv.URL,
	})
	if err != nil {
		t.Fatalf("RegisterSite: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. Declarative API call
	apiRes, err := sess.CallAPI(ctx, "sys.env_probe", nil)
	if err != nil || apiRes["method"] != "sys.env_probe" {
		t.Fatalf("CallAPI failed: res=%v err=%v", apiRes, err)
	}

	// 2. Manual upgrade attempts WebSocket (rejected -> cooled down) and negotiates HTTPDuplex.
	if _, err := sess.UpgradeTransport(ctx, "auto"); err != nil {
		t.Fatalf("UpgradeTransport degraded to HTTPDuplex failed: %v", err)
	}
	st, err := sess.OpenStream(ctx, "log.tail", nil)
	if err != nil {
		t.Fatalf("OpenStream degraded to HTTPDuplex failed: %v", err)
	}
	if sess.ActiveTransport() != handshake.TransportHTTPDuplex {
		t.Fatalf("ActiveTransport = %s, want %s", sess.ActiveTransport(), handshake.TransportHTTPDuplex)
	}
	if wsAttempts.Load() != 1 {
		t.Fatalf("expected exactly 1 WS attempt before cooldown, got %d", wsAttempts.Load())
	}
	_, _ = st.Write([]byte("stream-data"))
	_ = st.CloseWrite()
	echo, err := io.ReadAll(st)
	if err != nil || string(echo) != "ok:stream-data" {
		t.Fatalf("stream echo mismatch: %q %v", echo, err)
	}

	// 3. Adaptive plugin Stage+Exec -> Cached Exec -> Worker Restart auto re-stage
	r1, err := sess.InvokePlugin(ctx, PluginExecRequest{
		PluginID:  "fs.manager",
		PluginVer: "2.0.0",
		Payload:   []byte("bytecode"),
	})
	if err != nil || !r1.OK || r1.Data["staged_payload_sent"] != true {
		t.Fatalf("first plugin exec expected stage+exec: %+v %v", r1, err)
	}
	r2, err := sess.InvokePlugin(ctx, PluginExecRequest{
		PluginID:  "fs.manager",
		PluginVer: "2.0.0",
		Payload:   []byte("bytecode"),
	})
	if err != nil || !r2.OK || r2.Data["staged_payload_sent"] != false {
		t.Fatalf("second plugin exec expected cached call without payload: %+v %v", r2, err)
	}

	// Simulate worker restart (boot_instance_id changes and in-memory plugin cache is wiped)
	bootID.Store("boot-2")
	staged.Delete("fs.manager")
	r3, err := sess.InvokePlugin(ctx, PluginExecRequest{
		PluginID:  "fs.manager",
		PluginVer: "2.0.0",
		Payload:   []byte("bytecode"),
	})
	if err != nil || !r3.OK || r3.Data["staged_payload_sent"] != true {
		t.Fatalf("post-restart plugin exec expected automatic 1-RTT re-stage: %+v %v", r3, err)
	}

	// 4. Instant revocation blocks subsequent calls & terminates active MuxSession
	mgr.RevokeSite("site-1")
	if _, err := sess.CallAPI(ctx, "sys.env_probe", nil); err == nil {
		t.Fatal("expected CallAPI to fail after RevokeSite")
	}
	if sess.ActiveTransport() != handshake.TransportUnaryHTTP {
		t.Fatalf("expected active mux closed on revoke, got %s", sess.ActiveTransport())
	}
}

func TestManagerCloseReleasesSessionsAndIdleConnections(t *testing.T) {
	psk := bytes.Repeat([]byte{0x71}, envelope.KeySize)
	baseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(psk, baseID)
	if err != nil {
		t.Fatal(err)
	}
	endpointID := envelope.MakeEndpointID(baseID, [envelope.WorkerSubIDSize]byte{0, 0, 0, 1})
	connClosed := make(chan struct{}, 2)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wire, _ := io.ReadAll(r.Body)
		hdr, _, unpackErr := envelope.UnpackFrame(keys, wire, envelope.UnpackOptions{NowUnix: uint32(time.Now().Unix())})
		if unpackErr != nil {
			http.Error(w, unpackErr.Error(), http.StatusBadRequest)
			return
		}
		response, _ := handshake.EncodeResponse(&handshake.EndpointCapabilities{Status: "ok", Runtime: handshake.RuntimeInfo{Language: "go"}})
		nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		responseWire, _ := envelope.PackFrame(keys, envelope.Header{Mode: hdr.Mode, Flags: envelope.FlagResponse, CipherSuite: hdr.CipherSuite, EndpointID: endpointID, Nonce: nonce, TraceID: hdr.TraceID}, response)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(responseWire)
	}))
	srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateClosed {
			connClosed <- struct{}{}
		}
	}
	srv.Start()
	defer srv.Close()

	mgr := NewManager()
	for _, siteID := range []string{"close-one", "close-two"} {
		sess, registerErr := mgr.RegisterSite(SiteSpec{SiteID: siteID, SiteBaseID: baseID, PSK: psk, Endpoint: srv.URL})
		if registerErr != nil {
			t.Fatal(registerErr)
		}
		if _, handshakeErr := sess.Handshake(context.Background()); handshakeErr != nil {
			t.Fatal(handshakeErr)
		}
	}
	mgr.Close()
	for range 2 {
		select {
		case <-connClosed:
		case <-time.After(3 * time.Second):
			t.Fatal("session close left an idle HTTP connection open")
		}
	}
	if _, ok := mgr.GetSession("close-one"); ok {
		t.Fatal("closed manager retained a session")
	}
}

func TestManagerReuseUpdatesRevocation(t *testing.T) {
	mgr := NewManager()
	defer mgr.Close()
	psk := bytes.Repeat([]byte{0x42}, envelope.KeySize)
	baseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	spec := SiteSpec{SiteID: "site-reuse", SiteBaseID: baseID, PSK: psk, Timeout: time.Second}
	first, err := mgr.RegisterSite(spec)
	if err != nil {
		t.Fatal(err)
	}
	spec.Timeout = 2 * time.Second
	second, err := mgr.RegisterSite(spec)
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatal("timeout-only change must reuse the endpoint session")
	}
	reused, ok := second.(*endpointSession)
	if !ok {
		t.Fatal("reused session has unexpected concrete type")
	}
	if got := reused.streamAttemptTimeout(); got != 2*time.Second {
		t.Fatalf("reused session stream attempt timeout = %s, want 2s", got)
	}

	spec.Revoked = true
	revoked, err := mgr.RegisterSite(spec)
	if err != nil {
		t.Fatal(err)
	}
	if revoked != first || !mgr.IsRevoked(spec.SiteID) {
		t.Fatal("same-configuration registration must apply revocation")
	}
	if _, err := revoked.CallAPI(context.Background(), "sys.env_probe", nil); err == nil {
		t.Fatal("revoked reused session must reject calls")
	}

	spec.Revoked = false
	active, err := mgr.RegisterSite(spec)
	if err != nil {
		t.Fatal(err)
	}
	if active == nil || active == first || mgr.IsRevoked(spec.SiteID) {
		t.Fatal("same-configuration registration after revocation must rebuild an active session with a fresh stack")
	}
}

func TestInstanceCacheLRUEviction(t *testing.T) {
	ic := NewInstanceCache(2)
	now := time.Now()
	var ep1, ep2, ep3 [envelope.EndpointIDSize]byte
	ep1[15] = 1
	ep2[15] = 2
	ep3[15] = 3

	sha1 := ComputePluginSHA256([]byte("plugin-v1-a"))
	sha2 := ComputePluginSHA256([]byte("plugin-v1-b"))

	ic.Observe(ep1, "b1", now)
	ic.ObserveRemotePlugin(ep1, "p", "1.0", now)
	if ic.IsPluginStaged(ep1, "p", "1.0", sha1) {
		t.Fatal("handshake-observed plugin without verified digest must not bypass staging")
	}
	if !ic.HasRemotePlugin(ep1, "p") {
		t.Fatal("expected handshake-observed plugin to be tracked as remote")
	}
	ic.MarkPluginStaged(ep1, "p", "1.0", sha1, now)
	ic.ObserveRemotePlugin(ep1, "p", "1.0", now)
	if !ic.IsPluginStaged(ep1, "p", "1.0", sha1) {
		t.Fatal("verified digest must be preserved across subsequent handshakes")
	}
	if ic.IsPluginStaged(ep1, "p", "1.0", sha2) {
		t.Fatal("changed digest with same version must miss plugin cache")
	}
	ic.Observe(ep2, "b2", now)
	ic.Observe(ep1, "b1", now)
	ic.Observe(ep3, "b3", now)

	if ic.Len() != 2 {
		t.Fatalf("Len = %d, want 2", ic.Len())
	}
	if !ic.IsPluginStaged(ep1, "p", "1.0", sha1) {
		t.Fatal("ep1 should remain cached")
	}
	if !ic.Observe(ep1, "b1-restarted", now) {
		t.Fatal("expected restart detection when boot_instance_id changes")
	}
	if ic.IsPluginStaged(ep1, "p", "1.0", sha1) {
		t.Fatal("staged plugins must be cleared after restart")
	}
}

func TestSessionManualUpgradeMuxUnaryReuseAndFallback(t *testing.T) {
	psk := bytes.Repeat([]byte{0x63}, envelope.KeySize)
	base, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(psk, base)
	if err != nil {
		t.Fatal(err)
	}
	ep := envelope.MakeEndpointID(base, [envelope.WorkerSubIDSize]byte{0, 0, 0, 9})

	var httpUnaryCalls atomic.Int32
	var muxUnaryCalls atomic.Int32
	var dropMux atomic.Bool
	var channels sync.Map
	srvMuxCh := make(chan *mux.Session, 8)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Upgrade") != "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		raw, control, isDuplex := decodeTestDuplexControl(r, keys)
		if isDuplex && control.op == "duplex_open" && dropMux.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if isDuplex && handleTestHTTPDuplex(w, r, &channels, keys, ep, control, func(r *http.Request, tr mux.FrameTransport, codec *envelope.SessionCodec) {
			ms, mErr := mux.NewSession(tr, mux.Config{
				Role:  mux.RoleServer,
				Codec: codec,
				UnaryHandler: func(ctx context.Context, req map[string]any) (map[string]any, uint8, error) {
					muxUnaryCalls.Add(1)
					method, _ := ntlv.GetString(req, "method")
					return map[string]any{"status": "ok", "data": map[string]any{"via": "mux", "method": method}}, 0, nil
				},
			})
			if mErr != nil {
				return
			}
			srvMuxCh <- ms
			select {
			case <-r.Context().Done():
			case <-func() <-chan struct{} {
				ch := make(chan struct{})
				go func() {
					ms.Wait()
					close(ch)
				}()
				return ch
			}():
			}
			_ = ms.Close()
			ms.Wait()
		}) {
			return
		}

		hdr, plain, uErr := envelope.UnpackFrame(keys, raw, envelope.UnpackOptions{NowUnix: uint32(time.Now().Unix())})
		if uErr != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var respPlain []byte
		if hdr.Mode == envelope.ModeHandshake {
			respPlain, _ = handshake.EncodeResponse(&handshake.EndpointCapabilities{
				Status:         "ok",
				BootInstanceID: "boot-auto",
				Runtime:        handshake.RuntimeInfo{Language: "java", WorkerModel: "resident"},
				Capabilities: handshake.Capabilities{
					MemoryResident:   true,
					LocalCacheStore:  handshake.CacheCollectibleLoader,
					WebSocketUpgrade: true,
					ChunkedStreaming: true,
					StreamStaged:     true,
					HostTrack:        "test",
				},
			})
		} else {
			httpUnaryCalls.Add(1)
			reqMap, _ := ntlv.DecodeMap(plain)
			method, _ := ntlv.GetString(reqMap, "method")
			respPlain, _ = ntlv.EncodeMap(map[string]any{"status": "ok", "data": map[string]any{"via": "unary_http", "method": method}})
		}
		respNonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		respWire, _ := envelope.PackFrame(keys, envelope.Header{
			Mode: hdr.Mode, Flags: envelope.FlagResponse, CipherSuite: hdr.CipherSuite, EndpointID: ep, Nonce: respNonce, TraceID: hdr.TraceID,
		}, respPlain)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(respWire)
	}))
	defer srv.Close()

	mgr := NewManager()
	defer mgr.Close()
	sess, err := mgr.RegisterSite(SiteSpec{SiteID: "auto-upgrade", SiteBaseID: base, PSK: psk, Endpoint: srv.URL})
	if err != nil {
		t.Fatalf("RegisterSite: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// 1. Handshake stays on unary HTTP and OpenStream rejects implicit upgrades.
	if _, err := sess.Handshake(ctx); err != nil {
		t.Fatalf("Handshake: %v", err)
	}
	if sess.ActiveTransport() != handshake.TransportUnaryHTTP {
		t.Fatalf("ActiveTransport after Handshake = %s, want unary_http", sess.ActiveTransport())
	}
	if _, err := sess.OpenStream(ctx, "log.tail", nil); err == nil || !strings.Contains(err.Error(), ErrCodeStreamNotUpgraded) {
		t.Fatalf("OpenStream before manual upgrade = %v, want stream_not_upgraded", err)
	}
	if _, err := sess.UpgradeTransport(ctx, "auto"); err != nil {
		t.Fatalf("UpgradeTransport: %v", err)
	}
	if sess.ActiveTransport() != handshake.TransportHTTPDuplex {
		t.Fatalf("ActiveTransport after manual upgrade = %s, want %s", sess.ActiveTransport(), handshake.TransportHTTPDuplex)
	}

	// 2. Subsequent CallAPI reuses active mux session instead of falling back to HTTP unary.
	res, err := sess.CallAPI(ctx, "sys.env_probe", nil)
	if err != nil || res["via"] != "mux" {
		t.Fatalf("expected CallAPI via mux, got res=%v err=%v", res, err)
	}
	if muxUnaryCalls.Load() != 1 || httpUnaryCalls.Load() != 0 {
		t.Fatalf("unexpected call counters: mux=%d http=%d", muxUnaryCalls.Load(), httpUnaryCalls.Load())
	}

	// 3. When underlying stream drops unexpectedly, CallAPI seamlessly falls back to UnaryHTTP.
	var srvMux *mux.Session
	select {
	case srvMux = <-srvMuxCh:
	case <-ctx.Done():
		t.Fatal("expected server mux session")
	}
	_ = srvMux.Close()
	res2, err := sess.CallAPI(ctx, "sys.env_probe", nil)
	if err != nil || res2["via"] != "unary_http" {
		t.Fatalf("expected seamless fallback to unary_http, got res=%v err=%v", res2, err)
	}
	if sess.ActiveTransport() != handshake.TransportUnaryHTTP {
		t.Fatalf("ActiveTransport after stream drop = %s, want %s", sess.ActiveTransport(), handshake.TransportUnaryHTTP)
	}

	// 4. Handshake never implicitly re-upgrades; a manual reconnect uses the selected carrier.
	if _, err := sess.Handshake(ctx); err != nil {
		t.Fatalf("second Handshake: %v", err)
	}
	if sess.ActiveTransport() != handshake.TransportUnaryHTTP {
		t.Fatalf("ActiveTransport after re-Handshake = %s, want unary_http", sess.ActiveTransport())
	}
	if _, err := sess.OpenStream(ctx, "log.tail", nil); err != nil {
		t.Fatalf("OpenStream manual reconnect: %v", err)
	}
	if sess.ActiveTransport() != handshake.TransportHTTPDuplex {
		t.Fatalf("ActiveTransport after manual reconnect = %s, want %s", sess.ActiveTransport(), handshake.TransportHTTPDuplex)
	}
}

type testWSSrv struct{ conn *websocket.Conn }

func (w *testWSSrv) ReadFrame(ctx context.Context) ([]byte, error) {
	_, data, err := w.conn.Read(ctx)
	return data, err
}

func (w *testWSSrv) WriteFrame(ctx context.Context, frame []byte) error {
	return w.conn.Write(ctx, websocket.MessageBinary, frame)
}

func (w *testWSSrv) Close() error { return w.conn.Close(websocket.StatusNormalClosure, "done") }

func TestSessionPreferredSwitchAndCallAPIRestartReset(t *testing.T) {
	psk := bytes.Repeat([]byte{0x77}, envelope.KeySize)
	base, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatalf("DefaultSiteBaseID: %v", err)
	}
	keys, _ := envelope.DeriveKeys(psk, base)
	ep := envelope.MakeEndpointID(base, [envelope.WorkerSubIDSize]byte{0x09, 0x09, 0x09, 0x09})

	var bootMu sync.Mutex
	bootID := "boot-v1"
	var stageCount atomic.Int32
	var channels sync.Map

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-NNEP-Upgrade") != "" && strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close(websocket.StatusNormalClosure, "done")
			wsTr := &testWSSrv{conn: conn}
			codec, err := negotiateTestWSSession(r.Context(), wsTr, keys, ep)
			if err != nil {
				return
			}
			srvMux, err := mux.NewSession(wsTr, mux.Config{
				Role: mux.RoleServer, Codec: codec, IdleTimeout: 30 * time.Second,
			})
			if err != nil {
				return
			}
			defer srvMux.Close()
			srvMux.Wait()
			return
		}
		raw, control, isDuplex := decodeTestDuplexControl(r, keys)
		if isDuplex && handleTestHTTPDuplex(w, r, &channels, keys, ep, control, func(r *http.Request, tr mux.FrameTransport, codec *envelope.SessionCodec) {
			srvMux, err := mux.NewSession(tr, mux.Config{
				Role: mux.RoleServer, Codec: codec, IdleTimeout: 30 * time.Second,
			})
			if err != nil {
				return
			}
			go func() {
				<-r.Context().Done()
				_ = srvMux.Close()
			}()
			srvMux.Wait()
		}) {
			return
		}

		hdr, plain, err := envelope.UnpackFrame(keys, raw, envelope.UnpackOptions{NowUnix: uint32(time.Now().Unix())})
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		bootMu.Lock()
		curBoot := bootID
		bootMu.Unlock()
		var respPlain []byte
		if hdr.Mode == envelope.ModeHandshake {
			respPlain, _ = handshake.EncodeResponse(&handshake.EndpointCapabilities{
				Status:         "ok",
				BootInstanceID: curBoot,
				Runtime:        handshake.RuntimeInfo{Language: "nodejs", WorkerModel: "resident"},
				Capabilities: handshake.Capabilities{
					MemoryResident:   true,
					LocalCacheStore:  handshake.CacheVMContext,
					WebSocketUpgrade: true,
					ChunkedStreaming: true,
					StreamStaged:     stageCount.Load() > 0 && curBoot == "boot-v1",
					HostTrack:        "nodejs_http",
				},
			})
		} else {
			reqMap, _ := ntlv.DecodeMap(plain)
			op, _ := ntlv.GetString(reqMap, "op")
			if op == "transport_stage" {
				stageCount.Add(1)
				respPlain, _ = ntlv.EncodeMap(map[string]any{
					"status":           "ok",
					"boot_instance_id": curBoot,
					"stream_staged":    true,
				})
			} else {
				respPlain, _ = ntlv.EncodeMap(map[string]any{
					"status":           "ok",
					"boot_instance_id": curBoot,
					"data":             map[string]any{"ok": "1"},
				})
			}
		}
		respNonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		respWire, _ := envelope.PackFrame(keys, envelope.Header{
			Mode: hdr.Mode, Flags: envelope.FlagResponse, CipherSuite: hdr.CipherSuite, EndpointID: ep, Nonce: respNonce, TraceID: hdr.TraceID,
		}, respPlain)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(respWire)
	}))
	defer srv.Close()

	mgr := NewManager()
	defer mgr.Close()
	sess, err := mgr.RegisterSite(SiteSpec{SiteID: "switch-site", SiteBaseID: base, PSK: psk, Endpoint: srv.URL})
	if err != nil {
		t.Fatalf("RegisterSite: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Upgrade to http_duplex explicitly first.
	mode, err := sess.UpgradeTransport(ctx, handshake.TransportHTTPDuplex)
	if err != nil || mode != handshake.TransportHTTPDuplex {
		t.Fatalf("first UpgradeTransport(http_duplex) = %s, %v", mode, err)
	}
	if stageCount.Load() != 1 {
		t.Fatalf("stageCount = %d, want 1", stageCount.Load())
	}

	// Explicitly switch active transport to websocket while already upgraded.
	mode, err = sess.UpgradeTransport(ctx, handshake.TransportWebSocket)
	if err != nil || mode != handshake.TransportWebSocket {
		t.Fatalf("UpgradeTransport(websocket) switch = %s, %v", mode, err)
	}
	if sess.ActiveTransport() != handshake.TransportWebSocket {
		t.Fatalf("ActiveTransport after switch = %s, want websocket", sess.ActiveTransport())
	}

	// Simulate remote process restart observed via a regular CallAPI after mux drops.
	bootMu.Lock()
	bootID = "boot-v2"
	bootMu.Unlock()
	esRestart, ok := sess.(*endpointSession)
	if !ok {
		t.Fatalf("unexpected session type %T", sess)
	}
	esRestart.closeMux()
	if _, err := sess.CallAPI(ctx, "sys.env_probe", nil); err != nil {
		t.Fatalf("CallAPI after restart: %v", err)
	}
	if _, err := sess.OpenStream(ctx, "echo", nil); err == nil || !strings.Contains(err.Error(), ErrCodeStreamNotUpgraded) {
		t.Fatalf("OpenStream after CallAPI restart = %v, want stream_not_upgraded", err)
	}
	mode, err = sess.UpgradeTransport(ctx, handshake.TransportWebSocket)
	if err != nil || mode != handshake.TransportWebSocket {
		t.Fatalf("UpgradeTransport after restart = %s, %v", mode, err)
	}
	if stageCount.Load() != 2 {
		t.Fatalf("stageCount after restart re-upgrade = %d, want 2", stageCount.Load())
	}
}

func TestSessionUpgradeRefreshesStaleStagedExtension(t *testing.T) {
	psk := bytes.Repeat([]byte{0x71}, 32)
	base, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(psk, base)
	if err != nil {
		t.Fatal(err)
	}
	ep := envelope.MakeEndpointID(base, [envelope.WorkerSubIDSize]byte{0, 0, 0, 1})

	var stagedFresh atomic.Bool
	var unstageCount atomic.Int32
	var stageCount atomic.Int32
	var channels sync.Map

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, control, isDuplex := decodeTestDuplexControl(r, keys)
		if isDuplex && control.op == "duplex_open" && !stagedFresh.Load() {
			body := bytes.Repeat([]byte{0x33}, 758)
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(body)
			return
		}
		if isDuplex && handleTestHTTPDuplex(w, r, &channels, keys, ep, control, func(r *http.Request, tr mux.FrameTransport, codec *envelope.SessionCodec) {
			srvMux, mErr := mux.NewSession(tr, mux.Config{
				Role: mux.RoleServer, Codec: codec, IdleTimeout: 30 * time.Second,
			})
			if mErr != nil {
				return
			}
			go func() {
				<-r.Context().Done()
				_ = srvMux.Close()
			}()
			srvMux.Wait()
		}) {
			return
		}

		hdr, plain, uErr := envelope.UnpackFrame(keys, raw, envelope.UnpackOptions{
			ExpectResponse: false, NowUnix: uint32(time.Now().Unix()),
		})
		if uErr != nil {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		var respPlain []byte
		if hdr.Mode == envelope.ModeHandshake {
			respPlain, _ = handshake.EncodeResponse(&handshake.EndpointCapabilities{
				Status:         "ok",
				BootInstanceID: "boot-stale",
				Runtime:        handshake.RuntimeInfo{Language: "java", WorkerModel: "resident"},
				Capabilities: handshake.Capabilities{
					MemoryResident:   true,
					LocalCacheStore:  handshake.CacheCollectibleLoader,
					ChunkedStreaming: true,
					StreamStaged:     true,
					HostTrack:        "java_servlet",
				},
			})
		} else {
			reqMap, _ := ntlv.DecodeMap(plain)
			op, _ := ntlv.GetString(reqMap, "op")
			switch op {
			case "transport_unstage":
				unstageCount.Add(1)
				stagedFresh.Store(false)
				respPlain, _ = ntlv.EncodeMap(map[string]any{
					"status":           "ok",
					"boot_instance_id": "boot-stale",
					"stream_staged":    false,
				})
			case "transport_stage":
				stageCount.Add(1)
				stagedFresh.Store(true)
				respPlain, _ = ntlv.EncodeMap(map[string]any{
					"status":           "ok",
					"boot_instance_id": "boot-stale",
					"stream_staged":    true,
					"capabilities": map[string]any{
						"memory_resident":   true,
						"websocket_upgrade": false,
						"http2_trailers":    false,
						"chunked_streaming": true,
						"stream_staged":     true,
						"host_track":        "java_servlet",
					},
				})
			default:
				respPlain, _ = ntlv.EncodeMap(map[string]any{"status": "ok", "boot_instance_id": "boot-stale"})
			}
		}
		respNonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		respWire, _ := envelope.PackFrame(keys, envelope.Header{
			Mode: hdr.Mode, Flags: envelope.FlagResponse, CipherSuite: hdr.CipherSuite, EndpointID: ep, Nonce: respNonce, TraceID: hdr.TraceID,
		}, respPlain)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(respWire)
	}))
	defer srv.Close()

	mgr := NewManager()
	defer mgr.Close()
	sess, err := mgr.RegisterSite(SiteSpec{SiteID: "stale-java", SiteBaseID: base, PSK: psk, Endpoint: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	mode, err := sess.UpgradeTransport(ctx, "auto")
	if err != nil {
		t.Fatalf("UpgradeTransport with stale staged bridge failed: %v", err)
	}
	if mode != handshake.TransportHTTPDuplex || sess.ActiveTransport() != handshake.TransportHTTPDuplex {
		t.Fatalf("active transport = %s (returned %s), want http_duplex", sess.ActiveTransport(), mode)
	}
	if unstageCount.Load() != 1 || stageCount.Load() != 1 {
		t.Fatalf("expected 1 unstage + 1 restage, got unstage=%d stage=%d", unstageCount.Load(), stageCount.Load())
	}
}

type sessionWSFrameTransport struct {
	conn *websocket.Conn
}

func (t *sessionWSFrameTransport) ReadFrame(ctx context.Context) ([]byte, error) {
	msgType, data, err := t.conn.Read(ctx)
	if err != nil {
		return nil, err
	}
	if msgType != websocket.MessageBinary {
		return nil, io.ErrUnexpectedEOF
	}
	return data, nil
}

func (t *sessionWSFrameTransport) WriteFrame(ctx context.Context, wire []byte) error {
	return t.conn.Write(ctx, websocket.MessageBinary, wire)
}

func (t *sessionWSFrameTransport) Close() error {
	return t.conn.Close(websocket.StatusNormalClosure, "closed")
}

func TestSessionWSAndWSSEndpointUpgradeLifecycle(t *testing.T) {
	psk := bytes.Repeat([]byte{0x61}, envelope.KeySize)
	base, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(psk, base)
	if err != nil {
		t.Fatal(err)
	}
	ep := envelope.MakeEndpointID(base, [envelope.WorkerSubIDSize]byte{0, 0, 0, 9})

	newEndpointServer := func(useTLS bool) (*httptest.Server, string, string) {
		var staged atomic.Bool
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
				if r.Header.Get(carrier.UpgradeAuthHeader) == "" || !staged.Load() {
					w.WriteHeader(http.StatusForbidden)
					return
				}
				conn, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer conn.Close(websocket.StatusNormalClosure, "done")
				wsTr := &sessionWSFrameTransport{conn: conn}
				firstWire, err := wsTr.ReadFrame(r.Context())
				if err != nil {
					return
				}
				hdr, plain, err := envelope.UnpackFrame(keys, firstWire, envelope.UnpackOptions{
					ExpectResponse:     false,
					NowUnix:            uint32(time.Now().Unix()),
					SkipTimestampCheck: true,
				})
				if err != nil {
					return
				}
				if hdr.Mode == envelope.ModeHandshake {
					if _, sErr := handshake.DecodeSessionOpenRequest(plain); sErr == nil {
						codec, nErr := negotiateTestWSSessionFromWire(r.Context(), wsTr, keys, ep, firstWire)
						if nErr != nil {
							return
						}
						srvMux, err := mux.NewSession(wsTr, mux.Config{
							Role:  mux.RoleServer,
							Codec: codec,
							UnaryHandler: func(ctx context.Context, reqMap map[string]any) (map[string]any, uint8, error) {
								method, _ := ntlv.GetString(reqMap, "method")
								return map[string]any{
									"status":           "ok",
									"boot_instance_id": "boot-raw-ws",
									"data":             map[string]any{"via": "websocket", "method": method},
								}, 0, nil
							},
						})
						if err != nil {
							return
						}
						defer srvMux.Close()
						go func() {
							for {
								st, acceptErr := srvMux.AcceptStream(r.Context())
								if acceptErr != nil {
									return
								}
								go func(stream *mux.Stream) {
									defer stream.Close()
									body, _ := io.ReadAll(stream)
									_, _ = stream.Write(append([]byte("raw-ws-stream:"), body...))
									_ = stream.CloseWrite()
								}(st)
							}
						}()
						srvMux.Wait()
						return
					}
				}
				// Stateless unary over raw WS (e.g. transport_unstage during DowngradeTransport)
				reqMap, _ := ntlv.DecodeMap(plain)
				op, _ := ntlv.GetString(reqMap, "op")
				var respPlain []byte
				if op == "transport_unstage" {
					staged.Store(false)
					respPlain, _ = ntlv.EncodeMap(map[string]any{
						"status":           "ok",
						"boot_instance_id": "boot-raw-ws",
						"stream_staged":    false,
					})
				} else {
					respPlain, _ = ntlv.EncodeMap(map[string]any{"status": "ok", "boot_instance_id": "boot-raw-ws"})
				}
				respNonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
				respWire, _ := envelope.PackFrame(keys, envelope.Header{
					Mode: hdr.Mode, Flags: envelope.FlagResponse, CipherSuite: hdr.CipherSuite, EndpointID: ep, Nonce: respNonce, TraceID: hdr.TraceID,
				}, respPlain)
				_ = wsTr.WriteFrame(r.Context(), respWire)
				return
			}

			raw, err := io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			hdr, plain, err := envelope.UnpackFrame(keys, raw, envelope.UnpackOptions{
				ExpectResponse: false,
				NowUnix:        uint32(time.Now().Unix()),
			})
			if err != nil {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			var respPlain []byte
			if hdr.Mode == envelope.ModeHandshake {
				respPlain, _ = handshake.EncodeResponse(&handshake.EndpointCapabilities{
					Status:         "ok",
					BootInstanceID: "boot-raw-ws",
					Runtime:        handshake.RuntimeInfo{Language: "java", Version: "17.0.0", WorkerModel: "resident"},
					Capabilities: handshake.Capabilities{
						MemoryResident:   true,
						LocalCacheStore:  handshake.CacheCollectibleLoader,
						WebSocketUpgrade: true,
						StreamStaged:     staged.Load(),
						HostTrack:        "java_raw_ws",
					},
					BuiltinAPIs: []string{"sys.env_probe"},
				})
			} else {
				reqMap, _ := ntlv.DecodeMap(plain)
				op, _ := ntlv.GetString(reqMap, "op")
				switch op {
				case "transport_stage":
					staged.Store(true)
					respPlain, _ = ntlv.EncodeMap(map[string]any{
						"status":           "ok",
						"boot_instance_id": "boot-raw-ws",
						"stream_staged":    true,
						"capabilities": map[string]any{
							"memory_resident":   true,
							"websocket_upgrade": true,
							"http2_trailers":    false,
							"chunked_streaming": false,
							"stream_staged":     true,
							"host_track":        "java_raw_ws",
						},
					})
				case "transport_unstage":
					staged.Store(false)
					respPlain, _ = ntlv.EncodeMap(map[string]any{
						"status":           "ok",
						"boot_instance_id": "boot-raw-ws",
						"stream_staged":    false,
					})
				case "api.call":
					method, _ := ntlv.GetString(reqMap, "method")
					respPlain, _ = ntlv.EncodeMap(map[string]any{
						"status":           "ok",
						"boot_instance_id": "boot-raw-ws",
						"data":             map[string]any{"via": "unary_http", "method": method},
					})
				default:
					respPlain, _ = ntlv.EncodeMap(map[string]any{"status": "ok", "boot_instance_id": "boot-raw-ws"})
				}
			}
			respNonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
			respWire, _ := envelope.PackFrame(keys, envelope.Header{
				Mode: hdr.Mode, Flags: envelope.FlagResponse, CipherSuite: hdr.CipherSuite, EndpointID: ep, Nonce: respNonce, TraceID: hdr.TraceID,
			}, respPlain)
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(respWire)
		})

		if useTLS {
			srv := httptest.NewTLSServer(handler)
			caPEM := string(pem.EncodeToMemory(&pem.Block{
				Type:  "CERTIFICATE",
				Bytes: srv.Certificate().Raw,
			}))
			return srv, "wss://" + strings.TrimPrefix(srv.URL, "https://") + "/ws", caPEM
		}
		srv := httptest.NewServer(handler)
		return srv, "ws://" + strings.TrimPrefix(srv.URL, "http://") + "/ws", ""
	}

	for _, useTLS := range []bool{false, true} {
		name := "ws"
		if useTLS {
			name = "wss"
		}
		t.Run(name, func(t *testing.T) {
			srv, endpoint, caPEM := newEndpointServer(useTLS)
			defer srv.Close()

			mgr := NewManager()
			defer mgr.Close()
			sess, err := mgr.RegisterSite(SiteSpec{
				SiteID:     "site-" + name,
				SiteBaseID: base,
				PSK:        psk,
				Endpoint:   endpoint,
				TLSVerify:  useTLS,
				CACertPEM:  caPEM,
				Timeout:    5 * time.Second,
			})
			if err != nil {
				t.Fatalf("RegisterSite(%s): %v", endpoint, err)
			}

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			caps, err := sess.Handshake(ctx)
			if err != nil {
				t.Fatalf("Handshake(%s): %v", endpoint, err)
			}
			if !caps.Capabilities.WebSocketUpgrade || caps.Capabilities.HostTrack != "java_raw_ws" {
				t.Fatalf("unexpected capabilities: %+v", caps.Capabilities)
			}

			unaryRes, err := sess.CallAPI(ctx, "sys.env_probe", nil)
			if err != nil {
				t.Fatalf("CallAPI unary(%s): %v", endpoint, err)
			}
			if unaryRes["via"] != "unary_http" {
				t.Fatalf("expected unary_http before upgrade, got %+v", unaryRes)
			}

			mode, err := sess.UpgradeTransport(ctx, handshake.TransportWebSocket)
			if err != nil {
				t.Fatalf("UpgradeTransport(%s): %v", endpoint, err)
			}
			if mode != handshake.TransportWebSocket || sess.ActiveTransport() != handshake.TransportWebSocket {
				t.Fatalf("active transport = %s (mode=%s), want websocket", sess.ActiveTransport(), mode)
			}

			wsRes, err := sess.CallAPI(ctx, "sys.env_probe", nil)
			if err != nil {
				t.Fatalf("CallAPI websocket(%s): %v", endpoint, err)
			}
			if wsRes["via"] != "websocket" {
				t.Fatalf("expected websocket after upgrade, got %+v", wsRes)
			}

			st, err := sess.OpenStream(ctx, "log.tail", map[string]any{"file": "/tmp/app.log"})
			if err != nil {
				t.Fatalf("OpenStream(%s): %v", endpoint, err)
			}
			_, _ = st.Write([]byte("payload-" + name))
			_ = st.CloseWrite()
			got, err := io.ReadAll(st)
			if err != nil || string(got) != "raw-ws-stream:payload-"+name {
				t.Fatalf("stream response = %q err=%v", got, err)
			}

			if err := sess.DowngradeTransport(ctx); err != nil {
				t.Fatalf("DowngradeTransport(%s): %v", endpoint, err)
			}
			if sess.ActiveTransport() != handshake.TransportUnaryHTTP {
				t.Fatalf("active transport after downgrade = %s, want unary_http", sess.ActiveTransport())
			}
		})
	}
}

func TestDialMuxSessionEnforcesCarrierTimeout(t *testing.T) {
	psk := bytes.Repeat([]byte{0x62}, envelope.KeySize)
	base, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(psk, base)
	if err != nil {
		t.Fatal(err)
	}
	ep := envelope.MakeEndpointID(base, [envelope.WorkerSubIDSize]byte{0, 0, 0, 2})

	for _, delayStage := range []string{"session_open", "mux_hello"} {
		t.Run(delayStage, func(t *testing.T) {
			release := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
					conn, acceptErr := websocket.Accept(w, r, nil)
					if acceptErr != nil {
						return
					}
					defer conn.Close(websocket.StatusNormalClosure, "done")
					tr := &sessionWSFrameTransport{conn: conn}
					if delayStage == "session_open" {
						if _, readErr := tr.ReadFrame(r.Context()); readErr != nil {
							return
						}
						select {
						case <-release:
						case <-time.After(2 * time.Second):
						}
						return
					}
					codec, negotiateErr := negotiateTestWSSession(r.Context(), tr, keys, ep)
					if negotiateErr != nil {
						return
					}
					serverSess, sessionErr := mux.NewSession(tr, mux.Config{
						Role:  mux.RoleServer,
						Codec: codec,
						MuxHelloHandler: func(ctx context.Context, _ mux.MuxHello) (mux.MuxHello, error) {
							select {
							case <-release:
								return mux.DefaultControllerMuxHello(), nil
							case <-time.After(2 * time.Second):
								return mux.DefaultControllerMuxHello(), nil
							case <-ctx.Done():
								return mux.MuxHello{}, ctx.Err()
							}
						},
					})
					if sessionErr != nil {
						return
					}
					defer serverSess.Close()
					serverSess.Wait()
					return
				}

				raw, readErr := io.ReadAll(r.Body)
				if readErr != nil {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				hdr, _, unpackErr := envelope.UnpackFrame(keys, raw, envelope.UnpackOptions{
					ExpectResponse: false,
					NowUnix:        uint32(time.Now().Unix()),
				})
				if unpackErr != nil || hdr.Mode != envelope.ModeHandshake {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				respPlain, encodeErr := handshake.EncodeResponse(&handshake.EndpointCapabilities{
					Status:         "ok",
					BootInstanceID: "boot-carrier-timeout",
					Runtime:        handshake.RuntimeInfo{Language: "java", WorkerModel: "resident"},
					Capabilities: handshake.Capabilities{
						MemoryResident:   true,
						WebSocketUpgrade: true,
						StreamStaged:     true,
						HostTrack:        "test",
					},
				})
				if encodeErr != nil {
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				respNonce, nonceErr := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
				if nonceErr != nil {
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				respWire, packErr := envelope.PackFrame(keys, envelope.Header{
					Mode:        hdr.Mode,
					Flags:       envelope.FlagResponse,
					CipherSuite: hdr.CipherSuite,
					EndpointID:  ep,
					Nonce:       respNonce,
					TraceID:     hdr.TraceID,
				}, respPlain)
				if packErr != nil {
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				w.Header().Set("Content-Type", "application/octet-stream")
				_, _ = w.Write(respWire)
			}))
			defer srv.Close()

			mgr := NewManager()
			defer mgr.Close()
			sess, registerErr := mgr.RegisterSite(SiteSpec{
				SiteID:     "carrier-timeout-" + delayStage,
				SiteBaseID: base,
				PSK:        psk,
				Endpoint:   srv.URL,
				Timeout:    150 * time.Millisecond,
			})
			if registerErr != nil {
				t.Fatal(registerErr)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			started := time.Now()
			muxSess, _, ensureErr := sess.EnsureStreamSession(ctx, EnsureStreamOptions{
				PreferredMode:  handshake.TransportWebSocket,
				AllowAutoStage: false,
			})
			elapsed := time.Since(started)
			close(release)
			if muxSess != nil {
				_ = muxSess.Close()
			}
			if ensureErr == nil {
				t.Fatal("EnsureStreamSession succeeded while carrier exchange was delayed")
			}
			if !errors.Is(ensureErr, context.DeadlineExceeded) {
				t.Fatalf("EnsureStreamSession error = %v, want deadline exceeded", ensureErr)
			}
			if elapsed > time.Second {
				t.Fatalf("carrier attempt took %s, want timeout well before outer context deadline", elapsed)
			}
			if ctx.Err() != nil {
				t.Fatalf("outer context ended during per-carrier timeout: %v", ctx.Err())
			}
		})
	}
}

type blockingCloseTransport struct {
	closeEntered chan struct{}
	releaseClose chan struct{}
	closed       chan struct{}
	once         sync.Once
}

func (b *blockingCloseTransport) ReadFrame(ctx context.Context) ([]byte, error) {
	select {
	case <-b.closed:
		return nil, io.EOF
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (b *blockingCloseTransport) WriteFrame(ctx context.Context, wire []byte) error {
	select {
	case <-b.closed:
		return io.ErrClosedPipe
	case <-ctx.Done():
		return ctx.Err()
	default:
		return nil
	}
}

func (b *blockingCloseTransport) Close() error {
	b.once.Do(func() {
		close(b.closed)
		close(b.closeEntered)
		<-b.releaseClose
	})
	return nil
}

func TestSessionConcurrentReplaceDoesNotHoldMutexDuringClose(t *testing.T) {
	psk := bytes.Repeat([]byte{0x61}, 32)
	base, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(psk, base)
	if err != nil {
		t.Fatal(err)
	}
	ep := envelope.MakeEndpointID(base, [envelope.WorkerSubIDSize]byte{0, 0, 0, 1})

	mgr := NewManager()
	defer mgr.Close()
	sess, err := mgr.RegisterSite(SiteSpec{
		SiteID: "replace-site", SiteBaseID: base, PSK: psk, Endpoint: "http://127.0.0.1:1/unused",
	})
	if err != nil {
		t.Fatal(err)
	}

	firstTr := &blockingCloseTransport{
		closeEntered: make(chan struct{}),
		releaseClose: make(chan struct{}),
		closed:       make(chan struct{}),
	}
	firstMux, err := mux.NewSession(firstTr, mux.Config{Role: mux.RoleClient, Codec: makeDummyClientCodec(keys)})
	if err != nil {
		t.Fatal(err)
	}
	es, ok := sess.(*endpointSession)
	if !ok {
		t.Fatalf("unexpected session type %T", sess)
	}
	es.mu.Lock()
	es.muxSess = firstMux
	es.endpointID = ep
	es.activeMode = handshake.TransportWebSocket
	es.manualUpgraded = true
	es.mu.Unlock()

	replaceDone := make(chan struct{})
	go func() {
		mgr.handleBootstrap(ep, [8]byte{1, 2, 3, 4, 5, 6, 7, 8})
		close(replaceDone)
	}()

	select {
	case <-firstTr.closeEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("first session Close was not invoked during bootstrap reset")
	}

	activeCh := make(chan handshake.TransportMode, 1)
	go func() {
		activeCh <- sess.ActiveTransport()
	}()
	select {
	case mode := <-activeCh:
		if mode != handshake.TransportUnaryHTTP {
			t.Fatalf("ActiveTransport during reset close = %s, want unary_http", mode)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("ActiveTransport blocked on s.mu while old mux session was closing")
	}

	close(firstTr.releaseClose)
	select {
	case <-replaceDone:
	case <-time.After(2 * time.Second):
		t.Fatal("handleBootstrap did not finish after releasing Close")
	}
}

func TestCapabilitiesSnapshotConcurrencyNoRace(t *testing.T) {
	psk := bytes.Repeat([]byte{0x65}, 32)
	base, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	ep := envelope.MakeEndpointID(base, [envelope.WorkerSubIDSize]byte{0, 0, 0, 1})

	mgr := NewManager()
	defer mgr.Close()
	sess, err := mgr.RegisterSite(SiteSpec{
		SiteID: "caps-race", SiteBaseID: base, PSK: psk, Endpoint: "http://127.0.0.1:1/unused",
	})
	if err != nil {
		t.Fatal(err)
	}
	es, ok := sess.(*endpointSession)
	if !ok {
		t.Fatalf("unexpected session type %T", sess)
	}
	es.mu.Lock()
	es.caps = &handshake.EndpointCapabilities{
		Status:         "ok",
		BootInstanceID: "boot-0",
		Capabilities:   handshake.Capabilities{MemoryResident: true, StreamStaged: true},
		CachedPlugins:  []string{"diag@1.0"},
		BuiltinAPIs:    []string{"sys.env_probe"},
	}
	es.mu.Unlock()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := range 200 {
			es.observeEndpoint(ep, "boot-"+string(rune('a'+(i%26))), time.Now())
		}
	}()
	go func() {
		defer wg.Done()
		for range 200 {
			snap, capErr := sess.Capabilities(context.Background())
			if capErr != nil {
				t.Errorf("Capabilities: %v", capErr)
				return
			}
			_ = snap.BootInstanceID
			_ = snap.Capabilities.StreamStaged
			if len(snap.CachedPlugins) > 0 {
				snap.CachedPlugins[0] = "caller-mutated"
			}
		}
	}()
	wg.Wait()

	finalCaps, err := sess.Capabilities(context.Background())
	if err != nil {
		t.Fatalf("final Capabilities: %v", err)
	}
	if len(finalCaps.CachedPlugins) != 1 || finalCaps.CachedPlugins[0] != "diag@1.0" {
		t.Fatalf("caller mutation leaked into internal cached plugins: %#v", finalCaps.CachedPlugins)
	}
}

func TestReusedSessionRespectsPerCallContextTimeout(t *testing.T) {
	psk := bytes.Repeat([]byte{0x66}, envelope.KeySize)
	baseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(psk, baseID)
	if err != nil {
		t.Fatal(err)
	}
	endpointID := envelope.MakeEndpointID(baseID, [envelope.WorkerSubIDSize]byte{0, 0, 0, 1})

	var delay atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if d := time.Duration(delay.Load()); d > 0 {
			select {
			case <-time.After(d):
			case <-r.Context().Done():
				return
			}
		}
		wire, _ := io.ReadAll(r.Body)
		hdr, _, unpackErr := envelope.UnpackFrame(keys, wire, envelope.UnpackOptions{NowUnix: uint32(time.Now().Unix())})
		if unpackErr != nil {
			http.Error(w, unpackErr.Error(), http.StatusBadRequest)
			return
		}
		response, _ := handshake.EncodeResponse(&handshake.EndpointCapabilities{Status: "ok", Runtime: handshake.RuntimeInfo{Language: "go"}})
		nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		responseWire, _ := envelope.PackFrame(keys, envelope.Header{Mode: hdr.Mode, Flags: envelope.FlagResponse, CipherSuite: hdr.CipherSuite, EndpointID: endpointID, Nonce: nonce, TraceID: hdr.TraceID}, response)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(responseWire)
	}))
	defer srv.Close()

	mgr := NewManager()
	defer mgr.Close()

	first, err := mgr.RegisterSite(SiteSpec{SiteID: "timeout-reuse", SiteBaseID: baseID, PSK: psk, Endpoint: srv.URL, Timeout: 80 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.Handshake(context.Background()); err != nil {
		t.Fatalf("initial fast handshake: %v", err)
	}

	delay.Store(int64(180 * time.Millisecond))
	longCtx, cancelLong := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancelLong()
	if _, err := first.Handshake(longCtx); err != nil {
		t.Fatalf("reused session should respect 2s call deadline instead of initial 80ms timeout: %v", err)
	}

	shortCtx, cancelShort := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancelShort()
	if _, err := first.Handshake(shortCtx); err == nil {
		t.Fatal("expected short per-call deadline to time out")
	}
}

type blockingTestFrameTransport struct {
	closed chan struct{}
	once   sync.Once
}

func newBlockingTestFrameTransport() *blockingTestFrameTransport {
	return &blockingTestFrameTransport{closed: make(chan struct{})}
}

func (t *blockingTestFrameTransport) ReadFrame(ctx context.Context) ([]byte, error) {
	select {
	case <-t.closed:
		return nil, io.EOF
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (t *blockingTestFrameTransport) WriteFrame(_ context.Context, _ []byte) error {
	return nil
}

func (t *blockingTestFrameTransport) Close() error {
	t.once.Do(func() { close(t.closed) })
	return nil
}

func TestSharedTrafficProfileSitesIsolateBootstrapAndRemoval(t *testing.T) {
	sharedPSK := bytes.Repeat([]byte{0x7a}, 32)
	sharedBaseID, err := envelope.DefaultSiteBaseID(sharedPSK)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(sharedPSK, sharedBaseID)
	if err != nil {
		t.Fatal(err)
	}
	ep := envelope.MakeEndpointID(sharedBaseID, [envelope.WorkerSubIDSize]byte{0, 0, 0, 2})

	mgr := NewManager()
	defer mgr.Close()

	sessA, err := mgr.RegisterSite(SiteSpec{
		SiteID: "shared-site-a", SiteBaseID: sharedBaseID, PSK: sharedPSK, Endpoint: "http://127.0.0.1:1/a",
	})
	if err != nil {
		t.Fatalf("RegisterSite A: %v", err)
	}
	sessB, err := mgr.RegisterSite(SiteSpec{
		SiteID: "shared-site-b", SiteBaseID: sharedBaseID, PSK: sharedPSK, Endpoint: "http://127.0.0.1:1/b",
	})
	if err != nil {
		t.Fatalf("RegisterSite B: %v", err)
	}

	esA, okA := sessA.(*endpointSession)
	esB, okB := sessB.(*endpointSession)
	if !okA || !okB {
		t.Fatal("unexpected session concrete type")
	}

	muxA, err := mux.NewSession(newBlockingTestFrameTransport(), mux.Config{Role: mux.RoleClient, Codec: makeDummyClientCodec(keys)})
	if err != nil {
		t.Fatal(err)
	}
	defer muxA.Close()

	muxB, err := mux.NewSession(newBlockingTestFrameTransport(), mux.Config{Role: mux.RoleClient, Codec: makeDummyClientCodec(keys)})
	if err != nil {
		t.Fatal(err)
	}
	defer muxB.Close()

	esA.mu.Lock()
	esA.muxSess = muxA
	esA.activeMode = handshake.TransportWebSocket
	esA.mu.Unlock()

	esB.mu.Lock()
	esB.muxSess = muxB
	esB.activeMode = handshake.TransportWebSocket
	esB.mu.Unlock()

	esA.cfg.OnBootstrap(ep, [8]byte{9, 9, 9, 9, 9, 9, 9, 9})
	if sessA.ActiveTransport() != handshake.TransportUnaryHTTP {
		t.Fatalf("Site A ActiveTransport after its own bootstrap = %s, want unary_http", sessA.ActiveTransport())
	}
	if sessB.ActiveTransport() != handshake.TransportWebSocket {
		t.Fatalf("Site B ActiveTransport was disrupted by Site A bootstrap: got %s, want websocket", sessB.ActiveTransport())
	}

	muxA2, err := mux.NewSession(newBlockingTestFrameTransport(), mux.Config{Role: mux.RoleClient, Codec: makeDummyClientCodec(keys)})
	if err != nil {
		t.Fatal(err)
	}
	defer muxA2.Close()
	esA.mu.Lock()
	esA.muxSess = muxA2
	esA.activeMode = handshake.TransportWebSocket
	esA.mu.Unlock()

	mgr.RemoveSite("shared-site-b")
	mgr.handleBootstrap(ep, [8]byte{8, 8, 8, 8, 8, 8, 8, 8})
	if sessA.ActiveTransport() != handshake.TransportUnaryHTTP {
		t.Fatalf("Site A failed to reset via handleBootstrap after sibling Site B removal: got %s", sessA.ActiveTransport())
	}
}

func TestDistinctKnownWorkerBootstrapKeepsActiveMux(t *testing.T) {
	psk := bytes.Repeat([]byte{0x69}, envelope.KeySize)
	base, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(psk, base)
	if err != nil {
		t.Fatal(err)
	}
	workerOne := envelope.MakeEndpointID(base, [envelope.WorkerSubIDSize]byte{0, 0, 0, 1})
	workerTwo := envelope.MakeEndpointID(base, [envelope.WorkerSubIDSize]byte{0, 0, 0, 2})

	mgr := NewManager()
	defer mgr.Close()
	sess, err := mgr.RegisterSite(SiteSpec{
		SiteID: "worker-isolation", SiteBaseID: base, PSK: psk, Endpoint: "http://127.0.0.1:1/unused",
	})
	if err != nil {
		t.Fatal(err)
	}
	es, ok := sess.(*endpointSession)
	if !ok {
		t.Fatalf("unexpected session type %T", sess)
	}
	transport := newBlockingTestFrameTransport()
	activeMux, err := mux.NewSession(transport, mux.Config{Role: mux.RoleClient, Codec: makeDummyClientCodec(keys)})
	if err != nil {
		t.Fatal(err)
	}
	defer activeMux.Close()
	es.mu.Lock()
	es.endpointID = workerOne
	es.muxSess = activeMux
	es.activeMode = handshake.TransportWebSocket
	es.mu.Unlock()

	resetSessionOnBootstrap(es, workerTwo, [8]byte{1, 2, 3, 4, 5, 6, 7, 8}, time.Now())
	if es.MuxSession() != activeMux || sess.ActiveTransport() != handshake.TransportWebSocket {
		t.Fatalf("distinct worker bootstrap reset active mux: transport=%s", sess.ActiveTransport())
	}
	select {
	case <-transport.closed:
		t.Fatal("distinct worker bootstrap closed active mux transport")
	default:
	}
	if sess.EndpointID() != workerOne {
		t.Fatal("distinct worker bootstrap replaced active endpoint worker identity")
	}

	resetSessionOnBootstrap(es, workerOne, [8]byte{8, 7, 6, 5, 4, 3, 2, 1}, time.Now())
	if es.MuxSession() != nil || sess.ActiveTransport() != handshake.TransportUnaryHTTP {
		t.Fatalf("same worker bootstrap did not reset active mux: transport=%s", sess.ActiveTransport())
	}
	select {
	case <-transport.closed:
	case <-time.After(time.Second):
		t.Fatal("same worker bootstrap did not close active mux transport")
	}
}

func TestLimitedMuxCarrierRoutesOversizedRequestThroughUnaryChunkedFrame(t *testing.T) {
	psk := bytes.Repeat([]byte{0x6b}, envelope.KeySize)
	base, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(psk, base)
	if err != nil {
		t.Fatal(err)
	}
	ep := envelope.MakeEndpointID(base, [envelope.WorkerSubIDSize]byte{0, 0, 0, 8})
	profile := sessionLimitedHeaderProfile(t)

	var channels sync.Map
	serverMuxReady := make(chan *mux.Session, 4)
	var chunkMu sync.Mutex
	chunkBuffers := make(map[[8]byte]map[uint16][]byte)
	var chunkedFrames atomic.Int32
	var chunkedFinal atomic.Int32

	writeReply := func(w http.ResponseWriter, wire []byte) {
		encoded, encodeErr := traffic.EncodePayload(wire, profile.Response.Encoding)
		if encodeErr != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", profile.Response.ContentType)
		w.Header().Set(profile.Response.Carrier.FieldName, string(encoded))
		w.WriteHeader(profile.Response.StatusCode)
	}

	serveMux := func(req *http.Request, transport mux.FrameTransport, codec *envelope.SessionCodec) {
		serverMux, sessionErr := mux.NewSession(transport, mux.Config{
			Role:        mux.RoleServer,
			Codec:       codec,
			IdleTimeout: 30 * time.Second,
			UnaryHandler: func(_ context.Context, reqMap map[string]any) (map[string]any, uint8, error) {
				method, _ := ntlv.GetString(reqMap, "method")
				return map[string]any{
					"status":           "ok",
					"boot_instance_id": "boot-limited",
					"data":             map[string]any{"via": "mux", "method": method},
				}, 0, nil
			},
		})
		if sessionErr != nil {
			return
		}
		serverMuxReady <- serverMux
		go func() {
			for {
				stream, acceptErr := serverMux.AcceptStream(req.Context())
				if acceptErr != nil {
					return
				}
				go func(st *mux.Stream) {
					defer st.Close()
					body, _ := io.ReadAll(st)
					_, _ = st.Write(append([]byte("mux-echo:"), body...))
					_ = st.CloseWrite()
				}(stream)
			}
		}()
		go func() {
			<-req.Context().Done()
			_ = serverMux.Close()
		}()
		serverMux.Wait()
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != profile.Request.Method {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		wire, decodeErr := traffic.DecodePayload([]byte(r.Header.Get(profile.Request.Carrier.FieldName)), profile.Request.Encoding)
		if decodeErr != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if chID, batchSeq, _, upErr := envelope.UnpackDuplexUplinkHeader(keys, wire); upErr == nil {
			control := testDuplexControl{
				op:        "duplex_up",
				channel:   hex.EncodeToString(chID[:]),
				batchSeq:  batchSeq,
				rawFrames: append([]byte(nil), wire[envelope.DuplexUplinkHeaderSize:]...),
			}
			handleTestHTTPDuplex(w, r, &channels, keys, ep, control, nil)
			return
		}
		hdr, plain, unpackErr := envelope.UnpackFrame(keys, wire, envelope.UnpackOptions{
			ExpectResponse:     false,
			SkipTimestampCheck: true,
			NowUnix:            uint32(time.Now().Unix()),
		})
		if unpackErr != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if hdr.Mode == envelope.ModeUnaryRPC && hdr.Flags == envelope.FlagDuplex {
			control, controlErr := decodeLimitedDuplexOpen(plain, hdr)
			if controlErr != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			handleTestHTTPDuplex(w, r, &channels, keys, ep, control, serveMux)
			return
		}
		if hdr.Flags&envelope.FlagBootstrap != 0 {
			if len(plain) < bootstrap.StageHeadSize || string(plain[:5]) != bootstrap.BootstrapMagic || plain[5] != bootstrap.OpChunkedFrame {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			transferID := [8]byte{}
			copy(transferID[:], plain[8:16])
			index := binary.BigEndian.Uint16(plain[16:18])
			total := binary.BigEndian.Uint16(plain[18:20])
			chunkMu.Lock()
			buffer := chunkBuffers[transferID]
			if buffer == nil {
				buffer = make(map[uint16][]byte)
				chunkBuffers[transferID] = buffer
			}
			buffer[index] = append([]byte(nil), plain[bootstrap.StageHeadSize:]...)
			var assembled []byte
			if index+1 == total {
				for chunkIndex := range total {
					assembled = append(assembled, buffer[chunkIndex]...)
				}
				delete(chunkBuffers, transferID)
			}
			chunkMu.Unlock()
			chunkedFrames.Add(1)
			if index+1 < total {
				ack := []byte{'N', 'N', 'B', 'S', 5, 0, 0, 0}
				binary.BigEndian.PutUint16(ack[6:8], index+1)
				writeReply(w, sealSessionTestReply(t, keys, ep, hdr, bootstrap.FlagStageAck, ack))
				return
			}
			chunkedFinal.Add(1)
			innerHdr, innerPlain, innerErr := envelope.UnpackFrame(keys, assembled, envelope.UnpackOptions{
				ExpectResponse:     false,
				SkipTimestampCheck: true,
				NowUnix:            uint32(time.Now().Unix()),
			})
			if innerErr != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			reqMap, _ := ntlv.DecodeMap(innerPlain)
			method, _ := ntlv.GetString(reqMap, "method")
			respPlain, _ := ntlv.EncodeMap(map[string]any{
				"status":           "ok",
				"boot_instance_id": "boot-limited",
				"data":             map[string]any{"via": "unary_chunked", "method": method},
			})
			writeReply(w, sealSessionTestReply(t, keys, ep, innerHdr, envelope.FlagResponse, respPlain))
			return
		}
		if hdr.Mode == envelope.ModeHandshake {
			capsPlain, encodeErr := handshake.EncodeResponse(&handshake.EndpointCapabilities{
				Status:         "ok",
				BootInstanceID: "boot-limited",
				Runtime:        handshake.RuntimeInfo{Language: "nodejs", WorkerModel: "resident"},
				Capabilities: handshake.Capabilities{
					MemoryResident:   true,
					LocalCacheStore:  handshake.CacheVMContext,
					WebSocketUpgrade: false,
					ChunkedStreaming: true,
					StreamStaged:     true,
					HostTrack:        "nodejs_http",
				},
			})
			if encodeErr != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			writeReply(w, sealSessionTestReply(t, keys, ep, hdr, envelope.FlagResponse, capsPlain))
			return
		}
		reqMap, _ := ntlv.DecodeMap(plain)
		method, _ := ntlv.GetString(reqMap, "method")
		respPlain, _ := ntlv.EncodeMap(map[string]any{
			"status":           "ok",
			"boot_instance_id": "boot-limited",
			"stream_staged":    true,
			"data":             map[string]any{"via": "unary_http", "method": method},
		})
		writeReply(w, sealSessionTestReply(t, keys, ep, hdr, envelope.FlagResponse, respPlain))
	}))
	defer srv.Close()

	mgr := NewManager()
	defer mgr.Close()
	sess, err := mgr.RegisterSite(SiteSpec{
		SiteID:         "limited-mux",
		SiteBaseID:     base,
		PSK:            psk,
		Endpoint:       srv.URL,
		TrafficProfile: &profile,
		Timeout:        5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if _, err := sess.Handshake(ctx); err != nil {
		t.Fatalf("Handshake: %v", err)
	}
	mode, err := sess.UpgradeTransport(ctx, "auto")
	if err != nil || mode != handshake.TransportHTTPDuplex {
		t.Fatalf("UpgradeTransport = %s, %v", mode, err)
	}
	select {
	case srvMux := <-serverMuxReady:
		if srvMux == nil {
			t.Fatal("HTTPDuplex mux session was not established")
		}
	case <-ctx.Done():
		t.Fatal("HTTPDuplex mux session was not established")
	}
	activeClientMux := sess.MuxSession()
	if activeClientMux == nil || activeClientMux.CarrierMaxFrame() != 2048 {
		t.Fatalf("active mux carrier limit = %d, want 2048", activeClientMux.CarrierMaxFrame())
	}

	stream, err := sess.OpenStream(ctx, "test.echo", nil)
	if err != nil {
		t.Fatalf("OpenStream before oversized call: %v", err)
	}

	largeArgs := map[string]any{"blob": strings.Repeat("oversized-payload-", 600)}
	result, err := sess.CallAPI(ctx, "large.call", largeArgs)
	if err != nil {
		t.Fatalf("oversized CallAPI: %v", err)
	}
	if result["via"] != "unary_chunked" || chunkedFrames.Load() < 2 || chunkedFinal.Load() != 1 {
		t.Fatalf("oversized call result=%v chunks=%d final=%d", result, chunkedFrames.Load(), chunkedFinal.Load())
	}
	if sess.MuxSession() != activeClientMux || sess.ActiveTransport() != handshake.TransportHTTPDuplex {
		t.Fatalf("active mux was reset by chunked unary call: transport=%s", sess.ActiveTransport())
	}

	_, _ = stream.Write([]byte("still-alive"))
	_ = stream.CloseWrite()
	echo, err := io.ReadAll(stream)
	if err != nil || string(echo) != "mux-echo:still-alive" {
		t.Fatalf("mux stream after oversized call = %q, %v", echo, err)
	}

	smallResult, err := sess.CallAPI(ctx, "small.call", nil)
	if err != nil || smallResult["via"] != "mux" {
		t.Fatalf("small CallAPI after oversized call = %v, %v", smallResult, err)
	}
	if sess.MuxSession() != activeClientMux || sess.ActiveTransport() != handshake.TransportHTTPDuplex {
		t.Fatalf("active mux was not reused after oversized call: transport=%s", sess.ActiveTransport())
	}
}

func sessionLimitedHeaderProfile(t *testing.T) traffic.TrafficProfile {
	t.Helper()
	profile := traffic.DefaultTrafficProfile()
	profile.Request.Method = http.MethodGet
	profile.Request.ContentType = ""
	profile.Request.Carrier = traffic.CarrierSpec{Type: traffic.CarrierHeader, FieldName: "X-NNEP-Frame"}
	profile.Request.Encoding = traffic.EncodingBase64URL
	profile.Response.StatusCode = http.StatusOK
	profile.Response.ContentType = "text/plain; charset=utf-8"
	profile.Response.Carrier = traffic.CarrierSpec{Type: traffic.CarrierHeader, FieldName: "X-NNEP-Reply"}
	profile.Response.Encoding = traffic.EncodingBase64URL
	profile.Hash = ""
	if err := profile.Validate(); err != nil {
		t.Fatal(err)
	}
	return profile
}

func decodeLimitedDuplexOpen(plain []byte, hdr envelope.Header) (testDuplexControl, error) {
	controlMap, err := ntlv.DecodeMap(plain)
	if err != nil {
		return testDuplexControl{}, err
	}
	op, ok := ntlv.GetString(controlMap, "op")
	if !ok || op != "duplex_open" {
		return testDuplexControl{}, errors.New("missing duplex_open operation")
	}
	channel, ok := ntlv.GetString(controlMap, "channel")
	if !ok {
		return testDuplexControl{}, errors.New("missing duplex channel")
	}
	rawSuites, ok := ntlv.GetBytes(controlMap, "suites")
	if !ok || len(rawSuites) == 0 {
		return testDuplexControl{}, errors.New("missing duplex suites")
	}
	rawSalt, ok := ntlv.GetBytes(controlMap, "client_salt")
	if !ok || len(rawSalt) != envelope.SessionSaltSize {
		return testDuplexControl{}, errors.New("missing duplex client salt")
	}
	rawBinary, _ := ntlv.GetBool(controlMap, "raw_binary")
	control := testDuplexControl{header: hdr, op: op, channel: channel, rawBinary: rawBinary}
	copy(control.clientSalt[:], rawSalt)
	for _, raw := range rawSuites {
		control.suites = append(control.suites, envelope.CipherSuite(raw))
	}
	return control, nil
}

func sealSessionTestReply(t *testing.T, keys envelope.DerivedKeys, ep [envelope.EndpointIDSize]byte, request envelope.Header, flags uint8, plain []byte) []byte {
	t.Helper()
	nonce, err := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	if err != nil {
		t.Fatal(err)
	}
	wire, err := envelope.PackFrame(keys, envelope.Header{
		Mode:        request.Mode,
		Flags:       flags,
		CipherSuite: request.CipherSuite,
		EndpointID:  ep,
		Nonce:       nonce,
		TraceID:     request.TraceID,
	}, plain)
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

func TestEnsureStreamSessionAllowAutoStageAndCarrierCapacity(t *testing.T) {
	psk := bytes.Repeat([]byte{0x88}, envelope.KeySize)
	base, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	keys, _ := envelope.DeriveKeys(psk, base)
	ep := envelope.MakeEndpointID(base, [envelope.WorkerSubIDSize]byte{0, 0, 0, 5})

	var staged atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		hdr, _, uErr := envelope.UnpackFrame(keys, raw, envelope.UnpackOptions{NowUnix: uint32(time.Now().Unix())})
		if uErr != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		respPlain, _ := handshake.EncodeResponse(&handshake.EndpointCapabilities{
			Status:         "ok",
			BootInstanceID: "boot-ensure",
			Runtime:        handshake.RuntimeInfo{Language: "java", WorkerModel: "resident"},
			Capabilities: handshake.Capabilities{
				MemoryResident:   true,
				ChunkedStreaming: true,
				StreamStaged:     staged.Load(),
				HostTrack:        "java_servlet",
			},
		})
		nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		wire, _ := envelope.PackFrame(keys, envelope.Header{
			Mode: hdr.Mode, Flags: envelope.FlagResponse, CipherSuite: hdr.CipherSuite, EndpointID: ep, Nonce: nonce, TraceID: hdr.TraceID,
		}, respPlain)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(wire)
	}))
	defer srv.Close()

	mgr := NewManager()
	defer mgr.Close()

	// 1. AllowAutoStage=false on unstaged site -> ErrCodeProxyHopNotStaged
	sess, err := mgr.RegisterSite(SiteSpec{SiteID: "not-staged", SiteBaseID: base, PSK: psk, Endpoint: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = sess.EnsureStreamSession(context.Background(), EnsureStreamOptions{
		AllowAutoStage: false,
		RecordCooldown: false,
		RequireTunnel:  true,
	})
	if se, ok := errors.AsType[*SessionError](err); !ok || se.Code != ErrCodeProxyHopNotStaged {
		t.Fatalf("EnsureStreamSession(AllowAutoStage=false) err = %v, want %s", err, ErrCodeProxyHopNotStaged)
	}

	// 2. Non-body carrier (header <= 2048B) rejected when RequireTunnel=true with proxy_carrier_capacity_insufficient
	staged.Store(true)
	nonBodyProf := traffic.DefaultTrafficProfile()
	nonBodyProf.Request.Carrier = traffic.CarrierSpec{Type: traffic.CarrierHeader, FieldName: "X-Data"}
	nonBodyProf.Request.Encoding = traffic.EncodingBase64URL
	nonBodyProf, err = nonBodyProf.WithHash()
	if err != nil {
		t.Fatal(err)
	}
	nonBodySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := base64.RawURLEncoding.DecodeString(r.Header.Get("X-Data"))
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		hdr, _, uErr := envelope.UnpackFrame(keys, raw, envelope.UnpackOptions{NowUnix: uint32(time.Now().Unix())})
		if uErr != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		respPlain, _ := handshake.EncodeResponse(&handshake.EndpointCapabilities{
			Status:         "ok",
			BootInstanceID: "boot-nonbody",
			Runtime:        handshake.RuntimeInfo{Language: "java", WorkerModel: "resident"},
			Capabilities: handshake.Capabilities{
				MemoryResident:   true,
				ChunkedStreaming: true,
				StreamStaged:     true,
				HostTrack:        "java_servlet",
			},
		})
		nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		wire, _ := envelope.PackFrame(keys, envelope.Header{
			Mode: hdr.Mode, Flags: envelope.FlagResponse, CipherSuite: hdr.CipherSuite, EndpointID: ep, Nonce: nonce, TraceID: hdr.TraceID,
		}, respPlain)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(wire)
	}))
	defer nonBodySrv.Close()

	nbSess, err := mgr.RegisterSite(SiteSpec{
		SiteID:         "nonbody-hop",
		SiteBaseID:     base,
		PSK:            psk,
		Endpoint:       nonBodySrv.URL,
		TrafficProfile: &nonBodyProf,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = nbSess.EnsureStreamSession(context.Background(), EnsureStreamOptions{
		AllowAutoStage: false,
		RecordCooldown: false,
		RequireTunnel:  true,
	})
	if se, ok := errors.AsType[*SessionError](err); !ok || se.Code != carrier.ErrCodeCarrierCapacityTooSmall {
		t.Fatalf("EnsureStreamSession(non-body RequireTunnel) err = %v, want %s", err, carrier.ErrCodeCarrierCapacityTooSmall)
	}
}

func TestSessionHandshakeFallsBackAcrossTieredCipherSuites(t *testing.T) {
	psk := bytes.Repeat([]byte{0x7a}, envelope.KeySize)
	base, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(psk, base)
	if err != nil {
		t.Fatal(err)
	}
	ep := envelope.MakeEndpointID(base, [envelope.WorkerSubIDSize]byte{})

	startTieredServer := func(t *testing.T, serverSuites []envelope.CipherSuite) (*httptest.Server, func() []envelope.CipherSuite) {
		t.Helper()
		var (
			mu       sync.Mutex
			attempts []envelope.CipherSuite
		)
		suiteBytes := make([]byte, len(serverSuites))
		for i, suite := range serverSuites {
			suiteBytes[i] = byte(suite)
		}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, readErr := io.ReadAll(r.Body)
			if readErr != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			reqHdr, _, decodeErr := envelope.UnpackFrame(keys, raw, envelope.UnpackOptions{
				ExpectResponse:     false,
				NowUnix:            uint32(time.Now().Unix()),
				SkipTimestampCheck: true,
			})
			if decodeErr != nil {
				mu.Lock()
				attempts = append(attempts, 0)
				mu.Unlock()
				w.WriteHeader(http.StatusForbidden)
				return
			}
			mu.Lock()
			attempts = append(attempts, reqHdr.CipherSuite)
			mu.Unlock()
			hdr, plain, unpackErr := envelope.UnpackFrame(keys, raw, envelope.UnpackOptions{
				ExpectResponse: false,
				NowUnix:        uint32(time.Now().Unix()),
				Suites:         serverSuites,
			})
			if unpackErr != nil {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			var respPlain []byte
			if hdr.Mode == envelope.ModeHandshake {
				respPlain, unpackErr = handshake.EncodeResponse(&handshake.EndpointCapabilities{
					Status:         "ok",
					BootInstanceID: "tiered-boot",
					Runtime:        handshake.RuntimeInfo{Language: "java", Version: "1.8.0_342", WorkerModel: "resident"},
					Capabilities: handshake.Capabilities{
						MemoryResident: true,
						RuntimeTier:    handshake.RuntimeTierJava8,
						CipherSuites:   suiteBytes,
					},
				})
			} else {
				if _, mapErr := ntlv.DecodeMap(plain); mapErr != nil {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				respPlain, unpackErr = ntlv.EncodeMap(map[string]any{"status": "ok"})
			}
			if unpackErr != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			nonce, nonceErr := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
			if nonceErr != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			respWire, packErr := envelope.PackFrame(keys, envelope.Header{
				Mode:        hdr.Mode,
				Flags:       envelope.FlagResponse,
				CipherSuite: hdr.CipherSuite,
				EndpointID:  ep,
				Nonce:       nonce,
				TraceID:     hdr.TraceID,
			}, respPlain)
			if packErr != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(respWire)
		}))
		t.Cleanup(srv.Close)
		return srv, func() []envelope.CipherSuite {
			mu.Lock()
			defer mu.Unlock()
			return append([]envelope.CipherSuite(nil), attempts...)
		}
	}

	cases := []struct {
		name          string
		serverSuites  []envelope.CipherSuite
		clientRuntime string
		clientFlags   uint32
		wantSuite     envelope.CipherSuite
		wantAttempts  int
	}{
		{
			name:          "java8-gcm-only-falls-back-from-ctr-hmac",
			serverSuites:  []envelope.CipherSuite{envelope.SuiteAES128GCM},
			clientRuntime: "java",
			clientFlags:   0,
			wantSuite:     envelope.SuiteAES128GCM,
			wantAttempts:  2,
		},
		{
			name:          "java8-gcm-first-with-jdk8-flags",
			serverSuites:  []envelope.CipherSuite{envelope.SuiteAES128GCM},
			clientRuntime: "java",
			clientFlags:   envelope.RuntimeFlagJDK8Plus,
			wantSuite:     envelope.SuiteAES128GCM,
			wantAttempts:  1,
		},
		{
			name:          "java5-ctr-hmac-only-succeeds-first",
			serverSuites:  []envelope.CipherSuite{envelope.SuiteAES128CTRHMACSHA256},
			clientRuntime: "java",
			clientFlags:   0,
			wantSuite:     envelope.SuiteAES128CTRHMACSHA256,
			wantAttempts:  1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, getAttempts := startTieredServer(t, tc.serverSuites)
			mgr := NewManager()
			defer mgr.Close()
			sess, err := mgr.RegisterSite(SiteSpec{
				SiteID:       "tiered-" + tc.name,
				SiteBaseID:   base,
				PSK:          psk,
				Endpoint:     srv.URL,
				Runtime:      tc.clientRuntime,
				RuntimeFlags: tc.clientFlags,
				Timeout:      5 * time.Second,
			})
			if err != nil {
				t.Fatalf("RegisterSite: %v", err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			caps, err := sess.Handshake(ctx)
			if err != nil {
				t.Fatalf("Handshake: %v", err)
			}
			if caps.Runtime.Language != "java" || caps.Runtime.Version != "1.8.0_342" {
				t.Fatalf("unexpected runtime capabilities: %+v", caps.Runtime)
			}
			if got := sess.ActiveCipherSuite(); got != tc.wantSuite {
				t.Fatalf("ActiveCipherSuite = %s, want %s", got, tc.wantSuite)
			}
			attempts := getAttempts()
			if len(attempts) != tc.wantAttempts {
				t.Fatalf("handshake attempts = %v, want %d", attempts, tc.wantAttempts)
			}
			if attempts[len(attempts)-1] != tc.wantSuite {
				t.Fatalf("last handshake suite = %s, want %s", attempts[len(attempts)-1], tc.wantSuite)
			}
			if _, err := sess.CallAPI(ctx, "sys.env_probe", nil); err != nil {
				t.Fatalf("CallAPI after handshake: %v", err)
			}
			attempts = getAttempts()
			if len(attempts) != tc.wantAttempts+1 || attempts[len(attempts)-1] != tc.wantSuite {
				t.Fatalf("unary attempts = %v, want one additional %s", attempts, tc.wantSuite)
			}
		})
	}

	t.Run("wrong-psk-reports-authentication-rejection-after-all-candidates", func(t *testing.T) {
		srv, getAttempts := startTieredServer(t, []envelope.CipherSuite{envelope.SuiteAES128GCM})
		wrongPSK := bytes.Repeat([]byte{0x7b}, envelope.KeySize)
		wrongBase, err := envelope.DefaultSiteBaseID(wrongPSK)
		if err != nil {
			t.Fatal(err)
		}
		mgr := NewManager()
		defer mgr.Close()
		sess, err := mgr.RegisterSite(SiteSpec{
			SiteID:     "tiered-wrong-psk",
			SiteBaseID: wrongBase,
			PSK:        wrongPSK,
			Endpoint:   srv.URL,
			Runtime:    "java",
			Timeout:    5 * time.Second,
		})
		if err != nil {
			t.Fatalf("RegisterSite: %v", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err = sess.Handshake(ctx)
		if trErr, ok := errors.AsType[*carrier.TransportError](err); !ok || trErr.Code != carrier.TransportErrUnauthenticated || trErr.HTTPStatus != http.StatusForbidden {
			t.Fatalf("Handshake error = %v, want unauthenticated_response with HTTP 403", err)
		}
		if attempts := getAttempts(); len(attempts) != 2 {
			t.Fatalf("wrong PSK attempts = %v, want both CTR-HMAC and GCM probes", attempts)
		}
	})
}

func TestSessionBlobStageAndPluginPin(t *testing.T) {
	psk := bytes.Repeat([]byte{0x3c}, envelope.KeySize)
	base, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(psk, base)
	if err != nil {
		t.Fatal(err)
	}
	ep := envelope.MakeEndpointID(base, [envelope.WorkerSubIDSize]byte{0, 0, 0, 7})

	var (
		mu          sync.Mutex
		blobs       = make(map[string][]byte)
		aborted     []string
		uploadHits  atomic.Int32
		opHits      atomic.Int32
		failChunkAt = -1
		pinnedMap   = make(map[string]bool)
		execPinned  bool
		loadPinned  bool
	)

	handleRPC := func(path string, raw []byte) ([]byte, int) {
		if path == "/upload" {
			uploadHits.Add(1)
		} else {
			opHits.Add(1)
		}
		hdr, plain, uErr := envelope.UnpackFrame(keys, raw, envelope.UnpackOptions{
			ExpectResponse: false,
			NowUnix:        uint32(time.Now().Unix()),
		})
		if uErr != nil {
			return nil, http.StatusBadRequest
		}
		var respMap map[string]any
		var extraFlags uint8
		if hdr.Mode == envelope.ModeHandshake {
			rawCaps, _ := handshake.EncodeResponse(&handshake.EndpointCapabilities{
				Status:         "ok",
				BootInstanceID: "boot-blob-1",
				Runtime:        handshake.RuntimeInfo{Language: "dotnet", WorkerModel: "resident"},
				Capabilities: handshake.Capabilities{
					MemoryResident:  true,
					LocalCacheStore: handshake.CacheCollectibleALC,
					HostCtx:         true,
					BlobStage:       true,
					PluginPin:       true,
					HostID:          "host_boot-blob-1",
				},
			})
			respMap, _ = ntlv.DecodeMap(rawCaps)
		} else {
			reqMap, _ := ntlv.DecodeMap(plain)
			op, _ := ntlv.GetString(reqMap, "op")
			switch op {
			case "blob_begin":
				totalSize, _ := ntlv.GetInt64(reqMap, "total_size")
				id := "blob_0011223344556677"
				mu.Lock()
				blobs[id] = make([]byte, 0, totalSize)
				mu.Unlock()
				respMap = map[string]any{
					"status":           "ok",
					"boot_instance_id": "boot-blob-1",
					"blob_id":          id,
					"max_chunk_bytes":  int32(DefaultBlobChunkBytes),
				}
			case "blob_append":
				id, _ := ntlv.GetString(reqMap, "blob_id")
				offset, _ := ntlv.GetInt64(reqMap, "offset")
				chunk, _ := ntlv.GetBytes(reqMap, "chunk")
				mu.Lock()
				if failChunkAt >= 0 && int(offset) == failChunkAt {
					mu.Unlock()
					respMap = map[string]any{
						"status":           "error",
						"error_code":       "digest_mismatch",
						"error":            "injected chunk failure",
						"boot_instance_id": "boot-blob-1",
					}
					extraFlags = envelope.FlagError
					break
				}
				buf := blobs[id]
				buf = append(buf, chunk...)
				blobs[id] = buf
				ready := len(buf) == cap(buf)
				mu.Unlock()
				respMap = map[string]any{
					"status":           "ok",
					"boot_instance_id": "boot-blob-1",
					"blob_id":          id,
					"received_bytes":   int32(len(buf)),
					"ready":            ready,
				}
			case "blob_abort":
				id, _ := ntlv.GetString(reqMap, "blob_id")
				mu.Lock()
				_, existed := blobs[id]
				delete(blobs, id)
				aborted = append(aborted, id)
				mu.Unlock()
				respMap = map[string]any{
					"status":           "ok",
					"boot_instance_id": "boot-blob-1",
					"aborted":          existed,
				}
			case "plugin_load":
				id, _ := ntlv.GetString(reqMap, "plugin_id")
				p, _ := ntlv.GetBool(reqMap, "pinned")
				mu.Lock()
				pinnedMap[id] = p
				loadPinned = p
				mu.Unlock()
				respMap = map[string]any{
					"status":           "ok",
					"boot_instance_id": "boot-blob-1",
					"plugin_id":        id,
					"plugin_ver":       "1.0.0",
					"already_loaded":   false,
				}
			case "plugin_exec":
				id, _ := ntlv.GetString(reqMap, "plugin_id")
				if p, ok := ntlv.GetBool(reqMap, "pinned"); ok {
					mu.Lock()
					pinnedMap[id] = p
					execPinned = p
					mu.Unlock()
				}
				respMap = map[string]any{
					"status":           "ok",
					"boot_instance_id": "boot-blob-1",
					"plugin_id":        id,
					"plugin_ver":       "1.0.0",
					"data":             map[string]any{"ok": true},
				}
			case "plugin_pin":
				id, _ := ntlv.GetString(reqMap, "plugin_id")
				p, _ := ntlv.GetBool(reqMap, "pinned")
				mu.Lock()
				pinnedMap[id] = p
				mu.Unlock()
				respMap = map[string]any{
					"status":           "ok",
					"boot_instance_id": "boot-blob-1",
					"plugin_id":        id,
					"pinned":           p,
				}
			case "plugin_list":
				mu.Lock()
				details := []any{
					map[string]any{
						"plugin_id":  "dotnet.assembly",
						"plugin_ver": "1.0.0",
						"size":       int64(1024),
						"hits":       int64(2),
						"sha256":     "abcd",
						"pinned":     pinnedMap["dotnet.assembly"],
					},
				}
				mu.Unlock()
				respMap = map[string]any{
					"status":           "ok",
					"boot_instance_id": "boot-blob-1",
					"runtime":          "dotnet 8.0.0",
					"cache_mode":       "collectible_alc",
					"cache_count":      int32(1),
					"plugin_details":   details,
				}
			default:
				respMap = map[string]any{"status": "ok", "boot_instance_id": "boot-blob-1"}
			}
		}
		respPlain, _ := ntlv.EncodeMap(respMap)
		nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		respWire, _ := envelope.PackFrame(keys, envelope.Header{
			Mode:        hdr.Mode,
			Flags:       envelope.FlagResponse | extraFlags,
			CipherSuite: hdr.CipherSuite,
			EndpointID:  ep,
			Nonce:       nonce,
			TraceID:     hdr.TraceID,
		}, respPlain)
		return respWire, http.StatusOK
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		respWire, code := handleRPC(r.URL.Path, raw)
		if code != http.StatusOK {
			w.WriteHeader(code)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(respWire)
	}))
	defer srv.Close()

	mgr := NewManager()
	defer mgr.Close()
	sess, err := mgr.RegisterSite(SiteSpec{
		SiteID:        "blob-site",
		SiteBaseID:    base,
		PSK:           psk,
		Endpoint:      srv.URL + "/op",
		OperationURLs: []string{srv.URL + "/op"},
		UploadURLs:    []string{srv.URL + "/upload"},
	})
	if err != nil {
		t.Fatalf("RegisterSite: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. Multi-chunk UploadBlob routes via UploadURLs
	data := bytes.Repeat([]byte{0x5a}, 600*1024)
	blobID, err := sess.UploadBlob(ctx, data, nil, 600000)
	if err != nil {
		t.Fatalf("UploadBlob: %v", err)
	}
	if blobID != "blob_0011223344556677" {
		t.Fatalf("blobID = %q", blobID)
	}
	mu.Lock()
	gotBlob := blobs[blobID]
	mu.Unlock()
	if !bytes.Equal(gotBlob, data) {
		t.Fatalf("uploaded blob mismatch: got %d bytes, want %d", len(gotBlob), len(data))
	}
	if uploadHits.Load() != 4 || opHits.Load() != 0 {
		t.Fatalf("expected 4 upload requests (1 begin + 3 chunks) and 0 op requests, got upload=%d op=%d", uploadHits.Load(), opHits.Load())
	}

	// 2. Chunk failure invokes best-effort BlobAbort before returning error
	mu.Lock()
	failChunkAt = DefaultBlobChunkBytes
	aborted = nil
	mu.Unlock()
	if _, err := sess.UploadBlob(ctx, data, nil, 0); err == nil {
		t.Fatal("expected UploadBlob to fail on injected chunk error")
	}
	mu.Lock()
	gotAborted := append([]string(nil), aborted...)
	mu.Unlock()
	if !slices.Contains(gotAborted, "blob_0011223344556677") {
		t.Fatalf("expected BlobAbort on failed UploadBlob, got aborted=%v", gotAborted)
	}

	// 3. PluginLoad / InvokePlugin Pinned + PluginPin + PluginList
	if _, err := sess.PluginLoad(ctx, PluginLoadRequest{
		PluginID:  "dotnet.assembly",
		PluginVer: "1.0.0",
		Payload:   []byte("dll-bytes"),
		Pinned:    true,
	}); err != nil {
		t.Fatalf("PluginLoad: %v", err)
	}
	mu.Lock()
	lp := loadPinned
	mu.Unlock()
	if !lp {
		t.Fatal("expected PluginLoad to forward pinned=true")
	}

	pinResp, err := sess.PluginPin(ctx, "dotnet.assembly", false)
	if err != nil || pinResp.Pinned {
		t.Fatalf("PluginPin(false) = %+v, err=%v", pinResp, err)
	}
	if _, err := sess.InvokePlugin(ctx, PluginExecRequest{
		PluginID:  "dotnet.assembly",
		PluginVer: "1.0.0",
		Pinned:    true,
	}); err != nil {
		t.Fatalf("InvokePlugin(pinned=true): %v", err)
	}
	mu.Lock()
	epPin := execPinned
	mu.Unlock()
	if !epPin {
		t.Fatal("expected InvokePlugin to forward pinned=true")
	}

	listResp, err := sess.PluginList(ctx)
	if err != nil || len(listResp.Plugins) != 1 || !listResp.Plugins[0].Pinned {
		t.Fatalf("PluginList = %+v, err=%v", listResp, err)
	}
}

func TestObserveEndpointClearsHostIDOnBootChange(t *testing.T) {
	mgr := NewManager()
	defer mgr.Close()
	psk := bytes.Repeat([]byte{0x44}, envelope.KeySize)
	base, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	ep := envelope.MakeEndpointID(base, [envelope.WorkerSubIDSize]byte{0, 0, 0, 2})
	sess, err := mgr.RegisterSite(SiteSpec{
		SiteID: "host-reset", SiteBaseID: base, PSK: psk, Endpoint: "http://127.0.0.1:1/unused",
	})
	if err != nil {
		t.Fatal(err)
	}
	es, ok := sess.(*endpointSession)
	if !ok {
		t.Fatalf("unexpected session type %T", sess)
	}
	es.mu.Lock()
	es.endpointID = ep
	es.caps = &handshake.EndpointCapabilities{
		Status:         "ok",
		BootInstanceID: "boot-1",
		Capabilities: handshake.Capabilities{
			MemoryResident: true,
			HostCtx:        true,
			HostID:         "host-old",
			StreamStaged:   true,
		},
	}
	es.mu.Unlock()

	if cached := es.CachedCapabilities(); cached == nil || cached.Capabilities.HostID != "host-old" {
		t.Fatalf("expected cached HostID host-old, got %+v", cached)
	}

	es.observeEndpoint(ep, "boot-2", time.Now())

	cached := es.CachedCapabilities()
	if cached == nil {
		t.Fatal("expected non-nil CachedCapabilities after observeEndpoint")
	}
	if cached.BootInstanceID != "boot-2" {
		t.Fatalf("BootInstanceID = %q, want boot-2", cached.BootInstanceID)
	}
	if cached.Capabilities.HostID != "" {
		t.Fatalf("expected stale HostID cleared on BootInstanceID change, got %q", cached.Capabilities.HostID)
	}
	if cached.Capabilities.StreamStaged {
		t.Fatal("expected StreamStaged cleared on BootInstanceID change")
	}
}
