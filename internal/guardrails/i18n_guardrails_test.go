package guardrails

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

func extractCatalogObjectBlock(t *testing.T, src, declName string) string {
	t.Helper()
	re := regexp.MustCompile(`export const ` + regexp.QuoteMeta(declName) + `(?:\s*:\s*[^=]+)?\s*=\s*\{`)
	loc := re.FindStringIndex(src)
	if loc == nil {
		t.Fatalf("could not locate %s in frontend/src/lib/i18n.tsx", declName)
	}
	start := loc[1] - 1
	depth := 0
	inSingle := false
	inDouble := false
	escaped := false
	for i := start; i < len(src); i++ {
		c := src[i]
		if escaped {
			escaped = false
			continue
		}
		if inSingle {
			if c == '\\' {
				escaped = true
			} else if c == '\'' {
				inSingle = false
			}
			continue
		}
		if inDouble {
			if c == '\\' {
				escaped = true
			} else if c == '"' {
				inDouble = false
			}
			continue
		}
		switch c {
		case '\'':
			inSingle = true
		case '"':
			inDouble = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return src[start+1 : i]
			}
		}
	}
	t.Fatalf("unterminated object literal for %s in frontend/src/lib/i18n.tsx", declName)
	return ""
}

func parseCatalogEntries(t *testing.T, block, name string) map[string]string {
	t.Helper()
	reEntry := regexp.MustCompile(`(?m)^\s*'([a-z0-9_.]+)'\s*:\s*'((?:\\.|[^'\\])*)'\s*,?\s*$`)
	entries := make(map[string]string)
	for _, m := range reEntry.FindAllStringSubmatch(block, -1) {
		key := m[1]
		val := strings.ReplaceAll(m[2], `\'`, `'`)
		if _, exists := entries[key]; exists {
			t.Errorf("%s contains duplicate translation key %q", name, key)
		}
		if strings.TrimSpace(val) == "" {
			t.Errorf("%s has empty translation value for key %q", name, key)
		}
		entries[key] = val
	}
	if len(entries) == 0 {
		t.Fatalf("%s parsed 0 translation entries", name)
	}
	return entries
}

var (
	reDoubleBraces = regexp.MustCompile(`\{\{[^{}]*\}\}`)
	reSingleParam  = regexp.MustCompile(`\{(\w+)\}`)
)

func extractTemplateParams(s string) []string {
	cleaned := reDoubleBraces.ReplaceAllString(s, "")
	seen := make(map[string]bool)
	for _, m := range reSingleParam.FindAllStringSubmatch(cleaned, -1) {
		seen[m[1]] = true
	}
	params := make([]string, 0, len(seen))
	for p := range seen {
		params = append(params, p)
	}
	sort.Strings(params)
	return params
}

func TestI18nCatalogCompleteness(t *testing.T) {
	root := repoRoot(t)
	i18nPath := filepath.Join(root, "frontend", "src", "lib", "i18n.tsx")
	raw, err := os.ReadFile(i18nPath)
	if err != nil {
		t.Fatalf("read %s: %v", i18nPath, err)
	}
	src := string(raw)

	enBlock := extractCatalogObjectBlock(t, src, "EN_MESSAGES")
	zhBlock := extractCatalogObjectBlock(t, src, "ZH_MESSAGES")
	en := parseCatalogEntries(t, enBlock, "EN_MESSAGES")
	zh := parseCatalogEntries(t, zhBlock, "ZH_MESSAGES")

	for key, enVal := range en {
		zhVal, ok := zh[key]
		if !ok {
			t.Errorf("translation key %q exists in EN_MESSAGES but is missing from ZH_MESSAGES", key)
			continue
		}
		enParams := strings.Join(extractTemplateParams(enVal), ",")
		zhParams := strings.Join(extractTemplateParams(zhVal), ",")
		if enParams != zhParams {
			t.Errorf("translation key %q placeholder mismatch: EN={%s} ZH={%s}", key, enParams, zhParams)
		}
	}
	for key := range zh {
		if _, ok := en[key]; !ok {
			t.Errorf("translation key %q exists in ZH_MESSAGES but is missing from EN_MESSAGES", key)
		}
	}

	// Verify every literal t('...') / t("...") call across frontend/src references a defined key.
	reTCall := regexp.MustCompile(`\bt\(\s*['"]([a-z0-9_.]+)['"]`)
	srcDir := filepath.Join(root, "frontend", "src")
	if err := filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || (!strings.HasSuffix(path, ".ts") && !strings.HasSuffix(path, ".tsx")) {
			return nil
		}
		if filepath.Clean(path) == filepath.Clean(i18nPath) {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		for _, m := range reTCall.FindAllStringSubmatch(string(data), -1) {
			key := m[1]
			if _, ok := en[key]; !ok {
				t.Errorf("%s references undefined i18n key %q", filepath.ToSlash(rel), key)
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("walk frontend/src: %v", err)
	}
}
