package session_test

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"noone/internal/comm/handshake"
	"noone/internal/comm/session"
	"noone/internal/comm/sessiontest"
	"noone/internal/comm/tunnel"
)

type singleHopTopology struct {
	hop  *tunnel.HopDescriptor
	sess session.EndpointSession
}

func (t *singleHopTopology) ResolveHop(siteID string) (*tunnel.HopDescriptor, bool) {
	if t.hop != nil && t.hop.SiteID == siteID {
		return t.hop, true
	}
	return nil, false
}

func (t *singleHopTopology) AcquireHopSession(_ context.Context, hop *tunnel.HopDescriptor) (session.EndpointSession, error) {
	if t.hop != nil && t.hop.SiteID == hop.SiteID && t.sess != nil {
		return t.sess, nil
	}
	return nil, &tunnel.Error{Code: tunnel.CodeProxySiteNotFound, Message: "hop not found"}
}

func TestEnsureStreamSessionWarmFastPathDoesNotBlockOnUpgradeMu(t *testing.T) {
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
	tcpAddr, ok := echoLn.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("unexpected listener addr type: %T", echoLn.Addr())
	}
	echoPort := uint16(tcpAddr.Port)

	fs := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
		EnableWebSocket: true,
		EnableTunnel:    true,
		StreamStaged:    true,
	})

	pol1 := tunnel.DefaultAllowAllPolicy(1)
	pol2 := tunnel.DefaultAllowAllPolicy(2)

	topo := &singleHopTopology{
		hop: &tunnel.HopDescriptor{
			SiteID:         "hop-warm-sess",
			Runtime:        "java",
			Available:      true,
			RouteKey:       "rk-warm-sess",
			RouteChain:     []string{"hop-warm-sess"},
			CompiledPolicy: pol1,
			MaxStreams:     32,
		},
		sess: fs.Session,
	}
	tm, err := tunnel.NewManager(topo, tunnel.DefaultTunnelSettings())
	if err != nil {
		t.Fatal(err)
	}
	defer tm.Close()

	// Cold dial establishes warm mux session at policy epoch 1.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c1, err := tm.Dial(ctx, tunnel.DialRequest{HopSiteID: "hop-warm-sess", Host: "127.0.0.1", Port: echoPort})
	if err != nil {
		t.Fatalf("cold dial: %v", err)
	}
	_ = c1.Close()

	warmMux := fs.Session.MuxSession()
	if warmMux == nil || warmMux.IsClosed() {
		t.Fatal("expected open warm mux session after cold dial")
	}
	if got := warmMux.AppliedPolicyEpoch(); got != 1 {
		t.Fatalf("AppliedPolicyEpoch = %d, want 1", got)
	}

	// Hold upgradeMu to simulate a concurrent caller performing a slow non-replacing check.
	unlock := session.LockUpgradeMuForTest(fs.Session)
	unlocked := false
	defer func() {
		if !unlocked {
			unlock()
		}
	}()

	// 1. Warm EnsureStreamSession with matching policy epoch MUST NOT block on upgradeMu.
	fastCtx, fastCancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer fastCancel()
	gotMux, gotMode, err := fs.Session.EnsureStreamSession(fastCtx, session.EnsureStreamOptions{
		RequireTunnel: true,
		PolicyPayload: pol1.BinaryPayload,
	})
	if err != nil {
		t.Fatalf("warm EnsureStreamSession (matching epoch) failed while upgradeMu held: %v", err)
	}
	if gotMux != warmMux || gotMode != handshake.TransportWebSocket {
		t.Fatalf("unexpected warm session: mux=%p (want %p) mode=%v", gotMux, warmMux, gotMode)
	}

	// 2. Warm EnsureStreamSession with no PolicyPayload MUST NOT block on upgradeMu.
	gotMux2, _, err := fs.Session.EnsureStreamSession(fastCtx, session.EnsureStreamOptions{
		PreferredMode: handshake.TransportWebSocket,
		RequireTunnel: true,
	})
	if err != nil {
		t.Fatalf("warm EnsureStreamSession (nil policy) failed while upgradeMu held: %v", err)
	}
	if gotMux2 != warmMux {
		t.Fatalf("expected same mux session %p, got %p", warmMux, gotMux2)
	}

	// 3. Warm tunnel.Manager.Dial MUST NOT block while upgradeMu is held.
	c2, err := tm.Dial(fastCtx, tunnel.DialRequest{HopSiteID: "hop-warm-sess", Host: "127.0.0.1", Port: echoPort})
	if err != nil {
		t.Fatalf("warm tunnel.Manager.Dial failed while upgradeMu held: %v", err)
	}
	if _, err := c2.Write([]byte("ok")); err != nil {
		_ = c2.Close()
		t.Fatalf("write on warm conn: %v", err)
	}
	buf := make([]byte, 2)
	if _, err := io.ReadFull(c2, buf); err != nil || string(buf) != "ok" {
		_ = c2.Close()
		t.Fatalf("echo on warm conn: %q err=%v", buf, err)
	}
	_ = c2.Close()

	// 4. Policy epoch mismatch MUST wait for upgradeMu, then run SendPolicySync once unlocked.
	syncDone := make(chan error, 1)
	go func() {
		ms, _, sErr := fs.Session.EnsureStreamSession(ctx, session.EnsureStreamOptions{
			RequireTunnel: true,
			PolicyPayload: pol2.BinaryPayload,
		})
		if sErr == nil && ms.AppliedPolicyEpoch() != 2 {
			sErr = errors.New("policy epoch was not updated to 2")
		}
		syncDone <- sErr
	}()

	select {
	case err := <-syncDone:
		t.Fatalf("epoch-mismatch EnsureStreamSession returned before upgradeMu was released: err=%v", err)
	case <-time.After(40 * time.Millisecond):
		// Expected: waiting on upgradeMu.
	}

	unlock()
	unlocked = true

	select {
	case err := <-syncDone:
		if err != nil {
			t.Fatalf("epoch-mismatch EnsureStreamSession failed after unlock: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for epoch-mismatch EnsureStreamSession after unlock")
	}

	// 5. Revocation MUST immediately return ErrCodeSiteRevoked even while upgradeMu is held.
	unlock2 := session.LockUpgradeMuForTest(fs.Session)
	defer unlock2()
	fs.Session.Revoke()

	_, _, err = fs.Session.EnsureStreamSession(fastCtx, session.EnsureStreamOptions{
		RequireTunnel: true,
		PolicyPayload: pol2.BinaryPayload,
	})
	if se, ok := errors.AsType[*session.SessionError](err); !ok || se.Code != session.ErrCodeSiteRevoked {
		t.Fatalf("revoked EnsureStreamSession err = %v, want ErrCodeSiteRevoked", err)
	}
}
