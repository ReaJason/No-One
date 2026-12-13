package nnep

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"strings"
	"testing"
)

// TestRFC8439ChaCha20OfficialVector verifies ChaCha20 against RFC 8439 Section 2.4.2.
func TestRFC8439ChaCha20OfficialVector(t *testing.T) {
	keyBytes, _ := hex.DecodeString("000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f")
	nonceBytes, _ := hex.DecodeString("000000000000004a00000000")
	plaintext := []byte("Ladies and Gentlemen of the class of '99: If I could offer you only one tip for the future, sunscreen would be it.")
	wantCT, _ := hex.DecodeString(
		"6e2e359a2568f98041ba0728dd0d6981" +
			"e97e7aec1d4360c20a27afccfd9fae0b" +
			"f91b65c5524733ab8f593dabcd62b357" +
			"1639d624e65152ab8f530c359f0861d8" +
			"07ca0dbf500d6a6156a38e088a22b65e" +
			"52bc514d16ccf806818ce91ab7793736" +
			"5af90bbf74a35be6b40b8eedf2785e42" +
			"874d")

	var key [KeySize]byte
	var nonce [NonceSize]byte
	copy(key[:], keyBytes)
	copy(nonce[:], nonceBytes)

	gotCT := ChaCha20XOR(key, 1, nonce, plaintext)
	if !bytes.Equal(gotCT, wantCT) {
		t.Fatalf("ChaCha20 ciphertext mismatch:\ngot:  %x\nwant: %x", gotCT, wantCT)
	}
	dec := ChaCha20XOR(key, 1, nonce, gotCT)
	if !bytes.Equal(dec, plaintext) {
		t.Fatalf("ChaCha20 decrypt mismatch")
	}
}

func TestKVRoundTripAndErrors(t *testing.T) {
	orig := map[string][]byte{
		"op":    []byte("echo"),
		"utf8":  []byte("无名 NoOne 极简 KV 🚀"),
		"bin":   {0xca, 0xfe, 0xba, 0xbe, 0x00, 0xff},
		"empty": {},
	}
	enc, err := EncodeKV(orig)
	if err != nil {
		t.Fatalf("EncodeKV: %v", err)
	}
	dec, err := DecodeKV(enc)
	if err != nil {
		t.Fatalf("DecodeKV: %v", err)
	}
	if len(dec) != len(orig) {
		t.Fatalf("len mismatch: got %d want %d", len(dec), len(orig))
	}
	for k, want := range orig {
		if !bytes.Equal(dec[k], want) {
			t.Fatalf("key %q mismatch: got %x want %x", k, dec[k], want)
		}
	}

	if _, err := DecodeKV(enc[:len(enc)-1]); err == nil {
		t.Fatal("expected error on truncated KV payload")
	}
	// Key exceeding uint16 max (65535B) must be rejected
	if _, err := EncodeKV(map[string][]byte{strings.Repeat("k", 65536): []byte("v")}); err == nil {
		t.Fatal("expected error on key > 65535 bytes")
	}
	// Malformed vLen claiming more bytes than present
	malformed := make([]byte, 2+1+4)
	binary.BigEndian.PutUint16(malformed[0:2], 1)
	malformed[2] = 'a'
	binary.BigEndian.PutUint32(malformed[3:7], 9999)
	if _, err := DecodeKV(malformed); err == nil {
		t.Fatal("expected error on malformed KV vLen exceeding payload")
	}
}

func TestEnvelopeRoundTripAndSecurity(t *testing.T) {
	psk := bytes.Repeat([]byte{0x5a}, KeySize)
	keys, err := DeriveKeys(psk)
	if err != nil {
		t.Fatalf("DeriveKeys: %v", err)
	}
	now := uint32(1796800000)

	wire, err := PackFrame(keys, false, map[string][]byte{
		"op":   []byte("echo"),
		"data": {0x01, 0x02, 0x03},
	}, now, nil)
	if err != nil {
		t.Fatalf("PackFrame: %v", err)
	}

	hdr, kv, err := UnpackFrame(keys, false, wire, now)
	if err != nil {
		t.Fatalf("UnpackFrame: %v", err)
	}
	if hdr.TimestampSec() != now || string(kv["op"]) != "echo" || !bytes.Equal(kv["data"], []byte{0x01, 0x02, 0x03}) {
		t.Fatalf("unexpected decoded frame: hdr=%+v kv=%v", hdr, kv)
	}

	// Direction reflection must fail
	if _, _, err := UnpackFrame(keys, true, wire, now); err == nil {
		t.Fatal("expected direction mismatch")
	}
	// Replay window check must fail (both past and future skew > 300s)
	if _, _, err := UnpackFrame(keys, false, wire, now+301); err == nil {
		t.Fatal("expected past replay window rejection")
	}
	if _, _, err := UnpackFrame(keys, false, wire, now-301); err == nil {
		t.Fatal("expected future replay window rejection")
	}
	// Frames shorter than HeaderSize + TagSize (31B) must fail
	if _, _, err := UnpackFrame(keys, false, wire[:HeaderSize+TagSize-1], now); err == nil {
		t.Fatal("expected short frame rejection")
	}
	// Invalid protocol version must fail
	badVer := append([]byte(nil), wire...)
	badVer[2] = 0x99
	if _, _, err := UnpackFrame(keys, false, badVer, now); err == nil {
		t.Fatal("expected invalid version rejection")
	}
	// Tampering any byte (header, ciphertext, or tag) must fail
	for _, idx := range []int{2, 8, HeaderSize, len(wire) - 1} {
		bad := append([]byte(nil), wire...)
		bad[idx] ^= 0x01
		if _, _, err := UnpackFrame(keys, false, bad, now); err == nil {
			t.Fatalf("expected failure when flipping byte %d", idx)
		}
	}
}
