package dotnetgen

import (
	"context"
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"noone/internal/builder/hooks"
	"noone/internal/comm/traffic"
)

func TestCatalogExposesCompleteTemplateMatrix(t *testing.T) {
	catalog := Catalog()
	if catalog.SchemaVersion != SchemaVersion || len(catalog.Containers) != 2 || len(catalog.Templates) != 11 {
		t.Fatalf("unexpected catalog metadata: %+v", catalog)
	}
	if len(catalog.Packers) != 3 || len(catalog.Artifacts) != 1 {
		t.Fatalf("unexpected catalog packers/artifacts: packers=%+v artifacts=%+v", catalog.Packers, catalog.Artifacts)
	}
	for _, tmpl := range catalog.Templates {
		if tmpl.DefaultTargetVersion == "" || len(tmpl.TargetVersions) == 0 || len(tmpl.Artifacts) != 1 {
			t.Errorf("template %s has incomplete metadata: %+v", tmpl.ID, tmpl)
		}
		if tmpl.DefaultPacker == "" || len(tmpl.Packers) == 0 {
			t.Errorf("template %s missing packers: %+v", tmpl.ID, tmpl)
		}
		if tmpl.Container == ContainerIIS && (tmpl.DefaultPacker != PackerASPX || len(tmpl.Packers) != 3) {
			t.Errorf("IIS template %s packers = %+v, default = %q", tmpl.ID, tmpl.Packers, tmpl.DefaultPacker)
		}
		if tmpl.Container == ContainerASPNETCore && (tmpl.DefaultPacker != PackerCS || len(tmpl.Packers) != 1) {
			t.Errorf("Core template %s packers = %+v, default = %q", tmpl.ID, tmpl.Packers, tmpl.DefaultPacker)
		}
	}
}

func TestNormalizeOptionsRejectsInvalidCombinations(t *testing.T) {
	cases := []struct {
		name string
		opts hooks.DotNetOptions
		code string
	}{
		{"unknown container", hooks.DotNetOptions{Mode: ModeAdvanced, Container: "owin", Component: ComponentMiddleware}, "unsupported_container"},
		{"unsupported component", hooks.DotNetOptions{Mode: ModeAdvanced, Container: ContainerIIS, Component: ComponentMiddleware}, "unsupported_component"},
		{"mvc net35", hooks.DotNetOptions{Mode: ModeAdvanced, Container: ContainerIIS, Component: ComponentMVCRoute, TargetVersion: "net35"}, "unsupported_combination"},
		{"unsupported packer core aspx", hooks.DotNetOptions{Mode: ModeAdvanced, Container: ContainerASPNETCore, Component: ComponentMiddleware, Packer: PackerASPX}, "unsupported_packer"},
		{"unsupported packer core ashx", hooks.DotNetOptions{Mode: ModeAdvanced, Container: ContainerASPNETCore, Component: ComponentMiddleware, Packer: PackerASHX}, "unsupported_packer"},
		{"unknown packer", hooks.DotNetOptions{Mode: ModeAdvanced, Container: ContainerIIS, Component: ComponentHTTPModule, Packer: "dll"}, "unsupported_packer"},
		{"async non handler", hooks.DotNetOptions{Mode: ModeAdvanced, Container: ContainerIIS, Component: ComponentHTTPModule, Async: true}, "invalid_parameter"},
		{"action non controller", hooks.DotNetOptions{Mode: ModeAdvanced, Container: ContainerIIS, Component: ComponentHTTPModule, ActionName: "Execute"}, "invalid_parameter"},
		{"invalid action identifier", hooks.DotNetOptions{Mode: ModeAdvanced, Container: ContainerASPNETCore, Component: ComponentMVCController, ActionName: "123Invalid"}, "invalid_parameter"},
		{"traversal url", hooks.DotNetOptions{Mode: ModeAdvanced, Container: ContainerIIS, Component: ComponentHTTPHandler, URLPattern: "/api/../secret"}, "invalid_parameter"},
		{"query in route", hooks.DotNetOptions{Mode: ModeAdvanced, Container: ContainerASPNETCore, Component: ComponentEndpoint, RoutePattern: "/api/noone?x=1"}, "invalid_parameter"},
		{"fragment in route", hooks.DotNetOptions{Mode: ModeAdvanced, Container: ContainerIIS, Component: ComponentMVCRoute, TargetVersion: "net45", RoutePattern: "api/noone#frag"}, "invalid_parameter"},
		{"invalid namespace", hooks.DotNetOptions{Mode: ModeAdvanced, Container: ContainerASPNETCore, Component: ComponentMiddleware, Namespace: "Lab..Web"}, "invalid_parameter"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NormalizeOptions(&tc.opts)
			if err == nil || !strings.Contains(err.Error(), tc.code) {
				t.Fatalf("NormalizeOptions() error = %v, want code %s", err, tc.code)
			}
		})
	}
}

func TestGeneratedSingleArtifactAndOptions(t *testing.T) {
	opts := hooks.DotNetOptions{
		Mode:          ModeAdvanced,
		Container:     ContainerASPNETCore,
		Component:     ComponentMiddleware,
		TargetVersion: hooks.DotNetTargetNet8,
		Packer:        PackerCS,
		RoutePattern:  "/api/lab",
		HTTPMethods:   []string{"post"},
		Namespace:     "Lab.Web",
		ClassName:     "LabMiddleware",
		AssemblyName:  "Lab.Web.Connector",
	}
	result, err := Generate(GenerateRequest{
		PSKHex:         strings.Repeat("11", 32),
		KeyTag:         "123456789abc",
		SiteBaseIDHex:  strings.Repeat("22", 12),
		TrafficProfile: traffic.DefaultTrafficProfile(),
		Options:        &opts,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Profile != "aspnet_core/middleware" || result.Packer != PackerCS || result.TargetTier != "net8_modern" || result.PreferredCipherSuite != 0x01 || len(result.Artifacts) != 1 {
		t.Fatalf("unexpected generation result: %+v", result)
	}
	if result.Filename != "LabMiddleware.cs" || result.Artifacts[0].Filename != "LabMiddleware.cs" {
		t.Fatalf("filename = %q / %q, want LabMiddleware.cs", result.Filename, result.Artifacts[0].Filename)
	}
	if result.Content != result.Artifacts[0].Content || result.SHA256 != result.Artifacts[0].SHA256 {
		t.Fatalf("primary result fields do not match artifacts[0]")
	}
	for _, expected := range []string{
		"namespace Lab.Web",
		"class LabMiddleware",
		"public bool Enabled",
		"RegisterOnce(this)",
		"Interlocked.Exchange",
		"namespace NoOne.Management",
		"public static class NoOneManagementExtensions",
	} {
		if !strings.Contains(result.Content, expected) {
			t.Errorf("single artifact missing %q", expected)
		}
	}
	if !strings.Contains(result.DeployGuide, "Registration: app.Use(next => Lab.Web.LabMiddleware.Register(next));") {
		t.Fatalf("deploy guide missing Registration snippet:\n%s", result.DeployGuide)
	}
}

func TestRandomIdentityAndTrafficProfileMethodInheritance(t *testing.T) {
	tp := traffic.DefaultTrafficProfile()
	tp.Request.Method = "GET"
	tp.Request.Carrier = traffic.CarrierSpec{Type: traffic.CarrierQuery, FieldName: "q"}
	tp.Request.Encoding = traffic.EncodingBase64URL
	res, err := Generate(GenerateRequest{
		PSKHex:         strings.Repeat("33", 32),
		KeyTag:         "abcdef123456",
		SiteBaseIDHex:  strings.Repeat("44", 12),
		TrafficProfile: tp,
		Options: &hooks.DotNetOptions{
			Mode:      ModeAdvanced,
			Container: ContainerIIS,
			Component: ComponentHTTPModule,
		},
	})
	if err != nil {
		t.Fatalf("Generate IIS default aspx: %v", err)
	}
	if len(res.Artifacts) != 1 || res.Packer != PackerASPX || !strings.HasSuffix(res.Filename, "Module.aspx") {
		t.Fatalf("unexpected random IIS artifact: packer=%q filename=%q count=%d", res.Packer, res.Filename, len(res.Artifacts))
	}
	for _, forbidden := range []string{"System.Web.", "Microsoft.AspNetCore.", "Microsoft.Extensions."} {
		if strings.Contains(res.DeployGuide, "Component Class: "+forbidden) {
			t.Fatalf("randomized namespace uses protected framework prefix %q:\n%s", forbidden, res.DeployGuide)
		}
	}
	if !strings.Contains(res.Content, `"GET"`) || !strings.Contains(res.DeployGuide, "HTTP Methods: GET") {
		t.Fatalf("generated artifact did not inherit TrafficProfile GET method:\n%s", res.DeployGuide)
	}
}

func TestASPNetCoreNet35FallbackKeepsHostContractAndConnectorFallback(t *testing.T) {
	opts := hooks.DotNetOptions{
		Mode:          ModeAdvanced,
		Container:     ContainerASPNETCore,
		Component:     ComponentMiddleware,
		TargetVersion: hooks.DotNetTargetNet35,
		RoutePattern:  "/api/lab",
		HTTPMethods:   []string{"POST"},
		Namespace:     "Lab.Web",
		ClassName:     "LabMiddleware",
		AssemblyName:  "Lab.Web.Connector",
	}
	result, err := Generate(GenerateRequest{
		PSKHex:         strings.Repeat("11", 32),
		KeyTag:         "123456789abc",
		SiteBaseIDHex:  strings.Repeat("22", 12),
		TrafficProfile: traffic.DefaultTrafficProfile(),
		Options:        &opts,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.TargetVersion != hooks.DotNetTargetNet35 || result.TargetTier != "net35_baseline" || result.PreferredCipherSuite != 0x02 || len(result.Artifacts) != 1 {
		t.Fatalf("fallback metadata = %+v", result)
	}
	if !strings.Contains(result.Content, "using Microsoft.AspNetCore.Http;") || !strings.Contains(result.Content, "public static RequestDelegate Register(RequestDelegate next)") {
		t.Fatalf("fallback component changed host contract: %s", result.Content)
	}
	if !strings.Contains(result.DeployGuide, "net35-universal") {
		t.Fatalf("fallback deployment guide missing connector variant: %s", result.DeployGuide)
	}
}

func TestAsyncHandlerRegistersOnce(t *testing.T) {
	opts := hooks.DotNetOptions{
		Mode:          ModeAdvanced,
		Container:     ContainerIIS,
		Component:     ComponentHTTPHandler,
		TargetVersion: hooks.DotNetTargetNet45,
		Packer:        PackerCS,
		Async:         true,
		URLPattern:    "/api/lab",
		HTTPMethods:   []string{"POST"},
		Namespace:     "Lab.Web",
		ClassName:     "LabAsyncHandler",
		AssemblyName:  "Lab.Web.Connector",
	}
	result, err := Generate(GenerateRequest{
		PSKHex:         strings.Repeat("11", 32),
		KeyTag:         "123456789abc",
		SiteBaseIDHex:  strings.Repeat("22", 12),
		TrafficProfile: traffic.DefaultTrafficProfile(),
		Options:        &opts,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(result.Content, "Interlocked.Exchange"); got != 1 {
		t.Fatalf("async handler Interlocked.Exchange count = %d, want 1", got)
	}
}

func TestControllerActionNameVirtualPathDefaultAndStartupFilterGate(t *testing.T) {
	iisCtrl, err := Generate(GenerateRequest{
		PSKHex:         strings.Repeat("11", 32),
		KeyTag:         "123456789abc",
		SiteBaseIDHex:  strings.Repeat("22", 12),
		TrafficProfile: traffic.DefaultTrafficProfile(),
		Options: &hooks.DotNetOptions{
			Mode:          ModeAdvanced,
			Container:     ContainerIIS,
			Component:     ComponentMVCController,
			TargetVersion: hooks.DotNetTargetNet45,
			Packer:        PackerCS,
			ActionName:    "DispatchFrame",
			ClassName:     "LabEntry",
		},
	})
	if err != nil {
		t.Fatalf("Generate IIS controller: %v", err)
	}
	if !strings.Contains(iisCtrl.Content, "public ActionResult DispatchFrame()") {
		t.Fatalf("IIS controller missing custom action method:\n%s", iisCtrl.Content)
	}
	if !strings.Contains(iisCtrl.DeployGuide, `action = "DispatchFrame"`) {
		t.Fatalf("IIS controller deploy guide missing custom action:\n%s", iisCtrl.DeployGuide)
	}

	coreCtrl, err := Generate(GenerateRequest{
		PSKHex:         strings.Repeat("11", 32),
		KeyTag:         "123456789abc",
		SiteBaseIDHex:  strings.Repeat("22", 12),
		TrafficProfile: traffic.DefaultTrafficProfile(),
		Options: &hooks.DotNetOptions{
			Mode:          ModeAdvanced,
			Container:     ContainerASPNETCore,
			Component:     ComponentMVCController,
			TargetVersion: hooks.DotNetTargetNet8,
			ActionName:    "HandleRpcAsync",
			ClassName:     "LabCoreEntry",
		},
	})
	if err != nil {
		t.Fatalf("Generate Core controller: %v", err)
	}
	if !strings.Contains(coreCtrl.Content, "public async Task<IActionResult> HandleRpcAsync()") {
		t.Fatalf("Core controller missing custom action method:\n%s", coreCtrl.Content)
	}

	vppNorm, err := NormalizeOptions(&hooks.DotNetOptions{
		Mode:      ModeAdvanced,
		Container: ContainerIIS,
		Component: ComponentVirtualPath,
	})
	if err != nil {
		t.Fatalf("NormalizeOptions VPP: %v", err)
	}
	if vppNorm.URLPattern != "/api/noone.ashx" {
		t.Fatalf("VPP default URLPattern = %q, want /api/noone.ashx", vppNorm.URLPattern)
	}

	startup, err := Generate(GenerateRequest{
		PSKHex:         strings.Repeat("11", 32),
		KeyTag:         "123456789abc",
		SiteBaseIDHex:  strings.Repeat("22", 12),
		TrafficProfile: traffic.DefaultTrafficProfile(),
		Options: &hooks.DotNetOptions{
			Mode:          ModeAdvanced,
			Container:     ContainerASPNETCore,
			Component:     ComponentStartupFilter,
			TargetVersion: hooks.DotNetTargetNet8,
			URLPattern:    "/api/startup-gate",
			HTTPMethods:   []string{"POST"},
		},
	})
	if err != nil {
		t.Fatalf("Generate Core startup_filter: %v", err)
	}
	if !strings.Contains(startup.Content, `StartsWithSegments("/api/startup-gate")`) || !strings.Contains(startup.Content, "Matches(context)") {
		t.Fatalf("startup_filter missing URL/method gate:\n%s", startup.Content)
	}
}

func TestGeneratedTemplatesCompile(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping generated template compilation in short mode")
	}
	dotnetBin, err := exec.LookPath("dotnet")
	if err != nil {
		t.Skip("dotnet not installed")
	}
	for _, tmpl := range Catalog().Templates {
		for _, packer := range tmpl.Packers {
			t.Run(tmpl.ID+"/"+packer.ID, func(t *testing.T) {
				opts := hooks.DotNetOptions{
					Mode:          ModeAdvanced,
					Container:     tmpl.Container,
					Component:     tmpl.Component,
					TargetVersion: tmpl.DefaultTargetVersion,
					Packer:        packer.ID,
					Async:         tmpl.Component == ComponentHTTPHandler,
					URLPattern:    "/api/lab",
					RoutePattern:  "/api/lab/{id}",
					HTTPMethods:   []string{"POST"},
					Namespace:     "Lab.Web",
					ClassName:     "Lab" + testClassName(tmpl.Component),
					AssemblyName:  "Lab.Web.Generated",
				}
				compileGeneratedTemplate(t, dotnetBin, opts)
			})
		}
	}
	t.Run("aspnet_core/middleware/net35/cs", func(t *testing.T) {
		compileGeneratedTemplate(t, dotnetBin, hooks.DotNetOptions{
			Mode:          ModeAdvanced,
			Container:     ContainerASPNETCore,
			Component:     ComponentMiddleware,
			TargetVersion: hooks.DotNetTargetNet35,
			Packer:        PackerCS,
			RoutePattern:  "/api/lab",
			HTTPMethods:   []string{"POST"},
			Namespace:     "Lab.Web",
			ClassName:     "LabMiddleware",
			AssemblyName:  "Lab.Web.Generated",
		})
	})
}

var (
	reAspxImport = regexp.MustCompile(`<%@\s*Import\s+Namespace="([^"]+)"\s*%>`)
	reAspxScript = regexp.MustCompile(`(?s)<script\s+runat="server"\s*>(.*)</script>`)
)

func wrapAspxForCompilation(content string) (string, error) {
	imports := reAspxImport.FindAllStringSubmatch(content, -1)
	scriptMatch := reAspxScript.FindStringSubmatch(content)
	if scriptMatch == nil {
		return "", fmt.Errorf("aspx missing <script runat=\"server\"> block")
	}
	var b strings.Builder
	for _, m := range imports {
		b.WriteString("using ")
		b.WriteString(m[1])
		b.WriteString(";\n")
	}
	b.WriteString("using System.Web.UI;\n\n")
	b.WriteString("public class __AspxCompileHost : Page\n{\n")
	b.WriteString(strings.TrimSpace(scriptMatch[1]))
	b.WriteString("\n}\n")
	return b.String(), nil
}

func testProjectXML(opts Options, sourceFile string) string {
	if opts.Container == ContainerASPNETCore {
		return `<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <TargetFramework>net8.0</TargetFramework>
    <LangVersion>latest</LangVersion>
    <AssemblyName>` + html.EscapeString(opts.AssemblyName) + `</AssemblyName>
    <Nullable>disable</Nullable>
    <ImplicitUsings>disable</ImplicitUsings>
    <EnableDefaultCompileItems>false</EnableDefaultCompileItems>
    <Optimize>true</Optimize>
  </PropertyGroup>
  <ItemGroup>
    <FrameworkReference Include="Microsoft.AspNetCore.App" />
    <Compile Include="` + html.EscapeString(sourceFile) + `" />
  </ItemGroup>
</Project>
`
	}
	framework := "net35"
	lang := "3"
	extra := ""
	if opts.TargetVersion == hooks.DotNetTargetNet45 {
		framework = "net45"
		lang = "4"
	}
	if opts.Component == ComponentMVCRoute || opts.Component == ComponentMVCController || opts.Component == ComponentMVCFilter {
		extra = "    <PackageReference Include=\"Microsoft.AspNet.Mvc\" Version=\"5.2.9\" PrivateAssets=\"all\" />\n"
	}
	return `<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <TargetFramework>` + framework + `</TargetFramework>
    <LangVersion>` + lang + `</LangVersion>
    <AssemblyName>` + html.EscapeString(opts.AssemblyName) + `</AssemblyName>
    <DebugType>none</DebugType>
    <DebugSymbols>false</DebugSymbols>
    <GenerateAssemblyInfo>false</GenerateAssemblyInfo>
    <EnableDefaultCompileItems>false</EnableDefaultCompileItems>
    <Optimize>true</Optimize>
  </PropertyGroup>
  <ItemGroup>
    <Reference Include="System.Web" />
    <Reference Include="System.Web.Abstractions" />
    <Reference Include="System.Web.Routing" />
` + extra + `    <Compile Include="` + html.EscapeString(sourceFile) + `" />
    <PackageReference Include="Microsoft.NETFramework.ReferenceAssemblies.` + framework + `" Version="1.0.3" PrivateAssets="all" />
  </ItemGroup>
</Project>
`
}

func compileGeneratedTemplate(t *testing.T, dotnetBin string, opts hooks.DotNetOptions) {
	t.Helper()
	norm, err := NormalizeOptions(&opts)
	if err != nil {
		t.Fatal(err)
	}
	result, genErr := Generate(GenerateRequest{
		PSKHex:         strings.Repeat("11", 32),
		KeyTag:         "123456789abc",
		SiteBaseIDHex:  strings.Repeat("22", 12),
		TrafficProfile: traffic.DefaultTrafficProfile(),
		Options:        &opts,
	})
	if genErr != nil {
		t.Fatal(genErr)
	}
	if len(result.Artifacts) != 1 {
		t.Fatalf("artifacts count = %d, want 1", len(result.Artifacts))
	}
	source := result.Artifacts[0].Content
	sourceFile := "CompiledArtifact.cs"
	switch norm.Packer {
	case PackerCS:
		sourceFile = result.Artifacts[0].Filename
	case PackerASHX:
		source = stripAshxDirective(source)
	case PackerASPX:
		wrapped, wrapErr := wrapAspxForCompilation(source)
		if wrapErr != nil {
			t.Fatal(wrapErr)
		}
		source = wrapped
	}

	dir := t.TempDir()
	if writeErr := os.WriteFile(filepath.Join(dir, sourceFile), []byte(source), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	project := filepath.Join(dir, "TestBuild.csproj")
	if writeErr := os.WriteFile(project, []byte(testProjectXML(resolveIdentity(norm), sourceFile)), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, dotnetBin, "build", "--nologo", "-c", "Release", project)
	output, buildErr := cmd.CombinedOutput()
	if buildErr != nil {
		t.Fatalf("generated template (%s/%s) failed to compile: %v\n%s", norm.Component, norm.Packer, buildErr, output)
	}
}

func testClassName(component string) string {
	parts := strings.Split(component, "_")
	for index, part := range parts {
		if part == "" {
			continue
		}
		parts[index] = strings.ToUpper(part[:1]) + part[1:]
	}
	return strings.Join(parts, "")
}
