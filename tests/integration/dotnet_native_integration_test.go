package integration_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/comm/handshake"
	"noone/internal/opsec"
)

func integrationNativeTriple(t *testing.T) (normOS, normArch, bits string) {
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

func integrationExit42Shellcode(arch string) []byte {
	if arch == "aarch64" {
		return []byte{0x40, 0x05, 0x80, 0x52, 0xc0, 0x03, 0x5f, 0xd6}
	}
	return []byte{0xb8, 0x2a, 0x00, 0x00, 0x00, 0xc3}
}

func integrationCrashShellcode(arch string) []byte {
	if arch == "aarch64" {
		return []byte{0x00, 0x00, 0x80, 0xd2, 0x00, 0x00, 0x40, 0xf9}
	}
	return []byte{0x31, 0xc0, 0x8b, 0x00}
}

func integrationLoopShellcode(arch string) []byte {
	if arch == "aarch64" {
		return []byte{0x00, 0x00, 0x00, 0x14}
	}
	return []byte{0xeb, 0xfe}
}

func integrationStdoutFloodShellcode(osName, arch string) []byte {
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

func integrationMinimalPE64() []byte {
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

func postJSONWebAPI(t *testing.T, ctx context.Context, url, token string, body any) (*http.Response, []byte) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-NoOne-Token", token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	respBytes, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	return resp, respBytes
}

func countStagedHelperDirs(t *testing.T, dir string) int {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), "rt-hlp-") {
			n++
		}
	}
	return n
}

func TestDotNetNativeEndToEndIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real .NET native helper integration in short mode")
	}
	hostOS, hostArch, hostBits := integrationNativeTriple(t)
	ctx := context.Background()
	imds := startIntegrationIMDSFixture(t)
	psk := bytes.Repeat([]byte{0x83}, 32)
	host := startLocalDotNet8AuditIntegrationHost(t, psk, imds.URL)

	env := newTestEnv(t)
	actor := app.AdminActor()
	site, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
		Name:             "Int-DotNet8-Native",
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

	stagingDir := t.TempDir()
	if resolved, rerr := filepath.EvalSymlinks(stagingDir); rerr == nil && resolved != "" {
		stagingDir = resolved
	}

	// 1. WebAPI POST /api/sites/{id}/dotnet-native/probe
	probeHTTP, probeBody := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/dotnet-native/probe", env.token, map[string]any{
		"staging_path":  stagingDir,
		"verify_helper": true,
	})
	if probeHTTP.StatusCode != http.StatusOK {
		t.Fatalf("WebAPI probe status=%d body=%s", probeHTTP.StatusCode, string(probeBody))
	}
	if probeHTTP.Header.Get(opsec.HeaderOpsec) != opsec.HeaderValueNoOpsec || probeHTTP.Header.Get(opsec.HeaderOpsecOperation) != opsec.OperationDotNetNativeRead {
		t.Fatalf("unexpected WebAPI probe OPSEC headers: %v", probeHTTP.Header)
	}
	if !strings.Contains(string(probeBody), "HELPER_OK") {
		t.Fatalf("WebAPI probe response missing HELPER_OK: %s", string(probeBody))
	}

	// 2. WebAPI POST /api/sites/{id}/dotnet-native/shellcode (exit 42)
	exit42 := integrationExit42Shellcode(hostArch)
	scHTTP, scBody := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/dotnet-native/shellcode", env.token, map[string]any{
		"payload_hex":   hex.EncodeToString(exit42),
		"declared_os":   hostOS,
		"declared_arch": hostArch,
		"declared_bits": hostBits,
		"staging_path":  stagingDir,
	})
	if scHTTP.StatusCode != http.StatusOK {
		t.Fatalf("WebAPI shellcode status=%d body=%s", scHTTP.StatusCode, string(scBody))
	}
	if scHTTP.Header.Get(opsec.HeaderOpsec) != opsec.HeaderValueNoOpsec || scHTTP.Header.Get(opsec.HeaderOpsecOperation) != opsec.OperationDotNetNativePay {
		t.Fatalf("unexpected WebAPI shellcode OPSEC headers: %v", scHTTP.Header)
	}
	if !strings.Contains(string(scBody), `"exit_code":"42"`) {
		t.Fatalf("WebAPI shellcode missing exit_code=42: %s", string(scBody))
	}

	// 3. WebAPI POST /api/sites/{id}/dotnet-native/pe returns unsupported_platform on non-Windows.
	if hostOS != "windows" {
		peHTTP, peBody := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/dotnet-native/pe", env.token, map[string]any{
			"payload_b64":  base64.StdEncoding.EncodeToString(integrationMinimalPE64()),
			"staging_path": stagingDir,
		})
		if peHTTP.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(string(peBody), "unsupported_platform") {
			t.Fatalf("WebAPI PE non-Windows status=%d body=%s, want 422 unsupported_platform", peHTTP.StatusCode, string(peBody))
		}
	}

	// 4. Execute over WebSocket Mux transport (crash isolation, timeout, 160 KiB output truncation).
	if _, err := env.svc.UpgradeSiteTransport(ctx, actor, site.ID, string(handshake.TransportWebSocket)); err != nil {
		t.Fatalf("UpgradeSiteTransport: %v", err)
	}
	crashEnv, err := env.svc.ExecuteDotNetNativeShellcode(ctx, actor, site.ID, app.DotNetNativeShellcodeInput{
		PayloadB64:   base64.StdEncoding.EncodeToString(integrationCrashShellcode(hostArch)),
		DeclaredOS:   hostOS,
		DeclaredArch: hostArch,
		DeclaredBits: hostBits,
		StagingPath:  stagingDir,
	})
	if err != nil {
		t.Fatalf("Mux crash shellcode failed: %v", err)
	}
	crashData, _ := crashEnv.Data.(map[string]any)
	if crashData["crashed"] != "1" {
		t.Fatalf("Mux crash shellcode expected crashed=1, env=%+v", crashEnv)
	}
	loopEnv, err := env.svc.ExecuteDotNetNativeShellcode(ctx, actor, site.ID, app.DotNetNativeShellcodeInput{
		PayloadB64:   base64.StdEncoding.EncodeToString(integrationLoopShellcode(hostArch)),
		DeclaredOS:   hostOS,
		DeclaredArch: hostArch,
		DeclaredBits: hostBits,
		StagingPath:  stagingDir,
		TimeoutMS:    250,
	})
	if err != nil || loopEnv.ErrorCode != "execution_timeout" {
		t.Fatalf("Mux timeout shellcode expected execution_timeout, got env=%+v err=%v", loopEnv, err)
	}
	if flood := integrationStdoutFloodShellcode(hostOS, hostArch); flood != nil {
		floodEnv, ferr := env.svc.ExecuteDotNetNativeShellcode(ctx, actor, site.ID, app.DotNetNativeShellcodeInput{
			PayloadB64:   base64.StdEncoding.EncodeToString(flood),
			DeclaredOS:   hostOS,
			DeclaredArch: hostArch,
			DeclaredBits: hostBits,
			StagingPath:  stagingDir,
			ArgText:      strings.Repeat("B", 32768),
		})
		if ferr != nil || !floodEnv.Truncated {
			t.Fatalf("Mux 160 KiB flood expected Truncated=true, got env=%+v err=%v", floodEnv, ferr)
		}
	}
	if _, err := env.svc.DowngradeSiteTransport(ctx, actor, site.ID); err != nil {
		t.Fatalf("DowngradeSiteTransport: %v", err)
	}

	// 5. UnloadSitePlugin("*") cleans up staged rt-hlp-* directories.
	if countStagedHelperDirs(t, stagingDir) == 0 {
		t.Fatalf("expected staged rt-hlp-* directory in %s before unload", stagingDir)
	}
	if _, err := env.svc.UnloadSitePlugin(ctx, actor, site.ID, "*"); err != nil {
		t.Fatalf("UnloadSitePlugin(*): %v", err)
	}
	if rem := countStagedHelperDirs(t, stagingDir); rem != 0 {
		t.Fatalf("expected 0 staged rt-hlp-* directories after UnloadSitePlugin(*), got %d", rem)
	}

	// 6. Real Mono host exercises net35-universal DotNetNativeHelperPlugin.dll when mcs+mono exist.
	t.Run("mono_net35_universal", func(t *testing.T) {
		monoPSK := bytes.Repeat([]byte{0x84}, 32)
		monoHost := startLocalMonoHost(t, monoPSK, imds.URL)
		monoSite, cerr := env.svc.CreateSite(ctx, app.CreateSiteInput{
			Name:             "Int-Mono-Native",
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
		monoStage := t.TempDir()
		if resolved, rerr := filepath.EvalSymlinks(monoStage); rerr == nil && resolved != "" {
			monoStage = resolved
		}
		probeEnv, perr := env.svc.ProbeDotNetNative(ctx, actor, monoSite.ID, app.DotNetNativeProbeInput{
			StagingPath:  monoStage,
			VerifyHelper: true,
		})
		if perr != nil || probeEnv.Status != "ok" {
			t.Fatalf("Mono ProbeDotNetNative failed: env=%+v err=%v", probeEnv, perr)
		}
		probeData, _ := probeEnv.Data.(map[string]any)
		probeStdout, _ := probeData["stdout"].(string)
		if !strings.Contains(probeStdout, "HELPER_OK") {
			t.Fatalf("Mono ProbeDotNetNative missing HELPER_OK: env=%+v", probeEnv)
		}
		scEnv, serr := env.svc.ExecuteDotNetNativeShellcode(ctx, actor, monoSite.ID, app.DotNetNativeShellcodeInput{
			PayloadHex:   hex.EncodeToString(exit42),
			DeclaredOS:   hostOS,
			DeclaredArch: hostArch,
			DeclaredBits: hostBits,
			StagingPath:  monoStage,
		})
		if serr != nil || scEnv.Status != "ok" {
			t.Fatalf("Mono ExecuteDotNetNativeShellcode failed: env=%+v err=%v", scEnv, serr)
		}
		scData, _ := scEnv.Data.(map[string]any)
		if scData["exit_code"] != "42" {
			t.Fatalf("Mono ExecuteDotNetNativeShellcode expected exit_code=42: env=%+v", scEnv)
		}
		if _, uerr := env.svc.UnloadSitePlugin(ctx, actor, monoSite.ID, assets.PluginIDDotNetNativeLoader); uerr != nil {
			t.Fatalf("Mono UnloadSitePlugin: %v", uerr)
		}
		if rem := countStagedHelperDirs(t, monoStage); rem != 0 {
			t.Fatalf("Mono UnloadSitePlugin left %d staged helper dirs", rem)
		}
	})
}
