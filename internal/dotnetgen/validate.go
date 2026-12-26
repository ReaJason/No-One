package dotnetgen

import (
	"regexp"
	"slices"
	"strings"

	"noone/internal/builder/hooks"
)

var (
	identifierPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	assemblyPattern   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*$`)
	httpMethodPattern = regexp.MustCompile(`^[!#$%&'*+.^_` + "`" + `|~0-9A-Za-z-]+$`)
	csharpKeywords    = map[string]struct{}{
		"abstract": {}, "as": {}, "base": {}, "bool": {}, "break": {}, "byte": {}, "case": {},
		"catch": {}, "char": {}, "checked": {}, "class": {}, "const": {}, "continue": {},
		"decimal": {}, "default": {}, "delegate": {}, "do": {}, "double": {}, "else": {},
		"enum": {}, "event": {}, "explicit": {}, "extern": {}, "false": {}, "finally": {},
		"fixed": {}, "float": {}, "for": {}, "foreach": {}, "goto": {}, "if": {},
		"implicit": {}, "in": {}, "int": {}, "interface": {}, "internal": {}, "is": {},
		"lock": {}, "long": {}, "namespace": {}, "new": {}, "null": {}, "object": {},
		"operator": {}, "out": {}, "override": {}, "params": {}, "private": {},
		"protected": {}, "public": {}, "readonly": {}, "ref": {}, "return": {},
		"sbyte": {}, "sealed": {}, "short": {}, "sizeof": {}, "stackalloc": {},
		"static": {}, "string": {}, "struct": {}, "switch": {}, "this": {},
		"throw": {}, "true": {}, "try": {}, "typeof": {}, "uint": {}, "ulong": {},
		"unchecked": {}, "unsafe": {}, "ushort": {}, "using": {}, "virtual": {},
		"void": {}, "volatile": {}, "while": {},
	}
)

func NormalizeOptions(in *hooks.DotNetOptions) (Options, error) {
	if in == nil {
		return Options{Mode: ModeBuiltin}, nil
	}
	out := Options{
		Mode:          strings.ToLower(strings.TrimSpace(in.Mode)),
		Container:     normalizeToken(in.Container),
		Component:     normalizeToken(in.Component),
		TargetVersion: strings.ToLower(strings.TrimSpace(in.TargetVersion)),
		Packer:        normalizePacker(in.Packer),
		Async:         in.Async,
		URLPattern:    strings.TrimSpace(in.URLPattern),
		RoutePattern:  strings.TrimSpace(in.RoutePattern),
		ActionName:    strings.TrimSpace(in.ActionName),
		Namespace:     strings.TrimSpace(in.Namespace),
		ClassName:     strings.TrimSpace(in.ClassName),
		AssemblyName:  strings.TrimSpace(in.AssemblyName),
	}
	if out.Mode == "" {
		out.Mode = ModeBuiltin
	}
	if out.Mode != ModeBuiltin && out.Mode != ModeAdvanced {
		return Options{}, newError("invalid_mode", "mode", "mode must be builtin or advanced")
	}
	if out.Mode == ModeBuiltin {
		return out, nil
	}
	if out.Container == "" {
		return Options{}, newError("invalid_parameter", "container", "container is required in advanced mode")
	}
	if out.Component == "" {
		return Options{}, newError("invalid_parameter", "component", "component is required in advanced mode")
	}
	tmpl, ok := FindTemplate(out.Container, out.Component)
	if !ok {
		if containsContainer(out.Container) {
			return Options{}, newError("unsupported_component", "component", "component %q is not supported by container %q", in.Component, out.Container)
		}
		return Options{}, newError("unsupported_container", "container", "unsupported container %q", in.Container)
	}
	if out.TargetVersion == "" {
		out.TargetVersion = tmpl.DefaultTargetVersion
	}
	if !slices.ContainsFunc(tmpl.TargetVersions, func(v TargetVersion) bool {
		return v.Version == out.TargetVersion
	}) {
		return Options{}, newError("unsupported_combination", "target_version",
			"target_version %q is not supported by %s/%s", out.TargetVersion, out.Container, out.Component)
	}
	if out.Packer == "" {
		out.Packer = tmpl.DefaultPacker
	}
	if !slices.ContainsFunc(tmpl.Packers, func(p PackerDefinition) bool {
		return p.ID == out.Packer
	}) {
		return Options{}, newError("unsupported_packer", "packer",
			"packer %q is not supported by %s/%s", in.Packer, out.Container, out.Component)
	}
	if out.Async && out.Component != ComponentHTTPHandler {
		return Options{}, newError("invalid_parameter", "async", "async is only supported by iis_aspnet/http_handler")
	}
	if out.ActionName != "" && out.Component != ComponentMVCController {
		return Options{}, newError("invalid_parameter", "action_name", "action_name is only supported by mvc_controller")
	}
	if out.URLPattern != "" && !validPattern(out.URLPattern) {
		return Options{}, newError("invalid_parameter", "url_pattern", "url_pattern must be a rooted HTTP path without control characters")
	}
	if out.RoutePattern != "" && !validRoutePattern(out.RoutePattern) {
		return Options{}, newError("invalid_parameter", "route_pattern", "route_pattern must be a relative or rooted route without query, fragment, traversal, or control characters")
	}
	if isRouteBasedComponent(out.Component) {
		if out.RoutePattern == "" && out.URLPattern != "" {
			out.RoutePattern = stripTrailingPathSlash(out.URLPattern)
		}
		if out.RoutePattern == "" {
			out.RoutePattern = "/api/noone"
		}
		if out.URLPattern == "" {
			out.URLPattern = "/" + strings.TrimPrefix(out.RoutePattern, "/")
		}
	} else {
		if out.URLPattern == "" && out.RoutePattern != "" {
			out.URLPattern = "/" + strings.TrimPrefix(out.RoutePattern, "/")
		}
		if out.URLPattern == "" {
			if out.Component == ComponentVirtualPath {
				out.URLPattern = "/api/noone.ashx"
			} else {
				out.URLPattern = "/api/noone"
			}
		}
	}
	out.URLPattern = stripTrailingPathSlash(out.URLPattern)
	methods, err := normalizeHTTPMethods(in.HTTPMethods)
	if err != nil {
		return Options{}, err
	}
	out.HTTPMethods = methods
	if err := validateIdentifiers(&out); err != nil {
		return Options{}, err
	}
	return out, nil
}

func NormalizeForHistory(in *hooks.DotNetOptions) (Options, error) {
	out, err := NormalizeOptions(in)
	if err != nil {
		return Options{}, err
	}
	if out.Mode != ModeAdvanced {
		return Options{}, newError("invalid_mode", "mode", "dotnetgen history requires mode advanced")
	}
	return out, nil
}

func containsContainer(container string) bool {
	return container == ContainerIIS || container == ContainerASPNETCore
}

func stripTrailingPathSlash(pattern string) string {
	for len(pattern) > 1 && strings.HasSuffix(pattern, "/") {
		pattern = strings.TrimSuffix(pattern, "/")
	}
	return pattern
}

func validPattern(pattern string) bool {
	if !strings.HasPrefix(pattern, "/") {
		return false
	}
	if strings.ContainsAny(pattern, "?#") {
		return false
	}
	for _, r := range pattern {
		if r < 0x20 || r == 0x7f || r == '\\' || r == '\r' || r == '\n' {
			return false
		}
	}
	return !slices.Contains(strings.Split(pattern, "/"), "..")
}

func validRoutePattern(pattern string) bool {
	trimmed := strings.TrimSpace(pattern)
	if trimmed == "" {
		return false
	}
	if strings.ContainsAny(trimmed, "\\?#") {
		return false
	}
	if slices.Contains(strings.Split(strings.TrimPrefix(trimmed, "/"), "/"), "..") {
		return false
	}
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func normalizeHTTPMethods(in []string) ([]string, error) {
	out := make([]string, 0, len(in))
	for _, raw := range in {
		method := strings.ToUpper(strings.TrimSpace(raw))
		if method == "" {
			continue
		}
		if !httpMethodPattern.MatchString(method) {
			return nil, newError("invalid_parameter", "http_methods", "invalid HTTP method %q", raw)
		}
		if !slices.Contains(out, method) {
			out = append(out, method)
		}
	}
	return out, nil
}

func validateIdentifiers(out *Options) error {
	if out.Namespace != "" {
		for part := range strings.SplitSeq(out.Namespace, ".") {
			if !validIdentifier(part) {
				return newError("invalid_parameter", "namespace", "namespace contains an invalid C# identifier")
			}
		}
	}
	if out.ClassName != "" {
		if !validIdentifier(out.ClassName) {
			return newError("invalid_parameter", "class_name", "class_name must be a valid C# identifier")
		}
		if out.Component == ComponentMVCController {
			out.ClassName = mvcControllerClassName(*out)
		}
	}
	if out.Component == ComponentMVCController {
		if out.ActionName == "" {
			out.ActionName = "Invoke"
		}
		if !validIdentifier(out.ActionName) {
			return newError("invalid_parameter", "action_name", "action_name must be a valid C# identifier")
		}
	}
	if out.AssemblyName != "" && !assemblyPattern.MatchString(out.AssemblyName) {
		return newError("invalid_parameter", "assembly_name", "assembly_name contains invalid characters")
	}
	return nil
}

func validIdentifier(value string) bool {
	if !identifierPattern.MatchString(value) {
		return false
	}
	_, reserved := csharpKeywords[value]
	return !reserved
}

func defaultClassName(component string) string {
	switch component {
	case ComponentHTTPModule:
		return "NoOneHttpModule"
	case ComponentHTTPHandler:
		return "NoOneHandler"
	case ComponentMVCRoute:
		return "NoOneMvcRoute"
	case ComponentMVCController:
		return "NoOneMvcController"
	case ComponentMVCFilter:
		return "NoOneMvcFilter"
	case ComponentVirtualPath:
		return "NoOneVirtualPathProvider"
	case ComponentMiddleware:
		return "NoOneMiddleware"
	case ComponentEndpoint:
		return "NoOneEndpointDataSource"
	case ComponentStartupFilter:
		return "NoOneStartupFilter"
	default:
		return "NoOneConnectorComponent"
	}
}
