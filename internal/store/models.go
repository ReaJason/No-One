package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"noone/internal/comm/handshake"
	"noone/internal/comm/relay"
	"noone/internal/comm/traffic"
)

const (
	SchemaVersion    = 21
	DefaultGroupID   = "default"
	DefaultGroupName = "Default"

	PrimaryMCPTokenID   = "platform"
	PrimaryMCPTokenName = "Primary Desktop Key"

	MCPTokenStatusActive   = "active"
	MCPTokenStatusDisabled = "disabled"

	MCPGrantModeSitePolicy  = "site_policy"
	MCPGrantModeTokenDirect = "token_direct"

	MCPSiteScopeAll    = "all"
	MCPSiteScopeGroups = "groups"
	MCPSiteScopeSites  = "sites"

	SiteStatusArchived          = "archived"
	SiteStatusCredentialUnbound = "credential_unbound"
	SiteStatusOffline           = "offline"
	SiteStatusConnected         = "connected"
	SiteStatusPendingDeploy     = "pending_deploy"

	SiteProxyModeDirect        = "direct"
	SiteProxyModeExternalProxy = "external_proxy"
	SiteProxyModeSiteProxy     = "site_proxy"
)

var (
	ErrNotFound                 = errors.New("record not found")
	ErrConflict                 = errors.New("record already exists")
	ErrProxyConflict            = errors.New("proxy_url and proxy_site_id cannot both be set")
	ErrSiteInUseAsProxy         = errors.New("site is referenced as a proxy or tunnel outlet")
	ErrTrafficProfileInUse      = errors.New("traffic profile is referenced by existing sites")
	ErrRelayPipelineInUse       = errors.New("relay pipeline is referenced by existing sites")
	ErrBuiltinRelayPipeline     = errors.New("builtin relay pipeline cannot be modified or deleted")
	ErrAlreadyRunning           = errors.New("collection already running for site")
	ErrIdempotencyClash         = errors.New("idempotency key conflict")
	ErrUnsupportedSchemaVersion = errors.New("database schema version is newer than supported")
)

type SiteGroup struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	ParentID  *string `json:"parent_id,omitempty"`
	SortOrder int     `json:"sort_order"`
	IsDefault bool    `json:"is_default"`
	CreatedAt string  `json:"created_at"`
}

type Site struct {
	ID                    string                          `json:"id"`
	GroupID               string                          `json:"group_id"`
	Name                  string                          `json:"name"`
	Runtime               string                          `json:"runtime"` // java | php | dotnet | nodejs | asp
	Endpoint              string                          `json:"endpoint"`
	ProxyURL              string                          `json:"proxy_url,omitempty"`
	ProxyHasAuth          bool                            `json:"proxy_has_auth"`
	ProxySiteID           string                          `json:"proxy_site_id,omitempty"`
	TLSVerify             bool                            `json:"tls_verify"`
	CACertPEM             string                          `json:"ca_cert_pem,omitempty"`
	TLSFingerprint        string                          `json:"tls_fingerprint,omitempty"`
	TLSJA3                string                          `json:"tls_ja3,omitempty"`
	CustomHeaders         map[string]string               `json:"custom_headers,omitempty"`
	CustomHeaderNames     []string                        `json:"custom_header_names,omitempty"`
	CustomQueryParams     map[string]string               `json:"custom_query_params,omitempty"`
	CustomQueryParamNames []string                        `json:"custom_query_param_names,omitempty"`
	PSKHex                string                          `json:"psk_hex,omitempty"`
	CredentialRef         string                          `json:"credential_ref"`
	CredentialBound       bool                            `json:"credential_bound"`
	SiteBaseIDHex         string                          `json:"site_base_id_hex,omitempty"`
	MountType             string                          `json:"mount_type,omitempty"`
	Capabilities          *handshake.EndpointCapabilities `json:"capabilities,omitempty"`
	PreferredStreamMode   string                          `json:"preferred_stream_mode,omitempty"`
	EnvTags               []string                        `json:"env_tags,omitempty"`
	LifecycleStatus       string                          `json:"lifecycle_status,omitempty"`
	LastConnectedAt       *string                         `json:"last_connected_at,omitempty"`
	LastError             string                          `json:"last_error,omitempty"`
	CreatedAt             string                          `json:"created_at"`
	ArchivedAt            *string                         `json:"archived_at,omitempty"`
	TrafficProfileID      string                          `json:"traffic_profile_id,omitempty"`
	TrafficProfile        *traffic.TrafficProfile         `json:"traffic_profile,omitempty"`
	TrafficProfileHash    string                          `json:"traffic_profile_hash,omitempty"`
	PendingTrafficHash    string                          `json:"pending_hash,omitempty"`
	DeployedTrafficHash   string                          `json:"deployed_traffic_hash,omitempty"`
	RelayPipelineID       string                          `json:"relay_pipeline_id,omitempty"`
	RelayPipeline         *relay.PipelineSpec             `json:"relay_pipeline,omitempty"`
	RelayVars             map[string]string               `json:"relay_vars,omitempty"`
}

func (s Site) DerivedStatus() string {
	switch {
	case s.ArchivedAt != nil:
		return SiteStatusArchived
	case !s.CredentialBound:
		return SiteStatusCredentialUnbound
	case s.LastError != "":
		return SiteStatusOffline
	case s.LastConnectedAt != nil:
		return SiteStatusConnected
	default:
		return SiteStatusPendingDeploy
	}
}

func (s Site) HasPendingScript() bool {
	return strings.TrimSpace(s.PendingTrafficHash) != ""
}

func (s Site) ProxyMode() string {
	if strings.TrimSpace(s.ProxySiteID) != "" {
		return SiteProxyModeSiteProxy
	}
	if strings.TrimSpace(s.ProxyURL) != "" {
		return SiteProxyModeExternalProxy
	}
	return SiteProxyModeDirect
}

func (s Site) IsDeploymentConfirmed() bool {
	return strings.TrimSpace(s.DeployedTrafficHash) != ""
}

// HasTrafficContractDrift aligns with frontend hasTrafficProfileDrift/hasSiteTrafficDrift:
// unconfirmed initial deployments (empty deployed_traffic_hash) do not report online drift.
func (s Site) HasTrafficContractDrift() bool {
	active := strings.TrimSpace(s.TrafficProfileHash)
	deployed := strings.TrimSpace(s.DeployedTrafficHash)
	return active != "" && deployed != "" && !strings.EqualFold(active, deployed)
}

type TrafficProfileRecord struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Description  string `json:"description"`
	Builtin      bool   `json:"builtin"`
	Password     string `json:"password,omitempty"`
	PSKHex       string `json:"psk_hex,omitempty"`
	SpecJSON     string `json:"spec_json"`
	ContractHash string `json:"contract_hash"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
}

type SiteHostOS struct {
	OSFamily         string `json:"os_family,omitempty"`
	OSName           string `json:"os_name,omitempty"`
	OSVersion        string `json:"os_version,omitempty"`
	KernelVersion    string `json:"kernel_version,omitempty"`
	Arch             string `json:"arch,omitempty"`
	IsContainer      bool   `json:"is_container,omitempty"`
	ContainerRuntime string `json:"container_runtime,omitempty"`
	K8sDetected      bool   `json:"k8s_detected,omitempty"`
}

type SiteRuntimeInfo struct {
	Version    string `json:"version,omitempty"`
	Container  string `json:"container,omitempty"`
	SAPIOrHost string `json:"sapi_or_host,omitempty"`
}

type SiteSnapshotStat struct {
	Count       int
	LatestAt    string
	HostOS      *SiteHostOS
	RuntimeInfo *SiteRuntimeInfo
}

type CollectionRun struct {
	ID             string  `json:"id"`
	SiteID         string  `json:"site_id"`
	ClientID       string  `json:"client_id"`
	IdempotencyKey string  `json:"idempotency_key,omitempty"`
	ParamsHash     string  `json:"params_hash,omitempty"`
	Status         string  `json:"status"` // running | succeeded | failed | interrupted
	StartedAt      string  `json:"started_at"`
	FinishedAt     *string `json:"finished_at,omitempty"`
	ErrorCode      string  `json:"error_code,omitempty"`
	ErrorDetail    string  `json:"error_detail,omitempty"`
}

type Snapshot struct {
	RunID            string `json:"run_id"`
	SiteID           string `json:"site_id"`
	ObservedAt       string `json:"observed_at"`
	ReceivedAt       string `json:"received_at"`
	SchemaVersion    string `json:"schema_version"`
	CollectorVersion string `json:"collector_version"`
	Runtime          string `json:"runtime"`
	SummaryText      string `json:"summary_text"`
	BodyJSON         string `json:"body_json,omitempty"`
}

type MCPConfig struct {
	Configured bool    `json:"configured"`
	Token      string  `json:"token,omitempty"`
	TokenHash  string  `json:"-"`
	Status     string  `json:"status"` // active | disabled
	CreatedAt  string  `json:"created_at,omitempty"`
	RotatedAt  *string `json:"rotated_at,omitempty"`
	LastUsedAt *string `json:"last_used_at,omitempty"`
}

type MCPToken struct {
	ID                   string   `json:"id"`
	Name                 string   `json:"name"`
	ParentTokenID        *string  `json:"parent_token_id,omitempty"`
	IsPrimary            bool     `json:"is_primary"`
	Token                string   `json:"token,omitempty"`
	TokenHash            string   `json:"-"`
	Status               string   `json:"status"`     // active | disabled
	GrantMode            string   `json:"grant_mode"` // site_policy | token_direct
	SiteScope            string   `json:"site_scope"` // all | groups | sites
	AllowedGroupIDs      []string `json:"allowed_group_ids"`
	AllowedSiteIDs       []string `json:"allowed_site_ids"`
	ControlScopes        []string `json:"control_scopes"`
	PluginScopes         []string `json:"plugin_scopes"`
	AllowedRoots         []string `json:"allowed_roots"`
	DefaultGroupID       string   `json:"default_group_id,omitempty"`
	AutoBindCreatedSites bool     `json:"auto_bind_created_sites"`
	ExpiresAt            *string  `json:"expires_at,omitempty"`
	CreatedAt            string   `json:"created_at"`
	RotatedAt            *string  `json:"rotated_at,omitempty"`
	LastUsedAt           *string  `json:"last_used_at,omitempty"`
}

type MCPSitePermission struct {
	SiteID       string   `json:"site_id"`
	Scopes       []string `json:"scopes"`
	AllowedRoots []string `json:"allowed_roots"`
	ExpiresAt    *string  `json:"expires_at,omitempty"`
	UpdatedAt    string   `json:"updated_at"`
}

type ActivityAuthScope struct {
	RequiredScope string   `json:"required_scope,omitempty"`
	Scopes        []string `json:"scopes,omitempty"`
	AllowedRoots  []string `json:"allowed_roots,omitempty"`
	ExpiresAt     string   `json:"expires_at,omitempty"`
	Expired       bool     `json:"expired,omitempty"`
}

type ActivityDetails struct {
	Summary    string             `json:"summary,omitempty"`
	Params     map[string]any     `json:"params,omitempty"`
	TargetPath string             `json:"target_path,omitempty"`
	AuthScope  *ActivityAuthScope `json:"auth_scope,omitempty"`
	Result     map[string]any     `json:"result,omitempty"`
	HighRisk   bool               `json:"high_risk,omitempty"`
}

type ActivityEntry struct {
	ID           string           `json:"id"`
	CreatedAt    string           `json:"created_at"`
	ActorType    string           `json:"actor_type"` // admin | mcp
	ClientID     string           `json:"client_id,omitempty"`
	RequestID    string           `json:"request_id"`
	Action       string           `json:"action"`
	TargetSiteID string           `json:"target_site_id,omitempty"`
	TargetPath   string           `json:"target_path,omitempty"`
	Decision     string           `json:"decision"` // allow | deny
	ResultCode   string           `json:"result_code"`
	Details      *ActivityDetails `json:"details,omitempty"`
}

type sqlQuerier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func encodeStringSliceJSON(items []string) string {
	if len(items) == 0 {
		return "[]"
	}
	b, err := json.Marshal(items)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func decodeStringSliceJSON(raw string) []string {
	if strings.TrimSpace(raw) == "" || strings.TrimSpace(raw) == "[]" {
		return nil
	}
	var out []string
	if err := json.Unmarshal([]byte(raw), &out); err != nil || len(out) == 0 {
		return nil
	}
	return out
}

func encodeStringMapJSON(m map[string]string) string {
	if len(m) == 0 {
		return "{}"
	}
	b, err := json.Marshal(m)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func decodeStringMapJSON(raw string) map[string]string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "{}" || trimmed == "null" {
		return nil
	}
	var out map[string]string
	if err := json.Unmarshal([]byte(trimmed), &out); err != nil || len(out) == 0 {
		return nil
	}
	return out
}

type rowScanner interface {
	Scan(dest ...any) error
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
