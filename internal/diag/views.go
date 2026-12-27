package diag

import (
	"encoding/json"
)

func BuildEndpointContext(s *SysInfoSnapshot) EndpointContext {
	ctx := EndpointContext{
		InstanceFingerprint: s.Identity.InstanceFingerprint,
		Language:            s.Runtime.Language,
		LanguageVersion:     s.Runtime.LanguageVersion,
		RuntimeMajor:        s.Runtime.Major,
		Framework:           s.Runtime.Framework,
		SAPIOrHost:          s.Runtime.SAPIOrHost,
		Reactive:            s.Runtime.Reactive,
		OSFamily:            s.Host.OSFamily,
		OSBuild:             s.WindowsBuild(),
		Arch:                s.Host.Arch,
		OSArch:              s.EffectiveOSArch(),
		PEArch:              s.EffectivePEArch(),
		StagingMode:         s.Capabilities.StagingMode,
		MemoryResident:      s.Capabilities.MemoryResident,
		CollectibleLoader:   s.Capabilities.CollectiblePluginLoader,
		WebSocketUpgrade:    s.Capabilities.WebSocketUpgrade,
		OutboundRelayReady:  s.Capabilities.OutboundHTTP || s.Capabilities.OutboundTCP,
		CapabilitiesHash:    s.Capabilities.CapabilitiesHash,
	}
	if s.Filesystem != nil {
		ctx.PathSeparator = s.Filesystem.PathSeparator
		if s.Filesystem.WorkingDir != nil {
			ctx.WorkingDir = *s.Filesystem.WorkingDir
		}
		if s.Filesystem.AppRoot != nil {
			ctx.AppRoot = *s.Filesystem.AppRoot
		}
		ctx.KnownLogDirs = s.Filesystem.KnownLogDirs
	}
	if s.Extensions != nil {
		ctx.DBDrivers = s.Extensions.DBDrivers
		ctx.DisabledFunctions = s.Extensions.DisabledFunctions
	}
	if s.SecurityContext != nil {
		if len(s.SecurityContext.SuggestedEnvHints) > 0 {
			ctx.EnvHints = s.SecurityContext.SuggestedEnvHints
		}
		ctx.TokenPrivileges = s.SecurityContext.TokenPrivileges
		ctx.TokenPrivilegesKnown = s.SecurityContext.TokenPrivilegesKnown
	}
	return ctx
}

// BuildLLMCompactView serializes a high-signal view strictly bounded to maxBytes (default 2048).
func BuildLLMCompactView(s *SysInfoSnapshot, maxBytes int) ([]byte, error) {
	if maxBytes <= 0 {
		maxBytes = 2048
	}
	view := map[string]any{
		"untrusted_telemetry": true,
		"context":             BuildEndpointContext(s),
		"host": map[string]any{
			"hostname":  s.Host.Hostname,
			"cpu_cores": s.Host.CPUCores,
		},
	}
	if s.Memory != nil {
		view["memory"] = map[string]any{
			"model":                   s.Memory.Model,
			"heap_used_bytes":         s.Memory.HeapUsedBytes,
			"heap_max_bytes":          s.Memory.HeapMaxBytes,
			"heap_utilization_pct":    s.Memory.HeapUtilizationPct,
			"request_allocated_bytes": s.Memory.RequestAllocatedBytes,
		}
	}
	if s.Container != nil && s.Container.IsContainer {
		view["container"] = map[string]any{
			"runtime":                s.Container.Runtime,
			"k8s_namespace":          s.Container.K8sNamespace,
			"cgroup_mem_limit_bytes": s.Container.CgroupMemLimitBytes,
		}
	}
	if s.Network != nil {
		view["network"] = map[string]any{
			"proxy_detected":        s.Network.ProxyDetected,
			"affinity_cookie_names": s.Network.AffinityCookieNames,
		}
	}
	if len(s.Meta.ProbeWarnings) > 0 {
		w := s.Meta.ProbeWarnings
		if len(w) > 6 {
			w = w[:6]
		}
		view["warnings"] = w
	}

	b, err := json.Marshal(view)
	if err != nil {
		return nil, err
	}
	if len(b) <= maxBytes {
		return b, nil
	}
	delete(view, "warnings")
	delete(view, "network")
	b, err = json.Marshal(view)
	if err != nil {
		return nil, err
	}
	if len(b) <= maxBytes {
		return b, nil
	}
	minimal := map[string]any{
		"untrusted_telemetry": true,
		"language":            s.Runtime.Language,
		"major":               s.Runtime.Major,
		"os":                  s.Host.OSFamily + "/" + s.Host.Arch,
		"staging_mode":        s.Capabilities.StagingMode,
		"capabilities_hash":   s.Capabilities.CapabilitiesHash,
	}
	return json.Marshal(minimal)
}

// ShouldTripMemoryBreaker evaluates the fail-safe memory watermark circuit breaker (default 88%).
func ShouldTripMemoryBreaker(s *SysInfoSnapshot, thresholdPct float64) bool {
	if thresholdPct <= 0 {
		thresholdPct = 88.0
	}
	if s.Memory != nil && s.Memory.HeapUtilizationPct != nil && *s.Memory.HeapUtilizationPct >= thresholdPct {
		return true
	}
	if s.Container != nil && s.Container.CgroupMemLimitBytes != nil && s.Container.CgroupMemUsageBytes != nil && *s.Container.CgroupMemLimitBytes > 0 {
		pct := (float64(*s.Container.CgroupMemUsageBytes) * 100.0) / float64(*s.Container.CgroupMemLimitBytes)
		if pct >= thresholdPct {
			return true
		}
	}
	return false
}
