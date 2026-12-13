package scriptgen

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"noone/internal/assets"
	"noone/internal/javagen"
)

func TestAdvancedJavaGenerationSharesConcurrencyLimit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("controlled subprocess script requires POSIX")
	}
	dir := t.TempDir()
	libDir := filepath.Join(dir, "lib")
	javaDir := filepath.Join(dir, "jre", "bin")
	for _, path := range []string{libDir, javaDir} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "javagen-cli.jar"), []byte("stub-cli"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(libDir, "dependency.jar"), []byte("stub-library"), 0o644); err != nil {
		t.Fatal(err)
	}
	content := "advanced artifact"
	sum := sha256.Sum256([]byte(content))
	response, err := json.Marshal(javagen.Response{
		SchemaVersion:   javagen.SchemaVersion,
		Protocol:        javagen.ProtocolName,
		ConnectorSHA256: "unused",
		Artifacts: []javagen.Artifact{{
			Filename: "NoOne.jsp", ContentType: "text/plain",
			Encoding: "utf8", Content: content, SHA256: hex.EncodeToString(sum[:]),
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var decoded javagen.Response
	if err := json.Unmarshal(response, &decoded); err != nil {
		t.Fatal(err)
	}
	decoded.ConnectorSHA256 = expectedConnectorSHA256(t)
	response, err = json.Marshal(decoded)
	if err != nil {
		t.Fatal(err)
	}
	startedPath := filepath.Join(dir, "started")
	releasePath := filepath.Join(dir, "release")
	script := "#!/bin/sh\n" +
		"cat >/dev/null\n" +
		"printf 'started\\n' >> '" + startedPath + "'\n" +
		"while [ ! -f '" + releasePath + "' ]; do sleep 0.01; done\n" +
		"printf '%s\\n' '" + string(response) + "'\n"
	if err := os.WriteFile(filepath.Join(javaDir, "java"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	shaFile := func(name string) string {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		return hex.EncodeToString(sum[:])
	}
	manifest, err := json.Marshal(javagen.Manifest{
		SchemaVersion:   javagen.SchemaVersion,
		JarSHA256:       shaFile("javagen-cli.jar"),
		ConnectorSHA256: decoded.ConnectorSHA256,
		LibsSHA256:      map[string]string{"dependency.jar": shaFile("lib/dependency.jar")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), manifest, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NOONE_JAVAGEN_DIR", dir)

	startedCount := func() int {
		data, err := os.ReadFile(startedPath)
		if err != nil {
			return 0
		}
		text := strings.TrimSpace(string(data))
		if text == "" {
			return 0
		}
		return len(strings.Split(text, "\n"))
	}
	release := func() {
		_ = os.WriteFile(releasePath, []byte("continue"), 0o644)
	}
	defer release()
	opts := javagen.JavaOptions{
		Container: "tomcat", Component: "filter",
		TargetJDK: 8, Packer: "jsp",
		TrafficMatch: &javagen.TrafficMatch{Mode: "header", Name: "X-Gate", Value: "v"},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	const calls = 6
	errs := make(chan error, calls)
	var wg sync.WaitGroup
	for range calls {
		wg.Add(1)
		go func() {
			defer wg.Done()
			generated, err := GenerateWithOptions(ctx, "java", "jsp", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", &opts)
			if err == nil && generated.Profile != "javagen:tomcat-filter-jsp" {
				err = os.ErrInvalid
			}
			errs <- err
		}()
	}
	deadline := time.Now().Add(5 * time.Second)
	for startedCount() < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := startedCount(); got != 2 {
		release()
		wg.Wait()
		t.Fatalf("started subprocesses=%d, want 2", got)
	}
	time.Sleep(100 * time.Millisecond)
	if got := startedCount(); got != 2 {
		release()
		wg.Wait()
		t.Fatalf("shared runner exceeded subprocess limit: started=%d", got)
	}
	release()
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if got := startedCount(); got != calls {
		t.Fatalf("started subprocesses=%d, want %d", got, calls)
	}
}

func expectedConnectorSHA256(t *testing.T) string {
	t.Helper()
	data, err := assets.ConnectorArtifact("java")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
