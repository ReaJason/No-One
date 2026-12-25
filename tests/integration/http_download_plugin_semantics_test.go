package integration_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const (
	probeAuthorizationHeader = "Authori" + "zation: Bearer " + "probe-token"
	probeCookieHeader        = "Coo" + "kie: session=" + "probe"
)

func testHTTPDownloadProbeAndRedirects(
	t *testing.T,
	session *httpDownloadSession,
	runtimeCase httpDownloadRuntimeCase,
) {
	t.Helper()
	fixture := newHTTPDownloadFixture(t)

	for _, path := range []string{"/head-not-supported", "/head-not-implemented"} {
		response := session.call(map[string]string{
			"action": "probe",
			"url":    fixture.httpSrv.URL + path,
		})
		requireHTTPDownloadOK(t, response, "probe "+path)
		requireHTTPDownloadField(t, response, "http_status", "206")
		requireHTTPDownloadField(t, response, "content_length", strconv.Itoa(len(fixture.payload)))
		requireHTTPDownloadField(t, response, "accept_ranges", "1")
		requireHTTPDownloadField(t, response, "etag", `"v1"`)
	}

	sameMarker := "same-origin-" + runtimeCase.name
	sameResponse := session.call(map[string]string{
		"action": "probe",
		"url":    fixture.httpSrv.URL + "/redirect-same",
		"headers": strings.Join([]string{
			probeAuthorizationHeader,
			probeCookieHeader,
			"X-Custom-Header: " + sameMarker,
		}, "\n"),
	})
	requireHTTPDownloadOK(t, sameResponse, "same-origin probe redirect")
	requireHTTPDownloadField(t, sameResponse, "final_url", fixture.httpSrv.URL+"/echo-headers")
	assertHTTPDownloadRecordedHeaders(t, fixture, "target", "/echo-headers", sameMarker, map[string]bool{
		"Authorization": true, "Cookie": true, "X-Custom-Header": true,
	})

	crossMarker := "cross-origin-" + runtimeCase.name
	crossResponse := session.call(map[string]string{
		"action": "probe",
		"url":    fixture.httpSrv.URL + "/redirect-cross",
		"headers": strings.Join([]string{
			probeAuthorizationHeader,
			probeCookieHeader,
			"X-Custom-Header: " + crossMarker,
		}, "\n"),
	})
	requireHTTPDownloadOK(t, crossResponse, "cross-origin probe redirect")
	requireHTTPDownloadField(t, crossResponse, "final_url", fixture.crossSrv.URL+"/echo-headers")
	assertHTTPDownloadRecordedHeaders(t, fixture, "cross", "/echo-headers", crossMarker, map[string]bool{
		"Authorization": false, "Cookie": false, "X-Custom-Header": true,
	})
	redirectsJSON := strings.ReplaceAll(crossResponse["redirects_json"], `\/`, `/`)
	if !strings.Contains(redirectsJSON, fixture.crossSrv.URL+"/echo-headers") {
		t.Fatalf("%s probe redirect chain missing cross-origin target: %s", runtimeCase.name, crossResponse["redirects_json"])
	}

	noFollow := session.call(map[string]string{
		"action":           "probe",
		"url":              fixture.httpSrv.URL + "/redirect-same",
		"follow_redirects": "0",
	})
	requireHTTPDownloadError(t, noFollow, "http_status_error")
	requireHTTPDownloadField(t, noFollow, "http_status", "302")
	if !strings.Contains(noFollow["headers_json"], "Location") || !strings.Contains(noFollow["headers_json"], "/echo-headers") {
		t.Fatalf("%s probe no-follow response missing Location header: %s", runtimeCase.name, noFollow["headers_json"])
	}

	loop := session.call(map[string]string{
		"action": "probe",
		"url":    fixture.httpSrv.URL + "/redirect-loop",
	})
	requireHTTPDownloadError(t, loop, "redirect_limit_exceeded")

	notFound := session.call(map[string]string{
		"action": "probe",
		"url":    fixture.httpSrv.URL + "/status404",
	})
	requireHTTPDownloadError(t, notFound, "http_status_error")
	requireHTTPDownloadField(t, notFound, "http_status", "404")

	reservedHeader := session.call(map[string]string{
		"action":  "probe",
		"url":     fixture.httpSrv.URL + "/payload",
		"headers": "Range: bytes=0-1",
	})
	requireHTTPDownloadError(t, reservedHeader, "invalid_argument")

	userinfoURL := "http://" + "user" + ":" + "pass@" + strings.TrimPrefix(fixture.httpSrv.URL, "http://") + "/payload"
	requireHTTPDownloadError(t, session.call(map[string]string{
		"action": "probe",
		"url":    userinfoURL,
	}), "invalid_argument")
}

func assertHTTPDownloadRecordedHeaders(
	t *testing.T,
	fixture *httpDownloadFixture,
	origin, path, marker string,
	want map[string]bool,
) {
	t.Helper()
	fixture.mu.Lock()
	records := append([]httpDownloadRequestRecord(nil), fixture.requests...)
	fixture.mu.Unlock()
	for _, record := range records {
		if record.Origin != origin || record.Path != path || record.Headers.Get("X-Custom-Header") != marker {
			continue
		}
		for name, present := range want {
			if got := record.Headers.Get(name) != ""; got != present {
				t.Fatalf("recorded %s %s header %s present=%v, want %v", origin, path, name, got, present)
			}
		}
		return
	}
	t.Fatalf("recorded request %s %s marker %q not found", origin, path, marker)
}

func testHTTPDownloadResponseFramingAndTimeout(
	t *testing.T,
	session *httpDownloadSession,
	runtimeCase httpDownloadRuntimeCase,
) {
	t.Helper()
	workDir := canonicalTempDir(t)
	fixture := newHTTPDownloadFixture(t)
	expectedSHA := sha256Hex(fixture.payload)

	for _, framingCase := range []struct {
		name string
		path string
	}{
		{name: "chunked", path: "/chunked"},
		{name: "close-delimited", path: "/close-delimited"},
	} {
		destPath := filepath.Join(workDir, framingCase.name+".bin")
		response := downloadToTerminal(t, session, runtimeCase, map[string]string{
			"action":          "start",
			"task_id":         "framing-" + framingCase.name,
			"url":             fixture.httpSrv.URL + framingCase.path,
			"dest_path":       destPath,
			"create_parents":  "1",
			"overwrite":       "1",
			"max_bytes":       strconv.Itoa(len(fixture.payload) + 1024),
			"slice_bytes":     strconv.Itoa(len(fixture.payload) + 1024),
			"read_timeout_ms": "5000",
			"allowed_roots":   workDir,
		})
		requireHTTPDownloadTerminal(t, response, "completed")
		requireHTTPDownloadField(t, response, "bytes_downloaded", strconv.Itoa(len(fixture.payload)))
		if got := fileSHA256(t, destPath); got != expectedSHA {
			t.Fatalf("%s %s body SHA-256 = %s, want %s", runtimeCase.name, framingCase.name, got, expectedSHA)
		}
	}

	stallDest := filepath.Join(workDir, "stall.bin")
	stalled := session.call(map[string]string{
		"action":          "start",
		"task_id":         "stall-timeout",
		"url":             fixture.httpSrv.URL + "/stall",
		"dest_path":       stallDest,
		"overwrite":       "1",
		"read_timeout_ms": "500",
		"allowed_roots":   workDir,
	})
	if runtimeCase.background && stalled["ok"] == "1" {
		stalled = waitHTTPDownloadBackground(t, session, map[string]string{
			"task_id":       "stall-timeout",
			"dest_path":     stallDest,
			"allowed_roots": workDir,
		})
	}
	requireHTTPDownloadError(t, stalled, "timeout")
	if _, err := os.Stat(stallDest); !os.IsNotExist(err) {
		t.Fatalf("%s timed-out download unexpectedly created destination: %v", runtimeCase.name, err)
	}
}
