package diag

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func FuzzDiagParseSanitizeAndLLMBudget(f *testing.F) {
	f.Add([]byte(`{"runtime":{"language":"nodejs","language_version":"22.0.0","sapi_or_host":"node"},"host":{"hostname":"node-01","os_name":"Linux","arch":"amd64"}}`), "val\x00\x07\x1b[31m", "0:0:0:0:0:0:0:1")
	f.Add([]byte(`{}`), "", "::ffff:127.0.0.1")
	f.Add([]byte("not-json"), "\r\n\t\x00\x7f", "invalid-ip")

	f.Fuzz(func(t *testing.T, rawJSON []byte, dirtyText, rawIP string) {
		// 1. Untrusted diagnostic payloads must never panic during parse/validate.
		_, _ = ParseAndValidateSysInfo(map[string][]byte{"data": rawJSON}, ParseDiagOptions{Scope: ProbeScopeFull})

		// 2. SanitizeControlChars must be idempotent and strip disallowed C0 control chars.
		cleanedNoNL := SanitizeControlChars(dirtyText, false)
		if again := SanitizeControlChars(cleanedNoNL, false); again != cleanedNoNL {
			t.Fatalf("SanitizeControlChars(allowNewlines=false) not idempotent: %q != %q", again, cleanedNoNL)
		}
		for i := 0; i < len(cleanedNoNL); i++ {
			c := cleanedNoNL[i]
			if c == 0 || (c < 0x20 && c != '\t') {
				t.Fatalf("SanitizeControlChars(allowNewlines=false) kept C0 control byte 0x%02x in %q", c, cleanedNoNL)
			}
		}

		cleanedWithNL := SanitizeControlChars(dirtyText, true)
		if again := SanitizeControlChars(cleanedWithNL, true); again != cleanedWithNL {
			t.Fatalf("SanitizeControlChars(allowNewlines=true) not idempotent: %q != %q", again, cleanedWithNL)
		}

		// 3. NormalizeSnapshot must be idempotent and BuildLLMCompactView must honor the 2048-byte budget.
		reqAlloc := int64(4096)
		snap := &SysInfoSnapshot{
			SchemaVersion: "1.0",
			Runtime: RuntimeInfo{
				Language:        "php",
				LanguageVersion: "8.4.5",
				SAPIOrHost:      "fpm-fcgi",
			},
			Host: HostInfo{
				Hostname: dirtyText,
				OSFamily: "linux",
				Arch:     "amd64",
			},
			Memory: &MemoryInfo{
				Model:                 MemoryModelRequestScoped,
				RequestAllocatedBytes: &reqAlloc,
			},
			Network: &NetworkInfo{
				LocalIPs: []string{rawIP, "0:0:0:0:0:0:0:1"},
			},
			Env: map[string]string{
				"KEY_" + strings.Repeat("A", 8): dirtyText,
			},
			Meta: ProbeMeta{
				ProbeWarnings: []string{dirtyText, strings.Repeat("w", 256)},
			},
		}

		NormalizeSnapshot(snap, ParseDiagOptions{})
		firstJSON, err := json.Marshal(snap)
		if err != nil {
			t.Fatalf("marshal after first NormalizeSnapshot: %v", err)
		}

		NormalizeSnapshot(snap, ParseDiagOptions{})
		secondJSON, err := json.Marshal(snap)
		if err != nil {
			t.Fatalf("marshal after second NormalizeSnapshot: %v", err)
		}
		if !bytes.Equal(firstJSON, secondJSON) {
			t.Fatalf("NormalizeSnapshot is not idempotent")
		}

		compact, err := BuildLLMCompactView(snap, 2048)
		if err != nil {
			t.Fatalf("BuildLLMCompactView: %v", err)
		}
		if len(compact) > 2048 {
			t.Fatalf("BuildLLMCompactView exceeded 2048B budget: got %d bytes", len(compact))
		}
		if !json.Valid(compact) {
			t.Fatalf("BuildLLMCompactView emitted invalid JSON")
		}
	})
}
