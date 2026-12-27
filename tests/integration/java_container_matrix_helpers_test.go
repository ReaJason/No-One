package integration_test

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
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
	"noone/internal/comm/handshake"
	"noone/internal/comm/traffic"
	"noone/internal/diag"
	"noone/internal/javacontainer"
	"noone/internal/javagen"
	"noone/internal/scriptgen"
)

const (
	javaMatrixGateHeader         = "X-NoOne-Gate"
	javaMatrixInjectName         = "noone-matrix.jsp"
	javaMatrixBusinessName       = "noone-business.jsp"
	javaMatrixServletPath        = "/noone"
	javaMatrixRawWSPath          = "/ws"
	javaMatrixRawWSProfileID     = "nnep-ws-channel-v1"
	javaMatrixRawWSGateHeader    = "X-WS-Channel"
	javaMatrixRawWSGateValue     = "live"
	javaMatrixPort               = "8080/tcp"
	javaMatrixStartWait          = 240 * time.Second
	javaMatrixPollInterval       = time.Second
	javaMatrixJSPWait            = 180 * time.Second
	javaMatrixExecTimeout        = 15 * time.Second
	javaMatrixTargetBaseTimeout  = 8 * time.Minute
	javaMatrixPerComponentBuffer = 3 * time.Minute
	javaMatrixDefaultConcurrency = 2
	testcontainersEnvFileEnv     = "NOONE_TESTCONTAINERS_ENV_FILE"
	testcontainersDockerHostEnv  = "NOONE_TESTCONTAINERS_DOCKER_HOST"
	requireRemoteDockerEnv       = "NOONE_REQUIRE_REMOTE_DOCKER"
	containerMatrixEnv           = "NOONE_CONTAINER_MATRIX"
	labLockHeldEnv               = "NOONE_LAB_LOCK_HELD"
)

var integrationTestProcessStartedAt = time.Now()

const javaMatrixBusinessPage = `<%@ page contentType="application/json; charset=UTF-8" %><%
out.print("{\"business_ok\":true,\"server\":\"" + application.getServerInfo() + "\"}");
%>`

type javaMatrixTarget struct {
	version                string
	image                  string
	platform               string
	port                   string
	container              string
	framework              string
	components             []javaMatrixComponent
	targetJDK              int
	jakarta                bool
	javaPrefix             string
	classMajor             int
	servletAPI             string
	serverVersion          string
	fullPlugins            bool
	expectedPluginVariants map[string]string
}

type javaMatrixComponent struct {
	name       string
	standalone bool
	rawWS      bool
}

type javaMatrixCase struct {
	target    javaMatrixTarget
	component javaMatrixComponent
}

type javaMatrixTargetRun struct {
	target     javaMatrixTarget
	components []javaMatrixComponent
}

type javaMatrixSuiteConfig struct {
	sitePrefix        string
	container         string
	gateValue         string
	concurrencyEnv    string
	expectedContainer string
	targets           []javaMatrixTarget
	components        []javaMatrixComponent
	start             func(t *testing.T, ctx context.Context, target javaMatrixTarget) *javaMatrixContainer
}

type javaMatrixContainerSpec struct {
	contextPath  string
	deployDir    string
	injectSubdir string
	removeUser   string
	logCmd       string
	files        []testcontainers.ContainerFile
	extraOpts    []testcontainers.ContainerCustomizer
	afterStart   func(t *testing.T, ctx context.Context, ctr *javaMatrixContainer)
	prepare      func(t *testing.T, ctx context.Context, ctr *testcontainers.DockerContainer)
}

type javaMatrixContainer struct {
	ctr          *testcontainers.DockerContainer
	baseURL      string
	contextPath  string
	deployDir    string
	injectSubdir string
	removeUser   string
	logCmd       string
}

func buildJavaMatrixWAR(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create WAR entry %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("write WAR entry %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close WAR: %v", err)
	}
	return buf.Bytes()
}

func javaMatrixEffectiveContainer(cfg javaMatrixSuiteConfig, target javaMatrixTarget) string {
	if target.container != "" {
		return target.container
	}
	return cfg.container
}

func javaMatrixTargetHTTPPort(target javaMatrixTarget) int {
	raw := strings.TrimSpace(target.port)
	if raw == "" {
		return 8080
	}
	numStr, _, _ := strings.Cut(raw, "/")
	port, err := strconv.Atoi(strings.TrimSpace(numStr))
	if err != nil || port <= 0 {
		return 8080
	}
	return port
}

func expectedJavaContainerVariant(containerName string) string {
	switch containerName {
	case "tomcat":
		return "java5-tomcat"
	case "glassfish":
		return "java5-glassfish"
	case "inforsuite":
		return "java5-inforsuite"
	case "tongweb":
		return "java5-tongweb"
	case "bes":
		return "java5-bes"
	case "jetty":
		return "java5-jetty"
	case "jetty5":
		return "java5-jetty5"
	case "undertow":
		return "java5-undertow"
	case "weblogic":
		return "java5-weblogic"
	case "websphere":
		return "java5-websphere"
	case "resin":
		return "java5-resin"
	case "resin2":
		return "java5-resin2"
	case "apusic":
		return "java5-apusic"
	case "spring_mvc":
		return "java5-spring-mvc"
	case "spring_webflux":
		return "java5-spring-webflux"
	case "netty", "xxljob":
		return "java5-netty"
	default:
		return "java5-universal"
	}
}

func expectedJavaContainerSnapshotType(containerName string) string {
	switch containerName {
	case "jetty5":
		return "jetty"
	case "resin2":
		return "resin"
	case "xxljob":
		return "netty"
	default:
		return containerName
	}
}

func expectedJavaMatrixComponentType(componentName string) string {
	switch componentName {
	case "raw_websocket", "jakarta_raw_websocket":
		return "websocket"
	default:
		return strings.TrimPrefix(componentName, "jakarta_")
	}
}

func assertJavaMatrixComponentCollected(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	siteID string,
	cfg javaMatrixSuiteConfig,
	ctr *javaMatrixContainer,
	tc javaMatrixCase,
) {
	t.Helper()
	actor := app.AdminActor()
	effectiveContainer := javaMatrixEffectiveContainer(cfg, tc.target)
	wantVariant := expectedJavaContainerVariant(effectiveContainer)
	pluginsResp, err := env.svc.ListSitePlugins(ctx, actor, siteID)
	if err != nil {
		t.Fatalf("ListSitePlugins(%s %s %s): %v", effectiveContainer, tc.target.version, tc.component.name, err)
	}
	foundJavaContainer := false
	for _, b := range pluginsResp.Builtins {
		if javacontainer.IsInternalPluginID(b.PluginID) {
			t.Fatalf("ListSitePlugins leaked internal java.container layer ID %q", b.PluginID)
		}
		if b.PluginID == assets.PluginIDJavaContainer {
			foundJavaContainer = true
			if b.Variant != wantVariant {
				t.Fatalf("ListSitePlugins java.container variant = %q, want %q (container=%s)", b.Variant, wantVariant, effectiveContainer)
			}
		}
	}
	if !foundJavaContainer {
		t.Fatalf("java.container missing from ListSitePlugins on %s %s", effectiveContainer, tc.target.version)
	}

	snap, err := env.svc.InspectJavaContainer(ctx, actor, siteID, javacontainer.InspectRequest{})
	if err != nil {
		t.Fatalf("InspectJavaContainer(%s %s %s): %v\n%s", effectiveContainer, tc.target.version, tc.component.name, err, ctr.diagnostics())
	}
	wantSnapType := expectedJavaContainerSnapshotType(effectiveContainer)
	if snap.ContainerType != wantSnapType {
		t.Fatalf("InspectJavaContainer ContainerType = %q, want %q", snap.ContainerType, wantSnapType)
	}
	if len(snap.Contexts) == 0 {
		t.Fatalf("InspectJavaContainer returned 0 contexts on %s %s: %+v", effectiveContainer, tc.target.version, snap)
	}

	wantCompType := expectedJavaMatrixComponentType(tc.component.name)
	var activeMatch *javacontainer.ComponentEntry
	for i := range snap.Components {
		comp := &snap.Components[i]
		if comp.Type == wantCompType && comp.ActiveEndpoint {
			activeMatch = comp
			break
		}
	}
	if activeMatch == nil {
		t.Fatalf("expected active injected %q component (active_endpoint=true) on %s %s, got components=%+v",
			wantCompType, effectiveContainer, tc.target.version, snap.Components)
	}
	if !activeMatch.Suspicious {
		t.Fatalf("expected memory-injected %q component %+v to carry suspicious indicators on %s %s",
			wantCompType, *activeMatch, effectiveContainer, tc.target.version)
	}

	_, err = env.svc.RemoveJavaComponent(ctx, actor, siteID, javacontainer.RemoveRequest{
		Type:        activeMatch.Type,
		ContextPath: activeMatch.ContextPath,
		Scope:       activeMatch.Scope,
		Name:        activeMatch.Name,
		ClassName:   activeMatch.ClassName,
	})
	var jce *javacontainer.Error
	if !errors.As(err, &jce) || jce.Code != "cannot_remove_active_endpoint" {
		t.Fatalf("expected cannot_remove_active_endpoint removing active %s %s on %s %s, got %v",
			activeMatch.Type, activeMatch.Name, effectiveContainer, tc.target.version, err)
	}
}

func buildJavaMatrixTargetRuns(targets []javaMatrixTarget, defaultComponents []javaMatrixComponent) []javaMatrixTargetRun {
	runs := make([]javaMatrixTargetRun, 0, len(targets))
	for _, target := range targets {
		if target.framework == "" {
			target.framework = "servlet"
		}
		components := target.components
		if len(components) == 0 {
			components = defaultComponents
		}
		if len(components) == 0 {
			continue
		}
		runs = append(runs, javaMatrixTargetRun{
			target:     target,
			components: append([]javaMatrixComponent(nil), components...),
		})
	}
	return runs
}

func javaMatrixTargetTimeout(componentCount int) time.Duration {
	if componentCount <= 1 {
		return javaMatrixTargetBaseTimeout
	}
	return javaMatrixTargetBaseTimeout + time.Duration(componentCount-1)*javaMatrixPerComponentBuffer
}

func javaMatrixGateValue(baseGate, componentName string) string {
	return baseGate + "-" + componentName
}

func javaMatrixInjectFilename(componentName string) string {
	var b strings.Builder
	b.WriteString("noone-matrix-")
	for _, r := range strings.ToLower(strings.TrimSpace(componentName)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	b.WriteString(".jsp")
	return b.String()
}

func isLoopbackDockerHost(host string) bool {
	h := strings.TrimSpace(strings.ToLower(host))
	return h == "" || h == "localhost" || h == "127.0.0.1" || h == "::1"
}

func isRemoteDockerHostURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "tcp", "http", "https":
		return !isLoopbackDockerHost(u.Hostname())
	default:
		return false
	}
}

func testcontainersEnvFilePath() string {
	if explicit := strings.TrimSpace(os.Getenv(testcontainersEnvFileEnv)); explicit != "" {
		return explicit
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "noone", "testcontainers.env")
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	return filepath.Join(home, ".config", "noone", "testcontainers.env")
}

func parseEnvFile(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	values := make(map[string]string)
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		}
		if key != "" {
			values[key] = val
		}
	}
	return values, sc.Err()
}

func applyLocalTestcontainersEnv(t *testing.T) {
	t.Helper()
	// Avoid t.Setenv on the parent test because Go forbids child t.Parallel() after t.Setenv.
	setIfUnset := func(key, val string) {
		val = strings.TrimSpace(val)
		if val == "" || strings.TrimSpace(os.Getenv(key)) != "" {
			return
		}
		if err := os.Setenv(key, val); err != nil { //nolint:usetesting // parent test spawns t.Parallel() subtests, which Go forbids after t.Setenv
			t.Fatalf("set %s: %v", key, err)
		}
		t.Cleanup(func() { _ = os.Unsetenv(key) })
	}

	setIfUnset("DOCKER_HOST", os.Getenv(testcontainersDockerHostEnv))

	envPath := testcontainersEnvFilePath()
	if envPath == "" {
		return
	}
	values, err := parseEnvFile(envPath)
	if err != nil {
		if os.IsNotExist(err) {
			return
		}
		t.Fatalf("read %s: %v", envPath, err)
	}
	for k, v := range values {
		if k == "DOCKER_HOST" || k == requireRemoteDockerEnv || strings.HasPrefix(k, "TESTCONTAINERS_") {
			setIfUnset(k, v)
		}
	}
}

func resolveDockerDaemonHost(ctx context.Context) (host string, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("docker provider panic: %v", r)
		}
	}()
	provider, err := testcontainers.NewDockerProvider()
	if err != nil {
		return "", err
	}
	defer func() { _ = provider.Close() }()
	healthCtx, cancel := context.WithTimeout(ctx, javaMatrixExecTimeout)
	defer cancel()
	if err := provider.Health(healthCtx); err != nil {
		return "", err
	}
	return provider.DaemonHost(healthCtx)
}

func containerMatrixEnabled() bool {
	v := strings.TrimSpace(os.Getenv(containerMatrixEnv))
	return v == "1" || strings.EqualFold(v, "true")
}

func labLockHeld() bool {
	v := strings.TrimSpace(os.Getenv(labLockHeldEnv))
	return v == "1" || strings.EqualFold(v, "true")
}

func checkContainerMatrixGate() (skipReason string, err error) {
	if !containerMatrixEnabled() {
		return fmt.Sprintf(
			"standalone Testcontainers matrix disabled by default (set %s=1 or use just test-matrix-*)",
			containerMatrixEnv,
		), nil
	}
	if labLockHeld() {
		return "", fmt.Errorf(
			"standalone Testcontainers matrix must not run while holding the shared lab lock (%s=1); run without scripts/with_lab_lock.py or use just test-matrix-*",
			labLockHeldEnv,
		)
	}
	return "", nil
}

func validateContainerMatrixTimeoutBudget(startedAt, deadline time.Time, hasDeadline bool, minSingleTarget time.Duration) error {
	if !hasDeadline || minSingleTarget <= 0 {
		return nil
	}
	configured := deadline.Sub(startedAt)
	const startupSlack = 5 * time.Second
	if configured+startupSlack < minSingleTarget {
		return fmt.Errorf(
			"go test package timeout (%s) is shorter than single-target budget (%s); pass -timeout >= %s (or -timeout 0) or run via just test-matrix-*",
			configured.Round(time.Second),
			minSingleTarget,
			minSingleTarget,
		)
	}
	return nil
}

func requireContainerMatrixTimeoutBudget(t *testing.T, minSingleTarget time.Duration) {
	t.Helper()
	deadline, ok := t.Deadline()
	if err := validateContainerMatrixTimeoutBudget(integrationTestProcessStartedAt, deadline, ok, minSingleTarget); err != nil {
		t.Fatal(err)
	}
}

func javaMatrixRequireDocker(t *testing.T) {
	t.Helper()
	skipReason, gateErr := checkContainerMatrixGate()
	if gateErr != nil {
		t.Fatal(gateErr)
	}
	if skipReason != "" {
		t.Skip(skipReason)
	}
	applyLocalTestcontainersEnv(t)

	configuredHost := strings.TrimSpace(os.Getenv("DOCKER_HOST"))
	wantRemote := isRemoteDockerHostURL(configuredHost) || func() bool {
		v := strings.TrimSpace(os.Getenv(requireRemoteDockerEnv))
		return v == "1" || strings.EqualFold(v, "true")
	}()

	daemonHost, err := resolveDockerDaemonHost(context.Background())
	if err != nil {
		t.Fatalf("docker daemon unreachable while %s=1: %v", containerMatrixEnv, err)
	}
	if wantRemote && isLoopbackDockerHost(daemonHost) {
		t.Fatalf("remote Docker host required (DOCKER_HOST=%q), refusing fallback to local host %q", configuredHost, daemonHost)
	}
}

func javaMatrixRequireJavaGen(t *testing.T) {
	t.Helper()
	dir := locateJavaGenDir(t)
	// Avoid t.Setenv on the parent test because Go forbids child t.Parallel() after t.Setenv.
	if strings.TrimSpace(os.Getenv("NOONE_JAVAGEN_DIR")) == "" {
		if err := os.Setenv("NOONE_JAVAGEN_DIR", dir); err != nil { //nolint:usetesting // parent test spawns t.Parallel() subtests, which Go forbids after t.Setenv
			t.Fatalf("set NOONE_JAVAGEN_DIR: %v", err)
		}
		t.Cleanup(func() { _ = os.Unsetenv("NOONE_JAVAGEN_DIR") })
	}
	status := javagen.DefaultRunner().Status()
	if !status.Available {
		if requireLabMode() || containerMatrixEnabled() {
			t.Fatalf("javagen runtime unavailable at %s: %s", dir, status.Reason)
		}
		t.Skipf("javagen runtime unavailable at %s: %s", dir, status.Reason)
	}
}

func locateJavaGenDir(t *testing.T) string {
	t.Helper()
	if env := strings.TrimSpace(os.Getenv("NOONE_JAVAGEN_DIR")); env != "" {
		if _, err := os.Stat(filepath.Join(env, "javagen-cli.jar")); err == nil {
			return env
		}
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	for dir := wd; ; {
		candidate := filepath.Join(dir, "build", "javagen")
		if _, err := os.Stat(filepath.Join(candidate, "javagen-cli.jar")); err == nil {
			return candidate
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			if requireLabMode() || containerMatrixEnabled() {
				t.Fatal("build/javagen/javagen-cli.jar not staged; run ./scripts/build-javagen.sh && ./scripts/build-jre.sh")
			}
			t.Skip("build/javagen/javagen-cli.jar not staged; run ./scripts/build-javagen.sh && ./scripts/build-jre.sh")
		}
		dir = parent
	}
}

func javaMatrixConcurrency(t *testing.T, envVar string) int {
	t.Helper()
	raw := strings.TrimSpace(os.Getenv(envVar))
	if raw == "" {
		return javaMatrixDefaultConcurrency
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		t.Fatalf("invalid %s=%q: must be a positive integer", envVar, raw)
	}
	return n
}

func javaMatrixWaitHTTP(ctx context.Context, targetURL string, timeout time.Duration, ok func(*http.Response) bool) bool {
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	client := &http.Client{Timeout: javaMatrixExecTimeout}
	for {
		req, err := http.NewRequestWithContext(waitCtx, http.MethodGet, targetURL, http.NoBody)
		if err != nil {
			return false
		}
		resp, err := client.Do(req)
		if err == nil {
			matched := ok(resp)
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			if matched {
				return true
			}
		}
		select {
		case <-waitCtx.Done():
			return false
		case <-time.After(time.Second):
		}
	}
}

func javaMatrixIsOK(resp *http.Response) bool { return resp.StatusCode == http.StatusOK }

func javaMatrixBusinessResponseMatcher(resp *http.Response) bool {
	return resp.StatusCode == http.StatusOK && javaMatrixBusinessResponseOK(resp.Body)
}

func javaMatrixBusinessResponseOK(r io.Reader) bool {
	body, err := io.ReadAll(r)
	return err == nil && strings.Contains(string(body), `"business_ok":true`)
}

func startJavaMatrixContainer(
	t *testing.T,
	ctx context.Context,
	target javaMatrixTarget,
	spec javaMatrixContainerSpec,
) *javaMatrixContainer {
	t.Helper()
	businessPath := spec.contextPath + "/" + javaMatrixBusinessName
	containerPort := target.port
	if containerPort == "" {
		containerPort = javaMatrixPort
	}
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
				WithStartupTimeout(javaMatrixStartWait),
		),
		testcontainers.WithLogger(tclog.TestLogger(t)),
		testcontainers.WithLifecycleHooks(testcontainers.ContainerLifecycleHooks{
			PostStarts: []testcontainers.ContainerHook{
				func(ctx context.Context, ctr testcontainers.Container) error {
					if spec.prepare == nil {
						return nil
					}
					dockerContainer, ok := ctr.(*testcontainers.DockerContainer)
					if !ok {
						return fmt.Errorf("java matrix requires a Docker container, got %T", ctr)
					}
					spec.prepare(t, ctx, dockerContainer)
					return nil
				},
			},
		}),
	}
	if daemonHost, err := resolveDockerDaemonHost(ctx); err == nil && isLoopbackDockerHost(daemonHost) {
		// Local lab isolation boundary: bind dynamic host ports on loopback only.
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

	ctr, err := testcontainers.Run(ctx, target.image, opts...)
	testcontainers.CleanupContainer(t, ctr)
	if err != nil {
		t.Fatalf("start %s: %v\n%s", target.image, err, readContainerLogs(ctr))
	}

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
	matrixContainer := &javaMatrixContainer{
		ctr:          ctr,
		baseURL:      fmt.Sprintf("http://%s:%s", host, mappedPort.Port()),
		contextPath:  spec.contextPath,
		deployDir:    spec.deployDir,
		injectSubdir: spec.injectSubdir,
		removeUser:   spec.removeUser,
		logCmd:       spec.logCmd,
	}
	if spec.afterStart != nil {
		spec.afterStart(t, ctx, matrixContainer)
	}
	return matrixContainer
}

func (c *javaMatrixContainer) triggerInjector(t *testing.T, ctx context.Context, jsp string) {
	t.Helper()
	c.triggerInjectorFile(t, ctx, javaMatrixInjectName, jsp)
}

func (c *javaMatrixContainer) triggerInjectorFile(t *testing.T, ctx context.Context, filename, jsp string) {
	t.Helper()
	sub := ""
	if c.injectSubdir != "" {
		sub = "/" + strings.Trim(c.injectSubdir, "/")
	}
	remote := c.deployDir + sub + "/" + filename
	if err := c.ctr.CopyToContainer(ctx, []byte(jsp), remote, 0o644); err != nil {
		t.Fatalf("copy injector %s to container: %v", filename, err)
	}
	defer c.removeFile(remote)
	injectorURL := c.baseURL + c.contextPath + sub + "/" + filename
	waitCtx, cancel := context.WithTimeout(ctx, javaMatrixJSPWait)
	defer cancel()
	client := &http.Client{Timeout: javaMatrixExecTimeout}
	for {
		req, err := http.NewRequestWithContext(waitCtx, http.MethodGet, injectorURL, http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err == nil {
			body, readErr := io.ReadAll(io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
			if readErr != nil {
				t.Fatalf("read injector response: %v", readErr)
			}
			if resp.StatusCode == http.StatusOK {
				t.Logf("injector response: %s", body)
				return
			}
		}
		select {
		case <-waitCtx.Done():
			t.Fatalf("injector %s did not return HTTP 200:\n%s", filename, c.diagnostics())
		case <-time.After(time.Second):
		}
	}
}

func (c *javaMatrixContainer) waitLog(ctx context.Context, pattern string, timeout time.Duration) bool {
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		logs := readContainerLogs(c.ctr)
		if strings.Contains(logs, pattern) {
			return true
		}
		select {
		case <-waitCtx.Done():
			return false
		case <-time.After(time.Second):
		}
	}
}

func (c *javaMatrixContainer) execOutput(ctx context.Context, command ...string) (string, error) {
	execCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	code, out, err := c.ctr.Exec(execCtx, command, tcexec.Multiplexed())
	if err != nil {
		return "", err
	}
	if out == nil {
		return "", nil
	}
	raw, err := io.ReadAll(out)
	if err != nil {
		return "", err
	}
	if code != 0 {
		return string(raw), fmt.Errorf("command %v exited %d: %s", command, code, strings.TrimSpace(string(raw)))
	}
	return strings.TrimSpace(string(raw)), nil
}

func (c *javaMatrixContainer) removeFile(remote string) {
	ctx, cancel := context.WithTimeout(context.Background(), javaMatrixExecTimeout)
	defer cancel()
	var opts []tcexec.ProcessOption
	if c.removeUser != "" {
		opts = append(opts, tcexec.WithUser(c.removeUser))
	}
	_, _, _ = c.ctr.Exec(ctx, []string{"rm", "-f", remote}, opts...)
}

func (c *javaMatrixContainer) execErrors() string {
	if c.logCmd == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), javaMatrixExecTimeout)
	defer cancel()
	_, out, err := c.ctr.Exec(ctx, []string{"sh", "-c", c.logCmd}, tcexec.Multiplexed())
	if err != nil || out == nil {
		return ""
	}
	raw, _ := io.ReadAll(out)
	return strings.TrimSpace(string(raw))
}

func (c *javaMatrixContainer) diagnostics() string {
	if errs := c.execErrors(); errs != "" {
		return errs
	}
	return readContainerLogs(c.ctr)
}

func readContainerLogs(ctr *testcontainers.DockerContainer) string {
	if ctr == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), javaMatrixExecTimeout)
	defer cancel()
	rc, err := ctr.Logs(ctx)
	if err != nil {
		return ""
	}
	defer func() { _ = rc.Close() }()
	raw, _ := io.ReadAll(rc)
	return strings.TrimSpace(string(raw))
}

func javaMatrixComponentName(tc javaMatrixCase) string {
	if tc.target.jakarta {
		return "jakarta_" + tc.component.name
	}
	return tc.component.name
}

func javaMatrixEndpointPath(tc javaMatrixCase) string {
	if tc.component.rawWS {
		return javaMatrixRawWSPath
	}
	if tc.component.standalone {
		return javaMatrixServletPath
	}
	return "/" + javaMatrixBusinessName
}

func javaMatrixEndpointURL(ctr *javaMatrixContainer, tc javaMatrixCase) string {
	if tc.component.rawWS {
		return "ws://" + strings.TrimPrefix(ctr.baseURL, "http://") + ctr.contextPath + javaMatrixEndpointPath(tc)
	}
	return ctr.baseURL + ctr.contextPath + javaMatrixEndpointPath(tc)
}

func generateJavaMatrixScript(
	t *testing.T,
	ctx context.Context,
	svc *app.Service,
	siteID string,
	cfg javaMatrixSuiteConfig,
	tc javaMatrixCase,
	profile *traffic.TrafficProfile,
) *scriptgen.GeneratedScript {
	t.Helper()
	return generateJavaMatrixScriptWithGate(t, ctx, svc, siteID, cfg, tc, profile, javaMatrixGateValue(cfg.gateValue, tc.component.name))
}

func generateJavaMatrixScriptWithGate(
	t *testing.T,
	ctx context.Context,
	svc *app.Service,
	siteID string,
	cfg javaMatrixSuiteConfig,
	tc javaMatrixCase,
	profile *traffic.TrafficProfile,
	gateValue string,
) *scriptgen.GeneratedScript {
	t.Helper()
	containerName := tc.target.container
	if containerName == "" {
		containerName = cfg.container
	}
	opts := javagen.JavaOptions{
		Container:     containerName,
		Component:     javaMatrixComponentName(tc),
		TargetJDK:     tc.target.targetJDK,
		Packer:        "jsp",
		ServerVersion: tc.target.serverVersion,
		URLPattern:    javaMatrixServletPath,
	}
	if tc.component.rawWS {
		opts.URLPattern = javaMatrixRawWSPath
	} else {
		opts.TrafficMatch = &javagen.TrafficMatch{Mode: "header", Name: javaMatrixGateHeader, Value: gateValue}
		if !tc.component.standalone {
			opts.URLPattern = ""
		}
	}
	gen, err := svc.GenerateScriptWithRequest(ctx, app.AdminActor(), siteID, app.GenerateScriptRequest{
		JavaOptions:    &opts,
		TrafficProfile: profile,
	})
	if err != nil {
		t.Fatalf("generate %s %s %s (target_jdk=%d): %v", containerName, tc.target.version, opts.Component, tc.target.targetJDK, err)
	}
	if gen.Runtime != "java" || !strings.HasSuffix(gen.Filename, ".jsp") || strings.TrimSpace(gen.Content) == "" {
		t.Fatalf("unexpected generated script: runtime=%s filename=%q", gen.Runtime, gen.Filename)
	}
	if len(gen.Artifacts) != 1 || gen.Artifacts[0].Encoding != "utf8" || gen.Artifacts[0].Content != gen.Content {
		t.Fatalf("expected one utf8 JSP artifact, got %+v", gen.Artifacts)
	}
	if gen.SHA256 != gen.Artifacts[0].SHA256 {
		t.Fatalf("script sha256 %q differs from artifact sha256 %q", gen.SHA256, gen.Artifacts[0].SHA256)
	}
	wantGateHeader := javaMatrixGateHeader
	wantGateValue := gateValue
	if tc.component.rawWS {
		wantGateHeader = javaMatrixRawWSGateHeader
		wantGateValue = javaMatrixRawWSGateValue
	}
	if gen.ConnectionPatch == nil || gen.ConnectionPatch.SuggestedHeaders[wantGateHeader] != wantGateValue {
		t.Fatalf("connection_patch lacks %s=%q in suggested_headers: %+v", wantGateHeader, wantGateValue, gen.ConnectionPatch)
	}
	return gen
}

func assertJavaMatrixRawWebSocketTransport(
	t *testing.T,
	ctx context.Context,
	svc *app.Service,
	siteID string,
	endpoint string,
	wantRuntimePrefix string,
	snapshotLabel string,
	ctr *javaMatrixContainer,
) {
	t.Helper()
	storedSite, err := svc.GetSite(ctx, siteID)
	if err != nil {
		t.Fatalf("GetSite: %v", err)
	}
	if storedSite.Capabilities == nil || !storedSite.Capabilities.Capabilities.WebSocketUpgrade || storedSite.Capabilities.Capabilities.HostTrack != "java_raw_ws" {
		t.Fatalf("unexpected raw_websocket capabilities: %+v", storedSite.Capabilities)
	}
	if active := svc.ActiveTransportForSite(siteID); active != string(handshake.TransportWebSocket) {
		t.Fatalf("active transport after ConnectSite(%s) = %q, want %q", endpoint, active, handshake.TransportWebSocket)
	}
	rtLabel, err := svc.CheckConnection(ctx, app.AdminActor(), siteID)
	if err != nil || !strings.HasPrefix(rtLabel, wantRuntimePrefix) {
		t.Fatalf("CheckConnection over active raw_websocket failed: runtime=%q err=%v\n%s", rtLabel, err, ctr.diagnostics())
	}
	snap, _, err := svc.CollectSnapshot(ctx, app.AdminActor(), siteID, snapshotLabel)
	if err != nil || snap == nil || snap.SummaryText == "" {
		t.Fatalf("CollectSnapshot over active raw_websocket failed: snap=%+v err=%v\n%s", snap, err, ctr.diagnostics())
	}
	downRes, err := svc.DowngradeSiteTransport(ctx, app.AdminActor(), siteID)
	if err != nil {
		t.Fatalf("DowngradeSiteTransport(%s): %v", endpoint, err)
	}
	if downRes.ActiveTransport != string(handshake.TransportUnaryHTTP) {
		t.Fatalf("active transport after downgrade = %q, want %q", downRes.ActiveTransport, handshake.TransportUnaryHTTP)
	}
}

func assertJavaMatrixDiagnostics(t *testing.T, snapshot *diag.SysInfoSnapshot, expectedContainer string, tc javaMatrixCase) {
	t.Helper()
	if snapshot.Runtime.Language != "java" {
		t.Fatalf("runtime.language = %q, want java", snapshot.Runtime.Language)
	}
	if !strings.HasPrefix(snapshot.Runtime.LanguageVersion, tc.target.javaPrefix) {
		t.Fatalf("runtime.language_version = %q, want prefix %q", snapshot.Runtime.LanguageVersion, tc.target.javaPrefix)
	}
	if expectedContainer != "" && (snapshot.Runtime.Container == nil || *snapshot.Runtime.Container != expectedContainer) {
		t.Fatalf("runtime.container = %v, want %s", snapshot.Runtime.Container, expectedContainer)
	}
	if snapshot.Runtime.Framework != tc.target.framework {
		t.Fatalf("runtime.framework = %q, want %s", snapshot.Runtime.Framework, tc.target.framework)
	}
	jvm := snapshot.Runtime.Details.JVM
	if jvm == nil {
		t.Fatalf("runtime.details.jvm missing in diagnostic snapshot")
	}
	if jvm.ServletAPI == nil || *jvm.ServletAPI != tc.target.servletAPI {
		t.Fatalf("servlet_api = %v, want %s", jvm.ServletAPI, tc.target.servletAPI)
	}
	if jvm.ClassVersion == nil || !strings.HasPrefix(*jvm.ClassVersion, fmt.Sprintf("%d.", tc.target.classMajor)) {
		t.Fatalf("class_version = %v, want major %d", jvm.ClassVersion, tc.target.classMajor)
	}
	if !strings.HasPrefix(snapshot.Properties["java.version"], tc.target.javaPrefix) {
		t.Fatalf("properties[java.version] = %q, want prefix %q", snapshot.Properties["java.version"], tc.target.javaPrefix)
	}
}

func diagnosticRunDetail(t *testing.T, ctx context.Context, env *testEnv, siteID string) string {
	t.Helper()
	runs, err := env.svc.ListRuns(ctx, siteID, 1)
	if err != nil || len(runs) == 0 {
		return fmt.Sprintf("ListRuns: %v", err)
	}
	return fmt.Sprintf("code=%s detail=%s", runs[0].ErrorCode, runs[0].ErrorDetail)
}

func runJavaContainerMatrix(t *testing.T, cfg javaMatrixSuiteConfig) {
	t.Helper()
	javaMatrixRequireDocker(t)
	javaMatrixRequireJavaGen(t)
	concurrency := javaMatrixConcurrency(t, cfg.concurrencyEnv)
	sem := make(chan struct{}, concurrency)
	runs := buildJavaMatrixTargetRuns(cfg.targets, cfg.components)
	var maxTargetTimeout time.Duration
	for _, run := range runs {
		budgetCount := len(run.components)
		if run.target.fullPlugins {
			budgetCount++
		}
		maxTargetTimeout = max(maxTargetTimeout, javaMatrixTargetTimeout(budgetCount))
	}
	requireContainerMatrixTimeoutBudget(t, maxTargetTimeout)

	for _, run := range runs {
		t.Run(run.target.version, func(t *testing.T) {
			if concurrency > 1 {
				t.Parallel()
			}
			sem <- struct{}{}
			// Register before starting the container so LIFO cleanup releases the slot after termination.
			t.Cleanup(func() { <-sem })

			budgetCount := len(run.components)
			if run.target.fullPlugins {
				budgetCount++
			}
			ctx, cancel := context.WithTimeout(context.Background(), javaMatrixTargetTimeout(budgetCount))
			defer cancel()

			ctr := cfg.start(t, ctx, run.target)
			for _, component := range run.components {
				tc := javaMatrixCase{target: run.target, component: component}
				t.Run(component.name, func(t *testing.T) {
					runJavaMatrixComponentCase(t, ctx, cfg, ctr, tc)
				})
			}
			if run.target.fullPlugins {
				t.Run("plugins", func(t *testing.T) {
					runJavaMatrixFullPluginsSuite(t, ctx, cfg, ctr, run.target)
				})
			}
		})
	}
}

func runJavaMatrixComponentCase(
	t *testing.T,
	ctx context.Context,
	cfg javaMatrixSuiteConfig,
	ctr *javaMatrixContainer,
	tc javaMatrixCase,
) {
	t.Helper()
	env := newTestEnv(t)

	createIn := app.CreateSiteInput{
		Name:    cfg.sitePrefix + " " + tc.target.version + " " + tc.component.name,
		Runtime: "java",
	}
	var wsProfile *traffic.TrafficProfile
	if tc.component.rawWS {
		var err error
		wsProfile, err = env.svc.GetTrafficProfile(ctx, javaMatrixRawWSProfileID)
		if err != nil {
			t.Fatalf("GetTrafficProfile(%s): %v", javaMatrixRawWSProfileID, err)
		}
		createIn.TrafficProfileID = wsProfile.ID
	} else {
		createIn.CustomHeaders = map[string]string{
			javaMatrixGateHeader: javaMatrixGateValue(cfg.gateValue, tc.component.name),
		}
	}

	site, err := env.svc.CreateSite(ctx, createIn)
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	gen := generateJavaMatrixScript(t, ctx, env.svc, site.ID, cfg, tc, wsProfile)
	ctr.triggerInjectorFile(t, ctx, javaMatrixInjectFilename(tc.component.name), gen.Content)
	businessURL := ctr.baseURL + ctr.contextPath + "/" + javaMatrixBusinessName
	if !javaMatrixWaitHTTP(ctx, businessURL, 15*time.Second, javaMatrixBusinessResponseMatcher) {
		t.Fatalf("business page after injection failed:\n%s", ctr.diagnostics())
	}

	endpoint := javaMatrixEndpointURL(ctr, tc)
	if _, err := env.svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &endpoint}); err != nil {
		t.Fatalf("UpdateSite endpoint: %v", err)
	}
	result, err := env.svc.ConnectSite(ctx, app.AdminActor(), site.ID)
	if err != nil {
		t.Fatalf("ConnectSite %s: %v\n%s", endpoint, err, ctr.diagnostics())
	}
	wantPrefix := "java " + tc.target.javaPrefix
	if !strings.HasPrefix(result.RuntimeReported, wantPrefix) {
		t.Fatalf("ping runtime = %q, want prefix %q", result.RuntimeReported, wantPrefix)
	}
	if !result.AutoCollected || result.InitialSnapshot == nil {
		t.Fatalf("first connection did not auto-collect diagnostics: auto_collected=%v error=%q %s\n%s", result.AutoCollected, result.AutoCollectErr, diagnosticRunDetail(t, ctx, env, site.ID), ctr.diagnostics())
	}
	var snapshot diag.SysInfoSnapshot
	if err := json.Unmarshal([]byte(result.InitialSnapshot.BodyJSON), &snapshot); err != nil {
		t.Fatalf("decode snapshot body: %v", err)
	}
	assertJavaMatrixDiagnostics(t, &snapshot, cfg.expectedContainer, tc)

	stored, err := env.svc.GetSnapshot(ctx, site.ID, result.InitialSnapshot.RunID)
	if err != nil {
		t.Fatalf("GetSnapshot: %v", err)
	}
	if stored.Runtime != "java" || stored.SummaryText == "" {
		t.Fatalf("persisted snapshot runtime=%q summary=%q", stored.Runtime, stored.SummaryText)
	}
	assertJavaMatrixComponentCollected(t, ctx, env, site.ID, cfg, ctr, tc)
	if tc.component.rawWS {
		assertJavaMatrixRawWebSocketTransport(
			t, ctx, env.svc, site.ID, endpoint, wantPrefix,
			"rawws-"+cfg.container+"-"+tc.target.version, ctr,
		)
	}
}

func TestApplyLocalTestcontainersEnv(t *testing.T) {
	if !isRemoteDockerHostURL("tcp://10.0.0.10:2375") {
		t.Fatal("expected remote tcp host to be detected as remote")
	}
	for _, local := range []string{"", "unix:///var/run/docker.sock", "tcp://127.0.0.1:2375", "tcp://localhost:2375"} {
		if isRemoteDockerHostURL(local) {
			t.Fatalf("expected %q to be treated as local", local)
		}
	}

	envFile := filepath.Join(t.TempDir(), "testcontainers.env")
	content := "# local remote docker\nexport DOCKER_HOST=\"tcp://10.0.0.10:2375\"\nTESTCONTAINERS_RYUK_DISABLED=false\nIGNORED_KEY=1\n"
	if err := os.WriteFile(envFile, []byte(content), 0o600); err != nil {
		t.Fatalf("write env file: %v", err)
	}

	t.Run("loads_from_file_when_unset", func(t *testing.T) {
		t.Setenv("DOCKER_HOST", "")
		t.Setenv(testcontainersDockerHostEnv, "")
		t.Setenv("TESTCONTAINERS_RYUK_DISABLED", "")
		t.Setenv("IGNORED_KEY", "")
		t.Setenv(testcontainersEnvFileEnv, envFile)

		applyLocalTestcontainersEnv(t)

		if got := os.Getenv("DOCKER_HOST"); got != "tcp://10.0.0.10:2375" {
			t.Fatalf("DOCKER_HOST = %q, want tcp://10.0.0.10:2375", got)
		}
		if got := os.Getenv("TESTCONTAINERS_RYUK_DISABLED"); got != "false" {
			t.Fatalf("TESTCONTAINERS_RYUK_DISABLED = %q, want false", got)
		}
		if got := os.Getenv("IGNORED_KEY"); got != "" {
			t.Fatalf("IGNORED_KEY = %q, want empty", got)
		}
	})

	t.Run("explicit_env_takes_precedence", func(t *testing.T) {
		t.Setenv("DOCKER_HOST", "tcp://10.0.0.20:2375")
		t.Setenv(testcontainersEnvFileEnv, envFile)

		applyLocalTestcontainersEnv(t)

		if got := os.Getenv("DOCKER_HOST"); got != "tcp://10.0.0.20:2375" {
			t.Fatalf("DOCKER_HOST = %q, want explicit tcp://10.0.0.20:2375", got)
		}
	})
}

func TestJavaMatrixTargetGroupingAndIsolation(t *testing.T) {
	runs := buildJavaMatrixTargetRuns(
		[]javaMatrixTarget{
			{version: "10.1"},
			{version: "9.4.57", framework: "custom", components: []javaMatrixComponent{{name: "filter"}, {name: "customizer"}}},
		},
		[]javaMatrixComponent{
			{name: "filter"},
			{name: "valve"},
			{name: "servlet", standalone: true},
			{name: "raw_websocket", rawWS: true},
		},
	)
	if len(runs) != 2 {
		t.Fatalf("len(runs) = %d, want 2", len(runs))
	}
	if runs[0].target.framework != "servlet" || len(runs[0].components) != 4 {
		t.Fatalf("unexpected default target run: %+v", runs[0])
	}
	if runs[1].target.framework != "custom" || len(runs[1].components) != 2 {
		t.Fatalf("unexpected override target run: %+v", runs[1])
	}

	seenGates := make(map[string]struct{})
	seenFiles := make(map[string]struct{})
	for _, comp := range runs[0].components {
		gate := javaMatrixGateValue("tomcat-matrix-gate", comp.name)
		if _, dup := seenGates[gate]; dup {
			t.Fatalf("duplicate gate value %q", gate)
		}
		seenGates[gate] = struct{}{}

		file := javaMatrixInjectFilename(comp.name)
		if !strings.HasPrefix(file, "noone-matrix-") || !strings.HasSuffix(file, ".jsp") {
			t.Fatalf("unexpected inject filename %q for component %q", file, comp.name)
		}
		if _, dup := seenFiles[file]; dup {
			t.Fatalf("duplicate inject filename %q", file)
		}
		seenFiles[file] = struct{}{}
	}
	if got := javaMatrixInjectFilename("raw_websocket"); got != "noone-matrix-raw-websocket.jsp" {
		t.Fatalf("javaMatrixInjectFilename(raw_websocket) = %q, want noone-matrix-raw-websocket.jsp", got)
	}
	if got := javaMatrixTargetTimeout(4); got != javaMatrixTargetBaseTimeout+3*javaMatrixPerComponentBuffer {
		t.Fatalf("javaMatrixTargetTimeout(4) = %v, want %v", got, javaMatrixTargetBaseTimeout+3*javaMatrixPerComponentBuffer)
	}

	fullPluginTargets := make(map[string]map[string]string)
	for _, target := range tomcatTargets {
		if target.fullPlugins {
			fullPluginTargets[target.version] = target.expectedPluginVariants
		}
	}
	if len(fullPluginTargets) != 3 {
		t.Fatalf("expected 3 Tomcat fullPlugins targets (JDK 6/8/11+ tiers), got %d: %v", len(fullPluginTargets), fullPluginTargets)
	}
	for _, wantVer := range []string{"5.5", "8", "11.0"} {
		variants, ok := fullPluginTargets[wantVer]
		if !ok {
			t.Fatalf("Tomcat %s missing from fullPlugins targets: %v", wantVer, fullPluginTargets)
		}
		assertFullPluginVariantsCoverRuntime(t, "java", "Tomcat", wantVer, variants)
	}

	jettyFull := make(map[string]map[string]string)
	for _, target := range jettyTargets {
		if target.fullPlugins {
			jettyFull[target.version] = target.expectedPluginVariants
		}
	}
	for _, wantVer := range []string{"5.1.10", "9.4.57", "12.0-ee10"} {
		variants, ok := jettyFull[wantVer]
		if !ok {
			t.Fatalf("Jetty %s missing from fullPlugins targets: %v", wantVer, jettyFull)
		}
		assertFullPluginVariantsCoverRuntime(t, "java", "Jetty", wantVer, variants)
	}

	wildflyFull := make(map[string]map[string]string)
	for _, target := range wildflyTargets {
		if target.fullPlugins {
			wildflyFull[target.version] = target.expectedPluginVariants
		}
	}
	if variants, ok := wildflyFull["30.0.1"]; !ok {
		t.Fatalf("WildFly 30.0.1 missing from fullPlugins targets: %v", wildflyFull)
	} else {
		assertFullPluginVariantsCoverRuntime(t, "java", "WildFly", "30.0.1", variants)
	}

	assertSuiteFullTargets := func(label string, targets []javaMatrixTarget, wantVersions map[string]string) {
		got := make(map[string]map[string]string)
		for _, target := range targets {
			if target.fullPlugins {
				got[target.version] = target.expectedPluginVariants
			}
		}
		for ver, wantJCVariant := range wantVersions {
			variants, ok := got[ver]
			if !ok {
				t.Fatalf("%s %s missing from fullPlugins targets: %v", label, ver, got)
			}
			assertFullPluginVariantsCoverRuntime(t, "java", label, ver, variants)
			if variants[assets.PluginIDJavaContainer] != wantJCVariant {
				t.Fatalf("%s %s java.container variant = %q, want %q", label, ver, variants[assets.PluginIDJavaContainer], wantJCVariant)
			}
		}
	}
	assertSuiteFullTargets("GlassFish", glassfishTargets, map[string]string{
		"glassfish-5.1.0":  "java5-glassfish",
		"payara-6.2024.12": "java5-glassfish",
	})
	assertSuiteFullTargets("Resin", resinTargets, map[string]string{
		"2.1.17": "java5-resin2",
		"4.0.58": "java5-resin",
	})
	assertSuiteFullTargets("Open Liberty", libertyTargets, map[string]string{
		"20.0.0.12": "java5-websphere",
	})
	assertSuiteFullTargets("WebSphere", webSphereTargets, map[string]string{
		"9.0.5.17": "java5-websphere",
	})
	assertSuiteFullTargets("WebLogic", weblogicTargets, map[string]string{
		"12.2.1.4": "java5-weblogic",
	})
}

func TestContainerMatrixGateAndTimeoutBudget(t *testing.T) {
	t.Run("disabled_by_default_even_with_require_lab", func(t *testing.T) {
		t.Setenv(containerMatrixEnv, "")
		t.Setenv(labLockHeldEnv, "")
		t.Setenv("NOONE_REQUIRE_LAB", "1")
		skipReason, err := checkContainerMatrixGate()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if skipReason == "" {
			t.Fatal("expected standalone container matrix to skip when NOONE_CONTAINER_MATRIX is unset")
		}
	})

	t.Run("explicit_zero_disables_matrix", func(t *testing.T) {
		t.Setenv(containerMatrixEnv, "0")
		t.Setenv(labLockHeldEnv, "1")
		skipReason, err := checkContainerMatrixGate()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if skipReason == "" {
			t.Fatal("expected NOONE_CONTAINER_MATRIX=0 to skip before checking lab lock")
		}
	})

	t.Run("rejects_shared_lab_lock_when_enabled", func(t *testing.T) {
		t.Setenv(containerMatrixEnv, "1")
		t.Setenv(labLockHeldEnv, "1")
		skipReason, err := checkContainerMatrixGate()
		if err == nil {
			t.Fatalf("expected error when %s=1 and %s=1, got skipReason=%q", containerMatrixEnv, labLockHeldEnv, skipReason)
		}
	})

	t.Run("allows_unlocked_opt_in", func(t *testing.T) {
		t.Setenv(containerMatrixEnv, "1")
		t.Setenv(labLockHeldEnv, "")
		skipReason, err := checkContainerMatrixGate()
		if err != nil || skipReason != "" {
			t.Fatalf("expected enabled unlocked gate to pass, got skipReason=%q err=%v", skipReason, err)
		}
	})

	t.Run("timeout_budget_validation", func(t *testing.T) {
		start := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
		if err := validateContainerMatrixTimeoutBudget(start, time.Time{}, false, 24*time.Minute); err != nil {
			t.Fatalf("no deadline (-timeout 0) should pass, got: %v", err)
		}
		if err := validateContainerMatrixTimeoutBudget(start, start.Add(10*time.Minute), true, dotnetMatrixTargetTimeout(3)); err == nil {
			t.Fatal("expected default 10m timeout to fail for 21m .NET single-target budget")
		}
		if err := validateContainerMatrixTimeoutBudget(start, start.Add(10*time.Minute), true, dotnetMatrixTargetTimeout(4)); err == nil {
			t.Fatal("expected default 10m timeout to fail for 24m .NET single-target budget")
		}
		if err := validateContainerMatrixTimeoutBudget(start, start.Add(24*time.Minute-2*time.Second), true, dotnetMatrixTargetTimeout(4)); err != nil {
			t.Fatalf("exact 24m timeout within startup slack should pass, got: %v", err)
		}
		if err := validateContainerMatrixTimeoutBudget(start, start.Add(60*time.Minute), true, dotnetMatrixTargetTimeout(4)); err != nil {
			t.Fatalf("60m timeout should pass for 24m .NET budget, got: %v", err)
		}
	})
}
