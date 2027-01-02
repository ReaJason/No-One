package webapi_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"noone/internal/opsec"
	"noone/internal/portscan"
	"noone/internal/recon"
	"noone/internal/store"
	"noone/internal/testkit"
)

func doWebAPIRequest(h http.Handler, token, method, path, rawBody string) *httptest.ResponseRecorder {
	var body *bytes.Reader
	if rawBody != "" {
		body = bytes.NewReader([]byte(rawBody))
	} else {
		body = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, "http://127.0.0.1:18760"+path, body)
	req.Header.Set("X-NoOne-Token", token)
	if rawBody != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func assertWebAPIErrorCode(t *testing.T, rec *httptest.ResponseRecorder, wantStatus int, wantCode string) map[string]any {
	t.Helper()
	if rec.Code != wantStatus {
		t.Fatalf("status = %d, want %d, body=%s", rec.Code, wantStatus, rec.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode error response %q: %v", rec.Body.String(), err)
	}
	if body["error_code"] != wantCode {
		t.Fatalf("error_code = %v, want %s, body=%s", body["error_code"], wantCode, rec.Body.String())
	}
	return body
}

func assertWebAPIOpsecHeaders(t *testing.T, rec *httptest.ResponseRecorder, wantOp string) {
	t.Helper()
	if wantOp == "" {
		if got := rec.Header().Get(opsec.HeaderOpsec); got != "" {
			t.Fatalf("unexpected %s=%q on status %d", opsec.HeaderOpsec, got, rec.Code)
		}
		return
	}
	if got := rec.Header().Get(opsec.HeaderOpsec); got != opsec.HeaderValueNoOpsec {
		t.Fatalf("%s = %q, want %q", opsec.HeaderOpsec, got, opsec.HeaderValueNoOpsec)
	}
	if got := rec.Header().Get(opsec.HeaderOpsecOperation); got != wantOp {
		t.Fatalf("%s = %q, want %q", opsec.HeaderOpsecOperation, got, wantOp)
	}
}

func waitWebAPICIDRTask(t *testing.T, h http.Handler, token, siteID, taskID string) store.PortScanCIDRTask {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		rec := doWebAPIRequest(h, token, http.MethodGet, "/api/sites/"+siteID+"/portscan/cidr/"+taskID, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET cidr task status=%d body=%s", rec.Code, rec.Body.String())
		}
		var payload struct {
			Task store.PortScanCIDRTask `json:"task"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatalf("decode cidr task: %v", err)
		}
		switch payload.Task.Status {
		case store.PortScanCIDRStatusCompleted, store.PortScanCIDRStatusFailed,
			store.PortScanCIDRStatusCancelled, store.PortScanCIDRStatusInterrupted:
			return payload.Task
		}
		if time.Now().After(deadline) {
			t.Fatalf("task %s timed out in status %s", taskID, payload.Task.Status)
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func TestWebAPIPortScanAdapterContracts(t *testing.T) {
	srv, svc, token := newTestServer(t)
	h := srv.Handler()
	rawBanner := "HTTP/1.1 200 OK <script>alert(1)</script> Auth: Bearer p@ss:w'rd$1"
	rawUDP := "<img src=x onerror=alert(2)> token=secret_unredacted"
	site, _ := testkit.CreateConnectedSite(t, svc, "nodejs", testkit.NewScanReconHandler(
		testkit.DefaultPortScanResponder(rawBanner, rawUDP),
		nil,
	))

	// Pre-execution rejections return 4xx error_code with zero OPSEC headers.
	for _, tc := range []struct {
		path   string
		body   string
		status int
		code   string
	}{
		{"/api/sites/" + site.ID + "/portscan", "{", http.StatusBadRequest, "invalid_input"},
		{"/api/sites/" + site.ID + "/portscan", `{"ip":"127.0.0.1","ports":[99999]}`, http.StatusBadRequest, "invalid_ports"},
		{"/api/sites/" + site.ID + "/portscan/cidr", `{"cidr":"bad","ports":[80]}`, http.StatusBadRequest, "invalid_cidr"},
		{"/api/sites/missing-site/portscan/cidr", `{"cidr":"127.0.0.1/32","ports":[80]}`, http.StatusNotFound, "not_found"},
	} {
		rec := doWebAPIRequest(h, token, http.MethodPost, tc.path, tc.body)
		assertWebAPIErrorCode(t, rec, tc.status, tc.code)
		assertWebAPIOpsecHeaders(t, rec, "")
	}

	// Enhanced single-host scan preserves OPSEC headers and unredacted banner/UDP payloads.
	rec := doWebAPIRequest(h, token, http.MethodPost, "/api/sites/"+site.ID+"/portscan",
		`{"ip":"127.0.0.1","ports":[80],"grab_banners":true,"fingerprint":true,"udp_probe_ports":[53],"udp_payload_hex":"50494e47"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("portscan status=%d body=%s", rec.Code, rec.Body.String())
	}
	assertWebAPIOpsecHeaders(t, rec, opsec.OperationPortScan)
	var scanResp portscan.ScanResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &scanResp); err != nil {
		t.Fatalf("decode scan response: %v", err)
	}
	if !scanResp.Enhanced || len(scanResp.Banners) != 1 || scanResp.Banners[0].Banner != rawBanner ||
		len(scanResp.UDPProbes) != 1 || scanResp.UDPProbes[0].ResponseText != rawUDP {
		t.Fatalf("unexpected scan response: %+v", scanResp)
	}

	// CIDR task submission, polling, and live in-flight cancellation.
	rec = doWebAPIRequest(h, token, http.MethodPost, "/api/sites/"+site.ID+"/portscan/cidr", `{"cidr":"127.0.0.1/32","ports":[80]}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("start cidr status=%d body=%s", rec.Code, rec.Body.String())
	}
	assertWebAPIOpsecHeaders(t, rec, opsec.OperationPortScan)
	var started struct {
		Task store.PortScanCIDRTask `json:"task"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &started)
	doneTask := waitWebAPICIDRTask(t, h, token, site.ID, started.Task.ID)
	if doneTask.Status != store.PortScanCIDRStatusCompleted || doneTask.HistoryEntryID == "" {
		t.Fatalf("unexpected completed cidr task: %+v", doneTask)
	}

	inFlight := make(chan struct{})
	var once sync.Once
	blockSite, _ := testkit.CreateConnectedSite(t, svc, "nodejs", testkit.NewScanReconHandler(
		func(rctx context.Context, _ testkit.PortScanCall) map[string]any {
			once.Do(func() { close(inFlight) })
			<-rctx.Done()
			return map[string]any{"status": "error", "error_code": "request_cancelled"}
		},
		nil,
	))
	rec = doWebAPIRequest(h, token, http.MethodPost, "/api/sites/"+blockSite.ID+"/portscan/cidr", `{"cidr":"127.0.0.1/32","ports":[80]}`)
	_ = json.Unmarshal(rec.Body.Bytes(), &started)
	<-inFlight
	cancelRec := doWebAPIRequest(h, token, http.MethodPost, "/api/sites/"+blockSite.ID+"/portscan/cidr/"+started.Task.ID+"/cancel", "")
	if cancelRec.Code != http.StatusOK {
		t.Fatalf("cancel cidr status=%d body=%s", cancelRec.Code, cancelRec.Body.String())
	}
	assertWebAPIOpsecHeaders(t, cancelRec, opsec.OperationPortScan)
	if got := waitWebAPICIDRTask(t, h, token, blockSite.ID, started.Task.ID); got.Status != store.PortScanCIDRStatusCancelled {
		t.Fatalf("cancelled task status = %s, want cancelled", got.Status)
	}

	// History query validation and JSON/CSV/HTML export contracts (unredacted data + HTML XSS escaping).
	assertWebAPIErrorCode(t, doWebAPIRequest(h, token, http.MethodGet, "/api/sites/"+site.ID+"/portscan/history?status=bogus", ""), http.StatusBadRequest, "invalid_input")
	histRec := doWebAPIRequest(h, token, http.MethodGet, "/api/sites/"+site.ID+"/portscan/history?mode=enhanced", "")
	var histList struct {
		Entries []store.PortScanHistoryEntry `json:"entries"`
	}
	_ = json.Unmarshal(histRec.Body.Bytes(), &histList)
	if histRec.Code != http.StatusOK || len(histList.Entries) != 1 {
		t.Fatalf("enhanced history status=%d entries=%d", histRec.Code, len(histList.Entries))
	}
	entryID := histList.Entries[0].ID

	csvRec := doWebAPIRequest(h, token, http.MethodGet, "/api/sites/"+site.ID+"/portscan/history/export?format=csv", "")
	rows, err := csv.NewReader(bytes.NewReader(csvRec.Body.Bytes())).ReadAll()
	if csvRec.Code != http.StatusOK || err != nil || len(rows) != 3 || !strings.Contains(csvRec.Body.String(), "Bearer p@ss:w'rd$1") {
		t.Fatalf("csv export failed: status=%d err=%v rows=%d", csvRec.Code, err, len(rows))
	}
	htmlRec := doWebAPIRequest(h, token, http.MethodGet, "/api/sites/"+site.ID+"/portscan/history/"+entryID+"/export?format=html", "")
	htmlBody := htmlRec.Body.String()
	if htmlRec.Code != http.StatusOK || !strings.Contains(htmlBody, "&lt;script&gt;alert(1)&lt;/script&gt;") ||
		strings.Contains(htmlBody, "<script>alert(1)</script>") || !strings.Contains(htmlBody, "Bearer p@ss:w&#39;rd$1") {
		t.Fatalf("html export failed escaping/visibility checks: status=%d", htmlRec.Code)
	}
}

func TestWebAPIReconAdapterOpsecAndErrorMapping(t *testing.T) {
	srv, svc, token := newTestServer(t)
	h := srv.Handler()
	var pluginCalls atomic.Int32
	site, _ := testkit.CreateConnectedSite(t, svc, "nodejs", testkit.NewScanReconHandler(
		nil,
		func(ctx context.Context, call testkit.ReconCall) map[string]any {
			pluginCalls.Add(1)
			return testkit.DefaultReconResponder(ctx, call)
		},
	))

	// Valid wire binding + OPSEC header propagation + OPSEC runtime toggle.
	rec := doWebAPIRequest(h, token, http.MethodPost, "/api/sites/"+site.ID+"/recon/smb-probe", `{"host":"127.0.0.1","timeout_ms":500}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"SMB 3.1.1"`) {
		t.Fatalf("smb-probe status=%d body=%s", rec.Code, rec.Body.String())
	}
	assertWebAPIOpsecHeaders(t, rec, opsec.OperationSMBProbe)

	if r := doWebAPIRequest(h, token, http.MethodPut, "/api/opsec", `{"enabled":false}`); r.Code != http.StatusOK {
		t.Fatalf("disable opsec status=%d", r.Code)
	}
	rec = doWebAPIRequest(h, token, http.MethodPost, "/api/sites/"+site.ID+"/recon/dns-query", `{"name":"a.example","record_type":"A"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("dns-query status=%d body=%s", rec.Code, rec.Body.String())
	}
	assertWebAPIOpsecHeaders(t, rec, "")
	_ = doWebAPIRequest(h, token, http.MethodPut, "/api/opsec", `{"enabled":true}`)

	// Pre-execution rejections must not invoke remote plugin or attach OPSEC execution headers.
	before := pluginCalls.Load()
	assertWebAPIErrorCode(t, doWebAPIRequest(h, token, http.MethodPost, "/api/sites/"+site.ID+"/recon/tcp-probe", "{"), http.StatusBadRequest, "invalid_input")
	assertWebAPIErrorCode(t, doWebAPIRequest(h, token, http.MethodPost, "/api/sites/"+site.ID+"/recon/icmp-probe", `{}`), http.StatusBadRequest, "invalid_host")
	assertWebAPIErrorCode(t, doWebAPIRequest(h, token, http.MethodPost, "/api/sites/missing/recon/icmp-probe", `{"host":"127.0.0.1"}`), http.StatusNotFound, "not_found")

	if _, err := svc.ArchiveSite(context.Background(), site.ID); err != nil {
		t.Fatalf("ArchiveSite: %v", err)
	}
	archivedRec := doWebAPIRequest(h, token, http.MethodPost, "/api/sites/"+site.ID+"/recon/icmp-probe", `{"host":"127.0.0.1"}`)
	assertWebAPIErrorCode(t, archivedRec, http.StatusConflict, "site_archived")
	assertWebAPIOpsecHeaders(t, archivedRec, "")
	_, _ = svc.UnarchiveSite(context.Background(), site.ID)

	rawDB, err := sql.Open("sqlite", "file:"+svc.DBPath()+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	_, _ = rawDB.Exec(`PRAGMA ignore_check_constraints = ON`)
	_, _ = rawDB.Exec(`UPDATE sites SET runtime = 'ruby' WHERE id = ?`, site.ID)
	_ = rawDB.Close()
	unsupportedRec := doWebAPIRequest(h, token, http.MethodPost, "/api/sites/"+site.ID+"/recon/icmp-probe", `{"host":"127.0.0.1"}`)
	assertWebAPIErrorCode(t, unsupportedRec, http.StatusForbidden, "unsupported_runtime")
	assertWebAPIOpsecHeaders(t, unsupportedRec, "")
	if pluginCalls.Load() != before {
		t.Fatalf("rejected recon requests invoked plugin: got %d, want %d", pluginCalls.Load(), before)
	}

	// Post-execution plugin error mapping (504 timeout vs 502 bad gateway) retains OPSEC headers.
	failSite, _ := testkit.CreateConnectedSite(t, svc, "nodejs", testkit.NewScanReconHandler(
		nil,
		func(_ context.Context, call testkit.ReconCall) map[string]any {
			if call.Action == recon.ActionDNSQuery {
				return testkit.ReconErrorResponse("query_timeout", "dns timed out")
			}
			return testkit.ReconErrorResponse("connection_refused", "tcp refused")
		},
	))
	timeoutRec := doWebAPIRequest(h, token, http.MethodPost, "/api/sites/"+failSite.ID+"/recon/dns-query", `{"name":"a.example"}`)
	assertWebAPIErrorCode(t, timeoutRec, http.StatusGatewayTimeout, "query_timeout")
	assertWebAPIOpsecHeaders(t, timeoutRec, opsec.OperationDNSQuery)

	refusedRec := doWebAPIRequest(h, token, http.MethodPost, "/api/sites/"+failSite.ID+"/recon/tcp-probe", `{"host":"127.0.0.1","port":80}`)
	assertWebAPIErrorCode(t, refusedRec, http.StatusBadGateway, "connection_refused")
	assertWebAPIOpsecHeaders(t, refusedRec, opsec.OperationTCPProbe)
}
