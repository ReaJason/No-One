package scriptgen

import "noone/internal/nnep"

// ScriptProfile describes an available deployment profile for a runtime.
type ScriptProfile struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Filename string `json:"filename"`
}

// ScriptArtifact describes a single generated file artifact.
type ScriptArtifact struct {
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Encoding    string `json:"encoding"` // "utf8" | "base64"
	Content     string `json:"content"`
	SHA256      string `json:"sha256"`
}

// ConnectionPatch suggests site connection settings matching the generated artifact's traffic gate.
type ConnectionPatch struct {
	SuggestedHeaders     map[string]string `json:"suggested_headers,omitempty"`
	SuggestedQueryParams map[string]string `json:"suggested_query_params,omitempty"`
}

// GeneratedScript holds a generated management script / artifact set and deployment/rollback guide.
type GeneratedScript struct {
	Runtime            string               `json:"runtime"`
	Profile            string               `json:"profile"`
	Filename           string               `json:"filename"`
	ContentType        string               `json:"content_type"`
	Content            string               `json:"content"`
	PreviewContent     string               `json:"preview_content,omitempty"`
	DeployGuide        string               `json:"deploy_guide"`
	RollbackGuide      string               `json:"rollback_guide"`
	SHA256             string               `json:"sha256"`
	ConnectorSHA256    string               `json:"connector_sha256,omitempty"`
	Artifacts          []ScriptArtifact     `json:"artifacts,omitempty"`
	ConnectionPatch    *ConnectionPatch     `json:"connection_patch,omitempty"`
	AvailableProfiles  []ScriptProfile      `json:"available_profiles,omitempty"`
	TrafficProfile     *nnep.TrafficProfile `json:"traffic_profile,omitempty"`
	TrafficProfileID   string               `json:"traffic_profile_id,omitempty"`
	TrafficProfileHash string               `json:"traffic_profile_hash,omitempty"`
}
