package dotnetgen

import (
	"strings"

	"noone/internal/builder/hooks"
)

func iisVersions(mvc bool) []TargetVersion {
	if mvc {
		return []TargetVersion{{
			Version:              hooks.DotNetTargetNet45,
			Default:              true,
			TargetTier:           "net45_iis_ws",
			PreferredCipherSuite: 0x02,
			ConnectorVariant:     "net35-universal",
			Description:          "IIS ASP.NET Framework 4.5 connector asset",
		}}
	}
	return []TargetVersion{
		{
			Version:              hooks.DotNetTargetNet35,
			Default:              true,
			TargetTier:           "net35_baseline",
			PreferredCipherSuite: 0x02,
			ConnectorVariant:     "net35-universal",
			Description:          "IIS ASP.NET Framework 3.5 baseline connector asset",
		},
		{
			Version:              hooks.DotNetTargetNet45,
			TargetTier:           "net45_iis_ws",
			PreferredCipherSuite: 0x02,
			ConnectorVariant:     "net35-universal",
			Description:          "IIS ASP.NET Framework 4.5 connector asset with WebSocket support",
		},
	}
}

func coreVersions() []TargetVersion {
	return []TargetVersion{
		{
			Version:              hooks.DotNetTargetNet8,
			Default:              true,
			TargetTier:           "net8_modern",
			PreferredCipherSuite: 0x01,
			ConnectorVariant:     "net8-universal",
			Description:          "ASP.NET Core 8+ host with the modern connector asset",
		},
		{
			Version:              hooks.DotNetTargetNet35,
			TargetTier:           "net35_baseline",
			PreferredCipherSuite: 0x02,
			ConnectorVariant:     "net35-universal",
			Fallback:             true,
			Description:          "Connector asset compatibility fallback for ASP.NET Core 8+ hosts",
		},
	}
}

func iisPackers() []PackerDefinition {
	return []PackerDefinition{
		{
			ID:          PackerASPX,
			Label:       "ASPX Injector",
			Extension:   ".aspx",
			Description: "Single-file ASP.NET WebForms script that installs the component in memory on first request.",
			Default:     true,
		},
		{
			ID:          PackerASHX,
			Label:       "ASHX Injector",
			Extension:   ".ashx",
			Description: "Single-file ASP.NET Handler script that installs the component in memory on first request.",
		},
		{
			ID:          PackerCS,
			Label:       "Single-File C# Source",
			Extension:   ".cs",
			Description: "Self-contained C# compilation unit with embedded connector runtime for App_Code or build integration.",
		},
	}
}

func corePackers() []PackerDefinition {
	return []PackerDefinition{
		{
			ID:          PackerCS,
			Label:       "Single-File C# Source",
			Extension:   ".cs",
			Description: "Self-contained C# compilation unit with embedded connector runtime.",
			Default:     true,
		},
	}
}

func allPackers() []PackerDefinition {
	return iisPackers()
}

func packersForContainer(container string) []PackerDefinition {
	if container == ContainerASPNETCore {
		return corePackers()
	}
	return iisPackers()
}

func commonParameters() []ParameterDefinition {
	return []ParameterDefinition{
		{Name: "mode", Type: "string", Default: ModeAdvanced, Choices: []string{ModeBuiltin, ModeAdvanced}, Description: "Generator mode."},
		{Name: "container", Type: "string", Required: true, Choices: []string{ContainerIIS, ContainerASPNETCore}, Description: "Target .NET host container."},
		{Name: "component", Type: "string", Required: true, Description: "Advanced connector component template."},
		{Name: "target_version", Type: "string", Description: "Connector target version selected from the template version matrix."},
		{Name: "packer", Type: "string", Default: PackerASPX, Choices: []string{PackerASPX, PackerASHX, PackerCS}, Description: "Single-artifact output packer."},
		{Name: "url_pattern", Type: "string", Description: "Request path accepted by the generated component."},
		{Name: "route_pattern", Type: "string", Description: "MVC or endpoint route pattern.", AppliesTo: []string{ComponentMVCRoute, ComponentMVCController, ComponentEndpoint}},
		{Name: "http_methods", Type: "string[]", Description: "Accepted HTTP methods (inherits traffic profile request method when omitted)."},
		{Name: "action_name", Type: "string", Default: "Invoke", Description: "Controller action method name.", AppliesTo: []string{ComponentMVCController}},
		{Name: "namespace", Type: "string", Description: "Generated C# namespace (randomized when omitted)."},
		{Name: "class_name", Type: "string", Description: "Generated C# type name (randomized when omitted)."},
		{Name: "assembly_name", Type: "string", Description: "Optional assembly name override for host registration snippets."},
		{Name: "async", Type: "boolean", Default: false, Description: "Use an asynchronous IIS handler adapter.", AppliesTo: []string{ComponentHTTPHandler}},
	}
}

func isRouteBasedComponent(component string) bool {
	return component == ComponentMVCRoute || component == ComponentMVCController || component == ComponentEndpoint
}

func templateUsesParameter(container, component, paramName string) bool {
	_ = container
	switch paramName {
	case "url_pattern":
		return !isRouteBasedComponent(component)
	case "route_pattern":
		return isRouteBasedComponent(component)
	case "action_name":
		return component == ComponentMVCController
	case "async":
		return component == ComponentHTTPHandler
	default:
		return true
	}
}

func templateParameters(container, component string) []ParameterDefinition {
	all := commonParameters()
	filtered := make([]ParameterDefinition, 0, len(all))
	for _, param := range all {
		if templateUsesParameter(container, component, param.Name) {
			filtered = append(filtered, param)
		}
	}
	return filtered
}

func artifactExtension(packer string) string {
	switch packer {
	case PackerASPX:
		return ".aspx"
	case PackerASHX:
		return ".ashx"
	default:
		return ".cs"
	}
}

func templateArtifacts(container, component string) []string {
	packers := packersForContainer(container)
	ext := packers[0].Extension
	base := defaultClassName(component)
	if component == ComponentMVCController {
		base = mvcControllerClassName(Options{ClassName: base})
	}
	return []string{base + ext}
}

func templateDefinition(container, component, label, description string, versions []TargetVersion) TemplateDefinition {
	packers := packersForContainer(container)
	deployGuide := "Upload the generated single-file injector, request it once to install the component in memory, remove the file from disk, and verify the NNEP/4.0 handshake."
	rollbackGuide := "Remove the component from the site Container Components page or recycle the IIS application pool; delete the injector file if it remains on disk."
	if container == ContainerASPNETCore {
		deployGuide = "Add the generated self-contained .cs file to the ASP.NET Core host project, apply the registration snippet from the guide, build, and verify the NNEP/4.0 handshake."
		rollbackGuide = "Remove the registration call and generated .cs file, then rebuild and restart the host, or disable the active component from the site Container Components page."
	}
	return TemplateDefinition{
		ID:                    container + "/" + component,
		Container:             container,
		Component:             component,
		DisplayName:           label,
		Description:           description,
		TargetVersions:        append([]TargetVersion(nil), versions...),
		DefaultTargetVersion:  versions[0].Version,
		Packers:               packers,
		DefaultPacker:         packers[0].ID,
		Parameters:            templateParameters(container, component),
		Artifacts:             templateArtifacts(container, component),
		DeployGuideTemplate:   deployGuide,
		RollbackGuideTemplate: rollbackGuide,
	}
}

func templates() []TemplateDefinition {
	return []TemplateDefinition{
		templateDefinition(ContainerIIS, ComponentHTTPModule, "HTTP Module", "IIS integrated-pipeline HttpModule adapter.", iisVersions(false)),
		templateDefinition(ContainerIIS, ComponentHTTPHandler, "HTTP Handler", "Synchronous or asynchronous IIS HttpHandler adapter.", iisVersions(false)),
		templateDefinition(ContainerIIS, ComponentMVCRoute, "MVC Route", "ASP.NET MVC route installer backed by the generated handler.", iisVersions(true)),
		templateDefinition(ContainerIIS, ComponentMVCController, "MVC Controller", "ASP.NET MVC controller adapter.", iisVersions(true)),
		templateDefinition(ContainerIIS, ComponentMVCFilter, "MVC Filter", "ASP.NET MVC action filter adapter (runs only on requests matching an existing MVC Controller Action route).", iisVersions(true)),
		templateDefinition(ContainerIIS, ComponentVirtualPath, "Virtual Path Provider", "Runtime VirtualPathProvider adapter.", iisVersions(false)),
		templateDefinition(ContainerASPNETCore, ComponentMiddleware, "ASP.NET Core Middleware", "RequestDelegate middleware with a runtime enable switch.", coreVersions()),
		templateDefinition(ContainerASPNETCore, ComponentEndpoint, "ASP.NET Core Endpoint", "Mutable EndpointDataSource adapter with change-token support.", coreVersions()),
		templateDefinition(ContainerASPNETCore, ComponentMVCController, "ASP.NET Core MVC Controller", "Attribute-routed controller adapter.", coreVersions()),
		templateDefinition(ContainerASPNETCore, ComponentMVCFilter, "ASP.NET Core MVC Filter", "Asynchronous MVC action filter adapter (runs only on requests matching an existing MVC Controller Action route).", coreVersions()),
		templateDefinition(ContainerASPNETCore, ComponentStartupFilter, "ASP.NET Core Startup Filter", "StartupFilter that installs the generated middleware.", coreVersions()),
	}
}

func Catalog() CatalogResponse {
	allTemplates := templates()
	byContainer := map[string][]TemplateDefinition{}
	for _, tmpl := range allTemplates {
		byContainer[tmpl.Container] = append(byContainer[tmpl.Container], tmpl)
	}
	containers := []ContainerDefinition{
		{
			ID:             ContainerIIS,
			Label:          "IIS / ASP.NET Framework",
			DefaultTarget:  hooks.DotNetTargetNet35,
			TargetVersions: iisVersions(false),
			Components:     append([]TemplateDefinition(nil), byContainer[ContainerIIS]...),
		},
		{
			ID:             ContainerASPNETCore,
			Label:          "ASP.NET Core 8+",
			DefaultTarget:  hooks.DotNetTargetNet8,
			TargetVersions: coreVersions(),
			Components:     append([]TemplateDefinition(nil), byContainer[ContainerASPNETCore]...),
		},
	}
	return CatalogResponse{
		SchemaVersion:         SchemaVersion,
		Mode:                  ModeAdvanced,
		Containers:            containers,
		Templates:             allTemplates,
		Packers:               allPackers(),
		Parameters:            commonParameters(),
		Artifacts:             []string{"single self-contained connector artifact"},
		DeployGuideTemplate:   "1. Choose an IIS memory injector (.aspx/.ashx) or single-file C# source (.cs).\n2. Deploy or trigger the single artifact following the generated Deploy Guide.\n3. Verify the NNEP/4.0 handshake on the configured path or route.",
		RollbackGuideTemplate: "1. Disable or remove the runtime component from the site Container Components page, or remove the host registration.\n2. Delete any temporary injector file or generated source file.\n3. Confirm normal application traffic remains healthy.",
	}
}

func FindTemplate(container, component string) (TemplateDefinition, bool) {
	c := normalizeToken(container)
	cmp := normalizeToken(component)
	for _, tmpl := range templates() {
		if tmpl.Container == c && tmpl.Component == cmp {
			return tmpl, true
		}
	}
	return TemplateDefinition{}, false
}

func normalizeToken(raw string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(raw)), "-", "_")
}

func normalizePacker(raw string) string {
	token := normalizeToken(raw)
	switch token {
	case "", PackerASPX, PackerASHX, PackerCS:
		return token
	case "aspx_injector":
		return PackerASPX
	case "ashx_injector":
		return PackerASHX
	case "cs_source", "csharp":
		return PackerCS
	default:
		return token
	}
}

func mvcControllerClassName(opts Options) string {
	if strings.HasSuffix(opts.ClassName, "Controller") {
		return opts.ClassName
	}
	return opts.ClassName + "Controller"
}
