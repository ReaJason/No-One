package javaexec

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"

	"noone/internal/javaclass"
)

const (
	BytecodePluginID     = "java.bytecode"
	BytecodePluginVer    = "1.1.0"
	SnippetPluginID      = "java.snippet"
	SnippetPluginVer     = "1.0.0"
	JARPluginID          = "java.jar"
	JARPluginVer         = "1.0.0"
	JNAPluginID          = "java.jna"
	JNAPluginVer         = "1.0.0"
	NativeLoaderPluginID = "native.loader"
	NativeLoaderVer      = "1.0.0"
	HostPluginID         = "java.code_exec.host"
	RunnerLayerID        = "java.code_exec.snippet.runner"
	JARHostLayerID       = "java.code_exec.jar.host"
	JNAAdapterLayerID    = "java.code_exec.jna.adapter"
	NativeHelperID       = "native.loader.helper"

	PanelBytecode = "bytecode"
	PanelSnippet  = "snippet"
	PanelJNA      = "jna"
	PanelJAR      = "jar"
	PanelNative   = "native"
	PanelHistory  = "history"

	MaxBytecodeInlineBytes    = 512 * 1024
	MaxBytecodeTotalBytes     = 2 * 1024 * 1024
	BytecodeChunkBytes        = 256 * 1024
	MaxSnippetSourceBytes     = 64 * 1024
	MaxSnippetClasses         = 16
	MaxSnippetArtifactBytes   = 256 * 1024
	MaxSnippetInlinePackBytes = 48 * 1024
	MaxSnippetPackTotalBytes  = 2 * 1024 * 1024
	DefaultSnippetTimeoutMS   = 10000
	MaxSnippetTimeoutMS       = 60000
	MaxJARInlineBytes         = 256 * 1024
	MaxJARMemoryBytes         = 16 * 1024 * 1024
	MaxJARDiskBytes           = 128 * 1024 * 1024
	JARChunkBytes             = 256 * 1024
	MaxJNASingleAllocBytes    = 16 * 1024 * 1024
	MaxJNATotalAllocBytes     = 64 * 1024 * 1024
	MaxNativeInlineBytes      = 256 * 1024
	MaxNativeFileBytes        = 16 * 1024 * 1024
	DefaultHelperTimeoutMS    = 10000
	MaxHelperTimeoutMS        = 60000
	MaxResponseBudgetBytes    = 160 * 1024
	DefaultBytecodeTimeoutMS  = 30000
	MaxExecTimeoutMS          = 180000
)

type Error struct {
	Code    string `json:"error_code"`
	Message string `json:"error_message"`
}

func (e *Error) Error() string {
	if e.Message != "" {
		return e.Code + ": " + e.Message
	}
	return e.Code
}

func IsErrorCode(err error) (string, bool) {
	var je *Error
	if errors.As(err, &je) && je != nil {
		return je.Code, true
	}
	return "", false
}

func IsInternalPluginID(pluginID string) bool {
	trimmed := strings.TrimSpace(pluginID)
	if trimmed == HostPluginID || trimmed == NativeHelperID {
		return true
	}
	return strings.HasPrefix(trimmed, "java.code_exec.")
}

type ParentSpec struct {
	Kind     string   `json:"kind"`
	JarID    string   `json:"jar_id,omitempty"`
	JarIDs   []string `json:"jar_ids,omitempty"`
	LoaderID string   `json:"loader_id,omitempty"`
}

func SplitJarIDRefs(raw string, list []string) []string {
	seen := make(map[string]struct{}, len(list)+2)
	out := make([]string, 0, len(list)+1)
	addRaw := func(s string) {
		for _, tok := range strings.FieldsFunc(s, func(r rune) bool {
			return r == ',' || r == '\r' || r == '\n'
		}) {
			trimmed := strings.TrimSpace(tok)
			if trimmed == "" {
				continue
			}
			if _, ok := seen[trimmed]; ok {
				continue
			}
			seen[trimmed] = struct{}{}
			out = append(out, trimmed)
		}
	}
	for _, item := range list {
		addRaw(item)
	}
	if strings.TrimSpace(raw) != "" {
		addRaw(raw)
	}
	return out
}

func (p ParentSpec) EffectiveJarIDs() []string {
	return SplitJarIDRefs(p.JarID, p.JarIDs)
}

func (p ParentSpec) WireJarRef() string {
	return strings.Join(p.EffectiveJarIDs(), ",")
}

func (p ParentSpec) RequiresHost() bool {
	switch strings.ToLower(strings.TrimSpace(p.Kind)) {
	case "jar", "jars", "loader":
		return true
	default:
		return false
	}
}

func NormalizeParentSpec(spec *ParentSpec) (ParentSpec, error) {
	if spec == nil {
		return ParentSpec{Kind: "tccl"}, nil
	}
	kind := strings.ToLower(strings.TrimSpace(spec.Kind))
	if kind == "" {
		kind = "tccl"
	}
	switch kind {
	case "tccl", "target_tccl", "system", "target_system", "jdk_only":
		return ParentSpec{Kind: kind}, nil
	case "jar":
		ids := SplitJarIDRefs(spec.JarID, spec.JarIDs)
		if len(ids) == 0 {
			return ParentSpec{}, &Error{Code: "invalid_argument", Message: "parent.jar_id is required when parent.kind is 'jar'"}
		}
		if len(ids) == 1 {
			return ParentSpec{Kind: "jar", JarID: ids[0]}, nil
		}
		return ParentSpec{Kind: "jar", JarID: strings.Join(ids, ","), JarIDs: ids}, nil
	case "jars":
		ids := SplitJarIDRefs(spec.JarID, spec.JarIDs)
		if len(ids) == 0 {
			return ParentSpec{}, &Error{Code: "invalid_argument", Message: "parent.jar_ids is required when parent.kind is 'jars'"}
		}
		return ParentSpec{Kind: "jars", JarID: strings.Join(ids, ","), JarIDs: ids}, nil
	case "loader":
		loaderID := strings.TrimSpace(spec.LoaderID)
		if loaderID == "" {
			return ParentSpec{}, &Error{Code: "invalid_argument", Message: "parent.loader_id is required when parent.kind is 'loader'"}
		}
		return ParentSpec{Kind: "loader", LoaderID: loaderID}, nil
	default:
		return ParentSpec{}, &Error{Code: "invalid_argument", Message: fmt.Sprintf("unsupported parent.kind %q (expected tccl, target_tccl, system, target_system, jdk_only, jar, jars, or loader)", kind)}
	}
}

func NormalizeJARParentSpec(spec *ParentSpec) (ParentSpec, error) {
	if spec == nil {
		return ParentSpec{Kind: "jdk_only"}, nil
	}
	kind := strings.ToLower(strings.TrimSpace(spec.Kind))
	if kind == "" {
		kind = "jdk_only"
	}
	switch kind {
	case "jdk_only":
		return ParentSpec{Kind: "jdk_only"}, nil
	case "tccl", "target_tccl":
		return ParentSpec{Kind: "target_tccl"}, nil
	case "system", "target_system":
		return ParentSpec{Kind: "target_system"}, nil
	case "jar":
		ids := SplitJarIDRefs(spec.JarID, spec.JarIDs)
		if len(ids) == 0 {
			return ParentSpec{}, &Error{Code: "invalid_argument", Message: "parent.jar_id is required when parent.kind is 'jar'"}
		}
		if len(ids) == 1 {
			return ParentSpec{Kind: "jar", JarID: ids[0]}, nil
		}
		return ParentSpec{Kind: "jar", JarID: strings.Join(ids, ","), JarIDs: ids}, nil
	case "jars":
		ids := SplitJarIDRefs(spec.JarID, spec.JarIDs)
		if len(ids) == 0 {
			return ParentSpec{}, &Error{Code: "invalid_argument", Message: "parent.jar_ids is required when parent.kind is 'jars'"}
		}
		return ParentSpec{Kind: "jars", JarID: strings.Join(ids, ","), JarIDs: ids}, nil
	case "loader":
		loaderID := strings.TrimSpace(spec.LoaderID)
		if loaderID == "" {
			return ParentSpec{}, &Error{Code: "invalid_argument", Message: "parent.loader_id is required when parent.kind is 'loader'"}
		}
		return ParentSpec{Kind: "loader", LoaderID: loaderID}, nil
	default:
		return ParentSpec{}, &Error{Code: "invalid_argument", Message: fmt.Sprintf("unsupported JAR parent.kind %q (expected jdk_only, target_tccl, target_system, jar, jars, or loader)", kind)}
	}
}

func NormalizePlatformTriple(osName, archName, bits string) (normOS, normArch, normBits string) {
	osLower := strings.ToLower(strings.TrimSpace(osName))
	switch {
	case strings.Contains(osLower, "mac"), strings.Contains(osLower, "darwin"), strings.Contains(osLower, "os x"):
		normOS = "darwin"
	case strings.Contains(osLower, "win"):
		normOS = "windows"
	case strings.Contains(osLower, "linux"):
		normOS = "linux"
	default:
		normOS = osLower
	}
	archLower := strings.ToLower(strings.TrimSpace(archName))
	switch archLower {
	case "amd64", "x86_64", "x64":
		normArch = "x86_64"
	case "aarch64", "arm64":
		normArch = "aarch64"
	case "x86", "i386", "i486", "i586", "i686":
		normArch = "x86"
	default:
		normArch = archLower
	}
	normBits = strings.TrimSpace(bits)
	if normBits == "" {
		switch normArch {
		case "x86":
			normBits = "32"
		case "x86_64", "aarch64":
			normBits = "64"
		}
	}
	return normOS, normArch, normBits
}

// DetectPEMachine inspects a raw Windows PE image and returns "x86_64" or "x86".
func DetectPEMachine(raw []byte) (string, error) {
	if len(raw) < 64 || raw[0] != 'M' || raw[1] != 'Z' {
		return "", &Error{Code: "invalid_payload", Message: "missing MZ header in PE image"}
	}
	peOff := int(raw[60]) | int(raw[61])<<8 | int(raw[62])<<16 | int(raw[63])<<24
	if peOff <= 0 || peOff+6 > len(raw) {
		return "", &Error{Code: "invalid_payload", Message: "invalid e_lfanew offset in PE image"}
	}
	if raw[peOff] != 'P' || raw[peOff+1] != 'E' || raw[peOff+2] != 0 || raw[peOff+3] != 0 {
		return "", &Error{Code: "invalid_payload", Message: "missing PE signature"}
	}
	machine := uint16(raw[peOff+4]) | uint16(raw[peOff+5])<<8
	switch machine {
	case 0x8664:
		return "x86_64", nil
	case 0x014c:
		return "x86", nil
	default:
		return "", &Error{Code: "unsupported_platform", Message: fmt.Sprintf("unsupported PE machine 0x%04x (expected x86 0x014c or x86_64 0x8664)", machine)}
	}
}

func DecodeClassBytes(b64, hexStr string, maxBytes int) ([]byte, string, error) {
	trimmedB64 := strings.TrimSpace(b64)
	trimmedHex := strings.TrimSpace(hexStr)
	if trimmedB64 != "" {
		clean := removeASCIISpace(trimmedB64)
		data, err := base64.StdEncoding.DecodeString(clean)
		if err != nil {
			return nil, "", &Error{Code: "invalid_argument", Message: "invalid base64 class bytes: " + err.Error()}
		}
		if len(data) == 0 {
			return nil, "", &Error{Code: "invalid_class_bytes", Message: "decoded class bytes are empty"}
		}
		if maxBytes > 0 && len(data) > maxBytes {
			return nil, "", &Error{Code: "payload_too_large", Message: fmt.Sprintf("class bytes %d exceed limit of %d bytes", len(data), maxBytes)}
		}
		return data, "base64", nil
	}
	if trimmedHex != "" {
		clean := removeASCIISpace(trimmedHex)
		if strings.HasPrefix(clean, "0x") || strings.HasPrefix(clean, "0X") {
			clean = clean[2:]
		}
		data, err := hex.DecodeString(clean)
		if err != nil {
			return nil, "", &Error{Code: "invalid_argument", Message: "invalid hex class bytes: " + err.Error()}
		}
		if len(data) == 0 {
			return nil, "", &Error{Code: "invalid_class_bytes", Message: "decoded class bytes are empty"}
		}
		if maxBytes > 0 && len(data) > maxBytes {
			return nil, "", &Error{Code: "payload_too_large", Message: fmt.Sprintf("class bytes %d exceed limit of %d bytes", len(data), maxBytes)}
		}
		return data, "hex", nil
	}
	return nil, "", &Error{Code: "invalid_argument", Message: "class_bytes_b64 or class_bytes_hex is required"}
}

func removeASCIISpace(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case ' ', '\t', '\r', '\n':
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

func SHA256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// IsSharedLibraryOrPathLike reports whether a library/name token contains path
// separators, traversal segments, drive/UNC colons, or shared-library suffixes
// (.dll, .so, .dylib, case-insensitive) that require allowed_roots validation.
func IsSharedLibraryOrPathLike(candidate string) bool {
	trimmed := strings.TrimSpace(candidate)
	if trimmed == "" {
		return false
	}
	if strings.ContainsAny(trimmed, `/\:`) || strings.Contains(trimmed, "..") {
		return true
	}
	lower := strings.ToLower(trimmed)
	return strings.HasSuffix(lower, ".dll") ||
		strings.HasSuffix(lower, ".so") ||
		strings.HasSuffix(lower, ".dylib")
}

// CheckAllowedRoots enforces cross-platform path containment against allowedRoots,
// covering POSIX absolute paths (case-sensitive), Windows drive paths (case-insensitive),
// and Windows UNC shares (case-insensitive). Returns *Error{Code: "path_not_allowed"} on violation.
func CheckAllowedRoots(targetPath string, allowedRoots []string) error {
	if len(allowedRoots) == 0 {
		return nil
	}
	if hasASCIIControlChar(targetPath) {
		return &Error{Code: "path_not_allowed", Message: "path outside allowed_roots: control characters are not allowed"}
	}
	trimmedTarget := strings.TrimSpace(targetPath)
	if trimmedTarget == "" {
		return &Error{Code: "path_not_allowed", Message: "path outside allowed_roots: empty path"}
	}
	normTargetRaw := stripExtendedWinPrefix(trimmedTarget)

	for _, rawRoot := range allowedRoots {
		if hasASCIIControlChar(rawRoot) {
			continue
		}
		trimmedRoot := strings.TrimSpace(rawRoot)
		if trimmedRoot == "" {
			continue
		}
		normRootRaw := stripExtendedWinPrefix(trimmedRoot)
		switch {
		case isWindowsUNCRaw(normRootRaw):
			rootUNC, ok := normalizeUNCPath(normRootRaw)
			if !ok {
				continue
			}
			candUNC, ok := normalizeUNCPath(normTargetRaw)
			if !ok {
				continue
			}
			if candUNC == rootUNC || strings.HasPrefix(candUNC, rootUNC+"/") {
				return nil
			}
		case isWindowsDriveRootOrAbs(normRootRaw, true):
			rootWin, ok := normalizeWinDrivePath(normRootRaw, true)
			if !ok {
				continue
			}
			candWin, ok := normalizeWinDrivePath(normTargetRaw, false)
			if !ok {
				continue
			}
			if candWin == rootWin {
				return nil
			}
			prefix := rootWin
			if !strings.HasSuffix(prefix, "/") {
				prefix += "/"
			}
			if strings.HasPrefix(candWin, prefix) {
				return nil
			}
		case strings.HasPrefix(normRootRaw, "/"):
			if isWindowsUNCRaw(normTargetRaw) || isWindowsDrivePrefix(normTargetRaw) {
				continue
			}
			posixTarget := strings.ReplaceAll(normTargetRaw, `\`, "/")
			if !strings.HasPrefix(posixTarget, "/") {
				continue
			}
			cleanRoot := path.Clean(strings.ReplaceAll(normRootRaw, `\`, "/"))
			cleanTarget := path.Clean(posixTarget)
			if cleanTarget == cleanRoot {
				return nil
			}
			prefix := cleanRoot
			if !strings.HasSuffix(prefix, "/") {
				prefix += "/"
			}
			if strings.HasPrefix(cleanTarget, prefix) {
				return nil
			}
		}
	}
	return &Error{Code: "path_not_allowed", Message: "path outside allowed_roots: " + trimmedTarget}
}

func hasASCIIControlChar(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] <= 0x1f || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func stripExtendedWinPrefix(p string) string {
	if len(p) >= 8 && (strings.HasPrefix(p, `\\?\`) || strings.HasPrefix(p, `//?/`)) && strings.EqualFold(p[4:8], `UNC\`) {
		return `\\` + p[8:]
	}
	if len(p) >= 8 && (strings.HasPrefix(p, `\\?\`) || strings.HasPrefix(p, `//?/`)) && strings.EqualFold(p[4:8], `UNC/`) {
		return `\\` + p[8:]
	}
	if len(p) >= 6 && (strings.HasPrefix(p, `\\?\`) || strings.HasPrefix(p, `//?/`)) && isWindowsDrivePrefix(p[4:]) {
		return p[4:]
	}
	return p
}

func isWindowsUNCRaw(p string) bool {
	return strings.HasPrefix(p, `\\`)
}

func isWindowsDrivePrefix(p string) bool {
	return len(p) >= 2 && p[1] == ':' && ((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z'))
}

func isWindowsDriveRootOrAbs(p string, allowBareDrive bool) bool {
	if !isWindowsDrivePrefix(p) {
		return false
	}
	if len(p) == 2 {
		return allowBareDrive
	}
	return p[2] == '\\' || p[2] == '/'
}

func normalizeWinDrivePath(p string, allowBareDrive bool) (string, bool) {
	if !isWindowsDriveRootOrAbs(p, allowBareDrive) {
		return "", false
	}
	drive := strings.ToLower(p[:2])
	rest := ""
	if len(p) > 2 {
		rest = strings.ReplaceAll(p[2:], `\`, "/")
	}
	cleaned := path.Clean("/" + rest)
	return drive + strings.ToLower(cleaned), true
}

func normalizeUNCPath(p string) (string, bool) {
	if !strings.HasPrefix(p, `\\`) && !strings.HasPrefix(p, `//`) {
		return "", false
	}
	norm := strings.ReplaceAll(p[2:], `\`, "/")
	if strings.HasPrefix(norm, "/") {
		return "", false
	}
	parts := strings.SplitN(norm, "/", 3)
	if len(parts) < 2 {
		return "", false
	}
	server := strings.ToLower(strings.TrimSpace(parts[0]))
	share := strings.ToLower(strings.TrimSpace(parts[1]))
	if server == "" || server == "." || server == ".." || share == "" || share == "." || share == ".." {
		return "", false
	}
	var segs []string
	if len(parts) == 3 && parts[2] != "" {
		for seg := range strings.SplitSeq(parts[2], "/") {
			if seg == "" || seg == "." {
				continue
			}
			if seg == ".." {
				if len(segs) == 0 {
					return "", false
				}
				segs = segs[:len(segs)-1]
				continue
			}
			segs = append(segs, strings.ToLower(seg))
		}
	}
	if len(segs) == 0 {
		return "//" + server + "/" + share, true
	}
	return "//" + server + "/" + share + "/" + strings.Join(segs, "/"), true
}

func RecommendedTargetRelease(classMajor int) int {
	switch {
	case classMajor <= 0:
		return 8
	case classMajor <= 49:
		return 5
	case classMajor == 50:
		return 6
	case classMajor == 51:
		return 7
	case classMajor <= 54:
		return 8
	case classMajor <= 60:
		return 11
	case classMajor <= 64:
		return 17
	default:
		return 21
	}
}

type BodyTemplateResult struct {
	ClassName             string
	SimpleName            string
	PackageName           string
	Source                string
	BodyStartLine         int
	BodyLineCount         int
	BodyOriginalStart     int
	BodyOriginalLineCount int
	ExtractedImports      []string
}

type WrapSourceInput struct {
	Mode       string
	Source     string
	Body       string
	Imports    []string
	SourceName string
	ClassName  string
}

type WrapSourceResult struct {
	Mode                  string
	Source                string
	SourceName            string
	ClassName             string
	SimpleName            string
	PackageName           string
	ExtractedImports      []string
	BodyStartLine         int
	BodyLineCount         int
	BodyOriginalStart     int
	BodyOriginalLineCount int
}

type PackedClassEntry struct {
	ClassName string
	Bytes     []byte
}

func isJavaIdentStart(r rune) bool {
	return r == '_' || r == '$' || unicode.IsLetter(r)
}

func isJavaIdentPart(r rune) bool {
	return r == '_' || r == '$' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

func isASCIIJavaIdent(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' || c == '$'
		isDigit := c >= '0' && c <= '9'
		if i == 0 {
			if !isAlpha {
				return false
			}
		} else if !isAlpha && !isDigit {
			return false
		}
	}
	return true
}

func isValidJavaIdent(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if i == 0 {
			if !isJavaIdentStart(r) {
				return false
			}
		} else if !isJavaIdentPart(r) {
			return false
		}
	}
	return true
}

func isValidImportEntry(entry string) bool {
	s := strings.TrimSpace(entry)
	if s == "" {
		return false
	}
	if rest, ok := strings.CutPrefix(s, "static"); ok && rest != "" && (rest[0] == ' ' || rest[0] == '\t' || rest[0] == '\n' || rest[0] == '\r') {
		s = strings.TrimSpace(rest)
	}
	if s == "" {
		return false
	}
	wildcard := false
	if before, ok := strings.CutSuffix(s, ".*"); ok {
		wildcard = true
		s = before
	}
	if s == "" {
		return false
	}
	parts := strings.Split(s, ".")
	if wildcard && len(parts) == 0 {
		return false
	}
	for _, seg := range parts {
		if !isValidJavaIdent(seg) {
			return false
		}
	}
	return true
}

func javaSkipWSAndComments(src string, pos int) int {
	n := len(src)
	if pos == 0 && strings.HasPrefix(src, "\uFEFF") {
		pos += len("\uFEFF")
	}
	for pos < n {
		switch src[pos] {
		case ' ', '\t', '\r', '\n', '\f':
			pos++
			continue
		case '/':
			if pos+1 < n && src[pos+1] == '/' {
				pos += 2
				for pos < n && src[pos] != '\n' {
					pos++
				}
				continue
			}
			if pos+1 < n && src[pos+1] == '*' {
				pos += 2
				for pos+1 < n && (src[pos] != '*' || src[pos+1] != '/') {
					pos++
				}
				if pos+1 < n {
					pos += 2
				} else {
					pos = n
				}
				continue
			}
		}
		break
	}
	return pos
}

func javaSkipStringOrChar(src string, pos int) int {
	n := len(src)
	if pos >= n {
		return pos
	}
	if src[pos] == '"' && pos+2 < n && src[pos+1] == '"' && src[pos+2] == '"' {
		pos += 3
		for pos < n {
			if src[pos] == '\\' && pos+1 < n {
				pos += 2
				continue
			}
			if pos+2 < n && src[pos] == '"' && src[pos+1] == '"' && src[pos+2] == '"' {
				return pos + 3
			}
			pos++
		}
		return n
	}
	quote := src[pos]
	pos++
	for pos < n {
		if src[pos] == '\\' && pos+1 < n {
			pos += 2
			continue
		}
		if src[pos] == quote {
			return pos + 1
		}
		if src[pos] == '\n' {
			return pos + 1
		}
		pos++
	}
	return n
}

func javaReadIdent(src string, pos int) (string, int) {
	if pos >= len(src) {
		return "", pos
	}
	r, sz := utf8.DecodeRuneInString(src[pos:])
	if !isJavaIdentStart(r) {
		return "", pos
	}
	end := pos + sz
	for end < len(src) {
		r, sz = utf8.DecodeRuneInString(src[end:])
		if !isJavaIdentPart(r) {
			break
		}
		end += sz
	}
	return src[pos:end], end
}

func javaSkipAnnotation(src string, pos int) int {
	n := len(src)
	if pos >= n || src[pos] != '@' {
		return pos
	}
	pos = javaSkipWSAndComments(src, pos+1)
	ident, next := javaReadIdent(src, pos)
	if ident == "" {
		return pos
	}
	pos = next
	for {
		p := javaSkipWSAndComments(src, pos)
		if p < n && src[p] == '.' {
			p = javaSkipWSAndComments(src, p+1)
			seg, after := javaReadIdent(src, p)
			if seg == "" {
				break
			}
			pos = after
			continue
		}
		break
	}
	p := javaSkipWSAndComments(src, pos)
	if p < n && src[p] == '(' {
		depth := 1
		p++
		for p < n && depth > 0 {
			p = javaSkipWSAndComments(src, p)
			if p >= n {
				break
			}
			switch src[p] {
			case '"', '\'':
				p = javaSkipStringOrChar(src, p)
			case '(':
				depth++
				p++
			case ')':
				depth--
				p++
			default:
				p++
			}
		}
		return p
	}
	return pos
}

func javaParseImportStatement(src string, pos int) (string, int, error) {
	n := len(src)
	p := javaSkipWSAndComments(src, pos)
	isStatic := false
	tok, afterTok := javaReadIdent(src, p)
	if tok == "static" {
		isStatic = true
		p = javaSkipWSAndComments(src, afterTok)
	}
	var qname strings.Builder
	firstSeg, afterFirst := javaReadIdent(src, p)
	if firstSeg == "" {
		return "", pos, &Error{Code: "invalid_input", Message: "malformed import statement: expected type or package identifier"}
	}
	qname.WriteString(firstSeg)
	p = afterFirst
	for {
		p = javaSkipWSAndComments(src, p)
		if p >= n {
			return "", pos, &Error{Code: "invalid_input", Message: "unterminated import statement (missing ';')"}
		}
		if src[p] == ';' {
			p++
			break
		}
		if src[p] != '.' {
			return "", pos, &Error{Code: "invalid_input", Message: fmt.Sprintf("malformed import statement near %q", qname.String())}
		}
		p = javaSkipWSAndComments(src, p+1)
		if p < n && src[p] == '*' {
			qname.WriteString(".*")
			p = javaSkipWSAndComments(src, p+1)
			if p >= n || src[p] != ';' {
				return "", pos, &Error{Code: "invalid_input", Message: "expected ';' after wildcard import"}
			}
			p++
			break
		}
		seg, afterSeg := javaReadIdent(src, p)
		if seg == "" {
			return "", pos, &Error{Code: "invalid_input", Message: "malformed import statement after '.'"}
		}
		qname.WriteByte('.')
		qname.WriteString(seg)
		p = afterSeg
	}
	entry := qname.String()
	if isStatic {
		entry = "static " + entry
	}
	if !isValidImportEntry(entry) {
		return "", pos, &Error{Code: "invalid_input", Message: fmt.Sprintf("invalid import statement: %q", entry)}
	}
	return entry, p, nil
}

func javaTryParsePackageStatement(src string, pos int) (string, int, bool) {
	n := len(src)
	p := javaSkipWSAndComments(src, pos)
	firstSeg, afterFirst := javaReadIdent(src, p)
	if firstSeg == "" {
		return "", pos, false
	}
	var pkg strings.Builder
	pkg.WriteString(firstSeg)
	p = afterFirst
	for {
		p = javaSkipWSAndComments(src, p)
		if p >= n {
			return "", pos, false
		}
		if src[p] == ';' {
			return pkg.String(), p + 1, true
		}
		if src[p] != '.' {
			return "", pos, false
		}
		p = javaSkipWSAndComments(src, p+1)
		seg, afterSeg := javaReadIdent(src, p)
		if seg == "" {
			return "", pos, false
		}
		pkg.WriteByte('.')
		pkg.WriteString(seg)
		p = afterSeg
	}
}

func normalizeLineEndings(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

func countTextLines(norm string) int {
	if norm == "" {
		return 0
	}
	c := strings.Count(norm, "\n")
	if !strings.HasSuffix(norm, "\n") {
		c++
	}
	return c
}

// ExtractLeadingImports extracts all top-level `import [static] ...;` statements from
// the beginning of a body snippet (skipping leading/interleaved whitespace and comments).
// It returns the normalized import entries, remaining body text, and the 1-based line
// number in the original normalized input where the remaining body begins.
func ExtractLeadingImports(body string) ([]string, string, int, error) {
	norm := normalizeLineEndings(body)
	var hoisted []string
	pos := 0
	lastAfterSemi := -1
	for {
		p := javaSkipWSAndComments(norm, pos)
		tok, afterTok := javaReadIdent(norm, p)
		if tok != "import" {
			break
		}
		entry, afterSemi, err := javaParseImportStatement(norm, afterTok)
		if err != nil {
			return nil, "", 1, err
		}
		hoisted = append(hoisted, entry)
		lastAfterSemi = afterSemi
		pos = afterSemi
	}
	if lastAfterSemi < 0 {
		return nil, norm, 1, nil
	}
	remStart := lastAfterSemi
	for remStart < len(norm) && (norm[remStart] == ' ' || norm[remStart] == '\t') {
		remStart++
	}
	if remStart < len(norm) && norm[remStart] == '\n' {
		remStart++
	}
	bodyOriginalStart := strings.Count(norm[:remStart], "\n") + 1
	return hoisted, norm[remStart:], bodyOriginalStart, nil
}

func detectAutoSourceMode(src string) string {
	n := len(src)
	pos := javaSkipWSAndComments(src, 0)
	if pos >= n {
		return "body"
	}
	if tok, afterTok := javaReadIdent(src, pos); tok == "package" {
		if _, _, ok := javaTryParsePackageStatement(src, afterTok); ok {
			return "class"
		}
	}
	// Skip leading imports (common in complete classes without a package declaration).
	for {
		p := javaSkipWSAndComments(src, pos)
		tok, afterTok := javaReadIdent(src, p)
		if tok != "import" {
			pos = p
			break
		}
		_, afterSemi, err := javaParseImportStatement(src, afterTok)
		if err != nil {
			return "body"
		}
		pos = afterSemi
	}
	// Skip top-level annotations and type modifiers before checking class/interface/enum.
	for {
		pos = javaSkipWSAndComments(src, pos)
		if pos >= n {
			return "body"
		}
		if src[pos] == '@' {
			next := javaSkipAnnotation(src, pos)
			if next == pos {
				return "body"
			}
			pos = next
			continue
		}
		tok, afterTok := javaReadIdent(src, pos)
		switch tok {
		case "public", "final", "abstract", "strictfp":
			pos = afterTok
			continue
		case "class", "interface", "enum":
			namePos := javaSkipWSAndComments(src, afterTok)
			name, _ := javaReadIdent(src, namePos)
			if name != "" {
				return "class"
			}
			return "body"
		default:
			return "body"
		}
	}
}

func inspectTopLevelJavaTypes(src string) (pkgName, publicType, firstType string) {
	n := len(src)
	pos := 0
	braceDepth := 0
	parenDepth := 0
	sawPublic := false
	for pos < n {
		pos = javaSkipWSAndComments(src, pos)
		if pos >= n {
			break
		}
		ch := src[pos]
		switch ch {
		case '"', '\'':
			pos = javaSkipStringOrChar(src, pos)
			if braceDepth == 0 && parenDepth == 0 {
				sawPublic = false
			}
			continue
		case '{':
			braceDepth++
			sawPublic = false
			pos++
			continue
		case '}':
			if braceDepth > 0 {
				braceDepth--
			}
			sawPublic = false
			pos++
			continue
		case '(':
			parenDepth++
			if braceDepth == 0 {
				sawPublic = false
			}
			pos++
			continue
		case ')':
			if parenDepth > 0 {
				parenDepth--
			}
			pos++
			continue
		case ';':
			sawPublic = false
			pos++
			continue
		case '@':
			if braceDepth == 0 && parenDepth == 0 {
				next := javaSkipAnnotation(src, pos)
				if next > pos {
					pos = next
					continue
				}
			}
			pos++
			continue
		}
		if braceDepth == 0 && parenDepth == 0 {
			tok, afterTok := javaReadIdent(src, pos)
			if tok != "" {
				switch tok {
				case "package":
					if pkgName == "" {
						if pkg, afterSemi, ok := javaTryParsePackageStatement(src, afterTok); ok {
							pkgName = pkg
							pos = afterSemi
							sawPublic = false
							continue
						}
					}
					sawPublic = false
					pos = afterTok
					continue
				case "public":
					sawPublic = true
					pos = afterTok
					continue
				case "final", "abstract", "strictfp", "static", "protected", "private":
					pos = afterTok
					continue
				case "class", "interface", "enum":
					namePos := javaSkipWSAndComments(src, afterTok)
					typeName, afterName := javaReadIdent(src, namePos)
					if typeName != "" {
						if firstType == "" {
							firstType = typeName
						}
						if sawPublic && publicType == "" {
							publicType = typeName
						}
						pos = afterName
					} else {
						pos = afterTok
					}
					sawPublic = false
					continue
				default:
					sawPublic = false
					pos = afterTok
					continue
				}
			}
		}
		_, sz := utf8.DecodeRuneInString(src[pos:])
		pos += sz
	}
	return pkgName, publicType, firstType
}

// RewriteSystemStreams lexically rewrites references to System.out / java.lang.System.out
// and System.err / java.lang.System.err to outExpr and errExpr, skipping string literals,
// text blocks, character literals, comments, import statements, and member accesses (.System).
// Line counts are strictly preserved so compiler diagnostics keep exact user_line mappings.
func RewriteSystemStreams(src, outExpr, errExpr string) (string, bool) {
	n := len(src)
	pos := 0
	lastWrite := 0
	prevTokenDot := false
	inImport := false
	changed := false
	var b strings.Builder

	tryMatchField := func(startAfterSystem int) (field string, afterField int, ok bool) {
		p1 := javaSkipWSAndComments(src, startAfterSystem)
		if p1 >= n || src[p1] != '.' {
			return "", startAfterSystem, false
		}
		p2 := javaSkipWSAndComments(src, p1+1)
		f, af := javaReadIdent(src, p2)
		if f != "out" && f != "err" {
			return "", startAfterSystem, false
		}
		return f, af, true
	}

	for pos < n {
		ch := src[pos]
		switch ch {
		case ' ', '\t', '\r', '\n', '\f':
			pos++
			continue
		case '/':
			if pos+1 < n && src[pos+1] == '/' {
				pos += 2
				for pos < n && src[pos] != '\n' {
					pos++
				}
				continue
			}
			if pos+1 < n && src[pos+1] == '*' {
				pos += 2
				for pos+1 < n && (src[pos] != '*' || src[pos+1] != '/') {
					pos++
				}
				if pos+1 < n {
					pos += 2
				} else {
					pos = n
				}
				continue
			}
			prevTokenDot = false
			pos++
			continue
		case '"', '\'':
			pos = javaSkipStringOrChar(src, pos)
			prevTokenDot = false
			continue
		case '.':
			prevTokenDot = true
			pos++
			continue
		case ';':
			prevTokenDot = false
			inImport = false
			pos++
			continue
		}

		tok, afterTok := javaReadIdent(src, pos)
		if tok != "" {
			if tok == "import" && !prevTokenDot {
				inImport = true
				prevTokenDot = false
				pos = afterTok
				continue
			}
			if !inImport && !prevTokenDot {
				if tok == "System" {
					if field, afterField, ok := tryMatchField(afterTok); ok {
						if !changed {
							b.Grow(len(src) + 64)
							changed = true
						}
						b.WriteString(src[lastWrite:pos])
						if field == "out" {
							b.WriteString(outExpr)
						} else {
							b.WriteString(errExpr)
						}
						if nl := strings.Count(src[pos:afterField], "\n"); nl > 0 {
							b.WriteString(strings.Repeat("\n", nl))
						}
						lastWrite = afterField
						pos = afterField
						prevTokenDot = false
						continue
					}
				} else if tok == "java" {
					p1 := javaSkipWSAndComments(src, afterTok)
					if p1 < n && src[p1] == '.' {
						p2 := javaSkipWSAndComments(src, p1+1)
						if seg2, afterSeg2 := javaReadIdent(src, p2); seg2 == "lang" {
							p3 := javaSkipWSAndComments(src, afterSeg2)
							if p3 < n && src[p3] == '.' {
								p4 := javaSkipWSAndComments(src, p3+1)
								if seg3, afterSeg3 := javaReadIdent(src, p4); seg3 == "System" {
									if field, afterField, ok := tryMatchField(afterSeg3); ok {
										if !changed {
											b.Grow(len(src) + 64)
											changed = true
										}
										b.WriteString(src[lastWrite:pos])
										if field == "out" {
											b.WriteString(outExpr)
										} else {
											b.WriteString(errExpr)
										}
										if nl := strings.Count(src[pos:afterField], "\n"); nl > 0 {
											b.WriteString(strings.Repeat("\n", nl))
										}
										lastWrite = afterField
										pos = afterField
										prevTokenDot = false
										continue
									}
								}
							}
						}
					}
				}
			}
			prevTokenDot = false
			pos = afterTok
			continue
		}

		prevTokenDot = false
		_, sz := utf8.DecodeRuneInString(src[pos:])
		pos += sz
	}

	if !changed {
		return src, false
	}
	b.WriteString(src[lastWrite:])
	return b.String(), true
}

func findTopLevelClassClosingBrace(src, preferSimpleName string) (className string, closeIdx int, ok bool) {
	n := len(src)
	pos := 0
	braceDepth := 0
	parenDepth := 0
	sawPublic := false

	type classSpan struct {
		name     string
		closeIdx int
		isPublic bool
	}
	var spans []classSpan

	for pos < n {
		pos = javaSkipWSAndComments(src, pos)
		if pos >= n {
			break
		}
		ch := src[pos]
		switch ch {
		case '"', '\'':
			pos = javaSkipStringOrChar(src, pos)
			if braceDepth == 0 && parenDepth == 0 {
				sawPublic = false
			}
			continue
		case '{':
			braceDepth++
			sawPublic = false
			pos++
			continue
		case '}':
			if braceDepth > 0 {
				braceDepth--
			}
			sawPublic = false
			pos++
			continue
		case '(':
			parenDepth++
			if braceDepth == 0 {
				sawPublic = false
			}
			pos++
			continue
		case ')':
			if parenDepth > 0 {
				parenDepth--
			}
			pos++
			continue
		case ';':
			sawPublic = false
			pos++
			continue
		case '@':
			if braceDepth == 0 && parenDepth == 0 {
				next := javaSkipAnnotation(src, pos)
				if next > pos {
					pos = next
					continue
				}
			}
			pos++
			continue
		}
		if braceDepth == 0 && parenDepth == 0 {
			tok, afterTok := javaReadIdent(src, pos)
			if tok != "" {
				switch tok {
				case "public":
					sawPublic = true
					pos = afterTok
					continue
				case "final", "abstract", "strictfp", "static", "protected", "private":
					pos = afterTok
					continue
				case "class":
					isPub := sawPublic
					sawPublic = false
					namePos := javaSkipWSAndComments(src, afterTok)
					typeName, afterName := javaReadIdent(src, namePos)
					if typeName == "" {
						pos = afterTok
						continue
					}
					// Scan to the class body's opening '{' and find its matching '}'.
					scan := afterName
					for scan < n {
						scan = javaSkipWSAndComments(src, scan)
						if scan >= n {
							break
						}
						if src[scan] == '"' || src[scan] == '\'' {
							scan = javaSkipStringOrChar(src, scan)
							continue
						}
						if src[scan] == '{' {
							break
						}
						if src[scan] == ';' {
							scan = n
							break
						}
						_, sz := utf8.DecodeRuneInString(src[scan:])
						scan += sz
					}
					if scan < n && src[scan] == '{' {
						depth := 1
						scan++
						for scan < n && depth > 0 {
							scan = javaSkipWSAndComments(src, scan)
							if scan >= n {
								break
							}
							switch src[scan] {
							case '"', '\'':
								scan = javaSkipStringOrChar(src, scan)
							case '{':
								depth++
								scan++
							case '}':
								depth--
								if depth == 0 {
									spans = append(spans, classSpan{
										name:     typeName,
										closeIdx: scan,
										isPublic: isPub,
									})
								}
								scan++
							default:
								_, sz := utf8.DecodeRuneInString(src[scan:])
								scan += sz
							}
						}
						pos = scan
						continue
					}
					pos = afterName
					continue
				default:
					sawPublic = false
					pos = afterTok
					continue
				}
			}
		}
		_, sz := utf8.DecodeRuneInString(src[pos:])
		pos += sz
	}

	if preferSimpleName != "" {
		for _, sp := range spans {
			if sp.name == preferSimpleName {
				return sp.name, sp.closeIdx, true
			}
		}
	}
	for _, sp := range spans {
		if sp.isPublic {
			return sp.name, sp.closeIdx, true
		}
	}
	if len(spans) > 0 {
		return spans[0].name, spans[0].closeIdx, true
	}
	return "", -1, false
}

const classStreamCaptureHelperOneLine = `private static final java.lang.InheritableThreadLocal __nooneOutBufTL = new java.lang.InheritableThreadLocal(); private static final java.lang.InheritableThreadLocal __nooneErrBufTL = new java.lang.InheritableThreadLocal(); private static final java.lang.InheritableThreadLocal __nooneOutPsTL = new java.lang.InheritableThreadLocal(); private static final java.lang.InheritableThreadLocal __nooneErrPsTL = new java.lang.InheritableThreadLocal(); public static void __nooneCaptureInit() { java.io.ByteArrayOutputStream ob = new java.io.ByteArrayOutputStream(); java.io.ByteArrayOutputStream eb = new java.io.ByteArrayOutputStream(); __nooneOutBufTL.set(ob); __nooneErrBufTL.set(eb); try { __nooneOutPsTL.set(new java.io.PrintStream(ob, true, "UTF-8")); __nooneErrPsTL.set(new java.io.PrintStream(eb, true, "UTF-8")); } catch (java.io.UnsupportedEncodingException e) { __nooneOutPsTL.set(new java.io.PrintStream(ob, true)); __nooneErrPsTL.set(new java.io.PrintStream(eb, true)); } } public static java.io.PrintStream __nooneOut() { java.io.PrintStream ps = __nooneOutPsTL != null ? (java.io.PrintStream) __nooneOutPsTL.get() : null; return ps != null ? ps : java.lang.System.out; } public static java.io.PrintStream __nooneErr() { java.io.PrintStream ps = __nooneErrPsTL != null ? (java.io.PrintStream) __nooneErrPsTL.get() : null; return ps != null ? ps : java.lang.System.err; } public static java.lang.String __nooneStdout() { java.io.PrintStream ps = __nooneOutPsTL != null ? (java.io.PrintStream) __nooneOutPsTL.get() : null; if (ps != null) ps.flush(); java.io.ByteArrayOutputStream b = __nooneOutBufTL != null ? (java.io.ByteArrayOutputStream) __nooneOutBufTL.get() : null; if (b == null) return ""; try { return b.toString("UTF-8"); } catch (java.io.UnsupportedEncodingException e) { return b.toString(); } } public static java.lang.String __nooneStderr() { java.io.PrintStream ps = __nooneErrPsTL != null ? (java.io.PrintStream) __nooneErrPsTL.get() : null; if (ps != null) ps.flush(); java.io.ByteArrayOutputStream b = __nooneErrBufTL != null ? (java.io.ByteArrayOutputStream) __nooneErrBufTL.get() : null; if (b == null) return ""; try { return b.toString("UTF-8"); } catch (java.io.UnsupportedEncodingException e) { return b.toString(); } } public static void __nooneCaptureClear() { if (__nooneOutBufTL != null) __nooneOutBufTL.remove(); if (__nooneErrBufTL != null) __nooneErrBufTL.remove(); if (__nooneOutPsTL != null) __nooneOutPsTL.remove(); if (__nooneErrPsTL != null) __nooneErrPsTL.remove(); }`

func BuildBodySnippetSource(imports []string, body string) (*BodyTemplateResult, error) {
	if len(body) > MaxSnippetSourceBytes {
		return nil, &Error{Code: "source_too_large", Message: fmt.Sprintf("body exceeds limit of %d bytes", MaxSnippetSourceBytes)}
	}
	normOriginal := normalizeLineEndings(body)
	originalLineCount := countTextLines(normOriginal)

	hoistedImports, remainingBody, bodyOriginalStart, err := ExtractLeadingImports(normOriginal)
	if err != nil {
		return nil, err
	}
	rewrittenBody, _ := RewriteSystemStreams(remainingBody, "__nooneOut", "__nooneErr")

	defaultImports := map[string]struct{}{
		"java.util.LinkedHashMap": {},
		"java.util.Map":           {},
	}
	seenImports := make(map[string]struct{}, len(imports)+len(hoistedImports))
	normImports := make([]string, 0, len(imports)+len(hoistedImports))
	addImport := func(raw string) error {
		line := strings.TrimSpace(raw)
		if line == "" {
			return nil
		}
		line = strings.TrimSpace(strings.TrimSuffix(line, ";"))
		if after, ok := strings.CutPrefix(line, "import "); ok {
			line = strings.TrimSpace(after)
		}
		if !isValidImportEntry(line) {
			return &Error{Code: "invalid_input", Message: fmt.Sprintf("invalid import statement: %q", raw)}
		}
		if _, isDefault := defaultImports[line]; isDefault {
			return nil
		}
		if _, dup := seenImports[line]; dup {
			return nil
		}
		seenImports[line] = struct{}{}
		normImports = append(normImports, line)
		return nil
	}
	for _, raw := range imports {
		if err := addImport(raw); err != nil {
			return nil, err
		}
	}
	for _, raw := range hoistedImports {
		if err := addImport(raw); err != nil {
			return nil, err
		}
	}

	fqcn, err := javaclass.SampleClassName("Task")
	if err != nil {
		return nil, err
	}
	lastDot := strings.LastIndexByte(fqcn, '.')
	pkgName := fqcn[:lastDot]
	simpleName := fqcn[lastDot+1:]

	var buf bytes.Buffer
	fmt.Fprintf(&buf, "package %s;\n", pkgName)
	buf.WriteString("import java.util.LinkedHashMap;\n")
	buf.WriteString("import java.util.Map;\n")
	for _, imp := range normImports {
		fmt.Fprintf(&buf, "import %s;\n", imp)
	}
	fmt.Fprintf(&buf, "public final class %s {\n", simpleName)
	buf.WriteString("    public static String[] args = new String[0];\n")
	buf.WriteString("    public static Map<String, String> params = new LinkedHashMap<String, String>();\n")
	buf.WriteString("    private final java.io.ByteArrayOutputStream __nooneOutBuf = new java.io.ByteArrayOutputStream();\n")
	buf.WriteString("    private final java.io.ByteArrayOutputStream __nooneErrBuf = new java.io.ByteArrayOutputStream();\n")
	buf.WriteString("    public final java.io.PrintStream __nooneOut = __newStream(__nooneOutBuf);\n")
	buf.WriteString("    public final java.io.PrintStream __nooneErr = __newStream(__nooneErrBuf);\n")
	buf.WriteString("    public final java.io.PrintStream out = __nooneOut;\n")
	buf.WriteString("    public final java.io.PrintStream err = __nooneErr;\n")
	buf.WriteString("    private boolean __usedSwFallback;\n")
	buf.WriteString("    private static java.io.PrintStream __newStream(java.io.ByteArrayOutputStream buf) {\n")
	buf.WriteString("        try {\n")
	buf.WriteString("            return new java.io.PrintStream(buf, true, \"UTF-8\");\n")
	buf.WriteString("        } catch (java.io.UnsupportedEncodingException e) {\n")
	buf.WriteString("            return new java.io.PrintStream(buf, true);\n")
	buf.WriteString("        }\n")
	buf.WriteString("    }\n")
	buf.WriteString("    private static String __decodeUtf8(java.io.ByteArrayOutputStream buf) {\n")
	buf.WriteString("        try {\n")
	buf.WriteString("            return buf.toString(\"UTF-8\");\n")
	buf.WriteString("        } catch (java.io.UnsupportedEncodingException e) {\n")
	buf.WriteString("            return buf.toString();\n")
	buf.WriteString("        }\n")
	buf.WriteString("    }\n")
	buf.WriteString("    public void print(Object v) { __nooneOut.print(v); }\n")
	buf.WriteString("    public void println() { __nooneOut.println(); }\n")
	buf.WriteString("    public void println(Object v) { __nooneOut.println(v); }\n")
	buf.WriteString("    public void printf(String fmt, Object... values) { __nooneOut.printf(fmt, values); }\n")
	buf.WriteString("    public String __nooneStdout() { __nooneOut.flush(); return __decodeUtf8(__nooneOutBuf); }\n")
	buf.WriteString("    public String __nooneStderr() { __nooneErr.flush(); return __decodeUtf8(__nooneErrBuf); }\n")
	buf.WriteString("    public String __bufferedOutput() { __nooneOut.flush(); return __usedSwFallback ? \"\" : __decodeUtf8(__nooneOutBuf); }\n")
	buf.WriteString("    private String __eval() throws Throwable {\n")
	buf.WriteString("        if (true) {\n")

	bodyStartLine := strings.Count(buf.String(), "\n") + 1
	if rewrittenBody != "" {
		buf.WriteString(rewrittenBody)
		if !strings.HasSuffix(rewrittenBody, "\n") {
			buf.WriteByte('\n')
		}
	}
	bodyLineCount := countTextLines(rewrittenBody)

	buf.WriteString("        }\n")
	buf.WriteString("        return null;\n")
	buf.WriteString("    }\n")
	buf.WriteString("    public String toString() {\n")
	buf.WriteString("        try {\n")
	buf.WriteString("            __usedSwFallback = false;\n")
	buf.WriteString("            String __ret = __eval();\n")
	buf.WriteString("            __nooneOut.flush();\n")
	buf.WriteString("            __nooneErr.flush();\n")
	buf.WriteString("            if (__ret != null) {\n")
	buf.WriteString("                return __ret;\n")
	buf.WriteString("            }\n")
	buf.WriteString("            __usedSwFallback = true;\n")
	buf.WriteString("            return __decodeUtf8(__nooneOutBuf);\n")
	buf.WriteString("        } catch (Throwable __t) {\n")
	buf.WriteString("            __nooneOut.flush();\n")
	buf.WriteString("            __nooneErr.flush();\n")
	buf.WriteString("            throw new RuntimeException(\"noone.snippet.wrap\", __t);\n")
	buf.WriteString("        }\n")
	buf.WriteString("    }\n")
	buf.WriteString("}\n")

	src := buf.String()
	if len(src) > MaxSnippetSourceBytes {
		return nil, &Error{Code: "source_too_large", Message: fmt.Sprintf("generated snippet source (%d bytes) exceeds limit of %d bytes", len(src), MaxSnippetSourceBytes)}
	}
	return &BodyTemplateResult{
		ClassName:             fqcn,
		SimpleName:            simpleName,
		PackageName:           pkgName,
		Source:                src,
		BodyStartLine:         bodyStartLine,
		BodyLineCount:         bodyLineCount,
		BodyOriginalStart:     bodyOriginalStart,
		BodyOriginalLineCount: originalLineCount,
		ExtractedImports:      normImports,
	}, nil
}

// WrapSource detects or applies the requested snippet mode ("auto"/"" | "body" | "class"),
// hoists leading imports in body mode, and infers package/class/source names in class mode.
func WrapSource(in WrapSourceInput) (*WrapSourceResult, error) {
	mode := strings.ToLower(strings.TrimSpace(in.Mode))
	if mode == "" {
		mode = "auto"
	}
	if mode != "auto" && mode != "body" && mode != "class" {
		return nil, &Error{
			Code:    "invalid_input",
			Message: fmt.Sprintf("unsupported snippet mode %q (expected auto, body, or class)", mode),
		}
	}

	var rawCode string
	switch mode {
	case "body":
		rawCode = in.Body
		if strings.TrimSpace(rawCode) == "" {
			rawCode = in.Source
		}
	case "class":
		rawCode = in.Source
		if strings.TrimSpace(rawCode) == "" {
			rawCode = in.Body
		}
	default: // auto
		rawCode = in.Source
		if strings.TrimSpace(rawCode) == "" {
			rawCode = in.Body
		}
	}

	if strings.TrimSpace(rawCode) == "" {
		msg := "Java source or snippet body is required"
		switch mode {
		case "body":
			msg = "snippet body is required when template is 'body'"
		case "class":
			msg = "Java class source is required when template is 'class'"
		}
		return nil, &Error{Code: "invalid_source", Message: msg}
	}

	effectiveMode := mode
	if effectiveMode == "auto" {
		effectiveMode = detectAutoSourceMode(rawCode)
	}

	if effectiveMode == "body" {
		built, err := BuildBodySnippetSource(in.Imports, rawCode)
		if err != nil {
			return nil, err
		}
		return &WrapSourceResult{
			Mode:                  "body",
			Source:                built.Source,
			SourceName:            built.SimpleName + ".java",
			ClassName:             built.ClassName,
			SimpleName:            built.SimpleName,
			PackageName:           built.PackageName,
			ExtractedImports:      built.ExtractedImports,
			BodyStartLine:         built.BodyStartLine,
			BodyLineCount:         built.BodyLineCount,
			BodyOriginalStart:     built.BodyOriginalStart,
			BodyOriginalLineCount: built.BodyOriginalLineCount,
		}, nil
	}

	if len(rawCode) > MaxSnippetSourceBytes {
		return nil, &Error{Code: "source_too_large", Message: fmt.Sprintf("source size %d bytes exceeds limit of %d bytes", len(rawCode), MaxSnippetSourceBytes)}
	}
	pkgName, publicType, firstType := inspectTopLevelJavaTypes(rawCode)
	primarySimple := publicType
	if primarySimple == "" {
		primarySimple = firstType
	}
	explicitClass := strings.TrimSpace(in.ClassName)
	resolvedSourceName := strings.TrimSpace(in.SourceName)
	if resolvedSourceName == "" {
		switch {
		case explicitClass != "":
			base := explicitClass
			if _, after, ok := strings.CutLast(explicitClass, "."); ok {
				base = after
			}
			if isASCIIJavaIdent(base) {
				resolvedSourceName = base + ".java"
			} else {
				resolvedSourceName = "Snippet.java"
			}
		case isASCIIJavaIdent(primarySimple):
			resolvedSourceName = primarySimple + ".java"
		default:
			resolvedSourceName = "Snippet.java"
		}
	}
	resolvedClassName := explicitClass
	if resolvedClassName == "" {
		base := primarySimple
		if base == "" {
			base = strings.TrimSuffix(resolvedSourceName, ".java")
		}
		if pkgName != "" {
			resolvedClassName = pkgName + "." + base
		} else {
			resolvedClassName = base
		}
	}
	simpleName := resolvedClassName
	if _, after, ok := strings.CutLast(resolvedClassName, "."); ok {
		simpleName = after
	}

	classSrc := rawCode
	if hostClsName, _, ok := findTopLevelClassClosingBrace(classSrc, simpleName); ok && hostClsName != "" {
		qualRef := hostClsName
		if pkgName != "" {
			qualRef = pkgName + "." + hostClsName
		}
		rewritten, changed := RewriteSystemStreams(classSrc, qualRef+".__nooneOut()", qualRef+".__nooneErr()")
		if changed {
			if _, closeIdx, ok2 := findTopLevelClassClosingBrace(rewritten, hostClsName); ok2 && closeIdx >= 0 {
				injected := rewritten[:closeIdx] + " " + classStreamCaptureHelperOneLine + " " + rewritten[closeIdx:]
				if len(injected) <= MaxSnippetSourceBytes {
					classSrc = injected
				}
			}
		}
	}

	return &WrapSourceResult{
		Mode:        "class",
		Source:      classSrc,
		SourceName:  resolvedSourceName,
		ClassName:   resolvedClassName,
		SimpleName:  simpleName,
		PackageName: pkgName,
	}, nil
}

func InferPrimarySourceName(source, explicitClassName string) string {
	if trimmed := strings.TrimSpace(explicitClassName); trimmed != "" {
		if _, after, ok := strings.CutLast(trimmed, "."); ok {
			return after + ".java"
		}
		return trimmed + ".java"
	}
	_, publicType, firstType := inspectTopLevelJavaTypes(source)
	if isASCIIJavaIdent(publicType) {
		return publicType + ".java"
	}
	if isASCIIJavaIdent(firstType) {
		return firstType + ".java"
	}
	return "Snippet.java"
}

func InferDeclaredPackage(source string) string {
	pkgName, _, _ := inspectTopLevelJavaTypes(source)
	return pkgName
}

// PackCompiledClasses encodes multiple compiled JVM classes into the runner binary pack format:
// [u32 count][u16 nameLen][utf8 className][u32 byteLen][bytes]... (big-endian).
func PackCompiledClasses(entries []PackedClassEntry) ([]byte, error) {
	if len(entries) == 0 {
		return nil, &Error{Code: "invalid_argument", Message: "at least one class entry is required for extra_classes_pack"}
	}
	total := 4
	for _, e := range entries {
		name := strings.TrimSpace(e.ClassName)
		if name == "" {
			return nil, &Error{Code: "invalid_argument", Message: "packed class entry missing class_name"}
		}
		if len(name) > 0xffff {
			return nil, &Error{Code: "invalid_argument", Message: "packed class name exceeds uint16 length limit"}
		}
		if len(e.Bytes) == 0 {
			return nil, &Error{Code: "invalid_class_bytes", Message: "packed class entry has empty bytes: " + name}
		}
		total += 2 + len(name) + 4 + len(e.Bytes)
	}
	out := make([]byte, 0, total)
	out = binary.BigEndian.AppendUint32(out, uint32(len(entries)))
	for _, e := range entries {
		name := strings.TrimSpace(e.ClassName)
		out = binary.BigEndian.AppendUint16(out, uint16(len(name)))
		out = append(out, name...)
		out = binary.BigEndian.AppendUint32(out, uint32(len(e.Bytes)))
		out = append(out, e.Bytes...)
	}
	return out, nil
}

// UnpackCompiledClasses decodes the runner binary pack format back into class entries.
func UnpackCompiledClasses(pack []byte) ([]PackedClassEntry, error) {
	if len(pack) < 4 {
		return nil, &Error{Code: "invalid_argument", Message: "truncated extra_classes_pack header"}
	}
	count := int(binary.BigEndian.Uint32(pack[0:4]))
	pos := 4
	entries := make([]PackedClassEntry, 0, min(count, 64))
	for i := range count {
		if pos+2 > len(pack) {
			return nil, &Error{Code: "invalid_argument", Message: fmt.Sprintf("truncated extra_classes_pack name length at entry %d", i)}
		}
		nameLen := int(binary.BigEndian.Uint16(pack[pos : pos+2]))
		pos += 2
		if nameLen == 0 || pos+nameLen > len(pack) {
			return nil, &Error{Code: "invalid_argument", Message: fmt.Sprintf("invalid extra_classes_pack name length at entry %d", i)}
		}
		name := string(pack[pos : pos+nameLen])
		pos += nameLen
		if pos+4 > len(pack) {
			return nil, &Error{Code: "invalid_argument", Message: fmt.Sprintf("truncated extra_classes_pack byte length at entry %d", i)}
		}
		byteLen := int(binary.BigEndian.Uint32(pack[pos : pos+4]))
		pos += 4
		if byteLen == 0 || pos+byteLen > len(pack) {
			return nil, &Error{Code: "invalid_class_bytes", Message: fmt.Sprintf("invalid extra_classes_pack class byte length at entry %d", i)}
		}
		clsBytes := make([]byte, byteLen)
		copy(clsBytes, pack[pos:pos+byteLen])
		pos += byteLen
		entries = append(entries, PackedClassEntry{
			ClassName: strings.ReplaceAll(name, "/", "."),
			Bytes:     clsBytes,
		})
	}
	if pos != len(pack) {
		return nil, &Error{Code: "invalid_argument", Message: "trailing bytes in extra_classes_pack"}
	}
	return entries, nil
}
