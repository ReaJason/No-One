package diag

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

var (
	reANSIEscape = regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]`)
	reCapHashHex = regexp.MustCompile(`^[0-9a-f]{16}$`)
	reDigits     = regexp.MustCompile(`\d+`)
	reMemTotal   = regexp.MustCompile(`(?m)^MemTotal:\s+(\d+)\s+kB`)
	reMemAvail   = regexp.MustCompile(`(?m)^MemAvailable:\s+(\d+)\s+kB`)
)

var validLanguages = map[string]bool{
	"java": true, "dotnet": true, "php": true, "nodejs": true, "asp": true, "python": true,
}

var validOSFamilies = map[string]bool{
	"linux": true, "windows": true, "darwin": true, "bsd": true, "unknown": true,
}

var validStagingModes = map[string]bool{
	"memory": true, "shared_memory": true, "stageless": true,
}

// SanitizeControlChars strips ANSI escape sequences and NUL/C0 control bytes from telemetry strings.
func SanitizeControlChars(s string, preserveNewline bool) string {
	s = reANSIEscape.ReplaceAllString(s, "")
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == 0 {
			continue
		}
		if c < 0x20 && c != '\t' && (!preserveNewline || (c != '\n' && c != '\r')) {
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

func sanitizePtr(p *string) {
	if p != nil {
		*p = SanitizeControlChars(*p, false)
	}
}

func sanitizeSlice(ss []string) {
	for i := range ss {
		ss[i] = SanitizeControlChars(ss[i], false)
	}
}

// SanitizeSnapshot strips control characters from a snapshot.
func SanitizeSnapshot(snap *SysInfoSnapshot) {
	if snap == nil {
		return
	}
	snap.Meta.SampleID = SanitizeControlChars(snap.Meta.SampleID, false)
	sanitizeSlice(snap.Meta.ProbeWarnings)

	snap.Identity.InstanceFingerprint = SanitizeControlChars(snap.Identity.InstanceFingerprint, false)
	sanitizePtr(snap.Identity.HostInstanceID)
	sanitizePtr(snap.Identity.WorkerID)

	snap.Runtime.LanguageVersion = SanitizeControlChars(snap.Runtime.LanguageVersion, false)
	sanitizePtr(snap.Runtime.Implementation)
	sanitizePtr(snap.Runtime.Vendor)
	snap.Runtime.Framework = SanitizeControlChars(snap.Runtime.Framework, false)
	sanitizePtr(snap.Runtime.Container)
	snap.Runtime.SAPIOrHost = SanitizeControlChars(snap.Runtime.SAPIOrHost, false)
	sanitizePtr(snap.Runtime.Charset)
	sanitizePtr(snap.Runtime.Timezone)
	sanitizeSlice(snap.Runtime.ConfigPaths)

	if snap.Runtime.Details != nil && snap.Runtime.Details.JVM != nil {
		sanitizePtr(snap.Runtime.Details.JVM.ContainerVariant)
		sanitizePtr(snap.Runtime.Details.JVM.GrpcVersion)
		sanitizePtr(snap.Runtime.Details.JVM.SCGVersion)
		sanitizePtr(snap.Runtime.Details.JVM.XXLJobVersion)
		sanitizePtr(snap.Runtime.Details.JVM.QuartzVersion)
		sanitizeSlice(snap.Runtime.Details.JVM.InputArgs)
	}

	snap.Host.Hostname = SanitizeControlChars(snap.Host.Hostname, false)
	sanitizePtr(snap.Host.OSName)
	sanitizePtr(snap.Host.OSVersion)
	sanitizePtr(snap.Host.KernelVersion)
	sanitizePtr(snap.Host.OSArch)
	sanitizePtr(snap.Host.PEArch)
	sanitizePtr(snap.Host.LibcFamily)

	if snap.Process != nil {
		sanitizePtr(snap.Process.User)
		sanitizePtr(snap.Process.Group)
	}
	if snap.Container != nil {
		sanitizePtr(snap.Container.ContainerID)
		sanitizePtr(snap.Container.K8sNamespace)
		sanitizePtr(snap.Container.K8sPodName)
	}
	if snap.Filesystem != nil {
		snap.Filesystem.PathSeparator = SanitizeControlChars(snap.Filesystem.PathSeparator, false)
		snap.Filesystem.LineSeparator = SanitizeControlChars(snap.Filesystem.LineSeparator, true)
		sanitizePtr(snap.Filesystem.WorkingDir)
		sanitizePtr(snap.Filesystem.AppRoot)
		sanitizePtr(snap.Filesystem.TempDir)
		sanitizePtr(snap.Filesystem.OpenBasedir)
		sanitizeSlice(snap.Filesystem.KnownLogDirs)
		sanitizeSlice(snap.Filesystem.FileRoots)
		for i := range snap.Filesystem.Mounts {
			snap.Filesystem.Mounts[i].Path = SanitizeControlChars(snap.Filesystem.Mounts[i].Path, false)
		}
	}
	if snap.Network != nil {
		sanitizeSlice(snap.Network.LocalIPs)
		sanitizePtr(snap.Network.HTTPServerSoftware)
		sanitizePtr(snap.Network.HTTPProtocol)
		sanitizeSlice(snap.Network.ProxyHeaderNames)
		sanitizeSlice(snap.Network.AffinityCookieNames)
		snap.Network.OutboundProxy = nil
		for i := range snap.Network.Interfaces {
			snap.Network.Interfaces[i].Name = SanitizeControlChars(snap.Network.Interfaces[i].Name, false)
			sanitizeSlice(snap.Network.Interfaces[i].IPs)
		}
	}
	if snap.Extensions != nil {
		sanitizeSlice(snap.Extensions.DBDrivers)
		sanitizeSlice(snap.Extensions.WebFrameworks)
		sanitizeSlice(snap.Extensions.DisabledFunctions)
		sanitizeSlice(snap.Extensions.Modules)
	}
	if len(snap.Env) > 0 {
		cleaned := make(map[string]string, len(snap.Env))
		for k, v := range snap.Env {
			ck := SanitizeControlChars(k, false)
			if ck == "" {
				continue
			}
			cleaned[ck] = SanitizeControlChars(v, false)
		}
		snap.Env = cleaned
	}
	if len(snap.Properties) > 0 {
		cleaned := make(map[string]string, len(snap.Properties))
		for k, v := range snap.Properties {
			ck := SanitizeControlChars(k, false)
			if ck == "" {
				continue
			}
			cleaned[ck] = SanitizeControlChars(v, ck == "line.separator")
		}
		snap.Properties = cleaned
	}
	if snap.SecurityContext != nil {
		sanitizeSlice(snap.SecurityContext.SandboxRestrictions)
		snap.SecurityContext.TokenPrivileges = normalizeTokenPrivilegeList(snap.SecurityContext.TokenPrivileges)
		sanitizePtr(snap.SecurityContext.IntegrityLevel)
		for k, v := range snap.SecurityContext.SuggestedEnvHints {
			switch k {
			case "runtime_env", "k8s_namespace":
				snap.SecurityContext.SuggestedEnvHints[k] = SanitizeControlChars(v, false)
			default:
				delete(snap.SecurityContext.SuggestedEnvHints, k)
			}
		}
	}
}

// ComputeCapabilitiesHash derives a deterministic 16-hex-char fingerprint for capability drift detection.
func ComputeCapabilitiesHash(c Capabilities) string {
	crypto := dedupSort(c.CryptoNative)
	canonical := fmt.Sprintf("mode=%s|res=%t|col=%t|nb=%t|stg=%s|cache=%s|ws=%t|h2=%t|h2t=%t|chunk=%t|http=%t|tcp=%t|dns=%t|exec=%t|fsr=%t|fsw=%t|crypto=%s",
		c.ConnectionMode, c.MemoryResident, c.CollectiblePluginLoader, c.NonBlockingOnly,
		c.StagingMode, c.LocalCacheStore, c.WebSocketUpgrade, c.HTTP2Supported, c.HTTP2Trailers,
		c.DownstreamChunkedStreaming, c.OutboundHTTP, c.OutboundTCP, c.DNSResolve,
		c.ExecSubprocess, c.FSRead, c.FSWriteTemp, strings.Join(crypto, ","))
	sum := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(sum[:8])
}

// ParseAndValidateSysInfo parses raw diag.sys_info plugin JSON, runs Go-side normalization & computation, and validates invariants.
func ParseAndValidateSysInfo(resultKV map[string][]byte, opts ...ParseDiagOptions) (*DiagResult, error) {
	raw := resultKV["data"]
	if len(raw) == 0 {
		return nil, errors.New("diag: empty data payload")
	}
	var snap SysInfoSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return nil, fmt.Errorf("diag: invalid JSON payload: %w", err)
	}
	applyTopLevelWindowsProbeFields(raw, &snap)
	var opt ParseDiagOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	NormalizeSnapshot(&snap, opt)
	if err := ValidateSysInfo(&snap); err != nil {
		return nil, err
	}
	return &DiagResult{
		SchemaVersion:    snap.SchemaVersion,
		CapabilitiesHash: snap.Capabilities.CapabilitiesHash,
		Snapshot:         &snap,
	}, nil
}

func applyTopLevelWindowsProbeFields(raw []byte, snap *SysInfoSnapshot) {
	if snap == nil || len(raw) == 0 {
		return
	}
	var aux struct {
		OSBuild              *int            `json:"os_build,omitempty"`
		OSArch               *string         `json:"os_arch,omitempty"`
		PEArch               *string         `json:"pe_arch,omitempty"`
		TokenPrivileges      json.RawMessage `json:"token_privileges,omitempty"`
		TokenPrivilegesKnown *bool           `json:"token_privileges_known,omitempty"`
		IntegrityLevel       *string         `json:"integrity_level,omitempty"`
	}
	if err := json.Unmarshal(raw, &aux); err != nil {
		return
	}
	if aux.OSBuild != nil && *aux.OSBuild > 0 && (snap.Host.OSBuild == nil || *snap.Host.OSBuild <= 0) {
		snap.Host.OSBuild = aux.OSBuild
	}
	if aux.OSArch != nil && strings.TrimSpace(*aux.OSArch) != "" && snap.Host.OSArch == nil {
		snap.Host.OSArch = aux.OSArch
	}
	if aux.PEArch != nil && strings.TrimSpace(*aux.PEArch) != "" && snap.Host.PEArch == nil {
		snap.Host.PEArch = aux.PEArch
	}
	if len(aux.TokenPrivileges) > 0 || aux.TokenPrivilegesKnown != nil || aux.IntegrityLevel != nil {
		if snap.SecurityContext == nil {
			snap.SecurityContext = &SecurityContext{}
		}
		if len(aux.TokenPrivileges) > 0 && len(snap.SecurityContext.TokenPrivileges) == 0 {
			var arr []string
			if err := json.Unmarshal(aux.TokenPrivileges, &arr); err == nil {
				snap.SecurityContext.TokenPrivileges = arr
			} else {
				var s string
				if err := json.Unmarshal(aux.TokenPrivileges, &s); err == nil && strings.TrimSpace(s) != "" {
					snap.SecurityContext.TokenPrivileges = []string{s}
				}
			}
		}
		if aux.TokenPrivilegesKnown != nil && *aux.TokenPrivilegesKnown {
			snap.SecurityContext.TokenPrivilegesKnown = true
		}
		if aux.IntegrityLevel != nil && strings.TrimSpace(*aux.IntegrityLevel) != "" && snap.SecurityContext.IntegrityLevel == nil {
			snap.SecurityContext.IntegrityLevel = aux.IntegrityLevel
		}
	}
}

// ValidateSysInfo enforces mandatory cross-language schema invariants.
func ValidateSysInfo(s *SysInfoSnapshot) error {
	if s.SchemaVersion != DiagSchemaVersion {
		return fmt.Errorf("diag: schema_version %q != %q", s.SchemaVersion, DiagSchemaVersion)
	}
	if s.Meta.SampleID == "" {
		return errors.New("diag: missing meta.sample_id")
	}
	if s.Meta.PluginID != DiagPluginID {
		return fmt.Errorf("diag: unexpected plugin_id %q", s.Meta.PluginID)
	}
	if s.Identity.InstanceFingerprint == "" {
		return errors.New("diag: missing identity.instance_fingerprint")
	}
	if !validLanguages[s.Runtime.Language] {
		return fmt.Errorf("diag: invalid runtime.language %q", s.Runtime.Language)
	}
	if s.Runtime.Major < 1 || s.Runtime.Major > 1000 {
		return fmt.Errorf("diag: invalid runtime.major %d", s.Runtime.Major)
	}
	if !validOSFamilies[s.Host.OSFamily] {
		return fmt.Errorf("diag: invalid host.os_family %q", s.Host.OSFamily)
	}
	if s.Host.Arch == "" {
		return errors.New("diag: missing host.arch")
	}
	if !reCapHashHex.MatchString(s.Capabilities.CapabilitiesHash) {
		return fmt.Errorf("diag: invalid capabilities.capabilities_hash %q", s.Capabilities.CapabilitiesHash)
	}
	if !validStagingModes[s.Capabilities.StagingMode] {
		return fmt.Errorf("diag: invalid capabilities.staging_mode %q", s.Capabilities.StagingMode)
	}
	if s.Memory != nil {
		switch s.Memory.Model {
		case MemoryModelProcessHeap:
			if s.Runtime.Language == "php" && strings.Contains(strings.ToLower(s.Runtime.SAPIOrHost), "fpm") {
				return errors.New("diag: php-fpm runtime must use request_scoped memory model, not process_heap")
			}
			if s.Memory.RequestAllocatedBytes != nil {
				return errors.New("diag: process_heap model must not set request_allocated_bytes")
			}
		case MemoryModelRequestScoped:
			if s.Memory.HeapUsedBytes != nil {
				return errors.New("diag: request_scoped model must not set heap_used_bytes")
			}
		case MemoryModelUnavailable:
		default:
			return fmt.Errorf("diag: invalid memory.model %q", s.Memory.Model)
		}
	}
	return nil
}

// BuildEndpointContext projects a SysInfoSnapshot into a compact EndpointContext for MCP tool pruning & AI orchestration.
