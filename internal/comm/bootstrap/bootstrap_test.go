package bootstrap

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/traffic"
)

func TestParseChallenge(t *testing.T) {
	plain := make([]byte, ChallengeSize)
	copy(plain, BootstrapMagic)
	plain[5] = RuntimePHP
	plain[6] = CapPersistEncryptedTemp | CapGzipAccepted
	binary.BigEndian.PutUint32(plain[8:12], envelope.RuntimeFlagJDK8Plus)
	binary.BigEndian.PutUint32(plain[12:16], MaxRawBytes)
	copy(plain[16:], "boot-123")
	challenge, ok := ParseChallenge(plain)
	if !ok || challenge.RuntimeCode != RuntimePHP || challenge.RuntimeFlags != envelope.RuntimeFlagJDK8Plus || string(challenge.StubBootID[:]) != "boot-123" {
		t.Fatalf("ParseChallenge = %+v, %t", challenge, ok)
	}
	for _, malformed := range [][]byte{nil, plain[:23], append([]byte(nil), plain...)} {
		if len(malformed) == 24 {
			malformed[4] = 1 // NNBS\x01 must be rejected in NNEP/4.0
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
	originalHeader := envelope.Header{Mode: envelope.ModeHandshake, CipherSuite: envelope.SuiteAES128GCM, EndpointID: epID, Nonce: originalNonce, TraceID: traceID}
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
			if !staged || !bytes.Equal(plain, originalPlain) || header.Mode != originalHeader.Mode || header.TraceID != traceID {
				return nil, errors.New("business retry did not preserve original request")
			}
			return sealTestResponse(t, keys, epID, header, []byte("business-response")), nil
		}
		received++
		if len(plain) < StageHeadSize || string(plain[:5]) != BootstrapMagic || plain[5] != OpStageChunk {
			return nil, errors.New("invalid stage frame")
		}
		index := binary.BigEndian.Uint16(plain[16:18])
		total := binary.BigEndian.Uint16(plain[18:20])
		if total < 2 {
			return nil, errors.New("payload was not split")
		}
		ack := []byte("NNBS\x05\x00\x00\x00")
		if index == total-1 {
			staged = true
			ack = []byte("NNBS\x05\x01\x00\x00")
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
	header := envelope.Header{Mode: envelope.ModeUnaryRPC, CipherSuite: envelope.SuiteAES128CTRHMACSHA256, EndpointID: epID, Nonce: nonce, TraceID: traceID}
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
		responseHeader := envelope.Header{Mode: innerHeader.Mode, Flags: envelope.FlagResponse, CipherSuite: innerHeader.CipherSuite, EndpointID: epID, Nonce: responseNonce, TraceID: innerHeader.TraceID}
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
	wire, err := envelope.PackFrame(keys, envelope.Header{Mode: request.Mode, Flags: FlagStageAck, CipherSuite: request.CipherSuite, EndpointID: epID, Nonce: nonce, TraceID: request.TraceID}, plain)
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

func TestStageRejectionAndConcurrentEarlyCompletion(t *testing.T) {
	err := stageRejection(append([]byte{'N', 'N', 'B', 'S', 5, 0xff}, []byte("digest_mismatch")...))
	if !errors.Is(err, ErrBootstrapRejected) || !strings.Contains(err.Error(), "digest_mismatch") {
		t.Fatalf("stageRejection = %v, want ErrBootstrapRejected with digest_mismatch", err)
	}
	if err := stageRejection([]byte{'N', 'N', 'B', 'S', 5, 0x00, 'x'}); !errors.Is(err, ErrInvalidStageAck) {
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
			return sealTestResponse(t, keys, reqHdr.EndpointID, reqHdr, []byte{'N', 'N', 'B', 'S', 5, 1, 0, 0}), nil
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

func TestExchangeChunkedFrameRoundTrip(t *testing.T) {
	keys, epID := bootstrapTestIdentity(t)
	profile := bootstrapHeaderTestProfile(t)
	businessPlain := bytes.Repeat([]byte("chunked-request-"), 800)
	requestWire := packBootstrapTestFrame(t, keys, epID, envelope.ModeUnaryRPC, 0, businessPlain)
	if !NeedsChunkedFrame(profile, keys, requestWire) {
		t.Fatal("large request frame did not require chunked transfer")
	}

	mu := make(chan struct{}, 1)
	reassembled := make(map[uint16][]byte)
	var totalChunks int
	var receivedChunks int
	handler := func(_ context.Context, outerWire []byte) ([]byte, error) {
		mu <- struct{}{}
		defer func() { <-mu }()
		outerHdr, plain, err := envelope.UnpackFrame(keys, outerWire, envelope.UnpackOptions{
			ExpectResponse: false,
			NowUnix:        uint32(time.Now().Unix()),
		})
		if err != nil {
			return nil, err
		}
		if len(plain) < StageHeadSize || string(plain[:5]) != BootstrapMagic || plain[5] != OpChunkedFrame {
			return nil, errors.New("expected OpChunkedFrame")
		}
		index := binary.BigEndian.Uint16(plain[16:18])
		total := binary.BigEndian.Uint16(plain[18:20])
		if total < 2 || index >= total {
			return nil, errors.New("invalid chunk index")
		}
		totalChunks = int(total)
		receivedChunks++
		reassembled[index] = append([]byte(nil), plain[StageHeadSize:]...)
		if index+1 < total {
			ack := []byte{'N', 'N', 'B', 'S', 5, 0, 0, 0}
			binary.BigEndian.PutUint16(ack[6:8], index+1)
			return sealTestResponseFlags(t, keys, epID, outerHdr, FlagStageAck, ack), nil
		}
		var assembled []byte
		for chunkIndex := range total {
			assembled = append(assembled, reassembled[chunkIndex]...)
		}
		digest := sha256.Sum256(assembled)
		if !bytes.Equal(digest[:], plain[24:56]) {
			return nil, errors.New("reassembled frame digest mismatch")
		}
		innerHdr, innerPlain, err := envelope.UnpackFrame(keys, assembled, envelope.UnpackOptions{
			ExpectResponse: false,
			NowUnix:        uint32(time.Now().Unix()),
		})
		if err != nil || !bytes.Equal(innerPlain, businessPlain) {
			return nil, errors.New("reassembled request frame mismatch")
		}
		nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		responseWire, err := envelope.PackFrame(keys, envelope.Header{
			Mode:        innerHdr.Mode,
			Flags:       envelope.FlagResponse,
			CipherSuite: innerHdr.CipherSuite,
			EndpointID:  epID,
			Nonce:       nonce,
			TraceID:     innerHdr.TraceID,
		}, []byte("chunked-response"))
		return responseWire, err
	}
	_, exchange := newBootstrapProfileServer(t, profile, handler)

	response, err := ExchangeChunkedFrame(context.Background(), ChunkedFrameRequest{
		Exchange:   exchange,
		Keys:       keys,
		EndpointID: epID,
		Profile:    profile,
		Wire:       requestWire,
		Now:        time.Now,
	})
	if err != nil {
		t.Fatalf("ExchangeChunkedFrame: %v", err)
	}
	_, plain, err := envelope.UnpackFrame(keys, response, envelope.UnpackOptions{
		ExpectResponse: true,
		NowUnix:        uint32(time.Now().Unix()),
	})
	if err != nil || string(plain) != "chunked-response" {
		t.Fatalf("chunked response = %q err=%v", plain, err)
	}
	if receivedChunks != totalChunks || totalChunks < 2 {
		t.Fatalf("received %d chunks, want total %d >= 2", receivedChunks, totalChunks)
	}
}

func TestMaybePullChunkedResponseRoundTrip(t *testing.T) {
	keys, epID := bootstrapTestIdentity(t)
	profile := bootstrapHeaderTestProfile(t)
	requestHdr := bootstrapTestHeader(t, keys, epID)
	responsePlain := bytes.Repeat([]byte("pulled-response-"), 320)
	fullResponseWire := sealTestResponseFlags(t, keys, epID, requestHdr, envelope.FlagResponse, responsePlain)
	if len(fullResponseWire) <= MaxResponseSliceBytes*2 {
		t.Fatalf("response wire too small for multi-slice pull: %d", len(fullResponseWire))
	}
	respID := [8]byte{9, 8, 7, 6, 5, 4, 3, 2}
	firstSlice := fullResponseWire[:MaxResponseSliceBytes]
	initialPlain := make([]byte, PullResponseHeadSize+len(firstSlice))
	copy(initialPlain[:5], BootstrapMagic)
	initialPlain[5] = OpPullResponse
	copy(initialPlain[6:14], respID[:])
	binary.BigEndian.PutUint32(initialPlain[14:18], uint32(len(fullResponseWire)))
	binary.BigEndian.PutUint32(initialPlain[18:22], 0)
	copy(initialPlain[22:], firstSlice)
	initialWire := sealTestResponseFlags(t, keys, epID, requestHdr, FlagStageAck, initialPlain)

	var pullCalls int
	handler := func(_ context.Context, wire []byte) ([]byte, error) {
		outerHdr, plain, err := envelope.UnpackFrame(keys, wire, envelope.UnpackOptions{
			ExpectResponse: false,
			NowUnix:        uint32(time.Now().Unix()),
		})
		if err != nil {
			return nil, err
		}
		if len(plain) != PullRequestSize || string(plain[:5]) != BootstrapMagic || plain[5] != OpPullResponse {
			return nil, errors.New("invalid pull request")
		}
		if !bytes.Equal(plain[6:14], respID[:]) {
			return nil, errors.New("pull response id mismatch")
		}
		offset := int(binary.BigEndian.Uint32(plain[14:18]))
		if offset <= 0 || offset >= len(fullResponseWire) {
			return nil, errors.New("pull offset outside response")
		}
		end := min(offset+MaxResponseSliceBytes, len(fullResponseWire))
		slice := fullResponseWire[offset:end]
		respPlain := make([]byte, PullResponseHeadSize+len(slice))
		copy(respPlain[:5], BootstrapMagic)
		respPlain[5] = OpPullResponse
		copy(respPlain[6:14], respID[:])
		binary.BigEndian.PutUint32(respPlain[14:18], uint32(len(fullResponseWire)))
		binary.BigEndian.PutUint32(respPlain[18:22], uint32(offset))
		copy(respPlain[22:], slice)
		pullCalls++
		return sealTestResponseFlags(t, keys, epID, outerHdr, FlagStageAck, respPlain), nil
	}
	_, exchange := newBootstrapProfileServer(t, profile, handler)

	response, err := MaybePullChunkedResponse(context.Background(), keys, requestHdr, initialWire, exchange, time.Now)
	if err != nil {
		t.Fatalf("MaybePullChunkedResponse: %v", err)
	}
	if !bytes.Equal(response, fullResponseWire) {
		t.Fatalf("pulled response mismatch: got %d bytes, want %d", len(response), len(fullResponseWire))
	}
	_, plain, err := envelope.UnpackFrame(keys, response, envelope.UnpackOptions{
		ExpectResponse: true,
		NowUnix:        uint32(time.Now().Unix()),
	})
	if err != nil || !bytes.Equal(plain, responsePlain) {
		t.Fatalf("pulled response plain mismatch: len=%d err=%v", len(plain), err)
	}
	expectedPulls := (len(fullResponseWire) - MaxResponseSliceBytes + MaxResponseSliceBytes - 1) / MaxResponseSliceBytes
	if pullCalls != expectedPulls {
		t.Fatalf("pull calls = %d, want %d", pullCalls, expectedPulls)
	}
}

func TestStageOrInlineMultiNodeSiblingRecoveryAndBounds(t *testing.T) {
	keys, epID := bootstrapTestIdentity(t)
	profile := traffic.DefaultTrafficProfile()
	businessPlain := []byte("multi-node-business")
	requestHdr := bootstrapTestHeader(t, keys, epID)

	t.Run("sibling_stub_continues_initialization", func(t *testing.T) {
		var stageRounds int
		var businessRounds int
		boot0 := [8]byte{0, 0, 0, 0, 0, 0, 0, 1}
		boot1 := [8]byte{0, 0, 0, 0, 0, 0, 0, 2}
		handler := func(_ context.Context, wire []byte) ([]byte, error) {
			hdr, plain, err := envelope.UnpackFrame(keys, wire, envelope.UnpackOptions{
				ExpectResponse: false,
				NowUnix:        uint32(time.Now().Unix()),
			})
			if err != nil {
				return nil, err
			}
			if hdr.Flags&envelope.FlagBootstrap != 0 {
				if len(plain) < StageHeadSize || string(plain[:5]) != BootstrapMagic || plain[5] != OpStageChunk {
					return nil, errors.New("expected stage chunk")
				}
				stageRounds++
				return sealTestResponseFlags(t, keys, epID, hdr, FlagStageAck, []byte{'N', 'N', 'B', 'S', 5, 1, 0, 0}), nil
			}
			if !bytes.Equal(plain, businessPlain) {
				return nil, errors.New("business retry payload changed")
			}
			businessRounds++
			if businessRounds == 1 {
				return sealTestResponseFlags(t, keys, epID, hdr, FlagChallenge, bootstrapChallengePlain(RuntimeNodeJS, boot1)), nil
			}
			return sealTestResponseFlags(t, keys, epID, hdr, envelope.FlagResponse, []byte("multi-node-ok")), nil
		}
		_, exchange := newBootstrapProfileServer(t, profile, handler)
		response, err := StageOrInline(context.Background(), StageRequest{
			Exchange:       exchange,
			Keys:           keys,
			EndpointID:     epID,
			Profile:        profile,
			Challenge:      bootstrapTestChallenge(RuntimeNodeJS, boot0),
			OriginalPlain:  businessPlain,
			OriginalHeader: requestHdr,
			Now:            time.Now,
		})
		if err != nil {
			t.Fatalf("StageOrInline: %v", err)
		}
		_, plain, err := envelope.UnpackFrame(keys, response, envelope.UnpackOptions{
			ExpectResponse: true,
			NowUnix:        uint32(time.Now().Unix()),
		})
		if err != nil || string(plain) != "multi-node-ok" {
			t.Fatalf("response = %q err=%v", plain, err)
		}
		if stageRounds < 2 || stageRounds > 1+maxClusterChunkRetries || businessRounds != 2 {
			t.Fatalf("stage rounds=%d business rounds=%d, want 2..%d/2", stageRounds, businessRounds, 1+maxClusterChunkRetries)
		}
	})

	t.Run("chunk_retry_after_sibling_error", func(t *testing.T) {
		headerProfile := bootstrapHeaderTestProfile(t)
		var chunkRetryCount int
		rejectedOnce := false
		handler := func(_ context.Context, wire []byte) ([]byte, error) {
			hdr, plain, err := envelope.UnpackFrame(keys, wire, envelope.UnpackOptions{
				ExpectResponse: false,
				NowUnix:        uint32(time.Now().Unix()),
			})
			if err != nil {
				return nil, err
			}
			if hdr.Flags&envelope.FlagBootstrap != 0 {
				if len(plain) < StageHeadSize || string(plain[:5]) != BootstrapMagic || plain[5] != OpStageChunk {
					return nil, errors.New("expected stage chunk")
				}
				index := binary.BigEndian.Uint16(plain[16:18])
				total := binary.BigEndian.Uint16(plain[18:20])
				if index == 1 && !rejectedOnce {
					rejectedOnce = true
					chunkRetryCount++
					return sealTestResponseFlags(t, keys, epID, hdr, envelope.FlagResponse|envelope.FlagBootstrap|envelope.FlagError, []byte("NNBS\x05\xffchunk_invalid")), nil
				}
				if index == 1 {
					chunkRetryCount++
				}
				ack := []byte{'N', 'N', 'B', 'S', 5, 1, 0, 0}
				if index+1 < total {
					ack = []byte{'N', 'N', 'B', 'S', 5, 0, 0, 0}
					binary.BigEndian.PutUint16(ack[6:8], index+1)
				}
				return sealTestResponseFlags(t, keys, epID, hdr, FlagStageAck, ack), nil
			}
			return sealTestResponseFlags(t, keys, epID, hdr, envelope.FlagResponse, []byte("chunk-retry-ok")), nil
		}
		_, exchange := newBootstrapProfileServer(t, headerProfile, handler)
		response, err := StageOrInline(context.Background(), StageRequest{
			Exchange:       exchange,
			Keys:           keys,
			EndpointID:     epID,
			Profile:        headerProfile,
			Challenge:      bootstrapTestChallenge(RuntimeNodeJS, [8]byte{1}),
			OriginalPlain:  businessPlain,
			OriginalHeader: requestHdr,
			Now:            time.Now,
		})
		if err != nil {
			t.Fatalf("StageOrInline chunk retry: %v", err)
		}
		if chunkRetryCount < 2 {
			t.Fatalf("chunk index 1 was not retried: %d", chunkRetryCount)
		}
		_, plain, err := envelope.UnpackFrame(keys, response, envelope.UnpackOptions{
			ExpectResponse: true,
			NowUnix:        uint32(time.Now().Unix()),
		})
		if err != nil || string(plain) != "chunk-retry-ok" {
			t.Fatalf("response = %q err=%v", plain, err)
		}
	})

	t.Run("completed_sibling_ack_does_not_skip_target_node", func(t *testing.T) {
		headerProfile := bootstrapHeaderTestProfile(t)
		var stageCalls int
		var businessCalls int
		handler := func(_ context.Context, wire []byte) ([]byte, error) {
			hdr, plain, err := envelope.UnpackFrame(keys, wire, envelope.UnpackOptions{
				ExpectResponse: false,
				NowUnix:        uint32(time.Now().Unix()),
			})
			if err != nil {
				return nil, err
			}
			if hdr.Flags&envelope.FlagBootstrap != 0 {
				stageCalls++
				if binary.BigEndian.Uint16(plain[16:18]) == 0 && stageCalls == 1 {
					return sealTestResponseFlags(t, keys, epID, hdr, FlagStageAck, []byte{'N', 'N', 'B', 'S', 5, 1, 0, 0}), nil
				}
				index := binary.BigEndian.Uint16(plain[16:18])
				total := binary.BigEndian.Uint16(plain[18:20])
				ack := []byte{'N', 'N', 'B', 'S', 5, 1, 0, 0}
				if index+1 < total {
					ack = []byte{'N', 'N', 'B', 'S', 5, 0, 0, 0}
					binary.BigEndian.PutUint16(ack[6:8], index+1)
				}
				return sealTestResponseFlags(t, keys, epID, hdr, FlagStageAck, ack), nil
			}
			businessCalls++
			if businessCalls == 1 {
				return sealTestResponseFlags(t, keys, epID, hdr, FlagChallenge, bootstrapChallengePlain(RuntimeNodeJS, [8]byte{1})), nil
			}
			return sealTestResponseFlags(t, keys, epID, hdr, envelope.FlagResponse, []byte("target-node-staged")), nil
		}
		_, exchange := newBootstrapProfileServer(t, headerProfile, handler)
		response, err := StageOrInline(context.Background(), StageRequest{
			Exchange:       exchange,
			Keys:           keys,
			EndpointID:     epID,
			Profile:        headerProfile,
			Challenge:      bootstrapTestChallenge(RuntimeNodeJS, [8]byte{1}),
			OriginalPlain:  businessPlain,
			OriginalHeader: requestHdr,
			Now:            time.Now,
		})
		if err != nil {
			t.Fatalf("StageOrInline: %v", err)
		}
		_, plain, err := envelope.UnpackFrame(keys, response, envelope.UnpackOptions{
			ExpectResponse: true,
			NowUnix:        uint32(time.Now().Unix()),
		})
		if err != nil || string(plain) != "target-node-staged" {
			t.Fatalf("response = %q err=%v", plain, err)
		}
		if stageCalls < 2 {
			t.Fatalf("stage calls = %d, want retry after completed sibling ACK", stageCalls)
		}
	})

	t.Run("repeated_stub_boot_rejected", func(t *testing.T) {
		boot1 := [8]byte{0, 0, 0, 0, 0, 0, 0, 2}
		handler := func(_ context.Context, wire []byte) ([]byte, error) {
			hdr, _, err := envelope.UnpackFrame(keys, wire, envelope.UnpackOptions{
				ExpectResponse: false,
				NowUnix:        uint32(time.Now().Unix()),
			})
			if err != nil {
				return nil, err
			}
			if hdr.Flags&envelope.FlagBootstrap != 0 {
				return sealTestResponseFlags(t, keys, epID, hdr, FlagStageAck, []byte{'N', 'N', 'B', 'S', 5, 1, 0, 0}), nil
			}
			return sealTestResponseFlags(t, keys, epID, hdr, FlagChallenge, bootstrapChallengePlain(RuntimeNodeJS, boot1)), nil
		}
		_, exchange := newBootstrapProfileServer(t, profile, handler)
		_, err := StageOrInline(context.Background(), StageRequest{
			Exchange:       exchange,
			Keys:           keys,
			EndpointID:     epID,
			Profile:        profile,
			Challenge:      bootstrapTestChallenge(RuntimeNodeJS, [8]byte{1}),
			OriginalPlain:  businessPlain,
			OriginalHeader: requestHdr,
			Now:            time.Now,
		})
		if !errors.Is(err, ErrBootstrapRetryRejected) {
			t.Fatalf("error = %v, want ErrBootstrapRetryRejected", err)
		}
	})

	t.Run("distinct_sibling_bound", func(t *testing.T) {
		var rounds int
		handler := func(_ context.Context, wire []byte) ([]byte, error) {
			hdr, _, err := envelope.UnpackFrame(keys, wire, envelope.UnpackOptions{
				ExpectResponse: false,
				NowUnix:        uint32(time.Now().Unix()),
			})
			if err != nil {
				return nil, err
			}
			if hdr.Flags&envelope.FlagBootstrap != 0 {
				return sealTestResponseFlags(t, keys, epID, hdr, FlagStageAck, []byte{'N', 'N', 'B', 'S', 5, 1, 0, 0}), nil
			}
			rounds++
			boot := [8]byte{byte(rounds + 10)}
			return sealTestResponseFlags(t, keys, epID, hdr, FlagChallenge, bootstrapChallengePlain(RuntimeNodeJS, boot)), nil
		}
		_, exchange := newBootstrapProfileServer(t, profile, handler)
		_, err := StageOrInline(context.Background(), StageRequest{
			Exchange:       exchange,
			Keys:           keys,
			EndpointID:     epID,
			Profile:        profile,
			Challenge:      bootstrapTestChallenge(RuntimeNodeJS, [8]byte{1}),
			OriginalPlain:  businessPlain,
			OriginalHeader: requestHdr,
			Now:            time.Now,
		})
		if !errors.Is(err, ErrBootstrapRetryRejected) {
			t.Fatalf("error = %v, want ErrBootstrapRetryRejected", err)
		}
		if rounds != maxClusterBootstrapNodes {
			t.Fatalf("bootstrap rounds = %d, want %d", rounds, maxClusterBootstrapNodes)
		}
	})
}

func bootstrapTestIdentity(t *testing.T) (envelope.DerivedKeys, [envelope.EndpointIDSize]byte) {
	t.Helper()
	psk := bytes.Repeat([]byte{0x5a}, envelope.KeySize)
	baseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := envelope.DeriveKeys(psk, baseID)
	if err != nil {
		t.Fatal(err)
	}
	return keys, envelope.MakeEndpointID(baseID, [envelope.WorkerSubIDSize]byte{0, 0, 0, 7})
}

func bootstrapTestHeader(t *testing.T, keys envelope.DerivedKeys, epID [envelope.EndpointIDSize]byte) envelope.Header {
	t.Helper()
	traceID, _ := envelope.NewTraceID()
	nonce, _ := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	return envelope.Header{
		Mode:        envelope.ModeUnaryRPC,
		CipherSuite: envelope.SuiteAES128GCM,
		EndpointID:  epID,
		Nonce:       nonce,
		TraceID:     traceID,
	}
}

func bootstrapTestChallenge(runtimeCode uint8, bootID [8]byte) Challenge {
	return Challenge{
		RuntimeCode:   runtimeCode,
		StubCaps:      CapPersistMemory | CapGzipAccepted,
		MaxChunkBytes: MaxRawBytes,
		StubBootID:    bootID,
	}
}

func bootstrapChallengePlain(runtimeCode uint8, bootID [8]byte) []byte {
	plain := make([]byte, ChallengeSize)
	copy(plain[:5], BootstrapMagic)
	plain[5] = runtimeCode
	plain[6] = CapPersistMemory | CapGzipAccepted
	binary.BigEndian.PutUint32(plain[12:16], MaxRawBytes)
	copy(plain[16:24], bootID[:])
	return plain
}

func packBootstrapTestFrame(t *testing.T, keys envelope.DerivedKeys, epID [envelope.EndpointIDSize]byte, mode, flags uint8, plain []byte) []byte {
	t.Helper()
	hdr := bootstrapTestHeader(t, keys, epID)
	hdr.Mode = mode
	hdr.Flags = flags
	wire, err := envelope.PackFrame(keys, hdr, plain)
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

func sealTestResponseFlags(t *testing.T, keys envelope.DerivedKeys, epID [envelope.EndpointIDSize]byte, request envelope.Header, flags uint8, plain []byte) []byte {
	t.Helper()
	nonce, err := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
	if err != nil {
		t.Fatal(err)
	}
	wire, err := envelope.PackFrame(keys, envelope.Header{
		Mode:        request.Mode,
		Flags:       flags,
		CipherSuite: request.CipherSuite,
		EndpointID:  epID,
		Nonce:       nonce,
		TraceID:     request.TraceID,
	}, plain)
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

func bootstrapHeaderTestProfile(t *testing.T) traffic.TrafficProfile {
	t.Helper()
	profile := traffic.DefaultTrafficProfile()
	profile.Request.Method = http.MethodGet
	profile.Request.ContentType = ""
	profile.Request.Carrier = traffic.CarrierSpec{Type: traffic.CarrierHeader, FieldName: "X-NNEP-Frame"}
	profile.Request.Encoding = traffic.EncodingBase64URL
	profile.Response.StatusCode = http.StatusOK
	profile.Response.ContentType = "text/plain; charset=utf-8"
	profile.Response.Carrier = traffic.CarrierSpec{Type: traffic.CarrierHeader, FieldName: "X-NNEP-Reply"}
	profile.Response.Encoding = traffic.EncodingBase64URL
	profile.Hash = ""
	if err := profile.Validate(); err != nil {
		t.Fatal(err)
	}
	return profile
}

func newBootstrapProfileServer(t *testing.T, profile traffic.TrafficProfile, handler func(context.Context, []byte) ([]byte, error)) (*httptest.Server, ExchangeFunc) {
	t.Helper()
	profile = profile.Normalized()
	codec := traffic.HTTPFrameCodec{Profile: profile}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != profile.Request.Method {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var wire []byte
		var err error
		switch profile.Request.Carrier.Type {
		case traffic.CarrierRawBody:
			wire, err = io.ReadAll(io.LimitReader(r.Body, int64(profile.MaxEncodedRequestBytes())+1))
		case traffic.CarrierHeader:
			value := r.Header.Get(profile.Request.Carrier.FieldName)
			wire, err = traffic.DecodePayload([]byte(value), profile.Request.Encoding)
		default:
			err = errors.New("unsupported test request carrier")
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		reply, err := handler(r.Context(), wire)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", profile.Response.ContentType)
		switch profile.Response.Carrier.Type {
		case traffic.CarrierRawBody:
			w.WriteHeader(profile.Response.StatusCode)
			_, _ = w.Write(reply)
		case traffic.CarrierHeader:
			encoded, encodeErr := traffic.EncodePayload(reply, profile.Response.Encoding)
			if encodeErr != nil {
				http.Error(w, encodeErr.Error(), http.StatusInternalServerError)
				return
			}
			w.Header().Set(profile.Response.Carrier.FieldName, string(encoded))
			w.WriteHeader(profile.Response.StatusCode)
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	t.Cleanup(srv.Close)
	client := &http.Client{Timeout: 5 * time.Second}
	exchange := func(ctx context.Context, wire []byte) ([]byte, error) {
		encoded, err := codec.EncodeRequest(wire, time.Now())
		if err != nil {
			return nil, err
		}
		target := srv.URL
		if len(encoded.Query) > 0 {
			values := url.Values{}
			for key, value := range encoded.Query {
				values.Set(key, value)
			}
			target += "?" + values.Encode()
		}
		var body io.Reader
		if len(encoded.Body) > 0 {
			body = bytes.NewReader(encoded.Body)
		}
		req, err := http.NewRequestWithContext(ctx, encoded.Method, target, body)
		if err != nil {
			return nil, err
		}
		if encoded.ContentType != "" {
			req.Header.Set("Content-Type", encoded.ContentType)
		}
		for key, value := range encoded.Headers {
			req.Header.Set(key, value)
		}
		for key, value := range encoded.Cookies {
			req.AddCookie(&http.Cookie{Name: key, Value: value})
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		respBody, err := io.ReadAll(resp.Body)
		if err != nil {
			return nil, err
		}
		return codec.DecodeResponse(traffic.FrameResponse{
			StatusCode: resp.StatusCode,
			Headers:    resp.Header,
			Body:       respBody,
			Cookies:    resp.Cookies(),
		})
	}
	return srv, exchange
}

func TestChunkDelayHonorsBoundsSkipsFinalChunkAndCancelsOnContext(t *testing.T) {
	t.Run("sample_bounds", func(t *testing.T) {
		profile := traffic.DefaultTrafficProfile()
		profile.Request.ChunkDelayMinMS = 15
		profile.Request.ChunkDelayMaxMS = 35
		seen := make(map[time.Duration]bool)
		for range 64 {
			d := sampleChunkDelay(profile)
			if d < 15*time.Millisecond || d > 35*time.Millisecond {
				t.Fatalf("sampled delay %v outside [15ms, 35ms]", d)
			}
			seen[d] = true
		}
		if len(seen) < 2 {
			t.Fatalf("expected varied sampled delays, got %v", seen)
		}
	})

	t.Run("wait_cancels_immediately", func(t *testing.T) {
		profile := traffic.DefaultTrafficProfile()
		profile.Request.ChunkDelayMinMS = 2000
		profile.Request.ChunkDelayMaxMS = 2000
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		start := time.Now()
		err := waitChunkDelay(ctx, profile)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("waitChunkDelay err = %v, want context.Canceled", err)
		}
		if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
			t.Fatalf("waitChunkDelay took %v after cancel", elapsed)
		}
	})

	t.Run("exchange_chunked_frame_delays_between_non_final_chunks", func(t *testing.T) {
		keys, epID := bootstrapTestIdentity(t)
		profile := bootstrapHeaderTestProfile(t)
		profile.Request.ChunkDelayMinMS = 15
		profile.Request.ChunkDelayMaxMS = 25
		requestHdr := bootstrapTestHeader(t, keys, epID)
		// 3 chunks in header carrier
		capBytes := ComputeMaxChunkPayload(profile, MaxFrameTransferBytes, 0)
		plain := bytes.Repeat([]byte("chunk-delay-"), (capBytes*2+100)/12+1)
		wire, err := envelope.PackFrame(keys, requestHdr, plain)
		if err != nil {
			t.Fatal(err)
		}
		var timestamps []time.Time
		exchange := func(_ context.Context, reqWire []byte) ([]byte, error) {
			timestamps = append(timestamps, time.Now())
			hdr, p, err := envelope.UnpackFrame(keys, reqWire, envelope.UnpackOptions{
				ExpectResponse: false,
				NowUnix:        uint32(time.Now().Unix()),
			})
			if err != nil {
				return nil, err
			}
			index := int(binary.BigEndian.Uint16(p[16:18]))
			total := int(binary.BigEndian.Uint16(p[18:20]))
			if index+1 == total {
				return sealTestResponseFlags(t, keys, epID, hdr, envelope.FlagResponse, []byte("done")), nil
			}
			ack := []byte("NNBS\x05\x00\x00\x00")
			binary.BigEndian.PutUint16(ack[6:8], uint16(index+1))
			return sealTestResponseFlags(t, keys, epID, hdr, FlagStageAck, ack), nil
		}

		doneAtStart := time.Now()
		resp, err := ExchangeChunkedFrame(t.Context(), ChunkedFrameRequest{
			Exchange:   exchange,
			Keys:       keys,
			EndpointID: epID,
			Profile:    profile,
			Wire:       wire,
			Now:        time.Now,
		})
		finishElapsedAfterLastChunk := time.Since(timestamps[len(timestamps)-1])
		if err != nil {
			t.Fatalf("ExchangeChunkedFrame: %v", err)
		}
		if len(resp) == 0 || len(timestamps) < 3 {
			t.Fatalf("expected >= 3 chunks, got %d (total elapsed %v)", len(timestamps), time.Since(doneAtStart))
		}
		for i := 1; i < len(timestamps); i++ {
			gap := timestamps[i].Sub(timestamps[i-1])
			if gap < 12*time.Millisecond {
				t.Fatalf("gap between chunk %d and %d = %v, want >= 12ms", i-1, i, gap)
			}
		}
		if finishElapsedAfterLastChunk > 15*time.Millisecond {
			t.Fatalf("unexpected delay after final chunk: %v", finishElapsedAfterLastChunk)
		}
	})

	t.Run("pull_response_delays_between_non_final_pulls", func(t *testing.T) {
		keys, epID := bootstrapTestIdentity(t)
		profile := bootstrapHeaderTestProfile(t)
		profile.Request.ChunkDelayMinMS = 15
		profile.Request.ChunkDelayMaxMS = 25
		requestHdr := bootstrapTestHeader(t, keys, epID)
		responsePlain := bytes.Repeat([]byte("pull-delay-slice-"), 320)
		fullResponseWire := sealTestResponseFlags(t, keys, epID, requestHdr, envelope.FlagResponse, responsePlain)
		respID := [8]byte{1, 2, 3, 4, 5, 6, 7, 8}
		firstSlice := fullResponseWire[:MaxResponseSliceBytes]
		initialPlain := make([]byte, PullResponseHeadSize+len(firstSlice))
		copy(initialPlain[:5], BootstrapMagic)
		initialPlain[5] = OpPullResponse
		copy(initialPlain[6:14], respID[:])
		binary.BigEndian.PutUint32(initialPlain[14:18], uint32(len(fullResponseWire)))
		binary.BigEndian.PutUint32(initialPlain[18:22], 0)
		copy(initialPlain[22:], firstSlice)
		initialWire := sealTestResponseFlags(t, keys, epID, requestHdr, FlagStageAck, initialPlain)

		var pullTimes []time.Time
		exchange := func(_ context.Context, wire []byte) ([]byte, error) {
			pullTimes = append(pullTimes, time.Now())
			outerHdr, plain, err := envelope.UnpackFrame(keys, wire, envelope.UnpackOptions{
				ExpectResponse: false,
				NowUnix:        uint32(time.Now().Unix()),
			})
			if err != nil {
				return nil, err
			}
			offset := int(binary.BigEndian.Uint32(plain[14:18]))
			end := min(offset+MaxResponseSliceBytes, len(fullResponseWire))
			slice := fullResponseWire[offset:end]
			respPlain := make([]byte, PullResponseHeadSize+len(slice))
			copy(respPlain[:5], BootstrapMagic)
			respPlain[5] = OpPullResponse
			copy(respPlain[6:14], respID[:])
			binary.BigEndian.PutUint32(respPlain[14:18], uint32(len(fullResponseWire)))
			binary.BigEndian.PutUint32(respPlain[18:22], uint32(offset))
			copy(respPlain[22:], slice)
			return sealTestResponseFlags(t, keys, epID, outerHdr, FlagStageAck, respPlain), nil
		}

		got, err := MaybePullChunkedResponseWithProfile(t.Context(), keys, requestHdr, profile, initialWire, exchange, time.Now)
		if err != nil {
			t.Fatalf("MaybePullChunkedResponseWithProfile: %v", err)
		}
		if !bytes.Equal(got, fullResponseWire) {
			t.Fatalf("pulled frame mismatch")
		}
		if len(pullTimes) < 2 {
			t.Fatalf("expected >= 2 pull calls, got %d", len(pullTimes))
		}
		for i := 1; i < len(pullTimes); i++ {
			if gap := pullTimes[i].Sub(pullTimes[i-1]); gap < 12*time.Millisecond {
				t.Fatalf("gap between pull %d and %d = %v, want >= 12ms", i-1, i, gap)
			}
		}
	})
}
