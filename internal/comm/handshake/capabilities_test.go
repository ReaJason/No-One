package handshake

import (
	"reflect"
	"testing"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/ntlv"
)

func TestHandshakeEncodeDecodeAndIntersection(t *testing.T) {
	reqBytes, err := EncodeRequest()
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	ver, err := DecodeRequest(reqBytes)
	if err != nil || ver != envelope.ProtocolVer {
		t.Fatalf("DecodeRequest: ver=%d err=%v", ver, err)
	}

	orig := &EndpointCapabilities{
		Status:         "ok",
		BootInstanceID: "a4f91c028b77e310",
		Runtime: RuntimeInfo{
			Language:    "java",
			Version:     "1.8.0_402",
			Container:   "Apache Tomcat/9.0",
			OS:          "linux",
			Arch:        "amd64",
			WorkDir:     "/usr/local/tomcat",
			PathSep:     "/",
			WorkerModel: "resident",
			Reactive:    false,
		},
		Capabilities: Capabilities{
			MemoryResident:   true,
			LocalCacheStore:  CacheCollectibleLoader,
			WebSocketUpgrade: true,
			HTTP2Trailers:    true,
			ChunkedStreaming: true,
			RuntimeTier:      RuntimeTierJava8,
			RuntimeFlags:     envelope.RuntimeFlagJDK8Plus,
			TunnelSupported:  true,
			CipherSuites:     []uint8{uint8(envelope.SuiteAES128GCM), uint8(envelope.SuiteAES128CTRHMACSHA256)},
			HostCtx:          true,
			BlobStage:        true,
			PluginPin:        true,
			HostID:           "host_a4f91c028b77e310",
		},
		Limits: Limits{
			MaxPayloadBytes:  262144,
			MaxCacheBytes:    4194304,
			MaxCachedPlugins: 16,
		},
		CachedPlugins: []string{"fs.manager@2.0.0"},
		BuiltinAPIs:   []string{"sys.env_probe"},
	}

	raw, err := EncodeResponse(orig)
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	got, err := DecodeResponse(raw)
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	if !reflect.DeepEqual(got, orig) {
		t.Fatalf("capabilities mismatch:\ngot:  %#v\nwant: %#v", got, orig)
	}
	for _, capName := range []string{"host_ctx", "blob_stage", "plugin_pin"} {
		if !got.HasCapability(capName) {
			t.Fatalf("HasCapability(%q) = false, want true", capName)
		}
	}
	legacy := got.Clone()
	legacy.Capabilities.HostCtx = false
	legacy.Capabilities.BlobStage = false
	legacy.Capabilities.PluginPin = false
	for _, capName := range []string{"host_ctx", "blob_stage", "plugin_pin"} {
		if legacy.HasCapability(capName) {
			t.Fatalf("legacy HasCapability(%q) = true, want false", capName)
		}
	}

	now := time.Unix(1800000000, 0)
	var cd LinkCooldowns
	all := EffectiveStreamTransports(got.Capabilities, &cd, now)
	wantAll := []TransportMode{TransportWebSocket, TransportGRPC, TransportHTTPDuplex}
	if !reflect.DeepEqual(all, wantAll) {
		t.Fatalf("EffectiveStreamTransports = %v, want %v", all, wantAll)
	}

	cd.Block(TransportWebSocket, now.Add(10*time.Minute))
	degraded := EffectiveStreamTransports(got.Capabilities, &cd, now.Add(time.Minute))
	wantDegraded := []TransportMode{TransportGRPC, TransportHTTPDuplex}
	if !reflect.DeepEqual(degraded, wantDegraded) {
		t.Fatalf("degraded transports = %v, want %v", degraded, wantDegraded)
	}

	stateless := got.Capabilities
	stateless.MemoryResident = false
	if list := EffectiveStreamTransports(stateless, &cd, now); len(list) != 0 {
		t.Fatalf("expected no stream transports for stateless endpoint, got %v", list)
	}
}

func TestSessionOpenEncodeDecodeAndNegotiation(t *testing.T) {
	var cSalt, sSalt [envelope.SessionSaltSize]byte
	for i := range cSalt {
		cSalt[i] = byte(i + 1)
		sSalt[i] = byte(0x80 + i)
	}
	reqBytes, err := EncodeSessionOpenRequest(SessionOpenRequest{
		Suites:     []envelope.CipherSuite{envelope.SuiteAES128GCM, envelope.SuiteAES128CTRHMACSHA256},
		ClientSalt: cSalt,
	})
	if err != nil {
		t.Fatalf("EncodeSessionOpenRequest: %v", err)
	}
	req, err := DecodeSessionOpenRequest(reqBytes)
	if err != nil {
		t.Fatalf("DecodeSessionOpenRequest: %v", err)
	}
	if req.ClientSalt != cSalt || len(req.Suites) != 2 || req.Suites[0] != envelope.SuiteAES128GCM {
		t.Fatalf("unexpected decoded request: %+v", req)
	}

	suite, ok := NegotiateCipherSuite(req.Suites, []envelope.CipherSuite{envelope.SuiteAES128CTRHMACSHA256})
	if !ok || suite != envelope.SuiteAES128CTRHMACSHA256 {
		t.Fatalf("NegotiateCipherSuite = %v, %t", suite, ok)
	}

	respBytes, err := EncodeSessionOpenResponse(SessionOpenResponse{Suite: suite, ServerSalt: sSalt})
	if err != nil {
		t.Fatalf("EncodeSessionOpenResponse: %v", err)
	}
	resp, err := DecodeSessionOpenResponse(respBytes)
	if err != nil || resp.Suite != suite || resp.ServerSalt != sSalt {
		t.Fatalf("DecodeSessionOpenResponse: %+v %v", resp, err)
	}
}

func TestDecodeResponseAcceptsConnectorCapabilityFormats(t *testing.T) {
	cases := []struct {
		name      string
		tier      any
		wantTier  uint8
		wantSuite []uint8
	}{
		{name: "java5", tier: "java5", wantTier: RuntimeTierJava5, wantSuite: []uint8{2}},
		{name: "java8", tier: "java8", wantTier: RuntimeTierJava8, wantSuite: []uint8{1}},
		{name: "java11", tier: "java11+", wantTier: RuntimeTierJava11Plus, wantSuite: []uint8{1, 2}},
		{name: "net8", tier: "net8", wantTier: RuntimeTierNet8, wantSuite: []uint8{1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			items := make([]any, len(tc.wantSuite))
			for i, suite := range tc.wantSuite {
				items[i] = int32(suite)
			}
			raw, err := ntlv.EncodeMap(map[string]any{
				"status": "ok",
				"capabilities": map[string]any{
					"memory_resident": true,
					"host_track":      "java_jsp",
					"runtime_tier":    tc.tier,
					"cipher_suites":   items,
				},
			})
			if err != nil {
				t.Fatalf("encode capabilities: %v", err)
			}
			caps, err := DecodeResponse(raw)
			if err != nil {
				t.Fatalf("DecodeResponse: %v", err)
			}
			if caps.Capabilities.RuntimeTier != tc.wantTier {
				t.Fatalf("RuntimeTier = %d, want %d", caps.Capabilities.RuntimeTier, tc.wantTier)
			}
			if !reflect.DeepEqual(caps.Capabilities.CipherSuites, tc.wantSuite) {
				t.Fatalf("CipherSuites = %v, want %v", caps.Capabilities.CipherSuites, tc.wantSuite)
			}
		})
	}
}
