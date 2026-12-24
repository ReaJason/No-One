package integration_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"noone/internal/app"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/scriptgen"
)

const (
	dotNetRequestDelegateTestPSK        = "2f6d4c1a8e7b9035d2c4f6a8b0e13579ace02468bdf1357902468ace13579bdf"
	dotNetRequestDelegateBusinessPath   = "/business"
	dotNetRequestDelegateBusinessQuery  = "?probe=1"
	dotNetRequestDelegateBusinessStatus = http.StatusCreated
)

const dotNetRequestDelegateHostProject = `<Project Sdk="Microsoft.NET.Sdk.Web">
  <PropertyGroup>
    <TargetFramework>net8.0</TargetFramework>
    <AssemblyName>RequestDelegateHost</AssemblyName>
    <Nullable>disable</Nullable>
    <ImplicitUsings>disable</ImplicitUsings>
  </PropertyGroup>
</Project>
`

const dotNetGeneratedRequestDelegateHostProgram = `using System;
using System.IO;
using System.Linq;
using System.Threading.Tasks;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Hosting;
using Microsoft.AspNetCore.Hosting.Server;
using Microsoft.AspNetCore.Hosting.Server.Features;
using Microsoft.AspNetCore.Http;
using Microsoft.Extensions.DependencyInjection;
using Microsoft.Extensions.Hosting;
using Microsoft.Extensions.Logging;
using NoOne.Management;

namespace RequestDelegateHostApp
{
    public static class Program
    {
        public static async Task Main(string[] args)
        {
            var builder = WebApplication.CreateBuilder(args);
            builder.Logging.ClearProviders();
            builder.WebHost.UseUrls("http://127.0.0.1:0");
            var app = builder.Build();
            app.UseWebSockets();

            RequestDelegate business = BusinessAsync;
            string mode = args.Length > 0 ? args[0] : "single";
            RequestDelegate pipeline = BuildPipeline(app.Services, business, mode);
            app.Run(pipeline);

            await app.StartAsync();
            var address = app.Services.GetRequiredService<IServer>().Features.Get<IServerAddressesFeature>().Addresses.First();
            Console.WriteLine("READY:" + address);
            Console.Out.Flush();
            await app.WaitForShutdownAsync();
        }

        private static RequestDelegate BuildPipeline(IServiceProvider services, RequestDelegate business, string mode)
        {
            if (string.Equals(mode, "explicit", StringComparison.Ordinal))
            {
                var explicitBuilder = new ApplicationBuilder(services);
                explicitBuilder.UseNoOneManagement();
                explicitBuilder.Run(business);
                return explicitBuilder.Build();
            }
            if (!string.Equals(mode, "coexistent", StringComparison.Ordinal))
            {
                return business.UseNoOneManagement();
            }
            var builder = new ApplicationBuilder(services);
            builder.UseNoOneManagement();
            builder.Run(business);
            return builder.Build().UseNoOneManagement();
        }

        private static async Task BusinessAsync(HttpContext context)
        {
            using var body = new MemoryStream();
            await context.Request.Body.CopyToAsync(body, context.RequestAborted);
            context.Response.StatusCode = 201;
            context.Response.ContentType = "text/plain; charset=utf-8";
            context.Response.Headers["X-Business"] = "preserved";
            context.Response.Headers["X-Method"] = context.Request.Method;
            context.Response.Headers["X-Custom"] = context.Request.Headers["X-Request-Header"].ToString();
            context.Response.Headers["X-Request-Path"] = context.Request.Path.Value ?? "";
            context.Response.Headers["X-Request-Query"] = context.Request.QueryString.Value ?? "";
            await context.Response.WriteAsync(Convert.ToBase64String(body.ToArray()), context.RequestAborted);
        }
    }
}
`

const dotNetBuiltinRequestDelegateHostProgram = `using System;
using System.IO;
using System.Linq;
using System.Threading;
using System.Threading.Tasks;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Hosting;
using Microsoft.AspNetCore.Hosting.Server;
using Microsoft.AspNetCore.Hosting.Server.Features;
using Microsoft.AspNetCore.Http;
using Microsoft.Extensions.DependencyInjection;
using Microsoft.Extensions.Hosting;
using Microsoft.Extensions.Logging;
using NoOne.Management;

namespace RequestDelegateHostApp
{
    public static class Program
    {
        private sealed class CountingConnector
        {
            public static int FrameCalls;

            public override bool Equals(object value)
            {
                var args = value as object[];
                if (args != null && args.Length > 0 && args[0] as string == "frame")
                {
                    Interlocked.Increment(ref FrameCalls);
                }
                return false;
            }

            public override int GetHashCode()
            {
                return 0;
            }
        }

        public static async Task Main(string[] args)
        {
            string mode = args.Length > 0 ? args[0] : "single";
            bool countMode = string.Equals(mode, "count", StringComparison.Ordinal);
            if (countMode)
            {
                NoOneMiddleware.Configure(new CountingConnector());
            }
            else
            {
                string pskHex = Environment.GetEnvironmentVariable("NOONE_PSK_HEX") ?? "";
                string baseHex = Environment.GetEnvironmentVariable("NOONE_SITE_BASE_ID_HEX") ?? "";
                string connectorPath = Path.Combine(AppContext.BaseDirectory, "NoOneConnector_net8.dll");
                var connector = NoOneMiddleware.CreateConnector(
                    Convert.FromHexString(pskHex),
                    Convert.FromHexString(baseHex),
                    File.ReadAllBytes(connectorPath));
                NoOneMiddleware.Configure(connector);
            }

            var builder = WebApplication.CreateBuilder(args);
            builder.Logging.ClearProviders();
            builder.WebHost.UseUrls("http://127.0.0.1:0");
            var app = builder.Build();
            app.UseWebSockets();

            RequestDelegate business = context => BusinessAsync(context, countMode);
            string pipelineMode = countMode ? "coexistent" : mode;
            RequestDelegate pipeline = BuildPipeline(app.Services, business, pipelineMode);
            app.Run(pipeline);

            await app.StartAsync();
            var address = app.Services.GetRequiredService<IServer>().Features.Get<IServerAddressesFeature>().Addresses.First();
            Console.WriteLine("READY:" + address);
            Console.Out.Flush();
            await app.WaitForShutdownAsync();
        }

        private static RequestDelegate BuildPipeline(IServiceProvider services, RequestDelegate business, string mode)
        {
            if (string.Equals(mode, "explicit", StringComparison.Ordinal))
            {
                var explicitBuilder = new ApplicationBuilder(services);
                explicitBuilder.UseNoOneManagement();
                explicitBuilder.Run(business);
                return explicitBuilder.Build();
            }
            if (!string.Equals(mode, "coexistent", StringComparison.Ordinal))
            {
                return business.UseNoOneManagement();
            }
            var builder = new ApplicationBuilder(services);
            builder.UseNoOneManagement();
            builder.Run(business);
            return builder.Build().UseNoOneManagement();
        }

        private static async Task BusinessAsync(HttpContext context, bool countMode)
        {
            if (countMode && string.Equals(context.Request.Path.Value, "/__count", StringComparison.Ordinal))
            {
                context.Response.StatusCode = 200;
                context.Response.ContentType = "text/plain";
                await context.Response.WriteAsync(Volatile.Read(ref CountingConnector.FrameCalls).ToString());
                return;
            }
            using var body = new MemoryStream();
            await context.Request.Body.CopyToAsync(body, context.RequestAborted);
            context.Response.StatusCode = 201;
            context.Response.ContentType = "text/plain; charset=utf-8";
            context.Response.Headers["X-Business"] = "preserved";
            context.Response.Headers["X-Method"] = context.Request.Method;
            context.Response.Headers["X-Custom"] = context.Request.Headers["X-Request-Header"].ToString();
            context.Response.Headers["X-Request-Path"] = context.Request.Path.Value ?? "";
            context.Response.Headers["X-Request-Query"] = context.Request.QueryString.Value ?? "";
            await context.Response.WriteAsync(Convert.ToBase64String(body.ToArray()), context.RequestAborted);
        }
    }
}
`

type requestDelegateHostLogs struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *requestDelegateHostLogs) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *requestDelegateHostLogs) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestDotNetAspNetCoreGeneratedRequestDelegateWrapperIntegration(t *testing.T) {
	ctx, dotnetBin := prepareDotNetRequestDelegateIntegration(t)

	env := newTestEnv(t)
	actor := app.AdminActor()
	site, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
		Name:    "ASP.NET Core RequestDelegate template",
		Runtime: "dotnet",
		PSKHex:  dotNetRequestDelegateTestPSK,
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	generated, err := env.svc.GenerateScriptWithAllOptions(
		ctx,
		actor,
		site.ID,
		"",
		"aspnet-core",
		nil,
		&scriptgen.DotNetOptions{TargetVersion: "net8"},
		nil,
	)
	if err != nil {
		t.Fatalf("GenerateScriptWithAllOptions: %v", err)
	}
	hostDLL := buildDotNetRequestDelegateHost(t, ctx, dotnetBin, map[string]string{
		"RequestDelegateHost.csproj": dotNetRequestDelegateHostProject,
		"Program.cs":                 dotNetGeneratedRequestDelegateHostProgram,
		"NoOneMiddleware.cs":         generated.Content,
	})
	runDotNetRequestDelegateIntegration(t, ctx, env, dotnetBin, dotNetRequestDelegateIntegrationCase{
		sitePrefix:          "ASP.NET Core RequestDelegate",
		hostDLL:             hostDLL,
		preConnectPostBody:  bytes.Repeat([]byte{0x41}, 96),
		postConnectPostBody: bytes.Repeat([]byte{0x42}, 96),
	})
}

func TestDotNetAspNetCoreBuiltinRequestDelegateWrapperIntegration(t *testing.T) {
	ctx, dotnetBin := prepareDotNetRequestDelegateIntegration(t)

	root := repoRoot(t)
	builtinSource, err := os.ReadFile(filepath.Join(root, "connectors", "dotnet", "NoOneMiddleware.cs"))
	if err != nil {
		t.Fatalf("read built-in middleware: %v", err)
	}
	connectorOut := t.TempDir()
	build := exec.CommandContext(
		ctx,
		dotnetBin,
		"build",
		filepath.Join(root, "connectors", "dotnet", "NoOneConnectorModern.csproj"),
		"-c", "Release",
		"-o", connectorOut,
		"--nologo",
		"-v", "quiet",
	)
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build modern .NET connector: %v\n%s", err, output)
	}
	hostDLL := buildDotNetRequestDelegateHost(t, ctx, dotnetBin, map[string]string{
		"RequestDelegateHost.csproj": dotNetRequestDelegateHostProject,
		"Program.cs":                 dotNetBuiltinRequestDelegateHostProgram,
		"NoOneMiddleware.cs":         string(builtinSource),
	})
	connectorBytes, err := os.ReadFile(filepath.Join(connectorOut, "NoOneConnector_net8.dll"))
	if err != nil {
		t.Fatalf("read modern .NET connector: %v", err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(hostDLL), "NoOneConnector_net8.dll"), connectorBytes, 0o600); err != nil {
		t.Fatalf("copy modern .NET connector beside host: %v", err)
	}

	pskBytes, err := hex.DecodeString(dotNetRequestDelegateTestPSK)
	if err != nil {
		t.Fatalf("decode fixed PSK: %v", err)
	}
	siteBaseID, err := envelope.DefaultSiteBaseID(pskBytes)
	if err != nil {
		t.Fatalf("derive site base ID: %v", err)
	}
	hostEnv := []string{
		"NOONE_PSK_HEX=" + dotNetRequestDelegateTestPSK,
		"NOONE_SITE_BASE_ID_HEX=" + hex.EncodeToString(siteBaseID[:]),
	}

	env := newTestEnv(t)
	runDotNetRequestDelegateIntegration(t, ctx, env, dotnetBin, dotNetRequestDelegateIntegrationCase{
		sitePrefix:          "ASP.NET Core built-in RequestDelegate",
		hostDLL:             hostDLL,
		hostEnv:             hostEnv,
		preConnectPostBody:  bytes.Repeat([]byte{0x43}, 96),
		postConnectPostBody: bytes.Repeat([]byte{0x44}, 96),
	})

	t.Run("coexistent_deduplicates_connector_execution", func(t *testing.T) {
		baseURL, _ := startDotNetRequestDelegateHost(t, ctx, dotnetBin, hostDLL, nil, "count")
		if got := readRequestDelegateCount(t, baseURL); got != "0" {
			t.Fatalf("initial connector frame calls = %q, want 0", got)
		}
		assertDotNetRequestDelegateBusinessProbe(t, baseURL, http.MethodPost, bytes.Repeat([]byte{0x45}, 96))
		if got := readRequestDelegateCount(t, baseURL); got != "1" {
			t.Fatalf("connector frame calls after coexistent mounting = %q, want 1", got)
		}
	})
}

type dotNetRequestDelegateIntegrationCase struct {
	sitePrefix          string
	hostDLL             string
	hostEnv             []string
	preConnectPostBody  []byte
	postConnectPostBody []byte
}

func prepareDotNetRequestDelegateIntegration(t *testing.T) (context.Context, string) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping ASP.NET Core RequestDelegate runtime integration in short mode")
	}
	dotnetBin, err := exec.LookPath("dotnet")
	if err != nil {
		t.Skip("dotnet not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)
	return ctx, dotnetBin
}

func runDotNetRequestDelegateIntegration(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	dotnetBin string,
	testCase dotNetRequestDelegateIntegrationCase,
) {
	t.Helper()
	actor := app.AdminActor()
	expect := dotNetNet8RequestDelegateExpectation()
	for _, mode := range []string{"single", "explicit", "coexistent"} {
		t.Run(mode, func(t *testing.T) {
			baseURL, logs := startDotNetRequestDelegateHost(t, ctx, dotnetBin, testCase.hostDLL, testCase.hostEnv, mode)
			assertDotNetRequestDelegateBusinessProbe(t, baseURL, http.MethodGet, nil)
			assertDotNetRequestDelegateBusinessProbe(t, baseURL, http.MethodPost, testCase.preConnectPostBody)

			site, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
				Name:    testCase.sitePrefix + " " + mode,
				Runtime: "dotnet",
				PSKHex:  dotNetRequestDelegateTestPSK,
			})
			if err != nil {
				t.Fatalf("CreateSite(%s): %v", mode, err)
			}
			endpoint := baseURL + dotNetRequestDelegateBusinessPath
			if _, err := env.svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &endpoint}); err != nil {
				t.Fatalf("UpdateSite(%s): %v", mode, err)
			}
			conn, err := env.svc.ConnectSite(ctx, actor, site.ID)
			if err != nil {
				t.Fatalf("ConnectSite(%s): %v\n%s", mode, err, logs.String())
			}
			assertDotNetMatrixConnected(t, ctx, env, site.ID, expect, conn, logs.String)
			assertDotNetRequestDelegateBusinessProbe(t, baseURL, http.MethodGet, nil)
			assertDotNetRequestDelegateBusinessProbe(t, baseURL, http.MethodPost, testCase.postConnectPostBody)
		})
	}
}

func dotNetNet8RequestDelegateExpectation() dotnetMatrixExpectation {
	return dotnetMatrixExpectation{
		isCore:                 true,
		framework:              "aspnet-core",
		sapiOrHost:             "aspnet-core",
		hostTrack:              "dotnet_aspnetcore",
		localCacheStore:        handshake.CacheCollectibleALC,
		frameworkDescPrefix:    ".NET 8.0.",
		clrVersionPrefix:       "8.0.",
		processName:            "dotnet",
		hasBash:                true,
		expectPIDCorrelation:   true,
		expectedPluginVariants: dotnet8LinuxPluginVariants,
	}
}

func buildDotNetRequestDelegateHost(t *testing.T, ctx context.Context, dotnetBin string, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	outDir := filepath.Join(dir, "out")
	cmd := exec.CommandContext(
		ctx,
		dotnetBin,
		"build",
		filepath.Join(dir, "RequestDelegateHost.csproj"),
		"-c", "Release",
		"-o", outDir,
		"--nologo",
		"-v", "quiet",
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build RequestDelegate host: %v\n%s", err, output)
	}
	return filepath.Join(outDir, "RequestDelegateHost.dll")
}

func startDotNetRequestDelegateHost(t *testing.T, ctx context.Context, dotnetBin, hostDLL string, env []string, args ...string) (string, *requestDelegateHostLogs) {
	t.Helper()
	logs := &requestDelegateHostLogs{}
	commandArgs := append([]string{hostDLL}, args...)
	cmd := exec.CommandContext(ctx, dotnetBin, commandArgs...)
	cmd.Env = append(os.Environ(), env...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("capture host stdout: %v", err)
	}
	cmd.Stderr = logs
	if err := cmd.Start(); err != nil {
		t.Fatalf("start ASP.NET Core host: %v", err)
	}
	var stopOnce sync.Once
	stop := func() {
		stopOnce.Do(func() {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		})
	}
	t.Cleanup(stop)

	reader := bufio.NewReader(stdout)
	type readyResult struct {
		line string
		err  error
	}
	ready := make(chan readyResult, 1)
	go func() {
		line, readErr := reader.ReadString('\n')
		ready <- readyResult{line: line, err: readErr}
	}()
	select {
	case result := <-ready:
		if result.err != nil {
			stop()
			t.Fatalf("ASP.NET Core host exited before READY: %v\n%s", result.err, logs.String())
		}
		address, ok := strings.CutPrefix(strings.TrimSpace(result.line), "READY:")
		if !ok || strings.TrimSpace(address) == "" {
			stop()
			t.Fatalf("unexpected ASP.NET Core host ready line %q\n%s", result.line, logs.String())
		}
		go func() {
			_, _ = io.Copy(io.Discard, reader)
		}()
		return strings.TrimSpace(address), logs
	case <-time.After(45 * time.Second):
		stop()
		t.Fatalf("ASP.NET Core host did not become ready\n%s", logs.String())
		return "", logs
	}
}

func assertDotNetRequestDelegateBusinessProbe(t *testing.T, baseURL, method string, body []byte) {
	t.Helper()
	client := &http.Client{Timeout: 30 * time.Second}
	req, err := http.NewRequest(
		method,
		baseURL+dotNetRequestDelegateBusinessPath+dotNetRequestDelegateBusinessQuery,
		bytes.NewReader(body),
	)
	if err != nil {
		t.Fatalf("build business probe request: %v", err)
	}
	req.Header.Set("X-Request-Header", "preserved")
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/octet-stream")
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("send business probe: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	payload, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read business probe response: %v", err)
	}
	if resp.StatusCode != dotNetRequestDelegateBusinessStatus {
		t.Fatalf("business probe status = %d, want %d; body=%q", resp.StatusCode, dotNetRequestDelegateBusinessStatus, string(payload))
	}
	if resp.Header.Get("X-Business") != "preserved" || resp.Header.Get("X-Method") != method || resp.Header.Get("X-Custom") != "preserved" {
		t.Fatalf("business probe headers were altered: status=%d headers=%v", resp.StatusCode, resp.Header)
	}
	if resp.Header.Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Fatalf("business probe content type = %q, want %q", resp.Header.Get("Content-Type"), "text/plain; charset=utf-8")
	}
	if resp.Header.Get("X-Request-Path") != dotNetRequestDelegateBusinessPath {
		t.Fatalf("business probe path = %q, want %q", resp.Header.Get("X-Request-Path"), dotNetRequestDelegateBusinessPath)
	}
	if resp.Header.Get("X-Request-Query") != dotNetRequestDelegateBusinessQuery {
		t.Fatalf("business probe query = %q, want %q", resp.Header.Get("X-Request-Query"), dotNetRequestDelegateBusinessQuery)
	}
	wantBody := base64.StdEncoding.EncodeToString(body)
	if string(payload) != wantBody {
		t.Fatalf("business probe body = %q, want %q", string(payload), wantBody)
	}
}

func readRequestDelegateCount(t *testing.T, baseURL string) string {
	t.Helper()
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Get(baseURL + "/__count")
	if err != nil {
		t.Fatalf("read connector frame count: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	payload, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read connector frame count body: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("connector frame count status = %d: %s", resp.StatusCode, string(payload))
	}
	return strings.TrimSpace(string(payload))
}
