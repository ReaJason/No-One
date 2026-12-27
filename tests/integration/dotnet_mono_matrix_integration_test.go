package integration_test

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/testcontainers/testcontainers-go"
	tclog "github.com/testcontainers/testcontainers-go/log"
	"github.com/testcontainers/testcontainers-go/wait"

	"noone/internal/app"
	"noone/internal/comm/handshake"
	"noone/internal/comm/traffic"
)

type dotnetMonoTarget struct {
	version                string
	image                  string
	frameworkDescPrefix    string
	clrPrefix              string
	fullPlugins            bool
	expectedPluginVariants map[string]string
}

// Official Docker Hub mono images exercise the Classic ASP.NET System.Web (.ashx) profile,
// AppDomain memory caching, net35-universal plugin dispatch, and ASHX HTTP Duplex streaming.
var dotnetMonoTargets = []dotnetMonoTarget{
	{
		version:                "mono-5.20",
		image:                  "mono:5.20",
		frameworkDescPrefix:    "Mono 5.20.",
		clrPrefix:              "4.0.",
		fullPlugins:            false,
		expectedPluginVariants: dotnet35PluginVariants,
	},
	{
		version:                "mono-6.10",
		image:                  "mono:6.10",
		frameworkDescPrefix:    "Mono 6.10.",
		clrPrefix:              "4.0.",
		fullPlugins:            false,
		expectedPluginVariants: dotnet35PluginVariants,
	},
	{
		version:                "mono-6.12",
		image:                  "mono:6.12",
		frameworkDescPrefix:    "Mono 6.12.",
		clrPrefix:              "4.0.",
		fullPlugins:            true,
		expectedPluginVariants: dotnet35PluginVariants,
	},
}

type dotnetMonoContainer struct {
	ctr     *testcontainers.DockerContainer
	baseURL string
}

func (c *dotnetMonoContainer) expectationFor(target dotnetMonoTarget) dotnetMatrixExpectation {
	return dotnetMatrixExpectation{
		isCore:                 false,
		framework:              "aspnet",
		sapiOrHost:             "iis-aspnet",
		hostTrack:              "dotnet_ashx",
		localCacheStore:        handshake.CacheAppDomainMem,
		frameworkDescPrefix:    target.frameworkDescPrefix,
		clrVersionPrefix:       target.clrPrefix,
		processName:            "mono",
		hasBash:                true,
		expectPIDCorrelation:   false,
		expectedPluginVariants: target.expectedPluginVariants,
	}
}

func (c *dotnetMonoContainer) deployAshx(t *testing.T, ctx context.Context, handlerName, ashxContent string) string {
	t.Helper()
	lineEnd := strings.IndexByte(ashxContent, '\n')
	if lineEnd < 0 || !strings.Contains(ashxContent[:lineEnd], "WebHandler") {
		t.Fatalf("generated ASHX missing WebHandler directive line")
	}
	if !strings.HasSuffix(handlerName, ".ashx") {
		handlerName += ".ashx"
	}
	srcPath := "/opt/noone-mono/src/" + handlerName + ".cs"
	dllPath := "/opt/noone-mono/deploy/" + handlerName + ".dll"
	if err := c.ctr.CopyToContainer(ctx, []byte(ashxContent[lineEnd+1:]), srcPath, 0o600); err != nil {
		t.Fatalf("copy ASHX source %s to container: %v", handlerName, err)
	}
	compileCmd := fmt.Sprintf(
		"mcs -langversion:3 -target:library -r:System.Web.dll -out:%s.tmp %s && mv -f %s.tmp %s",
		dllPath, srcPath, dllPath, dllPath,
	)
	dotnetExecInContainer(t, ctx, c.ctr, "sh", "-c", compileCmd)
	return c.baseURL + "/" + handlerName
}

func startDotNetMonoContainer(t *testing.T, ctx context.Context, target dotnetMonoTarget) *dotnetMonoContainer {
	t.Helper()
	root := dotnetMatrixTestdataDir(t)
	dfRaw := string(dotnetReadTestdataFile(t, root, "mono.Dockerfile"))
	df := strings.ReplaceAll(dfRaw, "${MONO_IMAGE}", target.image)

	archive, tag := dotnetBuildContextArchive(t, df, map[string][]byte{
		"MonoAshxMatrixHost.cs": dotnetReadTestdataFile(t, root, "MonoAshxMatrixHost.cs"),
	})
	req := testcontainers.ContainerRequest{
		FromDockerfile: testcontainers.FromDockerfile{
			ContextArchive: archive,
			Dockerfile:     "Dockerfile",
			Repo:           "noone-dotnet-mono-matrix",
			Tag:            tag,
			KeepImage:      true,
			BuildLogWriter: os.Stderr,
		},
		ExposedPorts: []string{dotnetMatrixPort},
		WaitingFor: wait.ForHTTP(dotnetMatrixBusinessPath).
			WithPort(dotnetMatrixPort).
			WithForcedIPv4LocalHost().
			WithStatusCodeMatcher(func(code int) bool { return code == http.StatusOK }).
			WithResponseMatcher(javaMatrixBusinessResponseOK).
			WithPollInterval(time.Second).
			WithStartupTimeout(dotnetMatrixStartWait),
		Labels: map[string]string{"org.noone.test.scope": "dotnet-mono-matrix"},
	}
	opts := []testcontainers.ContainerCustomizer{
		testcontainers.WithLogger(tclog.TestLogger(t)),
		testcontainers.CustomizeRequest(testcontainers.GenericContainerRequest{ContainerRequest: req}),
	}
	if daemonHost, err := resolveDockerDaemonHost(ctx); err == nil && isLoopbackDockerHost(daemonHost) {
		opts = append(opts, testcontainers.WithHostConfigModifier(func(hc *container.HostConfig) {
			if hc.PortBindings == nil {
				hc.PortBindings = network.PortMap{}
			}
			hc.PortBindings[network.MustParsePort(dotnetMatrixPort)] = []network.PortBinding{
				{HostIP: netip.MustParseAddr("127.0.0.1")},
			}
		}))
	}

	ctr, err := testcontainers.Run(ctx, "", opts...)
	testcontainers.CleanupContainer(t, ctr)
	if err != nil {
		t.Fatalf("start Mono %s (%s): %v\n%s", target.version, target.image, err, readContainerLogs(ctr))
	}
	host, err := ctr.Host(ctx)
	if err != nil {
		t.Fatalf("resolve host for %s: %v", target.version, err)
	}
	if host == "localhost" {
		host = "127.0.0.1"
	}
	port, err := ctr.MappedPort(ctx, dotnetMatrixPort)
	if err != nil {
		t.Fatalf("resolve port for %s: %v", target.version, err)
	}
	return &dotnetMonoContainer{
		ctr:     ctr,
		baseURL: fmt.Sprintf("http://%s", net.JoinHostPort(host, port.Port())),
	}
}

func filterDotNetMonoTargets(targets []dotnetMonoTarget, filter string) []dotnetMonoTarget {
	if filter == "" {
		return append([]dotnetMonoTarget(nil), targets...)
	}
	var matched []dotnetMonoTarget
	for _, target := range targets {
		if strings.Contains(target.version, filter) || strings.Contains(target.image, filter) {
			matched = append(matched, target)
		}
	}
	return matched
}

func TestDotNetMonoAshxMatrix(t *testing.T) {
	javaMatrixRequireDocker(t)
	concurrency := javaMatrixConcurrency(t, dotnetMatrixConcurrencyEnv)
	sem := make(chan struct{}, concurrency)
	filter := strings.TrimSpace(os.Getenv(dotnetMatrixFilterEnv))
	targets := filterDotNetMonoTargets(dotnetMonoTargets, filter)
	if len(targets) == 0 {
		t.Fatalf("no Mono matrix targets match %s=%q", dotnetMatrixFilterEnv, filter)
	}
	var maxTargetTimeout time.Duration
	for _, target := range targets {
		scenarios := 3
		if target.fullPlugins {
			scenarios++
		}
		maxTargetTimeout = max(maxTargetTimeout, dotnetMatrixTargetTimeout(scenarios))
	}
	requireContainerMatrixTimeoutBudget(t, maxTargetTimeout)

	for _, target := range targets {
		t.Run(target.version, func(t *testing.T) {
			if concurrency > 1 {
				t.Parallel()
			}
			sem <- struct{}{}
			t.Cleanup(func() { <-sem })

			scenarios := 3
			if target.fullPlugins {
				scenarios++
			}
			ctx, cancel := context.WithTimeout(context.Background(), dotnetMatrixTargetTimeout(scenarios))
			defer cancel()

			ctr := startDotNetMonoContainer(t, ctx, target)
			expect := ctr.expectationFor(target)
			logsFn := func() string { return readContainerLogs(ctr.ctr) }

			t.Run("default_ashx", func(t *testing.T) {
				runDotNetMonoScenario(t, ctx, ctr, target, expect, "default.ashx", nil, "", false, logsFn)
			})
			t.Run("custom_traffic_profile", func(t *testing.T) {
				gate := "mono-custom-" + target.version
				tp := dotnetMatrixCustomTrafficProfile(t, gate)
				runDotNetMonoScenario(t, ctx, ctr, target, expect, "custom.ashx", tp, gate, false, logsFn)
			})
			t.Run("http_duplex_stream", func(t *testing.T) {
				runDotNetMonoStreamScenario(t, ctx, ctr, target, expect, logsFn)
			})
			if target.fullPlugins {
				t.Run("plugins", func(t *testing.T) {
					runDotNetMonoScenario(t, ctx, ctr, target, expect, "plugins.ashx", nil, "", true, logsFn)
				})
			}
		})
	}
}

func runDotNetMonoScenario(
	t *testing.T,
	ctx context.Context,
	ctr *dotnetMonoContainer,
	target dotnetMonoTarget,
	expect dotnetMatrixExpectation,
	handlerName string,
	customTP *traffic.TrafficProfile,
	gateValue string,
	runFullPlugins bool,
	logsFn func() string,
) {
	t.Helper()
	env := newTestEnv(t)
	actor := app.AdminActor()

	createIn := app.CreateSiteInput{
		Name:    "Mono ASHX " + target.version + " " + handlerName,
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
		Profile:        "iis-ashx",
		TrafficProfile: customTP,
	})
	if err != nil {
		t.Fatalf("GenerateScriptWithRequest(iis-ashx): %v", err)
	}
	if gen.Runtime != "dotnet" || gen.Profile != "iis-ashx" || gen.Filename != "noone.ashx" {
		t.Fatalf("unexpected generated script metadata: runtime=%q profile=%q filename=%q", gen.Runtime, gen.Profile, gen.Filename)
	}
	endpoint := ctr.deployAshx(t, ctx, handlerName, gen.Content)
	assertDotNetMatrixBusinessOK(t, ctr.baseURL+dotnetMatrixBusinessPath)
	if customTP != nil {
		assertDotNetMatrixFallback(t, endpoint, customTP.Response.FallbackStatus, dotnetMatrixCustomFallbackBody)
	}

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

	if runFullPlugins {
		runDotNetMatrixFullPluginsSuite(t, ctx, env, site.ID, target.version, expect, connRes)
	}
}

func runDotNetMonoStreamScenario(
	t *testing.T,
	ctx context.Context,
	ctr *dotnetMonoContainer,
	target dotnetMonoTarget,
	expect dotnetMatrixExpectation,
	logsFn func() string,
) {
	t.Helper()
	env := newTestEnv(t)
	actor := app.AdminActor()

	site, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
		Name:    "Mono ASHX " + target.version + " http_duplex",
		Runtime: "dotnet",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	gen, err := env.svc.GenerateScriptWithRequest(ctx, actor, site.ID, app.GenerateScriptRequest{Profile: "iis-ashx"})
	if err != nil {
		t.Fatalf("GenerateScriptWithRequest(iis-ashx): %v", err)
	}
	endpoint := ctr.deployAshx(t, ctx, "stream.ashx", gen.Content)
	if _, err := env.svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &endpoint}); err != nil {
		t.Fatalf("UpdateSite: %v", err)
	}
	connRes, err := env.svc.ConnectSite(ctx, actor, site.ID)
	if err != nil {
		t.Fatalf("ConnectSite: %v\n%s", err, logsFn())
	}
	assertDotNetMatrixConnected(t, ctx, env, site.ID, expect, connRes, logsFn)

	storedSite, err := env.svc.GetSite(ctx, site.ID)
	if err != nil || storedSite.Capabilities == nil || !storedSite.Capabilities.Capabilities.ChunkedStreaming || storedSite.Capabilities.Capabilities.WebSocketUpgrade {
		t.Fatalf("expected ChunkedStreaming=true WebSocketUpgrade=false on Mono %s, got %+v err=%v", target.version, storedSite.Capabilities, err)
	}
	assertDotNetMatrixStreamRoundTrip(t, ctx, env, site.ID, handshake.TransportHTTPDuplex, "duplex-"+target.version, logsFn)
}

func TestDotNetMatrixTargetGroupingAndIsolation(t *testing.T) {
	if len(dotnetAspNetCoreTargets) != 6 {
		t.Fatalf("len(dotnetAspNetCoreTargets) = %d, want 6", len(dotnetAspNetCoreTargets))
	}
	if len(dotnetMonoTargets) != 3 {
		t.Fatalf("len(dotnetMonoTargets) = %d, want 3", len(dotnetMonoTargets))
	}
	filteredCore := filterDotNetAspNetCoreTargets(dotnetAspNetCoreTargets, "net8.0-alpine")
	if len(filteredCore) != 1 || filteredCore[0].version != "net8.0-alpine" || filteredCore[0].hasBash {
		t.Fatalf("unexpected filtered ASP.NET Core target: %+v", filteredCore)
	}
	filteredMono := filterDotNetMonoTargets(dotnetMonoTargets, "mono-6.12")
	if len(filteredMono) != 1 || filteredMono[0].version != "mono-6.12" || !filteredMono[0].fullPlugins {
		t.Fatalf("unexpected filtered Mono target: %+v", filteredMono)
	}

	fullPluginCore := make(map[string]map[string]string)
	for _, target := range dotnetAspNetCoreTargets {
		if target.fullPlugins {
			fullPluginCore[target.version] = target.expectedPluginVariants
		}
	}
	for _, wantVer := range []string{"net6.0", "net8.0", "net8.0-alpine", "net10.0"} {
		variants, ok := fullPluginCore[wantVer]
		if !ok {
			t.Fatalf("ASP.NET Core %s missing from fullPlugins targets: %v", wantVer, fullPluginCore)
		}
		assertFullPluginVariantsCoverRuntime(t, "dotnet", "ASP.NET Core", wantVer, variants)
	}
	assertFullPluginVariantsCoverRuntime(t, "dotnet", "Mono", dotnetMonoTargets[2].version, dotnetMonoTargets[2].expectedPluginVariants)

	// Verify both plugin variant tiers are covered in ASP.NET Core and net35-universal in Mono.
	if fullPluginCore["net6.0"]["fs.manager"] != "net35-universal" {
		t.Fatalf("net6.0 fs.manager expected net35-universal, got %q", fullPluginCore["net6.0"]["fs.manager"])
	}
	if fullPluginCore["net8.0"]["fs.manager"] != "net8-unix" || fullPluginCore["net8.0"]["sys.proc_net"] != "net8-linux" {
		t.Fatalf("net8.0 variants mismatch: %v", fullPluginCore["net8.0"])
	}
	if dotnetMonoTargets[2].expectedPluginVariants["fs.manager"] != "net35-universal" {
		t.Fatalf("mono-6.12 fs.manager expected net35-universal, got %v", dotnetMonoTargets[2].expectedPluginVariants)
	}
}
