package app

import (
	"fmt"
	"path"
	"strings"
)

// archivePlanWarnings performs cheap control-plane preflight checks before any
// target RPC. It catches the classic self-inclusion loop (output inside a
// selected directory), duplicate/overlapping source trees, and output==source
// mistakes. It is deliberately best-effort: the target-side archive.pack
// plugin still canonicalizes paths, skips symlinks, and excludes its output and
// temporary file while walking directories for the authoritative guard.
func archivePlanWarnings(paths []string, output string) ([]string, error) {
	sources := make([]string, 0, len(paths))
	seen := map[string]bool{}
	warnings := make([]string, 0)
	for _, raw := range paths {
		key := normalizeArchivePlanPath(raw)
		if key == "" {
			continue
		}
		if seen[key] {
			warnings = append(warnings, fmt.Sprintf("duplicate source path removed conceptually: %s", strings.TrimSpace(raw)))
			continue
		}
		seen[key] = true
		sources = append(sources, key)
	}
	outKey := normalizeArchivePlanPath(output)
	if outKey != "" {
		for _, src := range sources {
			if src == outKey {
				return nil, fmt.Errorf("%w: archive output path must not equal a source path", ErrInvalidInput)
			}
			if archivePathIsAncestor(src, outKey) {
				warnings = append(warnings, fmt.Sprintf("archive output is inside source directory %s; the output and temporary archive are excluded automatically to avoid a self-inclusion loop", src))
			}
		}
	}
	for i := 0; i < len(sources); i++ {
		for j := i + 1; j < len(sources); j++ {
			if archivePathIsAncestor(sources[i], sources[j]) || archivePathIsAncestor(sources[j], sources[i]) {
				warnings = append(warnings, fmt.Sprintf("overlapping source paths %s and %s may enumerate the same files more than once; duplicate names are skipped", sources[i], sources[j]))
			}
		}
	}
	return warnings, nil
}

func normalizeArchivePlanPath(raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		return ""
	}
	if len(p) >= 2 && ((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z')) && p[1] == ':' {
		drive := strings.ToLower(p[:2])
		rest := strings.ReplaceAll(p[2:], `\`, "/")
		cleaned := path.Clean("/" + rest)
		return drive + strings.ToLower(cleaned)
	}
	if strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//") {
		unified := strings.ReplaceAll(p, `\`, "/")
		trimmed := strings.TrimLeft(unified, "/")
		parts := strings.Split(trimmed, "/")
		if len(parts) >= 2 && parts[0] != "" && parts[1] != "" {
			root := "//" + strings.ToLower(parts[0]) + "/" + strings.ToLower(parts[1])
			rest := ""
			if len(parts) > 2 {
				rest = strings.Join(parts[2:], "/")
			}
			cleaned := path.Clean("/" + rest)
			if cleaned == "/" {
				return root
			}
			return root + strings.ToLower(cleaned)
		}
	}
	p = strings.ReplaceAll(p, `\`, "/")
	p = path.Clean(p)
	if p == "." {
		return ""
	}
	return p
}

func archivePathIsAncestor(parent, child string) bool {
	if parent == "" || child == "" || parent == child {
		return false
	}
	if strings.HasSuffix(parent, "/") {
		return strings.HasPrefix(child, parent)
	}
	return strings.HasPrefix(child, parent+"/")
}
