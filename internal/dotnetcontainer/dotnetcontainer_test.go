package dotnetcontainer

import (
	"bytes"
	"compress/gzip"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestNormalizeApplicationPath(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    string
		wantErr bool
	}{
		{name: "empty", raw: "", want: "/"},
		{name: "root", raw: "/", want: "/"},
		{name: "prefix slash", raw: "app/", want: "/app"},
		{name: "clean duplicate slashes", raw: "//app///sub/", want: "/app/sub"},
		{name: "query", raw: "/app?x=1", wantErr: true},
		{name: "fragment", raw: "/app#x", wantErr: true},
		{name: "backslash", raw: `/app\sub`, wantErr: true},
		{name: "traversal", raw: "/app/../secret", wantErr: true},
		{name: "control character", raw: "/app\nsub", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeApplicationPath(tc.raw)
			if tc.wantErr {
				var containerErr *Error
				if !errors.As(err, &containerErr) || containerErr.Code != "invalid_input" {
					t.Fatalf("NormalizeApplicationPath(%q) error = %v, want invalid_input", tc.raw, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("NormalizeApplicationPath(%q): %v", tc.raw, err)
			}
			if got != tc.want {
				t.Fatalf("NormalizeApplicationPath(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestNormalizeInspectAndRemoveRequests(t *testing.T) {
	inspect, err := NormalizeInspectRequest(InspectRequest{
		ApplicationPath: "app/",
		ContainerType:   " ASPNET_CORE ",
	})
	if err != nil {
		t.Fatalf("NormalizeInspectRequest: %v", err)
	}
	if inspect.ApplicationPath != "/app" || inspect.ContainerType != ContainerAspNetCore {
		t.Fatalf("normalized inspect request = %+v", inspect)
	}
	if _, err := NormalizeInspectRequest(InspectRequest{ContainerType: "tomcat"}); !hasContainerCode(err, "unsupported_container_type") {
		t.Fatalf("unsupported container error = %v", err)
	}

	remove, err := NormalizeRemoveRequest(RemoveRequest{
		Type:            "MVC_ROUTE",
		ApplicationPath: "app/",
		Scope:           "ROUTE",
		RoutePattern:    " api/noone ",
	})
	if err != nil {
		t.Fatalf("NormalizeRemoveRequest: %v", err)
	}
	if remove.Type != componentMVCRoute || remove.ApplicationPath != "/app" || remove.Scope != "route" || remove.RoutePattern != "api/noone" {
		t.Fatalf("normalized remove request = %+v", remove)
	}
	if _, err := NormalizeRemoveRequest(RemoveRequest{Type: "unknown", ApplicationPath: "/"}); !hasContainerCode(err, "invalid_type") {
		t.Fatalf("unknown type error = %v", err)
	}
	if _, err := NormalizeRemoveRequest(RemoveRequest{Type: componentHTTPModule, ApplicationPath: "/", Scope: "invalid", Name: "x"}); !hasContainerCode(err, "invalid_scope") {
		t.Fatalf("invalid scope error = %v", err)
	}
	if _, err := NormalizeRemoveRequest(RemoveRequest{Type: componentEndpoint, ApplicationPath: "/"}); !hasContainerCode(err, "invalid_input") {
		t.Fatalf("missing locator error = %v", err)
	}
	if _, err := NormalizeRemoveRequest(RemoveRequest{
		Type:            componentEndpoint,
		ApplicationPath: "/",
		RoutePattern:    "api/noone",
	}); err != nil {
		t.Fatalf("endpoint route locator should be accepted: %v", err)
	}
	for _, bad := range []RemoveRequest{
		{Type: "http_module\x00", ApplicationPath: "/", Name: "m"},
		{Type: componentHTTPModule, ApplicationPath: "/", Scope: "module\n", Name: "m"},
		{Type: componentHTTPModule, ApplicationPath: "/", Name: "bad\nname"},
		{Type: componentMVCFilter, ApplicationPath: "/", ClassName: "Lab.\x7fFilter"},
		{Type: componentHTTPHandler, ApplicationPath: "/", URLPattern: "/api/../secret"},
		{Type: componentEndpoint, ApplicationPath: "/", RoutePattern: "api/noone?x=1"},
		{Type: componentEndpoint, ApplicationPath: "/", RoutePattern: `api\noone`},
	} {
		if _, err := NormalizeRemoveRequest(bad); !hasContainerCode(err, "invalid_input") {
			t.Fatalf("NormalizeRemoveRequest(%+v) error = %v, want invalid_input", bad, err)
		}
	}
	if got := NormalizeRouteLocator(" /api/mutable "); got != "api/mutable" {
		t.Fatalf("NormalizeRouteLocator = %q, want api/mutable", got)
	}
}

func TestComponentContainerAndLayerMappings(t *testing.T) {
	for _, compType := range SupportedComponentTypes {
		if err := ValidateComponentForContainer(compType, ContainerIIS); err != nil && err.Error() == "" {
			t.Fatalf("unexpected empty error for %s", compType)
		}
	}
	for _, tc := range []struct {
		component string
		container string
		wantErr   bool
	}{
		{component: componentHTTPModule, container: ContainerIIS},
		{component: componentMVCRoute, container: ContainerIIS},
		{component: componentVirtualPath, container: ContainerIIS},
		{component: componentMiddleware, container: ContainerAspNetCore},
		{component: componentEndpoint, container: ContainerAspNetCore},
		{component: componentStartupFilter, container: ContainerAspNetCore},
		{component: componentHTTPModule, container: ContainerAspNetCore, wantErr: true},
		{component: componentEndpoint, container: ContainerIIS, wantErr: true},
		{component: "unknown", container: ContainerIIS, wantErr: true},
	} {
		err := ValidateComponentForContainer(tc.component, tc.container)
		if tc.wantErr && err == nil {
			t.Errorf("ValidateComponentForContainer(%q, %q) succeeded, want error", tc.component, tc.container)
		}
		if !tc.wantErr && err != nil {
			t.Errorf("ValidateComponentForContainer(%q, %q): %v", tc.component, tc.container, err)
		}
	}

	layerCases := map[string]string{
		"probe":            InternalProbePluginID,
		"aspnet_framework": InternalAspNetFrameworkID,
		"mvc":              InternalMVCID,
		"aspnet_core":      InternalAspNetCoreID,
	}
	for layer, want := range layerCases {
		if got := InternalPluginForLayer(layer); got != want {
			t.Errorf("InternalPluginForLayer(%q) = %q, want %q", layer, got, want)
		}
	}
	if got := InternalPluginForLayer("unknown"); got != "" {
		t.Fatalf("InternalPluginForLayer(unknown) = %q", got)
	}
	if !IsInternalPluginID("dotnet.container.mvc") || IsInternalPluginID("dotnet.container") || IsInternalPluginID("java.container.mvc") {
		t.Fatal("IsInternalPluginID boundary mismatch")
	}
	if got := VariantForLayer(InternalAspNetCoreID, ContainerIIS); got != "net8-universal" {
		t.Fatalf("VariantForLayer(aspnet_core) = %q", got)
	}
	if got := VariantForLayer(InternalMVCID, ContainerIIS); got != "net35-universal" {
		t.Fatalf("VariantForLayer(mvc, iis) = %q", got)
	}
	if got := VariantForLayer(InternalMVCID, ContainerAspNetCore); got != "net8-universal" {
		t.Fatalf("VariantForLayer(mvc, core) = %q", got)
	}
	if variant, pluginID := OwningPluginForComponentType(componentEndpoint, ContainerAspNetCore); variant != "net8-universal" || pluginID != InternalAspNetCoreID {
		t.Fatalf("endpoint owner = (%q, %q)", variant, pluginID)
	}
	if got := LayersForContainer(ContainerIIS, true); !reflect.DeepEqual(got, []string{"aspnet_framework", "mvc"}) {
		t.Fatalf("LayersForContainer(iis, mvc) = %v", got)
	}
	if got := LayersForContainer(ContainerAspNetCore, false); !reflect.DeepEqual(got, []string{"aspnet_core"}) {
		t.Fatalf("LayersForContainer(core, no mvc) = %v", got)
	}
}

func TestDecodeResponseDataFormatsAndErrors(t *testing.T) {
	jsonBody := `{"container_type":"aspnet_core","server_info":".NET 8","contexts":[{"application_path":"/app","framework":"ASP.NET Core","attributes":{"env":"lab"}}],"components":[{"id":"endpoint:/app:api","type":"endpoint","application_path":"/app","scope":"endpoint","name":"NoOneEndpoint","class_name":"Lab.Endpoint","route_pattern":"api/noone","http_methods":["POST"],"runtime_registered":true,"assembly_on_disk":true,"assembly_path":"/app/bin/Lab.dll"}]}`
	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	if _, err := gz.Write([]byte(jsonBody)); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}

	resp, err := DecodeResponseData(map[string]any{
		"ok":      "1",
		"z":       "g",
		"removed": "1",
		"d":       compressed.Bytes(),
	}, 37)
	if err != nil {
		t.Fatalf("DecodeResponseData: %v", err)
	}
	if resp.ContainerType != ContainerAspNetCore || resp.ServerInfo != ".NET 8" || !resp.Removed || resp.DurationMS != 37 {
		t.Fatalf("decoded header = %+v", resp)
	}
	if resp.Summary.TotalCount != 1 || resp.Summary.EndpointCount != 1 || resp.Contexts[0].Attributes["env"] != "lab" {
		t.Fatalf("decoded summary = %+v", resp)
	}

	if _, err := DecodeResponseData(map[string]any{
		"ok":             "0",
		"error_code":     "active_connector_component",
		"error_message":  "set force=true",
		"rollback_guide": "restart the host",
	}, 1); !hasContainerCode(err, "active_connector_component") {
		t.Fatalf("business error = %v", err)
	}
	if _, err := DecodeResponseData(map[string]any{"ok": "1", "z": "g", "d": []byte("not-gzip")}, 1); !hasContainerCode(err, "decode_failed") {
		t.Fatalf("broken gzip error = %v", err)
	}
	if _, err := DecodeResponseData(map[string]any{"ok": "1", "d": []byte("{")}, 1); !hasContainerCode(err, "decode_failed") {
		t.Fatalf("invalid JSON error = %v", err)
	}
}

func TestAnalyzeAndSummarizeAnomalies(t *testing.T) {
	raw := &SnapshotResponse{
		ContainerType: ContainerAspNetCore,
		Contexts: []ContextInfo{
			{ApplicationPath: "/app", Framework: "ASP.NET Core"},
			{ApplicationPath: "/"},
		},
		Components: []ComponentEntry{
			{
				Type:              componentEndpoint,
				Name:              "normal",
				ClassName:         "Lab.NormalEndpoint",
				AssemblyName:      "Lab",
				AssemblyPath:      "/app/bin/Lab.dll",
				AssemblyOnDisk:    true,
				Declared:          true,
				RuntimeRegistered: true,
				RoutePattern:      "api/noone",
				ApplicationPath:   "/app",
			},
			{
				Type:              componentEndpoint,
				Name:              "dynamic",
				ClassName:         "Lab.DynamicEndpoint",
				AssemblyName:      "DynamicAssembly",
				RuntimeRegistered: true,
				IsDynamic:         true,
				ActiveEndpoint:    true,
				RoutePattern:      "api/{*path}",
				ApplicationPath:   "/app",
			},
			{
				Type:              componentMiddleware,
				Name:              "runtime",
				ClassName:         "Lab.RuntimeMiddleware",
				RuntimeRegistered: true,
				RemovalMode:       RemovalDisable,
				ApplicationPath:   "/app",
			},
		},
	}

	got := AnalyzeAndSummarize(raw)
	if got.Summary.TotalCount != 3 || got.Summary.EndpointCount != 2 || got.Summary.MiddlewareCount != 1 {
		t.Fatalf("summary = %+v", got.Summary)
	}
	if got.Contexts[0].ApplicationPath != "/" || got.Contexts[1].ApplicationPath != "/app" {
		t.Fatalf("contexts not sorted: %+v", got.Contexts)
	}
	if got.Components[0].Type != componentMiddleware {
		t.Fatalf("components not sorted by type/order/name: %+v", got.Components)
	}
	normal := findComponent(got.Components, "normal")
	if normal.Suspicious {
		t.Fatalf("normal component flagged: %+v", normal)
	}
	dynamic := findComponent(got.Components, "dynamic")
	assertReasons(t, dynamic.AnomalyReasons,
		"no_assembly_on_disk",
		"missing_code_source",
		"dynamic_assembly",
		"undeclared_runtime_endpoint",
		"wildcard_route",
		"active_connector_component",
	)
	middleware := findComponent(got.Components, "runtime")
	assertReasons(t, middleware.AnomalyReasons,
		"no_assembly_on_disk",
		"undeclared_runtime_middleware",
	)
	if got.Summary.SuspiciousCount != 2 {
		t.Fatalf("suspicious_count = %d, want 2", got.Summary.SuspiciousCount)
	}
}

func TestMergeAndFilterSnapshots(t *testing.T) {
	primary := &SnapshotResponse{
		ContainerType: ContainerAspNetCore,
		ServerInfo:    ".NET 8",
		DurationMS:    10,
		Contexts:      []ContextInfo{{ApplicationPath: "/app", State: "running"}},
		Components: []ComponentEntry{{
			ID:              "endpoint:/app:noone",
			Type:            componentEndpoint,
			ApplicationPath: "/app",
			Scope:           "endpoint",
			Name:            "NoOneEndpoint",
			ClassName:       "Lab.Endpoint",
			RoutePattern:    "api/noone",
			HTTPMethods:     []string{"POST"},
			AssemblyOnDisk:  true,
			AssemblyPath:    "/app/bin/Lab.dll",
		}},
	}
	extra := &SnapshotResponse{
		ContainerType: ContainerAspNetCore,
		DurationMS:    5,
		Contexts:      []ContextInfo{{ApplicationPath: "/app/", DisplayName: "Lab"}},
		Components: []ComponentEntry{{
			Type:              componentEndpoint,
			ApplicationPath:   "/app",
			Scope:             "endpoint",
			Name:              "NoOneEndpoint",
			ClassName:         "Lab.Endpoint",
			RoutePattern:      "api/noone",
			HTTPMethods:       []string{"POST", "GET"},
			RuntimeRegistered: true,
			ActiveEndpoint:    true,
			AssemblyOnDisk:    true,
			AssemblyPath:      "/app/bin/Lab.dll",
		}},
	}
	other := &SnapshotResponse{
		Contexts: []ContextInfo{{ApplicationPath: "/other"}},
		Components: []ComponentEntry{{
			Type:              componentMiddleware,
			ApplicationPath:   "/other",
			Name:              "Other",
			ClassName:         "Lab.Other",
			RuntimeRegistered: true,
			RemovalMode:       RemovalDisable,
		}},
	}

	merged := MergeSnapshots(primary, extra, other)
	if merged.DurationMS != 15 || merged.Summary.ContextCount != 2 || merged.Summary.TotalCount != 2 {
		t.Fatalf("merged = %+v", merged)
	}
	if merged.Contexts[0].DisplayName != "Lab" || merged.Contexts[0].State != "running" {
		t.Fatalf("merged context lost enrichment: %+v", merged.Contexts[0])
	}
	if len(merged.Components[0].HTTPMethods) != 2 || !merged.Components[0].RuntimeRegistered || !merged.Components[0].ActiveEndpoint {
		t.Fatalf("merged component lost enrichment: %+v", merged.Components[0])
	}

	filtered := FilterSnapshot(merged, "app/", "aspnet-core")
	if filtered.Summary.ContextCount != 1 || filtered.Summary.TotalCount != 1 || filtered.Components[0].ApplicationPath != "/app" {
		t.Fatalf("filtered snapshot = %+v", filtered)
	}
	mismatch := FilterSnapshot(merged, "/app", ContainerIIS)
	if mismatch.Summary.TotalCount != 0 || len(mismatch.Components) != 0 || len(mismatch.Contexts) != 0 {
		t.Fatalf("container mismatch filter = %+v", mismatch)
	}
}

func TestAnalyzeDeduplicatesAndNormalizesComponentIDs(t *testing.T) {
	raw := &SnapshotResponse{
		ContainerType: ContainerIIS,
		Components: []ComponentEntry{
			{ID: "dup", Type: componentHTTPModule, ApplicationPath: "app/", Scope: "module", Name: "a"},
			{ID: "dup", Type: componentHTTPModule, ApplicationPath: "/app", Scope: "module", Name: "b"},
			{Type: componentHTTPHandler, ApplicationPath: "/app", Scope: "handler", Name: "route", URLPattern: "/api/noone"},
		},
	}
	got := AnalyzeAndSummarize(raw)
	ids := map[string]int{}
	for _, component := range got.Components {
		ids[component.ID]++
	}
	if ids["dup"] != 1 || ids["dup#1"] != 1 {
		t.Fatalf("duplicate IDs were not made unique: %v", ids)
	}
	for _, component := range got.Components {
		if component.Type == componentHTTPHandler && component.RoutePattern != "/api/noone" {
			t.Fatalf("URL pattern was not copied to route_pattern: %+v", component)
		}
	}
}

func hasContainerCode(err error, code string) bool {
	var containerErr *Error
	return errors.As(err, &containerErr) && containerErr.Code == code
}

func findComponent(components []ComponentEntry, name string) ComponentEntry {
	for _, component := range components {
		if component.Name == name {
			return component
		}
	}
	return ComponentEntry{}
}

func assertReasons(t *testing.T, got []string, want ...string) {
	t.Helper()
	joined := strings.Join(got, ",")
	for _, reason := range want {
		if !strings.Contains(","+joined+",", ","+reason+",") {
			t.Errorf("anomaly reasons %v missing %q", got, reason)
		}
	}
}
