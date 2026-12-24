package envelope

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"math/bits"
	"sync"
)

const (
	MinGzipBytes        = 1024
	GzipSavingsRatioNum = 85
	GzipSavingsRatioDen = 100
	gzipDistinctCutoff  = 136
)

var ErrGzipDecompressLimit = errors.New("envelope: decompressed payload exceeds limit")

type pooledGzipWriter struct {
	buf bytes.Buffer
	zw  *gzip.Writer
}

var gzipWriterPool = sync.Pool{
	New: func() any {
		p := &pooledGzipWriter{}
		zw, _ := gzip.NewWriterLevel(&p.buf, gzip.BestSpeed)
		p.zw = zw
		return p
	},
}

var gzipReaderPool sync.Pool

// LikelyCompressible performs a constant-time 256-byte distinct-symbol check to
// bypass compression on encrypted, compressed, or high-entropy random blocks.
func LikelyCompressible(b []byte) bool {
	if len(b) < MinGzipBytes {
		return false
	}
	var seen [4]uint64
	for i := range 128 {
		v := b[i]
		seen[v>>6] |= uint64(1) << (v & 63)
	}
	mid := (len(b) - 128) / 2
	for i := range 128 {
		v := b[mid+i]
		seen[v>>6] |= uint64(1) << (v & 63)
	}
	distinct := bits.OnesCount64(seen[0]) + bits.OnesCount64(seen[1]) + bits.OnesCount64(seen[2]) + bits.OnesCount64(seen[3])
	return distinct <= gzipDistinctCutoff
}

// TryCompressGzip compresses plain with gzip.BestSpeed and returns the compressed bytes
// only when the output achieves at least 15% size reduction.
func TryCompressGzip(plain []byte) ([]byte, bool) {
	if len(plain) < MinGzipBytes {
		return nil, false
	}
	maxWanted := (len(plain) * GzipSavingsRatioNum) / GzipSavingsRatioDen
	pw, okPool := gzipWriterPool.Get().(*pooledGzipWriter)
	if !okPool || pw == nil {
		zw, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
		pw = &pooledGzipWriter{zw: zw}
	}
	pw.buf.Reset()
	pw.zw.Reset(&pw.buf)
	_, err := pw.zw.Write(plain)
	if err == nil {
		err = pw.zw.Close()
	}
	var out []byte
	ok := false
	if err == nil && pw.buf.Len() > 0 && pw.buf.Len() <= maxWanted {
		out = append([]byte(nil), pw.buf.Bytes()...)
		ok = true
	}
	if pw.buf.Cap() <= 256*1024 {
		pw.buf.Reset()
		gzipWriterPool.Put(pw)
	}
	return out, ok
}

// TryCompressGzipAdaptive runs LikelyCompressible before attempting BestSpeed compression.
func TryCompressGzipAdaptive(plain []byte) ([]byte, bool) {
	if !LikelyCompressible(plain) {
		return nil, false
	}
	return TryCompressGzip(plain)
}

// DecompressGzipLimited inflates a gzip payload while strictly bounding output to maxBytes.
func DecompressGzipLimited(compressed []byte, maxBytes int) ([]byte, error) {
	if maxBytes <= 0 {
		maxBytes = MaxFramePayloadBytes
	}
	br := bytes.NewReader(compressed)
	var (
		zr  *gzip.Reader
		err error
	)
	if cached, okCached := gzipReaderPool.Get().(*gzip.Reader); okCached && cached != nil {
		zr = cached
		err = zr.Reset(br)
	} else {
		zr, err = gzip.NewReader(br)
	}
	if err != nil {
		return nil, err
	}

	limited := io.LimitReader(zr, int64(maxBytes)+1)
	out, readErr := io.ReadAll(limited)
	closeErr := zr.Close()
	if readErr == nil && closeErr == nil {
		gzipReaderPool.Put(zr)
	}
	if readErr != nil {
		return nil, readErr
	}
	if len(out) > maxBytes {
		return nil, ErrGzipDecompressLimit
	}
	if closeErr != nil {
		return nil, closeErr
	}
	return out, nil
}
