package integration_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/testcontainers/testcontainers-go"
	tcexec "github.com/testcontainers/testcontainers-go/exec"
	tclog "github.com/testcontainers/testcontainers-go/log"
	"github.com/testcontainers/testcontainers-go/wait"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/comm/bootstrap"
	"noone/internal/comm/carrier"
	"noone/internal/comm/dubbo"
	"noone/internal/comm/envelope"
	"noone/internal/comm/traffic"
	"noone/internal/diag"
	"noone/internal/javacontainer"
	"noone/internal/javagen"
	"noone/internal/store"
)

const (
	extendedMatrixControlPort      = "18080/tcp"
	extendedMatrixDubboPort        = "20880/tcp"
	extendedMatrixGatewayPort      = "8080/tcp"
	extendedMatrixConcurrencyEnv   = "NOONE_EXTENDED_MATRIX_CONCURRENCY"
	extendedMatrixFilterEnv        = "NOONE_EXTENDED_MATRIX_FILTER"
	extendedMatrixMavenCacheVolume = "noone-extended-matrix-m2-repo"
	extendedMatrixArtifactVolume   = "noone-extended-matrix-artifacts"
	extendedMatrixGateValue        = "extended-matrix-gate"
	extendedMatrixRouteHeader      = "X-Matrix-Route"
	extendedMatrixBaseTimeout      = 24 * time.Minute
	extendedMatrixPerCompBuffer    = 3 * time.Minute
)

type extendedMatrixTarget struct {
	server          string
	version         string
	jdk             int
	image           string
	bootVersion     string
	gatewayArtifact string
	dependencyGroup string
	components      []string
}

type extendedMatrixRun struct {
	name       string
	target     extendedMatrixTarget
	components []string
}

type extendedMatrixContainer struct {
	ctr        *testcontainers.DockerContainer
	controlURL string
	gatewayURL string
	dubboURL   string
}

type extendedMatrixBuildSpec struct {
	mavenImage  string
	pomXML      []byte
	settingsXML []byte
	fixtureName string
	fixtureSrc  []byte
	httpSrc     []byte
	artifactJar string
	outputJar   string
}

func extendedMatrixDefaultImage(jdk int) string {
	switch jdk {
	case 8:
		return "eclipse-temurin:8u472-b08-jdk"
	case 11:
		return "eclipse-temurin:11.0.29_7-jdk"
	case 17:
		return "eclipse-temurin:17.0.17_10-jdk"
	case 21:
		return "eclipse-temurin:21.0.8_9-jdk"
	case 25:
		return "eclipse-temurin:25.0.1_8-jdk"
	default:
		return fmt.Sprintf("eclipse-temurin:%d-jdk", jdk)
	}
}

func extendedMatrixTargetName(target extendedMatrixTarget) string {
	return fmt.Sprintf("%s-%s-jdk%d", target.server, strings.ReplaceAll(target.version, "/", "_"), target.jdk)
}

func extendedMatrixTargetTimeout(componentCount int) time.Duration {
	return matrixTargetTimeout(extendedMatrixBaseTimeout, extendedMatrixPerCompBuffer, componentCount)
}

func buildExtendedMatrixTargetRuns(targets []extendedMatrixTarget, filter string) []extendedMatrixRun {
	normalized := strings.ToLower(strings.TrimSpace(filter))
	runs := make([]extendedMatrixRun, 0, len(targets))
	for _, target := range targets {
		name := extendedMatrixTargetName(target)
		matched := make([]string, 0, len(target.components))
		for _, component := range target.components {
			if normalized != "" &&
				!strings.Contains(strings.ToLower(name+"/"+component), normalized) &&
				!strings.Contains(strings.ToLower(name+"-"+component), normalized) {
				continue
			}
			matched = append(matched, component)
		}
		if len(matched) > 0 {
			runs = append(runs, extendedMatrixRun{name: name, target: target, components: matched})
		}
	}
	return runs
}

func extendedMatrixContainerName(server string) string {
	switch server {
	case "dubbo":
		return "dubbo"
	case "grpc":
		return "grpc"
	case "scg":
		return "spring_cloud_gateway"
	case "xxljob":
		return "xxljob"
	case "quartz":
		return "quartz"
	default:
		return server
	}
}

func extendedMatrixExpectedComponentType(server, component string) string {
	if server == "grpc" {
		return "grpc_interceptor"
	}
	if server == "xxljob" && component == "xxljob_netty_handler" {
		return "netty_handler"
	}
	return component
}

func extendedMatrixAllowedVariants(server, component string) []string {
	switch server {
	case "dubbo", "grpc":
		return []string{"java5-rpc", "java5-netty", "java5-universal"}
	case "xxljob":
		if component == "xxljob_netty_handler" {
			return []string{"java5-netty", "java5-scheduler"}
		}
		return []string{"java5-scheduler", "java5-netty"}
	case "scg":
		return []string{"java5-spring-webflux"}
	case "quartz":
		return []string{"java5-scheduler"}
	default:
		return []string{"java5-universal"}
	}
}

func extendedMatrixClassName(server, component string, disposable bool) string {
	suffix := ""
	if disposable {
		suffix = "_Disposable"
	}
	return "NoOneExtendedMatrix_" + strings.ReplaceAll(server+"_"+component, "-", "_") + suffix
}

func extendedMatrixURLPattern(server, component string, disposable bool) string {
	path := "/noone-matrix-" + server + "-" + component
	if disposable {
		path += "-disposable"
	}
	if server == "grpc" || (server == "scg") || (server == "xxljob" && component == "xxljob_netty_handler") {
		return "/*"
	}
	return path
}

func extendedMatrixEndpoint(c *extendedMatrixContainer, server, component string) string {
	if server == "scg" {
		return c.gatewayURL + "/gw"
	}
	if server == "xxljob" && component == "xxljob_netty_handler" {
		return c.gatewayURL + "/run"
	}
	if server == "dubbo" && (component == "dubbo_filter" || component == "dubbo_exporter" || component == "dubbo_service") {
		return c.dubboURL
	}
	return c.controlURL + "/wire"
}

func runExtendedMatrix(t *testing.T, targets []extendedMatrixTarget) {
	t.Helper()
	javaMatrixRequireDocker(t)
	requireJavaGenRuntime(t)
	concurrency := javaMatrixConcurrency(t, extendedMatrixConcurrencyEnv)
	filter := strings.TrimSpace(os.Getenv(extendedMatrixFilterEnv))
	runs := buildExtendedMatrixTargetRuns(targets, filter)
	if len(runs) == 0 {
		t.Fatalf("no extended matrix cases match %s=%q", extendedMatrixFilterEnv, filter)
	}
	var maxTargetTimeout time.Duration
	for _, run := range runs {
		maxTargetTimeout = max(maxTargetTimeout, extendedMatrixTargetTimeout(len(run.components)))
	}
	requireContainerMatrixTimeoutBudget(t, maxTargetTimeout)

	sem := make(chan struct{}, concurrency)
	var executedComponents atomic.Int64
	t.Cleanup(func() {
		if t.Failed() || t.Skipped() {
			return
		}
		if executedComponents.Load() == 0 {
			t.Fatalf("no extended matrix component subtests executed (filter=%q, -run=%q); use <Test>/<target>/<component>",
				filter, currentGoTestRunFlag())
		}
	})
	for _, run := range runs {
		t.Run(run.name, func(targetT *testing.T) {
			if concurrency > 1 {
				targetT.Parallel()
			}
			var (
				initialized bool
				ctr         *extendedMatrixContainer
				initErr     error
			)
			prepare := func() (*extendedMatrixContainer, error) {
				if initialized {
					return ctr, initErr
				}
				initialized = true
				sem <- struct{}{}
				targetT.Cleanup(func() { <-sem })
				ctx, cancel := context.WithTimeout(context.Background(), extendedMatrixTargetTimeout(len(run.components)))
				targetT.Cleanup(cancel)
				ctr, initErr = startExtendedMatrixContainer(targetT, ctx, run.target)
				if initErr == nil {
					initErr = assertExtendedRuntimeAndManifest(targetT, ctx, ctr, run.target)
				}
				return ctr, initErr
			}
			for _, component := range run.components {
				targetT.Run(component, func(subT *testing.T) {
					executedComponents.Add(1)
					containerRef, err := prepare()
					if err != nil {
						subT.Fatalf("prepare %s: %v", run.name, err)
					}
					ctx, cancel := context.WithTimeout(context.Background(), extendedMatrixTargetTimeout(1))
					defer cancel()
					runExtendedMatrixCase(subT, ctx, containerRef, run.target, component)
				})
			}
		})
	}
}

func runExtendedMatrixCase(t *testing.T, ctx context.Context, ctr *extendedMatrixContainer, target extendedMatrixTarget, component string) {
	t.Helper()
	env := newTestEnv(t)
	gate := extendedMatrixGateValue + "-" + target.server + "-" + component + "-" + strconv.Itoa(target.jdk)
	className := extendedMatrixClassName(target.server, component, false)
	urlPattern := extendedMatrixURLPattern(target.server, component, false)
	route := ""
	if target.server == "dubbo" && component == "triple_service" {
		route = urlPattern
	}
	headers := map[string]string{javaMatrixGateHeader: gate}
	if route != "" {
		headers[extendedMatrixRouteHeader] = route
	}
	endpoint := extendedMatrixEndpoint(ctr, target.server, component)
	site, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
		Name:          "Extended " + target.server + " " + target.version + " " + component,
		Runtime:       "java",
		Endpoint:      endpoint,
		CustomHeaders: headers,
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	if target.server == "dubbo" {
		assertExtendedDubboBusiness(t, ctx, ctr, "before injection")
	}
	injector := generateExtendedInjector(t, ctx, env, site.ID, target, component, className, urlPattern, gate)
	assertExtendedClassMajor(t, injector, target.jdk)
	copyExtendedInjector(t, ctx, ctr, injector, target.server, component)
	assertExtendedInjection(t, ctr, target.server, component)
	if target.server == "dubbo" {
		assertExtendedDubboBusiness(t, ctx, ctr, "after injection")
	}
	assertExtendedUnmatchedBusiness(t, ctr)
	assertExtendedChallenge(t, ctx, ctr, site, endpoint, headers)
	assertExtendedUnmatchedBusiness(t, ctr)

	result, err := env.svc.ConnectSite(ctx, app.AdminActor(), site.ID)
	if err != nil {
		t.Fatalf("ConnectSite(%s): %v\n%s", endpoint, err, readContainerLogs(ctr.ctr))
	}
	assertExtendedDiagnostics(t, ctx, env, site.ID, target, result)
	assertExtendedJavaContainer(t, ctx, env, ctr, site.ID, target, component, className)
	if target.server == "dubbo" {
		assertExtendedDubboBusiness(t, ctx, ctr, "after diagnostics")
	}
	assertExtendedUnmatchedBusiness(t, ctr)
	assertExtendedDisposableRemoval(t, ctx, env, ctr, site.ID, target, component, endpoint)
	if target.server == "dubbo" && (component == "dubbo_filter" || component == "dubbo_exporter" || component == "dubbo_service") {
		assertExtendedFinalRemoval(t, ctx, env, ctr, site, target, component, endpoint, headers)
	}
	if target.server == "dubbo" {
		assertExtendedDubboBusiness(t, ctx, ctr, "after disposable removal")
	}
}

func generateExtendedInjector(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	siteID string,
	target extendedMatrixTarget,
	component string,
	className string,
	urlPattern string,
	gate string,
) []byte {
	t.Helper()
	gen, err := env.svc.GenerateScriptWithRequest(ctx, app.AdminActor(), siteID, app.GenerateScriptRequest{
		JavaOptions: &javagen.JavaOptions{
			Container:    extendedMatrixContainerName(target.server),
			Component:    component,
			TargetJDK:    target.jdk,
			ClassName:    className,
			Packer:       "class",
			URLPattern:   urlPattern,
			TrafficMatch: &javagen.TrafficMatch{Mode: "header", Name: javaMatrixGateHeader, Value: gate},
		},
	})
	if err != nil {
		t.Fatalf("GenerateScriptWithRequest(%s %s/%s): %v", target.server, target.version, component, err)
	}
	if len(gen.Artifacts) != 1 || gen.Artifacts[0].Encoding != "base64" {
		t.Fatalf("class packer artifacts: %+v", gen.Artifacts)
	}
	raw, err := base64.StdEncoding.DecodeString(gen.Artifacts[0].Content)
	if err != nil {
		t.Fatalf("decode injector: %v", err)
	}
	return raw
}

func assertExtendedClassMajor(t *testing.T, injector []byte, jdk int) {
	t.Helper()
	if len(injector) < 8 {
		t.Fatalf("injector class is truncated: %d bytes", len(injector))
	}
	major := int(binary.BigEndian.Uint16(injector[6:8]))
	if want := 44 + jdk; major != want {
		t.Fatalf("injector class major = %d, want %d for JDK %d", major, want, jdk)
	}
}

func copyExtendedInjector(t *testing.T, ctx context.Context, ctr *extendedMatrixContainer, injector []byte, server, component string) {
	t.Helper()
	staged := fmt.Sprintf("/tmp/noone-extended-injector-%s-%s-%d.class",
		server, component, time.Now().UnixNano())
	if err := ctr.ctr.CopyToContainer(ctx, injector, staged, 0o600); err != nil {
		t.Fatalf("copy %s/%s injector: %v", server, component, err)
	}
	code, output, err := ctr.ctr.Exec(ctx,
		[]string{"mv", "-f", staged, "/tmp/noone-extended-injector.class"},
		tcexec.Multiplexed())
	if output != nil {
		_, _ = io.Copy(io.Discard, output)
	}
	if err != nil || code != 0 {
		t.Fatalf("activate %s/%s injector: exit=%d err=%v", server, component, code, err)
	}
}

func assertExtendedInjection(t *testing.T, ctr *extendedMatrixContainer, server, component string) {
	t.Helper()
	resp, err := http.Get(ctr.controlURL + "/inject")
	if err != nil {
		t.Fatalf("%s/%s /inject: %v", server, component, err)
	}
	body, readErr := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if readErr != nil {
		t.Fatalf("read injector response: %v", readErr)
	}
	text := string(body)
	if resp.StatusCode != http.StatusOK || !strings.Contains(text, "ready") ||
		strings.Contains(text, "[-]") || strings.Contains(strings.ToLower(text), "failed") {
		t.Fatalf("%s/%s injector failed: status=%d response=%s\n%s",
			server, component, resp.StatusCode, text, readContainerLogs(ctr.ctr))
	}
}

func assertExtendedUnmatchedBusiness(t *testing.T, ctr *extendedMatrixContainer) {
	t.Helper()
	check := func(path string) {
		resp, err := http.Get(ctr.controlURL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		body, readErr := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if readErr != nil {
			t.Fatalf("read %s: %v", path, readErr)
		}
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"business_ok":true`) {
			t.Fatalf("business check %s failed: status=%d body=%s", path, resp.StatusCode, body)
		}
	}
	check("/business")
	check("/verify")
}

func assertExtendedDubboBusiness(
	t *testing.T,
	ctx context.Context,
	ctr *extendedMatrixContainer,
	stage string,
) {
	t.Helper()
	parsed, err := url.Parse(ctr.dubboURL)
	if err != nil {
		t.Fatalf("parse Dubbo endpoint %q: %v", ctr.dubboURL, err)
	}
	client, err := dubbo.NewClient(dubbo.ClientConfig{
		DialContext:  (&net.Dialer{}).DialContext,
		Timeout:      carrier.DefaultTimeout,
		MaxBodyBytes: dubbo.DefaultMaxBody,
		IdleTimeout:  time.Minute,
	})
	if err != nil {
		t.Fatalf("create Dubbo client: %v", err)
	}
	address := net.JoinHostPort(parsed.Hostname(), parsed.Port())
	response, err := client.Call(ctx, address, dubbo.Request{
		Service:       "DubboFixture$EchoDubboService",
		Method:        "echo",
		ParameterDesc: "Ljava/lang/String;",
		Arguments:     []any{"matrix"},
	})
	if err != nil {
		t.Fatalf("Dubbo business call %s via %s: %v\n%s",
			stage, address, err, readContainerLogs(ctr.ctr))
	}
	if response.Value != "pong:matrix" {
		t.Fatalf("Dubbo business call %s = %#v, want pong:matrix", stage, response.Value)
	}
}

func assertExtendedChallenge(
	t *testing.T,
	ctx context.Context,
	ctr *extendedMatrixContainer,
	site *store.Site,
	endpoint string,
	headers map[string]string,
) {
	t.Helper()
	keys, wire, now := extendedChallengeInputs(t, site)
	resp, err := exchangeExtendedChallenge(ctx, endpoint, headers, wire, keys, site.TrafficProfile)
	if err != nil {
		t.Fatalf("challenge exchange to %s: %v\n%s", endpoint, err, readContainerLogs(ctr.ctr))
	}
	hdr, plain, err := envelope.UnpackFrame(keys, resp, envelope.UnpackOptions{
		ExpectResponse: true,
		NowUnix:        now,
	})
	if err != nil {
		t.Fatalf("UnpackFrame(%s): %v response=%x\n%s",
			endpoint, err, resp, readContainerLogs(ctr.ctr))
	}
	if hdr.Mode != envelope.ModeUnaryRPC || hdr.Flags&envelope.FlagBootstrap == 0 {
		t.Fatalf("response header = %+v, want bootstrap challenge\n%s", hdr, readContainerLogs(ctr.ctr))
	}
	challenge, ok := bootstrap.ParseChallenge(plain)
	if !ok || challenge.RuntimeCode != bootstrap.RuntimeJava {
		t.Fatalf("response plaintext is not a Java bootstrap challenge: %x\n%s", plain, readContainerLogs(ctr.ctr))
	}
}

func assertExtendedChallengeRejected(
	t *testing.T,
	ctx context.Context,
	ctr *extendedMatrixContainer,
	site *store.Site,
	endpoint string,
	headers map[string]string,
) {
	t.Helper()
	keys, wire, now := extendedChallengeInputs(t, site)
	resp, err := exchangeExtendedChallenge(ctx, endpoint, headers, wire, keys, site.TrafficProfile)
	if err != nil {
		return
	}
	hdr, plain, unpackErr := envelope.UnpackFrame(keys, resp, envelope.UnpackOptions{
		ExpectResponse: true,
		NowUnix:        now,
	})
	if unpackErr != nil {
		return
	}
	challenge, ok := bootstrap.ParseChallenge(plain)
	if hdr.Mode == envelope.ModeUnaryRPC && hdr.Flags&envelope.FlagBootstrap != 0 &&
		ok && challenge.RuntimeCode == bootstrap.RuntimeJava {
		t.Fatalf("challenge to %s was accepted after bridge removal\n%s",
			endpoint, readContainerLogs(ctr.ctr))
	}
}

func extendedChallengeInputs(t *testing.T, site *store.Site) (envelope.DerivedKeys, []byte, uint32) {
	t.Helper()
	psk, err := hex.DecodeString(site.PSKHex)
	if err != nil {
		t.Fatalf("decode site PSK: %v", err)
	}
	siteBaseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatalf("derive site base ID: %v", err)
	}
	keys, err := envelope.DeriveKeys(psk, siteBaseID)
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
	}
	now := uint32(time.Now().Unix())
	nonce, err := envelope.MakeStatelessNonce(now)
	if err != nil {
		t.Fatalf("MakeStatelessNonce: %v", err)
	}
	trace, err := envelope.NewTraceID()
	if err != nil {
		t.Fatalf("NewTraceID: %v", err)
	}
	var subID [envelope.WorkerSubIDSize]byte
	wire, err := envelope.PackFrame(keys, envelope.Header{
		Mode:        envelope.ModeUnaryRPC,
		Flags:       0,
		CipherSuite: envelope.SuiteAES128GCM,
		EndpointID:  envelope.MakeEndpointID(siteBaseID, subID),
		Nonce:       nonce,
		TraceID:     trace,
	}, []byte("noone-challenge"))
	if err != nil {
		t.Fatalf("PackFrame: %v", err)
	}
	return keys, wire, now
}

func exchangeExtendedChallenge(
	ctx context.Context,
	endpoint string,
	headers map[string]string,
	wire []byte,
	keys envelope.DerivedKeys,
	profile *traffic.TrafficProfile,
) ([]byte, error) {
	if carrier.IsDubboEndpoint(endpoint) {
		return exchangeExtendedDubboChallenge(ctx, endpoint, headers, wire, keys, profile)
	}
	return exchangeExtendedHTTPChallenge(ctx, endpoint, headers, wire)
}

func exchangeExtendedDubboChallenge(
	ctx context.Context,
	endpoint string,
	headers map[string]string,
	wire []byte,
	keys envelope.DerivedKeys,
	profile *traffic.TrafficProfile,
) ([]byte, error) {
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("parse Dubbo endpoint: %w", err)
	}
	client, err := dubbo.NewClient(dubbo.ClientConfig{
		DialContext:  (&net.Dialer{}).DialContext,
		Timeout:      carrier.DefaultTimeout,
		MaxBodyBytes: dubbo.DefaultMaxBody,
		IdleTimeout:  time.Minute,
	})
	if err != nil {
		return nil, fmt.Errorf("create Dubbo client: %w", err)
	}
	effectiveProfile := traffic.DefaultDubboTrafficProfile()
	if profile != nil {
		effectiveProfile = *profile
	}
	requestHeaders, err := effectiveProfile.DubboRequestHeaders(
		wire, time.Now(), headers)
	if err != nil {
		return nil, fmt.Errorf("build Dubbo request headers: %w", err)
	}
	attachments := map[string]any{
		"__nnep_frame": wire,
		"path":         "java.util.concurrent.Callable",
		"interface":    "java.util.concurrent.Callable",
		"version":      "",
	}
	names := make([]string, 0, len(requestHeaders))
	for name := range requestHeaders {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		key := "__nnep_header_" + base64.RawURLEncoding.EncodeToString([]byte(name))
		attachments[key] = requestHeaders[name]
	}
	address := net.JoinHostPort(parsed.Hostname(), parsed.Port())
	response, err := client.CallBridge(ctx, address,
		hex.EncodeToString(keys.SiteBaseID[:]),
		dubbo.Request{
			Service:       "java.util.concurrent.Callable",
			Method:        "call",
			ParameterDesc: "",
			Attachments:   attachments,
		})
	if err != nil {
		return nil, fmt.Errorf("Dubbo bridge call to %s: %w", address, err)
	}
	return response, nil
}

func exchangeExtendedHTTPChallenge(
	ctx context.Context,
	endpoint string,
	headers map[string]string,
	body []byte,
) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("new request %s: %w", endpoint, err)
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("POST %s: %w", endpoint, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read POST %s: %w", endpoint, err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("POST %s status=%d body=%s", endpoint, resp.StatusCode, raw)
	}
	return raw, nil
}

func assertExtendedDiagnostics(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	siteID string,
	target extendedMatrixTarget,
	result *app.ConnectResult,
) {
	t.Helper()
	if !result.AutoCollected || result.InitialSnapshot == nil {
		t.Fatalf("initial diagnostics missing: auto_collected=%v error=%s", result.AutoCollected, result.AutoCollectErr)
	}
	var snapshot diag.SysInfoSnapshot
	if err := json.Unmarshal([]byte(result.InitialSnapshot.BodyJSON), &snapshot); err != nil {
		t.Fatalf("decode diagnostic snapshot: %v", err)
	}
	if snapshot.Runtime.Language != "java" || !strings.HasPrefix(snapshot.Runtime.LanguageVersion, extendedJavaPrefix(target.jdk)) {
		t.Fatalf("runtime = %q %q, want Java %s", snapshot.Runtime.Language, snapshot.Runtime.LanguageVersion, extendedJavaPrefix(target.jdk))
	}
	jvm := snapshot.Runtime.Details.JVM
	if jvm == nil {
		t.Fatalf("runtime.details.jvm missing")
	}
	if jvm.ClassVersion == nil || !strings.HasPrefix(*jvm.ClassVersion, fmt.Sprintf("%d.", 44+target.jdk)) {
		t.Fatalf("jvm.class_version = %v, want major %d", jvm.ClassVersion, 44+target.jdk)
	}
	switch target.server {
	case "dubbo":
		if !jvm.DubboDetected {
			t.Fatalf("jvm.dubbo_detected = false")
		}
	case "grpc":
		if !jvm.GrpcDetected || jvm.GrpcVersion == nil || *jvm.GrpcVersion != target.version {
			t.Fatalf("grpc diagnostics = detected:%v version:%v, want %s", jvm.GrpcDetected, jvm.GrpcVersion, target.version)
		}
	case "scg":
		if !jvm.SCGDetected || jvm.SCGVersion == nil || *jvm.SCGVersion != target.version {
			t.Fatalf("scg diagnostics = detected:%v version:%v, want %s", jvm.SCGDetected, jvm.SCGVersion, target.version)
		}
	case "xxljob":
		if !jvm.XXLJobDetected || jvm.XXLJobVersion == nil || *jvm.XXLJobVersion != target.version {
			t.Fatalf("xxljob diagnostics = detected:%v version:%v, want %s", jvm.XXLJobDetected, jvm.XXLJobVersion, target.version)
		}
	case "quartz":
		if !jvm.QuartzDetected || jvm.QuartzVersion == nil || *jvm.QuartzVersion != target.version {
			t.Fatalf("quartz diagnostics = detected:%v version:%v, want %s", jvm.QuartzDetected, jvm.QuartzVersion, target.version)
		}
	}
	if _, err := env.svc.CheckConnection(ctx, app.AdminActor(), siteID); err != nil {
		t.Fatalf("CheckConnection after ConnectSite: %v", err)
	}
}

func assertExtendedJavaContainer(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	ctr *extendedMatrixContainer,
	siteID string,
	target extendedMatrixTarget,
	component string,
	className string,
) {
	t.Helper()
	actor := app.AdminActor()
	pluginsResp, err := env.svc.ListSitePlugins(ctx, actor, siteID)
	if err != nil {
		t.Fatalf("ListSitePlugins: %v", err)
	}
	allowed := extendedMatrixAllowedVariants(target.server, component)
	foundJavaContainer := false
	for _, builtin := range pluginsResp.Builtins {
		if javacontainer.IsInternalPluginID(builtin.PluginID) {
			t.Fatalf("ListSitePlugins leaked internal variant %q", builtin.PluginID)
		}
		if builtin.PluginID == assets.PluginIDJavaContainer {
			foundJavaContainer = true
			if !slices.Contains(allowed, builtin.Variant) {
				t.Fatalf("java.container variant = %q, want one of %v", builtin.Variant, allowed)
			}
		}
	}
	if !foundJavaContainer {
		t.Fatalf("java.container missing from ListSitePlugins")
	}
	snap, err := env.svc.InspectJavaContainer(ctx, actor, siteID, javacontainer.InspectRequest{})
	if err != nil {
		t.Fatalf("InspectJavaContainer(%s %s): %v\n%s",
			target.server, target.version, err, readContainerLogs(ctr.ctr))
	}
	active := findExtendedComponent(snap.Components, extendedMatrixExpectedComponentType(target.server, component), className)
	if active == nil {
		t.Fatalf("injected %s/%s %s missing from snapshot type=%q; components=%+v",
			target.server, component, className, snap.ContainerType, snap.Components)
	}
	if !active.Suspicious {
		t.Fatalf("injected component %+v is not marked suspicious", *active)
	}
}

func assertExtendedDisposableRemoval(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	ctr *extendedMatrixContainer,
	siteID string,
	target extendedMatrixTarget,
	component string,
	endpoint string,
) {
	t.Helper()
	gate := extendedMatrixGateValue + "-disposable-" + target.server + "-" + component + "-" + strconv.Itoa(target.jdk)
	disposableClass := extendedMatrixClassName(target.server, component, true)
	urlPattern := extendedMatrixURLPattern(target.server, component, true)
	headers := map[string]string{javaMatrixGateHeader: gate}
	if target.server == "dubbo" && component == "triple_service" {
		headers[extendedMatrixRouteHeader] = urlPattern
	}
	disposableSite, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
		Name:          "Extended disposable " + target.server + " " + component,
		Runtime:       "java",
		Endpoint:      endpoint,
		CustomHeaders: headers,
	})
	if err != nil {
		t.Fatalf("CreateSite(disposable): %v", err)
	}
	nativeBridge := target.server == "dubbo" &&
		(component == "dubbo_filter" || component == "dubbo_exporter" || component == "dubbo_service")
	if nativeBridge {
		assertExtendedChallengeRejected(t, ctx, ctr, disposableSite, endpoint, headers)
	}
	injector := generateExtendedInjector(t, ctx, env, disposableSite.ID, target, component,
		disposableClass, urlPattern, gate)
	copyExtendedInjector(t, ctx, ctr, injector, target.server, component+"_disposable")
	assertExtendedInjection(t, ctr, target.server, component+"_disposable")
	if nativeBridge {
		assertExtendedChallenge(t, ctx, ctr, disposableSite, endpoint, headers)
		assertExtendedDubboBusiness(t, ctx, ctr, "while disposable bridge is active")
	}

	afterInject, err := env.svc.InspectJavaContainer(ctx, app.AdminActor(), siteID, javacontainer.InspectRequest{})
	if err != nil {
		t.Fatalf("InspectJavaContainer(after disposable inject): %v", err)
	}
	disposable := findExtendedComponent(afterInject.Components,
		extendedMatrixExpectedComponentType(target.server, component), disposableClass)
	if disposable == nil {
		t.Fatalf("disposable component %s missing after injection: %+v", disposableClass, afterInject.Components)
	}
	removed, err := env.svc.RemoveJavaComponent(ctx, app.AdminActor(), siteID, javacontainer.RemoveRequest{
		Type:        disposable.Type,
		ContextPath: disposable.ContextPath,
		Scope:       disposable.Scope,
		Name:        disposable.Name,
		ClassName:   disposable.ClassName,
		Force:       true,
	})
	if err != nil || !removed.Removed {
		t.Fatalf("RemoveJavaComponent(%s): result=%+v err=%v", disposableClass, removed, err)
	}
	afterRemove, err := env.svc.InspectJavaContainer(ctx, app.AdminActor(), siteID, javacontainer.InspectRequest{})
	if err != nil {
		t.Fatalf("InspectJavaContainer(after disposable remove): %v", err)
	}
	if stillPresent := findExtendedComponent(afterRemove.Components,
		extendedMatrixExpectedComponentType(target.server, component), disposableClass); stillPresent != nil {
		t.Fatalf("disposable component still present after removal: %+v\n%s",
			*stillPresent, readContainerLogs(ctr.ctr))
	}
	if nativeBridge {
		assertExtendedChallengeRejected(t, ctx, ctr, disposableSite, endpoint, headers)
		if _, checkErr := env.svc.CheckConnection(ctx, app.AdminActor(), siteID); checkErr != nil {
			t.Fatalf("CheckConnection after disposable bridge removal: %v", checkErr)
		}
	}
}

func assertExtendedFinalRemoval(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	ctr *extendedMatrixContainer,
	site *store.Site,
	target extendedMatrixTarget,
	component string,
	endpoint string,
	headers map[string]string,
) {
	t.Helper()
	siteID := site.ID
	className := extendedMatrixClassName(target.server, component, false)
	snap, err := env.svc.InspectJavaContainer(ctx, app.AdminActor(), siteID, javacontainer.InspectRequest{})
	if err != nil {
		t.Fatalf("InspectJavaContainer(before final remove): %v", err)
	}
	active := findExtendedComponent(snap.Components,
		extendedMatrixExpectedComponentType(target.server, component), className)
	if active == nil {
		t.Fatalf("main component %s missing before final removal: %+v", className, snap.Components)
	}
	removed, err := env.svc.RemoveJavaComponent(ctx, app.AdminActor(), siteID, javacontainer.RemoveRequest{
		Type:        active.Type,
		ContextPath: active.ContextPath,
		Scope:       active.Scope,
		Name:        active.Name,
		ClassName:   active.ClassName,
		Force:       true,
	})
	if err != nil || !removed.Removed {
		t.Fatalf("RemoveJavaComponent(final %s): result=%+v err=%v", className, removed, err)
	}
	assertExtendedChallengeRejected(t, ctx, ctr, site, endpoint, headers)
	if _, checkErr := env.svc.CheckConnection(ctx, app.AdminActor(), siteID); checkErr == nil {
		t.Fatalf("CheckConnection succeeded after final bridge removal\n%s", readContainerLogs(ctr.ctr))
	}
}

func findExtendedComponent(components []javacontainer.ComponentEntry, kind, className string) *javacontainer.ComponentEntry {
	for i := range components {
		entry := &components[i]
		if entry.Type != kind {
			continue
		}
		if entry.ClassName == className || entry.InstanceClass == className ||
			strings.Contains(entry.ClassName, className) || strings.Contains(entry.InstanceClass, className) {
			return entry
		}
	}
	return nil
}

func assertExtendedRuntimeAndManifest(
	t *testing.T,
	ctx context.Context,
	ctr *extendedMatrixContainer,
	target extendedMatrixTarget,
) error {
	t.Helper()
	code, output, err := ctr.ctr.Exec(ctx, []string{"java", "-version"}, tcexec.Multiplexed())
	if err != nil {
		return fmt.Errorf("inspect Java runtime: %w", err)
	}
	var raw bytes.Buffer
	if _, err := io.Copy(&raw, output); err != nil {
		return fmt.Errorf("read Java runtime: %w", err)
	}
	if code != 0 || !strings.Contains(raw.String(), `"`+extendedJavaPrefix(target.jdk)) {
		return fmt.Errorf("runtime does not match JDK %d: exit=%d\n%s", target.jdk, code, raw.String())
	}
	reader, err := ctr.ctr.CopyFileFromContainer(ctx, "/opt/matrix/app.jar")
	if err != nil {
		return fmt.Errorf("copy fixture jar: %w", err)
	}
	jarBytes, err := io.ReadAll(reader)
	_ = reader.Close()
	if err != nil {
		return fmt.Errorf("read fixture jar: %w", err)
	}
	archive, err := zip.NewReader(bytes.NewReader(jarBytes), int64(len(jarBytes)))
	if err != nil {
		return fmt.Errorf("open fixture jar: %w", err)
	}
	var manifest []byte
	for _, file := range archive.File {
		if file.Name != "META-INF/MANIFEST.MF" {
			continue
		}
		rc, openErr := file.Open()
		if openErr != nil {
			return fmt.Errorf("open manifest: %w", openErr)
		}
		manifest, err = io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			return fmt.Errorf("read manifest: %w", err)
		}
		break
	}
	if !strings.Contains(string(manifest), "Matrix-Version: "+target.version) {
		return fmt.Errorf("fixture manifest does not contain %s:\n%s", target.version, manifest)
	}
	if target.bootVersion != "" && !strings.Contains(string(manifest), "Matrix-Boot-Version: "+target.bootVersion) {
		return fmt.Errorf("fixture manifest does not contain Boot %s:\n%s", target.bootVersion, manifest)
	}
	t.Logf("actual runtime: JDK %d, %s %s", target.jdk, target.server, target.version)
	return nil
}

func extendedJavaPrefix(jdk int) string {
	if jdk == 8 {
		return "1.8."
	}
	return strconv.Itoa(jdk) + "."
}

func startExtendedMatrixContainer(
	t *testing.T,
	ctx context.Context,
	target extendedMatrixTarget,
) (*extendedMatrixContainer, error) {
	t.Helper()
	image := target.image
	if image == "" {
		image = extendedMatrixDefaultImage(target.jdk)
	}
	root, err := filepath.Abs(filepath.Join("testdata", "java_extended_matrix"))
	if err != nil {
		return nil, err
	}
	spec, err := prepareExtendedMatrixBuildSpec(root, target, springMatrixMavenRepoURL())
	if err != nil {
		return nil, err
	}
	if err := ensureExtendedMatrixBaseImages(ctx, spec.mavenImage, image); err != nil {
		return nil, err
	}
	if err := buildExtendedMatrixArtifact(t, ctx, target, spec); err != nil {
		return nil, err
	}
	portList := []string{extendedMatrixControlPort}
	if target.server == "dubbo" {
		portList = append(portList, extendedMatrixDubboPort)
	}
	if target.server == "scg" || (target.server == "xxljob" && slices.Contains(target.components, "xxljob_netty_handler")) {
		portList = append(portList, extendedMatrixGatewayPort)
	}
	opts := []testcontainers.ContainerCustomizer{
		testcontainers.WithLogger(tclog.TestLogger(t)),
		testcontainers.WithImagePlatform("linux/amd64"),
		testcontainers.WithExposedPorts(portList...),
		testcontainers.WithLabels(map[string]string{"org.noone.test.scope": "java-extended-matrix"}),
		testcontainers.WithCmd("sh", "-c", fmt.Sprintf(
			"mkdir -p /opt/matrix && cp /opt/matrix/out/%s /opt/matrix/app.jar && exec java -jar /opt/matrix/app.jar",
			spec.outputJar)),
		testcontainers.WithWaitStrategy(
			wait.ForHTTP("/business").WithPort(extendedMatrixControlPort).
				WithForcedIPv4LocalHost().
				WithStatusCodeMatcher(func(code int) bool { return code == http.StatusOK }).
				WithResponseMatcher(javaMatrixBusinessResponseOK).
				WithStartupTimeout(240 * time.Second),
		),
		testcontainers.WithHostConfigModifier(func(hc *container.HostConfig) {
			hc.Mounts = append(hc.Mounts, mount.Mount{
				Type: mount.TypeVolume, Source: extendedMatrixArtifactVolume,
				Target: "/opt/matrix/out", ReadOnly: true,
			})
		}),
		withLoopbackPortBindings(portList...),
	}
	if target.jdk >= 9 {
		opts = append(opts, testcontainers.WithEnv(map[string]string{
			"JAVA_TOOL_OPTIONS": "--add-opens=java.base/java.lang=ALL-UNNAMED --add-opens=java.base/java.math=ALL-UNNAMED",
		}))
	}
	runtimeCtr, err := runContainerWithRetry(ctx, image, opts...)
	testcontainers.CleanupContainer(t, runtimeCtr)
	if err != nil {
		return nil, fmt.Errorf("start %s %s JDK %d: %w\n%s",
			target.server, target.version, target.jdk, err, readContainerLogs(runtimeCtr))
	}
	controlURL := containerHTTPBaseURL(t, ctx, runtimeCtr, extendedMatrixControlPort)
	gatewayURL := controlURL
	if target.server == "scg" || (target.server == "xxljob" && slices.Contains(target.components, "xxljob_netty_handler")) {
		gatewayURL = containerHTTPBaseURL(t, ctx, runtimeCtr, extendedMatrixGatewayPort)
	}
	dubboURL := ""
	if target.server == "dubbo" {
		dubboURL = containerTCPURL(t, ctx, runtimeCtr, extendedMatrixDubboPort, "dubbo")
	}
	return &extendedMatrixContainer{
		ctr:        runtimeCtr,
		controlURL: controlURL,
		gatewayURL: gatewayURL,
		dubboURL:   dubboURL,
	}, nil
}

func containerTCPURL(
	t *testing.T,
	ctx context.Context,
	ctr *testcontainers.DockerContainer,
	portSpec string,
	scheme string,
) string {
	t.Helper()
	host, err := ctr.Host(ctx)
	if err != nil {
		t.Fatalf("resolve container host: %v", err)
	}
	if host == "localhost" {
		host = "127.0.0.1"
	}
	mappedPort, err := ctr.MappedPort(ctx, portSpec)
	if err != nil {
		t.Fatalf("resolve container mapped port %s: %v", portSpec, err)
	}
	return scheme + "://" + net.JoinHostPort(host, mappedPort.Port())
}

func prepareExtendedMatrixBuildSpec(
	root string,
	target extendedMatrixTarget,
	mavenRepoURL string,
) (extendedMatrixBuildSpec, error) {
	pomFile := map[string]string{
		"dubbo":  "DubboPom.xml",
		"grpc":   "GrpcPom.xml",
		"scg":    "ScgPom.xml",
		"xxljob": "XxlJobPom.xml",
		"quartz": "QuartzPom.xml",
	}[target.server]
	fixtureFile := map[string]string{
		"dubbo":  "DubboFixture.java",
		"grpc":   "GrpcFixture.java",
		"scg":    "ScgFixture.java",
		"xxljob": "XxlJobFixture.java",
		"quartz": "QuartzFixture.java",
	}[target.server]
	if pomFile == "" || fixtureFile == "" {
		return extendedMatrixBuildSpec{}, fmt.Errorf("unsupported extended matrix server %q", target.server)
	}
	pomRaw, err := os.ReadFile(filepath.Join(root, pomFile))
	if err != nil {
		return extendedMatrixBuildSpec{}, err
	}
	fixtureRaw, err := os.ReadFile(filepath.Join(root, fixtureFile))
	if err != nil {
		return extendedMatrixBuildSpec{}, err
	}
	httpRaw, err := os.ReadFile(filepath.Join(root, "MatrixHttp.java"))
	if err != nil {
		return extendedMatrixBuildSpec{}, err
	}
	settingsRaw, err := os.ReadFile(filepath.Join(root, "..", "spring_matrix", "maven-settings.xml"))
	if err != nil {
		return extendedMatrixBuildSpec{}, err
	}
	gatewayArtifact := target.gatewayArtifact
	if gatewayArtifact == "" {
		gatewayArtifact = "spring-cloud-gateway-server"
	}
	dependencyGroup := target.dependencyGroup
	if dependencyGroup == "" {
		dependencyGroup = "org.apache.dubbo"
	}
	extraDependencies := ""
	if dependencyGroup == "com.alibaba" && target.version == "2.6.12" {
		extraDependencies = `    <dependency>
      <groupId>io.netty</groupId>
      <artifactId>netty-all</artifactId>
      <version>4.1.25.Final</version>
    </dependency>`
	}
	replacer := strings.NewReplacer(
		"@JAVA_RELEASE@", strconv.Itoa(target.jdk),
		"@VERSION@", target.version,
		"@BOOT_VERSION@", target.bootVersion,
		"@GATEWAY_ARTIFACT@", gatewayArtifact,
		"@DEPENDENCY_GROUP@", dependencyGroup,
		"@EXTRA_DEPENDENCIES@", extraDependencies,
	)
	pomXML := []byte(replacer.Replace(string(pomRaw)))
	settingsXML := bytes.ReplaceAll(settingsRaw, []byte("@MAVEN_REPO_URL@"), []byte(mavenRepoURL))
	mavenImage := fmt.Sprintf("maven:3.9.11-eclipse-temurin-%d", target.jdk)
	sum := sha256.Sum256(append(append(append([]byte(mavenImage), pomXML...), fixtureRaw...), httpRaw...))
	artifactJar := target.server + "-extended-fixture-1.jar"
	outputJar := fmt.Sprintf("%s-%x.jar", target.server, sum[:12])
	return extendedMatrixBuildSpec{
		mavenImage:  mavenImage,
		pomXML:      pomXML,
		settingsXML: settingsXML,
		fixtureName: fixtureFile,
		fixtureSrc:  fixtureRaw,
		httpSrc:     httpRaw,
		artifactJar: artifactJar,
		outputJar:   outputJar,
	}, nil
}

func extendedMatrixBuildScript(spec extendedMatrixBuildSpec) string {
	return fmt.Sprintf(`set -eu
OUT="/opt/matrix/out/%s"
if [ -s "$OUT" ]; then exit 0; fi
mkdir -p /opt/matrix/src/main/java /opt/matrix/out
cp /tmp/matrix-pom.xml /opt/matrix/pom.xml
cp /tmp/matrix-settings.xml /opt/matrix/settings.xml
cp /tmp/matrix-fixture.java /opt/matrix/src/main/java/%s
cp /tmp/matrix-http.java /opt/matrix/src/main/java/MatrixHttp.java
cd /opt/matrix
export MAVEN_OPTS="-XX:TieredStopAtLevel=1 -Xmx512m"
for attempt in 1 2 3 4 5; do
  mvn --batch-mode --no-transfer-progress --settings /opt/matrix/settings.xml \
    -U \
    -Dmaven.test.skip=true \
    -Daether.connector.basic.threads=8 \
    -Daether.connector.connectTimeout=10000 \
    -Daether.connector.requestTimeout=20000 \
    -Daether.connector.http.retryHandler.count=3 \
    -Daether.connector.http.retryHandler.requestSentEnabled=true \
    -Daether.connector.smartChecksums=false \
    -Daether.persistedChecksums=false \
    -Daether.syncContext.named.factory=file-lock \
    -Daether.syncContext.named.nameMapper=file-gav \
    -Daether.syncContext.named.time=120 \
    package && break
  test "$attempt" = 5 && exit 1
done
TMP="$OUT.tmp.$$"
cp "/opt/matrix/target/%s" "$TMP"
mv -f "$TMP" "$OUT"
`, spec.outputJar, spec.fixtureName, spec.artifactJar)
}

func buildExtendedMatrixArtifact(
	t *testing.T,
	ctx context.Context,
	target extendedMatrixTarget,
	spec extendedMatrixBuildSpec,
) error {
	t.Helper()
	builder, err := runContainerWithRetry(ctx, spec.mavenImage,
		testcontainers.WithLogger(tclog.TestLogger(t)),
		testcontainers.WithImagePlatform("linux/amd64"),
		testcontainers.WithLabels(map[string]string{"org.noone.test.scope": "java-extended-matrix-builder"}),
		testcontainers.WithFiles(
			testcontainers.ContainerFile{Reader: bytes.NewReader(spec.pomXML), ContainerFilePath: "/tmp/matrix-pom.xml", FileMode: 0o600},
			testcontainers.ContainerFile{Reader: bytes.NewReader(spec.settingsXML), ContainerFilePath: "/tmp/matrix-settings.xml", FileMode: 0o600},
			testcontainers.ContainerFile{Reader: bytes.NewReader(spec.fixtureSrc), ContainerFilePath: "/tmp/matrix-fixture.java", FileMode: 0o600},
			testcontainers.ContainerFile{Reader: bytes.NewReader(spec.httpSrc), ContainerFilePath: "/tmp/matrix-http.java", FileMode: 0o600},
		),
		testcontainers.WithHostConfigModifier(func(hc *container.HostConfig) {
			hc.Mounts = append(hc.Mounts,
				mount.Mount{Type: mount.TypeVolume, Source: extendedMatrixMavenCacheVolume, Target: "/root/.m2/repository"},
				mount.Mount{Type: mount.TypeVolume, Source: extendedMatrixArtifactVolume, Target: "/opt/matrix/out"},
			)
		}),
		testcontainers.WithCmd("sh", "-c", extendedMatrixBuildScript(spec)),
		testcontainers.WithWaitStrategy(wait.ForExit().WithExitTimeout(15*time.Minute)),
	)
	if builder != nil {
		defer func() { _ = testcontainers.TerminateContainer(builder) }()
	}
	if err != nil {
		return fmt.Errorf("build %s %s JDK %d: %w\n%s",
			target.server, target.version, target.jdk, err, readContainerLogs(builder))
	}
	state, err := builder.State(ctx)
	if err != nil {
		return fmt.Errorf("inspect builder state: %w", err)
	}
	if state.ExitCode != 0 {
		return fmt.Errorf("build %s %s JDK %d exited %d:\n%s",
			target.server, target.version, target.jdk, state.ExitCode, readContainerLogs(builder))
	}
	return nil
}

func ensureExtendedMatrixBaseImages(ctx context.Context, images ...string) error {
	seen := make(map[string]bool)
	for _, image := range images {
		if image == "" || seen[image] {
			continue
		}
		seen[image] = true
		if err := ensureSpringMatrixBaseImages(ctx, image); err != nil {
			return err
		}
	}
	return nil
}
