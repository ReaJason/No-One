package scriptgen

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"noone/internal/builder/hooks"
	"noone/internal/comm/envelope"
	"noone/internal/comm/handshake"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/comm/traffic"
	"noone/internal/javaclass"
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

func splitGeneratedJSPX(content string) (decls, body string, err error) {
	type jspxRoot struct {
		XMLName     xml.Name `xml:"http://java.sun.com/JSP/Page root"`
		Version     string   `xml:"version,attr"`
		Declaration string   `xml:"http://java.sun.com/JSP/Page declaration"`
		Scriptlet   string   `xml:"http://java.sun.com/JSP/Page scriptlet"`
	}
	var root jspxRoot
	dec := xml.NewDecoder(strings.NewReader(content))
	dec.Strict = true
	if err := dec.Decode(&root); err != nil {
		return "", "", fmt.Errorf("parse jspx xml: %w", err)
	}
	if root.Version != "2.0" {
		return "", "", fmt.Errorf("jspx version = %q, want 2.0", root.Version)
	}
	if strings.TrimSpace(root.Declaration) == "" || strings.TrimSpace(root.Scriptlet) == "" {
		return "", "", fmt.Errorf("jspx missing declaration or scriptlet block")
	}
	return root.Declaration, root.Scriptlet, nil
}

func customCDATAEnvelopeProfile(t *testing.T) traffic.TrafficProfile {
	t.Helper()
	tp := traffic.TrafficProfile{
		ID:   "custom-jspx-cdata-v1",
		Name: "Custom XML CDATA Envelope",
		Request: traffic.RequestSpec{
			Method:      http.MethodPost,
			ContentType: "application/xml",
			Carrier:     traffic.CarrierSpec{Type: traffic.CarrierTemplate, Template: "<req><![CDATA[hdr]]>]]>{{payload}}]]><![CDATA[ftr]]></req>"},
			Encoding:    traffic.EncodingBase64,
			Headers:     map[string]string{"X-Xml-Tag": "alpha]]>beta"},
			Match:       []traffic.MatchRule{{Location: "header", Name: "X-Xml-Tag", Op: "exact", Value: "alpha]]>beta"}},
		},
		Response: traffic.ResponseSpec{
			StatusCode:          http.StatusOK,
			ContentType:         "application/xml",
			Carrier:             traffic.CarrierSpec{Type: traffic.CarrierTemplate, Template: "<res>]]>{{payload}}]]]></res>"},
			Encoding:            traffic.EncodingBase64,
			FallbackStatus:      http.StatusNotFound,
			FallbackContentType: "application/xml",
			FallbackBody:        "<err><![CDATA[missing]]>]]>]</err>",
		},
	}
	withHash, err := tp.WithHash()
	if err != nil {
		t.Fatalf("customCDATAEnvelopeProfile.WithHash: %v", err)
	}
	return withHash
}

func TestJavaJSPRealRuntimeEndToEnd(t *testing.T) {
	testJavaPageRealRuntime(t, "jsp", splitGeneratedJSP, false, false)
}

func TestJavaJSPXRealRuntimeEndToEnd(t *testing.T) {
	testJavaPageRealRuntime(t, "jspx", splitGeneratedJSPX, false, false)
}

func TestJavaJSPStagedBridgeRealRuntime(t *testing.T) {
	for _, jakarta := range []bool{false, true} {
		t.Run(fmt.Sprintf("jakarta_%t", jakarta), func(t *testing.T) {
			testJavaPageRealRuntime(t, "jsp", splitGeneratedJSP, true, jakarta)
		})
	}
}

func TestJavaJSPXStagedBridgeRealRuntime(t *testing.T) {
	for _, jakarta := range []bool{false, true} {
		t.Run(fmt.Sprintf("jakarta_%t", jakarta), func(t *testing.T) {
			testJavaPageRealRuntime(t, "jspx", splitGeneratedJSPX, true, jakarta)
		})
	}
}

func testJavaPageRealRuntime(t *testing.T, pageProfile string, splitPage func(string) (string, string, error), staged, jakarta bool) {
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
	_, keys := runtimeTestIdentity(t, pskHex)

	profiles := append(traffic.BuiltinTrafficProfiles(), customHexEnvelopeProfile(t))
	if pageProfile == "jspx" {
		profiles = append(profiles, customCDATAEnvelopeProfile(t))
	}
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
    int getContentLength();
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
    void removeAttribute(String name);
    void log(String msg, Throwable t);
}
`,
		"jakarta/servlet/http/HttpServletRequest.java": `package jakarta.servlet.http;
public interface HttpServletRequest extends jspapi.HttpServletRequest {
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

	// Emit real generated noone.jsp / noone.jspx scriptlets into isolated JSP page classes p0..pN.
	var pageInitLines strings.Builder
	for i, tp := range profiles {
		gen, err := GenerateWithTrafficProfile("java", pageProfile, pskHex, &tp)
		if err != nil {
			t.Fatalf("GenerateWithTrafficProfile(java/%s, %s): %v", pageProfile, tp.ID, err)
		}
		decls, body, err := splitPage(gen.Content)
		if err != nil {
			t.Fatalf("splitPage(%s/%s): %v", pageProfile, tp.ID, err)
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
import java.nio.file.Files;
import java.nio.charset.StandardCharsets;
import java.lang.reflect.Method;
import java.lang.reflect.Field;
import java.util.*;
import java.util.concurrent.ConcurrentHashMap;

public class JspHarness {
    static class BridgeRequest implements HttpServletRequest {
        private final HttpExchange ex;
        BridgeRequest(HttpExchange ex) { this.ex = ex; }
        @Override public String getMethod() { return ex.getRequestMethod(); }
        @Override public String getContentType() { return ex.getRequestHeaders().getFirst("Content-Type"); }
        @Override public int getContentLength() {
            String cl = ex.getRequestHeaders().getFirst("Content-Length");
            if (cl == null) return -1;
            try { return Integer.parseInt(cl.trim()); } catch (Exception e) { return -1; }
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

    static class JakartaBridgeRequest extends BridgeRequest implements jakarta.servlet.http.HttpServletRequest {
        JakartaBridgeRequest(HttpExchange ex) { super(ex); }
    }

    static class BridgeResponse implements HttpServletResponse, JspWriter {
        private final HttpExchange ex;
        private int status = 200;
        private int contentLength = -1;
        private final ByteArrayOutputStream buf = new ByteArrayOutputStream();
        private final OutputStream output = new BridgeOutputStream();
        private OutputStream streaming;
        BridgeResponse(HttpExchange ex) { this.ex = ex; }
        @Override public void setStatus(int sc) { this.status = sc; }
        @Override public void setHeader(String name, String value) { ex.getResponseHeaders().set(name, value); }
        @Override public void addHeader(String name, String value) { ex.getResponseHeaders().add(name, value); }
        @Override public void setContentType(String type) { ex.getResponseHeaders().set("Content-Type", type); }
        @Override public void setContentLength(int len) { this.contentLength = len; }
        @Override public void resetBuffer() { if (streaming == null) buf.reset(); }
        @Override public void clearBuffer() { if (streaming == null) buf.reset(); }
        @Override public void print(String s) throws IOException {
            if (s != null) buf.write(s.getBytes(StandardCharsets.UTF_8));
        }
        @Override public OutputStream getOutputStream() { return output; }
        private void startStreaming() throws IOException {
            if (streaming != null) return;
            ex.sendResponseHeaders(status, contentLength >= 0 ? contentLength : 0);
            streaming = ex.getResponseBody();
            if (buf.size() > 0) streaming.write(buf.toByteArray());
            buf.reset();
        }
        private class BridgeOutputStream extends OutputStream {
            @Override public void write(int value) throws IOException {
                startStreaming();
                streaming.write(value);
            }
            @Override public void write(byte[] value, int offset, int length) throws IOException {
                startStreaming();
                streaming.write(value, offset, length);
            }
            @Override public void flush() throws IOException {
                startStreaming();
                streaming.flush();
            }
        }
        void commit() throws IOException {
            if (streaming != null) {
                streaming.close();
                ex.close();
                return;
            }
            byte[] out = buf.toByteArray();
            ex.sendResponseHeaders(status, out.length == 0 ? -1 : out.length);
            if (out.length > 0) {
                try (OutputStream os = ex.getResponseBody()) { os.write(out); }
            }
            ex.close();
        }
    }

    static Object staticField(JspPage page, String name) throws Exception {
        Field field = page.getClass().getDeclaredField(name);
        field.setAccessible(true);
        return field.get(null);
    }

    static void installBridge(JspPage page) throws Exception {
        Object connector = staticField(page, "nnConnector");
        if (connector == null || staticField(page, "nnStreamBridge") != null) return;
        Field hookField = connector.getClass().getDeclaredField("hostHook");
        hookField.setAccessible(true);
        Object bridgeHook = hookField.get(connector);
        Field flagsField = connector.getClass().getDeclaredField("runtimeFlags");
        flagsField.setAccessible(true);
        int expectedFlags = "1".equals(System.getenv("NOONE_TEST_JAKARTA")) ? 128 : 64;
        if ((flagsField.getInt(connector) & 0xff) != expectedFlags) throw new AssertionError("JSP track mismatch: " + flagsField.getInt(connector));
        byte[] bytecode = Files.readAllBytes(new java.io.File(System.getenv("NOONE_TEST_BRIDGE_PATH")).toPath());
        if (!bridgeHook.equals((Object) new Object[]{"install_bridge", System.getenv("NOONE_TEST_BRIDGE"), bytecode, connector})) throw new AssertionError("bridge installation failed");
    }

    public static void main(String[] args) throws Exception {
        final Map<String, JspPage> pages = new HashMap<String, JspPage>();
%s
        final Map<String, Object> attrs = new ConcurrentHashMap<String, Object>();
        final java.util.concurrent.atomic.AtomicInteger attrReads = new java.util.concurrent.atomic.AtomicInteger();
        final java.util.concurrent.atomic.AtomicInteger attrWrites = new java.util.concurrent.atomic.AtomicInteger();
        final java.util.concurrent.atomic.AtomicInteger attrRemoves = new java.util.concurrent.atomic.AtomicInteger();
        final Set<String> tested = Collections.newSetFromMap(new ConcurrentHashMap<String, Boolean>());
        final java.util.concurrent.atomic.AtomicReference<JspPage> activePage = new java.util.concurrent.atomic.AtomicReference<JspPage>();
        final ServletContext appCtx = new ServletContext() {
            @Override public Object getAttribute(String name) { attrReads.incrementAndGet(); return attrs.get(name); }
            @Override public void setAttribute(String name, Object value) { attrWrites.incrementAndGet(); attrs.put(name, value); }
            @Override public void removeAttribute(String name) { attrRemoves.incrementAndGet(); attrs.remove(name); }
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
                try {
                    if (System.getenv("NOONE_TEST_BRIDGE") != null
                            && ex.getRequestHeaders().getFirst("X-Stream-Test") != null
                            && !tested.contains(path)) {
                        synchronized (tested) {
                            if (!tested.contains(path) && staticField(page, "nnConnector") != null) {
                                installBridge(page);
                                tested.add(path);
                                activePage.set(page);
                            }
                        }
                    }
                } catch (Exception failure) {
                    throw new IOException("bridge installation", failure);
                }
                BridgeRequest req = "1".equals(System.getenv("NOONE_TEST_JAKARTA")) ? new JakartaBridgeRequest(ex) : new BridgeRequest(ex);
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
        server.createContext("/__attrs_empty", new HttpHandler() {
            public void handle(HttpExchange exchange) throws IOException {
                boolean empty = attrs.isEmpty() && attrReads.get() == 0 && attrWrites.get() == 0 && attrRemoves.get() == 0;
                if (!empty) System.err.println("ServletContext attributes polluted: " + attrs.keySet());
                exchange.sendResponseHeaders(empty ? 200 : 500, -1);
                exchange.close();
            }
        });
        if (System.getenv("NOONE_TEST_BRIDGE") != null) {
            server.createContext("/__bridge_verify", new HttpHandler() {
                public void handle(HttpExchange exchange) throws IOException {
                    JspPage page = activePage.get();
                    if (page == null) {
                        for (JspPage candidate : pages.values()) {
                            try {
                                if (staticField(candidate, "nnStreamBridge") != null) { page = candidate; break; }
                            } catch (Exception ignored) { }
                        }
                    }
                    Object installed = null;
                    try { if (page != null) installed = staticField(page, "nnStreamBridge"); } catch (Exception ignored) { }
                    boolean valid = installed != null && installed.getClass().getClassLoader() != JspHarness.class.getClassLoader() && installed.equals((Object) new Object[]{"verify"});
                    exchange.sendResponseHeaders(valid ? 200 : 500, -1);
                    exchange.close();
                }
            });
            server.createContext("/__bridge_uninstall", new HttpHandler() {
                public void handle(HttpExchange exchange) throws IOException {
                    JspPage page = activePage.get();
                    if (page == null) {
                        for (JspPage candidate : pages.values()) {
                            try {
                                if (staticField(candidate, "nnStreamBridge") != null) { page = candidate; break; }
                            } catch (Exception ignored) { }
                        }
                    }
                    if (page == null) {
                        exchange.sendResponseHeaders(500, -1);
                        exchange.close();
                        return;
                    }
                    try {
                        Object connector = staticField(page, "nnConnector");
                        if (connector == null) throw new IllegalStateException("missing connector");
                        Field hookField = connector.getClass().getDeclaredField("hostHook");
                        hookField.setAccessible(true);
                        boolean valid = hookField.get(connector).equals(new Object[]{"uninstall_bridge"})
                                && staticField(page, "nnStreamBridge") == null;
                        exchange.sendResponseHeaders(valid ? 200 : 500, -1);
                    } catch (Exception failure) {
                        exchange.sendResponseHeaders(500, -1);
                    }
                    exchange.close();
                }
            });
        }
        System.out.println("READY:" + server.getAddress().getPort());
        System.out.flush();
    }
}
`, pageInitLines.String())

	javaFiles = append(javaFiles, writeFile("JspHarness.java", harnessSrc))
	if staged {
		bridgeSource := `package fixture;
import java.io.*;
import java.util.*;
import jspapi.*;
public class StagedBridge {
    private Object connector;
    private int handles;
    public boolean equals(Object value) {
        if (!(value instanceof Object[])) return super.equals(value);
        Object[] args = (Object[]) value;
        if (args.length == 0 || !(args[0] instanceof String)) return false;
        if ("init".equals(args[0])) { connector = args[1]; return true; }
        if ("shutdown".equals(args[0])) { connector = null; return true; }
        if ("is_stream".equals(args[0])) {
            return ((HttpServletRequest) args[1]).getHeader("X-Stream-Test") != null;
        }
        if ("handle".equals(args[0])) {
            handles++;
            try {
                HttpServletResponse response = (HttpServletResponse) args[2];
                response.setStatus(299);
                response.setContentType("text/plain");
                byte[] body = "bridge".getBytes("UTF-8");
                response.setContentLength(body.length);
                OutputStream output = response.getOutputStream();
                output.write(body);
                output.flush();
                return true;
            } catch (IOException failed) { return false; }
        }
        if ("verify".equals(args[0])) return handles == 1 && connector != null;
        return false;
    }
}
`
		javaFiles = append(javaFiles, writeFile("fixture/StagedBridge.java", bridgeSource))
	}

	javacArgs := append([]string{"-d", tmpDir}, javaFiles...)
	if out, err := exec.Command(javacBin, javacArgs...).CombinedOutput(); err != nil {
		t.Fatalf("javac failed: %v\n%s", err, out)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, javaBin, "-Xmx256m", "-cp", tmpDir, "JspHarness")
	cmd.Env = os.Environ()
	if staged {
		keyTag := fmt.Sprintf("%x", sha256.Sum256([]byte("noone-key-tag:"+pskHex)))[:12]
		jakartaRequest := "0"
		if jakarta {
			jakartaRequest = "1"
		}
		cmd.Env = append(cmd.Env, "NOONE_TEST_BRIDGE=fixture.StagedBridge", "NOONE_TEST_BRIDGE_PATH="+filepath.Join(tmpDir, "fixture", "StagedBridge.class"), "NOONE_TEST_JAKARTA="+jakartaRequest, "NOONE_TEST_KEY_TAG="+keyTag)
	}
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
	assertNoContextAttrs := func() {
		t.Helper()
		response, err := http.Get(fmt.Sprintf("http://127.0.0.1:%s/__attrs_empty", port))
		if err != nil {
			t.Fatalf("context attributes check: %v", err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusOK {
			t.Fatalf("ServletContext attributes were polluted (stderr=%s)", stderr.String())
		}
	}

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
			rt, err := pingRuntime(ctx, pskHex, ep, tp, 10*time.Second)
			if err != nil {
				t.Fatalf("Java JSP Ping(%s) failed: %v (stderr=%s)", tp.ID, err, stderr.String())
			}
			if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(rt)), "java ") {
				t.Fatalf("unexpected Java runtime string %q", rt)
			}
		})
	}

	// 2. 1 MiB 上限附近 encoding expansion echo round-trip under base64url (JSON) and hex
	largeData := deterministicPayload(envelope.MaxFramePayloadBytes - 4096)
	for _, idx := range []int{jsonIdx, hexIdx} {
		tp := profiles[idx]
		t.Run("large_echo_"+tp.ID, func(t *testing.T) {
			ep := fmt.Sprintf("http://127.0.0.1:%s/p%d", port, idx)
			if err := roundTripEchoFrame(ctx, keys, ep, tp, largeData); err != nil {
				t.Fatalf("Java JSP 1 MiB 上限附近 echo (%s) failed: %v (stderr=%s)", tp.ID, err, stderr.String())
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

	if staged {
		profile := profiles[jsonIdx]
		// Keep bridge assertions independent of JDK-specific HTTP keep-alive timing.
		defaultTransport, ok := http.DefaultTransport.(*http.Transport)
		if !ok {
			t.Fatalf("unexpected default HTTP transport %T", http.DefaultTransport)
		}
		stagedTransport := defaultTransport.Clone()
		stagedTransport.DisableKeepAlives = true
		defer stagedTransport.CloseIdleConnections()
		stagedClient := &http.Client{Transport: stagedTransport}
		endpoint, headers, query := runtimeTestConnection(jsonEP, profile)
		if len(query) > 0 {
			values := make([]string, 0, len(query))
			for key, value := range query {
				values = append(values, key+"="+value)
			}
			endpoint += "?" + strings.Join(values, "&")
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodPut, endpoint, http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		for key, value := range headers {
			request.Header.Set(key, value)
		}
		request.Header.Set("X-Stream-Test", "yes")
		response, err := stagedClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(response.Body)
		response.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != 299 || string(body) != "bridge" {
			t.Fatalf("staged bridge response = %d %q (stderr=%s)", response.StatusCode, body, stderr.String())
		}
		verify, err := stagedClient.Get(fmt.Sprintf("http://127.0.0.1:%s/__bridge_verify", port))
		if err != nil {
			t.Fatal(err)
		}
		verify.Body.Close()
		if verify.StatusCode != http.StatusOK {
			t.Fatalf("staged bridge did not receive stream detection and handle calls: %d (stderr=%s)", verify.StatusCode, stderr.String())
		}
		for _, blocked := range []func(*http.Request){
			func(request *http.Request) { request.Header.Del("X-Api-Channel") },
			func(request *http.Request) { request.Header.Del("X-Stream-Test") },
		} {
			blockedRequest := request.Clone(ctx)
			blocked(blockedRequest)
			blockedResponse, err := stagedClient.Do(blockedRequest)
			if err != nil {
				t.Fatal(err)
			}
			blockedBody, err := io.ReadAll(blockedResponse.Body)
			blockedResponse.Body.Close()
			if err != nil {
				t.Fatal(err)
			}
			if blockedResponse.StatusCode != profile.Response.FallbackStatus || string(blockedBody) != profile.Response.FallbackBody {
				t.Fatalf("blocked staged request = %d %q", blockedResponse.StatusCode, blockedBody)
			}
		}
		uninstall, err := stagedClient.Get(fmt.Sprintf("http://127.0.0.1:%s/__bridge_uninstall", port))
		if err != nil {
			t.Fatal(err)
		}
		uninstall.Body.Close()
		if uninstall.StatusCode != http.StatusOK {
			t.Fatalf("bridge uninstall status = %d", uninstall.StatusCode)
		}
		uninstalledResponse, err := stagedClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		uninstalledBody, err := io.ReadAll(uninstalledResponse.Body)
		uninstalledResponse.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if uninstalledResponse.StatusCode != profile.Response.FallbackStatus || string(uninstalledBody) != profile.Response.FallbackBody {
			t.Fatalf("uninstalled stream response = %d %q", uninstalledResponse.StatusCode, uninstalledBody)
		}
		assertNoContextAttrs()
		return
	}

	t.Run("lightweight_first_packet_rejects_unstaged_duplex", func(t *testing.T) {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, jsonEP, http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("X-NNEP-"+"Duplex", "down")
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != profiles[jsonIdx].Response.FallbackStatus || string(body) != profiles[jsonIdx].Response.FallbackBody {
			t.Fatalf("unstaged duplex response = %d %q", response.StatusCode, body)
		}
	})

	assertNoContextAttrs()
}

func TestJavaJSPStaticStateIsolationDestroyAndHotReplacement(t *testing.T) {
	for _, tc := range []struct {
		name        string
		pageProfile string
		splitPage   func(string) (string, string, error)
	}{
		{"jsp", "jsp", splitGeneratedJSP},
		{"jspx", "jspx", splitGeneratedJSPX},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testJavaPageStateIsolation(t, tc.pageProfile, tc.splitPage)
		})
	}
}

func testJavaPageStateIsolation(t *testing.T, pageProfile string, splitPage func(string) (string, string, error)) {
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
	_, keys := runtimeTestIdentity(t, pskHex)
	profile := traffic.DefaultTrafficProfile()
	generated, err := GenerateWithTrafficProfile("java", pageProfile, pskHex, &profile)
	if err != nil {
		t.Fatalf("GenerateWithTrafficProfile(java/%s): %v", pageProfile, err)
	}
	decls, body, err := splitPage(generated.Content)
	if err != nil {
		t.Fatalf("splitPage(%s): %v", pageProfile, err)
	}

	tmpDir := t.TempDir()
	writeSource := func(rel, content string) string {
		full := filepath.Join(tmpDir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return full
	}
	var javaFiles []string
	for _, i := range []int{0, 1} {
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
		javaFiles = append(javaFiles, writeSource(fmt.Sprintf("p%d/NoOneJsp.java", i), src))
	}
	apiStubs := map[string]string{
		"jspapi/HttpServletRequest.java": `package jspapi;
import java.io.IOException;
import java.io.InputStream;
import java.util.Enumeration;
public interface HttpServletRequest {
    String getMethod();
    String getContentType();
    int getContentLength();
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
    void removeAttribute(String name);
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
	for rel, src := range apiStubs {
		javaFiles = append(javaFiles, writeSource(rel, src))
	}
	javaFiles = append(javaFiles,
		writeSource("ProbeConnector.java", `public class ProbeConnector {
    public int shutdowns;
    public Object hostHook;
    public ProbeConnector(byte[] psk, byte[] siteBaseId, int flags, Object hook) {
        this.hostHook = hook;
    }
    @Override
    public boolean equals(Object value) {
        if (!(value instanceof Object[])) return false;
        Object[] args = (Object[]) value;
        if (args.length > 0 && "shutdown".equals(args[0])) {
            shutdowns++;
            return true;
        }
        return false;
    }
}
`),
		writeSource("ProbeBridge.java", `public class ProbeBridge {
    public int shutdowns;
    public Object connector;
    @Override
    public boolean equals(Object value) {
        if (!(value instanceof Object[])) return false;
        Object[] args = (Object[]) value;
        if (args.length == 0 || !(args[0] instanceof String)) return false;
        if ("init".equals(args[0])) {
            connector = args.length > 1 ? args[1] : null;
            return true;
        }
        if ("shutdown".equals(args[0])) {
            shutdowns++;
            return true;
        }
        return false;
    }
}
`),
		writeSource("StateHarness.java", stateHarnessSource),
	)

	javacArgs := append([]string{"-d", tmpDir}, javaFiles...)
	if output, err := exec.Command(javacBin, javacArgs...).CombinedOutput(); err != nil {
		t.Fatalf("compile state isolation harness: %v\n%s", err, output)
	}
	rawConnector, err := os.ReadFile(filepath.Join(tmpDir, "ProbeConnector.class"))
	if err != nil {
		t.Fatal(err)
	}
	renamedA, fqcnA, err := javaclass.RandomizeClassName(rawConnector, "Connector")
	if err != nil {
		t.Fatalf("RandomizeClassName(A): %v", err)
	}
	renamedB, fqcnB, err := javaclass.RandomizeClassName(rawConnector, "Connector")
	if err != nil {
		t.Fatalf("RandomizeClassName(B): %v", err)
	}
	if fqcnA == fqcnB || bytes.Equal(renamedA, renamedB) {
		t.Fatalf("randomized connector fixtures collided: %s vs %s", fqcnA, fqcnB)
	}
	digestA := sha256.Sum256(renamedA)
	digestB := sha256.Sum256(renamedB)

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, javaBin, "-Xmx256m", "-cp", tmpDir, "StateHarness")
	cmd.Env = append(os.Environ(), "NN_STATE_CLASSES="+tmpDir)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start StateHarness: %v", err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "READY:") {
		t.Fatalf("StateHarness failed to start: line=%q err=%v stderr=%s", line, err, stderr.String())
	}
	baseURL := "http://127.0.0.1:" + strings.TrimSpace(strings.TrimPrefix(line, "READY:"))

	packWire := func(flags uint8, plain []byte) []byte {
		t.Helper()
		nonce, err := envelope.MakeStatelessNonce(uint32(time.Now().Unix()))
		if err != nil {
			t.Fatal(err)
		}
		trace, err := envelope.NewTraceID()
		if err != nil {
			t.Fatal(err)
		}
		wire, err := envelope.PackFrame(keys, envelope.Header{
			Mode:        envelope.ModeUnaryRPC,
			Flags:       flags,
			CipherSuite: envelope.SuiteAES128GCM,
			EndpointID:  envelope.MakeEndpointID(keys.SiteBaseID, [4]byte{}),
			Nonce:       nonce,
			TraceID:     trace,
		}, plain)
		if err != nil {
			t.Fatalf("PackFrame: %v", err)
		}
		return wire
	}
	postRaw := func(path string, wire []byte) []byte {
		t.Helper()
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+path, bytes.NewReader(wire))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Content-Type", "application/octet-stream")
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatalf("POST %s: %v", path, err)
		}
		result, readErr := io.ReadAll(response.Body)
		response.Body.Close()
		if readErr != nil {
			t.Fatal(readErr)
		}
		if response.StatusCode != http.StatusOK {
			t.Fatalf("POST %s status=%d body=%x stderr=%s", path, response.StatusCode, result, stderr.String())
		}
		return result
	}
	stageConnector := func(path string, raw []byte, fqcn string, transferID []byte) {
		t.Helper()
		digest := sha256.Sum256(raw)
		plain := make([]byte, 56+len(fqcn)+len(raw))
		copy(plain[0:5], "NNBS\x04")
		plain[4] = 4
		plain[5] = 1
		plain[6] = 0
		plain[7] = byte(len(fqcn))
		copy(plain[8:16], transferID)
		binary.BigEndian.PutUint16(plain[16:18], 0)
		binary.BigEndian.PutUint16(plain[18:20], 1)
		binary.BigEndian.PutUint32(plain[20:24], uint32(len(raw)))
		copy(plain[24:56], digest[:])
		copy(plain[56:56+len(fqcn)], fqcn)
		copy(plain[56+len(fqcn):], raw)
		responseWire := postRaw(path, packWire(envelope.FlagBootstrap, plain))
		header, responsePlain, err := envelope.UnpackFrame(keys, responseWire, envelope.UnpackOptions{
			ExpectResponse: true,
			NowUnix:        uint32(time.Now().Unix()),
		})
		if err != nil {
			t.Fatalf("unpack stage response for %s: %v", path, err)
		}
		if header.Flags&envelope.FlagBootstrap == 0 || string(responsePlain) != "NNBS\x04\x01\x00\x00" {
			t.Fatalf("stage response for %s = flags=%#x plain=%x", path, header.Flags, responsePlain)
		}
	}
	stateOf := func(path string) map[string]string {
		t.Helper()
		response, err := http.Get(baseURL + "/__state?path=" + url.QueryEscape(path))
		if err != nil {
			t.Fatalf("state %s: %v", path, err)
		}
		data, readErr := io.ReadAll(response.Body)
		response.Body.Close()
		if readErr != nil || response.StatusCode != http.StatusOK {
			t.Fatalf("state %s status=%d err=%v stderr=%s", path, response.StatusCode, readErr, stderr.String())
		}
		result := make(map[string]string)
		for row := range strings.SplitSeq(strings.TrimSpace(string(data)), "\n") {
			key, value, ok := strings.Cut(row, "=")
			if ok {
				result[key] = value
			}
		}
		return result
	}
	assertContextClean := func() {
		t.Helper()
		response, err := http.Get(baseURL + "/__ctx")
		if err != nil {
			t.Fatalf("context check: %v", err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusOK {
			t.Fatalf("ServletContext was accessed during JSP lifecycle (stderr=%s)", stderr.String())
		}
	}
	installBridge := func(path string) {
		t.Helper()
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/__install_bridge?path="+url.QueryEscape(path)+"&cls=ProbeBridge", http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatalf("install bridge %s: %v", path, err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusOK {
			t.Fatalf("install bridge %s status=%d stderr=%s", path, response.StatusCode, stderr.String())
		}
	}
	destroyPage := func(path string) {
		t.Helper()
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/__destroy?path="+url.QueryEscape(path), http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatalf("destroy %s: %v", path, err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusOK {
			t.Fatalf("destroy %s status=%d stderr=%s", path, response.StatusCode, stderr.String())
		}
	}
	part := func(value string, index int) string {
		fields := strings.Split(value, ":")
		if index < 0 || index >= len(fields) {
			return ""
		}
		return fields[index]
	}
	shutdownsInHistory := func(history, id string) string {
		for entry := range strings.SplitSeq(history, ",") {
			entryID, count, ok := strings.Cut(entry, ":")
			if ok && entryID == id {
				return count
			}
		}
		return ""
	}

	assertContextClean()
	stageConnector("/p0", renamedA, fqcnA, []byte{1, 2, 3, 4, 5, 6, 7, 8})
	stageConnector("/p1", renamedB, fqcnB, []byte{8, 7, 6, 5, 4, 3, 2, 1})
	p0 := stateOf("/p0")
	p1 := stateOf("/p1")
	if p0["conn"] == "none" || p1["conn"] == "none" {
		t.Fatalf("staged connectors missing: p0=%v p1=%v", p0, p1)
	}
	if part(p0["conn"], 1) != fqcnA || part(p1["conn"], 1) != fqcnB {
		t.Fatalf("connector class mismatch: p0=%s p1=%s want %s/%s", p0["conn"], p1["conn"], fqcnA, fqcnB)
	}
	if p0["digest"] != hex.EncodeToString(digestA[:]) || p1["digest"] != hex.EncodeToString(digestB[:]) {
		t.Fatalf("connector digests mismatch: p0=%q p1=%q", p0["digest"], p1["digest"])
	}
	if part(p0["conn"], 0) == part(p1["conn"], 0) || p0["boot"] == "" || p1["boot"] == "" {
		t.Fatalf("pages did not keep independent state: p0=%v p1=%v", p0, p1)
	}
	if p0["bridge"] != "none" || p1["bridge"] != "none" {
		t.Fatalf("unexpected preinstalled bridges: p0=%q p1=%q", p0["bridge"], p1["bridge"])
	}
	connAID := part(p0["conn"], 0)
	connB1ID := part(p1["conn"], 0)
	bootP0 := p0["boot"]
	bootP1 := p1["boot"]

	installBridge("/p0")
	installBridge("/p1")
	p0 = stateOf("/p0")
	p1 = stateOf("/p1")
	if p0["bridge"] == "none" || p1["bridge"] == "none" || part(p0["bridge"], 0) == part(p1["bridge"], 0) {
		t.Fatalf("bridge isolation failed: p0=%q p1=%q", p0["bridge"], p1["bridge"])
	}
	bridgeAID := part(p0["bridge"], 0)
	bridgeBID := part(p1["bridge"], 0)

	stageConnector("/p0", renamedA, fqcnA, []byte{1, 2, 3, 4, 5, 6, 7, 9})
	repeated := stateOf("/p0")
	if part(repeated["conn"], 0) != connAID || repeated["boot"] != bootP0 {
		t.Fatalf("same digest re-stage replaced connector or rotated boot: %v", repeated)
	}
	if part(repeated["bridge"], 0) != bridgeAID || shutdownsInHistory(repeated["history"], bridgeAID) != "0" {
		t.Fatalf("same digest re-stage disturbed bridge: %v", repeated)
	}

	stageConnector("/p0", renamedB, fqcnB, []byte{2, 2, 3, 4, 5, 6, 7, 8})
	replaced := stateOf("/p0")
	p1AfterReplace := stateOf("/p1")
	if replaced["conn"] == "none" || part(replaced["conn"], 0) == connAID || part(replaced["conn"], 1) != fqcnB {
		t.Fatalf("different digest did not replace connector: %v", replaced)
	}
	if replaced["boot"] == bootP0 {
		t.Fatalf("boot ID was not rotated on hot replacement: %q", replaced["boot"])
	}
	if replaced["bridge"] != "none" {
		t.Fatalf("stream bridge was not cleared on hot replacement: %q", replaced["bridge"])
	}
	if shutdownsInHistory(replaced["history"], connAID) != "1" || shutdownsInHistory(replaced["history"], bridgeAID) != "1" {
		t.Fatalf("old connector or bridge was not shut down: history=%s", replaced["history"])
	}
	if part(p1AfterReplace["conn"], 0) != connB1ID || p1AfterReplace["boot"] != bootP1 || part(p1AfterReplace["bridge"], 0) != bridgeBID {
		t.Fatalf("p0 replacement affected p1: p1=%v", p1AfterReplace)
	}

	installBridge("/p0")
	reinstalled := stateOf("/p0")
	connB2ID := part(reinstalled["conn"], 0)
	bridgeB2ID := part(reinstalled["bridge"], 0)
	if reinstalled["bridge"] == "none" || bridgeB2ID == bridgeAID {
		t.Fatalf("bridge reinstallation failed after hot replacement: %v", reinstalled)
	}
	destroyPage("/p0")
	destroyed := stateOf("/p0")
	p1AfterDestroy := stateOf("/p1")
	if destroyed["conn"] != "none" || destroyed["bridge"] != "none" || destroyed["digest"] != "" {
		t.Fatalf("jspDestroy did not clear page state: %v", destroyed)
	}
	if shutdownsInHistory(destroyed["history"], connB2ID) != "1" || shutdownsInHistory(destroyed["history"], bridgeB2ID) != "1" {
		t.Fatalf("jspDestroy did not shut down connector and bridge: history=%s", destroyed["history"])
	}
	if part(p1AfterDestroy["conn"], 0) != connB1ID || part(p1AfterDestroy["bridge"], 0) != bridgeBID || p1AfterDestroy["boot"] != bootP1 {
		t.Fatalf("jspDestroy on p0 affected p1: %v", p1AfterDestroy)
	}
	coldPlain, err := ntlv.EncodeMap(map[string]any{"op": "ping"})
	if err != nil {
		t.Fatal(err)
	}
	coldWire := postRaw("/p0", packWire(0, coldPlain))
	coldHeader, coldResponse, err := envelope.UnpackFrame(keys, coldWire, envelope.UnpackOptions{
		ExpectResponse: true,
		NowUnix:        uint32(time.Now().Unix()),
	})
	if err != nil {
		t.Fatalf("cold start challenge unpack: %v", err)
	}
	if coldHeader.Flags&envelope.FlagBootstrap == 0 || len(coldResponse) != 24 ||
		string(coldResponse[:5]) != "NNBS\x04" || coldResponse[5] != 1 {
		t.Fatalf("destroyed page did not return cold-start challenge: flags=%#x plain=%x", coldHeader.Flags, coldResponse)
	}
	assertContextClean()
}

const stateHarnessSource = `import com.sun.net.httpserver.*;
import jspapi.*;
import java.io.*;
import java.lang.reflect.*;
import java.net.InetSocketAddress;
import java.net.URLDecoder;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.util.*;
import java.util.concurrent.ConcurrentHashMap;
import java.util.concurrent.atomic.AtomicInteger;

public class StateHarness {
    static class BridgeRequest implements HttpServletRequest {
        private final HttpExchange exchange;
        BridgeRequest(HttpExchange exchange) { this.exchange = exchange; }
        @Override public String getMethod() { return exchange.getRequestMethod(); }
        @Override public String getContentType() { return exchange.getRequestHeaders().getFirst("Content-Type"); }
        @Override public int getContentLength() {
            String value = exchange.getRequestHeaders().getFirst("Content-Length");
            if (value == null) return -1;
            try { return Integer.parseInt(value.trim()); } catch (Exception invalid) { return -1; }
        }
        @Override public String getHeader(String name) { return exchange.getRequestHeaders().getFirst(name); }
        @Override public Enumeration<String> getHeaders(String name) {
            List<String> values = exchange.getRequestHeaders().get(name);
            return values == null ? Collections.emptyEnumeration() : Collections.enumeration(values);
        }
        @Override public String getQueryString() { return exchange.getRequestURI().getRawQuery(); }
        @Override public String getRequestURI() { return exchange.getRequestURI().getRawPath(); }
        @Override public InputStream getInputStream() { return exchange.getRequestBody(); }
    }

    static class BridgeResponse implements HttpServletResponse, JspWriter {
        private final HttpExchange exchange;
        private int status = 200;
        private int contentLength = -1;
        private final ByteArrayOutputStream buffer = new ByteArrayOutputStream();
        private final OutputStream output = new BridgeOutputStream();
        private OutputStream streaming;
        BridgeResponse(HttpExchange exchange) { this.exchange = exchange; }
        @Override public void setStatus(int value) { this.status = value; }
        @Override public void setHeader(String name, String value) { exchange.getResponseHeaders().set(name, value); }
        @Override public void addHeader(String name, String value) { exchange.getResponseHeaders().add(name, value); }
        @Override public void setContentType(String value) { exchange.getResponseHeaders().set("Content-Type", value); }
        @Override public void setContentLength(int value) { this.contentLength = value; }
        @Override public void resetBuffer() { if (streaming == null) buffer.reset(); }
        @Override public void clearBuffer() { if (streaming == null) buffer.reset(); }
        @Override public void print(String value) throws IOException {
            if (value != null) buffer.write(value.getBytes(StandardCharsets.UTF_8));
        }
        @Override public OutputStream getOutputStream() { return output; }
        private void startStreaming() throws IOException {
            if (streaming != null) return;
            exchange.sendResponseHeaders(status, contentLength >= 0 ? contentLength : 0);
            streaming = exchange.getResponseBody();
            if (buffer.size() > 0) streaming.write(buffer.toByteArray());
            buffer.reset();
        }
        private class BridgeOutputStream extends OutputStream {
            @Override public void write(int value) throws IOException {
                startStreaming();
                streaming.write(value);
            }
            @Override public void write(byte[] value, int offset, int length) throws IOException {
                startStreaming();
                streaming.write(value, offset, length);
            }
            @Override public void flush() throws IOException {
                startStreaming();
                streaming.flush();
            }
        }
        void commit() throws IOException {
            if (streaming != null) {
                streaming.close();
                exchange.close();
                return;
            }
            byte[] data = buffer.toByteArray();
            exchange.sendResponseHeaders(status, data.length == 0 ? -1 : data.length);
            if (data.length > 0) {
                try (OutputStream stream = exchange.getResponseBody()) { stream.write(data); }
            }
            exchange.close();
        }
    }

    private static final Map<Object, Integer> trackedIds = new IdentityHashMap<Object, Integer>();
    private static final List<Object> tracked = new ArrayList<Object>();

    static Object staticField(Object page, String name) throws Exception {
        Field field = page.getClass().getDeclaredField(name);
        field.setAccessible(true);
        return field.get(null);
    }

    static int shutdowns(Object value) throws Exception {
        if (value == null) return -1;
        try {
            Field field = value.getClass().getDeclaredField("shutdowns");
            field.setAccessible(true);
            return field.getInt(value);
        } catch (NoSuchFieldException missing) {
            return -1;
        }
    }

    static int track(Object value) {
        if (value == null) return -1;
        Integer existing = trackedIds.get(value);
        if (existing != null) return existing;
        int id = tracked.size();
        trackedIds.put(value, id);
        tracked.add(value);
        return id;
    }

    static String hex(byte[] value) {
        if (value == null) return "";
        StringBuilder out = new StringBuilder(value.length * 2);
        for (byte item : value) out.append(String.format("%02x", item & 255));
        return out.toString();
    }

    static String snapshot(JspPage page) throws Exception {
        Object connector = staticField(page, "nnConnector");
        Object digest = staticField(page, "nnConnDigest");
        Object bridge = staticField(page, "nnStreamBridge");
        Object boot = staticField(page, "nnBootID");
        StringBuilder out = new StringBuilder();
        if (connector == null) {
            out.append("conn=none\n");
        } else {
            out.append("conn=").append(track(connector)).append(':')
                    .append(connector.getClass().getName()).append(':')
                    .append(shutdowns(connector)).append('\n');
        }
        if (bridge == null) {
            out.append("bridge=none\n");
        } else {
            out.append("bridge=").append(track(bridge)).append(':')
                    .append(bridge.getClass().getName()).append(':')
                    .append(shutdowns(bridge)).append('\n');
        }
        if (digest == null) {
            out.append("digest=\n");
        } else if (digest instanceof String) {
            out.append("digest=").append(hex(((String) digest).getBytes("ISO-8859-1"))).append('\n');
        } else if (digest instanceof byte[]) {
            out.append("digest=").append(hex((byte[]) digest)).append('\n');
        } else {
            out.append("digest=").append(digest).append('\n');
        }
        out.append("boot=").append(boot instanceof byte[] ? hex((byte[]) boot) : "").append('\n');
        StringBuilder history = new StringBuilder();
        for (int id = 0; id < tracked.size(); id++) {
            if (id > 0) history.append(',');
            history.append(id).append(':').append(shutdowns(tracked.get(id)));
        }
        out.append("history=").append(history).append('\n');
        return out.toString();
    }

    static Map<String, String> query(HttpExchange exchange) {
        Map<String, String> result = new HashMap<String, String>();
        String raw = exchange.getRequestURI().getRawQuery();
        if (raw == null) return result;
        for (String part : raw.split("&")) {
            int split = part.indexOf('=');
            if (split < 0) continue;
            result.put(URLDecoder.decode(part.substring(0, split), StandardCharsets.UTF_8),
                    URLDecoder.decode(part.substring(split + 1), StandardCharsets.UTF_8));
        }
        return result;
    }

    static void respond(HttpExchange exchange, int status) throws IOException {
        exchange.sendResponseHeaders(status, -1);
        exchange.close();
    }

    public static void main(String[] args) throws Exception {
        final Map<String, JspPage> pages = new HashMap<String, JspPage>();
        pages.put("/p0", new p0.NoOneJsp());
        pages.put("/p1", new p1.NoOneJsp());
        final Map<String, Object> attrs = new ConcurrentHashMap<String, Object>();
        final AtomicInteger attrReads = new AtomicInteger();
        final AtomicInteger attrWrites = new AtomicInteger();
        final AtomicInteger attrRemoves = new AtomicInteger();
        final ServletContext application = new ServletContext() {
            @Override public Object getAttribute(String name) { attrReads.incrementAndGet(); return attrs.get(name); }
            @Override public void setAttribute(String name, Object value) { attrWrites.incrementAndGet(); attrs.put(name, value); }
            @Override public void removeAttribute(String name) { attrRemoves.incrementAndGet(); attrs.remove(name); }
            @Override public void log(String message, Throwable failure) {
                System.err.println(message);
                if (failure != null) failure.printStackTrace(System.err);
            }
        };
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext("/", new HttpHandler() {
            @Override public void handle(HttpExchange exchange) throws IOException {
                String path = exchange.getRequestURI().getRawPath();
                JspPage page = pages.get(path);
                if (page == null) {
                    respond(exchange, 404);
                    return;
                }
                BridgeRequest request = new BridgeRequest(exchange);
                BridgeResponse response = new BridgeResponse(exchange);
                try {
                    page.service(request, response, application, response);
                } catch (Throwable failure) {
                    failure.printStackTrace(System.err);
                    response.setStatus(500);
                }
                response.commit();
            }
        });
        server.createContext("/__state", new HttpHandler() {
            @Override public void handle(HttpExchange exchange) throws IOException {
                JspPage page = pages.get(query(exchange).get("path"));
                if (page == null) {
                    respond(exchange, 404);
                    return;
                }
                try {
                    byte[] body = snapshot(page).getBytes(StandardCharsets.UTF_8);
                    exchange.getResponseHeaders().set("Content-Type", "text/plain; charset=utf-8");
                    exchange.sendResponseHeaders(200, body.length);
                    try (OutputStream stream = exchange.getResponseBody()) { stream.write(body); }
                    exchange.close();
                } catch (Throwable failure) {
                    failure.printStackTrace(System.err);
                    respond(exchange, 500);
                }
            }
        });
        server.createContext("/__install_bridge", new HttpHandler() {
            @Override public void handle(HttpExchange exchange) throws IOException {
                Map<String, String> parameters = query(exchange);
                JspPage page = pages.get(parameters.get("path"));
                String className = parameters.get("cls");
                if (page == null || className == null) {
                    respond(exchange, 404);
                    return;
                }
                try {
                    Object hook = staticField(page, "NN_HOST_HOOK");
                    Object connector = staticField(page, "nnConnector");
                    byte[] bytecode = Files.readAllBytes(new File(System.getenv("NN_STATE_CLASSES"),
                            className.replace('.', '/') + ".class").toPath());
                    boolean installed = hook.equals(new Object[]{"install_bridge", className, bytecode, connector});
                    respond(exchange, installed ? 200 : 500);
                } catch (Throwable failure) {
                    failure.printStackTrace(System.err);
                    respond(exchange, 500);
                }
            }
        });
        server.createContext("/__destroy", new HttpHandler() {
            @Override public void handle(HttpExchange exchange) throws IOException {
                JspPage page = pages.get(query(exchange).get("path"));
                if (page == null) {
                    respond(exchange, 404);
                    return;
                }
                try {
                    page.getClass().getMethod("jspDestroy").invoke(page);
                    respond(exchange, 200);
                } catch (Throwable failure) {
                    failure.printStackTrace(System.err);
                    respond(exchange, 500);
                }
            }
        });
        server.createContext("/__ctx", new HttpHandler() {
            @Override public void handle(HttpExchange exchange) throws IOException {
                boolean clean = attrs.isEmpty() && attrReads.get() == 0 && attrWrites.get() == 0 && attrRemoves.get() == 0;
                if (!clean) {
                    System.err.println("ServletContext access: reads=" + attrReads.get()
                            + " writes=" + attrWrites.get() + " removes=" + attrRemoves.get()
                            + " attrs=" + attrs.keySet());
                }
                respond(exchange, clean ? 200 : 500);
            }
        });
        server.setExecutor(java.util.concurrent.Executors.newCachedThreadPool());
        server.start();
        System.out.println("READY:" + server.getAddress().getPort());
        System.out.flush();
    }
}
`

type jspFlushWriter struct {
	writer  io.Writer
	flusher http.Flusher
}

func (w jspFlushWriter) Write(p []byte) (int, error) {
	count, err := w.writer.Write(p)
	w.flusher.Flush()
	return count, err
}

type jspSSEValidationReader struct {
	reader    *bufio.Reader
	pending   string
	invalid   *atomic.Bool
	events    *atomic.Int32
	validated *atomic.Bool
}

func (r *jspSSEValidationReader) Read(p []byte) (int, error) {
	if r.pending == "" {
		line, err := r.reader.ReadString('\n')
		if line == "" {
			return 0, err
		}
		r.pending = line
	}
	line := r.pending
	if len(line) <= len(p) {
		r.pending = ""
	} else {
		r.pending = line[len(p):]
		line = line[:len(p)]
	}
	copy(p, line)
	trimmed := strings.TrimRight(line, "\r\n")
	if after, ok := strings.CutPrefix(trimmed, "data:"); ok {
		payload := after
		payload = strings.TrimPrefix(payload, " ")
		if !json.Valid([]byte(payload)) {
			r.invalid.Store(true)
		} else {
			var event struct {
				Data string `json:"data"`
			}
			if err := json.Unmarshal([]byte(payload), &event); err != nil {
				r.invalid.Store(true)
			} else if wire, err := base64.RawURLEncoding.DecodeString(event.Data); err != nil || len(wire) < envelope.SessionMinFrameSize {
				r.invalid.Store(true)
			} else {
				r.events.Add(1)
			}
		}
		r.validated.Store(true)
	}
	return len(line), nil
}

func TestJavaJspRealRuntimeHTTPDuplexJSONEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real JSP HTTPDuplex runtime test in -short mode")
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
	psk, keys := runtimeTestIdentity(t, pskHex)
	var profile traffic.TrafficProfile
	for _, builtin := range traffic.BuiltinTrafficProfiles() {
		if builtin.ID == "nnep-json-api-v1" {
			profile = builtin
			break
		}
	}
	if profile.ID != "nnep-json-api-v1" {
		t.Fatal("nnep-json-api-v1 profile not found")
	}
	profile.Request.Headers = map[string]string{"X-Api-Channel": "sync"}
	profile.Response.Headers = map[string]string{
		"X-Api-Result":  "accepted",
		"Cache-Control": "private",
	}
	profile, err = profile.WithHash()
	if err != nil {
		t.Fatal(err)
	}
	generated, err := GenerateWithTrafficProfile("java", "jsp", pskHex, &profile)
	if err != nil {
		t.Fatalf("GenerateWithTrafficProfile(java/jsp): %v", err)
	}
	if generated.Filename != "noone.jsp" {
		t.Fatalf("generated filename = %q", generated.Filename)
	}
	decls, body, err := splitGeneratedJSP(generated.Content)
	if err != nil {
		t.Fatal(err)
	}

	tmpDir := t.TempDir()
	javaFiles := make([]string, 0, 8)
	writeJava := func(rel, source string) {
		path := filepath.Join(tmpDir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
		if filepath.Ext(path) == ".java" {
			javaFiles = append(javaFiles, path)
		}
	}
	for rel, source := range map[string]string{
		"javax/servlet/ServletContext.java": `package javax.servlet;
public interface ServletContext {
    Object getAttribute(String name);
    void setAttribute(String name, Object value);
    void removeAttribute(String name);
    void log(String message, Throwable failure);
}
`,
		"javax/servlet/ServletInputStream.java": `package javax.servlet;
import java.io.InputStream;
public abstract class ServletInputStream extends InputStream {}
`,
		"javax/servlet/ServletOutputStream.java": `package javax.servlet;
import java.io.OutputStream;
public abstract class ServletOutputStream extends OutputStream {}
`,
		"javax/servlet/http/HttpServletRequest.java": `package javax.servlet.http;
import java.io.IOException;
import java.util.Enumeration;
import javax.servlet.ServletInputStream;
public interface HttpServletRequest {
    String getMethod();
    String getContentType();
    int getContentLength();
    String getHeader(String name);
    Enumeration<String> getHeaders(String name);
    String getQueryString();
    String getRequestURI();
    ServletInputStream getInputStream() throws IOException;
}
`,
		"javax/servlet/http/HttpServletResponse.java": `package javax.servlet.http;
import java.io.IOException;
import javax.servlet.ServletOutputStream;
public interface HttpServletResponse {
    int SC_FORBIDDEN = 403;
    int SC_INTERNAL_SERVER_ERROR = 500;
    void setStatus(int status);
    void setHeader(String name, String value);
    void addHeader(String name, String value);
    void setContentType(String contentType);
    void setContentLength(int length);
    void resetBuffer();
    boolean isCommitted();
    void flushBuffer() throws IOException;
    ServletOutputStream getOutputStream() throws IOException;
}
`,
		"javax/servlet/jsp/JspWriter.java": `package javax.servlet.jsp;
import java.io.IOException;
public abstract class JspWriter {
    public abstract void clearBuffer() throws IOException;
    public abstract void print(String value) throws IOException;
}
`,
	} {
		writeJava(rel, source)
	}
	writeJava("noone.jsp", generated.Content)
	writeJava("NoOneJsp.java", fmt.Sprintf(`import java.io.*;
import java.util.*;
import javax.servlet.*;
import javax.servlet.http.*;
import javax.servlet.jsp.*;
public final class NoOneJsp {
%s
    public void service(HttpServletRequest request, HttpServletResponse response, ServletContext application, JspWriter out) throws Exception {
%s
    }
}
`, decls, body))
	writeJava("JspHttpDuplexHarness.java", `import com.sun.net.httpserver.*;
import java.io.*;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;
import java.util.*;
import java.util.concurrent.ConcurrentHashMap;
import javax.servlet.*;
import javax.servlet.http.*;
import javax.servlet.jsp.*;

public final class JspHttpDuplexHarness {
    private static final class RequestAdapter implements HttpServletRequest {
        private final HttpExchange exchange;
        private final ServletInputStream input;
        RequestAdapter(HttpExchange exchange) {
            this.exchange = exchange;
            this.input = new ServletInputStream() {
                @Override public int read() throws IOException { return exchange.getRequestBody().read(); }
                @Override public int read(byte[] data, int offset, int length) throws IOException {
                    return exchange.getRequestBody().read(data, offset, length);
                }
            };
        }
        @Override public String getMethod() { return exchange.getRequestMethod(); }
        @Override public String getContentType() { return exchange.getRequestHeaders().getFirst("Content-Type"); }
        @Override public int getContentLength() {
            String value = exchange.getRequestHeaders().getFirst("Content-Length");
            if (value == null) return -1;
            try { return Integer.parseInt(value); } catch (NumberFormatException invalid) { return -1; }
        }
        @Override public String getHeader(String name) { return exchange.getRequestHeaders().getFirst(name); }
        @Override public Enumeration<String> getHeaders(String name) {
            List<String> values = exchange.getRequestHeaders().get(name);
            return values == null ? Collections.emptyEnumeration() : Collections.enumeration(values);
        }
        @Override public String getQueryString() { return exchange.getRequestURI().getRawQuery(); }
        @Override public String getRequestURI() { return exchange.getRequestURI().getRawPath(); }
        @Override public ServletInputStream getInputStream() { return input; }
    }

    private static final class ResponseAdapter extends JspWriter implements HttpServletResponse {
        private final HttpExchange exchange;
        private final ByteArrayOutputStream buffer = new ByteArrayOutputStream();
        private final ServletOutputStream output = new ServletOutputStream() {
            @Override public void write(int value) throws IOException {
                start();
                exchange.getResponseBody().write(value);
            }
            @Override public void write(byte[] data, int offset, int length) throws IOException {
                start();
                exchange.getResponseBody().write(data, offset, length);
            }
            @Override public void flush() throws IOException {
                start();
                exchange.getResponseBody().flush();
            }
        };
        private int status = 200;
        private int contentLength = -1;
        private boolean committed;
        ResponseAdapter(HttpExchange exchange) { this.exchange = exchange; }
        @Override public void setStatus(int value) { if (!committed) status = value; }
        @Override public void setHeader(String name, String value) {
            if (!committed) exchange.getResponseHeaders().set(name, value);
        }
        @Override public void addHeader(String name, String value) {
            if (!committed) exchange.getResponseHeaders().add(name, value);
        }
        @Override public void setContentType(String value) { setHeader("Content-Type", value); }
        @Override public void setContentLength(int value) { if (!committed) contentLength = value; }
        @Override public void resetBuffer() { if (!committed) buffer.reset(); }
        @Override public boolean isCommitted() { return committed; }
        @Override public void flushBuffer() throws IOException { start(); }
        @Override public ServletOutputStream getOutputStream() { return output; }
        @Override public void clearBuffer() { resetBuffer(); }
        @Override public void print(String value) throws IOException {
            if (!committed && value != null) buffer.write(value.getBytes(StandardCharsets.UTF_8));
        }
        private void start() throws IOException {
            if (committed) return;
            committed = true;
            exchange.sendResponseHeaders(status, contentLength >= 0 ? contentLength : 0);
            if (buffer.size() > 0) exchange.getResponseBody().write(buffer.toByteArray());
            buffer.reset();
        }
        private void finish() throws IOException {
            if (committed) {
                exchange.getResponseBody().close();
                exchange.close();
                return;
            }
            byte[] data = buffer.toByteArray();
            int length = contentLength >= 0 ? contentLength : data.length;
            exchange.sendResponseHeaders(status, length == 0 ? -1 : length);
            if (length > 0) exchange.getResponseBody().write(data);
            exchange.close();
        }
    }

    public static void main(String[] args) throws Exception {
        final NoOneJsp page = new NoOneJsp();
        final Map<String, Object> attributes = new ConcurrentHashMap<String, Object>();
        final ServletContext application = new ServletContext() {
            @Override public Object getAttribute(String name) { return attributes.get(name); }
            @Override public void setAttribute(String name, Object value) { attributes.put(name, value); }
            @Override public void removeAttribute(String name) { attributes.remove(name); }
            @Override public void log(String message, Throwable failure) {
                System.err.println(message);
                if (failure != null) failure.printStackTrace(System.err);
            }
        };
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext("/noone.jsp", new HttpHandler() {
            @Override public void handle(HttpExchange exchange) throws IOException {
                ResponseAdapter response = new ResponseAdapter(exchange);
                try {
                    page.service(new RequestAdapter(exchange), response, application, response);
                } catch (Throwable failure) {
                    failure.printStackTrace(System.err);
                    if (!response.isCommitted()) response.setStatus(500);
                }
                response.finish();
            }
        });
        server.setExecutor(java.util.concurrent.Executors.newCachedThreadPool());
        server.start();
        System.out.println("READY:" + server.getAddress().getPort());
        System.out.flush();
    }
}
`)
	javacArgs := append([]string{"-d", tmpDir}, javaFiles...)
	if output, err := exec.Command(javacBin, javacArgs...).CombinedOutput(); err != nil {
		t.Fatalf("compile generated JSP: %v\n%s", err, output)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, javaBin, "-Xmx256m", "-cp", tmpDir, "JspHttpDuplexHarness")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	ready, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || !strings.HasPrefix(ready, "READY:") {
		t.Fatalf("JSP server startup: ready=%q err=%v stderr=%s", ready, err, stderr.String())
	}
	directEndpoint := "http://127.0.0.1:" + strings.TrimSpace(strings.TrimPrefix(ready, "READY:")) + "/noone.jsp"
	target, err := url.Parse(directEndpoint)
	if err != nil {
		t.Fatal(err)
	}

	var requests atomic.Int32
	var duplexDown atomic.Bool
	var duplexUp atomic.Bool
	var invalidHeaders atomic.Bool
	var invalidBody atomic.Bool
	var invalidSSE atomic.Bool
	var invalidACK atomic.Bool
	var sseValidated atomic.Bool
	var sseEvents atomic.Int32
	var observedCaps *handshake.EndpointCapabilities
	profileJSON := func(t *testing.T, data []byte) {
		t.Helper()
		if !json.Valid(data) {
			invalidBody.Store(true)
			t.Errorf("request body is not JSON: %q", data)
		}
	}
	decodeRequest := func(t *testing.T, body []byte) ([]byte, map[string]any) {
		t.Helper()
		var request struct {
			Data string `json:"data"`
		}
		if err := json.Unmarshal(body, &request); err != nil {
			t.Errorf("decode JSON request: %v", err)
			return nil, nil
		}
		wire, err := base64.RawURLEncoding.DecodeString(request.Data)
		if err != nil {
			t.Errorf("decode request frame: %v", err)
			return nil, nil
		}
		if len(wire) >= 24 && bytes.Equal(wire[:2], keys.Magic[:]) && wire[2] == 0x3f && wire[3] == 0x40 {
			return nil, map[string]any{"op": "duplex_up"}
		}
		header, plain, err := envelope.UnpackFrame(keys, wire, envelope.UnpackOptions{NowUnix: uint32(time.Now().Unix())})
		if err != nil {
			return nil, nil
		}
		if header.Flags == envelope.FlagDuplex && header.Mode != envelope.ModeUnaryRPC {
			t.Errorf("unexpected duplex control header: %+v", header)
		}
		if header.Mode != envelope.ModeUnaryRPC || (header.Flags != 0 && header.Flags != envelope.FlagDuplex) {
			return header.TraceID[:], nil
		}
		control, err := ntlv.DecodeMap(plain)
		if err != nil {
			t.Errorf("decode request NTLV: %v", err)
			return nil, nil
		}
		op, _ := ntlv.GetString(control, "op")
		if op == "transport_stage" {
			muxPayload, _ := ntlv.GetBytes(control, "mux_payload")
			bridgePayload, _ := ntlv.GetBytes(control, "bridge_payload")
			muxDigest, _ := ntlv.GetBytes(control, "mux_sha256")
			bridgeDigest, _ := ntlv.GetBytes(control, "bridge_sha256")
			muxClass, _ := ntlv.GetString(control, "mux_class")
			bridgeClass, _ := ntlv.GetString(control, "bridge_class")
			muxSum := sha256.Sum256(muxPayload)
			bridgeSum := sha256.Sum256(bridgePayload)
			muxAsset := "NoOneMuxEngine.class"
			bridgeAsset := "ServletStreamBridge.class"
			if observedCaps != nil &&
				observedCaps.Capabilities.RuntimeTier >= handshake.RuntimeTierJava8 &&
				observedCaps.Capabilities.RuntimeTier <= handshake.RuntimeTierJava11Plus {
				muxAsset = "NoOneMuxEngine_j8.class"
				bridgeAsset = "ServletStreamBridge_j8.class"
			}
			embeddedMux, err := os.ReadFile(filepath.Join("..", "assets", "dist", "mux", muxAsset))
			if err != nil {
				t.Error(err)
			}
			embeddedBridge, err := os.ReadFile(filepath.Join("..", "assets", "dist", "mux", bridgeAsset))
			if err != nil {
				t.Error(err)
			}
			muxClassName, muxNameErr := javaclass.ReadClassName(muxPayload)
			bridgeClassName, bridgeNameErr := javaclass.ReadClassName(bridgePayload)
			expectedMux, muxRenameErr := javaclass.RenameClass(embeddedMux, muxClass)
			expectedBridge, bridgeRenameErr := javaclass.RenameClass(embeddedBridge, bridgeClass)
			if len(muxDigest) != sha256.Size || len(bridgeDigest) != sha256.Size ||
				!bytes.Equal(muxDigest, muxSum[:]) || !bytes.Equal(bridgeDigest, bridgeSum[:]) ||
				muxRenameErr != nil || bridgeRenameErr != nil ||
				!bytes.Equal(muxPayload, expectedMux) || !bytes.Equal(bridgePayload, expectedBridge) ||
				muxNameErr != nil || bridgeNameErr != nil || muxClass != muxClassName || bridgeClass != bridgeClassName {
				t.Errorf("unexpected staged Java stream extension: mux=%q bridge=%q", muxClass, bridgeClass)
			}
		}
		return header.TraceID[:], control
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.Transport = http.DefaultTransport
	observed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		requests.Add(1)
		requestBody, err := io.ReadAll(request.Body)
		if err != nil {
			t.Error(err)
			return
		}
		request.Body = io.NopCloser(bytes.NewReader(requestBody))
		profileJSON(t, requestBody)
		_, control := decodeRequest(t, requestBody)
		op, _ := ntlv.GetString(control, "op")
		if op != "duplex_open" && op != "duplex_up" {
			proxy.ServeHTTP(w, request)
			return
		}
		for name := range request.Header {
			if strings.HasPrefix(strings.ToLower(name), "x-nnep-") {
				invalidHeaders.Store(true)
			}
		}
		if request.Header.Get("Content-Type") != "application/json" || request.Header.Get("X-Api-Channel") != "sync" {
			invalidHeaders.Store(true)
		}
		if op == "duplex_open" {
			duplexDown.Store(true)
			outbound := request.Clone(request.Context())
			outbound.URL.Scheme = target.Scheme
			outbound.URL.Host = target.Host
			outbound.RequestURI = ""
			outbound.Host = target.Host
			response, err := proxy.Transport.RoundTrip(outbound)
			if err != nil {
				t.Errorf("proxy duplex_open: %v", err)
				return
			}
			if response.Header.Get("Content-Type") != "text/event-stream" ||
				response.Header.Get("Cache-Control") != "no-store, no-transform" ||
				response.Header.Get("X-Api-Result") != "accepted" ||
				response.Header.Get("X-NNEP-Channel") != "" || response.ContentLength >= 0 {
				invalidSSE.Store(true)
			}
			for name, values := range response.Header {
				for _, value := range values {
					w.Header().Add(name, value)
				}
			}
			w.WriteHeader(response.StatusCode)
			flusher, ok := w.(http.Flusher)
			if !ok {
				response.Body.Close()
				t.Error("observation proxy does not support streaming")
				return
			}
			flusher.Flush()
			validatedBody := &jspSSEValidationReader{
				reader:    bufio.NewReader(response.Body),
				invalid:   &invalidSSE,
				events:    &sseEvents,
				validated: &sseValidated,
			}
			_, _ = io.Copy(jspFlushWriter{writer: w, flusher: flusher}, validatedBody)
			response.Body.Close()
			return
		}
		duplexUp.Store(true)
		recorder := httptest.NewRecorder()
		proxy.ServeHTTP(recorder, request)
		response := recorder.Result()
		responseBody, err := io.ReadAll(response.Body)
		response.Body.Close()
		if err != nil || response.StatusCode != http.StatusOK || len(responseBody) != 0 {
			invalidACK.Store(true)
		}
		for name, values := range response.Header {
			for _, value := range values {
				w.Header().Add(name, value)
			}
		}
		w.WriteHeader(response.StatusCode)
		_, _ = w.Write(responseBody)
	}))
	defer observed.Close()

	unstagedWire := make([]byte, envelope.MinFrameSize)
	unstagedWire[3] = envelope.FlagDuplex
	encoded, err := (traffic.HTTPFrameCodec{Profile: profile}).EncodeRequest(unstagedWire, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	unstagedRequest, err := http.NewRequestWithContext(ctx, encoded.Method, observed.URL, bytes.NewReader(encoded.Body))
	if err != nil {
		t.Fatal(err)
	}
	unstagedRequest.Header.Set("Content-Type", encoded.ContentType)
	for name, value := range encoded.Headers {
		unstagedRequest.Header.Set(name, value)
	}
	unstagedResponse, err := http.DefaultClient.Do(unstagedRequest)
	if err != nil {
		t.Fatal(err)
	}
	unstagedBody, err := io.ReadAll(unstagedResponse.Body)
	unstagedResponse.Body.Close()
	if err != nil || unstagedResponse.StatusCode != profile.Response.FallbackStatus || string(unstagedBody) != profile.Response.FallbackBody {
		t.Fatalf("unstaged in-band duplex response = %d %q err=%v", unstagedResponse.StatusCode, unstagedBody, err)
	}
	legacyRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, observed.URL, bytes.NewReader(encoded.Body))
	if err != nil {
		t.Fatal(err)
	}
	legacyRequest.Header.Set("Content-Type", "application/json")
	legacyRequest.Header.Set("X-Api-Channel", "sync")
	legacyRequest.Header.Set("X-NNEP-Duplex", "down")
	legacyResponse, err := http.DefaultClient.Do(legacyRequest)
	if err != nil {
		t.Fatal(err)
	}
	legacyBody, err := io.ReadAll(legacyResponse.Body)
	legacyResponse.Body.Close()
	if err != nil || legacyResponse.StatusCode != profile.Response.FallbackStatus || string(legacyBody) != profile.Response.FallbackBody {
		t.Fatalf("legacy duplex response = %d %q err=%v", legacyResponse.StatusCode, legacyBody, err)
	}

	manager := session.NewManager()
	sess, err := manager.RegisterSite(session.SiteSpec{
		SiteID:         "java-jsp-json-http-duplex",
		SiteBaseID:     keys.SiteBaseID,
		PSK:            psk,
		Endpoint:       observed.URL + "/noone.jsp",
		TLSVerify:      true,
		TrafficProfile: &profile,
		Timeout:        10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	observedCaps, err = sess.Capabilities(ctx)
	if err != nil {
		t.Fatal(err)
	}
	mode, err := sess.UpgradeTransport(ctx, handshake.TransportHTTPDuplex)
	if err != nil || mode != handshake.TransportHTTPDuplex || sess.ActiveTransport() != handshake.TransportHTTPDuplex {
		t.Fatalf("UpgradeTransport = %q, active=%q, err=%v stderr=%s", mode, sess.ActiveTransport(), err, stderr.String())
	}
	stream, err := sess.OpenStream(ctx, "echo", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("real-jsp-json-http-duplex-bidirectional-echo")
	if _, err := stream.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := stream.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	echo, err := io.ReadAll(stream)
	if err != nil || !bytes.Equal(echo, payload) {
		t.Fatalf("stream echo = %q err=%v stderr=%s", echo, err, stderr.String())
	}
	if err := stream.Close(); err != nil {
		t.Fatal(err)
	}
	manager.Close()
	if !duplexDown.Load() || !duplexUp.Load() || !sseValidated.Load() || sseEvents.Load() == 0 || requests.Load() < 3 || invalidHeaders.Load() || invalidBody.Load() || invalidSSE.Load() || invalidACK.Load() {
		t.Fatalf("wire assertions: requests=%d down=%t up=%t events=%d validated=%t headers=%t body=%t sse=%t ack=%t stderr=%s",
			requests.Load(), duplexDown.Load(), duplexUp.Load(), sseEvents.Load(), sseValidated.Load(), invalidHeaders.Load(), invalidBody.Load(), invalidSSE.Load(), invalidACK.Load(), stderr.String())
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
	_, keys := runtimeTestIdentity(t, pskHex)

	profiles := append(traffic.BuiltinTrafficProfiles(), customHexEnvelopeProfile(t))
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
    branch.Use(next => NoOne.Management.P%d.NoOneManagementExtensions.UseNoOneManagement(next));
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
		if after, ok := strings.CutPrefix(line, "READY:"); ok {
			baseURL = strings.TrimSpace(after)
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
			rt, err := pingRuntime(ctx, pskHex, ep, tp, 10*time.Second)
			if err != nil {
				t.Fatalf("ASP.NET Core Ping(%s) failed: %v (stderr=%s)", tp.ID, err, stderr.String())
			}
			if !strings.Contains(strings.ToLower(rt), "dotnet") && !strings.Contains(strings.ToLower(rt), ".net") {
				t.Fatalf("unexpected dotnet runtime string %q", rt)
			}
		})
	}

	// 1 MiB 上限附近 encoding expansion echo under base64url (JSON) and hex
	largeData := deterministicPayload(envelope.MaxFramePayloadBytes - 4096)
	for _, idx := range []int{jsonIdx, hexIdx} {
		tp := profiles[idx]
		t.Run("large_echo_"+tp.ID, func(t *testing.T) {
			ep := fmt.Sprintf("%s/p%d", baseURL, idx)
			if err := roundTripEchoFrame(ctx, keys, ep, tp, largeData); err != nil {
				t.Fatalf("ASP.NET Core 1 MiB 上限附近 echo (%s) failed: %v (stderr=%s)", tp.ID, err, stderr.String())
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
        byte[] extracted = nnMultipart(mp.getBytes(StandardCharsets.UTF_8), "multipart/form-data; boundary=bnd123", "file");
        if (extracted == null || !"RIGHT_PART".equals(new String(extracted, StandardCharsets.UTF_8))) {
            throw new AssertionError("multipart mismatch: " + (extracted == null ? "null" : new String(extracted, StandardCharsets.UTF_8)));
        }

        // 2. Multi-value cookies preserve order and all values
        Map<String, List<String>> cookies = nnCookies("route=a; other=1; route=b");
        List<String> routes = cookies.get("route");
        if (routes == null || routes.size() != 2 || !"a".equals(routes.get(0)) || !"b".equals(routes.get(1))) {
            throw new AssertionError("cookie parse failed: " + routes);
        }

        // 3. Base64URL unpadded round-trip and strict rejection of standard '+'/'/'
        byte[] raw = new byte[]{0, (byte) 0xfb, (byte) 0xff, 42};
        byte[] enc = nnB64Encode(raw, true);
        String encStr = new String(enc, StandardCharsets.UTF_8);
        if (encStr.contains("=") || encStr.contains("+") || encStr.contains("/")) {
            throw new AssertionError("invalid base64url encoding: " + encStr);
        }
        byte[] dec = nnB64Decode(encStr, true);
        if (!Arrays.equals(raw, dec)) {
            throw new AssertionError("base64url round-trip mismatch");
        }
        if (nnB64Decode("ab+c", true) != null) {
            throw new AssertionError("base64url accepted '+'");
        }
        System.out.println("JAVA_OK");
    }
}
`, hooks.JavaTrafficHelperMethodsFor(traffic.TrafficProfile{
		Request: traffic.RequestSpec{
			Carrier:  traffic.CarrierSpec{Type: traffic.CarrierMultipartField},
			Encoding: traffic.EncodingBase64URL,
			Match:    []traffic.MatchRule{{Location: "cookie", Name: "route", Op: "equals", Value: "a"}},
		},
		Response: traffic.ResponseSpec{
			Encoding: traffic.EncodingBase64URL,
		},
	}))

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

	jdk8Home := os.Getenv("JDK8_HOME")
	if jdk8Home == "" {
		if output, homeErr := exec.Command("/usr/libexec/java_home", "-v", "1.8", "--failfast").Output(); homeErr == nil {
			jdk8Home = strings.TrimSpace(string(output))
		}
	}
	if jdk8Home == "" {
		t.Log("JDK 8 unavailable; Java 1.5 compilation check skipped")
		return
	}
	javac8 := filepath.Join(jdk8Home, "bin", "javac")
	if verOut, verErr := exec.Command(javac8, "-version").CombinedOutput(); verErr != nil || !strings.Contains(string(verOut), "1.8.") {
		t.Logf("JDK 8 javac unavailable (%q); Java 1.5 compilation check skipped", strings.TrimSpace(string(verOut)))
		return
	}
	compatSrc := fmt.Sprintf(`import java.util.*;
public class TrafficHelperCompatCheck {
%s
    public static void main(String[] args) throws Exception {
        byte[] raw = new byte[] {0, 1, 2, 63, 64, 65, 126, 127, -1};
        byte[] encoded = nnB64Encode(raw, true);
        if (!Arrays.equals(raw, nnB64Decode(nnUTF8String(encoded, 0, encoded.length), true))) throw new AssertionError("base64url");
        byte[] standard = nnB64Encode(raw, false);
        if (!Arrays.equals(raw, nnB64Decode(nnUTF8String(standard, 0, standard.length), false))) throw new AssertionError("base64");
        if (!"compat".equals(nnUTF8String(nnUTF8Bytes("compat"), 0, 6))) throw new AssertionError("utf8");
        System.out.println("JAVA_15_OK");
    }
}
`, hooks.JavaTrafficHelperMethodsFor(traffic.TrafficProfile{
		Request: traffic.RequestSpec{
			Carrier:  traffic.CarrierSpec{Type: traffic.CarrierMultipartField},
			Encoding: traffic.EncodingBase64URL,
			Match:    []traffic.MatchRule{{Location: "cookie", Name: "route", Op: "equals", Value: "a"}},
		},
		Response: traffic.ResponseSpec{
			Encoding: traffic.EncodingBase64URL,
		},
	}))
	compatPath := filepath.Join(tmpDir, "TrafficHelperCompatCheck.java")
	if err := os.WriteFile(compatPath, []byte(compatSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	if output, compileErr := exec.Command(javac8, "-g:none", "-source", "1.5", "-target", "1.5", "-d", tmpDir, compatPath).CombinedOutput(); compileErr != nil {
		t.Fatalf("Java 1.5 compilation failed: %v\n%s", compileErr, output)
	}
	java8 := filepath.Join(jdk8Home, "bin", "java")
	if output, runErr := exec.Command(java8, "-cp", tmpDir, "TrafficHelperCompatCheck").CombinedOutput(); runErr != nil || !strings.Contains(string(output), "JAVA_15_OK") {
		t.Fatalf("Java 1.5 runtime check failed: %v\n%s", runErr, output)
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
    const string Carrier = "query";
    const string Left = "";
    const string Right = "";
    const string Field = "payload";
    const int CarrierMax = 4096;
    const string Output = "raw_body";
    const string Prefix = "";
    const string Suffix = "";
%s

    public static void Main()
    {
        var q = Query("?bad=%%ZZ&good=hello+world");
        if (!q.ContainsKey("good") || q["good"][0] != "hello world")
            throw new Exception("Query failed on mixed malformed query");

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

        byte[] raw = new byte[] { 0, 0xfb, 0xff, 42 };
        byte[] enc = EncodeCarrier(raw, "base64url");
        string encStr = Encoding.UTF8.GetString(enc);
        if (encStr.Contains("=") || encStr.Contains("+") || encStr.Contains("/"))
            throw new Exception("invalid base64url: " + encStr);
        byte[] dec = DecodeCarrier(enc, "base64url");
        if (dec == null || dec.Length != raw.Length)
            throw new Exception("base64url decode failed");
        for (int i = 0; i < raw.Length; i++) if (dec[i] != raw[i]) throw new Exception("byte mismatch");
        if (DecodeCarrier(Encoding.UTF8.GetBytes("ab+c"), "base64url") != null)
            throw new Exception("base64url accepted '+'");

        var cookies = Cookies("route=a; route=b");
        if (!cookies.ContainsKey("route") || cookies["route"].Count != 2 || cookies["route"][0] != "a" || cookies["route"][1] != "b")
            throw new Exception("Cookies failed");

        byte[] selected = Select(null, cookies, Query("payload=hello+world"), null, "");
        if (selected == null || Encoding.UTF8.GetString(selected) != "hello world")
            throw new Exception("Select query field failed");

        Console.WriteLine("DOTNET_OK");
    }
}
`, hooks.CsharpTrafficHelpersFor(traffic.TrafficProfile{
		Request: traffic.RequestSpec{Carrier: traffic.CarrierSpec{Type: traffic.CarrierMultipartField}},
	}, true))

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
