package integration_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"
	specs "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/testcontainers/testcontainers-go"
	tcexec "github.com/testcontainers/testcontainers-go/exec"
	tclog "github.com/testcontainers/testcontainers-go/log"
	"github.com/testcontainers/testcontainers-go/wait"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/diag"
	"noone/internal/javacontainer"
	"noone/internal/javagen"
)

const (
	springMatrixPort               = "8080/tcp"
	springMatrixConcurrency        = "NOONE_SPRING_MATRIX_CONCURRENCY"
	springMatrixFilterEnv          = "NOONE_SPRING_MATRIX_FILTER"
	springMatrixMavenRepoEnv       = "NOONE_SPRING_MATRIX_MAVEN_REPO"
	springMatrixDefaultMavenRepo   = "https://maven.aliyun.com/repository/central"
	springMatrixMavenCacheVolume   = "noone-spring-matrix-m2"
	springMatrixArtifactVolume     = "noone-spring-matrix-artifacts"
	springMatrixSelectionHelperEnv = "NOONE_SPRING_MATRIX_SELECTION_HELPER"
	springMatrixSelectionSuiteEnv  = "NOONE_SPRING_MATRIX_SELECTION_SUITE"
	springMatrixSelectionConcurEnv = "NOONE_SPRING_MATRIX_SELECTION_CONCURRENCY"
	springMatrixBusinessPath       = "/business"
	springMatrixGateValue          = "spring-matrix-gate"
	springMatrixTargetBaseTimeout  = 20 * time.Minute
	springMatrixPerComponentBuffer = 3 * time.Minute
)

type springMatrixTarget struct {
	frameworkVersion string
	jdk              int
	image            string
	servletAPI       string
	reactorNetty     string
	runtimeVersion   string
	framework        string
	container        string
	classMajor       int
	javaPrefix       string
	components       []string
}

var springMVCTargets = []springMatrixTarget{
	{frameworkVersion: "3.2.18.RELEASE", jdk: 8, image: "eclipse-temurin:8u472-b08-jdk", servletAPI: "javax.servlet 3.1", components: []string{"spring_interceptor", "spring_controller"}},
	{frameworkVersion: "4.0.9.RELEASE", jdk: 8, image: "eclipse-temurin:8u472-b08-jdk", servletAPI: "javax.servlet 3.1", components: []string{"spring_interceptor", "spring_controller"}},
	{frameworkVersion: "4.1.9.RELEASE", jdk: 8, image: "eclipse-temurin:8u472-b08-jdk", servletAPI: "javax.servlet 3.1", components: []string{"spring_interceptor", "spring_controller"}},
	{frameworkVersion: "4.2.9.RELEASE", jdk: 8, image: "eclipse-temurin:8u472-b08-jdk", servletAPI: "javax.servlet 3.1", components: []string{"spring_interceptor", "spring_controller"}},
	{frameworkVersion: "4.3.30.RELEASE", jdk: 8, image: "eclipse-temurin:8u472-b08-jdk", servletAPI: "javax.servlet 3.1", components: []string{"spring_interceptor", "spring_controller"}},
	{frameworkVersion: "5.0.20.RELEASE", jdk: 8, image: "eclipse-temurin:8u472-b08-jdk", servletAPI: "javax.servlet 3.1", components: []string{"spring_interceptor", "spring_controller"}},
	{frameworkVersion: "5.1.20.RELEASE", jdk: 8, image: "eclipse-temurin:8u472-b08-jdk", servletAPI: "javax.servlet 4.0", components: []string{"spring_interceptor", "spring_controller"}},
	{frameworkVersion: "5.2.25.RELEASE", jdk: 8, image: "eclipse-temurin:8u472-b08-jdk", servletAPI: "javax.servlet 4.0", components: []string{"spring_interceptor", "spring_controller"}},
	{frameworkVersion: "5.3.39", jdk: 8, image: "eclipse-temurin:8u472-b08-jdk", servletAPI: "javax.servlet 4.0", components: []string{"spring_interceptor", "spring_controller"}},
	{frameworkVersion: "6.0.23", jdk: 17, image: "eclipse-temurin:17.0.17_10-jdk", servletAPI: "jakarta.servlet 5.0", components: []string{"spring_jakarta_interceptor", "spring_jakarta_controller"}},
	{frameworkVersion: "6.1.21", jdk: 17, image: "eclipse-temurin:17.0.17_10-jdk", servletAPI: "jakarta.servlet 6.0", components: []string{"spring_jakarta_interceptor", "spring_jakarta_controller"}},
	{frameworkVersion: "6.2.19", jdk: 17, image: "eclipse-temurin:17.0.17_10-jdk", servletAPI: "jakarta.servlet 6.0", components: []string{"spring_jakarta_interceptor", "spring_jakarta_controller"}},
	{frameworkVersion: "7.0.11", jdk: 17, image: "eclipse-temurin:17.0.17_10-jdk", servletAPI: "jakarta.servlet 6.1", components: []string{"spring_jakarta_interceptor", "spring_jakarta_controller"}},
	{frameworkVersion: "7.1.0", jdk: 17, image: "eclipse-temurin:17.0.17_10-jdk", servletAPI: "jakarta.servlet 6.1", components: []string{"spring_jakarta_interceptor", "spring_jakarta_controller"}},
}

var springWebFluxTargets = []springMatrixTarget{
	{frameworkVersion: "5.0.20.RELEASE", jdk: 8, image: "eclipse-temurin:8u472-b08-jdk", runtimeVersion: "2.0.9.RELEASE", reactorNetty: "0.7.15.RELEASE", components: []string{"spring_webflux_filter", "spring_webflux_netty_handler", "spring_webflux_handler_method", "spring_webflux_handler_function"}},
	{frameworkVersion: "5.1.20.RELEASE", jdk: 8, image: "eclipse-temurin:8u472-b08-jdk", runtimeVersion: "2.1.18.RELEASE", reactorNetty: "0.8.22.RELEASE", components: []string{"spring_webflux_filter", "spring_webflux_netty_handler", "spring_webflux_handler_method", "spring_webflux_handler_function"}},
	{frameworkVersion: "5.2.25.RELEASE", jdk: 8, image: "eclipse-temurin:8u472-b08-jdk", runtimeVersion: "2.2.13.RELEASE", reactorNetty: "0.9.16.RELEASE", components: []string{"spring_webflux_filter", "spring_webflux_netty_handler", "spring_webflux_handler_method", "spring_webflux_handler_function"}},
	{frameworkVersion: "5.3.39", jdk: 8, image: "eclipse-temurin:8u472-b08-jdk", runtimeVersion: "2.7.18", reactorNetty: "1.0.39", components: []string{"spring_webflux_filter", "spring_webflux_netty_handler", "spring_webflux_handler_method", "spring_webflux_handler_function"}},
	{frameworkVersion: "6.0.23", jdk: 17, image: "eclipse-temurin:17.0.17_10-jdk", runtimeVersion: "3.0.13", reactorNetty: "1.1.13", components: []string{"spring_webflux_filter", "spring_webflux_netty_handler", "spring_webflux_handler_method", "spring_webflux_handler_function"}},
	{frameworkVersion: "6.1.21", jdk: 17, image: "eclipse-temurin:17.0.17_10-jdk", runtimeVersion: "3.1.12", reactorNetty: "1.1.19", components: []string{"spring_webflux_filter", "spring_webflux_netty_handler", "spring_webflux_handler_method", "spring_webflux_handler_function"}},
	{frameworkVersion: "6.2.19", jdk: 17, image: "eclipse-temurin:17.0.17_10-jdk", runtimeVersion: "3.2.12", reactorNetty: "1.1.24", components: []string{"spring_webflux_filter", "spring_webflux_netty_handler", "spring_webflux_handler_method", "spring_webflux_handler_function"}},
	{frameworkVersion: "7.0.11", jdk: 17, image: "eclipse-temurin:17.0.17_10-jdk", runtimeVersion: "4.0.10", reactorNetty: "1.3.9", components: []string{"spring_webflux_filter", "spring_webflux_netty_handler", "spring_webflux_handler_method", "spring_webflux_handler_function"}},
	{frameworkVersion: "7.1.0", jdk: 17, image: "eclipse-temurin:17.0.17_10-jdk", runtimeVersion: "4.2.0", reactorNetty: "1.4.0", components: []string{"spring_webflux_filter", "spring_webflux_netty_handler", "spring_webflux_handler_method", "spring_webflux_handler_function"}},
}

func TestSpringMVCMatrix(t *testing.T) {
	runSpringMatrix(t, "spring_mvc", springMVCTargets)
}

func TestSpringWebFluxMatrix(t *testing.T) {
	runSpringMatrix(t, "spring_webflux", springWebFluxTargets)
}

type springMatrixTargetRun struct {
	name       string
	target     springMatrixTarget
	components []string
}

func springMatrixTargetName(containerName string, target springMatrixTarget) string {
	if target.runtimeVersion != "" && containerName == "spring_webflux" {
		return fmt.Sprintf("spring-%s-jdk%d-boot-%s-reactor-netty-%s", target.frameworkVersion, target.jdk, target.runtimeVersion, target.reactorNetty)
	}
	return fmt.Sprintf("spring-%s-jdk%d-%s", target.frameworkVersion, target.jdk, strings.ReplaceAll(target.servletAPI, " ", "_"))
}

func buildSpringMatrixTargetRuns(containerName string, targets []springMatrixTarget, filter string) []springMatrixTargetRun {
	normalizedFilter := strings.ReplaceAll(strings.TrimSpace(filter), " ", "_")
	runs := make([]springMatrixTargetRun, 0, len(targets))
	for _, target := range targets {
		targetName := springMatrixTargetName(containerName, target)
		matched := make([]string, 0, len(target.components))
		for _, component := range target.components {
			legacyName := targetName + "-" + component
			nestedName := targetName + "/" + component
			if normalizedFilter != "" && !strings.Contains(legacyName, normalizedFilter) && !strings.Contains(nestedName, normalizedFilter) {
				continue
			}
			matched = append(matched, component)
		}
		if len(matched) == 0 {
			continue
		}
		runs = append(runs, springMatrixTargetRun{
			name:       targetName,
			target:     target,
			components: matched,
		})
	}
	return runs
}

func currentGoTestRunFlag() string {
	f := flag.Lookup("test.run")
	if f == nil {
		return ""
	}
	return f.Value.String()
}

func springMatrixTargetTimeout(componentCount int) time.Duration {
	if componentCount <= 1 {
		return springMatrixTargetBaseTimeout
	}
	return springMatrixTargetBaseTimeout + time.Duration(componentCount-1)*springMatrixPerComponentBuffer
}

func springMatrixGateValueFor(component string) string {
	return springMatrixGateValue + "-" + component
}

func springMatrixClassName(component string) string {
	return "NoOneSpringMatrixAdapter_" + component
}

func springMatrixURLPattern(component string) string {
	switch component {
	case "spring_controller", "spring_jakarta_controller":
		return "/noone-controller"
	case "spring_webflux_handler_method":
		return "/noone-handler-method"
	case "spring_webflux_handler_function":
		return "/noone-handler-function"
	default:
		return "/noone"
	}
}

func springMatrixEndpointPath(component string) string {
	if component == "spring_webflux_filter" || component == "spring_webflux_netty_handler" {
		return springMatrixBusinessPath
	}
	return springMatrixURLPattern(component)
}

func executeSpringMatrixRuns(
	t *testing.T,
	runs []springMatrixTargetRun,
	concurrency int,
	filter string,
	prepareTarget func(targetT *testing.T, ctx context.Context, run springMatrixTargetRun) (func(t *testing.T, component string), error),
) {
	t.Helper()
	if concurrency < 1 {
		concurrency = 1
	}
	sem := make(chan struct{}, concurrency)
	var executedComponents atomic.Int64
	t.Cleanup(func() {
		if t.Failed() || t.Skipped() {
			return
		}
		if executedComponents.Load() == 0 {
			t.Fatalf(
				"no Spring matrix component subtests executed (filter=%q, -run=%q); subtests are grouped as <target>/<component>, migrate legacy -run '<Test>/<target>-<component>' to -run '<Test>/<target>/<component>' or use %s",
				filter,
				currentGoTestRunFlag(),
				springMatrixFilterEnv,
			)
		}
	})
	for _, run := range runs {
		t.Run(run.name, func(targetT *testing.T) {
			if concurrency > 1 {
				targetT.Parallel()
			}
			var (
				initialized bool
				runCase     func(t *testing.T, component string)
				initErr     error
			)
			// Start the container only when at least one leaf component matches -run so
			// mismatched component filters fail fast without building unused images.
			ensureTarget := func() (func(t *testing.T, component string), error) {
				if initialized {
					return runCase, initErr
				}
				initialized = true
				sem <- struct{}{}
				targetT.Cleanup(func() { <-sem })
				ctx, cancel := context.WithTimeout(context.Background(), springMatrixTargetTimeout(len(run.components)))
				targetT.Cleanup(cancel)
				runCase, initErr = prepareTarget(targetT, ctx, run)
				return runCase, initErr
			}
			for _, component := range run.components {
				targetT.Run(component, func(subT *testing.T) {
					executedComponents.Add(1)
					caseRunner, err := ensureTarget()
					if err != nil {
						subT.Fatalf("prepare Spring matrix target %s: %v", run.name, err)
					}
					caseRunner(subT, component)
				})
			}
		})
	}
}

func runSpringMatrix(t *testing.T, containerName string, targets []springMatrixTarget) {
	t.Helper()
	javaMatrixRequireDocker(t)
	javaMatrixRequireJavaGen(t)
	concurrency := javaMatrixConcurrency(t, springMatrixConcurrency)
	filter := strings.TrimSpace(os.Getenv(springMatrixFilterEnv))
	runs := buildSpringMatrixTargetRuns(containerName, targets, filter)
	if len(runs) == 0 {
		t.Fatalf("no Spring matrix cases match %s=%q", springMatrixFilterEnv, filter)
	}
	var maxTargetTimeout time.Duration
	for _, run := range runs {
		maxTargetTimeout = max(maxTargetTimeout, springMatrixTargetTimeout(len(run.components)))
	}
	requireContainerMatrixTimeoutBudget(t, maxTargetTimeout)
	executeSpringMatrixRuns(t, runs, concurrency, filter, func(targetT *testing.T, ctx context.Context, run springMatrixTargetRun) (func(t *testing.T, component string), error) {
		target := springNormalizeTarget(containerName, run.target)
		ctr, err := startSpringMatrixContainer(targetT, ctx, target)
		if err != nil {
			return nil, err
		}
		if err := assertSpringRuntimeVersions(targetT, ctx, ctr, target); err != nil {
			return nil, err
		}
		targetT.Logf("container logs after startup: %s", readContainerLogs(ctr.DockerContainer))
		return func(t *testing.T, component string) {
			runSpringMatrixCase(t, ctx, ctr, target, component)
		}, nil
	})
}

func springNormalizeTarget(containerName string, target springMatrixTarget) springMatrixTarget {
	target.container = containerName
	target.javaPrefix = fmt.Sprintf("%d.", target.jdk)
	target.classMajor = 44 + target.jdk
	if target.jdk == 8 {
		target.javaPrefix = "1.8."
		target.classMajor = 52
	}
	if containerName == "spring_webflux" {
		target.framework = "spring-webflux"
		target.servletAPI = "webflux"
		return target
	}
	target.framework = "spring-mvc"
	target.runtimeVersion = "9.0.98"
	if target.frameworkVersion[0] < '5' {
		target.runtimeVersion = "8.5.100"
	}
	if target.jdk >= 17 {
		target.runtimeVersion = "10.1.44"
	}
	if target.frameworkVersion[0] >= '7' {
		target.runtimeVersion = "11.0.18"
	}
	return target
}

func runSpringMatrixCase(t *testing.T, ctx context.Context, ctr *springContainer, target springMatrixTarget, component string) {
	t.Helper()
	env := newTestEnv(t)
	gateValue := springMatrixGateValueFor(component)
	site, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
		Name:          "Spring " + target.frameworkVersion + " " + component,
		Runtime:       "java",
		CustomHeaders: map[string]string{javaMatrixGateHeader: gateValue},
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	opts := javagen.JavaOptions{
		Container:    target.container,
		Component:    component,
		TargetJDK:    target.jdk,
		ClassName:    springMatrixClassName(component),
		Packer:       "class",
		URLPattern:   springMatrixURLPattern(component),
		TrafficMatch: &javagen.TrafficMatch{Mode: "header", Name: javaMatrixGateHeader, Value: gateValue},
	}
	gen, err := env.svc.GenerateScriptWithRequest(ctx, app.AdminActor(), site.ID, app.GenerateScriptRequest{JavaOptions: &opts})
	if err != nil {
		t.Fatalf("GenerateScriptWithRequest: %v", err)
	}
	if len(gen.Artifacts) != 1 || gen.Artifacts[0].Encoding != "base64" {
		t.Fatalf("class packer artifacts: %+v", gen.Artifacts)
	}
	injector, err := base64.StdEncoding.DecodeString(gen.Artifacts[0].Content)
	if err != nil {
		t.Fatalf("decode injector: %v", err)
	}
	if err := ctr.CopyToContainer(ctx, injector, "/tmp/noone-spring-injector.class", 0o600); err != nil {
		t.Fatalf("copy injector: %v", err)
	}
	removeInjector := func() {
		c := &javaMatrixContainer{ctr: ctr.DockerContainer}
		c.removeFile("/tmp/noone-spring-injector.class")
	}
	defer removeInjector()
	assertSpringBusinessOK(t, ctr.baseURL+springMatrixBusinessPath)
	logOffset := len(readContainerLogs(ctr.DockerContainer))
	assertSpringInjectorRegistered(t, ctr, component, logOffset)
	assertSpringBusinessOK(t, ctr.baseURL+springMatrixBusinessPath)
	if target.container == "spring_mvc" && (component == "spring_interceptor" || component == "spring_jakarta_interceptor") {
		assertSpringPostBusinessOK(t, ctr.baseURL+"/business")
	}
	endpoint := ctr.baseURL + springMatrixEndpointPath(component)
	if _, err := env.svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &endpoint}); err != nil {
		t.Fatalf("UpdateSite: %v", err)
	}
	result, err := env.svc.ConnectSite(ctx, app.AdminActor(), site.ID)
	if err != nil {
		t.Fatalf("ConnectSite %s: %v\n%s", endpoint, err, readContainerLogs(ctr.DockerContainer))
	}
	assertSpringConnected(t, ctx, env, site.ID, target, result)
	assertSpringJavaContainer(t, ctx, env, ctr, site.ID, target, component)
	assertSpringStream(t, ctx, env, site.ID, target)
}

func expectedSpringComponentType(component string) string {
	switch component {
	case "spring_interceptor", "spring_jakarta_interceptor":
		return "interceptor"
	case "spring_controller", "spring_jakarta_controller":
		return "controller"
	case "spring_webflux_filter":
		return "webflux_filter"
	case "spring_webflux_handler_method":
		return "webflux_handler_method"
	case "spring_webflux_handler_function":
		return "webflux_handler_function"
	case "spring_webflux_netty_handler":
		return "netty_handler"
	default:
		return component
	}
}

func assertSpringJavaContainer(t *testing.T, ctx context.Context, env *testEnv, ctr *springContainer, siteID string, target springMatrixTarget, component string) {
	t.Helper()
	actor := app.AdminActor()
	wantPrimaryVariant := "java5-tomcat"
	if target.container == "spring_webflux" {
		wantPrimaryVariant = "java5-spring-webflux"
	}
	pluginsResp, err := env.svc.ListSitePlugins(ctx, actor, siteID)
	if err != nil {
		t.Fatalf("ListSitePlugins(Spring %s): %v", target.container, err)
	}
	for _, b := range pluginsResp.Builtins {
		if javacontainer.IsInternalPluginID(b.PluginID) {
			t.Fatalf("ListSitePlugins leaked internal java.container plugin %q", b.PluginID)
		}
		if b.PluginID == assets.PluginIDJavaContainer && b.Variant != wantPrimaryVariant {
			t.Fatalf("Spring %s java.container variant = %q, want %q", target.container, b.Variant, wantPrimaryVariant)
		}
	}

	snap, err := env.svc.InspectJavaContainer(ctx, actor, siteID, javacontainer.InspectRequest{})
	if err != nil {
		t.Fatalf("InspectJavaContainer(Spring %s %s %s): %v", target.container, target.frameworkVersion, component, err)
	}

	wantActiveType := expectedSpringComponentType(component)
	wantActiveClass := springMatrixClassName(component)

	if target.container == "spring_webflux" {
		if snap.ContainerType != "spring_webflux" || len(snap.Contexts) == 0 {
			t.Fatalf("unexpected Spring WebFlux snapshot: type=%q summary=%+v", snap.ContainerType, snap.Summary)
		}
		hasFixtureMethod := false
		hasFixtureFunction := false
		for _, comp := range snap.Components {
			if comp.Type == "webflux_handler_method" && strings.Contains(comp.Name, "businessPost") {
				hasFixtureMethod = true
			}
			if comp.Type == "webflux_handler_function" && slices.Contains(comp.URLPatterns, "/business") {
				hasFixtureFunction = true
			}
		}
		if !hasFixtureMethod || !hasFixtureFunction {
			t.Fatalf("Spring WebFlux snapshot missing fixture handler_method/handler_function: %+v", snap.Components)
		}
	} else {
		if snap.ContainerType != "tomcat" || len(snap.Contexts) == 0 || snap.Summary.ServletCount == 0 {
			t.Fatalf("unexpected Spring MVC embedded Tomcat snapshot: type=%q summary=%+v", snap.ContainerType, snap.Summary)
		}
		hasFixtureController := false
		for _, comp := range snap.Components {
			if comp.Type == "controller" && strings.Contains(comp.ClassName, "BusinessController") && !comp.Suspicious {
				hasFixtureController = true
				break
			}
		}
		if !hasFixtureController {
			t.Fatalf("Spring MVC multi-layer snapshot missing clean BusinessController#noone: %+v", snap.Components)
		}
	}

	var activeComp *javacontainer.ComponentEntry
	for i := range snap.Components {
		comp := &snap.Components[i]
		if comp.Type == wantActiveType && comp.ActiveEndpoint &&
			(comp.ClassName == wantActiveClass || strings.HasPrefix(comp.ClassName, wantActiveClass) || strings.HasPrefix(comp.InstanceClass, wantActiveClass)) {
			activeComp = comp
			break
		}
	}
	if activeComp == nil {
		t.Fatalf("expected active injected %s (%s) with active_endpoint=true on Spring %s %s, got %+v",
			wantActiveType, wantActiveClass, target.container, target.frameworkVersion, snap.Components)
	}
	if !activeComp.Suspicious {
		t.Fatalf("expected memory-injected Spring %s %+v to carry suspicious indicators", wantActiveType, *activeComp)
	}

	_, err = env.svc.RemoveJavaComponent(ctx, actor, siteID, javacontainer.RemoveRequest{
		Type:        activeComp.Type,
		ContextPath: activeComp.ContextPath,
		Scope:       activeComp.Scope,
		Name:        activeComp.Name,
		ClassName:   activeComp.ClassName,
	})
	var jce *javacontainer.Error
	if !errors.As(err, &jce) || jce.Code != "cannot_remove_active_endpoint" {
		t.Fatalf("expected cannot_remove_active_endpoint removing active Spring %s %s, got %v", activeComp.Type, activeComp.Name, err)
	}

	// Inject a disposable secondary Spring component, confirm discovery, remove it live, and verify removal.
	disposableComp := "spring_interceptor"
	disposableType := "interceptor"
	if target.container == "spring_webflux" {
		disposableComp = "spring_webflux_filter"
		disposableType = "webflux_filter"
	} else if strings.HasPrefix(target.servletAPI, "jakarta.servlet") {
		disposableComp = "spring_jakarta_interceptor"
	}
	disposableClass := "NoOneDisposableSpring_" + component
	disposableGate := springMatrixGateValue + "-disposable-" + component
	disposableSite, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
		Name:          "Spring " + target.frameworkVersion + " disposable " + component,
		Runtime:       "java",
		CustomHeaders: map[string]string{javaMatrixGateHeader: disposableGate},
	})
	if err != nil {
		t.Fatalf("CreateSite(disposable Spring): %v", err)
	}
	dispGen, err := env.svc.GenerateScriptWithRequest(ctx, actor, disposableSite.ID, app.GenerateScriptRequest{
		JavaOptions: &javagen.JavaOptions{
			Container:    target.container,
			Component:    disposableComp,
			TargetJDK:    target.jdk,
			ClassName:    disposableClass,
			Packer:       "class",
			TrafficMatch: &javagen.TrafficMatch{Mode: "header", Name: javaMatrixGateHeader, Value: disposableGate},
		},
	})
	if err != nil {
		t.Fatalf("GenerateScriptWithRequest(disposable Spring %s): %v", disposableComp, err)
	}
	dispBytes, err := base64.StdEncoding.DecodeString(dispGen.Artifacts[0].Content)
	if err != nil {
		t.Fatalf("decode disposable Spring injector: %v", err)
	}
	if err := ctr.CopyToContainer(ctx, dispBytes, "/tmp/noone-spring-injector.class", 0o600); err != nil {
		t.Fatalf("copy disposable Spring injector: %v", err)
	}
	logOffset := len(readContainerLogs(ctr.DockerContainer))
	assertSpringInjectorRegistered(t, ctr, disposableComp, logOffset)

	afterInject, err := env.svc.InspectJavaContainer(ctx, actor, siteID, javacontainer.InspectRequest{})
	if err != nil {
		t.Fatalf("InspectJavaContainer(after disposable Spring inject): %v", err)
	}
	var injectedDisp *javacontainer.ComponentEntry
	for i := range afterInject.Components {
		comp := &afterInject.Components[i]
		if comp.Type == disposableType && (comp.ClassName == disposableClass || comp.InstanceClass == disposableClass) {
			injectedDisp = comp
			break
		}
	}
	if injectedDisp == nil {
		t.Fatalf("expected disposable %s (%s) in Spring snapshot, got %+v", disposableType, disposableClass, afterInject.Components)
	}
	if injectedDisp.ActiveEndpoint || !injectedDisp.Suspicious {
		t.Fatalf("unexpected flags on disposable Spring component: %+v", *injectedDisp)
	}

	remRes, err := env.svc.RemoveJavaComponent(ctx, actor, siteID, javacontainer.RemoveRequest{
		Type:        injectedDisp.Type,
		ContextPath: injectedDisp.ContextPath,
		Scope:       injectedDisp.Scope,
		Name:        injectedDisp.Name,
		ClassName:   injectedDisp.ClassName,
	})
	if err != nil || !remRes.Removed {
		t.Fatalf("RemoveJavaComponent(disposable Spring %s): res=%+v err=%v", disposableClass, remRes, err)
	}

	afterRemove, err := env.svc.InspectJavaContainer(ctx, actor, siteID, javacontainer.InspectRequest{})
	if err != nil {
		t.Fatalf("InspectJavaContainer(after disposable Spring remove): %v", err)
	}
	for _, comp := range afterRemove.Components {
		if comp.Type == disposableType && (comp.ClassName == disposableClass || comp.InstanceClass == disposableClass) {
			t.Fatalf("disposable Spring %s (%s) still present after live removal", disposableType, disposableClass)
		}
	}
}

func assertSpringRuntimeVersions(t *testing.T, ctx context.Context, ctr *springContainer, target springMatrixTarget) error {
	t.Helper()
	exitCode, output, err := ctr.Exec(ctx, []string{"java", "-version"}, tcexec.Multiplexed())
	if err != nil {
		return fmt.Errorf("inspect Java runtime: %w", err)
	}
	var raw bytes.Buffer
	if _, err := io.Copy(&raw, output); err != nil {
		return fmt.Errorf("read Java runtime: %w", err)
	}
	if exitCode != 0 || !strings.Contains(raw.String(), `"`+target.javaPrefix) {
		return fmt.Errorf("actual Java runtime does not match JDK %d: exit=%d\n%s", target.jdk, exitCode, raw.String())
	}
	exitCode, output, err = ctr.Exec(ctx, []string{"jar", "tf", "/opt/noone-spring/app.jar"}, tcexec.Multiplexed())
	if err != nil {
		return fmt.Errorf("inspect application dependencies: %w", err)
	}
	var entries bytes.Buffer
	if _, err := io.Copy(&entries, output); err != nil {
		return fmt.Errorf("read application dependencies: %w", err)
	}
	dependencies := entries.String()
	if target.container != "spring_webflux" {
		manifestReader, err := ctr.CopyFileFromContainer(ctx, "/opt/noone-spring/app.jar")
		if err != nil {
			return fmt.Errorf("inspect Spring MVC application: %w", err)
		}
		applicationBytes, err := io.ReadAll(manifestReader)
		_ = manifestReader.Close()
		if err != nil {
			return fmt.Errorf("read Spring MVC application: %w", err)
		}
		application, err := zip.NewReader(bytes.NewReader(applicationBytes), int64(len(applicationBytes)))
		if err != nil {
			return fmt.Errorf("open Spring MVC application: %w", err)
		}
		manifestFile, err := application.Open("META-INF/MANIFEST.MF")
		if err != nil {
			return fmt.Errorf("open Spring MVC manifest: %w", err)
		}
		manifest, err := io.ReadAll(manifestFile)
		_ = manifestFile.Close()
		if err != nil {
			return fmt.Errorf("read Spring MVC manifest: %w", err)
		}
		if !strings.Contains(string(manifest), "Spring-Version: "+target.frameworkVersion) ||
			!strings.Contains(string(manifest), "Tomcat-Version: "+target.runtimeVersion) {
			return fmt.Errorf("Spring MVC manifest versions do not match %s/%s:\n%s", target.frameworkVersion, target.runtimeVersion, manifest)
		}
		t.Logf("actual runtime: JDK %d, Spring %s, Tomcat %s", target.jdk, target.frameworkVersion, target.runtimeVersion)
		return nil
	}
	for _, artifact := range []string{
		"spring-core-" + target.frameworkVersion + ".jar",
		"spring-webflux-" + target.frameworkVersion + ".jar",
		"spring-boot-" + target.runtimeVersion + ".jar",
	} {
		if !strings.Contains(dependencies, artifact) {
			return fmt.Errorf("actual dependency %s is missing from Spring WebFlux %s/%s: exit=%d\n%s", artifact, target.frameworkVersion, target.runtimeVersion, exitCode, dependencies)
		}
	}
	reactorNetty := "reactor-netty-" + target.reactorNetty + ".jar"
	if !strings.Contains(dependencies, reactorNetty) {
		reactorNetty = "reactor-netty-core-" + target.reactorNetty + ".jar"
	}
	if !strings.Contains(dependencies, reactorNetty) {
		return fmt.Errorf("actual Reactor Netty %s is missing: exit=%d\n%s", target.reactorNetty, exitCode, dependencies)
	}
	t.Logf("actual runtime: JDK %d, Spring %s, Boot %s, Reactor Netty %s", target.jdk, target.frameworkVersion, target.runtimeVersion, target.reactorNetty)
	return nil
}

func assertSpringInjectorRegistered(t *testing.T, ctr *springContainer, component string, logOffset int) {
	t.Helper()
	response, err := http.Get(ctr.baseURL + "/inject")
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("injector response: %s", body)
	logs := readContainerLogs(ctr.DockerContainer)
	delta := logs
	if logOffset >= 0 && logOffset <= len(logs) {
		delta = logs[logOffset:]
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("%s injector returned HTTP %d: response=%s\n%s", component, response.StatusCode, body, delta)
	}
	if strings.Contains(delta, "Exception") || strings.Contains(delta, "context not found") || strings.Contains(delta, "failed") {
		t.Fatalf("injector registration failed:\n%s", delta)
	}
}

func assertSpringConnected(t *testing.T, ctx context.Context, env *testEnv, siteID string, target springMatrixTarget, result *app.ConnectResult) {
	t.Helper()
	if !result.AutoCollected || result.InitialSnapshot == nil {
		t.Fatalf("initial diagnostics missing: auto_collected=%v error=%s", result.AutoCollected, result.AutoCollectErr)
	}
	var snapshot diag.SysInfoSnapshot
	t.Logf("initial diagnostic snapshot: %s", result.InitialSnapshot.BodyJSON)
	if err := json.Unmarshal([]byte(result.InitialSnapshot.BodyJSON), &snapshot); err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	actualMajor := target.classMajor
	expectedContainer := "Apache Tomcat"
	if target.container == "spring_webflux" {
		expectedContainer = "Reactor Netty"
	}
	if snapshot.Runtime.Container == nil || *snapshot.Runtime.Container != expectedContainer {
		t.Fatalf("container = %v, want %s", snapshot.Runtime.Container, expectedContainer)
	}
	if snapshot.Runtime.Framework != target.framework {
		t.Fatalf("framework = %q, want %q", snapshot.Runtime.Framework, target.framework)
	}
	if snapshot.Runtime.Language != "java" || !strings.HasPrefix(snapshot.Runtime.LanguageVersion, target.javaPrefix) {
		t.Fatalf("runtime = %q %q, want Java %q", snapshot.Runtime.Language, snapshot.Runtime.LanguageVersion, target.javaPrefix)
	}
	if !strings.HasPrefix(snapshot.Properties["java.version"], target.javaPrefix) {
		t.Fatalf("properties[java.version] = %q, want %q", snapshot.Properties["java.version"], target.javaPrefix)
	}
	jvm := snapshot.Runtime.Details.JVM
	expectedServletAPI := "javax.servlet"
	if strings.HasPrefix(target.servletAPI, "jakarta.servlet") {
		expectedServletAPI = "jakarta.servlet"
	}
	if target.container == "spring_webflux" {
		expectedServletAPI = "none"
	}
	if jvm == nil || jvm.ServletAPI == nil || *jvm.ServletAPI != expectedServletAPI || jvm.ClassVersion == nil || !strings.HasPrefix(*jvm.ClassVersion, fmt.Sprintf("%d.", actualMajor)) {
		t.Fatalf("jvm diagnostics = %+v, want servlet_api=%s class_major=%d", jvm, expectedServletAPI, actualMajor)
	}
	if target.container == "spring_webflux" && snapshot.Runtime.SAPIOrHost != "webflux" {
		t.Fatalf("sapi_or_host = %q, want webflux", snapshot.Runtime.SAPIOrHost)
	}
	if target.container == "spring_mvc" && expectedServletAPI == "javax.servlet" && snapshot.Runtime.SAPIOrHost != "servlet-javax" {
		t.Fatalf("sapi_or_host = %q, want servlet-javax", snapshot.Runtime.SAPIOrHost)
	}
	if target.container == "spring_mvc" && expectedServletAPI == "jakarta.servlet" && snapshot.Runtime.SAPIOrHost != "servlet-jakarta" {
		t.Fatalf("sapi_or_host = %q, want servlet-jakarta", snapshot.Runtime.SAPIOrHost)
	}
	stored, err := env.svc.GetSnapshot(ctx, siteID, result.InitialSnapshot.RunID)
	if err != nil || stored.Runtime != "java" || stored.SummaryText == "" {
		t.Fatalf("persisted snapshot: stored=%+v err=%v", stored, err)
	}
	runtime, err := env.svc.CheckConnection(ctx, app.AdminActor(), siteID)
	if err != nil || !strings.HasPrefix(runtime, "java ") {
		t.Fatalf("CheckConnection: runtime=%q err=%v", runtime, err)
	}
}

func assertSpringStream(t *testing.T, ctx context.Context, env *testEnv, siteID string, target springMatrixTarget) {
	t.Helper()
	if target.container != "spring_webflux" {
		return
	}
	site, err := env.svc.GetSite(ctx, siteID)
	if err != nil {
		t.Fatalf("GetSite: %v", err)
	}
	if site.Capabilities == nil || !site.Capabilities.Capabilities.WebSocketUpgrade {
		t.Fatalf("WebFlux WebSocket capability missing: %+v", site.Capabilities)
	}
	upgraded, err := env.svc.UpgradeSiteTransport(ctx, app.AdminActor(), siteID, "websocket")
	if err != nil || upgraded.ActiveTransport != "websocket" {
		t.Fatalf("UpgradeSiteTransport: result=%+v err=%v", upgraded, err)
	}
	runtime, err := env.svc.CheckConnection(ctx, app.AdminActor(), siteID)
	if err != nil || !strings.HasPrefix(runtime, "java ") {
		t.Fatalf("CheckConnection over WebSocket: runtime=%q err=%v", runtime, err)
	}
	snapshot, _, err := env.svc.CollectSnapshot(ctx, app.AdminActor(), siteID, "spring-webflux-"+target.frameworkVersion)
	if err != nil || snapshot == nil || snapshot.SummaryText == "" {
		t.Fatalf("CollectSnapshot over WebSocket: snapshot=%+v err=%v", snapshot, err)
	}
	stored, err := env.svc.GetSnapshot(ctx, siteID, snapshot.RunID)
	if err != nil || stored.SummaryText == "" {
		t.Fatalf("GetSnapshot over WebSocket: snapshot=%+v err=%v", stored, err)
	}
	downgraded, err := env.svc.DowngradeSiteTransport(ctx, app.AdminActor(), siteID)
	if err != nil || downgraded.ActiveTransport != "unary_http" {
		t.Fatalf("DowngradeSiteTransport: result=%+v err=%v", downgraded, err)
	}
	runtime, err = env.svc.CheckConnection(ctx, app.AdminActor(), siteID)
	if err != nil || !strings.HasPrefix(runtime, "java ") {
		t.Fatalf("CheckConnection after downgrade: runtime=%q err=%v", runtime, err)
	}
}

type springContainer struct {
	*testcontainers.DockerContainer
	baseURL string
}

type springMatrixBuildSpec struct {
	mavenImage  string
	pomXML      []byte
	settingsXML []byte
	fixtureName string
	fixtureSrc  []byte
	artifactJar string
	outputJar   string
}

func prepareSpringMatrixBuildSpec(root string, target springMatrixTarget, mavenRepoURL string) (springMatrixBuildSpec, error) {
	servletAPI := "javax.servlet"
	if strings.HasPrefix(target.servletAPI, "jakarta.servlet") {
		servletAPI = "jakarta.servlet"
	}
	javaMajor := target.jdk
	if target.frameworkVersion[0] < '5' {
		javaMajor = 6
	} else if target.frameworkVersion[0] == '5' {
		javaMajor = 8
	}
	pomFile := "SpringMvcPom.xml"
	fixtureName := "SpringMvcFixture.java"
	artifactJar := "spring-mvc-fixture-1.jar"
	if target.container == "spring_webflux" {
		pomFile = "SpringWebFluxPom.xml"
		fixtureName = "SpringWebFluxFixture.java"
		artifactJar = "spring-webflux-fixture-1.jar"
	}
	pomRaw, err := os.ReadFile(filepath.Join(root, pomFile))
	if err != nil {
		return springMatrixBuildSpec{}, err
	}
	fixtureRaw, err := os.ReadFile(filepath.Join(root, fixtureName))
	if err != nil {
		return springMatrixBuildSpec{}, err
	}
	settingsRaw, err := os.ReadFile(filepath.Join(root, "maven-settings.xml"))
	if err != nil {
		return springMatrixBuildSpec{}, err
	}
	reactorGroup, reactorArtifact := "io.projectreactor.netty", "reactor-netty-http"
	if strings.HasPrefix(target.reactorNetty, "0.") {
		reactorArtifact = "reactor-netty"
		if strings.HasPrefix(target.reactorNetty, "0.7.") {
			reactorGroup = "io.projectreactor.ipc"
		}
	}
	pomReplacer := strings.NewReplacer(
		"@SPRING_VERSION@", target.frameworkVersion,
		"@FRAMEWORK_VERSION@", target.frameworkVersion,
		"@TOMCAT_VERSION@", target.runtimeVersion,
		"@BOOT_VERSION@", target.runtimeVersion,
		"@REACTOR_NETTY_GROUP@", reactorGroup,
		"@REACTOR_NETTY_ARTIFACT@", reactorArtifact,
		"@REACTOR_NETTY_VERSION@", target.reactorNetty,
		"@JAVA_RELEASE@", fmt.Sprint(javaMajor),
	)
	pomXML := []byte(pomReplacer.Replace(string(pomRaw)))
	fixtureSrc := bytes.ReplaceAll(fixtureRaw, []byte("@SERVLET_API@"), []byte(servletAPI))
	settingsXML := bytes.ReplaceAll(settingsRaw, []byte("@MAVEN_REPO_URL@"), []byte(mavenRepoURL))
	mavenImage := fmt.Sprintf("maven:3.9.11-eclipse-temurin-%d", target.jdk)

	h := sha256.New()
	_, _ = h.Write([]byte(mavenImage + "\n" + target.container + "\n" + fixtureName + "\n"))
	_, _ = h.Write(pomXML)
	_, _ = h.Write(fixtureSrc)
	outputJar := fmt.Sprintf("%s-%x.jar", target.container, h.Sum(nil)[:12])
	return springMatrixBuildSpec{
		mavenImage:  mavenImage,
		pomXML:      pomXML,
		settingsXML: settingsXML,
		fixtureName: fixtureName,
		fixtureSrc:  fixtureSrc,
		artifactJar: artifactJar,
		outputJar:   outputJar,
	}, nil
}

func springMatrixBuildScript(spec springMatrixBuildSpec) string {
	return fmt.Sprintf(`set -eu
OUT="/opt/noone-spring/out/%s"
if [ -s "$OUT" ]; then
  exit 0
fi
mkdir -p /opt/noone-spring/src/main/java /opt/noone-spring/out
cp /tmp/noone-spring-pom.xml /opt/noone-spring/pom.xml
cp /tmp/noone-spring-settings.xml /opt/noone-spring/settings.xml
cp /tmp/noone-spring-fixture.java "/opt/noone-spring/src/main/java/%s"
cd /opt/noone-spring
export MAVEN_OPTS="-XX:TieredStopAtLevel=1 -Xmx512m"
for attempt in 1 2 3 4 5; do
  mvn --batch-mode --no-transfer-progress --settings /opt/noone-spring/settings.xml \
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
cp "/opt/noone-spring/target/%s" "$TMP"
mv -f "$TMP" "$OUT"
`, spec.outputJar, spec.fixtureName, spec.artifactJar)
}

func buildSpringMatrixArtifact(t *testing.T, ctx context.Context, target springMatrixTarget, spec springMatrixBuildSpec) error {
	t.Helper()
	builder, err := testcontainers.Run(ctx, spec.mavenImage,
		testcontainers.WithLogger(tclog.TestLogger(t)),
		testcontainers.WithImagePlatform("linux/amd64"),
		testcontainers.WithLabels(map[string]string{"org.noone.test.scope": "spring-matrix-builder"}),
		testcontainers.WithFiles(
			testcontainers.ContainerFile{
				Reader:            bytes.NewReader(spec.pomXML),
				ContainerFilePath: "/tmp/noone-spring-pom.xml",
				FileMode:          0o600,
			},
			testcontainers.ContainerFile{
				Reader:            bytes.NewReader(spec.settingsXML),
				ContainerFilePath: "/tmp/noone-spring-settings.xml",
				FileMode:          0o600,
			},
			testcontainers.ContainerFile{
				Reader:            bytes.NewReader(spec.fixtureSrc),
				ContainerFilePath: "/tmp/noone-spring-fixture.java",
				FileMode:          0o600,
			},
		),
		testcontainers.WithHostConfigModifier(func(hc *container.HostConfig) {
			hc.Mounts = append(hc.Mounts,
				mount.Mount{Type: mount.TypeVolume, Source: springMatrixMavenCacheVolume, Target: "/root/.m2"},
				mount.Mount{Type: mount.TypeVolume, Source: springMatrixArtifactVolume, Target: "/opt/noone-spring/out"},
			)
		}),
		testcontainers.WithCmd("sh", "-c", springMatrixBuildScript(spec)),
		testcontainers.WithWaitStrategy(wait.ForExit().WithExitTimeout(15*time.Minute)),
	)
	if builder != nil {
		defer func() { _ = testcontainers.TerminateContainer(builder) }()
	}
	if err != nil {
		return fmt.Errorf("build Spring %s artifact: %w\n%s", target.frameworkVersion, err, readContainerLogs(builder))
	}
	state, err := builder.State(ctx)
	if err != nil {
		return fmt.Errorf("inspect Spring %s builder state: %w", target.frameworkVersion, err)
	}
	if state.ExitCode != 0 {
		return fmt.Errorf("build Spring %s artifact failed with exit %d:\n%s", target.frameworkVersion, state.ExitCode, readContainerLogs(builder))
	}
	return nil
}

func startSpringMatrixContainer(t *testing.T, ctx context.Context, target springMatrixTarget) (*springContainer, error) {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("testdata", "spring_matrix"))
	if err != nil {
		return nil, err
	}
	spec, err := prepareSpringMatrixBuildSpec(root, target, springMatrixMavenRepoURL())
	if err != nil {
		return nil, err
	}
	if err := ensureSpringMatrixBaseImages(ctx, spec.mavenImage, target.image); err != nil {
		return nil, err
	}
	if err := buildSpringMatrixArtifact(t, ctx, target, spec); err != nil {
		return nil, err
	}
	opts := []testcontainers.ContainerCustomizer{
		testcontainers.WithLogger(tclog.TestLogger(t)),
		testcontainers.WithImagePlatform("linux/amd64"),
		testcontainers.WithExposedPorts(springMatrixPort),
		testcontainers.WithLabels(map[string]string{"org.noone.test.scope": "spring-matrix"}),
		testcontainers.WithCmd("sh", "-c", fmt.Sprintf("mkdir -p /opt/noone-spring && cp /opt/noone-spring/out/%s /opt/noone-spring/app.jar && exec java -jar /opt/noone-spring/app.jar", spec.outputJar)),
		testcontainers.WithWaitStrategy(
			wait.ForHTTP(springMatrixBusinessPath).WithPort(springMatrixPort).
				WithForcedIPv4LocalHost().WithStatusCodeMatcher(func(code int) bool { return code == http.StatusOK }).
				WithResponseMatcher(springBusinessResponse).WithStartupTimeout(240 * time.Second),
		),
		testcontainers.WithHostConfigModifier(func(hc *container.HostConfig) {
			hc.Mounts = append(hc.Mounts, mount.Mount{
				Type:     mount.TypeVolume,
				Source:   springMatrixArtifactVolume,
				Target:   "/opt/noone-spring/out",
				ReadOnly: true,
			})
		}),
	}
	if daemonHost, err := resolveDockerDaemonHost(ctx); err == nil && isLoopbackDockerHost(daemonHost) {
		opts = append(opts, testcontainers.WithHostConfigModifier(func(hc *container.HostConfig) {
			hc.PortBindings = network.PortMap{network.MustParsePort(springMatrixPort): []network.PortBinding{{HostIP: netip.MustParseAddr("127.0.0.1")}}}
		}))
	}
	ctr, err := testcontainers.Run(ctx, target.image, opts...)
	testcontainers.CleanupContainer(t, ctr)
	if err != nil {
		return nil, fmt.Errorf("start Spring %s: %w\n%s", target.frameworkVersion, err, readContainerLogs(ctr))
	}
	host, err := ctr.Host(ctx)
	if err != nil {
		return nil, err
	}
	if host == "localhost" {
		host = "127.0.0.1"
	}
	port, err := ctr.MappedPort(ctx, springMatrixPort)
	if err != nil {
		return nil, err
	}
	baseURL := fmt.Sprintf("http://%s", net.JoinHostPort(host, port.Port()))
	return &springContainer{DockerContainer: ctr, baseURL: baseURL}, nil
}

type springMatrixImagePullState struct {
	mu   sync.Mutex
	done bool
}

var springMatrixBaseImagePulls sync.Map

// ensureSpringMatrixBaseImages pre-pulls unique builder/runtime base images once
// per process so concurrent Spring targets do not issue redundant pulls.
func ensureSpringMatrixBaseImages(ctx context.Context, images ...string) error {
	unique := make([]string, 0, len(images))
	for _, img := range images {
		if img == "" || slices.Contains(unique, img) {
			continue
		}
		unique = append(unique, img)
	}
	errCh := make(chan error, len(unique))
	var wg sync.WaitGroup
	for _, img := range unique {
		wg.Add(1)
		go func(image string) {
			defer wg.Done()
			if err := ensureSpringMatrixBaseImage(ctx, image); err != nil {
				errCh <- err
			}
		}(img)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		return err
	}
	return nil
}

func ensureSpringMatrixBaseImage(ctx context.Context, image string) error {
	raw, _ := springMatrixBaseImagePulls.LoadOrStore(image, &springMatrixImagePullState{})
	state, ok := raw.(*springMatrixImagePullState)
	if !ok {
		return fmt.Errorf("unexpected pull state type for %s", image)
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.done {
		return nil
	}
	provider, err := testcontainers.NewDockerProvider()
	if err != nil {
		return fmt.Errorf("create docker provider for %s: %w", image, err)
	}
	defer func() { _ = provider.Close() }()
	if inspect, inspectErr := provider.Client().ImageInspect(ctx, image); inspectErr == nil &&
		inspect.Os == "linux" && inspect.Architecture == "amd64" {
		state.done = true
		return nil
	}
	if err := provider.PullImageWithOpts(ctx, image, testcontainers.PullDockerImageWithPlatform(specs.Platform{
		OS:           "linux",
		Architecture: "amd64",
	})); err != nil {
		return fmt.Errorf("pull Spring matrix base image %s: %w", image, err)
	}
	state.done = true
	return nil
}

func springMatrixMavenRepoURL() string {
	if repo := strings.TrimSpace(os.Getenv(springMatrixMavenRepoEnv)); repo != "" {
		return repo
	}
	return springMatrixDefaultMavenRepo
}

func springBusinessResponse(r io.Reader) bool {
	body, err := io.ReadAll(r)
	return err == nil && strings.Contains(string(body), `"business_ok":true`)
}

func assertSpringPostBusinessOK(t *testing.T, endpoint string) {
	t.Helper()
	resp, err := http.Post(endpoint, "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !springBusinessResponse(resp.Body) {
		t.Fatalf("business request failed: %s status=%d", endpoint, resp.StatusCode)
	}
}

func assertSpringBusinessOK(t *testing.T, endpoint string) {
	t.Helper()
	resp, err := http.Get(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !springBusinessResponse(resp.Body) {
		t.Fatalf("business request failed: %s status=%d", endpoint, resp.StatusCode)
	}
}

func TestSpringMatrixTargetGroupingAndIsolation(t *testing.T) {
	mvcRuns := buildSpringMatrixTargetRuns("spring_mvc", springMVCTargets, "")
	if len(mvcRuns) != len(springMVCTargets) {
		t.Fatalf("len(mvcRuns) = %d, want %d", len(mvcRuns), len(springMVCTargets))
	}
	for _, run := range mvcRuns {
		if len(run.components) != 2 {
			t.Fatalf("MVC target %s has %d components, want 2", run.name, len(run.components))
		}
	}

	filtered := buildSpringMatrixTargetRuns("spring_webflux", springWebFluxTargets, "spring-6.1.21-jdk17-boot-3.1.12-reactor-netty-1.1.19-spring_webflux_handler_function")
	if len(filtered) != 1 || len(filtered[0].components) != 1 || filtered[0].components[0] != "spring_webflux_handler_function" {
		t.Fatalf("legacy filter mismatch: %+v", filtered)
	}

	nestedFiltered := buildSpringMatrixTargetRuns("spring_webflux", springWebFluxTargets, "spring-6.1.21-jdk17-boot-3.1.12-reactor-netty-1.1.19/spring_webflux_handler_method")
	if len(nestedFiltered) != 1 || len(nestedFiltered[0].components) != 1 || nestedFiltered[0].components[0] != "spring_webflux_handler_method" {
		t.Fatalf("nested filter mismatch: %+v", nestedFiltered)
	}

	mvcNormalizedFiltered := buildSpringMatrixTargetRuns("spring_mvc", springMVCTargets, "spring-6.1.21-jdk17-jakarta.servlet_6.0/spring_jakarta_interceptor")
	if len(mvcNormalizedFiltered) != 1 || mvcNormalizedFiltered[0].name != "spring-6.1.21-jdk17-jakarta.servlet_6.0" || len(mvcNormalizedFiltered[0].components) != 1 || mvcNormalizedFiltered[0].components[0] != "spring_jakarta_interceptor" {
		t.Fatalf("MVC normalized nested filter mismatch: %+v", mvcNormalizedFiltered)
	}

	mvcSpaceLegacyFiltered := buildSpringMatrixTargetRuns("spring_mvc", springMVCTargets, "spring-6.1.21-jdk17-jakarta.servlet 6.0-spring_jakarta_controller")
	if len(mvcSpaceLegacyFiltered) != 1 || len(mvcSpaceLegacyFiltered[0].components) != 1 || mvcSpaceLegacyFiltered[0].components[0] != "spring_jakarta_controller" {
		t.Fatalf("MVC legacy space filter mismatch: %+v", mvcSpaceLegacyFiltered)
	}

	for _, group := range [][]string{
		{"spring_interceptor", "spring_controller"},
		{"spring_jakarta_interceptor", "spring_jakarta_controller"},
		{"spring_webflux_filter", "spring_webflux_netty_handler", "spring_webflux_handler_method", "spring_webflux_handler_function"},
	} {
		gates := make(map[string]struct{})
		classes := make(map[string]struct{})
		standalonePaths := make(map[string]struct{})
		for _, comp := range group {
			gate := springMatrixGateValueFor(comp)
			if _, dup := gates[gate]; dup {
				t.Fatalf("duplicate spring gate %q", gate)
			}
			gates[gate] = struct{}{}

			cls := springMatrixClassName(comp)
			if _, dup := classes[cls]; dup {
				t.Fatalf("duplicate spring class name %q", cls)
			}
			classes[cls] = struct{}{}

			if ep := springMatrixEndpointPath(comp); ep != springMatrixBusinessPath {
				if _, dup := standalonePaths[ep]; dup {
					t.Fatalf("duplicate spring endpoint path %q for %s", ep, comp)
				}
				standalonePaths[ep] = struct{}{}
			}
		}
	}

	t.Run("maven_package_with_shared_cache", verifySpringMatrixMavenBuildConfig)
	t.Run("go_test_run_selection", verifySpringMatrixSubtestSelection)
}

func verifySpringMatrixMavenBuildConfig(t *testing.T) {
	t.Helper()
	root := filepath.Join("testdata", "spring_matrix")
	webfluxTarget := springNormalizeTarget("spring_webflux", springWebFluxTargets[0])
	spec, err := prepareSpringMatrixBuildSpec(root, webfluxTarget, "https://maven-central.storage-download.googleapis.com/maven2")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(spec.pomXML, []byte("@")) {
		t.Fatalf("unresolved placeholder in WebFlux pom.xml:\n%s", spec.pomXML)
	}
	if !bytes.Contains(spec.settingsXML, []byte("https://maven-central.storage-download.googleapis.com/maven2")) {
		t.Fatalf("settings.xml missing configured maven repo URL:\n%s", spec.settingsXML)
	}
	script := springMatrixBuildScript(spec)
	if strings.Count(script, "package && break") != 1 || strings.Contains(script, "dependency:go-offline") {
		t.Fatalf("build script must use a single Maven package invocation:\n%s", script)
	}
	if !strings.Contains(script, "-Daether.syncContext.named.factory=file-lock") || !strings.Contains(script, "-Dmaven.test.skip=true") {
		t.Fatalf("build script must enable file-lock sync and skip tests:\n%s", script)
	}
	mvcTarget := springNormalizeTarget("spring_mvc", springMVCTargets[0])
	mvcSpec, err := prepareSpringMatrixBuildSpec(root, mvcTarget, springMatrixDefaultMavenRepo)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(mvcSpec.pomXML, []byte("@")) || bytes.Contains(mvcSpec.fixtureSrc, []byte("@SERVLET_API@")) {
		t.Fatalf("unresolved placeholder in MVC build spec")
	}
	t.Setenv(springMatrixMavenRepoEnv, "https://maven-central.storage-download.googleapis.com/maven2")
	if got := springMatrixMavenRepoURL(); got != "https://maven-central.storage-download.googleapis.com/maven2" {
		t.Fatalf("springMatrixMavenRepoURL() = %q", got)
	}
	t.Setenv(springMatrixMavenRepoEnv, "")
	if got := springMatrixMavenRepoURL(); got != springMatrixDefaultMavenRepo {
		t.Fatalf("default springMatrixMavenRepoURL() = %q, want %q", got, springMatrixDefaultMavenRepo)
	}
}

func TestSpringMatrixSubtestSelectionHelper(t *testing.T) {
	if os.Getenv(springMatrixSelectionHelperEnv) != "1" {
		return
	}
	suite := os.Getenv(springMatrixSelectionSuiteEnv)
	targets := springMVCTargets
	if suite == "spring_webflux" {
		targets = springWebFluxTargets
	}
	concurrency := 1
	if raw := strings.TrimSpace(os.Getenv(springMatrixSelectionConcurEnv)); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 {
			t.Fatalf("invalid %s=%q", springMatrixSelectionConcurEnv, raw)
		}
		concurrency = parsed
	}
	filter := strings.TrimSpace(os.Getenv(springMatrixFilterEnv))
	runs := buildSpringMatrixTargetRuns(suite, targets, filter)
	if len(runs) == 0 {
		t.Fatalf("no Spring matrix cases match %s=%q", springMatrixFilterEnv, filter)
	}
	executeSpringMatrixRuns(t, runs, concurrency, filter, func(targetT *testing.T, _ context.Context, run springMatrixTargetRun) (func(t *testing.T, component string), error) {
		targetT.Logf("SELECTED_TARGET=%s", run.name)
		return func(subT *testing.T, component string) {
			subT.Logf("SELECTED_LEAF=%s/%s", run.name, component)
		}, nil
	})
}

func verifySpringMatrixSubtestSelection(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("resolve test binary: %v", err)
	}

	parseMarkers := func(output, prefix string) []string {
		var values []string
		for line := range strings.SplitSeq(output, "\n") {
			if _, value, ok := strings.Cut(line, prefix); ok {
				values = append(values, strings.TrimSpace(value))
			}
		}
		slices.Sort(values)
		return values
	}

	cases := []struct {
		name        string
		suite       string
		runPattern  string
		filter      string
		concurrency int
		wantErr     bool
		wantErrText string
		wantTargets []string
		wantLeaves  []string
	}{
		{
			name:        "legacy_single_level_webflux_run_fails_instead_of_passing_silently",
			suite:       "spring_webflux",
			runPattern:  `^TestSpringMatrixSubtestSelectionHelper$/spring-6.1.21-jdk17-boot-3.1.12-reactor-netty-1.1.19-spring_webflux_handler_function`,
			wantErr:     true,
			wantErrText: "no Spring matrix component subtests executed",
		},
		{
			name:        "legacy_single_level_mvc_run_fails_instead_of_passing_silently",
			suite:       "spring_mvc",
			runPattern:  `^TestSpringMatrixSubtestSelectionHelper$/spring-6.1.21-jdk17-jakarta\.servlet_6\.0-spring_jakarta_interceptor`,
			wantErr:     true,
			wantErrText: "no Spring matrix component subtests executed",
		},
		{
			name:        "nested_webflux_leaf_run_selects_exact_leaf",
			suite:       "spring_webflux",
			runPattern:  `^TestSpringMatrixSubtestSelectionHelper$/^spring-6\.1\.21-jdk17-boot-3\.1\.12-reactor-netty-1\.1\.19$/^spring_webflux_handler_function$`,
			wantTargets: []string{"spring-6.1.21-jdk17-boot-3.1.12-reactor-netty-1.1.19"},
			wantLeaves:  []string{"spring-6.1.21-jdk17-boot-3.1.12-reactor-netty-1.1.19/spring_webflux_handler_function"},
		},
		{
			name:        "nested_mvc_leaf_run_selects_exact_leaf",
			suite:       "spring_mvc",
			runPattern:  `^TestSpringMatrixSubtestSelectionHelper$/^spring-6\.1\.21-jdk17-jakarta\.servlet_6\.0$/^spring_jakarta_interceptor$`,
			wantTargets: []string{"spring-6.1.21-jdk17-jakarta.servlet_6.0"},
			wantLeaves:  []string{"spring-6.1.21-jdk17-jakarta.servlet_6.0/spring_jakarta_interceptor"},
		},
		{
			name:        "target_level_run_reuses_container_across_all_components",
			suite:       "spring_webflux",
			runPattern:  `^TestSpringMatrixSubtestSelectionHelper$/^spring-6\.1\.21-jdk17-boot-3\.1\.12-reactor-netty-1\.1\.19$`,
			wantTargets: []string{"spring-6.1.21-jdk17-boot-3.1.12-reactor-netty-1.1.19"},
			wantLeaves: []string{
				"spring-6.1.21-jdk17-boot-3.1.12-reactor-netty-1.1.19/spring_webflux_filter",
				"spring-6.1.21-jdk17-boot-3.1.12-reactor-netty-1.1.19/spring_webflux_handler_function",
				"spring-6.1.21-jdk17-boot-3.1.12-reactor-netty-1.1.19/spring_webflux_handler_method",
				"spring-6.1.21-jdk17-boot-3.1.12-reactor-netty-1.1.19/spring_webflux_netty_handler",
			},
		},
		{
			name:        "cross_target_component_run_skips_unmatched_target_startup",
			suite:       "spring_mvc",
			runPattern:  `^TestSpringMatrixSubtestSelectionHelper$/[^/]+/^spring_jakarta_interceptor$`,
			concurrency: 2,
			wantTargets: []string{
				"spring-6.0.23-jdk17-jakarta.servlet_5.0",
				"spring-6.1.21-jdk17-jakarta.servlet_6.0",
				"spring-6.2.19-jdk17-jakarta.servlet_6.0",
				"spring-7.0.11-jdk17-jakarta.servlet_6.1",
				"spring-7.1.0-jdk17-jakarta.servlet_6.1",
			},
			wantLeaves: []string{
				"spring-6.0.23-jdk17-jakarta.servlet_5.0/spring_jakarta_interceptor",
				"spring-6.1.21-jdk17-jakarta.servlet_6.0/spring_jakarta_interceptor",
				"spring-6.2.19-jdk17-jakarta.servlet_6.0/spring_jakarta_interceptor",
				"spring-7.0.11-jdk17-jakarta.servlet_6.1/spring_jakarta_interceptor",
				"spring-7.1.0-jdk17-jakarta.servlet_6.1/spring_jakarta_interceptor",
			},
		},
		{
			name:        "matched_target_with_unmatched_component_fails_without_starting_target",
			suite:       "spring_webflux",
			runPattern:  `^TestSpringMatrixSubtestSelectionHelper$/^spring-6\.1\.21-jdk17-boot-3\.1\.12-reactor-netty-1\.1\.19$/^nonexistent_component$`,
			wantErr:     true,
			wantErrText: "no Spring matrix component subtests executed",
		},
		{
			name:        "env_filter_legacy_webflux_name_selects_exact_leaf",
			suite:       "spring_webflux",
			runPattern:  `^TestSpringMatrixSubtestSelectionHelper$`,
			filter:      "spring-6.1.21-jdk17-boot-3.1.12-reactor-netty-1.1.19-spring_webflux_handler_function",
			concurrency: 2,
			wantTargets: []string{"spring-6.1.21-jdk17-boot-3.1.12-reactor-netty-1.1.19"},
			wantLeaves:  []string{"spring-6.1.21-jdk17-boot-3.1.12-reactor-netty-1.1.19/spring_webflux_handler_function"},
		},
		{
			name:        "env_filter_nested_mvc_name_selects_exact_leaf",
			suite:       "spring_mvc",
			runPattern:  `^TestSpringMatrixSubtestSelectionHelper$`,
			filter:      "spring-6.1.21-jdk17-jakarta.servlet_6.0/spring_jakarta_interceptor",
			concurrency: 2,
			wantTargets: []string{"spring-6.1.21-jdk17-jakarta.servlet_6.0"},
			wantLeaves:  []string{"spring-6.1.21-jdk17-jakarta.servlet_6.0/spring_jakarta_interceptor"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), exe, "-test.v", "-test.run="+tc.runPattern)
			env := append(os.Environ(),
				springMatrixSelectionHelperEnv+"=1",
				springMatrixSelectionSuiteEnv+"="+tc.suite,
			)
			if tc.concurrency > 0 {
				env = append(env, fmt.Sprintf("%s=%d", springMatrixSelectionConcurEnv, tc.concurrency))
			}
			if tc.filter != "" {
				env = append(env, springMatrixFilterEnv+"="+tc.filter)
			}
			cmd.Env = env
			outBytes, runErr := cmd.CombinedOutput()
			out := string(outBytes)
			if tc.wantErr {
				if runErr == nil {
					t.Fatalf("expected failure, got pass:\n%s", out)
				}
				if tc.wantErrText != "" && !strings.Contains(out, tc.wantErrText) {
					t.Fatalf("expected output containing %q, got:\n%s", tc.wantErrText, out)
				}
			} else if runErr != nil {
				t.Fatalf("unexpected failure: %v\n%s", runErr, out)
			}

			gotTargets := parseMarkers(out, "SELECTED_TARGET=")
			if !slices.Equal(gotTargets, tc.wantTargets) {
				t.Fatalf("started targets = %v, want %v\n%s", gotTargets, tc.wantTargets, out)
			}
			gotLeaves := parseMarkers(out, "SELECTED_LEAF=")
			if !slices.Equal(gotLeaves, tc.wantLeaves) {
				t.Fatalf("executed leaves = %v, want %v\n%s", gotLeaves, tc.wantLeaves, out)
			}
		})
	}
}
