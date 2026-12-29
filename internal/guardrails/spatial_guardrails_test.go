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
		"--sp-0: 0px;",
		"--sp-1: 4px;",
		"--sp-2: 8px;",
		"--sp-3: 12px;",
		"--sp-4: 16px;",
		"--sp-6: 24px;",
		"--sp-8: 32px;",
		"--sp-intra: var(--sp-1);",
		"--sp-compact: var(--sp-2);",
		"--sp-inter: var(--sp-3);",
		"--sp-card: var(--sp-4);",
		"--sp-section: var(--sp-6);",
		"--sp-page: var(--sp-8);",
		"--radius-xs: 4px;",
		"--radius-sm: 4px;",
		"--radius-md: 8px;",
		"--radius-lg: 12px;",
		"--radius-xl: 16px;",
		"--radius-2xl: 20px;",
		"--radius-3xl: 24px;",
		"--radius-4xl: 32px;",
		"--status-ok:",
		"--status-warn:",
		"--status-info:",
		"--status-danger:",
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
		"0":  true,
		"1":  true,
		"2":  true,
		"3":  true,
		"4":  true,
		"6":  true,
		"8":  true,
		"10": true,
		"12": true,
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
				if strings.HasPrefix(prop, "space-") || strings.HasPrefix(prop, "-space-") {
					t.Errorf("%s:%d uses %s-%s; use flex/grid with gap-* instead of space-x/space-y", filepath.ToSlash(rel), idx+1, prop, val)
				} else if !allowedTokens[val] {
					t.Errorf("%s:%d uses off-grid or non-token spacing class %s-%s (allowed steps: 0, 1, 2, 3, 4, 6, 8, 10, 12)", filepath.ToSlash(rel), idx+1, prop, val)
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

	for _, sym := range []string{"FieldContext", "useFieldDescribedBy", "useFieldControl", "registerLabel", "registerControl", "registerDescription", "registerError"} {
		if !strings.Contains(fieldSrc, sym) {
			t.Errorf("frontend/src/components/ui/field.tsx missing semantic field association symbol %q", sym)
		}
	}

	// 2. Verify all core form control primitives wire useFieldControl / aria-describedby.
	controlFiles := []struct {
		file     string
		required []string
	}{
		{"input.tsx", []string{"useFieldControl", "aria-describedby"}},
		{"textarea.tsx", []string{"useFieldControl", "aria-describedby"}},
		{"native-select.tsx", []string{"useFieldControl", "aria-describedby"}},
		{"slider.tsx", []string{"useFieldControl", "aria-describedby"}},
		{"checkbox.tsx", []string{"useFieldControl", "aria-describedby"}},
		{"switch.tsx", []string{"useFieldControl", "aria-describedby"}},
		{"combobox.tsx", []string{"useFieldControl", "aria-describedby"}},
		{"segmented-control.tsx", []string{"useFieldControl", "aria-describedby"}},
		{"radio-group.tsx", []string{"useFieldControl", "aria-describedby"}},
	}
	for _, tc := range controlFiles {
		p := filepath.Join(root, "frontend", "src", "components", "ui", tc.file)
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		for _, req := range tc.required {
			if !strings.Contains(string(raw), req) {
				t.Errorf("frontend/src/components/ui/%s must wire %s", tc.file, req)
			}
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

type jsxTagSpan struct {
	line int
	raw  string
}

func extractJSXOpeningTags(src, tagName string) []jsxTagSpan {
	prefix := "<" + tagName
	var out []jsxTagSpan
	line := 1
	for i := 0; i < len(src); i++ {
		if src[i] == '\n' {
			line++
			continue
		}
		if !strings.HasPrefix(src[i:], prefix) {
			continue
		}
		nextIdx := i + len(prefix)
		if nextIdx >= len(src) {
			break
		}
		nextCh := src[nextIdx]
		if nextCh != ' ' && nextCh != '\t' && nextCh != '\n' && nextCh != '\r' && nextCh != '>' && nextCh != '/' {
			continue
		}
		startLine := line
		braceDepth := 0
		var quote byte
		end := -1
		for j := nextIdx; j < len(src); j++ {
			ch := src[j]
			if quote != 0 {
				if ch == '\\' && j+1 < len(src) {
					j++
					continue
				}
				if ch == quote {
					quote = 0
				}
				continue
			}
			switch ch {
			case '"', '\'', '`':
				quote = ch
			case '{':
				braceDepth++
			case '}':
				if braceDepth > 0 {
					braceDepth--
				}
			case '>':
				if braceDepth == 0 {
					end = j + 1
				}
			}
			if end >= 0 {
				break
			}
		}
		if end > i {
			out = append(out, jsxTagSpan{line: startLine, raw: src[i:end]})
		}
	}
	return out
}

func TestFrontendBadgeNoClippingGuardrail(t *testing.T) {
	root := repoRoot(t)

	// 1. Badge primitive must never set overflow-hidden/clip or transition-all on its bordered shell,
	//    preventing WKWebView shared-backing RenderLayer border clipping and width transition clipping.
	badgePath := filepath.Join(root, "frontend", "src", "components", "ui", "badge.tsx")
	badgeRaw, err := os.ReadFile(badgePath)
	if err != nil {
		t.Fatalf("read %s: %v", badgePath, err)
	}
	badgeSrc := string(badgeRaw)
	for _, forbidden := range []string{"overflow-hidden", "overflow-clip", "overflow-x-hidden", "overflow-y-hidden", "transition-all"} {
		if strings.Contains(badgeSrc, forbidden) {
			t.Errorf("frontend/src/components/ui/badge.tsx must not contain %q (clips badge borders in composited scroll/table surfaces)", forbidden)
		}
	}
	for _, required := range []string{"transition-colors", "bg-clip-padding", "shrink-0", "whitespace-nowrap"} {
		if !strings.Contains(badgeSrc, required) {
			t.Errorf("frontend/src/components/ui/badge.tsx missing required unclipped badge token %q", required)
		}
	}

	// 2. Global styles.css must keep [data-slot='badge'] on standard round corner-shape and
	//    avoid retaining permanent transform layers via animation-fill-mode: both/forwards on view wrappers.
	cssPath := filepath.Join(root, "frontend", "src", "styles.css")
	cssRaw, err := os.ReadFile(cssPath)
	if err != nil {
		t.Fatalf("read %s: %v", cssPath, err)
	}
	cssSrc := string(cssRaw)
	if strings.Contains(cssSrc, "corner-shape: superellipse") {
		reBadgeRound := regexp.MustCompile(`\[data-slot=['"]badge['"]\][\s\S]{0,80}?corner-shape:\s*round;`)
		if !reBadgeRound.MatchString(cssSrc) {
			t.Errorf("frontend/src/styles.css uses corner-shape: superellipse without resetting [data-slot='badge'] to corner-shape: round;")
		}
	}
	rePersistentViewTransform := regexp.MustCompile(`\.(?:noone-view-enter|noone-content-enter|noone-empty-enter|noone-tree-children)\s*\{[^}]*\b(?:both|forwards)\b`)
	if m := rePersistentViewTransform.FindString(cssSrc); m != "" {
		t.Errorf("frontend/src/styles.css retains post-animation transform compositing layer (%q); use backwards fill mode", m)
	}

	// 3. Audit every <Badge ...> usage across frontend/src:
	//    - Outer <Badge> must not carry overflow-hidden/overflow-clip/truncate (truncate belongs on an inner <span>).
	//    - Wrapping <Badge> (break-all / break-words / wrap-anywhere / whitespace-normal) must set both whitespace-normal and h-auto.
	reBadgeOuterClip := regexp.MustCompile(`(?:^|[^A-Za-z0-9_-])(?:overflow-(?:hidden|clip|[xy]-hidden)|truncate)(?:[^A-Za-z0-9_-]|$)`)
	reBadgeWrap := regexp.MustCompile(`(?:^|[^A-Za-z0-9_-])(?:break-all|break-words|wrap-anywhere|whitespace-normal)(?:[^A-Za-z0-9_-]|$)`)
	reWhitespaceNormal := regexp.MustCompile(`(?:^|[^A-Za-z0-9_-])whitespace-normal(?:[^A-Za-z0-9_-]|$)`)
	reHeightAuto := regexp.MustCompile(`(?:^|[^A-Za-z0-9_-])h-auto(?:[^A-Za-z0-9_-]|$)`)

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
		src := string(raw)
		for _, tag := range extractJSXOpeningTags(src, "Badge") {
			if m := reBadgeOuterClip.FindString(tag.raw); m != "" {
				t.Errorf("%s:%d applies %q directly on <Badge>; keep outer border unclipped and truncate an inner <span> instead", filepath.ToSlash(rel), tag.line, strings.TrimSpace(m))
			}
			if reBadgeWrap.MatchString(tag.raw) {
				if !reWhitespaceNormal.MatchString(tag.raw) || !reHeightAuto.MatchString(tag.raw) {
					t.Errorf("%s:%d enables text wrapping on <Badge> without both whitespace-normal and h-auto (causes single-line height/width clipping)", filepath.ToSlash(rel), tag.line)
				}
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("walk frontend/src for <Badge> usages: %v", err)
	}

	// 4. Guard against narrow fixed-width column/pill regressions that clip long badge labels
	//    such as ESTABLISHED (ProcNetView) or Invoke/Unload (PluginsView).
	procNetPath := filepath.Join(root, "frontend", "src", "components", "ProcNetView.tsx")
	procNetRaw, err := os.ReadFile(procNetPath)
	if err != nil {
		t.Fatalf("read %s: %v", procNetPath, err)
	}
	if strings.Contains(string(procNetRaw), `w-[92px]`) {
		t.Errorf("frontend/src/components/ProcNetView.tsx must not constrain port State column to w-[92px] (clips ESTABLISHED badge)")
	}

	pluginsPath := filepath.Join(root, "frontend", "src", "components", "PluginsView.tsx")
	pluginsRaw, err := os.ReadFile(pluginsPath)
	if err != nil {
		t.Fatalf("read %s: %v", pluginsPath, err)
	}
	if strings.Contains(string(pluginsRaw), `'w-12 shrink-0 rounded-sm px-2`) {
		t.Errorf("frontend/src/components/PluginsView.tsx must not lock action badge to w-12 with px-2 (clips Invoke/Unload labels)")
	}
}

func extractJSXAttrValue(tagRaw, attrName string) (string, bool) {
	prefix := attrName + "="
	idx := strings.Index(tagRaw, prefix)
	if idx < 0 {
		return "", false
	}
	pos := idx + len(prefix)
	if pos >= len(tagRaw) {
		return "", false
	}
	switch tagRaw[pos] {
	case '"', '\'':
		quote := tagRaw[pos]
		end := strings.IndexByte(tagRaw[pos+1:], quote)
		if end < 0 {
			return "", false
		}
		return tagRaw[pos+1 : pos+1+end], true
	case '{':
		depth := 0
		var quote byte
		for j := pos; j < len(tagRaw); j++ {
			ch := tagRaw[j]
			if quote != 0 {
				if ch == '\\' && j+1 < len(tagRaw) {
					j++
					continue
				}
				if ch == quote {
					quote = 0
				}
				continue
			}
			switch ch {
			case '"', '\'', '`':
				quote = ch
			case '{':
				depth++
			case '}':
				depth--
				if depth == 0 {
					return tagRaw[pos+1 : j], true
				}
			}
		}
	}
	return "", false
}

func stripJSXOpeningTagsPreservingNewlines(src, tagName string) string {
	tags := extractJSXOpeningTags(src, tagName)
	if len(tags) == 0 {
		return src
	}
	out := src
	for _, tag := range tags {
		idx := strings.Index(out, tag.raw)
		if idx < 0 {
			continue
		}
		newlines := strings.Repeat("\n", strings.Count(tag.raw, "\n"))
		out = out[:idx] + newlines + out[idx+len(tag.raw):]
	}
	return out
}

func TestFrontendThinOverlayScrollbarGuardrail(t *testing.T) {
	root := repoRoot(t)

	allowedRawOverflowFiles := map[string]bool{
		"frontend/src/components/ui/scroll-area.tsx":             true,
		"frontend/src/components/ui/table.tsx":                   true,
		"frontend/src/components/ui/combobox.tsx":                true,
		"frontend/src/components/ui/dropdown-menu.tsx":           true,
		"frontend/src/components/ui/sidebar.tsx":                 true,
		"frontend/src/components/ui/textarea.tsx":                true,
		"frontend/src/components/database/DatabaseSqlEditor.tsx": true,
	}

	for rel := range allowedRawOverflowFiles {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		src := string(raw)
		if !strings.Contains(src, "noone-scroll-viewport") {
			t.Errorf("%s is allowlisted for overflow-* classes but does not apply noone-scroll-viewport", rel)
		}
		if !strings.Contains(src, "ScrollBarOverlay") &&
			!strings.Contains(src, "StickyHorizontalScrollBar") &&
			!strings.Contains(src, "SingleAxisBar") {
			t.Errorf("%s is allowlisted for overflow-* classes but does not mount a custom scrollbar overlay", rel)
		}
	}

	reRawOverflow := regexp.MustCompile(`(?:^|[^A-Za-z0-9_-])overflow-(?:[xy]-)?(?:auto|scroll)(?:[^A-Za-z0-9_-]|$)`)
	reSmallPadRight := regexp.MustCompile(`(?:^|[^A-Za-z0-9_:-])p[re]-[0-3](?:[^A-Za-z0-9_-]|$)`)
	reSmallPadBottom := regexp.MustCompile(`(?:^|[^A-Za-z0-9_:-])pb-[0-3](?:[^A-Za-z0-9_-]|$)`)
	reSmallPadAllOrX := regexp.MustCompile(`(?:^|[^A-Za-z0-9_:-])(?:p|px)-[0-3](?:[^A-Za-z0-9_-]|$)`)
	reSmallPadAllOrY := regexp.MustCompile(`(?:^|[^A-Za-z0-9_:-])(?:p|py)-[0-3](?:[^A-Za-z0-9_-]|$)`)
	reSafePadRight := regexp.MustCompile(`(?:^|[^A-Za-z0-9_-])(?:[a-z]+:)?(?:p|px|pr|pe)-(?:4|6|8)(?:[^A-Za-z0-9_-]|$)`)
	reSafePadBottom := regexp.MustCompile(`(?:^|[^A-Za-z0-9_-])(?:[a-z]+:)?(?:p|py|pb)-(?:4|6|8)(?:[^A-Za-z0-9_-]|$)`)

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
		relSlash := filepath.ToSlash(rel)
		src := string(raw)

		if !allowedRawOverflowFiles[relSlash] {
			sanitized := stripJSXOpeningTagsPreservingNewlines(src, "Textarea")
			lines := strings.Split(sanitized, "\n")
			for idx, line := range lines {
				if m := reRawOverflow.FindString(line); m != "" {
					t.Errorf("%s:%d uses raw native scroll class %q; use <ScrollArea> or <ScrollBarOverlay> with noone-scroll-viewport", relSlash, idx+1, strings.TrimSpace(m))
				}
			}
		}

		for _, tag := range extractJSXOpeningTags(src, "ScrollArea") {
			if strings.Contains(tag.raw, `variant="compact"`) || strings.Contains(tag.raw, `variant="menu"`) {
				continue
			}
			vp, _ := extractJSXAttrValue(tag.raw, "viewportClassName")
			if strings.Contains(vp, "items-center") && strings.Contains(vp, "justify-center") {
				continue
			}

			hasY := !strings.Contains(tag.raw, `orientation="horizontal"`)
			hasX := strings.Contains(tag.raw, `orientation="horizontal"`) || strings.Contains(tag.raw, `orientation="both"`)
			padDisabled := strings.Contains(tag.raw, `padContent={false}`)
			padRightDisabled := strings.Contains(tag.raw, `padRight={false}`)

			if hasY {
				if padRightDisabled {
					if !strings.Contains(src, "sticky") || !strings.Contains(src, "right-0") || !reSafePadRight.MatchString(src) {
						t.Errorf("%s:%d <ScrollArea padRight={false}> requires a sticky right-0 column with >=16px right padding (pe-4/pr-4)", relSlash, tag.line)
					}
				} else {
					if reSmallPadRight.MatchString(vp) ||
						(reSmallPadAllOrX.MatchString(vp) && !reSafePadRight.MatchString(vp)) {
						t.Errorf("%s:%d <ScrollArea> viewportClassName=%q reduces vertical scrollbar hit-zone clearance below 16px (use pr-4/pe-4/p-4)", relSlash, tag.line, vp)
					}
					if padDisabled && !reSafePadRight.MatchString(vp) {
						t.Errorf("%s:%d <ScrollArea padContent={false}> lacks >=16px right padding in viewportClassName=%q", relSlash, tag.line, vp)
					}
				}
			}
			if hasX {
				if reSmallPadBottom.MatchString(vp) ||
					(reSmallPadAllOrY.MatchString(vp) && !reSafePadBottom.MatchString(vp)) {
					t.Errorf("%s:%d <ScrollArea> viewportClassName=%q reduces horizontal scrollbar hit-zone clearance below 16px (use pb-4/p-4)", relSlash, tag.line, vp)
				}
				if padDisabled && !reSafePadBottom.MatchString(vp) {
					t.Errorf("%s:%d <ScrollArea padContent={false}> lacks >=16px bottom padding in viewportClassName=%q", relSlash, tag.line, vp)
				}
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("walk frontend/src for scrollbar guardrails: %v", err)
	}
}

func TestFrontendDesignTokensAndRadiusGuardrail(t *testing.T) {
	root := repoRoot(t)
	srcDir := filepath.Join(root, "frontend", "src")

	reTextPx := regexp.MustCompile(`text-\[\d+(?:\.\d+)?px\]`)
	reBareRounded := regexp.MustCompile(`(?:^|[^A-Za-z0-9_-])rounded(?:[^A-Za-z0-9_-]|$)`)
	reRoundedArb := regexp.MustCompile(`rounded-\[[^\]]+\]`)
	reHalfStep := regexp.MustCompile(`(?:^|[^A-Za-z0-9_-])(?:[mp][trblxyse]?|gap(?:-[xy])?|size|w|h|min-w|min-h|max-w|max-h|top|right|bottom|left|inset(?:-[xy])?|start|end)-\d+\.5(?:[^A-Za-z0-9_-]|$)`)
	reRawPalette := regexp.MustCompile(`(?:^|[^A-Za-z0-9_-])(?:bg|text|border|ring|fill|stroke|from|via|to)-(?:slate|gray|zinc|neutral|stone|red|orange|amber|yellow|lime|green|emerald|teal|cyan|sky|blue|indigo|violet|purple|fuchsia|pink|rose)-\d{2,3}(?:/\d+)?(?:[^A-Za-z0-9_-]|$)`)
	reSVGPath := regexp.MustCompile(`\bd="[^"]*"`)

	if err := filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if (!strings.HasSuffix(path, ".ts") && !strings.HasSuffix(path, ".tsx")) ||
			strings.HasSuffix(path, ".test.ts") || strings.HasSuffix(path, ".test.tsx") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		relSlash := filepath.ToSlash(rel)
		lines := strings.Split(string(raw), "\n")
		for idx, rawLine := range lines {
			line := reSVGPath.ReplaceAllString(rawLine, "")
			if m := reTextPx.FindString(line); m != "" {
				t.Errorf("%s:%d uses arbitrary pixel font size %q; use typography tokens (text-3xs, text-2xs, text-xs, text-sm)", relSlash, idx+1, m)
			}
			if m := reBareRounded.FindString(line); m != "" {
				t.Errorf("%s:%d uses bare rounded class; use explicit concentric radius token (rounded-xs/sm/md/lg/xl/2xl/3xl/4xl/full)", relSlash, idx+1)
			}
			if m := reRoundedArb.FindString(line); m != "" {
				t.Errorf("%s:%d uses arbitrary radius class %q; use design token radius scale", relSlash, idx+1, m)
			}
			if m := reHalfStep.FindString(line); m != "" {
				t.Errorf("%s:%d uses fractional half-step class %q; use 4px-grid integer steps", relSlash, idx+1, strings.TrimSpace(m))
			}
			if m := reRawPalette.FindString(line); m != "" {
				t.Errorf("%s:%d uses raw Tailwind palette class %q; use semantic status/category design tokens", relSlash, idx+1, strings.TrimSpace(m))
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("walk frontend/src for design token guardrails: %v", err)
	}
}

func TestFrontendControlScaleConsistencyGuardrail(t *testing.T) {
	root := repoRoot(t)

	// 1. Typography tokens must use cn/tailwind-merge-safe numeric t-shirt names (text-2xs / text-3xs)
	//    rather than text-caption (which cn strips when merged with text-<color> classes).
	cssPath := filepath.Join(root, "frontend", "src", "styles.css")
	cssRaw, err := os.ReadFile(cssPath)
	if err != nil {
		t.Fatalf("read %s: %v", cssPath, err)
	}
	cssSrc := string(cssRaw)
	for _, reqTok := range []string{"--text-2xs:", "--text-3xs:"} {
		if !strings.Contains(cssSrc, reqTok) {
			t.Errorf("frontend/src/styles.css missing typography token %q", reqTok)
		}
	}
	if strings.Contains(cssSrc, "--text-caption") {
		t.Errorf("frontend/src/styles.css must not define --text-caption (stripped by cn when merged with color utilities); use --text-2xs / --text-3xs")
	}

	// 2. Core interactive UI primitives must default to canonical sm scale, and
	//    SegmentedControl / TabsList sm items must share the exact compact min-h-(--control-h-xs) px-2 text-2xs pill geometry.
	primitiveChecks := []struct {
		file     string
		required []string
	}{
		{"segmented-control.tsx", []string{"size: 'sm'", "min-h-(--control-h-xs) px-2 text-2xs"}},
		{"tabs.tsx", []string{"size: 'sm'", "min-h-(--control-h-xs) px-2 text-2xs"}},
		{"button.tsx", []string{"size: 'sm'", "size = 'sm'"}},
		{"toggle.tsx", []string{"size: 'sm'", "size = 'sm'"}},
		{"input.tsx", []string{"size = 'sm'"}},
		{"input-group.tsx", []string{"size = 'sm'"}},
		{"native-select.tsx", []string{"size = 'sm'"}},
		{"combobox.tsx", []string{"size = 'sm'"}},
	}
	for _, tc := range primitiveChecks {
		p := filepath.Join(root, "frontend", "src", "components", "ui", tc.file)
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		src := string(raw)
		for _, req := range tc.required {
			if !strings.Contains(src, req) {
				t.Errorf("frontend/src/components/ui/%s must contain %q to enforce canonical sm scale", tc.file, req)
			}
		}
	}

	// 3. Scan feature components for:
	//    - text-caption usages
	//    - SegmentedControl / SegmentedToggleGroup / TabsList / ToggleGroup using non-sm size
	//    - Off-grid HugeiconsIcon size={11|13|14|15|17|18|19} props or explicit size={...} inside Button/SegmentedControlItem/TabsTrigger
	//    - ToolPageHeader actions or Dialog/AlertDialog/Sheet footers using size="xs" / size="icon-xs" buttons
	reTextCaption := regexp.MustCompile(`(?:^|[^A-Za-z0-9_-])text-caption(?:[^A-Za-z0-9_-]|$)`)
	reNonSmSwitcher := regexp.MustCompile(`\bsize=["'](?:xs|default|lg)["']`)
	reOffGridIconProp := regexp.MustCompile(`<HugeiconsIcon\b[^>]*\bsize=\{(?:11|13|14|15|17|18|19)\}`)
	reControlBlockIconSize := regexp.MustCompile(`<(?:Button|SegmentedControlItem|TabsTrigger)\b[\s\S]*?</(?:Button|SegmentedControlItem|TabsTrigger)>`)
	reIconSizeProp := regexp.MustCompile(`<HugeiconsIcon\b[^>]*\bsize=\{`)
	reFooterBlock := regexp.MustCompile(`<(?:DialogFooter|AlertDialogFooter|SheetFooter)\b[\s\S]*?</(?:DialogFooter|AlertDialogFooter|SheetFooter)>`)
	reXsButton := regexp.MustCompile(`<Button\b[^>]*\bsize=["'](?:icon-)?xs["']`)

	srcDir := filepath.Join(root, "frontend", "src")
	if err := filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if (!strings.HasSuffix(path, ".ts") && !strings.HasSuffix(path, ".tsx")) ||
			strings.HasSuffix(path, ".test.ts") || strings.HasSuffix(path, ".test.tsx") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		relSlash := filepath.ToSlash(rel)
		src := string(raw)

		if reTextCaption.MatchString(src) {
			t.Errorf("%s uses text-caption (stripped by cn when combined with color utilities); use text-2xs", relSlash)
		}
		if m := reOffGridIconProp.FindString(src); m != "" {
			t.Errorf("%s uses off-grid HugeiconsIcon size prop (%s); use 4px-grid className size-3/size-4 or let SSoT control govern icon size", relSlash, m)
		}

		if !strings.HasSuffix(path, ".tsx") || strings.HasPrefix(relSlash, "frontend/src/components/ui/") {
			return nil
		}

		for _, tagName := range []string{"SegmentedControl", "SegmentedToggleGroup", "TabsList", "ToggleGroup"} {
			for _, tag := range extractJSXOpeningTags(src, tagName) {
				if m := reNonSmSwitcher.FindString(tag.raw); m != "" {
					t.Errorf("%s:%d <%s> uses %s; mode switchers and tab lists must use canonical size=\"sm\"", relSlash, tag.line, tagName, m)
				}
			}
		}

		for _, tag := range extractJSXOpeningTags(src, "ToolPageHeader") {
			if reXsButton.MatchString(tag.raw) {
				t.Errorf("%s:%d <ToolPageHeader> uses xs/icon-xs Button; peer page header buttons must use size=\"sm\" / size=\"icon-sm\"", relSlash, tag.line)
			}
		}

		for _, loc := range reFooterBlock.FindAllStringIndex(src, -1) {
			blk := src[loc[0]:loc[1]]
			if reXsButton.MatchString(blk) {
				line := strings.Count(src[:loc[0]], "\n") + 1
				t.Errorf("%s:%d footer block uses xs/icon-xs Button; peer footer actions must use size=\"sm\"", relSlash, line)
			}
		}

		for _, loc := range reControlBlockIconSize.FindAllStringIndex(src, -1) {
			blk := src[loc[0]:loc[1]]
			if reIconSizeProp.MatchString(blk) {
				line := strings.Count(src[:loc[0]], "\n") + 1
				t.Errorf("%s:%d passes explicit size={...} on <HugeiconsIcon> inside Button/SegmentedControlItem/TabsTrigger; remove size prop so SSoT primitive governs icon size", relSlash, line)
			}
		}

		return nil
	}); err != nil {
		t.Fatalf("walk frontend/src for control scale consistency guardrails: %v", err)
	}
}

// TestFrontendTableComponentUnityGuardrail enforces that all tabular views use
// the SSoT shadcn/ui Table primitive rather than raw <table> elements, and that
// TableCell wraps fixed-layout cells cleanly without column bleeding while
// preserving auto-layout horizontal scrolling.
func TestFrontendTableComponentUnityGuardrail(t *testing.T) {
	root := repoRoot(t)

	tablePath := filepath.Join(root, "frontend", "src", "components", "ui", "table.tsx")
	tableRaw, err := os.ReadFile(tablePath)
	if err != nil {
		t.Fatalf("read table.tsx: %v", err)
	}
	tableSrc := string(tableRaw)
	for _, req := range []string{
		"whitespace-normal",
		"wrap-anywhere",
		"has-[.break-all,.break-words,.wrap-anywhere]:whitespace-normal",
	} {
		if !strings.Contains(tableSrc, req) {
			t.Errorf("frontend/src/components/ui/table.tsx missing %q anti-bleeding wrapping contract", req)
		}
	}

	reRawTable := regexp.MustCompile(`<table(?:\s|>|/)`)
	srcDir := filepath.Join(root, "frontend", "src")
	if err := filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if !strings.HasSuffix(path, ".tsx") || strings.HasSuffix(path, ".test.tsx") {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		relSlash := filepath.ToSlash(rel)
		if relSlash == "frontend/src/components/ui/table.tsx" {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		src := string(raw)
		for _, loc := range reRawTable.FindAllStringIndex(src, -1) {
			line := strings.Count(src[:loc[0]], "\n") + 1
			t.Errorf("%s:%d uses raw <table> instead of SSoT <Table> from @/components/ui/table", relSlash, line)
		}
		return nil
	}); err != nil {
		t.Fatalf("walk frontend/src for table component unity guardrails: %v", err)
	}
}

// TestFrontendTypographySystemGuardrail enforces the Cuvii-grounded typography
// contract across tokens, font fallback metrics, line-height/descender safety,
// proximity-based settings spacing, and small-text tracking discipline.
func TestFrontendTypographySystemGuardrail(t *testing.T) {
	root := repoRoot(t)

	cssPath := filepath.Join(root, "frontend", "src", "styles.css")
	cssRaw, err := os.ReadFile(cssPath)
	if err != nil {
		t.Fatalf("read styles.css: %v", err)
	}
	cssSrc := string(cssRaw)
	for _, req := range []string{
		"--text-3xs:",
		"--text-2xs:",
		"--text-xs:",
		"--text-1xs:",
		"--text-sm:",
		"--text-md:",
		"--text-base:",
		"--text-1xs--letter-spacing:",
		"--text-md--letter-spacing:",
		"--text-base--letter-spacing:",
		"--tracking-caps:",
		"IBM Plex Sans Fallback",
		"size-adjust:",
		"ascent-override:",
		"descent-override:",
		"--measure-prose: 65ch",
		"--measure-prose: 40ic",
		"text-wrap: balance",
		"text-wrap: pretty",
		"text-autospace: normal",
		"font-variant-numeric: tabular-nums",
	} {
		if !strings.Contains(cssSrc, req) {
			t.Errorf("frontend/src/styles.css missing typography token/rule %q", req)
		}
	}

	reHardcodedFontPx := regexp.MustCompile(`font-size:\s*\d+(?:\.\d+)?px`)
	for idx, line := range strings.Split(cssSrc, "\n") {
		if m := reHardcodedFontPx.FindString(line); m != "" {
			t.Errorf("frontend/src/styles.css:%d uses hardcoded %q; use typography CSS variables", idx+1, m)
		}
	}

	labelPath := filepath.Join(root, "frontend", "src", "components", "ui", "label.tsx")
	labelRaw, err := os.ReadFile(labelPath)
	if err != nil {
		t.Fatalf("read label.tsx: %v", err)
	}
	if strings.Contains(string(labelRaw), "leading-none") {
		t.Errorf("frontend/src/components/ui/label.tsx must not use leading-none (clips/crowds descenders on wrap); use leading-4")
	}

	fieldPath := filepath.Join(root, "frontend", "src", "components", "ui", "field.tsx")
	fieldRaw, err := os.ReadFile(fieldPath)
	if err != nil {
		t.Fatalf("read field.tsx: %v", err)
	}
	if strings.Contains(string(fieldRaw), "text-xs/relaxed leading-normal") {
		t.Errorf("frontend/src/components/ui/field.tsx combines conflicting text-xs/relaxed and leading-normal")
	}

	settingsPath := filepath.Join(root, "frontend", "src", "components", "SettingsView.tsx")
	settingsRaw, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatalf("read SettingsView.tsx: %v", err)
	}
	if strings.Contains(string(settingsRaw), "border = true") {
		t.Errorf("frontend/src/components/SettingsView.tsx SettingRow must default to border = false (use 4px/24px proximity spacing instead of per-row dividers)")
	}

	reClassLiteral := regexp.MustCompile(`['"\x60]([^'"\x60]*tracking-tight(?:er)?[^'"\x60]*)['"\x60]`)
	reSmallText := regexp.MustCompile(`(?:^|\s)text-(?:3xs|2xs|xs)(?:\s|/|$)`)
	srcDir := filepath.Join(root, "frontend", "src")
	if err := filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if (!strings.HasSuffix(path, ".ts") && !strings.HasSuffix(path, ".tsx")) ||
			strings.HasSuffix(path, ".test.ts") || strings.HasSuffix(path, ".test.tsx") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		relSlash := filepath.ToSlash(rel)
		src := string(raw)
		for _, match := range reClassLiteral.FindAllStringSubmatchIndex(src, -1) {
			literal := src[match[2]:match[3]]
			if reSmallText.MatchString(literal) {
				line := strings.Count(src[:match[0]], "\n") + 1
				t.Errorf("%s:%d pairs small font size (<=12px) with negative tracking (%q)", relSlash, line, literal)
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("walk frontend/src for typography guardrails: %v", err)
	}
}

// TestFrontendNativeSelectGuardrail prevents duplicate ::picker-icon arrows,
// top-aligned trigger text, and unstyled square popups when Chromium/Electron
// webviews inject unlayered appearance: base-select rules on <select>.
func TestFrontendNativeSelectGuardrail(t *testing.T) {
	root := repoRoot(t)

	selectPath := filepath.Join(root, "frontend", "src", "components", "ui", "native-select.tsx")
	selectRaw, err := os.ReadFile(selectPath)
	if err != nil {
		t.Fatalf("read native-select.tsx: %v", err)
	}
	selectSrc := string(selectRaw)
	for _, req := range []string{"items-center", "truncate"} {
		if !strings.Contains(selectSrc, req) {
			t.Errorf("frontend/src/components/ui/native-select.tsx missing %q on <select>", req)
		}
	}
	if strings.Contains(selectSrc, "bg-[Canvas]") {
		t.Errorf("frontend/src/components/ui/native-select.tsx must use bg-popover text-popover-foreground instead of bg-[Canvas]")
	}

	cssPath := filepath.Join(root, "frontend", "src", "styles.css")
	cssRaw, err := os.ReadFile(cssPath)
	if err != nil {
		t.Fatalf("read styles.css: %v", err)
	}
	cssSrc := string(cssRaw)
	for _, req := range []string{
		"[data-slot='native-select']::picker-icon",
		"display: none !important",
		"[data-slot='native-select']::picker(select)",
	} {
		if !strings.Contains(cssSrc, req) {
			t.Errorf("frontend/src/styles.css missing %q NativeSelect base-select compatibility rule", req)
		}
	}
}

// TestSidebarNumericOnlyShortcutsGuardrail enforces that sidebar navigation items
// only bind numeric Mod+1..Mod+9 shortcuts and never bind Mod+letter chords
// (such as Mod+J, Mod+R, or Mod+Shift+E) that collide with browser/system shortcuts.
func TestSidebarNumericOnlyShortcutsGuardrail(t *testing.T) {
	root := repoRoot(t)

	reLetterAria := regexp.MustCompile(`aria-keyshortcuts=(?:"[^"]*[A-Za-z]\+[A-Za-z][^"]*"|\{\s*` + "`" + `[^` + "`" + `]*\+[A-Za-z][^` + "`" + `]*` + "`" + `\s*\})`)
	reLetterKbd := regexp.MustCompile(`renderSidebarKbd\(\s*(?:"[^"]*(?:⇧|[A-Za-z])[^"]*"|` + "`" + `\$\{modKeyLabel\}(?:⇧|[A-Za-z])[^` + "`" + `]*` + "`" + `)`)

	for _, rel := range []string{
		"frontend/src/components/SiteWorkspaceWindow.tsx",
		"frontend/src/App.tsx",
	} {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		src := string(raw)

		for _, tag := range extractJSXOpeningTags(src, "SidebarMenuButton") {
			if m := reLetterAria.FindString(tag.raw); m != "" {
				t.Errorf("%s:%d <SidebarMenuButton> binds non-numeric letter shortcut (%s); sidebar navigation only permits Mod+1..Mod+9", rel, tag.line, m)
			}
		}

		for _, loc := range reLetterKbd.FindAllStringIndex(src, -1) {
			line := strings.Count(src[:loc[0]], "\n") + 1
			t.Errorf("%s:%d renders letter sidebar kbd hint (%s); sidebar navigation only permits Mod+1..Mod+9", rel, line, src[loc[0]:loc[1]])
		}
	}
}

// TestFrontendFocusRingNoOutlineTransitionFlashGuardrail prevents focusable controls
// from transitioning outline-color from base outline-ring to transparent on focus.
func TestFrontendFocusRingNoOutlineTransitionFlashGuardrail(t *testing.T) {
	root := repoRoot(t)

	cssPath := filepath.Join(root, "frontend", "src", "styles.css")
	cssRaw, err := os.ReadFile(cssPath)
	if err != nil {
		t.Fatalf("read styles.css: %v", err)
	}
	cssSrc := string(cssRaw)

	reUtilityBlock := regexp.MustCompile(`@utility\s+(focus-ring(?:-destructive|-none)?)\s*\{([^}]*)\}`)
	foundUtilities := make(map[string]string)
	for _, m := range reUtilityBlock.FindAllStringSubmatch(cssSrc, -1) {
		foundUtilities[m[1]] = m[2]
	}
	for _, name := range []string{"focus-ring", "focus-ring-destructive", "focus-ring-none"} {
		body, ok := foundUtilities[name]
		if !ok {
			t.Errorf("frontend/src/styles.css missing @utility %s", name)
			continue
		}
		if !strings.Contains(body, "outline-transparent") {
			t.Errorf("frontend/src/styles.css @utility %s must include base outline-transparent to avoid outline-color transition flashes", name)
		}
		if strings.Contains(body, "focus-visible:outline-solid") || strings.Contains(body, "focus-visible:outline-transparent") {
			t.Errorf("frontend/src/styles.css @utility %s must use focus-visible:outline-hidden instead of unconditional focus-visible:outline-solid/outline-transparent", name)
		}
		if name != "focus-ring-none" && !strings.Contains(body, "focus-visible:outline-hidden") {
			t.Errorf("frontend/src/styles.css @utility %s must preserve forced-colors focus outline via focus-visible:outline-hidden", name)
		}
	}

	reFocusTransparentOutline := regexp.MustCompile(`(?:focus|focus-visible|focus-within)[^\s'"` + "`" + `]*:outline-transparent`)
	srcDir := filepath.Join(root, "frontend", "src")
	if err := filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if !strings.HasSuffix(path, ".tsx") && !strings.HasSuffix(path, ".ts") && !strings.HasSuffix(path, ".css") {
			return nil
		}
		if strings.HasSuffix(path, ".test.ts") || strings.HasSuffix(path, ".test.tsx") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		for idx, line := range strings.Split(string(raw), "\n") {
			if m := reFocusTransparentOutline.FindString(line); m != "" {
				t.Errorf("%s:%d uses %q which transitions outline-color from base outline-ring under transition-colors; use base outline-none outline-transparent with :outline-hidden", filepath.ToSlash(rel), idx+1, m)
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("walk frontend/src for focus outline flash guardrail: %v", err)
	}
}
