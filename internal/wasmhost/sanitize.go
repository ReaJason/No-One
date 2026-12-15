package wasmhost

import (
	"regexp"
	"strings"
)

const RedactedPlaceholder = "[REDACTED_SECRET]"

type SanitizeResult struct {
	Output                 string   `json:"output"`
	RedactedCount          int      `json:"redacted_count"`
	PromptInjectionFlagged bool     `json:"prompt_injection_flagged"`
	Flags                  []string `json:"flags,omitempty"`
}

var (
	rePrivateKeyBlock = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	reDBConnURI       = regexp.MustCompile(`(?i)\b(postgres(?:ql)?|mysql|mariadb|mongodb(?:\+srv)?|redis|rediss|amqp|amqps|mssql|sqlserver)://([^/\s:@]*):([^@\s]+)@`)
	reJDBCPassword    = regexp.MustCompile(`(?i)(password|passwd|pwd)=([^;&\s"']+)`)
	reBearerToken     = regexp.MustCompile(`(?i)(Bearer\s+)([A-Za-z0-9\-._~+/]+=*)`)
	reJWT             = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\b`)
	reCommonAPIKey    = regexp.MustCompile(`\b(ghp_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|sk-[A-Za-z0-9_-]{20,}|AKIA[0-9A-Z]{16})\b`)
	reKVSecret        = regexp.MustCompile(`(?i)\b(api[_-]?key|access[_-]?token|secret[_-]?key|client[_-]?secret|db[_-]?password|private[_-]?key)\b(\s*[:=]\s*["']?)([^\s"',;}{]+)`)
)

type injectionRule struct {
	id string
	re *regexp.Regexp
}

var promptInjectionRules = []injectionRule{
	{id: "override_instructions", re: regexp.MustCompile(`(?i)\b(ignore|disregard|forget)\s+(all\s+)?(previous|prior|above)\s+(instructions|prompts|rules)\b`)},
	{id: "role_hijack", re: regexp.MustCompile(`(?i)\b(you\s+are\s+now|act\s+as\s+system|new\s+system\s+prompt)\b`)},
	{id: "delimiter_escape", re: regexp.MustCompile(`(?i)(<\|im_start\|>|<\|im_end\|>|</?tool_response>|</?system>)`)},
}

// SanitizeText runs deterministic credential masking and prompt-injection isolation.
func SanitizeText(text string) SanitizeResult {
	count := 0
	s := text

	replaceAll := func(re *regexp.Regexp, repl string) {
		matches := re.FindAllStringIndex(s, -1)
		if len(matches) > 0 {
			count += len(matches)
			s = re.ReplaceAllString(s, repl)
		}
	}

	replaceAll(rePrivateKeyBlock, RedactedPlaceholder)
	replaceAll(reDBConnURI, "${1}://${2}:"+RedactedPlaceholder+"@")
	replaceAll(reJDBCPassword, "${1}="+RedactedPlaceholder)
	replaceAll(reBearerToken, "${1}"+RedactedPlaceholder)
	replaceAll(reJWT, RedactedPlaceholder)
	replaceAll(reCommonAPIKey, RedactedPlaceholder)
	replaceAll(reKVSecret, "${1}${2}"+RedactedPlaceholder)

	var flags []string
	for _, rule := range promptInjectionRules {
		if rule.re.MatchString(s) {
			flags = append(flags, rule.id)
		}
	}

	if len(flags) > 0 {
		neutralized := strings.ReplaceAll(s, "<|im_start|>", "[im_start]")
		neutralized = strings.ReplaceAll(neutralized, "<|im_end|>", "[im_end]")
		neutralized = strings.ReplaceAll(neutralized, "</tool_response>", "[/tool_response]")
		neutralized = strings.ReplaceAll(neutralized, "<tool_response>", "[tool_response]")
		neutralized = strings.ReplaceAll(neutralized, "</system>", "[/system]")
		neutralized = strings.ReplaceAll(neutralized, "<system>", "[system]")
		s = "[UNTRUSTED_ENDPOINT_DATA_BEGIN]\n" + neutralized + "\n[UNTRUSTED_ENDPOINT_DATA_END]"
	}

	return SanitizeResult{
		Output:                 s,
		RedactedCount:          count,
		PromptInjectionFlagged: len(flags) > 0,
		Flags:                  flags,
	}
}

// SanitizeValue recursively sanitizes strings inside maps and slices returned by endpoints.
func SanitizeValue(v any) (any, int, bool) {
	switch x := v.(type) {
	case string:
		res := SanitizeText(x)
		return res.Output, res.RedactedCount, res.PromptInjectionFlagged
	case map[string]any:
		out := make(map[string]any, len(x))
		totalRedacted := 0
		flagged := false
		for k, val := range x {
			sv, rc, fl := SanitizeValue(val)
			out[k] = sv
			totalRedacted += rc
			flagged = flagged || fl
		}
		return out, totalRedacted, flagged
	case []any:
		out := make([]any, len(x))
		totalRedacted := 0
		flagged := false
		for i, val := range x {
			sv, rc, fl := SanitizeValue(val)
			out[i] = sv
			totalRedacted += rc
			flagged = flagged || fl
		}
		return out, totalRedacted, flagged
	default:
		return v, 0, false
	}
}
