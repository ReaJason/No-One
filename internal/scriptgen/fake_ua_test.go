package scriptgen

import (
	"strings"
	"testing"
)

func TestEmbedTokenInFakeUserAgent(t *testing.T) {
	token := "aBcDeF"
	seen := make(map[string]struct{})
	for range 32 {
		ua := embedTokenInFakeUserAgent(token)
		if !strings.HasPrefix(ua, "Mozilla/5.0 (") {
			t.Fatalf("expected standard browser UA prefix, got %q", ua)
		}
		idx := strings.Index(ua, token)
		if idx <= 0 || idx+len(token) >= len(ua) {
			t.Fatalf("expected token %q embedded in middle of UA, got %q", token, ua)
		}
		seen[ua] = struct{}{}
	}
	if len(seen) < 2 {
		t.Fatalf("expected randomized fake User-Agent selection, got only %d distinct value(s)", len(seen))
	}
}

func TestEmbedTokenInFakeUserAgentHandlesEmptyAndFullUA(t *testing.T) {
	plain := embedTokenInFakeUserAgent("")
	if !strings.HasPrefix(plain, "Mozilla/5.0 (") || strings.Contains(plain, "%s") {
		t.Fatalf("unexpected plain fake UA: %q", plain)
	}

	customFullUA := "Mozilla/5.0 (CustomClient/1.0) TestEngine/2.0"
	if got := embedTokenInFakeUserAgent(customFullUA); got != customFullUA {
		t.Fatalf("expected existing full UA to be preserved, got %q", got)
	}
}
