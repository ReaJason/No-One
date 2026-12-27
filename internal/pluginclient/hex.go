package pluginclient

import "strings"

// StripHexWhitespace removes ASCII whitespace characters from a hex string.
func StripHexWhitespace(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		switch r {
		case ' ', '\t', '\n', '\r', '\f', '\v':
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
