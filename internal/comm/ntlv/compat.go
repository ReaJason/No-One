package ntlv

import (
	"encoding/json"
	"fmt"
	"strconv"
)

func ScalarString(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case []byte:
		return string(typed)
	case bool:
		if typed {
			return "1"
		}
		return "0"
	case int:
		return strconv.Itoa(typed)
	case int32:
		return strconv.FormatInt(int64(typed), 10)
	case int64:
		return strconv.FormatInt(typed, 10)
	default:
		return fmt.Sprint(typed)
	}
}

func LegacyArgs(args map[string][]byte) map[string]any {
	if args == nil {
		return nil
	}
	out := make(map[string]any, len(args))
	for key, value := range args {
		out[key] = value
	}
	return out
}

func EncodeLegacyMap(data map[string][]byte) ([]byte, error) {
	return EncodeMap(LegacyArgs(data))
}

func DecodeLegacyMap(raw []byte) (map[string][]byte, error) {
	decoded, err := DecodeMap(raw)
	if err != nil {
		return nil, err
	}
	return LegacyResult(decoded)
}

func LegacyResult(data map[string]any) (map[string][]byte, error) {
	out := make(map[string][]byte, len(data))
	for key, value := range data {
		switch typed := value.(type) {
		case []byte:
			out[key] = typed
		case map[string]any, []any:
			encoded, err := json.Marshal(typed)
			if err != nil {
				return nil, fmt.Errorf("ntlv: encode structured result %q: %w", key, err)
			}
			out[key] = encoded
		default:
			out[key] = []byte(ScalarString(typed))
		}
	}
	return out, nil
}
