package integration_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/testcontainers/testcontainers-go"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/cmdexec"
	"noone/internal/comm/handshake"
	"noone/internal/dbmanager"
	"noone/internal/dotnetcontainer"
	"noone/internal/fsmanager"
	"noone/internal/httprepeater"
	"noone/internal/portscan"
	"noone/internal/procnet"
)

var cachedDockerDaemonHost = sync.OnceValues(func() (string, error) {
	return resolveDockerDaemonHost(context.Background())
})

func withLoopbackPortBindings(ports ...string) testcontainers.ContainerCustomizer {
	daemonHost, err := cachedDockerDaemonHost()
	if err != nil || !isLoopbackDockerHost(daemonHost) || len(ports) == 0 {
		return testcontainers.CustomizeRequestOption(func(*testcontainers.GenericContainerRequest) error {
			return nil
		})
	}
	return testcontainers.WithHostConfigModifier(func(hc *container.HostConfig) {
		if hc.PortBindings == nil {
			hc.PortBindings = network.PortMap{}
		}
		loopback := netip.MustParseAddr("127.0.0.1")
		for _, portSpec := range ports {
			hc.PortBindings[network.MustParsePort(portSpec)] = []network.PortBinding{{HostIP: loopback}}
		}
	})
}

func containerHTTPBaseURL(t *testing.T, ctx context.Context, ctr *testcontainers.DockerContainer, portSpec string) string {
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
	return "http://" + net.JoinHostPort(host, mappedPort.Port())
}

func matrixTargetTimeout(base, perUnit time.Duration, count int) time.Duration {
	if count <= 1 {
		return base
	}
	return base + time.Duration(count-1)*perUnit
}

func isTransientDockerLayerError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "failed to extract layer") ||
		strings.Contains(msg, "failed to get reader from content store") ||
		strings.Contains(msg, "container create: error response from daemon: no such image:")
}

func isTransientContainerStartError(err error) bool {
	if err == nil {
		return false
	}
	if isTransientDockerLayerError(err) {
		return true
	}
	msg := strings.ToLower(err.Error())
	for _, direct := range []string{
		"failed to fetch oauth token",
		"failed to authorize",
		"tls handshake timeout",
		"net/http: request canceled while waiting for connection",
	} {
		if strings.Contains(msg, direct) {
			return true
		}
	}
	isPullContext := strings.Contains(msg, "pull") ||
		strings.Contains(msg, "resolve reference") ||
		strings.Contains(msg, "reaper: new reaper") ||
		strings.Contains(msg, "auth.docker.io") ||
		strings.Contains(msg, "registry-1.docker.io") ||
		strings.Contains(msg, "ghcr.io")
	if !isPullContext {
		return false
	}
	for _, netErr := range []string{
		"connection reset by peer",
		"unexpected eof",
		"eof",
		"i/o timeout",
		"temporary failure in name resolution",
		"502 bad gateway",
		"503 service unavailable",
		"504 gateway timeout",
		"429 too many requests",
		"toomanyrequests",
	} {
		if strings.Contains(msg, netErr) {
			return true
		}
	}
	return false
}

func resetContainerRequestReaders() testcontainers.ContainerCustomizer {
	return testcontainers.CustomizeRequestOption(func(req *testcontainers.GenericContainerRequest) error {
		for i := range req.Files {
			if seeker, ok := req.Files[i].Reader.(io.Seeker); ok {
				if _, err := seeker.Seek(0, io.SeekStart); err != nil {
					return err
				}
			}
		}
		if seeker, ok := req.ContextArchive.(io.Seeker); ok {
			if _, err := seeker.Seek(0, io.SeekStart); err != nil {
				return err
			}
		}
		return nil
	})
}

func runContainerWithRetry(
	ctx context.Context,
	image string,
	opts ...testcontainers.ContainerCustomizer,
) (*testcontainers.DockerContainer, error) {
	const maxAttempts = 3
	var (
		ctr   *testcontainers.DockerContainer
		err   error
		force bool
	)
	for attempt := range maxAttempts {
		runOpts := make([]testcontainers.ContainerCustomizer, 0, len(opts)+2)
		runOpts = append(runOpts, opts...)
		if attempt > 0 {
			runOpts = append(runOpts, resetContainerRequestReaders())
			if force {
				runOpts = append(runOpts, testcontainers.WithAlwaysPull())
			}
		}
		ctr, err = testcontainers.Run(ctx, image, runOpts...)
		if err == nil {
			return ctr, nil
		}
		if attempt+1 >= maxAttempts || ctx.Err() != nil || !isTransientContainerStartError(err) {
			return ctr, err
		}
		force = isTransientDockerLayerError(err)
		if ctr != nil {
			_ = testcontainers.TerminateContainer(ctr)
			ctr = nil
		}
		backoff := time.Duration(attempt+1) * 2 * time.Second
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, err
		case <-timer.C:
		}
	}
	return ctr, err
}

func pullImageWithRetry(
	ctx context.Context,
	provider *testcontainers.DockerProvider,
	image string,
	opts ...testcontainers.PullImageOption,
) error {
	const maxAttempts = 3
	var err error
	for attempt := range maxAttempts {
		err = provider.PullImageWithOpts(ctx, image, opts...)
		if err == nil {
			return nil
		}
		if attempt+1 >= maxAttempts || ctx.Err() != nil || !isTransientContainerStartError(err) {
			return err
		}
		backoff := time.Duration(attempt+1) * 2 * time.Second
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return err
		case <-timer.C:
		}
	}
	return err
}

func isFSErrorCode(err error, wantCode string) bool {
	fe, ok := errors.AsType[*fsmanager.Error](err)
	return ok && fe.Code == wantCode
}

func assertFullPluginVariantsCoverRuntime(
	t *testing.T,
	runtime string,
	suiteLabel string,
	targetVersion string,
	variants map[string]string,
) {
	t.Helper()
	supported := make(map[string]map[string]bool)
	supportedOnLinux := make(map[string]bool)
	for _, spec := range assets.AllPluginVariants() {
		if spec.Runtime != runtime {
			continue
		}
		if dotnetcontainer.IsInternalPluginID(spec.PluginID) {
			continue
		}
		if supported[spec.PluginID] == nil {
			supported[spec.PluginID] = make(map[string]bool)
		}
		supported[spec.PluginID][spec.VariantID] = true
		if len(spec.OSFamilies) == 0 {
			supportedOnLinux[spec.PluginID] = true
			continue
		}
		for _, family := range spec.OSFamilies {
			if family == assets.OSLinux || family == assets.OSUnix {
				supportedOnLinux[spec.PluginID] = true
				break
			}
		}
	}
	for pluginID := range supported {
		if !supportedOnLinux[pluginID] {
			delete(supported, pluginID)
		}
	}
	if len(variants) != len(supported) {
		t.Fatalf("%s %s expected %d builtin plugin variant assertions for runtime %q, got %d: %v",
			suiteLabel, targetVersion, len(supported), runtime, len(variants), variants)
	}
	for pluginID, validVariants := range supported {
		gotVariant, ok := variants[pluginID]
		if !ok {
			t.Fatalf("%s %s missing builtin plugin %q in expectedPluginVariants: %v",
				suiteLabel, targetVersion, pluginID, variants)
		}
		if !validVariants[gotVariant] {
			t.Fatalf("%s %s plugin %q variant = %q is not registered for runtime %q",
				suiteLabel, targetVersion, pluginID, gotVariant, runtime)
		}
	}
}

func assertMatrixPluginDispatch(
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

type matrixFSManagerOptions struct {
	Prefix               string
	DirectPayloadB64     string
	CacheDirect          bool
	TestWebSocketStreams bool
}

func assertMatrixFSManagerAllActions(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	opts matrixFSManagerOptions,
) {
	t.Helper()
	safePrefix := strings.NewReplacer(".", "-", "/", "-", ":", "-").Replace(opts.Prefix)
	workDir := fmt.Sprintf("/tmp/noone-%s-%d", safePrefix, time.Now().UnixNano())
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

	uploadData := bytes.Repeat([]byte("NOONE-CHUNK-DATA-0123456789ABCDEF"), 320)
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

	execDirectFS := func(args map[string]string) (*app.ExecSitePluginResponse, error) {
		return env.svc.ExecSitePlugin(ctx, actor, siteID, app.ExecSitePluginInput{
			PluginID:      fsmanager.PluginID,
			PluginVer:     fsmanager.PluginVer,
			PayloadBase64: opts.DirectPayloadB64,
			Cache:         opts.CacheDirect,
			Args:          args,
		})
	}

	abortedPath := workDir + "/aborted-upload.bin"
	uploadID := fmt.Sprintf("abort%d", time.Now().UnixNano()%1000000)
	stageResp, err := execDirectFS(map[string]string{
		"action":        "upload",
		"upload_id":     uploadID,
		"path":          abortedPath,
		"offset":        "0",
		"chunk":         "partial-chunk-before-abort",
		"final":         "0",
		"allowed_roots": workDir,
	})
	if err != nil || stageResp.Result["ok"] != "1" {
		t.Fatalf("fs.manager upload stage before abort failed: resp=%+v err=%v", stageResp, err)
	}
	abortResp, err := execDirectFS(map[string]string{
		"action":        "upload",
		"upload_id":     uploadID,
		"abort":         "1",
		"allowed_roots": workDir,
	})
	if err != nil || abortResp.Result["ok"] != "1" || abortResp.Result["aborted"] != "1" {
		t.Fatalf("fs.manager upload abort failed: resp=%+v err=%v", abortResp, err)
	}
	if exists, err := env.svc.FilePathExistsWithRoots(ctx, siteID, abortedPath, roots); err != nil || exists {
		t.Fatalf("aborted upload target should not exist: exists=%v err=%v", exists, err)
	}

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

	if opts.TestWebSocketStreams {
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
		streamPayload := bytes.Repeat([]byte("NOONE-STREAM-TRANSFER-PAYLOAD-9876543210"), 10240)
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
	}

	for _, tc := range []struct {
		algo string
		want string
	}{
		{algo: "sha256", want: wantSHA},
		{algo: "md5", want: wantMD5},
	} {
		hResp, err := execDirectFS(map[string]string{
			"action":        "hash",
			"path":          uploadSHAPath,
			"algo":          tc.algo,
			"allowed_roots": workDir,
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

	badActionResp, err := execDirectFS(map[string]string{
		"action": "unknown_action_probe",
	})
	if err != nil || badActionResp.Result["ok"] != "0" || badActionResp.Result["error_code"] != "invalid_argument" {
		t.Fatalf("fs.manager unknown action expected invalid_argument, got resp=%+v err=%v", badActionResp, err)
	}
}

type matrixCmdExecOptions struct {
	WantBackend                string
	HasBash                    bool
	RequireNonEmptyBashVersion bool
	ExpectBashExecFailed       bool
}

func assertMatrixCmdExecAllActions(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	opts matrixCmdExecOptions,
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
	if res.ExitCode != 0 || res.TimedOut || res.Backend != opts.WantBackend || res.Cwd != "/tmp" {
		t.Fatalf("ExecCommand(sh) unexpected metadata: %+v (want backend %q)", res, opts.WantBackend)
	}
	if !strings.Contains(res.Stdout, "NOONE_STDOUT_OK") || !strings.Contains(res.Stderr, "NOONE_STDERR_OK") {
		t.Fatalf("ExecCommand(sh) stdout=%q stderr=%q", res.Stdout, res.Stderr)
	}

	if opts.HasBash {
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
		if opts.RequireNonEmptyBashVersion && strings.TrimSpace(bashRes.Stdout) == "NOONE_BASH_" {
			t.Fatalf("ExecCommand(bash) expected non-empty BASH_VERSION, got %q", bashRes.Stdout)
		}
	} else if opts.ExpectBashExecFailed {
		_, err := env.svc.ExecCommand(ctx, actor, siteID, cmdexec.ExecRequest{
			Cmd:   "echo NOONE_ALPINE_NO_BASH",
			Cwd:   "/tmp",
			Shell: "bash",
		})
		if cmdErr, ok := errors.AsType[*cmdexec.Error](err); !ok || cmdErr.Code != "exec_failed" {
			t.Fatalf("ExecCommand(bash without bash) got %v, want exec_failed", err)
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

	cdAbs, err := env.svc.ExecCommand(ctx, actor, siteID, cmdexec.ExecRequest{Cmd: "cd /tmp"})
	if err != nil {
		t.Fatalf("ExecCommand(cd /tmp): %v", err)
	}
	if cdAbs.ExitCode != 0 || cdAbs.Backend != "builtin-cd" || cdAbs.Cwd != "/tmp" {
		t.Fatalf("ExecCommand(cd /tmp) unexpected result: %+v", cdAbs)
	}
	cdRel, err := env.svc.ExecCommand(ctx, actor, siteID, cmdexec.ExecRequest{Cmd: "cd ..", Cwd: "/tmp"})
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
	if cmdErr, ok := errors.AsType[*cmdexec.Error](err); !ok || cmdErr.Code != "invalid_cwd" {
		t.Fatalf("ExecCommand(invalid_cwd) got %v, want invalid_cwd", err)
	}
}

type matrixPortScanOptions struct {
	OpenPort            int
	WantBackend         string
	CheckNonRiskCatalog bool
	TestWebSocketMux    bool
}

func assertMatrixPortScanAllActions(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	opts matrixPortScanOptions,
) {
	t.Helper()
	openPort := opts.OpenPort
	if openPort <= 0 {
		openPort = 80
	}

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
	if scanRes.Backend != opts.WantBackend {
		t.Fatalf("ScanPorts backend = %q, want %q", scanRes.Backend, opts.WantBackend)
	}
	if scanRes.Summary.TotalRequested != 4 || scanRes.Summary.CheckedCount != 4 {
		t.Fatalf("ScanPorts summary counts unexpected: %+v", scanRes.Summary)
	}
	if !slices.Contains(scanRes.OpenPorts, openPort) {
		t.Fatalf("ScanPorts did not detect open port %d: open=%v", openPort, scanRes.OpenPorts)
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
			if f.Port == openPort && f.CommonRisk && f.Service != "" && (!opts.CheckNonRiskCatalog || f.Service == riskSpec.Service) {
				foundRisk = true
			}
		}
		if !foundRisk {
			t.Fatalf("ScanPorts findings missing risk catalog entry for %d: %+v", openPort, scanRes.Findings)
		}
	} else if opts.CheckNonRiskCatalog {
		for _, f := range scanRes.Findings {
			if f.Port == openPort && f.CommonRisk {
				t.Fatalf("ScanPorts unexpectedly marked non-catalog port %d as common risk: %+v", openPort, f)
			}
		}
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
	if opts.CheckNonRiskCatalog {
		for _, port := range riskRes.OpenPorts {
			if _, ok := portscan.LookupRiskPort(port); !ok {
				t.Fatalf("ScanPorts(common risk ports) reported non-catalog port %d: open=%v", port, riskRes.OpenPorts)
			}
		}
	}
	if isRiskPort && !slices.Contains(riskRes.OpenPorts, openPort) {
		t.Fatalf("ScanPorts(common risk ports) missing %d: open=%v", openPort, riskRes.OpenPorts)
	}

	if opts.TestWebSocketMux {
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
}

type matrixProcNetOptions struct {
	OpenPort              int
	MatchesProcess        func(name, command string) bool
	ProcessDesc           string
	RequirePIDCorrelation bool
}

func assertMatrixProcNetAllModes(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	opts matrixProcNetOptions,
) {
	t.Helper()
	openPort := opts.OpenPort
	if openPort <= 0 {
		openPort = 80
	}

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
	if opts.MatchesProcess != nil {
		matched := false
		for _, p := range allRes.Processes {
			if opts.MatchesProcess(p.Name, p.Command) {
				matched = true
				break
			}
		}
		if !matched {
			t.Fatalf("CollectProcNet(all) did not list expected process (%s): %+v", opts.ProcessDesc, allRes.Processes)
		}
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
	if opts.RequirePIDCorrelation && (allRes.Summary.CorrelatedPIDCount == 0 || !hasCorrelated) {
		t.Fatalf("CollectProcNet(all) did not correlate listening port %d to a PID: summary=%+v ports=%+v", openPort, allRes.Summary, allRes.Ports)
	}

	procRes, err := env.svc.CollectProcNet(ctx, actor, siteID, procnet.SnapshotRequest{Mode: procnet.ModeProc})
	if err != nil {
		t.Fatalf("CollectProcNet(proc): %v", err)
	}
	if procRes.Mode != procnet.ModeProc || procRes.Summary.ProcessCount == 0 || len(procRes.Ports) != 0 {
		t.Fatalf("CollectProcNet(proc) unexpected result: mode=%q procs=%d ports=%d", procRes.Mode, procRes.Summary.ProcessCount, len(procRes.Ports))
	}

	netRes, err := env.svc.CollectProcNet(ctx, actor, siteID, procnet.SnapshotRequest{Mode: procnet.ModeNet})
	if err != nil {
		t.Fatalf("CollectProcNet(net): %v", err)
	}
	if netRes.Mode != procnet.ModeNet || len(netRes.Processes) != 0 || netRes.Summary.PortCount == 0 || netRes.Summary.ListeningCount == 0 {
		t.Fatalf("CollectProcNet(net) unexpected result: mode=%q procs=%d ports=%d listening=%d", netRes.Mode, len(netRes.Processes), netRes.Summary.PortCount, netRes.Summary.ListeningCount)
	}
}

type matrixHTTPRepeaterOptions struct {
	TargetURL             string
	WantBackends          []string
	Auth                  httprepeater.AuthConfig
	ProbeHeaderValue      string
	IncludeDisabledHeader bool
	ExpectBodySubstr      string
	ExpectRawReqSubstrs   []string
	ExpectQueryInBody     bool
	CheckPOSTJSON         bool
	POSTJSONPayload       string
	ExpectPOSTSubstrs     []string
	ExpectPOSTRawSubstr   string
	CheckPUTURLEncoded    bool
	ExpectPUTMethodEcho   bool
	CheckFormData         bool
	FormDataFileContent   string
	ExpectFormBodySubstr  string
	AltURL                string
	ExpectAltStatus       int
	ExpectAltBodySubstr   string
	TestWebSocketMux      bool
}

func assertMatrixHTTPRepeaterCommon(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	opts matrixHTTPRepeaterOptions,
) {
	t.Helper()
	headers := []httprepeater.KeyValue{
		{Key: "X-NoOne-Probe", Value: opts.ProbeHeaderValue, Enabled: true},
	}
	if opts.IncludeDisabledHeader {
		headers = append(headers, httprepeater.KeyValue{Key: "X-Disabled", Value: "skip", Enabled: false})
	}
	getRes, err := env.svc.SendHTTPRequest(ctx, actor, siteID, httprepeater.SendRequest{
		Method: "GET",
		URL:    opts.TargetURL,
		QueryParams: []httprepeater.KeyValue{
			{Key: "active", Value: "yes", Enabled: true},
			{Key: "ignored", Value: "no", Enabled: false},
		},
		Headers:      headers,
		Auth:         opts.Auth,
		TimeoutMS:    5000,
		InsecureTLS:  new(false),
		MaxBodyBytes: httprepeater.DefaultMaxBodyBytes,
	})
	if err != nil {
		t.Fatalf("SendHTTPRequest(GET %s): %v", opts.TargetURL, err)
	}
	if getRes.StatusCode != http.StatusOK || !slices.Contains(opts.WantBackends, getRes.Backend) || len(getRes.Headers) == 0 {
		t.Fatalf("SendHTTPRequest(GET) status=%d backend=%q headers=%d, want 200/%v", getRes.StatusCode, getRes.Backend, len(getRes.Headers), opts.WantBackends)
	}
	if opts.ExpectBodySubstr != "" && !strings.Contains(getRes.BodyText, opts.ExpectBodySubstr) {
		t.Fatalf("SendHTTPRequest(GET) body missing %q: %q", opts.ExpectBodySubstr, getRes.BodyText)
	}
	if opts.ExpectQueryInBody {
		if !strings.Contains(getRes.BodyText, "active=yes") || strings.Contains(getRes.BodyText, "ignored=no") {
			t.Fatalf("SendHTTPRequest(GET) query echo mismatch: %q", getRes.BodyText)
		}
	} else if !strings.Contains(getRes.RawRequest, "active=yes") || strings.Contains(getRes.RawRequest, "ignored=no") {
		t.Fatalf("SendHTTPRequest(GET) raw request query mismatch:\n%s", getRes.RawRequest)
	}
	for _, wantSub := range opts.ExpectRawReqSubstrs {
		if !strings.Contains(getRes.RawRequest, wantSub) {
			t.Fatalf("SendHTTPRequest(GET) raw request missing %q:\n%s", wantSub, getRes.RawRequest)
		}
	}
	if !strings.Contains(getRes.RawResponse, "HTTP/1.") {
		t.Fatalf("SendHTTPRequest(GET) raw response missing HTTP/1.:\n%s", getRes.RawResponse)
	}

	if opts.CheckPOSTJSON {
		postJSON, err := env.svc.SendHTTPRequest(ctx, actor, siteID, httprepeater.SendRequest{
			Method:       "POST",
			URL:          opts.TargetURL,
			BodyType:     "json",
			BodyText:     opts.POSTJSONPayload,
			TimeoutMS:    5000,
			InsecureTLS:  new(false),
			MaxBodyBytes: httprepeater.DefaultMaxBodyBytes,
		})
		if err != nil {
			t.Fatalf("SendHTTPRequest(POST json): %v", err)
		}
		if postJSON.StatusCode != http.StatusOK {
			t.Fatalf("SendHTTPRequest(POST json) status=%d body=%q", postJSON.StatusCode, postJSON.BodyText)
		}
		for _, wantSub := range opts.ExpectPOSTSubstrs {
			if !strings.Contains(postJSON.BodyText, wantSub) {
				t.Fatalf("SendHTTPRequest(POST json) body missing %q: %q", wantSub, postJSON.BodyText)
			}
		}
		if opts.ExpectPOSTRawSubstr != "" && !strings.Contains(postJSON.RawRequest, opts.ExpectPOSTRawSubstr) {
			t.Fatalf("SendHTTPRequest(POST json) raw request missing %q", opts.ExpectPOSTRawSubstr)
		}
	}

	if opts.CheckPUTURLEncoded {
		putForm, err := env.svc.SendHTTPRequest(ctx, actor, siteID, httprepeater.SendRequest{
			Method:   "PUT",
			URL:      opts.TargetURL,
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
		if putForm.StatusCode != http.StatusOK || (opts.ExpectPUTMethodEcho && !strings.Contains(putForm.BodyText, `"method":"PUT"`)) {
			t.Fatalf("SendHTTPRequest(PUT urlencoded) unexpected response: status=%d body=%q", putForm.StatusCode, putForm.BodyText)
		}
	}

	if opts.CheckFormData {
		postForm, err := env.svc.SendHTTPRequest(ctx, actor, siteID, httprepeater.SendRequest{
			Method:   "POST",
			URL:      opts.TargetURL,
			BodyType: "form_data",
			FormData: []httprepeater.FormDataItem{
				{Key: "field", Type: "text", Value: "ok", Enabled: true},
				{Key: "upload", Type: "file", FileName: "probe.txt", ContentType: "text/plain", ContentBase64: base64.StdEncoding.EncodeToString([]byte(opts.FormDataFileContent)), Enabled: true},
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
		if opts.ExpectFormBodySubstr != "" && !strings.Contains(postForm.BodyText, opts.ExpectFormBodySubstr) {
			t.Fatalf("SendHTTPRequest(POST form_data) body missing %q: %q", opts.ExpectFormBodySubstr, postForm.BodyText)
		}
	}

	headRes, err := env.svc.SendHTTPRequest(ctx, actor, siteID, httprepeater.SendRequest{
		Method:       "HEAD",
		URL:          opts.TargetURL,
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

	if opts.AltURL != "" {
		altRes, err := env.svc.SendHTTPRequest(ctx, actor, siteID, httprepeater.SendRequest{
			Method:       "GET",
			URL:          opts.AltURL,
			TimeoutMS:    5000,
			InsecureTLS:  new(false),
			MaxBodyBytes: httprepeater.DefaultMaxBodyBytes,
		})
		if err != nil {
			t.Fatalf("SendHTTPRequest(alt %s): %v", opts.AltURL, err)
		}
		if altRes.StatusCode != opts.ExpectAltStatus {
			t.Fatalf("SendHTTPRequest(alt %s) status=%d, want %d", opts.AltURL, altRes.StatusCode, opts.ExpectAltStatus)
		}
		if opts.ExpectAltBodySubstr != "" && !strings.Contains(altRes.BodyText, opts.ExpectAltBodySubstr) {
			t.Fatalf("SendHTTPRequest(alt %s) body missing %q: %q", opts.AltURL, opts.ExpectAltBodySubstr, altRes.BodyText)
		}
	}

	if opts.TestWebSocketMux {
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
			URL:          opts.TargetURL,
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
	}

	_, err = env.svc.SendHTTPRequest(ctx, actor, siteID, httprepeater.SendRequest{
		Method:       "GET",
		URL:          "http://127.0.0.1:1/",
		TimeoutMS:    2000,
		InsecureTLS:  new(false),
		MaxBodyBytes: httprepeater.DefaultMaxBodyBytes,
	})
	if repErr, ok := errors.AsType[*httprepeater.Error](err); !ok || repErr.Code == "" {
		t.Fatalf("SendHTTPRequest(closed port) got %v, want *httprepeater.Error", err)
	}
}

func assertMatrixDBManager(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	engine string,
	wantLang string,
) {
	t.Helper()
	helloResp, err := env.svc.ExecBuiltinPlugin(ctx, actor, siteID, assets.PluginIDDBManager, map[string]string{"a": "hello"}, 15000)
	if err != nil || helloResp == nil || helloResp.Result["ok"] != "1" {
		t.Fatalf("db.manager hello failed: resp=%+v err=%v", helloResp, err)
	}
	insp, err := env.svc.InspectDatabaseDrivers(ctx, actor, siteID, engine, nil)
	if err != nil || insp == nil || insp.Runtime.Language != wantLang {
		t.Fatalf("InspectDatabaseDrivers(%s) failed: insp=%+v err=%v", wantLang, insp, err)
	}
	badResp, err := env.svc.ExecBuiltinPlugin(ctx, actor, siteID, assets.PluginIDDBManager, map[string]string{"a": ""}, 15000)
	if err != nil || badResp == nil || badResp.Result["ok"] != "0" || badResp.Result["error_code"] != "invalid_argument" {
		t.Fatalf("db.manager empty action expected invalid_argument, got resp=%+v err=%v", badResp, err)
	}
}

func assertMatrixDBInspector(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	wantLang string,
) {
	t.Helper()
	res, err := env.svc.InspectSiteDatabases(ctx, actor, siteID, dbmanager.SiteInspectionRequest{})
	if err != nil || res == nil || res.Runtime == nil || res.Runtime.Language != wantLang {
		t.Fatalf("InspectSiteDatabases(%s) failed: res=%+v err=%v", wantLang, res, err)
	}
}

func assertMatrixArchivePack(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	label string,
) {
	t.Helper()
	safeLabel := strings.NewReplacer(".", "-", "/", "-", ":", "-").Replace(label)
	workDir := fmt.Sprintf("/tmp/noone-%s-archive-%d", safeLabel, time.Now().UnixNano())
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

	if _, err := env.svc.FileMkdir(ctx, actor, siteID, fsmanager.MkdirRequest{
		Path:          workDir + "/dir/sub",
		CreateParents: true,
		AllowedRoots:  roots,
	}); err != nil {
		t.Fatalf("archive FileMkdir: %v", err)
	}
	for p, content := range map[string]string{
		workDir + "/dir/a.txt":     "alpha-" + safeLabel,
		workDir + "/dir/sub/b.txt": "beta-" + safeLabel,
		workDir + "/single.txt":    "single-" + safeLabel,
	} {
		if _, err := env.svc.FileWrite(ctx, actor, siteID, fsmanager.WriteRequest{
			Path:          p,
			Content:       []byte(content),
			CreateParents: true,
			Overwrite:     true,
			AllowedRoots:  roots,
		}); err != nil {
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
	readResp, err := env.svc.FileRead(ctx, actor, siteID, fsmanager.ReadRequest{
		Path:         output,
		Mode:         "bytes",
		Offset:       0,
		Limit:        1 << 20,
		AllowedRoots: roots,
	})
	if err != nil {
		t.Fatalf("archive FileRead: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(readResp.Content), int64(len(readResp.Content)))
	if err != nil {
		t.Fatalf("archive result is not a valid zip: %v", err)
	}
	names := make(map[string]bool, len(zr.File))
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

type matrixRemotePluginCacheOptions struct {
	ExpectCacheMode     string
	ExpectedLoadedIDs   []string
	AllowedEvictedIDs   []string
	ExpectedUnloadedIDs []string
	ExpectedVariants    map[string]string
	OpenPort            int
}

func assertMatrixRemotePluginCache(
	t *testing.T,
	ctx context.Context,
	env *testEnv,
	actor app.Actor,
	siteID string,
	opts matrixRemotePluginCacheOptions,
) {
	t.Helper()
	openPort := opts.OpenPort
	if openPort <= 0 {
		openPort = 80
	}

	listResp, err := env.svc.ListSitePlugins(ctx, actor, siteID)
	if err != nil {
		t.Fatalf("ListSitePlugins(after suite): %v", err)
	}
	if opts.ExpectCacheMode != "" && listResp.CacheMode != opts.ExpectCacheMode {
		t.Fatalf("ListSitePlugins cache_mode = %q, want %q", listResp.CacheMode, opts.ExpectCacheMode)
	}

	if opts.ExpectCacheMode == "none" {
		if listResp.CacheCount != 0 {
			t.Fatalf("ephemeral runtime expected cache_count=0, got %d", listResp.CacheCount)
		}
		unloadResp, err := env.svc.UnloadSitePlugin(ctx, actor, siteID, assets.PluginIDPortScan)
		if err != nil || unloadResp.Unloaded != 0 {
			t.Fatalf("UnloadSitePlugin on ephemeral runtime: resp=%+v err=%v", unloadResp, err)
		}
		if _, err := env.svc.LoadSitePlugin(ctx, actor, siteID, app.LoadSitePluginInput{
			BuiltinID: assets.PluginIDPortScan,
		}); err == nil || !strings.Contains(strings.ToLower(err.Error()), "cache_unsupported") {
			t.Fatalf("LoadSitePlugin on ephemeral runtime expected cache_unsupported, got %v", err)
		}
		res, err := env.svc.ScanPorts(ctx, actor, siteID, portscan.ScanRequest{
			IP:    "127.0.0.1",
			Ports: []int{openPort},
		})
		if err != nil || !slices.Contains(res.OpenPorts, openPort) {
			t.Fatalf("ephemeral ScanPorts re-exec failed: res=%+v err=%v", res, err)
		}
		return
	}

	loadedByID := make(map[string]bool, len(listResp.Builtins))
	for _, b := range listResp.Builtins {
		loadedByID[b.PluginID] = b.Loaded
	}
	for _, id := range opts.ExpectedLoadedIDs {
		if !loadedByID[id] {
			t.Fatalf("expected plugin %q to be loaded in remote cache after suite: %+v", id, listResp.Builtins)
		}
	}
	reloadedIDs := make([]string, 0, len(opts.AllowedEvictedIDs))
	for _, id := range opts.AllowedEvictedIDs {
		if loadedByID[id] {
			continue
		}
		if _, err := env.svc.LoadSitePlugin(ctx, actor, siteID, app.LoadSitePluginInput{
			BuiltinID: id,
		}); err != nil {
			t.Fatalf("reload evicted %s: %v", id, err)
		}
		reloadedIDs = append(reloadedIDs, id)
	}
	currentLoadedByID := loadedByID
	if len(reloadedIDs) > 0 {
		reloadedList, err := env.svc.ListSitePlugins(ctx, actor, siteID)
		if err != nil {
			t.Fatalf("ListSitePlugins(after reloading evicted plugins): %v", err)
		}
		reloadedByID := make(map[string]bool, len(reloadedList.Builtins))
		for _, b := range reloadedList.Builtins {
			reloadedByID[b.PluginID] = b.Loaded
		}
		for _, id := range reloadedIDs {
			if !reloadedByID[id] {
				t.Fatalf("expected plugin %q to be loaded after reload: %+v", id, reloadedList.Builtins)
			}
		}
		currentLoadedByID = reloadedByID
	}
	for _, id := range opts.ExpectedUnloadedIDs {
		if loadedByID[id] {
			t.Fatalf("expected inline probe plugin %q to occupy 0 cache slots after suite unload", id)
		}
	}

	if !currentLoadedByID[assets.PluginIDPortScan] {
		if _, err := env.svc.LoadSitePlugin(ctx, actor, siteID, app.LoadSitePluginInput{
			BuiltinID: assets.PluginIDPortScan,
		}); err != nil {
			t.Fatalf("ensure %s loaded before unload lifecycle check: %v", assets.PluginIDPortScan, err)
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
	assertMatrixPluginDispatch(t, ctx, env, actor, siteID, opts.ExpectedVariants)
	res, err := env.svc.ScanPorts(ctx, actor, siteID, portscan.ScanRequest{
		IP:    "127.0.0.1",
		Ports: []int{openPort},
	})
	if err != nil || !slices.Contains(res.OpenPorts, openPort) {
		t.Fatalf("ScanPorts after unload+reload failed: res=%+v err=%v", res, err)
	}
}
