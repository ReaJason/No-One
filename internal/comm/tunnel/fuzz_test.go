package tunnel

import (
	"bytes"
	"fmt"
	"net/netip"
	"testing"
)

func FuzzTunnelPolicyBinaryRoundTripAndEval(f *testing.F) {
	allowAll := DefaultAllowAllPolicy(1).EncodeBinary()
	scopedAllow, err := CompilePolicy(SitePolicy{
		PolicyEpoch: 7,
		Mode:        PolicyModeAllowlist,
		Rules: []PolicyRule{
			{Action: "allow", Type: "cidr", Value: "10.0.0.0/8", Ports: "80,443,8000-8080"},
			{Action: "allow", Type: "cidr", Value: "2001:db8::/32", Ports: "443"},
			{Action: "allow", Type: "domain", Value: "*.corp.internal", Ports: "443,8443"},
			{Action: "deny", Type: "ip", Value: "10.0.0.99"},
		},
	})
	if err != nil {
		f.Fatalf("seed scopedAllow: %v", err)
	}
	denyList, err := CompilePolicy(SitePolicy{
		PolicyEpoch: 12,
		Mode:        PolicyModeDenylist,
		Rules: []PolicyRule{
			{Action: "deny", Type: "cidr", Value: "169.254.0.0/16"},
			{Action: "deny", Type: "ip", Value: "::1"},
			{Action: "deny", Type: "port", Value: "22,3389"},
			{Action: "deny", Type: "domain", Value: "metadata.google.internal"},
		},
	})
	if err != nil {
		f.Fatalf("seed denyList: %v", err)
	}

	f.Add(allowAll, uint8(0), uint16(1), "api.corp.internal", []byte{10, 1, 2, 3}, uint16(443))
	f.Add(scopedAllow.EncodeBinary(), uint8(1), uint16(7), "db.corp.internal", []byte{10, 0, 0, 99}, uint16(443))
	f.Add(denyList.EncodeBinary(), uint8(2), uint16(12), "metadata.google.internal", []byte{169, 254, 169, 254}, uint16(80))
	f.Add([]byte{0, 1, 0, 0, 0, 0, 0, 0}, uint8(3), uint16(0), "::ffff:10.0.0.1", make([]byte, 16), uint16(22))

	modes := []string{PolicyModeAllowAll, PolicyModeAllowlist, PolicyModeDenylist}

	f.Fuzz(func(t *testing.T, raw []byte, modeSel uint8, epoch uint16, targetHost string, ipBytes []byte, targetPort uint16) {
		probeAddr := fuzzAddrFromBytes(ipBytes)

		// 1. Untrusted binary wire decode panic-freedom + re-encode idempotence.
		if decoded, err := DecodeBinaryPolicy(raw); err == nil {
			reencoded := decoded.EncodeBinary()
			decoded2, err2 := DecodeBinaryPolicy(reencoded)
			if err2 != nil {
				t.Fatalf("DecodeBinaryPolicy(EncodeBinary(DecodeBinaryPolicy(raw))) failed: %v", err2)
			}
			if !bytes.Equal(reencoded, decoded2.EncodeBinary()) {
				t.Fatalf("Decoded policy binary re-encoding is non-canonical")
			}
			assertPolicyEvalParity(t, decoded, decoded2, targetHost, probeAddr, targetPort)
		}

		// 2. Synthesize structured SitePolicy from fuzz inputs and verify CompilePolicy <-> DecodeBinaryPolicy equivalence.
		sp := synthesizeFuzzSitePolicy(raw, modes[int(modeSel)%len(modes)], epoch, targetHost)
		cp, err := CompilePolicy(sp)
		if err != nil {
			return
		}

		wire := cp.EncodeBinary()
		if !bytes.Equal(wire, cp.BinaryPayload) {
			t.Fatalf("CompiledPolicy.BinaryPayload differs from EncodeBinary()")
		}
		roundTripped, err := DecodeBinaryPolicy(wire)
		if err != nil {
			t.Fatalf("DecodeBinaryPolicy failed on valid CompiledPolicy wire (%x): %v", wire, err)
		}
		if roundTripped.Epoch != cp.Epoch || roundTripped.Flags != cp.Flags {
			t.Fatalf("epoch/flags mismatch: got (%d, 0x%02x), want (%d, 0x%02x)", roundTripped.Epoch, roundTripped.Flags, cp.Epoch, cp.Flags)
		}
		if !bytes.Equal(wire, roundTripped.EncodeBinary()) {
			t.Fatalf("EncodeBinary mismatch after DecodeBinaryPolicy")
		}

		// Evaluate equivalence across fuzzed and boundary targets (IPv4, IPv6, IPv4-mapped IPv6, wildcard/exact domains).
		assertPolicyEvalParity(t, cp, roundTripped, targetHost, probeAddr, targetPort)
		for _, fixed := range []struct {
			host string
			addr netip.Addr
			port uint16
		}{
			{"10.1.2.3", netip.AddrFrom4([4]byte{10, 1, 2, 3}), 443},
			{"api.corp.internal", netip.AddrFrom4([4]byte{192, 168, 1, 10}), 80},
			{"", netip.MustParseAddr("::ffff:10.1.2.3"), targetPort},
			{"sub.example.org", netip.MustParseAddr("2001:db8::1"), 8443},
		} {
			assertPolicyEvalParity(t, cp, roundTripped, fixed.host, fixed.addr, fixed.port)
		}
	})
}

func assertPolicyEvalParity(t *testing.T, a, b *CompiledPolicy, host string, addr netip.Addr, port uint16) {
	t.Helper()
	errA := a.CheckHostPort(host, port)
	errB := b.CheckHostPort(host, port)
	if (errA == nil) != (errB == nil) {
		t.Fatalf("CheckHostPort(%q, %d) mismatch: compiled=%v vs decoded=%v", host, port, errA, errB)
	}
	if addr.IsValid() {
		ipErrA := a.CheckIPPort(addr, port)
		ipErrB := b.CheckIPPort(addr, port)
		if (ipErrA == nil) != (ipErrB == nil) {
			t.Fatalf("CheckIPPort(%s, %d) mismatch: compiled=%v vs decoded=%v", addr, port, ipErrA, ipErrB)
		}
		hipErrA := a.CheckHostIPPort(host, addr, port)
		hipErrB := b.CheckHostIPPort(host, addr, port)
		if (hipErrA == nil) != (hipErrB == nil) {
			t.Fatalf("CheckHostIPPort(%q, %s, %d) mismatch: compiled=%v vs decoded=%v", host, addr, port, hipErrA, hipErrB)
		}
	}
}

func fuzzAddrFromBytes(b []byte) netip.Addr {
	switch {
	case len(b) >= 16:
		var a16 [16]byte
		copy(a16[:], b[:16])
		return netip.AddrFrom16(a16)
	case len(b) >= 4:
		var a4 [4]byte
		copy(a4[:], b[:4])
		return netip.AddrFrom4(a4)
	default:
		return netip.AddrFrom4([4]byte{127, 0, 0, 1})
	}
}

func synthesizeFuzzSitePolicy(raw []byte, mode string, epoch uint16, hostHint string) SitePolicy {
	sp := SitePolicy{
		SiteID:      "fuzz-site",
		PolicyEpoch: epoch,
		Mode:        mode,
	}
	maxRules := min(len(raw)/6, 6)
	for i := range maxRules {
		chunk := raw[i*6 : (i+1)*6]
		action := "allow"
		if chunk[0]&1 == 1 {
			action = "deny"
		}
		var ports string
		if chunk[0]&2 != 0 {
			p1 := int(chunk[4]) + 1
			p2 := p1 + int(chunk[5]%32)
			ports = fmt.Sprintf("%d-%d", p1, p2)
		}
		var rule PolicyRule
		switch chunk[1] % 5 {
		case 0:
			rule = PolicyRule{
				Action: action,
				Type:   "ip",
				Value:  fmt.Sprintf("%d.%d.%d.%d", chunk[2], chunk[3], chunk[4], chunk[5]),
				Ports:  ports,
			}
		case 1:
			rule = PolicyRule{
				Action: action,
				Type:   "cidr",
				Value:  fmt.Sprintf("%d.%d.0.0/%d", chunk[2], chunk[3], chunk[4]%33),
				Ports:  ports,
			}
		case 2:
			rule = PolicyRule{
				Action: action,
				Type:   "cidr",
				Value:  fmt.Sprintf("2001:db8:%02x%02x::/%d", chunk[2], chunk[3], chunk[4]%129),
				Ports:  ports,
			}
		case 3:
			p := int(uint16(chunk[2])<<8|uint16(chunk[3]))%65535 + 1
			rule = PolicyRule{
				Action: action,
				Type:   "port",
				Value:  fmt.Sprintf("%d", p),
			}
		default:
			dom := "api.corp.internal"
			if chunk[2]&1 == 1 {
				dom = "*.corp.internal"
			} else if hostHint != "" && len(hostHint) <= 64 {
				dom = hostHint
			}
			rule = PolicyRule{
				Action: action,
				Type:   "domain",
				Value:  dom,
				Ports:  ports,
			}
		}
		sp.Rules = append(sp.Rules, rule)
	}
	return sp
}
