package dotnetcontainer

import (
	"fmt"
	"path"
	"slices"
	"strings"
)

const (
	PluginID                    = "dotnet.container"
	InternalProbePluginID       = "dotnet.container.probe"
	InternalAspNetFrameworkID   = "dotnet.container.aspnet_framework"
	InternalMVCID               = "dotnet.container.mvc"
	InternalAspNetCoreID        = "dotnet.container.aspnet_core"
	PluginVer                   = "1.0.0"
	DefaultTimeoutMS            = 12000
	ContainerIIS                = "iis_aspnet"
	ContainerAspNetCore         = "aspnet_core"
	ContainerUnknown            = "unknown"
	RemovalRemove               = "remove"
	RemovalDisable              = "disable"
	RemovalReadonly             = "readonly"
	componentHTTPModule         = "http_module"
	componentHTTPHandler        = "http_handler"
	componentHTTPHandlerFactory = "http_handler_factory"
	componentMVCRoute           = "mvc_route"
	componentMVCController      = "mvc_controller"
	componentMVCAction          = "mvc_action"
	componentMVCFilter          = "mvc_filter"
	componentVirtualPath        = "virtual_path_provider"
	componentMiddleware         = "middleware"
	componentEndpoint           = "endpoint"
	componentStartupFilter      = "startup_filter"
)

const DefaultRollbackGuide = "Remove the temporary runtime registration, verify the component is absent, and restore the previous host registration only after confirming request handling remains healthy. Runtime container operations never edit web.config, applicationHost.config, or project files."

var AllInternalPluginIDs = []string{
	InternalProbePluginID,
	InternalAspNetFrameworkID,
	InternalMVCID,
	InternalAspNetCoreID,
}

var SupportedComponentTypes = []string{
	componentHTTPModule,
	componentHTTPHandler,
	componentHTTPHandlerFactory,
	componentMVCRoute,
	componentMVCController,
	componentMVCAction,
	componentMVCFilter,
	componentVirtualPath,
	componentMiddleware,
	componentEndpoint,
	componentStartupFilter,
}

var SupportedContainerTypes = []string{
	ContainerIIS,
	ContainerAspNetCore,
	ContainerUnknown,
}

func IsInternalPluginID(pluginID string) bool {
	return strings.HasPrefix(strings.TrimSpace(pluginID), PluginID+".")
}

type Error struct {
	Code          string `json:"error_code"`
	Message       string `json:"error_message"`
	RollbackGuide string `json:"rollback_guide,omitempty"`
}

func (e *Error) Error() string {
	if e.Message == "" {
		return e.Code
	}
	return e.Code + ": " + e.Message
}

func (e *Error) ErrorCode() string {
	if e == nil {
		return ""
	}
	return strings.TrimSpace(e.Code)
}

type ContextInfo struct {
	ApplicationPath string            `json:"application_path"`
	State           string            `json:"state,omitempty"`
	DisplayName     string            `json:"display_name,omitempty"`
	Framework       string            `json:"framework,omitempty"`
	Version         string            `json:"version,omitempty"`
	AppDomain       string            `json:"app_domain,omitempty"`
	Attributes      map[string]string `json:"attributes,omitempty"`
}

type ComponentEntry struct {
	ID                string   `json:"id"`
	Type              string   `json:"type"`
	ApplicationPath   string   `json:"application_path"`
	Scope             string   `json:"scope"`
	Name              string   `json:"name"`
	ClassName         string   `json:"class_name"`
	AssemblyName      string   `json:"assembly_name,omitempty"`
	AssemblyPath      string   `json:"assembly_path,omitempty"`
	AssemblyOnDisk    bool     `json:"assembly_on_disk"`
	Declared          bool     `json:"declared"`
	RuntimeRegistered bool     `json:"runtime_registered"`
	IsDynamic         bool     `json:"is_dynamic"`
	Order             int      `json:"order"`
	URLPattern        string   `json:"url_pattern,omitempty"`
	RoutePattern      string   `json:"route_pattern,omitempty"`
	HTTPMethods       []string `json:"http_methods,omitempty"`
	RemovalMode       string   `json:"removal_mode"`
	ActiveEndpoint    bool     `json:"active_endpoint"`
	Suspicious        bool     `json:"suspicious"`
	AnomalyReasons    []string `json:"anomaly_reasons,omitempty"`
}

type Summary struct {
	ContextCount             int            `json:"context_count"`
	TotalCount               int            `json:"total_count"`
	HTTPModuleCount          int            `json:"http_module_count"`
	HTTPHandlerCount         int            `json:"http_handler_count"`
	HTTPHandlerFactoryCount  int            `json:"http_handler_factory_count"`
	MVCRouteCount            int            `json:"mvc_route_count"`
	MVCControllerCount       int            `json:"mvc_controller_count"`
	MVCActionCount           int            `json:"mvc_action_count"`
	MVCFilterCount           int            `json:"mvc_filter_count"`
	VirtualPathProviderCount int            `json:"virtual_path_provider_count"`
	MiddlewareCount          int            `json:"middleware_count"`
	EndpointCount            int            `json:"endpoint_count"`
	StartupFilterCount       int            `json:"startup_filter_count"`
	SuspiciousCount          int            `json:"suspicious_count"`
	CountsByType             map[string]int `json:"counts_by_type"`
}

type SnapshotResponse struct {
	ContainerType string           `json:"container_type"`
	ServerInfo    string           `json:"server_info"`
	DurationMS    int64            `json:"duration_ms"`
	Removed       bool             `json:"removed,omitempty"`
	Contexts      []ContextInfo    `json:"contexts"`
	Components    []ComponentEntry `json:"components"`
	Summary       Summary          `json:"summary"`
}

type ProbeResult struct {
	ContainerType string   `json:"container_type"`
	Layers        []string `json:"layers,omitempty"`
}

type InspectRequest struct {
	ApplicationPath string `json:"application_path,omitempty"`
	ContainerType   string `json:"container_type,omitempty"`
}

type RemoveRequest struct {
	Type            string `json:"type"`
	ApplicationPath string `json:"application_path"`
	Scope           string `json:"scope,omitempty"`
	Name            string `json:"name,omitempty"`
	ClassName       string `json:"class_name,omitempty"`
	URLPattern      string `json:"url_pattern,omitempty"`
	RoutePattern    string `json:"route_pattern,omitempty"`
	Force           bool   `json:"force,omitempty"`
}

func hasControlCharacter(raw string) bool {
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func validatePatternLocator(field, raw string) error {
	if raw == "" {
		return nil
	}
	if hasControlCharacter(raw) {
		return &Error{Code: "invalid_input", Message: field + " contains a control character"}
	}
	if strings.ContainsAny(raw, "\\?#") {
		return &Error{Code: "invalid_input", Message: field + " must not contain query, fragment, or backslash"}
	}
	for part := range strings.SplitSeq(strings.TrimPrefix(raw, "/"), "/") {
		if part == ".." {
			return &Error{Code: "invalid_input", Message: field + " must not contain path traversal segments"}
		}
	}
	return nil
}

func NormalizeRouteLocator(raw string) string {
	return strings.TrimPrefix(strings.TrimSpace(raw), "/")
}

func NormalizeApplicationPath(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "/", nil
	}
	if hasControlCharacter(trimmed) {
		return "", &Error{Code: "invalid_input", Message: "application_path contains a control character"}
	}
	if strings.ContainsAny(trimmed, "\\?#") {
		return "", &Error{Code: "invalid_input", Message: "application_path must be a URL path without query, fragment, or backslash"}
	}
	if !strings.HasPrefix(trimmed, "/") {
		trimmed = "/" + trimmed
	}
	for part := range strings.SplitSeq(trimmed, "/") {
		if part == ".." {
			return "", &Error{Code: "invalid_input", Message: "application_path must not contain path traversal segments"}
		}
	}
	cleaned := path.Clean(trimmed)
	if cleaned == "." {
		cleaned = "/"
	}
	return cleaned, nil
}

func normalizeToken(raw string) string {
	lower := strings.ToLower(strings.TrimSpace(raw))
	return strings.ReplaceAll(lower, "-", "_")
}

func normalizeContainerType(raw string, allowEmpty bool) (string, error) {
	norm := normalizeToken(raw)
	if norm == "" && allowEmpty {
		return "", nil
	}
	if norm == "" {
		return "", &Error{Code: "invalid_input", Message: "container_type is required"}
	}
	if !slices.Contains(SupportedContainerTypes, norm) {
		return "", &Error{
			Code:    "unsupported_container_type",
			Message: fmt.Sprintf("unsupported container_type %q (want %s)", raw, strings.Join(SupportedContainerTypes, ", ")),
		}
	}
	return norm, nil
}

func NormalizeContainerType(raw string, allowEmpty bool) (string, error) {
	return normalizeContainerType(raw, allowEmpty)
}

func NormalizeInspectRequest(req InspectRequest) (InspectRequest, error) {
	appPath, err := NormalizeApplicationPath(req.ApplicationPath)
	if err != nil {
		return req, err
	}
	containerType, err := normalizeContainerType(req.ContainerType, true)
	if err != nil {
		return req, err
	}
	req.ApplicationPath = appPath
	req.ContainerType = containerType
	return req, nil
}

func NormalizeRemoveRequest(req RemoveRequest) (RemoveRequest, error) {
	if hasControlCharacter(req.Type) {
		return req, &Error{Code: "invalid_input", Message: "type contains a control character"}
	}
	req.Type = normalizeToken(req.Type)
	if !slices.Contains(SupportedComponentTypes, req.Type) {
		return req, &Error{
			Code:    "invalid_type",
			Message: fmt.Sprintf("unsupported component type %q (want one of %s)", req.Type, strings.Join(SupportedComponentTypes, ", ")),
		}
	}
	appPath, err := NormalizeApplicationPath(req.ApplicationPath)
	if err != nil {
		return req, err
	}
	req.ApplicationPath = appPath
	if hasControlCharacter(req.Scope) {
		return req, &Error{Code: "invalid_input", Message: "scope contains a control character"}
	}
	req.Scope = normalizeToken(req.Scope)
	if req.Scope != "" && !slices.Contains(validScopes(), req.Scope) {
		return req, &Error{
			Code:    "invalid_scope",
			Message: fmt.Sprintf("unsupported scope %q", req.Scope),
		}
	}
	if hasControlCharacter(req.Name) {
		return req, &Error{Code: "invalid_input", Message: "name contains a control character"}
	}
	if hasControlCharacter(req.ClassName) {
		return req, &Error{Code: "invalid_input", Message: "class_name contains a control character"}
	}
	req.Name = strings.TrimSpace(req.Name)
	req.ClassName = strings.TrimSpace(req.ClassName)
	req.URLPattern = strings.TrimSpace(req.URLPattern)
	req.RoutePattern = strings.TrimSpace(req.RoutePattern)
	if err := validatePatternLocator("url_pattern", req.URLPattern); err != nil {
		return req, err
	}
	if err := validatePatternLocator("route_pattern", req.RoutePattern); err != nil {
		return req, err
	}
	if missingRequiredLocator(req) {
		return req, &Error{Code: "invalid_input", Message: requiredLocatorMessage(req.Type)}
	}
	return req, nil
}

func ValidateRemoveRequest(req RemoveRequest) (RemoveRequest, error) {
	return NormalizeRemoveRequest(req)
}

func validScopes() []string {
	return []string{"application", "host", "pipeline", "module", "handler", "route", "controller", "filter", "middleware", "endpoint", "startup", "provider"}
}

func missingRequiredLocator(req RemoveRequest) bool {
	switch req.Type {
	case componentHTTPModule:
		return req.Name == ""
	case componentMVCFilter, componentVirtualPath, componentStartupFilter:
		return req.ClassName == ""
	case componentHTTPHandler, componentHTTPHandlerFactory:
		return req.Name == "" && req.URLPattern == "" && req.RoutePattern == ""
	case componentMVCRoute:
		return req.Name == "" && req.RoutePattern == ""
	case componentMVCController, componentMVCAction:
		return req.ClassName == ""
	case componentMiddleware:
		return req.Name == "" && req.ClassName == ""
	case componentEndpoint:
		return req.Name == "" && req.RoutePattern == ""
	default:
		return true
	}
}

func requiredLocatorMessage(compType string) string {
	switch compType {
	case componentHTTPModule:
		return "http_module requires name"
	case componentHTTPHandler, componentHTTPHandlerFactory:
		return "http_handler requires name or route_pattern"
	case componentMVCRoute:
		return "mvc_route requires name or route_pattern"
	case componentMVCController, componentMVCAction:
		return "mvc_controller or mvc_action requires class_name"
	case componentMVCFilter, componentStartupFilter:
		return compType + " requires class_name"
	case componentVirtualPath:
		return "virtual_path_provider requires class_name"
	case componentMiddleware:
		return "middleware requires name or class_name"
	case componentEndpoint:
		return "endpoint requires route_pattern or name"
	default:
		return "required component locator is missing"
	}
}

func variantForContainer(containerType string) string {
	if normalizeToken(containerType) == ContainerAspNetCore {
		return "net8-universal"
	}
	return "net35-universal"
}

func VariantForLayer(pluginID, containerType string) string {
	container := normalizeToken(containerType)
	switch strings.TrimSpace(pluginID) {
	case InternalMVCID:
		if container == ContainerAspNetCore {
			return "net8-universal"
		}
		return "net35-universal"
	case InternalAspNetCoreID:
		return "net8-universal"
	default:
		return variantForContainer(container)
	}
}

func ValidateComponentForContainer(compType, containerType string) error {
	component := normalizeToken(compType)
	if !slices.Contains(SupportedComponentTypes, component) {
		return &Error{
			Code:    "invalid_type",
			Message: fmt.Sprintf("unsupported component type %q", compType),
		}
	}
	container := normalizeToken(containerType)
	allowed := false
	switch container {
	case ContainerIIS:
		switch component {
		case componentHTTPModule, componentHTTPHandler, componentHTTPHandlerFactory,
			componentMVCRoute, componentMVCController, componentMVCAction,
			componentMVCFilter, componentVirtualPath:
			allowed = true
		}
	case ContainerAspNetCore:
		switch component {
		case componentMiddleware, componentEndpoint, componentMVCController,
			componentMVCAction, componentMVCFilter, componentStartupFilter:
			allowed = true
		}
	}
	if allowed {
		return nil
	}
	return &Error{
		Code: "unsupported_operation",
		Message: fmt.Sprintf(
			"component type %q is not supported by container_type %q",
			component,
			container,
		),
	}
}

func OwningPluginForComponentType(compType, containerType string) (variantID, internalPluginID string) {
	container := normalizeToken(containerType)
	switch normalizeToken(compType) {
	case componentHTTPModule, componentHTTPHandler, componentHTTPHandlerFactory, componentVirtualPath:
		return "net35-universal", InternalAspNetFrameworkID
	case componentMVCController, componentMVCAction, componentMVCFilter:
		if container == ContainerAspNetCore {
			return "net8-universal", InternalMVCID
		}
		return "net35-universal", InternalMVCID
	case componentMVCRoute:
		return "net35-universal", InternalMVCID
	case componentMiddleware, componentEndpoint, componentStartupFilter:
		return "net8-universal", InternalAspNetCoreID
	default:
		return "", ""
	}
}

func InternalPluginForLayer(layer string) string {
	for _, pluginID := range AllInternalPluginIDs {
		suffix := strings.TrimPrefix(pluginID, PluginID+".")
		if strings.EqualFold(strings.TrimSpace(layer), suffix) {
			return pluginID
		}
	}
	return ""
}

func LayersForContainer(containerType string, mvcAvailable bool) []string {
	var layers []string
	switch normalizeToken(containerType) {
	case ContainerIIS:
		layers = append(layers, "aspnet_framework")
	case ContainerAspNetCore:
		layers = append(layers, "aspnet_core")
	}
	if mvcAvailable && normalizeToken(containerType) != ContainerUnknown {
		layers = append(layers, "mvc")
	}
	return layers
}

func OwningVariantForComponentType(compType string) (variantID, internalPluginID string) {
	return OwningPluginForComponentType(compType, ContainerIIS)
}
