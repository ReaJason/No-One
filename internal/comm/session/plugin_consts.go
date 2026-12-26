package session

import (
	"crypto/sha256"
	"fmt"
	"strings"
)

const (
	OpPluginLoad   = "plugin_load"
	OpPluginExec   = "plugin_exec"
	OpPluginList   = "plugin_list"
	OpPluginUnload = "plugin_unload"
)

const (
	ErrCodePluginNotFound        = "plugin_not_found"
	ErrCodePluginVersionMismatch = "plugin_version_mismatch"
	ErrCodeDigestMismatch        = "digest_mismatch"
	ErrCodeExecTimeout           = "exec_timeout"
	ErrCodeResultTooLarge        = "result_too_large"
	ErrCodeCacheUnsupported      = "cache_unsupported"
)

const (
	DefaultTimeoutMS = 5000
	MaxTimeoutMS     = 30000
)

const (
	CacheModeCollectibleLoader = "collectible_loader"
	CacheModeCollectibleALC    = "collectible_alc"
	CacheModeAppDomainMem      = "appdomain_mem"
	CacheModeAPCu              = "apcu"
	CacheModeVMContext         = "vm_context"
	CacheModeProcessMem        = "process_mem"
	CacheModeEphemeral         = "ephemeral"
)

// PluginError represents an authenticated plugin error returned by an endpoint connector.
type PluginError struct {
	Code    string
	Detail  string
	Runtime string
}

func (e *PluginError) Error() string {
	if e.Detail != "" {
		return fmt.Sprintf("plugin error (%s): %s", e.Code, e.Detail)
	}
	return fmt.Sprintf("plugin error (%s)", e.Code)
}

func (e *PluginError) ErrorCode() string {
	if e == nil {
		return ""
	}
	return strings.TrimSpace(e.Code)
}

func ComputePluginSHA256(payload []byte) []byte {
	sum := sha256.Sum256(payload)
	return sum[:]
}
