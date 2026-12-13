package nnep

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	HeaderSize   = 15 // Magic(2) + Ver/Flags(1) + Nonce(12)
	MinFrameSize = HeaderSize + TagSize
	ProtocolVer  = 1

	FlagResponse  = 0x01
	FlagBootstrap = 0x02
	MaxSkewSec    = 300
)

var (
	ErrTruncatedFrame      = errors.New("nnep: frame shorter than 31 bytes")
	ErrMagicMismatch       = errors.New("nnep: magic mismatch")
	ErrVersionMismatch     = errors.New("nnep: unsupported protocol version")
	ErrDirection           = errors.New("nnep: unexpected direction flag")
	ErrUnexpectedBootstrap = errors.New("nnep: unexpected bootstrap frame")
	ErrTimestampSkew       = errors.New("nnep: timestamp outside replay window")
)

// Header represents the 15-byte NNEP binary frame header.
type Header struct {
	Magic   [MagicSize]byte
	Version uint8
	Flags   uint8
	Nonce   [NonceSize]byte // Nonce[0..3] = Unix seconds (BE), Nonce[4..11] = random
}

// TimestampSec returns the big-endian Unix timestamp embedded in Nonce[0..3].
func (h Header) TimestampSec() uint32 {
	return binary.BigEndian.Uint32(h.Nonce[0:4])
}

// Encode serializes Header into 15 bytes.
func (h Header) Encode() [HeaderSize]byte {
	var b [HeaderSize]byte
	b[0] = h.Magic[0]
	b[1] = h.Magic[1]
	b[2] = ((h.Version & 0x0f) << 4) | (h.Flags & 0x0f)
	copy(b[3:15], h.Nonce[:])
	return b
}

// MakeNonce creates a 12-byte Nonce with unixSec in the first 4 bytes and 8 CSPRNG bytes.
func MakeNonce(unixSec uint32) ([NonceSize]byte, error) {
	var n [NonceSize]byte
	binary.BigEndian.PutUint32(n[0:4], unixSec)
	if _, err := rand.Read(n[4:12]); err != nil {
		return n, err
	}
	return n, nil
}

// PackFrame encodes and authenticates a KV payload into a wire frame.
// If fixedNonce is nil, a fresh nonce is generated from nowUnix.
func PackFrame(keys DerivedKeys, isResponse bool, payload map[string][]byte, nowUnix uint32, fixedNonce *[NonceSize]byte) ([]byte, error) {
	plain, err := EncodeKV(payload)
	if err != nil {
		return nil, err
	}
	var nonce [NonceSize]byte
	if fixedNonce != nil {
		nonce = *fixedNonce
	} else {
		nonce, err = MakeNonce(nowUnix)
		if err != nil {
			return nil, err
		}
	}
	flags := uint8(0)
	if isResponse {
		flags = FlagResponse
	}
	hdr := Header{
		Magic:   keys.Magic,
		Version: ProtocolVer,
		Flags:   flags,
		Nonce:   nonce,
	}
	hdrBytes := hdr.Encode()
	ct := ChaCha20XOR(keys.EncKey, 1, nonce, plain)
	tag := ComputeTag(keys.MacKey, hdrBytes[:], ct)

	wire := make([]byte, HeaderSize+len(ct)+TagSize)
	copy(wire[0:HeaderSize], hdrBytes[:])
	copy(wire[HeaderSize:HeaderSize+len(ct)], ct)
	copy(wire[HeaderSize+len(ct):], tag[:])
	return wire, nil
}

// UnpackFrame validates header, replay window (when nowUnix > 0), and HMAC tag, then decrypts and decodes the KV payload.
func UnpackFrame(keys DerivedKeys, expectResponse bool, wire []byte, nowUnix uint32) (Header, map[string][]byte, error) {
	var hdr Header
	if len(wire) < MinFrameSize {
		return hdr, nil, ErrTruncatedFrame
	}
	copy(hdr.Magic[:], wire[0:2])
	if hdr.Magic != keys.Magic {
		return hdr, nil, ErrMagicMismatch
	}
	hdr.Version = (wire[2] >> 4) & 0x0f
	hdr.Flags = wire[2] & 0x0f
	if hdr.Version != ProtocolVer {
		return hdr, nil, ErrVersionMismatch
	}
	if (hdr.Flags & FlagBootstrap) != 0 {
		return hdr, nil, ErrUnexpectedBootstrap
	}
	isResp := (hdr.Flags & FlagResponse) != 0
	if isResp != expectResponse {
		return hdr, nil, ErrDirection
	}
	copy(hdr.Nonce[:], wire[3:15])

	if nowUnix > 0 {
		ts := hdr.TimestampSec()
		var diff uint32
		if nowUnix >= ts {
			diff = nowUnix - ts
		} else {
			diff = ts - nowUnix
		}
		if diff > MaxSkewSec {
			return hdr, nil, fmt.Errorf("%w: skew=%ds", ErrTimestampSkew, diff)
		}
	}

	ctEnd := len(wire) - TagSize
	ct := wire[HeaderSize:ctEnd]
	gotTag := wire[ctEnd:]
	wantTag := ComputeTag(keys.MacKey, wire[:HeaderSize], ct)
	if !VerifyTag(gotTag, wantTag) {
		return hdr, nil, ErrAuthFailed
	}

	plain := ChaCha20XOR(keys.EncKey, 1, hdr.Nonce, ct)
	kv, err := DecodeKV(plain)
	if err != nil {
		return hdr, nil, err
	}
	return hdr, kv, nil
}
