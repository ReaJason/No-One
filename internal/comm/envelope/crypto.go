package envelope

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"math/bits"
)

const (
	KeySize         = 32
	SiteBaseIDSize  = 12
	WorkerSubIDSize = 4
	EndpointIDSize  = SiteBaseIDSize + WorkerSubIDSize
	NonceSize       = 12
	TraceIDSize     = 16
	TagSize         = 16
	MagicSize       = 2
)

var (
	ErrAuthFailed       = errors.New("envelope: authentication failed")
	ErrInvalidKey       = errors.New("envelope: psk must be 32 bytes")
	ErrInvalidBaseID    = errors.New("envelope: site_base_id must be 12 bytes")
	ErrInvalidNonce     = errors.New("envelope: nonce must be 12 bytes")
	ErrEndpointMismatch = errors.New("envelope: endpoint site_base_id mismatch")
)

type Direction uint8

const (
	DirectionC2E Direction = iota
	DirectionE2C
)

type DerivedKeys struct {
	SiteBaseID [SiteBaseIDSize]byte
	PRK        [KeySize]byte
	Magic      [MagicSize]byte
	C2EEncKey  [KeySize]byte
	C2EMacKey  [KeySize]byte
	E2CEncKey  [KeySize]byte
	E2CMacKey  [KeySize]byte
}

func DefaultSiteBaseID(psk []byte) ([SiteBaseIDSize]byte, error) {
	var id [SiteBaseIDSize]byte
	if len(psk) != KeySize {
		return id, ErrInvalidKey
	}
	h := sha256.New()
	h.Write([]byte("NNEP2-EP"))
	h.Write(psk)
	copy(id[:], h.Sum(nil)[:SiteBaseIDSize])
	return id, nil
}

func DeriveKeys(psk []byte, siteBaseID [SiteBaseIDSize]byte) (DerivedKeys, error) {
	var out DerivedKeys
	if len(psk) != KeySize {
		return out, ErrInvalidKey
	}
	out.SiteBaseID = siteBaseID

	// Single-round HKDF-SHA256: PRK = HMAC-SHA256(salt=SiteBaseID, IKM=PSK)
	prkMac := hmac.New(sha256.New, siteBaseID[:])
	prkMac.Write(psk)
	copy(out.PRK[:], prkMac.Sum(nil))

	magicFull := expandLabel(out.PRK, "nnep2/magic\x01")
	copy(out.Magic[:], magicFull[:MagicSize])
	out.C2EEncKey = expandLabel(out.PRK, "nnep2/c2e/enc\x01")
	out.C2EMacKey = expandLabel(out.PRK, "nnep2/c2e/mac\x01")
	out.E2CEncKey = expandLabel(out.PRK, "nnep2/e2c/enc\x01")
	out.E2CMacKey = expandLabel(out.PRK, "nnep2/e2c/mac\x01")

	return out, nil
}

func expandLabel(prk [KeySize]byte, label string) [KeySize]byte {
	h := hmac.New(sha256.New, prk[:])
	h.Write([]byte(label))
	var out [KeySize]byte
	copy(out[:], h.Sum(nil))
	return out
}

func (k DerivedKeys) KeysForDirection(dir Direction) (encKey, macKey [KeySize]byte) {
	if dir == DirectionE2C {
		return k.E2CEncKey, k.E2CMacKey
	}
	return k.C2EEncKey, k.C2EMacKey
}

func ChaCha20Block(key [KeySize]byte, counter uint32, nonce [NonceSize]byte, out *[64]byte) {
	k0 := binary.LittleEndian.Uint32(key[0:4])
	k1 := binary.LittleEndian.Uint32(key[4:8])
	k2 := binary.LittleEndian.Uint32(key[8:12])
	k3 := binary.LittleEndian.Uint32(key[12:16])
	k4 := binary.LittleEndian.Uint32(key[16:20])
	k5 := binary.LittleEndian.Uint32(key[20:24])
	k6 := binary.LittleEndian.Uint32(key[24:28])
	k7 := binary.LittleEndian.Uint32(key[28:32])
	n0 := binary.LittleEndian.Uint32(nonce[0:4])
	n1 := binary.LittleEndian.Uint32(nonce[4:8])
	n2 := binary.LittleEndian.Uint32(nonce[8:12])
	chacha20Core(k0, k1, k2, k3, k4, k5, k6, k7, counter, n0, n1, n2, out)
}

func chacha20Core(k0, k1, k2, k3, k4, k5, k6, k7, counter, n0, n1, n2 uint32, out *[64]byte) {
	const (
		c0 = 0x61707865
		c1 = 0x3320646e
		c2 = 0x79622d32
		c3 = 0x6b206574
	)
	x0, x1, x2, x3 := uint32(c0), uint32(c1), uint32(c2), uint32(c3)
	x4, x5, x6, x7 := k0, k1, k2, k3
	x8, x9, x10, x11 := k4, k5, k6, k7
	x12, x13, x14, x15 := counter, n0, n1, n2

	for i := 0; i < 10; i++ {
		x0 += x4
		x12 = bits.RotateLeft32(x12^x0, 16)
		x8 += x12
		x4 = bits.RotateLeft32(x4^x8, 12)
		x0 += x4
		x12 = bits.RotateLeft32(x12^x0, 8)
		x8 += x12
		x4 = bits.RotateLeft32(x4^x8, 7)

		x1 += x5
		x13 = bits.RotateLeft32(x13^x1, 16)
		x9 += x13
		x5 = bits.RotateLeft32(x5^x9, 12)
		x1 += x5
		x13 = bits.RotateLeft32(x13^x1, 8)
		x9 += x13
		x5 = bits.RotateLeft32(x5^x9, 7)

		x2 += x6
		x14 = bits.RotateLeft32(x14^x2, 16)
		x10 += x14
		x6 = bits.RotateLeft32(x6^x10, 12)
		x2 += x6
		x14 = bits.RotateLeft32(x14^x2, 8)
		x10 += x14
		x6 = bits.RotateLeft32(x6^x10, 7)

		x3 += x7
		x15 = bits.RotateLeft32(x15^x3, 16)
		x11 += x15
		x7 = bits.RotateLeft32(x7^x11, 12)
		x3 += x7
		x15 = bits.RotateLeft32(x15^x3, 8)
		x11 += x15
		x7 = bits.RotateLeft32(x7^x11, 7)

		x0 += x5
		x15 = bits.RotateLeft32(x15^x0, 16)
		x10 += x15
		x5 = bits.RotateLeft32(x5^x10, 12)
		x0 += x5
		x15 = bits.RotateLeft32(x15^x0, 8)
		x10 += x15
		x5 = bits.RotateLeft32(x5^x10, 7)

		x1 += x6
		x12 = bits.RotateLeft32(x12^x1, 16)
		x11 += x12
		x6 = bits.RotateLeft32(x6^x11, 12)
		x1 += x6
		x12 = bits.RotateLeft32(x12^x1, 8)
		x11 += x12
		x6 = bits.RotateLeft32(x6^x11, 7)

		x2 += x7
		x13 = bits.RotateLeft32(x13^x2, 16)
		x8 += x13
		x7 = bits.RotateLeft32(x7^x8, 12)
		x2 += x7
		x13 = bits.RotateLeft32(x13^x2, 8)
		x8 += x13
		x7 = bits.RotateLeft32(x7^x8, 7)

		x3 += x4
		x14 = bits.RotateLeft32(x14^x3, 16)
		x9 += x14
		x4 = bits.RotateLeft32(x4^x9, 12)
		x3 += x4
		x14 = bits.RotateLeft32(x14^x3, 8)
		x9 += x14
		x4 = bits.RotateLeft32(x4^x9, 7)
	}

	binary.LittleEndian.PutUint32(out[0:4], x0+c0)
	binary.LittleEndian.PutUint32(out[4:8], x1+c1)
	binary.LittleEndian.PutUint32(out[8:12], x2+c2)
	binary.LittleEndian.PutUint32(out[12:16], x3+c3)
	binary.LittleEndian.PutUint32(out[16:20], x4+k0)
	binary.LittleEndian.PutUint32(out[20:24], x5+k1)
	binary.LittleEndian.PutUint32(out[24:28], x6+k2)
	binary.LittleEndian.PutUint32(out[28:32], x7+k3)
	binary.LittleEndian.PutUint32(out[32:36], x8+k4)
	binary.LittleEndian.PutUint32(out[36:40], x9+k5)
	binary.LittleEndian.PutUint32(out[40:44], x10+k6)
	binary.LittleEndian.PutUint32(out[44:48], x11+k7)
	binary.LittleEndian.PutUint32(out[48:52], x12+counter)
	binary.LittleEndian.PutUint32(out[52:56], x13+n0)
	binary.LittleEndian.PutUint32(out[56:60], x14+n1)
	binary.LittleEndian.PutUint32(out[60:64], x15+n2)
}

func ChaCha20XOR(key [KeySize]byte, initialCounter uint32, nonce [NonceSize]byte, src []byte) []byte {
	dst := make([]byte, len(src))
	k0 := binary.LittleEndian.Uint32(key[0:4])
	k1 := binary.LittleEndian.Uint32(key[4:8])
	k2 := binary.LittleEndian.Uint32(key[8:12])
	k3 := binary.LittleEndian.Uint32(key[12:16])
	k4 := binary.LittleEndian.Uint32(key[16:20])
	k5 := binary.LittleEndian.Uint32(key[20:24])
	k6 := binary.LittleEndian.Uint32(key[24:28])
	k7 := binary.LittleEndian.Uint32(key[28:32])
	n0 := binary.LittleEndian.Uint32(nonce[0:4])
	n1 := binary.LittleEndian.Uint32(nonce[4:8])
	n2 := binary.LittleEndian.Uint32(nonce[8:12])

	var block [64]byte
	counter := initialCounter
	off := 0
	for ; off+64 <= len(src); off += 64 {
		chacha20Core(k0, k1, k2, k3, k4, k5, k6, k7, counter, n0, n1, n2, &block)
		counter++
		s := src[off : off+64]
		d := dst[off : off+64]
		for i := 0; i < 64; i += 8 {
			binary.LittleEndian.PutUint64(d[i:i+8], binary.LittleEndian.Uint64(s[i:i+8])^binary.LittleEndian.Uint64(block[i:i+8]))
		}
	}
	if off < len(src) {
		chacha20Core(k0, k1, k2, k3, k4, k5, k6, k7, counter, n0, n1, n2, &block)
		for i := 0; off+i < len(src); i++ {
			dst[off+i] = src[off+i] ^ block[i]
		}
	}
	return dst
}

func ComputeTag(macKey [KeySize]byte, header, ciphertext []byte) [TagSize]byte {
	h := hmac.New(sha256.New, macKey[:])
	h.Write(header)
	h.Write(ciphertext)
	var tag [TagSize]byte
	copy(tag[:], h.Sum(nil)[:TagSize])
	return tag
}

func VerifyTag(got []byte, want [TagSize]byte) bool {
	return len(got) == TagSize && subtle.ConstantTimeCompare(got, want[:]) == 1
}

// DeriveDeterministicRespNonce computes the Classic ASP ES3 response nonce
// by binding the high-entropy request nonce to E2CMacKey.
func DeriveDeterministicRespNonce(e2cMacKey [KeySize]byte, reqNonce [NonceSize]byte, nowUnix uint32, nowMillisStr string, counter uint32) [NonceSize]byte {
	var out [NonceSize]byte
	binary.BigEndian.PutUint32(out[0:4], nowUnix)
	h := hmac.New(sha256.New, e2cMacKey[:])
	h.Write(reqNonce[:])
	h.Write([]byte(nowMillisStr))
	var ctr [4]byte
	binary.BigEndian.PutUint32(ctr[:], counter)
	h.Write(ctr[:])
	copy(out[4:12], h.Sum(nil)[:8])
	return out
}
