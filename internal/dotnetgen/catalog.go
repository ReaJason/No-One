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

func commonParameters() []ParameterDefinition {
	return []ParameterDefinition{
		{Name: "mode", Type: "string", Default: ModeAdvanced, Choices: []string{ModeBuiltin, ModeAdvanced}, Description: "Generator mode."},
		{Name: "container", Type: "string", Required: true, Choices: []string{ContainerIIS, ContainerASPNETCore}, Description: "Target .NET host container."},
		{Name: "component", Type: "string", Required: true, Description: "Advanced connector component template."},
		{Name: "target_version", Type: "string", Description: "Connector target version selected from the template version matrix."},
		{Name: "url_pattern", Type: "string", Description: "Request path accepted by the generated component."},
		{Name: "route_pattern", Type: "string", Description: "MVC or endpoint route pattern.", AppliesTo: []string{ComponentMVCRoute, ComponentMVCController, ComponentEndpoint}},
		{Name: "http_methods", Type: "string[]", Description: "Accepted HTTP methods."},
		{Name: "action_name", Type: "string", Default: "Invoke", Description: "Controller action method name.", AppliesTo: []string{ComponentMVCController}},
		{Name: "namespace", Type: "string", Description: "Generated C# namespace."},
		{Name: "class_name", Type: "string", Description: "Generated C# type name."},
		{Name: "assembly_name", Type: "string", Description: "Generated assembly and project name."},
		{Name: "async", Type: "boolean", Default: false, Description: "Use an asynchronous IIS handler adapter.", AppliesTo: []string{ComponentHTTPHandler}},
	}
}

func templateUsesParameter(container, component, paramName string) bool {
	switch paramName {
	case "url_pattern":
		if container == ContainerASPNETCore && (component == ComponentEndpoint || component == ComponentMVCController) {
			return false
		}
		return true
	case "route_pattern":
		return component == ComponentMVCRoute || component == ComponentMVCController || component == ComponentEndpoint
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

func templateArtifacts(container, component string) []string {
	registration := registrationFilename(Options{Container: container, Component: component})
	return []string{
		"GeneratedComponent.cs",
		"ConnectorRuntime.cs",
		"GeneratedComponent.csproj",
		registration,
		"DEPLOYMENT.md",
		"ROLLBACK.md",
	}
}

func templateDefinition(container, component, label, description string, versions []TargetVersion) TemplateDefinition {
	return TemplateDefinition{
		ID:                    container + "/" + component,
		Container:             container,
		Component:             component,
		DisplayName:           label,
		Description:           description,
		TargetVersions:        append([]TargetVersion(nil), versions...),
		DefaultTargetVersion:  versions[0].Version,
		Parameters:            templateParameters(container, component),
		Artifacts:             templateArtifacts(container, component),
		DeployGuideTemplate:   "Build the generated project offline, verify the connector SHA-256, merge the host registration fragment, and verify the NNEP/4.0 handshake.",
		RollbackGuideTemplate: "Remove the generated registration fragment, unload or delete the generated assembly, and restore the prior component registration.",
	}
}

func templates() []TemplateDefinition {
	return []TemplateDefinition{
		templateDefinition(ContainerIIS, ComponentHTTPModule, "HTTP Module", "IIS integrated-pipeline HttpModule adapter.", iisVersions(false)),
		templateDefinition(ContainerIIS, ComponentHTTPHandler, "HTTP Handler", "Synchronous or asynchronous IIS HttpHandler adapter.", iisVersions(false)),
		templateDefinition(ContainerIIS, ComponentMVCRoute, "MVC Route", "ASP.NET MVC route installer backed by the generated handler.", iisVersions(true)),
		templateDefinition(ContainerIIS, ComponentMVCController, "MVC Controller", "ASP.NET MVC controller adapter.", iisVersions(true)),
		templateDefinition(ContainerIIS, ComponentMVCFilter, "MVC Filter", "ASP.NET MVC action filter adapter.", iisVersions(true)),
		templateDefinition(ContainerIIS, ComponentVirtualPath, "Virtual Path Provider", "Runtime VirtualPathProvider adapter.", iisVersions(false)),
		templateDefinition(ContainerASPNETCore, ComponentMiddleware, "ASP.NET Core Middleware", "RequestDelegate middleware with a runtime enable switch.", coreVersions()),
		templateDefinition(ContainerASPNETCore, ComponentEndpoint, "ASP.NET Core Endpoint", "Mutable EndpointDataSource adapter with change-token support.", coreVersions()),
		templateDefinition(ContainerASPNETCore, ComponentMVCController, "ASP.NET Core MVC Controller", "Attribute-routed controller adapter.", coreVersions()),
		templateDefinition(ContainerASPNETCore, ComponentMVCFilter, "ASP.NET Core MVC Filter", "Asynchronous MVC action filter adapter.", coreVersions()),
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
		SchemaVersion: SchemaVersion,
		Mode:          ModeAdvanced,
		Containers:    containers,
		Templates:     allTemplates,
		Parameters:    commonParameters(),
		Artifacts: []string{
			"generated source",
			"embedded connector runtime source",
			"project configuration",
			"host registration fragment",
			"deployment guide",
			"rollback guide",
		},
		DeployGuideTemplate:   "1. Restore dependencies into the offline build cache.\n2. Run dotnet build --configuration Release --no-restore.\n3. Verify the output assembly and connector SHA-256.\n4. Merge the registration fragment.\n5. Confirm the NNEP/4.0 handshake.",
		RollbackGuideTemplate: "1. Remove the registration fragment.\n2. Unload or remove the generated assembly.\n3. Restore the previous component configuration.\n4. Confirm the prior request path remains healthy.",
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

func mvcControllerClassName(opts Options) string {
	if strings.HasSuffix(opts.ClassName, "Controller") {
		return opts.ClassName
	}
	return opts.ClassName + "Controller"
}

func registrationFilename(opts Options) string {
	if opts.Container == ContainerIIS && (opts.Component == ComponentHTTPModule || opts.Component == ComponentHTTPHandler) {
		return "registration.fragment.xml"
	}
	return "registration.fragment.cs"
}

func registrationContentType(filename string) string {
	if strings.HasSuffix(filename, ".xml") {
		return "application/xml; charset=utf-8"
	}
	return "text/plain; charset=utf-8"
}
