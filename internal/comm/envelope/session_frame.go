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
	"sync"

	"golang.org/x/crypto/chacha20"
	"golang.org/x/crypto/chacha20poly1305"
)

const (
	SessFlagResponse uint8 = 0x01
	SessFlagFIN      uint8 = 0x02
	SessFlagError    uint8 = 0x04
	SessFlagGzip     uint8 = 0x08

	MaxSessionSeq         uint64 = (uint64(1) << 48) - 1
	ReconnectThresholdSeq uint64 = (uint64(1) << 48) - 4096
)

var ErrTruncatedSessionFrame = errors.New("envelope: session frame shorter than 25 bytes")

type SessionHeader struct {
	Mode       uint8
	Flags      uint8
	StreamID   uint32
	PayloadLen uint32
}

func (h SessionHeader) EncodeInto(dst []byte) {
	dst[0] = ((h.Mode & 0x0f) << 4) | (h.Flags & 0x0f)
	binary.BigEndian.PutUint32(dst[1:5], h.StreamID)
	binary.BigEndian.PutUint32(dst[5:9], h.PayloadLen)
}

func DecodeSessionHeader(raw []byte) (SessionHeader, error) {
	if len(raw) < SessionHeaderSize {
		return SessionHeader{}, ErrTruncatedSessionFrame
	}
	return SessionHeader{
		Mode:       (raw[0] >> 4) & 0x0f,
		Flags:      raw[0] & 0x0f,
		StreamID:   binary.BigEndian.Uint32(raw[1:5]),
		PayloadLen: binary.BigEndian.Uint32(raw[5:9]),
	}, nil
}

func DeriveSessionNonce(dirIV [NonceSize]byte, seq uint64) [NonceSize]byte {
	n := dirIV
	var seqBytes [8]byte
	binary.BigEndian.PutUint64(seqBytes[:], seq)
	for i := range 8 {
		n[4+i] ^= seqBytes[i]
	}
	return n
}

type dirCipher struct {
	mu     sync.Mutex
	suite  CipherSuite
	aead   cipher.AEAD
	aesBlk cipher.Block
	encKey [KeySize]byte
	mac    hash.Hash
	iv     [NonceSize]byte
	seq    uint64
}

func newDirCipher(suite CipherSuite, encKey, macKey [KeySize]byte, iv [NonceSize]byte) (*dirCipher, error) {
	dc := &dirCipher{
		suite:  suite,
		encKey: encKey,
		iv:     iv,
	}
	switch suite {
	case SuiteAES128GCM:
		blk, err := aes.NewCipher(encKey[:AES128KeySize])
		if err != nil {
			return nil, err
		}
		aead, err := cipher.NewGCM(blk)
		if err != nil {
			return nil, err
		}
		dc.aead = aead
	case SuiteAES128CTRHMACSHA256:
		blk, err := aes.NewCipher(encKey[:AES128KeySize])
		if err != nil {
			return nil, err
		}
		dc.aesBlk = blk
		dc.mac = hmac.New(sha256.New, macKey[:])
	case SuiteChaCha20Poly1305:
		aead, err := chacha20poly1305.New(encKey[:])
		if err != nil {
			return nil, err
		}
		dc.aead = aead
	case SuiteChaCha20HMACSHA256:
		dc.mac = hmac.New(sha256.New, macKey[:])
	default:
		return nil, fmt.Errorf("%w: 0x%02x", ErrUnsupportedSuite, uint8(suite))
	}
	return dc, nil
}

func (dc *dirCipher) sealInPlace(frame []byte, payloadLen int) error {
	dc.mu.Lock()
	defer dc.mu.Unlock()
	if dc.seq >= MaxSessionSeq {
		return ErrSessionSeqExhausted
	}
	nonce := DeriveSessionNonce(dc.iv, dc.seq)
	aad := frame[:SessionHeaderSize]
	payload := frame[SessionHeaderSize : SessionHeaderSize+payloadLen]
	tagDst := frame[SessionHeaderSize+payloadLen : SessionHeaderSize+payloadLen+TagSize]

	switch dc.suite {
	case SuiteAES128GCM, SuiteChaCha20Poly1305:
		dc.aead.Seal(payload[:0], nonce[:], payload, aad)
	case SuiteAES128CTRHMACSHA256:
		if payloadLen > 0 {
			var iv [aes.BlockSize]byte
			copy(iv[:NonceSize], nonce[:])
			binary.BigEndian.PutUint32(iv[NonceSize:], 1)
			cipher.NewCTR(dc.aesBlk, iv[:]).XORKeyStream(payload, payload)
		}
		computeSessionTagWithHash(dc.mac, nonce, aad, payload, tagDst)
	case SuiteChaCha20HMACSHA256:
		if payloadLen > 0 {
			c, err := chacha20.NewUnauthenticatedCipher(dc.encKey[:], nonce[:])
			if err != nil {
				return err
			}
			c.SetCounter(1)
			c.XORKeyStream(payload, payload)
		}
		computeSessionTagWithHash(dc.mac, nonce, aad, payload, tagDst)
	}
	dc.seq++
	return nil
}

func (dc *dirCipher) openInPlace(frame []byte, payloadLen int) error {
	dc.mu.Lock()
	defer dc.mu.Unlock()
	if dc.seq >= MaxSessionSeq {
		return ErrSessionSeqExhausted
	}
	nonce := DeriveSessionNonce(dc.iv, dc.seq)
	aad := frame[:SessionHeaderSize]
	ct := frame[SessionHeaderSize : SessionHeaderSize+payloadLen]
	tag := frame[SessionHeaderSize+payloadLen : SessionHeaderSize+payloadLen+TagSize]

	switch dc.suite {
	case SuiteAES128GCM, SuiteChaCha20Poly1305:
		if _, err := dc.aead.Open(ct[:0], nonce[:], frame[SessionHeaderSize:SessionHeaderSize+payloadLen+TagSize], aad); err != nil {
			return ErrAuthFailed
		}
	case SuiteAES128CTRHMACSHA256:
		var want [TagSize]byte
		computeSessionTagWithHash(dc.mac, nonce, aad, ct, want[:])
		if subtle.ConstantTimeCompare(tag, want[:]) != 1 {
			return ErrAuthFailed
		}
		if payloadLen > 0 {
			var iv [aes.BlockSize]byte
			copy(iv[:NonceSize], nonce[:])
			binary.BigEndian.PutUint32(iv[NonceSize:], 1)
			cipher.NewCTR(dc.aesBlk, iv[:]).XORKeyStream(ct, ct)
		}
	case SuiteChaCha20HMACSHA256:
		var want [TagSize]byte
		computeSessionTagWithHash(dc.mac, nonce, aad, ct, want[:])
		if subtle.ConstantTimeCompare(tag, want[:]) != 1 {
			return ErrAuthFailed
		}
		if payloadLen > 0 {
			c, err := chacha20.NewUnauthenticatedCipher(dc.encKey[:], nonce[:])
			if err != nil {
				return err
			}
			c.SetCounter(1)
			c.XORKeyStream(ct, ct)
		}
	}
	dc.seq++
	return nil
}

// SessionCodec handles 25B NNEP/4.0 stateful session frames with implicit per-direction
// monotonic uint64 sequence numbers and zero-copy in-place AEAD operations.
type SessionCodec struct {
	suite CipherSuite
	send  *dirCipher
	recv  *dirCipher
}

func NewSessionCodec(keys SessionKeys, isClient bool) (*SessionCodec, error) {
	if !ValidCipherSuite(keys.Suite) {
		return nil, fmt.Errorf("%w: 0x%02x", ErrUnsupportedSuite, uint8(keys.Suite))
	}
	c2e, err := newDirCipher(keys.Suite, keys.C2EEncKey, keys.C2EMacKey, keys.C2EIV)
	if err != nil {
		return nil, err
	}
	e2c, err := newDirCipher(keys.Suite, keys.E2CEncKey, keys.E2CMacKey, keys.E2CIV)
	if err != nil {
		return nil, err
	}
	if isClient {
		return &SessionCodec{suite: keys.Suite, send: c2e, recv: e2c}, nil
	}
	return &SessionCodec{suite: keys.Suite, send: e2c, recv: c2e}, nil
}

func (c *SessionCodec) Suite() CipherSuite {
	return c.suite
}

func (c *SessionCodec) SendSeq() uint64 {
	c.send.mu.Lock()
	defer c.send.mu.Unlock()
	return c.send.seq
}

func (c *SessionCodec) RecvSeq() uint64 {
	c.recv.mu.Lock()
	defer c.recv.mu.Unlock()
	return c.recv.seq
}

func (c *SessionCodec) NeedsReconnect() bool {
	return c.SendSeq() >= ReconnectThresholdSeq || c.RecvSeq() >= ReconnectThresholdSeq
}

// SealInPlace encrypts plaintext already placed in slab.PayloadSlice(payloadLen) in-place,
// prepending the 9B session header and appending the 16B authentication tag.
func (c *SessionCodec) SealInPlace(slab *Slab, mode, flags uint8, streamID uint32, payloadLen int) ([]byte, error) {
	if slab == nil {
		return nil, errors.New("envelope: nil slab")
	}
	if payloadLen < 0 || payloadLen > MaxFramePayloadBytes || payloadLen > slab.PayloadCap() {
		return nil, ErrPayloadTooLarge
	}
	if !validMode(mode) {
		return nil, fmt.Errorf("%w: 0x%x", ErrInvalidMode, mode)
	}
	frame := slab.FrameSlice(payloadLen)
	hdr := SessionHeader{
		Mode:       mode,
		Flags:      flags & 0x0f,
		StreamID:   streamID,
		PayloadLen: uint32(payloadLen),
	}
	hdr.EncodeInto(frame[:SessionHeaderSize])
	if err := c.send.sealInPlace(frame, payloadLen); err != nil {
		return nil, err
	}
	return frame, nil
}

// SealFrame allocates a new wire frame and encrypts plaintext into it.
func (c *SessionCodec) SealFrame(mode, flags uint8, streamID uint32, plaintext []byte) ([]byte, error) {
	if len(plaintext) > MaxFramePayloadBytes {
		return nil, ErrPayloadTooLarge
	}
	if !validMode(mode) {
		return nil, fmt.Errorf("%w: 0x%x", ErrInvalidMode, mode)
	}
	frame := make([]byte, SessionMinFrameSize+len(plaintext))
	hdr := SessionHeader{
		Mode:       mode,
		Flags:      flags & 0x0f,
		StreamID:   streamID,
		PayloadLen: uint32(len(plaintext)),
	}
	hdr.EncodeInto(frame[:SessionHeaderSize])
	copy(frame[SessionHeaderSize:SessionHeaderSize+len(plaintext)], plaintext)
	if err := c.send.sealInPlace(frame, len(plaintext)); err != nil {
		return nil, err
	}
	return frame, nil
}

// OpenInPlace verifies and decrypts a 25B+ session frame in-place, returning the header
// and a subslice of frame containing the plaintext.
func (c *SessionCodec) OpenInPlace(frame []byte) (SessionHeader, []byte, error) {
	if len(frame) < SessionMinFrameSize {
		return SessionHeader{}, nil, ErrTruncatedSessionFrame
	}
	hdr, err := DecodeSessionHeader(frame[:SessionHeaderSize])
	if err != nil {
		return SessionHeader{}, nil, err
	}
	if !validMode(hdr.Mode) {
		return SessionHeader{}, nil, fmt.Errorf("%w: 0x%x", ErrInvalidMode, hdr.Mode)
	}
	if hdr.PayloadLen > MaxFramePayloadBytes {
		return SessionHeader{}, nil, ErrPayloadTooLarge
	}
	if int(hdr.PayloadLen) != len(frame)-SessionMinFrameSize {
		return SessionHeader{}, nil, ErrLengthMismatch
	}
	if err := c.recv.openInPlace(frame, int(hdr.PayloadLen)); err != nil {
		return SessionHeader{}, nil, err
	}
	return hdr, frame[SessionHeaderSize : SessionHeaderSize+int(hdr.PayloadLen)], nil
}

// OpenFrame copies frame and decrypts it without mutating the caller's input buffer.
func (c *SessionCodec) OpenFrame(frame []byte) (SessionHeader, []byte, error) {
	cp := append([]byte(nil), frame...)
	return c.OpenInPlace(cp)
}
