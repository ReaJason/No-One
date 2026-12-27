package httpdlrunner

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type Options struct {
	Name       string
	Runtime    string
	RepoRoot   string
	PluginPath string
	ExtraArgs  []string
	Strict     bool
}

type Session struct {
	t      *testing.T
	name   string
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	lines  chan string
	stderr bytes.Buffer
	mu     sync.Mutex
	local  bytes.Buffer
	closed bool
}

type cachedArtifact struct {
	once sync.Once
	path string
	err  error
}

var (
	javaRunnerCache    cachedArtifact
	dotnet8RunnerCache cachedArtifact
	mono35RunnerCache  cachedArtifact
)

func Start(t *testing.T, opts Options) *Session {
	t.Helper()
	name := opts.Name
	if name == "" {
		name = opts.Runtime
	}
	cmd := buildRunnerCommand(t, opts)
	cmd.Dir = opts.RepoRoot
	cmd.Env = append(os.Environ(), "HTTP_DOWNLOAD_RUNNER=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("stdin pipe: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	sess := &Session{
		t:     t,
		name:  name,
		cmd:   cmd,
		stdin: stdin,
		lines: make(chan string, 64),
	}
	cmd.Stderr = &sess.stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start %s runner: %v", name, err)
	}
	go func() {
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 1024*1024), 16*1024*1024)
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "RESULT\t") || strings.HasPrefix(line, "RUNNER_ERROR\t") {
				sess.lines <- line
				continue
			}
			sess.mu.Lock()
			sess.local.WriteString(line)
			sess.local.WriteByte('\n')
			sess.mu.Unlock()
		}
		close(sess.lines)
	}()
	t.Cleanup(sess.Stop)
	return sess
}

func (s *Session) Name() string {
	return s.name
}

func (s *Session) Call(args map[string]string) map[string]string {
	s.t.Helper()
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, "RUN")
	for key, value := range args {
		parts = append(parts, base64.StdEncoding.EncodeToString([]byte(key))+":"+base64.StdEncoding.EncodeToString([]byte(value)))
	}
	if _, err := io.WriteString(s.stdin, strings.Join(parts, "\t")+"\n"); err != nil {
		s.t.Fatalf("%s runner write: %v", s.name, err)
	}
	line := s.readLine(90 * time.Second)
	return parseRunnerLine(s.t, s.name, line)
}

func (s *Session) ClosePlugin() map[string]string {
	s.t.Helper()
	if _, err := io.WriteString(s.stdin, "CLOSE\n"); err != nil {
		s.t.Fatalf("%s runner close write: %v", s.name, err)
	}
	line := s.readLine(10 * time.Second)
	if strings.HasPrefix(line, "RUNNER_ERROR\t") {
		return parseRunnerLine(s.t, s.name, line)
	}
	if !strings.HasPrefix(line, "RESULT\t") {
		s.t.Fatalf("%s runner close returned unexpected line: %q", s.name, line)
	}
	return map[string]string{"ok": "1"}
}

func (s *Session) Stop() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	s.mu.Unlock()

	_ = s.stdin.Close()
	done := make(chan struct{})
	go func() {
		_ = s.cmd.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		if s.cmd.Process != nil {
			_ = s.cmd.Process.Kill()
		}
		<-done
	}
}

func (s *Session) readLine(timeout time.Duration) string {
	s.t.Helper()
	select {
	case line, ok := <-s.lines:
		if !ok {
			s.t.Fatalf("%s runner exited unexpectedly: %s%s", s.name, s.stderr.String(), s.localDiagnostics())
		}
		return line
	case <-time.After(timeout):
		s.t.Fatalf("%s runner timed out after %s", s.name, timeout)
		return ""
	}
}

func (s *Session) localDiagnostics() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.local.Len() == 0 {
		return ""
	}
	return "\nrunner local output:\n" + s.local.String()
}

func buildRunnerCommand(t *testing.T, opts Options) *exec.Cmd {
	t.Helper()
	switch opts.Runtime {
	case "java":
		javac := requireBinary(t, "javac", opts.Strict)
		javaBin := requireBinary(t, "java", opts.Strict)
		classesDir, err := cachedJavaRunnerClasses(javac, opts.RepoRoot)
		if err != nil {
			t.Fatalf("%v", err)
		}
		args := append([]string(nil), opts.ExtraArgs...)
		args = append(args, "-cp", classesDir, "HttpDownloadRunner", opts.PluginPath)
		return exec.Command(javaBin, args...)
	case "dotnet8":
		dotnet := requireBinary(t, "dotnet", opts.Strict)
		dllPath, err := cachedDotNet8RunnerDLL(dotnet, opts.RepoRoot)
		if err != nil {
			t.Fatalf("%v", err)
		}
		return exec.Command(dotnet, dllPath, opts.PluginPath)
	case "mono35":
		mcs := requireBinary(t, "mcs", opts.Strict)
		mono := requireBinary(t, "mono", opts.Strict)
		exePath, err := cachedMono35RunnerEXE(mcs, opts.RepoRoot)
		if err != nil {
			t.Fatalf("%v", err)
		}
		return exec.Command(mono, exePath, opts.PluginPath)
	case "node":
		nodeBin := requireBinary(t, "node", opts.Strict)
		args := append([]string(nil), opts.ExtraArgs...)
		args = append(args, filepath.Join(opts.RepoRoot, "tests", "interop", "node", "http_download_runner.js"), opts.PluginPath)
		return exec.Command(nodeBin, args...)
	case "php":
		phpBin := requireBinary(t, "php", opts.Strict)
		args := append([]string(nil), opts.ExtraArgs...)
		args = append(args, filepath.Join(opts.RepoRoot, "tests", "interop", "php", "http_download_runner.php"), opts.PluginPath)
		return exec.Command(phpBin, args...)
	default:
		t.Fatalf("unknown HTTP download runner runtime %q", opts.Runtime)
		return nil
	}
}

func requireBinary(t *testing.T, name string, strict bool) string {
	t.Helper()
	path, err := exec.LookPath(name)
	if err != nil {
		if strict {
			t.Fatalf("%s unavailable: %v", name, err)
		}
		t.Skipf("%s unavailable", name)
	}
	return path
}

func cachedJavaRunnerClasses(javac, repoRoot string) (string, error) {
	javaRunnerCache.once.Do(func() {
		dir, err := os.MkdirTemp("", "noone-httpdl-java-*")
		if err != nil {
			javaRunnerCache.err = fmt.Errorf("create temp dir for Java runner: %w", err)
			return
		}
		src := filepath.Join(repoRoot, "tests", "interop", "java", "HttpDownloadRunner.java")
		out, err := exec.Command(javac, "-d", dir, src).CombinedOutput()
		if err != nil {
			javaRunnerCache.err = fmt.Errorf("compile Java HTTP download runner: %w\n%s", err, out)
			return
		}
		javaRunnerCache.path = dir
	})
	return javaRunnerCache.path, javaRunnerCache.err
}

func cachedDotNet8RunnerDLL(dotnet, repoRoot string) (string, error) {
	dotnet8RunnerCache.once.Do(func() {
		dir, err := os.MkdirTemp("", "noone-httpdl-dotnet8-*")
		if err != nil {
			dotnet8RunnerCache.err = fmt.Errorf("create temp dir for .NET runner: %w", err)
			return
		}
		src, err := os.ReadFile(filepath.Join(repoRoot, "tests", "interop", "dotnet", "HttpDownloadRunner.cs"))
		if err != nil {
			dotnet8RunnerCache.err = fmt.Errorf("read .NET HTTP download runner source: %w", err)
			return
		}
		if err := os.WriteFile(filepath.Join(dir, "HttpDownloadRunner.cs"), src, 0o644); err != nil {
			dotnet8RunnerCache.err = fmt.Errorf("write .NET HTTP download runner source: %w", err)
			return
		}
		const project = `<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><OutputType>Exe</OutputType><TargetFramework>net8.0</TargetFramework><Nullable>disable</Nullable><ImplicitUsings>disable</ImplicitUsings><EnableDefaultCompileItems>false</EnableDefaultCompileItems><AssemblyName>HttpDownloadRunner</AssemblyName></PropertyGroup><ItemGroup><Compile Include="HttpDownloadRunner.cs" /></ItemGroup></Project>`
		if err := os.WriteFile(filepath.Join(dir, "HttpDownloadRunner.csproj"), []byte(project), 0o644); err != nil {
			dotnet8RunnerCache.err = fmt.Errorf("write .NET HTTP download runner project: %w", err)
			return
		}
		outDir := filepath.Join(dir, "out")
		build := exec.Command(dotnet, "build", dir, "-c", "Release", "-o", outDir, "-nologo", "-v", "quiet")
		build.Env = append(os.Environ(), "DOTNET_CLI_TELEMETRY_OPTOUT=1", "DOTNET_NOLOGO=1")
		if out, err := build.CombinedOutput(); err != nil {
			dotnet8RunnerCache.err = fmt.Errorf("build .NET HTTP download runner: %w\n%s", err, out)
			return
		}
		dotnet8RunnerCache.path = filepath.Join(outDir, "HttpDownloadRunner.dll")
	})
	return dotnet8RunnerCache.path, dotnet8RunnerCache.err
}

func cachedMono35RunnerEXE(mcs, repoRoot string) (string, error) {
	mono35RunnerCache.once.Do(func() {
		dir, err := os.MkdirTemp("", "noone-httpdl-mono35-*")
		if err != nil {
			mono35RunnerCache.err = fmt.Errorf("create temp dir for Mono runner: %w", err)
			return
		}
		exe := filepath.Join(dir, "HttpDownloadRunner.exe")
		src := filepath.Join(repoRoot, "tests", "interop", "dotnet", "HttpDownloadRunner.cs")
		if out, err := exec.Command(mcs, "-out:"+exe, src).CombinedOutput(); err != nil {
			mono35RunnerCache.err = fmt.Errorf("compile Mono HTTP download runner: %w\n%s", err, out)
			return
		}
		mono35RunnerCache.path = exe
	})
	return mono35RunnerCache.path, mono35RunnerCache.err
}

func parseRunnerLine(t *testing.T, name, line string) map[string]string {
	t.Helper()
	parts := strings.Split(line, "\t")
	if len(parts) == 0 {
		t.Fatalf("%s runner returned empty line", name)
	}
	out := make(map[string]string, len(parts))
	for _, item := range parts[1:] {
		rawKey, rawVal, ok := strings.Cut(item, ":")
		if !ok {
			continue
		}
		key, err := base64.StdEncoding.DecodeString(rawKey)
		if err != nil {
			t.Fatalf("%s runner invalid key encoding: %v", name, err)
		}
		value, err := base64.StdEncoding.DecodeString(rawVal)
		if err != nil {
			t.Fatalf("%s runner invalid value encoding: %v", name, err)
		}
		out[string(key)] = string(value)
	}
	if parts[0] == "RUNNER_ERROR" {
		t.Fatalf("%s runner error: %s", name, out["message"])
	}
	return out
}
