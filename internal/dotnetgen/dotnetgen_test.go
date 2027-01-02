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
	"sync"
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

	coreFilter, err := Generate(GenerateRequest{
		PSKHex:         strings.Repeat("11", 32),
		KeyTag:         "123456789abc",
		SiteBaseIDHex:  strings.Repeat("22", 12),
		TrafficProfile: traffic.DefaultTrafficProfile(),
		Options: &hooks.DotNetOptions{
			Mode:          ModeAdvanced,
			Container:     ContainerASPNETCore,
			Component:     ComponentMVCFilter,
			TargetVersion: hooks.DotNetTargetNet8,
			ClassName:     "LabCoreFilter",
		},
	})
	if err != nil {
		t.Fatalf("Generate Core MVC filter: %v", err)
	}
	if !strings.Contains(coreFilter.DeployGuide, "existing MVC Controller Action route") ||
		!strings.Contains(coreFilter.DeployGuide, "Middleware") {
		t.Fatalf("ASP.NET Core MVC Filter deploy guide missing routing caveat:\n%s", coreFilter.DeployGuide)
	}
	if strings.Contains(coreFilter.RollbackGuide, "dotnet.container") {
		t.Fatalf("rollback guide still mentions internal plugin id dotnet.container:\n%s", coreFilter.RollbackGuide)
	}
	cat := Catalog()
	if strings.Contains(cat.RollbackGuideTemplate, "dotnet.container") {
		t.Fatalf("catalog rollback guide still mentions dotnet.container: %s", cat.RollbackGuideTemplate)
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

type dotnetGenRestoreEntry struct {
	once   sync.Once
	objDir string
	err    error
}

var (
	dotnetGenRestoreMu      sync.Mutex
	dotnetGenRestoreRoot    string
	dotnetGenRestoreRootErr error
	dotnetGenRestoreEntries = map[string]*dotnetGenRestoreEntry{}
)

func ensureDotNetGenRestoredObj(dotnetBin, profileKey, projName, restoreProjectXML string) (string, error) {
	dotnetGenRestoreMu.Lock()
	if dotnetGenRestoreRoot == "" && dotnetGenRestoreRootErr == nil {
		dotnetGenRestoreRoot, dotnetGenRestoreRootErr = os.MkdirTemp("", "noone-dotnetgen-restore-*")
	}
	rootDir := dotnetGenRestoreRoot
	rootErr := dotnetGenRestoreRootErr
	entry := dotnetGenRestoreEntries[profileKey]
	if entry == nil {
		entry = &dotnetGenRestoreEntry{}
		dotnetGenRestoreEntries[profileKey] = entry
	}
	dotnetGenRestoreMu.Unlock()
	if rootErr != nil {
		return "", rootErr
	}

	entry.once.Do(func() {
		tmplDir := filepath.Join(rootDir, profileKey)
		if mkErr := os.MkdirAll(tmplDir, 0o700); mkErr != nil {
			entry.err = mkErr
			return
		}
		projPath := filepath.Join(tmplDir, projName)
		if wErr := os.WriteFile(projPath, []byte(restoreProjectXML), 0o600); wErr != nil {
			entry.err = wErr
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		out, rErr := exec.CommandContext(ctx, dotnetBin, "restore", "--nologo", "-v", "quiet", projPath).CombinedOutput()
		if rErr != nil {
			entry.err = fmt.Errorf("dotnet restore (%s) failed: %w\n%s", profileKey, rErr, out)
			return
		}
		entry.objDir = filepath.Join(tmplDir, "obj")
	})
	return entry.objDir, entry.err
}

func seedDotNetGenRestoredObj(t *testing.T, dotnetBin, profileKey, projName, restoreProjectXML, dstDir string) {
	t.Helper()
	srcObj, err := ensureDotNetGenRestoredObj(dotnetBin, profileKey, projName, restoreProjectXML)
	if err != nil {
		t.Fatal(err)
	}
	dstObj := filepath.Join(dstDir, "obj")
	if err := os.MkdirAll(dstObj, 0o700); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(srcObj)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		data, rErr := os.ReadFile(filepath.Join(srcObj, entry.Name()))
		if rErr != nil {
			t.Fatal(rErr)
		}
		if wErr := os.WriteFile(filepath.Join(dstObj, entry.Name()), data, 0o600); wErr != nil {
			t.Fatal(wErr)
		}
	}
}

func testRestoreProfileForOptions(opts Options) (string, string) {
	if opts.Container == ContainerASPNETCore {
		return "core-net8", `<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <TargetFramework>net8.0</TargetFramework>
    <EnableDefaultCompileItems>false</EnableDefaultCompileItems>
  </PropertyGroup>
  <ItemGroup>
    <FrameworkReference Include="Microsoft.AspNetCore.App" />
  </ItemGroup>
</Project>
`
	}
	framework := "net35"
	if opts.TargetVersion == hooks.DotNetTargetNet45 {
		framework = "net45"
	}
	extra := ""
	keySuffix := ""
	if opts.Component == ComponentMVCRoute || opts.Component == ComponentMVCController || opts.Component == ComponentMVCFilter {
		extra = "    <PackageReference Include=\"Microsoft.AspNet.Mvc\" Version=\"5.2.9\" PrivateAssets=\"all\" />\n"
		keySuffix = "-mvc"
	}
	return "iis-" + framework + keySuffix, `<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <TargetFramework>` + framework + `</TargetFramework>
    <EnableDefaultCompileItems>false</EnableDefaultCompileItems>
  </PropertyGroup>
  <ItemGroup>
` + extra + `    <PackageReference Include="Microsoft.NETFramework.ReferenceAssemblies.` + framework + `" Version="1.0.3" PrivateAssets="all" />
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

	resolved := resolveIdentity(norm)
	profileKey, restoreXML := testRestoreProfileForOptions(resolved)
	dir := t.TempDir()
	seedDotNetGenRestoredObj(t, dotnetBin, profileKey, "TestBuild.csproj", restoreXML, dir)
	if writeErr := os.WriteFile(filepath.Join(dir, sourceFile), []byte(source), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	project := filepath.Join(dir, "TestBuild.csproj")
	if writeErr := os.WriteFile(project, []byte(testProjectXML(resolved, sourceFile)), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, dotnetBin, "build", "--no-restore", "--nologo", "-c", "Release", project)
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

func TestNormalizeOptionsStripsTrailingSlashAndPreservesRoot(t *testing.T) {
	cases := []struct {
		name     string
		opts     hooks.DotNetOptions
		wantURL  string
		wantPart string
	}{
		{
			name:    "middleware trailing slash",
			opts:    hooks.DotNetOptions{Mode: ModeAdvanced, Container: ContainerASPNETCore, Component: ComponentMiddleware, URLPattern: "/api/lab/"},
			wantURL: "/api/lab",
		},
		{
			name:    "handler multiple trailing slashes",
			opts:    hooks.DotNetOptions{Mode: ModeAdvanced, Container: ContainerIIS, Component: ComponentHTTPHandler, URLPattern: "/api/lab///"},
			wantURL: "/api/lab",
		},
		{
			name:    "root url preserved",
			opts:    hooks.DotNetOptions{Mode: ModeAdvanced, Container: ContainerASPNETCore, Component: ComponentMiddleware, URLPattern: "/"},
			wantURL: "/",
		},
		{
			name:    "derived url from route pattern strips trailing slash",
			opts:    hooks.DotNetOptions{Mode: ModeAdvanced, Container: ContainerASPNETCore, Component: ComponentMVCFilter, RoutePattern: "/api/filter/"},
			wantURL: "/api/filter",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			norm, err := NormalizeOptions(&tc.opts)
			if err != nil {
				t.Fatalf("NormalizeOptions(%+v): %v", tc.opts, err)
			}
			if norm.URLPattern != tc.wantURL {
				t.Fatalf("URLPattern = %q, want %q", norm.URLPattern, tc.wantURL)
			}
		})
	}

	rootMid, err := Generate(GenerateRequest{
		PSKHex:         strings.Repeat("11", 32),
		KeyTag:         "rootmid12345",
		SiteBaseIDHex:  strings.Repeat("22", 12),
		TrafficProfile: traffic.DefaultTrafficProfile(),
		Options: &hooks.DotNetOptions{
			Mode:        ModeAdvanced,
			Container:   ContainerASPNETCore,
			Component:   ComponentMiddleware,
			URLPattern:  "/",
			HTTPMethods: []string{"PUT"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(rootMid.Content, `StartsWithSegments("/")`) {
		t.Fatalf("root middleware must not emit StartsWithSegments(\"/\"):\n%s", rootMid.Content)
	}
	if !strings.Contains(rootMid.Content, `const string CfgReqMethod="PUT";`) {
		t.Fatalf("embedded runtime did not inherit HTTPMethods PUT:\n%s", rootMid.Content)
	}
}

func TestDotNetGenRealRuntimeFixesEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real .NET runtime integration test in short mode")
	}
	dotnetBin, err := exec.LookPath("dotnet")
	if err != nil {
		t.Skip("dotnet not installed")
	}

	t.Run("aspnet_core_mvc_filter_passthrough_put_and_root_middleware", func(t *testing.T) {
		pskHex := strings.Repeat("11", 32)
		siteHex := strings.Repeat("22", 12)
		filterRes, err := Generate(GenerateRequest{
			PSKHex:         pskHex,
			KeyTag:         "coreflt12345",
			SiteBaseIDHex:  siteHex,
			TrafficProfile: traffic.DefaultTrafficProfile(),
			Options: &hooks.DotNetOptions{
				Mode:          ModeAdvanced,
				Container:     ContainerASPNETCore,
				Component:     ComponentMVCFilter,
				TargetVersion: hooks.DotNetTargetNet8,
				URLPattern:    "/api/filter/",
				HTTPMethods:   []string{"PUT"},
				Namespace:     "Lab.FilterApp",
				ClassName:     "LabMvcFilter",
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		rootRes, err := Generate(GenerateRequest{
			PSKHex:         pskHex,
			KeyTag:         "coreroot1234",
			SiteBaseIDHex:  siteHex,
			TrafficProfile: traffic.DefaultTrafficProfile(),
			Options: &hooks.DotNetOptions{
				Mode:          ModeAdvanced,
				Container:     ContainerASPNETCore,
				Component:     ComponentMiddleware,
				TargetVersion: hooks.DotNetTargetNet8,
				URLPattern:    "/",
				HTTPMethods:   []string{"POST"},
				Namespace:     "Lab.RootApp",
				ClassName:     "LabRootMiddleware",
			},
		})
		if err != nil {
			t.Fatal(err)
		}

		// Rename second embedded runtime namespace so both generated components can be tested in one process cleanly.
		rootSource := strings.ReplaceAll(rootRes.Content, "namespace NoOne.Management", "namespace NoOne.RootManagement")
		rootSource = strings.ReplaceAll(rootSource, "global::NoOne.Management.", "global::NoOne.RootManagement.")

		dir := t.TempDir()
		program := `using System;
using System.IO;
using System.Linq;
using System.Net.Http;
using System.Net.Http.Headers;
using System.Security.Cryptography;
using System.Text;
using System.Threading.Tasks;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Hosting;
using Microsoft.AspNetCore.Hosting.Server;
using Microsoft.AspNetCore.Hosting.Server.Features;
using Microsoft.AspNetCore.Http;
using Microsoft.AspNetCore.Mvc;
using Microsoft.Extensions.DependencyInjection;
using Microsoft.Extensions.Logging;

namespace Lab.TestControllers
{
    [ApiController]
    public sealed class OrdersController : ControllerBase
    {
        [HttpPut("/api/filter/orders")]
        public async Task<IActionResult> PutOrder()
        {
            using var reader = new StreamReader(Request.Body, Encoding.UTF8);
            string body = await reader.ReadToEndAsync();
            return Content("biz-put:" + body, "text/plain");
        }
    }
}

public static class Program
{
    static void Require(bool cond, string msg)
    {
        if (!cond) throw new InvalidOperationException(msg);
    }

    static byte[] BuildProbeWire()
    {
        byte[] psk = Convert.FromHexString("` + pskHex + `");
        byte[] site = Convert.FromHexString("` + siteHex + `");
        byte[] root = HMACSHA256.HashData(site, psk);
        byte[] magic = HMACSHA256.HashData(root, Encoding.ASCII.GetBytes("nnep5/magic\u0001"))[..2];
        byte[] encKey = HMACSHA256.HashData(root, Encoding.ASCII.GetBytes("nnep5/c2e/enc\u0001"))[..16];
        byte[] plain = Encoding.ASCII.GetBytes("probe");
        byte[] nonce = new byte[12];
        byte[] outer = new byte[12];
        RandomNumberGenerator.Fill(nonce);
        RandomNumberGenerator.Fill(outer);
        uint now = (uint)DateTimeOffset.UtcNow.ToUnixTimeSeconds();
        nonce[0] = (byte)(now >> 24); nonce[1] = (byte)(now >> 16); nonce[2] = (byte)(now >> 8); nonce[3] = (byte)now;
        byte[] inner = new byte[48 + plain.Length];
        inner[0] = magic[0]; inner[1] = magic[1]; inner[2] = 0x51; inner[3] = 0x00; inner[4] = 1;
        inner[5] = 0; inner[6] = 0; inner[7] = (byte)plain.Length;
        Buffer.BlockCopy(site, 0, inner, 8, site.Length);
        Buffer.BlockCopy(nonce, 0, inner, 24, nonce.Length);
        Buffer.BlockCopy(plain, 0, inner, 48, plain.Length);
        byte[] aad = new byte[19];
        aad[0] = 0x50; aad[1] = 0; aad[2] = 1;
        aad[3] = (byte)(inner.Length >> 24); aad[4] = (byte)(inner.Length >> 16); aad[5] = (byte)(inner.Length >> 8); aad[6] = (byte)inner.Length;
        Buffer.BlockCopy(outer, 0, aad, 7, 12);
        byte[] wire = new byte[76 + plain.Length];
        Buffer.BlockCopy(outer, 0, wire, 0, 12);
        using var gcm = new AesGcm(encKey, 16);
        gcm.Encrypt(outer, inner, wire.AsSpan(12, inner.Length), wire.AsSpan(12 + inner.Length, 16), aad);
        return wire;
    }

    public static async Task<int> Main(string[] args)
    {
        // App 1: Test aspnet_core/mvc_filter with trailing slash normalized ("/api/filter") and HTTPMethods=["PUT"]
        var builder1 = WebApplication.CreateBuilder(args);
        builder1.Logging.ClearProviders();
        builder1.WebHost.UseUrls("http://127.0.0.1:0");
        builder1.Services.AddControllers(o => o.Filters.Add(new Lab.FilterApp.LabMvcFilter()))
            .AddApplicationPart(typeof(Lab.TestControllers.OrdersController).Assembly);
        var app1 = builder1.Build();
        app1.MapControllers();
        await app1.StartAsync();

        // App 2: Test aspnet_core/middleware with root URLPattern="/"
        var builder2 = WebApplication.CreateBuilder(args);
        builder2.Logging.ClearProviders();
        builder2.WebHost.UseUrls("http://127.0.0.1:0");
        var app2 = builder2.Build();
        app2.Use(next => Lab.RootApp.LabRootMiddleware.Register(next));
        app2.MapPost("/api/deep/nested", async (HttpContext ctx) =>
        {
            using var reader = new StreamReader(ctx.Request.Body, Encoding.UTF8);
            string body = await reader.ReadToEndAsync();
            return Results.Text("root-biz:" + body);
        });
        await app2.StartAsync();

        try
        {
            using var client = new HttpClient();
            string url1 = app1.Services.GetRequiredService<IServer>().Features.Get<IServerAddressesFeature>().Addresses.Single();
            string url2 = app2.Services.GetRequiredService<IServer>().Features.Get<IServerAddressesFeature>().Addresses.Single();

            // 1a. Business JSON PUT passes through mvc_filter to OrdersController
            var jsonPut = new HttpRequestMessage(HttpMethod.Put, url1 + "/api/filter/orders")
            {
                Content = new StringContent("{\"qty\":3}", Encoding.UTF8, "application/json")
            };
            var jsonResp = await client.SendAsync(jsonPut);
            string jsonBody = await jsonResp.Content.ReadAsStringAsync();
            Require((int)jsonResp.StatusCode == 200 && jsonBody == "biz-put:{\"qty\":3}", "mvc_filter broke JSON PUT passthrough: " + jsonBody);

            // 1b. Business application/octet-stream PUT (non-NNEP body >= 64 bytes) passes through mvc_filter with rewound body
            string rawText = new string('B', 80);
            var rawPut = new HttpRequestMessage(HttpMethod.Put, url1 + "/api/filter/orders")
            {
                Content = new ByteArrayContent(Encoding.UTF8.GetBytes(rawText))
            };
            rawPut.Content.Headers.ContentType = new MediaTypeHeaderValue("application/octet-stream");
            var rawResp = await client.SendAsync(rawPut);
            string rawBody = await rawResp.Content.ReadAsStringAsync();
            Require((int)rawResp.StatusCode == 200 && rawBody == "biz-put:" + rawText, "mvc_filter broke octet-stream PUT passthrough: " + rawBody);

            // 1c. Valid NNEP PUT probe on /api/filter/orders is handled by mvc_filter + embedded runtime (AllowedMethods=["PUT"])
            var nnepPut = new HttpRequestMessage(HttpMethod.Put, url1 + "/api/filter/orders")
            {
                Content = new ByteArrayContent(BuildProbeWire())
            };
            nnepPut.Content.Headers.ContentType = new MediaTypeHeaderValue("application/octet-stream");
            var nnepPutResp = await client.SendAsync(nnepPut);
            byte[] nnepPutBytes = await nnepPutResp.Content.ReadAsByteArrayAsync();
            Require((int)nnepPutResp.StatusCode == 200 && nnepPutBytes.Length == 100, "mvc_filter PUT NNEP challenge failed: len=" + nnepPutBytes.Length);

            // 2a. Root middleware (URLPattern="/") matches NNEP POST on /api/deep/nested
            var rootNnep = new HttpRequestMessage(HttpMethod.Post, url2 + "/api/deep/nested")
            {
                Content = new ByteArrayContent(BuildProbeWire())
            };
            rootNnep.Content.Headers.ContentType = new MediaTypeHeaderValue("application/octet-stream");
            var rootNnepResp = await client.SendAsync(rootNnep);
            byte[] rootNnepBytes = await rootNnepResp.Content.ReadAsByteArrayAsync();
            Require((int)rootNnepResp.StatusCode == 200 && rootNnepBytes.Length == 100, "root middleware failed to match /api/deep/nested: len=" + rootNnepBytes.Length);

            // 2b. Root middleware passes normal business POST through to /api/deep/nested
            var rootBiz = new HttpRequestMessage(HttpMethod.Post, url2 + "/api/deep/nested")
            {
                Content = new StringContent("hello-root", Encoding.UTF8, "text/plain")
            };
            var rootBizResp = await client.SendAsync(rootBiz);
            string rootBizBody = await rootBizResp.Content.ReadAsStringAsync();
            Require((int)rootBizResp.StatusCode == 200 && rootBizBody == "root-biz:hello-root", "root middleware broke business passthrough: " + rootBizBody);

            Console.WriteLine("ok");
            return 0;
        }
        finally
        {
            await app1.StopAsync();
            await app2.StopAsync();
        }
    }
}
`
		files := map[string]string{
			"LabMvcFilter.cs":      filterRes.Content,
			"LabRootMiddleware.cs": rootSource,
			"Program.cs":           program,
			"CoreFixTest.csproj": `<Project Sdk="Microsoft.NET.Sdk.Web">
  <PropertyGroup>
    <OutputType>Exe</OutputType>
    <TargetFramework>net8.0</TargetFramework>
    <ImplicitUsings>disable</ImplicitUsings>
    <Nullable>disable</Nullable>
    <EnableDefaultCompileItems>false</EnableDefaultCompileItems>
  </PropertyGroup>
  <ItemGroup>
    <Compile Include="LabMvcFilter.cs" />
    <Compile Include="LabRootMiddleware.cs" />
    <Compile Include="Program.cs" />
  </ItemGroup>
</Project>`,
		}
		for name, content := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		seedDotNetGenRestoredObj(t, dotnetBin, "core-fix-exe", "CoreFixTest.csproj", `<Project Sdk="Microsoft.NET.Sdk.Web">
  <PropertyGroup>
    <OutputType>Exe</OutputType>
    <TargetFramework>net8.0</TargetFramework>
    <EnableDefaultCompileItems>false</EnableDefaultCompileItems>
  </PropertyGroup>
</Project>`, dir)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		if out, buildErr := exec.CommandContext(ctx, dotnetBin, "build", "--no-restore", "--nologo", filepath.Join(dir, "CoreFixTest.csproj")).CombinedOutput(); buildErr != nil {
			t.Fatalf("build CoreFixTest failed: %v\n%s", buildErr, out)
		}
		out, err := exec.CommandContext(ctx, dotnetBin, filepath.Join(dir, "bin", "Debug", "net8.0", "CoreFixTest.dll")).CombinedOutput()
		if err != nil || strings.TrimSpace(string(out)) != "ok" {
			t.Fatalf("CoreFixTest failed: %v\n%s", err, out)
		}
	})

	t.Run("iis_async_handler_sync_completion_and_segment_boundary", func(t *testing.T) {
		pskHex := strings.Repeat("33", 32)
		siteHex := strings.Repeat("44", 12)
		asyncHandlerRes, err := Generate(GenerateRequest{
			PSKHex:         pskHex,
			KeyTag:         "iisasync1234",
			SiteBaseIDHex:  siteHex,
			TrafficProfile: traffic.DefaultTrafficProfile(),
			Options: &hooks.DotNetOptions{
				Mode:          ModeAdvanced,
				Container:     ContainerIIS,
				Component:     ComponentHTTPHandler,
				TargetVersion: hooks.DotNetTargetNet35,
				Packer:        PackerCS,
				Async:         true,
				URLPattern:    "/api/lab/",
				HTTPMethods:   []string{"PUT"},
				Namespace:     "Lab.IisApp",
				ClassName:     "LabAsyncHandler",
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		moduleRes, err := Generate(GenerateRequest{
			PSKHex:         pskHex,
			KeyTag:         "iismod123456",
			SiteBaseIDHex:  siteHex,
			TrafficProfile: traffic.DefaultTrafficProfile(),
			Options: &hooks.DotNetOptions{
				Mode:          ModeAdvanced,
				Container:     ContainerIIS,
				Component:     ComponentHTTPModule,
				TargetVersion: hooks.DotNetTargetNet35,
				Packer:        PackerCS,
				URLPattern:    "/",
				HTTPMethods:   []string{"POST"},
				Namespace:     "Lab.IisMod",
				ClassName:     "LabRootModule",
			},
		})
		if err != nil {
			t.Fatal(err)
		}

		// Isolate second global NoOneAspNetHandler into NoOneAspNetHandlerMod for single-process testing.
		modSource := strings.ReplaceAll(moduleRes.Content, "NoOneAspNetHandler", "NoOneAspNetHandlerMod")

		dir := t.TempDir()
		webShim := `using System;
using System.Collections;
using System.Collections.Generic;
using System.IO;
using System.Text;

namespace System.Web
{
    public interface IHttpHandler
    {
        bool IsReusable { get; }
        void ProcessRequest(HttpContext context);
    }

    public interface IHttpAsyncHandler : IHttpHandler
    {
        IAsyncResult BeginProcessRequest(HttpContext context, AsyncCallback cb, object extraData);
        void EndProcessRequest(IAsyncResult result);
    }

    public interface IHttpModule
    {
        void Init(HttpApplication context);
        void Dispose();
    }

    public sealed class HeaderDictionary : Dictionary<string, string>
    {
        public new string this[string name]
        {
            get { string v; return TryGetValue(name, out v) ? v : null; }
            set { base[name] = value; }
        }
    }

    public sealed class HttpRequest
    {
        public string HttpMethod;
        public string ContentType;
        public string Path;
        public Uri Url;
        public Stream InputStream;
        public int ContentLength { get { return InputStream == null ? 0 : (int)(InputStream.Length - InputStream.Position); } }
        public readonly HeaderDictionary Headers = new HeaderDictionary();
    }

    public sealed class HttpResponse
    {
        public string ContentType;
        public string Charset;
        public int StatusCode = 200;
        public readonly Stream OutputStream = new MemoryStream();
        public readonly HeaderDictionary Headers = new HeaderDictionary();
        public void Clear() { ((MemoryStream)OutputStream).SetLength(0); Headers.Clear(); StatusCode = 200; }
        public void AppendHeader(string k, string v) { Headers[k] = v; }
        public void AddHeader(string k, string v) { Headers[k] = v; }
        public void Write(string s) { byte[] b = Encoding.UTF8.GetBytes(s ?? ""); OutputStream.Write(b, 0, b.Length); }
    }

    public sealed class HttpApplication
    {
        public HttpContext Context;
        public bool Completed;
        public event EventHandler BeginRequest;
        public void CompleteRequest() { Completed = true; }
        public void FireBeginRequest(HttpContext ctx)
        {
            Context = ctx;
            ctx.ApplicationInstance = this;
            if (BeginRequest != null) BeginRequest(this, EventArgs.Empty);
        }
    }

    public sealed class HttpContext
    {
        [ThreadStatic] public static HttpContext Current;
        public readonly IDictionary Items = new Hashtable();
        public HttpApplication ApplicationInstance = new HttpApplication();
        public HttpRequest Request = new HttpRequest();
        public HttpResponse Response = new HttpResponse();
    }
}
`
		program := `using System;
using System.IO;
using System.Security.Cryptography;
using System.Text;
using System.Threading;
using System.Web;

public static class Program
{
    static void Require(bool cond, string msg)
    {
        if (!cond) throw new InvalidOperationException(msg);
    }

    static byte[] BuildLegacyProbeWire()
    {
        byte[] psk = Convert.FromHexString("` + pskHex + `");
        byte[] site = Convert.FromHexString("` + siteHex + `");
        byte[] root = HMACSHA256.HashData(site, psk);
        byte[] magic = HMACSHA256.HashData(root, Encoding.ASCII.GetBytes("nnep5/magic\u0001"))[..2];
        byte[] encKey = HMACSHA256.HashData(root, Encoding.ASCII.GetBytes("nnep5/c2e/enc\u0001"))[..16];
        byte[] macKey = HMACSHA256.HashData(root, Encoding.ASCII.GetBytes("nnep5/c2e/mac\u0001"));
        byte[] plain = Encoding.ASCII.GetBytes("probe");
        byte[] nonce = new byte[12];
        byte[] outer = new byte[12];
        RandomNumberGenerator.Fill(nonce);
        RandomNumberGenerator.Fill(outer);
        uint now = (uint)DateTimeOffset.UtcNow.ToUnixTimeSeconds();
        nonce[0] = (byte)(now >> 24); nonce[1] = (byte)(now >> 16); nonce[2] = (byte)(now >> 8); nonce[3] = (byte)now;
        byte[] inner = new byte[48 + plain.Length];
        inner[0] = magic[0]; inner[1] = magic[1]; inner[2] = 0x51; inner[3] = 0x00; inner[4] = 2;
        inner[5] = 0; inner[6] = 0; inner[7] = (byte)plain.Length;
        Buffer.BlockCopy(site, 0, inner, 8, site.Length);
        Buffer.BlockCopy(nonce, 0, inner, 24, nonce.Length);
        Buffer.BlockCopy(plain, 0, inner, 48, plain.Length);
        byte[] wire = new byte[76 + plain.Length];
        Buffer.BlockCopy(outer, 0, wire, 0, 12);
        using (Aes aes = Aes.Create())
        {
            aes.KeySize = 128; aes.BlockSize = 128; aes.Mode = CipherMode.ECB; aes.Padding = PaddingMode.None; aes.Key = encKey;
            using var enc = aes.CreateEncryptor();
            byte[] ctr = new byte[16];
            byte[] ks = new byte[16];
            Buffer.BlockCopy(outer, 0, ctr, 0, 12);
            for (int off = 0, blk = 1; off < inner.Length; off += 16, blk++)
            {
                ctr[12] = (byte)(blk >> 24); ctr[13] = (byte)(blk >> 16); ctr[14] = (byte)(blk >> 8); ctr[15] = (byte)blk;
                enc.TransformBlock(ctr, 0, 16, ks, 0);
                int n = Math.Min(16, inner.Length - off);
                for (int i = 0; i < n; i++) wire[12 + off + i] = (byte)(inner[off + i] ^ ks[i]);
            }
        }
        byte[] macInput = new byte[19 + inner.Length];
        macInput[0] = 0x50; macInput[1] = 0; macInput[2] = 2;
        macInput[3] = (byte)(inner.Length >> 24); macInput[4] = (byte)(inner.Length >> 16); macInput[5] = (byte)(inner.Length >> 8); macInput[6] = (byte)inner.Length;
        Buffer.BlockCopy(outer, 0, macInput, 7, 12);
        Buffer.BlockCopy(wire, 12, macInput, 19, inner.Length);
        byte[] mac = HMACSHA256.HashData(macKey, macInput);
        Buffer.BlockCopy(mac, 0, wire, 12 + inner.Length, 16);
        return wire;
    }

    public static int Main()
    {
        var handler = new Lab.IisApp.LabAsyncHandler();
        Require(handler.URLPattern == "/api/lab", "trailing slash not normalized: " + handler.URLPattern);
        Require(handler.MatchesRequest("/api/lab", "PUT"), "exact segment should match");
        Require(handler.MatchesRequest("/api/lab/sub", "PUT"), "child segment should match");
        Require(!handler.MatchesRequest("/api/laboratory", "PUT"), "prefix collision /api/laboratory must not match /api/lab");
        Require(!handler.MatchesRequest("/api/lab", "POST"), "POST must not match PUT-only handler");

        int callerThread = Thread.CurrentThread.ManagedThreadId;
        int cbThread = -1;
        IAsyncResult cbAr = null;
        var ctx = new HttpContext();
        ctx.Request.Path = "/api/lab/sub";
        ctx.Request.HttpMethod = "PUT";
        ctx.Request.ContentType = "application/octet-stream";
        ctx.Request.InputStream = new MemoryStream(BuildLegacyProbeWire());
        HttpContext.Current = ctx;

        IAsyncResult ar = handler.BeginProcessRequest(ctx, res =>
        {
            cbThread = Thread.CurrentThread.ManagedThreadId;
            cbAr = res;
        }, "async-state");
        handler.EndProcessRequest(ar);

        Require(cbAr == ar && cbThread == callerThread, "BeginProcessRequest must complete synchronously on request thread");
        Require((string)ar.AsyncState == "async-state" && ar.CompletedSynchronously && ar.IsCompleted && ar.AsyncWaitHandle.WaitOne(0),
            "IAsyncResult contract mismatch");
        Require(ctx.Response.StatusCode == 200 && ((MemoryStream)ctx.Response.OutputStream).Length == 100,
            "async PUT handler did not produce NNEP challenge");

        // Root HttpModule ("/"): matches /api/orders, passes through normal business traffic, handles NNEP once without reentrant wipe.
        var mod = new Lab.IisMod.LabRootModule();
        var app = new HttpApplication();
        mod.Init(app);
        Require(mod.MatchesRequest("/api/orders", "POST"), "root module must match /api/orders");

        var biz = new HttpContext();
        biz.Request.Path = "/api/orders";
        biz.Request.HttpMethod = "POST";
        biz.Request.ContentType = "application/octet-stream";
        biz.Request.InputStream = new MemoryStream(Encoding.UTF8.GetBytes(new string('X', 96)));
        app.FireBeginRequest(biz);
        Require(biz.Request.InputStream.Position == 0 && ((MemoryStream)biz.Response.OutputStream).Length == 0 && !app.Completed,
            "HttpModule corrupted normal business request");

        var nnep = new HttpContext();
        nnep.Request.Path = "/api/orders";
        nnep.Request.HttpMethod = "POST";
        nnep.Request.ContentType = "application/octet-stream";
        nnep.Request.InputStream = new MemoryStream(BuildLegacyProbeWire());
        app.FireBeginRequest(nnep);
        Require(app.Completed && ((MemoryStream)nnep.Response.OutputStream).Length == 100, "HttpModule failed to handle NNEP request");
        Require(mod.Dispatch(nnep) && ((MemoryStream)nnep.Response.OutputStream).Length == 100, "HttpModule reentrant Dispatch wiped response");

        Console.WriteLine("ok");
        return 0;
    }
}
`
		files := map[string]string{
			"LabAsyncHandler.cs": asyncHandlerRes.Content,
			"LabRootModule.cs":   modSource,
			"SystemWebShim.cs":   webShim,
			"Program.cs":         program,
			"IisFixTest.csproj": `<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <OutputType>Exe</OutputType>
    <TargetFramework>net8.0</TargetFramework>
    <ImplicitUsings>disable</ImplicitUsings>
    <Nullable>disable</Nullable>
    <EnableDefaultCompileItems>false</EnableDefaultCompileItems>
  </PropertyGroup>
  <ItemGroup>
    <Compile Include="SystemWebShim.cs" />
    <Compile Include="LabAsyncHandler.cs" />
    <Compile Include="LabRootModule.cs" />
    <Compile Include="Program.cs" />
  </ItemGroup>
</Project>`,
		}
		for name, content := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		seedDotNetGenRestoredObj(t, dotnetBin, "iis-fix-exe", "IisFixTest.csproj", `<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <OutputType>Exe</OutputType>
    <TargetFramework>net8.0</TargetFramework>
    <EnableDefaultCompileItems>false</EnableDefaultCompileItems>
  </PropertyGroup>
</Project>`, dir)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		if out, buildErr := exec.CommandContext(ctx, dotnetBin, "build", "--no-restore", "--nologo", filepath.Join(dir, "IisFixTest.csproj")).CombinedOutput(); buildErr != nil {
			t.Fatalf("build IisFixTest failed: %v\n%s", buildErr, out)
		}
		out, err := exec.CommandContext(ctx, dotnetBin, filepath.Join(dir, "bin", "Debug", "net8.0", "IisFixTest.dll")).CombinedOutput()
		if err != nil || strings.TrimSpace(string(out)) != "ok" {
			t.Fatalf("IisFixTest failed: %v\n%s", err, out)
		}
	})
}
