package hooks

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"noone/internal/comm/traffic"
)

func isHookDeploymentProfile(runtime, profile string) bool {
	rt := strings.ToLower(strings.TrimSpace(runtime))
	prof := strings.ToLower(strings.TrimSpace(profile))
	switch rt {
	case "php":
		return prof == "prepend"
	case "dotnet":
		return prof == "aspnet-core"
	case "nodejs":
		return prof == "" || prof == "cjs" || prof == "esm"
	default:
		return false
	}
}

func isBodyRequestCarrier(carrierType string) bool {
	switch carrierType {
	case traffic.CarrierRawBody, traffic.CarrierTemplate, traffic.CarrierFormField, traffic.CarrierMultipartField:
		return true
	default:
		return false
	}
}

func hasNonBodyMatchRule(rules []traffic.MatchRule) bool {
	for _, r := range rules {
		switch strings.ToLower(strings.TrimSpace(r.Location)) {
		case "header", "query", "cookie", "path":
			return true
		}
	}
	return false
}

func ValidateProfileForDeployment(runtime, profile string, tp traffic.TrafficProfile) error {
	if strings.EqualFold(strings.TrimSpace(runtime), "dotnet") && strings.EqualFold(strings.TrimSpace(profile), "iis-asmx") {
		if !traffic.IsSOAPCompatible(tp) {
			return fmt.Errorf("%w: ASMX requires a SOAP-compatible HTTP unary traffic profile", ErrInvalidInput)
		}
		return nil
	}
	if !isHookDeploymentProfile(runtime, profile) {
		return nil
	}
	if !isBodyRequestCarrier(tp.Request.Carrier.Type) {
		return nil
	}
	if !hasNonBodyMatchRule(tp.Request.Match) {
		return fmt.Errorf("%w: hook profile %s/%s with body carrier %q requires at least one non-body match rule (header/query/cookie/path)",
			ErrInvalidInput, runtime, profile, tp.Request.Carrier.Type)
	}
	return nil
}

func splitResponseTemplate(spec traffic.ResponseSpec) (prefix, suffix string) {
	if spec.Carrier.Type != traffic.CarrierTemplate {
		return "", ""
	}
	idx := strings.Index(spec.Carrier.Template, "{{payload}}")
	if idx < 0 {
		return spec.Carrier.Template, ""
	}
	return spec.Carrier.Template[:idx], spec.Carrier.Template[idx+len("{{payload}}"):]
}

func canonicalMediaType(ct string) string {
	ct = strings.TrimSpace(ct)
	if idx := strings.IndexByte(ct, ';'); idx >= 0 {
		ct = ct[:idx]
	}
	return strings.ToLower(strings.TrimSpace(ct))
}

func sortedHeaderPairs(headers map[string]string) [][2]string {
	if len(headers) == 0 {
		return nil
	}
	keys := make([]string, 0, len(headers))
	for k := range headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([][2]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, [2]string{k, headers[k]})
	}
	return out
}

func hasCacheControlHeader(headers map[string]string) bool {
	for k := range headers {
		if strings.EqualFold(strings.TrimSpace(k), "cache-control") {
			return true
		}
	}
	return false
}

func QuoteJSString(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('\'')
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			b.WriteString(`\\`)
		case '\'':
			b.WriteString(`\'`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			b.WriteByte(s[i])
		}
	}
	b.WriteByte('\'')
	return b.String()
}

func QuoteDoubleString(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			b.WriteByte(s[i])
		}
	}
	b.WriteByte('"')
	return b.String()
}

func QuoteScriptBlockDoubleString(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == '%' && i+1 < len(s) && s[i+1] == '>' {
			b.WriteString(`%" + ">`)
			i++
			continue
		}
		if ch == '<' && i+1 < len(s) && s[i+1] == '%' {
			b.WriteString(`<" + "%`)
			i++
			continue
		}
		switch ch {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if ch < 0x20 {
				fmt.Fprintf(&b, `\u%04x`, ch)
			} else {
				b.WriteByte(ch)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

func QuoteJSPXDoubleString(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == ']' && i+1 < len(s) && s[i+1] == '>' {
			b.WriteString(`]" + ">`)
			i++
			continue
		}
		switch ch {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if ch < 0x20 || ch == 0x7f {
				fmt.Fprintf(&b, `\u%04x`, ch)
			} else {
				b.WriteByte(ch)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

func QuotePHPString(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '$':
			b.WriteString(`\$`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			b.WriteByte(s[i])
		}
	}
	b.WriteByte('"')
	return b.String()
}

var ErrInvalidInput = errors.New("invalid builder input")
