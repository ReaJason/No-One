package httpdownload

import (
	"strings"

	"noone/internal/pathguard"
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
	if err := pathguard.ValidateDestFilePath(raw, isWindows); err != nil {
		return NewError(CodeInvalidPath, err.Error())
	}
	return nil
}

func IsWindowsAbsolutePath(raw string) bool {
	return pathguard.IsWindowsAbsolutePath(raw)
}

func PathWithinAnyRoot(candidate string, roots []string, isWindows bool) bool {
	return pathguard.WithinAnyRootForOS(candidate, roots, isWindows)
}

func normalizeComparablePath(raw string, isWindows bool) (string, bool) {
	return pathguard.CanonicalizeRootForOS(raw, isWindows)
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
