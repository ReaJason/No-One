package hooks

import (
	"encoding/base64"
	"strings"
)

func wrapBase64String(raw []byte, indent, concatOp string) string {
	b64 := base64.StdEncoding.EncodeToString(raw)
	const width = 96
	var sb strings.Builder
	for i := 0; i < len(b64); i += width {
		end := i + width
		if end > len(b64) {
			end = len(b64)
		}
		sb.WriteString(indent)
		sb.WriteByte('"')
		sb.WriteString(b64[i:end])
		sb.WriteByte('"')
		if end < len(b64) {
			sb.WriteString(" " + concatOp + "\n")
		}
	}
	return sb.String()
}
