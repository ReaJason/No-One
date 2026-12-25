package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"noone/internal/dotnetcontainer"
	"noone/internal/store"
)

func requireDotNetContainerCode(t *testing.T, err error, code string) {
	t.Helper()
	var containerErr *dotnetcontainer.Error
	if !errors.As(err, &containerErr) || containerErr.Code != code {
		t.Fatalf("error = %v, want dotnet.container error code %q", err, code)
	}
}

func TestDotNetContainerRejectsNonDotNetRuntimeBeforeRemoteSession(t *testing.T) {
	ctx := context.Background()
	svc := openAppForJavaGenTest(t)
	var hits atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		http.Error(w, "unexpected remote request", http.StatusInternalServerError)
	}))
	defer remote.Close()

	site, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:     "Java Site",
		Runtime:  "java",
		Endpoint: remote.URL,
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	_, err = svc.InspectDotNetContainer(ctx, AdminActor(), site.ID, dotnetcontainer.InspectRequest{
		ApplicationPath: "/app",
	})
	requireDotNetContainerCode(t, err, "unsupported_runtime")
	_, err = svc.RemoveDotNetComponent(ctx, AdminActor(), site.ID, dotnetcontainer.RemoveRequest{
		Type:            "middleware",
		ApplicationPath: "/",
		Name:            "UnsupportedMiddleware",
	})
	requireDotNetContainerCode(t, err, "unsupported_runtime")
	if got := hits.Load(); got != 0 {
		t.Fatalf("non-.NET container operations sent %d remote requests, want 0", got)
	}

	history, err := svc.QueryDotNetContainerHistory(ctx, site.ID, store.DotNetContainerHistoryQuery{
		Limit:        10,
		ResponseMode: store.DotNetContainerHistoryResponseAll,
	})
	if err != nil {
		t.Fatalf("QueryDotNetContainerHistory: %v", err)
	}
	if len(history) != 2 {
		t.Fatalf("history entries = %d, want 2", len(history))
	}
	actions := map[string]bool{}
	for _, entry := range history {
		actions[entry.Action] = true
		if !strings.Contains(entry.ErrorMessage, "unsupported_runtime") {
			t.Errorf("history entry %s missing unsupported_runtime: %+v", entry.ID, entry)
		}
		if entry.HasResponse || len(entry.Response) != 0 {
			t.Errorf("failed history entry %s unexpectedly has a response", entry.ID)
		}
	}
	if !actions["list"] || !actions["remove"] {
		t.Fatalf("history actions = %+v, want list and remove", actions)
	}
	summary, err := svc.GetSiteCacheSummary(ctx, site.ID)
	if err != nil {
		t.Fatalf("GetSiteCacheSummary: %v", err)
	}
	if summary.DotNetContainer != 2 || summary.TotalRecords != 2 {
		t.Fatalf("cache summary = %+v, want 2 .NET container records", summary)
	}

	for _, action := range []string{"dotnet.container.list", "dotnet.container.remove"} {
		activities, err := svc.ListActivityFiltered(ctx, store.ActivityFilter{
			SiteID:   site.ID,
			Action:   action,
			Decision: "deny",
			Limit:    10,
		})
		if err != nil {
			t.Fatalf("ListActivityFiltered(%s): %v", action, err)
		}
		if len(activities) != 1 || activities[0].ResultCode != "unsupported_runtime" || activities[0].Details == nil {
			t.Fatalf("%s deny audit = %+v", action, activities)
		}
	}
}

func TestGenericPluginAPIRejectsDotNetContainerPluginFamily(t *testing.T) {
	ctx := context.Background()
	svc := openAppForJavaGenTest(t)
	var hits atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		http.Error(w, "unexpected remote request", http.StatusInternalServerError)
	}))
	defer remote.Close()

	site, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:     ".NET Site",
		Runtime:  "dotnet",
		Endpoint: remote.URL,
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	pluginIDs := append([]string{dotnetcontainer.PluginID}, dotnetcontainer.AllInternalPluginIDs...)
	for _, pluginID := range pluginIDs {
		loadErr := func() error {
			_, err := svc.LoadSitePlugin(ctx, AdminActor(), site.ID, LoadSitePluginInput{PluginID: pluginID})
			return err
		}()
		unloadErr := func() error {
			_, err := svc.UnloadSitePlugin(ctx, AdminActor(), site.ID, pluginID)
			return err
		}()
		execErr := func() error {
			_, err := svc.ExecSitePlugin(ctx, AdminActor(), site.ID, ExecSitePluginInput{PluginID: pluginID})
			return err
		}()
		for name, err := range map[string]error{
			"load":   loadErr,
			"unload": unloadErr,
			"exec":   execErr,
		} {
			if !errors.Is(err, ErrInvalidInput) {
				t.Errorf("%s %s error = %v, want ErrInvalidInput", name, pluginID, err)
			}
		}
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("rejected generic plugin operations sent %d remote requests, want 0", got)
	}
}
