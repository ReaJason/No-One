package testkit

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"noone/internal/app"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/sessiontest"
	"noone/internal/portscan"
	"noone/internal/recon"
	"noone/internal/store"
)

type PortScanCall struct {
	PluginID, PluginVer, IP string
	Args                    map[string]string
	Ports, UDPPorts         []int
}

type ReconCall struct {
	PluginID, PluginVer, Action string
	Args                        map[string]string
}

func OpenTestApp(tb testing.TB, opts ...app.Options) *app.Service {
	tb.Helper()
	var cfg app.Options
	if len(opts) > 0 {
		cfg = opts[0]
	}
	if strings.TrimSpace(cfg.WorkspaceDir) == "" {
		cfg.WorkspaceDir = tb.TempDir()
	}
	if cfg.PingTimeout <= 0 {
		cfg.PingTimeout = 2 * time.Second
	}
	if cfg.CollectTimeout <= 0 {
		cfg.CollectTimeout = 5 * time.Second
	}
	if cfg.FileTimeout <= 0 {
		cfg.FileTimeout = 5 * time.Second
	}
	svc, err := app.Open(cfg)
	if err != nil {
		tb.Fatalf("app.Open: %v", err)
	}
	tb.Cleanup(func() { _ = svc.Close() })
	return svc
}

func CreateConnectedSite(tb testing.TB, svc *app.Service, runtimeName string, handler sessiontest.Handler) (*store.Site, *httptest.Server) {
	tb.Helper()
	ctx := context.Background()
	if handler == nil {
		handler = func(_ context.Context, _ map[string]any) map[string]any {
			return map[string]any{"status": "error", "error_code": "unexpected_plugin"}
		}
	}
	site, err := svc.CreateSite(ctx, app.CreateSiteInput{Name: "TestKit-" + runtimeName, Runtime: runtimeName})
	if err != nil {
		tb.Fatalf("CreateSite: %v", err)
	}
	psk, err := hex.DecodeString(site.PSKHex)
	if err != nil {
		tb.Fatalf("decode site PSK: %v", err)
	}
	srv, _ := sessiontest.NewServer(tb, psk, handler)
	updated, err := svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &srv.URL})
	if err != nil {
		tb.Fatalf("UpdateSite endpoint: %v", err)
	}
	return updated, srv
}

func rawBytes(v any) []byte {
	switch typed := v.(type) {
	case []byte:
		return typed
	case string:
		return []byte(typed)
	default:
		return nil
	}
}

func scalarArgs(args map[string]any, skipKeys ...string) map[string]string {
	out := make(map[string]string, len(args))
	for k, v := range args {
		out[k] = ntlv.ScalarString(v)
	}
	for _, k := range skipKeys {
		delete(out, k)
	}
	return out
}

func PortScanOKResponse(openPorts []int, checked int, banners []portscan.BannerCapture, fingerprints []portscan.ServiceFingerprint, udpProbes []portscan.UDPProbeResult) map[string]any {
	if banners == nil {
		banners = []portscan.BannerCapture{}
	}
	if fingerprints == nil {
		fingerprints = []portscan.ServiceFingerprint{}
	}
	if udpProbes == nil {
		udpProbes = []portscan.UDPProbeResult{}
	}
	bnRaw, _ := json.Marshal(banners)
	fpRaw, _ := json.Marshal(fingerprints)
	urRaw, _ := json.Marshal(udpProbes)
	return map[string]any{
		"status": "ok", "runtime": "nodejs", "cache_mode": "vm_context", "duration_ms": int64(5),
		"data": map[string]any{
			"ok": "1", "o": portscan.PackPorts(openPorts), "n": strconv.Itoa(checked),
			"ms": "12", "b": "net", "bn": string(bnRaw), "fp": string(fpRaw), "ur": string(urRaw),
		},
	}
}

func PortScanErrorResponse(code, message string) map[string]any {
	return map[string]any{
		"status": "ok", "runtime": "nodejs", "cache_mode": "vm_context", "duration_ms": int64(4),
		"data": map[string]any{"ok": "0", "error_code": code, "error_message": message},
	}
}

func DefaultPortScanResponder(bannerText, udpText string) func(context.Context, PortScanCall) map[string]any {
	if bannerText == "" {
		bannerText = "HTTP/1.1 200 OK\r\nServer: testkit-http\r\n\r\n"
	}
	if udpText == "" {
		udpText = "PONG"
	}
	return func(_ context.Context, call PortScanCall) map[string]any {
		if call.IP == "127.0.0.2" {
			return PortScanErrorResponse("probe_failed", "refused")
		}
		var openPorts []int
		for _, p := range call.Ports {
			if p == 80 {
				openPorts = append(openPorts, p)
			}
		}
		var banners []portscan.BannerCapture
		if call.Args["gb"] == "1" && len(openPorts) > 0 {
			banners = append(banners, portscan.BannerCapture{
				Port: 80, Banner: bannerText, RawHex: hex.EncodeToString([]byte(bannerText)), BytesRead: len(bannerText), DurationMS: 1,
			})
		}
		var fingerprints []portscan.ServiceFingerprint
		if call.Args["fp"] == "1" && len(openPorts) > 0 {
			fingerprints = append(fingerprints, portscan.ServiceFingerprint{
				Port: 80, Service: "http", Product: "nginx", Version: "1.25", Confidence: "high", Evidence: []string{"banner"},
			})
		}
		var udpProbes []portscan.UDPProbeResult
		if call.Args["ud"] == "1" {
			sentHex := call.Args["uh"]
			sentRaw, _ := hex.DecodeString(sentHex)
			ports := call.UDPPorts
			if len(ports) == 0 {
				ports = []int{53}
			}
			for _, port := range ports {
				udpProbes = append(udpProbes, portscan.UDPProbeResult{
					Host: call.IP, Port: port, Status: "responded", SentHex: sentHex, SentBytes: len(sentRaw),
					ResponseHex: hex.EncodeToString([]byte(udpText)), ResponseText: udpText, ResponseBytes: len(udpText),
					Source: "udp", Service: "dns", DurationMS: 2,
				})
			}
		}
		return PortScanOKResponse(openPorts, len(call.Ports), banners, fingerprints, udpProbes)
	}
}

func ReconOKResponse(result any) map[string]any {
	encoded, _ := json.Marshal(result)
	return map[string]any{
		"status": "ok", "runtime": "nodejs", "cache_mode": "vm_context", "duration_ms": int64(6),
		"data": map[string]any{"ok": "1", "result": string(encoded), "b": "net", "ms": "12"},
	}
}

func ReconErrorResponse(code, message string) map[string]any {
	return map[string]any{
		"status": "ok", "runtime": "nodejs", "cache_mode": "vm_context", "duration_ms": int64(5),
		"data": map[string]any{"ok": "0", "error_code": code, "error_message": message},
	}
}

func DefaultReconResponder(_ context.Context, call ReconCall) map[string]any {
	switch call.Action {
	case recon.ActionDNSBulk:
		var names []string
		_ = json.Unmarshal([]byte(call.Args["ns"]), &names)
		rt := call.Args["rt"]
		if rt == "" {
			rt = "A"
		}
		sp, _ := strconv.Atoi(call.Args["sp"])
		items := make([]map[string]any, 0, len(names))
		for _, n := range names {
			items = append(items, map[string]any{"name": n, "status": "ok", "answers": []map[string]any{{"name": n, "type": rt, "ttl": 60, "data": "192.0.2.1"}}})
		}
		return ReconOKResponse(map[string]any{"record_type": rt, "resolver_mode": call.Args["rm"], "server": call.Args["s"], "server_port": sp, "total": len(names), "resolved": len(names), "failed": 0, "duration_ms": 4, "results": items})
	case recon.ActionDNSQuery:
		name, rt := call.Args["n"], call.Args["rt"]
		if rt == "" {
			rt = "A"
		}
		sp, _ := strconv.Atoi(call.Args["sp"])
		return ReconOKResponse(map[string]any{"query": name, "record_type": rt, "resolver_mode": call.Args["rm"], "server": call.Args["s"], "server_port": sp, "status": "noerror", "rcode": 0, "rcode_name": "NOERROR", "duration_ms": 3, "answers": []map[string]any{{"name": name, "type": rt, "class": "IN", "ttl": 60, "data": "192.0.2.1"}}})
	case recon.ActionTCPProbe:
		sentRaw, _ := hex.DecodeString(call.Args["ph"])
		return ReconOKResponse(map[string]any{"status": "connected", "reachable": true, "connected": true, "latency_ms": 2, "local_address": "127.0.0.1:40000", "sent_hex": call.Args["ph"], "sent_bytes": len(sentRaw), "response_text": "PONG", "response_bytes": 4, "duration_ms": 4})
	case recon.ActionICMPProbe:
		return ReconOKResponse(map[string]any{"status": "reachable", "reachable": true, "method": "system_ping", "output": "Reply from " + call.Args["h"], "exit_code": 0, "latency_ms": 1, "duration_ms": 2})
	case recon.ActionUDPProbe:
		sentRaw, _ := hex.DecodeString(call.Args["ph"])
		status, respBytes, respText := "responded", 4, "PONG"
		if call.Args["er"] == "0" {
			status, respBytes, respText = "sent", 0, ""
		}
		return ReconOKResponse(map[string]any{"status": status, "sent_hex": call.Args["ph"], "sent_bytes": len(sentRaw), "response_text": respText, "response_bytes": respBytes, "source": "udp", "service": "echo", "duration_ms": 2})
	case recon.ActionSMBProbe:
		return ReconOKResponse(map[string]any{"status": "ok", "smb_version": "SMB 3.1.1", "dialect": "3.1.1", "dialect_id": 784, "smb_status_hex": "00000000", "signing_required": true, "signing_enabled": true, "duration_ms": 4})
	case recon.ActionNetBIOS:
		return ReconOKResponse(map[string]any{"status": "ok", "name_count": 1, "netbios_name": "HOST", "workgroup": "WG", "mac_address": "00:11:22:33:44:55", "duration_ms": 2})
	case recon.ActionOXIDProbe:
		return ReconOKResponse(map[string]any{"status": "ok", "endpoint": "epmapper", "interface_uuid": "e1af8308-5d1f-11c9-91a4-08002b14a0fa", "server_alive": true, "duration_ms": 2})
	case recon.ActionMS17Probe:
		return ReconOKResponse(map[string]any{"status": "patched", "vulnerable": false, "access_denied": true, "nt_status_hex": "c0000022", "smb1_negotiated": true, "pipe_probe_sent": true, "duration_ms": 3})
	default:
		return map[string]any{"status": "error", "error_code": "unexpected_action", "error_detail": call.Action}
	}
}

func NewScanReconHandler(onPortScan func(context.Context, PortScanCall) map[string]any, onRecon func(context.Context, ReconCall) map[string]any) sessiontest.Handler {
	if onPortScan == nil {
		onPortScan = DefaultPortScanResponder("", "")
	}
	if onRecon == nil {
		onRecon = DefaultReconResponder
	}
	return func(ctx context.Context, request map[string]any) map[string]any {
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
			ports, err := portscan.UnpackPortsStrict(rawBytes(args["p"]))
			if err != nil {
				return map[string]any{"status": "error", "error_code": "invalid_ports", "error_detail": err.Error()}
			}
			udpPorts, err := portscan.UnpackPortsStrict(rawBytes(args["up"]))
			if err != nil {
				return map[string]any{"status": "error", "error_code": "invalid_udp_ports", "error_detail": err.Error()}
			}
			return onPortScan(ctx, PortScanCall{PluginID: pluginID, PluginVer: pluginVer, IP: strings.TrimSpace(ntlv.ScalarString(args["ip"])), Args: scalarArgs(args, "p", "up"), Ports: ports, UDPPorts: udpPorts})
		case recon.PluginID:
			if pluginVer != recon.PluginVer {
				return map[string]any{"status": "error", "error_code": "unexpected_version", "error_detail": pluginVer}
			}
			return onRecon(ctx, ReconCall{PluginID: pluginID, PluginVer: pluginVer, Action: ntlv.ScalarString(args["a"]), Args: scalarArgs(args)})
		default:
			return map[string]any{"status": "error", "error_code": "unexpected_plugin", "error_detail": pluginID}
		}
	}
}
