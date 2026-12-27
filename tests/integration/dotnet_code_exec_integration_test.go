package integration_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"noone/internal/app"
	"noone/internal/comm/envelope"
	"noone/internal/comm/session"
	"noone/internal/dotnetexec"
	"noone/internal/opsec"
	"noone/internal/store"
)

func integrationHostLibcCandidates() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{"libSystem.B.dylib"}
	case "windows":
		return []string{"msvcrt.dll"}
	default:
		var out []string
		if matches, err := filepath.Glob("/lib/libc.musl-*.so.1"); err == nil && len(matches) > 0 {
			for _, m := range matches {
				out = append(out, filepath.Base(m))
			}
		}
		out = append(out, "libc.so.6", "libc")
		return out
	}
}

type dotNetCodeExecFixtures struct {
	depDLL        []byte
	appDLL        []byte
	standaloneDLL []byte
	bigDLL        []byte
	probeDepDLL   []byte
	probeAppDLL   []byte
	probeDiskRef  []byte
	probeFloodDLL []byte
}

var (
	dotNetCodeExecFixturesOnce sync.Once
	dotNetCodeExecFixturesVal  dotNetCodeExecFixtures
)

func cachedDotNetCodeExecFixtures(t *testing.T) dotNetCodeExecFixtures {
	t.Helper()
	if _, err := exec.LookPath("dotnet"); err != nil {
		t.Skip("dotnet SDK not installed")
	}
	dotNetCodeExecFixturesOnce.Do(func() {
		depDLL := buildTestDotNetAssembly(t, dotNetAssemblySpec{
			Name: "IntExecDep",
			Source: `using System;
namespace IntExecDep {
    public static class Helper {
        public static string Greet(string n) { return "IntDep:" + n; }
    }
}`,
		})
		appDLL := buildTestDotNetAssembly(t, dotNetAssemblySpec{
			Name:  "IntExecApp",
			IsExe: true,
			Refs:  map[string][]byte{"IntExecDep.dll": depDLL},
			Source: `using System;
using System.Threading.Tasks;
using IntExecDep;
namespace IntExecApp {
    public class Runner {
        public string Ping(string who) {
            Console.WriteLine("int-ping:" + who);
            return Helper.Greet(who);
        }
        public static async Task<int> Main(string[] args) {
            await Task.Delay(5);
            Console.WriteLine("int-async-main:" + (args != null && args.Length > 0 ? args[0] : "none"));
            return 7;
        }
    }
}`,
		})
		standaloneDLL := buildTestDotNetAssembly(t, dotNetAssemblySpec{
			Name: "IntExecStandalone",
			Source: `using System;
namespace IntExecStandalone {
    public class Worker {
        public static string Echo(string s) { return "solo:" + s; }
    }
}`,
		})
		bigDLL := buildTestDotNetAssembly(t, dotNetAssemblySpec{
			Name:     "IntExecBig",
			PadBytes: 560 * 1024,
			Source: `using System;
namespace IntExecBig {
    public class BigWorker {
        public static string Echo(string s) { return "big:" + s; }
    }
}`,
		})
		probeDepDLL := buildTestDotNetAssembly(t, dotNetAssemblySpec{
			Name: "ProbeDep",
			Source: `using System;
namespace ProbeDep {
    public static class Helper {
        public static string Greet(string n) { return "ProbeDep:" + n; }
    }
}`,
		})
		probeAppDLL := buildTestDotNetAssembly(t, dotNetAssemblySpec{
			Name: "ProbeApp",
			Refs: map[string][]byte{"ProbeDep.dll": probeDepDLL},
			Source: `using System;
using ProbeDep;
namespace ProbeApp {
    public class Runner {
        public string Ping(string who) {
            Console.WriteLine("probe-ping:" + who);
            return Helper.Greet(who);
        }
    }
}`,
		})
		probeDiskRef := buildTestDotNetAssembly(t, dotNetAssemblySpec{
			Name: "ProbeDiskRef",
			Source: `using System;
namespace ProbeDiskRef {
    public static class Worker {
        public static string Echo(string s) { return "diskref:" + s; }
    }
}`,
		})
		probeFloodDLL := buildTestDotNetAssembly(t, dotNetAssemblySpec{
			Name: "ProbeFlood",
			Source: `using System;
namespace ProbeFlood {
    public static class Flooder {
        public static string Flood() {
            string chunk = new string('A', 210 * 1024);
            string errChunk = new string('E', 210 * 1024);
            Console.Write(chunk);
            Console.Error.Write(errChunk);
            return "flood-done";
        }
    }
}`,
		})
		dotNetCodeExecFixturesVal = dotNetCodeExecFixtures{
			depDLL:        depDLL,
			appDLL:        appDLL,
			standaloneDLL: standaloneDLL,
			bigDLL:        bigDLL,
			probeDepDLL:   probeDepDLL,
			probeAppDLL:   probeAppDLL,
			probeDiskRef:  probeDiskRef,
			probeFloodDLL: probeFloodDLL,
		}
	})
	return dotNetCodeExecFixturesVal
}

func loadHostLibcViaWebAPI(t *testing.T, ctx context.Context, env *testEnv, siteID string) (string, string) {
	t.Helper()
	for _, cand := range integrationHostLibcCandidates() {
		status, _, body := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+siteID+"/dotnet-exec/interop/runtime", env.token, map[string]any{
			"action":  "load_library",
			"library": cand,
		})
		if status != http.StatusOK || !strings.Contains(string(body), `"status":"ok"`) {
			continue
		}
		var envResp app.DotNetExecEnvelope
		if err := json.Unmarshal(body, &envResp); err != nil {
			continue
		}
		if m, ok := envResp.Data.(map[string]any); ok {
			if id, _ := m["lib_id"].(string); id != "" {
				return id, cand
			}
		}
	}
	t.Fatalf("failed to load host libc from %v", integrationHostLibcCandidates())
	return "", ""
}

func requireRoslynInstalled(t *testing.T, ctx context.Context, env *testEnv, siteID string) {
	t.Helper()
	packPath := resolveMatrixRoslynPackPath()
	if packPath == "" {
		t.Skip("roslyn-net8.zip not staged locally; skipping Roslyn subtest")
	}
	status, _, body := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+siteID+"/dotnet-exec/compiler/install", env.token, map[string]any{
		"action":    "install",
		"pack_path": packPath,
	})
	if status != http.StatusOK || !strings.Contains(string(body), `"installed":true`) {
		t.Fatalf("WebAPI compiler/install status=%d body=%s", status, string(body))
	}
}

func TestDotNetCodeExecEndToEndIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real .NET code exec integration in short mode")
	}
	hostOS, hostArch, hostBits := integrationNativeTriple(t)
	ctx := context.Background()
	imds := startIntegrationIMDSFixture(t)
	psk := bytes.Repeat([]byte{0x91}, 32)
	host := startLocalDotNet8AuditIntegrationHost(t, psk, imds.URL)

	env := newTestEnv(t)
	actor := app.AdminActor()
	site, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
		Name:             "Int-DotNet8-CodeExec",
		Runtime:          "dotnet",
		Endpoint:         host.baseURL + "/agent",
		PSKHex:           hex.EncodeToString(psk),
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.svc.ConnectSite(ctx, actor, site.ID); err != nil {
		t.Fatalf("ConnectSite: %v\n%s", err, host.logs.String())
	}

	stStatus, _, stBody := getJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/dotnet-exec/status", env.token)
	if stStatus != http.StatusOK {
		t.Fatalf("GET dotnet-exec/status=%d body=%s", stStatus, string(stBody))
	}
	var statusData app.DotNetExecStatusData
	if err := json.Unmarshal(stBody, &statusData); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if statusData.Runtime != "dotnet" || statusData.RuntimeTier != "net8" {
		t.Fatalf("unexpected runtime status fields: %+v", statusData)
	}
	if statusData.DynamicCodeSupported == nil || !*statusData.DynamicCodeSupported || statusData.Compiler.Engine != "roslyn" || statusData.SnapshotObservedAt == "" {
		t.Fatalf("unexpected diag.sys_info derived status fields: %+v", statusData)
	}

	fixtures := cachedDotNetCodeExecFixtures(t)
	depDLL := fixtures.depDLL
	appDLL := fixtures.appDLL
	standaloneDLL := fixtures.standaloneDLL
	bigDLL := fixtures.bigDLL
	bundleDir := canonicalTempDir(t)

	t.Run("assembly_inspect_invoke_unload", func(t *testing.T) {
		inspStatus, inspHeaders, inspBody := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/dotnet-exec/assembly/inspect", env.token, map[string]any{
			"action":         "inspect",
			"payload_base64": base64.StdEncoding.EncodeToString(bigDLL),
			"parent":         map[string]any{"kind": "bcl_only"},
		})
		if inspStatus != http.StatusOK {
			t.Fatalf("WebAPI assembly/inspect(>512KiB) status=%d body=%s", inspStatus, string(inspBody))
		}
		if inspHeaders.Get(opsec.HeaderOpsec) != opsec.HeaderValueNoOpsec || inspHeaders.Get(opsec.HeaderOpsecOperation) != opsec.OperationDotNetCodeExecInspect {
			t.Fatalf("unexpected assembly/inspect OPSEC headers: %v", inspHeaders)
		}
		var inspEnv app.DotNetExecEnvelope
		if err := json.Unmarshal(inspBody, &inspEnv); err != nil {
			t.Fatal(err)
		}
		inspMap, _ := inspEnv.Data.(map[string]any)
		if inspEnv.Status != "ok" || inspMap["parent_kind"] != "bcl_only" {
			t.Fatalf("unexpected >512KiB assembly inspect envelope: %+v", inspEnv)
		}

		invStatus, _, invBody := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/dotnet-exec/assembly/invoke", env.token, map[string]any{
			"action":         "invoke",
			"payload_base64": base64.StdEncoding.EncodeToString(bigDLL),
			"parent":         map[string]any{"kind": "bcl_only"},
			"type_name":      "IntExecBig.BigWorker",
			"method":         "Echo",
			"args":           []string{"blob"},
		})
		if invStatus != http.StatusOK || !strings.Contains(string(invBody), `"result":"big:blob"`) {
			t.Fatalf("WebAPI assembly/invoke status=%d body=%s", invStatus, string(invBody))
		}
		var invEnv app.DotNetExecEnvelope
		_ = json.Unmarshal(invBody, &invEnv)
		invMap, _ := invEnv.Data.(map[string]any)
		bigAsmID, _ := invMap["asm_id"].(string)
		if bigAsmID != "" {
			if _, err := env.svc.InvokeDotNetAssembly(ctx, actor, site.ID, app.DotNetAssemblyInvokeInput{
				Action: "unload",
				AsmID:  bigAsmID,
			}); err != nil {
				t.Fatalf("unload bigAsmID: %v", err)
			}
		}

		stAfterStatus, _, stAfterBody := getJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/dotnet-exec/status", env.token)
		if stAfterStatus != http.StatusOK {
			t.Fatalf("GET dotnet-exec/status(after)=%d body=%s", stAfterStatus, string(stAfterBody))
		}
		var statusAfter app.DotNetExecStatusData
		if err := json.Unmarshal(stAfterBody, &statusAfter); err != nil {
			t.Fatal(err)
		}
		if statusAfter.HostTrack != "dotnet_aspnetcore" || !statusAfter.ConnectorPrimitives.HostCtx || !statusAfter.ConnectorPrimitives.BlobStage || !statusAfter.ConnectorPrimitives.PluginPin || statusAfter.HostID == "" {
			t.Fatalf("expected observed host_track and connector primitives, got %+v", statusAfter)
		}
	})

	t.Run("bundle_memory_and_nupkg", func(t *testing.T) {
		pad280 := make([]byte, 280*1024)
		_, _ = rand.Read(pad280)
		memZip := buildInMemoryZip(t, map[string][]byte{
			"IntExecDep.dll":      depDLL,
			"IntExecApp.dll":      appDLL,
			"assets/readme.txt":   []byte("int-bundle-resource"),
			"assets/pad280k.data": pad280,
		})
		bndLoadStatus, _, bndLoadBody := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/dotnet-exec/bundle/load", env.token, map[string]any{
			"mode":             "memory",
			"bundle_bytes_b64": base64.StdEncoding.EncodeToString(memZip),
			"label":            "int-mem-bundle",
		})
		if bndLoadStatus != http.StatusOK {
			t.Fatalf("WebAPI bundle/load status=%d body=%s", bndLoadStatus, string(bndLoadBody))
		}
		var bndLoadEnv app.DotNetExecEnvelope
		_ = json.Unmarshal(bndLoadBody, &bndLoadEnv)
		bndMap, _ := bndLoadEnv.Data.(map[string]any)
		bundleID, _ := bndMap["bundle_id"].(string)
		if bundleID == "" {
			t.Fatalf("bundle/load missing bundle_id: %s", string(bndLoadBody))
		}

		for _, action := range []string{"list_assemblies", "list_types", "list_resources"} {
			biStatus, _, biBody := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/dotnet-exec/bundle/inspect", env.token, map[string]any{
				"action":    action,
				"bundle_id": bundleID,
			})
			if biStatus != http.StatusOK || !strings.Contains(string(biBody), `"status":"ok"`) {
				t.Fatalf("WebAPI bundle/inspect(%s) status=%d body=%s", action, biStatus, string(biBody))
			}
		}

		biInvStatus, _, biInvBody := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/dotnet-exec/bundle/invoke", env.token, map[string]any{
			"action":        "invoke",
			"bundle_id":     bundleID,
			"assembly_name": "IntExecApp",
			"type_name":     "IntExecApp.Runner",
			"method":        "Ping",
			"args":          []string{"DirectBundle"},
		})
		if biInvStatus != http.StatusOK || !strings.Contains(string(biInvBody), `"result":"IntDep:DirectBundle"`) {
			t.Fatalf("WebAPI bundle/invoke status=%d body=%s", biInvStatus, string(biInvBody))
		}

		mainEnv, err := env.svc.InvokeDotNetAssembly(ctx, actor, site.ID, app.DotNetAssemblyInvokeInput{
			Action:         "run_main",
			PayloadBase64:  base64.StdEncoding.EncodeToString(appDLL),
			Args:           []string{"async-arg"},
			ParentKind:     dotnetexec.ParentBundle,
			ParentBundleID: bundleID,
		})
		if err != nil || mainEnv.Status != "ok" {
			t.Fatalf("async Task<int> run_main failed: env=%+v err=%v", mainEnv, err)
		}
		mainMap, _ := mainEnv.Data.(map[string]any)
		crossAsmID, _ := mainMap["asm_id"].(string)
		if fmt.Sprint(mainMap["exit_code"]) != "7" || !strings.Contains(fmt.Sprint(mainMap["stdout"]), "int-async-main:async-arg") {
			t.Fatalf("async Task<int> run_main mismatch: %+v", mainMap)
		}

		inUseStatus, _, inUseBody := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/dotnet-exec/bundle/unload", env.token, map[string]any{
			"bundle_id": bundleID,
			"force":     false,
		})
		if inUseStatus != http.StatusOK || !strings.Contains(string(inUseBody), `"error_code":"bundle_in_use"`) {
			t.Fatalf("expected bundle_in_use without force, got status=%d body=%s", inUseStatus, string(inUseBody))
		}
		forceUnlStatus, _, forceUnlBody := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/dotnet-exec/bundle/unload", env.token, map[string]any{
			"bundle_id": bundleID,
			"force":     true,
		})
		if forceUnlStatus != http.StatusOK || !strings.Contains(string(forceUnlBody), `"status":"ok"`) {
			t.Fatalf("force bundle/unload failed: status=%d body=%s", forceUnlStatus, string(forceUnlBody))
		}
		if crossAsmID != "" {
			_, _ = env.svc.InvokeDotNetAssembly(ctx, actor, site.ID, app.DotNetAssemblyInvokeInput{Action: "unload", AsmID: crossAsmID})
		}

		nupkgBytes := buildInMemoryZip(t, map[string][]byte{
			"IntPkg.nuspec":           []byte(`<package><metadata><id>IntPkg</id><version>1.0.0</version></metadata></package>`),
			"lib/net8.0/IntDep.dll":   depDLL,
			"lib/net45/IntDep.dll":    standaloneDLL,
			"runtimes/win/native.dll": []byte("MZ"),
		})
		nupkgPath := filepath.Join(bundleDir, "IntPkg.1.0.0.nupkg")
		if err := os.WriteFile(nupkgPath, nupkgBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		nupkgEnv, err := env.svc.LoadDotNetBundle(ctx, actor, site.ID, app.DotNetBundleLoadInput{
			Mode: "disk",
			Path: nupkgPath,
		})
		if err != nil || nupkgEnv.Status != "ok" {
			t.Fatalf("LoadDotNetBundle(disk .nupkg) failed: env=%+v err=%v", nupkgEnv, err)
		}
		nupkgData, _ := nupkgEnv.Data.(map[string]any)
		if nupkgData["selected_tfm"] != "net8.0" {
			t.Fatalf("disk .nupkg selected_tfm=%v, want net8.0", nupkgData["selected_tfm"])
		}
		nupkgBndID, _ := nupkgData["bundle_id"].(string)
		_, _ = env.svc.UnloadDotNetBundle(ctx, actor, site.ID, app.DotNetBundleUnloadInput{BundleID: nupkgBndID})
	})

	compStStatus, _, compStBody := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/dotnet-exec/compiler/status", env.token, map[string]any{})
	if compStStatus != http.StatusOK || !strings.Contains(string(compStBody), `"compiler_engine":"roslyn"`) {
		t.Fatalf("WebAPI compiler/status status=%d body=%s", compStStatus, string(compStBody))
	}
	t.Run("net8_roslyn_snippet", func(t *testing.T) {
		requireRoslynInstalled(t, ctx, env, site.ID)

		compStatus, _, compBody := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/dotnet-exec/snippet/compile", env.token, map[string]any{
			"mode": "body",
			"body": `Println("int-compile"); return 77;`,
		})
		if compStatus != http.StatusOK {
			t.Fatalf("WebAPI snippet/compile status=%d body=%s", compStatus, string(compBody))
		}
		var compEnv struct {
			Status string                       `json:"status"`
			Data   app.DotNetSnippetCompileData `json:"data"`
		}
		if err := json.Unmarshal(compBody, &compEnv); err != nil {
			t.Fatal(err)
		}
		if compEnv.Status != "ok" || compEnv.Data.ArtifactID == "" {
			t.Fatalf("snippet/compile missing artifact_id: %s", string(compBody))
		}
		artStatus, _, artBytes := getJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/dotnet-exec/artifacts/"+compEnv.Data.ArtifactID, env.token)
		if artStatus != http.StatusOK || len(artBytes) < 128 || artBytes[0] != 'M' || artBytes[1] != 'Z' {
			t.Fatalf("GET artifact invalid: status=%d len=%d", artStatus, len(artBytes))
		}

		runBodyStatus, _, runBodyBytes := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/dotnet-exec/snippet/run", env.token, map[string]any{
			"mode":   "body",
			"body":   `Println("int-body:" + Args[0]); return Params["k"];`,
			"args":   []string{"a1"},
			"params": map[string]string{"k": "int-snip-plain"},
		})
		if runBodyStatus != http.StatusOK || !strings.Contains(string(runBodyBytes), `"result":"int-snip-plain"`) || !strings.Contains(string(runBodyBytes), "int-body:a1") {
			t.Fatalf("WebAPI snippet/run body status=%d body=%s", runBodyStatus, string(runBodyBytes))
		}

		runClassStatus, _, runClassBytes := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/dotnet-exec/snippet/run", env.token, map[string]any{
			"mode":       "class",
			"class_name": "IntSnipClass",
			"source":     `public class IntSnipClass { public override string ToString() { return "int-class-ok"; } }`,
		})
		if runClassStatus != http.StatusOK || !strings.Contains(string(runClassBytes), `"result":"int-class-ok"`) {
			t.Fatalf("WebAPI snippet/run class status=%d body=%s", runClassStatus, string(runClassBytes))
		}
	})

	t.Run("interop_native_and_memory", func(t *testing.T) {
		libcLibID, _ := loadHostLibcViaWebAPI(t, ctx, env, site.ID)
		expStatus, _, expBody := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/dotnet-exec/interop/inspect", env.token, map[string]any{
			"action": "get_export",
			"lib_id": libcLibID,
			"symbol": "strlen",
		})
		if expStatus != http.StatusOK || !strings.Contains(string(expBody), `"status":"ok"`) {
			t.Fatalf("WebAPI interop/inspect get_export status=%d body=%s", expStatus, string(expBody))
		}
		callStatus, _, callBody := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/dotnet-exec/interop/native", env.token, map[string]any{
			"action":             "call",
			"lib_id":             libcLibID,
			"symbol":             "strlen",
			"return_type":        "int32",
			"capture_last_error": true,
			"args":               []map[string]any{{"type": "cstring", "value": "hello"}},
		})
		if callStatus != http.StatusOK || !strings.Contains(string(callBody), `"result":5`) || !strings.Contains(string(callBody), `"last_error"`) {
			t.Fatalf("WebAPI interop/native strlen status=%d body=%s", callStatus, string(callBody))
		}

		allocEnv, err := env.svc.InvokeDotNetInteropNative(ctx, actor, site.ID, app.DotNetInteropNativeInput{
			Action: "alloc",
			Size:   64,
		})
		if err != nil || allocEnv.Status != "ok" {
			t.Fatalf("interop alloc failed: env=%+v err=%v", allocEnv, err)
		}
		allocMap, ok := allocEnv.Data.(map[string]any)
		if !ok {
			t.Fatalf("unexpected allocEnv.Data type %T", allocEnv.Data)
		}
		memID, _ := allocMap["mem_id"].(string)
		if _, err := env.svc.InvokeDotNetInteropNative(ctx, actor, site.ID, app.DotNetInteropNativeInput{
			Action: "write_cstring",
			MemID:  memID,
			Value:  "dotnet-int-mem",
		}); err != nil {
			t.Fatalf("interop write_cstring: %v", err)
		}
		readMemEnv, err := env.svc.InvokeDotNetInteropNative(ctx, actor, site.ID, app.DotNetInteropNativeInput{
			Action: "read_cstring",
			MemID:  memID,
			Length: 32,
		})
		if err != nil {
			t.Fatalf("interop read_cstring: %v", err)
		}
		readMemMap, ok := readMemEnv.Data.(map[string]any)
		if !ok || readMemMap["value"] != "dotnet-int-mem" {
			t.Fatalf("interop read_cstring mismatch: env=%+v", readMemEnv)
		}
		_, _ = env.svc.InvokeDotNetInteropNative(ctx, actor, site.ID, app.DotNetInteropNativeInput{Action: "free", MemID: memID})
		brStatus, _, brBody := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/dotnet-exec/interop/inspect", env.token, map[string]any{
			"action": "bridge_status",
		})
		if brStatus != http.StatusOK || !strings.Contains(string(brBody), `"bridge_registered":true`) {
			t.Fatalf("WebAPI interop bridge_status status=%d body=%s", brStatus, string(brBody))
		}
		_, _ = env.svc.ManageDotNetInteropRuntime(ctx, actor, site.ID, app.DotNetInteropRuntimeInput{Action: "release_library", LibID: libcLibID})
	})

	t.Run("native_probe_and_in_process", func(t *testing.T) {
		stagingDir := canonicalTempDir(t)
		probeStatus, _, probeBody := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/dotnet-native/probe", env.token, map[string]any{
			"staging_path":  stagingDir,
			"verify_helper": true,
		})
		if probeStatus != http.StatusOK || !strings.Contains(string(probeBody), "HELPER_OK") {
			t.Fatalf("dotnet-native/probe failed: status=%d body=%s", probeStatus, string(probeBody))
		}
		exit42 := integrationExit42Shellcode(hostArch)
		unconfStatus, _, unconfBody := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/dotnet-native/shellcode", env.token, map[string]any{
			"payload_hex":    hex.EncodeToString(exit42),
			"declared_os":    hostOS,
			"declared_arch":  hostArch,
			"declared_bits":  hostBits,
			"execution_mode": "in_process",
		})
		if unconfStatus != http.StatusBadRequest || !strings.Contains(string(unconfBody), "invalid_argument") {
			t.Fatalf("unconfirmed in_process expected 400 invalid_argument, got %d %s", unconfStatus, string(unconfBody))
		}
		inProcStatus, _, inProcBody := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/dotnet-native/shellcode", env.token, map[string]any{
			"payload_hex":        hex.EncodeToString(exit42),
			"declared_os":        hostOS,
			"declared_arch":      hostArch,
			"declared_bits":      hostBits,
			"execution_mode":     "in_process",
			"confirm_in_process": true,
		})
		if inProcStatus != http.StatusOK || !strings.Contains(string(inProcBody), `"exit_code":"42"`) || !strings.Contains(string(inProcBody), `"execution_mode":"in_process"`) {
			t.Fatalf("confirmed in_process shellcode failed: status=%d body=%s", inProcStatus, string(inProcBody))
		}
	})

	t.Run("exec_history_persistence", func(t *testing.T) {
		histStatus, _, histBody := getJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/dotnet-exec/history?limit=100", env.token)
		if histStatus != http.StatusOK {
			t.Fatalf("GET dotnet-exec/history status=%d body=%s", histStatus, string(histBody))
		}
		var histResp struct {
			Entries []store.DotNetExecHistoryEntry `json:"entries"`
		}
		if err := json.Unmarshal(histBody, &histResp); err != nil {
			t.Fatal(err)
		}
		panelsSeen := make(map[string]bool)
		for _, e := range histResp.Entries {
			panelsSeen[e.Panel] = true
		}
		for _, wantPanel := range []string{dotnetexec.PanelAssembly, dotnetexec.PanelSnippet, dotnetexec.PanelInterop, dotnetexec.PanelBundle, dotnetexec.PanelNative} {
			if !panelsSeen[wantPanel] {
				t.Fatalf("history missing panel %q (seen=%v)", wantPanel, panelsSeen)
			}
		}
	})

	libcName := integrationHostLibcCandidates()[0]
	t.Run("mcp_tools_and_permissions", func(t *testing.T) {
		issued, err := env.svc.RotateMCPKey(ctx)
		if err != nil {
			t.Fatal(err)
		}
		st, err := env.mcpSrv.Start("127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = env.mcpSrv.Stop(ctx) }()
		mcpSess := connectTestMCP(t, st.URL, issued.Token)

		if _, err := env.svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
			Scopes:       []string{app.ScopeCodeExecRead, app.ScopeCodeExecManage, app.ScopeNativeExecute},
			AllowedRoots: []string{bundleDir},
		}); err != nil {
			t.Fatal(err)
		}
		noDiagRaw, isErr := callTestMCPTool(t, ctx, mcpSess, "inspect_dotnet_code_exec", map[string]any{"site_id": site.ID})
		if isErr || !strings.Contains(noDiagRaw, `"snapshot_omitted":true`) {
			t.Fatalf("MCP inspect_dotnet_code_exec without diag:read expected snapshot_omitted=true, got err=%v raw=%s", isErr, noDiagRaw)
		}

		if _, err := env.svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
			Scopes:       []string{app.ScopeCodeExecRead, app.ScopeCodeExecManage, app.ScopeNativeExecute, app.ScopeDiagRead},
			AllowedRoots: []string{bundleDir},
		}); err != nil {
			t.Fatal(err)
		}
		withDiagRaw, isErr := callTestMCPTool(t, ctx, mcpSess, "inspect_dotnet_code_exec", map[string]any{"site_id": site.ID})
		if isErr || strings.Contains(withDiagRaw, `"snapshot_omitted":true`) || !strings.Contains(withDiagRaw, `"snapshot_observed_at"`) {
			t.Fatalf("MCP inspect_dotnet_code_exec with diag:read mismatch: err=%v raw=%s", isErr, withDiagRaw)
		}

		deniedRaw, isErr := callTestMCPTool(t, ctx, mcpSess, "invoke_dotnet_native", map[string]any{
			"site_id": site.ID,
			"action":  "load_library",
			"library": "/etc/outside-not-allowed.so",
		})
		if !isErr || !strings.Contains(deniedRaw, "path_not_allowed") {
			t.Fatalf("MCP invoke_dotnet_native outside allowed_roots expected path_not_allowed, got isErr=%v raw=%s", isErr, deniedRaw)
		}
		rejectedMgmtRaw, isErr := callTestMCPTool(t, ctx, mcpSess, "manage_dotnet_interop_tool", map[string]any{
			"site_id": site.ID,
			"action":  "load_library",
		})
		if !isErr || !strings.Contains(rejectedMgmtRaw, "invalid_input") {
			t.Fatalf("MCP manage_dotnet_interop_tool load_library expected invalid_input, got isErr=%v raw=%s", isErr, rejectedMgmtRaw)
		}

		asmMCPRaw, isErr := callTestMCPTool(t, ctx, mcpSess, "run_dotnet_assembly", map[string]any{
			"site_id":        site.ID,
			"action":         "invoke",
			"payload_base64": base64.StdEncoding.EncodeToString(standaloneDLL),
			"type_name":      "IntExecStandalone.Worker",
			"method":         "Echo",
			"args":           []string{"mcp"},
		})
		if isErr || !strings.Contains(asmMCPRaw, "solo:mcp") {
			t.Fatalf("MCP run_dotnet_assembly failed: isErr=%v raw=%s", isErr, asmMCPRaw)
		}

		loadMCPRaw, isErr := callTestMCPTool(t, ctx, mcpSess, "load_dotnet_bundle", map[string]any{
			"site_id":          site.ID,
			"mode":             "memory",
			"bundle_bytes_b64": base64.StdEncoding.EncodeToString(buildInMemoryZip(t, map[string][]byte{"IntExecDep.dll": depDLL, "IntExecApp.dll": appDLL})),
			"label":            "mcp-bundle",
		})
		if isErr {
			t.Fatalf("MCP load_dotnet_bundle failed: %s", loadMCPRaw)
		}
		var mcpBndEnv struct {
			Data map[string]any `json:"data"`
		}
		_ = json.Unmarshal([]byte(loadMCPRaw), &mcpBndEnv)
		mcpBundleID, _ := mcpBndEnv.Data["bundle_id"].(string)
		if mcpBundleID == "" {
			t.Fatalf("MCP load_dotnet_bundle missing bundle_id: %s", loadMCPRaw)
		}
		inspMCPRaw, isErr := callTestMCPTool(t, ctx, mcpSess, "inspect_dotnet_bundle", map[string]any{
			"site_id":   site.ID,
			"action":    "list_assemblies",
			"bundle_id": mcpBundleID,
		})
		if isErr || !strings.Contains(inspMCPRaw, "IntExecApp") {
			t.Fatalf("MCP inspect_dotnet_bundle failed: isErr=%v raw=%s", isErr, inspMCPRaw)
		}
		invMCPRaw, isErr := callTestMCPTool(t, ctx, mcpSess, "invoke_dotnet_bundle", map[string]any{
			"site_id":       site.ID,
			"action":        "invoke",
			"bundle_id":     mcpBundleID,
			"assembly_name": "IntExecApp",
			"type_name":     "IntExecApp.Runner",
			"method":        "Ping",
			"args":          []string{"MCP"},
		})
		if isErr || !strings.Contains(invMCPRaw, "IntDep:MCP") {
			t.Fatalf("MCP invoke_dotnet_bundle failed: isErr=%v raw=%s", isErr, invMCPRaw)
		}
		unlMCPRaw, isErr := callTestMCPTool(t, ctx, mcpSess, "unload_dotnet_bundle", map[string]any{
			"site_id":   site.ID,
			"bundle_id": mcpBundleID,
		})
		if isErr || !strings.Contains(unlMCPRaw, `"status":"ok"`) {
			t.Fatalf("MCP unload_dotnet_bundle failed: isErr=%v raw=%s", isErr, unlMCPRaw)
		}

		if _, err := env.svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
			Scopes: []string{app.ScopeCodeExecRead, app.ScopeCodeExecManage, app.ScopeNativeExecute, app.ScopeDiagRead},
		}); err != nil {
			t.Fatal(err)
		}
		_, isErr = callTestMCPTool(t, ctx, mcpSess, "invoke_dotnet_native", map[string]any{
			"site_id": site.ID,
			"action":  "load_library",
			"library": libcName,
		})
		if isErr {
			t.Fatalf("MCP invoke_dotnet_native load_library failed")
		}
		nativeMCPRaw, isErr := callTestMCPTool(t, ctx, mcpSess, "invoke_dotnet_native", map[string]any{
			"site_id":     site.ID,
			"action":      "call",
			"library":     libcName,
			"symbol":      "strlen",
			"return_type": "int32",
			"args":        []map[string]any{{"type": "cstring", "value": "mcp-ffi"}},
		})
		if isErr || !strings.Contains(nativeMCPRaw, `"result":7`) {
			t.Fatalf("MCP invoke_dotnet_native failed: isErr=%v raw=%s", isErr, nativeMCPRaw)
		}
		_, _ = callTestMCPTool(t, ctx, mcpSess, "manage_dotnet_interop_tool", map[string]any{
			"site_id": site.ID,
			"action":  "cleanup",
			"force":   true,
		})

		if resolveMatrixRoslynPackPath() != "" {
			snipMCPRaw, snipErr := callTestMCPTool(t, ctx, mcpSess, "run_dotnet_snippet", map[string]any{
				"site_id": site.ID,
				"mode":    "body",
				"body":    `Println("mcp-snip"); return "mcp-snip-ok";`,
			})
			if snipErr || !strings.Contains(snipMCPRaw, "mcp-snip-ok") {
				t.Fatalf("MCP run_dotnet_snippet failed: isErr=%v raw=%s", snipErr, snipMCPRaw)
			}
		}
	})

	// 9. Real Mono host exercises net35-universal plugins + real CodeDom when mcs+mono exist.
	t.Run("mono_net35_universal", func(t *testing.T) {
		monoPSK := bytes.Repeat([]byte{0x92}, 32)
		monoHost := startLocalMonoHost(t, monoPSK, imds.URL)
		monoSite, cerr := env.svc.CreateSite(ctx, app.CreateSiteInput{
			Name:             "Int-Mono-CodeExec",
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

		monoSt, serr := env.svc.GetDotNetExecStatus(ctx, actor, monoSite.ID)
		if serr != nil || monoSt.Compiler.Engine != "codedom" {
			t.Fatalf("Mono status mismatch: st=%+v err=%v", monoSt, serr)
		}

		// Mono CodeDom compile + run
		monoComp, cerr := env.svc.CompileDotNetSnippet(ctx, actor, monoSite.ID, app.DotNetSnippetCompileInput{
			Mode:      "class",
			ClassName: "MonoIntClass",
			Source: `using System;
public class MonoIntClass {
    public string Echo(string s) {
        Console.WriteLine("mono-echo:" + s);
        return "mono-asm:" + s;
    }
    public static int Main(string[] args) {
        Console.WriteLine("mono-main:" + (args != null && args.Length > 0 ? args[0] : "none"));
        return 5;
    }
    public override string ToString() { return "mono-tostring-ok"; }
}`,
		})
		if cerr != nil || monoComp.Status != "ok" {
			t.Fatalf("Mono CompileDotNetSnippet failed: env=%+v err=%v", monoComp, cerr)
		}
		monoCompData, ok := monoComp.Data.(app.DotNetSnippetCompileData)
		if !ok || monoCompData.ArtifactID == "" {
			t.Fatalf("Mono compile missing ArtifactID or unexpected data %T", monoComp.Data)
		}
		monoRun, rerr := env.svc.RunDotNetSnippet(ctx, actor, monoSite.ID, app.DotNetSnippetRunInput{
			Mode:   "body",
			Body:   `Println("mono-body:" + Args[0]); return Params["p"];`,
			Args:   []string{"x"},
			Params: map[string]string{"p": "mono-body-ok"},
		})
		if rerr != nil || monoRun.Status != "ok" {
			t.Fatalf("Mono RunDotNetSnippet failed: env=%+v err=%v", monoRun, rerr)
		}
		monoRunData, ok := monoRun.Data.(app.DotNetSnippetRunData)
		if !ok || monoRunData.Result != "mono-body-ok" {
			t.Fatalf("Mono RunDotNetSnippet unexpected data: %#v", monoRun.Data)
		}

		// Mono dotnet.assembly via artifact_id
		monoAsmInsp, aerr := env.svc.InspectDotNetAssembly(ctx, actor, monoSite.ID, app.DotNetAssemblyInspectInput{
			Action:     "inspect",
			ArtifactID: monoCompData.ArtifactID,
		})
		if aerr != nil || monoAsmInsp.Status != "ok" {
			t.Fatalf("Mono InspectDotNetAssembly(artifact_id) failed: env=%+v err=%v", monoAsmInsp, aerr)
		}
		monoAsmMain, merr := env.svc.InvokeDotNetAssembly(ctx, actor, monoSite.ID, app.DotNetAssemblyInvokeInput{
			Action:     "run_main",
			ArtifactID: monoCompData.ArtifactID,
			Args:       []string{"mono-arg"},
		})
		if merr != nil || monoAsmMain.Status != "ok" {
			t.Fatalf("Mono run_main failed: env=%+v err=%v", monoAsmMain, merr)
		}
		monoAsmMainMap, ok := monoAsmMain.Data.(map[string]any)
		if !ok || fmt.Sprint(monoAsmMainMap["exit_code"]) != "5" {
			t.Fatalf("Mono run_main unexpected data: %+v", monoAsmMain.Data)
		}
		monoAsmID, _ := monoAsmMainMap["asm_id"].(string)
		monoAsmUnl, uerr := env.svc.InvokeDotNetAssembly(ctx, actor, monoSite.ID, app.DotNetAssemblyInvokeInput{
			Action: "unload",
			AsmID:  monoAsmID,
		})
		if uerr != nil || monoAsmUnl.Status != "ok" {
			t.Fatalf("Mono assembly unload failed: env=%+v err=%v", monoAsmUnl, uerr)
		}
		monoAsmUnlMap, ok := monoAsmUnl.Data.(map[string]any)
		if !ok || monoAsmUnlMap["resident_until_recycle"] != true {
			t.Fatalf("Mono assembly unload expected resident_until_recycle=true: %+v", monoAsmUnl.Data)
		}

		// Mono dotnet.interop
		monoLibEnv, lerr := env.svc.ManageDotNetInteropRuntime(ctx, actor, monoSite.ID, app.DotNetInteropRuntimeInput{
			Action:  "load_library",
			Library: libcName,
		})
		if lerr != nil || monoLibEnv.Status != "ok" {
			t.Fatalf("Mono interop load_library failed: env=%+v err=%v", monoLibEnv, lerr)
		}
		monoLibMap, ok := monoLibEnv.Data.(map[string]any)
		if !ok {
			t.Fatalf("Mono interop load_library unexpected data %T", monoLibEnv.Data)
		}
		monoLibID, _ := monoLibMap["lib_id"].(string)
		monoCallEnv, cerr2 := env.svc.InvokeDotNetInteropNative(ctx, actor, monoSite.ID, app.DotNetInteropNativeInput{
			Action:     "call",
			LibID:      monoLibID,
			Symbol:     "strlen",
			ReturnType: "int32",
			Args:       []app.DotNetInteropArgSpec{{Type: "cstring", Value: "mono5"}},
		})
		if cerr2 != nil || monoCallEnv.Status != "ok" {
			t.Fatalf("Mono interop strlen failed: env=%+v err=%v", monoCallEnv, cerr2)
		}
		monoCallMap, ok := monoCallEnv.Data.(map[string]any)
		if !ok || fmt.Sprint(monoCallMap["result"]) != "5" {
			t.Fatalf("Mono interop strlen unexpected data: %+v", monoCallEnv.Data)
		}
		_, _ = env.svc.ManageDotNetInteropRuntime(ctx, actor, monoSite.ID, app.DotNetInteropRuntimeInput{Action: "release_library", LibID: monoLibID})

		// Mono dotnet.bundle (.nupkg TFM net45 + invoke)
		monoCompiledBytes, _ := base64.StdEncoding.DecodeString(monoCompData.AssemblyBytesB64)
		monoNupkg := buildInMemoryZip(t, map[string][]byte{
			"MonoPkg.nuspec":                  []byte(`<package><metadata><id>MonoPkg</id><version>1.0.0</version></metadata></package>`),
			"lib/net45/MonoIntClass.dll":      monoCompiledBytes,
			"lib/net8.0/MonoIntClassNet8.dll": appDLL,
		})
		monoNupkgPath := filepath.Join(monoHost.appDir, "MonoPkg.1.0.0.nupkg")
		if werr := os.WriteFile(monoNupkgPath, monoNupkg, 0o600); werr != nil {
			t.Fatal(werr)
		}
		monoBndLoad, berr := env.svc.LoadDotNetBundle(ctx, actor, monoSite.ID, app.DotNetBundleLoadInput{
			Mode: "disk",
			Path: monoNupkgPath,
		})
		if berr != nil || monoBndLoad.Status != "ok" {
			t.Fatalf("Mono LoadDotNetBundle failed: env=%+v err=%v", monoBndLoad, berr)
		}
		monoBndData, ok := monoBndLoad.Data.(map[string]any)
		if !ok || monoBndData["selected_tfm"] != "net45" {
			t.Fatalf("Mono .nupkg unexpected data: %+v", monoBndLoad.Data)
		}
		monoBndID, _ := monoBndData["bundle_id"].(string)
		monoBndInv, ierr := env.svc.InvokeDotNetBundle(ctx, actor, monoSite.ID, app.DotNetBundleInvokeInput{
			Action:   "invoke",
			BundleID: monoBndID,
			TypeName: "MonoIntClass",
			Method:   "Echo",
			Args:     []string{"bnd"},
		})
		if ierr != nil || monoBndInv.Status != "ok" {
			t.Fatalf("Mono InvokeDotNetBundle failed: env=%+v err=%v", monoBndInv, ierr)
		}
		monoBndInvMap, ok := monoBndInv.Data.(map[string]any)
		if !ok || monoBndInvMap["result"] != "mono-asm:bnd" {
			t.Fatalf("Mono InvokeDotNetBundle unexpected data: %+v", monoBndInv.Data)
		}
		_, _ = env.svc.UnloadDotNetBundle(ctx, actor, monoSite.ID, app.DotNetBundleUnloadInput{BundleID: monoBndID})
	})
}

func TestDotNetCodeExecEmpiricalProbes(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real .NET empirical probes in short mode")
	}
	hostOS, hostArch, hostBits := integrationNativeTriple(t)
	ctx := context.Background()
	imds := startIntegrationIMDSFixture(t)
	psk := bytes.Repeat([]byte{0x95}, 32)
	host := startLocalDotNet8AuditIntegrationHost(t, psk, imds.URL)

	env := newTestEnv(t)
	actor := app.AdminActor()
	site, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
		Name:             "Empirical-DotNet8-Probes",
		Runtime:          "dotnet",
		Endpoint:         host.baseURL + "/agent",
		PSKHex:           hex.EncodeToString(psk),
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.svc.ConnectSite(ctx, actor, site.ID); err != nil {
		t.Fatalf("ConnectSite: %v\n%s", err, host.logs.String())
	}

	fixtures := cachedDotNetCodeExecFixtures(t)
	depDLL := fixtures.probeDepDLL
	appDLL := fixtures.probeAppDLL
	standaloneDLL := fixtures.probeDiskRef
	floodDLL := fixtures.probeFloodDLL

	allowedDir := canonicalTempDir(t)
	outsideDir := canonicalTempDir(t)
	diskRefPath := filepath.Join(allowedDir, "ProbeDiskRef.dll")
	outsideRefPath := filepath.Join(outsideDir, "OutsideRef.dll")
	if err := os.WriteFile(diskRefPath, standaloneDLL, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outsideRefPath, standaloneDLL, 0o600); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		symEscape := filepath.Join(allowedDir, "sym_escape")
		if err := os.Symlink(outsideDir, symEscape); err != nil {
			t.Fatalf("symlink: %v", err)
		}
	}

	issued, err := env.svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	st, err := env.mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = env.mcpSrv.Stop(ctx) }()
	mcpSess := connectTestMCP(t, st.URL, issued.Token)
	if _, err := env.svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopeCodeExecRead, app.ScopeCodeExecManage, app.ScopeNativeExecute, app.ScopeDiagRead},
		AllowedRoots: []string{allowedDir},
	}); err != nil {
		t.Fatal(err)
	}

	t.Run("interop_numeric_marshaling_end_to_end", func(t *testing.T) {
		libID, libcName := loadHostLibcViaWebAPI(t, ctx, env, site.ID)

		absStatus, _, absBody := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/dotnet-exec/interop/native", env.token, map[string]any{
			"action":      "call",
			"lib_id":      libID,
			"symbol":      "abs",
			"return_type": "int32",
			"args":        []map[string]any{{"type": "int32", "value": -123}},
		})
		if absStatus != http.StatusOK || !strings.Contains(string(absBody), `"result":123`) {
			t.Fatalf("WebAPI interop abs(-123) mismatch: status=%d body=%s", absStatus, string(absBody))
		}

		strtodStatus, _, strtodBody := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/dotnet-exec/interop/native", env.token, map[string]any{
			"action":      "call",
			"lib_id":      libID,
			"symbol":      "strtod",
			"return_type": "double",
			"args": []map[string]any{
				{"type": "cstring", "value": "3.25"},
				{"type": "pointer", "value": nil},
			},
		})
		if strtodStatus != http.StatusOK || !strings.Contains(string(strtodBody), `"result":"3.25"`) {
			t.Fatalf("WebAPI interop strtod('3.25', null) mismatch: status=%d body=%s", strtodStatus, string(strtodBody))
		}

		errCallStatus, _, errCallBody := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/dotnet-exec/interop/native", env.token, map[string]any{
			"action":             "call",
			"lib_id":             libID,
			"symbol":             "strtol",
			"return_type":        "int64",
			"capture_last_error": true,
			"args": []map[string]any{
				{"type": "cstring", "value": "999999999999999999999999999999"},
				{"type": "pointer", "value": nil},
				{"type": "int32", "value": 10},
			},
		})
		if errCallStatus != http.StatusOK {
			t.Fatalf("WebAPI interop strtol overflow status=%d body=%s", errCallStatus, string(errCallBody))
		}
		var errCallEnv struct {
			Status string         `json:"status"`
			Data   map[string]any `json:"data"`
		}
		if err := json.Unmarshal(errCallBody, &errCallEnv); err != nil {
			t.Fatal(err)
		}
		if le, ok := errCallEnv.Data["last_error"].(float64); !ok || le == 0 {
			t.Fatalf("expected non-zero last_error from strtol overflow, got %+v", errCallEnv.Data)
		}

		allocEnv, err := env.svc.InvokeDotNetInteropNative(ctx, actor, site.ID, app.DotNetInteropNativeInput{
			Action: "alloc_string",
			Value:  "probe-ptr",
		})
		if err != nil || allocEnv.Status != "ok" {
			t.Fatalf("alloc_string failed: env=%+v err=%v", allocEnv, err)
		}
		memID, _ := allocEnv.Data.(map[string]any)["mem_id"].(string)
		mcpStrlen, isErr := callTestMCPTool(t, ctx, mcpSess, "invoke_dotnet_native", map[string]any{
			"site_id":     site.ID,
			"action":      "call",
			"library":     libcName,
			"symbol":      "strlen",
			"return_type": "int32",
			"args":        []map[string]any{{"type": "pointer", "value": memID}},
		})
		if isErr || !strings.Contains(mcpStrlen, `"result":9`) {
			t.Fatalf("MCP invoke_dotnet_native strlen(mem_id) mismatch: isErr=%v raw=%s", isErr, mcpStrlen)
		}
		_, _ = env.svc.InvokeDotNetInteropNative(ctx, actor, site.ID, app.DotNetInteropNativeInput{Action: "free", MemID: memID})
		_, _ = env.svc.ManageDotNetInteropRuntime(ctx, actor, site.ID, app.DotNetInteropRuntimeInput{Action: "release_library", LibID: libID})
	})

	t.Run("roslyn_snippet_and_compiler_unavailable_reset", func(t *testing.T) {
		if resolveMatrixRoslynPackPath() == "" {
			t.Skip("roslyn-net8.zip not staged locally; skipping Roslyn snippet probes")
		}

		preRun, preErr := env.svc.RunDotNetSnippet(ctx, actor, site.ID, app.DotNetSnippetRunInput{
			Mode: "body",
			Body: "return 1;",
		})
		if preErr != nil || preRun.Status != "error" || preRun.ErrorCode != "compiler_unavailable" {
			t.Fatalf("before install expected compiler_unavailable, got env=%+v err=%v", preRun, preErr)
		}
		preSt, serr := env.svc.GetDotNetExecStatus(ctx, actor, site.ID)
		if serr != nil || preSt.Compiler.Installed || preSt.Compiler.Engine != "roslyn" {
			t.Fatalf("before install status mismatch: st=%+v err=%v", preSt, serr)
		}

		requireRoslynInstalled(t, ctx, env, site.ID)

		snipRaw, isErr := callTestMCPTool(t, ctx, mcpSess, "run_dotnet_snippet", map[string]any{
			"site_id":    site.ID,
			"mode":       "body",
			"references": []string{diskRefPath},
			"args":       []string{"arg-zero"},
			"params":     map[string]string{"k": "probe-val"},
			"body":       `Console.WriteLine("cw:" + Params["k"]); Println("pl:" + Args[0]); return ProbeDiskRef.Worker.Echo(Params["k"]);`,
		})
		if isErr {
			t.Fatalf("MCP run_dotnet_snippet with disk ref failed: %s", snipRaw)
		}
		var snipEnv struct {
			Status string                   `json:"status"`
			Data   app.DotNetSnippetRunData `json:"data"`
		}
		if err := json.Unmarshal([]byte(snipRaw), &snipEnv); err != nil {
			t.Fatal(err)
		}
		if snipEnv.Status != "ok" || snipEnv.Data.Compile.CompilerEngine != "roslyn" || snipEnv.Data.Compile.AssemblyName == "" {
			t.Fatalf("unexpected Roslyn compile metadata: %+v", snipEnv.Data.Compile)
		}
		if !strings.Contains(snipEnv.Data.Stdout, "cw:probe-val") || !strings.Contains(snipEnv.Data.BufferedOutput, "pl:arg-zero") || snipEnv.Data.Result != "diskref:probe-val" {
			t.Fatalf("unexpected Roslyn execution output/result: %+v", snipEnv.Data)
		}

		pluginsResp, perr := env.svc.ListSitePlugins(ctx, actor, site.ID)
		if perr != nil {
			t.Fatal(perr)
		}
		snippetPinned := false
		for _, p := range pluginsResp.Plugins {
			if p.PluginID == dotnetexec.SnippetPluginID && p.Pinned {
				snippetPinned = true
			}
		}
		if !snippetPinned {
			t.Fatalf("expected dotnet.snippet to be pinned after Roslyn install, plugins=%+v", pluginsResp.Plugins)
		}

		unlResp, uerr := env.svc.UnloadSitePlugin(ctx, actor, site.ID, dotnetexec.SnippetPluginID)
		if uerr != nil || unlResp.Unloaded < 1 {
			t.Fatalf("UnloadSitePlugin(dotnet.snippet) failed: resp=%+v err=%v", unlResp, uerr)
		}
		postUnlSt, _ := env.svc.GetDotNetExecStatus(ctx, actor, site.ID)
		if postUnlSt.Compiler.Installed {
			t.Fatalf("expected Compiler.Installed=false after UnloadSitePlugin(dotnet.snippet), got %+v", postUnlSt.Compiler)
		}
		postRun, postErr := env.svc.RunDotNetSnippet(ctx, actor, site.ID, app.DotNetSnippetRunInput{
			Mode: "body",
			Body: "return 1;",
		})
		if postErr != nil || postRun.Status != "error" || postRun.ErrorCode != "compiler_unavailable" {
			t.Fatalf("after UnloadSitePlugin expected compiler_unavailable, got env=%+v err=%v", postRun, postErr)
		}
	})

	t.Run("bundle_bulk_unload_lease_release_and_output_capping", func(t *testing.T) {
		zip1 := buildInMemoryZip(t, map[string][]byte{"ProbeDep.dll": depDLL})
		zip2 := buildInMemoryZip(t, map[string][]byte{"ProbeDiskRef.dll": standaloneDLL})

		b1Env, err := env.svc.LoadDotNetBundle(ctx, actor, site.ID, app.DotNetBundleLoadInput{
			Mode:           "memory",
			BundleBytesB64: base64.StdEncoding.EncodeToString(zip1),
			Label:          "bulk-1",
		})
		if err != nil || b1Env.Status != "ok" {
			t.Fatalf("LoadDotNetBundle 1 failed: env=%+v err=%v", b1Env, err)
		}
		b1ID, _ := b1Env.Data.(map[string]any)["bundle_id"].(string)

		b2Env, err := env.svc.LoadDotNetBundle(ctx, actor, site.ID, app.DotNetBundleLoadInput{
			Mode:           "memory",
			BundleBytesB64: base64.StdEncoding.EncodeToString(zip2),
			Label:          "bulk-2",
		})
		if err != nil || b2Env.Status != "ok" {
			t.Fatalf("LoadDotNetBundle 2 failed: env=%+v err=%v", b2Env, err)
		}
		b2ID, _ := b2Env.Data.(map[string]any)["bundle_id"].(string)

		asmEnv, err := env.svc.InspectDotNetAssembly(ctx, actor, site.ID, app.DotNetAssemblyInspectInput{
			Action:         "inspect",
			PayloadBase64:  base64.StdEncoding.EncodeToString(appDLL),
			ParentKind:     dotnetexec.ParentBundle,
			ParentBundleID: b1ID,
		})
		if err != nil || asmEnv.Status != "ok" {
			t.Fatalf("InspectDotNetAssembly(bundle) failed: env=%+v err=%v", asmEnv, err)
		}

		wildDenyStatus, _, wildDenyBody := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/dotnet-exec/bundle/unload", env.token, map[string]any{
			"bundle_id": "*",
			"force":     false,
		})
		if wildDenyStatus != http.StatusOK || !strings.Contains(string(wildDenyBody), `"error_code":"bundle_in_use"`) {
			t.Fatalf("expected bundle_in_use for bundle_id=* without force, got status=%d body=%s", wildDenyStatus, string(wildDenyBody))
		}
		listBefore, lerr := env.svc.InspectDotNetBundle(ctx, actor, site.ID, app.DotNetBundleInspectInput{Action: "list_bundles"})
		if lerr != nil || listBefore == nil {
			t.Fatalf("InspectDotNetBundle(list_bundles) failed: env=%+v err=%v", listBefore, lerr)
		}
		listBeforeMap, ok := listBefore.Data.(map[string]any)
		if !ok {
			t.Fatalf("unexpected listBefore.Data type %T", listBefore.Data)
		}
		if gotCnt := fmt.Sprint(listBeforeMap["count"]); gotCnt != "2" {
			t.Fatalf("expected 2 bundles still mounted after bundle_in_use, got %+v", listBeforeMap)
		}

		if _, uerr := env.svc.UnloadSitePlugin(ctx, actor, site.ID, dotnetexec.AssemblyPluginID); uerr != nil {
			t.Fatalf("UnloadSitePlugin(dotnet.assembly) failed: %v", uerr)
		}

		wildOKStatus, _, wildOKBody := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/dotnet-exec/bundle/unload", env.token, map[string]any{
			"bundle_id": "*",
			"force":     false,
		})
		if wildOKStatus != http.StatusOK || !strings.Contains(string(wildOKBody), `"unloaded_count":2`) {
			t.Fatalf("expected bundle_id=* unloaded_count=2 after dotnet.assembly unload, got status=%d body=%s", wildOKStatus, string(wildOKBody))
		}
		_ = b2ID

		// Output capping at 160 KiB combined stdout + stderr
		floodEnv, ferr := env.svc.InvokeDotNetAssembly(ctx, actor, site.ID, app.DotNetAssemblyInvokeInput{
			Action:        "invoke",
			PayloadBase64: base64.StdEncoding.EncodeToString(floodDLL),
			TypeName:      "ProbeFlood.Flooder",
			Method:        "Flood",
		})
		if ferr != nil || floodEnv.Status != "ok" {
			t.Fatalf("flood assembly invoke failed: env=%+v err=%v", floodEnv, ferr)
		}
		floodMap, _ := floodEnv.Data.(map[string]any)
		outStr, _ := floodMap["stdout"].(string)
		errStr, _ := floodMap["stderr"].(string)
		if !floodEnv.Truncated || floodMap["stdout_truncated"] != true || floodMap["stderr_truncated"] != true {
			t.Fatalf("expected output truncation flags true, got env.Truncated=%v data=%+v", floodEnv.Truncated, floodMap)
		}
		if len(outStr)+len(errStr) > 160*1024 {
			t.Fatalf("combined stdout+stderr %d exceeds 160 KiB cap", len(outStr)+len(errStr))
		}
		_, _ = env.svc.UnloadSitePlugin(ctx, actor, site.ID, dotnetexec.AssemblyPluginID)
	})

	// Probe 4: Concurrent blob_stage, SHA-256 mismatch, quota & pinned/internal lifecycle directly against live NoOneConnector_net8.dll
	t.Run("connector_blob_stage_concurrency_and_pinned_lifecycle", func(t *testing.T) {
		baseID, err := envelope.DefaultSiteBaseID(psk)
		if err != nil {
			t.Fatal(err)
		}
		mgr := session.NewManager()
		epSess, err := mgr.RegisterSite(session.SiteSpec{
			SiteID:     "direct-probe-site",
			SiteBaseID: baseID,
			PSK:        psk,
			Endpoint:   host.baseURL + "/agent",
			Runtime:    "dotnet",
			Timeout:    15 * time.Second,
		})
		if err != nil {
			t.Fatalf("session.RegisterSite: %v", err)
		}

		// Concurrent UploadBlob + BlobAbort across 6 goroutines
		var wg sync.WaitGroup
		errCh := make(chan error, 12)
		for g := range 6 {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				payload := bytes.Repeat([]byte{byte(0x30 + idx)}, 300*1024)
				sum := sha256.Sum256(payload)
				bid, uerr := epSess.UploadBlob(ctx, payload, sum[:], 60000)
				if uerr != nil {
					errCh <- fmt.Errorf("goroutine %d UploadBlob: %w", idx, uerr)
					return
				}
				ab, aerr := epSess.BlobAbort(ctx, bid)
				if aerr != nil || !ab.Aborted {
					errCh <- fmt.Errorf("goroutine %d BlobAbort: ab=%+v err=%w", idx, ab, aerr)
				}
			}(g)
		}
		wg.Wait()
		close(errCh)
		for uerr := range errCh {
			t.Fatal(uerr)
		}

		// SHA-256 mismatch returns digest_mismatch and cleans blob slot
		badData := bytes.Repeat([]byte("Z"), 1024)
		wrongSum := sha256.Sum256([]byte("different"))
		if _, uerr := epSess.UploadBlob(ctx, badData, wrongSum[:], 60000); uerr == nil {
			t.Fatal("expected UploadBlob SHA-256 mismatch error")
		} else if se, ok := errors.AsType[*session.SessionError](uerr); !ok || se.Code != "digest_mismatch" {
			t.Fatalf("expected digest_mismatch, got %v", uerr)
		}

		// MaxActiveBlobs=8 -> 9th returns too_many_blobs, BlobAbort frees slot
		var held []string
		for range 8 {
			b, berr := epSess.BlobBegin(ctx, session.BlobBeginRequest{TotalSize: 64})
			if berr != nil {
				t.Fatalf("BlobBegin: %v", berr)
			}
			held = append(held, b.BlobID)
		}
		if _, berr := epSess.BlobBegin(ctx, session.BlobBeginRequest{TotalSize: 64}); berr == nil {
			t.Fatal("expected too_many_blobs on 9th BlobBegin")
		} else if se, ok := errors.AsType[*session.SessionError](berr); !ok || se.Code != "too_many_blobs" {
			t.Fatalf("expected too_many_blobs, got %v", berr)
		}
		for _, id := range held {
			_, _ = epSess.BlobAbort(ctx, id)
		}
	})

	// Probe 5: Security & Boundary Probes (symlink ancestor escape, C:evil.dll, StagingNoExec longest-prefix, confirm_in_process, entry_offset)
	t.Run("security_and_boundary_probes", func(t *testing.T) {
		if runtime.GOOS != "windows" {
			// Ensure Roslyn is installed so DotNetSnippetPlugin exercises C# CanonicalizeWithinAllowedRoots on references.
			if packPath := resolveMatrixRoslynPackPath(); packPath != "" {
				if instEnv, ierr := env.svc.ManageDotNetCompiler(ctx, actor, site.ID, app.DotNetCompilerManageInput{
					Action:   "install",
					PackPath: packPath,
				}); ierr != nil || instEnv.Status != "ok" {
					t.Fatalf("ManageDotNetCompiler(install) failed: env=%+v err=%v", instEnv, ierr)
				}
				symPath := filepath.Join(allowedDir, "sym_escape", "OutsideRef.dll")
				raw, isErr := callTestMCPTool(t, ctx, mcpSess, "run_dotnet_snippet", map[string]any{
					"site_id":    site.ID,
					"mode":       "body",
					"references": []string{symPath},
					"body":       "return 1;",
				})
				if (!isErr && !strings.Contains(raw, `"status":"error"`)) || !strings.Contains(raw, "path_not_allowed") {
					t.Fatalf("MCP symlink ancestor escape in snippet references expected path_not_allowed, got isErr=%v raw=%s", isErr, raw)
				}
			}

			outsideLib := filepath.Join(outsideDir, "liboutside.so")
			if err := os.WriteFile(outsideLib, []byte("not-an-elf"), 0o600); err != nil {
				t.Fatal(err)
			}
			symLibPath := filepath.Join(allowedDir, "sym_escape", "liboutside.so")
			libRaw, libErr := callTestMCPTool(t, ctx, mcpSess, "invoke_dotnet_native", map[string]any{
				"site_id": site.ID,
				"action":  "load_library",
				"library": symLibPath,
			})
			if (!libErr && !strings.Contains(libRaw, `"status":"error"`)) || !strings.Contains(libRaw, "path_not_allowed") {
				t.Fatalf("MCP symlink ancestor escape in interop load_library expected path_not_allowed, got isErr=%v raw=%s", libErr, libRaw)
			}
		}

		for _, tc := range []struct {
			tool string
			args map[string]any
		}{
			{
				tool: "invoke_dotnet_native",
				args: map[string]any{"site_id": site.ID, "action": "load_library", "library": "C:evil.dll"},
			},
			{
				tool: "invoke_dotnet_native",
				args: map[string]any{"site_id": site.ID, "action": "load_library", "library": "../evil.dll"},
			},
			{
				tool: "run_dotnet_snippet",
				args: map[string]any{"site_id": site.ID, "mode": "body", "references": []string{"C:evil.dll"}, "body": "return 1;"},
			},
		} {
			raw, isErr := callTestMCPTool(t, ctx, mcpSess, tc.tool, tc.args)
			if !isErr || !strings.Contains(raw, "path_not_allowed") {
				t.Fatalf("%s args=%v expected path_not_allowed, got isErr=%v raw=%s", tc.tool, tc.args, isErr, raw)
			}
		}

		exit42 := integrationExit42Shellcode(hostArch)
		unconfRaw, isErr := callTestMCPTool(t, ctx, mcpSess, "execute_dotnet_native_shellcode", map[string]any{
			"site_id":        site.ID,
			"payload_hex":    hex.EncodeToString(exit42),
			"declared_os":    hostOS,
			"declared_arch":  hostArch,
			"declared_bits":  hostBits,
			"execution_mode": "in_process",
		})
		if !isErr || !strings.Contains(unconfRaw, "invalid_argument") {
			t.Fatalf("MCP unconfirmed in_process expected invalid_argument, got isErr=%v raw=%s", isErr, unconfRaw)
		}

		oobStatus, _, oobBody := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/dotnet-native/shellcode", env.token, map[string]any{
			"payload_hex":        hex.EncodeToString(exit42),
			"declared_os":        hostOS,
			"declared_arch":      hostArch,
			"declared_bits":      hostBits,
			"execution_mode":     "in_process",
			"confirm_in_process": true,
			"entry_offset":       len(exit42) + 4,
		})
		if oobStatus != http.StatusOK || !strings.Contains(string(oobBody), `"status":"error"`) || !strings.Contains(string(oobBody), `"error_code":"invalid_payload"`) {
			t.Fatalf("in_process out-of-bounds entry_offset expected 200 error envelope invalid_payload, got %d %s", oobStatus, string(oobBody))
		}
	})
}
