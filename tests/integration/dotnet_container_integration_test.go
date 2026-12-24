package integration_test

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/builder/hooks"
	"noone/internal/comm/envelope"
	"noone/internal/comm/traffic"
	"noone/internal/dotnetcontainer"
	"noone/internal/dotnetgen"
)

const dotNetContainerIntegrationPSK = "9a8b7c6d5e4f30211234567890abcdef9a8b7c6d5e4f30211234567890abcdef"

const dotNetContainerHostProgram = `using System;
using System.Collections.Generic;
using System.IO;
using System.Linq;
using System.Threading;
using System.Threading.Tasks;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Hosting;
using Microsoft.AspNetCore.Hosting.Server;
using Microsoft.AspNetCore.Hosting.Server.Features;
using Microsoft.AspNetCore.Http;
using Microsoft.AspNetCore.Mvc;
using Microsoft.AspNetCore.Mvc.Infrastructure;
using Microsoft.AspNetCore.Mvc.Filters;
using Microsoft.AspNetCore.Routing;
using Microsoft.AspNetCore.Routing.Patterns;
using Microsoft.Extensions.DependencyInjection;
using Microsoft.Extensions.Hosting;
using Microsoft.Extensions.Logging;
using Microsoft.Extensions.Primitives;
using NoOne.Management;

namespace DotNetContainerHostApp
{
    public sealed class MutableEndpointDataSource : EndpointDataSource
    {
        private readonly object sync = new object();
        private readonly List<Endpoint> endpoints = new List<Endpoint>();
        private CancellationTokenSource changed = new CancellationTokenSource();

        public MutableEndpointDataSource()
        {
            Add("MutableEndpoint", "api/mutable");
        }

        public override IReadOnlyList<Endpoint> Endpoints
        {
            get
            {
                lock (sync) return endpoints.ToArray();
            }
        }

        public override IChangeToken GetChangeToken()
        {
            lock (sync) return new CancellationChangeToken(changed.Token);
        }

        private void Add(string name, string pattern)
        {
            RouteEndpointBuilder builder = new RouteEndpointBuilder(
                context => Task.CompletedTask,
                RoutePatternFactory.Parse(pattern),
                0);
            builder.DisplayName = name;
            builder.Metadata.Add(new HttpMethodMetadata(new string[] { "POST" }));
            lock (sync) endpoints.Add(builder.Build());
        }

        public bool Remove(string name)
        {
            lock (sync)
            {
                int removed = endpoints.RemoveAll(endpoint =>
                    string.Equals(endpoint.DisplayName, name, StringComparison.Ordinal));
                if (removed == 0) return false;
                CancellationTokenSource previous = changed;
                changed = new CancellationTokenSource();
                previous.Cancel();
                previous.Dispose();
                return true;
            }
        }
    }

    public sealed class LabMiddleware
    {
        public bool Enabled { get; set; } = true;
        public string DisplayName
        {
            get { return "LabManagedMiddleware"; }
        }
        public string ClassName
        {
            get { return GetType().FullName; }
        }
        public string RemovalMode
        {
            get { return "disable"; }
        }
    }

    public sealed class LabManualMiddleware
    {
        public bool Enabled { get; set; } = true;
        public string DisplayName
        {
            get { return "LabManualMiddleware"; }
        }
        public string ClassName
        {
            get { return GetType().FullName; }
        }
        public string RemovalMode
        {
            get { return "disable"; }
        }
    }

    public sealed class LabFilter : IAsyncActionFilter
    {
        public Task OnActionExecutionAsync(ActionExecutingContext context, ActionExecutionDelegate next)
        {
            return next();
        }
    }

    public sealed class LabStartupFilter : IStartupFilter
    {
        public string DisplayName
        {
            get { return "LabStartupFilter"; }
        }
        public string RemovalMode
        {
            get { return "readonly"; }
        }
        public Action<IApplicationBuilder> Configure(Action<IApplicationBuilder> next)
        {
            return next;
        }
    }

    [ApiController]
    [Route("api/lab")]
    public sealed class LabController : ControllerBase
    {
        [HttpPost]
        public IActionResult Probe()
        {
            return new EmptyResult();
        }
    }

    public static class Program
    {
        private static int BusinessHits;

        public static async Task Main(string[] args)
        {
            Environment.CurrentDirectory = AppContext.BaseDirectory;

            var middleware = new LabMiddleware();
            NoOneManagementExtensions.RegisterManagedContainerComponent(middleware);
            NoOneManagementExtensions.RegisterContainerComponent(new LabManualMiddleware());
            NoOneManagementExtensions.RegisterContainerComponent(new LabStartupFilter());
            var endpointSource = new MutableEndpointDataSource();
            NoOneManagementExtensions.RegisterManagedContainerComponent(endpointSource);

            var builder = WebApplication.CreateBuilder(args);
            builder.Logging.ClearProviders();
            builder.WebHost.UseUrls("http://127.0.0.1:0");
            builder.Services.AddSingleton<EndpointDataSource>(endpointSource);
            builder.Services
                .AddControllers(options => options.Filters.Add(new LabFilter()))
                .AddApplicationPart(typeof(LabController).Assembly);
            var app = builder.Build();
            app.UseWebSockets();

            RequestDelegate business = async context =>
            {
                string path = context.Request.Path.Value ?? "";
                if (string.Equals(path, "/__state", StringComparison.Ordinal))
                {
                    context.Response.ContentType = "text/plain";
                    await context.Response.WriteAsync(middleware.Enabled ? "enabled" : "disabled");
                    return;
                }
                if (string.Equals(path, "/__actions", StringComparison.Ordinal))
                {
                    IActionDescriptorCollectionProvider provider =
                        context.RequestServices.GetService<IActionDescriptorCollectionProvider>();
                    context.Response.ContentType = "text/plain";
                    await context.Response.WriteAsync(
                        (provider == null ? -1 : provider.ActionDescriptors.Items.Count).ToString());
                    return;
                }
                if (string.Equals(path, "/__business_hits", StringComparison.Ordinal))
                {
                    context.Response.ContentType = "text/plain";
                    await context.Response.WriteAsync(Volatile.Read(ref BusinessHits).ToString());
                    return;
                }
                Interlocked.Increment(ref BusinessHits);
                context.Response.ContentType = "application/json; charset=utf-8";
                await context.Response.WriteAsync("{\"business_ok\":true}");
            };
            RequestDelegate pipeline =
                DotNetContainerHostApp.Generated.DotNetGeneratedMiddleware.Register(business);
            app.Run(pipeline);

            await app.StartAsync();
            var address = app.Services
                .GetRequiredService<IServer>()
                .Features
                .Get<IServerAddressesFeature>()
                .Addresses
                .First();
            Console.WriteLine("READY:" + address);
            Console.Out.Flush();
            await app.WaitForShutdownAsync();
        }
    }
}
`

const dotNetContainerHostProject = `<Project Sdk="Microsoft.NET.Sdk.Web">
  <PropertyGroup>
    <TargetFramework>net8.0</TargetFramework>
    <AssemblyName>RequestDelegateHost</AssemblyName>
    <Nullable>disable</Nullable>
    <ImplicitUsings>disable</ImplicitUsings>
  </PropertyGroup>
</Project>
`

func TestDotNetContainerPluginArtifactsIntegration(t *testing.T) {
	pluginIDs := []string{
		dotnetcontainer.InternalProbePluginID,
		dotnetcontainer.InternalAspNetFrameworkID,
		dotnetcontainer.InternalMVCID,
		dotnetcontainer.InternalAspNetCoreID,
	}
	for _, pluginID := range pluginIDs {
		for _, variantID := range []string{"net35-universal", "net8-universal"} {
			resolved, err := assets.ResolvePluginVariantByID(pluginID, "dotnet", variantID)
			if err != nil {
				t.Fatalf("ResolvePluginVariantByID(%s, %s): %v", pluginID, variantID, err)
			}
			if len(resolved.Payload) == 0 || resolved.Spec.Entry == "" {
				t.Fatalf("plugin %s variant %s has empty payload or entry", pluginID, variantID)
			}
		}
	}
}

func TestDotNetContainerAspNetCoreHostIntegration(t *testing.T) {
	ctx, dotnetBin := prepareDotNetRequestDelegateIntegration(t)
	root := repoRoot(t)
	hostDLL, hostEnv := buildAndPrepareDotNetContainerHost(t, ctx, dotnetBin, root)
	baseURL, logs := startDotNetRequestDelegateHost(t, ctx, dotnetBin, hostDLL, hostEnv)
	if actions := readDotNetContainerActions(t, baseURL); actions < 1 {
		t.Fatalf("ASP.NET Core host discovered %d MVC actions, want at least 1\n%s", actions, logs.String())
	}

	env := newTestEnv(t)
	actor := app.AdminActor()
	site, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
		Name:    "ASP.NET Core dotnet.container integration",
		Runtime: "dotnet",
		PSKHex:  dotNetContainerIntegrationPSK,
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	endpoint := baseURL + "/api/generated"
	if _, err := env.svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &endpoint}); err != nil {
		t.Fatalf("UpdateSite: %v", err)
	}
	if _, err := env.svc.ConnectSite(ctx, actor, site.ID); err != nil {
		t.Fatalf("ConnectSite: %v\n%s", err, logs.String())
	}
	assertDotNetBusinessOK(t, baseURL)
	if state := readDotNetContainerState(t, baseURL); state != "enabled" {
		t.Fatalf("initial managed middleware state = %q, want enabled", state)
	}

	inspect, err := env.svc.InspectDotNetContainer(ctx, actor, site.ID, dotnetcontainer.InspectRequest{})
	if err != nil {
		t.Fatalf("InspectDotNetContainer: %v\n%s", err, logs.String())
	}
	if inspect.ContainerType != dotnetcontainer.ContainerAspNetCore {
		t.Fatalf("container_type = %q, want %q", inspect.ContainerType, dotnetcontainer.ContainerAspNetCore)
	}
	managedMiddleware := assertDotNetComponent(t, inspect, func(comp dotnetcontainer.ComponentEntry) bool {
		return comp.Type == "middleware" && comp.Name == "LabManagedMiddleware"
	}, "managed middleware")
	if !managedMiddleware.ActiveEndpoint {
		t.Fatalf("managed middleware active_endpoint = false: %+v", managedMiddleware)
	}
	generatedMiddleware := assertDotNetComponent(t, inspect, func(comp dotnetcontainer.ComponentEntry) bool {
		return comp.Type == "middleware" && comp.Name == "DotNetGeneratedMiddleware"
	}, "generated advanced middleware")
	if !generatedMiddleware.ActiveEndpoint {
		t.Fatalf("generated middleware active_endpoint = false: %+v", generatedMiddleware)
	}
	manualMiddleware := assertDotNetComponent(t, inspect, func(comp dotnetcontainer.ComponentEntry) bool {
		return comp.Type == "middleware" && comp.Name == "LabManualMiddleware"
	}, "manual middleware")
	if manualMiddleware.ActiveEndpoint {
		t.Fatalf("manual registration active_endpoint = true: %+v", manualMiddleware)
	}
	assertDotNetComponent(t, inspect, func(comp dotnetcontainer.ComponentEntry) bool {
		return comp.Type == "mvc_controller" && strings.Contains(comp.ClassName, "LabController")
	}, "MVC controller")
	assertDotNetComponent(t, inspect, func(comp dotnetcontainer.ComponentEntry) bool {
		return comp.Type == "mvc_filter" && strings.Contains(comp.ClassName, "LabFilter")
	}, "MVC filter")
	startupFilter := assertDotNetComponent(t, inspect, func(comp dotnetcontainer.ComponentEntry) bool {
		return comp.Type == "startup_filter" && comp.Name == "LabStartupFilter"
	}, "startup filter")
	if startupFilter.ActiveEndpoint {
		t.Fatalf("ordinary startup filter active_endpoint = true: %+v", startupFilter)
	}
	endpointComponent := assertDotNetComponent(t, inspect, func(comp dotnetcontainer.ComponentEntry) bool {
		return comp.Type == "endpoint" && comp.RoutePattern == "api/mutable"
	}, "mutable endpoint")
	if !endpointComponent.ActiveEndpoint {
		t.Fatalf("managed endpoint active_endpoint = false: %+v", endpointComponent)
	}

	pluginList, err := env.svc.ListSitePlugins(ctx, actor, site.ID)
	if err != nil {
		t.Fatalf("ListSitePlugins: %v\n%s", err, logs.String())
	}
	publicContainerFound := false
	for _, builtin := range pluginList.Builtins {
		if builtin.PluginID == dotnetcontainer.PluginID && builtin.Supported && builtin.Loaded {
			publicContainerFound = true
		}
	}
	if !publicContainerFound {
		t.Fatalf("public %s builtin missing from ListSitePlugins: %+v", dotnetcontainer.PluginID, pluginList.Builtins)
	}
	for _, plugin := range pluginList.Plugins {
		if dotnetcontainer.IsInternalPluginID(plugin.PluginID) {
			t.Fatalf("internal dotnet.container layer leaked into plugin list: %+v", plugin)
		}
	}

	_, err = env.svc.RemoveDotNetComponent(ctx, actor, site.ID, dotnetcontainer.RemoveRequest{
		Type:            "endpoint",
		ApplicationPath: "/",
		RoutePattern:    "api/mutable",
	})
	var activeErr *dotnetcontainer.Error
	if !errors.As(err, &activeErr) || activeErr.Code != "active_connector_component" {
		t.Fatalf("active endpoint removal without force = %v, want active_connector_component", err)
	}
	if strings.TrimSpace(activeErr.RollbackGuide) == "" {
		t.Fatal("active endpoint rejection omitted rollback_guide")
	}
	_, err = env.svc.RemoveDotNetComponent(ctx, actor, site.ID, dotnetcontainer.RemoveRequest{
		Type:            "middleware",
		ApplicationPath: "/",
		Name:            "DotNetGeneratedMiddleware",
	})
	if !errors.As(err, &activeErr) || activeErr.Code != "active_connector_component" {
		t.Fatalf("active generated middleware removal without force = %v, want active_connector_component", err)
	}

	removedEndpoint, err := env.svc.RemoveDotNetComponent(ctx, actor, site.ID, dotnetcontainer.RemoveRequest{
		Type:            "endpoint",
		ApplicationPath: "/",
		RoutePattern:    "api/mutable",
		Force:           true,
	})
	if err != nil {
		t.Fatalf("RemoveDotNetComponent(endpoint, force): %v", err)
	}
	if !removedEndpoint.Removed {
		t.Fatal("endpoint removal returned removed=false")
	}
	if hasDotNetComponent(removedEndpoint, func(comp dotnetcontainer.ComponentEntry) bool {
		return comp.Type == "endpoint" && comp.RoutePattern == "api/mutable"
	}) {
		t.Fatalf("mutable endpoint remained after removal: %+v", removedEndpoint.Components)
	}

	removedMiddleware, err := env.svc.RemoveDotNetComponent(ctx, actor, site.ID, dotnetcontainer.RemoveRequest{
		Type:            "middleware",
		ApplicationPath: "/",
		Name:            "LabManagedMiddleware",
		Force:           true,
	})
	if err != nil {
		t.Fatalf("RemoveDotNetComponent(middleware, force): %v", err)
	}
	if !removedMiddleware.Removed {
		t.Fatal("middleware disable returned removed=false")
	}
	if state := readDotNetContainerState(t, baseURL); state != "disabled" {
		t.Fatalf("managed middleware state after disable = %q, want disabled", state)
	}

	_, err = env.svc.RemoveDotNetComponent(ctx, actor, site.ID, dotnetcontainer.RemoveRequest{
		Type:            "mvc_controller",
		ApplicationPath: "/",
		ClassName:       "DotNetContainerHostApp.LabController",
	})
	var immutableErr *dotnetcontainer.Error
	if !errors.As(err, &immutableErr) || immutableErr.Code != "immutable_component" {
		t.Fatalf("MVC controller removal = %v, want immutable_component", err)
	}
	if strings.TrimSpace(immutableErr.RollbackGuide) == "" {
		t.Fatal("immutable component rejection omitted rollback_guide")
	}

	_, err = env.svc.RemoveDotNetComponent(ctx, actor, site.ID, dotnetcontainer.RemoveRequest{
		Type:            "startup_filter",
		ApplicationPath: "/",
		ClassName:       "DotNetContainerHostApp.LabStartupFilter",
	})
	if !errors.As(err, &immutableErr) || immutableErr.Code != "immutable_component" {
		t.Fatalf("startup filter removal = %v, want immutable_component", err)
	}

	beforeBusinessHits := readDotNetBusinessHits(t, baseURL)
	removedGenerated, err := env.svc.RemoveDotNetComponent(ctx, actor, site.ID, dotnetcontainer.RemoveRequest{
		Type:            "middleware",
		ApplicationPath: "/",
		Name:            "DotNetGeneratedMiddleware",
		Force:           true,
	})
	if err != nil {
		t.Fatalf("RemoveDotNetComponent(generated middleware, force): %v", err)
	}
	if !removedGenerated.Removed {
		t.Fatal("generated middleware disable returned removed=false")
	}
	if hasDotNetComponent(removedGenerated, func(comp dotnetcontainer.ComponentEntry) bool {
		return comp.Type == "middleware" && comp.Name == "DotNetGeneratedMiddleware"
	}) {
		t.Fatalf("generated middleware remained registered after removal: %+v", removedGenerated.Components)
	}
	_, err = env.svc.InspectDotNetContainer(ctx, actor, site.ID, dotnetcontainer.InspectRequest{})
	if err == nil {
		t.Fatal("disabled generated middleware still handled the connector endpoint")
	}
	afterBusinessHits := readDotNetBusinessHits(t, baseURL)
	if afterBusinessHits <= beforeBusinessHits {
		t.Fatalf("disabled generated middleware routed %d new requests to business, want > 0", afterBusinessHits-beforeBusinessHits)
	}
}

func buildAndPrepareDotNetContainerHost(
	t *testing.T,
	ctx context.Context,
	dotnetBin string,
	root string,
) (string, []string) {
	t.Helper()
	pskBytes, err := hex.DecodeString(dotNetContainerIntegrationPSK)
	if err != nil {
		t.Fatalf("decode PSK: %v", err)
	}
	siteBaseID, err := envelope.DefaultSiteBaseID(pskBytes)
	if err != nil {
		t.Fatalf("derive site base ID: %v", err)
	}
	generated, err := dotnetgen.Generate(dotnetgen.GenerateRequest{
		PSKHex:         dotNetContainerIntegrationPSK,
		KeyTag:         "dotnet-container-integration",
		SiteBaseIDHex:  hex.EncodeToString(siteBaseID[:]),
		TrafficProfile: traffic.DefaultTrafficProfile(),
		Options: &hooks.DotNetOptions{
			Mode:          dotnetgen.ModeAdvanced,
			Container:     dotnetgen.ContainerASPNETCore,
			Component:     dotnetgen.ComponentMiddleware,
			TargetVersion: hooks.DotNetTargetNet8,
			URLPattern:    "/api/generated",
			RoutePattern:  "/api/generated",
			HTTPMethods:   []string{"POST"},
			Namespace:     "DotNetContainerHostApp.Generated",
			ClassName:     "DotNetGeneratedMiddleware",
			AssemblyName:  "DotNetGeneratedMiddleware",
		},
	})
	if err != nil {
		t.Fatalf("generate ASP.NET Core middleware: %v", err)
	}
	hostFiles := map[string]string{
		"RequestDelegateHost.csproj": dotNetContainerHostProject,
		"Program.cs":                 dotNetContainerHostProgram,
	}
	for _, artifact := range generated.Artifacts {
		if artifact.Filename == "GeneratedComponent.cs" || artifact.Filename == "ConnectorRuntime.cs" {
			hostFiles[artifact.Filename] = artifact.Content
		}
	}
	if len(hostFiles) != 4 {
		t.Fatalf("generated host sources missing artifacts: %v", hostFiles)
	}
	hostDLL := buildDotNetRequestDelegateHost(t, ctx, dotnetBin, hostFiles)

	connectorProjects, err := filepath.Glob(filepath.Join(root, "connectors", "dotnet", "*ConnectorModern.csproj"))
	if err != nil || len(connectorProjects) != 1 {
		t.Fatalf("locate modern .NET connector project: files=%v err=%v", connectorProjects, err)
	}
	connectorOut := t.TempDir()
	build := exec.CommandContext(
		ctx,
		dotnetBin,
		"build",
		connectorProjects[0],
		"-c", "Release",
		"-o", connectorOut,
		"--nologo",
		"-v", "quiet",
	)
	if output, buildErr := build.CombinedOutput(); buildErr != nil {
		t.Fatalf("build modern .NET connector: %v\n%s", buildErr, output)
	}
	connectorFiles, err := filepath.Glob(filepath.Join(connectorOut, "*Connector_net8.dll"))
	if err != nil || len(connectorFiles) != 1 {
		t.Fatalf("locate built modern connector: files=%v err=%v", connectorFiles, err)
	}
	connectorBytes, err := os.ReadFile(connectorFiles[0])
	if err != nil {
		t.Fatalf("read built modern connector: %v", err)
	}
	if err := os.WriteFile(
		filepath.Join(filepath.Dir(hostDLL), filepath.Base(connectorFiles[0])),
		connectorBytes,
		0o600,
	); err != nil {
		t.Fatalf("copy modern connector beside host: %v", err)
	}

	hostEnv := []string{
		"NOONE_PSK_HEX=" + dotNetContainerIntegrationPSK,
		"NOONE_SITE_BASE_ID_HEX=" + hex.EncodeToString(siteBaseID[:]),
	}
	return hostDLL, hostEnv
}

func readDotNetContainerState(t *testing.T, baseURL string) string {
	t.Helper()
	client := &http.Client{Timeout: javaMatrixExecTimeout}
	resp, err := client.Get(baseURL + "/__state")
	if err != nil {
		t.Fatalf("read managed middleware state: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read managed middleware state body: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("managed middleware state status = %d body=%q", resp.StatusCode, string(body))
	}
	return strings.TrimSpace(string(body))
}

func assertDotNetBusinessOK(t *testing.T, baseURL string) {
	t.Helper()
	client := &http.Client{Timeout: javaMatrixExecTimeout}
	resp, err := client.Get(baseURL + "/business")
	if err != nil {
		t.Fatalf("GET /business: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read /business body: %v", err)
	}
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"business_ok":true`) {
		t.Fatalf("/business status=%d body=%q, want HTTP 200 business response", resp.StatusCode, string(body))
	}
}

func readDotNetBusinessHits(t *testing.T, baseURL string) int {
	t.Helper()
	client := &http.Client{Timeout: javaMatrixExecTimeout}
	resp, err := client.Get(baseURL + "/__business_hits")
	if err != nil {
		t.Fatalf("GET /__business_hits: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read /__business_hits body: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/__business_hits status=%d body=%q", resp.StatusCode, string(body))
	}
	var hits int
	if _, err := fmt.Sscan(strings.TrimSpace(string(body)), &hits); err != nil {
		t.Fatalf("parse business hit count %q: %v", strings.TrimSpace(string(body)), err)
	}
	return hits
}

func readDotNetContainerActions(t *testing.T, baseURL string) int {
	t.Helper()
	client := &http.Client{Timeout: javaMatrixExecTimeout}
	resp, err := client.Get(baseURL + "/__actions")
	if err != nil {
		t.Fatalf("read MVC action count: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read MVC action count body: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("MVC action count status = %d body=%q", resp.StatusCode, string(body))
	}
	var count int
	if _, err := fmt.Sscan(strings.TrimSpace(string(body)), &count); err != nil {
		t.Fatalf("parse MVC action count %q: %v", strings.TrimSpace(string(body)), err)
	}
	return count
}

func hasDotNetComponent(
	snapshot *dotnetcontainer.SnapshotResponse,
	match func(dotnetcontainer.ComponentEntry) bool,
) bool {
	return slices.ContainsFunc(snapshot.Components, match)
}

func assertDotNetComponent(
	t *testing.T,
	snapshot *dotnetcontainer.SnapshotResponse,
	match func(dotnetcontainer.ComponentEntry) bool,
	label string,
) dotnetcontainer.ComponentEntry {
	t.Helper()
	for _, component := range snapshot.Components {
		if match(component) {
			return component
		}
	}
	t.Fatalf("%s missing from snapshot (%d components): %+v", label, len(snapshot.Components), snapshot.Components)
	return dotnetcontainer.ComponentEntry{}
}
