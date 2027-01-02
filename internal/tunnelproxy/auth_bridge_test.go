package tunnelproxy_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"noone/internal/store"
	"noone/internal/tunnelproxy"
)

func dialSOCKS5WithRFC1929(
	t *testing.T,
	proxyAddr string,
	username string,
	password string,
	cmd byte,
	atyp byte,
	addrBytes []byte,
	port uint16,
) (net.Conn, byte, *net.UDPAddr) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", proxyAddr, 5*time.Second)
	if err != nil {
		t.Fatalf("dial proxy %s: %v", proxyAddr, err)
	}
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))

	if _, err := conn.Write([]byte{0x05, 0x02, 0x00, 0x02}); err != nil {
		_ = conn.Close()
		t.Fatalf("write socks5 methods: %v", err)
	}
	var mReply [2]byte
	if _, err := io.ReadFull(conn, mReply[:]); err != nil {
		_ = conn.Close()
		t.Fatalf("read socks5 method reply: %v", err)
	}
	if mReply != [2]byte{0x05, 0x02} {
		_ = conn.Close()
		t.Fatalf("socks5 method reply = %x, want 0502", mReply)
	}

	authReq := make([]byte, 0, 3+len(username)+len(password))
	authReq = append(authReq, 0x01, byte(len(username)))
	authReq = append(authReq, []byte(username)...)
	authReq = append(authReq, byte(len(password)))
	authReq = append(authReq, []byte(password)...)
	if _, err := conn.Write(authReq); err != nil {
		_ = conn.Close()
		t.Fatalf("write socks5 rfc1929 auth: %v", err)
	}

	var authReply [2]byte
	if _, err := io.ReadFull(conn, authReply[:]); err != nil {
		_ = conn.Close()
		t.Fatalf("read socks5 rfc1929 reply: %v", err)
	}
	if authReply != [2]byte{0x01, 0x00} {
		_ = conn.Close()
		return nil, authReply[1], nil
	}

	req := make([]byte, 0, 4+len(addrBytes)+2)
	req = append(req, 0x05, cmd, 0x00, atyp)
	req = append(req, addrBytes...)
	var pBuf [2]byte
	binary.BigEndian.PutUint16(pBuf[:], port)
	req = append(req, pBuf[:]...)
	if _, err := conn.Write(req); err != nil {
		_ = conn.Close()
		t.Fatalf("write socks5 command request: %v", err)
	}

	var repHdr [4]byte
	if _, err := io.ReadFull(conn, repHdr[:]); err != nil {
		_ = conn.Close()
		t.Fatalf("read socks5 reply header: %v", err)
	}
	if repHdr[0] != 0x05 {
		_ = conn.Close()
		t.Fatalf("unexpected socks5 reply version 0x%02x", repHdr[0])
	}
	var boundIP net.IP
	switch repHdr[3] {
	case 0x01:
		var ip4 [4]byte
		if _, err := io.ReadFull(conn, ip4[:]); err != nil {
			_ = conn.Close()
			t.Fatalf("read socks5 ipv4 reply addr: %v", err)
		}
		boundIP = net.IP(ip4[:])
	case 0x04:
		var ip6 [16]byte
		if _, err := io.ReadFull(conn, ip6[:]); err != nil {
			_ = conn.Close()
			t.Fatalf("read socks5 ipv6 reply addr: %v", err)
		}
		boundIP = net.IP(ip6[:])
	default:
		_ = conn.Close()
		t.Fatalf("unexpected socks5 reply atyp 0x%02x", repHdr[3])
	}
	var repPortBuf [2]byte
	if _, err := io.ReadFull(conn, repPortBuf[:]); err != nil {
		_ = conn.Close()
		t.Fatalf("read socks5 reply port: %v", err)
	}
	boundUDP := &net.UDPAddr{
		IP:   boundIP,
		Port: int(binary.BigEndian.Uint16(repPortBuf[:])),
	}
	_ = conn.SetDeadline(time.Time{})
	return conn, repHdr[1], boundUDP
}

func TestManagerAllowedListenHostsAndValidation(t *testing.T) {
	_, _, pm := setupSingleHop(t, "site-allowlist", nil)

	if got := pm.AllowedListenHosts(); got == nil || len(got) != 0 {
		t.Fatalf("initial AllowedListenHosts = %#v, want []string{}", got)
	}

	input := []string{" 172.17.0.1 ", "127.0.0.1", "FD00::1", "172.17.0.1", "0.0.0.0", "not-an-ip"}
	pm.SetAllowedListenHosts(input)
	input[0] = "10.99.99.99" // mutating caller slice must not affect manager

	got := pm.AllowedListenHosts()
	want := []string{"172.17.0.1", "fd00::1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("AllowedListenHosts = %#v, want %#v", got, want)
	}
	got[0] = "10.88.88.88" // mutating returned slice must not affect manager
	if !reflect.DeepEqual(pm.AllowedListenHosts(), want) {
		t.Fatalf("AllowedListenHosts mutated via return slice: %#v", pm.AllowedListenHosts())
	}

	// Concurrent read/write thread safety check under -race.
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for j := range 50 {
				if (i+j)%2 == 0 {
					pm.SetAllowedListenHosts([]string{"172.17.0.1", "192.168.65.1", "fd00::1"})
				} else {
					_ = pm.AllowedListenHosts()
				}
			}
		})
	}
	wg.Wait()
	pm.SetAllowedListenHosts([]string{"172.17.0.1", "fd00::1"})

	// ValidateListenHost remains loopback-only.
	if err := tunnelproxy.ValidateListenHost("172.17.0.1"); !errors.Is(err, tunnelproxy.ErrInvalidListenHost) {
		t.Fatalf("ValidateListenHost(172.17.0.1) = %v, want ErrInvalidListenHost", err)
	}
	if err := tunnelproxy.ValidateListenHostWithAllowlist("172.17.0.1", []string{"172.17.0.1"}); err != nil {
		t.Fatalf("ValidateListenHostWithAllowlist(172.17.0.1) = %v", err)
	}
	if err := tunnelproxy.ValidateListenHostWithAllowlist("0.0.0.0", []string{"0.0.0.0"}); !errors.Is(err, tunnelproxy.ErrInvalidListenHost) {
		t.Fatalf("ValidateListenHostWithAllowlist(0.0.0.0) = %v, want ErrInvalidListenHost", err)
	}
	if err := tunnelproxy.ValidateListenHostWithAllowlist("10.0.0.1", []string{"172.17.0.1"}); !errors.Is(err, tunnelproxy.ErrInvalidListenHost) {
		t.Fatalf("ValidateListenHostWithAllowlist(unlisted) = %v, want ErrInvalidListenHost", err)
	}

	// Start/ValidateConfigWithAllowlist rejects un-allowlisted non-loopback host with ErrInvalidListenHost.
	unlistedCfg := defaultProxyConfig("p-unlisted", "site-allowlist", "192.168.99.1", 0)
	unlistedCfg.ProxyUsername = "bridge"
	unlistedCfg.ProxyPassword = "secret"
	if _, err := pm.Start(context.Background(), unlistedCfg); !errors.Is(err, tunnelproxy.ErrInvalidListenHost) {
		t.Fatalf("Start unlisted non-loopback = %v, want ErrInvalidListenHost", err)
	}

	// Start/ValidateConfigWithAllowlist rejects allowlisted non-loopback host without credentials or with invalid credentials.
	badCreds := []struct {
		name string
		host string
		user string
		pass string
	}{
		{"missing_creds", "172.17.0.1", "", ""},
		{"user_only", "172.17.0.1", "bridge", ""},
		{"pass_only", "172.17.0.1", "", "secret"},
		{"loopback_user_only", "127.0.0.1", "bridge", ""},
		{"colon_username", "172.17.0.1", "bri:dge", "secret"},
		{"control_char_user", "172.17.0.1", "bri\ndge", "secret"},
		{"control_char_pass", "172.17.0.1", "bridge", "sec\x00ret"},
		{"too_long_user", "172.17.0.1", strings.Repeat("u", 256), "secret"},
		{"too_long_pass", "172.17.0.1", "bridge", strings.Repeat("p", 256)},
	}
	for _, tc := range badCreds {
		cfg := defaultProxyConfig("p-"+tc.name, "site-allowlist", tc.host, 0)
		cfg.ProxyUsername = tc.user
		cfg.ProxyPassword = tc.pass
		if err := tunnelproxy.ValidateConfigWithAllowlist(cfg, pm.AllowedListenHosts()); !errors.Is(err, tunnelproxy.ErrInvalidConfig) {
			t.Fatalf("ValidateConfigWithAllowlist(%s) = %v, want ErrInvalidConfig", tc.name, err)
		}
		if _, err := pm.Start(context.Background(), cfg); !errors.Is(err, tunnelproxy.ErrInvalidConfig) {
			t.Fatalf("Start(%s) = %v, want ErrInvalidConfig", tc.name, err)
		}
	}

	// Valid allowlisted IPv4 and IPv6 configs with 255-byte credentials pass ValidateConfigWithAllowlist.
	maxCred := strings.Repeat("k", 255)
	for _, host := range []string{"172.17.0.1", "fd00::1"} {
		cfg := defaultProxyConfig("p-ok-"+host, "site-allowlist", host, 0)
		cfg.ProxyUsername = maxCred
		cfg.ProxyPassword = maxCred
		if err := tunnelproxy.ValidateConfigWithAllowlist(cfg, pm.AllowedListenHosts()); err != nil {
			t.Fatalf("ValidateConfigWithAllowlist(%s) = %v", host, err)
		}
	}
}

func TestSOCKS5RFC1929AuthenticationAndHotCredentialRotation(t *testing.T) {
	echoHost, echoPort, stopEcho := startTCPEchoServer(t, "tcp4", "127.0.0.1:0")
	defer stopEcho()
	echoIP4 := net.ParseIP(echoHost).To4()

	// Also start a local UDP echo server for SOCKS5 UDP ASSOCIATE with RFC 1929 auth.
	udpEchoConn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen udp4 echo: %v", err)
	}
	defer udpEchoConn.Close()
	go func() {
		buf := make([]byte, 4096)
		for {
			n, addr, rErr := udpEchoConn.ReadFrom(buf)
			if rErr != nil {
				return
			}
			_, _ = udpEchoConn.WriteTo(append([]byte("udp-echo:"), buf[:n]...), addr)
		}
	}()
	udpEchoAddr, ok := udpEchoConn.LocalAddr().(*net.UDPAddr)
	if !ok {
		t.Fatalf("unexpected udp addr %T", udpEchoConn.LocalAddr())
	}

	_, _, pm := setupLocalMuxTunnelProxy(t, "site-s5-auth")
	cfg := defaultProxyConfig("p-s5-auth", "site-s5-auth", "127.0.0.1", 0)
	cfg.ProxyUsername = "container_agent"
	cfg.ProxyPassword = "s3cr3t:with:colons"

	st, err := pm.Start(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	// 1. Client offering only No-Auth (0x00) MUST receive {0x05, 0xFF}.
	{
		c, err := net.DialTimeout("tcp", st.ListenAddr, 3*time.Second)
		if err != nil {
			t.Fatalf("dial no-auth client: %v", err)
		}
		_ = c.SetDeadline(time.Now().Add(3 * time.Second))
		if _, err := c.Write([]byte{0x05, 0x01, 0x00}); err != nil {
			_ = c.Close()
			t.Fatalf("write no-auth methods: %v", err)
		}
		var reply [2]byte
		if _, err := io.ReadFull(c, reply[:]); err != nil {
			_ = c.Close()
			t.Fatalf("read no-auth rejection: %v", err)
		}
		_ = c.Close()
		if reply != [2]byte{0x05, 0xFF} {
			t.Fatalf("no-auth client reply = %x, want 05ff", reply)
		}
	}

	// 2. Wrong password and wrong username MUST receive {0x01, 0x01}.
	for _, bad := range []struct {
		user string
		pass string
	}{
		{"container_agent", "wrong_password"},
		{"wrong_user", "s3cr3t:with:colons"},
		{"", ""},
	} {
		conn, authStatus, _ := dialSOCKS5WithRFC1929(t, st.ListenAddr, bad.user, bad.pass, 0x01, 0x01, echoIP4, echoPort)
		if conn != nil {
			_ = conn.Close()
			t.Fatalf("expected auth failure for (%q, %q), but succeeded", bad.user, bad.pass)
		}
		if authStatus != 0x01 {
			t.Fatalf("auth failure status = 0x%02x, want 0x01", authStatus)
		}
	}

	// 3. Invalid RFC 1929 subnegotiation version (0x02) MUST receive {0x01, 0x01}.
	{
		c, err := net.DialTimeout("tcp", st.ListenAddr, 3*time.Second)
		if err != nil {
			t.Fatalf("dial bad-ver client: %v", err)
		}
		_ = c.SetDeadline(time.Now().Add(3 * time.Second))
		_, _ = c.Write([]byte{0x05, 0x01, 0x02})
		var mRep [2]byte
		if _, err := io.ReadFull(c, mRep[:]); err != nil || mRep != [2]byte{0x05, 0x02} {
			_ = c.Close()
			t.Fatalf("method reply = %x err=%v, want 0502", mRep, err)
		}
		_, _ = c.Write([]byte{0x02, 0x01, 'a', 0x01, 'b'})
		var aRep [2]byte
		if _, err := io.ReadFull(c, aRep[:]); err != nil || aRep != [2]byte{0x01, 0x01} {
			_ = c.Close()
			t.Fatalf("bad auth version reply = %x err=%v, want 0101", aRep, err)
		}
		_ = c.Close()
	}

	waitUntil(t, 2*time.Second, "failedDials incremented after rejected handshakes", func() bool {
		cur, ok := pm.Status("p-s5-auth")
		return ok && cur.FailedDials >= 5
	})

	// 4. Valid RFC 1929 credentials succeed for TCP CONNECT and relay traffic end-to-end.
	conn, rep, _ := dialSOCKS5WithRFC1929(t, st.ListenAddr, cfg.ProxyUsername, cfg.ProxyPassword, 0x01, 0x01, echoIP4, echoPort)
	if conn == nil || rep != 0x00 {
		t.Fatalf("valid SOCKS5 RFC 1929 CONNECT failed: conn=%v rep=0x%02x", conn, rep)
	}
	payload := []byte("authenticated-socks5-payload")
	if _, err := conn.Write(payload); err != nil {
		_ = conn.Close()
		t.Fatalf("write payload: %v", err)
	}
	echoed := make([]byte, len(payload))
	if _, err := io.ReadFull(conn, echoed); err != nil {
		_ = conn.Close()
		t.Fatalf("read echoed payload: %v", err)
	}
	_ = conn.Close()
	if !bytes.Equal(echoed, payload) {
		t.Fatalf("echoed = %q, want %q", echoed, payload)
	}

	// 5. Valid RFC 1929 credentials succeed for UDP ASSOCIATE.
	udpCtrl, udpRep, relayUDPAddr := dialSOCKS5WithRFC1929(
		t, st.ListenAddr, cfg.ProxyUsername, cfg.ProxyPassword, 0x03, 0x01, []byte{0, 0, 0, 0}, 0,
	)
	if udpCtrl == nil || udpRep != 0x00 || relayUDPAddr == nil {
		t.Fatalf("valid SOCKS5 UDP ASSOCIATE failed: rep=0x%02x addr=%v", udpRep, relayUDPAddr)
	}
	defer udpCtrl.Close()

	clientUDP, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen client udp4: %v", err)
	}
	defer clientUDP.Close()

	udpPkt := make([]byte, 0, 32)
	udpPkt = append(udpPkt, 0x00, 0x00, 0x00, 0x01)
	udpPkt = append(udpPkt, net.ParseIP("127.0.0.1").To4()...)
	var portBytes [2]byte
	binary.BigEndian.PutUint16(portBytes[:], uint16(udpEchoAddr.Port))
	udpPkt = append(udpPkt, portBytes[:]...)
	udpPkt = append(udpPkt, []byte("ping-auth")...)
	if _, err := clientUDP.WriteTo(udpPkt, relayUDPAddr); err != nil {
		t.Fatalf("clientUDP WriteTo: %v", err)
	}
	_ = clientUDP.SetReadDeadline(time.Now().Add(5 * time.Second))
	respBuf := make([]byte, 256)
	n, _, err := clientUDP.ReadFrom(respBuf)
	if err != nil {
		t.Fatalf("clientUDP ReadFrom: %v", err)
	}
	if n <= 10 || string(respBuf[10:n]) != "udp-echo:ping-auth" {
		t.Fatalf("unexpected SOCKS5 UDP response payload: %q", string(respBuf[:n]))
	}

	// 6. Hot Update rotating credentials takes effect immediately on the same bound port.
	rotatedCfg := cfg
	rotatedCfg.ListenPort = st.BoundPort
	rotatedCfg.ProxyUsername = "rotated_agent"
	rotatedCfg.ProxyPassword = "new_pass_2027"
	updSt, err := pm.Update(context.Background(), rotatedCfg)
	if err != nil {
		t.Fatalf("Update credentials: %v", err)
	}
	if updSt.BoundPort != st.BoundPort {
		t.Fatalf("Update BoundPort = %d, want %d", updSt.BoundPort, st.BoundPort)
	}

	oldConn, oldStatus, _ := dialSOCKS5WithRFC1929(t, st.ListenAddr, cfg.ProxyUsername, cfg.ProxyPassword, 0x01, 0x01, echoIP4, echoPort)
	if oldConn != nil || oldStatus != 0x01 {
		if oldConn != nil {
			_ = oldConn.Close()
		}
		t.Fatalf("expected old credentials rejected after Update, got status=0x%02x", oldStatus)
	}

	newConn, newRep, _ := dialSOCKS5WithRFC1929(t, st.ListenAddr, rotatedCfg.ProxyUsername, rotatedCfg.ProxyPassword, 0x01, 0x01, echoIP4, echoPort)
	if newConn == nil || newRep != 0x00 {
		t.Fatalf("expected new credentials accepted after Update, got rep=0x%02x", newRep)
	}
	_ = newConn.Close()
}

func TestHTTPProxyBasicAuthenticationAndHeaderStripping(t *testing.T) {
	var upstreamHits atomic.Int64
	var leakedProxyAuth atomic.Value
	leakedProxyAuth.Store("")

	targetLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen target http: %v", err)
	}
	targetSrv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			upstreamHits.Add(1)
			for k, vals := range r.Header {
				if strings.EqualFold(k, "Proxy-Authorization") || strings.EqualFold(k, "Proxy-Authenticate") {
					leakedProxyAuth.Store(fmt.Sprintf("%s=%v", k, vals))
				}
			}
			w.Header().Set("X-Upstream-Seen", "true")
			_, _ = io.WriteString(w, "upstream-ok:"+r.URL.Path)
		}),
	}
	go func() { _ = targetSrv.Serve(targetLn) }()
	defer targetSrv.Close()
	targetURL := "http://" + targetLn.Addr().String() + "/secret-check"

	echoHost, echoPort, stopEcho := startTCPEchoServer(t, "tcp4", "127.0.0.1:0")
	defer stopEcho()
	connectAuthority := net.JoinHostPort(echoHost, strconv.Itoa(int(echoPort)))

	_, _, pm := setupSingleHop(t, "site-http-auth", nil)
	cfg := defaultProxyConfig("p-http-auth", "site-http-auth", "127.0.0.1", 0)
	cfg.ProxyUsername = "http_bridge_user"
	cfg.ProxyPassword = "p@ss:word:with:colons"

	st, err := pm.Start(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	rawBasic := func(user, pass string) string {
		return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))
	}

	sendForwardGET := func(proxyAuthHeader string) (*http.Response, string) {
		t.Helper()
		proxyURL, pErr := url.Parse("http://" + st.ListenAddr)
		if pErr != nil {
			t.Fatalf("parse proxy url: %v", pErr)
		}
		tr := &http.Transport{
			Proxy:             http.ProxyURL(proxyURL),
			DisableKeepAlives: true,
		}
		defer tr.CloseIdleConnections()

		req, rErr := http.NewRequest(http.MethodGet, targetURL, http.NoBody)
		if rErr != nil {
			t.Fatalf("NewRequest: %v", rErr)
		}
		// Transport uses ProxyConnectHeader for CONNECT; for plain HTTP forward requests we send raw TCP to control Proxy-Authorization verbatim.
		c, dErr := net.DialTimeout("tcp", st.ListenAddr, 3*time.Second)
		if dErr != nil {
			t.Fatalf("dial proxy: %v", dErr)
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))

		var rawReq strings.Builder
		fmt.Fprintf(&rawReq, "GET %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n", targetURL, req.URL.Host)
		if proxyAuthHeader != "" {
			fmt.Fprintf(&rawReq, "Proxy-Authorization: %s\r\n", proxyAuthHeader)
		}
		rawReq.WriteString("\r\n")
		if _, wErr := io.WriteString(c, rawReq.String()); wErr != nil {
			t.Fatalf("write raw GET: %v", wErr)
		}
		resp, respErr := http.ReadResponse(bufio.NewReader(c), req)
		if respErr != nil {
			t.Fatalf("ReadResponse GET: %v", respErr)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp, string(body)
	}

	sendRawCONNECT := func(proxyAuthHeader string) (net.Conn, *bufio.Reader, *http.Response) {
		t.Helper()
		c, dErr := net.DialTimeout("tcp", st.ListenAddr, 3*time.Second)
		if dErr != nil {
			t.Fatalf("dial proxy for CONNECT: %v", dErr)
		}
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		var rawReq strings.Builder
		fmt.Fprintf(&rawReq, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n", connectAuthority, connectAuthority)
		if proxyAuthHeader != "" {
			fmt.Fprintf(&rawReq, "Proxy-Authorization: %s\r\n", proxyAuthHeader)
		}
		rawReq.WriteString("\r\n")
		if _, wErr := io.WriteString(c, rawReq.String()); wErr != nil {
			_ = c.Close()
			t.Fatalf("write raw CONNECT: %v", wErr)
		}
		br := bufio.NewReader(c)
		resp, respErr := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
		if respErr != nil {
			_ = c.Close()
			t.Fatalf("ReadResponse CONNECT: %v", respErr)
		}
		return c, br, resp
	}

	// 1. Missing and invalid Proxy-Authorization on HTTP forward GET MUST return 407 + Proxy-Authenticate before dialing upstream.
	for _, hdr := range []string{
		"",
		"Bearer some-token",
		"Basic !!!not-base64!!!",
		"Basic " + base64.StdEncoding.EncodeToString([]byte("no-colon-here")),
		rawBasic("http_bridge_user", "wrong_pass"),
		rawBasic("wrong_user", cfg.ProxyPassword),
	} {
		resp, _ := sendForwardGET(hdr)
		if resp.StatusCode != http.StatusProxyAuthRequired {
			t.Fatalf("GET with header %q status = %d, want 407", hdr, resp.StatusCode)
		}
		if gotRealm := resp.Header.Get("Proxy-Authenticate"); gotRealm != `Basic realm="noone-tunnel-proxy"` {
			t.Fatalf("GET Proxy-Authenticate = %q, want Basic realm=\"noone-tunnel-proxy\"", gotRealm)
		}
	}
	if upstreamHits.Load() != 0 {
		t.Fatalf("upstream received %d requests during rejected auth probes, want 0", upstreamHits.Load())
	}

	// 2. Missing and wrong Proxy-Authorization on HTTP CONNECT MUST return 407 + Proxy-Authenticate.
	for _, hdr := range []string{"", rawBasic(cfg.ProxyUsername, "bad")} {
		c, _, resp := sendRawCONNECT(hdr)
		_ = resp.Body.Close()
		_ = c.Close()
		if resp.StatusCode != http.StatusProxyAuthRequired {
			t.Fatalf("CONNECT with header %q status = %d, want 407", hdr, resp.StatusCode)
		}
		if gotRealm := resp.Header.Get("Proxy-Authenticate"); gotRealm != `Basic realm="noone-tunnel-proxy"` {
			t.Fatalf("CONNECT Proxy-Authenticate = %q, want Basic realm=\"noone-tunnel-proxy\"", gotRealm)
		}
	}

	// 3. Valid Proxy-Authorization on HTTP forward GET succeeds AND strips Proxy-Authorization before upstream.
	respOK, bodyOK := sendForwardGET(rawBasic(cfg.ProxyUsername, cfg.ProxyPassword))
	if respOK.StatusCode != http.StatusOK || bodyOK != "upstream-ok:/secret-check" {
		t.Fatalf("authenticated GET = (%d, %q), want (200, upstream-ok:/secret-check)", respOK.StatusCode, bodyOK)
	}
	if leaked, _ := leakedProxyAuth.Load().(string); leaked != "" {
		t.Fatalf("proxy credentials leaked to upstream target server: %s", leaked)
	}
	if upstreamHits.Load() != 1 {
		t.Fatalf("upstreamHits = %d, want 1", upstreamHits.Load())
	}

	// Also verify standard Go http.Transport with URL userinfo works seamlessly for forward HTTP requests.
	proxyWithCreds := &url.URL{
		Scheme: "http",
		User:   url.UserPassword(cfg.ProxyUsername, cfg.ProxyPassword),
		Host:   st.ListenAddr,
	}
	stdClient := &http.Client{
		Transport: &http.Transport{
			Proxy:             http.ProxyURL(proxyWithCreds),
			DisableKeepAlives: true,
		},
		Timeout: 5 * time.Second,
	}
	stdResp, err := stdClient.Get(targetURL)
	if err != nil {
		t.Fatalf("stdClient.Get via authenticated proxy: %v", err)
	}
	stdBody, _ := io.ReadAll(stdResp.Body)
	_ = stdResp.Body.Close()
	if stdResp.StatusCode != http.StatusOK || string(stdBody) != "upstream-ok:/secret-check" {
		t.Fatalf("stdClient.Get = (%d, %q)", stdResp.StatusCode, string(stdBody))
	}
	if leaked, _ := leakedProxyAuth.Load().(string); leaked != "" {
		t.Fatalf("stdClient proxy credentials leaked to upstream: %s", leaked)
	}

	// 4. Valid Proxy-Authorization on HTTP CONNECT succeeds and relays bidirectional stream.
	cConn, cReader, cResp := sendRawCONNECT(rawBasic(cfg.ProxyUsername, cfg.ProxyPassword))
	defer cConn.Close()
	if cResp.StatusCode != http.StatusOK {
		t.Fatalf("authenticated CONNECT status = %d, want 200", cResp.StatusCode)
	}
	msg := []byte("connect-authenticated-tunnel")
	if _, err := cConn.Write(msg); err != nil {
		t.Fatalf("write through CONNECT tunnel: %v", err)
	}
	gotMsg := make([]byte, len(msg))
	if _, err := io.ReadFull(cReader, gotMsg); err != nil {
		t.Fatalf("read through CONNECT tunnel: %v", err)
	}
	if !bytes.Equal(gotMsg, msg) {
		t.Fatalf("CONNECT echoed = %q, want %q", gotMsg, msg)
	}
}

func findLocalNonLoopbackBindableIP(t *testing.T) string {
	t.Helper()
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	for _, a := range addrs {
		ipNet, ok := a.(*net.IPNet)
		if !ok || ipNet.IP == nil {
			continue
		}
		addr, ok := netip.AddrFromSlice(ipNet.IP)
		if !ok {
			continue
		}
		addr = addr.Unmap()
		if addr.Zone() != "" || addr.IsUnspecified() || addr.IsMulticast() || addr.IsLinkLocalUnicast() {
			continue
		}
		ipStr := addr.String()
		if store.IsLoopbackTunnelListenHost(ipStr) {
			continue
		}
		network := "tcp4"
		if addr.Is6() {
			network = "tcp6"
		}
		ln, lErr := net.Listen(network, net.JoinHostPort(ipStr, "0"))
		if lErr == nil {
			_ = ln.Close()
			return ipStr
		}
	}
	return ""
}

func TestNonLoopbackBridgeInterfaceEndToEndBindAndUDPAssociate(t *testing.T) {
	bridgeIP := findLocalNonLoopbackBindableIP(t)
	if bridgeIP == "" {
		t.Skip("no bindable non-loopback unicast IP present on test host")
	}

	echoHost, echoPort, stopEcho := startTCPEchoServer(t, "tcp4", "127.0.0.1:0")
	defer stopEcho()

	udpEchoConn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen udp4 echo: %v", err)
	}
	defer udpEchoConn.Close()
	go func() {
		buf := make([]byte, 2048)
		for {
			n, addr, rErr := udpEchoConn.ReadFrom(buf)
			if rErr != nil {
				return
			}
			_, _ = udpEchoConn.WriteTo(buf[:n], addr)
		}
	}()
	udpEchoAddr, ok := udpEchoConn.LocalAddr().(*net.UDPAddr)
	if !ok {
		t.Fatalf("unexpected udp addr %T", udpEchoConn.LocalAddr())
	}

	_, _, pm := setupLocalMuxTunnelProxy(t, "site-real-bridge")
	pm.SetAllowedListenHosts([]string{bridgeIP})

	cfg := defaultProxyConfig("p-real-bridge", "site-real-bridge", bridgeIP, 0)
	cfg.ProxyUsername = "bridge_user"
	cfg.ProxyPassword = "bridge_pass"

	st, err := pm.Start(context.Background(), cfg)
	if err != nil {
		t.Fatalf("Start on bridge IP %s: %v", bridgeIP, err)
	}
	if st.ListenHost != bridgeIP || !st.Running {
		t.Fatalf("unexpected bridge proxy status: %+v", st)
	}

	// Authenticated SOCKS5 CONNECT over real non-loopback interface IP.
	conn, rep, _ := dialSOCKS5WithRFC1929(
		t, st.ListenAddr, cfg.ProxyUsername, cfg.ProxyPassword, 0x01, 0x01, net.ParseIP(echoHost).To4(), echoPort,
	)
	if conn == nil || rep != 0x00 {
		t.Fatalf("SOCKS5 CONNECT on bridge IP %s failed: rep=0x%02x", bridgeIP, rep)
	}
	if _, err := conn.Write([]byte("bridge-ok")); err != nil {
		_ = conn.Close()
		t.Fatalf("write bridge payload: %v", err)
	}
	got := make([]byte, 9)
	if _, err := io.ReadFull(conn, got); err != nil {
		_ = conn.Close()
		t.Fatalf("read bridge payload: %v", err)
	}
	_ = conn.Close()
	if string(got) != "bridge-ok" {
		t.Fatalf("got %q, want bridge-ok", string(got))
	}

	// Authenticated SOCKS5 UDP ASSOCIATE over real non-loopback interface IP.
	udpNetwork := "udp4"
	zeroAddr := []byte{0, 0, 0, 0}
	var atyp byte = 0x01
	if ip := net.ParseIP(bridgeIP); ip != nil && ip.To4() == nil {
		udpNetwork = "udp6"
		zeroAddr = make([]byte, 16)
		atyp = 0x04
	}
	udpCtrl, udpRep, relayUDP := dialSOCKS5WithRFC1929(
		t, st.ListenAddr, cfg.ProxyUsername, cfg.ProxyPassword, 0x03, atyp, zeroAddr, 0,
	)
	if udpCtrl == nil || udpRep != 0x00 || relayUDP == nil {
		t.Fatalf("SOCKS5 UDP ASSOCIATE on bridge IP %s failed: rep=0x%02x", bridgeIP, udpRep)
	}
	defer udpCtrl.Close()

	clientUDP, err := net.ListenPacket(udpNetwork, net.JoinHostPort(bridgeIP, "0"))
	if err != nil {
		t.Fatalf("bind client UDP on %s: %v", bridgeIP, err)
	}
	defer clientUDP.Close()

	pkt := make([]byte, 0, 32)
	pkt = append(pkt, 0x00, 0x00, 0x00, 0x01)
	pkt = append(pkt, net.ParseIP("127.0.0.1").To4()...)
	var pBuf [2]byte
	binary.BigEndian.PutUint16(pBuf[:], uint16(udpEchoAddr.Port))
	pkt = append(pkt, pBuf[:]...)
	pkt = append(pkt, []byte("bridge-udp")...)
	if _, err := clientUDP.WriteTo(pkt, relayUDP); err != nil {
		t.Fatalf("bridge UDP WriteTo: %v", err)
	}
	_ = clientUDP.SetReadDeadline(time.Now().Add(5 * time.Second))
	buf := make([]byte, 128)
	n, _, err := clientUDP.ReadFrom(buf)
	if err != nil {
		t.Fatalf("bridge UDP ReadFrom: %v", err)
	}
	if n <= 10 || string(buf[10:n]) != "bridge-udp" {
		t.Fatalf("bridge UDP payload = %q, want bridge-udp", string(buf[:n]))
	}
}
