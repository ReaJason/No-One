package dotnet

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"noone/internal/app/hostdeps"
	"noone/internal/comm/session"
	"noone/internal/dotnetexec"
)

func DotNetExecActorSource(actor hostdeps.Actor, mcpName string) string {
	if actor.Type == "mcp" {
		return mcpName
	}
	return "dotnet_exec"
}

func ActivityDecisionForExecCode(errCode string) string {
	switch strings.TrimSpace(errCode) {
	case "path_not_allowed", "authorization_required":
		return "deny"
	default:
		return "allow"
	}
}

func NormalizeNTLVByteMap(raw map[string]any) map[string]any {
	if raw == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		if b, ok := v.([]byte); ok {
			out[k] = string(b)
		} else {
			out[k] = v
		}
	}
	return out
}

func ApplyDotNetAllowedRootsArg(args map[string]any, allowedRoots []string) {
	if len(allowedRoots) > 0 && args != nil {
		args["allowed_roots"] = strings.Join(allowedRoots, "\n")
	}
}

func BlobChunkCount(sizeBytes int) int {
	if sizeBytes <= 0 {
		return 0
	}
	return (sizeBytes + session.DefaultBlobChunkBytes - 1) / session.DefaultBlobChunkBytes
}

func randomDotNetToken(prefix string) string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%s%d", prefix, time.Now().UnixNano())
	}
	return prefix + hex.EncodeToString(b[:])
}

func cleanMountMatchPath(raw string) string {
	s := filepath.ToSlash(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	if s == "/" {
		return "/"
	}
	s = strings.TrimRight(s, "/")
	if s == "" {
		return "/"
	}
	return s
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
	case int32:
		return strconv.FormatInt(int64(x), 10)
	case int64:
		return strconv.FormatInt(x, 10)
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
	case int:
		return x != 0
	case int32:
		return x != 0
	case int64:
		return x != 0
	case string:
		return dotnetexec.ParseBoolString(x)
	case []byte:
		return dotnetexec.ParseBoolString(string(x))
	default:
		return false
	}
}

func NTLVAnyInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int32:
		return int(x)
	case int64:
		return int(x)
	case float64:
		return int(x)
	case string:
		return dotnetexec.ParseIntString(x)
	case []byte:
		return dotnetexec.ParseIntString(string(x))
	default:
		return 0
	}
}

func NTLVAnyInt64(v any) int64 {
	switch x := v.(type) {
	case int:
		return int64(x)
	case int32:
		return int64(x)
	case int64:
		return x
	case float64:
		return int64(x)
	case string:
		return dotnetexec.ParseInt64String(x)
	case []byte:
		return dotnetexec.ParseInt64String(string(x))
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
	items, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		if m, ok := it.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func firstNonZeroInt64(vals ...int64) int64 {
	for _, v := range vals {
		if v != 0 {
			return v
		}
	}
	return 0
}

func firstNonZeroUint32(vals ...uint32) uint32 {
	for _, v := range vals {
		if v != 0 {
			return v
		}
	}
	return 0
}
