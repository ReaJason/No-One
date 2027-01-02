package guardrails

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestNoRedactionOrSecretIsolationGuardrail(t *testing.T) {
	root := repoRoot(t)

	for _, removedDir := range []string{
		filepath.Join("internal", "secrets"),
		filepath.Join("internal", "wasmhost"),
	} {
		if _, err := os.Stat(filepath.Join(root, removedDir)); !os.IsNotExist(err) {
			t.Errorf("removed package %s must not be reintroduced (NoOne enforces full-visibility plaintext storage and display)", removedDir)
		}
	}

	forbiddenLiterals := []struct {
		pattern *regexp.Regexp
		reason  string
	}{
		{regexp.MustCompile(`\[REDACTED`), "redaction placeholder literal"},
		{regexp.MustCompile(`<SITE_PSK_REDACTED>`), "PSK preview redaction placeholder"},
		{regexp.MustCompile(`UNTRUSTED_ENDPOINT_DATA_BEGIN`), "endpoint output wrapper"},
		{regexp.MustCompile(`\b(RedactProxyURL|RedactURLForAudit|RedactPreview|redactEndpoint|redactSecrets|redactProxyUrl)\b`), "redaction helper function"},
		{regexp.MustCompile(`\b(MASKED_MCP_TOKEN|enableSecretMask|maskSecrets|RE_SENSITIVE_KEY|copySensitiveText|showAuthSecret|revealProxyAuth)\b`), "frontend secret masking logic"},
		{regexp.MustCompile(`\b(IsSensitiveTrafficName|ValidateForStorage)\b`), "traffic profile credential blacklist"},
		{regexp.MustCompile(`•{8}`), "masked dot placeholder"},
	}

	frontendPasswordInputRe := regexp.MustCompile(`type\s*=\s*(?:["']password["']|\{[^}]*["']password["'][^}]*\})`)
	frontendCSSMaskingRe := regexp.MustCompile(`(?i)-webkit-text-security|\bWebkitTextSecurity\b`)

	scanRoots := []struct {
		rel  string
		exts []string
	}{
		{rel: "cmd", exts: []string{".go"}},
		{rel: "internal", exts: []string{".go"}},
		{rel: filepath.Join("frontend", "src"), exts: []string{".ts", ".tsx", ".css"}},
		{rel: filepath.Join("runtimes", "connectors"), exts: []string{".java", ".cs", ".ashx", ".php", ".js", ".asp"}},
		{rel: filepath.Join("runtimes", "plugins"), exts: []string{".java", ".cs", ".php", ".js", ".asp"}},
		{rel: filepath.Join("runtimes", "javagen-cli", "src", "main"), exts: []string{".java"}},
	}

	for _, sr := range scanRoots {
		base := filepath.Join(root, sr.rel)
		err := filepath.WalkDir(base, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				switch d.Name() {
				case "bin", "obj", "out", "target", "node_modules":
					return filepath.SkipDir
				}
				return nil
			}
			rel, _ := filepath.Rel(root, path)
			relSlash := filepath.ToSlash(rel)

			if strings.HasSuffix(relSlash, "_test.go") || strings.HasSuffix(relSlash, ".test.ts") || strings.HasSuffix(relSlash, ".test.tsx") {
				return nil
			}
			matchedExt := false
			for _, ext := range sr.exts {
				if strings.HasSuffix(relSlash, ext) {
					matchedExt = true
					break
				}
			}
			if !matchedExt {
				return nil
			}

			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			text := string(raw)
			for _, rule := range forbiddenLiterals {
				if loc := rule.pattern.FindString(text); loc != "" {
					t.Errorf("%s contains forbidden %s (%q); NoOne requires full plaintext visibility without redaction", relSlash, rule.reason, loc)
				}
			}
			if strings.HasPrefix(relSlash, "frontend/src/") {
				if loc := frontendPasswordInputRe.FindString(text); loc != "" {
					t.Errorf("%s masks input with %q; NoOne requires plaintext input display without masking", relSlash, loc)
				}
				if loc := frontendCSSMaskingRe.FindString(text); loc != "" {
					t.Errorf("%s masks text via CSS %q; NoOne forbids -webkit-text-security masking", relSlash, loc)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", sr.rel, err)
		}
	}
}

func TestNoRedactionPolicyDocumented(t *testing.T) {
	root := repoRoot(t)

	agentsRaw, err := os.ReadFile(filepath.Join(root, "AGENTS.md"))
	if err != nil {
		t.Fatalf("read AGENTS.md: %v", err)
	}
	if !strings.Contains(string(agentsRaw), "No-Redaction") {
		t.Errorf("AGENTS.md must explicitly document the No-Redaction / Full-Visibility policy for code reviews")
	}
}
