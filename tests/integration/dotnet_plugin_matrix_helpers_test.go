package integration_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/cmdexec"
	"noone/internal/dbmanager"
	"noone/internal/diag"
	"noone/internal/dotnetexec"
	"noone/internal/fsmanager"
	"noone/internal/httprepeater"
	"noone/internal/portscan"
	"noone/internal/procnet"
)

func runDotNetMatrixFullPluginsSuite(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	siteID string,
	version string,
	expect dotnetMatrixExpectation,
	connRes *app.ConnectResult,
) {
	t.Helper()
	actor := app.AdminActor()

	assertDotNetMatrixPluginDiag(t, ctx, env, actor, siteID, version, expect, connRes)
	assertDotNetMatrixPluginDispatch(t, ctx, env, actor, siteID, expect.expectedPluginVariants)

	t.Run("fs_manager", func(t *testing.T) {
		assertDotNetMatrixFSManagerAllActions(t, ctx, env, actor, siteID, version)
	})
	t.Run("cmd_exec", func(t *testing.T) {
		assertDotNetMatrixCmdExecAllActions(t, ctx, env, actor, siteID, expect.hasBash)
	})
	t.Run("net_port_scan", func(t *testing.T) {
		assertDotNetMatrixPortScanAllActions(t, ctx, env, actor, siteID)
	})
	t.Run("sys_proc_net", func(t *testing.T) {
		assertDotNetMatrixProcNetAllModes(t, ctx, env, actor, siteID, expect.processName, expect.expectPIDCorrelation)
	})
	t.Run("net_http_repeater", func(t *testing.T) {
		assertDotNetMatrixHTTPRepeaterAllActions(t, ctx, env, actor, siteID, expect)
	})
	t.Run("net_http_download", func(t *testing.T) {
		assertMatrixHTTPDownload(t, ctx, env, actor, siteID, "http://127.0.0.1:8080"+dotnetMatrixBusinessPath)
	})
	t.Run("db_manager", func(t *testing.T) {
		assertDotNetMatrixDBManager(t, ctx, env, actor, siteID)
	})
	t.Run("db_inspector", func(t *testing.T) {
		assertDotNetMatrixDBInspector(t, ctx, env, actor, siteID)
	})
	t.Run("archive_pack", func(t *testing.T) {
		assertDotNetMatrixArchivePack(t, ctx, env, actor, siteID, version)
	})
	t.Run("net_recon", func(t *testing.T) {
		assertDotNetMatrixReconAllActions(t, ctx, env, actor, siteID)
	})
	t.Run("dotnet_config_audit", func(t *testing.T) {
		assertDotNetMatrixConfigAudit(t, ctx, env, actor, siteID, expect)
	})
	t.Run("dotnet_assembly", func(t *testing.T) {
		assertDotNetMatrixDotNetAssembly(t, ctx, env, actor, siteID, expect)
	})
	t.Run("dotnet_snippet", func(t *testing.T) {
		assertDotNetMatrixDotNetSnippet(t, ctx, env, actor, siteID, expect)
	})
	t.Run("dotnet_interop", func(t *testing.T) {
		assertDotNetMatrixDotNetInterop(t, ctx, env, actor, siteID)
	})
	t.Run("dotnet_bundle", func(t *testing.T) {
		assertDotNetMatrixDotNetBundle(t, ctx, env, actor, siteID, expect)
	})
	t.Run("plugin_lifecycle", func(t *testing.T) {
		assertDotNetMatrixPluginLifecycle(t, ctx, env, actor, siteID, expect.expectedPluginVariants)
	})
}

func assertDotNetMatrixPluginDiag(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	version string,
	expect dotnetMatrixExpectation,
	connRes *app.ConnectResult,
) {
	t.Helper()
	if !connRes.AutoCollected || connRes.InitialSnapshot == nil {
		t.Fatalf("initial connect did not collect diag.sys_info snapshot: auto=%v err=%q", connRes.AutoCollected, connRes.AutoCollectErr)
	}
	snap, _, err := env.svc.CollectSnapshot(ctx, actor, siteID, "full-plugins-diag-"+version)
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
	assertDotNetMatrixDiagnostics(t, &sysInfo, expect)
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

func assertDotNetMatrixPluginDispatch(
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

func assertDotNetMatrixFSManagerAllActions(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	version string,
) {
	t.Helper()
	safeVer := strings.NewReplacer(".", "-", "/", "-", ":", "-").Replace(version)
	workDir := fmt.Sprintf("/tmp/noone-dotnet-plugins-%s-%d", safeVer, time.Now().UnixNano())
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

	// 1. mkdir + allowed_roots denial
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

	// 4. read (bytes with offset/limit, lines mode, binary detection, invalid_range & path_not_found)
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
	uploadData := bytes.Repeat([]byte("NOONE-DOTNET-CHUNK-0123456789ABCD"), 320) // 10,560 bytes -> 3 chunks at 4096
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

	// 7. hash (direct fs.manager plugin action=hash for sha256 and md5)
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

func assertDotNetMatrixCmdExecAllActions(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	hasBash bool,
) {
	t.Helper()

	res, err := env.svc.ExecCommand(ctx, actor, siteID, cmdexec.ExecRequest{
		Cmd:   "echo NOONE_STDOUT_OK && echo NOONE_STDERR_OK >&2",
		Cwd:   "/tmp",
		Shell: "sh",
	})
	if err != nil {
		t.Fatalf("ExecCommand(sh): %v", err)
	}
	if res.ExitCode != 0 || res.TimedOut || res.Backend != "Diagnostics.Process" || res.Cwd != "/tmp" {
		t.Fatalf("ExecCommand(sh) unexpected metadata: %+v", res)
	}
	if !strings.Contains(res.Stdout, "NOONE_STDOUT_OK") || !strings.Contains(res.Stderr, "NOONE_STDERR_OK") {
		t.Fatalf("ExecCommand(sh) stdout=%q stderr=%q", res.Stdout, res.Stderr)
	}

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
	}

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

	_, err = env.svc.ExecCommand(ctx, actor, siteID, cmdexec.ExecRequest{
		Cmd: "echo hi",
		Cwd: "/noone-invalid-cwd-xyz",
	})
	var cmdErr *cmdexec.Error
	if !errors.As(err, &cmdErr) || cmdErr.Code != "invalid_cwd" {
		t.Fatalf("ExecCommand(invalid_cwd) got %v, want invalid_cwd", err)
	}
}

func assertDotNetMatrixPortScanAllActions(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
) {
	t.Helper()

	scanRes, err := env.svc.ScanPorts(ctx, actor, siteID, portscan.ScanRequest{
		IP:          "127.0.0.1",
		Ports:       []int{8080},
		PortsExpr:   "1,65534-65535",
		TimeoutMS:   500,
		Concurrency: 16,
	})
	if err != nil {
		t.Fatalf("ScanPorts(explicit+expr): %v", err)
	}
	if scanRes.Backend != "socket" {
		t.Fatalf("ScanPorts backend = %q, want socket", scanRes.Backend)
	}
	if scanRes.Summary.TotalRequested != 4 || scanRes.Summary.CheckedCount != 4 {
		t.Fatalf("ScanPorts summary counts unexpected: %+v", scanRes.Summary)
	}
	if !slices.Contains(scanRes.OpenPorts, 8080) {
		t.Fatalf("ScanPorts did not detect open port 8080: open=%v", scanRes.OpenPorts)
	}
	for _, closed := range []int{1, 65534, 65535} {
		if slices.Contains(scanRes.OpenPorts, closed) {
			t.Fatalf("ScanPorts unexpectedly reported closed port %d as open: %v", closed, scanRes.OpenPorts)
		}
	}
	found8080 := false
	for _, f := range scanRes.Findings {
		if f.Port == 8080 && f.CommonRisk && f.Service != "" {
			found8080 = true
		}
	}
	if !found8080 {
		t.Fatalf("ScanPorts findings missing risk catalog entry for 8080: %+v", scanRes.Findings)
	}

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
	if !slices.Contains(riskRes.OpenPorts, 8080) {
		t.Fatalf("ScanPorts(common risk ports) missing 8080: open=%v", riskRes.OpenPorts)
	}
}

func assertDotNetMatrixProcNetAllModes(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	processName string,
	expectPIDCorrelation bool,
) {
	t.Helper()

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
	wantProc := strings.ToLower(processName)
	hasRuntimeProc := false
	for _, p := range allRes.Processes {
		if strings.Contains(strings.ToLower(p.Name), wantProc) || strings.Contains(strings.ToLower(p.Command), wantProc) {
			hasRuntimeProc = true
			break
		}
	}
	if !hasRuntimeProc {
		t.Fatalf("CollectProcNet(all) did not list %s process: %+v", processName, allRes.Processes)
	}
	has8080Listen := false
	has8080Correlated := false
	for _, port := range allRes.Ports {
		if port.LocalPort == 8080 && port.State == "LISTEN" {
			has8080Listen = true
			if port.PID > 0 {
				has8080Correlated = true
			}
		}
	}
	if !has8080Listen {
		t.Fatalf("CollectProcNet(all) did not list listening port 8080: %+v", allRes.Ports)
	}
	if expectPIDCorrelation {
		if allRes.Summary.CorrelatedPIDCount == 0 || !has8080Correlated {
			t.Fatalf("CollectProcNet(all) did not correlate listening port 8080 to a PID: summary=%+v ports=%+v", allRes.Summary, allRes.Ports)
		}
	}

	procRes, err := env.svc.CollectProcNet(ctx, actor, siteID, procnet.SnapshotRequest{
		Mode: procnet.ModeProc,
	})
	if err != nil {
		t.Fatalf("CollectProcNet(proc): %v", err)
	}
	if procRes.Mode != procnet.ModeProc || procRes.Summary.ProcessCount == 0 || len(procRes.Ports) != 0 {
		t.Fatalf("CollectProcNet(proc) unexpected result: mode=%q procs=%d ports=%d", procRes.Mode, procRes.Summary.ProcessCount, len(procRes.Ports))
	}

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

func assertDotNetMatrixHTTPRepeaterAllActions(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	expect dotnetMatrixExpectation,
) {
	t.Helper()
	wantBackend := "httpwebrequest"
	if expect.expectedPluginVariants[assets.PluginIDHttpRepeater] == "net8-universal" {
		wantBackend = "httpclient_net8"
	}
	businessURL := "http://127.0.0.1:8080" + dotnetMatrixBusinessPath

	// 1. GET with enabled/disabled query params, custom headers, and Basic auth
	getRes, err := env.svc.SendHTTPRequest(ctx, actor, siteID, httprepeater.SendRequest{
		Method: "GET",
		URL:    businessURL,
		QueryParams: []httprepeater.KeyValue{
			{Key: "active", Value: "yes", Enabled: true},
			{Key: "ignored", Value: "no", Enabled: false},
		},
		Headers: []httprepeater.KeyValue{
			{Key: "X-NoOne-Probe", Value: "dotnet-matrix", Enabled: true},
		},
		Auth: httprepeater.AuthConfig{
			Type:     "basic",
			Username: "alice",
			Password: "secret",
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
		!strings.Contains(getRes.RawRequest, "Authorization: Basic ") ||
		!strings.Contains(getRes.RawResponse, "HTTP/1.") {
		t.Fatalf("SendHTTPRequest(GET) raw transcript mismatch:\nREQ:\n%s\nRESP:\n%s", getRes.RawRequest, getRes.RawResponse)
	}

	// 2. POST with JSON body
	postJSON, err := env.svc.SendHTTPRequest(ctx, actor, siteID, httprepeater.SendRequest{
		Method:       "POST",
		URL:          businessURL,
		BodyType:     "json",
		BodyText:     `{"probe":"dotnet-repeater"}`,
		TimeoutMS:    5000,
		InsecureTLS:  new(false),
		MaxBodyBytes: httprepeater.DefaultMaxBodyBytes,
	})
	if err != nil {
		t.Fatalf("SendHTTPRequest(POST json): %v", err)
	}
	if postJSON.StatusCode != http.StatusOK || !strings.Contains(postJSON.BodyText, `"business_ok":true`) {
		t.Fatalf("SendHTTPRequest(POST json) unexpected response: status=%d body=%q", postJSON.StatusCode, postJSON.BodyText)
	}
	if expect.isCore && !strings.Contains(postJSON.BodyText, `"method":"POST"`) {
		t.Fatalf("SendHTTPRequest(POST json) expected method=POST echo on ASP.NET Core, got %q", postJSON.BodyText)
	}

	// 3. PUT with x-www-form-urlencoded body
	putForm, err := env.svc.SendHTTPRequest(ctx, actor, siteID, httprepeater.SendRequest{
		Method:   "PUT",
		URL:      businessURL,
		BodyType: "urlencoded",
		URLEncoded: []httprepeater.KeyValue{
			{Key: "k", Value: "v", Enabled: true},
		},
		TimeoutMS:    5000,
		InsecureTLS:  new(false),
		MaxBodyBytes: httprepeater.DefaultMaxBodyBytes,
	})
	if err != nil {
		t.Fatalf("SendHTTPRequest(PUT urlencoded): %v", err)
	}
	if putForm.StatusCode != http.StatusOK || (expect.isCore && !strings.Contains(putForm.BodyText, `"method":"PUT"`)) {
		t.Fatalf("SendHTTPRequest(PUT urlencoded) unexpected response: status=%d body=%q", putForm.StatusCode, putForm.BodyText)
	}

	// 4. POST with multipart/form-data (text + file)
	postMulti, err := env.svc.SendHTTPRequest(ctx, actor, siteID, httprepeater.SendRequest{
		Method:   "POST",
		URL:      businessURL,
		BodyType: "form_data",
		FormData: []httprepeater.FormDataItem{
			{Key: "field", Type: "text", Value: "ok", Enabled: true},
			{Key: "upload", Type: "file", FileName: "probe.txt", ContentType: "text/plain", ContentBase64: base64.StdEncoding.EncodeToString([]byte("dotnet-file-data")), Enabled: true},
		},
		TimeoutMS:    5000,
		InsecureTLS:  new(false),
		MaxBodyBytes: httprepeater.DefaultMaxBodyBytes,
	})
	if err != nil {
		t.Fatalf("SendHTTPRequest(POST form_data): %v", err)
	}
	if postMulti.StatusCode != http.StatusOK || !strings.Contains(postMulti.RawRequest, "multipart/form-data") {
		t.Fatalf("SendHTTPRequest(POST form_data) unexpected response: status=%d", postMulti.StatusCode)
	}

	// 5. HEAD returns 200 with empty body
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

	// 6. Alternate route check: Mono returns 404, ASP.NET Core MapFallback echoes path with 200
	altRes, err := env.svc.SendHTTPRequest(ctx, actor, siteID, httprepeater.SendRequest{
		Method:       "GET",
		URL:          "http://127.0.0.1:8080/noone-repeater-missing-404",
		TimeoutMS:    5000,
		InsecureTLS:  new(false),
		MaxBodyBytes: httprepeater.DefaultMaxBodyBytes,
	})
	if err != nil {
		t.Fatalf("SendHTTPRequest(alt route): %v", err)
	}
	if expect.isCore {
		if altRes.StatusCode != http.StatusOK || !strings.Contains(altRes.BodyText, `"/noone-repeater-missing-404"`) {
			t.Fatalf("SendHTTPRequest(alt route ASP.NET Core) status=%d body=%q", altRes.StatusCode, altRes.BodyText)
		}
	} else if altRes.StatusCode != http.StatusNotFound {
		t.Fatalf("SendHTTPRequest(alt route Mono) status=%d, want 404", altRes.StatusCode)
	}

	// 7. Unreachable local port maps to structured httprepeater.Error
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

func assertDotNetMatrixDBManager(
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
	if err != nil || insp == nil || insp.Runtime.Language != "dotnet" {
		t.Fatalf("InspectDatabaseDrivers(dotnet) failed: insp=%+v err=%v", insp, err)
	}
	badResp, err := env.svc.ExecBuiltinPlugin(ctx, actor, siteID, assets.PluginIDDBManager, map[string]string{"a": ""}, 15000)
	if err != nil || badResp == nil || badResp.Result["ok"] != "0" || badResp.Result["error_code"] != "invalid_argument" {
		t.Fatalf("db.manager empty action expected invalid_argument, got resp=%+v err=%v", badResp, err)
	}
}

func assertDotNetMatrixDBInspector(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
) {
	t.Helper()
	res, err := env.svc.InspectSiteDatabases(ctx, actor, siteID, dbmanager.SiteInspectionRequest{})
	if err != nil || res == nil || res.Runtime == nil || res.Runtime.Language != "dotnet" {
		t.Fatalf("InspectSiteDatabases(dotnet) failed: res=%+v err=%v", res, err)
	}
}

func assertDotNetMatrixPluginLifecycle(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	expectedVariants map[string]string,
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
		assets.PluginIDDotNetConfigAudit,
		assets.PluginIDDotNetAssembly,
		assets.PluginIDDotNetSnippet,
		assets.PluginIDDotNetInterop,
		assets.PluginIDDotNetBundle,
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
	assertDotNetMatrixPluginDispatch(t, ctx, env, actor, siteID, expectedVariants)
	res, err := env.svc.ScanPorts(ctx, actor, siteID, portscan.ScanRequest{
		IP:    "127.0.0.1",
		Ports: []int{8080},
	})
	if err != nil || !slices.Contains(res.OpenPorts, 8080) {
		t.Fatalf("ScanPorts after unload+reload failed: res=%+v err=%v", res, err)
	}
}

func assertDotNetMatrixArchivePack(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	version string,
) {
	t.Helper()
	safeVer := strings.NewReplacer(".", "-", "/", "-", ":", "-").Replace(version)
	workDir := fmt.Sprintf("/tmp/noone-dotnet-archive-%s-%d", safeVer, time.Now().UnixNano())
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
		workDir + "/dir/a.txt":     "alpha-dotnet",
		workDir + "/dir/sub/b.txt": "beta-dotnet",
		workDir + "/single.txt":    "single-dotnet",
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

func assertDotNetMatrixReconAllActions(t *testing.T, ctx context.Context, env *testEnv, actor app.Actor, siteID string) {
	t.Helper()
	assertMatrixReconAllActions(t, ctx, env, actor, siteID)
}

func assertDotNetMatrixConfigAudit(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	expect dotnetMatrixExpectation,
) {
	t.Helper()
	resp, err := env.svc.ExecBuiltinPlugin(ctx, actor, siteID, assets.PluginIDDotNetConfigAudit, map[string]string{
		"action":        "audit",
		"include_cloud": "0",
	}, 20000)
	if err != nil {
		t.Fatalf("ExecBuiltinPlugin(dotnet.config_audit): %v", err)
	}
	if resp == nil || resp.Result["ok"] != "1" {
		t.Fatalf("dotnet.config_audit failed: resp=%+v", resp)
	}
	if resp.Result["z"] != "raw" {
		t.Fatalf("dotnet.config_audit expected decompressed z=raw, got %q", resp.Result["z"])
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(resp.Result["d"]), &doc); err != nil {
		t.Fatalf("unmarshal dotnet.config_audit d JSON: %v", err)
	}
	rt, _ := doc["runtime"].(map[string]any)
	if rt == nil || rt["language"] != "dotnet" {
		t.Fatalf("dotnet.config_audit runtime mismatch: %+v", doc["runtime"])
	}
	if expect.isCore {
		coreCfg, _ := doc["aspnetcore_config"].(map[string]any)
		if coreCfg == nil || coreCfg["available"] != true {
			t.Fatalf("dotnet.config_audit expected aspnetcore_config available=true on core host, got %+v", doc["aspnetcore_config"])
		}
	}
}

func resolveMatrixRoslynPackPath() string {
	if envPath := strings.TrimSpace(os.Getenv("NOONE_DOTNET_ROSLYN_PACK")); envPath != "" {
		if info, err := os.Stat(envPath); err == nil && !info.IsDir() {
			return envPath
		}
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		p := filepath.Join(home, ".noone", "assets", "dotnet-code-exec", "roslyn-net8", "roslyn-net8.zip")
		if info, serr := os.Stat(p); serr == nil && !info.IsDir() {
			return p
		}
	}
	return ""
}

func buildMatrixNet6Assembly(t *testing.T, asmName, csSource string, refs map[string][]byte, padBytes int) []byte {
	t.Helper()
	dotnetBin, err := exec.LookPath("dotnet")
	if err != nil {
		t.Fatalf("dotnet SDK required for matrix assembly build: %v", err)
	}
	tmpDir := t.TempDir()
	projDir := filepath.Join(tmpDir, asmName)
	outDir := filepath.Join(tmpDir, "out")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var refXML strings.Builder
	if len(refs) > 0 {
		refXML.WriteString("  <ItemGroup>\n")
		for name, raw := range refs {
			if err := os.WriteFile(filepath.Join(projDir, name), raw, 0o600); err != nil {
				t.Fatal(err)
			}
			simple := strings.TrimSuffix(name, ".dll")
			fmt.Fprintf(&refXML, "    <Reference Include=%q><HintPath>%s</HintPath></Reference>\n", simple, name)
		}
		refXML.WriteString("  </ItemGroup>\n")
	}
	if padBytes > 0 {
		pad := make([]byte, padBytes)
		_, _ = rand.Read(pad)
		if err := os.WriteFile(filepath.Join(projDir, "pad.bin"), pad, 0o600); err != nil {
			t.Fatal(err)
		}
		refXML.WriteString("  <ItemGroup><EmbeddedResource Include=\"pad.bin\" /></ItemGroup>\n")
	}
	csproj := fmt.Sprintf(`<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <TargetFramework>net6.0</TargetFramework>
    <AssemblyName>%s</AssemblyName>
    <ImplicitUsings>disable</ImplicitUsings>
    <Nullable>disable</Nullable>
  </PropertyGroup>
%s</Project>
`, asmName, refXML.String())
	if err := os.WriteFile(filepath.Join(projDir, asmName+".csproj"), []byte(csproj), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projDir, asmName+".cs"), []byte(csSource), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(dotnetBin, "build", projDir, "-c", "Release", "-o", outDir, "--nologo", "-v", "quiet").CombinedOutput(); err != nil {
		t.Fatalf("dotnet build %s failed: %v\n%s", asmName, err, string(out))
	}
	dllBytes, err := os.ReadFile(filepath.Join(outDir, asmName+".dll"))
	if err != nil {
		t.Fatalf("read built %s.dll: %v", asmName, err)
	}
	return dllBytes
}

func compileMatrixMonoClassAssembly(t *testing.T, ctx context.Context, env *testEnv, actor app.Actor, siteID, className, source string) []byte {
	t.Helper()
	compEnv, err := env.svc.CompileDotNetSnippet(ctx, actor, siteID, app.DotNetSnippetCompileInput{
		Mode:      "class",
		ClassName: className,
		Source:    source,
	})
	if err != nil || compEnv.Status != "ok" {
		t.Fatalf("Mono CompileDotNetSnippet(%s) failed: env=%+v err=%v", className, compEnv, err)
	}
	compData, ok := compEnv.Data.(app.DotNetSnippetCompileData)
	if !ok || compData.AssemblyBytesB64 == "" {
		t.Fatalf("Mono CompileDotNetSnippet(%s) missing AssemblyBytesB64: %#v", className, compEnv.Data)
	}
	raw, decErr := base64.StdEncoding.DecodeString(compData.AssemblyBytesB64)
	if decErr != nil || len(raw) == 0 {
		t.Fatalf("decode Mono compiled bytes: err=%v len=%d", decErr, len(raw))
	}
	return raw
}

func assertDotNetMatrixDotNetAssembly(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	expect dotnetMatrixExpectation,
) {
	t.Helper()
	var dllBytes []byte
	if expect.isCore {
		dllBytes = buildMatrixNet6Assembly(t, "MatrixAsmDemo", `using System;
namespace MatrixAsmDemo {
    public class Worker {
        public string Ping(string who) {
            Console.WriteLine("matrix-asm-stdout:" + who);
            return "asm:" + who;
        }
        public static int Main(string[] args) {
            Console.WriteLine("matrix-main:" + (args != null && args.Length > 0 ? args[0] : "none"));
            return 0;
        }
    }
}`, nil, 0)
	} else {
		dllBytes = compileMatrixMonoClassAssembly(t, ctx, env, actor, siteID, "MatrixAsmWorker", `using System;
public class MatrixAsmWorker {
    public string Ping(string who) {
        Console.WriteLine("matrix-asm-stdout:" + who);
        return "asm:" + who;
    }
    public static int Main(string[] args) {
        Console.WriteLine("matrix-main:" + (args != null && args.Length > 0 ? args[0] : "none"));
        return 0;
    }
    public override string ToString() { return "MatrixAsmWorker"; }
}`)
	}

	typeName := "MatrixAsmDemo.Worker"
	if !expect.isCore {
		typeName = "MatrixAsmWorker"
	}

	inspEnv, err := env.svc.InspectDotNetAssembly(ctx, actor, siteID, app.DotNetAssemblyInspectInput{
		Action:        "inspect",
		PayloadBase64: base64.StdEncoding.EncodeToString(dllBytes),
	})
	if err != nil || inspEnv.Status != "ok" {
		t.Fatalf("InspectDotNetAssembly failed: env=%+v err=%v", inspEnv, err)
	}
	inspData, _ := inspEnv.Data.(map[string]any)
	asmID, _ := inspData["asm_id"].(string)
	if asmID == "" {
		t.Fatalf("InspectDotNetAssembly missing asm_id: %+v", inspData)
	}

	invEnv, err := env.svc.InvokeDotNetAssembly(ctx, actor, siteID, app.DotNetAssemblyInvokeInput{
		Action:   "invoke",
		AsmID:    asmID,
		TypeName: typeName,
		Method:   "Ping",
		Args:     []string{"matrix"},
	})
	if err != nil || invEnv.Status != "ok" {
		t.Fatalf("InvokeDotNetAssembly(Ping) failed: env=%+v err=%v", invEnv, err)
	}
	invData, _ := invEnv.Data.(map[string]any)
	if invData["result"] != "asm:matrix" || !strings.Contains(fmt.Sprint(invData["stdout"]), "matrix-asm-stdout:matrix") {
		t.Fatalf("InvokeDotNetAssembly(Ping) unexpected result: %+v", invData)
	}

	if expect.expectedPluginVariants[assets.PluginIDDotNetAssembly] == "net8-universal" {
		bigDLL := buildMatrixNet6Assembly(t, "MatrixAsmBig", `using System;
namespace MatrixAsmBig {
    public class BigEcho {
        public static string Echo(string s) { return "big:" + s; }
    }
}`, nil, 560*1024)
		bigEnv, berr := env.svc.InspectDotNetAssembly(ctx, actor, siteID, app.DotNetAssemblyInspectInput{
			Action:        "inspect",
			PayloadBase64: base64.StdEncoding.EncodeToString(bigDLL),
			ParentKind:    dotnetexec.ParentBCLOnly,
		})
		if berr != nil || bigEnv.Status != "ok" {
			t.Fatalf("InspectDotNetAssembly(>512KiB blob_stage) failed: env=%+v err=%v", bigEnv, berr)
		}
		bigData, _ := bigEnv.Data.(map[string]any)
		bigID, _ := bigData["asm_id"].(string)
		if bigID != "" {
			_, _ = env.svc.InspectDotNetAssembly(ctx, actor, siteID, app.DotNetAssemblyInspectInput{Action: "unload", AsmID: bigID})
		}
	}

	if unlEnv, uerr := env.svc.InspectDotNetAssembly(ctx, actor, siteID, app.DotNetAssemblyInspectInput{
		Action: "unload",
		AsmID:  asmID,
	}); uerr != nil || unlEnv.Status != "ok" {
		t.Fatalf("InspectDotNetAssembly(unload) failed: env=%+v err=%v", unlEnv, uerr)
	}
}

func assertDotNetMatrixDotNetSnippet(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	expect dotnetMatrixExpectation,
) {
	t.Helper()
	isNet8 := expect.expectedPluginVariants[assets.PluginIDDotNetSnippet] == "net8-universal"

	stEnv, err := env.svc.ManageDotNetCompiler(ctx, actor, siteID, app.DotNetCompilerManageInput{Action: "status"})
	if err != nil {
		t.Fatalf("ManageDotNetCompiler(status) RPC error: %v", err)
	}

	switch {
	case isNet8:
		stData, _ := stEnv.Data.(map[string]any)
		if stEnv.Status != "ok" || stData["compiler_engine"] != "roslyn" {
			t.Fatalf("net8 compiler status mismatch: env=%+v", stEnv)
		}
		packPath := resolveMatrixRoslynPackPath()
		if packPath == "" {
			if os.Getenv("NOONE_CONTAINER_MATRIX") == "1" {
				t.Fatalf("roslyn-net8.zip is required in NOONE_CONTAINER_MATRIX=1 mode")
			}
			// Without local pack, verify compiler_unavailable cleanly.
			runEnv, rerr := env.svc.RunDotNetSnippet(ctx, actor, siteID, app.DotNetSnippetRunInput{
				Mode: "body",
				Body: "return 1;",
			})
			if rerr != nil || runEnv.Status != "error" || runEnv.ErrorCode != "compiler_unavailable" {
				t.Fatalf("net8 without Roslyn expected compiler_unavailable, got env=%+v err=%v", runEnv, rerr)
			}
			return
		}

		instEnv, ierr := env.svc.ManageDotNetCompiler(ctx, actor, siteID, app.DotNetCompilerManageInput{
			Action:   "install",
			PackPath: packPath,
		})
		if ierr != nil || instEnv.Status != "ok" {
			t.Fatalf("ManageDotNetCompiler(install) failed: env=%+v err=%v", instEnv, ierr)
		}
		instData, _ := instEnv.Data.(map[string]any)
		if instData["installed"] != true {
			t.Fatalf("ManageDotNetCompiler(install) expected installed=true: %+v", instData)
		}
	case expect.isCore:
		// net35-universal on .NET 6 Linux host: CodeDom is absent on Linux .NET 6.
		runEnv, rerr := env.svc.RunDotNetSnippet(ctx, actor, siteID, app.DotNetSnippetRunInput{
			Mode: "body",
			Body: "return 1;",
		})
		if rerr != nil || runEnv.Status != "error" || runEnv.ErrorCode == "" {
			t.Fatalf("net35-universal on .NET 6 expected structured compiler error, got env=%+v err=%v", runEnv, rerr)
		}
		return
	default:
		// Mono: CodeDom is available natively.
		stData, _ := stEnv.Data.(map[string]any)
		if stEnv.Status != "ok" || stData["compiler_engine"] != "codedom" || stData["installed"] != true {
			t.Fatalf("Mono compiler status expected codedom installed=true: env=%+v", stEnv)
		}
	}

	compEnv, err := env.svc.CompileDotNetSnippet(ctx, actor, siteID, app.DotNetSnippetCompileInput{
		Mode: "body",
		Body: `Println("matrix-compile"); return 42;`,
	})
	if err != nil || compEnv.Status != "ok" {
		t.Fatalf("CompileDotNetSnippet failed: env=%+v err=%v", compEnv, err)
	}
	compData, ok := compEnv.Data.(app.DotNetSnippetCompileData)
	if !ok || compData.ArtifactID == "" {
		t.Fatalf("CompileDotNetSnippet missing ArtifactID: %#v", compEnv.Data)
	}

	bodyRun, err := env.svc.RunDotNetSnippet(ctx, actor, siteID, app.DotNetSnippetRunInput{
		Mode:   "body",
		Body:   `Println("matrix-body:" + Args[0]); return Params["secret"];`,
		Args:   []string{"ok"},
		Params: map[string]string{"secret": "matrix-snip-plain"},
	})
	if err != nil || bodyRun.Status != "ok" {
		t.Fatalf("RunDotNetSnippet(body) failed: env=%+v err=%v", bodyRun, err)
	}
	bodyData, ok := bodyRun.Data.(app.DotNetSnippetRunData)
	if !ok || bodyData.Result != "matrix-snip-plain" || !strings.Contains(bodyData.BufferedOutput, "matrix-body:ok") {
		t.Fatalf("RunDotNetSnippet(body) mismatch: %+v", bodyRun.Data)
	}

	classRun, err := env.svc.RunDotNetSnippet(ctx, actor, siteID, app.DotNetSnippetRunInput{
		Mode:      "class",
		ClassName: "MatrixSnippetClass",
		Source:    `public class MatrixSnippetClass { public override string ToString() { return "matrix-class-ok"; } }`,
	})
	if err != nil || classRun.Status != "ok" {
		t.Fatalf("RunDotNetSnippet(class) failed: env=%+v err=%v", classRun, err)
	}
	classData, _ := classRun.Data.(app.DotNetSnippetRunData)
	if classData.Result != "matrix-class-ok" {
		t.Fatalf("RunDotNetSnippet(class) result=%q, want matrix-class-ok", classData.Result)
	}
}

func assertDotNetMatrixDotNetInterop(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
) {
	t.Helper()
	st, err := env.svc.GetDotNetExecStatus(ctx, actor, siteID)
	if err != nil {
		t.Fatalf("GetDotNetExecStatus: %v", err)
	}

	candidates := []string{"libc.so.6", "libc"}
	if strings.EqualFold(st.LibcFamily, "musl") {
		muslArch := "x86_64"
		if strings.Contains(strings.ToLower(st.OSArch), "arm64") || strings.Contains(strings.ToLower(st.OSArch), "aarch64") {
			muslArch = "aarch64"
		}
		candidates = []string{"libc.musl-" + muslArch + ".so.1", "libc.so.6", "libc"}
	}

	var libID string
	var loadedLib string
	var lastErr string
	for _, cand := range candidates {
		loadEnv, lerr := env.svc.ManageDotNetInteropRuntime(ctx, actor, siteID, app.DotNetInteropRuntimeInput{
			Action:  "load_library",
			Library: cand,
		})
		if lerr != nil {
			lastErr = lerr.Error()
			continue
		}
		if loadEnv.Status == "ok" {
			data, _ := loadEnv.Data.(map[string]any)
			if id, _ := data["lib_id"].(string); id != "" {
				libID = id
				loadedLib = cand
				break
			}
		} else {
			lastErr = loadEnv.ErrorCode + ":" + loadEnv.ErrorMessage
		}
	}
	if libID == "" {
		t.Fatalf("failed to load libc on target (libc_family=%q arch=%q candidates=%v): %s", st.LibcFamily, st.OSArch, candidates, lastErr)
	}

	expEnv, err := env.svc.InspectDotNetInterop(ctx, actor, siteID, app.DotNetInteropInspectInput{
		Action: "get_export",
		LibID:  libID,
		Symbol: "strlen",
	})
	if err != nil || expEnv.Status != "ok" {
		t.Fatalf("InspectDotNetInterop(get_export strlen on %s) failed: env=%+v err=%v", loadedLib, expEnv, err)
	}

	callEnv, err := env.svc.InvokeDotNetInteropNative(ctx, actor, siteID, app.DotNetInteropNativeInput{
		Action:           "call",
		LibID:            libID,
		Symbol:           "strlen",
		ReturnType:       "int32",
		CaptureLastError: true,
		Args: []app.DotNetInteropArgSpec{
			{Type: "cstring", Value: "hello"},
		},
	})
	if err != nil || callEnv.Status != "ok" {
		t.Fatalf("InvokeDotNetInteropNative(strlen) failed: env=%+v err=%v", callEnv, err)
	}
	callData, _ := callEnv.Data.(map[string]any)
	if fmt.Sprint(callData["result"]) != "5" {
		t.Fatalf("InvokeDotNetInteropNative(strlen 'hello') result=%v, want 5", callData["result"])
	}

	pidEnv, err := env.svc.InvokeDotNetInteropNative(ctx, actor, siteID, app.DotNetInteropNativeInput{
		Action:     "call",
		LibID:      libID,
		Symbol:     "getpid",
		ReturnType: "int32",
	})
	if err != nil || pidEnv.Status != "ok" {
		t.Fatalf("InvokeDotNetInteropNative(getpid) failed: env=%+v err=%v", pidEnv, err)
	}
	pidData, _ := pidEnv.Data.(map[string]any)
	if pidVal, _ := pidData["result"].(float64); pidVal <= 0 {
		// In-process Go map may hold int/int32/float64 depending on roundtrip
		if fmt.Sprint(pidData["result"]) == "0" || fmt.Sprint(pidData["result"]) == "" {
			t.Fatalf("InvokeDotNetInteropNative(getpid) unexpected result: %+v", pidData)
		}
	}

	allocEnv, err := env.svc.InvokeDotNetInteropNative(ctx, actor, siteID, app.DotNetInteropNativeInput{
		Action: "alloc",
		Size:   64,
	})
	if err != nil || allocEnv.Status != "ok" {
		t.Fatalf("interop alloc failed: env=%+v err=%v", allocEnv, err)
	}
	allocData, _ := allocEnv.Data.(map[string]any)
	memID, _ := allocData["mem_id"].(string)
	if memID == "" {
		t.Fatalf("interop alloc missing mem_id: %+v", allocData)
	}
	if wEnv, wErr := env.svc.InvokeDotNetInteropNative(ctx, actor, siteID, app.DotNetInteropNativeInput{
		Action: "write_cstring",
		MemID:  memID,
		Value:  "matrix-mem-plain",
	}); wErr != nil || wEnv.Status != "ok" {
		t.Fatalf("interop write_cstring failed: env=%+v err=%v", wEnv, wErr)
	}
	rEnv, err := env.svc.InvokeDotNetInteropNative(ctx, actor, siteID, app.DotNetInteropNativeInput{
		Action: "read_cstring",
		MemID:  memID,
		Length: 32,
	})
	if err != nil || rEnv.Status != "ok" {
		t.Fatalf("interop read_cstring failed: env=%+v err=%v", rEnv, err)
	}
	if rData, _ := rEnv.Data.(map[string]any); rData["value"] != "matrix-mem-plain" {
		t.Fatalf("interop read_cstring mismatch: %+v", rData)
	}
	if fEnv, fErr := env.svc.InvokeDotNetInteropNative(ctx, actor, siteID, app.DotNetInteropNativeInput{
		Action: "free",
		MemID:  memID,
	}); fErr != nil || fEnv.Status != "ok" {
		t.Fatalf("interop free failed: env=%+v err=%v", fEnv, fErr)
	}

	if relEnv, relErr := env.svc.ManageDotNetInteropRuntime(ctx, actor, siteID, app.DotNetInteropRuntimeInput{
		Action: "release_library",
		LibID:  libID,
	}); relErr != nil || relEnv.Status != "ok" {
		t.Fatalf("interop release_library failed: env=%+v err=%v", relEnv, relErr)
	}
}

func assertDotNetMatrixDotNetBundle(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	expect dotnetMatrixExpectation,
) {
	t.Helper()
	var depBytes, appBytes []byte
	var appAsmName, typeName string
	if expect.isCore {
		depBytes = buildMatrixNet6Assembly(t, "MatrixBndDep", `using System;
namespace MatrixBndDep {
    public static class Greeter {
        public static string Greet(string n) { return "MatrixBnd:" + n; }
    }
}`, nil, 0)
		appBytes = buildMatrixNet6Assembly(t, "MatrixBndApp", `using System;
using MatrixBndDep;
namespace MatrixBndApp {
    public class Runner {
        public string Ping(string who) {
            Console.WriteLine("matrix-bnd:" + who);
            return Greeter.Greet(who);
        }
    }
}`, map[string][]byte{"MatrixBndDep.dll": depBytes}, 0)
		appAsmName = "MatrixBndApp"
		typeName = "MatrixBndApp.Runner"
	} else {
		appBytes = compileMatrixMonoClassAssembly(t, ctx, env, actor, siteID, "MonoBndRunner", `using System;
public class MonoBndRunner {
    public string Ping(string who) {
        Console.WriteLine("matrix-bnd:" + who);
        return "MatrixBnd:" + who;
    }
    public override string ToString() { return "MonoBndRunner"; }
}`)
		appAsmName = "MonoBndRunner"
		typeName = "MonoBndRunner"
	}

	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	if len(depBytes) > 0 {
		wDep, _ := zw.Create("MatrixBndDep.dll")
		_, _ = wDep.Write(depBytes)
	}
	wApp, _ := zw.Create(appAsmName + ".dll")
	_, _ = wApp.Write(appBytes)
	wRes, _ := zw.Create("assets/matrix.txt")
	_, _ = wRes.Write([]byte("matrix-bundle-res"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}

	loadEnv, err := env.svc.LoadDotNetBundle(ctx, actor, siteID, app.DotNetBundleLoadInput{
		Mode:           "memory",
		BundleBytesB64: base64.StdEncoding.EncodeToString(zipBuf.Bytes()),
		Label:          "matrix-bundle",
	})
	if err != nil || loadEnv.Status != "ok" {
		t.Fatalf("LoadDotNetBundle failed: env=%+v err=%v", loadEnv, err)
	}
	loadData, _ := loadEnv.Data.(map[string]any)
	bundleID, _ := loadData["bundle_id"].(string)
	if bundleID == "" {
		t.Fatalf("LoadDotNetBundle missing bundle_id: %+v", loadData)
	}

	listAsm, err := env.svc.InspectDotNetBundle(ctx, actor, siteID, app.DotNetBundleInspectInput{
		Action:   "list_assemblies",
		BundleID: bundleID,
	})
	if err != nil || listAsm.Status != "ok" {
		t.Fatalf("InspectDotNetBundle(list_assemblies) failed: env=%+v err=%v", listAsm, err)
	}

	listTypes, err := env.svc.InspectDotNetBundle(ctx, actor, siteID, app.DotNetBundleInspectInput{
		Action:   "list_types",
		BundleID: bundleID,
		Query:    "Runner",
	})
	if err != nil || listTypes.Status != "ok" {
		t.Fatalf("InspectDotNetBundle(list_types) failed: env=%+v err=%v", listTypes, err)
	}

	invEnv, err := env.svc.InvokeDotNetBundle(ctx, actor, siteID, app.DotNetBundleInvokeInput{
		Action:       "invoke",
		BundleID:     bundleID,
		AssemblyName: appAsmName,
		TypeName:     typeName,
		Method:       "Ping",
		Args:         []string{"ok"},
	})
	if err != nil || invEnv.Status != "ok" {
		t.Fatalf("InvokeDotNetBundle failed: env=%+v err=%v", invEnv, err)
	}
	invData, _ := invEnv.Data.(map[string]any)
	if invData["result"] != "MatrixBnd:ok" {
		t.Fatalf("InvokeDotNetBundle result=%v, want MatrixBnd:ok", invData["result"])
	}

	if expect.expectedPluginVariants[assets.PluginIDDotNetBundle] == "net8-universal" {
		crossInsp, cerr := env.svc.InspectDotNetAssembly(ctx, actor, siteID, app.DotNetAssemblyInspectInput{
			Action:         "inspect",
			PayloadBase64:  base64.StdEncoding.EncodeToString(appBytes),
			ParentKind:     dotnetexec.ParentBundle,
			ParentBundleID: bundleID,
		})
		if cerr != nil || crossInsp.Status != "ok" {
			t.Fatalf("cross-plugin InspectDotNetAssembly(parent.kind=bundle) failed: env=%+v err=%v", crossInsp, cerr)
		}
		crossData, _ := crossInsp.Data.(map[string]any)
		crossAsmID, _ := crossData["asm_id"].(string)

		crossInv, ierr := env.svc.InvokeDotNetAssembly(ctx, actor, siteID, app.DotNetAssemblyInvokeInput{
			Action:         "invoke",
			AsmID:          crossAsmID,
			TypeName:       typeName,
			Method:         "Ping",
			Args:           []string{"cross"},
			ParentKind:     dotnetexec.ParentBundle,
			ParentBundleID: bundleID,
		})
		if ierr != nil || crossInv.Status != "ok" {
			t.Fatalf("cross-plugin InvokeDotNetAssembly failed: env=%+v err=%v", crossInv, ierr)
		}
		crossInvData, _ := crossInv.Data.(map[string]any)
		if crossInvData["result"] != "MatrixBnd:cross" {
			t.Fatalf("cross-plugin InvokeDotNetAssembly result=%v, want MatrixBnd:cross", crossInvData["result"])
		}

		// Bundle unload while leased returns bundle_in_use
		inUseEnv, uerr := env.svc.UnloadDotNetBundle(ctx, actor, siteID, app.DotNetBundleUnloadInput{
			BundleID: bundleID,
		})
		if uerr != nil || inUseEnv.Status != "error" || inUseEnv.ErrorCode != "bundle_in_use" {
			t.Fatalf("expected bundle_in_use while assembly holds lease, got env=%+v err=%v", inUseEnv, uerr)
		}
		_, _ = env.svc.InspectDotNetAssembly(ctx, actor, siteID, app.DotNetAssemblyInspectInput{Action: "unload", AsmID: crossAsmID})
	}

	if unlEnv, uerr := env.svc.UnloadDotNetBundle(ctx, actor, siteID, app.DotNetBundleUnloadInput{
		BundleID: bundleID,
	}); uerr != nil || unlEnv.Status != "ok" {
		t.Fatalf("UnloadDotNetBundle failed: env=%+v err=%v", unlEnv, uerr)
	}
}
