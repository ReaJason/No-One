package netguard_test

import (
	"net"
	"net/url"
	"strings"
	"testing"

	"noone/internal/netguard"
)

func FuzzLoopbackHostAndOrigin(f *testing.F) {
	seeds := []string{
		"127.0.0.1",
		"127.0.0.1:18760",
		"localhost",
		"LOCALHOST:5173",
		"::1",
		"[::1]:18765",
		"http://127.0.0.1:5173",
		"https://[::1]:8443",
		"http://localhost",
		"http://localhost.evil.com",
		"http://127.0.0.1@evil.com",
		"http://evil.com@127.0.0.1:5173",
		"http://[::1%25eth0]:8080",
		"http://[::ffff:127.0.0.1]:8080",
		"http://127.000.000.001:8080",
		"http://0.0.0.0:8080",
		"http://127.0.0.1:0",
		"http://127.0.0.1:65536",
		"http://127.0.0.1:5173/path?q=1#frag",
		"http://127.0.0.1\x00.evil.com",
		"[[::1]]",
		"[127.0.0.1]:80",
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, raw string) {
		_ = netguard.IsLoopbackHost(raw)
		_ = netguard.LoopbackAddrPort(raw)
		_ = netguard.LoopbackURLPort(raw)
		_ = netguard.MatchesLoopbackDevOrigin(raw, "http://127.0.0.1:5173")

		if err := netguard.ValidateLoopbackBindAddr(raw); err == nil {
			if strings.ContainsAny(raw, " \t\r\n\x00%@/\\?#") {
				t.Fatalf("ValidateLoopbackBindAddr accepted forbidden character in %q", raw)
			}
			host, _, splitErr := net.SplitHostPort(raw)
			if splitErr != nil {
				t.Fatalf("ValidateLoopbackBindAddr accepted unsplit address %q: %v", raw, splitErr)
			}
			if !strings.EqualFold(host, "localhost") {
				ip := net.ParseIP(host)
				if ip == nil || !ip.IsLoopback() {
					t.Fatalf("ValidateLoopbackBindAddr accepted non-loopback IP %q (host=%q)", raw, host)
				}
			}
		}

		if netguard.IsLoopbackHostHeader(raw) {
			trimmed := strings.TrimSpace(raw)
			if strings.ContainsAny(trimmed, " \t\r\n\x00%@/\\?#") {
				t.Fatalf("IsLoopbackHostHeader accepted forbidden character in %q", raw)
			}
		}

		if netguard.IsLoopbackOrigin(raw) {
			if strings.ContainsAny(raw, " \t\r\n\x00%@\\?#") {
				t.Fatalf("IsLoopbackOrigin accepted forbidden character in %q", raw)
			}
			u, err := url.Parse(raw)
			if err != nil {
				t.Fatalf("IsLoopbackOrigin accepted unparseable URL %q: %v", raw, err)
			}
			if (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
				t.Fatalf("IsLoopbackOrigin accepted non-origin URL components in %q: %+v", raw, u)
			}
			hn := u.Hostname()
			if !strings.EqualFold(hn, "localhost") {
				ip := net.ParseIP(hn)
				if ip == nil || !ip.IsLoopback() {
					t.Fatalf("IsLoopbackOrigin accepted non-loopback hostname %q in %q", hn, raw)
				}
			}
		}
	})
}
