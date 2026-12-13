package scriptgen

import (
	"context"
	"encoding/base64"
	"errors"
	"regexp"
	"strings"
	"testing"

	"noone/internal/javaclass"
	"noone/internal/javagen"
	"noone/internal/nnep"
)

func TestGenerateJavaJSPRandomizesCoreConnectorClassName(t *testing.T) {
	psk := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	g1, err := GenerateWithProfile("java", "jsp", psk)
	if err != nil {
		t.Fatalf("GenerateWithProfile #1: %v", err)
	}
	g2, err := GenerateWithProfile("java", "jsp", psk)
	if err != nil {
		t.Fatalf("GenerateWithProfile #2: %v", err)
	}
	reClass := regexp.MustCompile(`NN_CONNECTOR_CLASS\s*=\s*"([^"]+)"`)
	m1 := reClass.FindStringSubmatch(g1.Content)
	m2 := reClass.FindStringSubmatch(g2.Content)
	if len(m1) != 2 || len(m2) != 2 {
		t.Fatalf("missing NN_CONNECTOR_CLASS in generated JSP")
	}
	if strings.Contains(g1.Content, `"NoOneConnector"`) {
		t.Fatalf("generated JSP still hardcodes NoOneConnector class name")
	}
	if !strings.HasSuffix(m1[1], "Connector") || !strings.Contains(m1[1], ".") {
		t.Fatalf("unexpected JSP connector class %q", m1[1])
	}
	if m1[1] == m2[1] {
		t.Fatalf("consecutive JSP generations reused identical connector class %q", m1[1])
	}
	reB64 := regexp.MustCompile(`(?s)NN_CONNECTOR_B64\s*=\s*(.*?);`)
	bm := reB64.FindStringSubmatch(g1.Content)
	if len(bm) != 2 {
		t.Fatalf("missing NN_CONNECTOR_B64 in generated JSP")
	}
	reLit := regexp.MustCompile(`"([^"]+)"`)
	var b64 strings.Builder
	for _, seg := range reLit.FindAllStringSubmatch(bm[1], -1) {
		b64.WriteString(seg[1])
	}
	raw, err := base64.StdEncoding.DecodeString(b64.String())
	if err != nil {
		t.Fatalf("decode embedded connector base64: %v", err)
	}
	gotClass, err := javaclass.ReadClassName(raw)
	if err != nil {
		t.Fatalf("ReadClassName: %v", err)
	}
	if gotClass != m1[1] {
		t.Fatalf("embedded connector class = %q, JSP NN_CONNECTOR_CLASS = %q", gotClass, m1[1])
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
		{"php", "", "standalone", "noone.php", "class NoOneConnector"},
		{"php", "prepend", "prepend", "noone-prepend.php", "Silent prepend mode"},
		{"java", "", "jsp", "noone.jsp", "NN_CONNECTOR_B64"},
		{"java", "jsp", "jsp", "noone.jsp", "NN_CONNECTOR_B64"},
		{"dotnet", "", "aspnet-core", "NoOneMiddleware.cs", "UseNoOneManagement"},
		{"dotnet", "iis-ashx", "iis-ashx", "noone.ashx", "NoOneAspNetHandler"},
		{"nodejs", "", "cjs", "noone-middleware.js", "module.exports = nooneMiddleware"},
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
			if strings.Contains(strings.ToLower(gen.PreviewContent), psk) {
				t.Fatalf("preview content leaked inlined PSK")
			}
			if !strings.Contains(gen.PreviewContent, RedactedPSKPlaceholder) {
				t.Fatalf("preview content missing redacted PSK placeholder")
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

	// Java builtin templates must only expose jsp; non-JSP components are handled via advanced javagen options.
	javaProfiles := ProfilesForRuntime("java")
	if len(javaProfiles) != 1 || javaProfiles[0].ID != "jsp" {
		t.Fatalf("ProfilesForRuntime(java) = %+v, want only [jsp]", javaProfiles)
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
		{"java", "jsp", "NN_REQ_METHOD"},
		{"php", "standalone", "'req_method'"},
		{"php", "prepend", "'req_method'"},
		{"dotnet", "aspnet-core", "CfgReqMethod"},
		{"dotnet", "iis-ashx", "CfgReqMethod"},
		{"nodejs", "cjs", "reqMethod"},
		{"nodejs", "esm", "reqMethod"},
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
			defaultProfile := nnep.DefaultTrafficProfile()
			if generated.TrafficProfileID != defaultProfile.ID || generated.TrafficProfileHash != defaultProfile.Hash {
				t.Fatalf("default traffic metadata = %q/%q, want %q/%q", generated.TrafficProfileID, generated.TrafficProfileHash, defaultProfile.ID, defaultProfile.Hash)
			}
		})
	}
}

func TestGenerateWithTrafficProfileMatrixAndGuards(t *testing.T) {
	psk := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	presets := nnep.BuiltinTrafficProfiles()
	targets := []struct {
		runtime string
		profile string
	}{
		{"java", "jsp"},
		{"php", "standalone"},
		{"php", "prepend"},
		{"dotnet", "aspnet-core"},
		{"dotnet", "iis-ashx"},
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
	noGateBody := nnep.TrafficProfile{
		ID:   "custom-no-gate",
		Name: "No Gate JSON",
		Request: nnep.RequestSpec{
			Method:      "POST",
			ContentType: "application/json",
			Carrier:     nnep.CarrierSpec{Type: nnep.CarrierTemplate, Template: `{"data":"{{payload}}"}`},
			Encoding:    nnep.EncodingBase64URL,
		},
		Response: nnep.ResponseSpec{
			StatusCode:  200,
			ContentType: "application/json",
			Carrier:     nnep.CarrierSpec{Type: nnep.CarrierTemplate, Template: `{"data":"{{payload}}"}`},
			Encoding:    nnep.EncodingBase64URL,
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
		{"php", "standalone"},
		{"dotnet", "iis-ashx"},
	} {
		if _, err := GenerateWithTrafficProfile(standalone.runtime, standalone.profile, psk, &noGateBody); err != nil {
			t.Fatalf("standalone %s/%s rejected valid no-gate profile: %v", standalone.runtime, standalone.profile, err)
		}
	}

	// Phase 2 targets compile non-default custom profiles.
	var jsonProfile nnep.TrafficProfile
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
