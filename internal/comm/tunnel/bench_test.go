package tunnel_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/netdial"
	"noone/internal/comm/session"
	"noone/internal/comm/sessiontest"
	"noone/internal/comm/tunnel"
)

func startSinkSourceServer(t testing.TB, sendBytes int) (string, uint16, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	chunk := make([]byte, 64*1024)
	for i := range chunk {
		chunk[i] = byte(i)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				if sendBytes > 0 {
					rem := sendBytes
					for rem > 0 {
						n := min(len(chunk), rem)
						if _, wErr := conn.Write(chunk[:n]); wErr != nil {
							return
						}
						rem -= n
					}
					if tc, ok := conn.(*net.TCPConn); ok {
						_ = tc.CloseWrite()
					}
					_, _ = io.Copy(io.Discard, conn)
					return
				}
				_, _ = io.Copy(conn, conn)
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

func setupBenchHop(b *testing.B, opts sessiontest.ServerOptions) (*tunnel.Manager, *sessiontest.FullServer) {
	b.Helper()
	opts.EnableTunnel = true
	opts.StreamStaged = true
	fs := sessiontest.NewFullServer(b, opts)
	topo := newStaticTopology()
	topo.Set(&tunnel.HopDescriptor{
		SiteID:         "bench-hop",
		Runtime:        "java",
		Available:      true,
		RouteKey:       "rk-bench",
		RouteChain:     []string{"bench-hop"},
		CompiledPolicy: tunnel.DefaultAllowAllPolicy(1),
		MaxStreams:     128,
	}, fs.Session)
	tm, err := tunnel.NewManager(topo, tunnel.DefaultTunnelSettings())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(tm.Close)
	return tm, fs
}

// B1: Single-stream throughput over WebSocket + AES-128-GCM.
func BenchmarkTunnelB1_SingleStreamThroughput(b *testing.B) {
	const transferSize = 4 * 1024 * 1024
	host, port, stop := startSinkSourceServer(b, transferSize)
	defer stop()

	tm, _ := setupBenchHop(b, sessiontest.ServerOptions{
		SupportedSuites: []envelope.CipherSuite{envelope.SuiteAES128GCM},
		EnableWebSocket: true,
	})

	b.SetBytes(transferSize)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		conn, err := tm.Dial(context.Background(), tunnel.DialRequest{HopSiteID: "bench-hop", Host: host, Port: port})
		if err != nil {
			b.Fatal(err)
		}
		n, err := io.Copy(io.Discard, conn)
		_ = conn.Close()
		if err != nil || n != transferSize {
			b.Fatalf("transfer n=%d err=%v", n, err)
		}
	}
}

// B2: 64 concurrent mixed streams (32 data streams + 32 small RPC echo streams).
func BenchmarkTunnelB2_Concurrent64Mixed(b *testing.B) {
	echoHost, echoPort, stopEcho := startTCPEchoServer(b)
	defer stopEcho()

	tm, _ := setupBenchHop(b, sessiontest.ServerOptions{
		SupportedSuites: []envelope.CipherSuite{envelope.SuiteAES128GCM},
		EnableWebSocket: true,
	})
	dataPayload := bytes.Repeat([]byte{0xAB}, 32*1024)
	rpcPayload := []byte("ping-rpc-payload")

	b.SetBytes(int64(32*len(dataPayload) + 32*len(rpcPayload)))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		var wg sync.WaitGroup
		errCh := make(chan error, 64)
		for i := range 64 {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				payload := rpcPayload
				if idx < 32 {
					payload = dataPayload
				}
				conn, err := tm.Dial(context.Background(), tunnel.DialRequest{HopSiteID: "bench-hop", Host: echoHost, Port: echoPort})
				if err != nil {
					errCh <- err
					return
				}
				defer conn.Close()
				go func() {
					_, _ = conn.Write(payload)
					_ = conn.CloseWrite()
				}()
				got, err := io.ReadAll(conn)
				if err != nil || len(got) != len(payload) {
					errCh <- fmt.Errorf("stream %d len=%d err=%w", idx, len(got), err)
				}
			}(i)
		}
		wg.Wait()
		close(errCh)
		for err := range errCh {
			b.Fatal(err)
		}
	}
}

// B3: Binary pipelined HTTPDuplex throughput.
func BenchmarkTunnelB3_BinaryHTTPDuplexThroughput(b *testing.B) {
	const transferSize = 2 * 1024 * 1024
	host, port, stop := startSinkSourceServer(b, transferSize)
	defer stop()

	tm, _ := setupBenchHop(b, sessiontest.ServerOptions{
		SupportedSuites:  []envelope.CipherSuite{envelope.SuiteAES128GCM},
		EnableHTTPDuplex: true,
	})

	b.SetBytes(transferSize)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		conn, err := tm.Dial(context.Background(), tunnel.DialRequest{HopSiteID: "bench-hop", Host: host, Port: port})
		if err != nil {
			b.Fatal(err)
		}
		n, err := io.Copy(io.Discard, conn)
		_ = conn.Close()
		if err != nil || n != transferSize {
			b.Fatalf("duplex transfer n=%d err=%v", n, err)
		}
	}
}

// B4: Multi-hop (2-hop & 4-hop) tunnel throughput.
func BenchmarkTunnelB4_MultiHop(b *testing.B) {
	const transferSize = 512 * 1024
	host, port, stop := startSinkSourceServer(b, transferSize)
	defer stop()

	for _, hops := range []int{2, 4} {
		b.Run(fmt.Sprintf("%d-hop", hops), func(b *testing.B) {
			topo := newStaticTopology()
			tm, err := tunnel.NewManager(topo, tunnel.DefaultTunnelSettings())
			if err != nil {
				b.Fatal(err)
			}
			defer tm.Close()
			sessMgr := session.NewManager()
			defer sessMgr.Close()

			var prevID string
			var chain []string
			for i := 1; i <= hops; i++ {
				siteID := fmt.Sprintf("bh-%d", i)
				chain = append(append([]string(nil), chain...), siteID)
				psk := bytes.Repeat([]byte{byte(0x40 + i)}, envelope.KeySize)
				fs := sessiontest.NewFullServer(b, sessiontest.ServerOptions{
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
					Timeout:    10 * time.Second,
				}
				if prevID != "" {
					spec.DialContext = tm.SiteNetDialer(prevID, "rk-"+prevID, nil, false)
					spec.PoolOptions = netdial.SiteProxyPoolOptions()
				}
				epSess, err := sessMgr.RegisterSite(spec)
				if err != nil {
					b.Fatal(err)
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
				prevID = siteID
			}

			b.SetBytes(transferSize)
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				conn, err := tm.Dial(context.Background(), tunnel.DialRequest{HopSiteID: prevID, Host: host, Port: port})
				if err != nil {
					b.Fatal(err)
				}
				n, err := io.Copy(io.Discard, conn)
				_ = conn.Close()
				if err != nil || n != transferSize {
					b.Fatalf("multihop transfer n=%d err=%v", n, err)
				}
			}
		})
	}
}

// B5: Backpressure & adaptive window transfer across slow reader.
func BenchmarkTunnelB5_BackpressureWindowTransfer(b *testing.B) {
	const transferSize = 1024 * 1024
	host, port, stop := startSinkSourceServer(b, transferSize)
	defer stop()

	tm, _ := setupBenchHop(b, sessiontest.ServerOptions{
		EnableWebSocket: true,
	})

	b.SetBytes(transferSize)
	b.ReportAllocs()
	b.ResetTimer()
	buf := make([]byte, 16*1024)
	for range b.N {
		conn, err := tm.Dial(context.Background(), tunnel.DialRequest{HopSiteID: "bench-hop", Host: host, Port: port})
		if err != nil {
			b.Fatal(err)
		}
		var total int64
		for {
			n, rErr := conn.Read(buf)
			total += int64(n)
			if errors.Is(rErr, io.EOF) {
				break
			}
			if rErr != nil {
				_ = conn.Close()
				b.Fatal(rErr)
			}
		}
		_ = conn.Close()
		if total != transferSize {
			b.Fatalf("total=%d want=%d", total, transferSize)
		}
	}
}

// B6: Short connection churn verifying zero leaked active streams.
func BenchmarkTunnelB6_ShortConnChurn(b *testing.B) {
	echoHost, echoPort, stop := startTCPEchoServer(b)
	defer stop()

	tm, _ := setupBenchHop(b, sessiontest.ServerOptions{
		EnableWebSocket: true,
	})
	msg := []byte("churn-ping")
	buf := make([]byte, len(msg))

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for range 16 {
			conn, err := tm.Dial(context.Background(), tunnel.DialRequest{HopSiteID: "bench-hop", Host: echoHost, Port: echoPort})
			if err != nil {
				b.Fatal(err)
			}
			if _, err := conn.Write(msg); err != nil {
				_ = conn.Close()
				b.Fatal(err)
			}
			if _, err := io.ReadFull(conn, buf); err != nil {
				_ = conn.Close()
				b.Fatal(err)
			}
			_ = conn.Close()
		}
	}
	b.StopTimer()
	if snap := tm.MetricsSnapshot(); snap.GlobalActiveStreams != 0 {
		b.Fatalf("leaked active streams after churn: %d", snap.GlobalActiveStreams)
	}
}

// B7: Stateless 64B NNEP/3.0 frame crypto throughput across suites 0x01, 0x02, 0x04.
func BenchmarkTunnelB7_Stateless64BFrameCrypto(b *testing.B) {
	psk := make([]byte, envelope.KeySize)
	_, _ = rand.Read(psk)
	baseID, _ := envelope.DefaultSiteBaseID(psk)
	keys, _ := envelope.DeriveKeys(psk, baseID)
	epID := envelope.MakeEndpointID(baseID, [envelope.WorkerSubIDSize]byte{0, 0, 0, 1})
	traceID, _ := envelope.NewTraceID()

	cases := []struct {
		name  string
		suite envelope.CipherSuite
		size  int
	}{
		{"AES128GCM_64KiB", envelope.SuiteAES128GCM, 64 * 1024},
		{"AES128CTRHMAC_64KiB", envelope.SuiteAES128CTRHMACSHA256, 64 * 1024},
		{"ChaCha20HMAC_4KiB", envelope.SuiteChaCha20HMACSHA256, 4 * 1024},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			plain := make([]byte, tc.size)
			_, _ = rand.Read(plain)
			now := uint32(time.Now().Unix())
			b.SetBytes(int64(tc.size))
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				nonce, _ := envelope.MakeStatelessNonce(now)
				wire, err := envelope.PackFrame(keys, envelope.Header{
					Mode:        envelope.ModeUnaryRPC,
					CipherSuite: tc.suite,
					EndpointID:  epID,
					Nonce:       nonce,
					TraceID:     traceID,
				}, plain)
				if err != nil {
					b.Fatal(err)
				}
				if _, _, err := envelope.UnpackFrame(keys, wire, envelope.UnpackOptions{
					NowUnix:            now,
					SkipTimestampCheck: true,
				}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// B8: Slow consumer CloseWrite half-close integrity benchmark.
func BenchmarkTunnelB8_SlowConsumerCloseWriteHalfClose(b *testing.B) {
	suffix := []byte(":tail-complete")
	host, port, stop := startHalfCloseResponderServer(b, suffix)
	defer stop()

	tm, _ := setupBenchHop(b, sessiontest.ServerOptions{
		EnableWebSocket: true,
	})
	payload := bytes.Repeat([]byte{0x5A}, 64*1024)

	b.SetBytes(int64(len(payload) + len(suffix)))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		conn, err := tm.Dial(context.Background(), tunnel.DialRequest{HopSiteID: "bench-hop", Host: host, Port: port})
		if err != nil {
			b.Fatal(err)
		}
		if _, err := conn.Write(payload); err != nil {
			_ = conn.Close()
			b.Fatal(err)
		}
		if err := conn.CloseWrite(); err != nil {
			_ = conn.Close()
			b.Fatal(err)
		}
		got, err := io.ReadAll(conn)
		_ = conn.Close()
		if err != nil || len(got) != len(payload)+len(suffix) {
			b.Fatalf("half-close len=%d err=%v", len(got), err)
		}
	}
}
