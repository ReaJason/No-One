package javagen

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"noone/internal/comm/traffic"
)

const testPSK = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func javagenBuiltinTrafficProfileForTest(t *testing.T, id string) traffic.TrafficProfile {
	t.Helper()
	for _, profile := range traffic.BuiltinTrafficProfiles() {
		if profile.ID == id {
			return profile
		}
	}
	t.Fatalf("builtin traffic profile %q not found", id)
	return traffic.TrafficProfile{}
}

func writeValidManifest(t *testing.T, dir string) {
	t.Helper()
	connSHA, err := expectedConnectorSHA256()
	if err != nil {
		t.Fatal(err)
	}
	jarSHA, err := fileSHA256Hex(filepath.Join(dir, cliJarName))
	if err != nil {
		t.Fatal(err)
	}
	libs := make(map[string]string)
	libDir := filepath.Join(dir, "lib")
	if entries, err := os.ReadDir(libDir); err == nil {
		for _, e := range entries {
			if strings.HasSuffix(strings.ToLower(e.Name()), ".jar") {
				h, err := fileSHA256Hex(filepath.Join(libDir, e.Name()))
				if err != nil {
					t.Fatal(err)
				}
				libs[e.Name()] = h
			}
		}
	}
	mf := Manifest{
		Version:         "1.0.0",
		SchemaVersion:   SchemaVersion,
		JarSHA256:       jarSHA,
		ConnectorSHA256: connSHA,
		LibsSHA256:      libs,
	}
	raw, err := json.MarshalIndent(mf, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, manifestName), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func setupMockJavagenDir(t *testing.T, scriptBody string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("mock POSIX script test runs on unix")
	}
	dir := t.TempDir()
	jreBin := filepath.Join(dir, "jre", "bin")
	libDir := filepath.Join(dir, "lib")
	if err := os.MkdirAll(jreBin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(libDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, cliJarName), []byte("stub-jar"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(libDir, "dep.jar"), []byte("stub-dep-jar"), 0o644); err != nil {
		t.Fatal(err)
	}
	javaPath := filepath.Join(jreBin, "java")
	if err := os.WriteFile(javaPath, []byte("#!/bin/sh\n"+scriptBody+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeValidManifest(t, dir)
	t.Setenv("NOONE_JAVAGEN_DIR", dir)
	return dir
}

func TestStatusUnavailableWithoutDir(t *testing.T) {
	t.Setenv("NOONE_JAVAGEN_DIR", filepath.Join(t.TempDir(), "missing"))
	r := NewRunner()
	st := r.Status()
	if st.Available {
		t.Fatalf("expected unavailable status, got %+v", st)
	}
	_, err := r.Generate(context.Background(), testPSK, JavaOptions{
		Container:    "tomcat",
		Component:    "jakarta_filter",
		TargetJDK:    17,
		Packer:       "jsp",
		TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "v"},
	})
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable, got %v", err)
	}
}

func TestGenerateMockSuccessUTF8AndBase64(t *testing.T) {
	connSHA, err := expectedConnectorSHA256()
	if err != nil {
		t.Fatal(err)
	}
	content := "<%@ page import=\"java.util.*\" %>"
	sum := sha256.Sum256([]byte(content))
	artSHA := hex.EncodeToString(sum[:])

	binBytes := []byte{0xCA, 0xFE, 0xBA, 0xBE, 0x00, 0x00, 0x00, 0x34}
	binSum := sha256.Sum256(binBytes)
	binSHA := hex.EncodeToString(binSum[:])
	binB64 := base64.StdEncoding.EncodeToString(binBytes)

	resp := Response{
		SchemaVersion:   SchemaVersion,
		Protocol:        ProtocolName,
		ConnectorSHA256: connSHA,
		Artifacts: []Artifact{
			{
				Filename:    "NoOne.jsp",
				ContentType: "text/plain; charset=utf-8",
				Encoding:    "utf8",
				Content:     content,
				SHA256:      artSHA,
			},
			{
				Filename:    "NoOne.class",
				ContentType: "application/java-vm",
				Encoding:    "base64",
				Content:     binB64,
				SHA256:      binSHA,
			},
		},
		DeployGuide:   "deploy",
		RollbackGuide: "rollback",
	}
	rawResp, _ := json.Marshal(resp)
	setupMockJavagenDir(t, "cat >/dev/null\nprintf '%s\\n' '"+string(rawResp)+"'")

	r := NewRunner()
	if !r.Status().Available {
		t.Fatalf("expected Status().Available == true")
	}
	got, err := r.Generate(context.Background(), testPSK, JavaOptions{
		Container:    "tomcat",
		Component:    "jakarta_filter",
		TargetJDK:    17,
		Packer:       "jsp",
		URLPattern:   "/*",
		TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "secret"},
	})
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	if len(got.Artifacts) != 2 {
		t.Fatalf("expected 2 artifacts, got %d", len(got.Artifacts))
	}
	if got.ConnectorSHA256 != connSHA {
		t.Fatalf("connector sha mismatch")
	}
}

func TestGenerateRejectsConnectorMismatch(t *testing.T) {
	content := "ok"
	sum := sha256.Sum256([]byte(content))
	resp := Response{
		SchemaVersion:   SchemaVersion,
		Protocol:        ProtocolName,
		ConnectorSHA256: strings.Repeat("0", 64),
		Artifacts: []Artifact{{
			Filename:    "NoOne.jsp",
			ContentType: "text/plain",
			Encoding:    "utf8",
			Content:     content,
			SHA256:      hex.EncodeToString(sum[:]),
		}},
	}
	rawResp, _ := json.Marshal(resp)
	setupMockJavagenDir(t, "cat >/dev/null\nprintf '%s\\n' '"+string(rawResp)+"'")

	_, err := NewRunner().Generate(context.Background(), testPSK, JavaOptions{
		Container:    "tomcat",
		Component:    "filter",
		TargetJDK:    8,
		Packer:       "jsp",
		TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "v"},
	})
	if err == nil || !errors.Is(err, ErrIntegrity) || !strings.Contains(err.Error(), "connector_sha256 mismatch") {
		t.Fatalf("expected ErrIntegrity connector_sha256 mismatch error, got %v", err)
	}
}

func TestGenerateRejectsTamperedArtifactSHA256(t *testing.T) {
	connSHA, err := expectedConnectorSHA256()
	if err != nil {
		t.Fatal(err)
	}
	opts := JavaOptions{
		Container:    "tomcat",
		Component:    "filter",
		TargetJDK:    8,
		Packer:       "jsp",
		TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "v"},
	}

	origUTF8 := "<%@ page contentType=\"text/plain\" %>"
	origUTF8Sum := sha256.Sum256([]byte(origUTF8))
	origBin := []byte{0xCA, 0xFE, 0xBA, 0xBE, 0x00, 0x00, 0x00, 0x34}
	origBinSum := sha256.Sum256(origBin)
	tamperedBin := []byte{0xCA, 0xFE, 0xBA, 0xBE, 0x00, 0x00, 0x00, 0x35}

	cases := []struct {
		name     string
		artifact Artifact
		substr   string
	}{
		{
			name: "utf8 artifact content tampered",
			artifact: Artifact{
				Filename:    "NoOne.jsp",
				ContentType: "text/plain; charset=utf-8",
				Encoding:    "utf8",
				Content:     origUTF8 + "<!-- tampered -->",
				SHA256:      hex.EncodeToString(origUTF8Sum[:]),
			},
			substr: "sha256 mismatch",
		},
		{
			name: "base64 artifact bytes tampered",
			artifact: Artifact{
				Filename:    "NoOne.class",
				ContentType: "application/java-vm",
				Encoding:    "base64",
				Content:     base64.StdEncoding.EncodeToString(tamperedBin),
				SHA256:      hex.EncodeToString(origBinSum[:]),
			},
			substr: "sha256 mismatch",
		},
		{
			name: "base64 artifact corrupted encoding",
			artifact: Artifact{
				Filename:    "NoOne.class",
				ContentType: "application/java-vm",
				Encoding:    "base64",
				Content:     "!!!not-valid-base64!!!",
				SHA256:      hex.EncodeToString(origBinSum[:]),
			},
			substr: "invalid base64",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := Response{
				SchemaVersion:   SchemaVersion,
				Protocol:        ProtocolName,
				ConnectorSHA256: connSHA,
				Artifacts:       []Artifact{tc.artifact},
			}
			rawResp, err := json.Marshal(resp)
			if err != nil {
				t.Fatal(err)
			}
			setupMockJavagenDir(t, "cat >/dev/null\nprintf '%s\\n' '"+string(rawResp)+"'")

			_, err = NewRunner().Generate(context.Background(), testPSK, opts)
			if !errors.Is(err, ErrIntegrity) || !strings.Contains(err.Error(), tc.substr) {
				t.Fatalf("expected ErrIntegrity containing %q, got %v", tc.substr, err)
			}
		})
	}
}

func TestGenerateConcurrencySemaphore(t *testing.T) {
	connSHA, err := expectedConnectorSHA256()
	if err != nil {
		t.Fatal(err)
	}
	content := "ok"
	sum := sha256.Sum256([]byte(content))
	resp := Response{
		SchemaVersion:   SchemaVersion,
		Protocol:        ProtocolName,
		ConnectorSHA256: connSHA,
		Artifacts: []Artifact{{
			Filename:    "NoOne.jsp",
			ContentType: "text/plain",
			Encoding:    "utf8",
			Content:     content,
			SHA256:      hex.EncodeToString(sum[:]),
		}},
	}
	rawResp, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}

	syncDir := t.TempDir()
	startedFile := filepath.Join(syncDir, "started.log")
	releaseFile := filepath.Join(syncDir, "release")

	setupMockJavagenDir(t,
		"cat >/dev/null\n"+
			"printf '%s\\n' \"$$\" >> '"+startedFile+"'\n"+
			"while [ ! -f '"+releaseFile+"' ]; do sleep 0.02; done\n"+
			"printf '%s\\n' '"+string(rawResp)+"'",
	)

	r := NewRunner()
	r.timeout = 5 * time.Second
	opts := JavaOptions{
		Container:    "tomcat",
		Component:    "filter",
		TargetJDK:    8,
		Packer:       "jsp",
		TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "v"},
	}

	countStarted := func() int {
		b, readErr := os.ReadFile(startedFile)
		if readErr != nil {
			return 0
		}
		trimmed := strings.TrimSpace(string(b))
		if trimmed == "" {
			return 0
		}
		return len(strings.Split(trimmed, "\n"))
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 3)

	// Start 2 blocking requests to saturate maxConcurrency = 2.
	for range maxConcurrency {
		wg.Go(func() {
			_, genErr := r.Generate(context.Background(), testPSK, opts)
			errCh <- genErr
		})
	}

	deadline := time.Now().Add(3 * time.Second)
	for countStarted() < maxConcurrency {
		if time.Now().After(deadline) {
			_ = os.WriteFile(releaseFile, []byte("go"), 0o644)
			wg.Wait()
			t.Fatalf("expected %d concurrent subprocesses to start, got %d", maxConcurrency, countStarted())
		}
		time.Sleep(15 * time.Millisecond)
	}

	// A 3rd request with a short context deadline must wait on the semaphore and fail without spawning a 3rd process.
	shortCtx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	_, thirdTimedOutErr := r.Generate(shortCtx, testPSK, opts)
	if !errors.Is(thirdTimedOutErr, context.DeadlineExceeded) {
		_ = os.WriteFile(releaseFile, []byte("go"), 0o644)
		wg.Wait()
		t.Fatalf("expected 3rd request to block on semaphore until context deadline, got %v", thirdTimedOutErr)
	}
	if got := countStarted(); got != maxConcurrency {
		_ = os.WriteFile(releaseFile, []byte("go"), 0o644)
		wg.Wait()
		t.Fatalf("expected at most %d started subprocesses while semaphore is full, got %d", maxConcurrency, got)
	}

	// Queue a 3rd blocking request that waits until the first two are released, then proceeds.
	thirdDone := make(chan struct{})
	wg.Go(func() {
		defer close(thirdDone)
		_, genErr := r.Generate(context.Background(), testPSK, opts)
		errCh <- genErr
	})

	time.Sleep(100 * time.Millisecond)
	select {
	case <-thirdDone:
		_ = os.WriteFile(releaseFile, []byte("go"), 0o644)
		wg.Wait()
		t.Fatal("3rd request completed before first 2 released semaphore")
	default:
	}
	if got := countStarted(); got != maxConcurrency {
		_ = os.WriteFile(releaseFile, []byte("go"), 0o644)
		wg.Wait()
		t.Fatalf("expected 3rd request to remain queued before release, started=%d", got)
	}

	// Release the first 2 subprocesses so the 3rd acquires a slot and succeeds.
	if err := os.WriteFile(releaseFile, []byte("go"), 0o644); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	close(errCh)

	for genErr := range errCh {
		if genErr != nil {
			t.Fatalf("queued request failed: %v", genErr)
		}
	}
	if got := countStarted(); got != 3 {
		t.Fatalf("expected all 3 requests to execute after release, got %d", got)
	}
}

func TestGenerateRejectsStdoutOverflow(t *testing.T) {
	// Emit 17 MiB (> maxStdoutBytes = 16 MiB) on stdout.
	setupMockJavagenDir(t, "cat >/dev/null\ndd if=/dev/zero bs=1048576 count=17 2>/dev/null")

	_, err := NewRunner().Generate(context.Background(), testPSK, JavaOptions{
		Container:    "tomcat",
		Component:    "filter",
		TargetJDK:    8,
		Packer:       "jsp",
		TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "v"},
	})
	wantSubstr := fmt.Sprintf("stdout exceeded %d bytes", maxStdoutBytes)
	if err == nil || !strings.Contains(err.Error(), wantSubstr) {
		t.Fatalf("expected stdout overflow error containing %q, got %v", wantSubstr, err)
	}

	// Exact boundary check on limitedBuffer: maxStdoutBytes fits; +1 byte triggers overflow.
	var lb limitedBuffer
	lb.limit = maxStdoutBytes
	chunk := make([]byte, 1024*1024)
	for range 16 {
		if _, werr := lb.Write(chunk); werr != nil {
			t.Fatal(werr)
		}
	}
	if lb.overflow || len(lb.Bytes()) != maxStdoutBytes {
		t.Fatalf("expected exact %d bytes without overflow, overflow=%v len=%d", maxStdoutBytes, lb.overflow, len(lb.Bytes()))
	}
	if _, werr := lb.Write([]byte{'x'}); werr != nil {
		t.Fatal(werr)
	}
	if !lb.overflow || len(lb.Bytes()) != maxStdoutBytes {
		t.Fatalf("expected overflow on %d+1 bytes while capping buffer at %d, overflow=%v len=%d", maxStdoutBytes, maxStdoutBytes, lb.overflow, len(lb.Bytes()))
	}
}

func TestGeneratePreservesStderrVerbatim(t *testing.T) {
	setupMockJavagenDir(t, "cat >/dev/null\necho 'failed with psk "+testPSK+"' >&2\nexit 1")

	_, err := NewRunner().Generate(context.Background(), testPSK, JavaOptions{
		Container:    "tomcat",
		Component:    "filter",
		TargetJDK:    8,
		Packer:       "jsp",
		TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "v"},
	})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), testPSK) {
		t.Fatalf("expected verbatim stderr containing psk_hex, got: %s", err.Error())
	}
}

func TestGenerateTimeoutKillsProcess(t *testing.T) {
	setupMockJavagenDir(t, "cat >/dev/null\nsleep 10")
	r := NewRunner()
	r.timeout = 150 * time.Millisecond

	start := time.Now()
	_, err := r.Generate(context.Background(), testPSK, JavaOptions{
		Container:    "tomcat",
		Component:    "filter",
		TargetJDK:    8,
		Packer:       "jsp",
		TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "v"},
	})
	elapsed := time.Since(start)
	if err == nil || !errors.Is(err, ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected ErrTimeout wrapping DeadlineExceeded, got %v", err)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("timeout took too long to kill process group: %s", elapsed)
	}
}

func TestGeneratePassesJVMFlagsAndStripsPluginsEnv(t *testing.T) {
	connSHA, err := expectedConnectorSHA256()
	if err != nil {
		t.Fatal(err)
	}
	content := "ok"
	sum := sha256.Sum256([]byte(content))
	resp := Response{
		SchemaVersion:   SchemaVersion,
		Protocol:        ProtocolName,
		ConnectorSHA256: connSHA,
		Artifacts: []Artifact{{
			Filename:    "NoOne.jsp",
			ContentType: "text/plain",
			Encoding:    "utf8",
			Content:     content,
			SHA256:      hex.EncodeToString(sum[:]),
		}},
	}
	rawResp, _ := json.Marshal(resp)

	argsFile := filepath.Join(t.TempDir(), "args.txt")
	envFile := filepath.Join(t.TempDir(), "env.txt")
	t.Setenv("MEMSHELL_PLUGINS_DIR", "/tmp/evil-plugins")

	setupMockJavagenDir(t,
		"cat >/dev/null\n"+
			"printf '%s\\n' \"$@\" > '"+argsFile+"'\n"+
			"printf '%s' \"${MEMSHELL_PLUGINS_DIR:-UNSET}\" > '"+envFile+"'\n"+
			"printf '%s\\n' '"+string(rawResp)+"'",
	)

	_, err = NewRunner().Generate(context.Background(), testPSK, JavaOptions{
		Container:    "tomcat",
		Component:    "filter",
		TargetJDK:    8,
		Packer:       "jsp",
		TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "v"},
	})
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	gotArgsBytes, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	gotArgs := string(gotArgsBytes)
	for _, want := range []string{
		"-XX:TieredStopAtLevel=1",
		"-XX:+UseSerialGC",
		"-Djava.awt.headless=true",
		"-Dmemshell.plugins.dir=" + disabledPluginsDir,
		"-jar",
	} {
		if !strings.Contains(gotArgs, want) {
			t.Errorf("JVM args missing %q:\n%s", want, gotArgs)
		}
	}

	gotEnvBytes, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotEnvBytes) != "UNSET" {
		t.Fatalf("expected MEMSHELL_PLUGINS_DIR to be stripped, got %q", string(gotEnvBytes))
	}
}

func TestGenerateWaitDelayUnblocksOnOrphanedPipeGrandchild(t *testing.T) {
	// Spawn a background grandchild inheriting stdout/stderr and immediately exit the parent.
	// Without cmd.WaitDelay, cmd.Wait() would block for the full 10s sleep.
	setupMockJavagenDir(t, "cat >/dev/null\n(sleep 10) &\nexit 0")
	r := NewRunner()
	r.timeout = 5 * time.Second
	r.waitDelay = 150 * time.Millisecond

	start := time.Now()
	_, err := r.Generate(context.Background(), testPSK, JavaOptions{
		Container:    "tomcat",
		Component:    "filter",
		TargetJDK:    8,
		Packer:       "jsp",
		TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "v"},
	})
	elapsed := time.Since(start)
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("expected ErrTimeout from WaitDelay, got %v", err)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("WaitDelay did not bound orphaned pipe wait: %s", elapsed)
	}
}

func TestRuntimeIntegrityVerification(t *testing.T) {
	opts := JavaOptions{
		Container:    "tomcat",
		Component:    "filter",
		TargetJDK:    8,
		Packer:       "jsp",
		TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "v"},
	}

	cases := []struct {
		name   string
		mutate func(t *testing.T, dir string)
		substr string
	}{
		{
			name: "missing manifest.json",
			mutate: func(t *testing.T, dir string) {
				if err := os.Remove(filepath.Join(dir, manifestName)); err != nil {
					t.Fatal(err)
				}
			},
			substr: manifestName,
		},
		{
			name: "tampered javagen-cli.jar",
			mutate: func(t *testing.T, dir string) {
				if err := os.WriteFile(filepath.Join(dir, cliJarName), []byte("tampered"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			substr: "javagen-cli.jar sha256 mismatch",
		},
		{
			name: "tampered lib jar",
			mutate: func(t *testing.T, dir string) {
				if err := os.WriteFile(filepath.Join(dir, "lib", "dep.jar"), []byte("evil-bytes"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			substr: "lib/dep.jar sha256 mismatch",
		},
		{
			name: "undeclared extra jar in lib",
			mutate: func(t *testing.T, dir string) {
				if err := os.WriteFile(filepath.Join(dir, "lib", "rogue.jar"), []byte("rogue"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			substr: "undeclared jar in lib/: rogue.jar",
		},
		{
			name: "missing declared jar in lib",
			mutate: func(t *testing.T, dir string) {
				if err := os.Remove(filepath.Join(dir, "lib", "dep.jar")); err != nil {
					t.Fatal(err)
				}
			},
			substr: "hash lib/dep.jar",
		},
		{
			name: "manifest connector_sha256 mismatch",
			mutate: func(t *testing.T, dir string) {
				raw, err := os.ReadFile(filepath.Join(dir, manifestName))
				if err != nil {
					t.Fatal(err)
				}
				var mf Manifest
				if err := json.Unmarshal(raw, &mf); err != nil {
					t.Fatal(err)
				}
				mf.ConnectorSHA256 = strings.Repeat("a", 64)
				updated, _ := json.Marshal(mf)
				if err := os.WriteFile(filepath.Join(dir, manifestName), updated, 0o644); err != nil {
					t.Fatal(err)
				}
			},
			substr: "manifest connector_sha256 mismatch",
		},
		{
			name: "corrupted manifest.json syntax",
			mutate: func(t *testing.T, dir string) {
				if err := os.WriteFile(filepath.Join(dir, manifestName), []byte("{invalid-json"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			substr: "parse " + manifestName,
		},
		{
			name: "manifest schema_version mismatch",
			mutate: func(t *testing.T, dir string) {
				raw, err := os.ReadFile(filepath.Join(dir, manifestName))
				if err != nil {
					t.Fatal(err)
				}
				var mf Manifest
				if err := json.Unmarshal(raw, &mf); err != nil {
					t.Fatal(err)
				}
				mf.SchemaVersion = "noone.javagen.v999"
				updated, _ := json.Marshal(mf)
				if err := os.WriteFile(filepath.Join(dir, manifestName), updated, 0o644); err != nil {
					t.Fatal(err)
				}
			},
			substr: "manifest schema_version mismatch",
		},
		{
			name: "manifest cli_jar_sha256 invalid format",
			mutate: func(t *testing.T, dir string) {
				raw, err := os.ReadFile(filepath.Join(dir, manifestName))
				if err != nil {
					t.Fatal(err)
				}
				var mf Manifest
				if err := json.Unmarshal(raw, &mf); err != nil {
					t.Fatal(err)
				}
				mf.JarSHA256 = "not-a-sha256"
				updated, _ := json.Marshal(mf)
				if err := os.WriteFile(filepath.Join(dir, manifestName), updated, 0o644); err != nil {
					t.Fatal(err)
				}
			},
			substr: "manifest cli_jar_sha256 is missing or invalid",
		},
		{
			name: "manifest dependency_lock path traversal entry",
			mutate: func(t *testing.T, dir string) {
				raw, err := os.ReadFile(filepath.Join(dir, manifestName))
				if err != nil {
					t.Fatal(err)
				}
				var mf Manifest
				if err := json.Unmarshal(raw, &mf); err != nil {
					t.Fatal(err)
				}
				mf.LibsSHA256["../evil.jar"] = strings.Repeat("b", 64)
				updated, _ := json.Marshal(mf)
				if err := os.WriteFile(filepath.Join(dir, manifestName), updated, 0o644); err != nil {
					t.Fatal(err)
				}
			},
			substr: "invalid lib jar entry in manifest",
		},
		{
			name: "manifest dependency_lock invalid hash format",
			mutate: func(t *testing.T, dir string) {
				raw, err := os.ReadFile(filepath.Join(dir, manifestName))
				if err != nil {
					t.Fatal(err)
				}
				var mf Manifest
				if err := json.Unmarshal(raw, &mf); err != nil {
					t.Fatal(err)
				}
				mf.LibsSHA256["dep.jar"] = "xyz123"
				updated, _ := json.Marshal(mf)
				if err := os.WriteFile(filepath.Join(dir, manifestName), updated, 0o644); err != nil {
					t.Fatal(err)
				}
			},
			substr: "invalid sha256 for lib/dep.jar in manifest",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := setupMockJavagenDir(t, "cat >/dev/null\nexit 0")
			tc.mutate(t, dir)

			r := NewRunner()
			st := r.Status()
			if st.Available {
				t.Fatalf("expected Status().Available == false, got %+v", st)
			}
			if !strings.Contains(st.Reason, tc.substr) {
				t.Fatalf("expected Status().Reason to contain %q, got %q", tc.substr, st.Reason)
			}

			_, err := r.Generate(context.Background(), testPSK, opts)
			if !errors.Is(err, ErrIntegrity) {
				t.Fatalf("expected ErrIntegrity, got %v", err)
			}
			if !strings.Contains(err.Error(), tc.substr) {
				t.Fatalf("expected error to contain %q, got %q", tc.substr, err.Error())
			}
		})
	}
}

func TestValidateOptions(t *testing.T) {
	cases := []struct {
		name    string
		opts    JavaOptions
		wantErr bool
	}{
		{
			name: "valid tomcat filter",
			opts: JavaOptions{
				Container:    "tomcat",
				Component:    "filter",
				TargetJDK:    8,
				Packer:       "jsp",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
		},
		{
			name: "valid tomcat jakarta filter snake_case",
			opts: JavaOptions{
				Container:    "tomcat",
				Component:    "jakarta_filter",
				TargetJDK:    17,
				Packer:       "jsp",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
		},
		{
			name: "valid tomcat JakartaFilter upstream name",
			opts: JavaOptions{
				Container:    "tomcat",
				Component:    "JakartaFilter",
				TargetJDK:    17,
				Packer:       "jsp",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
		},
		{
			name: "valve on jetty invalid",
			opts: JavaOptions{
				Container:    "jetty",
				Component:    "valve",
				TargetJDK:    8,
				Packer:       "jsp",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
			wantErr: true,
		},
		{
			name: "jakarta valve on jetty invalid",
			opts: JavaOptions{
				Container:    "jetty",
				Component:    "jakarta_valve",
				TargetJDK:    17,
				Packer:       "jsp",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
			wantErr: true,
		},
		{
			name: "none traffic match on filter invalid",
			opts: JavaOptions{
				Container:    "tomcat",
				Component:    "filter",
				TargetJDK:    8,
				Packer:       "jsp",
				TrafficMatch: &TrafficMatch{Mode: "none"},
			},
			wantErr: true,
		},
		{
			name: "none traffic match on jakarta_filter invalid",
			opts: JavaOptions{
				Container:    "tomcat",
				Component:    "jakarta_filter",
				TargetJDK:    17,
				Packer:       "jsp",
				TrafficMatch: &TrafficMatch{Mode: "none"},
			},
			wantErr: true,
		},
		{
			name: "standalone servlet requires url_pattern",
			opts: JavaOptions{
				Container:    "tomcat",
				Component:    "servlet",
				TargetJDK:    8,
				Packer:       "jsp",
				TrafficMatch: &TrafficMatch{Mode: "none"},
			},
			wantErr: true,
		},
		{
			name: "standalone jakarta_servlet requires url_pattern",
			opts: JavaOptions{
				Container:    "tomcat",
				Component:    "jakarta_servlet",
				TargetJDK:    17,
				Packer:       "jsp",
				TrafficMatch: &TrafficMatch{Mode: "none"},
			},
			wantErr: true,
		},
		{
			name: "valid spring controller",
			opts: JavaOptions{
				Container:    "spring_mvc",
				Component:    "spring_controller",
				TargetJDK:    8,
				Packer:       "base64",
				URLPattern:   "/api/noone",
				TrafficMatch: &TrafficMatch{Mode: "none"},
			},
		},
		{
			name: "valid spring jakarta controller",
			opts: JavaOptions{
				Container:    "spring_mvc",
				Component:    "JakartaControllerHandler",
				TargetJDK:    17,
				Packer:       "base64",
				URLPattern:   "/api/noone",
				TrafficMatch: &TrafficMatch{Mode: "none"},
			},
		},
		{
			name: "valid spring jakarta interceptor",
			opts: JavaOptions{
				Container:    "spring_mvc",
				Component:    "JakartaInterceptor",
				TargetJDK:    17,
				Packer:       "base64",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
		},
		{
			name: "valid spring webflux filter",
			opts: JavaOptions{
				Container:    "spring_webflux",
				Component:    "spring_webflux_filter",
				TargetJDK:    8,
				Packer:       "class",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
		},
		{
			name: "valid spring webflux netty handler",
			opts: JavaOptions{
				Container:    "spring_webflux",
				Component:    "spring_webflux_netty_handler",
				TargetJDK:    17,
				Packer:       "base64",
				TrafficMatch: &TrafficMatch{Mode: "req_param", Name: "gate", Value: "1"},
			},
		},
		{
			name: "valid spring webflux handler method",
			opts: JavaOptions{
				Container:    "spring_webflux",
				Component:    "spring_webflux_handler_method",
				TargetJDK:    8,
				Packer:       "class",
				URLPattern:   "/noone",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
		},
		{
			name: "valid spring webflux handler function",
			opts: JavaOptions{
				Container:    "spring_webflux",
				Component:    "spring_webflux_handler_function",
				TargetJDK:    17,
				Packer:       "base64",
				URLPattern:   "/noone",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
		},
		{
			name: "tomcat upgrade valid",
			opts: JavaOptions{
				Container:    "tomcat",
				Component:    "upgrade",
				TargetJDK:    8,
				Packer:       "class",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
		},
		{
			name: "valid tomcat raw websocket",
			opts: JavaOptions{
				Container:    "tomcat",
				Component:    "raw_websocket",
				TargetJDK:    8,
				Packer:       "base64",
				URLPattern:   "/ws",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
		},
		{
			name: "valid tomcat jakarta raw websocket",
			opts: JavaOptions{
				Container:    "tomcat",
				Component:    "JakartaRawWebSocket",
				TargetJDK:    17,
				Packer:       "base64",
				URLPattern:   "/ws",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
		},
		{
			name: "valid jetty customizer",
			opts: JavaOptions{
				Container:    "jetty",
				Component:    "customizer",
				TargetJDK:    8,
				Packer:       "jsp",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
		},
		{
			name: "valid jetty agent handler",
			opts: JavaOptions{
				Container:    "jetty",
				Component:    "jetty_agent_handler",
				TargetJDK:    17,
				Packer:       "jsp",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
		},
		{
			name: "valid undertow agent servlet handler",
			opts: JavaOptions{
				Container:    "undertow",
				Component:    "undertow_agent_servlet_handler",
				TargetJDK:    17,
				Packer:       "jsp",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
		},
		{
			name: "valid spring mvc agent framework servlet",
			opts: JavaOptions{
				Container:    "spring_mvc",
				Component:    "spring_agent_framework_servlet",
				TargetJDK:    17,
				Packer:       "base64",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
		},
		{
			name: "struts2 action rejected",
			opts: JavaOptions{
				Container:    "struts2",
				Component:    "struts2_action",
				TargetJDK:    8,
				Packer:       "jsp",
				URLPattern:   "/noone",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
			wantErr: true,
		},
		{
			name: "struts2 filter invalid",
			opts: JavaOptions{
				Container:    "struts2",
				Component:    "filter",
				TargetJDK:    8,
				Packer:       "jsp",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
			wantErr: true,
		},
		{
			name: "valid custom class_name FQCN",
			opts: JavaOptions{
				Container:    "tomcat",
				Component:    "jakarta_filter",
				TargetJDK:    17,
				Packer:       "jsp",
				ClassName:    "com.noone.gen.Custom_Gate$1",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
		},
		{
			name: "invalid class_name with space",
			opts: JavaOptions{
				Container:    "tomcat",
				Component:    "jakarta_filter",
				TargetJDK:    17,
				Packer:       "jsp",
				ClassName:    "com.noone.Bad Class",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
			wantErr: true,
		},
		{
			name: "invalid class_name with semicolon",
			opts: JavaOptions{
				Container:    "tomcat",
				Component:    "jakarta_filter",
				TargetJDK:    17,
				Packer:       "jsp",
				ClassName:    "com.noone.Bad;Runtime",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
			wantErr: true,
		},
		{
			name: "invalid class_name with path traversal",
			opts: JavaOptions{
				Container:    "tomcat",
				Component:    "jakarta_filter",
				TargetJDK:    17,
				Packer:       "jsp",
				ClassName:    "../Escape",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
			wantErr: true,
		},
		{
			name: "invalid class_name starting with digit",
			opts: JavaOptions{
				Container:    "tomcat",
				Component:    "jakarta_filter",
				TargetJDK:    17,
				Packer:       "jsp",
				ClassName:    "123Invalid",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
			wantErr: true,
		},
		{
			name: "invalid class_name with empty segment",
			opts: JavaOptions{
				Container:    "tomcat",
				Component:    "jakarta_filter",
				TargetJDK:    17,
				Packer:       "jsp",
				ClassName:    "com..NoOne",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
			wantErr: true,
		},
		{
			name: "invalid class_name with trailing dot",
			opts: JavaOptions{
				Container:    "tomcat",
				Component:    "jakarta_filter",
				TargetJDK:    17,
				Packer:       "jsp",
				ClassName:    "com.noone.",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
			wantErr: true,
		},
		{
			name: "empty traffic_match.mode on filter invalid",
			opts: JavaOptions{
				Container:    "tomcat",
				Component:    "jakarta_filter",
				TargetJDK:    17,
				Packer:       "jsp",
				TrafficMatch: &TrafficMatch{Mode: ""},
			},
			wantErr: true,
		},
		{
			name: "whitespace traffic_match.mode on filter invalid",
			opts: JavaOptions{
				Container:    "tomcat",
				Component:    "jakarta_filter",
				TargetJDK:    17,
				Packer:       "jsp",
				TrafficMatch: &TrafficMatch{Mode: "   ", Name: "X-Gate", Value: "1"},
			},
			wantErr: true,
		},
		{
			name: "empty traffic_match.mode on standalone servlet invalid",
			opts: JavaOptions{
				Container:    "tomcat",
				Component:    "jakarta_servlet",
				TargetJDK:    17,
				Packer:       "jsp",
				URLPattern:   "/noone",
				TrafficMatch: &TrafficMatch{Mode: ""},
			},
			wantErr: true,
		},
		{
			name: "nil traffic_match on standalone servlet valid",
			opts: JavaOptions{
				Container:  "tomcat",
				Component:  "jakarta_servlet",
				TargetJDK:  17,
				Packer:     "jsp",
				URLPattern: "/noone",
			},
		},
		{
			name: "nil traffic_match on filter invalid",
			opts: JavaOptions{
				Container: "tomcat",
				Component: "jakarta_filter",
				TargetJDK: 17,
				Packer:    "jsp",
			},
			wantErr: true,
		},
		{
			name: "target_jdk 0 default valid",
			opts: JavaOptions{
				Container:    "tomcat",
				Component:    "jakarta_filter",
				TargetJDK:    0,
				Packer:       "jsp",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
		},
		{
			name: "target_jdk negative invalid",
			opts: JavaOptions{
				Container:    "tomcat",
				Component:    "jakarta_filter",
				TargetJDK:    -1,
				Packer:       "jsp",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
			wantErr: true,
		},
		{
			name: "target_jdk 5 below lower bound invalid",
			opts: JavaOptions{
				Container:    "tomcat",
				Component:    "jakarta_filter",
				TargetJDK:    5,
				Packer:       "jsp",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
			wantErr: true,
		},
		{
			name: "target_jdk 6 valid",
			opts: JavaOptions{
				Container:    "tomcat",
				Component:    "filter",
				TargetJDK:    6,
				Packer:       "jsp",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
		},
		{
			name: "dubbo target_jdk 6 invalid",
			opts: JavaOptions{
				Container:    "dubbo",
				Component:    "dubbo_filter",
				TargetJDK:    6,
				Packer:       "class",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
			wantErr: true,
		},
		{
			name: "grpc target_jdk 6 invalid",
			opts: JavaOptions{
				Container:    "grpc",
				Component:    "grpc_interceptor",
				TargetJDK:    6,
				Packer:       "class",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
			wantErr: true,
		},
		{
			name: "spring cloud gateway target_jdk 6 invalid",
			opts: JavaOptions{
				Container:    "spring_cloud_gateway",
				Component:    "scg_global_filter",
				TargetJDK:    6,
				Packer:       "class",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
			wantErr: true,
		},
		{
			name: "spring webflux scg target_jdk 6 invalid",
			opts: JavaOptions{
				Container:    "spring_webflux",
				Component:    "scg_global_filter",
				TargetJDK:    6,
				Packer:       "class",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
			wantErr: true,
		},
		{
			name: "xxljob target_jdk 6 invalid",
			opts: JavaOptions{
				Container:    "xxljob",
				Component:    "xxljob_job_handler",
				TargetJDK:    6,
				Packer:       "class",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
			wantErr: true,
		},
		{
			name: "quartz target_jdk 6 invalid",
			opts: JavaOptions{
				Container:    "quartz",
				Component:    "quartz_job",
				TargetJDK:    6,
				Packer:       "class",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
			wantErr: true,
		},
		{
			name: "dubbo target_jdk 0 default valid",
			opts: JavaOptions{
				Container:    "dubbo",
				Component:    "dubbo_filter",
				TargetJDK:    0,
				Packer:       "class",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
		},
		{
			name: "target_jdk 21 valid",
			opts: JavaOptions{
				Container:    "tomcat",
				Component:    "jakarta_filter",
				TargetJDK:    21,
				Packer:       "jsp",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
		},
		{
			name: "target_jdk 25 valid",
			opts: JavaOptions{
				Container:    "tomcat",
				Component:    "jakarta_filter",
				TargetJDK:    25,
				Packer:       "jsp",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
		},
		{
			name: "target_jdk 26 above upper bound invalid",
			opts: JavaOptions{
				Container:    "tomcat",
				Component:    "jakarta_filter",
				TargetJDK:    26,
				Packer:       "jsp",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "1"},
			},
			wantErr: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateOptions(tc.opts)
			if (err != nil) != tc.wantErr {
				t.Fatalf("ValidateOptions() err=%v, wantErr=%v", err, tc.wantErr)
			}
			if tc.wantErr && !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("ValidateOptions() error should wrap ErrInvalidInput, got %v", err)
			}
		})
	}
}

func TestDiscoverRuntimeMyGoDevMode(t *testing.T) {
	javaExe := "java"
	if runtime.GOOS == "windows" {
		javaExe = "java.exe"
	}

	t.Run("discovers build/javagen via MYGO_DEV and cwd", func(t *testing.T) {
		t.Setenv("NOONE_JAVAGEN_DIR", "")
		t.Setenv("MYGO_DEV", "1")
		t.Setenv("MYGO_DEV_URL", "http://127.0.0.1:5173")

		root := t.TempDir()
		javagenDir := filepath.Join(root, "build", "javagen")
		jreBin := filepath.Join(javagenDir, "jre", "bin")
		if err := os.MkdirAll(jreBin, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(javagenDir, cliJarName), []byte("stub"), 0o644); err != nil {
			t.Fatal(err)
		}
		wantJava := filepath.Join(jreBin, javaExe)
		if err := os.WriteFile(wantJava, []byte("stub"), 0o755); err != nil {
			t.Fatal(err)
		}

		exePath := filepath.Join(t.TempDir(), "NoOne Dev")
		dir, javaBin, jarPath, err := discoverRuntimeWith(exePath, root)
		if err != nil {
			t.Fatalf("discoverRuntimeWith failed: %v", err)
		}
		if dir != javagenDir || javaBin != wantJava || jarPath != filepath.Join(javagenDir, cliJarName) {
			t.Fatalf("unexpected discovery: dir=%q java=%q jar=%q", dir, javaBin, jarPath)
		}
	})

	t.Run("discovers build/javagen from .mygo/dev executable path even with different cwd", func(t *testing.T) {
		t.Setenv("NOONE_JAVAGEN_DIR", "")
		t.Setenv("MYGO_DEV", "")
		t.Setenv("MYGO_DEV_URL", "")

		root := t.TempDir()
		javagenDir := filepath.Join(root, "build", "javagen")
		jreBin := filepath.Join(javagenDir, "jre", "bin")
		if err := os.MkdirAll(jreBin, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(javagenDir, cliJarName), []byte("stub"), 0o644); err != nil {
			t.Fatal(err)
		}
		wantJava := filepath.Join(jreBin, javaExe)
		if err := os.WriteFile(wantJava, []byte("stub"), 0o755); err != nil {
			t.Fatal(err)
		}

		exePath := filepath.Join(root, ".mygo", "dev", "darwin-arm64", "NoOne Dev.app", "Contents", "MacOS", "NoOne Dev")
		dir, javaBin, _, err := discoverRuntimeWith(exePath, t.TempDir())
		if err != nil {
			t.Fatalf("discoverRuntimeWith failed: %v", err)
		}
		if dir != javagenDir || javaBin != wantJava {
			t.Fatalf("unexpected discovery: dir=%q java=%q", dir, javaBin)
		}
	})

	t.Run("falls back to build/jre host platform JRE when build/javagen/jre is absent in dev mode", func(t *testing.T) {
		t.Setenv("NOONE_JAVAGEN_DIR", "")
		t.Setenv("MYGO_DEV", "1")
		t.Setenv("MYGO_DEV_URL", "")
		t.Setenv("JAVA_HOME", "")
		t.Setenv("PATH", "")

		root := t.TempDir()
		javagenDir := filepath.Join(root, "build", "javagen")
		if err := os.MkdirAll(javagenDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(javagenDir, cliJarName), []byte("stub"), 0o644); err != nil {
			t.Fatal(err)
		}
		hostJREJava := filepath.Join(root, "build", "jre", runtime.GOOS+"-"+runtime.GOARCH, "jre", "bin", javaExe)
		if err := os.MkdirAll(filepath.Dir(hostJREJava), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(hostJREJava, []byte("stub"), 0o755); err != nil {
			t.Fatal(err)
		}

		dir, javaBin, _, err := discoverRuntimeWith(filepath.Join(t.TempDir(), "NoOne Dev"), root)
		if err != nil {
			t.Fatalf("discoverRuntimeWith failed: %v", err)
		}
		if dir != javagenDir || javaBin != hostJREJava {
			t.Fatalf("unexpected discovery: dir=%q java=%q", dir, javaBin)
		}
	})

	t.Run("falls back to javagen-cli dist and JAVA_HOME when bundled JRE is absent in dev mode", func(t *testing.T) {
		t.Setenv("NOONE_JAVAGEN_DIR", "")
		t.Setenv("MYGO_DEV", "1")
		t.Setenv("MYGO_DEV_URL", "")

		root := t.TempDir()
		distDir := filepath.Join(root, "runtimes", "javagen-cli", "build", "javagen-dist")
		if err := os.MkdirAll(distDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(distDir, cliJarName), []byte("stub"), 0o644); err != nil {
			t.Fatal(err)
		}

		fakeJDK := t.TempDir()
		fakeJavaBin := filepath.Join(fakeJDK, "bin", javaExe)
		if err := os.MkdirAll(filepath.Dir(fakeJavaBin), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(fakeJavaBin, []byte("stub"), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("JAVA_HOME", fakeJDK)

		dir, javaBin, _, err := discoverRuntimeWith(filepath.Join(t.TempDir(), "NoOne Dev"), root)
		if err != nil {
			t.Fatalf("discoverRuntimeWith failed: %v", err)
		}
		if dir != distDir || javaBin != fakeJavaBin {
			t.Fatalf("unexpected discovery: dir=%q java=%q", dir, javaBin)
		}
	})

	t.Run("does not scan cwd build/javagen outside dev mode", func(t *testing.T) {
		t.Setenv("NOONE_JAVAGEN_DIR", "")
		t.Setenv("MYGO_DEV", "")
		t.Setenv("MYGO_DEV_URL", "")

		root := t.TempDir()
		javagenDir := filepath.Join(root, "build", "javagen")
		jreBin := filepath.Join(javagenDir, "jre", "bin")
		if err := os.MkdirAll(jreBin, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(javagenDir, cliJarName), []byte("stub"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(jreBin, javaExe), []byte("stub"), 0o755); err != nil {
			t.Fatal(err)
		}

		_, _, _, err := discoverRuntimeWith(filepath.Join(t.TempDir(), "noone-desktop"), root)
		if !errors.Is(err, ErrUnavailable) {
			t.Fatalf("expected ErrUnavailable outside dev mode, got %v", err)
		}
	})

	t.Run("explicit NOONE_JAVAGEN_DIR overrides dev fallback", func(t *testing.T) {
		t.Setenv("NOONE_JAVAGEN_DIR", filepath.Join(t.TempDir(), "missing"))
		t.Setenv("MYGO_DEV", "1")
		t.Setenv("MYGO_DEV_URL", "http://127.0.0.1:5173")

		root := t.TempDir()
		javagenDir := filepath.Join(root, "build", "javagen")
		jreBin := filepath.Join(javagenDir, "jre", "bin")
		if err := os.MkdirAll(jreBin, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(javagenDir, cliJarName), []byte("stub"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(jreBin, javaExe), []byte("stub"), 0o755); err != nil {
			t.Fatal(err)
		}

		_, _, _, err := discoverRuntimeWith(filepath.Join(t.TempDir(), "NoOne Dev"), root)
		if !errors.Is(err, ErrUnavailable) {
			t.Fatalf("expected ErrUnavailable when explicit NOONE_JAVAGEN_DIR is missing, got %v", err)
		}
	})
}

func TestValidateOptionsNonStandaloneRequiresGateWithEmptyMatchTrafficProfile(t *testing.T) {
	emptyMatchProfile := traffic.DefaultTrafficProfile()
	err := ValidateOptions(JavaOptions{
		Container:      "tomcat",
		Component:      "jakarta_filter",
		TargetJDK:      17,
		Packer:         "jsp",
		TrafficProfile: &emptyMatchProfile,
	})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for non-standalone component without gate, got %v", err)
	}

	if err := ValidateOptions(JavaOptions{
		Container:      "tomcat",
		Component:      "jakarta_filter",
		TargetJDK:      17,
		Packer:         "jsp",
		TrafficMatch:   &TrafficMatch{Mode: "header", Name: "X-NoOne-Gate", Value: "1"},
		TrafficProfile: &emptyMatchProfile,
	}); err != nil {
		t.Fatalf("expected explicit traffic_match with empty-match profile to succeed, got %v", err)
	}

	gatedProfile := traffic.DefaultTrafficProfile()
	gatedProfile.Request.Match = []traffic.MatchRule{{Location: "header", Name: "X-Api-Channel", Op: "exact", Value: "sync"}}
	gatedProfile.Hash = ""
	gatedProfile, err = gatedProfile.WithHash()
	if err != nil {
		t.Fatalf("WithHash: %v", err)
	}
	if err := ValidateOptions(JavaOptions{
		Container:      "tomcat",
		Component:      "jakarta_filter",
		TargetJDK:      17,
		Packer:         "jsp",
		TrafficProfile: &gatedProfile,
	}); err != nil {
		t.Fatalf("expected non-body profile match rule to satisfy gate, got %v", err)
	}

	if err := ValidateOptions(JavaOptions{
		Container:      "tomcat",
		Component:      "jakarta_servlet",
		TargetJDK:      17,
		Packer:         "jsp",
		URLPattern:     "/noone",
		TrafficProfile: &emptyMatchProfile,
	}); err != nil {
		t.Fatalf("expected standalone servlet without gate to succeed, got %v", err)
	}
}

func TestValidateOptionsRawWebSocketTrafficProfileConstraints(t *testing.T) {
	wsProfile := javagenBuiltinTrafficProfileForTest(t, "nnep-ws-channel-v1")
	if err := ValidateOptions(JavaOptions{
		Container:      "tomcat",
		Component:      "raw_websocket",
		TargetJDK:      8,
		Packer:         "jsp",
		URLPattern:     "/ws",
		TrafficProfile: &wsProfile,
	}); err != nil {
		t.Fatalf("expected nnep-ws-channel-v1 to validate for raw_websocket: %v", err)
	}

	getProfile := javagenBuiltinTrafficProfileForTest(t, "nnep-get-header-v1")
	if err := ValidateOptions(JavaOptions{
		Container:      "tomcat",
		Component:      "raw_websocket",
		TargetJDK:      8,
		Packer:         "jsp",
		URLPattern:     "/ws",
		TrafficProfile: &getProfile,
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for GET profile on raw_websocket, got %v", err)
	}

	formProfile := javagenBuiltinTrafficProfileForTest(t, "nnep-form-submit-v1")
	if err := ValidateOptions(JavaOptions{
		Container:      "tomcat",
		Component:      "jakarta_raw_websocket",
		TargetJDK:      17,
		Packer:         "jsp",
		URLPattern:     "/ws",
		TrafficProfile: &formProfile,
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for form_field profile on jakarta_raw_websocket, got %v", err)
	}
}

func TestNormalizePacker(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{in: "", want: "DefaultBase64"},
		{in: "  ", want: "DefaultBase64"},
		{in: "base64", want: "DefaultBase64"},
		{in: "BASE64", want: "DefaultBase64"},
		{in: "jsp", want: "ClassLoaderJSP"},
		{in: "class", want: "class"},
		{in: "GzipBase64", want: "GzipBase64"},
	}
	for _, tc := range cases {
		if got := normalizePacker(tc.in); got != tc.want {
			t.Errorf("normalizePacker(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestStatusWithCatalogsPropagatesCatalogErrors(t *testing.T) {
	dir := setupMockJavagenDir(t, `#!/bin/sh
echo "broken-json-output"
`)
	t.Setenv("NOONE_JAVAGEN_DIR", dir)

	r := NewRunner()
	st := r.StatusWithCatalogs(context.Background())
	if !st.Available {
		t.Fatalf("expected runtime Available=true despite catalog failure, got %+v", st)
	}
	if st.PackersError == "" || st.ServersError == "" {
		t.Fatalf("expected PackersError and ServersError to be populated, got %+v", st)
	}
	if len(st.Packers) != 0 || len(st.Servers) != 0 {
		t.Fatalf("expected empty catalogs on error, got packers=%d servers=%d", len(st.Packers), len(st.Servers))
	}
}

func TestValidateOptionsSharedJSONContract(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "options_contract.json"))
	if err != nil {
		t.Fatalf("read shared options contract: %v", err)
	}
	var corpus struct {
		Cases []struct {
			Name         string        `json:"name"`
			Container    string        `json:"container"`
			Component    string        `json:"component"`
			TargetJDK    int           `json:"target_jdk"`
			Packer       string        `json:"packer"`
			URLPattern   string        `json:"url_pattern"`
			TrafficMatch *TrafficMatch `json:"traffic_match"`
			Probe        *ProbeOptions `json:"probe"`
			ExpectValid  bool          `json:"expect_valid"`
			WantPacker   string        `json:"want_packer"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &corpus); err != nil {
		t.Fatalf("unmarshal shared options contract: %v", err)
	}
	if len(corpus.Cases) == 0 {
		t.Fatal("shared options contract is empty")
	}
	for _, tc := range corpus.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			err := ValidateOptions(JavaOptions{
				Container:    tc.Container,
				Component:    tc.Component,
				TargetJDK:    tc.TargetJDK,
				Packer:       tc.Packer,
				URLPattern:   tc.URLPattern,
				TrafficMatch: tc.TrafficMatch,
				Probe:        tc.Probe,
			})
			if tc.ExpectValid && err != nil {
				t.Fatalf("ValidateOptions rejected valid contract case: %v", err)
			}
			if !tc.ExpectValid && err == nil {
				t.Fatalf("ValidateOptions accepted invalid contract case")
			}
			if tc.WantPacker != "" {
				if got := normalizePacker(tc.Packer); got != tc.WantPacker {
					t.Fatalf("normalizePacker(%q) = %q, want %q", tc.Packer, got, tc.WantPacker)
				}
			}
		})
	}
}

func TestValidateOptionsSuo5ShellTool(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want string
	}{
		{"", "noone"},
		{"noone", "noone"},
		{"NoOne", "noone"},
		{"suo5", "suo5"},
		{" SUO5 ", "suo5"},
	} {
		got, err := NormalizeShellTool(tc.raw)
		if err != nil || got != tc.want {
			t.Fatalf("NormalizeShellTool(%q) = %q, %v; want %q", tc.raw, got, err, tc.want)
		}
	}
	if _, err := NormalizeShellTool("other"); err == nil {
		t.Fatal("expected unsupported shell tool to be rejected")
	}
	base := JavaOptions{
		Container: "tomcat", Component: "filter", TargetJDK: 8, Packer: "jsp",
		ShellTool: "suo5", Suo5HeaderName: "X-Suo5-Gate", Suo5HeaderValue: "gate-token",
	}
	if err := ValidateOptions(base); err != nil {
		t.Fatalf("valid Suo5 options rejected: %v", err)
	}
	withAutoHeader := base
	withAutoHeader.Suo5HeaderName = ""
	withAutoHeader.Suo5HeaderValue = ""
	if err := ValidateOptions(withAutoHeader); err != nil {
		t.Fatalf("Suo5 options with default/random gate rejected: %v", err)
	}
	badName := base
	badName.Suo5HeaderName = "Bad Header"
	if err := ValidateOptions(badName); err == nil {
		t.Fatal("invalid Suo5 header name accepted")
	}
	badValue := base
	badValue.Suo5HeaderValue = "line1\r\nline2"
	if err := ValidateOptions(badValue); err == nil {
		t.Fatal("Suo5 header value with CR/LF accepted")
	}
	// The default NoOne tool still requires a traffic gate for non-standalone components.
	noGate := JavaOptions{Container: "tomcat", Component: "filter", TargetJDK: 8, Packer: "jsp"}
	if err := ValidateOptions(noGate); err == nil {
		t.Fatal("default NoOne tool without traffic_match should still be rejected")
	}
}

func TestServerCatalogAcceptsSuo5ShellTypes(t *testing.T) {
	response := serverCatalogResponse{
		SchemaVersion: SchemaVersion,
		Servers: []ServerCatalogEntry{{
			Name: "tomcat", MinimumTargetJREVersion: 6,
			ShellTypes: []string{"Filter"}, Suo5ShellTypes: []string{"Filter", "Servlet"},
		}},
	}
	if err := validateServerCatalog(response); err != nil {
		t.Fatalf("Suo5 catalog rejected: %v", err)
	}
	cloned := cloneServerCatalog(response.Servers)
	if len(cloned) != 1 || len(cloned[0].Suo5ShellTypes) != 2 || cloned[0].Suo5ShellTypes[1] != "Servlet" {
		t.Fatalf("Suo5 catalog clone lost types: %+v", cloned)
	}
	response.Servers[0].Suo5ShellTypes = []string{" "}
	if err := validateServerCatalog(response); err == nil {
		t.Fatal("empty Suo5 shell type should be rejected")
	}
}

func probeTestOptions() JavaOptions {
	return JavaOptions{
		Container:    "tomcat",
		Component:    "filter",
		TargetJDK:    8,
		Packer:       "jsp",
		TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "v"},
	}
}

func TestValidateOptionsProbe(t *testing.T) {
	withProbe := func(mutate func(*JavaOptions)) JavaOptions {
		opts := probeTestOptions()
		mutate(&opts)
		return opts
	}
	cases := []struct {
		name    string
		opts    JavaOptions
		wantErr bool
		errPart string
	}{
		{
			name: "disabled ignores invalid method and header",
			opts: withProbe(func(o *JavaOptions) {
				o.Probe = &ProbeOptions{Enabled: false, Method: "Sleep", RespHeaderName: "Bad Header"}
			}),
		},
		{
			name: "enabled defaults blank method to ResponseBody",
			opts: withProbe(func(o *JavaOptions) {
				o.Probe = &ProbeOptions{Enabled: true, Method: "   ", RespHeaderName: "Bad Header"}
			}),
		},
		{
			name: "ResponseBody ignores invalid header",
			opts: withProbe(func(o *JavaOptions) {
				o.Probe = &ProbeOptions{Enabled: true, Method: "ResponseBody", RespHeaderName: "Bad Header"}
			}),
		},
		{
			name: "ResponseHeader explicit token trimmed",
			opts: withProbe(func(o *JavaOptions) {
				o.Probe = &ProbeOptions{Enabled: true, Method: "ResponseHeader", RespHeaderName: "  X-Probe-Result  "}
			}),
		},
		{
			name: "ResponseHeader blank header selects random",
			opts: withProbe(func(o *JavaOptions) {
				o.Probe = &ProbeOptions{Enabled: true, Method: "ResponseHeader", RespHeaderName: "   "}
			}),
		},
		{
			name: "ResponseHeader accepts full token charset without length cap",
			opts: withProbe(func(o *JavaOptions) {
				o.Probe = &ProbeOptions{Enabled: true, Method: "ResponseHeader", RespHeaderName: "!#$%&'*+.^_`|~0-9AZaz-" + strings.Repeat("X", 300)}
			}),
		},
		{
			name: "invalid method Sleep",
			opts: withProbe(func(o *JavaOptions) {
				o.Probe = &ProbeOptions{Enabled: true, Method: "Sleep"}
			}),
			wantErr: true, errPart: "probe.method",
		},
		{
			name: "invalid method DNSLog",
			opts: withProbe(func(o *JavaOptions) {
				o.Probe = &ProbeOptions{Enabled: true, Method: "DNSLog"}
			}),
			wantErr: true, errPart: "probe.method",
		},
		{
			name: "invalid method lowercase",
			opts: withProbe(func(o *JavaOptions) {
				o.Probe = &ProbeOptions{Enabled: true, Method: "responsebody"}
			}),
			wantErr: true, errPart: "probe.method",
		},
		{
			name: "invalid header space",
			opts: withProbe(func(o *JavaOptions) {
				o.Probe = &ProbeOptions{Enabled: true, Method: "ResponseHeader", RespHeaderName: "Bad Header"}
			}),
			wantErr: true, errPart: "probe.resp_header_name",
		},
		{
			name: "invalid header colon",
			opts: withProbe(func(o *JavaOptions) {
				o.Probe = &ProbeOptions{Enabled: true, Method: "ResponseHeader", RespHeaderName: "X:Result"}
			}),
			wantErr: true, errPart: "probe.resp_header_name",
		},
		{
			name: "invalid header CRLF",
			opts: withProbe(func(o *JavaOptions) {
				o.Probe = &ProbeOptions{Enabled: true, Method: "ResponseHeader", RespHeaderName: "X-\r\nInjected"}
			}),
			wantErr: true, errPart: "probe.resp_header_name",
		},
		{
			name: "invalid header non ASCII",
			opts: withProbe(func(o *JavaOptions) {
				o.Probe = &ProbeOptions{Enabled: true, Method: "ResponseHeader", RespHeaderName: "X-结果"}
			}),
			wantErr: true, errPart: "probe.resp_header_name",
		},
		{
			name: "invalid header tab",
			opts: withProbe(func(o *JavaOptions) {
				o.Probe = &ProbeOptions{Enabled: true, Method: "ResponseHeader", RespHeaderName: "X\tResult"}
			}),
			wantErr: true, errPart: "probe.resp_header_name",
		},
		{
			name: "rejects spring_webflux container",
			opts: JavaOptions{
				Container: "spring_webflux", Component: "spring_webflux_filter", TargetJDK: 17, Packer: "class",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "v"},
				Probe:        &ProbeOptions{Enabled: true, Method: "ResponseBody"},
			},
			wantErr: true, errPart: "probe unsupported",
		},
		{
			name: "rejects xxljob container",
			opts: JavaOptions{
				Container: "xxljob", Component: "xxljob_netty_handler", TargetJDK: 8, Packer: "class",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "v"},
				Probe:        &ProbeOptions{Enabled: true, Method: "ResponseBody"},
			},
			wantErr: true, errPart: "probe unsupported",
		},
		{
			name: "rejects tomcat agent_filter_chain",
			opts: withProbe(func(o *JavaOptions) {
				o.Component = "agent_filter_chain"
				o.Probe = &ProbeOptions{Enabled: true, Method: "ResponseBody"}
			}),
			wantErr: true, errPart: "probe unsupported",
		},
		{
			name: "rejects tomcat catalina_agent_context_valve",
			opts: withProbe(func(o *JavaOptions) {
				o.Component = "catalina_agent_context_valve"
				o.Probe = &ProbeOptions{Enabled: true, Method: "ResponseBody"}
			}),
			wantErr: true, errPart: "probe unsupported",
		},
		{
			name: "rejects spring_mvc agent servlet",
			opts: JavaOptions{
				Container: "spring_mvc", Component: "spring_agent_framework_servlet", TargetJDK: 17, Packer: "class",
				TrafficMatch: &TrafficMatch{Mode: "header", Name: "X-Gate", Value: "v"},
				Probe:        &ProbeOptions{Enabled: true, Method: "ResponseBody"},
			},
			wantErr: true, errPart: "probe unsupported",
		},
		{
			name: "suo5 accepts valid probe without traffic match",
			opts: JavaOptions{
				Container: "tomcat", Component: "filter", TargetJDK: 8, Packer: "jsp",
				ShellTool: "suo5", Suo5HeaderName: "X-Suo5-Gate", Suo5HeaderValue: "gate-token",
				Probe: &ProbeOptions{Enabled: true, Method: "ResponseHeader", RespHeaderName: "X-Suo5-Probe"},
			},
		},
		{
			name: "suo5 rejects invalid probe method",
			opts: JavaOptions{
				Container: "tomcat", Component: "filter", TargetJDK: 8, Packer: "jsp",
				ShellTool: "suo5", Probe: &ProbeOptions{Enabled: true, Method: "Sleep"},
			},
			wantErr: true, errPart: "probe.method",
		},
		{
			name: "suo5 rejects spring_webflux probe",
			opts: JavaOptions{
				Container: "spring_webflux", Component: "spring_webflux_filter", TargetJDK: 17, Packer: "class",
				ShellTool: "suo5", Probe: &ProbeOptions{Enabled: true, Method: "ResponseBody"},
			},
			wantErr: true, errPart: "probe unsupported",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateOptions(tc.opts)
			if (err != nil) != tc.wantErr {
				t.Fatalf("ValidateOptions() err=%v, wantErr=%v", err, tc.wantErr)
			}
			if tc.wantErr {
				if !errors.Is(err, ErrInvalidInput) {
					t.Fatalf("expected ErrInvalidInput, got %v", err)
				}
				if tc.errPart != "" && !strings.Contains(err.Error(), tc.errPart) {
					t.Fatalf("expected error containing %q, got %v", tc.errPart, err)
				}
			}
		})
	}
}

func probeMockResponse(t *testing.T, probe *ProbeResult) string {
	t.Helper()
	connSHA, err := expectedConnectorSHA256()
	if err != nil {
		t.Fatal(err)
	}
	content := "probe-artifact"
	sum := sha256.Sum256([]byte(content))
	resp := Response{
		SchemaVersion:   SchemaVersion,
		Protocol:        ProtocolName,
		ConnectorSHA256: connSHA,
		Probe:           probe,
		Artifacts: []Artifact{{
			Filename:    "NoOne.jsp",
			ContentType: "text/plain",
			Encoding:    "utf8",
			Content:     content,
			SHA256:      hex.EncodeToString(sum[:]),
		}},
		DeployGuide:   "deploy",
		RollbackGuide: "rollback",
	}
	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestGenerateProbeRequestNormalizationAndResponsePassThrough(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("mock POSIX script test runs on unix")
	}
	cases := []struct {
		name             string
		mutate           func(*JavaOptions)
		responseProbe    *ProbeResult
		wantRequestProbe map[string]any
		wantAbsentProbe  bool
		wantShellTool    string
		wantNoTraffic    bool
		wantResponse     *ProbeResult
	}{
		{
			name: "disabled omits probe from request",
			mutate: func(o *JavaOptions) {
				o.Probe = &ProbeOptions{Enabled: false, Method: "Sleep", RespHeaderName: "Bad Header"}
			},
			wantAbsentProbe: true,
		},
		{
			name: "enabled default method and ignored header",
			mutate: func(o *JavaOptions) {
				o.Probe = &ProbeOptions{Enabled: true, Method: "  ", RespHeaderName: " Bad Header "}
			},
			responseProbe:    &ProbeResult{Enabled: true, Method: "ResponseBody"},
			wantRequestProbe: map[string]any{"enabled": true, "method": "ResponseBody"},
			wantResponse:     &ProbeResult{Enabled: true, Method: "ResponseBody"},
		},
		{
			name: "ResponseHeader explicit header trimmed",
			mutate: func(o *JavaOptions) {
				o.Probe = &ProbeOptions{Enabled: true, Method: " ResponseHeader ", RespHeaderName: "  X-Probe-Result  "}
			},
			responseProbe:    &ProbeResult{Enabled: true, Method: "ResponseHeader", RespHeaderName: "X-Probe-Result"},
			wantRequestProbe: map[string]any{"enabled": true, "method": "ResponseHeader", "resp_header_name": "X-Probe-Result"},
			wantResponse:     &ProbeResult{Enabled: true, Method: "ResponseHeader", RespHeaderName: "X-Probe-Result"},
		},
		{
			name: "ResponseHeader blank header requests random",
			mutate: func(o *JavaOptions) {
				o.Probe = &ProbeOptions{Enabled: true, Method: "ResponseHeader", RespHeaderName: "   "}
			},
			responseProbe:    &ProbeResult{Enabled: true, Method: "ResponseHeader", RespHeaderName: "X-Random"},
			wantRequestProbe: map[string]any{"enabled": true, "method": "ResponseHeader"},
			wantResponse:     &ProbeResult{Enabled: true, Method: "ResponseHeader", RespHeaderName: "X-Random"},
		},
		{
			name: "suo5 preserves probe and omits traffic fields",
			mutate: func(o *JavaOptions) {
				o.ShellTool = "suo5"
				o.Suo5HeaderName = "X-Suo5-Gate"
				o.Suo5HeaderValue = "gate-token"
				o.Probe = &ProbeOptions{Enabled: true, Method: "ResponseHeader", RespHeaderName: "X-Suo5-Probe"}
			},
			responseProbe:    &ProbeResult{Enabled: true, Method: "ResponseHeader", RespHeaderName: "X-Suo5-Probe"},
			wantRequestProbe: map[string]any{"enabled": true, "method": "ResponseHeader", "resp_header_name": "X-Suo5-Probe"},
			wantShellTool:    "suo5",
			wantNoTraffic:    true,
			wantResponse:     &ProbeResult{Enabled: true, Method: "ResponseHeader", RespHeaderName: "X-Suo5-Probe"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			captureFile := filepath.Join(t.TempDir(), "request.json")
			rawResp := probeMockResponse(t, tc.responseProbe)
			setupMockJavagenDir(t,
				"cat > '"+captureFile+"'\n"+
					"printf '%s\\n' '"+rawResp+"'",
			)
			opts := probeTestOptions()
			tc.mutate(&opts)
			got, err := NewRunner().Generate(context.Background(), testPSK, opts)
			if err != nil {
				t.Fatalf("Generate failed: %v", err)
			}
			if tc.wantResponse == nil {
				if got.Probe != nil {
					t.Fatalf("expected nil probe response, got %+v", got.Probe)
				}
			} else if got.Probe == nil || *got.Probe != *tc.wantResponse {
				t.Fatalf("probe response = %+v, want %+v", got.Probe, tc.wantResponse)
			}
			captured, err := os.ReadFile(captureFile)
			if err != nil {
				t.Fatal(err)
			}
			var sent map[string]any
			if err := json.Unmarshal(captured, &sent); err != nil {
				t.Fatalf("decode captured request: %v\n%s", err, string(captured))
			}
			probeValue, probePresent := sent["probe"]
			if tc.wantAbsentProbe {
				if probePresent {
					t.Fatalf("expected probe to be omitted, got %v", probeValue)
				}
			} else {
				if !probePresent {
					t.Fatalf("expected probe in request, got %s", string(captured))
				}
				probeMap, ok := probeValue.(map[string]any)
				if !ok {
					t.Fatalf("probe is not an object: %T", probeValue)
				}
				if len(probeMap) != len(tc.wantRequestProbe) {
					t.Fatalf("probe request = %v, want %v", probeMap, tc.wantRequestProbe)
				}
				for k, want := range tc.wantRequestProbe {
					if probeMap[k] != want {
						t.Fatalf("probe request[%q] = %v, want %v", k, probeMap[k], want)
					}
				}
			}
			if tc.wantShellTool != "" && sent["shell_tool"] != tc.wantShellTool {
				t.Fatalf("shell_tool = %v, want %q", sent["shell_tool"], tc.wantShellTool)
			}
			if tc.wantNoTraffic {
				if _, ok := sent["traffic_match"]; ok {
					t.Fatalf("expected traffic_match omitted, got %v", sent["traffic_match"])
				}
				if _, ok := sent["traffic_profile"]; ok {
					t.Fatalf("expected traffic_profile omitted, got %v", sent["traffic_profile"])
				}
			}
		})
	}
}

func TestGenerateValidatesProbeResponseIntegrity(t *testing.T) {
	responseBody := &ProbeOptions{Enabled: true, Method: "ResponseBody"}
	responseHeader := &ProbeOptions{Enabled: true, Method: "ResponseHeader", RespHeaderName: "X-Expected"}
	responseHeaderRandom := &ProbeOptions{Enabled: true, Method: "ResponseHeader"}
	cases := []struct {
		name       string
		probe      *ProbeOptions
		respProbe  *ProbeResult
		wantSubstr string
	}{
		{
			name:       "disabled rejects unexpected probe result",
			probe:      nil,
			respProbe:  &ProbeResult{Enabled: true, Method: "ResponseBody"},
			wantSubstr: "unexpected probe",
		},
		{
			name:       "disabled rejects disabled probe object",
			probe:      &ProbeOptions{Enabled: false},
			respProbe:  &ProbeResult{Enabled: false, Method: "ResponseBody"},
			wantSubstr: "unexpected probe",
		},
		{
			name:       "enabled rejects missing probe result",
			probe:      responseBody,
			respProbe:  nil,
			wantSubstr: "missing probe result",
		},
		{
			name:       "enabled rejects disabled probe result",
			probe:      responseBody,
			respProbe:  &ProbeResult{Enabled: false, Method: "ResponseBody"},
			wantSubstr: "missing probe result",
		},
		{
			name:       "method mismatch",
			probe:      responseBody,
			respProbe:  &ProbeResult{Enabled: true, Method: "ResponseHeader", RespHeaderName: "X-Random"},
			wantSubstr: "probe.method mismatch",
		},
		{
			name:       "ResponseBody rejects resp_header_name",
			probe:      responseBody,
			respProbe:  &ProbeResult{Enabled: true, Method: "ResponseBody", RespHeaderName: "X-Should-Not-Exist"},
			wantSubstr: "unexpected resp_header_name",
		},
		{
			name:       "ResponseHeader explicit mismatch",
			probe:      responseHeader,
			respProbe:  &ProbeResult{Enabled: true, Method: "ResponseHeader", RespHeaderName: "X-Other"},
			wantSubstr: "probe.resp_header_name mismatch",
		},
		{
			name:       "ResponseHeader missing resolved random header",
			probe:      responseHeaderRandom,
			respProbe:  &ProbeResult{Enabled: true, Method: "ResponseHeader", RespHeaderName: "   "},
			wantSubstr: "missing resolved resp_header_name",
		},
		{
			name:       "ResponseHeader invalid resolved header",
			probe:      responseHeaderRandom,
			respProbe:  &ProbeResult{Enabled: true, Method: "ResponseHeader", RespHeaderName: "Bad Header"},
			wantSubstr: "invalid resp_header_name",
		},
		{
			name:       "ResponseHeader rejects ResponseBody result",
			probe:      responseHeaderRandom,
			respProbe:  &ProbeResult{Enabled: true, Method: "ResponseBody"},
			wantSubstr: "probe.method mismatch",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rawResp := probeMockResponse(t, tc.respProbe)
			setupMockJavagenDir(t, "cat >/dev/null\nprintf '%s\\n' '"+rawResp+"'")
			opts := probeTestOptions()
			opts.Probe = tc.probe
			_, err := NewRunner().Generate(context.Background(), testPSK, opts)
			if err == nil || !errors.Is(err, ErrIntegrity) || !strings.Contains(err.Error(), tc.wantSubstr) {
				t.Fatalf("expected ErrIntegrity containing %q, got %v", tc.wantSubstr, err)
			}
		})
	}
}

func TestGenerateProbeRandomHeaderAcceptsResolvedToken(t *testing.T) {
	rawResp := probeMockResponse(t, &ProbeResult{Enabled: true, Method: "ResponseHeader", RespHeaderName: "X-QwErTy"})
	setupMockJavagenDir(t, "cat >/dev/null\nprintf '%s\\n' '"+rawResp+"'")
	opts := probeTestOptions()
	opts.Probe = &ProbeOptions{Enabled: true, Method: "ResponseHeader", RespHeaderName: ""}
	got, err := NewRunner().Generate(context.Background(), testPSK, opts)
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	if got.Probe == nil || got.Probe.Method != "ResponseHeader" || got.Probe.RespHeaderName != "X-QwErTy" {
		t.Fatalf("unexpected probe result: %+v", got.Probe)
	}
}
