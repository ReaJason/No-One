package dotnetexec

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"noone/internal/assets"
	"noone/internal/fsmanager"
)

const (
	AssemblyPluginID     = assets.PluginIDDotNetAssembly
	SnippetPluginID      = assets.PluginIDDotNetSnippet
	InteropPluginID      = assets.PluginIDDotNetInterop
	BundlePluginID       = assets.PluginIDDotNetBundle
	NativeLoaderPluginID = assets.PluginIDDotNetNativeLoader
	NativeHelperPluginID = assets.PluginIDDotNetNativeHelper

	PluginVersion = "1.0.0"

	PanelAssembly = "assembly"
	PanelSnippet  = "snippet"
	PanelInterop  = "interop"
	PanelBundle   = "bundle"
	PanelNative   = "native"

	ParentTargetDefault = "target_default"
	ParentBCLOnly       = "bcl_only"
	ParentBundle        = "bundle"

	MaxInlineAssemblyBytes = 512 * 1024
	MaxAssemblyBytes       = 16 * 1024 * 1024
	MaxInlineBundleBytes   = 256 * 1024
	MaxBundleBytes         = 16 * 1024 * 1024
	MaxRoslynPackBytes     = 64 * 1024 * 1024

	DefaultExecTimeoutMS           uint32 = 30000
	MaxExecTimeoutMS               uint32 = 180000
	DefaultCompileTimeoutMS        uint32 = 30000
	MaxCompileTimeoutMS            uint32 = 120000
	DefaultSnippetCompileTimeoutMS uint32 = 10000
	MaxSnippetCompileTimeoutMS     uint32 = 30000
	DefaultSnippetExecTimeoutMS    uint32 = 10000
	MaxSnippetExecTimeoutMS        uint32 = 60000
)

type Error struct {
	Code    string
	Message string
}

func NewError(code, message string) *Error {
	return &Error{Code: strings.TrimSpace(code), Message: strings.TrimSpace(message)}
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Code == "" {
		return e.Message
	}
	if e.Message == "" {
		return e.Code
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func (e *Error) ErrorCode() string {
	if e == nil || strings.TrimSpace(e.Code) == "" {
		return "dotnet_exec_failed"
	}
	return e.Code
}

func IsInternalPluginID(pluginID string) bool {
	return strings.TrimSpace(pluginID) == NativeHelperPluginID
}

type ParentSpec struct {
	Kind      string   `json:"kind,omitempty"`
	BundleID  string   `json:"bundle_id,omitempty"`
	BundleIDs []string `json:"bundle_ids,omitempty"`
}

func NormalizeParentSpec(spec *ParentSpec, flatKind, flatBundleID string, flatBundleIDs []string) (ParentSpec, error) {
	var out ParentSpec
	if spec != nil {
		out.Kind = strings.TrimSpace(spec.Kind)
		out.BundleID = strings.TrimSpace(spec.BundleID)
		out.BundleIDs = append(out.BundleIDs, spec.BundleIDs...)
	}
	if out.Kind == "" {
		out.Kind = strings.TrimSpace(flatKind)
	}
	if out.BundleID == "" {
		out.BundleID = strings.TrimSpace(flatBundleID)
	}
	if len(out.BundleIDs) == 0 && len(flatBundleIDs) > 0 {
		out.BundleIDs = append(out.BundleIDs, flatBundleIDs...)
	}

	kind := strings.ToLower(strings.TrimSpace(out.Kind))
	if kind == "" {
		kind = ParentTargetDefault
	}
	switch kind {
	case ParentTargetDefault, ParentBCLOnly:
		return ParentSpec{Kind: kind}, nil
	case ParentBundle:
		seen := make(map[string]struct{})
		var merged []string
		addID := func(raw string) {
			for part := range strings.SplitSeq(raw, ",") {
				id := strings.TrimSpace(part)
				if id == "" {
					continue
				}
				if _, ok := seen[id]; ok {
					continue
				}
				seen[id] = struct{}{}
				merged = append(merged, id)
			}
		}
		if out.BundleID != "" {
			addID(out.BundleID)
		}
		for _, id := range out.BundleIDs {
			addID(id)
		}
		if len(merged) == 0 {
			return ParentSpec{}, NewError("invalid_input", "parent.bundle_id or parent.bundle_ids is required when parent.kind is 'bundle'")
		}
		res := ParentSpec{
			Kind:      ParentBundle,
			BundleID:  merged[0],
			BundleIDs: merged,
		}
		return res, nil
	default:
		return ParentSpec{}, NewError("invalid_input", fmt.Sprintf("unsupported parent.kind %q: must be target_default, bcl_only, or bundle", out.Kind))
	}
}

func (p ParentSpec) ToWireMap() map[string]any {
	kind := p.Kind
	if kind == "" {
		kind = ParentTargetDefault
	}
	m := map[string]any{"kind": kind}
	if p.BundleID != "" {
		m["bundle_id"] = p.BundleID
	}
	if len(p.BundleIDs) > 0 {
		m["bundle_ids"] = p.BundleIDs
	}
	return m
}

func DecodePayload(b64, hexStr string, maxBytes int) ([]byte, error) {
	b64 = strings.TrimSpace(b64)
	hexStr = strings.TrimSpace(hexStr)
	if b64 != "" && hexStr != "" {
		return nil, NewError("invalid_input", "provide either payload_base64 or payload_hex, not both")
	}
	if b64 == "" && hexStr == "" {
		return nil, NewError("invalid_input", "payload_base64 or payload_hex is required")
	}
	var raw []byte
	var err error
	if b64 != "" {
		clean := strings.Map(func(r rune) rune {
			if r == '\r' || r == '\n' || r == ' ' || r == '\t' {
				return -1
			}
			return r
		}, b64)
		raw, err = base64.StdEncoding.DecodeString(clean)
		if err != nil {
			raw, err = base64.RawStdEncoding.DecodeString(clean)
		}
		if err != nil {
			return nil, NewError("invalid_input", fmt.Sprintf("invalid base64 payload: %v", err))
		}
	} else {
		clean := strings.TrimPrefix(strings.TrimPrefix(hexStr, "0x"), "0X")
		clean = strings.Map(func(r rune) rune {
			if r == '\r' || r == '\n' || r == ' ' || r == '\t' {
				return -1
			}
			return r
		}, clean)
		raw, err = hex.DecodeString(clean)
		if err != nil {
			return nil, NewError("invalid_input", fmt.Sprintf("invalid hex payload: %v", err))
		}
	}
	if len(raw) == 0 {
		return nil, NewError("invalid_input", "decoded payload is empty")
	}
	if maxBytes > 0 && len(raw) > maxBytes {
		return nil, NewError("invalid_input", fmt.Sprintf("payload size %d bytes exceeds limit of %d bytes", len(raw), maxBytes))
	}
	return raw, nil
}

func SHA256Hex(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func InteropLibraryNeedsAllowedRoots(rawLib string) bool {
	trimmed := strings.TrimSpace(rawLib)
	if trimmed == "" {
		return false
	}
	return strings.ContainsAny(trimmed, `/\:`) || strings.Contains(trimmed, "..")
}

func CheckAllowedRoots(path string, allowedRoots []string) error {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return NewError("invalid_input", "path is required")
	}
	if len(allowedRoots) == 0 {
		return nil
	}
	if err := fsmanager.CheckAllowedRoots(trimmed, allowedRoots); err != nil {
		return NewError("path_not_allowed", fmt.Sprintf("path outside allowed_roots: %v", err))
	}
	return nil
}

func NormalizeImports(imports []string) ([]string, error) {
	seen := make(map[string]struct{})
	out := make([]string, 0, len(imports))
	for _, raw := range imports {
		imp := strings.TrimSpace(raw)
		if imp == "" {
			continue
		}
		if strings.ContainsAny(imp, "\r\n") {
			return nil, NewError("invalid_input", fmt.Sprintf("invalid import line %q", imp))
		}
		if after, ok := strings.CutPrefix(imp, "using "); ok {
			imp = strings.TrimSpace(after)
		}
		imp = strings.TrimSpace(strings.TrimSuffix(imp, ";"))
		if imp == "" || strings.Contains(imp, ";") {
			return nil, NewError("invalid_input", fmt.Sprintf("invalid import namespace %q", raw))
		}
		if _, ok := seen[imp]; ok {
			continue
		}
		seen[imp] = struct{}{}
		out = append(out, imp)
	}
	return out, nil
}

func ClampExecTimeoutMS(ms uint32) uint32 {
	if ms == 0 {
		return DefaultExecTimeoutMS
	}
	if ms > MaxExecTimeoutMS {
		return MaxExecTimeoutMS
	}
	return ms
}

func ClampCompileTimeoutMS(ms uint32) uint32 {
	if ms == 0 {
		return DefaultCompileTimeoutMS
	}
	if ms > MaxCompileTimeoutMS {
		return MaxCompileTimeoutMS
	}
	return ms
}

func ClampSnippetCompileTimeoutMS(ms uint32) uint32 {
	if ms == 0 {
		return DefaultSnippetCompileTimeoutMS
	}
	if ms > MaxSnippetCompileTimeoutMS {
		return MaxSnippetCompileTimeoutMS
	}
	return ms
}

func ClampSnippetExecTimeoutMS(ms uint32) uint32 {
	if ms == 0 {
		return DefaultSnippetExecTimeoutMS
	}
	if ms > MaxSnippetExecTimeoutMS {
		return MaxSnippetExecTimeoutMS
	}
	return ms
}

func SanitizeArtifactFilename(name string) string {
	base := filepath.Base(strings.TrimSpace(name))
	if base == "" || base == "." || base == ".." || base == "/" || base == "\\" {
		return "snippet-assembly.dll"
	}
	var b strings.Builder
	for _, r := range base {
		switch {
		case r >= 'a' && r <= 'z',
			r >= 'A' && r <= 'Z',
			r >= '0' && r <= '9',
			r == '.', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "._")
	if out == "" {
		return "snippet-assembly.dll"
	}
	if !strings.Contains(out, ".") {
		out += ".dll"
	}
	return out
}

func ParseBoolString(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func ParseIntString(v string) int {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return 0
	}
	return n
}

func ParseInt64String(v string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil {
		return 0
	}
	return n
}
