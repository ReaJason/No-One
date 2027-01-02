package app

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"noone/internal/comm/sessiontest"
	"noone/internal/store"
)

func createRealTunnelOutletSite(t *testing.T, svc *Service, name string) *store.Site {
	t.Helper()
	ctx := context.Background()
	psk, err := generatePSK()
	if err != nil {
		t.Fatalf("generatePSK: %v", err)
	}
	fs := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
		PSK:             psk,
		EnableWebSocket: true,
		EnableTunnel:    true,
		StreamStaged:    true,
		RuntimeLanguage: "java",
		RuntimeVersion:  "17.0.10",
	})
	draftID := svc.createDraftPSKFromBytes(psk)
	site, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:     name,
		Runtime:  "java",
		Endpoint: fs.HTTPServer.URL,
		DraftID:  draftID,
	})
	if err != nil {
		t.Fatalf("CreateSite(%s): %v", name, err)
	}
	return site
}

func startLocalTCPEcho(t *testing.T) (string, uint16) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen tcp4 echo: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("unexpected addr type %T", ln.Addr())
	}
	return addr.IP.String(), uint16(addr.Port)
}

func startLocalHTTPTarget(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen http target: %v", err)
	}
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if got := r.Header.Get("Proxy-Authorization"); got != "" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, "leaked-proxy-auth")
				return
			}
			_, _ = io.WriteString(w, "bridge-http-ok:"+r.URL.Path)
		}),
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return "http://" + ln.Addr().String() + "/ping"
}

func dialSOCKS5RFC1929Echo(
	t *testing.T,
	proxyAddr, username, password string,
	targetIP4 net.IP,
	targetPort uint16,
	payload []byte,
) (authStatus, replyCode byte, echoed []byte) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", proxyAddr, 5*time.Second)
	if err != nil {
		t.Fatalf("dial proxy %s: %v", proxyAddr, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(8 * time.Second))

	if _, err := conn.Write([]byte{0x05, 0x01, 0x02}); err != nil {
		t.Fatalf("write socks5 methods: %v", err)
	}
	var mReply [2]byte
	if _, err := io.ReadFull(conn, mReply[:]); err != nil {
		t.Fatalf("read socks5 method reply: %v", err)
	}
	if mReply != [2]byte{0x05, 0x02} {
		return mReply[1], 0xFF, nil
	}

	authReq := make([]byte, 0, 3+len(username)+len(password))
	authReq = append(authReq, 0x01, byte(len(username)))
	authReq = append(authReq, []byte(username)...)
	authReq = append(authReq, byte(len(password)))
	authReq = append(authReq, []byte(password)...)
	if _, err := conn.Write(authReq); err != nil {
		t.Fatalf("write socks5 auth: %v", err)
	}
	var authReply [2]byte
	if _, err := io.ReadFull(conn, authReply[:]); err != nil {
		t.Fatalf("read socks5 auth reply: %v", err)
	}
	if authReply != [2]byte{0x01, 0x00} {
		return authReply[1], 0xFF, nil
	}

	req := make([]byte, 0, 10)
	req = append(req, 0x05, 0x01, 0x00, 0x01)
	req = append(req, targetIP4.To4()...)
	var pBuf [2]byte
	binary.BigEndian.PutUint16(pBuf[:], targetPort)
	req = append(req, pBuf[:]...)
	if _, err := conn.Write(req); err != nil {
		t.Fatalf("write socks5 connect: %v", err)
	}

	var repHdr [4]byte
	if _, err := io.ReadFull(conn, repHdr[:]); err != nil {
		t.Fatalf("read socks5 connect reply: %v", err)
	}
	switch repHdr[3] {
	case 0x01:
		var skip [6]byte
		if _, err := io.ReadFull(conn, skip[:]); err != nil {
			t.Fatalf("read socks5 ipv4 bound addr: %v", err)
		}
	case 0x04:
		var skip [18]byte
		if _, err := io.ReadFull(conn, skip[:]); err != nil {
			t.Fatalf("read socks5 ipv6 bound addr: %v", err)
		}
	default:
		t.Fatalf("unexpected socks5 reply atyp 0x%02x", repHdr[3])
	}
	if repHdr[1] != 0x00 {
		return 0x00, repHdr[1], nil
	}
	if _, err := conn.Write(payload); err != nil {
		t.Fatalf("write socks5 payload: %v", err)
	}
	out := make([]byte, len(payload))
	if _, err := io.ReadFull(conn, out); err != nil {
		t.Fatalf("read socks5 payload: %v", err)
	}
	return 0x00, 0x00, out
}

func findBindableNonLoopbackIP(t *testing.T) string {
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

func TestUpdateTunnelSettingsAllowedListenHostsSyncAndValidation(t *testing.T) {
	ctx := context.Background()
	wsDir := t.TempDir()
	svc, err := Open(Options{WorkspaceDir: wsDir})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	closed := false
	t.Cleanup(func() {
		if !closed {
			_ = svc.Close()
		}
	})

	// Invalid hostnames, CIDRs, wildcards, zones, and IPv4-mapped IPv6 literals must fail with invalid_input.
	for _, badHost := range []string{
		"localhost",
		"host.docker.internal",
		"172.17.0.0/16",
		"fd00::/64",
		"0.0.0.0",
		"::",
		"::ffff:172.17.0.1",
		"fe80::1%en0",
		"255.255.255.255",
		"224.0.0.1",
	} {
		cfg := store.DefaultTunnelSettings()
		cfg.AllowedListenHosts = []string{badHost}
		_, updErr := svc.UpdateTunnelSettings(ctx, AdminActor(), cfg)
		if updErr == nil {
			t.Fatalf("UpdateTunnelSettings(%q) unexpectedly succeeded", badHost)
		}
		if !errors.Is(updErr, ErrInvalidInput) {
			t.Fatalf("UpdateTunnelSettings(%q) err = %v, want errors.Is(ErrInvalidInput)", badHost, updErr)
		}
		if gotCode := errorCodeOf(updErr); gotCode != "invalid_input" {
			t.Fatalf("errorCodeOf(UpdateTunnelSettings(%q)) = %q, want invalid_input", badHost, gotCode)
		}
	}

	// Valid literal IPs normalize, deduplicate, strip loopback entries, persist in store, and sync into manager.
	validCfg := store.DefaultTunnelSettings()
	validCfg.AllowedListenHosts = []string{" 127.0.0.2 ", "127.0.0.1", "172.17.0.1", "FD00:0000::1", "::1", "172.17.0.1"}
	saved, err := svc.UpdateTunnelSettings(ctx, AdminActor(), validCfg)
	if err != nil {
		t.Fatalf("UpdateTunnelSettings valid: %v", err)
	}
	wantHosts := []string{"127.0.0.2", "172.17.0.1", "fd00::1"}
	if !reflect.DeepEqual(saved.AllowedListenHosts, wantHosts) {
		t.Fatalf("saved.AllowedListenHosts = %#v, want %#v", saved.AllowedListenHosts, wantHosts)
	}
	if gotMgr := svc.tunnelProxies.AllowedListenHosts(); !reflect.DeepEqual(gotMgr, wantHosts) {
		t.Fatalf("manager AllowedListenHosts = %#v, want %#v", gotMgr, wantHosts)
	}
	reloaded, err := svc.GetTunnelSettings(ctx)
	if err != nil || !reflect.DeepEqual(reloaded.AllowedListenHosts, wantHosts) {
		t.Fatalf("GetTunnelSettings = %+v err=%v, want %#v", reloaded, err, wantHosts)
	}

	// Re-open workspace and verify autoStartTunnelProxies syncs AllowedListenHosts on startup.
	closed = true
	if err := svc.Close(); err != nil {
		t.Fatalf("Close initial service: %v", err)
	}
	svc2, err := Open(Options{WorkspaceDir: wsDir})
	if err != nil {
		t.Fatalf("Open second service: %v", err)
	}
	defer svc2.Close()

	if gotMgr2 := svc2.tunnelProxies.AllowedListenHosts(); !reflect.DeepEqual(gotMgr2, wantHosts) {
		t.Fatalf("re-opened manager AllowedListenHosts = %#v, want %#v", gotMgr2, wantHosts)
	}
}

func TestCreateTunnelProxyGenerateAuthPlaintextURLsAndRealEnforcement(t *testing.T) {
	ctx := context.Background()
	svc := newTestService(t)
	outlet := createRealTunnelOutletSite(t, svc, "AuthLoopbackOutlet")

	echoHost, echoPort := startLocalTCPEcho(t)
	httpTargetURL := startLocalHTTPTarget(t)

	// Empty ListenHost defaults to 127.0.0.1; GenerateAuth=true auto-generates credentials even on loopback.
	created, err := svc.CreateTunnelProxy(ctx, AdminActor(), TunnelProxyInput{
		Name:         "LoopbackAuthProxy",
		OutletSiteID: outlet.ID,
		ListenHost:   "",
		ListenPort:   0,
		AutoStart:    true,
		GenerateAuth: true,
	})
	if err != nil {
		t.Fatalf("CreateTunnelProxy: %v", err)
	}
	if created.ListenHost != "127.0.0.1" || !created.Running || created.BoundPort <= 0 {
		t.Fatalf("unexpected created proxy runtime state: %+v", created)
	}
	if !strings.HasPrefix(created.ProxyUsername, "noone_") || len(created.ProxyUsername) != len("noone_")+12 {
		t.Fatalf("unexpected generated ProxyUsername %q", created.ProxyUsername)
	}
	if _, err := hex.DecodeString(strings.TrimPrefix(created.ProxyUsername, "noone_")); err != nil {
		t.Fatalf("ProxyUsername suffix is not valid hex: %q (%v)", created.ProxyUsername, err)
	}
	if len(created.ProxyPassword) != 32 {
		t.Fatalf("ProxyPassword length = %d, want 32 (%q)", len(created.ProxyPassword), created.ProxyPassword)
	}
	if _, err := hex.DecodeString(created.ProxyPassword); err != nil {
		t.Fatalf("ProxyPassword is not valid hex: %q (%v)", created.ProxyPassword, err)
	}

	wantListenAddr := net.JoinHostPort("127.0.0.1", strings.Split(created.ListenAddr, ":")[1])
	if created.ListenAddr != wantListenAddr {
		t.Fatalf("ListenAddr = %q, want %q", created.ListenAddr, wantListenAddr)
	}
	wantSOCKS5 := "socks5h://" + created.ProxyUsername + ":" + created.ProxyPassword + "@" + created.ListenAddr
	wantHTTP := "http://" + created.ProxyUsername + ":" + created.ProxyPassword + "@" + created.ListenAddr
	if created.SOCKS5URL != wantSOCKS5 {
		t.Fatalf("SOCKS5URL = %q, want %q", created.SOCKS5URL, wantSOCKS5)
	}
	if created.HTTPProxyURL != wantHTTP {
		t.Fatalf("HTTPProxyURL = %q, want %q", created.HTTPProxyURL, wantHTTP)
	}

	// ListTunnelProxies must also return plaintext credentials and URLs without redaction.
	listed, err := svc.ListTunnelProxies(ctx)
	if err != nil || len(listed) != 1 {
		t.Fatalf("ListTunnelProxies = %+v err=%v", listed, err)
	}
	if listed[0].ProxyUsername != created.ProxyUsername ||
		listed[0].ProxyPassword != created.ProxyPassword ||
		listed[0].SOCKS5URL != wantSOCKS5 ||
		listed[0].HTTPProxyURL != wantHTTP {
		t.Fatalf("ListTunnelProxies mismatch: got %+v, want %+v", listed[0], created)
	}

	// 1. Unauthenticated SOCKS5 client rejected with 0xFF.
	{
		rawConn, dErr := net.DialTimeout("tcp", created.ListenAddr, 3*time.Second)
		if dErr != nil {
			t.Fatalf("dial raw socks5: %v", dErr)
		}
		_ = rawConn.SetDeadline(time.Now().Add(3 * time.Second))
		_, _ = rawConn.Write([]byte{0x05, 0x01, 0x00})
		var rep [2]byte
		if _, rErr := io.ReadFull(rawConn, rep[:]); rErr != nil {
			_ = rawConn.Close()
			t.Fatalf("read no-auth socks5 rejection: %v", rErr)
		}
		_ = rawConn.Close()
		if rep != [2]byte{0x05, 0xFF} {
			t.Fatalf("unauthenticated SOCKS5 reply = %x, want 05ff", rep)
		}
	}

	// 2. Wrong password on SOCKS5 RFC 1929 rejected with status 0x01.
	authStatus, _, _ := dialSOCKS5RFC1929Echo(t, created.ListenAddr, created.ProxyUsername, "wrong-password", net.ParseIP(echoHost), echoPort, []byte("nope"))
	if authStatus != 0x01 {
		t.Fatalf("wrong SOCKS5 password authStatus = 0x%02x, want 0x01", authStatus)
	}

	// 3. Valid generated credentials on SOCKS5 RFC 1929 relay traffic end-to-end through the NNEP outlet.
	msg := []byte("real-socks5-bridge-echo")
	authStatus, repCode, echoed := dialSOCKS5RFC1929Echo(t, created.ListenAddr, created.ProxyUsername, created.ProxyPassword, net.ParseIP(echoHost), echoPort, msg)
	if authStatus != 0x00 || repCode != 0x00 || !bytes.Equal(echoed, msg) {
		t.Fatalf("valid SOCKS5 echo failed: auth=0x%02x rep=0x%02x echoed=%q", authStatus, repCode, echoed)
	}

	// 4. Unauthenticated HTTP proxy request returns 407 Proxy Authentication Required.
	{
		noAuthProxyURL, _ := url.Parse("http://" + created.ListenAddr)
		noAuthClient := &http.Client{
			Transport: &http.Transport{
				Proxy:             http.ProxyURL(noAuthProxyURL),
				DisableKeepAlives: true,
			},
			Timeout: 5 * time.Second,
		}
		resp, hErr := noAuthClient.Get(httpTargetURL)
		if hErr != nil {
			t.Fatalf("unauthenticated HTTP proxy GET: %v", hErr)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusProxyAuthRequired {
			t.Fatalf("unauthenticated HTTP proxy status = %d, want 407", resp.StatusCode)
		}
	}

	// 5. Using the computed HTTPProxyURL directly succeeds end-to-end through the NNEP outlet.
	{
		parsedProxyURL, pErr := url.Parse(created.HTTPProxyURL)
		if pErr != nil {
			t.Fatalf("url.Parse(HTTPProxyURL): %v", pErr)
		}
		authClient := &http.Client{
			Transport: &http.Transport{
				Proxy:             http.ProxyURL(parsedProxyURL),
				DisableKeepAlives: true,
			},
			Timeout: 5 * time.Second,
		}
		resp, hErr := authClient.Get(httpTargetURL)
		if hErr != nil {
			t.Fatalf("authenticated HTTP proxy GET: %v", hErr)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || string(body) != "bridge-http-ok:/ping" {
			t.Fatalf("authenticated HTTP proxy GET = (%d, %q), want (200, bridge-http-ok:/ping)", resp.StatusCode, string(body))
		}
	}

	// 6. Verify stopped port-0 proxy omits socks5_url/http_proxy_url while stopped IPv6 proxy with fixed port brackets IPv6 properly.
	stoppedView, err := svc.StopTunnelProxy(ctx, AdminActor(), created.ID)
	if err != nil {
		t.Fatalf("StopTunnelProxy: %v", err)
	}
	if stoppedView.Running || stoppedView.ListenAddr != "127.0.0.1:0" || stoppedView.SOCKS5URL != "" || stoppedView.HTTPProxyURL != "" {
		t.Fatalf("unexpected stopped port-0 view: %+v", stoppedView)
	}

	ipv6Stopped, err := svc.CreateTunnelProxy(ctx, AdminActor(), TunnelProxyInput{
		Name:          "IPv6BracketCheck",
		OutletSiteID:  outlet.ID,
		ListenHost:    "::1",
		ListenPort:    10899,
		AutoStart:     false,
		ProxyUsername: "v6user",
		ProxyPassword: "p@ss:word",
	})
	if err != nil {
		t.Fatalf("CreateTunnelProxy IPv6: %v", err)
	}
	if ipv6Stopped.ListenAddr != "[::1]:10899" {
		t.Fatalf("IPv6 ListenAddr = %q, want [::1]:10899", ipv6Stopped.ListenAddr)
	}
	parsedS5, err := url.Parse(ipv6Stopped.SOCKS5URL)
	if err != nil || parsedS5.Scheme != "socks5h" || parsedS5.Host != "[::1]:10899" {
		t.Fatalf("IPv6 SOCKS5URL = %q err=%v", ipv6Stopped.SOCKS5URL, err)
	}
	gotPass, _ := parsedS5.User.Password()
	if parsedS5.User.Username() != "v6user" || gotPass != "p@ss:word" {
		t.Fatalf("parsed IPv6 SOCKS5URL userinfo = (%q, %q)", parsedS5.User.Username(), gotPass)
	}
}

func TestNonLoopbackAllowlistAutoAuthAndUpdatePreservation(t *testing.T) {
	ctx := context.Background()
	svc := newTestService(t)
	outlet := createRealTunnelOutletSite(t, svc, "BridgeAllowlistOutlet")

	// 1. Non-loopback host rejected when not in AllowedListenHosts.
	_, err := svc.CreateTunnelProxy(ctx, AdminActor(), TunnelProxyInput{
		Name:         "UnlistedBridge",
		OutletSiteID: outlet.ID,
		ListenHost:   "172.17.0.1",
		ListenPort:   10881,
		AutoStart:    false,
	})
	if err == nil || errorCodeOf(err) != "invalid_input" {
		t.Fatalf("unlisted non-loopback CreateTunnelProxy err = %v (code=%q), want invalid_input", err, errorCodeOf(err))
	}

	// 2. Add 172.17.0.1 (and local bindable IP if available) to AllowedListenHosts.
	allowed := []string{"172.17.0.1", "fd00::1"}
	bindableIP := findBindableNonLoopbackIP(t)
	if bindableIP != "" {
		allowed = append(allowed, bindableIP)
	}
	settings := store.DefaultTunnelSettings()
	settings.AllowedListenHosts = allowed
	if _, err := svc.UpdateTunnelSettings(ctx, AdminActor(), settings); err != nil {
		t.Fatalf("UpdateTunnelSettings: %v", err)
	}

	// 3. CreateTunnelProxy on allowlisted non-loopback IP auto-generates credentials when omitted.
	bridge, err := svc.CreateTunnelProxy(ctx, AdminActor(), TunnelProxyInput{
		Name:         "AllowlistedBridge",
		OutletSiteID: outlet.ID,
		ListenHost:   "172.17.0.1",
		ListenPort:   10881,
		AutoStart:    false,
		OwnerTokenID: "tok_bridge_owner",
	})
	if err != nil {
		t.Fatalf("CreateTunnelProxy on allowlisted 172.17.0.1: %v", err)
	}
	if !strings.HasPrefix(bridge.ProxyUsername, "noone_") || len(bridge.ProxyPassword) != 32 {
		t.Fatalf("expected auto-generated credentials on non-loopback proxy, got (%q, %q)", bridge.ProxyUsername, bridge.ProxyPassword)
	}
	if bridge.OwnerTokenID != "tok_bridge_owner" {
		t.Fatalf("OwnerTokenID = %q, want tok_bridge_owner", bridge.OwnerTokenID)
	}
	if bridge.SOCKS5URL == "" || bridge.HTTPProxyURL == "" {
		t.Fatalf("expected computed URLs for fixed-port proxy, got %+v", bridge)
	}
	initialUser := bridge.ProxyUsername
	initialPass := bridge.ProxyPassword

	// 4. UpdateTunnelProxy omitting OwnerTokenID and credentials preserves both OwnerTokenID and existing credentials.
	updated, err := svc.UpdateTunnelProxy(ctx, AdminActor(), bridge.ID, TunnelProxyInput{
		Name:         "AllowlistedBridgeRenamed",
		OutletSiteID: outlet.ID,
		ListenHost:   "172.17.0.1",
		ListenPort:   10882,
		AutoStart:    false,
	})
	if err != nil {
		t.Fatalf("UpdateTunnelProxy preserve: %v", err)
	}
	if updated.OwnerTokenID != "tok_bridge_owner" {
		t.Fatalf("UpdateTunnelProxy stripped OwnerTokenID: got %q, want tok_bridge_owner", updated.OwnerTokenID)
	}
	if updated.ProxyUsername != initialUser || updated.ProxyPassword != initialPass {
		t.Fatalf("UpdateTunnelProxy did not preserve credentials: got (%q, %q), want (%q, %q)",
			updated.ProxyUsername, updated.ProxyPassword, initialUser, initialPass)
	}
	if updated.ListenAddr != "172.17.0.1:10882" {
		t.Fatalf("updated.ListenAddr = %q, want 172.17.0.1:10882", updated.ListenAddr)
	}

	// 5. UpdateTunnelProxy with GenerateAuth=true rotates credentials while still preserving OwnerTokenID.
	rotated, err := svc.UpdateTunnelProxy(ctx, AdminActor(), bridge.ID, TunnelProxyInput{
		Name:         "AllowlistedBridgeRotated",
		OutletSiteID: outlet.ID,
		ListenHost:   "172.17.0.1",
		ListenPort:   10882,
		AutoStart:    false,
		GenerateAuth: true,
	})
	if err != nil {
		t.Fatalf("UpdateTunnelProxy rotate: %v", err)
	}
	if rotated.OwnerTokenID != "tok_bridge_owner" {
		t.Fatalf("rotated OwnerTokenID = %q, want tok_bridge_owner", rotated.OwnerTokenID)
	}
	if rotated.ProxyUsername == initialUser || rotated.ProxyPassword == initialPass {
		t.Fatalf("expected GenerateAuth=true to rotate credentials, still got (%q, %q)", rotated.ProxyUsername, rotated.ProxyPassword)
	}

	// 5b. Explicit new credentials on UpdateTunnelProxy override existing credentials while preserving OwnerTokenID.
	explicitUpd, err := svc.UpdateTunnelProxy(ctx, AdminActor(), bridge.ID, TunnelProxyInput{
		Name:          "AllowlistedBridgeExplicit",
		OutletSiteID:  outlet.ID,
		ListenHost:    "172.17.0.1",
		ListenPort:    10882,
		AutoStart:     false,
		ProxyUsername: "explicit_bridge",
		ProxyPassword: "explicit_pass:123",
	})
	if err != nil {
		t.Fatalf("UpdateTunnelProxy explicit credentials: %v", err)
	}
	if explicitUpd.ProxyUsername != "explicit_bridge" || explicitUpd.ProxyPassword != "explicit_pass:123" || explicitUpd.OwnerTokenID != "tok_bridge_owner" {
		t.Fatalf("unexpected explicit credential update: %+v", explicitUpd)
	}

	// 5c. Removing 172.17.0.1 from AllowedListenHosts causes StartTunnelProxy on that saved proxy to fail with invalid_input.
	clearedSettings := store.DefaultTunnelSettings()
	if bindableIP != "" {
		clearedSettings.AllowedListenHosts = []string{bindableIP}
	}
	if _, err := svc.UpdateTunnelSettings(ctx, AdminActor(), clearedSettings); err != nil {
		t.Fatalf("UpdateTunnelSettings remove 172.17.0.1: %v", err)
	}
	if _, err := svc.StartTunnelProxy(ctx, AdminActor(), bridge.ID); err == nil || errorCodeOf(err) != "invalid_input" {
		t.Fatalf("StartTunnelProxy after allowlist removal err = %v (code=%q), want invalid_input", err, errorCodeOf(err))
	}

	// 6. If the host has a bindable non-loopback IP, verify real bind + authenticated HTTP relay on that IP.
	if bindableIP != "" {
		httpTargetURL := startLocalHTTPTarget(t)
		liveBridge, err := svc.CreateTunnelProxy(ctx, AdminActor(), TunnelProxyInput{
			Name:         "LiveInterfaceBridge",
			OutletSiteID: outlet.ID,
			ListenHost:   bindableIP,
			ListenPort:   0,
			AutoStart:    true,
		})
		if err != nil {
			t.Fatalf("CreateTunnelProxy on live non-loopback IP %s: %v", bindableIP, err)
		}
		if !liveBridge.Running || liveBridge.BoundPort <= 0 || liveBridge.ProxyUsername == "" || liveBridge.ProxyPassword == "" {
			t.Fatalf("unexpected liveBridge view: %+v", liveBridge)
		}
		proxyURL, err := url.Parse(liveBridge.HTTPProxyURL)
		if err != nil {
			t.Fatalf("parse liveBridge HTTPProxyURL: %v", err)
		}
		client := &http.Client{
			Transport: &http.Transport{
				Proxy:             http.ProxyURL(proxyURL),
				DisableKeepAlives: true,
			},
			Timeout: 5 * time.Second,
		}
		resp, err := client.Get(httpTargetURL)
		if err != nil {
			t.Fatalf("GET via live non-loopback bridge %s: %v", liveBridge.ListenAddr, err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || string(body) != "bridge-http-ok:/ping" {
			t.Fatalf("live bridge GET = (%d, %q)", resp.StatusCode, string(body))
		}
	}
}

func TestCleanupTunnelProxiesForOwnerToken(t *testing.T) {
	ctx := context.Background()
	svc := newTestService(t)
	outlet := createRealTunnelOutletSite(t, svc, "TokenCleanupOutlet")
	httpTargetURL := startLocalHTTPTarget(t)

	pRevoke1, err := svc.CreateTunnelProxy(ctx, AdminActor(), TunnelProxyInput{
		Name:         "RevokeOne",
		OutletSiteID: outlet.ID,
		ListenHost:   "127.0.0.1",
		ListenPort:   0,
		AutoStart:    true,
		GenerateAuth: true,
		OwnerTokenID: "tok_revoke",
	})
	if err != nil {
		t.Fatalf("CreateTunnelProxy pRevoke1: %v", err)
	}
	pRevoke2, err := svc.CreateTunnelProxy(ctx, AdminActor(), TunnelProxyInput{
		Name:         "RevokeTwo",
		OutletSiteID: outlet.ID,
		ListenHost:   "127.0.0.1",
		ListenPort:   0,
		AutoStart:    true,
		OwnerTokenID: "tok_revoke",
	})
	if err != nil {
		t.Fatalf("CreateTunnelProxy pRevoke2: %v", err)
	}
	pOtherTok, err := svc.CreateTunnelProxy(ctx, AdminActor(), TunnelProxyInput{
		Name:         "KeepOtherToken",
		OutletSiteID: outlet.ID,
		ListenHost:   "127.0.0.1",
		ListenPort:   0,
		AutoStart:    true,
		GenerateAuth: true,
		OwnerTokenID: "tok_keep",
	})
	if err != nil {
		t.Fatalf("CreateTunnelProxy pOtherTok: %v", err)
	}
	pAdmin, err := svc.CreateTunnelProxy(ctx, AdminActor(), TunnelProxyInput{
		Name:         "KeepAdminUnowned",
		OutletSiteID: outlet.ID,
		ListenHost:   "127.0.0.1",
		ListenPort:   0,
		AutoStart:    true,
	})
	if err != nil {
		t.Fatalf("CreateTunnelProxy pAdmin: %v", err)
	}

	// Empty / whitespace token ID must be a no-op returning 0, nil.
	if n, err := svc.CleanupTunnelProxiesForOwnerToken(ctx, "   "); err != nil || n != 0 {
		t.Fatalf("CleanupTunnelProxiesForOwnerToken(empty) = (%d, %v), want (0, nil)", n, err)
	}

	// Clean up tok_revoke proxies.
	cleaned, err := svc.CleanupTunnelProxiesForOwnerToken(ctx, " tok_revoke ")
	if err != nil || cleaned != 2 {
		t.Fatalf("CleanupTunnelProxiesForOwnerToken(tok_revoke) = (%d, %v), want (2, nil)", cleaned, err)
	}

	// Calling again is idempotent (0, nil).
	if n, err := svc.CleanupTunnelProxiesForOwnerToken(ctx, "tok_revoke"); err != nil || n != 0 {
		t.Fatalf("second CleanupTunnelProxiesForOwnerToken(tok_revoke) = (%d, %v), want (0, nil)", n, err)
	}

	// Revoked listeners must be closed immediately.
	for _, closedAddr := range []string{pRevoke1.ListenAddr, pRevoke2.ListenAddr} {
		c, dialErr := net.DialTimeout("tcp", closedAddr, 500*time.Millisecond)
		if dialErr == nil {
			_ = c.Close()
			t.Fatalf("expected cleaned-up proxy listener %s to be closed, but dial succeeded", closedAddr)
		}
	}

	// Remaining proxies (tok_keep and unowned admin) must still exist in store and remain running.
	remaining, err := svc.ListTunnelProxies(ctx)
	if err != nil || len(remaining) != 2 {
		t.Fatalf("ListTunnelProxies after cleanup = %+v err=%v, want 2 items", remaining, err)
	}
	if remaining[0].ID != pOtherTok.ID || !remaining[0].Running || remaining[1].ID != pAdmin.ID || !remaining[1].Running {
		t.Fatalf("unexpected remaining proxies: %+v", remaining)
	}

	// Verify remaining running proxies still relay traffic properly.
	for _, liveURL := range []string{pOtherTok.HTTPProxyURL, pAdmin.HTTPProxyURL} {
		parsed, pErr := url.Parse(liveURL)
		if pErr != nil {
			t.Fatalf("parse %s: %v", liveURL, pErr)
		}
		client := &http.Client{
			Transport: &http.Transport{
				Proxy:             http.ProxyURL(parsed),
				DisableKeepAlives: true,
			},
			Timeout: 5 * time.Second,
		}
		resp, gErr := client.Get(httpTargetURL)
		if gErr != nil {
			t.Fatalf("GET via surviving proxy %s: %v", liveURL, gErr)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || string(body) != "bridge-http-ok:/ping" {
			t.Fatalf("surviving proxy %s GET = (%d, %q)", liveURL, resp.StatusCode, string(body))
		}
	}

	// Verify audit activity entries were recorded for both deleted token-owned proxies.
	activities, err := svc.ListActivityFiltered(ctx, store.ActivityFilter{
		Action: "tunnel_proxy.delete",
		Limit:  20,
	})
	if err != nil {
		t.Fatalf("ListActivityFiltered: %v", err)
	}
	seenCleaned := map[string]bool{}
	for _, act := range activities {
		if act.Details == nil || act.Details.Summary != "Cleaned up tunnel proxy owned by revoked or expired MCP token" {
			continue
		}
		pid, _ := act.Details.Params["proxy_id"].(string)
		tok, _ := act.Details.Params["owner_token_id"].(string)
		if tok == "tok_revoke" && (pid == pRevoke1.ID || pid == pRevoke2.ID) {
			seenCleaned[pid] = true
		}
	}
	if !seenCleaned[pRevoke1.ID] || !seenCleaned[pRevoke2.ID] {
		t.Fatalf("expected cleanup activity records for %s and %s, got seen=%v", pRevoke1.ID, pRevoke2.ID, seenCleaned)
	}
}
