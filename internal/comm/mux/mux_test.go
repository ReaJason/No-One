package mux

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"noone/internal/comm/envelope"
)

func newTestPair(t *testing.T, clientCfgMod, serverCfgMod func(*Config)) (*Session, *Session) {
	t.Helper()
	return newTestPairWithSuite(t, envelope.SuiteAES128GCM, clientCfgMod, serverCfgMod)
}

func newTestPairWithSuite(t *testing.T, suite envelope.CipherSuite, clientCfgMod, serverCfgMod func(*Config)) (*Session, *Session) {
	t.Helper()
	psk := make([]byte, envelope.KeySize)
	for i := range psk {
		psk[i] = byte(0x20 + i)
	}
	var base [envelope.SiteBaseIDSize]byte
	for i := range base {
		base[i] = byte(0x70 + i)
	}
	keys, err := envelope.DeriveKeys(psk, base)
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
	}
	var cSalt, sSalt [envelope.SessionSaltSize]byte
	for i := range cSalt {
		cSalt[i] = byte(0x10 + i)
		sSalt[i] = byte(0x50 + i)
	}
	sessKeys, err := envelope.DeriveSessionKeys(keys.PRK, suite, cSalt, sSalt)
	if err != nil {
		t.Fatalf("DeriveSessionKeys: %v", err)
	}
	clientCodec, err := envelope.NewSessionCodec(sessKeys, true)
	if err != nil {
		t.Fatalf("NewSessionCodec client: %v", err)
	}
	serverCodec, err := envelope.NewSessionCodec(sessKeys, false)
	if err != nil {
		t.Fatalf("NewSessionCodec server: %v", err)
	}

	ct, st := NewPipeTransports()
	cCfg := Config{Role: RoleClient, Codec: clientCodec}
	sCfg := Config{Role: RoleServer, Codec: serverCodec}
	if clientCfgMod != nil {
		clientCfgMod(&cCfg)
	}
	if serverCfgMod != nil {
		serverCfgMod(&sCfg)
	}

	client, err := NewSession(ct, cCfg)
	if err != nil {
		t.Fatalf("NewSession client: %v", err)
	}
	server, err := NewSession(st, sCfg)
	if err != nil {
		t.Fatalf("NewSession server: %v", err)
	}
	t.Cleanup(func() {
		_ = client.Close()
		_ = server.Close()
		client.Wait()
		server.Wait()
	})
	return client, server
}

func TestMuxWindowBackpressureLargeTransfer(t *testing.T) {
	client, server := newTestPair(t, nil, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	payload := bytes.Repeat([]byte("0123456789abcdef"), 65536) // 1 MiB

	var wg sync.WaitGroup
	var received []byte
	var recvErr error
	wg.Go(func() {
		sStream, err := server.AcceptStream(ctx)
		if err != nil {
			recvErr = err
			return
		}
		if sStream.Target() != "fs.upload" {
			recvErr = errors.New("unexpected target: " + sStream.Target())
			return
		}
		received, recvErr = io.ReadAll(sStream)
		if recvErr != nil {
			return
		}
		_, _ = sStream.Write([]byte("OK"))
		_ = sStream.Close()
	})

	cStream, err := client.OpenStream(ctx, "fs.upload", map[string]any{"path": "/tmp/a.bin"})
	if err != nil {
		t.Fatalf("OpenStream: %v", err)
	}
	if cStream.ID() != 1 {
		t.Fatalf("expected odd client stream id 1, got %d", cStream.ID())
	}
	if _, err := cStream.Write(payload); err != nil {
		t.Fatalf("Write 1MiB: %v", err)
	}
	if err := cStream.CloseWrite(); err != nil {
		t.Fatalf("CloseWrite: %v", err)
	}
	ack, err := io.ReadAll(cStream)
	if err != nil {
		t.Fatalf("Read ack: %v", err)
	}
	wg.Wait()

	if recvErr != nil {
		t.Fatalf("server recv err: %v", recvErr)
	}
	if !bytes.Equal(received, payload) {
		t.Fatalf("payload mismatch: got %d bytes, want %d", len(received), len(payload))
	}
	if string(ack) != "OK" {
		t.Fatalf("ack mismatch: %q", ack)
	}
}

func TestMuxClockSkewOneHourTolerance(t *testing.T) {
	// Verify persistent NNEP/3.0 25B sessions are completely immune to +/- 1h clock skew.
	for _, skew := range []time.Duration{time.Hour, -time.Hour} {
		t.Run(skew.String(), func(t *testing.T) {
			client, server := newTestPairWithSuite(t, envelope.SuiteAES128CTRHMACSHA256,
				func(c *Config) {
					c.NowFunc = func() time.Time { return time.Now().Add(skew) }
				},
				func(c *Config) {
					c.UnaryHandler = func(ctx context.Context, req map[string]any) (map[string]any, uint8, error) {
						return map[string]any{"status": "ok", "pong": req["ping"]}, 0, nil
					}
				},
			)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			// StreamID=0 Unary RPC succeeds under +/- 1h skew
			reqBytes := []byte{0x07, 0, 0, 0, 1, 0, 4, 'p', 'i', 'n', 'g', 0x04, 0, 0, 0, 2, 'o', 'k'}
			hdr, plain, err := client.ExchangeUnary(ctx, envelope.ModeUnaryRPC, 0, reqBytes)
			if err != nil || hdr.StreamID != 0 || !bytes.Contains(plain, []byte("ok")) {
				t.Fatalf("ExchangeUnary under %v skew failed: hdr=%+v err=%v", skew, hdr, err)
			}

			// Bulk stream transfer succeeds under +/- 1h skew
			payload := bytes.Repeat([]byte("clock-skew-test!"), 32768) // 512 KiB
			var wg sync.WaitGroup
			var got []byte
			wg.Go(func() {
				st, aErr := server.AcceptStream(ctx)
				if aErr == nil {
					got, _ = io.ReadAll(st)
					_ = st.Close()
				}
			})
			cSt, err := client.OpenStream(ctx, "bulk", nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := cSt.Write(payload); err != nil {
				t.Fatal(err)
			}
			_ = cSt.CloseWrite()
			wg.Wait()
			if !bytes.Equal(got, payload) {
				t.Fatalf("bulk mismatch under %v skew: got=%d want=%d", skew, len(got), len(payload))
			}
		})
	}
}

func TestMuxHelloPolicySyncAndStreamSlotIsolation(t *testing.T) {
	var syncedEpoch atomic.Uint32
	client, _ := newTestPair(t,
		func(c *Config) {
			c.MaxStreams = 10
			c.ReservedAdmin = 4
			c.MaxTunnelStreams = 6
		},
		func(c *Config) {
			h := DefaultControllerMuxHello()
			h.RuntimeTier = 7
			h.MaxTotalStreams = 10
			h.ReservedAdminStreams = 4
			h.MaxTunnelStreams = 6
			c.LocalHello = &h
			c.PolicySyncHandler = func(_ context.Context, raw []byte) (uint16, error) {
				if len(raw) < 2 {
					return 0, errors.New("short policy")
				}
				ep := uint16(raw[0])<<8 | uint16(raw[1])
				syncedEpoch.Store(uint32(ep))
				return ep, nil
			}
		},
	)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. Exchange binary 29B MUX_HELLO
	local := DefaultControllerMuxHello()
	local.MaxTotalStreams = 128
	local.MaxTunnelStreams = 64
	eff, err := client.ExchangeMuxHello(ctx, local)
	if err != nil {
		t.Fatalf("ExchangeMuxHello: %v", err)
	}
	if eff.RuntimeTier != 7 || eff.MaxTotalStreams != 10 || eff.MaxTunnelStreams != 6 || !eff.TunnelSupported() {
		t.Fatalf("unexpected negotiated MUX_HELLO: %+v", eff)
	}

	// 2. Exchange binary POLICY_SYNC
	policyPayload := make([]byte, 15)
	policyPayload[0] = 0x00
	policyPayload[1] = 0x07 // epoch 7
	ackEpoch, err := client.SendPolicySync(ctx, policyPayload)
	if err != nil || ackEpoch != 7 || syncedEpoch.Load() != 7 {
		t.Fatalf("SendPolicySync: ack=%d synced=%d err=%v", ackEpoch, syncedEpoch.Load(), err)
	}

	// 3. Fill all 6 tunnel stream slots; 7th tunnel stream rejected, admin stream still succeeds!
	var openTunnels []*Stream
	for range 6 {
		st, oErr := client.OpenTunnelStream(ctx, TunnelOpenRequest{
			Version: 1, Family: FamilyIPv4, Port: 80, PolicyEpoch: 7, ConnectTimeoutMs: 5000, Host: "127.0.0.1",
		})
		if oErr != nil {
			t.Fatalf("OpenTunnelStream failed unexpectedly: %v", oErr)
		}
		openTunnels = append(openTunnels, st)
	}
	if _, err := client.OpenTunnelStream(ctx, TunnelOpenRequest{
		Version: 1, Family: FamilyIPv4, Port: 80, PolicyEpoch: 7, ConnectTimeoutMs: 5000, Host: "127.0.0.1",
	}); !errors.Is(err, ErrMaxStreams) {
		t.Fatalf("expected ErrMaxStreams on 7th tunnel stream, got %v", err)
	}

	// Admin stream must still succeed using reserved admin slots!
	adminSt, err := client.OpenStream(ctx, "fs.list", nil)
	if err != nil {
		t.Fatalf("admin stream failed while tunnel slots full: %v", err)
	}
	_ = adminSt.Close()
	for _, st := range openTunnels {
		_ = st.AbortLocal(ResetCodeClosed, "cleanup")
	}
}

func TestMuxDrainingClosePreservesTailData(t *testing.T) {
	client, server := newTestPair(t, nil, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tail := bytes.Repeat([]byte("TAIL-DATA-"), 10240) // 100 KiB
	var got []byte
	var readErr error
	var wg sync.WaitGroup
	wg.Go(func() {
		st, err := server.AcceptStream(ctx)
		if err != nil {
			readErr = err
			return
		}
		// Delay slightly before reading so client Close() enters StateDrainingClose.
		time.Sleep(30 * time.Millisecond)
		got, readErr = io.ReadAll(st)
		_ = st.Close()
	})

	cSt, err := client.OpenStream(ctx, "drain.test", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cSt.Write(tail); err != nil {
		t.Fatal(err)
	}
	// Normal Close() must drain already-written bytes and send FIN rather than truncating via RESET.
	if err := cSt.Close(); err != nil {
		t.Fatal(err)
	}

	wg.Wait()
	if readErr != nil {
		t.Fatalf("server read after draining Close failed: %v", readErr)
	}
	if !bytes.Equal(got, tail) {
		t.Fatalf("draining Close truncated data: got %d bytes, want %d", len(got), len(tail))
	}
}

func TestMuxBlockedStreamDoesNotStarveSiblingStream(t *testing.T) {
	client, server := newTestPair(t, nil, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	s1, err := client.OpenStream(ctx, "slow", nil)
	if err != nil {
		t.Fatalf("open s1: %v", err)
	}
	srvS1, err := server.AcceptStream(ctx)
	if err != nil {
		t.Fatalf("accept s1: %v", err)
	}
	defer srvS1.Close()

	blockDone := make(chan error, 1)
	go func() {
		_, wErr := s1.Write(make([]byte, DefaultInitialWindow+1024))
		blockDone <- wErr
	}()

	s2, err := client.OpenStream(ctx, "fast", nil)
	if err != nil {
		t.Fatalf("open s2: %v", err)
	}
	if s2.ID() != 3 {
		t.Fatalf("expected stream id 3, got %d", s2.ID())
	}
	srvS2, err := server.AcceptStream(ctx)
	if err != nil {
		t.Fatalf("accept s2: %v", err)
	}
	if _, err := s2.Write([]byte("ping")); err != nil {
		t.Fatalf("s2 write: %v", err)
	}
	_ = s2.CloseWrite()
	got, err := io.ReadAll(srvS2)
	if err != nil || string(got) != "ping" {
		t.Fatalf("srvS2 read: got=%q err=%v", got, err)
	}
	_ = srvS2.Close()

	buf := make([]byte, 128*1024)
	if _, err := io.ReadFull(srvS1, buf); err != nil {
		t.Fatalf("drain srvS1: %v", err)
	}
	if err := <-blockDone; err != nil {
		t.Fatalf("s1 blocked write failed: %v", err)
	}
	_ = s1.Close()
}

func TestMuxIdleTimeoutAndRevocation(t *testing.T) {
	client, server := newTestPair(t, func(c *Config) {
		c.IdleTimeout = 80 * time.Millisecond
	}, nil)
	ctx := context.Background()
	st, err := client.OpenStream(ctx, "ping", nil)
	if err != nil {
		t.Fatalf("OpenStream: %v", err)
	}
	srvSt, err := server.AcceptStream(ctx)
	if err != nil {
		t.Fatalf("AcceptStream: %v", err)
	}
	_ = st.Close()
	_ = srvSt.Close()

	select {
	case <-client.closedCh:
	case <-time.After(1 * time.Second):
		t.Fatal("expected idle session to close automatically")
	}

	var revoked atomic.Bool
	c2, s2 := newTestPair(t, func(c *Config) {
		c.CheckRevoked = revoked.Load
	}, nil)
	st2, err := c2.OpenStream(ctx, "log.tail", nil)
	if err != nil {
		t.Fatalf("OpenStream 2: %v", err)
	}
	_, err = s2.AcceptStream(ctx)
	if err != nil {
		t.Fatalf("AcceptStream 2: %v", err)
	}
	revoked.Store(true)
	if _, err := st2.Write([]byte("x")); err == nil {
		// pump may observe revocation asynchronously; force a control frame check
		if kaErr := c2.SendKeepalive(ctx); !errors.Is(kaErr, ErrSessionRevoked) {
			t.Fatalf("expected ErrSessionRevoked, got %v", kaErr)
		}
	}
	select {
	case <-c2.closedCh:
	case <-time.After(1 * time.Second):
		t.Fatal("expected revoked session to be closed")
	}
}

func TestMuxResetPropagatesBinaryStructuredError(t *testing.T) {
	client, server := newTestPair(t, nil, nil)
	ctx := context.Background()

	cStream, err := client.OpenStream(ctx, "cmd.exec", nil)
	if err != nil {
		t.Fatalf("OpenStream: %v", err)
	}
	sStream, err := server.AcceptStream(ctx)
	if err != nil {
		t.Fatalf("AcceptStream: %v", err)
	}
	if err := sStream.AbortLocal(ResetCodeDenied, "blocked by policy"); err != nil {
		t.Fatalf("AbortLocal: %v", err)
	}

	_, err = io.ReadAll(cStream)
	var resetErr *StreamResetError
	if !errors.As(err, &resetErr) || resetErr.CodeUint16 != ResetCodeDenied || resetErr.Code != "tunnel_denied" || resetErr.Message != "blocked by policy" {
		t.Fatalf("expected StreamResetError(0x0004/tunnel_denied), got %v", err)
	}
}

func TestMuxExchangeUnaryConcurrentAndIdleRefresh(t *testing.T) {
	client, _ := newTestPair(t, func(c *Config) {
		c.IdleTimeout = 150 * time.Millisecond
	}, func(c *Config) {
		c.UnaryHandler = func(ctx context.Context, req map[string]any) (map[string]any, uint8, error) {
			id, _ := req["id"].(string)
			return map[string]any{"status": "ok", "echo": id}, 0, nil
		}
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	for round := range 3 {
		time.Sleep(60 * time.Millisecond)
		var wg sync.WaitGroup
		errCh := make(chan error, 4)
		for i := range 4 {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				tag := string(rune('a'+round)) + string(rune('0'+idx))
				reqBytes := []byte{0x07, 0, 0, 0, 1, 0, 2, 'i', 'd', 0x04, 0, 0, 0, byte(len(tag))}
				reqBytes = append(reqBytes, []byte(tag)...)
				hdr, plain, err := client.ExchangeUnary(ctx, envelope.ModeUnaryRPC, 0, reqBytes)
				if err != nil {
					errCh <- err
					return
				}
				if hdr.Mode != envelope.ModeUnaryRPC || hdr.StreamID != 0 {
					errCh <- errors.New("unexpected response header")
					return
				}
				if !bytes.Contains(plain, []byte(tag)) {
					errCh <- errors.New("response payload mismatch")
				}
			}(i)
		}
		wg.Wait()
		close(errCh)
		for err := range errCh {
			t.Fatalf("round %d ExchangeUnary failed: %v", round, err)
		}
	}

	select {
	case <-client.closedCh:
	case <-time.After(1 * time.Second):
		t.Fatal("expected idle session to close after unary RPCs finished")
	}
}

func TestMuxExpandReceiveWindowAllowsLargeInFlightWithoutBlockingRead(t *testing.T) {
	client, server := newTestPair(t, nil, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	payload := bytes.Repeat([]byte("0123456789abcdef"), 3*65536) // 3 MiB

	var wg sync.WaitGroup
	var srvErr error
	wg.Go(func() {
		sStream, err := server.AcceptStream(ctx)
		if err != nil {
			srvErr = err
			return
		}
		if _, err := sStream.Write(payload); err != nil {
			srvErr = err
			return
		}
		_ = sStream.CloseWrite()
	})

	cStream, err := client.OpenStream(ctx, "fs.download", map[string]any{"path": "/tmp/big.bin"})
	if err != nil {
		t.Fatalf("OpenStream: %v", err)
	}
	cStream.ExpandReceiveWindow(DefaultReceiveWindow)

	got, err := io.ReadAll(cStream)
	wg.Wait()
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if srvErr != nil {
		t.Fatalf("server write: %v", srvErr)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("payload mismatch: got %d bytes, want %d", len(got), len(payload))
	}
}

func TestSessionTransportEOFDoesNotReportCleanStreamEOF(t *testing.T) {
	client, server := newTestPair(t, nil, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	wg.Go(func() {
		sStream, err := server.AcceptStream(ctx)
		if err != nil {
			return
		}
		_, _ = sStream.Write([]byte("partial-chunk"))
		time.Sleep(25 * time.Millisecond)
		_ = server.Close()
	})

	cStream, err := client.OpenStream(ctx, "fs.download", map[string]any{"path": "/tmp/partial.bin"})
	if err != nil {
		t.Fatalf("OpenStream: %v", err)
	}
	wg.Wait()
	<-client.closedCh

	buf := make([]byte, 64)
	var readBytes []byte
	var finalErr error
	for {
		n, rErr := cStream.Read(buf)
		if n > 0 {
			readBytes = append(readBytes, buf[:n]...)
		}
		if rErr != nil {
			finalErr = rErr
			break
		}
	}
	if string(readBytes) != "partial-chunk" {
		t.Fatalf("readBytes = %q, want %q", readBytes, "partial-chunk")
	}
	if errors.Is(finalErr, io.EOF) {
		t.Fatalf("abrupt transport EOF reported clean io.EOF instead of transport/session error")
	}
	if !errors.Is(finalErr, io.ErrUnexpectedEOF) && !errors.Is(finalErr, ErrSessionClosed) {
		t.Fatalf("unexpected error after transport EOF: %v", finalErr)
	}
}
