package session_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/mux"
	"noone/internal/comm/session"
	"noone/internal/comm/sessiontest"
	"noone/internal/comm/tunnel"
)

func TestNNEP4AdaptiveGzipAndDecompressLimit(t *testing.T) {
	compressible := bytes.Repeat([]byte(`{"key":"value","status":"ok","items":[1,2,3,4,5]}`+"\n"), 128)
	comp, ok := envelope.TryCompressGzipAdaptive(compressible)
	if !ok || len(comp) >= len(compressible)*85/100 {
		t.Fatalf("expected >=15%% compression on JSON text: raw=%d comp=%d ok=%v", len(compressible), len(comp), ok)
	}
	roundTrip, err := envelope.DecompressGzipLimited(comp, len(compressible))
	if err != nil || !bytes.Equal(roundTrip, compressible) {
		t.Fatalf("DecompressGzipLimited mismatch: err=%v", err)
	}
	if _, err := envelope.DecompressGzipLimited(comp, len(compressible)-1); !errors.Is(err, envelope.ErrGzipDecompressLimit) {
		t.Fatalf("expected ErrGzipDecompressLimit, got %v", err)
	}

	// High-entropy pseudo-random block must be bypassed by LikelyCompressible in O(1).
	highEntropy := make([]byte, 16*1024)
	var x uint64 = 0x9e3779b97f4a7c15
	for i := range highEntropy {
		x ^= x << 13
		x ^= x >> 7
		x ^= x << 17
		highEntropy[i] = byte(x)
	}
	if envelope.LikelyCompressible(highEntropy) {
		t.Fatal("expected high-entropy payload to be classified incompressible")
	}
}

func TestNNEP4InlineHandshakeWebSocketProbeReuseCoalescingAndWriteTo(t *testing.T) {
	echoLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echoLn.Close()
	go func() {
		for {
			c, aErr := echoLn.Accept()
			if aErr != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()
	echoAddr, ok := echoLn.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("unexpected addr %T", echoLn.Addr())
	}

	largeText := string(bytes.Repeat([]byte("diag-snapshot-line: property=value\n"), 400))
	fs := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
		EnableWebSocket:  true,
		EnableHTTPDuplex: true,
		EnableTunnel:     true,
		StreamStaged:     true,
		Handler: func(_ context.Context, req map[string]any) map[string]any {
			return map[string]any{
				"status": "ok",
				"data": map[string]any{
					"snapshot": largeText,
					"echo_len": int32(len(req)),
				},
			}
		},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	pol, err := tunnel.CompilePolicy(tunnel.SitePolicy{
		SiteID:      "ws-nnep4",
		PolicyEpoch: 11,
		Mode:        tunnel.PolicyModeAllowAll,
	})
	if err != nil {
		t.Fatal(err)
	}

	muxSess, mode, err := fs.Session.EnsureStreamSession(ctx, session.EnsureStreamOptions{
		PreferredMode: handshake.TransportWebSocket,
		RequireTunnel: true,
		PolicyPayload: pol.BinaryPayload,
	})
	if err != nil {
		t.Fatalf("EnsureStreamSession: %v", err)
	}
	if mode != handshake.TransportWebSocket {
		t.Fatalf("mode = %s, want websocket", mode)
	}
	hello, negotiated := muxSess.NegotiatedHello()
	if !negotiated || hello.MuxVersion != mux.MuxVersion || (hello.Flags&mux.MuxHelloFlagCoalescedFrames) == 0 || (hello.Flags&mux.MuxHelloFlagStreamGzip) == 0 {
		t.Fatalf("unexpected negotiated hello: %+v negotiated=%v", hello, negotiated)
	}
	if muxSess.AppliedPolicyEpoch() != 11 {
		t.Fatalf("AppliedPolicyEpoch = %d, want 11", muxSess.AppliedPolicyEpoch())
	}

	wsConnsBefore := fs.WSConnCount()
	if wsConnsBefore != 1 {
		t.Fatalf("expected 1 WS connection after upgrade, got %d", wsConnsBefore)
	}

	// Repeated Handshake (CheckConnection) must reuse activeMux StreamID=0 with 0 new WS connections!
	for range 3 {
		caps, hErr := fs.Session.Handshake(ctx)
		if hErr != nil || !caps.Capabilities.GzipSupported {
			t.Fatalf("Handshake over active WS mux failed: caps=%+v err=%v", caps, hErr)
		}
	}
	if fs.WSConnCount() != wsConnsBefore {
		t.Fatalf("Handshake opened extra WS connections: before=%d after=%d", wsConnsBefore, fs.WSConnCount())
	}

	// Compressible StreamID=0 UnaryRPC response round-trips cleanly via SessFlagGzip.
	data, err := fs.Session.CallAPI(ctx, "diag.snapshot", map[string]any{"blob": largeText})
	if err != nil || data["snapshot"] != largeText {
		t.Fatalf("CallAPI large compressible payload failed: err=%v", err)
	}

	// Optimistic 0-RTT tunnel stream + io.WriterTo zero-copy read.
	st, err := muxSess.OpenTunnelStream(ctx, mux.TunnelOpenRequest{
		Version:          mux.TunnelOpenVersion,
		Family:           mux.FamilyIPv4,
		Port:             uint16(echoAddr.Port),
		PolicyEpoch:      11,
		ConnectTimeoutMs: 3000,
		Host:             "127.0.0.1",
	})
	if err != nil {
		t.Fatalf("OpenTunnelStream: %v", err)
	}
	streamPayload := bytes.Repeat([]byte("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n\r\n{\"hello\":\"nnep4\"}\n"), 1024)
	errCh := make(chan error, 1)
	go func() {
		_, wErr := st.Write(streamPayload)
		_ = st.CloseWrite()
		errCh <- wErr
	}()

	var sink bytes.Buffer
	written, err := st.WriteTo(&sink)
	if err != nil {
		t.Fatalf("Stream.WriteTo: %v", err)
	}
	if wErr := <-errCh; wErr != nil {
		t.Fatalf("Stream.Write: %v", wErr)
	}
	if int(written) != len(streamPayload) || !bytes.Equal(sink.Bytes(), streamPayload) {
		t.Fatalf("WriteTo payload mismatch: got=%d want=%d", written, len(streamPayload))
	}
	_ = st.Close()
}
