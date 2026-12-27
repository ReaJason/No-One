package privilege

import (
	"context"
	"fmt"
	"strings"

	"noone/internal/assets"
	"noone/internal/cmdexec"
)

const (
	PluginID  = "priv.core"
	PluginVer = "1.0.0"

	StatusUnsupported = "unsupported"
	StatusNone        = "none"
	StatusElevating   = "elevating"
	StatusElevated    = "elevated"
	StatusExpired     = "expired"

	IdentityOriginal = "original"
	IdentityElevated = "elevated"

	ExecutorWindowsToken = "windows_token"
	ExecutorExistingRoot = "existing_root"

	DefaultElevateTimeout = 8000
	TotalElevateTimeout   = 20000
	StatusTimeout         = 5000
	UnelevateTimeout      = 5000
)

const (
	CodeElevationUnsupported        = "elevation_unsupported"
	CodeElevationRequired           = "elevation_required"
	CodeCapabilityExpired           = "capability_expired"
	CodeTokenStale                  = "token_stale"
	CodeExecutorLost                = "executor_lost"
	CodeAlreadyElevated             = "already_elevated"
	CodeWorkerBusy                  = "worker_busy"
	CodeCannotUnelevateExistingRoot = "cannot_unelevate_existing_root"
	CodeElevationTimeout            = "elevation_timeout"
	CodeAllChainsFailed             = "all_chains_failed"
	CodeNoImpersonationPrivilege    = "no_impersonation_privilege"
	CodeSpoolerStopped              = "spooler_stopped"
	CodeEfsRPCUnavailable           = "efsrpc_unavailable"
	CodeAppxServiceUnavailable      = "appx_service_unavailable"
	CodeAppxUnsupportedBuild        = "appx_unsupported_build"
	CodeAppxUnsupportedArchitecture = "appx_unsupported_architecture"
	CodeAppxRPCUnavailable          = "appx_rpc_unavailable"
	CodeInternalPlugin              = "internal_plugin"
)

type Error struct {
	Code      string         `json:"error_code"`
	Message   string         `json:"error_message"`
	Details   map[string]any `json:"details,omitempty"`
	Retryable bool           `json:"retryable"`
	Err       error          `json:"-"`
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Code + ": " + e.Message
	}
	return e.Code
}

func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func (e *Error) ErrorCode() string {
	if e == nil {
		return ""
	}
	return strings.TrimSpace(e.Code)
}

func NewError(code, message string, retryable bool, details map[string]any) *Error {
	return &Error{Code: code, Message: message, Retryable: retryable, Details: details}
}

type CoreInvocation struct {
	Data           map[string]any
	BootInstanceID string
	DurationMS     int64
}

type TargetContext struct {
	SiteRuntime          string
	Profile              assets.TargetProfile
	WindowsBuild         int
	OSVersion            string
	OSArch               string
	PEArch               string
	TokenPrivileges      []string
	TokenPrivilegesKnown bool
	ExistingRoot         bool
	IdentityLabel        string
}

type Backend interface {
	InvokePrivCore(ctx context.Context, siteID string, args map[string]any, timeoutMS uint32) (*CoreInvocation, error)
	PrivTargetContext(ctx context.Context, siteID string) (TargetContext, error)
	PrivConnectionIdentity(ctx context.Context, siteID string) (endpointHost, bootInstanceID string, err error)
}

type ChainCandidate struct {
	ChainID               string `json:"chain_id"`
	Technique             string `json:"technique"`
	RiskClass             string `json:"risk_class"`
	Priority              int    `json:"priority"`
	MinBuild              int    `json:"min_build"`
	MaxBuild              int    `json:"max_build"`
	SupportedBuilds       []int  `json:"supported_builds,omitempty"`
	RuntimeBuildDiscovery bool   `json:"runtime_build_discovery,omitempty"`
	Eligible              bool   `json:"eligible"`
	Reason                string `json:"reason,omitempty"`
}

type ChainAttempt struct {
	ChainID      string `json:"chain_id"`
	Technique    string `json:"technique"`
	RiskClass    string `json:"risk_class"`
	Status       string `json:"status"`
	ErrorCode    string `json:"error_code,omitempty"`
	ErrorMessage string `json:"error_message,omitempty"`
	DurationMS   int64  `json:"duration_ms"`
}

type PrivilegePreferences struct {
	CommandIdentity string   `json:"command_identity"`
	SelectedChains  []string `json:"selected_chains"`
	AllowFileDrop   bool     `json:"allow_file_drop"`
	UpdatedAt       string   `json:"updated_at,omitempty"`
}

type PrivilegePreferencesUpdate struct {
	CommandIdentity *string   `json:"command_identity,omitempty"`
	SelectedChains  *[]string `json:"selected_chains,omitempty"`
	AllowFileDrop   *bool     `json:"allow_file_drop,omitempty"`
}

func DefaultPrivilegePreferences() PrivilegePreferences {
	return PrivilegePreferences{
		CommandIdentity: IdentityOriginal,
		SelectedChains:  []string{},
		AllowFileDrop:   false,
	}
}

type PrivilegeView struct {
	SiteID           string               `json:"site_id,omitempty"`
	Status           string               `json:"status"`
	Identity         string               `json:"identity,omitempty"`
	Scope            string               `json:"scope,omitempty"`
	Technique        string               `json:"technique,omitempty"`
	ChainID          string               `json:"chain_id,omitempty"`
	ExecutorKind     string               `json:"executor_kind,omitempty"`
	CapabilityID     string               `json:"capability_id,omitempty"`
	IdleExpiresAt    int64                `json:"idle_expires_at,omitempty"`
	BootInstanceID   string               `json:"boot_instance_id,omitempty"`
	LastErrorCode    string               `json:"last_error_code,omitempty"`
	LastErrorMessage string               `json:"last_error_message,omitempty"`
	UpdatedAt        string               `json:"updated_at,omitempty"`
	DiagnosticBuild  int                  `json:"windows_build,omitempty"`
	Candidates       []ChainCandidate     `json:"candidates"`
	Preferences      PrivilegePreferences `json:"preferences"`
}

type ElevateRequest struct {
	AllowFileDrop bool     `json:"allow_file_drop"`
	Chains        []string `json:"chains,omitempty"`
}

type ElevateResponse struct {
	PrivilegeView
	Attempts  []ChainAttempt `json:"attempts"`
	ErrorCode string         `json:"error_code,omitempty"`
}

type CommandPrivilege = cmdexec.PrivilegeInfo

type CommandMeta cmdexec.PrivilegeInfo

func (m *CommandMeta) AsResponse() *CommandPrivilege {
	if m == nil {
		return &CommandPrivilege{
			RequestedIdentity: IdentityOriginal,
			EffectiveIdentity: IdentityOriginal,
			ExecutorKind:      "native",
		}
	}
	out := CommandPrivilege(*m)
	return &out
}

func IsInternalPluginID(pluginID string) bool {
	trimmed := strings.TrimSpace(pluginID)
	return strings.EqualFold(trimmed, PluginID) ||
		strings.HasPrefix(strings.ToLower(trimmed), strings.ToLower(PluginID)+"@")
}

func NormalizeIdentity(raw string) (string, error) {
	switch raw {
	case "", IdentityOriginal:
		return IdentityOriginal, nil
	case IdentityElevated:
		return IdentityElevated, nil
	default:
		return "", fmt.Errorf("identity must be original or elevated")
	}
}

func IsExpiredCode(code string) bool {
	switch code {
	case CodeCapabilityExpired, CodeTokenStale, CodeExecutorLost:
		return true
	default:
		return false
	}
}
