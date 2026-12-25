package integration_test

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

type httpDownloadRuntimeCase struct {
	name        string
	pluginRel   string
	background  bool
	extraPHPArg []string
}

func httpDownloadRuntimeCases() []httpDownloadRuntimeCase {
	return []httpDownloadRuntimeCase{
		{name: "java", pluginRel: "internal/assets/dist/plugins/HttpDownloadPlugin.class", background: true},
		{name: "dotnet8", pluginRel: "internal/assets/dist/plugins/HttpDownloadPlugin_net8.dll", background: true},
		{name: "mono35", pluginRel: "internal/assets/dist/plugins/HttpDownloadPlugin.dll", background: true},
		{name: "node", pluginRel: "internal/assets/dist/plugins/http_download.js", background: true},
		{name: "php", pluginRel: "internal/assets/dist/plugins/http_download.php", background: false},
	}
}

func TestHTTPDownloadPluginMatrix(t *testing.T) {
	for _, runtimeCase := range httpDownloadRuntimeCases() {
		t.Run(runtimeCase.name, func(t *testing.T) {
			root := repoRoot(t)
			session := startHTTPDownloadSession(t, runtimeCase.name, filepath.Join(root, runtimeCase.pluginRel), runtimeCase.extraPHPArg)
			t.Cleanup(session.stop)
			fixture := newHTTPDownloadFixture(t)

			t.Run("streaming_and_checksum", func(t *testing.T) {
				testHTTPDownloadStreamingAndChecksum(t, session, runtimeCase, fixture)
			})
			t.Run("explicit_chunked_slices", func(t *testing.T) {
				testHTTPDownloadExplicitChunkedSlices(t, session, runtimeCase, fixture)
			})
			t.Run("overwrite_and_path_types", func(t *testing.T) {
				testHTTPDownloadOverwriteAndPathTypes(t, session, runtimeCase, fixture)
			})
			t.Run("probe_and_redirects", func(t *testing.T) {
				testHTTPDownloadProbeAndRedirects(t, session, runtimeCase)
			})
			t.Run("response_framing_and_timeout", func(t *testing.T) {
				testHTTPDownloadResponseFramingAndTimeout(t, session, runtimeCase)
			})
			t.Run("proxy_and_tls", func(t *testing.T) {
				testHTTPDownloadProxyAndTLS(t, session, runtimeCase)
			})
			t.Run("resume_and_max_bytes", func(t *testing.T) {
				testHTTPDownloadResumeAndMaxBytes(t, session, runtimeCase)
			})
			t.Run("cancel_and_path_safety", func(t *testing.T) {
				testHTTPDownloadCancelAndPathSafety(t, session, runtimeCase)
			})
			t.Run("close_marks_interrupted", func(t *testing.T) {
				testHTTPDownloadCloseMarksInterrupted(t, session, runtimeCase)
			})
		})
	}
}

func testHTTPDownloadStreamingAndChecksum(
	t *testing.T,
	session *httpDownloadSession,
	runtimeCase httpDownloadRuntimeCase,
	fixture *httpDownloadFixture,
) {
	t.Helper()
	workDir := canonicalTempDir(t)
	expectedSHA := sha256Hex(fixture.payload)
	destPath := filepath.Join(workDir, "payload.bin")
	taskID := "stream-5mib"
	args := map[string]string{
		"action":             "start",
		"task_id":            taskID,
		"url":                fixture.httpSrv.URL + "/payload",
		"dest_path":          destPath,
		"create_parents":     "0",
		"overwrite":          "0",
		"expected_sha256":    expectedSHA,
		"allowed_roots":      workDir,
		"connect_timeout_ms": "5000",
		"read_timeout_ms":    "10000",
	}
	response := downloadToTerminal(t, session, runtimeCase, args)
	requireHTTPDownloadTerminal(t, response, "completed")
	requireHTTPDownloadField(t, response, "bytes_downloaded", strconv.Itoa(len(fixture.payload)))
	requireHTTPDownloadField(t, response, "total_bytes", strconv.Itoa(len(fixture.payload)))
	requireHTTPDownloadField(t, response, "sha256", expectedSHA)
	requireHTTPDownloadField(t, response, "checksum_verified", "1")
	if got := fileSHA256(t, destPath); got != expectedSHA {
		t.Fatalf("downloaded file SHA-256 = %s, want %s", got, expectedSHA)
	}
	if _, err := os.Stat(httpDownloadPartPath(destPath, taskID)); !os.IsNotExist(err) {
		t.Fatalf("completed download left part file: %v", err)
	}

	badDest := filepath.Join(workDir, "checksum-retry.bin")
	badTaskID := "checksum-retry"
	badArgs := map[string]string{
		"action":          "start",
		"task_id":         badTaskID,
		"url":             fixture.httpSrv.URL + "/payload",
		"dest_path":       badDest,
		"overwrite":       "1",
		"expected_sha256": strings.Repeat("0", 64),
		"allowed_roots":   workDir,
	}
	badResponse := downloadToTerminal(t, session, runtimeCase, badArgs)
	requireHTTPDownloadError(t, badResponse, "checksum_mismatch")
	if _, err := os.Stat(badDest); !os.IsNotExist(err) {
		t.Fatalf("checksum failure replaced destination: %v", err)
	}
	if stat, err := os.Stat(httpDownloadPartPath(badDest, badTaskID)); err != nil || stat.Size() != int64(len(fixture.payload)) {
		t.Fatalf("checksum failure did not preserve full part file: stat=%v err=%v", stat, err)
	}

	retryArgs := cloneStringMap(badArgs)
	retryArgs["restart"] = "1"
	retryArgs["resume"] = "0"
	retryArgs["expected_sha256"] = expectedSHA
	retryResponse := downloadToTerminal(t, session, runtimeCase, retryArgs)
	requireHTTPDownloadTerminal(t, retryResponse, "completed")
	requireHTTPDownloadField(t, retryResponse, "checksum_verified", "1")
	if got := fileSHA256(t, badDest); got != expectedSHA {
		t.Fatalf("retried file SHA-256 = %s, want %s", got, expectedSHA)
	}
}

func testHTTPDownloadExplicitChunkedSlices(
	t *testing.T,
	session *httpDownloadSession,
	runtimeCase httpDownloadRuntimeCase,
	fixture *httpDownloadFixture,
) {
	t.Helper()
	workDir := canonicalTempDir(t)
	destPath := filepath.Join(workDir, "sliced.bin")
	taskID := "sliced-5mib"
	args := map[string]string{
		"action":        "start",
		"task_id":       taskID,
		"url":           fixture.httpSrv.URL + "/payload",
		"dest_path":     destPath,
		"overwrite":     "1",
		"slice_bytes":   "1048576",
		"slice_ms":      "30000",
		"allowed_roots": workDir,
	}
	response := session.call(args)
	requireHTTPDownloadOK(t, response, "chunked start")
	nonTerminalSlices := 0
	for response["status"] != "completed" {
		requireHTTPDownloadField(t, response, "slice_completed", "1")
		nonTerminalSlices++
		if nonTerminalSlices > 16 {
			t.Fatalf("chunked download made too many slices: %+v", response)
		}
		next := cloneStringMap(args)
		next["resume"] = "1"
		next["restart"] = "0"
		if response["etag"] != "" {
			next["resume_etag"] = response["etag"]
		}
		if response["last_modified"] != "" {
			next["resume_last_modified"] = response["last_modified"]
		}
		if response["total_bytes"] != "" && response["total_bytes"] != "0" {
			next["expected_total_bytes"] = response["total_bytes"]
		}
		response = session.call(next)
		requireHTTPDownloadOK(t, response, "chunked resume")
	}
	if nonTerminalSlices < 4 {
		t.Fatalf("5 MiB download with 1 MiB slices completed in %d slices, want at least 4", nonTerminalSlices)
	}
	requireHTTPDownloadField(t, response, "bytes_downloaded", strconv.Itoa(len(fixture.payload)))
	if got := fileSHA256(t, destPath); got != sha256Hex(fixture.payload) {
		t.Fatalf("sliced download SHA-256 = %s, want %s", got, sha256Hex(fixture.payload))
	}
	if _, err := os.Stat(httpDownloadPartPath(destPath, taskID)); !os.IsNotExist(err) {
		t.Fatalf("sliced completion left part file: %v", err)
	}
	fixture.mu.Lock()
	requests := append([]httpDownloadRequestRecord(nil), fixture.requests...)
	fixture.mu.Unlock()
	sawRange := false
	sawIfRange := false
	for _, record := range requests {
		if record.Headers.Get("Range") != "" {
			sawRange = true
		}
		if record.Headers.Get("If-Range") == `"v1"` {
			sawIfRange = true
		}
	}
	if !sawRange || !sawIfRange {
		t.Fatalf("chunked resume requests missing Range/If-Range: range=%v if_range=%v", sawRange, sawIfRange)
	}
}

func testHTTPDownloadOverwriteAndPathTypes(
	t *testing.T,
	session *httpDownloadSession,
	runtimeCase httpDownloadRuntimeCase,
	fixture *httpDownloadFixture,
) {
	t.Helper()
	workDir := canonicalTempDir(t)
	existingPath := filepath.Join(workDir, "existing.txt")
	if err := os.WriteFile(existingPath, []byte("sentinel"), 0o600); err != nil {
		t.Fatalf("write existing destination: %v", err)
	}
	args := map[string]string{
		"action":        "start",
		"task_id":       "existing-no-overwrite",
		"url":           fixture.httpSrv.URL + "/echo-headers",
		"dest_path":     existingPath,
		"overwrite":     "0",
		"allowed_roots": workDir,
	}
	response := downloadToTerminal(t, session, runtimeCase, args)
	requireHTTPDownloadError(t, response, "already_exists")
	raw, err := os.ReadFile(existingPath)
	if err != nil || string(raw) != "sentinel" {
		t.Fatalf("existing destination changed after already_exists: content=%q err=%v", raw, err)
	}

	args["task_id"] = "existing-overwrite"
	args["overwrite"] = "1"
	response = downloadToTerminal(t, session, runtimeCase, args)
	requireHTTPDownloadTerminal(t, response, "completed")
	raw, err = os.ReadFile(existingPath)
	if err != nil || !strings.Contains(string(raw), `"request_uri":"/echo-headers"`) {
		t.Fatalf("overwrite did not replace regular file: content=%q err=%v", raw, err)
	}

	dirTarget := filepath.Join(workDir, "directory-target")
	if err := os.Mkdir(dirTarget, 0o755); err != nil {
		t.Fatalf("mkdir directory target: %v", err)
	}
	dirArgs := cloneStringMap(args)
	dirArgs["task_id"] = "directory-target"
	dirArgs["dest_path"] = dirTarget
	dirArgs["overwrite"] = "1"
	requireHTTPDownloadError(t, downloadToTerminal(t, session, runtimeCase, dirArgs), "invalid_path")

	if runtime.GOOS == "windows" {
		return
	}
	linkSource := filepath.Join(workDir, "symlink-source.txt")
	if err := os.WriteFile(linkSource, []byte("source"), 0o600); err != nil {
		t.Fatalf("write symlink target: %v", err)
	}
	symlinkTarget := filepath.Join(workDir, "symlink-target")
	if err := os.Symlink(linkSource, symlinkTarget); err != nil {
		t.Fatalf("create symlink target: %v", err)
	}
	symlinkArgs := cloneStringMap(args)
	symlinkArgs["task_id"] = "symlink-target"
	symlinkArgs["dest_path"] = symlinkTarget
	symlinkArgs["overwrite"] = "1"
	requireHTTPDownloadError(t, downloadToTerminal(t, session, runtimeCase, symlinkArgs), "invalid_path")
}

func downloadToTerminal(
	t *testing.T,
	session *httpDownloadSession,
	runtimeCase httpDownloadRuntimeCase,
	args map[string]string,
) map[string]string {
	t.Helper()
	response := session.call(args)
	if response["ok"] != "1" {
		return response
	}
	if response["status"] == "completed" || response["status"] == "failed" || response["status"] == "canceled" {
		return response
	}
	if runtimeCase.background && !hasChunkArguments(args) && runtimeCase.name != "php" {
		return waitHTTPDownloadBackground(t, session, args)
	}
	for response["status"] != "completed" && response["slice_completed"] == "1" {
		next := cloneStringMap(args)
		next["resume"] = "1"
		next["restart"] = "0"
		if response["etag"] != "" {
			next["resume_etag"] = response["etag"]
		}
		if response["last_modified"] != "" {
			next["resume_last_modified"] = response["last_modified"]
		}
		if response["total_bytes"] != "" && response["total_bytes"] != "0" {
			next["expected_total_bytes"] = response["total_bytes"]
		}
		response = session.call(next)
		if response["ok"] != "1" {
			return response
		}
	}
	return response
}

func waitHTTPDownloadBackground(
	t *testing.T,
	session *httpDownloadSession,
	startArgs map[string]string,
) map[string]string {
	t.Helper()
	statusArgs := map[string]string{
		"action":    "status",
		"task_id":   startArgs["task_id"],
		"dest_path": startArgs["dest_path"],
	}
	if roots := startArgs["allowed_roots"]; roots != "" {
		statusArgs["allowed_roots"] = roots
	}
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		response := session.call(statusArgs)
		if response["ok"] != "1" {
			return response
		}
		switch response["status"] {
		case "completed", "failed", "canceled":
			return response
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%s background task %s did not terminate in 60s", session.name, startArgs["task_id"])
	return nil
}

func hasChunkArguments(args map[string]string) bool {
	return strings.TrimSpace(args["slice_bytes"]) != "" || strings.TrimSpace(args["slice_ms"]) != ""
}

func requireHTTPDownloadOK(t *testing.T, response map[string]string, label string) {
	t.Helper()
	if response["ok"] == "1" {
		return
	}
	t.Fatalf("%s failed: code=%s message=%s response=%v", label, response["error_code"], response["error_message"], response)
}

func requireHTTPDownloadError(t *testing.T, response map[string]string, wantCode string) {
	t.Helper()
	if response["ok"] == "0" || response["status"] == "failed" || response["status"] == "canceled" {
		if response["error_code"] == wantCode {
			return
		}
	}
	t.Fatalf("download error code = %q, want %q; response=%v", response["error_code"], wantCode, response)
}

func requireHTTPDownloadTerminal(t *testing.T, response map[string]string, wantStatus string) {
	t.Helper()
	requireHTTPDownloadOK(t, response, "terminal response")
	if response["status"] != wantStatus {
		t.Fatalf("download status = %q, want %q; response=%v", response["status"], wantStatus, response)
	}
}

func requireHTTPDownloadField(t *testing.T, response map[string]string, key, want string) {
	t.Helper()
	if response[key] != want {
		t.Fatalf("download field %s = %q, want %q; response=%v", key, response[key], want, response)
	}
}

func cloneStringMap(source map[string]string) map[string]string {
	out := make(map[string]string, len(source))
	maps.Copy(out, source)
	return out
}

func canonicalTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatalf("resolve temp dir %s: %v", dir, err)
	}
	return realDir
}

func httpDownloadPartPath(destPath, taskID string) string {
	return filepath.Join(filepath.Dir(destPath), ".httpdl-"+taskID+".part")
}

func fileSHA256(t *testing.T, path string) string {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		t.Fatalf("hash %s: %v", path, err)
	}
	return hex.EncodeToString(hash.Sum(nil))
}
