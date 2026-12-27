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
	"noone/internal/comm/handshake"
	"noone/internal/dbmanager"
	"noone/internal/diag"
	"noone/internal/fsmanager"
	"noone/internal/httprepeater"
	"noone/internal/portscan"
	"noone/internal/procnet"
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
	assertNodeMatrixPluginDispatch(t, ctx, env, actor, siteID, target.expectedPluginVariants)

	t.Run("fs_manager", func(t *testing.T) {
		assertNodeMatrixFSManagerAllActions(t, ctx, env, actor, siteID, target.version)
	})
	t.Run("cmd_exec", func(t *testing.T) {
		assertNodeMatrixCmdExecAllActions(t, ctx, env, actor, siteID, target.hasBash)
	})
	t.Run("net_port_scan", func(t *testing.T) {
		assertNodeMatrixPortScanAllActions(t, ctx, env, actor, siteID, openPort)
	})
	t.Run("sys_proc_net", func(t *testing.T) {
		assertNodeMatrixProcNetAllModes(t, ctx, env, actor, siteID, openPort, matchesProcess)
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
		assertNodeMatrixDBManager(t, ctx, env, actor, siteID)
	})
	t.Run("db_inspector", func(t *testing.T) {
		assertNodeMatrixDBInspector(t, ctx, env, actor, siteID)
	})
	t.Run("archive_pack", func(t *testing.T) {
		assertNodeMatrixArchivePack(t, ctx, env, actor, siteID, target.version)
	})
	t.Run("net_recon", func(t *testing.T) {
		assertNodeMatrixReconAllActions(t, ctx, env, actor, siteID)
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
	var sysInfo diag.SysInfoSnapshot
	if err := json.Unmarshal([]byte(stored.BodyJSON), &sysInfo); err != nil {
		t.Fatalf("unmarshal diag.sys_info snapshot: %v", err)
	}
	assertNodeMatrixDiagnostics(t, &sysInfo, target)
}

func assertNodeMatrixPluginDispatch(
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

func assertNodeMatrixFSManagerAllActions(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	version string,
) {
	t.Helper()
	safeVer := strings.NewReplacer(".", "-", "/", "-").Replace(version)
	workDir := fmt.Sprintf("/tmp/noone-node-plugins-%s-%d", safeVer, time.Now().UnixNano())
	roots := []string{workDir}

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
	largeText := strings.Repeat("0123456789abcdef", 64)
	if _, err := env.svc.FileWrite(ctx, actor, siteID, fsmanager.WriteRequest{
		Path:         largeTextPath,
		Content:      []byte(largeText),
		Overwrite:    true,
		AllowedRoots: roots,
	}); err != nil {
		t.Fatalf("FileWrite(large.txt): %v", err)
	}

	// 3. list (default, sort=size desc via plugin, sort=mtime asc, pagination, allowed_roots check)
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
	uploadData := bytes.Repeat([]byte("NOONE-NODE-CHUNK-0123456789ABCDEF"), 320)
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

	// 7. stream-backed upload & download over upgraded WebSocket transport (exercises fs.upload / fs.download streams)
	if upRes, err := env.svc.UpgradeSiteTransport(ctx, actor, siteID, string(handshake.TransportWebSocket)); err != nil || upRes.ActiveTransport != string(handshake.TransportWebSocket) {
		t.Fatalf("UpgradeSiteTransport(websocket) for fs stream test failed: res=%+v err=%v", upRes, err)
	}
	defer func() {
		if env.svc.ActiveTransportForSite(siteID) != string(handshake.TransportUnaryHTTP) {
			downCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			_, _ = env.svc.DowngradeSiteTransport(downCtx, actor, siteID)
		}
	}()
	streamPayload := bytes.Repeat([]byte("NOONE-STREAM-TRANSFER-PAYLOAD-9876543210"), 10240) // ~400 KiB > 256 KiB flow-control window
	streamSum := sha256.Sum256(streamPayload)
	wantStreamSHA := hex.EncodeToString(streamSum[:])
	streamPath := workDir + "/stream-transfer.bin"
	streamUpResp, err := env.svc.FileUploadReaderWithOptions(ctx, actor, siteID, streamPath, bytes.NewReader(streamPayload), int64(len(streamPayload)), false, fsmanager.TransferOptions{
		ChunkSize:         fsmanager.DefaultChunkSize,
		ChecksumAlgorithm: fsmanager.ChecksumSHA256,
	}, roots)
	if err != nil {
		t.Fatalf("stream FileUpload(sha256): %v", err)
	}
	if streamUpResp.ReceivedBytes != int64(len(streamPayload)) || !streamUpResp.ChecksumVerified || streamUpResp.SHA256 != wantStreamSHA {
		t.Fatalf("stream FileUpload unexpected response: %+v", streamUpResp)
	}
	streamDLDest := filepath.Join(localDir, "stream-dl.bin")
	streamDLResp, err := env.svc.FileDownloadToFileWithOptions(ctx, actor, siteID, streamPath, streamDLDest, fsmanager.TransferOptions{
		ChunkSize:         fsmanager.DefaultChunkSize,
		ChecksumAlgorithm: fsmanager.ChecksumSHA256,
	}, roots, false)
	if err != nil {
		t.Fatalf("stream FileDownload(sha256): %v", err)
	}
	if streamDLResp.FileSize != int64(len(streamPayload)) || !streamDLResp.ChecksumVerified || streamDLResp.SHA256 != wantStreamSHA {
		t.Fatalf("stream FileDownload unexpected response: %+v", streamDLResp)
	}
	gotStreamBytes, err := os.ReadFile(streamDLDest)
	if err != nil || !bytes.Equal(gotStreamBytes, streamPayload) {
		t.Fatalf("stream downloaded bytes mismatch: err=%v len=%d", err, len(gotStreamBytes))
	}
	if downRes, err := env.svc.DowngradeSiteTransport(ctx, actor, siteID); err != nil || downRes.ActiveTransport != string(handshake.TransportUnaryHTTP) {
		t.Fatalf("DowngradeSiteTransport after fs stream test failed: res=%+v err=%v", downRes, err)
	}

	// 8. hash (direct fs.manager plugin action=hash for both sha256 and md5)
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

	// 9. rename (normal, overwrite=false conflict, overwrite=true)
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

	// 10. delete (single file, non-empty dir without recursive -> dir_not_empty, recursive delete)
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

	// 11. unknown action error handling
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

func assertNodeMatrixCmdExecAllActions(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	hasBash bool,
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
	if res.ExitCode != 0 || res.TimedOut || res.Backend != "child_process.spawnSync" || res.Cwd != "/tmp" {
		t.Fatalf("ExecCommand(sh) unexpected metadata: %+v", res)
	}
	if !strings.Contains(res.Stdout, "NOONE_STDOUT_OK") || !strings.Contains(res.Stderr, "NOONE_STDERR_OK") {
		t.Fatalf("ExecCommand(sh) stdout=%q stderr=%q", res.Stdout, res.Stderr)
	}

	// 2. Explicit shell=bash (Debian images have /bin/bash; Alpine images do not)
	if hasBash {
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
	} else {
		_, err := env.svc.ExecCommand(ctx, actor, siteID, cmdexec.ExecRequest{
			Cmd:   "echo NOONE_ALPINE_NO_BASH",
			Cwd:   "/tmp",
			Shell: "bash",
		})
		var cmdErr *cmdexec.Error
		if !errors.As(err, &cmdErr) || cmdErr.Code != "exec_failed" {
			t.Fatalf("ExecCommand(bash on alpine) got %v, want exec_failed", err)
		}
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

	// 5. Timeout enforcement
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

func assertNodeMatrixPortScanAllActions(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	openPort int,
) {
	t.Helper()

	// 1. Explicit Ports + PortsExpr covering the open Node HTTP port and closed ports
	scanRes, err := env.svc.ScanPorts(ctx, actor, siteID, portscan.ScanRequest{
		IP:          "127.0.0.1",
		Ports:       []int{openPort},
		PortsExpr:   "1,65534-65535",
		TimeoutMS:   500,
		Concurrency: 16,
	})
	if err != nil {
		t.Fatalf("ScanPorts(explicit+expr): %v", err)
	}
	if scanRes.Backend != "net" {
		t.Fatalf("ScanPorts backend = %q, want net", scanRes.Backend)
	}
	if scanRes.Summary.TotalRequested != 4 || scanRes.Summary.CheckedCount != 4 {
		t.Fatalf("ScanPorts summary counts unexpected: %+v", scanRes.Summary)
	}
	if !slices.Contains(scanRes.OpenPorts, openPort) {
		t.Fatalf("ScanPorts did not detect open Node port %d: open=%v", openPort, scanRes.OpenPorts)
	}
	for _, closed := range []int{1, 65534, 65535} {
		if slices.Contains(scanRes.OpenPorts, closed) {
			t.Fatalf("ScanPorts unexpectedly reported closed port %d as open: %v", closed, scanRes.OpenPorts)
		}
	}
	riskSpec, isRiskPort := portscan.LookupRiskPort(openPort)
	if isRiskPort {
		foundRisk := false
		for _, f := range scanRes.Findings {
			if f.Port == openPort && f.CommonRisk && f.Service == riskSpec.Service {
				foundRisk = true
			}
		}
		if !foundRisk {
			t.Fatalf("ScanPorts findings missing risk catalog entry for %d: %+v", openPort, scanRes.Findings)
		}
	} else {
		for _, f := range scanRes.Findings {
			if f.Port == openPort && f.CommonRisk {
				t.Fatalf("ScanPorts unexpectedly marked non-catalog port %d as common risk: %+v", openPort, f)
			}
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
	for _, port := range riskRes.OpenPorts {
		if _, ok := portscan.LookupRiskPort(port); !ok {
			t.Fatalf("ScanPorts(common risk ports) reported non-catalog port %d: open=%v", port, riskRes.OpenPorts)
		}
	}
	if isRiskPort && !slices.Contains(riskRes.OpenPorts, openPort) {
		t.Fatalf("ScanPorts(common risk ports) missing %d: open=%v", openPort, riskRes.OpenPorts)
	}

	// 3. Async plugin (net.port_scan) execution over an active WebSocket MuxSession
	if upRes, err := env.svc.UpgradeSiteTransport(ctx, actor, siteID, string(handshake.TransportWebSocket)); err != nil || upRes.ActiveTransport != string(handshake.TransportWebSocket) {
		t.Fatalf("UpgradeSiteTransport(websocket) for async plugin test failed: res=%+v err=%v", upRes, err)
	}
	defer func() {
		if env.svc.ActiveTransportForSite(siteID) != string(handshake.TransportUnaryHTTP) {
			downCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			_, _ = env.svc.DowngradeSiteTransport(downCtx, actor, siteID)
		}
	}()
	wsScanRes, err := env.svc.ScanPorts(ctx, actor, siteID, portscan.ScanRequest{
		IP:    "127.0.0.1",
		Ports: []int{openPort},
	})
	if err != nil || !slices.Contains(wsScanRes.OpenPorts, openPort) {
		t.Fatalf("ScanPorts over active WebSocket MuxSession failed: res=%+v err=%v", wsScanRes, err)
	}
	if downRes, err := env.svc.DowngradeSiteTransport(ctx, actor, siteID); err != nil || downRes.ActiveTransport != string(handshake.TransportUnaryHTTP) {
		t.Fatalf("DowngradeSiteTransport after async plugin test failed: res=%+v err=%v", downRes, err)
	}
}

func assertNodeMatrixProcNetAllModes(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	openPort int,
	matchesProcess func(name, command string) bool,
) {
	t.Helper()

	// 1. mode=all (processes + ports + PID correlation via /proc/<pid>/fd)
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
	hasTargetProc := false
	for _, p := range allRes.Processes {
		if matchesProcess(p.Name, p.Command) {
			hasTargetProc = true
			break
		}
	}
	if !hasTargetProc {
		t.Fatalf("CollectProcNet(all) did not list target Node.js process: %+v", allRes.Processes)
	}
	hasListen := false
	hasCorrelated := false
	for _, port := range allRes.Ports {
		if port.LocalPort == openPort && port.State == "LISTEN" {
			hasListen = true
			if port.PID > 0 {
				hasCorrelated = true
			}
		}
	}
	if !hasListen {
		t.Fatalf("CollectProcNet(all) did not list listening port %d: %+v", openPort, allRes.Ports)
	}
	if allRes.Summary.CorrelatedPIDCount == 0 || !hasCorrelated {
		t.Fatalf("CollectProcNet(all) did not correlate listening port %d to a PID: summary=%+v ports=%+v", openPort, allRes.Summary, allRes.Ports)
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
	wantBackend := "http"
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", openPort)
	targetURL := baseURL + businessPath
	isBusinessJSON := businessPath == nodeMatrixBusinessPath

	// 1. GET with enabled/disabled query params, custom headers, and API key auth
	getRes, err := env.svc.SendHTTPRequest(ctx, actor, siteID, httprepeater.SendRequest{
		Method: "GET",
		URL:    targetURL,
		QueryParams: []httprepeater.KeyValue{
			{Key: "active", Value: "yes", Enabled: true},
			{Key: "ignored", Value: "no", Enabled: false},
		},
		Headers: []httprepeater.KeyValue{
			{Key: "X-NoOne-Probe", Value: "node-matrix", Enabled: true},
		},
		Auth: httprepeater.AuthConfig{
			Type:  "api_key",
			Key:   "X-API-Key",
			Value: "node-repeater-key",
			In:    "header",
		},
		TimeoutMS:    5000,
		InsecureTLS:  new(false),
		MaxBodyBytes: httprepeater.DefaultMaxBodyBytes,
	})
	if err != nil {
		t.Fatalf("SendHTTPRequest(GET): %v", err)
	}
	if getRes.StatusCode != http.StatusOK || getRes.Backend != wantBackend || len(getRes.Headers) == 0 {
		t.Fatalf("SendHTTPRequest(GET) status=%d backend=%q headers=%d, want 200/%q", getRes.StatusCode, getRes.Backend, len(getRes.Headers), wantBackend)
	}
	if isBusinessJSON {
		if !strings.Contains(getRes.BodyText, `"business_ok":true`) || !strings.Contains(getRes.BodyText, "active=yes") || strings.Contains(getRes.BodyText, "ignored=no") {
			t.Fatalf("SendHTTPRequest(GET) business JSON mismatch: %q", getRes.BodyText)
		}
	} else if !strings.Contains(getRes.BodyText, "_next/static") {
		t.Fatalf("SendHTTPRequest(GET) Next.js body missing _next/static: len=%d", len(getRes.BodyText))
	}
	if !strings.Contains(getRes.RawRequest, "X-API-Key: node-repeater-key") || !strings.Contains(getRes.RawResponse, "HTTP/1.") {
		t.Fatalf("SendHTTPRequest(GET) raw transcript mismatch:\nREQ:\n%s\nRESP:\n%s", getRes.RawRequest, getRes.RawResponse)
	}

	// 2. Method/body verification (Node worker echoes SHA-256 of POST body; Next.js verifies 404 route)
	if isBusinessJSON {
		jsonPayload := `{"probe":"node-repeater","n":42}`
		sum := sha256.Sum256([]byte(jsonPayload))
		wantSHA := hex.EncodeToString(sum[:])

		postJSON, err := env.svc.SendHTTPRequest(ctx, actor, siteID, httprepeater.SendRequest{
			Method:       "POST",
			URL:          targetURL,
			BodyType:     "json",
			BodyText:     jsonPayload,
			TimeoutMS:    5000,
			InsecureTLS:  new(false),
			MaxBodyBytes: httprepeater.DefaultMaxBodyBytes,
		})
		if err != nil {
			t.Fatalf("SendHTTPRequest(POST json): %v", err)
		}
		if postJSON.StatusCode != http.StatusOK || !strings.Contains(postJSON.BodyText, `"method":"POST"`) || !strings.Contains(postJSON.BodyText, wantSHA) {
			t.Fatalf("SendHTTPRequest(POST json) mismatch: status=%d body=%q wantSHA=%s", postJSON.StatusCode, postJSON.BodyText, wantSHA)
		}

		postForm, err := env.svc.SendHTTPRequest(ctx, actor, siteID, httprepeater.SendRequest{
			Method:   "POST",
			URL:      targetURL,
			BodyType: "form_data",
			FormData: []httprepeater.FormDataItem{
				{Key: "field", Type: "text", Value: "ok", Enabled: true},
				{Key: "upload", Type: "file", FileName: "probe.txt", ContentType: "text/plain", ContentBase64: base64.StdEncoding.EncodeToString([]byte("node-file-data")), Enabled: true},
			},
			TimeoutMS:    5000,
			InsecureTLS:  new(false),
			MaxBodyBytes: httprepeater.DefaultMaxBodyBytes,
		})
		if err != nil {
			t.Fatalf("SendHTTPRequest(POST form_data): %v", err)
		}
		if postForm.StatusCode != http.StatusOK || !strings.Contains(postForm.BodyText, `"business_ok":true`) || !strings.Contains(postForm.RawRequest, "multipart/form-data") {
			t.Fatalf("SendHTTPRequest(POST form_data) mismatch: status=%d body=%q", postForm.StatusCode, postForm.BodyText)
		}
	} else {
		notFoundRes, err := env.svc.SendHTTPRequest(ctx, actor, siteID, httprepeater.SendRequest{
			Method:       "GET",
			URL:          baseURL + "/noone-repeater-missing-404",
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
	}

	// 3. HEAD returns 200 with empty body
	headRes, err := env.svc.SendHTTPRequest(ctx, actor, siteID, httprepeater.SendRequest{
		Method:       "HEAD",
		URL:          targetURL,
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

	// 4. Async plugin (net.http_repeater) execution over an active WebSocket MuxSession
	if upRes, err := env.svc.UpgradeSiteTransport(ctx, actor, siteID, string(handshake.TransportWebSocket)); err != nil || upRes.ActiveTransport != string(handshake.TransportWebSocket) {
		t.Fatalf("UpgradeSiteTransport(websocket) for http_repeater failed: res=%+v err=%v", upRes, err)
	}
	defer func() {
		if env.svc.ActiveTransportForSite(siteID) != string(handshake.TransportUnaryHTTP) {
			downCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			_, _ = env.svc.DowngradeSiteTransport(downCtx, actor, siteID)
		}
	}()
	wsRes, err := env.svc.SendHTTPRequest(ctx, actor, siteID, httprepeater.SendRequest{
		Method:       "GET",
		URL:          targetURL,
		TimeoutMS:    5000,
		InsecureTLS:  new(false),
		MaxBodyBytes: httprepeater.DefaultMaxBodyBytes,
	})
	if err != nil || wsRes.StatusCode != http.StatusOK {
		t.Fatalf("SendHTTPRequest over active WebSocket MuxSession failed: res=%+v err=%v", wsRes, err)
	}
	if downRes, err := env.svc.DowngradeSiteTransport(ctx, actor, siteID); err != nil || downRes.ActiveTransport != string(handshake.TransportUnaryHTTP) {
		t.Fatalf("DowngradeSiteTransport after http_repeater failed: res=%+v err=%v", downRes, err)
	}

	// 5. Unreachable local port maps to structured httprepeater.Error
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

func assertNodeMatrixDBManager(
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
	if err != nil || insp == nil || insp.Runtime.Language != "nodejs" {
		t.Fatalf("InspectDatabaseDrivers(nodejs) failed: insp=%+v err=%v", insp, err)
	}
	badResp, err := env.svc.ExecBuiltinPlugin(ctx, actor, siteID, assets.PluginIDDBManager, map[string]string{"a": ""}, 15000)
	if err != nil || badResp == nil || badResp.Result["ok"] != "0" || badResp.Result["error_code"] != "invalid_argument" {
		t.Fatalf("db.manager empty action expected invalid_argument, got resp=%+v err=%v", badResp, err)
	}
}

func assertNodeMatrixDBInspector(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
) {
	t.Helper()
	res, err := env.svc.InspectSiteDatabases(ctx, actor, siteID, dbmanager.SiteInspectionRequest{})
	if err != nil || res == nil || res.Runtime == nil || res.Runtime.Language != "nodejs" {
		t.Fatalf("InspectSiteDatabases(nodejs) failed: res=%+v err=%v", res, err)
	}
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

	listResp, err := env.svc.ListSitePlugins(ctx, actor, siteID)
	if err != nil {
		t.Fatalf("ListSitePlugins(after suite): %v", err)
	}
	loadedByID := make(map[string]bool, len(listResp.Builtins))
	for _, b := range listResp.Builtins {
		loadedByID[b.PluginID] = b.Loaded
	}
	for _, id := range []string{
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
	} {
		if !loadedByID[id] {
			t.Fatalf("expected plugin %q to be loaded in remote cache after suite: %+v", id, listResp.Builtins)
		}
	}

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
	assertNodeMatrixPluginDispatch(t, ctx, env, actor, siteID, expectedVariants)
	res, err := env.svc.ScanPorts(ctx, actor, siteID, portscan.ScanRequest{
		IP:    "127.0.0.1",
		Ports: []int{openPort},
	})
	if err != nil || !slices.Contains(res.OpenPorts, openPort) {
		t.Fatalf("ScanPorts after unload+reload failed: res=%+v err=%v", res, err)
	}
}

func assertNodeMatrixArchivePack(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	version string,
) {
	t.Helper()
	safeVer := strings.NewReplacer(".", "-", "/", "-", ":", "-").Replace(version)
	workDir := fmt.Sprintf("/tmp/noone-node-archive-%s-%d", safeVer, time.Now().UnixNano())
	roots := []string{workDir}
	t.Cleanup(func() {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, _ = env.svc.FileDelete(cleanCtx, actor, siteID, fsmanager.DeleteRequest{Path: workDir, Recursive: true, AllowedRoots: roots})
	})

	if _, err := env.svc.FileMkdir(ctx, actor, siteID, fsmanager.MkdirRequest{Path: workDir + "/dir/sub", CreateParents: true, AllowedRoots: roots}); err != nil {
		t.Fatalf("archive FileMkdir: %v", err)
	}
	for p, content := range map[string]string{
		workDir + "/dir/a.txt":     "alpha-node",
		workDir + "/dir/sub/b.txt": "beta-node",
		workDir + "/single.txt":    "single-node",
	} {
		if _, err := env.svc.FileWrite(ctx, actor, siteID, fsmanager.WriteRequest{Path: p, Content: []byte(content), CreateParents: true, Overwrite: true, AllowedRoots: roots}); err != nil {
			t.Fatalf("archive FileWrite(%s): %v", p, err)
		}
	}

	output := workDir + "/bundle.zip"
	resp, err := env.svc.FilePackArchive(ctx, actor, siteID, app.FileArchiveRequest{
		Paths:        []string{workDir + "/dir", workDir + "/single.txt"},
		Output:       output,
		Overwrite:    true,
		AllowedRoots: roots,
	})
	if err != nil {
		t.Fatalf("FilePackArchive: %v", err)
	}
	if resp.Archive != output || resp.Files != 3 || resp.Size <= 0 || len(resp.SHA256) != 64 {
		t.Fatalf("unexpected FilePackArchive response: %+v", resp)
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
	if _, err := env.svc.FilePackArchive(ctx, actor, siteID, app.FileArchiveRequest{
		Paths:        []string{workDir + "/dir"},
		Output:       output,
		Overwrite:    false,
		AllowedRoots: roots,
	}); err == nil || !strings.Contains(err.Error(), "already_exists") {
		t.Fatalf("expected already_exists when overwrite=false, got err=%v", err)
	}
}

func assertNodeMatrixReconAllActions(t *testing.T, ctx context.Context, env *testEnv, actor app.Actor, siteID string) {
	t.Helper()
	assertMatrixReconAllActions(t, ctx, env, actor, siteID)
}
