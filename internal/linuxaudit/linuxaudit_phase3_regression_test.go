package linuxaudit

import (
	"strings"
	"testing"
)

func TestDecodeCapabilityMaskRejectsSignPrefixAndOversizedMask(t *testing.T) {
	for _, badMask := range []string{"-1", "+1", "-0x1", "+0x1"} {
		caps, err := DecodeCapabilityMask(badMask)
		if err == nil {
			t.Errorf("DecodeCapabilityMask(%q) unexpectedly succeeded with %v; signed prefixes must be rejected", badMask, caps)
		}
	}

	// Oversized 2048-char hex mask (8192 bits) must be rejected instead of expanding 8192 CAP_UNKNOWN_* entries.
	oversized := strings.Repeat("f", 2048)
	caps, err := DecodeCapabilityMask(oversized)
	if err == nil {
		t.Errorf("DecodeCapabilityMask(2048-char hex) unexpectedly succeeded and returned %d entries (want bounded error)", len(caps))
	}
}
