package envelope

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
)

func fuzzTestKeys() (DerivedKeys, [EndpointIDSize]byte) {
	psk := make([]byte, KeySize)
	for i := range psk {
		psk[i] = byte(0x31 + i)
	}
	var base [SiteBaseIDSize]byte
	for i := range base {
		base[i] = byte(0x80 + i)
	}
	keys, err := DeriveKeys(psk, base)
	if err != nil {
		panic(err)
	}
	ep := MakeEndpointID(base, [WorkerSubIDSize]byte{0x01, 0x02, 0x03, 0x04})
	return keys, ep
}

func FuzzEnvelopeUnpackAndTamper(f *testing.F) {
	keys, ep := fuzzTestKeys()
	const nowUnix uint32 = 1_700_000_000

	var nonce [NonceSize]byte
	binary.BigEndian.PutUint32(nonce[0:4], nowUnix)
	nonce[11] = 1
	seedWire, err := PackFrame(keys, Header{
		Mode:       ModeUnaryRPC,
		EndpointID: ep,
		Nonce:      nonce,
	}, []byte("hello-nnep2"))
	if err != nil {
		f.Fatalf("PackFrame seed: %v", err)
	}

	f.Add(seedWire, ModeUnaryRPC, uint8(0), uint32(0), uint16(0), []byte("payload"))
	f.Add([]byte{}, ModeStreamData, FlagResponse, uint32(1), uint16(7), []byte{})
	f.Add(bytes.Repeat([]byte{0xff}, MinFrameSize+8), ModeKeepalive, FlagFIN, uint32(3), uint16(15), []byte("abc"))

	f.Fuzz(func(t *testing.T, arbitrary []byte, modeRaw, flagsRaw uint8, streamID uint32, tamperIdx uint16, plaintext []byte) {
		_, _ = DecodeHeader(arbitrary)
		_, _, _ = UnpackFrame(keys, arbitrary, UnpackOptions{
			ExpectResponse: (flagsRaw & FlagResponse) != 0,
			NowUnix:        nowUnix,
		})

		if len(plaintext) > 4096 {
			plaintext = plaintext[:4096]
		}
		mode := modeRaw % (ModeKeepalive + 1)
		isResp := (flagsRaw & FlagResponse) != 0
		flags := flagsRaw

		var frameNonce [NonceSize]byte
		if streamID == 0 {
			binary.BigEndian.PutUint32(frameNonce[0:4], nowUnix)
			binary.BigEndian.PutUint16(frameNonce[4:6], tamperIdx)
			frameNonce[11] = modeRaw ^ flagsRaw
		} else {
			frameNonce = MakeStreamNonce([4]byte{1, 2, 3, 4}, 1)
		}

		hdr := Header{
			Mode:       mode,
			Flags:      flags,
			EndpointID: ep,
			Nonce:      frameNonce,
			StreamID:   streamID,
		}
		wire, err := PackFrame(keys, hdr, plaintext)
		if err != nil {
			t.Fatalf("PackFrame failed: %v", err)
		}

		replay := NewReplayCache()
		seqGuard := NewStreamSeqGuard([4]byte{9, 9, 9, 9})
		gotHdr, gotPlain, err := UnpackFrame(keys, wire, UnpackOptions{
			ExpectResponse: isResp,
			NowUnix:        nowUnix,
			ReplayCache:    replay,
			SeqGuard:       seqGuard,
		})
		if err != nil {
			t.Fatalf("UnpackFrame valid wire failed: %v", err)
		}
		if !bytes.Equal(gotPlain, plaintext) {
			t.Fatalf("plaintext round-trip mismatch")
		}
		if gotHdr.Mode != mode || gotHdr.StreamID != streamID || gotHdr.IsResponse() != isResp {
			t.Fatalf("header mismatch: got %+v", gotHdr)
		}

		// Direction-isolation invariant: opposite direction must always fail.
		if _, _, err := UnpackFrame(keys, wire, UnpackOptions{
			ExpectResponse: !isResp,
			NowUnix:        nowUnix,
		}); !errors.Is(err, ErrDirectionMismatch) {
			t.Fatalf("opposite direction err = %v, want ErrDirectionMismatch", err)
		}

		// Replay / stream-seq invariant: re-delivering the exact frame must be rejected.
		if _, _, err := UnpackFrame(keys, wire, UnpackOptions{
			ExpectResponse: isResp,
			NowUnix:        nowUnix,
			ReplayCache:    replay,
			SeqGuard:       seqGuard,
		}); err == nil {
			t.Fatalf("replayed frame was accepted")
		}

		// Integrity invariant: flipping any single bit in header, ciphertext, or tag must fail.
		corrupted := append([]byte(nil), wire...)
		pos := int(tamperIdx) % len(corrupted)
		corrupted[pos] ^= 1 << (modeRaw % 8)
		if _, _, err := UnpackFrame(keys, corrupted, UnpackOptions{
			ExpectResponse: isResp,
			NowUnix:        nowUnix,
		}); err == nil {
			t.Fatalf("tampered wire at byte %d was accepted", pos)
		}
	})
}

func FuzzReplayCacheAndStreamSeqGuard(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4, 1, 2, 5, 6})
	f.Add(bytes.Repeat([]byte{0xab}, 64))

	f.Fuzz(func(t *testing.T, ops []byte) {
		cache := NewReplayCache()
		window := make([][NonceSize]byte, 0, ReplayRingSlots)
		inWindow := make(map[[NonceSize]byte]bool, ReplayRingSlots)

		for i, b := range ops {
			var nonce [NonceSize]byte
			nonce[0] = b
			if i%3 == 0 {
				nonce[1] = byte(i)
			}

			err := cache.CheckAndRecord(nonce)
			if inWindow[nonce] {
				if !errors.Is(err, ErrReplayDetected) {
					t.Fatalf("active nonce %x accepted again (err=%v)", nonce, err)
				}
				continue
			}
			if err != nil {
				t.Fatalf("fresh nonce %x rejected: %v", nonce, err)
			}
			if len(window) == ReplayRingSlots {
				evicted := window[0]
				window = window[1:]
				delete(inWindow, evicted)
			}
			window = append(window, nonce)
			inWindow[nonce] = true
		}

		guard := NewStreamSeqGuard([4]byte{1, 1, 1, 1})
		var expectedSeq uint64
		var expectedSalt [4]byte
		saltSet := false

		for _, b := range ops {
			salt := [4]byte{b & 0x01, 0, 0, 0}
			var seq uint64
			switch (b >> 1) & 0x03 {
			case 0:
				seq = expectedSeq + 1
			case 1:
				seq = expectedSeq
			case 2:
				seq = expectedSeq + 2
			default:
				seq = 0
			}

			err := guard.Accept(salt, seq)
			if !saltSet {
				saltSet = true
				expectedSalt = salt
			}
			switch {
			case salt != expectedSalt:
				if !errors.Is(err, ErrEpochSaltMismatch) {
					t.Fatalf("mismatched salt err=%v, want ErrEpochSaltMismatch", err)
				}
			case seq != expectedSeq+1:
				if !errors.Is(err, ErrStreamSeqMismatch) {
					t.Fatalf("out-of-order seq=%d expected=%d err=%v", seq, expectedSeq+1, err)
				}
			default:
				if err != nil {
					t.Fatalf("valid monotonic seq=%d rejected: %v", seq, err)
				}
				expectedSeq = seq
			}
		}
	})
}
