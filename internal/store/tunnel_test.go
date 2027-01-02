package store

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func createTestSite(t *testing.T, s *Store, id, name, runtimeName, proxyURL, proxySiteID string) {
	t.Helper()
	err := s.CreateSite(context.Background(), Site{
		ID:            id,
		Name:          name,
		Runtime:       runtimeName,
		Endpoint:      "http://127.0.0.1:8080/" + id,
		ProxyURL:      proxyURL,
		ProxySiteID:   proxySiteID,
		PSKHex:        strings.Repeat("ab", 32),
		CredentialRef: "ref-" + id,
		CreatedAt:     "2026-01-01T00:00:00Z",
	})
	if err != nil {
		t.Fatalf("CreateSite(%s): %v", id, err)
	}
}

func TestSiteProxySiteIDConflictAndProxyMode(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "site-proxy.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	createTestSite(t, s, "hop-a", "Hop A", "java", "", "")
	createTestSite(t, s, "ext-b", "External B", "php", "socks5://user:pass@127.0.0.1:1080", "")
	createTestSite(t, s, "leaf-c", "Leaf C", "dotnet", "", "hop-a")

	gotA, err := s.GetSite(ctx, "hop-a")
	if err != nil || gotA.ProxyMode() != SiteProxyModeDirect || gotA.ProxySiteID != "" {
		t.Fatalf("hop-a = %+v err=%v, want direct", gotA, err)
	}
	gotB, err := s.GetSite(ctx, "ext-b")
	if err != nil || gotB.ProxyMode() != SiteProxyModeExternalProxy || gotB.ProxySiteID != "" {
		t.Fatalf("ext-b = %+v err=%v, want external_proxy", gotB, err)
	}
	gotC, err := s.GetSite(ctx, "leaf-c")
	if err != nil || gotC.ProxyMode() != SiteProxyModeSiteProxy || gotC.ProxySiteID != "hop-a" {
		t.Fatalf("leaf-c = %+v err=%v, want site_proxy -> hop-a", gotC, err)
	}

	// Mutual exclusivity on CreateSite.
	if err := s.CreateSite(ctx, Site{
		ID:            "conflict-1",
		Name:          "Conflict",
		Runtime:       "php",
		ProxyURL:      "http://127.0.0.1:8080",
		ProxySiteID:   "hop-a",
		CredentialRef: "ref-conflict",
		CreatedAt:     "2026-01-01T00:00:00Z",
	}); !errors.Is(err, ErrProxyConflict) {
		t.Fatalf("CreateSite with both proxy_url and proxy_site_id = %v, want ErrProxyConflict", err)
	}

	// Self-reference rejection on CreateSite.
	if err := s.CreateSite(ctx, Site{
		ID:            "self-loop",
		Name:          "Self Loop",
		Runtime:       "java",
		ProxySiteID:   "self-loop",
		CredentialRef: "ref-self",
		CreatedAt:     "2026-01-01T00:00:00Z",
	}); !errors.Is(err, ErrProxyConflict) {
		t.Fatalf("CreateSite self-reference = %v, want ErrProxyConflict", err)
	}

	// Non-existent proxy_site_id rejected by FK.
	if err := s.CreateSite(ctx, Site{
		ID:            "dangling-ref",
		Name:          "Dangling",
		Runtime:       "php",
		ProxySiteID:   "does-not-exist",
		CredentialRef: "ref-dangling",
		CreatedAt:     "2026-01-01T00:00:00Z",
	}); err == nil {
		t.Fatal("expected FK error for non-existent proxy_site_id")
	}

	// Mutual exclusivity on UpdateSiteConfig & UpdateSiteFromImport.
	gotC.ProxyURL = "http://127.0.0.1:8080"
	if err := s.UpdateSiteConfig(ctx, *gotC); !errors.Is(err, ErrProxyConflict) {
		t.Fatalf("UpdateSiteConfig conflict = %v, want ErrProxyConflict", err)
	}
	if err := s.UpdateSiteFromImport(ctx, *gotC, false); !errors.Is(err, ErrProxyConflict) {
		t.Fatalf("UpdateSiteFromImport conflict = %v, want ErrProxyConflict", err)
	}

	// Clearing proxy_site_id and switching to external proxy works via UpdateSiteConfig.
	gotC.ProxySiteID = ""
	if err := s.UpdateSiteConfig(ctx, *gotC); err != nil {
		t.Fatalf("UpdateSiteConfig switch to external proxy: %v", err)
	}
	reloaded, err := s.GetSite(ctx, "leaf-c")
	if err != nil || reloaded.ProxySiteID != "" || reloaded.ProxyMode() != SiteProxyModeExternalProxy {
		t.Fatalf("reloaded leaf-c = %+v err=%v", reloaded, err)
	}

	// Re-bind proxy_site_id and then clear via UpdateSiteFromImport.
	reloaded.ProxyURL = ""
	reloaded.ProxySiteID = "hop-a"
	if err := s.UpdateSiteConfig(ctx, *reloaded); err != nil {
		t.Fatalf("UpdateSiteConfig re-bind site proxy: %v", err)
	}
	reloaded.ProxySiteID = ""
	if err := s.UpdateSiteFromImport(ctx, *reloaded, true); err != nil {
		t.Fatalf("UpdateSiteFromImport clear site proxy: %v", err)
	}
	cleared, err := s.GetSite(ctx, "leaf-c")
	if err != nil || cleared.ProxySiteID != "" || cleared.ProxyMode() != SiteProxyModeDirect {
		t.Fatalf("cleared leaf-c = %+v err=%v", cleared, err)
	}
}

func TestDeleteSiteReferenceProtection(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "delete-protect.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	createTestSite(t, s, "hop-main", "Primary Hop", "java", "", "")
	createTestSite(t, s, "down-1", "Downstream One", "php", "", "hop-main")
	createTestSite(t, s, "down-2", "Downstream Two", "asp", "", "hop-main")

	if _, err := s.UpsertSiteTunnelPolicy(ctx, SiteTunnelPolicy{
		SiteID:               "hop-main",
		PolicyMode:           TunnelPolicyModeAllowlist,
		RulesJSON:            `[{"cidr":"10.0.0.0/8"}]`,
		MaxConcurrentStreams: 64,
		MaxStreamsPerClient:  16,
	}); err != nil {
		t.Fatalf("UpsertSiteTunnelPolicy: %v", err)
	}

	if _, err := s.CreateTunnelProxy(ctx, TunnelProxy{
		ID:                   "tp-1",
		Name:                 "Local SOCKS",
		OutletSiteID:         "hop-main",
		ListenHost:           "127.0.0.1",
		ListenPort:           10808,
		AutoStart:            false,
		ConnectTimeoutMS:     15000,
		IdleTimeoutMS:        300000,
		MaxConcurrentStreams: 64,
	}); err != nil {
		t.Fatalf("CreateTunnelProxy: %v", err)
	}

	// Both referencing sites and referencing tunnel proxies present.
	err = s.DeleteSite(ctx, "hop-main")
	if !errors.Is(err, ErrSiteInUseAsProxy) {
		t.Fatalf("DeleteSite error = %v, want ErrSiteInUseAsProxy", err)
	}
	inUse, ok := errors.AsType[*SiteInUseAsProxyError](err)
	if !ok {
		t.Fatalf("expected *SiteInUseAsProxyError, got %T", err)
	}
	if inUse.SiteID != "hop-main" || len(inUse.ReferencingSites) != 2 || len(inUse.ReferencingProxies) != 1 {
		t.Fatalf("unexpected SiteInUseAsProxyError: %+v", inUse)
	}
	if inUse.ReferencingSites[0].ID != "down-1" || inUse.ReferencingSites[0].Name != "Downstream One" ||
		inUse.ReferencingSites[1].ID != "down-2" || inUse.ReferencingSites[1].Name != "Downstream Two" {
		t.Fatalf("unexpected ReferencingSites: %+v", inUse.ReferencingSites)
	}
	if inUse.ReferencingProxies[0].ID != "tp-1" || inUse.ReferencingProxies[0].Name != "Local SOCKS" {
		t.Fatalf("unexpected ReferencingProxies: %+v", inUse.ReferencingProxies)
	}

	// Remove downstream sites; DeleteSite must still block because of tunnel proxy reference.
	if err := s.DeleteSite(ctx, "down-1"); err != nil {
		t.Fatalf("DeleteSite(down-1): %v", err)
	}
	if err := s.DeleteSite(ctx, "down-2"); err != nil {
		t.Fatalf("DeleteSite(down-2): %v", err)
	}
	err = s.DeleteSite(ctx, "hop-main")
	if !errors.Is(err, ErrSiteInUseAsProxy) {
		t.Fatalf("DeleteSite with remaining tunnel proxy = %v, want ErrSiteInUseAsProxy", err)
	}
	inUse, _ = errors.AsType[*SiteInUseAsProxyError](err)
	if len(inUse.ReferencingSites) != 0 || len(inUse.ReferencingProxies) != 1 {
		t.Fatalf("expected 0 sites and 1 proxy, got %+v", inUse)
	}

	// Remove tunnel proxy; now DeleteSite succeeds and cascades site_tunnel_policies.
	if err := s.DeleteTunnelProxy(ctx, "tp-1"); err != nil {
		t.Fatalf("DeleteTunnelProxy: %v", err)
	}
	if err := s.DeleteSite(ctx, "hop-main"); err != nil {
		t.Fatalf("DeleteSite(hop-main) after removing references: %v", err)
	}
	if _, err := s.GetSiteTunnelPolicy(ctx, "hop-main"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected site_tunnel_policies row cascaded on site delete, got err=%v", err)
	}
	if err := s.DeleteSite(ctx, "hop-main"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("DeleteSite missing = %v, want ErrNotFound", err)
	}
}

func TestTunnelSettingsCRUDAndValidation(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "tunnel-settings.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	got, err := s.GetTunnelSettings(ctx)
	if err != nil {
		t.Fatalf("GetTunnelSettings initial: %v", err)
	}
	if got.DefaultConnectTimeoutMS != 15000 ||
		got.DefaultIdleTimeoutMS != 300000 ||
		got.MaxHopDepth != 4 ||
		got.GlobalMaxStreams != 512 ||
		!got.AutoUpgradeSiteProxy ||
		got.DrainTimeoutMS != 30000 ||
		got.AllowedListenHosts == nil ||
		len(got.AllowedListenHosts) != 0 {
		t.Fatalf("unexpected default tunnel settings: %+v", got)
	}

	updated, err := s.UpsertTunnelSettings(ctx, TunnelSettings{
		DefaultConnectTimeoutMS: 5000,
		DefaultIdleTimeoutMS:    60000,
		MaxHopDepth:             6,
		GlobalMaxStreams:        1024,
		AutoUpgradeSiteProxy:    false,
		DrainTimeoutMS:          15000,
		AllowedListenHosts:      []string{" 172.17.0.1 ", "127.0.0.1", "FD00::1", "172.17.0.1", "::1"},
	})
	if err != nil {
		t.Fatalf("UpsertTunnelSettings: %v", err)
	}
	if updated.UpdatedAt == "" || updated.AutoUpgradeSiteProxy {
		t.Fatalf("unexpected updated settings: %+v", updated)
	}
	wantAllowed := []string{"172.17.0.1", "fd00::1"}
	if !reflect.DeepEqual(updated.AllowedListenHosts, wantAllowed) {
		t.Fatalf("updated.AllowedListenHosts = %#v, want %#v", updated.AllowedListenHosts, wantAllowed)
	}
	reloaded, err := s.GetTunnelSettings(ctx)
	if err != nil || !reflect.DeepEqual(reloaded, updated) {
		t.Fatalf("reloaded settings = %+v err=%v, want %+v", reloaded, err, updated)
	}

	// Boundary validation cases.
	badCases := []struct {
		name string
		mod  func(*TunnelSettings)
	}{
		{"connect_timeout_low", func(c *TunnelSettings) { c.DefaultConnectTimeoutMS = 999 }},
		{"connect_timeout_high", func(c *TunnelSettings) { c.DefaultConnectTimeoutMS = 120001 }},
		{"idle_timeout_low", func(c *TunnelSettings) { c.DefaultIdleTimeoutMS = 9999 }},
		{"idle_timeout_high", func(c *TunnelSettings) { c.DefaultIdleTimeoutMS = 3600001 }},
		{"max_hop_low", func(c *TunnelSettings) { c.MaxHopDepth = 0 }},
		{"max_hop_high", func(c *TunnelSettings) { c.MaxHopDepth = 9 }},
		{"global_streams_low", func(c *TunnelSettings) { c.GlobalMaxStreams = 15 }},
		{"global_streams_high", func(c *TunnelSettings) { c.GlobalMaxStreams = 4097 }},
		{"drain_timeout_low", func(c *TunnelSettings) { c.DrainTimeoutMS = 999 }},
		{"drain_timeout_high", func(c *TunnelSettings) { c.DrainTimeoutMS = 120001 }},
	}
	for _, tc := range badCases {
		cfg := DefaultTunnelSettings()
		tc.mod(&cfg)
		if _, err := s.UpsertTunnelSettings(ctx, cfg); err == nil {
			t.Fatalf("UpsertTunnelSettings(%s) unexpectedly succeeded", tc.name)
		}
	}

	// Deleting row falls back to defaults cleanly.
	if _, err := s.db.Exec(`DELETE FROM tunnel_settings`); err != nil {
		t.Fatalf("delete tunnel_settings: %v", err)
	}
	fallback, err := s.GetTunnelSettings(ctx)
	if err != nil || fallback.DefaultConnectTimeoutMS != DefaultTunnelConnectTimeoutMS || !fallback.AutoUpgradeSiteProxy {
		t.Fatalf("fallback tunnel settings = %+v err=%v", fallback, err)
	}
}

func TestSiteTunnelPolicyCRUDValidationAndCorruptJSON(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "tunnel-policy.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	createTestSite(t, s, "site-p1", "Policy One", "java", "", "")
	createTestSite(t, s, "site-p2", "Policy Two", "nodejs", "", "")

	if _, err := s.GetSiteTunnelPolicy(ctx, "site-p1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetSiteTunnelPolicy absent = %v, want ErrNotFound", err)
	}

	p1, err := s.UpsertSiteTunnelPolicy(ctx, SiteTunnelPolicy{
		SiteID:               "site-p1",
		PolicyMode:           TunnelPolicyModeDenylist,
		RulesJSON:            `[{"cidr":"169.254.169.254/32","ports":"80"}]`,
		MaxConcurrentStreams: 64,
		MaxStreamsPerClient:  32,
	})
	if err != nil {
		t.Fatalf("UpsertSiteTunnelPolicy(site-p1): %v", err)
	}
	if p1.UpdatedAt == "" {
		t.Fatal("expected UpdatedAt populated")
	}

	// Empty rules_json normalizes to "[]".
	p2, err := s.UpsertSiteTunnelPolicy(ctx, SiteTunnelPolicy{
		SiteID:               "site-p2",
		PolicyMode:           TunnelPolicyModeAllowAll,
		RulesJSON:            "",
		MaxConcurrentStreams: 32,
		MaxStreamsPerClient:  16,
	})
	if err != nil || p2.RulesJSON != "[]" {
		t.Fatalf("UpsertSiteTunnelPolicy(site-p2) = %+v err=%v", p2, err)
	}

	list, err := s.ListSiteTunnelPolicies(ctx)
	if err != nil || len(list) != 2 || list[0].SiteID != "site-p1" || list[1].SiteID != "site-p2" {
		t.Fatalf("ListSiteTunnelPolicies = %+v err=%v", list, err)
	}

	// Update existing policy.
	p1.PolicyMode = TunnelPolicyModeAllowlist
	p1.MaxConcurrentStreams = 128
	p1.MaxStreamsPerClient = 64
	if _, err := s.UpsertSiteTunnelPolicy(ctx, *p1); err != nil {
		t.Fatalf("update site-p1 policy: %v", err)
	}
	got1, err := s.GetSiteTunnelPolicy(ctx, "site-p1")
	if err != nil || got1.PolicyMode != TunnelPolicyModeAllowlist || got1.MaxConcurrentStreams != 128 {
		t.Fatalf("GetSiteTunnelPolicy updated = %+v err=%v", got1, err)
	}

	// Validation rejections.
	invalidPolicies := []SiteTunnelPolicy{
		{SiteID: "", PolicyMode: TunnelPolicyModeAllowAll, RulesJSON: "[]", MaxConcurrentStreams: 64, MaxStreamsPerClient: 32},
		{SiteID: "site-p1", PolicyMode: "block_all", RulesJSON: "[]", MaxConcurrentStreams: 64, MaxStreamsPerClient: 32},
		{SiteID: "site-p1", PolicyMode: TunnelPolicyModeAllowAll, RulesJSON: `{"not":"array"}`, MaxConcurrentStreams: 64, MaxStreamsPerClient: 32},
		{SiteID: "site-p1", PolicyMode: TunnelPolicyModeAllowAll, RulesJSON: `null`, MaxConcurrentStreams: 64, MaxStreamsPerClient: 32},
		{SiteID: "site-p1", PolicyMode: TunnelPolicyModeAllowAll, RulesJSON: `{broken`, MaxConcurrentStreams: 64, MaxStreamsPerClient: 32},
		{SiteID: "site-p1", PolicyMode: TunnelPolicyModeAllowAll, RulesJSON: "[]", MaxConcurrentStreams: 0, MaxStreamsPerClient: 1},
		{SiteID: "site-p1", PolicyMode: TunnelPolicyModeAllowAll, RulesJSON: "[]", MaxConcurrentStreams: 16, MaxStreamsPerClient: 32},
		{SiteID: "missing-site", PolicyMode: TunnelPolicyModeAllowAll, RulesJSON: "[]", MaxConcurrentStreams: 64, MaxStreamsPerClient: 32},
	}
	for i, bad := range invalidPolicies {
		if _, err := s.UpsertSiteTunnelPolicy(ctx, bad); err == nil {
			t.Fatalf("invalid policy case %d unexpectedly succeeded: %+v", i, bad)
		}
	}

	// Corrupt rules_json in SQLite must fail closed on read.
	if _, err := s.db.Exec(`UPDATE site_tunnel_policies SET rules_json = 'null' WHERE site_id = 'site-p1'`); err != nil {
		t.Fatalf("corrupt rules_json: %v", err)
	}
	if _, err := s.GetSiteTunnelPolicy(ctx, "site-p1"); err == nil {
		t.Fatal("expected GetSiteTunnelPolicy to fail closed on corrupt rules_json")
	}
	if _, err := s.ListSiteTunnelPolicies(ctx); err == nil {
		t.Fatal("expected ListSiteTunnelPolicies to fail closed on corrupt rules_json")
	}

	// Delete policy (idempotent).
	if err := s.DeleteSiteTunnelPolicy(ctx, "site-p1"); err != nil {
		t.Fatalf("DeleteSiteTunnelPolicy: %v", err)
	}
	if err := s.DeleteSiteTunnelPolicy(ctx, "site-p1"); err != nil {
		t.Fatalf("DeleteSiteTunnelPolicy idempotent second call: %v", err)
	}
	if _, err := s.GetSiteTunnelPolicy(ctx, "site-p1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetSiteTunnelPolicy after delete = %v, want ErrNotFound", err)
	}
}

func TestTunnelProxyCRUDValidationAndForeignKeys(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "tunnel-proxies.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	createTestSite(t, s, "outlet-1", "Outlet 1", "java", "", "")
	createTestSite(t, s, "outlet-2", "Outlet 2", "dotnet", "", "")

	p1, err := s.CreateTunnelProxy(ctx, TunnelProxy{
		ID:                   "proxy-1",
		Name:                 "IPv4 Loopback",
		OutletSiteID:         "outlet-1",
		ListenHost:           "127.0.0.1",
		ListenPort:           0,
		AutoStart:            false,
		ConnectTimeoutMS:     15000,
		IdleTimeoutMS:        300000,
		MaxConcurrentStreams: 64,
		CreatedAt:            "2026-01-01T00:00:00Z",
	})
	if err != nil {
		t.Fatalf("CreateTunnelProxy(proxy-1): %v", err)
	}
	if p1.CreatedAt == "" || p1.UpdatedAt == "" {
		t.Fatalf("expected timestamps populated: %+v", p1)
	}

	p2, err := s.CreateTunnelProxy(ctx, TunnelProxy{
		ID:                   "proxy-2",
		Name:                 "IPv6 Loopback",
		OutletSiteID:         "outlet-2",
		ListenHost:           "::1",
		ListenPort:           10809,
		AutoStart:            true,
		ConnectTimeoutMS:     20000,
		IdleTimeoutMS:        600000,
		MaxConcurrentStreams: 128,
		CreatedAt:            "2026-01-01T00:01:00Z",
	})
	if err != nil {
		t.Fatalf("CreateTunnelProxy(proxy-2): %v", err)
	}

	// Duplicate ID rejected with ErrConflict.
	if _, err := s.CreateTunnelProxy(ctx, *p1); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate CreateTunnelProxy = %v, want ErrConflict", err)
	}

	got1, err := s.GetTunnelProxy(ctx, "proxy-1")
	if err != nil || *got1 != *p1 {
		t.Fatalf("GetTunnelProxy(proxy-1) = %+v err=%v, want %+v", got1, err, p1)
	}
	list, err := s.ListTunnelProxies(ctx)
	if err != nil || len(list) != 2 || list[0].ID != "proxy-1" || list[1].ID != "proxy-2" {
		t.Fatalf("ListTunnelProxies = %+v err=%v", list, err)
	}

	// Update preserves created_at and updates fields.
	p1.Name = "IPv4 Loopback Updated"
	p1.OutletSiteID = "outlet-2"
	p1.ListenPort = 18080
	p1.AutoStart = true
	p1.UpdatedAt = "2026-01-02T00:00:00Z"
	upd, err := s.UpdateTunnelProxy(ctx, *p1)
	if err != nil {
		t.Fatalf("UpdateTunnelProxy: %v", err)
	}
	if upd.CreatedAt != got1.CreatedAt || upd.Name != "IPv4 Loopback Updated" || upd.OutletSiteID != "outlet-2" || upd.ListenPort != 18080 || !upd.AutoStart {
		t.Fatalf("unexpected UpdateTunnelProxy result: %+v", upd)
	}
	if _, err := s.UpdateTunnelProxy(ctx, TunnelProxy{
		ID: "missing", Name: "Missing", OutletSiteID: "outlet-1", ListenHost: "127.0.0.1", ListenPort: 1080,
		ConnectTimeoutMS: 15000, IdleTimeoutMS: 300000, MaxConcurrentStreams: 64,
	}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("UpdateTunnelProxy(missing) = %v, want ErrNotFound", err)
	}

	// Strict loopback listen_host & bounds validation.
	for _, badHost := range []string{"", "localhost", "0.0.0.0", "::", "192.168.1.10", "127.0.0.2", "example.com"} {
		if _, err := s.CreateTunnelProxy(ctx, TunnelProxy{
			ID: "bad-host", Name: "Bad", OutletSiteID: "outlet-1", ListenHost: badHost, ListenPort: 1080,
			ConnectTimeoutMS: 15000, IdleTimeoutMS: 300000, MaxConcurrentStreams: 64,
		}); err == nil {
			t.Fatalf("CreateTunnelProxy accepted disallowed listen_host %q", badHost)
		}
	}
	badProxies := []TunnelProxy{
		{ID: "", Name: "NoID", OutletSiteID: "outlet-1", ListenHost: "127.0.0.1", ListenPort: 1080, ConnectTimeoutMS: 15000, IdleTimeoutMS: 300000, MaxConcurrentStreams: 64},
		{ID: "p-bad-name", Name: "", OutletSiteID: "outlet-1", ListenHost: "127.0.0.1", ListenPort: 1080, ConnectTimeoutMS: 15000, IdleTimeoutMS: 300000, MaxConcurrentStreams: 64},
		{ID: "p-bad-port-neg", Name: "BadPort", OutletSiteID: "outlet-1", ListenHost: "127.0.0.1", ListenPort: -1, ConnectTimeoutMS: 15000, IdleTimeoutMS: 300000, MaxConcurrentStreams: 64},
		{ID: "p-bad-port-hi", Name: "BadPort", OutletSiteID: "outlet-1", ListenHost: "127.0.0.1", ListenPort: 65536, ConnectTimeoutMS: 15000, IdleTimeoutMS: 300000, MaxConcurrentStreams: 64},
		{ID: "p-bad-ct", Name: "BadCT", OutletSiteID: "outlet-1", ListenHost: "127.0.0.1", ListenPort: 1080, ConnectTimeoutMS: 500, IdleTimeoutMS: 300000, MaxConcurrentStreams: 64},
		{ID: "p-bad-it", Name: "BadIT", OutletSiteID: "outlet-1", ListenHost: "127.0.0.1", ListenPort: 1080, ConnectTimeoutMS: 15000, IdleTimeoutMS: 1000, MaxConcurrentStreams: 64},
		{ID: "p-bad-ms", Name: "BadMS", OutletSiteID: "outlet-1", ListenHost: "127.0.0.1", ListenPort: 1080, ConnectTimeoutMS: 15000, IdleTimeoutMS: 300000, MaxConcurrentStreams: 0},
		{ID: "p-bad-fk", Name: "BadFK", OutletSiteID: "non-existent", ListenHost: "127.0.0.1", ListenPort: 1080, ConnectTimeoutMS: 15000, IdleTimeoutMS: 300000, MaxConcurrentStreams: 64},
	}
	for i, bp := range badProxies {
		if _, err := s.CreateTunnelProxy(ctx, bp); err == nil {
			t.Fatalf("bad proxy case %d unexpectedly succeeded: %+v", i, bp)
		}
	}

	if err := s.DeleteTunnelProxy(ctx, p2.ID); err != nil {
		t.Fatalf("DeleteTunnelProxy: %v", err)
	}
	if err := s.DeleteTunnelProxy(ctx, p2.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("DeleteTunnelProxy(missing) = %v, want ErrNotFound", err)
	}
}

func TestOpenInMemorySQLite(t *testing.T) {
	ctx := context.Background()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open(:memory:): %v", err)
	}
	defer s.Close()

	ver, err := s.UserVersion()
	if err != nil || ver != SchemaVersion {
		t.Fatalf("UserVersion = %d err=%v, want %d", ver, err, SchemaVersion)
	}
	cfg, err := s.GetTunnelSettings(ctx)
	if err != nil || cfg.MaxHopDepth != DefaultTunnelMaxHopDepth || cfg.AllowedListenHosts == nil {
		t.Fatalf("GetTunnelSettings(:memory:) = %+v err=%v", cfg, err)
	}
}

func TestNormalizeTunnelAllowedListenHosts(t *testing.T) {
	if !IsLoopbackTunnelListenHost("127.0.0.1") || !IsLoopbackTunnelListenHost("::1") {
		t.Fatal("expected 127.0.0.1 and ::1 to be recognized as loopback tunnel listen hosts")
	}
	for _, nonLoop := range []string{"", "localhost", "127.0.0.2", "0.0.0.0", "::", "172.17.0.1"} {
		if IsLoopbackTunnelListenHost(nonLoop) {
			t.Fatalf("IsLoopbackTunnelListenHost(%q) = true, want false", nonLoop)
		}
	}

	emptyNorm, err := NormalizeTunnelAllowedListenHosts(nil)
	if err != nil || emptyNorm == nil || len(emptyNorm) != 0 {
		t.Fatalf("NormalizeTunnelAllowedListenHosts(nil) = %#v err=%v, want non-nil []string{}", emptyNorm, err)
	}

	norm, err := NormalizeTunnelAllowedListenHosts([]string{
		" 172.17.0.1 ",
		"127.0.0.1",
		"::1",
		"192.168.65.254",
		"FD00:0000::1",
		"fd00::1",
		"172.17.0.1",
		"   ",
	})
	if err != nil {
		t.Fatalf("NormalizeTunnelAllowedListenHosts valid: %v", err)
	}
	want := []string{"172.17.0.1", "192.168.65.254", "fd00::1"}
	if !reflect.DeepEqual(norm, want) {
		t.Fatalf("NormalizeTunnelAllowedListenHosts = %#v, want %#v", norm, want)
	}

	badInputs := []string{
		"localhost",
		"host.docker.internal",
		"example.com",
		"172.17.0.0/16",
		"fd00::/64",
		"172.17.0.1:1080",
		"[fd00::1]:1080",
		"[fd00::1]",
		"fe80::1%en0",
		"::ffff:172.17.0.1",
		"::ffff:0.0.0.0",
		"*",
		"172.17.*.*",
		"0.0.0.0",
		"::",
		"224.0.0.1",
		"ff02::1",
		"255.255.255.255",
	}
	for _, bad := range badInputs {
		if _, err := NormalizeTunnelAllowedListenHosts([]string{bad}); err == nil {
			t.Fatalf("NormalizeTunnelAllowedListenHosts(%q) unexpectedly succeeded", bad)
		}
		settings := DefaultTunnelSettings()
		settings.AllowedListenHosts = []string{bad}
		if err := ValidateTunnelSettings(settings); err == nil {
			t.Fatalf("ValidateTunnelSettings(%q) unexpectedly succeeded", bad)
		}
	}
}

func TestTunnelProxyAuthOwnerTokenAndBridgeAllowlistStore(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "tunnel-auth-bridge.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	createTestSite(t, s, "hop-auth", "Hop Auth", "java", "", "")

	// 1. Non-loopback host rejected before being added to tunnel_settings.allowed_listen_hosts.
	if _, err := s.CreateTunnelProxy(ctx, TunnelProxy{
		ID:                   "bridge-unlisted",
		Name:                 "Unlisted Bridge",
		OutletSiteID:         "hop-auth",
		ListenHost:           "172.17.0.1",
		ListenPort:           1080,
		ConnectTimeoutMS:     15000,
		IdleTimeoutMS:        300000,
		MaxConcurrentStreams: 64,
		ProxyUsername:        "docker_user",
		ProxyPassword:        "docker_pass",
	}); err == nil {
		t.Fatal("expected non-loopback listen_host to fail when not in allowed_listen_hosts")
	}

	// 2. Configure allowed_listen_hosts in tunnel_settings.
	settings := DefaultTunnelSettings()
	settings.AllowedListenHosts = []string{"172.17.0.1", "fd00::1"}
	savedSettings, err := s.UpsertTunnelSettings(ctx, settings)
	if err != nil {
		t.Fatalf("UpsertTunnelSettings: %v", err)
	}
	if !reflect.DeepEqual(savedSettings.AllowedListenHosts, []string{"172.17.0.1", "fd00::1"}) {
		t.Fatalf("savedSettings.AllowedListenHosts = %#v", savedSettings.AllowedListenHosts)
	}

	// 3. Non-loopback host still rejected without credentials or with invalid credentials.
	maxCred := strings.Repeat("a", 255)
	tooLongCred := strings.Repeat("a", 256)
	badCredentialCases := []struct {
		name string
		host string
		user string
		pass string
	}{
		{"bridge_no_creds", "172.17.0.1", "", ""},
		{"bridge_user_only", "172.17.0.1", "alice", ""},
		{"bridge_pass_only", "172.17.0.1", "", "secret"},
		{"loopback_user_only", "127.0.0.1", "alice", ""},
		{"loopback_pass_only", "127.0.0.1", "", "secret"},
		{"colon_in_username", "172.17.0.1", "ali:ce", "secret"},
		{"nul_in_username", "172.17.0.1", "ali\x00ce", "secret"},
		{"cr_in_username", "172.17.0.1", "ali\rce", "secret"},
		{"lf_in_password", "172.17.0.1", "alice", "sec\nret"},
		{"nul_in_password", "172.17.0.1", "alice", "sec\x00ret"},
		{"username_over_255", "172.17.0.1", tooLongCred, "secret"},
		{"password_over_255", "172.17.0.1", "alice", tooLongCred},
	}
	for _, tc := range badCredentialCases {
		if _, err := s.CreateTunnelProxy(ctx, TunnelProxy{
			ID:                   "bad-" + tc.name,
			Name:                 tc.name,
			OutletSiteID:         "hop-auth",
			ListenHost:           tc.host,
			ListenPort:           1080,
			ConnectTimeoutMS:     15000,
			IdleTimeoutMS:        300000,
			MaxConcurrentStreams: 64,
			ProxyUsername:        tc.user,
			ProxyPassword:        tc.pass,
		}); err == nil {
			t.Fatalf("CreateTunnelProxy(%s) unexpectedly succeeded", tc.name)
		}
	}

	// 4. Create valid bridge IPv4, bridge IPv6 (with 255-byte creds & colon in password), and unowned admin loopback proxy.
	bridge4, err := s.CreateTunnelProxy(ctx, TunnelProxy{
		ID:                   "tp-bridge-v4",
		Name:                 "Docker Bridge v4",
		OutletSiteID:         "hop-auth",
		ListenHost:           "172.17.0.1",
		ListenPort:           10800,
		AutoStart:            true,
		ConnectTimeoutMS:     15000,
		IdleTimeoutMS:        300000,
		MaxConcurrentStreams: 64,
		ProxyUsername:        "mcp_bridge_v4",
		ProxyPassword:        "plain:pass:with:colons!@#",
		OwnerTokenID:         "tok-alpha",
		CreatedAt:            "2026-02-01T00:00:00Z",
	})
	if err != nil {
		t.Fatalf("CreateTunnelProxy(tp-bridge-v4): %v", err)
	}
	if bridge4.ProxyUsername != "mcp_bridge_v4" ||
		bridge4.ProxyPassword != "plain:pass:with:colons!@#" ||
		bridge4.OwnerTokenID != "tok-alpha" {
		t.Fatalf("unexpected plaintext fields on bridge4: %+v", bridge4)
	}

	bridge6, err := s.CreateTunnelProxy(ctx, TunnelProxy{
		ID:                   "tp-bridge-v6",
		Name:                 "ULA Bridge v6",
		OutletSiteID:         "hop-auth",
		ListenHost:           "FD00::1",
		ListenPort:           10801,
		ConnectTimeoutMS:     15000,
		IdleTimeoutMS:        300000,
		MaxConcurrentStreams: 64,
		ProxyUsername:        maxCred,
		ProxyPassword:        maxCred,
		OwnerTokenID:         "tok-alpha",
		CreatedAt:            "2026-02-01T00:01:00Z",
	})
	if err != nil {
		t.Fatalf("CreateTunnelProxy(tp-bridge-v6): %v", err)
	}
	if bridge6.ListenHost != "fd00::1" {
		t.Fatalf("expected canonicalized IPv6 listen_host fd00::1, got %q", bridge6.ListenHost)
	}

	if _, err := s.CreateTunnelProxy(ctx, TunnelProxy{
		ID:                   "tp-other-token",
		Name:                 "Other Token Loopback",
		OutletSiteID:         "hop-auth",
		ListenHost:           "127.0.0.1",
		ListenPort:           10802,
		ConnectTimeoutMS:     15000,
		IdleTimeoutMS:        300000,
		MaxConcurrentStreams: 64,
		ProxyUsername:        "loop_user",
		ProxyPassword:        "loop_pass",
		OwnerTokenID:         "tok-beta",
		CreatedAt:            "2026-02-01T00:02:00Z",
	}); err != nil {
		t.Fatalf("CreateTunnelProxy(tp-other-token): %v", err)
	}

	if _, err := s.CreateTunnelProxy(ctx, TunnelProxy{
		ID:                   "tp-admin",
		Name:                 "Admin Loopback",
		OutletSiteID:         "hop-auth",
		ListenHost:           "127.0.0.1",
		ListenPort:           10803,
		ConnectTimeoutMS:     15000,
		IdleTimeoutMS:        300000,
		MaxConcurrentStreams: 64,
		CreatedAt:            "2026-02-01T00:03:00Z",
	}); err != nil {
		t.Fatalf("CreateTunnelProxy(tp-admin): %v", err)
	}

	// 5. Verify GetTunnelProxy, ListTunnelProxies, and ListTunnelProxiesByOwnerToken return plaintext credentials.
	gotBridge4, err := s.GetTunnelProxy(ctx, "tp-bridge-v4")
	if err != nil || *gotBridge4 != *bridge4 {
		t.Fatalf("GetTunnelProxy(tp-bridge-v4) = %+v err=%v, want %+v", gotBridge4, err, bridge4)
	}

	alphaProxies, err := s.ListTunnelProxiesByOwnerToken(ctx, "tok-alpha")
	if err != nil || len(alphaProxies) != 2 || alphaProxies[0].ID != "tp-bridge-v4" || alphaProxies[1].ID != "tp-bridge-v6" {
		t.Fatalf("ListTunnelProxiesByOwnerToken(tok-alpha) = %+v err=%v", alphaProxies, err)
	}
	betaProxies, err := s.ListTunnelProxiesByOwnerToken(ctx, " tok-beta ")
	if err != nil || len(betaProxies) != 1 || betaProxies[0].ID != "tp-other-token" {
		t.Fatalf("ListTunnelProxiesByOwnerToken(tok-beta) = %+v err=%v", betaProxies, err)
	}
	noneProxies, err := s.ListTunnelProxiesByOwnerToken(ctx, "tok-missing")
	if err != nil || noneProxies == nil || len(noneProxies) != 0 {
		t.Fatalf("ListTunnelProxiesByOwnerToken(tok-missing) = %#v err=%v, want []TunnelProxy{}", noneProxies, err)
	}
	emptyTokenProxies, err := s.ListTunnelProxiesByOwnerToken(ctx, "   ")
	if err != nil || emptyTokenProxies == nil || len(emptyTokenProxies) != 0 {
		t.Fatalf("ListTunnelProxiesByOwnerToken(empty) = %#v err=%v, want []TunnelProxy{}", emptyTokenProxies, err)
	}

	// 6. UpdateTunnelProxy rotates credentials & enforces non-loopback auth rules.
	noCredUpdate := *bridge4
	noCredUpdate.ProxyUsername = ""
	noCredUpdate.ProxyPassword = ""
	if _, err := s.UpdateTunnelProxy(ctx, noCredUpdate); err == nil {
		t.Fatal("expected UpdateTunnelProxy on non-loopback host without credentials to fail")
	}

	rotated := *bridge4
	rotated.ProxyUsername = "rotated_user"
	rotated.ProxyPassword = "rotated_pass_999"
	rotated.OwnerTokenID = "tok-rotated"
	updBridge4, err := s.UpdateTunnelProxy(ctx, rotated)
	if err != nil {
		t.Fatalf("UpdateTunnelProxy rotate creds: %v", err)
	}
	if updBridge4.ProxyUsername != "rotated_user" || updBridge4.ProxyPassword != "rotated_pass_999" || updBridge4.OwnerTokenID != "tok-rotated" {
		t.Fatalf("unexpected rotated proxy: %+v", updBridge4)
	}
	reloadedBridge4, err := s.GetTunnelProxy(ctx, "tp-bridge-v4")
	if err != nil || *reloadedBridge4 != *updBridge4 {
		t.Fatalf("reloaded rotated proxy = %+v err=%v, want %+v", reloadedBridge4, err, updBridge4)
	}
}

func TestTunnelTablesMigrationFromLegacySchema(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "legacy-tunnel.db")
	s, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open initial: %v", err)
	}
	createTestSite(t, s, "legacy-outlet", "Legacy Outlet", "java", "", "")

	// Downgrade tunnel_settings and tunnel_proxies in-place to the pre-Issue-#142 schema.
	downgradeStmts := []string{
		`DROP INDEX IF EXISTS idx_tunnel_proxies_owner_token_id;`,
		`DROP TABLE tunnel_proxies;`,
		`DROP TABLE tunnel_settings;`,
		`CREATE TABLE tunnel_settings (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			default_connect_timeout_ms INTEGER NOT NULL DEFAULT 15000,
			default_idle_timeout_ms INTEGER NOT NULL DEFAULT 300000,
			max_hop_depth INTEGER NOT NULL DEFAULT 4,
			global_max_streams INTEGER NOT NULL DEFAULT 512,
			auto_upgrade_site_proxy INTEGER NOT NULL DEFAULT 1,
			drain_timeout_ms INTEGER NOT NULL DEFAULT 30000,
			updated_at DATETIME NOT NULL
		);`,
		`INSERT INTO tunnel_settings
			(id, default_connect_timeout_ms, default_idle_timeout_ms, max_hop_depth, global_max_streams, auto_upgrade_site_proxy, drain_timeout_ms, updated_at)
		 VALUES (1, 12000, 240000, 3, 256, 1, 20000, '2026-01-01T00:00:00.000000000Z');`,
		`CREATE TABLE tunnel_proxies (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			outlet_site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE RESTRICT,
			listen_host TEXT NOT NULL,
			listen_port INTEGER NOT NULL,
			auto_start INTEGER NOT NULL DEFAULT 0,
			connect_timeout_ms INTEGER NOT NULL,
			idle_timeout_ms INTEGER NOT NULL,
			max_concurrent_streams INTEGER NOT NULL,
			created_at DATETIME NOT NULL,
			updated_at DATETIME NOT NULL
		);`,
		`INSERT INTO tunnel_proxies
			(id, name, outlet_site_id, listen_host, listen_port, auto_start, connect_timeout_ms, idle_timeout_ms, max_concurrent_streams, created_at, updated_at)
		 VALUES ('legacy-tp', 'Legacy Loopback', 'legacy-outlet', '127.0.0.1', 10808, 1, 12000, 240000, 32, '2026-01-01T00:00:00.000000000Z', '2026-01-01T00:00:00.000000000Z');`,
	}
	for _, stmt := range downgradeStmts {
		if _, err := s.db.Exec(stmt); err != nil {
			t.Fatalf("downgrade exec %q: %v", stmt, err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close initial: %v", err)
	}

	upgraded, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open upgraded: %v", err)
	}
	defer upgraded.Close()

	settings, err := upgraded.GetTunnelSettings(ctx)
	if err != nil {
		t.Fatalf("GetTunnelSettings after upgrade: %v", err)
	}
	if settings.DefaultConnectTimeoutMS != 12000 ||
		settings.MaxHopDepth != 3 ||
		settings.AllowedListenHosts == nil ||
		len(settings.AllowedListenHosts) != 0 {
		t.Fatalf("unexpected migrated settings: %+v", settings)
	}

	legacyProxy, err := upgraded.GetTunnelProxy(ctx, "legacy-tp")
	if err != nil {
		t.Fatalf("GetTunnelProxy(legacy-tp): %v", err)
	}
	if legacyProxy.ProxyUsername != "" || legacyProxy.ProxyPassword != "" || legacyProxy.OwnerTokenID != "" || !legacyProxy.AutoStart {
		t.Fatalf("unexpected migrated legacy proxy: %+v", legacyProxy)
	}

	var indexCount int
	if err := upgraded.db.QueryRow(
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = 'idx_tunnel_proxies_owner_token_id'`,
	).Scan(&indexCount); err != nil || indexCount != 1 {
		t.Fatalf("idx_tunnel_proxies_owner_token_id count = %d err=%v, want 1", indexCount, err)
	}

	// Verify new columns are writable after migration.
	settings.AllowedListenHosts = []string{"172.17.0.1"}
	if _, err := upgraded.UpsertTunnelSettings(ctx, *settings); err != nil {
		t.Fatalf("UpsertTunnelSettings post-migration: %v", err)
	}
	created, err := upgraded.CreateTunnelProxy(ctx, TunnelProxy{
		ID:                   "post-mig-bridge",
		Name:                 "Post Migration Bridge",
		OutletSiteID:         "legacy-outlet",
		ListenHost:           "172.17.0.1",
		ListenPort:           10809,
		ConnectTimeoutMS:     12000,
		IdleTimeoutMS:        240000,
		MaxConcurrentStreams: 32,
		ProxyUsername:        "mig_user",
		ProxyPassword:        "mig_pass",
		OwnerTokenID:         "tok-mig",
	})
	if err != nil {
		t.Fatalf("CreateTunnelProxy post-migration: %v", err)
	}
	byTok, err := upgraded.ListTunnelProxiesByOwnerToken(ctx, "tok-mig")
	if err != nil || len(byTok) != 1 || byTok[0] != *created {
		t.Fatalf("ListTunnelProxiesByOwnerToken post-migration = %+v err=%v", byTok, err)
	}
}
