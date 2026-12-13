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

func TestExtractTokenFromFakeUserAgent(t *testing.T) {
	winUA := "Mozilla/5.0 (Windows NT 10.0; Win64; x64; lLAqLK) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	token, matched := ExtractTokenFromFakeUserAgent(winUA)
	if !matched || token != "lLAqLK" {
		t.Fatalf("ExtractTokenFromFakeUserAgent(%q) = (%q, %v), want (\"lLAqLK\", true)", winUA, token, matched)
	}

	for _, tpl := range FakeUserAgentTemplates() {
		rendered := strings.Replace(tpl.WithToken, "%s", "AbC-123_xy", 1)
		got, ok := ExtractTokenFromFakeUserAgent(rendered)
		if !ok || got != "AbC-123_xy" {
			t.Fatalf("ExtractTokenFromFakeUserAgent(%q) = (%q, %v), want (\"AbC-123_xy\", true)", rendered, got, ok)
		}
		plainGot, plainOK := ExtractTokenFromFakeUserAgent(tpl.Plain)
		if !plainOK || plainGot != "" {
			t.Fatalf("ExtractTokenFromFakeUserAgent(%q) = (%q, %v), want (\"\", true)", tpl.Plain, plainGot, plainOK)
		}
	}

	customFullUA := "Mozilla/5.0 (CustomClient/1.0) TestEngine/2.0"
	if got, ok := ExtractTokenFromFakeUserAgent(customFullUA); ok || got != customFullUA {
		t.Fatalf("ExtractTokenFromFakeUserAgent(%q) = (%q, %v), want (%q, false)", customFullUA, got, ok, customFullUA)
	}
}

func TestPreservesExistingUserAgentForGate(t *testing.T) {
	winUA := "Mozilla/5.0 (Windows NT 10.0; Win64; x64; lLAqLK) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	if !PreservesExistingUserAgentForGate(winUA, "lLAqLK") {
		t.Fatalf("expected matching template UA to be preserved")
	}
	if PreservesExistingUserAgentForGate(winUA, "Other1") {
		t.Fatalf("expected mismatched token not to preserve old template UA")
	}
	if PreservesExistingUserAgentForGate(winUA, "") {
		t.Fatalf("expected empty gate not to preserve tokenized template UA")
	}
	plainUA := FakeUserAgentTemplates()[0].Plain
	if !PreservesExistingUserAgentForGate(plainUA, "") {
		t.Fatalf("expected plain template UA to be preserved for empty gate")
	}
	if !PreservesExistingUserAgentForGate("CustomClient/1.0 lLAqLK", "lLAqLK") {
		t.Fatalf("expected custom UA containing token to be preserved")
	}
	if PreservesExistingUserAgentForGate("CustomClient/1.0", "lLAqLK") {
		t.Fatalf("expected custom UA missing token not to be preserved")
	}
}
