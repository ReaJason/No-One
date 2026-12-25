package integration_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type httpDownloadFixture struct {
	httpSrv     *httptest.Server
	httpsSrv    *httptest.Server
	httpsURL    string
	crossSrv    *httptest.Server
	proxySrv    *httptest.Server
	payload     []byte
	payloadV2   []byte
	rangeV2     []byte
	etag        string
	mu          sync.Mutex
	proxyAuth   []string
	proxyLines  []string
	connectSeen []string
	headerSeen  map[string]http.Header
	requests    []httpDownloadRequestRecord
	sniSeen     []string
	slowRelease chan struct{}
	slowStarted chan struct{}
	slowOnce    sync.Once
	switchV2    atomic.Bool
}

type httpDownloadRequestRecord struct {
	Method     string
	Path       string
	RequestURI string
	Headers    http.Header
	Origin     string
}

const (
	testHTTPDownloadProxyUsername = "proxyuser"
	testHTTPDownloadProxyPassword = "proxypass"
)

func newHTTPDownloadFixture(t *testing.T) *httpDownloadFixture {
	t.Helper()
	f := &httpDownloadFixture{
		payload:     bytes.Repeat([]byte("0123456789abcdef"), 327680),
		payloadV2:   bytes.Repeat([]byte("fedcba9876543210"), 327680),
		rangeV2:     bytes.Repeat([]byte("fedcba9876543210"), 1024),
		etag:        `"v1"`,
		headerSeen:  make(map[string]http.Header),
		slowRelease: make(chan struct{}),
		slowStarted: make(chan struct{}),
	}
	handler := http.HandlerFunc(f.serveFile)
	f.crossSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.recordRequest("cross", r)
		f.serveHeaders(w, r)
	}))
	t.Cleanup(f.crossSrv.Close)
	f.httpSrv = httptest.NewServer(handler)
	t.Cleanup(f.httpSrv.Close)

	https := httptest.NewUnstartedServer(handler)
	https.TLS = &tls.Config{
		GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
			f.mu.Lock()
			f.sniSeen = append(f.sniSeen, hello.ServerName)
			f.mu.Unlock()
			return nil, nil
		},
	}
	https.StartTLS()
	t.Cleanup(https.Close)
	httpsURL, err := url.Parse(https.URL)
	if err != nil {
		t.Fatalf("parse https fixture url: %v", err)
	}
	httpsURL.Host = "localhost:" + httpsURL.Port()
	f.httpsSrv = https
	f.httpsURL = httpsURL.String()

	f.proxySrv = httptest.NewServer(http.HandlerFunc(f.serveProxy))
	t.Cleanup(f.proxySrv.Close)
	return f
}

func (f *httpDownloadFixture) serveFile(w http.ResponseWriter, r *http.Request) {
	f.recordRequest("target", r)
	switch r.URL.Path {
	case "/redirect-same":
		http.Redirect(w, r, "/echo-headers", http.StatusFound)
		return
	case "/redirect-cross":
		http.Redirect(w, r, f.crossSrv.URL+"/echo-headers", http.StatusFound)
		return
	case "/redirect-loop":
		http.Redirect(w, r, "/redirect-loop", http.StatusFound)
		return
	case "/status404":
		http.NotFound(w, r)
		return
	case "/head-not-supported":
		if r.Method == http.MethodHead {
			w.Header().Set("Allow", "GET")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if r.Header.Get("Range") == "bytes=0-0" {
			f.serveBytes(w, r, f.payload, f.etag)
			return
		}
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	case "/head-not-implemented":
		if r.Method == http.MethodHead {
			w.Header().Set("Allow", "GET")
			w.WriteHeader(http.StatusNotImplemented)
			return
		}
		if r.Header.Get("Range") == "bytes=0-0" {
			f.serveBytes(w, r, f.payload, f.etag)
			return
		}
		http.Error(w, "not implemented", http.StatusNotImplemented)
		return
	case "/chunked":
		f.serveStreaming(w, r, f.payload, false)
		return
	case "/close-delimited":
		f.serveCloseDelimited(w, f.payload)
		return
	case "/slow":
		f.slowOnce.Do(func() { close(f.slowStarted) })
		w.Header().Set("Content-Length", "1048576")
		w.WriteHeader(http.StatusOK)
		for range 1024 {
			select {
			case <-r.Context().Done():
				return
			case <-f.slowRelease:
				return
			default:
			}
			_, _ = w.Write(bytes.Repeat([]byte{'x'}, 1024))
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
			time.Sleep(20 * time.Millisecond)
		}
		return
	case "/stall":
		w.Header().Set("Content-Length", "1048576")
		w.Header().Set("ETag", `"stall"`)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("partial"))
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		select {
		case <-r.Context().Done():
		case <-time.After(15 * time.Second):
		}
		return
	case "/echo-headers":
		f.serveHeaders(w, r)
		return
	case "/switch-etag":
		if f.switchV2.Load() {
			f.serveBytes(w, r, f.payloadV2, `"v2"`)
			return
		}
		f.serveBytes(w, r, f.payload, `"v1"`)
		return
	case "/range-v2":
		f.serveBytes(w, r, f.rangeV2, `"v2"`)
		return
	}
	f.serveBytes(w, r, f.payload, f.etag)
}

func (f *httpDownloadFixture) recordRequest(origin string, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.headerSeen[r.URL.Path] = r.Header.Clone()
	f.requests = append(f.requests, httpDownloadRequestRecord{
		Method: r.Method, Path: r.URL.Path, RequestURI: r.RequestURI,
		Headers: r.Header.Clone(), Origin: origin,
	})
}

func (f *httpDownloadFixture) serveStreaming(w http.ResponseWriter, r *http.Request, data []byte, closeDelimited bool) {
	w.Header().Set("ETag", `"stream"`)
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Type", "application/octet-stream")
	if closeDelimited {
		w.Header().Set("Connection", "close")
	}
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	for offset := 0; offset < len(data); offset += 64 * 1024 {
		end := min(offset+64*1024, len(data))
		if _, err := w.Write(data[offset:end]); err != nil {
			return
		}
		if flusher != nil {
			flusher.Flush()
		}
	}
}

func (f *httpDownloadFixture) serveCloseDelimited(w http.ResponseWriter, data []byte) {
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "hijack unsupported", http.StatusInternalServerError)
		return
	}
	conn, buffered, err := hijacker.Hijack()
	if err != nil {
		return
	}
	defer func() { _ = conn.Close() }()
	_, _ = buffered.WriteString("HTTP/1.1 200 OK\r\nContent-Type: application/octet-stream\r\nETag: \"stream\"\r\nAccept-Ranges: bytes\r\nConnection: close\r\n\r\n")
	for offset := 0; offset < len(data); offset += 64 * 1024 {
		end := min(offset+64*1024, len(data))
		if _, err := buffered.Write(data[offset:end]); err != nil {
			return
		}
	}
	_ = buffered.Flush()
}

func (f *httpDownloadFixture) serveHeaders(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"authorization":      r.Header.Get("Authorization"),
		"cookie":             r.Header.Get("Cookie"),
		"proxy_auth":         r.Header.Get("Proxy-Authorization"),
		"x_custom":           r.Header.Get("X-Custom-Header"),
		"range":              r.Header.Get("Range"),
		"if_range":           r.Header.Get("If-Range"),
		"accept_encoding":    r.Header.Get("Accept-Encoding"),
		"connection":         r.Header.Get("Connection"),
		"request_host":       r.Host,
		"request_uri":        r.RequestURI,
		"request_user_agent": r.Header.Get("User-Agent"),
	})
}

func (f *httpDownloadFixture) serveBytes(w http.ResponseWriter, r *http.Request, data []byte, etag string) {
	w.Header().Set("ETag", etag)
	w.Header().Set("Last-Modified", "Wed, 21 Oct 2025 07:28:00 GMT")
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", `attachment; filename="artifact.bin"`)
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.WriteHeader(http.StatusOK)
		return
	}
	if ifRange := r.Header.Get("If-Range"); ifRange != "" && ifRange != etag {
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
		return
	}
	rangeHeader := r.Header.Get("Range")
	if start, end, ok := parseByteRange(rangeHeader, len(data)); ok {
		if start >= len(data) {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", len(data)))
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		part := data[start : end+1]
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(data)))
		w.Header().Set("Content-Length", strconv.Itoa(len(part)))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(part)
		return
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func parseByteRange(value string, total int) (int, int, bool) {
	if !strings.HasPrefix(value, "bytes=") {
		return 0, 0, false
	}
	bounds := strings.SplitN(strings.TrimPrefix(value, "bytes="), "-", 2)
	if len(bounds) != 2 || bounds[0] == "" {
		return 0, 0, false
	}
	start, err := strconv.Atoi(bounds[0])
	if err != nil || start < 0 {
		return 0, 0, false
	}
	end := total - 1
	if bounds[1] != "" {
		end, err = strconv.Atoi(bounds[1])
		if err != nil || end < start {
			return 0, 0, false
		}
		if start < total && end >= total {
			end = total - 1
		}
	}
	if start >= total {
		return start, start, true
	}
	return start, end, true
}

func (f *httpDownloadFixture) serveProxy(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.proxyAuth = append(f.proxyAuth, r.Header.Get("Proxy-Authorization"))
	f.proxyLines = append(f.proxyLines, r.Method+" "+r.RequestURI)
	f.mu.Unlock()
	if r.Method == http.MethodConnect {
		f.mu.Lock()
		f.connectSeen = append(f.connectSeen, r.Host)
		f.mu.Unlock()
		if !validProxyAuth(r.Header.Get("Proxy-Authorization")) {
			w.Header().Set("Proxy-Authenticate", `Basic realm="fixture"`)
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		target, err := net.DialTimeout("tcp", r.Host, 5*time.Second)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		hijacker, ok := w.(http.Hijacker)
		if !ok {
			_ = target.Close()
			http.Error(w, "hijack unsupported", http.StatusInternalServerError)
			return
		}
		conn, buffered, err := hijacker.Hijack()
		if err != nil {
			_ = target.Close()
			return
		}
		_, _ = conn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
		proxyTunnel(target, conn, buffered)
		return
	}
	if !validProxyAuth(r.Header.Get("Proxy-Authorization")) {
		w.Header().Set("Proxy-Authenticate", `Basic realm="fixture"`)
		w.WriteHeader(http.StatusProxyAuthRequired)
		return
	}
	outReq := r.Clone(context.Background())
	outReq.RequestURI = ""
	outReq.Header.Del("Proxy-Authorization")
	outReq.Header.Del("Proxy-Connection")
	transport := &http.Transport{}
	defer transport.CloseIdleConnections()
	resp, err := transport.RoundTrip(outReq)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	for key, values := range resp.Header {
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func proxyTunnel(target, client net.Conn, buffered io.Reader) {
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = io.Copy(target, buffered)
		closeWrite(target)
	}()
	go func() {
		defer wg.Done()
		_, _ = io.Copy(client, target)
		closeWrite(client)
	}()
	wg.Wait()
	_ = target.Close()
	_ = client.Close()
}

func closeWrite(conn net.Conn) {
	if tcp, ok := conn.(*net.TCPConn); ok {
		_ = tcp.CloseWrite()
	}
}

func validProxyAuth(value string) bool {
	if value == "" {
		return false
	}
	expected := "Basic " + base64.StdEncoding.EncodeToString([]byte(testHTTPDownloadProxyUsername+":"+testHTTPDownloadProxyPassword))
	return value == expected
}

type httpDownloadSession struct {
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

func startHTTPDownloadSession(t *testing.T, runtimeName, pluginPath string, extraArgs []string) *httpDownloadSession {
	t.Helper()
	root := repoRoot(t)
	var cmd *exec.Cmd
	switch runtimeName {
	case "java":
		javac, err := exec.LookPath("javac")
		if err != nil {
			t.Skip("javac unavailable")
		}
		javaBin, err := exec.LookPath("java")
		if err != nil {
			t.Skip("java unavailable")
		}
		classes := t.TempDir()
		build := exec.Command(javac, "-d", classes, filepath.Join(root, "tests", "interop", "java", "HttpDownloadRunner.java"))
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("compile Java runner: %v\n%s", err, out)
		}
		args := append([]string{}, extraArgs...)
		args = append(args, "-cp", classes, "HttpDownloadRunner", pluginPath)
		cmd = exec.Command(javaBin, args...)
	case "dotnet8", "mono35":
		cmd = prepareDotNetDownloadRunner(t, runtimeName, root, pluginPath)
	case "php":
		phpBin, err := exec.LookPath("php")
		if err != nil {
			t.Skip("php unavailable")
		}
		args := append([]string{}, extraArgs...)
		args = append(args, filepath.Join(root, "tests", "interop", "php", "http_download_runner.php"), pluginPath)
		cmd = exec.Command(phpBin, args...)
	case "node":
		nodeBin, err := exec.LookPath("node")
		if err != nil {
			t.Skip("node unavailable")
		}
		cmd = exec.Command(nodeBin, filepath.Join(root, "tests", "interop", "node", "http_download_runner.js"), pluginPath)
	default:
		t.Fatalf("unknown runtime %q", runtimeName)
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
	session := &httpDownloadSession{
		t: t, name: runtimeName, cmd: cmd, stdin: stdin, lines: make(chan string, 64),
	}
	cmd.Stderr = &session.stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start %s runner: %v", runtimeName, err)
	}
	go func() {
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 1024*1024), 16*1024*1024)
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "RESULT\t") || strings.HasPrefix(line, "RUNNER_ERROR\t") {
				session.lines <- line
				continue
			}
			session.mu.Lock()
			session.local.WriteString(line)
			session.local.WriteByte('\n')
			session.mu.Unlock()
		}
		close(session.lines)
	}()
	t.Cleanup(func() {
		if !session.closed {
			_ = session.stdin.Close()
			_ = session.cmd.Process.Kill()
			_, _ = session.cmd.Process.Wait()
		}
	})
	return session
}

func prepareDotNetDownloadRunner(t *testing.T, runtimeName, root, pluginPath string) *exec.Cmd {
	t.Helper()
	if runtimeName == "mono35" {
		mcs, err := exec.LookPath("mcs")
		if err != nil {
			t.Skip("mcs unavailable")
		}
		mono, err := exec.LookPath("mono")
		if err != nil {
			t.Skip("mono unavailable")
		}
		exe := filepath.Join(t.TempDir(), "HttpDownloadRunner.exe")
		build := exec.Command(mcs, "-out:"+exe, filepath.Join(root, "tests", "interop", "dotnet", "HttpDownloadRunner.cs"))
		if out, err := build.CombinedOutput(); err != nil {
			t.Fatalf("compile mono runner: %v\n%s", err, out)
		}
		return exec.Command(mono, exe, pluginPath)
	}
	dotnet, err := exec.LookPath("dotnet")
	if err != nil {
		t.Skip("dotnet unavailable")
	}
	dir := t.TempDir()
	source, err := os.ReadFile(filepath.Join(root, "tests", "interop", "dotnet", "HttpDownloadRunner.cs"))
	if err != nil {
		t.Fatalf("read dotnet runner source: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "HttpDownloadRunner.cs"), source, 0o644); err != nil {
		t.Fatalf("write dotnet runner source: %v", err)
	}
	project := `<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><OutputType>Exe</OutputType><TargetFramework>net8.0</TargetFramework><Nullable>disable</Nullable><ImplicitUsings>disable</ImplicitUsings><EnableDefaultCompileItems>false</EnableDefaultCompileItems><AssemblyName>HttpDownloadRunner</AssemblyName></PropertyGroup><ItemGroup><Compile Include="HttpDownloadRunner.cs" /></ItemGroup></Project>`
	if err := os.WriteFile(filepath.Join(dir, "HttpDownloadRunner.csproj"), []byte(project), 0o644); err != nil {
		t.Fatalf("write dotnet runner project: %v", err)
	}
	outDir := filepath.Join(dir, "out")
	build := exec.Command(dotnet, "build", dir, "-c", "Release", "-o", outDir, "-nologo", "-v", "quiet")
	build.Env = append(os.Environ(), "DOTNET_CLI_TELEMETRY_OPTOUT=1", "DOTNET_NOLOGO=1")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build dotnet runner: %v\n%s", err, out)
	}
	return exec.Command(dotnet, filepath.Join(outDir, "HttpDownloadRunner.dll"), pluginPath)
}

func (s *httpDownloadSession) call(args map[string]string) map[string]string {
	s.t.Helper()
	var parts []string
	parts = append(parts, "RUN")
	for key, value := range args {
		parts = append(parts, base64.StdEncoding.EncodeToString([]byte(key))+":"+base64.StdEncoding.EncodeToString([]byte(value)))
	}
	if _, err := io.WriteString(s.stdin, strings.Join(parts, "\t")+"\n"); err != nil {
		s.t.Fatalf("%s runner write: %v", s.name, err)
	}
	select {
	case line, ok := <-s.lines:
		if !ok {
			s.t.Fatalf("%s runner exited unexpectedly: %s%s", s.name, s.stderr.String(), s.localDiagnostics())
		}
		return parseHTTPDownloadRunnerLine(s.t, s.name, line)
	case <-time.After(90 * time.Second):
		s.t.Fatalf("%s runner timed out waiting for response", s.name)
		return nil
	}
}

func (s *httpDownloadSession) closePlugin() map[string]string {
	s.t.Helper()
	if _, err := io.WriteString(s.stdin, "CLOSE\n"); err != nil {
		s.t.Fatalf("%s runner close write: %v", s.name, err)
	}
	select {
	case line, ok := <-s.lines:
		if !ok {
			s.closed = true
			s.t.Fatalf("%s runner exited on close: %s%s", s.name, s.stderr.String(), s.localDiagnostics())
		}
		if raw, ok := strings.CutPrefix(line, "RUNNER_ERROR\t"); ok {
			message, _ := strings.CutPrefix(raw, "message:")
			decoded, err := base64.StdEncoding.DecodeString(message)
			if err != nil {
				decoded = []byte(message)
			}
			s.t.Fatalf("%s runner close error: %s", s.name, decoded)
		}
		if !strings.HasPrefix(line, "RESULT\t") {
			s.t.Fatalf("%s runner close returned unexpected line: %q", s.name, line)
		}
		return map[string]string{"ok": "1"}
	case <-time.After(10 * time.Second):
		s.t.Fatalf("%s runner close timed out", s.name)
		return nil
	}
}

func (s *httpDownloadSession) stop() {
	if s.closed {
		return
	}
	s.closed = true
	_ = s.stdin.Close()
	_ = s.cmd.Process.Kill()
	_, _ = s.cmd.Process.Wait()
}

func (s *httpDownloadSession) localDiagnostics() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.local.Len() == 0 {
		return ""
	}
	return "\nrunner local output:\n" + s.local.String()
}

func parseHTTPDownloadRunnerLine(t *testing.T, runtimeName, line string) map[string]string {
	t.Helper()
	parts := strings.Split(line, "\t")
	if len(parts) == 0 {
		t.Fatalf("%s runner returned empty line", runtimeName)
	}
	out := map[string]string{}
	for _, item := range parts[1:] {
		keyPart, valuePart, ok := strings.Cut(item, ":")
		if !ok {
			continue
		}
		key, err := base64.StdEncoding.DecodeString(keyPart)
		if err != nil {
			t.Fatalf("%s runner invalid key encoding: %v", runtimeName, err)
		}
		value, err := base64.StdEncoding.DecodeString(valuePart)
		if err != nil {
			t.Fatalf("%s runner invalid value encoding: %v", runtimeName, err)
		}
		out[string(key)] = string(value)
	}
	if parts[0] == "RUNNER_ERROR" {
		t.Fatalf("%s runner error: %s", runtimeName, out["message"])
	}
	return out
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
