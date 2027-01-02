package bootstrap

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"net/http"
	"testing"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/traffic"
)

func FuzzBootstrapStageAndChunkedFrame(f *testing.F) {
	validChallenge := make([]byte, ChallengeSize)
	copy(validChallenge[:5], BootstrapMagic)
	validChallenge[5] = RuntimeNodeJS
	validChallenge[6] = CapPersistMemory | CapGzipAccepted
	binary.BigEndian.PutUint32(validChallenge[8:12], 0)
	binary.BigEndian.PutUint32(validChallenge[12:16], MaxRawBytes)
	copy(validChallenge[16:24], "stub0001")

	stageAckNext := []byte{'N', 'N', 'B', 'S', 5, 0, 0, 1}
	stageAckDone := []byte{'N', 'N', 'B', 'S', 5, 1, 0, 0}
	stageRejectRetry := append([]byte{'N', 'N', 'B', 'S', 5, 0xff}, []byte("chunk_invalid")...)
	stageRejectFatal := append([]byte{'N', 'N', 'B', 'S', 5, 0xff}, []byte("digest_mismatch")...)

	pullHead := make([]byte, PullResponseHeadSize+80)
	copy(pullHead[:5], BootstrapMagic)
	pullHead[5] = OpPullResponse
	copy(pullHead[6:14], "resp0001")
	binary.BigEndian.PutUint32(pullHead[14:18], 160)
	binary.BigEndian.PutUint32(pullHead[18:22], 0)

	sampleBundle := ConnectorBundle{
		RuntimeCode: RuntimeNodeJS,
		Raw:         []byte("connector-seed-payload"),
		Payload:     []byte("connector-seed-payload"),
		Meta:        []byte("SeedMeta"),
		RawSHA256:   sha256.Sum256([]byte("connector-seed-payload")),
	}
	stageChunkFrame := encodeStageRequest(OpStageChunk, sampleBundle, [8]byte{1, 2, 3, 4, 5, 6, 7, 8}, 0, 2, sampleBundle.Payload)

	f.Add(validChallenge, uint16(512))
	f.Add(stageAckNext, uint16(1024))
	f.Add(stageAckDone, uint16(2048))
	f.Add(stageRejectRetry, uint16(256))
	f.Add(stageRejectFatal, uint16(768))
	f.Add(pullHead, uint16(1500))
	f.Add(stageChunkFrame, uint16(600))
	f.Add([]byte{}, uint16(0))
	f.Add([]byte("NNBS\x01\x03\x01\x00"), uint16(64))

	psk := bytes.Repeat([]byte{0x42}, envelope.KeySize)
	siteBaseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		f.Fatalf("DefaultSiteBaseID: %v", err)
	}
	keys, err := envelope.DeriveKeys(psk, siteBaseID)
	if err != nil {
		f.Fatalf("DeriveKeys: %v", err)
	}
	epID := envelope.MakeEndpointID(siteBaseID, [envelope.WorkerSubIDSize]byte{0x0a, 0x0b, 0x0c, 0x0d})
	fixedNow := func() time.Time { return time.Unix(1700000000, 0) }

	nonBodyProfile := traffic.DefaultTrafficProfile()
	nonBodyProfile.Request.Method = http.MethodGet
	nonBodyProfile.Request.Carrier = traffic.CarrierSpec{Type: traffic.CarrierHeader, FieldName: "X-Frame"}
	nonBodyProfile.Request.Encoding = traffic.EncodingHex
	nonBodyProfile.Hash = ""
	nonBodyProfile.ID = ""

	f.Fuzz(func(t *testing.T, raw []byte, hint uint16) {
		// 1. ParseChallenge panic-freedom and round-trip conservation.
		if ch, ok := ParseChallenge(raw); ok {
			rebuilt := make([]byte, ChallengeSize)
			copy(rebuilt[:5], BootstrapMagic)
			rebuilt[5] = ch.RuntimeCode
			rebuilt[6] = ch.StubCaps
			rebuilt[7] = 0
			binary.BigEndian.PutUint32(rebuilt[8:12], ch.RuntimeFlags)
			binary.BigEndian.PutUint32(rebuilt[12:16], ch.MaxChunkBytes)
			copy(rebuilt[16:24], ch.StubBootID[:])
			ch2, ok2 := ParseChallenge(rebuilt)
			if !ok2 || ch2 != ch {
				t.Fatalf("ParseChallenge round-trip mismatch: got (%+v, %v), want (%+v, true)", ch2, ok2, ch)
			}
		}

		// 2. Stage ACK, rejection, NeedsChunkedFrame, and MaybePullChunkedResponse panic-freedom on untrusted bytes.
		total := int(hint%8) + 1
		idx := int(hint) % total
		_, _ = validateStageAck(raw, idx, total)
		_ = stageRejection(raw)
		_ = isClusterChunkRetryable(raw)
		_ = NeedsChunkedFrame(nonBodyProfile, keys, raw)

		reqHdr := envelope.Header{
			Mode:        envelope.ModeUnaryRPC,
			CipherSuite: envelope.SuiteAES128GCM,
			EndpointID:  epID,
			Nonce:       [envelope.NonceSize]byte{0x65, 0x53, 0xf1, 0x00, 1, 2, 3, 4, 5, 6, 7, 8},
			TraceID:     [envelope.TraceIDSize]byte{9, 8, 7, 6, 5, 4, 3, 2, 1, 0, 1, 2},
		}
		errExchange := func(context.Context, []byte) ([]byte, error) {
			return nil, errors.New("unexpected pull exchange")
		}
		_, _ = MaybePullChunkedResponse(context.Background(), keys, reqHdr, raw, errExchange, fixedNow)

		if len(raw) <= 4096 {
			sealedUntrusted, packErr := envelope.PackFrame(keys, envelope.Header{
				Mode:        envelope.ModeUnaryRPC,
				Flags:       FlagStageAck,
				CipherSuite: envelope.SuiteAES128GCM,
				EndpointID:  epID,
				Nonce:       reqHdr.Nonce,
				TraceID:     reqHdr.TraceID,
			}, raw)
			if packErr == nil {
				_, _ = MaybePullChunkedResponse(context.Background(), keys, reqHdr, sealedUntrusted, errExchange, fixedNow)
			}
		}

		// 3. Stage encoding & ExchangeChunkedFrame + OpPullResponse round-trip on bounded valid payloads.
		payload := raw
		if len(payload) > 3072 {
			payload = payload[:3072]
		}
		metaLen := min(int(hint%16), len(payload))
		meta := payload[:metaLen]
		bundle := ConnectorBundle{
			RuntimeCode: RuntimeNodeJS,
			Raw:         payload,
			Payload:     payload,
			Meta:        meta,
			RawSHA256:   sha256.Sum256(payload),
			Compressed:  hint%2 == 1,
		}
		tid := [8]byte{byte(hint >> 8), byte(hint), 3, 4, 5, 6, 7, 8}
		encodedStage := encodeStageRequest(OpStageChunk, bundle, tid, 0, 1, payload)
		if len(encodedStage) != StageHeadSize+len(meta)+len(payload) {
			t.Fatalf("encodeStageRequest size = %d, want %d", len(encodedStage), StageHeadSize+len(meta)+len(payload))
		}
		if string(encodedStage[:5]) != BootstrapMagic || encodedStage[5] != OpStageChunk || int(encodedStage[7]) != len(meta) {
			t.Fatalf("encodeStageRequest header corrupted")
		}
		if !bytes.Equal(encodedStage[24:56], bundle.RawSHA256[:]) || !bytes.Equal(encodedStage[StageHeadSize+len(meta):], payload) {
			t.Fatalf("encodeStageRequest digest or payload mismatch")
		}

		innerWire, err := envelope.PackFrame(keys, reqHdr, payload)
		if err != nil {
			t.Fatalf("PackFrame innerWire: %v", err)
		}
		respPlain := append([]byte("ok:"), payload...)
		fullRespWire, err := envelope.PackFrame(keys, envelope.Header{
			Mode:        envelope.ModeUnaryRPC,
			Flags:       envelope.FlagResponse,
			CipherSuite: envelope.SuiteAES128GCM,
			EndpointID:  epID,
			Nonce:       reqHdr.Nonce,
			TraceID:     reqHdr.TraceID,
		}, respPlain)
		if err != nil {
			t.Fatalf("PackFrame fullRespWire: %v", err)
		}

		usePulledResp := (hint&1) == 1 && len(fullRespWire) > 40
		sliceSize := max(len(fullRespWire)/2, 1)
		respID := [8]byte{'p', 'u', 'l', 'l', 1, 2, 3, 4}
		var chunks map[uint16][]byte

		stubExchange := func(_ context.Context, wire []byte) ([]byte, error) {
			outerHdr, plain, uErr := envelope.UnpackFrame(keys, wire, envelope.UnpackOptions{
				ExpectResponse: false,
				NowUnix:        uint32(fixedNow().Unix()),
			})
			if uErr != nil {
				return nil, uErr
			}
			if len(plain) == PullRequestSize && string(plain[:5]) == BootstrapMagic && plain[5] == OpPullResponse {
				off := int(binary.BigEndian.Uint32(plain[14:18]))
				if off < 0 || off >= len(fullRespWire) {
					return nil, errors.New("invalid pull offset")
				}
				end := min(off+sliceSize, len(fullRespWire))
				part := fullRespWire[off:end]
				out := make([]byte, PullResponseHeadSize+len(part))
				copy(out[:5], BootstrapMagic)
				out[5] = OpPullResponse
				copy(out[6:14], respID[:])
				binary.BigEndian.PutUint32(out[14:18], uint32(len(fullRespWire)))
				binary.BigEndian.PutUint32(out[18:22], uint32(off))
				copy(out[22:], part)
				return envelope.PackFrame(keys, envelope.Header{
					Mode:        outerHdr.Mode,
					Flags:       FlagStageAck,
					CipherSuite: outerHdr.CipherSuite,
					EndpointID:  epID,
					Nonce:       reqHdr.Nonce,
					TraceID:     outerHdr.TraceID,
				}, out)
			}
			if len(plain) < StageHeadSize || string(plain[:5]) != BootstrapMagic || plain[5] != OpChunkedFrame {
				return nil, errors.New("unexpected bootstrap op")
			}
			cIdx := binary.BigEndian.Uint16(plain[16:18])
			cTot := binary.BigEndian.Uint16(plain[18:20])
			if cIdx == 0 {
				chunks = make(map[uint16][]byte, cTot)
			}
			chunks[cIdx] = append([]byte(nil), plain[StageHeadSize:]...)
			if cIdx+1 < cTot {
				ack := []byte{'N', 'N', 'B', 'S', 5, 0, 0, 0}
				binary.BigEndian.PutUint16(ack[6:8], cIdx+1)
				return envelope.PackFrame(keys, envelope.Header{
					Mode:        outerHdr.Mode,
					Flags:       FlagStageAck,
					CipherSuite: outerHdr.CipherSuite,
					EndpointID:  epID,
					Nonce:       reqHdr.Nonce,
					TraceID:     outerHdr.TraceID,
				}, ack)
			}
			var joined []byte
			for i := range cTot {
				joined = append(joined, chunks[i]...)
			}
			sum := sha256.Sum256(joined)
			if !bytes.Equal(sum[:], plain[24:56]) || !bytes.Equal(joined, innerWire) {
				return nil, errors.New("reassembled inner frame mismatch")
			}
			if !usePulledResp {
				return fullRespWire, nil
			}
			first := fullRespWire[:sliceSize]
			out := make([]byte, PullResponseHeadSize+len(first))
			copy(out[:5], BootstrapMagic)
			out[5] = OpPullResponse
			copy(out[6:14], respID[:])
			binary.BigEndian.PutUint32(out[14:18], uint32(len(fullRespWire)))
			binary.BigEndian.PutUint32(out[18:22], 0)
			copy(out[22:], first)
			return envelope.PackFrame(keys, envelope.Header{
				Mode:        outerHdr.Mode,
				Flags:       FlagStageAck,
				CipherSuite: outerHdr.CipherSuite,
				EndpointID:  epID,
				Nonce:       reqHdr.Nonce,
				TraceID:     outerHdr.TraceID,
			}, out)
		}

		gotRespWire, err := ExchangeChunkedFrame(context.Background(), ChunkedFrameRequest{
			Exchange:   stubExchange,
			Keys:       keys,
			EndpointID: epID,
			Profile:    nonBodyProfile,
			Wire:       innerWire,
			Now:        fixedNow,
		})
		if err != nil {
			t.Fatalf("ExchangeChunkedFrame round-trip failed: %v", err)
		}
		if !bytes.Equal(gotRespWire, fullRespWire) {
			t.Fatalf("ExchangeChunkedFrame response mismatch: got %d bytes, want %d", len(gotRespWire), len(fullRespWire))
		}
	})
}
