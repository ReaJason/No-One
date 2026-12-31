package envelope

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"

	"golang.org/x/crypto/chacha20"
	"golang.org/x/crypto/chacha20poly1305"
)

const (
	KeySize                  = 32
	AES128KeySize            = 16
	SiteBaseIDSize           = 12
	WorkerSubIDSize          = 4
	EndpointIDSize           = SiteBaseIDSize + WorkerSubIDSize
	NonceSize                = 12
	OuterNonceSize           = 12
	TraceIDSize              = 12
	TagSize                  = 16
	MagicSize                = 2
	SessionSaltSize          = 16
	DuplexChannelIDSize      = 16
	DuplexUplinkPlainHdrSize = DuplexChannelIDSize + 8
	DuplexUplinkHeaderSize   = OuterNonceSize + DuplexUplinkPlainHdrSize + TagSize // 52
	ImplicitAADSize          = 1 + 1 + 1 + 4 + OuterNonceSize                      // 19

	DomainStateless    uint8 = 0x50
	DomainDuplexUplink uint8 = 0x51
)

const (
	RuntimeFlagJDK8Plus  uint32 = 0x0100
	RuntimeFlagJDK11Plus uint32 = 0x0200
	DotNetFlagNet45      uint32 = 0x0100
	DotNetFlagNet8       uint32 = 0x0200
)

type CipherSuite uint8

const (
	SuiteAES128GCM           CipherSuite = 0x01
	SuiteAES128CTRHMACSHA256 CipherSuite = 0x02
	SuiteChaCha20Poly1305    CipherSuite = 0x03
	SuiteChaCha20HMACSHA256  CipherSuite = 0x04
	DefaultCipherSuite       CipherSuite = SuiteAES128GCM
)

var (
	ErrAuthFailed          = errors.New("envelope: authentication failed")
	ErrInvalidKey          = errors.New("envelope: psk must be 32 bytes")
	ErrInvalidBaseID       = errors.New("envelope: site_base_id must be 12 bytes")
	ErrInvalidNonce        = errors.New("envelope: nonce must be 12 bytes")
	ErrEndpointMismatch    = errors.New("envelope: endpoint site_base_id mismatch")
	ErrUnsupportedSuite    = errors.New("envelope: unsupported cipher suite")
	ErrSessionSeqExhausted = errors.New("envelope: session sequence space exhausted")
)

type Direction uint8

const (
	DirectionC2E Direction = iota
	DirectionE2C
)

func ValidCipherSuite(s CipherSuite) bool {
	return s >= SuiteAES128GCM && s <= SuiteChaCha20HMACSHA256
}

func SuiteKeyLen(s CipherSuite) int {
	switch s {
	case SuiteAES128GCM, SuiteAES128CTRHMACSHA256:
		return AES128KeySize
	case SuiteChaCha20Poly1305, SuiteChaCha20HMACSHA256:
		return KeySize
	default:
		return 0
	}
}

func (s CipherSuite) String() string {
	switch s {
	case SuiteAES128GCM:
		return "AES-128-GCM"
	case SuiteAES128CTRHMACSHA256:
		return "AES-128-CTR-HMAC-SHA256"
	case SuiteChaCha20Poly1305:
		return "ChaCha20-Poly1305"
	case SuiteChaCha20HMACSHA256:
		return "ChaCha20-HMAC-SHA256"
	default:
		return fmt.Sprintf("unknown(0x%02x)", uint8(s))
	}
}

// PreferredSuitesForRuntime returns the ordered list of NNEP/5.0 cipher suites
// for a given runtime name and optional Stub RuntimeFlags.
func PreferredSuitesForRuntime(runtime string, runtimeFlags uint32) []CipherSuite {
	switch runtime {
	case "java":
		if runtimeFlags&RuntimeFlagJDK8Plus != 0 {
			return []CipherSuite{SuiteAES128GCM, SuiteAES128CTRHMACSHA256}
		}
		return []CipherSuite{SuiteAES128CTRHMACSHA256, SuiteAES128GCM}
	case "dotnet":
		if runtimeFlags&DotNetFlagNet8 != 0 {
			return []CipherSuite{SuiteAES128GCM, SuiteAES128CTRHMACSHA256}
		}
		return []CipherSuite{SuiteAES128CTRHMACSHA256, SuiteAES128GCM}
	case "nodejs":
		return []CipherSuite{SuiteAES128GCM, SuiteChaCha20Poly1305, SuiteAES128CTRHMACSHA256}
	case "php":
		return []CipherSuite{SuiteAES128GCM, SuiteAES128CTRHMACSHA256, SuiteChaCha20HMACSHA256}
	case "asp":
		return []CipherSuite{SuiteChaCha20HMACSHA256}
	default:
		return []CipherSuite{SuiteAES128GCM, SuiteAES128CTRHMACSHA256, SuiteChaCha20Poly1305, SuiteChaCha20HMACSHA256}
	}
}

type DerivedKeys struct {
	SiteBaseID [SiteBaseIDSize]byte
	PRK        [KeySize]byte
	Magic      [MagicSize]byte
	C2EEncKey  [KeySize]byte
	C2EMacKey  [KeySize]byte
	E2CEncKey  [KeySize]byte
	E2CMacKey  [KeySize]byte
}

// SessionKeys holds per-session directional encryption, MAC, header-mask, and implicit IV material.
type SessionKeys struct {
	Suite     CipherSuite
	C2EEncKey [KeySize]byte
	C2EMacKey [KeySize]byte
	C2EIV     [NonceSize]byte
	C2EHdrKey [KeySize]byte
	C2EHdrIV  [NonceSize]byte
	E2CEncKey [KeySize]byte
	E2CMacKey [KeySize]byte
	E2CIV     [NonceSize]byte
	E2CHdrKey [KeySize]byte
	E2CHdrIV  [NonceSize]byte
}

// DefaultSiteBaseID retains the NNEP2-EP domain prefix so Schema 12->13 migrated sites
// preserve their existing site_base_id_hex.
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

	prkMac := hmac.New(sha256.New, siteBaseID[:])
	prkMac.Write(psk)
	copy(out.PRK[:], prkMac.Sum(nil))

	magicFull := expandLabel(out.PRK, "nnep5/magic\x01")
	copy(out.Magic[:], magicFull[:MagicSize])
	out.C2EEncKey = expandLabel(out.PRK, "nnep5/c2e/enc\x01")
	out.C2EMacKey = expandLabel(out.PRK, "nnep5/c2e/mac\x01")
	out.E2CEncKey = expandLabel(out.PRK, "nnep5/e2c/enc\x01")
	out.E2CMacKey = expandLabel(out.PRK, "nnep5/e2c/mac\x01")

	return out, nil
}

func DeriveSessionKeys(prk [KeySize]byte, suite CipherSuite, clientSalt, serverSalt [SessionSaltSize]byte) (SessionKeys, error) {
	var out SessionKeys
	if !ValidCipherSuite(suite) {
		return out, fmt.Errorf("%w: 0x%02x", ErrUnsupportedSuite, uint8(suite))
	}
	out.Suite = suite
	var seed [SessionSaltSize * 2]byte
	copy(seed[:SessionSaltSize], clientSalt[:])
	copy(seed[SessionSaltSize:], serverSalt[:])

	keyLen := SuiteKeyLen(suite)
	c2eEnc := expandLabelWithSeed(prk, "nnep5/sess/c2e/enc", seed[:])
	copy(out.C2EEncKey[:keyLen], c2eEnc[:keyLen])
	out.C2EMacKey = expandLabelWithSeed(prk, "nnep5/sess/c2e/mac", seed[:])
	c2eIV := expandLabelWithSeed(prk, "nnep5/sess/c2e/iv", seed[:])
	copy(out.C2EIV[:], c2eIV[:NonceSize])
	c2eHdr := expandLabelWithSeed(prk, "nnep5/sess/c2e/hdr", seed[:])
	copy(out.C2EHdrKey[:keyLen], c2eHdr[:keyLen])
	c2eHdrIV := expandLabelWithSeed(prk, "nnep5/sess/c2e/hiv", seed[:])
	copy(out.C2EHdrIV[:], c2eHdrIV[:NonceSize])

	e2cEnc := expandLabelWithSeed(prk, "nnep5/sess/e2c/enc", seed[:])
	copy(out.E2CEncKey[:keyLen], e2cEnc[:keyLen])
	out.E2CMacKey = expandLabelWithSeed(prk, "nnep5/sess/e2c/mac", seed[:])
	e2cIV := expandLabelWithSeed(prk, "nnep5/sess/e2c/iv", seed[:])
	copy(out.E2CIV[:], e2cIV[:NonceSize])
	e2cHdr := expandLabelWithSeed(prk, "nnep5/sess/e2c/hdr", seed[:])
	copy(out.E2CHdrKey[:keyLen], e2cHdr[:keyLen])
	e2cHdrIV := expandLabelWithSeed(prk, "nnep5/sess/e2c/hiv", seed[:])
	copy(out.E2CHdrIV[:], e2cHdrIV[:NonceSize])

	return out, nil
}

// DeriveDuplexInitLenMask derives the 4-byte mask XORed with the uint32_be length
// of the initial stateless handshake response on raw binary HTTPDuplex downlinks.
func DeriveDuplexInitLenMask(prk [KeySize]byte, clientSalt [SessionSaltSize]byte) [4]byte {
	full := expandLabelWithSeed(prk, "nnep5/duplex/initlen", clientSalt[:])
	var out [4]byte
	copy(out[:], full[:4])
	return out
}

func buildImplicitAAD(domain uint8, dir Direction, suite CipherSuite, length uint32, outerNonce [OuterNonceSize]byte) [ImplicitAADSize]byte {
	var aad [ImplicitAADSize]byte
	aad[0] = domain
	aad[1] = uint8(dir)
	aad[2] = uint8(suite)
	binary.BigEndian.PutUint32(aad[3:7], length)
	copy(aad[7:19], outerNonce[:])
	return aad
}

func expandLabel(prk [KeySize]byte, label string) [KeySize]byte {
	h := hmac.New(sha256.New, prk[:])
	h.Write([]byte(label))
	var out [KeySize]byte
	copy(out[:], h.Sum(nil))
	return out
}

func expandLabelWithSeed(prk [KeySize]byte, label string, seed []byte) [KeySize]byte {
	h := hmac.New(sha256.New, prk[:])
	h.Write([]byte(label))
	h.Write(seed)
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

func ChaCha20XOR(key [KeySize]byte, initialCounter uint32, nonce [NonceSize]byte, src []byte) []byte {
	dst := make([]byte, len(src))
	if len(src) == 0 {
		return dst
	}
	c, err := chacha20.NewUnauthenticatedCipher(key[:], nonce[:])
	if err != nil {
		panic(err)
	}
	c.SetCounter(initialCounter)
	c.XORKeyStream(dst, src)
	return dst
}

func ComputeTag(macKey [KeySize]byte, header, ciphertext []byte) [TagSize]byte {
	h := hmac.New(sha256.New, macKey[:])
	h.Write(header)
	h.Write(ciphertext)
	var tag [TagSize]byte
	var sum [sha256.Size]byte
	copy(tag[:], h.Sum(sum[:0])[:TagSize])
	return tag
}

func computeSessionTagWithHash(h hash.Hash, nonce [NonceSize]byte, aad, ciphertext, dst []byte) {
	h.Reset()
	h.Write(nonce[:])
	h.Write(aad)
	h.Write(ciphertext)
	var sum [sha256.Size]byte
	copy(dst[:TagSize], h.Sum(sum[:0])[:TagSize])
}

func VerifyTag(got []byte, want [TagSize]byte) bool {
	return len(got) == TagSize && subtle.ConstantTimeCompare(got, want[:]) == 1
}

// DeriveDeterministicRespNonce computes the Classic ASP ES3 inner response nonce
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

// DeriveDeterministicRespOuterNonce computes the Classic ASP ES3 12-byte uniform
// pseudorandom outer nonce (no plaintext timestamp prefix).
func DeriveDeterministicRespOuterNonce(e2cMacKey [KeySize]byte, reqNonce [NonceSize]byte, nowMillisStr string, counter uint32) [OuterNonceSize]byte {
	var out [OuterNonceSize]byte
	h := hmac.New(sha256.New, e2cMacKey[:])
	h.Write([]byte("nnep5/resp/outer"))
	h.Write(reqNonce[:])
	h.Write([]byte(nowMillisStr))
	var ctr [4]byte
	binary.BigEndian.PutUint32(ctr[:], counter)
	h.Write(ctr[:])
	copy(out[:], h.Sum(nil)[:OuterNonceSize])
	return out
}

func sealStateless(suite CipherSuite, encKey, macKey [KeySize]byte, nonce [NonceSize]byte, aad, plaintext, dst []byte) error {
	switch suite {
	case SuiteAES128GCM:
		block, err := aes.NewCipher(encKey[:AES128KeySize])
		if err != nil {
			return err
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			return err
		}
		aead.Seal(dst[:0], nonce[:], plaintext, aad)
		return nil

	case SuiteAES128CTRHMACSHA256:
		block, err := aes.NewCipher(encKey[:AES128KeySize])
		if err != nil {
			return err
		}
		var iv [aes.BlockSize]byte
		copy(iv[:NonceSize], nonce[:])
		binary.BigEndian.PutUint32(iv[NonceSize:], 1)
		ct := dst[:len(plaintext)]
		if len(plaintext) > 0 {
			cipher.NewCTR(block, iv[:]).XORKeyStream(ct, plaintext)
		}
		tag := ComputeTag(macKey, aad, ct)
		copy(dst[len(plaintext):len(plaintext)+TagSize], tag[:])
		return nil

	case SuiteChaCha20Poly1305:
		aead, err := chacha20poly1305.New(encKey[:])
		if err != nil {
			return err
		}
		aead.Seal(dst[:0], nonce[:], plaintext, aad)
		return nil

	case SuiteChaCha20HMACSHA256:
		ct := dst[:len(plaintext)]
		if len(plaintext) > 0 {
			c, err := chacha20.NewUnauthenticatedCipher(encKey[:], nonce[:])
			if err != nil {
				return err
			}
			c.SetCounter(1)
			c.XORKeyStream(ct, plaintext)
		}
		tag := ComputeTag(macKey, aad, ct)
		copy(dst[len(plaintext):len(plaintext)+TagSize], tag[:])
		return nil

	default:
		return fmt.Errorf("%w: 0x%02x", ErrUnsupportedSuite, uint8(suite))
	}
}

func openStateless(suite CipherSuite, encKey, macKey [KeySize]byte, nonce [NonceSize]byte, aad, ciphertext, tag []byte) ([]byte, error) {
	switch suite {
	case SuiteAES128GCM:
		block, err := aes.NewCipher(encKey[:AES128KeySize])
		if err != nil {
			return nil, err
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			return nil, err
		}
		combined := make([]byte, len(ciphertext)+len(tag))
		copy(combined, ciphertext)
		copy(combined[len(ciphertext):], tag)
		plain, err := aead.Open(combined[:0], nonce[:], combined, aad)
		if err != nil {
			return nil, ErrAuthFailed
		}
		return plain, nil

	case SuiteAES128CTRHMACSHA256:
		expected := ComputeTag(macKey, aad, ciphertext)
		if !VerifyTag(tag, expected) {
			return nil, ErrAuthFailed
		}
		plain := make([]byte, len(ciphertext))
		if len(ciphertext) > 0 {
			block, err := aes.NewCipher(encKey[:AES128KeySize])
			if err != nil {
				return nil, err
			}
			var iv [aes.BlockSize]byte
			copy(iv[:NonceSize], nonce[:])
			binary.BigEndian.PutUint32(iv[NonceSize:], 1)
			cipher.NewCTR(block, iv[:]).XORKeyStream(plain, ciphertext)
		}
		return plain, nil

	case SuiteChaCha20Poly1305:
		aead, err := chacha20poly1305.New(encKey[:])
		if err != nil {
			return nil, err
		}
		combined := make([]byte, len(ciphertext)+len(tag))
		copy(combined, ciphertext)
		copy(combined[len(ciphertext):], tag)
		plain, err := aead.Open(combined[:0], nonce[:], combined, aad)
		if err != nil {
			return nil, ErrAuthFailed
		}
		return plain, nil

	case SuiteChaCha20HMACSHA256:
		expected := ComputeTag(macKey, aad, ciphertext)
		if !VerifyTag(tag, expected) {
			return nil, ErrAuthFailed
		}
		plain := make([]byte, len(ciphertext))
		if len(ciphertext) > 0 {
			c, err := chacha20.NewUnauthenticatedCipher(encKey[:], nonce[:])
			if err != nil {
				return nil, err
			}
			c.SetCounter(1)
			c.XORKeyStream(plain, ciphertext)
		}
		return plain, nil

	default:
		return nil, fmt.Errorf("%w: 0x%02x", ErrUnsupportedSuite, uint8(suite))
	}
}
