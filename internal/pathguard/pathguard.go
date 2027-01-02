package pathguard

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode"
)

var ErrViolation = errors.New("pathguard violation")

type ViolationError struct {
	Kind    string
	Message string
}

func (e *ViolationError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

func (e *ViolationError) Unwrap() error {
	return ErrViolation
}

func newViolation(kind, msg string) error {
	return &ViolationError{Kind: kind, Message: msg}
}

type PathKind uint8

const (
	KindInvalid PathKind = iota
	KindPOSIX
	KindWinDrive
	KindWinUNC
)

type CanonicalPath struct {
	Kind       PathKind
	Prefix     string
	Segments   []string
	MixedSegs  []string
	HasBacksep bool
}

func (c CanonicalPath) String() string {
	switch c.Kind {
	case KindPOSIX:
		if len(c.Segments) == 0 {
			return "/"
		}
		return "/" + strings.Join(c.Segments, "/")
	case KindWinDrive:
		if len(c.Segments) == 0 {
			return c.Prefix + "/"
		}
		return c.Prefix + "/" + strings.Join(c.Segments, "/")
	case KindWinUNC:
		if len(c.Segments) == 0 {
			return c.Prefix
		}
		return c.Prefix + "/" + strings.Join(c.Segments, "/")
	default:
		return ""
	}
}

// HasControlChar reports whether s contains NUL, ASCII C0 controls (< 0x20), DEL (0x7f),
// or Unicode C1 control runes. Invalid UTF-8 bytes >= 0x80 are not treated as controls.
func HasControlChar(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	for _, r := range s {
		if r >= 0x80 && unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func HasWindowsDrivePrefix(s string) bool {
	return len(s) >= 2 && isASCIIAlpha(s[0]) && s[1] == ':'
}

func IsWindowsDriveRooted(s string) bool {
	return len(s) >= 3 && HasWindowsDrivePrefix(s) && (s[2] == '\\' || s[2] == '/')
}

func IsWindowsDriveRelative(s string) bool {
	return HasWindowsDrivePrefix(s) && !IsWindowsDriveRooted(s)
}

func isSlash(b byte) bool {
	return b == '/' || b == '\\'
}

func isRejectedDevicePrefix(s string) bool {
	if len(s) >= 3 && isSlash(s[0]) && isSlash(s[1]) && s[2] == '.' {
		return len(s) == 3 || isSlash(s[3])
	}
	if len(s) >= 3 && isSlash(s[0]) && s[1] == '?' && s[2] == '?' {
		return len(s) == 3 || isSlash(s[3])
	}
	return false
}

func hasExtendedQuestionPrefix(s string) bool {
	if len(s) >= 3 && isSlash(s[0]) && isSlash(s[1]) && s[2] == '?' {
		return len(s) == 3 || isSlash(s[3])
	}
	return false
}

func stripExtendedWinPrefix(s string) (stripped string, kind PathKind, wasExtended, ok bool) {
	if !hasExtendedQuestionPrefix(s) {
		return s, KindInvalid, false, true
	}
	if len(s) < 4 || !isSlash(s[3]) {
		return "", KindInvalid, true, false
	}
	rest := s[4:]
	if len(rest) >= 4 && strings.EqualFold(rest[:3], "UNC") && isSlash(rest[3]) {
		return `\\` + rest[4:], KindWinUNC, true, true
	}
	if IsWindowsDriveRooted(rest) {
		return rest, KindWinDrive, true, true
	}
	return "", KindInvalid, true, false
}

// IsWindowsReservedName reports whether segment uses a Win32 DOS device stem
// (CON, PRN, AUX, NUL, COM1..9, LPT1..9, including superscript 1/2/3), with or without extensions.
func IsWindowsReservedName(segment string) bool {
	stem := segment
	if dot := strings.IndexByte(stem, '.'); dot >= 0 {
		stem = stem[:dot]
	}
	stem = strings.ToUpper(strings.TrimRight(stem, " ."))
	switch stem {
	case "CON", "PRN", "AUX", "NUL":
		return true
	}
	for _, prefix := range []string{"COM", "LPT"} {
		if after, ok := strings.CutPrefix(stem, prefix); ok {
			if len(after) == 1 && after[0] >= '1' && after[0] <= '9' {
				return true
			}
			if after == "\u00b9" || after == "\u00b2" || after == "\u00b3" {
				return true
			}
		}
	}
	return false
}

func validateWindowsSegment(segment string) error {
	if strings.ContainsAny(segment, `<>:"|?*`) {
		return newViolation("invalid_windows_segment", "path contains characters or alternate data streams invalid on Windows")
	}
	if strings.HasSuffix(segment, ".") || strings.HasSuffix(segment, " ") {
		return newViolation("invalid_windows_segment", "path contains trailing dot or space invalid on Windows")
	}
	if IsWindowsReservedName(segment) {
		return newViolation("reserved_windows_name", "path uses a reserved Windows device filename")
	}
	return nil
}

func canonicalizeWinDrive(raw string, forbidDots, allowBareRoot bool) (CanonicalPath, error) {
	if raw == "" || strings.TrimSpace(raw) == "" {
		return CanonicalPath{}, newViolation("empty", "explicit path required when allowed_roots is configured")
	}
	if HasControlChar(raw) {
		return CanonicalPath{}, newViolation("control_char", "path contains control characters")
	}
	if isRejectedDevicePrefix(raw) {
		return CanonicalPath{}, newViolation("device_path", "Windows device namespace path rejected")
	}
	p, extKind, wasExtended, ok := stripExtendedWinPrefix(raw)
	if !ok || (wasExtended && extKind != KindWinDrive) {
		return CanonicalPath{}, newViolation("device_path", "invalid extended Windows path prefix")
	}
	if wasExtended {
		forbidDots = true
	}
	if IsWindowsDriveRelative(p) {
		if !allowBareRoot || wasExtended || len(p) != 2 {
			return CanonicalPath{}, newViolation("drive_relative", "Windows drive-relative path rejected")
		}
	} else if !IsWindowsDriveRooted(p) {
		return CanonicalPath{}, newViolation("not_drive_rooted", "path is not Windows drive-rooted")
	}

	drive := strings.ToLower(p[:2])
	rest := ""
	if len(p) > 2 {
		rest = p[3:]
	}
	normalizedRest := strings.ReplaceAll(rest, `\`, "/")
	var stack []string
	for seg := range strings.SplitSeq(normalizedRest, "/") {
		if seg == "" {
			continue
		}
		if seg == "." {
			if forbidDots {
				return CanonicalPath{}, newViolation("dot_segment", "path must not contain dot traversal segments")
			}
			continue
		}
		if seg == ".." {
			if forbidDots {
				return CanonicalPath{}, newViolation("dot_segment", "path must not contain dot traversal segments")
			}
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			continue
		}
		if err := validateWindowsSegment(seg); err != nil {
			return CanonicalPath{}, err
		}
		stack = append(stack, strings.ToLower(seg))
	}
	return CanonicalPath{
		Kind:     KindWinDrive,
		Prefix:   drive,
		Segments: stack,
	}, nil
}

func canonicalizeWinUNC(raw string, forbidDots bool) (CanonicalPath, error) {
	if raw == "" || strings.TrimSpace(raw) == "" {
		return CanonicalPath{}, newViolation("empty", "explicit path required when allowed_roots is configured")
	}
	if HasControlChar(raw) {
		return CanonicalPath{}, newViolation("control_char", "path contains control characters")
	}
	if isRejectedDevicePrefix(raw) {
		return CanonicalPath{}, newViolation("device_path", "Windows device namespace path rejected")
	}
	p, extKind, wasExtended, ok := stripExtendedWinPrefix(raw)
	if !ok || (wasExtended && extKind != KindWinUNC) {
		return CanonicalPath{}, newViolation("device_path", "invalid extended Windows UNC prefix")
	}
	if wasExtended {
		forbidDots = true
	}
	hasUNCSlashes := len(p) >= 2 && ((p[0] == '\\' && p[1] == '\\') || (p[0] == '/' && p[1] == '/'))
	if len(p) < 5 || !hasUNCSlashes {
		return CanonicalPath{}, newViolation("not_unc", "path is not a valid UNC share path")
	}
	after := p[2:]
	if isSlash(after[0]) {
		return CanonicalPath{}, newViolation("not_unc", "UNC path missing server name")
	}
	norm := strings.ReplaceAll(after, `\`, "/")
	parts := strings.SplitN(norm, "/", 3)
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return CanonicalPath{}, newViolation("not_unc", "UNC path requires server and share")
	}
	server, share := parts[0], parts[1]
	if server == "." || server == ".." || share == "." || share == ".." {
		return CanonicalPath{}, newViolation("dot_segment", "UNC server or share cannot be a dot segment")
	}
	if err := validateWindowsSegment(server); err != nil {
		return CanonicalPath{}, err
	}
	if err := validateWindowsSegment(share); err != nil {
		return CanonicalPath{}, err
	}

	var stack []string
	if len(parts) == 3 && parts[2] != "" {
		for seg := range strings.SplitSeq(parts[2], "/") {
			if seg == "" {
				continue
			}
			if seg == "." {
				if forbidDots {
					return CanonicalPath{}, newViolation("dot_segment", "path must not contain dot traversal segments")
				}
				continue
			}
			if seg == ".." {
				if forbidDots {
					return CanonicalPath{}, newViolation("dot_segment", "path must not contain dot traversal segments")
				}
				if len(stack) == 0 {
					return CanonicalPath{}, newViolation("unc_escape", "UNC path traversal across share boundary rejected")
				}
				stack = stack[:len(stack)-1]
				continue
			}
			if err := validateWindowsSegment(seg); err != nil {
				return CanonicalPath{}, err
			}
			stack = append(stack, strings.ToLower(seg))
		}
	}

	return CanonicalPath{
		Kind:     KindWinUNC,
		Prefix:   "//" + strings.ToLower(server) + "/" + strings.ToLower(share),
		Segments: stack,
	}, nil
}

func canonicalizePOSIX(raw string, forbidDots bool) (CanonicalPath, error) {
	if raw == "" || strings.TrimSpace(raw) == "" {
		return CanonicalPath{}, newViolation("empty", "explicit path required when allowed_roots is configured")
	}
	if HasControlChar(raw) {
		return CanonicalPath{}, newViolation("control_char", "path contains control characters")
	}
	if isRejectedDevicePrefix(raw) || hasExtendedQuestionPrefix(raw) {
		return CanonicalPath{}, newViolation("device_path", "device prefix path rejected")
	}
	if raw[0] != '/' {
		return CanonicalPath{}, newViolation("relative", "relative path rejected when allowed_roots is configured")
	}

	var stack []string
	for seg := range strings.SplitSeq(raw[1:], "/") {
		if seg == "" {
			continue
		}
		if seg == "." {
			if forbidDots {
				return CanonicalPath{}, newViolation("dot_segment", "path must not contain dot traversal segments")
			}
			continue
		}
		if seg == ".." {
			if forbidDots {
				return CanonicalPath{}, newViolation("dot_segment", "path must not contain dot traversal segments")
			}
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			continue
		}
		stack = append(stack, seg)
	}

	hasBacksep := strings.IndexByte(raw, '\\') >= 0
	var mixed []string
	if hasBacksep {
		for seg := range strings.SplitSeq(strings.ReplaceAll(raw[1:], `\`, "/"), "/") {
			if seg == "" {
				continue
			}
			if seg == "." {
				if forbidDots {
					return CanonicalPath{}, newViolation("dot_segment", "path must not contain dot traversal segments")
				}
				continue
			}
			if seg == ".." {
				if forbidDots {
					return CanonicalPath{}, newViolation("dot_segment", "path must not contain dot traversal segments")
				}
				if len(mixed) > 0 {
					mixed = mixed[:len(mixed)-1]
				}
				continue
			}
			mixed = append(mixed, seg)
		}
	}

	return CanonicalPath{
		Kind:       KindPOSIX,
		Prefix:     "/",
		Segments:   stack,
		MixedSegs:  mixed,
		HasBacksep: hasBacksep,
	}, nil
}

func hasSegmentPrefix(target, root []string) bool {
	if len(target) < len(root) {
		return false
	}
	for i := range root {
		if target[i] != root[i] {
			return false
		}
	}
	return true
}

func isRootWinUNC(rawRoot string) bool {
	if strings.HasPrefix(rawRoot, `\\`) {
		_, extKind, wasExt, ok := stripExtendedWinPrefix(rawRoot)
		if wasExt {
			return ok && extKind == KindWinUNC
		}
		return !isRejectedDevicePrefix(rawRoot)
	}
	if strings.HasPrefix(rawRoot, `//`) {
		_, extKind, wasExt, ok := stripExtendedWinPrefix(rawRoot)
		if wasExt {
			return ok && extKind == KindWinUNC
		}
		return len(rawRoot) >= 5 && rawRoot[2] != '/' && !isRejectedDevicePrefix(rawRoot)
	}
	return false
}

func isRootWinDrive(rawRoot string) bool {
	p, extKind, wasExt, ok := stripExtendedWinPrefix(rawRoot)
	if wasExt {
		return ok && extKind == KindWinDrive
	}
	if IsWindowsDriveRooted(p) {
		return true
	}
	return len(p) == 2 && HasWindowsDrivePrefix(p)
}

func isLikelyRelativeTarget(raw string) bool {
	if raw == "" || isRejectedDevicePrefix(raw) || hasExtendedQuestionPrefix(raw) {
		return false
	}
	if raw[0] == '/' || strings.HasPrefix(raw, `\\`) {
		return false
	}
	if IsWindowsDriveRooted(raw) {
		return false
	}
	return true
}

// CheckAllowedRoots enforces cross-platform path canonicalization and containment against allowedRoots.
// When allowedRoots is empty, nil is returned.
func CheckAllowedRoots(targetPath string, allowedRoots []string) error {
	if len(allowedRoots) == 0 {
		return nil
	}
	if strings.TrimSpace(targetPath) == "" {
		return newViolation("empty", "explicit path required when allowed_roots is configured")
	}
	if HasControlChar(targetPath) {
		return newViolation("control_char", "path contains control characters")
	}
	if isRejectedDevicePrefix(targetPath) {
		return newViolation("device_path", "device namespace path rejected")
	}
	if IsWindowsDriveRelative(targetPath) {
		return newViolation("drive_relative", "Windows drive-relative path rejected when allowed_roots is configured")
	}
	if isLikelyRelativeTarget(targetPath) {
		return newViolation("relative", "relative path rejected when allowed_roots is configured")
	}

	var (
		posixCached bool
		posixCand   CanonicalPath
		posixErr    error

		driveCached bool
		driveCand   CanonicalPath
		driveErr    error

		uncCached bool
		uncCand   CanonicalPath
		uncErr    error
	)

	for _, rawRoot := range allowedRoots {
		if strings.TrimSpace(rawRoot) == "" || HasControlChar(rawRoot) || isRejectedDevicePrefix(rawRoot) {
			continue
		}
		switch {
		case isRootWinUNC(rawRoot):
			rootUNC, err := canonicalizeWinUNC(rawRoot, false)
			if err != nil {
				continue
			}
			if !uncCached {
				uncCand, uncErr = canonicalizeWinUNC(targetPath, false)
				uncCached = true
			}
			if uncErr == nil && uncCand.Prefix == rootUNC.Prefix && hasSegmentPrefix(uncCand.Segments, rootUNC.Segments) {
				return nil
			}

		case isRootWinDrive(rawRoot):
			rootDrive, err := canonicalizeWinDrive(rawRoot, false, true)
			if err != nil {
				continue
			}
			if !driveCached {
				driveCand, driveErr = canonicalizeWinDrive(targetPath, false, false)
				driveCached = true
			}
			if driveErr == nil && driveCand.Prefix == rootDrive.Prefix && hasSegmentPrefix(driveCand.Segments, rootDrive.Segments) {
				return nil
			}

		case strings.HasPrefix(rawRoot, "/"):
			rootPOSIX, err := canonicalizePOSIX(rawRoot, false)
			if err != nil || rootPOSIX.HasBacksep {
				continue
			}
			if !posixCached {
				posixCand, posixErr = canonicalizePOSIX(targetPath, false)
				posixCached = true
			}
			if posixErr == nil && hasSegmentPrefix(posixCand.Segments, rootPOSIX.Segments) {
				if !posixCand.HasBacksep || hasSegmentPrefix(posixCand.MixedSegs, rootPOSIX.Segments) {
					return nil
				}
			}
		}
	}

	return newViolation("outside_roots", fmt.Sprintf("path outside allowed_roots: %s", targetPath))
}

// WithinAnyRootForOS enforces OS-specific path containment against roots.
func WithinAnyRootForOS(candidate string, roots []string, isWindows bool) bool {
	if len(roots) == 0 || strings.TrimSpace(candidate) == "" || HasControlChar(candidate) || isRejectedDevicePrefix(candidate) {
		return false
	}
	if isWindows {
		if IsWindowsDriveRelative(candidate) {
			return false
		}
		var (
			candDrive CanonicalPath
			errDrive  error
			candUNC   CanonicalPath
			errUNC    error
		)
		isUNC := isRootWinUNC(candidate)
		if isUNC {
			candUNC, errUNC = canonicalizeWinUNC(candidate, false)
			if errUNC != nil {
				return false
			}
		} else {
			candDrive, errDrive = canonicalizeWinDrive(candidate, false, false)
			if errDrive != nil {
				return false
			}
		}
		for _, rawRoot := range roots {
			if isRootWinUNC(rawRoot) {
				if !isUNC {
					continue
				}
				rootUNC, err := canonicalizeWinUNC(rawRoot, false)
				if err == nil && candUNC.Prefix == rootUNC.Prefix && hasSegmentPrefix(candUNC.Segments, rootUNC.Segments) {
					return true
				}
				continue
			}
			if isUNC {
				continue
			}
			rootDrive, err := canonicalizeWinDrive(rawRoot, false, true)
			if err == nil && candDrive.Prefix == rootDrive.Prefix && hasSegmentPrefix(candDrive.Segments, rootDrive.Segments) {
				return true
			}
		}
		return false
	}

	candPOSIX, err := canonicalizePOSIX(candidate, false)
	if err != nil {
		return false
	}
	for _, rawRoot := range roots {
		rootPOSIX, err := canonicalizePOSIX(rawRoot, false)
		if err != nil || rootPOSIX.HasBacksep {
			continue
		}
		if hasSegmentPrefix(candPOSIX.Segments, rootPOSIX.Segments) {
			if !candPOSIX.HasBacksep || hasSegmentPrefix(candPOSIX.MixedSegs, rootPOSIX.Segments) {
				return true
			}
		}
	}
	return false
}

// CanonicalizeRootForOS validates and normalizes a configured root path for the specified OS,
// rejecting any dot traversal segments (.) or (..).
func CanonicalizeRootForOS(raw string, isWindows bool) (string, bool) {
	if raw == "" || HasControlChar(raw) || isRejectedDevicePrefix(raw) {
		return "", false
	}
	if isWindows {
		if isRootWinUNC(raw) {
			c, err := canonicalizeWinUNC(raw, true)
			if err != nil {
				return "", false
			}
			return c.String(), true
		}
		c, err := canonicalizeWinDrive(raw, true, true)
		if err != nil {
			return "", false
		}
		return c.String(), true
	}
	c, err := canonicalizePOSIX(raw, true)
	if err != nil {
		return "", false
	}
	return c.String(), true
}

// IsWindowsAbsolutePath reports whether raw is a Windows drive-rooted (C:\...) or UNC (\\server\share...) path.
func IsWindowsAbsolutePath(raw string) bool {
	if HasControlChar(raw) || isRejectedDevicePrefix(raw) {
		return false
	}
	p, extKind, wasExt, ok := stripExtendedWinPrefix(raw)
	if !ok {
		return false
	}
	if wasExt {
		if extKind == KindWinDrive {
			return IsWindowsDriveRooted(p)
		}
		if extKind == KindWinUNC {
			return isValidUNCPrefixShape(p)
		}
		return false
	}
	return IsWindowsDriveRooted(p) || isValidUNCPrefixShape(p)
}

func isValidUNCPrefixShape(raw string) bool {
	if !strings.HasPrefix(raw, `\\`) && !strings.HasPrefix(raw, `//`) {
		return false
	}
	rest := raw[2:]
	if rest == "" || isSlash(rest[0]) {
		return false
	}
	norm := strings.ReplaceAll(rest, `\`, "/")
	parts := strings.SplitN(norm, "/", 3)
	return len(parts) >= 2 && parts[0] != "" && parts[1] != ""
}

// ValidateDestFilePath validates an absolute destination file path for the specified target OS,
// rejecting control characters, dot segments, directory trailing slashes, bare roots, ADS, and Win32 reserved names.
func ValidateDestFilePath(raw string, isWindows bool) error {
	if raw == "" {
		return newViolation("empty", "dest_path is required")
	}
	if HasControlChar(raw) {
		return newViolation("control_char", "dest_path contains control characters")
	}
	if isWindows {
		if !IsWindowsAbsolutePath(raw) {
			return newViolation("not_absolute", "dest_path must be absolute")
		}
		if strings.HasSuffix(raw, "/") || strings.HasSuffix(raw, `\`) {
			return newViolation("not_a_file", "dest_path must name a file")
		}
		if isRootWinUNC(raw) {
			c, err := canonicalizeWinUNC(raw, true)
			if err != nil {
				return err
			}
			if len(c.Segments) == 0 {
				return newViolation("not_a_file", "dest_path must name a file")
			}
			return nil
		}
		c, err := canonicalizeWinDrive(raw, true, false)
		if err != nil {
			return err
		}
		if len(c.Segments) == 0 {
			return newViolation("not_a_file", "dest_path must name a file")
		}
		return nil
	}

	if !strings.HasPrefix(raw, "/") {
		return newViolation("not_absolute", "dest_path must be absolute")
	}
	if strings.HasSuffix(raw, "/") {
		return newViolation("not_a_file", "dest_path must name a file")
	}
	c, err := canonicalizePOSIX(raw, true)
	if err != nil {
		return err
	}
	if len(c.Segments) == 0 {
		return newViolation("not_a_file", "dest_path must name a file")
	}
	return nil
}

// EnsureWithinLocalDir guarantees that destPath resolves strictly inside baseDir on the local host,
// resolving existing ancestor symlinks via filepath.EvalSymlinks so symlink escapes fail closed.
func EnsureWithinLocalDir(baseDir, destPath string) (string, error) {
	if strings.TrimSpace(destPath) == "" {
		return "", newViolation("empty", "empty local destination path")
	}
	if HasControlChar(destPath) {
		return "", newViolation("control_char", "local destination contains control characters")
	}
	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return "", err
	}
	absBase = resolveLocalRealOrParent(absBase)

	var candidate string
	switch {
	case filepath.IsAbs(destPath):
		candidate = filepath.Clean(destPath)
	case strings.HasPrefix(destPath, "/") || strings.HasPrefix(destPath, `\`) || HasWindowsDrivePrefix(destPath):
		return "", newViolation("local_escape", "local destination escapes workspace download directory")
	default:
		candidate = filepath.Clean(filepath.Join(absBase, destPath))
	}

	resolved := resolveLocalRealOrParent(candidate)
	rel, err := filepath.Rel(absBase, resolved)
	if err != nil || rel == ".." || rel == "." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", newViolation("local_escape", "local destination escapes workspace download directory")
	}
	return resolved, nil
}

func resolveLocalRealOrParent(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	if realPath, err := filepath.EvalSymlinks(abs); err == nil {
		return realPath
	}
	var tail []string
	cur := abs
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs
		}
		tail = append([]string{filepath.Base(cur)}, tail...)
		cur = parent
		if realAnc, err := filepath.EvalSymlinks(cur); err == nil {
			parts := append([]string{realAnc}, tail...)
			return filepath.Join(parts...)
		}
	}
}

// RemoteBaseName extracts a normalized, cross-platform safe final filename from a Unix or Windows remote path.
func RemoteBaseName(remotePath string) string {
	trimmed := strings.TrimSpace(remotePath)
	if trimmed == "" {
		return "download.bin"
	}
	if stripped, extKind, wasExt, ok := stripExtendedWinPrefix(trimmed); wasExt {
		if !ok {
			return "download.bin"
		}
		trimmed = stripped
		if extKind == KindWinDrive && strings.TrimRight(trimmed[2:], `\/`) == "" {
			return "download.bin"
		}
	}

	if strings.HasPrefix(trimmed, `\\`) {
		norm := strings.TrimRight(strings.ReplaceAll(trimmed[2:], `\`, "/"), "/")
		parts := strings.Split(norm, "/")
		if len(parts) <= 2 {
			return "download.bin"
		}
		return sanitizeBaseSegment(parts[len(parts)-1])
	}

	clean := strings.ReplaceAll(trimmed, `\`, "/")
	clean = strings.TrimRight(clean, "/")
	if clean == "" || (len(clean) == 2 && HasWindowsDrivePrefix(clean)) {
		return "download.bin"
	}
	idx := strings.LastIndexByte(clean, '/')
	base := clean
	if idx >= 0 {
		base = clean[idx+1:]
	}
	return sanitizeBaseSegment(base)
}

func sanitizeBaseSegment(base string) string {
	if base == "" || base == "." || base == ".." {
		return "download.bin"
	}
	var b strings.Builder
	b.Grow(len(base))
	for i := 0; i < len(base); i++ {
		ch := base[i]
		if ch < 0x20 || ch == 0x7f || ch == '/' || ch == '\\' || ch == ':' {
			b.WriteByte('_')
			continue
		}
		b.WriteByte(ch)
	}
	out := b.String()
	var cleanRunes strings.Builder
	cleanRunes.Grow(len(out))
	for _, r := range out {
		if r >= 0x80 && unicode.IsControl(r) {
			cleanRunes.WriteByte('_')
			continue
		}
		cleanRunes.WriteRune(r)
	}
	res := strings.TrimRight(cleanRunes.String(), " .")
	if res == "" || res == "." || res == ".." {
		return "download.bin"
	}
	if IsWindowsReservedName(res) {
		res = "_" + res
	}
	return res
}

// RemoteParentPath returns the normalized parent directory of resolvedPath for Unix or Windows paths.
func RemoteParentPath(resolvedPath string) string {
	p := strings.TrimSpace(resolvedPath)
	if p == "" {
		return ""
	}
	if stripped, _, wasExt, ok := stripExtendedWinPrefix(p); wasExt && ok {
		p = stripped
	}
	if strings.HasPrefix(p, `\\`) {
		c, err := canonicalizeWinUNC(p, false)
		if err != nil || len(c.Segments) == 0 {
			return ""
		}
		parentSegs := c.Segments[:len(c.Segments)-1]
		winPrefix := strings.ReplaceAll(c.Prefix, "/", `\`)
		if len(parentSegs) == 0 {
			return winPrefix
		}
		return winPrefix + `\` + strings.Join(parentSegs, `\`)
	}
	if IsWindowsDriveRooted(p) {
		drive := strings.ToUpper(p[:2])
		norm := strings.ReplaceAll(p[2:], `\`, "/")
		var segs []string
		for seg := range strings.SplitSeq(norm, "/") {
			if seg == "" || seg == "." {
				continue
			}
			if seg == ".." {
				if len(segs) > 0 {
					segs = segs[:len(segs)-1]
				}
				continue
			}
			segs = append(segs, seg)
		}
		if len(segs) == 0 {
			return ""
		}
		if len(segs) == 1 {
			return drive + "/"
		}
		return drive + "/" + strings.Join(segs[:len(segs)-1], "/")
	}
	if !strings.HasPrefix(p, "/") {
		return ""
	}
	var segs []string
	for seg := range strings.SplitSeq(p[1:], "/") {
		if seg == "" || seg == "." {
			continue
		}
		if seg == ".." {
			if len(segs) > 0 {
				segs = segs[:len(segs)-1]
			}
			continue
		}
		segs = append(segs, seg)
	}
	if len(segs) == 0 {
		return ""
	}
	if len(segs) == 1 {
		return "/"
	}
	return "/" + strings.Join(segs[:len(segs)-1], "/")
}
