package dbmanager

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

func sortedAnyMapKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func lookupColumnKind(colTypes map[string]string, col string) string {
	if len(colTypes) == 0 {
		return ""
	}
	if k, ok := colTypes[col]; ok {
		return normalizeColKind(k)
	}
	lowerCol := strings.ToLower(strings.TrimSpace(col))
	for name, k := range colTypes {
		if strings.ToLower(strings.TrimSpace(name)) == lowerCol {
			return normalizeColKind(k)
		}
	}
	return ""
}

func normalizeColKind(raw string) string {
	k := strings.ToLower(strings.TrimSpace(raw))
	if k == "" || k == "unknown" {
		return ""
	}
	return k
}

func formatBoolPreviewLiteral(family string, b bool) string {
	if family == FamilyOracle || family == FamilySQLServer {
		if b {
			return "1"
		}
		return "0"
	}
	if b {
		return "TRUE"
	}
	return "FALSE"
}

func parseBoolValue(colName string, v any) (bool, error) {
	switch x := v.(type) {
	case bool:
		return x, nil
	case int:
		if x == 0 {
			return false, nil
		}
		if x == 1 {
			return true, nil
		}
	case int64:
		if x == 0 {
			return false, nil
		}
		if x == 1 {
			return true, nil
		}
	case float64:
		if x == 0 {
			return false, nil
		}
		if x == 1 {
			return true, nil
		}
	case json.Number:
		switch strings.TrimSpace(x.String()) {
		case "0":
			return false, nil
		case "1":
			return true, nil
		}
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "true", "1", "t", "yes":
			return true, nil
		case "false", "0", "f", "no":
			return false, nil
		}
	}
	return false, NewError(CodeInvalidArgument, fmt.Sprintf("invalid boolean value %v for column %q", v, colName))
}

func parseInt64Value(colName string, v any) (int64, error) {
	switch x := v.(type) {
	case int:
		return int64(x), nil
	case int64:
		return x, nil
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || math.Trunc(x) != x || x < math.MinInt64 || x > math.MaxInt64 {
			return 0, NewError(CodeInvalidArgument, fmt.Sprintf("invalid integer value %v for column %q", v, colName))
		}
		return int64(x), nil
	case json.Number:
		s := strings.TrimSpace(x.String())
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return 0, NewError(CodeInvalidArgument, fmt.Sprintf("invalid integer value %q for column %q", s, colName))
		}
		return n, nil
	case string:
		s := strings.TrimSpace(x)
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return 0, NewError(CodeInvalidArgument, fmt.Sprintf("invalid integer value %q for column %q", x, colName))
		}
		return n, nil
	default:
		return 0, NewError(CodeInvalidArgument, fmt.Sprintf("invalid integer value %v for column %q", v, colName))
	}
}

func isStrictDecimalLiteral(s string) bool {
	if s == "" {
		return false
	}
	i := 0
	if s[i] == '+' || s[i] == '-' {
		i++
		if i >= len(s) {
			return false
		}
	}
	intDigits := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		intDigits++
		i++
	}
	fracDigits := 0
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			fracDigits++
			i++
		}
	}
	if intDigits == 0 && fracDigits == 0 {
		return false
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		expDigits := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			expDigits++
			i++
		}
		if expDigits == 0 {
			return false
		}
	}
	return i == len(s)
}

func parseDecimalStringValue(colName string, v any) (string, error) {
	switch x := v.(type) {
	case int:
		return strconv.Itoa(x), nil
	case int64:
		return strconv.FormatInt(x, 10), nil
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return "", NewError(CodeInvalidArgument, fmt.Sprintf("invalid numeric value %v for column %q", v, colName))
		}
		return strconv.FormatFloat(x, 'f', -1, 64), nil
	case json.Number:
		s := strings.TrimSpace(x.String())
		if !isStrictDecimalLiteral(s) {
			return "", NewError(CodeInvalidArgument, fmt.Sprintf("invalid numeric value %q for column %q", s, colName))
		}
		return strings.TrimPrefix(s, "+"), nil
	case string:
		s := strings.TrimSpace(x)
		if !isStrictDecimalLiteral(s) {
			return "", NewError(CodeInvalidArgument, fmt.Sprintf("invalid numeric value %q for column %q", x, colName))
		}
		return strings.TrimPrefix(s, "+"), nil
	default:
		return "", NewError(CodeInvalidArgument, fmt.Sprintf("invalid numeric value %v for column %q", v, colName))
	}
}

func valueToBindParam(family, colName string, v any, colKind string) (BindParam, string, error) {
	if v == nil {
		return BindParam{Kind: "null", Value: nil}, "NULL", nil
	}

	kind := normalizeColKind(colKind)
	switch kind {
	case "bool", "boolean":
		b, err := parseBoolValue(colName, v)
		if err != nil {
			return BindParam{}, "", err
		}
		return BindParam{Kind: "bool", Value: b}, formatBoolPreviewLiteral(family, b), nil

	case "int", "integer", "bigint", "smallint", "tinyint":
		n, err := parseInt64Value(colName, v)
		if err != nil {
			return BindParam{}, "", err
		}
		return BindParam{Kind: "int", Value: n}, strconv.FormatInt(n, 10), nil

	case "float", "decimal", "numeric", "double", "real":
		s, err := parseDecimalStringValue(colName, v)
		if err != nil {
			return BindParam{}, "", err
		}
		return BindParam{Kind: "decimal", Value: s}, s, nil

	case "date", "time", "timestamp", "timestamp_tz":
		bindKind := kind
		if bindKind == "timestamp_tz" {
			bindKind = "timestamp"
		}
		s, ok := v.(string)
		if !ok {
			s = fmt.Sprint(v)
		}
		return BindParam{Kind: bindKind, Value: s}, QuoteStringLiteral(family, s), nil

	case "binary":
		if mVal, ok := v.(map[string]any); ok {
			if b64, ok := mVal["$bin"].(string); ok {
				raw, err := base64.StdEncoding.DecodeString(b64)
				if err == nil {
					return BindParam{Kind: "binary", Value: b64}, FormatBinaryLiteral(family, raw), nil
				}
				return BindParam{Kind: "binary", Value: b64}, QuoteStringLiteral(family, b64), nil
			}
		}
		if s, ok := v.(string); ok {
			if raw, err := base64.StdEncoding.DecodeString(s); err == nil {
				return BindParam{Kind: "binary", Value: s}, FormatBinaryLiteral(family, raw), nil
			}
			return BindParam{Kind: "binary", Value: s}, QuoteStringLiteral(family, s), nil
		}
	}

	// Untyped or text/json/uuid fallback preserves existing behavior.
	switch x := v.(type) {
	case bool:
		return BindParam{Kind: "bool", Value: x}, formatBoolPreviewLiteral(family, x), nil
	case int:
		return BindParam{Kind: "int", Value: int64(x)}, strconv.Itoa(x), nil
	case int64:
		return BindParam{Kind: "int", Value: x}, strconv.FormatInt(x, 10), nil
	case float64:
		if float64(int64(x)) == x {
			return BindParam{Kind: "int", Value: int64(x)}, strconv.FormatInt(int64(x), 10), nil
		}
		s := strconv.FormatFloat(x, 'f', -1, 64)
		return BindParam{Kind: "float", Value: s}, s, nil
	case json.Number:
		s := x.String()
		if _, err := strconv.ParseInt(s, 10, 64); err == nil {
			return BindParam{Kind: "int", Value: s}, s, nil
		}
		return BindParam{Kind: "decimal", Value: s}, s, nil
	case map[string]any:
		if b64, ok := x["$bin"].(string); ok {
			raw, err := base64.StdEncoding.DecodeString(b64)
			if err == nil {
				return BindParam{Kind: "binary", Value: b64}, FormatBinaryLiteral(family, raw), nil
			}
			return BindParam{Kind: "binary", Value: b64}, QuoteStringLiteral(family, b64), nil
		}
		raw, _ := json.Marshal(x)
		return BindParam{Kind: "text", Value: string(raw)}, QuoteStringLiteral(family, string(raw)), nil
	case string:
		return BindParam{Kind: "text", Value: x}, QuoteStringLiteral(family, x), nil
	default:
		s := fmt.Sprint(x)
		return BindParam{Kind: "text", Value: s}, QuoteStringLiteral(family, s), nil
	}
}
