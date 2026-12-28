package mcpserver_test

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"noone/internal/app"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/sessiontest"
	"noone/internal/mcpserver"
	"noone/internal/opsec"
	"noone/internal/portscan"
	"noone/internal/recon"
)

const mcpHTTPBanner = "HTTP/1.1 200 OK\r\nServer: test-http\r\n\r\n"

type mcpPortScanCall struct {
	pluginID  string
	pluginVer string
	ip        string
	args      map[string]string
	ports     []int
	udpPorts  []int
}

type mcpReconCall struct {
	pluginID  string
	pluginVer string
	action    string
	args      map[string]string
}

func mcpRawBytes(value any) []byte {
	switch typed := value.(type) {
	case []byte:
		return typed
	case string:
		return []byte(typed)
	default:
		return nil
	}
}

func mcpScalarArgs(args map[string]any, skipKeys ...string) map[string]string {
	skipped := make(map[string]bool, len(skipKeys))
	for _, key := range skipKeys {
		skipped[key] = true
	}
	out := make(map[string]string, len(args))
	for key, value := range args {
		if skipped[key] {
			continue
		}
		out[key] = ntlv.ScalarString(value)
	}
	return out
}

func mcpAtoi(t *testing.T, raw string) int {
	t.Helper()
	value, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		t.Fatalf("parse integer %q: %v", raw, err)
	}
	return value
}

func mcpPortScanPluginResponse(t *testing.T, args map[string]any, ports, udpPorts []int) map[string]any {
	t.Helper()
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
		banners = append(banners, map[string]any{
			"port":        80,
			"banner":      mcpHTTPBanner,
			"raw_hex":     hex.EncodeToString([]byte(mcpHTTPBanner)),
			"bytes_read":  len(mcpHTTPBanner),
			"duration_ms": int64(1),
		})
	}
	fingerprints := []map[string]any{}
	if fingerprint && len(openPorts) > 0 {
		fingerprints = append(fingerprints, map[string]any{
			"port":       80,
			"service":    "http",
			"product":    "nginx",
			"version":    "1.25",
			"confidence": "high",
			"evidence":   []string{"banner:Server: test-http"},
		})
	}
	udpProbes := []map[string]any{}
	if udpEnabled {
		payloadHex := ntlv.ScalarString(args["uh"])
		payloadBytes, decodeErr := hex.DecodeString(payloadHex)
		if decodeErr != nil {
			payloadBytes = nil
		}
		for _, port := range udpPorts {
			udpProbes = append(udpProbes, map[string]any{
				"port":            port,
				"status":          "responded",
				"sent_hex":        payloadHex,
				"sent_bytes":      len(payloadBytes),
				"response_hex":    "504f4e47",
				"response_base64": "UE9ORw==",
				"response_bytes":  4,
				"response_text":   "PONG",
				"source":          "udp",
				"service":         "echo",
				"duration_ms":     int64(2),
			})
		}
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

func mcpReconPluginResponse(t *testing.T, action string, args map[string]any) map[string]any {
	t.Helper()
	var result any
	switch action {
	case recon.ActionDNSBulk:
		var names []string
		if err := json.Unmarshal([]byte(ntlv.ScalarString(args["ns"])), &names); err != nil {
			t.Fatalf("decode bulk names arg: %v", err)
		}
		recordType := ntlv.ScalarString(args["rt"])
		resolverMode := ntlv.ScalarString(args["rm"])
		server := ntlv.ScalarString(args["s"])
		serverPort := mcpAtoi(t, ntlv.ScalarString(args["sp"]))
		items := make([]map[string]any, 0, len(names))
		for _, name := range names {
			items = append(items, map[string]any{
				"name":        name,
				"status":      "ok",
				"rcode":       0,
				"rcode_name":  "NOERROR",
				"answers":     []map[string]any{{"name": name, "type": recordType, "class": "IN", "ttl": 60, "data": "192.0.2.1"}},
				"duration_ms": int64(2),
			})
		}
		payload := map[string]any{
			"record_type":   recordType,
			"resolver_mode": resolverMode,
			"server":        server,
			"server_port":   serverPort,
			"total":         len(names),
			"resolved":      len(names),
			"failed":        0,
			"duration_ms":   int64(4),
			"results":       items,
		}
		if resolverMode == recon.ResolverModeSystem {
			payload["method"] = "system_resolver"
		}
		result = payload
	case recon.ActionDNSQuery:
		name := ntlv.ScalarString(args["n"])
		recordType := ntlv.ScalarString(args["rt"])
		resolverMode := ntlv.ScalarString(args["rm"])
		server := ntlv.ScalarString(args["s"])
		serverPort := mcpAtoi(t, ntlv.ScalarString(args["sp"]))
		payload := map[string]any{
			"query":            name,
			"record_type":      recordType,
			"resolver_mode":    resolverMode,
			"server":           server,
			"server_port":      serverPort,
			"status":           "noerror",
			"rcode":            0,
			"rcode_name":       "NOERROR",
			"truncated":        false,
			"duration_ms":      int64(3),
			"answers":          []map[string]any{{"name": name, "type": recordType, "class": "IN", "ttl": 60, "data": "192.0.2.1"}},
			"raw_response_hex": "0010",
		}
		if resolverMode == recon.ResolverModeSystem {
			payload["method"] = "system_resolver"
			payload["addresses"] = []string{"192.0.2.1"}
			payload["address_count"] = 1
		}
		result = payload
	case recon.ActionTCPProbe:
		payloadHex := ntlv.ScalarString(args["ph"])
		payloadBytes, decodeErr := hex.DecodeString(payloadHex)
		if decodeErr != nil {
			t.Fatalf("decode TCP payload hex %q: %v", payloadHex, decodeErr)
		}
		payload := map[string]any{
			"status":             "connected",
			"reachable":          true,
			"connected":          true,
			"latency_ms":         int64(1),
			"local_address":      "127.0.0.1:40000",
			"sent_hex":           payloadHex,
			"sent_bytes":         len(payloadBytes),
			"response_hex":       "504f4e47",
			"response_base64":    "UE9ORw==",
			"response_text":      "PONG",
			"response_bytes":     4,
			"response_truncated": false,
			"duration_ms":        int64(2),
		}
		if ntlv.ScalarString(args["rr"]) != "1" {
			payload["response_hex"] = ""
			payload["response_base64"] = ""
			payload["response_text"] = ""
			payload["response_bytes"] = 0
		}
		result = payload
	case recon.ActionICMPProbe:
		result = map[string]any{
			"status":           "reachable",
			"reachable":        true,
			"method":           "system_ping",
			"output":           "Reply from 10.0.0.24: bytes=32 time=1ms",
			"output_truncated": false,
			"exit_code":        0,
			"latency_ms":       int64(1),
			"duration_ms":      int64(2),
		}
	case recon.ActionUDPProbe:
		payloadHex := ntlv.ScalarString(args["ph"])
		payloadBytes, decodeErr := hex.DecodeString(payloadHex)
		if decodeErr != nil {
			t.Fatalf("decode UDP payload hex %q: %v", payloadHex, decodeErr)
		}
		status := "responded"
		if ntlv.ScalarString(args["er"]) == "0" {
			status = "sent"
		}
		payload := map[string]any{
			"status":      status,
			"sent_hex":    payloadHex,
			"sent_bytes":  len(payloadBytes),
			"source":      "udp",
			"service":     "echo",
			"duration_ms": int64(2),
		}
		if status == "responded" {
			payload["response_hex"] = "504f4e47"
			payload["response_base64"] = "UE9ORw=="
			payload["response_text"] = "PONG"
			payload["response_bytes"] = 4
		} else {
			payload["response_bytes"] = 0
		}
		result = payload
	case recon.ActionSMBProbe:
		result = map[string]any{
			"status":            "ok",
			"smb_version":       "SMB 3.1.1",
			"dialect":           "3.1.1",
			"dialect_id":        784,
			"smb_status_hex":    "00000000",
			"signing_required":  true,
			"signing_enabled":   true,
			"server_guid":       "11223344-5566-7788-99aa-bbccddeeff00",
			"capabilities":      785,
			"max_transact_size": 65536,
			"max_read_size":     65536,
			"max_write_size":    65536,
			"security_blob_hex": "aabbcc",
			"evidence":          []string{"negotiate"},
			"duration_ms":       int64(4),
		}
	case recon.ActionNetBIOS:
		result = map[string]any{
			"status":         "ok",
			"transaction_id": 4660,
			"flags":          34048,
			"name_count":     1,
			"netbios_name":   "NBHOST",
			"workgroup":      "WORKGROUP",
			"names":          []map[string]any{{"name": "NBHOST", "suffix": 0, "flags": 0, "group": false}},
			"mac_address":    "00:11:22:33:44:55",
			"duration_ms":    int64(2),
		}
	case recon.ActionOXIDProbe:
		result = map[string]any{
			"status":             "ok",
			"endpoint":           "epmapper",
			"interface_uuid":     "e1af8308-5d1f-11c9-91a4-08002b14a0fa",
			"interface_version":  0,
			"binding_ack_result": 0,
			"server_alive":       true,
			"bindings": []map[string]any{{
				"protocol": "ncacn_ip_tcp", "network_address": "10.0.0.22", "port": 135,
			}},
			"duration_ms": int64(2),
		}
	case recon.ActionMS17Probe:
		result = map[string]any{
			"status":          "patched",
			"vulnerable":      false,
			"access_denied":   true,
			"nt_status":       0xc0000022,
			"nt_status_hex":   "c0000022",
			"nt_status_name":  "STATUS_ACCESS_DENIED",
			"smb1_negotiated": true,
			"session_setup":   true,
			"tree_connect":    true,
			"pipe_probe_sent": true,
			"frames":          []map[string]any{{"step": "negotiate", "status": 0, "status_hex": "00000000", "detail": "SMB1 negotiated"}},
			"duration_ms":     int64(3),
		}
	default:
		return map[string]any{"status": "error", "error_code": "unexpected_action", "error_detail": action}
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("marshal recon result: %v", err)
	}
	return map[string]any{
		"status":      "ok",
		"runtime":     "nodejs",
		"cache_mode":  "vm_context",
		"duration_ms": int64(6),
		"data":        map[string]any{"ok": "1", "result": string(encoded), "b": "net", "ms": "12"},
	}
}

func mcpToolProps(t *testing.T, tool *mcp.Tool) map[string]map[string]any {
	t.Helper()
	raw, err := json.Marshal(tool.InputSchema)
	if err != nil {
		t.Fatalf("marshal schema for %s: %v", tool.Name, err)
	}
	var doc struct {
		Properties map[string]map[string]any `json:"properties"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("decode schema for %s: %v", tool.Name, err)
	}
	return doc.Properties
}

func mcpListTools(t *testing.T, ctx context.Context, sess *mcp.ClientSession) map[string]*mcp.Tool {
	t.Helper()
	res, err := sess.ListTools(ctx, &mcp.ListToolsParams{})
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	out := make(map[string]*mcp.Tool, len(res.Tools))
	for _, tool := range res.Tools {
		out[tool.Name] = tool
	}
	return out
}

func mcpDecodeOutputMap(t *testing.T, text string) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("decode tool output JSON: %v (%s)", err, text)
	}
	return out
}

func mcpAssertOpsecAnnotation(t *testing.T, out map[string]any, opID string) {
	t.Helper()
	op, ok := opsec.Lookup(opID)
	if !ok || !op.NoOpsec {
		t.Fatalf("opsec operation %q missing or not NO OPSEC", opID)
	}
	if out["opsec_operation"] != opID {
		t.Fatalf("opsec_operation = %v, want %q", out["opsec_operation"], opID)
	}
	wantWarning := "NO OPSEC: " + op.Warning
	if out["opsec_warning"] != wantWarning {
		t.Fatalf("opsec_warning = %v, want %q", out["opsec_warning"], wantWarning)
	}
}

func mcpAssertNoOpsecAnnotation(t *testing.T, out map[string]any) {
	t.Helper()
	if value, exists := out["opsec_warning"]; exists {
		t.Fatalf("unexpected opsec_warning in output: %v", value)
	}
	if value, exists := out["opsec_operation"]; exists {
		t.Fatalf("unexpected opsec_operation in output: %v", value)
	}
}

func TestMCPReconAndPortScanToolsSchemaOpsAndExecution(t *testing.T) {
	ctx := context.Background()
	svc := openTestApp(t)
	issued, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}

	var mu sync.Mutex
	var portScanCalls []mcpPortScanCall
	var reconCalls []mcpReconCall

	handler := func(ctx context.Context, request map[string]any) map[string]any {
		pluginID := ntlv.ScalarString(request["plugin_id"])
		pluginVer := ntlv.ScalarString(request["plugin_ver"])
		args, ok := request["args"].(map[string]any)
		if !ok {
			return map[string]any{"status": "error", "error_code": "invalid_args"}
		}
		switch pluginID {
		case portscan.PluginID:
			if pluginVer != portscan.PluginVer {
				return map[string]any{"status": "error", "error_code": "unexpected_version", "error_detail": pluginVer}
			}
			ip := strings.TrimSpace(ntlv.ScalarString(args["ip"]))
			ports, err := portscan.UnpackPortsStrict(mcpRawBytes(args["p"]))
			if err != nil {
				return map[string]any{"status": "error", "error_code": "invalid_ports", "error_detail": err.Error()}
			}
			udpPorts, err := portscan.UnpackPortsStrict(mcpRawBytes(args["up"]))
			if err != nil {
				return map[string]any{"status": "error", "error_code": "invalid_udp_ports", "error_detail": err.Error()}
			}
			mu.Lock()
			portScanCalls = append(portScanCalls, mcpPortScanCall{
				pluginID:  pluginID,
				pluginVer: pluginVer,
				ip:        ip,
				args:      mcpScalarArgs(args, "p", "up"),
				ports:     ports,
				udpPorts:  udpPorts,
			})
			mu.Unlock()
			return mcpPortScanPluginResponse(t, args, ports, udpPorts)
		case recon.PluginID:
			if pluginVer != recon.PluginVer {
				return map[string]any{"status": "error", "error_code": "unexpected_version", "error_detail": pluginVer}
			}
			action := ntlv.ScalarString(args["a"])
			mu.Lock()
			reconCalls = append(reconCalls, mcpReconCall{
				pluginID:  pluginID,
				pluginVer: pluginVer,
				action:    action,
				args:      mcpScalarArgs(args),
			})
			mu.Unlock()
			return mcpReconPluginResponse(t, action, args)
		default:
			return map[string]any{"status": "error", "error_code": "unexpected_plugin", "error_detail": pluginID}
		}
	}

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{Name: "MCP Scan Recon", Runtime: "nodejs"})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	psk := mustDecodePSK(t, site.PSKHex)
	nnepSrv, _ := sessiontest.NewServer(t, psk, handler)
	endpoint := nnepSrv.URL
	if _, err := svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &endpoint}); err != nil {
		t.Fatalf("UpdateSite: %v", err)
	}

	mcpSrv := mcpserver.New(svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("start mcp server: %v", err)
	}
	defer func() { _ = mcpSrv.Stop(ctx) }()
	sess := connectMCP(t, st.URL, issued.Token)

	expectedOps := map[string]string{
		"scan_risk_ports": opsec.OperationPortScan,
		"dns_bulk":        opsec.OperationDNSBulk,
		"dns_query":       opsec.OperationDNSQuery,
		"tcp_probe":       opsec.OperationTCPProbe,
		"icmp_probe":      opsec.OperationICMPProbe,
		"udp_probe":       opsec.OperationUDPProbe,
		"smb_probe":       opsec.OperationSMBProbe,
		"netbios_probe":   opsec.OperationNetBIOSProbe,
		"oxid_probe":      opsec.OperationOXIDProbe,
		"ms17_probe":      opsec.OperationMS17Probe,
	}
	specsByName := make(map[string]mcpserver.ToolSpec)
	for _, spec := range mcpSrv.Tools() {
		specsByName[spec.Name] = spec
	}

	enabledTools := mcpListTools(t, ctx, sess)
	for toolName, opID := range expectedOps {
		spec, ok := specsByName[toolName]
		if !ok {
			t.Fatalf("ToolSpec %q missing", toolName)
		}
		wantCategory := "recon"
		if toolName == "scan_risk_ports" {
			wantCategory = "port_scan"
		}
		if spec.Category != wantCategory || spec.RequiredScope != app.ScopePortScan {
			t.Fatalf("ToolSpec %q category/scope = %q/%q, want %q/%q",
				toolName, spec.Category, spec.RequiredScope, wantCategory, app.ScopePortScan)
		}
		op, ok := opsec.ToolOperation(toolName)
		if !ok || op.ID != opID || !op.NoOpsec {
			t.Fatalf("ToolOperation(%q) = %+v/%v, want %q NO OPSEC", toolName, op, ok, opID)
		}
		tool, ok := enabledTools[toolName]
		if !ok {
			t.Fatalf("enabled ListTools missing %q", toolName)
		}
		if !strings.HasPrefix(tool.Description, "[NO OPSEC] ") {
			t.Fatalf("%q description missing NO OPSEC prefix when enabled: %q", toolName, tool.Description)
		}
		if tool.Description != spec.Description {
			t.Fatalf("%q ListTools description drift: %q vs %q", toolName, tool.Description, spec.Description)
		}
		if tool.InputSchema == nil {
			t.Fatalf("%q missing InputSchema", toolName)
		}
	}

	scanProps := mcpToolProps(t, enabledTools["scan_risk_ports"])
	for _, prop := range []string{
		"site_id", "ip", "ports", "ports_expr", "include_common_risk_ports", "timeout_ms", "concurrency",
		"grab_banners", "fingerprint", "banner_timeout_ms", "banner_max_bytes",
		"udp_probe_ports", "udp_payload_hex", "udp_payload_text", "udp_timeout_ms", "udp_max_bytes", "enhanced_budget_ms",
	} {
		if _, ok := scanProps[prop]; !ok {
			t.Fatalf("scan_risk_ports schema missing %q property", prop)
		}
	}
	expectedSchemaProps := map[string][]string{
		"dns_bulk":      {"site_id", "names", "record_type", "resolver_mode", "server", "server_port", "timeout_ms", "concurrency"},
		"dns_query":     {"site_id", "name", "record_type", "resolver_mode", "server", "server_port", "timeout_ms"},
		"tcp_probe":     {"site_id", "host", "port", "payload_hex", "payload_text", "read_response", "timeout_ms", "max_bytes"},
		"icmp_probe":    {"site_id", "host", "timeout_ms"},
		"udp_probe":     {"site_id", "host", "port", "payload_hex", "payload_text", "expect_response", "timeout_ms", "max_bytes"},
		"smb_probe":     {"site_id", "host", "port", "timeout_ms"},
		"netbios_probe": {"site_id", "host", "port", "timeout_ms"},
		"oxid_probe":    {"site_id", "host", "port", "timeout_ms"},
		"ms17_probe":    {"site_id", "host", "port", "timeout_ms"},
	}
	for toolName, props := range expectedSchemaProps {
		schemaProps := mcpToolProps(t, enabledTools[toolName])
		for _, prop := range props {
			if _, ok := schemaProps[prop]; !ok {
				t.Fatalf("%s schema missing %q property", toolName, prop)
			}
		}
	}

	snapshotCounts := func() (int, int) {
		mu.Lock()
		defer mu.Unlock()
		return len(portScanCalls), len(reconCalls)
	}
	probeArgs := pluginToolArgsForSite(site.ID)
	for toolName := range expectedOps {
		res, callErr := sess.CallTool(ctx, &mcp.CallToolParams{Name: toolName, Arguments: probeArgs[toolName]})
		if callErr != nil {
			t.Fatalf("CallTool(%s) protocol error: %v", toolName, callErr)
		}
		text := extractText(res)
		if !res.IsError || !strings.Contains(text, "authorization_required") {
			t.Fatalf("%s without port:scan grant: IsError=%v text=%q", toolName, res.IsError, text)
		}
	}
	if scanCount, recCount := snapshotCounts(); scanCount != 0 || recCount != 0 {
		t.Fatalf("authorization-denied calls reached plugin handler: portscan=%d recon=%d", scanCount, recCount)
	}

	if _, err := svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
		Scopes: []string{app.ScopePortScan},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission(port:scan): %v", err)
	}

	scanText := callToolOK(t, ctx, sess, "scan_risk_ports", map[string]any{
		"site_id":            site.ID,
		"ip":                 " 127.0.0.10 ",
		"ports":              []int{80},
		"timeout_ms":         500,
		"concurrency":        4,
		"grab_banners":       true,
		"fingerprint":        true,
		"banner_timeout_ms":  700,
		"banner_max_bytes":   1024,
		"udp_probe_ports":    []int{53},
		"udp_payload_hex":    "50 49 4e 47",
		"udp_timeout_ms":     400,
		"udp_max_bytes":      2048,
		"enhanced_budget_ms": 2500,
	})
	scanOut := mcpDecodeOutputMap(t, scanText)
	mcpAssertOpsecAnnotation(t, scanOut, opsec.OperationPortScan)
	var scanResp portscan.ScanResponse
	if err := json.Unmarshal([]byte(scanText), &scanResp); err != nil {
		t.Fatalf("decode scan_risk_ports response: %v", err)
	}
	if scanResp.IP != "127.0.0.10" || scanResp.Backend != "net" || scanResp.DurationMS != 12 || !scanResp.Enhanced {
		t.Fatalf("unexpected scan response header: %+v", scanResp)
	}
	if !reflect.DeepEqual(scanResp.OpenPorts, []int{80}) {
		t.Fatalf("scan open ports = %v, want [80]", scanResp.OpenPorts)
	}
	if len(scanResp.Banners) != 1 || scanResp.Banners[0].Port != 80 || scanResp.Banners[0].Banner != mcpHTTPBanner ||
		scanResp.Banners[0].BytesRead != len(mcpHTTPBanner) {
		t.Fatalf("unexpected scan banners: %+v", scanResp.Banners)
	}
	if len(scanResp.Fingerprints) != 1 || scanResp.Fingerprints[0].Product != "nginx" ||
		scanResp.Fingerprints[0].Version != "1.25" || scanResp.Fingerprints[0].Confidence != "high" {
		t.Fatalf("unexpected scan fingerprints: %+v", scanResp.Fingerprints)
	}
	if len(scanResp.UDPProbes) != 1 || scanResp.UDPProbes[0].Port != 53 || scanResp.UDPProbes[0].Status != "responded" ||
		scanResp.UDPProbes[0].ResponseText != "PONG" || scanResp.UDPProbes[0].Host != "127.0.0.10" ||
		scanResp.UDPProbes[0].SentHex != "50494e47" {
		t.Fatalf("unexpected scan UDP probes: %+v", scanResp.UDPProbes)
	}
	if !reflect.DeepEqual(scanResp.RespondedUDPPorts, []int{53}) {
		t.Fatalf("responded UDP ports = %v, want [53]", scanResp.RespondedUDPPorts)
	}
	if scanResp.Summary.TotalRequested != 1 || scanResp.Summary.CheckedCount != 1 || scanResp.Summary.OpenCount != 1 ||
		scanResp.Summary.BannerCount != 1 || scanResp.Summary.FingerprintCount != 1 ||
		scanResp.Summary.UDPProbeCount != 1 || scanResp.Summary.UDPRespondedCount != 1 {
		t.Fatalf("unexpected scan summary: %+v", scanResp.Summary)
	}

	mu.Lock()
	if len(portScanCalls) != 1 {
		mu.Unlock()
		t.Fatalf("portscan plugin call count = %d, want 1", len(portScanCalls))
	}
	scanCall := portScanCalls[0]
	mu.Unlock()
	if scanCall.pluginID != portscan.PluginID || scanCall.pluginVer != portscan.PluginVer || scanCall.ip != "127.0.0.10" {
		t.Fatalf("unexpected portscan plugin identity/ip: %+v", scanCall)
	}
	if !reflect.DeepEqual(scanCall.ports, []int{80}) || !reflect.DeepEqual(scanCall.udpPorts, []int{53}) {
		t.Fatalf("unexpected portscan packed ports=%v udp=%v", scanCall.ports, scanCall.udpPorts)
	}
	wantScanArgs := map[string]string{
		"ip": "127.0.0.10",
		"t":  "500",
		"c":  "1",
		"d":  "15000",
		"eh": "2500",
		"gb": "1",
		"bt": "700",
		"bb": "1024",
		"fp": "1",
		"ud": "1",
		"uh": "50494e47",
		"ut": "400",
		"um": "2048",
	}
	if !reflect.DeepEqual(scanCall.args, wantScanArgs) {
		t.Fatalf("unexpected portscan plugin args:\ngot  %#v\nwant %#v", scanCall.args, wantScanArgs)
	}

	type reconCase struct {
		tool         string
		args         map[string]any
		wantFlatArgs map[string]string
		check        func(t *testing.T, text string)
	}
	reconCases := []reconCase{
		{
			tool: "dns_bulk",
			args: map[string]any{
				"site_id":     site.ID,
				"names":       []string{"Example.COM.", "api.example.com", "example.com"},
				"record_type": "aaaa",
				"server":      "[10.0.0.53]",
				"server_port": 5353,
				"timeout_ms":  100,
				"concurrency": 12,
			},
			wantFlatArgs: map[string]string{
				"a":  "dns_bulk",
				"ns": `["Example.COM","api.example.com"]`,
				"rt": "AAAA",
				"rm": "dns",
				"s":  "10.0.0.53",
				"sp": "5353",
				"t":  "100",
				"c":  "12",
			},
			check: func(t *testing.T, text string) {
				var result recon.DNSBulkResult
				if err := json.Unmarshal([]byte(text), &result); err != nil {
					t.Fatalf("decode dns_bulk result: %v", err)
				}
				if result.Action != recon.ActionDNSBulk || result.Backend != "net" || result.RecordType != "AAAA" ||
					result.ResolverMode != recon.ResolverModeDNS || result.Server != "10.0.0.53" ||
					result.ServerPort != 5353 || result.Total != 2 ||
					result.Resolved != 2 || result.Failed != 0 || len(result.Results) != 2 {
					t.Fatalf("unexpected dns_bulk result: %+v", result)
				}
				if result.Results[0].Name != "Example.COM" || result.Results[1].Name != "api.example.com" ||
					len(result.Results[0].Answers) != 1 || result.Results[0].Answers[0].Type != "AAAA" {
					t.Fatalf("unexpected dns_bulk items: %+v", result.Results)
				}
			},
		},
		{
			tool: "dns_query",
			args: map[string]any{
				"site_id":     site.ID,
				"name":        "www.example.com.",
				"record_type": "mx",
				"server":      "8.8.8.8",
				"timeout_ms":  99999,
			},
			wantFlatArgs: map[string]string{
				"a":  "dns_query",
				"n":  "www.example.com",
				"rt": "MX",
				"rm": "dns",
				"s":  "8.8.8.8",
				"sp": "53",
				"t":  "10000",
			},
			check: func(t *testing.T, text string) {
				var result recon.DNSQueryResult
				if err := json.Unmarshal([]byte(text), &result); err != nil {
					t.Fatalf("decode dns_query result: %v", err)
				}
				if result.Action != recon.ActionDNSQuery || result.Backend != "net" || result.Query != "www.example.com" ||
					result.RecordType != "MX" || result.ResolverMode != recon.ResolverModeDNS ||
					result.Server != "8.8.8.8" || result.ServerPort != 53 ||
					result.Status != "noerror" || len(result.Answers) != 1 ||
					result.Authorities == nil || len(result.Authorities) != 0 ||
					result.Additionals == nil || len(result.Additionals) != 0 {
					t.Fatalf("unexpected dns_query result: %+v", result)
				}
				if result.Answers[0].Name != "www.example.com" || result.Answers[0].Type != "MX" ||
					result.Answers[0].Data != "192.0.2.1" {
					t.Fatalf("unexpected dns_query answers: %+v", result.Answers)
				}
			},
		},
		{
			tool: "dns_query",
			args: map[string]any{
				"site_id":       site.ID,
				"name":          "system.example.com",
				"resolver_mode": "system",
				"timeout_ms":    250,
			},
			wantFlatArgs: map[string]string{
				"a":  "dns_query",
				"n":  "system.example.com",
				"rt": "A",
				"rm": "system",
				"s":  "",
				"sp": "0",
				"t":  "250",
			},
			check: func(t *testing.T, text string) {
				var result recon.DNSQueryResult
				if err := json.Unmarshal([]byte(text), &result); err != nil {
					t.Fatalf("decode system dns_query result: %v", err)
				}
				if result.ResolverMode != recon.ResolverModeSystem || result.Method != "system_resolver" ||
					result.Server != "" || result.ServerPort != 0 || len(result.Addresses) != 1 ||
					result.AddressCount != 1 || result.Addresses[0] != "192.0.2.1" {
					t.Fatalf("unexpected system dns_query result: %+v", result)
				}
			},
		},
		{
			tool: "tcp_probe",
			args: map[string]any{
				"site_id":       site.ID,
				"host":          " [10.0.0.25] ",
				"port":          443,
				"payload_hex":   "16 03 01",
				"read_response": true,
				"timeout_ms":    50,
				"max_bytes":     10,
			},
			wantFlatArgs: map[string]string{
				"a":  "tcp_probe",
				"h":  "10.0.0.25",
				"p":  "443",
				"ph": "160301",
				"rr": "1",
				"t":  "100",
				"m":  "64",
			},
			check: func(t *testing.T, text string) {
				var result recon.TCPProbeResult
				if err := json.Unmarshal([]byte(text), &result); err != nil {
					t.Fatalf("decode tcp_probe result: %v", err)
				}
				if result.Action != recon.ActionTCPProbe || result.Backend != "net" || result.Host != "10.0.0.25" ||
					result.Port != 443 || result.Status != "connected" || !result.Reachable || !result.Connected ||
					result.LatencyMS != 1 || result.LocalAddress != "127.0.0.1:40000" ||
					result.SentHex != "160301" || result.SentBytes != 3 || !result.ReadResponse ||
					result.ResponseHex != "504f4e47" || result.ResponseBase64 != "UE9ORw==" ||
					result.ResponseText != "PONG" || result.ResponseBytes != 4 || result.ResponseTruncated {
					t.Fatalf("unexpected tcp_probe result: %+v", result)
				}
			},
		},
		{
			tool: "icmp_probe",
			args: map[string]any{
				"site_id":    site.ID,
				"host":       " [10.0.0.24] ",
				"timeout_ms": 50,
			},
			wantFlatArgs: map[string]string{
				"a": "icmp_probe",
				"h": "10.0.0.24",
				"t": "100",
			},
			check: func(t *testing.T, text string) {
				var result recon.ICMPProbeResult
				if err := json.Unmarshal([]byte(text), &result); err != nil {
					t.Fatalf("decode icmp_probe result: %v", err)
				}
				if result.Action != recon.ActionICMPProbe || result.Backend != "net" || result.Host != "10.0.0.24" ||
					result.Status != "reachable" || !result.Reachable || result.Method != "system_ping" ||
					result.Output != "Reply from 10.0.0.24: bytes=32 time=1ms" || result.OutputTruncated ||
					result.ExitCode == nil || *result.ExitCode != 0 || result.LatencyMS != 1 {
					t.Fatalf("unexpected icmp_probe result: %+v", result)
				}
			},
		},
		{
			tool: "udp_probe",
			args: map[string]any{
				"site_id":     site.ID,
				"host":        " [127.0.0.1] ",
				"port":        5353,
				"payload_hex": "50 49 4e 47",
				"timeout_ms":  50,
				"max_bytes":   10,
			},
			wantFlatArgs: map[string]string{
				"a":  "udp_probe",
				"h":  "127.0.0.1",
				"p":  "5353",
				"ph": "50494e47",
				"er": "1",
				"t":  "100",
				"m":  "64",
			},
			check: func(t *testing.T, text string) {
				var result recon.UDPProbeResult
				if err := json.Unmarshal([]byte(text), &result); err != nil {
					t.Fatalf("decode udp_probe result: %v", err)
				}
				if result.Action != recon.ActionUDPProbe || result.Backend != "net" || result.Host != "127.0.0.1" ||
					result.Port != 5353 || result.Status != "responded" || result.SentHex != "50494e47" ||
					!result.ExpectResponse || !result.ResponseReceived ||
					result.SentBytes != 4 || result.ResponseHex != "504f4e47" || result.ResponseBase64 != "UE9ORw==" ||
					result.ResponseText != "PONG" || result.ResponseBytes != 4 || result.Source != "udp" ||
					result.Service != "echo" {
					t.Fatalf("unexpected udp_probe result: %+v", result)
				}
			},
		},
		{
			tool: "udp_probe",
			args: map[string]any{
				"site_id":         site.ID,
				"host":            "127.0.0.1",
				"port":            9999,
				"payload_hex":     "68 69",
				"expect_response": false,
				"timeout_ms":      150,
				"max_bytes":       100,
			},
			wantFlatArgs: map[string]string{
				"a":  "udp_probe",
				"h":  "127.0.0.1",
				"p":  "9999",
				"ph": "6869",
				"er": "0",
				"t":  "150",
				"m":  "100",
			},
			check: func(t *testing.T, text string) {
				var result recon.UDPProbeResult
				if err := json.Unmarshal([]byte(text), &result); err != nil {
					t.Fatalf("decode fire-and-forget udp_probe result: %v", err)
				}
				if result.Action != recon.ActionUDPProbe || result.Status != "sent" ||
					result.ExpectResponse || result.ResponseReceived || result.SentBytes != 2 ||
					result.ResponseBytes != 0 || result.ResponseText != "" {
					t.Fatalf("unexpected fire-and-forget udp_probe result: %+v", result)
				}
			},
		},
		{
			tool: "smb_probe",
			args: map[string]any{
				"site_id":    site.ID,
				"host":       "10.0.0.20",
				"timeout_ms": 50,
			},
			wantFlatArgs: map[string]string{
				"a": "smb_probe",
				"h": "10.0.0.20",
				"p": "445",
				"t": "200",
			},
			check: func(t *testing.T, text string) {
				var result recon.SMBProbeResult
				if err := json.Unmarshal([]byte(text), &result); err != nil {
					t.Fatalf("decode smb_probe result: %v", err)
				}
				if result.Action != recon.ActionSMBProbe || result.Backend != "net" || result.Host != "10.0.0.20" ||
					result.Port != 445 || result.Status != "ok" || result.SMBVersion != "SMB 3.1.1" ||
					result.Dialect != "3.1.1" || result.DialectID != 784 || !result.SigningRequired ||
					!result.SigningEnabled || result.ServerGUID != "11223344-5566-7788-99aa-bbccddeeff00" ||
					result.Capabilities != 785 || result.MaxTransactSize != 65536 || result.SecurityBlobHex != "aabbcc" {
					t.Fatalf("unexpected smb_probe result: %+v", result)
				}
			},
		},
		{
			tool: "netbios_probe",
			args: map[string]any{
				"site_id":    site.ID,
				"host":       "10.0.0.21",
				"timeout_ms": 2500,
			},
			wantFlatArgs: map[string]string{
				"a": "netbios_probe",
				"h": "10.0.0.21",
				"p": "137",
				"t": "2500",
			},
			check: func(t *testing.T, text string) {
				var result recon.NetBIOSProbeResult
				if err := json.Unmarshal([]byte(text), &result); err != nil {
					t.Fatalf("decode netbios_probe result: %v", err)
				}
				if result.Action != recon.ActionNetBIOS || result.Backend != "net" || result.Host != "10.0.0.21" ||
					result.Port != 137 || result.Status != "ok" || result.NameCount != 1 ||
					result.NetBIOSName != "NBHOST" || result.Workgroup != "WORKGROUP" ||
					result.MACAddress != "00:11:22:33:44:55" || result.TransactionID != 4660 ||
					result.Flags != 34048 || len(result.Names) != 1 {
					t.Fatalf("unexpected netbios_probe result: %+v", result)
				}
			},
		},
		{
			tool: "oxid_probe",
			args: map[string]any{
				"site_id":    site.ID,
				"host":       "10.0.0.22",
				"port":       1135,
				"timeout_ms": 3000,
			},
			wantFlatArgs: map[string]string{
				"a": "oxid_probe",
				"h": "10.0.0.22",
				"p": "1135",
				"t": "3000",
			},
			check: func(t *testing.T, text string) {
				var result recon.OXIDProbeResult
				if err := json.Unmarshal([]byte(text), &result); err != nil {
					t.Fatalf("decode oxid_probe result: %v", err)
				}
				if result.Action != recon.ActionOXIDProbe || result.Backend != "net" || result.Host != "10.0.0.22" ||
					result.Port != 1135 || result.Status != "ok" || result.Endpoint != "epmapper" ||
					result.InterfaceUUID != "e1af8308-5d1f-11c9-91a4-08002b14a0fa" || !result.ServerAlive ||
					len(result.Bindings) != 1 || result.Bindings[0].Protocol != "ncacn_ip_tcp" ||
					result.Bindings[0].Port != 135 {
					t.Fatalf("unexpected oxid_probe result: %+v", result)
				}
			},
		},
		{
			tool: "ms17_probe",
			args: map[string]any{
				"site_id":    site.ID,
				"host":       "10.0.0.23",
				"timeout_ms": 4000,
			},
			wantFlatArgs: map[string]string{
				"a": "ms17_probe",
				"h": "10.0.0.23",
				"p": "445",
				"t": "4000",
			},
			check: func(t *testing.T, text string) {
				var result recon.MS17ProbeResult
				if err := json.Unmarshal([]byte(text), &result); err != nil {
					t.Fatalf("decode ms17_probe result: %v", err)
				}
				if result.Action != recon.ActionMS17Probe || result.Backend != "net" || result.Host != "10.0.0.23" ||
					result.Port != 445 || result.Status != "patched" || result.Vulnerable == nil || *result.Vulnerable || !result.AccessDenied ||
					result.NTStatusHex != "c0000022" || result.NTStatusName != "STATUS_ACCESS_DENIED" ||
					!result.Smb1Negotiated || !result.SessionSetup || !result.TreeConnect ||
					!result.PipeProbeSent || len(result.Frames) != 1 || result.Frames[0].Step != "negotiate" {
					t.Fatalf("unexpected ms17_probe result: %+v", result)
				}
			},
		},
	}

	for _, tc := range reconCases {
		text := callToolOK(t, ctx, sess, tc.tool, tc.args)
		out := mcpDecodeOutputMap(t, text)
		mcpAssertOpsecAnnotation(t, out, expectedOps[tc.tool])
		tc.check(t, text)

		mu.Lock()
		callCount := len(reconCalls)
		var last mcpReconCall
		if callCount > 0 {
			last = reconCalls[callCount-1]
		}
		mu.Unlock()
		if last.pluginID != recon.PluginID || last.pluginVer != recon.PluginVer {
			t.Fatalf("%s unexpected plugin identity: %+v", tc.tool, last)
		}
		if !reflect.DeepEqual(last.args, tc.wantFlatArgs) {
			t.Fatalf("%s unexpected plugin args:\ngot  %#v\nwant %#v", tc.tool, last.args, tc.wantFlatArgs)
		}
	}
	mu.Lock()
	totalReconCalls := len(reconCalls)
	mu.Unlock()
	if totalReconCalls != len(reconCases) {
		t.Fatalf("recon plugin call count = %d, want %d", totalReconCalls, len(reconCases))
	}

	if _, err := svc.SetOpsecEnabled(ctx, app.AdminActor(), false); err != nil {
		t.Fatalf("disable OPSEC: %v", err)
	}
	disabledTools := mcpListTools(t, ctx, sess)
	for toolName := range expectedOps {
		tool, ok := disabledTools[toolName]
		if !ok {
			t.Fatalf("disabled ListTools missing %q", toolName)
		}
		if strings.Contains(tool.Description, "[NO OPSEC]") {
			t.Fatalf("%q description still prefixed when OPSEC disabled: %q", toolName, tool.Description)
		}
	}
	disabledReconText := callToolOK(t, ctx, sess, "smb_probe", map[string]any{
		"site_id": site.ID,
		"host":    "10.0.0.20",
	})
	mcpAssertNoOpsecAnnotation(t, mcpDecodeOutputMap(t, disabledReconText))
	disabledScanText := callToolOK(t, ctx, sess, "scan_risk_ports", map[string]any{
		"site_id": site.ID,
		"ip":      "127.0.0.10",
		"ports":   []int{80},
	})
	mcpAssertNoOpsecAnnotation(t, mcpDecodeOutputMap(t, disabledScanText))

	if _, err := svc.SetOpsecEnabled(ctx, app.AdminActor(), true); err != nil {
		t.Fatalf("enable OPSEC: %v", err)
	}
	reenabledTools := mcpListTools(t, ctx, sess)
	for toolName := range expectedOps {
		tool, ok := reenabledTools[toolName]
		if !ok {
			t.Fatalf("re-enabled ListTools missing %q", toolName)
		}
		if !strings.HasPrefix(tool.Description, "[NO OPSEC] ") {
			t.Fatalf("%q description missing NO OPSEC prefix after re-enable: %q", toolName, tool.Description)
		}
	}
	reenabledText := callToolOK(t, ctx, sess, "ms17_probe", map[string]any{
		"site_id":    site.ID,
		"host":       "10.0.0.23",
		"timeout_ms": 4000,
	})
	mcpAssertOpsecAnnotation(t, mcpDecodeOutputMap(t, reenabledText), opsec.OperationMS17Probe)

	mu.Lock()
	beforeInvalid := len(reconCalls)
	mu.Unlock()
	invalidRes, invalidErr := sess.CallTool(ctx, &mcp.CallToolParams{
		Name: "smb_probe",
		Arguments: map[string]any{
			"site_id": site.ID,
			"host":    "bad host",
		},
	})
	if invalidErr != nil {
		t.Fatalf("CallTool(invalid smb_probe) protocol error: %v", invalidErr)
	}
	invalidText := extractText(invalidRes)
	if !invalidRes.IsError || !strings.Contains(invalidText, "invalid_host") {
		t.Fatalf("invalid smb_probe: IsError=%v text=%q", invalidRes.IsError, invalidText)
	}
	if strings.Contains(invalidText, "opsec_warning") || strings.Contains(invalidText, "opsec_operation") {
		t.Fatalf("error tool result unexpectedly carried OPSEC annotation: %q", invalidText)
	}
	mu.Lock()
	afterInvalid := len(reconCalls)
	mu.Unlock()
	if afterInvalid != beforeInvalid {
		t.Fatalf("invalid recon request reached plugin handler: before=%d after=%d", beforeInvalid, afterInvalid)
	}
}
