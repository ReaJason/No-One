package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/testcontainers/testcontainers-go"
	tcexec "github.com/testcontainers/testcontainers-go/exec"
	tclog "github.com/testcontainers/testcontainers-go/log"
	"github.com/testcontainers/testcontainers-go/wait"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/comm/traffic"
	"noone/internal/diag"
	"noone/internal/scriptgen"
)

const (
	phpMatrixGateHeader        = "X-NoOne-Gate"
	phpMatrixBusinessName      = "noone-business.php"
	phpMatrixPrependSubdir     = "prepend"
	phpMatrixPrependScriptName = "noone-prepend.php"
	phpMatrixFallbackStatus    = http.StatusNotFound
	phpMatrixFallbackBody      = `{"fallback_ok":true}`
	phpMatrixPort              = "80/tcp"
	phpMatrixStartWait         = 120 * time.Second
	phpMatrixTargetBaseTimeout = 6 * time.Minute
	phpMatrixPerProfileBuffer  = 2 * time.Minute
	phpMatrixFilterEnv         = "NOONE_PHP_MATRIX_FILTER"
)

const phpMatrixBusinessPage = `<?php
if (isset($_GET['noone_status']) && $_GET['noone_status'] === '404') {
    header('HTTP/1.1 404 Not Found', true, 404);
}
header('Content-Type: application/json; charset=UTF-8');
echo json_encode(array(
    'business_ok' => true,
    'php_version' => PHP_VERSION,
    'sapi' => php_sapi_name(),
));
`

var (
	php53PluginVariants = map[string]string{
		assets.PluginIDDiagSysInfo:  "php53-universal",
		assets.PluginIDFsManager:    "php53-universal",
		assets.PluginIDCmdExec:      "php53-universal",
		assets.PluginIDPortScan:     "php53-universal",
		assets.PluginIDProcNet:      "php53-universal",
		assets.PluginIDHttpRepeater: "php53-universal",
		assets.PluginIDHTTPDownload: "php53-universal",
		assets.PluginIDDBManager:    "php53-universal",
		assets.PluginIDDBInspector:  "php53-universal",
		assets.PluginIDArchivePack:  "php53-universal",
		assets.PluginIDRecon:        "php53-universal",
	}
	php80LinuxPluginVariants = map[string]string{
		assets.PluginIDDiagSysInfo:  "php53-universal",
		assets.PluginIDFsManager:    "php80-unix",
		assets.PluginIDCmdExec:      "php80-unix",
		assets.PluginIDPortScan:     "php53-universal",
		assets.PluginIDProcNet:      "php80-linux",
		assets.PluginIDHttpRepeater: "php53-universal",
		assets.PluginIDHTTPDownload: "php53-universal",
		assets.PluginIDDBManager:    "php53-universal",
		assets.PluginIDDBInspector:  "php53-universal",
		assets.PluginIDArchivePack:  "php53-universal",
		assets.PluginIDRecon:        "php53-universal",
	}
)

type phpMatrixTarget struct {
	version                string
	image                  string
	platform               string
	port                   string
	phpPrefix              string
	expectedSAPI           string
	expectedServerPrefix   string
	profiles               []phpMatrixProfile
	fullPlugins            bool
	expectedPluginVariants map[string]string
	expectBash             bool
	expectCacheMode        string
	portScanTargetPort     int
	httpRepeaterBaseURL    string
	procNameHints          []string
	requirePIDCorrelation  bool
}

type phpMatrixProfile struct {
	name string // "standalone" | "prepend"
}

type phpMatrixTargetRun struct {
	target   phpMatrixTarget
	profiles []phpMatrixProfile
}

type phpMatrixSuiteConfig struct {
	sitePrefix     string
	gateValue      string
	concurrencyEnv string
	targets        []phpMatrixTarget
	profiles       []phpMatrixProfile
	start          func(t *testing.T, ctx context.Context, target phpMatrixTarget) *phpMatrixContainer
}

type phpMatrixContainerSpec struct {
	webRoot          string
	prependMode      phpPrependStrategy
	prependGlobalDst string
	logCmd           string
	files            []testcontainers.ContainerFile
	extraOpts        []testcontainers.ContainerCustomizer
	afterStart       func(t *testing.T, ctx context.Context, ctr *phpMatrixContainer)
}

type phpPrependStrategy string

const (
	phpPrependHTAccess phpPrependStrategy = "htaccess"
	phpPrependUserINI  phpPrependStrategy = "user_ini"
	phpPrependGlobal   phpPrependStrategy = "global_placeholder"
)

type phpMatrixContainer struct {
	ctr              *testcontainers.DockerContainer
	fileCtr          *testcontainers.DockerContainer
	baseURL          string
	webRoot          string
	prependMode      phpPrependStrategy
	prependGlobalDst string
	logCmd           string
}

func (c *phpMatrixContainer) targetFileContainer() *testcontainers.DockerContainer {
	if c.fileCtr != nil {
		return c.fileCtr
	}
	return c.ctr
}

func (c *phpMatrixContainer) writeFile(t *testing.T, ctx context.Context, relPath, content string) string {
	t.Helper()
	remote := strings.TrimRight(c.webRoot, "/") + "/" + strings.TrimLeft(relPath, "/")
	if err := c.targetFileContainer().CopyToContainer(ctx, []byte(content), remote, 0o644); err != nil {
		t.Fatalf("copy %s to container: %v", remote, err)
	}
	return remote
}

func (c *phpMatrixContainer) removeFile(remote string) {
	ctx, cancel := context.WithTimeout(context.Background(), javaMatrixExecTimeout)
	defer cancel()
	_, _, _ = c.targetFileContainer().Exec(ctx, []string{"rm", "-f", remote})
}

func (c *phpMatrixContainer) diagnostics() string {
	var b strings.Builder
	if c.logCmd != "" {
		ctx, cancel := context.WithTimeout(context.Background(), javaMatrixExecTimeout)
		defer cancel()
		_, out, err := c.targetFileContainer().Exec(ctx, []string{"sh", "-c", c.logCmd}, tcexec.Multiplexed())
		if err == nil && out != nil {
			raw, _ := io.ReadAll(out)
			if s := strings.TrimSpace(string(raw)); s != "" {
				b.WriteString(s)
				b.WriteByte('\n')
			}
		}
	}
	if logs := readContainerLogs(c.ctr); logs != "" {
		b.WriteString(logs)
	}
	if c.fileCtr != nil && c.fileCtr != c.ctr {
		if logs := readContainerLogs(c.fileCtr); logs != "" {
			b.WriteString("\n--- php backend logs ---\n")
			b.WriteString(logs)
		}
	}
	return strings.TrimSpace(b.String())
}

func phpMatrixMatchesFilter(filter string, fields ...string) bool {
	if filter == "" {
		return true
	}
	for _, field := range fields {
		if field != "" && strings.Contains(field, filter) {
			return true
		}
	}
	return false
}

func buildPHPMatrixTargetRuns(targets []phpMatrixTarget, defaultProfiles []phpMatrixProfile, filter string) []phpMatrixTargetRun {
	runs := make([]phpMatrixTargetRun, 0, len(targets))
	for _, target := range targets {
		if !phpMatrixMatchesFilter(filter, target.version, target.image) {
			continue
		}
		profiles := target.profiles
		if len(profiles) == 0 {
			profiles = defaultProfiles
		}
		if len(profiles) == 0 {
			continue
		}
		runs = append(runs, phpMatrixTargetRun{
			target:   target,
			profiles: append([]phpMatrixProfile(nil), profiles...),
		})
	}
	return runs
}

func phpMatrixFilterMatchesAnySuite(filter string) bool {
	if filter == "" {
		return true
	}
	for _, targets := range [][]phpMatrixTarget{
		phpApacheTargets,
		phpFPMTargets,
		phpCLIServerTargets,
		frankenPHPTargets,
	} {
		if len(buildPHPMatrixTargetRuns(targets, phpDefaultProfiles, filter)) > 0 {
			return true
		}
	}
	return len(buildPHPRuntimeEdgeRuns(phpRuntimeEdgeScenarios, filter)) > 0
}

func handleEmptyPHPMatrixSelection(t *testing.T, suiteName, filter string) {
	t.Helper()
	if filter != "" && phpMatrixFilterMatchesAnySuite(filter) {
		t.Skipf("no %s targets match %s=%q (matched in other PHP suites)", suiteName, phpMatrixFilterEnv, filter)
	}
	t.Fatalf("no PHP matrix targets or runtime edge scenarios match %s=%q", phpMatrixFilterEnv, filter)
}

func phpMatrixTargetTimeout(profileCount int) time.Duration {
	if profileCount <= 1 {
		return phpMatrixTargetBaseTimeout
	}
	return phpMatrixTargetBaseTimeout + time.Duration(profileCount-1)*phpMatrixPerProfileBuffer
}

func phpMatrixGateValue(baseGate, tag string) string {
	return baseGate + "-" + tag
}

func phpMatrixScriptFilename(tag string) string {
	var b strings.Builder
	b.WriteString("noone-matrix-")
	for _, r := range strings.ToLower(strings.TrimSpace(tag)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	b.WriteString(".php")
	return b.String()
}

func phpMatrixTrafficProfile(id, gateValue string) *traffic.TrafficProfile {
	tp := traffic.TrafficProfile{
		ID:      id,
		Name:    "PHP Matrix " + gateValue,
		Builtin: false,
		Request: traffic.RequestSpec{
			Method:      http.MethodPost,
			ContentType: "application/octet-stream",
			Match: []traffic.MatchRule{
				{
					Location: "header",
					Name:     phpMatrixGateHeader,
					Op:       "exact",
					Value:    gateValue,
				},
			},
			Headers: map[string]string{
				phpMatrixGateHeader: gateValue,
			},
			Carrier:  traffic.CarrierSpec{Type: traffic.CarrierRawBody},
			Encoding: traffic.EncodingRaw,
		},
		Response: traffic.ResponseSpec{
			StatusCode:          http.StatusOK,
			ContentType:         "application/octet-stream",
			Carrier:             traffic.CarrierSpec{Type: traffic.CarrierRawBody},
			Encoding:            traffic.EncodingRaw,
			FallbackStatus:      phpMatrixFallbackStatus,
			FallbackContentType: "application/json; charset=UTF-8",
			FallbackBody:        phpMatrixFallbackBody,
		},
	}
	withHash, err := tp.WithHash()
	if err == nil {
		return &withHash
	}
	return &tp
}

func startPHPMatrixContainer(
	t *testing.T,
	ctx context.Context,
	target phpMatrixTarget,
	spec phpMatrixContainerSpec,
) *phpMatrixContainer {
	t.Helper()
	containerPort := target.port
	if containerPort == "" {
		containerPort = phpMatrixPort
	}
	businessPath := "/" + phpMatrixBusinessName
	opts := []testcontainers.ContainerCustomizer{
		testcontainers.WithExposedPorts(containerPort),
		testcontainers.WithFiles(spec.files...),
		testcontainers.WithWaitStrategy(
			wait.ForHTTP(businessPath).
				WithPort(containerPort).
				WithForcedIPv4LocalHost().
				WithStatusCodeMatcher(func(code int) bool { return code == http.StatusOK }).
				WithResponseMatcher(javaMatrixBusinessResponseOK).
				WithPollInterval(time.Second).
				WithStartupTimeout(phpMatrixStartWait),
		),
		testcontainers.WithLogger(tclog.TestLogger(t)),
	}
	if daemonHost, err := resolveDockerDaemonHost(ctx); err == nil && isLoopbackDockerHost(daemonHost) {
		opts = append(opts, testcontainers.WithHostConfigModifier(func(hc *container.HostConfig) {
			if hc.PortBindings == nil {
				hc.PortBindings = network.PortMap{}
			}
			hc.PortBindings[network.MustParsePort(containerPort)] = []network.PortBinding{
				{HostIP: netip.MustParseAddr("127.0.0.1")},
			}
		}))
	}
	if target.platform != "" {
		opts = append(opts, testcontainers.WithImagePlatform(target.platform))
	}
	opts = append(opts, spec.extraOpts...)

	ctr := runPHPContainerWithLayerRetry(t, ctx, target.image, opts)

	host, err := ctr.Host(ctx)
	if err != nil {
		t.Fatalf("resolve container host for %s: %v", target.image, err)
	}
	if host == "localhost" {
		host = "127.0.0.1"
	}
	mappedPort, err := ctr.MappedPort(ctx, containerPort)
	if err != nil {
		t.Fatalf("resolve mapped port for %s: %v", target.image, err)
	}
	mc := &phpMatrixContainer{
		ctr:              ctr,
		baseURL:          fmt.Sprintf("http://%s:%s", host, mappedPort.Port()),
		webRoot:          spec.webRoot,
		prependMode:      spec.prependMode,
		prependGlobalDst: spec.prependGlobalDst,
		logCmd:           spec.logCmd,
	}
	if spec.afterStart != nil {
		spec.afterStart(t, ctx, mc)
	}
	return mc
}

func runPHPContainerWithLayerRetry(
	t *testing.T,
	ctx context.Context,
	image string,
	opts []testcontainers.ContainerCustomizer,
) *testcontainers.DockerContainer {
	t.Helper()
	var ctr *testcontainers.DockerContainer
	var err error
	for attempt := range 2 {
		runOpts := opts
		if attempt > 0 {
			runOpts = append(append([]testcontainers.ContainerCustomizer(nil), opts...), testcontainers.WithAlwaysPull())
		}
		ctr, err = testcontainers.Run(ctx, image, runOpts...)
		if err == nil {
			testcontainers.CleanupContainer(t, ctr)
			return ctr
		}
		testcontainers.CleanupContainer(t, ctr)
		if !isTransientDockerLayerError(err) || attempt == 1 || ctx.Err() != nil {
			break
		}
		t.Logf("transient Docker layer error starting %s (attempt %d): %v; retrying with fresh pull", image, attempt+1, err)
		time.Sleep(2 * time.Second)
	}
	t.Fatalf("start %s: %v\n%s", image, err, readContainerLogs(ctr))
	return nil
}

func isTransientDockerLayerError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "failed to extract layer") ||
		strings.Contains(msg, "failed to get reader from content store")
}

func generatePHPMatrixScript(
	t *testing.T,
	ctx context.Context,
	svc *app.Service,
	siteID string,
	profile string,
) *scriptgen.GeneratedScript {
	t.Helper()
	gen, err := svc.GenerateScriptWithRequest(ctx, app.AdminActor(), siteID, app.GenerateScriptRequest{Profile: profile})
	if err != nil {
		t.Fatalf("GenerateScriptWithRequest(php, %s): %v", profile, err)
	}
	wantFilename := "noone.php"
	if profile == "prepend" {
		wantFilename = "noone-prepend.php"
	}
	if gen.Runtime != "php" || gen.Profile != profile || gen.Filename != wantFilename || strings.TrimSpace(gen.Content) == "" {
		t.Fatalf("unexpected generated PHP script: runtime=%s profile=%s filename=%q", gen.Runtime, gen.Profile, gen.Filename)
	}
	if gen.SHA256 == "" {
		t.Fatalf("generated PHP script missing SHA256")
	}
	return gen
}

func assertPHPMatrixFallback(t *testing.T, ctx context.Context, targetURL string, wantStatus int, wantBodySubstr string, ctr *phpMatrixContainer) {
	t.Helper()
	client := &http.Client{Timeout: javaMatrixExecTimeout}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, http.NoBody)
	if err != nil {
		t.Fatalf("build fallback request %s: %v", targetURL, err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET %s failed: %v\n%s", targetURL, err, ctr.diagnostics())
	}
	body, readErr := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if readErr != nil {
		t.Fatalf("read fallback body %s: %v", targetURL, readErr)
	}
	if resp.StatusCode != wantStatus || !strings.Contains(string(body), wantBodySubstr) {
		t.Fatalf("unmatched request to %s: status=%d body=%q, want status=%d containing %q\n%s",
			targetURL, resp.StatusCode, string(body), wantStatus, wantBodySubstr, ctr.diagnostics())
	}
}

func assertPHPMatrixDiagnostics(t *testing.T, snapshot *diag.SysInfoSnapshot, target phpMatrixTarget) {
	t.Helper()
	if snapshot.Runtime.Language != "php" {
		t.Fatalf("runtime.language = %q, want php", snapshot.Runtime.Language)
	}
	if !strings.HasPrefix(snapshot.Runtime.LanguageVersion, target.phpPrefix) {
		t.Fatalf("runtime.language_version = %q, want prefix %q", snapshot.Runtime.LanguageVersion, target.phpPrefix)
	}
	if target.expectedSAPI != "" && snapshot.Runtime.SAPIOrHost != target.expectedSAPI {
		t.Fatalf("runtime.sapi_or_host = %q, want %q", snapshot.Runtime.SAPIOrHost, target.expectedSAPI)
	}
	if snapshot.Runtime.Framework != "standalone" {
		t.Fatalf("runtime.framework = %q, want standalone", snapshot.Runtime.Framework)
	}
	if target.expectedServerPrefix != "" {
		if snapshot.Runtime.Container == nil || !strings.HasPrefix(*snapshot.Runtime.Container, target.expectedServerPrefix) {
			t.Fatalf("runtime.container = %v, want prefix %q", snapshot.Runtime.Container, target.expectedServerPrefix)
		}
	}
	if snapshot.Runtime.Details == nil || snapshot.Runtime.Details.PHP == nil {
		t.Fatalf("runtime.details.php missing in diagnostic snapshot")
	}
	phpDet := snapshot.Runtime.Details.PHP
	if target.expectedSAPI != "" && phpDet.SAPI != target.expectedSAPI {
		t.Fatalf("details.php.sapi = %q, want %q", phpDet.SAPI, target.expectedSAPI)
	}
	if phpDet.ZendVersion == nil || strings.TrimSpace(*phpDet.ZendVersion) == "" {
		t.Fatalf("details.php.zend_version is empty")
	}
	if !strings.EqualFold(snapshot.Host.OSFamily, "linux") {
		t.Fatalf("host.os_family = %q, want linux", snapshot.Host.OSFamily)
	}
	if snapshot.Process == nil || snapshot.Process.PID == nil || *snapshot.Process.PID <= 0 {
		t.Fatalf("process.pid missing or invalid: %+v", snapshot.Process)
	}
	if snapshot.Memory == nil || snapshot.Memory.Model != diag.MemoryModelRequestScoped {
		t.Fatalf("memory = %+v, want model=%s", snapshot.Memory, diag.MemoryModelRequestScoped)
	}
	if snapshot.Filesystem == nil || snapshot.Filesystem.TempDir == nil || strings.TrimSpace(*snapshot.Filesystem.TempDir) == "" {
		t.Fatalf("filesystem.temp_dir is empty: %+v", snapshot.Filesystem)
	}
	if snapshot.Extensions == nil || snapshot.Extensions.LoadedCount == 0 {
		t.Fatalf("extensions.loaded_count is zero: %+v", snapshot.Extensions)
	}
}

func runPHPContainerMatrix(t *testing.T, cfg phpMatrixSuiteConfig) {
	t.Helper()
	filter := strings.TrimSpace(os.Getenv(phpMatrixFilterEnv))
	runs := buildPHPMatrixTargetRuns(cfg.targets, cfg.profiles, filter)
	if len(runs) == 0 {
		handleEmptyPHPMatrixSelection(t, cfg.sitePrefix, filter)
		return
	}
	javaMatrixRequireDocker(t)
	var maxTargetTimeout time.Duration
	for _, run := range runs {
		budgetCount := len(run.profiles)
		if run.target.fullPlugins {
			budgetCount++
		}
		maxTargetTimeout = max(maxTargetTimeout, phpMatrixTargetTimeout(budgetCount))
	}
	requireContainerMatrixTimeoutBudget(t, maxTargetTimeout)
	concurrency := javaMatrixConcurrency(t, cfg.concurrencyEnv)
	sem := make(chan struct{}, concurrency)

	for _, run := range runs {
		t.Run(run.target.version, func(t *testing.T) {
			if concurrency > 1 {
				t.Parallel()
			}
			sem <- struct{}{}
			// Register before starting the container so LIFO cleanup releases the slot after termination.
			t.Cleanup(func() { <-sem })

			budgetCount := len(run.profiles)
			if run.target.fullPlugins {
				budgetCount++
			}
			ctx, cancel := context.WithTimeout(context.Background(), phpMatrixTargetTimeout(budgetCount))
			defer cancel()

			ctr := cfg.start(t, ctx, run.target)
			for _, prof := range run.profiles {
				t.Run(prof.name, func(t *testing.T) {
					runPHPMatrixProfileCase(t, ctx, cfg, ctr, run.target, prof)
				})
			}
			if run.target.fullPlugins {
				t.Run("plugins", func(t *testing.T) {
					runPHPMatrixFullPluginsSuite(t, ctx, cfg, ctr, run.target)
				})
			}
		})
	}
}

func runPHPMatrixProfileCase(
	t *testing.T,
	ctx context.Context,
	cfg phpMatrixSuiteConfig,
	ctr *phpMatrixContainer,
	target phpMatrixTarget,
	prof phpMatrixProfile,
) {
	t.Helper()
	env := newTestEnv(t)
	gateValue := phpMatrixGateValue(cfg.gateValue, prof.name)
	tp := phpMatrixTrafficProfile("php-matrix-"+prof.name, gateValue)

	site, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
		Name:           cfg.sitePrefix + " " + target.version + " " + prof.name,
		Runtime:        "php",
		TrafficProfile: tp,
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	gen := generatePHPMatrixScript(t, ctx, env.svc, site.ID, prof.name)

	var endpoint string
	switch prof.name {
	case "standalone":
		scriptName := phpMatrixScriptFilename(prof.name)
		remote := ctr.writeFile(t, ctx, scriptName, gen.Content)
		defer ctr.removeFile(remote)
		endpoint = ctr.baseURL + "/" + scriptName
		assertPHPMatrixFallback(t, ctx, endpoint, phpMatrixFallbackStatus, phpMatrixFallbackBody, ctr)
	case "prepend":
		endpoint = deployPHPPrependScript(t, ctx, ctr, gen.Content)
		assertPHPMatrixFallback(t, ctx, endpoint, http.StatusOK, `"business_ok":true`, ctr)
	default:
		t.Fatalf("unsupported PHP matrix profile %q", prof.name)
	}

	if _, err := env.svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &endpoint}); err != nil {
		t.Fatalf("UpdateSite endpoint: %v", err)
	}
	result, err := env.svc.ConnectSite(ctx, app.AdminActor(), site.ID)
	if err != nil {
		t.Fatalf("ConnectSite %s: %v\n%s", endpoint, err, ctr.diagnostics())
	}
	wantPrefix := "php " + target.phpPrefix
	if !strings.HasPrefix(result.RuntimeReported, wantPrefix) {
		t.Fatalf("ping runtime = %q, want prefix %q", result.RuntimeReported, wantPrefix)
	}
	if !result.AutoCollected || result.InitialSnapshot == nil {
		t.Fatalf("first connection did not auto-collect diagnostics: auto_collected=%v error=%q %s\n%s",
			result.AutoCollected, result.AutoCollectErr, diagnosticRunDetail(t, ctx, env, site.ID), ctr.diagnostics())
	}
	var snapshot diag.SysInfoSnapshot
	if err := json.Unmarshal([]byte(result.InitialSnapshot.BodyJSON), &snapshot); err != nil {
		t.Fatalf("decode snapshot body: %v", err)
	}
	assertPHPMatrixDiagnostics(t, &snapshot, target)

	stored, err := env.svc.GetSnapshot(ctx, site.ID, result.InitialSnapshot.RunID)
	if err != nil {
		t.Fatalf("GetSnapshot: %v", err)
	}
	if stored.Runtime != "php" || stored.SummaryText == "" {
		t.Fatalf("persisted snapshot runtime=%q summary=%q", stored.Runtime, stored.SummaryText)
	}
	if prof.name == "prepend" {
		// Unmatched business request must still pass through cleanly after NNEP/3.0 staging and diagnostics.
		assertPHPMatrixFallback(t, ctx, endpoint, http.StatusOK, `"business_ok":true`, ctr)
	}
}

func deployPHPPrependScript(t *testing.T, ctx context.Context, ctr *phpMatrixContainer, content string) string {
	t.Helper()
	switch ctr.prependMode {
	case phpPrependHTAccess:
		scriptRel := phpMatrixPrependSubdir + "/" + phpMatrixPrependScriptName
		remoteScript := ctr.writeFile(t, ctx, scriptRel, content)
		htaccess := fmt.Sprintf("php_value auto_prepend_file %q\n", remoteScript)
		remoteHT := ctr.writeFile(t, ctx, phpMatrixPrependSubdir+"/.htaccess", htaccess)
		t.Cleanup(func() {
			ctr.removeFile(remoteHT)
			ctr.removeFile(remoteScript)
		})
		return ctr.baseURL + "/" + phpMatrixPrependSubdir + "/" + phpMatrixBusinessName
	case phpPrependUserINI:
		scriptRel := phpMatrixPrependSubdir + "/" + phpMatrixPrependScriptName
		remoteScript := ctr.writeFile(t, ctx, scriptRel, content)
		userINI := fmt.Sprintf("auto_prepend_file = %s\n", remoteScript)
		remoteINI := ctr.writeFile(t, ctx, phpMatrixPrependSubdir+"/.user.ini", userINI)
		t.Cleanup(func() {
			ctr.removeFile(remoteINI)
			ctr.removeFile(remoteScript)
		})
		return ctr.baseURL + "/" + phpMatrixPrependSubdir + "/" + phpMatrixBusinessName
	case phpPrependGlobal:
		if ctr.prependGlobalDst == "" {
			t.Fatalf("phpPrependGlobal requires prependGlobalDst")
		}
		if err := ctr.targetFileContainer().CopyToContainer(ctx, []byte(content), ctr.prependGlobalDst, 0o644); err != nil {
			t.Fatalf("write global prepend script %s: %v", ctr.prependGlobalDst, err)
		}
		t.Cleanup(func() {
			cleanCtx, cancel := context.WithTimeout(context.Background(), javaMatrixExecTimeout)
			defer cancel()
			_ = ctr.targetFileContainer().CopyToContainer(cleanCtx, []byte("<?php\n"), ctr.prependGlobalDst, 0o644)
		})
		return ctr.baseURL + "/" + phpMatrixBusinessName
	default:
		t.Fatalf("unsupported php prepend strategy %q", ctr.prependMode)
		return ""
	}
}

func TestPHPMatrixTargetGroupingAndIsolation(t *testing.T) {
	defaultProfiles := []phpMatrixProfile{{name: "standalone"}, {name: "prepend"}}
	runs := buildPHPMatrixTargetRuns(
		[]phpMatrixTarget{
			{version: "7.4", image: "php:7.4-apache"},
			{version: "8.4", image: "php:8.4-apache", profiles: []phpMatrixProfile{{name: "standalone"}}},
		},
		defaultProfiles,
		"",
	)
	if len(runs) != 2 {
		t.Fatalf("len(runs) = %d, want 2", len(runs))
	}
	if len(runs[0].profiles) != 2 || len(runs[1].profiles) != 1 {
		t.Fatalf("unexpected profile counts: %+v", runs)
	}
	filtered := buildPHPMatrixTargetRuns(phpApacheTargets, defaultProfiles, "8.4")
	if len(filtered) != 1 || filtered[0].target.version != "8.4" {
		t.Fatalf("expected filter '8.4' to match only 8.4, got %+v", filtered)
	}

	seenGates := make(map[string]struct{})
	seenFiles := make(map[string]struct{})
	for _, tag := range []string{"standalone", "prepend", "plugins"} {
		gate := phpMatrixGateValue("php-apache-gate", tag)
		if _, dup := seenGates[gate]; dup {
			t.Fatalf("duplicate gate value %q", gate)
		}
		seenGates[gate] = struct{}{}

		file := phpMatrixScriptFilename(tag)
		if !strings.HasPrefix(file, "noone-matrix-") || !strings.HasSuffix(file, ".php") {
			t.Fatalf("unexpected script filename %q for tag %q", file, tag)
		}
		if _, dup := seenFiles[file]; dup {
			t.Fatalf("duplicate script filename %q", file)
		}
		seenFiles[file] = struct{}{}
	}
	if got := phpMatrixTargetTimeout(3); got != phpMatrixTargetBaseTimeout+2*phpMatrixPerProfileBuffer {
		t.Fatalf("phpMatrixTargetTimeout(3) = %v, want %v", got, phpMatrixTargetBaseTimeout+2*phpMatrixPerProfileBuffer)
	}

	fullPluginTargets := make(map[string]map[string]string)
	for _, target := range phpApacheTargets {
		if target.fullPlugins {
			fullPluginTargets[target.version] = target.expectedPluginVariants
		}
	}
	for _, wantVer := range []string{"5.3", "7.4", "8.0", "8.4"} {
		variants, ok := fullPluginTargets[wantVer]
		if !ok {
			t.Fatalf("PHP Apache %s missing from fullPlugins targets: %v", wantVer, fullPluginTargets)
		}
		assertFullPluginVariantsCoverRuntime(t, "php", "PHP Apache", wantVer, variants)
	}
	if fullPluginTargets["5.3"][assets.PluginIDCmdExec] != "php53-universal" {
		t.Fatalf("PHP 5.3 cmd.exec variant = %q, want php53-universal", fullPluginTargets["5.3"][assets.PluginIDCmdExec])
	}
	if fullPluginTargets["8.0"][assets.PluginIDCmdExec] != "php80-unix" {
		t.Fatalf("PHP 8.0 cmd.exec variant = %q, want php80-unix", fullPluginTargets["8.0"][assets.PluginIDCmdExec])
	}
	if fullPluginTargets["8.4"][assets.PluginIDProcNet] != "php80-linux" {
		t.Fatalf("PHP 8.4 sys.proc_net variant = %q, want php80-linux", fullPluginTargets["8.4"][assets.PluginIDProcNet])
	}

	t.Run("filter_unification", func(t *testing.T) {
		tests := []struct {
			name         string
			filter       string
			wantApache   int
			wantFPM      int
			wantCLI      int
			wantFranken  int
			wantEdgeCase []string
			wantAnyMatch bool
		}{
			{
				name:        "empty_filter_selects_all_suites",
				filter:      "",
				wantApache:  len(phpApacheTargets),
				wantFPM:     len(phpFPMTargets),
				wantCLI:     len(phpCLIServerTargets),
				wantFranken: len(frankenPHPTargets),
				wantEdgeCase: []string{
					"traffic_profiles_matrix",
					"disable_functions_fallback/fallback_exec_and_fsockopen",
					"disable_functions_fallback/all_exec_disabled",
					"inline_stateless_bootstrap",
					"apcu_shared_cache",
				},
				wantAnyMatch: true,
			},
			{
				name:         "legacy_version_5_3_only_matches_apache",
				filter:       "5.3",
				wantApache:   1,
				wantFPM:      0,
				wantCLI:      0,
				wantFranken:  0,
				wantEdgeCase: nil,
				wantAnyMatch: true,
			},
			{
				name:         "version_7_4_skips_frankenphp_and_edge_scenarios",
				filter:       "7.4",
				wantApache:   1,
				wantFPM:      1,
				wantCLI:      1,
				wantFranken:  0,
				wantEdgeCase: nil,
				wantAnyMatch: true,
			},
			{
				name:         "version_8_3_matches_apache_frankenphp_and_apcu_edge",
				filter:       "8.3",
				wantApache:   1,
				wantFPM:      0,
				wantCLI:      0,
				wantFranken:  1,
				wantEdgeCase: []string{"apcu_shared_cache"},
				wantAnyMatch: true,
			},
			{
				name:        "version_8_4_matches_all_sapis_and_8_4_edges",
				filter:      "8.4",
				wantApache:  1,
				wantFPM:     1,
				wantCLI:     1,
				wantFranken: 1,
				wantEdgeCase: []string{
					"traffic_profiles_matrix",
					"disable_functions_fallback/fallback_exec_and_fsockopen",
					"disable_functions_fallback/all_exec_disabled",
					"inline_stateless_bootstrap",
				},
				wantAnyMatch: true,
			},
			{
				name:         "specific_sapi_target_only_matches_fpm",
				filter:       "8.4-fpm",
				wantApache:   0,
				wantFPM:      1,
				wantCLI:      0,
				wantFranken:  0,
				wantEdgeCase: nil,
				wantAnyMatch: true,
			},
			{
				name:         "edge_scenario_name_selects_only_apcu",
				filter:       "apcu_shared_cache",
				wantApache:   0,
				wantFPM:      0,
				wantCLI:      0,
				wantFranken:  0,
				wantEdgeCase: []string{"apcu_shared_cache"},
				wantAnyMatch: true,
			},
			{
				name:         "nested_edge_case_name_selects_single_container",
				filter:       "all_exec_disabled",
				wantApache:   0,
				wantFPM:      0,
				wantCLI:      0,
				wantFranken:  0,
				wantEdgeCase: []string{"disable_functions_fallback/all_exec_disabled"},
				wantAnyMatch: true,
			},
			{
				name:        "edge_group_name_selects_both_disable_functions_cases",
				filter:      "disable_functions_fallback",
				wantApache:  0,
				wantFPM:     0,
				wantCLI:     0,
				wantFranken: 0,
				wantEdgeCase: []string{
					"disable_functions_fallback/fallback_exec_and_fsockopen",
					"disable_functions_fallback/all_exec_disabled",
				},
				wantAnyMatch: true,
			},
			{
				name:         "unknown_filter_matches_no_suite",
				filter:       "nonexistent-9.9",
				wantApache:   0,
				wantFPM:      0,
				wantCLI:      0,
				wantFranken:  0,
				wantEdgeCase: nil,
				wantAnyMatch: false,
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				if got := len(buildPHPMatrixTargetRuns(phpApacheTargets, phpDefaultProfiles, tc.filter)); got != tc.wantApache {
					t.Fatalf("apache matches for %q = %d, want %d", tc.filter, got, tc.wantApache)
				}
				if got := len(buildPHPMatrixTargetRuns(phpFPMTargets, phpDefaultProfiles, tc.filter)); got != tc.wantFPM {
					t.Fatalf("fpm matches for %q = %d, want %d", tc.filter, got, tc.wantFPM)
				}
				if got := len(buildPHPMatrixTargetRuns(phpCLIServerTargets, phpDefaultProfiles, tc.filter)); got != tc.wantCLI {
					t.Fatalf("cli-server matches for %q = %d, want %d", tc.filter, got, tc.wantCLI)
				}
				if got := len(buildPHPMatrixTargetRuns(frankenPHPTargets, phpDefaultProfiles, tc.filter)); got != tc.wantFranken {
					t.Fatalf("frankenphp matches for %q = %d, want %d", tc.filter, got, tc.wantFranken)
				}

				edgeRuns := buildPHPRuntimeEdgeRuns(phpRuntimeEdgeScenarios, tc.filter)
				var gotCases []string
				for _, scenario := range edgeRuns {
					for _, c := range scenario.cases {
						gotCases = append(gotCases, phpRuntimeEdgeCasePath(scenario.name, c.name))
					}
				}
				if len(gotCases) != len(tc.wantEdgeCase) {
					t.Fatalf("edge matches for %q = %v, want %v", tc.filter, gotCases, tc.wantEdgeCase)
				}
				for i := range gotCases {
					if gotCases[i] != tc.wantEdgeCase[i] {
						t.Fatalf("edge match[%d] for %q = %q, want %q", i, tc.filter, gotCases[i], tc.wantEdgeCase[i])
					}
				}
				if got := phpMatrixFilterMatchesAnySuite(tc.filter); got != tc.wantAnyMatch {
					t.Fatalf("phpMatrixFilterMatchesAnySuite(%q) = %v, want %v", tc.filter, got, tc.wantAnyMatch)
				}
			})
		}
	})
}
