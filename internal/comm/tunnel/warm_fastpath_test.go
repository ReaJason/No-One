package tunnel_test

import (
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"noone/internal/comm/handshake"
	"noone/internal/comm/mux"
	"noone/internal/comm/session"
	"noone/internal/comm/sessiontest"
	"noone/internal/comm/tunnel"
)

type countingEndpointSession struct {
	session.EndpointSession
	ensureCalls atomic.Int64
	onEnsure    func()
}

func (c *countingEndpointSession) EnsureStreamSession(ctx context.Context, opts session.EnsureStreamOptions) (*mux.Session, handshake.TransportMode, error) {
	c.ensureCalls.Add(1)
	if c.onEnsure != nil {
		c.onEnsure()
	}
	return c.EndpointSession.EnsureStreamSession(ctx, opts)
}

type countingTopology struct {
	*staticTopology
	acquireCalls atomic.Int64
	onAcquire    func()
}

func (c *countingTopology) AcquireHopSession(ctx context.Context, hop *tunnel.HopDescriptor) (session.EndpointSession, error) {
	c.acquireCalls.Add(1)
	if c.onAcquire != nil {
		c.onAcquire()
	}
	return c.staticTopology.AcquireHopSession(ctx, hop)
}

func TestTunnelWarmFastPathSkipsSingleflightAndCoalescesMisses(t *testing.T) {
	echoHost, echoPort, stopEcho := startTCPEchoServer(t)
	defer stopEcho()

	fs := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
		EnableWebSocket: true,
		EnableTunnel:    true,
		StreamStaged:    true,
	})
	countingSess := &countingEndpointSession{EndpointSession: fs.Session}

	var gateMu sync.Mutex
	var acquireGate chan struct{}
	topo := &countingTopology{
		staticTopology: newStaticTopology(),
		onAcquire: func() {
			gateMu.Lock()
			g := acquireGate
			gateMu.Unlock()
			if g != nil {
				<-g
			}
		},
	}
	topo.Set(&tunnel.HopDescriptor{
		SiteID:         "hop-fast",
		Runtime:        "java",
		Available:      true,
		RouteKey:       "rk-1",
		RouteChain:     []string{"hop-fast"},
		CompiledPolicy: tunnel.DefaultAllowAllPolicy(1),
		MaxStreams:     64,
	}, countingSess)

	tm, err := tunnel.NewManager(topo, tunnel.DefaultTunnelSettings())
	if err != nil {
		t.Fatal(err)
	}
	defer tm.Close()

	var autoStagedCalls atomic.Int64
	tm.OnHopAutoStaged = func(string, handshake.TransportMode) {
		autoStagedCalls.Add(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. Cold start: 8 concurrent dials coalesce through singleflight into 1 AcquireHopSession + 1 EnsureStreamSession.
	gateMu.Lock()
	acquireGate = make(chan struct{})
	gateMu.Unlock()

	const coldWorkers = 8
	var wg sync.WaitGroup
	errCh := make(chan error, coldWorkers)
	for range coldWorkers {
		wg.Go(func() {
			conn, dErr := tm.Dial(ctx, tunnel.DialRequest{HopSiteID: "hop-fast", Host: echoHost, Port: echoPort})
			if dErr != nil {
				errCh <- dErr
				return
			}
			_ = conn.Close()
		})
	}

	time.Sleep(30 * time.Millisecond)
	gateMu.Lock()
	close(acquireGate)
	acquireGate = nil
	gateMu.Unlock()

	wg.Wait()
	close(errCh)
	for dErr := range errCh {
		t.Fatalf("cold concurrent dial failed: %v", dErr)
	}

	if got := topo.acquireCalls.Load(); got != 1 {
		t.Fatalf("cold AcquireHopSession calls = %d, want 1 (singleflight coalescing)", got)
	}
	if got := countingSess.ensureCalls.Load(); got != 1 {
		t.Fatalf("cold EnsureStreamSession calls = %d, want 1", got)
	}

	// Wait briefly for the async OnHopAutoStaged goroutine.
	deadline := time.Now().Add(time.Second)
	for autoStagedCalls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := autoStagedCalls.Load(); got != 1 {
		t.Fatalf("OnHopAutoStaged calls = %d, want 1", got)
	}

	// 2. Warm dials (sequential + concurrent) MUST hit the lock-free warm fast path
	// without invoking singleflight.DoChan / AcquireHopSession / EnsureStreamSession.
	for i := range 16 {
		conn, dErr := tm.Dial(ctx, tunnel.DialRequest{HopSiteID: "hop-fast", Host: echoHost, Port: echoPort})
		if dErr != nil {
			t.Fatalf("warm sequential dial %d: %v", i, dErr)
		}
		if _, wErr := conn.Write([]byte("hi")); wErr != nil {
			_ = conn.Close()
			t.Fatalf("warm write %d: %v", i, wErr)
		}
		buf := make([]byte, 2)
		if _, rErr := io.ReadFull(conn, buf); rErr != nil || string(buf) != "hi" {
			_ = conn.Close()
			t.Fatalf("warm read %d: %q %v", i, buf, rErr)
		}
		_ = conn.Close()
	}

	const warmWorkers = 16
	errCh2 := make(chan error, warmWorkers)
	for range warmWorkers {
		wg.Go(func() {
			conn, dErr := tm.Dial(ctx, tunnel.DialRequest{HopSiteID: "hop-fast", Host: echoHost, Port: echoPort})
			if dErr != nil {
				errCh2 <- dErr
				return
			}
			_ = conn.Close()
		})
	}
	wg.Wait()
	close(errCh2)
	for dErr := range errCh2 {
		t.Fatalf("warm concurrent dial failed: %v", dErr)
	}

	if got := topo.acquireCalls.Load(); got != 1 {
		t.Fatalf("warm AcquireHopSession calls = %d, want 1 (fast path must skip singleflight)", got)
	}
	if got := countingSess.ensureCalls.Load(); got != 1 {
		t.Fatalf("warm EnsureStreamSession calls = %d, want 1", got)
	}

	// 3. Policy epoch change: concurrent dials miss warm cache and coalesce through singleflight.
	topo.Set(&tunnel.HopDescriptor{
		SiteID:         "hop-fast",
		Runtime:        "java",
		Available:      true,
		RouteKey:       "rk-1",
		RouteChain:     []string{"hop-fast"},
		CompiledPolicy: tunnel.DefaultAllowAllPolicy(2),
		MaxStreams:     64,
	}, countingSess)

	gateMu.Lock()
	acquireGate = make(chan struct{})
	gateMu.Unlock()

	errCh3 := make(chan error, coldWorkers)
	for range coldWorkers {
		wg.Go(func() {
			conn, dErr := tm.Dial(ctx, tunnel.DialRequest{HopSiteID: "hop-fast", Host: echoHost, Port: echoPort})
			if dErr != nil {
				errCh3 <- dErr
				return
			}
			_ = conn.Close()
		})
	}
	time.Sleep(30 * time.Millisecond)
	gateMu.Lock()
	close(acquireGate)
	acquireGate = nil
	gateMu.Unlock()

	wg.Wait()
	close(errCh3)
	for dErr := range errCh3 {
		t.Fatalf("epoch-change concurrent dial failed: %v", dErr)
	}

	if got := topo.acquireCalls.Load(); got != 2 {
		t.Fatalf("post-epoch-change AcquireHopSession calls = %d, want 2 (coalesced)", got)
	}
	if got := fs.Session.MuxSession().AppliedPolicyEpoch(); got != 2 {
		t.Fatalf("AppliedPolicyEpoch = %d, want 2", got)
	}

	// Subsequent warm dial at epoch 2 hits the warm fast path again.
	conn, err := tm.Dial(ctx, tunnel.DialRequest{HopSiteID: "hop-fast", Host: echoHost, Port: echoPort})
	if err != nil {
		t.Fatalf("warm dial at epoch 2: %v", err)
	}
	_ = conn.Close()
	if got := topo.acquireCalls.Load(); got != 2 {
		t.Fatalf("warm epoch-2 AcquireHopSession calls = %d, want 2", got)
	}
}

func TestTunnelWarmFastPathInvalidationRevocationAndClose(t *testing.T) {
	echoHost, echoPort, stopEcho := startTCPEchoServer(t)
	defer stopEcho()

	setupHop := func(t *testing.T, siteID string) (*tunnel.Manager, *countingTopology, *sessiontest.FullServer) {
		t.Helper()
		fs := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
			EnableWebSocket: true,
			EnableTunnel:    true,
			StreamStaged:    true,
		})
		topo := &countingTopology{staticTopology: newStaticTopology()}
		topo.Set(&tunnel.HopDescriptor{
			SiteID:         siteID,
			Runtime:        "java",
			Available:      true,
			RouteKey:       "rk-v1",
			RouteChain:     []string{siteID},
			CompiledPolicy: tunnel.DefaultAllowAllPolicy(1),
			MaxStreams:     32,
		}, fs.Session)
		tm, err := tunnel.NewManager(topo, tunnel.DefaultTunnelSettings())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(tm.Close)
		return tm, topo, fs
	}

	t.Run("InvalidateHop", func(t *testing.T) {
		tm, topo, _ := setupHop(t, "hop-inv")
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		c1, err := tm.Dial(ctx, tunnel.DialRequest{HopSiteID: "hop-inv", Host: echoHost, Port: echoPort})
		if err != nil {
			t.Fatalf("initial dial: %v", err)
		}
		_ = c1.Close()
		if got := topo.acquireCalls.Load(); got != 1 {
			t.Fatalf("acquireCalls = %d, want 1", got)
		}

		tm.InvalidateHop("hop-inv")

		c2, err := tm.Dial(ctx, tunnel.DialRequest{HopSiteID: "hop-inv", Host: echoHost, Port: echoPort})
		if err != nil {
			t.Fatalf("dial after InvalidateHop: %v", err)
		}
		_ = c2.Close()
		if got := topo.acquireCalls.Load(); got != 2 {
			t.Fatalf("acquireCalls after InvalidateHop = %d, want 2", got)
		}
	})

	t.Run("MuxSessionClose", func(t *testing.T) {
		tm, topo, fs := setupHop(t, "hop-close")
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		c1, err := tm.Dial(ctx, tunnel.DialRequest{HopSiteID: "hop-close", Host: echoHost, Port: echoPort})
		if err != nil {
			t.Fatalf("initial dial: %v", err)
		}
		_ = c1.Close()
		oldMux := fs.Session.MuxSession()
		if oldMux == nil {
			t.Fatal("expected active mux session")
		}

		// Close the underlying mux session directly.
		_ = oldMux.Close()

		c2, err := tm.Dial(ctx, tunnel.DialRequest{HopSiteID: "hop-close", Host: echoHost, Port: echoPort})
		if err != nil {
			t.Fatalf("dial after mux close: %v", err)
		}
		_ = c2.Close()
		if got := topo.acquireCalls.Load(); got != 2 {
			t.Fatalf("acquireCalls after mux close = %d, want 2", got)
		}
		newMux := fs.Session.MuxSession()
		if newMux == nil || newMux == oldMux || newMux.IsClosed() {
			t.Fatalf("expected newly established open mux session, got %p (old %p)", newMux, oldMux)
		}
	})

	t.Run("RouteKeyChange", func(t *testing.T) {
		tm, topo, fs := setupHop(t, "hop-rk")
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		c1, err := tm.Dial(ctx, tunnel.DialRequest{HopSiteID: "hop-rk", Host: echoHost, Port: echoPort})
		if err != nil {
			t.Fatalf("initial dial: %v", err)
		}
		_ = c1.Close()

		topo.Set(&tunnel.HopDescriptor{
			SiteID:         "hop-rk",
			Runtime:        "java",
			Available:      true,
			RouteKey:       "rk-v2",
			RouteChain:     []string{"hop-rk"},
			CompiledPolicy: tunnel.DefaultAllowAllPolicy(1),
			MaxStreams:     32,
		}, fs.Session)

		c2, err := tm.Dial(ctx, tunnel.DialRequest{HopSiteID: "hop-rk", Host: echoHost, Port: echoPort})
		if err != nil {
			t.Fatalf("dial after routeKey change: %v", err)
		}
		_ = c2.Close()
		if got := topo.acquireCalls.Load(); got != 2 {
			t.Fatalf("acquireCalls after routeKey change = %d, want 2", got)
		}
	})

	t.Run("RevokeSite", func(t *testing.T) {
		tm, topo, fs := setupHop(t, "hop-rev")
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		c1, err := tm.Dial(ctx, tunnel.DialRequest{HopSiteID: "hop-rev", Host: echoHost, Port: echoPort})
		if err != nil {
			t.Fatalf("initial dial: %v", err)
		}
		_ = c1.Close()

		fs.Session.Revoke()

		_, err = tm.Dial(ctx, tunnel.DialRequest{HopSiteID: "hop-rev", Host: echoHost, Port: echoPort})
		if err == nil {
			t.Fatal("expected dial after RevokeSite to fail")
		}
		if se, ok := errors.AsType[*session.SessionError](err); !ok || se.Code != session.ErrCodeSiteRevoked {
			t.Fatalf("dial after RevokeSite err = %v, want wrapped ErrCodeSiteRevoked", err)
		}
		if got := topo.acquireCalls.Load(); got != 2 {
			t.Fatalf("acquireCalls after RevokeSite = %d, want 2 (must not reuse revoked warm entry)", got)
		}
	})
}

func TestTunnelWarmFastPathConcurrentInvalidateHop(t *testing.T) {
	echoHost, echoPort, stopEcho := startTCPEchoServer(t)
	defer stopEcho()

	t.Run("InvalidateDuringEnsureStreamSession", func(t *testing.T) {
		fs := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
			EnableWebSocket: true,
			EnableTunnel:    true,
			StreamStaged:    true,
		})

		var tm *tunnel.Manager
		var invalidatedOnce atomic.Bool
		countingSess := &countingEndpointSession{
			EndpointSession: fs.Session,
			onEnsure: func() {
				if invalidatedOnce.CompareAndSwap(false, true) {
					tm.InvalidateHop("hop-inflight-inv")
				}
			},
		}

		topo := &countingTopology{staticTopology: newStaticTopology()}
		topo.Set(&tunnel.HopDescriptor{
			SiteID:         "hop-inflight-inv",
			Runtime:        "java",
			Available:      true,
			RouteKey:       "rk-unchanged",
			RouteChain:     []string{"hop-inflight-inv"},
			CompiledPolicy: tunnel.DefaultAllowAllPolicy(1),
			MaxStreams:     32,
		}, countingSess)

		var err error
		tm, err = tunnel.NewManager(topo, tunnel.DefaultTunnelSettings())
		if err != nil {
			t.Fatal(err)
		}
		defer tm.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		c1, err := tm.Dial(ctx, tunnel.DialRequest{HopSiteID: "hop-inflight-inv", Host: echoHost, Port: echoPort})
		if err != nil {
			t.Fatalf("first dial with in-flight InvalidateHop: %v", err)
		}
		_ = c1.Close()

		if tunnel.HasWarmEntryForTest(tm, "hop-inflight-inv") {
			t.Fatal("warm cache must remain empty after in-flight InvalidateHop")
		}

		// With RouteKey unchanged and epSess.MuxSession() still open, the next Dial
		// must NOT hit a stale warm entry and must re-run AcquireHopSession.
		c2, err := tm.Dial(ctx, tunnel.DialRequest{HopSiteID: "hop-inflight-inv", Host: echoHost, Port: echoPort})
		if err != nil {
			t.Fatalf("second dial after in-flight InvalidateHop: %v", err)
		}
		_ = c2.Close()
		if got := topo.acquireCalls.Load(); got != 2 {
			t.Fatalf("acquireCalls after in-flight InvalidateHop = %d, want 2", got)
		}
		if !tunnel.HasWarmEntryForTest(tm, "hop-inflight-inv") {
			t.Fatal("expected warm cache to be populated by fresh dial")
		}

		// Third dial hits the freshly populated warm cache.
		c3, err := tm.Dial(ctx, tunnel.DialRequest{HopSiteID: "hop-inflight-inv", Host: echoHost, Port: echoPort})
		if err != nil {
			t.Fatalf("third dial: %v", err)
		}
		_ = c3.Close()
		if got := topo.acquireCalls.Load(); got != 2 {
			t.Fatalf("acquireCalls on warm third dial = %d, want 2", got)
		}
	})

	t.Run("StaleGenerationWarmEntryRejectedOnFastPath", func(t *testing.T) {
		fs := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
			EnableWebSocket: true,
			EnableTunnel:    true,
			StreamStaged:    true,
		})
		topo := &countingTopology{staticTopology: newStaticTopology()}
		topo.Set(&tunnel.HopDescriptor{
			SiteID:         "hop-stale-gen",
			Runtime:        "java",
			Available:      true,
			RouteKey:       "rk-unchanged",
			RouteChain:     []string{"hop-stale-gen"},
			CompiledPolicy: tunnel.DefaultAllowAllPolicy(1),
			MaxStreams:     32,
		}, fs.Session)

		tm, err := tunnel.NewManager(topo, tunnel.DefaultTunnelSettings())
		if err != nil {
			t.Fatal(err)
		}
		defer tm.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		c1, err := tm.Dial(ctx, tunnel.DialRequest{HopSiteID: "hop-stale-gen", Host: echoHost, Port: echoPort})
		if err != nil {
			t.Fatalf("initial dial: %v", err)
		}
		_ = c1.Close()
		if got := topo.acquireCalls.Load(); got != 1 {
			t.Fatalf("initial acquireCalls = %d, want 1", got)
		}

		// Simulate an invalidated generation while a pre-invalidation entry remains in hs.warm.
		tunnel.BumpInvalidateGenWithoutClearingWarmForTest(tm, "hop-stale-gen")

		c2, err := tm.Dial(ctx, tunnel.DialRequest{HopSiteID: "hop-stale-gen", Host: echoHost, Port: echoPort})
		if err != nil {
			t.Fatalf("dial with stale-gen warm entry: %v", err)
		}
		_ = c2.Close()
		if got := topo.acquireCalls.Load(); got != 2 {
			t.Fatalf("acquireCalls after stale-gen warm entry = %d, want 2", got)
		}

		// Subsequent dial hits the refreshed warm entry with the updated generation.
		c3, err := tm.Dial(ctx, tunnel.DialRequest{HopSiteID: "hop-stale-gen", Host: echoHost, Port: echoPort})
		if err != nil {
			t.Fatalf("warm dial after refresh: %v", err)
		}
		_ = c3.Close()
		if got := topo.acquireCalls.Load(); got != 2 {
			t.Fatalf("acquireCalls on refreshed warm dial = %d, want 2", got)
		}
	})

	t.Run("ConcurrentDialAndInvalidateHopStress", func(t *testing.T) {
		fs := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
			EnableWebSocket: true,
			EnableTunnel:    true,
			StreamStaged:    true,
		})
		topo := &countingTopology{staticTopology: newStaticTopology()}
		topo.Set(&tunnel.HopDescriptor{
			SiteID:         "hop-stress-inv",
			Runtime:        "java",
			Available:      true,
			RouteKey:       "rk-unchanged",
			RouteChain:     []string{"hop-stress-inv"},
			CompiledPolicy: tunnel.DefaultAllowAllPolicy(1),
			MaxStreams:     64,
		}, fs.Session)

		tm, err := tunnel.NewManager(topo, tunnel.DefaultTunnelSettings())
		if err != nil {
			t.Fatal(err)
		}
		defer tm.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		var stop atomic.Bool
		var wg sync.WaitGroup
		const workers = 6
		for range workers {
			wg.Go(func() {
				for !stop.Load() {
					c, dErr := tm.Dial(ctx, tunnel.DialRequest{HopSiteID: "hop-stress-inv", Host: echoHost, Port: echoPort})
					if dErr == nil {
						_ = c.Close()
					}
				}
			})
		}

		wg.Go(func() {
			for range 60 {
				tm.InvalidateHop("hop-stress-inv")
				time.Sleep(time.Millisecond)
			}
			stop.Store(true)
		})

		wg.Wait()

		tm.InvalidateHop("hop-stress-inv")
		if tunnel.HasWarmEntryForTest(tm, "hop-stress-inv") {
			t.Fatal("warm cache must be empty immediately after final InvalidateHop")
		}

		before := topo.acquireCalls.Load()
		c, err := tm.Dial(ctx, tunnel.DialRequest{HopSiteID: "hop-stress-inv", Host: echoHost, Port: echoPort})
		if err != nil {
			t.Fatalf("post-stress dial: %v", err)
		}
		_ = c.Close()
		if got := topo.acquireCalls.Load(); got != before+1 {
			t.Fatalf("post-stress acquireCalls = %d, want %d", got, before+1)
		}
	})
}
