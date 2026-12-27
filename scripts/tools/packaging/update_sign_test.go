package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"noone/internal/update"
)

func TestUpdateKeygenSignAndVerify(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if err := runWithIO([]string{"update-keygen"}, strings.NewReader(""), &stdout, &stderr); err != nil {
		t.Fatalf("update-keygen failed: %v (%s)", err, stderr.String())
	}
	var pub, priv string
	for _, line := range strings.Split(strings.TrimSpace(stdout.String()), "\n") {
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

func TestUpdateValidateKeyAndDefaultPublicKey(t *testing.T) {
	origDefaultPub := update.DefaultPublicKey
	t.Cleanup(func() {
		update.DefaultPublicKey = origDefaultPub
	})

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate test keypair: %v", err)
	}
	_, otherPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate second keypair: %v", err)
	}

	pubB64 := base64.StdEncoding.EncodeToString(pub)
	seedB64 := base64.StdEncoding.EncodeToString(priv.Seed())
	fullPrivB64 := base64.StdEncoding.EncodeToString(priv)
	otherSeedB64 := base64.StdEncoding.EncodeToString(otherPriv.Seed())
	update.DefaultPublicKey = pubB64

	t.Run("valid seed matches DefaultPublicKey", func(t *testing.T) {
		t.Setenv("NOONE_UPDATE_SIGNING_KEY", seedB64)
		if err := runWithIO([]string{"update-validate-key"}, strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
			t.Fatalf("update-validate-key failed for valid seed: %v", err)
		}
	})

	t.Run("valid full 64-byte private key matches DefaultPublicKey", func(t *testing.T) {
		t.Setenv("NOONE_UPDATE_SIGNING_KEY", fullPrivB64)
		if err := runWithIO([]string{"update-validate-key"}, strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
			t.Fatalf("update-validate-key failed for valid 64-byte key: %v", err)
		}
	})

	t.Run("missing NOONE_UPDATE_SIGNING_KEY fails", func(t *testing.T) {
		t.Setenv("NOONE_UPDATE_SIGNING_KEY", "")
		err := runWithIO([]string{"update-validate-key"}, strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), "NOONE_UPDATE_SIGNING_KEY") {
			t.Fatalf("expected missing key error, got: %v", err)
		}
	})

	t.Run("malformed base64 NOONE_UPDATE_SIGNING_KEY fails", func(t *testing.T) {
		t.Setenv("NOONE_UPDATE_SIGNING_KEY", "not-valid-base64!!!")
		err := runWithIO([]string{"update-validate-key"}, strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), "decode NOONE_UPDATE_SIGNING_KEY base64") {
			t.Fatalf("expected base64 decode error, got: %v", err)
		}
	})

	t.Run("wrong length NOONE_UPDATE_SIGNING_KEY fails", func(t *testing.T) {
		t.Setenv("NOONE_UPDATE_SIGNING_KEY", base64.StdEncoding.EncodeToString([]byte("short-key")))
		err := runWithIO([]string{"update-validate-key"}, strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), "decoded to") {
			t.Fatalf("expected key length error, got: %v", err)
		}
	})

	t.Run("mismatched NOONE_UPDATE_SIGNING_KEY fails", func(t *testing.T) {
		t.Setenv("NOONE_UPDATE_SIGNING_KEY", otherSeedB64)
		err := runWithIO([]string{"update-validate-key"}, strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), "does not match expected") {
			t.Fatalf("expected key mismatch error, got: %v", err)
		}
	})

	t.Run("update-sign and update-verify default to update.DefaultPublicKey", func(t *testing.T) {
		dir := t.TempDir()
		sumsPath := filepath.Join(dir, "SHA256SUMS.txt")
		sigPath := filepath.Join(dir, "SHA256SUMS.txt.sig")
		if err := os.WriteFile(sumsPath, []byte("e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855  noone-2026.12.0-arm64.dmg\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		t.Setenv("NOONE_UPDATE_SIGNING_KEY", seedB64)
		if err := runWithIO([]string{"update-sign", "-version", "2026.12.0", "-sums", sumsPath, "-out", sigPath}, strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
			t.Fatalf("update-sign with default pub failed: %v", err)
		}
		if err := runWithIO([]string{"update-verify", "-version", "2026.12.0", "-sums", sumsPath, "-sig", sigPath}, strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
			t.Fatalf("update-verify with default pub failed: %v", err)
		}

		t.Setenv("NOONE_UPDATE_SIGNING_KEY", otherSeedB64)
		if err := runWithIO([]string{"update-sign", "-version", "2026.12.0", "-sums", sumsPath, "-out", sigPath}, strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{}); err == nil {
			t.Fatalf("expected update-sign to fail when key mismatches update.DefaultPublicKey")
		}
	})

	t.Run("empty DefaultPublicKey fails closed", func(t *testing.T) {
		update.DefaultPublicKey = ""
		t.Setenv("NOONE_UPDATE_SIGNING_KEY", seedB64)
		err := runWithIO([]string{"update-validate-key"}, strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), "DefaultPublicKey is empty") {
			t.Fatalf("expected empty DefaultPublicKey error, got: %v", err)
		}
	})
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
