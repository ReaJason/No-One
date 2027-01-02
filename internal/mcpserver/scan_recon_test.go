package mcpserver_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"noone/internal/app"
	"noone/internal/mcpserver"
	"noone/internal/opsec"
	"noone/internal/portscan"
	"noone/internal/recon"
	"noone/internal/testkit"
)

func mcpListToolsByName(t *testing.T, ctx context.Context, sess *mcp.ClientSession) map[string]*mcp.Tool {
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

func mcpToolProperties(t *testing.T, tool *mcp.Tool) map[string]any {
	t.Helper()
	raw, err := json.Marshal(tool.InputSchema)
	if err != nil {
		t.Fatalf("marshal schema for %s: %v", tool.Name, err)
	}
	var doc struct {
		Properties map[string]any `json:"properties"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("decode schema for %s: %v", tool.Name, err)
	}
	return doc.Properties
}

func mcpDecodeJSONMap(t *testing.T, text string) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("decode tool output JSON %q: %v", text, err)
	}
	return out
}

func TestMCPScanAndReconAdapterContracts(t *testing.T) {
	ctx := context.Background()
	svc := testkit.OpenTestApp(t)
	issued, err := svc.RotateMCPKey(ctx)
	if err != nil {
		t.Fatalf("RotateMCPKey: %v", err)
	}

	rawBanner := "HTTP/1.1 200 OK\r\nAuthorization: Bearer mcp_p@ss:w'rd$1\r\n\r\n"
	rawUDP := "UDP_SECRET:k=v@127.0.0.1"
	var pluginCalls atomic.Int32
	site, _ := testkit.CreateConnectedSite(t, svc, "nodejs", testkit.NewScanReconHandler(
		func(rctx context.Context, call testkit.PortScanCall) map[string]any {
			pluginCalls.Add(1)
			return testkit.DefaultPortScanResponder(rawBanner, rawUDP)(rctx, call)
		},
		func(rctx context.Context, call testkit.ReconCall) map[string]any {
			pluginCalls.Add(1)
			return testkit.DefaultReconResponder(rctx, call)
		},
	))

	mcpSrv := mcpserver.New(svc)
	st, err := mcpSrv.Start("127.0.0.1:0")
	if err != nil {
		t.Fatalf("start mcp server: %v", err)
	}
	defer func() { _ = mcpSrv.Stop(ctx) }()
	sess := connectMCP(t, st.URL, issued.Token)

	// 1. Catalog, schema binding, and dynamic [NO OPSEC] description prefixing.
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
	specs := make(map[string]mcpserver.ToolSpec)
	for _, spec := range mcpSrv.Tools() {
		specs[spec.Name] = spec
	}
	tools := mcpListToolsByName(t, ctx, sess)
	for name := range expectedOps {
		spec, ok := specs[name]
		if !ok || spec.RequiredScope != app.ScopePortScan {
			t.Fatalf("tool %q missing or wrong scope: %+v", name, spec)
		}
		tool, ok := tools[name]
		if !ok || !strings.HasPrefix(tool.Description, "[NO OPSEC] ") {
			t.Fatalf("tool %q missing [NO OPSEC] description: %+v", name, tool)
		}
	}
	for _, prop := range []string{"site_id", "ip", "ports", "grab_banners", "fingerprint", "udp_probe_ports", "udp_payload_hex"} {
		if _, ok := mcpToolProperties(t, tools["scan_risk_ports"])[prop]; !ok {
			t.Fatalf("scan_risk_ports schema missing %q", prop)
		}
	}

	// 2. Scope, unknown-site, and archived-site denials produce zero outbound plugin calls.
	res, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "scan_risk_ports",
		Arguments: map[string]any{"site_id": site.ID, "ip": "127.0.0.1", "ports": []int{80}},
	})
	if err != nil || !res.IsError || !strings.Contains(extractText(res), "authorization_required") {
		t.Fatalf("expected authorization_required, err=%v text=%q", err, extractText(res))
	}
	if _, err := svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopePortScan},
		AllowedRoots: []string{"/sandbox"},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission: %v", err)
	}
	if _, err := svc.ArchiveSite(ctx, site.ID); err != nil {
		t.Fatalf("ArchiveSite: %v", err)
	}
	res, err = sess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "smb_probe",
		Arguments: map[string]any{"site_id": site.ID, "host": "127.0.0.1"},
	})
	if err != nil || !res.IsError || !strings.Contains(extractText(res), "site_archived") {
		t.Fatalf("expected site_archived, err=%v text=%q", err, extractText(res))
	}
	if _, err := svc.UnarchiveSite(ctx, site.ID); err != nil {
		t.Fatalf("UnarchiveSite: %v", err)
	}
	res, err = sess.CallTool(ctx, &mcp.CallToolParams{
		Name:      "smb_probe",
		Arguments: map[string]any{"site_id": site.ID, "host": "bad host"},
	})
	if err != nil || !res.IsError || !strings.Contains(extractText(res), "invalid_host") || strings.Contains(extractText(res), "opsec_warning") {
		t.Fatalf("expected invalid_host without opsec annotation, err=%v text=%q", err, extractText(res))
	}
	if got := pluginCalls.Load(); got != 0 {
		t.Fatalf("denied/invalid MCP requests invoked plugin %d times, want 0", got)
	}

	// 3. Permitted wire execution returns unredacted plaintext outputs + OPSEC warning annotations.
	scanText := callToolOK(t, ctx, sess, "scan_risk_ports", map[string]any{
		"site_id":         site.ID,
		"ip":              "127.0.0.10",
		"ports":           []int{80},
		"grab_banners":    true,
		"fingerprint":     true,
		"udp_probe_ports": []int{53},
		"udp_payload_hex": "50 49 4e 47",
	})
	scanMap := mcpDecodeJSONMap(t, scanText)
	scanWarn, _ := scanMap["opsec_warning"].(string)
	if scanMap["opsec_operation"] != opsec.OperationPortScan || !strings.HasPrefix(scanWarn, "NO OPSEC: ") {
		t.Fatalf("missing opsec annotation on scan_risk_ports: %#v", scanMap)
	}
	var scanResp portscan.ScanResponse
	if err := json.Unmarshal([]byte(scanText), &scanResp); err != nil {
		t.Fatalf("decode scan response: %v", err)
	}
	if len(scanResp.Banners) != 1 || scanResp.Banners[0].Banner != rawBanner ||
		len(scanResp.UDPProbes) != 1 || scanResp.UDPProbes[0].ResponseText != rawUDP {
		t.Fatalf("unredacted scan payload mismatch: %+v", scanResp)
	}

	dnsText := callToolOK(t, ctx, sess, "dns_query", map[string]any{
		"site_id": site.ID, "name": "www.example.com.", "record_type": "mx", "server": "8.8.8.8",
	})
	var dnsResp recon.DNSQueryResult
	if err := json.Unmarshal([]byte(dnsText), &dnsResp); err != nil || dnsResp.Query != "www.example.com" || dnsResp.RecordType != "MX" {
		t.Fatalf("unexpected dns_query response: %+v err=%v", dnsResp, err)
	}
	if mcpDecodeJSONMap(t, dnsText)["opsec_operation"] != opsec.OperationDNSQuery {
		t.Fatalf("missing opsec_operation on dns_query: %s", dnsText)
	}

	// 4. OPSEC runtime toggle strips/restores tool description prefix and output annotations.
	if _, err := svc.SetOpsecEnabled(ctx, app.AdminActor(), false); err != nil {
		t.Fatalf("disable opsec: %v", err)
	}
	if strings.Contains(mcpListToolsByName(t, ctx, sess)["smb_probe"].Description, "[NO OPSEC]") {
		t.Fatal("expected [NO OPSEC] stripped when OPSEC disabled")
	}
	smbDisabledMap := mcpDecodeJSONMap(t, callToolOK(t, ctx, sess, "smb_probe", map[string]any{"site_id": site.ID, "host": "127.0.0.1"}))
	if _, exists := smbDisabledMap["opsec_warning"]; exists {
		t.Fatalf("unexpected opsec_warning when OPSEC disabled: %#v", smbDisabledMap)
	}
	_, _ = svc.SetOpsecEnabled(ctx, app.AdminActor(), true)

	// 5. Client cancellation propagates downstream to an in-flight scan/recon request.
	entered := make(chan struct{})
	aborted := make(chan struct{})
	var enterOnce sync.Once
	slowSite, _ := testkit.CreateConnectedSite(t, svc, "nodejs", testkit.NewScanReconHandler(
		nil,
		func(rctx context.Context, _ testkit.ReconCall) map[string]any {
			enterOnce.Do(func() { close(entered) })
			<-rctx.Done()
			close(aborted)
			return map[string]any{"status": "error", "error_code": "canceled"}
		},
	))
	_, _ = svc.SetMCPSitePermission(ctx, slowSite.ID, app.MCPSitePermissionInput{Scopes: []string{app.ScopePortScan}})
	callCtx, cancel := context.WithCancel(ctx)
	go func() {
		_, _ = sess.CallTool(callCtx, &mcp.CallToolParams{
			Name:      "icmp_probe",
			Arguments: map[string]any{"site_id": slowSite.ID, "host": "127.0.0.1"},
		})
	}()
	<-entered
	cancel()
	select {
	case <-aborted:
	case <-time.After(2 * time.Second):
		t.Fatal("MCP request cancellation did not propagate to downstream recon plugin")
	}
}
