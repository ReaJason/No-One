package builder

import (
	"noone/internal/builder/hooks"
	"noone/internal/comm/envelope"
	"noone/internal/comm/traffic"
)

type DotNetOptions = hooks.DotNetOptions

type BuildRequest struct {
	Runtime        string
	Profile        string
	PSKHex         string
	SiteBaseID     [envelope.SiteBaseIDSize]byte
	TrafficProfile *traffic.TrafficProfile
	DotNetOptions  *DotNetOptions
}

// ScriptProfile describes an available deployment profile for a runtime.
type ScriptProfile struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Filename string `json:"filename"`
}

// Artifact describes a single generated file output.
type Artifact struct {
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Encoding    string `json:"encoding"` // "utf8" | "base64"
	Content     string `json:"content"`
	SHA256      string `json:"sha256"`
}

// ConnectionPatch suggests non-sensitive connection header/query values matching exact MatchRules.
type ConnectionPatch struct {
	SuggestedHeaders     map[string]string `json:"suggested_headers,omitempty"`
	SuggestedQueryParams map[string]string `json:"suggested_query_params,omitempty"`
}

// ProbeResult describes the resolved upstream probe/echo mode for generated Java artifacts.
type ProbeResult struct {
	Enabled        bool   `json:"enabled"`
	Method         string `json:"method,omitempty"`
	RespHeaderName string `json:"resp_header_name,omitempty"`
}

// BuildResult holds the generated output and contract metadata for a BuildRequest.
type BuildResult struct {
	Runtime              string                  `json:"runtime"`
	Profile              string                  `json:"profile"`
	Filename             string                  `json:"filename"`
	ContentType          string                  `json:"content_type"`
	Content              string                  `json:"content"`
	DeployGuide          string                  `json:"deploy_guide"`
	RollbackGuide        string                  `json:"rollback_guide"`
	SHA256               string                  `json:"sha256"`
	ConnectorSHA256      string                  `json:"connector_sha256,omitempty"`
	SiteBaseIDHex        string                  `json:"site_base_id_hex"`
	Artifacts            []Artifact              `json:"artifacts,omitempty"`
	ConnectionPatch      *ConnectionPatch        `json:"connection_patch,omitempty"`
	AvailableProfiles    []ScriptProfile         `json:"available_profiles,omitempty"`
	TrafficProfile       *traffic.TrafficProfile `json:"traffic_profile,omitempty"`
	TrafficProfileID     string                  `json:"traffic_profile_id,omitempty"`
	TrafficProfileHash   string                  `json:"traffic_profile_hash,omitempty"`
	Probe                *ProbeResult            `json:"probe,omitempty"`
	TargetTier           string                  `json:"target_tier,omitempty"`
	PreferredCipherSuite uint8                   `json:"preferred_cipher_suite,omitempty"`
}

// Generator is the control-plane interface implemented by internal/builder.
type Generator interface {
	ProfilesForRuntime(runtime string) []ScriptProfile
	Build(req BuildRequest) (*BuildResult, error)
}
