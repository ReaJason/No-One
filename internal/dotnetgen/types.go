package dotnetgen

import (
	"errors"
	"fmt"
	"strings"

	"noone/internal/builder/hooks"
)

const (
	SchemaVersion = "noone.dotnetgen.v1"
	ModeBuiltin   = "builtin"
	ModeAdvanced  = "advanced"

	PackerASPX = "aspx"
	PackerASHX = "ashx"
	PackerCS   = "cs"

	ContainerIIS           = "iis_aspnet"
	ContainerASPNETCore    = "aspnet_core"
	ComponentHTTPModule    = "http_module"
	ComponentHTTPHandler   = "http_handler"
	ComponentMVCRoute      = "mvc_route"
	ComponentMVCController = "mvc_controller"
	ComponentMVCFilter     = "mvc_filter"
	ComponentVirtualPath   = "virtual_path_provider"
	ComponentMiddleware    = "middleware"
	ComponentEndpoint      = "endpoint"
	ComponentStartupFilter = "startup_filter"
)

var ErrInvalidInput = hooks.ErrInvalidInput

type Error struct {
	Code    string `json:"error_code"`
	Message string `json:"error_message"`
	Field   string `json:"field,omitempty"`
}

func (e *Error) Error() string {
	if e.Message == "" {
		return e.Code
	}
	return e.Code + ": " + e.Message
}

func (e *Error) Unwrap() error {
	return hooks.ErrInvalidInput
}

func (e *Error) ErrorCode() string {
	if e == nil {
		return ""
	}
	return strings.TrimSpace(e.Code)
}

func newError(code, field, format string, args ...any) *Error {
	return &Error{Code: code, Field: field, Message: fmt.Sprintf(format, args...)}
}

func IsInvalidInput(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, hooks.ErrInvalidInput) {
		return true
	}
	_, ok := errors.AsType[*Error](err)
	return ok
}

type TargetVersion struct {
	Version              string `json:"version"`
	Default              bool   `json:"default"`
	TargetTier           string `json:"target_tier"`
	PreferredCipherSuite uint8  `json:"preferred_cipher_suite"`
	ConnectorVariant     string `json:"connector_variant"`
	Fallback             bool   `json:"fallback,omitempty"`
	Description          string `json:"description"`
}

type PackerDefinition struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Extension   string `json:"extension"`
	Description string `json:"description"`
	Default     bool   `json:"default,omitempty"`
}

type ParameterDefinition struct {
	Name        string   `json:"name"`
	Type        string   `json:"type"`
	Required    bool     `json:"required,omitempty"`
	Default     any      `json:"default,omitempty"`
	Choices     []string `json:"choices,omitempty"`
	Description string   `json:"description"`
	AppliesTo   []string `json:"applies_to,omitempty"`
}

type TemplateDefinition struct {
	ID                    string                `json:"id"`
	Container             string                `json:"container"`
	Component             string                `json:"component"`
	DisplayName           string                `json:"display_name"`
	Description           string                `json:"description"`
	TargetVersions        []TargetVersion       `json:"target_versions"`
	DefaultTargetVersion  string                `json:"default_target_version"`
	Packers               []PackerDefinition    `json:"packers"`
	DefaultPacker         string                `json:"default_packer"`
	Parameters            []ParameterDefinition `json:"parameters"`
	Artifacts             []string              `json:"artifacts"`
	DeployGuideTemplate   string                `json:"deploy_guide_template"`
	RollbackGuideTemplate string                `json:"rollback_guide_template"`
}

type ContainerDefinition struct {
	ID             string               `json:"id"`
	Label          string               `json:"label"`
	DefaultTarget  string               `json:"default_target_version"`
	TargetVersions []TargetVersion      `json:"target_versions"`
	Components     []TemplateDefinition `json:"components"`
}

type CatalogResponse struct {
	SchemaVersion         string                `json:"schema_version"`
	Mode                  string                `json:"mode"`
	Containers            []ContainerDefinition `json:"containers"`
	Templates             []TemplateDefinition  `json:"templates"`
	Packers               []PackerDefinition    `json:"packers"`
	Parameters            []ParameterDefinition `json:"parameters"`
	Artifacts             []string              `json:"artifacts"`
	DeployGuideTemplate   string                `json:"deploy_guide_template"`
	RollbackGuideTemplate string                `json:"rollback_guide_template"`
}

type Options struct {
	Mode          string
	Container     string
	Component     string
	TargetVersion string
	Packer        string
	Async         bool
	URLPattern    string
	RoutePattern  string
	HTTPMethods   []string
	ActionName    string
	Namespace     string
	ClassName     string
	AssemblyName  string
}

type Artifact struct {
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Encoding    string `json:"encoding"`
	Content     string `json:"content"`
	SHA256      string `json:"sha256"`
}

type Result struct {
	Profile              string
	Packer               string
	Filename             string
	ContentType          string
	Content              string
	DeployGuide          string
	RollbackGuide        string
	SHA256               string
	Artifacts            []Artifact
	TargetVersion        string
	TargetTier           string
	PreferredCipherSuite uint8
}
