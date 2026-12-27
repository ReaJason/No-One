package diag

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"strconv"
	"time"
)

// NormalizeSnapshot performs ALL control-plane calculations, parsing, derivation, and hashing
// so target-side plugins remain ultra-thin raw collectors.
func NormalizeSnapshot(snap *SysInfoSnapshot, opts ParseDiagOptions) {
	now := opts.Now.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}
	now = now.Truncate(time.Millisecond)

	applyRawLinux(snap)
	applyRawPHPIni(snap)
	snap.RawLinux = nil
	snap.RawPHPIni = nil
	SanitizeSnapshot(snap)

	normalizeRuntimeAndHost(snap)
	normalizeProcessAndMemory(snap)
	normalizeContainerAndFilesystem(snap)
	normalizeNetworkAndSecurity(snap)
	deriveDriversAndFrameworks(snap)
	normalizeCapabilities(snap)
	normalizeIdentity(snap)
	normalizeMeta(snap, opts, now)
}

func applyRawPHPIni(snap *SysInfoSnapshot) {
	if snap.RawPHPIni == nil {
		return
	}
	if snap.Memory != nil && snap.RawPHPIni.MemoryLimit != "" {
		if lim := parseSizeStringBytes(snap.RawPHPIni.MemoryLimit); lim != nil {
			if snap.Memory.Model == MemoryModelProcessHeap {
				snap.Memory.HeapMaxBytes = lim
			} else {
				snap.Memory.RequestLimitBytes = lim
			}
		}
	}
	if snap.Runtime.Details == nil || snap.Runtime.Details.PHP == nil {
		return
	}
	if snap.RawPHPIni.PostMaxSize != "" {
		snap.Runtime.Details.PHP.PostMaxSizeBytes = parseSizeStringBytes(snap.RawPHPIni.PostMaxSize)
	}
	if snap.RawPHPIni.UploadMaxFilesize != "" {
		snap.Runtime.Details.PHP.UploadMaxFilesizeBytes = parseSizeStringBytes(snap.RawPHPIni.UploadMaxFilesize)
	}
}

func normalizeRuntimeAndHost(snap *SysInfoSnapshot) {
	if snap.Runtime.Major < 1 {
		maj, minor, pat := parseVersionNumbers(snap.Runtime.Language, snap.Runtime.LanguageVersion)
		snap.Runtime.Major = maj
		snap.Runtime.Minor = &minor
		snap.Runtime.Patch = &pat
	}
	osNameStr := ""
	if snap.Host.OSName != nil {
		osNameStr = *snap.Host.OSName
	}
	snap.Host.OSFamily = normalizeOSFamily(snap.Host.OSFamily, osNameStr)
	snap.Host.Arch = normalizeArch(snap.Host.Arch)
	if snap.Runtime.Bitness == nil {
		switch snap.Host.Arch {
		case "amd64", "arm64":
			b := 64
			snap.Runtime.Bitness = &b
		case "386", "arm":
			b := 32
			snap.Runtime.Bitness = &b
		}
	}
	normalizeHostPlatformFields(snap)
	if snap.Host.Hostname == "" {
		if h := envLookup(snap.Env, "HOSTNAME", "COMPUTERNAME"); h != "" {
			snap.Host.Hostname = h
		} else {
			snap.Host.Hostname = "unknown"
		}
	}
	if snap.Runtime.Framework == "" {
		snap.Runtime.Framework = "standalone"
	}
}

func normalizeHostPlatformFields(snap *SysInfoSnapshot) {
	if snap.Host.OSArch != nil {
		normOSArch := normalizePlatformArch(*snap.Host.OSArch)
		if normOSArch != "" {
			snap.Host.OSArch = &normOSArch
		} else {
			snap.Host.OSArch = nil
		}
	} else if snap.Host.OSFamily == "windows" {
		wow64 := envLookup(snap.Env, "PROCESSOR_ARCHITEW6432", "PROCESSOR_ARCHITECTURE")
		inferred := normalizePlatformArch(wow64)
		if inferred == "" {
			inferred = normalizePlatformArch(snap.Host.Arch)
		}
		if inferred != "" && inferred != "unknown" {
			snap.Host.OSArch = &inferred
		}
	}
	if snap.Host.PEArch != nil {
		normPE := normalizePlatformArch(*snap.Host.PEArch)
		if normPE != "" {
			snap.Host.PEArch = &normPE
		} else {
			snap.Host.PEArch = nil
		}
	} else if snap.Host.OSFamily == "windows" {
		if pe := snap.EffectivePEArch(); pe != "" {
			snap.Host.PEArch = &pe
		}
	}
	if snap.Host.OSFamily == "windows" && (snap.Host.OSBuild == nil || *snap.Host.OSBuild <= 0) {
		if build := snap.WindowsBuild(); build > 0 {
			snap.Host.OSBuild = &build
		}
	}
}

func normalizeProcessAndMemory(snap *SysInfoSnapshot) {
	if snap.Process != nil && snap.Process.StartTime == nil && snap.Process.StartTimeUnixMS != nil && *snap.Process.StartTimeUnixMS > 0 {
		st := time.UnixMilli(*snap.Process.StartTimeUnixMS).UTC()
		snap.Process.StartTime = &st
		snap.Process.StartTimeUnixMS = nil
	}
	if snap.Memory == nil || snap.Memory.Model != MemoryModelProcessHeap {
		return
	}
	if snap.Memory.HeapUtilizationPct == nil && snap.Memory.HeapUsedBytes != nil && snap.Memory.HeapMaxBytes != nil && *snap.Memory.HeapMaxBytes > 0 {
		pct := math.Round((float64(*snap.Memory.HeapUsedBytes)*10000.0)/float64(*snap.Memory.HeapMaxBytes)) / 100.0
		snap.Memory.HeapUtilizationPct = &pct
	}
}

func normalizeContainerAndFilesystem(snap *SysInfoSnapshot) {
	if snap.Container != nil {
		if snap.Container.Runtime == "" {
			snap.Container.Runtime = "none"
		}
		if envLookup(snap.Env, "KUBERNETES_SERVICE_HOST") != "" {
			snap.Container.IsContainer = true
			snap.Container.K8sDetected = true
			snap.Container.Runtime = "kubernetes"
		}
		if ns := envLookup(snap.Env, "POD_NAMESPACE"); ns != "" && snap.Container.K8sNamespace == nil {
			snap.Container.K8sNamespace = &ns
		}
		if pod := envLookup(snap.Env, "POD_NAME"); pod != "" && snap.Container.K8sPodName == nil {
			snap.Container.K8sPodName = &pod
		}
		if cid := envLookup(snap.Env, "CONTAINER_ID"); cid != "" {
			snap.Container.IsContainer = true
			if snap.Container.Runtime == "none" {
				snap.Container.Runtime = "container"
			}
			if snap.Container.ContainerID == nil {
				snap.Container.ContainerID = &cid
			}
		}
	}
	if snap.Filesystem != nil {
		if len(snap.Filesystem.Mounts) > 0 {
			snap.Filesystem.Mounts = normalizeMounts(snap.Filesystem.Mounts, snap.Host.OSFamily)
		}
		normalizeFileRoots(snap.Filesystem, snap.Host.OSFamily)
	}
}

func normalizeNetworkAndSecurity(snap *SysInfoSnapshot) {
	if snap.Network != nil {
		snap.Network.OutboundProxyConfigured = snap.Network.OutboundProxyConfigured || snap.Network.OutboundProxy != nil || envLookup(snap.Env, "HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy") != ""
		snap.Network.OutboundProxy = nil
		for i, ip := range snap.Network.LocalIPs {
			snap.Network.LocalIPs[i] = canonicalizeIP(ip)
		}
		snap.Network.LocalIPs = dedupSort(snap.Network.LocalIPs)
		for i := range snap.Network.Interfaces {
			for j, ip := range snap.Network.Interfaces[i].IPs {
				snap.Network.Interfaces[i].IPs[j] = canonicalizeIP(ip)
			}
			snap.Network.Interfaces[i].IPs = dedupSort(snap.Network.Interfaces[i].IPs)
		}
		if len(snap.Network.ProxyHeaderNames) > 0 {
			snap.Network.ProxyDetected = true
		}
	}
	if snap.SecurityContext == nil {
		return
	}
	snap.SecurityContext.TokenPrivileges = normalizeTokenPrivilegeList(snap.SecurityContext.TokenPrivileges)
	if len(snap.SecurityContext.TokenPrivileges) > 0 {
		snap.SecurityContext.TokenPrivilegesKnown = true
	}
	if snap.SecurityContext.SuggestedEnvHints == nil {
		snap.SecurityContext.SuggestedEnvHints = map[string]string{}
	}
	if _, ok := snap.SecurityContext.SuggestedEnvHints["runtime_env"]; !ok {
		if v := envLookup(snap.Env, "SPRING_PROFILES_ACTIVE", "ASPNETCORE_ENVIRONMENT", "DOTNET_ENVIRONMENT", "NODE_ENV", "APP_ENV"); v != "" {
			snap.SecurityContext.SuggestedEnvHints["runtime_env"] = v
		}
	}
	if _, ok := snap.SecurityContext.SuggestedEnvHints["k8s_namespace"]; !ok {
		if v := envLookup(snap.Env, "POD_NAMESPACE"); v != "" {
			snap.SecurityContext.SuggestedEnvHints["k8s_namespace"] = v
		}
	}
}

func normalizeCapabilities(snap *SysInfoSnapshot) {
	if snap.Capabilities.ConnectionMode == "" {
		snap.Capabilities.ConnectionMode = "inbound_mount"
	}
	if snap.Capabilities.StagingMode == "" {
		switch {
		case snap.Capabilities.MemoryResident:
			snap.Capabilities.StagingMode = "memory"
		case snap.Capabilities.SharedMemory != nil && *snap.Capabilities.SharedMemory != "":
			snap.Capabilities.StagingMode = "shared_memory"
		default:
			snap.Capabilities.StagingMode = "stageless"
		}
	}
	if snap.Capabilities.LocalCacheStore == "" {
		switch snap.Runtime.Language {
		case "java":
			snap.Capabilities.LocalCacheStore = "jvm_concurrent_map"
		case "dotnet":
			snap.Capabilities.LocalCacheStore = "dotnet_memory_cache"
		case "nodejs":
			snap.Capabilities.LocalCacheStore = "node_memory_map"
		case "php":
			if snap.Capabilities.SharedMemory != nil && *snap.Capabilities.SharedMemory == "apcu" {
				snap.Capabilities.LocalCacheStore = "apcu"
			} else {
				snap.Capabilities.LocalCacheStore = "none"
			}
		default:
			snap.Capabilities.LocalCacheStore = "none"
		}
	}
	snap.Capabilities.CryptoNative = dedupSort(snap.Capabilities.CryptoNative)
	snap.Capabilities.CapabilitiesHash = ComputeCapabilitiesHash(snap.Capabilities)
}

func normalizeIdentity(snap *SysInfoSnapshot) {
	if snap.Identity.HostInstanceID == nil {
		if h := envLookup(snap.Env, "POD_NAME", "HOSTNAME", "COMPUTERNAME"); h != "" {
			snap.Identity.HostInstanceID = &h
		}
	}
	if snap.Identity.WorkerID == nil && snap.Process != nil && snap.Process.PID != nil && *snap.Process.PID > 0 {
		w := fmt.Sprintf("pid:%d", *snap.Process.PID)
		snap.Identity.WorkerID = &w
	}
	if snap.Identity.InstanceFingerprint == "" {
		wd := ""
		if snap.Filesystem != nil && snap.Filesystem.WorkingDir != nil {
			wd = *snap.Filesystem.WorkingDir
		}
		pidStr := ""
		if snap.Process != nil && snap.Process.PID != nil {
			pidStr = strconv.Itoa(*snap.Process.PID)
		}
		fpSeed := fmt.Sprintf("%s|%s|%s|%s|%s", snap.Host.Hostname, snap.Runtime.Language, snap.Runtime.LanguageVersion, wd, pidStr)
		sum := sha256.Sum256([]byte(fpSeed))
		snap.Identity.InstanceFingerprint = hex.EncodeToString(sum[:8])
	}
}

func normalizeMeta(snap *SysInfoSnapshot, opts ParseDiagOptions, now time.Time) {
	snap.SchemaVersion = DiagSchemaVersion
	if snap.Meta.PluginID == "" {
		snap.Meta.PluginID = DiagPluginID
	}
	if snap.Meta.PluginVersion == "" {
		snap.Meta.PluginVersion = DiagPluginVersion
	}
	if snap.Meta.ProbeScope == "" {
		if opts.Scope != "" {
			snap.Meta.ProbeScope = opts.Scope
		} else {
			snap.Meta.ProbeScope = ProbeScopeBasic
		}
	}
	if snap.Meta.ObservedAt == nil {
		snap.Meta.ObservedAt = &now
	}
	if snap.Meta.ProbeDurationMS == 0 && opts.DurationMS > 0 {
		snap.Meta.ProbeDurationMS = opts.DurationMS
	}
	if snap.Meta.SampleID == "" {
		var rnd [6]byte
		_, _ = rand.Read(rnd[:])
		snap.Meta.SampleID = fmt.Sprintf("%s-%s", snap.Runtime.Language, hex.EncodeToString(rnd[:]))
	}
	if len(snap.Warnings) > 0 {
		snap.Meta.ProbeWarnings = dedupSort(append(snap.Meta.ProbeWarnings, snap.Warnings...))
		snap.Warnings = nil
	}
	SanitizeSnapshot(snap)
	snap.Meta.SectionsIncluded = collectSnapshotSections(snap)
}

func collectSnapshotSections(snap *SysInfoSnapshot) []string {
	sections := []string{"meta", "identity", "runtime", "host"}
	if snap.Process != nil {
		sections = append(sections, "process")
	}
	if snap.Container != nil {
		sections = append(sections, "container")
	}
	if snap.Memory != nil {
		sections = append(sections, "memory")
	}
	sections = append(sections, "capabilities")
	if snap.Filesystem != nil {
		sections = append(sections, "filesystem")
	}
	if snap.Network != nil {
		sections = append(sections, "network")
	}
	if snap.Extensions != nil {
		sections = append(sections, "extensions")
	}
	if len(snap.Env) > 0 {
		sections = append(sections, "env")
	}
	if len(snap.Properties) > 0 {
		sections = append(sections, "properties")
	}
	if snap.SecurityContext != nil {
		sections = append(sections, "security_context")
	}
	return sections
}
