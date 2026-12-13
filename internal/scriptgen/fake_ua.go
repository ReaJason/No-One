package scriptgen

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"strings"
)

type FakeUATemplate struct {
	WithToken string
	Plain     string
}

var fakeUserAgentTemplates = []FakeUATemplate{
	{
		WithToken: "Mozilla/5.0 (Windows NT 10.0; Win64; x64; %s) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
		Plain:     "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
	},
	{
		WithToken: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7; %s) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/132.0.0.0 Safari/537.36",
		Plain:     "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/132.0.0.0 Safari/537.36",
	},
	{
		WithToken: "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko; %s) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0",
		Plain:     "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0",
	},
	{
		WithToken: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko; %s) Version/18.2 Safari/605.1.15",
		Plain:     "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.2 Safari/605.1.15",
	},
	{
		WithToken: "Mozilla/5.0 (X11; Linux x86_64; %s) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36",
		Plain:     "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36",
	},
	{
		WithToken: "Mozilla/5.0 (Windows NT 10.0; Win64; x64; %s; rv:133.0) Gecko/20100101 Firefox/133.0",
		Plain:     "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:133.0) Gecko/20100101 Firefox/133.0",
	},
	{
		WithToken: "Mozilla/5.0 (X11; Ubuntu; Linux x86_64; %s; rv:132.0) Gecko/20100101 Firefox/132.0",
		Plain:     "Mozilla/5.0 (X11; Ubuntu; Linux x86_64; rv:132.0) Gecko/20100101 Firefox/132.0",
	},
}

func FakeUserAgentTemplates() []FakeUATemplate {
	out := make([]FakeUATemplate, len(fakeUserAgentTemplates))
	copy(out, fakeUserAgentTemplates)
	return out
}

func ExtractTokenFromFakeUserAgent(ua string) (string, bool) {
	trimmed := strings.TrimSpace(ua)
	if trimmed == "" {
		return "", false
	}
	for _, tpl := range fakeUserAgentTemplates {
		if trimmed == tpl.Plain {
			return "", true
		}
		prefix, suffix, ok := strings.Cut(tpl.WithToken, "%s")
		if !ok {
			continue
		}
		if len(trimmed) >= len(prefix)+len(suffix) &&
			strings.HasPrefix(trimmed, prefix) &&
			strings.HasSuffix(trimmed, suffix) {
			return trimmed[len(prefix) : len(trimmed)-len(suffix)], true
		}
	}
	return trimmed, false
}

func PreservesExistingUserAgentForGate(existingUA, gateValue string) bool {
	existing := strings.TrimSpace(existingUA)
	if existing == "" {
		return false
	}
	expected := strings.TrimSpace(gateValue)
	if token, matched := ExtractTokenFromFakeUserAgent(existing); matched {
		return token == expected
	}
	if expected == "" {
		return true
	}
	return strings.Contains(existing, expected)
}

func embedTokenInFakeUserAgent(token string) string {
	trimmed := strings.TrimSpace(token)
	if len(trimmed) >= len("Mozilla/") && strings.EqualFold(trimmed[:len("Mozilla/")], "Mozilla/") {
		return trimmed
	}
	idx := 0
	if n, err := rand.Int(rand.Reader, big.NewInt(int64(len(fakeUserAgentTemplates)))); err == nil {
		idx = int(n.Int64())
	}
	tpl := fakeUserAgentTemplates[idx]
	if trimmed == "" {
		return tpl.Plain
	}
	return fmt.Sprintf(tpl.WithToken, trimmed)
}
