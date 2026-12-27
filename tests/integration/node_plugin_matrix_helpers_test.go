package integration_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/httprepeater"
)

func runNodeMatrixFullPluginsSuite(
	t *testing.T,
	ctx context.Context,
	ctr *nodeMatrixContainer,
	target nodeMatrixTarget,
) {
	t.Helper()
	env := newTestEnv(t)
	actor := app.AdminActor()

	site, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
		Name:    "Node " + target.version + " full-plugins",
		Runtime: "nodejs",
	})
	if err != nil {
		t.Fatalf("CreateSite(plugins): %v", err)
	}

	gen, err := env.svc.GenerateScriptWithRequest(ctx, actor, site.ID, app.GenerateScriptRequest{Profile: "cjs"})
	if err != nil {
		t.Fatalf("GenerateScriptWithRequest(plugins): %v", err)
	}
	ctr.deployMiddleware(t, ctx, nodeMatrixScriptFilename("plugins", "cjs"), gen.Content, "install", "cjs", nil)

	runNodeFullPluginsSuite(
		t, ctx, env, actor, site.ID, ctr.baseURL+nodeMatrixBusinessPath,
		target, 8080, nodeMatrixBusinessPath,
		func(name, command string) bool {
			return strings.Contains(strings.ToLower(name), "node") || strings.Contains(strings.ToLower(command), "worker.cjs")
		},
		func() string { return readContainerLogs(ctr.ctr) },
	)
}

func runNodeFullPluginsSuite(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	endpoint string,
	target nodeMatrixTarget,
	openPort int,
	businessPath string,
	matchesProcess func(name, command string) bool,
	containerLogs func() string,
) {
	t.Helper()
	if _, err := env.svc.UpdateSite(ctx, siteID, app.UpdateSiteInput{Endpoint: &endpoint}); err != nil {
		t.Fatalf("UpdateSite(plugins): %v", err)
	}
	connRes, err := env.svc.ConnectSite(ctx, actor, siteID)
	if err != nil {
		t.Fatalf("ConnectSite(plugins) %s: %v\n%s", endpoint, err, containerLogs())
	}

	assertNodeMatrixPluginDiag(t, ctx, env, actor, siteID, target, connRes)
	assertMatrixPluginDispatch(t, ctx, env, actor, siteID, target.expectedPluginVariants)

	t.Run("fs_manager", func(t *testing.T) {
		assertMatrixFSManagerAllActions(t, ctx, env, actor, siteID, matrixFSManagerOptions{
			Prefix:               "node-plugins-" + target.version,
			CacheDirect:          true,
			TestWebSocketStreams: true,
		})
	})
	t.Run("cmd_exec", func(t *testing.T) {
		assertMatrixCmdExecAllActions(t, ctx, env, actor, siteID, matrixCmdExecOptions{
			WantBackend:          "child_process.spawnSync",
			HasBash:              target.hasBash,
			ExpectBashExecFailed: !target.hasBash,
		})
	})
	t.Run("net_port_scan", func(t *testing.T) {
		assertMatrixPortScanAllActions(t, ctx, env, actor, siteID, matrixPortScanOptions{
			OpenPort:            openPort,
			WantBackend:         "net",
			CheckNonRiskCatalog: true,
			TestWebSocketMux:    true,
		})
	})
	t.Run("sys_proc_net", func(t *testing.T) {
		assertMatrixProcNetAllModes(t, ctx, env, actor, siteID, matrixProcNetOptions{
			OpenPort:              openPort,
			MatchesProcess:        matchesProcess,
			ProcessDesc:           "Node.js",
			RequirePIDCorrelation: true,
		})
	})
	t.Run("net_http_repeater", func(t *testing.T) {
		assertNodeMatrixHTTPRepeaterAllActions(t, ctx, env, actor, siteID, openPort, businessPath)
	})
	t.Run("net_http_download", func(t *testing.T) {
		sourceURL := fmt.Sprintf("http://127.0.0.1:%d%s", openPort, businessPath)
		wantMarker := `"business_ok":true`
		if businessPath != nodeMatrixBusinessPath {
			wantMarker = "_next/static"
		}
		assertMatrixHTTPDownloadWithMarker(t, ctx, env, actor, siteID, sourceURL, wantMarker)
	})
	t.Run("db_manager", func(t *testing.T) {
		assertMatrixDBManager(t, ctx, env, actor, siteID, "postgresql", "nodejs")
	})
	t.Run("db_inspector", func(t *testing.T) {
		assertMatrixDBInspector(t, ctx, env, actor, siteID, "nodejs")
	})
	t.Run("archive_pack", func(t *testing.T) {
		assertMatrixArchivePack(t, ctx, env, actor, siteID, "node-"+target.version)
	})
	t.Run("net_recon", func(t *testing.T) {
		assertMatrixReconAllActions(t, ctx, env, actor, siteID)
	})
	t.Run("plugin_lifecycle", func(t *testing.T) {
		assertNodeMatrixPluginLifecycle(t, ctx, env, actor, siteID, target.expectedPluginVariants, openPort)
	})
}

func assertNodeMatrixPluginDiag(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	target nodeMatrixTarget,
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
	assertNodeMatrixDiagnostics(t, &sysInfo, target)
}

func assertNodeMatrixHTTPRepeaterAllActions(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	openPort int,
	businessPath string,
) {
	t.Helper()
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", openPort)
	targetURL := baseURL + businessPath
	isBusinessJSON := businessPath == nodeMatrixBusinessPath

	opts := matrixHTTPRepeaterOptions{
		TargetURL:           targetURL,
		WantBackends:        []string{"http"},
		Auth:                httprepeater.AuthConfig{Type: "api_key", Key: "X-API-Key", Value: "node-repeater-key", In: "header"},
		ProbeHeaderValue:    "node-matrix",
		ExpectRawReqSubstrs: []string{"X-API-Key: node-repeater-key"},
		TestWebSocketMux:    true,
	}
	if isBusinessJSON {
		jsonPayload := `{"probe":"node-repeater","n":42}`
		sum := sha256.Sum256([]byte(jsonPayload))
		opts.ExpectBodySubstr = `"business_ok":true`
		opts.ExpectQueryInBody = true
		opts.CheckPOSTJSON = true
		opts.POSTJSONPayload = jsonPayload
		opts.ExpectPOSTSubstrs = []string{`"method":"POST"`, hex.EncodeToString(sum[:])}
		opts.CheckFormData = true
		opts.FormDataFileContent = "node-file-data"
		opts.ExpectFormBodySubstr = `"business_ok":true`
	} else {
		opts.ExpectBodySubstr = "_next/static"
		opts.AltURL = baseURL + "/noone-repeater-missing-404"
		opts.ExpectAltStatus = http.StatusNotFound
	}
	assertMatrixHTTPRepeaterCommon(t, ctx, env, actor, siteID, opts)
}

func assertNodeMatrixPluginLifecycle(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	expectedVariants map[string]string,
	openPort int,
) {
	t.Helper()
	assertMatrixRemotePluginCache(t, ctx, env, actor, siteID, matrixRemotePluginCacheOptions{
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
		ExpectedVariants: expectedVariants,
		OpenPort:         openPort,
	})
}
