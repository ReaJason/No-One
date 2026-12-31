package envelope

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"math"
	"testing"
)

func shannonEntropy(data []byte) float64 {
	if len(data) == 0 {
		return 0
	}
	var counts [256]int
	for _, b := range data {
		counts[b]++
	}
	n := float64(len(data))
	h := 0.0
	for _, c := range &counts {
		if c == 0 {
			continue
		}
		p := float64(c) / n
		h -= p * math.Log2(p)
	}
	return h
}

func assertNoFixedBytePositions(t *testing.T, label string, samples [][]byte) {
	t.Helper()
	if len(samples) < 16 {
		t.Fatalf("%s: need at least 16 samples", label)
	}
	minLen := len(samples[0])
	for _, s := range samples {
		if len(s) < minLen {
			minLen = len(s)
		}
	}
	for pos := range minLen {
		first := samples[0][pos]
		allSame := true
		for _, s := range samples[1:] {
			if s[pos] != first {
				allSame = false
				break
			}
		}
		if allSame {
			t.Fatalf("%s: wire byte offset %d is constant 0x%02x across %d samples", label, pos, first, len(samples))
		}
	}
}

func TestRandomByteStreamAllWireLayers(t *testing.T) {
	psk := bytes.Repeat([]byte{0x5A}, KeySize)
	siteBaseID, err := DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := DeriveKeys(psk, siteBaseID)
	if err != nil {
		t.Fatal(err)
	}

	const sampleCount = 64
	fixedPlain := bytes.Repeat([]byte("IDENTICAL-PLAINTEXT-"), 8)
	var fixedNonce [NonceSize]byte
	binary.BigEndian.PutUint32(fixedNonce[:4], 1735689600)
	var fixedTrace [TraceIDSize]byte
	copy(fixedTrace[:], "trace-fixed!")

	// Layer 1: Stateless frames across all 4 suites (even with identical inner nonce, trace, and plaintext)
	for _, suite := range allCipherSuites {
		var samples [][]byte
		var stream []byte
		for range sampleCount {
			wire, err := PackFrame(keys, Header{
				Mode:        ModeUnaryRPC,
				CipherSuite: suite,
				EndpointID:  MakeEndpointID(siteBaseID, [WorkerSubIDSize]byte{}),
				Nonce:       fixedNonce,
				TraceID:     fixedTrace,
			}, fixedPlain)
			if err != nil {
				t.Fatalf("suite 0x%02x PackFrame: %v", uint8(suite), err)
			}
			samples = append(samples, wire)
			stream = append(stream, wire...)
		}
		assertNoFixedBytePositions(t, "stateless-suite-"+string(rune('0'+suite)), samples)
		if ent := shannonEntropy(stream); ent < 7.85 {
			t.Fatalf("stateless suite 0x%02x entropy = %.4f, want >= 7.85", uint8(suite), ent)
		}
	}

	// Layer 2: Stateful session frames across all 4 suites (identical header fields + identical plaintext across seq 0..N)
	for _, suite := range allCipherSuites {
		var cSalt, sSalt [SessionSaltSize]byte
		_, _ = rand.Read(cSalt[:])
		_, _ = rand.Read(sSalt[:])
		sk, err := DeriveSessionKeys(keys.PRK, suite, cSalt, sSalt)
		if err != nil {
			t.Fatal(err)
		}
		sc, err := NewSessionCodec(sk, true)
		if err != nil {
			t.Fatal(err)
		}
		var samples [][]byte
		var stream []byte
		for range sampleCount {
			wire, err := sc.SealFrame(ModeStreamData, 0, 1, fixedPlain)
			if err != nil {
				t.Fatalf("stateful suite 0x%02x SealFrame: %v", uint8(suite), err)
			}
			samples = append(samples, wire)
			stream = append(stream, wire...)
		}
		assertNoFixedBytePositions(t, "stateful-suite-"+string(rune('0'+suite)), samples)
		if ent := shannonEntropy(stream); ent < 7.85 {
			t.Fatalf("stateful suite 0x%02x entropy = %.4f, want >= 7.85", uint8(suite), ent)
		}
	}

	// Layer 3: HTTPDuplex binary uplink batch headers across all 4 suites (identical channelID, batchSeq=0, framesLen=0)
	var fixedChannel [DuplexChannelIDSize]byte
	_, _ = rand.Read(fixedChannel[:])
	for _, suite := range allCipherSuites {
		var samples [][]byte
		var stream []byte
		for range sampleCount {
			hdr52, err := PackDuplexUplinkHeader(keys, suite, fixedChannel, 0, 0)
			if err != nil {
				t.Fatalf("duplex uplink suite 0x%02x: %v", uint8(suite), err)
			}
			b := append([]byte(nil), hdr52[:]...)
			samples = append(samples, b)
			stream = append(stream, b...)
		}
		assertNoFixedBytePositions(t, "duplex-uplink-suite-"+string(rune('0'+suite)), samples)
		if ent := shannonEntropy(stream); ent < 7.75 {
			t.Fatalf("duplex uplink suite 0x%02x entropy = %.4f, want >= 7.75", uint8(suite), ent)
		}
	}

	// Layer 4: HTTPDuplex raw binary downlink 4B masked init length prefix (identical initLen across distinct clientSalts)
	var prefixSamples [][]byte
	var prefixStream []byte
	const fixedInitLen = uint32(160)
	for range sampleCount {
		var cSalt [SessionSaltSize]byte
		_, _ = rand.Read(cSalt[:])
		mask := DeriveDuplexInitLenMask(keys.PRK, cSalt)
		var wire4 [4]byte
		binary.BigEndian.PutUint32(wire4[:], fixedInitLen)
		for i := range 4 {
			wire4[i] ^= mask[i]
		}
		b := append([]byte(nil), wire4[:]...)
		prefixSamples = append(prefixSamples, b)
		prefixStream = append(prefixStream, b...)
	}
	assertNoFixedBytePositions(t, "duplex-downlink-initlen", prefixSamples)
	if ent := shannonEntropy(prefixStream); ent < 7.0 {
		t.Fatalf("duplex downlink initlen prefix entropy = %.4f, want >= 7.0", ent)
	}
}
