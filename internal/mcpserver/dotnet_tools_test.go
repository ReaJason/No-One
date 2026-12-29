package mcpserver_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"noone/internal/app"
	"noone/internal/comm/envelope"
	"noone/internal/mcpserver"
	"noone/internal/store"
)

type mcpDotNetHost struct {
	baseURL    string
	appDir     string
	webCfgPath string
	logs       *mcpLockedBuf
}

type mcpLockedBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *mcpLockedBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *mcpLockedBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func evalRealTempDirMCP(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if realDir, err := filepath.EvalSymlinks(dir); err == nil && realDir != "" {
		return realDir
	}
	return dir
}

func mcpRepoRoot(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot resolve test file path")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", ".."))
}

func mcpHostNativeTriple(t *testing.T) (normOS, normArch, bits string) {
	t.Helper()
	switch runtime.GOOS {
	case "darwin", "linux", "windows":
		normOS = runtime.GOOS
	default:
		t.Skipf("unsupported host OS %s", runtime.GOOS)
	}
	switch runtime.GOARCH {
	case "arm64":
		normArch = "aarch64"
		bits = "64"
	case "amd64":
		normArch = "x86_64"
		bits = "64"
	case "386":
		normArch = "x86"
		bits = "32"
	default:
		t.Skipf("unsupported host arch %s", runtime.GOARCH)
	}
	return normOS, normArch, bits
}

func mcpBuildExit42Shellcode(arch string) []byte {
	if arch == "aarch64" {
		return []byte{0x40, 0x05, 0x80, 0x52, 0xc0, 0x03, 0x5f, 0xd6}
	}
	return []byte{0xb8, 0x2a, 0x00, 0x00, 0x00, 0xc3}
}

func mcpBuildMinimalPE64() []byte {
	buf := make([]byte, 256)
	buf[0] = 'M'
	buf[1] = 'Z'
	buf[60] = 0x80
	buf[0x80] = 'P'
	buf[0x81] = 'E'
	buf[0x84] = 0x64
	buf[0x85] = 0x86
	return buf
}

func startMCPRealDotNet8Host(t *testing.T, allowedDir string, psk []byte) *mcpDotNetHost {
	t.Helper()
	dotnetBin, err := exec.LookPath("dotnet")
	if err != nil {
		t.Skip("dotnet SDK not installed")
	}
	root := mcpRepoRoot(t)
	mwSrc, err := os.ReadFile(filepath.Join(root, "connectors", "dotnet", "NoOneMiddleware.cs"))
	if err != nil {
		t.Fatalf("read NoOneMiddleware.cs: %v", err)
	}
	connBytes, err := os.ReadFile(filepath.Join(root, "internal", "assets", "dist", "NoOneConnector_net8.dll"))
	if err != nil {
		t.Fatalf("read NoOneConnector_net8.dll: %v", err)
	}

	imdsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPut && r.URL.Path == "/latest/api/token":
			_, _ = w.Write([]byte("mcp-imds-v2-token"))
		case r.Method == http.MethodGet && r.URL.Path == "/latest/meta-data/iam/security-credentials/":
			_, _ = w.Write([]byte("mcp-iam-role\n"))
		case r.Method == http.MethodGet && r.URL.Path == "/latest/meta-data/iam/security-credentials/mcp-iam-role":
			_, _ = w.Write([]byte(`{"Code":"Success","AccessKeyId":"AKIAMCPPLAINKEY","SecretAccessKey":"mcpSecretKeyPlain!"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(imdsSrv.Close)

	appDir := filepath.Join(allowedDir, "app")
	dpDir := filepath.Join(appDir, "dp-keys")
	if err := os.MkdirAll(dpDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "appsettings.mcp.json"), []byte(`{"McpSecret":"mcp-json-plain-secret-01"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	webCfgPath := filepath.Join(appDir, "web.config")
	if err := os.WriteFile(webCfgPath, []byte(`<?xml version="1.0" encoding="utf-8"?>
<configuration>
  <connectionStrings><add name="McpDb" connectionString="Password=McpWebCfgPlainPass!" /></connectionStrings>
  <system.web><machineKey validationKey="AABBCCDD11223344AABBCCDD11223344" decryptionKey="11223344AABBCCDD" /></system.web>
</configuration>`), 0o600); err != nil {
		t.Fatal(err)
	}
	poolCfgPath := filepath.Join(appDir, "app_pool.config")
	if err := os.WriteFile(poolCfgPath, []byte(`<?xml version="1.0" encoding="utf-8"?>
<configuration><system.applicationHost><applicationPools>
  <add name="McpPool"><processModel identityType="SpecificUser" userName="svc_mcp" password="McpPoolPlainPassword!" /></add>
</applicationPools><sites><site name="McpSite" id="7"><bindings><binding protocol="http" bindingInformation="*:8080:" /></bindings></site></sites></system.applicationHost></configuration>`), 0o600); err != nil {
		t.Fatal(err)
	}

	csproj := `<Project Sdk="Microsoft.NET.Sdk.Web">
  <PropertyGroup>
    <TargetFramework>net8.0</TargetFramework>
    <AssemblyName>DotNetMcpHost</AssemblyName>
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

namespace DotNetMcpHostApp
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
            builder.Configuration.AddJsonFile(Path.Combine(appDir, "appsettings.mcp.json"), optional: false, reloadOnChange: false);
            builder.Configuration.AddInMemoryCollection(new Dictionary<string, string> { { "McpMemKey", "mcp-mem-plain-value" } });
            builder.Services.AddDataProtection().SetApplicationName("NoOneMcpApp").PersistKeysToFileSystem(new DirectoryInfo(dpDir));

            var app = builder.Build();
            app.Use(next => next.UseNoOneManagement());
            app.Services.GetRequiredService<IDataProtectionProvider>().CreateProtector("NoOne.MCP").Protect("warmup");
            app.MapFallback(async context => await context.Response.WriteAsync("ok", context.RequestAborted));

            await app.StartAsync();
            var address = app.Services.GetRequiredService<IServer>().Features.Get<IServerAddressesFeature>().Addresses.First();
            Console.WriteLine("READY:" + address);
            Console.Out.Flush();
            await app.WaitForShutdownAsync();
        }
    }
}`

	buildWork := evalRealTempDirMCP(t)
	srcDir := filepath.Join(buildWork, "src")
	outDir := filepath.Join(buildWork, "out")
	if err := os.MkdirAll(srcDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"DotNetMcpHost.csproj": csproj,
		"Program.cs":           programCS,
		"NoOneMiddleware.cs":   string(mwSrc),
	} {
		if err := os.WriteFile(filepath.Join(srcDir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	bCtx, bCancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer bCancel()
	if out, berr := exec.CommandContext(bCtx, dotnetBin, "build", filepath.Join(srcDir, "DotNetMcpHost.csproj"), "-c", "Release", "-o", outDir, "--nologo", "-v", "quiet").CombinedOutput(); berr != nil {
		t.Fatalf("dotnet build DotNetMcpHost failed: %v\n%s", berr, string(out))
	}
	if err := os.WriteFile(filepath.Join(outDir, "NoOneConnector_net8.dll"), connBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	siteBaseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	rCtx, rCancel := context.WithCancel(context.Background()) //nolint:usetesting // subprocess lifecycle is managed by t.Cleanup; t.Context() cancels before t.Cleanup
	cmd := exec.CommandContext(rCtx, dotnetBin, filepath.Join(outDir, "DotNetMcpHost.dll"))
	cmd.Dir = appDir
	cmd.Env = append(os.Environ(),
		"NOONE_PSK_HEX="+hex.EncodeToString(psk),
		"NOONE_SITE_BASE_ID_HEX="+hex.EncodeToString(siteBaseID[:]),
		"NOONE_HOST_APP_DIR="+appDir,
		"NOONE_HOST_DP_DIR="+dpDir,
		"APP_POOL_ID=McpPool",
		"APP_POOL_CONFIG="+poolCfgPath,
		"KUBERNETES_SERVICE_HOST=10.96.0.20",
		"KUBERNETES_SERVICE_PORT=443",
		"NOONE_IMDS_ENDPOINT="+imdsSrv.URL,
	)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		rCancel()
		t.Fatal(err)
	}
	logs := &mcpLockedBuf{}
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
			t.Fatalf("DotNetMcpHost failed READY (got %q):\n%s", line, logs.String())
		}
		baseURL = strings.TrimSpace(addr)
	case <-time.After(30 * time.Second):
		t.Fatalf("DotNetMcpHost READY timeout:\n%s", logs.String())
	}

	return &mcpDotNetHost{
		baseURL:    baseURL,
		appDir:     appDir,
		webCfgPath: webCfgPath,
		logs:       logs,
	}
}

func TestDotNetMCPToolsRealHostProjectionScopeOpsecAndExecution(t *testing.T) {
	hostOS, hostArch, hostBits := mcpHostNativeTriple(t)
	ctx := t.Context()

	sandbox := evalRealTempDirMCP(t)
	allowedDir := filepath.Join(sandbox, "allowed")
	outsideDir := filepath.Join(sandbox, "outside")
	if err := os.MkdirAll(allowedDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outsideDir, 0o700); err != nil {
		t.Fatal(err)
	}

	psk := make([]byte, 32)
	for i := range psk {
		psk[i] = byte(0x31 + i)
	}
	host := startMCPRealDotNet8Host(t, allowedDir, psk)

	svc := openTestApp(t)
	issued, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}
	mcpSrv := mcpserver.New(svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("start MCP server: %v", err)
	}
	t.Cleanup(func() { _ = mcpSrv.Stop(context.Background()) }) //nolint:usetesting // t.Context() is already canceled during t.Cleanup

	dotnetSite, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:             "MCP-Real-DotNet8",
		Runtime:          "dotnet",
		Endpoint:         host.baseURL + "/agent",
		PSKHex:           hex.EncodeToString(psk),
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatalf("CreateSite(dotnet): %v", err)
	}
	if _, err := svc.ConnectSite(ctx, app.AdminActor(), dotnetSite.ID); err != nil {
		t.Fatalf("ConnectSite(dotnet): %v\n%s", err, host.logs.String())
	}

	javaSite, err := svc.CreateSite(ctx, app.CreateSiteInput{Name: "MCP-Java", Runtime: "java"})
	if err != nil {
		t.Fatalf("CreateSite(java): %v", err)
	}
	phpSite, err := svc.CreateSite(ctx, app.CreateSiteInput{Name: "MCP-PHP", Runtime: "php"})
	if err != nil {
		t.Fatalf("CreateSite(php): %v", err)
	}

	sess := connectMCP(t, st.URL, issued.Token)

	// 1. Verify runtime projection & [NO OPSEC] tool descriptions.
	listScopedTools := func(siteID string) map[string]string {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, st.URL+"?site_id="+siteID, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Authorization", "Bearer "+issued.Token)
		resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var rpc struct {
			Result struct {
				Tools []struct {
					Name        string `json:"name"`
					Description string `json:"description"`
				} `json:"tools"`
			} `json:"result"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&rpc); err != nil {
			t.Fatal(err)
		}
		out := make(map[string]string, len(rpc.Result.Tools))
		for _, tool := range rpc.Result.Tools {
			out[tool.Name] = tool.Description
		}
		return out
	}

	newTools := []string{
		"audit_dotnet_config",
		"inspect_dotnet_native",
		"execute_dotnet_native_shellcode",
		"execute_dotnet_native_pe",
	}
	dotnetListed := listScopedTools(dotnetSite.ID)
	javaListed := listScopedTools(javaSite.ID)
	phpListed := listScopedTools(phpSite.ID)
	for _, toolName := range newTools {
		desc, ok := dotnetListed[toolName]
		if !ok {
			t.Fatalf(".NET tools/list missing %q", toolName)
		}
		if !strings.HasPrefix(desc, "[NO OPSEC] ") {
			t.Fatalf("tool %q description missing [NO OPSEC] prefix: %q", toolName, desc)
		}
		if _, leaked := javaListed[toolName]; leaked {
			t.Fatalf("Java tools/list unexpectedly exposed %q", toolName)
		}
		if _, leaked := phpListed[toolName]; leaked {
			t.Fatalf("PHP tools/list unexpectedly exposed %q", toolName)
		}
	}

	getSupported := func(siteID string) []string {
		raw := callToolOK(t, ctx, sess, "get_site", map[string]any{"site_id": siteID})
		var payload struct {
			Site struct {
				SupportedTools []string `json:"supported_tools"`
			} `json:"site"`
		}
		if err := json.Unmarshal([]byte(raw), &payload); err != nil {
			t.Fatal(err)
		}
		return payload.Site.SupportedTools
	}
	dotnetSupported := getSupported(dotnetSite.ID)
	javaSupported := getSupported(javaSite.ID)
	for _, toolName := range newTools {
		if !slices.Contains(dotnetSupported, toolName) {
			t.Errorf(".NET get_site.supported_tools missing %q", toolName)
		}
		if slices.Contains(javaSupported, toolName) {
			t.Errorf("Java get_site.supported_tools unexpectedly contains %q", toolName)
		}
	}

	// 2. Non-.NET site fails with unsupported_runtime.
	if _, err := svc.SetMCPSitePermission(ctx, javaSite.ID, app.MCPSitePermissionInput{
		Scopes: []string{app.ScopePluginManage, app.ScopeCodeExecRead, app.ScopeNativeExecute},
	}); err != nil {
		t.Fatal(err)
	}
	exit42 := mcpBuildExit42Shellcode(hostArch)
	assertToolErrorContains(t, ctx, sess, "audit_dotnet_config", map[string]any{"site_id": javaSite.ID}, "unsupported_runtime")
	assertToolErrorContains(t, ctx, sess, "inspect_dotnet_native", map[string]any{"site_id": javaSite.ID}, "unsupported_runtime")
	assertToolErrorContains(t, ctx, sess, "execute_dotnet_native_shellcode", map[string]any{
		"site_id":       javaSite.ID,
		"payload_hex":   hex.EncodeToString(exit42),
		"declared_os":   hostOS,
		"declared_arch": hostArch,
		"declared_bits": hostBits,
	}, "unsupported_runtime")
	assertToolErrorContains(t, ctx, sess, "execute_dotnet_native_pe", map[string]any{
		"site_id":     javaSite.ID,
		"payload_b64": base64.StdEncoding.EncodeToString(mcpBuildMinimalPE64()),
	}, "unsupported_runtime")

	// 3. Scope filtering: codeexec:read permits inspect_dotnet_native only.
	if _, err := svc.SetMCPSitePermission(ctx, dotnetSite.ID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopeCodeExecRead},
		AllowedRoots: []string{allowedDir},
	}); err != nil {
		t.Fatal(err)
	}
	probeText := callToolOK(t, ctx, sess, "inspect_dotnet_native", map[string]any{
		"site_id":       dotnetSite.ID,
		"staging_path":  allowedDir,
		"verify_helper": true,
	})
	if !strings.Contains(probeText, "HELPER_OK") || !strings.Contains(probeText, `"opsec_operation":"dotnet.native.read"`) {
		t.Fatalf("inspect_dotnet_native unexpected output: %s", probeText)
	}
	assertToolErrorContains(t, ctx, sess, "audit_dotnet_config", map[string]any{"site_id": dotnetSite.ID}, "authorization_required")
	assertToolErrorContains(t, ctx, sess, "execute_dotnet_native_shellcode", map[string]any{
		"site_id":       dotnetSite.ID,
		"payload_hex":   hex.EncodeToString(exit42),
		"declared_os":   hostOS,
		"declared_arch": hostArch,
		"declared_bits": hostBits,
	}, "authorization_required")
	assertToolErrorContains(t, ctx, sess, "execute_dotnet_native_pe", map[string]any{
		"site_id":     dotnetSite.ID,
		"payload_b64": base64.StdEncoding.EncodeToString(mcpBuildMinimalPE64()),
	}, "authorization_required")

	// 4. Grant all 3 scopes with allowed_roots and test boundaries + real executions.
	if _, err := svc.SetMCPSitePermission(ctx, dotnetSite.ID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopePluginManage, app.ScopeCodeExecRead, app.ScopeNativeExecute},
		AllowedRoots: []string{allowedDir},
	}); err != nil {
		t.Fatal(err)
	}

	outsideCfg := filepath.Join(outsideDir, "outside.config")
	outsideBin := filepath.Join(outsideDir, "outside.bin")
	if err := os.WriteFile(outsideCfg, []byte("<configuration/>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outsideBin, exit42, 0o600); err != nil {
		t.Fatal(err)
	}
	symlinkBin := filepath.Join(allowedDir, "mcp-escape.bin")
	if err := os.Symlink(outsideBin, symlinkBin); err != nil {
		t.Fatal(err)
	}

	assertToolErrorContains(t, ctx, sess, "audit_dotnet_config", map[string]any{
		"site_id":     dotnetSite.ID,
		"config_path": outsideCfg,
	}, "allowed_roots")
	assertToolErrorContains(t, ctx, sess, "inspect_dotnet_native", map[string]any{
		"site_id":      dotnetSite.ID,
		"staging_path": outsideDir,
	}, "allowed_roots")
	assertToolErrorContains(t, ctx, sess, "execute_dotnet_native_shellcode", map[string]any{
		"site_id":       dotnetSite.ID,
		"payload_path":  outsideBin,
		"declared_os":   hostOS,
		"declared_arch": hostArch,
		"declared_bits": hostBits,
	}, "allowed_roots")
	symRes, symErr := sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "execute_dotnet_native_shellcode",
		Arguments: map[string]any{
			"site_id":       dotnetSite.ID,
			"payload_path":  symlinkBin,
			"declared_os":   hostOS,
			"declared_arch": hostArch,
			"declared_bits": hostBits,
		},
	})
	if symErr != nil {
		t.Fatalf("CallTool(symlink shellcode) protocol error: %v", symErr)
	}
	symText := extractText(symRes)
	if !strings.Contains(symText, `"error_code":"path_not_allowed"`) || !strings.Contains(symText, "allowed_roots") {
		t.Fatalf("symlink payload_path expected path_not_allowed rejection, got IsError=%v text=%s", symRes.IsError, symText)
	}
	assertToolErrorContains(t, ctx, sess, "execute_dotnet_native_pe", map[string]any{
		"site_id":      dotnetSite.ID,
		"payload_path": outsideBin,
	}, "allowed_roots")

	// Verify deny audit rows were written.
	for _, action := range []string{
		"mcp.audit_dotnet_config",
		"mcp.inspect_dotnet_native",
		"mcp.execute_dotnet_native_shellcode",
		"mcp.execute_dotnet_native_pe",
	} {
		cnt, cerr := svc.CountActivityFiltered(ctx, store.ActivityFilter{SiteID: dotnetSite.ID, Action: action, Decision: "deny"})
		if cerr != nil || cnt == 0 {
			t.Fatalf("expected deny audit rows for %s, cnt=%d err=%v", action, cnt, cerr)
		}
	}

	// 5. Real audit_dotnet_config execution over MCP returns plaintext secrets & OPSEC metadata.
	auditText := callToolOK(t, ctx, sess, "audit_dotnet_config", map[string]any{
		"site_id":       dotnetSite.ID,
		"action":        "audit",
		"config_path":   host.webCfgPath,
		"include_cloud": true,
	})
	if !strings.Contains(auditText, `"opsec_operation":"plugin.exec"`) || !strings.Contains(auditText, "NO OPSEC:") {
		t.Fatalf("audit_dotnet_config missing OPSEC metadata: %s", auditText)
	}
	var auditResp struct {
		Result struct {
			OK string `json:"ok"`
			D  string `json:"d"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(auditText), &auditResp); err != nil {
		t.Fatalf("unmarshal audit_dotnet_config response: %v", err)
	}
	if auditResp.Result.OK != "1" {
		t.Fatalf("audit_dotnet_config result ok=%q, want 1", auditResp.Result.OK)
	}
	for _, wantPlain := range []string{
		"mcp-json-plain-secret-01",
		"mcp-mem-plain-value",
		"McpWebCfgPlainPass!",
		"McpPoolPlainPassword!",
		"AKIAMCPPLAINKEY",
		"mcpSecretKeyPlain!",
		"<masterKey",
	} {
		if !strings.Contains(auditResp.Result.D, wantPlain) {
			t.Fatalf("audit_dotnet_config omitted plaintext %q: %s", wantPlain, auditResp.Result.D)
		}
	}

	// 6. Real execute_dotnet_native_shellcode over MCP executes exit-42 shellcode and includes OPSEC metadata.
	scText := callToolOK(t, ctx, sess, "execute_dotnet_native_shellcode", map[string]any{
		"site_id":       dotnetSite.ID,
		"payload_hex":   hex.EncodeToString(exit42),
		"declared_os":   hostOS,
		"declared_arch": hostArch,
		"declared_bits": hostBits,
	})
	if !strings.Contains(scText, `"exit_code":"42"`) || !strings.Contains(scText, `"opsec_operation":"dotnet.native.payload"`) {
		t.Fatalf("execute_dotnet_native_shellcode unexpected output: %s", scText)
	}

	// 7. execute_dotnet_native_pe on non-Windows returns unsupported_platform.
	if hostOS != "windows" {
		assertToolErrorContains(t, ctx, sess, "execute_dotnet_native_pe", map[string]any{
			"site_id":     dotnetSite.ID,
			"payload_b64": base64.StdEncoding.EncodeToString(mcpBuildMinimalPE64()),
		}, "unsupported_platform")
	}
}
