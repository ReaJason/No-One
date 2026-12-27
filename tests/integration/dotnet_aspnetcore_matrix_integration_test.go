package integration_test

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"

	"noone/internal/app"
	"noone/internal/comm/handshake"
	"noone/internal/comm/traffic"
	"noone/internal/scriptgen"
)

type dotnetAspNetCoreTarget struct {
	version                string
	image                  string
	tfm                    string
	targetVersion          string
	clrPrefix              string
	frameworkDescPrefix    string
	hasBash                bool
	supportsStreamBridge   bool
	fullPlugins            bool
	expectedPluginVariants map[string]string
}

// Public Microsoft ASP.NET Core SDK images cover both the net35-universal fallback tier
// (.NET 6/7) and the net8-* specialized tier (.NET 8/9/10, Debian & Alpine).
// DotNetCoreStreamBridge.dll targets net8.0; stream upgrade verification runs on .NET 8+.
var dotnetAspNetCoreTargets = []dotnetAspNetCoreTarget{
	{
		version:                "net6.0",
		image:                  "mcr.microsoft.com/dotnet/sdk:6.0",
		tfm:                    "net6.0",
		targetVersion:          "net35",
		clrPrefix:              "6.0.",
		frameworkDescPrefix:    ".NET 6.0.",
		hasBash:                true,
		supportsStreamBridge:   false,
		fullPlugins:            true,
		expectedPluginVariants: dotnet35PluginVariants,
	},
	{
		version:                "net7.0",
		image:                  "mcr.microsoft.com/dotnet/sdk:7.0",
		tfm:                    "net7.0",
		targetVersion:          "net35",
		clrPrefix:              "7.0.",
		frameworkDescPrefix:    ".NET 7.0.",
		hasBash:                true,
		supportsStreamBridge:   false,
		fullPlugins:            false,
		expectedPluginVariants: dotnet35PluginVariants,
	},
	{
		version:                "net8.0",
		image:                  "mcr.microsoft.com/dotnet/sdk:8.0",
		tfm:                    "net8.0",
		targetVersion:          "net8",
		clrPrefix:              "8.0.",
		frameworkDescPrefix:    ".NET 8.0.",
		hasBash:                true,
		supportsStreamBridge:   true,
		fullPlugins:            true,
		expectedPluginVariants: dotnet8LinuxPluginVariants,
	},
	{
		version:                "net8.0-alpine",
		image:                  "mcr.microsoft.com/dotnet/sdk:8.0-alpine",
		tfm:                    "net8.0",
		targetVersion:          "net8",
		clrPrefix:              "8.0.",
		frameworkDescPrefix:    ".NET 8.0.",
		hasBash:                false,
		supportsStreamBridge:   true,
		fullPlugins:            true,
		expectedPluginVariants: dotnet8LinuxPluginVariants,
	},
	{
		version:                "net9.0",
		image:                  "mcr.microsoft.com/dotnet/sdk:9.0",
		tfm:                    "net9.0",
		targetVersion:          "net8",
		clrPrefix:              "9.0.",
		frameworkDescPrefix:    ".NET 9.0.",
		hasBash:                true,
		supportsStreamBridge:   true,
		fullPlugins:            false,
		expectedPluginVariants: dotnet8LinuxPluginVariants,
	},
	{
		version:                "net10.0",
		image:                  "mcr.microsoft.com/dotnet/sdk:10.0",
		tfm:                    "net10.0",
		targetVersion:          "net8",
		clrPrefix:              "10.0.",
		frameworkDescPrefix:    ".NET 10.0.",
		hasBash:                true,
		supportsStreamBridge:   true,
		fullPlugins:            true,
		expectedPluginVariants: dotnet8LinuxPluginVariants,
	},
}

type dotnetAspNetCoreContainer struct {
	ctr     *testcontainers.DockerContainer
	baseURL string
	seq     int
}

func (c *dotnetAspNetCoreContainer) expectationFor(target dotnetAspNetCoreTarget) dotnetMatrixExpectation {
	return dotnetMatrixExpectation{
		isCore:                 true,
		framework:              "aspnet-core",
		sapiOrHost:             "aspnet-core",
		hostTrack:              "dotnet_aspnetcore",
		localCacheStore:        handshake.CacheCollectibleALC,
		frameworkDescPrefix:    target.frameworkDescPrefix,
		clrVersionPrefix:       target.clrPrefix,
		processName:            "dotnet",
		hasBash:                target.hasBash,
		expectPIDCorrelation:   true,
		expectedPluginVariants: target.expectedPluginVariants,
	}
}

func (c *dotnetAspNetCoreContainer) deployMiddleware(t *testing.T, ctx context.Context, source string) {
	t.Helper()
	c.seq++
	srcPath := fmt.Sprintf("/opt/noone-dotnet/middleware/src/NoOneMiddleware_%d.cs", c.seq)
	outDir := fmt.Sprintf("/opt/noone-dotnet/middleware/out_%d", c.seq)
	if err := c.ctr.CopyToContainer(ctx, []byte(source), srcPath, 0o600); err != nil {
		t.Fatalf("copy middleware source to container: %v", err)
	}
	buildCmd := fmt.Sprintf(
		"dotnet build /opt/noone-dotnet/middleware/Middleware.csproj -c Release -p:MiddlewareSource=%s -o %s --nologo -v quiet && "+
			"cp %s/NoOneMiddleware.dll /opt/noone-dotnet/deploy/NoOneMiddleware.dll.tmp && "+
			"mv -f /opt/noone-dotnet/deploy/NoOneMiddleware.dll.tmp /opt/noone-dotnet/deploy/NoOneMiddleware.dll && "+
			"(touch -d \"+%d seconds\" /opt/noone-dotnet/deploy/NoOneMiddleware.dll 2>/dev/null && echo NOONE_TOUCH_OK || (touch /opt/noone-dotnet/deploy/NoOneMiddleware.dll && echo NOONE_TOUCH_FALLBACK))",
		srcPath, outDir, outDir, c.seq+1,
	)
	out := dotnetExecInContainer(t, ctx, c.ctr, "sh", "-c", buildCmd)
	if !strings.Contains(out, "NOONE_TOUCH_OK") {
		// BusyBox touch without -d falls back to current second granularity; sleep past the second boundary.
		time.Sleep(1100 * time.Millisecond)
	}
}

func startDotNetAspNetCoreContainer(t *testing.T, ctx context.Context, target dotnetAspNetCoreTarget) *dotnetAspNetCoreContainer {
	t.Helper()
	root := dotnetMatrixTestdataDir(t)
	dfRaw := string(dotnetReadTestdataFile(t, root, "aspnetcore.Dockerfile"))
	df := strings.ReplaceAll(dfRaw, "${SDK_IMAGE}", target.image)
	df = strings.ReplaceAll(df, "${TFM}", target.tfm)

	ctr, baseURL := startDotNetMatrixContainer(
		t,
		ctx,
		fmt.Sprintf("ASP.NET Core %s (%s)", target.version, target.image),
		"noone-dotnet-aspnetcore-matrix",
		df,
		map[string][]byte{
			"Host.csproj":       dotnetReadTestdataFile(t, root, "Host.csproj"),
			"Middleware.csproj": dotnetReadTestdataFile(t, root, "Middleware.csproj"),
			"Program.cs":        dotnetReadTestdataFile(t, root, "Program.cs"),
		},
		map[string]string{"SERVICE_NAME": "dotnet-matrix-" + target.version},
		"dotnet-aspnetcore-matrix",
	)
	return &dotnetAspNetCoreContainer{ctr: ctr, baseURL: baseURL}
}

func filterDotNetAspNetCoreTargets(targets []dotnetAspNetCoreTarget, filter string) []dotnetAspNetCoreTarget {
	return filterDotNetMatrixTargets(targets, filter, func(target dotnetAspNetCoreTarget) (string, string) {
		return target.version, target.image
	})
}

func TestDotNetAspNetCoreMatrix(t *testing.T) {
	filter := strings.TrimSpace(os.Getenv(dotnetMatrixFilterEnv))
	targets := filterDotNetAspNetCoreTargets(dotnetAspNetCoreTargets, filter)
	if len(targets) == 0 {
		t.Fatalf("no ASP.NET Core matrix targets match %s=%q", dotnetMatrixFilterEnv, filter)
	}
	runDotNetMatrixTargets(
		t,
		targets,
		func(target dotnetAspNetCoreTarget) (string, bool) { return target.version, target.fullPlugins },
		func(t *testing.T, ctx context.Context, target dotnetAspNetCoreTarget) {
			ctr := startDotNetAspNetCoreContainer(t, ctx, target)
			expect := ctr.expectationFor(target)
			logsFn := func() string { return readContainerLogs(ctr.ctr) }

			t.Run("default_middleware", func(t *testing.T) {
				runDotNetAspNetCoreScenario(t, ctx, ctr, target, expect, nil, "", false, logsFn)
			})
			t.Run("custom_traffic_profile", func(t *testing.T) {
				gate := "aspnetcore-custom-" + target.version
				tp := dotnetMatrixCustomTrafficProfile(t, gate)
				runDotNetAspNetCoreScenario(t, ctx, ctr, target, expect, tp, gate, false, logsFn)
			})
			if target.supportsStreamBridge {
				t.Run("stream_transports", func(t *testing.T) {
					runDotNetAspNetCoreStreamScenario(t, ctx, ctr, target, expect, logsFn)
				})
			}
			if target.fullPlugins {
				t.Run("plugins", func(t *testing.T) {
					runDotNetAspNetCoreScenario(t, ctx, ctr, target, expect, nil, "", true, logsFn)
				})
			}
		},
	)
}

func runDotNetAspNetCoreScenario(
	t *testing.T,
	ctx context.Context,
	ctr *dotnetAspNetCoreContainer,
	target dotnetAspNetCoreTarget,
	expect dotnetMatrixExpectation,
	customTP *traffic.TrafficProfile,
	gateValue string,
	runFullPlugins bool,
	logsFn func() string,
) {
	t.Helper()
	env := newTestEnv(t)
	actor := app.AdminActor()

	createIn := app.CreateSiteInput{
		Name:    "ASP.NET Core " + target.version,
		Runtime: "dotnet",
	}
	if gateValue != "" {
		createIn.CustomHeaders = map[string]string{dotnetMatrixGateHeader: gateValue}
	}
	site, err := env.svc.CreateSite(ctx, createIn)
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	gen, err := env.svc.GenerateScriptWithRequest(ctx, actor, site.ID, app.GenerateScriptRequest{
		Profile:        "aspnet-core",
		DotNetOptions:  &scriptgen.DotNetOptions{TargetVersion: target.targetVersion},
		TrafficProfile: customTP,
	})
	if err != nil {
		t.Fatalf("GenerateScriptWithRequest(aspnet-core): %v", err)
	}
	if gen.Runtime != "dotnet" || gen.Profile != "aspnet-core" || gen.Filename != "NoOneMiddleware.cs" {
		t.Fatalf("unexpected generated script metadata: runtime=%q profile=%q filename=%q", gen.Runtime, gen.Profile, gen.Filename)
	}
	ctr.deployMiddleware(t, ctx, gen.Content)
	assertDotNetMatrixBusinessOK(t, ctr.baseURL+dotnetMatrixBusinessPath)

	endpoint := ctr.baseURL + dotnetMatrixBusinessPath
	updateIn := app.UpdateSiteInput{Endpoint: &endpoint}
	if customTP != nil {
		updateIn.TrafficProfile = customTP
	}
	if _, err := env.svc.UpdateSite(ctx, site.ID, updateIn); err != nil {
		t.Fatalf("UpdateSite: %v", err)
	}
	connRes, err := env.svc.ConnectSite(ctx, actor, site.ID)
	if err != nil {
		t.Fatalf("ConnectSite %s: %v\n%s", endpoint, err, logsFn())
	}
	assertDotNetMatrixConnected(t, ctx, env, site.ID, expect, connRes, logsFn)
	assertDotNetMatrixBusinessOK(t, ctr.baseURL+dotnetMatrixBusinessPath)

	if runFullPlugins {
		runDotNetMatrixFullPluginsSuite(t, ctx, env, site.ID, target.version, expect, connRes)
	}
}

func runDotNetAspNetCoreStreamScenario(
	t *testing.T,
	ctx context.Context,
	ctr *dotnetAspNetCoreContainer,
	target dotnetAspNetCoreTarget,
	expect dotnetMatrixExpectation,
	logsFn func() string,
) {
	t.Helper()
	env := newTestEnv(t)
	actor := app.AdminActor()

	site, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
		Name:    "ASP.NET Core " + target.version + " streams",
		Runtime: "dotnet",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	gen, err := env.svc.GenerateScriptWithRequest(ctx, actor, site.ID, app.GenerateScriptRequest{
		Profile:       "aspnet-core",
		DotNetOptions: &scriptgen.DotNetOptions{TargetVersion: target.targetVersion},
	})
	if err != nil {
		t.Fatalf("GenerateScriptWithRequest(aspnet-core): %v", err)
	}
	ctr.deployMiddleware(t, ctx, gen.Content)

	endpoint := ctr.baseURL + dotnetMatrixBusinessPath
	if _, err := env.svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &endpoint}); err != nil {
		t.Fatalf("UpdateSite: %v", err)
	}
	connRes, err := env.svc.ConnectSite(ctx, actor, site.ID)
	if err != nil {
		t.Fatalf("ConnectSite: %v\n%s", err, logsFn())
	}
	assertDotNetMatrixConnected(t, ctx, env, site.ID, expect, connRes, logsFn)

	storedSite, err := env.svc.GetSite(ctx, site.ID)
	if err != nil || storedSite.Capabilities == nil || !storedSite.Capabilities.Capabilities.WebSocketUpgrade || !storedSite.Capabilities.Capabilities.ChunkedStreaming {
		t.Fatalf("expected WebSocket + ChunkedStreaming capabilities on ASP.NET Core %s, got %+v err=%v", target.version, storedSite.Capabilities, err)
	}

	assertDotNetMatrixStreamRoundTrip(t, ctx, env, site.ID, handshake.TransportWebSocket, "ws-"+target.version, logsFn)
	assertDotNetMatrixStreamRoundTrip(t, ctx, env, site.ID, handshake.TransportHTTPDuplex, "duplex-"+target.version, logsFn)
}
