package tunnelproxy_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"noone/internal/comm/session"
	"noone/internal/comm/sessiontest"
	"noone/internal/comm/tunnel"
	"noone/internal/store"
	"noone/internal/tunnelproxy"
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

func setupSingleHop(t *testing.T, siteID string, policy *tunnel.CompiledPolicy) (*staticTopology, *tunnel.Manager, *tunnelproxy.Manager) {
	t.Helper()
	fs := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
		EnableWebSocket: true,
		EnableTunnel:    true,
		StreamStaged:    true,
	})
	if policy == nil {
		policy = tunnel.DefaultAllowAllPolicy(1)
	}
	topo := newStaticTopology()
	topo.Set(&tunnel.HopDescriptor{
		SiteID:         siteID,
		Runtime:        "java",
		Available:      true,
		RouteKey:       "rk-" + siteID,
		RouteChain:     []string{siteID},
		CompiledPolicy: policy,
		MaxStreams:     64,
	}, fs.Session)

	tm, err := tunnel.NewManager(topo, tunnel.DefaultTunnelSettings())
	if err != nil {
		t.Fatalf("tunnel.NewManager: %v", err)
	}
	pm := tunnelproxy.NewManager(tm)
	t.Cleanup(func() {
		_ = pm.Close()
		tm.Close()
	})
	return topo, tm, pm
}

func startTCPEchoServer(t testing.TB, network, addr string) (string, uint16, func()) {
	t.Helper()
	ln, err := net.Listen(network, addr)
	if err != nil {
		t.Fatalf("listen %s %s: %v", network, addr, err)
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
	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("unexpected addr type %T", ln.Addr())
	}
	return tcpAddr.IP.String(), uint16(tcpAddr.Port), func() {
		_ = ln.Close()
		wg.Wait()
	}
}

func startHalfCloseResponderServer(t testing.TB, suffix []byte) (string, uint16, func()) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen tcp4: %v", err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				got, _ := io.ReadAll(conn)
				_, _ = conn.Write(append(got, suffix...))
				if tc, ok := conn.(*net.TCPConn); ok {
					_ = tc.CloseWrite()
				}
			}(c)
		}
	}()
	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("unexpected addr type %T", ln.Addr())
	}
	return "127.0.0.1", uint16(tcpAddr.Port), func() { _ = ln.Close() }
}

func defaultProxyConfig(id, outletSiteID, host string, port int) store.TunnelProxy {
	return store.TunnelProxy{
		ID:                   id,
		Name:                 "test-" + id,
		OutletSiteID:         outletSiteID,
		ListenHost:           host,
		ListenPort:           port,
		ConnectTimeoutMS:     10000,
		IdleTimeoutMS:        60000,
		MaxConcurrentStreams: 32,
	}
}

func socks5ConnectRaw(t *testing.T, proxyAddr string, atyp byte, addrBytes []byte, port uint16, extraPayload []byte) (net.Conn, byte) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", proxyAddr, 5*time.Second)
	if err != nil {
		t.Fatalf("dial proxy %s: %v", proxyAddr, err)
	}
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))

	if _, err := conn.Write([]byte{0x05, 0x01, 0x00}); err != nil {
		conn.Close()
		t.Fatalf("write method negotiation: %v", err)
	}
	var mReply [2]byte
	if _, err := io.ReadFull(conn, mReply[:]); err != nil {
		conn.Close()
		t.Fatalf("read method reply: %v", err)
	}
	if mReply != [2]byte{0x05, 0x00} {
		conn.Close()
		t.Fatalf("method reply = %x, want 0500", mReply)
	}

	req := make([]byte, 0, 4+len(addrBytes)+2+len(extraPayload))
	req = append(req, 0x05, 0x01, 0x00, atyp)
	req = append(req, addrBytes...)
	var pBuf [2]byte
	binary.BigEndian.PutUint16(pBuf[:], port)
	req = append(req, pBuf[:]...)
	req = append(req, extraPayload...)

	if _, err := conn.Write(req); err != nil {
		conn.Close()
		t.Fatalf("write socks5 request: %v", err)
	}

	var reply [10]byte
	if _, err := io.ReadFull(conn, reply[:]); err != nil {
		conn.Close()
		t.Fatalf("read socks5 reply: %v", err)
	}
	if reply[0] != 0x05 || reply[2] != 0x00 {
		conn.Close()
		t.Fatalf("malformed socks5 reply %x", reply)
	}
	_ = conn.SetDeadline(time.Time{})
	return conn, reply[1]
}

func waitUntil(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func siteActiveStreams(tm *tunnel.Manager, siteID string) int64 {
	for _, s := range tm.MetricsSnapshot().Sites {
		if s.SiteID == siteID {
			return s.ActiveStreams
		}
	}
	return 0
}

func siteTotalDials(tm *tunnel.Manager, siteID string) int64 {
	for _, s := range tm.MetricsSnapshot().Sites {
		if s.SiteID == siteID {
			return s.TotalDials
		}
	}
	return 0
}

func TestLoopbackEnforcementAndListenConflict(t *testing.T) {
	_, _, pm := setupSingleHop(t, "site-loop", nil)

	invalidHosts := []string{
		"",
		"localhost",
		"0.0.0.0",
		"::",
		"192.168.1.10",
		"127.0.0.2",
		"example.com",
		" 127.0.0.1 ",
		"[::1]",
	}
	for _, host := range invalidHosts {
		cfg := defaultProxyConfig("p-bad", "site-loop", host, 0)
		_, err := pm.Start(context.Background(), cfg)
		if !errors.Is(err, tunnelproxy.ErrInvalidListenHost) {
			t.Fatalf("host %q: err = %v, want ErrInvalidListenHost", host, err)
		}
	}

	// 127.0.0.1 with ephemeral port 0
	st4, err := pm.Start(context.Background(), defaultProxyConfig("p-v4", "site-loop", "127.0.0.1", 0))
	if err != nil {
		t.Fatalf("Start 127.0.0.1: %v", err)
	}
	if !st4.Running || st4.BoundPort <= 0 || st4.ListenAddr != net.JoinHostPort("127.0.0.1", strconv.Itoa(st4.BoundPort)) {
		t.Fatalf("unexpected IPv4 status: %+v", st4)
	}

	// Listen conflict on already bound port returns ErrListenConflict
	_, err = pm.Start(context.Background(), defaultProxyConfig("p-conflict", "site-loop", "127.0.0.1", st4.BoundPort))
	if !errors.Is(err, tunnelproxy.ErrListenConflict) {
		t.Fatalf("duplicate bind err = %v, want ErrListenConflict", err)
	}

	// ::1 with ephemeral port 0
	if ln6, err6 := net.Listen("tcp6", "[::1]:0"); err6 == nil {
		_ = ln6.Close()
		st6, err := pm.Start(context.Background(), defaultProxyConfig("p-v6", "site-loop", "::1", 0))
		if err != nil {
			t.Fatalf("Start ::1: %v", err)
		}
		if !st6.Running || st6.BoundPort <= 0 || st6.ListenAddr != net.JoinHostPort("::1", strconv.Itoa(st6.BoundPort)) {
			t.Fatalf("unexpected IPv6 status: %+v", st6)
		}
	}
}

func TestSinglePortProtocolDispatchRejections(t *testing.T) {
	_, _, pm := setupSingleHop(t, "site-disp", nil)
	st, err := pm.Start(context.Background(), defaultProxyConfig("p-disp", "site-disp", "127.0.0.1", 0))
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	cases := []struct {
		name      string
		payload   []byte
		wantSubst string
	}{
		{"SOCKS4", []byte{0x04, 0x01, 0x00, 0x50, 127, 0, 0, 1, 0x00}, "SOCKS4"},
		{"TLSClientHello", []byte{0x16, 0x03, 0x01, 0x00, 0x05, 0x01, 0x00, 0x00, 0x01, 0x00}, "TLS ClientHello"},
		{"UnknownByte", []byte{0x99, 0x00, 0x01}, "0x99"},
	}

	for i, tc := range cases {
		c, err := net.DialTimeout("tcp", st.ListenAddr, 3*time.Second)
		if err != nil {
			t.Fatalf("%s dial: %v", tc.name, err)
		}
		_, _ = c.Write(tc.payload)
		_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
		n, rErr := c.Read(make([]byte, 16))
		_ = c.Close()
		if n != 0 || rErr == nil {
			t.Fatalf("%s expected immediate close with 0 bytes, got n=%d err=%v", tc.name, n, rErr)
		}

		waitUntil(t, 2*time.Second, tc.name+" failed count update", func() bool {
			cur, ok := pm.Status("p-disp")
			return ok && cur.FailedDials >= int64(i+1) && strings.Contains(cur.LastError, tc.wantSubst)
		})
	}
}

func TestSOCKS5StrictRFC1928IPv4IPv6DomainHalfCloseAndErrors(t *testing.T) {
	echo4Host, echo4Port, stopEcho4 := startTCPEchoServer(t, "tcp4", "127.0.0.1:0")
	defer stopEcho4()

	hcHost, hcPort, stopHC := startHalfCloseResponderServer(t, []byte(":DONE"))
	defer stopHC()

	// Find a closed port for connection refused test.
	closedLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedAddr, ok := closedLn.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("unexpected addr type %T", closedLn.Addr())
	}
	closedPort := uint16(closedAddr.Port)
	_ = closedLn.Close()

	// Deny port 65432 by policy.
	pol, err := tunnel.CompilePolicy(tunnel.SitePolicy{
		SiteID:      "site-s5",
		PolicyEpoch: 1,
		Mode:        tunnel.PolicyModeDenylist,
		Rules: []tunnel.PolicyRule{
			{Action: "deny", Type: "port", Value: "65432"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	_, tm, pm := setupSingleHop(t, "site-s5", pol)
	cfg := defaultProxyConfig("p-s5", "site-s5", "127.0.0.1", 0)
	cfg.MaxConcurrentStreams = 2
	st, err := pm.Start(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	// 1. Auth method without 0x00 -> reply 05 FF and close.
	{
		c, err := net.DialTimeout("tcp", st.ListenAddr, 3*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = c.Write([]byte{0x05, 0x01, 0x02})
		var rep [2]byte
		if _, err := io.ReadFull(c, rep[:]); err != nil {
			t.Fatalf("read 05 FF: %v", err)
		}
		if rep != [2]byte{0x05, 0xFF} {
			t.Fatalf("method reject = %x, want 05ff", rep)
		}
		_ = c.Close()
	}

	// 2. Bad RSV (non-zero) -> reply 05 01 00 01 00000000 0000.
	{
		c, err := net.DialTimeout("tcp", st.ListenAddr, 3*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = c.Write([]byte{0x05, 0x01, 0x00})
		var mRep [2]byte
		_, _ = io.ReadFull(c, mRep[:])
		_, _ = c.Write([]byte{0x05, 0x01, 0xFF, 0x01, 127, 0, 0, 1, 0, 80})
		var rRep [10]byte
		if _, err := io.ReadFull(c, rRep[:]); err != nil {
			t.Fatalf("read bad RSV reply: %v", err)
		}
		if rRep != [10]byte{0x05, 0x01, 0x00, 0x01, 0, 0, 0, 0, 0, 0} {
			t.Fatalf("bad RSV reply = %x, want 05010001000000000000", rRep)
		}
		_ = c.Close()
	}

	// 3. Unsupported CMD (BIND=0x02, UDP=0x03) -> REP = 0x07.
	for _, cmd := range []byte{0x02, 0x03} {
		c, err := net.DialTimeout("tcp", st.ListenAddr, 3*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = c.Write([]byte{0x05, 0x01, 0x00})
		var mRep [2]byte
		_, _ = io.ReadFull(c, mRep[:])
		_, _ = c.Write([]byte{0x05, cmd, 0x00, 0x01, 127, 0, 0, 1, 0, 80})
		var rRep [10]byte
		if _, err := io.ReadFull(c, rRep[:]); err != nil {
			t.Fatalf("read cmd %d reply: %v", cmd, err)
		}
		if rRep[1] != 0x07 {
			t.Fatalf("cmd 0x%02x REP = 0x%02x, want 0x07", cmd, rRep[1])
		}
		_ = c.Close()
	}

	// 4. Policy denied -> REP = 0x02.
	{
		c, rep := socks5ConnectRaw(t, st.ListenAddr, 0x01, net.ParseIP("127.0.0.1").To4(), 65432, nil)
		_ = c.Close()
		if rep != 0x02 {
			t.Fatalf("denied REP = 0x%02x, want 0x02", rep)
		}
	}

	// 5. Connection refused -> REP = 0x05.
	{
		c, rep := socks5ConnectRaw(t, st.ListenAddr, 0x01, net.ParseIP("127.0.0.1").To4(), closedPort, nil)
		_ = c.Close()
		if rep != 0x05 {
			t.Fatalf("refused REP = 0x%02x, want 0x05", rep)
		}
	}

	// 6. IPv4 CONNECT + bidirectional CloseWrite half-close propagation.
	{
		c, rep := socks5ConnectRaw(t, st.ListenAddr, 0x01, net.ParseIP(hcHost).To4(), hcPort, nil)
		if rep != 0x00 {
			c.Close()
			t.Fatalf("IPv4 CONNECT REP = 0x%02x, want 0x00", rep)
		}
		_, err := c.Write([]byte("half-close-socks5"))
		if err != nil {
			t.Fatal(err)
		}
		tc, ok := c.(*net.TCPConn)
		if !ok {
			t.Fatalf("unexpected conn type %T", c)
		}
		if err := tc.CloseWrite(); err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(c)
		_ = c.Close()
		if err != nil {
			t.Fatalf("ReadAll after CloseWrite: %v", err)
		}
		if string(got) != "half-close-socks5:DONE" {
			t.Fatalf("half-close echo = %q, want half-close-socks5:DONE", got)
		}
	}

	// 7. Domain ATYP=0x03 ("localhost") + pipelined payload right after SOCKS5 header.
	waitUntil(t, 2*time.Second, "active streams drained before domain test", func() bool {
		return tm.MetricsSnapshot().GlobalActiveStreams == 0
	})
	{
		dom := "localhost"
		addrBytes := append([]byte{byte(len(dom))}, []byte(dom)...)
		pipelined := []byte("pipelined-domain-payload")
		c, rep := socks5ConnectRaw(t, st.ListenAddr, 0x03, addrBytes, echo4Port, pipelined)
		if rep != 0x00 {
			c.Close()
			t.Fatalf("domain CONNECT REP = 0x%02x, want 0x00", rep)
		}
		buf := make([]byte, len(pipelined))
		if _, err := io.ReadFull(c, buf); err != nil {
			c.Close()
			t.Fatalf("read domain echo: %v", err)
		}
		_ = c.Close()
		if !bytes.Equal(buf, pipelined) {
			t.Fatalf("domain echo = %q, want %q", buf, pipelined)
		}
	}

	// 8. IPv6 ATYP=0x04 (::1) against real IPv6 echo server.
	waitUntil(t, 2*time.Second, "active streams drained before IPv6 test", func() bool {
		return tm.MetricsSnapshot().GlobalActiveStreams == 0
	})
	if ln6, err6 := net.Listen("tcp6", "[::1]:0"); err6 == nil {
		_ = ln6.Close()
		_, echo6Port, stopEcho6 := startTCPEchoServer(t, "tcp6", "[::1]:0")
		defer stopEcho6()

		c, rep := socks5ConnectRaw(t, st.ListenAddr, 0x04, net.ParseIP("::1").To16(), echo6Port, nil)
		if rep != 0x00 {
			c.Close()
			t.Fatalf("IPv6 CONNECT REP = 0x%02x, want 0x00", rep)
		}
		msg := []byte("hello-ipv6-socks5")
		_, _ = c.Write(msg)
		buf := make([]byte, len(msg))
		if _, err := io.ReadFull(c, buf); err != nil {
			c.Close()
			t.Fatalf("read IPv6 echo: %v", err)
		}
		_ = c.Close()
		if !bytes.Equal(buf, msg) {
			t.Fatalf("IPv6 echo = %q, want %q", buf, msg)
		}
	}

	// 9. Per-listener MaxConcurrentStreams=2 enforcement -> 3rd concurrent SOCKS5 gets REP=0x01.
	waitUntil(t, 2*time.Second, "active streams drained before cap test", func() bool {
		return tm.MetricsSnapshot().GlobalActiveStreams == 0
	})
	c1, rep1 := socks5ConnectRaw(t, st.ListenAddr, 0x01, net.ParseIP(echo4Host).To4(), echo4Port, nil)
	if rep1 != 0x00 {
		t.Fatalf("c1 REP = 0x%02x", rep1)
	}
	defer c1.Close()
	c2, rep2 := socks5ConnectRaw(t, st.ListenAddr, 0x01, net.ParseIP(echo4Host).To4(), echo4Port, nil)
	if rep2 != 0x00 {
		t.Fatalf("c2 REP = 0x%02x", rep2)
	}
	defer c2.Close()

	c3, rep3 := socks5ConnectRaw(t, st.ListenAddr, 0x01, net.ParseIP(echo4Host).To4(), echo4Port, nil)
	_ = c3.Close()
	if rep3 != 0x01 {
		t.Fatalf("3rd concurrent SOCKS5 REP = 0x%02x, want 0x01 (stream limit)", rep3)
	}
}

func TestHTTPConnectStreamingAbsoluteURIAndWebSocketUpgrade(t *testing.T) {
	// Target 1: Real HTTPS server for HTTP CONNECT tunnel test.
	httpsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "https-via-connect:"+r.URL.Path)
	}))
	defer httpsSrv.Close()

	// Target 2: Real HTTP server testing streaming chunks, hop-by-hop stripping, redirects, and ws:// 101 Upgrade.
	chunk2Release := make(chan struct{})
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/stream":
			w.Header().Set("X-Upstream", "ok")
			w.Header().Set("Connection", "X-Custom-Hop")
			w.Header().Set("X-Custom-Hop", "must-be-stripped")
			w.WriteHeader(http.StatusOK)
			fl, ok := w.(http.Flusher)
			if !ok {
				return
			}
			_, _ = io.WriteString(w, "chunk-1\n")
			fl.Flush()
			<-chunk2Release
			_, _ = io.WriteString(w, "chunk-2\n")
			fl.Flush()
		case "/echo-headers":
			w.Header().Set("X-Saw-Proxy-Conn", r.Header.Get("Proxy-Connection"))
			w.Header().Set("X-Saw-Custom-Hop", r.Header.Get("X-Client-Hop"))
			w.Header().Set("X-Saw-Keep", r.Header.Get("X-Keep-Me"))
			body, _ := io.ReadAll(r.Body)
			_, _ = w.Write(body)
		case "/redirect":
			w.Header().Set("Location", "http://127.0.0.1/final")
			w.WriteHeader(http.StatusFound)
			_, _ = io.WriteString(w, "redirect-body")
		case "/ws":
			c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
			if err != nil {
				return
			}
			defer func() { _ = c.CloseNow() }()
			for {
				typ, data, err := c.Read(r.Context())
				if err != nil {
					return
				}
				if err := c.Write(r.Context(), typ, append([]byte("ws-echo:"), data...)); err != nil {
					return
				}
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer httpSrv.Close()

	// Target 3: Half-close TCP server for raw CONNECT + pipelined bytes test.
	hcHost, hcPort, stopHC := startHalfCloseResponderServer(t, []byte(":CONNECT-OK"))
	defer stopHC()

	// Deny port 65431 for HTTP 403 error mapping test.
	pol, err := tunnel.CompilePolicy(tunnel.SitePolicy{
		SiteID:      "site-http",
		PolicyEpoch: 1,
		Mode:        tunnel.PolicyModeDenylist,
		Rules: []tunnel.PolicyRule{
			{Action: "deny", Type: "port", Value: "65431"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	_, _, pm := setupSingleHop(t, "site-http", pol)
	cfg := defaultProxyConfig("p-http", "site-http", "127.0.0.1", 0)
	cfg.MaxConcurrentStreams = 16
	st, err := pm.Start(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	proxyURL, _ := url.Parse("http://" + st.ListenAddr)

	// 1. HTTP CONNECT error mapping before hijack (403 denied, 400 invalid authority).
	{
		rawConn, err := net.DialTimeout("tcp", st.ListenAddr, 3*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(rawConn, "CONNECT 127.0.0.1:65431 HTTP/1.1\r\nHost: 127.0.0.1:65431\r\n\r\n")
		resp, err := http.ReadResponse(bufio.NewReader(rawConn), &http.Request{Method: http.MethodConnect})
		_ = rawConn.Close()
		if err != nil {
			t.Fatalf("read denied CONNECT response: %v", err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("denied CONNECT status = %d, want 403 (body=%q)", resp.StatusCode, body)
		}
		if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/plain") || !strings.Contains(string(body), "denied") {
			t.Fatalf("expected plaintext denied body, ct=%q body=%q", resp.Header.Get("Content-Type"), body)
		}
	}

	// 2. Raw HTTP CONNECT with pipelined payload & half-close propagation.
	{
		rawConn, err := net.DialTimeout("tcp", st.ListenAddr, 3*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		target := net.JoinHostPort(hcHost, strconv.Itoa(int(hcPort)))
		_, _ = fmt.Fprintf(rawConn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\npipelined-connect-data", target, target)
		br := bufio.NewReader(rawConn)
		resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
		if err != nil {
			rawConn.Close()
			t.Fatalf("read CONNECT 200: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			rawConn.Close()
			t.Fatalf("CONNECT status = %d, want 200", resp.StatusCode)
		}
		if tc, ok := rawConn.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
		got, err := io.ReadAll(br)
		_ = rawConn.Close()
		if err != nil {
			t.Fatalf("read CONNECT tunnel: %v", err)
		}
		if string(got) != "pipelined-connect-data:CONNECT-OK" {
			t.Fatalf("CONNECT pipelined result = %q, want pipelined-connect-data:CONNECT-OK", got)
		}
	}

	// 3. End-to-end HTTPS via HTTP CONNECT using standard http.Client.
	{
		pool := x509.NewCertPool()
		pool.AddCert(httpsSrv.Certificate())
		client := &http.Client{
			Transport: &http.Transport{
				Proxy:           http.ProxyURL(proxyURL),
				TLSClientConfig: &tls.Config{RootCAs: pool},
			},
			Timeout: 10 * time.Second,
		}
		defer client.CloseIdleConnections()
		resp, err := client.Get(httpsSrv.URL + "/secure-check")
		if err != nil {
			t.Fatalf("HTTPS via CONNECT: %v", err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || string(body) != "https-via-connect:/secure-check" {
			t.Fatalf("HTTPS via CONNECT got status=%d body=%q", resp.StatusCode, body)
		}
	}

	// 4. Plaintext HTTP absolute URI: incremental streaming with Flush() + hop-by-hop stripping + no redirects.
	httpClient := &http.Client{
		Transport: &http.Transport{
			Proxy: http.ProxyURL(proxyURL),
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
		Timeout: 10 * time.Second,
	}
	defer httpClient.CloseIdleConnections()

	// 4a. Streaming response chunk 1 arrives BEFORE chunk2Release is closed.
	{
		resp, err := httpClient.Get(httpSrv.URL + "/stream")
		if err != nil {
			t.Fatalf("GET /stream: %v", err)
		}
		if resp.Header.Get("X-Custom-Hop") != "" {
			t.Fatalf("hop-by-hop response header X-Custom-Hop leaked: %q", resp.Header.Get("X-Custom-Hop"))
		}
		br := bufio.NewReader(resp.Body)
		line1, err := br.ReadString('\n')
		if err != nil || line1 != "chunk-1\n" {
			close(chunk2Release)
			resp.Body.Close()
			t.Fatalf("expected streamed chunk-1 before release, got %q err=%v", line1, err)
		}
		close(chunk2Release)
		line2, err := br.ReadString('\n')
		_ = resp.Body.Close()
		if err != nil || line2 != "chunk-2\n" {
			t.Fatalf("expected streamed chunk-2, got %q err=%v", line2, err)
		}
	}

	// 4b. Hop-by-hop request headers stripped & streaming request body forwarded.
	{
		pr, pw := io.Pipe()
		go func() {
			_, _ = io.WriteString(pw, "stream-req-part1-")
			_, _ = io.WriteString(pw, "stream-req-part2")
			_ = pw.Close()
		}()
		req, _ := http.NewRequest(http.MethodPost, httpSrv.URL+"/echo-headers", pr)
		req.Header.Set("Proxy-Connection", "keep-alive")
		req.Header.Set("Connection", "X-Client-Hop")
		req.Header.Set("X-Client-Hop", "should-strip")
		req.Header.Set("X-Keep-Me", "preserved")
		resp, err := httpClient.Do(req)
		if err != nil {
			t.Fatalf("POST /echo-headers: %v", err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if string(body) != "stream-req-part1-stream-req-part2" {
			t.Fatalf("streamed POST body = %q", body)
		}
		if resp.Header.Get("X-Saw-Proxy-Conn") != "" || resp.Header.Get("X-Saw-Custom-Hop") != "" {
			t.Fatalf("hop-by-hop request header leaked: proxy-conn=%q custom=%q",
				resp.Header.Get("X-Saw-Proxy-Conn"), resp.Header.Get("X-Saw-Custom-Hop"))
		}
		if resp.Header.Get("X-Saw-Keep") != "preserved" {
			t.Fatalf("end-to-end header X-Keep-Me = %q, want preserved", resp.Header.Get("X-Saw-Keep"))
		}
	}

	// 4c. Redirect (302) NOT followed by proxy.
	{
		rawConn, err := net.DialTimeout("tcp", st.ListenAddr, 3*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = fmt.Fprintf(rawConn, "GET %s/redirect HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", httpSrv.URL, strings.TrimPrefix(httpSrv.URL, "http://"))
		resp, err := http.ReadResponse(bufio.NewReader(rawConn), &http.Request{Method: http.MethodGet})
		_ = rawConn.Close()
		if err != nil {
			t.Fatalf("GET /redirect: %v", err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "http://127.0.0.1/final" {
			t.Fatalf("redirect status=%d location=%q, want 302 + Location", resp.StatusCode, resp.Header.Get("Location"))
		}
	}

	// 5. Plaintext ws:// 101 Upgrade round-trip through the HTTP proxy.
	{
		wsURL := "ws" + strings.TrimPrefix(httpSrv.URL, "http") + "/ws"
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		wsClient := &http.Client{
			Transport: &http.Transport{
				Proxy: http.ProxyURL(proxyURL),
			},
		}
		defer wsClient.CloseIdleConnections()

		wsConn, resp, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
			HTTPClient: wsClient,
		})
		if err != nil {
			t.Fatalf("ws:// Dial through HTTP proxy failed: %v", err)
		}
		if resp.StatusCode != http.StatusSwitchingProtocols {
			t.Fatalf("ws:// status = %d, want 101", resp.StatusCode)
		}

		for i := range 3 {
			msg := fmt.Sprintf("frame-%d", i)
			if err := wsConn.Write(ctx, websocket.MessageText, []byte(msg)); err != nil {
				t.Fatalf("ws write %d: %v", i, err)
			}
			typ, got, err := wsConn.Read(ctx)
			if err != nil {
				t.Fatalf("ws read %d: %v", i, err)
			}
			if typ != websocket.MessageText || string(got) != "ws-echo:"+msg {
				t.Fatalf("ws echo %d = (%v, %q), want ws-echo:%s", i, typ, got, msg)
			}
		}
		_ = wsConn.Close(websocket.StatusNormalClosure, "bye")
	}

	// 6. Per-listener stream limit -> HTTP CONNECT returns 503 Service Unavailable.
	{
		limitCfg := defaultProxyConfig("p-limit", "site-http", "127.0.0.1", 0)
		limitCfg.MaxConcurrentStreams = 1
		lst, err := pm.Start(context.Background(), limitCfg)
		if err != nil {
			t.Fatalf("Start p-limit: %v", err)
		}
		defer func() { _ = pm.Stop("p-limit") }()

		// Hold the single stream slot open via SOCKS5.
		echoHost, echoPort, stopEcho := startTCPEchoServer(t, "tcp4", "127.0.0.1:0")
		defer stopEcho()
		held, rep := socks5ConnectRaw(t, lst.ListenAddr, 0x01, net.ParseIP(echoHost).To4(), echoPort, nil)
		if rep != 0x00 {
			t.Fatalf("held SOCKS5 REP = 0x%02x", rep)
		}
		defer held.Close()

		rawConn, err := net.DialTimeout("tcp", lst.ListenAddr, 3*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		target := net.JoinHostPort(echoHost, strconv.Itoa(int(echoPort)))
		_, _ = fmt.Fprintf(rawConn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target)
		resp, err := http.ReadResponse(bufio.NewReader(rawConn), &http.Request{Method: http.MethodConnect})
		_ = rawConn.Close()
		if err != nil {
			t.Fatalf("read 503 CONNECT: %v", err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("stream limit CONNECT status = %d, want 503", resp.StatusCode)
		}
	}

	// 7. EvictIdle callback registered with tunnel.Manager evicts idle pooled upstreamTransport conns at 75% watermark.
	{
		fsEvict := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
			EnableWebSocket: true,
			EnableTunnel:    true,
			StreamStaged:    true,
		})
		topoEvict := newStaticTopology()
		topoEvict.Set(&tunnel.HopDescriptor{
			SiteID:         "site-evict",
			Runtime:        "java",
			Available:      true,
			RouteKey:       "rk-evict",
			RouteChain:     []string{"site-evict"},
			CompiledPolicy: tunnel.DefaultAllowAllPolicy(1),
			MaxStreams:     2, // 75% watermark = 1 stream
		}, fsEvict.Session)
		tmEvict, err := tunnel.NewManager(topoEvict, tunnel.DefaultTunnelSettings())
		if err != nil {
			t.Fatal(err)
		}
		defer tmEvict.Close()
		pmEvict := tunnelproxy.NewManager(tmEvict)
		defer pmEvict.Close()

		eSt, err := pmEvict.Start(context.Background(), defaultProxyConfig("p-evict", "site-evict", "127.0.0.1", 0))
		if err != nil {
			t.Fatal(err)
		}
		eProxyURL, _ := url.Parse("http://" + eSt.ListenAddr)
		eCli := &http.Client{
			Transport: &http.Transport{Proxy: http.ProxyURL(eProxyURL)},
			Timeout:   5 * time.Second,
		}
		defer eCli.CloseIdleConnections()

		// Leave 1 idle pooled upstream conn on site-evict (reaches 75% watermark of MaxStreams=2).
		resp, err := eCli.Get(httpSrv.URL + "/echo-headers")
		if err != nil {
			t.Fatalf("GET for idle pool: %v", err)
		}
		_, _ = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if siteActiveStreams(tmEvict, "site-evict") != 1 {
			t.Fatalf("expected 1 idle pooled stream on site-evict, got %d", siteActiveStreams(tmEvict, "site-evict"))
		}

		// Two simultaneous direct dials on site-evict succeed because EvictIdle reclaims the idle pooled HTTP stream first!
		echoHost, echoPort, stopEcho := startTCPEchoServer(t, "tcp4", "127.0.0.1:0")
		defer stopEcho()
		cA, err := tmEvict.Dial(context.Background(), tunnel.DialRequest{HopSiteID: "site-evict", Host: echoHost, Port: echoPort})
		if err != nil {
			t.Fatalf("dial A after watermark evict: %v", err)
		}
		defer cA.Close()
		cB, err := tmEvict.Dial(context.Background(), tunnel.DialRequest{HopSiteID: "site-evict", Host: echoHost, Port: echoPort})
		if err != nil {
			t.Fatalf("dial B should succeed after EvictIdle freed upstreamTransport idle conn: %v", err)
		}
		defer cB.Close()
	}

	// 8. HTTP CONNECT to IPv6 [::1]:port works cleanly.
	if ln6, err6 := net.Listen("tcp6", "[::1]:0"); err6 == nil {
		_ = ln6.Close()
		_, echo6Port, stopEcho6 := startTCPEchoServer(t, "tcp6", "[::1]:0")
		defer stopEcho6()

		rawConn, err := net.DialTimeout("tcp", st.ListenAddr, 3*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		target := net.JoinHostPort("::1", strconv.Itoa(int(echo6Port)))
		_, _ = fmt.Fprintf(rawConn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target)
		br := bufio.NewReader(rawConn)
		resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
		if err != nil || resp.StatusCode != http.StatusOK {
			rawConn.Close()
			t.Fatalf("IPv6 CONNECT err=%v resp=%v", err, resp)
		}
		msg := []byte("ipv6-connect-echo")
		_, _ = rawConn.Write(msg)
		buf := make([]byte, len(msg))
		if _, err := io.ReadFull(br, buf); err != nil || !bytes.Equal(buf, msg) {
			rawConn.Close()
			t.Fatalf("IPv6 CONNECT echo = %q err=%v", buf, err)
		}
		_ = rawConn.Close()
	}
}

func TestHotUpdateOutletSwitchZeroCrossOutletLeakAndTeardown(t *testing.T) {
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok:"+r.URL.Path)
	}))
	defer httpSrv.Close()

	echoHost, echoPort, stopEcho := startTCPEchoServer(t, "tcp4", "127.0.0.1:0")
	defer stopEcho()

	fsA := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
		EnableWebSocket: true,
		EnableTunnel:    true,
		StreamStaged:    true,
	})
	fsB := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
		EnableWebSocket: true,
		EnableTunnel:    true,
		StreamStaged:    true,
	})

	topo := newStaticTopology()
	topo.Set(&tunnel.HopDescriptor{
		SiteID:         "site-A",
		Runtime:        "java",
		Available:      true,
		RouteKey:       "rk-A",
		RouteChain:     []string{"site-A"},
		CompiledPolicy: tunnel.DefaultAllowAllPolicy(1),
		MaxStreams:     64,
	}, fsA.Session)
	topo.Set(&tunnel.HopDescriptor{
		SiteID:         "site-B",
		Runtime:        "nodejs",
		Available:      true,
		RouteKey:       "rk-B",
		RouteChain:     []string{"site-B"},
		CompiledPolicy: tunnel.DefaultAllowAllPolicy(1),
		MaxStreams:     64,
	}, fsB.Session)

	tm, err := tunnel.NewManager(topo, tunnel.DefaultTunnelSettings())
	if err != nil {
		t.Fatal(err)
	}
	defer tm.Close()

	pm := tunnelproxy.NewManager(tm)
	defer pm.Close()

	cfgA := defaultProxyConfig("p-hot", "site-A", "127.0.0.1", 0)
	st, err := pm.Start(context.Background(), cfgA)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	origPort := st.BoundPort
	proxyURL, _ := url.Parse("http://" + st.ListenAddr)

	// Client keeping local HTTP/1.1 connection alive across Update.
	client := &http.Client{
		Transport: &http.Transport{
			Proxy:               http.ProxyURL(proxyURL),
			MaxIdleConnsPerHost: 2,
		},
		Timeout: 10 * time.Second,
	}
	defer client.CloseIdleConnections()

	// 1. Send HTTP GET via site-A (leaves 1 idle pooled tunnel.Conn in upstreamTransport for site-A).
	resp, err := client.Get(httpSrv.URL + "/via-a")
	if err != nil {
		t.Fatalf("GET via-a: %v", err)
	}
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	// 2. Open an active long-lived SOCKS5 stream via site-A.
	activeS5, rep := socks5ConnectRaw(t, st.ListenAddr, 0x01, net.ParseIP(echoHost).To4(), echoPort, nil)
	if rep != 0x00 {
		t.Fatalf("active SOCKS5 REP = 0x%02x", rep)
	}
	defer activeS5.Close()

	if siteTotalDials(tm, "site-A") < 2 || siteActiveStreams(tm, "site-A") < 2 {
		t.Fatalf("expected >=2 active streams (idle HTTP + active SOCKS5) on site-A, got active=%d dials=%d",
			siteActiveStreams(tm, "site-A"), siteTotalDials(tm, "site-A"))
	}
	dialsABefore := siteTotalDials(tm, "site-A")

	// 3. Hot Update switching outlet_site_id from site-A -> site-B on the SAME port.
	cfgB := cfgA
	cfgB.OutletSiteID = "site-B"
	updatedSt, err := pm.Update(context.Background(), cfgB)
	if err != nil {
		t.Fatalf("Update to site-B: %v", err)
	}
	if updatedSt.BoundPort != origPort || updatedSt.OutletSiteID != "site-B" {
		t.Fatalf("hot Update changed port or outlet: got %+v, want port %d site-B", updatedSt, origPort)
	}

	// Verify active SOCKS5 stream on site-A is IMMEDIATELY closed/aborted and ALL site-A streams drop to 0.
	_ = activeS5.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, rErr := activeS5.Read(make([]byte, 16)); rErr == nil {
		t.Fatal("expected old SOCKS5 stream on site-A to fail immediately after hot Update")
	}
	waitUntil(t, 2*time.Second, "site-A active streams == 0 after hot Update", func() bool {
		return siteActiveStreams(tm, "site-A") == 0
	})

	// 4. Send HTTP GET using the SAME keep-alive client -> MUST route via site-B, ZERO leak to site-A!
	resp2, err := client.Get(httpSrv.URL + "/via-b")
	if err != nil {
		t.Fatalf("GET via-b after hot Update: %v", err)
	}
	body2, _ := io.ReadAll(resp2.Body)
	_ = resp2.Body.Close()
	if string(body2) != "ok:/via-b" {
		t.Fatalf("via-b body = %q", body2)
	}
	if siteTotalDials(tm, "site-A") != dialsABefore {
		t.Fatalf("cross-outlet leak: site-A total dials grew from %d to %d", dialsABefore, siteTotalDials(tm, "site-A"))
	}
	if siteTotalDials(tm, "site-B") < 1 {
		t.Fatalf("expected site-B to handle post-update request, dials=%d", siteTotalDials(tm, "site-B"))
	}

	// 5. InvalidateOutlet("site-B") MUST close idle HTTP pooled conn AND active SOCKS5 conn on site-B,
	// while keeping the listener operational with a fresh upstreamTransport.
	activeS5B, repB := socks5ConnectRaw(t, st.ListenAddr, 0x01, net.ParseIP(echoHost).To4(), echoPort, nil)
	if repB != 0x00 {
		t.Fatalf("active SOCKS5 B REP = 0x%02x", repB)
	}
	defer activeS5B.Close()
	if siteActiveStreams(tm, "site-B") < 2 {
		t.Fatalf("expected >=2 active streams on site-B before InvalidateOutlet, got %d", siteActiveStreams(tm, "site-B"))
	}

	pm.InvalidateOutlet("site-B")

	_ = activeS5B.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, rErr := activeS5B.Read(make([]byte, 16)); rErr == nil {
		t.Fatal("expected old SOCKS5 stream on site-B to fail immediately after InvalidateOutlet")
	}
	waitUntil(t, 2*time.Second, "site-B active streams == 0 after InvalidateOutlet", func() bool {
		return siteActiveStreams(tm, "site-B") == 0
	})

	// Subsequent request after InvalidateOutlet succeeds on fresh upstreamTransport.
	resp3, err := client.Get(httpSrv.URL + "/post-invalidate")
	if err != nil {
		t.Fatalf("GET post-invalidate: %v", err)
	}
	_, _ = io.ReadAll(resp3.Body)
	_ = resp3.Body.Close()
	if siteActiveStreams(tm, "site-B") < 1 {
		t.Fatalf("expected fresh idle conn on site-B, got %d", siteActiveStreams(tm, "site-B"))
	}

	// 6. Stop closes idle pooled HTTP conns AND active streams immediately.
	activeS5C, repC := socks5ConnectRaw(t, st.ListenAddr, 0x01, net.ParseIP(echoHost).To4(), echoPort, nil)
	if repC != 0x00 {
		t.Fatalf("active SOCKS5 C REP = 0x%02x", repC)
	}
	defer activeS5C.Close()

	// 6a. Update listen port to a conflicted port returns ErrListenConflict and keeps old listener alive.
	blockerLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer blockerLn.Close()
	conflictCfg := cfgB
	blockerAddr, ok := blockerLn.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("unexpected addr type %T", blockerLn.Addr())
	}
	conflictCfg.ListenPort = blockerAddr.Port
	if _, err := pm.Update(context.Background(), conflictCfg); !errors.Is(err, tunnelproxy.ErrListenConflict) {
		t.Fatalf("Update to busy port err = %v, want ErrListenConflict", err)
	}

	// 6b. Update listen port to a free port rebinds cleanly and closes old active streams.
	freeLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	freeAddr, ok := freeLn.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("unexpected addr type %T", freeLn.Addr())
	}
	freePort := freeAddr.Port
	_ = freeLn.Close()

	rebindCfg := cfgB
	rebindCfg.ListenPort = freePort
	reboundSt, err := pm.Update(context.Background(), rebindCfg)
	if err != nil {
		t.Fatalf("Update rebind port: %v", err)
	}
	if reboundSt.BoundPort != freePort {
		t.Fatalf("rebound BoundPort = %d, want %d", reboundSt.BoundPort, freePort)
	}
	waitUntil(t, 2*time.Second, "old streams closed after port rebind", func() bool {
		return tm.MetricsSnapshot().GlobalActiveStreams == 0
	})
	if len(pm.ListStatus()) != 1 || pm.ListStatus()[0].BoundPort != freePort {
		t.Fatalf("ListStatus mismatch after rebind: %+v", pm.ListStatus())
	}

	// 7. Delete tears down listener and all streams.
	activeS5D, repD := socks5ConnectRaw(t, reboundSt.ListenAddr, 0x01, net.ParseIP(echoHost).To4(), echoPort, nil)
	if repD != 0x00 {
		t.Fatalf("active SOCKS5 D REP = 0x%02x", repD)
	}
	defer activeS5D.Close()

	if err := pm.Delete("p-hot"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	waitUntil(t, 2*time.Second, "all active streams == 0 after Delete", func() bool {
		return tm.MetricsSnapshot().GlobalActiveStreams == 0
	})
	if _, running := pm.Status("p-hot"); running {
		t.Fatal("expected p-hot status not found after Delete")
	}
}

func TestShortConnChurnZeroLeak(t *testing.T) {
	echoHost, echoPort, stopEcho := startTCPEchoServer(t, "tcp4", "127.0.0.1:0")
	defer stopEcho()

	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "pong")
	}))
	defer httpSrv.Close()

	_, tm, pm := setupSingleHop(t, "site-churn", nil)
	cfg := defaultProxyConfig("p-churn", "site-churn", "127.0.0.1", 0)
	cfg.MaxConcurrentStreams = 64
	st, err := pm.Start(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	proxyURL, _ := url.Parse("http://" + st.ListenAddr)

	// Capture baseline goroutines after hop session is warm.
	warm, rep := socks5ConnectRaw(t, st.ListenAddr, 0x01, net.ParseIP(echoHost).To4(), echoPort, nil)
	if rep != 0x00 {
		t.Fatalf("warmup REP = 0x%02x", rep)
	}
	_ = warm.Close()
	waitUntil(t, 2*time.Second, "warmup stream drained", func() bool {
		return tm.MetricsSnapshot().GlobalActiveStreams == 0
	})
	baseGoroutines := runtime.NumGoroutine()

	const totalOps = 120
	var failed atomic.Int64
	sem := make(chan struct{}, 12)
	var wg sync.WaitGroup

	for i := range totalOps {
		wg.Add(1)
		sem <- struct{}{}
		go func(idx int) {
			defer wg.Done()
			defer func() { <-sem }()

			switch idx % 3 {
			case 0:
				c, r := socks5ConnectRaw(t, st.ListenAddr, 0x01, net.ParseIP(echoHost).To4(), echoPort, nil)
				if r != 0x00 {
					c.Close()
					failed.Add(1)
					return
				}
				msg := []byte("churn-s5")
				_, _ = c.Write(msg)
				buf := make([]byte, len(msg))
				if _, err := io.ReadFull(c, buf); err != nil || !bytes.Equal(buf, msg) {
					failed.Add(1)
				}
				_ = c.Close()

			case 1:
				rawConn, err := net.DialTimeout("tcp", st.ListenAddr, 5*time.Second)
				if err != nil {
					failed.Add(1)
					return
				}
				target := net.JoinHostPort(echoHost, strconv.Itoa(int(echoPort)))
				_, _ = fmt.Fprintf(rawConn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target)
				br := bufio.NewReader(rawConn)
				resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
				if err != nil || resp.StatusCode != http.StatusOK {
					rawConn.Close()
					failed.Add(1)
					return
				}
				msg := []byte("churn-connect")
				_, _ = rawConn.Write(msg)
				buf := make([]byte, len(msg))
				if _, err := io.ReadFull(br, buf); err != nil || !bytes.Equal(buf, msg) {
					failed.Add(1)
				}
				_ = rawConn.Close()

			case 2:
				tr := &http.Transport{
					Proxy:             http.ProxyURL(proxyURL),
					DisableKeepAlives: true,
				}
				cli := &http.Client{Transport: tr, Timeout: 5 * time.Second}
				resp, err := cli.Get(httpSrv.URL + "/ping")
				if err != nil {
					tr.CloseIdleConnections()
					failed.Add(1)
					return
				}
				body, _ := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				tr.CloseIdleConnections()
				if string(body) != "pong" {
					failed.Add(1)
				}
			}
		}(i)
	}
	wg.Wait()

	if failed.Load() != 0 {
		t.Fatalf("churn failures = %d, want 0", failed.Load())
	}

	// Verify metrics snapshot before Stop.
	snap := pm.MetricsSnapshot()
	if snap.ActiveProxies != 1 || snap.TotalDials < 80 || snap.TotalBytesIn <= 0 || snap.TotalBytesOut <= 0 {
		t.Fatalf("unexpected proxy metrics snapshot: %+v", snap)
	}
	if snap.Proxies[0].FirstByteLatencyP50 < 0 || snap.Proxies[0].FirstByteLatencyP95 < snap.Proxies[0].FirstByteLatencyP50 {
		t.Fatalf("invalid latency percentiles: p50=%v p95=%v", snap.Proxies[0].FirstByteLatencyP50, snap.Proxies[0].FirstByteLatencyP95)
	}

	// Evict any idle HTTP keep-alive conns by stopping the proxy and verify 0 active streams & no goroutine leak.
	if err := pm.Stop("p-churn"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	waitUntil(t, 3*time.Second, "0 active streams after churn + Stop", func() bool {
		return tm.MetricsSnapshot().GlobalActiveStreams == 0
	})
	waitUntil(t, 3*time.Second, "goroutines back near baseline", func() bool {
		return runtime.NumGoroutine() <= baseGoroutines+12
	})
}
