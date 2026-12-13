package nnep_test

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"noone/internal/nnep"
)

func newMockNNEPPingHandler(t *testing.T, keys nnep.DerivedKeys, runtimeName string) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "read failed", http.StatusBadRequest)
			return
		}
		now := uint32(time.Now().Unix())
		hdr, kv, err := nnep.UnpackFrame(keys, false, body, now)
		if err != nil || string(kv["op"]) != "ping" {
			http.Error(w, "bad nnep frame", http.StatusBadRequest)
			return
		}
		resp, err := nnep.PackFrame(keys, true, map[string][]byte{
			"status":  []byte("ok"),
			"pong":    []byte("1"),
			"runtime": []byte(runtimeName),
		}, now, &hdr.Nonce)
		if err != nil {
			http.Error(w, "pack failed", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(resp)
	})
}

func startTestHTTPProxy(t *testing.T, expectedUser, expectedPass string) (addr string, hits *atomic.Int32) {
	t.Helper()
	var count atomic.Int32
	expectedAuth := ""
	if expectedUser != "" || expectedPass != "" {
		expectedAuth = "Basic " + base64.StdEncoding.EncodeToString([]byte(expectedUser+":"+expectedPass))
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if expectedAuth != "" && r.Header.Get("Proxy-Authorization") != expectedAuth {
			w.Header().Set("Proxy-Authenticate", `Basic realm="test-proxy"`)
			http.Error(w, "proxy auth required", http.StatusProxyAuthRequired)
			return
		}
		count.Add(1)
		if r.Method == http.MethodConnect {
			dst, err := net.DialTimeout("tcp", r.Host, 5*time.Second)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadGateway)
				return
			}
			hj, ok := w.(http.Hijacker)
			if !ok {
				_ = dst.Close()
				http.Error(w, "hijack unsupported", http.StatusInternalServerError)
				return
			}
			clientConn, _, err := hj.Hijack()
			if err != nil {
				_ = dst.Close()
				return
			}
			_, _ = clientConn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
			go func() {
				defer dst.Close()
				defer clientConn.Close()
				_, _ = io.Copy(dst, clientConn)
			}()
			go func() {
				defer dst.Close()
				defer clientConn.Close()
				_, _ = io.Copy(clientConn, dst)
			}()
			return
		}

		// Standard HTTP forward proxy
		outReq, err := http.NewRequestWithContext(r.Context(), r.Method, r.RequestURI, r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		for k, vals := range r.Header {
			if strings.EqualFold(k, "Proxy-Authorization") || strings.EqualFold(k, "Proxy-Connection") {
				continue
			}
			for _, v := range vals {
				outReq.Header.Add(k, v)
			}
		}
		resp, err := http.DefaultTransport.RoundTrip(outReq)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		for k, vals := range resp.Header {
			for _, v := range vals {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}))
	t.Cleanup(srv.Close)
	return strings.TrimPrefix(srv.URL, "http://"), &count
}

func startTestSOCKS5Proxy(t *testing.T, expectedUser, expectedPass string) (addr string, hits *atomic.Int32) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen socks5: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	var count atomic.Int32
	requireAuth := expectedUser != "" || expectedPass != ""

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go handleSOCKS5Conn(conn, requireAuth, expectedUser, expectedPass, &count)
		}
	}()
	return ln.Addr().String(), &count
}

func handleSOCKS5Conn(conn net.Conn, requireAuth bool, expectedUser, expectedPass string, count *atomic.Int32) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))

	// Greeting: VER, NMETHODS, METHODS...
	hdr := make([]byte, 2)
	if _, err := io.ReadFull(conn, hdr); err != nil || hdr[0] != 0x05 {
		return
	}
	methods := make([]byte, hdr[1])
	if _, err := io.ReadFull(conn, methods); err != nil {
		return
	}
	if requireAuth {
		_, _ = conn.Write([]byte{0x05, 0x02})
		// RFC 1929 username/password subnegotiation
		authHdr := make([]byte, 2)
		if _, err := io.ReadFull(conn, authHdr); err != nil || authHdr[0] != 0x01 {
			return
		}
		uBuf := make([]byte, authHdr[1])
		if _, err := io.ReadFull(conn, uBuf); err != nil {
			return
		}
		pLen := make([]byte, 1)
		if _, err := io.ReadFull(conn, pLen); err != nil {
			return
		}
		pBuf := make([]byte, pLen[0])
		if _, err := io.ReadFull(conn, pBuf); err != nil {
			return
		}
		if string(uBuf) != expectedUser || string(pBuf) != expectedPass {
			_, _ = conn.Write([]byte{0x01, 0x01})
			return
		}
		_, _ = conn.Write([]byte{0x01, 0x00})
	} else {
		_, _ = conn.Write([]byte{0x05, 0x00})
	}

	// Request: VER, CMD, RSV, ATYP, DST.ADDR, DST.PORT
	reqHdr := make([]byte, 4)
	if _, err := io.ReadFull(conn, reqHdr); err != nil || reqHdr[0] != 0x05 || reqHdr[1] != 0x01 {
		return
	}
	var host string
	switch reqHdr[3] {
	case 0x01: // IPv4
		ip := make([]byte, 4)
		if _, err := io.ReadFull(conn, ip); err != nil {
			return
		}
		host = net.IP(ip).String()
	case 0x03: // Domain
		l := make([]byte, 1)
		if _, err := io.ReadFull(conn, l); err != nil {
			return
		}
		d := make([]byte, l[0])
		if _, err := io.ReadFull(conn, d); err != nil {
			return
		}
		host = string(d)
	case 0x04: // IPv6
		ip := make([]byte, 16)
		if _, err := io.ReadFull(conn, ip); err != nil {
			return
		}
		host = net.IP(ip).String()
	default:
		return
	}
	portBuf := make([]byte, 2)
	if _, err := io.ReadFull(conn, portBuf); err != nil {
		return
	}
	port := binary.BigEndian.Uint16(portBuf)
	target := net.JoinHostPort(host, strconv.Itoa(int(port)))

	dst, err := net.DialTimeout("tcp", target, 5*time.Second)
	if err != nil {
		_, _ = conn.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	defer dst.Close()
	count.Add(1)
	_, _ = conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0})

	_ = conn.SetDeadline(time.Time{})
	errCh := make(chan error, 2)
	go func() {
		_, e := io.Copy(dst, conn)
		errCh <- e
	}()
	go func() {
		_, e := io.Copy(conn, dst)
		errCh <- e
	}()
	<-errCh
}

func TestValidateAndRedactProxyURL(t *testing.T) {
	valid := []struct {
		in       string
		want     string
		redacted string
	}{
		{"", "", ""},
		{"  http://127.0.0.1:8080/ ", "http://127.0.0.1:8080", "http://127.0.0.1:8080"},
		{"HTTP://alice:secret@127.0.0.1:8080", "http://alice:secret@127.0.0.1:8080", "http://127.0.0.1:8080"},
		{"https://proxy.internal:8443", "https://proxy.internal:8443", "https://proxy.internal:8443"},
		{"socks5://127.0.0.1:1080", "socks5://127.0.0.1:1080", "socks5://127.0.0.1:1080"},
		{"socks5h://bob:pw@127.0.0.1:1080", "socks5h://bob:pw@127.0.0.1:1080", "socks5h://127.0.0.1:1080"},
	}
	for _, tc := range valid {
		got, err := nnep.ValidateProxyURL(tc.in)
		if err != nil {
			t.Fatalf("ValidateProxyURL(%q) unexpected error: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("ValidateProxyURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
		if red := nnep.RedactProxyURL(got); red != tc.redacted {
			t.Fatalf("RedactProxyURL(%q) = %q, want %q", got, red, tc.redacted)
		}
	}

	invalid := []string{
		"ftp://127.0.0.1:21",
		"socks4://127.0.0.1:1080",
		"127.0.0.1:8080",
		"http://",
		"socks5://127.0.0.1:1080/path",
		"http://127.0.0.1:8080?foo=bar",
	}
	for _, raw := range invalid {
		_, err := nnep.ValidateProxyURL(raw)
		var te *nnep.TransportError
		if !errors.As(err, &te) || te.Code != nnep.TransportErrInvalidProxy {
			t.Fatalf("ValidateProxyURL(%q) expected invalid_proxy error, got %v", raw, err)
		}
	}
}

func TestPingThroughHTTPAndSOCKS5Proxies(t *testing.T) {
	psk := make([]byte, 32)
	for i := range psk {
		psk[i] = byte(i + 1)
	}
	keys, err := nnep.DeriveKeys(psk)
	if err != nil {
		t.Fatalf("derive keys: %v", err)
	}

	httpTarget := httptest.NewServer(newMockNNEPPingHandler(t, keys, "php-8.4"))
	defer httpTarget.Close()

	httpsTarget := httptest.NewTLSServer(newMockNNEPPingHandler(t, keys, "java-17"))
	defer httpsTarget.Close()

	// 1. Plain HTTP proxy (no auth) -> HTTP target
	proxyAddr, hits := startTestHTTPProxy(t, "", "")
	rt, err := nnep.Ping(context.Background(), keys, nnep.HTTPTransportOptions{
		Endpoint: httpTarget.URL,
		ProxyURL: "http://" + proxyAddr,
		Timeout:  5 * time.Second,
	})
	if err != nil || rt != "php-8.4" || hits.Load() == 0 {
		t.Fatalf("HTTP proxy ping failed: rt=%q hits=%d err=%v", rt, hits.Load(), err)
	}

	// 2. Authenticated HTTP proxy -> HTTPS target (CONNECT tunnel)
	authProxyAddr, authHits := startTestHTTPProxy(t, "ops", "s3cr3t")
	rt, err = nnep.Ping(context.Background(), keys, nnep.HTTPTransportOptions{
		Endpoint:  httpsTarget.URL,
		ProxyURL:  "http://ops:s3cr3t@" + authProxyAddr,
		TLSVerify: false,
		Timeout:   5 * time.Second,
	})
	if err != nil || rt != "java-17" || authHits.Load() == 0 {
		t.Fatalf("Auth HTTP CONNECT proxy ping failed: rt=%q hits=%d err=%v", rt, authHits.Load(), err)
	}

	// 3. SOCKS5 proxy (no auth) -> HTTP target
	socksAddr, socksHits := startTestSOCKS5Proxy(t, "", "")
	rt, err = nnep.Ping(context.Background(), keys, nnep.HTTPTransportOptions{
		Endpoint: httpTarget.URL,
		ProxyURL: "socks5://" + socksAddr,
		Timeout:  5 * time.Second,
	})
	if err != nil || rt != "php-8.4" || socksHits.Load() == 0 {
		t.Fatalf("SOCKS5 proxy ping failed: rt=%q hits=%d err=%v", rt, socksHits.Load(), err)
	}

	// 4. Authenticated SOCKS5 proxy -> HTTPS target
	socksAuthAddr, socksAuthHits := startTestSOCKS5Proxy(t, "blue", "team99")
	rt, err = nnep.Ping(context.Background(), keys, nnep.HTTPTransportOptions{
		Endpoint:  httpsTarget.URL,
		ProxyURL:  "socks5://blue:team99@" + socksAuthAddr,
		TLSVerify: false,
		Timeout:   5 * time.Second,
	})
	if err != nil || rt != "java-17" || socksAuthHits.Load() == 0 {
		t.Fatalf("Auth SOCKS5 proxy ping failed: rt=%q hits=%d err=%v", rt, socksAuthHits.Load(), err)
	}
}

func TestCustomHTTPHeadersValidationAndTransmission(t *testing.T) {
	// Reserved framing headers & CRLF injection rejected
	for _, bad := range []map[string]string{
		{"Content-Type": "text/plain"},
		{"Content-Length": "42"},
		{"Bad Name": "val"},
		{"X-Test": "ok\r\nEvil: 1"},
		{"": "non-empty"},
	} {
		if _, err := nnep.ValidateCustomHeaders(bad); err == nil {
			t.Fatalf("expected ValidateCustomHeaders(%v) to fail", bad)
		}
	}

	psk := make([]byte, 32)
	for i := range psk {
		psk[i] = byte(i + 7)
	}
	keys, err := nnep.DeriveKeys(psk)
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
	}

	var gotUA, gotAuth, gotCookie, gotHost string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		gotAuth = r.Header.Get("Authorization")
		gotCookie = r.Header.Get("Cookie")
		gotHost = r.Host
		body, _ := io.ReadAll(r.Body)
		now := uint32(time.Now().Unix())
		_, kv, err := nnep.UnpackFrame(keys, false, body, now)
		if err != nil || string(kv["op"]) != "ping" {
			http.Error(w, "bad frame", http.StatusBadRequest)
			return
		}
		respWire, _ := nnep.PackFrame(keys, true, map[string][]byte{
			"status":  []byte("ok"),
			"pong":    []byte("1"),
			"runtime": []byte("node-22"),
		}, now, nil)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(respWire)
	}))
	defer srv.Close()

	rt, err := nnep.Ping(context.Background(), keys, nnep.HTTPTransportOptions{
		Endpoint: srv.URL,
		CustomHeaders: map[string]string{
			"User-Agent":    "Mozilla/5.0 Custom-Ops",
			"Authorization": "Bearer gw-token-123",
			"Cookie":        "JSESSIONID=abc123",
			"Host":          "internal.app.local",
		},
		Timeout: 5 * time.Second,
	})
	if err != nil || rt != "node-22" {
		t.Fatalf("Ping with custom headers failed: rt=%q err=%v", rt, err)
	}
	if gotUA != "Mozilla/5.0 Custom-Ops" || gotAuth != "Bearer gw-token-123" || gotCookie != "JSESSIONID=abc123" || gotHost != "internal.app.local" {
		t.Fatalf("unexpected received headers: ua=%q auth=%q cookie=%q host=%q", gotUA, gotAuth, gotCookie, gotHost)
	}
}

func TestTransportErrorClassification(t *testing.T) {
	psk := make([]byte, 32)
	for i := range psk {
		psk[i] = byte(i + 11)
	}
	keys, err := nnep.DeriveKeys(psk)
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
	}

	assertTransportCode := func(t *testing.T, err error, want nnep.TransportErrorCode) {
		t.Helper()
		var te *nnep.TransportError
		if !errors.As(err, &te) {
			t.Fatalf("expected *TransportError(%s), got %T: %v", want, err, err)
		}
		if te.Code != want {
			t.Fatalf("transport error code = %q, want %q (msg=%q)", te.Code, want, te.Message)
		}
	}

	t.Run("connection refused", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		closedAddr := ln.Addr().String()
		_ = ln.Close()

		_, err = nnep.Ping(t.Context(), keys, nnep.HTTPTransportOptions{
			Endpoint: "http://" + closedAddr + "/connector.php",
			Timeout:  2 * time.Second,
		})
		assertTransportCode(t, err, nnep.TransportErrConnectionRefused)
	})

	t.Run("proxy connection refused", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		deadProxyAddr := ln.Addr().String()
		_ = ln.Close()

		_, err = nnep.Ping(t.Context(), keys, nnep.HTTPTransportOptions{
			Endpoint: "http://127.0.0.1:80/connector.php",
			ProxyURL: "http://" + deadProxyAddr,
			Timeout:  2 * time.Second,
		})
		assertTransportCode(t, err, nnep.TransportErrProxyFailed)
	})

	t.Run("proxy auth required", func(t *testing.T) {
		proxyAddr, _ := startTestHTTPProxy(t, "ops", "secret")
		httpTarget := httptest.NewServer(newMockNNEPPingHandler(t, keys, "php-8.4"))
		defer httpTarget.Close()

		_, err := nnep.Ping(t.Context(), keys, nnep.HTTPTransportOptions{
			Endpoint: httpTarget.URL,
			ProxyURL: "http://" + proxyAddr,
			Timeout:  2 * time.Second,
		})
		assertTransportCode(t, err, nnep.TransportErrProxyFailed)
	})

	t.Run("script not deployed 404", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.NotFound(w, r)
		}))
		defer srv.Close()

		_, err := nnep.Ping(t.Context(), keys, nnep.HTTPTransportOptions{
			Endpoint: srv.URL + "/missing.php",
			Timeout:  2 * time.Second,
		})
		assertTransportCode(t, err, nnep.TransportErrScriptNotDeployed)
	})

	t.Run("unauthenticated plain response", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("<html>welcome</html>"))
		}))
		defer srv.Close()

		_, err := nnep.Ping(t.Context(), keys, nnep.HTTPTransportOptions{
			Endpoint: srv.URL,
			Timeout:  2 * time.Second,
		})
		assertTransportCode(t, err, nnep.TransportErrUnauthenticated)
	})

	t.Run("tls verify failed", func(t *testing.T) {
		tlsSrv := httptest.NewTLSServer(newMockNNEPPingHandler(t, keys, "java-17"))
		defer tlsSrv.Close()

		_, err := nnep.Ping(t.Context(), keys, nnep.HTTPTransportOptions{
			Endpoint:  tlsSrv.URL,
			TLSVerify: true,
			Timeout:   2 * time.Second,
		})
		assertTransportCode(t, err, nnep.TransportErrTLSVerifyFailed)
	})

	t.Run("timeout", func(t *testing.T) {
		slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(2 * time.Second):
			}
		}))
		defer slowSrv.Close()

		_, err := nnep.Ping(t.Context(), keys, nnep.HTTPTransportOptions{
			Endpoint: slowSrv.URL,
			Timeout:  120 * time.Millisecond,
		})
		assertTransportCode(t, err, nnep.TransportErrTimeout)
	})

	t.Run("custom CA PEM valid and invalid", func(t *testing.T) {
		tlsSrv := httptest.NewTLSServer(newMockNNEPPingHandler(t, keys, "java-17"))
		defer tlsSrv.Close()

		caPEM := string(pem.EncodeToMemory(&pem.Block{
			Type:  "CERTIFICATE",
			Bytes: tlsSrv.Certificate().Raw,
		}))
		rt, err := nnep.Ping(t.Context(), keys, nnep.HTTPTransportOptions{
			Endpoint:  tlsSrv.URL,
			TLSVerify: true,
			CACertPEM: caPEM,
			Timeout:   2 * time.Second,
		})
		if err != nil || rt != "java-17" {
			t.Fatalf("custom CA PEM ping = %q err=%v, want java-17", rt, err)
		}

		_, err = nnep.Ping(t.Context(), keys, nnep.HTTPTransportOptions{
			Endpoint:  tlsSrv.URL,
			TLSVerify: true,
			CACertPEM: "not-a-valid-pem",
			Timeout:   2 * time.Second,
		})
		assertTransportCode(t, err, nnep.TransportErrInvalidCACert)
	})

	t.Run("redirect blocked", func(t *testing.T) {
		target := httptest.NewServer(newMockNNEPPingHandler(t, keys, "node-22"))
		defer target.Close()
		redir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL+"/elsewhere", http.StatusFound)
		}))
		defer redir.Close()

		_, err := nnep.Ping(t.Context(), keys, nnep.HTTPTransportOptions{
			Endpoint: redir.URL + "/entry",
			Timeout:  2 * time.Second,
		})
		assertTransportCode(t, err, nnep.TransportErrRedirectBlocked)
	})

	t.Run("custom query params with special characters", func(t *testing.T) {
		var gotGate, gotToken, gotExisting string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			gotGate = q.Get("nn_gate")
			gotToken = q.Get("tok")
			gotExisting = q.Get("existing")
			newMockNNEPPingHandler(t, keys, "java-21").ServeHTTP(w, r)
		}))
		defer srv.Close()

		rt, err := nnep.Ping(t.Context(), keys, nnep.HTTPTransportOptions{
			Endpoint: srv.URL + "/api?existing=keep",
			CustomQueryParams: map[string]string{
				"nn_gate": "a+b&c=d%20e",
				"tok":     "hello world",
			},
			Timeout: 2 * time.Second,
		})
		if err != nil || rt != "java-21" {
			t.Fatalf("custom query params ping = %q err=%v", rt, err)
		}
		if gotGate != "a+b&c=d%20e" || gotToken != "hello world" || gotExisting != "keep" {
			t.Fatalf("query params mismatch: gate=%q tok=%q existing=%q", gotGate, gotToken, gotExisting)
		}
	})

	t.Run("dns failed", func(t *testing.T) {
		if testing.Short() {
			t.Skip("skipping resolver-dependent DNS failure test in -short mode")
		}
		_, err := nnep.Ping(t.Context(), keys, nnep.HTTPTransportOptions{
			Endpoint: "http://nonexistent.noone-test.invalid/connector.php",
			Timeout:  2 * time.Second,
		})
		assertTransportCode(t, err, nnep.TransportErrDNSFailed)
	})
}

func TestNewHTTPTransportPoolUsesIndependentConnectTimeout(t *testing.T) {
	tr, err := nnep.NewHTTPTransportPool(nnep.HTTPTransportOptions{
		Endpoint: "https://127.0.0.1:443/connector.php",
		Timeout:  250 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewHTTPTransportPool: %v", err)
	}
	if tr.TLSHandshakeTimeout != 15*time.Second {
		t.Fatalf("TLSHandshakeTimeout = %v, want 15s (independent from first request timeout)", tr.TLSHandshakeTimeout)
	}
	if tr.ResponseHeaderTimeout != 0 {
		t.Fatalf("ResponseHeaderTimeout = %v, want 0", tr.ResponseHeaderTimeout)
	}
}
