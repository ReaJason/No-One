package webapi_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"noone/internal/app"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/sessiontest"
	"noone/internal/opsec"
	"noone/internal/portscan"
	"noone/internal/recon"
	"noone/internal/store"
)

func createWebAPIScanSite(t *testing.T, svc *app.Service, runtimeName string, handler sessiontest.Handler) *store.Site {
	t.Helper()
	ctx := context.Background()
	if handler == nil {
		handler = func(_ context.Context, _ map[string]any) map[string]any {
			return map[string]any{"status": "error", "error_code": "unexpected_plugin"}
		}
	}
	site, err := svc.CreateSite(ctx, app.CreateSiteInput{Name: "WebAPI Scan " + runtimeName, Runtime: runtimeName})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	psk, err := hex.DecodeString(site.PSKHex)
	if err != nil {
		t.Fatalf("decode PSK: %v", err)
	}
	srv, _ := sessiontest.NewServer(t, psk, handler)
	endpoint := srv.URL
	updated, err := svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &endpoint})
	if err != nil {
		t.Fatalf("UpdateSite: %v", err)
	}
	return updated
}

func newWebAPIPortScanHandler(onCall func(context.Context, string, map[string]any, []int) map[string]any) sessiontest.Handler {
	return func(ctx context.Context, request map[string]any) map[string]any {
		if ntlv.ScalarString(request["plugin_id"]) != portscan.PluginID ||
			ntlv.ScalarString(request["plugin_ver"]) != portscan.PluginVer {
			return map[string]any{"status": "error", "error_code": "unexpected_plugin"}
		}
		args, ok := request["args"].(map[string]any)
		if !ok {
			return map[string]any{"status": "error", "error_code": "invalid_args"}
		}
		ip := strings.TrimSpace(ntlv.ScalarString(args["ip"]))
		var rawPorts []byte
		switch value := args["p"].(type) {
		case []byte:
			rawPorts = value
		case string:
			rawPorts = []byte(value)
		}
		ports := portscan.UnpackPorts(rawPorts)
		return onCall(ctx, ip, args, ports)
	}
}

func newWebAPIReconHandler(onCall func(context.Context, string, map[string]any) map[string]any) sessiontest.Handler {
	return func(ctx context.Context, request map[string]any) map[string]any {
		if ntlv.ScalarString(request["plugin_id"]) != recon.PluginID ||
			ntlv.ScalarString(request["plugin_ver"]) != recon.PluginVer {
			return map[string]any{"status": "error", "error_code": "unexpected_plugin"}
		}
		args, ok := request["args"].(map[string]any)
		if !ok {
			return map[string]any{"status": "error", "error_code": "invalid_args"}
		}
		return onCall(ctx, ntlv.ScalarString(args["a"]), args)
	}
}

func webAPIPortScanSuccessHandler(ip string, args map[string]any, ports []int) map[string]any {
	if ip == "127.0.0.2" {
		return map[string]any{
			"status":      "ok",
			"runtime":     "nodejs",
			"cache_mode":  "vm_context",
			"duration_ms": int64(4),
			"data": map[string]any{
				"ok": "0", "error_code": "probe_failed", "error_message": "refused",
			},
		}
	}
	grabBanners := ntlv.ScalarString(args["gb"]) == "1"
	fingerprint := ntlv.ScalarString(args["fp"]) == "1"
	udpEnabled := ntlv.ScalarString(args["ud"]) == "1"
	openPorts := make([]int, 0, len(ports))
	for _, port := range ports {
		if port == 80 {
			openPorts = append(openPorts, port)
		}
	}
	banners := []map[string]any{}
	if grabBanners && len(openPorts) > 0 {
		bannerText := "HTTP/1.1 200 OK <script>alert(1)</script>"
		banners = append(banners, map[string]any{
			"port": 80, "banner": bannerText, "raw_hex": hex.EncodeToString([]byte(bannerText)),
			"bytes_read": len(bannerText), "duration_ms": int64(1),
		})
	}
	fingerprints := []map[string]any{}
	if fingerprint && len(openPorts) > 0 {
		fingerprints = append(fingerprints, map[string]any{
			"port": 80, "service": "http", "product": "nginx", "version": "1.25",
			"confidence": "high", "evidence": []string{"banner"},
		})
	}
	udpProbes := []map[string]any{}
	if udpEnabled {
		udpText := "<img src=x onerror=alert(2)>"
		udpProbes = append(udpProbes, map[string]any{
			"host": "127.0.0.1", "port": 53, "status": "responded",
			"sent_hex": "50494e47", "sent_bytes": 4,
			"response_hex": "010203", "response_base64": "AQID", "response_bytes": 3,
			"response_text": udpText, "source": "udp", "service": "dns", "duration_ms": int64(3),
		})
	}
	bannersRaw, _ := json.Marshal(banners)
	fingerprintsRaw, _ := json.Marshal(fingerprints)
	udpRaw, _ := json.Marshal(udpProbes)
	return map[string]any{
		"status":      "ok",
		"runtime":     "nodejs",
		"cache_mode":  "vm_context",
		"duration_ms": int64(5),
		"data": map[string]any{
			"ok": "1",
			"o":  portscan.PackPorts(openPorts),
			"n":  strconv.Itoa(len(ports)),
			"ms": "12",
			"b":  "net",
			"bn": string(bannersRaw),
			"fp": string(fingerprintsRaw),
			"ur": string(udpRaw),
		},
	}
}

func webAPIReconSuccessHandler(action string) map[string]any {
	var result any
	switch action {
	case recon.ActionDNSBulk:
		result = map[string]any{
			"record_type": "A", "server": "", "server_port": 53, "total": 2, "resolved": 2, "failed": 0,
			"duration_ms": 4,
			"results": []map[string]any{
				{"name": "a.example", "status": "ok", "answers": []map[string]any{{"name": "a.example", "type": "A", "ttl": 30, "data": "192.0.2.1"}}},
				{"name": "b.example", "status": "ok", "answers": []map[string]any{{"name": "b.example", "type": "A", "ttl": 30, "data": "192.0.2.2"}}},
			},
		}
	case recon.ActionDNSQuery:
		result = map[string]any{
			"query": "a.example", "record_type": "A", "server": "", "server_port": 53,
			"status": "noerror", "rcode": 0, "rcode_name": "NOERROR", "truncated": false, "duration_ms": 3,
			"answers": []map[string]any{{"name": "a.example", "type": "A", "ttl": 30, "data": "192.0.2.1"}},
		}
	case recon.ActionTCPProbe:
		result = map[string]any{
			"status": "connected", "reachable": true, "connected": true, "latency_ms": 2,
			"local_address": "127.0.0.1:40000", "sent_bytes": 4, "response_bytes": 4,
			"response_text": "PONG", "response_truncated": false, "duration_ms": 4,
		}
	case recon.ActionICMPProbe:
		result = map[string]any{
			"status": "reachable", "reachable": true, "method": "system_ping",
			"output": "Reply from 127.0.0.1", "output_truncated": false, "exit_code": 0,
			"latency_ms": 1, "duration_ms": 2,
		}
	case recon.ActionUDPProbe:
		result = map[string]any{
			"port": 53, "status": "responded", "sent_bytes": 4, "response_bytes": 4,
			"response_text": "PONG", "source": "udp", "service": "echo", "duration_ms": 2,
		}
	case recon.ActionSMBProbe:
		result = map[string]any{
			"status": "ok", "smb_version": "SMB 3.1.1", "dialect": "3.1.1", "dialect_id": 784,
			"smb_status_hex": "00000000", "signing_required": true, "signing_enabled": true, "duration_ms": 4,
		}
	case recon.ActionNetBIOS:
		result = map[string]any{
			"status": "ok", "name_count": 1, "netbios_name": "HOST", "workgroup": "WG",
			"mac_address": "00:11:22:33:44:55", "duration_ms": 2,
		}
	case recon.ActionOXIDProbe:
		result = map[string]any{
			"status": "ok", "endpoint": "epmapper", "interface_uuid": "e1af8308-5d1f-11c9-91a4-08002b14a0fa",
			"server_alive": true, "duration_ms": 2,
		}
	case recon.ActionMS17Probe:
		result = map[string]any{
			"status": "ok", "vulnerable": false, "access_denied": true, "nt_status_hex": "c0000022",
			"smb1_negotiated": true, "pipe_probe_sent": true, "duration_ms": 3,
		}
	default:
		return map[string]any{"status": "error", "error_code": "unexpected_action", "error_detail": action}
	}
	encoded, _ := json.Marshal(result)
	return map[string]any{
		"status":      "ok",
		"runtime":     "nodejs",
		"cache_mode":  "vm_context",
		"duration_ms": int64(6),
		"data":        map[string]any{"ok": "1", "result": string(encoded), "b": "net", "ms": "12"},
	}
}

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

func webAPIMustJSON(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	return string(raw)
}

func decodeWebAPIJSON(t *testing.T, rec *httptest.ResponseRecorder, dst any) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), dst); err != nil {
		t.Fatalf("decode response %q: %v", rec.Body.String(), err)
	}
}

func assertWebAPIErrorCode(t *testing.T, rec *httptest.ResponseRecorder, wantStatus int, wantCode string) map[string]any {
	t.Helper()
	if rec.Code != wantStatus {
		t.Fatalf("status = %d, want %d, body=%s", rec.Code, wantStatus, rec.Body.String())
	}
	var body map[string]any
	decodeWebAPIJSON(t, rec, &body)
	if body["error_code"] != wantCode {
		t.Fatalf("error_code = %v, want %s, body=%s", body["error_code"], wantCode, rec.Body.String())
	}
	return body
}

func assertWebAPINoOpsecHeaders(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if got := rec.Header().Get(opsec.HeaderOpsec); got != "" {
		t.Fatalf("unexpected %s header %q on status %d", opsec.HeaderOpsec, got, rec.Code)
	}
	if got := rec.Header().Get(opsec.HeaderOpsecOperation); got != "" {
		t.Fatalf("unexpected %s header %q on status %d", opsec.HeaderOpsecOperation, got, rec.Code)
	}
}

func assertWebAPIOpsecHeaders(t *testing.T, rec *httptest.ResponseRecorder, operation string) {
	t.Helper()
	if got := rec.Header().Get(opsec.HeaderOpsec); got != opsec.HeaderValueNoOpsec {
		t.Fatalf("%s = %q, want %q (status=%d body=%s)", opsec.HeaderOpsec, got, opsec.HeaderValueNoOpsec, rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get(opsec.HeaderOpsecOperation); got != operation {
		t.Fatalf("%s = %q, want %q (status=%d)", opsec.HeaderOpsecOperation, got, operation, rec.Code)
	}
}

func setWebAPISiteRuntimeRaw(t *testing.T, svc *app.Service, siteID, runtimeName string) {
	t.Helper()
	rawDB, err := sql.Open("sqlite", "file:"+svc.DBPath()+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	if _, err := rawDB.ExecContext(context.Background(), "PRAGMA ignore_check_constraints = ON"); err != nil {
		_ = rawDB.Close()
		t.Fatalf("disable check constraints: %v", err)
	}
	result, err := rawDB.ExecContext(context.Background(), "UPDATE sites SET runtime = ? WHERE id = ?", runtimeName, siteID)
	if err != nil {
		_ = rawDB.Close()
		t.Fatalf("update site runtime: %v", err)
	}
	if affected, _ := result.RowsAffected(); affected != 1 {
		_ = rawDB.Close()
		t.Fatalf("runtime update affected %d rows", affected)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatalf("close raw sqlite: %v", err)
	}
}

func webAPITaskTerminal(status string) bool {
	return status == store.PortScanCIDRStatusCompleted || status == store.PortScanCIDRStatusFailed ||
		status == store.PortScanCIDRStatusCancelled || status == store.PortScanCIDRStatusInterrupted
}

func waitWebAPICIDRTask(t *testing.T, h http.Handler, token, siteID, taskID string) store.PortScanCIDRTask {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		rec := doWebAPIRequest(h, token, http.MethodGet, "/api/sites/"+siteID+"/portscan/cidr/"+taskID, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET task status = %d body=%s", rec.Code, rec.Body.String())
		}
		var payload struct {
			Task store.PortScanCIDRTask `json:"task"`
		}
		decodeWebAPIJSON(t, rec, &payload)
		if webAPITaskTerminal(payload.Task.Status) {
			return payload.Task
		}
		if time.Now().After(deadline) {
			t.Fatalf("task %s did not reach terminal status, last=%+v", taskID, payload.Task)
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func waitWebAPIAppCIDRTask(t *testing.T, svc *app.Service, siteID, taskID string) *store.PortScanCIDRTask {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		task, err := svc.GetPortScanCIDRTask(context.Background(), siteID, taskID)
		if err != nil {
			t.Fatalf("GetPortScanCIDRTask: %v", err)
		}
		if webAPITaskTerminal(task.Status) {
			return task
		}
		if time.Now().After(deadline) {
			t.Fatalf("app task %s did not reach terminal status, last=%+v", taskID, task)
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func TestWebAPIPortScanEnhancedCIDRAndCancel(t *testing.T) {
	srv, svc, token := newTestServer(t)
	h := srv.Handler()
	handler := newWebAPIPortScanHandler(func(_ context.Context, ip string, args map[string]any, ports []int) map[string]any {
		return webAPIPortScanSuccessHandler(ip, args, ports)
	})
	site := createWebAPIScanSite(t, svc, "nodejs", handler)
	ctx := context.Background()

	rec := doWebAPIRequest(h, token, http.MethodPost, "/api/sites/"+site.ID+"/portscan", "{")
	assertWebAPIErrorCode(t, rec, http.StatusBadRequest, "invalid_input")
	assertWebAPINoOpsecHeaders(t, rec)

	rec = doWebAPIRequest(h, token, http.MethodPost, "/api/sites/"+site.ID+"/portscan", `{"ip":"127.0.0.1","ports":[99999]}`)
	assertWebAPIErrorCode(t, rec, http.StatusBadRequest, "invalid_ports")
	assertWebAPINoOpsecHeaders(t, rec)

	scanBody := webAPIMustJSON(t, map[string]any{
		"ip": "127.0.0.1", "ports": []int{80}, "timeout_ms": 500, "concurrency": 2,
		"grab_banners": true, "fingerprint": true,
		"udp_probe_ports": []int{53}, "udp_payload_hex": "50 49 4e 47",
		"udp_timeout_ms": 500, "banner_timeout_ms": 500,
	})
	rec = doWebAPIRequest(h, token, http.MethodPost, "/api/sites/"+site.ID+"/portscan", scanBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("enhanced scan status = %d body=%s", rec.Code, rec.Body.String())
	}
	assertWebAPIOpsecHeaders(t, rec, opsec.OperationPortScan)
	if !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("scan content type = %q", rec.Header().Get("Content-Type"))
	}
	var scanResp portscan.ScanResponse
	decodeWebAPIJSON(t, rec, &scanResp)
	if !scanResp.Enhanced || len(scanResp.OpenPorts) != 1 || scanResp.OpenPorts[0] != 80 || scanResp.Backend != "net" ||
		len(scanResp.Banners) != 1 || !strings.Contains(scanResp.Banners[0].Banner, "<script>alert(1)</script>") ||
		len(scanResp.Fingerprints) != 1 || scanResp.Fingerprints[0].Product != "nginx" ||
		len(scanResp.UDPProbes) != 1 || scanResp.UDPProbes[0].Status != "responded" ||
		scanResp.UDPProbes[0].ResponseText != "<img src=x onerror=alert(2)>" ||
		len(scanResp.RespondedUDPPorts) != 1 || scanResp.RespondedUDPPorts[0] != 53 {
		t.Fatalf("unexpected enhanced scan response: %+v", scanResp)
	}
	if scanResp.Summary.OpenCount != 1 || scanResp.Summary.CheckedCount != 1 || scanResp.Summary.BannerCount != 1 ||
		scanResp.Summary.FingerprintCount != 1 || scanResp.Summary.UDPProbeCount != 1 || scanResp.Summary.UDPRespondedCount != 1 {
		t.Fatalf("unexpected enhanced scan summary: %+v", scanResp.Summary)
	}

	rec = doWebAPIRequest(h, token, http.MethodPost, "/api/sites/"+site.ID+"/portscan/cidr", "{")
	assertWebAPIErrorCode(t, rec, http.StatusBadRequest, "invalid_input")
	assertWebAPINoOpsecHeaders(t, rec)
	rec = doWebAPIRequest(h, token, http.MethodPost, "/api/sites/"+site.ID+"/portscan/cidr", `{"cidr":"not-a-cidr","ports":[80]}`)
	assertWebAPIErrorCode(t, rec, http.StatusBadRequest, "invalid_cidr")
	assertWebAPINoOpsecHeaders(t, rec)
	rec = doWebAPIRequest(h, token, http.MethodPost, "/api/sites/"+site.ID+"/portscan/cidr", `{"cidr":"10.0.0.0/22","ports":[80]}`)
	assertWebAPIErrorCode(t, rec, http.StatusBadRequest, "cidr_too_large")
	assertWebAPINoOpsecHeaders(t, rec)
	validCIDRBody := webAPIMustJSON(t, app.PortScanCIDRRequest{CIDR: "127.0.0.1/32", Ports: []int{80}, TimeoutMS: 400, Concurrency: 2})
	rec = doWebAPIRequest(h, token, http.MethodPost, "/api/sites/missing-site/portscan/cidr", validCIDRBody)
	assertWebAPIErrorCode(t, rec, http.StatusNotFound, "not_found")
	assertWebAPINoOpsecHeaders(t, rec)
	if rec := doWebAPIRequest(h, token, http.MethodGet, "/api/sites/"+site.ID+"/portscan/cidr?limit=0", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("cidr list invalid limit status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := doWebAPIRequest(h, token, http.MethodGet, "/api/sites/missing-site/portscan/cidr", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("cidr list missing site status=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = doWebAPIRequest(h, token, http.MethodPost, "/api/sites/"+site.ID+"/portscan/cidr", validCIDRBody)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("start cidr status = %d body=%s", rec.Code, rec.Body.String())
	}
	assertWebAPIOpsecHeaders(t, rec, opsec.OperationPortScan)
	var started struct {
		Task store.PortScanCIDRTask `json:"task"`
	}
	decodeWebAPIJSON(t, rec, &started)
	if started.Task.ID == "" || started.Task.SiteID != site.ID || started.Task.CIDR != "127.0.0.1/32" {
		t.Fatalf("unexpected started task: %+v", started.Task)
	}
	completed := waitWebAPICIDRTask(t, h, token, site.ID, started.Task.ID)
	if completed.Status != store.PortScanCIDRStatusCompleted || completed.HistoryEntryID == "" ||
		completed.HostCount != 1 || completed.CompletedHosts != 1 || completed.OpenHostCount != 1 ||
		completed.OpenPortCount != 1 || completed.TotalPorts != 1 {
		t.Fatalf("unexpected completed cidr task: %+v", completed)
	}
	var results []app.PortScanCIDRHostResult
	if err := json.Unmarshal(completed.Results, &results); err != nil || len(results) != 1 ||
		results[0].Host != "127.0.0.1" || results[0].Status != "ok" ||
		results[0].OpenCount != 1 || len(results[0].OpenPorts) != 1 || results[0].OpenPorts[0] != 80 ||
		results[0].Response == nil {
		t.Fatalf("unexpected cidr results=%s err=%v", string(completed.Results), err)
	}
	rec = doWebAPIRequest(h, token, http.MethodGet, "/api/sites/"+site.ID+"/portscan/cidr?limit=10", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list cidr tasks status=%d body=%s", rec.Code, rec.Body.String())
	}
	var listed struct {
		Tasks []store.PortScanCIDRTask `json:"tasks"`
	}
	decodeWebAPIJSON(t, rec, &listed)
	if len(listed.Tasks) != 1 || listed.Tasks[0].ID != completed.ID {
		t.Fatalf("unexpected cidr task list: %+v", listed.Tasks)
	}
	if rec := doWebAPIRequest(h, token, http.MethodGet, "/api/sites/"+site.ID+"/portscan/cidr/missing-task", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("get missing cidr task status=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = doWebAPIRequest(h, token, http.MethodPost, "/api/sites/"+site.ID+"/portscan/cidr/"+completed.ID+"/cancel", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel completed task status=%d body=%s", rec.Code, rec.Body.String())
	}
	assertWebAPIOpsecHeaders(t, rec, opsec.OperationPortScan)
	var cancelledTerminal struct {
		Task store.PortScanCIDRTask `json:"task"`
	}
	decodeWebAPIJSON(t, rec, &cancelledTerminal)
	if cancelledTerminal.Task.Status != store.PortScanCIDRStatusCompleted || cancelledTerminal.Task.HistoryEntryID != completed.HistoryEntryID {
		t.Fatalf("cancel completed task changed task: %+v", cancelledTerminal.Task)
	}
	rec = doWebAPIRequest(h, token, http.MethodPost, "/api/sites/"+site.ID+"/portscan/cidr/missing-task/cancel", "")
	assertWebAPIErrorCode(t, rec, http.StatusNotFound, "not_found")
	assertWebAPINoOpsecHeaders(t, rec)

	history, err := svc.ListPortScanHistory(ctx, site.ID, 20)
	if err != nil || len(history) != 2 {
		t.Fatalf("history len=%d err=%v, want 2", len(history), err)
	}

	startedBlock := make(chan struct{})
	var once sync.Once
	blockingHandler := newWebAPIPortScanHandler(func(rctx context.Context, _ string, _ map[string]any, _ []int) map[string]any {
		once.Do(func() { close(startedBlock) })
		<-rctx.Done()
		return map[string]any{"status": "error", "error_code": "request_cancelled", "error_detail": "cancelled"}
	})
	blockSite := createWebAPIScanSite(t, svc, "nodejs", blockingHandler)
	rec = doWebAPIRequest(h, token, http.MethodPost, "/api/sites/"+blockSite.ID+"/portscan/cidr", validCIDRBody)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("start blocking cidr status=%d body=%s", rec.Code, rec.Body.String())
	}
	assertWebAPIOpsecHeaders(t, rec, opsec.OperationPortScan)
	var blockingStarted struct {
		Task store.PortScanCIDRTask `json:"task"`
	}
	decodeWebAPIJSON(t, rec, &blockingStarted)
	select {
	case <-startedBlock:
	case <-time.After(4 * time.Second):
		t.Fatal("blocking portscan handler was not invoked")
	}
	rec = doWebAPIRequest(h, token, http.MethodPost, "/api/sites/"+blockSite.ID+"/portscan/cidr/"+blockingStarted.Task.ID+"/cancel", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel running task status=%d body=%s", rec.Code, rec.Body.String())
	}
	assertWebAPIOpsecHeaders(t, rec, opsec.OperationPortScan)
	var cancelledRunning struct {
		Task store.PortScanCIDRTask `json:"task"`
	}
	decodeWebAPIJSON(t, rec, &cancelledRunning)
	if cancelledRunning.Task.Status != store.PortScanCIDRStatusCancelled ||
		cancelledRunning.Task.ErrorMessage != "cancelled by request" ||
		cancelledRunning.Task.HistoryEntryID == "" || cancelledRunning.Task.FinishedAt == "" {
		t.Fatalf("unexpected cancelled running task: %+v", cancelledRunning.Task)
	}
	cancelledTask := waitWebAPICIDRTask(t, h, token, blockSite.ID, blockingStarted.Task.ID)
	if cancelledTask.Status != store.PortScanCIDRStatusCancelled || cancelledTask.HistoryEntryID != cancelledRunning.Task.HistoryEntryID {
		t.Fatalf("GET cancelled task mismatch: %+v", cancelledTask)
	}
	cancelHistory, err := svc.ListPortScanHistoryFiltered(ctx, blockSite.ID, store.PortScanHistoryFilter{TaskID: blockingStarted.Task.ID})
	if err != nil || len(cancelHistory) != 1 || cancelHistory[0].ErrorMessage != "cancelled by request" {
		t.Fatalf("cancel history = %+v err=%v", cancelHistory, err)
	}
}

func TestWebAPIPortScanHistoryFiltersAndExports(t *testing.T) {
	srv, svc, token := newTestServer(t)
	h := srv.Handler()
	handler := newWebAPIPortScanHandler(func(_ context.Context, ip string, args map[string]any, ports []int) map[string]any {
		return webAPIPortScanSuccessHandler(ip, args, ports)
	})
	site := createWebAPIScanSite(t, svc, "nodejs", handler)
	ctx := context.Background()

	_, err := svc.ScanPorts(ctx, app.AdminActor(), site.ID, portscan.ScanRequest{
		IP: "127.0.0.1", Ports: []int{80}, TimeoutMS: 500, Concurrency: 2,
		GrabBanners: true, Fingerprint: true,
		UDPProbePorts: []int{53}, UDPPayloadHex: "50 49 4e 47",
		UDPTimeoutMS: 500, BannerTimeoutMS: 500,
	})
	if err != nil {
		t.Fatalf("seed enhanced scan: %v", err)
	}
	_, err = svc.ScanPorts(ctx, app.AdminActor(), site.ID, portscan.ScanRequest{
		IP: "127.0.0.2", Ports: []int{80}, TimeoutMS: 500,
	})
	if psErr, ok := errors.AsType[*portscan.Error](err); !ok || psErr.Code != "probe_failed" {
		t.Fatalf("seed failed scan err=%v", err)
	}
	createdCIDR, err := svc.StartPortScanCIDRTask(ctx, app.AdminActor(), site.ID, app.PortScanCIDRRequest{
		CIDR: "127.0.0.1/32", Ports: []int{80}, TimeoutMS: 400, Concurrency: 2,
	})
	if err != nil {
		t.Fatalf("seed cidr task: %v", err)
	}
	completedCIDR := waitWebAPIAppCIDRTask(t, svc, site.ID, createdCIDR.ID)
	if completedCIDR.Status != store.PortScanCIDRStatusCompleted || completedCIDR.HistoryEntryID == "" {
		t.Fatalf("seeded cidr task not completed: %+v", completedCIDR)
	}
	allHistory, err := svc.ListPortScanHistory(ctx, site.ID, 20)
	if err != nil || len(allHistory) != 3 {
		t.Fatalf("seeded history len=%d err=%v, want 3", len(allHistory), err)
	}
	var enhancedID, failedID, cidrID string
	for _, entry := range allHistory {
		switch {
		case entry.TaskID != "":
			cidrID = entry.ID
		case entry.Enhanced:
			enhancedID = entry.ID
		case entry.ErrorMessage != "":
			failedID = entry.ID
		}
	}
	if enhancedID == "" || failedID == "" || cidrID == "" || completedCIDR.HistoryEntryID != cidrID {
		t.Fatalf("unable to classify seeded history entries: %+v", allHistory)
	}

	type historyListResponse struct {
		Entries []store.PortScanHistoryEntry `json:"entries"`
	}
	listQuery := func(query string) []store.PortScanHistoryEntry {
		t.Helper()
		rec := doWebAPIRequest(h, token, http.MethodGet, "/api/sites/"+site.ID+"/portscan/history"+query, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET history%s status=%d body=%s", query, rec.Code, rec.Body.String())
		}
		var payload historyListResponse
		decodeWebAPIJSON(t, rec, &payload)
		return payload.Entries
	}
	todayUTC := time.Now().UTC().Format("2006-01-02")
	todayOffset := time.Now().In(time.FixedZone("UTC+8", 8*60*60)).Format("2006-01-02")
	filterCases := []struct {
		name  string
		query string
		want  []string
	}{
		{"all", "", []string{enhancedID, failedID, cidrID}},
		{"all aliases", "?status=all&mode=all", []string{enhancedID, failedID, cidrID}},
		{"success", "?status=success", []string{enhancedID, cidrID}},
		{"ok alias", "?status=ok", []string{enhancedID, cidrID}},
		{"error", "?status=error", []string{failedID}},
		{"failed alias", "?status=failed", []string{failedID}},
		{"cidr mode", "?mode=cidr", []string{cidrID}},
		{"task mode", "?mode=task", []string{cidrID}},
		{"single mode", "?mode=single", []string{enhancedID, failedID}},
		{"host mode", "?mode=host", []string{enhancedID, failedID}},
		{"enhanced mode", "?mode=enhanced", []string{enhancedID}},
		{"basic mode", "?mode=basic", []string{failedID, cidrID}},
		{"query target", "?q=127.0.0.2", []string{failedID}},
		{"query alias", "?query=127.0.0.2", []string{failedID}},
		{"query id", "?q=" + enhancedID, []string{enhancedID}},
		{"query task id", "?q=" + createdCIDR.ID, []string{cidrID}},
		{"task id", "?task_id=" + createdCIDR.ID, []string{cidrID}},
		{"from to same day", "?from=" + todayUTC + "&to=" + todayUTC, []string{enhancedID, failedID, cidrID}},
		{"from offset", "?from=" + todayOffset + "T00:00:00%2B08:00&to=" + todayOffset + "T23:59:59%2B08:00", []string{enhancedID, failedID, cidrID}},
		{"since until alias", "?since=" + todayUTC + "&until=" + todayUTC, []string{enhancedID, failedID, cidrID}},
		{"future range", "?from=2099-01-01", []string{}},
	}
	for _, tc := range filterCases {
		t.Run("filter "+tc.name, func(t *testing.T) {
			entries := listQuery(tc.query)
			if len(entries) != len(tc.want) {
				t.Fatalf("query %s returned %d entries, want %d (%+v)", tc.query, len(entries), len(tc.want), entries)
			}
			seen := map[string]bool{}
			for _, entry := range entries {
				seen[entry.ID] = true
			}
			for _, id := range tc.want {
				if !seen[id] {
					t.Fatalf("query %s missing entry %s", tc.query, id)
				}
			}
		})
	}
	pagedFirst := listQuery("?limit=1&offset=0")
	pagedSecond := listQuery("?limit=1&offset=1")
	pagedLast := listQuery("?limit=2&offset=2")
	if len(pagedFirst) != 1 || len(pagedSecond) != 1 || len(pagedLast) != 1 ||
		pagedFirst[0].ID == pagedSecond[0].ID || pagedSecond[0].ID == pagedLast[0].ID {
		t.Fatalf("pagination mismatch first=%+v second=%+v last=%+v", pagedFirst, pagedSecond, pagedLast)
	}
	invalidQueryCases := []string{
		"?limit=0", "?limit=abc", "?offset=-1", "?offset=x", "?status=bogus", "?mode=bogus",
		"?from=bad-date", "?to=bad-date", "?from=2026-02-02&to=2026-02-01",
	}
	for _, query := range invalidQueryCases {
		t.Run("invalid query "+query, func(t *testing.T) {
			rec := doWebAPIRequest(h, token, http.MethodGet, "/api/sites/"+site.ID+"/portscan/history"+query, "")
			assertWebAPIErrorCode(t, rec, http.StatusBadRequest, "invalid_input")
		})
	}
	if rec := doWebAPIRequest(h, token, http.MethodGet, "/api/sites/missing-site/portscan/history", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("history missing site status=%d body=%s", rec.Code, rec.Body.String())
	}

	rec := doWebAPIRequest(h, token, http.MethodGet, "/api/sites/"+site.ID+"/portscan/history/"+enhancedID, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("get history entry status=%d body=%s", rec.Code, rec.Body.String())
	}
	var detail struct {
		Entry store.PortScanHistoryEntry `json:"entry"`
	}
	decodeWebAPIJSON(t, rec, &detail)
	var detailResponse portscan.ScanResponse
	if detail.Entry.ID != enhancedID || !detail.Entry.Enhanced || detail.Entry.BannerCount != 1 ||
		len(detail.Entry.Response) == 0 || json.Unmarshal(detail.Entry.Response, &detailResponse) != nil ||
		len(detailResponse.Banners) != 1 || !strings.Contains(detailResponse.Banners[0].Banner, "<script>alert(1)</script>") {
		t.Fatalf("unexpected history detail: %+v", detail.Entry)
	}
	if rec := doWebAPIRequest(h, token, http.MethodGet, "/api/sites/"+site.ID+"/portscan/history/missing-entry", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("get missing history entry status=%d body=%s", rec.Code, rec.Body.String())
	}

	exportJSON := doWebAPIRequest(h, token, http.MethodGet, "/api/sites/"+site.ID+"/portscan/history/export?format=json&mode=enhanced", "")
	if exportJSON.Code != http.StatusOK {
		t.Fatalf("export json status=%d body=%s", exportJSON.Code, exportJSON.Body.String())
	}
	if exportJSON.Header().Get("Content-Type") != "application/json; charset=utf-8" ||
		exportJSON.Header().Get("X-Export-Count") != "1" ||
		!strings.Contains(exportJSON.Header().Get("Content-Disposition"), `attachment; filename="portscan-history-`+site.ID+`-`) ||
		!strings.Contains(exportJSON.Header().Get("Content-Disposition"), `.json"`) ||
		exportJSON.Header().Get("Access-Control-Expose-Headers") != "Content-Disposition, X-Export-Count" {
		t.Fatalf("unexpected json export headers: %v", exportJSON.Header())
	}
	var jsonDoc struct {
		SiteID  string         `json:"site_id"`
		Count   int            `json:"count"`
		Filter  map[string]any `json:"filter"`
		Entries []struct {
			ID string `json:"id"`
		} `json:"entries"`
	}
	decodeWebAPIJSON(t, exportJSON, &jsonDoc)
	if jsonDoc.SiteID != site.ID || jsonDoc.Count != 1 || len(jsonDoc.Entries) != 1 ||
		jsonDoc.Entries[0].ID != enhancedID || jsonDoc.Filter["mode"] != "enhanced" {
		t.Fatalf("unexpected json export document: %+v", jsonDoc)
	}
	exportDefault := doWebAPIRequest(h, token, http.MethodGet, "/api/sites/"+site.ID+"/portscan/history/export", "")
	if exportDefault.Code != http.StatusOK || exportDefault.Header().Get("X-Export-Count") != "3" ||
		exportDefault.Header().Get("Content-Type") != "application/json; charset=utf-8" {
		t.Fatalf("default export status=%d headers=%v body=%s", exportDefault.Code, exportDefault.Header(), exportDefault.Body.String())
	}
	decodeWebAPIJSON(t, exportDefault, &jsonDoc)
	limitValue, ok := jsonDoc.Filter["limit"].(float64)
	if !ok {
		t.Fatalf("filter limit = %#v, want float64", jsonDoc.Filter["limit"])
	}
	if jsonDoc.Count != 3 || len(jsonDoc.Entries) != 3 || limitValue != float64(store.DefaultPortScanHistoryLimit) {
		t.Fatalf("unexpected default export document: %+v", jsonDoc)
	}

	exportCSV := doWebAPIRequest(h, token, http.MethodGet, "/api/sites/"+site.ID+"/portscan/history/export?format=csv", "")
	if exportCSV.Code != http.StatusOK || exportCSV.Header().Get("Content-Type") != "text/csv; charset=utf-8" ||
		exportCSV.Header().Get("X-Export-Count") != "3" ||
		!strings.Contains(exportCSV.Header().Get("Content-Disposition"), `.csv"`) {
		t.Fatalf("csv export status=%d headers=%v body=%s", exportCSV.Code, exportCSV.Header(), exportCSV.Body.String())
	}
	csvRecords, err := csv.NewReader(bytes.NewReader(exportCSV.Body.Bytes())).ReadAll()
	if err != nil || len(csvRecords) != 4 || len(csvRecords[0]) != 21 {
		t.Fatalf("unexpected csv export rows=%d err=%v", len(csvRecords), err)
	}
	csvByID := map[string][]string{}
	for _, row := range csvRecords[1:] {
		if len(row) != 21 {
			t.Fatalf("csv row %q has %d cols", row[0], len(row))
		}
		csvByID[row[0]] = row
	}
	enhancedRow := csvByID[enhancedID]
	var csvResponse portscan.ScanResponse
	if len(enhancedRow) < 21 || enhancedRow[6] != "success" || enhancedRow[14] != "true" ||
		enhancedRow[15] != "1" || enhancedRow[16] != "1" || enhancedRow[17] != "1" || enhancedRow[18] != "1" ||
		!json.Valid([]byte(enhancedRow[20])) || json.Unmarshal([]byte(enhancedRow[20]), &csvResponse) != nil ||
		len(csvResponse.Banners) != 1 || !strings.Contains(csvResponse.Banners[0].Banner, "<script>alert(1)</script>") {
		t.Fatalf("unexpected enhanced csv row: %#v", enhancedRow)
	}
	failedRow := csvByID[failedID]
	if len(failedRow) < 21 || failedRow[6] != "error" || failedRow[14] != "false" ||
		failedRow[19] != "probe_failed: refused" {
		t.Fatalf("unexpected failed csv row: %#v", failedRow)
	}
	cidrRow := csvByID[cidrID]
	if len(cidrRow) < 21 || cidrRow[6] != "success" || cidrRow[5] != createdCIDR.ID || cidrRow[4] != "127.0.0.1/32" {
		t.Fatalf("unexpected cidr csv row: %#v", cidrRow)
	}
	exportCSVError := doWebAPIRequest(h, token, http.MethodGet, "/api/sites/"+site.ID+"/portscan/history/export?format=csv&status=error", "")
	if exportCSVError.Code != http.StatusOK || exportCSVError.Header().Get("X-Export-Count") != "1" {
		t.Fatalf("error csv export status=%d headers=%v", exportCSVError.Code, exportCSVError.Header())
	}
	errorCSVRecords, err := csv.NewReader(bytes.NewReader(exportCSVError.Body.Bytes())).ReadAll()
	if err != nil || len(errorCSVRecords) != 2 || errorCSVRecords[1][0] != failedID {
		t.Fatalf("unexpected error csv export records=%v err=%v", errorCSVRecords, err)
	}

	exportHTML := doWebAPIRequest(h, token, http.MethodGet, "/api/sites/"+site.ID+"/portscan/history/export?format=html", "")
	if exportHTML.Code != http.StatusOK || exportHTML.Header().Get("Content-Type") != "text/html; charset=utf-8" ||
		exportHTML.Header().Get("X-Export-Count") != "3" ||
		!strings.Contains(exportHTML.Header().Get("Content-Disposition"), `.html"`) {
		t.Fatalf("html export status=%d headers=%v", exportHTML.Code, exportHTML.Header())
	}
	htmlBody := exportHTML.Body.String()
	if !strings.Contains(htmlBody, "Port Scan History Report") || !strings.Contains(htmlBody, "Entries: 3") ||
		!strings.Contains(htmlBody, "CIDR Summary") || !strings.Contains(htmlBody, "Host Results") ||
		!strings.Contains(htmlBody, "TCP Banners") || !strings.Contains(htmlBody, "Service Fingerprints") ||
		!strings.Contains(htmlBody, "UDP Probes") {
		t.Fatalf("html export missing expected sections")
	}
	if !strings.Contains(htmlBody, "&lt;script&gt;alert(1)&lt;/script&gt;") ||
		!strings.Contains(htmlBody, "&lt;img src=x onerror=alert(2)&gt;") {
		t.Fatalf("html export missing escaped dynamic content")
	}
	if strings.Contains(htmlBody, "<script>alert(1)</script>") || strings.Contains(htmlBody, "<img src=x") {
		t.Fatalf("html export contains unescaped dynamic markup")
	}
	for _, id := range []string{enhancedID, failedID, cidrID} {
		if !strings.Contains(htmlBody, `id="`+id+`"`) {
			t.Fatalf("html export missing section for %s", id)
		}
	}

	rec = doWebAPIRequest(h, token, http.MethodGet, "/api/sites/"+site.ID+"/portscan/history/export?format=xml", "")
	assertWebAPIErrorCode(t, rec, http.StatusBadRequest, "invalid_input")
	rec = doWebAPIRequest(h, token, http.MethodGet, "/api/sites/"+site.ID+"/portscan/history/export?limit=0", "")
	assertWebAPIErrorCode(t, rec, http.StatusBadRequest, "invalid_input")

	singleJSON := doWebAPIRequest(h, token, http.MethodGet, "/api/sites/"+site.ID+"/portscan/history/"+enhancedID+"/export?format=json", "")
	if singleJSON.Code != http.StatusOK || singleJSON.Header().Get("X-Export-Count") != "1" ||
		!strings.Contains(singleJSON.Header().Get("Content-Disposition"), `filename="portscan-report-`+enhancedID+`-`) ||
		!strings.Contains(singleJSON.Header().Get("Content-Disposition"), `.json"`) {
		t.Fatalf("single json export status=%d headers=%v body=%s", singleJSON.Code, singleJSON.Header(), singleJSON.Body.String())
	}
	var singleEntry store.PortScanHistoryEntry
	decodeWebAPIJSON(t, singleJSON, &singleEntry)
	if singleEntry.ID != enhancedID || !singleEntry.Enhanced || singleEntry.BannerCount != 1 {
		t.Fatalf("unexpected single json export entry: %+v", singleEntry)
	}
	singleCSV := doWebAPIRequest(h, token, http.MethodGet, "/api/sites/"+site.ID+"/portscan/history/"+enhancedID+"/export?format=csv", "")
	if singleCSV.Code != http.StatusOK || singleCSV.Header().Get("X-Export-Count") != "1" {
		t.Fatalf("single csv export status=%d headers=%v", singleCSV.Code, singleCSV.Header())
	}
	singleCSVRecords, err := csv.NewReader(bytes.NewReader(singleCSV.Body.Bytes())).ReadAll()
	if err != nil || len(singleCSVRecords) != 2 || singleCSVRecords[1][0] != enhancedID {
		t.Fatalf("unexpected single csv export records=%v err=%v", singleCSVRecords, err)
	}
	singleHTML := doWebAPIRequest(h, token, http.MethodGet, "/api/sites/"+site.ID+"/portscan/history/"+enhancedID+"/export?format=html", "")
	if singleHTML.Code != http.StatusOK || singleHTML.Header().Get("X-Export-Count") != "1" ||
		!strings.Contains(singleHTML.Body.String(), "Entries: 1") ||
		!strings.Contains(singleHTML.Body.String(), "&lt;script&gt;alert(1)&lt;/script&gt;") ||
		strings.Contains(singleHTML.Body.String(), "<script>alert(1)</script>") {
		t.Fatalf("unexpected single html export status=%d body=%s", singleHTML.Code, singleHTML.Body.String())
	}
	rec = doWebAPIRequest(h, token, http.MethodGet, "/api/sites/"+site.ID+"/portscan/history/"+enhancedID+"/export?format=xml", "")
	assertWebAPIErrorCode(t, rec, http.StatusBadRequest, "invalid_input")
	rec = doWebAPIRequest(h, token, http.MethodGet, "/api/sites/"+site.ID+"/portscan/history/missing-entry/export?format=json", "")
	assertWebAPIErrorCode(t, rec, http.StatusNotFound, "not_found")
	rec = doWebAPIRequest(h, token, http.MethodGet, "/api/sites/missing-site/portscan/history/export?format=json", "")
	assertWebAPIErrorCode(t, rec, http.StatusNotFound, "not_found")

	exportActivities, err := svc.ListActivityFiltered(ctx, store.ActivityFilter{
		Action: "portscan.history.export", Limit: 100,
	})
	if err != nil {
		t.Fatalf("list export activities: %v", err)
	}
	okCount := 0
	failedCount := 0
	failedEntryExportCount := 0
	missingSiteExportCount := 0
	for _, item := range exportActivities {
		if item.Decision != "allow" || item.Details == nil {
			t.Fatalf("unexpected export activity: %+v", item)
		}
		if item.ResultCode == "ok" {
			okCount++
			if item.Details.Result["format"] == nil || item.Details.Result["filename"] == nil ||
				item.Details.Result["exported_count"] == nil ||
				!strings.Contains(item.Details.Summary, "Exported ") {
				t.Fatalf("unexpected success export activity details: %+v", item.Details)
			}
			continue
		}
		failedCount++
		if item.ResultCode != "error" || item.Details.Summary != "Port scan history export failed" ||
			item.Details.Result["error_message"] == nil {
			t.Fatalf("unexpected failed export activity: %+v details=%+v", item, item.Details)
		}
		if item.TargetPath == "missing-entry" {
			failedEntryExportCount++
		}
		if item.TargetSiteID == "missing-site" {
			missingSiteExportCount++
		}
	}
	if okCount != 8 || failedCount != 5 || failedEntryExportCount != 1 || missingSiteExportCount != 1 {
		t.Fatalf("export activity counts ok=%d failed=%d missingEntry=%d missingSite=%d total=%d",
			okCount, failedCount, failedEntryExportCount, missingSiteExportCount, len(exportActivities))
	}
}

func TestWebAPIReconNineEndpointsOpsHeadersAndErrors(t *testing.T) {
	srv, svc, token := newTestServer(t)
	h := srv.Handler()
	var mu sync.Mutex
	calls := make([]string, 0, 16)
	successHandler := newWebAPIReconHandler(func(_ context.Context, action string, _ map[string]any) map[string]any {
		mu.Lock()
		calls = append(calls, action)
		mu.Unlock()
		return webAPIReconSuccessHandler(action)
	})
	site := createWebAPIScanSite(t, svc, "nodejs", successHandler)

	cases := []struct {
		name       string
		path       string
		body       string
		action     string
		opID       string
		checkField string
		checkValue any
	}{
		{
			"dns bulk", "/recon/dns-bulk", `{"names":["a.example","b.example"],"record_type":"A","concurrency":2}`,
			recon.ActionDNSBulk, opsec.OperationDNSBulk, "resolved", float64(2),
		},
		{
			"dns query", "/recon/dns-query", `{"name":"a.example","record_type":"A"}`,
			recon.ActionDNSQuery, opsec.OperationDNSQuery, "status", "noerror",
		},
		{
			"tcp probe", "/recon/tcp-probe", `{"host":"127.0.0.1","port":80,"payload_text":"PING"}`,
			recon.ActionTCPProbe, opsec.OperationTCPProbe, "status", "connected",
		},
		{
			"icmp probe", "/recon/icmp-probe", `{"host":"127.0.0.1","timeout_ms":500}`,
			recon.ActionICMPProbe, opsec.OperationICMPProbe, "status", "reachable",
		},
		{
			"udp probe", "/recon/udp-probe", `{"host":"127.0.0.1","port":53,"payload_text":"PING"}`,
			recon.ActionUDPProbe, opsec.OperationUDPProbe, "status", "responded",
		},
		{
			"smb probe", "/recon/smb-probe", `{"host":"127.0.0.1","timeout_ms":500}`,
			recon.ActionSMBProbe, opsec.OperationSMBProbe, "smb_version", "SMB 3.1.1",
		},
		{
			"netbios probe", "/recon/netbios-probe", `{"host":"127.0.0.1","timeout_ms":500}`,
			recon.ActionNetBIOS, opsec.OperationNetBIOSProbe, "netbios_name", "HOST",
		},
		{
			"oxid probe", "/recon/oxid-probe", `{"host":"127.0.0.1","timeout_ms":500}`,
			recon.ActionOXIDProbe, opsec.OperationOXIDProbe, "endpoint", "epmapper",
		},
		{
			"ms17 probe", "/recon/ms17-probe", `{"host":"127.0.0.1","timeout_ms":500}`,
			recon.ActionMS17Probe, opsec.OperationMS17Probe, "access_denied", true,
		},
	}
	for _, tc := range cases {
		rec := doWebAPIRequest(h, token, http.MethodPost, "/api/sites/"+site.ID+tc.path, tc.body)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status=%d body=%s", tc.name, rec.Code, rec.Body.String())
		}
		assertWebAPIOpsecHeaders(t, rec, tc.opID)
		if !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
			t.Fatalf("%s content type=%q", tc.name, rec.Header().Get("Content-Type"))
		}
		var body map[string]any
		decodeWebAPIJSON(t, rec, &body)
		if body["action"] != tc.action || body["backend"] != "net" || body[tc.checkField] != tc.checkValue {
			t.Fatalf("%s unexpected response: %s", tc.name, rec.Body.String())
		}
	}
	mu.Lock()
	if len(calls) != len(cases) {
		mu.Unlock()
		t.Fatalf("plugin calls=%d, want %d", len(calls), len(cases))
	}
	for i, tc := range cases {
		if calls[i] != tc.action {
			mu.Unlock()
			t.Fatalf("plugin call[%d]=%s, want %s", i, calls[i], tc.action)
		}
	}
	mu.Unlock()

	for _, tc := range cases {
		rec := doWebAPIRequest(h, token, http.MethodPost, "/api/sites/"+site.ID+tc.path, "{")
		assertWebAPIErrorCode(t, rec, http.StatusBadRequest, "invalid_input")
		assertWebAPINoOpsecHeaders(t, rec)
	}
	invalidInputCases := []struct {
		path string
		body string
		code string
	}{
		{"/recon/dns-bulk", `{"names":[]}`, "invalid_names"},
		{"/recon/dns-bulk", `{"names":["a.example"],"record_type":"BOGUS"}`, "invalid_record_type"},
		{"/recon/dns-query", `{"name":""}`, "invalid_name"},
		{"/recon/dns-query", `{"name":"a.example","server":"bad server"}`, "invalid_server"},
		{"/recon/dns-query", `{"name":"a.example","resolver_mode":"system","server":"8.8.8.8"}`, "invalid_resolver_mode"},
		{"/recon/tcp-probe", `{"host":"127.0.0.1"}`, "invalid_port"},
		{"/recon/tcp-probe", `{"host":"127.0.0.1","port":80,"payload_hex":"zz"}`, "invalid_payload"},
		{"/recon/icmp-probe", `{}`, "invalid_host"},
		{"/recon/udp-probe", `{"host":"127.0.0.1"}`, "invalid_port"},
		{"/recon/udp-probe", `{"host":"127.0.0.1","port":53,"payload_hex":"zz"}`, "invalid_payload"},
		{"/recon/smb-probe", `{}`, "invalid_host"},
		{"/recon/netbios-probe", `{}`, "invalid_host"},
		{"/recon/oxid-probe", `{}`, "invalid_host"},
		{"/recon/ms17-probe", `{"host":"127.0.0.1","port":70000}`, "invalid_port"},
	}
	for _, tc := range invalidInputCases {
		rec := doWebAPIRequest(h, token, http.MethodPost, "/api/sites/"+site.ID+tc.path, tc.body)
		assertWebAPIErrorCode(t, rec, http.StatusBadRequest, tc.code)
		assertWebAPINoOpsecHeaders(t, rec)
	}
	mu.Lock()
	if len(calls) != len(cases) {
		mu.Unlock()
		t.Fatalf("rejected requests invoked plugin: calls=%d, want %d", len(calls), len(cases))
	}
	mu.Unlock()

	for _, tc := range cases {
		rec := doWebAPIRequest(h, token, http.MethodPost, "/api/sites/missing-site"+tc.path, tc.body)
		assertWebAPIErrorCode(t, rec, http.StatusNotFound, "not_found")
		assertWebAPINoOpsecHeaders(t, rec)
	}

	unsupportedSite := createWebAPIScanSite(t, svc, "nodejs", successHandler)
	setWebAPISiteRuntimeRaw(t, svc, unsupportedSite.ID, "ruby")
	for _, tc := range cases {
		rec := doWebAPIRequest(h, token, http.MethodPost, "/api/sites/"+unsupportedSite.ID+tc.path, tc.body)
		body := assertWebAPIErrorCode(t, rec, http.StatusForbidden, "unsupported_runtime")
		if msg, _ := body["error_message"].(string); !strings.Contains(msg, "ruby") {
			t.Fatalf("%s unsupported message=%q", tc.name, msg)
		}
		assertWebAPINoOpsecHeaders(t, rec)
	}
	mu.Lock()
	if len(calls) != len(cases) {
		mu.Unlock()
		t.Fatalf("unsupported runtime requests invoked plugin: calls=%d, want %d", len(calls), len(cases))
	}
	mu.Unlock()

	failureHandler := newWebAPIReconHandler(func(_ context.Context, action string, _ map[string]any) map[string]any {
		switch action {
		case recon.ActionDNSBulk:
			return map[string]any{"status": "error", "error_code": "plugin_exec_failed", "error_detail": "exec failed"}
		case recon.ActionDNSQuery:
			return map[string]any{
				"status": "ok", "runtime": "nodejs", "cache_mode": "vm_context", "duration_ms": int64(5),
				"data": map[string]any{"ok": "0", "error_code": "query_timeout", "error_message": "query timed out"},
			}
		case recon.ActionTCPProbe:
			return map[string]any{
				"status": "ok", "runtime": "nodejs", "cache_mode": "vm_context", "duration_ms": int64(5),
				"data": map[string]any{"ok": "0", "error_code": "connection_refused", "error_message": "connection refused"},
			}
		case recon.ActionICMPProbe:
			return map[string]any{
				"status": "ok", "runtime": "nodejs", "cache_mode": "vm_context", "duration_ms": int64(5),
				"data": map[string]any{"ok": "0", "error_code": "ping_failed", "error_message": "ping failed"},
			}
		case recon.ActionUDPProbe:
			return map[string]any{
				"status": "ok", "runtime": "nodejs", "cache_mode": "vm_context", "duration_ms": int64(5),
				"data": map[string]any{"ok": "0", "error_code": "dns_error", "error_message": "resolver error"},
			}
		case recon.ActionSMBProbe:
			return map[string]any{
				"status": "ok", "runtime": "nodejs", "cache_mode": "vm_context", "duration_ms": int64(5),
				"data": map[string]any{"ok": "0", "error_code": "timeout", "error_message": "smb timeout"},
			}
		case recon.ActionNetBIOS:
			return map[string]any{
				"status": "ok", "runtime": "nodejs", "cache_mode": "vm_context", "duration_ms": int64(5),
				"data": map[string]any{"ok": "0", "error_code": "scan_failed", "error_message": "nbstat failed"},
			}
		case recon.ActionOXIDProbe:
			return map[string]any{
				"status": "ok", "runtime": "nodejs", "cache_mode": "vm_context", "duration_ms": int64(5),
				"data": map[string]any{"ok": "0", "error_code": "resolve_failed", "error_message": "oxid resolve failed"},
			}
		case recon.ActionMS17Probe:
			return map[string]any{
				"status": "ok", "runtime": "nodejs", "cache_mode": "vm_context", "duration_ms": int64(5),
				"data": map[string]any{"ok": "0", "error_code": "scan_timeout", "error_message": "ms17 timeout"},
			}
		default:
			return map[string]any{"status": "error", "error_code": "unexpected_action", "error_detail": action}
		}
	})
	failureSite := createWebAPIScanSite(t, svc, "nodejs", failureHandler)
	failureCases := []struct {
		path       string
		body       string
		wantStatus int
		wantCode   string
		opID       string
	}{
		{"/recon/dns-bulk", `{"names":["a.example"]}`, http.StatusBadGateway, "plugin_exec_failed", opsec.OperationDNSBulk},
		{"/recon/dns-query", `{"name":"a.example"}`, http.StatusGatewayTimeout, "query_timeout", opsec.OperationDNSQuery},
		{"/recon/tcp-probe", `{"host":"127.0.0.1","port":80}`, http.StatusBadGateway, "connection_refused", opsec.OperationTCPProbe},
		{"/recon/icmp-probe", `{"host":"127.0.0.1"}`, http.StatusBadGateway, "ping_failed", opsec.OperationICMPProbe},
		{"/recon/udp-probe", `{"host":"127.0.0.1","port":53}`, http.StatusBadGateway, "dns_error", opsec.OperationUDPProbe},
		{"/recon/smb-probe", `{"host":"127.0.0.1","timeout_ms":500}`, http.StatusGatewayTimeout, "timeout", opsec.OperationSMBProbe},
		{"/recon/netbios-probe", `{"host":"127.0.0.1","timeout_ms":500}`, http.StatusBadGateway, "scan_failed", opsec.OperationNetBIOSProbe},
		{"/recon/oxid-probe", `{"host":"127.0.0.1","timeout_ms":500}`, http.StatusBadGateway, "resolve_failed", opsec.OperationOXIDProbe},
		{"/recon/ms17-probe", `{"host":"127.0.0.1","timeout_ms":500}`, http.StatusGatewayTimeout, "scan_timeout", opsec.OperationMS17Probe},
	}
	for _, tc := range failureCases {
		rec := doWebAPIRequest(h, token, http.MethodPost, "/api/sites/"+failureSite.ID+tc.path, tc.body)
		body := assertWebAPIErrorCode(t, rec, tc.wantStatus, tc.wantCode)
		if msg, _ := body["error_message"].(string); msg == "" {
			t.Fatalf("%s failure response missing error_message", tc.path)
		}
		assertWebAPIOpsecHeaders(t, rec, tc.opID)
	}

	rec := doWebAPIRequest(h, token, http.MethodPut, "/api/opsec", `{"enabled":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("disable opsec status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = doWebAPIRequest(h, token, http.MethodPost, "/api/sites/"+site.ID+"/recon/smb-probe", `{"host":"127.0.0.1","timeout_ms":500}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("smb probe with opsec disabled status=%d body=%s", rec.Code, rec.Body.String())
	}
	assertWebAPINoOpsecHeaders(t, rec)
	rec = doWebAPIRequest(h, token, http.MethodPut, "/api/opsec", `{"enabled":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("re-enable opsec status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = doWebAPIRequest(h, token, http.MethodPost, "/api/sites/"+site.ID+"/recon/smb-probe", `{"host":"127.0.0.1","timeout_ms":500}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("smb probe with opsec re-enabled status=%d body=%s", rec.Code, rec.Body.String())
	}
	assertWebAPIOpsecHeaders(t, rec, opsec.OperationSMBProbe)
}
