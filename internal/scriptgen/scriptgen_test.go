package scriptgen

import (
	"context"
	"errors"
	"strings"
	"testing"

	"noone/internal/comm/traffic"
	"noone/internal/dotnetgen"
	"noone/internal/javagen"
)

func TestGenerateJavaJSPOmitsEmbeddedConnector(t *testing.T) {
	for _, profile := range []string{"jsp", "jspx"} {
		t.Run(profile, func(t *testing.T) {
			generated, err := GenerateWithProfile("java", profile, "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
			if err != nil {
				t.Fatalf("GenerateWithProfile(%s): %v", profile, err)
			}
			for _, forbidden := range []string{"NN_CONNECTOR_B64", "NN_CONNECTOR_CLASS", "nnepInstalledCollector", "encodeNTLV", "ReplayCache", "pluginLoad"} {
				if strings.Contains(generated.Content, forbidden) {
					t.Errorf("generated %s contains connector core symbol %q", profile, forbidden)
				}
			}
			for _, required := range []string{"nnBootstrapProcess", "nnTransfers", "nnAesCtr", "nnBootID"} {
				if !strings.Contains(generated.Content, required) {
					t.Errorf("generated %s lacks bootstrap symbol %q", profile, required)
				}
			}
			if generated.ConnectorSHA256 == "" {
				t.Fatalf("generated %s omitted connector artifact digest metadata", profile)
			}
		})
	}
}

func TestGenerateAllRuntimeProfiles(t *testing.T) {
	psk := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	cases := []struct {
		runtime      string
		profile      string
		wantProfile  string
		wantFilename string
		wantMarker   string
	}{
		{"php", "", "standalone", "noone.php", "call_user_func(function ()"},
		{"php", "prepend", "prepend", "noone-prepend.php", "unmatched prepend request"},
		{"java", "", "jsp", "noone.jsp", "nnBootstrapProcess"},
		{"java", "jsp", "jsp", "noone.jsp", "nnBootstrapProcess"},
		{"java", "jspx", "jspx", "noone.jspx", "<jsp:root"},
		{"dotnet", "", "iis-aspx", "noone.aspx", "Page_Load"},
		{"dotnet", "iis-ashx", "iis-ashx", "noone.ashx", "NoOneAspNetHandler"},
		{"dotnet", "iis-aspx", "iis-aspx", "noone.aspx", "Page_Load"},
		{"nodejs", "", "cjs", "noone-middleware.js", "module.exports=nooneMiddleware"},
		{"nodejs", "esm", "esm", "noone-middleware.mjs", "export default nooneMiddleware"},
		{"asp", "", "standalone", "noone.asp", "NoOneConnector"},
	}

	for _, tc := range cases {
		t.Run(tc.runtime+"_"+tc.profile, func(t *testing.T) {
			gen, err := GenerateWithProfile(tc.runtime, tc.profile, psk)
			if err != nil {
				t.Fatalf("GenerateWithProfile(%q, %q): %v", tc.runtime, tc.profile, err)
			}
			if gen.Profile != tc.wantProfile {
				t.Fatalf("Profile = %q, want %q", gen.Profile, tc.wantProfile)
			}
			if gen.Filename != tc.wantFilename {
				t.Fatalf("Filename = %q, want %q", gen.Filename, tc.wantFilename)
			}
			if !strings.Contains(gen.Content, psk) {
				t.Fatalf("generated script missing inlined PSK")
			}
			if !strings.Contains(gen.Content, tc.wantMarker) {
				t.Fatalf("generated script missing marker %q", tc.wantMarker)
			}
			if strings.Contains(gen.DeployGuide, `"Connect Site"`) {
				t.Fatalf("deploy guide still references stale button label Connect Site")
			}
			if len(gen.AvailableProfiles) == 0 {
				t.Fatalf("expected non-empty AvailableProfiles")
			}
		})
	}

	if _, err := GenerateWithProfile("dotnet", "nonexistent", psk); err == nil {
		t.Fatalf("expected unsupported profile error")
	}

	// Java builtin templates expose jsp and jspx; non-JSP components are handled via advanced javagen options.
	javaProfiles := ProfilesForRuntime("java")
	if len(javaProfiles) != 2 || javaProfiles[0].ID != "jsp" || javaProfiles[1].ID != "jspx" {
		t.Fatalf("ProfilesForRuntime(java) = %+v, want [jsp jspx]", javaProfiles)
	}
	for _, removed := range []string{"jakarta-filter", "javax-filter"} {
		if _, err := GenerateWithProfile("java", removed, psk); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("GenerateWithProfile(java, %q) err = %v, want ErrInvalidInput", removed, err)
		}
	}
}

func TestGenerateWithProfileCompilesDefaultHTTPTraffic(t *testing.T) {
	psk := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	cases := []struct {
		runtime string
		profile string
		marker  string
	}{
		{"java", "jsp", "NN_Q_ENC"},
		{"java", "jspx", "NN_Q_ENC"},
		{"php", "standalone", "'me'"},
		{"php", "prepend", "'me'"},
		{"dotnet", "aspnet-core", "CfgReqMethod"},
		{"dotnet", "iis-ashx", "CfgReqMethod"},
		{"dotnet", "iis-aspx", "CfgReqMethod"},
		{"nodejs", "cjs", "const method="},
		{"nodejs", "esm", "const method="},
		{"asp", "standalone", "NN_REQ_METHOD"},
	}
	for _, tc := range cases {
		t.Run(tc.runtime+"/"+tc.profile, func(t *testing.T) {
			generated, err := GenerateWithProfile(tc.runtime, tc.profile, psk)
			if err != nil {
				t.Fatalf("GenerateWithProfile: %v", err)
			}
			if !strings.Contains(generated.Content, tc.marker) {
				t.Fatalf("generated builtin script does not contain compiled HTTP traffic marker %q", tc.marker)
			}
			defaultProfile := traffic.DefaultTrafficProfile()
			if generated.TrafficProfileID != defaultProfile.ID || generated.TrafficProfileHash != defaultProfile.Hash {
				t.Fatalf("default traffic metadata = %q/%q, want %q/%q", generated.TrafficProfileID, generated.TrafficProfileHash, defaultProfile.ID, defaultProfile.Hash)
			}
		})
	}
}

func TestGenerateWithTrafficProfileMatrixAndGuards(t *testing.T) {
	psk := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	presets := traffic.BuiltinTrafficProfiles()
	targets := []struct {
		runtime string
		profile string
	}{
		{"java", "jsp"},
		{"java", "jspx"},
		{"php", "standalone"},
		{"php", "prepend"},
		{"dotnet", "aspnet-core"},
		{"dotnet", "iis-ashx"},
		{"dotnet", "iis-aspx"},
		{"nodejs", "cjs"},
		{"nodejs", "esm"},
	}

	for _, target := range targets {
		for _, preset := range presets {
			t.Run(target.runtime+"_"+target.profile+"_"+preset.ID, func(t *testing.T) {
				gen, err := GenerateWithTrafficProfile(target.runtime, target.profile, psk, &preset)
				if err != nil {
					t.Fatalf("GenerateWithTrafficProfile(%s/%s, %s): %v", target.runtime, target.profile, preset.ID, err)
				}
				if strings.Contains(gen.Content, "noone traffic profile:") {
					t.Fatalf("generated script contains legacy metadata comment prefix")
				}
				if gen.TrafficProfileHash != preset.Hash || gen.TrafficProfileID != preset.ID {
					t.Fatalf("metadata mismatch: id=%q hash=%q, want %q / %q", gen.TrafficProfileID, gen.TrafficProfileHash, preset.ID, preset.Hash)
				}
			})
		}
	}

	// Hook deployment profiles must reject custom body-carrier profiles without a non-body MatchRule.
	noGateBody := traffic.TrafficProfile{
		ID:   "custom-no-gate",
		Name: "No Gate JSON",
		Request: traffic.RequestSpec{
			Method:      "POST",
			ContentType: "application/json",
			Carrier:     traffic.CarrierSpec{Type: traffic.CarrierTemplate, Template: `{"data":"{{payload}}"}`},
			Encoding:    traffic.EncodingBase64URL,
		},
		Response: traffic.ResponseSpec{
			StatusCode:  200,
			ContentType: "application/json",
			Carrier:     traffic.CarrierSpec{Type: traffic.CarrierTemplate, Template: `{"data":"{{payload}}"}`},
			Encoding:    traffic.EncodingBase64URL,
		},
	}
	for _, hook := range []struct{ runtime, profile string }{
		{"php", "prepend"},
		{"dotnet", "aspnet-core"},
		{"nodejs", "cjs"},
		{"nodejs", "esm"},
	} {
		if _, err := GenerateWithTrafficProfile(hook.runtime, hook.profile, psk, &noGateBody); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("hook %s/%s unexpectedly accepted body profile without non-body match rule: err=%v", hook.runtime, hook.profile, err)
		}
	}
	for _, removed := range []string{"jakarta-filter", "javax-filter"} {
		if _, err := GenerateWithTrafficProfile("java", removed, psk, &presets[0]); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("GenerateWithTrafficProfile(java, %q) err = %v, want ErrInvalidInput", removed, err)
		}
	}
	// Standalone entry profiles allow empty MatchRule.
	for _, standalone := range []struct{ runtime, profile string }{
		{"java", "jsp"},
		{"java", "jspx"},
		{"php", "standalone"},
		{"dotnet", "iis-ashx"},
		{"dotnet", "iis-aspx"},
	} {
		if _, err := GenerateWithTrafficProfile(standalone.runtime, standalone.profile, psk, &noGateBody); err != nil {
			t.Fatalf("standalone %s/%s rejected valid no-gate profile: %v", standalone.runtime, standalone.profile, err)
		}
	}
	if _, err := GenerateWithTrafficProfile("dotnet", "iis-asmx", psk, &noGateBody); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("ASMX accepted non-SOAP profile: err=%v", err)
	}
	if _, err := GenerateWithProfile("dotnet", "iis-asmx", psk); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("ASMX default profile err = %v, want ErrInvalidInput", err)
	}
	var soapPreset traffic.TrafficProfile
	for _, preset := range presets {
		if preset.ID == "nnep-soap-v1" {
			soapPreset = preset
			break
		}
	}
	if soapPreset.ID == "" {
		t.Fatal("nnep-soap-v1 preset not found")
	}
	asmx, err := GenerateWithTrafficProfile("dotnet", "iis-asmx", psk, &soapPreset)
	if err != nil {
		t.Fatalf("GenerateWithTrafficProfile(dotnet/iis-asmx, SOAP): %v", err)
	}
	if asmx.Filename != "noone.asmx" {
		t.Fatalf("ASMX filename = %q, want noone.asmx", asmx.Filename)
	}
	for _, marker := range []string{"WebService", "SoapExtension", "SOAPAction"} {
		if !strings.Contains(asmx.Content, marker) {
			t.Fatalf("ASMX output missing %q", marker)
		}
	}

	// Phase 2 targets compile non-default custom profiles.
	var jsonProfile traffic.TrafficProfile
	for _, p := range presets {
		if p.ID == "nnep-json-api-v1" {
			jsonProfile = p
			break
		}
	}
	if _, err := GenerateWithTrafficProfile("asp", "", psk, &jsonProfile); err != nil {
		t.Fatalf("asp custom traffic profile err = %v", err)
	}
	if _, err := GenerateWithOptions(context.Background(), "java", "", psk, &javagen.JavaOptions{
		Container:      "tomcat",
		Component:      "jakarta_filter",
		TargetJDK:      17,
		Packer:         "jsp",
		TrafficProfile: &jsonProfile,
	}); err != nil && !errors.Is(err, javagen.ErrUnavailable) {
		t.Fatalf("javagen custom traffic profile err = %v", err)
	}
}

func TestGenerateAdvancedDotNetAllTemplatesWithDefaultAndCustomTrafficProfiles(t *testing.T) {
	psk := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	noGateBody := traffic.TrafficProfile{
		ID:   "custom-no-gate-dotnet-adv",
		Name: "No Gate JSON",
		Request: traffic.RequestSpec{
			Method:      "POST",
			ContentType: "application/json",
			Carrier:     traffic.CarrierSpec{Type: traffic.CarrierTemplate, Template: `{"data":"{{payload}}"}`},
			Encoding:    traffic.EncodingBase64URL,
		},
		Response: traffic.ResponseSpec{
			StatusCode:  200,
			ContentType: "application/json",
			Carrier:     traffic.CarrierSpec{Type: traffic.CarrierTemplate, Template: `{"data":"{{payload}}"}`},
			Encoding:    traffic.EncodingBase64URL,
		},
	}
	var jsonPreset traffic.TrafficProfile
	for _, preset := range traffic.BuiltinTrafficProfiles() {
		if preset.ID == "nnep-json-api-v1" {
			jsonPreset = preset
			break
		}
	}
	if jsonPreset.ID == "" {
		t.Fatal("nnep-json-api-v1 preset not found")
	}

	isPipelineIntercept := func(component string) bool {
		switch component {
		case dotnetgen.ComponentMiddleware,
			dotnetgen.ComponentStartupFilter,
			dotnetgen.ComponentMVCFilter,
			dotnetgen.ComponentHTTPModule:
			return true
		default:
			return false
		}
	}

	for _, tmpl := range dotnetgen.Catalog().Templates {
		t.Run(tmpl.ID, func(t *testing.T) {
			opts := &DotNetOptions{
				Mode:          dotnetgen.ModeAdvanced,
				Container:     tmpl.Container,
				Component:     tmpl.Component,
				TargetVersion: tmpl.DefaultTargetVersion,
				Packer:        tmpl.DefaultPacker,
				HTTPMethods:   []string{"PUT"},
			}

			// 1. Default TrafficProfile (nil or explicit DefaultTrafficProfile) must succeed for ALL advanced templates (including aspnet_core/*),
			// even if caller also passed profile="aspnet-core" or "".
			for _, callerProfile := range []string{"", "aspnet-core"} {
				gen, err := GenerateWithDotNetOptions("dotnet", callerProfile, psk, opts, nil)
				if err != nil {
					t.Fatalf("GenerateWithDotNetOptions(%s, profile=%q, default TP): %v", tmpl.ID, callerProfile, err)
				}
				if gen.Profile != tmpl.ID {
					t.Fatalf("generated profile = %q, want %q", gen.Profile, tmpl.ID)
				}
				if !strings.Contains(gen.Content, `CfgReqMethod="PUT"`) {
					t.Fatalf("generated %s runtime did not embed AllowedMethods PUT", tmpl.ID)
				}
			}

			// 2. Non-default body-carrier profile WITHOUT non-body match rule:
			// pipeline-intercepting components must reject, standalone endpoint components must allow.
			_, noGateErr := GenerateWithDotNetOptions("dotnet", "aspnet-core", psk, opts, &noGateBody)
			if isPipelineIntercept(tmpl.Component) {
				if !errors.Is(noGateErr, ErrInvalidInput) {
					t.Fatalf("pipeline component %s accepted custom body profile without non-body match rule: err=%v", tmpl.ID, noGateErr)
				}
			} else if noGateErr != nil {
				t.Fatalf("standalone endpoint component %s rejected custom body profile: %v", tmpl.ID, noGateErr)
			}

			// 3. Non-default body-carrier profile WITH non-body match rule must succeed for all components.
			if _, err := GenerateWithDotNetOptions("dotnet", "", psk, opts, &jsonPreset); err != nil {
				t.Fatalf("GenerateWithDotNetOptions(%s, nnep-json-api-v1): %v", tmpl.ID, err)
			}
		})
	}
}
