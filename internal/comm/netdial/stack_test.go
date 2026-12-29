package netdial

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestEndpointStackCustomDialContextAndTLSALPN(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Proto", r.Proto)
		_, _ = w.Write([]byte("ok:" + r.Proto))
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()

	var dialCount atomic.Int32
	stack, err := NewEndpointStack(StackConfig{
		RouteKey:  "route-test",
		TLSVerify: false,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			dialCount.Add(1)
			var d net.Dialer
			return d.DialContext(ctx, network, addr)
		},
		Pool: SiteProxyPoolOptions(),
	})
	if err != nil {
		t.Fatalf("NewEndpointStack: %v", err)
	}
	defer stack.Close()

	// H2+H1 client negotiates h2 via uTLS over custom DialContext
	resp, err := stack.HTTPClient(true).Get(srv.URL)
	if err != nil {
		t.Fatalf("H2 GET failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.ProtoMajor != 2 || string(body) != "ok:HTTP/2.0" {
		t.Fatalf("expected HTTP/2.0 over custom DialContext, got proto=%s body=%q", resp.Proto, body)
	}

	// H1-only client forces HTTP/1.1
	resp1, err := stack.HTTPClient(false).Get(srv.URL)
	if err != nil {
		t.Fatalf("H1 GET failed: %v", err)
	}
	body1, _ := io.ReadAll(resp1.Body)
	_ = resp1.Body.Close()
	if resp1.ProtoMajor != 1 || string(body1) != "ok:HTTP/1.1" {
		t.Fatalf("expected HTTP/1.1 on H1 client, got proto=%s body=%q", resp1.Proto, body1)
	}

	if dialCount.Load() < 2 {
		t.Fatalf("expected custom DialContext invoked for both clients, got %d", dialCount.Load())
	}

	// Close teardowns active & future dials
	stack.Close()
	if _, err := stack.HTTPClient(true).Get(srv.URL); err == nil {
		t.Fatal("expected request after Close to fail")
	}
}

func TestEndpointStackProxyConflictRejected(t *testing.T) {
	_, err := NewEndpointStack(StackConfig{
		ProxyURL: "http://127.0.0.1:8080",
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return nil, errors.New("unused")
		},
	})
	if !errors.Is(err, ErrProxyConflict) {
		t.Fatalf("expected ErrProxyConflict, got %v", err)
	}
}

func TestEndpointStackCloseEvictsActiveConn(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	accepted := make(chan net.Conn, 1)
	go func() {
		c, aErr := ln.Accept()
		if aErr == nil {
			accepted <- c
		}
	}()

	stack, err := NewEndpointStack(StackConfig{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, addr)
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	errCh := make(chan error, 1)
	go func() {
		_, getErr := stack.HTTPClient(false).Get("http://" + ln.Addr().String())
		errCh <- getErr
	}()

	srvConn := <-accepted
	defer srvConn.Close()
	stack.Close()

	select {
	case getErr := <-errCh:
		if getErr == nil {
			t.Fatal("expected in-flight HTTP request to abort on stack.Close()")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for active connection teardown on stack.Close()")
	}
	_ = tls.VersionTLS13
}

func TestEndpointStackDialContextUsesCustomDialerForRealTCPAndRejectsAfterClose(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	serverDone := make(chan error, 1)
	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr != nil {
			serverDone <- acceptErr
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		buf := make([]byte, 4)
		if _, readErr := io.ReadFull(conn, buf); readErr != nil {
			serverDone <- readErr
			return
		}
		_, writeErr := conn.Write(append([]byte("ok:"), buf...))
		serverDone <- writeErr
	}()

	var dialCount atomic.Int32
	var dialedAddress atomic.Value
	stack, err := NewEndpointStack(StackConfig{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			dialCount.Add(1)
			dialedAddress.Store(addr)
			var dialer net.Dialer
			return dialer.DialContext(ctx, network, addr)
		},
	})
	if err != nil {
		t.Fatalf("NewEndpointStack: %v", err)
	}
	defer stack.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := stack.DialContext(ctx, "tcp", listener.Addr().String())
	if err != nil {
		t.Fatalf("DialContext: %v", err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatalf("write TCP payload: %v", err)
	}
	response := make([]byte, 7)
	if _, err := io.ReadFull(conn, response); err != nil {
		t.Fatalf("read TCP response: %v", err)
	}
	if string(response) != "ok:ping" {
		t.Fatalf("TCP response = %q", response)
	}
	if err := <-serverDone; err != nil {
		t.Fatalf("TCP test server: %v", err)
	}
	if dialCount.Load() != 1 {
		t.Fatalf("custom dialer calls = %d, want 1", dialCount.Load())
	}
	if got, _ := dialedAddress.Load().(string); got != listener.Addr().String() {
		t.Fatalf("dialed address = %q, want %q", got, listener.Addr().String())
	}

	stack.Close()
	if _, err := stack.DialContext(ctx, "tcp", listener.Addr().String()); !errors.Is(err, ErrStackClosed) {
		t.Fatalf("DialContext after Close error = %v, want ErrStackClosed", err)
	}
}
