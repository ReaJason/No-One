package mux

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"

	"noone/internal/comm/ntlv"
)

const (
	MuxVersion = 4

	MuxHelloSize = 29

	MuxHelloFlagTunnelProxySupported uint16 = 0x0001
	MuxHelloFlagInPlaceAEAD          uint16 = 0x0002
	MuxHelloFlagCoalescedFrames      uint16 = 0x0004
	MuxHelloFlagTunnelOpenAck        uint16 = 0x0008
	MuxHelloFlagStreamGzip           uint16 = 0x0010

	StreamTargetGeneric uint8 = 0x00
	StreamTargetTunnel  uint8 = 0x01

	TunnelOpenVersion uint8 = 1

	FamilyAny  uint8 = 0
	FamilyIPv4 uint8 = 4
	FamilyIPv6 uint8 = 6

	MaxResetMessageBytes = 8192

	DefaultMaxTotalStreams       = 128
	DefaultReservedAdminStreams  = 8
	DefaultMaxTunnelStreams      = 64
	DefaultInitialWindow         = 16 * 1024 * 1024
	DefaultMaxWindow             = 32 * 1024 * 1024
	MaxAllowedWindow             = 32 * 1024 * 1024
	DefaultSessionBufferBytes    = 1024 * 1024 * 1024
	DefaultMaxConnectConcurrency = 16
	DefaultMaxChunkBytes         = 64 * 1024
	DefaultStreamSendBufLimit    = 1024 * 1024
	MaxStreamSendBufLimit        = 16 * 1024 * 1024
	DefaultSessionSendBufLimit   = 64 * 1024 * 1024
)

const (
	ResetCodeProtocolError       uint16 = 0x0001
	ResetCodeInvalidArgument     uint16 = 0x0002
	ResetCodeUnsupported         uint16 = 0x0003
	ResetCodeDenied              uint16 = 0x0004
	ResetCodeDNSFailed           uint16 = 0x0005
	ResetCodeConnectTimeout      uint16 = 0x0006
	ResetCodeConnectRefused      uint16 = 0x0007
	ResetCodeNetworkUnreachable  uint16 = 0x0008
	ResetCodeHostUnreachable     uint16 = 0x0009
	ResetCodeConnectFailed       uint16 = 0x000A
	ResetCodeConnectionReset     uint16 = 0x000B
	ResetCodeIOFailed            uint16 = 0x000C
	ResetCodeIdleTimeout         uint16 = 0x000D
	ResetCodeStreamLimit         uint16 = 0x000E
	ResetCodeBusy                uint16 = 0x000F
	ResetCodeResourceExhausted   uint16 = 0x0010
	ResetCodeCancelled           uint16 = 0x0011
	ResetCodeDeadlineExceeded    uint16 = 0x0012
	ResetCodeClosed              uint16 = 0x0013
	ResetCodeSessionClosed       uint16 = 0x0014
	ResetCodeRouteInvalidated    uint16 = 0x0015
	ResetCodePolicyEpochMismatch uint16 = 0x0016
	ResetCodeWindowViolation     uint16 = 0x0017
)

var resetCodeToName = map[uint16]string{
	ResetCodeProtocolError:       "tunnel_protocol_error",
	ResetCodeInvalidArgument:     "tunnel_invalid_argument",
	ResetCodeUnsupported:         "tunnel_unsupported",
	ResetCodeDenied:              "tunnel_denied",
	ResetCodeDNSFailed:           "tunnel_dns_failed",
	ResetCodeConnectTimeout:      "tunnel_connect_timeout",
	ResetCodeConnectRefused:      "tunnel_connect_refused",
	ResetCodeNetworkUnreachable:  "tunnel_network_unreachable",
	ResetCodeHostUnreachable:     "tunnel_host_unreachable",
	ResetCodeConnectFailed:       "tunnel_connect_failed",
	ResetCodeConnectionReset:     "tunnel_connection_reset",
	ResetCodeIOFailed:            "tunnel_io_failed",
	ResetCodeIdleTimeout:         "tunnel_idle_timeout",
	ResetCodeStreamLimit:         "tunnel_stream_limit",
	ResetCodeBusy:                "tunnel_busy",
	ResetCodeResourceExhausted:   "tunnel_resource_exhausted",
	ResetCodeCancelled:           "tunnel_cancelled",
	ResetCodeDeadlineExceeded:    "tunnel_deadline_exceeded",
	ResetCodeClosed:              "tunnel_closed",
	ResetCodeSessionClosed:       "tunnel_session_closed",
	ResetCodeRouteInvalidated:    "tunnel_route_invalidated",
	ResetCodePolicyEpochMismatch: "tunnel_policy_epoch_mismatch",
	ResetCodeWindowViolation:     "tunnel_window_violation",
}

var nameToResetCode = func() map[string]uint16 {
	m := make(map[string]uint16, len(resetCodeToName)+16)
	for k, v := range resetCodeToName {
		m[v] = k
	}
	m["max_streams"] = ResetCodeStreamLimit
	m["window_violation"] = ResetCodeWindowViolation
	m["stream_cancelled"] = ResetCodeCancelled
	m["canceled"] = ResetCodeCancelled
	m["cancelled"] = ResetCodeCancelled
	m["stream_unsupported"] = ResetCodeUnsupported
	m["unsupported_stream"] = ResetCodeUnsupported
	m["unknown_stream"] = ResetCodeUnsupported
	m["unsupported"] = ResetCodeUnsupported
	m["invalid_stream"] = ResetCodeUnsupported
	m["invalid_target"] = ResetCodeUnsupported
	m["plugin_not_staged"] = ResetCodeUnsupported
	m["invalid_argument"] = ResetCodeInvalidArgument
	m["file_exists"] = ResetCodeInvalidArgument
	m["already_exists"] = ResetCodeInvalidArgument
	m["path_not_found"] = ResetCodeInvalidArgument
	m["permission_denied"] = ResetCodeDenied
	m["io_error"] = ResetCodeIOFailed
	m["write_failed"] = ResetCodeIOFailed
	m["reset"] = ResetCodeClosed
	return m
}()

func ResetCodeName(code uint16) string {
	if name, ok := resetCodeToName[code]; ok {
		return name
	}
	return fmt.Sprintf("tunnel_error_0x%04x", code)
}

func ResetCodeFromString(name string) uint16 {
	if code, ok := nameToResetCode[strings.TrimSpace(name)]; ok {
		return code
	}
	return ResetCodeClosed
}

// MuxHello represents the 29-byte binary MUX_HELLO payload on StreamID=0 (Mode=0x1).
type MuxHello struct {
	MuxVersion            uint16
	RuntimeTier           uint8
	Flags                 uint16
	MaxTotalStreams       uint16
	ReservedAdminStreams  uint16
	MaxTunnelStreams      uint16
	InitialWindowBytes    uint32
	MaxWindowBytes        uint32
	SessionBufferBytes    uint32
	MaxConnectConcurrency uint16
	MaxChunkBytes         uint32
}

func DefaultControllerMuxHello() MuxHello {
	return MuxHello{
		MuxVersion:            MuxVersion,
		RuntimeTier:           0,
		Flags:                 MuxHelloFlagTunnelProxySupported | MuxHelloFlagInPlaceAEAD | MuxHelloFlagTunnelOpenAck | MuxHelloFlagStreamGzip,
		MaxTotalStreams:       DefaultMaxTotalStreams,
		ReservedAdminStreams:  DefaultReservedAdminStreams,
		MaxTunnelStreams:      DefaultMaxTunnelStreams,
		InitialWindowBytes:    DefaultInitialWindow,
		MaxWindowBytes:        DefaultMaxWindow,
		SessionBufferBytes:    DefaultSessionBufferBytes,
		MaxConnectConcurrency: DefaultMaxConnectConcurrency,
		MaxChunkBytes:         DefaultMaxChunkBytes,
	}
}

func (h MuxHello) TunnelSupported() bool {
	return (h.Flags & MuxHelloFlagTunnelProxySupported) != 0
}

func (h MuxHello) Encode() []byte {
	b := make([]byte, MuxHelloSize)
	ver := h.MuxVersion
	if ver == 0 {
		ver = MuxVersion
	}
	binary.BigEndian.PutUint16(b[0:2], ver)
	b[2] = h.RuntimeTier
	binary.BigEndian.PutUint16(b[3:5], h.Flags)
	binary.BigEndian.PutUint16(b[5:7], h.MaxTotalStreams)
	binary.BigEndian.PutUint16(b[7:9], h.ReservedAdminStreams)
	binary.BigEndian.PutUint16(b[9:11], h.MaxTunnelStreams)
	binary.BigEndian.PutUint32(b[11:15], h.InitialWindowBytes)
	binary.BigEndian.PutUint32(b[15:19], h.MaxWindowBytes)
	binary.BigEndian.PutUint32(b[19:23], h.SessionBufferBytes)
	binary.BigEndian.PutUint16(b[23:25], h.MaxConnectConcurrency)
	binary.BigEndian.PutUint32(b[25:29], h.MaxChunkBytes)
	return b
}

func DecodeMuxHello(raw []byte) (MuxHello, error) {
	if len(raw) != MuxHelloSize {
		return MuxHello{}, fmt.Errorf("mux: invalid MUX_HELLO length %d (want %d)", len(raw), MuxHelloSize)
	}
	h := MuxHello{
		MuxVersion:            binary.BigEndian.Uint16(raw[0:2]),
		RuntimeTier:           raw[2],
		Flags:                 binary.BigEndian.Uint16(raw[3:5]),
		MaxTotalStreams:       binary.BigEndian.Uint16(raw[5:7]),
		ReservedAdminStreams:  binary.BigEndian.Uint16(raw[7:9]),
		MaxTunnelStreams:      binary.BigEndian.Uint16(raw[9:11]),
		InitialWindowBytes:    binary.BigEndian.Uint32(raw[11:15]),
		MaxWindowBytes:        binary.BigEndian.Uint32(raw[15:19]),
		SessionBufferBytes:    binary.BigEndian.Uint32(raw[19:23]),
		MaxConnectConcurrency: binary.BigEndian.Uint16(raw[23:25]),
		MaxChunkBytes:         binary.BigEndian.Uint32(raw[25:29]),
	}
	if h.MuxVersion != MuxVersion {
		return MuxHello{}, fmt.Errorf("mux: unsupported MUX_HELLO version %d", h.MuxVersion)
	}
	return h, nil
}

// ReconcileMuxHello intersects local and remote MUX_HELLO capabilities.
func ReconcileMuxHello(local, remote MuxHello, carrierMaxFrame int) MuxHello {
	eff := remote
	eff.MuxVersion = MuxVersion
	eff.Flags = local.Flags & remote.Flags
	eff.MaxTotalStreams = minNonZeroU16(local.MaxTotalStreams, remote.MaxTotalStreams, DefaultMaxTotalStreams)
	eff.ReservedAdminStreams = minNonZeroU16(local.ReservedAdminStreams, remote.ReservedAdminStreams, DefaultReservedAdminStreams)
	if eff.ReservedAdminStreams >= eff.MaxTotalStreams {
		eff.ReservedAdminStreams = eff.MaxTotalStreams / 4
	}
	maxAvailTunnel := eff.MaxTotalStreams - eff.ReservedAdminStreams
	eff.MaxTunnelStreams = min(minNonZeroU16(local.MaxTunnelStreams, remote.MaxTunnelStreams, DefaultMaxTunnelStreams), maxAvailTunnel)
	eff.InitialWindowBytes = minNonZeroU32(local.InitialWindowBytes, remote.InitialWindowBytes, DefaultInitialWindow)
	eff.MaxWindowBytes = min(minNonZeroU32(local.MaxWindowBytes, remote.MaxWindowBytes, DefaultMaxWindow), MaxAllowedWindow)
	if eff.InitialWindowBytes > eff.MaxWindowBytes {
		eff.InitialWindowBytes = eff.MaxWindowBytes
	}
	eff.SessionBufferBytes = minNonZeroU32(local.SessionBufferBytes, remote.SessionBufferBytes, DefaultSessionBufferBytes)
	eff.MaxConnectConcurrency = minNonZeroU16(local.MaxConnectConcurrency, remote.MaxConnectConcurrency, DefaultMaxConnectConcurrency)
	eff.MaxChunkBytes = minNonZeroU32(local.MaxChunkBytes, remote.MaxChunkBytes, DefaultMaxChunkBytes)
	if carrierMaxFrame > 0 && int(eff.MaxChunkBytes) > carrierMaxFrame {
		eff.MaxChunkBytes = uint32(carrierMaxFrame)
	}
	return eff
}

func minNonZeroU16(a, b, fallback uint16) uint16 {
	switch {
	case a == 0 && b == 0:
		return fallback
	case a == 0:
		return b
	case b == 0:
		return a
	case a < b:
		return a
	default:
		return b
	}
}

func minNonZeroU32(a, b, fallback uint32) uint32 {
	switch {
	case a == 0 && b == 0:
		return fallback
	case a == 0:
		return b
	case b == 0:
		return a
	case a < b:
		return a
	default:
		return b
	}
}

// TunnelOpenRequest holds the binary fields of ModeStreamOpen with TargetType=0x01.
type TunnelOpenRequest struct {
	Version          uint8
	Family           uint8
	Port             uint16
	PolicyEpoch      uint16
	ConnectTimeoutMs uint32
	IdleTimeoutMs    uint32
	Host             string
}

func ValidateTunnelHost(host string) error {
	if host == "" || len(host) > 253 {
		return errors.New("mux: invalid tunnel host length")
	}
	for i := 0; i < len(host); i++ {
		c := host[i]
		if c <= 0x20 || c >= 0x7f {
			return fmt.Errorf("mux: invalid character 0x%02x in tunnel host", c)
		}
		switch c {
		case '/', '@', '[', ']', '%':
			return fmt.Errorf("mux: forbidden character %q in tunnel host", c)
		}
	}
	return nil
}

func EncodeTunnelOpen(req TunnelOpenRequest) ([]byte, error) {
	if err := ValidateTunnelHost(req.Host); err != nil {
		return nil, err
	}
	if req.Port == 0 {
		return nil, errors.New("mux: tunnel port must be 1..65535")
	}
	if req.Family != FamilyAny && req.Family != FamilyIPv4 && req.Family != FamilyIPv6 {
		return nil, fmt.Errorf("mux: invalid tunnel family %d", req.Family)
	}
	ver := req.Version
	if ver == 0 {
		ver = TunnelOpenVersion
	}
	b := make([]byte, 16+len(req.Host))
	b[0] = StreamTargetTunnel
	b[1] = ver
	b[2] = req.Family
	binary.BigEndian.PutUint16(b[3:5], req.Port)
	binary.BigEndian.PutUint16(b[5:7], req.PolicyEpoch)
	binary.BigEndian.PutUint32(b[7:11], req.ConnectTimeoutMs)
	binary.BigEndian.PutUint32(b[11:15], req.IdleTimeoutMs)
	b[15] = byte(len(req.Host))
	copy(b[16:], req.Host)
	return b, nil
}

func DecodeTunnelOpen(raw []byte) (TunnelOpenRequest, error) {
	if len(raw) < 17 || raw[0] != StreamTargetTunnel {
		return TunnelOpenRequest{}, errors.New("mux: truncated or invalid tunnel OPEN payload")
	}
	ver := raw[1]
	if ver != TunnelOpenVersion {
		return TunnelOpenRequest{}, fmt.Errorf("mux: unsupported tunnel OPEN version %d", ver)
	}
	family := raw[2]
	if family != FamilyAny && family != FamilyIPv4 && family != FamilyIPv6 {
		return TunnelOpenRequest{}, fmt.Errorf("mux: invalid tunnel family %d", family)
	}
	port := binary.BigEndian.Uint16(raw[3:5])
	if port == 0 {
		return TunnelOpenRequest{}, errors.New("mux: invalid tunnel port 0")
	}
	policyEpoch := binary.BigEndian.Uint16(raw[5:7])
	connectMs := binary.BigEndian.Uint32(raw[7:11])
	idleMs := binary.BigEndian.Uint32(raw[11:15])
	hostLen := int(raw[15])
	if hostLen == 0 || len(raw) != 16+hostLen {
		return TunnelOpenRequest{}, errors.New("mux: tunnel OPEN host length mismatch")
	}
	host := string(raw[16 : 16+hostLen])
	if err := ValidateTunnelHost(host); err != nil {
		return TunnelOpenRequest{}, err
	}
	return TunnelOpenRequest{
		Version:          ver,
		Family:           family,
		Port:             port,
		PolicyEpoch:      policyEpoch,
		ConnectTimeoutMs: connectMs,
		IdleTimeoutMs:    idleMs,
		Host:             host,
	}, nil
}

func EncodeGenericOpen(target string, args map[string]any) ([]byte, error) {
	if len(target) > 255 {
		return nil, errors.New("mux: stream target exceeds 255 bytes")
	}
	if args == nil {
		args = map[string]any{}
	}
	argsBytes, err := ntlv.EncodeMap(args)
	if err != nil {
		return nil, err
	}
	b := make([]byte, 2+len(target)+len(argsBytes))
	b[0] = StreamTargetGeneric
	b[1] = byte(len(target))
	copy(b[2:2+len(target)], target)
	copy(b[2+len(target):], argsBytes)
	return b, nil
}

func DecodeGenericOpen(raw []byte) (string, map[string]any, error) {
	if len(raw) < 2 || raw[0] != StreamTargetGeneric {
		return "", nil, errors.New("mux: invalid generic stream OPEN payload")
	}
	tLen := int(raw[1])
	if len(raw) < 2+tLen {
		return "", nil, errors.New("mux: truncated generic stream target")
	}
	target := string(raw[2 : 2+tLen])
	var args map[string]any
	if len(raw) > 2+tLen {
		var err error
		args, err = ntlv.DecodeMap(raw[2+tLen:])
		if err != nil {
			return "", nil, err
		}
	}
	return target, args, nil
}

// EncodeReset encodes a binary ModeStreamReset payload: [2B ErrorCode BE][UTF8 RawMessage <= 8192B].
func EncodeReset(code uint16, message string) []byte {
	msgBytes := []byte(message)
	if len(msgBytes) > MaxResetMessageBytes {
		suffix := fmt.Sprintf("... [truncated from %d bytes]", len(msgBytes))
		keep := max(MaxResetMessageBytes-len(suffix), 0)
		truncated := make([]byte, 0, MaxResetMessageBytes)
		truncated = append(truncated, msgBytes[:keep]...)
		truncated = append(truncated, suffix...)
		msgBytes = truncated
	}
	b := make([]byte, 2+len(msgBytes))
	binary.BigEndian.PutUint16(b[0:2], code)
	copy(b[2:], msgBytes)
	return b
}

func DecodeReset(raw []byte) (uint16, string, error) {
	if len(raw) < 2 {
		return 0, "", errors.New("mux: truncated binary RESET payload")
	}
	code := binary.BigEndian.Uint16(raw[0:2])
	msg := string(raw[2:])
	return code, msg, nil
}
