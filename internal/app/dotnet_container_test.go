package app

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/sessiontest"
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

type dotNetContainerTargetState struct {
	mu            sync.Mutex
	containerType string
	layers        []string
	components    map[string][]dotnetcontainer.ComponentEntry
	failPluginID  string

	probeCalls      atomic.Int32
	coreLayerCalls  atomic.Int32
	fxLayerCalls    atomic.Int32
	mvcLayerCalls   atomic.Int32
	probeCacheFlags []bool
}

func newDotNetContainerTargetFixture(t *testing.T, svc *Service, state *dotNetContainerTargetState) (string, *sessiontest.FullServer) {
	t.Helper()
	psk := bytes.Repeat([]byte{0x6c}, envelope.KeySize)
	fs := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
		PSK:             psk,
		RuntimeTier:     handshake.RuntimeTierNet8,
		RuntimeLanguage: "dotnet",
		RuntimeVersion:  "8.0.0",
		RuntimeOS:       "windows",
		RuntimePathSep:  `\`,
		Handler:         state.handle,
	})
	site, err := svc.CreateSite(context.Background(), CreateSiteInput{
		Name:     "dotnet-container-" + strings.ReplaceAll(t.Name(), "/", "-"),
		Runtime:  "dotnet",
		Endpoint: fs.HTTPServer.URL,
		PSKHex:   hex.EncodeToString(psk),
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	if _, err := svc.CheckConnection(context.Background(), AdminActor(), site.ID); err != nil {
		t.Fatalf("CheckConnection: %v", err)
	}
	return site.ID, fs
}

func (st *dotNetContainerTargetState) handle(_ context.Context, request map[string]any) map[string]any {
	op, _ := ntlv.GetString(request, "op")
	switch op {
	case "plugin_list":
		return map[string]any{
			"status":      "ok",
			"runtime":     "dotnet",
			"cache_mode":  "collectible_alc",
			"plugins":     []any{},
			"cache_count": int64(0),
		}
	case "plugin_load":
		pluginID, _ := ntlv.GetString(request, "plugin_id")
		pluginVer, _ := ntlv.GetString(request, "plugin_ver")
		return map[string]any{
			"status":     "ok",
			"runtime":    "dotnet",
			"plugin_id":  pluginID,
			"plugin_ver": pluginVer,
		}
	case "plugin_unload":
		return map[string]any{"status": "ok", "runtime": "dotnet", "unloaded": int64(1)}
	case "plugin_exec":
		pluginID, _ := ntlv.GetString(request, "plugin_id")
		pluginVer, _ := ntlv.GetString(request, "plugin_ver")
		rawArgs, _ := ntlv.GetMap(request, "args")
		action := strings.ToLower(strings.TrimSpace(ntlv.ScalarString(rawArgs["a"])))

		st.mu.Lock()
		containerType := st.containerType
		layers := append([]string(nil), st.layers...)
		failPlugin := st.failPluginID
		if failPlugin != "" && failPlugin == pluginID {
			st.failPluginID = ""
			st.mu.Unlock()
			return map[string]any{
				"status":       "error",
				"runtime":      "dotnet",
				"plugin_id":    pluginID,
				"plugin_ver":   pluginVer,
				"error_code":   "plugin_exec_failed",
				"error_detail": "simulated target restart invalidated cached layer",
			}
		}

		if pluginID == dotnetcontainer.InternalProbePluginID {
			st.probeCalls.Add(1)
			if cacheVal, hasCache := ntlv.GetBool(request, "cache"); hasCache {
				st.probeCacheFlags = append(st.probeCacheFlags, cacheVal)
			}
			st.mu.Unlock()
			body, _ := json.Marshal(map[string]any{
				"container_type": containerType,
				"server_info":    containerType + " / CLR 8.0.0",
				"probe":          true,
				"layers":         layers,
				"contexts":       []any{},
				"components":     []any{},
			})
			return map[string]any{
				"status":     "ok",
				"runtime":    "dotnet",
				"plugin_id":  pluginID,
				"plugin_ver": pluginVer,
				"data": map[string]any{
					"ok":    "1",
					"z":     "0",
					"probe": "1",
					"ct":    containerType,
					"d":     body,
				},
			}
		}

		switch pluginID {
		case dotnetcontainer.InternalAspNetCoreID:
			st.coreLayerCalls.Add(1)
		case dotnetcontainer.InternalAspNetFrameworkID:
			st.fxLayerCalls.Add(1)
		case dotnetcontainer.InternalMVCID:
			st.mvcLayerCalls.Add(1)
		}

		removed := false
		if action == "remove" {
			wantName := strings.TrimSpace(ntlv.ScalarString(rawArgs["n"]))
			wantRoute := dotnetcontainer.NormalizeRouteLocator(ntlv.ScalarString(rawArgs["rp"]))
			current := st.components[pluginID]
			kept := make([]dotnetcontainer.ComponentEntry, 0, len(current))
			for _, comp := range current {
				matchName := wantName != "" && strings.EqualFold(comp.Name, wantName)
				matchRoute := wantRoute != "" && strings.EqualFold(dotnetcontainer.NormalizeRouteLocator(comp.RoutePattern), wantRoute)
				if !removed && (matchName || matchRoute) {
					removed = true
					continue
				}
				kept = append(kept, comp)
			}
			st.components[pluginID] = kept
		}
		comps := append([]dotnetcontainer.ComponentEntry(nil), st.components[pluginID]...)
		st.mu.Unlock()

		body, _ := json.Marshal(map[string]any{
			"container_type": containerType,
			"server_info":    containerType + " / CLR 8.0.0",
			"removed":        removed,
			"contexts": []dotnetcontainer.ContextInfo{
				{ApplicationPath: "/", State: "running", Framework: containerType},
			},
			"components": comps,
		})
		removedFlag := "0"
		if removed {
			removedFlag = "1"
		}
		return map[string]any{
			"status":     "ok",
			"runtime":    "dotnet",
			"plugin_id":  pluginID,
			"plugin_ver": pluginVer,
			"data": map[string]any{
				"ok":      "1",
				"z":       "0",
				"removed": removedFlag,
				"ct":      containerType,
				"d":       body,
			},
		}
	default:
		return map[string]any{"status": "ok"}
	}
}

func TestDotNetContainerProbeCacheReuseAndRequestedOverride(t *testing.T) {
	ctx := context.Background()
	svc := openAppForJavaGenTest(t)
	state := &dotNetContainerTargetState{
		containerType: dotnetcontainer.ContainerAspNetCore,
		layers:        []string{"aspnet_core"},
		components: map[string][]dotnetcontainer.ComponentEntry{
			dotnetcontainer.InternalAspNetCoreID: {
				{
					Type:              "endpoint",
					ApplicationPath:   "/",
					Scope:             "endpoint",
					Name:              "MutableEndpoint",
					ClassName:         "Lab.MutableEndpoint",
					AssemblyName:      "Lab",
					AssemblyPath:      `C:\app\Lab.dll`,
					AssemblyOnDisk:    true,
					Declared:          false,
					RuntimeRegistered: true,
					RoutePattern:      "/api/mutable",
					RemovalMode:       dotnetcontainer.RemovalRemove,
				},
			},
		},
	}
	siteID, _ := newDotNetContainerTargetFixture(t, svc, state)

	first, err := svc.InspectDotNetContainer(ctx, AdminActor(), siteID, dotnetcontainer.InspectRequest{
		ApplicationPath: "/",
	})
	if err != nil {
		t.Fatalf("first InspectDotNetContainer: %v", err)
	}
	if first.ContainerType != dotnetcontainer.ContainerAspNetCore || first.Summary.TotalCount != 1 {
		t.Fatalf("first snapshot = %+v", first)
	}
	if got := state.probeCalls.Load(); got != 1 {
		t.Fatalf("probeCalls after first inspect = %d, want 1", got)
	}
	if got := state.coreLayerCalls.Load(); got != 1 {
		t.Fatalf("coreLayerCalls after first inspect = %d, want 1", got)
	}

	second, err := svc.InspectDotNetContainer(ctx, AdminActor(), siteID, dotnetcontainer.InspectRequest{
		ApplicationPath: "/",
	})
	if err != nil {
		t.Fatalf("second InspectDotNetContainer: %v", err)
	}
	if second.Summary.TotalCount != 1 {
		t.Fatalf("second snapshot = %+v", second)
	}
	third, err := svc.InspectDotNetContainer(ctx, AdminActor(), siteID, dotnetcontainer.InspectRequest{
		ApplicationPath: "/",
		ContainerType:   dotnetcontainer.ContainerAspNetCore,
	})
	if err != nil {
		t.Fatalf("third InspectDotNetContainer(matching container_type): %v", err)
	}
	if third.Summary.TotalCount != 1 {
		t.Fatalf("third snapshot = %+v", third)
	}
	if got := state.probeCalls.Load(); got != 1 {
		t.Fatalf("probeCalls after cached inspects = %d, want 1 (probe cache must be reused)", got)
	}
	if got := state.coreLayerCalls.Load(); got != 3 {
		t.Fatalf("coreLayerCalls after 3 inspects = %d, want 3", got)
	}

	removedResp, err := svc.RemoveDotNetComponent(ctx, AdminActor(), siteID, dotnetcontainer.RemoveRequest{
		Type:            "endpoint",
		ApplicationPath: "/",
		RoutePattern:    "/api/mutable",
	})
	if err != nil {
		t.Fatalf("RemoveDotNetComponent: %v", err)
	}
	if !removedResp.Removed || removedResp.Summary.TotalCount != 0 {
		t.Fatalf("removed snapshot = %+v", removedResp)
	}
	if got := state.probeCalls.Load(); got != 1 {
		t.Fatalf("probeCalls after RemoveDotNetComponent = %d, want 1", got)
	}

	mismatchOverride, err := svc.InspectDotNetContainer(ctx, AdminActor(), siteID, dotnetcontainer.InspectRequest{
		ApplicationPath: "/",
		ContainerType:   dotnetcontainer.ContainerIIS,
	})
	if err != nil {
		t.Fatalf("InspectDotNetContainer(mismatched container_type override): %v", err)
	}
	if mismatchOverride.Summary.TotalCount != 0 {
		t.Fatalf("mismatch override snapshot = %+v, want empty filtered snapshot", mismatchOverride)
	}
	if got := state.probeCalls.Load(); got != 2 {
		t.Fatalf("probeCalls after different requestedContainer override = %d, want 2", got)
	}

	state.mu.Lock()
	flags := append([]bool(nil), state.probeCacheFlags...)
	state.mu.Unlock()
	if len(flags) != 2 || flags[0] || flags[1] {
		t.Fatalf("probe cache flags = %v, want [false false]", flags)
	}
}

func TestDotNetContainerReprobesOnRestartContainerChangeAndMissingLayer(t *testing.T) {
	ctx := context.Background()
	svc := openAppForJavaGenTest(t)
	state := &dotNetContainerTargetState{
		containerType: dotnetcontainer.ContainerAspNetCore,
		layers:        []string{"aspnet_core"},
		components: map[string][]dotnetcontainer.ComponentEntry{
			dotnetcontainer.InternalAspNetCoreID: {
				{
					Type:              "middleware",
					ApplicationPath:   "/",
					Scope:             "middleware",
					Name:              "CoreGate",
					ClassName:         "Lab.CoreGate",
					AssemblyName:      "Lab",
					AssemblyPath:      `C:\app\Lab.dll`,
					AssemblyOnDisk:    true,
					Declared:          true,
					RuntimeRegistered: true,
					RemovalMode:       dotnetcontainer.RemovalReadonly,
				},
			},
		},
	}
	siteID, fs := newDotNetContainerTargetFixture(t, svc, state)

	initial, err := svc.InspectDotNetContainer(ctx, AdminActor(), siteID, dotnetcontainer.InspectRequest{
		ApplicationPath: "/",
	})
	if err != nil {
		t.Fatalf("initial InspectDotNetContainer: %v", err)
	}
	if initial.ContainerType != dotnetcontainer.ContainerAspNetCore || state.probeCalls.Load() != 1 {
		t.Fatalf("initial = %+v, probeCalls=%d", initial, state.probeCalls.Load())
	}

	fs.SetBootInstanceID("restarted-iis-instance-1")
	state.mu.Lock()
	state.containerType = dotnetcontainer.ContainerIIS
	state.layers = []string{"aspnet_framework"}
	state.components = map[string][]dotnetcontainer.ComponentEntry{
		dotnetcontainer.InternalAspNetFrameworkID: {
			{
				Type:              "http_module",
				ApplicationPath:   "/",
				Scope:             "module",
				Name:              "IisAuthModule",
				ClassName:         "Contoso.IisAuthModule",
				AssemblyName:      "Contoso.Web",
				AssemblyPath:      `C:\inetpub\wwwroot\bin\Contoso.Web.dll`,
				AssemblyOnDisk:    true,
				Declared:          true,
				RuntimeRegistered: true,
				RemovalMode:       dotnetcontainer.RemovalDisable,
			},
		},
	}
	state.mu.Unlock()

	afterSwitch, err := svc.InspectDotNetContainer(ctx, AdminActor(), siteID, dotnetcontainer.InspectRequest{
		ApplicationPath: "/",
	})
	if err != nil {
		t.Fatalf("InspectDotNetContainer after container switch: %v", err)
	}
	if afterSwitch.ContainerType != dotnetcontainer.ContainerIIS || afterSwitch.Summary.HTTPModuleCount != 1 {
		t.Fatalf("afterSwitch = %+v, want iis_aspnet with 1 http_module", afterSwitch)
	}
	if got := state.probeCalls.Load(); got != 2 {
		t.Fatalf("probeCalls after container switch = %d, want 2", got)
	}

	cachedIIS, err := svc.InspectDotNetContainer(ctx, AdminActor(), siteID, dotnetcontainer.InspectRequest{
		ApplicationPath: "/",
	})
	if err != nil || cachedIIS.ContainerType != dotnetcontainer.ContainerIIS {
		t.Fatalf("cachedIIS = %+v, err=%v", cachedIIS, err)
	}
	if got := state.probeCalls.Load(); got != 2 {
		t.Fatalf("probeCalls on cached IIS inspect = %d, want 2", got)
	}

	state.mu.Lock()
	state.failPluginID = dotnetcontainer.InternalAspNetFrameworkID
	state.layers = []string{"aspnet_framework", "mvc"}
	state.components[dotnetcontainer.InternalMVCID] = []dotnetcontainer.ComponentEntry{
		{
			Type:              "mvc_route",
			ApplicationPath:   "/",
			Scope:             "route",
			Name:              "DynamicShellRoute",
			ClassName:         "System.Web.Routing.Route",
			AssemblyName:      "System.Web",
			AssemblyPath:      `C:\Windows\Microsoft.NET\Framework64\v4.0.30319\System.Web.dll`,
			AssemblyOnDisk:    true,
			Declared:          false,
			RuntimeRegistered: true,
			RoutePattern:      "shell/{*cmd}",
			RemovalMode:       dotnetcontainer.RemovalRemove,
		},
	}
	state.mu.Unlock()

	recovered, err := svc.InspectDotNetContainer(ctx, AdminActor(), siteID, dotnetcontainer.InspectRequest{
		ApplicationPath: "/",
	})
	if err != nil {
		t.Fatalf("InspectDotNetContainer recovery after layer failure: %v", err)
	}
	if recovered.Summary.MVCRouteCount != 1 || state.probeCalls.Load() != 3 {
		t.Fatalf("recovered = %+v, probeCalls=%d, want 1 mvc_route and probeCalls=3", recovered.Summary, state.probeCalls.Load())
	}

	svc.mu.Lock()
	if cur := svc.pluginClients[siteID]; cur != nil {
		cur.probedDotNetLayers = []string{"aspnet_framework"}
	}
	svc.mu.Unlock()

	removedMVC, err := svc.RemoveDotNetComponent(ctx, AdminActor(), siteID, dotnetcontainer.RemoveRequest{
		Type:            "mvc_route",
		ApplicationPath: "/",
		Name:            "DynamicShellRoute",
	})
	if err != nil {
		t.Fatalf("RemoveDotNetComponent after missing cached layer: %v", err)
	}
	if !removedMVC.Removed || removedMVC.Summary.MVCRouteCount != 0 {
		t.Fatalf("removedMVC = %+v", removedMVC)
	}
	if got := state.probeCalls.Load(); got != 4 {
		t.Fatalf("probeCalls after RemoveDotNetComponent re-probe = %d, want 4", got)
	}
}
