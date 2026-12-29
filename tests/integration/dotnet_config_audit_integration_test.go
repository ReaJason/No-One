package integration_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/opsec"
)

type localDotNetHost struct {
	baseURL    string
	appDir     string
	webCfgPath string
	poolCfg    string
	logs       *requestDelegateHostLogs
}

var (
	dotNetIntHostOnce sync.Once
	dotNetIntHostDLL  string
	dotNetIntHostErr  error

	monoTestHostOnce sync.Once
	monoTestHostEXE  string
	monoTestHostConn string
	monoTestHostErr  error
)

func cachedDotNetIntHostDLL(dotnetBin, root string) (string, error) {
	dotNetIntHostOnce.Do(func() {
		mwSrc, err := os.ReadFile(filepath.Join(root, "connectors", "dotnet", "NoOneMiddleware.cs"))
		if err != nil {
			dotNetIntHostErr = fmt.Errorf("read NoOneMiddleware.cs: %w", err)
			return
		}
		connBytes, err := os.ReadFile(filepath.Join(root, "internal", "assets", "dist", "NoOneConnector_net8.dll"))
		if err != nil {
			dotNetIntHostErr = fmt.Errorf("read NoOneConnector_net8.dll: %w", err)
			return
		}
		workDir, err := os.MkdirTemp("", "noone-dotnet-int-host-*")
		if err != nil {
			dotNetIntHostErr = fmt.Errorf("create temp dir for DotNetIntHost: %w", err)
			return
		}
		const csproj = `<Project Sdk="Microsoft.NET.Sdk.Web">
  <PropertyGroup>
    <TargetFramework>net8.0</TargetFramework>
    <AssemblyName>DotNetIntHost</AssemblyName>
    <Nullable>disable</Nullable>
    <ImplicitUsings>disable</ImplicitUsings>
  </PropertyGroup>
</Project>`
		const programCS = `using System;
using System.Collections.Generic;
using System.IO;
using System.Linq;
using System.Threading.Tasks;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.DataProtection;
using Microsoft.AspNetCore.Hosting;
using Microsoft.AspNetCore.Hosting.Server;
using Microsoft.AspNetCore.Hosting.Server.Features;
using Microsoft.AspNetCore.Http;
using Microsoft.Extensions.Configuration;
using Microsoft.Extensions.DependencyInjection;
using Microsoft.Extensions.Hosting;
using Microsoft.Extensions.Logging;
using NoOne.Management;

namespace DotNetIntHostApp
{
    public static class Program
    {
        public static async Task Main(string[] args)
        {
            string pskHex = Environment.GetEnvironmentVariable("NOONE_PSK_HEX") ?? "";
            string baseHex = Environment.GetEnvironmentVariable("NOONE_SITE_BASE_ID_HEX") ?? "";
            var connector = NoOneMiddleware.CreateConnector(
                Convert.FromHexString(pskHex),
                Convert.FromHexString(baseHex),
                File.ReadAllBytes(Path.Combine(AppContext.BaseDirectory, "NoOneConnector_net8.dll")));
            NoOneMiddleware.Configure(connector);

            string appDir = Environment.GetEnvironmentVariable("NOONE_HOST_APP_DIR") ?? AppContext.BaseDirectory;
            string dpDir = Environment.GetEnvironmentVariable("NOONE_HOST_DP_DIR") ?? Path.Combine(appDir, "dp-keys");

            var builder = WebApplication.CreateBuilder(args);
            builder.Logging.ClearProviders();
            builder.WebHost.UseUrls("http://127.0.0.1:0");
            builder.Configuration.AddJsonFile(Path.Combine(appDir, "appsettings.int.json"), optional: false, reloadOnChange: false);
            builder.Configuration.AddInMemoryCollection(new Dictionary<string, string> { { "Integration:OverrideKey", "int-memory-winner" } });
            builder.Configuration.AddEnvironmentVariables("NOONE_INT_");
            builder.Services.AddDataProtection().SetApplicationName("NoOneIntApp").PersistKeysToFileSystem(new DirectoryInfo(dpDir));

            var app = builder.Build();
            app.UseWebSockets();
            app.Use(next => next.UseNoOneManagement());
            app.Services.GetRequiredService<IDataProtectionProvider>().CreateProtector("NoOne.Int").Protect("warmup");
            app.MapFallback(async context => await context.Response.WriteAsync("{\"ok\":true}", context.RequestAborted));

            await app.StartAsync();
            var address = app.Services.GetRequiredService<IServer>().Features.Get<IServerAddressesFeature>().Addresses.First();
            Console.WriteLine("READY:" + address);
            Console.Out.Flush();
            await app.WaitForShutdownAsync();
        }
    }
}`
		srcDir := filepath.Join(workDir, "src")
		outDir := filepath.Join(workDir, "out")
		if err := os.MkdirAll(srcDir, 0o700); err != nil {
			dotNetIntHostErr = err
			return
		}
		for name, content := range map[string]string{
			"DotNetIntHost.csproj": csproj,
			"Program.cs":           programCS,
			"NoOneMiddleware.cs":   string(mwSrc),
		} {
			if err := os.WriteFile(filepath.Join(srcDir, name), []byte(content), 0o600); err != nil {
				dotNetIntHostErr = err
				return
			}
		}
		bCtx, bCancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer bCancel()
		cmd := exec.CommandContext(bCtx, dotnetBin, "build", filepath.Join(srcDir, "DotNetIntHost.csproj"), "-c", "Release", "-o", outDir, "--nologo", "-v", "quiet")
		cmd.Env = append(os.Environ(), "DOTNET_CLI_TELEMETRY_OPTOUT=1", "DOTNET_NOLOGO=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			dotNetIntHostErr = fmt.Errorf("dotnet build DotNetIntHost failed: %w\n%s", err, string(out))
			return
		}
		if err := os.WriteFile(filepath.Join(outDir, "NoOneConnector_net8.dll"), connBytes, 0o600); err != nil {
			dotNetIntHostErr = err
			return
		}
		dotNetIntHostDLL = filepath.Join(outDir, "DotNetIntHost.dll")
	})
	return dotNetIntHostDLL, dotNetIntHostErr
}

func cachedMonoTestHostEXE(mcsBin, root string) (string, string, error) {
	monoTestHostOnce.Do(func() {
		connBytes, err := os.ReadFile(filepath.Join(root, "internal", "assets", "dist", "NoOneConnector.dll"))
		if err != nil {
			monoTestHostErr = fmt.Errorf("read NoOneConnector.dll: %w", err)
			return
		}
		workDir, err := os.MkdirTemp("", "noone-mono-int-host-*")
		if err != nil {
			monoTestHostErr = fmt.Errorf("create temp dir for MonoTestHost: %w", err)
			return
		}
		const hostCS = `using System;
using System.IO;
using System.Net;
using System.Net.Sockets;
using System.Reflection;

public static class MonoTestHost
{
    public static void Main(string[] args)
    {
        byte[] psk = HexDecode(Environment.GetEnvironmentVariable("NOONE_PSK_HEX"));
        byte[] baseId = HexDecode(Environment.GetEnvironmentVariable("NOONE_SITE_BASE_ID_HEX"));
        Assembly connAsm = Assembly.Load(File.ReadAllBytes(args[0]));
        Type connType = connAsm.GetType("NoOneConnector", true);
        object connector = Activator.CreateInstance(connType, new object[] { psk, baseId, 0, null });

        TcpListener probe = new TcpListener(IPAddress.Loopback, 0);
        probe.Start();
        int port = ((IPEndPoint)probe.LocalEndpoint).Port;
        probe.Stop();

        string prefix = "http://127.0.0.1:" + port + "/";
        HttpListener listener = new HttpListener();
        listener.Prefixes.Add(prefix);
        listener.Start();
        Console.WriteLine("READY:" + prefix.TrimEnd('/'));
        Console.Out.Flush();

        while (true)
        {
            HttpListenerContext ctx = listener.GetContext();
            try
            {
                using (MemoryStream ms = new MemoryStream())
                {
                    byte[] buf = new byte[8192];
                    int n;
                    while ((n = ctx.Request.InputStream.Read(buf, 0, buf.Length)) > 0) ms.Write(buf, 0, n);
                    byte[] reqBytes = ms.ToArray();
                    byte[][] holder = new byte[1][];
                    int now = (int)(DateTime.UtcNow - new DateTime(1970, 1, 1, 0, 0, 0, DateTimeKind.Utc)).TotalSeconds;
                    if (reqBytes.Length >= 64 && connector.Equals(new object[] { "frame", reqBytes, holder, now }) && holder[0] != null)
                    {
                        ctx.Response.StatusCode = 200;
                        ctx.Response.ContentType = "application/octet-stream";
                        ctx.Response.ContentLength64 = holder[0].Length;
                        ctx.Response.OutputStream.Write(holder[0], 0, holder[0].Length);
                    }
                    else
                    {
                        ctx.Response.StatusCode = 200;
                        byte[] ok = System.Text.Encoding.UTF8.GetBytes("ok");
                        ctx.Response.ContentLength64 = ok.Length;
                        ctx.Response.OutputStream.Write(ok, 0, ok.Length);
                    }
                }
            }
            catch { }
            finally { try { ctx.Response.Close(); } catch { } }
        }
    }

    private static byte[] HexDecode(string hex)
    {
        byte[] outBytes = new byte[hex.Length / 2];
        for (int i = 0; i < outBytes.Length; i++) outBytes[i] = Convert.ToByte(hex.Substring(i * 2, 2), 16);
        return outBytes;
    }
}`
		srcPath := filepath.Join(workDir, "MonoTestHost.cs")
		exePath := filepath.Join(workDir, "MonoTestHost.exe")
		connCopyPath := filepath.Join(workDir, "NoOneConnector.dll")
		if err := os.WriteFile(srcPath, []byte(hostCS), 0o600); err != nil {
			monoTestHostErr = err
			return
		}
		if err := os.WriteFile(connCopyPath, connBytes, 0o600); err != nil {
			monoTestHostErr = err
			return
		}
		if out, err := exec.Command(mcsBin, "-langversion:3", "-out:"+exePath, srcPath).CombinedOutput(); err != nil {
			monoTestHostErr = fmt.Errorf("mcs compile MonoTestHost failed: %w\n%s", err, string(out))
			return
		}
		monoTestHostEXE = exePath
		monoTestHostConn = connCopyPath
	})
	return monoTestHostEXE, monoTestHostConn, monoTestHostErr
}

func startLocalDotNet8AuditIntegrationHost(t *testing.T, psk []byte, imdsURL string) *localDotNetHost {
	t.Helper()
	dotnetBin, err := exec.LookPath("dotnet")
	if err != nil {
		t.Skip("dotnet SDK not installed")
	}
	hostDLL, err := cachedDotNetIntHostDLL(dotnetBin, repoRoot(t))
	if err != nil {
		t.Fatalf("%v", err)
	}

	workDir := canonicalTempDir(t)
	appDir := filepath.Join(workDir, "app")
	dpDir := filepath.Join(appDir, "dp-keys")
	if err := os.MkdirAll(dpDir, 0o700); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(appDir, "appsettings.int.json"), []byte(`{
  "Integration": {
    "ConnectionString": "Server=10.20.30.40;Password=IntJsonPlainPass!99",
    "OverrideKey": "int-json-overridden"
  }
}`), 0o600); err != nil {
		t.Fatal(err)
	}

	webCfgPath := filepath.Join(appDir, "web.config")
	if err := os.WriteFile(webCfgPath, []byte(`<?xml version="1.0" encoding="utf-8"?>
<configuration>
  <configProtectedData defaultProvider="RsaIntProvider">
    <providers><add name="RsaIntProvider" type="System.Configuration.RsaProtectedConfigurationProvider" keyContainerName="NoOneIntRsaKey" useMachineContainer="true" /></providers>
  </configProtectedData>
  <connectionStrings><add name="IntWebDb" connectionString="Password=IntWebCfgPlain!" /></connectionStrings>
  <appSettings><add key="IntApiSecret" value="int-webcfg-secret-plain" /></appSettings>
  <system.web>
    <machineKey validationKey="DEADBEEF00112233445566778899AABBDEADBEEF" decryptionKey="00112233445566778899AABBCCDDEEFF" validation="HMACSHA256" decryption="AES" />
    <pages enableViewStateMac="true" viewStateEncryptionMode="Always" />
  </system.web>
</configuration>`), 0o600); err != nil {
		t.Fatal(err)
	}

	poolCfgPath := filepath.Join(appDir, "app_pool.config")
	if err := os.WriteFile(poolCfgPath, []byte(`<?xml version="1.0" encoding="utf-8"?>
<configuration><system.applicationHost>
  <applicationPools><add name="IntPool"><processModel identityType="SpecificUser" userName="CORP\\int_svc" password="IntPoolPlainPassword!" /></add></applicationPools>
  <sites><site name="IntSite" id="88"><bindings><binding protocol="http" bindingInformation="*:8080:" /></bindings></site></sites>
</system.applicationHost></configuration>`), 0o600); err != nil {
		t.Fatal(err)
	}

	siteBaseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}

	rCtx, rCancel := context.WithCancel(context.Background()) //nolint:usetesting // subprocess lifecycle is managed by t.Cleanup; t.Context() cancels before t.Cleanup
	cmd := exec.CommandContext(rCtx, dotnetBin, hostDLL)
	cmd.Dir = appDir
	cmd.Env = append(os.Environ(),
		"NOONE_PSK_HEX="+hex.EncodeToString(psk),
		"NOONE_SITE_BASE_ID_HEX="+hex.EncodeToString(siteBaseID[:]),
		"NOONE_HOST_APP_DIR="+appDir,
		"NOONE_HOST_DP_DIR="+dpDir,
		"NOONE_INT_SECRET=int-env-plaintext-secret",
		"APP_POOL_ID=IntPool",
		"APP_POOL_CONFIG="+poolCfgPath,
		"WEBSITE_SITE_NAME=IntSite",
		"KUBERNETES_SERVICE_HOST=10.96.0.99",
		"KUBERNETES_SERVICE_PORT=443",
		"NOONE_IMDS_ENDPOINT="+imdsURL,
	)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		rCancel()
		t.Fatal(err)
	}
	logs := &requestDelegateHostLogs{}
	cmd.Stderr = logs
	if err := cmd.Start(); err != nil {
		rCancel()
		t.Fatal(err)
	}
	var stopOnce sync.Once
	stop := func() {
		stopOnce.Do(func() {
			rCancel()
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			_ = cmd.Wait()
		})
	}
	t.Cleanup(stop)

	readyCh := make(chan string, 1)
	go func() {
		r := bufio.NewReader(stdout)
		line, rerr := r.ReadString('\n')
		if rerr != nil {
			readyCh <- ""
			return
		}
		go func() { _, _ = io.Copy(io.Discard, r) }()
		readyCh <- strings.TrimSpace(line)
	}()
	var baseURL string
	select {
	case line := <-readyCh:
		addr, ok := strings.CutPrefix(line, "READY:")
		if !ok || strings.TrimSpace(addr) == "" {
			t.Fatalf("DotNetIntHost READY failed (got %q):\n%s", line, logs.String())
		}
		baseURL = strings.TrimSpace(addr)
	case <-time.After(30 * time.Second):
		t.Fatalf("DotNetIntHost READY timeout:\n%s", logs.String())
	}

	return &localDotNetHost{
		baseURL:    baseURL,
		appDir:     appDir,
		webCfgPath: webCfgPath,
		poolCfg:    poolCfgPath,
		logs:       logs,
	}
}

func startLocalMonoHost(t *testing.T, psk []byte, imdsURL string) *localDotNetHost {
	t.Helper()
	mcsBin, err := exec.LookPath("mcs")
	if err != nil {
		t.Skip("mcs not installed")
	}
	monoBin, err := exec.LookPath("mono")
	if err != nil {
		t.Skip("mono not installed")
	}
	exePath, connCopyPath, err := cachedMonoTestHostEXE(mcsBin, repoRoot(t))
	if err != nil {
		t.Fatalf("%v", err)
	}

	workDir := canonicalTempDir(t)
	appDir := filepath.Join(workDir, "mono-app")
	if err := os.MkdirAll(appDir, 0o700); err != nil {
		t.Fatal(err)
	}
	webCfgPath := filepath.Join(appDir, "web.config")
	if err := os.WriteFile(webCfgPath, []byte(`<?xml version="1.0" encoding="utf-8"?>
<configuration>
  <connectionStrings><add name="MonoDb" connectionString="Password=MonoPlainPass!123" /></connectionStrings>
  <system.web><machineKey validationKey="AABB112233445566AABB112233445566" decryptionKey="1122334455667788" /></system.web>
</configuration>`), 0o600); err != nil {
		t.Fatal(err)
	}
	poolCfgPath := filepath.Join(appDir, "app_pool.config")
	if err := os.WriteFile(poolCfgPath, []byte(`<?xml version="1.0" encoding="utf-8"?>
<configuration><system.applicationHost><applicationPools>
  <add name="MonoPool"><processModel identityType="SpecificUser" userName="mono_user" password="MonoPoolPlainPass!" /></add>
</applicationPools><sites><site name="MonoSite" id="12"><bindings><binding protocol="http" bindingInformation="*:8080:" /></bindings></site></sites></system.applicationHost></configuration>`), 0o600); err != nil {
		t.Fatal(err)
	}

	siteBaseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}

	rCtx, rCancel := context.WithCancel(context.Background()) //nolint:usetesting // subprocess lifecycle is managed by t.Cleanup; t.Context() cancels before t.Cleanup
	cmd := exec.CommandContext(rCtx, monoBin, exePath, connCopyPath)
	cmd.Dir = appDir
	cmd.Env = append(os.Environ(),
		"NOONE_PSK_HEX="+hex.EncodeToString(psk),
		"NOONE_SITE_BASE_ID_HEX="+hex.EncodeToString(siteBaseID[:]),
		"APP_POOL_ID=MonoPool",
		"APP_POOL_CONFIG="+poolCfgPath,
		"NOONE_IMDS_ENDPOINT="+imdsURL,
	)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		rCancel()
		t.Fatal(err)
	}
	logs := &requestDelegateHostLogs{}
	cmd.Stderr = logs
	if err := cmd.Start(); err != nil {
		rCancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		rCancel()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	})

	readyCh := make(chan string, 1)
	go func() {
		r := bufio.NewReader(stdout)
		line, rerr := r.ReadString('\n')
		if rerr != nil {
			readyCh <- ""
			return
		}
		go func() { _, _ = io.Copy(io.Discard, r) }()
		readyCh <- strings.TrimSpace(line)
	}()
	var baseURL string
	select {
	case line := <-readyCh:
		addr, ok := strings.CutPrefix(line, "READY:")
		if !ok || strings.TrimSpace(addr) == "" {
			t.Fatalf("MonoTestHost READY failed (got %q):\n%s", line, logs.String())
		}
		baseURL = strings.TrimSpace(addr)
	case <-time.After(30 * time.Second):
		t.Fatalf("MonoTestHost READY timeout:\n%s", logs.String())
	}

	return &localDotNetHost{
		baseURL:    baseURL,
		appDir:     appDir,
		webCfgPath: webCfgPath,
		poolCfg:    poolCfgPath,
		logs:       logs,
	}
}

func startIntegrationIMDSFixture(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPut && r.URL.Path == "/latest/api/token":
			_, _ = w.Write([]byte("int-imds-v2-token"))
		case r.Method == http.MethodGet && r.URL.Path == "/latest/meta-data/iam/security-credentials/":
			_, _ = w.Write([]byte("int-iam-role\n"))
		case r.Method == http.MethodGet && r.URL.Path == "/latest/meta-data/iam/security-credentials/int-iam-role":
			_, _ = w.Write([]byte(`{"Code":"Success","AccessKeyId":"AKIAINTPLAINKEY","SecretAccessKey":"intSecretPlain!"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestDotNetConfigAuditEndToEndIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real .NET config audit integration in short mode")
	}
	ctx := t.Context()
	imds := startIntegrationIMDSFixture(t)
	psk := bytes.Repeat([]byte{0x61}, 32)
	host := startLocalDotNet8AuditIntegrationHost(t, psk, imds.URL)

	env := newTestEnv(t)
	actor := app.AdminActor()
	site, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
		Name:             "Int-DotNet8-ConfigAudit",
		Runtime:          "dotnet",
		Endpoint:         host.baseURL + "/agent",
		PSKHex:           hex.EncodeToString(psk),
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	if _, err := env.svc.ConnectSite(ctx, actor, site.ID); err != nil {
		t.Fatalf("ConnectSite: %v\n%s", err, host.logs.String())
	}

	// 1. WebAPI POST /api/sites/{id}/plugins/exec emits OPSEC headers and plaintext audit results.
	reqBody, _ := json.Marshal(map[string]any{
		"builtin_id": assets.PluginIDDotNetConfigAudit,
		"plugin_id":  assets.PluginIDDotNetConfigAudit,
		"args": map[string]string{
			"action":        "audit",
			"config_path":   host.webCfgPath,
			"include_cloud": "1",
		},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, env.ts.URL+"/api/sites/"+site.ID+"/plugins/exec", bytes.NewReader(reqBody))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-NoOne-Token", env.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("WebAPI plugins/exec status=%d body=%s", resp.StatusCode, string(raw))
	}
	if resp.Header.Get(opsec.HeaderOpsec) != opsec.HeaderValueNoOpsec || resp.Header.Get(opsec.HeaderOpsecOperation) != opsec.OperationPluginExec {
		t.Fatalf("unexpected OPSEC headers: %v", resp.Header)
	}
	var execResp app.ExecSitePluginResponse
	if err := json.NewDecoder(resp.Body).Decode(&execResp); err != nil {
		t.Fatal(err)
	}
	if execResp.Result["ok"] != "1" {
		t.Fatalf("WebAPI dotnet.config_audit failed: %+v", execResp.Result)
	}
	for _, want := range []string{
		"IntJsonPlainPass!99",
		"int-memory-winner",
		"int-json-overridden",
		"int-env-plaintext-secret",
		"IntWebCfgPlain!",
		"IntPoolPlainPassword!",
		"AKIAINTPLAINKEY",
		"<masterKey",
	} {
		if !strings.Contains(execResp.Result["d"], want) {
			t.Fatalf("WebAPI audit response missing plaintext %q", want)
		}
	}

	// 2. Over WebSocket Mux stream transport (CurrentContext.Value == null on Mux threads),
	//    NoOneMiddleware HostHook must still resolve cached _rootServices for IConfiguration & IDataProtection.
	up, err := env.svc.UpgradeSiteTransport(ctx, actor, site.ID, string(handshake.TransportWebSocket))
	if err != nil || up.ActiveTransport != string(handshake.TransportWebSocket) {
		t.Fatalf("UpgradeSiteTransport(websocket): res=%+v err=%v", up, err)
	}
	muxResp, err := env.svc.ExecBuiltinPlugin(ctx, actor, site.ID, assets.PluginIDDotNetConfigAudit, map[string]string{
		"action":        "audit",
		"config_path":   host.webCfgPath,
		"include_cloud": "0",
	}, 20000)
	if err != nil || muxResp.Result["ok"] != "1" {
		t.Fatalf("Mux dotnet.config_audit failed: resp=%+v err=%v", muxResp, err)
	}
	if !strings.Contains(muxResp.Result["d"], "int-memory-winner") || !strings.Contains(muxResp.Result["d"], "<masterKey") {
		t.Fatalf("Mux dotnet.config_audit lost root IServiceProvider context: %s", muxResp.Result["d"])
	}
	if _, err := env.svc.DowngradeSiteTransport(ctx, actor, site.ID); err != nil {
		t.Fatalf("DowngradeSiteTransport: %v", err)
	}

	// 3. Real Mono host exercises net35-universal DotNetConfigAuditPlugin.dll when mcs+mono exist.
	t.Run("mono_net35_universal", func(t *testing.T) {
		monoPSK := bytes.Repeat([]byte{0x62}, 32)
		monoHost := startLocalMonoHost(t, monoPSK, imds.URL)
		monoSite, cerr := env.svc.CreateSite(ctx, app.CreateSiteInput{
			Name:             "Int-Mono-ConfigAudit",
			Runtime:          "dotnet",
			Endpoint:         monoHost.baseURL + "/agent",
			PSKHex:           hex.EncodeToString(monoPSK),
			TrafficProfileID: "nnep-http-raw-v1",
		})
		if cerr != nil {
			t.Fatal(cerr)
		}
		if _, cerr := env.svc.ConnectSite(ctx, actor, monoSite.ID); cerr != nil {
			t.Fatalf("ConnectSite(mono): %v\n%s", cerr, monoHost.logs.String())
		}
		pluginsResp, perr := env.svc.ListSitePlugins(ctx, actor, monoSite.ID)
		if perr != nil {
			t.Fatal(perr)
		}
		for _, b := range pluginsResp.Builtins {
			if b.PluginID == assets.PluginIDDotNetConfigAudit && b.Variant != "net35-universal" {
				t.Fatalf("Mono variant = %q, want net35-universal", b.Variant)
			}
		}
		monoAudit, aerr := env.svc.ExecBuiltinPlugin(ctx, actor, monoSite.ID, assets.PluginIDDotNetConfigAudit, map[string]string{
			"action":        "audit",
			"config_path":   monoHost.webCfgPath,
			"include_cloud": "1",
		}, 20000)
		if aerr != nil || monoAudit.Result["ok"] != "1" {
			t.Fatalf("Mono dotnet.config_audit failed: resp=%+v err=%v", monoAudit, aerr)
		}
		for _, want := range []string{"MonoPlainPass!123", "MonoPoolPlainPass!", "AKIAINTPLAINKEY"} {
			if !strings.Contains(monoAudit.Result["d"], want) {
				t.Fatalf("Mono audit output missing plaintext %q: %s", want, monoAudit.Result["d"])
			}
		}

		// Verify dangling symlink & dangling symlink ancestor containment under Mono (net35-universal).
		outsideDir := t.TempDir()
		if resolved, rerr := filepath.EvalSymlinks(outsideDir); rerr == nil && resolved != "" {
			outsideDir = resolved
		}
		danglingCfg := filepath.Join(monoHost.appDir, "dangling.config")
		if serr := os.Symlink(filepath.Join(outsideDir, "missing.config"), danglingCfg); serr != nil {
			t.Fatalf("symlink dangling.config: %v", serr)
		}
		danglingDir := filepath.Join(monoHost.appDir, "danglingdir")
		if serr := os.Symlink(filepath.Join(outsideDir, "missingdir"), danglingDir); serr != nil {
			t.Fatalf("symlink danglingdir: %v", serr)
		}
		for _, tc := range []struct {
			name string
			path string
		}{
			{name: "dangling_symlink", path: danglingCfg},
			{name: "dangling_symlink_ancestor", path: filepath.Join(danglingDir, "web.config")},
		} {
			res, derr := env.svc.ExecBuiltinPlugin(ctx, actor, monoSite.ID, assets.PluginIDDotNetConfigAudit, map[string]string{
				"action":        "machine_key",
				"config_path":   tc.path,
				"allowed_roots": monoHost.appDir,
			}, 15000)
			if derr != nil {
				t.Fatalf("Mono %s unexpected RPC error: %v", tc.name, derr)
			}
			if res.Result["ok"] != "0" || res.Result["error_code"] != "path_not_allowed" {
				t.Fatalf("Mono %s expected ok=0 error_code=path_not_allowed, got %+v", tc.name, res.Result)
			}
		}
	})
}
