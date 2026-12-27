package integration_test

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"noone/internal/app"
	"noone/internal/diag"
	"noone/internal/javagen"
	"noone/internal/mcpserver"
	"noone/internal/webapi"
)

func envBool(name string) bool {
	v := strings.TrimSpace(os.Getenv(name))
	return v == "1" || strings.EqualFold(v, "true")
}

func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	return filepath.Clean(filepath.Join(wd, "..", ".."))
}

func canonicalTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatalf("resolve temp dir %s: %v", dir, err)
	}
	return realDir
}

func locateJavaGenDir(t *testing.T) string {
	t.Helper()
	if env := strings.TrimSpace(os.Getenv("NOONE_JAVAGEN_DIR")); env != "" {
		if _, err := os.Stat(filepath.Join(env, "javagen-cli.jar")); err == nil {
			return env
		}
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	for dir := wd; ; {
		candidate := filepath.Join(dir, "build", "javagen")
		if _, err := os.Stat(filepath.Join(candidate, "javagen-cli.jar")); err == nil {
			return candidate
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			if requireLabMode() || containerMatrixEnabled() {
				t.Fatal("build/javagen/javagen-cli.jar not staged; run ./scripts/build-javagen.sh && ./scripts/build-jre.sh")
			}
			t.Skip("build/javagen/javagen-cli.jar not staged; run ./scripts/build-javagen.sh && ./scripts/build-jre.sh")
		}
		dir = parent
	}
}

func requireJavaGenRuntime(t *testing.T) {
	t.Helper()
	dir := locateJavaGenDir(t)
	// Avoid t.Setenv on the parent test because Go forbids child t.Parallel() after t.Setenv.
	if strings.TrimSpace(os.Getenv("NOONE_JAVAGEN_DIR")) == "" {
		if err := os.Setenv("NOONE_JAVAGEN_DIR", dir); err != nil { //nolint:usetesting // parent test spawns t.Parallel() subtests, which Go forbids after t.Setenv
			t.Fatalf("set NOONE_JAVAGEN_DIR: %v", err)
		}
		t.Cleanup(func() { _ = os.Unsetenv("NOONE_JAVAGEN_DIR") })
	}
	status := javagen.DefaultRunner().Status()
	if !status.Available {
		if requireLabMode() || containerMatrixEnabled() {
			t.Fatalf("javagen runtime unavailable at %s: %s", dir, status.Reason)
		}
		t.Skipf("javagen runtime unavailable at %s: %s", dir, status.Reason)
	}
}

type testEnv struct {
	ws     string
	svc    *app.Service
	mcpSrv *mcpserver.Server
	ts     *httptest.Server
	token  string
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	ws := t.TempDir()
	svc, err := app.Open(app.Options{
		WorkspaceDir: ws,
	})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	mcpSrv := mcpserver.New(svc)
	const token = "test-integration-token"
	srv := webapi.NewWithToken(svc, mcpSrv, nil, "", token)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return &testEnv{
		ws:     ws,
		svc:    svc,
		mcpSrv: mcpSrv,
		ts:     ts,
		token:  token,
	}
}

func callWebAPI(t *testing.T, ctx context.Context, method, targetURL, token string, body any) (int, http.Header, []byte) {
	t.Helper()
	var reqBody io.Reader = http.NoBody
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal %s %s body: %v", method, targetURL, err)
		}
		reqBody = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, reqBody)
	if err != nil {
		t.Fatalf("new request %s %s: %v", method, targetURL, err)
	}
	if token != "" {
		req.Header.Set("X-NoOne-Token", token)
	}
	if body != nil || method == http.MethodPost || method == http.MethodPut || method == http.MethodPatch {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("HTTP %s %s: %v", method, targetURL, err)
	}
	respBytes, readErr := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if readErr != nil {
		t.Fatalf("read response %s %s: %v", method, targetURL, readErr)
	}
	return resp.StatusCode, resp.Header, respBytes
}

func getJSONWebAPI(t *testing.T, ctx context.Context, targetURL, token string) (int, http.Header, []byte) {
	t.Helper()
	return callWebAPI(t, ctx, http.MethodGet, targetURL, token, nil)
}

func postJSONWebAPI(t *testing.T, ctx context.Context, targetURL, token string, body any) (int, http.Header, []byte) {
	t.Helper()
	return callWebAPI(t, ctx, http.MethodPost, targetURL, token, body)
}

type bearerRoundTripper struct {
	token string
	base  http.RoundTripper
}

func (b bearerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set("Authorization", "Bearer "+b.token)
	base := b.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(clone)
}

func connectTestMCP(t *testing.T, endpoint, token string) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "noone-integration-mcp-client", Version: "1.0.0"}, nil)
	transport := &mcp.StreamableClientTransport{
		Endpoint: endpoint,
		HTTPClient: &http.Client{
			Timeout: 30 * time.Second,
			Transport: bearerRoundTripper{
				token: token,
				base:  http.DefaultTransport,
			},
		},
	}
	sess, err := client.Connect(context.Background(), transport, nil)
	if err != nil {
		t.Fatalf("connect MCP %s: %v", endpoint, err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	return sess
}

func callTestMCPTool(t *testing.T, ctx context.Context, sess *mcp.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := sess.CallTool(ctx, &mcp.CallToolParams{
		Name:      name,
		Arguments: args,
	})
	if err != nil {
		t.Fatalf("CallTool(%s) transport error: %v", name, err)
	}
	return extractToolText(res), res.IsError
}

func extractToolText(res *mcp.CallToolResult) string {
	if res == nil {
		return ""
	}
	var sb strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			sb.WriteString(tc.Text)
		}
	}
	return sb.String()
}

func mustDecodeSysInfoSnapshot(t *testing.T, raw string) diag.SysInfoSnapshot {
	t.Helper()
	var snap diag.SysInfoSnapshot
	if err := json.Unmarshal([]byte(raw), &snap); err != nil {
		t.Fatalf("decode SysInfoSnapshot: %v", err)
	}
	return snap
}

func assertHTTPBusinessOK(t *testing.T, targetURL string) {
	t.Helper()
	cli := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}
	resp, err := cli.Get(targetURL)
	if err != nil {
		t.Fatalf("business request %s failed: %v", targetURL, err)
	}
	body, readErr := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if readErr != nil {
		t.Fatalf("read business response %s: %v", targetURL, readErr)
	}
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"business_ok":true`) {
		t.Fatalf("business request %s unexpected status=%d body=%s", targetURL, resp.StatusCode, string(body))
	}
}

func pollUntil(ctx context.Context, interval, timeout time.Duration, fn func() (bool, error)) error {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		done, err := fn()
		if err != nil {
			return err
		}
		if done {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return context.DeadlineExceeded
		case <-ticker.C:
		}
	}
}

func buildInMemoryZip(t *testing.T, entries map[string][]byte) []byte {
	t.Helper()
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	slices.Sort(names)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range names {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create zip entry %s: %v", name, err)
		}
		if _, err := w.Write(entries[name]); err != nil {
			t.Fatalf("write zip entry %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip archive: %v", err)
	}
	return buf.Bytes()
}

type dotNetAssemblySpec struct {
	Name            string
	Source          string
	TargetFramework string
	IsExe           bool
	Refs            map[string][]byte
	PadBytes        int
	SkipIfNoSDK     bool
}

func buildTestDotNetAssembly(t *testing.T, spec dotNetAssemblySpec) []byte {
	t.Helper()
	dotnetBin, err := exec.LookPath("dotnet")
	if err != nil {
		if spec.SkipIfNoSDK {
			t.Skip("dotnet SDK not installed")
		}
		t.Fatalf("dotnet SDK required to build %s: %v", spec.Name, err)
	}
	targetFramework := spec.TargetFramework
	if targetFramework == "" {
		targetFramework = "net8.0"
	}
	tmpDir := t.TempDir()
	projDir := filepath.Join(tmpDir, spec.Name)
	outDir := filepath.Join(tmpDir, "out")
	if err := os.MkdirAll(projDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var refXML strings.Builder
	if len(spec.Refs) > 0 {
		refNames := make([]string, 0, len(spec.Refs))
		for name := range spec.Refs {
			refNames = append(refNames, name)
		}
		slices.Sort(refNames)
		refXML.WriteString("  <ItemGroup>\n")
		for _, name := range refNames {
			if err := os.WriteFile(filepath.Join(projDir, name), spec.Refs[name], 0o600); err != nil {
				t.Fatal(err)
			}
			simple := strings.TrimSuffix(name, ".dll")
			fmt.Fprintf(&refXML, "    <Reference Include=%q><HintPath>%s</HintPath></Reference>\n", simple, name)
		}
		refXML.WriteString("  </ItemGroup>\n")
	}
	if spec.PadBytes > 0 {
		pad := make([]byte, spec.PadBytes)
		_, _ = rand.Read(pad)
		if err := os.WriteFile(filepath.Join(projDir, "pad.bin"), pad, 0o600); err != nil {
			t.Fatal(err)
		}
		refXML.WriteString("  <ItemGroup><EmbeddedResource Include=\"pad.bin\" /></ItemGroup>\n")
	}
	outputType := "<OutputType>Library</OutputType>"
	if spec.IsExe {
		outputType = "<OutputType>Exe</OutputType>"
	}
	csproj := fmt.Sprintf(`<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <TargetFramework>%s</TargetFramework>
    <AssemblyName>%s</AssemblyName>
    %s
    <ImplicitUsings>disable</ImplicitUsings>
    <Nullable>disable</Nullable>
  </PropertyGroup>
%s</Project>
`, targetFramework, spec.Name, outputType, refXML.String())
	if err := os.WriteFile(filepath.Join(projDir, spec.Name+".csproj"), []byte(csproj), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projDir, spec.Name+".cs"), []byte(spec.Source), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(dotnetBin, "build", projDir, "-c", "Release", "-o", outDir, "--nologo", "-v", "quiet")
	cmd.Env = append(os.Environ(), "DOTNET_CLI_TELEMETRY_OPTOUT=1", "DOTNET_NOLOGO=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("dotnet build %s failed: %v\n%s", spec.Name, err, string(out))
	}
	dllBytes, err := os.ReadFile(filepath.Join(outDir, spec.Name+".dll"))
	if err != nil {
		t.Fatalf("read built %s.dll: %v", spec.Name, err)
	}
	return dllBytes
}
