//go:build interop

package interop

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type httpDownloadInteropSession struct {
	t      *testing.T
	name   string
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	lines  chan string
	stderr bytes.Buffer
}

func TestHTTPDownloadInterop(t *testing.T) {
	payload := bytes.Repeat([]byte("http-download-interop\n"), 65536)
	digest := sha256.Sum256(payload)
	expectedSHA := hex.EncodeToString(digest[:])
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "artifact.bin", time.Unix(1700000000, 0), bytes.NewReader(payload))
	}))
	defer server.Close()

	cases := []struct {
		name     string
		runtime  string
		artifact string
	}{
		{name: "java5", runtime: "java", artifact: "HttpDownloadPlugin.class"},
		{name: "net35-mono", runtime: "mono35", artifact: "HttpDownloadPlugin.dll"},
		{name: "net8", runtime: "dotnet8", artifact: "HttpDownloadPlugin_net8.dll"},
		{name: "node16", runtime: "node", artifact: "http_download.js"},
		{name: "php53", runtime: "php", artifact: "http_download.php"},
	}
	for _, runtimeCase := range cases {
		t.Run(runtimeCase.name, func(t *testing.T) {
			repoDir := httpDownloadRepoRoot(t)
			pluginPath := filepath.Join(repoDir, "internal", "assets", "dist", "plugins", runtimeCase.artifact)
			if _, err := os.Stat(pluginPath); err != nil {
				if strictInteropMode() {
					t.Fatalf("net.http_download artifact %s unavailable: %v", runtimeCase.artifact, err)
				}
				t.Skipf("net.http_download artifact %s unavailable: %v", runtimeCase.artifact, err)
			}
			session := startHTTPDownloadInteropSession(t, runtimeCase.name, runtimeCase.runtime, pluginPath)
			defer session.stop()
			root := t.TempDir()
			realRoot, err := filepath.EvalSymlinks(root)
			if err != nil {
				t.Fatalf("resolve temp dir: %v", err)
			}
			destPath := filepath.Join(realRoot, "artifact.bin")
			args := map[string]string{
				"action":          "start",
				"task_id":         "interop-" + runtimeCase.name,
				"url":             server.URL + "/artifact.bin",
				"dest_path":       destPath,
				"overwrite":       "1",
				"max_bytes":       "4194304",
				"expected_sha256": expectedSHA,
				"read_timeout_ms": "10000",
				"allowed_roots":   realRoot,
			}
			response := session.call(args)
			if response["ok"] != "1" {
				t.Fatalf("start failed: %v", response)
			}
			statusArgs := map[string]string{
				"action":        "status",
				"task_id":       args["task_id"],
				"dest_path":     destPath,
				"allowed_roots": realRoot,
			}
			deadline := time.Now().Add(30 * time.Second)
			for response["status"] != "completed" && time.Now().Before(deadline) {
				switch response["status"] {
				case "failed", "canceled":
					t.Fatalf("download terminated with %s: %v", response["status"], response)
				}
				time.Sleep(20 * time.Millisecond)
				response = session.call(statusArgs)
				if response["ok"] != "1" {
					t.Fatalf("status failed: %v", response)
				}
			}
			if response["status"] != "completed" {
				t.Fatalf("download did not complete: %v", response)
			}
			if response["sha256"] != expectedSHA || response["checksum_verified"] != "1" {
				t.Fatalf("checksum mismatch: %v", response)
			}
			raw, err := os.ReadFile(destPath)
			if err != nil || !bytes.Equal(raw, payload) {
				t.Fatalf("downloaded artifact mismatch: bytes=%d err=%v", len(raw), err)
			}
			session.close()
		})
	}
}

func startHTTPDownloadInteropSession(t *testing.T, name, runtimeName, pluginPath string) *httpDownloadInteropSession {
	t.Helper()
	root := httpDownloadRepoRoot(t)
	var cmd *exec.Cmd
	switch runtimeName {
	case "java":
		javac := requireHTTPDownloadInteropBinary(t, "javac")
		java := requireHTTPDownloadInteropBinary(t, "java")
		classes := t.TempDir()
		build := exec.Command(javac, "-d", classes, filepath.Join(root, "tests", "interop", "java", "HttpDownloadRunner.java"))
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("compile Java HTTP download runner: %v\n%s", err, out)
		}
		cmd = exec.Command(java, "-cp", classes, "HttpDownloadRunner", pluginPath)
	case "dotnet8":
		dotnet := requireHTTPDownloadInteropBinary(t, "dotnet")
		dir := t.TempDir()
		source, err := os.ReadFile(filepath.Join(root, "tests", "interop", "dotnet", "HttpDownloadRunner.cs"))
		if err != nil {
			t.Fatalf("read .NET HTTP download runner: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, "HttpDownloadRunner.cs"), source, 0o644); err != nil {
			t.Fatalf("write .NET HTTP download runner: %v", err)
		}
		project := `<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><OutputType>Exe</OutputType><TargetFramework>net8.0</TargetFramework><Nullable>disable</Nullable><ImplicitUsings>disable</ImplicitUsings><EnableDefaultCompileItems>false</EnableDefaultCompileItems><AssemblyName>HttpDownloadRunner</AssemblyName></PropertyGroup><ItemGroup><Compile Include="HttpDownloadRunner.cs" /></ItemGroup></Project>`
		if err := os.WriteFile(filepath.Join(dir, "HttpDownloadRunner.csproj"), []byte(project), 0o644); err != nil {
			t.Fatalf("write .NET runtime project: %v", err)
		}
		outDir := filepath.Join(dir, "out")
		build := exec.Command(dotnet, "build", dir, "-c", "Release", "-o", outDir, "-nologo", "-v", "quiet")
		build.Env = append(os.Environ(), "DOTNET_CLI_TELEMETRY_OPTOUT=1", "DOTNET_NOLOGO=1")
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("build .NET HTTP download runner: %v\n%s", err, out)
		}
		cmd = exec.Command(dotnet, filepath.Join(outDir, "HttpDownloadRunner.dll"), pluginPath)
	case "mono35":
		mcs := requireHTTPDownloadInteropBinary(t, "mcs")
		mono := requireHTTPDownloadInteropBinary(t, "mono")
		exe := filepath.Join(t.TempDir(), "HttpDownloadRunner.exe")
		build := exec.Command(mcs, "-out:"+exe, filepath.Join(root, "tests", "interop", "dotnet", "HttpDownloadRunner.cs"))
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("compile Mono HTTP download runner: %v\n%s", err, out)
		}
		cmd = exec.Command(mono, exe, pluginPath)
	case "node":
		node := requireHTTPDownloadInteropBinary(t, "node")
		cmd = exec.Command(node, filepath.Join(root, "tests", "interop", "node", "http_download_runner.js"), pluginPath)
	case "php":
		php := requireHTTPDownloadInteropBinary(t, "php")
		cmd = exec.Command(php, filepath.Join(root, "tests", "interop", "php", "http_download_runner.php"), pluginPath)
	default:
		t.Fatalf("unknown HTTP download interop runtime %q", runtimeName)
	}
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "HTTP_DOWNLOAD_RUNNER=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("stdin pipe: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	session := &httpDownloadInteropSession{
		t: t, name: name, cmd: cmd, stdin: stdin, lines: make(chan string, 64),
	}
	cmd.Stderr = &session.stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start %s runner: %v", name, err)
	}
	go func() {
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 1024*1024), 16*1024*1024)
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "RESULT\t") || strings.HasPrefix(line, "RUNNER_ERROR\t") {
				session.lines <- line
			}
		}
		close(session.lines)
	}()
	return session
}

func httpDownloadRepoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(repoRoot())
	if err != nil {
		t.Fatalf("resolve repository root: %v", err)
	}
	return root
}

func requireHTTPDownloadInteropBinary(t *testing.T, name string) string {
	t.Helper()
	path, err := exec.LookPath(name)
	if err != nil {
		if strictInteropMode() {
			t.Fatalf("%s unavailable: %v", name, err)
		}
		t.Skipf("%s unavailable", name)
	}
	return path
}

func (s *httpDownloadInteropSession) call(args map[string]string) map[string]string {
	s.t.Helper()
	parts := []string{"RUN"}
	for key, value := range args {
		parts = append(parts, base64.StdEncoding.EncodeToString([]byte(key))+":"+base64.StdEncoding.EncodeToString([]byte(value)))
	}
	if _, err := io.WriteString(s.stdin, strings.Join(parts, "\t")+"\n"); err != nil {
		s.t.Fatalf("%s runner write: %v", s.name, err)
	}
	return s.readResult(90 * time.Second)
}

func (s *httpDownloadInteropSession) close() {
	s.t.Helper()
	if _, err := io.WriteString(s.stdin, "CLOSE\n"); err != nil {
		s.t.Fatalf("%s runner close write: %v", s.name, err)
	}
	line := s.readLine(10 * time.Second)
	if !strings.HasPrefix(line, "RESULT\t") {
		s.t.Fatalf("%s runner close failed: %s", s.name, line)
	}
}

func (s *httpDownloadInteropSession) readResult(timeout time.Duration) map[string]string {
	s.t.Helper()
	line := s.readLine(timeout)
	if strings.HasPrefix(line, "RUNNER_ERROR\t") {
		s.t.Fatalf("%s runner error: %s", s.name, line)
	}
	out := map[string]string{}
	parts := strings.Split(line, "\t")
	for _, item := range parts[1:] {
		colon := strings.IndexByte(item, ':')
		if colon < 0 {
			continue
		}
		key, keyErr := base64.StdEncoding.DecodeString(item[:colon])
		value, valueErr := base64.StdEncoding.DecodeString(item[colon+1:])
		if keyErr != nil || valueErr != nil {
			s.t.Fatalf("%s runner protocol decode failed: key=%v value=%v", s.name, keyErr, valueErr)
		}
		out[string(key)] = string(value)
	}
	return out
}

func (s *httpDownloadInteropSession) readLine(timeout time.Duration) string {
	s.t.Helper()
	select {
	case line, ok := <-s.lines:
		if !ok {
			s.t.Fatalf("%s runner exited: %s", s.name, s.stderr.String())
		}
		return line
	case <-time.After(timeout):
		s.t.Fatalf("%s runner timed out", s.name)
		return ""
	}
}

func (s *httpDownloadInteropSession) stop() {
	_ = s.stdin.Close()
	done := make(chan struct{})
	go func() {
		_ = s.cmd.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		_ = s.cmd.Process.Kill()
		<-done
	}
}
