package guardrails

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

var (
	reMarkdownLink = regexp.MustCompile(`!?\[[^\]]*\]\(([^)\r\n]+)\)`)
	reInlineCode   = regexp.MustCompile("`[^`]*`")
)

func collectTrackedMarkdownFiles(t *testing.T, root string) []string {
	t.Helper()

	files := []string{
		filepath.Join(root, "README.md"),
		filepath.Join(root, "AGENTS.md"),
	}

	docsRoot := filepath.Join(root, "docs")
	err := filepath.WalkDir(docsRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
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

	sort.Strings(files)
	return files
}

func extractMarkdownLinks(content string) []string {
	var targets []string
	inFence := false
	fenceChar := byte(0)

	for _, rawLine := range strings.Split(content, "\n") {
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

		cleaned := reInlineCode.ReplaceAllString(rawLine, "")
		for _, m := range reMarkdownLink.FindAllStringSubmatch(cleaned, -1) {
			target := normalizeLinkTarget(m[1])
			if target != "" {
				targets = append(targets, target)
			}
		}
	}
	return targets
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
	cleanRoot := filepath.Clean(root)
	files := collectTrackedMarkdownFiles(t, root)

	for _, docPath := range files {
		raw, err := os.ReadFile(docPath)
		if err != nil {
			t.Fatalf("read %s: %v", docPath, err)
		}
		relDoc, _ := filepath.Rel(root, docPath)
		docDir := filepath.Dir(docPath)

		for _, target := range extractMarkdownLinks(string(raw)) {
			if isExternalOrAnchorLink(target) {
				continue
			}
			pathPart := target
			if idx := strings.IndexAny(pathPart, "#?"); idx >= 0 {
				pathPart = pathPart[:idx]
			}
			if pathPart == "" {
				continue
			}
			if strings.HasPrefix(pathPart, "/") {
				t.Errorf("%s uses root-absolute link %q; use a repository-relative path", filepath.ToSlash(relDoc), target)
				continue
			}

			resolved := filepath.Clean(filepath.Join(docDir, filepath.FromSlash(pathPart)))
			if resolved != cleanRoot && !strings.HasPrefix(resolved, cleanRoot+string(filepath.Separator)) {
				t.Errorf("%s links outside repository root: %q", filepath.ToSlash(relDoc), target)
				continue
			}
			if _, err := os.Stat(resolved); err != nil {
				t.Errorf("%s has broken relative link %q: %v", filepath.ToSlash(relDoc), target, err)
			}
		}
	}
}

func TestSubsystemsIndexCompleteness(t *testing.T) {
	root := repoRoot(t)
	subsystemsDir := filepath.Join(root, "docs", "subsystems")
	indexPath := filepath.Join(subsystemsDir, "README.md")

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

	entries, err := os.ReadDir(subsystemsDir)
	if err != nil {
		t.Fatalf("read dir %s: %v", subsystemsDir, err)
	}

	requiredHeadings := []string{
		"## 职责与事实源",
		"## 主运行路径与状态流转",
		"## 约束与失败行为",
		"## 验证命令",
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
		for _, heading := range requiredHeadings {
			if !strings.Contains(text, heading) {
				t.Errorf("docs/subsystems/%s missing required section heading %q", name, heading)
			}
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
