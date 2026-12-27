package integration_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/desktopscreenshot"
	"noone/internal/diag"
	"noone/internal/dotnetcontainer"
	"noone/internal/dotnetexec"
	"noone/internal/httprepeater"
)

func runDotNetMatrixFullPluginsSuite(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	siteID string,
	version string,
	expect dotnetMatrixExpectation,
	connRes *app.ConnectResult,
) {
	t.Helper()
	actor := app.AdminActor()

	assertDotNetMatrixPluginDiag(t, ctx, env, actor, siteID, version, expect, connRes)
	assertMatrixPluginDispatch(t, ctx, env, actor, siteID, expect.expectedPluginVariants)

	t.Run("fs_manager", func(t *testing.T) {
		assertMatrixFSManagerAllActions(t, ctx, env, actor, siteID, matrixFSManagerOptions{
			Prefix:      "dotnet-plugins-" + version,
			CacheDirect: true,
		})
	})
	t.Run("cmd_exec", func(t *testing.T) {
		assertMatrixCmdExecAllActions(t, ctx, env, actor, siteID, matrixCmdExecOptions{
			WantBackend: "Diagnostics.Process",
			HasBash:     expect.hasBash,
		})
	})
	t.Run("net_port_scan", func(t *testing.T) {
		assertMatrixPortScanAllActions(t, ctx, env, actor, siteID, matrixPortScanOptions{
			OpenPort:    8080,
			WantBackend: "socket",
		})
	})
	t.Run("sys_proc_net", func(t *testing.T) {
		wantProc := strings.ToLower(expect.processName)
		assertMatrixProcNetAllModes(t, ctx, env, actor, siteID, matrixProcNetOptions{
			OpenPort: 8080,
			MatchesProcess: func(name, command string) bool {
				return strings.Contains(strings.ToLower(name), wantProc) || strings.Contains(strings.ToLower(command), wantProc)
			},
			ProcessDesc:           expect.processName,
			RequirePIDCorrelation: expect.expectPIDCorrelation,
		})
	})
	t.Run("net_http_repeater", func(t *testing.T) {
		wantBackend := "httpwebrequest"
		if expect.expectedPluginVariants[assets.PluginIDHttpRepeater] == "net8-universal" {
			wantBackend = "httpclient_net8"
		}
		postSubstrs := []string{`"business_ok":true`}
		if expect.isCore {
			postSubstrs = append(postSubstrs, `"method":"POST"`)
		}
		altStatus := http.StatusNotFound
		altBody := ""
		if expect.isCore {
			altStatus = http.StatusOK
			altBody = `"/noone-repeater-missing-404"`
		}
		assertMatrixHTTPRepeaterCommon(t, ctx, env, actor, siteID, matrixHTTPRepeaterOptions{
			TargetURL:           "http://127.0.0.1:8080" + dotnetMatrixBusinessPath,
			WantBackends:        []string{wantBackend},
			Auth:                httprepeater.AuthConfig{Type: "basic", Username: "alice", Password: "secret"},
			ProbeHeaderValue:    "dotnet-matrix",
			ExpectBodySubstr:    `"business_ok":true`,
			ExpectRawReqSubstrs: []string{"Authorization: Basic "},
			CheckPOSTJSON:       true,
			POSTJSONPayload:     `{"probe":"dotnet-repeater"}`,
			ExpectPOSTSubstrs:   postSubstrs,
			CheckPUTURLEncoded:  true,
			ExpectPUTMethodEcho: expect.isCore,
			CheckFormData:       true,
			FormDataFileContent: "dotnet-file-data",
			AltURL:              "http://127.0.0.1:8080/noone-repeater-missing-404",
			ExpectAltStatus:     altStatus,
			ExpectAltBodySubstr: altBody,
		})
	})
	t.Run("net_http_download", func(t *testing.T) {
		assertMatrixHTTPDownload(t, ctx, env, actor, siteID, "http://127.0.0.1:8080"+dotnetMatrixBusinessPath)
	})
	t.Run("db_manager", func(t *testing.T) {
		assertMatrixDBManager(t, ctx, env, actor, siteID, "postgresql", "dotnet")
	})
	t.Run("db_inspector", func(t *testing.T) {
		assertMatrixDBInspector(t, ctx, env, actor, siteID, "dotnet")
	})
	t.Run("archive_pack", func(t *testing.T) {
		assertMatrixArchivePack(t, ctx, env, actor, siteID, "dotnet-"+version)
	})
	t.Run("net_recon", func(t *testing.T) {
		assertMatrixReconAllActions(t, ctx, env, actor, siteID)
	})
	t.Run("dotnet_config_audit", func(t *testing.T) {
		assertDotNetMatrixConfigAudit(t, ctx, env, actor, siteID, expect)
	})
	t.Run("dotnet_assembly", func(t *testing.T) {
		assertDotNetMatrixDotNetAssembly(t, ctx, env, actor, siteID, expect)
	})
	t.Run("dotnet_snippet", func(t *testing.T) {
		assertDotNetMatrixDotNetSnippet(t, ctx, env, actor, siteID, expect)
	})
	t.Run("dotnet_interop", func(t *testing.T) {
		assertDotNetMatrixDotNetInterop(t, ctx, env, actor, siteID)
	})
	t.Run("dotnet_bundle", func(t *testing.T) {
		assertDotNetMatrixDotNetBundle(t, ctx, env, actor, siteID, expect)
	})
	t.Run("dotnet_container", func(t *testing.T) {
		assertDotNetMatrixContainer(t, ctx, env, actor, siteID, expect)
	})
	t.Run("dotnet_native_helper", func(t *testing.T) {
		assertDotNetMatrixNativeHelper(t, ctx, env, actor, siteID)
	})
	t.Run("desktop_screenshot", func(t *testing.T) {
		assertDotNetMatrixDesktopScreenshotUnsupported(t, ctx, env, actor, siteID)
	})
	t.Run("plugin_lifecycle", func(t *testing.T) {
		assertDotNetMatrixPluginLifecycle(t, ctx, env, actor, siteID, expect.expectedPluginVariants)
	})
}

func assertDotNetMatrixPluginDiag(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	version string,
	expect dotnetMatrixExpectation,
	connRes *app.ConnectResult,
) {
	t.Helper()
	if !connRes.AutoCollected || connRes.InitialSnapshot == nil {
		t.Fatalf("initial connect did not collect diag.sys_info snapshot: auto=%v err=%q", connRes.AutoCollected, connRes.AutoCollectErr)
	}
	snap, _, err := env.svc.CollectSnapshot(ctx, actor, siteID, "full-plugins-diag-"+version)
	if err != nil {
		t.Fatalf("CollectSnapshot: %v", err)
	}
	stored, err := env.svc.GetSnapshot(ctx, siteID, snap.RunID)
	if err != nil {
		t.Fatalf("GetSnapshot(%s): %v", snap.RunID, err)
	}
	sysInfo := mustDecodeSysInfoSnapshot(t, stored.BodyJSON)
	assertDotNetMatrixDiagnostics(t, &sysInfo, expect)
	if !strings.EqualFold(sysInfo.Host.OSFamily, "linux") {
		t.Fatalf("diag host.os_family = %q, want linux", sysInfo.Host.OSFamily)
	}
	if sysInfo.Process == nil || sysInfo.Process.PID == nil || *sysInfo.Process.PID <= 0 {
		t.Fatalf("diag process.pid missing or invalid: %+v", sysInfo.Process)
	}
	if sysInfo.Memory == nil || sysInfo.Memory.Model != diag.MemoryModelProcessHeap {
		t.Fatalf("diag memory = %+v, want model=%s", sysInfo.Memory, diag.MemoryModelProcessHeap)
	}
	if sysInfo.Filesystem == nil || sysInfo.Filesystem.TempDir == nil || strings.TrimSpace(*sysInfo.Filesystem.TempDir) == "" {
		t.Fatalf("diag filesystem.temp_dir is empty: %+v", sysInfo.Filesystem)
	}
}

func assertDotNetMatrixPluginLifecycle(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	expectedVariants map[string]string,
) {
	t.Helper()
	// The suite loads 16 public plugins plus internal dotnet.container.* (1-2 layers) and
	// dotnet.native_loader.helper (18-19 total) into a 16-slot LRU cache, so the earliest
	// public plugins may be evicted and must reload cleanly on demand.
	assertMatrixRemotePluginCache(t, ctx, env, actor, siteID, matrixRemotePluginCacheOptions{
		ExpectedLoadedIDs: []string{
			assets.PluginIDPortScan,
			assets.PluginIDProcNet,
			assets.PluginIDHttpRepeater,
			assets.PluginIDHTTPDownload,
			assets.PluginIDDBManager,
			assets.PluginIDDBInspector,
			assets.PluginIDArchivePack,
			assets.PluginIDRecon,
			assets.PluginIDDotNetConfigAudit,
			assets.PluginIDDotNetAssembly,
			assets.PluginIDDotNetSnippet,
			assets.PluginIDDotNetInterop,
			assets.PluginIDDotNetBundle,
		},
		AllowedEvictedIDs: []string{
			assets.PluginIDDiagSysInfo,
			assets.PluginIDFsManager,
			assets.PluginIDCmdExec,
		},
		ExpectedVariants: expectedVariants,
		OpenPort:         8080,
	})
}

func assertDotNetMatrixContainer(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	expect dotnetMatrixExpectation,
) {
	t.Helper()
	wantContainer := dotnetcontainer.ContainerIIS
	if expect.isCore {
		wantContainer = dotnetcontainer.ContainerAspNetCore
	}
	resp, err := env.svc.InspectDotNetContainer(ctx, actor, siteID, dotnetcontainer.InspectRequest{})
	if err != nil {
		t.Fatalf("InspectDotNetContainer: %v", err)
	}
	if resp == nil {
		t.Fatal("InspectDotNetContainer returned nil response")
	}
	if resp.ContainerType != wantContainer {
		t.Fatalf("InspectDotNetContainer container_type = %q, want %q", resp.ContainerType, wantContainer)
	}
	if len(resp.Contexts) == 0 {
		t.Fatalf("InspectDotNetContainer returned no contexts: %+v", resp)
	}
}

func assertDotNetMatrixNativeHelper(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
) {
	t.Helper()
	probeEnv, err := env.svc.ProbeDotNetNative(ctx, actor, siteID, app.DotNetNativeProbeInput{
		VerifyHelper: true,
	})
	if err != nil {
		t.Fatalf("ProbeDotNetNative(VerifyHelper=true): %v", err)
	}
	if probeEnv == nil || probeEnv.Status != "ok" {
		t.Fatalf("ProbeDotNetNative(VerifyHelper=true) failed: env=%+v", probeEnv)
	}
	data, _ := probeEnv.Data.(map[string]any)
	if data["helper_available"] != true {
		t.Fatalf("ProbeDotNetNative expected helper_available=true on Linux container, got data=%+v", data)
	}
}

func assertDotNetMatrixDesktopScreenshotUnsupported(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
) {
	t.Helper()
	listResp, err := env.svc.ListSitePlugins(ctx, actor, siteID)
	if err != nil {
		t.Fatalf("ListSitePlugins: %v", err)
	}
	for _, b := range listResp.Builtins {
		if b.PluginID != assets.PluginIDDesktopScreenshot {
			continue
		}
		if b.Supported {
			t.Fatalf("expected %s Supported=false on Linux .NET container, got %+v", assets.PluginIDDesktopScreenshot, b)
		}
		if b.UnsupportedReason != desktopscreenshot.CodeUnsupportedPlatform {
			t.Fatalf("expected %s UnsupportedReason=%q, got %q", assets.PluginIDDesktopScreenshot, desktopscreenshot.CodeUnsupportedPlatform, b.UnsupportedReason)
		}
		return
	}
	t.Fatalf("ListSitePlugins missing builtin descriptor for %s", assets.PluginIDDesktopScreenshot)
}

func assertDotNetMatrixConfigAudit(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	expect dotnetMatrixExpectation,
) {
	t.Helper()
	resp, err := env.svc.ExecBuiltinPlugin(ctx, actor, siteID, assets.PluginIDDotNetConfigAudit, map[string]string{
		"action":        "audit",
		"include_cloud": "0",
	}, 20000)
	if err != nil {
		t.Fatalf("ExecBuiltinPlugin(dotnet.config_audit): %v", err)
	}
	if resp == nil || resp.Result["ok"] != "1" {
		t.Fatalf("dotnet.config_audit failed: resp=%+v", resp)
	}
	if resp.Result["z"] != "raw" {
		t.Fatalf("dotnet.config_audit expected decompressed z=raw, got %q", resp.Result["z"])
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(resp.Result["d"]), &doc); err != nil {
		t.Fatalf("unmarshal dotnet.config_audit d JSON: %v", err)
	}
	rt, _ := doc["runtime"].(map[string]any)
	if rt == nil || rt["language"] != "dotnet" {
		t.Fatalf("dotnet.config_audit runtime mismatch: %+v", doc["runtime"])
	}
	if expect.isCore {
		coreCfg, _ := doc["aspnetcore_config"].(map[string]any)
		if coreCfg == nil || coreCfg["available"] != true {
			t.Fatalf("dotnet.config_audit expected aspnetcore_config available=true on core host, got %+v", doc["aspnetcore_config"])
		}
	}
}

func resolveMatrixRoslynPackPath() string {
	if envPath := strings.TrimSpace(os.Getenv("NOONE_DOTNET_ROSLYN_PACK")); envPath != "" {
		if info, err := os.Stat(envPath); err == nil && !info.IsDir() {
			return envPath
		}
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		p := filepath.Join(home, ".noone", "assets", "dotnet-code-exec", "roslyn-net8", "roslyn-net8.zip")
		if info, serr := os.Stat(p); serr == nil && !info.IsDir() {
			return p
		}
	}
	return ""
}

func compileMatrixMonoClassAssembly(t *testing.T, ctx context.Context, env *testEnv, actor app.Actor, siteID, className, source string) []byte {
	t.Helper()
	compEnv, err := env.svc.CompileDotNetSnippet(ctx, actor, siteID, app.DotNetSnippetCompileInput{
		Mode:      "class",
		ClassName: className,
		Source:    source,
	})
	if err != nil || compEnv.Status != "ok" {
		t.Fatalf("Mono CompileDotNetSnippet(%s) failed: env=%+v err=%v", className, compEnv, err)
	}
	compData, ok := compEnv.Data.(app.DotNetSnippetCompileData)
	if !ok || compData.AssemblyBytesB64 == "" {
		t.Fatalf("Mono CompileDotNetSnippet(%s) missing AssemblyBytesB64: %#v", className, compEnv.Data)
	}
	raw, decErr := base64.StdEncoding.DecodeString(compData.AssemblyBytesB64)
	if decErr != nil || len(raw) == 0 {
		t.Fatalf("decode Mono compiled bytes: err=%v len=%d", decErr, len(raw))
	}
	return raw
}

func assertDotNetMatrixDotNetAssembly(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	expect dotnetMatrixExpectation,
) {
	t.Helper()
	var dllBytes []byte
	if expect.isCore {
		dllBytes = buildTestDotNetAssembly(t, dotNetAssemblySpec{
			Name:            "MatrixAsmDemo",
			TargetFramework: "net6.0",
			Source: `using System;
namespace MatrixAsmDemo {
    public class Worker {
        public string Ping(string who) {
            Console.WriteLine("matrix-asm-stdout:" + who);
            return "asm:" + who;
        }
        public static int Main(string[] args) {
            Console.WriteLine("matrix-main:" + (args != null && args.Length > 0 ? args[0] : "none"));
            return 0;
        }
    }
}`,
		})
	} else {
		dllBytes = compileMatrixMonoClassAssembly(t, ctx, env, actor, siteID, "MatrixAsmWorker", `using System;
public class MatrixAsmWorker {
    public string Ping(string who) {
        Console.WriteLine("matrix-asm-stdout:" + who);
        return "asm:" + who;
    }
    public static int Main(string[] args) {
        Console.WriteLine("matrix-main:" + (args != null && args.Length > 0 ? args[0] : "none"));
        return 0;
    }
    public override string ToString() { return "MatrixAsmWorker"; }
}`)
	}

	typeName := "MatrixAsmDemo.Worker"
	if !expect.isCore {
		typeName = "MatrixAsmWorker"
	}

	inspEnv, err := env.svc.InspectDotNetAssembly(ctx, actor, siteID, app.DotNetAssemblyInspectInput{
		Action:        "inspect",
		PayloadBase64: base64.StdEncoding.EncodeToString(dllBytes),
	})
	if err != nil || inspEnv.Status != "ok" {
		t.Fatalf("InspectDotNetAssembly failed: env=%+v err=%v", inspEnv, err)
	}
	inspData, _ := inspEnv.Data.(map[string]any)
	asmID, _ := inspData["asm_id"].(string)
	if asmID == "" {
		t.Fatalf("InspectDotNetAssembly missing asm_id: %+v", inspData)
	}

	invEnv, err := env.svc.InvokeDotNetAssembly(ctx, actor, siteID, app.DotNetAssemblyInvokeInput{
		Action:   "invoke",
		AsmID:    asmID,
		TypeName: typeName,
		Method:   "Ping",
		Args:     []string{"matrix"},
	})
	if err != nil || invEnv.Status != "ok" {
		t.Fatalf("InvokeDotNetAssembly(Ping) failed: env=%+v err=%v", invEnv, err)
	}
	invData, _ := invEnv.Data.(map[string]any)
	if invData["result"] != "asm:matrix" || !strings.Contains(fmt.Sprint(invData["stdout"]), "matrix-asm-stdout:matrix") {
		t.Fatalf("InvokeDotNetAssembly(Ping) unexpected result: %+v", invData)
	}

	if expect.expectedPluginVariants[assets.PluginIDDotNetAssembly] == "net8-universal" {
		bigDLL := buildTestDotNetAssembly(t, dotNetAssemblySpec{
			Name:            "MatrixAsmBig",
			TargetFramework: "net6.0",
			PadBytes:        560 * 1024,
			Source: `using System;
namespace MatrixAsmBig {
    public class BigEcho {
        public static string Echo(string s) { return "big:" + s; }
    }
}`,
		})
		bigEnv, berr := env.svc.InspectDotNetAssembly(ctx, actor, siteID, app.DotNetAssemblyInspectInput{
			Action:        "inspect",
			PayloadBase64: base64.StdEncoding.EncodeToString(bigDLL),
			ParentKind:    dotnetexec.ParentBCLOnly,
		})
		if berr != nil || bigEnv.Status != "ok" {
			t.Fatalf("InspectDotNetAssembly(>512KiB blob_stage) failed: env=%+v err=%v", bigEnv, berr)
		}
		bigData, _ := bigEnv.Data.(map[string]any)
		bigID, _ := bigData["asm_id"].(string)
		if bigID != "" {
			_, _ = env.svc.InspectDotNetAssembly(ctx, actor, siteID, app.DotNetAssemblyInspectInput{Action: "unload", AsmID: bigID})
		}
	}

	if unlEnv, uerr := env.svc.InspectDotNetAssembly(ctx, actor, siteID, app.DotNetAssemblyInspectInput{
		Action: "unload",
		AsmID:  asmID,
	}); uerr != nil || unlEnv.Status != "ok" {
		t.Fatalf("InspectDotNetAssembly(unload) failed: env=%+v err=%v", unlEnv, uerr)
	}
}

func assertDotNetMatrixDotNetSnippet(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	expect dotnetMatrixExpectation,
) {
	t.Helper()
	isNet8 := expect.expectedPluginVariants[assets.PluginIDDotNetSnippet] == "net8-universal"

	stEnv, err := env.svc.ManageDotNetCompiler(ctx, actor, siteID, app.DotNetCompilerManageInput{Action: "status"})
	if err != nil {
		t.Fatalf("ManageDotNetCompiler(status) RPC error: %v", err)
	}

	switch {
	case isNet8:
		stData, _ := stEnv.Data.(map[string]any)
		if stEnv.Status != "ok" || stData["compiler_engine"] != "roslyn" {
			t.Fatalf("net8 compiler status mismatch: env=%+v", stEnv)
		}
		packPath := resolveMatrixRoslynPackPath()
		if packPath == "" {
			if os.Getenv("NOONE_CONTAINER_MATRIX") == "1" {
				t.Fatalf("roslyn-net8.zip is required in NOONE_CONTAINER_MATRIX=1 mode")
			}
			// Without local pack, verify compiler_unavailable cleanly.
			runEnv, rerr := env.svc.RunDotNetSnippet(ctx, actor, siteID, app.DotNetSnippetRunInput{
				Mode: "body",
				Body: "return 1;",
			})
			if rerr != nil || runEnv.Status != "error" || runEnv.ErrorCode != "compiler_unavailable" {
				t.Fatalf("net8 without Roslyn expected compiler_unavailable, got env=%+v err=%v", runEnv, rerr)
			}
			return
		}

		instEnv, ierr := env.svc.ManageDotNetCompiler(ctx, actor, siteID, app.DotNetCompilerManageInput{
			Action:   "install",
			PackPath: packPath,
		})
		if ierr != nil || instEnv.Status != "ok" {
			t.Fatalf("ManageDotNetCompiler(install) failed: env=%+v err=%v", instEnv, ierr)
		}
		instData, _ := instEnv.Data.(map[string]any)
		if instData["installed"] != true {
			t.Fatalf("ManageDotNetCompiler(install) expected installed=true: %+v", instData)
		}
	case expect.isCore:
		// net35-universal on .NET 6 Linux host: CodeDom is absent on Linux .NET 6.
		runEnv, rerr := env.svc.RunDotNetSnippet(ctx, actor, siteID, app.DotNetSnippetRunInput{
			Mode: "body",
			Body: "return 1;",
		})
		if rerr != nil || runEnv.Status != "error" || runEnv.ErrorCode == "" {
			t.Fatalf("net35-universal on .NET 6 expected structured compiler error, got env=%+v err=%v", runEnv, rerr)
		}
		return
	default:
		// Mono: CodeDom is available natively.
		stData, _ := stEnv.Data.(map[string]any)
		if stEnv.Status != "ok" || stData["compiler_engine"] != "codedom" || stData["installed"] != true {
			t.Fatalf("Mono compiler status expected codedom installed=true: env=%+v", stEnv)
		}
	}

	compEnv, err := env.svc.CompileDotNetSnippet(ctx, actor, siteID, app.DotNetSnippetCompileInput{
		Mode: "body",
		Body: `Println("matrix-compile"); return 42;`,
	})
	if err != nil || compEnv.Status != "ok" {
		t.Fatalf("CompileDotNetSnippet failed: env=%+v err=%v", compEnv, err)
	}
	compData, ok := compEnv.Data.(app.DotNetSnippetCompileData)
	if !ok || compData.ArtifactID == "" {
		t.Fatalf("CompileDotNetSnippet missing ArtifactID: %#v", compEnv.Data)
	}

	bodyRun, err := env.svc.RunDotNetSnippet(ctx, actor, siteID, app.DotNetSnippetRunInput{
		Mode:   "body",
		Body:   `Println("matrix-body:" + Args[0]); return Params["secret"];`,
		Args:   []string{"ok"},
		Params: map[string]string{"secret": "matrix-snip-plain"},
	})
	if err != nil || bodyRun.Status != "ok" {
		t.Fatalf("RunDotNetSnippet(body) failed: env=%+v err=%v", bodyRun, err)
	}
	bodyData, ok := bodyRun.Data.(app.DotNetSnippetRunData)
	if !ok || bodyData.Result != "matrix-snip-plain" || !strings.Contains(bodyData.BufferedOutput, "matrix-body:ok") {
		t.Fatalf("RunDotNetSnippet(body) mismatch: %+v", bodyRun.Data)
	}

	classRun, err := env.svc.RunDotNetSnippet(ctx, actor, siteID, app.DotNetSnippetRunInput{
		Mode:      "class",
		ClassName: "MatrixSnippetClass",
		Source:    `public class MatrixSnippetClass { public override string ToString() { return "matrix-class-ok"; } }`,
	})
	if err != nil || classRun.Status != "ok" {
		t.Fatalf("RunDotNetSnippet(class) failed: env=%+v err=%v", classRun, err)
	}
	classData, _ := classRun.Data.(app.DotNetSnippetRunData)
	if classData.Result != "matrix-class-ok" {
		t.Fatalf("RunDotNetSnippet(class) result=%q, want matrix-class-ok", classData.Result)
	}
}

func assertDotNetMatrixDotNetInterop(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
) {
	t.Helper()
	st, err := env.svc.GetDotNetExecStatus(ctx, actor, siteID)
	if err != nil {
		t.Fatalf("GetDotNetExecStatus: %v", err)
	}

	candidates := []string{"libc.so.6", "libc"}
	if strings.EqualFold(st.LibcFamily, "musl") {
		muslArch := "x86_64"
		if strings.Contains(strings.ToLower(st.OSArch), "arm64") || strings.Contains(strings.ToLower(st.OSArch), "aarch64") {
			muslArch = "aarch64"
		}
		candidates = []string{"libc.musl-" + muslArch + ".so.1", "libc.so.6", "libc"}
	}

	var libID string
	var loadedLib string
	var lastErr string
	for _, cand := range candidates {
		loadEnv, lerr := env.svc.ManageDotNetInteropRuntime(ctx, actor, siteID, app.DotNetInteropRuntimeInput{
			Action:  "load_library",
			Library: cand,
		})
		if lerr != nil {
			lastErr = lerr.Error()
			continue
		}
		if loadEnv.Status == "ok" {
			data, _ := loadEnv.Data.(map[string]any)
			if id, _ := data["lib_id"].(string); id != "" {
				libID = id
				loadedLib = cand
				break
			}
		} else {
			lastErr = loadEnv.ErrorCode + ":" + loadEnv.ErrorMessage
		}
	}
	if libID == "" {
		t.Fatalf("failed to load libc on target (libc_family=%q arch=%q candidates=%v): %s", st.LibcFamily, st.OSArch, candidates, lastErr)
	}

	expEnv, err := env.svc.InspectDotNetInterop(ctx, actor, siteID, app.DotNetInteropInspectInput{
		Action: "get_export",
		LibID:  libID,
		Symbol: "strlen",
	})
	if err != nil || expEnv.Status != "ok" {
		t.Fatalf("InspectDotNetInterop(get_export strlen on %s) failed: env=%+v err=%v", loadedLib, expEnv, err)
	}

	callEnv, err := env.svc.InvokeDotNetInteropNative(ctx, actor, siteID, app.DotNetInteropNativeInput{
		Action:           "call",
		LibID:            libID,
		Symbol:           "strlen",
		ReturnType:       "int32",
		CaptureLastError: true,
		Args: []app.DotNetInteropArgSpec{
			{Type: "cstring", Value: "hello"},
		},
	})
	if err != nil || callEnv.Status != "ok" {
		t.Fatalf("InvokeDotNetInteropNative(strlen) failed: env=%+v err=%v", callEnv, err)
	}
	callData, _ := callEnv.Data.(map[string]any)
	if fmt.Sprint(callData["result"]) != "5" {
		t.Fatalf("InvokeDotNetInteropNative(strlen 'hello') result=%v, want 5", callData["result"])
	}

	pidEnv, err := env.svc.InvokeDotNetInteropNative(ctx, actor, siteID, app.DotNetInteropNativeInput{
		Action:     "call",
		LibID:      libID,
		Symbol:     "getpid",
		ReturnType: "int32",
	})
	if err != nil || pidEnv.Status != "ok" {
		t.Fatalf("InvokeDotNetInteropNative(getpid) failed: env=%+v err=%v", pidEnv, err)
	}
	pidData, _ := pidEnv.Data.(map[string]any)
	if pidVal, _ := pidData["result"].(float64); pidVal <= 0 {
		// In-process Go map may hold int/int32/float64 depending on roundtrip
		if fmt.Sprint(pidData["result"]) == "0" || fmt.Sprint(pidData["result"]) == "" {
			t.Fatalf("InvokeDotNetInteropNative(getpid) unexpected result: %+v", pidData)
		}
	}

	allocEnv, err := env.svc.InvokeDotNetInteropNative(ctx, actor, siteID, app.DotNetInteropNativeInput{
		Action: "alloc",
		Size:   64,
	})
	if err != nil || allocEnv.Status != "ok" {
		t.Fatalf("interop alloc failed: env=%+v err=%v", allocEnv, err)
	}
	allocData, _ := allocEnv.Data.(map[string]any)
	memID, _ := allocData["mem_id"].(string)
	if memID == "" {
		t.Fatalf("interop alloc missing mem_id: %+v", allocData)
	}
	if wEnv, wErr := env.svc.InvokeDotNetInteropNative(ctx, actor, siteID, app.DotNetInteropNativeInput{
		Action: "write_cstring",
		MemID:  memID,
		Value:  "matrix-mem-plain",
	}); wErr != nil || wEnv.Status != "ok" {
		t.Fatalf("interop write_cstring failed: env=%+v err=%v", wEnv, wErr)
	}
	rEnv, err := env.svc.InvokeDotNetInteropNative(ctx, actor, siteID, app.DotNetInteropNativeInput{
		Action: "read_cstring",
		MemID:  memID,
		Length: 32,
	})
	if err != nil || rEnv.Status != "ok" {
		t.Fatalf("interop read_cstring failed: env=%+v err=%v", rEnv, err)
	}
	if rData, _ := rEnv.Data.(map[string]any); rData["value"] != "matrix-mem-plain" {
		t.Fatalf("interop read_cstring mismatch: %+v", rData)
	}
	if fEnv, fErr := env.svc.InvokeDotNetInteropNative(ctx, actor, siteID, app.DotNetInteropNativeInput{
		Action: "free",
		MemID:  memID,
	}); fErr != nil || fEnv.Status != "ok" {
		t.Fatalf("interop free failed: env=%+v err=%v", fEnv, fErr)
	}

	if relEnv, relErr := env.svc.ManageDotNetInteropRuntime(ctx, actor, siteID, app.DotNetInteropRuntimeInput{
		Action: "release_library",
		LibID:  libID,
	}); relErr != nil || relEnv.Status != "ok" {
		t.Fatalf("interop release_library failed: env=%+v err=%v", relEnv, relErr)
	}
}

func assertDotNetMatrixDotNetBundle(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	expect dotnetMatrixExpectation,
) {
	t.Helper()
	var depBytes, appBytes []byte
	var appAsmName, typeName string
	if expect.isCore {
		depBytes = buildTestDotNetAssembly(t, dotNetAssemblySpec{
			Name:            "MatrixBndDep",
			TargetFramework: "net6.0",
			Source: `using System;
namespace MatrixBndDep {
    public static class Greeter {
        public static string Greet(string n) { return "MatrixBnd:" + n; }
    }
}`,
		})
		appBytes = buildTestDotNetAssembly(t, dotNetAssemblySpec{
			Name:            "MatrixBndApp",
			TargetFramework: "net6.0",
			Refs:            map[string][]byte{"MatrixBndDep.dll": depBytes},
			Source: `using System;
using MatrixBndDep;
namespace MatrixBndApp {
    public class Runner {
        public string Ping(string who) {
            Console.WriteLine("matrix-bnd:" + who);
            return Greeter.Greet(who);
        }
    }
}`,
		})
		appAsmName = "MatrixBndApp"
		typeName = "MatrixBndApp.Runner"
	} else {
		appBytes = compileMatrixMonoClassAssembly(t, ctx, env, actor, siteID, "MonoBndRunner", `using System;
public class MonoBndRunner {
    public string Ping(string who) {
        Console.WriteLine("matrix-bnd:" + who);
        return "MatrixBnd:" + who;
    }
    public override string ToString() { return "MonoBndRunner"; }
}`)
		appAsmName = "MonoBndRunner"
		typeName = "MonoBndRunner"
	}

	zipEntries := map[string][]byte{
		appAsmName + ".dll": appBytes,
		"assets/matrix.txt": []byte("matrix-bundle-res"),
	}
	if len(depBytes) > 0 {
		zipEntries["MatrixBndDep.dll"] = depBytes
	}
	zipBytes := buildInMemoryZip(t, zipEntries)

	loadEnv, err := env.svc.LoadDotNetBundle(ctx, actor, siteID, app.DotNetBundleLoadInput{
		Mode:           "memory",
		BundleBytesB64: base64.StdEncoding.EncodeToString(zipBytes),
		Label:          "matrix-bundle",
	})
	if err != nil || loadEnv.Status != "ok" {
		t.Fatalf("LoadDotNetBundle failed: env=%+v err=%v", loadEnv, err)
	}
	loadData, _ := loadEnv.Data.(map[string]any)
	bundleID, _ := loadData["bundle_id"].(string)
	if bundleID == "" {
		t.Fatalf("LoadDotNetBundle missing bundle_id: %+v", loadData)
	}

	listAsm, err := env.svc.InspectDotNetBundle(ctx, actor, siteID, app.DotNetBundleInspectInput{
		Action:   "list_assemblies",
		BundleID: bundleID,
	})
	if err != nil || listAsm.Status != "ok" {
		t.Fatalf("InspectDotNetBundle(list_assemblies) failed: env=%+v err=%v", listAsm, err)
	}

	listTypes, err := env.svc.InspectDotNetBundle(ctx, actor, siteID, app.DotNetBundleInspectInput{
		Action:   "list_types",
		BundleID: bundleID,
		Query:    "Runner",
	})
	if err != nil || listTypes.Status != "ok" {
		t.Fatalf("InspectDotNetBundle(list_types) failed: env=%+v err=%v", listTypes, err)
	}

	invEnv, err := env.svc.InvokeDotNetBundle(ctx, actor, siteID, app.DotNetBundleInvokeInput{
		Action:       "invoke",
		BundleID:     bundleID,
		AssemblyName: appAsmName,
		TypeName:     typeName,
		Method:       "Ping",
		Args:         []string{"ok"},
	})
	if err != nil || invEnv.Status != "ok" {
		t.Fatalf("InvokeDotNetBundle failed: env=%+v err=%v", invEnv, err)
	}
	invData, _ := invEnv.Data.(map[string]any)
	if invData["result"] != "MatrixBnd:ok" {
		t.Fatalf("InvokeDotNetBundle result=%v, want MatrixBnd:ok", invData["result"])
	}

	if expect.expectedPluginVariants[assets.PluginIDDotNetBundle] == "net8-universal" {
		crossInsp, cerr := env.svc.InspectDotNetAssembly(ctx, actor, siteID, app.DotNetAssemblyInspectInput{
			Action:         "inspect",
			PayloadBase64:  base64.StdEncoding.EncodeToString(appBytes),
			ParentKind:     dotnetexec.ParentBundle,
			ParentBundleID: bundleID,
		})
		if cerr != nil || crossInsp.Status != "ok" {
			t.Fatalf("cross-plugin InspectDotNetAssembly(parent.kind=bundle) failed: env=%+v err=%v", crossInsp, cerr)
		}
		crossData, _ := crossInsp.Data.(map[string]any)
		crossAsmID, _ := crossData["asm_id"].(string)

		crossInv, ierr := env.svc.InvokeDotNetAssembly(ctx, actor, siteID, app.DotNetAssemblyInvokeInput{
			Action:         "invoke",
			AsmID:          crossAsmID,
			TypeName:       typeName,
			Method:         "Ping",
			Args:           []string{"cross"},
			ParentKind:     dotnetexec.ParentBundle,
			ParentBundleID: bundleID,
		})
		if ierr != nil || crossInv.Status != "ok" {
			t.Fatalf("cross-plugin InvokeDotNetAssembly failed: env=%+v err=%v", crossInv, ierr)
		}
		crossInvData, _ := crossInv.Data.(map[string]any)
		if crossInvData["result"] != "MatrixBnd:cross" {
			t.Fatalf("cross-plugin InvokeDotNetAssembly result=%v, want MatrixBnd:cross", crossInvData["result"])
		}

		// Bundle unload while leased returns bundle_in_use
		inUseEnv, uerr := env.svc.UnloadDotNetBundle(ctx, actor, siteID, app.DotNetBundleUnloadInput{
			BundleID: bundleID,
		})
		if uerr != nil || inUseEnv.Status != "error" || inUseEnv.ErrorCode != "bundle_in_use" {
			t.Fatalf("expected bundle_in_use while assembly holds lease, got env=%+v err=%v", inUseEnv, uerr)
		}
		_, _ = env.svc.InspectDotNetAssembly(ctx, actor, siteID, app.DotNetAssemblyInspectInput{Action: "unload", AsmID: crossAsmID})
	}

	if unlEnv, uerr := env.svc.UnloadDotNetBundle(ctx, actor, siteID, app.DotNetBundleUnloadInput{
		BundleID: bundleID,
	}); uerr != nil || unlEnv.Status != "ok" {
		t.Fatalf("UnloadDotNetBundle failed: env=%+v err=%v", unlEnv, uerr)
	}
}
