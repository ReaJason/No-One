package hooks

import (
	"regexp"
	"strings"
	"testing"

	"noone/internal/comm/traffic"
)

var (
	reMalformedHeading = regexp.MustCompile(`(?m)^###[^ \n]`)
	reMalformedOrdered = regexp.MustCompile(`(?m)^[0-9]+\.[^ \n]`)
)

func TestDotNetAndPHPDeployGuidesMarkdownAndGuidance(t *testing.T) {
	rawProfile := traffic.DefaultTrafficProfile()
	soapProfile := hookBuiltinTrafficProfileForTest(t, "nnep-soap-v1")
	pskHex := strings.Repeat("19", 32)
	siteHex := strings.Repeat("01", 12)

	mustGenerate := func(res *BuildResult, err error) *BuildResult {
		t.Helper()
		if err != nil {
			t.Fatalf("generate dotnet hook: %v", err)
		}
		return res
	}
	dotnetResults := []*BuildResult{
		mustGenerate(GenerateDotNetWithOptions(pskHex, "guide-test", siteHex, rawProfile, nil)),
		mustGenerate(GenerateDotNetAshxWithOptions(pskHex, "guide-test", siteHex, rawProfile, nil)),
		mustGenerate(GenerateDotNetAspxWithOptions(pskHex, "guide-test", siteHex, rawProfile, nil)),
		mustGenerate(GenerateDotNetAsmxWithOptions(pskHex, "guide-test", siteHex, soapProfile, nil)),
	}
	for _, res := range dotnetResults {
		for _, text := range []string{res.DeployGuide, res.RollbackGuide} {
			if reMalformedHeading.MatchString(text) {
				t.Fatalf("dotnet/%s has heading without space after ###:\n%s", res.Profile, text)
			}
			if reMalformedOrdered.MatchString(text) {
				t.Fatalf("dotnet/%s has list item without space after number:\n%s", res.Profile, text)
			}
		}
	}

	aspnetGuide := dotnetResults[0].DeployGuide
	for _, snippet := range []string{
		"using NoOne.Management;",
		"app.UseWebSockets();",
		"app.Use(next => next.UseNoOneManagement());",
		"Program.cs",
	} {
		if !strings.Contains(aspnetGuide, snippet) {
			t.Fatalf("aspnet-core deploy guide missing %q:\n%s", snippet, aspnetGuide)
		}
	}

	phpStandalone := GeneratePHPWithConnTag(pskHex, siteHex, "default", false, rawProfile)
	phpPrepend := GeneratePHPWithConnTag(pskHex, siteHex, "default", true, rawProfile)
	if phpStandalone.DeployGuide == phpPrepend.DeployGuide {
		t.Fatal("PHP standalone and prepend deploy guides must be distinct")
	}
	if !strings.Contains(phpStandalone.DeployGuide, "noone.php") || strings.Contains(phpStandalone.DeployGuide, "auto_prepend_file") {
		t.Fatalf("unexpected PHP standalone deploy guide:\n%s", phpStandalone.DeployGuide)
	}
	for _, marker := range []string{
		".user.ini",
		"auto_prepend_file=/var/www/html/noone-prepend.php",
		"php.ini",
		".htaccess",
		"user_ini.cache_ttl",
		"http://target/index.php",
	} {
		if !strings.Contains(phpPrepend.DeployGuide, marker) {
			t.Fatalf("PHP prepend deploy guide missing %q:\n%s", marker, phpPrepend.DeployGuide)
		}
	}
}
