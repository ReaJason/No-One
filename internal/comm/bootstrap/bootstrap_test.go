package bootstrap

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"noone/internal/assets"
	"noone/internal/comm/envelope"
	"noone/internal/comm/traffic"
)

func TestParseChallenge(t *testing.T) {
	plain := make([]byte, ChallengeSize)
	copy(plain, "NNBS\x01")
	plain[5] = RuntimePHP
	plain[6] = CapPersistEncryptedTemp | CapGzipAccepted
	binary.BigEndian.PutUint32(plain[8:12], 7)
	binary.BigEndian.PutUint32(plain[12:16], MaxRawBytes)
	copy(plain[16:], "boot-123")
	challenge, ok := ParseChallenge(plain)
	if !ok || challenge.RuntimeCode != RuntimePHP || challenge.RuntimeFlags != 7 || string(challenge.StubBootID[:]) != "boot-123" {
		t.Fatalf("ParseChallenge = %+v, %t", challenge, ok)
	}
	for _, malformed := range [][]byte{nil, plain[:23], append([]byte(nil), plain...)} {
		if len(malformed) == 24 {
			malformed[4] = 2
		}
		if _, valid := ParseChallenge(malformed); valid {
			t.Fatal("invalid challenge accepted")
		}
	}
}

func TestPrepareConnectorBundleForAllRuntimes(t *testing.T) {
	for _, runtimeCode := range []uint8{RuntimeJava, RuntimeDotNet, RuntimeNodeJS, RuntimePHP, RuntimeASP} {
		t.Run(string(rune('0'+runtimeCode)), func(t *testing.T) {
			bundle, err := PrepareConnectorBundle(runtimeCode, CapGzipAccepted)
			if err != nil {
				t.Fatal(err)
			}
			if sha256.Sum256(bundle.Raw) != bundle.RawSHA256 || len(bundle.Payload) == 0 || len(bundle.Payload) > MaxRawBytes {
				t.Fatal("invalid connector digest or payload")
			}
			if runtimeCode == RuntimeJava && len(bundle.Meta) == 0 {
				t.Fatal("Java connector class name missing")
			}
			if runtimeCode == RuntimePHP && (strings.HasPrefix(strings.TrimSpace(string(bundle.Raw)), "<?php") || strings.Contains(string(bundle.Raw), "@mux")) {
				t.Fatal("PHP bundle contains source wrapper or mux implementation")
			}
			if runtimeCode == RuntimeASP && (strings.Contains(string(bundle.Raw), "BEGIN HTTP ADAPTER") || strings.Contains(string(bundle.Raw), "@mux")) {
				t.Fatal("ASP bundle contains HTTP adapter or mux implementation")
			}
		})
	}
}

func TestComputeMaxChunkPayloadFitsNonBodyCarriers(t *testing.T) {
	for _, encoding := range []string{traffic.EncodingHex, traffic.EncodingBase64URL} {
		for _, carrierType := range []string{traffic.CarrierHeader, traffic.CarrierCookie, traffic.CarrierQuery} {
			profile := traffic.DefaultTrafficProfile()
			profile.Request.Method = http.MethodGet
			profile.Hash = ""
			profile.ID = ""
			profile.Request.Carrier = traffic.CarrierSpec{Type: carrierType, FieldName: "frame"}
			profile.Request.Encoding = encoding
			capacity := ComputeMaxChunkPayload(profile, MaxRawBytes, 65)
			wireLength := envelope.MinFrameSize + StageHeadSize + 65 + capacity
			codec := traffic.HTTPFrameCodec{Profile: profile}
			encoded, err := codec.EncodeRequest(make([]byte, wireLength), time.Now())
			if err != nil {
				t.Fatal(err)
			}
			var value string
			switch carrierType {
			case traffic.CarrierHeader:
				value = encoded.Headers["Frame"]
			case traffic.CarrierCookie:
				value = encoded.Cookies["frame"]
			case traffic.CarrierQuery:
				value = encoded.Query["frame"]
			}
			if len(value) > traffic.MaxNonBodyCarrierBytes {
				t.Fatalf("%s/%s encoded length = %d", carrierType, encoding, len(value))
			}
			if capacity <= 0 {
				t.Fatalf("%s/%s capacity = %d", carrierType, encoding, capacity)
			}
		}
	}
	profile := traffic.DefaultTrafficProfile()
	profile.Request.Method = http.MethodPost
	profile.Request.ContentType = "text/plain"
	profile.Request.Encoding = traffic.EncodingBase64
	profile.Request.Carrier = traffic.CarrierSpec{Type: traffic.CarrierTemplate, Template: "{{payload}}"}
	profile.Hash = ""
	capacity := ComputeMaxChunkPayload(profile, MaxRawBytes, 0)
	codec := traffic.HTTPFrameCodec{Profile: profile}
	encoded, err := codec.EncodeRequest(make([]byte, envelope.MinFrameSize+StageHeadSize+capacity), time.Now())
	if err != nil || len(encoded.Body) != (envelope.MinFrameSize+StageHeadSize+capacity+2)/3*4 {
		t.Fatalf("base64 body capacity validation failed: %d, %v", len(encoded.Body), err)
	}
	if capacity := ComputeMaxChunkPayload(traffic.DefaultTrafficProfile(), MaxRawBytes, 0); capacity != 196608 {
		t.Fatalf("body capacity = %d", capacity)
	}
}

func TestStageOrInlineMultiChunkAndRetry(t *testing.T) {
	psk := make([]byte, envelope.KeySize)
	siteBaseID, _ := envelope.DefaultSiteBaseID(psk)
	keys, _ := envelope.DeriveKeys(psk, siteBaseID)
	epID := envelope.MakeEndpointID(siteBaseID, [envelope.WorkerSubIDSize]byte{})
	traceID, _ := envelope.NewTraceID()
	originalNonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	originalHeader := envelope.Header{Mode: envelope.ModeHandshake, EndpointID: epID, Nonce: originalNonce, TraceID: traceID}
	originalPlain := []byte("business-request")
	challenge := Challenge{RuntimeCode: RuntimeNodeJS, StubCaps: CapPersistMemory | CapGzipAccepted, MaxChunkBytes: MaxRawBytes}
	profile := traffic.DefaultTrafficProfile()
	profile.Request.Method = http.MethodGet
	profile.Request.Carrier = traffic.CarrierSpec{Type: traffic.CarrierHeader, FieldName: "X-Frame"}
	profile.Request.Encoding = traffic.EncodingHex
	profile.Hash = ""
	received := 0
	staged := false
	exchange := func(ctx context.Context, wire []byte) ([]byte, error) {
		header, plain, err := envelope.UnpackFrame(keys, wire, envelope.UnpackOptions{ExpectResponse: false, NowUnix: uint32(time.Now().Unix())})
		if err != nil {
			return nil, err
		}
		if header.Flags&envelope.FlagBootstrap == 0 {
			if !staged || string(plain) != string(originalPlain) || header.Mode != originalHeader.Mode || header.TraceID != traceID {
				return nil, errors.New("business retry did not preserve original request")
			}
			return sealTestResponse(t, keys, epID, header, []byte("business-response")), nil
		}
		received++
		if len(plain) < StageHeadSize || string(plain[:5]) != "NNBS\x01" || plain[5] != OpStageChunk {
			return nil, errors.New("invalid stage frame")
		}
		index := binary.BigEndian.Uint16(plain[16:18])
		total := binary.BigEndian.Uint16(plain[18:20])
		if total < 2 {
			return nil, errors.New("payload was not split")
		}
		ack := []byte("NNBS\x01\x00\x00\x00")
		if index == total-1 {
			staged = true
			ack = []byte("NNBS\x01\x01\x00\x00")
		} else {
			binary.BigEndian.PutUint16(ack[6:8], index+1)
		}
		return sealTestResponse(t, keys, epID, header, ack), nil
	}
	response, err := StageOrInline(context.Background(), StageRequest{
		Exchange:       exchange,
		Keys:           keys,
		EndpointID:     epID,
		Profile:        profile,
		Challenge:      challenge,
		OriginalPlain:  originalPlain,
		OriginalHeader: originalHeader,
		Now:            time.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, plain, err := envelope.UnpackFrame(keys, response, envelope.UnpackOptions{ExpectResponse: true, NowUnix: uint32(time.Now().Unix())})
	if err != nil || string(plain) != "business-response" {
		t.Fatalf("response = %q, %v", plain, err)
	}
	bundle, _ := PrepareConnectorBundle(RuntimeNodeJS, CapGzipAccepted)
	expected := (len(bundle.Payload) + ComputeMaxChunkPayload(profile, MaxRawBytes, 0) - 1) / ComputeMaxChunkPayload(profile, MaxRawBytes, 0)
	if received != expected {
		t.Fatalf("stage frames = %d, want %d", received, expected)
	}
}

func TestStageOrInlinePreservesLargeBusinessPayload(t *testing.T) {
	psk := make([]byte, envelope.KeySize)
	siteBaseID, _ := envelope.DefaultSiteBaseID(psk)
	keys, _ := envelope.DeriveKeys(psk, siteBaseID)
	epID := envelope.MakeEndpointID(siteBaseID, [envelope.WorkerSubIDSize]byte{})
	traceID, _ := envelope.NewTraceID()
	nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	header := envelope.Header{Mode: envelope.ModeUnaryRPC, EndpointID: epID, Nonce: nonce, TraceID: traceID}
	originalPlain := make([]byte, 128*1024)
	for index := range originalPlain {
		originalPlain[index] = byte(index * 31)
	}
	exchanges := 0
	exchange := func(ctx context.Context, wire []byte) ([]byte, error) {
		exchanges++
		request, plain, err := envelope.UnpackFrame(keys, wire, envelope.UnpackOptions{ExpectResponse: false, NowUnix: uint32(time.Now().Unix())})
		if err != nil {
			return nil, err
		}
		if request.Flags != envelope.FlagBootstrap || len(plain) < 60 || plain[5] != OpStageInlineExec {
			return nil, errors.New("expected one inline bootstrap request")
		}
		connectorLength := int(binary.BigEndian.Uint32(plain[56:60]))
		if int(binary.BigEndian.Uint32(plain[20:24])) != connectorLength || len(plain) <= 60+connectorLength+envelope.MinFrameSize {
			return nil, errors.New("invalid inline connector or inner frame length")
		}
		inner := plain[60+connectorLength:]
		innerHeader, innerPlain, err := envelope.UnpackFrame(keys, inner, envelope.UnpackOptions{ExpectResponse: false, NowUnix: uint32(time.Now().Unix())})
		if err != nil || !bytes.Equal(innerPlain, originalPlain) {
			return nil, errors.New("inline request changed the business payload")
		}
		responseNonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		responseHeader := envelope.Header{Mode: innerHeader.Mode, Flags: envelope.FlagResponse, EndpointID: epID, Nonce: responseNonce, TraceID: innerHeader.TraceID}
		return envelope.PackFrame(keys, responseHeader, []byte("business-response"))
	}
	response, err := StageOrInline(context.Background(), StageRequest{
		Exchange:       exchange,
		Keys:           keys,
		EndpointID:     epID,
		Profile:        traffic.DefaultTrafficProfile(),
		Challenge:      Challenge{RuntimeCode: RuntimePHP, MaxChunkBytes: MaxRawBytes},
		OriginalPlain:  originalPlain,
		OriginalHeader: header,
		Now:            time.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, plain, err := envelope.UnpackFrame(keys, response, envelope.UnpackOptions{ExpectResponse: true, NowUnix: uint32(time.Now().Unix())})
	if err != nil || string(plain) != "business-response" || exchanges != 1 {
		t.Fatalf("inline response=%q exchanges=%d err=%v", plain, exchanges, err)
	}
}

func TestStageOrInlinePersistenceRequirementAndError(t *testing.T) {
	psk := make([]byte, envelope.KeySize)
	siteBaseID, _ := envelope.DefaultSiteBaseID(psk)
	keys, _ := envelope.DeriveKeys(psk, siteBaseID)
	epID := envelope.MakeEndpointID(siteBaseID, [envelope.WorkerSubIDSize]byte{})
	profile := traffic.DefaultTrafficProfile()
	profile.Request.Carrier.Type = traffic.CarrierHeader
	_, err := StageOrInline(context.Background(), StageRequest{
		Exchange: func(context.Context, []byte) ([]byte, error) {
			return nil, errors.New("unexpected exchange")
		},
		Keys:       keys,
		EndpointID: epID,
		Profile:    profile,
		Challenge:  Challenge{RuntimeCode: RuntimePHP, MaxChunkBytes: MaxRawBytes},
		Now:        time.Now,
	})
	if !errors.Is(err, ErrBootstrapPersistenceRequired) {
		t.Fatalf("error = %v", err)
	}
}

func sealTestResponse(t *testing.T, keys envelope.DerivedKeys, epID [envelope.EndpointIDSize]byte, request envelope.Header, plain []byte) []byte {
	t.Helper()
	nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	wire, err := envelope.PackFrame(keys, envelope.Header{Mode: request.Mode, Flags: FlagStageAck, EndpointID: epID, Nonce: nonce, TraceID: request.TraceID}, plain)
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

func TestEmbeddedConnectorArtifactsRemainAvailable(t *testing.T) {
	for _, runtimeName := range []string{"java", "dotnet", "nodejs", "php", "asp"} {
		artifact, err := assets.ConnectorArtifact(runtimeName)
		if err != nil || len(artifact) == 0 {
			t.Fatalf("ConnectorArtifact(%s) = %d, %v", runtimeName, len(artifact), err)
		}
	}
}

func TestStageRejectionAndConcurrentEarlyCompletion(t *testing.T) {
	err := stageRejection(append([]byte{'N', 'N', 'B', 'S', 1, 0xff}, []byte("digest_mismatch")...))
	if !errors.Is(err, ErrBootstrapRejected) || !strings.Contains(err.Error(), "digest_mismatch") {
		t.Fatalf("stageRejection = %v, want ErrBootstrapRejected with digest_mismatch", err)
	}
	if err := stageRejection([]byte{'N', 'N', 'B', 'S', 1, 0x00, 'x'}); !errors.Is(err, ErrInvalidStageAck) {
		t.Fatalf("invalid status error = %v, want ErrInvalidStageAck", err)
	}

	psk := make([]byte, envelope.KeySize)
	siteBaseID, _ := envelope.DefaultSiteBaseID(psk)
	keys, _ := envelope.DeriveKeys(psk, siteBaseID)
	epID := envelope.MakeEndpointID(siteBaseID, [envelope.WorkerSubIDSize]byte{1, 2, 3, 4})
	traceID, _ := envelope.NewTraceID()
	nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	header := envelope.Header{Mode: envelope.ModeUnaryRPC, EndpointID: epID, Nonce: nonce, TraceID: traceID}
	profile := traffic.DefaultTrafficProfile()
	profile.Request.Method = http.MethodGet
	profile.Request.Carrier = traffic.CarrierSpec{Type: traffic.CarrierHeader, FieldName: "X-Frame"}
	profile.Request.Encoding = traffic.EncodingHex
	profile.Hash = ""

	stageFrames := 0
	exchange := func(ctx context.Context, wire []byte) ([]byte, error) {
		reqHdr, plain, unpackErr := envelope.UnpackFrame(keys, wire, envelope.UnpackOptions{ExpectResponse: false, NowUnix: uint32(time.Now().Unix())})
		if unpackErr != nil {
			return nil, unpackErr
		}
		if reqHdr.Flags&envelope.FlagBootstrap != 0 {
			stageFrames++
			// Simulate peer request completing staging while this multi-chunk client sends chunk 0.
			return sealTestResponse(t, keys, reqHdr.EndpointID, reqHdr, []byte{'N', 'N', 'B', 'S', 1, 1, 0, 0}), nil
		}
		if string(plain) != "hello" || reqHdr.EndpointID != epID {
			return nil, errors.New("retried business frame lost payload or WorkerSubID")
		}
		return sealTestResponse(t, keys, reqHdr.EndpointID, reqHdr, []byte("world")), nil
	}
	resp, stageErr := StageOrInline(context.Background(), StageRequest{
		Exchange:       exchange,
		Keys:           keys,
		EndpointID:     epID,
		Profile:        profile,
		Challenge:      Challenge{RuntimeCode: RuntimeNodeJS, StubCaps: CapPersistMemory | CapGzipAccepted, MaxChunkBytes: MaxRawBytes},
		OriginalPlain:  []byte("hello"),
		OriginalHeader: header,
		Now:            time.Now,
	})
	if stageErr != nil {
		t.Fatalf("StageOrInline concurrent completion = %v", stageErr)
	}
	if stageFrames != 1 {
		t.Fatalf("stageFrames = %d, want 1 after early completion ACK", stageFrames)
	}
	_, respPlain, unpackErr := envelope.UnpackFrame(keys, resp, envelope.UnpackOptions{ExpectResponse: true, NowUnix: uint32(time.Now().Unix())})
	if unpackErr != nil || string(respPlain) != "world" {
		t.Fatalf("response = %q, %v", respPlain, unpackErr)
	}
}
