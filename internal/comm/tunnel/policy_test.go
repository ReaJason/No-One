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
	wantFlags := PolicyFlagStrictIPAllowlist | PolicyFlagStrictPortAllowlist | PolicyFlagHasScopedRules | PolicyFlagAllowlistMode
	if cp.Flags != wantFlags {
		t.Fatalf("Flags = 0x%02x, want 0x%02x", cp.Flags, wantFlags)
	}
	if len(cp.ScopedRules) != 9 {
		t.Fatalf("ScopedRules = %d, want 9", len(cp.ScopedRules))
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
	if decoded.Mode != PolicyModeAllowlist || len(decoded.ScopedRules) != 9 {
		t.Fatalf("decoded scoped metadata mismatch: mode=%q scoped=%d", decoded.Mode, len(decoded.ScopedRules))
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

func flatPolicySize(cp *CompiledPolicy) int {
	return 2 +
		2 + len(cp.AllowV4)*5 +
		2 + len(cp.DenyV4)*5 +
		2 + len(cp.AllowV6)*17 +
		2 + len(cp.DenyV6)*17 +
		2 + len(cp.AllowPorts)*4 +
		2 + len(cp.DenyPorts)*4 +
		1
}

func TestPolicyPureFlatV1NoScopedTrailer(t *testing.T) {
	cp, err := CompilePolicy(SitePolicy{
		SiteID:      "site-flat-v1",
		PolicyEpoch: 10,
		Mode:        PolicyModeAllowlist,
		Rules: []PolicyRule{
			{Action: "allow", Type: "cidr", Value: "10.0.0.0/8"},
			{Action: "deny", Type: "ip", Value: "10.0.0.5"},
			{Action: "allow", Type: "cidr", Value: "2001:db8::/32"},
			{Action: "allow", Type: "port", Value: "80"},
			{Action: "allow", Type: "port", Value: "8000-8080"},
			{Action: "deny", Type: "port", Value: "8022"},
		},
	})
	if err != nil {
		t.Fatalf("CompilePolicy: %v", err)
	}
	wantFlags := PolicyFlagStrictIPAllowlist | PolicyFlagStrictPortAllowlist
	if cp.Flags != wantFlags {
		t.Fatalf("Flags = 0x%02x, want 0x%02x", cp.Flags, wantFlags)
	}
	if len(cp.ScopedRules) != 0 {
		t.Fatalf("flat v1 policy must not carry scoped rules, got %d", len(cp.ScopedRules))
	}
	if len(cp.BinaryPayload) != flatPolicySize(cp) {
		t.Fatalf("binary payload length = %d, want flat v1 length %d", len(cp.BinaryPayload), flatPolicySize(cp))
	}
	if cp.BinaryPayload[len(cp.BinaryPayload)-1] != wantFlags {
		t.Fatalf("flat v1 trailer flags = 0x%02x, want 0x%02x", cp.BinaryPayload[len(cp.BinaryPayload)-1], wantFlags)
	}
	decoded, err := DecodeBinaryPolicy(cp.BinaryPayload)
	if err != nil {
		t.Fatalf("DecodeBinaryPolicy: %v", err)
	}
	if decoded.Mode != PolicyModeAllowlist || len(decoded.ScopedRules) != 0 || decoded.Flags != wantFlags {
		t.Fatalf("decoded flat v1 mismatch: mode=%q flags=0x%02x scoped=%d", decoded.Mode, decoded.Flags, len(decoded.ScopedRules))
	}
	if !bytes.Equal(decoded.EncodeBinary(), cp.BinaryPayload) {
		t.Fatal("flat v1 re-encoded payload differs")
	}
	if err := decoded.CheckHostPort("api.example", 80); err != nil {
		t.Fatalf("expected api.example:80 allowed, got %v", err)
	}
	if err := decoded.CheckHostPort("api.example", 443); ErrorCode(err) != CodeDenied {
		t.Fatalf("expected api.example:443 denied, got %v", err)
	}
	if err := decoded.CheckIPPort(netip.MustParseAddr("10.1.2.3"), 80); err != nil {
		t.Fatalf("expected 10.1.2.3:80 allowed, got %v", err)
	}
	if err := decoded.CheckIPPort(netip.MustParseAddr("10.0.0.5"), 80); ErrorCode(err) != CodeDenied {
		t.Fatalf("expected 10.0.0.5 denied, got %v", err)
	}
	if err := decoded.CheckIPPort(netip.MustParseAddr("10.1.2.3"), 443); ErrorCode(err) != CodeDenied {
		t.Fatalf("expected 10.1.2.3:443 denied, got %v", err)
	}
}

func TestPolicyPurePortOnlyAllowlist(t *testing.T) {
	cp, err := CompilePolicy(SitePolicy{
		SiteID:      "site-port-only",
		PolicyEpoch: 11,
		Mode:        PolicyModeAllowlist,
		Rules: []PolicyRule{
			{Action: "allow", Type: "port", Value: "80"},
			{Action: "allow", Type: "port", Value: "8000-8080"},
		},
	})
	if err != nil {
		t.Fatalf("CompilePolicy: %v", err)
	}
	if (cp.Flags & PolicyFlagStrictIPAllowlist) != 0 {
		t.Fatalf("pure port-only allowlist must not set StrictIPAllowlist, flags=0x%02x", cp.Flags)
	}
	if (cp.Flags & PolicyFlagStrictPortAllowlist) == 0 {
		t.Fatalf("pure port-only allowlist must set StrictPortAllowlist, flags=0x%02x", cp.Flags)
	}
	if (cp.Flags & PolicyFlagHasScopedRules) != 0 {
		t.Fatalf("pure port-only allowlist must remain flat, flags=0x%02x", cp.Flags)
	}
	decoded, err := DecodeBinaryPolicy(cp.BinaryPayload)
	if err != nil {
		t.Fatalf("DecodeBinaryPolicy: %v", err)
	}
	if decoded.Mode != PolicyModeAllowlist {
		t.Fatalf("decoded mode = %q, want allowlist", decoded.Mode)
	}
	for _, p := range []*CompiledPolicy{cp, decoded} {
		if err := p.CheckHostPort("any.example", 80); err != nil {
			t.Fatalf("expected any.example:80 allowed, got %v", err)
		}
		if err := p.CheckHostPort("any.example", 443); ErrorCode(err) != CodeDenied {
			t.Fatalf("expected any.example:443 denied, got %v", err)
		}
		if err := p.CheckIPPort(netip.MustParseAddr("203.0.113.9"), 8080); err != nil {
			t.Fatalf("expected 203.0.113.9:8080 allowed, got %v", err)
		}
		if err := p.CheckIPPort(netip.MustParseAddr("203.0.113.9"), 443); ErrorCode(err) != CodeDenied {
			t.Fatalf("expected 203.0.113.9:443 denied, got %v", err)
		}
	}
}

func TestPolicyPortQualifiedDenyRules(t *testing.T) {
	cp, err := CompilePolicy(SitePolicy{
		SiteID:      "site-port-deny",
		PolicyEpoch: 12,
		Mode:        PolicyModeDenylist,
		Rules: []PolicyRule{
			{Action: "deny", Type: "cidr", Value: "10.0.0.0/8", Ports: "443"},
			{Action: "deny", Type: "cidr", Value: "2001:db8::/32", Ports: "8443"},
			{Action: "deny", Type: "domain", Value: "*.internal.example", Ports: "22,2222"},
			{Action: "deny", Type: "ip", Value: "192.168.1.10", Ports: "8080-8090"},
		},
	})
	if err != nil {
		t.Fatalf("CompilePolicy: %v", err)
	}
	if (cp.Flags & PolicyFlagHasScopedRules) == 0 {
		t.Fatalf("scoped deny rules must set HasScopedRules, flags=0x%02x", cp.Flags)
	}
	if (cp.Flags & PolicyFlagAllowlistMode) != 0 {
		t.Fatalf("denylist policy must not set AllowlistMode, flags=0x%02x", cp.Flags)
	}
	decoded, err := DecodeBinaryPolicy(cp.BinaryPayload)
	if err != nil {
		t.Fatalf("DecodeBinaryPolicy: %v", err)
	}
	for _, p := range []*CompiledPolicy{cp, decoded} {
		deniedHosts := []struct {
			host string
			port uint16
		}{
			{"10.1.2.3", 443},
			{"2001:db8::1", 8443},
			{"api.internal.example", 22},
			{"internal.example", 2222},
			{"192.168.1.10", 8085},
		}
		for _, tc := range deniedHosts {
			if err := p.CheckHostPort(tc.host, tc.port); ErrorCode(err) != CodeDenied {
				t.Fatalf("expected %s:%d denied, got %v", tc.host, tc.port, err)
			}
		}
		allowedHosts := []struct {
			host string
			port uint16
		}{
			{"10.1.2.3", 80},
			{"2001:db8::1", 443},
			{"api.internal.example", 80},
			{"internal.example", 80},
			{"192.168.1.10", 80},
			{"192.168.1.11", 8085},
		}
		for _, tc := range allowedHosts {
			if err := p.CheckHostPort(tc.host, tc.port); err != nil {
				t.Fatalf("expected %s:%d allowed, got %v", tc.host, tc.port, err)
			}
		}
		if err := p.CheckIPPort(netip.MustParseAddr("10.1.2.3"), 443); ErrorCode(err) != CodeDenied {
			t.Fatalf("expected 10.1.2.3:443 denied, got %v", err)
		}
		if err := p.CheckIPPort(netip.MustParseAddr("10.1.2.3"), 80); err != nil {
			t.Fatalf("expected 10.1.2.3:80 allowed, got %v", err)
		}
		if err := p.CheckIPPort(netip.MustParseAddr("192.168.1.10"), 8085); ErrorCode(err) != CodeDenied {
			t.Fatalf("expected 192.168.1.10:8085 denied, got %v", err)
		}
	}
}

func TestPolicyAllowlistNonCartesianCIDRPortRules(t *testing.T) {
	cp, err := CompilePolicy(SitePolicy{
		SiteID:      "site-non-cartesian",
		PolicyEpoch: 13,
		Mode:        PolicyModeAllowlist,
		Rules: []PolicyRule{
			{Action: "allow", Type: "cidr", Value: "10.0.0.0/8", Ports: "80"},
			{Action: "allow", Type: "cidr", Value: "172.16.0.0/12", Ports: "443"},
		},
	})
	if err != nil {
		t.Fatalf("CompilePolicy: %v", err)
	}
	wantFlags := PolicyFlagStrictIPAllowlist | PolicyFlagStrictPortAllowlist | PolicyFlagHasScopedRules | PolicyFlagAllowlistMode
	if cp.Flags != wantFlags {
		t.Fatalf("Flags = 0x%02x, want 0x%02x", cp.Flags, wantFlags)
	}
	decoded, err := DecodeBinaryPolicy(cp.BinaryPayload)
	if err != nil {
		t.Fatalf("DecodeBinaryPolicy: %v", err)
	}
	for _, p := range []*CompiledPolicy{cp, decoded} {
		allowed := []struct {
			ip   string
			port uint16
		}{
			{"10.1.2.3", 80},
			{"172.16.1.1", 443},
		}
		for _, tc := range allowed {
			if err := p.CheckIPPort(netip.MustParseAddr(tc.ip), tc.port); err != nil {
				t.Fatalf("expected %s:%d allowed, got %v", tc.ip, tc.port, err)
			}
			if err := p.CheckHostPort(tc.ip, tc.port); err != nil {
				t.Fatalf("expected host %s:%d allowed, got %v", tc.ip, tc.port, err)
			}
		}
		denied := []struct {
			ip   string
			port uint16
		}{
			{"10.1.2.3", 443},
			{"172.16.1.1", 80},
			{"10.1.2.3", 22},
			{"192.168.1.1", 80},
		}
		for _, tc := range denied {
			if err := p.CheckIPPort(netip.MustParseAddr(tc.ip), tc.port); ErrorCode(err) != CodeDenied {
				t.Fatalf("expected %s:%d denied, got %v", tc.ip, tc.port, err)
			}
		}
	}
}

func TestPolicyMixedUnrestrictedAndPortRestrictedAllowRules(t *testing.T) {
	cp, err := CompilePolicy(SitePolicy{
		SiteID:      "site-mixed-allow",
		PolicyEpoch: 14,
		Mode:        PolicyModeAllowlist,
		Rules: []PolicyRule{
			{Action: "allow", Type: "cidr", Value: "10.0.0.0/8"},
			{Action: "allow", Type: "ip", Value: "192.168.1.5", Ports: "22-23"},
		},
	})
	if err != nil {
		t.Fatalf("CompilePolicy: %v", err)
	}
	wantFlags := PolicyFlagStrictIPAllowlist | PolicyFlagHasScopedRules | PolicyFlagAllowlistMode
	if cp.Flags != wantFlags {
		t.Fatalf("Flags = 0x%02x, want 0x%02x", cp.Flags, wantFlags)
	}
	decoded, err := DecodeBinaryPolicy(cp.BinaryPayload)
	if err != nil {
		t.Fatalf("DecodeBinaryPolicy: %v", err)
	}
	if decoded.Mode != PolicyModeAllowlist || len(decoded.ScopedRules) != 2 {
		t.Fatalf("decoded scoped mismatch: mode=%q scoped=%d", decoded.Mode, len(decoded.ScopedRules))
	}
	for _, p := range []*CompiledPolicy{cp, decoded} {
		allowed := []struct {
			ip   string
			port uint16
		}{
			{"10.1.2.3", 80},
			{"10.1.2.3", 22},
			{"10.1.2.3", 443},
			{"192.168.1.5", 22},
			{"192.168.1.5", 23},
		}
		for _, tc := range allowed {
			if err := p.CheckIPPort(netip.MustParseAddr(tc.ip), tc.port); err != nil {
				t.Fatalf("expected %s:%d allowed, got %v", tc.ip, tc.port, err)
			}
			if err := p.CheckHostPort(tc.ip, tc.port); err != nil {
				t.Fatalf("expected host %s:%d allowed, got %v", tc.ip, tc.port, err)
			}
		}
		denied := []struct {
			ip   string
			port uint16
		}{
			{"192.168.1.5", 80},
			{"192.168.1.6", 22},
			{"8.8.8.8", 80},
		}
		for _, tc := range denied {
			if err := p.CheckIPPort(netip.MustParseAddr(tc.ip), tc.port); ErrorCode(err) != CodeDenied {
				t.Fatalf("expected %s:%d denied, got %v", tc.ip, tc.port, err)
			}
		}
	}
}

func TestPolicyScopedIPv4MappedIPv6Normalization(t *testing.T) {
	denyCP, err := CompilePolicy(SitePolicy{
		SiteID:      "site-scoped-mapped-deny",
		PolicyEpoch: 15,
		Mode:        PolicyModeDenylist,
		Rules: []PolicyRule{
			{Action: "deny", Type: "cidr", Value: "::ffff:10.0.0.0/104", Ports: "443"},
		},
	})
	if err != nil {
		t.Fatalf("CompilePolicy deny: %v", err)
	}
	decodedDeny, err := DecodeBinaryPolicy(denyCP.BinaryPayload)
	if err != nil {
		t.Fatalf("DecodeBinaryPolicy deny: %v", err)
	}
	for _, p := range []*CompiledPolicy{denyCP, decodedDeny} {
		if err := p.CheckIPPort(netip.MustParseAddr("10.1.2.3"), 443); ErrorCode(err) != CodeDenied {
			t.Fatalf("IPv4 literal bypassed mapped IPv6 scoped deny: %v", err)
		}
		if err := p.CheckHostPort("::ffff:10.1.2.3", 443); ErrorCode(err) != CodeDenied {
			t.Fatalf("mapped IPv6 host bypassed scoped deny: %v", err)
		}
		if err := p.CheckIPPort(netip.MustParseAddr("10.1.2.3"), 80); err != nil {
			t.Fatalf("expected 10.1.2.3:80 allowed, got %v", err)
		}
	}

	allowCP, err := CompilePolicy(SitePolicy{
		SiteID:      "site-scoped-mapped-allow",
		PolicyEpoch: 16,
		Mode:        PolicyModeAllowlist,
		Rules: []PolicyRule{
			{Action: "allow", Type: "cidr", Value: "10.0.0.0/8", Ports: "80"},
		},
	})
	if err != nil {
		t.Fatalf("CompilePolicy allow: %v", err)
	}
	decodedAllow, err := DecodeBinaryPolicy(allowCP.BinaryPayload)
	if err != nil {
		t.Fatalf("DecodeBinaryPolicy allow: %v", err)
	}
	for _, p := range []*CompiledPolicy{allowCP, decodedAllow} {
		if err := p.CheckHostPort("::ffff:10.1.2.3", 80); err != nil {
			t.Fatalf("expected mapped IPv6 allowed via IPv4 scoped rule, got %v", err)
		}
		if err := p.CheckHostPort("::ffff:10.1.2.3", 443); ErrorCode(err) != CodeDenied {
			t.Fatalf("expected mapped IPv6 denied on port 443, got %v", err)
		}
	}
}

func TestDecodeBinaryPolicyRejectsTruncatedScopedPayload(t *testing.T) {
	cp, err := CompilePolicy(SitePolicy{
		SiteID:      "site-truncated",
		PolicyEpoch: 17,
		Mode:        PolicyModeAllowlist,
		Rules: []PolicyRule{
			{Action: "allow", Type: "domain", Value: "*.example.test", Ports: "443"},
		},
	})
	if err != nil {
		t.Fatalf("CompilePolicy: %v", err)
	}
	if _, err := DecodeBinaryPolicy(cp.BinaryPayload[:len(cp.BinaryPayload)-1]); err == nil {
		t.Fatal("expected truncated scoped payload to fail decode")
	}

	flat, err := CompilePolicy(SitePolicy{
		SiteID:      "site-flat-corrupt-flag",
		PolicyEpoch: 18,
		Mode:        PolicyModeAllowlist,
		Rules: []PolicyRule{
			{Action: "allow", Type: "cidr", Value: "10.0.0.0/8"},
		},
	})
	if err != nil {
		t.Fatalf("CompilePolicy flat: %v", err)
	}
	corrupted := append([]byte(nil), flat.BinaryPayload...)
	corrupted[len(corrupted)-1] |= PolicyFlagHasScopedRules
	if _, err := DecodeBinaryPolicy(corrupted); err == nil {
		t.Fatal("expected scoped flag without trailer to fail decode")
	}
}

func TestCheckHostIPPortParity(t *testing.T) {
	resolvedIP := netip.MustParseAddr("93.184.216.34")

	// (a) Pure domain allowlist rejects CheckIPPort(ip, port) while allowing CheckHostIPPort("example.com", ip, port).
	domainOnly, err := CompilePolicy(SitePolicy{
		SiteID:      "site-pure-domain",
		PolicyEpoch: 21,
		Mode:        PolicyModeAllowlist,
		Rules: []PolicyRule{
			{Action: "allow", Type: "domain", Value: "example.com"},
		},
	})
	if err != nil {
		t.Fatalf("CompilePolicy(domainOnly): %v", err)
	}
	decodedDomainOnly, err := DecodeBinaryPolicy(domainOnly.BinaryPayload)
	if err != nil {
		t.Fatalf("DecodeBinaryPolicy(domainOnly): %v", err)
	}
	for _, p := range []*CompiledPolicy{domainOnly, decodedDomainOnly} {
		if err := p.CheckIPPort(resolvedIP, 443); ErrorCode(err) != CodeDenied {
			t.Fatalf("pure domain allowlist must deny CheckIPPort(%s, 443), got %v", resolvedIP, err)
		}
		if err := p.CheckHostIPPort(resolvedIP.String(), resolvedIP, 443); ErrorCode(err) != CodeDenied {
			t.Fatalf("pure domain allowlist must deny IP-literal host %s, got %v", resolvedIP, err)
		}
		if err := p.CheckHostIPPort("EXAMPLE.COM.", resolvedIP, 443); err != nil {
			t.Fatalf("pure domain allowlist must allow EXAMPLE.COM., got %v", err)
		}
		if err := p.CheckHostIPPort("other.com", resolvedIP, 443); ErrorCode(err) != CodeDenied {
			t.Fatalf("pure domain allowlist must deny other.com, got %v", err)
		}
	}

	// (b) Mixed domain allow (api.partner.com:443) + CIDR allow (10.0.0.0/8:80).
	mixed, err := CompilePolicy(SitePolicy{
		SiteID:      "site-mixed-domain-cidr",
		PolicyEpoch: 22,
		Mode:        PolicyModeAllowlist,
		Rules: []PolicyRule{
			{Action: "allow", Type: "domain", Value: "api.partner.com", Ports: "443"},
			{Action: "allow", Type: "cidr", Value: "10.0.0.0/8", Ports: "80"},
		},
	})
	if err != nil {
		t.Fatalf("CompilePolicy(mixed): %v", err)
	}
	decodedMixed, err := DecodeBinaryPolicy(mixed.BinaryPayload)
	if err != nil {
		t.Fatalf("DecodeBinaryPolicy(mixed): %v", err)
	}
	publicIP := netip.MustParseAddr("198.51.100.25")
	privateIP := netip.MustParseAddr("10.2.3.4")
	for _, p := range []*CompiledPolicy{mixed, decodedMixed} {
		if err := p.CheckHostIPPort("api.partner.com", publicIP, 443); err != nil {
			t.Fatalf("mixed allowlist must allow api.partner.com:443 -> %s, got %v", publicIP, err)
		}
		if err := p.CheckHostIPPort("evil.com", publicIP, 443); ErrorCode(err) != CodeDenied {
			t.Fatalf("mixed allowlist must deny evil.com:443 -> %s, got %v", publicIP, err)
		}
		if err := p.CheckHostIPPort("api.partner.com", publicIP, 80); ErrorCode(err) != CodeDenied {
			t.Fatalf("mixed allowlist must deny cross-product api.partner.com:80, got %v", err)
		}
		if err := p.CheckHostIPPort("internal.svc", privateIP, 80); err != nil {
			t.Fatalf("mixed allowlist must allow CIDR match 10.2.3.4:80, got %v", err)
		}
		if err := p.CheckHostIPPort("internal.svc", privateIP, 443); ErrorCode(err) != CodeDenied {
			t.Fatalf("mixed allowlist must deny 10.2.3.4:443, got %v", err)
		}
	}

	// (c) Port-qualified domain deny *.internal.example:22 blocks port 22 while allowing port 443.
	portDomainDeny, err := CompilePolicy(SitePolicy{
		SiteID:      "site-port-domain-deny",
		PolicyEpoch: 23,
		Mode:        PolicyModeDenylist,
		Rules: []PolicyRule{
			{Action: "deny", Type: "domain", Value: "*.internal.example", Ports: "22"},
		},
	})
	if err != nil {
		t.Fatalf("CompilePolicy(portDomainDeny): %v", err)
	}
	decodedPortDomainDeny, err := DecodeBinaryPolicy(portDomainDeny.BinaryPayload)
	if err != nil {
		t.Fatalf("DecodeBinaryPolicy(portDomainDeny): %v", err)
	}
	for _, p := range []*CompiledPolicy{portDomainDeny, decodedPortDomainDeny} {
		if err := p.CheckHostIPPort("db.internal.example", resolvedIP, 22); ErrorCode(err) != CodeDenied {
			t.Fatalf("port-qualified domain deny must block db.internal.example:22, got %v", err)
		}
		if err := p.CheckHostIPPort("db.internal.example", resolvedIP, 443); err != nil {
			t.Fatalf("port-qualified domain deny must allow db.internal.example:443, got %v", err)
		}
	}
}
