package handshake

import (
	"reflect"
	"testing"
	"time"
)

func TestHandshakeEncodeDecodeAndIntersection(t *testing.T) {
	reqBytes, err := EncodeRequest()
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	ver, err := DecodeRequest(reqBytes)
	if err != nil || ver != 2 {
		t.Fatalf("DecodeRequest: ver=%d err=%v", ver, err)
	}

	orig := &EndpointCapabilities{
		Status:         "ok",
		BootInstanceID: "a4f91c028b77e310",
		Runtime: RuntimeInfo{
			Language:    "java",
			Version:     "1.5.0_22",
			Container:   "Apache Tomcat/6.0.53",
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
		},
		Limits: Limits{
			MaxPayloadBytes:  262144,
			MaxCacheBytes:    2097152,
			MaxCachedPlugins: 16,
		},
		CachedPlugins: []string{"fs.manager@2.0.0"},
		BuiltinAPIs:   []string{"sys.env_probe", "fs.stat_read", "log.tail"},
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

	// Block WebSocket for 10m -> falls back to GRPC then HTTPDuplex
	cd.Block(TransportWebSocket, now.Add(10*time.Minute))
	degraded := EffectiveStreamTransports(got.Capabilities, &cd, now.Add(time.Minute))
	wantDegraded := []TransportMode{TransportGRPC, TransportHTTPDuplex}
	if !reflect.DeepEqual(degraded, wantDegraded) {
		t.Fatalf("degraded transports = %v, want %v", degraded, wantDegraded)
	}

	// Non-resident (e.g. PHP-FPM) returns no stream transports
	stateless := got.Capabilities
	stateless.MemoryResident = false
	if list := EffectiveStreamTransports(stateless, &cd, now); len(list) != 0 {
		t.Fatalf("expected no stream transports for stateless endpoint, got %v", list)
	}
}
