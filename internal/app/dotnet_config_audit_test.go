package app_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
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
	"noone/internal/fsmanager"
	"noone/internal/javaexec"
	"noone/internal/store"
)

type realDotNet8AuditHost struct {
	baseURL    string
	appDir     string
	dpKeyDir   string
	webCfgPath string
	poolCfg    string
	logs       *lockedLogBuffer
}

type lockedLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lockedLogBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lockedLogBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

func requireDotNetSDKForAppTest(t *testing.T) string {
	t.Helper()
	bin, err := exec.LookPath("dotnet")
	if err != nil {
		t.Skip("dotnet SDK not installed")
	}
	return bin
}

func startRealDotNet8AuditHost(t *testing.T, psk []byte, imdsURL string) *realDotNet8AuditHost {
	t.Helper()
	dotnetBin := requireDotNetSDKForAppTest(t)
	root := repoRootForJavaExecTest(t)

	mwSrc, err := os.ReadFile(filepath.Join(root, "connectors", "dotnet", "NoOneMiddleware.cs"))
	if err != nil {
		t.Fatalf("read NoOneMiddleware.cs: %v", err)
	}
	connBytes, err := os.ReadFile(filepath.Join(root, "internal", "assets", "dist", "NoOneConnector_net8.dll"))
	if err != nil {
		t.Fatalf("read NoOneConnector_net8.dll: %v", err)
	}

	workDir := evalRealTempDir(t)
	appDir := filepath.Join(workDir, "app")
	dpKeyDir := filepath.Join(appDir, "dp-keys")
	if err := os.MkdirAll(dpKeyDir, 0o700); err != nil {
		t.Fatalf("mkdir dpKeyDir: %v", err)
	}

	secretJSONPath := filepath.Join(appDir, "appsettings.audit.json")
	secretJSON := `{
  "ConnectionStrings": {
    "AuditJsonDb": "Server=127.0.0.1;Database=audit;User Id=sa;Password=JsonPlainSecret!123"
  },
  "AppSecrets": {
    "SharedKey": "from-json-overridden",
    "JwtSigningKey": "jwt-plain-key-from-json"
  }
}`
	if err := os.WriteFile(secretJSONPath, []byte(secretJSON), 0o600); err != nil {
		t.Fatalf("write appsettings.audit.json: %v", err)
	}

	webCfgPath := filepath.Join(appDir, "web.config")
	webCfg := `<?xml version="1.0" encoding="utf-8"?>
<configuration>
  <configProtectedData defaultProvider="CustomAppRsaProvider">
    <providers>
      <add name="CustomAppRsaProvider" type="System.Configuration.RsaProtectedConfigurationProvider" keyContainerName="NoOneAppRsaContainer" useMachineContainer="true" />
    </providers>
  </configProtectedData>
  <connectionStrings>
    <add name="WebConfigDb" connectionString="Server=10.1.2.3;Database=webdb;Password=WebCfgPlainPass!456" />
  </connectionStrings>
  <appSettings>
    <add key="ApiMasterSecret" value="webcfg-api-secret-plain-789" />
  </appSettings>
  <system.web>
    <machineKey validationKey="11223344556677889900AABBCCDDEEFF11223344556677889900AABBCCDDEEFF" decryptionKey="FFEEDDCCBBAA00998877665544332211FFEEDDCCBBAA0099" validation="HMACSHA256" decryption="AES" />
    <pages enableViewStateMac="true" viewStateEncryptionMode="Always" validateRequest="true" />
  </system.web>
</configuration>`
	if err := os.WriteFile(webCfgPath, []byte(webCfg), 0o600); err != nil {
		t.Fatalf("write web.config: %v", err)
	}

	poolCfgPath := filepath.Join(appDir, "app_pool.config")
	poolCfg := `<?xml version="1.0" encoding="utf-8"?>
<configuration>
  <system.applicationHost>
    <applicationPools>
      <add name="NoOneAuditAppPool" managedRuntimeVersion="" managedPipelineMode="Integrated">
        <processModel identityType="SpecificUser" userName="CORP\\audit_svc" password="PoolPlainPassword!789" />
      </add>
    </applicationPools>
    <sites>
      <site name="NoOneAppSite" id="101">
        <bindings>
          <binding protocol="http" bindingInformation="*:8080:" />
        </bindings>
        <application path="/" applicationPool="NoOneAuditAppPool">
          <virtualDirectory path="/" physicalPath="C:\inetpub\noone-app" />
        </application>
      </site>
    </sites>
  </system.applicationHost>
</configuration>`
	if err := os.WriteFile(poolCfgPath, []byte(poolCfg), 0o600); err != nil {
		t.Fatalf("write app_pool.config: %v", err)
	}

	csproj := `<Project Sdk="Microsoft.NET.Sdk.Web">
  <PropertyGroup>
    <TargetFramework>net8.0</TargetFramework>
    <AssemblyName>DotNetAuditHost</AssemblyName>
    <Nullable>disable</Nullable>
    <ImplicitUsings>disable</ImplicitUsings>
  </PropertyGroup>
</Project>`

	programCS := `using System;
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

namespace DotNetAuditHostApp
{
    public static class Program
    {
        public static async Task Main(string[] args)
        {
            string pskHex = Environment.GetEnvironmentVariable("NOONE_PSK_HEX") ?? "";
            string baseHex = Environment.GetEnvironmentVariable("NOONE_SITE_BASE_ID_HEX") ?? "";
            string connPath = Path.Combine(AppContext.BaseDirectory, "NoOneConnector_net8.dll");
            var connector = NoOneMiddleware.CreateConnector(
                Convert.FromHexString(pskHex),
                Convert.FromHexString(baseHex),
                File.ReadAllBytes(connPath));
            NoOneMiddleware.Configure(connector);

            string appDir = Environment.GetEnvironmentVariable("NOONE_HOST_APP_DIR") ?? AppContext.BaseDirectory;
            string dpDir = Environment.GetEnvironmentVariable("NOONE_HOST_DP_DIR") ?? Path.Combine(appDir, "dp-keys");

            var builder = WebApplication.CreateBuilder(args);
            builder.Logging.ClearProviders();
            builder.WebHost.UseUrls("http://127.0.0.1:0");

            builder.Configuration.AddJsonFile(Path.Combine(appDir, "appsettings.audit.json"), optional: false, reloadOnChange: false);
            builder.Configuration.AddInMemoryCollection(new Dictionary<string, string>
            {
                { "AppSecrets:SharedKey", "from-memory-winner" },
                { "AppSecrets:MemoryToken", "memory-plaintext-token-007" }
            });
            builder.Configuration.AddEnvironmentVariables("NOONE_AUDIT_");

            builder.Services.AddDataProtection()
                .SetApplicationName("NoOneAuditTestApp")
                .PersistKeysToFileSystem(new DirectoryInfo(dpDir));

            var app = builder.Build();
            app.UseWebSockets();
            app.Use(next => next.UseNoOneManagement());

            // Force creation & persistence of a real IDataProtection key ring entry at startup.
            var dpProvider = app.Services.GetRequiredService<IDataProtectionProvider>();
            dpProvider.CreateProtector("NoOne.Audit.Warmup").Protect("warmup-plaintext");

            app.MapFallback(async context =>
            {
                context.Response.ContentType = "application/json";
                await context.Response.WriteAsync("{\"ok\":true}", context.RequestAborted);
            });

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
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"DotNetAuditHost.csproj": csproj,
		"Program.cs":             programCS,
		"NoOneMiddleware.cs":     string(mwSrc),
	} {
		if err := os.WriteFile(filepath.Join(srcDir, name), []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	buildCtx, buildCancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer buildCancel()
	buildCmd := exec.CommandContext(buildCtx, dotnetBin, "build", filepath.Join(srcDir, "DotNetAuditHost.csproj"), "-c", "Release", "-o", outDir, "--nologo", "-v", "quiet")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("dotnet build DotNetAuditHost failed: %v\n%s", err, string(out))
	}
	if err := os.WriteFile(filepath.Join(outDir, "NoOneConnector_net8.dll"), connBytes, 0o600); err != nil {
		t.Fatalf("copy NoOneConnector_net8.dll: %v", err)
	}

	siteBaseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatalf("DefaultSiteBaseID: %v", err)
	}

	runCtx, runCancel := context.WithCancel(context.Background()) //nolint:usetesting // subprocess lifecycle is managed by t.Cleanup; t.Context() cancels before t.Cleanup
	hostDLL := filepath.Join(outDir, "DotNetAuditHost.dll")
	cmd := exec.CommandContext(runCtx, dotnetBin, hostDLL)
	cmd.Dir = appDir
	cmd.Env = append(os.Environ(),
		"NOONE_PSK_HEX="+hex.EncodeToString(psk),
		"NOONE_SITE_BASE_ID_HEX="+hex.EncodeToString(siteBaseID[:]),
		"NOONE_HOST_APP_DIR="+appDir,
		"NOONE_HOST_DP_DIR="+dpKeyDir,
		"NOONE_AUDIT_ENV_TOKEN=env-plaintext-token-456",
		"APP_POOL_ID=NoOneAuditAppPool",
		"APP_POOL_CONFIG="+poolCfgPath,
		"WEBSITE_SITE_NAME=NoOneAppSite",
		"KUBERNETES_SERVICE_HOST=10.96.0.10",
		"KUBERNETES_SERVICE_PORT=443",
		"NOONE_IMDS_ENDPOINT="+imdsURL,
	)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		runCancel()
		t.Fatal(err)
	}
	logs := &lockedLogBuffer{}
	cmd.Stderr = logs
	if err := cmd.Start(); err != nil {
		runCancel()
		t.Fatalf("start DotNetAuditHost: %v", err)
	}
	t.Cleanup(func() {
		runCancel()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	})

	readyCh := make(chan string, 1)
	go func() {
		r := bufio.NewReader(stdout)
		line, err := r.ReadString('\n')
		if err != nil {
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
			t.Fatalf("DotNetAuditHost failed to report READY (got %q):\n%s", line, logs.String())
		}
		baseURL = strings.TrimSpace(addr)
	case <-time.After(30 * time.Second):
		t.Fatalf("timed out waiting for DotNetAuditHost READY:\n%s", logs.String())
	}

	return &realDotNet8AuditHost{
		baseURL:    baseURL,
		appDir:     appDir,
		dpKeyDir:   dpKeyDir,
		webCfgPath: webCfgPath,
		poolCfg:    poolCfgPath,
		logs:       logs,
	}
}

func startLocalIMDSFixture(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPut && r.URL.Path == "/latest/api/token":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("imds-v2-plaintext-token"))
		case r.Method == http.MethodGet && r.URL.Path == "/latest/meta-data/iam/security-credentials/":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("audit-ec2-role\n"))
		case r.Method == http.MethodGet && r.URL.Path == "/latest/meta-data/iam/security-credentials/audit-ec2-role":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"Code":"Success","AccessKeyId":"AKIAAPPAUDITPLAIN","SecretAccessKey":"appAuditSecretPlain!","Token":"appAuditSessionTokenPlain"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestDotNetConfigAuditRealAspNetCore8Host(t *testing.T) {
	ctx := t.Context()
	imds := startLocalIMDSFixture(t)
	psk := bytes.Repeat([]byte{0x5a}, 32)
	host := startRealDotNet8AuditHost(t, psk, imds.URL)

	svc, err := app.Open(app.Options{WorkspaceDir: evalRealTempDir(t)})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:             "RealDotNet8ConfigAudit",
		Runtime:          "dotnet",
		Endpoint:         host.baseURL + "/agent",
		PSKHex:           hex.EncodeToString(psk),
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	admin := app.AdminActor()
	if _, err := svc.ConnectSite(ctx, admin, site.ID); err != nil {
		t.Fatalf("ConnectSite: %v\n%s", err, host.logs.String())
	}

	// 1. ListSitePlugins reports dotnet.config_audit with schema and net8-universal variant.
	pluginsResp, err := svc.ListSitePlugins(ctx, admin, site.ID)
	if err != nil {
		t.Fatalf("ListSitePlugins: %v", err)
	}
	var auditDesc, shiroDesc *app.BuiltinPluginDescriptor
	for i := range pluginsResp.Builtins {
		switch pluginsResp.Builtins[i].PluginID {
		case assets.PluginIDDotNetConfigAudit:
			auditDesc = &pluginsResp.Builtins[i]
		case assets.PluginIDShiroKey:
			shiroDesc = &pluginsResp.Builtins[i]
		}
	}
	if auditDesc == nil || !auditDesc.Supported || auditDesc.UnsupportedReason != "" || auditDesc.Variant != "net8-universal" || len(auditDesc.ArgsSchema) == 0 {
		t.Fatalf("unexpected dotnet.config_audit descriptor: %+v", auditDesc)
	}
	if shiroDesc == nil || shiroDesc.Supported || shiroDesc.UnsupportedReason != "unsupported_runtime" {
		t.Fatalf("unexpected java.shiro_key descriptor on dotnet site: %+v", shiroDesc)
	}

	// 2. Full audit against real ASP.NET Core 8 Kestrel host + IMDS + web.config + APP_POOL_CONFIG.
	resp, err := svc.ExecBuiltinPlugin(ctx, admin, site.ID, assets.PluginIDDotNetConfigAudit, map[string]string{
		"action":        "audit",
		"config_path":   host.webCfgPath,
		"include_cloud": "1",
		"timeout_ms":    "8000",
	}, 30000)
	if err != nil {
		t.Fatalf("ExecBuiltinPlugin(audit): %v\n%s", err, host.logs.String())
	}
	if resp.Result["ok"] != "1" || resp.Result["z"] != "raw" {
		t.Fatalf("unexpected audit envelope: %+v", resp.Result)
	}
	if resp.Result["host_kind"] != "aspnet_core" || resp.Result["machine_key_present"] != "1" || resp.Result["k8s_detected"] != "1" || resp.Result["cloud_provider"] != "aws" {
		t.Fatalf("unexpected summary scalars: %+v", resp.Result)
	}

	rawJSON := resp.Result["d"]
	for _, forbidden := range []string{"[REDACTED", "••••", "***"} {
		if strings.Contains(rawJSON, forbidden) {
			t.Fatalf("output contains forbidden redaction marker %q: %s", forbidden, rawJSON)
		}
	}
	for _, wantPlaintext := range []string{
		"JsonPlainSecret!123",
		"jwt-plain-key-from-json",
		"from-memory-winner",
		"from-json-overridden",
		"memory-plaintext-token-007",
		"env-plaintext-token-456",
		"NoOneAppRsaContainer",
		"WebCfgPlainPass!456",
		"webcfg-api-secret-plain-789",
		"11223344556677889900AABBCCDDEEFF11223344556677889900AABBCCDDEEFF",
		"PoolPlainPassword!789",
		"imds-v2-plaintext-token",
		"AKIAAPPAUDITPLAIN",
		"appAuditSecretPlain!",
		"appAuditSessionTokenPlain",
	} {
		if !strings.Contains(rawJSON, wantPlaintext) {
			t.Fatalf("audit JSON omitted plaintext value %q\nJSON=%s", wantPlaintext, rawJSON)
		}
	}

	var doc struct {
		Runtime struct {
			Language string `json:"language"`
			HostKind string `json:"host_kind"`
		} `json:"runtime"`
		AspNetCoreConfig struct {
			Available              bool `json:"available"`
			ConfigurationAvailable bool `json:"configuration_available"`
			ServicesTotal          int  `json:"services_total"`
			EntryCount             int  `json:"entry_count"`
			Entries                []struct {
				Key      string `json:"key"`
				Value    string `json:"value"`
				Provider string `json:"provider"`
			} `json:"entries"`
			RawOverrides []struct {
				Key      string `json:"key"`
				Provider string `json:"provider"`
				Value    string `json:"value"`
			} `json:"raw_overrides"`
		} `json:"aspnetcore_config"`
		ProtectedConfig struct {
			ConfigExists bool `json:"config_exists"`
		} `json:"protected_config"`
		MachineKey struct {
			Present            bool   `json:"present"`
			ValidationKey      string `json:"validation_key"`
			EnableViewStateMac string `json:"enable_view_state_mac"`
		} `json:"machine_key"`
		DataProtection struct {
			Available             bool   `json:"available"`
			XMLRepositoryLocation string `json:"xml_repository_location"`
			Keys                  []struct {
				KeyID           string `json:"key_id"`
				MasterKeyBase64 string `json:"master_key_base64"`
				MasterKeyHex    string `json:"master_key_hex"`
				DescriptorXML   string `json:"descriptor_xml"`
			} `json:"keys"`
			KeyFiles []struct {
				Filename string `json:"filename"`
				XML      string `json:"xml"`
			} `json:"key_files"`
		} `json:"data_protection"`
		IISConfig struct {
			AppPoolID        string `json:"app_pool_id"`
			WebsiteSiteName  string `json:"website_site_name"`
			ApplicationPools []struct {
				Name     string `json:"name"`
				UserName string `json:"user_name"`
				Password string `json:"password"`
			} `json:"application_pools"`
			Sites []struct {
				Name string `json:"name"`
			} `json:"sites"`
		} `json:"iis_config"`
		CloudK8s struct {
			Kubernetes struct {
				Detected    bool   `json:"detected"`
				ServiceHost string `json:"service_host"`
				ServicePort string `json:"service_port"`
			} `json:"kubernetes"`
			Cloud struct {
				Provider    string `json:"provider"`
				IMDSv1Open  bool   `json:"imdsv1_open"`
				IMDSv2Token string `json:"imdsv2_token"`
				IAMRole     string `json:"iam_role"`
			} `json:"cloud"`
		} `json:"cloud_k8s"`
	}
	if err := json.Unmarshal([]byte(rawJSON), &doc); err != nil {
		t.Fatalf("unmarshal audit JSON: %v", err)
	}
	if !doc.AspNetCoreConfig.Available || !doc.AspNetCoreConfig.ConfigurationAvailable || doc.AspNetCoreConfig.ServicesTotal == 0 || doc.AspNetCoreConfig.EntryCount == 0 {
		t.Fatalf("unexpected aspnetcore_config section: %+v", doc.AspNetCoreConfig)
	}
	foundWinningShared := false
	for _, e := range doc.AspNetCoreConfig.Entries {
		if e.Key == "AppSecrets:SharedKey" && e.Value == "from-memory-winner" {
			foundWinningShared = true
		}
	}
	if !foundWinningShared || len(doc.AspNetCoreConfig.RawOverrides) == 0 {
		t.Fatalf("expected winning AppSecrets:SharedKey and raw_overrides, entries=%+v overrides=%+v", doc.AspNetCoreConfig.Entries, doc.AspNetCoreConfig.RawOverrides)
	}
	if !doc.ProtectedConfig.ConfigExists || !doc.MachineKey.Present || doc.MachineKey.EnableViewStateMac != "true" {
		t.Fatalf("unexpected web.config / machineKey result: prot=%+v mk=%+v", doc.ProtectedConfig, doc.MachineKey)
	}
	if !doc.DataProtection.Available || len(doc.DataProtection.Keys) == 0 || len(doc.DataProtection.KeyFiles) == 0 {
		t.Fatalf("expected live IDataProtection keys and XML key files: %+v", doc.DataProtection)
	}
	if doc.DataProtection.Keys[0].MasterKeyBase64 == "" || doc.DataProtection.Keys[0].MasterKeyHex == "" || !strings.Contains(doc.DataProtection.KeyFiles[0].XML, "<masterKey") {
		t.Fatalf("expected plaintext IDataProtection master key material: %+v", doc.DataProtection.Keys[0])
	}
	if doc.IISConfig.AppPoolID != "NoOneAuditAppPool" || len(doc.IISConfig.ApplicationPools) == 0 || doc.IISConfig.ApplicationPools[0].Password != "PoolPlainPassword!789" {
		t.Fatalf("unexpected iis_config result: %+v", doc.IISConfig)
	}
	if !doc.CloudK8s.Kubernetes.Detected || doc.CloudK8s.Kubernetes.ServiceHost != "10.96.0.10" || doc.CloudK8s.Cloud.Provider != "aws" || !doc.CloudK8s.Cloud.IMDSv1Open {
		t.Fatalf("unexpected cloud_k8s result: %+v", doc.CloudK8s)
	}

	// 3. Individual dimension calls work cleanly.
	for _, action := range []string{"aspnetcore_config", "protected_config", "machine_key", "data_protection", "iis_config", "cloud_k8s"} {
		args := map[string]string{"action": action}
		switch action {
		case "iis_config":
			args["config_path"] = host.poolCfg
		case "protected_config", "machine_key":
			args["config_path"] = host.webCfgPath
		}
		dimResp, derr := svc.ExecBuiltinPlugin(ctx, admin, site.ID, assets.PluginIDDotNetConfigAudit, args, 15000)
		if derr != nil || dimResp == nil || dimResp.Result["ok"] != "1" || dimResp.Result["action"] != action {
			t.Fatalf("individual action %q failed: resp=%+v err=%v", action, dimResp, derr)
		}
	}

	// 4. Schema validation rejects invalid action before dispatch.
	if _, err := svc.ExecBuiltinPlugin(ctx, admin, site.ID, assets.PluginIDDotNetConfigAudit, map[string]string{"action": "bogus"}, 10000); !errors.Is(err, app.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for invalid action, got %v", err)
	}

	// 5. allowed_roots rejects out-of-bounds config_path before dispatch.
	outsideDir := evalRealTempDir(t)
	outsideCfg := filepath.Join(outsideDir, "outside.config")
	if err := os.WriteFile(outsideCfg, []byte("<configuration/>"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = svc.ExecBuiltinPlugin(ctx, admin, site.ID, assets.PluginIDDotNetConfigAudit, map[string]string{
		"action":        "machine_key",
		"config_path":   outsideCfg,
		"allowed_roots": host.appDir,
	}, 10000)
	var fsErr *fsmanager.Error
	var jeErr *javaexec.Error
	fsDenied := errors.As(err, &fsErr) && fsErr.Code == "permission_denied"
	pathDenied := errors.As(err, &jeErr) && jeErr.Code == "path_not_allowed"
	if !fsDenied && !pathDenied {
		t.Fatalf("expected allowed_roots rejection for out-of-bounds config_path, got %v", err)
	}

	// 6. Verify audit log recorded plugin.exec with high_risk / ok.
	count, err := svc.CountActivityFiltered(ctx, store.ActivityFilter{SiteID: site.ID, Action: "plugin.exec", Decision: "allow"})
	if err != nil || count == 0 {
		t.Fatalf("expected plugin.exec activity logs, count=%d err=%v", count, err)
	}
}

func TestDotNetConfigAuditJsonBudgetOverflow(t *testing.T) {
	ctx := t.Context()
	bigBlob := strings.Repeat("B", 130*1024)
	imdsPayload := `{"Code":"Success","AccessKeyId":"AKIABUDGETTEST","SecretAccessKey":"budgetSecretPlain","Blob":"` + bigBlob + `"}`
	imds := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPut && r.URL.Path == "/latest/api/token":
			_, _ = w.Write([]byte("budget-imds-v2-token"))
		case r.Method == http.MethodGet && r.URL.Path == "/latest/meta-data/iam/security-credentials/":
			_, _ = w.Write([]byte("budget-role\n"))
		case r.Method == http.MethodGet && r.URL.Path == "/latest/meta-data/iam/security-credentials/budget-role":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(imdsPayload))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(imds.Close)

	psk := bytes.Repeat([]byte{0x5b}, 32)
	host := startRealDotNet8AuditHost(t, psk, imds.URL)

	var sb strings.Builder
	sb.WriteString("<?xml version=\"1.0\" encoding=\"utf-8\"?>\n<configuration>\n  <appSettings>\n")
	val400 := strings.Repeat("V", 400)
	for i := range 400 {
		fmt.Fprintf(&sb, "    <add key=\"BudgetKey_%03d\" value=\"%s\" />\n", i, val400)
	}
	sb.WriteString("  </appSettings>\n</configuration>\n")
	bigWebCfg := filepath.Join(host.appDir, "web.budget.config")
	if err := os.WriteFile(bigWebCfg, []byte(sb.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	svc, err := app.Open(app.Options{WorkspaceDir: evalRealTempDir(t)})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:             "RealDotNet8ConfigAuditBudget",
		Runtime:          "dotnet",
		Endpoint:         host.baseURL + "/agent",
		PSKHex:           hex.EncodeToString(psk),
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	admin := app.AdminActor()
	if _, err := svc.ConnectSite(ctx, admin, site.ID); err != nil {
		t.Fatalf("ConnectSite: %v\n%s", err, host.logs.String())
	}

	resp, err := svc.ExecBuiltinPlugin(ctx, admin, site.ID, assets.PluginIDDotNetConfigAudit, map[string]string{
		"action":        "audit",
		"config_path":   bigWebCfg,
		"include_cloud": "1",
		"timeout_ms":    "10000",
	}, 30000)
	if err != nil {
		t.Fatalf("ExecBuiltinPlugin(budget audit): %v", err)
	}
	if resp.Result["ok"] != "1" || resp.Result["truncated"] != "1" {
		t.Fatalf("expected ok=1 truncated=1, got ok=%q truncated=%q", resp.Result["ok"], resp.Result["truncated"])
	}
	rawJSON := resp.Result["d"]
	if len(rawJSON) > 196608 {
		t.Fatalf("dotnet.config_audit JSON length = %d, exceeds 196608 byte budget", len(rawJSON))
	}
	if !json.Valid([]byte(rawJSON)) {
		t.Fatalf("truncated dotnet.config_audit output is not valid JSON (len=%d)", len(rawJSON))
	}
}
