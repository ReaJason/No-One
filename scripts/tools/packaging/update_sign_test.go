package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpdateKeygenSignAndVerify(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if err := runWithIO([]string{"update-keygen"}, strings.NewReader(""), &stdout, &stderr); err != nil {
		t.Fatalf("update-keygen failed: %v (%s)", err, stderr.String())
	}
	var pub, priv string
	for line := range strings.SplitSeq(strings.TrimSpace(stdout.String()), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			switch k {
			case "NOONE_UPDATE_PUBLIC_KEY":
				pub = strings.TrimSpace(v)
			case "NOONE_UPDATE_SIGNING_KEY":
				priv = strings.TrimSpace(v)
			}
		}
	}
	if pub == "" || priv == "" {
		t.Fatalf("expected both keys from update-keygen, got:\n%s", stdout.String())
	}

	dir := t.TempDir()
	sumsPath := filepath.Join(dir, "SHA256SUMS.txt")
	sigPath := filepath.Join(dir, "SHA256SUMS.txt.sig")
	if err := os.WriteFile(sumsPath, []byte("e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855  noone-2026.12.0-alpha.1-arm64.dmg\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("NOONE_UPDATE_SIGNING_KEY", priv)
	if err := runWithIO([]string{"update-sign", "-version", "v2026.12.0-alpha.1", "-sums", sumsPath, "-out", sigPath, "-expected-pub", pub}, strings.NewReader(""), &stdout, &stderr); err != nil {
		t.Fatalf("update-sign failed: %v", err)
	}
	if err := runWithIO([]string{"update-verify", "-version", "2026.12.0-alpha.1", "-sums", sumsPath, "-sig", sigPath, "-pub", pub}, strings.NewReader(""), &stdout, &stderr); err != nil {
		t.Fatalf("update-verify failed: %v", err)
	}
	if err := runWithIO([]string{"update-verify", "-version", "2026.12.0-alpha.2", "-sums", sumsPath, "-sig", sigPath, "-pub", pub}, strings.NewReader(""), &stdout, &stderr); err == nil {
		t.Fatalf("expected update-verify to fail when version differs")
	}
}

func TestVersionPickStableAndPreview(t *testing.T) {
	tags := "v0.1.1-alpha.1\nv0.1.0\nv2026.12.0-alpha.2\nv2026.12.0-alpha.10\nv2026.12.0-beta.1\nv2026.12.0-rc.1\nv2026.13.0\n"

	var out bytes.Buffer
	if err := runWithIO([]string{"version-pick", "-channel", "preview"}, strings.NewReader(tags), &out, &bytes.Buffer{}); err != nil {
		t.Fatalf("version-pick preview failed: %v", err)
	}
	if got := strings.TrimSpace(out.String()); got != "v2026.12.0-rc.1" {
		t.Fatalf("preview pick = %q, want v2026.12.0-rc.1", got)
	}

	out.Reset()
	if err := runWithIO([]string{"version-pick", "-channel", "stable"}, strings.NewReader(tags), &out, &bytes.Buffer{}); err != nil {
		t.Fatalf("version-pick stable failed: %v", err)
	}
	if got := strings.TrimSpace(out.String()); got != "v0.1.0" {
		t.Fatalf("stable pick = %q, want v0.1.0", got)
	}

	// Formal v2026.12.0 must outrank v2026.12.0-rc.1 (unlike GNU sort -V).
	out.Reset()
	if err := runWithIO([]string{"version-pick", "-channel", "preview"}, strings.NewReader(tags+"v2026.12.0\n"), &out, &bytes.Buffer{}); err != nil {
		t.Fatalf("version-pick preview with formal 2026.12.0 failed: %v", err)
	}
	if got := strings.TrimSpace(out.String()); got != "v2026.12.0" {
		t.Fatalf("preview pick with formal = %q, want v2026.12.0", got)
	}

	// Legacy semver-pick alias continues to work for compatibility.
	out.Reset()
	if err := runWithIO([]string{"semver-pick", "-channel", "stable"}, strings.NewReader(tags+"v2026.12.0\nv2027.1.0\n"), &out, &bytes.Buffer{}); err != nil {
		t.Fatalf("semver-pick alias failed: %v", err)
	}
	if got := strings.TrimSpace(out.String()); got != "v2027.1.0" {
		t.Fatalf("semver-pick alias = %q, want v2027.1.0", got)
	}

	// Only prereleases present with -allow-empty on stable channel returns empty output and exit 0.
	out.Reset()
	if err := runWithIO([]string{"version-pick", "-channel", "stable", "-allow-empty"}, strings.NewReader("v2026.12.0-alpha.1\n"), &out, &bytes.Buffer{}); err != nil {
		t.Fatalf("version-pick stable -allow-empty failed: %v", err)
	}
	if got := strings.TrimSpace(out.String()); got != "" {
		t.Fatalf("stable pick -allow-empty = %q, want empty", got)
	}
}
