package envelope

import (
	"bytes"
	"crypto/rand"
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

func TestPackUnpackStatelessAllSuitesAndTamperRejection(t *testing.T) {
	keys, ep := testKeys(t)
	now := uint32(1800000000)

	suites := []CipherSuite{
		SuiteAES128GCM,
		SuiteAES128CTRHMACSHA256,
		SuiteChaCha20Poly1305,
		SuiteChaCha20HMACSHA256,
	}

	for _, suite := range suites {
		t.Run(suite.String(), func(t *testing.T) {
			nonce, err := MakeStatelessNonce(now)
			if err != nil {
				t.Fatalf("MakeStatelessNonce: %v", err)
			}
			traceID, _ := NewTraceID()
			hdr := Header{
				Mode:        ModeUnaryRPC,
				Flags:       FlagInlinePayload,
				CipherSuite: suite,
				EndpointID:  ep,
				Nonce:       nonce,
				TraceID:     traceID,
			}
			plain := []byte("hello nnep/5.0 payload for " + suite.String())
			wire, err := PackFrame(keys, hdr, plain)
			if err != nil {
				t.Fatalf("PackFrame: %v", err)
			}
			if len(wire) != MinFrameSize+len(plain) {
				t.Fatalf("wire len = %d, want %d", len(wire), MinFrameSize+len(plain))
			}
			if MinFrameSize != 76 || HeaderSize != 48 || OuterNonceSize != 12 || TraceIDSize != 12 {
				t.Fatalf("unexpected NNEP/5.0 header constants: %d %d %d %d", HeaderSize, MinFrameSize, OuterNonceSize, TraceIDSize)
			}
			// Opaque wire frame must NOT expose plaintext magic or version/suite prefix.
			wire2, err := PackFrame(keys, hdr, plain)
			if err != nil {
				t.Fatalf("PackFrame second: %v", err)
			}
			if bytes.Equal(wire[:OuterNonceSize], wire2[:OuterNonceSize]) || bytes.Equal(wire[OuterNonceSize:OuterNonceSize+16], wire2[OuterNonceSize:OuterNonceSize+16]) {
				t.Fatal("identical inputs produced identical opaque wire prefix")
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
			if gotHdr.TraceID != traceID || gotHdr.EndpointID != ep || gotHdr.Mode != ModeUnaryRPC || gotHdr.Flags != FlagInlinePayload || gotHdr.CipherSuite != suite {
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

			// Direction mismatch must fail opaque authentication (keys & implicit AAD differ)
			if _, _, err := UnpackFrame(keys, wire, UnpackOptions{
				ExpectResponse: true,
				NowUnix:        now,
			}); !errors.Is(err, ErrAuthFailed) {
				t.Fatalf("expected ErrAuthFailed on wrong direction, got %v", err)
			}

			// Outer nonce tamper (offset 0)
			tamperedNonce := append([]byte(nil), wire...)
			tamperedNonce[0] ^= 0x01
			if _, _, err := UnpackFrame(keys, tamperedNonce, UnpackOptions{ExpectResponse: false, NowUnix: now}); !errors.Is(err, ErrAuthFailed) {
				t.Fatalf("expected ErrAuthFailed on outer nonce tamper, got %v", err)
			}

			// Encrypted header / ciphertext tamper
			tamperedCT := append([]byte(nil), wire...)
			tamperedCT[OuterNonceSize+36] ^= 0x80
			if _, _, err := UnpackFrame(keys, tamperedCT, UnpackOptions{ExpectResponse: false, NowUnix: now}); !errors.Is(err, ErrAuthFailed) {
				t.Fatalf("expected ErrAuthFailed on ciphertext tamper, got %v", err)
			}

			// Tag tamper
			tamperedTag := append([]byte(nil), wire...)
			tamperedTag[len(tamperedTag)-1] ^= 0x01
			if _, _, err := UnpackFrame(keys, tamperedTag, UnpackOptions{ExpectResponse: false, NowUnix: now}); !errors.Is(err, ErrAuthFailed) {
				t.Fatalf("expected ErrAuthFailed on tag tamper, got %v", err)
			}

			// Empty payload frame is exactly 76 bytes
			emptyNonce, _ := MakeStatelessNonce(now)
			emptyWire, err := PackFrame(keys, Header{Mode: ModeKeepalive, CipherSuite: suite, EndpointID: ep, Nonce: emptyNonce}, nil)
			if err != nil {
				t.Fatalf("PackFrame empty: %v", err)
			}
			if len(emptyWire) != MinFrameSize {
				t.Fatalf("empty wire len = %d, want %d", len(emptyWire), MinFrameSize)
			}
			_, emptyPlain, err := UnpackFrame(keys, emptyWire, UnpackOptions{ExpectResponse: false, NowUnix: now})
			if err != nil || len(emptyPlain) != 0 {
				t.Fatalf("UnpackFrame empty: len=%d err=%v", len(emptyPlain), err)
			}
		})
	}
}

func TestSessionCodecAllSuitesInPlaceAndOrdering(t *testing.T) {
	keys, _ := testKeys(t)
	var clientSalt, serverSalt [SessionSaltSize]byte
	_, _ = rand.Read(clientSalt[:])
	_, _ = rand.Read(serverSalt[:])

	suites := []CipherSuite{
		SuiteAES128GCM,
		SuiteAES128CTRHMACSHA256,
		SuiteChaCha20Poly1305,
		SuiteChaCha20HMACSHA256,
	}

	for _, suite := range suites {
		t.Run(suite.String(), func(t *testing.T) {
			sessKeys, err := DeriveSessionKeys(keys.PRK, suite, clientSalt, serverSalt)
			if err != nil {
				t.Fatalf("DeriveSessionKeys: %v", err)
			}
			client, err := NewSessionCodec(sessKeys, true)
			if err != nil {
				t.Fatalf("NewSessionCodec client: %v", err)
			}
			server, err := NewSessionCodec(sessKeys, false)
			if err != nil {
				t.Fatalf("NewSessionCodec server: %v", err)
			}

			// Test StreamID=0 and StreamID>0 across multiple frames including empty keepalive
			payloads := [][]byte{
				[]byte("hello-mux"),
				nil,
				bytes.Repeat([]byte("A"), 17*1024),
				bytes.Repeat([]byte("Z"), 64*1024),
			}
			for i, p := range payloads {
				slab := AcquireSlab(len(p))
				copy(slab.PayloadSlice(len(p)), p)
				frame, err := client.SealInPlace(slab, ModeStreamData, SessFlagFIN, uint32(i), len(p))
				if err != nil {
					slab.Release()
					t.Fatalf("SealInPlace %d: %v", i, err)
				}
				if len(frame) != SessionMinFrameSize+len(p) {
					slab.Release()
					t.Fatalf("frame len = %d, want %d", len(frame), SessionMinFrameSize+len(p))
				}
				wireCopy := append([]byte(nil), frame...)
				slab.Release()

				// Tampering header byte 0 must fail and NOT advance recv seq
				bad := append([]byte(nil), wireCopy...)
				bad[0] ^= 0x01
				if _, _, err := server.OpenInPlace(bad); !errors.Is(err, ErrAuthFailed) {
					t.Fatalf("expected ErrAuthFailed on tampered session header, got %v", err)
				}

				peekHdr, err := server.PeekRecvHeader(wireCopy[:SessionHeaderSize])
				if err != nil {
					t.Fatalf("PeekRecvHeader %d: %v", i, err)
				}
				if peekHdr.Mode != ModeStreamData || peekHdr.Flags != SessFlagFIN || peekHdr.StreamID != uint32(i) || int(peekHdr.PayloadLen) != len(p) {
					t.Fatalf("unexpected peeked session header: %+v", peekHdr)
				}

				hdr, plain, err := server.OpenInPlace(wireCopy)
				if err != nil {
					t.Fatalf("OpenInPlace %d: %v", i, err)
				}
				if hdr.Mode != ModeStreamData || hdr.Flags != SessFlagFIN || hdr.StreamID != uint32(i) {
					t.Fatalf("unexpected session header: %+v", hdr)
				}
				if !bytes.Equal(plain, p) {
					t.Fatalf("payload %d mismatch", i)
				}

				// Server -> client direction
				respWire, err := server.SealFrame(ModeUnaryRPC, SessFlagResponse, 0, []byte("pong"))
				if err != nil {
					t.Fatalf("server SealFrame: %v", err)
				}
				respHdr, respPlain, err := client.OpenFrame(respWire)
				if err != nil || respHdr.Mode != ModeUnaryRPC || respHdr.Flags != SessFlagResponse || string(respPlain) != "pong" {
					t.Fatalf("client OpenFrame: hdr=%+v plain=%q err=%v", respHdr, respPlain, err)
				}
			}

			if client.SendSeq() != uint64(len(payloads)) || server.RecvSeq() != uint64(len(payloads)) {
				t.Fatalf("unexpected seq counts: send=%d recv=%d", client.SendSeq(), server.RecvSeq())
			}

			// Out-of-order / skipped frame must fail authentication because implicit seq disagrees
			f1, _ := client.SealFrame(ModeStreamData, 0, 1, []byte("one"))
			f2, _ := client.SealFrame(ModeStreamData, 0, 1, []byte("two"))
			if _, _, err := server.OpenFrame(f2); !errors.Is(err, ErrAuthFailed) {
				t.Fatalf("expected ErrAuthFailed on out-of-order frame, got %v", err)
			}
			// Original f1 must still succeed because failed Open did not advance recvSeq
			if _, plain, err := server.OpenFrame(f1); err != nil || string(plain) != "one" {
				t.Fatalf("expected f1 to succeed after rejected f2, got %q %v", plain, err)
			}
			if _, plain, err := server.OpenFrame(f2); err != nil || string(plain) != "two" {
				t.Fatalf("expected f2 to succeed in order, got %q %v", plain, err)
			}
		})
	}
}

func TestReplayCacheRingEvictionAndConcurrency(t *testing.T) {
	rc := NewReplayCache()
	var first [NonceSize]byte
	for i := range ReplayRingSlots {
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
	var extra [NonceSize]byte
	extra[0] = 0xff
	if err := rc.CheckAndRecord(extra); err != nil {
		t.Fatalf("eviction insert failed: %v", err)
	}
	if err := rc.CheckAndRecord(first); err != nil {
		t.Fatalf("expected evicted slot to be accepted again, got %v", err)
	}

	rc2 := NewReplayCache()
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Go(func() {
			for i := range 64 {
				var n [NonceSize]byte
				n[0] = byte(g)
				n[1] = byte(i)
				_ = rc2.CheckAndRecord(n)
			}
		})
	}
	wg.Wait()
}

func TestDuplexUplinkHeaderOpaqueAndTamperRejection(t *testing.T) {
	keys, _ := testKeys(t)
	var chID [DuplexChannelIDSize]byte
	_, _ = rand.Read(chID[:])
	for _, suite := range allCipherSuites {
		t.Run(suite.String(), func(t *testing.T) {
			hdr1, err := PackDuplexUplinkHeader(keys, suite, chID, 42, 128)
			if err != nil {
				t.Fatalf("PackDuplexUplinkHeader: %v", err)
			}
			hdr2, err := PackDuplexUplinkHeader(keys, suite, chID, 42, 128)
			if err != nil {
				t.Fatalf("PackDuplexUplinkHeader second: %v", err)
			}
			if bytes.Equal(hdr1[:OuterNonceSize], hdr2[:OuterNonceSize]) || bytes.Equal(hdr1[OuterNonceSize:OuterNonceSize+16], hdr2[OuterNonceSize:OuterNonceSize+16]) {
				t.Fatal("duplicate duplex uplink header prefix")
			}
			wire := append(hdr1[:], make([]byte, 128)...)
			gotCh, gotSeq, gotSuite, err := UnpackDuplexUplinkHeader(keys, wire)
			if err != nil {
				t.Fatalf("UnpackDuplexUplinkHeader: %v", err)
			}
			if gotCh != chID || gotSeq != 42 || gotSuite != suite {
				t.Fatalf("mismatch: ch=%x seq=%d suite=%v", gotCh, gotSeq, gotSuite)
			}
			// Truncating frames breaks framesLen implicit AAD
			if _, _, _, err := UnpackDuplexUplinkHeader(keys, wire[:len(wire)-1]); !errors.Is(err, ErrAuthFailed) {
				t.Fatalf("expected ErrAuthFailed on length mismatch, got %v", err)
			}
			// Cross-domain confusion: stateless frame must NOT open as duplex uplink
			nonce, _ := MakeStatelessNonce(1800000000)
			ep := MakeEndpointID(keys.SiteBaseID, [WorkerSubIDSize]byte{})
			stateless, err := PackFrame(keys, Header{Mode: ModeUnaryRPC, CipherSuite: suite, EndpointID: ep, Nonce: nonce}, []byte("hello"))
			if err != nil {
				t.Fatalf("PackFrame: %v", err)
			}
			if _, _, _, err := UnpackDuplexUplinkHeader(keys, stateless); !errors.Is(err, ErrAuthFailed) {
				t.Fatalf("stateless frame wrongly accepted as duplex uplink: %v", err)
			}
		})
	}
}
