package integration_test

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
)

func TestHTTPDownloadPHPSourceAndNoCurlFallback(t *testing.T) {
	root := repoRoot(t)
	sourcePath := filepath.Join(root, "plugins", "http_download", "php", "http_download.php")
	source, err := os.ReadFile(sourcePath)
	if err != nil {
		t.Fatalf("read PHP download plugin source: %v", err)
	}
	subprocessCall := regexp.MustCompile(`(?i)\b(?:exec|shell_exec|system|passthru|proc_open|popen|pcntl_exec)\s*\(`)
	if match := subprocessCall.Find(source); match != nil {
		t.Fatalf("PHP download plugin source contains subprocess function call %q", match)
	}

	disabled := []string{
		"-d",
		"disable_functions=curl_init,curl_setopt,curl_exec,curl_close,curl_errno,curl_error",
	}
	session := startHTTPDownloadSession(
		t,
		"php",
		filepath.Join(root, "internal", "assets", "dist", "plugins", "http_download.php"),
		disabled,
	)
	t.Cleanup(session.stop)
	fixture := newHTTPDownloadFixture(t)
	workDir := canonicalTempDir(t)
	expectedSHA := sha256Hex(fixture.payload)

	cases := []struct {
		name      string
		url       string
		proxyURL  string
		verifyTLS string
	}{
		{name: "direct", url: fixture.httpSrv.URL + "/payload", verifyTLS: "1"},
		{name: "http-proxy", url: fixture.httpSrv.URL + "/payload", proxyURL: fixture.proxySrv.URL, verifyTLS: "1"},
		{name: "https-connect", url: fixture.httpsURL + "/payload", proxyURL: fixture.proxySrv.URL, verifyTLS: "0"},
	}
	for _, transferCase := range cases {
		destPath := filepath.Join(workDir, "php-no-curl-"+transferCase.name+".bin")
		args := map[string]string{
			"action":          "start",
			"task_id":         "php-no-curl-" + transferCase.name,
			"url":             transferCase.url,
			"dest_path":       destPath,
			"overwrite":       "1",
			"verify_tls":      transferCase.verifyTLS,
			"max_bytes":       strconv.Itoa(len(fixture.payload) + 1024),
			"read_timeout_ms": "10000",
			"allowed_roots":   workDir,
		}
		if transferCase.proxyURL != "" {
			args["proxy_url"] = transferCase.proxyURL
			args["proxy_username"] = testHTTPDownloadProxyUsername
			args["proxy_password"] = testHTTPDownloadProxyPassword
		}
		response := downloadToTerminal(t, session, httpDownloadRuntimeCase{name: "php", background: false}, args)
		requireHTTPDownloadTerminal(t, response, "completed")
		if got := fileSHA256(t, destPath); got != expectedSHA {
			t.Fatalf("PHP no-cURL %s SHA-256 = %s, want %s", transferCase.name, got, expectedSHA)
		}
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen truncated chunked server: %v", err)
	}
	defer ln.Close()
	go func() {
		conn, acceptErr := ln.Accept()
		if acceptErr != nil {
			return
		}
		defer conn.Close()
		buf := make([]byte, 2048)
		_, _ = conn.Read(buf)
		_, _ = conn.Write([]byte("HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\nConnection: close\r\n\r\n4\r\nabcd\r\n"))
	}()
	truncDest := filepath.Join(workDir, "php-no-curl-truncated.bin")
	truncResp := downloadToTerminal(t, session, httpDownloadRuntimeCase{name: "php", background: false}, map[string]string{
		"action":          "start",
		"task_id":         "php-no-curl-truncated",
		"url":             fmt.Sprintf("http://%s/truncated", ln.Addr().String()),
		"dest_path":       truncDest,
		"overwrite":       "1",
		"read_timeout_ms": "5000",
		"allowed_roots":   workDir,
	})
	requireHTTPDownloadError(t, truncResp, "network_error")
	if _, statErr := os.Stat(truncDest); !os.IsNotExist(statErr) {
		t.Fatalf("PHP no-cURL truncated chunked download created destination file: %v", statErr)
	}
}
