package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"strings"
	"sync"
	"testing"

	"noone/internal/comm/ntlv"
	"noone/internal/comm/sessiontest"
	"noone/internal/opsec"
	"noone/internal/recon"
	"noone/internal/store"
)

func newPSAppReconHandler(onCall func(context.Context, string, map[string]any) map[string]any) sessiontest.Handler {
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

func psAppReconSessionData(data map[string]any) map[string]any {
	return map[string]any{
		"status":      "ok",
		"runtime":     "nodejs",
		"cache_mode":  "vm_context",
		"duration_ms": int64(6),
		"data":        data,
	}
}

func psAppReconPluginOK(result any, backend, durationMS string) map[string]any {
	encoded, _ := json.Marshal(result)
	data := map[string]any{
		"ok":     "1",
		"result": string(encoded),
		"b":      backend,
		"ms":     durationMS,
	}
	return psAppReconSessionData(data)
}

func psAppReconRawData(data map[string]any) map[string]any {
	return psAppReconSessionData(data)
}

func TestAppReconNineOperationsSuccessAndActivity(t *testing.T) {
	ctx := context.Background()
	svc := openPSAppService(t)
	var mu sync.Mutex
	captured := make([]map[string]any, 0, 12)
	handler := newPSAppReconHandler(func(_ context.Context, action string, args map[string]any) map[string]any {
		copied := make(map[string]any, len(args))
		maps.Copy(copied, args)
		mu.Lock()
		captured = append(captured, copied)
		mu.Unlock()
		switch action {
		case recon.ActionDNSBulk:
			return psAppReconPluginOK(map[string]any{
				"record_type": "AAAA", "resolver_mode": "dns", "server": "10.0.0.53", "server_port": 5353,
				"total": 2, "resolved": 1, "failed": 1, "duration_ms": 12,
				"results": []map[string]any{
					{"name": "Example.COM", "status": "ok", "answers": []map[string]any{{"name": "Example.COM", "type": "AAAA", "ttl": 60, "data": "2001:db8::1"}}},
					{"name": "api.example.com", "status": "nxdomain", "error_code": "nxdomain", "error_message": "name not found"},
				},
			}, "net", "12")
		case recon.ActionDNSQuery:
			return psAppReconPluginOK(map[string]any{
				"query": "www.example.com", "record_type": "MX", "resolver_mode": "dns",
				"server": "8.8.8.8", "server_port": 53,
				"status": "noerror", "rcode": 0, "rcode_name": "NOERROR", "truncated": false, "duration_ms": 8,
				"answers": []map[string]any{{"name": "www.example.com", "type": "MX", "class": "IN", "ttl": 300, "data": "10 mail.example.com"}},
			}, "net", "8")
		case recon.ActionTCPProbe:
			return psAppReconPluginOK(map[string]any{
				"status": "connected", "reachable": true, "connected": true, "latency_ms": 3,
				"local_address": "127.0.0.1:40000", "sent_bytes": 4, "response_bytes": 6,
				"response_text": "PONG\n", "response_truncated": false, "duration_ms": 6,
			}, "net", "6")
		case recon.ActionICMPProbe:
			return psAppReconPluginOK(map[string]any{
				"status": "reachable", "reachable": true, "method": "system_ping",
				"output": "Reply from 127.0.0.1", "output_truncated": false, "exit_code": 0,
				"latency_ms": 2, "duration_ms": 4,
			}, "net", "4")
		case recon.ActionUDPProbe:
			return psAppReconPluginOK(map[string]any{
				"port": 5353, "status": "responded", "sent_bytes": 4, "sent_hex": "50494e47",
				"response_bytes": 6, "response_hex": "504f4e470a", "response_text": "PONG\n",
				"source": "udp", "service": "echo", "duration_ms": 5,
			}, "net", "5")
		case recon.ActionSMBProbe:
			return psAppReconPluginOK(map[string]any{
				"status": "ok", "smb_version": "SMB 3.1.1", "dialect": "3.1.1", "dialect_id": 784,
				"smb_status_hex": "00000000", "signing_required": true, "signing_enabled": true, "duration_ms": 15,
			}, "net", "15")
		case recon.ActionNetBIOS:
			return psAppReconPluginOK(map[string]any{
				"status": "ok", "name_count": 2, "netbios_name": "WORKSTATION", "workgroup": "CORP",
				"mac_address": "00:11:22:33:44:55", "duration_ms": 10,
			}, "net", "10")
		case recon.ActionOXIDProbe:
			return psAppReconPluginOK(map[string]any{
				"status": "ok", "endpoint": "epmapper", "interface_uuid": "e1af8308-5d1f-11c9-91a4-08002b14a0fa",
				"server_alive": true, "duration_ms": 9,
				"bindings": []map[string]any{{"protocol": "ncacn_ip_tcp", "network_address": "127.0.0.1", "port": 135}},
			}, "net", "9")
		case recon.ActionMS17Probe:
			return psAppReconPluginOK(map[string]any{
				"status": "patched", "vulnerable": false, "access_denied": true, "nt_status": 0xc0000022, "nt_status_hex": "c0000022",
				"smb1_negotiated": true, "pipe_probe_sent": true, "duration_ms": 20,
			}, "net", "20")
		default:
			return map[string]any{"status": "error", "error_code": "unexpected_action", "error_message": action}
		}
	})
	site := createPSAppSite(t, svc, "nodejs", handler)
	actor := AdminActor()

	bulk, err := svc.ReconDNSBulk(ctx, actor, site.ID, recon.DNSBulkRequest{
		Names: recon.StringList{"Example.COM.", " example.com ", "api.example.com"}, RecordType: "aaaa",
		Server: "[10.0.0.53]", ServerPort: 5353, TimeoutMS: 50,
	})
	if err != nil {
		t.Fatalf("ReconDNSBulk: %v", err)
	}
	if bulk.Action != recon.ActionDNSBulk || bulk.Backend != "net" || bulk.RecordType != "AAAA" ||
		bulk.Total != 2 || bulk.Resolved != 1 || bulk.Failed != 1 || bulk.DurationMS != 12 ||
		bulk.Server != "10.0.0.53" || bulk.ServerPort != 5353 || len(bulk.Results) != 2 ||
		bulk.Results[0].Name != "Example.COM" || len(bulk.Results[0].Answers) != 1 ||
		bulk.Results[0].Answers[0].Data != "2001:db8::1" || bulk.Results[1].Status != "nxdomain" {
		t.Fatalf("unexpected DNSBulk result: %+v", bulk)
	}

	query, err := svc.ReconDNSQuery(ctx, actor, site.ID, recon.DNSQueryRequest{
		Name: "www.example.com.", RecordType: "mx", Server: "8.8.8.8", TimeoutMS: 99999,
	})
	if err != nil {
		t.Fatalf("ReconDNSQuery: %v", err)
	}
	if query.Action != recon.ActionDNSQuery || query.Backend != "net" || query.Query != "www.example.com" ||
		query.RecordType != "MX" || query.Server != "8.8.8.8" || query.ServerPort != 53 ||
		query.Status != "noerror" || query.RCode != 0 || query.RCodeName != "NOERROR" || query.Truncated ||
		len(query.Answers) != 1 || query.Answers[0].Data != "10 mail.example.com" ||
		len(query.Authorities) != 0 || query.Authorities == nil || len(query.Additionals) != 0 || query.Additionals == nil {
		t.Fatalf("unexpected DNSQuery result: %+v", query)
	}

	tcp, err := svc.ReconTCPProbe(ctx, actor, site.ID, recon.TCPProbeRequest{
		Host: " [127.0.0.1] ", Port: 5353, PayloadText: "PING", TimeoutMS: 50, MaxBytes: 10,
	})
	if err != nil {
		t.Fatalf("ReconTCPProbe: %v", err)
	}
	if tcp.Action != recon.ActionTCPProbe || tcp.Backend != "net" || tcp.Host != "127.0.0.1" ||
		tcp.Port != 5353 || tcp.Status != "connected" || !tcp.Reachable || !tcp.Connected ||
		tcp.LatencyMS != 3 || tcp.LocalAddress != "127.0.0.1:40000" || tcp.SentBytes != 4 ||
		!tcp.ReadResponse || tcp.ResponseBytes != 6 || tcp.ResponseText != "PONG\n" || tcp.ResponseTruncated {
		t.Fatalf("unexpected TCPProbe result: %+v", tcp)
	}

	icmp, err := svc.ReconICMPProbe(ctx, actor, site.ID, recon.ICMPProbeRequest{Host: " [127.0.0.1] ", TimeoutMS: 50})
	if err != nil {
		t.Fatalf("ReconICMPProbe: %v", err)
	}
	if icmp.Action != recon.ActionICMPProbe || icmp.Backend != "net" || icmp.Host != "127.0.0.1" ||
		icmp.Status != "reachable" || !icmp.Reachable || icmp.Method != "system_ping" ||
		icmp.OutputTruncated || icmp.ExitCode == nil || *icmp.ExitCode != 0 || icmp.LatencyMS != 2 {
		t.Fatalf("unexpected ICMPProbe result: %+v", icmp)
	}

	udp, err := svc.ReconUDPProbe(ctx, actor, site.ID, recon.UDPProbeRequest{
		Host: " [127.0.0.1] ", Port: 5353, PayloadText: "PING", TimeoutMS: 50, MaxBytes: 10,
	})
	if err != nil {
		t.Fatalf("ReconUDPProbe: %v", err)
	}
	if udp.Action != recon.ActionUDPProbe || udp.Backend != "net" || udp.Host != "127.0.0.1" || udp.Port != 5353 ||
		udp.Status != "responded" || udp.SentBytes != 4 || udp.ResponseBytes != 6 || udp.ResponseText != "PONG\n" ||
		!udp.ExpectResponse || !udp.ResponseReceived || udp.Source != "udp" || udp.Service != "echo" {
		t.Fatalf("unexpected UDPProbe result: %+v", udp)
	}

	smb, err := svc.ReconSMBProbe(ctx, actor, site.ID, recon.HostPortRequest{Host: "127.0.0.1"})
	if err != nil {
		t.Fatalf("ReconSMBProbe: %v", err)
	}
	if smb.Action != recon.ActionSMBProbe || smb.Backend != "net" || smb.Host != "127.0.0.1" || smb.Port != 445 ||
		smb.Status != "ok" || smb.SMBVersion != "SMB 3.1.1" || smb.Dialect != "3.1.1" || smb.DialectID != 784 ||
		!smb.SigningRequired || !smb.SigningEnabled {
		t.Fatalf("unexpected SMBProbe result: %+v", smb)
	}

	netbios, err := svc.ReconNetBIOSProbe(ctx, actor, site.ID, recon.HostPortRequest{Host: "127.0.0.1", TimeoutMS: 50})
	if err != nil {
		t.Fatalf("ReconNetBIOSProbe: %v", err)
	}
	if netbios.Action != recon.ActionNetBIOS || netbios.Backend != "net" || netbios.Host != "127.0.0.1" || netbios.Port != 137 ||
		netbios.Status != "ok" || netbios.NameCount != 2 || netbios.NetBIOSName != "WORKSTATION" || netbios.Workgroup != "CORP" ||
		netbios.MACAddress != "00:11:22:33:44:55" {
		t.Fatalf("unexpected NetBIOSProbe result: %+v", netbios)
	}

	oxid, err := svc.ReconOXIDProbe(ctx, actor, site.ID, recon.HostPortRequest{Host: "127.0.0.1", TimeoutMS: 5000})
	if err != nil {
		t.Fatalf("ReconOXIDProbe: %v", err)
	}
	if oxid.Action != recon.ActionOXIDProbe || oxid.Backend != "net" || oxid.Host != "127.0.0.1" || oxid.Port != 135 ||
		oxid.Status != "ok" || oxid.Endpoint != "epmapper" || oxid.InterfaceUUID != "e1af8308-5d1f-11c9-91a4-08002b14a0fa" ||
		!oxid.ServerAlive || len(oxid.Bindings) != 1 || oxid.Bindings[0].Protocol != "ncacn_ip_tcp" || oxid.Bindings[0].Port != 135 {
		t.Fatalf("unexpected OXIDProbe result: %+v", oxid)
	}

	ms17, err := svc.ReconMS17Probe(ctx, actor, site.ID, recon.HostPortRequest{Host: "127.0.0.1", TimeoutMS: 50})
	if err != nil {
		t.Fatalf("ReconMS17Probe: %v", err)
	}
	if ms17.Action != recon.ActionMS17Probe || ms17.Backend != "net" || ms17.Host != "127.0.0.1" || ms17.Port != 445 ||
		ms17.Status != "patched" || ms17.Vulnerable == nil || *ms17.Vulnerable || !ms17.AccessDenied || ms17.NTStatusHex != "c0000022" ||
		!ms17.Smb1Negotiated || !ms17.PipeProbeSent {
		t.Fatalf("unexpected MS17Probe result: %+v", ms17)
	}

	mu.Lock()
	argsList := append([]map[string]any(nil), captured...)
	mu.Unlock()
	if len(argsList) != 9 {
		t.Fatalf("captured plugin invocations = %d, want 9", len(argsList))
	}
	wantArgs := []map[string]any{
		{"a": "dns_bulk", "ns": `["Example.COM","api.example.com"]`, "rt": "AAAA", "rm": "dns", "s": "10.0.0.53", "sp": "5353", "t": "100", "c": "8"},
		{"a": "dns_query", "n": "www.example.com", "rt": "MX", "rm": "dns", "s": "8.8.8.8", "sp": "53", "t": "10000"},
		{"a": "tcp_probe", "h": "127.0.0.1", "p": "5353", "ph": "50494e47", "rr": "1", "t": "100", "m": "64"},
		{"a": "icmp_probe", "h": "127.0.0.1", "t": "100"},
		{"a": "udp_probe", "h": "127.0.0.1", "p": "5353", "ph": "50494e47", "er": "1", "t": "100", "m": "64"},
		{"a": "smb_probe", "h": "127.0.0.1", "p": "445", "t": "3000"},
		{"a": "netbios_probe", "h": "127.0.0.1", "p": "137", "t": "200"},
		{"a": "oxid_probe", "h": "127.0.0.1", "p": "135", "t": "5000"},
		{"a": "ms17_probe", "h": "127.0.0.1", "p": "445", "t": "200"},
	}
	for i, want := range wantArgs {
		got := argsList[i]
		for key, wantValue := range want {
			if ntlv.ScalarString(got[key]) != wantValue {
				t.Fatalf("args[%d][%q] = %q, want %q (args=%#v)", i, key, ntlv.ScalarString(got[key]), wantValue, got)
			}
		}
	}

	activityCases := []struct {
		action     string
		target     string
		summary    string
		paramKey   string
		paramValue any
		result     map[string]any
	}{
		{opsec.OperationDNSBulk, "Example.COM", "Resolved 1 of 2 AAAA names via 10.0.0.53", "name_count", float64(2),
			map[string]any{"record_type": "AAAA", "resolver_mode": "dns", "server": "10.0.0.53", "server_port": float64(5353), "total": float64(2), "resolved": float64(1), "failed": float64(1), "duration_ms": float64(12), "backend": "net"}},
		{opsec.OperationDNSQuery, "www.example.com", "Queried www.example.com MX (noerror, 1 answers)", "record_type", "MX",
			map[string]any{"record_type": "MX", "resolver_mode": "dns", "server": "8.8.8.8", "server_port": float64(53), "status": "noerror", "rcode": float64(0), "rcode_name": "NOERROR", "answer_count": float64(1), "truncated": false, "duration_ms": float64(8), "backend": "net"}},
		{opsec.OperationTCPProbe, "127.0.0.1", "TCP probe 127.0.0.1:5353 connected", "port", float64(5353),
			map[string]any{"host": "127.0.0.1", "port": float64(5353), "status": "connected", "reachable": true, "connected": true, "latency_ms": float64(3), "sent_bytes": float64(4), "read_response": true, "response_bytes": float64(6), "response_truncated": false, "duration_ms": float64(6), "backend": "net"}},
		{opsec.OperationICMPProbe, "127.0.0.1", "ICMP probe 127.0.0.1 reachable", "timeout_ms", float64(100),
			map[string]any{"host": "127.0.0.1", "status": "reachable", "reachable": true, "method": "system_ping", "output_truncated": false, "latency_ms": float64(2), "duration_ms": float64(4), "backend": "net"}},
		{opsec.OperationUDPProbe, "127.0.0.1", "UDP probe 127.0.0.1:5353 responded", "payload_hex", "50494e47",
			map[string]any{"host": "127.0.0.1", "port": float64(5353), "status": "responded", "expect_response": true, "response_received": true, "service": "echo", "source": "udp", "sent_bytes": float64(4), "response_bytes": float64(6), "duration_ms": float64(5), "backend": "net"}},
		{opsec.OperationSMBProbe, "127.0.0.1", "SMB probe 127.0.0.1:445 ok (SMB 3.1.1)", "port", float64(445),
			map[string]any{"host": "127.0.0.1", "port": float64(445), "status": "ok", "smb_version": "SMB 3.1.1", "dialect": "3.1.1", "smb_status_hex": "00000000", "signing_required": true, "signing_enabled": true, "duration_ms": float64(15), "backend": "net"}},
		{opsec.OperationNetBIOSProbe, "127.0.0.1", "NetBIOS probe 127.0.0.1:137 ok (2 names)", "port", float64(137),
			map[string]any{"host": "127.0.0.1", "port": float64(137), "status": "ok", "netbios_name": "WORKSTATION", "workgroup": "CORP", "name_count": float64(2), "mac_address": "00:11:22:33:44:55", "duration_ms": float64(10), "backend": "net"}},
		{opsec.OperationOXIDProbe, "127.0.0.1", "OXID probe 127.0.0.1:135 ok", "port", float64(135),
			map[string]any{"host": "127.0.0.1", "port": float64(135), "status": "ok", "endpoint": "epmapper", "interface_uuid": "e1af8308-5d1f-11c9-91a4-08002b14a0fa", "server_alive": true, "binding_count": float64(1), "duration_ms": float64(9), "backend": "net"}},
		{opsec.OperationMS17Probe, "127.0.0.1", "MS17 probe 127.0.0.1:445 patched (vulnerable=false)", "port", float64(445),
			map[string]any{"host": "127.0.0.1", "port": float64(445), "status": "patched", "vulnerable": false, "access_denied": true, "nt_status_hex": "c0000022", "smb1_negotiated": true, "pipe_probe_sent": true, "duration_ms": float64(20), "backend": "net"}},
	}
	totalActivities := 0
	for _, tc := range activityCases {
		items := findPSAppActivities(t, svc, store.ActivityFilter{SiteID: site.ID, Action: tc.action, Decision: "allow", Limit: 50})
		totalActivities += len(items)
		if len(items) != 1 {
			t.Fatalf("%s allow activities = %d, want 1", tc.action, len(items))
		}
		item := items[0]
		if item.ResultCode != "ok" || item.TargetPath != tc.target || item.ActorType != "admin" || item.Details == nil {
			t.Fatalf("unexpected %s activity: %+v", tc.action, item)
		}
		if item.Details.Summary != tc.summary || item.Details.TargetPath != tc.target {
			t.Fatalf("%s activity summary/target mismatch: summary=%q target=%q", tc.action, item.Details.Summary, item.Details.TargetPath)
		}
		if item.Details.Params[tc.paramKey] != tc.paramValue {
			t.Fatalf("%s activity param %s = %#v, want %#v (params=%#v)", tc.action, tc.paramKey, item.Details.Params[tc.paramKey], tc.paramValue, item.Details.Params)
		}
		if item.Details.AuthScope == nil || item.Details.AuthScope.RequiredScope != ScopePortScan {
			t.Fatalf("%s activity auth scope mismatch: %+v", tc.action, item.Details.AuthScope)
		}
		for key, wantValue := range tc.result {
			if gotValue := item.Details.Result[key]; !reflect.DeepEqual(gotValue, wantValue) {
				t.Fatalf("%s activity result[%q] = %#v, want %#v (result=%#v)", tc.action, key, gotValue, wantValue, item.Details.Result)
			}
		}
	}
	if totalActivities != 9 {
		t.Fatalf("total recon allow activities = %d, want 9", totalActivities)
	}
	dnsBulkItems := findPSAppActivities(t, svc, store.ActivityFilter{SiteID: site.ID, Action: opsec.OperationDNSBulk, Decision: "allow", Limit: 10})
	if !reflect.DeepEqual(dnsBulkItems[0].Details.Params["names"], []any{"Example.COM", "api.example.com"}) ||
		dnsBulkItems[0].Details.Params["record_type"] != "AAAA" ||
		dnsBulkItems[0].Details.Params["resolver_mode"] != "dns" ||
		dnsBulkItems[0].Details.Params["server"] != "10.0.0.53" ||
		dnsBulkItems[0].Details.Params["timeout_ms"] != float64(100) ||
		dnsBulkItems[0].Details.Params["concurrency"] != float64(8) {
		t.Fatalf("unexpected DNSBulk activity params: %#v", dnsBulkItems[0].Details.Params)
	}
	udpItems := findPSAppActivities(t, svc, store.ActivityFilter{SiteID: site.ID, Action: opsec.OperationUDPProbe, Decision: "allow", Limit: 10})
	if udpItems[0].Details.Params["host"] != "127.0.0.1" || udpItems[0].Details.Params["port"] != float64(5353) ||
		udpItems[0].Details.Params["payload_len"] != float64(4) || udpItems[0].Details.Params["timeout_ms"] != float64(100) ||
		udpItems[0].Details.Params["max_bytes"] != float64(64) || udpItems[0].Details.Params["expect_response"] != true {
		t.Fatalf("unexpected UDPProbe activity params: %#v", udpItems[0].Details.Params)
	}
}

func TestAppReconSystemResolverAndFireAndForgetUDP(t *testing.T) {
	ctx := context.Background()
	svc := openPSAppService(t)
	var mu sync.Mutex
	captured := make([]map[string]any, 0, 2)
	handler := newPSAppReconHandler(func(_ context.Context, action string, args map[string]any) map[string]any {
		copied := make(map[string]any, len(args))
		maps.Copy(copied, args)
		mu.Lock()
		captured = append(captured, copied)
		mu.Unlock()
		switch action {
		case recon.ActionDNSQuery:
			return psAppReconPluginOK(map[string]any{
				"query": "system.example", "record_type": "A", "resolver_mode": "system",
				"method": "system_resolver", "server": "", "server_port": 0,
				"status": "noerror", "rcode": 0, "rcode_name": "NOERROR", "truncated": false,
				"addresses": []string{"192.0.2.10"}, "address_count": 1, "duration_ms": 2,
				"answers": []map[string]any{{"name": "system.example", "type": "A", "ttl": 30, "data": "192.0.2.10"}},
			}, "net", "2")
		case recon.ActionUDPProbe:
			return psAppReconPluginOK(map[string]any{
				"port": 53, "status": "sent", "sent_bytes": 2, "sent_hex": "6869",
				"response_bytes": 0, "duration_ms": 1,
			}, "net", "1")
		default:
			return map[string]any{"status": "error", "error_code": "unexpected_action", "error_message": action}
		}
	})
	site := createPSAppSite(t, svc, "nodejs", handler)
	actor := AdminActor()

	query, err := svc.ReconDNSQuery(ctx, actor, site.ID, recon.DNSQueryRequest{
		Name: "system.example", ResolverMode: recon.ResolverModeSystem, TimeoutMS: 250,
	})
	if err != nil {
		t.Fatalf("system ReconDNSQuery: %v", err)
	}
	if query.ResolverMode != recon.ResolverModeSystem || query.Method != "system_resolver" ||
		query.Server != "" || query.ServerPort != 0 || query.AddressCount != 1 ||
		len(query.Addresses) != 1 || query.Addresses[0] != "192.0.2.10" {
		t.Fatalf("unexpected system DNS result: %+v", query)
	}

	expectFalse := false
	udp, err := svc.ReconUDPProbe(ctx, actor, site.ID, recon.UDPProbeRequest{
		Host: "127.0.0.1", Port: 53, PayloadHex: "6869", ExpectResponse: &expectFalse,
	})
	if err != nil {
		t.Fatalf("fire-and-forget ReconUDPProbe: %v", err)
	}
	if udp.Status != "sent" || udp.ExpectResponse || udp.ResponseReceived ||
		udp.SentBytes != 2 || udp.ResponseBytes != 0 {
		t.Fatalf("unexpected fire-and-forget UDP result: %+v", udp)
	}

	mu.Lock()
	argsList := append([]map[string]any(nil), captured...)
	mu.Unlock()
	if len(argsList) != 2 {
		t.Fatalf("captured plugin invocations = %d, want 2", len(argsList))
	}
	if ntlv.ScalarString(argsList[0]["rm"]) != recon.ResolverModeSystem ||
		ntlv.ScalarString(argsList[0]["s"]) != "" || ntlv.ScalarString(argsList[0]["sp"]) != "0" ||
		ntlv.ScalarString(argsList[1]["er"]) != "0" {
		t.Fatalf("unexpected enhanced recon args: %#v", argsList)
	}

	queryItems := findPSAppActivities(t, svc, store.ActivityFilter{
		SiteID: site.ID, Action: opsec.OperationDNSQuery, Decision: "allow", Limit: 10,
	})
	if len(queryItems) != 1 || queryItems[0].Details == nil ||
		queryItems[0].Details.Summary != "Queried system.example A (noerror, 1 answers)" ||
		queryItems[0].Details.Result["resolver_mode"] != "system" ||
		queryItems[0].Details.Result["method"] != "system_resolver" ||
		queryItems[0].Details.Result["address_count"] != float64(1) {
		t.Fatalf("unexpected system DNS activity: %+v", queryItems)
	}
	udpItems := findPSAppActivities(t, svc, store.ActivityFilter{
		SiteID: site.ID, Action: opsec.OperationUDPProbe, Decision: "allow", Limit: 10,
	})
	if len(udpItems) != 1 || udpItems[0].Details == nil ||
		udpItems[0].Details.Summary != "UDP probe 127.0.0.1:53 sent" ||
		udpItems[0].Details.Params["expect_response"] != false ||
		udpItems[0].Details.Result["expect_response"] != false ||
		udpItems[0].Details.Result["response_received"] != false {
		t.Fatalf("unexpected fire-and-forget UDP activity: %+v", udpItems)
	}
}

func TestAppReconValidationRejectsWithoutPluginCall(t *testing.T) {
	ctx := context.Background()
	svc := openPSAppService(t)
	var mu sync.Mutex
	calls := 0
	handler := newPSAppReconHandler(func(_ context.Context, _ string, _ map[string]any) map[string]any {
		mu.Lock()
		calls++
		mu.Unlock()
		return map[string]any{"status": "error", "error_code": "plugin_should_not_be_called"}
	})
	site := createPSAppSite(t, svc, "nodejs", handler)
	actor := AdminActor()
	tooManyNames := make(recon.StringList, 0, recon.MaxDNSBulkNames+1)
	for i := 0; i <= recon.MaxDNSBulkNames; i++ {
		tooManyNames = append(tooManyNames, "host"+strings.Repeat("x", 1)+string(rune('a'+i%26))+".example")
	}

	cases := []struct {
		name     string
		opID     string
		wantCode string
		call     func() error
	}{
		{
			"bulk empty", opsec.OperationDNSBulk, "invalid_names",
			func() error {
				_, err := svc.ReconDNSBulk(ctx, actor, site.ID, recon.DNSBulkRequest{})
				return err
			},
		},
		{
			"bulk delimiters only", opsec.OperationDNSBulk, "invalid_names",
			func() error {
				_, err := svc.ReconDNSBulk(ctx, actor, site.ID, recon.DNSBulkRequest{Names: recon.StringList{" , ; \t"}})
				return err
			},
		},
		{
			"bulk invalid label", opsec.OperationDNSBulk, "invalid_name",
			func() error {
				_, err := svc.ReconDNSBulk(ctx, actor, site.ID, recon.DNSBulkRequest{Names: recon.StringList{"good.example", "bad..name"}})
				return err
			},
		},
		{
			"bulk invalid record type", opsec.OperationDNSBulk, "invalid_record_type",
			func() error {
				_, err := svc.ReconDNSBulk(ctx, actor, site.ID, recon.DNSBulkRequest{Names: recon.StringList{"a.example"}, RecordType: "BOGUS"})
				return err
			},
		},
		{
			"bulk invalid server", opsec.OperationDNSBulk, "invalid_server",
			func() error {
				_, err := svc.ReconDNSBulk(ctx, actor, site.ID, recon.DNSBulkRequest{Names: recon.StringList{"a.example"}, Server: "bad server"})
				return err
			},
		},
		{
			"bulk invalid port", opsec.OperationDNSBulk, "invalid_port",
			func() error {
				_, err := svc.ReconDNSBulk(ctx, actor, site.ID, recon.DNSBulkRequest{Names: recon.StringList{"a.example"}, ServerPort: 70000})
				return err
			},
		},
		{
			"bulk system resolver conflict", opsec.OperationDNSBulk, "invalid_resolver_mode",
			func() error {
				_, err := svc.ReconDNSBulk(ctx, actor, site.ID, recon.DNSBulkRequest{
					Names: recon.StringList{"a.example"}, ResolverMode: recon.ResolverModeSystem, Server: "8.8.8.8",
				})
				return err
			},
		},
		{
			"bulk too many names", opsec.OperationDNSBulk, "too_many_names",
			func() error {
				_, err := svc.ReconDNSBulk(ctx, actor, site.ID, recon.DNSBulkRequest{Names: tooManyNames})
				return err
			},
		},
		{
			"query empty name", opsec.OperationDNSQuery, "invalid_name",
			func() error {
				_, err := svc.ReconDNSQuery(ctx, actor, site.ID, recon.DNSQueryRequest{Name: "  "})
				return err
			},
		},
		{
			"query invalid label", opsec.OperationDNSQuery, "invalid_name",
			func() error {
				_, err := svc.ReconDNSQuery(ctx, actor, site.ID, recon.DNSQueryRequest{Name: "a..b"})
				return err
			},
		},
		{
			"query invalid char", opsec.OperationDNSQuery, "invalid_name",
			func() error {
				_, err := svc.ReconDNSQuery(ctx, actor, site.ID, recon.DNSQueryRequest{Name: "bad/name"})
				return err
			},
		},
		{
			"query invalid record type", opsec.OperationDNSQuery, "invalid_record_type",
			func() error {
				_, err := svc.ReconDNSQuery(ctx, actor, site.ID, recon.DNSQueryRequest{Name: "a.example", RecordType: "NOPE"})
				return err
			},
		},
		{
			"query invalid server", opsec.OperationDNSQuery, "invalid_server",
			func() error {
				_, err := svc.ReconDNSQuery(ctx, actor, site.ID, recon.DNSQueryRequest{Name: "a.example", Server: "bad/server"})
				return err
			},
		},
		{
			"query invalid port", opsec.OperationDNSQuery, "invalid_port",
			func() error {
				_, err := svc.ReconDNSQuery(ctx, actor, site.ID, recon.DNSQueryRequest{Name: "a.example", ServerPort: 70000})
				return err
			},
		},
		{
			"query system resolver conflict", opsec.OperationDNSQuery, "invalid_resolver_mode",
			func() error {
				_, err := svc.ReconDNSQuery(ctx, actor, site.ID, recon.DNSQueryRequest{
					Name: "a.example", ResolverMode: recon.ResolverModeSystem, ServerPort: 53,
				})
				return err
			},
		},
		{
			"udp empty host", opsec.OperationUDPProbe, "invalid_host",
			func() error {
				_, err := svc.ReconUDPProbe(ctx, actor, site.ID, recon.UDPProbeRequest{Port: 53})
				return err
			},
		},
		{
			"udp invalid host", opsec.OperationUDPProbe, "invalid_host",
			func() error {
				_, err := svc.ReconUDPProbe(ctx, actor, site.ID, recon.UDPProbeRequest{Host: "bad host", Port: 53})
				return err
			},
		},
		{
			"udp invalid port", opsec.OperationUDPProbe, "invalid_port",
			func() error {
				_, err := svc.ReconUDPProbe(ctx, actor, site.ID, recon.UDPProbeRequest{Host: "127.0.0.1"})
				return err
			},
		},
		{
			"udp invalid hex", opsec.OperationUDPProbe, "invalid_payload",
			func() error {
				_, err := svc.ReconUDPProbe(ctx, actor, site.ID, recon.UDPProbeRequest{Host: "127.0.0.1", Port: 53, PayloadHex: "zz"})
				return err
			},
		},
		{
			"udp mixed payload", opsec.OperationUDPProbe, "invalid_payload",
			func() error {
				_, err := svc.ReconUDPProbe(ctx, actor, site.ID, recon.UDPProbeRequest{Host: "127.0.0.1", Port: 53, PayloadHex: "00", PayloadText: "x"})
				return err
			},
		},
		{
			"udp oversized payload", opsec.OperationUDPProbe, "invalid_payload",
			func() error {
				_, err := svc.ReconUDPProbe(ctx, actor, site.ID, recon.UDPProbeRequest{Host: "127.0.0.1", Port: 53, PayloadText: strings.Repeat("A", recon.MaxUDPPayloadBytes+1)})
				return err
			},
		},
		{
			"tcp empty host", opsec.OperationTCPProbe, "invalid_host",
			func() error {
				_, err := svc.ReconTCPProbe(ctx, actor, site.ID, recon.TCPProbeRequest{Port: 80})
				return err
			},
		},
		{
			"tcp invalid port", opsec.OperationTCPProbe, "invalid_port",
			func() error {
				_, err := svc.ReconTCPProbe(ctx, actor, site.ID, recon.TCPProbeRequest{Host: "127.0.0.1", Port: 70000})
				return err
			},
		},
		{
			"tcp mixed payload", opsec.OperationTCPProbe, "invalid_payload",
			func() error {
				_, err := svc.ReconTCPProbe(ctx, actor, site.ID, recon.TCPProbeRequest{
					Host: "127.0.0.1", Port: 80, PayloadHex: "00", PayloadText: "x",
				})
				return err
			},
		},
		{
			"icmp empty host", opsec.OperationICMPProbe, "invalid_host",
			func() error {
				_, err := svc.ReconICMPProbe(ctx, actor, site.ID, recon.ICMPProbeRequest{})
				return err
			},
		},
		{
			"smb empty host", opsec.OperationSMBProbe, "invalid_host",
			func() error {
				_, err := svc.ReconSMBProbe(ctx, actor, site.ID, recon.HostPortRequest{})
				return err
			},
		},
		{
			"smb invalid port", opsec.OperationSMBProbe, "invalid_port",
			func() error {
				_, err := svc.ReconSMBProbe(ctx, actor, site.ID, recon.HostPortRequest{Host: "127.0.0.1", Port: 70000})
				return err
			},
		},
		{
			"netbios empty host", opsec.OperationNetBIOSProbe, "invalid_host",
			func() error {
				_, err := svc.ReconNetBIOSProbe(ctx, actor, site.ID, recon.HostPortRequest{})
				return err
			},
		},
		{
			"netbios invalid port", opsec.OperationNetBIOSProbe, "invalid_port",
			func() error {
				_, err := svc.ReconNetBIOSProbe(ctx, actor, site.ID, recon.HostPortRequest{Host: "127.0.0.1", Port: -1})
				return err
			},
		},
		{
			"oxid empty host", opsec.OperationOXIDProbe, "invalid_host",
			func() error {
				_, err := svc.ReconOXIDProbe(ctx, actor, site.ID, recon.HostPortRequest{})
				return err
			},
		},
		{
			"oxid invalid port", opsec.OperationOXIDProbe, "invalid_port",
			func() error {
				_, err := svc.ReconOXIDProbe(ctx, actor, site.ID, recon.HostPortRequest{Host: "127.0.0.1", Port: 70000})
				return err
			},
		},
		{
			"ms17 empty host", opsec.OperationMS17Probe, "invalid_host",
			func() error {
				_, err := svc.ReconMS17Probe(ctx, actor, site.ID, recon.HostPortRequest{})
				return err
			},
		},
		{
			"ms17 invalid port", opsec.OperationMS17Probe, "invalid_port",
			func() error {
				_, err := svc.ReconMS17Probe(ctx, actor, site.ID, recon.HostPortRequest{Host: "127.0.0.1", Port: 70000})
				return err
			},
		},
	}
	counts := map[string]int{}
	for _, tc := range cases {
		err := tc.call()
		if rErr, ok := errors.AsType[*recon.Error](err); !ok || rErr.Code != tc.wantCode {
			t.Fatalf("%s: err=%v, want recon.Error code %s", tc.name, err, tc.wantCode)
		}
		counts[tc.opID]++
	}
	mu.Lock()
	if calls != 0 {
		t.Fatalf("plugin invoked %d times for rejected recon requests", calls)
	}
	mu.Unlock()
	totalDenied := 0
	for opID, wantCount := range counts {
		items := findPSAppActivities(t, svc, store.ActivityFilter{SiteID: site.ID, Action: opID, Decision: "deny", Limit: 100})
		totalDenied += len(items)
		if len(items) != wantCount {
			t.Fatalf("%s denied activities = %d, want %d", opID, len(items), wantCount)
		}
		for _, item := range items {
			if item.Details == nil || item.Details.Summary != "Recon operation rejected due to invalid input" ||
				item.Details.Result["error_code"] == nil || item.Details.AuthScope == nil ||
				item.Details.AuthScope.RequiredScope != ScopePortScan {
				t.Fatalf("unexpected %s denied activity: %+v", opID, item)
			}
			if item.ResultCode == "" || item.ResultCode == "ok" {
				t.Fatalf("%s denied activity result code = %q", opID, item.ResultCode)
			}
		}
	}
	allItems := findPSAppActivities(t, svc, store.ActivityFilter{SiteID: site.ID, Action: "net.*", Limit: 1000})
	totalItems := len(allItems)
	if totalItems != len(cases) || totalDenied != len(cases) {
		t.Fatalf("rejected activity counts total=%d denied=%d cases=%d", totalItems, totalDenied, len(cases))
	}
}

func TestAppReconPluginFailuresAndActivity(t *testing.T) {
	ctx := context.Background()
	svc := openPSAppService(t)
	handler := newPSAppReconHandler(func(_ context.Context, action string, _ map[string]any) map[string]any {
		switch action {
		case recon.ActionDNSBulk:
			return psAppReconRawData(map[string]any{"ok": "0", "error_code": "bulk_failed", "error_message": "bulk resolver error"})
		case recon.ActionDNSQuery:
			return psAppReconRawData(map[string]any{"ok": "1", "result": "", "b": "net", "ms": "5"})
		case recon.ActionTCPProbe:
			return psAppReconRawData(map[string]any{"ok": "0", "error_code": "connection_refused", "error_message": "connection refused"})
		case recon.ActionICMPProbe:
			return psAppReconRawData(map[string]any{"ok": "0", "error_code": "ping_failed", "error_message": "ping unavailable"})
		case recon.ActionUDPProbe:
			return psAppReconRawData(map[string]any{"ok": "1", "result": "{not-json", "b": "net", "ms": "5"})
		case recon.ActionSMBProbe:
			return map[string]any{"status": "error", "error_code": "plugin_exec_failed", "error_detail": "session refused"}
		case recon.ActionNetBIOS:
			return psAppReconRawData(map[string]any{"ok": "1", "result": "[]", "b": "net", "ms": "5"})
		case recon.ActionOXIDProbe:
			return psAppReconRawData(map[string]any{"ok": "1", "result": "   ", "b": "net", "ms": "5"})
		case recon.ActionMS17Probe:
			return psAppReconRawData(map[string]any{"ok": "0", "error_code": "ms17_socket_error", "error_message": "connection reset"})
		default:
			return map[string]any{"status": "error", "error_code": "unexpected_action"}
		}
	})
	site := createPSAppSite(t, svc, "nodejs", handler)
	actor := AdminActor()

	calls := []struct {
		opID     string
		wantCode string
		wantMsg  string
		call     func() error
	}{
		{opsec.OperationDNSBulk, "bulk_failed", "bulk resolver error", func() error {
			_, err := svc.ReconDNSBulk(ctx, actor, site.ID, recon.DNSBulkRequest{Names: recon.StringList{"a.example"}})
			return err
		}},
		{opsec.OperationDNSQuery, "decode_failed", "recon plugin returned an empty result payload", func() error {
			_, err := svc.ReconDNSQuery(ctx, actor, site.ID, recon.DNSQueryRequest{Name: "a.example"})
			return err
		}},
		{opsec.OperationTCPProbe, "connection_refused", "connection refused", func() error {
			_, err := svc.ReconTCPProbe(ctx, actor, site.ID, recon.TCPProbeRequest{Host: "127.0.0.1", Port: 80})
			return err
		}},
		{opsec.OperationICMPProbe, "ping_failed", "ping unavailable", func() error {
			_, err := svc.ReconICMPProbe(ctx, actor, site.ID, recon.ICMPProbeRequest{Host: "127.0.0.1"})
			return err
		}},
		{opsec.OperationUDPProbe, "decode_failed", "recon plugin result is not valid JSON", func() error {
			_, err := svc.ReconUDPProbe(ctx, actor, site.ID, recon.UDPProbeRequest{Host: "127.0.0.1", Port: 53})
			return err
		}},
		{opsec.OperationSMBProbe, "plugin_exec_failed", "session refused", func() error {
			_, err := svc.ReconSMBProbe(ctx, actor, site.ID, recon.HostPortRequest{Host: "127.0.0.1"})
			return err
		}},
		{opsec.OperationNetBIOSProbe, "decode_failed", "recon plugin result decode failed", func() error {
			_, err := svc.ReconNetBIOSProbe(ctx, actor, site.ID, recon.HostPortRequest{Host: "127.0.0.1"})
			return err
		}},
		{opsec.OperationOXIDProbe, "decode_failed", "recon plugin returned an empty result payload", func() error {
			_, err := svc.ReconOXIDProbe(ctx, actor, site.ID, recon.HostPortRequest{Host: "127.0.0.1"})
			return err
		}},
		{opsec.OperationMS17Probe, "ms17_socket_error", "connection reset", func() error {
			_, err := svc.ReconMS17Probe(ctx, actor, site.ID, recon.HostPortRequest{Host: "127.0.0.1"})
			return err
		}},
	}
	for _, tc := range calls {
		err := tc.call()
		rErr, ok := errors.AsType[*recon.Error](err)
		if !ok || rErr.Code != tc.wantCode {
			t.Fatalf("%s err=%v, want recon.Error code %s", tc.opID, err, tc.wantCode)
		}
		if tc.wantMsg != "" && rErr.Message != tc.wantMsg && !strings.Contains(rErr.Message, tc.wantMsg) {
			t.Fatalf("%s message=%q, want %q", tc.opID, rErr.Message, tc.wantMsg)
		}
		allow := findPSAppActivities(t, svc, store.ActivityFilter{SiteID: site.ID, Action: tc.opID, Decision: "allow", Limit: 10})
		if len(allow) != 1 {
			t.Fatalf("%s allow activities = %d, want 1", tc.opID, len(allow))
		}
		item := allow[0]
		if item.ResultCode != tc.wantCode || item.Details == nil || item.Details.Summary != "Recon operation failed" ||
			item.Details.Result["error_code"] != tc.wantCode || item.Details.Result["error_message"] == nil ||
			item.Details.AuthScope == nil || item.Details.AuthScope.RequiredScope != ScopePortScan {
			t.Fatalf("unexpected %s failure activity: %+v details=%+v", tc.opID, item, item.Details)
		}
		denied := findPSAppActivities(t, svc, store.ActivityFilter{SiteID: site.ID, Action: tc.opID, Decision: "deny", Limit: 10})
		if len(denied) != 0 {
			t.Fatalf("%s unexpected denied activities: %+v", tc.opID, denied)
		}
	}
}

func TestAppReconUnsupportedRuntimeAndMissingSite(t *testing.T) {
	ctx := context.Background()
	svc := openPSAppService(t)
	handler := newPSAppReconHandler(func(_ context.Context, _ string, _ map[string]any) map[string]any {
		return map[string]any{"status": "error", "error_code": "plugin_should_not_be_called"}
	})
	site := createPSAppSite(t, svc, "nodejs", handler)
	rawDB, err := sql.Open("sqlite", "file:"+svc.DBPath()+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	if _, err := rawDB.ExecContext(ctx, `PRAGMA ignore_check_constraints = ON`); err != nil {
		_ = rawDB.Close()
		t.Fatalf("disable check constraints: %v", err)
	}
	updateResult, err := rawDB.ExecContext(ctx, `UPDATE sites SET runtime = 'ruby' WHERE id = ?`, site.ID)
	if err != nil {
		_ = rawDB.Close()
		t.Fatalf("update runtime: %v", err)
	}
	if affected, _ := updateResult.RowsAffected(); affected != 1 {
		_ = rawDB.Close()
		t.Fatalf("update runtime affected %d rows", affected)
	}
	if err := rawDB.Close(); err != nil {
		t.Fatalf("close raw sqlite: %v", err)
	}
	actor := AdminActor()
	unsupportedCalls := []struct {
		opID string
		call func() error
	}{
		{opsec.OperationDNSBulk, func() error {
			_, err := svc.ReconDNSBulk(ctx, actor, site.ID, recon.DNSBulkRequest{Names: recon.StringList{"a.example"}})
			return err
		}},
		{opsec.OperationDNSQuery, func() error {
			_, err := svc.ReconDNSQuery(ctx, actor, site.ID, recon.DNSQueryRequest{Name: "a.example"})
			return err
		}},
		{opsec.OperationTCPProbe, func() error {
			_, err := svc.ReconTCPProbe(ctx, actor, site.ID, recon.TCPProbeRequest{Host: "127.0.0.1", Port: 80})
			return err
		}},
		{opsec.OperationICMPProbe, func() error {
			_, err := svc.ReconICMPProbe(ctx, actor, site.ID, recon.ICMPProbeRequest{Host: "127.0.0.1"})
			return err
		}},
		{opsec.OperationUDPProbe, func() error {
			_, err := svc.ReconUDPProbe(ctx, actor, site.ID, recon.UDPProbeRequest{Host: "127.0.0.1", Port: 53})
			return err
		}},
		{opsec.OperationSMBProbe, func() error {
			_, err := svc.ReconSMBProbe(ctx, actor, site.ID, recon.HostPortRequest{Host: "127.0.0.1"})
			return err
		}},
		{opsec.OperationNetBIOSProbe, func() error {
			_, err := svc.ReconNetBIOSProbe(ctx, actor, site.ID, recon.HostPortRequest{Host: "127.0.0.1"})
			return err
		}},
		{opsec.OperationOXIDProbe, func() error {
			_, err := svc.ReconOXIDProbe(ctx, actor, site.ID, recon.HostPortRequest{Host: "127.0.0.1"})
			return err
		}},
		{opsec.OperationMS17Probe, func() error {
			_, err := svc.ReconMS17Probe(ctx, actor, site.ID, recon.HostPortRequest{Host: "127.0.0.1"})
			return err
		}},
	}
	for _, tc := range unsupportedCalls {
		callErr := tc.call()
		if rErr, ok := errors.AsType[*recon.Error](callErr); !ok || rErr.Code != "unsupported_runtime" ||
			!strings.Contains(rErr.Message, `runtime "ruby"`) {
			t.Fatalf("%s unsupported runtime err=%v", tc.opID, callErr)
		}
		denied := findPSAppActivities(t, svc, store.ActivityFilter{SiteID: site.ID, Action: tc.opID, Decision: "deny", Limit: 10})
		if len(denied) != 1 || denied[0].ResultCode != "unsupported_runtime" || denied[0].Details == nil ||
			denied[0].Details.Summary != "Recon operation unsupported on site runtime" ||
			denied[0].Details.Result["error_code"] != "unsupported_runtime" ||
			denied[0].Details.AuthScope == nil || denied[0].Details.AuthScope.RequiredScope != ScopePortScan {
			t.Fatalf("%s unsupported activity mismatch: %+v", tc.opID, denied)
		}
		allow := findPSAppActivities(t, svc, store.ActivityFilter{SiteID: site.ID, Action: tc.opID, Decision: "allow", Limit: 10})
		if len(allow) != 0 {
			t.Fatalf("%s unexpected allow activities: %+v", tc.opID, allow)
		}
	}

	missingErr := func(name string, call func(siteID string) error) {
		t.Helper()
		err := call("missing-site")
		if !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("%s missing site err=%v, want store.ErrNotFound", name, err)
		}
	}
	missingErr("query", func(siteID string) error {
		_, err := svc.ReconDNSQuery(ctx, actor, siteID, recon.DNSQueryRequest{Name: "a.example"})
		return err
	})
	missingErr("smb", func(siteID string) error {
		_, err := svc.ReconSMBProbe(ctx, actor, siteID, recon.HostPortRequest{Host: "127.0.0.1"})
		return err
	})
	for _, opID := range []string{opsec.OperationDNSQuery, opsec.OperationSMBProbe} {
		denied := findPSAppActivities(t, svc, store.ActivityFilter{SiteID: "missing-site", Action: opID, Decision: "deny", Limit: 10})
		if len(denied) != 1 || denied[0].ResultCode != "not_found" || denied[0].Details == nil ||
			denied[0].Details.Summary != "Recon operation denied or failed" ||
			denied[0].Details.Result["error_code"] != "not_found" {
			t.Fatalf("%s missing site activity mismatch: %+v", opID, denied)
		}
	}
}
