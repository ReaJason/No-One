package tlsfp

import (
	"bufio"
	"context"
	"crypto/md5"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	utls "github.com/refraction-networking/utls"
)

// parseClientHelloJA3 parses a raw TLS ClientHello record from conn and returns its JA3 string and MD5 hex.
func captureWireJA3(t *testing.T, fn func(addr string)) (ja3, ja3Hash string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	resCh := make(chan string, 1)
	go func() {
		conn, acceptErr := ln.Accept()
		if acceptErr != nil {
			resCh <- ""
			return
		}
		defer conn.Close()
		_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		hdr := make([]byte, 5)
		if _, err := io.ReadFull(conn, hdr); err != nil {
			resCh <- ""
			return
		}
		recLen := int(binary.BigEndian.Uint16(hdr[3:5]))
		rec := make([]byte, recLen)
		if _, err := io.ReadFull(conn, rec); err != nil {
			resCh <- ""
			return
		}
		resCh <- extractJA3FromHandshake(rec)
	}()

	fn(ln.Addr().String())
	rawJA3 := <-resCh
	if rawJA3 == "" {
		t.Fatal("failed to capture ClientHello JA3 from wire")
	}
	sum := md5.Sum([]byte(rawJA3))
	return rawJA3, hex.EncodeToString(sum[:])
}

func extractJA3FromHandshake(hs []byte) string {
	// Handshake header: type(1)=0x01, len(3)
	if len(hs) < 4+2+32+1 || hs[0] != 0x01 {
		return ""
	}
	off := 4
	clientVer := binary.BigEndian.Uint16(hs[off : off+2])
	off += 2 + 32 // version + random
	sessIDLen := int(hs[off])
	off += 1 + sessIDLen
	if off+2 > len(hs) {
		return ""
	}
	csLen := int(binary.BigEndian.Uint16(hs[off : off+2]))
	off += 2
	if off+csLen > len(hs) {
		return ""
	}
	var ciphers []string
	for i := 0; i+1 < csLen; i += 2 {
		c := binary.BigEndian.Uint16(hs[off+i : off+i+2])
		if !IsGREASEUint16(c) {
			ciphers = append(ciphers, strconv.Itoa(int(c)))
		}
	}
	off += csLen
	if off+1 > len(hs) {
		return ""
	}
	compLen := int(hs[off])
	off += 1 + compLen
	if off+2 > len(hs) {
		return ""
	}
	extTotal := int(binary.BigEndian.Uint16(hs[off : off+2]))
	off += 2
	extEnd := min(off+extTotal, len(hs))
	var exts []string
	var curves []string
	var points []string
	for off+4 <= extEnd {
		extType := binary.BigEndian.Uint16(hs[off : off+2])
		extLen := int(binary.BigEndian.Uint16(hs[off+2 : off+4]))
		off += 4
		if off+extLen > extEnd {
			break
		}
		extData := hs[off : off+extLen]
		off += extLen
		if IsGREASEUint16(extType) {
			continue
		}
		exts = append(exts, strconv.Itoa(int(extType)))
		switch extType {
		case 10: // supported_groups
			if len(extData) >= 2 {
				gl := int(binary.BigEndian.Uint16(extData[0:2]))
				for i := 2; i+1 < 2+gl && i+1 < len(extData); i += 2 {
					g := binary.BigEndian.Uint16(extData[i : i+2])
					if !IsGREASEUint16(g) {
						curves = append(curves, strconv.Itoa(int(g)))
					}
				}
			}
		case 11: // ec_point_formats
			if len(extData) >= 1 {
				pl := int(extData[0])
				for i := 1; i < 1+pl && i < len(extData); i++ {
					points = append(points, strconv.Itoa(int(extData[i])))
				}
			}
		}
	}
	return fmt.Sprintf("%d,%s,%s,%s,%s",
		clientVer,
		strings.Join(ciphers, "-"),
		strings.Join(exts, "-"),
		strings.Join(curves, "-"),
		strings.Join(points, "-"),
	)
}

func TestDefaultFingerprintDiffersFromGoStdlib(t *testing.T) {
	goJA3, goHash := captureWireJA3(t, func(addr string) {
		c := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
		resp, _ := c.Get("https://" + addr)
		if resp != nil {
			_ = resp.Body.Close()
		}
	})

	built, err := NewHTTPClient(ClientOptions{TLSVerify: false, EnableHTTP2: true})
	if err != nil {
		t.Fatalf("NewHTTPClient: %v", err)
	}
	uJA3, uHash := captureWireJA3(t, func(addr string) {
		resp, _ := built.Client.Get("https://" + addr)
		if resp != nil {
			_ = resp.Body.Close()
		}
	})
	if uHash == goHash {
		t.Fatalf("expected uTLS default fingerprint to differ from Go stdlib\n  go: %s (%s)\n  utls: %s (%s)", goJA3, goHash, uJA3, uHash)
	}
	t.Logf("Go JA3=%s, uTLS(%s) JA3=%s", goHash, built.EffectivePreset, uHash)
}

func TestCustomJA3MatchesWireClientHello(t *testing.T) {
	custom := "771,4865-4866-4867-49195-49199-49196-49200-52393-52392-49171-49172-156-157-47-53,0-23-65281-10-11-35-16-5-13-18-51-45-43-27,29-23-24,0"
	parsed, err := ParseJA3(custom)
	if err != nil {
		t.Fatalf("ParseJA3: %v", err)
	}
	built, err := NewHTTPClient(ClientOptions{
		Fingerprint: PresetCustomJA3,
		JA3:         custom,
		TLSVerify:   false,
		EnableHTTP2: true,
	})
	if err != nil {
		t.Fatalf("NewHTTPClient(custom): %v", err)
	}
	if built.JA3Hash != parsed.MD5Hex {
		t.Fatalf("JA3Hash = %s, want %s", built.JA3Hash, parsed.MD5Hex)
	}

	wireJA3, wireHash := captureWireJA3(t, func(addr string) {
		// Connect using a DNS hostname (localhost) so RFC 6066 SNI extension (0) is included on wire.
		_, port, _ := net.SplitHostPort(addr)
		resp, _ := built.Client.Get("https://localhost:" + port)
		if resp != nil {
			_ = resp.Body.Close()
		}
	})
	if wireJA3 != parsed.Canonical || wireHash != parsed.MD5Hex {
		t.Fatalf("wire JA3 mismatch:\n  got:  %s (%s)\n  want: %s (%s)", wireJA3, wireHash, parsed.Canonical, parsed.MD5Hex)
	}
}

func TestParseJA3Validation(t *testing.T) {
	if _, err := ParseJA3("deadbeefdeadbeefdeadbeefdeadbeef"); err == nil {
		t.Fatal("expected unknown bare MD5 hash to be rejected")
	}
	// Known built-in MD5 should expand cleanly.
	chromeTpl := BuiltinJA3Templates()[0]
	expanded, err := ParseJA3(chromeTpl.MD5Hash)
	if err != nil || expanded.MD5Hex != chromeTpl.MD5Hash {
		t.Fatalf("expected built-in JA3 MD5 to expand, got (%v, %v)", expanded, err)
	}
	if _, err := ParseJA3("771,4865,0"); err == nil {
		t.Fatal("expected 3-field JA3 to be rejected")
	}
	if _, err := ParseJA3("771,,0-10-11,29,0"); err == nil {
		t.Fatal("expected empty ciphers to be rejected")
	}
	if _, err := ParseJA3("771,4865,2570-6682-10794-0,29,0"); err == nil {
		t.Fatal("expected >2 GREASE extensions to be rejected")
	}
}

func TestRandomUserAgentAndExplicitOverride(t *testing.T) {
	seen := make(map[string]bool)
	var gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	built, err := NewHTTPClient(ClientOptions{EnableHTTP2: true})
	if err != nil {
		t.Fatal(err)
	}
	for range 20 {
		resp, err := built.Client.Get(srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if strings.Contains(strings.ToLower(gotUA), "go-http-client") {
			t.Fatalf("saw Go default User-Agent: %q", gotUA)
		}
		if !strings.HasPrefix(gotUA, "Mozilla/5.0 (") {
			t.Fatalf("expected browser User-Agent, got %q", gotUA)
		}
		seen[gotUA] = true
	}
	if len(seen) < 2 {
		t.Fatalf("expected randomized default User-Agents across requests, got only %d distinct", len(seen))
	}

	req, _ := http.NewRequest(http.MethodGet, srv.URL, http.NoBody)
	req.Header.Set("User-Agent", "MyCustomClient/9.9")
	resp, err := built.Client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if gotUA != "MyCustomClient/9.9" {
		t.Fatalf("explicit User-Agent overridden: got %q", gotUA)
	}
}

func TestAllPresetsHandshakeAndHTTP2AndTLS11Force(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, "%s|%s", r.Proto, r.Header.Get("User-Agent"))
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()

	caPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))

	presets := []string{
		PresetRandomBrowser,
		PresetChrome,
		PresetChrome120,
		PresetEdge,
		PresetFirefox,
		PresetSafari,
		PresetIOS,
		PresetAndroid,
		PresetRandomizedTLS,
	}
	for _, preset := range presets {
		t.Run(preset, func(t *testing.T) {
			// Verify strict TLS rejects untrusted self-signed cert.
			strict, err := NewHTTPClient(ClientOptions{
				Fingerprint: preset,
				TLSVerify:   true,
				EnableHTTP2: true,
			})
			if err != nil {
				t.Fatalf("NewHTTPClient strict: %v", err)
			}
			if _, err := strict.Client.Get(srv.URL); err == nil {
				t.Fatal("expected strict TLS without CA to fail")
			} else if _, ok := errors.AsType[x509.UnknownAuthorityError](err); !ok {
				t.Logf("strict TLS error type: %T (%v)", err, err)
			}

			// Verify custom CA succeeds over H2-enabled server.
			withCA, err := NewHTTPClient(ClientOptions{
				Fingerprint: preset,
				TLSVerify:   true,
				CACertPEM:   caPEM,
				EnableHTTP2: true,
			})
			if err != nil {
				t.Fatalf("NewHTTPClient withCA: %v", err)
			}
			resp, err := withCA.Client.Get(srv.URL)
			if err != nil {
				t.Fatalf("GET (H2 allowed) failed: %v", err)
			}
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK || strings.Contains(strings.ToLower(string(body)), "go-http-client") {
				t.Fatalf("unexpected response for %s: %d %q", preset, resp.StatusCode, string(body))
			}

			// Verify !EnableHTTP2 forces HTTP/1.1 even when server supports H2.
			h1Only, err := NewHTTPClient(ClientOptions{
				Fingerprint: preset,
				TLSVerify:   true,
				CACertPEM:   caPEM,
				EnableHTTP2: false,
			})
			if err != nil {
				t.Fatalf("NewHTTPClient h1Only: %v", err)
			}
			resp2, err := h1Only.Client.Get(srv.URL)
			if err != nil {
				t.Fatalf("GET (H1 only) failed: %v", err)
			}
			body2, _ := io.ReadAll(resp2.Body)
			_ = resp2.Body.Close()
			if !strings.HasPrefix(string(body2), "HTTP/1.1|") {
				t.Fatalf("expected HTTP/1.1 when EnableHTTP2=false for %s, got %q", preset, string(body2))
			}
		})
	}
}

func TestHTTPConnectProxyTunnel(t *testing.T) {
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("proxied-ok:" + r.Header.Get("User-Agent")))
	}))
	defer target.Close()

	var connectUA string
	proxyLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer proxyLn.Close()
	go func() {
		for {
			cli, err := proxyLn.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				br := bufio.NewReader(c)
				req, err := http.ReadRequest(br)
				if err != nil {
					return
				}
				connectUA = req.Header.Get("User-Agent")
				if req.Method != http.MethodConnect {
					return
				}
				up, err := net.DialTimeout("tcp", req.Host, 3*time.Second)
				if err != nil {
					_, _ = c.Write([]byte("HTTP/1.1 502 Bad Gateway\r\n\r\n"))
					return
				}
				defer up.Close()
				_, _ = c.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
				done := make(chan struct{}, 2)
				go func() { _, _ = io.Copy(up, br); done <- struct{}{} }()
				go func() { _, _ = io.Copy(c, up); done <- struct{}{} }()
				<-done
			}(cli)
		}
	}()

	built, err := NewHTTPClient(ClientOptions{
		ProxyURL:    "http://" + proxyLn.Addr().String(),
		TLSVerify:   false,
		Fingerprint: PresetChrome,
		EnableHTTP2: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := built.Client.Get(target.URL)
	if err != nil {
		t.Fatalf("proxied GET failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !strings.HasPrefix(string(body), "proxied-ok:Mozilla/5.0 (") {
		t.Fatalf("unexpected proxied body: %q", string(body))
	}
	if !strings.HasPrefix(connectUA, "Mozilla/5.0 (") {
		t.Fatalf("expected randomized browser UA on proxy CONNECT, got %q", connectUA)
	}
}

func TestHTTPSProxyTunnelForHTTPSAndPlainHTTPTargets(t *testing.T) {
	httpsTarget := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("https-via-https-proxy:" + r.Header.Get("User-Agent")))
	}))
	defer httpsTarget.Close()

	httpTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("http-via-https-proxy:" + r.Header.Get("User-Agent")))
	}))
	defer httpTarget.Close()

	httpsProxy := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodConnect {
			up, err := net.DialTimeout("tcp", r.Host, 3*time.Second)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadGateway)
				return
			}
			hj, ok := w.(http.Hijacker)
			if !ok {
				_ = up.Close()
				http.Error(w, "hijack unsupported", http.StatusInternalServerError)
				return
			}
			cli, brw, err := hj.Hijack()
			if err != nil {
				_ = up.Close()
				return
			}
			_, _ = cli.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
			done := make(chan struct{}, 2)
			go func() {
				if brw != nil && brw.Reader.Buffered() > 0 {
					_, _ = io.CopyN(up, brw, int64(brw.Reader.Buffered()))
				}
				_, _ = io.Copy(up, cli)
				done <- struct{}{}
			}()
			go func() {
				_, _ = io.Copy(cli, up)
				done <- struct{}{}
			}()
			<-done
			_ = up.Close()
			_ = cli.Close()
			return
		}
		fwdReq, err := http.NewRequestWithContext(r.Context(), r.Method, r.RequestURI, r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		fwdReq.Header = r.Header.Clone()
		fwdResp, err := http.DefaultTransport.RoundTrip(fwdReq)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer fwdResp.Body.Close()
		for k, vv := range fwdResp.Header {
			for _, v := range vv {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(fwdResp.StatusCode)
		_, _ = io.Copy(w, fwdResp.Body)
	}))
	defer httpsProxy.Close()

	built, err := NewHTTPClient(ClientOptions{
		ProxyURL:    httpsProxy.URL,
		TLSVerify:   false,
		Fingerprint: PresetFirefox,
		EnableHTTP2: true,
	})
	if err != nil {
		t.Fatalf("NewHTTPClient with https proxy: %v", err)
	}
	defer built.Client.CloseIdleConnections()

	respHTTPS, err := built.Client.Get(httpsTarget.URL)
	if err != nil {
		t.Fatalf("HTTPS target via HTTPS proxy failed: %v", err)
	}
	bodyHTTPS, _ := io.ReadAll(respHTTPS.Body)
	_ = respHTTPS.Body.Close()
	if !strings.HasPrefix(string(bodyHTTPS), "https-via-https-proxy:Mozilla/5.0 (") || !strings.Contains(string(bodyHTTPS), "Firefox/") {
		t.Fatalf("unexpected HTTPS-via-HTTPS-proxy body: %q", string(bodyHTTPS))
	}

	respHTTP, err := built.Client.Get(httpTarget.URL)
	if err != nil {
		t.Fatalf("HTTP target via HTTPS proxy failed: %v", err)
	}
	bodyHTTP, _ := io.ReadAll(respHTTP.Body)
	_ = respHTTP.Body.Close()
	if !strings.HasPrefix(string(bodyHTTP), "http-via-https-proxy:Mozilla/5.0 (") || !strings.Contains(string(bodyHTTP), "Firefox/") {
		t.Fatalf("unexpected HTTP-via-HTTPS-proxy body: %q", string(bodyHTTP))
	}
}

func TestRandomizedPresetRepeatedHandshakesAlignHybridKeyShare(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()

	for i := range 40 {
		built, err := NewHTTPClient(ClientOptions{
			TLSVerify:   false,
			Fingerprint: PresetRandomizedTLS,
			EnableHTTP2: i%2 == 0,
		})
		if err != nil {
			t.Fatalf("iter %d NewHTTPClient: %v", i, err)
		}
		resp, err := built.Client.Get(srv.URL)
		built.Client.CloseIdleConnections()
		if err != nil {
			t.Fatalf("iter %d randomized handshake failed: %v", i, err)
		}
		_ = resp.Body.Close()
	}
}

func TestReconcileRandomizedCipherSuites(t *testing.T) {
	t.Run("adds missing ECDHE-RSA AEAD before legacy TLS 1.2 ciphers", func(t *testing.T) {
		spec := &utls.ClientHelloSpec{
			TLSVersMin:   utls.VersionTLS10,
			TLSVersMax:   utls.VersionTLS12,
			CipherSuites: []uint16{0xc023, 0xc027, 0xcca9, 0x009c, 0xc02b, 0x009d, 0xc02c, 0x003c, 0x0005, 0xc009, 0x0035, 0xc00a, 0xc012},
		}
		reconcileRandomizedCipherSuites(spec)
		if len(spec.CipherSuites) != 14 {
			t.Fatalf("expected 14 cipher suites, got %d: %x", len(spec.CipherSuites), spec.CipherSuites)
		}
		if spec.CipherSuites[0] != utls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256 {
			t.Fatalf("expected ECDHE-RSA-AES128-GCM at index 0, got 0x%x", spec.CipherSuites[0])
		}
	})

	t.Run("adds missing TLS 1.3 and ECDHE-ECDSA AEAD after GREASE", func(t *testing.T) {
		spec := &utls.ClientHelloSpec{
			TLSVersMin:   utls.VersionTLS12,
			TLSVersMax:   utls.VersionTLS13,
			CipherSuites: []uint16{utls.GREASE_PLACEHOLDER, utls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256},
		}
		reconcileRandomizedCipherSuites(spec)
		want := []uint16{
			utls.GREASE_PLACEHOLDER,
			utls.TLS_AES_128_GCM_SHA256,
			utls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
			utls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
		}
		if len(spec.CipherSuites) != len(want) {
			t.Fatalf("got %x, want %x", spec.CipherSuites, want)
		}
		for i := range want {
			if spec.CipherSuites[i] != want[i] {
				t.Fatalf("index %d: got 0x%x, want 0x%x", i, spec.CipherSuites[i], want[i])
			}
		}
	})

	t.Run("preserves spec when modern AEAD suites are already present", func(t *testing.T) {
		orig := []uint16{
			utls.TLS_AES_256_GCM_SHA384,
			utls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256,
			utls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
		}
		spec := &utls.ClientHelloSpec{
			TLSVersMin:   utls.VersionTLS12,
			TLSVersMax:   utls.VersionTLS13,
			CipherSuites: append([]uint16(nil), orig...),
		}
		reconcileRandomizedCipherSuites(spec)
		if len(spec.CipherSuites) != len(orig) {
			t.Fatalf("expected unchanged cipher suites, got %x", spec.CipherSuites)
		}
		for i := range orig {
			if spec.CipherSuites[i] != orig[i] {
				t.Fatalf("index %d: got 0x%x, want 0x%x", i, spec.CipherSuites[i], orig[i])
			}
		}
	})
}

func TestResolveTransportSpecNormalizesProxyScheme(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{raw: "SOCKS5://127.0.0.1:1080", want: "socks5"},
		{raw: "SOCKS5H://127.0.0.1:1080", want: "socks5h"},
		{raw: "HTTP://127.0.0.1:8080", want: "http"},
		{raw: "HTTPS://127.0.0.1:8443", want: "https"},
	}
	for _, tc := range cases {
		spec, err := ResolveTransportSpec(ClientOptions{ProxyURL: tc.raw})
		if err != nil {
			t.Fatalf("ResolveTransportSpec(%q): %v", tc.raw, err)
		}
		if spec.ProxyURL == nil || spec.ProxyURL.Scheme != tc.want {
			t.Fatalf("ResolveTransportSpec(%q) scheme = %v, want %q", tc.raw, spec.ProxyURL, tc.want)
		}
	}
}

func TestSendHTTPConnectCancelClosesConnAndReturnsContextCanceled(t *testing.T) {
	t.Run("cancel during CONNECT read", func(t *testing.T) {
		proxyLn, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer proxyLn.Close()

		reqSeen := make(chan struct{})
		connClosed := make(chan struct{})
		go func() {
			cli, err := proxyLn.Accept()
			if err != nil {
				return
			}
			defer cli.Close()
			br := bufio.NewReader(cli)
			if _, err := http.ReadRequest(br); err != nil {
				return
			}
			close(reqSeen)
			buf := make([]byte, 1)
			_, _ = cli.Read(buf)
			close(connClosed)
		}()

		built, err := NewHTTPClient(ClientOptions{
			ProxyURL:       "http://" + proxyLn.Addr().String(),
			HandshakeLimit: 5 * time.Second,
		})
		if err != nil {
			t.Fatal(err)
		}

		ctx, cancel := context.WithCancel(context.Background())
		errCh := make(chan error, 1)
		go func() {
			conn, dialErr := built.DialTunnel(ctx, "tcp", "127.0.0.1:20880")
			if conn != nil {
				_ = conn.Close()
			}
			errCh <- dialErr
		}()

		<-reqSeen
		cancel()

		select {
		case dialErr := <-errCh:
			if !errors.Is(dialErr, context.Canceled) {
				t.Fatalf("DialTunnel error = %v, want context.Canceled", dialErr)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for canceled DialTunnel to return")
		}

		select {
		case <-connClosed:
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for proxy connection to be closed on cancel")
		}
	})

	t.Run("already canceled context before sendHTTPConnect returns error and closes conn", func(t *testing.T) {
		clientConn, serverConn := net.Pipe()
		defer serverConn.Close()

		go func() {
			br := bufio.NewReader(serverConn)
			if _, err := http.ReadRequest(br); err != nil {
				return
			}
			_, _ = serverConn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
		}()

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		rt := &utlsRoundTripper{
			uaFamily:       "chrome",
			handshakeLimit: 2 * time.Second,
		}
		conn, err := rt.sendHTTPConnect(ctx, clientConn, "127.0.0.1:20880")
		if conn != nil {
			_ = conn.Close()
			t.Fatal("expected nil conn when context is already canceled")
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("sendHTTPConnect error = %v, want context.Canceled", err)
		}
	})
}
