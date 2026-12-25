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

    public sealed class LabSwitchableFilter : IAsyncActionFilter
    {
        private static volatile bool enabled = true;
        public LabSwitchableFilter()
        {
            NoOneManagementExtensions.RegisterContainerComponent(this);
        }
        public string DisplayName { get { return "LabSwitchableFilter"; } }
        public string ClassName { get { return GetType().FullName; } }
        public string RemovalMode { get { return "disable"; } }
        public bool Enabled { get { return enabled; } set { enabled = value; } }
        public Task OnActionExecutionAsync(ActionExecutingContext context, ActionExecutionDelegate next)
        {
            if (enabled) context.HttpContext.Response.Headers["X-Lab-Switchable-Filter"] = "active";
            return next();
        }
    }

    public sealed class HostDIStartupFilter : IStartupFilter
    {
        public Action<IApplicationBuilder> Configure(Action<IApplicationBuilder> next)
        {
            return next;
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
            builder.Services.AddSingleton<IStartupFilter, HostDIStartupFilter>();
            builder.Services
                .AddControllers(options =>
                {
                    options.Filters.Add(new LabFilter());
                    options.Filters.Add(new LabSwitchableFilter());
                })
                .AddApplicationPart(typeof(LabController).Assembly);
            var app = builder.Build();
            app.UseWebSockets();
            app.Use(next => DotNetContainerHostApp.Generated.DotNetGeneratedMiddleware.Register(next));
            app.UseRouting();
            app.MapControllers();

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
            app.MapFallback(business);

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
	bakedFilter := assertDotNetComponent(t, inspect, func(comp dotnetcontainer.ComponentEntry) bool {
		return comp.Type == "mvc_filter" && strings.Contains(comp.ClassName, "LabFilter")
	}, "MVC filter")
	if bakedFilter.RemovalMode != dotnetcontainer.RemovalReadonly {
		t.Fatalf("baked MVC filter removal_mode = %q, want readonly", bakedFilter.RemovalMode)
	}
	switchableFilter := assertDotNetComponent(t, inspect, func(comp dotnetcontainer.ComponentEntry) bool {
		return comp.Type == "mvc_filter" && strings.Contains(comp.ClassName, "LabSwitchableFilter")
	}, "switchable MVC filter")
	if switchableFilter.RemovalMode != dotnetcontainer.RemovalDisable {
		t.Fatalf("switchable MVC filter removal_mode = %q, want disable", switchableFilter.RemovalMode)
	}
	assertDotNetComponent(t, inspect, func(comp dotnetcontainer.ComponentEntry) bool {
		return comp.Type == "startup_filter" && strings.Contains(comp.ClassName, "HostDIStartupFilter")
	}, "DI-registered startup filter")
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
	if !slices.Contains(endpointComponent.AnomalyReasons, "undeclared_runtime_endpoint") {
		t.Fatalf("mutable runtime endpoint missing undeclared_runtime_endpoint anomaly: %+v", endpointComponent.AnomalyReasons)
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
		RoutePattern:    "/api/mutable",
		Force:           true,
	})
	if err != nil {
		t.Fatalf("RemoveDotNetComponent(endpoint with leading slash, force): %v", err)
	}
	if !removedEndpoint.Removed {
		t.Fatal("endpoint removal returned removed=false")
	}
	if hasDotNetComponent(removedEndpoint, func(comp dotnetcontainer.ComponentEntry) bool {
		return comp.Type == "endpoint" && comp.RoutePattern == "api/mutable"
	}) {
		t.Fatalf("mutable endpoint remained after removal: %+v", removedEndpoint.Components)
	}

	if hdr := postDotNetLabControllerHeader(t, baseURL, "X-Lab-Switchable-Filter"); hdr != "active" {
		t.Fatalf("switchable filter header before disable = %q, want active", hdr)
	}
	removedFilter, err := env.svc.RemoveDotNetComponent(ctx, actor, site.ID, dotnetcontainer.RemoveRequest{
		Type:            "mvc_filter",
		ApplicationPath: "/",
		ClassName:       "DotNetContainerHostApp.LabSwitchableFilter",
	})
	if err != nil {
		t.Fatalf("RemoveDotNetComponent(LabSwitchableFilter): %v", err)
	}
	if !removedFilter.Removed || hasDotNetComponent(removedFilter, func(comp dotnetcontainer.ComponentEntry) bool {
		return comp.Type == "mvc_filter" && strings.Contains(comp.ClassName, "LabSwitchableFilter")
	}) {
		t.Fatalf("switchable MVC filter remained after disable: %+v", removedFilter.Components)
	}
	if hdr := postDotNetLabControllerHeader(t, baseURL, "X-Lab-Switchable-Filter"); hdr != "" {
		t.Fatalf("switchable filter header after disable = %q, want empty", hdr)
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
			Packer:        dotnetgen.PackerCS,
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
	if len(generated.Artifacts) != 1 {
		t.Fatalf("expected 1 single self-contained artifact, got %d", len(generated.Artifacts))
	}
	hostFiles := map[string]string{
		"RequestDelegateHost.csproj":    dotNetContainerHostProject,
		"Program.cs":                    dotNetContainerHostProgram,
		generated.Artifacts[0].Filename: generated.Artifacts[0].Content,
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

func postDotNetLabControllerHeader(t *testing.T, baseURL, headerName string) string {
	t.Helper()
	client := &http.Client{Timeout: javaMatrixExecTimeout}
	req, err := http.NewRequest(http.MethodPost, baseURL+"/api/lab", http.NoBody)
	if err != nil {
		t.Fatalf("build POST /api/lab: %v", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST /api/lab: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/lab status = %d, want 200", resp.StatusCode)
	}
	return resp.Header.Get(headerName)
}

func TestDotNetContainerMonoFrameworkHostIntegration(t *testing.T) {
	monoBin, err := exec.LookPath("mono")
	if err != nil {
		t.Skip("mono runtime not installed")
	}
	mcsBin, err := exec.LookPath("mcs")
	if err != nil {
		t.Skip("mcs compiler not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), javaMatrixExecTimeout)
	defer cancel()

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
		KeyTag:         "mono-iis-integration",
		SiteBaseIDHex:  hex.EncodeToString(siteBaseID[:]),
		TrafficProfile: traffic.DefaultTrafficProfile(),
		Options: &hooks.DotNetOptions{
			Mode:          dotnetgen.ModeAdvanced,
			Container:     dotnetgen.ContainerIIS,
			Component:     dotnetgen.ComponentHTTPHandler,
			TargetVersion: hooks.DotNetTargetNet35,
			Packer:        dotnetgen.PackerCS,
			URLPattern:    "/api/mono-handler",
			HTTPMethods:   []string{"POST"},
			Namespace:     "MonoLab.Generated",
			ClassName:     "MonoGeneratedHandler",
			AssemblyName:  "MonoGeneratedHandler",
		},
	})
	if err != nil {
		t.Fatalf("generate IIS http_handler: %v", err)
	}
	if len(generated.Artifacts) != 1 {
		t.Fatalf("expected 1 single IIS artifact, got %d", len(generated.Artifacts))
	}

	workDir := t.TempDir()
	generatedPath := filepath.Join(workDir, generated.Artifacts[0].Filename)
	if writeErr := os.WriteFile(generatedPath, []byte(generated.Artifacts[0].Content), 0o600); writeErr != nil {
		t.Fatalf("write %s: %v", generated.Artifacts[0].Filename, writeErr)
	}
	hostSrc := filepath.Join(workDir, "MonoFrameworkHost.cs")
	if err := os.WriteFile(hostSrc, []byte(monoFrameworkContainerHostProgram), 0o600); err != nil {
		t.Fatalf("write MonoFrameworkHost.cs: %v", err)
	}
	exePath := filepath.Join(workDir, "MonoFrameworkHost.exe")
	compile := exec.CommandContext(
		ctx,
		mcsBin,
		"-r:System.Web.dll",
		"-out:"+exePath,
		hostSrc,
		generatedPath,
	)
	if out, compileErr := compile.CombinedOutput(); compileErr != nil {
		t.Fatalf("mcs compile MonoFrameworkHost.exe: %v\n%s", compileErr, out)
	}

	baseURL, logs := startDotNetRequestDelegateHost(t, ctx, monoBin, exePath, nil)
	assertDotNetBusinessOK(t, baseURL)

	env := newTestEnv(t)
	actor := app.AdminActor()
	site, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
		Name:    "Mono .NET Framework dotnet.container integration",
		Runtime: "dotnet",
		PSKHex:  dotNetContainerIntegrationPSK,
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	endpoint := baseURL + "/api/mono-handler"
	if _, err := env.svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &endpoint}); err != nil {
		t.Fatalf("UpdateSite: %v", err)
	}
	if _, err := env.svc.ConnectSite(ctx, actor, site.ID); err != nil {
		t.Fatalf("ConnectSite(Mono host): %v\n%s", err, logs.String())
	}

	inspect, err := env.svc.InspectDotNetContainer(ctx, actor, site.ID, dotnetcontainer.InspectRequest{})
	if err != nil {
		t.Fatalf("InspectDotNetContainer(Mono host): %v\n%s", err, logs.String())
	}
	if inspect.ContainerType != dotnetcontainer.ContainerIIS {
		t.Fatalf("Mono container_type = %q, want %q", inspect.ContainerType, dotnetcontainer.ContainerIIS)
	}
	genHandler := assertDotNetComponent(t, inspect, func(comp dotnetcontainer.ComponentEntry) bool {
		return comp.Type == "http_handler" && comp.Name == "MonoGeneratedHandler"
	}, "generated IIS http_handler")
	if !genHandler.ActiveEndpoint {
		t.Fatalf("generated IIS http_handler active_endpoint = false: %+v", genHandler)
	}
	assertDotNetComponent(t, inspect, func(comp dotnetcontainer.ComponentEntry) bool {
		return comp.Type == "http_module" && comp.Name == "MonoLabModule"
	}, "Mono runtime http_module")
	assertDotNetComponent(t, inspect, func(comp dotnetcontainer.ComponentEntry) bool {
		return comp.Type == "virtual_path_provider" && comp.Name == "MonoLabVpp"
	}, "Mono runtime virtual_path_provider")

	removedModule, err := env.svc.RemoveDotNetComponent(ctx, actor, site.ID, dotnetcontainer.RemoveRequest{
		Type:            "http_module",
		ApplicationPath: "/",
		Name:            "MonoLabModule",
	})
	if err != nil {
		t.Fatalf("RemoveDotNetComponent(http_module): %v", err)
	}
	if !removedModule.Removed || hasDotNetComponent(removedModule, func(comp dotnetcontainer.ComponentEntry) bool {
		return comp.Type == "http_module" && comp.Name == "MonoLabModule"
	}) {
		t.Fatalf("MonoLabModule remained after disable: %+v", removedModule.Components)
	}

	removedVpp, err := env.svc.RemoveDotNetComponent(ctx, actor, site.ID, dotnetcontainer.RemoveRequest{
		Type:            "virtual_path_provider",
		ApplicationPath: "/",
		ClassName:       "MonoLab.MonoLabVpp",
	})
	if err != nil {
		t.Fatalf("RemoveDotNetComponent(virtual_path_provider): %v", err)
	}
	if !removedVpp.Removed || hasDotNetComponent(removedVpp, func(comp dotnetcontainer.ComponentEntry) bool {
		return comp.Type == "virtual_path_provider" && comp.Name == "MonoLabVpp"
	}) {
		t.Fatalf("MonoLabVpp remained after removal: %+v", removedVpp.Components)
	}

	_, err = env.svc.RemoveDotNetComponent(ctx, actor, site.ID, dotnetcontainer.RemoveRequest{
		Type:            "http_handler",
		ApplicationPath: "/",
		Name:            "MonoGeneratedHandler",
	})
	var activeErr *dotnetcontainer.Error
	if !errors.As(err, &activeErr) || activeErr.Code != "active_connector_component" {
		t.Fatalf("active Mono handler removal without force = %v, want active_connector_component", err)
	}

	removedHandler, err := env.svc.RemoveDotNetComponent(ctx, actor, site.ID, dotnetcontainer.RemoveRequest{
		Type:            "http_handler",
		ApplicationPath: "/",
		Name:            "MonoGeneratedHandler",
		Force:           true,
	})
	if err != nil {
		t.Fatalf("RemoveDotNetComponent(MonoGeneratedHandler, force): %v", err)
	}
	if !removedHandler.Removed || hasDotNetComponent(removedHandler, func(comp dotnetcontainer.ComponentEntry) bool {
		return comp.Type == "http_handler" && comp.Name == "MonoGeneratedHandler"
	}) {
		t.Fatalf("MonoGeneratedHandler remained after disable: %+v", removedHandler.Components)
	}
	if _, err := env.svc.InspectDotNetContainer(ctx, actor, site.ID, dotnetcontainer.InspectRequest{}); err == nil {
		t.Fatal("disabled MonoGeneratedHandler still answered connector requests")
	}
}

func TestDotNetContainerMonoAshxInjectorIntegration(t *testing.T) {
	monoBin, err := exec.LookPath("mono")
	if err != nil {
		t.Skip("mono runtime not installed")
	}
	mcsBin, err := exec.LookPath("mcs")
	if err != nil {
		t.Skip("mcs compiler not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), javaMatrixExecTimeout)
	defer cancel()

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
		KeyTag:         "mono-ashx-injector",
		SiteBaseIDHex:  hex.EncodeToString(siteBaseID[:]),
		TrafficProfile: traffic.DefaultTrafficProfile(),
		Options: &hooks.DotNetOptions{
			Mode:          dotnetgen.ModeAdvanced,
			Container:     dotnetgen.ContainerIIS,
			Component:     dotnetgen.ComponentHTTPHandler,
			TargetVersion: hooks.DotNetTargetNet35,
			Packer:        dotnetgen.PackerASHX,
			URLPattern:    "/api/mono-injected",
			Namespace:     "MonoLab.Injected",
			ClassName:     "MonoInjectedHandler",
		},
	})
	if err != nil {
		t.Fatalf("generate IIS ashx injector: %v", err)
	}
	if len(generated.Artifacts) != 1 || generated.Filename != "MonoInjectedHandler.ashx" {
		t.Fatalf("unexpected ashx injector output: filename=%q artifacts=%d", generated.Filename, len(generated.Artifacts))
	}

	_, ashxBody, found := strings.Cut(generated.Content, "\n")
	if !found {
		t.Fatalf("ashx injector missing directive header")
	}
	workDir := t.TempDir()
	injectorSrc := filepath.Join(workDir, "MonoInjectedHandler.cs")
	if writeErr := os.WriteFile(injectorSrc, []byte(ashxBody), 0o600); writeErr != nil {
		t.Fatalf("write injector source: %v", writeErr)
	}
	hostSrc := filepath.Join(workDir, "MonoAshxInjectorHost.cs")
	if writeErr := os.WriteFile(hostSrc, []byte(monoAshxInjectorHostProgram), 0o600); writeErr != nil {
		t.Fatalf("write MonoAshxInjectorHost.cs: %v", writeErr)
	}
	exePath := filepath.Join(workDir, "MonoAshxInjectorHost.exe")
	compile := exec.CommandContext(
		ctx,
		mcsBin,
		"-r:System.Web.dll",
		"-r:System.Web.Routing.dll",
		"-r:System.Web.Abstractions.dll",
		"-out:"+exePath,
		hostSrc,
		injectorSrc,
	)
	if out, compileErr := compile.CombinedOutput(); compileErr != nil {
		t.Fatalf("mcs compile MonoAshxInjectorHost.exe: %v\n%s", compileErr, out)
	}

	baseURL, logs := startDotNetRequestDelegateHost(t, ctx, monoBin, exePath, nil)
	client := &http.Client{Timeout: javaMatrixExecTimeout}

	triggerInjector := func(wantStatus string) {
		t.Helper()
		resp, reqErr := client.Get(baseURL + "/inject.ashx")
		if reqErr != nil {
			t.Fatalf("GET /inject.ashx: %v\n%s", reqErr, logs.String())
		}
		defer func() { _ = resp.Body.Close() }()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"status":"`+wantStatus+`"`) {
			t.Fatalf("GET /inject.ashx status=%d body=%q, want status %q", resp.StatusCode, string(body), wantStatus)
		}
	}
	triggerInjector("installed")
	triggerInjector("already_installed")

	env := newTestEnv(t)
	actor := app.AdminActor()
	site, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
		Name:    "Mono ASHX Memory Injector Site",
		Runtime: "dotnet",
		PSKHex:  dotNetContainerIntegrationPSK,
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	endpoint := baseURL + "/api/mono-injected"
	if _, err := env.svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &endpoint}); err != nil {
		t.Fatalf("UpdateSite: %v", err)
	}
	if _, err := env.svc.ConnectSite(ctx, actor, site.ID); err != nil {
		t.Fatalf("ConnectSite(Mono ashx injected): %v\n%s", err, logs.String())
	}
	inspect, err := env.svc.InspectDotNetContainer(ctx, actor, site.ID, dotnetcontainer.InspectRequest{})
	if err != nil {
		t.Fatalf("InspectDotNetContainer(Mono ashx injected): %v\n%s", err, logs.String())
	}
	injected := assertDotNetComponent(t, inspect, func(comp dotnetcontainer.ComponentEntry) bool {
		return comp.Type == "http_handler" && comp.Name == "MonoInjectedHandler"
	}, "injected IIS http_handler")
	if !injected.ActiveEndpoint {
		t.Fatalf("injected IIS http_handler active_endpoint = false: %+v", injected)
	}
	removed, err := env.svc.RemoveDotNetComponent(ctx, actor, site.ID, dotnetcontainer.RemoveRequest{
		Type:            "http_handler",
		ApplicationPath: "/",
		Name:            "MonoInjectedHandler",
		Force:           true,
	})
	if err != nil {
		t.Fatalf("RemoveDotNetComponent(MonoInjectedHandler, force): %v", err)
	}
	if !removed.Removed {
		t.Fatalf("expected MonoInjectedHandler to be removed: %+v", removed)
	}
	if _, err := env.svc.InspectDotNetContainer(ctx, actor, site.ID, dotnetcontainer.InspectRequest{}); err == nil {
		t.Fatal("disabled MonoInjectedHandler still answered connector requests")
	}
}

const monoAshxInjectorHostProgram = `using System;
using System.Collections.Generic;
using System.IO;
using System.Net;
using System.Net.Sockets;
using System.Text;
using System.Web;
using System.Web.Routing;

namespace MonoLab.InjectorHost
{
    internal sealed class HostWorkerRequest : HttpWorkerRequest
    {
        private readonly HttpListenerContext listenerCtx;
        private readonly byte[] bodyBytes;
        private readonly MemoryStream responseBody = new MemoryStream();
        private readonly List<KeyValuePair<string, string>> responseHeaders = new List<KeyValuePair<string, string>>();
        private int statusCode = 200;

        public HostWorkerRequest(HttpListenerContext ctx, byte[] body)
        {
            listenerCtx = ctx;
            bodyBytes = body ?? new byte[0];
        }

        public int StatusCode { get { return statusCode; } }
        public byte[] ResponseBytes { get { return responseBody.ToArray(); } }
        public List<KeyValuePair<string, string>> ResponseHeaders { get { return responseHeaders; } }

        public override string GetUriPath() { return listenerCtx.Request.Url.AbsolutePath; }
        public override string GetFilePath() { return listenerCtx.Request.Url.AbsolutePath; }
        public override string GetPathInfo() { return ""; }
        public override string GetQueryString() { return listenerCtx.Request.Url.Query.TrimStart('?'); }
        public override string GetRawUrl() { return listenerCtx.Request.RawUrl; }
        public override string GetHttpVerbName() { return listenerCtx.Request.HttpMethod; }
        public override string GetHttpVersion() { return "HTTP/1.1"; }
        public override string GetRemoteAddress() { return "127.0.0.1"; }
        public override int GetRemotePort() { return 0; }
        public override string GetLocalAddress() { return "127.0.0.1"; }
        public override int GetLocalPort() { return listenerCtx.Request.Url.Port; }
        public override string GetAppPath() { return "/"; }
        public override string GetAppPathTranslated() { return AppDomain.CurrentDomain.BaseDirectory; }
        public override byte[] GetPreloadedEntityBody() { return bodyBytes; }
        public override int GetPreloadedEntityBodyLength() { return bodyBytes.Length; }
        public override int GetTotalEntityBodyLength() { return bodyBytes.Length; }
        public override bool IsEntireEntityBodyIsPreloaded() { return true; }
        public override int ReadEntityBody(byte[] buffer, int size) { return 0; }
        public override string GetKnownRequestHeader(int index)
        {
            string name = GetKnownRequestHeaderName(index);
            return name == null ? null : listenerCtx.Request.Headers[name];
        }
        public override string GetUnknownRequestHeader(string name) { return listenerCtx.Request.Headers[name]; }
        public override string[][] GetUnknownRequestHeaders()
        {
            List<string[]> pairs = new List<string[]>();
            foreach (string key in listenerCtx.Request.Headers.AllKeys)
            {
                if (key == null || GetKnownRequestHeaderIndex(key) >= 0) continue;
                pairs.Add(new string[] { key, listenerCtx.Request.Headers[key] ?? "" });
            }
            return pairs.ToArray();
        }
        public override void SendStatus(int code, string statusDescription) { statusCode = code; }
        public override void SendKnownResponseHeader(int index, string value)
        {
            string name = GetKnownResponseHeaderName(index);
            if (name != null) responseHeaders.Add(new KeyValuePair<string, string>(name, value ?? ""));
        }
        public override void SendUnknownResponseHeader(string name, string value)
        {
            if (!string.IsNullOrEmpty(name)) responseHeaders.Add(new KeyValuePair<string, string>(name, value ?? ""));
        }
        public override void SendResponseFromMemory(byte[] data, int length)
        {
            if (data != null && length > 0) responseBody.Write(data, 0, length);
        }
        public override void SendResponseFromFile(string filename, long offset, long length) { }
        public override void SendResponseFromFile(IntPtr handle, long offset, long length) { }
        public override void FlushResponse(bool finalFlush) { }
        public override void EndOfRequest() { }
    }

    public static class Program
    {
        private static int ReserveFreePort()
        {
            TcpListener probe = new TcpListener(IPAddress.Loopback, 0);
            probe.Start();
            int port = ((IPEndPoint)probe.LocalEndpoint).Port;
            probe.Stop();
            return port;
        }

        public static void Main()
        {
            AppDomain.CurrentDomain.SetData(".appVPath", "/");
            AppDomain.CurrentDomain.SetData(".appPath", AppDomain.CurrentDomain.BaseDirectory);
            int port = ReserveFreePort();
            HttpListener listener = new HttpListener();
            listener.Prefixes.Add("http://127.0.0.1:" + port + "/");
            listener.Start();
            Console.WriteLine("READY:http://127.0.0.1:" + port);
            Console.Out.Flush();
            while (listener.IsListening)
            {
                HttpListenerContext ctx;
                try { ctx = listener.GetContext(); }
                catch { break; }
                Handle(ctx);
            }
        }

        private static void Handle(HttpListenerContext ctx)
        {
            try
            {
                byte[] body;
                using (MemoryStream ms = new MemoryStream())
                {
                    byte[] buf = new byte[8192];
                    int n;
                    while ((n = ctx.Request.InputStream.Read(buf, 0, buf.Length)) > 0) ms.Write(buf, 0, n);
                    body = ms.ToArray();
                }
                HostWorkerRequest wr = new HostWorkerRequest(ctx, body);
                HttpContext httpCtx = new HttpContext(wr);
                HttpContext.Current = httpCtx;
                try
                {
                    string path = ctx.Request.Url.AbsolutePath;
                    if (string.Equals(path, "/inject.ashx", StringComparison.OrdinalIgnoreCase))
                    {
                        new MonoLab.Injected.__NoOneEntry_MonoInjectedHandler().ProcessRequest(httpCtx);
                    }
                    else
                    {
                        HttpContextWrapper wrapper = new HttpContextWrapper(httpCtx);
                        RouteData data = RouteTable.Routes.GetRouteData(wrapper);
                        if (data != null && data.RouteHandler != null)
                        {
                            IHttpHandler handler = data.RouteHandler.GetHttpHandler(new RequestContext(wrapper, data));
                            handler.ProcessRequest(httpCtx);
                        }
                        else
                        {
                            httpCtx.Response.StatusCode = 404;
                        }
                    }
                    httpCtx.Response.Flush();
                }
                finally
                {
                    HttpContext.Current = null;
                }
                ctx.Response.StatusCode = wr.StatusCode;
                foreach (KeyValuePair<string, string> kv in wr.ResponseHeaders)
                {
                    if (string.Equals(kv.Key, "Content-Length", StringComparison.OrdinalIgnoreCase)) continue;
                    if (string.Equals(kv.Key, "Content-Type", StringComparison.OrdinalIgnoreCase))
                    {
                        ctx.Response.ContentType = kv.Value;
                        continue;
                    }
                    try { ctx.Response.Headers[kv.Key] = kv.Value; } catch { }
                }
                byte[] outBytes = wr.ResponseBytes;
                ctx.Response.ContentLength64 = outBytes.Length;
                if (outBytes.Length > 0) ctx.Response.OutputStream.Write(outBytes, 0, outBytes.Length);
                ctx.Response.OutputStream.Close();
            }
            catch (Exception ex)
            {
                Console.Error.WriteLine("HOST_ERR: " + ex.ToString());
                try { ctx.Response.StatusCode = 500; ctx.Response.OutputStream.Close(); } catch { }
            }
        }
    }
}
`

const monoFrameworkContainerHostProgram = `using System;
using System.Collections.Generic;
using System.IO;
using System.Net;
using System.Net.Sockets;
using System.Text;
using System.Threading;
using System.Web;
using System.Web.Hosting;

namespace MonoLab
{
    public sealed class MonoLabModule : IHttpModule
    {
        private bool enabled = true;
        public string DisplayName { get { return "MonoLabModule"; } }
        public string ClassName { get { return GetType().FullName; } }
        public string RemovalMode { get { return "disable"; } }
        public bool Enabled { get { return enabled; } set { enabled = value; } }
        public void Init(HttpApplication context) { }
        public void Dispose() { }
    }

    public sealed class MonoLabVpp : VirtualPathProvider
    {
        private bool enabled = true;
        public string DisplayName { get { return "MonoLabVpp"; } }
        public string ClassName { get { return GetType().FullName; } }
        public string URLPattern { get { return "/api/vpp.ashx"; } }
        public string RemovalMode { get { return "disable"; } }
        public bool Enabled { get { return enabled; } set { enabled = value; } }
    }

    internal sealed class ListenerWorkerRequest : HttpWorkerRequest
    {
        private readonly HttpListenerContext listenerCtx;
        private readonly byte[] bodyBytes;
        private readonly MemoryStream responseBody = new MemoryStream();
        private readonly List<KeyValuePair<string, string>> responseHeaders = new List<KeyValuePair<string, string>>();
        private int statusCode = 200;

        public ListenerWorkerRequest(HttpListenerContext ctx, byte[] body)
        {
            listenerCtx = ctx;
            bodyBytes = body ?? new byte[0];
        }

        public int StatusCode { get { return statusCode; } }
        public byte[] ResponseBytes { get { return responseBody.ToArray(); } }
        public List<KeyValuePair<string, string>> ResponseHeaders { get { return responseHeaders; } }

        public override string GetUriPath() { return listenerCtx.Request.Url.AbsolutePath; }
        public override string GetFilePath() { return listenerCtx.Request.Url.AbsolutePath; }
        public override string GetPathInfo() { return ""; }
        public override string GetQueryString() { return listenerCtx.Request.Url.Query.TrimStart('?'); }
        public override string GetRawUrl() { return listenerCtx.Request.RawUrl; }
        public override string GetHttpVerbName() { return listenerCtx.Request.HttpMethod; }
        public override string GetHttpVersion() { return "HTTP/1.1"; }
        public override string GetRemoteAddress() { return "127.0.0.1"; }
        public override int GetRemotePort() { return 0; }
        public override string GetLocalAddress() { return "127.0.0.1"; }
        public override int GetLocalPort() { return listenerCtx.Request.Url.Port; }
        public override string GetAppPath() { return "/"; }
        public override string GetAppPathTranslated() { return AppDomain.CurrentDomain.BaseDirectory; }
        public override byte[] GetPreloadedEntityBody() { return bodyBytes; }
        public override int GetPreloadedEntityBodyLength() { return bodyBytes.Length; }
        public override int GetTotalEntityBodyLength() { return bodyBytes.Length; }
        public override bool IsEntireEntityBodyIsPreloaded() { return true; }
        public override int ReadEntityBody(byte[] buffer, int size) { return 0; }
        public override string GetKnownRequestHeader(int index)
        {
            string name = GetKnownRequestHeaderName(index);
            return name == null ? null : listenerCtx.Request.Headers[name];
        }
        public override string GetUnknownRequestHeader(string name)
        {
            return listenerCtx.Request.Headers[name];
        }
        public override string[][] GetUnknownRequestHeaders()
        {
            List<string[]> pairs = new List<string[]>();
            foreach (string key in listenerCtx.Request.Headers.AllKeys)
            {
                if (key == null || GetKnownRequestHeaderIndex(key) >= 0) continue;
                pairs.Add(new string[] { key, listenerCtx.Request.Headers[key] ?? "" });
            }
            return pairs.ToArray();
        }
        public override void SendStatus(int code, string statusDescription) { statusCode = code; }
        public override void SendKnownResponseHeader(int index, string value)
        {
            string name = GetKnownResponseHeaderName(index);
            if (name != null) responseHeaders.Add(new KeyValuePair<string, string>(name, value ?? ""));
        }
        public override void SendUnknownResponseHeader(string name, string value)
        {
            if (!string.IsNullOrEmpty(name)) responseHeaders.Add(new KeyValuePair<string, string>(name, value ?? ""));
        }
        public override void SendResponseFromMemory(byte[] data, int length)
        {
            if (data != null && length > 0) responseBody.Write(data, 0, length);
        }
        public override void SendResponseFromFile(string filename, long offset, long length) { }
        public override void SendResponseFromFile(IntPtr handle, long offset, long length) { }
        public override void FlushResponse(bool finalFlush) { }
        public override void EndOfRequest() { }
    }

    public static class Program
    {
        private static int ReserveFreePort()
        {
            TcpListener probe = new TcpListener(IPAddress.Loopback, 0);
            probe.Start();
            int port = ((IPEndPoint)probe.LocalEndpoint).Port;
            probe.Stop();
            return port;
        }

        public static void Main()
        {
            NoOneAspNetHandler.RegisterContainerComponent(new MonoLabModule());
            NoOneAspNetHandler.RegisterContainerComponent(new MonoLabVpp());
            MonoLab.Generated.MonoGeneratedHandler handler = new MonoLab.Generated.MonoGeneratedHandler();

            int port = ReserveFreePort();
            string prefix = "http://127.0.0.1:" + port + "/";
            HttpListener listener = new HttpListener();
            listener.Prefixes.Add(prefix);
            listener.Start();
            Console.WriteLine("READY:http://127.0.0.1:" + port);
            Console.Out.Flush();

            while (listener.IsListening)
            {
                HttpListenerContext ctx;
                try { ctx = listener.GetContext(); }
                catch { break; }
                Handle(ctx, handler);
            }
        }

        private static void Handle(HttpListenerContext ctx, MonoLab.Generated.MonoGeneratedHandler handler)
        {
            try
            {
                string path = ctx.Request.Url.AbsolutePath;
                if (string.Equals(path, "/business", StringComparison.Ordinal))
                {
                    byte[] ok = Encoding.UTF8.GetBytes("{\"business_ok\":true}");
                    ctx.Response.StatusCode = 200;
                    ctx.Response.ContentType = "application/json; charset=utf-8";
                    ctx.Response.ContentLength64 = ok.Length;
                    ctx.Response.OutputStream.Write(ok, 0, ok.Length);
                    ctx.Response.OutputStream.Close();
                    return;
                }
                byte[] body;
                using (MemoryStream ms = new MemoryStream())
                {
                    byte[] buf = new byte[8192];
                    int n;
                    while ((n = ctx.Request.InputStream.Read(buf, 0, buf.Length)) > 0) ms.Write(buf, 0, n);
                    body = ms.ToArray();
                }
                ListenerWorkerRequest wr = new ListenerWorkerRequest(ctx, body);
                HttpContext httpCtx = new HttpContext(wr);
                HttpContext.Current = httpCtx;
                try
                {
                    handler.ProcessRequest(httpCtx);
                    httpCtx.Response.Flush();
                }
                finally
                {
                    HttpContext.Current = null;
                }
                ctx.Response.StatusCode = wr.StatusCode;
                foreach (KeyValuePair<string, string> kv in wr.ResponseHeaders)
                {
                    if (string.Equals(kv.Key, "Content-Length", StringComparison.OrdinalIgnoreCase)) continue;
                    if (string.Equals(kv.Key, "Content-Type", StringComparison.OrdinalIgnoreCase))
                    {
                        ctx.Response.ContentType = kv.Value;
                        continue;
                    }
                    try { ctx.Response.Headers[kv.Key] = kv.Value; } catch { }
                }
                byte[] outBytes = wr.ResponseBytes;
                ctx.Response.ContentLength64 = outBytes.Length;
                if (outBytes.Length > 0) ctx.Response.OutputStream.Write(outBytes, 0, outBytes.Length);
                ctx.Response.OutputStream.Close();
            }
            catch (Exception ex)
            {
                Console.Error.WriteLine("HOST_ERR: " + ex.ToString());
                try { ctx.Response.StatusCode = 500; ctx.Response.OutputStream.Close(); } catch { }
            }
        }
    }
}
`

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
