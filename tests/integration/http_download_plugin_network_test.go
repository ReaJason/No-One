package integration_test

import (
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func testHTTPDownloadProxyAndTLS(
	t *testing.T,
	session *httpDownloadSession,
	runtimeCase httpDownloadRuntimeCase,
) {
	t.Helper()
	workDir := canonicalTempDir(t)
	fixture := newHTTPDownloadFixture(t)

	httpDest := filepath.Join(workDir, "proxy-http.bin")
	httpResponse := downloadToTerminal(t, session, runtimeCase, map[string]string{
		"action":          "start",
		"task_id":         "proxy-http",
		"url":             fixture.httpSrv.URL + "/payload",
		"dest_path":       httpDest,
		"overwrite":       "1",
		"max_bytes":       strconv.Itoa(len(fixture.payload) + 1024),
		"proxy_url":       fixture.proxySrv.URL,
		"proxy_username":  testHTTPDownloadProxyUsername,
		"proxy_password":  testHTTPDownloadProxyPassword,
		"read_timeout_ms": "10000",
		"allowed_roots":   workDir,
	})
	requireHTTPDownloadTerminal(t, httpResponse, "completed")
	if got := fileSHA256(t, httpDest); got != sha256Hex(fixture.payload) {
		t.Fatalf("%s proxied HTTP SHA-256 = %s, want %s", runtimeCase.name, got, sha256Hex(fixture.payload))
	}
	fixture.mu.Lock()
	proxyLines := append([]string(nil), fixture.proxyLines...)
	proxyAuth := append([]string(nil), fixture.proxyAuth...)
	fixture.mu.Unlock()
	sawAbsoluteForm := false
	for _, line := range proxyLines {
		if strings.HasPrefix(line, "GET http://") && strings.HasSuffix(line, "/payload") {
			sawAbsoluteForm = true
			break
		}
	}
	if !sawAbsoluteForm {
		t.Fatalf("%s HTTP proxy did not receive absolute-form request: %v", runtimeCase.name, proxyLines)
	}
	sawProxyAuth := slices.ContainsFunc(proxyAuth, validProxyAuth)
	if !sawProxyAuth {
		t.Fatalf("%s proxy did not receive Basic authentication: %v", runtimeCase.name, proxyAuth)
	}
	lastTarget := lastHTTPDownloadRecord(fixture, "target", "/payload")
	if lastTarget == nil || lastTarget.Headers.Get("Proxy-Authorization") != "" {
		t.Fatalf("%s proxy credentials leaked to target request: %+v", runtimeCase.name, lastTarget)
	}

	tlsBase := map[string]string{
		"action":          "start",
		"url":             fixture.httpsURL + "/payload",
		"dest_path":       filepath.Join(workDir, "tls-reject.bin"),
		"task_id":         "tls-reject",
		"overwrite":       "1",
		"max_bytes":       strconv.Itoa(len(fixture.payload) + 1024),
		"proxy_url":       fixture.proxySrv.URL,
		"proxy_username":  testHTTPDownloadProxyUsername,
		"proxy_password":  testHTTPDownloadProxyPassword,
		"verify_tls":      "1",
		"read_timeout_ms": "10000",
		"allowed_roots":   workDir,
	}
	rejected := downloadToTerminal(t, session, runtimeCase, tlsBase)
	requireHTTPDownloadError(t, rejected, "tls_failed")
	if _, err := os.Stat(tlsBase["dest_path"]); !os.IsNotExist(err) {
		t.Fatalf("%s rejected TLS download created destination: %v", runtimeCase.name, err)
	}

	sniBefore := httpDownloadSNICount(fixture)
	acceptedArgs := cloneStringMap(tlsBase)
	acceptedArgs["task_id"] = "tls-accept"
	acceptedArgs["dest_path"] = filepath.Join(workDir, "tls-accept.bin")
	acceptedArgs["verify_tls"] = "0"
	accepted := downloadToTerminal(t, session, runtimeCase, acceptedArgs)
	requireHTTPDownloadTerminal(t, accepted, "completed")
	if got := fileSHA256(t, acceptedArgs["dest_path"]); got != sha256Hex(fixture.payload) {
		t.Fatalf("%s CONNECT TLS SHA-256 = %s, want %s", runtimeCase.name, got, sha256Hex(fixture.payload))
	}
	if httpDownloadSNICount(fixture) <= sniBefore {
		t.Fatalf("%s verify_tls=0 did not send TLS SNI", runtimeCase.name)
	}
	fixture.mu.Lock()
	sniSeen := append([]string(nil), fixture.sniSeen...)
	connectSeen := append([]string(nil), fixture.connectSeen...)
	fixture.mu.Unlock()
	if !httpDownloadContainsString(sniSeen, "localhost") {
		t.Fatalf("%s TLS SNI = %v, want localhost", runtimeCase.name, sniSeen)
	}
	if len(connectSeen) == 0 {
		t.Fatalf("%s HTTPS proxy did not receive CONNECT", runtimeCase.name)
	}

	badAuthArgs := cloneStringMap(acceptedArgs)
	badAuthArgs["task_id"] = "proxy-bad-auth"
	badAuthArgs["dest_path"] = filepath.Join(workDir, "proxy-bad-auth.bin")
	badAuthArgs["proxy_password"] = "definitely-wrong-proxy-password"
	badAuth := downloadToTerminal(t, session, runtimeCase, badAuthArgs)
	requireHTTPDownloadError(t, badAuth, "proxy_connect_failed")
}

func httpDownloadSNICount(fixture *httpDownloadFixture) int {
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	return len(fixture.sniSeen)
}

func lastHTTPDownloadRecord(fixture *httpDownloadFixture, origin, path string) *httpDownloadRequestRecord {
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	for _, record := range slices.Backward(fixture.requests) {
		if record.Origin == origin && record.Path == path {
			copyRecord := record
			return &copyRecord
		}
	}
	return nil
}

func httpDownloadContainsString(values []string, want string) bool {
	return slices.Contains(values, want)
}

func testHTTPDownloadResumeAndMaxBytes(
	t *testing.T,
	session *httpDownloadSession,
	runtimeCase httpDownloadRuntimeCase,
) {
	t.Helper()
	workDir := canonicalTempDir(t)
	fixture := newHTTPDownloadFixture(t)
	partial := fixture.payload[:1024*1024]

	resumeDest := filepath.Join(workDir, "resume-ok.bin")
	resumePart := httpDownloadPartPath(resumeDest, "resume-ok")
	if err := os.WriteFile(resumePart, partial, 0o600); err != nil {
		t.Fatalf("write resume part: %v", err)
	}
	resumeResponse := downloadToTerminal(t, session, runtimeCase, map[string]string{
		"action":               "start",
		"task_id":              "resume-ok",
		"url":                  fixture.httpSrv.URL + "/payload",
		"dest_path":            resumeDest,
		"overwrite":            "1",
		"resume":               "1",
		"restart":              "0",
		"resume_etag":          `"v1"`,
		"resume_last_modified": "Wed, 21 Oct 2025 07:28:00 GMT",
		"expected_total_bytes": strconv.Itoa(len(fixture.payload)),
		"max_bytes":            strconv.Itoa(len(fixture.payload) + 1024),
		"read_timeout_ms":      "10000",
		"allowed_roots":        workDir,
	})
	requireHTTPDownloadTerminal(t, resumeResponse, "completed")
	if got := fileSHA256(t, resumeDest); got != sha256Hex(fixture.payload) {
		t.Fatalf("%s resumed SHA-256 = %s, want %s", runtimeCase.name, got, sha256Hex(fixture.payload))
	}
	fixture.mu.Lock()
	records := append([]httpDownloadRequestRecord(nil), fixture.requests...)
	fixture.mu.Unlock()
	sawRange := false
	sawIfRange := false
	for _, record := range records {
		if record.Headers.Get("Range") == "bytes=1048576-" {
			sawRange = true
		}
		if record.Headers.Get("If-Range") == `"v1"` {
			sawIfRange = true
		}
	}
	if !sawRange || !sawIfRange {
		t.Fatalf("%s resume missing Range/If-Range: range=%v if_range=%v", runtimeCase.name, sawRange, sawIfRange)
	}

	fixture.switchV2.Store(true)
	invalidDest := filepath.Join(workDir, "resume-invalid.bin")
	invalidPart := httpDownloadPartPath(invalidDest, "resume-invalid")
	if err := os.WriteFile(invalidPart, partial, 0o600); err != nil {
		t.Fatalf("write invalidated resume part: %v", err)
	}
	invalidArgs := map[string]string{
		"action":               "start",
		"task_id":              "resume-invalid",
		"url":                  fixture.httpSrv.URL + "/switch-etag",
		"dest_path":            invalidDest,
		"overwrite":            "1",
		"resume":               "1",
		"resume_etag":          `"v1"`,
		"expected_total_bytes": strconv.Itoa(len(fixture.payloadV2)),
		"max_bytes":            strconv.Itoa(len(fixture.payloadV2) + 1024),
		"read_timeout_ms":      "10000",
		"allowed_roots":        workDir,
	}
	invalid := downloadToTerminal(t, session, runtimeCase, invalidArgs)
	requireHTTPDownloadError(t, invalid, "resume_invalidated")
	if invalid["etag"] == `"v2"` {
		t.Fatalf("%s invalidated resume overwrote preserved ETag with new resource ETag %q", runtimeCase.name, invalid["etag"])
	}
	partInfo, err := os.Stat(invalidPart)
	if err != nil || partInfo.Size() != int64(len(partial)) {
		t.Fatalf("%s invalidated resume did not preserve part: info=%v err=%v", runtimeCase.name, partInfo, err)
	}

	restartArgs := cloneStringMap(invalidArgs)
	restartArgs["resume"] = "0"
	restartArgs["restart"] = "1"
	restart := downloadToTerminal(t, session, runtimeCase, restartArgs)
	requireHTTPDownloadTerminal(t, restart, "completed")
	if got := fileSHA256(t, invalidDest); got != sha256Hex(fixture.payloadV2) {
		t.Fatalf("%s restarted SHA-256 = %s, want %s", runtimeCase.name, got, sha256Hex(fixture.payloadV2))
	}

	limitDest := filepath.Join(workDir, "max-bytes.bin")
	limitPart := httpDownloadPartPath(limitDest, "max-bytes")
	limitArgs := map[string]string{
		"action":          "start",
		"task_id":         "max-bytes",
		"url":             fixture.httpSrv.URL + "/payload",
		"dest_path":       limitDest,
		"overwrite":       "1",
		"max_bytes":       strconv.Itoa(len(partial)),
		"read_timeout_ms": "10000",
		"allowed_roots":   workDir,
	}
	limited := downloadToTerminal(t, session, runtimeCase, limitArgs)
	requireHTTPDownloadError(t, limited, "max_bytes_exceeded")
	partInfo, err = os.Stat(limitPart)
	if err != nil || partInfo.Size() != int64(len(partial)) {
		t.Fatalf("%s max_bytes part=%v err=%v, want size %d", runtimeCase.name, partInfo, err, len(partial))
	}

	resumedLimitArgs := cloneStringMap(limitArgs)
	resumedLimitArgs["resume"] = "1"
	resumedLimitArgs["restart"] = "0"
	resumedLimitArgs["max_bytes"] = strconv.Itoa(len(fixture.payload) + 1024)
	resumedLimitArgs["expected_total_bytes"] = strconv.Itoa(len(fixture.payload))
	if etag := limited["etag"]; etag != "" {
		resumedLimitArgs["resume_etag"] = etag
	}
	resumedLimit := downloadToTerminal(t, session, runtimeCase, resumedLimitArgs)
	requireHTTPDownloadTerminal(t, resumedLimit, "completed")
	if got := fileSHA256(t, limitDest); got != sha256Hex(fixture.payload) {
		t.Fatalf("%s max_bytes resumed SHA-256 = %s, want %s", runtimeCase.name, got, sha256Hex(fixture.payload))
	}
}

func TestHTTPDownloadJavaVerifiedTLSAndHostnameCheck(t *testing.T) {
	keytool, err := exec.LookPath("keytool")
	if err != nil {
		t.Skip("keytool unavailable")
	}
	payload := []byte("verified-tls-java-payload")
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		if r.Method == http.MethodHead {
			return
		}
		_, _ = w.Write(payload)
	}))
	defer tlsSrv.Close()

	workDir := canonicalTempDir(t)
	certPath := filepath.Join(workDir, "server.crt")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: tlsSrv.Certificate().Raw,
	}), 0o600); err != nil {
		t.Fatalf("write cert: %v", err)
	}
	trustStorePath := filepath.Join(workDir, "truststore.p12")
	importCmd := exec.Command(
		keytool, "-importcert", "-noprompt",
		"-alias", "test-server",
		"-file", certPath,
		"-keystore", trustStorePath,
		"-storetype", "PKCS12",
		"-storepass", "changeit",
	)
	if out, err := importCmd.CombinedOutput(); err != nil {
		t.Fatalf("keytool importcert: %v\n%s", err, out)
	}

	root := repoRoot(t)
	pluginPath := filepath.Join(root, "internal", "assets", "dist", "plugins", "HttpDownloadPlugin.class")
	session := startHTTPDownloadSession(t, "java", pluginPath, []string{
		"-Djavax.net.ssl.trustStore=" + trustStorePath,
		"-Djavax.net.ssl.trustStorePassword=changeit",
		"-Djavax.net.ssl.trustStoreType=PKCS12",
	})
	defer session.stop()

	destPath := filepath.Join(workDir, "verified.bin")
	res := downloadToTerminal(t, session, httpDownloadRuntimeCase{name: "java", background: true}, map[string]string{
		"action":          "start",
		"task_id":         "java-verified-tls",
		"url":             tlsSrv.URL + "/ok",
		"dest_path":       destPath,
		"overwrite":       "1",
		"verify_tls":      "1",
		"read_timeout_ms": "10000",
		"allowed_roots":   workDir,
	})
	requireHTTPDownloadTerminal(t, res, "completed")
	if got := fileSHA256(t, destPath); got != sha256Hex(payload) {
		t.Fatalf("Java verify_tls=1 trusted HTTPS SHA-256 = %s, want %s", got, sha256Hex(payload))
	}

	// httptest.NewTLSServer's default cert has SAN IP:127.0.0.1 / DNS:example.com, not DNS:localhost.
	mismatchURL := strings.Replace(tlsSrv.URL, "127.0.0.1", "localhost", 1) + "/ok"
	mismatchDest := filepath.Join(workDir, "mismatch.bin")
	mismatch := downloadToTerminal(t, session, httpDownloadRuntimeCase{name: "java", background: true}, map[string]string{
		"action":          "start",
		"task_id":         "java-hostname-mismatch",
		"url":             mismatchURL,
		"dest_path":       mismatchDest,
		"overwrite":       "1",
		"verify_tls":      "1",
		"read_timeout_ms": "10000",
		"allowed_roots":   workDir,
	})
	requireHTTPDownloadError(t, mismatch, "tls_failed")
	if _, statErr := os.Stat(mismatchDest); !os.IsNotExist(statErr) {
		t.Fatalf("hostname mismatch unexpectedly created destination file: %v", statErr)
	}
}
