package portscan

import (
	"bytes"
	"context"
	"errors"
	"net"
	"strconv"
	"testing"

	"noone/internal/comm/ntlv"
	"noone/internal/comm/sessiontest"
)

func TestPackAndUnpackPorts(t *testing.T) {
	in := []int{22, 80, 443, 3306, 6379, 27017, 65535}
	packed := PackPorts(in)
	if len(packed) != len(in)*2 {
		t.Fatalf("packed length = %d, want %d", len(packed), len(in)*2)
	}
	got := UnpackPorts(packed)
	if len(got) != len(in) {
		t.Fatalf("unpacked len = %d, want %d", len(got), len(in))
	}
	for i := range in {
		if got[i] != in[i] {
			t.Fatalf("port[%d] = %d, want %d", i, got[i], in[i])
		}
	}
}

func TestNormalizeRequest(t *testing.T) {
	norm, err := NormalizeRequest(ScanRequest{
		IP:                     "127.0.0.1",
		Ports:                  []int{80, 22, 80},
		PortsExpr:              "443, 8000-8002",
		IncludeCommonRiskPorts: false,
	})
	if err != nil {
		t.Fatalf("NormalizeRequest failed: %v", err)
	}
	want := []int{22, 80, 443, 8000, 8001, 8002}
	if len(norm.Ports) != len(want) {
		t.Fatalf("ports = %v, want %v", norm.Ports, want)
	}
	for i := range want {
		if norm.Ports[i] != want[i] {
			t.Fatalf("ports[%d] = %d, want %d", i, norm.Ports[i], want[i])
		}
	}

	if _, err := NormalizeRequest(ScanRequest{IP: "bad host/path", Ports: []int{80}}); err == nil {
		t.Fatal("expected error for invalid IP")
	}
	if _, err := NormalizeRequest(ScanRequest{IP: "127.0.0.1", PortsExpr: "8000-7000"}); err == nil {
		t.Fatal("expected error for inverted range")
	}
	if _, err := NormalizeRequest(ScanRequest{IP: "127.0.0.1"}); err == nil {
		t.Fatal("expected error when no ports provided")
	}
	common, err := NormalizeRequest(ScanRequest{IP: "::1", IncludeCommonRiskPorts: true})
	if err != nil {
		t.Fatalf("IPv6 + common risk ports failed: %v", err)
	}
	if common.IP != "::1" || len(common.Ports) != len(CommonRiskPorts()) {
		t.Fatalf("unexpected normalized common scan: %+v", common)
	}
}

func TestBuildResponseSeverityOrdering(t *testing.T) {
	resp := BuildResponse("127.0.0.1", []int{22, 3306, 6379, 12345}, []int{12345, 22, 3306, 6379}, 4, "nio", 12)
	if resp.Summary.OpenCount != 4 || resp.Summary.CriticalCount != 1 || resp.Summary.HighCount != 1 || resp.Summary.MediumCount != 1 || resp.Summary.InfoCount != 1 {
		t.Fatalf("unexpected summary: %+v", resp.Summary)
	}
	wantPorts := []int{6379, 3306, 22, 12345}
	for i, p := range wantPorts {
		if resp.Findings[i].Port != p {
			t.Fatalf("findings[%d].Port = %d, want %d (full=%+v)", i, resp.Findings[i].Port, p, resp.Findings)
		}
	}
	if resp.Findings[0].Service != "Redis" || resp.Findings[0].RiskLevel != "critical" {
		t.Fatalf("unexpected top finding: %+v", resp.Findings[0])
	}
}

func TestClientScanContextOverNNEPAndRealTCP(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = ln.Close() }()
	openAddr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("unexpected open listener addr: %T", ln.Addr())
	}
	openPort := openAddr.Port

	tmpLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen closed port: %v", err)
	}
	closedAddr, ok := tmpLn.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("unexpected closed listener addr: %T", tmpLn.Addr())
	}
	closedPort := closedAddr.Port
	_ = tmpLn.Close()

	_, sess := sessiontest.NewServer(t, bytes.Repeat([]byte{0x53}, 32), func(_ context.Context, request map[string]any) map[string]any {
		if ntlv.ScalarString(request["plugin_id"]) != PluginID || ntlv.ScalarString(request["plugin_ver"]) != PluginVer {
			return map[string]any{"status": "error", "error_code": "unexpected_plugin"}
		}
		args, ok := request["args"].(map[string]any)
		if !ok {
			return map[string]any{"status": "error", "error_code": "invalid_args"}
		}
		ip := ntlv.ScalarString(args["ip"])
		packed, _ := args["p"].([]byte)
		ports := UnpackPorts(packed)
		var open []int
		for _, p := range ports {
			conn, dialErr := net.Dial("tcp", net.JoinHostPort(ip, strconv.Itoa(p)))
			if dialErr == nil {
				_ = conn.Close()
				open = append(open, p)
			}
		}
		return map[string]any{
			"status":      "ok",
			"runtime":     "java",
			"cache_mode":  "classloader",
			"duration_ms": int64(5),
			"data": map[string]any{
				"ok": "1",
				"o":  PackPorts(open),
				"n":  strconv.Itoa(len(ports)),
				"ms": "5",
				"b":  "nio",
			},
		}
	})

	cli := NewClient(sess, []byte("port-scan-plugin-bytes"), "")
	resp, err := cli.ScanContext(context.Background(), ScanRequest{
		IP:    "127.0.0.1",
		Ports: []int{openPort, closedPort},
	})
	if err != nil {
		t.Fatalf("ScanContext failed: %v", err)
	}
	if len(resp.OpenPorts) != 1 || resp.OpenPorts[0] != openPort {
		t.Fatalf("OpenPorts = %v, want [%d]", resp.OpenPorts, openPort)
	}
	if resp.Backend != "nio" || resp.Summary.CheckedCount != 2 || resp.Summary.TotalRequested != 2 || resp.Truncated {
		t.Fatalf("unexpected response: %+v", resp)
	}
}

func TestClientScanRejectsMalformedEndpointPayload(t *testing.T) {
	cases := []struct {
		name string
		data map[string]any
	}{
		{
			name: "odd open ports byte length",
			data: map[string]any{"ok": "1", "o": []byte{0x00, 0x50, 0x01}, "n": "1", "ms": "2"},
		},
		{
			name: "zero port in open ports payload",
			data: map[string]any{"ok": "1", "o": []byte{0x00, 0x00}, "n": "1", "ms": "2"},
		},
		{
			name: "invalid checked count",
			data: map[string]any{"ok": "1", "o": []byte{}, "n": "NaN", "ms": "2"},
		},
		{
			name: "missing checked count",
			data: map[string]any{"ok": "1", "o": []byte{}, "ms": "2"},
		},
		{
			name: "negative duration",
			data: map[string]any{"ok": "1", "o": []byte{}, "n": "1", "ms": "-5"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, sess := sessiontest.NewServer(t, bytes.Repeat([]byte{0x54}, 32), func(_ context.Context, _ map[string]any) map[string]any {
				return map[string]any{
					"status":      "ok",
					"runtime":     "java",
					"cache_mode":  "classloader",
					"duration_ms": int64(2),
					"data":        tc.data,
				}
			})
			cli := NewClient(sess, []byte("port-scan-plugin-bytes"), "")
			_, err := cli.ScanContext(context.Background(), ScanRequest{
				IP:    "127.0.0.1",
				Ports: []int{80},
			})
			if err == nil {
				t.Fatalf("expected decode_failed error for %s, got nil", tc.name)
			}
			if pErr, ok := errors.AsType[*Error](err); !ok || pErr.Code != "decode_failed" {
				t.Fatalf("got err=%v, want decode_failed", err)
			}
		})
	}
}
