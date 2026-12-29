package app

import (
	"context"
	"errors"
	"net/netip"
	"testing"

	"noone/internal/tunnelproxy"
)

func TestIsLoopbackTargetHost(t *testing.T) {
	tests := []struct {
		host string
		want bool
	}{
		{host: "localhost", want: true},
		{host: "LOCALHOST.", want: true},
		{host: "api.localhost", want: true},
		{host: "127.0.0.1", want: true},
		{host: "127.0.0.2", want: true},
		{host: "::1", want: true},
		{host: "[::1]", want: true},
		{host: "0.0.0.0", want: true},
		{host: "::", want: true},
		{host: "[::]", want: true},
		{host: "::ffff:0.0.0.0", want: true},
		{host: "::ffff:127.0.0.1", want: true},
		{host: "10.0.0.5", want: false},
		{host: "::ffff:10.0.0.5", want: false},
		{host: "2001:db8::1", want: false},
		{host: "example.internal", want: false},
	}

	for _, tc := range tests {
		if got := isLoopbackTargetHost(tc.host); got != tc.want {
			t.Errorf("isLoopbackTargetHost(%q) = %v, want %v", tc.host, got, tc.want)
		}
	}
}

func TestValidateReverseTunnelLocalTargetHostnameResolution(t *testing.T) {
	svc := &Service{}
	svc.RegisterProtectedControlPlanePort(19876)
	defer svc.UnregisterProtectedControlPlanePort(19876)

	origLookup := reverseTunnelLookupNetIP
	t.Cleanup(func() {
		reverseTunnelLookupNetIP = origLookup
	})

	lookupCalls := 0
	stubResults := map[string][]netip.Addr{
		"alias-v4-loopback":     {netip.MustParseAddr("127.0.0.1")},
		"alias-v6-loopback":     {netip.MustParseAddr("::1")},
		"alias-v4-unspecified":  {netip.MustParseAddr("0.0.0.0")},
		"alias-v6-unspecified":  {netip.MustParseAddr("::")},
		"alias-mapped-unspec":   {netip.MustParseAddr("::ffff:0.0.0.0")},
		"alias-mapped-loopback": {netip.MustParseAddr("::ffff:127.0.0.1")},
		"alias-mixed":           {netip.MustParseAddr("10.0.0.5"), netip.MustParseAddr("127.0.0.1")},
		"alias-remote":          {netip.MustParseAddr("10.0.0.5")},
	}
	reverseTunnelLookupNetIP = func(_ context.Context, _, host string) ([]netip.Addr, error) {
		lookupCalls++
		if addrs, ok := stubResults[host]; ok {
			return addrs, nil
		}
		return nil, errors.New("no such host")
	}

	ctx := context.Background()

	// Hostnames resolving to any loopback or unspecified IP must be rejected on protected ports.
	for _, host := range []string{
		"alias-v4-loopback",
		"alias-v6-loopback",
		"alias-v4-unspecified",
		"alias-v6-unspecified",
		"alias-mapped-unspec",
		"alias-mapped-loopback",
		"alias-mixed",
	} {
		err := svc.validateReverseTunnelLocalTarget(ctx, host, 19876)
		if !errors.Is(err, tunnelproxy.ErrInvalidConfig) {
			t.Fatalf("validateReverseTunnelLocalTarget(%q, 19876) = %v, want ErrInvalidConfig", host, err)
		}
	}

	// Hostnames resolving only to non-local IPs or failing lookup are allowed at config time
	// (dial-time Control remains authoritative against DNS rebinding).
	for _, host := range []string{"alias-remote", "unreachable.invalid"} {
		if err := svc.validateReverseTunnelLocalTarget(ctx, host, 19876); err != nil {
			t.Fatalf("validateReverseTunnelLocalTarget(%q, 19876) unexpected error: %v", host, err)
		}
	}

	// Non-protected ports and non-local IP literals must not trigger DNS resolution.
	callsBefore := lookupCalls
	if err := svc.validateReverseTunnelLocalTarget(ctx, "alias-v4-loopback", 19999); err != nil {
		t.Fatalf("non-protected port unexpected error: %v", err)
	}
	if err := svc.validateReverseTunnelLocalTarget(ctx, "10.0.0.5", 19876); err != nil {
		t.Fatalf("non-local IP literal unexpected error: %v", err)
	}
	if lookupCalls != callsBefore {
		t.Fatalf("expected no DNS lookup for non-protected port or IP literal, got %d extra calls", lookupCalls-callsBefore)
	}
}
