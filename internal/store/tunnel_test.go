package store

import (
	"context"
	"errors"
	"path/filepath"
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
		got.DrainTimeoutMS != 30000 {
		t.Fatalf("unexpected default tunnel settings: %+v", got)
	}

	updated, err := s.UpsertTunnelSettings(ctx, TunnelSettings{
		DefaultConnectTimeoutMS: 5000,
		DefaultIdleTimeoutMS:    60000,
		MaxHopDepth:             6,
		GlobalMaxStreams:        1024,
		AutoUpgradeSiteProxy:    false,
		DrainTimeoutMS:          15000,
	})
	if err != nil {
		t.Fatalf("UpsertTunnelSettings: %v", err)
	}
	if updated.UpdatedAt == "" || updated.AutoUpgradeSiteProxy {
		t.Fatalf("unexpected updated settings: %+v", updated)
	}
	reloaded, err := s.GetTunnelSettings(ctx)
	if err != nil || *reloaded != *updated {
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
	if err != nil || cfg.MaxHopDepth != DefaultTunnelMaxHopDepth {
		t.Fatalf("GetTunnelSettings(:memory:) = %+v err=%v", cfg, err)
	}
}
