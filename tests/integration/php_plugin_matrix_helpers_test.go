package integration_test

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/httprepeater"
)

func phpMatrixFSManagerOptions(t *testing.T, target phpMatrixTarget) matrixFSManagerOptions {
	t.Helper()
	fsArt, err := assets.ResolvePluginArtifact(assets.PluginIDFsManager, assets.BuildTargetProfile("php", "linux", "/", target.phpPrefix+"0", ""))
	if err != nil {
		t.Fatalf("ResolvePluginArtifact(fs.manager): %v", err)
	}
	return matrixFSManagerOptions{
		Prefix:           "php-plugins-" + target.version,
		DirectPayloadB64: base64.StdEncoding.EncodeToString(fsArt.Payload),
		CacheDirect:      target.expectCacheMode == "apcu",
	}
}

func phpMatrixCmdExecOptions(target phpMatrixTarget) matrixCmdExecOptions {
	return matrixCmdExecOptions{
		WantBackend:                "proc_open",
		HasBash:                    target.expectBash,
		RequireNonEmptyBashVersion: target.expectedPluginVariants[assets.PluginIDCmdExec] == "php80-unix",
	}
}

func phpMatrixProcNetOptions(target phpMatrixTarget) matrixProcNetOptions {
	var matcher func(name, command string) bool
	if len(target.procNameHints) > 0 {
		matcher = func(name, command string) bool {
			lname := strings.ToLower(name)
			lcmd := strings.ToLower(command)
			for _, hint := range target.procNameHints {
				h := strings.ToLower(hint)
				if strings.Contains(lname, h) || strings.Contains(lcmd, h) {
					return true
				}
			}
			return false
		}
	}
	return matrixProcNetOptions{
		OpenPort:              target.portScanTargetPort,
		MatchesProcess:        matcher,
		ProcessDesc:           fmt.Sprint(target.procNameHints),
		RequirePIDCorrelation: target.requirePIDCorrelation,
	}
}

func phpMatrixHTTPRepeaterOptions(target phpMatrixTarget) matrixHTTPRepeaterOptions {
	baseURL := target.httpRepeaterBaseURL
	if baseURL == "" {
		port := target.portScanTargetPort
		if port <= 0 {
			port = 80
		}
		baseURL = fmt.Sprintf("http://127.0.0.1:%d", port)
	}
	businessURL := baseURL + "/" + phpMatrixBusinessName
	return matrixHTTPRepeaterOptions{
		TargetURL:           businessURL,
		WantBackends:        []string{"curl", "stream"},
		Auth:                httprepeater.AuthConfig{Type: "bearer", Token: "php-repeater-token"},
		ProbeHeaderValue:    "php-matrix",
		ExpectBodySubstr:    `"business_ok":true`,
		ExpectRawReqSubstrs: []string{"Authorization: Bearer php-repeater-token"},
		CheckPOSTJSON:       true,
		POSTJSONPayload:     `{"probe":"php-repeater"}`,
		ExpectPOSTSubstrs:   []string{`"business_ok":true`},
		CheckFormData:       true,
		FormDataFileContent: "php-file-data",
		AltURL:              businessURL + "?noone_status=404",
		ExpectAltStatus:     http.StatusNotFound,
	}
}

func runPHPMatrixFullPluginsSuite(
	t *testing.T,
	ctx context.Context,
	cfg phpMatrixSuiteConfig,
	ctr *phpMatrixContainer,
	target phpMatrixTarget,
) {
	t.Helper()
	env := newTestEnv(t)
	actor := app.AdminActor()

	gateValue := phpMatrixGateValue(cfg.gateValue, "plugins")
	tp := phpMatrixTrafficProfile("php-matrix-plugins", gateValue)
	site, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
		Name:           cfg.sitePrefix + " " + target.version + " full-plugins",
		Runtime:        "php",
		TrafficProfile: tp,
	})
	if err != nil {
		t.Fatalf("CreateSite(plugins): %v", err)
	}
	gen := generatePHPMatrixScript(t, ctx, env.svc, site.ID, "standalone")
	scriptName := phpMatrixScriptFilename("plugins")
	remote := ctr.writeFile(t, ctx, scriptName, gen.Content)
	defer ctr.removeFile(remote)

	endpoint := ctr.baseURL + "/" + scriptName
	if _, err := env.svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &endpoint}); err != nil {
		t.Fatalf("UpdateSite(plugins): %v", err)
	}
	connRes, err := env.svc.ConnectSite(ctx, actor, site.ID)
	if err != nil {
		t.Fatalf("ConnectSite(plugins) %s: %v\n%s", endpoint, err, ctr.diagnostics())
	}

	assertPHPMatrixPluginDiag(t, ctx, env, actor, site.ID, target, connRes)
	assertMatrixPluginDispatch(t, ctx, env, actor, site.ID, target.expectedPluginVariants)

	t.Run("fs_manager", func(t *testing.T) {
		assertMatrixFSManagerAllActions(t, ctx, env, actor, site.ID, phpMatrixFSManagerOptions(t, target))
	})
	t.Run("cmd_exec", func(t *testing.T) {
		assertMatrixCmdExecAllActions(t, ctx, env, actor, site.ID, phpMatrixCmdExecOptions(target))
	})
	t.Run("net_port_scan", func(t *testing.T) {
		assertMatrixPortScanAllActions(t, ctx, env, actor, site.ID, matrixPortScanOptions{
			OpenPort:    target.portScanTargetPort,
			WantBackend: "stream",
		})
	})
	t.Run("sys_proc_net", func(t *testing.T) {
		assertMatrixProcNetAllModes(t, ctx, env, actor, site.ID, phpMatrixProcNetOptions(target))
	})
	t.Run("net_http_repeater", func(t *testing.T) {
		assertMatrixHTTPRepeaterCommon(t, ctx, env, actor, site.ID, phpMatrixHTTPRepeaterOptions(target))
	})
	t.Run("net_http_download", func(t *testing.T) {
		assertPHPMatrixHTTPDownload(t, ctx, env, actor, site.ID, target)
	})
	t.Run("db_manager", func(t *testing.T) {
		assertMatrixDBManager(t, ctx, env, actor, site.ID, "sqlite", "php")
	})
	t.Run("db_inspector", func(t *testing.T) {
		assertMatrixDBInspector(t, ctx, env, actor, site.ID, "php")
	})
	t.Run("archive_pack", func(t *testing.T) {
		assertMatrixArchivePack(t, ctx, env, actor, site.ID, "php-"+target.version)
	})
	t.Run("net_recon", func(t *testing.T) {
		assertMatrixReconAllActions(t, ctx, env, actor, site.ID)
	})
	t.Run("plugin_lifecycle", func(t *testing.T) {
		assertPHPMatrixPluginLifecycle(t, ctx, env, actor, site.ID, target)
	})
}

func assertPHPMatrixPluginDiag(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	target phpMatrixTarget,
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
	assertPHPMatrixDiagnostics(t, &sysInfo, target)
	if !sysInfo.Capabilities.FSRead || !sysInfo.Capabilities.ExecSubprocess || !sysInfo.Capabilities.OutboundTCP {
		t.Fatalf("expected fs_read, exec_subprocess, outbound_tcp capabilities enabled: %+v", sysInfo.Capabilities)
	}
}

func assertPHPMatrixPluginLifecycle(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	target phpMatrixTarget,
) {
	t.Helper()
	wantCacheMode := target.expectCacheMode
	if wantCacheMode == "" {
		wantCacheMode = "none"
	}
	assertMatrixRemotePluginCache(t, ctx, env, actor, siteID, matrixRemotePluginCacheOptions{
		ExpectCacheMode: wantCacheMode,
		ExpectedLoadedIDs: []string{
			assets.PluginIDDiagSysInfo,
			assets.PluginIDFsManager,
			assets.PluginIDCmdExec,
			assets.PluginIDPortScan,
			assets.PluginIDProcNet,
			assets.PluginIDHttpRepeater,
			assets.PluginIDHTTPDownload,
			assets.PluginIDDBManager,
			assets.PluginIDDBInspector,
			assets.PluginIDArchivePack,
			assets.PluginIDRecon,
		},
		ExpectedVariants: target.expectedPluginVariants,
		OpenPort:         target.portScanTargetPort,
	})
}
