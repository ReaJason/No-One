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

	dotnetResults := []*BuildResult{
		GenerateDotNetWithTrafficProfile(pskHex, "guide-test", siteHex, rawProfile),
		GenerateDotNetAshxWithTrafficProfile(pskHex, "guide-test", siteHex, rawProfile),
		GenerateDotNetAspxWithTrafficProfile(pskHex, "guide-test", siteHex, rawProfile),
		GenerateDotNetAsmxWithTrafficProfile(pskHex, "guide-test", siteHex, soapProfile),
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

	phpStandalone := GeneratePHPWithTrafficProfile(pskHex, siteHex, false, rawProfile)
	phpPrepend := GeneratePHPWithTrafficProfile(pskHex, siteHex, true, rawProfile)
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
		"php -d auto_prepend_file=/var/www/html/noone-prepend.php -S 0.0.0.0:8080 -t /var/www/html",
		"fastcgi_param PHP_VALUE",
		"AllowOverride",
		".htaccess",
		"user_ini.cache_ttl",
		"http://target/index.php",
	} {
		if !strings.Contains(phpPrepend.DeployGuide, marker) {
			t.Fatalf("PHP prepend deploy guide missing %q:\n%s", marker, phpPrepend.DeployGuide)
		}
	}

	nodeCJS := GenerateNodeWithTrafficProfile(pskHex, siteHex, false, rawProfile)
	for _, marker := range []string{
		"express.json()",
		"express.urlencoded()",
		"multer",
		"0.0.0.0",
		"127.0.0.1",
	} {
		if !strings.Contains(nodeCJS.DeployGuide, marker) {
			t.Fatalf("Node deploy guide missing %q:\n%s", marker, nodeCJS.DeployGuide)
		}
	}

	jspGuide, _ := javaJSPGuides()
	if !strings.Contains(jspGuide, `"Add Site"`) || !strings.Contains(jspGuide, `"Test Connection"`) {
		t.Fatalf("JSP deploy guide missing expected button names:\n%s", jspGuide)
	}

	allGuides := []string{
		phpStandalone.DeployGuide,
		phpPrepend.DeployGuide,
		nodeCJS.DeployGuide,
		jspGuide,
		GenerateASPWithTrafficProfile(pskHex, siteHex, rawProfile).DeployGuide,
	}
	for _, res := range dotnetResults {
		allGuides = append(allGuides, res.DeployGuide, res.RollbackGuide)
	}
	for _, text := range allGuides {
		if strings.Contains(text, "NoOne Control") {
			t.Fatalf("guide still contains obsolete brand name 'NoOne Control':\n%s", text)
		}
	}
}
