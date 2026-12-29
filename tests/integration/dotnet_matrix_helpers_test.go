package integration_test

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	tcexec "github.com/testcontainers/testcontainers-go/exec"
	tclog "github.com/testcontainers/testcontainers-go/log"
	"github.com/testcontainers/testcontainers-go/wait"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/comm/handshake"
	"noone/internal/comm/traffic"
	"noone/internal/diag"
)

const (
	dotnetMatrixPort               = "8080/tcp"
	dotnetMatrixBusinessPath       = "/business"
	dotnetMatrixGateHeader         = "X-NoOne-DotNet-Gate"
	dotnetMatrixConcurrencyEnv     = "NOONE_DOTNET_MATRIX_CONCURRENCY"
	dotnetMatrixFilterEnv          = "NOONE_DOTNET_MATRIX_FILTER"
	dotnetMatrixStartWait          = 240 * time.Second
	dotnetMatrixTargetBaseTimeout  = 15 * time.Minute
	dotnetMatrixPerScenarioBuffer  = 3 * time.Minute
	dotnetMatrixCustomFallbackBody = `{"fallback":"dotnet-matrix-gate-denied"}`
)

var (
	dotnet35PluginVariants = map[string]string{
		assets.PluginIDDiagSysInfo:       "net35-universal",
		assets.PluginIDFsManager:         "net35-universal",
		assets.PluginIDCmdExec:           "net35-universal",
		assets.PluginIDPortScan:          "net35-universal",
		assets.PluginIDProcNet:           "net35-universal",
		assets.PluginIDHttpRepeater:      "net35-universal",
		assets.PluginIDHTTPDownload:      "net35-universal",
		assets.PluginIDDBManager:         "net35-universal",
		assets.PluginIDDBInspector:       "net35-universal",
		assets.PluginIDArchivePack:       "net35-universal",
		assets.PluginIDRecon:             "net35-universal",
		assets.PluginIDDotNetConfigAudit: "net35-universal",
		assets.PluginIDDotNetAssembly:    "net35-universal",
		assets.PluginIDDotNetSnippet:     "net35-universal",
		assets.PluginIDDotNetInterop:     "net35-universal",
		assets.PluginIDDotNetBundle:      "net35-universal",
	}
	dotnet8LinuxPluginVariants = map[string]string{
		assets.PluginIDDiagSysInfo:       "net35-universal",
		assets.PluginIDFsManager:         "net8-unix",
		assets.PluginIDCmdExec:           "net8-unix",
		assets.PluginIDPortScan:          "net8-universal",
		assets.PluginIDProcNet:           "net8-linux",
		assets.PluginIDHttpRepeater:      "net8-universal",
		assets.PluginIDHTTPDownload:      "net8-universal",
		assets.PluginIDDBManager:         "net8-universal",
		assets.PluginIDDBInspector:       "net8-universal",
		assets.PluginIDArchivePack:       "net8-universal",
		assets.PluginIDRecon:             "net8-universal",
		assets.PluginIDDotNetConfigAudit: "net8-universal",
		assets.PluginIDDotNetAssembly:    "net8-universal",
		assets.PluginIDDotNetSnippet:     "net8-universal",
		assets.PluginIDDotNetInterop:     "net8-universal",
		assets.PluginIDDotNetBundle:      "net8-universal",
	}
)

type dotnetMatrixExpectation struct {
	isCore                 bool
	framework              string
	sapiOrHost             string
	hostTrack              string
	localCacheStore        string
	frameworkDescPrefix    string
	clrVersionPrefix       string
	processName            string
	hasBash                bool
	expectPIDCorrelation   bool
	expectedPluginVariants map[string]string
}

func dotnetMatrixTargetTimeout(scenarioCount int) time.Duration {
	return matrixTargetTimeout(dotnetMatrixTargetBaseTimeout, dotnetMatrixPerScenarioBuffer, scenarioCount)
}

func startDotNetMatrixContainer(
	t *testing.T,
	ctx context.Context,
	label string,
	repo string,
	dockerfile string,
	files map[string][]byte,
	env map[string]string,
	scopeLabel string,
) (*testcontainers.DockerContainer, string) {
	t.Helper()
	archive, tag := dotnetBuildContextArchive(t, dockerfile, files)
	req := testcontainers.ContainerRequest{
		FromDockerfile: testcontainers.FromDockerfile{
			ContextArchive: archive,
			Dockerfile:     "Dockerfile",
			Repo:           repo,
			Tag:            tag,
			KeepImage:      true,
			BuildLogWriter: os.Stderr,
		},
		ExposedPorts: []string{dotnetMatrixPort},
		Env:          env,
		WaitingFor: wait.ForHTTP(dotnetMatrixBusinessPath).
			WithPort(dotnetMatrixPort).
			WithForcedIPv4LocalHost().
			WithStatusCodeMatcher(func(code int) bool { return code == http.StatusOK }).
			WithResponseMatcher(javaMatrixBusinessResponseOK).
			WithPollInterval(time.Second).
			WithStartupTimeout(dotnetMatrixStartWait),
		Labels: map[string]string{"org.noone.test.scope": scopeLabel},
	}
	opts := []testcontainers.ContainerCustomizer{
		testcontainers.WithLogger(tclog.TestLogger(t)),
		testcontainers.CustomizeRequest(testcontainers.GenericContainerRequest{ContainerRequest: req}),
		withLoopbackPortBindings(dotnetMatrixPort),
	}
	ctr, err := runContainerWithRetry(ctx, "", opts...)
	testcontainers.CleanupContainer(t, ctr)
	if err != nil {
		t.Fatalf("start %s: %v\n%s", label, err, readContainerLogs(ctr))
	}
	return ctr, containerHTTPBaseURL(t, ctx, ctr, dotnetMatrixPort)
}

func filterDotNetMatrixTargets[T any](targets []T, filter string, match func(T) (version, image string)) []T {
	if filter == "" {
		return append([]T(nil), targets...)
	}
	var matched []T
	for _, target := range targets {
		version, image := match(target)
		if strings.Contains(version, filter) || strings.Contains(image, filter) {
			matched = append(matched, target)
		}
	}
	return matched
}

func runDotNetMatrixTargets[T any](
	t *testing.T,
	targets []T,
	meta func(T) (version string, fullPlugins bool),
	runTarget func(t *testing.T, ctx context.Context, target T),
) {
	t.Helper()
	javaMatrixRequireDocker(t)
	concurrency := javaMatrixConcurrency(t, dotnetMatrixConcurrencyEnv)
	sem := make(chan struct{}, concurrency)
	var maxTargetTimeout time.Duration
	for _, target := range targets {
		_, fullPlugins := meta(target)
		scenarios := 3
		if fullPlugins {
			scenarios++
		}
		maxTargetTimeout = max(maxTargetTimeout, dotnetMatrixTargetTimeout(scenarios))
	}
	requireContainerMatrixTimeoutBudget(t, maxTargetTimeout)

	for _, target := range targets {
		version, fullPlugins := meta(target)
		t.Run(version, func(t *testing.T) {
			if concurrency > 1 {
				t.Parallel()
			}
			sem <- struct{}{}
			t.Cleanup(func() { <-sem })

			scenarios := 3
			if fullPlugins {
				scenarios++
			}
			ctx, cancel := context.WithTimeout(context.Background(), dotnetMatrixTargetTimeout(scenarios))
			defer cancel()
			runTarget(t, ctx, target)
		})
	}
}

func dotnetMatrixCustomTrafficProfile(t *testing.T, gateValue string) *traffic.TrafficProfile {
	t.Helper()
	tp := traffic.DefaultTrafficProfile()
	tp.ID = "dotnet-matrix-custom"
	tp.Name = "DotNet Matrix Custom"
	tp.Request.Carrier = traffic.CarrierSpec{
		Type:     traffic.CarrierTemplate,
		Template: `{"payload":"{{payload}}","meta":"ok"}`,
	}
	tp.Request.Encoding = traffic.EncodingBase64URL
	tp.Request.ContentType = "application/json"
	tp.Request.Match = []traffic.MatchRule{
		{
			Location: "header",
			Name:     dotnetMatrixGateHeader,
			Op:       "exact",
			Value:    gateValue,
		},
	}
	tp.Response.Carrier = traffic.CarrierSpec{
		Type:     traffic.CarrierTemplate,
		Template: `{"result":"{{payload}}","ok":true}`,
	}
	tp.Response.Encoding = traffic.EncodingBase64URL
	tp.Response.ContentType = "application/json"
	tp.Response.StatusCode = http.StatusOK
	tp.Response.FallbackStatus = http.StatusNotFound
	tp.Response.FallbackContentType = "application/json; charset=utf-8"
	tp.Response.FallbackBody = dotnetMatrixCustomFallbackBody
	withHash, err := tp.WithHash()
	if err != nil {
		t.Fatalf("compute custom traffic profile hash: %v", err)
	}
	return &withHash
}

func assertDotNetMatrixBusinessOK(t *testing.T, targetURL string) {
	t.Helper()
	assertHTTPBusinessOK(t, targetURL)
}

func assertDotNetMatrixFallback(t *testing.T, targetURL string, wantStatus int, wantBodySubstr string) {
	t.Helper()
	cli := &http.Client{Timeout: javaMatrixExecTimeout}
	resp, err := cli.Get(targetURL)
	if err != nil {
		t.Fatalf("fallback request %s failed: %v", targetURL, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read fallback response %s: %v", targetURL, err)
	}
	if resp.StatusCode != wantStatus || !strings.Contains(string(body), wantBodySubstr) {
		t.Fatalf("fallback request %s got status=%d body=%q, want status=%d containing %q", targetURL, resp.StatusCode, string(body), wantStatus, wantBodySubstr)
	}
}

func assertDotNetMatrixDiagnostics(t *testing.T, snapshot *diag.SysInfoSnapshot, expect dotnetMatrixExpectation) {
	t.Helper()
	if snapshot.Runtime.Language != "dotnet" {
		t.Fatalf("runtime.language = %q, want dotnet", snapshot.Runtime.Language)
	}
	if snapshot.Runtime.Framework != expect.framework {
		t.Fatalf("runtime.framework = %q, want %q", snapshot.Runtime.Framework, expect.framework)
	}
	if snapshot.Runtime.SAPIOrHost != expect.sapiOrHost {
		t.Fatalf("runtime.sapi_or_host = %q, want %q", snapshot.Runtime.SAPIOrHost, expect.sapiOrHost)
	}
	dn := snapshot.Runtime.Details.DotNet
	if dn == nil {
		t.Fatalf("runtime.details.dotnet missing in diagnostic snapshot")
	}
	if dn.IsCore != expect.isCore {
		t.Fatalf("dotnet.is_core = %v, want %v", dn.IsCore, expect.isCore)
	}
	if dn.IsAspNetCore != expect.isCore {
		t.Fatalf("dotnet.is_aspnet_core = %v, want %v", dn.IsAspNetCore, expect.isCore)
	}
	if dn.IsIISHosted != !expect.isCore {
		t.Fatalf("dotnet.is_iis_hosted = %v, want %v", dn.IsIISHosted, !expect.isCore)
	}
	if dn.CollectibleALC != expect.isCore {
		t.Fatalf("dotnet.assembly_load_context_collectible = %v, want %v", dn.CollectibleALC, expect.isCore)
	}
	if expect.clrVersionPrefix != "" {
		if !strings.HasPrefix(dn.CLRVersion, expect.clrVersionPrefix) {
			t.Fatalf("dotnet.clr_version = %q, want prefix %q", dn.CLRVersion, expect.clrVersionPrefix)
		}
	}
	if expect.frameworkDescPrefix != "" {
		if dn.FrameworkDesc == nil || !strings.HasPrefix(*dn.FrameworkDesc, expect.frameworkDescPrefix) {
			t.Fatalf("dotnet.framework_description = %v, want prefix %q", dn.FrameworkDesc, expect.frameworkDescPrefix)
		}
	}
}

func assertDotNetMatrixConnected(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	siteID string,
	expect dotnetMatrixExpectation,
	result *app.ConnectResult,
	logsFn func() string,
) {
	t.Helper()
	if !strings.HasPrefix(result.RuntimeReported, "dotnet ") {
		t.Fatalf("ping runtime = %q, want prefix \"dotnet \"", result.RuntimeReported)
	}
	if !result.AutoCollected || result.InitialSnapshot == nil {
		t.Fatalf("first connection did not auto-collect diagnostics: auto_collected=%v error=%q %s\n%s",
			result.AutoCollected, result.AutoCollectErr, diagnosticRunDetail(t, ctx, env, siteID), logsFn())
	}
	snapshot := mustDecodeSysInfoSnapshot(t, result.InitialSnapshot.BodyJSON)
	assertDotNetMatrixDiagnostics(t, &snapshot, expect)

	storedSite, err := env.svc.GetSite(ctx, siteID)
	if err != nil {
		t.Fatalf("GetSite: %v", err)
	}
	if storedSite.Capabilities == nil {
		t.Fatalf("site capabilities missing after ConnectSite")
	}
	caps := storedSite.Capabilities.Capabilities
	if !caps.MemoryResident || caps.HostTrack != expect.hostTrack || caps.LocalCacheStore != expect.localCacheStore {
		t.Fatalf("unexpected capabilities: %+v (want host_track=%q local_cache_store=%q)", caps, expect.hostTrack, expect.localCacheStore)
	}

	stored, err := env.svc.GetSnapshot(ctx, siteID, result.InitialSnapshot.RunID)
	if err != nil || stored.Runtime != "dotnet" || stored.SummaryText == "" {
		t.Fatalf("persisted snapshot: stored=%+v err=%v", stored, err)
	}
	rtLabel, err := env.svc.CheckConnection(ctx, app.AdminActor(), siteID)
	if err != nil || !strings.HasPrefix(rtLabel, "dotnet ") {
		t.Fatalf("CheckConnection failed: runtime=%q err=%v\n%s", rtLabel, err, logsFn())
	}
}

func assertDotNetMatrixStreamRoundTrip(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	siteID string,
	mode handshake.TransportMode,
	snapshotLabel string,
	logsFn func() string,
) {
	t.Helper()
	actor := app.AdminActor()
	upgraded, err := env.svc.UpgradeSiteTransport(ctx, actor, siteID, string(mode))
	if err != nil || upgraded.ActiveTransport != string(mode) {
		t.Fatalf("UpgradeSiteTransport(%s): res=%+v err=%v\n%s", mode, upgraded, err, logsFn())
	}
	rtLabel, err := env.svc.CheckConnection(ctx, actor, siteID)
	if err != nil || !strings.HasPrefix(rtLabel, "dotnet ") {
		t.Fatalf("CheckConnection over %s failed: runtime=%q err=%v\n%s", mode, rtLabel, err, logsFn())
	}
	snap, _, err := env.svc.CollectSnapshot(ctx, actor, siteID, snapshotLabel)
	if err != nil || snap == nil || snap.SummaryText == "" {
		t.Fatalf("CollectSnapshot over %s failed: snap=%+v err=%v\n%s", mode, snap, err, logsFn())
	}
	stored, err := env.svc.GetSnapshot(ctx, siteID, snap.RunID)
	if err != nil || stored.SummaryText == "" {
		t.Fatalf("GetSnapshot over %s failed: stored=%+v err=%v", mode, stored, err)
	}
	downgraded, err := env.svc.DowngradeSiteTransport(ctx, actor, siteID)
	if err != nil || downgraded.ActiveTransport != string(handshake.TransportUnaryHTTP) {
		t.Fatalf("DowngradeSiteTransport after %s: res=%+v err=%v\n%s", mode, downgraded, err, logsFn())
	}
	rtLabel, err = env.svc.CheckConnection(ctx, actor, siteID)
	if err != nil || !strings.HasPrefix(rtLabel, "dotnet ") {
		t.Fatalf("CheckConnection after downgrade from %s failed: runtime=%q err=%v\n%s", mode, rtLabel, err, logsFn())
	}
}

func dotnetBuildContextArchive(t *testing.T, dockerfile string, files map[string][]byte) (*bytes.Reader, string) {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	h := sha256.New()

	writeEntry := func(name string, data []byte) {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(data))}); err != nil {
			t.Fatalf("write tar header %s: %v", name, err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatalf("write tar body %s: %v", name, err)
		}
		_, _ = h.Write([]byte(name))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write(data)
		_, _ = h.Write([]byte{0})
	}

	writeEntry("Dockerfile", []byte(dockerfile))
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		writeEntry(name, files[name])
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar archive: %v", err)
	}
	sum := h.Sum(nil)
	return bytes.NewReader(buf.Bytes()), fmt.Sprintf("%x", sum[:12])
}

func dotnetMatrixTestdataDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("testdata", "dotnet_matrix"))
	if err != nil {
		t.Fatalf("resolve dotnet_matrix testdata dir: %v", err)
	}
	return dir
}

func dotnetExecInContainer(t *testing.T, ctx context.Context, ctr *testcontainers.DockerContainer, cmd ...string) string {
	t.Helper()
	code, out, err := ctr.Exec(ctx, cmd, tcexec.Multiplexed())
	if err != nil {
		t.Fatalf("exec %v in container: %v", cmd, err)
	}
	var raw bytes.Buffer
	if out != nil {
		if _, err := io.Copy(&raw, out); err != nil {
			t.Fatalf("read exec output for %v: %v", cmd, err)
		}
	}
	if code != 0 {
		t.Fatalf("exec %v exited %d:\n%s", cmd, code, raw.String())
	}
	return strings.TrimSpace(raw.String())
}

func dotnetReadTestdataFile(t *testing.T, dir, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatalf("read testdata %s: %v", name, err)
	}
	return data
}
