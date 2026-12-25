package dotnetgen

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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
	for _, tmpl := range catalog.Templates {
		if tmpl.DefaultTargetVersion == "" || len(tmpl.TargetVersions) == 0 || len(tmpl.Artifacts) != 6 {
			t.Errorf("template %s has incomplete metadata: %+v", tmpl.ID, tmpl)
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

func TestGeneratedArtifactsAndOptions(t *testing.T) {
	opts := hooks.DotNetOptions{
		Mode:          ModeAdvanced,
		Container:     ContainerASPNETCore,
		Component:     ComponentMiddleware,
		TargetVersion: hooks.DotNetTargetNet8,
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
	if result.Profile != "aspnet_core/middleware" || result.TargetTier != "net8_modern" || result.PreferredCipherSuite != 0x01 || len(result.Artifacts) != 6 {
		t.Fatalf("unexpected generation result: %+v", result)
	}
	component := artifactContent(result, "GeneratedComponent.cs")
	for _, expected := range []string{"namespace Lab.Web", "class LabMiddleware", "public bool Enabled", "RegisterOnce(this)", "Interlocked.Exchange"} {
		if !strings.Contains(component, expected) {
			t.Errorf("GeneratedComponent.cs missing %q", expected)
		}
	}
	project := artifactContent(result, "GeneratedComponent.csproj")
	if !strings.Contains(project, "<AssemblyName>Lab.Web.Connector</AssemblyName>") || !strings.Contains(project, "Microsoft.AspNetCore.App") {
		t.Fatalf("unexpected project source: %s", project)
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
	if result.TargetVersion != hooks.DotNetTargetNet35 || result.TargetTier != "net35_baseline" || result.PreferredCipherSuite != 0x02 {
		t.Fatalf("fallback metadata = %+v", result)
	}
	project := artifactContent(result, "GeneratedComponent.csproj")
	if !strings.Contains(project, "<TargetFramework>net8.0</TargetFramework>") || !strings.Contains(project, "Microsoft.AspNetCore.App") {
		t.Fatalf("fallback project changed host contract: %s", project)
	}
	component := artifactContent(result, "GeneratedComponent.cs")
	if !strings.Contains(component, "using Microsoft.AspNetCore.Http;") || !strings.Contains(component, "public static RequestDelegate Register(RequestDelegate next)") {
		t.Fatalf("fallback component changed host contract: %s", component)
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
	component := artifactContent(result, "GeneratedComponent.cs")
	if got := strings.Count(component, "Interlocked.Exchange"); got != 1 {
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
			ActionName:    "DispatchFrame",
			ClassName:     "LabEntry",
		},
	})
	if err != nil {
		t.Fatalf("Generate IIS controller: %v", err)
	}
	if !strings.Contains(artifactContent(iisCtrl, "GeneratedComponent.cs"), "public ActionResult DispatchFrame()") {
		t.Fatalf("IIS controller missing custom action method:\n%s", artifactContent(iisCtrl, "GeneratedComponent.cs"))
	}
	if !strings.Contains(artifactContent(iisCtrl, "registration.fragment.cs"), `action = "DispatchFrame"`) {
		t.Fatalf("IIS controller registration missing custom action:\n%s", artifactContent(iisCtrl, "registration.fragment.cs"))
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
	if !strings.Contains(artifactContent(coreCtrl, "GeneratedComponent.cs"), "public async Task<IActionResult> HandleRpcAsync()") {
		t.Fatalf("Core controller missing custom action method:\n%s", artifactContent(coreCtrl, "GeneratedComponent.cs"))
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
	startupSrc := artifactContent(startup, "GeneratedComponent.cs")
	if !strings.Contains(startupSrc, `StartsWithSegments("/api/startup-gate")`) || !strings.Contains(startupSrc, "Matches(context)") {
		t.Fatalf("startup_filter missing URL/method gate:\n%s", startupSrc)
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
		t.Run(tmpl.ID, func(t *testing.T) {
			opts := hooks.DotNetOptions{
				Mode:          ModeAdvanced,
				Container:     tmpl.Container,
				Component:     tmpl.Component,
				TargetVersion: tmpl.DefaultTargetVersion,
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
	t.Run("aspnet_core/middleware/net35", func(t *testing.T) {
		compileGeneratedTemplate(t, dotnetBin, hooks.DotNetOptions{
			Mode:          ModeAdvanced,
			Container:     ContainerASPNETCore,
			Component:     ComponentMiddleware,
			TargetVersion: hooks.DotNetTargetNet35,
			RoutePattern:  "/api/lab",
			HTTPMethods:   []string{"POST"},
			Namespace:     "Lab.Web",
			ClassName:     "LabMiddleware",
			AssemblyName:  "Lab.Web.Generated",
		})
	})
}

func compileGeneratedTemplate(t *testing.T, dotnetBin string, opts hooks.DotNetOptions) {
	t.Helper()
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
	dir := t.TempDir()
	for _, artifact := range result.Artifacts {
		if !strings.HasSuffix(artifact.Filename, ".cs") && !strings.HasSuffix(artifact.Filename, ".csproj") {
			continue
		}
		path := filepath.Join(dir, artifact.Filename)
		if writeErr := os.WriteFile(path, []byte(artifact.Content), 0o600); writeErr != nil {
			t.Fatal(writeErr)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	project := filepath.Join(dir, "GeneratedComponent.csproj")
	cmd := exec.CommandContext(ctx, dotnetBin, "build", "--nologo", "-c", "Release", project)
	output, buildErr := cmd.CombinedOutput()
	if buildErr != nil {
		t.Fatalf("generated template failed to compile: %v\n%s", buildErr, output)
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

func artifactContent(result *Result, filename string) string {
	for _, artifact := range result.Artifacts {
		if artifact.Filename == filename {
			return artifact.Content
		}
	}
	panic(fmt.Sprintf("artifact %s not found", filename))
}
