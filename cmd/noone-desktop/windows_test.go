package main

import (
	"strings"
	"testing"
)

func TestFrontendDevURL(t *testing.T) {
	for _, valid := range []string{"", "http://127.0.0.1:5173", "http://localhost:5173", "http://[::1]:5173"} {
		if _, err := frontendDevURL(valid); err != nil {
			t.Errorf("frontendDevURL(%q): %v", valid, err)
		}
	}
	for _, invalid := range []string{"http://0.0.0.0:5173", "https://127.0.0.1:5173", "http://example.com", "javascript:alert(1)", "http://127.0.0.1.evil.test"} {
		if _, err := frontendDevURL(invalid); err == nil {
			t.Errorf("frontendDevURL(%q) accepted an invalid URL", invalid)
		}
	}
}

func TestFrontendPreload(t *testing.T) {
	devScript, err := frontendPreload("http://127.0.0.1:5173", "http://127.0.0.1:18760", "0123456789abcdef0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`["mygo://localhost","http://mygo.localhost","http://127.0.0.1:5173"]`,
		`window.top !== window`,
		`"apiBaseURL":""`,
		`"token":"0123456789abcdef0123456789abcdef0123456789abcdef"`,
	} {
		if !strings.Contains(devScript, want) {
			t.Errorf("dev preload missing %q", want)
		}
	}
	if strings.Contains(devScript, "document.head") {
		t.Error("preload must not depend on a DOM element before document start")
	}

	embeddedScript, err := frontendPreload("", "http://127.0.0.1:54321/", "0123456789abcdef0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`["mygo://localhost","http://mygo.localhost"]`,
		`"apiBaseURL":"http://127.0.0.1:54321"`,
		`"token":"0123456789abcdef0123456789abcdef0123456789abcdef"`,
	} {
		if !strings.Contains(embeddedScript, want) {
			t.Errorf("embedded preload missing %q", want)
		}
	}
}

func TestDevBrowserDebugURL(t *testing.T) {
	got := devBrowserDebugURL("http://127.0.0.1:5173/", "abc123token")
	want := "http://127.0.0.1:5173/#noone-dev-token=abc123token"
	if got != want {
		t.Fatalf("devBrowserDebugURL = %q, want %q", got, want)
	}
	if empty := devBrowserDebugURL("", "abc123token"); empty != "" {
		t.Fatalf("expected empty debug URL without dev base URL, got %q", empty)
	}
	if empty := devBrowserDebugURL("http://127.0.0.1:5173", ""); empty != "" {
		t.Fatalf("expected empty debug URL without session token, got %q", empty)
	}
}
