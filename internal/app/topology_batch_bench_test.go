package app

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"noone/internal/comm/traffic"
	"noone/internal/store"
)

func seedSitesForTopologyBench(tb testing.TB, svc *Service, count int) {
	tb.Helper()
	ctx := context.Background()
	prof := traffic.DefaultTrafficProfile()
	if withHash, err := prof.WithHash(); err == nil {
		prof = withHash
	}
	pskHex := strings.Repeat("ab", 32)
	for i := range count {
		id := fmt.Sprintf("bench-site-%03d", i)
		endpoint := fmt.Sprintf("https://bench-%03d.example.test/api", i)
		st := store.Site{
			ID:                  id,
			GroupID:             store.DefaultGroupID,
			Name:                fmt.Sprintf("Bench Site %03d", i),
			Runtime:             "php",
			Endpoint:            endpoint,
			PSKHex:              pskHex,
			CredentialRef:       "noone:site:" + id,
			CredentialBound:     true,
			CreatedAt:           "2026-01-01T00:00:00Z",
			TrafficProfileID:    prof.ID,
			TrafficProfile:      &prof,
			TrafficProfileHash:  prof.Hash,
			DeployedTrafficHash: prof.Hash,
		}
		if i > 0 && i%10 == 0 {
			st.ProxySiteID = fmt.Sprintf("bench-site-%03d", i-1)
		}
		if err := svc.store.CreateSite(ctx, st); err != nil {
			tb.Fatalf("CreateSite(%s): %v", id, err)
		}
		if i%2 == 0 {
			if _, err := svc.store.PatchSiteWorkspacePreferences(ctx, id, store.SiteWorkspacePreferences{
				Connection: &store.SiteConnectionPreferences{
					OperationURLs: []string{endpoint + "/op"},
					UploadURLs:    []string{endpoint + "/upload"},
					Strategy:      store.SiteConnectionStrategyRoundRob,
				},
			}); err != nil {
				tb.Fatalf("PatchSiteWorkspacePreferences(%s): %v", id, err)
			}
		}
	}
	svc.topologyWriteMu.Lock()
	_ = svc.rebuildTopologySnapshotLocked(ctx, nil)
	svc.topologyWriteMu.Unlock()
}

func makeShareLinksForBench(tb testing.TB, count int) []string {
	tb.Helper()
	prof := traffic.DefaultTrafficProfile()
	if withHash, err := prof.WithHash(); err == nil {
		prof = withHash
	}
	pskHex := strings.Repeat("cd", 32)
	links := make([]string, 0, count)
	for i := range count {
		link, err := EncodeSiteShareLink(SiteSharePayload{
			Version:             SiteShareFormatVersion,
			Name:                fmt.Sprintf("Imported Bench %03d", i),
			Runtime:             "nodejs",
			Endpoint:            fmt.Sprintf("https://import-%03d.example.test/hook", i),
			PSKHex:              pskHex,
			TrafficProfile:      prof,
			DeployedTrafficHash: prof.Hash,
		})
		if err != nil {
			tb.Fatalf("EncodeSiteShareLink(%d): %v", i, err)
		}
		links = append(links, link)
	}
	return links
}

func BenchmarkRebuildTopologySnapshotLocked_200Sites(b *testing.B) {
	ctx := context.Background()
	svc, err := Open(Options{WorkspaceDir: b.TempDir(), SkipLock: true})
	if err != nil {
		b.Fatalf("app.Open: %v", err)
	}
	defer func() { _ = svc.Close() }()

	seedSitesForTopologyBench(b, svc, 200)

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		svc.topologyWriteMu.Lock()
		_ = svc.rebuildTopologySnapshotLocked(ctx, nil)
		svc.topologyWriteMu.Unlock()
	}
}

func BenchmarkImportSiteShare_50Into200Sites(b *testing.B) {
	ctx := context.Background()
	svc, err := Open(Options{WorkspaceDir: b.TempDir(), SkipLock: true})
	if err != nil {
		b.Fatalf("app.Open: %v", err)
	}
	defer func() { _ = svc.Close() }()

	seedSitesForTopologyBench(b, svc, 200)
	links := makeShareLinksForBench(b, 50)

	var totalRebuilds uint64
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		beforeGen := svc.topology.Load().Generation
		res, err := svc.ImportSiteShareLinks(ctx, ImportSiteShareInput{
			Links:          links,
			GroupID:        store.DefaultGroupID,
			ConflictPolicy: ShareConflictCreate,
			ProxyMode:      ShareProxyClear,
		})
		if err != nil {
			b.Fatalf("ImportSiteShareLinks: %v", err)
		}
		afterGen := svc.topology.Load().Generation
		totalRebuilds += afterGen - beforeGen

		b.StopTimer()
		for _, created := range res.Created {
			if err := svc.store.DeleteSite(ctx, created.ID); err != nil {
				b.Fatalf("cleanup DeleteSite(%s): %v", created.ID, err)
			}
		}
		svc.topologyWriteMu.Lock()
		_ = svc.rebuildTopologySnapshotLocked(ctx, nil)
		svc.topologyWriteMu.Unlock()
		b.StartTimer()
	}
	b.ReportMetric(float64(totalRebuilds)/float64(b.N), "rebuilds/op")
}
