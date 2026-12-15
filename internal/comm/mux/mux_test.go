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
	ep := envelope.MakeEndpointID(base, [envelope.WorkerSubIDSize]byte{0, 0, 0, 1})

	ct, st := NewPipeTransports()
	cCfg := Config{Role: RoleClient, Keys: keys, EndpointID: ep}
	sCfg := Config{Role: RoleServer, Keys: keys, EndpointID: ep}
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

	// Transfer 1 MiB (> 4x the 256 KiB credit window) to force multiple StreamWindow refills.
	payload := bytes.Repeat([]byte("0123456789abcdef"), 65536)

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

func TestMuxBlockedStreamDoesNotStarveSiblingStream(t *testing.T) {
	client, server := newTestPair(t, nil, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Stream 1 will fill its entire 256 KiB window while server intentionally does NOT read it.
	s1, err := client.OpenStream(ctx, "slow", nil)
	if err != nil {
		t.Fatalf("open s1: %v", err)
	}
	srvS1, err := server.AcceptStream(ctx)
	if err != nil {
		t.Fatalf("accept s1: %v", err)
	}
	defer srvS1.Close()

	// Write 256 KiB + 1 KiB in background; the last 1 KiB blocks waiting for window credit.
	blockDone := make(chan error, 1)
	go func() {
		_, wErr := s1.Write(make([]byte, DefaultInitialWindow+1024))
		blockDone <- wErr
	}()

	// Stream 3 must complete immediately even while Stream 1 is blocked on sendWin == 0.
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

	// Unblock s1 by draining srvS1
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
	// 1. Idle timeout closes session automatically once active streams return to 0.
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

	// 2. Revocation immediately terminates active session & streams.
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
	if _, err := st2.Write([]byte("x")); !errors.Is(err, ErrSessionRevoked) {
		t.Fatalf("expected ErrSessionRevoked, got %v", err)
	}
	if !c2.IsClosed() {
		t.Fatal("expected revoked session to be closed")
	}
}

func TestMuxResetPropagatesStructuredError(t *testing.T) {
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
	if err := sStream.Reset("permission_denied", "blocked by policy"); err != nil {
		t.Fatalf("Reset: %v", err)
	}

	_, err = io.ReadAll(cStream)
	var resetErr *StreamResetError
	if !errors.As(err, &resetErr) || resetErr.Code != "permission_denied" {
		t.Fatalf("expected StreamResetError(permission_denied), got %v", err)
	}
}

func TestMuxExchangeUnaryConcurrentAndIdleRefresh(t *testing.T) {
	client, server := newTestPair(t, func(c *Config) {
		c.IdleTimeout = 120 * time.Millisecond
	}, func(c *Config) {
		c.UnaryHandler = func(ctx context.Context, hdr envelope.Header, req map[string]any) (map[string]any, uint8, error) {
			id, _ := req["id"].(string)
			return map[string]any{"status": "ok", "echo": id}, 0, nil
		}
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Unsolicited server handshake response with zero TraceID (as emitted by Java muxOpen) must be ignored cleanly.
	unsolicitedPlain := []byte{0x07, 0, 0, 0, 0}
	if err := server.sendFrame(envelope.ModeHandshake, 0, 0, [envelope.TraceIDSize]byte{}, unsolicitedPlain); err != nil {
		t.Fatalf("send unsolicited handshake: %v", err)
	}

	// Keep session alive past initial IdleTimeout via concurrent ExchangeUnary calls.
	for round := range 3 {
		time.Sleep(60 * time.Millisecond)
		var wg sync.WaitGroup
		errCh := make(chan error, 4)
		for i := range 4 {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				tag := string(rune('a'+round)) + string(rune('0'+idx))
				// Minimal NTLV map: {"id": tag}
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

	// Once unary activity stops, IdleTimeout must close the session.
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

	// Payload larger than DefaultReceiveWindow (2 MiB) so multiple async window refills occur.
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
		_ = sStream.Close()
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
		// Abruptly close the server session without sending StreamClose/FIN.
		_ = server.Close()
	})

	cStream, err := client.OpenStream(ctx, "fs.download", map[string]any{"path": "/tmp/partial.bin"})
	if err != nil {
		t.Fatalf("OpenStream: %v", err)
	}
	wg.Wait()
	// Ensure client readLoop has processed the transport EOF before reading.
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
