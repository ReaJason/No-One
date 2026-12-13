package scriptgen

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"strings"
)

type fakeUATemplate struct {
	withToken string
	plain     string
}

var fakeUserAgentTemplates = []fakeUATemplate{
	{
		withToken: "Mozilla/5.0 (Windows NT 10.0; Win64; x64; %s) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
		plain:     "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
	},
	{
		withToken: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7; %s) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/132.0.0.0 Safari/537.36",
		plain:     "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/132.0.0.0 Safari/537.36",
	},
	{
		withToken: "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko; %s) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0",
		plain:     "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0",
	},
	{
		withToken: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko; %s) Version/18.2 Safari/605.1.15",
		plain:     "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.2 Safari/605.1.15",
	},
	{
		withToken: "Mozilla/5.0 (X11; Linux x86_64; %s) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36",
		plain:     "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36",
	},
	{
		withToken: "Mozilla/5.0 (Windows NT 10.0; Win64; x64; %s; rv:133.0) Gecko/20100101 Firefox/133.0",
		plain:     "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:133.0) Gecko/20100101 Firefox/133.0",
	},
	{
		withToken: "Mozilla/5.0 (X11; Ubuntu; Linux x86_64; %s; rv:132.0) Gecko/20100101 Firefox/132.0",
		plain:     "Mozilla/5.0 (X11; Ubuntu; Linux x86_64; rv:132.0) Gecko/20100101 Firefox/132.0",
	},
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
		return tpl.plain
	}
	return fmt.Sprintf(tpl.withToken, trimmed)
}
