package relay

import (
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strings"
)

func applyTransformOps(input string, ops []TransformOpSpec, eval func(string) string) (string, error) {
	cur := input
	for _, op := range ops {
		var err error
		cur, err = applySingleTransformOp(cur, op, eval)
		if err != nil {
			return "", err
		}
	}
	return cur, nil
}

func applySingleTransformOp(cur string, op TransformOpSpec, eval func(string) string) (string, error) {
	switch strings.TrimSpace(op.Op) {
	case TransformTrim:
		return strings.TrimSpace(cur), nil
	case TransformLower:
		return strings.ToLower(cur), nil
	case TransformUpper:
		return strings.ToUpper(cur), nil
	case TransformURLDecode:
		decoded, err := url.QueryUnescape(cur)
		if err != nil {
			return "", fmt.Errorf("url_decode: %w", err)
		}
		return decoded, nil
	case TransformURLEncode:
		return url.QueryEscape(cur), nil
	case TransformHTMLUnescape:
		return html.UnescapeString(cur), nil
	case TransformBase64Encode:
		return base64.StdEncoding.EncodeToString([]byte(cur)), nil
	case TransformBase64Decode:
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(cur))
		if err != nil {
			return "", fmt.Errorf("base64_decode: %w", err)
		}
		return string(decoded), nil
	case TransformBase64URLEncode:
		return base64.RawURLEncoding.EncodeToString([]byte(cur)), nil
	case TransformBase64URLDecode:
		trimmed := strings.TrimRight(strings.TrimSpace(cur), "=")
		decoded, err := base64.RawURLEncoding.DecodeString(trimmed)
		if err != nil {
			return "", fmt.Errorf("base64url_decode: %w", err)
		}
		return string(decoded), nil
	case TransformHexEncode:
		return hex.EncodeToString([]byte(cur)), nil
	case TransformHexDecode:
		decoded, err := hex.DecodeString(strings.TrimSpace(cur))
		if err != nil {
			return "", fmt.Errorf("hex_decode: %w", err)
		}
		return string(decoded), nil
	case TransformMD5Hex:
		sum := md5.Sum([]byte(cur))
		return hex.EncodeToString(sum[:]), nil
	case TransformSHA1Hex:
		sum := sha1.Sum([]byte(cur))
		return hex.EncodeToString(sum[:]), nil
	case TransformSHA256Hex:
		sum := sha256.Sum256([]byte(cur))
		return hex.EncodeToString(sum[:]), nil
	case TransformHMACSHA256Hex:
		key := eval(op.Key)
		mac := hmac.New(sha256.New, []byte(key))
		mac.Write([]byte(cur))
		return hex.EncodeToString(mac.Sum(nil)), nil
	case TransformHMACSHA256B64:
		key := eval(op.Key)
		mac := hmac.New(sha256.New, []byte(key))
		mac.Write([]byte(cur))
		return base64.StdEncoding.EncodeToString(mac.Sum(nil)), nil
	case TransformReplace:
		return strings.ReplaceAll(cur, eval(op.Old), eval(op.New)), nil
	case TransformRegexReplace:
		pattern := eval(op.Pattern)
		re, err := regexp.Compile(pattern)
		if err != nil {
			return "", fmt.Errorf("regex_replace compile %q: %w", pattern, err)
		}
		return re.ReplaceAllString(cur, eval(op.New)), nil
	case TransformSlice:
		return sliceRunes(cur, op.Start, op.End, op.HasEnd), nil
	default:
		return "", fmt.Errorf("unsupported transform op %q", op.Op)
	}
}

func sliceRunes(s string, start, end int, hasEnd bool) string {
	runes := []rune(s)
	n := len(runes)
	if start < 0 {
		start = n + start
	}
	if start < 0 {
		start = 0
	}
	if start > n {
		start = n
	}
	effectiveEnd := n
	if hasEnd || end != 0 {
		effectiveEnd = end
		if effectiveEnd < 0 {
			effectiveEnd = n + effectiveEnd
		}
		if effectiveEnd < 0 {
			effectiveEnd = 0
		}
		if effectiveEnd > n {
			effectiveEnd = n
		}
	}
	if effectiveEnd < start {
		effectiveEnd = start
	}
	return string(runes[start:effectiveEnd])
}
