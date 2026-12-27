package javaexec

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"
)

const (
	DefaultBOFEntry = "go"
	MaxBOFArgBytes  = 1024 * 1024
)

type BOFArg struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

type JavaExecNativeBOFRequest struct {
	BOFBytesB64    string   `json:"bof_bytes_b64,omitempty"`
	BOFBytesHex    string   `json:"bof_bytes_hex,omitempty"`
	BOFPath        string   `json:"bof_path,omitempty"`
	BOFEntry       string   `json:"bof_entry,omitempty"`
	Args           []BOFArg `json:"args,omitempty"`
	BOFArgsB64     string   `json:"bof_args_b64,omitempty"`
	TimeoutMS      uint32   `json:"timeout_ms,omitempty"`
	MemoryLoadMode string   `json:"memory_load_mode,omitempty"`
	StagingPath    string   `json:"staging_path,omitempty"`
}

type JavaExecNativeBOFResult struct {
	OK             bool   `json:"ok"`
	ExitCode       int    `json:"exit_code"`
	Output         string `json:"output"`
	Stdout         string `json:"stdout,omitempty"`
	Stderr         string `json:"stderr,omitempty"`
	LoadMethod     string `json:"load_method,omitempty"`
	NoExecBypassed bool   `json:"noexec_bypassed,omitempty"`
	DurationMS     int64  `json:"duration_ms"`
	Truncated      bool   `json:"truncated,omitempty"`
	ErrorCode      string `json:"error_code,omitempty"`
	ErrorMessage   string `json:"error_message,omitempty"`
}

type NativeProbeResult struct {
	HostID                string   `json:"host_id,omitempty"`
	OSName                string   `json:"os_name,omitempty"`
	OSArch                string   `json:"os_arch,omitempty"`
	PEArch                string   `json:"pe_arch,omitempty"`
	OSBuild               int      `json:"os_build,omitempty"`
	TokenPrivileges       []string `json:"token_privileges,omitempty"`
	Bits                  string   `json:"bits,omitempty"`
	StagingDir            string   `json:"staging_dir,omitempty"`
	StagingWritable       bool     `json:"staging_writable"`
	StagingNoExec         string   `json:"staging_noexec,omitempty"`
	HelperAvailable       bool     `json:"helper_available"`
	HelperStaged          bool     `json:"helper_staged"`
	MemoryLoadMode        string   `json:"memory_load_mode,omitempty"`
	LoadMethod            string   `json:"load_method,omitempty"`
	FFMAvailable          bool     `json:"ffm_available"`
	MemfdAvailable        bool     `json:"memfd_available"`
	NativeAccessPermitted bool     `json:"native_access_permitted"`
	JavaMajor             int      `json:"java_major,omitempty"`
	NoExecBypassed        bool     `json:"noexec_bypassed,omitempty"`
}

type NativePayloadRequest struct {
	PayloadB64       string `json:"payload_b64,omitempty"`
	PayloadHex       string `json:"payload_hex,omitempty"`
	PayloadPath      string `json:"payload_path,omitempty"`
	DeclaredOS       string `json:"declared_os,omitempty"`
	DeclaredArch     string `json:"declared_arch,omitempty"`
	DeclaredBits     string `json:"declared_bits,omitempty"`
	EntryOffset      int    `json:"entry_offset,omitempty"`
	ExportName       string `json:"export_name,omitempty"`
	ArgText          string `json:"arg_text,omitempty"`
	ArgTextSupported bool   `json:"arg_text_supported,omitempty"`
	ExecutionMode    string `json:"execution_mode,omitempty"`
	ConfirmInProcess bool   `json:"confirm_in_process,omitempty"`
	MemoryLoadMode   string `json:"memory_load_mode,omitempty"`
	StagingPath      string `json:"staging_path,omitempty"`
	TimeoutMS        uint32 `json:"timeout_ms,omitempty"`
}

type JNARuntimeRequest struct {
	Action         string         `json:"action,omitempty"`
	StagingPath    string         `json:"staging_path,omitempty"`
	Force          bool           `json:"force,omitempty"`
	MemoryLoadMode string         `json:"memory_load_mode,omitempty"`
	ToolID         string         `json:"tool_id,omitempty"`
	ConsumerID     string         `json:"consumer_id,omitempty"`
	LeaseID        string         `json:"lease_id,omitempty"`
	ToolAction     string         `json:"tool_action,omitempty"`
	CallArgs       map[string]any `json:"call_args,omitempty"`
}

func NormalizeMemoryLoadMode(raw string) (string, error) {
	mode := strings.ToLower(strings.TrimSpace(raw))
	if mode == "" {
		return MemoryLoadAuto, nil
	}
	switch mode {
	case MemoryLoadAuto, MemoryLoadMemfd, MemoryLoadDisk:
		return mode, nil
	default:
		return "", &Error{
			Code:    "invalid_argument",
			Message: fmt.Sprintf("unsupported memory_load_mode %q (expected auto, memfd, or disk)", raw),
		}
	}
}

func NormalizeNativePERequest(req NativePayloadRequest) (NativePayloadRequest, error) {
	mode, err := NormalizeMemoryLoadMode(req.MemoryLoadMode)
	if err != nil {
		return NativePayloadRequest{}, err
	}
	req.MemoryLoadMode = mode
	req.ExportName = strings.TrimSpace(req.ExportName)
	req.StagingPath = strings.TrimSpace(req.StagingPath)
	req.PayloadPath = strings.TrimSpace(req.PayloadPath)
	if strings.ContainsRune(req.ArgText, '\x00') {
		return NativePayloadRequest{}, &Error{Code: "invalid_argument", Message: "arg_text must not contain NUL bytes"}
	}
	req.ArgTextSupported = true
	return req, nil
}

func NormalizeBOFRequest(req JavaExecNativeBOFRequest) (JavaExecNativeBOFRequest, error) {
	mode, err := NormalizeMemoryLoadMode(req.MemoryLoadMode)
	if err != nil {
		return JavaExecNativeBOFRequest{}, err
	}
	req.MemoryLoadMode = mode
	req.BOFEntry = strings.TrimSpace(req.BOFEntry)
	if req.BOFEntry == "" {
		req.BOFEntry = DefaultBOFEntry
	}
	if strings.ContainsRune(req.BOFEntry, '\x00') {
		return JavaExecNativeBOFRequest{}, &Error{Code: "invalid_argument", Message: "bof_entry must not contain NUL bytes"}
	}
	req.BOFPath = strings.TrimSpace(req.BOFPath)
	req.StagingPath = strings.TrimSpace(req.StagingPath)
	if req.TimeoutMS == 0 {
		req.TimeoutMS = DefaultHelperTimeoutMS
	}
	if req.TimeoutMS > MaxHelperTimeoutMS {
		req.TimeoutMS = MaxHelperTimeoutMS
	}
	return req, nil
}

// DetectCOFFMachine inspects a raw Windows COFF object (.o/.obj) and returns "x86_64" or "x86".
func DetectCOFFMachine(raw []byte) (string, error) {
	if len(raw) < 20 {
		return "", &Error{Code: "invalid_payload", Message: "COFF object is smaller than 20-byte IMAGE_FILE_HEADER"}
	}
	if raw[0] == 'M' && raw[1] == 'Z' {
		return "", &Error{Code: "invalid_payload", Message: "COFF BOF expected, got PE/MZ executable"}
	}
	machine := binary.LittleEndian.Uint16(raw[0:2])
	var arch string
	switch machine {
	case 0x8664:
		arch = "x86_64"
	case 0x014c:
		arch = "x86"
	default:
		return "", &Error{
			Code:    "unsupported_platform",
			Message: fmt.Sprintf("unsupported COFF machine 0x%04x (expected x86 0x014c or x86_64 0x8664)", machine),
		}
	}
	numSections := binary.LittleEndian.Uint16(raw[2:4])
	if numSections == 0 || numSections > 256 {
		return "", &Error{Code: "invalid_payload", Message: fmt.Sprintf("invalid COFF section count %d", numSections)}
	}
	sizeOfOptHdr := binary.LittleEndian.Uint16(raw[16:18])
	if 20+int(sizeOfOptHdr)+int(numSections)*40 > len(raw) {
		return "", &Error{Code: "invalid_payload", Message: "truncated COFF section headers"}
	}
	return arch, nil
}

// PackBOFArgs encodes structured Beacon arguments using Cobalt Strike's bof_pack wire format:
//   - 4-byte little-endian uint32 total length of the argument body (len(out) - 4)
//   - "i": 4-byte int32 LE
//   - "s": 2-byte int16 LE
//   - "z": 4-byte uint32 LE length (including trailing NUL) + UTF-8 bytes + 0x00
//   - "Z": 4-byte uint32 LE length (including trailing UTF-16LE NUL) + UTF-16LE bytes + 0x00 0x00
//   - "b": 4-byte uint32 LE length + raw bytes (decoded from base64, or "hex:<hex>")
func PackBOFArgs(args []BOFArg) ([]byte, error) {
	if len(args) == 0 {
		return nil, nil
	}
	body := make([]byte, 0, len(args)*16)
	for i, arg := range args {
		switch arg.Type {
		case "i":
			v, err := strconv.ParseInt(strings.TrimSpace(arg.Value), 0, 32)
			if err != nil {
				return nil, &Error{
					Code:    "invalid_argument",
					Message: fmt.Sprintf("bof arg[%d] type 'i' invalid int32 %q: %v", i, arg.Value, err),
				}
			}
			body = binary.LittleEndian.AppendUint32(body, uint32(int32(v)))
		case "s":
			v, err := strconv.ParseInt(strings.TrimSpace(arg.Value), 0, 16)
			if err != nil {
				return nil, &Error{
					Code:    "invalid_argument",
					Message: fmt.Sprintf("bof arg[%d] type 's' invalid int16 %q: %v", i, arg.Value, err),
				}
			}
			body = binary.LittleEndian.AppendUint16(body, uint16(int16(v)))
		case "z":
			if strings.ContainsRune(arg.Value, '\x00') {
				return nil, &Error{
					Code:    "invalid_argument",
					Message: fmt.Sprintf("bof arg[%d] type 'z' must not contain NUL bytes", i),
				}
			}
			raw := append([]byte(arg.Value), 0)
			body = binary.LittleEndian.AppendUint32(body, uint32(len(raw)))
			body = append(body, raw...)
		case "Z":
			if strings.ContainsRune(arg.Value, '\x00') {
				return nil, &Error{
					Code:    "invalid_argument",
					Message: fmt.Sprintf("bof arg[%d] type 'Z' must not contain NUL bytes", i),
				}
			}
			units := utf16.Encode([]rune(arg.Value))
			byteLen := (len(units) + 1) * 2
			body = binary.LittleEndian.AppendUint32(body, uint32(byteLen))
			for _, u := range units {
				body = binary.LittleEndian.AppendUint16(body, u)
			}
			body = binary.LittleEndian.AppendUint16(body, 0)
		case "b":
			raw, err := decodeBOFBinaryValue(arg.Value)
			if err != nil {
				return nil, &Error{
					Code:    "invalid_argument",
					Message: fmt.Sprintf("bof arg[%d] type 'b' invalid binary payload: %v", i, err),
				}
			}
			body = binary.LittleEndian.AppendUint32(body, uint32(len(raw)))
			body = append(body, raw...)
		default:
			return nil, &Error{
				Code:    "invalid_argument",
				Message: fmt.Sprintf("bof arg[%d] unsupported type %q (expected i, s, z, Z, or b)", i, arg.Type),
			}
		}
		if len(body) > MaxBOFArgBytes {
			return nil, &Error{
				Code:    "payload_too_large",
				Message: fmt.Sprintf("packed bof args exceed limit of %d bytes", MaxBOFArgBytes),
			}
		}
	}
	out := make([]byte, 4+len(body))
	binary.LittleEndian.PutUint32(out[0:4], uint32(len(body)))
	copy(out[4:], body)
	return out, nil
}

func decodeBOFBinaryValue(val string) ([]byte, error) {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return []byte{}, nil
	}
	if rest, ok := strings.CutPrefix(trimmed, "hex:"); ok {
		return hex.DecodeString(removeASCIISpace(rest))
	}
	return base64.StdEncoding.DecodeString(removeASCIISpace(trimmed))
}

func ResolveBOFArgs(args []BOFArg, bofArgsB64 string) ([]byte, error) {
	trimmedB64 := strings.TrimSpace(bofArgsB64)
	if len(args) > 0 && trimmedB64 != "" {
		return nil, &Error{
			Code:    "invalid_argument",
			Message: "specify either structured args or bof_args_b64, not both",
		}
	}
	if trimmedB64 != "" {
		raw, err := base64.StdEncoding.DecodeString(removeASCIISpace(trimmedB64))
		if err != nil {
			return nil, &Error{Code: "invalid_argument", Message: "invalid base64 bof_args_b64: " + err.Error()}
		}
		if len(raw) > MaxBOFArgBytes {
			return nil, &Error{Code: "payload_too_large", Message: fmt.Sprintf("bof_args_b64 exceeds limit of %d bytes", MaxBOFArgBytes)}
		}
		return raw, nil
	}
	if len(args) > 0 {
		return PackBOFArgs(args)
	}
	return nil, nil
}
