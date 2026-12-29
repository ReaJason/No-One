package portscan

import (
	"errors"
	"net/netip"
	"testing"
)

func TestExpandCIDRIPv4AndIPv6(t *testing.T) {
	cases := []struct {
		name        string
		raw         string
		network     string
		hostCount   int
		firstHost   string
		lastHost    string
		wantErrCode string
	}{
		{name: "slash30 excludes network and broadcast", raw: "192.168.1.0/30", network: "192.168.1.0/30", hostCount: 2, firstHost: "192.168.1.1", lastHost: "192.168.1.2"},
		{name: "slash31 keeps both endpoints", raw: "192.168.1.4/31", network: "192.168.1.4/31", hostCount: 2, firstHost: "192.168.1.4", lastHost: "192.168.1.5"},
		{name: "slash32 keeps single host", raw: "192.168.1.7/32", network: "192.168.1.7/32", hostCount: 1, firstHost: "192.168.1.7", lastHost: "192.168.1.7"},
		{name: "slash24 maximum IPv4 hosts", raw: "10.0.0.0/24", network: "10.0.0.0/24", hostCount: 254, firstHost: "10.0.0.1", lastHost: "10.0.0.254"},
		{name: "unmasked input normalized", raw: "172.16.5.9/30", network: "172.16.5.8/30", hostCount: 2, firstHost: "172.16.5.9", lastHost: "172.16.5.10"},
		{name: "slash23 exceeds IPv4 limit", raw: "10.0.0.0/23", wantErrCode: "cidr_too_large"},
		{name: "missing prefix", raw: "192.168.1.10", wantErrCode: "invalid_cidr"},
		{name: "empty", raw: "   ", wantErrCode: "invalid_cidr"},
		{name: "invalid IPv4", raw: "300.1.1.0/24", wantErrCode: "invalid_cidr"},
		{name: "invalid mask", raw: "10.0.0.0/33", wantErrCode: "invalid_cidr"},
		{name: "negative mask", raw: "10.0.0.0/-1", wantErrCode: "invalid_cidr"},
		{name: "IPv6 slash120 full boundary", raw: "2001:db8::/120", network: "2001:db8::/120", hostCount: 256, firstHost: "2001:db8::", lastHost: "2001:db8::ff"},
		{name: "IPv6 slash121 half", raw: "2001:db8::/121", network: "2001:db8::/121", hostCount: 128, firstHost: "2001:db8::", lastHost: "2001:db8::7f"},
		{name: "IPv6 slash119 exceeds total limit", raw: "2001:db8::/119", wantErrCode: "cidr_too_large"},
		{name: "IPv6 slash117 exceeds host-bit limit", raw: "2001:db8::/117", wantErrCode: "cidr_too_large"},
		{name: "IPv6 unspecified slash120", raw: "::/120", network: "::/120", hostCount: 256, firstHost: "::", lastHost: "::ff"},
		{name: "IPv6 invalid mask", raw: "::/129", wantErrCode: "invalid_cidr"},
		{name: "IPv6 single host", raw: "2001:db8::dead:beef/128", network: "2001:db8::dead:beef/128", hostCount: 1, firstHost: "2001:db8::dead:beef", lastHost: "2001:db8::dead:beef"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			network, hosts, err := ExpandCIDR(tc.raw)
			if tc.wantErrCode != "" {
				if pErr, ok := errors.AsType[*Error](err); !ok || pErr.Code != tc.wantErrCode {
					t.Fatalf("ExpandCIDR(%q) err=%v, want code %q", tc.raw, err, tc.wantErrCode)
				}
				return
			}
			if err != nil {
				t.Fatalf("ExpandCIDR(%q): %v", tc.raw, err)
			}
			if network != tc.network {
				t.Fatalf("network = %q, want %q", network, tc.network)
			}
			if len(hosts) != tc.hostCount {
				t.Fatalf("host count = %d, want %d", len(hosts), tc.hostCount)
			}
			if hosts[0] != tc.firstHost || hosts[len(hosts)-1] != tc.lastHost {
				t.Fatalf("hosts endpoints = [%q..%q], want [%q..%q]", hosts[0], hosts[len(hosts)-1], tc.firstHost, tc.lastHost)
			}
			for i := 1; i < len(hosts); i++ {
				prev, prevErr := netip.ParseAddr(hosts[i-1])
				cur, curErr := netip.ParseAddr(hosts[i])
				if prevErr != nil || curErr != nil || prev.Compare(cur) >= 0 {
					t.Fatalf("hosts not strictly ordered at %d: %q then %q", i, hosts[i-1], hosts[i])
				}
			}
		})
	}
}
