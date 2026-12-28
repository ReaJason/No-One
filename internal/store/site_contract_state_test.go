package store

import "testing"

func TestSiteDerivedStatusAndContractHashHelpers(t *testing.T) {
	now := "2026-12-20T00:00:00Z"

	statusCases := []struct {
		name string
		site Site
		want string
	}{
		{
			name: "archived_takes_precedence",
			site: Site{ArchivedAt: &now, CredentialBound: false, LastError: "boom", LastConnectedAt: &now},
			want: SiteStatusArchived,
		},
		{
			name: "credential_unbound_before_offline",
			site: Site{CredentialBound: false, LastError: "boom", LastConnectedAt: &now},
			want: SiteStatusCredentialUnbound,
		},
		{
			name: "offline_before_connected",
			site: Site{CredentialBound: true, LastError: "timeout", LastConnectedAt: &now},
			want: SiteStatusOffline,
		},
		{
			name: "connected_when_bound_no_error",
			site: Site{CredentialBound: true, LastConnectedAt: &now},
			want: SiteStatusConnected,
		},
		{
			name: "pending_deploy_default",
			site: Site{CredentialBound: true},
			want: SiteStatusPendingDeploy,
		},
	}
	for _, tc := range statusCases {
		t.Run("status_"+tc.name, func(t *testing.T) {
			if got := tc.site.DerivedStatus(); got != tc.want {
				t.Fatalf("DerivedStatus() = %q, want %q", got, tc.want)
			}
		})
	}
}
