package handshake

import (
	"reflect"
	"testing"
	"time"

	"noone/internal/comm/envelope"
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
		},
		Limits: Limits{
			MaxPayloadBytes:  262144,
			MaxCacheBytes:    2097152,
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
