package guardrails

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

var (
	reMarkdownLink       = regexp.MustCompile(`!?\[([^\]]*)\]\(([^)\r\n]+)\)`)
	reLineNumberAnchor   = regexp.MustCompile(`^L\d+(?:-L?\d+)?$`)
	reMarkdownHeading    = regexp.MustCompile(`^(#{1,6})\s+(.*)$`)
	reHTMLAnchorTag      = regexp.MustCompile(`<[^>]*>`)
	reQualifiedSymbolTok = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z_][A-Za-z0-9_]*)*(?:\(\))?$`)
)

type markdownLinkRef struct {
	label  string
	target string
	line   int
}

func collectTrackedMarkdownFiles(t *testing.T, root string) []string {
	t.Helper()

	var files []string
	for _, name := range []string{"README.md", "AGENTS.md"} {
		candidate := filepath.Join(root, name)
		if _, err := os.Stat(candidate); err == nil {
			files = append(files, candidate)
		} else if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("stat %s: %v", candidate, err)
		}
	}

	docsRoot := filepath.Join(root, "docs")
	err := filepath.WalkDir(docsRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) && path == docsRoot {
				return nil
			}
			return err
		}
		if d.IsDir() || !strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
			return nil
		}
		files = append(files, path)
		return nil
	})
	if err != nil {
		t.Fatalf("walk docs: %v", err)
	}

	slices.Sort(files)
	return files
}

func extractMarkdownLinkRefs(content string) []markdownLinkRef {
	var refs []markdownLinkRef
	inFence := false
	fenceChar := byte(0)

	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	for idx, rawLine := range lines {
		trimmed := strings.TrimSpace(rawLine)
		if len(trimmed) >= 3 && (strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~")) {
			ch := trimmed[0]
			if !inFence {
				inFence = true
				fenceChar = ch
			} else if ch == fenceChar {
				inFence = false
				fenceChar = 0
			}
			continue
		}
		if inFence {
			continue
		}

		for _, m := range reMarkdownLink.FindAllStringSubmatchIndex(rawLine, -1) {
			if isInsideInlineCode(rawLine, m[0]) {
				continue
			}
			target := normalizeLinkTarget(rawLine[m[4]:m[5]])
			if target == "" {
				continue
			}
			refs = append(refs, markdownLinkRef{
				label:  strings.TrimSpace(rawLine[m[2]:m[3]]),
				target: target,
				line:   idx + 1,
			})
		}
	}
	return refs
}

func isInsideInlineCode(line string, pos int) bool {
	backticks := 0
	for i := 0; i < pos && i < len(line); i++ {
		if line[i] == '`' {
			backticks++
		}
	}
	return backticks%2 == 1
}

func extractMarkdownLinks(content string) []string {
	refs := extractMarkdownLinkRefs(content)
	targets := make([]string, 0, len(refs))
	for _, ref := range refs {
		targets = append(targets, ref.target)
	}
	return targets
}

func isPrunableReferenceLinkFromPlan(relDocSlash, resolvedRelSlash string) bool {
	if !strings.HasPrefix(relDocSlash, "docs/plans/") {
		return false
	}
	return resolvedRelSlash == "docs/code-standards.md" || strings.HasPrefix(resolvedRelSlash, "docs/subsystems/")
}

func githubHeadingSlug(heading string) string {
	text := reHTMLAnchorTag.ReplaceAllString(heading, "")
	text = strings.ReplaceAll(text, "`", "")
	text = strings.TrimSpace(text)
	var b strings.Builder
	for _, r := range text {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(unicode.ToLower(r))
		case r == '-' || r == '_':
			b.WriteRune(r)
		case unicode.IsSpace(r):
			b.WriteByte('-')
		}
	}
	return b.String()
}

func collectHeadingSlugs(content string) map[string]bool {
	slugs := make(map[string]bool)
	counts := make(map[string]int)
	inFence := false
	fenceChar := byte(0)

	for rawLine := range strings.SplitSeq(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(rawLine)
		if len(trimmed) >= 3 && (strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~")) {
			ch := trimmed[0]
			if !inFence {
				inFence = true
				fenceChar = ch
			} else if ch == fenceChar {
				inFence = false
				fenceChar = 0
			}
			continue
		}
		if inFence {
			continue
		}
		m := reMarkdownHeading.FindStringSubmatch(rawLine)
		if m == nil {
			continue
		}
		base := githubHeadingSlug(m[2])
		if base == "" {
			continue
		}
		n := counts[base]
		counts[base] = n + 1
		if n == 0 {
			slugs[base] = true
		} else {
			slugs[base+"-"+strconv.Itoa(n)] = true
		}
	}
	return slugs
}

func isSourceSymbolMissing(label, targetPath, targetContent string) (string, bool) {
	if !strings.HasPrefix(label, "`") || !strings.HasSuffix(label, "`") || len(label) < 3 {
		return "", false
	}
	sym := strings.TrimSpace(label[1 : len(label)-1])
	if sym == "" || strings.HasSuffix(strings.ToLower(targetPath), ".md") {
		return "", false
	}
	base := filepath.Base(targetPath)
	if sym == base || strings.HasSuffix(filepath.ToSlash(targetPath), strings.TrimPrefix(sym, "./")) || strings.Contains(sym, "/") {
		return "", false
	}
	if !reQualifiedSymbolTok.MatchString(sym) {
		return "", false
	}
	trimmed := strings.TrimSuffix(sym, "()")
	for part := range strings.SplitSeq(trimmed, ".") {
		if part == "" {
			continue
		}
		if !strings.Contains(targetContent, part) {
			return sym, true
		}
	}
	return "", false
}

func validateDocLinkAnchorAndSymbol(relDocSlash, docContent string, ref markdownLinkRef, root string) []string {
	if isExternalOrAnchorLink(ref.target) && !strings.HasPrefix(ref.target, "#") {
		return nil
	}
	var violations []string
	pathPart := ref.target
	anchor := ""
	if idx := strings.IndexByte(pathPart, '#'); idx >= 0 {
		anchor = pathPart[idx+1:]
		pathPart = pathPart[:idx]
	}
	if idx := strings.IndexByte(pathPart, '?'); idx >= 0 {
		pathPart = pathPart[:idx]
	}
	if strings.HasPrefix(pathPart, "/") {
		return []string{fmt.Sprintf("%s:%d uses root-absolute link %q; use a repository-relative path", relDocSlash, ref.line, ref.target)}
	}
	cleanRoot := filepath.Clean(root)
	docDir := filepath.Join(cleanRoot, filepath.Dir(filepath.FromSlash(relDocSlash)))
	resolved := filepath.Join(cleanRoot, filepath.FromSlash(relDocSlash))
	if pathPart != "" {
		resolved = filepath.Clean(filepath.Join(docDir, filepath.FromSlash(pathPart)))
		if resolved != cleanRoot && !strings.HasPrefix(resolved, cleanRoot+string(filepath.Separator)) {
			return []string{fmt.Sprintf("%s:%d links outside repository root: %q", relDocSlash, ref.line, ref.target)}
		}
	}
	resolvedRel, _ := filepath.Rel(cleanRoot, resolved)
	resolvedRelSlash := filepath.ToSlash(resolvedRel)

	if anchor != "" && reLineNumberAnchor.MatchString(anchor) && !strings.HasSuffix(strings.ToLower(resolved), ".md") {
		violations = append(violations, fmt.Sprintf("%s:%d uses hardcoded line anchor %q in %q", relDocSlash, ref.line, "#"+anchor, ref.target))
	}

	info, err := os.Stat(resolved)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && isPrunableReferenceLinkFromPlan(relDocSlash, resolvedRelSlash) {
			return violations
		}
		violations = append(violations, fmt.Sprintf("%s:%d has broken relative link %q: %v", relDocSlash, ref.line, ref.target, err))
		return violations
	}
	if info.IsDir() {
		return violations
	}

	targetContent := docContent
	if pathPart != "" {
		raw, readErr := os.ReadFile(resolved)
		if readErr != nil {
			violations = append(violations, fmt.Sprintf("%s:%d failed reading target %q: %v", relDocSlash, ref.line, ref.target, readErr))
			return violations
		}
		targetContent = string(raw)
	}

	if anchor != "" && strings.HasSuffix(strings.ToLower(resolved), ".md") {
		slugs := collectHeadingSlugs(targetContent)
		if !slugs[strings.ToLower(anchor)] {
			violations = append(violations, fmt.Sprintf("%s:%d has missing markdown anchor #%s in %q", relDocSlash, ref.line, anchor, resolvedRelSlash))
		}
	}

	if missingSym, missing := isSourceSymbolMissing(ref.label, resolved, targetContent); missing {
		violations = append(violations, fmt.Sprintf("%s:%d references missing symbol %q in %q", relDocSlash, ref.line, missingSym, resolvedRelSlash))
	}
	return violations
}

func normalizeLinkTarget(raw string) string {
	target := strings.TrimSpace(raw)
	if target == "" {
		return ""
	}
	if strings.HasPrefix(target, "<") {
		if end := strings.IndexByte(target, '>'); end > 1 {
			target = strings.TrimSpace(target[1:end])
		}
	}
	if idx := strings.IndexAny(target, " \t"); idx >= 0 {
		target = target[:idx]
	}
	return strings.TrimSpace(target)
}

func isExternalOrAnchorLink(target string) bool {
	if target == "" || strings.HasPrefix(target, "#") {
		return true
	}
	lower := strings.ToLower(target)
	for _, prefix := range []string{"http://", "https://", "mailto:", "file://", "tel:"} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

func TestDocsRelativeLinksResolve(t *testing.T) {
	root := repoRoot(t)
	files := collectTrackedMarkdownFiles(t, root)

	for _, docPath := range files {
		raw, err := os.ReadFile(docPath)
		if err != nil {
			t.Fatalf("read %s: %v", docPath, err)
		}
		relDoc, _ := filepath.Rel(root, docPath)
		relDocSlash := filepath.ToSlash(relDoc)
		content := string(raw)

		for _, ref := range extractMarkdownLinkRefs(content) {
			if strings.HasPrefix(ref.target, "#") {
				continue
			}
			for _, v := range validateDocLinkAnchorAndSymbol(relDocSlash, content, ref, root) {
				if strings.Contains(v, "broken relative link") ||
					strings.Contains(v, "root-absolute link") ||
					strings.Contains(v, "outside repository root") {
					t.Error(v)
				}
			}
		}
	}
}

func TestDocsAnchorsAndSourceSymbolsResolve(t *testing.T) {
	root := repoRoot(t)
	files := collectTrackedMarkdownFiles(t, root)

	for _, docPath := range files {
		raw, err := os.ReadFile(docPath)
		if err != nil {
			t.Fatalf("read %s: %v", docPath, err)
		}
		relDoc, _ := filepath.Rel(root, docPath)
		relDocSlash := filepath.ToSlash(relDoc)
		content := string(raw)

		for _, ref := range extractMarkdownLinkRefs(content) {
			for _, v := range validateDocLinkAnchorAndSymbol(relDocSlash, content, ref, root) {
				if strings.Contains(v, "hardcoded line anchor") ||
					strings.Contains(v, "missing markdown anchor") ||
					strings.Contains(v, "missing symbol") {
					t.Error(v)
				}
			}
		}
	}
}

func TestSubsystemsIndexCompleteness(t *testing.T) {
	root := repoRoot(t)
	subsystemsDir := filepath.Join(root, "docs", "subsystems")
	indexPath := filepath.Join(subsystemsDir, "README.md")

	entries, err := os.ReadDir(subsystemsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return
		}
		t.Fatalf("read dir %s: %v", subsystemsDir, err)
	}

	indexRaw, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatalf("read %s: %v", indexPath, err)
	}

	indexed := make(map[string]bool)
	for _, target := range extractMarkdownLinks(string(indexRaw)) {
		if isExternalOrAnchorLink(target) {
			continue
		}
		pathPart := target
		if idx := strings.IndexAny(pathPart, "#?"); idx >= 0 {
			pathPart = pathPart[:idx]
		}
		if strings.Contains(pathPart, "/") || !strings.HasSuffix(strings.ToLower(pathPart), ".md") {
			continue
		}
		indexed[pathPart] = true
	}

	actual := make(map[string]bool)
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(name), ".md") || name == "README.md" {
			continue
		}
		actual[name] = true
		if !indexed[name] {
			t.Errorf("docs/subsystems/%s is not listed in docs/subsystems/README.md", name)
		}

		body, err := os.ReadFile(filepath.Join(subsystemsDir, name))
		if err != nil {
			t.Fatalf("read docs/subsystems/%s: %v", name, err)
		}
		text := string(body)
		hasH1 := false
		hasH2 := false
		for line := range strings.SplitSeq(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
			if strings.HasPrefix(line, "# ") {
				hasH1 = true
			}
			if strings.HasPrefix(line, "## ") {
				hasH2 = true
			}
		}
		if !hasH1 {
			t.Errorf("docs/subsystems/%s missing H1 title heading", name)
		}
		if !hasH2 {
			t.Errorf("docs/subsystems/%s must contain at least one H2 section heading", name)
		}
	}

	if len(actual) == 0 {
		t.Fatalf("docs/subsystems contains no subsystem reference documents")
	}

	for name := range indexed {
		if name == "README.md" {
			continue
		}
		if !actual[name] {
			t.Errorf("docs/subsystems/README.md links missing subsystem document %q", name)
		}
	}
}

func TestPlanDocsDeclareUnimplementedStatus(t *testing.T) {
	root := repoRoot(t)
	plansDir := filepath.Join(root, "docs", "plans")

	entries, err := os.ReadDir(plansDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return
		}
		t.Fatalf("read dir %s: %v", plansDir, err)
	}

	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(name), ".md") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(plansDir, name))
		if err != nil {
			t.Fatalf("read docs/plans/%s: %v", name, err)
		}
		lines := strings.Split(string(raw), "\n")
		if len(lines) > 15 {
			lines = lines[:15]
		}
		header := strings.Join(lines, "\n")
		if !strings.Contains(header, "尚未实现") && !strings.Contains(header, "设计方案") {
			t.Errorf("docs/plans/%s must declare unimplemented plan status within its first 15 lines", name)
		}
	}
}

func TestArchiveDocsDeclareNonAuthoritative(t *testing.T) {
	root := repoRoot(t)
	archiveDir := filepath.Join(root, "docs", "archive")

	entries, err := os.ReadDir(archiveDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return
		}
		t.Fatalf("read dir %s: %v", archiveDir, err)
	}

	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(name), ".md") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(archiveDir, name))
		if err != nil {
			t.Fatalf("read docs/archive/%s: %v", name, err)
		}
		lines := strings.Split(string(raw), "\n")
		if len(lines) > 15 {
			lines = lines[:15]
		}
		header := strings.Join(lines, "\n")
		if !strings.Contains(header, "归档声明：") || !strings.Contains(header, "事实源") {
			t.Errorf("docs/archive/%s must declare non-authoritative archive status within its first 15 lines", name)
		}
	}
}
