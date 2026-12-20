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

	hashCases := []struct {
		name      string
		site      Site
		wantDrift bool
		wantPend  bool
		wantConf  bool
	}{
		{
			name:      "empty_hashes",
			site:      Site{},
			wantDrift: false,
			wantPend:  false,
			wantConf:  false,
		},
		{
			name:      "fresh_site_unconfirmed_not_drifted",
			site:      Site{TrafficProfileHash: "aaaa"},
			wantDrift: false,
			wantPend:  false,
			wantConf:  false,
		},
		{
			name:      "pending_script_does_not_mark_online_drift",
			site:      Site{TrafficProfileHash: "aaaa", PendingTrafficHash: "  bbbb  "},
			wantDrift: false,
			wantPend:  true,
			wantConf:  false,
		},
		{
			name:      "confirmed_match_case_and_space_insensitive",
			site:      Site{TrafficProfileHash: " AaBb ", DeployedTrafficHash: "aabb"},
			wantDrift: false,
			wantPend:  false,
			wantConf:  true,
		},
		{
			name:      "confirmed_mismatch_reports_drift",
			site:      Site{TrafficProfileHash: "aaaa", DeployedTrafficHash: "bbbb", PendingTrafficHash: "aaaa"},
			wantDrift: true,
			wantPend:  true,
			wantConf:  true,
		},
		{
			name:      "blank_pending_and_deployed_treated_empty",
			site:      Site{TrafficProfileHash: "aaaa", PendingTrafficHash: "   ", DeployedTrafficHash: "   "},
			wantDrift: false,
			wantPend:  false,
			wantConf:  false,
		},
	}
	for _, tc := range hashCases {
		t.Run("hash_"+tc.name, func(t *testing.T) {
			if got := tc.site.HasTrafficContractDrift(); got != tc.wantDrift {
				t.Errorf("HasTrafficContractDrift() = %v, want %v", got, tc.wantDrift)
			}
			if got := tc.site.HasPendingScript(); got != tc.wantPend {
				t.Errorf("HasPendingScript() = %v, want %v", got, tc.wantPend)
			}
			if got := tc.site.IsDeploymentConfirmed(); got != tc.wantConf {
				t.Errorf("IsDeploymentConfirmed() = %v, want %v", got, tc.wantConf)
			}
		})
	}
}
