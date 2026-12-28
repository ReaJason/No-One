package app

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"noone/internal/builder"
	"noone/internal/comm/envelope"
	"noone/internal/comm/traffic"
	"noone/internal/javagen"
)

func TestConvertFileToMemoryEndToEnd(t *testing.T) {
	dir, _ := filepath.Abs(filepath.Join("..", "..", "build", "javagen"))
	t.Setenv("NOONE_JAVAGEN_DIR", dir)
	if !javagen.DefaultRunner().Status().Available {
		t.Skipf("javagen runtime unavailable at %s", dir)
	}
	pskHex := strings.Repeat("ab", 32)
	psk := make([]byte, 32)
	for i := range psk {
		psk[i] = 0xab
	}
	siteBase, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		t.Fatal(err)
	}
	tp := traffic.DefaultTrafficProfile()
	built, err := builder.NewGenerator().Build(builder.BuildRequest{Runtime: "java", Profile: "jsp", PSKHex: pskHex, SiteBaseID: siteBase, TrafficProfile: &tp})
	if err != nil {
		t.Fatalf("build deployment script: %v", err)
	}
	if !strings.Contains(built.Content, "NN_PSK_HEX") {
		t.Fatalf("generated JSP missing PSK constant: %s", built.Content[:min(200, len(built.Content))])
	}
	opts := javagen.JavaOptions{Container: "tomcat", Component: "filter", TargetJDK: 8, Packer: "jsp", URLPattern: "/*",
		TrafficMatch: &javagen.TrafficMatch{Mode: "header", Name: "X-Gate", Value: "gate-token"}}
	svc := &Service{}
	res, err := svc.ConvertFileToMemory(context.Background(), "java", "jsp", built.Content, &opts, &tp)
	if err != nil {
		t.Fatalf("ConvertFileToMemory: %v", err)
	}
	if res.Script == nil || len(res.Script.Artifacts) == 0 {
		t.Fatalf("no converted artifacts: %+v", res)
	}
	if res.Script.ConnectorSHA256 == "" {
		t.Fatal("missing connector sha")
	}
	if !strings.Contains(res.Script.DeployGuide, "Injector Class:") {
		t.Fatalf("guide missing injector info: %s", res.Script.DeployGuide)
	}
	if res.PSKHex != pskHex {
		t.Fatalf("PSK mismatch %q", res.PSKHex)
	}
}
