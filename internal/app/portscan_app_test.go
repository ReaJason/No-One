package app

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"noone/internal/comm/ntlv"
	"noone/internal/comm/sessiontest"
	"noone/internal/portscan"
	"noone/internal/store"
)

func openPSAppService(t *testing.T) *Service {
	t.Helper()
	svc, err := Open(Options{WorkspaceDir: t.TempDir()})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	return svc
}

func psAppNumber(t *testing.T, values map[string]any, key string) float64 {
	t.Helper()
	value, ok := values[key].(float64)
	if !ok {
		t.Fatalf("%s = %#v, want float64", key, values[key])
	}
	return value
}

func psAppString(t *testing.T, values map[string]any, key string) string {
	t.Helper()
	value, ok := values[key].(string)
	if !ok {
		t.Fatalf("%s = %#v, want string", key, values[key])
	}
	return value
}

func createPSAppSite(t *testing.T, svc *Service, runtimeName string, handler sessiontest.Handler) *store.Site {
	t.Helper()
	ctx := context.Background()
	if handler == nil {
		handler = func(_ context.Context, _ map[string]any) map[string]any {
			return map[string]any{"status": "error", "error_code": "unexpected_plugin"}
		}
	}
	site, err := svc.CreateSite(ctx, CreateSiteInput{Name: "App Scan " + runtimeName, Runtime: runtimeName})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	psk, err := hex.DecodeString(site.PSKHex)
	if err != nil {
		t.Fatalf("decode PSK: %v", err)
	}
	srv, _ := sessiontest.NewServer(t, psk, handler)
	endpoint := srv.URL
	updated, err := svc.UpdateSite(ctx, site.ID, UpdateSiteInput{Endpoint: &endpoint})
	if err != nil {
		t.Fatalf("UpdateSite: %v", err)
	}
	return updated
}

func psAppRawBytes(value any) []byte {
	switch v := value.(type) {
	case []byte:
		return v
	case string:
		return []byte(v)
	default:
		return nil
	}
}

func newPSAppPortScanHandler(onCall func(context.Context, string, map[string]any, []int) map[string]any) sessiontest.Handler {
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
		ports := portscan.UnpackPorts(psAppRawBytes(args["p"]))
		return onCall(ctx, ip, args, ports)
	}
}

func psAppScanPluginOK(openPorts []int, checked int, banners []portscan.BannerCapture, fingerprints []portscan.ServiceFingerprint, udpProbes []portscan.UDPProbeResult) map[string]any {
	if banners == nil {
		banners = []portscan.BannerCapture{}
	}
	if fingerprints == nil {
		fingerprints = []portscan.ServiceFingerprint{}
	}
	if udpProbes == nil {
		udpProbes = []portscan.UDPProbeResult{}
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
			"n":  strconv.Itoa(checked),
			"ms": "12",
			"b":  "net",
			"bn": string(bannersRaw),
			"fp": string(fingerprintsRaw),
			"ur": string(udpRaw),
		},
	}
}

func psAppScanPluginFailure(code, message string) map[string]any {
	return map[string]any{
		"status":      "ok",
		"runtime":     "nodejs",
		"cache_mode":  "vm_context",
		"duration_ms": int64(4),
		"data": map[string]any{
			"ok":            "0",
			"error_code":    code,
			"error_message": message,
		},
	}
}

func psAppArgInt(args map[string]any, key string, fallback int) int {
	raw := strings.TrimSpace(ntlv.ScalarString(args[key]))
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return value
}

func executePSAppLocalScan(ip string, args map[string]any, ports []int) map[string]any {
	grabBanners := ntlv.ScalarString(args["gb"]) == "1"
	fingerprintEnabled := ntlv.ScalarString(args["fp"]) == "1"
	udpEnabled := ntlv.ScalarString(args["ud"]) == "1"
	udpPorts := portscan.UnpackPorts(psAppRawBytes(args["up"]))
	bannerMaxBytes := psAppArgInt(args, "bb", portscan.DefaultBannerMaxBytes)
	if bannerMaxBytes <= 0 || bannerMaxBytes > 8192 {
		bannerMaxBytes = 4096
	}
	bannerTimeoutMS := psAppArgInt(args, "bt", 800)
	if bannerTimeoutMS < 100 || bannerTimeoutMS > 5000 {
		bannerTimeoutMS = 800
	}
	udpTimeoutMS := psAppArgInt(args, "ut", 800)
	if udpTimeoutMS < 100 || udpTimeoutMS > 5000 {
		udpTimeoutMS = 800
	}
	openPorts := make([]int, 0, len(ports))
	var banners []portscan.BannerCapture
	var fingerprints []portscan.ServiceFingerprint
	for _, port := range ports {
		conn, err := net.DialTimeout("tcp", net.JoinHostPort(ip, strconv.Itoa(port)), 300*time.Millisecond)
		if err != nil {
			continue
		}
		openPorts = append(openPorts, port)
		if grabBanners {
			_ = conn.SetReadDeadline(time.Now().Add(time.Duration(bannerTimeoutMS) * time.Millisecond))
			buf := make([]byte, bannerMaxBytes)
			n, readErr := conn.Read(buf)
			if n > 0 {
				raw := append([]byte(nil), buf[:n]...)
				banners = append(banners, portscan.BannerCapture{
					Port: port, Banner: string(raw), RawHex: hex.EncodeToString(raw), BytesRead: n, DurationMS: 2,
				})
			} else if readErr != nil {
				if netErr, ok := errors.AsType[net.Error](readErr); ok && netErr.Timeout() {
					banners = append(banners, portscan.BannerCapture{Port: port, ErrorCode: "banner_timeout", ErrorMessage: readErr.Error(), DurationMS: 2})
				}
			}
		}
		_ = conn.Close()
	}
	if fingerprintEnabled {
		for _, banner := range banners {
			switch {
			case strings.HasPrefix(banner.Banner, "SSH-"):
				version := ""
				fields := strings.Fields(banner.Banner)
				if len(fields) >= 1 && strings.HasPrefix(fields[0], "SSH-2.0-OpenSSH_") {
					version = strings.TrimPrefix(fields[0], "SSH-2.0-OpenSSH_")
				}
				fingerprints = append(fingerprints, portscan.ServiceFingerprint{
					Port: banner.Port, Service: "ssh", Product: "OpenSSH", Version: version, Confidence: "high", Evidence: []string{"banner"},
				})
			case strings.Contains(strings.ToUpper(banner.Banner), "HTTP/"):
				fingerprints = append(fingerprints, portscan.ServiceFingerprint{
					Port: banner.Port, Service: "http", Confidence: "medium", Evidence: []string{"banner"},
				})
			}
		}
	}
	var udpProbes []portscan.UDPProbeResult
	if udpEnabled && len(udpPorts) > 0 {
		payloadHex := strings.TrimSpace(ntlv.ScalarString(args["uh"]))
		payload, _ := hex.DecodeString(payloadHex)
		for _, port := range udpPorts {
			result := portscan.UDPProbeResult{
				Port: port, SentHex: payloadHex, SentBytes: len(payload), Source: "udp",
			}
			conn, err := net.DialTimeout("udp", net.JoinHostPort(ip, strconv.Itoa(port)), 300*time.Millisecond)
			if err != nil {
				result.Status = "error"
				result.ErrorCode = "udp_dial_failed"
				result.ErrorMessage = err.Error()
				udpProbes = append(udpProbes, result)
				continue
			}
			_ = conn.SetDeadline(time.Now().Add(time.Duration(udpTimeoutMS) * time.Millisecond))
			if _, writeErr := conn.Write(payload); writeErr != nil {
				_ = conn.Close()
				result.Status = "error"
				result.ErrorCode = "udp_send_failed"
				result.ErrorMessage = writeErr.Error()
				udpProbes = append(udpProbes, result)
				continue
			}
			buf := make([]byte, 4096)
			n, readErr := conn.Read(buf)
			_ = conn.Close()
			if readErr != nil {
				result.Status = "timeout"
				result.ErrorCode = "udp_timeout"
				result.ErrorMessage = readErr.Error()
				udpProbes = append(udpProbes, result)
				continue
			}
			response := append([]byte(nil), buf[:n]...)
			result.Status = "responded"
			result.ResponseHex = hex.EncodeToString(response)
			result.ResponseBase64 = base64.StdEncoding.EncodeToString(response)
			result.ResponseText = string(response)
			result.ResponseBytes = len(response)
			result.DurationMS = 2
			udpProbes = append(udpProbes, result)
		}
	}
	return psAppScanPluginOK(openPorts, len(ports), banners, fingerprints, udpProbes)
}

func startPSAppBannerServer(t *testing.T, banner string) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen banner: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_, _ = c.Write([]byte(banner))
			}(conn)
		}
	}()
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("unexpected tcp addr %T", ln.Addr())
	}
	return addr.Port
}

func startPSAppUDPEchoServer(t *testing.T) int {
	t.Helper()
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("listen udp echo: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	go func() {
		buf := make([]byte, 4096)
		for {
			n, remote, readErr := conn.ReadFromUDP(buf)
			if readErr != nil {
				return
			}
			_, _ = conn.WriteToUDP(append([]byte("ECHO:"), buf[:n]...), remote)
		}
	}()
	addr, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok {
		t.Fatalf("unexpected udp addr %T", conn.LocalAddr())
	}
	return addr.Port
}

func waitPSAppCIDRTaskTerminal(t *testing.T, svc *Service, siteID, taskID string) *store.PortScanCIDRTask {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for {
		task, err := svc.GetPortScanCIDRTask(context.Background(), siteID, taskID)
		if err != nil {
			t.Fatalf("GetPortScanCIDRTask(%s): %v", taskID, err)
		}
		switch task.Status {
		case store.PortScanCIDRStatusCompleted, store.PortScanCIDRStatusFailed,
			store.PortScanCIDRStatusCancelled, store.PortScanCIDRStatusInterrupted:
			return task
		}
		if time.Now().After(deadline) {
			t.Fatalf("CIDR task %s did not reach terminal status; last status=%s", taskID, task.Status)
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func findPSAppActivities(t *testing.T, svc *Service, filter store.ActivityFilter) []store.ActivityEntry {
	t.Helper()
	items, err := svc.ListActivityFiltered(context.Background(), filter)
	if err != nil {
		t.Fatalf("ListActivityFiltered(%+v): %v", filter, err)
	}
	return items
}

func filterPSAppActivitiesByResult(items []store.ActivityEntry, resultCode string) []store.ActivityEntry {
	out := make([]store.ActivityEntry, 0, len(items))
	for _, item := range items {
		if item.ResultCode == resultCode {
			out = append(out, item)
		}
	}
	return out
}

func TestAppScanPortsEnhancedRealSocketsHistoryAndActivity(t *testing.T) {
	ctx := context.Background()
	svc := openPSAppService(t)
	banner := "SSH-2.0-OpenSSH_9.6p1 Ubuntu-3ubuntu13\r\n"
	tcpPort := startPSAppBannerServer(t, banner)
	udpPort := startPSAppUDPEchoServer(t)

	capturedArgs := make(chan map[string]any, 4)
	handler := newPSAppPortScanHandler(func(_ context.Context, _ string, args map[string]any, ports []int) map[string]any {
		copied := make(map[string]any, len(args))
		maps.Copy(copied, args)
		capturedArgs <- copied
		return executePSAppLocalScan("127.0.0.1", args, ports)
	})
	site := createPSAppSite(t, svc, "nodejs", handler)

	resp, err := svc.ScanPorts(ctx, AdminActor(), site.ID, portscan.ScanRequest{
		IP:               "127.0.0.1",
		Ports:            []int{tcpPort},
		TimeoutMS:        500,
		Concurrency:      4,
		GrabBanners:      true,
		Fingerprint:      true,
		BannerTimeoutMS:  600,
		BannerMaxBytes:   1024,
		UDPProbePorts:    []int{udpPort},
		UDPPayloadHex:    "50 49 4e 47\n",
		UDPTimeoutMS:     600,
		UDPMaxBytes:      2048,
		EnhancedBudgetMS: 3000,
	})
	if err != nil {
		t.Fatalf("ScanPorts: %v", err)
	}
	args := <-capturedArgs
	if ntlv.ScalarString(args["gb"]) != "1" || ntlv.ScalarString(args["fp"]) != "1" ||
		ntlv.ScalarString(args["ud"]) != "1" || ntlv.ScalarString(args["uh"]) != "50494e47" ||
		psAppArgInt(args, "eh", 0) != 3000 || psAppArgInt(args, "bt", 0) != 600 ||
		psAppArgInt(args, "bb", 0) != 1024 || psAppArgInt(args, "ut", 0) != 600 || psAppArgInt(args, "um", 0) != 2048 {
		t.Fatalf("unexpected enhanced args: %#v", args)
	}
	if !resp.Enhanced || len(resp.OpenPorts) != 1 || resp.OpenPorts[0] != tcpPort || resp.Backend != "net" {
		t.Fatalf("unexpected base response: %+v", resp)
	}
	if len(resp.Banners) != 1 || resp.Banners[0].Port != tcpPort || resp.Banners[0].Banner != banner ||
		resp.Banners[0].RawHex != hex.EncodeToString([]byte(banner)) || resp.Banners[0].BytesRead != len(banner) {
		t.Fatalf("unexpected banners: %+v", resp.Banners)
	}
	if len(resp.Fingerprints) != 1 || resp.Fingerprints[0].Port != tcpPort || resp.Fingerprints[0].Service != "ssh" ||
		resp.Fingerprints[0].Product != "OpenSSH" || resp.Fingerprints[0].Version != "9.6p1" {
		t.Fatalf("unexpected fingerprints: %+v", resp.Fingerprints)
	}
	if len(resp.UDPProbes) != 1 || resp.UDPProbes[0].Status != "responded" || resp.UDPProbes[0].Host != "127.0.0.1" ||
		resp.UDPProbes[0].ResponseText != "ECHO:PING" || resp.UDPProbes[0].SentHex != "50494e47" ||
		resp.UDPProbes[0].ResponseHex != hex.EncodeToString([]byte("ECHO:PING")) ||
		resp.UDPProbes[0].ResponseBase64 != base64.StdEncoding.EncodeToString([]byte("ECHO:PING")) {
		t.Fatalf("unexpected udp probes: %+v", resp.UDPProbes)
	}
	if len(resp.RespondedUDPPorts) != 1 || resp.RespondedUDPPorts[0] != udpPort {
		t.Fatalf("unexpected responded udp ports: %+v", resp.RespondedUDPPorts)
	}
	if resp.Summary.OpenCount != 1 || resp.Summary.CheckedCount != 1 || resp.Summary.BannerCount != 1 ||
		resp.Summary.FingerprintCount != 1 || resp.Summary.UDPProbeCount != 1 || resp.Summary.UDPRespondedCount != 1 {
		t.Fatalf("unexpected summary: %+v", resp.Summary)
	}

	history, err := svc.ListPortScanHistory(ctx, site.ID, 10)
	if err != nil || len(history) != 1 {
		t.Fatalf("ListPortScanHistory len=%d err=%v", len(history), err)
	}
	entry := history[0]
	if entry.TargetIP != "127.0.0.1" || !entry.Enhanced || entry.OpenCount != 1 || entry.CheckedCount != 1 ||
		entry.BannerCount != 1 || entry.FingerprintCount != 1 || entry.UDPProbeCount != 1 || entry.UDPRespondedCount != 1 ||
		entry.ErrorMessage != "" || entry.IncludeCommon || entry.TargetCIDR != "" || entry.TaskID != "" {
		t.Fatalf("unexpected history entry: %+v", entry)
	}
	var storedResp portscan.ScanResponse
	if err := json.Unmarshal(entry.Response, &storedResp); err != nil {
		t.Fatalf("decode stored response: %v", err)
	}
	if !storedResp.Enhanced || len(storedResp.Banners) != 1 || storedResp.Banners[0].Banner != banner ||
		len(storedResp.UDPProbes) != 1 || storedResp.UDPProbes[0].ResponseText != "ECHO:PING" {
		t.Fatalf("unexpected stored response: %+v", storedResp)
	}

	activities := findPSAppActivities(t, svc, store.ActivityFilter{SiteID: site.ID, Action: "net.port_scan", Decision: "allow", Limit: 50})
	if len(activities) != 1 {
		t.Fatalf("net.port_scan allow activity count = %d, want 1", len(activities))
	}
	activity := activities[0]
	if activity.ResultCode != "ok" || activity.TargetPath != "127.0.0.1" || activity.Details == nil {
		t.Fatalf("unexpected scan activity: %+v", activity)
	}
	if activity.Details.Params["enhanced"] != true || activity.Details.Params["grab_banners"] != true ||
		activity.Details.Params["fingerprint"] != true || activity.Details.Params["udp_payload_hex"] != "50494e47" {
		t.Fatalf("unexpected activity params: %#v", activity.Details.Params)
	}
	if activity.Details.Result["enhanced"] != true || psAppNumber(t, activity.Details.Result, "banner_count") != 1 ||
		psAppNumber(t, activity.Details.Result, "fingerprint_count") != 1 ||
		psAppNumber(t, activity.Details.Result, "udp_probe_count") != 1 ||
		psAppNumber(t, activity.Details.Result, "udp_responded_count") != 1 ||
		activity.Details.Result["backend"] != "net" {
		t.Fatalf("unexpected activity result: %#v", activity.Details.Result)
	}

	summary, err := svc.GetSiteCacheSummary(ctx, site.ID)
	if err != nil {
		t.Fatalf("GetSiteCacheSummary: %v", err)
	}
	if summary.PortScans != 1 || summary.PortScanCIDRTasks != 0 || summary.TotalRecords != 1 {
		t.Fatalf("unexpected cache summary: %+v", summary)
	}
}

func TestAppScanPortsValidationAndFailureHistory(t *testing.T) {
	ctx := context.Background()
	svc := openPSAppService(t)
	var mu sync.Mutex
	calls := 0
	handler := newPSAppPortScanHandler(func(_ context.Context, _ string, _ map[string]any, _ []int) map[string]any {
		mu.Lock()
		calls++
		mu.Unlock()
		return psAppScanPluginFailure("probe_failed", "plugin refused")
	})
	site := createPSAppSite(t, svc, "nodejs", handler)

	_, err := svc.ScanPorts(ctx, AdminActor(), site.ID, portscan.ScanRequest{IP: "127.0.0.1", Ports: []int{99999}})
	if psErr, ok := errors.AsType[*portscan.Error](err); !ok || psErr.Code != "invalid_ports" {
		t.Fatalf("invalid ports err=%v, want invalid_ports", err)
	}
	_, err = svc.ScanPorts(ctx, AdminActor(), site.ID, portscan.ScanRequest{IP: "127.0.0.1", Ports: []int{80}, UDPPayloadHex: "00"})
	if psErr, ok := errors.AsType[*portscan.Error](err); !ok || psErr.Code != "udp_payload_requires_ports" {
		t.Fatalf("payload without ports err=%v, want udp_payload_requires_ports", err)
	}
	mu.Lock()
	if calls != 0 {
		t.Fatalf("plugin invoked %d times for rejected scans", calls)
	}
	mu.Unlock()
	history, err := svc.ListPortScanHistory(ctx, site.ID, 10)
	if err != nil || len(history) != 0 {
		t.Fatalf("rejected scans history len=%d err=%v", len(history), err)
	}
	denied := findPSAppActivities(t, svc, store.ActivityFilter{SiteID: site.ID, Action: "net.port_scan", Decision: "deny", Limit: 50})
	if len(denied) != 2 {
		t.Fatalf("denied activity count = %d, want 2", len(denied))
	}
	for _, item := range denied {
		if item.Details == nil || item.Details.Result["error_code"] == nil {
			t.Fatalf("denied activity missing result details: %+v", item)
		}
	}

	_, err = svc.ScanPorts(ctx, AdminActor(), site.ID, portscan.ScanRequest{IP: "127.0.0.1", Ports: []int{80}, TimeoutMS: 300})
	if psErr, ok := errors.AsType[*portscan.Error](err); !ok || psErr.Code != "probe_failed" || psErr.Message != "plugin refused" {
		t.Fatalf("plugin failure err=%v, want probe_failed", err)
	}
	history, err = svc.ListPortScanHistory(ctx, site.ID, 10)
	if err != nil || len(history) != 1 {
		t.Fatalf("failed scan history len=%d err=%v", len(history), err)
	}
	if history[0].ErrorMessage != "probe_failed: plugin refused" || history[0].Enhanced || history[0].OpenCount != 0 ||
		history[0].TargetIP != "127.0.0.1" || len(history[0].Response) != 0 {
		t.Fatalf("unexpected failed history entry: %+v", history[0])
	}
	failedActs := filterPSAppActivitiesByResult(findPSAppActivities(t, svc, store.ActivityFilter{SiteID: site.ID, Action: "net.port_scan", Decision: "allow", Limit: 10}), "probe_failed")
	if len(failedActs) != 1 || failedActs[0].Details == nil || failedActs[0].Details.Result["error_code"] != "probe_failed" {
		t.Fatalf("unexpected failed activity: %+v", failedActs)
	}
}

func TestAppPortScanCIDRSuccessEnhancedAndIdempotentHistory(t *testing.T) {
	ctx := context.Background()
	svc := openPSAppService(t)
	tcpPort := startPSAppBannerServer(t, "SSH-2.0-OpenSSH_9.6p1 Ubuntu\r\n")
	udpPort := startPSAppUDPEchoServer(t)
	hostArgs := make(chan map[string]any, 4)
	handler := newPSAppPortScanHandler(func(_ context.Context, ip string, args map[string]any, ports []int) map[string]any {
		copied := make(map[string]any, len(args))
		maps.Copy(copied, args)
		hostArgs <- copied
		return executePSAppLocalScan(ip, args, ports)
	})
	site := createPSAppSite(t, svc, "nodejs", handler)

	created, err := svc.StartPortScanCIDRTask(ctx, AdminActor(), site.ID, PortScanCIDRRequest{
		CIDR:             "127.0.0.1/32",
		Ports:            []int{tcpPort},
		TimeoutMS:        500,
		Concurrency:      4,
		GrabBanners:      true,
		Fingerprint:      true,
		BannerTimeoutMS:  600,
		UDPProbePorts:    []int{udpPort},
		UDPPayloadText:   "PING",
		UDPTimeoutMS:     600,
		EnhancedBudgetMS: 3000,
	})
	if err != nil {
		t.Fatalf("StartPortScanCIDRTask: %v", err)
	}
	if created.Status != store.PortScanCIDRStatusQueued || created.HostCount != 1 || created.TotalPorts != 1 ||
		created.Network != "127.0.0.1/32" || created.CIDR != "127.0.0.1/32" {
		t.Fatalf("unexpected created CIDR task: %+v", created)
	}
	task := waitPSAppCIDRTaskTerminal(t, svc, site.ID, created.ID)
	if task.Status != store.PortScanCIDRStatusCompleted || task.ErrorMessage != "" || task.HistoryEntryID == "" ||
		task.FinishedAt == "" || task.HostCount != 1 || task.CompletedHosts != 1 || task.OpenHostCount != 1 ||
		task.OpenPortCount != 1 || task.CheckedPorts != 1 {
		t.Fatalf("unexpected completed CIDR task: %+v", task)
	}
	<-hostArgs
	var results []PortScanCIDRHostResult
	if err := json.Unmarshal(task.Results, &results); err != nil {
		t.Fatalf("decode task results: %v", err)
	}
	if len(results) != 1 || results[0].Host != "127.0.0.1" || results[0].Status != "ok" ||
		len(results[0].OpenPorts) != 1 || results[0].OpenPorts[0] != tcpPort || !results[0].Enhanced ||
		results[0].BannerCount != 1 || results[0].FingerprintCount != 1 || results[0].UDPProbeCount != 1 ||
		results[0].UDPRespondedCount != 1 || results[0].Response == nil || !results[0].Response.Enhanced ||
		len(results[0].Response.Banners) != 1 || len(results[0].Response.UDPProbes) != 1 {
		t.Fatalf("unexpected host results: %+v", results)
	}

	history, err := svc.ListPortScanHistoryFiltered(ctx, site.ID, store.PortScanHistoryFilter{TaskID: task.ID})
	if err != nil || len(history) != 1 {
		t.Fatalf("task history len=%d err=%v", len(history), err)
	}
	entry := history[0]
	if entry.ID != task.HistoryEntryID || entry.TargetCIDR != "127.0.0.1/32" || entry.TaskID != task.ID ||
		entry.TargetIP != "127.0.0.1/32" || entry.PortsExpr != "" || entry.IncludeCommon || !entry.Enhanced ||
		entry.OpenCount != 1 || entry.CheckedCount != 1 || entry.DurationMS < 0 ||
		entry.BannerCount != 1 || entry.FingerprintCount != 1 || entry.UDPProbeCount != 1 ||
		entry.UDPRespondedCount != 1 || entry.ErrorMessage != "" {
		t.Fatalf("unexpected CIDR history entry: %+v", entry)
	}
	var report PortScanCIDRReport
	if err := json.Unmarshal(entry.Response, &report); err != nil {
		t.Fatalf("decode CIDR history report: %v", err)
	}
	if report.TaskID != task.ID || report.CIDR != "127.0.0.1/32" || report.Network != "127.0.0.1/32" ||
		report.HostCount != 1 || report.CompletedHosts != 1 || report.FailedHosts != 0 ||
		report.OpenHostCount != 1 || report.OpenPortCount != 1 || report.CheckedPorts != 1 ||
		!report.Enhanced || report.BannerCount != 1 || report.FingerprintCount != 1 ||
		report.UDPProbeCount != 1 || report.UDPRespondedCount != 1 || len(report.Results) != 1 ||
		report.Results[0].Response == nil || report.Results[0].Response.Summary.UDPRespondedCount != 1 {
		t.Fatalf("unexpected CIDR report: %+v", report)
	}
	filtered, err := svc.ListPortScanHistoryFiltered(ctx, site.ID, store.PortScanHistoryFilter{Mode: "cidr", Status: "success", Query: "127.0.0.1"})
	if err != nil || len(filtered) != 1 || filtered[0].ID != entry.ID {
		t.Fatalf("filtered history = %+v err=%v", filtered, err)
	}

	activities := findPSAppActivities(t, svc, store.ActivityFilter{SiteID: site.ID, Action: "net.port_scan", Limit: 20})
	if len(activities) != 2 {
		t.Fatalf("CIDR activity count = %d, want 2: %+v", len(activities), activities)
	}
	var queuedAct, finalizedAct *store.ActivityEntry
	for i := range activities {
		if strings.Contains(activities[i].Details.Summary, "Queued CIDR port scan task") {
			queuedAct = &activities[i]
		}
		if strings.Contains(activities[i].Details.Summary, "completed") {
			finalizedAct = &activities[i]
		}
	}
	if queuedAct == nil || finalizedAct == nil || queuedAct.Details == nil || finalizedAct.Details == nil ||
		queuedAct.ResultCode != "ok" || finalizedAct.ResultCode != "ok" {
		t.Fatalf("missing queued/finalized activities: %+v", activities)
	}
	if queuedAct.Details.Params["enhanced"] != true || psAppNumber(t, queuedAct.Details.Params, "host_count") != 1 ||
		psAppNumber(t, queuedAct.Details.Params, "port_count") != 1 || queuedAct.Details.Params["network"] != "127.0.0.1/32" {
		t.Fatalf("unexpected queued params: %#v", queuedAct.Details.Params)
	}
	if finalizedAct.Details.Result["history_entry_id"] != entry.ID ||
		finalizedAct.Details.Result["status"] != store.PortScanCIDRStatusCompleted ||
		psAppNumber(t, finalizedAct.Details.Result, "banner_count") != 1 ||
		psAppNumber(t, finalizedAct.Details.Result, "udp_responded_count") != 1 {
		t.Fatalf("unexpected finalized result: %#v", finalizedAct.Details.Result)
	}

	stale := *task
	stale.HistoryEntryID = "missing-history-id"
	if err := svc.store.UpdatePortScanCIDRTask(ctx, stale); err != nil {
		t.Fatalf("UpdatePortScanCIDRTask stale history id: %v", err)
	}
	template, storedResults := decodePortScanCIDRTaskState(stale)
	finalized, finalReport, err := svc.finalizePortScanCIDRTask(stale, template, stale.HostCount, storedResults, store.PortScanCIDRStatusCompleted, "", 25*time.Millisecond)
	if err != nil {
		t.Fatalf("idempotent finalize: %v", err)
	}
	if finalized.HistoryEntryID != entry.ID || finalReport.TaskID != task.ID {
		t.Fatalf("idempotent finalize changed history id: task=%+v report=%+v", finalized, finalReport)
	}
	historyAfter, err := svc.ListPortScanHistoryFiltered(ctx, site.ID, store.PortScanHistoryFilter{TaskID: task.ID})
	if err != nil || len(historyAfter) != 1 || historyAfter[0].ID != entry.ID {
		t.Fatalf("history duplicated after finalize retry: %+v err=%v", historyAfter, err)
	}

	cancelled, err := svc.CancelPortScanCIDRTask(ctx, AdminActor(), site.ID, task.ID)
	if err != nil {
		t.Fatalf("Cancel completed task: %v", err)
	}
	if cancelled.Status != store.PortScanCIDRStatusCompleted || cancelled.HistoryEntryID != entry.ID {
		t.Fatalf("cancel completed task returned: %+v", cancelled)
	}
	historyAfter, err = svc.ListPortScanHistoryFiltered(ctx, site.ID, store.PortScanHistoryFilter{TaskID: task.ID})
	if err != nil || len(historyAfter) != 1 {
		t.Fatalf("history changed after cancel completed: %+v err=%v", historyAfter, err)
	}
	staleCancel := *task
	staleCancel.HistoryEntryID = ""
	template, storedResults = decodePortScanCIDRTaskState(staleCancel)
	preserved, preservedReport, err := svc.finalizePortScanCIDRTask(staleCancel, template, staleCancel.HostCount, storedResults, store.PortScanCIDRStatusCancelled, "cancelled by request", time.Millisecond)
	if err != nil {
		t.Fatalf("stale cancel finalize: %v", err)
	}
	if preserved.Status != store.PortScanCIDRStatusCompleted || preserved.ErrorMessage != "" ||
		preserved.HistoryEntryID != entry.ID || preservedReport.TaskID != task.ID {
		t.Fatalf("stale cancel overwrote terminal task: task=%+v report=%+v", preserved, preservedReport)
	}
	historyAfter, err = svc.ListPortScanHistoryFiltered(ctx, site.ID, store.PortScanHistoryFilter{TaskID: task.ID})
	if err != nil || len(historyAfter) != 1 || historyAfter[0].ID != entry.ID {
		t.Fatalf("history changed after stale cancel finalize: %+v err=%v", historyAfter, err)
	}
	list, err := svc.ListPortScanCIDRTasks(ctx, site.ID, 10)
	if err != nil || len(list) != 1 || list[0].ID != task.ID {
		t.Fatalf("ListPortScanCIDRTasks = %+v err=%v", list, err)
	}
	summary, err := svc.GetSiteCacheSummary(ctx, site.ID)
	if err != nil || summary.PortScans != 1 || summary.PortScanCIDRTasks != 1 {
		t.Fatalf("unexpected cache summary: %+v err=%v", summary, err)
	}
}

func TestAppPortScanCIDRPartialAndAllHostFailures(t *testing.T) {
	ctx := context.Background()
	svc := openPSAppService(t)
	tcpPort := startPSAppBannerServer(t, "SSH-2.0-OpenSSH_9.6p1\r\n")
	var mu sync.Mutex
	failAll := false
	failHosts := map[string]bool{"127.0.0.0": true}
	handler := newPSAppPortScanHandler(func(_ context.Context, ip string, args map[string]any, ports []int) map[string]any {
		mu.Lock()
		fail := failAll || failHosts[ip]
		mu.Unlock()
		if fail {
			return psAppScanPluginFailure("host_unreachable", "host "+ip+" unavailable")
		}
		return executePSAppLocalScan(ip, args, ports)
	})
	site := createPSAppSite(t, svc, "nodejs", handler)

	partialCreated, err := svc.StartPortScanCIDRTask(ctx, AdminActor(), site.ID, PortScanCIDRRequest{
		CIDR: "127.0.0.1/31", Ports: []int{tcpPort}, TimeoutMS: 400, Concurrency: 2,
	})
	if err != nil {
		t.Fatalf("Start partial CIDR task: %v", err)
	}
	partialTask := waitPSAppCIDRTaskTerminal(t, svc, site.ID, partialCreated.ID)
	if partialTask.Status != store.PortScanCIDRStatusCompleted || partialTask.ErrorMessage != "" ||
		partialTask.HostCount != 2 || partialTask.CompletedHosts != 2 || partialTask.OpenHostCount != 1 ||
		partialTask.OpenPortCount != 1 || partialTask.HistoryEntryID == "" {
		t.Fatalf("unexpected partial task: %+v", partialTask)
	}
	var partialResults []PortScanCIDRHostResult
	if err := json.Unmarshal(partialTask.Results, &partialResults); err != nil || len(partialResults) != 2 {
		t.Fatalf("decode partial results len=%d err=%v", len(partialResults), err)
	}
	byHost := map[string]PortScanCIDRHostResult{}
	for _, item := range partialResults {
		byHost[item.Host] = item
	}
	if byHost["127.0.0.0"].Status != "error" || byHost["127.0.0.0"].ErrorCode != "host_unreachable" ||
		!strings.Contains(byHost["127.0.0.1"].Host, "127.0.0.1") || byHost["127.0.0.1"].Status != "ok" ||
		byHost["127.0.0.1"].OpenCount != 1 || len(byHost["127.0.0.1"].OpenPorts) != 1 {
		t.Fatalf("unexpected partial host results: %+v", partialResults)
	}
	partialHistory, err := svc.ListPortScanHistoryFiltered(ctx, site.ID, store.PortScanHistoryFilter{TaskID: partialTask.ID})
	if err != nil || len(partialHistory) != 1 || partialHistory[0].ErrorMessage != "" {
		t.Fatalf("partial history = %+v err=%v", partialHistory, err)
	}
	var partialReport PortScanCIDRReport
	if err := json.Unmarshal(partialHistory[0].Response, &partialReport); err != nil {
		t.Fatalf("decode partial report: %v", err)
	}
	if partialReport.FailedHosts != 1 || partialReport.CompletedHosts != 2 || partialReport.OpenHostCount != 1 || partialReport.OpenPortCount != 1 {
		t.Fatalf("unexpected partial report: %+v", partialReport)
	}

	mu.Lock()
	failAll = true
	mu.Unlock()
	failedCreated, err := svc.StartPortScanCIDRTask(ctx, AdminActor(), site.ID, PortScanCIDRRequest{
		CIDR: "127.0.0.1/31", Ports: []int{tcpPort}, TimeoutMS: 400, Concurrency: 2,
	})
	if err != nil {
		t.Fatalf("Start failed CIDR task: %v", err)
	}
	failedTask := waitPSAppCIDRTaskTerminal(t, svc, site.ID, failedCreated.ID)
	if failedTask.Status != store.PortScanCIDRStatusFailed ||
		!strings.Contains(failedTask.ErrorMessage, "host_unreachable") ||
		failedTask.HistoryEntryID == "" || failedTask.CompletedHosts != 2 || failedTask.OpenHostCount != 0 ||
		failedTask.OpenPortCount != 0 {
		t.Fatalf("unexpected all-failed task: %+v", failedTask)
	}
	failedHistory, err := svc.ListPortScanHistoryFiltered(ctx, site.ID, store.PortScanHistoryFilter{TaskID: failedTask.ID})
	if err != nil || len(failedHistory) != 1 || failedHistory[0].ErrorMessage != failedTask.ErrorMessage {
		t.Fatalf("failed history = %+v err=%v", failedHistory, err)
	}
	var failedReport PortScanCIDRReport
	if err := json.Unmarshal(failedHistory[0].Response, &failedReport); err != nil {
		t.Fatalf("decode failed report: %v", err)
	}
	if failedReport.FailedHosts != 2 || failedReport.CompletedHosts != 2 || failedReport.OpenHostCount != 0 {
		t.Fatalf("unexpected failed report: %+v", failedReport)
	}
	errorHistory, err := svc.ListPortScanHistoryFiltered(ctx, site.ID, store.PortScanHistoryFilter{Status: "error"})
	if err != nil || len(errorHistory) != 1 || errorHistory[0].TaskID != failedTask.ID {
		t.Fatalf("error-filtered history = %+v err=%v", errorHistory, err)
	}
	failedActs := filterPSAppActivitiesByResult(findPSAppActivities(t, svc, store.ActivityFilter{SiteID: site.ID, Action: "net.port_scan", Limit: 20}), "failed")
	if len(failedActs) != 1 || failedActs[0].Details == nil ||
		failedActs[0].Details.Result["error_code"] != "host_unreachable" ||
		psAppNumber(t, failedActs[0].Details.Result, "failed_hosts") != 2 {
		t.Fatalf("unexpected failed activity: %+v", failedActs)
	}
}

func TestAppPortScanCIDRValidationDefaultsAndCancel(t *testing.T) {
	ctx := context.Background()
	svc := openPSAppService(t)
	started := make(chan string, 8)
	blocking := true
	var mu sync.Mutex
	handler := newPSAppPortScanHandler(func(rctx context.Context, ip string, args map[string]any, ports []int) map[string]any {
		mu.Lock()
		shouldBlock := blocking
		mu.Unlock()
		if shouldBlock {
			select {
			case started <- ip:
			default:
			}
			<-rctx.Done()
			return map[string]any{"status": "error", "error_code": "request_cancelled", "error_message": "cancelled"}
		}
		return psAppScanPluginOK(nil, len(ports), nil, nil, nil)
	})
	site := createPSAppSite(t, svc, "nodejs", handler)

	invalidCases := []struct {
		req  PortScanCIDRRequest
		code string
	}{
		{req: PortScanCIDRRequest{CIDR: "not-a-cidr", Ports: []int{80}}, code: "invalid_cidr"},
		{req: PortScanCIDRRequest{CIDR: "10.0.0.0/22", Ports: []int{80}}, code: "cidr_too_large"},
		{req: PortScanCIDRRequest{CIDR: "127.0.0.1/32", Ports: []int{80}, UDPProbePorts: []int{53}, UDPPayloadHex: "0"}, code: "invalid_udp_payload"},
		{req: PortScanCIDRRequest{CIDR: "127.0.0.1/32", Ports: []int{80}, UDPPayloadText: "x"}, code: "udp_payload_requires_ports"},
	}
	for _, tc := range invalidCases {
		_, err := svc.StartPortScanCIDRTask(ctx, AdminActor(), site.ID, tc.req)
		if psErr, ok := errors.AsType[*portscan.Error](err); !ok || psErr.Code != tc.code {
			t.Fatalf("Start %+v err=%v, want %s", tc.req, err, tc.code)
		}
	}
	_, err := svc.StartPortScanCIDRTask(ctx, AdminActor(), "missing-site", PortScanCIDRRequest{CIDR: "127.0.0.1/32", Ports: []int{80}})
	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing site err=%v, want ErrNotFound", err)
	}
	tasks, err := svc.ListPortScanCIDRTasks(ctx, site.ID, 10)
	if err != nil || len(tasks) != 0 {
		t.Fatalf("tasks after validation failures = %+v err=%v", tasks, err)
	}
	denied := findPSAppActivities(t, svc, store.ActivityFilter{SiteID: site.ID, Action: "net.port_scan", Decision: "deny", Limit: 20})
	if len(denied) != 4 {
		t.Fatalf("denied CIDR validation activity count = %d, want 4", len(denied))
	}
	missingSiteDenied := findPSAppActivities(t, svc, store.ActivityFilter{SiteID: "missing-site", Action: "net.port_scan", Decision: "deny", Limit: 20})
	if len(missingSiteDenied) != 1 || missingSiteDenied[0].Details == nil ||
		missingSiteDenied[0].Details.Result["error_code"] != "not_found" {
		t.Fatalf("missing site denied activity = %+v", missingSiteDenied)
	}

	catalog, _, err := svc.EffectiveRiskPortCatalog(ctx)
	if err != nil {
		t.Fatalf("EffectiveRiskPortCatalog: %v", err)
	}
	mu.Lock()
	blocking = false
	mu.Unlock()
	defaultCreated, err := svc.StartPortScanCIDRTask(ctx, AdminActor(), site.ID, PortScanCIDRRequest{CIDR: "127.0.0.1/32", TimeoutMS: 400})
	if err != nil {
		t.Fatalf("Start default common risk CIDR: %v", err)
	}
	if defaultCreated.TotalPorts != len(catalog) || defaultCreated.TotalPorts == 0 {
		t.Fatalf("default common risk total_ports=%d, catalog=%d", defaultCreated.TotalPorts, len(catalog))
	}
	var canonicalRequest PortScanCIDRRequest
	if err := json.Unmarshal(defaultCreated.Request, &canonicalRequest); err != nil {
		t.Fatalf("decode canonical request: %v", err)
	}
	if !canonicalRequest.IncludeCommonRiskPorts || len(canonicalRequest.Ports) != len(catalog) || canonicalRequest.TimeoutMS != 400 {
		t.Fatalf("unexpected canonical request: %+v", canonicalRequest)
	}
	defaultTask := waitPSAppCIDRTaskTerminal(t, svc, site.ID, defaultCreated.ID)
	if defaultTask.Status != store.PortScanCIDRStatusCompleted || defaultTask.TotalPorts != len(catalog) || defaultTask.HistoryEntryID == "" {
		t.Fatalf("unexpected default common risk task: %+v", defaultTask)
	}
	defaultHistory, err := svc.ListPortScanHistoryFiltered(ctx, site.ID, store.PortScanHistoryFilter{TaskID: defaultTask.ID})
	if err != nil || len(defaultHistory) != 1 || !defaultHistory[0].IncludeCommon || defaultHistory[0].CheckedCount != len(catalog) ||
		defaultHistory[0].Enhanced {
		t.Fatalf("unexpected default history: %+v err=%v", defaultHistory, err)
	}
	defaultActivities := findPSAppActivities(t, svc, store.ActivityFilter{SiteID: site.ID, Action: "net.port_scan", Decision: "allow", Limit: 20})
	var queuedDefault *store.ActivityEntry
	for i := range defaultActivities {
		if defaultActivities[i].Details != nil && strings.Contains(defaultActivities[i].Details.Summary, "Queued CIDR port scan task "+defaultTask.ID) {
			queuedDefault = &defaultActivities[i]
		}
	}
	if queuedDefault == nil || queuedDefault.Details == nil ||
		psAppNumber(t, queuedDefault.Details.Params, "port_count") != float64(len(catalog)) {
		t.Fatalf("unexpected default queued activity: %+v", queuedDefault)
	}

	mu.Lock()
	blocking = true
	mu.Unlock()
	cancelCreated, err := svc.StartPortScanCIDRTask(ctx, AdminActor(), site.ID, PortScanCIDRRequest{
		CIDR: "127.0.0.1/31", Ports: []int{80}, TimeoutMS: 500, Concurrency: 2,
	})
	if err != nil {
		t.Fatalf("Start cancel CIDR task: %v", err)
	}
	select {
	case <-started:
	case <-time.After(4 * time.Second):
		t.Fatal("plugin handler was not invoked for cancel task")
	}
	cancelled, err := svc.CancelPortScanCIDRTask(ctx, AdminActor(), site.ID, cancelCreated.ID)
	if err != nil {
		t.Fatalf("CancelPortScanCIDRTask: %v", err)
	}
	if cancelled.Status != store.PortScanCIDRStatusCancelled || cancelled.ErrorMessage != "cancelled by request" ||
		cancelled.HistoryEntryID == "" || cancelled.FinishedAt == "" || cancelled.CompletedHosts != 0 {
		t.Fatalf("unexpected cancelled task: %+v", cancelled)
	}
	cancelHistory, err := svc.ListPortScanHistoryFiltered(ctx, site.ID, store.PortScanHistoryFilter{TaskID: cancelCreated.ID})
	if err != nil || len(cancelHistory) != 1 || cancelHistory[0].ErrorMessage != "cancelled by request" {
		t.Fatalf("unexpected cancel history: %+v err=%v", cancelHistory, err)
	}
	var cancelReport PortScanCIDRReport
	if err := json.Unmarshal(cancelHistory[0].Response, &cancelReport); err != nil {
		t.Fatalf("decode cancel report: %v", err)
	}
	if cancelReport.HostCount != 2 || cancelReport.CompletedHosts != 0 || cancelReport.TaskID != cancelCreated.ID {
		t.Fatalf("unexpected cancel report: %+v", cancelReport)
	}
	cancelledAgain, err := svc.CancelPortScanCIDRTask(ctx, AdminActor(), site.ID, cancelCreated.ID)
	if err != nil || cancelledAgain.Status != store.PortScanCIDRStatusCancelled || cancelledAgain.HistoryEntryID != cancelled.HistoryEntryID {
		t.Fatalf("second cancel = %+v err=%v", cancelledAgain, err)
	}
	cancelHistoryAfter, err := svc.ListPortScanHistoryFiltered(ctx, site.ID, store.PortScanHistoryFilter{TaskID: cancelCreated.ID})
	if err != nil || len(cancelHistoryAfter) != 1 {
		t.Fatalf("history after second cancel = %+v err=%v", cancelHistoryAfter, err)
	}
	if _, err := svc.CancelPortScanCIDRTask(ctx, AdminActor(), site.ID, "missing-task"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("cancel missing err=%v, want ErrNotFound", err)
	}
	deniedAfter := findPSAppActivities(t, svc, store.ActivityFilter{SiteID: site.ID, Action: "net.port_scan", Decision: "deny", Limit: 30})
	if len(deniedAfter) != 5 {
		t.Fatalf("denied activity count after missing cancel = %d, want 5", len(deniedAfter))
	}
}

func TestAppPortScanCIDRClosedServiceInterruptsTask(t *testing.T) {
	ctx := context.Background()
	svc := openPSAppService(t)
	site := createPSAppSite(t, svc, "nodejs", nil)
	svc.closePortScanCIDRTasks(time.Second)

	task, err := svc.StartPortScanCIDRTask(ctx, AdminActor(), site.ID, PortScanCIDRRequest{
		CIDR: "127.0.0.1/32", Ports: []int{80}, TimeoutMS: 400,
	})
	if err != nil {
		t.Fatalf("Start on closed service: %v", err)
	}
	if task.Status != store.PortScanCIDRStatusInterrupted || task.ErrorMessage != "interrupted by service shutdown" ||
		task.HistoryEntryID == "" || task.FinishedAt == "" || task.CompletedHosts != 0 {
		t.Fatalf("unexpected closed-service task: %+v", task)
	}
	stored, err := svc.GetPortScanCIDRTask(ctx, site.ID, task.ID)
	if err != nil || stored.Status != store.PortScanCIDRStatusInterrupted || stored.HistoryEntryID != task.HistoryEntryID {
		t.Fatalf("stored closed task = %+v err=%v", stored, err)
	}
	history, err := svc.ListPortScanHistoryFiltered(ctx, site.ID, store.PortScanHistoryFilter{TaskID: task.ID})
	if err != nil || len(history) != 1 || history[0].ErrorMessage != "interrupted by service shutdown" ||
		history[0].ID != task.HistoryEntryID {
		t.Fatalf("closed-service history = %+v err=%v", history, err)
	}
	activities := findPSAppActivities(t, svc, store.ActivityFilter{SiteID: site.ID, Action: "net.port_scan", Limit: 10})
	if len(activities) != 1 || activities[0].ResultCode != store.PortScanCIDRStatusInterrupted ||
		activities[0].Details == nil || activities[0].Details.Result["status"] != store.PortScanCIDRStatusInterrupted {
		t.Fatalf("closed-service activities = %+v", activities)
	}
}

func TestAppPortScanCIDRRestartRecoveryFinalizesPendingHistories(t *testing.T) {
	ctx := context.Background()
	workspace := t.TempDir()
	svc, err := Open(Options{WorkspaceDir: workspace})
	if err != nil {
		t.Fatalf("initial Open: %v", err)
	}
	site, err := svc.CreateSite(ctx, CreateSiteInput{Name: "Recovery Node", Runtime: "nodejs"})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	existingEntry, err := svc.store.AppendPortScanHistory(ctx, store.PortScanHistoryEntry{
		ID:         "pscan-existing",
		SiteID:     site.ID,
		CreatedAt:  "2026-01-01T00:00:00Z",
		TargetIP:   "10.9.0.0/30",
		TargetCIDR: "10.9.0.0/30",
		TaskID:     "task-completed",
		Response:   json.RawMessage(`{"existing":true}`),
	}, 100)
	if err != nil {
		t.Fatalf("append existing history: %v", err)
	}
	requestJSON := func(cidr string) json.RawMessage {
		raw, marshalErr := json.Marshal(PortScanCIDRRequest{
			CIDR: cidr, Ports: []int{80}, PortsExpr: "80", TimeoutMS: 500, Concurrency: 8,
		})
		if marshalErr != nil {
			t.Fatalf("marshal request: %v", marshalErr)
		}
		return raw
	}
	runningResults := json.RawMessage(`[{"host":"10.0.0.1","status":"ok","open_ports":[80],"open_count":1,"checked_count":1,"duration_ms":15}]`)
	seeds := []store.PortScanCIDRTask{
		{
			ID: "task-running", SiteID: site.ID, CreatedAt: "2026-01-01T00:00:01Z", UpdatedAt: "2026-01-01T00:00:02Z",
			Status: store.PortScanCIDRStatusRunning, CIDR: "10.0.0.0/30", Network: "10.0.0.0/30", HostCount: 2, TotalPorts: 1,
			Request: requestJSON("10.0.0.0/30"), Results: runningResults, CompletedHosts: 1, CheckedPorts: 1, OpenHostCount: 1, OpenPortCount: 1,
		},
		{
			ID: "task-queued", SiteID: site.ID, CreatedAt: "2026-01-01T00:00:03Z", UpdatedAt: "2026-01-01T00:00:03Z",
			Status: store.PortScanCIDRStatusQueued, CIDR: "10.0.0.4/31", Network: "10.0.0.4/31", HostCount: 2, TotalPorts: 1,
			Request: requestJSON("10.0.0.4/31"), Results: json.RawMessage(`[]`),
		},
		{
			ID: "task-completed", SiteID: site.ID, CreatedAt: "2026-01-01T00:00:04Z", UpdatedAt: "2026-01-01T00:00:04Z",
			Status: store.PortScanCIDRStatusCompleted, CIDR: "10.9.0.0/30", Network: "10.9.0.0/30", HostCount: 2, TotalPorts: 1,
			HistoryEntryID: existingEntry.ID, Request: requestJSON("10.9.0.0/30"), Results: json.RawMessage(`[]`),
			FinishedAt: "2026-01-01T00:00:04Z",
		},
		{
			ID: "task-failed-pending", SiteID: site.ID, CreatedAt: "2026-01-01T00:00:05Z", UpdatedAt: "2026-01-01T00:00:06Z",
			Status: store.PortScanCIDRStatusFailed, CIDR: "10.1.0.0/32", Network: "10.1.0.0/32", HostCount: 1, TotalPorts: 1,
			ErrorMessage: "previous failure", Request: requestJSON("10.1.0.0/32"),
			Results:    json.RawMessage(`[{"host":"10.1.0.0","status":"error","error_code":"host_unreachable","error_message":"dead","checked_count":1}]`),
			FinishedAt: "2026-01-01T00:00:06Z",
		},
		{
			ID: "task-cancelled-pending", SiteID: site.ID, CreatedAt: "2026-01-01T00:00:07Z", UpdatedAt: "2026-01-01T00:00:08Z",
			Status: store.PortScanCIDRStatusCancelled, CIDR: "10.2.0.0/32", Network: "10.2.0.0/32", HostCount: 1, TotalPorts: 1,
			ErrorMessage: "cancelled by user", Request: requestJSON("10.2.0.0/32"), Results: json.RawMessage(`[]`),
			FinishedAt: "2026-01-01T00:00:08Z",
		},
	}
	for _, seed := range seeds {
		if _, createErr := svc.store.CreatePortScanCIDRTask(ctx, seed, 50); createErr != nil {
			t.Fatalf("seed task %s: %v", seed.ID, createErr)
		}
	}
	if err := svc.Close(); err != nil {
		t.Fatalf("close initial service: %v", err)
	}

	reopened, err := Open(Options{WorkspaceDir: workspace})
	if err != nil {
		t.Fatalf("reopen service: %v", err)
	}
	reopenedClosed := false
	t.Cleanup(func() {
		if !reopenedClosed {
			_ = reopened.Close()
		}
	})
	byID := map[string]*store.PortScanCIDRTask{}
	for _, id := range []string{"task-running", "task-queued", "task-completed", "task-failed-pending", "task-cancelled-pending"} {
		task, getErr := reopened.GetPortScanCIDRTask(ctx, site.ID, id)
		if getErr != nil {
			t.Fatalf("GetPortScanCIDRTask(%s): %v", id, getErr)
		}
		byID[id] = task
		if task.HistoryEntryID == "" {
			t.Fatalf("task %s missing history id after recovery: %+v", id, task)
		}
	}
	if byID["task-running"].Status != store.PortScanCIDRStatusInterrupted ||
		byID["task-running"].ErrorMessage != "interrupted by service restart" {
		t.Fatalf("running task not interrupted: %+v", byID["task-running"])
	}
	if byID["task-queued"].Status != store.PortScanCIDRStatusInterrupted ||
		byID["task-queued"].ErrorMessage != "interrupted by service restart" {
		t.Fatalf("queued task not interrupted: %+v", byID["task-queued"])
	}
	if byID["task-completed"].Status != store.PortScanCIDRStatusCompleted || byID["task-completed"].HistoryEntryID != existingEntry.ID {
		t.Fatalf("completed task changed during recovery: %+v", byID["task-completed"])
	}
	if byID["task-failed-pending"].Status != store.PortScanCIDRStatusFailed ||
		byID["task-failed-pending"].ErrorMessage != "previous failure" {
		t.Fatalf("failed task changed status/message during recovery: %+v", byID["task-failed-pending"])
	}
	if byID["task-cancelled-pending"].Status != store.PortScanCIDRStatusCancelled ||
		byID["task-cancelled-pending"].ErrorMessage != "cancelled by user" {
		t.Fatalf("cancelled task changed status/message during recovery: %+v", byID["task-cancelled-pending"])
	}

	allHistory, err := reopened.ListPortScanHistoryFiltered(ctx, site.ID, store.PortScanHistoryFilter{Limit: 50})
	if err != nil || len(allHistory) != 5 {
		t.Fatalf("recovered history count = %d err=%v, want 5", len(allHistory), err)
	}
	completedHistory, err := reopened.ListPortScanHistoryFiltered(ctx, site.ID, store.PortScanHistoryFilter{TaskID: "task-completed"})
	if err != nil || len(completedHistory) != 1 || completedHistory[0].ID != existingEntry.ID ||
		string(completedHistory[0].Response) != `{"existing":true}` {
		t.Fatalf("completed history mutated: %+v err=%v", completedHistory, err)
	}

	runningHistory, err := reopened.ListPortScanHistoryFiltered(ctx, site.ID, store.PortScanHistoryFilter{TaskID: "task-running"})
	if err != nil || len(runningHistory) != 1 || runningHistory[0].ErrorMessage != "interrupted by service restart" ||
		runningHistory[0].ID != byID["task-running"].HistoryEntryID {
		t.Fatalf("running history = %+v err=%v", runningHistory, err)
	}
	var runningReport PortScanCIDRReport
	if err := json.Unmarshal(runningHistory[0].Response, &runningReport); err != nil {
		t.Fatalf("decode running report: %v", err)
	}
	if runningReport.HostCount != 2 || runningReport.CompletedHosts != 1 || runningReport.OpenHostCount != 1 ||
		runningReport.OpenPortCount != 1 || runningReport.CheckedPorts != 1 || len(runningReport.Results) != 1 ||
		runningReport.Results[0].Host != "10.0.0.1" {
		t.Fatalf("unexpected running recovery report: %+v", runningReport)
	}

	queuedHistory, err := reopened.ListPortScanHistoryFiltered(ctx, site.ID, store.PortScanHistoryFilter{TaskID: "task-queued"})
	if err != nil || len(queuedHistory) != 1 || queuedHistory[0].ErrorMessage != "interrupted by service restart" {
		t.Fatalf("queued history = %+v err=%v", queuedHistory, err)
	}
	var queuedReport PortScanCIDRReport
	if err := json.Unmarshal(queuedHistory[0].Response, &queuedReport); err != nil {
		t.Fatalf("decode queued report: %v", err)
	}
	if queuedReport.HostCount != 2 || queuedReport.CompletedHosts != 0 || queuedReport.DurationMS != 0 {
		t.Fatalf("unexpected queued recovery report: %+v", queuedReport)
	}

	failedHistory, err := reopened.ListPortScanHistoryFiltered(ctx, site.ID, store.PortScanHistoryFilter{TaskID: "task-failed-pending"})
	if err != nil || len(failedHistory) != 1 || failedHistory[0].ErrorMessage != "previous failure" {
		t.Fatalf("failed pending history = %+v err=%v", failedHistory, err)
	}
	var failedReport PortScanCIDRReport
	if err := json.Unmarshal(failedHistory[0].Response, &failedReport); err != nil {
		t.Fatalf("decode failed report: %v", err)
	}
	if failedReport.FailedHosts != 1 || failedReport.CompletedHosts != 1 || len(failedReport.Results) != 1 ||
		failedReport.Results[0].ErrorCode != "host_unreachable" {
		t.Fatalf("unexpected failed pending report: %+v", failedReport)
	}
	cancelledHistory, err := reopened.ListPortScanHistoryFiltered(ctx, site.ID, store.PortScanHistoryFilter{TaskID: "task-cancelled-pending"})
	if err != nil || len(cancelledHistory) != 1 || cancelledHistory[0].ErrorMessage != "cancelled by user" {
		t.Fatalf("cancelled pending history = %+v err=%v", cancelledHistory, err)
	}

	interruptedActs := filterPSAppActivitiesByResult(findPSAppActivities(t, reopened, store.ActivityFilter{SiteID: site.ID, Action: "net.port_scan", Limit: 20}), store.PortScanCIDRStatusInterrupted)
	if len(interruptedActs) != 2 {
		t.Fatalf("interrupted recovery activity count = %d, want 2", len(interruptedActs))
	}
	historyEntryIDs := map[string]bool{
		byID["task-running"].HistoryEntryID: true,
		byID["task-queued"].HistoryEntryID:  true,
	}
	for _, act := range interruptedActs {
		if act.Details == nil || !historyEntryIDs[psAppString(t, act.Details.Result, "history_entry_id")] {
			t.Fatalf("unexpected interrupted activity: %+v", act)
		}
	}
	failedActs := filterPSAppActivitiesByResult(findPSAppActivities(t, reopened, store.ActivityFilter{SiteID: site.ID, Action: "net.port_scan", Limit: 20}), store.PortScanCIDRStatusFailed)
	if len(failedActs) != 1 || failedActs[0].Details == nil || failedActs[0].Details.Result["error_code"] != "host_unreachable" {
		t.Fatalf("unexpected failed recovery activity: %+v", failedActs)
	}

	if err := reopened.Close(); err != nil {
		t.Fatalf("close reopened service: %v", err)
	}
	reopenedClosed = true
	finalService, err := Open(Options{WorkspaceDir: workspace})
	if err != nil {
		t.Fatalf("final reopen: %v", err)
	}
	t.Cleanup(func() { _ = finalService.Close() })
	finalHistory, err := finalService.ListPortScanHistoryFiltered(ctx, site.ID, store.PortScanHistoryFilter{Limit: 50})
	if err != nil || len(finalHistory) != 5 {
		t.Fatalf("history count after second restart = %d err=%v, want 5", len(finalHistory), err)
	}
}

func TestAppUnsupportedRuntimeErrorsAndHistory(t *testing.T) {
	ctx := context.Background()
	workspace := t.TempDir()
	svc, err := Open(Options{WorkspaceDir: workspace})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	site := createPSAppSite(t, svc, "nodejs", nil)
	dbFiles, err := filepath.Glob(filepath.Join(workspace, "*.db"))
	if err != nil || len(dbFiles) != 1 {
		t.Fatalf("locate workspace db: files=%v err=%v", dbFiles, err)
	}
	rawDB, err := sql.Open("sqlite", "file:"+dbFiles[0]+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, "PRAGMA ignore_check_constraints = ON"); err != nil {
		_ = rawDB.Close()
		t.Fatalf("disable check constraints: %v", err)
	}
	updateResult, err := rawDB.ExecContext(ctx, "UPDATE sites SET runtime = ? WHERE id = ?", "ruby", site.ID)
	if err != nil {
		_ = rawDB.Close()
		t.Fatalf("set unsupported runtime: %v", err)
	}
	if affected, _ := updateResult.RowsAffected(); affected != 1 {
		_ = rawDB.Close()
		t.Fatalf("unsupported runtime update affected %d rows", affected)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatalf("close raw sqlite: %v", err)
	}
	_, err = svc.ScanPorts(ctx, AdminActor(), site.ID, portscan.ScanRequest{IP: "127.0.0.1", Ports: []int{80}, TimeoutMS: 300})
	if psErr, ok := errors.AsType[*portscan.Error](err); !ok || psErr.Code != "unsupported_runtime" {
		t.Fatalf("ScanPorts unsupported runtime err=%v, want unsupported_runtime", err)
	}
	history, err := svc.ListPortScanHistory(ctx, site.ID, 10)
	if err != nil || len(history) != 0 {
		t.Fatalf("unsupported runtime should not write single-scan history: len=%d err=%v", len(history), err)
	}
	denied := filterPSAppActivitiesByResult(findPSAppActivities(t, svc, store.ActivityFilter{SiteID: site.ID, Action: "net.port_scan", Decision: "deny", Limit: 10}), "unsupported_runtime")
	if len(denied) != 1 {
		t.Fatalf("unsupported runtime activities = %+v", denied)
	}

	created, err := svc.StartPortScanCIDRTask(ctx, AdminActor(), site.ID, PortScanCIDRRequest{
		CIDR: "127.0.0.1/32", Ports: []int{80}, TimeoutMS: 300,
	})
	if err != nil {
		t.Fatalf("Start CIDR on unsupported runtime: %v", err)
	}
	task := waitPSAppCIDRTaskTerminal(t, svc, site.ID, created.ID)
	if task.Status != store.PortScanCIDRStatusFailed || !strings.Contains(task.ErrorMessage, "unsupported_runtime") ||
		task.HistoryEntryID == "" {
		t.Fatalf("unexpected unsupported runtime CIDR task: %+v", task)
	}
	var results []PortScanCIDRHostResult
	if err := json.Unmarshal(task.Results, &results); err != nil || len(results) != 1 ||
		results[0].Status != "error" || results[0].ErrorCode != "unsupported_runtime" {
		t.Fatalf("unexpected unsupported runtime host result: %+v err=%v", results, err)
	}
	history, err = svc.ListPortScanHistoryFiltered(ctx, site.ID, store.PortScanHistoryFilter{TaskID: task.ID})
	if err != nil || len(history) != 1 || !strings.Contains(history[0].ErrorMessage, "unsupported_runtime") {
		t.Fatalf("unexpected unsupported runtime history: %+v err=%v", history, err)
	}
}
