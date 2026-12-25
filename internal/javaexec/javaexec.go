package javaexec

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"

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

	MaxBytecodeInlineBytes   = 512 * 1024
	MaxBytecodeTotalBytes    = 2 * 1024 * 1024
	BytecodeChunkBytes       = 256 * 1024
	MaxSnippetSourceBytes    = 64 * 1024
	MaxSnippetClasses        = 16
	MaxSnippetArtifactBytes  = 256 * 1024
	DefaultSnippetTimeoutMS  = 10000
	MaxSnippetTimeoutMS      = 60000
	MaxJARInlineBytes        = 256 * 1024
	MaxJARMemoryBytes        = 16 * 1024 * 1024
	MaxJARDiskBytes          = 128 * 1024 * 1024
	JARChunkBytes            = 256 * 1024
	MaxJNASingleAllocBytes   = 16 * 1024 * 1024
	MaxJNATotalAllocBytes    = 64 * 1024 * 1024
	MaxNativeInlineBytes     = 256 * 1024
	MaxNativeFileBytes       = 16 * 1024 * 1024
	DefaultHelperTimeoutMS   = 10000
	MaxHelperTimeoutMS       = 60000
	MaxResponseBudgetBytes   = 160 * 1024
	DefaultBytecodeTimeoutMS = 30000
	MaxExecTimeoutMS         = 180000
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

var reImportEntry = regexp.MustCompile(`^(?:static\s+)?[A-Za-z_$][A-Za-z0-9_$]*(?:\.[A-Za-z_$][A-Za-z0-9_$]*)*(?:\.\*)?$`)

type BodyTemplateResult struct {
	ClassName     string
	SimpleName    string
	PackageName   string
	Source        string
	BodyStartLine int
	BodyLineCount int
}

func BuildBodySnippetSource(imports []string, body string) (*BodyTemplateResult, error) {
	if len(body) > MaxSnippetSourceBytes {
		return nil, &Error{Code: "source_too_large", Message: fmt.Sprintf("body exceeds limit of %d bytes", MaxSnippetSourceBytes)}
	}
	normImports := make([]string, 0, len(imports))
	for _, raw := range imports {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		line = strings.TrimSpace(strings.TrimSuffix(line, ";"))
		if after, ok := strings.CutPrefix(line, "import "); ok {
			line = strings.TrimSpace(after)
		}
		if !reImportEntry.MatchString(line) {
			return nil, &Error{Code: "invalid_input", Message: fmt.Sprintf("invalid import statement: %q", raw)}
		}
		normImports = append(normImports, line)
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
	buf.WriteString("import java.io.PrintWriter;\n")
	buf.WriteString("import java.io.StringWriter;\n")
	buf.WriteString("import java.util.LinkedHashMap;\n")
	buf.WriteString("import java.util.Map;\n")
	for _, imp := range normImports {
		fmt.Fprintf(&buf, "import %s;\n", imp)
	}
	fmt.Fprintf(&buf, "public final class %s {\n", simpleName)
	buf.WriteString("    public static String[] args = new String[0];\n")
	buf.WriteString("    public static Map<String, String> params = new LinkedHashMap<String, String>();\n")
	buf.WriteString("    private final StringWriter __sw = new StringWriter();\n")
	buf.WriteString("    public final PrintWriter out = new PrintWriter(__sw, true);\n")
	buf.WriteString("    private boolean __usedSwFallback;\n")
	buf.WriteString("    public void print(Object v) { out.print(v); }\n")
	buf.WriteString("    public void println() { out.println(); }\n")
	buf.WriteString("    public void println(Object v) { out.println(v); }\n")
	buf.WriteString("    public void printf(String fmt, Object... values) { out.printf(fmt, values); }\n")
	buf.WriteString("    public String __bufferedOutput() { out.flush(); return __usedSwFallback ? \"\" : __sw.toString(); }\n")
	buf.WriteString("    private String __eval() throws Throwable {\n")
	buf.WriteString("        if (true) {\n")

	bodyStartLine := strings.Count(buf.String(), "\n") + 1
	normBody := strings.ReplaceAll(body, "\r\n", "\n")
	normBody = strings.ReplaceAll(normBody, "\r", "\n")
	if normBody != "" {
		buf.WriteString(normBody)
		if !strings.HasSuffix(normBody, "\n") {
			buf.WriteByte('\n')
		}
	}
	bodyLineCount := strings.Count(normBody, "\n")
	if normBody != "" && !strings.HasSuffix(normBody, "\n") {
		bodyLineCount++
	}

	buf.WriteString("        }\n")
	buf.WriteString("        return null;\n")
	buf.WriteString("    }\n")
	buf.WriteString("    public String toString() {\n")
	buf.WriteString("        try {\n")
	buf.WriteString("            __usedSwFallback = false;\n")
	buf.WriteString("            String __ret = __eval();\n")
	buf.WriteString("            out.flush();\n")
	buf.WriteString("            if (__ret != null) {\n")
	buf.WriteString("                return __ret;\n")
	buf.WriteString("            }\n")
	buf.WriteString("            __usedSwFallback = true;\n")
	buf.WriteString("            return __sw.toString();\n")
	buf.WriteString("        } catch (Throwable __t) {\n")
	buf.WriteString("            throw new RuntimeException(\"noone.snippet.wrap\", __t);\n")
	buf.WriteString("        }\n")
	buf.WriteString("    }\n")
	buf.WriteString("}\n")

	src := buf.String()
	if len(src) > MaxSnippetSourceBytes {
		return nil, &Error{Code: "source_too_large", Message: fmt.Sprintf("generated snippet source (%d bytes) exceeds limit of %d bytes", len(src), MaxSnippetSourceBytes)}
	}
	return &BodyTemplateResult{
		ClassName:     fqcn,
		SimpleName:    simpleName,
		PackageName:   pkgName,
		Source:        src,
		BodyStartLine: bodyStartLine,
		BodyLineCount: bodyLineCount,
	}, nil
}

var rePublicType = regexp.MustCompile(`(?m)\bpublic\s+(?:final\s+|abstract\s+)?(?:class|interface|enum)\s+([A-Za-z_$][A-Za-z0-9_$]*)`)
var reAnyType = regexp.MustCompile(`(?m)\b(?:class|interface|enum)\s+([A-Za-z_$][A-Za-z0-9_$]*)`)
var rePackage = regexp.MustCompile(`(?m)^\s*package\s+([A-Za-z_$][A-Za-z0-9_$.]*)\s*;`)

func InferPrimarySourceName(source, explicitClassName string) string {
	if trimmed := strings.TrimSpace(explicitClassName); trimmed != "" {
		if _, after, ok := strings.CutLast(trimmed, "."); ok {
			return after + ".java"
		}
		return trimmed + ".java"
	}
	if m := rePublicType.FindStringSubmatch(source); len(m) == 2 {
		return m[1] + ".java"
	}
	if m := reAnyType.FindStringSubmatch(source); len(m) == 2 {
		return m[1] + ".java"
	}
	return "Snippet.java"
}

func InferDeclaredPackage(source string) string {
	if m := rePackage.FindStringSubmatch(source); len(m) == 2 {
		return m[1]
	}
	return ""
}
