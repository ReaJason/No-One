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

	"encoding/json"
	"runtime"

	"noone/internal/assets"
	"noone/internal/comm/traffic"
	"noone/internal/javagen"
	"noone/internal/scriptgen"
)

func openAppForJavaGenTest(t *testing.T) *Service {
	t.Helper()
	ws := t.TempDir()
	svc, err := Open(Options{
		WorkspaceDir: ws,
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
			func() error {
				_, err := svc.PreviewScriptWithAllOptions(ctx, "java", "", "", badOpts, nil, badOpts.TrafficProfile)
				return err
			},
			func() error {
				_, err := svc.GenerateScriptWithRequest(ctx, AdminActor(), site.ID, GenerateScriptRequest{JavaOptions: badOpts})
				return err
			},
			func() error {
				_, err := svc.RotateSiteKeyWithAllOptions(ctx, site.ID, "", "", badOpts, nil, nil)
				return err
			},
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
			func() error {
				_, err := svc.PreviewScriptWithAllOptions(ctx, "java", "", "", validOpts, nil, validOpts.TrafficProfile)
				return err
			},
			func() error {
				_, err := svc.GenerateScriptWithRequest(ctx, AdminActor(), site.ID, GenerateScriptRequest{JavaOptions: validOpts})
				return err
			},
			func() error {
				_, err := svc.RotateSiteKeyWithAllOptions(ctx, site.ID, "", "", validOpts, nil, nil)
				return err
			},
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

		_, err := svc.PreviewScriptWithAllOptions(ctx, "java", "", "", validOpts, nil, validOpts.TrafficProfile)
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

func TestJavaGenPreservesExistingMatchingUserAgentOnExistingSite(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("controlled subprocess stub requires POSIX")
	}
	dir := t.TempDir()
	libDir := filepath.Join(dir, "lib")
	javaDir := filepath.Join(dir, "jre", "bin")
	for _, p := range []string{libDir, javaDir} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "javagen-cli.jar"), []byte("stub-cli"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(libDir, "dep.jar"), []byte("stub-dep"), 0o644); err != nil {
		t.Fatal(err)
	}
	connectorBytes, err := assets.ConnectorArtifact("java")
	if err != nil {
		t.Fatal(err)
	}
	connSum := sha256.Sum256(connectorBytes)
	connSHA := hex.EncodeToString(connSum[:])

	content := "<% /* stub */ %>"
	artSum := sha256.Sum256([]byte(content))
	respPath := filepath.Join(dir, "response.json")
	writeStubResp := func(tp traffic.TrafficProfile) {
		t.Helper()
		withHash, herr := tp.WithHash()
		if herr != nil {
			t.Fatal(herr)
		}
		respJSON, merr := json.Marshal(javagen.Response{
			SchemaVersion:      javagen.SchemaVersion,
			Protocol:           javagen.ProtocolName,
			ConnectorSHA256:    connSHA,
			TrafficProfileID:   withHash.ID,
			TrafficProfileHash: withHash.Hash,
			Artifacts: []javagen.Artifact{{
				Filename:    "NoOne.jsp",
				ContentType: "text/plain",
				Encoding:    "utf8",
				Content:     content,
				SHA256:      hex.EncodeToString(artSum[:]),
			}},
		})
		if merr != nil {
			t.Fatal(merr)
		}
		if werr := os.WriteFile(respPath, append(respJSON, '\n'), 0o644); werr != nil {
			t.Fatal(werr)
		}
	}
	writeStubResp(traffic.DefaultTrafficProfile())
	stubScript := "#!/bin/sh\ncat >/dev/null\ncat '" + respPath + "'\n"
	if err := os.WriteFile(filepath.Join(javaDir, "java"), []byte(stubScript), 0o755); err != nil {
		t.Fatal(err)
	}
	shaFile := func(rel string) string {
		b, rerr := os.ReadFile(filepath.Join(dir, rel))
		if rerr != nil {
			t.Fatal(rerr)
		}
		sum := sha256.Sum256(b)
		return hex.EncodeToString(sum[:])
	}
	manifest, err := json.Marshal(javagen.Manifest{
		SchemaVersion:   javagen.SchemaVersion,
		JarSHA256:       shaFile("javagen-cli.jar"),
		ConnectorSHA256: connSHA,
		LibsSHA256:      map[string]string{"dep.jar": shaFile("lib/dep.jar")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), manifest, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NOONE_JAVAGEN_DIR", dir)

	ctx := context.Background()
	svc := openAppForJavaGenTest(t)
	existingUA := "Mozilla/5.0 (Windows NT 10.0; Win64; x64; lLAqLK) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	site, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:          "Existing Java Site",
		Runtime:       "java",
		CustomHeaders: map[string]string{"User-Agent": existingUA},
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	sameTokenOpts := &javagen.JavaOptions{
		Container:    "tomcat",
		Component:    "filter",
		TargetJDK:    8,
		Packer:       "jsp",
		TrafficMatch: &javagen.TrafficMatch{Mode: "header", Name: "User-Agent", Value: "lLAqLK"},
	}
	for range 8 {
		gen, gerr := svc.GenerateScriptWithRequest(ctx, AdminActor(), site.ID, GenerateScriptRequest{JavaOptions: sameTokenOpts})
		if gerr != nil {
			t.Fatalf("GenerateScriptWithRequest: %v", gerr)
		}
		got := gen.ConnectionPatch.SuggestedHeaders["User-Agent"]
		if got != existingUA {
			t.Fatalf("expected existing User-Agent %q preserved, got %q", existingUA, got)
		}
	}

	rotGen, err := svc.RotateSiteKeyWithAllOptions(ctx, site.ID, "", "", sameTokenOpts, nil, nil)
	if err != nil {
		t.Fatalf("RotateSiteKeyWithAllOptions: %v", err)
	}
	if got := rotGen.ConnectionPatch.SuggestedHeaders["User-Agent"]; got != existingUA {
		t.Fatalf("expected rotate-key to preserve existing User-Agent %q, got %q", existingUA, got)
	}

	changedTokenOpts := &javagen.JavaOptions{
		Container:    "tomcat",
		Component:    "filter",
		TargetJDK:    8,
		Packer:       "jsp",
		TrafficMatch: &javagen.TrafficMatch{Mode: "header", Name: "User-Agent", Value: "NewTok"},
	}
	changedGen, err := svc.GenerateScriptWithRequest(ctx, AdminActor(), site.ID, GenerateScriptRequest{JavaOptions: changedTokenOpts})
	if err != nil {
		t.Fatalf("GenerateScriptWithRequest(changed token): %v", err)
	}
	changedUA := changedGen.ConnectionPatch.SuggestedHeaders["User-Agent"]
	if changedUA == existingUA || !strings.Contains(changedUA, "NewTok") {
		t.Fatalf("expected updated fake User-Agent containing NewTok, got %q", changedUA)
	}

	explicitProfile := traffic.DefaultTrafficProfile()
	explicitProfile.Request.Match = []traffic.MatchRule{{
		Location: "header",
		Name:     "User-Agent",
		Op:       "exact",
		Value:    "ExactProfileUA/1.0",
	}}
	writeStubResp(explicitProfile)
	profileGen, err := svc.GenerateScriptWithRequest(ctx, AdminActor(), site.ID, GenerateScriptRequest{JavaOptions: sameTokenOpts, TrafficProfile: &explicitProfile})
	if err != nil {
		t.Fatalf("GenerateScriptWithRequest: %v", err)
	}
	if got := profileGen.ConnectionPatch.SuggestedHeaders["User-Agent"]; got != "ExactProfileUA/1.0" {
		t.Fatalf("expected explicit TrafficProfile exact match to win, got %q", got)
	}
}
