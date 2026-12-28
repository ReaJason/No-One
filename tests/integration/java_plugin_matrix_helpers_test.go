package integration_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/comm/ntlv"
	"noone/internal/desktopscreenshot"
	"noone/internal/diag"
	"noone/internal/fsmanager"
	"noone/internal/httprepeater"
	"noone/internal/javacontainer"
	"noone/internal/javagen"
	"noone/internal/javainspector"
	"noone/internal/linuxaudit"
)

func runJavaMatrixFullPluginsSuite(
	t *testing.T,
	ctx context.Context,
	cfg javaMatrixSuiteConfig,
	ctr *javaMatrixContainer,
	target javaMatrixTarget,
) {
	t.Helper()
	env := newTestEnv(t)
	actor := app.AdminActor()

	// Deploy an isolated filter endpoint so running `-run .../plugins` directly is self-contained.
	pluginCase := javaMatrixCase{
		target:    target,
		component: javaMatrixComponent{name: "filter"},
	}
	gateValue := javaMatrixGateValue(cfg.gateValue, "plugins")
	site, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
		Name:          cfg.sitePrefix + " " + target.version + " full-plugins",
		Runtime:       "java",
		CustomHeaders: map[string]string{javaMatrixGateHeader: gateValue},
	})
	if err != nil {
		t.Fatalf("CreateSite(plugins): %v", err)
	}
	gen := generateJavaMatrixScriptWithGate(t, ctx, env.svc, site.ID, cfg, pluginCase, nil, gateValue)
	ctr.triggerInjectorFile(t, ctx, javaMatrixInjectFilename("plugins"), gen.Content)
	businessURL := ctr.baseURL + ctr.contextPath + "/" + javaMatrixBusinessName
	if !javaMatrixWaitHTTP(ctx, businessURL, 15*time.Second, javaMatrixBusinessResponseMatcher) {
		t.Fatalf("business page after plugins filter injection failed:\n%s", ctr.diagnostics())
	}

	endpoint := javaMatrixEndpointURL(ctr, pluginCase)
	if _, err := env.svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &endpoint}); err != nil {
		t.Fatalf("UpdateSite(plugins): %v", err)
	}
	connRes, err := env.svc.ConnectSite(ctx, actor, site.ID)
	if err != nil {
		t.Fatalf("ConnectSite(plugins) %s: %v\n%s", endpoint, err, ctr.diagnostics())
	}
	assertJavaMatrixPluginDiag(t, ctx, env, actor, site.ID, cfg.expectedContainer, target, connRes)
	assertMatrixPluginDispatch(t, ctx, env, actor, site.ID, target.expectedPluginVariants)

	httpPort := javaMatrixTargetHTTPPort(target)
	t.Run("fs_manager", func(t *testing.T) {
		assertMatrixFSManagerAllActions(t, ctx, env, actor, site.ID, matrixFSManagerOptions{
			Prefix:      "java-plugins-" + target.version,
			CacheDirect: true,
		})
	})
	t.Run("cmd_exec", func(t *testing.T) {
		assertMatrixCmdExecAllActions(t, ctx, env, actor, site.ID, matrixCmdExecOptions{
			WantBackend: "ProcessBuilder",
			HasBash:     true,
		})
	})
	t.Run("net_port_scan", func(t *testing.T) {
		assertMatrixPortScanAllActions(t, ctx, env, actor, site.ID, matrixPortScanOptions{
			OpenPort:    httpPort,
			WantBackend: "nio",
		})
	})
	t.Run("sys_proc_net", func(t *testing.T) {
		assertMatrixProcNetAllModes(t, ctx, env, actor, site.ID, matrixProcNetOptions{
			OpenPort: httpPort,
			MatchesProcess: func(name, command string) bool {
				return strings.Contains(strings.ToLower(name), "java") || strings.Contains(strings.ToLower(command), "catalina")
			},
			ProcessDesc:           "Java",
			RequirePIDCorrelation: target.targetJDK >= 7,
		})
	})
	t.Run("net_http_repeater", func(t *testing.T) {
		wantBackend := "socket"
		if target.expectedPluginVariants[assets.PluginIDHttpRepeater] == "java8-universal" {
			wantBackend = "socket_j8"
		}
		baseURL := fmt.Sprintf("http://127.0.0.1:%d%s", httpPort, ctr.contextPath)
		assertMatrixHTTPRepeaterCommon(t, ctx, env, actor, site.ID, matrixHTTPRepeaterOptions{
			TargetURL:             baseURL + "/" + javaMatrixBusinessName,
			WantBackends:          []string{wantBackend},
			Auth:                  httprepeater.AuthConfig{Type: "bearer", Token: "java-repeater-token"},
			ProbeHeaderValue:      "java-matrix",
			IncludeDisabledHeader: true,
			ExpectBodySubstr:      `"business_ok":true`,
			ExpectRawReqSubstrs: []string{
				"X-NoOne-Probe: java-matrix",
				"Authorization: Bearer java-repeater-token",
			},
			CheckPOSTJSON:       true,
			POSTJSONPayload:     `{"probe":"java-repeater"}`,
			ExpectPOSTSubstrs:   []string{`"business_ok":true`},
			ExpectPOSTRawSubstr: "application/json",
			CheckFormData:       true,
			FormDataFileContent: "java-file-data",
			AltURL:              baseURL + "/noone-repeater-missing-404.jsp",
			ExpectAltStatus:     http.StatusNotFound,
		})
	})
	t.Run("net_http_download", func(t *testing.T) {
		sourceURL := fmt.Sprintf("http://127.0.0.1:%d%s/%s", httpPort, ctr.contextPath, javaMatrixBusinessName)
		assertMatrixHTTPDownload(t, ctx, env, actor, site.ID, sourceURL)
	})
	t.Run("java_container", func(t *testing.T) {
		assertJavaMatrixContainerComponents(t, ctx, env, actor, site.ID, cfg, ctr, target)
	})
	t.Run("java_inspector", func(t *testing.T) {
		assertJavaMatrixJavaInspector(t, ctx, env, actor, site.ID)
	})
	t.Run("archive_pack", func(t *testing.T) {
		assertMatrixArchivePack(t, ctx, env, actor, site.ID, "java-"+target.version)
		resp, err := env.svc.ExecBuiltinPlugin(ctx, actor, site.ID, assets.PluginIDArchivePack, map[string]string{
			"action": "compress", "paths": "/tmp", "output": "/tmp/noone-bad.tar", "format": "tar", "allowed_roots": "/tmp",
		}, 60000)
		if err != nil || resp == nil || resp.Result["ok"] != "0" || resp.Result["error_code"] != "unsupported_format" {
			t.Fatalf("archive unsupported format expected unsupported_format, got resp=%+v err=%v", resp, err)
		}
	})
	t.Run("java_memory_dump", func(t *testing.T) {
		assertJavaMatrixMemoryDump(t, ctx, env, actor, site.ID)
	})
	t.Run("java_bytecode", func(t *testing.T) {
		assertJavaMatrixBytecodeLoad(t, ctx, env, actor, site.ID)
	})
	t.Run("java_shiro_key", func(t *testing.T) {
		assertJavaMatrixShiroKey(t, ctx, env, actor, site.ID)
	})
	t.Run("db_manager", func(t *testing.T) {
		assertMatrixDBManager(t, ctx, env, actor, site.ID, "postgresql", "java")
	})
	t.Run("db_inspector", func(t *testing.T) {
		assertMatrixDBInspector(t, ctx, env, actor, site.ID, "java")
	})
	t.Run("net_recon", func(t *testing.T) {
		assertMatrixReconAllActions(t, ctx, env, actor, site.ID)
	})
	t.Run("desktop_screenshot", func(t *testing.T) {
		assertJavaMatrixDesktopScreenshot(t, ctx, env, actor, site.ID)
	})
	t.Run("linux_priv_audit", func(t *testing.T) {
		assertJavaMatrixLinuxPrivAudit(t, ctx, env, actor, site.ID)
	})
	t.Run("java_code_exec", func(t *testing.T) {
		assertJavaMatrixJavaCodeExec(t, ctx, env, actor, site.ID)
	})
	t.Run("plugin_lifecycle", func(t *testing.T) {
		assertJavaMatrixPluginLifecycle(t, ctx, env, actor, site.ID, httpPort, target.expectedPluginVariants)
	})
}

func assertJavaMatrixPluginDiag(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	expectedContainer string,
	target javaMatrixTarget,
	connRes *app.ConnectResult,
) {
	t.Helper()
	if !connRes.AutoCollected || connRes.InitialSnapshot == nil {
		t.Fatalf("initial connect did not collect diag.sys_info snapshot: auto=%v err=%q", connRes.AutoCollected, connRes.AutoCollectErr)
	}
	snap, _, err := env.svc.CollectSnapshot(ctx, actor, siteID, "full-plugins-diag-"+target.version)
	if err != nil {
		t.Fatalf("CollectSnapshot: %v", err)
	}
	stored, err := env.svc.GetSnapshot(ctx, siteID, snap.RunID)
	if err != nil {
		t.Fatalf("GetSnapshot(%s): %v", snap.RunID, err)
	}
	sysInfo := mustDecodeSysInfoSnapshot(t, stored.BodyJSON)
	assertJavaMatrixDiagnostics(t, &sysInfo, expectedContainer, javaMatrixCase{target: target})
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

func assertJavaMatrixContainerComponents(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	cfg javaMatrixSuiteConfig,
	ctr *javaMatrixContainer,
	target javaMatrixTarget,
) {
	t.Helper()
	effectiveContainer := javaMatrixEffectiveContainer(cfg, target)
	wantSnapType := expectedJavaContainerSnapshotType(effectiveContainer)

	for _, internalID := range []string{
		javacontainer.InternalProbePluginID,
		javacontainer.InternalSpringMVCID,
		javacontainer.InternalNettyID,
		javacontainer.InternalAgentID,
	} {
		if _, err := env.svc.LoadSitePlugin(ctx, actor, siteID, app.LoadSitePluginInput{PluginID: internalID, PayloadBase64: "AA=="}); err == nil {
			t.Fatalf("LoadSitePlugin unexpectedly accepted internal plugin ID %q", internalID)
		}
		if _, err := env.svc.UnloadSitePlugin(ctx, actor, siteID, internalID); err == nil {
			t.Fatalf("UnloadSitePlugin unexpectedly accepted internal plugin ID %q", internalID)
		}
		if _, err := env.svc.ExecSitePlugin(ctx, actor, siteID, app.ExecSitePluginInput{PluginID: internalID}); err == nil {
			t.Fatalf("ExecSitePlugin unexpectedly accepted internal plugin ID %q", internalID)
		}
	}

	snap, err := env.svc.InspectJavaContainer(ctx, actor, siteID, javacontainer.InspectRequest{})
	if err != nil {
		t.Fatalf("InspectJavaContainer: %v", err)
	}
	if snap.ContainerType != wantSnapType {
		t.Fatalf("ContainerType = %q, want %q", snap.ContainerType, wantSnapType)
	}
	if len(snap.Contexts) == 0 || snap.Summary.FilterCount == 0 {
		t.Fatalf("expected non-empty contexts and filters on %s, got summary=%+v contexts=%+v", effectiveContainer, snap.Summary, snap.Contexts)
	}

	targetCtxPath := snap.Contexts[0].Path
	if ctr.contextPath != "" {
		for _, c := range snap.Contexts {
			if c.Path == ctr.contextPath {
				targetCtxPath = c.Path
				break
			}
		}
	}
	ctxFiltered, err := env.svc.InspectJavaContainer(ctx, actor, siteID, javacontainer.InspectRequest{
		ContextPath: targetCtxPath,
	})
	if err != nil {
		t.Fatalf("InspectJavaContainer(context_path=%q): %v", targetCtxPath, err)
	}
	for _, comp := range ctxFiltered.Components {
		if comp.ContextPath != targetCtxPath {
			t.Fatalf("context_path filter %q leaked component from %q: %+v", targetCtxPath, comp.ContextPath, comp)
		}
		if comp.Type == "valve" && (comp.Scope == "engine" || comp.Scope == "host") {
			t.Fatalf("context_path filter %q leaked %s-scoped valve: %+v", targetCtxPath, comp.Scope, comp)
		}
		if comp.Type == "customizer" && comp.Scope == "connector" {
			t.Fatalf("context_path filter %q leaked connector-scoped customizer: %+v", targetCtxPath, comp)
		}
	}

	if effectiveContainer == "undertow" {
		hasFilterMappings := false
		for _, comp := range snap.Components {
			if comp.Type == "filter" && len(comp.URLPatterns) > 0 {
				hasFilterMappings = true
				break
			}
		}
		if !hasFilterMappings {
			t.Fatalf("expected Undertow filter URL pattern mappings to be extracted, got components=%+v", snap.Components)
		}
	}

	_, err = env.svc.RemoveJavaComponent(ctx, actor, siteID, javacontainer.RemoveRequest{
		Type:        "filter",
		ContextPath: targetCtxPath,
		Name:        "noone-missing-filter-999",
	})
	var nfErr *javacontainer.Error
	if !errors.As(err, &nfErr) || nfErr.Code != "component_not_found" {
		t.Fatalf("expected component_not_found for missing filter, got %v", err)
	}

	var activeComp *javacontainer.ComponentEntry
	for i := range snap.Components {
		if snap.Components[i].ActiveEndpoint {
			activeComp = &snap.Components[i]
			break
		}
	}
	if activeComp == nil {
		t.Fatalf("expected active full-plugins endpoint component to be marked active_endpoint=true")
	}
	_, err = env.svc.RemoveJavaComponent(ctx, actor, siteID, javacontainer.RemoveRequest{
		Type:        activeComp.Type,
		ContextPath: activeComp.ContextPath,
		Scope:       activeComp.Scope,
		Name:        activeComp.Name,
		ClassName:   activeComp.ClassName,
	})
	var activeErr *javacontainer.Error
	if !errors.As(err, &activeErr) || activeErr.Code != "cannot_remove_active_endpoint" {
		t.Fatalf("expected cannot_remove_active_endpoint removing active %s %s, got %v", activeComp.Type, activeComp.Name, err)
	}

	if effectiveContainer == "tomcat" || effectiveContainer == "glassfish" || effectiveContainer == "bes" || effectiveContainer == "tongweb" || effectiveContainer == "inforsuite" {
		if snap.Summary.ValveCount == 0 || (effectiveContainer == "tomcat" && snap.Summary.ServletCount == 0) {
			t.Fatalf("expected non-empty %s pipeline valves, got summary=%+v", effectiveContainer, snap.Summary)
		}
		var basicValve *javacontainer.ComponentEntry
		for i := range snap.Components {
			if snap.Components[i].Type == "valve" && snap.Components[i].IsBasic {
				basicValve = &snap.Components[i]
				break
			}
		}
		if basicValve == nil {
			t.Fatalf("expected at least one protected basic valve in %s pipeline", effectiveContainer)
		}
		_, err = env.svc.RemoveJavaComponent(ctx, actor, siteID, javacontainer.RemoveRequest{
			Type:        "valve",
			ContextPath: basicValve.ContextPath,
			Scope:       basicValve.Scope,
			ClassName:   basicValve.ClassName,
		})
		var jce *javacontainer.Error
		if !errors.As(err, &jce) || jce.Code != "cannot_remove_basic_valve" {
			t.Fatalf("expected cannot_remove_basic_valve removing %s on %s, got %v", basicValve.ClassName, effectiveContainer, err)
		}
	}

	type disposableSpec struct {
		compName   string
		compType   string
		standalone bool
		urlPattern string
		ctxScoped  bool
	}
	disposableSpecs := []disposableSpec{
		{compName: "filter", compType: "filter", ctxScoped: true},
	}
	if effectiveContainer != "resin2" && effectiveContainer != "jetty5" {
		disposableSpecs = append(disposableSpecs, disposableSpec{compName: "listener", compType: "listener", ctxScoped: true})
	}
	if effectiveContainer != "glassfish" && effectiveContainer != "bes" && effectiveContainer != "tongweb" && effectiveContainer != "inforsuite" {
		disposableSpecs = append(disposableSpecs, disposableSpec{
			compName:   "servlet",
			compType:   "servlet",
			standalone: true,
			urlPattern: "/noone-disposable-svl",
			ctxScoped:  true,
		})
	}
	if effectiveContainer == "tomcat" || effectiveContainer == "glassfish" || effectiveContainer == "bes" || effectiveContainer == "tongweb" || effectiveContainer == "inforsuite" {
		disposableSpecs = append(disposableSpecs, disposableSpec{compName: "valve", compType: "valve", ctxScoped: false})
	}
	if effectiveContainer == "jetty" && slices.ContainsFunc(target.components, func(c javaMatrixComponent) bool { return c.name == "customizer" }) {
		disposableSpecs = append(disposableSpecs, disposableSpec{compName: "customizer", compType: "customizer", ctxScoped: false})
	}

	for _, spec := range disposableSpecs {
		inspectReq := javacontainer.InspectRequest{}
		if spec.ctxScoped {
			inspectReq.ContextPath = targetCtxPath
		}
		beforeSnap, berr := env.svc.InspectJavaContainer(ctx, actor, siteID, inspectReq)
		if berr != nil {
			t.Fatalf("InspectJavaContainer(before disposable %s): %v", spec.compType, berr)
		}
		existing := make(map[string]struct{}, len(beforeSnap.Components))
		for _, comp := range beforeSnap.Components {
			if comp.Type == spec.compType {
				existing[comp.Scope+"|"+comp.Name+"|"+comp.ClassName] = struct{}{}
			}
		}

		disposableGate := javaMatrixGateValue(cfg.gateValue, "disposable-"+spec.compName)
		disposableSite, cerr := env.svc.CreateSite(ctx, app.CreateSiteInput{
			Name:          cfg.sitePrefix + " " + target.version + " disposable-" + spec.compName,
			Runtime:       "java",
			CustomHeaders: map[string]string{javaMatrixGateHeader: disposableGate},
		})
		if cerr != nil {
			t.Fatalf("CreateSite(disposable-%s): %v", spec.compName, cerr)
		}
		genComponent := spec.compName
		if target.jakarta && spec.compName != "customizer" {
			genComponent = "jakarta_" + spec.compName
		}
		opts := javagen.JavaOptions{
			Container:     effectiveContainer,
			Component:     genComponent,
			TargetJDK:     target.targetJDK,
			Packer:        "jsp",
			ServerVersion: target.serverVersion,
			URLPattern:    spec.urlPattern,
			TrafficMatch:  &javagen.TrafficMatch{Mode: "header", Name: javaMatrixGateHeader, Value: disposableGate},
		}
		gen, gerr := env.svc.GenerateScriptWithRequest(ctx, app.AdminActor(), disposableSite.ID, app.GenerateScriptRequest{JavaOptions: &opts})
		if gerr != nil {
			t.Fatalf("GenerateScriptWithRequest(disposable-%s): %v", spec.compName, gerr)
		}
		ctr.triggerInjectorFile(t, ctx, javaMatrixInjectFilename("disposable-"+spec.compName), gen.Content)

		afterInject, ierr := env.svc.InspectJavaContainer(ctx, actor, siteID, inspectReq)
		if ierr != nil {
			t.Fatalf("InspectJavaContainer(after disposable %s inject): %v", spec.compType, ierr)
		}
		var injected *javacontainer.ComponentEntry
		for i := range afterInject.Components {
			comp := &afterInject.Components[i]
			if comp.Type != spec.compType {
				continue
			}
			if strings.HasPrefix(comp.Name, "/noone-matrix-") {
				continue
			}
			if _, ok := existing[comp.Scope+"|"+comp.Name+"|"+comp.ClassName]; ok {
				continue
			}
			if spec.urlPattern != "" && len(comp.URLPatterns) > 0 && slices.Contains(comp.URLPatterns, spec.urlPattern) {
				injected = comp
				break
			}
			if injected == nil {
				injected = comp
			}
		}
		if injected == nil {
			t.Fatalf("expected newly injected disposable %s on %s %s, got %+v", spec.compType, effectiveContainer, target.version, afterInject.Components)
		}
		if injected.ActiveEndpoint {
			t.Fatalf("disposable %s %s must not be marked active_endpoint on primary site", spec.compType, injected.Name)
		}
		if !injected.Suspicious {
			t.Fatalf("expected memory-injected %s %+v to carry suspicious indicators", spec.compType, *injected)
		}

		remRes, rerr := env.svc.RemoveJavaComponent(ctx, actor, siteID, javacontainer.RemoveRequest{
			Type:        spec.compType,
			ContextPath: injected.ContextPath,
			Scope:       injected.Scope,
			Name:        injected.Name,
			ClassName:   injected.ClassName,
			FilterCtx:   inspectReq.ContextPath,
		})
		if rerr != nil || !remRes.Removed {
			t.Fatalf("RemoveJavaComponent(disposable %s %s): res=%+v err=%v", spec.compType, injected.Name, remRes, rerr)
		}

		afterRemove, aerr := env.svc.InspectJavaContainer(ctx, actor, siteID, inspectReq)
		if aerr != nil {
			t.Fatalf("InspectJavaContainer(after disposable %s remove): %v", spec.compType, aerr)
		}
		for _, comp := range afterRemove.Components {
			if comp.Type == spec.compType && comp.ContextPath == injected.ContextPath && comp.Scope == injected.Scope && comp.Name == injected.Name && comp.ClassName == injected.ClassName {
				t.Fatalf("disposable %s %s (%s) still present after runtime removal", spec.compType, comp.Name, comp.ClassName)
			}
		}
	}
}

func assertJavaMatrixMemoryDump(t *testing.T, ctx context.Context, env *testEnv, actor app.Actor, siteID string) {
	t.Helper()
	path := fmt.Sprintf("/tmp/noone-heap-%d.hprof", time.Now().UnixNano())
	roots := []string{"/tmp"}
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second) //nolint:usetesting // t.Context() is already canceled during t.Cleanup
		defer cancel()
		_, _ = env.svc.FileDelete(cleanCtx, actor, siteID, fsmanager.DeleteRequest{Path: path, AllowedRoots: roots})
	})
	info, err := env.svc.ExecBuiltinPlugin(ctx, actor, siteID, assets.PluginIDMemoryDump, map[string]string{"action": "info"}, 15000)
	if err != nil || info.Result["ok"] != "1" || info.Result["heap_used"] == "" {
		t.Fatalf("memory dump info failed: resp=%+v err=%v", info, err)
	}
	resp, err := env.svc.ExecBuiltinPlugin(ctx, actor, siteID, assets.PluginIDMemoryDump, map[string]string{
		"action": "dump", "path": path, "live": "0", "overwrite": "1", "allowed_roots": "/tmp",
	}, 180000)
	if err == nil && resp != nil && resp.Result["ok"] == "0" && resp.Result["error_code"] == "unsupported_jvm" {
		vmName := strings.ToLower(info.Result["vm_name"])
		if strings.Contains(vmName, "openj9") || strings.Contains(vmName, "j9") {
			t.Logf("skipping HotSpot HPROF dump check on non-HotSpot JVM (%s): %s", info.Result["vm_name"], resp.Result["error_message"])
			return
		}
	}
	if err != nil || resp.Result["ok"] != "1" || resp.Result["path"] != path || resp.Result["file_size"] == "" || resp.Result["file_size"] == "0" {
		t.Fatalf("memory dump unexpected result: resp=%+v err=%v", resp, err)
	}
	header, err := env.svc.FileRead(ctx, actor, siteID, fsmanager.ReadRequest{Path: path, Mode: "bytes", Offset: 0, Limit: 64, AllowedRoots: roots})
	if err != nil {
		t.Fatalf("memory dump FileRead header: %v", err)
	}
	if !strings.HasPrefix(string(header.Content), "JAVA PROFILE") {
		t.Fatalf("memory dump file does not start with hprof header: %q", string(header.Content))
	}
}

func assertJavaMatrixBytecodeLoad(t *testing.T, ctx context.Context, env *testEnv, actor app.Actor, siteID string) {
	t.Helper()
	classBytes, err := os.ReadFile(filepath.Join(repoRoot(t), "internal", "assets", "dist", "plugins", "ArchivePackPlugin.class"))
	if err != nil {
		t.Fatalf("read sample plugin class for bytecode loader: %v", err)
	}
	resp, err := env.svc.ExecBuiltinPlugin(ctx, actor, siteID, assets.PluginIDBytecodeLoader, map[string]string{
		"class_bytes_b64": base64.StdEncoding.EncodeToString(classBytes),
		"class_name":      "ArchivePackPlugin",
		"method":          "equals",
		"args":            "noone-bytecode-probe",
	}, 30000)
	if err != nil || resp.Result["ok"] != "1" || resp.Result["result"] != "false" {
		t.Fatalf("bytecode load/invoke unexpected result: resp=%+v err=%v", resp, err)
	}
	resp, err = env.svc.ExecBuiltinPlugin(ctx, actor, siteID, assets.PluginIDBytecodeLoader, map[string]string{
		"class_bytes_b64": "%%%not-base64%%%", "class_name": "Broken",
	}, 30000)
	if err != nil || resp == nil || resp.Result["ok"] != "0" || resp.Result["error_code"] != "invalid_argument" {
		t.Fatalf("bytecode invalid base64 expected invalid_argument, got resp=%+v err=%v", resp, err)
	}
}

func assertJavaMatrixShiroKey(t *testing.T, ctx context.Context, env *testEnv, actor app.Actor, siteID string) {
	t.Helper()
	resp, err := env.svc.ExecBuiltinPlugin(ctx, actor, siteID, assets.PluginIDShiroKey, map[string]string{"action": "show"}, 15000)
	if err != nil {
		t.Fatalf("shiro key show transport error: %v", err)
	}
	if resp.Result["ok"] == "0" {
		if resp.Result["error_code"] != "shiro_not_detected" {
			t.Fatalf("shiro key show failed with unexpected error_code: %+v", resp.Result)
		}
	} else if resp.Result["ok"] != "1" || (resp.Result["key_hex"] == "" && resp.Result["encryption_key_hex"] == "") {
		t.Fatalf("shiro key show returned success without a key: %+v", resp.Result)
	}
	resp, err = env.svc.ExecBuiltinPlugin(ctx, actor, siteID, assets.PluginIDShiroKey, map[string]string{"action": "bogus"}, 15000)
	if !errors.Is(err, app.ErrInvalidInput) {
		t.Fatalf("shiro key invalid action expected ErrInvalidInput, got resp=%+v err=%v", resp, err)
	}
}

func assertJavaMatrixPluginLifecycle(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	httpPort int,
	expectedVariants map[string]string,
) {
	t.Helper()
	// The suite loads 17 public plugins plus internal java.container.probe and java.code_exec.host
	// into a 16-slot LRU cache, so the earliest plugins may be evicted and must reload cleanly on demand.
	assertMatrixRemotePluginCache(t, ctx, env, actor, siteID, matrixRemotePluginCacheOptions{
		ExpectedLoadedIDs: []string{
			assets.PluginIDProcNet,
			assets.PluginIDHttpRepeater,
			assets.PluginIDHTTPDownload,
			assets.PluginIDJavaContainer,
			assets.PluginIDArchivePack,
			assets.PluginIDRecon,
			assets.PluginIDMemoryDump,
			assets.PluginIDBytecodeLoader,
			assets.PluginIDShiroKey,
			assets.PluginIDDBManager,
			assets.PluginIDDBInspector,
			assets.PluginIDDesktopScreenshot,
			assets.PluginIDLinuxPrivAudit,
		},
		AllowedEvictedIDs: []string{
			assets.PluginIDDiagSysInfo,
			assets.PluginIDFsManager,
			assets.PluginIDCmdExec,
			assets.PluginIDPortScan,
		},
		ExpectedUnloadedIDs: []string{
			assets.PluginIDJavaInspector,
		},
		ExpectedVariants: expectedVariants,
		OpenPort:         httpPort,
	})
}

func assertJavaMatrixJavaCodeExec(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
) {
	t.Helper()
	probeEnv, err := env.svc.ProbeJavaCodeExec(ctx, actor, siteID, "")
	if err != nil || probeEnv == nil || probeEnv.Status != "ok" {
		t.Fatalf("ProbeJavaCodeExec failed: env=%+v err=%v", probeEnv, err)
	}
	probeData, ok := probeEnv.Data.(app.JavaExecProbeData)
	if !ok || probeData.HostID == "" || probeData.JavaVersion == "" {
		t.Fatalf("ProbeJavaCodeExec unexpected data: %#v", probeEnv.Data)
	}

	snipEnv, err := env.svc.RunJavaSnippet(ctx, actor, siteID, app.JavaSnippetRunInput{
		Template: "body",
		Body:     `return "matrix-java-exec-ok";`,
	})
	if err != nil || snipEnv == nil || snipEnv.Status != "ok" {
		t.Fatalf("RunJavaSnippet failed: env=%+v err=%v", snipEnv, err)
	}
	snipData, ok := snipEnv.Data.(app.JavaSnippetRunData)
	if !ok || snipData.Result != "matrix-java-exec-ok" {
		t.Fatalf("RunJavaSnippet unexpected result: %#v", snipEnv.Data)
	}

	secretsEnv, err := env.svc.HarvestJavaSecrets(ctx, actor, siteID, app.JavaSecretsScanInput{
		Categories: []string{"env"},
	})
	if err != nil || secretsEnv == nil || secretsEnv.Status != "ok" {
		t.Fatalf("HarvestJavaSecrets(env) failed: env=%+v err=%v", secretsEnv, err)
	}

	nativeEnv, err := env.svc.ProbeNativeLoader(ctx, actor, siteID, app.JavaNativeProbeInput{
		VerifyHelper: true,
	})
	if err != nil || nativeEnv == nil || nativeEnv.Status != "ok" {
		t.Fatalf("ProbeNativeLoader(VerifyHelper=true) failed: env=%+v err=%v", nativeEnv, err)
	}
	nativeData, ok := nativeEnv.Data.(map[string]any)
	if !ok || !strings.Contains(ntlv.ScalarString(nativeData["stdout"]), "HELPER_OK") {
		t.Fatalf("ProbeNativeLoader missing HELPER_OK: env=%+v", nativeEnv)
	}
}

func assertJavaMatrixJavaInspector(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
) {
	t.Helper()
	// 1. Inline probe occupies 0 connector cache slots.
	probe, err := env.svc.ProbeJavaInspector(ctx, actor, siteID)
	if err != nil || probe == nil || probe.Status != "ok" {
		t.Fatalf("ProbeJavaInspector: env=%+v err=%v", probe, err)
	}
	// 2. Load 2 layers at a time so total cached plugins never exceed the 16-slot LRU (14 existing + 2 = 16).
	if envRes, err := env.svc.InspectJavaThreadsList(ctx, actor, siteID, javainspector.ThreadsListRequest{PageSize: 10}); err != nil || envRes.Status != "ok" {
		t.Fatalf("InspectJavaThreadsList: env=%+v err=%v", envRes, err)
	}
	if envRes, err := env.svc.SearchJavaClasses(ctx, actor, siteID, javainspector.ClassesSearchRequest{Pattern: "java.lang.String", Match: "exact", PageSize: 5}); err != nil || envRes.Status != "ok" {
		t.Fatalf("SearchJavaClasses: env=%+v err=%v", envRes, err)
	}
	if _, err := env.svc.UnloadSitePlugin(ctx, actor, siteID, assets.PluginIDJavaInspector); err != nil {
		t.Fatalf("UnloadSitePlugin(java.inspector batch 1): %v", err)
	}
	if envRes, err := env.svc.InspectJavaObjectRoots(ctx, actor, siteID); err != nil || envRes.Status != "ok" {
		t.Fatalf("InspectJavaObjectRoots: env=%+v err=%v", envRes, err)
	}
	if envRes, err := env.svc.InspectJavaClassloaders(ctx, actor, siteID, javainspector.ClassloadersTreeRequest{}); err != nil || envRes.Status != "ok" {
		t.Fatalf("InspectJavaClassloaders: env=%+v err=%v", envRes, err)
	}
	if _, err := env.svc.UnloadSitePlugin(ctx, actor, siteID, assets.PluginIDJavaInspector); err != nil {
		t.Fatalf("UnloadSitePlugin(java.inspector batch 2): %v", err)
	}
}

func assertJavaMatrixDesktopScreenshot(t *testing.T, ctx context.Context, env *testEnv, actor app.Actor, siteID string) {
	t.Helper()
	probe, err := env.svc.ExecSitePlugin(ctx, actor, siteID, app.ExecSitePluginInput{
		BuiltinID: assets.PluginIDDesktopScreenshot,
		Args:      map[string]string{"action": "probe"},
	})
	if err != nil {
		t.Fatalf("desktop.screenshot probe: %v", err)
	}
	if probe.Result["ok"] != "1" || probe.Result["runtime"] != "java" {
		t.Fatalf("desktop.screenshot probe result = %+v", probe.Result)
	}
	if probe.Result["supported"] == "0" && strings.TrimSpace(probe.Result["reason_code"]) == "" {
		t.Fatalf("desktop.screenshot probe unavailable without reason_code: %+v", probe.Result)
	}

	if _, err := env.svc.ExecSitePlugin(ctx, actor, siteID, app.ExecSitePluginInput{
		BuiltinID: assets.PluginIDDesktopScreenshot,
		Args:      map[string]string{"action": "invalid"},
	}); !errors.Is(err, app.ErrInvalidInput) {
		t.Fatalf("desktop.screenshot invalid action error = %v, want ErrInvalidInput", err)
	}

	_, err = env.svc.ExecSitePlugin(ctx, actor, siteID, app.ExecSitePluginInput{
		BuiltinID: assets.PluginIDDesktopScreenshot,
		Args: map[string]string{
			"action":        "capture",
			"allowed_roots": "/tmp",
		},
	})
	var dsErr *desktopscreenshot.Error
	if !errors.As(err, &dsErr) || dsErr.Code != desktopscreenshot.CodePermissionDenied || dsErr.ReasonCode != desktopscreenshot.ReasonPathRequiredForAllowedRoots {
		t.Fatalf("desktop.screenshot allowed_roots denial error = %v, want %s/%s", err, desktopscreenshot.CodePermissionDenied, desktopscreenshot.ReasonPathRequiredForAllowedRoots)
	}

	capResp, err := env.svc.ExecSitePlugin(ctx, actor, siteID, app.ExecSitePluginInput{
		BuiltinID: assets.PluginIDDesktopScreenshot,
		Args: map[string]string{
			"action": "capture",
			"inline": "1",
		},
	})
	if err != nil {
		t.Fatalf("desktop.screenshot capture transport: %v", err)
	}
	if probe.Result["supported"] == "0" {
		if capResp.Result["ok"] != "0" || strings.TrimSpace(capResp.Result["error_code"]) == "" || capResp.Result["reason_code"] != probe.Result["reason_code"] {
			t.Fatalf("desktop.screenshot headless capture result = %+v, want ok=0 reason_code=%q", capResp.Result, probe.Result["reason_code"])
		}
	} else if capResp.Result["ok"] != "1" || capResp.Result["mime_type"] != "image/png" {
		t.Fatalf("desktop.screenshot graphical capture result = %+v", capResp.Result)
	}
}

func assertJavaMatrixLinuxPrivAudit(t *testing.T, ctx context.Context, env *testEnv, actor app.Actor, siteID string) {
	t.Helper()
	noProbe := false
	report, err := env.svc.RunLinuxPrivAudit(ctx, actor, siteID, linuxaudit.AuditRequest{
		Action:      linuxaudit.ActionAll,
		ProbeK8sAPI: &noProbe,
		ProbeIMDS:   &noProbe,
		TimeoutMS:   15000,
	})
	if err != nil {
		t.Fatalf("RunLinuxPrivAudit: %v", err)
	}
	if report == nil || report.PluginVer != linuxaudit.PluginVer || report.Action != linuxaudit.ActionAll {
		t.Fatalf("RunLinuxPrivAudit unexpected report: %+v", report)
	}
	hist, err := env.svc.ListLinuxPrivAuditHistory(ctx, siteID, 10)
	if err != nil || len(hist) == 0 {
		t.Fatalf("ListLinuxPrivAuditHistory failed: len=%d err=%v", len(hist), err)
	}
}
