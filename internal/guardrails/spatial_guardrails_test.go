package guardrails

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestFrontendSpatialTokensDefined(t *testing.T) {
	root := repoRoot(t)
	cssPath := filepath.Join(root, "frontend", "src", "styles.css")
	raw, err := os.ReadFile(cssPath)
	if err != nil {
		t.Fatalf("read %s: %v", cssPath, err)
	}
	src := string(raw)

	requiredRootTokens := []string{
		"--sp-1: 4px;",
		"--sp-2: 8px;",
		"--sp-3: 12px;",
		"--sp-4: 16px;",
		"--sp-6: 24px;",
		"--sp-8: 32px;",
		"--sp-intra: var(--sp-1);",
		"--sp-inter: var(--sp-3);",
		"--sp-card: var(--sp-4);",
		"--sp-section: var(--sp-6);",
		"--sp-page: var(--sp-8);",
	}
	for _, token := range requiredRootTokens {
		if !strings.Contains(src, token) {
			t.Errorf("frontend/src/styles.css missing spatial token declaration %q", token)
		}
	}

	requiredThemeBindings := []string{
		"--spacing-1: var(--sp-1);",
		"--spacing-2: var(--sp-2);",
		"--spacing-3: var(--sp-3);",
		"--spacing-4: var(--sp-4);",
		"--spacing-6: var(--sp-6);",
		"--spacing-8: var(--sp-8);",
	}
	for _, binding := range requiredThemeBindings {
		if !strings.Contains(src, binding) {
			t.Errorf("frontend/src/styles.css missing @theme inline spacing binding %q", binding)
		}
	}
}

func TestFrontendNoOffGridOrNonTokenSpacing(t *testing.T) {
	root := repoRoot(t)
	srcDir := filepath.Join(root, "frontend", "src")

	reSVGPath := regexp.MustCompile(`\bd="[^"]*"`)
	reSpacingClass := regexp.MustCompile(`(?:^|[^A-Za-z0-9_-])(-?(?:gap(?:-[xy])?|space-[xy]|p[trblxyse]?|m[trblxyse]?))-(\[[^\]]+\]|[0-9]+(?:\.[0-9]+)?|px)(?:[^A-Za-z0-9_-]|$)`)
	allowedTokens := map[string]bool{
		"0": true,
		"1": true,
		"2": true,
		"3": true,
		"4": true,
		"6": true,
		"8": true,
	}

	if err := filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if (!strings.HasSuffix(path, ".ts") && !strings.HasSuffix(path, ".tsx")) || strings.HasSuffix(path, ".test.ts") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		lines := strings.Split(string(data), "\n")
		for idx, rawLine := range lines {
			line := reSVGPath.ReplaceAllString(rawLine, "")
			rest := line
			for {
				loc := reSpacingClass.FindStringSubmatchIndex(rest)
				if loc == nil {
					break
				}
				prop := rest[loc[2]:loc[3]]
				val := rest[loc[4]:loc[5]]
				if !allowedTokens[val] {
					t.Errorf("%s:%d uses off-grid or non-token spacing class %s-%s (allowed steps: 0, 1, 2, 3, 4, 6, 8)", filepath.ToSlash(rel), idx+1, prop, val)
				}
				advance := loc[5]
				if advance <= 0 || advance >= len(rest) {
					break
				}
				rest = rest[advance:]
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("walk frontend/src: %v", err)
	}
}

func TestFrontendMonotonicNestingAndFieldDescribedBy(t *testing.T) {
	root := repoRoot(t)

	// 1. Verify Field / FieldGroup enforce >= 1:3 proximity ratio and provide aria-describedby context.
	fieldPath := filepath.Join(root, "frontend", "src", "components", "ui", "field.tsx")
	fieldRaw, err := os.ReadFile(fieldPath)
	if err != nil {
		t.Fatalf("read %s: %v", fieldPath, err)
	}
	fieldSrc := string(fieldRaw)

	reFieldVertical := regexp.MustCompile(`vertical:\s*'[^']*\bgap-(\d+)\b`)
	reFieldGroup := regexp.MustCompile(`data-slot="field-group"[\s\S]{0,200}\bgap-(\d+)\b`)

	vMatch := reFieldVertical.FindStringSubmatch(fieldSrc)
	gMatch := reFieldGroup.FindStringSubmatch(fieldSrc)
	if vMatch == nil || gMatch == nil {
		t.Fatalf("could not parse vertical Field gap or FieldGroup gap in field.tsx")
	}
	intraStep, _ := strconv.Atoi(vMatch[1])
	interStep, _ := strconv.Atoi(gMatch[1])
	if intraStep <= 0 || interStep < intraStep*3 {
		t.Errorf("Field proximity ratio violation: gap_intra=%dpx, gap_inter=%dpx (need gap_inter >= 3 * gap_intra)", intraStep*4, interStep*4)
	}

	for _, sym := range []string{"FieldContext", "useFieldDescribedBy", "registerDescription", "registerError"} {
		if !strings.Contains(fieldSrc, sym) {
			t.Errorf("frontend/src/components/ui/field.tsx missing semantic aria-describedby symbol %q", sym)
		}
	}

	// 2. Verify all core form control primitives wire useFieldDescribedBy / aria-describedby.
	controlFiles := []struct {
		file     string
		required string
	}{
		{"input.tsx", "useFieldDescribedBy"},
		{"textarea.tsx", "useFieldDescribedBy"},
		{"native-select.tsx", "useFieldDescribedBy"},
		{"checkbox.tsx", "useFieldDescribedBy"},
		{"switch.tsx", "useFieldDescribedBy"},
		{"combobox.tsx", "useFieldDescribedBy"},
		{"segmented-control.tsx", "useFieldDescribedBy"},
		{"radio-group.tsx", "aria-describedby"},
	}
	for _, tc := range controlFiles {
		p := filepath.Join(root, "frontend", "src", "components", "ui", tc.file)
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		if !strings.Contains(string(raw), tc.required) {
			t.Errorf("frontend/src/components/ui/%s must wire %s", tc.file, tc.required)
		}
	}

	// 3. Scan frontend/src for flat vertical cards (gap >= padding) and Field intra-gap overrides.
	rePad := regexp.MustCompile(`\bp-(\d+)\b`)
	reGap := regexp.MustCompile(`\bgap-(\d+)\b`)
	reFieldOverride := regexp.MustCompile(`<Field\b[^>]*\bgap-(\d+)\b`)
	srcDir := filepath.Join(root, "frontend", "src")

	if err := filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".tsx") {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		lines := strings.Split(string(raw), "\n")
		for idx, line := range lines {
			if m := reFieldOverride.FindStringSubmatch(line); len(m) > 1 && m[1] != "1" {
				t.Errorf("%s:%d overrides <Field> vertical intra-group gap with gap-%s (must stay at gap-1)", filepath.ToSlash(rel), idx+1, m[1])
			}
			if strings.Contains(line, "flex-col") && strings.Contains(line, "border") &&
				(strings.Contains(line, "bg-card") || strings.Contains(line, "bg-muted") || strings.Contains(line, "bg-popover")) {
				pm := rePad.FindStringSubmatch(line)
				gm := reGap.FindStringSubmatch(line)
				if pm != nil && gm != nil {
					pVal, _ := strconv.Atoi(pm[1])
					gVal, _ := strconv.Atoi(gm[1])
					if gVal >= pVal && pVal > 0 {
						t.Errorf("%s:%d violates monotonic card nesting: flex-col surface uses gap-%d >= p-%d", filepath.ToSlash(rel), idx+1, gVal, pVal)
					}
				}
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("walk frontend/src: %v", err)
	}
}
