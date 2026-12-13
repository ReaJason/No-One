package scriptgen

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"noone/internal/nnep"
)

func splitGeneratedJSP(content string) (decls, body string, err error) {
	declStart := strings.Index(content, "<%!")
	if declStart < 0 {
		return "", "", fmt.Errorf("missing <%%! declaration block")
	}
	declEnd := strings.Index(content[declStart+3:], "%>")
	if declEnd < 0 {
		return "", "", fmt.Errorf("unterminated <%%! declaration block")
	}
	decls = content[declStart+3 : declStart+3+declEnd]
	rest := content[declStart+3+declEnd+2:]
	bodyStart := strings.Index(rest, "<%")
	if bodyStart < 0 {
		return "", "", fmt.Errorf("missing <%% scriptlet block")
	}
	bodyEnd := strings.LastIndex(rest, "%>")
	if bodyEnd < bodyStart+2 {
		return "", "", fmt.Errorf("unterminated <%% scriptlet block")
	}
	body = rest[bodyStart+2 : bodyEnd]
	return decls, body, nil
}

func TestJavaJSPRealRuntimeEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping javac/java runtime test in -short mode")
	}
	javacBin, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("javac not installed")
	}
	javaBin, err := exec.LookPath("java")
	if err != nil {
		t.Skip("java not installed")
	}

	pskHex := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	pskBytes, _ := hex.DecodeString(pskHex)
	keys, err := nnep.DeriveKeys(pskBytes)
	if err != nil {
		t.Fatal(err)
	}

	profiles := append(nnep.BuiltinTrafficProfiles(), customHexEnvelopeProfile(t))
	tmpDir := t.TempDir()

	writeFile := func(rel, content string) string {
		full := filepath.Join(tmpDir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return full
	}

	// Minimal Servlet/JSP API definitions sufficient to compile and execute the real generated noone.jsp.
	var javaFiles []string
	servletFiles := map[string]string{
		"jspapi/HttpServletRequest.java": `package jspapi;
import java.io.IOException;
import java.io.InputStream;
import java.util.Enumeration;
public interface HttpServletRequest {
    String getMethod();
    String getContentType();
    long getContentLengthLong();
    String getHeader(String name);
    Enumeration<String> getHeaders(String name);
    String getQueryString();
    String getRequestURI();
    InputStream getInputStream() throws IOException;
}
`,
		"jspapi/HttpServletResponse.java": `package jspapi;
import java.io.IOException;
import java.io.OutputStream;
public interface HttpServletResponse {
    void setStatus(int sc);
    void setHeader(String name, String value);
    void addHeader(String name, String value);
    void setContentType(String type);
    void setContentLength(int len);
    void resetBuffer();
    OutputStream getOutputStream() throws IOException;
}
`,
		"jspapi/ServletContext.java": `package jspapi;
public interface ServletContext {
    Object getAttribute(String name);
    void setAttribute(String name, Object value);
    void log(String msg, Throwable t);
}
`,
		"jspapi/JspWriter.java": `package jspapi;
import java.io.IOException;
public interface JspWriter {
    void clearBuffer() throws IOException;
    void print(String s) throws IOException;
}
`,
		"jspapi/JspPage.java": `package jspapi;
public interface JspPage {
    void service(HttpServletRequest request, HttpServletResponse response, ServletContext application, JspWriter out) throws Exception;
}
`,
	}
	for rel, code := range servletFiles {
		javaFiles = append(javaFiles, writeFile(rel, code))
	}

	// Emit real generated noone.jsp scriptlets into isolated JSP page classes p0..pN.
	var pageInitLines strings.Builder
	for i, tp := range profiles {
		gen, err := GenerateWithTrafficProfile("java", "jsp", pskHex, &tp)
		if err != nil {
			t.Fatalf("GenerateWithTrafficProfile(java/jsp, %s): %v", tp.ID, err)
		}
		decls, body, err := splitGeneratedJSP(gen.Content)
		if err != nil {
			t.Fatalf("splitGeneratedJSP(%s): %v", tp.ID, err)
		}
		src := fmt.Sprintf(`package p%d;
import java.io.*;
import java.util.*;
import jspapi.*;
public class NoOneJsp implements JspPage {
%s
    @Override
    public void service(HttpServletRequest request, HttpServletResponse response, ServletContext application, JspWriter out) throws Exception {
%s
    }
}
`, i, decls, body)
		javaFiles = append(javaFiles, writeFile(fmt.Sprintf("p%d/NoOneJsp.java", i), src))
		fmt.Fprintf(&pageInitLines, "        pages.put(\"/p%d\", new p%d.NoOneJsp());\n", i, i)
	}

	harnessSrc := fmt.Sprintf(`import com.sun.net.httpserver.*;
import jspapi.*;
import java.io.*;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.util.*;
import java.util.concurrent.ConcurrentHashMap;

public class JspHarness {
    static class BridgeRequest implements HttpServletRequest {
        private final HttpExchange ex;
        BridgeRequest(HttpExchange ex) { this.ex = ex; }
        @Override public String getMethod() { return ex.getRequestMethod(); }
        @Override public String getContentType() { return ex.getRequestHeaders().getFirst("Content-Type"); }
        @Override public long getContentLengthLong() {
            String cl = ex.getRequestHeaders().getFirst("Content-Length");
            if (cl == null) return -1L;
            try { return Long.parseLong(cl.trim()); } catch (Exception e) { return -1L; }
        }
        @Override public String getHeader(String name) { return ex.getRequestHeaders().getFirst(name); }
        @Override public Enumeration<String> getHeaders(String name) {
            List<String> vals = ex.getRequestHeaders().get(name);
            return vals == null ? Collections.emptyEnumeration() : Collections.enumeration(vals);
        }
        @Override public String getQueryString() { return ex.getRequestURI().getRawQuery(); }
        @Override public String getRequestURI() { return ex.getRequestURI().getRawPath(); }
        @Override public InputStream getInputStream() { return ex.getRequestBody(); }
    }

    static class BridgeResponse implements HttpServletResponse, JspWriter {
        private final HttpExchange ex;
        private int status = 200;
        private final ByteArrayOutputStream buf = new ByteArrayOutputStream();
        BridgeResponse(HttpExchange ex) { this.ex = ex; }
        @Override public void setStatus(int sc) { this.status = sc; }
        @Override public void setHeader(String name, String value) { ex.getResponseHeaders().set(name, value); }
        @Override public void addHeader(String name, String value) { ex.getResponseHeaders().add(name, value); }
        @Override public void setContentType(String type) { ex.getResponseHeaders().set("Content-Type", type); }
        @Override public void setContentLength(int len) {}
        @Override public void resetBuffer() { buf.reset(); }
        @Override public void clearBuffer() { buf.reset(); }
        @Override public void print(String s) throws IOException {
            if (s != null) buf.write(s.getBytes(StandardCharsets.UTF_8));
        }
        @Override public OutputStream getOutputStream() { return buf; }
        void commit() throws IOException {
            byte[] out = buf.toByteArray();
            ex.sendResponseHeaders(status, out.length == 0 ? -1 : out.length);
            if (out.length > 0) {
                try (OutputStream os = ex.getResponseBody()) { os.write(out); }
            }
            ex.close();
        }
    }

    public static void main(String[] args) throws Exception {
        final Map<String, JspPage> pages = new HashMap<String, JspPage>();
%s
        final Map<String, Object> attrs = new ConcurrentHashMap<String, Object>();
        final ServletContext appCtx = new ServletContext() {
            @Override public Object getAttribute(String name) { return attrs.get(name); }
            @Override public void setAttribute(String name, Object value) { attrs.put(name, value); }
            @Override public void log(String msg, Throwable t) {
                System.err.println(msg);
                if (t != null) t.printStackTrace(System.err);
            }
        };
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext("/", new HttpHandler() {
            @Override
            public void handle(HttpExchange ex) throws IOException {
                String path = ex.getRequestURI().getRawPath();
                JspPage page = pages.get(path);
                if (page == null) {
                    ex.sendResponseHeaders(404, -1);
                    ex.close();
                    return;
                }
                BridgeRequest req = new BridgeRequest(ex);
                BridgeResponse resp = new BridgeResponse(ex);
                try {
                    page.service(req, resp, appCtx, resp);
                } catch (Exception e) {
                    e.printStackTrace(System.err);
                    resp.setStatus(500);
                }
                resp.commit();
            }
        });
        server.setExecutor(java.util.concurrent.Executors.newCachedThreadPool());
        server.start();
        System.out.println("READY:" + server.getAddress().getPort());
        System.out.flush();
    }
}
`, pageInitLines.String())

	javaFiles = append(javaFiles, writeFile("JspHarness.java", harnessSrc))

	javacArgs := append([]string{"-d", tmpDir}, javaFiles...)
	if out, err := exec.Command(javacBin, javacArgs...).CombinedOutput(); err != nil {
		t.Fatalf("javac failed: %v\n%s", err, out)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, javaBin, "-Xmx256m", "-cp", tmpDir, "JspHarness")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start JspHarness: %v", err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()

	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "READY:") {
		t.Fatalf("JspHarness failed to start: line=%q err=%v stderr=%s", line, err, stderr.String())
	}
	port := strings.TrimSpace(strings.TrimPrefix(line, "READY:"))

	// 1. Ping round-trip for all built-in presets + custom hex profile
	jsonIdx := -1
	hexIdx := -1
	for i, tp := range profiles {
		if tp.ID == "nnep-json-api-v1" {
			jsonIdx = i
		}
		if tp.ID == "custom-hex-envelope-v1" {
			hexIdx = i
		}
		t.Run("ping_"+tp.ID, func(t *testing.T) {
			ep := fmt.Sprintf("http://127.0.0.1:%s/p%d", port, i)
			rt, err := nnep.Ping(ctx, keys, nnep.HTTPTransportOptions{
				Endpoint:       ep,
				TrafficProfile: &tp,
				Timeout:        10 * time.Second,
			})
			if err != nil {
				t.Fatalf("Java JSP Ping(%s) failed: %v (stderr=%s)", tp.ID, err, stderr.String())
			}
			if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(rt)), "java ") {
				t.Fatalf("unexpected Java runtime string %q", rt)
			}
		})
	}

	// 2. 4.5 MiB encoding expansion echo round-trip under base64url (JSON) and hex
	largeData := deterministicPayload(4*1024*1024 + 512*1024)
	for _, idx := range []int{jsonIdx, hexIdx} {
		tp := profiles[idx]
		t.Run("large_echo_"+tp.ID, func(t *testing.T) {
			ep := fmt.Sprintf("http://127.0.0.1:%s/p%d", port, idx)
			if err := roundTripEchoFrame(ctx, keys, ep, tp, largeData); err != nil {
				t.Fatalf("Java JSP 4.5 MiB echo (%s) failed: %v (stderr=%s)", tp.ID, err, stderr.String())
			}
		})
	}

	// 3. Unauthenticated request returns the configured decoy fallback response
	jsonEP := fmt.Sprintf("http://127.0.0.1:%s/p%d", port, jsonIdx)
	decoyResp, err := http.Get(jsonEP)
	if err != nil {
		t.Fatalf("fallback GET: %v", err)
	}
	decoyBody, _ := io.ReadAll(decoyResp.Body)
	_ = decoyResp.Body.Close()
	if decoyResp.StatusCode != profiles[jsonIdx].Response.FallbackStatus {
		t.Fatalf("fallback status = %d, want %d", decoyResp.StatusCode, profiles[jsonIdx].Response.FallbackStatus)
	}
	if string(decoyBody) != profiles[jsonIdx].Response.FallbackBody {
		t.Fatalf("fallback body = %q, want %q", string(decoyBody), profiles[jsonIdx].Response.FallbackBody)
	}
}

func TestDotNetAspNetCoreRealRuntimeEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping dotnet build runtime test in -short mode")
	}
	dotnetBin, err := exec.LookPath("dotnet")
	if err != nil {
		t.Skip("dotnet not installed")
	}

	pskHex := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	pskBytes, _ := hex.DecodeString(pskHex)
	keys, err := nnep.DeriveKeys(pskBytes)
	if err != nil {
		t.Fatal(err)
	}

	profiles := append(nnep.BuiltinTrafficProfiles(), customHexEnvelopeProfile(t))
	tmpDir := t.TempDir()

	csproj := `<Project Sdk="Microsoft.NET.Sdk.Web">
  <PropertyGroup>
    <TargetFramework>net8.0</TargetFramework>
    <ImplicitUsings>disable</ImplicitUsings>
    <Nullable>disable</Nullable>
  </PropertyGroup>
</Project>
`
	if err := os.WriteFile(filepath.Join(tmpDir, "Harness.csproj"), []byte(csproj), 0o600); err != nil {
		t.Fatal(err)
	}

	// Emit real generated NoOneMiddleware.cs for every profile in isolated namespaces.
	var branchCode strings.Builder
	for i, tp := range profiles {
		gen, err := GenerateWithTrafficProfile("dotnet", "aspnet-core", pskHex, &tp)
		if err != nil {
			t.Fatalf("GenerateWithTrafficProfile(dotnet/aspnet-core, %s): %v", tp.ID, err)
		}
		isolated := strings.Replace(gen.Content, "namespace NoOne.Management", fmt.Sprintf("namespace NoOne.Management.P%d", i), 1)
		if err := os.WriteFile(filepath.Join(tmpDir, fmt.Sprintf("NoOneMiddleware%d.cs", i)), []byte(isolated), 0o600); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&branchCode, `app.Map("/p%d", branch => {
    NoOne.Management.P%d.NoOneManagementExtensions.UseNoOneManagement(branch);
    branch.Run(DownstreamHandler);
});
`, i, i)
	}

	programCS := fmt.Sprintf(`using System;
using System.IO;
using System.Linq;
using System.Text;
using System.Threading.Tasks;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Hosting;
using Microsoft.AspNetCore.Hosting.Server;
using Microsoft.AspNetCore.Hosting.Server.Features;
using Microsoft.AspNetCore.Http;
using Microsoft.Extensions.DependencyInjection;
using Microsoft.Extensions.Hosting;
using Microsoft.Extensions.Logging;

var builder = WebApplication.CreateBuilder(args);
builder.Logging.ClearProviders();
builder.WebHost.UseUrls("http://127.0.0.1:0");
builder.WebHost.ConfigureKestrel(k => { k.Limits.MaxRequestBodySize = 32 * 1024 * 1024; });

var app = builder.Build();

static async Task DownstreamHandler(HttpContext ctx)
{
    using var ms = new MemoryStream();
    await ctx.Request.Body.CopyToAsync(ms);
    byte[] body = ms.ToArray();
    ctx.Response.StatusCode = 200;
    ctx.Response.ContentType = "text/plain";
    ctx.Response.Headers["X-Downstream"] = "reached";
    string text = body.Length <= 256
        ? "downstream:" + ctx.Request.Method + ":" + Encoding.UTF8.GetString(body)
        : "downstream-len=" + body.Length;
    await ctx.Response.WriteAsync(text);
}

%s

await app.StartAsync();
var server = app.Services.GetRequiredService<IServer>();
var addr = server.Features.Get<IServerAddressesFeature>().Addresses.First();
Console.WriteLine("READY:" + addr);
Console.Out.Flush();
await app.WaitForShutdownAsync();
`, branchCode.String())

	if err := os.WriteFile(filepath.Join(tmpDir, "Program.cs"), []byte(programCS), 0o600); err != nil {
		t.Fatal(err)
	}

	// Build once explicitly, then launch the compiled DLL directly so Process.Kill terminates Kestrel cleanly.
	buildOut, err := exec.Command(dotnetBin, "build", "--nologo", filepath.Join(tmpDir, "Harness.csproj")).CombinedOutput()
	if err != nil {
		t.Fatalf("dotnet build failed: %v\n%s", err, buildOut)
	}
	dllPath := filepath.Join(tmpDir, "bin", "Debug", "net8.0", "Harness.dll")

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, dotnetBin, dllPath)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start dotnet Kestrel harness: %v", err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()

	reader := bufio.NewReader(stdout)
	var baseURL string
	for {
		line, rerr := reader.ReadString('\n')
		if rerr != nil {
			t.Fatalf("dotnet harness failed to become ready: err=%v stderr=%s", rerr, stderr.String())
		}
		if strings.HasPrefix(line, "READY:") {
			baseURL = strings.TrimSpace(strings.TrimPrefix(line, "READY:"))
			break
		}
	}

	jsonIdx := -1
	hexIdx := -1
	for i, tp := range profiles {
		if tp.ID == "nnep-json-api-v1" {
			jsonIdx = i
		}
		if tp.ID == "custom-hex-envelope-v1" {
			hexIdx = i
		}
		t.Run("ping_"+tp.ID, func(t *testing.T) {
			ep := fmt.Sprintf("%s/p%d", baseURL, i)
			rt, err := nnep.Ping(ctx, keys, nnep.HTTPTransportOptions{
				Endpoint:       ep,
				TrafficProfile: &tp,
				Timeout:        10 * time.Second,
			})
			if err != nil {
				t.Fatalf("ASP.NET Core Ping(%s) failed: %v (stderr=%s)", tp.ID, err, stderr.String())
			}
			if !strings.Contains(strings.ToLower(rt), "dotnet") && !strings.Contains(strings.ToLower(rt), ".net") {
				t.Fatalf("unexpected dotnet runtime string %q", rt)
			}
		})
	}

	// 4.5 MiB encoding expansion echo under base64url (JSON) and hex
	largeData := deterministicPayload(4*1024*1024 + 512*1024)
	for _, idx := range []int{jsonIdx, hexIdx} {
		tp := profiles[idx]
		t.Run("large_echo_"+tp.ID, func(t *testing.T) {
			ep := fmt.Sprintf("%s/p%d", baseURL, idx)
			if err := roundTripEchoFrame(ctx, keys, ep, tp, largeData); err != nil {
				t.Fatalf("ASP.NET Core 4.5 MiB echo (%s) failed: %v (stderr=%s)", tp.ID, err, stderr.String())
			}
		})
	}

	// Zero-intrusion passthrough: normal business POST, decoy POST, and malformed percent-encoding query (?bad=%ZZ)
	jsonEP := fmt.Sprintf("%s/p%d", baseURL, jsonIdx)
	bizBody := `{"normal":"dotnet-business"}`
	bizResp, err := http.Post(jsonEP+"?bad=%ZZ&good=1", "application/json", strings.NewReader(bizBody))
	if err != nil {
		t.Fatalf("dotnet business POST: %v", err)
	}
	gotBiz, _ := io.ReadAll(bizResp.Body)
	_ = bizResp.Body.Close()
	if bizResp.StatusCode != http.StatusOK || bizResp.Header.Get("X-Downstream") != "reached" || string(gotBiz) != "downstream:POST:"+bizBody {
		t.Fatalf("dotnet business/malformed-query passthrough broken: status=%d hdr=%q body=%q", bizResp.StatusCode, bizResp.Header.Get("X-Downstream"), string(gotBiz))
	}

	decoyBody := `{"meta":{"ts":"1","reqId":"2"},"data":"not-a-valid-frame"}`
	decoyReq, _ := http.NewRequest(http.MethodPost, jsonEP, strings.NewReader(decoyBody))
	decoyReq.Header.Set("Content-Type", "application/json")
	decoyReq.Header.Set("X-Api-Channel", "sync")
	decoyResp, err := http.DefaultClient.Do(decoyReq)
	if err != nil {
		t.Fatalf("dotnet decoy POST: %v", err)
	}
	gotDecoy, _ := io.ReadAll(decoyResp.Body)
	_ = decoyResp.Body.Close()
	if decoyResp.StatusCode != http.StatusOK || decoyResp.Header.Get("X-Downstream") != "reached" || string(gotDecoy) != "downstream:POST:"+decoyBody {
		t.Fatalf("dotnet decoy replay broken: status=%d hdr=%q body=%q", decoyResp.StatusCode, decoyResp.Header.Get("X-Downstream"), string(gotDecoy))
	}
}

func TestJavaTrafficHelpersCompileAndEdgeCases(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping javac helper test in -short mode")
	}
	javacBin, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("javac not installed")
	}
	javaBin, err := exec.LookPath("java")
	if err != nil {
		t.Skip("java not installed")
	}

	tmpDir := t.TempDir()
	javaSrc := fmt.Sprintf(`import java.util.*;
import java.nio.charset.StandardCharsets;

public class TrafficHelperCheck {
%s

    public static void main(String[] args) throws Exception {
        // 1. Multipart filename="file" must NOT falsely match name="file"
        String mp = "--bnd123\r\n"
            + "Content-Disposition: form-data; name=\"other\"; filename=\"file\"\r\n\r\n"
            + "WRONG_PART\r\n"
            + "--bnd123\r\n"
            + "Content-Disposition: form-data; name=\"file\"; filename=\"blob.bin\"\r\n\r\n"
            + "RIGHT_PART\r\n"
            + "--bnd123--\r\n";
        byte[] extracted = nnExtractMultipart(mp.getBytes(StandardCharsets.UTF_8), "multipart/form-data; boundary=bnd123", "file");
        if (extracted == null || !"RIGHT_PART".equals(new String(extracted, StandardCharsets.UTF_8))) {
            throw new AssertionError("multipart mismatch: " + (extracted == null ? "null" : new String(extracted, StandardCharsets.UTF_8)));
        }

        // 2. Multi-value cookies preserve order and all values
        Map<String, List<String>> cookies = nnParseCookies("route=a; other=1; route=b");
        List<String> routes = cookies.get("route");
        if (routes == null || routes.size() != 2 || !"a".equals(routes.get(0)) || !"b".equals(routes.get(1))) {
            throw new AssertionError("cookie parse failed: " + routes);
        }

        // 3. Base64URL unpadded round-trip and strict rejection of standard '+'/'/'
        byte[] raw = new byte[]{0, (byte) 0xfb, (byte) 0xff, 42};
        byte[] enc = nnEncodeBytes(raw, "base64url");
        String encStr = new String(enc, StandardCharsets.UTF_8);
        if (encStr.contains("=") || encStr.contains("+") || encStr.contains("/")) {
            throw new AssertionError("invalid base64url encoding: " + encStr);
        }
        byte[] dec = nnDecodeBytes(enc, "base64url");
        if (!Arrays.equals(raw, dec)) {
            throw new AssertionError("base64url round-trip mismatch");
        }
        if (nnDecodeBytes("ab+c".getBytes(StandardCharsets.UTF_8), "base64url") != null) {
            throw new AssertionError("base64url accepted '+'");
        }
        System.out.println("JAVA_OK");
    }
}
`, javaTrafficHelperMethods())

	srcPath := filepath.Join(tmpDir, "TrafficHelperCheck.java")
	if err := os.WriteFile(srcPath, []byte(javaSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(javacBin, srcPath).CombinedOutput(); err != nil {
		t.Fatalf("javac failed: %v\n%s", err, out)
	}
	out, err := exec.Command(javaBin, "-cp", tmpDir, "TrafficHelperCheck").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "JAVA_OK") {
		t.Fatalf("java check failed: err=%v out=%s", err, out)
	}
}

func TestDotNetTrafficHelpersCompileAndEdgeCases(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping dotnet helper test in -short mode")
	}
	dotnetBin, err := exec.LookPath("dotnet")
	if err != nil {
		t.Skip("dotnet not installed")
	}

	tmpDir := t.TempDir()
	csproj := `<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <OutputType>Exe</OutputType>
    <TargetFramework>net8.0</TargetFramework>
    <ImplicitUsings>disable</ImplicitUsings>
    <Nullable>disable</Nullable>
  </PropertyGroup>
</Project>
`
	program := fmt.Sprintf(`using System;
using System.Collections.Generic;
using System.Text;

public class Program
{
%s

    public static void Main()
    {
        // 1. Malformed percent-encoding must NOT throw UriFormatException
        var q = ParseQuery("?bad=%%ZZ&good=hello+world");
        if (!q.ContainsKey("good") || q["good"][0] != "hello world")
            throw new Exception("ParseQuery failed on mixed malformed query");

        // 2. Multipart filename="file" must NOT falsely match name="file"
        string mp = "--bnd123\r\n"
            + "Content-Disposition: form-data; name=\"other\"; filename=\"file\"\r\n\r\n"
            + "WRONG_PART\r\n"
            + "--bnd123\r\n"
            + "Content-Disposition: form-data; name=\"file\"; filename=\"blob.bin\"\r\n\r\n"
            + "RIGHT_PART\r\n"
            + "--bnd123--\r\n";
        byte[] extracted = ExtractMultipart(Encoding.UTF8.GetBytes(mp), "multipart/form-data; boundary=bnd123", "file");
        if (extracted == null || Encoding.UTF8.GetString(extracted) != "RIGHT_PART")
            throw new Exception("ExtractMultipart mismatch");

        // 3. Base64URL unpadded round-trip & strict rejection of '+'/'/'
        byte[] raw = new byte[] { 0, 0xfb, 0xff, 42 };
        byte[] enc = EncodeBytes(raw, "base64url");
        string encStr = Encoding.UTF8.GetString(enc);
        if (encStr.Contains("=") || encStr.Contains("+") || encStr.Contains("/"))
            throw new Exception("invalid base64url: " + encStr);
        byte[] dec = DecodeBytes(enc, "base64url");
        if (dec == null || dec.Length != raw.Length)
            throw new Exception("base64url decode failed");
        for (int i = 0; i < raw.Length; i++) if (dec[i] != raw[i]) throw new Exception("byte mismatch");
        if (DecodeBytes(Encoding.UTF8.GetBytes("ab+c"), "base64url") != null)
            throw new Exception("base64url accepted '+'");

        // 4. Multi-value cookies
        var cookies = ParseCookies("route=a; route=b");
        if (!cookies.ContainsKey("route") || cookies["route"].Count != 2 || cookies["route"][0] != "a" || cookies["route"][1] != "b")
            throw new Exception("ParseCookies failed");

        Console.WriteLine("DOTNET_OK");
    }
}
`, csharpTrafficHelpers())

	if err := os.WriteFile(filepath.Join(tmpDir, "Check.csproj"), []byte(csproj), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "Program.cs"), []byte(program), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(dotnetBin, "run", "--project", filepath.Join(tmpDir, "Check.csproj"))
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "DOTNET_OK") {
		t.Fatalf("dotnet check failed: err=%v\n%s", err, out)
	}
}
