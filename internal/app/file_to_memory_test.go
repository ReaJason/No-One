package app

import (
	"errors"
	"strings"
	"testing"
)

func TestExtractFileShellIdentity(t *testing.T) {
	psk := strings.Repeat("ab", 32)
	site := strings.Repeat("cd", 12)
	source := "<%!\nprivate static final String NN_PSK_HEX = \"" + psk + "\";\n" +
		"private static final String NN_SITE_BASE_ID_HEX = \"" + site + "\";\n%>"
	identity, err := ExtractFileShellIdentity(source)
	if err != nil {
		t.Fatalf("ExtractFileShellIdentity: %v", err)
	}
	if identity.PSKHex != psk || identity.SiteBaseIDHex != site {
		t.Fatalf("unexpected identity: %+v", identity)
	}
	if _, err := ExtractFileShellIdentity("<%@ page %>"); err == nil || !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected invalid source rejection, got %v", err)
	}
}

func TestConvertFileToMemoryValidatesInput(t *testing.T) {
	var svc Service
	source := `NN_PSK_HEX = "` + strings.Repeat("ab", 32) + `"; NN_SITE_BASE_ID_HEX = "` + strings.Repeat("cd", 12) + `";`
	if _, err := svc.ConvertFileToMemory(t.Context(), "php", "", source, nil, nil); err == nil {
		t.Fatal("non-java runtime must be rejected")
	}
	if _, err := svc.ConvertFileToMemory(t.Context(), "java", "", source, nil, nil); err == nil {
		t.Fatal("missing java_options must be rejected")
	}
	if _, err := svc.ConvertFileToMemory(t.Context(), "java", "", "not a deployment script", nil, nil); err == nil {
		t.Fatal("missing source identity must be rejected")
	}
}
