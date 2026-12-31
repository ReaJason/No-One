package javaclass

import (
	"encoding/hex"
	"testing"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/ntlv"
)

func packConnectorRequest(t *testing.T, keys envelope.DerivedKeys, mode, flags uint8, payload map[string]any) []byte {
	t.Helper()
	plain, err := ntlv.EncodeMap(payload)
	if err != nil {
		t.Fatal(err)
	}
	now := uint32(time.Now().Unix())
	nonce, err := envelope.MakeStatelessNonce(now)
	if err != nil {
		t.Fatal(err)
	}
	traceID, err := envelope.NewTraceID()
	if err != nil {
		t.Fatal(err)
	}
	wire, err := envelope.PackFrame(keys, envelope.Header{
		Mode: mode, Flags: flags, CipherSuite: envelope.SuiteAES128CTRHMACSHA256, Nonce: nonce, TraceID: traceID,
		EndpointID: envelope.MakeEndpointID(keys.SiteBaseID, [envelope.WorkerSubIDSize]byte{}),
	}, plain)
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

func unpackConnectorResponse(t *testing.T, keys envelope.DerivedKeys, requestWire, responseWire []byte) map[string]any {
	t.Helper()
	requestHeader, _, err := envelope.UnpackFrame(keys, requestWire, envelope.UnpackOptions{
		ExpectResponse:     false,
		SkipTimestampCheck: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if requestHeader.IsResponse() {
		t.Fatal("test request unexpectedly has response direction")
	}
	responseHeader, plain, err := envelope.UnpackFrame(keys, responseWire, envelope.UnpackOptions{
		ExpectResponse: true,
		NowUnix:        uint32(time.Now().Unix()),
		ReplayCache:    envelope.NewReplayCache(),
	})
	if err != nil {
		t.Logf("response prefix: %s", hex.EncodeToString(responseWire[:min(len(responseWire), envelope.MinFrameSize)]))
		t.Fatal(err)
	}
	if responseHeader.Mode != requestHeader.Mode {
		t.Fatalf("response mode = %d, want %d", responseHeader.Mode, requestHeader.Mode)
	}
	if responseHeader.TraceID != requestHeader.TraceID {
		t.Fatalf("response trace ID = %x, want %x", responseHeader.TraceID, requestHeader.TraceID)
	}
	if (responseHeader.Flags&envelope.FlagGzip) != 0 && (responseHeader.Flags&envelope.FlagBootstrap) == 0 && len(plain) > 0 {
		plain, err = envelope.DecompressGzipLimited(plain, envelope.MaxFramePayloadBytes)
		if err != nil {
			t.Fatal(err)
		}
	}
	response, err := ntlv.DecodeMap(plain)
	if err != nil {
		t.Fatal(err)
	}
	return response
}
