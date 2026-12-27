package guardrails

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"noone/internal/opsec"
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
			switch c {
			case '\\':
				escaped = true
			case '\'':
				inSingle = false
			}
			continue
		}
		if inDouble {
			switch c {
			case '\\':
				escaped = true
			case '"':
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
	slices.Sort(params)
	return params
}

func loadI18nCatalogs(t *testing.T, root string) (map[string]string, map[string]string) {
	t.Helper()
	enPath := filepath.Join(root, "frontend", "src", "lib", "i18n", "en.ts")
	zhPath := filepath.Join(root, "frontend", "src", "lib", "i18n", "zh.ts")
	enRaw, err := os.ReadFile(enPath)
	if err != nil {
		t.Fatalf("read %s: %v", enPath, err)
	}
	zhRaw, err := os.ReadFile(zhPath)
	if err != nil {
		t.Fatalf("read %s: %v", zhPath, err)
	}
	en := parseCatalogEntries(t, extractCatalogObjectBlock(t, string(enRaw), "EN_MESSAGES"), "EN_MESSAGES")
	zh := parseCatalogEntries(t, extractCatalogObjectBlock(t, string(zhRaw), "ZH_MESSAGES"), "ZH_MESSAGES")
	return en, zh
}

func TestI18nCatalogCompleteness(t *testing.T) {
	root := repoRoot(t)
	i18nPath := filepath.Join(root, "frontend", "src", "lib", "i18n.tsx")
	i18nDir := filepath.Join(root, "frontend", "src", "lib", "i18n")
	en, zh := loadI18nCatalogs(t, root)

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
		clean := filepath.Clean(path)
		if clean == filepath.Clean(i18nPath) || strings.HasPrefix(clean, filepath.Clean(i18nDir)+string(os.PathSeparator)) {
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

func extractTSRecordBlock(t *testing.T, src, declName string) string {
	t.Helper()
	re := regexp.MustCompile(`export const ` + regexp.QuoteMeta(declName) + `(?:\s*:\s*[^=]+)?\s*=\s*\{`)
	loc := re.FindStringIndex(src)
	if loc == nil {
		t.Fatalf("could not locate %s in frontend/src/lib/opsec.ts", declName)
	}
	start := loc[1] - 1
	end := strings.IndexByte(src[start:], '}')
	if end < 0 {
		t.Fatalf("unterminated object literal for %s in frontend/src/lib/opsec.ts", declName)
	}
	return src[start+1 : start+end]
}

func parseTSRecordEntries(t *testing.T, block, name string) map[string]string {
	t.Helper()
	reEntry := regexp.MustCompile(`(?m)^\s*'([a-z0-9_.]+)'\s*:\s*'([a-z0-9_.]+)'\s*,?\s*$`)
	entries := make(map[string]string)
	for _, m := range reEntry.FindAllStringSubmatch(block, -1) {
		k, v := m[1], m[2]
		if _, exists := entries[k]; exists {
			t.Errorf("%s contains duplicate operation ID %q", name, k)
		}
		entries[k] = v
	}
	if len(entries) == 0 {
		t.Fatalf("%s parsed 0 entries", name)
	}
	return entries
}

func TestOpsecCatalogFrontendI18nParity(t *testing.T) {
	root := repoRoot(t)
	opsecRaw, err := os.ReadFile(filepath.Join(root, "frontend", "src", "lib", "opsec.ts"))
	if err != nil {
		t.Fatalf("read opsec.ts: %v", err)
	}
	opsecSrc := string(opsecRaw)

	en, zh := loadI18nCatalogs(t, root)
	labelKeys := parseTSRecordEntries(t, extractTSRecordBlock(t, opsecSrc, "OPSEC_OPERATION_LABEL_KEYS"), "OPSEC_OPERATION_LABEL_KEYS")
	warningKeys := parseTSRecordEntries(t, extractTSRecordBlock(t, opsecSrc, "OPSEC_OPERATION_WARNING_KEYS"), "OPSEC_OPERATION_WARNING_KEYS")

	ops := opsec.Catalog()
	catalogIDs := make(map[string]bool, len(ops))
	seenZhWarnings := make(map[string]string, len(ops))

	for _, op := range ops {
		catalogIDs[op.ID] = true
		labelKey, ok := labelKeys[op.ID]
		if !ok {
			t.Errorf("OPSEC_OPERATION_LABEL_KEYS missing backend operation %q", op.ID)
		} else {
			if _, ok := en[labelKey]; !ok {
				t.Errorf("EN_MESSAGES missing label key %q for %q", labelKey, op.ID)
			}
			if _, ok := zh[labelKey]; !ok {
				t.Errorf("ZH_MESSAGES missing label key %q for %q", labelKey, op.ID)
			}
		}

		warningKey, ok := warningKeys[op.ID]
		if !ok {
			t.Errorf("OPSEC_OPERATION_WARNING_KEYS missing backend operation %q", op.ID)
			continue
		}
		enWarn, ok := en[warningKey]
		if !ok {
			t.Errorf("EN_MESSAGES missing warning key %q for %q", warningKey, op.ID)
		} else if enWarn != op.Warning {
			t.Errorf("EN_MESSAGES[%q] = %q, want backend opsec.Catalog Warning %q", warningKey, enWarn, op.Warning)
		}
		zhWarn, ok := zh[warningKey]
		if !ok {
			t.Errorf("ZH_MESSAGES missing warning key %q for %q", warningKey, op.ID)
		} else if prevID, exists := seenZhWarnings[zhWarn]; exists {
			t.Errorf("duplicate ZH warning text between %q and %q: %q", prevID, op.ID, zhWarn)
		} else {
			seenZhWarnings[zhWarn] = op.ID
		}
	}

	for id := range labelKeys {
		if !catalogIDs[id] {
			t.Errorf("OPSEC_OPERATION_LABEL_KEYS contains orphan operation %q not in opsec.Catalog()", id)
		}
	}
	for id := range warningKeys {
		if !catalogIDs[id] {
			t.Errorf("OPSEC_OPERATION_WARNING_KEYS contains orphan operation %q not in opsec.Catalog()", id)
		}
	}
}
