package tunnel

import (
	"bytes"
	"net/netip"
	"testing"
)

func TestCompileAndBinaryPolicyRoundTrip(t *testing.T) {
	cp, err := CompilePolicy(SitePolicy{
		SiteID:      "site-1",
		PolicyEpoch: 42,
		Mode:        PolicyModeAllowlist,
		Rules: []PolicyRule{
			{Action: "allow", Type: "cidr", Value: "10.0.0.0/8"},
			{Action: "deny", Type: "ip", Value: "10.0.0.5"},
			{Action: "allow", Type: "cidr", Value: "2001:db8::/32"},
			{Action: "deny", Type: "ip", Value: "2001:db8::99"},
			{Action: "allow", Type: "port", Value: "80"},
			{Action: "allow", Type: "port", Value: "8000-8080"},
			{Action: "deny", Type: "port", Value: "8022"},
			{Action: "allow", Type: "domain", Value: "*.corp.local"},
			{Action: "deny", Type: "domain", Value: "secret.corp.local"},
		},
	})
	if err != nil {
		t.Fatalf("CompilePolicy: %v", err)
	}
	if cp.Epoch != 42 {
		t.Fatalf("Epoch = %d, want 42", cp.Epoch)
	}
	if cp.Flags != (PolicyFlagStrictIPAllowlist | PolicyFlagStrictPortAllowlist) {
		t.Fatalf("Flags = 0x%02x, want 0x03", cp.Flags)
	}

	decoded, err := DecodeBinaryPolicy(cp.BinaryPayload)
	if err != nil {
		t.Fatalf("DecodeBinaryPolicy: %v", err)
	}
	if !bytes.Equal(decoded.EncodeBinary(), cp.BinaryPayload) {
		t.Fatal("re-encoded binary policy differs from original")
	}
	if decoded.Epoch != cp.Epoch || decoded.Flags != cp.Flags {
		t.Fatalf("decoded header mismatch: epoch=%d flags=0x%02x", decoded.Epoch, decoded.Flags)
	}
	if len(decoded.AllowV4) != 1 || len(decoded.DenyV4) != 1 || len(decoded.AllowV6) != 1 || len(decoded.DenyV6) != 1 {
		t.Fatalf("unexpected decoded IP counts: %+v", decoded)
	}
	if len(decoded.AllowPorts) != 2 || len(decoded.DenyPorts) != 1 {
		t.Fatalf("unexpected decoded port counts: %+v", decoded)
	}

	// Domain rules: deny-first, wildcard matches apex and subdomains.
	if err := cp.CheckHostPort("api.corp.local", 80); err != nil {
		t.Fatalf("expected api.corp.local:80 allowed, got %v", err)
	}
	if err := cp.CheckHostPort("corp.local", 8080); err != nil {
		t.Fatalf("expected corp.local:8080 allowed, got %v", err)
	}
	if err := cp.CheckHostPort("secret.corp.local", 80); ErrorCode(err) != CodeDenied {
		t.Fatalf("expected secret.corp.local denied, got %v", err)
	}
	if err := cp.CheckHostPort("evil.example", 80); ErrorCode(err) != CodeDenied {
		t.Fatalf("expected evil.example denied, got %v", err)
	}
	// Port deny overrides allow range.
	if err := cp.CheckHostPort("api.corp.local", 8022); ErrorCode(err) != CodeDenied {
		t.Fatalf("expected port 8022 denied, got %v", err)
	}
	if err := cp.CheckHostPort("api.corp.local", 443); ErrorCode(err) != CodeDenied {
		t.Fatalf("expected port 443 denied, got %v", err)
	}

	// IP rules checked via both original and wire-decoded policy (endpoint side).
	for _, p := range []*CompiledPolicy{cp, decoded} {
		if err := p.CheckIPPort(netip.MustParseAddr("10.1.2.3"), 80); err != nil {
			t.Fatalf("expected 10.1.2.3:80 allowed, got %v", err)
		}
		if err := p.CheckIPPort(netip.MustParseAddr("10.0.0.5"), 80); ErrorCode(err) != CodeDenied {
			t.Fatalf("expected 10.0.0.5 denied, got %v", err)
		}
		if err := p.CheckIPPort(netip.MustParseAddr("192.168.1.1"), 80); ErrorCode(err) != CodeDenied {
			t.Fatalf("expected 192.168.1.1 denied, got %v", err)
		}
		if err := p.CheckIPPort(netip.MustParseAddr("2001:db8::1"), 8000); err != nil {
			t.Fatalf("expected 2001:db8::1:8000 allowed, got %v", err)
		}
		if err := p.CheckIPPort(netip.MustParseAddr("2001:db8::99"), 8000); ErrorCode(err) != CodeDenied {
			t.Fatalf("expected 2001:db8::99 denied, got %v", err)
		}
	}
}

func TestPolicyIPv4MappedIPv6DualTableMatching(t *testing.T) {
	// Deny 127.0.0.0/8 in IPv4 table: ::ffff:127.0.0.1 MUST be denied.
	denyV4Pol, err := CompilePolicy(SitePolicy{
		PolicyEpoch: 1,
		Mode:        PolicyModeDenylist,
		Rules:       []PolicyRule{{Action: "deny", Type: "cidr", Value: "127.0.0.0/8"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	mappedLoopback := netip.MustParseAddr("::ffff:127.0.0.1")
	if err := denyV4Pol.CheckIPPort(mappedLoopback, 80); ErrorCode(err) != CodeDenied {
		t.Fatalf("IPv4-mapped IPv6 %s bypassed IPv4 denylist: got %v", mappedLoopback, err)
	}

	// Deny ::ffff:10.0.0.0/104 in IPv6 table: ::ffff:10.1.2.3 MUST also be denied.
	denyV6Pol, err := CompilePolicy(SitePolicy{
		PolicyEpoch: 2,
		Mode:        PolicyModeDenylist,
		Rules:       []PolicyRule{{Action: "deny", Type: "cidr", Value: "::ffff:10.0.0.0/104"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	mappedPriv := netip.MustParseAddr("::ffff:10.1.2.3")
	if err := denyV6Pol.CheckIPPort(mappedPriv, 443); ErrorCode(err) != CodeDenied {
		t.Fatalf("IPv4-mapped IPv6 %s bypassed IPv6 denylist: got %v", mappedPriv, err)
	}

	// Allowlist 10.0.0.0/8 in IPv4 table allows ::ffff:10.1.2.3 (unless denied in V6 table).
	allowV4Pol, err := CompilePolicy(SitePolicy{
		PolicyEpoch: 3,
		Mode:        PolicyModeAllowlist,
		Rules:       []PolicyRule{{Action: "allow", Type: "cidr", Value: "10.0.0.0/8"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := allowV4Pol.CheckIPPort(mappedPriv, 443); err != nil {
		t.Fatalf("expected %s allowed via IPv4 allowlist, got %v", mappedPriv, err)
	}
	if err := allowV4Pol.CheckIPPort(mappedLoopback, 443); ErrorCode(err) != CodeDenied {
		t.Fatalf("expected %s denied by IPv4 allowlist, got %v", mappedLoopback, err)
	}
}

func TestDefaultAllowAllAllowsLoopbackAndPrivate(t *testing.T) {
	cp := DefaultAllowAllPolicy(0)
	for _, target := range []string{"127.0.0.1", "10.0.0.1", "192.168.1.1", "169.254.169.254", "::1", "::ffff:127.0.0.1", "localhost"} {
		if err := cp.CheckHostPort(target, 8080); err != nil {
			t.Fatalf("default allow_all must allow %s, got %v", target, err)
		}
	}
}

func TestErrorMappings(t *testing.T) {
	cases := []struct {
		code   string
		socks5 byte
		httpSt int
	}{
		{CodeDenied, 0x02, 403},
		{CodeNetworkUnreachable, 0x03, 502},
		{CodeDNSFailed, 0x04, 502},
		{CodeConnectRefused, 0x05, 502},
		{CodeConnectTimeout, 0x06, 504},
		{CodeInvalidArgument, 0x08, 400},
		{CodeStreamLimit, 0x01, 503},
		{CodeBusy, 0x01, 503},
		{CodeProxySiteUnsupported, 0x02, 403},
	}
	for _, tc := range cases {
		err := &Error{Code: tc.code}
		if got := SOCKS5ReplyCode(err); got != tc.socks5 {
			t.Fatalf("SOCKS5ReplyCode(%s) = 0x%02x, want 0x%02x", tc.code, got, tc.socks5)
		}
		if got := HTTPStatusCode(err); got != tc.httpSt {
			t.Fatalf("HTTPStatusCode(%s) = %d, want %d", tc.code, got, tc.httpSt)
		}
	}
}

func TestPolicyDomainOnlyAllowlistDeniesLiteralIPs(t *testing.T) {
	cp, err := CompilePolicy(SitePolicy{
		SiteID:      "site-domain-only",
		PolicyEpoch: 7,
		Mode:        PolicyModeAllowlist,
		Rules: []PolicyRule{
			{Action: "allow", Type: "domain", Value: "example.com"},
		},
	})
	if err != nil {
		t.Fatalf("CompilePolicy: %v", err)
	}
	if err := cp.CheckHostPort("example.com", 443); err != nil {
		t.Fatalf("expected example.com allowed, got %v", err)
	}
	for _, literal := range []string{"127.0.0.1", "169.254.169.254", "::1", "::ffff:127.0.0.1"} {
		if err := cp.CheckHostPort(literal, 80); err == nil {
			t.Fatalf("expected literal IP %s denied under domain-only allowlist", literal)
		}
	}
}

func TestPolicyConjunctiveTargetAndPortRules(t *testing.T) {
	denyCP, err := CompilePolicy(SitePolicy{
		SiteID:      "site-deny-conj",
		PolicyEpoch: 8,
		Mode:        PolicyModeDenylist,
		Rules: []PolicyRule{
			{Action: "deny", Type: "ip", Value: "127.0.0.1", Ports: "58026"},
		},
	})
	if err != nil {
		t.Fatalf("CompilePolicy denylist: %v", err)
	}
	if err := denyCP.CheckHostPort("127.0.0.1", 58026); err == nil {
		t.Fatal("expected 127.0.0.1:58026 denied")
	}
	if err := denyCP.CheckHostPort("127.0.0.1", 58028); err != nil {
		t.Fatalf("expected 127.0.0.1:58028 allowed, got %v", err)
	}
	if err := denyCP.CheckHostPort("10.0.0.1", 58026); err != nil {
		t.Fatalf("expected 10.0.0.1:58026 allowed, got %v", err)
	}

	allowCP, err := CompilePolicy(SitePolicy{
		SiteID:      "site-allow-conj",
		PolicyEpoch: 9,
		Mode:        PolicyModeAllowlist,
		Rules: []PolicyRule{
			{Action: "allow", Type: "ip", Value: "10.0.0.1", Ports: "80"},
			{Action: "allow", Type: "ip", Value: "192.168.1.1", Ports: "22"},
		},
	})
	if err != nil {
		t.Fatalf("CompilePolicy allowlist: %v", err)
	}
	if err := allowCP.CheckHostPort("10.0.0.1", 80); err != nil {
		t.Fatalf("expected 10.0.0.1:80 allowed, got %v", err)
	}
	if err := allowCP.CheckHostPort("192.168.1.1", 22); err != nil {
		t.Fatalf("expected 192.168.1.1:22 allowed, got %v", err)
	}
	if err := allowCP.CheckHostPort("10.0.0.1", 22); err == nil {
		t.Fatal("expected cross-product 10.0.0.1:22 denied")
	}
	if err := allowCP.CheckHostPort("192.168.1.1", 80); err == nil {
		t.Fatal("expected cross-product 192.168.1.1:80 denied")
	}
}
