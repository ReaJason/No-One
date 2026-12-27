package integration_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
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
	"noone/internal/cmdexec"
	"noone/internal/dbmanager"
	"noone/internal/desktopscreenshot"
	"noone/internal/diag"
	"noone/internal/fsmanager"
	"noone/internal/httprepeater"
	"noone/internal/javacontainer"
	"noone/internal/javagen"
	"noone/internal/javainspector"
	"noone/internal/linuxaudit"
	"noone/internal/portscan"
	"noone/internal/procnet"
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
	assertJavaMatrixPluginDispatch(t, ctx, env, actor, site.ID, target.expectedPluginVariants)

	httpPort := javaMatrixTargetHTTPPort(target)
	t.Run("fs_manager", func(t *testing.T) {
		assertJavaMatrixFSManagerAllActions(t, ctx, env, actor, site.ID, target.version)
	})
	t.Run("cmd_exec", func(t *testing.T) {
		assertJavaMatrixCmdExecAllActions(t, ctx, env, actor, site.ID)
	})
	t.Run("net_port_scan", func(t *testing.T) {
		assertJavaMatrixPortScanAllActions(t, ctx, env, actor, site.ID, httpPort)
	})
	t.Run("sys_proc_net", func(t *testing.T) {
		assertJavaMatrixProcNetAllModes(t, ctx, env, actor, site.ID, httpPort, target.targetJDK >= 7)
	})
	t.Run("net_http_repeater", func(t *testing.T) {
		assertJavaMatrixHTTPRepeaterAllActions(t, ctx, env, actor, site.ID, httpPort, ctr.contextPath, target.expectedPluginVariants[assets.PluginIDHttpRepeater])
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
		assertJavaMatrixArchivePack(t, ctx, env, actor, site.ID)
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
		assertJavaMatrixDBManager(t, ctx, env, actor, site.ID)
	})
	t.Run("db_inspector", func(t *testing.T) {
		assertJavaMatrixDBInspector(t, ctx, env, actor, site.ID)
	})
	t.Run("net_recon", func(t *testing.T) {
		assertJavaMatrixReconAllActions(t, ctx, env, actor, site.ID)
	})
	t.Run("desktop_screenshot", func(t *testing.T) {
		assertJavaMatrixDesktopScreenshot(t, ctx, env, actor, site.ID)
	})
	t.Run("linux_priv_audit", func(t *testing.T) {
		assertJavaMatrixLinuxPrivAudit(t, ctx, env, actor, site.ID)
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
	var sysInfo diag.SysInfoSnapshot
	if err := json.Unmarshal([]byte(stored.BodyJSON), &sysInfo); err != nil {
		t.Fatalf("unmarshal diag.sys_info snapshot: %v", err)
	}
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

func assertJavaMatrixPluginDispatch(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	expectedVariants map[string]string,
) {
	t.Helper()
	resp, err := env.svc.ListSitePlugins(ctx, actor, siteID)
	if err != nil {
		t.Fatalf("ListSitePlugins: %v", err)
	}
	byID := make(map[string]app.BuiltinPluginDescriptor, len(resp.Builtins))
	for _, b := range resp.Builtins {
		byID[b.PluginID] = b
	}
	for pluginID, wantVariant := range expectedVariants {
		desc, ok := byID[pluginID]
		if !ok {
			t.Fatalf("builtin plugin %q missing from ListSitePlugins", pluginID)
		}
		if !desc.Supported || desc.SizeBytes <= 0 {
			t.Fatalf("builtin plugin %q unsupported or empty: %+v", pluginID, desc)
		}
		if desc.Variant != wantVariant {
			t.Fatalf("plugin %s scheduled variant = %q, want %q", pluginID, desc.Variant, wantVariant)
		}
	}
}

func assertJavaMatrixFSManagerAllActions(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	version string,
) {
	t.Helper()
	safeVer := strings.NewReplacer(".", "-", "/", "-").Replace(version)
	workDir := fmt.Sprintf("/tmp/noone-plugins-%s-%d", safeVer, time.Now().UnixNano())
	roots := []string{workDir}

	// Ensure workDir cleanup even if an assertion fails mid-test.
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, _ = env.svc.FileDelete(cleanCtx, actor, siteID, fsmanager.DeleteRequest{
			Path:         workDir,
			Recursive:    true,
			AllowedRoots: []string{"/tmp"},
		})
	})

	// 1. mkdir (create_parents + allowed_roots denial)
	nestedDir := workDir + "/nested/sub"
	mkResp, err := env.svc.FileMkdir(ctx, actor, siteID, fsmanager.MkdirRequest{
		Path:          nestedDir,
		CreateParents: true,
		AllowedRoots:  roots,
	})
	if err != nil {
		t.Fatalf("FileMkdir(%s): %v", nestedDir, err)
	}
	if mkResp.ResolvedPath != nestedDir {
		t.Fatalf("FileMkdir resolved_path = %q, want %q", mkResp.ResolvedPath, nestedDir)
	}
	if _, err := env.svc.FileMkdir(ctx, actor, siteID, fsmanager.MkdirRequest{
		Path:         "/etc/noone-denied-dir",
		AllowedRoots: roots,
	}); !isFSErrorCode(err, "permission_denied") {
		t.Fatalf("FileMkdir outside allowed_roots: got %v, want permission_denied", err)
	}

	// 2. write (create_parents, overwrite=false conflict, overwrite=true, binary payload)
	samplePath := workDir + "/nested/sample.txt"
	sampleV1 := "line-1\nline-2\nline-3\nline-4\nline-5\nline-6\n"
	writeResp, err := env.svc.FileWrite(ctx, actor, siteID, fsmanager.WriteRequest{
		Path:          samplePath,
		Content:       []byte(sampleV1),
		CreateParents: true,
		Overwrite:     false,
		AllowedRoots:  roots,
	})
	if err != nil {
		t.Fatalf("FileWrite(sample v1): %v", err)
	}
	if writeResp.BytesWritten != int64(len(sampleV1)) || writeResp.Mtime <= 0 {
		t.Fatalf("unexpected FileWrite response: %+v", writeResp)
	}
	if _, err := env.svc.FileWrite(ctx, actor, siteID, fsmanager.WriteRequest{
		Path:         samplePath,
		Content:      []byte("should-fail"),
		Overwrite:    false,
		AllowedRoots: roots,
	}); !isFSErrorCode(err, "already_exists") {
		t.Fatalf("FileWrite(overwrite=false) on existing file: got %v, want already_exists", err)
	}
	sampleV2 := "alpha-1\nbeta-2\ngamma-3\ndelta-4\nepsilon-5\nzeta-6\n"
	if _, err := env.svc.FileWrite(ctx, actor, siteID, fsmanager.WriteRequest{
		Path:         samplePath,
		Content:      []byte(sampleV2),
		Overwrite:    true,
		AllowedRoots: roots,
	}); err != nil {
		t.Fatalf("FileWrite(sample v2 overwrite=true): %v", err)
	}

	// Write extra files of distinct sizes + a binary file for list sort/pagination & binary read.
	binPath := workDir + "/nested/bin.dat"
	binBytes := []byte{0x00, 0x01, 0x02, 0x7f, 0x80, 0xfe, 0xff, 'N', 'O', 'O', 'N', 'E'}
	if _, err := env.svc.FileWrite(ctx, actor, siteID, fsmanager.WriteRequest{
		Path:         binPath,
		Content:      binBytes,
		Overwrite:    true,
		AllowedRoots: roots,
	}); err != nil {
		t.Fatalf("FileWrite(bin.dat): %v", err)
	}
	largeTextPath := workDir + "/nested/large.txt"
	largeText := strings.Repeat("0123456789abcdef", 64) // 1024 bytes
	if _, err := env.svc.FileWrite(ctx, actor, siteID, fsmanager.WriteRequest{
		Path:         largeTextPath,
		Content:      []byte(largeText),
		Overwrite:    true,
		AllowedRoots: roots,
	}); err != nil {
		t.Fatalf("FileWrite(large.txt): %v", err)
	}

	// 3. list (default, sort=size desc via plugin, sort=mtime asc, pagination page=1/2, allowed_roots check)
	nestedRoot := workDir + "/nested"
	listDefault, err := env.svc.FileList(ctx, actor, siteID, fsmanager.ListRequest{
		Path:         nestedRoot,
		Page:         1,
		PageSize:     50,
		AllowedRoots: roots,
	})
	if err != nil {
		t.Fatalf("FileList(default): %v", err)
	}
	if listDefault.Total != 4 || len(listDefault.Entries) != 4 {
		t.Fatalf("FileList(default) total=%d entries=%d, want 4", listDefault.Total, len(listDefault.Entries))
	}
	if listDefault.Entries[0].Name != "sub" || listDefault.Entries[0].Type != "dir" {
		t.Fatalf("FileList(default) expected directory 'sub' first, got %+v", listDefault.Entries[0])
	}

	// Non-default sort forces the fs.manager plugin handleList path (bypassing declarative fs.stat_read).
	listSizeDesc, err := env.svc.FileList(ctx, actor, siteID, fsmanager.ListRequest{
		Path:         nestedRoot,
		Page:         1,
		PageSize:     50,
		Sort:         "size",
		Order:        "desc",
		AllowedRoots: roots,
	})
	if err != nil {
		t.Fatalf("FileList(size desc): %v", err)
	}
	if listSizeDesc.Entries[0].Type != "dir" || listSizeDesc.Entries[1].Name != "large.txt" {
		t.Fatalf("FileList(size desc) unexpected order: %+v", listSizeDesc.Entries)
	}
	if _, err := env.svc.FileList(ctx, actor, siteID, fsmanager.ListRequest{
		Path:         nestedRoot,
		Page:         1,
		PageSize:     50,
		Sort:         "mtime",
		Order:        "asc",
		AllowedRoots: roots,
	}); err != nil {
		t.Fatalf("FileList(mtime asc): %v", err)
	}

	// Multi-page listing also exercises plugin pagination.
	page1, err := env.svc.FileList(ctx, actor, siteID, fsmanager.ListRequest{
		Path:         nestedRoot,
		Page:         1,
		PageSize:     2,
		AllowedRoots: roots,
	})
	if err != nil {
		t.Fatalf("FileList(page 1): %v", err)
	}
	if !page1.HasMore || len(page1.Entries) != 2 {
		t.Fatalf("FileList(page 1) expected has_more=true len=2, got has_more=%v len=%d", page1.HasMore, len(page1.Entries))
	}
	page2, err := env.svc.FileList(ctx, actor, siteID, fsmanager.ListRequest{
		Path:         nestedRoot,
		Page:         2,
		PageSize:     2,
		AllowedRoots: roots,
	})
	if err != nil {
		t.Fatalf("FileList(page 2): %v", err)
	}
	if page2.HasMore || len(page2.Entries) != 2 {
		t.Fatalf("FileList(page 2) expected has_more=false len=2, got has_more=%v len=%d", page2.HasMore, len(page2.Entries))
	}
	if _, err := env.svc.FileList(ctx, actor, siteID, fsmanager.ListRequest{
		Path:         "/",
		AllowedRoots: roots,
	}); !isFSErrorCode(err, "permission_denied") {
		t.Fatalf("FileList outside allowed_roots: got %v, want permission_denied", err)
	}

	// 4. read (bytes with offset/limit, lines mode via plugin, binary detection, invalid_range & path_not_found)
	readBytesResp, err := env.svc.FileRead(ctx, actor, siteID, fsmanager.ReadRequest{
		Path:         samplePath,
		Mode:         "bytes",
		Offset:       8,
		Limit:        14,
		AllowedRoots: roots,
	})
	if err != nil {
		t.Fatalf("FileRead(bytes): %v", err)
	}
	if readBytesResp.IsBinary || readBytesResp.ContentText != sampleV2[8:22] || readBytesResp.NextOffset != 22 || readBytesResp.EOF {
		t.Fatalf("FileRead(bytes) unexpected result: %+v", readBytesResp)
	}

	readLinesResp, err := env.svc.FileRead(ctx, actor, siteID, fsmanager.ReadRequest{
		Path:         samplePath,
		Mode:         "lines",
		StartLine:    2,
		Limit:        3,
		AllowedRoots: roots,
	})
	if err != nil {
		t.Fatalf("FileRead(lines 2..4): %v", err)
	}
	wantLines := "beta-2\ngamma-3\ndelta-4\n"
	if readLinesResp.ContentText != wantLines || readLinesResp.EOF {
		t.Fatalf("FileRead(lines 2..4) got content=%q eof=%v, want %q eof=false", readLinesResp.ContentText, readLinesResp.EOF, wantLines)
	}
	readTailLines, err := env.svc.FileRead(ctx, actor, siteID, fsmanager.ReadRequest{
		Path:         samplePath,
		Mode:         "lines",
		StartLine:    5,
		Limit:        10,
		AllowedRoots: roots,
	})
	if err != nil {
		t.Fatalf("FileRead(lines tail): %v", err)
	}
	if readTailLines.ContentText != "epsilon-5\nzeta-6\n" || !readTailLines.EOF {
		t.Fatalf("FileRead(lines tail) unexpected result: %+v", readTailLines)
	}

	readBinResp, err := env.svc.FileRead(ctx, actor, siteID, fsmanager.ReadRequest{
		Path:         binPath,
		Mode:         "bytes",
		Offset:       0,
		Limit:        64,
		AllowedRoots: roots,
	})
	if err != nil {
		t.Fatalf("FileRead(binary): %v", err)
	}
	if !readBinResp.IsBinary || readBinResp.Encoding != "binary" || !bytes.Equal(readBinResp.Content, binBytes) || readBinResp.ContentHex == "" {
		t.Fatalf("FileRead(binary) unexpected result: is_binary=%v enc=%q len=%d hex=%q", readBinResp.IsBinary, readBinResp.Encoding, len(readBinResp.Content), readBinResp.ContentHex)
	}
	if _, err := env.svc.FileRead(ctx, actor, siteID, fsmanager.ReadRequest{
		Path:         samplePath,
		Mode:         "bytes",
		Offset:       99999,
		Limit:        16,
		AllowedRoots: roots,
	}); !isFSErrorCode(err, "invalid_range") {
		t.Fatalf("FileRead(invalid_range): got %v, want invalid_range", err)
	}
	if _, err := env.svc.FileRead(ctx, actor, siteID, fsmanager.ReadRequest{
		Path:         workDir + "/missing.txt",
		Mode:         "bytes",
		AllowedRoots: roots,
	}); !isFSErrorCode(err, "path_not_found") {
		t.Fatalf("FileRead(missing): got %v, want path_not_found", err)
	}

	// 5. upload (multi-chunk SHA-256, multi-chunk MD5, overwrite=false conflict, explicit abort=1)
	uploadData := bytes.Repeat([]byte("NOONE-CHUNK-DATA-0123456789ABCDEF"), 320) // 10,560 bytes -> 3 chunks at 4096
	shaSum := sha256.Sum256(uploadData)
	wantSHA := hex.EncodeToString(shaSum[:])
	md5Sum := md5.Sum(uploadData)
	wantMD5 := hex.EncodeToString(md5Sum[:])

	uploadSHAPath := workDir + "/uploaded-sha.bin"
	upSHAResp, err := env.svc.FileUploadReaderWithOptions(ctx, actor, siteID, uploadSHAPath, bytes.NewReader(uploadData), int64(len(uploadData)), true, fsmanager.TransferOptions{
		ChunkSize:         4096,
		ChecksumAlgorithm: fsmanager.ChecksumSHA256,
	}, roots)
	if err != nil {
		t.Fatalf("FileUpload(sha256): %v", err)
	}
	if upSHAResp.ReceivedBytes != int64(len(uploadData)) || upSHAResp.Chunks != 3 || !upSHAResp.ChecksumVerified || upSHAResp.SHA256 != wantSHA {
		t.Fatalf("FileUpload(sha256) unexpected response: %+v (want sha=%s)", upSHAResp, wantSHA)
	}

	uploadMD5Path := workDir + "/uploaded-md5.bin"
	upMD5Resp, err := env.svc.FileUploadReaderWithOptions(ctx, actor, siteID, uploadMD5Path, bytes.NewReader(uploadData), int64(len(uploadData)), true, fsmanager.TransferOptions{
		ChunkSize:         4096,
		ChecksumAlgorithm: fsmanager.ChecksumMD5,
	}, roots)
	if err != nil {
		t.Fatalf("FileUpload(md5): %v", err)
	}
	if upMD5Resp.ReceivedBytes != int64(len(uploadData)) || upMD5Resp.Chunks != 3 || !upMD5Resp.ChecksumVerified || upMD5Resp.MD5 != wantMD5 {
		t.Fatalf("FileUpload(md5) unexpected response: %+v (want md5=%s)", upMD5Resp, wantMD5)
	}

	noOverwrite := false
	if _, err := env.svc.FileUploadReaderWithOptions(ctx, actor, siteID, uploadSHAPath, bytes.NewReader([]byte("dup")), 3, false, fsmanager.TransferOptions{
		ChunkSize:         4096,
		ChecksumAlgorithm: fsmanager.ChecksumNone,
		Overwrite:         &noOverwrite,
	}, roots); !isFSErrorCode(err, "already_exists") {
		t.Fatalf("FileUpload(overwrite=false) on existing target: got %v, want already_exists", err)
	}

	// Explicit upload + abort=1 action directly against fs.manager plugin.
	abortedPath := workDir + "/aborted-upload.bin"
	uploadID := fmt.Sprintf("abort%d", time.Now().UnixNano()%1000000)
	stageResp, err := env.svc.ExecSitePlugin(ctx, actor, siteID, app.ExecSitePluginInput{
		PluginID:  fsmanager.PluginID,
		PluginVer: fsmanager.PluginVer,
		Cache:     true,
		Args: map[string]string{
			"action":        "upload",
			"upload_id":     uploadID,
			"path":          abortedPath,
			"offset":        "0",
			"chunk":         "partial-chunk-before-abort",
			"final":         "0",
			"allowed_roots": workDir,
		},
	})
	if err != nil || stageResp.Result["ok"] != "1" {
		t.Fatalf("fs.manager upload stage before abort failed: resp=%+v err=%v", stageResp, err)
	}
	abortResp, err := env.svc.ExecSitePlugin(ctx, actor, siteID, app.ExecSitePluginInput{
		PluginID:  fsmanager.PluginID,
		PluginVer: fsmanager.PluginVer,
		Cache:     true,
		Args: map[string]string{
			"action":        "upload",
			"upload_id":     uploadID,
			"abort":         "1",
			"allowed_roots": workDir,
		},
	})
	if err != nil || abortResp.Result["ok"] != "1" || abortResp.Result["aborted"] != "1" {
		t.Fatalf("fs.manager upload abort failed: resp=%+v err=%v", abortResp, err)
	}
	if exists, err := env.svc.FilePathExistsWithRoots(ctx, siteID, abortedPath, roots); err != nil || exists {
		t.Fatalf("aborted upload target should not exist: exists=%v err=%v", exists, err)
	}

	// 6. download (multi-chunk SHA-256 & MD5 + byte-for-byte integrity)
	localDir := t.TempDir()
	dlSHADest := filepath.Join(localDir, "dl-sha.bin")
	dlSHAResp, err := env.svc.FileDownloadToFileWithOptions(ctx, actor, siteID, uploadSHAPath, dlSHADest, fsmanager.TransferOptions{
		ChunkSize:         4096,
		ChecksumAlgorithm: fsmanager.ChecksumSHA256,
	}, roots, false)
	if err != nil {
		t.Fatalf("FileDownload(sha256): %v", err)
	}
	if dlSHAResp.FileSize != int64(len(uploadData)) || dlSHAResp.Chunks != 3 || !dlSHAResp.ChecksumVerified || dlSHAResp.SHA256 != wantSHA {
		t.Fatalf("FileDownload(sha256) unexpected response: %+v", dlSHAResp)
	}
	gotBytes, err := os.ReadFile(dlSHADest)
	if err != nil || !bytes.Equal(gotBytes, uploadData) {
		t.Fatalf("downloaded SHA-256 file mismatch: err=%v len=%d", err, len(gotBytes))
	}

	dlMD5Dest := filepath.Join(localDir, "dl-md5.bin")
	dlMD5Resp, err := env.svc.FileDownloadToFileWithOptions(ctx, actor, siteID, uploadMD5Path, dlMD5Dest, fsmanager.TransferOptions{
		ChunkSize:         4096,
		ChecksumAlgorithm: fsmanager.ChecksumMD5,
	}, roots, false)
	if err != nil {
		t.Fatalf("FileDownload(md5): %v", err)
	}
	if dlMD5Resp.FileSize != int64(len(uploadData)) || dlMD5Resp.Chunks != 3 || !dlMD5Resp.ChecksumVerified || dlMD5Resp.MD5 != wantMD5 {
		t.Fatalf("FileDownload(md5) unexpected response: %+v", dlMD5Resp)
	}

	// 7. hash (direct fs.manager plugin action=hash for both sha256 and md5)
	for _, tc := range []struct {
		algo string
		want string
	}{
		{algo: "sha256", want: wantSHA},
		{algo: "md5", want: wantMD5},
	} {
		hResp, err := env.svc.ExecSitePlugin(ctx, actor, siteID, app.ExecSitePluginInput{
			PluginID:  fsmanager.PluginID,
			PluginVer: fsmanager.PluginVer,
			Cache:     true,
			Args: map[string]string{
				"action":        "hash",
				"path":          uploadSHAPath,
				"algo":          tc.algo,
				"allowed_roots": workDir,
			},
		})
		if err != nil || hResp.Result["ok"] != "1" {
			t.Fatalf("fs.manager hash(%s) failed: resp=%+v err=%v", tc.algo, hResp, err)
		}
		if got := hResp.Result["checksum"]; got != tc.want {
			t.Fatalf("fs.manager hash(%s) checksum = %q, want %q", tc.algo, got, tc.want)
		}
		if got := hResp.Result[tc.algo]; got != tc.want {
			t.Fatalf("fs.manager hash(%s) %s = %q, want %q", tc.algo, tc.algo, got, tc.want)
		}
	}

	// 8. rename (normal, overwrite=false conflict, overwrite=true)
	renamedPath := workDir + "/nested/sample-renamed.txt"
	renResp, err := env.svc.FileRename(ctx, actor, siteID, fsmanager.RenameRequest{
		Path:         samplePath,
		NewPath:      renamedPath,
		Overwrite:    false,
		AllowedRoots: roots,
	})
	if err != nil || renResp.ResolvedPath != renamedPath {
		t.Fatalf("FileRename(normal): resp=%+v err=%v", renResp, err)
	}
	if _, err := env.svc.FileRename(ctx, actor, siteID, fsmanager.RenameRequest{
		Path:         largeTextPath,
		NewPath:      renamedPath,
		Overwrite:    false,
		AllowedRoots: roots,
	}); !isFSErrorCode(err, "already_exists") {
		t.Fatalf("FileRename(overwrite=false) onto existing file: got %v, want already_exists", err)
	}
	if _, err := env.svc.FileRename(ctx, actor, siteID, fsmanager.RenameRequest{
		Path:         largeTextPath,
		NewPath:      renamedPath,
		Overwrite:    true,
		AllowedRoots: roots,
	}); err != nil {
		t.Fatalf("FileRename(overwrite=true): %v", err)
	}

	// 9. delete (single file, non-empty dir without recursive -> dir_not_empty, recursive delete)
	delFileResp, err := env.svc.FileDelete(ctx, actor, siteID, fsmanager.DeleteRequest{
		Path:         binPath,
		Recursive:    false,
		AllowedRoots: roots,
	})
	if err != nil || delFileResp.DeletedCount != 1 {
		t.Fatalf("FileDelete(single file): resp=%+v err=%v", delFileResp, err)
	}
	if _, err := env.svc.FileDelete(ctx, actor, siteID, fsmanager.DeleteRequest{
		Path:         nestedRoot,
		Recursive:    false,
		AllowedRoots: roots,
	}); !isFSErrorCode(err, "dir_not_empty") {
		t.Fatalf("FileDelete(non-empty dir recursive=false): got %v, want dir_not_empty", err)
	}
	delDirResp, err := env.svc.FileDelete(ctx, actor, siteID, fsmanager.DeleteRequest{
		Path:         nestedRoot,
		Recursive:    true,
		AllowedRoots: roots,
	})
	if err != nil || delDirResp.DeletedCount < 2 {
		t.Fatalf("FileDelete(recursive=true): resp=%+v err=%v", delDirResp, err)
	}

	// 10. unknown action error handling
	badActionResp, err := env.svc.ExecSitePlugin(ctx, actor, siteID, app.ExecSitePluginInput{
		PluginID:  fsmanager.PluginID,
		PluginVer: fsmanager.PluginVer,
		Cache:     true,
		Args: map[string]string{
			"action": "unknown_action_probe",
		},
	})
	if err != nil || badActionResp.Result["ok"] != "0" || badActionResp.Result["error_code"] != "invalid_argument" {
		t.Fatalf("fs.manager unknown action expected invalid_argument, got resp=%+v err=%v", badActionResp, err)
	}
}

func assertJavaMatrixCmdExecAllActions(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
) {
	t.Helper()

	// 1. Standard stdout + stderr + cwd tracking (shell=sh)
	res, err := env.svc.ExecCommand(ctx, actor, siteID, cmdexec.ExecRequest{
		Cmd:   "echo NOONE_STDOUT_OK && echo NOONE_STDERR_OK >&2",
		Cwd:   "/tmp",
		Shell: "sh",
	})
	if err != nil {
		t.Fatalf("ExecCommand(sh): %v", err)
	}
	if res.ExitCode != 0 || res.TimedOut || res.Backend != "ProcessBuilder" || res.Cwd != "/tmp" {
		t.Fatalf("ExecCommand(sh) unexpected metadata: %+v", res)
	}
	if !strings.Contains(res.Stdout, "NOONE_STDOUT_OK") || !strings.Contains(res.Stderr, "NOONE_STDERR_OK") {
		t.Fatalf("ExecCommand(sh) stdout=%q stderr=%q", res.Stdout, res.Stderr)
	}

	// 2. Explicit shell=bash
	bashRes, err := env.svc.ExecCommand(ctx, actor, siteID, cmdexec.ExecRequest{
		Cmd:   `echo "NOONE_BASH_${BASH_VERSION}"`,
		Cwd:   "/tmp",
		Shell: "bash",
	})
	if err != nil {
		t.Fatalf("ExecCommand(bash): %v", err)
	}
	if bashRes.ExitCode != 0 || !strings.Contains(bashRes.Stdout, "NOONE_BASH_") {
		t.Fatalf("ExecCommand(bash) unexpected result: %+v", bashRes)
	}

	// 3. Non-zero exit code
	exitRes, err := env.svc.ExecCommand(ctx, actor, siteID, cmdexec.ExecRequest{
		Cmd:   "exit 7",
		Shell: "auto",
	})
	if err != nil {
		t.Fatalf("ExecCommand(exit 7): %v", err)
	}
	if exitRes.ExitCode != 7 || exitRes.TimedOut {
		t.Fatalf("ExecCommand(exit 7) got exit=%d timed_out=%v, want 7/false", exitRes.ExitCode, exitRes.TimedOut)
	}

	// 4. Builtin cd (absolute, relative, and nonexistent directory)
	cdAbs, err := env.svc.ExecCommand(ctx, actor, siteID, cmdexec.ExecRequest{
		Cmd: "cd /tmp",
	})
	if err != nil {
		t.Fatalf("ExecCommand(cd /tmp): %v", err)
	}
	if cdAbs.ExitCode != 0 || cdAbs.Backend != "builtin-cd" || cdAbs.Cwd != "/tmp" {
		t.Fatalf("ExecCommand(cd /tmp) unexpected result: %+v", cdAbs)
	}
	cdRel, err := env.svc.ExecCommand(ctx, actor, siteID, cmdexec.ExecRequest{
		Cmd: "cd ..",
		Cwd: "/tmp",
	})
	if err != nil {
		t.Fatalf("ExecCommand(cd ..): %v", err)
	}
	if cdRel.ExitCode != 0 || cdRel.Backend != "builtin-cd" || cdRel.Cwd != "/" {
		t.Fatalf("ExecCommand(cd ..) unexpected result: %+v", cdRel)
	}
	cdBad, err := env.svc.ExecCommand(ctx, actor, siteID, cmdexec.ExecRequest{
		Cmd: "cd /noone-nonexistent-dir-xyz",
		Cwd: "/tmp",
	})
	if err != nil {
		t.Fatalf("ExecCommand(cd nonexistent): %v", err)
	}
	if cdBad.ExitCode != 1 || cdBad.Backend != "builtin-cd" || !strings.Contains(strings.ToLower(cdBad.Stderr), "no such directory") {
		t.Fatalf("ExecCommand(cd nonexistent) unexpected result: %+v", cdBad)
	}

	// 5. Timeout enforcement (exercises JDK 6 poll, JDK 8 waitFor+destroyForcibly, JDK 11 ProcessHandle.descendants)
	toRes, err := env.svc.ExecCommand(ctx, actor, siteID, cmdexec.ExecRequest{
		Cmd:       "sleep 5",
		TimeoutMS: 600,
	})
	if err != nil {
		t.Fatalf("ExecCommand(timeout): %v", err)
	}
	if !toRes.TimedOut || toRes.ExitCode != 124 {
		t.Fatalf("ExecCommand(timeout) got timed_out=%v exit=%d, want true/124", toRes.TimedOut, toRes.ExitCode)
	}

	// 6. Invalid cwd error
	_, err = env.svc.ExecCommand(ctx, actor, siteID, cmdexec.ExecRequest{
		Cmd: "echo hi",
		Cwd: "/noone-invalid-cwd-xyz",
	})
	var cmdErr *cmdexec.Error
	if !errors.As(err, &cmdErr) || cmdErr.Code != "invalid_cwd" {
		t.Fatalf("ExecCommand(invalid_cwd) got %v, want invalid_cwd", err)
	}
}

func assertJavaMatrixPortScanAllActions(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	httpPort int,
) {
	t.Helper()

	// 1. Explicit Ports + PortsExpr covering an open container HTTP port and closed ports
	scanRes, err := env.svc.ScanPorts(ctx, actor, siteID, portscan.ScanRequest{
		IP:          "127.0.0.1",
		Ports:       []int{httpPort},
		PortsExpr:   "1,65534-65535",
		TimeoutMS:   500,
		Concurrency: 16,
	})
	if err != nil {
		t.Fatalf("ScanPorts(explicit+expr): %v", err)
	}
	if scanRes.Backend != "nio" {
		t.Fatalf("ScanPorts backend = %q, want nio", scanRes.Backend)
	}
	if scanRes.Summary.TotalRequested != 4 || scanRes.Summary.CheckedCount != 4 {
		t.Fatalf("ScanPorts summary counts unexpected: %+v", scanRes.Summary)
	}
	if !slices.Contains(scanRes.OpenPorts, httpPort) {
		t.Fatalf("ScanPorts did not detect open container port %d: open=%v", httpPort, scanRes.OpenPorts)
	}
	for _, closed := range []int{1, 65534, 65535} {
		if slices.Contains(scanRes.OpenPorts, closed) {
			t.Fatalf("ScanPorts unexpectedly reported closed port %d as open: %v", closed, scanRes.OpenPorts)
		}
	}
	if httpPort == 8080 {
		found8080 := false
		for _, f := range scanRes.Findings {
			if f.Port == 8080 && f.CommonRisk && f.Service != "" {
				found8080 = true
			}
		}
		if !found8080 {
			t.Fatalf("ScanPorts findings missing risk catalog entry for 8080: %+v", scanRes.Findings)
		}
	}

	// 2. IncludeCommonRiskPorts catalog mode
	riskRes, err := env.svc.ScanPorts(ctx, actor, siteID, portscan.ScanRequest{
		IP:                     "127.0.0.1",
		IncludeCommonRiskPorts: true,
		TimeoutMS:              300,
		Concurrency:            64,
	})
	if err != nil {
		t.Fatalf("ScanPorts(common risk ports): %v", err)
	}
	if riskRes.Summary.TotalRequested < 20 || riskRes.Summary.CheckedCount != riskRes.Summary.TotalRequested {
		t.Fatalf("ScanPorts(common risk ports) unexpected summary: %+v", riskRes.Summary)
	}
	if httpPort == 8080 && !slices.Contains(riskRes.OpenPorts, 8080) {
		t.Fatalf("ScanPorts(common risk ports) missing 8080: open=%v", riskRes.OpenPorts)
	}
}

func assertJavaMatrixProcNetAllModes(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	httpPort int,
	expectPIDCorrelation bool,
) {
	t.Helper()

	// 1. mode=all (processes + ports + PID correlation when NIO.2 readSymbolicLink is available on JDK 7+)
	allRes, err := env.svc.CollectProcNet(ctx, actor, siteID, procnet.SnapshotRequest{
		Mode:      procnet.ModeAll,
		TimeoutMS: 8000,
	})
	if err != nil {
		t.Fatalf("CollectProcNet(all): %v", err)
	}
	if allRes.OS != "linux" || allRes.Mode != procnet.ModeAll || allRes.Backend != "procfs" {
		t.Fatalf("CollectProcNet(all) unexpected header: os=%q mode=%q backend=%q", allRes.OS, allRes.Mode, allRes.Backend)
	}
	if allRes.Summary.ProcessCount == 0 || allRes.Summary.PortCount == 0 || allRes.Summary.ListeningCount == 0 {
		t.Fatalf("CollectProcNet(all) empty summary: %+v", allRes.Summary)
	}
	hasJavaProc := false
	for _, p := range allRes.Processes {
		if strings.Contains(strings.ToLower(p.Name), "java") || strings.Contains(strings.ToLower(p.Command), "catalina") {
			hasJavaProc = true
			break
		}
	}
	if !hasJavaProc {
		t.Fatalf("CollectProcNet(all) did not list Java process: %+v", allRes.Processes)
	}
	hasHTTPListen := false
	hasHTTPCorrelated := false
	for _, port := range allRes.Ports {
		if port.LocalPort == httpPort && port.State == "LISTEN" {
			hasHTTPListen = true
			if port.PID > 0 {
				hasHTTPCorrelated = true
			}
		}
	}
	if !hasHTTPListen {
		t.Fatalf("CollectProcNet(all) did not list listening port %d: %+v", httpPort, allRes.Ports)
	}
	if expectPIDCorrelation {
		if allRes.Summary.CorrelatedPIDCount == 0 || !hasHTTPCorrelated {
			t.Fatalf("CollectProcNet(all) did not correlate listening port %d to a PID: summary=%+v ports=%+v", httpPort, allRes.Summary, allRes.Ports)
		}
	}

	// 2. mode=proc
	procRes, err := env.svc.CollectProcNet(ctx, actor, siteID, procnet.SnapshotRequest{
		Mode: procnet.ModeProc,
	})
	if err != nil {
		t.Fatalf("CollectProcNet(proc): %v", err)
	}
	if procRes.Mode != procnet.ModeProc || procRes.Summary.ProcessCount == 0 || len(procRes.Ports) != 0 {
		t.Fatalf("CollectProcNet(proc) unexpected result: mode=%q procs=%d ports=%d", procRes.Mode, procRes.Summary.ProcessCount, len(procRes.Ports))
	}

	// 3. mode=net
	netRes, err := env.svc.CollectProcNet(ctx, actor, siteID, procnet.SnapshotRequest{
		Mode: procnet.ModeNet,
	})
	if err != nil {
		t.Fatalf("CollectProcNet(net): %v", err)
	}
	if netRes.Mode != procnet.ModeNet || len(netRes.Processes) != 0 || netRes.Summary.PortCount == 0 || netRes.Summary.ListeningCount == 0 {
		t.Fatalf("CollectProcNet(net) unexpected result: mode=%q procs=%d ports=%d listening=%d", netRes.Mode, len(netRes.Processes), netRes.Summary.PortCount, netRes.Summary.ListeningCount)
	}
}

func assertJavaMatrixHTTPRepeaterAllActions(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	httpPort int,
	contextPath string,
	wantVariant string,
) {
	t.Helper()
	wantBackend := "socket"
	if wantVariant == "java8-universal" {
		wantBackend = "socket_j8"
	}
	baseURL := fmt.Sprintf("http://127.0.0.1:%d%s", httpPort, contextPath)
	businessURL := baseURL + "/" + javaMatrixBusinessName

	// 1. GET with enabled/disabled query params, custom headers, and Bearer auth
	getRes, err := env.svc.SendHTTPRequest(ctx, actor, siteID, httprepeater.SendRequest{
		Method: "GET",
		URL:    businessURL,
		QueryParams: []httprepeater.KeyValue{
			{Key: "active", Value: "yes", Enabled: true},
			{Key: "ignored", Value: "no", Enabled: false},
		},
		Headers: []httprepeater.KeyValue{
			{Key: "X-NoOne-Probe", Value: "java-matrix", Enabled: true},
			{Key: "X-Disabled", Value: "skip", Enabled: false},
		},
		Auth: httprepeater.AuthConfig{
			Type:  "bearer",
			Token: "java-repeater-token",
		},
		TimeoutMS:    5000,
		InsecureTLS:  new(false),
		MaxBodyBytes: httprepeater.DefaultMaxBodyBytes,
	})
	if err != nil {
		t.Fatalf("SendHTTPRequest(GET): %v", err)
	}
	if getRes.StatusCode != http.StatusOK || getRes.Backend != wantBackend {
		t.Fatalf("SendHTTPRequest(GET) status=%d backend=%q, want 200/%q", getRes.StatusCode, getRes.Backend, wantBackend)
	}
	if !strings.Contains(getRes.BodyText, `"business_ok":true`) || len(getRes.Headers) == 0 {
		t.Fatalf("SendHTTPRequest(GET) unexpected response: body=%q headers=%d", getRes.BodyText, len(getRes.Headers))
	}
	if !strings.Contains(getRes.RawRequest, "active=yes") || strings.Contains(getRes.RawRequest, "ignored=no") ||
		!strings.Contains(getRes.RawRequest, "X-NoOne-Probe: java-matrix") ||
		!strings.Contains(getRes.RawRequest, "Authorization: Bearer java-repeater-token") ||
		!strings.Contains(getRes.RawResponse, "HTTP/1.") {
		t.Fatalf("SendHTTPRequest(GET) raw transcript mismatch:\nREQ:\n%s\nRESP:\n%s", getRes.RawRequest, getRes.RawResponse)
	}

	// 2. POST with JSON body
	postJSON, err := env.svc.SendHTTPRequest(ctx, actor, siteID, httprepeater.SendRequest{
		Method:       "POST",
		URL:          businessURL,
		BodyType:     "json",
		BodyText:     `{"probe":"java-repeater"}`,
		TimeoutMS:    5000,
		InsecureTLS:  new(false),
		MaxBodyBytes: httprepeater.DefaultMaxBodyBytes,
	})
	if err != nil {
		t.Fatalf("SendHTTPRequest(POST json): %v", err)
	}
	if postJSON.StatusCode != http.StatusOK || !strings.Contains(postJSON.BodyText, `"business_ok":true`) || !strings.Contains(postJSON.RawRequest, "application/json") {
		t.Fatalf("SendHTTPRequest(POST json) unexpected response: status=%d body=%q", postJSON.StatusCode, postJSON.BodyText)
	}

	// 3. POST with multipart/form-data (text + base64 file)
	postForm, err := env.svc.SendHTTPRequest(ctx, actor, siteID, httprepeater.SendRequest{
		Method:   "POST",
		URL:      businessURL,
		BodyType: "form_data",
		FormData: []httprepeater.FormDataItem{
			{Key: "field", Type: "text", Value: "ok", Enabled: true},
			{Key: "upload", Type: "file", FileName: "probe.txt", ContentType: "text/plain", ContentBase64: base64.StdEncoding.EncodeToString([]byte("java-file-data")), Enabled: true},
		},
		TimeoutMS:    5000,
		InsecureTLS:  new(false),
		MaxBodyBytes: httprepeater.DefaultMaxBodyBytes,
	})
	if err != nil {
		t.Fatalf("SendHTTPRequest(POST form_data): %v", err)
	}
	if postForm.StatusCode != http.StatusOK || !strings.Contains(postForm.RawRequest, "multipart/form-data") {
		t.Fatalf("SendHTTPRequest(POST form_data) unexpected response: status=%d", postForm.StatusCode)
	}

	// 4. HEAD returns status 200 with empty body
	headRes, err := env.svc.SendHTTPRequest(ctx, actor, siteID, httprepeater.SendRequest{
		Method:       "HEAD",
		URL:          businessURL,
		TimeoutMS:    5000,
		InsecureTLS:  new(false),
		MaxBodyBytes: httprepeater.DefaultMaxBodyBytes,
	})
	if err != nil {
		t.Fatalf("SendHTTPRequest(HEAD): %v", err)
	}
	if headRes.StatusCode != http.StatusOK || headRes.BodySize != 0 {
		t.Fatalf("SendHTTPRequest(HEAD) status=%d body_size=%d, want 200/0", headRes.StatusCode, headRes.BodySize)
	}

	// 5. Nonexistent route returns 404 (not transport error)
	notFoundRes, err := env.svc.SendHTTPRequest(ctx, actor, siteID, httprepeater.SendRequest{
		Method:       "GET",
		URL:          baseURL + "/noone-repeater-missing-404.jsp",
		TimeoutMS:    5000,
		InsecureTLS:  new(false),
		MaxBodyBytes: httprepeater.DefaultMaxBodyBytes,
	})
	if err != nil {
		t.Fatalf("SendHTTPRequest(404): %v", err)
	}
	if notFoundRes.StatusCode != http.StatusNotFound {
		t.Fatalf("SendHTTPRequest(404) status=%d, want 404", notFoundRes.StatusCode)
	}

	// 6. Unreachable local port maps to structured httprepeater.Error
	_, err = env.svc.SendHTTPRequest(ctx, actor, siteID, httprepeater.SendRequest{
		Method:       "GET",
		URL:          "http://127.0.0.1:1/",
		TimeoutMS:    2000,
		InsecureTLS:  new(false),
		MaxBodyBytes: httprepeater.DefaultMaxBodyBytes,
	})
	var repErr *httprepeater.Error
	if !errors.As(err, &repErr) || repErr.Code == "" {
		t.Fatalf("SendHTTPRequest(closed port) got %v, want *httprepeater.Error", err)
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

func assertJavaMatrixArchivePack(t *testing.T, ctx context.Context, env *testEnv, actor app.Actor, siteID string) {
	t.Helper()
	workDir := fmt.Sprintf("/tmp/noone-archive-%d", time.Now().UnixNano())
	roots := []string{workDir}
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, _ = env.svc.FileDelete(cleanCtx, actor, siteID, fsmanager.DeleteRequest{Path: workDir, Recursive: true, AllowedRoots: []string{"/tmp"}})
	})
	if _, err := env.svc.FileMkdir(ctx, actor, siteID, fsmanager.MkdirRequest{Path: workDir + "/dir/sub", CreateParents: true, AllowedRoots: roots}); err != nil {
		t.Fatalf("archive FileMkdir: %v", err)
	}
	for path, content := range map[string]string{
		workDir + "/dir/a.txt":     "alpha-archive",
		workDir + "/dir/sub/b.txt": "beta-archive",
		workDir + "/single.txt":    "single-archive",
	} {
		if _, err := env.svc.FileWrite(ctx, actor, siteID, fsmanager.WriteRequest{Path: path, Content: []byte(content), CreateParents: true, Overwrite: true, AllowedRoots: roots}); err != nil {
			t.Fatalf("archive FileWrite(%s): %v", path, err)
		}
	}
	output := workDir + "/bundle.zip"
	resp, err := env.svc.ExecBuiltinPlugin(ctx, actor, siteID, assets.PluginIDArchivePack, map[string]string{
		"action": "compress", "paths": workDir + "/dir\n" + workDir + "/single.txt", "output": output,
		"format": "zip", "level": "6", "overwrite": "1", "include_root": "1", "allowed_roots": workDir,
	}, 60000)
	if err != nil {
		t.Fatalf("ExecBuiltinPlugin(archive.pack): %v", err)
	}
	if resp.Result["ok"] != "1" || resp.Result["archive"] != output || resp.Result["size"] == "" || resp.Result["sha256"] == "" {
		t.Fatalf("archive.pack unexpected result: %+v", resp.Result)
	}
	readResp, err := env.svc.FileRead(ctx, actor, siteID, fsmanager.ReadRequest{Path: output, Mode: "bytes", Offset: 0, Limit: 1 << 20, AllowedRoots: roots})
	if err != nil {
		t.Fatalf("archive FileRead: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(readResp.Content), int64(len(readResp.Content)))
	if err != nil {
		t.Fatalf("archive result is not a valid zip: %v", err)
	}
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	for _, want := range []string{"dir/a.txt", "dir/sub/b.txt", "single.txt"} {
		if !names[want] {
			t.Fatalf("archive missing entry %q in %v", want, names)
		}
	}
	resp, err = env.svc.ExecBuiltinPlugin(ctx, actor, siteID, assets.PluginIDArchivePack, map[string]string{
		"action": "compress", "paths": workDir + "/dir", "output": output, "overwrite": "0", "allowed_roots": workDir,
	}, 60000)
	if err != nil || resp == nil || resp.Result["ok"] != "0" || resp.Result["error_code"] != "output_exists" {
		t.Fatalf("archive overwrite=false expected output_exists, got resp=%+v err=%v", resp, err)
	}
	resp, err = env.svc.ExecBuiltinPlugin(ctx, actor, siteID, assets.PluginIDArchivePack, map[string]string{
		"action": "compress", "paths": workDir + "/dir", "output": workDir + "/bad.tar", "format": "tar", "allowed_roots": workDir,
	}, 60000)
	if err != nil || resp == nil || resp.Result["ok"] != "0" || resp.Result["error_code"] != "unsupported_format" {
		t.Fatalf("archive unsupported format expected unsupported_format, got resp=%+v err=%v", resp, err)
	}
}

func assertJavaMatrixMemoryDump(t *testing.T, ctx context.Context, env *testEnv, actor app.Actor, siteID string) {
	t.Helper()
	path := fmt.Sprintf("/tmp/noone-heap-%d.hprof", time.Now().UnixNano())
	roots := []string{"/tmp"}
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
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

func assertJavaMatrixDBManager(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
) {
	t.Helper()
	helloResp, err := env.svc.ExecBuiltinPlugin(ctx, actor, siteID, assets.PluginIDDBManager, map[string]string{"a": "hello"}, 15000)
	if err != nil || helloResp == nil || helloResp.Result["ok"] != "1" {
		t.Fatalf("db.manager hello failed: resp=%+v err=%v", helloResp, err)
	}
	insp, err := env.svc.InspectDatabaseDrivers(ctx, actor, siteID, "postgresql", nil)
	if err != nil || insp == nil || insp.Runtime.Language != "java" {
		t.Fatalf("InspectDatabaseDrivers(java) failed: insp=%+v err=%v", insp, err)
	}
	badResp, err := env.svc.ExecBuiltinPlugin(ctx, actor, siteID, assets.PluginIDDBManager, map[string]string{"a": ""}, 15000)
	if err != nil || badResp == nil || badResp.Result["ok"] != "0" || badResp.Result["error_code"] != "invalid_argument" {
		t.Fatalf("db.manager empty action expected invalid_argument, got resp=%+v err=%v", badResp, err)
	}
}

func assertJavaMatrixDBInspector(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
) {
	t.Helper()
	res, err := env.svc.InspectSiteDatabases(ctx, actor, siteID, dbmanager.SiteInspectionRequest{})
	if err != nil || res == nil || res.Runtime == nil || res.Runtime.Language != "java" {
		t.Fatalf("InspectSiteDatabases(java) failed: res=%+v err=%v", res, err)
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

	// All 6 builtin plugins should be cached on the remote connector after running the full suite.
	listResp, err := env.svc.ListSitePlugins(ctx, actor, siteID)
	if err != nil {
		t.Fatalf("ListSitePlugins(after suite): %v", err)
	}
	loadedByID := make(map[string]bool, len(listResp.Builtins))
	for _, b := range listResp.Builtins {
		loadedByID[b.PluginID] = b.Loaded
	}
	for _, id := range []string{
		assets.PluginIDCmdExec,
		assets.PluginIDPortScan,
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
	} {
		if !loadedByID[id] {
			t.Fatalf("expected plugin %q to be loaded in remote cache after suite: %+v", id, listResp.Builtins)
		}
	}
	// The suite loads 17 public plugins plus internal java.container.probe (18 total) into a 16-slot LRU cache,
	// so the earliest plugins (diag.sys_info / fs.manager) may be evicted and must reload cleanly on demand.
	for _, earlyID := range []string{assets.PluginIDDiagSysInfo, assets.PluginIDFsManager} {
		if !loadedByID[earlyID] {
			if _, err := env.svc.LoadSitePlugin(ctx, actor, siteID, app.LoadSitePluginInput{
				BuiltinID: earlyID,
			}); err != nil {
				t.Fatalf("reload evicted %s: %v", earlyID, err)
			}
		}
	}
	if !loadedByID[assets.PluginIDDiagSysInfo] || !loadedByID[assets.PluginIDFsManager] {
		reloadedList, err := env.svc.ListSitePlugins(ctx, actor, siteID)
		if err != nil {
			t.Fatalf("ListSitePlugins(after reloading evicted early plugins): %v", err)
		}
		reloadedByID := make(map[string]bool, len(reloadedList.Builtins))
		for _, b := range reloadedList.Builtins {
			reloadedByID[b.PluginID] = b.Loaded
		}
		for _, earlyID := range []string{assets.PluginIDDiagSysInfo, assets.PluginIDFsManager} {
			if !reloadedByID[earlyID] {
				t.Fatalf("expected plugin %q to be loaded after reload: %+v", earlyID, reloadedList.Builtins)
			}
		}
	}
	if loadedByID[assets.PluginIDJavaInspector] {
		t.Fatalf("expected inline probe plugin %q to occupy 0 cache slots after suite unload", assets.PluginIDJavaInspector)
	}

	// Unload one plugin, confirm eviction, explicitly LoadSitePlugin(builtin_id), then re-execute.
	unloadResp, err := env.svc.UnloadSitePlugin(ctx, actor, siteID, assets.PluginIDPortScan)
	if err != nil || unloadResp.Unloaded < 1 {
		t.Fatalf("UnloadSitePlugin(%s): resp=%+v err=%v", assets.PluginIDPortScan, unloadResp, err)
	}
	afterUnload, err := env.svc.ListSitePlugins(ctx, actor, siteID)
	if err != nil {
		t.Fatalf("ListSitePlugins(after unload): %v", err)
	}
	for _, b := range afterUnload.Builtins {
		if b.PluginID == assets.PluginIDPortScan && b.Loaded {
			t.Fatalf("plugin %s still marked loaded after unload", assets.PluginIDPortScan)
		}
	}

	loadResp, err := env.svc.LoadSitePlugin(ctx, actor, siteID, app.LoadSitePluginInput{
		BuiltinID: assets.PluginIDPortScan,
	})
	if err != nil || loadResp.PluginID != portscan.PluginID || loadResp.PluginVer != portscan.PluginVer {
		t.Fatalf("LoadSitePlugin(%s): resp=%+v err=%v", assets.PluginIDPortScan, loadResp, err)
	}
	// Verify variant selection remained stable and reloaded plugin still executes cleanly.
	assertJavaMatrixPluginDispatch(t, ctx, env, actor, siteID, expectedVariants)
	res, err := env.svc.ScanPorts(ctx, actor, siteID, portscan.ScanRequest{
		IP:    "127.0.0.1",
		Ports: []int{httpPort},
	})
	if err != nil || !slices.Contains(res.OpenPorts, httpPort) {
		t.Fatalf("ScanPorts after unload+reload failed: res=%+v err=%v", res, err)
	}
}

func isFSErrorCode(err error, wantCode string) bool {
	var fe *fsmanager.Error
	return errors.As(err, &fe) && fe.Code == wantCode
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

func assertJavaMatrixReconAllActions(t *testing.T, ctx context.Context, env *testEnv, actor app.Actor, siteID string) {
	t.Helper()
	assertMatrixReconAllActions(t, ctx, env, actor, siteID)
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
