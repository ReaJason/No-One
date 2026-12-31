package envelope

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	HeaderSize           = 48
	MinFrameSize         = OuterNonceSize + HeaderSize + TagSize // 76
	MaxFramePayloadBytes = 1048576                               // 1 MiB
	MaxWireFrameSize     = MinFrameSize + MaxFramePayloadBytes   // 1048652
	ProtocolVer          = 5
	MaxSkewSec           = 120
)

const (
	ModeUnaryRPC     uint8 = 0x0
	ModeHandshake    uint8 = 0x1
	ModeMuxHello     uint8 = 0x1
	ModeStreamOpen   uint8 = 0x2
	ModeStreamData   uint8 = 0x3
	ModeStreamWindow uint8 = 0x4
	ModeStreamClose  uint8 = 0x5
	ModeStreamReset  uint8 = 0x6
	ModeKeepalive    uint8 = 0x7
	ModePolicySync   uint8 = 0x8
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
	ErrTruncatedFrame    = errors.New("envelope: frame shorter than 76 bytes")
	ErrMagicMismatch     = errors.New("envelope: magic mismatch")
	ErrVersionMismatch   = errors.New("envelope: unsupported protocol version")
	ErrInvalidMode       = errors.New("envelope: invalid frame mode")
	ErrDirectionMismatch = errors.New("envelope: unexpected direction flag")
	ErrPayloadTooLarge   = errors.New("envelope: payload exceeds 1 MiB limit")
	ErrLengthMismatch    = errors.New("envelope: payload length mismatch")
	ErrTimestampSkew     = errors.New("envelope: timestamp outside replay window")
)

type Header struct {
	Magic       [MagicSize]byte
	Version     uint8
	Mode        uint8
	Flags       uint8
	CipherSuite CipherSuite
	PayloadLen  uint32
	EndpointID  [EndpointIDSize]byte
	Nonce       [NonceSize]byte
	TraceID     [TraceIDSize]byte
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

func MakeStatelessNonce(unixSec uint32) ([NonceSize]byte, error) {
	var n [NonceSize]byte
	binary.BigEndian.PutUint32(n[0:4], unixSec)
	if _, err := rand.Read(n[4:12]); err != nil {
		return n, err
	}
	return n, nil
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
	b[4] = uint8(h.CipherSuite)
	b[5] = byte(h.PayloadLen >> 16)
	b[6] = byte(h.PayloadLen >> 8)
	b[7] = byte(h.PayloadLen)
	copy(b[8:24], h.EndpointID[:])
	copy(b[24:36], h.Nonce[:])
	copy(b[36:48], h.TraceID[:])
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
	h.CipherSuite = CipherSuite(raw[4])
	h.PayloadLen = uint32(raw[5])<<16 | uint32(raw[6])<<8 | uint32(raw[7])
	copy(h.EndpointID[:], raw[8:24])
	copy(h.Nonce[:], raw[24:36])
	copy(h.TraceID[:], raw[36:48])
	return h, nil
}

func validMode(mode uint8) bool {
	return mode <= ModePolicySync
}

type UnpackOptions struct {
	ExpectResponse     bool
	NowUnix            uint32
	SkipTimestampCheck bool
	ReplayCache        *ReplayCache
	Suites             []CipherSuite
}

var allCipherSuites = []CipherSuite{
	SuiteAES128GCM,
	SuiteAES128CTRHMACSHA256,
	SuiteChaCha20Poly1305,
	SuiteChaCha20HMACSHA256,
}

func PackFrame(keys DerivedKeys, hdr Header, plaintext []byte) ([]byte, error) {
	var outerNonce [OuterNonceSize]byte
	if _, err := rand.Read(outerNonce[:]); err != nil {
		return nil, err
	}
	return PackFrameWithOuterNonce(keys, hdr, outerNonce, plaintext)
}

func PackFrameWithOuterNonce(keys DerivedKeys, hdr Header, outerNonce [OuterNonceSize]byte, plaintext []byte) ([]byte, error) {
	if len(plaintext) > MaxFramePayloadBytes {
		return nil, ErrPayloadTooLarge
	}
	if !validMode(hdr.Mode) {
		return nil, fmt.Errorf("%w: 0x%x", ErrInvalidMode, hdr.Mode)
	}
	if hdr.SiteBaseID() != keys.SiteBaseID {
		return nil, ErrEndpointMismatch
	}
	if hdr.CipherSuite == 0 {
		hdr.CipherSuite = DefaultCipherSuite
	}
	if !ValidCipherSuite(hdr.CipherSuite) {
		return nil, fmt.Errorf("%w: 0x%02x", ErrUnsupportedSuite, uint8(hdr.CipherSuite))
	}

	hdr.Magic = keys.Magic
	hdr.Version = ProtocolVer
	hdr.PayloadLen = uint32(len(plaintext))

	dir := DirectionC2E
	if hdr.IsResponse() {
		dir = DirectionE2C
	}
	encKey, macKey := keys.KeysForDirection(dir)

	innerLen := HeaderSize + len(plaintext)
	inner := make([]byte, innerLen)
	headerBytes := hdr.Encode()
	copy(inner[:HeaderSize], headerBytes[:])
	copy(inner[HeaderSize:], plaintext)

	aad := buildImplicitAAD(DomainStateless, dir, hdr.CipherSuite, uint32(innerLen), outerNonce)

	wire := make([]byte, OuterNonceSize+innerLen+TagSize)
	copy(wire[:OuterNonceSize], outerNonce[:])
	if err := sealStateless(hdr.CipherSuite, encKey, macKey, outerNonce, aad[:], inner, wire[OuterNonceSize:]); err != nil {
		return nil, err
	}
	return wire, nil
}

func UnpackFrame(keys DerivedKeys, wire []byte, opts UnpackOptions) (Header, []byte, error) {
	if len(wire) < MinFrameSize {
		return Header{}, nil, ErrTruncatedFrame
	}
	if len(wire) > MaxWireFrameSize {
		return Header{}, nil, ErrPayloadTooLarge
	}

	var outerNonce [OuterNonceSize]byte
	copy(outerNonce[:], wire[:OuterNonceSize])
	innerLen := len(wire) - OuterNonceSize - TagSize
	ciphertext := wire[OuterNonceSize : OuterNonceSize+innerLen]
	tagSlice := wire[OuterNonceSize+innerLen:]

	dir := DirectionC2E
	if opts.ExpectResponse {
		dir = DirectionE2C
	}
	encKey, macKey := keys.KeysForDirection(dir)

	candidates := opts.Suites
	if len(candidates) == 0 {
		candidates = allCipherSuites
	}

	var (
		inner        []byte
		matchedSuite CipherSuite
		decrypted    bool
	)
	for _, suite := range candidates {
		if !ValidCipherSuite(suite) {
			continue
		}
		aad := buildImplicitAAD(DomainStateless, dir, suite, uint32(innerLen), outerNonce)
		plain, err := openStateless(suite, encKey, macKey, outerNonce, aad[:], ciphertext, tagSlice)
		if err == nil {
			inner = plain
			matchedSuite = suite
			decrypted = true
			break
		}
	}
	if !decrypted {
		return Header{}, nil, ErrAuthFailed
	}

	hdr, err := DecodeHeader(inner[:HeaderSize])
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
	if hdr.CipherSuite != matchedSuite {
		return Header{}, nil, ErrAuthFailed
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
	if int(hdr.PayloadLen) != innerLen-HeaderSize {
		return Header{}, nil, ErrLengthMismatch
	}
	if !opts.SkipTimestampCheck {
		diff := int64(opts.NowUnix) - int64(hdr.TimestampSec())
		if diff < -MaxSkewSec || diff > MaxSkewSec {
			return Header{}, nil, ErrTimestampSkew
		}
	}

	if opts.ReplayCache != nil {
		if err := opts.ReplayCache.CheckAndRecord(hdr.Nonce); err != nil {
			return Header{}, nil, err
		}
	}

	return hdr, inner[HeaderSize:], nil
}

// PackDuplexUplinkHeader seals a 24-byte (channelID || batchSeq) uplink header into
// a 52-byte opaque random-byte-stream prefix bound to framesLen via DomainDuplexUplink AAD.
func PackDuplexUplinkHeader(keys DerivedKeys, suite CipherSuite, channelID [DuplexChannelIDSize]byte, batchSeq uint64, framesLen int) ([DuplexUplinkHeaderSize]byte, error) {
	var out [DuplexUplinkHeaderSize]byte
	if !ValidCipherSuite(suite) {
		return out, fmt.Errorf("%w: 0x%02x", ErrUnsupportedSuite, uint8(suite))
	}
	if framesLen < 0 || framesLen > MaxWireFrameSize {
		return out, ErrPayloadTooLarge
	}
	var upNonce [OuterNonceSize]byte
	if _, err := rand.Read(upNonce[:]); err != nil {
		return out, err
	}
	var plain [DuplexUplinkPlainHdrSize]byte
	copy(plain[:DuplexChannelIDSize], channelID[:])
	binary.BigEndian.PutUint64(plain[DuplexChannelIDSize:], batchSeq)

	aad := buildImplicitAAD(DomainDuplexUplink, DirectionC2E, suite, uint32(framesLen), upNonce)
	copy(out[:OuterNonceSize], upNonce[:])
	if err := sealStateless(suite, keys.C2EEncKey, keys.C2EMacKey, upNonce, aad[:], plain[:], out[OuterNonceSize:]); err != nil {
		return out, err
	}
	return out, nil
}

// UnpackDuplexUplinkHeader authenticates and decrypts the 52-byte opaque HTTPDuplex uplink prefix.
func UnpackDuplexUplinkHeader(keys DerivedKeys, wire []byte, suites ...CipherSuite) ([DuplexChannelIDSize]byte, uint64, CipherSuite, error) {
	var chID [DuplexChannelIDSize]byte
	if len(wire) < DuplexUplinkHeaderSize {
		return chID, 0, 0, ErrTruncatedFrame
	}
	framesLen := len(wire) - DuplexUplinkHeaderSize
	var upNonce [OuterNonceSize]byte
	copy(upNonce[:], wire[:OuterNonceSize])
	ct := wire[OuterNonceSize : OuterNonceSize+DuplexUplinkPlainHdrSize]
	tag := wire[OuterNonceSize+DuplexUplinkPlainHdrSize : DuplexUplinkHeaderSize]

	candidates := suites
	if len(candidates) == 0 {
		candidates = allCipherSuites
	}
	for _, suite := range candidates {
		if !ValidCipherSuite(suite) {
			continue
		}
		aad := buildImplicitAAD(DomainDuplexUplink, DirectionC2E, suite, uint32(framesLen), upNonce)
		plain, err := openStateless(suite, keys.C2EEncKey, keys.C2EMacKey, upNonce, aad[:], ct, tag)
		if err == nil && len(plain) == DuplexUplinkPlainHdrSize {
			copy(chID[:], plain[:DuplexChannelIDSize])
			seq := binary.BigEndian.Uint64(plain[DuplexChannelIDSize:])
			return chID, seq, suite, nil
		}
	}
	return chID, 0, 0, ErrAuthFailed
}
