package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	sqlite "modernc.org/sqlite"

	"noone/internal/comm/traffic"
	"noone/internal/store"
)

func TestRebuildTopologySnapshotParity(t *testing.T) {
	ctx := context.Background()
	svc := newTestService(t)

	prof := traffic.DefaultTrafficProfile()
	if withHash, err := prof.WithHash(); err == nil {
		prof = withHash
	}
	pskHex := strings.Repeat("55", 32)
	archivedAt := "2026-01-02T00:00:00Z"

	sitesToCreate := []store.Site{
		{
			ID:                  "direct-site",
			GroupID:             store.DefaultGroupID,
			Name:                "Direct Site",
			Runtime:             "php",
			Endpoint:            "https://direct.example.test/api",
			PSKHex:              pskHex,
			CredentialRef:       "noone:site:direct-site",
			CredentialBound:     true,
			CreatedAt:           "2026-01-01T00:00:00Z",
			TrafficProfileID:    prof.ID,
			TrafficProfile:      &prof,
			TrafficProfileHash:  prof.Hash,
			DeployedTrafficHash: prof.Hash,
		},
		{
			ID:                  "hop-1",
			GroupID:             store.DefaultGroupID,
			Name:                "Hop 1",
			Runtime:             "nodejs",
			Endpoint:            "https://hop1.example.test/api",
			ProxySiteID:         "direct-site",
			PSKHex:              pskHex,
			CredentialRef:       "noone:site:hop-1",
			CredentialBound:     true,
			CreatedAt:           "2026-01-01T00:00:00Z",
			TrafficProfileID:    prof.ID,
			TrafficProfile:      &prof,
			TrafficProfileHash:  prof.Hash,
			DeployedTrafficHash: prof.Hash,
		},
		{
			ID:                  "hop-2",
			GroupID:             store.DefaultGroupID,
			Name:                "Hop 2",
			Runtime:             "java",
			Endpoint:            "https://hop2.example.test/api",
			ProxySiteID:         "hop-1",
			PSKHex:              pskHex,
			CredentialRef:       "noone:site:hop-2",
			CredentialBound:     true,
			CreatedAt:           "2026-01-01T00:00:00Z",
			TrafficProfileID:    prof.ID,
			TrafficProfile:      &prof,
			TrafficProfileHash:  prof.Hash,
			DeployedTrafficHash: prof.Hash,
		},
		{
			ID:                  "archived-site",
			GroupID:             store.DefaultGroupID,
			Name:                "Archived Site",
			Runtime:             "php",
			Endpoint:            "https://archived.example.test/api",
			PSKHex:              pskHex,
			CredentialRef:       "noone:site:archived-site",
			CredentialBound:     true,
			CreatedAt:           "2026-01-01T00:00:00Z",
			ArchivedAt:          &archivedAt,
			TrafficProfileID:    prof.ID,
			TrafficProfile:      &prof,
			TrafficProfileHash:  prof.Hash,
			DeployedTrafficHash: prof.Hash,
		},
		{
			ID:                  "corrupt-pref-site",
			GroupID:             store.DefaultGroupID,
			Name:                "Corrupt Pref Site",
			Runtime:             "php",
			Endpoint:            "https://corrupt.example.test/api",
			ProxySiteID:         "direct-site",
			PSKHex:              pskHex,
			CredentialRef:       "noone:site:corrupt-pref-site",
			CredentialBound:     true,
			CreatedAt:           "2026-01-01T00:00:00Z",
			TrafficProfileID:    prof.ID,
			TrafficProfile:      &prof,
			TrafficProfileHash:  prof.Hash,
			DeployedTrafficHash: prof.Hash,
		},
	}

	for _, st := range sitesToCreate {
		if err := svc.store.CreateSite(ctx, st); err != nil {
			t.Fatalf("CreateSite(%s): %v", st.ID, err)
		}
	}
	if _, err := svc.ArchiveSite(ctx, "archived-site"); err != nil {
		t.Fatalf("ArchiveSite: %v", err)
	}

	// Set connection preferences on direct-site and hop-2.
	if _, err := svc.store.PatchSiteWorkspacePreferences(ctx, "direct-site", store.SiteWorkspacePreferences{
		Connection: &store.SiteConnectionPreferences{
			OperationURLs: []string{"https://direct.example.test/op1", "https://direct.example.test/op2"},
			UploadURLs:    []string{"https://direct.example.test/up1"},
			Strategy:      store.SiteConnectionStrategyRoundRob,
		},
	}); err != nil {
		t.Fatalf("PatchSiteWorkspacePreferences(direct-site): %v", err)
	}
	if _, err := svc.store.PatchSiteWorkspacePreferences(ctx, "hop-2", store.SiteWorkspacePreferences{
		Connection: &store.SiteConnectionPreferences{
			OperationURLs: []string{"https://hop2.example.test/op"},
			Strategy:      store.SiteConnectionStrategyRandom,
		},
	}); err != nil {
		t.Fatalf("PatchSiteWorkspacePreferences(hop-2): %v", err)
	}

	// Inject a corrupt preferences_json row for corrupt-pref-site directly in SQLite.
	rawDB, err := sql.Open("sqlite", svc.store.DBPath())
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer func() { _ = rawDB.Close() }()
	if _, err := rawDB.ExecContext(ctx,
		`INSERT INTO site_workspace_preferences (site_id, preferences_json, updated_at) VALUES (?, ?, ?)`,
		"corrupt-pref-site", "{not-valid-json", "2026-01-01T00:00:00Z",
	); err != nil {
		t.Fatalf("insert corrupt preferences_json: %v", err)
	}

	svc.topologyWriteMu.Lock()
	_ = svc.rebuildTopologySnapshotLocked(ctx, nil)
	svc.topologyWriteMu.Unlock()

	snap := svc.topology.Load()
	if snap == nil {
		t.Fatal("topology snapshot is nil")
	}

	allSites, err := svc.store.ListSites(ctx, true)
	if err != nil {
		t.Fatalf("ListSites: %v", err)
	}
	siteByID := make(map[string]store.Site, len(allSites))
	for _, st := range allSites {
		siteByID[st.ID] = st
	}

	// Compute expected RouteKeys using per-site siteConnectionPreferences baseline.
	wantDirectRK := computeSiteRouteKey(siteByID["direct-site"], svc.siteConnectionPreferences(ctx, "direct-site"), "")
	wantHop1RK := computeSiteRouteKey(siteByID["hop-1"], svc.siteConnectionPreferences(ctx, "hop-1"), wantDirectRK)
	wantHop2RK := computeSiteRouteKey(siteByID["hop-2"], svc.siteConnectionPreferences(ctx, "hop-2"), wantHop1RK)
	wantArchivedRK := computeSiteRouteKey(siteByID["archived-site"], svc.siteConnectionPreferences(ctx, "archived-site"), "")
	// Corrupt preference row must fall back to empty SiteConnectionPreferences.
	wantCorruptRK := computeSiteRouteKey(siteByID["corrupt-pref-site"], store.SiteConnectionPreferences{}, wantDirectRK)

	checks := []struct {
		id         string
		routeKey   string
		chainIDs   []string
		routeChain []string
		depth      int
		available  bool
	}{
		{"direct-site", wantDirectRK, nil, []string{"direct-site"}, 0, true},
		{"hop-1", wantHop1RK, []string{"direct-site"}, []string{"hop-1", "direct-site"}, 1, true},
		{"hop-2", wantHop2RK, []string{"hop-1", "direct-site"}, []string{"hop-2", "hop-1", "direct-site"}, 2, true},
		{"archived-site", wantArchivedRK, nil, []string{"archived-site"}, 0, false},
		{"corrupt-pref-site", wantCorruptRK, []string{"direct-site"}, []string{"corrupt-pref-site", "direct-site"}, 1, true},
	}

	for _, tc := range checks {
		node := snap.Nodes[tc.id]
		if node == nil {
			t.Fatalf("missing node %s in snapshot", tc.id)
		}
		if node.RouteKey != tc.routeKey {
			t.Errorf("%s RouteKey = %q, want %q", tc.id, node.RouteKey, tc.routeKey)
		}
		if !reflect.DeepEqual(node.ProxyChainIDs, tc.chainIDs) {
			t.Errorf("%s ProxyChainIDs = %v, want %v", tc.id, node.ProxyChainIDs, tc.chainIDs)
		}
		if !reflect.DeepEqual(node.RouteChain, tc.routeChain) {
			t.Errorf("%s RouteChain = %v, want %v", tc.id, node.RouteChain, tc.routeChain)
		}
		if node.Depth != tc.depth {
			t.Errorf("%s Depth = %d, want %d", tc.id, node.Depth, tc.depth)
		}
		if node.Available != tc.available {
			t.Errorf("%s Available = %v, want %v", tc.id, node.Available, tc.available)
		}
		if node.CompiledPolicy == nil {
			t.Errorf("%s CompiledPolicy is nil", tc.id)
		}
	}

	wantReverseDirect := []string{"corrupt-pref-site", "hop-1"}
	sort.Strings(wantReverseDirect)
	if !reflect.DeepEqual(snap.Reverse["direct-site"], wantReverseDirect) {
		t.Errorf("Reverse[direct-site] = %v, want %v", snap.Reverse["direct-site"], wantReverseDirect)
	}
	if !reflect.DeepEqual(snap.Reverse["hop-1"], []string{"hop-2"}) {
		t.Errorf("Reverse[hop-1] = %v, want [hop-2]", snap.Reverse["hop-1"])
	}
}

func TestImportSiteShareSingleRebuildAndMidBatchDefer(t *testing.T) {
	ctx := context.Background()
	svc := newTestService(t)

	links := makeShareLinksForBench(t, 10)

	var notified []string
	var topologyReadyAtNotify atomic.Bool
	topologyReadyAtNotify.Store(true)
	svc.SetSiteChangeListener(func(siteID string) {
		notified = append(notified, siteID)
		snap := svc.topology.Load()
		if snap == nil || snap.Nodes[siteID] == nil {
			topologyReadyAtNotify.Store(false)
		}
	})

	// 1. Multi-site create should trigger exactly 1 topology rebuild.
	beforeGen := svc.topology.Load().Generation
	res, err := svc.ImportSiteShareLinks(ctx, ImportSiteShareInput{
		Links:          links,
		GroupID:        store.DefaultGroupID,
		ConflictPolicy: ShareConflictCreate,
		ProxyMode:      ShareProxyClear,
	})
	if err != nil {
		t.Fatalf("ImportSiteShareLinks(create): %v", err)
	}
	afterGen := svc.topology.Load().Generation
	if got := afterGen - beforeGen; got != 1 {
		t.Fatalf("create batch rebuild count = %d, want 1", got)
	}
	if len(res.Created) != 10 {
		t.Fatalf("len(Created) = %d, want 10", len(res.Created))
	}
	if len(notified) != 10 {
		t.Fatalf("len(notified) = %d, want 10", len(notified))
	}
	if !topologyReadyAtNotify.Load() {
		t.Fatal("notifySiteChanged fired before topology snapshot included imported sites")
	}

	// 2. All-skipped batch should trigger 0 topology rebuilds.
	notified = nil
	beforeGen = svc.topology.Load().Generation
	skipRes, err := svc.ImportSiteShareLinks(ctx, ImportSiteShareInput{
		Links:          links,
		GroupID:        store.DefaultGroupID,
		ConflictPolicy: ShareConflictSkipExisting,
		ProxyMode:      ShareProxyClear,
	})
	if err != nil {
		t.Fatalf("ImportSiteShareLinks(skip): %v", err)
	}
	afterGen = svc.topology.Load().Generation
	if got := afterGen - beforeGen; got != 0 {
		t.Fatalf("skip batch rebuild count = %d, want 0", got)
	}
	if len(skipRes.Skipped) != 10 || len(notified) != 0 {
		t.Fatalf("skip result: skipped=%d notified=%d, want 10/0", len(skipRes.Skipped), len(notified))
	}

	// 3. Multi-site update should trigger exactly 1 topology rebuild.
	notified = nil
	beforeGen = svc.topology.Load().Generation
	updRes, err := svc.ImportSiteShareLinks(ctx, ImportSiteShareInput{
		Links:          links,
		GroupID:        store.DefaultGroupID,
		ConflictPolicy: ShareConflictUpdateExisting,
		ProxyMode:      ShareProxyClear,
	})
	if err != nil {
		t.Fatalf("ImportSiteShareLinks(update): %v", err)
	}
	afterGen = svc.topology.Load().Generation
	if got := afterGen - beforeGen; got != 1 {
		t.Fatalf("update batch rebuild count = %d, want 1", got)
	}
	if len(updRes.Updated) != 10 || len(notified) != 10 {
		t.Fatalf("update result: updated=%d notified=%d, want 10/10", len(updRes.Updated), len(notified))
	}

	// 4. Mid-batch failure after mutating an earlier site must still run deferred rebuild.
	// Archive an existing site so MCP actor fails with ErrSiteArchived on item #2,
	// while item #1 creates a brand-new site before the error.
	targetArchived := updRes.Updated[0]
	if _, err := svc.ArchiveSite(ctx, targetArchived.ID); err != nil {
		t.Fatalf("ArchiveSite: %v", err)
	}

	prof := traffic.DefaultTrafficProfile()
	if withHash, err := prof.WithHash(); err == nil {
		prof = withHash
	}
	freshLink, err := EncodeSiteShareLink(SiteSharePayload{
		Version:             SiteShareFormatVersion,
		Name:                "Before-Error-Site",
		Runtime:             "php",
		Endpoint:            "https://mid-batch-new.example.test/api",
		PSKHex:              strings.Repeat("ee", 32),
		TrafficProfile:      prof,
		DeployedTrafficHash: prof.Hash,
	})
	if err != nil {
		t.Fatalf("EncodeSiteShareLink: %v", err)
	}

	notified = nil
	beforeGen = svc.topology.Load().Generation
	_, err = svc.ImportSiteShareLinksAs(ctx, Actor{Type: "mcp"}, ImportSiteShareInput{
		Links:          []string{freshLink, links[0]},
		GroupID:        store.DefaultGroupID,
		ConflictPolicy: ShareConflictUpdateExisting,
		ProxyMode:      ShareProxyClear,
	})
	if !errors.Is(err, ErrSiteArchived) {
		t.Fatalf("mid-batch import err = %v, want ErrSiteArchived", err)
	}
	afterGen = svc.topology.Load().Generation
	if got := afterGen - beforeGen; got != 1 {
		t.Fatalf("mid-batch error rebuild count = %d, want 1 (deferred rebuild must run)", got)
	}
	if len(notified) != 1 {
		t.Fatalf("mid-batch notified = %v, want 1 notification for earlier created site", notified)
	}
	snap := svc.topology.Load()
	if snap.Nodes[notified[0]] == nil {
		t.Fatalf("earlier created site %s missing from topology snapshot after mid-batch error", notified[0])
	}
}

var (
	prefsQueryHookOnce sync.Once
	prefsQueryHookMu   sync.Mutex
	prefsQueryDSNMatch string
	prefsQueryCounter  atomic.Int64
)

func installPrefsQueryCounterHook() {
	prefsQueryHookOnce.Do(func() {
		sqlite.RegisterConnectionHook(func(driverConn sqlite.ExecQuerierContext, dsn string) error {
			prefsQueryHookMu.Lock()
			match := prefsQueryDSNMatch
			prefsQueryHookMu.Unlock()
			if match == "" || !strings.Contains(dsn, match) {
				return nil
			}
			reg, ok := driverConn.(sqlite.AuthorizerRegisterer)
			if !ok {
				return fmt.Errorf("sqlite driver does not implement AuthorizerRegisterer")
			}
			return reg.RegisterAuthorizer(func(action sqlite.AuthorizerActionCode, arg1, arg2, _, _ string) sqlite.AuthorizerReturnCode {
				if action == sqlite.AuthRead && arg1 == "site_workspace_preferences" && arg2 == "preferences_json" {
					prefsQueryCounter.Add(1)
				}
				return sqlite.AuthorizerOK
			})
		})
	})
}

func TestImportSiteShareAndRebuildQueryCountRegression(t *testing.T) {
	installPrefsQueryCounterHook()

	wsDir := t.TempDir()
	prefsQueryHookMu.Lock()
	prefsQueryDSNMatch = wsDir
	prefsQueryHookMu.Unlock()
	t.Cleanup(func() {
		prefsQueryHookMu.Lock()
		if prefsQueryDSNMatch == wsDir {
			prefsQueryDSNMatch = ""
		}
		prefsQueryHookMu.Unlock()
	})

	ctx := context.Background()
	svc, err := Open(Options{WorkspaceDir: wsDir, SkipLock: true})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	// Seed 40 sites (20 with preferences).
	seedSitesForTopologyBench(t, svc, 40)

	// Single rebuildTopologySnapshotLocked must issue at most 1 query against site_workspace_preferences.
	prefsQueryCounter.Store(0)
	beforeGen := svc.topology.Load().Generation
	svc.topologyWriteMu.Lock()
	_ = svc.rebuildTopologySnapshotLocked(ctx, nil)
	svc.topologyWriteMu.Unlock()
	if got := svc.topology.Load().Generation - beforeGen; got != 1 {
		t.Fatalf("rebuild generation delta = %d, want 1", got)
	}
	if got := prefsQueryCounter.Load(); got != 1 {
		t.Fatalf("rebuildTopologySnapshotLocked queried site_workspace_preferences %d times for 40 sites, want 1", got)
	}

	// Importing 20 share links must trigger 1 rebuild and 1 query against site_workspace_preferences.
	links := makeShareLinksForBench(t, 20)
	prefsQueryCounter.Store(0)
	beforeGen = svc.topology.Load().Generation
	res, err := svc.ImportSiteShareLinks(ctx, ImportSiteShareInput{
		Links:          links,
		GroupID:        store.DefaultGroupID,
		ConflictPolicy: ShareConflictCreate,
		ProxyMode:      ShareProxyClear,
	})
	if err != nil {
		t.Fatalf("ImportSiteShareLinks: %v", err)
	}
	if len(res.Created) != 20 {
		t.Fatalf("len(Created) = %d, want 20", len(res.Created))
	}
	if got := svc.topology.Load().Generation - beforeGen; got != 1 {
		t.Fatalf("ImportSiteShareLinks(20 sites) rebuild count = %d, want 1", got)
	}
	if got := prefsQueryCounter.Load(); got != 1 {
		t.Fatalf("ImportSiteShareLinks(20 sites) queried site_workspace_preferences %d times, want 1", got)
	}
}
