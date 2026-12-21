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
		Mode:        ModeUnaryRPC,
		CipherSuite: SuiteAES128GCM,
		EndpointID:  ep,
		Nonce:       nonce,
	}, []byte("hello-nnep3"))
	if err != nil {
		f.Fatalf("PackFrame seed: %v", err)
	}

	f.Add(seedWire, ModeUnaryRPC, uint8(0), uint8(SuiteAES128GCM), uint16(0), []byte("payload"))
	f.Add([]byte{}, ModeStreamData, FlagResponse, uint8(SuiteAES128CTRHMACSHA256), uint16(7), []byte{})
	f.Add(bytes.Repeat([]byte{0xff}, MinFrameSize+8), ModePolicySync, FlagFIN, uint8(SuiteChaCha20Poly1305), uint16(15), []byte("abc"))

	f.Fuzz(func(t *testing.T, arbitrary []byte, modeRaw, flagsRaw, suiteRaw uint8, tamperIdx uint16, plaintext []byte) {
		_, _ = DecodeHeader(arbitrary)
		_, _, _ = UnpackFrame(keys, arbitrary, UnpackOptions{
			ExpectResponse: (flagsRaw & FlagResponse) != 0,
			NowUnix:        nowUnix,
		})

		if len(plaintext) > 4096 {
			plaintext = plaintext[:4096]
		}
		mode := modeRaw % (ModePolicySync + 1)
		suite := CipherSuite((suiteRaw % 4) + 1)
		isResp := (flagsRaw & FlagResponse) != 0

		var frameNonce [NonceSize]byte
		binary.BigEndian.PutUint32(frameNonce[0:4], nowUnix)
		binary.BigEndian.PutUint16(frameNonce[4:6], tamperIdx)
		frameNonce[11] = modeRaw ^ flagsRaw

		hdr := Header{
			Mode:        mode,
			Flags:       flagsRaw,
			CipherSuite: suite,
			EndpointID:  ep,
			Nonce:       frameNonce,
		}
		wire, err := PackFrame(keys, hdr, plaintext)
		if err != nil {
			t.Fatalf("PackFrame failed: %v", err)
		}

		replay := NewReplayCache()
		gotHdr, gotPlain, err := UnpackFrame(keys, wire, UnpackOptions{
			ExpectResponse: isResp,
			NowUnix:        nowUnix,
			ReplayCache:    replay,
		})
		if err != nil {
			t.Fatalf("UnpackFrame valid wire failed: %v", err)
		}
		if !bytes.Equal(gotPlain, plaintext) {
			t.Fatalf("plaintext round-trip mismatch")
		}
		if gotHdr.Mode != mode || gotHdr.CipherSuite != suite || gotHdr.IsResponse() != isResp {
			t.Fatalf("header mismatch: got %+v", gotHdr)
		}

		if _, _, err := UnpackFrame(keys, wire, UnpackOptions{
			ExpectResponse: !isResp,
			NowUnix:        nowUnix,
		}); !errors.Is(err, ErrDirectionMismatch) {
			t.Fatalf("opposite direction err = %v, want ErrDirectionMismatch", err)
		}

		if _, _, err := UnpackFrame(keys, wire, UnpackOptions{
			ExpectResponse: isResp,
			NowUnix:        nowUnix,
			ReplayCache:    replay,
		}); err == nil {
			t.Fatalf("replayed frame was accepted")
		}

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

func FuzzSessionFrameRoundTrip(f *testing.F) {
	f.Add(uint8(1), ModeStreamData, SessFlagFIN, uint32(1), []byte("hello"), uint16(3))
	f.Add(uint8(2), ModePolicySync, uint8(0), uint32(0), []byte{}, uint16(0))

	keys, _ := fuzzTestKeys()
	var cSalt, sSalt [SessionSaltSize]byte
	cSalt[0] = 0x11
	sSalt[0] = 0x22

	f.Fuzz(func(t *testing.T, suiteRaw, modeRaw, flagsRaw uint8, streamID uint32, plaintext []byte, tamperIdx uint16) {
		if len(plaintext) > 4096 {
			plaintext = plaintext[:4096]
		}
		suite := CipherSuite((suiteRaw % 4) + 1)
		mode := modeRaw % (ModePolicySync + 1)
		flags := flagsRaw & 0x0f

		sk, err := DeriveSessionKeys(keys.PRK, suite, cSalt, sSalt)
		if err != nil {
			t.Fatalf("DeriveSessionKeys: %v", err)
		}
		c, _ := NewSessionCodec(sk, true)
		s, _ := NewSessionCodec(sk, false)

		wire, err := c.SealFrame(mode, flags, streamID, plaintext)
		if err != nil {
			t.Fatalf("SealFrame: %v", err)
		}

		corrupted := append([]byte(nil), wire...)
		pos := int(tamperIdx) % len(corrupted)
		corrupted[pos] ^= 1 << (modeRaw % 8)
		if _, _, err := s.OpenFrame(corrupted); err == nil {
			t.Fatalf("tampered session frame at byte %d was accepted", pos)
		}

		hdr, plain, err := s.OpenFrame(wire)
		if err != nil {
			t.Fatalf("OpenFrame valid wire failed: %v", err)
		}
		if hdr.Mode != mode || hdr.Flags != flags || hdr.StreamID != streamID || !bytes.Equal(plain, plaintext) {
			t.Fatalf("session frame mismatch")
		}
	})
}
