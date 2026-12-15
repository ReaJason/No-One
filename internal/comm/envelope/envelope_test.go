package envelope

import (
	"bytes"
	"encoding/hex"
	"errors"
	"sync"
	"testing"
)

func testKeys(t *testing.T) (DerivedKeys, [EndpointIDSize]byte) {
	t.Helper()
	psk := make([]byte, KeySize)
	for i := range psk {
		psk[i] = byte(0x10 + i)
	}
	var base [SiteBaseIDSize]byte
	for i := range base {
		base[i] = byte(0xa0 + i)
	}
	keys, err := DeriveKeys(psk, base)
	if err != nil {
		t.Fatalf("DeriveKeys failed: %v", err)
	}
	ep := MakeEndpointID(base, [WorkerSubIDSize]byte{0x01, 0x02, 0x03, 0x04})
	return keys, ep
}

func TestDeriveKeysDirectionIsolation(t *testing.T) {
	keys, _ := testKeys(t)
	if keys.C2EEncKey == keys.E2CEncKey {
		t.Fatal("C2EEncKey and E2CEncKey must differ")
	}
	if keys.C2EMacKey == keys.E2CMacKey {
		t.Fatal("C2EMacKey and E2CMacKey must differ")
	}
	if keys.C2EEncKey == keys.C2EMacKey {
		t.Fatal("C2EEncKey and C2EMacKey must differ")
	}
	if keys.Magic == [MagicSize]byte{} {
		t.Fatal("derived magic unexpectedly zero")
	}
	if _, err := DeriveKeys([]byte("short"), keys.SiteBaseID); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("expected ErrInvalidKey, got %v", err)
	}
}

func TestChaCha20RFC8439Vector(t *testing.T) {
	// RFC 8439 Section 2.4.2 test vector
	keyHex := "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"
	nonceHex := "000000000000004a00000000"
	plaintext := []byte("Ladies and Gentlemen of the class of '99: If I could offer you only one tip for the future, sunscreen would be it.")
	wantHex := "6e2e359a2568f98041ba0728dd0d6981e97e7aec1d4360c20a27afccfd9fae0bf91b65c5524733ab8f593dabcd62b3571639d624e65152ab8f530c359f0861d807ca0dbf500d6a6156a38e088a22b65e52bc514d16ccf806818ce91ab77937365af90bbf74a35be6b40b8eedf2785e42874d"

	keyBytes, _ := hex.DecodeString(keyHex)
	nonceBytes, _ := hex.DecodeString(nonceHex)
	want, _ := hex.DecodeString(wantHex)

	var key [KeySize]byte
	var nonce [NonceSize]byte
	copy(key[:], keyBytes)
	copy(nonce[:], nonceBytes)

	got := ChaCha20XOR(key, 1, nonce, plaintext)
	if !bytes.Equal(got, want) {
		t.Fatalf("ChaCha20 RFC 8439 mismatch:\ngot:  %x\nwant: %x", got, want)
	}
}

func TestPackUnpackStatelessAndTamperRejection(t *testing.T) {
	keys, ep := testKeys(t)
	now := uint32(1800000000)
	nonce, err := MakeStatelessNonce(now)
	if err != nil {
		t.Fatalf("MakeStatelessNonce: %v", err)
	}
	traceID, _ := NewTraceID()
	hdr := Header{
		Mode:       ModeUnaryRPC,
		Flags:      FlagInlinePayload,
		EndpointID: ep,
		Nonce:      nonce,
		TraceID:    traceID,
		StreamID:   0,
	}
	plain := []byte("hello nnep/2.0 payload")
	wire, err := PackFrame(keys, hdr, plain)
	if err != nil {
		t.Fatalf("PackFrame: %v", err)
	}
	if len(wire) != MinFrameSize+len(plain) {
		t.Fatalf("wire len = %d, want %d", len(wire), MinFrameSize+len(plain))
	}

	replay := NewReplayCache()
	gotHdr, gotPlain, err := UnpackFrame(keys, wire, UnpackOptions{
		ExpectResponse: false,
		NowUnix:        now + 120,
		ReplayCache:    replay,
	})
	if err != nil {
		t.Fatalf("UnpackFrame: %v", err)
	}
	if !bytes.Equal(gotPlain, plain) {
		t.Fatalf("plaintext mismatch: got %q", gotPlain)
	}
	if gotHdr.TraceID != traceID || gotHdr.EndpointID != ep || gotHdr.Mode != ModeUnaryRPC || gotHdr.Flags != FlagInlinePayload {
		t.Fatalf("header mismatch: %+v", gotHdr)
	}

	// Replay must be rejected
	if _, _, err := UnpackFrame(keys, wire, UnpackOptions{
		ExpectResponse: false,
		NowUnix:        now,
		ReplayCache:    replay,
	}); !errors.Is(err, ErrReplayDetected) {
		t.Fatalf("expected ErrReplayDetected, got %v", err)
	}

	// Timestamp outside +-120s window must be rejected
	if _, _, err := UnpackFrame(keys, wire, UnpackOptions{
		ExpectResponse: false,
		NowUnix:        now + 121,
	}); !errors.Is(err, ErrTimestampSkew) {
		t.Fatalf("expected ErrTimestampSkew, got %v", err)
	}

	// Direction mismatch must be rejected
	if _, _, err := UnpackFrame(keys, wire, UnpackOptions{
		ExpectResponse: true,
		NowUnix:        now,
	}); !errors.Is(err, ErrDirectionMismatch) {
		t.Fatalf("expected ErrDirectionMismatch, got %v", err)
	}

	// AAD header tamper (TraceID byte) must fail auth
	tamperedAAD := append([]byte(nil), wire...)
	tamperedAAD[32] ^= 0x01
	if _, _, err := UnpackFrame(keys, tamperedAAD, UnpackOptions{ExpectResponse: false, NowUnix: now}); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("expected ErrAuthFailed on AAD tamper, got %v", err)
	}

	// Ciphertext tamper must fail auth
	tamperedCT := append([]byte(nil), wire...)
	tamperedCT[HeaderSize] ^= 0x80
	if _, _, err := UnpackFrame(keys, tamperedCT, UnpackOptions{ExpectResponse: false, NowUnix: now}); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("expected ErrAuthFailed on ciphertext tamper, got %v", err)
	}

	// Tag tamper must fail auth
	tamperedTag := append([]byte(nil), wire...)
	tamperedTag[len(tamperedTag)-1] ^= 0x01
	if _, _, err := UnpackFrame(keys, tamperedTag, UnpackOptions{ExpectResponse: false, NowUnix: now}); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("expected ErrAuthFailed on tag tamper, got %v", err)
	}
}

func TestReplayCacheRingEvictionAndConcurrency(t *testing.T) {
	rc := NewReplayCache()
	var first [NonceSize]byte
	for i := 0; i < ReplayRingSlots; i++ {
		var n [NonceSize]byte
		n[0] = byte(i >> 8)
		n[1] = byte(i)
		if i == 0 {
			first = n
		}
		if err := rc.CheckAndRecord(n); err != nil {
			t.Fatalf("slot %d rejected: %v", i, err)
		}
	}
	if err := rc.CheckAndRecord(first); !errors.Is(err, ErrReplayDetected) {
		t.Fatalf("expected first slot to still be cached, got %v", err)
	}
	// Inserting slot 256 evicts slot 0
	var extra [NonceSize]byte
	extra[0] = 0xff
	if err := rc.CheckAndRecord(extra); err != nil {
		t.Fatalf("eviction insert failed: %v", err)
	}
	if err := rc.CheckAndRecord(first); err != nil {
		t.Fatalf("expected evicted slot to be accepted again, got %v", err)
	}

	// Concurrent stress test under -race
	rc2 := NewReplayCache()
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id byte) {
			defer wg.Done()
			for i := 0; i < 64; i++ {
				var n [NonceSize]byte
				n[0] = id
				n[1] = byte(i)
				_ = rc2.CheckAndRecord(n)
			}
		}(byte(g))
	}
	wg.Wait()
}

func TestStreamSeqGuardAndEmptyKeepalive(t *testing.T) {
	keys, ep := testKeys(t)
	salt := [4]byte{0xde, 0xad, 0xbe, 0xef}
	sender := NewStreamSeqGuard(salt)
	receiver := NewStreamSeqGuard([4]byte{0x11, 0x22, 0x33, 0x44})

	for seq := uint64(1); seq <= 3; seq++ {
		hdr := Header{
			Mode:       ModeStreamData,
			Flags:      FlagResponse,
			EndpointID: ep,
			Nonce:      sender.NextSendNonce(),
			StreamID:   1,
		}
		wire, err := PackFrame(keys, hdr, []byte("chunk"))
		if err != nil {
			t.Fatalf("PackFrame seq %d: %v", seq, err)
		}
		gotHdr, gotPlain, err := UnpackFrame(keys, wire, UnpackOptions{
			ExpectResponse: true,
			SeqGuard:       receiver,
		})
		if err != nil {
			t.Fatalf("UnpackFrame seq %d: %v", seq, err)
		}
		if gotHdr.StreamSeq() != seq || string(gotPlain) != "chunk" {
			t.Fatalf("unexpected seq=%d plain=%q", gotHdr.StreamSeq(), gotPlain)
		}
	}

	// Replaying seq 3 or skipping to seq 5 must fail
	hdrReplay := Header{
		Mode:       ModeStreamData,
		Flags:      FlagResponse,
		EndpointID: ep,
		Nonce:      MakeStreamNonce(salt, 3),
		StreamID:   1,
	}
	wireReplay, _ := PackFrame(keys, hdrReplay, []byte("dup"))
	if _, _, err := UnpackFrame(keys, wireReplay, UnpackOptions{ExpectResponse: true, SeqGuard: receiver}); !errors.Is(err, ErrStreamSeqMismatch) {
		t.Fatalf("expected ErrStreamSeqMismatch on replay, got %v", err)
	}

	hdrSkip := Header{
		Mode:       ModeStreamData,
		Flags:      FlagResponse,
		EndpointID: ep,
		Nonce:      MakeStreamNonce(salt, 5),
		StreamID:   1,
	}
	wireSkip, _ := PackFrame(keys, hdrSkip, []byte("skip"))
	if _, _, err := UnpackFrame(keys, wireSkip, UnpackOptions{ExpectResponse: true, SeqGuard: receiver}); !errors.Is(err, ErrStreamSeqMismatch) {
		t.Fatalf("expected ErrStreamSeqMismatch on skip, got %v", err)
	}

	// Empty keepalive frame is exactly 72 bytes
	now := uint32(1800000000)
	kaNonce, _ := MakeStatelessNonce(now)
	kaWire, err := PackFrame(keys, Header{Mode: ModeKeepalive, EndpointID: ep, Nonce: kaNonce}, nil)
	if err != nil {
		t.Fatalf("PackFrame keepalive: %v", err)
	}
	if len(kaWire) != MinFrameSize {
		t.Fatalf("keepalive len = %d, want %d", len(kaWire), MinFrameSize)
	}
}
