package httpdownload

import (
	"strings"
	"unicode"
)

func ValidateDestPath(raw string) error {
	isWindows := isWindowsAbsolutePath(raw)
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

func validateWindowsDestPath(raw string) error {
	normalized := strings.ReplaceAll(raw, "/", "\\")
	for segment := range strings.SplitSeq(normalized, "\\") {
		if segment == "" {
			continue
		}
		if segment == "." || segment == ".." {
			return NewError(CodeInvalidPath, "dest_path must not contain dot traversal segments")
		}
		if strings.ContainsAny(segment, `<>:"|?*`) || strings.HasSuffix(segment, ".") || strings.HasSuffix(segment, " ") {
			return NewError(CodeInvalidPath, "dest_path contains characters or suffixes that are invalid on Windows")
		}
		if isWindowsReservedName(segment) {
			return NewError(CodeInvalidPath, "dest_path uses a reserved Windows filename")
		}
	}
	base := windowsBase(normalized)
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

func isAbsolutePathForOS(raw string, isWindows bool) bool {
	if isWindows {
		if isUNCWindowsPath(raw) {
			return true
		}
		return len(raw) >= 3 &&
			((raw[0] >= 'a' && raw[0] <= 'z') || (raw[0] >= 'A' && raw[0] <= 'Z')) &&
			raw[1] == ':' && (raw[2] == '\\' || raw[2] == '/')
	}
	return strings.HasPrefix(raw, "/")
}

func isWindowsAbsolutePath(raw string) bool {
	if isUNCWindowsPath(raw) {
		return true
	}
	return len(raw) >= 3 &&
		((raw[0] >= 'a' && raw[0] <= 'z') || (raw[0] >= 'A' && raw[0] <= 'Z')) &&
		raw[1] == ':' && (raw[2] == '\\' || raw[2] == '/')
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
	value := strings.ReplaceAll(raw, "\\", "/")
	value = strings.TrimRight(value, "/")
	if isWindows {
		value = strings.ToLower(value)
		if len(value) == 2 && value[1] == ':' {
			value += "/"
		}
	}
	if value == "" {
		return "", false
	}
	return value, true
}

func PartFileName(taskID string) string {
	return ".httpdl-" + taskID + ".part"
}

func PartPath(destPath, taskID string) string {
	if isWindowsAbsolutePath(destPath) {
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
