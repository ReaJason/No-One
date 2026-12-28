package portscan

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"noone/internal/comm/ntlv"
	"noone/internal/comm/sessiontest"
)

func TestNormalizeRequestEnhancementDefaultsAndClamps(t *testing.T) {
	norm, err := NormalizeRequest(ScanRequest{IP: "127.0.0.1", Ports: []int{443, 22, 443}, GrabBanners: true})
	if err != nil {
		t.Fatalf("NormalizeRequest: %v", err)
	}
	if !norm.Enhanced || !norm.GrabBanners || norm.Fingerprint {
		t.Fatalf("unexpected enhancement flags: %+v", norm)
	}
	if norm.BannerTimeoutMS != DefaultBannerTimeoutMS || norm.BannerMaxBytes != DefaultBannerMaxBytes ||
		norm.UDPTimeoutMS != DefaultUDPTimeoutMS || norm.UDPMaxBytes != DefaultUDPMaxBytes ||
		norm.EnhancedBudgetMS != DefaultEnhancedBudgetMS {
		t.Fatalf("unexpected default enhancement values: %+v", norm)
	}

	low, err := NormalizeRequest(ScanRequest{
		IP: "127.0.0.1", Ports: []int{22}, Fingerprint: true,
		BannerTimeoutMS: 1, BannerMaxBytes: 1, UDPTimeoutMS: 1, UDPMaxBytes: 1, EnhancedBudgetMS: 1,
	})
	if err != nil {
		t.Fatalf("NormalizeRequest low clamp: %v", err)
	}
	if low.BannerTimeoutMS != MinBannerTimeoutMS || low.BannerMaxBytes != MinBannerMaxBytes ||
		low.UDPTimeoutMS != MinUDPTimeoutMS || low.UDPMaxBytes != MinUDPMaxBytes ||
		low.EnhancedBudgetMS != MinEnhancedBudgetMS {
		t.Fatalf("unexpected low clamp values: %+v", low)
	}
	if !low.Enhanced || low.GrabBanners || !low.Fingerprint {
		t.Fatalf("unexpected low clamp flags: %+v", low)
	}

	high, err := NormalizeRequest(ScanRequest{
		IP: "127.0.0.1", Ports: []int{22}, GrabBanners: true,
		BannerTimeoutMS: 999999, BannerMaxBytes: 999999, UDPTimeoutMS: 999999,
		UDPMaxBytes: 999999, EnhancedBudgetMS: 999999,
	})
	if err != nil {
		t.Fatalf("NormalizeRequest high clamp: %v", err)
	}
	if high.BannerTimeoutMS != MaxBannerTimeoutMS || high.BannerMaxBytes != MaxBannerMaxBytes ||
		high.UDPTimeoutMS != MaxUDPTimeoutMS || high.UDPMaxBytes != MaxUDPMaxBytes ||
		high.EnhancedBudgetMS != MaxEnhancedBudgetMS {
		t.Fatalf("unexpected high clamp values: %+v", high)
	}
}

func TestNormalizeRequestUDPPortsAndPayloadValidation(t *testing.T) {
	ports256 := make([]int, 256)
	for i := range ports256 {
		ports256[i] = i + 1
	}
	ports257 := append(append([]int(nil), ports256...), 257)
	portsOutOfRange := []int{0}
	portsTooHigh := []int{65536}

	cases := []struct {
		name    string
		req     ScanRequest
		wantErr string
		check   func(t *testing.T, norm NormalizedScan)
	}{
		{
			name: "ports deduplicated sorted and enabled",
			req:  ScanRequest{IP: "127.0.0.1", Ports: []int{80}, UDPProbePorts: []int{161, 53, 161}},
			check: func(t *testing.T, norm NormalizedScan) {
				if !norm.Enhanced || len(norm.UDPProbePorts) != 2 || norm.UDPProbePorts[0] != 53 || norm.UDPProbePorts[1] != 161 {
					t.Fatalf("unexpected udp ports: %+v", norm)
				}
				if norm.UDPPayloadHex != "" || len(norm.UDPPayload) != 0 {
					t.Fatalf("unexpected default payload: %+v", norm)
				}
			},
		},
		{
			name: "256 udp ports accepted", req: ScanRequest{IP: "127.0.0.1", Ports: []int{80}, UDPProbePorts: ports256},
			check: func(t *testing.T, norm NormalizedScan) {
				if len(norm.UDPProbePorts) != 256 {
					t.Fatalf("udp ports = %d, want 256", len(norm.UDPProbePorts))
				}
			},
		},
		{name: "257 udp ports rejected", req: ScanRequest{IP: "127.0.0.1", Ports: []int{80}, UDPProbePorts: ports257}, wantErr: "too_many_udp_ports"},
		{name: "udp port zero rejected", req: ScanRequest{IP: "127.0.0.1", Ports: []int{80}, UDPProbePorts: portsOutOfRange}, wantErr: "invalid_udp_ports"},
		{name: "udp port above range rejected", req: ScanRequest{IP: "127.0.0.1", Ports: []int{80}, UDPProbePorts: portsTooHigh}, wantErr: "invalid_udp_ports"},
		{
			name: "hex whitespace stripped normalized lowercase",
			req:  ScanRequest{IP: "127.0.0.1", Ports: []int{80}, UDPProbePorts: []int{53}, UDPPayloadHex: " 48\t65\n0A\r\f\v "},
			check: func(t *testing.T, norm NormalizedScan) {
				if norm.UDPPayloadHex != "48650a" || !bytes.Equal(norm.UDPPayload, []byte{'H', 'e', '\n'}) {
					t.Fatalf("payload = %q %q", norm.UDPPayloadHex, norm.UDPPayload)
				}
			},
		},
		{name: "odd hex rejected", req: ScanRequest{IP: "127.0.0.1", Ports: []int{80}, UDPProbePorts: []int{53}, UDPPayloadHex: "abc"}, wantErr: "invalid_udp_payload"},
		{name: "non hex rejected", req: ScanRequest{IP: "127.0.0.1", Ports: []int{80}, UDPProbePorts: []int{53}, UDPPayloadHex: "zz"}, wantErr: "invalid_udp_payload"},
		{name: "hex and text mutually exclusive", req: ScanRequest{IP: "127.0.0.1", Ports: []int{80}, UDPProbePorts: []int{53}, UDPPayloadHex: "48 65", UDPPayloadText: "hi"}, wantErr: "invalid_udp_payload"},
		{name: "hex payload requires ports", req: ScanRequest{IP: "127.0.0.1", Ports: []int{80}, UDPPayloadHex: "4849"}, wantErr: "udp_payload_requires_ports"},
		{name: "text payload requires ports", req: ScanRequest{IP: "127.0.0.1", Ports: []int{80}, UDPPayloadText: "PING"}, wantErr: "udp_payload_requires_ports"},
		{
			name: "whitespace only hex treated as empty payload",
			req:  ScanRequest{IP: "127.0.0.1", Ports: []int{80}, Fingerprint: true, UDPPayloadHex: " \t\n\r\f\v "},
			check: func(t *testing.T, norm NormalizedScan) {
				if !norm.Enhanced || norm.UDPPayloadHex != "" || len(norm.UDPPayload) != 0 {
					t.Fatalf("unexpected norm: %+v", norm)
				}
			},
		},
		{
			name: "text payload preserved",
			req:  ScanRequest{IP: "127.0.0.1", Ports: []int{80}, UDPProbePorts: []int{53}, UDPPayloadText: "PING"},
			check: func(t *testing.T, norm NormalizedScan) {
				if norm.UDPPayloadHex != "50494e47" || string(norm.UDPPayload) != "PING" {
					t.Fatalf("unexpected text payload: %+v", norm)
				}
			},
		},
		{
			name: "exact maximum hex payload accepted",
			req:  ScanRequest{IP: "127.0.0.1", Ports: []int{80}, UDPProbePorts: []int{53}, UDPPayloadHex: strings.Repeat("ab", MaxUDPPayloadBytes)},
			check: func(t *testing.T, norm NormalizedScan) {
				if len(norm.UDPPayload) != MaxUDPPayloadBytes || len(norm.UDPPayloadHex) != MaxUDPPayloadBytes*2 {
					t.Fatalf("payload len = %d hex=%d", len(norm.UDPPayload), len(norm.UDPPayloadHex))
				}
			},
		},
		{
			name:    "hex payload above maximum rejected",
			req:     ScanRequest{IP: "127.0.0.1", Ports: []int{80}, UDPProbePorts: []int{53}, UDPPayloadHex: strings.Repeat("ab", MaxUDPPayloadBytes+1)},
			wantErr: "udp_payload_too_large",
		},
		{
			name:    "text payload above maximum rejected",
			req:     ScanRequest{IP: "127.0.0.1", Ports: []int{80}, UDPProbePorts: []int{53}, UDPPayloadText: strings.Repeat("a", MaxUDPPayloadBytes+1)},
			wantErr: "udp_payload_too_large",
		},
		{
			name: "ports expr and enhanced fields coexist",
			req:  ScanRequest{IP: "127.0.0.1", PortsExpr: "80,443", GrabBanners: true, UDPProbePorts: []int{53}},
			check: func(t *testing.T, norm NormalizedScan) {
				if len(norm.Ports) != 2 || norm.Ports[0] != 80 || norm.Ports[1] != 443 || !norm.Enhanced {
					t.Fatalf("unexpected norm: %+v", norm)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			norm, err := NormalizeRequest(tc.req)
			if tc.wantErr != "" {
				if pErr, ok := errors.AsType[*Error](err); !ok || pErr.Code != tc.wantErr {
					t.Fatalf("err=%v, want code %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("NormalizeRequest: %v", err)
			}
			if tc.check != nil {
				tc.check(t, norm)
			}
		})
	}
}

func TestApplyEnhancedResponseDataFiltersSortsAndCounts(t *testing.T) {
	result := BuildResponse("10.0.0.5", []int{22, 80}, []int{80, 22}, 2, "java", 12)
	norm := NormalizedScan{IP: "10.0.0.5", GrabBanners: true, Fingerprint: true, UDPProbePorts: []int{53, 161}}
	data := map[string]any{
		"bn": `[{"port":80,"banner":"HTTP/1.1 200 OK","bytes_read":15,"duration_ms":3},{"port":443,"banner":"extra"},{"port":22,"banner":"SSH-2.0-OpenSSH_9.6","raw_hex":"535348","bytes_read":21,"duration_ms":4}]`,
		"fp": `[{"port":80,"service":"http","product":"nginx","version":"1.25","confidence":"high","evidence":["header"]},{"port":22,"service":"ssh","product":"OpenSSH","version":"9.6","confidence":"high"},{"port":3389,"service":"rdp","confidence":"medium"}]`,
		"ur": `[{"port":161,"status":"responded","sent_bytes":2,"response_bytes":3,"response_hex":"010203","source":"udp"},{"port":9999,"status":"responded"},{"port":53,"status":"responded","sent_bytes":4,"response_bytes":5,"source":"udp"},{"port":53,"status":"timeout"}]`,
	}
	if err := applyEnhancedResponseData(result, data, norm); err != nil {
		t.Fatalf("applyEnhancedResponseData: %v", err)
	}
	if !result.Enhanced || len(result.Banners) != 2 || result.Banners[0].Port != 22 || result.Banners[1].Port != 80 {
		t.Fatalf("unexpected banners: %+v", result.Banners)
	}
	if len(result.Fingerprints) != 2 || result.Fingerprints[0].Port != 22 || result.Fingerprints[1].Service != "http" {
		t.Fatalf("unexpected fingerprints: %+v", result.Fingerprints)
	}
	if len(result.UDPProbes) != 3 || result.UDPProbes[0].Port != 53 || result.UDPProbes[0].Host != "10.0.0.5" ||
		result.UDPProbes[1].Port != 53 || result.UDPProbes[2].Port != 161 || result.UDPProbes[2].Host != "10.0.0.5" {
		t.Fatalf("unexpected udp probes: %+v", result.UDPProbes)
	}
	if len(result.RespondedUDPPorts) != 2 || result.RespondedUDPPorts[0] != 53 || result.RespondedUDPPorts[1] != 161 {
		t.Fatalf("unexpected responded ports: %+v", result.RespondedUDPPorts)
	}
	if result.Summary.BannerCount != 2 || result.Summary.FingerprintCount != 2 ||
		result.Summary.UDPProbeCount != 3 || result.Summary.UDPRespondedCount != 2 {
		t.Fatalf("unexpected summary counts: %+v", result.Summary)
	}
}

func TestApplyEnhancedResponseDataRejectsMalformedJSON(t *testing.T) {
	cases := []struct {
		name string
		norm NormalizedScan
		data map[string]any
	}{
		{name: "invalid banner json", norm: NormalizedScan{IP: "127.0.0.1", GrabBanners: true}, data: map[string]any{"bn": `{`}},
		{name: "wrong banner shape", norm: NormalizedScan{IP: "127.0.0.1", GrabBanners: true}, data: map[string]any{"bn": `{}`}},
		{name: "invalid fingerprint json", norm: NormalizedScan{IP: "127.0.0.1", Fingerprint: true}, data: map[string]any{"fp": `not-json`}},
		{name: "invalid udp json", norm: NormalizedScan{IP: "127.0.0.1", UDPProbePorts: []int{53}}, data: map[string]any{"ur": `[`}},
		{name: "wrong udp shape", norm: NormalizedScan{IP: "127.0.0.1", UDPProbePorts: []int{53}}, data: map[string]any{"ur": `{"port":53}`}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := BuildResponse("127.0.0.1", []int{80}, nil, 1, "java", 1)
			if err := applyEnhancedResponseData(result, tc.data, tc.norm); err == nil {
				t.Fatal("expected decode error")
			}
		})
	}
	if err := applyEnhancedResponseData(nil, map[string]any{}, NormalizedScan{}); err == nil {
		t.Fatal("expected nil response error")
	}
}

func TestApplyEnhancedResponseDataSkipsDisabledSections(t *testing.T) {
	result := BuildResponse("127.0.0.1", []int{80}, []int{80}, 1, "java", 1)
	if err := applyEnhancedResponseData(result, map[string]any{"bn": `{`, "fp": `{`, "ur": `{`}, NormalizedScan{IP: "127.0.0.1"}); err != nil {
		t.Fatalf("disabled sections should not be decoded: %v", err)
	}
	if len(result.Banners) != 0 || len(result.Fingerprints) != 0 || len(result.UDPProbes) != 0 {
		t.Fatalf("disabled sections populated: %+v", result)
	}
}

func startBannerTestServer(t *testing.T, banner string) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen tcp: %v", err)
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

func startUDPEchoTestServer(t *testing.T) int {
	t.Helper()
	addr, err := net.ResolveUDPAddr("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("resolve udp: %v", err)
	}
	conn, err := net.ListenUDP("udp", addr)
	if err != nil {
		t.Fatalf("listen udp: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	go func() {
		buf := make([]byte, 2048)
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

func intArg(t *testing.T, args map[string]any, key string) int {
	t.Helper()
	raw := strings.TrimSpace(ntlv.ScalarString(args[key]))
	value, err := strconv.Atoi(raw)
	if err != nil {
		t.Fatalf("arg %s=%q is not integer: %v", key, raw, err)
	}
	return value
}

func TestClientEnhancedScanOverNNEPAndRealSockets(t *testing.T) {
	banner := "SSH-2.0-OpenSSH_9.6p1 Ubuntu-3ubuntu13\r\n"
	tcpPort := startBannerTestServer(t, banner)
	udpPort := startUDPEchoTestServer(t)

	argsCh := make(chan map[string]any, 1)
	_, sess := sessiontest.NewServer(t, bytes.Repeat([]byte{0x55}, 32), func(_ context.Context, request map[string]any) map[string]any {
		if ntlv.ScalarString(request["plugin_id"]) != PluginID || ntlv.ScalarString(request["plugin_ver"]) != PluginVer {
			return map[string]any{"status": "error", "error_code": "unexpected_plugin"}
		}
		args, ok := request["args"].(map[string]any)
		if !ok {
			return map[string]any{"status": "error", "error_code": "invalid_args"}
		}
		argsCh <- args
		portsArg, ok := args["p"].([]byte)
		if !ok {
			return map[string]any{"status": "error", "error_code": "invalid_ports"}
		}
		udpPortsArg, ok := args["up"].([]byte)
		if !ok {
			return map[string]any{"status": "error", "error_code": "invalid_udp_ports"}
		}
		ports := UnpackPorts(portsArg)
		udpPorts := UnpackPorts(udpPortsArg)
		payloadHex := ntlv.ScalarString(args["uh"])
		payload, _ := hex.DecodeString(payloadHex)
		var open []int
		var banners []BannerCapture
		for _, p := range ports {
			conn, dialErr := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(p)), time.Second)
			if dialErr != nil {
				continue
			}
			open = append(open, p)
			_ = conn.SetReadDeadline(time.Now().Add(time.Second))
			buf := make([]byte, 512)
			n, _ := conn.Read(buf)
			_ = conn.Close()
			if n > 0 {
				raw := append([]byte(nil), buf[:n]...)
				banners = append(banners, BannerCapture{Port: p, Banner: string(raw), RawHex: hex.EncodeToString(raw), BytesRead: len(raw), DurationMS: 2})
			}
		}
		var udpResults []UDPProbeResult
		for _, p := range udpPorts {
			conn, dialErr := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: p})
			if dialErr != nil {
				continue
			}
			_ = conn.SetDeadline(time.Now().Add(time.Second))
			_, _ = conn.Write(payload)
			buf := make([]byte, 512)
			n, readErr := conn.Read(buf)
			_ = conn.Close()
			if readErr != nil {
				udpResults = append(udpResults, UDPProbeResult{Port: p, Status: "timeout", SentHex: payloadHex, SentBytes: len(payload), Source: "udp"})
				continue
			}
			resp := append([]byte(nil), buf[:n]...)
			udpResults = append(udpResults, UDPProbeResult{
				Port: p, Status: "responded", SentHex: payloadHex, SentBytes: len(payload),
				ResponseHex: hex.EncodeToString(resp), ResponseText: string(resp),
				ResponseBytes: len(resp), Source: "udp", DurationMS: 3,
			})
		}
		bannersJSON, _ := json.Marshal(banners)
		fingerprintsJSON, _ := json.Marshal([]ServiceFingerprint{{
			Port: tcpPort, Service: "ssh", Product: "OpenSSH", Version: "9.6p1", Confidence: "high", Evidence: []string{"banner"},
		}})
		udpJSON, _ := json.Marshal(udpResults)
		return map[string]any{
			"status": "ok", "runtime": "node", "cache_mode": "vm_context", "duration_ms": int64(9),
			"data": map[string]any{
				"ok": "1", "o": PackPorts(open), "n": strconv.Itoa(len(ports)), "ms": "9", "b": "net",
				"bn": string(bannersJSON), "fp": string(fingerprintsJSON), "ur": string(udpJSON),
			},
		}
	})

	cli := NewClient(sess, []byte("port-scan-enhanced"), "")
	resp, err := cli.ScanContext(context.Background(), ScanRequest{
		IP:               "127.0.0.1",
		Ports:            []int{tcpPort},
		GrabBanners:      true,
		Fingerprint:      true,
		BannerTimeoutMS:  700,
		BannerMaxBytes:   1024,
		UDPProbePorts:    []int{udpPort},
		UDPPayloadHex:    "50 49 4e 47\n",
		UDPTimeoutMS:     800,
		UDPMaxBytes:      2048,
		EnhancedBudgetMS: 4000,
	})
	if err != nil {
		t.Fatalf("ScanContext: %v", err)
	}
	args := <-argsCh
	if ntlv.ScalarString(args["gb"]) != "1" || ntlv.ScalarString(args["fp"]) != "1" || ntlv.ScalarString(args["ud"]) != "1" {
		t.Fatalf("enhancement flags not forwarded: %#v", args)
	}
	if ntlv.ScalarString(args["uh"]) != "50494e47" {
		t.Fatalf("cleaned hex payload = %q", ntlv.ScalarString(args["uh"]))
	}
	if intArg(t, args, "bt") != 700 || intArg(t, args, "bb") != 1024 ||
		intArg(t, args, "ut") != 800 || intArg(t, args, "um") != 2048 || intArg(t, args, "eh") != 4000 {
		t.Fatalf("enhanced timing args mismatch: %#v", args)
	}
	udpPortsArg, ok := args["up"].([]byte)
	if !ok {
		t.Fatalf("udp ports arg type = %T", args["up"])
	}
	if !bytes.Equal(udpPortsArg, PackPorts([]int{udpPort})) {
		t.Fatalf("udp ports arg mismatch: %x", args["up"])
	}
	if !resp.Enhanced || len(resp.OpenPorts) != 1 || resp.OpenPorts[0] != tcpPort {
		t.Fatalf("unexpected base response: %+v", resp)
	}
	if len(resp.Banners) != 1 || resp.Banners[0].Port != tcpPort || resp.Banners[0].Banner != banner ||
		resp.Banners[0].RawHex != hex.EncodeToString([]byte(banner)) {
		t.Fatalf("unexpected banners: %+v", resp.Banners)
	}
	if len(resp.Fingerprints) != 1 || resp.Fingerprints[0].Service != "ssh" || resp.Fingerprints[0].Product != "OpenSSH" {
		t.Fatalf("unexpected fingerprints: %+v", resp.Fingerprints)
	}
	if len(resp.UDPProbes) != 1 || resp.UDPProbes[0].Status != "responded" ||
		resp.UDPProbes[0].Host != "127.0.0.1" || resp.UDPProbes[0].ResponseText != "ECHO:PING" ||
		resp.UDPProbes[0].SentHex != "50494e47" {
		t.Fatalf("unexpected udp probes: %+v", resp.UDPProbes)
	}
	if len(resp.RespondedUDPPorts) != 1 || resp.RespondedUDPPorts[0] != udpPort {
		t.Fatalf("unexpected responded udp ports: %+v", resp.RespondedUDPPorts)
	}
	if resp.Summary.BannerCount != 1 || resp.Summary.FingerprintCount != 1 ||
		resp.Summary.UDPProbeCount != 1 || resp.Summary.UDPRespondedCount != 1 {
		t.Fatalf("unexpected summary: %+v", resp.Summary)
	}
}

func TestClientEnhancedScanErrorMapping(t *testing.T) {
	cases := []struct {
		name     string
		response map[string]any
		wantCode string
	}{
		{
			name:     "endpoint exec error",
			response: map[string]any{"status": "error", "error_code": "plugin_exec_failed", "error_message": "sandbox failed"},
			wantCode: "plugin_exec_failed",
		},
		{
			name: "plugin enhancement error",
			response: map[string]any{
				"status": "ok", "runtime": "node", "duration_ms": int64(1),
				"data": map[string]any{"ok": "0", "error_code": "invalid_udp_payload", "error_message": "bad payload"},
			},
			wantCode: "invalid_udp_payload",
		},
		{
			name: "plugin missing error code falls back",
			response: map[string]any{
				"status": "ok", "runtime": "node", "duration_ms": int64(1),
				"data": map[string]any{"ok": "0", "error_message": "failed"},
			},
			wantCode: "scan_failed",
		},
		{
			name: "malformed enhanced banner json",
			response: map[string]any{
				"status": "ok", "runtime": "node", "duration_ms": int64(1),
				"data": map[string]any{"ok": "1", "o": []byte{}, "n": "1", "ms": "1", "bn": "not json"},
			},
			wantCode: "decode_failed",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, sess := sessiontest.NewServer(t, bytes.Repeat([]byte{0x56}, 32), func(_ context.Context, _ map[string]any) map[string]any {
				return tc.response
			})
			cli := NewClient(sess, []byte("port-scan-client"), "")
			_, err := cli.ScanContext(context.Background(), ScanRequest{
				IP: "127.0.0.1", Ports: []int{80}, GrabBanners: true,
			})
			if pErr, ok := errors.AsType[*Error](err); !ok || pErr.Code != tc.wantCode {
				t.Fatalf("err=%v, want code %q", err, tc.wantCode)
			}
		})
	}
}

func TestClientBasicScanOmitsEnhancementArgs(t *testing.T) {
	argsCh := make(chan map[string]any, 1)
	_, sess := sessiontest.NewServer(t, bytes.Repeat([]byte{0x57}, 32), func(_ context.Context, request map[string]any) map[string]any {
		args, _ := request["args"].(map[string]any)
		argsCh <- args
		return map[string]any{
			"status": "ok", "runtime": "node", "duration_ms": int64(1),
			"data": map[string]any{"ok": "1", "o": []byte{}, "n": "1", "ms": "1", "b": "net"},
		}
	})
	cli := NewClient(sess, []byte("port-scan-basic"), "")
	resp, err := cli.ScanContext(context.Background(), ScanRequest{IP: "127.0.0.1", Ports: []int{80}})
	if err != nil {
		t.Fatalf("ScanContext: %v", err)
	}
	args := <-argsCh
	for _, key := range []string{"eh", "gb", "bt", "bb", "fp", "ud", "up", "uh", "ut", "um"} {
		if _, exists := args[key]; exists {
			t.Fatalf("basic scan forwarded enhancement arg %q=%v", key, args[key])
		}
	}
	if resp.Enhanced || resp.Summary.BannerCount != 0 || resp.Backend != "net" {
		t.Fatalf("unexpected basic response: %+v", resp)
	}
}
