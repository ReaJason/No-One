package pluginclient

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"strings"

	"noone/internal/comm/ntlv"
)

// DefaultMaxDecompressedBytes is the default 32 MiB upper bound on decompressed
// gzip plugin payloads.
const DefaultMaxDecompressedBytes = 32 * 1024 * 1024

// EnvelopeError describes a structured failure produced while validating or
// decompressing a plugin response envelope.
type EnvelopeError struct {
	Code          string
	Message       string
	RollbackGuide string
}

func (e *EnvelopeError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Code + ": " + e.Message
	}
	return e.Code
}

// UnpackOptions configures response envelope validation and gzip unpacking.
type UnpackOptions struct {
	DefaultErrorCode     string
	PreferDataField      bool
	MaxDecompressedBytes int
}

// UnpackEnvelope validates data["ok"] == "1", extracts the payload bytes from
// "d" or "data", and decompresses gzip payloads ("z" == "g") with a strict
// limit+1 overflow check.
func UnpackEnvelope(data map[string]any, opts UnpackOptions) ([]byte, error) {
	if ntlv.ScalarString(data["ok"]) != "1" {
		code := strings.TrimSpace(ntlv.ScalarString(data["error_code"]))
		if code == "" {
			code = opts.DefaultErrorCode
		}
		if code == "" {
			code = "plugin_error"
		}
		msg := strings.TrimSpace(ntlv.ScalarString(data["error_message"]))
		if msg == "" {
			msg = strings.TrimSpace(ntlv.ScalarString(data["error"]))
		}
		return nil, &EnvelopeError{
			Code:          code,
			Message:       msg,
			RollbackGuide: strings.TrimSpace(ntlv.ScalarString(data["rollback_guide"])),
		}
	}

	var rawField any
	if opts.PreferDataField {
		rawField = data["data"]
		if rawField == nil {
			rawField = data["d"]
		}
	} else {
		rawField = data["d"]
		if rawField == nil {
			rawField = data["data"]
		}
	}

	var rawBytes []byte
	switch x := rawField.(type) {
	case []byte:
		rawBytes = x
	case string:
		rawBytes = []byte(x)
	default:
		return nil, &EnvelopeError{
			Code:    "decode_failed",
			Message: fmt.Sprintf("invalid payload field type %T", rawField),
		}
	}

	limit := opts.MaxDecompressedBytes
	if limit <= 0 {
		limit = DefaultMaxDecompressedBytes
	}

	zFlag := strings.TrimSpace(ntlv.ScalarString(data["z"]))
	switch zFlag {
	case "", "0":
	case "g":
		gr, err := gzip.NewReader(bytes.NewReader(rawBytes))
		if err != nil {
			return nil, &EnvelopeError{Code: "decode_failed", Message: "invalid gzip stream: " + err.Error()}
		}
		unpacked, err := io.ReadAll(io.LimitReader(gr, int64(limit)+1))
		_ = gr.Close()
		if err != nil {
			return nil, &EnvelopeError{Code: "decode_failed", Message: "gzip read failed: " + err.Error()}
		}
		if len(unpacked) > limit {
			msg := fmt.Sprintf("decompressed payload exceeds %d byte limit", limit)
			if limit == DefaultMaxDecompressedBytes {
				msg = "decompressed payload exceeds 32 MiB limit"
			}
			return nil, &EnvelopeError{Code: "payload_too_large", Message: msg}
		}
		rawBytes = unpacked
	default:
		return nil, &EnvelopeError{Code: "decode_failed", Message: fmt.Sprintf("unsupported compression flag %q", zFlag)}
	}

	return rawBytes, nil
}

// UnpackEnvelopeCoded unpacks a plugin response envelope and maps any
// *EnvelopeError into a package-tagged *CodedError[Tag].
func UnpackEnvelopeCoded[Tag any](data map[string]any, opts UnpackOptions) ([]byte, error) {
	raw, err := UnpackEnvelope(data, opts)
	if err != nil {
		if ee, ok := errors.AsType[*EnvelopeError](err); ok {
			return nil, &CodedError[Tag]{Code: ee.Code, Message: ee.Message}
		}
		return nil, err
	}
	return raw, nil
}
