package netguard_test

import (
	"testing"

	"noone/internal/netguard"
)

func TestIsLoopbackHostAndBindAddr(t *testing.T) {
	goodHosts := []string{
		"127.0.0.1",
		"127.0.0.2",
		"127.255.255.254",
		"::1",
		"[::1]",
		"localhost",
		"LOCALHOST",
		"LocalHost",
	}
	for _, h := range goodHosts {
		if !netguard.IsLoopbackHost(h) {
			t.Errorf("IsLoopbackHost(%q) = false, want true", h)
		}
	}

	badHosts := []string{
		"",
		" ",
		" localhost ",
		"localhost.",
		"localhost.evil.com",
		"evil.localhost",
		"127.0.0.1.evil.com",
		"127.0.0.1@evil.com",
		"127.000.000.001",
		"0.0.0.0",
		"::",
		"[::]",
		"::1%eth0",
		"[::1%eth0]",
		"[::1%25eth0]",
		"::ffff:127.0.0.1",
		"[127.0.0.1]",
		"[[::1]]",
		"192.168.1.10",
		"10.0.0.1",
		"127.0.0.1\x00",
		"localhost\r\n",
	}
	for _, h := range badHosts {
		if netguard.IsLoopbackHost(h) {
			t.Errorf("IsLoopbackHost(%q) = true, want false", h)
		}
	}

	goodAddrs := []string{
		"127.0.0.1:0",
		"127.0.0.1:18760",
		"127.0.0.2:8080",
		"localhost:18765",
		"LOCALHOST:0",
		"[::1]:0",
		"[::1]:18760",
	}
	for _, a := range goodAddrs {
		if err := netguard.ValidateLoopbackBindAddr(a); err != nil {
			t.Errorf("ValidateLoopbackBindAddr(%q) = %v, want nil", a, err)
		}
	}

	badAddrs := []string{
		"",
		"127.0.0.1",
		"127.0.0.1:",
		"127.0.0.1:65536",
		"127.0.0.1:-1",
		"127.0.0.1:+80",
		"127.0.0.1:080",
		"127.0.0.1:abc",
		"[127.0.0.1]:8080",
		"[localhost]:8080",
		"::1:8080",
		"[::1%eth0]:8080",
		"0.0.0.0:18760",
		"[::]:18760",
		"localhost.evil.com:18760",
		"192.168.1.5:18760",
	}
	for _, a := range badAddrs {
		if err := netguard.ValidateLoopbackBindAddr(a); err == nil {
			t.Errorf("ValidateLoopbackBindAddr(%q) = nil, want error", a)
		}
	}
}

func TestLoopbackHostHeaderOriginAndDevOrigin(t *testing.T) {
	goodHostHeaders := []string{
		"127.0.0.1",
		"127.0.0.1:18760",
		"localhost",
		"LOCALHOST:5173",
		"[::1]",
		"[::1]:18760",
	}
	for _, h := range goodHostHeaders {
		if !netguard.IsLoopbackHostHeader(h) {
			t.Errorf("IsLoopbackHostHeader(%q) = false, want true", h)
		}
	}

	badHostHeaders := []string{
		"",
		"::1",
		"127.0.0.1:0",
		"127.0.0.1:99999",
		"127.0.0.1:",
		"127.0.0.1:abc",
		"[127.0.0.1]",
		"[[::1]]",
		"[::1%eth0]:8080",
		"127.0.0.1@evil.com",
		"localhost.evil.com:8080",
		"127.0.0.1\r\nX-Injected: 1",
	}
	for _, h := range badHostHeaders {
		if netguard.IsLoopbackHostHeader(h) {
			t.Errorf("IsLoopbackHostHeader(%q) = true, want false", h)
		}
	}

	goodOrigins := []string{
		"http://127.0.0.1",
		"http://127.0.0.1:18760",
		"https://127.0.0.1:8443",
		"http://localhost",
		"http://LOCALHOST:5173",
		"http://[::1]",
		"http://[::1]:18760",
		"https://[::1]:8443",
	}
	for _, o := range goodOrigins {
		if !netguard.IsLoopbackOrigin(o) {
			t.Errorf("IsLoopbackOrigin(%q) = false, want true", o)
		}
	}

	badOrigins := []string{
		"",
		"null",
		"file://localhost",
		"javascript://127.0.0.1",
		"ws://127.0.0.1:8080",
		"mygo://localhost",
		"http://mygo.localhost",
		"http://localhost.evil.com",
		"http://127.0.0.1.evil.com",
		"http://127.0.0.1@evil.com",
		"http://evil.com@127.0.0.1:5173",
		"http://[::1%25eth0]:8080",
		"http://[::1%eth0]:8080",
		"http://127.0.0.1:0",
		"http://127.0.0.1:65536",
		"http://127.0.0.1:",
		"http://127.0.0.1:5173/",
		"http://127.0.0.1:5173/path",
		"http://127.0.0.1:5173?x=1",
		"http://127.0.0.1:5173#frag",
		"http://127.0.0.1:5173\x00",
	}
	for _, o := range badOrigins {
		if netguard.IsLoopbackOrigin(o) {
			t.Errorf("IsLoopbackOrigin(%q) = true, want false", o)
		}
	}

	if u, err := netguard.ValidateLoopbackHTTPURL("http://127.0.0.1:5173/"); err != nil || u != "http://127.0.0.1:5173" {
		t.Fatalf("ValidateLoopbackHTTPURL = (%q, %v), want http://127.0.0.1:5173", u, err)
	}
	if _, err := netguard.ValidateLoopbackHTTPURL("https://127.0.0.1:5173"); err == nil {
		t.Fatal("ValidateLoopbackHTTPURL must reject https scheme for dev URL")
	}
	if _, err := netguard.ValidateLoopbackHTTPURL("http://127.0.0.1@evil.com:5173"); err == nil {
		t.Fatal("ValidateLoopbackHTTPURL must reject userinfo")
	}

	if !netguard.MatchesLoopbackDevOrigin("http://localhost:5173", "http://127.0.0.1:5173") {
		t.Fatal("expected matching loopback port to satisfy MatchesLoopbackDevOrigin")
	}
	if !netguard.MatchesLoopbackDevOrigin("", "http://127.0.0.1:5173") {
		t.Fatal("expected empty Origin to satisfy active MatchesLoopbackDevOrigin")
	}
	if netguard.MatchesLoopbackDevOrigin("http://127.0.0.1:9999", "http://127.0.0.1:5173") {
		t.Fatal("mismatched port must fail MatchesLoopbackDevOrigin")
	}
	if netguard.MatchesLoopbackDevOrigin("https://127.0.0.1:5173", "http://127.0.0.1:5173") {
		t.Fatal("https origin must fail http dev origin check")
	}

	if got := netguard.LoopbackAddrPort("127.0.0.1:18765"); got != 18765 {
		t.Fatalf("LoopbackAddrPort = %d, want 18765", got)
	}
	if got := netguard.LoopbackAddrPort("0.0.0.0:18765"); got != 0 {
		t.Fatalf("LoopbackAddrPort(non-loopback) = %d, want 0", got)
	}
	if got := netguard.LoopbackURLPort("http://[::1]:18760"); got != 18760 {
		t.Fatalf("LoopbackURLPort = %d, want 18760", got)
	}
}
