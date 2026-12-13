package app

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"noone/internal/javagen"
	"noone/internal/scriptgen"
	"noone/internal/secrets"
)

func openAppForJavaGenTest(t *testing.T) *Service {
	t.Helper()
	ws := t.TempDir()
	sec, err := secrets.NewFileStore(filepath.Join(ws, "keyring"))
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	svc, err := Open(Options{
		WorkspaceDir: ws,
		SecretStore:  sec,
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	return svc
}

func TestScriptGenErrorClassificationPreserved(t *testing.T) {
	ctx := context.Background()
	svc := openAppForJavaGenTest(t)

	site, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:    "Java Site",
		Runtime: "java",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	validOpts := &javagen.JavaOptions{
		Container:    "tomcat",
		Component:    "jakarta_filter",
		TargetJDK:    17,
		Packer:       "jsp",
		TrafficMatch: &javagen.TrafficMatch{Mode: "header", Name: "X-Gate", Value: "secret"},
	}

	t.Run("invalid options wrap ErrInvalidInput and javagen.ErrInvalidInput", func(t *testing.T) {
		badOpts := &javagen.JavaOptions{Container: "invalid"}
		for _, fn := range []func() error{
			func() error { _, err := svc.PreviewScriptWithOptions(ctx, "java", "", "", badOpts); return err },
			func() error {
				_, err := svc.GenerateScriptWithOptions(ctx, AdminActor(), site.ID, "", badOpts)
				return err
			},
			func() error { _, err := svc.RotateSiteKeyWithOptions(ctx, site.ID, "", badOpts); return err },
		} {
			err := fn()
			if !errors.Is(err, ErrInvalidInput) || !errors.Is(err, javagen.ErrInvalidInput) {
				t.Fatalf("expected ErrInvalidInput + javagen.ErrInvalidInput, got %v", err)
			}
		}
	})

	t.Run("unavailable runtime preserves javagen.ErrUnavailable and is not ErrInvalidInput", func(t *testing.T) {
		t.Setenv("NOONE_JAVAGEN_DIR", filepath.Join(t.TempDir(), "missing"))
		for _, fn := range []func() error{
			func() error { _, err := svc.PreviewScriptWithOptions(ctx, "java", "", "", validOpts); return err },
			func() error {
				_, err := svc.GenerateScriptWithOptions(ctx, AdminActor(), site.ID, "", validOpts)
				return err
			},
			func() error { _, err := svc.RotateSiteKeyWithOptions(ctx, site.ID, "", validOpts); return err },
		} {
			err := fn()
			if !errors.Is(err, javagen.ErrUnavailable) {
				t.Fatalf("expected javagen.ErrUnavailable, got %v", err)
			}
			if errors.Is(err, ErrInvalidInput) {
				t.Fatalf("ErrUnavailable must not be wrapped as ErrInvalidInput: %v", err)
			}
		}
	})

	t.Run("tampered manifest preserves javagen.ErrIntegrity and is not ErrInvalidInput", func(t *testing.T) {
		dir := t.TempDir()
		jreBin := filepath.Join(dir, "jre", "bin")
		if err := os.MkdirAll(jreBin, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "javagen-cli.jar"), []byte("stub"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(jreBin, "java"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(jreBin, "java.exe"), []byte("stub"), 0o755); err != nil {
			t.Fatal(err)
		}
		// Missing manifest.json triggers ErrIntegrity
		t.Setenv("NOONE_JAVAGEN_DIR", dir)

		_, err := svc.PreviewScriptWithOptions(ctx, "java", "", "", validOpts)
		if !errors.Is(err, javagen.ErrIntegrity) {
			t.Fatalf("expected javagen.ErrIntegrity, got %v", err)
		}
		if errors.Is(err, ErrInvalidInput) {
			t.Fatalf("ErrIntegrity must not be wrapped as ErrInvalidInput: %v", err)
		}
	})
}

func TestWriteGeneratedArtifactsToWorkspace(t *testing.T) {
	classBytes := []byte{0xCA, 0xFE, 0xBA, 0xBE, 0x00, 0x00, 0x00, 0x34}
	classSum := sha256.Sum256(classBytes)
	classSHA := hex.EncodeToString(classSum[:])
	classB64 := base64.StdEncoding.EncodeToString(classBytes)

	jspText := "<%@ page contentType=\"text/plain\" %>"
	jspSum := sha256.Sum256([]byte(jspText))
	jspSHA := hex.EncodeToString(jspSum[:])

	t.Run("rejects invalid base64 without writing file", func(t *testing.T) {
		scriptsDir := t.TempDir()
		gen := &scriptgen.GeneratedScript{
			Runtime:  "java",
			Filename: "NoOne.class",
			Content:  "!!!not-valid-base64!!!",
			Artifacts: []scriptgen.ScriptArtifact{{
				Filename:    "NoOne.class",
				ContentType: "application/java-vm",
				Encoding:    "base64",
				Content:     "!!!not-valid-base64!!!",
				SHA256:      classSHA,
			}},
		}
		_, _, err := writeGeneratedArtifactsToWorkspace(scriptsDir, "site_1", "", gen)
		if !errors.Is(err, javagen.ErrIntegrity) {
			t.Fatalf("expected ErrIntegrity on bad base64, got %v", err)
		}
		if _, statErr := os.Stat(filepath.Join(scriptsDir, "site_1", "NoOne.class")); !os.IsNotExist(statErr) {
			t.Fatalf("corrupted base64 artifact must not be written to disk")
		}
	})

	t.Run("rejects unsupported encoding without writing file", func(t *testing.T) {
		scriptsDir := t.TempDir()
		gen := &scriptgen.GeneratedScript{
			Runtime:  "java",
			Filename: "NoOne.bin",
			Content:  "deadbeef",
			Artifacts: []scriptgen.ScriptArtifact{{
				Filename: "NoOne.bin",
				Encoding: "hex",
				Content:  "deadbeef",
			}},
		}
		_, _, err := writeGeneratedArtifactsToWorkspace(scriptsDir, "site_1", "", gen)
		if !errors.Is(err, javagen.ErrIntegrity) {
			t.Fatalf("expected ErrIntegrity on unsupported encoding, got %v", err)
		}
	})

	t.Run("writes all artifacts for multi-artifact output", func(t *testing.T) {
		scriptsDir := t.TempDir()
		gen := &scriptgen.GeneratedScript{
			Runtime:  "java",
			Filename: "NoOne.jsp",
			Content:  jspText,
			Artifacts: []scriptgen.ScriptArtifact{
				{
					Filename:    "NoOne.jsp",
					ContentType: "text/plain; charset=utf-8",
					Encoding:    "utf8",
					Content:     jspText,
					SHA256:      jspSHA,
				},
				{
					Filename:    "NoOneInjector.class",
					ContentType: "application/java-vm",
					Encoding:    "base64",
					Content:     classB64,
					SHA256:      classSHA,
				},
			},
		}
		dl, _, err := writeGeneratedArtifactsToWorkspace(scriptsDir, "site_multi", "", gen)
		if err != nil {
			t.Fatalf("writeGeneratedArtifactsToWorkspace failed: %v", err)
		}
		if len(dl.Artifacts) != 2 {
			t.Fatalf("expected 2 written artifacts, got %d", len(dl.Artifacts))
		}
		gotJSP, err := os.ReadFile(dl.Artifacts[0].LocalPath)
		if err != nil || string(gotJSP) != jspText {
			t.Fatalf("first artifact mismatch: err=%v content=%q", err, string(gotJSP))
		}
		gotClass, err := os.ReadFile(dl.Artifacts[1].LocalPath)
		if err != nil || !bytes.Equal(gotClass, classBytes) {
			t.Fatalf("second artifact mismatch: err=%v got=%x", err, gotClass)
		}
		if dl.LocalPath != dl.Artifacts[0].LocalPath {
			t.Fatalf("expected LocalPath=%q, got %q", dl.Artifacts[0].LocalPath, dl.LocalPath)
		}
	})

	t.Run("bundles multi-artifact output into zip when save_as ends with .zip", func(t *testing.T) {
		scriptsDir := t.TempDir()
		gen := &scriptgen.GeneratedScript{
			Runtime:  "java",
			Filename: "NoOne.jsp",
			Content:  jspText,
			Artifacts: []scriptgen.ScriptArtifact{
				{
					Filename:    "NoOne.jsp",
					ContentType: "text/plain; charset=utf-8",
					Encoding:    "utf8",
					Content:     jspText,
					SHA256:      jspSHA,
				},
				{
					Filename:    "NoOneInjector.class",
					ContentType: "application/java-vm",
					Encoding:    "base64",
					Content:     classB64,
					SHA256:      classSHA,
				},
			},
		}
		dl, _, err := writeGeneratedArtifactsToWorkspace(scriptsDir, "site_zip", "site_zip/bundle.zip", gen)
		if err != nil {
			t.Fatalf("writeGeneratedArtifactsToWorkspace(.zip) failed: %v", err)
		}
		if !strings.HasSuffix(dl.LocalPath, "bundle.zip") {
			t.Fatalf("expected zip path, got %q", dl.LocalPath)
		}
		zr, err := zip.OpenReader(dl.LocalPath)
		if err != nil {
			t.Fatalf("zip.OpenReader: %v", err)
		}
		defer zr.Close()
		if len(zr.File) != 2 {
			t.Fatalf("expected 2 files in zip, got %d", len(zr.File))
		}
		files := make(map[string][]byte)
		for _, f := range zr.File {
			rc, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			b, err := io.ReadAll(rc)
			_ = rc.Close()
			if err != nil {
				t.Fatal(err)
			}
			files[f.Name] = b
		}
		if string(files["NoOne.jsp"]) != jspText {
			t.Fatalf("zip entry NoOne.jsp mismatch")
		}
		if !bytes.Equal(files["NoOneInjector.class"], classBytes) {
			t.Fatalf("zip entry NoOneInjector.class mismatch")
		}
	})

	t.Run("multi-artifact fails atomically if second artifact has invalid base64", func(t *testing.T) {
		scriptsDir := t.TempDir()
		gen := &scriptgen.GeneratedScript{
			Runtime:  "java",
			Filename: "NoOne.jsp",
			Content:  jspText,
			Artifacts: []scriptgen.ScriptArtifact{
				{Filename: "NoOne.jsp", Encoding: "utf8", Content: jspText, SHA256: jspSHA},
				{Filename: "Bad.class", Encoding: "base64", Content: "@@@bad@@@", SHA256: classSHA},
			},
		}
		_, _, err := writeGeneratedArtifactsToWorkspace(scriptsDir, "site_fail", "", gen)
		if !errors.Is(err, javagen.ErrIntegrity) {
			t.Fatalf("expected ErrIntegrity, got %v", err)
		}
		if _, statErr := os.Stat(filepath.Join(scriptsDir, "site_fail", "NoOne.jsp")); !os.IsNotExist(statErr) {
			t.Fatalf("no partial files should be written when a later artifact fails decoding")
		}
	})

	t.Run("rejects path traversal in artifact filename", func(t *testing.T) {
		scriptsDir := t.TempDir()
		gen := &scriptgen.GeneratedScript{
			Runtime:  "java",
			Filename: "NoOne.jsp",
			Content:  jspText,
			Artifacts: []scriptgen.ScriptArtifact{
				{Filename: "NoOne.jsp", Encoding: "utf8", Content: jspText},
				{Filename: "../escape.class", Encoding: "base64", Content: classB64},
			},
		}
		_, _, err := writeGeneratedArtifactsToWorkspace(scriptsDir, "site_trav", "", gen)
		if !errors.Is(err, javagen.ErrIntegrity) {
			t.Fatalf("expected ErrIntegrity on traversal filename, got %v", err)
		}
	})
}
