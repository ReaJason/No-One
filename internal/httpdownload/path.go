package httpdownload

import (
	"strings"
	"unicode"
)

func ValidateDestPath(raw string) error {
	isWindows := IsWindowsAbsolutePath(raw)
	return ValidateDestPathForOS(raw, isWindows)
}

func ValidateDestPathForOS(raw string, isWindows bool) error {
	if raw == "" {
		return NewError(CodeInvalidPath, "dest_path is required")
	}
	if len(raw) > MaxPathBytes {
		return NewError(CodeInvalidPath, "dest_path exceeds 4096 bytes")
	}
	if containsPathControl(raw) {
		return NewError(CodeInvalidPath, "dest_path contains control characters")
	}
	if !isAbsolutePathForOS(raw, isWindows) {
		return NewError(CodeInvalidPath, "dest_path must be absolute")
	}
	if strings.HasSuffix(raw, "/") || (isWindows && strings.HasSuffix(raw, "\\")) {
		return NewError(CodeInvalidPath, "dest_path must name a file")
	}
	if isWindows {
		return validateWindowsDestPath(raw)
	}
	return validatePOSIXDestPath(raw)
}

func validatePOSIXDestPath(raw string) error {
	for segment := range strings.SplitSeq(raw, "/") {
		if segment == "" {
			continue
		}
		if segment == "." || segment == ".." {
			return NewError(CodeInvalidPath, "dest_path must not contain dot traversal segments")
		}
	}
	base := posixBase(raw)
	if base == "." || base == ".." || base == "/" || base == "" {
		return NewError(CodeInvalidPath, "dest_path must name a file")
	}
	return nil
}

func validateWindowsSegment(segment string) error {
	if segment == "." || segment == ".." {
		return NewError(CodeInvalidPath, "dest_path must not contain dot traversal segments")
	}
	if strings.ContainsAny(segment, `<>:"|?*`) || strings.HasSuffix(segment, ".") || strings.HasSuffix(segment, " ") {
		return NewError(CodeInvalidPath, "dest_path contains characters or suffixes that are invalid on Windows")
	}
	if isWindowsReservedName(segment) {
		return NewError(CodeInvalidPath, "dest_path uses a reserved Windows filename")
	}
	return nil
}

func validateWindowsDestPath(raw string) error {
	normalized := strings.ReplaceAll(raw, "/", "\\")
	var remainder string
	switch {
	case isWindowsDrivePath(normalized):
		remainder = strings.TrimLeft(normalized[3:], "\\")
	case strings.HasPrefix(normalized, `\\`):
		parts := strings.SplitN(normalized[2:], "\\", 3)
		if len(parts) < 3 || parts[0] == "" || parts[1] == "" {
			return NewError(CodeInvalidPath, "dest_path must name a file")
		}
		if err := validateWindowsSegment(parts[0]); err != nil {
			return err
		}
		if err := validateWindowsSegment(parts[1]); err != nil {
			return err
		}
		remainder = strings.TrimLeft(parts[2], "\\")
	default:
		return NewError(CodeInvalidPath, "dest_path must be absolute")
	}
	if remainder == "" {
		return NewError(CodeInvalidPath, "dest_path must name a file")
	}
	for segment := range strings.SplitSeq(remainder, "\\") {
		if segment == "" {
			continue
		}
		if err := validateWindowsSegment(segment); err != nil {
			return err
		}
	}
	base := windowsBase(remainder)
	if base == "." || base == ".." || base == `\` || base == "" {
		return NewError(CodeInvalidPath, "dest_path must name a file")
	}
	return nil
}

func posixBase(raw string) string {
	trimmed := strings.TrimRight(raw, "/")
	if trimmed == "" {
		return "/"
	}
	_, base, ok := strings.CutLast(trimmed, "/")
	if !ok {
		return trimmed
	}
	return base
}

func windowsBase(raw string) string {
	trimmed := strings.TrimRight(raw, `\/`)
	if trimmed == "" {
		return `\`
	}
	idx := strings.LastIndexAny(trimmed, `\/`)
	if idx < 0 {
		return trimmed
	}
	return trimmed[idx+1:]
}

func isWindowsReservedName(segment string) bool {
	stem := segment
	if dot := strings.IndexByte(stem, '.'); dot >= 0 {
		stem = stem[:dot]
	}
	stem = strings.ToUpper(strings.TrimSpace(stem))
	switch stem {
	case "CON", "PRN", "AUX", "NUL":
		return true
	}
	if len(stem) == 4 && (strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT")) {
		return stem[3] >= '1' && stem[3] <= '9'
	}
	return false
}

func containsPathControl(value string) bool {
	for _, ch := range value {
		if unicode.IsControl(ch) {
			return true
		}
	}
	return false
}

func isWindowsDrivePath(raw string) bool {
	return len(raw) >= 3 &&
		((raw[0] >= 'a' && raw[0] <= 'z') || (raw[0] >= 'A' && raw[0] <= 'Z')) &&
		raw[1] == ':' && (raw[2] == '\\' || raw[2] == '/')
}

func isAbsolutePathForOS(raw string, isWindows bool) bool {
	if isWindows {
		return IsWindowsAbsolutePath(raw)
	}
	return strings.HasPrefix(raw, "/")
}

func IsWindowsAbsolutePath(raw string) bool {
	return isUNCWindowsPath(raw) || isWindowsDrivePath(raw)
}

func isUNCWindowsPath(raw string) bool {
	if !strings.HasPrefix(raw, `\\`) && !strings.HasPrefix(raw, `//`) {
		return false
	}
	rest := strings.TrimPrefix(strings.TrimPrefix(raw, `\\`), `//`)
	rest = strings.ReplaceAll(rest, `\`, "/")
	parts := strings.SplitN(rest, "/", 3)
	return len(parts) >= 2 && parts[0] != "" && parts[1] != ""
}

func PathWithinAnyRoot(candidate string, roots []string, isWindows bool) bool {
	normalizedCandidate, ok := normalizeComparablePath(candidate, isWindows)
	if !ok {
		return false
	}
	for _, root := range roots {
		normalizedRoot, ok := normalizeComparablePath(root, isWindows)
		if !ok {
			continue
		}
		if normalizedCandidate == normalizedRoot {
			return true
		}
		prefix := normalizedRoot
		if !strings.HasSuffix(prefix, "/") {
			prefix += "/"
		}
		if strings.HasPrefix(normalizedCandidate, prefix) {
			return true
		}
	}
	return false
}

func normalizeComparablePath(raw string, isWindows bool) (string, bool) {
	if raw == "" || containsPathControl(raw) {
		return "", false
	}
	if isWindows {
		value := strings.ReplaceAll(raw, "\\", "/")
		switch {
		case strings.HasPrefix(value, "//"):
			segs, ok := cleanPathSegments(value[2:])
			if !ok || len(segs) < 2 {
				return "", false
			}
			return "//" + strings.ToLower(strings.Join(segs, "/")), true
		case isWindowsDrivePath(value) || (len(value) == 2 && ((value[0] >= 'a' && value[0] <= 'z') || (value[0] >= 'A' && value[0] <= 'Z')) && value[1] == ':'):
			drive := strings.ToLower(value[:2])
			rest := ""
			if len(value) > 2 {
				rest = value[3:]
			}
			segs, ok := cleanPathSegments(rest)
			if !ok {
				return "", false
			}
			if len(segs) == 0 {
				return drive + "/", true
			}
			return drive + "/" + strings.ToLower(strings.Join(segs, "/")), true
		default:
			return "", false
		}
	}
	if !strings.HasPrefix(raw, "/") {
		return "", false
	}
	segs, ok := cleanPathSegments(raw[1:])
	if !ok {
		return "", false
	}
	if len(segs) == 0 {
		return "/", true
	}
	return "/" + strings.Join(segs, "/"), true
}

func cleanPathSegments(rest string) ([]string, bool) {
	var segs []string
	for segment := range strings.SplitSeq(rest, "/") {
		if segment == "" {
			continue
		}
		if segment == "." || segment == ".." {
			return nil, false
		}
		segs = append(segs, segment)
	}
	return segs, true
}

func PartFileName(taskID string) string {
	return ".httpdl-" + taskID + ".part"
}

func PartPath(destPath, taskID string) string {
	if IsWindowsAbsolutePath(destPath) {
		idx := strings.LastIndexAny(destPath, `/\`)
		if idx < 0 {
			return PartFileName(taskID)
		}
		return destPath[:idx+1] + PartFileName(taskID)
	}
	idx := strings.LastIndex(destPath, "/")
	if idx < 0 {
		return PartFileName(taskID)
	}
	return destPath[:idx+1] + PartFileName(taskID)
}

func PathOSIsWindows(pathOS string) bool {
	value := strings.ToLower(strings.TrimSpace(pathOS))
	return value == "windows" || strings.HasPrefix(value, "windows ") ||
		value == "win32" || strings.HasPrefix(value, "microsoft windows")
}
