package fsmanager

import (
	"encoding/json"
	"strconv"
)

func stringValue(m map[string]any, key string) string {
	switch value := m[key].(type) {
	case nil:
		return ""
	case string:
		return value
	case []byte:
		return string(value)
	case bool:
		if value {
			return "1"
		}
		return "0"
	case int:
		return strconv.Itoa(value)
	case int32:
		return strconv.FormatInt(int64(value), 10)
	case int64:
		return strconv.FormatInt(value, 10)
	default:
		return ""
	}
}

func intValue(m map[string]any, key string) int64 {
	value, _ := strconv.ParseInt(stringValue(m, key), 10, 64)
	return value
}

func boolValue(m map[string]any, key string) bool {
	value, _ := strconv.ParseBool(stringValue(m, key))
	return value || stringValue(m, key) == "1"
}

func bytesValue(m map[string]any, key string) []byte {
	value, _ := m[key].([]byte)
	if value == nil {
		return []byte(stringValue(m, key))
	}
	return value
}

func entriesJSON(m map[string]any, key string) []byte {
	for _, candidate := range []string{key, key + "_json"} {
		switch value := m[candidate].(type) {
		case []byte:
			return value
		case string:
			return []byte(value)
		}
	}
	if value, ok := m[key]; ok {
		encoded, _ := json.Marshal(value)
		return encoded
	}
	return nil
}
