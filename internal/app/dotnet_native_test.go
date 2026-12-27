package app_test

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/diag"
	"noone/internal/javaexec"
	"noone/internal/store"
)

func hostDotNetNativeTriple(t *testing.T) (normOS, normArch, bits string) {
	t.Helper()
	switch runtime.GOOS {
	case "darwin", "linux", "windows":
		normOS = runtime.GOOS
	default:
		t.Skipf("unsupported host OS %s for native helper test", runtime.GOOS)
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
		t.Skipf("unsupported host arch %s for native helper test", runtime.GOARCH)
	}
	return normOS, normArch, bits
}

func buildTestHostExit42Shellcode(arch string) []byte {
	if arch == "aarch64" {
		return []byte{0x40, 0x05, 0x80, 0x52, 0xc0, 0x03, 0x5f, 0xd6}
	}
	return []byte{0xb8, 0x2a, 0x00, 0x00, 0x00, 0xc3}
}

func buildTestHostCrashShellcode(arch string) []byte {
	if arch == "aarch64" {
		return []byte{0x00, 0x00, 0x80, 0xd2, 0x00, 0x00, 0x40, 0xf9}
	}
	return []byte{0x31, 0xc0, 0x8b, 0x00}
}

func buildTestHostLoopShellcode(arch string) []byte {
	if arch == "aarch64" {
		return []byte{0x00, 0x00, 0x00, 0x14}
	}
	return []byte{0xeb, 0xfe}
}

func buildTestHostStdoutFloodShellcode(osName, arch string) []byte {
	if osName == "darwin" && arch == "aarch64" {
		return []byte{
			0xe9, 0x03, 0x00, 0xaa,
			0xea, 0x03, 0x01, 0xaa,
			0xcb, 0x00, 0x80, 0x52,
			0x20, 0x00, 0x80, 0x52,
			0xe1, 0x03, 0x09, 0xaa,
			0xe2, 0x03, 0x0a, 0xaa,
			0x90, 0x00, 0x80, 0x52,
			0x01, 0x10, 0x00, 0xd4,
			0x6b, 0x05, 0x00, 0x71,
			0x41, 0xff, 0xff, 0x54,
			0x00, 0x00, 0x80, 0x52,
			0xc0, 0x03, 0x5f, 0xd6,
		}
	}
	if osName == "linux" && arch == "x86_64" {
		return []byte{
			0x49, 0x89, 0xf8,
			0x49, 0x89, 0xf1,
			0x41, 0xba, 0x06, 0x00, 0x00, 0x00,
			0xb8, 0x01, 0x00, 0x00, 0x00,
			0xbf, 0x01, 0x00, 0x00, 0x00,
			0x4c, 0x89, 0xc6,
			0x4c, 0x89, 0xca,
			0x0f, 0x05,
			0x41, 0xff, 0xca,
			0x75, 0xe9,
			0x31, 0xc0,
			0xc3,
		}
	}
	if osName == "linux" && arch == "aarch64" {
		return []byte{
			0xe9, 0x03, 0x00, 0xaa,
			0xea, 0x03, 0x01, 0xaa,
			0xcb, 0x00, 0x80, 0x52,
			0x20, 0x00, 0x80, 0x52,
			0xe1, 0x03, 0x09, 0xaa,
			0xe2, 0x03, 0x0a, 0xaa,
			0x08, 0x08, 0x80, 0xd2,
			0x01, 0x00, 0x00, 0xd4,
			0x6b, 0x05, 0x00, 0x71,
			0x41, 0xff, 0xff, 0x54,
			0x00, 0x00, 0x80, 0x52,
			0xc0, 0x03, 0x5f, 0xd6,
		}
	}
	return nil
}

func buildTestMinimalPE64() []byte {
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

func findStagedNativeHelperDirs(t *testing.T, root string) []string {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("ReadDir(%s): %v", root, err)
	}
	var dirs []string
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), "rt-hlp-") {
			dirs = append(dirs, filepath.Join(root, entry.Name()))
		}
	}
	return dirs
}

func TestDotNetNativeRealKestrelAndHelper(t *testing.T) {
	hostOS, hostArch, hostBits := hostDotNetNativeTriple(t)
	ctx := context.Background()
	imds := startLocalIMDSFixture(t)
	psk := make([]byte, 32)
	for i := range psk {
		psk[i] = byte(0x70 + i)
	}
	host := startRealDotNet8AuditHost(t, psk, imds.URL)

	svc, err := app.Open(app.Options{WorkspaceDir: evalRealTempDir(t)})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:             "RealDotNet8Native",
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

	sandbox := evalRealTempDir(t)
	allowedDir := filepath.Join(sandbox, "allowed")
	outsideDir := filepath.Join(sandbox, "outside")
	if err := os.MkdirAll(allowedDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outsideDir, 0o700); err != nil {
		t.Fatal(err)
	}

	if _, err := svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopeCodeExecRead, app.ScopeNativeExecute},
		AllowedRoots: []string{allowedDir},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission: %v", err)
	}
	mcpActor := app.Actor{Type: "mcp", ClientID: "test-mcp-client", RequestID: "req-dotnet-native"}

	// 1. Internal native loader plugin IDs cannot be loaded/executed directly, and helper cannot be unloaded directly.
	for _, internalID := range []string{assets.PluginIDDotNetNativeLoader, assets.PluginIDDotNetNativeHelper} {
		if _, lerr := svc.LoadSitePlugin(ctx, admin, site.ID, app.LoadSitePluginInput{BuiltinID: internalID}); !errors.Is(lerr, app.ErrInvalidInput) {
			t.Fatalf("LoadSitePlugin(%s) = %v, want ErrInvalidInput", internalID, lerr)
		}
		if _, eerr := svc.ExecSitePlugin(ctx, admin, site.ID, app.ExecSitePluginInput{PluginID: internalID}); !errors.Is(eerr, app.ErrInvalidInput) {
			t.Fatalf("ExecSitePlugin(%s) = %v, want ErrInvalidInput", internalID, eerr)
		}
	}
	if _, uerr := svc.UnloadSitePlugin(ctx, admin, site.ID, assets.PluginIDDotNetNativeHelper); !errors.Is(uerr, app.ErrInvalidInput) {
		t.Fatalf("UnloadSitePlugin(%s) = %v, want ErrInvalidInput", assets.PluginIDDotNetNativeHelper, uerr)
	}

	// 2. ProbeDotNetNative rejects out-of-bounds staging_path and succeeds inside allowed_roots with HELPER_OK.
	if _, perr := svc.ProbeDotNetNative(ctx, mcpActor, site.ID, app.DotNetNativeProbeInput{
		StagingPath:  outsideDir,
		VerifyHelper: true,
	}); perr == nil {
		t.Fatal("expected ProbeDotNetNative to reject out-of-bounds staging_path")
	} else if code, ok := javaexec.IsErrorCode(perr); !ok || code != "path_not_allowed" {
		t.Fatalf("ProbeDotNetNative out-of-bounds err = %v, want path_not_allowed", perr)
	}

	probeEnv, err := svc.ProbeDotNetNative(ctx, mcpActor, site.ID, app.DotNetNativeProbeInput{
		VerifyHelper: true,
	})
	if err != nil || probeEnv == nil || probeEnv.Status != "ok" {
		t.Fatalf("ProbeDotNetNative failed: env=%+v err=%v", probeEnv, err)
	}
	probeData, _ := probeEnv.Data.(map[string]any)
	if probeData["helper_available"] != true {
		t.Fatalf("expected helper_available=true, got %+v", probeData)
	}
	stdout, ok := probeData["stdout"].(string)
	if !ok {
		t.Fatalf("expected string probe stdout, got %T (%v)", probeData["stdout"], probeData["stdout"])
	}
	if !strings.Contains(strings.TrimSpace(stdout), "HELPER_OK") {
		t.Fatalf("expected HELPER_OK in probe stdout, got %q", stdout)
	}
	if probeData["target_os"] != hostOS || probeData["target_arch"] != hostArch || probeData["target_bits"] != hostBits {
		t.Fatalf("probe platform mismatch: got (%v/%v/%v), want (%s/%s/%s)",
			probeData["target_os"], probeData["target_arch"], probeData["target_bits"], hostOS, hostArch, hostBits)
	}
	if stagedDirs := findStagedNativeHelperDirs(t, allowedDir); len(stagedDirs) != 1 {
		t.Fatalf("expected 1 staged rt-hlp-* dir in %s, got %v", allowedDir, stagedDirs)
	}

	// 3. Internal plugin must remain hidden in ListSitePlugins.
	pluginsResp, err := svc.ListSitePlugins(ctx, admin, site.ID)
	if err != nil {
		t.Fatalf("ListSitePlugins: %v", err)
	}
	for _, p := range pluginsResp.Plugins {
		if p.PluginID == assets.PluginIDDotNetNativeLoader || p.PluginID == assets.PluginIDDotNetNativeHelper {
			t.Fatalf("internal plugin %q leaked into ListSitePlugins", p.PluginID)
		}
	}

	// 4. ExecuteDotNetNativeShellcode rejects in_process mode and platform mismatch.
	exit42 := buildTestHostExit42Shellcode(hostArch)
	if _, serr := svc.ExecuteDotNetNativeShellcode(ctx, admin, site.ID, app.DotNetNativeShellcodeInput{
		PayloadB64:    base64.StdEncoding.EncodeToString(exit42),
		DeclaredOS:    hostOS,
		DeclaredArch:  hostArch,
		DeclaredBits:  hostBits,
		ExecutionMode: "in_process",
	}); serr == nil {
		t.Fatal("expected in_process execution_mode to be rejected")
	} else if code, ok := javaexec.IsErrorCode(serr); !ok || code != "invalid_argument" {
		t.Fatalf("in_process err = %v, want invalid_argument", serr)
	}

	wrongOS := "linux"
	if hostOS == "linux" {
		wrongOS = "darwin"
	}
	if _, serr := svc.ExecuteDotNetNativeShellcode(ctx, admin, site.ID, app.DotNetNativeShellcodeInput{
		PayloadB64:   base64.StdEncoding.EncodeToString(exit42),
		DeclaredOS:   wrongOS,
		DeclaredArch: hostArch,
		DeclaredBits: hostBits,
	}); serr == nil {
		t.Fatal("expected platform_mismatch error")
	} else if code, ok := javaexec.IsErrorCode(serr); !ok || code != "platform_mismatch" {
		t.Fatalf("platform mismatch err = %v, want platform_mismatch", serr)
	}

	// 5. Execute valid host-arch shellcode returning exit_code=42.
	okEnv, err := svc.ExecuteDotNetNativeShellcode(ctx, mcpActor, site.ID, app.DotNetNativeShellcodeInput{
		PayloadHex:   hex.EncodeToString(exit42),
		DeclaredOS:   hostOS,
		DeclaredArch: hostArch,
		DeclaredBits: hostBits,
	})
	if err != nil || okEnv == nil || okEnv.Status != "ok" {
		t.Fatalf("ExecuteDotNetNativeShellcode(exit42) failed: env=%+v err=%v", okEnv, err)
	}
	okData, _ := okEnv.Data.(map[string]any)
	if okData["exit_code"] != "42" || okData["crashed"] != "0" || okData["timed_out"] != "0" {
		t.Fatalf("unexpected exit42 data: %+v", okData)
	}

	// 6. Crashing shellcode reports crashed="1" and does NOT crash Kestrel host.
	crashEnv, err := svc.ExecuteDotNetNativeShellcode(ctx, mcpActor, site.ID, app.DotNetNativeShellcodeInput{
		PayloadB64:   base64.StdEncoding.EncodeToString(buildTestHostCrashShellcode(hostArch)),
		DeclaredOS:   hostOS,
		DeclaredArch: hostArch,
		DeclaredBits: hostBits,
	})
	if err != nil || crashEnv == nil {
		t.Fatalf("ExecuteDotNetNativeShellcode(crash) failed: %v", err)
	}
	crashData, _ := crashEnv.Data.(map[string]any)
	if crashData["crashed"] != "1" || crashData["timed_out"] != "0" {
		t.Fatalf("expected crashed=1 timed_out=0, got %+v", crashData)
	}
	if _, cerr := svc.CheckConnection(ctx, admin, site.ID); cerr != nil {
		t.Fatalf("Kestrel host did not survive crashing shellcode: %v", cerr)
	}

	// 7. Infinite-loop shellcode times out within timeout_ms and reports timed_out="1".
	loopEnv, err := svc.ExecuteDotNetNativeShellcode(ctx, mcpActor, site.ID, app.DotNetNativeShellcodeInput{
		PayloadB64:   base64.StdEncoding.EncodeToString(buildTestHostLoopShellcode(hostArch)),
		DeclaredOS:   hostOS,
		DeclaredArch: hostArch,
		DeclaredBits: hostBits,
		TimeoutMS:    250,
	})
	if err != nil || loopEnv == nil || loopEnv.Status != "error" || loopEnv.ErrorCode != "timeout" {
		t.Fatalf("expected timeout for infinite-loop shellcode, got env=%+v err=%v", loopEnv, err)
	}
	loopData, _ := loopEnv.Data.(map[string]any)
	if loopData["timed_out"] != "1" {
		t.Fatalf("expected timed_out=1, got %+v", loopData)
	}

	// 8. 160 KiB combined output budget sets truncated="1".
	if flood := buildTestHostStdoutFloodShellcode(hostOS, hostArch); flood != nil {
		floodEnv, ferr := svc.ExecuteDotNetNativeShellcode(ctx, mcpActor, site.ID, app.DotNetNativeShellcodeInput{
			PayloadB64:   base64.StdEncoding.EncodeToString(flood),
			DeclaredOS:   hostOS,
			DeclaredArch: hostArch,
			DeclaredBits: hostBits,
			ArgText:      strings.Repeat("A", 32768),
		})
		if ferr != nil || floodEnv == nil || floodEnv.Status != "ok" || !floodEnv.Truncated {
			t.Fatalf("expected truncated=true for 160 KiB flood, got env=%+v err=%v", floodEnv, ferr)
		}
		floodData, _ := floodEnv.Data.(map[string]any)
		if floodData["truncated"] != "1" || floodData["output_bytes"] != "163840" {
			t.Fatalf("unexpected flood data: %+v", floodData)
		}
	}

	// 9. Out-of-bounds and symlink-escaped payload_path both rejected with path_not_allowed.
	outsidePayload := filepath.Join(outsideDir, "outside.bin")
	if err := os.WriteFile(outsidePayload, exit42, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, perr := svc.ExecuteDotNetNativeShellcode(ctx, mcpActor, site.ID, app.DotNetNativeShellcodeInput{
		PayloadPath:  outsidePayload,
		DeclaredOS:   hostOS,
		DeclaredArch: hostArch,
		DeclaredBits: hostBits,
	}); perr == nil {
		t.Fatal("expected out-of-bounds payload_path to fail")
	} else if code, ok := javaexec.IsErrorCode(perr); !ok || code != "path_not_allowed" {
		t.Fatalf("out-of-bounds payload_path err = %v, want path_not_allowed", perr)
	}

	symlinkPayload := filepath.Join(allowedDir, "escape-link.bin")
	if err := os.Symlink(outsidePayload, symlinkPayload); err == nil {
		symEnv, serr := svc.ExecuteDotNetNativeShellcode(ctx, mcpActor, site.ID, app.DotNetNativeShellcodeInput{
			PayloadPath:  symlinkPayload,
			DeclaredOS:   hostOS,
			DeclaredArch: hostArch,
			DeclaredBits: hostBits,
		})
		if serr != nil {
			if code, ok := javaexec.IsErrorCode(serr); !ok || code != "path_not_allowed" {
				t.Fatalf("symlink payload_path err = %v, want path_not_allowed", serr)
			}
		} else if symEnv.Status != "error" || symEnv.ErrorCode != "path_not_allowed" {
			t.Fatalf("expected symlink payload_path rejected with path_not_allowed, got env=%+v", symEnv)
		}
	}

	// 10. ExecuteDotNetNativePE returns unsupported_platform on non-Windows and enforces allowed_roots.
	if _, perr := svc.ExecuteDotNetNativePE(ctx, mcpActor, site.ID, app.DotNetNativePEInput{
		PayloadPath: outsidePayload,
	}); perr == nil {
		t.Fatal("expected out-of-bounds PE payload_path to fail")
	} else if code, ok := javaexec.IsErrorCode(perr); !ok || code != "path_not_allowed" {
		t.Fatalf("out-of-bounds PE payload_path err = %v, want path_not_allowed", perr)
	}
	if hostOS != "windows" {
		if _, perr := svc.ExecuteDotNetNativePE(ctx, mcpActor, site.ID, app.DotNetNativePEInput{
			PayloadB64: base64.StdEncoding.EncodeToString(buildTestMinimalPE64()),
		}); perr == nil {
			t.Fatal("expected unsupported_platform for PE on non-Windows")
		} else if code, ok := javaexec.IsErrorCode(perr); !ok || code != "unsupported_platform" {
			t.Fatalf("PE non-Windows err = %v, want unsupported_platform", perr)
		}
	}

	// 11. UnloadSitePlugin(dotnet.native_loader) triggers plugin close and removes staged rt-hlp-* dirs.
	unloadResp, err := svc.UnloadSitePlugin(ctx, admin, site.ID, assets.PluginIDDotNetNativeLoader)
	if err != nil || unloadResp.Unloaded < 1 {
		t.Fatalf("UnloadSitePlugin(dotnet.native_loader) = %+v err=%v", unloadResp, err)
	}
	if remaining := findStagedNativeHelperDirs(t, allowedDir); len(remaining) != 0 {
		t.Fatalf("expected staged rt-hlp-* dirs cleaned up on unload, remaining=%v", remaining)
	}

	// 12. Verify high-risk audit logs recorded for dotnet.native.payload and native history persisted.
	count, err := svc.CountActivityFiltered(ctx, store.ActivityFilter{SiteID: site.ID, Action: "mcp.execute_dotnet_native_shellcode"})
	if err != nil || count == 0 {
		t.Fatalf("expected mcp.execute_dotnet_native_shellcode activity logs, count=%d err=%v", count, err)
	}

	// 13. Confirmed in_process shellcode execution (returns 42 in-process on supported host or structured error) + history entry_id check.
	inProcEnv, err := svc.ExecuteDotNetNativeShellcode(ctx, admin, site.ID, app.DotNetNativeShellcodeInput{
		PayloadB64:       base64.StdEncoding.EncodeToString(exit42),
		DeclaredOS:       hostOS,
		DeclaredArch:     hostArch,
		DeclaredBits:     hostBits,
		ExecutionMode:    "in_process",
		ConfirmInProcess: true,
	})
	if err != nil || inProcEnv == nil || inProcEnv.EntryID == "" {
		t.Fatalf("confirmed in_process ExecuteDotNetNativeShellcode failed: env=%+v err=%v", inProcEnv, err)
	}

	hist, err := svc.ListDotNetExecHistory(ctx, admin, site.ID, store.DotNetExecHistoryQuery{Panel: "native", Limit: 20})
	if err != nil {
		t.Fatalf("ListDotNetExecHistory(native): %v", err)
	}
	if len(hist) == 0 || hist[0].ID != inProcEnv.EntryID || hist[0].Panel != "native" {
		t.Fatalf("expected native history entry %q, got %+v", inProcEnv.EntryID, hist)
	}
}

func TestDotNetNativeNonCanonicalOSSnapshotFallsBackToRemoteProbe(t *testing.T) {
	hostOS, hostArch, hostBits := hostDotNetNativeTriple(t)
	ctx := context.Background()
	psk := make([]byte, 32)
	for i := range psk {
		psk[i] = byte(0x50 + i)
	}
	host := startRealDotNet8AuditHost(t, psk, "")

	workspace := evalRealTempDir(t)
	svc, err := app.Open(app.Options{WorkspaceDir: workspace})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:             "RealDotNet8NonCanonicalSnapshot",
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

	st, err := store.Open(filepath.Join(workspace, "noone.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	osName := "Unix 27.4.0.0"
	bitness := 64
	if hostBits == "32" {
		bitness = 32
	}
	snapBody, err := json.Marshal(diag.SysInfoSnapshot{
		SchemaVersion: "2.0",
		Host: diag.HostInfo{
			OSFamily: "Unix",
			OSName:   &osName,
			Arch:     hostArch,
		},
		Runtime: diag.RuntimeInfo{
			Language: "dotnet",
			Bitness:  &bitness,
		},
	})
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	runID := "run-noncanonical-unix-snapshot"
	if _, _, err := st.StartCollectionRun(ctx, store.CollectionRun{
		ID:        runID,
		SiteID:    site.ID,
		ClientID:  "test",
		StartedAt: now,
	}); err != nil {
		t.Fatalf("StartCollectionRun: %v", err)
	}
	if err := st.CompleteCollectionRun(ctx, store.Snapshot{
		RunID:            runID,
		SiteID:           site.ID,
		ObservedAt:       now,
		ReceivedAt:       now,
		SchemaVersion:    "2.0",
		CollectorVersion: "test",
		Runtime:          "dotnet",
		SummaryText:      "Unix 27.4.0.0",
		BodyJSON:         string(snapBody),
	}, store.ActivityEntry{
		ID:           "act-noncanonical-unix-snapshot",
		CreatedAt:    now,
		ActorType:    "admin",
		Action:       "diag.collect",
		TargetSiteID: site.ID,
		Decision:     "allow",
		ResultCode:   "ok",
	}); err != nil {
		t.Fatalf("CompleteCollectionRun: %v", err)
	}

	exit42 := buildTestHostExit42Shellcode(hostArch)
	env, err := svc.ExecuteDotNetNativeShellcode(ctx, admin, site.ID, app.DotNetNativeShellcodeInput{
		PayloadB64:   base64.StdEncoding.EncodeToString(exit42),
		DeclaredOS:   hostOS,
		DeclaredArch: hostArch,
		DeclaredBits: hostBits,
	})
	if err != nil {
		t.Fatalf("ExecuteDotNetNativeShellcode should fall back to remote native_probe instead of failing: %v", err)
	}
	if env == nil || env.Status != "ok" {
		t.Fatalf("unexpected ExecuteDotNetNativeShellcode envelope: %+v", env)
	}
	data, _ := env.Data.(map[string]any)
	if data["exit_code"] != "42" || data["crashed"] != "0" || data["timed_out"] != "0" {
		t.Fatalf("unexpected exit42 data after remote probe fallback: %+v", data)
	}
}
