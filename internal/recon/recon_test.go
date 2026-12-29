package recon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"noone/internal/comm/ntlv"
	"noone/internal/comm/sessiontest"
)

func TestStringListJSONAndSplitNames(t *testing.T) {
	var fromString StringList
	if err := json.Unmarshal([]byte(`"a.example, b.example; c.example\nd.example\te.example"`), &fromString); err != nil {
		t.Fatalf("unmarshal string: %v", err)
	}
	want := []string{"a.example", "b.example", "c.example", "d.example", "e.example"}
	if len(fromString) != len(want) {
		t.Fatalf("fromString = %v, want %v", fromString, want)
	}
	for i := range want {
		if fromString[i] != want[i] {
			t.Fatalf("fromString[%d] = %q, want %q", i, fromString[i], want[i])
		}
	}

	var fromArray StringList
	if err := json.Unmarshal([]byte(`["one.example","two.example"]`), &fromArray); err != nil {
		t.Fatalf("unmarshal array: %v", err)
	}
	if len(fromArray) != 2 || fromArray[0] != "one.example" || fromArray[1] != "two.example" {
		t.Fatalf("fromArray = %v", fromArray)
	}

	var empty StringList
	if err := empty.UnmarshalJSON([]byte("")); err != nil || empty != nil {
		t.Fatalf("direct empty unmarshal = %v err=%v", empty, err)
	}
	if err := json.Unmarshal([]byte("null"), &empty); err != nil || empty != nil {
		t.Fatalf("unmarshal null = %v err=%v", empty, err)
	}
	var bad StringList
	if err := json.Unmarshal([]byte(`123`), &bad); err == nil {
		t.Fatal("expected non-string JSON error")
	}
	encoded, err := json.Marshal(StringList{"x.example", "y.example"})
	if err != nil || string(encoded) != `["x.example","y.example"]` {
		t.Fatalf("marshal = %s err=%v", encoded, err)
	}
	if got := SplitNames(" , ; a.example\tb.example\r\nc.example "); len(got) != 3 || got[2] != "c.example" {
		t.Fatalf("SplitNames = %v", got)
	}
	if got := SplitNames(" ,;\t"); len(got) != 0 {
		t.Fatalf("SplitNames blank = %v", got)
	}
}

func assertCode(t *testing.T, err error, want string) {
	t.Helper()
	if rErr, ok := errors.AsType[*Error](err); !ok || rErr.Code != want {
		t.Fatalf("err=%v, want code %q", err, want)
	}
}

func TestNormalizeDNSQuery(t *testing.T) {
	norm, err := NormalizeDNSQuery(DNSQueryRequest{Name: "  Example.COM. "})
	if err != nil {
		t.Fatalf("NormalizeDNSQuery: %v", err)
	}
	if norm.Name != "Example.COM" || norm.RecordType != "A" || norm.Server != "" ||
		norm.ServerPort != DefaultDNSServerPort || norm.TimeoutMS != DefaultDNSTimeoutMS {
		t.Fatalf("unexpected defaults: %+v", norm)
	}

	allTypes := []string{"a", "aaAA", "cname", "mx", "txt", "ns", "ptr", "srv", "caa", "soa", "any"}
	for _, rt := range allTypes {
		got, typeErr := NormalizeDNSQuery(DNSQueryRequest{Name: "example.com", RecordType: rt})
		wantType := strings.ToUpper(rt)
		if typeErr != nil || got.RecordType != wantType {
			t.Fatalf("record type %q normalized=%+v err=%v", rt, got, typeErr)
		}
	}

	clamped, err := NormalizeDNSQuery(DNSQueryRequest{
		Name: "example.com", RecordType: "TXT", Server: " [2001:db8::53] ", ServerPort: 5353, TimeoutMS: 1,
	})
	if err != nil {
		t.Fatalf("NormalizeDNSQuery clamp low: %v", err)
	}
	if clamped.Server != "2001:db8::53" || clamped.ServerPort != 5353 || clamped.TimeoutMS != MinDNSTimeoutMS {
		t.Fatalf("unexpected low clamp: %+v", clamped)
	}
	high, err := NormalizeDNSQuery(DNSQueryRequest{Name: "_sip._tcp.example.com", TimeoutMS: 999999})
	if err != nil || high.TimeoutMS != MaxDNSTimeoutMS {
		t.Fatalf("high clamp = %+v err=%v", high, err)
	}

	invalid := []struct {
		name string
		req  DNSQueryRequest
		code string
	}{
		{name: "empty name", req: DNSQueryRequest{Name: "  "}, code: "invalid_name"},
		{name: "root dot", req: DNSQueryRequest{Name: "."}, code: "invalid_name"},
		{name: "double trailing dot", req: DNSQueryRequest{Name: "example.com.."}, code: "invalid_name"},
		{name: "empty label", req: DNSQueryRequest{Name: "a..example.com"}, code: "invalid_name"},
		{name: "oversized name", req: DNSQueryRequest{Name: strings.Repeat("a", 60) + "." + strings.Repeat("b", 60) + "." + strings.Repeat("c", 60) + "." + strings.Repeat("d", 60) + "." + strings.Repeat("e", 20)}, code: "invalid_name"},
		{name: "oversized label", req: DNSQueryRequest{Name: strings.Repeat("a", 64) + ".com"}, code: "invalid_name"},
		{name: "control char", req: DNSQueryRequest{Name: "a\x01.example"}, code: "invalid_name"},
		{name: "space inside", req: DNSQueryRequest{Name: "a b.example"}, code: "invalid_name"},
		{name: "slash", req: DNSQueryRequest{Name: "a/b.example"}, code: "invalid_name"},
		{name: "backslash", req: DNSQueryRequest{Name: `a\b.example`}, code: "invalid_name"},
		{name: "question", req: DNSQueryRequest{Name: "a?b.example"}, code: "invalid_name"},
		{name: "hash", req: DNSQueryRequest{Name: "a#b.example"}, code: "invalid_name"},
		{name: "at", req: DNSQueryRequest{Name: "a@b.example"}, code: "invalid_name"},
		{name: "colon", req: DNSQueryRequest{Name: "a:b.example"}, code: "invalid_name"},
		{name: "invalid type", req: DNSQueryRequest{Name: "example.com", RecordType: "INVALID"}, code: "invalid_record_type"},
		{name: "invalid resolver mode", req: DNSQueryRequest{Name: "example.com", ResolverMode: "native"}, code: "invalid_resolver_mode"},
		{name: "system resolver server conflict", req: DNSQueryRequest{Name: "example.com", ResolverMode: ResolverModeSystem, Server: "8.8.8.8"}, code: "invalid_resolver_mode"},
		{name: "system resolver port conflict", req: DNSQueryRequest{Name: "example.com", ResolverMode: ResolverModeSystem, ServerPort: 53}, code: "invalid_resolver_mode"},
		{name: "invalid server slash", req: DNSQueryRequest{Name: "example.com", Server: "1.1.1.1/x"}, code: "invalid_server"},
		{name: "invalid server bracket only", req: DNSQueryRequest{Name: "example.com", Server: "[]"}, code: "invalid_server"},
		{name: "invalid server oversized", req: DNSQueryRequest{Name: "example.com", Server: strings.Repeat("a", 254)}, code: "invalid_server"},
		{name: "invalid port high", req: DNSQueryRequest{Name: "example.com", ServerPort: 65536}, code: "invalid_port"},
		{name: "invalid port negative", req: DNSQueryRequest{Name: "example.com", ServerPort: -1}, code: "invalid_port"},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NormalizeDNSQuery(tc.req)
			assertCode(t, err, tc.code)
		})
	}
}

func TestNormalizeDNSBulk(t *testing.T) {
	names := make([]string, MaxDNSBulkNames)
	for i := range names {
		names[i] = fmt.Sprintf("host-%03d.example", i)
	}
	norm, err := NormalizeDNSBulk(DNSBulkRequest{Names: StringList(names)})
	if err != nil {
		t.Fatalf("NormalizeDNSBulk max names: %v", err)
	}
	if len(norm.Names) != MaxDNSBulkNames || norm.RecordType != "A" || norm.ServerPort != 53 ||
		norm.TimeoutMS != 3000 || norm.Concurrency != DefaultBulkConcurrency {
		t.Fatalf("unexpected max bulk norm: %+v", norm)
	}

	dedup, err := NormalizeDNSBulk(DNSBulkRequest{
		Names:       StringList{"A.example, b.example", "a.example", "B.EXAMPLE; c.example."},
		RecordType:  "txt",
		Server:      " 8.8.8.8 ",
		ServerPort:  5353,
		TimeoutMS:   50,
		Concurrency: 999,
	})
	if err != nil {
		t.Fatalf("NormalizeDNSBulk split: %v", err)
	}
	wantNames := []string{"A.example", "b.example", "c.example"}
	if len(dedup.Names) != len(wantNames) || dedup.Names[0] != wantNames[0] || dedup.Names[1] != wantNames[1] || dedup.Names[2] != wantNames[2] {
		t.Fatalf("names = %v, want %v", dedup.Names, wantNames)
	}
	if dedup.RecordType != "TXT" || dedup.Server != "8.8.8.8" || dedup.ServerPort != 5353 ||
		dedup.TimeoutMS != MinDNSTimeoutMS || dedup.Concurrency != MaxBulkConcurrency {
		t.Fatalf("unexpected dedup norm: %+v", dedup)
	}
	lowConc, err := NormalizeDNSBulk(DNSBulkRequest{Names: StringList{"a.example"}, TimeoutMS: 999999, Concurrency: -5})
	if err != nil || lowConc.TimeoutMS != MaxDNSTimeoutMS || lowConc.Concurrency != 1 {
		t.Fatalf("low conc = %+v err=%v", lowConc, err)
	}

	tooMany := append(append([]string(nil), names...), "extra.example")
	_, err = NormalizeDNSBulk(DNSBulkRequest{Names: StringList(tooMany)})
	assertCode(t, err, "too_many_names")

	expandedTooMany := make([]string, 0, 200)
	for i := range 129 {
		expandedTooMany = append(expandedTooMany, fmt.Sprintf("a%d.example,b%d.example", i, i))
	}
	_, err = NormalizeDNSBulk(DNSBulkRequest{Names: StringList(expandedTooMany)})
	assertCode(t, err, "too_many_names")

	_, err = NormalizeDNSBulk(DNSBulkRequest{})
	assertCode(t, err, "invalid_names")
	_, err = NormalizeDNSBulk(DNSBulkRequest{Names: StringList{" , ", "  "}})
	assertCode(t, err, "invalid_names")
	_, err = NormalizeDNSBulk(DNSBulkRequest{Names: StringList{"good.example", "bad/name"}})
	assertCode(t, err, "invalid_name")
	_, err = NormalizeDNSBulk(DNSBulkRequest{Names: StringList{"good.example"}, RecordType: "BAD"})
	assertCode(t, err, "invalid_record_type")
	_, err = NormalizeDNSBulk(DNSBulkRequest{Names: StringList{"good.example"}, Server: "bad server"})
	assertCode(t, err, "invalid_server")
	_, err = NormalizeDNSBulk(DNSBulkRequest{Names: StringList{"good.example"}, ServerPort: 70000})
	assertCode(t, err, "invalid_port")
	_, err = NormalizeDNSBulk(DNSBulkRequest{Names: StringList{"good.example"}, ResolverMode: ResolverModeSystem, Server: "8.8.8.8"})
	assertCode(t, err, "invalid_resolver_mode")
	_, err = NormalizeDNSBulk(DNSBulkRequest{Names: StringList{"good.example"}, ResolverMode: ResolverModeSystem, ServerPort: 5353})
	assertCode(t, err, "invalid_resolver_mode")
}

func TestNormalizeSystemResolverAndUDPExpectation(t *testing.T) {
	query, err := NormalizeDNSQuery(DNSQueryRequest{Name: "example.com", ResolverMode: " SYSTEM "})
	if err != nil {
		t.Fatalf("NormalizeDNSQuery system: %v", err)
	}
	if query.ResolverMode != ResolverModeSystem || query.Server != "" || query.ServerPort != 0 ||
		query.TimeoutMS != DefaultDNSTimeoutMS {
		t.Fatalf("unexpected system DNS query normalization: %+v", query)
	}

	bulk, err := NormalizeDNSBulk(DNSBulkRequest{
		Names: StringList{"example.com"}, ResolverMode: "system", ServerPort: 0,
	})
	if err != nil {
		t.Fatalf("NormalizeDNSBulk system: %v", err)
	}
	if bulk.ResolverMode != ResolverModeSystem || bulk.Server != "" || bulk.ServerPort != 0 {
		t.Fatalf("unexpected system DNS bulk normalization: %+v", bulk)
	}

	expectFalse := false
	udp, err := NormalizeUDPProbe(UDPProbeRequest{
		Host: "127.0.0.1", Port: 53, PayloadHex: "68 69", ExpectResponse: &expectFalse,
	})
	if err != nil {
		t.Fatalf("NormalizeUDPProbe expect_response=false: %v", err)
	}
	if udp.ExpectResponse || udp.PayloadHex != "6869" {
		t.Fatalf("unexpected UDP fire-and-forget normalization: %+v", udp)
	}

	defaultUDP, err := NormalizeUDPProbe(UDPProbeRequest{Host: "127.0.0.1", Port: 53})
	if err != nil || !defaultUDP.ExpectResponse {
		t.Fatalf("UDP default expect_response = %v err=%v", defaultUDP.ExpectResponse, err)
	}
}

func TestNormalizeTCPAndICMPProbe(t *testing.T) {
	tcp, err := NormalizeTCPProbe(TCPProbeRequest{Host: " [::1] ", Port: 443})
	if err != nil {
		t.Fatalf("NormalizeTCPProbe defaults: %v", err)
	}
	if tcp.Host != "::1" || tcp.Port != 443 || tcp.TimeoutMS != DefaultTCPTimeoutMS ||
		tcp.MaxBytes != DefaultTCPMaxBytes || !tcp.ReadResponse {
		t.Fatalf("unexpected TCP defaults: %+v", tcp)
	}

	readFalse := false
	tcp, err = NormalizeTCPProbe(TCPProbeRequest{
		Host: "127.0.0.1", Port: 80, PayloadHex: "50 49 4e 47", ReadResponse: &readFalse,
		TimeoutMS: 1, MaxBytes: 1,
	})
	if err != nil {
		t.Fatalf("NormalizeTCPProbe explicit: %v", err)
	}
	if tcp.ReadResponse || tcp.PayloadHex != "50494e47" || tcp.TimeoutMS != MinTCPTimeoutMS ||
		tcp.MaxBytes != MinTCPMaxBytes {
		t.Fatalf("unexpected TCP normalization: %+v", tcp)
	}
	_, err = NormalizeTCPProbe(TCPProbeRequest{Host: "127.0.0.1", Port: 80, PayloadText: strings.Repeat("a", MaxTCPPayloadBytes+1)})
	assertCode(t, err, "invalid_payload")
	_, err = NormalizeTCPProbe(TCPProbeRequest{Host: "127.0.0.1"})
	assertCode(t, err, "invalid_port")

	icmp, err := NormalizeICMPProbe(ICMPProbeRequest{Host: " [10.0.0.1] ", TimeoutMS: 999999})
	if err != nil {
		t.Fatalf("NormalizeICMPProbe: %v", err)
	}
	if icmp.Host != "10.0.0.1" || icmp.TimeoutMS != MaxICMPTimeoutMS {
		t.Fatalf("unexpected ICMP normalization: %+v", icmp)
	}
	_, err = NormalizeICMPProbe(ICMPProbeRequest{})
	assertCode(t, err, "invalid_host")
}

func TestNormalizeUDPProbe(t *testing.T) {
	norm, err := NormalizeUDPProbe(UDPProbeRequest{Host: " [::1] ", Port: 5353})
	if err != nil {
		t.Fatalf("NormalizeUDPProbe defaults: %v", err)
	}
	if norm.Host != "::1" || norm.Port != 5353 || norm.TimeoutMS != DefaultUDPTimeoutMS ||
		norm.MaxBytes != DefaultUDPMaxBytes || len(norm.Payload) != 0 || norm.PayloadHex != "" {
		t.Fatalf("unexpected defaults: %+v", norm)
	}

	hexNorm, err := NormalizeUDPProbe(UDPProbeRequest{
		Host: "127.0.0.1", Port: 53, PayloadHex: " 50\t49\n4e\r\f\v47 ", TimeoutMS: 1, MaxBytes: 1,
	})
	if err != nil {
		t.Fatalf("NormalizeUDPProbe hex: %v", err)
	}
	if hexNorm.PayloadHex != "50494e47" || !bytes.Equal(hexNorm.Payload, []byte("PING")) ||
		hexNorm.TimeoutMS != MinUDPTimeoutMS || hexNorm.MaxBytes != MinUDPMaxBytes {
		t.Fatalf("unexpected hex norm: %+v", hexNorm)
	}
	textNorm, err := NormalizeUDPProbe(UDPProbeRequest{Host: "example.internal", Port: 53, PayloadText: "   ", TimeoutMS: 999999, MaxBytes: 999999})
	if err != nil {
		t.Fatalf("NormalizeUDPProbe text: %v", err)
	}
	if textNorm.PayloadHex != "202020" || textNorm.TimeoutMS != MaxUDPTimeoutMS || textNorm.MaxBytes != MaxUDPMaxBytes {
		t.Fatalf("unexpected text norm: %+v", textNorm)
	}
	whitespaceHexWithText, err := NormalizeUDPProbe(UDPProbeRequest{Host: "127.0.0.1", Port: 53, PayloadHex: " \t", PayloadText: "PING"})
	if err != nil || whitespaceHexWithText.PayloadHex != "50494e47" {
		t.Fatalf("whitespace-only hex with text = %+v err=%v", whitespaceHexWithText, err)
	}
	maxPayload, err := NormalizeUDPProbe(UDPProbeRequest{Host: "127.0.0.1", Port: 53, PayloadHex: strings.Repeat("ab", MaxUDPPayloadBytes)})
	if err != nil || len(maxPayload.Payload) != MaxUDPPayloadBytes {
		t.Fatalf("max payload = %d err=%v", len(maxPayload.Payload), err)
	}

	cases := []struct {
		name string
		req  UDPProbeRequest
		code string
	}{
		{name: "blank host", req: UDPProbeRequest{Host: " ", Port: 53}, code: "invalid_host"},
		{name: "host slash", req: UDPProbeRequest{Host: "a/b", Port: 53}, code: "invalid_host"},
		{name: "host space", req: UDPProbeRequest{Host: "a b", Port: 53}, code: "invalid_host"},
		{name: "host too long", req: UDPProbeRequest{Host: strings.Repeat("a", 254), Port: 53}, code: "invalid_host"},
		{name: "port zero", req: UDPProbeRequest{Host: "127.0.0.1", Port: 0}, code: "invalid_port"},
		{name: "port negative", req: UDPProbeRequest{Host: "127.0.0.1", Port: -1}, code: "invalid_port"},
		{name: "port high", req: UDPProbeRequest{Host: "127.0.0.1", Port: 65536}, code: "invalid_port"},
		{name: "odd hex", req: UDPProbeRequest{Host: "127.0.0.1", Port: 53, PayloadHex: "abc"}, code: "invalid_payload"},
		{name: "bad hex", req: UDPProbeRequest{Host: "127.0.0.1", Port: 53, PayloadHex: "zz"}, code: "invalid_payload"},
		{name: "hex and text", req: UDPProbeRequest{Host: "127.0.0.1", Port: 53, PayloadHex: "aa", PayloadText: "x"}, code: "invalid_payload"},
		{name: "hex too large", req: UDPProbeRequest{Host: "127.0.0.1", Port: 53, PayloadHex: strings.Repeat("ab", MaxUDPPayloadBytes+1)}, code: "invalid_payload"},
		{name: "text too large", req: UDPProbeRequest{Host: "127.0.0.1", Port: 53, PayloadText: strings.Repeat("a", MaxUDPPayloadBytes+1)}, code: "invalid_payload"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NormalizeUDPProbe(tc.req)
			assertCode(t, err, tc.code)
		})
	}
}

func TestNormalizeHostPortProbesAndParsePortArg(t *testing.T) {
	smb, err := NormalizeSMBProbe(HostPortRequest{Host: " fileserver "})
	if err != nil || smb.Port != DefaultSMBPort || smb.TimeoutMS != DefaultSMBTimeout || smb.Host != "fileserver" {
		t.Fatalf("SMB defaults = %+v err=%v", smb, err)
	}
	nb, err := NormalizeNetBIOSProbe(HostPortRequest{Host: "fileserver"})
	if err != nil || nb.Port != DefaultNetBIOSPort || nb.TimeoutMS != DefaultNetBIOSTimeout {
		t.Fatalf("NetBIOS defaults = %+v err=%v", nb, err)
	}
	oxid, err := NormalizeOXIDProbe(HostPortRequest{Host: "fileserver"})
	if err != nil || oxid.Port != DefaultOXIDPort || oxid.TimeoutMS != DefaultOXIDTimeout {
		t.Fatalf("OXID defaults = %+v err=%v", oxid, err)
	}
	ms17, err := NormalizeMS17Probe(HostPortRequest{Host: "[2001:db8::5]"})
	if err != nil || ms17.Port != DefaultMS17Port || ms17.TimeoutMS != DefaultMS17Timeout || ms17.Host != "2001:db8::5" {
		t.Fatalf("MS17 defaults = %+v err=%v", ms17, err)
	}
	clamped, err := NormalizeSMBProbe(HostPortRequest{Host: "fileserver", Port: 1445, TimeoutMS: 1})
	if err != nil || clamped.Port != 1445 || clamped.TimeoutMS != MinProbeTimeout {
		t.Fatalf("SMB clamp low = %+v err=%v", clamped, err)
	}
	high, err := NormalizeMS17Probe(HostPortRequest{Host: "fileserver", TimeoutMS: 999999})
	if err != nil || high.TimeoutMS != MaxProbeTimeout {
		t.Fatalf("MS17 clamp high = %+v err=%v", high, err)
	}
	_, err = NormalizeSMBProbe(HostPortRequest{})
	assertCode(t, err, "invalid_host")
	_, err = NormalizeSMBProbe(HostPortRequest{Host: "fileserver", Port: 65536})
	assertCode(t, err, "invalid_port")
	_, err = NormalizeOXIDProbe(HostPortRequest{Host: "bad host"})
	assertCode(t, err, "invalid_host")

	fallbackPort, err := ParsePortArg("   ", 445)
	if err != nil || fallbackPort != 445 {
		t.Fatalf("ParsePortArg fallback = %d err=%v", fallbackPort, err)
	}
	parsedPort, err := ParsePortArg(" 139 ", 445)
	if err != nil || parsedPort != 139 {
		t.Fatalf("ParsePortArg explicit = %d err=%v", parsedPort, err)
	}
	_, err = ParsePortArg("abc", 445)
	assertCode(t, err, "invalid_port")
	_, err = ParsePortArg("0", 445)
	assertCode(t, err, "invalid_port")
	_, err = ParsePortArg("65536", 445)
	assertCode(t, err, "invalid_port")
}

func scalarInt(t *testing.T, args map[string]any, key string) int {
	t.Helper()
	raw := strings.TrimSpace(ntlv.ScalarString(args[key]))
	value, err := strconv.Atoi(raw)
	if err != nil {
		t.Fatalf("arg %s=%q not integer: %v", key, raw, err)
	}
	return value
}

func TestClientAllActionsOverNNEP(t *testing.T) {
	type captured struct {
		action string
		args   map[string]any
	}
	captures := make(chan captured, 16)
	_, sess := sessiontest.NewServer(t, bytes.Repeat([]byte{0x58}, 32), func(_ context.Context, request map[string]any) map[string]any {
		if ntlv.ScalarString(request["plugin_id"]) != PluginID || ntlv.ScalarString(request["plugin_ver"]) != PluginVer {
			return map[string]any{"status": "error", "error_code": "unexpected_plugin"}
		}
		args, ok := request["args"].(map[string]any)
		if !ok {
			return map[string]any{"status": "error", "error_code": "invalid_args"}
		}
		action := ntlv.ScalarString(args["a"])
		captures <- captured{action: action, args: args}
		var result any
		switch action {
		case ActionDNSQuery:
			dnsResult := map[string]any{"query": "example.com", "record_type": "AAAA", "server": "127.0.0.1", "server_port": 5353, "status": "noerror", "rcode": 0, "rcode_name": "NOERROR", "duration_ms": 4, "answers": []map[string]any{{"name": "example.com", "type": "AAAA", "ttl": 60, "data": "2001:db8::1"}}}
			if ntlv.ScalarString(args["rm"]) == ResolverModeSystem {
				dnsResult["server"] = ""
				dnsResult["server_port"] = 0
				dnsResult["method"] = "system_resolver"
				dnsResult["addresses"] = []string{"2001:db8::1"}
				dnsResult["address_count"] = 1
			}
			result = dnsResult
		case ActionDNSBulk:
			result = map[string]any{"record_type": "TXT", "resolver_mode": ntlv.ScalarString(args["rm"]), "server": "8.8.8.8", "server_port": 53, "total": 2, "resolved": 1, "failed": 1, "duration_ms": 15, "results": []map[string]any{}}
		case ActionTCPProbe:
			result = map[string]any{
				"status": "connected", "reachable": true, "connected": true, "latency_ms": 2,
				"local_address": "127.0.0.1:40000", "sent_hex": "50494e47", "sent_bytes": 4,
				"response_hex": "504f4e47", "response_base64": "UE9ORw==", "response_text": "PONG",
				"response_bytes": 4, "response_truncated": false, "duration_ms": 5,
			}
		case ActionICMPProbe:
			result = map[string]any{
				"status": "reachable", "reachable": true, "method": "system_ping",
				"output": "Reply from 10.0.0.1", "output_truncated": false, "exit_code": 0,
				"latency_ms": 1, "duration_ms": 3,
			}
		case ActionUDPProbe:
			status := "responded"
			if ntlv.ScalarString(args["er"]) == "0" {
				status = "sent"
			}
			udpResult := map[string]any{"port": 53, "status": status, "sent_bytes": 4, "source": "udp"}
			if status == "responded" {
				udpResult["response_bytes"] = 2
				udpResult["response_hex"] = "0001"
			}
			result = udpResult
		case ActionSMBProbe:
			result = map[string]any{"status": "ok", "smb_version": "SMB 3.1.1", "dialect": "3.1.1", "signing_required": true}
		case ActionNetBIOS:
			result = map[string]any{"status": "ok", "netbios_name": "FILESVR", "workgroup": "LAB", "name_count": 2}
		case ActionOXIDProbe:
			result = map[string]any{"status": "ok", "endpoint": "135", "server_alive": true}
		case ActionMS17Probe:
			result = map[string]any{"status": "vulnerable", "vulnerable": true, "pipe_probe_sent": true}
		default:
			return map[string]any{"status": "error", "error_code": "unknown_action"}
		}
		raw, _ := json.Marshal(result)
		return map[string]any{
			"status": "ok", "runtime": "nodejs", "cache_mode": "vm_context", "duration_ms": int64(8),
			"data": map[string]any{"ok": "1", "result": string(raw), "b": "node", "ms": "11"},
		}
	})
	cli := NewClient(sess, []byte("recon-plugin"), "recon.js")
	ctx := context.Background()

	dnsQuery, err := cli.DNSQuery(ctx, DNSQueryRequest{Name: "example.com", RecordType: "aaaa", Server: "[127.0.0.1]", ServerPort: 5353, TimeoutMS: 400})
	if err != nil {
		t.Fatalf("DNSQuery: %v", err)
	}
	call := <-captures
	if call.action != ActionDNSQuery || ntlv.ScalarString(call.args["n"]) != "example.com" || ntlv.ScalarString(call.args["rt"]) != "AAAA" ||
		ntlv.ScalarString(call.args["rm"]) != ResolverModeDNS ||
		ntlv.ScalarString(call.args["s"]) != "127.0.0.1" || scalarInt(t, call.args, "sp") != 5353 || scalarInt(t, call.args, "t") != 400 {
		t.Fatalf("unexpected DNSQuery args: %#v", call.args)
	}
	if dnsQuery.Action != ActionDNSQuery || dnsQuery.Backend != "node" || len(dnsQuery.Answers) != 1 ||
		dnsQuery.ResolverMode != ResolverModeDNS || dnsQuery.Authorities == nil ||
		dnsQuery.Additionals == nil || dnsQuery.Answers[0].Data != "2001:db8::1" {
		t.Fatalf("unexpected DNSQuery result: %+v", dnsQuery)
	}

	systemQuery, err := cli.DNSQuery(ctx, DNSQueryRequest{Name: "example.com", ResolverMode: ResolverModeSystem, TimeoutMS: 250})
	if err != nil {
		t.Fatalf("system DNSQuery: %v", err)
	}
	call = <-captures
	if ntlv.ScalarString(call.args["rm"]) != ResolverModeSystem || ntlv.ScalarString(call.args["s"]) != "" ||
		scalarInt(t, call.args, "sp") != 0 {
		t.Fatalf("unexpected system DNSQuery args: %#v", call.args)
	}
	if systemQuery.ResolverMode != ResolverModeSystem || systemQuery.Method != "system_resolver" ||
		systemQuery.Server != "" || systemQuery.ServerPort != 0 || systemQuery.AddressCount != 1 ||
		len(systemQuery.Addresses) != 1 || systemQuery.Addresses[0] != "2001:db8::1" {
		t.Fatalf("unexpected system DNSQuery result: %+v", systemQuery)
	}

	dnsBulk, err := cli.DNSBulk(ctx, DNSBulkRequest{Names: StringList{"a.example, b.example"}, RecordType: "txt", Server: "8.8.8.8", TimeoutMS: 500, Concurrency: 2})
	if err != nil {
		t.Fatalf("DNSBulk: %v", err)
	}
	call = <-captures
	var sentNames []string
	if jsonErr := json.Unmarshal([]byte(ntlv.ScalarString(call.args["ns"])), &sentNames); jsonErr != nil || len(sentNames) != 2 || sentNames[1] != "b.example" {
		t.Fatalf("DNSBulk names arg = %q err=%v", ntlv.ScalarString(call.args["ns"]), jsonErr)
	}
	if ntlv.ScalarString(call.args["rt"]) != "TXT" || ntlv.ScalarString(call.args["rm"]) != ResolverModeDNS ||
		ntlv.ScalarString(call.args["s"]) != "8.8.8.8" ||
		scalarInt(t, call.args, "sp") != 53 || scalarInt(t, call.args, "c") != 2 {
		t.Fatalf("unexpected DNSBulk args: %#v", call.args)
	}
	if dnsBulk.Action != ActionDNSBulk || dnsBulk.Backend != "node" || dnsBulk.Results == nil {
		t.Fatalf("unexpected DNSBulk result: %+v", dnsBulk)
	}

	udp, err := cli.UDPProbe(ctx, UDPProbeRequest{Host: "127.0.0.1", Port: 53, PayloadHex: "50 49 4e 47", TimeoutMS: 300, MaxBytes: 2048})
	if err != nil {
		t.Fatalf("UDPProbe: %v", err)
	}
	call = <-captures
	if ntlv.ScalarString(call.args["h"]) != "127.0.0.1" || scalarInt(t, call.args, "p") != 53 ||
		ntlv.ScalarString(call.args["ph"]) != "50494e47" || ntlv.ScalarString(call.args["er"]) != "1" ||
		scalarInt(t, call.args, "t") != 300 || scalarInt(t, call.args, "m") != 2048 {
		t.Fatalf("unexpected UDPProbe args: %#v", call.args)
	}
	if udp.Action != ActionUDPProbe || udp.Backend != "node" || udp.Host != "127.0.0.1" || udp.Port != 53 ||
		udp.Status != "responded" || !udp.ExpectResponse || !udp.ResponseReceived {
		t.Fatalf("unexpected UDPProbe result: %+v", udp)
	}

	expectFalse := false
	fireAndForget, err := cli.UDPProbe(ctx, UDPProbeRequest{
		Host: "127.0.0.1", Port: 53, PayloadHex: "50494e47", ExpectResponse: &expectFalse,
	})
	if err != nil {
		t.Fatalf("fire-and-forget UDPProbe: %v", err)
	}
	call = <-captures
	if ntlv.ScalarString(call.args["er"]) != "0" {
		t.Fatalf("fire-and-forget UDPProbe args: %#v", call.args)
	}
	if fireAndForget.Status != "sent" || fireAndForget.ExpectResponse || fireAndForget.ResponseReceived ||
		fireAndForget.ResponseBytes != 0 {
		t.Fatalf("unexpected fire-and-forget UDPProbe result: %+v", fireAndForget)
	}

	tcp, err := cli.TCPProbe(ctx, TCPProbeRequest{
		Host: "example.com", Port: 8443, PayloadText: "PING", TimeoutMS: 500, MaxBytes: 1024,
	})
	if err != nil {
		t.Fatalf("TCPProbe: %v", err)
	}
	call = <-captures
	if call.action != ActionTCPProbe || ntlv.ScalarString(call.args["h"]) != "example.com" ||
		scalarInt(t, call.args, "p") != 8443 || ntlv.ScalarString(call.args["ph"]) != "50494e47" ||
		ntlv.ScalarString(call.args["rr"]) != "1" || scalarInt(t, call.args, "t") != 500 ||
		scalarInt(t, call.args, "m") != 1024 {
		t.Fatalf("unexpected TCPProbe args: %#v", call.args)
	}
	if tcp.Action != ActionTCPProbe || tcp.Backend != "node" || tcp.Host != "example.com" ||
		tcp.Port != 8443 || tcp.Status != "connected" || !tcp.Reachable || !tcp.Connected ||
		!tcp.ReadResponse || tcp.ResponseText != "PONG" || tcp.ResponseBytes != 4 {
		t.Fatalf("unexpected TCPProbe result: %+v", tcp)
	}

	icmp, err := cli.ICMPProbe(ctx, ICMPProbeRequest{Host: "10.0.0.1", TimeoutMS: 700})
	if err != nil {
		t.Fatalf("ICMPProbe: %v", err)
	}
	call = <-captures
	if call.action != ActionICMPProbe || ntlv.ScalarString(call.args["h"]) != "10.0.0.1" ||
		scalarInt(t, call.args, "t") != 700 {
		t.Fatalf("unexpected ICMPProbe args: %#v", call.args)
	}
	if icmp.Action != ActionICMPProbe || icmp.Backend != "node" || icmp.Host != "10.0.0.1" ||
		icmp.Status != "reachable" || !icmp.Reachable || icmp.Method != "system_ping" ||
		icmp.ExitCode == nil || *icmp.ExitCode != 0 {
		t.Fatalf("unexpected ICMPProbe result: %+v", icmp)
	}

	smb, err := cli.SMBProbe(ctx, HostPortRequest{Host: "fileserver", TimeoutMS: 900})
	if err != nil {
		t.Fatalf("SMBProbe: %v", err)
	}
	call = <-captures
	if call.action != ActionSMBProbe || ntlv.ScalarString(call.args["h"]) != "fileserver" ||
		scalarInt(t, call.args, "p") != DefaultSMBPort || scalarInt(t, call.args, "t") != 900 {
		t.Fatalf("unexpected SMBProbe args: %#v", call.args)
	}
	if smb.Action != ActionSMBProbe || smb.Backend != "node" || smb.Host != "fileserver" || smb.Port != DefaultSMBPort || smb.SMBVersion != "SMB 3.1.1" || !smb.SigningRequired {
		t.Fatalf("unexpected SMBProbe result: %+v", smb)
	}

	nbios, err := cli.NetBIOSProbe(ctx, HostPortRequest{Host: "fileserver", Port: 1137})
	if err != nil {
		t.Fatalf("NetBIOSProbe: %v", err)
	}
	call = <-captures
	if call.action != ActionNetBIOS || scalarInt(t, call.args, "p") != 1137 || scalarInt(t, call.args, "t") != DefaultNetBIOSTimeout {
		t.Fatalf("unexpected NetBIOS args: %#v", call.args)
	}
	if nbios.Action != ActionNetBIOS || nbios.Backend != "node" || nbios.Host != "fileserver" || nbios.Port != 1137 || nbios.NetBIOSName != "FILESVR" {
		t.Fatalf("unexpected NetBIOS result: %+v", nbios)
	}

	oxid, err := cli.OXIDProbe(ctx, HostPortRequest{Host: "fileserver", TimeoutMS: 1200})
	if err != nil {
		t.Fatalf("OXIDProbe: %v", err)
	}
	call = <-captures
	if call.action != ActionOXIDProbe || scalarInt(t, call.args, "p") != DefaultOXIDPort || scalarInt(t, call.args, "t") != 1200 {
		t.Fatalf("unexpected OXID args: %#v", call.args)
	}
	if oxid.Action != ActionOXIDProbe || oxid.Backend != "node" || oxid.Host != "fileserver" || oxid.Port != 135 || !oxid.ServerAlive {
		t.Fatalf("unexpected OXID result: %+v", oxid)
	}

	ms17, err := cli.MS17Probe(ctx, HostPortRequest{Host: "fileserver", TimeoutMS: 1500})
	if err != nil {
		t.Fatalf("MS17Probe: %v", err)
	}
	call = <-captures
	if call.action != ActionMS17Probe || scalarInt(t, call.args, "p") != DefaultMS17Port || scalarInt(t, call.args, "t") != 1500 {
		t.Fatalf("unexpected MS17 args: %#v", call.args)
	}
	if ms17.Action != ActionMS17Probe || ms17.Backend != "node" || ms17.Host != "fileserver" || ms17.Port != 445 || ms17.Vulnerable == nil || !*ms17.Vulnerable || !ms17.PipeProbeSent {
		t.Fatalf("unexpected MS17 result: %+v", ms17)
	}
}

func TestMS17ProbeResultNormalization(t *testing.T) {
	cases := []struct {
		name           string
		payload        map[string]any
		wantVuln       *bool
		wantNTStatus   *uint32
		wantNTHex      string
		wantNTName     string
		wantJSONOmit   []string
		wantJSONHasKey []string
	}{
		{
			name: "refused omits vulnerable and java/dotnet zero STATUS_SUCCESS",
			payload: map[string]any{
				"status":          "refused",
				"vulnerable":      false,
				"nt_status":       0,
				"nt_status_hex":   "0x00000000",
				"nt_status_name":  "STATUS_SUCCESS",
				"smb1_negotiated": false,
				"frames":          []any{},
				"error_code":      "connection_refused",
			},
			wantVuln:     nil,
			wantNTStatus: nil,
			wantJSONOmit: []string{"vulnerable", "nt_status", "nt_status_hex", "nt_status_name"},
		},
		{
			name: "timeout omits vulnerable and nt_status",
			payload: map[string]any{
				"status":     "timeout",
				"vulnerable": false,
				"nt_status":  0,
				"frames":     []any{},
				"error_code": "timeout",
			},
			wantVuln:     nil,
			wantNTStatus: nil,
			wantJSONOmit: []string{"vulnerable", "nt_status", "nt_status_hex", "nt_status_name"},
		},
		{
			name: "inconclusive omits vulnerable but keeps real SMB nt_status",
			payload: map[string]any{
				"status":          "inconclusive",
				"vulnerable":      false,
				"nt_status":       0xc000006d,
				"nt_status_hex":   "0xc000006d",
				"nt_status_name":  "STATUS_LOGON_FAILURE",
				"smb1_negotiated": true,
				"frames":          []map[string]any{{"step": "session_setup_authenticate", "status": 0xc000006d}},
			},
			wantVuln:       nil,
			wantNTStatus:   new(uint32(0xc000006d)),
			wantNTHex:      "0xc000006d",
			wantNTName:     "STATUS_LOGON_FAILURE",
			wantJSONOmit:   []string{"vulnerable"},
			wantJSONHasKey: []string{"nt_status", "nt_status_hex", "nt_status_name"},
		},
		{
			name: "vulnerable populates verdict and nt_status",
			payload: map[string]any{
				"status":          "vulnerable",
				"vulnerable":      true,
				"nt_status":       0xc0000205,
				"nt_status_hex":   "0xc0000205",
				"nt_status_name":  "STATUS_INSUFF_SERVER_RESOURCES",
				"smb1_negotiated": true,
				"pipe_probe_sent": true,
				"frames":          []map[string]any{{"step": "peek_named_pipe", "status": 0xc0000205}},
			},
			wantVuln:       new(true),
			wantNTStatus:   new(uint32(0xc0000205)),
			wantNTHex:      "0xc0000205",
			wantNTName:     "STATUS_INSUFF_SERVER_RESOURCES",
			wantJSONHasKey: []string{"vulnerable", "nt_status", "nt_status_hex", "nt_status_name"},
		},
		{
			name: "patched populates false verdict and access denied nt_status",
			payload: map[string]any{
				"status":          "patched",
				"vulnerable":      false,
				"access_denied":   true,
				"nt_status":       0xc0000022,
				"nt_status_hex":   "0xc0000022",
				"nt_status_name":  "STATUS_ACCESS_DENIED",
				"smb1_negotiated": true,
				"pipe_probe_sent": true,
				"frames":          []map[string]any{{"step": "peek_named_pipe", "status": 0xc0000022}},
			},
			wantVuln:       new(false),
			wantNTStatus:   new(uint32(0xc0000022)),
			wantNTHex:      "0xc0000022",
			wantNTName:     "STATUS_ACCESS_DENIED",
			wantJSONHasKey: []string{"vulnerable", "nt_status", "nt_status_hex", "nt_status_name"},
		},
		{
			name: "smb1_disabled populates false verdict",
			payload: map[string]any{
				"status":         "smb1_disabled",
				"vulnerable":     false,
				"nt_status":      0xc00000bb,
				"nt_status_hex":  "0xc00000bb",
				"nt_status_name": "STATUS_NOT_SUPPORTED",
				"frames":         []map[string]any{{"step": "negotiate", "status": 0xc00000bb}},
			},
			wantVuln:       new(false),
			wantNTStatus:   new(uint32(0xc00000bb)),
			wantNTHex:      "0xc00000bb",
			wantNTName:     "STATUS_NOT_SUPPORTED",
			wantJSONHasKey: []string{"vulnerable", "nt_status"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.payload)
			if err != nil {
				t.Fatalf("marshal payload: %v", err)
			}
			_, sess := sessiontest.NewServer(t, bytes.Repeat([]byte{0x5a}, 32), func(_ context.Context, _ map[string]any) map[string]any {
				return map[string]any{
					"status": "ok", "runtime": "java", "duration_ms": int64(3),
					"data": map[string]any{"ok": "1", "result": string(raw), "b": "java", "ms": "3"},
				}
			})
			cli := NewClient(sess, []byte("recon-plugin"), "ReconPlugin")
			got, err := cli.MS17Probe(context.Background(), HostPortRequest{Host: "10.0.0.5", Port: 445, TimeoutMS: 1000})
			if err != nil {
				t.Fatalf("MS17Probe: %v", err)
			}
			if (got.Vulnerable == nil) != (tc.wantVuln == nil) || (got.Vulnerable != nil && *got.Vulnerable != *tc.wantVuln) {
				t.Fatalf("Vulnerable = %v, want %v", got.Vulnerable, tc.wantVuln)
			}
			if (got.NTStatus == nil) != (tc.wantNTStatus == nil) || (got.NTStatus != nil && *got.NTStatus != *tc.wantNTStatus) {
				t.Fatalf("NTStatus = %v, want %v", got.NTStatus, tc.wantNTStatus)
			}
			if got.NTStatusHex != tc.wantNTHex || got.NTStatusName != tc.wantNTName {
				t.Fatalf("NTStatusHex/Name = (%q, %q), want (%q, %q)", got.NTStatusHex, got.NTStatusName, tc.wantNTHex, tc.wantNTName)
			}
			encoded, err := json.Marshal(got)
			if err != nil {
				t.Fatalf("marshal result: %v", err)
			}
			var decoded map[string]any
			if err := json.Unmarshal(encoded, &decoded); err != nil {
				t.Fatalf("unmarshal result: %v", err)
			}
			for _, key := range tc.wantJSONOmit {
				if _, exists := decoded[key]; exists {
					t.Fatalf("JSON unexpectedly contains %q: %s", key, string(encoded))
				}
			}
			for _, key := range tc.wantJSONHasKey {
				if _, exists := decoded[key]; !exists {
					t.Fatalf("JSON missing expected key %q: %s", key, string(encoded))
				}
			}
			if tc.wantNTStatus == nil && strings.Contains(string(encoded), "STATUS_SUCCESS") {
				t.Fatalf("JSON unexpectedly contains STATUS_SUCCESS: %s", string(encoded))
			}
		})
	}
}

func TestClientErrorMapping(t *testing.T) {
	cases := []struct {
		name     string
		response map[string]any
		wantCode string
	}{
		{
			name:     "endpoint exec error",
			response: map[string]any{"status": "error", "error_code": "plugin_timeout", "error_message": "timed out"},
			wantCode: "plugin_timeout",
		},
		{
			name: "plugin action error",
			response: map[string]any{
				"status": "ok", "runtime": "nodejs", "duration_ms": int64(1),
				"data": map[string]any{"ok": "0", "error_code": "invalid_payload", "error_message": "bad"},
			},
			wantCode: "invalid_payload",
		},
		{
			name: "plugin error default code per action",
			response: map[string]any{
				"status": "ok", "runtime": "nodejs", "duration_ms": int64(1),
				"data": map[string]any{"ok": "0", "error_message": "failed"},
			},
			wantCode: ActionSMBProbe + "_failed",
		},
		{
			name: "empty result",
			response: map[string]any{
				"status": "ok", "runtime": "nodejs", "duration_ms": int64(1),
				"data": map[string]any{"ok": "1", "result": ""},
			},
			wantCode: "decode_failed",
		},
		{
			name: "invalid json result",
			response: map[string]any{
				"status": "ok", "runtime": "nodejs", "duration_ms": int64(1),
				"data": map[string]any{"ok": "1", "result": "{not json"},
			},
			wantCode: "decode_failed",
		},
		{
			name: "json type mismatch result",
			response: map[string]any{
				"status": "ok", "runtime": "nodejs", "duration_ms": int64(1),
				"data": map[string]any{"ok": "1", "result": "[]"},
			},
			wantCode: "decode_failed",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, sess := sessiontest.NewServer(t, bytes.Repeat([]byte{0x59}, 32), func(_ context.Context, _ map[string]any) map[string]any {
				return tc.response
			})
			cli := NewClient(sess, []byte("recon-plugin"), "")
			_, err := cli.SMBProbe(context.Background(), HostPortRequest{Host: "fileserver"})
			assertCode(t, err, tc.wantCode)
		})
	}
}

func TestClientRejectsInvalidInputBeforeInvoke(t *testing.T) {
	var invocations atomic.Int32
	_, sess := sessiontest.NewServer(t, bytes.Repeat([]byte{0x5a}, 32), func(_ context.Context, _ map[string]any) map[string]any {
		invocations.Add(1)
		return map[string]any{"status": "error", "error_code": "unexpected_invoke"}
	})
	cli := NewClient(sess, []byte("recon-plugin"), "")
	ctx := context.Background()
	if _, err := cli.DNSQuery(ctx, DNSQueryRequest{Name: "bad/name"}); err == nil {
		t.Fatal("expected DNSQuery invalid name error")
	} else {
		assertCode(t, err, "invalid_name")
	}
	if _, err := cli.DNSBulk(ctx, DNSBulkRequest{}); err == nil {
		t.Fatal("expected DNSBulk empty names error")
	} else {
		assertCode(t, err, "invalid_names")
	}
	if _, err := cli.UDPProbe(ctx, UDPProbeRequest{Host: "127.0.0.1", Port: 53, PayloadHex: "abc"}); err == nil {
		t.Fatal("expected UDPProbe invalid payload error")
	} else {
		assertCode(t, err, "invalid_payload")
	}
	if _, err := cli.NetBIOSProbe(ctx, HostPortRequest{Host: "bad host"}); err == nil {
		t.Fatal("expected NetBIOS invalid host error")
	} else {
		assertCode(t, err, "invalid_host")
	}
	if got := invocations.Load(); got != 0 {
		t.Fatalf("invocations = %d, want 0", got)
	}
}
