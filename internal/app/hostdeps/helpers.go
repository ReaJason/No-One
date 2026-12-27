package hostdeps

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"

	"noone/internal/store"
)

func SanitizePath(p string) string {
	p = strings.TrimSpace(p)
	if len(p) > 256 {
		return p[:256]
	}
	return p
}

func NewID(prefix string) string {
	return prefix + "_" + RandomHex(8)
}

func EnsureReqID(id string) string {
	if strings.TrimSpace(id) != "" {
		return id
	}
	return NewID("req")
}

func RandomHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func SHA256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func NowRFC3339() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}

func DetachedContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return context.WithoutCancel(ctx)
}

func AllowedRootsFromScope(authScope *store.ActivityAuthScope) []string {
	if authScope == nil || len(authScope.AllowedRoots) == 0 {
		return nil
	}
	return authScope.AllowedRoots
}

func ApplyAllowedRootsArg(args map[string]any, allowedRoots []string) {
	if args == nil || len(allowedRoots) == 0 {
		return
	}
	args["allowed_roots"] = allowedRoots
}

func ActorSource(actor Actor, mcpName string) string {
	if actor.Type == "mcp" {
		return mcpName
	}
	return "ui"
}

func FirstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func FirstPositiveInt(a, b int) int {
	if a > 0 {
		return a
	}
	return b
}

func BoolFlag(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

func NTLVStringMap(raw map[string]any) map[string]string {
	out := make(map[string]string, len(raw))
	for k, v := range raw {
		out[k] = NTLVAnyString(v)
	}
	return out
}

func NTLVAnyString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []byte:
		return string(x)
	case bool:
		if x {
			return "true"
		}
		return "false"
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case uint64:
		return strconv.FormatUint(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	default:
		return fmt.Sprint(x)
	}
}

func NTLVAnyBool(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		s := strings.TrimSpace(strings.ToLower(x))
		return s == "true" || s == "1" || s == "yes"
	case []byte:
		s := strings.TrimSpace(strings.ToLower(string(x)))
		return s == "true" || s == "1" || s == "yes"
	case int:
		return x != 0
	case int64:
		return x != 0
	case float64:
		return x != 0
	default:
		return false
	}
}

func NTLVAnyInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case uint64:
		return int(x)
	case float64:
		return int(x)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(x))
		return n
	case []byte:
		n, _ := strconv.Atoi(strings.TrimSpace(string(x)))
		return n
	default:
		return 0
	}
}

func NTLVAnyInt64(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case uint64:
		return int64(x)
	case float64:
		return int64(x)
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n
	case []byte:
		n, _ := strconv.ParseInt(strings.TrimSpace(string(x)), 10, 64)
		return n
	default:
		return 0
	}
}

func NTLVString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	return NTLVAnyString(m[key])
}

func NTLVMapSlice(v any) []map[string]any {
	switch xs := v.(type) {
	case []map[string]any:
		return xs
	case []any:
		out := make([]map[string]any, 0, len(xs))
		for _, item := range xs {
			if m, ok := item.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	default:
		return nil
	}
}

func ToNTLVMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		switch x := v.(type) {
		case []byte:
			out[k] = x
		case string:
			out[k] = x
		case map[string]any:
			out[k] = ToNTLVMap(x)
		default:
			out[k] = x
		}
	}
	return out
}

func NormalizeNTLVByteMap(raw map[string]any) map[string]any {
	if raw == nil {
		return nil
	}
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		switch x := v.(type) {
		case []byte:
			out[k] = string(x)
		case map[string]any:
			out[k] = NormalizeNTLVByteMap(x)
		default:
			out[k] = x
		}
	}
	return out
}
