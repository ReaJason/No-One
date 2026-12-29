package cmdexec

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

const (
	DefaultPTYCols uint16 = 80
	DefaultPTYRows uint16 = 24
	MaxPTYCols     uint16 = 1000
	MaxPTYRows     uint16 = 500
	DefaultPTYTerm        = "xterm-256color"

	PtyFlagAllowPipeFallback uint8 = 0x01

	// Upstream STREAM_DATA sub_type bytes (control plane -> target)
	PtySubInput  uint8 = 0x01
	PtySubResize uint8 = 0x02
	PtySubSignal uint8 = 0x03

	// Downstream STREAM_DATA sub_type bytes (target -> control plane)
	PtySubReady  uint8 = 0x00
	PtySubOutput uint8 = 0x01
	PtySubExit   uint8 = 0x02

	PtySignalINT   uint8 = 2
	PtySignalKILL  uint8 = 9
	PtySignalTERM  uint8 = 15
	PtySignalWINCH uint8 = 28
)

type PTYOpenRequest struct {
	Cols              uint16            `json:"cols,omitempty"`
	Rows              uint16            `json:"rows,omitempty"`
	Shell             string            `json:"shell,omitempty"`
	Cwd               string            `json:"cwd,omitempty"`
	Env               map[string]string `json:"env,omitempty"`
	Term              string            `json:"term,omitempty"`
	AllowPipeFallback bool              `json:"allow_pipe_fallback,omitempty"`
	// EnforceOpsec is set by WebAPI before opening an interactive PTY session.
	EnforceOpsec bool `json:"-"`
}

type PTYResizeRequest struct {
	Cols uint16 `json:"cols"`
	Rows uint16 `json:"rows"`
}

type PTYSignalRequest struct {
	Signal int    `json:"signal,omitempty"`
	Name   string `json:"name,omitempty"`
}

type PTYReadyInfo struct {
	PTYMode string `json:"pty_mode"`
	PID     int    `json:"pid"`
	Shell   string `json:"shell"`
	Cols    uint16 `json:"cols"`
	Rows    uint16 `json:"rows"`
}

type PTYExitInfo struct {
	ExitCode int32  `json:"exit_code"`
	Message  string `json:"message,omitempty"`
}

type PTYSessionInfo struct {
	PTYID     string `json:"pty_id"`
	SiteID    string `json:"site_id"`
	PTYMode   string `json:"pty_mode"`
	PID       int    `json:"pid,omitempty"`
	Shell     string `json:"shell,omitempty"`
	Cols      uint16 `json:"cols"`
	Rows      uint16 `json:"rows"`
	CreatedAt string `json:"created_at"`
	Active    bool   `json:"active"`
}

type PTYMessage struct {
	Type       string `json:"type"`
	PTYID      string `json:"pty_id,omitempty"`
	Data       string `json:"data,omitempty"`
	DataB64    string `json:"data_b64,omitempty"`
	Cols       uint16 `json:"cols,omitempty"`
	Rows       uint16 `json:"rows,omitempty"`
	Signal     int    `json:"signal,omitempty"`
	SignalName string `json:"signal_name,omitempty"`
	ExitCode   *int   `json:"exit_code,omitempty"`
	PTYMode    string `json:"pty_mode,omitempty"`
	PID        int    `json:"pid,omitempty"`
	Shell      string `json:"shell,omitempty"`
	ErrorCode  string `json:"error_code,omitempty"`
	Error      string `json:"error,omitempty"`
}

type PTYDownstreamFrame struct {
	SubType uint8
	Ready   *PTYReadyInfo
	Output  []byte
	Exit    *PTYExitInfo
}

type PTYUpstreamFrame struct {
	SubType uint8
	Input   []byte
	Cols    uint16
	Rows    uint16
	Signal  uint8
}

func NormalizePTYOpenRequest(req PTYOpenRequest) (PTYOpenRequest, error) {
	if req.Cols == 0 {
		req.Cols = DefaultPTYCols
	} else if req.Cols > MaxPTYCols {
		req.Cols = MaxPTYCols
	}
	if req.Rows == 0 {
		req.Rows = DefaultPTYRows
	} else if req.Rows > MaxPTYRows {
		req.Rows = MaxPTYRows
	}
	req.Shell = strings.TrimSpace(req.Shell)
	req.Cwd = strings.TrimSpace(req.Cwd)
	req.Term = strings.TrimSpace(req.Term)
	if req.Term == "" {
		req.Term = DefaultPTYTerm
	}
	if strings.ContainsRune(req.Shell, '\x00') || strings.ContainsRune(req.Cwd, '\x00') || strings.ContainsRune(req.Term, '\x00') {
		return PTYOpenRequest{}, &Error{Code: "invalid_argument", Message: "pty request fields must not contain NUL bytes"}
	}
	for k, v := range req.Env {
		if strings.TrimSpace(k) == "" || strings.ContainsAny(k, "=\x00") || strings.ContainsRune(v, '\x00') {
			return PTYOpenRequest{}, &Error{Code: "invalid_argument", Message: fmt.Sprintf("invalid pty env key %q", k)}
		}
	}
	return req, nil
}

func NormalizePTYSize(cols, rows uint16) (uint16, uint16, error) {
	if cols == 0 || rows == 0 {
		return 0, 0, &Error{Code: "invalid_argument", Message: "pty cols and rows must be greater than zero"}
	}
	if cols > MaxPTYCols {
		cols = MaxPTYCols
	}
	if rows > MaxPTYRows {
		rows = MaxPTYRows
	}
	return cols, rows, nil
}

func NormalizePTYSignal(sig int, name string) (uint8, error) {
	if sig != 0 {
		switch uint8(sig) {
		case PtySignalINT, PtySignalKILL, PtySignalTERM, PtySignalWINCH:
			if sig > 0 && sig <= 255 {
				return uint8(sig), nil
			}
		}
		return 0, &Error{Code: "invalid_argument", Message: fmt.Sprintf("unsupported pty signal %d (expected SIGINT=2, SIGKILL=9, SIGTERM=15, SIGWINCH=28)", sig)}
	}
	switch strings.ToUpper(strings.TrimSpace(name)) {
	case "INT", "SIGINT":
		return PtySignalINT, nil
	case "KILL", "SIGKILL":
		return PtySignalKILL, nil
	case "TERM", "SIGTERM":
		return PtySignalTERM, nil
	case "WINCH", "SIGWINCH":
		return PtySignalWINCH, nil
	default:
		return 0, &Error{Code: "invalid_argument", Message: fmt.Sprintf("unsupported pty signal %q", name)}
	}
}

func EncodePTYOpenMetadata(req PTYOpenRequest) ([]byte, error) {
	norm, err := NormalizePTYOpenRequest(req)
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(norm.Env))
	for k := range norm.Env {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	appendStr16 := func(dst []byte, s string) ([]byte, error) {
		if len(s) > 0xFFFF {
			return nil, &Error{Code: "invalid_argument", Message: "pty metadata field exceeds 65535 bytes"}
		}
		dst = binary.BigEndian.AppendUint16(dst, uint16(len(s)))
		return append(dst, s...), nil
	}

	out := make([]byte, 0, 64+len(norm.Shell)+len(norm.Cwd)+len(norm.Term))
	out = binary.BigEndian.AppendUint16(out, norm.Cols)
	out = binary.BigEndian.AppendUint16(out, norm.Rows)
	if out, err = appendStr16(out, norm.Shell); err != nil {
		return nil, err
	}
	if out, err = appendStr16(out, norm.Cwd); err != nil {
		return nil, err
	}
	if len(keys) > 0xFFFF {
		return nil, &Error{Code: "invalid_argument", Message: "pty env count exceeds 65535"}
	}
	out = binary.BigEndian.AppendUint16(out, uint16(len(keys)))
	for _, k := range keys {
		if out, err = appendStr16(out, k); err != nil {
			return nil, err
		}
		if out, err = appendStr16(out, norm.Env[k]); err != nil {
			return nil, err
		}
	}
	if out, err = appendStr16(out, norm.Term); err != nil {
		return nil, err
	}
	var flags uint8
	if norm.AllowPipeFallback {
		flags |= PtyFlagAllowPipeFallback
	}
	out = append(out, flags)
	return out, nil
}

func DecodePTYOpenMetadata(raw []byte) (PTYOpenRequest, error) {
	pos := 0
	readU16 := func() (uint16, error) {
		if pos+2 > len(raw) {
			return 0, &Error{Code: "invalid_argument", Message: "truncated pty metadata"}
		}
		v := binary.BigEndian.Uint16(raw[pos : pos+2])
		pos += 2
		return v, nil
	}
	readStr16 := func() (string, error) {
		n, err := readU16()
		if err != nil {
			return "", err
		}
		if pos+int(n) > len(raw) {
			return "", &Error{Code: "invalid_argument", Message: "truncated pty metadata string"}
		}
		s := string(raw[pos : pos+int(n)])
		pos += int(n)
		return s, nil
	}

	cols, err := readU16()
	if err != nil {
		return PTYOpenRequest{}, err
	}
	rows, err := readU16()
	if err != nil {
		return PTYOpenRequest{}, err
	}
	shell, err := readStr16()
	if err != nil {
		return PTYOpenRequest{}, err
	}
	cwd, err := readStr16()
	if err != nil {
		return PTYOpenRequest{}, err
	}
	envCount, err := readU16()
	if err != nil {
		return PTYOpenRequest{}, err
	}
	var env map[string]string
	if envCount > 0 {
		env = make(map[string]string, envCount)
		for range envCount {
			k, err := readStr16()
			if err != nil {
				return PTYOpenRequest{}, err
			}
			v, err := readStr16()
			if err != nil {
				return PTYOpenRequest{}, err
			}
			env[k] = v
		}
	}
	term, err := readStr16()
	if err != nil {
		return PTYOpenRequest{}, err
	}
	if pos >= len(raw) {
		return PTYOpenRequest{}, &Error{Code: "invalid_argument", Message: "missing pty flags byte"}
	}
	flags := raw[pos]
	pos++
	if pos != len(raw) {
		return PTYOpenRequest{}, &Error{Code: "invalid_argument", Message: "trailing bytes in pty metadata"}
	}
	return PTYOpenRequest{
		Cols:              cols,
		Rows:              rows,
		Shell:             shell,
		Cwd:               cwd,
		Env:               env,
		Term:              term,
		AllowPipeFallback: (flags & PtyFlagAllowPipeFallback) != 0,
	}, nil
}

func EncodePTYInputFrame(data []byte) []byte {
	out := make([]byte, 1+len(data))
	out[0] = PtySubInput
	copy(out[1:], data)
	return out
}

func EncodePTYResizeFrame(cols, rows uint16) ([]byte, error) {
	c, r, err := NormalizePTYSize(cols, rows)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 5)
	out[0] = PtySubResize
	binary.BigEndian.PutUint16(out[1:3], c)
	binary.BigEndian.PutUint16(out[3:5], r)
	return out, nil
}

func EncodePTYSignalFrame(sig uint8) []byte {
	return []byte{PtySubSignal, sig}
}

func DecodePTYUpstreamFrame(raw []byte) (PTYUpstreamFrame, error) {
	if len(raw) == 0 {
		return PTYUpstreamFrame{}, &Error{Code: "invalid_argument", Message: "empty pty upstream frame"}
	}
	sub := raw[0]
	payload := raw[1:]
	switch sub {
	case PtySubInput:
		cp := make([]byte, len(payload))
		copy(cp, payload)
		return PTYUpstreamFrame{SubType: sub, Input: cp}, nil
	case PtySubResize:
		if len(payload) != 4 {
			return PTYUpstreamFrame{}, &Error{Code: "invalid_argument", Message: fmt.Sprintf("invalid pty resize payload length %d", len(payload))}
		}
		return PTYUpstreamFrame{
			SubType: sub,
			Cols:    binary.BigEndian.Uint16(payload[0:2]),
			Rows:    binary.BigEndian.Uint16(payload[2:4]),
		}, nil
	case PtySubSignal:
		if len(payload) != 1 {
			return PTYUpstreamFrame{}, &Error{Code: "invalid_argument", Message: fmt.Sprintf("invalid pty signal payload length %d", len(payload))}
		}
		return PTYUpstreamFrame{SubType: sub, Signal: payload[0]}, nil
	default:
		return PTYUpstreamFrame{}, &Error{Code: "invalid_argument", Message: fmt.Sprintf("unknown pty upstream subframe 0x%02x", sub)}
	}
}

func EncodePTYReadyFrame(info PTYReadyInfo) ([]byte, error) {
	raw, err := json.Marshal(info)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 1+len(raw))
	out[0] = PtySubReady
	copy(out[1:], raw)
	return out, nil
}

func EncodePTYOutputFrame(data []byte) []byte {
	out := make([]byte, 1+len(data))
	out[0] = PtySubOutput
	copy(out[1:], data)
	return out
}

func EncodePTYExitFrame(exitCode int32, msg string) []byte {
	out := make([]byte, 5+len(msg))
	out[0] = PtySubExit
	binary.BigEndian.PutUint32(out[1:5], uint32(exitCode))
	copy(out[5:], msg)
	return out
}

func DecodePTYDownstreamFrame(raw []byte) (PTYDownstreamFrame, error) {
	if len(raw) == 0 {
		return PTYDownstreamFrame{}, &Error{Code: "invalid_argument", Message: "empty pty downstream frame"}
	}
	sub := raw[0]
	payload := raw[1:]
	switch sub {
	case PtySubReady:
		var info PTYReadyInfo
		if err := json.Unmarshal(payload, &info); err != nil {
			return PTYDownstreamFrame{}, &Error{Code: "decode_failed", Message: "invalid pty ready json: " + err.Error()}
		}
		return PTYDownstreamFrame{SubType: sub, Ready: &info}, nil
	case PtySubOutput:
		cp := make([]byte, len(payload))
		copy(cp, payload)
		return PTYDownstreamFrame{SubType: sub, Output: cp}, nil
	case PtySubExit:
		if len(payload) < 4 {
			return PTYDownstreamFrame{}, &Error{Code: "invalid_argument", Message: "truncated pty exit frame"}
		}
		code := int32(binary.BigEndian.Uint32(payload[0:4]))
		msg := strings.TrimSpace(string(payload[4:]))
		return PTYDownstreamFrame{
			SubType: sub,
			Exit:    &PTYExitInfo{ExitCode: code, Message: msg},
		}, nil
	default:
		return PTYDownstreamFrame{}, &Error{Code: "invalid_argument", Message: fmt.Sprintf("unknown pty downstream subframe 0x%02x", sub)}
	}
}
