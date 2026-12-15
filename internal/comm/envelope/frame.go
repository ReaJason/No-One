package envelope

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	HeaderSize           = 56
	MinFrameSize         = HeaderSize + TagSize // 72
	MaxFramePayloadBytes = 1048576              // 1 MiB
	ProtocolVer          = 2
	MaxSkewSec           = 120
)

const (
	ModeUnaryRPC     uint8 = 0x0
	ModeHandshake    uint8 = 0x1
	ModeStreamOpen   uint8 = 0x2
	ModeStreamData   uint8 = 0x3
	ModeStreamWindow uint8 = 0x4
	ModeStreamClose  uint8 = 0x5
	ModeStreamReset  uint8 = 0x6
	ModeKeepalive    uint8 = 0x7
)

const (
	FlagResponse      uint8 = 0x01
	FlagFIN           uint8 = 0x02
	FlagInlinePayload uint8 = 0x04
	FlagGzip          uint8 = 0x08
	FlagError         uint8 = 0x10
	FlagBootstrap     uint8 = 0x20
	FlagDuplex        uint8 = 0x40
)

var (
	ErrTruncatedFrame    = errors.New("envelope: frame shorter than 72 bytes")
	ErrMagicMismatch     = errors.New("envelope: magic mismatch")
	ErrVersionMismatch   = errors.New("envelope: unsupported protocol version")
	ErrInvalidMode       = errors.New("envelope: invalid frame mode")
	ErrDirectionMismatch = errors.New("envelope: unexpected direction flag")
	ErrPayloadTooLarge   = errors.New("envelope: payload exceeds 1 MiB limit")
	ErrLengthMismatch    = errors.New("envelope: payload length mismatch")
	ErrTimestampSkew     = errors.New("envelope: timestamp outside replay window")
)

type Header struct {
	Magic      [MagicSize]byte
	Version    uint8
	Mode       uint8
	Flags      uint8
	EndpointID [EndpointIDSize]byte
	Nonce      [NonceSize]byte
	TraceID    [TraceIDSize]byte
	StreamID   uint32
	PayloadLen uint32
}

func MakeEndpointID(siteBaseID [SiteBaseIDSize]byte, workerSubID [WorkerSubIDSize]byte) [EndpointIDSize]byte {
	var ep [EndpointIDSize]byte
	copy(ep[0:SiteBaseIDSize], siteBaseID[:])
	copy(ep[SiteBaseIDSize:EndpointIDSize], workerSubID[:])
	return ep
}

func (h Header) SiteBaseID() [SiteBaseIDSize]byte {
	var out [SiteBaseIDSize]byte
	copy(out[:], h.EndpointID[0:SiteBaseIDSize])
	return out
}

func (h Header) WorkerSubID() [WorkerSubIDSize]byte {
	var out [WorkerSubIDSize]byte
	copy(out[:], h.EndpointID[SiteBaseIDSize:EndpointIDSize])
	return out
}

func (h Header) IsResponse() bool {
	return (h.Flags & FlagResponse) != 0
}

func (h Header) TimestampSec() uint32 {
	return binary.BigEndian.Uint32(h.Nonce[0:4])
}

func (h Header) EpochSalt() [4]byte {
	var out [4]byte
	copy(out[:], h.Nonce[0:4])
	return out
}

func (h Header) StreamSeq() uint64 {
	return binary.BigEndian.Uint64(h.Nonce[4:12])
}

func MakeStatelessNonce(unixSec uint32) ([NonceSize]byte, error) {
	var n [NonceSize]byte
	binary.BigEndian.PutUint32(n[0:4], unixSec)
	if _, err := rand.Read(n[4:12]); err != nil {
		return n, err
	}
	return n, nil
}

func MakeStreamNonce(epochSalt [4]byte, seq uint64) [NonceSize]byte {
	var n [NonceSize]byte
	copy(n[0:4], epochSalt[:])
	binary.BigEndian.PutUint64(n[4:12], seq)
	return n
}

func NewTraceID() ([TraceIDSize]byte, error) {
	var id [TraceIDSize]byte
	if _, err := rand.Read(id[:]); err != nil {
		return id, err
	}
	return id, nil
}

func (h Header) Encode() [HeaderSize]byte {
	var b [HeaderSize]byte
	b[0] = h.Magic[0]
	b[1] = h.Magic[1]
	b[2] = ((h.Version & 0x0f) << 4) | (h.Mode & 0x0f)
	b[3] = h.Flags
	copy(b[4:20], h.EndpointID[:])
	copy(b[20:32], h.Nonce[:])
	copy(b[32:48], h.TraceID[:])
	binary.BigEndian.PutUint32(b[48:52], h.StreamID)
	binary.BigEndian.PutUint32(b[52:56], h.PayloadLen)
	return b
}

func DecodeHeader(raw []byte) (Header, error) {
	if len(raw) < HeaderSize {
		return Header{}, ErrTruncatedFrame
	}
	var h Header
	h.Magic[0] = raw[0]
	h.Magic[1] = raw[1]
	h.Version = (raw[2] >> 4) & 0x0f
	h.Mode = raw[2] & 0x0f
	h.Flags = raw[3]
	copy(h.EndpointID[:], raw[4:20])
	copy(h.Nonce[:], raw[20:32])
	copy(h.TraceID[:], raw[32:48])
	h.StreamID = binary.BigEndian.Uint32(raw[48:52])
	h.PayloadLen = binary.BigEndian.Uint32(raw[52:56])
	return h, nil
}

func validMode(mode uint8) bool {
	return mode <= ModeKeepalive
}

type UnpackOptions struct {
	ExpectResponse bool
	NowUnix        uint32
	ReplayCache    *ReplayCache
	SeqGuard       *StreamSeqGuard
}

func PackFrame(keys DerivedKeys, hdr Header, plaintext []byte) ([]byte, error) {
	if len(plaintext) > MaxFramePayloadBytes {
		return nil, ErrPayloadTooLarge
	}
	if !validMode(hdr.Mode) {
		return nil, fmt.Errorf("%w: 0x%x", ErrInvalidMode, hdr.Mode)
	}
	if hdr.SiteBaseID() != keys.SiteBaseID {
		return nil, ErrEndpointMismatch
	}

	hdr.Magic = keys.Magic
	hdr.Version = ProtocolVer
	hdr.PayloadLen = uint32(len(plaintext))

	dir := DirectionC2E
	if hdr.IsResponse() {
		dir = DirectionE2C
	}
	encKey, macKey := keys.KeysForDirection(dir)

	headerBytes := hdr.Encode()
	ciphertext := ChaCha20XOR(encKey, 1, hdr.Nonce, plaintext)
	tag := ComputeTag(macKey, headerBytes[:], ciphertext)

	wire := make([]byte, HeaderSize+len(ciphertext)+TagSize)
	copy(wire[0:HeaderSize], headerBytes[:])
	copy(wire[HeaderSize:HeaderSize+len(ciphertext)], ciphertext)
	copy(wire[HeaderSize+len(ciphertext):], tag[:])
	return wire, nil
}

func UnpackFrame(keys DerivedKeys, wire []byte, opts UnpackOptions) (Header, []byte, error) {
	if len(wire) < MinFrameSize {
		return Header{}, nil, ErrTruncatedFrame
	}
	hdr, err := DecodeHeader(wire[:HeaderSize])
	if err != nil {
		return Header{}, nil, err
	}
	if hdr.Magic != keys.Magic {
		return Header{}, nil, ErrMagicMismatch
	}
	if hdr.Version != ProtocolVer {
		return Header{}, nil, fmt.Errorf("%w: %d", ErrVersionMismatch, hdr.Version)
	}
	if !validMode(hdr.Mode) {
		return Header{}, nil, fmt.Errorf("%w: 0x%x", ErrInvalidMode, hdr.Mode)
	}
	if hdr.IsResponse() != opts.ExpectResponse {
		return Header{}, nil, ErrDirectionMismatch
	}
	if hdr.SiteBaseID() != keys.SiteBaseID {
		return Header{}, nil, ErrEndpointMismatch
	}
	if hdr.PayloadLen > MaxFramePayloadBytes {
		return Header{}, nil, ErrPayloadTooLarge
	}
	if int(hdr.PayloadLen) != len(wire)-MinFrameSize {
		return Header{}, nil, ErrLengthMismatch
	}
	if hdr.StreamID == 0 {
		diff := int64(opts.NowUnix) - int64(hdr.TimestampSec())
		if diff < -MaxSkewSec || diff > MaxSkewSec {
			return Header{}, nil, ErrTimestampSkew
		}
	}

	dir := DirectionC2E
	if opts.ExpectResponse {
		dir = DirectionE2C
	}
	encKey, macKey := keys.KeysForDirection(dir)

	ciphertext := wire[HeaderSize : HeaderSize+int(hdr.PayloadLen)]
	tagSlice := wire[HeaderSize+int(hdr.PayloadLen):]
	expectedTag := ComputeTag(macKey, wire[:HeaderSize], ciphertext)
	if !VerifyTag(tagSlice, expectedTag) {
		return Header{}, nil, ErrAuthFailed
	}

	if hdr.StreamID == 0 {
		if opts.ReplayCache != nil {
			if err := opts.ReplayCache.CheckAndRecord(hdr.Nonce); err != nil {
				return Header{}, nil, err
			}
		}
	} else if opts.SeqGuard != nil {
		if err := opts.SeqGuard.Accept(hdr.EpochSalt(), hdr.StreamSeq()); err != nil {
			return Header{}, nil, err
		}
	}

	plaintext := ChaCha20XOR(encKey, 1, hdr.Nonce, ciphertext)
	return hdr, plaintext, nil
}
