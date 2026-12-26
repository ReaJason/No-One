package envelope

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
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
	maxPooledGzipBufCap = 256 * 1024
)

var (
	ErrGzipDecompressLimit = errors.New("envelope: decompressed payload exceeds limit")
	errGzipTooLarge        = errors.New("envelope: compressed payload exceeds savings threshold")
)

type limitedSliceWriter struct {
	dst []byte
	n   int
}

func (w *limitedSliceWriter) Write(p []byte) (int, error) {
	if len(p) > len(w.dst)-w.n {
		return 0, errGzipTooLarge
	}
	copy(w.dst[w.n:], p)
	w.n += len(p)
	return len(p), nil
}

type pooledGzipWriter struct {
	buf bytes.Buffer
	sw  limitedSliceWriter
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

type pooledGzipReader struct {
	br bytes.Reader
	zr *gzip.Reader
}

var gzipReaderPool sync.Pool

func acquireGzipWriter() *pooledGzipWriter {
	pw, ok := gzipWriterPool.Get().(*pooledGzipWriter)
	if !ok || pw == nil {
		zw, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
		pw = &pooledGzipWriter{zw: zw}
	}
	return pw
}

func releaseGzipWriter(pw *pooledGzipWriter) {
	pw.sw.dst = nil
	pw.sw.n = 0
	if pw.buf.Cap() <= maxPooledGzipBufCap {
		pw.buf.Reset()
		gzipWriterPool.Put(pw)
	}
}

func acquireGzipReader(compressed []byte) (*pooledGzipReader, error) {
	var (
		pr  *pooledGzipReader
		err error
	)
	if cached, ok := gzipReaderPool.Get().(*pooledGzipReader); ok && cached != nil {
		pr = cached
		pr.br.Reset(compressed)
		err = pr.zr.Reset(&pr.br)
	} else {
		pr = &pooledGzipReader{}
		pr.br.Reset(compressed)
		pr.zr, err = gzip.NewReader(&pr.br)
	}
	if err != nil {
		pr.br.Reset(nil)
		return nil, err
	}
	return pr, nil
}

func releaseGzipReader(pr *pooledGzipReader) {
	pr.br.Reset(nil)
	gzipReaderPool.Put(pr)
}

func gzipInitialCap(compressed []byte, maxBytes int) int {
	capLimit := min(maxBytes, SlabLargePayload)
	if len(compressed) >= 18 {
		isize := binary.LittleEndian.Uint32(compressed[len(compressed)-4:])
		if isize > 0 {
			if uint64(isize) >= uint64(capLimit) {
				return capLimit
			}
			return int(isize)
		}
	}
	hint := max(len(compressed)*2, 512)
	return min(hint, capLimit)
}

func nextDecompressSlabCap(curCap, maxBytes int) int {
	var nextCap int
	switch {
	case curCap < SlabMediumPayload:
		nextCap = SlabMediumPayload
	case curCap < SlabLargePayload:
		nextCap = SlabLargePayload
	default:
		nextCap = curCap * 2
	}
	if nextCap > maxBytes || nextCap <= curCap {
		return maxBytes
	}
	return nextCap
}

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
	pw := acquireGzipWriter()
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
	releaseGzipWriter(pw)
	return out, ok
}

// TryCompressGzipAdaptive runs LikelyCompressible before attempting BestSpeed compression.
func TryCompressGzipAdaptive(plain []byte) ([]byte, bool) {
	if !LikelyCompressible(plain) {
		return nil, false
	}
	return TryCompressGzip(plain)
}

// TryCompressGzipSlab compresses plain with gzip.BestSpeed directly into a pooled Slab
// and returns the slab and compressed length only when output achieves at least 15% size
// reduction. When ok is false, no slab is returned and the caller need not release anything.
func TryCompressGzipSlab(plain []byte) (*Slab, int, bool) {
	if len(plain) < MinGzipBytes {
		return nil, 0, false
	}
	maxWanted := (len(plain) * GzipSavingsRatioNum) / GzipSavingsRatioDen
	if maxWanted <= 0 {
		return nil, 0, false
	}
	slab := AcquireSlab(maxWanted)
	pw := acquireGzipWriter()
	pw.sw.dst = slab.PayloadSlice(maxWanted)
	pw.sw.n = 0
	pw.zw.Reset(&pw.sw)
	_, err := pw.zw.Write(plain)
	if err == nil {
		err = pw.zw.Close()
	}
	n := pw.sw.n
	if err == nil || errors.Is(err, errGzipTooLarge) {
		releaseGzipWriter(pw)
	} else {
		pw.sw.dst = nil
		pw.sw.n = 0
	}
	if err == nil && n > 0 && n <= maxWanted {
		return slab, n, true
	}
	slab.Release()
	return nil, 0, false
}

// TryCompressGzipAdaptiveSlab runs LikelyCompressible before attempting BestSpeed slab compression.
func TryCompressGzipAdaptiveSlab(plain []byte) (*Slab, int, bool) {
	if !LikelyCompressible(plain) {
		return nil, 0, false
	}
	return TryCompressGzipSlab(plain)
}

// DecompressGzipSlabLimited inflates a gzip payload directly into a pooled Slab while
// strictly bounding output to maxBytes. On error or empty output, any acquired slab is
// released and nil is returned.
func DecompressGzipSlabLimited(compressed []byte, maxBytes int) (*Slab, []byte, error) {
	if maxBytes <= 0 {
		maxBytes = MaxFramePayloadBytes
	}
	pr, err := acquireGzipReader(compressed)
	if err != nil {
		return nil, nil, err
	}

	slab := AcquireSlab(gzipInitialCap(compressed, maxBytes))
	dst := slab.PayloadSlice(min(slab.PayloadCap(), maxBytes))
	var (
		n       int
		readErr error
		probe   [1]byte
	)
	for {
		if n < len(dst) {
			rn, rErr := pr.zr.Read(dst[n:])
			n += rn
			if rErr == io.EOF {
				break
			}
			if rErr != nil {
				readErr = rErr
				break
			}
			continue
		}

		pn, pErr := pr.zr.Read(probe[:])
		if pn > 0 {
			if n >= maxBytes {
				readErr = ErrGzipDecompressLimit
				break
			}
			nextCap := nextDecompressSlabCap(len(dst), maxBytes)
			nextSlab := AcquireSlab(nextCap)
			nextDst := nextSlab.PayloadSlice(min(nextSlab.PayloadCap(), maxBytes))
			copy(nextDst, dst[:n])
			nextDst[n] = probe[0]
			n++
			slab.Release()
			slab = nextSlab
			dst = nextDst
		}
		if pErr == io.EOF {
			break
		}
		if pErr != nil {
			readErr = pErr
			break
		}
	}

	closeErr := pr.zr.Close()
	if (readErr == nil || errors.Is(readErr, ErrGzipDecompressLimit)) && closeErr == nil {
		releaseGzipReader(pr)
	} else {
		pr.br.Reset(nil)
	}
	if readErr != nil {
		slab.Release()
		return nil, nil, readErr
	}
	if closeErr != nil {
		slab.Release()
		return nil, nil, closeErr
	}
	if n == 0 {
		slab.Release()
		return nil, nil, nil
	}
	return slab, dst[:n], nil
}

// DecompressGzipLimited inflates a gzip payload while strictly bounding output to maxBytes.
func DecompressGzipLimited(compressed []byte, maxBytes int) ([]byte, error) {
	if maxBytes <= 0 {
		maxBytes = MaxFramePayloadBytes
	}
	pr, err := acquireGzipReader(compressed)
	if err != nil {
		return nil, err
	}

	out := make([]byte, gzipInitialCap(compressed, maxBytes))
	var (
		n       int
		readErr error
		probe   [1]byte
	)
	for {
		if n < len(out) {
			rn, rErr := pr.zr.Read(out[n:])
			n += rn
			if rErr == io.EOF {
				break
			}
			if rErr != nil {
				readErr = rErr
				break
			}
			continue
		}

		pn, pErr := pr.zr.Read(probe[:])
		if pn > 0 {
			if n >= maxBytes {
				readErr = ErrGzipDecompressLimit
				break
			}
			nextCap := len(out) * 2
			if nextCap < 1024 {
				nextCap = 1024
			}
			if nextCap > maxBytes || nextCap <= len(out) {
				nextCap = maxBytes
			}
			nextOut := make([]byte, nextCap)
			copy(nextOut, out[:n])
			nextOut[n] = probe[0]
			n++
			out = nextOut
		}
		if pErr == io.EOF {
			break
		}
		if pErr != nil {
			readErr = pErr
			break
		}
	}

	closeErr := pr.zr.Close()
	if (readErr == nil || errors.Is(readErr, ErrGzipDecompressLimit)) && closeErr == nil {
		releaseGzipReader(pr)
	} else {
		pr.br.Reset(nil)
	}
	if readErr != nil {
		return nil, readErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	return out[:n], nil
}
