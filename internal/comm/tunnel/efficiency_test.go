package tunnel_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/session"
	"noone/internal/comm/sessiontest"
	"noone/internal/comm/tunnel"
)

type wireCountingProxy struct {
	ln          net.Listener
	targetAddr  string
	c2sBytes    atomic.Int64
	s2cBytes    atomic.Int64
	c2sWrites   atomic.Int64
	s2cWrites   atomic.Int64
	acceptedCon atomic.Int64
	mu          sync.Mutex
	conns       map[net.Conn]struct{}
	wg          sync.WaitGroup
}

func startWireCountingProxy(t testing.TB, targetAddr string) *wireCountingProxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen wire proxy: %v", err)
	}
	p := &wireCountingProxy{
		ln:         ln,
		targetAddr: targetAddr,
		conns:      make(map[net.Conn]struct{}),
	}
	p.wg.Go(func() {
		for {
			clientConn, aErr := ln.Accept()
			if aErr != nil {
				return
			}
			p.acceptedCon.Add(1)
			p.wg.Add(1)
			go p.handleConn(clientConn)
		}
	})
	t.Cleanup(func() {
		_ = ln.Close()
		p.mu.Lock()
		for c := range p.conns {
			_ = c.Close()
		}
		p.mu.Unlock()
		p.wg.Wait()
	})
	return p
}

func (p *wireCountingProxy) URL() string {
	return "http://" + p.ln.Addr().String()
}

func (p *wireCountingProxy) ResetCounters() {
	p.c2sBytes.Store(0)
	p.s2cBytes.Store(0)
	p.c2sWrites.Store(0)
	p.s2cWrites.Store(0)
	p.acceptedCon.Store(0)
}

type metricSnapshot struct {
	c2sBytes  int64
	s2cBytes  int64
	c2sWrites int64
	s2cWrites int64
	conns     int64
}

func (p *wireCountingProxy) Snapshot() metricSnapshot {
	return metricSnapshot{
		c2sBytes:  p.c2sBytes.Load(),
		s2cBytes:  p.s2cBytes.Load(),
		c2sWrites: p.c2sWrites.Load(),
		s2cWrites: p.s2cWrites.Load(),
		conns:     p.acceptedCon.Load(),
	}
}

func (p *wireCountingProxy) handleConn(clientConn net.Conn) {
	defer p.wg.Done()
	p.mu.Lock()
	p.conns[clientConn] = struct{}{}
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.conns, clientConn)
		p.mu.Unlock()
		_ = clientConn.Close()
	}()

	upstreamConn, err := net.DialTimeout("tcp", p.targetAddr, 5*time.Second)
	if err != nil {
		return
	}
	p.mu.Lock()
	p.conns[upstreamConn] = struct{}{}
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.conns, upstreamConn)
		p.mu.Unlock()
		_ = upstreamConn.Close()
	}()

	var copyWG sync.WaitGroup
	copyWG.Go(func() {
		buf := make([]byte, 64*1024)
		for {
			n, rErr := clientConn.Read(buf)
			if n > 0 {
				p.c2sBytes.Add(int64(n))
				p.c2sWrites.Add(1)
				if _, wErr := upstreamConn.Write(buf[:n]); wErr != nil {
					break
				}
			}
			if rErr != nil {
				break
			}
		}
		if tc, ok := upstreamConn.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	})
	copyWG.Go(func() {
		buf := make([]byte, 64*1024)
		for {
			n, rErr := upstreamConn.Read(buf)
			if n > 0 {
				p.s2cBytes.Add(int64(n))
				p.s2cWrites.Add(1)
				if _, wErr := clientConn.Write(buf[:n]); wErr != nil {
					break
				}
			}
			if rErr != nil {
				break
			}
		}
		if tc, ok := clientConn.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	})
	copyWG.Wait()
}

type payloadFixtureServer struct {
	host string
	port uint16
	stop func()
}

func startPayloadFixtureServer(t testing.TB, downloadPayload []byte, expectUploadBytes int) payloadFixtureServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen payload server: %v", err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				if len(downloadPayload) > 0 {
					for off := 0; off < len(downloadPayload); off += 64 * 1024 {
						end := min(len(downloadPayload), off+64*1024)
						if _, wErr := conn.Write(downloadPayload[off:end]); wErr != nil {
							return
						}
					}
					if tc, ok := conn.(*net.TCPConn); ok {
						_ = tc.CloseWrite()
					}
					_, _ = io.Copy(io.Discard, conn)
					return
				}
				n, _ := io.Copy(io.Discard, conn)
				ack := []byte("0")
				if int(n) == expectUploadBytes {
					ack = []byte("1")
				}
				_, _ = conn.Write(ack)
				if tc, ok := conn.(*net.TCPConn); ok {
					_ = tc.CloseWrite()
				}
			}(c)
		}
	}()
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("unexpected addr %T", ln.Addr())
	}
	return payloadFixtureServer{
		host: "127.0.0.1",
		port: uint16(addr.Port),
		stop: func() { _ = ln.Close() },
	}
}

func buildPseudoRandomPayload(size int) []byte {
	out := make([]byte, size)
	state := uint64(0x9e3779b97f4a7c15)
	for i := range out {
		state ^= state << 13
		state ^= state >> 7
		state ^= state << 17
		out[i] = byte(state >> (uint(i&7) * 8))
	}
	return out
}

func buildStructuredHTTPJSONPayload(size int) []byte {
	var sb strings.Builder
	sb.Grow(size + 512)
	row := 0
	for sb.Len() < size {
		fmt.Fprintf(&sb, "{\"id\":%d,\"service\":\"inventory-gateway\",\"region\":\"ap-east-1\",\"status\":\"healthy\",\"headers\":{\"content-type\":\"application/json\",\"cache-control\":\"no-cache\"},\"tags\":[\"blue-team\",\"nnep4\",\"audit\",\"telemetry\"]}\n", row)
		row++
	}
	return []byte(sb.String()[:size])
}

type sampleStats struct {
	medianMiBps   float64
	iqrMiBps      float64
	medianWireC2S int64
	medianWireS2C int64
	medianAllocB  uint64
}

func summarizeFloat64MedianIQR(values []float64) (median, iqr float64) {
	if len(values) == 0 {
		return 0, 0
	}
	cp := slices.Clone(values)
	slices.Sort(cp)
	n := len(cp)
	median = cp[n/2]
	q1 := cp[n/4]
	q3 := cp[(3*n)/4]
	return median, q3 - q1
}

func summarizeInt64Median(values []int64) int64 {
	if len(values) == 0 {
		return 0
	}
	cp := slices.Clone(values)
	slices.Sort(cp)
	return cp[len(cp)/2]
}

func summarizeUint64Median(values []uint64) uint64 {
	if len(values) == 0 {
		return 0
	}
	cp := slices.Clone(values)
	slices.Sort(cp)
	return cp[len(cp)/2]
}

type carrierHarness struct {
	name  string
	tm    *tunnel.Manager
	fs    *sessiontest.FullServer
	proxy *wireCountingProxy
}

func newProxiedCarrierHarness(t *testing.T, name string, ws, duplex bool) *carrierHarness {
	t.Helper()
	psk := bytes.Repeat([]byte{0x5C}, envelope.KeySize)
	fs := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
		PSK:              psk,
		SupportedSuites:  []envelope.CipherSuite{envelope.SuiteAES128GCM},
		EnableWebSocket:  ws,
		EnableHTTPDuplex: duplex,
		EnableTunnel:     true,
		StreamStaged:     true,
	})
	targetHostPort := strings.TrimPrefix(fs.HTTPServer.URL, "http://")
	proxy := startWireCountingProxy(t, targetHostPort)

	proxiedSession, err := fs.Manager.RegisterSite(session.SiteSpec{
		SiteID:     name + "-proxied",
		SiteBaseID: fs.SiteBaseID,
		PSK:        psk,
		Endpoint:   proxy.URL(),
		RouteKey:   "rk-" + name,
		Timeout:    10 * time.Second,
	})
	if err != nil {
		t.Fatalf("register proxied site %s: %v", name, err)
	}
	t.Cleanup(fs.Manager.Close)
	topo := newStaticTopology()
	topo.Set(&tunnel.HopDescriptor{
		SiteID:         name,
		Runtime:        "java",
		Available:      true,
		RouteKey:       "rk-" + name,
		RouteChain:     []string{name},
		CompiledPolicy: tunnel.DefaultAllowAllPolicy(1),
		MaxStreams:     128,
	}, proxiedSession)
	tm, err := tunnel.NewManager(topo, tunnel.DefaultTunnelSettings())
	if err != nil {
		t.Fatalf("new tunnel manager %s: %v", name, err)
	}
	t.Cleanup(tm.Close)

	// Warm up persistent mux session (and HTTP/1.1 keep-alive idle pool for HTTPDuplex) before measuring.
	echoHost, echoPort, stopEcho := startTCPEchoServer(t)
	defer stopEcho()
	warmConn, err := tm.Dial(context.Background(), tunnel.DialRequest{HopSiteID: name, Host: echoHost, Port: echoPort})
	if err != nil {
		t.Fatalf("warmup dial %s: %v", name, err)
	}
	_ = warmConn.Close()
	if _, err := proxiedSession.Handshake(context.Background()); err != nil {
		t.Fatalf("warmup Handshake %s: %v", name, err)
	}
	// Allow HTTPDuplex uplink POST goroutine to finish closing its response body
	// and return the keep-alive TCP socket to http.Transport's idle pool.
	time.Sleep(25 * time.Millisecond)

	// Verify steady-state active mux Handshake (CheckConnection) opens 0 new TCP connections.
	beforeCheck := proxy.Snapshot()
	if _, err := proxiedSession.Handshake(context.Background()); err != nil {
		t.Fatalf("active mux Handshake %s: %v", name, err)
	}
	afterCheck := proxy.Snapshot()
	if delta := afterCheck.conns - beforeCheck.conns; delta != 0 {
		t.Fatalf("%s active mux Handshake opened %d new TCP connections, want 0", name, delta)
	}

	return &carrierHarness{
		name:  name,
		tm:    tm,
		fs:    fs,
		proxy: proxy,
	}
}

func runTransferSample(
	t *testing.T,
	h *carrierHarness,
	srv payloadFixtureServer,
	concurrency int,
	download bool,
	payload []byte,
) (mibPerSec float64, c2s, s2c int64, allocPerMiB uint64) {
	t.Helper()
	var beforeMem, afterMem runtime.MemStats
	var beforeSnap, afterSnap metricSnapshot
	if h != nil {
		beforeSnap = h.proxy.Snapshot()
	}
	runtime.ReadMemStats(&beforeMem)
	started := time.Now()

	var wg sync.WaitGroup
	errCh := make(chan error, concurrency)
	for range concurrency {
		wg.Go(func() {
			var (
				conn net.Conn
				err  error
			)
			if h == nil {
				conn, err = net.DialTimeout("tcp", fmt.Sprintf("%s:%d", srv.host, srv.port), 5*time.Second)
			} else {
				conn, err = h.tm.Dial(context.Background(), tunnel.DialRequest{HopSiteID: h.name, Host: srv.host, Port: srv.port})
			}
			if err != nil {
				errCh <- err
				return
			}
			defer conn.Close()

			if download {
				n, rErr := io.Copy(io.Discard, conn)
				if rErr != nil || int(n) != len(payload) {
					errCh <- fmt.Errorf("download got=%d want=%d err=%w", n, len(payload), rErr)
				}
				return
			}

			for off := 0; off < len(payload); off += 64 * 1024 {
				end := min(len(payload), off+64*1024)
				if _, wErr := conn.Write(payload[off:end]); wErr != nil {
					errCh <- wErr
					return
				}
			}
			if cw, ok := conn.(interface{ CloseWrite() error }); ok {
				_ = cw.CloseWrite()
			}
			var ack [1]byte
			if _, rErr := io.ReadFull(conn, ack[:]); rErr != nil || ack[0] != '1' {
				errCh <- fmt.Errorf("upload ack=%q err=%w", ack[:], rErr)
			}
		})
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("transfer sample failed: %v", err)
	}

	elapsed := time.Since(started)
	runtime.ReadMemStats(&afterMem)
	totalBytes := float64(len(payload) * concurrency)
	totalMiB := totalBytes / (1024.0 * 1024.0)
	mibPerSec = totalMiB / max(elapsed.Seconds(), 1e-6)
	if totalMiB > 0 && afterMem.TotalAlloc >= beforeMem.TotalAlloc {
		allocPerMiB = uint64(float64(afterMem.TotalAlloc-beforeMem.TotalAlloc) / totalMiB)
	}
	if h != nil {
		afterSnap = h.proxy.Snapshot()
		c2s = afterSnap.c2sBytes - beforeSnap.c2sBytes
		s2c = afterSnap.s2cBytes - beforeSnap.s2cBytes
	} else {
		if download {
			s2c = int64(len(payload) * concurrency)
		} else {
			c2s = int64(len(payload) * concurrency)
		}
	}
	return mibPerSec, c2s, s2c, allocPerMiB
}

func TestInterleavedCarrierEfficiency(t *testing.T) {
	const (
		rounds           = 5
		singleStreamSize = 1024 * 1024 // 1 MiB per stream in 5-round interleaved suite
		multiStreamSize  = 256 * 1024  // 256 KiB per stream for 4/16 concurrency tiers
	)

	wsH := newProxiedCarrierHarness(t, "nnep4_websocket", true, false)
	hdH := newProxiedCarrierHarness(t, "nnep4_http_duplex", false, true)

	randomSingle := buildPseudoRandomPayload(singleStreamSize)
	jsonSingle := buildStructuredHTTPJSONPayload(singleStreamSize)
	randomMulti := buildPseudoRandomPayload(multiStreamSize)

	type scenarioSpec struct {
		name         string
		concurrency  int
		download     bool
		compressible bool
		payload      []byte
	}
	scenarios := []scenarioSpec{
		{name: "download_1x_random", concurrency: 1, download: true, payload: randomSingle},
		{name: "upload_1x_random", concurrency: 1, download: false, payload: randomSingle},
		{name: "download_4x_random", concurrency: 4, download: true, payload: randomMulti},
		{name: "download_16x_random", concurrency: 16, download: true, payload: randomMulti},
		{name: "upload_16x_random", concurrency: 16, download: false, payload: randomMulti},
		{name: "download_1x_json_compressible", concurrency: 1, download: true, compressible: true, payload: jsonSingle},
		{name: "upload_1x_json_compressible", concurrency: 1, download: false, compressible: true, payload: jsonSingle},
	}

	type acc struct {
		speeds []float64
		c2s    []int64
		s2c    []int64
		allocs []uint64
	}

	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			var srv payloadFixtureServer
			if sc.download {
				srv = startPayloadFixtureServer(t, sc.payload, 0)
			} else {
				srv = startPayloadFixtureServer(t, nil, len(sc.payload))
			}
			defer srv.stop()

			results := map[string]*acc{
				"websocket":   {},
				"http_duplex": {},
				"direct_tcp":  {},
			}

			// Interleaved execution order: odd rounds run WS -> HTTPDuplex -> Direct,
			// even rounds run HTTPDuplex -> WS -> Direct to cancel temporal jitter.
			for r := range rounds {
				order := []struct {
					key string
					h   *carrierHarness
				}{
					{"websocket", wsH},
					{"http_duplex", hdH},
					{"direct_tcp", nil},
				}
				if r%2 == 1 {
					order[0], order[1] = order[1], order[0]
				}
				for _, item := range order {
					spd, c2s, s2c, allocB := runTransferSample(t, item.h, srv, sc.concurrency, sc.download, sc.payload)
					a := results[item.key]
					a.speeds = append(a.speeds, spd)
					a.c2s = append(a.c2s, c2s)
					a.s2c = append(a.s2c, s2c)
					a.allocs = append(a.allocs, allocB)
				}
			}

			totalAppBytes := int64(len(sc.payload) * sc.concurrency)
			stats := make(map[string]sampleStats, 3)
			for k, a := range results {
				med, iqr := summarizeFloat64MedianIQR(a.speeds)
				stats[k] = sampleStats{
					medianMiBps:   med,
					iqrMiBps:      iqr,
					medianWireC2S: summarizeInt64Median(a.c2s),
					medianWireS2C: summarizeInt64Median(a.s2c),
					medianAllocB:  summarizeUint64Median(a.allocs),
				}
			}

			wsSt := stats["websocket"]
			hdSt := stats["http_duplex"]
			dirSt := stats["direct_tcp"]
			wsOverheadPct := float64(wsSt.medianWireC2S+wsSt.medianWireS2C-totalAppBytes) * 100.0 / float64(totalAppBytes)
			hdOverheadPct := float64(hdSt.medianWireC2S+hdSt.medianWireS2C-totalAppBytes) * 100.0 / float64(totalAppBytes)

			t.Logf("[%s] WS=%.1f MiB/s (IQR %.1f, wire=%d+%d, overhead=%+.3f%%, alloc=%d KiB/MiB) | HTTPDuplex=%.1f MiB/s (IQR %.1f, wire=%d+%d, overhead=%+.3f%%, alloc=%d KiB/MiB) | Direct=%.1f MiB/s",
				sc.name,
				wsSt.medianMiBps, wsSt.iqrMiBps, wsSt.medianWireC2S, wsSt.medianWireS2C, wsOverheadPct, wsSt.medianAllocB/1024,
				hdSt.medianMiBps, hdSt.iqrMiBps, hdSt.medianWireC2S, hdSt.medianWireS2C, hdOverheadPct, hdSt.medianAllocB/1024,
				dirSt.medianMiBps,
			)

			if sc.compressible {
				// Adaptive SessFlagGzip must compress structured JSON/HTTP payloads by >= 65% across both carriers.
				if wsSt.medianWireC2S+wsSt.medianWireS2C > (totalAppBytes*35)/100 {
					t.Fatalf("websocket did not compress structured JSON payload: wire=%d app=%d", wsSt.medianWireC2S+wsSt.medianWireS2C, totalAppBytes)
				}
				if hdSt.medianWireC2S+hdSt.medianWireS2C > (totalAppBytes*35)/100 {
					t.Fatalf("http_duplex did not compress structured JSON payload: wire=%d app=%d", hdSt.medianWireC2S+hdSt.medianWireS2C, totalAppBytes)
				}
			} else if sc.name == "download_1x_random" {
				// WebSocket coalesced framing + entropy bypass must keep random payload wire overhead < 0.15%.
				if wsOverheadPct > 0.15 {
					t.Fatalf("websocket random download overhead %.3f%% > 0.15%%", wsOverheadPct)
				}
				// HTTPDuplex micro-batched WINDOW updates + 204 No Content must keep 1 MiB download C2S wire < 2.5 KiB.
				if hdSt.medianWireC2S > 2560 {
					t.Fatalf("http_duplex 1 MiB download C2S wire bytes = %d, want <= 2560", hdSt.medianWireC2S)
				}
				if hdOverheadPct > 0.40 {
					t.Fatalf("http_duplex random download overhead %.3f%% > 0.40%%", hdOverheadPct)
				}
			}
		})
	}
}

func BenchmarkTunnelB9_CompressibleStructuredStream(b *testing.B) {
	payload := buildStructuredHTTPJSONPayload(2 * 1024 * 1024)
	srv := startPayloadFixtureServer(b, payload, 0)
	defer srv.stop()

	tm, _ := setupBenchHop(b, sessiontest.ServerOptions{
		SupportedSuites: []envelope.CipherSuite{envelope.SuiteAES128GCM},
		EnableWebSocket: true,
	})

	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		conn, err := tm.Dial(context.Background(), tunnel.DialRequest{HopSiteID: "bench-hop", Host: srv.host, Port: srv.port})
		if err != nil {
			b.Fatal(err)
		}
		got, err := io.ReadAll(conn)
		_ = conn.Close()
		if err != nil || !bytes.Equal(got, payload) {
			b.Fatalf("structured transfer len=%d err=%v", len(got), err)
		}
	}
}
