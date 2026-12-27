//go:build interop

package interop

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"noone/tests/interop/httpdlrunner"
)

func TestHTTPDownloadInterop(t *testing.T) {
	payload := bytes.Repeat([]byte("http-download-interop\n"), 65536)
	digest := sha256.Sum256(payload)
	expectedSHA := hex.EncodeToString(digest[:])
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "artifact.bin", time.Unix(1700000000, 0), bytes.NewReader(payload))
	}))
	defer server.Close()

	cases := []struct {
		name     string
		runtime  string
		artifact string
	}{
		{name: "java5", runtime: "java", artifact: "HttpDownloadPlugin.class"},
		{name: "net35-mono", runtime: "mono35", artifact: "HttpDownloadPlugin.dll"},
		{name: "net8", runtime: "dotnet8", artifact: "HttpDownloadPlugin_net8.dll"},
		{name: "node16", runtime: "node", artifact: "http_download.js"},
		{name: "php53", runtime: "php", artifact: "http_download.php"},
	}
	repoDir := repoRoot()
	for _, runtimeCase := range cases {
		t.Run(runtimeCase.name, func(t *testing.T) {
			pluginPath := filepath.Join(repoDir, "internal", "assets", "dist", "plugins", runtimeCase.artifact)
			if _, err := os.Stat(pluginPath); err != nil {
				if strictInteropMode() {
					t.Fatalf("net.http_download artifact %s unavailable: %v", runtimeCase.artifact, err)
				}
				t.Skipf("net.http_download artifact %s unavailable: %v", runtimeCase.artifact, err)
			}
			session := httpdlrunner.Start(t, httpdlrunner.Options{
				Name:       runtimeCase.name,
				Runtime:    runtimeCase.runtime,
				RepoRoot:   repoDir,
				PluginPath: pluginPath,
				Strict:     strictInteropMode(),
			})
			root := t.TempDir()
			realRoot, err := filepath.EvalSymlinks(root)
			if err != nil {
				t.Fatalf("resolve temp dir: %v", err)
			}
			destPath := filepath.Join(realRoot, "artifact.bin")
			args := map[string]string{
				"action":          "start",
				"task_id":         "interop-" + runtimeCase.name,
				"url":             server.URL + "/artifact.bin",
				"dest_path":       destPath,
				"overwrite":       "1",
				"max_bytes":       "4194304",
				"expected_sha256": expectedSHA,
				"read_timeout_ms": "10000",
				"allowed_roots":   realRoot,
			}
			response := session.Call(args)
			if response["ok"] != "1" {
				t.Fatalf("start failed: %v", response)
			}
			statusArgs := map[string]string{
				"action":        "status",
				"task_id":       args["task_id"],
				"dest_path":     destPath,
				"allowed_roots": realRoot,
			}
			deadline := time.Now().Add(30 * time.Second)
			for response["status"] != "completed" && time.Now().Before(deadline) {
				switch response["status"] {
				case "failed", "canceled":
					t.Fatalf("download terminated with %s: %v", response["status"], response)
				}
				time.Sleep(20 * time.Millisecond)
				response = session.Call(statusArgs)
				if response["ok"] != "1" {
					t.Fatalf("status failed: %v", response)
				}
			}
			if response["status"] != "completed" {
				t.Fatalf("download did not complete: %v", response)
			}
			if response["sha256"] != expectedSHA || response["checksum_verified"] != "1" {
				t.Fatalf("checksum mismatch: %v", response)
			}
			raw, err := os.ReadFile(destPath)
			if err != nil || !bytes.Equal(raw, payload) {
				t.Fatalf("downloaded artifact mismatch: bytes=%d err=%v", len(raw), err)
			}
			session.ClosePlugin()
		})
	}
}
