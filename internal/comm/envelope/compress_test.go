package envelope

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"testing"
)

func makeCompressiblePayload(size int) []byte {
	pattern := []byte(`{"id":1024,"status":"ok","service":"nnep4","tags":["alpha","beta","gamma"]}` + "\n")
	buf := bytes.Repeat(pattern, (size/len(pattern))+1)
	return buf[:size]
}

func makeHighEntropyPayload(size int) []byte {
	out := make([]byte, size)
	var x uint64 = 0x9e3779b97f4a7c15
	for i := range out {
		x ^= x << 13
		x ^= x >> 7
		x ^= x << 17
		out[i] = byte(x)
	}
	return out
}

func makeRawGzip(t *testing.T, chunks ...[]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	for _, chunk := range chunks {
		zw, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
		if err != nil {
			t.Fatalf("gzip.NewWriterLevel: %v", err)
		}
		if len(chunk) > 0 {
			if _, err := zw.Write(chunk); err != nil {
				t.Fatalf("gzip write: %v", err)
			}
		}
		if err := zw.Close(); err != nil {
			t.Fatalf("gzip close: %v", err)
		}
	}
	return buf.Bytes()
}

func TestCompressGzipSlabRoundTripEquivalence(t *testing.T) {
	sizes := []int{
		MinGzipBytes,
		4 * 1024,
		16 * 1024,
		64 * 1024,
		96 * 1024, // exceeds SlabLargePayload (tier-0 slab)
	}

	for _, sz := range sizes {
		plain := makeCompressiblePayload(sz)

		compSlice, okSlice := TryCompressGzipAdaptive(plain)
		if !okSlice {
			t.Fatalf("size=%d: TryCompressGzipAdaptive returned ok=false", sz)
		}

		compSlab, compLen, okSlab := TryCompressGzipAdaptiveSlab(plain)
		if !okSlab || compSlab == nil {
			t.Fatalf("size=%d: TryCompressGzipAdaptiveSlab returned ok=%v slab=%v", sz, okSlab, compSlab)
		}
		if compSlab.refs.Load() != 1 {
			t.Fatalf("size=%d: compSlab refs=%d, want 1", sz, compSlab.refs.Load())
		}
		gotComp := compSlab.PayloadSlice(compLen)
		if !bytes.Equal(gotComp, compSlice) {
			compSlab.Release()
			t.Fatalf("size=%d: slab compressed bytes differ from slice compressed bytes (len %d vs %d)", sz, len(gotComp), len(compSlice))
		}

		decompSlice, err := DecompressGzipLimited(gotComp, sz)
		if err != nil {
			compSlab.Release()
			t.Fatalf("size=%d: DecompressGzipLimited: %v", sz, err)
		}
		if !bytes.Equal(decompSlice, plain) {
			compSlab.Release()
			t.Fatalf("size=%d: DecompressGzipLimited payload mismatch", sz)
		}

		decompSlab, decompData, err := DecompressGzipSlabLimited(gotComp, sz)
		if err != nil {
			compSlab.Release()
			t.Fatalf("size=%d: DecompressGzipSlabLimited: %v", sz, err)
		}
		if decompSlab == nil {
			compSlab.Release()
			t.Fatalf("size=%d: expected non-nil decompSlab", sz)
		}
		if decompSlab.refs.Load() != 1 {
			compSlab.Release()
			decompSlab.Release()
			t.Fatalf("size=%d: decompSlab refs=%d, want 1", sz, decompSlab.refs.Load())
		}
		if !bytes.Equal(decompData, plain) {
			compSlab.Release()
			decompSlab.Release()
			t.Fatalf("size=%d: DecompressGzipSlabLimited payload mismatch", sz)
		}

		compSlab.Release()
		decompSlab.Release()
	}
}

func TestCompressGzipSlabRejectionPaths(t *testing.T) {
	// Below MinGzipBytes.
	for _, sz := range []int{0, 1, 512, MinGzipBytes - 1} {
		plain := bytes.Repeat([]byte("a"), sz)
		if slab, n, ok := TryCompressGzipSlab(plain); ok || slab != nil || n != 0 {
			t.Fatalf("size=%d: expected rejection, got slab=%v n=%d ok=%v", sz, slab, n, ok)
		}
		if slab, n, ok := TryCompressGzipAdaptiveSlab(plain); ok || slab != nil || n != 0 {
			t.Fatalf("size=%d: expected adaptive rejection, got slab=%v n=%d ok=%v", sz, slab, n, ok)
		}
	}

	// High-entropy incompressible payload: rejected by LikelyCompressible and by savings threshold.
	incompressible := makeHighEntropyPayload(16 * 1024)
	if slab, n, ok := TryCompressGzipAdaptiveSlab(incompressible); ok || slab != nil || n != 0 {
		t.Fatalf("expected adaptive rejection for high-entropy payload, got slab=%v n=%d ok=%v", slab, n, ok)
	}
	if slab, n, ok := TryCompressGzipSlab(incompressible); ok || slab != nil || n != 0 {
		t.Fatalf("expected direct rejection for high-entropy payload, got slab=%v n=%d ok=%v", slab, n, ok)
	}

	// Spoofed low-entropy prefix+middle (passes LikelyCompressible) with incompressible bulk
	// so TryCompressGzipAdaptiveSlab enters TryCompressGzipSlab and hits errGzipTooLarge.
	tricky := makeHighEntropyPayload(16 * 1024)
	clear(tricky[:128])
	mid := (len(tricky) - 128) / 2
	clear(tricky[mid : mid+128])
	if !LikelyCompressible(tricky) {
		t.Fatal("expected tricky payload to pass LikelyCompressible")
	}
	if slab, n, ok := TryCompressGzipAdaptiveSlab(tricky); ok || slab != nil || n != 0 {
		t.Fatalf("expected savings-threshold rejection for tricky payload, got slab=%v n=%d ok=%v", slab, n, ok)
	}

	// Verify gzipWriterPool remains healthy after errGzipTooLarge rejections.
	good := makeCompressiblePayload(8 * 1024)
	slab, n, ok := TryCompressGzipAdaptiveSlab(good)
	if !ok || slab == nil || n == 0 {
		t.Fatalf("expected compression to succeed after prior rejection, got slab=%v n=%d ok=%v", slab, n, ok)
	}
	got, err := DecompressGzipLimited(slab.PayloadSlice(n), len(good))
	slab.Release()
	if err != nil || !bytes.Equal(got, good) {
		t.Fatalf("post-rejection round-trip failed: err=%v", err)
	}
}

func TestDecompressGzipSlabAndSliceEdgeCases(t *testing.T) {
	// 1. Empty gzip payload.
	emptyGzip := makeRawGzip(t, nil)
	slab, data, err := DecompressGzipSlabLimited(emptyGzip, 1024)
	if err != nil || slab != nil || len(data) != 0 {
		t.Fatalf("empty gzip slab: got slab=%v len=%d err=%v, want nil, 0, nil", slab, len(data), err)
	}
	sliceData, err := DecompressGzipLimited(emptyGzip, 1024)
	if err != nil || len(sliceData) != 0 {
		t.Fatalf("empty gzip slice: got len=%d err=%v, want 0, nil", len(sliceData), err)
	}

	// 2. Exact limit vs 1-byte overflow.
	plain := makeCompressiblePayload(12 * 1024)
	comp := makeRawGzip(t, plain)

	slab, data, err = DecompressGzipSlabLimited(comp, len(plain))
	if err != nil || slab == nil || !bytes.Equal(data, plain) {
		t.Fatalf("exact-limit slab decompress failed: slab=%v err=%v", slab, err)
	}
	slab.Release()

	slab, data, err = DecompressGzipSlabLimited(comp, len(plain)-1)
	if !errors.Is(err, ErrGzipDecompressLimit) || slab != nil || data != nil {
		t.Fatalf("overflow slab decompress: got slab=%v data=%v err=%v, want nil, nil, ErrGzipDecompressLimit", slab, data, err)
	}

	if _, err := DecompressGzipLimited(comp, len(plain)-1); !errors.Is(err, ErrGzipDecompressLimit) {
		t.Fatalf("overflow slice decompress: got err=%v, want ErrGzipDecompressLimit", err)
	}

	// 3. Multi-member gzip stream crossing slab tiers (4 KiB -> 16 KiB -> 64 KiB).
	// Last member ISIZE is small (1024), forcing slab promotion during read.
	part1 := makeCompressiblePayload(16 * 1024)
	part2 := makeCompressiblePayload(8 * 1024)
	part3 := makeCompressiblePayload(1024)
	multiExpected := append(append(append([]byte(nil), part1...), part2...), part3...)
	multiComp := makeRawGzip(t, part1, part2, part3)

	slab, data, err = DecompressGzipSlabLimited(multiComp, len(multiExpected))
	if err != nil || slab == nil || !bytes.Equal(data, multiExpected) {
		t.Fatalf("multi-member slab decompress failed: slab=%v len=%d want=%d err=%v", slab, len(data), len(multiExpected), err)
	}
	slab.Release()

	sliceData, err = DecompressGzipLimited(multiComp, len(multiExpected))
	if err != nil || !bytes.Equal(sliceData, multiExpected) {
		t.Fatalf("multi-member slice decompress failed: len=%d want=%d err=%v", len(sliceData), len(multiExpected), err)
	}

	slab, data, err = DecompressGzipSlabLimited(multiComp, len(multiExpected)-1)
	if !errors.Is(err, ErrGzipDecompressLimit) || slab != nil || data != nil {
		t.Fatalf("multi-member overflow slab: got slab=%v err=%v, want ErrGzipDecompressLimit", slab, err)
	}

	// 4. Spoofed huge ISIZE trailer must not allocate huge buffers and must fail checksum cleanly.
	spoofed := append([]byte(nil), makeRawGzip(t, makeCompressiblePayload(2048))...)
	binary.LittleEndian.PutUint32(spoofed[len(spoofed)-4:], 0xFFFFFFFF)
	slab, data, err = DecompressGzipSlabLimited(spoofed, MaxFramePayloadBytes)
	if err == nil || slab != nil || data != nil {
		t.Fatalf("spoofed ISIZE slab: expected error and nil slab, got slab=%v err=%v", slab, err)
	}
	if _, err := DecompressGzipLimited(spoofed, MaxFramePayloadBytes); err == nil {
		t.Fatal("spoofed ISIZE slice: expected error")
	}

	// 5. Invalid header and truncated stream.
	if slab, data, err := DecompressGzipSlabLimited([]byte("not-gzip-data"), 1024); err == nil || slab != nil || data != nil {
		t.Fatalf("invalid header slab: got slab=%v err=%v", slab, err)
	}
	if slab, data, err := DecompressGzipSlabLimited(comp[:len(comp)/2], len(plain)); err == nil || slab != nil || data != nil {
		t.Fatalf("truncated stream slab: got slab=%v err=%v", slab, err)
	}

	// 6. Default maxBytes when <= 0.
	slab, data, err = DecompressGzipSlabLimited(comp, 0)
	if err != nil || slab == nil || !bytes.Equal(data, plain) {
		t.Fatalf("default maxBytes slab failed: slab=%v err=%v", slab, err)
	}
	slab.Release()
}

func TestCompressDecompressSlabAllocations(t *testing.T) {
	if raceDetectorEnabled {
		t.Skip("sync.Pool randomly drops entries under -race")
	}
	plain := makeCompressiblePayload(16 * 1024)

	// Warm pools.
	compSlab, compLen, ok := TryCompressGzipAdaptiveSlab(plain)
	if !ok || compSlab == nil {
		t.Fatal("warmup compression failed")
	}
	compCopy := append([]byte(nil), compSlab.PayloadSlice(compLen)...)
	compSlab.Release()

	decompSlab, decompData, err := DecompressGzipSlabLimited(compCopy, len(plain))
	if err != nil || decompSlab == nil || !bytes.Equal(decompData, plain) {
		t.Fatalf("warmup decompression failed: err=%v", err)
	}
	decompSlab.Release()

	compAllocs := testing.AllocsPerRun(100, func() {
		s, n, ok := TryCompressGzipAdaptiveSlab(plain)
		if !ok || s == nil || n == 0 {
			t.Fatal("unexpected compression failure")
		}
		s.Release()
	})
	if compAllocs > 1 {
		t.Fatalf("TryCompressGzipAdaptiveSlab allocs/op = %.1f, want <= 1", compAllocs)
	}

	decompAllocs := testing.AllocsPerRun(100, func() {
		s, d, err := DecompressGzipSlabLimited(compCopy, len(plain))
		if err != nil || s == nil || len(d) != len(plain) {
			t.Fatalf("unexpected decompression failure: err=%v len=%d", err, len(d))
		}
		s.Release()
	})
	if decompAllocs > 1 {
		t.Fatalf("DecompressGzipSlabLimited allocs/op = %.1f, want <= 1", decompAllocs)
	}
}
