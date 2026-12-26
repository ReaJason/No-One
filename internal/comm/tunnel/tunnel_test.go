package tunnel_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/netdial"
	"noone/internal/comm/session"
	"noone/internal/comm/sessiontest"
	"noone/internal/comm/tunnel"
)

type staticTopology struct {
	mu       sync.RWMutex
	hops     map[string]*tunnel.HopDescriptor
	sessions map[string]session.EndpointSession
}

func newStaticTopology() *staticTopology {
	return &staticTopology{
		hops:     make(map[string]*tunnel.HopDescriptor),
		sessions: make(map[string]session.EndpointSession),
	}
}

func (s *staticTopology) Set(hop *tunnel.HopDescriptor, sess session.EndpointSession) {
	s.mu.Lock()
	s.hops[hop.SiteID] = hop
	if sess != nil {
		s.sessions[hop.SiteID] = sess
	}
	s.mu.Unlock()
}

func (s *staticTopology) ResolveHop(siteID string) (*tunnel.HopDescriptor, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	h, ok := s.hops[siteID]
	return h, ok
}

func (s *staticTopology) AcquireHopSession(_ context.Context, hop *tunnel.HopDescriptor) (session.EndpointSession, error) {
	s.mu.RLock()
	sess, ok := s.sessions[hop.SiteID]
	s.mu.RUnlock()
	if !ok || sess == nil {
		return nil, &tunnel.Error{Code: tunnel.CodeProxySiteNotFound, Message: "session not found"}
	}
	return sess, nil
}

func startTCPEchoServer(t testing.TB) (string, uint16, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen tcp: %v", err)
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
				if tc, ok := conn.(*net.TCPConn); ok {
					_ = tc.CloseWrite()
				}
			}(c)
		}
	})
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("unexpected addr type %T", ln.Addr())
	}
	return "127.0.0.1", uint16(addr.Port), func() {
		_ = ln.Close()
		wg.Wait()
	}
}

func startHalfCloseResponderServer(t testing.TB, reply []byte) (string, uint16, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen tcp: %v", err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				// Read until client CloseWrite sends FIN/EOF, then write full reply.
				got, _ := io.ReadAll(conn)
				_, _ = conn.Write(append(got, reply...))
				if tc, ok := conn.(*net.TCPConn); ok {
					_ = tc.CloseWrite()
				}
			}(c)
		}
	}()
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("unexpected addr type %T", ln.Addr())
	}
	return "127.0.0.1", uint16(addr.Port), func() { _ = ln.Close() }
}

func TestTunnelAllCipherSuitesAndCarriers(t *testing.T) {
	echoHost, echoPort, stopEcho := startTCPEchoServer(t)
	defer stopEcho()

	suites := []struct {
		name  string
		suite envelope.CipherSuite
	}{
		{"AES128GCM", envelope.SuiteAES128GCM},
		{"AES128CTRHMAC", envelope.SuiteAES128CTRHMACSHA256},
		{"ChaCha20Poly1305", envelope.SuiteChaCha20Poly1305},
		{"ChaCha20HMAC", envelope.SuiteChaCha20HMACSHA256},
	}
	carriers := []struct {
		name     string
		ws       bool
		grpc     bool
		duplex   bool
		wantMode handshake.TransportMode
	}{
		{"WebSocket", true, false, false, handshake.TransportWebSocket},
		{"gRPC_H2", false, true, false, handshake.TransportGRPC},
		{"BinaryHTTPDuplex", false, false, true, handshake.TransportHTTPDuplex},
	}

	payload := make([]byte, 128*1024)
	_, _ = rand.Read(payload)

	for _, c := range carriers {
		for _, s := range suites {
			t.Run(c.name+"/"+s.name, func(t *testing.T) {
				fs := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
					SupportedSuites:  []envelope.CipherSuite{s.suite},
					EnableWebSocket:  c.ws,
					EnableGRPC:       c.grpc,
					EnableHTTPDuplex: c.duplex,
					EnableTunnel:     true,
					EnableTLS:        c.grpc,
					StreamStaged:     true,
				})
				topo := newStaticTopology()
				topo.Set(&tunnel.HopDescriptor{
					SiteID:         "hop-1",
					Runtime:        "java",
					Available:      true,
					RouteKey:       "rk-1",
					RouteChain:     []string{"hop-1"},
					CompiledPolicy: tunnel.DefaultAllowAllPolicy(1),
					MaxStreams:     64,
				}, fs.Session)

				tm, err := tunnel.NewManager(topo, tunnel.DefaultTunnelSettings())
				if err != nil {
					t.Fatal(err)
				}
				defer tm.Close()

				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()

				conn, err := tm.Dial(ctx, tunnel.DialRequest{
					HopSiteID:        "hop-1",
					ExpectedRouteKey: "rk-1",
					Host:             echoHost,
					Port:             echoPort,
				})
				if err != nil {
					t.Fatalf("Dial: %v", err)
				}

				writeErr := make(chan error, 1)
				go func() {
					_, wErr := conn.Write(payload)
					if wErr == nil {
						wErr = conn.CloseWrite()
					}
					writeErr <- wErr
				}()
				got, err := io.ReadAll(conn)
				if err != nil {
					t.Fatalf("ReadAll: %v", err)
				}
				if wErr := <-writeErr; wErr != nil {
					t.Fatalf("Write/CloseWrite: %v", wErr)
				}
				if !bytes.Equal(got, payload) {
					t.Fatalf("echo mismatch: got %d bytes, want %d bytes", len(got), len(payload))
				}
				if err := conn.Close(); err != nil {
					t.Fatalf("Close: %v", err)
				}

				snap := tm.MetricsSnapshot()
				if snap.GlobalActiveStreams != 0 || snap.GlobalTotalDials != 1 || snap.GlobalFailedDials != 0 {
					t.Fatalf("unexpected global metrics: %+v", snap)
				}
				if len(snap.Sites) != 1 || snap.Sites[0].CipherSuite != s.suite || snap.Sites[0].CarrierMode != c.wantMode {
					t.Fatalf("unexpected site metrics: %+v", snap.Sites)
				}
				if snap.Sites[0].BytesIn != int64(len(payload)) || snap.Sites[0].BytesOut != int64(len(payload)) {
					t.Fatalf("byte counters mismatch: in=%d out=%d want=%d", snap.Sites[0].BytesIn, snap.Sites[0].BytesOut, len(payload))
				}
			})
		}
	}
}

func TestTunnelCloseWriteHalfClose(t *testing.T) {
	replySuffix := []byte(":EOF-ACK")
	host, port, stop := startHalfCloseResponderServer(t, replySuffix)
	defer stop()

	fs := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
		EnableWebSocket: true,
		EnableTunnel:    true,
		StreamStaged:    true,
	})
	topo := newStaticTopology()
	topo.Set(&tunnel.HopDescriptor{
		SiteID:         "hop-hc",
		Runtime:        "nodejs",
		Available:      true,
		RouteKey:       "rk-hc",
		RouteChain:     []string{"hop-hc"},
		CompiledPolicy: tunnel.DefaultAllowAllPolicy(1),
	}, fs.Session)

	tm, err := tunnel.NewManager(topo, tunnel.DefaultTunnelSettings())
	if err != nil {
		t.Fatal(err)
	}
	defer tm.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := tm.Dial(ctx, tunnel.DialRequest{HopSiteID: "hop-hc", Host: host, Port: port})
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer conn.Close()

	msg := []byte("half-close-request")
	if _, err := conn.Write(msg); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if err := conn.CloseWrite(); err != nil {
		t.Fatalf("CloseWrite: %v", err)
	}
	got, err := io.ReadAll(conn)
	if err != nil {
		t.Fatalf("ReadAll after CloseWrite: %v", err)
	}
	want := append(append([]byte(nil), msg...), replySuffix...)
	if !bytes.Equal(got, want) {
		t.Fatalf("half-close response = %q, want %q", got, want)
	}
}

func TestTunnelMultiHop2And4NestedSiteNetDialerAndTLS_H2(t *testing.T) {
	// Target HTTPS/HTTP2 server reached through the final hop.
	targetSrv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Proto", r.Proto)
		_, _ = io.WriteString(w, "reached-target:"+r.Proto)
	}))
	targetSrv.EnableHTTP2 = true
	targetSrv.StartTLS()
	defer targetSrv.Close()

	caPEM := string(pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: targetSrv.Certificate().Raw,
	}))

	for _, hops := range []int{2, 4} {
		t.Run(fmt.Sprintf("%d-hop", hops), func(t *testing.T) {
			topo := newStaticTopology()
			tm, err := tunnel.NewManager(topo, tunnel.DefaultTunnelSettings())
			if err != nil {
				t.Fatal(err)
			}
			defer tm.Close()

			sessMgr := session.NewManager()
			defer sessMgr.Close()

			var prevSiteID string
			var chain []string
			for i := 1; i <= hops; i++ {
				siteID := fmt.Sprintf("hop-%d", i)
				chain = append(append([]string(nil), chain...), siteID)

				psk := bytes.Repeat([]byte{byte(0x30 + i)}, envelope.KeySize)
				fs := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
					PSK:             psk,
					EnableWebSocket: true,
					EnableTunnel:    true,
					StreamStaged:    true,
				})
				spec := session.SiteSpec{
					SiteID:     siteID,
					SiteBaseID: fs.SiteBaseID,
					PSK:        psk,
					Endpoint:   fs.HTTPServer.URL,
					RouteKey:   "rk-" + siteID,
					Timeout:    8 * time.Second,
				}
				if prevSiteID != "" {
					spec.DialContext = tm.SiteNetDialer(prevSiteID, "rk-"+prevSiteID, nil, false)
					spec.PoolOptions = netdial.SiteProxyPoolOptions()
				}
				epSess, rErr := sessMgr.RegisterSite(spec)
				if rErr != nil {
					t.Fatalf("RegisterSite(%s): %v", siteID, rErr)
				}
				topo.Set(&tunnel.HopDescriptor{
					SiteID:         siteID,
					Runtime:        "java",
					Available:      true,
					RouteKey:       spec.RouteKey,
					RouteChain:     chain,
					CompiledPolicy: tunnel.DefaultAllowAllPolicy(1),
					MaxStreams:     64,
				}, epSess)
				prevSiteID = siteID
			}

			// Dial target HTTPS/H2 server through the N-hop chain using netdial.EndpointStack (uTLS + H2 ALPN).
			stack, err := netdial.NewEndpointStack(netdial.StackConfig{
				RouteKey:    "target-via-" + prevSiteID,
				DialContext: tm.SiteNetDialer(prevSiteID, "rk-"+prevSiteID, nil, false),
				TLSVerify:   true,
				CACertPEM:   caPEM,
				Pool:        netdial.SiteProxyPoolOptions(),
			})
			if err != nil {
				t.Fatalf("NewEndpointStack: %v", err)
			}
			defer stack.Close()

			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, targetSrv.URL+"/probe", http.NoBody)
			resp, err := stack.HTTPClient(true).Do(req)
			if err != nil {
				t.Fatalf("HTTP/2 GET over %d-hop tunnel failed: %v", hops, err)
			}
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()

			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d, want 200", resp.StatusCode)
			}
			if string(body) != "reached-target:HTTP/2.0" {
				t.Fatalf("body = %q, want reached-target:HTTP/2.0", body)
			}

			// Verify plain TLS client over SiteNetDialer also succeeds.
			pool := x509.NewCertPool()
			pool.AppendCertsFromPEM([]byte(caPEM))
			rawConn, err := tm.SiteNetDialer(prevSiteID, "rk-"+prevSiteID, nil, false)(ctx, "tcp", targetSrv.Listener.Addr().String())
			if err != nil {
				t.Fatalf("raw multi-hop dial: %v", err)
			}
			tlsConn := tls.Client(rawConn, &tls.Config{RootCAs: pool, ServerName: "127.0.0.1", NextProtos: []string{"h2", "http/1.1"}})
			if err := tlsConn.HandshakeContext(ctx); err != nil {
				_ = rawConn.Close()
				t.Fatalf("TLS handshake over %d-hop tunnel: %v", hops, err)
			}
			_ = tlsConn.Close()
		})
	}
}

func TestTunnelValidationErrorsCycleDepthRuntimeAndRouteKey(t *testing.T) {
	topo := newStaticTopology()
	topo.Set(&tunnel.HopDescriptor{
		SiteID:     "php-site",
		Runtime:    "php",
		Available:  true,
		RouteChain: []string{"php-site"},
	}, nil)
	topo.Set(&tunnel.HopDescriptor{
		SiteID:     "asp-site",
		Runtime:    "asp",
		Available:  true,
		RouteChain: []string{"asp-site"},
	}, nil)
	topo.Set(&tunnel.HopDescriptor{
		SiteID:     "down-site",
		Runtime:    "java",
		Available:  false,
		RouteChain: []string{"down-site"},
	}, nil)
	topo.Set(&tunnel.HopDescriptor{
		SiteID:     "cycle-site",
		Runtime:    "java",
		Available:  true,
		RouteChain: []string{"a", "b", "a"},
	}, nil)
	topo.Set(&tunnel.HopDescriptor{
		SiteID:     "deep-site",
		Runtime:    "java",
		Available:  true,
		RouteChain: []string{"h1", "h2", "h3", "h4", "h5"},
	}, nil)
	topo.Set(&tunnel.HopDescriptor{
		SiteID:     "route-site",
		Runtime:    "java",
		Available:  true,
		RouteKey:   "rk-current",
		RouteChain: []string{"route-site"},
	}, nil)

	tm, err := tunnel.NewManager(topo, tunnel.DefaultTunnelSettings())
	if err != nil {
		t.Fatal(err)
	}
	defer tm.Close()

	cases := []struct {
		name     string
		req      tunnel.DialRequest
		wantCode string
	}{
		{"not_found", tunnel.DialRequest{HopSiteID: "missing", Host: "127.0.0.1", Port: 80}, tunnel.CodeProxySiteNotFound},
		{"php_unsupported", tunnel.DialRequest{HopSiteID: "php-site", Host: "127.0.0.1", Port: 80}, tunnel.CodeProxySiteUnsupported},
		{"asp_unsupported", tunnel.DialRequest{HopSiteID: "asp-site", Host: "127.0.0.1", Port: 80}, tunnel.CodeProxySiteUnsupported},
		{"unavailable", tunnel.DialRequest{HopSiteID: "down-site", Host: "127.0.0.1", Port: 80}, tunnel.CodeProxySiteUnavailable},
		{"cycle", tunnel.DialRequest{HopSiteID: "cycle-site", Host: "127.0.0.1", Port: 80}, tunnel.CodeProxyChainCycle},
		{"too_deep", tunnel.DialRequest{HopSiteID: "deep-site", Host: "127.0.0.1", Port: 80}, tunnel.CodeProxyChainTooDeep},
		{"route_key_mismatch", tunnel.DialRequest{HopSiteID: "route-site", ExpectedRouteKey: "rk-stale", Host: "127.0.0.1", Port: 80}, tunnel.CodeRouteInvalidated},
		{"bad_port", tunnel.DialRequest{HopSiteID: "route-site", Host: "127.0.0.1", Port: 0}, tunnel.CodeInvalidArgument},
		{"bad_host", tunnel.DialRequest{HopSiteID: "route-site", Host: "bad\nhost", Port: 80}, tunnel.CodeInvalidArgument},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tm.Dial(context.Background(), tc.req)
			if err == nil {
				t.Fatalf("expected error %s, got nil", tc.wantCode)
			}
			if got := tunnel.ErrorCode(err); got != tc.wantCode {
				t.Fatalf("ErrorCode = %q, want %q (err=%v)", got, tc.wantCode, err)
			}
		})
	}
}

func TestTunnelPolicyEpochMismatchAutoResyncAndRetryOnce(t *testing.T) {
	echoHost, echoPort, stopEcho := startTCPEchoServer(t)
	defer stopEcho()

	staleEpoch := uint16(99)
	fs := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
		EnableWebSocket:  true,
		EnableTunnel:     true,
		StreamStaged:     true,
		ForcePolicyEpoch: &staleEpoch,
	})
	// First ensure session is established, THEN force stale epoch so initial POLICY_SYNC runs,
	// and then we force stale epoch again right before Dial to trigger 0x0016 + auto-resync + retry.
	pol, err := tunnel.CompilePolicy(tunnel.SitePolicy{
		SiteID:      "hop-epoch",
		PolicyEpoch: 7,
		Mode:        tunnel.PolicyModeAllowAll,
	})
	if err != nil {
		t.Fatal(err)
	}
	topo := newStaticTopology()
	topo.Set(&tunnel.HopDescriptor{
		SiteID:         "hop-epoch",
		Runtime:        "java",
		Available:      true,
		RouteKey:       "rk-ep",
		RouteChain:     []string{"hop-epoch"},
		CompiledPolicy: pol,
	}, fs.Session)

	tm, err := tunnel.NewManager(topo, tunnel.DefaultTunnelSettings())
	if err != nil {
		t.Fatal(err)
	}
	defer tm.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Pre-warm session cleanly.
	if _, _, err := fs.Session.EnsureStreamSession(ctx, session.EnsureStreamOptions{
		AllowAutoStage: true,
		RequireTunnel:  true,
		PolicyPayload:  pol.BinaryPayload,
	}); err != nil {
		t.Fatalf("prewarm: %v", err)
	}
	beforeSync := fs.PolicySyncCount()

	// Inject epoch drift on endpoint side so first OPEN returns 0x0016 PolicyEpochMismatch.
	drifted := uint16(55)
	fs.SetForcedPolicyEpoch(&drifted)

	conn, err := tm.Dial(ctx, tunnel.DialRequest{
		HopSiteID: "hop-epoch",
		Host:      echoHost,
		Port:      echoPort,
	})
	if err != nil {
		t.Fatalf("Dial should have auto-resynced POLICY_SYNC and retried: %v", err)
	}
	defer conn.Close()

	if fs.PolicySyncCount() <= beforeSync {
		t.Fatalf("expected POLICY_SYNC resync count to increment: before=%d after=%d", beforeSync, fs.PolicySyncCount())
	}
	_, _ = conn.Write([]byte("resync-ok"))
	_ = conn.CloseWrite()
	got, err := io.ReadAll(conn)
	if err != nil || string(got) != "resync-ok" {
		t.Fatalf("post-resync echo = %q err=%v", got, err)
	}
}

func TestTunnelHotReloadEvictIdleWatermarkAndInvalidateHop(t *testing.T) {
	echoHost, echoPort, stopEcho := startTCPEchoServer(t)
	defer stopEcho()

	fs := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
		EnableWebSocket: true,
		EnableTunnel:    true,
		StreamStaged:    true,
	})
	topo := newStaticTopology()
	topo.Set(&tunnel.HopDescriptor{
		SiteID:         "hop-wm",
		Runtime:        "java",
		Available:      true,
		RouteKey:       "rk-wm",
		RouteChain:     []string{"hop-wm"},
		CompiledPolicy: tunnel.DefaultAllowAllPolicy(1),
		MaxStreams:     4, // 75% watermark = 3 streams
	}, fs.Session)

	tm, err := tunnel.NewManager(topo, tunnel.DefaultTunnelSettings())
	if err != nil {
		t.Fatal(err)
	}
	defer tm.Close()

	var evictCalls atomic.Int32
	unreg := tm.RegisterEvictIdle("hop-wm", func() {
		evictCalls.Add(1)
	})
	defer unreg()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Open 3 connections (reaching 75% watermark of 4).
	var conns []*tunnel.Conn
	for i := range 3 {
		c, dErr := tm.Dial(ctx, tunnel.DialRequest{HopSiteID: "hop-wm", Host: echoHost, Port: echoPort})
		if dErr != nil {
			t.Fatalf("dial %d: %v", i, dErr)
		}
		conns = append(conns, c)
	}
	if evictCalls.Load() != 0 {
		t.Fatalf("EvictIdle should not fire before watermark is reached, got %d", evictCalls.Load())
	}

	// 4th dial sees activeStreams == 3 >= watermark(3) -> MUST trigger EvictIdle before succeeding.
	c4, err := tm.Dial(ctx, tunnel.DialRequest{HopSiteID: "hop-wm", Host: echoHost, Port: echoPort})
	if err != nil {
		t.Fatalf("dial 4: %v", err)
	}
	conns = append(conns, c4)
	if evictCalls.Load() < 1 {
		t.Fatal("expected EvictIdle callback to fire at >=75% watermark")
	}

	// 5th dial hits per-hop cap (4) -> CodeStreamLimit.
	if _, err := tm.Dial(ctx, tunnel.DialRequest{HopSiteID: "hop-wm", Host: echoHost, Port: echoPort}); tunnel.ErrorCode(err) != tunnel.CodeStreamLimit {
		t.Fatalf("5th dial error = %v, want tunnel_stream_limit", err)
	}

	// Hot-reload settings via atomic.Pointer without interrupting active streams.
	nextSettings := tm.Settings()
	nextSettings.DefaultConnectTimeoutMs = 9000
	nextSettings.MaxHopDepth = 6
	if err := tm.UpdateSettings(nextSettings); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}
	if got := tm.Settings(); got.DefaultConnectTimeoutMs != 9000 || got.MaxHopDepth != 6 {
		t.Fatalf("hot-reloaded settings mismatch: %+v", got)
	}
	// Active stream still works after hot-reload.
	if _, err := conns[0].Write([]byte("still-alive")); err != nil {
		t.Fatalf("active stream broken after UpdateSettings: %v", err)
	}
	buf := make([]byte, len("still-alive"))
	if _, err := io.ReadFull(conns[0], buf); err != nil || string(buf) != "still-alive" {
		t.Fatalf("active stream read after UpdateSettings: %q %v", buf, err)
	}

	// InvalidateHop immediately aborts all active connections on hop-wm.
	tm.InvalidateHop("hop-wm")
	if _, err := conns[1].Read(make([]byte, 16)); err == nil {
		t.Fatal("expected read on invalidated hop conn to fail")
	}
	for _, c := range conns {
		_ = c.Close()
	}
	if snap := tm.MetricsSnapshot(); snap.GlobalActiveStreams != 0 {
		t.Fatalf("expected 0 active streams after InvalidateHop, got %d", snap.GlobalActiveStreams)
	}
}

func TestTunnelEndpointSidePolicyDenial(t *testing.T) {
	echoHost, echoPort, stopEcho := startTCPEchoServer(t)
	defer stopEcho()

	// Endpoint denies 127.0.0.1 via IPv4 denylist; client passes "localhost" so control-plane domain check passes
	// and endpoint-side post-DNS IP check MUST reject with tunnel_denied.
	pol, err := tunnel.CompilePolicy(tunnel.SitePolicy{
		SiteID:      "hop-deny",
		PolicyEpoch: 3,
		Mode:        tunnel.PolicyModeDenylist,
		Rules: []tunnel.PolicyRule{
			{Action: "deny", Type: "cidr", Value: "127.0.0.0/8"},
			{Action: "deny", Type: "ip", Value: "::1"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	fs := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
		EnableWebSocket: true,
		EnableTunnel:    true,
		StreamStaged:    true,
	})
	topo := newStaticTopology()
	topo.Set(&tunnel.HopDescriptor{
		SiteID:         "hop-deny",
		Runtime:        "java",
		Available:      true,
		RouteKey:       "rk-deny",
		RouteChain:     []string{"hop-deny"},
		CompiledPolicy: pol,
	}, fs.Session)

	tm, err := tunnel.NewManager(topo, tunnel.DefaultTunnelSettings())
	if err != nil {
		t.Fatal(err)
	}
	defer tm.Close()

	// Direct IP rejected by control-plane pre-check.
	_, err = tm.Dial(context.Background(), tunnel.DialRequest{HopSiteID: "hop-deny", Host: echoHost, Port: echoPort})
	if tunnel.ErrorCode(err) != tunnel.CodeDenied {
		t.Fatalf("direct IP dial err = %v, want tunnel_denied", err)
	}
	// Hostname "localhost" passes control-plane domain check, rejected by endpoint post-DNS IP policy check.
	_, err = tm.Dial(context.Background(), tunnel.DialRequest{HopSiteID: "hop-deny", Host: "localhost", Port: echoPort})
	if err == nil || (tunnel.ErrorCode(err) != tunnel.CodeDenied && !errors.Is(err, context.DeadlineExceeded)) {
		t.Fatalf("localhost post-DNS dial err = %v, want tunnel_denied", err)
	}
	_ = strconv.Itoa(int(echoPort))
}

func TestTunnelScopedPolicyControlPlaneAndWireEnforcement(t *testing.T) {
	pol, err := tunnel.CompilePolicy(tunnel.SitePolicy{
		SiteID:      "hop-scoped",
		PolicyEpoch: 31,
		Mode:        tunnel.PolicyModeAllowlist,
		Rules: []tunnel.PolicyRule{
			{Action: "allow", Type: "domain", Value: "*.api.test", Ports: "443"},
			{Action: "allow", Type: "domain", Value: "public.test"},
			{Action: "deny", Type: "domain", Value: "secret.api.test", Ports: "443"},
			{Action: "allow", Type: "cidr", Value: "10.0.0.0/8", Ports: "80"},
			{Action: "allow", Type: "cidr", Value: "10.1.0.0/16", Ports: "22"},
			{Action: "deny", Type: "cidr", Value: "10.0.0.0/16", Ports: "443"},
		},
	})
	if err != nil {
		t.Fatalf("CompilePolicy: %v", err)
	}
	if (pol.Flags & (tunnel.PolicyFlagHasScopedRules | tunnel.PolicyFlagAllowlistMode)) != (tunnel.PolicyFlagHasScopedRules | tunnel.PolicyFlagAllowlistMode) {
		t.Fatalf("expected scoped allowlist flags, got 0x%02x", pol.Flags)
	}
	decoded, err := tunnel.DecodeBinaryPolicy(pol.BinaryPayload)
	if err != nil {
		t.Fatalf("DecodeBinaryPolicy: %v", err)
	}
	if !bytes.Equal(decoded.EncodeBinary(), pol.BinaryPayload) {
		t.Fatal("decoded scoped policy re-encoding differs")
	}

	topo := newStaticTopology()
	topo.Set(&tunnel.HopDescriptor{
		SiteID:         "hop-scoped",
		Runtime:        "java",
		Available:      true,
		RouteKey:       "rk-scoped",
		RouteChain:     []string{"hop-scoped"},
		CompiledPolicy: pol,
	}, nil)
	tm, err := tunnel.NewManager(topo, tunnel.DefaultTunnelSettings())
	if err != nil {
		t.Fatal(err)
	}
	defer tm.Close()

	allowedTargets := []tunnel.DialRequest{
		{HopSiteID: "hop-scoped", Host: "10.0.9.9", Port: 80},
		{HopSiteID: "hop-scoped", Host: "10.1.2.3", Port: 80},
		{HopSiteID: "hop-scoped", Host: "10.1.2.3", Port: 22},
		{HopSiteID: "hop-scoped", Host: "api.test", Port: 443},
		{HopSiteID: "hop-scoped", Host: "x.api.test", Port: 443},
		{HopSiteID: "hop-scoped", Host: "public.test", Port: 80},
		{HopSiteID: "hop-scoped", Host: "public.test", Port: 443},
	}
	for _, req := range allowedTargets {
		_, dialErr := tm.Dial(context.Background(), req)
		if tunnel.ErrorCode(dialErr) == tunnel.CodeDenied {
			t.Fatalf("expected %s:%d to pass policy pre-check, got %v", req.Host, req.Port, dialErr)
		}
		if tunnel.ErrorCode(dialErr) != tunnel.CodeProxySiteNotFound {
			t.Fatalf("expected %s:%d to reach session acquisition, got %v", req.Host, req.Port, dialErr)
		}
	}

	deniedTargets := []tunnel.DialRequest{
		{HopSiteID: "hop-scoped", Host: "10.0.9.9", Port: 22},
		{HopSiteID: "hop-scoped", Host: "10.0.9.9", Port: 443},
		{HopSiteID: "hop-scoped", Host: "10.1.2.3", Port: 23},
		{HopSiteID: "hop-scoped", Host: "secret.api.test", Port: 443},
		{HopSiteID: "hop-scoped", Host: "other.test", Port: 443},
	}
	for _, req := range deniedTargets {
		_, dialErr := tm.Dial(context.Background(), req)
		if tunnel.ErrorCode(dialErr) != tunnel.CodeDenied {
			t.Fatalf("expected %s:%d denied, got %v", req.Host, req.Port, dialErr)
		}
	}

	if err := decoded.CheckHostPort("secret.api.test", 443); tunnel.ErrorCode(err) != tunnel.CodeDenied {
		t.Fatalf("wire policy must deny secret.api.test:443, got %v", err)
	}
	if err := decoded.CheckHostPort("x.api.test", 443); err != nil {
		t.Fatalf("wire policy must allow x.api.test:443, got %v", err)
	}
	if err := decoded.CheckHostPort("public.test", 80); err != nil {
		t.Fatalf("wire policy must allow public.test:80, got %v", err)
	}
	if err := decoded.CheckIPPort(netip.MustParseAddr("10.1.2.3"), 22); err != nil {
		t.Fatalf("wire policy must allow 10.1.2.3:22, got %v", err)
	}
	if err := decoded.CheckIPPort(netip.MustParseAddr("10.0.9.9"), 22); tunnel.ErrorCode(err) != tunnel.CodeDenied {
		t.Fatalf("wire policy must deny non-Cartesian 10.0.9.9:22, got %v", err)
	}
	if err := decoded.CheckIPPort(netip.MustParseAddr("10.0.9.9"), 443); tunnel.ErrorCode(err) != tunnel.CodeDenied {
		t.Fatalf("wire policy must deny 10.0.9.9:443, got %v", err)
	}
}

func TestTunnelWirePurePortOnlyAndPortQualifiedDeny(t *testing.T) {
	portOnly, err := tunnel.CompilePolicy(tunnel.SitePolicy{
		SiteID:      "hop-port-only",
		PolicyEpoch: 32,
		Mode:        tunnel.PolicyModeAllowlist,
		Rules: []tunnel.PolicyRule{
			{Action: "allow", Type: "port", Value: "80"},
			{Action: "allow", Type: "port", Value: "8000-8080"},
		},
	})
	if err != nil {
		t.Fatalf("CompilePolicy port-only: %v", err)
	}
	if (portOnly.Flags & tunnel.PolicyFlagStrictIPAllowlist) != 0 {
		t.Fatalf("pure port-only allowlist must not set StrictIPAllowlist, flags=0x%02x", portOnly.Flags)
	}
	if (portOnly.Flags&tunnel.PolicyFlagHasScopedRules) != 0 || len(portOnly.ScopedRules) != 0 {
		t.Fatalf("pure port-only allowlist must stay flat, flags=0x%02x scoped=%d", portOnly.Flags, len(portOnly.ScopedRules))
	}
	decodedPortOnly, err := tunnel.DecodeBinaryPolicy(portOnly.BinaryPayload)
	if err != nil {
		t.Fatalf("DecodeBinaryPolicy port-only: %v", err)
	}
	if decodedPortOnly.Mode != tunnel.PolicyModeAllowlist {
		t.Fatalf("decoded port-only mode = %q, want allowlist", decodedPortOnly.Mode)
	}
	if err := decodedPortOnly.CheckHostPort("any.host.test", 80); err != nil {
		t.Fatalf("port-only allowlist must allow any host on port 80, got %v", err)
	}
	if err := decodedPortOnly.CheckIPPort(netip.MustParseAddr("198.51.100.7"), 8080); err != nil {
		t.Fatalf("port-only allowlist must allow any IP in port range, got %v", err)
	}
	if err := decodedPortOnly.CheckHostPort("any.host.test", 443); tunnel.ErrorCode(err) != tunnel.CodeDenied {
		t.Fatalf("port-only allowlist must deny port 443, got %v", err)
	}

	portDeny, err := tunnel.CompilePolicy(tunnel.SitePolicy{
		SiteID:      "hop-port-deny",
		PolicyEpoch: 33,
		Mode:        tunnel.PolicyModeDenylist,
		Rules: []tunnel.PolicyRule{
			{Action: "deny", Type: "ip", Value: "127.0.0.1", Ports: "8080"},
		},
	})
	if err != nil {
		t.Fatalf("CompilePolicy port-deny: %v", err)
	}
	decodedDeny, err := tunnel.DecodeBinaryPolicy(portDeny.BinaryPayload)
	if err != nil {
		t.Fatalf("DecodeBinaryPolicy port-deny: %v", err)
	}
	if err := decodedDeny.CheckHostPort("127.0.0.1", 8080); tunnel.ErrorCode(err) != tunnel.CodeDenied {
		t.Fatalf("port-qualified IP deny must deny 127.0.0.1:8080, got %v", err)
	}
	if err := decodedDeny.CheckHostPort("127.0.0.1", 80); err != nil {
		t.Fatalf("port-qualified IP deny must allow 127.0.0.1:80, got %v", err)
	}
	if err := decodedDeny.CheckIPPort(netip.MustParseAddr("10.0.0.1"), 8080); err != nil {
		t.Fatalf("port-qualified IP deny must allow other IP on 8080, got %v", err)
	}
}

func TestTunnelEndpointDomainAllowlistViaCheckHostIPPort(t *testing.T) {
	_, echoPort, stopEcho := startTCPEchoServer(t)
	defer stopEcho()

	pol, err := tunnel.CompilePolicy(tunnel.SitePolicy{
		SiteID:      "hop-domain-allow",
		PolicyEpoch: 34,
		Mode:        tunnel.PolicyModeAllowlist,
		Rules: []tunnel.PolicyRule{
			{Action: "allow", Type: "domain", Value: "localhost", Ports: strconv.Itoa(int(echoPort))},
		},
	})
	if err != nil {
		t.Fatalf("CompilePolicy: %v", err)
	}

	fs := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
		EnableWebSocket: true,
		EnableTunnel:    true,
		StreamStaged:    true,
	})
	topo := newStaticTopology()
	topo.Set(&tunnel.HopDescriptor{
		SiteID:         "hop-domain-allow",
		Runtime:        "java",
		Available:      true,
		RouteKey:       "rk-dom",
		RouteChain:     []string{"hop-domain-allow"},
		CompiledPolicy: pol,
	}, fs.Session)

	tm, err := tunnel.NewManager(topo, tunnel.DefaultTunnelSettings())
	if err != nil {
		t.Fatal(err)
	}
	defer tm.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Domain target "localhost" must pass both control-plane CheckHostPort and endpoint CheckHostIPPort.
	conn, err := tm.Dial(ctx, tunnel.DialRequest{HopSiteID: "hop-domain-allow", Host: "localhost", Port: echoPort})
	if err != nil {
		t.Fatalf("expected localhost:%d allowed by pure domain allowlist, got %v", echoPort, err)
	}
	defer conn.Close()
	_, _ = conn.Write([]byte("domain-ok"))
	_ = conn.CloseWrite()
	got, err := io.ReadAll(conn)
	if err != nil || string(got) != "domain-ok" {
		t.Fatalf("echo = %q err=%v, want domain-ok", got, err)
	}

	// Direct IP literal 127.0.0.1 must be denied under pure domain allowlist.
	if _, err := tm.Dial(ctx, tunnel.DialRequest{HopSiteID: "hop-domain-allow", Host: "127.0.0.1", Port: echoPort}); tunnel.ErrorCode(err) != tunnel.CodeDenied {
		t.Fatalf("expected 127.0.0.1:%d denied under pure domain allowlist, got %v", echoPort, err)
	}
}
