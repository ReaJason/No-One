package app

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"noone/internal/comm/tunnel"
	"noone/internal/dotnetgen"
	"noone/internal/httpdownload"
	"noone/internal/javagen"
	"noone/internal/linuxaudit"
	"noone/internal/store"
)

type blankCodedError struct{}

func (blankCodedError) Error() string     { return "blank coded error" }
func (blankCodedError) ErrorCode() string { return "   " }

func TestErrorCodeOf(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want string
	}{
		{
			name: "nil error",
			err:  nil,
			want: "ok",
		},
		{
			name: "context canceled",
			err:  context.Canceled,
			want: "canceled",
		},
		{
			name: "wrapped context deadline exceeded",
			err:  fmt.Errorf("rpc failed: %w", context.DeadlineExceeded),
			want: "timeout",
		},
		{
			name: "httpdownload error",
			err:  &httpdownload.Error{Code: httpdownload.CodeNetworkError, Message: "dial failed"},
			want: httpdownload.CodeNetworkError,
		},
		{
			name: "wrapped httpdownload error",
			err:  fmt.Errorf("download: %w", &httpdownload.Error{Code: httpdownload.CodeChecksumMismatch, Message: "mismatch"}),
			want: httpdownload.CodeChecksumMismatch,
		},
		{
			name: "dotnetgen error",
			err:  &dotnetgen.Error{Code: "unsupported_component", Message: "bad component"},
			want: "unsupported_component",
		},
		{
			name: "wrapped dotnetgen error",
			err:  fmt.Errorf("generate: %w", &dotnetgen.Error{Code: "invalid_dotnet_options", Message: "bad options"}),
			want: "invalid_dotnet_options",
		},
		{
			name: "linuxaudit error",
			err:  &linuxaudit.Error{Code: "unsupported_os", Message: "requires linux"},
			want: "unsupported_os",
		},
		{
			name: "javagen integrity sentinel",
			err:  javagen.ErrIntegrity,
			want: "javagen_integrity_error",
		},
		{
			name: "wrapped javagen integrity sentinel",
			err:  fmt.Errorf("verify jar: %w", javagen.ErrIntegrity),
			want: "javagen_integrity_error",
		},
		{
			name: "tunnel hop upgrade required error",
			err:  &TunnelHopUpgradeRequiredError{SiteIDs: []string{"site_1"}, SiteNames: []string{"Hop 1"}},
			want: "tunnel_hop_upgrade_required",
		},
		{
			name: "wrapped tunnel hop upgrade required error",
			err:  fmt.Errorf("connect: %w", &TunnelHopUpgradeRequiredError{SiteIDs: []string{"site_1"}}),
			want: "tunnel_hop_upgrade_required",
		},
		{
			name: "tunnel error with empty code falls back via ErrorCode",
			err:  &tunnel.Error{Message: "broken tunnel"},
			want: "tunnel_error",
		},
		{
			name: "site in use as proxy error",
			err:  &store.SiteInUseAsProxyError{SiteID: "site_1", ReferencingSites: []store.SiteRef{{ID: "site_2", Name: "Site 2"}}},
			want: "site_in_use_as_proxy",
		},
		{
			name: "blank ErrorCode falls back to error",
			err:  blankCodedError{},
			want: "error",
		},
		{
			name: "unknown plain error",
			err:  errors.New("unexpected failure"),
			want: "error",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := errorCodeOf(tc.err); got != tc.want {
				t.Fatalf("errorCodeOf(%v) = %q, want %q", tc.err, got, tc.want)
			}
		})
	}
}
