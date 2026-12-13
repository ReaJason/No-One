package nnep

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"math/bits"
)

const (
	KeySize   = 32
	NonceSize = 12
	TagSize   = 16
	MagicSize = 2
)

var (
	ErrAuthFailed   = errors.New("nnep: authentication failed")
	ErrInvalidKey   = errors.New("nnep: key must be 32 bytes")
	ErrInvalidNonce = errors.New("nnep: nonce must be 12 bytes")
)

// DerivedKeys holds the static keys derived once from a 32-byte PSK.
type DerivedKeys struct {
	Magic  [MagicSize]byte
	EncKey [KeySize]byte
	MacKey [KeySize]byte
}

// DeriveKeys derives Magic, EncKey, and MacKey from a 32-byte PSK.
func DeriveKeys(psk []byte) (DerivedKeys, error) {
	var out DerivedKeys
	if len(psk) != KeySize {
		return out, ErrInvalidKey
	}

	h := sha256.New()
	h.Write([]byte("NNEP-TAG"))
	h.Write(psk)
	sum := h.Sum(nil)
	copy(out.Magic[:], sum[:MagicSize])

	encMAC := hmac.New(sha256.New, psk)
	encMAC.Write([]byte("NNEP-ENC"))
	copy(out.EncKey[:], encMAC.Sum(nil))

	authMAC := hmac.New(sha256.New, psk)
	authMAC.Write([]byte("NNEP-MAC"))
	copy(out.MacKey[:], authMAC.Sum(nil))

	return out, nil
}

// ChaCha20Block computes a 64-byte ChaCha20 keystream block (RFC 8439 Section 2.3).
func ChaCha20Block(key [KeySize]byte, counter uint32, nonce [NonceSize]byte, out *[64]byte) {
	var s [16]uint32
	s[0] = 0x61707865
	s[1] = 0x3320646e
	s[2] = 0x79622d32
	s[3] = 0x6b206574
	for i := 0; i < 8; i++ {
		s[4+i] = binary.LittleEndian.Uint32(key[i*4 : (i+1)*4])
	}
	s[12] = counter
	s[13] = binary.LittleEndian.Uint32(nonce[0:4])
	s[14] = binary.LittleEndian.Uint32(nonce[4:8])
	s[15] = binary.LittleEndian.Uint32(nonce[8:12])

	w := s
	qr := func(a, b, c, d int) {
		w[a] += w[b]
		w[d] = bits.RotateLeft32(w[d]^w[a], 16)
		w[c] += w[d]
		w[b] = bits.RotateLeft32(w[b]^w[c], 12)
		w[a] += w[b]
		w[d] = bits.RotateLeft32(w[d]^w[a], 8)
		w[c] += w[d]
		w[b] = bits.RotateLeft32(w[b]^w[c], 7)
	}
	for i := 0; i < 10; i++ {
		qr(0, 4, 8, 12)
		qr(1, 5, 9, 13)
		qr(2, 6, 10, 14)
		qr(3, 7, 11, 15)
		qr(0, 5, 10, 15)
		qr(1, 6, 11, 12)
		qr(2, 7, 8, 13)
		qr(3, 4, 9, 14)
	}
	for i := 0; i < 16; i++ {
		binary.LittleEndian.PutUint32(out[i*4:(i+1)*4], w[i]+s[i])
	}
}

// ChaCha20XOR encrypts or decrypts src using RFC 8439 ChaCha20 starting at initialCounter.
func ChaCha20XOR(key [KeySize]byte, initialCounter uint32, nonce [NonceSize]byte, src []byte) []byte {
	dst := make([]byte, len(src))
	var block [64]byte
	counter := initialCounter
	for off := 0; off < len(src); off += 64 {
		ChaCha20Block(key, counter, nonce, &block)
		counter++
		n := len(src) - off
		if n > 64 {
			n = 64
		}
		for i := 0; i < n; i++ {
			dst[off+i] = src[off+i] ^ block[i]
		}
	}
	return dst
}

// ComputeTag computes the 16-byte truncated HMAC-SHA256 tag over header || ciphertext.
func ComputeTag(macKey [KeySize]byte, header, ciphertext []byte) [TagSize]byte {
	h := hmac.New(sha256.New, macKey[:])
	h.Write(header)
	h.Write(ciphertext)
	var tag [TagSize]byte
	copy(tag[:], h.Sum(nil)[:TagSize])
	return tag
}

// VerifyTag compares two 16-byte tags in constant time.
func VerifyTag(got []byte, want [TagSize]byte) bool {
	return len(got) == TagSize && subtle.ConstantTimeCompare(got, want[:]) == 1
}
