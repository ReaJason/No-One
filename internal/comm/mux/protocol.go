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
	MuxHelloFlagPTYSupported         uint16 = 0x0020
	MuxHelloFlagUDPTunnelSupported   uint16 = 0x0040
	MuxHelloFlagReverseBindSupported uint16 = 0x0080

	StreamTargetGeneric       uint8 = 0x00
	StreamTargetTunnel        uint8 = 0x01
	StreamTargetPTY           uint8 = 0x02
	StreamTargetUDPTunnel     uint8 = 0x03
	StreamTargetReverseAccept uint8 = 0x04

	PtySubReady  uint8 = 0x00
	PtySubInput  uint8 = 0x01
	PtySubOutput uint8 = 0x01
	PtySubResize uint8 = 0x02
	PtySubExit   uint8 = 0x02
	PtySubSignal uint8 = 0x03

	PtyFlagAllowPipeFallback uint8 = 0x01

	UDPAddrIPv4   uint8 = 0x01
	UDPAddrDomain uint8 = 0x03
	UDPAddrIPv6   uint8 = 0x04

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
		Flags:                 MuxHelloFlagTunnelProxySupported | MuxHelloFlagInPlaceAEAD | MuxHelloFlagTunnelOpenAck | MuxHelloFlagStreamGzip | MuxHelloFlagPTYSupported | MuxHelloFlagUDPTunnelSupported | MuxHelloFlagReverseBindSupported,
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

func (h MuxHello) PTYSupported() bool {
	return (h.Flags & MuxHelloFlagPTYSupported) != 0
}

func (h MuxHello) UDPTunnelSupported() bool {
	return (h.Flags & MuxHelloFlagUDPTunnelSupported) != 0
}

func (h MuxHello) ReverseBindSupported() bool {
	return (h.Flags & MuxHelloFlagReverseBindSupported) != 0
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

type PtyOpenRequest struct {
	Cols              uint16
	Rows              uint16
	Shell             string
	Cwd               string
	Env               map[string]string
	Term              string
	AllowPipeFallback bool
}

func EncodePtyOpen(req PtyOpenRequest) ([]byte, error) {
	cols := req.Cols
	if cols == 0 {
		cols = 80
	}
	rows := req.Rows
	if rows == 0 {
		rows = 24
	}
	term := req.Term
	if term == "" {
		term = "xterm-256color"
	}
	shellB := []byte(req.Shell)
	cwdB := []byte(req.Cwd)
	termB := []byte(term)
	if len(shellB) > 65535 || len(cwdB) > 65535 || len(termB) > 65535 || len(req.Env) > 65535 {
		return nil, errors.New("mux: PTY open metadata exceeds uint16 bounds")
	}
	size := 1 + 2 + 2 + 2 + len(shellB) + 2 + len(cwdB) + 2 + 2 + len(termB) + 1
	for k, v := range req.Env {
		if len(k) > 65535 || len(v) > 65535 {
			return nil, errors.New("mux: PTY env entry exceeds uint16 bounds")
		}
		size += 2 + len(k) + 2 + len(v)
	}
	b := make([]byte, 0, size)
	b = append(b, StreamTargetPTY)
	b = binary.BigEndian.AppendUint16(b, cols)
	b = binary.BigEndian.AppendUint16(b, rows)
	b = binary.BigEndian.AppendUint16(b, uint16(len(shellB)))
	b = append(b, shellB...)
	b = binary.BigEndian.AppendUint16(b, uint16(len(cwdB)))
	b = append(b, cwdB...)
	b = binary.BigEndian.AppendUint16(b, uint16(len(req.Env)))
	for k, v := range req.Env {
		b = binary.BigEndian.AppendUint16(b, uint16(len(k)))
		b = append(b, k...)
		b = binary.BigEndian.AppendUint16(b, uint16(len(v)))
		b = append(b, v...)
	}
	b = binary.BigEndian.AppendUint16(b, uint16(len(termB)))
	b = append(b, termB...)
	var flags uint8
	if req.AllowPipeFallback {
		flags |= PtyFlagAllowPipeFallback
	}
	b = append(b, flags)
	return b, nil
}

func DecodePtyOpen(raw []byte) (PtyOpenRequest, error) {
	if len(raw) < 12 || raw[0] != StreamTargetPTY {
		return PtyOpenRequest{}, errors.New("mux: invalid PTY OPEN payload")
	}
	off := 1
	cols := binary.BigEndian.Uint16(raw[off : off+2])
	rows := binary.BigEndian.Uint16(raw[off+2 : off+4])
	off += 4
	if off+2 > len(raw) {
		return PtyOpenRequest{}, errors.New("mux: truncated PTY shell len")
	}
	shellLen := int(binary.BigEndian.Uint16(raw[off : off+2]))
	off += 2
	if off+shellLen+2 > len(raw) {
		return PtyOpenRequest{}, errors.New("mux: truncated PTY shell")
	}
	shell := string(raw[off : off+shellLen])
	off += shellLen
	cwdLen := int(binary.BigEndian.Uint16(raw[off : off+2]))
	off += 2
	if off+cwdLen+2 > len(raw) {
		return PtyOpenRequest{}, errors.New("mux: truncated PTY cwd")
	}
	cwd := string(raw[off : off+cwdLen])
	off += cwdLen
	envCnt := int(binary.BigEndian.Uint16(raw[off : off+2]))
	off += 2
	var env map[string]string
	if envCnt > 0 {
		env = make(map[string]string, envCnt)
		for range envCnt {
			if off+2 > len(raw) {
				return PtyOpenRequest{}, errors.New("mux: truncated PTY env key len")
			}
			kLen := int(binary.BigEndian.Uint16(raw[off : off+2]))
			off += 2
			if off+kLen+2 > len(raw) {
				return PtyOpenRequest{}, errors.New("mux: truncated PTY env key")
			}
			k := string(raw[off : off+kLen])
			off += kLen
			vLen := int(binary.BigEndian.Uint16(raw[off : off+2]))
			off += 2
			if off+vLen > len(raw) {
				return PtyOpenRequest{}, errors.New("mux: truncated PTY env val")
			}
			env[k] = string(raw[off : off+vLen])
			off += vLen
		}
	}
	if off+2 > len(raw) {
		return PtyOpenRequest{}, errors.New("mux: truncated PTY term len")
	}
	termLen := int(binary.BigEndian.Uint16(raw[off : off+2]))
	off += 2
	if off+termLen+1 != len(raw) {
		return PtyOpenRequest{}, errors.New("mux: PTY term/flags length mismatch")
	}
	term := string(raw[off : off+termLen])
	flags := raw[off+termLen]
	return PtyOpenRequest{
		Cols:              cols,
		Rows:              rows,
		Shell:             shell,
		Cwd:               cwd,
		Env:               env,
		Term:              term,
		AllowPipeFallback: (flags & PtyFlagAllowPipeFallback) != 0,
	}, nil
}

type UDPOpenRequest struct {
	Version       uint8
	Family        uint8
	IdleTimeoutMs uint32
}

func EncodeUDPOpen(req UDPOpenRequest) ([]byte, error) {
	if req.Family != FamilyAny && req.Family != FamilyIPv4 && req.Family != FamilyIPv6 {
		return nil, fmt.Errorf("mux: invalid UDP tunnel family %d", req.Family)
	}
	ver := req.Version
	if ver == 0 {
		ver = TunnelOpenVersion
	}
	b := make([]byte, 8)
	b[0] = StreamTargetUDPTunnel
	b[1] = ver
	b[2] = req.Family
	b[3] = 0
	binary.BigEndian.PutUint32(b[4:8], req.IdleTimeoutMs)
	return b, nil
}

func DecodeUDPOpen(raw []byte) (UDPOpenRequest, error) {
	if len(raw) != 8 || raw[0] != StreamTargetUDPTunnel {
		return UDPOpenRequest{}, errors.New("mux: invalid UDP tunnel OPEN payload")
	}
	if raw[1] != TunnelOpenVersion {
		return UDPOpenRequest{}, fmt.Errorf("mux: unsupported UDP tunnel version %d", raw[1])
	}
	family := raw[2]
	if family != FamilyAny && family != FamilyIPv4 && family != FamilyIPv6 {
		return UDPOpenRequest{}, fmt.Errorf("mux: invalid UDP tunnel family %d", family)
	}
	return UDPOpenRequest{
		Version:       raw[1],
		Family:        family,
		IdleTimeoutMs: binary.BigEndian.Uint32(raw[4:8]),
	}, nil
}

type UDPDatagram struct {
	Atyp    uint8
	Addr    []byte // 4 bytes (IPv4), 16 bytes (IPv6), or ASCII domain bytes
	Port    uint16
	Payload []byte
}

func EncodeUDPDatagram(d UDPDatagram) ([]byte, error) {
	if len(d.Payload) > 65535 {
		return nil, errors.New("mux: UDP payload exceeds 65535 bytes")
	}
	if d.Port == 0 {
		return nil, errors.New("mux: UDP port must be 1..65535")
	}
	switch d.Atyp {
	case UDPAddrIPv4:
		if len(d.Addr) != 4 {
			return nil, errors.New("mux: UDP IPv4 addr must be 4 bytes")
		}
		out := make([]byte, 1+4+2+2+len(d.Payload))
		out[0] = UDPAddrIPv4
		copy(out[1:5], d.Addr)
		binary.BigEndian.PutUint16(out[5:7], d.Port)
		binary.BigEndian.PutUint16(out[7:9], uint16(len(d.Payload)))
		copy(out[9:], d.Payload)
		return out, nil
	case UDPAddrIPv6:
		if len(d.Addr) != 16 {
			return nil, errors.New("mux: UDP IPv6 addr must be 16 bytes")
		}
		out := make([]byte, 1+16+2+2+len(d.Payload))
		out[0] = UDPAddrIPv6
		copy(out[1:17], d.Addr)
		binary.BigEndian.PutUint16(out[17:19], d.Port)
		binary.BigEndian.PutUint16(out[19:21], uint16(len(d.Payload)))
		copy(out[21:], d.Payload)
		return out, nil
	case UDPAddrDomain:
		if len(d.Addr) == 0 || len(d.Addr) > 253 {
			return nil, errors.New("mux: UDP domain length out of range")
		}
		if err := ValidateTunnelHost(string(d.Addr)); err != nil {
			return nil, err
		}
		out := make([]byte, 2+len(d.Addr)+2+2+len(d.Payload))
		out[0] = UDPAddrDomain
		out[1] = byte(len(d.Addr))
		off := 2 + copy(out[2:], d.Addr)
		binary.BigEndian.PutUint16(out[off:off+2], d.Port)
		binary.BigEndian.PutUint16(out[off+2:off+4], uint16(len(d.Payload)))
		copy(out[off+4:], d.Payload)
		return out, nil
	default:
		return nil, fmt.Errorf("mux: unsupported UDP atyp 0x%02x", d.Atyp)
	}
}

func DecodeUDPDatagram(raw []byte) (UDPDatagram, error) {
	if len(raw) < 9 {
		return UDPDatagram{}, errors.New("mux: truncated UDP datagram frame")
	}
	atyp := raw[0]
	var addr []byte
	var off int
	switch atyp {
	case UDPAddrIPv4:
		if len(raw) < 9 {
			return UDPDatagram{}, errors.New("mux: truncated IPv4 UDP datagram")
		}
		addr = append([]byte(nil), raw[1:5]...)
		off = 5
	case UDPAddrIPv6:
		if len(raw) < 21 {
			return UDPDatagram{}, errors.New("mux: truncated IPv6 UDP datagram")
		}
		addr = append([]byte(nil), raw[1:17]...)
		off = 17
	case UDPAddrDomain:
		dlen := int(raw[1])
		if dlen == 0 || len(raw) < 2+dlen+4 {
			return UDPDatagram{}, errors.New("mux: truncated domain UDP datagram")
		}
		addr = append([]byte(nil), raw[2:2+dlen]...)
		off = 2 + dlen
	default:
		return UDPDatagram{}, fmt.Errorf("mux: unsupported UDP atyp 0x%02x", atyp)
	}
	port := binary.BigEndian.Uint16(raw[off : off+2])
	dlen := int(binary.BigEndian.Uint16(raw[off+2 : off+4]))
	off += 4
	if off+dlen != len(raw) {
		return UDPDatagram{}, errors.New("mux: UDP datagram length mismatch")
	}
	payload := append([]byte(nil), raw[off:off+dlen]...)
	return UDPDatagram{
		Atyp:    atyp,
		Addr:    addr,
		Port:    port,
		Payload: payload,
	}, nil
}

type BindOpenRequest struct {
	BindID       uint32
	BindHost     string
	BindPort     uint16
	TargetHost   string
	TargetPort   uint16
	SingleAccept bool
}

type BindAckResponse struct {
	BindID       uint32
	OK           bool
	BoundHost    string
	BoundPort    uint16
	ErrorCode    string
	ErrorMessage string
}

type ReverseAcceptInfo struct {
	BindID   uint32
	Atyp     uint8
	PeerAddr []byte
	PeerPort uint16
}

func EncodeReverseAccept(info ReverseAcceptInfo) ([]byte, error) {
	var addrLen int
	switch info.Atyp {
	case UDPAddrIPv4:
		addrLen = 4
	case UDPAddrIPv6:
		addrLen = 16
	default:
		return nil, fmt.Errorf("mux: unsupported reverse accept atyp 0x%02x", info.Atyp)
	}
	if len(info.PeerAddr) != addrLen {
		return nil, errors.New("mux: reverse accept peer addr length mismatch")
	}
	b := make([]byte, 1+4+1+addrLen+2)
	b[0] = StreamTargetReverseAccept
	binary.BigEndian.PutUint32(b[1:5], info.BindID)
	b[5] = info.Atyp
	copy(b[6:6+addrLen], info.PeerAddr)
	binary.BigEndian.PutUint16(b[6+addrLen:8+addrLen], info.PeerPort)
	return b, nil
}

func DecodeReverseAccept(raw []byte) (ReverseAcceptInfo, error) {
	if len(raw) < 12 || raw[0] != StreamTargetReverseAccept {
		return ReverseAcceptInfo{}, errors.New("mux: invalid reverse accept OPEN payload")
	}
	bindID := binary.BigEndian.Uint32(raw[1:5])
	atyp := raw[5]
	var addrLen int
	switch atyp {
	case UDPAddrIPv4:
		addrLen = 4
	case UDPAddrIPv6:
		addrLen = 16
	default:
		return ReverseAcceptInfo{}, fmt.Errorf("mux: unsupported reverse accept atyp 0x%02x", atyp)
	}
	if len(raw) != 8+addrLen {
		return ReverseAcceptInfo{}, errors.New("mux: reverse accept length mismatch")
	}
	return ReverseAcceptInfo{
		BindID:   bindID,
		Atyp:     atyp,
		PeerAddr: append([]byte(nil), raw[6:6+addrLen]...),
		PeerPort: binary.BigEndian.Uint16(raw[6+addrLen : 8+addrLen]),
	}, nil
}
