package javagen

import (
	"errors"

	"noone/internal/comm/traffic"
)

const (
	SchemaVersion = "noone.javagen.v1"
	ProtocolName  = "noone-nnep-2"
)

var (
	ErrInvalidInput = errors.New("invalid javagen input")
	ErrUnavailable  = errors.New("javagen runtime is not available")
	ErrTimeout      = errors.New("javagen execution timed out")
	ErrIntegrity    = errors.New("javagen integrity verification failed")
)

// SupportedTargetJDKs returns the supported bytecode target JDK versions in javagen.
func SupportedTargetJDKs() []int {
	return []int{6, 8, 11, 17, 21, 25}
}

type Manifest struct {
	Version         string            `json:"version"`
	SchemaVersion   string            `json:"schema_version"`
	JarSHA256       string            `json:"cli_jar_sha256"`
	ConnectorSHA256 string            `json:"connector_sha256"`
	LibsSHA256      map[string]string `json:"dependency_lock"`
}

// TrafficMatch configures the O(1) HTTP traffic gate on the generated Java adapter.
type TrafficMatch struct {
	Mode  string `json:"mode"`            // "header" | "req_param" | "none"
	Name  string `json:"name,omitempty"`  // header name or query parameter name
	Value string `json:"value,omitempty"` // expected value
}

// ProbeOptions configures the upstream Bytecode echo/probe wrapper mode.
type ProbeOptions struct {
	Enabled        bool   `json:"enabled"`
	Method         string `json:"method,omitempty"`
	RespHeaderName string `json:"resp_header_name,omitempty"`
}

// ProbeResult reports the resolved upstream probe mode returned by javagen-cli.
type ProbeResult struct {
	Enabled        bool   `json:"enabled"`
	Method         string `json:"method,omitempty"`
	RespHeaderName string `json:"resp_header_name,omitempty"`
}

// JavaOptions holds strongly-typed advanced Java generation options shared by UI, WebAPI, MCP, and CLI.
type JavaOptions struct {
	Container               string                  `json:"container"` // SDK server identifier normalized to lower case
	Component               string                  `json:"component"` // adapter identifier within the selected container (e.g. "filter", "jakarta_filter", "JakartaFilter")
	ServerVersion           string                  `json:"server_version,omitempty"`
	TargetJDK               int                     `json:"target_jdk"` // 6 | 8 | 11 | 17 | 21 | 25
	Debug                   bool                    `json:"debug,omitempty"`
	BypassJavaModule        bool                    `json:"by_pass_java_module,omitempty"`
	Shrink                  *bool                   `json:"shrink,omitempty"`
	LambdaSuffix            bool                    `json:"lambda_suffix,omitempty"`
	StaticInitialize        bool                    `json:"static_initialize,omitempty"`
	InjectorHelperClassName string                  `json:"injector_helper_class_name,omitempty"`
	Obfuscation             *ObfuscationOptions     `json:"obfuscation,omitempty"`
	ObfuscationScope        string                  `json:"obfuscation_scope,omitempty"`
	Packer                  string                  `json:"packer"`               // registry name, or "class" for raw injector bytes
	ShellTool               string                  `json:"shell_tool,omitempty"` // ""/"noone" (default) or "suo5"
	Suo5HeaderName          string                  `json:"suo5_header_name,omitempty"`
	Suo5HeaderValue         string                  `json:"suo5_header_value,omitempty"`
	SiteBaseIDHex           string                  `json:"site_base_id_hex,omitempty"` // optional 24-hex site identity override
	URLPattern              string                  `json:"url_pattern,omitempty"`      // e.g. "/*" or "/api/noone"
	ClassName               string                  `json:"class_name,omitempty"`       // optional custom adapter FQCN override
	TrafficMatch            *TrafficMatch           `json:"traffic_match,omitempty"`    // traffic gate configuration
	TrafficProfile          *traffic.TrafficProfile `json:"traffic_profile,omitempty"`
	Probe                   *ProbeOptions           `json:"probe,omitempty"`
}

// Request is the stdin JSON payload sent to javagen-cli.jar.
type Request struct {
	SchemaVersion           string                  `json:"schema_version"`
	Container               string                  `json:"container"`
	Component               string                  `json:"component"`
	ServerVersion           string                  `json:"server_version,omitempty"`
	TargetJDK               int                     `json:"target_jdk"`
	Debug                   bool                    `json:"debug,omitempty"`
	BypassJavaModule        bool                    `json:"by_pass_java_module,omitempty"`
	Shrink                  *bool                   `json:"shrink,omitempty"`
	LambdaSuffix            bool                    `json:"lambda_suffix,omitempty"`
	StaticInitialize        bool                    `json:"static_initialize,omitempty"`
	InjectorHelperClassName string                  `json:"injector_helper_class_name,omitempty"`
	Obfuscation             *ObfuscationOptions     `json:"obfuscation,omitempty"`
	ObfuscationScope        string                  `json:"obfuscation_scope,omitempty"`
	Packer                  string                  `json:"packer"`
	ShellTool               string                  `json:"shell_tool,omitempty"`
	Suo5HeaderName          string                  `json:"suo5_header_name,omitempty"`
	Suo5HeaderValue         string                  `json:"suo5_header_value,omitempty"`
	URLPattern              string                  `json:"url_pattern,omitempty"`
	ClassName               string                  `json:"class_name,omitempty"`
	TrafficMatch            *TrafficMatch           `json:"traffic_match,omitempty"`
	TrafficProfile          *traffic.TrafficProfile `json:"traffic_profile,omitempty"`
	Probe                   *ProbeOptions           `json:"probe,omitempty"`
	PSKHex                  string                  `json:"psk_hex"`
	SiteBaseIDHex           string                  `json:"site_base_id_hex"`
}

type ObfuscationOptions struct {
	Enabled bool `json:"enabled"`
}

// Artifact is a single generated file returned by javagen-cli.jar.
type Artifact struct {
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Encoding    string `json:"encoding"` // "utf8" | "base64"
	Content     string `json:"content"`
	SHA256      string `json:"sha256"`
}

// Response is the stdout JSON payload returned by javagen-cli.jar.
type Response struct {
	SchemaVersion      string       `json:"schema_version"`
	Protocol           string       `json:"protocol"`
	ConnectorSHA256    string       `json:"connector_sha256"`
	TrafficProfileID   string       `json:"traffic_profile_id,omitempty"`
	TrafficProfileHash string       `json:"traffic_profile_hash,omitempty"`
	Probe              *ProbeResult `json:"probe,omitempty"`
	Artifacts          []Artifact   `json:"artifacts"`
	DeployGuide        string       `json:"deploy_guide"`
	RollbackGuide      string       `json:"rollback_guide"`
}

// PackerCategory groups selectable packer names in registry order.
type PackerCategory struct {
	Name     string   `json:"name"`
	Children []string `json:"children"`
}

type ServerCatalogEntry struct {
	Name                    string   `json:"name"`
	MinimumTargetJREVersion int      `json:"minimum_target_jre_version"`
	ShellTypes              []string `json:"shell_types"`
	Suo5ShellTypes          []string `json:"suo5_shell_types,omitempty"`
}

// Status describes whether the javagen CLI runtime is available.
type Status struct {
	Available          bool                 `json:"available"`
	Dir                string               `json:"dir,omitempty"`
	ConnectorSHA256    string               `json:"connector_sha256,omitempty"`
	Reason             string               `json:"reason,omitempty"`
	JavaBin            string               `json:"java_bin,omitempty"`
	JavaVersion        string               `json:"java_version,omitempty"`
	JavaMajor          int                  `json:"java_major,omitempty"`
	JavaSource         string               `json:"java_source,omitempty"`
	ConfiguredJavaPath string               `json:"configured_java_path,omitempty"`
	BundledJRE         bool                 `json:"bundled_jre"`
	Packers            []PackerCategory     `json:"packers,omitempty"`
	Servers            []ServerCatalogEntry `json:"servers,omitempty"`
	PackersError       string               `json:"packers_error,omitempty"`
	ServersError       string               `json:"servers_error,omitempty"`
}
