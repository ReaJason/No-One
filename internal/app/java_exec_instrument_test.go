package app

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"noone/internal/assets"
	"noone/internal/comm/ntlv"
	"noone/internal/javaclass"
	"noone/internal/javacontainer"
	"noone/internal/javaexec"
)

func isJDK8Javac(javacBin string) bool {
	if _, err := os.Stat(javacBin); err != nil {
		return false
	}
	out, err := exec.Command(javacBin, "-version").CombinedOutput()
	return err == nil && strings.Contains(string(out), "1.8.")
}

func findJDK8HomeForInstrumentTest(t *testing.T) string {
	t.Helper()
	javacName := "javac"
	if runtime.GOOS == "windows" {
		javacName = "javac.exe"
	}
	candidates := []string{
		os.Getenv("JDK8_HOME"),
		"/Library/Java/JavaVirtualMachines/jdk-1.8.jdk/Contents/Home",
		"/Library/Java/JavaVirtualMachines/zulu-8.jdk/Contents/Home",
	}
	if runtime.GOOS == "darwin" {
		if out, err := exec.Command("/usr/libexec/java_home", "-v", "1.8", "--failfast").Output(); err == nil {
			candidates = append(candidates, strings.TrimSpace(string(out)))
		}
	}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if isJDK8Javac(filepath.Join(c, "bin", javacName)) {
			return c
		}
	}
	return ""
}

func findModernJDKHomeForInstrumentTest(t *testing.T) string {
	t.Helper()
	javacName := "javac"
	if runtime.GOOS == "windows" {
		javacName = "javac.exe"
	}
	candidates := []string{
		os.Getenv("JAVA_HOME"),
	}
	if p, err := exec.LookPath("java"); err == nil {
		candidates = append(candidates, filepath.Dir(filepath.Dir(p)))
	}
	if runtime.GOOS == "darwin" {
		if out, err := exec.Command("/usr/libexec/java_home", "-v", "11+", "--failfast").Output(); err == nil {
			candidates = append(candidates, strings.TrimSpace(string(out)))
		}
	}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(c, "bin", javacName)); err == nil {
			return c
		}
	}
	t.Skip("modern JDK 11+ not found")
	return ""
}

func compilePluginJava15ToTemp(t *testing.T, jdk8Home, srcRel string, maxBytes int) []byte {
	t.Helper()
	root := repoRootDir(t)
	srcPath := filepath.Join(root, filepath.FromSlash(srcRel))
	outDir := t.TempDir()
	javacBin := filepath.Join(jdk8Home, "bin", "javac")
	cmd := exec.Command(javacBin, "-g:none", "-source", "1.5", "-target", "1.5", "-d", outDir, srcPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("javac -source 1.5 -target 1.5 %s failed: %v\n%s", srcRel, err, string(out))
	}
	entries, err := os.ReadDir(outDir)
	if err != nil {
		t.Fatalf("readdir %s: %v", outDir, err)
	}
	base := strings.TrimSuffix(filepath.Base(srcRel), ".java") + ".class"
	if len(entries) != 1 || entries[0].Name() != base {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("%s must compile to single %s without $ inner classes, got %v", srcRel, base, names)
	}
	raw, err := os.ReadFile(filepath.Join(outDir, base))
	if err != nil {
		t.Fatalf("read compiled %s: %v", base, err)
	}
	if len(raw) < 8 || binary.BigEndian.Uint32(raw[0:4]) != 0xCAFEBABE {
		t.Fatalf("%s is not a valid classfile", base)
	}
	if major := binary.BigEndian.Uint16(raw[6:8]); major != 49 {
		t.Fatalf("%s classfile major = %d, want 49", base, major)
	}
	if len(raw) > maxBytes {
		t.Fatalf("%s size = %d bytes, exceeds limit %d", base, len(raw), maxBytes)
	}
	return raw
}

func setupM1CompiledLayerOverrides(t *testing.T, jdk8Home string) (compiled map[string][]byte, agentContainerBytes []byte) {
	t.Helper()
	if jdk8Home == "" {
		t.Skip("JDK 8 javac (-source 1.5 -target 1.5) required for M1 plugin compilation")
	}

	// Verify pre-M7 embedded state degrades cleanly with fs.ErrNotExist when dist artifact isn't staged yet.
	if _, err := assets.ResolveCodeExecLayer(assets.PluginIDJavaCodeExecInstrument); err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("unexpected error resolving %s: %v", assets.PluginIDJavaCodeExecInstrument, err)
	}

	compiled = map[string][]byte{
		assets.PluginIDJavaCodeExecHost:       compilePluginJava15ToTemp(t, jdk8Home, "plugins/java_code_exec/java/JavaCodeExecHostPlugin.java", assets.JavaCodeExecMaxClassBytes),
		assets.PluginIDJavaCodeExecInstrument: compilePluginJava15ToTemp(t, jdk8Home, "plugins/java_code_exec/java/JavaCodeExecInstrumentPlugin.java", assets.JavaCodeExecMaxClassBytes),
		assets.PluginIDJavaCodeExecJarHost:    compilePluginJava15ToTemp(t, jdk8Home, "plugins/java_code_exec/java/JavaCodeExecJarHostPlugin.java", assets.JavaCodeExecMaxClassBytes),
	}
	agentContainerBytes = compilePluginJava15ToTemp(t, jdk8Home, "plugins/java_container/java/JavaAgentContainerPlugin.java", 28672)

	prev := resolveCodeExecLayerOverride
	resolveCodeExecLayerOverride = func(layerID string) ([]byte, error) {
		if b, ok := compiled[layerID]; ok {
			return append([]byte(nil), b...), nil
		}
		return nil, nil
	}
	t.Cleanup(func() {
		resolveCodeExecLayerOverride = prev
	})
	return compiled, agentContainerBytes
}

func repoRootDir(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot resolve test path")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", ".."))
}

func startInstrumentTestJVM(t *testing.T, javaHome string, psk []byte, allowAttachSelf bool, extraClasses map[string][]byte) string {
	t.Helper()
	javacBin := filepath.Join(javaHome, "bin", "javac")
	javaBin := filepath.Join(javaHome, "bin", "java")
	root := repoRootDir(t)
	connClass := filepath.Join(root, "internal", "assets", "dist", "NoOneConnector.class")

	tmpDir := t.TempDir()
	for fqcn, raw := range extraClasses {
		outFile := filepath.Join(tmpDir, strings.ReplaceAll(fqcn, ".", "/")+".class")
		if err := os.MkdirAll(filepath.Dir(outFile), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(outFile, raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	harnessSrc := `
import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpHandler;
import com.sun.net.httpserver.HttpServer;
import java.io.ByteArrayOutputStream;
import java.io.FileInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.lang.reflect.Constructor;
import java.net.InetSocketAddress;

public class InstrumentTestServer extends ClassLoader {
    private static byte[] readFile(String path) throws Exception {
        FileInputStream in = new FileInputStream(path);
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        byte[] buf = new byte[4096];
        int n;
        while ((n = in.read(buf)) != -1) out.write(buf, 0, n);
        in.close();
        return out.toByteArray();
    }
    private static byte[] readAll(InputStream in) throws IOException {
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        byte[] buf = new byte[4096];
        int n;
        while ((n = in.read(buf)) != -1) out.write(buf, 0, n);
        return out.toByteArray();
    }
    private static byte[] hexDecode(String hex) {
        byte[] out = new byte[hex.length() / 2];
        for (int i = 0; i < out.length; i++) {
            out[i] = (byte) Integer.parseInt(hex.substring(i * 2, i * 2 + 2), 16);
        }
        return out;
    }
    private Class loadConn(byte[] bytes) {
        return defineClass("NoOneConnector", bytes, 0, bytes.length);
    }
    public static void main(String[] args) throws Exception {
        // Preload HotTarget so it is present in Instrumentation.getAllLoadedClasses()
        Class.forName("HotTarget");
        byte[] connBytes = readFile(args[0]);
        byte[] psk = hexDecode(args[1]);
        Class cls = new InstrumentTestServer().loadConn(connBytes);
        Constructor ctor = cls.getConstructor(new Class[]{byte[].class});
        final Object connector = ctor.newInstance(new Object[]{psk});

        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext("/nnep", new HttpHandler() {
            public void handle(HttpExchange ex) throws IOException {
                byte[] req = readAll(ex.getRequestBody());
                byte[][] holder = new byte[1][];
                int now = (int) (System.currentTimeMillis() / 1000L);
                boolean ok = connector.equals(new Object[]{"frame", req, holder, Integer.valueOf(now)});
                byte[] resp = holder[0];
                if (!ok || resp == null) {
                    ex.sendResponseHeaders(400, -1);
                    ex.close();
                    return;
                }
                ex.getResponseHeaders().set("Content-Type", "application/octet-stream");
                ex.sendResponseHeaders(200, resp.length);
                OutputStream os = ex.getResponseBody();
                os.write(resp);
                os.close();
                ex.close();
            }
        });
        server.start();
        System.out.println("READY:" + server.getAddress().getPort());
        System.out.flush();
        try {
            Thread.sleep(10 * 60 * 1000L);
        } catch (InterruptedException ignored) {
        } finally {
            server.stop(0);
        }
    }
}
`
	srcFile := filepath.Join(tmpDir, "InstrumentTestServer.java")
	if err := os.WriteFile(srcFile, []byte(harnessSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(javacBin, "-cp", tmpDir, "-d", tmpDir, srcFile).CombinedOutput(); err != nil {
		t.Fatalf("compile InstrumentTestServer: %v\n%s", err, string(out))
	}

	var jvmArgs []string
	if allowAttachSelf {
		jvmArgs = append(jvmArgs, "-Djdk.attach.allowAttachSelf=true")
	}
	jvmArgs = append(jvmArgs, "-cp", tmpDir, "InstrumentTestServer", connClass, hex.EncodeToString(psk))

	ctx, cancel := context.WithCancel(context.Background()) //nolint:usetesting // subprocess lifecycle is managed by t.Cleanup; t.Context() cancels before t.Cleanup
	cmd := exec.CommandContext(ctx, javaBin, jvmArgs...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		_ = cmd.Wait()
	})

	readyCh := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			if port, ok := strings.CutPrefix(sc.Text(), "READY:"); ok {
				readyCh <- port
				return
			}
		}
		readyCh <- ""
	}()

	select {
	case port := <-readyCh:
		if port == "" {
			t.Fatalf("InstrumentTestServer exited before READY; stderr:\n%s", stderrBuf.String())
		}
		return "http://127.0.0.1:" + port + "/nnep"
	case <-time.After(15 * time.Second):
		t.Fatalf("timed out waiting for InstrumentTestServer READY; stderr:\n%s", stderrBuf.String())
		return ""
	}
}

func compileJavaClassBytesForTest(t *testing.T, javacBin, className, src string) []byte {
	t.Helper()
	dir := t.TempDir()
	srcFile := filepath.Join(dir, strings.ReplaceAll(className, ".", "/")+".java")
	if err := os.MkdirAll(filepath.Dir(srcFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(srcFile, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(javacBin, "-source", "1.8", "-target", "1.8", "-d", dir, srcFile).CombinedOutput(); err != nil {
		t.Fatalf("javac %s failed: %v\n%s", className, err, string(out))
	}
	raw, err := os.ReadFile(filepath.Join(dir, strings.ReplaceAll(className, ".", "/")+".class"))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func buildTestJARBytes(t *testing.T, entries map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestJavaExecInstrumentBytecodeLimitsAndSingleClass(t *testing.T) {
	jdk8 := findJDK8HomeForInstrumentTest(t)
	compiled, agentContainer := setupM1CompiledLayerOverrides(t, jdk8)
	if len(compiled) != 3 || len(agentContainer) == 0 {
		t.Fatal("expected all M1 Java plugins compiled")
	}
	for id, raw := range compiled {
		if _, fqcn, err := javaclass.RandomizeClassName(raw, "Plugin"); err != nil || fqcn == "" {
			t.Fatalf("RandomizeClassName(%s) failed: %v", id, err)
		}
	}
	if _, fqcn, err := javaclass.RandomizeClassName(agentContainer, "Plugin"); err != nil || fqcn == "" {
		t.Fatalf("RandomizeClassName(JavaAgentContainerPlugin) failed: %v", err)
	}
}

func TestJavaExecInstrumentAttachJPMSTransformerAndHotSwapRealJVM(t *testing.T) {
	jdk8 := findJDK8HomeForInstrumentTest(t)
	_, agentContainerBytes := setupM1CompiledLayerOverrides(t, jdk8)

	javagenDir := filepath.Join(repoRootDir(t), "build", "javagen")
	if _, err := os.Stat(filepath.Join(javagenDir, "javagen-cli.jar")); err != nil {
		t.Skipf("javagen-cli.jar not built at %s: %v", javagenDir, err)
	}
	t.Setenv("NOONE_JAVAGEN_DIR", javagenDir)

	jdk17 := findModernJDKHomeForInstrumentTest(t)
	t.Setenv("JAVA_HOME", jdk17)
	javac17 := filepath.Join(jdk17, "bin", "javac")

	hotV1 := compileJavaClassBytesForTest(t, javac17, "HotTarget",
		`public class HotTarget { public static String version() { return "v1"; } }`)
	hotV2 := compileJavaClassBytesForTest(t, javac17, "HotTarget",
		`public class HotTarget { public static String version() { return "v2"; } }`)
	hotStructural := compileJavaClassBytesForTest(t, javac17, "HotTarget",
		`public class HotTarget { public static String version() { return "v3"; } public static void extraMethod() {} }`)

	psk := bytes.Repeat([]byte{0x3c}, 32)
	endpoint := startInstrumentTestJVM(t, jdk17, psk, true, map[string][]byte{"HotTarget": hotV1})

	svc, err := Open(Options{WorkspaceDir: t.TempDir()})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	ctx := t.Context()
	site, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:             "Instrument-Attach-JDK17",
		Runtime:          "java",
		Endpoint:         endpoint,
		PSKHex:           hex.EncodeToString(psk),
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	// 1. Initial status is control_kind="none".
	st0, err := svc.InspectJavaInstrumentation(ctx, AdminActor(), site.ID, JavaInstrumentStatusInput{})
	if err != nil || st0.Status != "ok" {
		t.Fatalf("InspectJavaInstrumentation initial failed: env=%+v err=%v", st0, err)
	}
	m0, _ := st0.Data.(map[string]any)
	if ntlv.ScalarString(m0["control_kind"]) != "none" {
		t.Fatalf("expected initial control_kind=none, got %+v", m0)
	}

	// 2. allowed_roots blocks staging_path outside allowed_roots for MCP actor.
	allowedRoot := t.TempDir()
	outsideRoot := t.TempDir()
	if _, err := svc.SetMCPSitePermission(ctx, site.ID, MCPSitePermissionInput{
		Scopes:       []string{ScopeCodeExecRead, ScopeCodeExecManage},
		AllowedRoots: []string{allowedRoot},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission: %v", err)
	}
	mcpActor := Actor{Type: "mcp", ClientID: "test-mcp"}
	if _, err := svc.ManageJavaInstrumentation(ctx, mcpActor, site.ID, JavaInstrumentActionInput{
		Action:      "bootstrap",
		Channel:     "attach",
		StagingPath: outsideRoot,
	}); err == nil {
		t.Fatal("expected bootstrap outside allowed_roots to be denied")
	} else if code, _ := javaexec.IsErrorCode(err); code != "path_not_allowed" {
		t.Fatalf("expected path_not_allowed, got %v", err)
	}

	// 3. Channel 1 attach bootstrap inside allowedRoot.
	bootEnv, err := svc.ManageJavaInstrumentation(ctx, mcpActor, site.ID, JavaInstrumentActionInput{
		Action:      "bootstrap",
		Channel:     "attach",
		StagingPath: allowedRoot,
	})
	if err != nil || bootEnv.Status != "ok" {
		t.Fatalf("bootstrap(attach) failed: env=%+v err=%v", bootEnv, err)
	}
	bm, _ := bootEnv.Data.(map[string]any)
	if ntlv.ScalarString(bm["control_kind"]) != "instrumentation" || ntlv.ScalarString(bm["has_instrumentation"]) != "1" {
		t.Fatalf("expected control_kind=instrumentation after attach, got %+v", bm)
	}

	// 4. JPMS open via Instrumentation.redefineModule.
	jpmsEnv, err := svc.ManageJavaInstrumentation(ctx, AdminActor(), site.ID, JavaInstrumentActionInput{
		Action:  "jpms_open",
		Module:  "java.base",
		Package: "java.lang",
	})
	if err != nil || jpmsEnv.Status != "ok" {
		t.Fatalf("jpms_open failed: env=%+v err=%v", jpmsEnv, err)
	}
	jm, _ := jpmsEnv.Data.(map[string]any)
	if ntlv.ScalarString(jm["supported"]) != "1" || ntlv.ScalarString(jm["method"]) != "instrumentation_redefine_module" {
		t.Fatalf("unexpected jpms_open result: %+v", jm)
	}

	// Verify reflective access to Thread.threadLocals succeeds after JPMS open on JDK 17.
	snipCheck, err := svc.RunJavaSnippet(ctx, AdminActor(), site.ID, JavaSnippetRunInput{
		Template: "body",
		Imports:  []string{"java.lang.reflect.Field"},
		Body:     `Field f = Thread.class.getDeclaredField("threadLocals"); f.setAccessible(true); Object val = f.get(Thread.currentThread()); return "opened:" + (f.isAccessible() && (val == null || val != null));`,
	})
	if err != nil || snipCheck.Status != "ok" {
		t.Fatalf("reflective Thread.threadLocals check failed after jpms_open: env=%+v err=%v", snipCheck, err)
	}
	if d, ok := snipCheck.Data.(JavaSnippetRunData); !ok || d.Result != "opened:true" {
		t.Fatalf("expected Thread.threadLocals accessible=opened:true, got %+v", snipCheck.Data)
	}

	// 5. Verify HotTarget.version() == "v1", then HotSwap to "v2", then verify "v2".
	v1Check, err := svc.RunJavaSnippet(ctx, AdminActor(), site.ID, JavaSnippetRunInput{
		Template: "body",
		Body:     `return String.valueOf(Class.forName("HotTarget").getMethod("version").invoke(null));`,
	})
	if err != nil || v1Check.Status != "ok" {
		t.Fatalf("HotTarget v1 check failed: env=%+v err=%v", v1Check, err)
	}
	if d, ok := v1Check.Data.(JavaSnippetRunData); !ok || d.Result != "v1" {
		t.Fatalf("expected HotTarget v1, got %+v", v1Check.Data)
	}

	hsEnv, err := svc.ManageJavaInstrumentation(ctx, AdminActor(), site.ID, JavaInstrumentActionInput{
		Action:        "hotswap",
		ClassName:     "HotTarget",
		ClassBytesB64: base64.StdEncoding.EncodeToString(hotV2),
	})
	if err != nil || hsEnv.Status != "ok" {
		t.Fatalf("hotswap(v2) failed: env=%+v err=%v", hsEnv, err)
	}
	v2Check, err := svc.RunJavaSnippet(ctx, AdminActor(), site.ID, JavaSnippetRunInput{
		Template: "body",
		Body:     `return String.valueOf(Class.forName("HotTarget").getMethod("version").invoke(null));`,
	})
	if err != nil || v2Check.Status != "ok" {
		t.Fatalf("HotTarget v2 check failed: env=%+v err=%v", v2Check, err)
	}
	if d, ok := v2Check.Data.(JavaSnippetRunData); !ok || d.Result != "v2" {
		t.Fatalf("expected HotTarget v2 after hotswap, got %+v", v2Check.Data)
	}

	// Structural change error mapping -> hotswap_unsupported_change.
	hsBad, err := svc.ManageJavaInstrumentation(ctx, AdminActor(), site.ID, JavaInstrumentActionInput{
		Action:        "hotswap",
		ClassName:     "HotTarget",
		ClassBytesB64: base64.StdEncoding.EncodeToString(hotStructural),
	})
	if err != nil {
		t.Fatalf("hotswap(structural) RPC error: %v", err)
	}
	if hsBad.Status != "error" || hsBad.ErrorCode != "hotswap_unsupported_change" {
		t.Fatalf("expected hotswap_unsupported_change, got env=%+v", hsBad)
	}

	// 6. Test hostBridge capture_class_bytecode + RASP ClassFileTransformer registration, enumeration, and removal!
	regTr, err := svc.RunJavaSnippet(ctx, AdminActor(), site.ID, JavaSnippetRunInput{
		Template: "class",
		Source: `
import java.lang.instrument.ClassFileTransformer;
import java.lang.instrument.Instrumentation;
import java.security.ProtectionDomain;
public class DemoRaspTransformer implements ClassFileTransformer {
    public byte[] transform(ClassLoader l, String n, Class<?> c, ProtectionDomain pd, byte[] b) { return null; }
    public static String install(Object hostObj) throws Exception {
        Object[] holder = new Object[1];
        hostObj.equals(new Object[]{"get_runtime_control", holder});
        java.util.Map ctrl = (java.util.Map) holder[0];
        Instrumentation inst = (Instrumentation) ctrl.get("instrumentation");
        inst.addTransformer(new DemoRaspTransformer(), true);
        Object[] capHolder = new Object[2];
        boolean capOk = hostObj.equals(new Object[]{"capture_class_bytecode", Class.forName("HotTarget"), capHolder});
        byte[] capBytes = (byte[]) capHolder[0];
        return capOk + ":" + capHolder[1] + ":" + (capBytes != null ? capBytes.length : 0);
    }
}
`,
		ClassName: "DemoRaspTransformer",
	})
	if err != nil {
		t.Fatalf("compile DemoRaspTransformer: %v", err)
	}
	_ = regTr

	// Register DemoRaspTransformer cleanly using object_handle + hostBridge via snippet that obtains host via Reflection?
	// Even cleaner: invoke hostBridge directly through a tiny compiled class tested via java.code_exec.host exec_consumer!
	consumerSrc := `
import java.lang.instrument.ClassFileTransformer;
import java.lang.instrument.Instrumentation;
import java.security.ProtectionDomain;
import java.util.Map;
public class RaspTestConsumer implements ClassFileTransformer {
    public byte[] transform(ClassLoader l, String n, Class c, ProtectionDomain pd, byte[] b) { return null; }
    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (!"exec".equals(ctx[0]) || ctx.length < 4) return false;
        Map out = (Map) ctx[2];
        Map toolsCtx = (Map) ctx[3];
        Object host = toolsCtx.get("bridge");
        try {
            Object[] ctrlHolder = new Object[1];
            host.equals(new Object[]{"get_runtime_control", ctrlHolder});
            Map ctrl = (Map) ctrlHolder[0];
            Instrumentation inst = (Instrumentation) ctrl.get("instrumentation");
            inst.addTransformer(new RaspTestConsumer(), true);
            Object[] capHolder = new Object[2];
            boolean capOk = host.equals(new Object[]{"capture_class_bytecode", Class.forName("HotTarget"), capHolder});
            byte[] capBytes = (byte[]) capHolder[0];
            out.put("ok", capOk ? "1" : "0");
            out.put("cap_engine", String.valueOf(capHolder[1]));
            out.put("cap_len", String.valueOf(capBytes != null ? capBytes.length : 0));
            return true;
        } catch (Throwable t) {
            out.put("ok", "0");
            out.put("err", t.toString());
            return true;
        }
    }
}
`
	consumerBytes := compileJavaClassBytesForTest(t, javac17, "RaspTestConsumer", consumerSrc)
	call, err := svc.newRemotePluginClient(ctx, site.ID, 15*time.Second)
	if err != nil {
		t.Fatalf("newRemotePluginClient: %v", err)
	}
	defer call.cancel()
	execResp, err := svc.invokeJavaExecHost(call.ctx, call.site, call.keys, call.sess, map[string]any{
		"action":           []byte("exec_consumer"),
		"consumer_id":      []byte("rasp_test"),
		"consumer_payload": consumerBytes,
	}, 15000)
	if err != nil || !execResp.OK || ntlv.ScalarString(execResp.Data["ok"]) != "1" {
		t.Fatalf("exec_consumer capture & transformer install failed: resp=%+v err=%v", execResp, err)
	}
	if ntlv.ScalarString(execResp.Data["cap_engine"]) != "instrumentation" {
		t.Fatalf("expected cap_engine=instrumentation, got %+v", execResp.Data)
	}
	capLen := ntlv.ScalarString(execResp.Data["cap_len"])
	if capLen == "" || capLen == "0" {
		t.Fatalf("expected non-zero captured HotTarget bytecode length, got %+v", execResp.Data)
	}

	// Enumerate transformers via ManageJavaInstrumentation AND M5 InspectJavaInstrumentTransformers + MergeJavaContainerWithInstrumentTransformers.
	trListEnv, err := svc.ManageJavaInstrumentation(ctx, AdminActor(), site.ID, JavaInstrumentActionInput{
		Action: "transformers_list",
	})
	if err != nil || trListEnv.Status != "ok" {
		t.Fatalf("transformers_list failed: env=%+v err=%v", trListEnv, err)
	}
	trListMap, _ := trListEnv.Data.(map[string]any)
	rawTransformers, _ := trListMap["transformers"].([]any)
	foundRasp := false
	for _, item := range rawTransformers {
		if m, ok := item.(map[string]any); ok && ntlv.ScalarString(m["class_name"]) == "RaspTestConsumer" {
			foundRasp = true
		}
	}
	if !foundRasp {
		t.Fatalf("expected RaspTestConsumer in transformers_list, got %+v", trListMap)
	}

	if !svc.HasActiveJavaExecHost(site.ID) {
		t.Fatal("expected HasActiveJavaExecHost=true")
	}
	instSnap, err := svc.InspectJavaInstrumentTransformers(call.ctx, call.site, call.keys, call.sess)
	if err != nil || instSnap == nil || instSnap.Summary.TransformerCount == 0 {
		t.Fatalf("InspectJavaInstrumentTransformers failed: snap=%+v err=%v", instSnap, err)
	}
	mergedSnap := svc.MergeJavaContainerWithInstrumentTransformers(call.ctx, call.site, call.keys, call.sess, &javacontainer.SnapshotResponse{
		ContainerType: "agent",
		Components: []javacontainer.ComponentEntry{
			{Type: "agent", ContextPath: "/", Scope: "jvm", Name: "SelfAgent", ClassName: "com.example.SelfAgent"},
		},
	})
	if mergedSnap.Summary.AgentCount != 1 || mergedSnap.Summary.TransformerCount < 1 {
		t.Fatalf("unexpected merged snapshot summary: %+v", mergedSnap.Summary)
	}

	// Also verify JavaAgentContainerPlugin compiled class runs standalone inside target JVM.
	renamedContainer, entryContainer, err := javaclass.RandomizeClassName(agentContainerBytes, "Plugin")
	if err != nil {
		t.Fatalf("RandomizeClassName(JavaAgentContainerPlugin): %v", err)
	}
	cliContainer := javacontainer.NewLayerClient(call.sess, javacontainer.InternalAgentID, renamedContainer, entryContainer, true)
	containerSnap, err := cliContainer.Inspect(call.ctx, javacontainer.InspectRequest{})
	if err != nil {
		t.Fatalf("JavaAgentContainerPlugin standalone inspect failed: %v", err)
	}
	_ = containerSnap

	// Remove RaspTestConsumer via M5 RemoveJavaInstrumentTransformer and verify gone.
	afterRemoveSnap, err := svc.RemoveJavaInstrumentTransformer(call.ctx, call.site, call.keys, call.sess, javacontainer.RemoveRequest{
		Type:               "transformer",
		ContextPath:        "/",
		Scope:              "jvm",
		ClassName:          "RaspTestConsumer",
		RetransformClasses: []string{"HotTarget"},
		Force:              true,
	})
	if err != nil || !afterRemoveSnap.Removed {
		t.Fatalf("RemoveJavaInstrumentTransformer failed: snap=%+v err=%v", afterRemoveSnap, err)
	}
	for _, c := range afterRemoveSnap.Components {
		if c.ClassName == "RaspTestConsumer" {
			t.Fatalf("RaspTestConsumer still present after removal: %+v", c)
		}
	}
}

func TestJavaExecInstrumentJVMTIJNAFallbackAndHotSwapRealJVM(t *testing.T) {
	jdk8 := findJDK8HomeForInstrumentTest(t)
	setupM1CompiledLayerOverrides(t, jdk8)

	javagenDir := filepath.Join(repoRootDir(t), "build", "javagen")
	if _, err := os.Stat(filepath.Join(javagenDir, "javagen-cli.jar")); err != nil {
		t.Skipf("javagen-cli.jar not built at %s: %v", javagenDir, err)
	}
	t.Setenv("NOONE_JAVAGEN_DIR", javagenDir)

	jdk17 := findModernJDKHomeForInstrumentTest(t)
	t.Setenv("JAVA_HOME", jdk17)
	javac17 := filepath.Join(jdk17, "bin", "javac")

	hotV1 := compileJavaClassBytesForTest(t, javac17, "HotTarget",
		`public class HotTarget { public static String version() { return "jvmti-v1"; } }`)
	hotV2 := compileJavaClassBytesForTest(t, javac17, "HotTarget",
		`public class HotTarget { public static String version() { return "jvmti-v2"; } }`)

	psk := bytes.Repeat([]byte{0x4b}, 32)
	// allowAttachSelf=false -> VirtualMachine.attach is blocked on JDK 17.
	endpoint := startInstrumentTestJVM(t, jdk17, psk, false, map[string][]byte{"HotTarget": hotV1})

	svc, err := Open(Options{WorkspaceDir: t.TempDir()})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	ctx := t.Context()
	site, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:             "Instrument-JVMTI-JDK17",
		Runtime:          "java",
		Endpoint:         endpoint,
		PSKHex:           hex.EncodeToString(psk),
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	// Bootstrap via Channel 2 (jvmti_jna) — automatically installs slim JNA and acquires jvmtiEnv*.
	bootEnv, err := svc.ManageJavaInstrumentation(ctx, AdminActor(), site.ID, JavaInstrumentActionInput{
		Action:  "bootstrap",
		Channel: "jvmti_jna",
	})
	if err != nil || bootEnv.Status != "ok" {
		t.Fatalf("bootstrap(jvmti_jna) failed: env=%+v err=%v", bootEnv, err)
	}
	bm, _ := bootEnv.Data.(map[string]any)
	if ntlv.ScalarString(bm["control_kind"]) != "jvmti_jna" || ntlv.ScalarString(bm["jvmti_env_ptr"]) == "0" {
		t.Fatalf("expected control_kind=jvmti_jna and non-zero jvmti_env_ptr, got %+v", bm)
	}

	// transformers_list in jvmti_jna mode must return instrumentation_required.
	trEnv, err := svc.ManageJavaInstrumentation(ctx, AdminActor(), site.ID, JavaInstrumentActionInput{
		Action: "transformers_list",
	})
	if err != nil {
		t.Fatalf("transformers_list(jvmti_jna) RPC err: %v", err)
	}
	if trEnv.Status != "error" || trEnv.ErrorCode != "instrumentation_required" {
		t.Fatalf("expected instrumentation_required under jvmti_jna, got %+v", trEnv)
	}

	// Capture live bytecode via JVMTI ClassFileLoadHook + RetransformClasses.
	capConsumer := compileJavaClassBytesForTest(t, javac17, "JvmtiCaptureConsumer", `
import java.util.Map;
public class JvmtiCaptureConsumer {
    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (!"exec".equals(ctx[0]) || ctx.length < 4) return false;
        Map out = (Map) ctx[2];
        Object host = ((Map) ctx[3]).get("bridge");
        try {
            Object[] holder = new Object[2];
            boolean ok = host.equals(new Object[]{"capture_class_bytecode", Class.forName("HotTarget"), holder});
            byte[] raw = (byte[]) holder[0];
            out.put("ok", ok ? "1" : "0");
            out.put("engine", String.valueOf(holder[1]));
            out.put("len", String.valueOf(raw != null ? raw.length : 0));
            if (!ok) out.put("reason", String.valueOf(holder[1]));
            return true;
        } catch (Throwable t) {
            out.put("ok", "0");
            out.put("reason", t.toString());
            return true;
        }
    }
}
`)
	call, err := svc.newRemotePluginClient(ctx, site.ID, 15*time.Second)
	if err != nil {
		t.Fatalf("newRemotePluginClient: %v", err)
	}
	defer call.cancel()
	capResp, err := svc.invokeJavaExecHost(call.ctx, call.site, call.keys, call.sess, map[string]any{
		"action":           []byte("exec_consumer"),
		"consumer_id":      []byte("jvmti_cap"),
		"consumer_payload": capConsumer,
	}, 15000)
	if err != nil || !capResp.OK || ntlv.ScalarString(capResp.Data["ok"]) != "1" {
		t.Fatalf("JVMTI capture_class_bytecode failed: resp=%+v err=%v", capResp, err)
	}
	if ntlv.ScalarString(capResp.Data["engine"]) != "jvmti_jna" {
		t.Fatalf("expected engine=jvmti_jna, got %+v", capResp.Data)
	}

	// HotSwap HotTarget from jvmti-v1 -> jvmti-v2 via JVMTI RedefineClasses!
	hsEnv, err := svc.ManageJavaInstrumentation(ctx, AdminActor(), site.ID, JavaInstrumentActionInput{
		Action:        "hotswap",
		ClassName:     "HotTarget",
		ClassBytesB64: base64.StdEncoding.EncodeToString(hotV2),
	})
	if err != nil || hsEnv.Status != "ok" {
		t.Fatalf("JVMTI hotswap(v2) failed: env=%+v err=%v", hsEnv, err)
	}
	v2Check, err := svc.RunJavaSnippet(ctx, AdminActor(), site.ID, JavaSnippetRunInput{
		Template: "body",
		Body:     `return String.valueOf(Class.forName("HotTarget").getMethod("version").invoke(null));`,
	})
	if err != nil || v2Check.Status != "ok" {
		t.Fatalf("HotTarget jvmti-v2 check failed: env=%+v err=%v", v2Check, err)
	}
	if d, ok := v2Check.Data.(JavaSnippetRunData); !ok || d.Result != "jvmti-v2" {
		t.Fatalf("expected HotTarget jvmti-v2 after JVMTI hotswap, got %+v", v2Check.Data)
	}

	// Cross-thread regression: invoke capture_class_bytecode and hotswap concurrently from fresh threads
	// (validates dynamic per-thread JNIEnv* resolution via JavaVM->GetEnv instead of cached thread-local JNIEnv*).
	hotV3 := compileJavaClassBytesForTest(t, javac17, "HotTarget",
		`public class HotTarget { public static String version() { return "jvmti-v3"; } }`)
	crossThreadConsumer := compileJavaClassBytesForTest(t, javac17, "JvmtiCrossThreadConsumer", `
import java.util.LinkedHashMap;
import java.util.Map;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;
public class JvmtiCrossThreadConsumer implements Runnable {
    private int workerMode;
    private Object bridge;
    private CountDownLatch startGate;
    private String classBytesB64;
    private String[] errOut;
    private String[] threadOut;
    private int[] lenOut;

    public JvmtiCrossThreadConsumer() {}

    private JvmtiCrossThreadConsumer(int mode, Object bridge, CountDownLatch gate, String b64,
            String[] errOut, String[] threadOut, int[] lenOut) {
        this.workerMode = mode;
        this.bridge = bridge;
        this.startGate = gate;
        this.classBytesB64 = b64;
        this.errOut = errOut;
        this.threadOut = threadOut;
        this.lenOut = lenOut;
    }

    private static String scalarStr(Object v) throws Exception {
        if (v == null) return "";
        if (v instanceof byte[]) return new String((byte[]) v, "UTF-8");
        return String.valueOf(v);
    }

    public void run() {
        if (threadOut != null && threadOut.length > 0) {
            threadOut[0] = Thread.currentThread().getName();
        }
        try {
            if (startGate != null) {
                startGate.await(5, TimeUnit.SECONDS);
            }
            if (workerMode == 1) {
                for (int i = 0; i < 3; i++) {
                    Object[] holder = new Object[2];
                    boolean ok = bridge.equals(new Object[]{"capture_class_bytecode", Class.forName("HotTarget"), holder});
                    byte[] raw = (byte[]) holder[0];
                    if (!ok || raw == null || raw.length == 0 || !"jvmti_jna".equals(String.valueOf(holder[1]))) {
                        errOut[0] = "capture_iter_" + i + ":" + String.valueOf(holder[1]);
                        return;
                    }
                    lenOut[0] = raw.length;
                }
                return;
            }
            if (workerMode == 2) {
                Map layerArgs = new LinkedHashMap();
                layerArgs.put("action", "hotswap");
                layerArgs.put("class_name", "HotTarget");
                layerArgs.put("class_bytes_b64", classBytesB64);
                Map execReq = new LinkedHashMap();
                execReq.put("action", "layer_exec");
                execReq.put("layer_id", "java.code_exec.instrument");
                execReq.put("layer_args", layerArgs);
                Map execOut = new LinkedHashMap();
                boolean ok = bridge.equals(new Object[]{"exec", execReq, execOut});
                if (!ok || !"1".equals(String.valueOf(execOut.get("ok"))) || !"jvmti_jna".equals(String.valueOf(execOut.get("channel")))) {
                    errOut[0] = "hotswap:" + execOut.get("error_code") + ":" + execOut.get("error_message");
                }
                return;
            }
            if (workerMode == 3) {
                Object[] holder = new Object[2];
                boolean ok = bridge.equals(new Object[]{"capture_class_bytecode", Class.forName("HotTarget"), holder});
                byte[] raw = (byte[]) holder[0];
                if (!ok || raw == null || raw.length == 0 || !"jvmti_jna".equals(String.valueOf(holder[1]))) {
                    errOut[0] = "capture3:" + String.valueOf(holder[1]);
                    return;
                }
                lenOut[0] = raw.length;
            }
        } catch (Throwable t) {
            errOut[0] = t.toString();
        }
    }

    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (!"exec".equals(ctx[0]) || ctx.length < 4) return false;
        Map args = (Map) ctx[1];
        Map out = (Map) ctx[2];
        Object br = ((Map) ctx[3]).get("bridge");
        String b64;
        try {
            b64 = scalarStr(args.get("class_bytes_b64"));
        } catch (Exception e) {
            out.put("ok", "0");
            out.put("reason", e.toString());
            return true;
        }
        CountDownLatch gate = new CountDownLatch(1);
        String[] capErr = new String[1];
        String[] hsErr = new String[1];
        String[] capThreadName = new String[1];
        String[] hsThreadName = new String[1];
        int[] capLen = new int[1];

        Thread tCap = new Thread(new JvmtiCrossThreadConsumer(1, br, gate, null, capErr, capThreadName, capLen), "jvmti-cross-cap");
        Thread tHs = new Thread(new JvmtiCrossThreadConsumer(2, br, gate, b64, hsErr, hsThreadName, null), "jvmti-cross-hs");
        tCap.start();
        tHs.start();
        gate.countDown();
        try {
            tCap.join(10000);
            tHs.join(10000);
        } catch (InterruptedException ie) {
            Thread.currentThread().interrupt();
            out.put("ok", "0");
            out.put("reason", "interrupted");
            return true;
        }
        if (capErr[0] != null || hsErr[0] != null) {
            out.put("ok", "0");
            out.put("reason", "cap=" + capErr[0] + ";hs=" + hsErr[0]);
            return true;
        }

        String[] cap3Err = new String[1];
        String[] cap3ThreadName = new String[1];
        int[] cap3Len = new int[1];
        Thread tCap3 = new Thread(new JvmtiCrossThreadConsumer(3, br, null, null, cap3Err, cap3ThreadName, cap3Len), "jvmti-cross-cap3");
        tCap3.start();
        try {
            tCap3.join(10000);
        } catch (InterruptedException ie) {
            Thread.currentThread().interrupt();
            out.put("ok", "0");
            out.put("reason", "interrupted3");
            return true;
        }
        if (cap3Err[0] != null) {
            out.put("ok", "0");
            out.put("reason", cap3Err[0]);
            return true;
        }

        out.put("ok", "1");
        out.put("cap_thread", String.valueOf(capThreadName[0]));
        out.put("hs_thread", String.valueOf(hsThreadName[0]));
        out.put("cap3_thread", String.valueOf(cap3ThreadName[0]));
        out.put("cap_len", String.valueOf(capLen[0]));
        out.put("cap3_len", String.valueOf(cap3Len[0]));
        return true;
    }
}
`)
	crossCall, err := svc.newRemotePluginClient(ctx, site.ID, 15*time.Second)
	if err != nil {
		t.Fatalf("newRemotePluginClient(crossThread): %v", err)
	}
	defer crossCall.cancel()
	crossResp, err := svc.invokeJavaExecHost(crossCall.ctx, crossCall.site, crossCall.keys, crossCall.sess, map[string]any{
		"action":           []byte("exec_consumer"),
		"consumer_id":      []byte("jvmti_cross_thread"),
		"consumer_payload": crossThreadConsumer,
		"consumer_args": map[string]any{
			"class_bytes_b64": []byte(base64.StdEncoding.EncodeToString(hotV3)),
		},
	}, 15000)
	if err != nil || !crossResp.OK || ntlv.ScalarString(crossResp.Data["ok"]) != "1" {
		t.Fatalf("JVMTI cross-thread capture/hotswap failed: resp=%+v err=%v", crossResp, err)
	}
	v3Check, err := svc.RunJavaSnippet(ctx, AdminActor(), site.ID, JavaSnippetRunInput{
		Template: "body",
		Body:     `return String.valueOf(Class.forName("HotTarget").getMethod("version").invoke(null));`,
	})
	if err != nil || v3Check.Status != "ok" {
		t.Fatalf("HotTarget jvmti-v3 check failed: env=%+v err=%v", v3Check, err)
	}
	if d, ok := v3Check.Data.(JavaSnippetRunData); !ok || d.Result != "jvmti-v3" {
		t.Fatalf("expected HotTarget jvmti-v3 after cross-thread JVMTI hotswap, got %+v", v3Check.Data)
	}

	// JPMS open via Unsafe fallback (without Instrumentation).
	jpmsEnv, err := svc.ManageJavaInstrumentation(ctx, AdminActor(), site.ID, JavaInstrumentActionInput{
		Action:  "jpms_open",
		Module:  "java.base",
		Package: "java.lang",
	})
	if err != nil || jpmsEnv.Status != "ok" {
		t.Fatalf("jpms_open(unsafe fallback) failed: env=%+v err=%v", jpmsEnv, err)
	}
	jm, _ := jpmsEnv.Data.(map[string]any)
	if ntlv.ScalarString(jm["method"]) != "unsafe_impl_add_opens" {
		t.Fatalf("expected unsafe_impl_add_opens, got %+v", jm)
	}
}

func TestJavaCodeExecJarHostServiceLoaderSPIAndSecurityManagerRealJVM(t *testing.T) {
	jdk8 := findJDK8HomeForInstrumentTest(t)
	compiled, _ := setupM1CompiledLayerOverrides(t, jdk8)

	javagenDir := filepath.Join(repoRootDir(t), "build", "javagen")
	if _, err := os.Stat(filepath.Join(javagenDir, "javagen-cli.jar")); err != nil {
		t.Skipf("javagen-cli.jar not built at %s: %v", javagenDir, err)
	}
	t.Setenv("NOONE_JAVAGEN_DIR", javagenDir)

	jdk17 := findModernJDKHomeForInstrumentTest(t)
	t.Setenv("JAVA_HOME", jdk17)
	javac17 := filepath.Join(jdk17, "bin", "javac")

	// Compile SPI interface + two providers into separate JARs (one memory, one disk).
	spiDir := t.TempDir()
	ifaceSrc := filepath.Join(spiDir, "spi", "Greeter.java")
	provASrc := filepath.Join(spiDir, "spia", "MemGreeter.java")
	provBSrc := filepath.Join(spiDir, "spib", "DiskGreeter.java")
	for _, p := range []string{ifaceSrc, provASrc, provBSrc} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(ifaceSrc, []byte(`package spi; public interface Greeter { String greet(); }`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(provASrc, []byte(`package spia; public class MemGreeter implements spi.Greeter { public String greet() { return "mem-spi"; } }`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(provBSrc, []byte(`package spib; public class DiskGreeter implements spi.Greeter { public String greet() { return "disk-spi"; } }`), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(javac17, "-source", "1.8", "-target", "1.8", "-d", spiDir, ifaceSrc, provASrc, provBSrc).CombinedOutput(); err != nil {
		t.Fatalf("compile SPI classes failed: %v\n%s", err, string(out))
	}

	ifaceBytes, err := os.ReadFile(filepath.Join(spiDir, "spi", "Greeter.class"))
	if err != nil {
		t.Fatal(err)
	}
	memProvBytes, err := os.ReadFile(filepath.Join(spiDir, "spia", "MemGreeter.class"))
	if err != nil {
		t.Fatal(err)
	}
	diskProvBytes, err := os.ReadFile(filepath.Join(spiDir, "spib", "DiskGreeter.class"))
	if err != nil {
		t.Fatal(err)
	}

	memJar := buildTestJARBytes(t, map[string][]byte{
		"META-INF/MANIFEST.MF":          []byte("Manifest-Version: 1.0\r\n\r\n"),
		"spi/Greeter.class":             ifaceBytes,
		"spia/MemGreeter.class":         memProvBytes,
		"META-INF/services/spi.Greeter": []byte("spia.MemGreeter\n"),
	})
	diskJar := buildTestJARBytes(t, map[string][]byte{
		"META-INF/MANIFEST.MF":          []byte("Manifest-Version: 1.0\r\n\r\n"),
		"spib/DiskGreeter.class":        diskProvBytes,
		"META-INF/services/spi.Greeter": []byte("spib.DiskGreeter\n"),
	})
	diskJarPath := filepath.Join(spiDir, "disk-spi.jar")
	if err := os.WriteFile(diskJarPath, diskJar, 0o600); err != nil {
		t.Fatal(err)
	}

	psk := bytes.Repeat([]byte{0x6d}, 32)
	dummyTarget := compileJavaClassBytesForTest(t, javac17, "HotTarget", `public class HotTarget { public static String version() { return "spi"; } }`)
	endpoint := startInstrumentTestJVM(t, jdk17, psk, true, map[string][]byte{"HotTarget": dummyTarget})

	svc, err := Open(Options{WorkspaceDir: t.TempDir()})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	ctx := t.Context()
	site, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:             "JAR-SPI-JDK17",
		Runtime:          "java",
		Endpoint:         endpoint,
		PSKHex:           hex.EncodeToString(psk),
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	// Mount memory JAR (contains spi.Greeter + spia.MemGreeter).
	memEnv, err := svc.LoadJavaJAR(ctx, AdminActor(), site.ID, JavaJARLoadInput{
		Action:      "load_memory",
		JarBytesB64: base64.StdEncoding.EncodeToString(memJar),
		Label:       "mem-spi.jar",
	})
	if err != nil || memEnv.Status != "ok" {
		t.Fatalf("LoadJavaJAR(mem-spi) failed: env=%+v err=%v", memEnv, err)
	}
	memData, ok := memEnv.Data.(map[string]any)
	if !ok {
		t.Fatalf("expected map data from LoadJavaJAR(mem-spi), got %T", memEnv.Data)
	}
	memJarID := ntlv.ScalarString(memData["jar_id"])

	// Mount disk JAR (depends on memJarID for spi.Greeter interface).
	diskEnv, err := svc.LoadJavaJAR(ctx, AdminActor(), site.ID, JavaJARLoadInput{
		Action: "load_disk",
		Path:   diskJarPath,
		Label:  "disk-spi.jar",
		Parent: &javaexec.ParentSpec{Kind: "jar", JarID: memJarID},
	})
	if err != nil || diskEnv.Status != "ok" {
		t.Fatalf("LoadJavaJAR(disk-spi) failed: env=%+v err=%v", diskEnv, err)
	}
	diskData, ok := diskEnv.Data.(map[string]any)
	if !ok {
		t.Fatalf("expected map data from LoadJavaJAR(disk-spi), got %T", diskEnv.Data)
	}
	diskJarID := ntlv.ScalarString(diskData["jar_id"])

	// Run snippet with composite multi-JAR parent (kind="jars") invoking ServiceLoader.load!
	spiRun, err := svc.RunJavaSnippet(ctx, AdminActor(), site.ID, JavaSnippetRunInput{
		Template: "body",
		Imports:  []string{"java.util.ServiceLoader", "java.util.ArrayList", "java.util.Collections", "spi.Greeter"},
		Body: `
ClassLoader cl = this.getClass().getClassLoader();
ServiceLoader<Greeter> sl = ServiceLoader.load(Greeter.class, cl);
ArrayList<String> out = new ArrayList<String>();
for (Greeter g : sl) { out.add(g.greet()); }
Collections.sort(out);
return String.join(",", out);
`,
		Parent: &javaexec.ParentSpec{Kind: "jars", JarIDs: []string{memJarID, diskJarID}},
	})
	if err != nil || spiRun.Status != "ok" {
		t.Fatalf("RunJavaSnippet ServiceLoader SPI failed: env=%+v err=%v", spiRun, err)
	}
	if d, ok := spiRun.Data.(JavaSnippetRunData); !ok || d.Result != "disk-spi,mem-spi" {
		t.Fatalf("expected ServiceLoader SPI result 'disk-spi,mem-spi', got %+v", spiRun.Data)
	}

	// Also verify ServiceLoader.load(Greeter.class) via TCCL when invoking a JAR main class with parent_kind="jars".
	mainSrc := filepath.Join(spiDir, "spimain", "SpiMain.java")
	if err := os.MkdirAll(filepath.Dir(mainSrc), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mainSrc, []byte(`package spimain;
import java.util.*;
import spi.Greeter;
public class SpiMain {
    public static void main(String[] args) {
        ServiceLoader<Greeter> sl = ServiceLoader.load(Greeter.class);
        ArrayList<String> out = new ArrayList<String>();
        for (Greeter g : sl) out.add(g.greet());
        Collections.sort(out);
        System.out.print(String.join(",", out));
    }
}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(javac17, "-source", "1.8", "-target", "1.8", "-cp", spiDir, "-d", spiDir, mainSrc).CombinedOutput(); err != nil {
		t.Fatalf("compile SpiMain failed: %v\n%s", err, string(out))
	}
	mainClassBytes, err := os.ReadFile(filepath.Join(spiDir, "spimain", "SpiMain.class"))
	if err != nil {
		t.Fatal(err)
	}
	mainJar := buildTestJARBytes(t, map[string][]byte{
		"META-INF/MANIFEST.MF":  []byte("Manifest-Version: 1.0\r\nMain-Class: spimain.SpiMain\r\n\r\n"),
		"spimain/SpiMain.class": mainClassBytes,
	})
	mainEnv, err := svc.LoadJavaJAR(ctx, AdminActor(), site.ID, JavaJARLoadInput{
		Action:      "load_memory",
		JarBytesB64: base64.StdEncoding.EncodeToString(mainJar),
		Label:       "main-spi.jar",
		Parent:      &javaexec.ParentSpec{Kind: "jars", JarIDs: []string{memJarID, diskJarID}},
	})
	if err != nil || mainEnv.Status != "ok" {
		t.Fatalf("LoadJavaJAR(main-spi) failed: env=%+v err=%v", mainEnv, err)
	}
	mainData, ok := mainEnv.Data.(map[string]any)
	if !ok {
		t.Fatalf("expected map data from LoadJavaJAR(main-spi), got %T", mainEnv.Data)
	}
	mainJarID := ntlv.ScalarString(mainData["jar_id"])
	invMainEnv, err := svc.InvokeJavaJAR(ctx, AdminActor(), site.ID, JavaJARInvokeInput{
		Action: "run_main",
		JarID:  mainJarID,
	})
	if err != nil || invMainEnv.Status != "ok" {
		t.Fatalf("InvokeJavaJAR(run_main SpiMain) failed: env=%+v err=%v", invMainEnv, err)
	}
	invMainData, ok := invMainEnv.Data.(map[string]any)
	if !ok {
		t.Fatalf("expected map data from InvokeJavaJAR(run_main SpiMain), got %T", invMainEnv.Data)
	}
	if got := ntlv.ScalarString(invMainData["stdout"]); got != "disk-spi,mem-spi" {
		t.Fatalf("expected SpiMain stdout 'disk-spi,mem-spi', got %q (data=%+v)", got, invMainEnv.Data)
	}

	// Verify disk JAR resource URLs do not use jar:file: (avoids JarFileFactory caching)
	// and immediately fail openStream() once unloaded.
	diskURLConsumer := compileJavaClassBytesForTest(t, javac17, "DiskJarURLUnloadCheck", `
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.net.URL;
import java.util.Enumeration;
import java.util.LinkedHashMap;
import java.util.Map;
public class DiskJarURLUnloadCheck {
    private static String readAllUtf8(InputStream is) throws IOException {
        ByteArrayOutputStream bos = new ByteArrayOutputStream();
        byte[] buf = new byte[256];
        int n;
        while ((n = is.read(buf)) >= 0) bos.write(buf, 0, n);
        is.close();
        return new String(bos.toByteArray(), "UTF-8").trim();
    }
    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (!"exec".equals(ctx[0]) || ctx.length < 4) return false;
        Map args = (Map) ctx[1];
        Map out = (Map) ctx[2];
        Object bridge = ((Map) ctx[3]).get("bridge");
        Object rawId = args.get("disk_jar_id");
        String diskJarId;
        try {
            diskJarId = (rawId instanceof byte[]) ? new String((byte[]) rawId, "UTF-8") : String.valueOf(rawId);
        } catch (Exception e) {
            out.put("ok", "0");
            out.put("reason", e.toString());
            return true;
        }
        try {
            Object[] holder = new Object[1];
            if (!bridge.equals(new Object[]{"get_jar", diskJarId, holder}) || !(holder[0] instanceof Object[])) {
                out.put("ok", "0");
                out.put("reason", "get_jar_failed");
                return true;
            }
            ClassLoader diskLoader = (ClassLoader) ((Object[]) holder[0])[0];
            Enumeration urls = diskLoader.getResources("META-INF/services/spi.Greeter");
            URL diskUrl = null;
            String proto = null;
            while (urls != null && urls.hasMoreElements()) {
                URL u = (URL) urls.nextElement();
                if ("jar".equalsIgnoreCase(u.getProtocol())) {
                    out.put("ok", "0");
                    out.put("reason", "unexpected_jar_protocol:" + u.toExternalForm());
                    return true;
                }
                String content = readAllUtf8(u.openStream());
                if ("spib.DiskGreeter".equals(content)) {
                    diskUrl = u;
                    proto = u.getProtocol();
                }
            }
            if (diskUrl == null) {
                out.put("ok", "0");
                out.put("reason", "disk_url_not_found");
                return true;
            }

            Map unloadArgs = new LinkedHashMap();
            unloadArgs.put("action", "unload");
            unloadArgs.put("jar_id", diskJarId);
            unloadArgs.put("force", "1");
            Map execReq = new LinkedHashMap();
            execReq.put("action", "layer_exec");
            execReq.put("layer_id", "java.code_exec.jar.host");
            execReq.put("layer_args", unloadArgs);
            Map execOut = new LinkedHashMap();
            if (!bridge.equals(new Object[]{"exec", execReq, execOut}) || !"1".equals(String.valueOf(execOut.get("ok")))) {
                out.put("ok", "0");
                out.put("reason", "unload_failed:" + execOut.get("error_code") + ":" + execOut.get("error_message"));
                return true;
            }

            boolean threw = false;
            try {
                InputStream after = diskUrl.openStream();
                after.close();
            } catch (IOException expected) {
                threw = true;
            }
            if (!threw) {
                out.put("ok", "0");
                out.put("reason", "url_still_readable_after_unload");
                return true;
            }
            out.put("ok", "1");
            out.put("protocol", proto);
            return true;
        } catch (Throwable t) {
            out.put("ok", "0");
            out.put("reason", t.toString());
            return true;
        }
    }
}
`)
	urlCall, err := svc.newRemotePluginClient(ctx, site.ID, 15*time.Second)
	if err != nil {
		t.Fatalf("newRemotePluginClient(diskURL): %v", err)
	}
	defer urlCall.cancel()
	urlResp, err := svc.invokeJavaExecHost(urlCall.ctx, urlCall.site, urlCall.keys, urlCall.sess, map[string]any{
		"action":           []byte("exec_consumer"),
		"consumer_id":      []byte("disk_jar_url_unload"),
		"consumer_payload": diskURLConsumer,
		"consumer_args": map[string]any{
			"disk_jar_id": []byte(diskJarID),
		},
	}, 15000)
	if err != nil || !urlResp.OK || ntlv.ScalarString(urlResp.Data["ok"]) != "1" {
		t.Fatalf("disk JAR URL unload check failed: resp=%+v err=%v", urlResp, err)
	}
	if err := os.Remove(diskJarPath); err != nil {
		t.Fatalf("remove disk JAR after unload failed: %v", err)
	}

	// Verify SecurityManager degradation on memory JAR findResource while getResourceAsStream stays intact.
	smDir := t.TempDir()
	hostBytes, _, err := javaclass.RandomizeClassName(compiled[assets.PluginIDJavaCodeExecHost], "Plugin")
	if err != nil {
		t.Fatal(err)
	}
	jarHostBytes, _, err := javaclass.RandomizeClassName(compiled[assets.PluginIDJavaCodeExecJarHost], "Plugin")
	if err != nil {
		t.Fatal(err)
	}
	smSrc := filepath.Join(smDir, "SecMgrMemJarCheck.java")
	if err := os.WriteFile(smSrc, []byte(`
import java.io.ByteArrayOutputStream;
import java.io.FileInputStream;
import java.io.InputStream;
import java.net.NetPermission;
import java.net.URL;
import java.security.Permission;
import java.util.LinkedHashMap;
import java.util.Map;

public class SecMgrMemJarCheck extends ClassLoader {
    private static byte[] readFile(String p) throws Exception {
        FileInputStream fis = new FileInputStream(p);
        ByteArrayOutputStream bos = new ByteArrayOutputStream();
        byte[] buf = new byte[4096];
        int n;
        while ((n = fis.read(buf)) >= 0) bos.write(buf, 0, n);
        fis.close();
        return bos.toByteArray();
    }
    private Class def(byte[] b) { return defineClass(null, b, 0, b.length); }
    public static void main(String[] args) throws Exception {
        SecMgrMemJarCheck loader = new SecMgrMemJarCheck();
        Object host = loader.def(readFile(args[0])).newInstance();
        byte[] jarHostBytes = readFile(args[1]);
        byte[] memJarBytes = readFile(args[2]);

        Map loadArgs = new LinkedHashMap();
        loadArgs.put("action", "load_memory");
        loadArgs.put("jar_bytes", memJarBytes);
        Map execArgs = new LinkedHashMap();
        execArgs.put("action", "layer_exec");
        execArgs.put("layer_id", "java.code_exec.jar.host");
        execArgs.put("layer_ver", "1.0.0");
        execArgs.put("layer_payload", jarHostBytes);
        execArgs.put("layer_args", loadArgs);
        Map loadOut = new LinkedHashMap();
        host.equals(new Object[]{"exec", execArgs, loadOut});
        String jarId = String.valueOf(loadOut.get("jar_id"));
        Object[] jarHolder = new Object[1];
        host.equals(new Object[]{"get_jar", jarId, jarHolder});
        ClassLoader jarLoader = (ClassLoader) ((Object[]) jarHolder[0])[0];

        System.setSecurityManager(new SecurityManager() {
            public void checkPermission(Permission perm) {
                if (perm instanceof NetPermission && "specifyStreamHandler".equals(perm.getName())) {
                    throw new SecurityException("blocked specifyStreamHandler");
                }
            }
        });

        URL degradedUrl = jarLoader.getResource("META-INF/services/spi.Greeter");
        InputStream stream = jarLoader.getResourceAsStream("META-INF/services/spi.Greeter");
        if (degradedUrl != null) {
            throw new AssertionError("expected null URL when SecurityManager blocks specifyStreamHandler");
        }
        if (stream == null) {
            throw new AssertionError("expected getResourceAsStream to continue working when SecurityManager blocks URL handler");
        }
        ByteArrayOutputStream sb = new ByteArrayOutputStream();
        byte[] buf = new byte[256];
        int n;
        while ((n = stream.read(buf)) >= 0) sb.write(buf, 0, n);
        stream.close();
        String content = new String(sb.toByteArray(), "UTF-8").trim();
        if (!"spia.MemGreeter".equals(content)) {
            throw new AssertionError("unexpected stream content: " + content);
        }
        System.out.println("SM_OK");
    }
}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	hostPath := filepath.Join(smDir, "host.class")
	jarHostPath := filepath.Join(smDir, "jarhost.class")
	memJarPath := filepath.Join(smDir, "mem.jar")
	if err := os.WriteFile(hostPath, hostBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(jarHostPath, jarHostBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(memJarPath, memJar, 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(javac17, "-d", smDir, smSrc).CombinedOutput(); err != nil {
		t.Fatalf("compile SecMgrMemJarCheck failed: %v\n%s", err, string(out))
	}
	smOut, err := exec.Command(filepath.Join(jdk17, "bin", "java"), "-Djava.security.manager=allow", "-cp", smDir, "SecMgrMemJarCheck", hostPath, jarHostPath, memJarPath).CombinedOutput()
	if err != nil || !strings.Contains(string(smOut), "SM_OK") {
		t.Fatalf("SecMgrMemJarCheck failed: err=%v\n%s", err, string(smOut))
	}
}
