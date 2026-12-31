package dbmanager

import (
	"net/url"
	"slices"
	"strings"
)

var javaMySQLCharsetMap = map[string]string{
	"utf8mb4":  "UTF-8",
	"utf8mb3":  "UTF-8",
	"utf8":     "UTF-8",
	"utf-8":    "UTF-8",
	"utf_8":    "UTF-8",
	"utf16":    "UTF-16",
	"utf-16":   "UTF-16",
	"utf_16":   "UTF-16",
	"utf16le":  "UTF-16LE",
	"utf-16le": "UTF-16LE",
	"utf_16le": "UTF-16LE",
	"utf32":    "UTF-32",
	"utf-32":   "UTF-32",
	"utf_32":   "UTF-32",
	// MySQL latin1 corresponds to Windows-1252 (Cp1252) in Connector/J CharsetMapping.
	"latin1":   "Cp1252",
	"latin2":   "ISO-8859-2",
	"latin5":   "ISO-8859-9",
	"latin7":   "ISO-8859-13",
	"ascii":    "US-ASCII",
	"gbk":      "GBK",
	"gb2312":   "GB2312",
	"gb18030":  "GB18030",
	"big5":     "Big5",
	"sjis":     "SJIS",
	"cp932":    "MS932",
	"ujis":     "EUC_JP",
	"eucjpms":  "EUC_JP_Solaris",
	"euckr":    "EUC_KR",
	"koi8r":    "KOI8_R",
	"koi8u":    "KOI8_U",
	"tis620":   "TIS620",
	"greek":    "ISO-8859-7",
	"hebrew":   "ISO-8859-8",
	"macce":    "MacCentralEurope",
	"macroman": "MacRoman",
	"cp850":    "Cp850",
	"cp852":    "Cp852",
	"cp866":    "Cp866",
	"cp1250":   "Cp1250",
	"cp1251":   "Cp1251",
	"cp1256":   "Cp1256",
	"cp1257":   "Cp1257",
	"binary":   "ISO-8859-1",
}

var mysqlNativeCharsetMap = map[string]string{
	// Java/IANA UTF-8 expects full 4-byte Unicode; map to MySQL utf8mb4.
	"utf-8":            "utf8mb4",
	"utf_8":            "utf8mb4",
	"utf8mb4":          "utf8mb4",
	"utf8mb3":          "utf8mb3",
	"utf8":             "utf8",
	"utf-16":           "utf16",
	"utf_16":           "utf16",
	"utf16":            "utf16",
	"utf-16le":         "utf16le",
	"utf_16le":         "utf16le",
	"utf16le":          "utf16le",
	"utf-32":           "utf32",
	"utf_32":           "utf32",
	"utf32":            "utf32",
	"cp1252":           "latin1",
	"windows-1252":     "latin1",
	"iso-8859-1":       "latin1",
	"iso8859_1":        "latin1",
	"iso8859-1":        "latin1",
	"latin1":           "latin1",
	"iso-8859-2":       "latin2",
	"iso8859_2":        "latin2",
	"latin2":           "latin2",
	"iso-8859-9":       "latin5",
	"iso8859_9":        "latin5",
	"latin5":           "latin5",
	"iso-8859-13":      "latin7",
	"iso8859_13":       "latin7",
	"latin7":           "latin7",
	"us-ascii":         "ascii",
	"ascii":            "ascii",
	"gbk":              "gbk",
	"euc_cn":           "gb2312",
	"euc-cn":           "gb2312",
	"gb2312":           "gb2312",
	"gb18030":          "gb18030",
	"big5":             "big5",
	"shift_jis":        "sjis",
	"sjis":             "sjis",
	"ms932":            "cp932",
	"windows-31j":      "cp932",
	"cp932":            "cp932",
	"euc_jp":           "ujis",
	"euc-jp":           "ujis",
	"ujis":             "ujis",
	"euc_jp_solaris":   "eucjpms",
	"eucjpms":          "eucjpms",
	"euc_kr":           "euckr",
	"euc-kr":           "euckr",
	"euckr":            "euckr",
	"koi8_r":           "koi8r",
	"koi8-r":           "koi8r",
	"koi8r":            "koi8r",
	"koi8_u":           "koi8u",
	"koi8-u":           "koi8u",
	"koi8u":            "koi8u",
	"tis-620":          "tis620",
	"tis620":           "tis620",
	"iso-8859-7":       "greek",
	"iso8859_7":        "greek",
	"greek":            "greek",
	"iso-8859-8":       "hebrew",
	"iso8859_8":        "hebrew",
	"hebrew":           "hebrew",
	"maccentraleurope": "macce",
	"macce":            "macce",
	"macroman":         "macroman",
	"cp850":            "cp850",
	"ibm850":           "cp850",
	"cp852":            "cp852",
	"ibm852":           "cp852",
	"cp866":            "cp866",
	"ibm866":           "cp866",
	"cp1250":           "cp1250",
	"windows-1250":     "cp1250",
	"cp1251":           "cp1251",
	"windows-1251":     "cp1251",
	"cp1256":           "cp1256",
	"windows-1256":     "cp1256",
	"cp1257":           "cp1257",
	"windows-1257":     "cp1257",
}

func normalizeJavaMySQLCharset(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if mapped, ok := javaMySQLCharsetMap[strings.ToLower(trimmed)]; ok {
		return mapped
	}
	return trimmed
}

func normalizeMySQLNativeCharset(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if mapped, ok := mysqlNativeCharsetMap[strings.ToLower(trimmed)]; ok {
		return mapped
	}
	return trimmed
}

func isJavaMySQLURL(rawURL string) bool {
	lower := strings.ToLower(strings.TrimSpace(rawURL))
	return strings.HasPrefix(lower, "jdbc:mysql:") || strings.HasPrefix(lower, "jdbc:mariadb:")
}

func normalizeJavaMySQLCharsetProps(props map[string]string, fallbackCharset string) {
	var explicitVal string
	hasCanonical := false
	hasAny := false
	for k, v := range props {
		if !strings.EqualFold(k, "characterEncoding") {
			continue
		}
		trimmed := strings.TrimSpace(v)
		if k == "characterEncoding" {
			if trimmed != "" {
				explicitVal = trimmed
				hasCanonical = true
				hasAny = true
			}
			continue
		}
		delete(props, k)
		if !hasCanonical && trimmed != "" {
			explicitVal = trimmed
			hasAny = true
		}
	}
	if hasAny {
		props["characterEncoding"] = normalizeJavaMySQLCharset(explicitVal)
		return
	}
	delete(props, "characterEncoding")
	if charset := normalizeJavaMySQLCharset(fallbackCharset); charset != "" {
		props["characterEncoding"] = charset
	}
}

func normalizeJavaMySQLJDBCURL(rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if !isJavaMySQLURL(trimmed) {
		return trimmed
	}
	qIdx := strings.IndexByte(trimmed, '?')
	if qIdx < 0 {
		return trimmed
	}
	prefix := trimmed[:qIdx+1]
	rest := trimmed[qIdx+1:]
	fragment := ""
	if fIdx := strings.IndexByte(rest, '#'); fIdx >= 0 {
		fragment = rest[fIdx:]
		rest = rest[:fIdx]
	}
	if rest == "" {
		return trimmed
	}

	parts := strings.Split(rest, "&")
	changed := false
	for i, part := range parts {
		k, v, hasEq := strings.Cut(part, "=")
		if !hasEq {
			continue
		}
		keyDecoded, err := url.QueryUnescape(k)
		if err != nil {
			keyDecoded = k
		}
		if !strings.EqualFold(strings.TrimSpace(keyDecoded), "characterEncoding") {
			continue
		}
		valDecoded, err := url.QueryUnescape(v)
		if err != nil {
			valDecoded = v
		}
		norm := normalizeJavaMySQLCharset(valDecoded)
		if norm != "" && norm != valDecoded {
			parts[i] = k + "=" + url.QueryEscape(norm)
			changed = true
		}
	}
	if !changed {
		return trimmed
	}
	return prefix + strings.Join(parts, "&") + fragment
}

func normalizeMySQLNativeCharsetProps(props map[string]string, keys ...string) {
	for k, v := range props {
		if !matchesNormalizedKey(k, keys...) {
			continue
		}
		if norm := normalizeMySQLNativeCharset(v); norm != "" {
			props[k] = norm
		}
	}
}

func hasNormalizedKey(props map[string]string, keys ...string) bool {
	for k, v := range props {
		if matchesNormalizedKey(k, keys...) && strings.TrimSpace(v) != "" {
			return true
		}
	}
	return false
}

func matchesNormalizedKey(key string, candidates ...string) bool {
	norm := strings.ToLower(strings.Join(strings.Fields(key), " "))
	return slices.Contains(candidates, norm)
}

func normalizeMySQLPDODSNCharset(dsn string) string {
	trimmed := strings.TrimSpace(dsn)
	if len(trimmed) < 6 || !strings.EqualFold(trimmed[:6], "mysql:") {
		return dsn
	}
	body := trimmed[6:]
	normBody := normalizeMySQLSemicolonCharset(body, "charset")
	if normBody == body {
		return dsn
	}
	return trimmed[:6] + normBody
}

func normalizeMySQLSemicolonCharset(raw string, keys ...string) string {
	if raw == "" || !strings.Contains(raw, "=") {
		return raw
	}
	var b strings.Builder
	b.Grow(len(raw))
	changed := false
	segStart := 0
	var quote byte
	n := len(raw)

	flushSegment := func(seg string) {
		eqIdx := strings.IndexByte(seg, '=')
		if eqIdx <= 0 {
			b.WriteString(seg)
			return
		}
		rawKey := seg[:eqIdx]
		if !matchesNormalizedKey(rawKey, keys...) {
			b.WriteString(seg)
			return
		}
		rawVal := seg[eqIdx+1:]
		trimmedVal := strings.TrimSpace(rawVal)
		if trimmedVal == "" {
			b.WriteString(seg)
			return
		}
		unwrapped, openCh, closeCh := unwrapConnCharsetVal(trimmedVal)
		norm := normalizeMySQLNativeCharset(unwrapped)
		if norm == "" || norm == unwrapped {
			b.WriteString(seg)
			return
		}
		changed = true
		b.WriteString(rawKey)
		b.WriteByte('=')
		if openCh != 0 {
			b.WriteByte(openCh)
			b.WriteString(norm)
			b.WriteByte(closeCh)
		} else {
			b.WriteString(norm)
		}
	}

	for i := 0; i < n; i++ {
		ch := raw[i]
		if quote != 0 {
			if ch == quote {
				if quote != '}' && i+1 < n && raw[i+1] == quote {
					i++
					continue
				}
				quote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'':
			quote = ch
		case '{':
			quote = '}'
		case ';':
			flushSegment(raw[segStart:i])
			b.WriteByte(';')
			segStart = i + 1
		}
	}
	flushSegment(raw[segStart:])
	if !changed {
		return raw
	}
	return b.String()
}

func unwrapConnCharsetVal(val string) (inner string, openCh, closeCh byte) {
	if len(val) < 2 {
		return val, 0, 0
	}
	switch {
	case val[0] == '"' && val[len(val)-1] == '"':
		return val[1 : len(val)-1], '"', '"'
	case val[0] == '\'' && val[len(val)-1] == '\'':
		return val[1 : len(val)-1], '\'', '\''
	case val[0] == '{' && val[len(val)-1] == '}':
		return val[1 : len(val)-1], '{', '}'
	default:
		return val, 0, 0
	}
}
