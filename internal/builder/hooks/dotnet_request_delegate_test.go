package hooks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"noone/internal/comm/traffic"
)

func TestDotNetAspNetCoreRequestDelegateMountContract(t *testing.T) {
	builtInPath := filepath.Join("..", "..", "..", "connectors", "dotnet", "NoOneMiddleware.cs")
	builtIn, err := os.ReadFile(builtInPath)
	if err != nil {
		t.Fatalf("read built-in ASP.NET Core middleware: %v", err)
	}

	generated := make(map[string]string)
	for _, target := range []string{DotNetTargetNet8, DotNetTargetNet35} {
		result, err := GenerateDotNetWithOptions(
			strings.Repeat("19", 32),
			"request-delegate-contract",
			strings.Repeat("01", 12),
			traffic.DefaultTrafficProfile(),
			&DotNetOptions{TargetVersion: target},
		)
		if err != nil {
			t.Fatalf("GenerateDotNetWithOptions(%s): %v", target, err)
		}
		generated[target] = result.Content
	}

	sources := map[string]struct {
		content     string
		handledName string
	}{
		"built-in": {content: string(builtIn), handledName: "HandledItemKey"},
		"net8":     {content: generated[DotNetTargetNet8], handledName: "HandledKey"},
		"net35":    {content: generated[DotNetTargetNet35], handledName: "HandledKey"},
	}
	for name, source := range sources {
		for _, want := range []string{
			"UseNoOneManagement(this IApplicationBuilder app)",
			"UseNoOneManagement(this RequestDelegate next)",
			source.handledName,
		} {
			if !strings.Contains(source.content, want) {
				t.Errorf("%s middleware missing %q", name, want)
			}
		}
	}
	if !strings.Contains(generated[DotNetTargetNet8], "app.Use(next=>next.UseNoOneManagement())") {
		t.Error("generated ASP.NET Core middleware does not route IApplicationBuilder registration through RequestDelegate wrapping")
	}
	if !strings.Contains(string(builtIn), "app.Use(next => next.UseNoOneManagement())") {
		t.Error("built-in ASP.NET Core middleware does not route IApplicationBuilder registration through RequestDelegate wrapping")
	}
}
