package builder

import (
	"encoding/hex"
	"strings"
	"testing"

	"noone/internal/comm/envelope"
	"noone/internal/comm/traffic"
)

func TestBuildInjectsIdentityAndNNEP2Frame(t *testing.T) {
	psk := strings.Repeat("01", 32)
	engine := NewGenerator()
	for _, runtime := range []string{"php", "dotnet", "nodejs", "asp", "java"} {
		result, err := engine.Build(BuildRequest{Runtime: runtime, PSKHex: psk})
		if err != nil {
			t.Fatalf("Build(%s): %v", runtime, err)
		}
		if !strings.Contains(result.Content, result.SiteBaseIDHex) {
			t.Errorf("%s omitted SiteBaseID", runtime)
		}
		if strings.Contains(result.PreviewContent, psk) {
			t.Errorf("%s preview leaked PSK", runtime)
		}
		if runtime != "java" && !strings.Contains(result.Content, "72") {
			t.Errorf("%s did not update minimum frame size", runtime)
		}
	}
}

func TestBuildUsesExplicitSiteBaseID(t *testing.T) {
	var id [envelope.SiteBaseIDSize]byte
	for i := range id {
		id[i] = byte(i + 1)
	}
	result, err := NewGenerator().Build(BuildRequest{Runtime: "php", PSKHex: strings.Repeat("ab", 32), SiteBaseID: id})
	if err != nil {
		t.Fatal(err)
	}
	if result.SiteBaseIDHex != hex.EncodeToString(id[:]) {
		t.Fatalf("SiteBaseID = %q", result.SiteBaseIDHex)
	}
}

func TestBuildRejectsInvalidIdentityAndProfile(t *testing.T) {
	engine := NewGenerator()
	for _, req := range []BuildRequest{
		{Runtime: "php", PSKHex: "01"},
		{Runtime: "ruby", PSKHex: strings.Repeat("01", 32)},
		{Runtime: "java", Profile: "filter", PSKHex: strings.Repeat("01", 32)},
	} {
		if _, err := engine.Build(req); err == nil {
			t.Fatalf("Build(%+v) succeeded", req)
		}
	}
}

func TestBuildTrafficProfileAndPruning(t *testing.T) {
	tp := traffic.DefaultTrafficProfile()
	result, err := NewGenerator().Build(BuildRequest{Runtime: "php", Profile: "prepend", PSKHex: strings.Repeat("01", 32), TrafficProfile: &tp})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(result.Content, "@mux:") {
		t.Fatal("stateless artifact retains mux sections")
	}
	tp.Request.Match = []traffic.MatchRule{
		{Location: "header", Name: "X-Channel", Op: "exact", Value: "sync"},
		{Location: "query", Name: "version", Op: "exact", Value: "2"},
		{Location: "cookie", Name: "route", Op: "exact", Value: "edge"},
	}
	result, err = NewGenerator().Build(BuildRequest{Runtime: "nodejs", PSKHex: strings.Repeat("01", 32), TrafficProfile: &tp})
	if err != nil {
		t.Fatal(err)
	}
	patch := result.ConnectionPatch
	if patch == nil || patch.SuggestedHeaders["X-Channel"] != "sync" || patch.SuggestedHeaders["Cookie"] != "route=edge" || patch.SuggestedQueryParams["version"] != "2" {
		t.Fatalf("connection patch = %+v", patch)
	}
}
