package store

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestDotNetContainerHistoryQueryPruneCacheSummaryAndCascade(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "dotnet-history.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	site := Site{
		ID:            "dotnet-site",
		Name:          ".NET Site",
		Runtime:       "dotnet",
		Endpoint:      "https://127.0.0.1/connector.ashx",
		PSKHex:        strings.Repeat("ab", 32),
		CredentialRef: "dotnet-cred",
		CreatedAt:     "2026-01-01T00:00:00Z",
	}
	if err := s.CreateSite(ctx, site); err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	if _, err := s.AppendDotNetContainerHistory(ctx, DotNetContainerHistoryEntry{
		ID: "dn-invalid", SiteID: site.ID, Response: json.RawMessage(`{invalid`),
	}, 2); err == nil {
		t.Fatal("expected invalid response JSON to be rejected")
	}

	seed := []DotNetContainerHistoryEntry{
		{
			ID: "dn-1", SiteID: site.ID, CreatedAt: "2026-01-01T01:00:00Z", Action: "list",
			ContainerType: "iis_aspnet", ServerInfo: "IIS/10.0", TotalCount: 1, HTTPModuleCount: 1,
			Response: json.RawMessage(`{"container_type":"iis_aspnet","snapshot":1}`),
		},
		{
			ID: "dn-2", SiteID: site.ID, CreatedAt: "2026-01-01T02:00:00Z", Action: "remove",
			TargetSummary: "mvc_route:/api/probe", ContainerType: "aspnet_core", ServerInfo: "Kestrel/8",
			TotalCount: 3, MiddlewareCount: 2, EndpointCount: 1, SuspiciousCount: 1, DurationMS: 41,
			Response: json.RawMessage(`{"container_type":"aspnet_core","snapshot":2}`),
		},
		{
			ID: "dn-3", SiteID: site.ID, CreatedAt: "2026-01-01T03:00:00Z", Action: "list",
			ContainerType: "aspnet_core", ErrorMessage: "probe timeout",
		},
	}
	for _, entry := range seed {
		if _, err := s.AppendDotNetContainerHistory(ctx, entry, 2); err != nil {
			t.Fatalf("AppendDotNetContainerHistory(%s): %v", entry.ID, err)
		}
	}

	listed, err := s.ListDotNetContainerHistory(ctx, site.ID, 10)
	if err != nil || len(listed) != 2 || listed[0].ID != "dn-3" || listed[1].ID != "dn-2" {
		t.Fatalf("ListDotNetContainerHistory = %+v err=%v", listed, err)
	}
	if listed[1].MiddlewareCount != 2 || listed[1].EndpointCount != 1 || listed[1].SuspiciousCount != 1 || listed[1].DurationMS != 41 {
		t.Fatalf("persisted typed counters = %+v", listed[1])
	}
	if string(listed[1].Response) != `{"container_type":"aspnet_core","snapshot":2}` {
		t.Fatalf("persisted response JSON = %s", listed[1].Response)
	}

	latest, err := s.QueryDotNetContainerHistory(ctx, site.ID, DotNetContainerHistoryQuery{
		Limit: 10, ResponseMode: DotNetContainerHistoryResponseLatest,
	})
	if err != nil || len(latest) != 2 || len(latest[0].Response) != 0 || string(latest[1].Response) != string(listed[1].Response) {
		t.Fatalf("latest query = %+v err=%v", latest, err)
	}
	none, err := s.QueryDotNetContainerHistory(ctx, site.ID, DotNetContainerHistoryQuery{
		Limit: 10, ResponseMode: DotNetContainerHistoryResponseNone,
	})
	if err != nil || len(none) != 2 || len(none[0].Response) != 0 || len(none[1].Response) != 0 || !none[1].HasResponse {
		t.Fatalf("none query = %+v err=%v", none, err)
	}
	byID, err := s.QueryDotNetContainerHistory(ctx, site.ID, DotNetContainerHistoryQuery{
		EntryID: "dn-2",
	})
	if err != nil || len(byID) != 1 || string(byID[0].Response) != string(listed[1].Response) {
		t.Fatalf("entry_id query = %+v err=%v", byID, err)
	}
	if _, err := s.QueryDotNetContainerHistory(ctx, site.ID, DotNetContainerHistoryQuery{
		EntryID: "missing",
	}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing entry error = %v, want ErrNotFound", err)
	}

	summary, err := s.GetSiteCacheSummary(ctx, site.ID)
	if err != nil {
		t.Fatalf("GetSiteCacheSummary: %v", err)
	}
	if summary.DotNetContainer != 2 || summary.TotalRecords != 2 || summary.LatestAt == "" {
		t.Fatalf("cache summary = %+v", summary)
	}

	if err := s.DeleteSite(ctx, site.ID); err != nil {
		t.Fatalf("DeleteSite: %v", err)
	}
	remaining, err := s.ListDotNetContainerHistory(ctx, site.ID, 10)
	if err != nil || len(remaining) != 0 {
		t.Fatalf("history after cascade delete = %+v err=%v", remaining, err)
	}
}
