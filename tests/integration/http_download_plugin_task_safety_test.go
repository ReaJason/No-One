package integration_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func testHTTPDownloadCancelAndPathSafety(
	t *testing.T,
	session *httpDownloadSession,
	runtimeCase httpDownloadRuntimeCase,
) {
	t.Helper()
	workDir := canonicalTempDir(t)
	fixture := newHTTPDownloadFixture(t)

	chunkedDest := filepath.Join(workDir, "cancel-chunked.bin")
	chunkedPart := httpDownloadPartPath(chunkedDest, "cancel-chunked")
	if err := os.WriteFile(chunkedPart, []byte("partial"), 0o600); err != nil {
		t.Fatalf("write chunked cancel part: %v", err)
	}
	chunkedCanceled := session.call(map[string]string{
		"action":        "cancel",
		"task_id":       "cancel-chunked",
		"dest_path":     chunkedDest,
		"allowed_roots": workDir,
		"slice_bytes":   "4194304",
	})
	requireHTTPDownloadTerminal(t, chunkedCanceled, "canceled")
	waitHTTPDownloadPathAbsent(t, chunkedPart, 2*time.Second)

	if runtimeCase.background {
		activeDest := filepath.Join(workDir, "cancel-active.bin")
		activePart := httpDownloadPartPath(activeDest, "cancel-active")
		started := session.call(map[string]string{
			"action":          "start",
			"task_id":         "cancel-active",
			"url":             fixture.httpSrv.URL + "/stall",
			"dest_path":       activeDest,
			"overwrite":       "1",
			"read_timeout_ms": "30000",
			"allowed_roots":   workDir,
		})
		requireHTTPDownloadOK(t, started, "start active download for cancel")
		waitHTTPDownloadPartExists(t, activePart, 5*time.Second)
		cancelResponse := session.call(map[string]string{
			"action":        "cancel",
			"task_id":       "cancel-active",
			"dest_path":     activeDest,
			"allowed_roots": workDir,
		})
		requireHTTPDownloadOK(t, cancelResponse, "cancel active download")
		terminal := waitHTTPDownloadBackground(t, session, map[string]string{
			"task_id":       "cancel-active",
			"dest_path":     activeDest,
			"allowed_roots": workDir,
		})
		requireHTTPDownloadTerminal(t, terminal, "canceled")
		waitHTTPDownloadPathAbsent(t, activePart, 2*time.Second)
		if _, err := os.Stat(activeDest); !os.IsNotExist(err) {
			t.Fatalf("%s active cancel created destination: %v", runtimeCase.name, err)
		}
	}

	outsideDest := filepath.Join(filepath.Dir(workDir), "http-download-escape-"+runtimeCase.name+".bin")
	requireHTTPDownloadError(t, session.call(map[string]string{
		"action":         "start",
		"task_id":        "escape-dotdot",
		"url":            fixture.httpSrv.URL + "/payload",
		"dest_path":      outsideDest,
		"overwrite":      "1",
		"create_parents": "1",
		"allowed_roots":  workDir,
	}), "path_outside_allowed_roots")
	if _, err := os.Stat(outsideDest); !os.IsNotExist(err) {
		t.Fatalf("%s traversal created outside destination: %v", runtimeCase.name, err)
	}

	if runtime.GOOS == "windows" {
		return
	}
	outsideDir := canonicalTempDir(t)
	linkPath := filepath.Join(workDir, "escape-link")
	if err := os.Symlink(outsideDir, linkPath); err != nil {
		t.Fatalf("create parent symlink: %v", err)
	}
	linkedDest := filepath.Join(linkPath, "out.bin")
	requireHTTPDownloadError(t, session.call(map[string]string{
		"action":        "start",
		"task_id":       "escape-symlink",
		"url":           fixture.httpSrv.URL + "/payload",
		"dest_path":     linkedDest,
		"overwrite":     "1",
		"allowed_roots": workDir,
	}), "path_outside_allowed_roots")
	if _, err := os.Stat(filepath.Join(outsideDir, "out.bin")); !os.IsNotExist(err) {
		t.Fatalf("%s symlink escape created outside destination: %v", runtimeCase.name, err)
	}

	outsideFile := filepath.Join(outsideDir, "part-target.txt")
	if err := os.WriteFile(outsideFile, []byte("keep"), 0o600); err != nil {
		t.Fatalf("write outside part target: %v", err)
	}
	partDest := filepath.Join(workDir, "part-symlink.bin")
	partLink := httpDownloadPartPath(partDest, "part-symlink")
	if err := os.Symlink(outsideFile, partLink); err != nil {
		t.Fatalf("create part symlink: %v", err)
	}
	partResponse := downloadToTerminal(t, session, runtimeCase, map[string]string{
		"action":        "start",
		"task_id":       "part-symlink",
		"url":           fixture.httpSrv.URL + "/payload",
		"dest_path":     partDest,
		"overwrite":     "1",
		"resume":        "1",
		"allowed_roots": workDir,
	})
	requireHTTPDownloadError(t, partResponse, "invalid_path")
	raw, err := os.ReadFile(outsideFile)
	if err != nil || string(raw) != "keep" {
		t.Fatalf("%s part symlink modified outside file: content=%q err=%v", runtimeCase.name, raw, err)
	}
}

func testHTTPDownloadCloseMarksInterrupted(
	t *testing.T,
	session *httpDownloadSession,
	runtimeCase httpDownloadRuntimeCase,
) {
	t.Helper()
	if !runtimeCase.background {
		return
	}
	workDir := canonicalTempDir(t)
	fixture := newHTTPDownloadFixture(t)
	destPath := filepath.Join(workDir, "close-interrupted.bin")
	partPath := httpDownloadPartPath(destPath, "close-interrupted")
	started := session.call(map[string]string{
		"action":          "start",
		"task_id":         "close-interrupted",
		"url":             fixture.httpSrv.URL + "/stall",
		"dest_path":       destPath,
		"overwrite":       "1",
		"read_timeout_ms": "30000",
		"allowed_roots":   workDir,
	})
	requireHTTPDownloadOK(t, started, "start download before close")
	waitHTTPDownloadPartExists(t, partPath, 5*time.Second)
	closed := session.closePlugin()
	requireHTTPDownloadOK(t, closed, "close plugin")
	terminal := waitHTTPDownloadBackground(t, session, map[string]string{
		"task_id":       "close-interrupted",
		"dest_path":     destPath,
		"allowed_roots": workDir,
	})
	requireHTTPDownloadError(t, terminal, "interrupted")
	if _, err := os.Stat(partPath); err != nil {
		t.Fatalf("%s close removed part file: %v", runtimeCase.name, err)
	}
	if _, err := os.Stat(destPath); !os.IsNotExist(err) {
		t.Fatalf("%s close created destination: %v", runtimeCase.name, err)
	}
}

func waitHTTPDownloadPartExists(t *testing.T, path string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	info, err := os.Stat(path)
	t.Fatalf("part file %s was not created within %s: info=%v err=%v", path, timeout, info, err)
}

func waitHTTPDownloadPathAbsent(t *testing.T, path string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); os.IsNotExist(err) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	info, err := os.Stat(path)
	t.Fatalf("path %s still exists after %s: info=%v err=%v", path, timeout, info, err)
}
