package app_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/sessiontest"
	"noone/internal/diag"
	"noone/internal/dotnetexec"
	"noone/internal/store"
)

func buildTestManagedAssemblyDLL(t *testing.T, className, csBody string) []byte {
	t.Helper()
	dotnetBin := requireDotNetSDKForAppTest(t)
	tmpDir := evalRealTempDir(t)
	projDir := filepath.Join(tmpDir, "asmproj")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatalf("mkdir asmproj: %v", err)
	}
	csproj := `<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <TargetFramework>net8.0</TargetFramework>
    <AssemblyName>` + className + `</AssemblyName>
    <ImplicitUsings>disable</ImplicitUsings>
    <Nullable>disable</Nullable>
  </PropertyGroup>
</Project>`
	if err := os.WriteFile(filepath.Join(projDir, className+".csproj"), []byte(csproj), 0o644); err != nil {
		t.Fatalf("write csproj: %v", err)
	}
	if err := os.WriteFile(filepath.Join(projDir, className+".cs"), []byte(csBody), 0o644); err != nil {
		t.Fatalf("write cs: %v", err)
	}
	outDir := filepath.Join(tmpDir, "out")
	cmd := exec.Command(dotnetBin, "build", projDir, "-c", "Release", "-o", outDir, "--nologo")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("dotnet build sample assembly failed: %v\n%s", err, out)
	}
	dllPath := filepath.Join(outDir, className+".dll")
	raw, err := os.ReadFile(dllPath)
	if err != nil {
		t.Fatalf("read compiled dll: %v", err)
	}
	return raw
}

func makeTestBundleZip(t *testing.T, name string, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(name)
	if err != nil {
		t.Fatalf("zip create: %v", err)
	}
	if _, err := w.Write(data); err != nil {
		t.Fatalf("zip write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

func TestDotNetExecStatusLegacyUpgradeHostResetAndCleanup(t *testing.T) {
	ctx := context.Background()
	svc, err := app.Open(app.Options{WorkspaceDir: t.TempDir()})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	defer func() { _ = svc.Close() }()

	admin := app.AdminActor()
	psk := make([]byte, 32)
	for i := range psk {
		psk[i] = byte(0x31 + i)
	}

	boolTrue := true
	snapBody, _ := json.Marshal(&diag.SysInfoSnapshot{
		SchemaVersion: "1.0",
		Runtime: diag.RuntimeInfo{
			Language:        "dotnet",
			LanguageVersion: ".NET 8.0.1",
			Framework:       "ASP.NET Core",
			SAPIOrHost:      "kestrel",
			Details: &diag.RuntimeDetails{
				DotNet: &diag.DotNetDetails{
					CLRVersion:           "8.0.1",
					IsCore:               true,
					DynamicCodeSupported: &boolTrue,
					DynamicCodeCompiled:  &boolTrue,
				},
			},
		},
		Host: diag.HostInfo{Hostname: "dn-host", OSFamily: "linux", Arch: "amd64"},
	})

	var remoteCalls atomic.Int32
	var trackCalls atomic.Bool
	hostID := "host-alpha"
	legacySrv, _ := sessiontest.NewServer(t, psk, func(_ context.Context, req map[string]any) map[string]any {
		if trackCalls.Load() {
			remoteCalls.Add(1)
		}
		switch ntlv.ScalarString(req["plugin_id"]) {
		case assets.PluginIDDiagSysInfo:
			return map[string]any{
				"status":     "ok",
				"runtime":    "dotnet",
				"plugin_id":  assets.PluginIDDiagSysInfo,
				"plugin_ver": "1.0.0",
				"cache_mode": "inline",
				"data": map[string]any{
					"schema": "1.0",
					"data":   snapBody,
				},
			}
		case dotnetexec.SnippetPluginID:
			return map[string]any{
				"status":     "ok",
				"runtime":    "dotnet",
				"plugin_id":  dotnetexec.SnippetPluginID,
				"plugin_ver": dotnetexec.PluginVersion,
				"data": map[string]any{
					"ok":               true,
					"backend":          "roslyn",
					"mode":             "body",
					"assembly_name":    "LegacySnippet",
					"entry_class":      "NoOneSnippetBody",
					"assembly_bytes":   []byte("MZ\x90\x00snippet"),
					"user_line_offset": 12,
					"host_id":          hostID,
				},
			}
		default:
			return map[string]any{"status": "ok"}
		}
	})

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:             "Legacy-DotNet",
		Runtime:          "dotnet",
		Endpoint:         legacySrv.URL,
		PSKHex:           hex.EncodeToString(psk),
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	if _, _, err := svc.CollectSnapshot(ctx, admin, site.ID, ""); err != nil {
		t.Fatalf("CollectSnapshot: %v", err)
	}
	trackCalls.Store(true)

	// 1. GetDotNetExecStatusWithOptions(..., includeSnapshot=false) makes zero remote RPCs and sets snapshot_omitted=true.
	omitted, err := svc.GetDotNetExecStatusWithOptions(ctx, admin, site.ID, false)
	if err != nil {
		t.Fatalf("GetDotNetExecStatusWithOptions(false): %v", err)
	}
	if !omitted.SnapshotOmitted || omitted.SnapshotObservedAt != "" {
		t.Fatalf("expected snapshot_omitted=true and empty snapshot_observed_at, got %+v", omitted)
	}
	if remoteCalls.Load() != 0 {
		t.Fatalf("GetDotNetExecStatus made %d remote calls, want 0", remoteCalls.Load())
	}

	// 2. Full local status reads snapshot without remote RPC.
	fullStatus, err := svc.GetDotNetExecStatus(ctx, admin, site.ID)
	if err != nil {
		t.Fatalf("GetDotNetExecStatus: %v", err)
	}
	if fullStatus.SnapshotOmitted || fullStatus.SnapshotObservedAt == "" || fullStatus.Compiler.Engine != "roslyn" {
		t.Fatalf("unexpected full status: %+v", fullStatus)
	}
	if remoteCalls.Load() != 0 {
		t.Fatalf("GetDotNetExecStatus made %d remote calls, want 0", remoteCalls.Load())
	}

	// 3. Legacy connector (HostCtx=false, BlobStage=false) returns connector_upgrade_required for >512KiB assembly and bundle parent.
	bigAsm := bytes.Repeat([]byte("M"), dotnetexec.MaxInlineAssemblyBytes+32)
	if _, err := svc.InspectDotNetAssembly(ctx, admin, site.ID, app.DotNetAssemblyInspectInput{
		Action:        "inspect",
		PayloadBase64: base64.StdEncoding.EncodeToString(bigAsm),
	}); err == nil {
		t.Fatal("expected connector_upgrade_required for oversized assembly on legacy connector")
	} else if de, ok := errors.AsType[*dotnetexec.Error](err); !ok || de.Code != "connector_upgrade_required" {
		t.Fatalf("err = %v, want connector_upgrade_required", err)
	}
	if _, err := svc.InvokeDotNetAssembly(ctx, admin, site.ID, app.DotNetAssemblyInvokeInput{
		Action:         "invoke",
		AsmID:          "asm_1",
		ParentKind:     "bundle",
		ParentBundleID: "bnd_1",
	}); err == nil {
		t.Fatal("expected connector_upgrade_required for bundle parent on legacy connector")
	} else if de, ok := errors.AsType[*dotnetexec.Error](err); !ok || de.Code != "connector_upgrade_required" {
		t.Fatalf("err = %v, want connector_upgrade_required", err)
	}

	// 4. Snippet compile caches artifact, and host_id change clears cached artifacts and roslyn state.
	compEnv, err := svc.CompileDotNetSnippet(ctx, admin, site.ID, app.DotNetSnippetCompileInput{
		Mode: "body",
		Body: "return 7;",
	})
	if err != nil {
		t.Fatalf("CompileDotNetSnippet: %v", err)
	}
	compData, ok := compEnv.Data.(app.DotNetSnippetCompileData)
	if !ok || compData.ArtifactID == "" {
		t.Fatalf("expected artifact_id in compile data, got %#v", compEnv.Data)
	}
	if _, err := svc.GetDotNetExecArtifact(ctx, admin, site.ID, compData.ArtifactID); err != nil {
		t.Fatalf("GetDotNetExecArtifact: %v", err)
	}

	// Simulate worker recycle (new host_id).
	hostID = "host-beta"
	_, err = svc.CompileDotNetSnippet(ctx, admin, site.ID, app.DotNetSnippetCompileInput{
		Mode: "body",
		Body: "return 8;",
	})
	if err != nil {
		t.Fatalf("second CompileDotNetSnippet after host change: %v", err)
	}
	if _, err := svc.GetDotNetExecArtifact(ctx, admin, site.ID, compData.ArtifactID); err == nil {
		t.Fatal("expected prior host_id artifact to be cleared on host_id change")
	} else if de, ok := errors.AsType[*dotnetexec.Error](err); !ok || de.Code != "artifact_not_found" {
		t.Fatalf("err = %v, want artifact_not_found", err)
	}

	if err := svc.DeleteSite(ctx, site.ID); err != nil {
		t.Fatalf("DeleteSite: %v", err)
	}
}

func TestRealDotNet8WorkbenchAssemblyBundleInteropAndPinning(t *testing.T) {
	dotnetBin := requireDotNetSDKForAppTest(t)

	ctx := context.Background()
	svc, err := app.Open(app.Options{WorkspaceDir: evalRealTempDir(t)})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	defer func() { _ = svc.Close() }()

	psk := make([]byte, 32)
	for i := range psk {
		psk[i] = byte(0x80 + i)
	}
	host := startRealDotNet8AuditHost(t, psk, "")

	admin := app.AdminActor()
	mcpActor := app.Actor{Type: "mcp", ClientID: "client-dn", RequestID: "req-dn"}
	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:             "Real-DotNet8-Workbench",
		Runtime:          "dotnet",
		Endpoint:         host.baseURL + "/agent",
		PSKHex:           hex.EncodeToString(psk),
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	if _, err := svc.ConnectSite(ctx, admin, site.ID); err != nil {
		t.Fatalf("ConnectSite: %v\n%s", err, host.logs.String())
	}
	initialSt, err := svc.GetDotNetExecStatus(ctx, admin, site.ID)
	if err != nil {
		t.Fatalf("GetDotNetExecStatus immediately after ConnectSite: %v", err)
	}
	if !initialSt.ConnectorPrimitives.HostCtx || !initialSt.ConnectorPrimitives.BlobStage || !initialSt.ConnectorPrimitives.PluginPin {
		t.Fatalf("expected connector primitives true immediately after ConnectSite, got %+v", initialSt.ConnectorPrimitives)
	}
	if initialSt.RuntimeTier != "net8" || initialSt.HostID == "" {
		t.Fatalf("expected net8 RuntimeTier and non-empty HostID immediately after ConnectSite, got %+v", initialSt)
	}

	allowedDir := host.appDir
	outsideDir := evalRealTempDir(t)
	if _, err := svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopeCodeExecRead, app.ScopeCodeExecManage, app.ScopeNativeExecute, app.ScopeDiagRead},
		AllowedRoots: []string{allowedDir},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission: %v", err)
	}

	depSource := `using System;
namespace DemoDep {
    public static class GreeterHelper {
        public static string Greet(string name) => "Hello-Bundle-" + name;
    }
}`
	depDLL := buildTestManagedAssemblyDLL(t, "DemoDep", depSource)
	bundleZip := makeTestBundleZip(t, "DemoDep.dll", depDLL)

	asmSource := `using System;
using DemoDep;
namespace DemoApp {
    public class Runner {
        public string Ping(string who) {
            Console.WriteLine("stdout-line:" + who);
            return GreeterHelper.Greet(who);
        }
        public static int Main(string[] args) {
            Console.WriteLine("main-arg:" + (args != null && args.Length > 0 ? args[0] : "none"));
            return 0;
        }
        public string Boom() {
            throw new InvalidOperationException("plain-boom-secret");
        }
    }
}`
	appBuildDir := evalRealTempDir(t)
	if err := os.WriteFile(filepath.Join(appBuildDir, "DemoDep.dll"), depDLL, 0o644); err != nil {
		t.Fatal(err)
	}
	csproj := `<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <TargetFramework>net8.0</TargetFramework>
    <AssemblyName>DemoApp</AssemblyName>
    <ImplicitUsings>disable</ImplicitUsings>
  </PropertyGroup>
  <ItemGroup>
    <Reference Include="DemoDep"><HintPath>DemoDep.dll</HintPath></Reference>
  </ItemGroup>
</Project>`
	if err := os.WriteFile(filepath.Join(appBuildDir, "DemoApp.csproj"), []byte(csproj), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appBuildDir, "Runner.cs"), []byte(asmSource), 0o644); err != nil {
		t.Fatal(err)
	}
	appOutDir := filepath.Join(appBuildDir, "out")
	if out, err := exec.Command(dotnetBin, "build", appBuildDir, "-c", "Release", "-o", appOutDir, "--nologo").CombinedOutput(); err != nil {
		t.Fatalf("build DemoApp failed: %v\n%s", err, out)
	}
	demoAppDLL, err := os.ReadFile(filepath.Join(appOutDir, "DemoApp.dll"))
	if err != nil {
		t.Fatalf("read DemoApp.dll: %v", err)
	}

	// 1. Load bundle in memory (>256 KiB) exercising blob_stage chunked upload on real Kestrel connector.
	var bigZipBuf bytes.Buffer
	zw := zip.NewWriter(&bigZipBuf)
	w1, _ := zw.Create("DemoDep.dll")
	_, _ = w1.Write(depDLL)
	w2, _ := zw.Create("assets/padding.bin")
	pad := make([]byte, 280*1024)
	_, _ = rand.Read(pad)
	_, _ = w2.Write(pad)
	_ = zw.Close()

	loadBndEnv, err := svc.LoadDotNetBundle(ctx, mcpActor, site.ID, app.DotNetBundleLoadInput{
		Mode:           "memory",
		BundleBytesB64: base64.StdEncoding.EncodeToString(bigZipBuf.Bytes()),
		Label:          "demo-dep-bundle",
	})
	if err != nil || loadBndEnv.Status != "ok" {
		t.Fatalf("LoadDotNetBundle(memory >256KiB) failed: env=%+v err=%v", loadBndEnv, err)
	}
	bndData, _ := loadBndEnv.Data.(map[string]any)
	bundleID, _ := bndData["bundle_id"].(string)
	if bundleID == "" {
		t.Fatalf("missing bundle_id in %+v", bndData)
	}

	st, err := svc.GetDotNetExecStatus(ctx, admin, site.ID)
	if err != nil {
		t.Fatalf("GetDotNetExecStatus: %v", err)
	}
	if !st.ConnectorPrimitives.HostCtx || !st.ConnectorPrimitives.BlobStage || !st.ConnectorPrimitives.PluginPin {
		t.Fatalf("expected all 3 connector primitives true on real net8 connector, got %+v", st.ConnectorPrimitives)
	}
	if st.ActiveBundles != 1 {
		t.Fatalf("ActiveBundles = %d, want 1", st.ActiveBundles)
	}

	outsideZip := filepath.Join(outsideDir, "outside.zip")
	if err := os.WriteFile(outsideZip, bundleZip, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.LoadDotNetBundle(ctx, mcpActor, site.ID, app.DotNetBundleLoadInput{
		Mode: "disk",
		Path: outsideZip,
	}); err == nil {
		t.Fatal("expected disk bundle outside allowed_roots to be denied")
	} else if de, ok := errors.AsType[*dotnetexec.Error](err); !ok || de.Code != "path_not_allowed" {
		t.Fatalf("err = %v, want path_not_allowed", err)
	}

	// 2. Inspect and invoke DemoApp assembly with parent.kind="bundle" referencing bundleID.
	inspEnv, err := svc.InspectDotNetAssembly(ctx, mcpActor, site.ID, app.DotNetAssemblyInspectInput{
		Action:         "inspect",
		PayloadBase64:  base64.StdEncoding.EncodeToString(demoAppDLL),
		ParentKind:     "bundle",
		ParentBundleID: bundleID,
	})
	if err != nil || inspEnv.Status != "ok" {
		t.Fatalf("InspectDotNetAssembly failed: env=%+v err=%v", inspEnv, err)
	}
	if len(inspEnv.Logs) == 0 {
		t.Fatalf("expected non-empty run trace logs on InspectDotNetAssembly")
	}
	inspData, _ := inspEnv.Data.(map[string]any)
	asmID, _ := inspData["asm_id"].(string)
	if asmID == "" {
		t.Fatalf("missing asm_id from InspectDotNetAssembly: %+v", inspData)
	}

	invEnv, err := svc.InvokeDotNetAssembly(ctx, mcpActor, site.ID, app.DotNetAssemblyInvokeInput{
		Action:   "invoke",
		AsmID:    asmID,
		TypeName: "DemoApp.Runner",
		Method:   "Ping",
		Args:     []string{"Alice"},
	})
	if err != nil || invEnv.Status != "ok" {
		t.Fatalf("InvokeDotNetAssembly(Ping) failed: env=%+v err=%v", invEnv, err)
	}
	invData, _ := invEnv.Data.(map[string]any)
	invStdout, _ := invData["stdout"].(string)
	if invData["result"] != "Hello-Bundle-Alice" || !strings.Contains(invStdout, "stdout-line:Alice") {
		t.Fatalf("unexpected Ping result/stdout: %+v", invData)
	}

	boomEnv, err := svc.InvokeDotNetAssembly(ctx, mcpActor, site.ID, app.DotNetAssemblyInvokeInput{
		Action:   "invoke",
		AsmID:    asmID,
		TypeName: "DemoApp.Runner",
		Method:   "Boom",
	})
	if err != nil || boomEnv.Status != "error" {
		t.Fatalf("expected error status on Boom(), got env=%+v err=%v", boomEnv, err)
	}
	boomData, _ := boomEnv.Data.(map[string]any)
	boomMsg, _ := boomData["exception_message"].(string)
	if boomData["exception_type"] == "" || !strings.Contains(boomMsg, "plain-boom-secret") {
		t.Fatalf("expected full plaintext exception details, got %+v", boomData)
	}

	// 3. Interop: alloc, write_cstring, read_cstring, free on real net8 connector.
	allocEnv, err := svc.InvokeDotNetInteropNative(ctx, mcpActor, site.ID, app.DotNetInteropNativeInput{
		Action: "alloc",
		Size:   64,
	})
	if err != nil || allocEnv.Status != "ok" {
		t.Fatalf("interop alloc failed: env=%+v err=%v", allocEnv, err)
	}
	allocData, _ := allocEnv.Data.(map[string]any)
	memID, _ := allocData["mem_id"].(string)
	if memID == "" {
		t.Fatalf("missing mem_id: %+v", allocData)
	}
	if writeEnv, err := svc.InvokeDotNetInteropNative(ctx, mcpActor, site.ID, app.DotNetInteropNativeInput{
		Action: "write_cstring",
		MemID:  memID,
		Value:  "noone-interop-plain",
	}); err != nil || writeEnv.Status != "ok" {
		t.Fatalf("write_cstring failed: env=%+v err=%v", writeEnv, err)
	}
	readEnv, err := svc.InvokeDotNetInteropNative(ctx, mcpActor, site.ID, app.DotNetInteropNativeInput{
		Action: "read_cstring",
		MemID:  memID,
		Length: 32,
	})
	if err != nil || readEnv.Status != "ok" {
		t.Fatalf("read_cstring failed: env=%+v err=%v", readEnv, err)
	}
	if readData, _ := readEnv.Data.(map[string]any); readData["value"] != "noone-interop-plain" {
		t.Fatalf("read_cstring mismatch: %+v", readData)
	}
	if freeEnv, err := svc.InvokeDotNetInteropNative(ctx, mcpActor, site.ID, app.DotNetInteropNativeInput{
		Action: "free",
		MemID:  memID,
	}); err != nil || freeEnv.Status != "ok" {
		t.Fatalf("free failed: env=%+v err=%v", freeEnv, err)
	}

	// 4. Unload assembly (via InvokeDotNetAssembly) and bundle; verify clean unpin/state reset and history recorded.
	if unlAsm, err := svc.InvokeDotNetAssembly(ctx, mcpActor, site.ID, app.DotNetAssemblyInvokeInput{
		Action: "unload",
		AsmID:  asmID,
	}); err != nil || unlAsm.Status != "ok" {
		t.Fatalf("assembly unload failed: env=%+v err=%v", unlAsm, err)
	}
	if unlBnd, err := svc.UnloadDotNetBundle(ctx, mcpActor, site.ID, app.DotNetBundleUnloadInput{
		BundleID: bundleID,
	}); err != nil || unlBnd.Status != "ok" {
		t.Fatalf("bundle unload failed: env=%+v err=%v", unlBnd, err)
	}

	// 5. Verify Roslyn compiler status returns structured state on net8.
	compStatus, err := svc.ManageDotNetCompiler(ctx, mcpActor, site.ID, app.DotNetCompilerManageInput{Action: "status"})
	if err != nil || compStatus.Status != "ok" {
		t.Fatalf("compiler status failed: env=%+v err=%v", compStatus, err)
	}

	// 6. Verify SiteCacheSummary.DotNetExec and ListDotNetExecHistory.
	summary, err := svc.GetSiteCacheSummary(ctx, site.ID)
	if err != nil {
		t.Fatalf("GetSiteCacheSummary: %v", err)
	}
	if summary.DotNetExec < 8 {
		t.Fatalf("summary.DotNetExec = %d, want >= 8", summary.DotNetExec)
	}
	hist, err := svc.ListDotNetExecHistory(ctx, admin, site.ID, store.DotNetExecHistoryQuery{Limit: 20})
	if err != nil {
		t.Fatalf("ListDotNetExecHistory: %v", err)
	}
	if len(hist) < 8 {
		t.Fatalf("ListDotNetExecHistory = %d entries, want >= 8", len(hist))
	}

	// 7. UnloadSitePlugin("*") cleans up pinned plugins without error.
	if _, err := svc.UnloadSitePlugin(ctx, admin, site.ID, "*"); err != nil {
		t.Fatalf("UnloadSitePlugin(*): %v", err)
	}
}

func TestDotNetExecRepairContractsAndEdgeCases(t *testing.T) {
	ctx := context.Background()
	ws := evalRealTempDir(t)
	svc, err := app.Open(app.Options{WorkspaceDir: ws})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	defer func() { _ = svc.Close() }()

	admin := app.AdminActor()
	mcpActor := app.Actor{Type: "mcp", ClientID: "c1", RequestID: "r1"}
	psk := make([]byte, 32)
	for i := range psk {
		psk[i] = byte(0x61 + i)
	}

	var (
		mu             sync.Mutex
		bootID         = "boot-one"
		hostID         = "host-one"
		snippetErrCode = ""
		lastInteropArg []map[string]any
		interOps       []string
	)
	boolTrue := true
	boolFalse := false
	tmpDir := "/tmp/work"
	snapBody, _ := json.Marshal(&diag.SysInfoSnapshot{
		SchemaVersion: "1.0",
		Runtime: diag.RuntimeInfo{
			Language:        "dotnet",
			LanguageVersion: ".NET 8.0.5",
			Framework:       "ASP.NET Core",
			SAPIOrHost:      "kestrel",
			Details: &diag.RuntimeDetails{
				DotNet: &diag.DotNetDetails{CLRVersion: "8.0.5", IsCore: true},
			},
		},
		Host: diag.HostInfo{Hostname: "repair-host", OSFamily: "linux", Arch: "amd64"},
		Filesystem: &diag.FilesystemInfo{
			TempDir: &tmpDir,
			Mounts: []diag.MountInfo{
				{Path: "/", NoExec: &boolFalse},
				{Path: "/tmp2", NoExec: &boolFalse},
				{Path: "/tmp", NoExec: &boolTrue},
			},
		},
	})

	baseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(psk, baseID)
	if err != nil {
		t.Fatal(err)
	}
	epID := envelope.MakeEndpointID(baseID, [envelope.WorkerSubIDSize]byte{0, 0, 0, 7})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawBody, _ := io.ReadAll(r.Body)
		hdr, plain, uErr := envelope.UnpackFrame(keys, rawBody, envelope.UnpackOptions{
			ExpectResponse: false,
			NowUnix:        uint32(time.Now().Unix()),
		})
		if uErr != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		mu.Lock()
		curBoot := bootID
		curHost := hostID
		curSnippetErr := snippetErrCode
		mu.Unlock()

		var respPlain []byte
		if hdr.Mode == envelope.ModeHandshake {
			respPlain, _ = handshake.EncodeResponse(&handshake.EndpointCapabilities{
				Status:         "ok",
				BootInstanceID: curBoot,
				Runtime:        handshake.RuntimeInfo{Language: "dotnet", WorkerModel: "resident"},
				Capabilities: handshake.Capabilities{
					MemoryResident:  true,
					LocalCacheStore: handshake.CacheCollectibleALC,
					HostCtx:         true,
					BlobStage:       true,
					PluginPin:       true,
					HostID:          curHost,
					HostTrack:       "dotnet_aspnetcore",
					RuntimeTier:     handshake.RuntimeTierNet8,
				},
			})
		} else {
			reqMap, _ := ntlv.DecodeMap(plain)
			op, _ := ntlv.GetString(reqMap, "op")
			var respMap map[string]any
			switch op {
			case "plugin_pin":
				pid, _ := ntlv.GetString(reqMap, "plugin_id")
				pinned, _ := ntlv.GetBool(reqMap, "pinned")
				respMap = map[string]any{
					"status":           "ok",
					"boot_instance_id": curBoot,
					"plugin_id":        pid,
					"pinned":           pinned,
				}
			case "plugin_exec":
				pid := ntlv.ScalarString(reqMap["plugin_id"])
				args, _ := ntlv.GetMap(reqMap, "args")
				switch pid {
				case assets.PluginIDDiagSysInfo:
					respMap = map[string]any{
						"status":           "ok",
						"boot_instance_id": curBoot,
						"runtime":          "dotnet",
						"plugin_id":        assets.PluginIDDiagSysInfo,
						"plugin_ver":       "1.0.0",
						"cache_mode":       "inline",
						"data":             map[string]any{"schema": "1.0", "data": snapBody},
					}
				case dotnetexec.SnippetPluginID:
					if curSnippetErr != "" {
						respMap = map[string]any{
							"status":           "ok",
							"boot_instance_id": curBoot,
							"runtime":          "dotnet",
							"plugin_id":        dotnetexec.SnippetPluginID,
							"plugin_ver":       dotnetexec.PluginVersion,
							"data": map[string]any{
								"ok":            false,
								"error_code":    curSnippetErr,
								"error_message": "compiler missing",
							},
						}
					} else {
						// Intentionally omit "backend" to verify net8 inference -> "roslyn".
						respMap = map[string]any{
							"status":           "ok",
							"boot_instance_id": curBoot,
							"runtime":          "dotnet",
							"plugin_id":        dotnetexec.SnippetPluginID,
							"plugin_ver":       dotnetexec.PluginVersion,
							"data": map[string]any{
								"ok":               true,
								"mode":             "body",
								"assembly_name":    "Net8Inferred",
								"entry_class":      "NoOneSnippetBody",
								"assembly_bytes":   []byte("MZ\x90\x00net8"),
								"user_line_offset": 10,
							},
						}
					}
				case dotnetexec.InteropPluginID:
					act := ntlv.ScalarString(args["action"])
					mu.Lock()
					interOps = append(interOps, act)
					if act == "call" {
						if rawArgs, ok := args["args"].([]any); ok {
							lastInteropArg = nil
							for _, item := range rawArgs {
								if m, ok := item.(map[string]any); ok {
									lastInteropArg = append(lastInteropArg, m)
								}
							}
						}
					}
					mu.Unlock()
					switch act {
					case "alloc":
						respMap = map[string]any{
							"status":           "ok",
							"boot_instance_id": curBoot,
							"runtime":          "dotnet",
							"plugin_id":        dotnetexec.InteropPluginID,
							"plugin_ver":       dotnetexec.PluginVersion,
							"data": map[string]any{
								"ok":              true,
								"mem_id":          "mem_1",
								"active_memories": 1,
							},
						}
					case "free":
						respMap = map[string]any{
							"status":           "ok",
							"boot_instance_id": curBoot,
							"runtime":          "dotnet",
							"plugin_id":        dotnetexec.InteropPluginID,
							"plugin_ver":       dotnetexec.PluginVersion,
							"data": map[string]any{
								"ok":               true,
								"freed":            true,
								"active_libraries": 0,
								"active_memories":  0,
								"active_leases":    0,
							},
						}
					default:
						// Intentionally omit host_id to verify boot_instance_id restart reset.
						respMap = map[string]any{
							"status":           "ok",
							"boot_instance_id": curBoot,
							"runtime":          "dotnet",
							"plugin_id":        dotnetexec.InteropPluginID,
							"plugin_ver":       dotnetexec.PluginVersion,
							"data":             map[string]any{"ok": true, "result": "ok"},
						}
					}
				default:
					respMap = map[string]any{"status": "ok", "boot_instance_id": curBoot}
				}
			default:
				respMap = map[string]any{"status": "ok", "boot_instance_id": curBoot}
			}
			respPlain, _ = ntlv.EncodeMap(respMap)
		}
		nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		respWire, _ := envelope.PackFrame(keys, envelope.Header{
			Mode:        hdr.Mode,
			Flags:       envelope.FlagResponse,
			CipherSuite: hdr.CipherSuite,
			EndpointID:  epID,
			Nonce:       nonce,
			TraceID:     hdr.TraceID,
		}, respPlain)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(respWire)
	}))
	defer srv.Close()

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:             "Repair-DotNet8",
		Runtime:          "dotnet",
		Endpoint:         srv.URL,
		PSKHex:           hex.EncodeToString(psk),
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	// 1. ConnectSite populates persisted Capabilities & runtime primitives immediately (no plugin call needed).
	if _, err := svc.ConnectSite(ctx, admin, site.ID); err != nil {
		t.Fatalf("ConnectSite: %v", err)
	}
	st, err := svc.GetDotNetExecStatus(ctx, admin, site.ID)
	if err != nil {
		t.Fatalf("GetDotNetExecStatus: %v", err)
	}
	if !st.ConnectorPrimitives.HostCtx || !st.ConnectorPrimitives.BlobStage || !st.ConnectorPrimitives.PluginPin {
		t.Fatalf("expected connector primitives immediately after ConnectSite, got %+v", st.ConnectorPrimitives)
	}
	if st.HostID != "host-one" || st.HostTrack != "dotnet_aspnetcore" || st.RuntimeTier != "net8" {
		t.Fatalf("unexpected identity fields after ConnectSite: %+v", st)
	}
	if st.StagingNoExec != "true" {
		t.Fatalf("StagingNoExec = %q, want true via longest-prefix /tmp over /", st.StagingNoExec)
	}

	// Reopening workspace restores persisted site.Capabilities without a live session.
	if err := svc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	svc, err = app.Open(app.Options{WorkspaceDir: ws})
	if err != nil {
		t.Fatalf("reopen app.Open: %v", err)
	}
	reopenedStatus, err := svc.GetDotNetExecStatus(ctx, admin, site.ID)
	if err != nil {
		t.Fatalf("GetDotNetExecStatus after reopen: %v", err)
	}
	if !reopenedStatus.ConnectorPrimitives.HostCtx || reopenedStatus.HostID != "host-one" || reopenedStatus.RuntimeTier != "net8" {
		t.Fatalf("expected persisted capabilities after reopen, got %+v", reopenedStatus)
	}

	// 2. JSON-decoded float64 arguments in InvokeDotNetInteropNative encode cleanly through NTLV.
	jsonPayload := `{
		"action": "call",
		"fn_ptr": "0x1000",
		"return_type": "double",
		"args": [
			{"type": "int32", "value": -42},
			{"type": "double", "value": 3.25},
			{"type": "float", "value": 1.5},
			{"type": "uint64", "value": 18446744073709551615}
		]
	}`
	var interopIn app.DotNetInteropNativeInput
	if err := json.Unmarshal([]byte(jsonPayload), &interopIn); err != nil {
		t.Fatalf("json.Unmarshal interopIn: %v", err)
	}
	callEnv, err := svc.InvokeDotNetInteropNative(ctx, admin, site.ID, interopIn)
	if err != nil || callEnv.Status != "ok" {
		t.Fatalf("InvokeDotNetInteropNative with JSON float64 args failed: env=%+v err=%v", callEnv, err)
	}
	mu.Lock()
	gotWire := append([]map[string]any(nil), lastInteropArg...)
	mu.Unlock()
	if len(gotWire) != 4 {
		t.Fatalf("wire args len = %d, want 4", len(gotWire))
	}
	if v, ok := gotWire[0]["value"].(int64); !ok || v != -42 {
		t.Fatalf("int32 wire arg = %T(%v), want int64(-42)", gotWire[0]["value"], gotWire[0]["value"])
	}
	if v, ok := gotWire[1]["value"].(string); !ok || v != "3.25" {
		t.Fatalf("double wire arg = %T(%v), want string(3.25)", gotWire[1]["value"], gotWire[1]["value"])
	}
	if _, err := svc.InvokeDotNetInteropNative(ctx, admin, site.ID, app.DotNetInteropNativeInput{
		Action: "call",
		FnPtr:  "0x1000",
		Args:   []app.DotNetInteropArgSpec{{Type: "double", Value: math.NaN()}},
	}); err == nil {
		t.Fatal("expected NaN argument to be rejected")
	}

	// 3. Interop alloc then free updates active counts & unpins immediately via active_memories/active_libraries/active_leases.
	if _, err := svc.InvokeDotNetInteropNative(ctx, admin, site.ID, app.DotNetInteropNativeInput{Action: "alloc", Size: 16}); err != nil {
		t.Fatalf("alloc: %v", err)
	}
	stAlloc, _ := svc.GetDotNetExecStatus(ctx, admin, site.ID)
	if stAlloc.ActiveInteropHandles != 1 {
		t.Fatalf("ActiveInteropHandles after alloc = %d, want 1", stAlloc.ActiveInteropHandles)
	}
	if _, err := svc.InvokeDotNetInteropNative(ctx, admin, site.ID, app.DotNetInteropNativeInput{Action: "free", MemID: "mem_1"}); err != nil {
		t.Fatalf("free: %v", err)
	}
	stFree, _ := svc.GetDotNetExecStatus(ctx, admin, site.ID)
	if stFree.ActiveInteropHandles != 0 || len(stFree.PinnedPlugins) != 0 {
		t.Fatalf("expected ActiveInteropHandles=0 and unpinned after free, got handles=%d pinned=%v", stFree.ActiveInteropHandles, stFree.PinnedPlugins)
	}

	// 4. Empty backend on net8 infers roslyn, and compiler_unavailable resets roslynInstalled.
	compEnv, err := svc.CompileDotNetSnippet(ctx, admin, site.ID, app.DotNetSnippetCompileInput{Mode: "body", Body: "return 1;"})
	if err != nil {
		t.Fatalf("CompileDotNetSnippet: %v", err)
	}
	compData, ok := compEnv.Data.(app.DotNetSnippetCompileData)
	if !ok {
		t.Fatalf("unexpected compile data type %T", compEnv.Data)
	}
	if compData.CompilerEngine != "roslyn" || compData.ArtifactID == "" {
		t.Fatalf("expected inferred roslyn engine and artifact, got %+v", compData)
	}
	stRoslyn, _ := svc.GetDotNetExecStatus(ctx, admin, site.ID)
	if !stRoslyn.Compiler.Installed || stRoslyn.Compiler.Engine != "roslyn" {
		t.Fatalf("expected Compiler.Installed=true after inferred roslyn compile, got %+v", stRoslyn.Compiler)
	}

	mu.Lock()
	snippetErrCode = "compiler_unavailable"
	mu.Unlock()
	runErrEnv, err := svc.RunDotNetSnippet(ctx, admin, site.ID, app.DotNetSnippetRunInput{Mode: "body", Body: "return 1;"})
	if err != nil || runErrEnv.ErrorCode != "compiler_unavailable" {
		t.Fatalf("expected compiler_unavailable error envelope, got env=%+v err=%v", runErrEnv, err)
	}
	stUnavailable, _ := svc.GetDotNetExecStatus(ctx, admin, site.ID)
	if stUnavailable.Compiler.Installed {
		t.Fatalf("expected Compiler.Installed=false after compiler_unavailable, got %+v", stUnavailable.Compiler)
	}

	// 5. BootInstanceID change on a plugin without host_id resets dotNetExecState & dotNetExecArtifacts.
	mu.Lock()
	snippetErrCode = ""
	bootID = "boot-two"
	hostID = "host-two"
	mu.Unlock()
	if _, err := svc.InvokeDotNetInteropNative(ctx, admin, site.ID, app.DotNetInteropNativeInput{Action: "get_last_error"}); err != nil {
		t.Fatalf("get_last_error after boot change: %v", err)
	}
	if _, err := svc.GetDotNetExecArtifact(ctx, admin, site.ID, compData.ArtifactID); err == nil {
		t.Fatal("expected artifact cleared on BootInstanceID change")
	}

	// 6. Bare relative reference in RunDotNetSnippet is rejected when allowed_roots is configured.
	if _, err := svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopeCodeExecRead, app.ScopeCodeExecManage},
		AllowedRoots: []string{"/sandbox/allowed"},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission: %v", err)
	}
	if _, err := svc.RunDotNetSnippet(ctx, mcpActor, site.ID, app.DotNetSnippetRunInput{
		Mode:       "body",
		Body:       "return 1;",
		References: []string{"secret.dll"},
	}); err == nil {
		t.Fatal("expected bare relative reference to be rejected outside allowed_roots")
	} else if de, ok := errors.AsType[*dotnetexec.Error](err); !ok || de.Code != "path_not_allowed" {
		t.Fatalf("err = %v, want path_not_allowed", err)
	}

	// 7. UpdateSite PSK change and endpoint change clear dotNetExecState + artifacts.
	compEnv2, err := svc.CompileDotNetSnippet(ctx, admin, site.ID, app.DotNetSnippetCompileInput{Mode: "body", Body: "return 2;"})
	if err != nil {
		t.Fatalf("CompileDotNetSnippet 2: %v", err)
	}
	compData2, ok := compEnv2.Data.(app.DotNetSnippetCompileData)
	if !ok {
		t.Fatalf("unexpected compile2 data type %T", compEnv2.Data)
	}
	artID2 := compData2.ArtifactID
	tp, err := svc.GetSiteTrafficProfile(ctx, site.ID)
	if err != nil {
		t.Fatalf("GetSiteTrafficProfile: %v", err)
	}
	tpRotated := *tp
	tpRotated.Password = ""
	tpRotated.PSKHex = strings.Repeat("aa", 32)
	if _, err := svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{TrafficProfile: &tpRotated}); err != nil {
		t.Fatalf("UpdateSite PSKHex: %v", err)
	}
	if _, err := svc.GetDotNetExecArtifact(ctx, admin, site.ID, artID2); err == nil {
		t.Fatal("expected UpdateSite PSKHex change to clear dotNetExecArtifacts")
	}
	tpRestored := *tp
	tpRestored.Password = ""
	tpRestored.PSKHex = hex.EncodeToString(psk)
	if _, err := svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{TrafficProfile: &tpRestored}); err != nil {
		t.Fatalf("restore UpdateSite PSKHex: %v", err)
	}
	compEnv3, err := svc.CompileDotNetSnippet(ctx, admin, site.ID, app.DotNetSnippetCompileInput{Mode: "body", Body: "return 3;"})
	if err != nil {
		t.Fatalf("CompileDotNetSnippet 3: %v", err)
	}
	compData3, ok := compEnv3.Data.(app.DotNetSnippetCompileData)
	if !ok {
		t.Fatalf("unexpected compile3 data type %T", compEnv3.Data)
	}
	artID3 := compData3.ArtifactID
	newEP := srv.URL + "/v2"
	if _, err := svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &newEP}); err != nil {
		t.Fatalf("UpdateSite endpoint: %v", err)
	}
	if _, err := svc.GetDotNetExecArtifact(ctx, admin, site.ID, artID3); err == nil {
		t.Fatal("expected UpdateSite endpoint change to clear dotNetExecArtifacts")
	}
}

func TestDotNetExecTraceLogsSnippetCapDefaultsAndScopeHardening(t *testing.T) {
	ctx := context.Background()
	svc, err := app.Open(app.Options{WorkspaceDir: t.TempDir()})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	defer func() { _ = svc.Close() }()

	admin := app.AdminActor()
	mcpActor := app.Actor{Type: "mcp", ClientID: "c-hard", RequestID: "r-hard"}
	psk := bytes.Repeat([]byte{0x52}, 32)

	var (
		mu             sync.Mutex
		runtimeTier    = handshake.RuntimeTierNet8
		lastSnipArgs   map[string]any
		lastAsmArgs    map[string]any
		largeAsmReturn bool
		nativeProbes   int
	)
	baseID, _ := envelope.DefaultSiteBaseID(psk)
	keys, _ := envelope.DeriveKeys(psk, baseID)
	epID := envelope.MakeEndpointID(baseID, [envelope.WorkerSubIDSize]byte{0, 0, 0, 9})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawBody, _ := io.ReadAll(r.Body)
		hdr, plain, uErr := envelope.UnpackFrame(keys, rawBody, envelope.UnpackOptions{
			ExpectResponse: false,
			NowUnix:        uint32(time.Now().Unix()),
		})
		if uErr != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		tier := runtimeTier
		large := largeAsmReturn
		mu.Unlock()

		var respPlain []byte
		if hdr.Mode == envelope.ModeHandshake {
			respPlain, _ = handshake.EncodeResponse(&handshake.EndpointCapabilities{
				Status:         "ok",
				BootInstanceID: "boot-hard-1",
				Runtime:        handshake.RuntimeInfo{Language: "dotnet", WorkerModel: "resident"},
				Capabilities: handshake.Capabilities{
					MemoryResident: true,
					HostCtx:        true,
					BlobStage:      true,
					PluginPin:      true,
					HostID:         "host-hard-1",
					HostTrack:      "dotnet_aspnetcore",
					RuntimeTier:    tier,
				},
			})
		} else {
			reqMap, _ := ntlv.DecodeMap(plain)
			op, _ := ntlv.GetString(reqMap, "op")
			var respMap map[string]any
			if op == "plugin_exec" {
				pid := ntlv.ScalarString(reqMap["plugin_id"])
				args, _ := ntlv.GetMap(reqMap, "args")
				switch pid {
				case dotnetexec.SnippetPluginID:
					mu.Lock()
					lastSnipArgs = args
					mu.Unlock()
					asmBytes := []byte("MZ\x90\x00small")
					if large {
						asmBytes = bytes.Repeat([]byte{'A'}, 130*1024)
					}
					respMap = map[string]any{
						"status":           "ok",
						"boot_instance_id": "boot-hard-1",
						"runtime":          "dotnet",
						"plugin_id":        pid,
						"plugin_ver":       dotnetexec.PluginVersion,
						"data": map[string]any{
							"ok":             true,
							"backend":        "roslyn",
							"mode":           ntlv.ScalarString(args["mode"]),
							"assembly_name":  "BigSnippet",
							"entry_class":    "NoOneSnippetBody",
							"assembly_bytes": asmBytes,
							"result":         "ok",
						},
					}
				case dotnetexec.AssemblyPluginID:
					mu.Lock()
					lastAsmArgs = args
					mu.Unlock()
					respMap = map[string]any{
						"status":           "ok",
						"boot_instance_id": "boot-hard-1",
						"runtime":          "dotnet",
						"plugin_id":        pid,
						"plugin_ver":       dotnetexec.PluginVersion,
						"data": map[string]any{
							"ok":      true,
							"handles": []any{},
						},
					}
				case assets.PluginIDDotNetNativeHelper:
					if ntlv.ScalarString(args["action"]) == "native_probe" {
						mu.Lock()
						nativeProbes++
						mu.Unlock()
					}
					respMap = map[string]any{
						"status":           "ok",
						"boot_instance_id": "boot-hard-1",
						"runtime":          "dotnet",
						"plugin_id":        pid,
						"plugin_ver":       "1.0.0",
						"data": map[string]any{
							"ok":        "1",
							"exit_code": "0",
							"crashed":   "0",
							"timed_out": "0",
						},
					}
				default:
					respMap = map[string]any{"status": "ok", "boot_instance_id": "boot-hard-1", "data": map[string]any{"ok": true}}
				}
			} else {
				respMap = map[string]any{"status": "ok", "boot_instance_id": "boot-hard-1"}
			}
			respPlain, _ = ntlv.EncodeMap(respMap)
		}
		nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		respWire, _ := envelope.PackFrame(keys, envelope.Header{
			Mode:        hdr.Mode,
			Flags:       envelope.FlagResponse,
			CipherSuite: hdr.CipherSuite,
			EndpointID:  epID,
			Nonce:       nonce,
			TraceID:     hdr.TraceID,
		}, respPlain)
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(respWire)
	}))
	defer srv.Close()

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:             "Hardening-DotNet",
		Runtime:          "dotnet",
		Endpoint:         srv.URL,
		PSKHex:           hex.EncodeToString(psk),
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	// 1. RunDotNetSnippet(mode=body) defaults capture_console=false, clamps snippet timeouts, populates env.Logs,
	//    and omits >120 KiB assembly_bytes_b64 while keeping ArtifactID & Truncated=true.
	mu.Lock()
	largeAsmReturn = true
	mu.Unlock()
	runEnv, err := svc.RunDotNetSnippet(ctx, admin, site.ID, app.DotNetSnippetRunInput{
		Mode: "body",
		Body: "return 1;",
	})
	if err != nil || runEnv.Status != "ok" {
		t.Fatalf("RunDotNetSnippet failed: env=%+v err=%v", runEnv, err)
	}
	if len(runEnv.Logs) < 4 {
		t.Fatalf("expected structured run trace logs (>=4 steps), got %+v", runEnv.Logs)
	}
	if !runEnv.Truncated {
		t.Fatalf("expected Truncated=true for >120 KiB compiled assembly")
	}
	runData, ok := runEnv.Data.(app.DotNetSnippetRunData)
	if !ok {
		t.Fatalf("unexpected runData type %T", runEnv.Data)
	}
	if runData.Compile.AssemblyBytesB64 != "" {
		t.Fatalf("expected AssemblyBytesB64 omitted for >120 KiB assembly, got len=%d", len(runData.Compile.AssemblyBytesB64))
	}
	if runData.Compile.ArtifactID == "" {
		t.Fatalf("expected ArtifactID preserved when inline assembly is omitted")
	}
	if art, aerr := svc.GetDotNetExecArtifact(ctx, admin, site.ID, runData.Compile.ArtifactID); aerr != nil || len(art.Bytes) != 130*1024 {
		t.Fatalf("expected cached artifact downloadable, err=%v", aerr)
	}
	mu.Lock()
	capConsole, _ := ntlv.GetBool(lastSnipArgs, "capture_console")
	compTO, _ := ntlv.GetInt64(lastSnipArgs, "compile_timeout_ms")
	execTO, _ := ntlv.GetInt64(lastSnipArgs, "timeout_ms")
	mu.Unlock()
	if capConsole {
		t.Fatalf("expected capture_console=false by default for mode=body")
	}
	if compTO != int64(dotnetexec.DefaultSnippetCompileTimeoutMS) || execTO != int64(dotnetexec.DefaultSnippetExecTimeoutMS) {
		t.Fatalf("unexpected snippet default timeouts: compile=%d exec=%d", compTO, execTO)
	}

	// 2. InspectDotNetAssembly passes cache=false, forwards allowed_roots, and enforces codeexec:read limits.
	if _, err := svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopeCodeExecRead},
		AllowedRoots: []string{"/sandbox/root"},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission: %v", err)
	}
	smallInsp, err := svc.InspectDotNetAssembly(ctx, mcpActor, site.ID, app.DotNetAssemblyInspectInput{
		Action:        "inspect",
		PayloadBase64: base64.StdEncoding.EncodeToString([]byte("MZ\x90\x00tiny")),
	})
	if err != nil || smallInsp.Status != "ok" {
		t.Fatalf("InspectDotNetAssembly(small net8) failed: env=%+v err=%v", smallInsp, err)
	}
	if len(smallInsp.Logs) == 0 {
		t.Fatalf("expected non-empty Logs on InspectDotNetAssembly")
	}
	mu.Lock()
	cacheFlag, cacheFound := ntlv.GetBool(lastAsmArgs, "cache")
	fwdRoots := ntlv.ScalarString(lastAsmArgs["allowed_roots"])
	mu.Unlock()
	if !cacheFound || cacheFlag {
		t.Fatalf("expected args['cache']=false on InspectDotNetAssembly, got found=%v val=%v", cacheFound, cacheFlag)
	}
	if fwdRoots != "/sandbox/root" {
		t.Fatalf("expected allowed_roots forwarded on InspectDotNetAssembly, got %q", fwdRoots)
	}

	// Oversized (>512 KiB) raw inspect rejected under codeexec:read.
	bigBytes := bytes.Repeat([]byte{'X'}, dotnetexec.MaxInlineAssemblyBytes+64)
	if _, err := svc.InspectDotNetAssembly(ctx, mcpActor, site.ID, app.DotNetAssemblyInspectInput{
		Action:        "inspect",
		PayloadBase64: base64.StdEncoding.EncodeToString(bigBytes),
	}); err == nil {
		t.Fatal("expected payload_too_large for >512 KiB MCP inspect under codeexec:read")
	} else if de, ok := errors.AsType[*dotnetexec.Error](err); !ok || de.Code != "payload_too_large" {
		t.Fatalf("err = %v, want payload_too_large", err)
	}

	// Unload via InspectDotNetAssembly rejected for MCP without codeexec:manage.
	if _, err := svc.InspectDotNetAssembly(ctx, mcpActor, site.ID, app.DotNetAssemblyInspectInput{
		Action: "unload",
		AsmID:  "asm_1",
	}); err == nil {
		t.Fatal("expected authorization_required for MCP InspectDotNetAssembly(unload) without codeexec:manage")
	} else if de, ok := errors.AsType[*dotnetexec.Error](err); !ok || de.Code != "authorization_required" {
		t.Fatalf("err = %v, want authorization_required", err)
	}

	// ManageDotNetInteropRuntime rejects load_library/release_library/unload_library for MCP without native:execute.
	for _, act := range []string{"load_library", "release_library", "unload_library"} {
		if _, err := svc.ManageDotNetInteropRuntime(ctx, mcpActor, site.ID, app.DotNetInteropRuntimeInput{
			Action:  act,
			Library: "libc",
		}); err == nil {
			t.Fatalf("expected authorization_required for ManageDotNetInteropRuntime(%s) without native:execute", act)
		} else if de, ok := errors.AsType[*dotnetexec.Error](err); !ok || de.Code != "authorization_required" {
			t.Fatalf("ManageDotNetInteropRuntime(%s) err = %v, want authorization_required", act, err)
		}
	}

	// 3. net35 raw payload inspect rejected under codeexec:read without codeexec:manage.
	mu.Lock()
	runtimeTier = handshake.RuntimeTierNet35
	mu.Unlock()
	net35Site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:             "Net35-ReadOnly",
		Runtime:          "dotnet",
		Endpoint:         srv.URL,
		PSKHex:           hex.EncodeToString(psk),
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatalf("CreateSite net35: %v", err)
	}
	if _, err := svc.SetMCPSitePermission(ctx, net35Site.ID, app.MCPSitePermissionInput{
		Scopes: []string{app.ScopeCodeExecRead},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission net35: %v", err)
	}
	if _, err := svc.InspectDotNetAssembly(ctx, mcpActor, net35Site.ID, app.DotNetAssemblyInspectInput{
		Action:        "inspect",
		PayloadBase64: base64.StdEncoding.EncodeToString([]byte("MZ\x90\x00tiny")),
	}); err == nil {
		t.Fatal("expected authorization_required for raw payload inspect on net35 without codeexec:manage")
	} else if de, ok := errors.AsType[*dotnetexec.Error](err); !ok || de.Code != "authorization_required" {
		t.Fatalf("net35 raw inspect err = %v, want authorization_required", err)
	}
	if listEnv, err := svc.InspectDotNetAssembly(ctx, mcpActor, net35Site.ID, app.DotNetAssemblyInspectInput{
		Action: "list_handles",
	}); err != nil || listEnv.Status != "ok" {
		t.Fatalf("expected list_handles allowed on net35 under codeexec:read, got env=%+v err=%v", listEnv, err)
	}
}
