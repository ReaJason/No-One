package app_test

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/sessiontest"
	"noone/internal/dbmanager"
	"noone/internal/javaexec"
	"noone/internal/javagen"
	"noone/internal/javainspector"
	"noone/internal/store"
)

func evalRealTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if realDir, err := filepath.EvalSymlinks(dir); err == nil && realDir != "" {
		return realDir
	}
	return dir
}

func repoRootForJavaExecTest(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot resolve test file path")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", ".."))
}

func startRealJavaNNEPServer(t *testing.T, javaHome string, psk []byte) string {
	t.Helper()
	javacName := "javac"
	javaName := "java"
	if runtime.GOOS == "windows" {
		javacName = "javac.exe"
		javaName = "java.exe"
	}
	javacBin := filepath.Join(javaHome, "bin", javacName)
	javaBin := filepath.Join(javaHome, "bin", javaName)
	if _, err := os.Stat(javacBin); err != nil {
		t.Skipf("javac not available at %s: %v", javacBin, err)
	}
	root := repoRootForJavaExecTest(t)
	connClass := filepath.Join(root, "internal", "assets", "dist", "NoOneConnector.class")
	if _, err := os.Stat(connClass); err != nil {
		t.Fatalf("missing NoOneConnector.class at %s: %v", connClass, err)
	}

	tmpDir := t.TempDir()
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

public class RealNNEPServer extends ClassLoader {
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
        byte[] connBytes = readFile(args[0]);
        byte[] psk = hexDecode(args[1]);
        Class cls = new RealNNEPServer().loadConn(connBytes);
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
	srcFile := filepath.Join(tmpDir, "RealNNEPServer.java")
	if err := os.WriteFile(srcFile, []byte(harnessSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	compileCmd := exec.Command(javacBin, "-d", tmpDir, srcFile)
	if out, err := compileCmd.CombinedOutput(); err != nil {
		t.Fatalf("compile RealNNEPServer failed: %v\n%s", err, string(out))
	}

	ctx, cancel := context.WithCancel(context.Background()) //nolint:usetesting // subprocess lifecycle is managed by t.Cleanup; t.Context() cancels before t.Cleanup
	cmd := exec.CommandContext(ctx, javaBin, "-cp", tmpDir, "RealNNEPServer", connClass, hex.EncodeToString(psk))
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
			line := sc.Text()
			if port, ok := strings.CutPrefix(line, "READY:"); ok {
				readyCh <- port
				return
			}
		}
		readyCh <- ""
	}()

	select {
	case port := <-readyCh:
		if port == "" {
			t.Fatalf("RealNNEPServer exited before READY; stderr:\n%s", stderrBuf.String())
		}
		return "http://127.0.0.1:" + port + "/nnep"
	case <-time.After(15 * time.Second):
		t.Fatalf("timed out waiting for RealNNEPServer READY; stderr:\n%s", stderrBuf.String())
		return ""
	}
}

// padClassWithCustomAttribute inserts a spec-valid class-level custom attribute
// into a compiled JVM .class byte slice so total size exceeds 512 KiB.
func padClassWithCustomAttribute(t *testing.T, raw []byte, padLen int) []byte {
	t.Helper()
	if len(raw) < 10 || binary.BigEndian.Uint32(raw[0:4]) != 0xCAFEBABE {
		t.Fatal("invalid classfile input")
	}
	// Parse just enough to find the end of constant pool and insert one Utf8 entry "NoOnePad",
	// or simpler: reuse an existing Utf8 entry index (e.g. "Code" or class attr) as attribute_name_index.
	cpCount := int(binary.BigEndian.Uint16(raw[8:10]))
	pos := 10
	utf8Idx := uint16(0)
	for i := 1; i < cpCount; i++ {
		tag := raw[pos]
		pos++
		switch tag {
		case 1: // Utf8
			l := int(binary.BigEndian.Uint16(raw[pos : pos+2]))
			pos += 2
			s := string(raw[pos : pos+l])
			if s == "SourceFile" || (utf8Idx == 0 && s != "" && s != "Code") {
				utf8Idx = uint16(i)
			}
			pos += l
		case 7, 8, 16, 19, 20:
			pos += 2
		case 15:
			pos += 3
		case 3, 4, 9, 10, 11, 12, 17, 18:
			pos += 4
		case 5, 6:
			pos += 8
			i++
		default:
			t.Fatalf("unexpected constant pool tag %d at %d", tag, pos-1)
		}
	}
	if utf8Idx == 0 {
		t.Fatal("could not find suitable Utf8 constant pool entry")
	}
	// Build a minimal valid Java 1.5 class with a class-level custom attribute instead?
	// Even cleaner: append an unknown attribute at the END of the class attributes table by
	// walking access/this/super/interfaces/fields/methods to attributes_count!
	pos += 6 // access_flags, this_class, super_class
	ifCount := int(binary.BigEndian.Uint16(raw[pos : pos+2]))
	pos += 2 + ifCount*2
	skipMembers := func() {
		count := int(binary.BigEndian.Uint16(raw[pos : pos+2]))
		pos += 2
		for range count {
			pos += 6 // access, name, desc
			ac := int(binary.BigEndian.Uint16(raw[pos : pos+2]))
			pos += 2
			for range ac {
				al := int(binary.BigEndian.Uint32(raw[pos+2 : pos+6]))
				pos += 6 + al
			}
		}
	}
	skipMembers() // fields
	skipMembers() // methods
	attrCountOffset := pos
	oldAttrCount := binary.BigEndian.Uint16(raw[attrCountOffset : attrCountOffset+2])

	var out bytes.Buffer
	out.Write(raw[:attrCountOffset])
	_ = binary.Write(&out, binary.BigEndian, oldAttrCount+1)
	out.Write(raw[attrCountOffset+2:])
	// Append valid custom attribute {name_index, length, zero payload}.
	// Avoid reusing SourceFile (expects 2 bytes); use a fresh Utf8 entry if possible,
	// or simply pick any existing non-standard Utf8 (class name works — JVM ignores unknown attr names!).
	// Scan CP again for "this" class or any string that isn't a standard JVM attr name.
	standard := map[string]bool{
		"Code": true, "SourceFile": true, "ConstantValue": true, "Exceptions": true,
		"InnerClasses": true, "EnclosingMethod": true, "Synthetic": true, "Signature": true,
		"LineNumberTable": true, "LocalVariableTable": true, "LocalVariableTypeTable": true,
		"Deprecated": true, "RuntimeVisibleAnnotations": true, "RuntimeInvisibleAnnotations": true,
		"StackMapTable": true, "BootstrapMethods": true, "NestHost": true, "NestMembers": true,
	}
	pos = 10
	customIdx := uint16(0)
	for i := 1; i < cpCount; i++ {
		tag := raw[pos]
		pos++
		switch tag {
		case 1:
			l := int(binary.BigEndian.Uint16(raw[pos : pos+2]))
			pos += 2
			rawStr := raw[pos : pos+l]
			if !standard[string(rawStr)] {
				customIdx = uint16(i)
			}
			pos += l
		case 7, 8, 16, 19, 20:
			pos += 2
		case 15:
			pos += 3
		case 3, 4, 9, 10, 11, 12, 17, 18:
			pos += 4
		case 5, 6:
			pos += 8
			i++
		}
	}
	if customIdx == 0 {
		t.Fatal("no non-standard Utf8 entry found")
	}
	_ = binary.Write(&out, binary.BigEndian, customIdx)
	_ = binary.Write(&out, binary.BigEndian, uint32(padLen))
	out.Write(make([]byte, padLen))
	return out.Bytes()
}

func resolveTestJDKHome(t *testing.T) string {
	t.Helper()
	javacName := "javac"
	javaName := "java"
	if runtime.GOOS == "windows" {
		javacName = "javac.exe"
		javaName = "java.exe"
	}
	candidates := []string{
		os.Getenv("NOONE_TEST_JAVA_HOME"),
		os.Getenv("JAVA_HOME"),
		"/Library/Java/JavaVirtualMachines/zulu-17.jdk/Contents/Home",
	}
	if p, err := exec.LookPath(javacName); err == nil {
		if resolved, rerr := filepath.EvalSymlinks(p); rerr == nil {
			p = resolved
		}
		candidates = append(candidates, filepath.Dir(filepath.Dir(p)))
	}
	for _, c := range candidates {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(c, "bin", javacName)); err != nil {
			continue
		}
		if _, err := os.Stat(filepath.Join(c, "bin", javaName)); err != nil {
			continue
		}
		return c
	}
	t.Skip("no JDK (java + javac) found in NOONE_TEST_JAVA_HOME, JAVA_HOME, or PATH")
	return ""
}

func resolveTestJavagenDir(t *testing.T) string {
	t.Helper()
	if envDir := strings.TrimSpace(os.Getenv("NOONE_JAVAGEN_DIR")); envDir != "" {
		if _, err := os.Stat(filepath.Join(envDir, "javagen-cli.jar")); err == nil {
			return envDir
		}
	}
	root := repoRootForJavaExecTest(t)
	defDir := filepath.Join(root, "build", "javagen")
	if _, err := os.Stat(filepath.Join(defDir, "javagen-cli.jar")); err == nil {
		return defDir
	}
	t.Skipf("build/javagen not present (set NOONE_JAVAGEN_DIR or run ./scripts/build-javagen.sh)")
	return ""
}

func TestJavaCodeExecRealJVMAndECJ(t *testing.T) {
	javagenDir := resolveTestJavagenDir(t)
	t.Setenv("NOONE_JAVAGEN_DIR", javagenDir)
	if !javagen.DefaultRunner().Status().Available {
		t.Fatalf("javagen runner unavailable at %s: %s", javagenDir, javagen.DefaultRunner().Status().Reason)
	}

	jdk17 := resolveTestJDKHome(t)
	t.Setenv("JAVA_HOME", jdk17)

	psk := bytes.Repeat([]byte{0x42}, 32)
	endpoint := startRealJavaNNEPServer(t, jdk17, psk)

	svc, err := app.Open(app.Options{WorkspaceDir: t.TempDir()})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	ctx := t.Context()
	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:             "RealJavaExec-17",
		Runtime:          "java",
		Endpoint:         endpoint,
		PSKHex:           hex.EncodeToString(psk),
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	// 1. Probe
	probeEnv, err := svc.ProbeJavaCodeExec(ctx, app.AdminActor(), site.ID, "")
	if err != nil {
		t.Fatalf("ProbeJavaCodeExec: %v", err)
	}
	if probeEnv.Status != "ok" {
		t.Fatalf("probe failed: %+v", probeEnv)
	}
	probeData, ok := probeEnv.Data.(app.JavaExecProbeData)
	if !ok {
		t.Fatalf("unexpected probe data type %T", probeEnv.Data)
	}
	if !probeData.Compiler.Available || probeData.Compiler.Engine != "ecj" {
		t.Fatalf("expected ECJ compiler available, got %+v", probeData.Compiler)
	}
	if probeData.ClassMajor < 52 || probeData.HostID == "" {
		t.Fatalf("unexpected probe runtime info: %+v", probeData)
	}

	// 2. Internal runner must be hidden & blocked
	pluginsResp, err := svc.ListSitePlugins(ctx, app.AdminActor(), site.ID)
	if err != nil {
		t.Fatalf("ListSitePlugins: %v", err)
	}
	for _, p := range pluginsResp.Plugins {
		if javaexec.IsInternalPluginID(p.PluginID) {
			t.Fatalf("internal plugin %q leaked into ListSitePlugins", p.PluginID)
		}
	}
	if _, err := svc.LoadSitePlugin(ctx, app.AdminActor(), site.ID, app.LoadSitePluginInput{BuiltinID: assets.PluginIDJavaCodeExecSnippetRunner}); err == nil {
		t.Fatal("expected LoadSitePlugin to reject internal runner")
	}
	if _, err := svc.UnloadSitePlugin(ctx, app.AdminActor(), site.ID, assets.PluginIDJavaCodeExecSnippetRunner); err == nil {
		t.Fatal("expected UnloadSitePlugin to reject internal runner")
	}
	if _, err := svc.ExecSitePlugin(ctx, app.AdminActor(), site.ID, app.ExecSitePluginInput{PluginID: assets.PluginIDJavaCodeExecSnippetRunner}); err == nil {
		t.Fatal("expected ExecSitePlugin to reject internal runner")
	}

	// 3. CompileJavaSnippet (body syntax error user_line mapping)
	badEnv, err := svc.CompileJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetCompileInput{
		Template: "body",
		Body:     "String ok = \"fine\";\nint broken = \"oops\";\nreturn ok;",
	})
	if err != nil {
		t.Fatalf("CompileJavaSnippet(bad): %v", err)
	}
	if badEnv.Status != "error" || badEnv.ErrorCode != "compile_error" {
		t.Fatalf("expected compile_error, got %+v", badEnv)
	}
	badData, ok := badEnv.Data.(*app.JavaSnippetCompileData)
	if !ok || len(badData.Diagnostics) == 0 || badData.Diagnostics[0].UserLine != 2 {
		t.Fatalf("expected diagnostic user_line=2, got %+v", badEnv.Data)
	}
	if !strings.HasPrefix(badEnv.ErrorMessage, "line 2:") {
		t.Fatalf("expected top-level ErrorMessage remapped to user line 2, got %q", badEnv.ErrorMessage)
	}

	// 3a. Unclosed brace & standalone \r body diagnostic clamping + ErrorMessage line rewrite (N13)
	unclosedEnv, err := svc.CompileJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetCompileInput{
		Template: "body",
		Body:     "String a = \"x\";\rif (a != null) {\rreturn a;",
	})
	if err != nil || unclosedEnv == nil || unclosedEnv.Status != "error" {
		t.Fatalf("CompileJavaSnippet(unclosed brace) expected error env, got env=%+v err=%v", unclosedEnv, err)
	}
	unclosedData, ok := unclosedEnv.Data.(*app.JavaSnippetCompileData)
	if !ok || len(unclosedData.Diagnostics) == 0 || unclosedData.Diagnostics[0].UserLine < 1 || unclosedData.Diagnostics[0].UserLine > 3 {
		t.Fatalf("expected unclosed brace UserLine clamped into [1..3], got %+v", unclosedEnv.Data)
	}
	if !strings.Contains(unclosedEnv.ErrorMessage, fmt.Sprintf("line %d:", unclosedData.Diagnostics[0].UserLine)) {
		t.Fatalf("expected unclosed brace ErrorMessage rewritten to line %d:, got %q", unclosedData.Diagnostics[0].UserLine, unclosedEnv.ErrorMessage)
	}

	// 3b. Snippet mode alias ("mode" works identically to "template", conflicts/invalid rejected)
	modeEnv, err := svc.RunJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetRunInput{
		Mode: "body",
		Body: `return "mode-alias-ok";`,
	})
	if err != nil || modeEnv == nil || modeEnv.Status != "ok" {
		t.Fatalf("RunJavaSnippet(mode=body) failed: env=%+v err=%v", modeEnv, err)
	}
	if md, ok := modeEnv.Data.(app.JavaSnippetRunData); !ok || md.Result != "mode-alias-ok" {
		t.Fatalf("RunJavaSnippet(mode=body) unexpected data: %+v", modeEnv.Data)
	}
	if _, cerr := svc.CompileJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetCompileInput{
		Template: "body",
		Mode:     "class",
		Body:     `return "x";`,
	}); cerr == nil {
		t.Fatal("expected CompileJavaSnippet(conflicting template/mode) to fail")
	} else if code, ok := javaexec.IsErrorCode(cerr); !ok || code != "invalid_input" {
		t.Fatalf("expected invalid_input for conflicting template/mode, got %v", cerr)
	}

	// 4. Multi-class compile + GetJavaExecArtifact (.jar and single .class)
	multiEnv, err := svc.CompileJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetCompileInput{
		Template: "class",
		Source:   "package demo;\nclass Helper { static String msg() { return \"helper-ok\"; } }\npublic class Multi { public String toString() { return Helper.msg(); } }",
	})
	if err != nil {
		t.Fatalf("CompileJavaSnippet(multi): %v", err)
	}
	if multiEnv.Status != "ok" {
		t.Fatalf("multi compile failed: %+v", multiEnv)
	}
	multiData, ok := multiEnv.Data.(*app.JavaSnippetCompileData)
	if !ok {
		t.Fatalf("unexpected multi compile data type %T", multiEnv.Data)
	}
	jarName, jarCT, jarBytes, err := svc.GetJavaExecArtifact(ctx, site.ID, multiData.ArtifactID, "")
	if err != nil || !strings.HasSuffix(jarName, ".jar") || jarCT != "application/java-archive" {
		t.Fatalf("expected .jar artifact, got name=%q ct=%q err=%v", jarName, jarCT, err)
	}
	zr, err := zip.NewReader(bytes.NewReader(jarBytes), int64(len(jarBytes)))
	if err != nil || len(zr.File) < 3 {
		t.Fatalf("invalid jar artifact (files=%d, err=%v)", len(zr.File), err)
	}
	clsName, clsCT, clsBytes, err := svc.GetJavaExecArtifact(ctx, site.ID, multiData.ArtifactID, "demo.Helper")
	if err != nil || clsName != "Helper.class" || clsCT != "application/java-vm" || len(clsBytes) < 16 {
		t.Fatalf("expected single .class artifact, got name=%q ct=%q len=%d err=%v", clsName, clsCT, len(clsBytes), err)
	}

	// 5. RunJavaSnippet (body with println, return, args, params)
	runEnv, err := svc.RunJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetRunInput{
		Template: "body",
		Body:     `println("buf=" + args[0]); return "ret=" + params.get("k");`,
		Args:     []string{"hello"},
		Params:   map[string]string{"k": "val"},
	})
	if err != nil {
		t.Fatalf("RunJavaSnippet: %v", err)
	}
	if runEnv.Status != "ok" {
		t.Fatalf("RunJavaSnippet failed: %+v", runEnv)
	}
	runData, ok := runEnv.Data.(app.JavaSnippetRunData)
	if !ok || runData.Result != "ret=val" || !strings.Contains(runData.BufferedOutput, "buf=hello") {
		t.Fatalf("unexpected snippet output: %+v", runEnv.Data)
	}

	// 5b. Body mode with println only (no non-null return) must NOT duplicate output in BufferedOutput (N13)
	printOnlyEnv, err := svc.RunJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetRunInput{
		Template: "body",
		Body:     `println("only-println-once");`,
	})
	if err != nil || printOnlyEnv == nil || printOnlyEnv.Status != "ok" {
		t.Fatalf("RunJavaSnippet(println-only) failed: env=%+v err=%v", printOnlyEnv, err)
	}
	if pd, ok := printOnlyEnv.Data.(app.JavaSnippetRunData); !ok || !strings.Contains(pd.Result, "only-println-once") || pd.BufferedOutput != "" {
		t.Fatalf("expected println-only Result set and BufferedOutput empty, got %+v", printOnlyEnv.Data)
	}

	// 5c. Smart mode="auto" (and empty mode) with leading imports in body + accurate UserLine remapping
	autoBodyEnv, err := svc.RunJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetRunInput{
		Mode: "auto",
		Source: `// auto body with leading imports
import java.util.Arrays;
import static java.util.Collections.singletonList;

return Arrays.asList("x", "y").size() + ":" + singletonList("z").get(0);`,
	})
	if err != nil || autoBodyEnv == nil || autoBodyEnv.Status != "ok" {
		t.Fatalf("RunJavaSnippet(auto body with imports) failed: env=%+v err=%v", autoBodyEnv, err)
	}
	if ad, ok := autoBodyEnv.Data.(app.JavaSnippetRunData); !ok || ad.Compile.Template != "body" || ad.Result != "2:z" {
		t.Fatalf("RunJavaSnippet(auto body with imports) unexpected data: %+v", autoBodyEnv.Data)
	}
	autoBodyErrEnv, err := svc.CompileJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetCompileInput{
		Mode:   "auto",
		Source: "import java.util.List;\nimport java.util.Arrays;\n\nString ok = \"fine\";\nint broken = \"oops\";\nreturn ok;",
	})
	if err != nil || autoBodyErrEnv == nil || autoBodyErrEnv.Status != "error" || autoBodyErrEnv.ErrorCode != "compile_error" {
		t.Fatalf("CompileJavaSnippet(auto body error) expected compile_error: env=%+v err=%v", autoBodyErrEnv, err)
	}
	if errData, ok := autoBodyErrEnv.Data.(*app.JavaSnippetCompileData); !ok || len(errData.Diagnostics) == 0 || errData.Diagnostics[0].UserLine != 5 {
		t.Fatalf("expected hoisted-import body error mapped to user line 5, got %+v", autoBodyErrEnv.Data)
	}

	// 5d. Multi-class one-step direct in-memory run (sibling helper + inner class + anonymous class + lambda)
	multiRunEnv, err := svc.RunJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetRunInput{
		Mode: "auto",
		Source: `package smartdemo;
import java.util.function.Function;

class SiblingHelper {
    static String tag() { return "sib"; }
}
interface Greeter {
    String greet(String name);
}
public class SmartMulti {
    static class NestedBox {
        String wrap(String v) { return "[" + v + "]"; }
    }
    public String execute() {
        Greeter anon = new Greeter() {
            public String greet(String name) { return "hi-" + name; }
        };
        Function<String, String> lam = s -> s.toUpperCase();
        return new NestedBox().wrap(lam.apply(anon.greet(SiblingHelper.tag())));
    }
}`,
	})
	if err != nil || multiRunEnv == nil || multiRunEnv.Status != "ok" {
		t.Fatalf("RunJavaSnippet(multi-class direct) failed: env=%+v err=%v", multiRunEnv, err)
	}
	if md, ok := multiRunEnv.Data.(app.JavaSnippetRunData); !ok || md.Compile.Template != "class" || md.Compile.ClassCount < 4 || md.Result != "[HI-SIB]" || md.Method != "execute" {
		t.Fatalf("RunJavaSnippet(multi-class direct) unexpected data: %+v", multiRunEnv.Data)
	}

	// 5e. Large multi-class pack (> 48 KiB) uploaded via chunked classes_pack (extra_classes_upload_id) and run in one step
	chunkA := strings.Repeat("A", 26000)
	chunkB := strings.Repeat("B", 26000)
	largeMultiSrc := fmt.Sprintf(`package bigpack;
class BigPart {
    static String partB() { return "%s"; }
}
public class BigEntry {
    public String run() {
        String a = "%s";
        String b = BigPart.partB();
        return a.length() + "+" + b.length();
    }
}`, chunkB, chunkA)
	largeMultiEnv, err := svc.RunJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetRunInput{
		Mode:   "auto",
		Source: largeMultiSrc,
	})
	if err != nil || largeMultiEnv == nil || largeMultiEnv.Status != "ok" {
		t.Fatalf("RunJavaSnippet(large multi-class >48KiB chunked pack) failed: env=%+v err=%v", largeMultiEnv, err)
	}
	if ld, ok := largeMultiEnv.Data.(app.JavaSnippetRunData); !ok || ld.Compile.TotalBytes <= javaexec.MaxSnippetInlinePackBytes || ld.Result != "26000+26000" || ld.Method != "run" {
		t.Fatalf("RunJavaSnippet(large multi-class >48KiB) unexpected data: %+v", largeMultiEnv.Data)
	}

	// 5f. Flexible entry method auto-detection priority & explicit allow_default_to_string="0" guardrail
	entryCases := []struct {
		name       string
		source     string
		args       []string
		params     map[string]string
		wantResult string
		wantMethod string
	}{
		{
			name: "priority_execute_map_over_others",
			source: `import java.util.Map;
public class P1 {
    public String execute(Map<String, String> p) { return "execMap:" + p.get("k"); }
    public String execute() { return "exec0"; }
    public String call() { return "call0"; }
    public String run() { return "run0"; }
    public static void main(String[] a) {}
    public String toString() { return "ts"; }
}`,
			params:     map[string]string{"k": "v1"},
			wantResult: "execMap:v1",
			wantMethod: "execute",
		},
		{
			name: "priority_execute_zero_over_call_run",
			source: `public class P2 {
    public String execute() { return "exec0-win"; }
    public String call() { return "call0"; }
    public String run() { return "run0"; }
}`,
			wantResult: "exec0-win",
			wantMethod: "execute",
		},
		{
			name: "priority_call_over_run",
			source: `public class P3 {
    public String call() { return "call0-win"; }
    public String run() { return "run0"; }
}`,
			wantResult: "call0-win",
			wantMethod: "call",
		},
		{
			name: "priority_run_over_main",
			source: `public class P4 {
    public String run() { return "run0-win"; }
    public static void main(String[] a) {}
}`,
			wantResult: "run0-win",
			wantMethod: "run",
		},
		{
			name: "priority_main_static_without_noarg_ctor",
			source: `public class P5 {
    private P5(int unused) {}
    public static void main(String[] a) {
        System.setProperty("noone.test.mainArg", a.length > 0 ? a[0] : "none");
    }
}`,
			args:       []string{"arg-from-main"},
			wantResult: "null",
			wantMethod: "main",
		},
		{
			name: "fallback_overridden_toString",
			source: `public class P6 {
    public String toString() { return "ts-win"; }
}`,
			wantResult: "ts-win",
			wantMethod: "toString",
		},
	}
	for _, tc := range entryCases {
		env, rerr := svc.RunJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetRunInput{
			Source: tc.source,
			Args:   tc.args,
			Params: tc.params,
		})
		if rerr != nil || env == nil || env.Status != "ok" {
			t.Fatalf("RunJavaSnippet(%s) failed: env=%+v err=%v", tc.name, env, rerr)
		}
		rd, ok := env.Data.(app.JavaSnippetRunData)
		if !ok || rd.Result != tc.wantResult || rd.Method != tc.wantMethod {
			t.Fatalf("RunJavaSnippet(%s) got result=%q method=%q, want result=%q method=%q (full=%+v)", tc.name, rd.Result, rd.Method, tc.wantResult, tc.wantMethod, rd)
		}
	}
	// Verify P5 main(String[]) actually received args on the remote JVM
	checkMainProp, err := svc.RunJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetRunInput{
		Source: `return System.getProperty("noone.test.mainArg", "");`,
	})
	if err != nil || checkMainProp == nil || checkMainProp.Status != "ok" {
		t.Fatalf("verify P5 main prop failed: env=%+v err=%v", checkMainProp, err)
	}
	if pd, ok := checkMainProp.Data.(app.JavaSnippetRunData); !ok || pd.Result != "arg-from-main" {
		t.Fatalf("P5 main(String[]) did not receive args, prop=%+v", checkMainProp.Data)
	}

	// Explicit method override in RunJavaSnippet
	explicitMethodEnv, err := svc.RunJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetRunInput{
		Source: `public class CustomEntry { public String execute() { return "default"; } public String customOp(String s) { return "custom:" + s; } }`,
		Method: "customOp",
		Args:   []string{"ping"},
	})
	if err != nil || explicitMethodEnv == nil || explicitMethodEnv.Status != "ok" {
		t.Fatalf("RunJavaSnippet(explicit method) failed: env=%+v err=%v", explicitMethodEnv, err)
	}
	if emd, ok := explicitMethodEnv.Data.(app.JavaSnippetRunData); !ok || emd.Result != "custom:ping" || emd.Method != "customOp" {
		t.Fatalf("RunJavaSnippet(explicit method) unexpected data: %+v", explicitMethodEnv.Data)
	}

	// Default Object.toString() allowed when allow_default_to_string omitted, rejected when explicitly false
	plainSrc := `public class PlainNoToString {}`
	plainAllowedEnv, err := svc.RunJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetRunInput{
		Source: plainSrc,
	})
	if err != nil || plainAllowedEnv == nil || plainAllowedEnv.Status != "ok" {
		t.Fatalf("RunJavaSnippet(PlainNoToString default allow) failed: env=%+v err=%v", plainAllowedEnv, err)
	}
	if pad, ok := plainAllowedEnv.Data.(app.JavaSnippetRunData); !ok || !strings.HasPrefix(pad.Result, "PlainNoToString@") || pad.Method != "toString" {
		t.Fatalf("RunJavaSnippet(PlainNoToString default allow) unexpected data: %+v", plainAllowedEnv.Data)
	}
	var explicitDisallowInput app.JavaSnippetRunInput
	if err := json.Unmarshal([]byte(`{"mode":"class","source":"public class PlainNoToString {}","allow_default_to_string":false}`), &explicitDisallowInput); err != nil {
		t.Fatalf("unmarshal explicit allow_default_to_string=false: %v", err)
	}
	plainDeniedEnv, err := svc.RunJavaSnippet(ctx, app.AdminActor(), site.ID, explicitDisallowInput)
	if err != nil || plainDeniedEnv == nil || plainDeniedEnv.Status != "error" || plainDeniedEnv.ErrorCode != "toString_not_overridden" {
		t.Fatalf("RunJavaSnippet(allow_default_to_string=false) expected toString_not_overridden: env=%+v err=%v", plainDeniedEnv, err)
	}

	// 5g. BytecodeLoaderPlugin flexible entry method auto-detection (method omitted / "auto")
	for _, bcCase := range []struct {
		name       string
		source     string
		method     string
		args       string
		wantResult string
		wantMethod string
	}{
		{
			name:       "bc_auto_execute_map",
			source:     `import java.util.Map; public class BcAuto1 { public String execute(Map m) { return "bcMap:" + m.get("a"); } public String run() { return "r"; } }`,
			method:     "",
			args:       "a=42",
			wantResult: "bcMap:42",
			wantMethod: "execute",
		},
		{
			name:       "bc_auto_call",
			source:     `public class BcAuto2 { public String call() { return "bcCall"; } public String run() { return "r"; } }`,
			method:     "auto",
			wantResult: "bcCall",
			wantMethod: "call",
		},
		{
			name:       "bc_auto_main",
			source:     `public class BcAuto3 { private BcAuto3(int x) {} public static void main(String[] args) {} }`,
			method:     "",
			args:       "x",
			wantResult: "null",
			wantMethod: "main",
		},
		{
			name:       "bc_auto_toString",
			source:     `public class BcAuto4 { public String toString() { return "bcTs"; } }`,
			method:     "auto",
			wantResult: "bcTs",
			wantMethod: "toString",
		},
	} {
		comp := compileJavaExecClass(t, ctx, svc, site.ID, bcCase.source, "")
		bcAutoEnv, berr := svc.RunJavaBytecode(ctx, app.AdminActor(), site.ID, app.JavaBytecodeRunInput{
			ArtifactID: comp.ArtifactID,
			Method:     bcCase.method,
			Args:       bcCase.args,
		})
		if berr != nil || bcAutoEnv == nil || bcAutoEnv.Status != "ok" {
			t.Fatalf("RunJavaBytecode(%s) failed: env=%+v err=%v", bcCase.name, bcAutoEnv, berr)
		}
		if bd, ok := bcAutoEnv.Data.(app.JavaBytecodeRunData); !ok || bd.Result != bcCase.wantResult || bd.Method != bcCase.wantMethod {
			t.Fatalf("RunJavaBytecode(%s) got result=%q method=%q, want result=%q method=%q (full=%+v)", bcCase.name, bd.Result, bd.Method, bcCase.wantResult, bcCase.wantMethod, bd)
		}
	}

	// 6. RunJavaSnippet timeout on daemon worker thread
	toEnv, err := svc.RunJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetRunInput{
		Template:  "body",
		Body:      `try { Thread.sleep(5000L); } catch (InterruptedException e) {} return "late";`,
		TimeoutMS: 250,
	})
	if err != nil {
		t.Fatalf("RunJavaSnippet(timeout): %v", err)
	}
	if toEnv.Status != "error" || toEnv.ErrorCode != "execution_timeout" {
		t.Fatalf("expected execution_timeout, got %+v", toEnv)
	}
	toData, ok := toEnv.Data.(app.JavaSnippetRunData)
	if !ok || !toData.TimedOut {
		t.Fatalf("expected TimedOut=true, got %+v", toEnv.Data)
	}

	// 7. RunJavaBytecode: artifact handoff + chunked >512 KiB + exception stack trace
	singleEnv, err := svc.CompileJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetCompileInput{
		Template: "class",
		Source:   `public class BcTarget { public String run() { return "bc-ok"; } public String boom() { throw new IllegalStateException("kaboom"); } }`,
	})
	if err != nil || singleEnv.Status != "ok" {
		t.Fatalf("compile BcTarget failed: env=%+v err=%v", singleEnv, err)
	}
	singleData, ok := singleEnv.Data.(*app.JavaSnippetCompileData)
	if !ok {
		t.Fatalf("unexpected compile data type %T", singleEnv.Data)
	}
	bcEnv, err := svc.RunJavaBytecode(ctx, app.AdminActor(), site.ID, app.JavaBytecodeRunInput{
		ArtifactID: singleData.ArtifactID,
		Method:     "run",
		Parent:     &javaexec.ParentSpec{Kind: "jdk_only"},
	})
	if err != nil || bcEnv.Status != "ok" {
		t.Fatalf("RunJavaBytecode(artifact) failed: env=%+v err=%v", bcEnv, err)
	}
	bcData, ok := bcEnv.Data.(app.JavaBytecodeRunData)
	if !ok || bcData.Result != "bc-ok" || bcData.ParentKind != "jdk_only" {
		t.Fatalf("unexpected bytecode result: %+v", bcEnv.Data)
	}

	// Chunked >512 KiB
	rawCls, err := base64.StdEncoding.DecodeString(singleData.Classes[0].ClassBytesB64)
	if err != nil {
		t.Fatal(err)
	}
	padded := padClassWithCustomAttribute(t, rawCls, 560*1024)
	chunkEnv, err := svc.RunJavaBytecode(ctx, app.AdminActor(), site.ID, app.JavaBytecodeRunInput{
		ClassBytesB64: base64.StdEncoding.EncodeToString(padded),
		Method:        "run",
	})
	if err != nil || chunkEnv.Status != "ok" {
		t.Fatalf("RunJavaBytecode(chunked) failed: env=%+v err=%v", chunkEnv, err)
	}
	chunkData, ok := chunkEnv.Data.(app.JavaBytecodeRunData)
	if !ok || !chunkData.ChunkedUpload || chunkData.Result != "bc-ok" {
		t.Fatalf("expected chunked upload bc-ok, got %+v", chunkEnv.Data)
	}

	// Exception stack trace
	excEnv, err := svc.RunJavaBytecode(ctx, app.AdminActor(), site.ID, app.JavaBytecodeRunInput{
		ArtifactID: singleData.ArtifactID,
		Method:     "boom",
	})
	if err != nil {
		t.Fatalf("RunJavaBytecode(boom): %v", err)
	}
	excData, ok := excEnv.Data.(app.JavaBytecodeRunData)
	if !ok || excEnv.Status != "error" || excData.ExceptionClass != "java.lang.IllegalStateException" || !strings.Contains(excData.StackTrace, "kaboom") {
		t.Fatalf("expected structured exception stack, got env=%+v data=%+v", excEnv, excEnv.Data)
	}

	// 8. Mirrored history from ExecBuiltinPlugin + MCP source + include_response modes
	if _, err := svc.ExecBuiltinPlugin(ctx, app.AdminActor(), site.ID, assets.PluginIDBytecodeLoader, map[string]string{
		"class_bytes_b64": singleData.Classes[0].ClassBytesB64,
		"method":          "run",
	}, 15000); err != nil {
		t.Fatalf("ExecBuiltinPlugin(plugins): %v", err)
	}
	if _, err := svc.ExecBuiltinPlugin(ctx, app.Actor{Type: "mcp", ClientID: "test"}, site.ID, assets.PluginIDBytecodeLoader, map[string]string{
		"class_bytes_b64": singleData.Classes[0].ClassBytesB64,
		"method":          "run",
	}, 15000); err != nil {
		t.Fatalf("ExecBuiltinPlugin(mcp): %v", err)
	}

	histAll, err := svc.ListJavaExecHistory(ctx, site.ID, store.JavaExecHistoryQuery{Limit: 50, IncludeResponse: "all"})
	if err != nil {
		t.Fatalf("ListJavaExecHistory(all): %v", err)
	}
	var sawPlugins, sawToolkit bool
	for _, h := range histAll {
		if h.Source == "plugins" {
			sawPlugins = true
		}
		if h.Source == "run_target_toolkit" {
			sawToolkit = true
		}
		if len(h.Response) == 0 {
			t.Fatalf("include_response=all returned empty response for %s", h.ID)
		}
		var persistedEnv struct {
			EntryID string `json:"entry_id"`
		}
		if uerr := json.Unmarshal(h.Response, &persistedEnv); uerr != nil || persistedEnv.EntryID != h.ID {
			t.Fatalf("history %s response_json entry_id = %q (err=%v), want %q", h.ID, persistedEnv.EntryID, uerr, h.ID)
		}
	}
	if !sawPlugins || !sawToolkit {
		t.Fatalf("expected mirrored plugins & run_target_toolkit history entries (sawPlugins=%v sawToolkit=%v)", sawPlugins, sawToolkit)
	}
	histLatest, err := svc.ListJavaExecHistory(ctx, site.ID, store.JavaExecHistoryQuery{Limit: 50, IncludeResponse: "latest"})
	if err != nil {
		t.Fatalf("ListJavaExecHistory(latest): %v", err)
	}
	if len(histLatest) >= 2 && (len(histLatest[0].Response) == 0 || len(histLatest[1].Response) != 0) {
		t.Fatalf("include_response=latest contract mismatch")
	}
	histNone, err := svc.ListJavaExecHistory(ctx, site.ID, store.JavaExecHistoryQuery{Limit: 50, IncludeResponse: "none"})
	if err != nil {
		t.Fatalf("ListJavaExecHistory(none): %v", err)
	}
	for _, h := range histNone {
		if len(h.Response) != 0 {
			t.Fatalf("include_response=none returned non-empty response for %s", h.ID)
		}
	}
	summary, err := svc.GetSiteCacheSummary(ctx, site.ID)
	if err != nil || summary.JavaExec == 0 {
		t.Fatalf("expected summary.JavaExec > 0, got %+v err=%v", summary, err)
	}

	// Ensure io import is used by compiler if future checks read body
	_ = io.EOF
	_ = fmt.Sprintf

	// 9. Optional JDK 8 auto-alignment check
	jdk8 := "/Library/Java/JavaVirtualMachines/zulu-8.jdk/Contents/Home"
	if _, err := os.Stat(filepath.Join(jdk8, "bin", "java")); err == nil {
		ep8 := startRealJavaNNEPServer(t, jdk8, psk)
		site8, err := svc.CreateSite(ctx, app.CreateSiteInput{
			Name:             "RealJavaExec-8",
			Runtime:          "java",
			Endpoint:         ep8,
			PSKHex:           hex.EncodeToString(psk),
			TrafficProfileID: "nnep-http-raw-v1",
		})
		if err != nil {
			t.Fatalf("CreateSite(jdk8): %v", err)
		}
		r8, err := svc.RunJavaSnippet(ctx, app.AdminActor(), site8.ID, app.JavaSnippetRunInput{
			Template: "body",
			Body:     `return System.getProperty("java.class.version");`,
		})
		if err != nil || r8.Status != "ok" {
			t.Fatalf("RunJavaSnippet(jdk8) failed: env=%+v err=%v", r8, err)
		}
		d8, ok := r8.Data.(app.JavaSnippetRunData)
		if !ok || d8.Compile.TargetRelease != 8 || d8.Result != "52.0" {
			t.Fatalf("expected auto target_release=8 and class.version=52.0 on JDK 8, got %+v", r8.Data)
		}
	}
}

type javaExecJarEntry struct {
	Name  string
	Data  []byte
	Store bool
}

func writeJavaExecTestJAR(t *testing.T, manifest string, entries []javaExecJarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	if manifest != "" {
		w, err := zw.Create("META-INF/MANIFEST.MF")
		if err != nil {
			t.Fatalf("create manifest entry: %v", err)
		}
		if _, err := w.Write([]byte(manifest)); err != nil {
			t.Fatalf("write manifest entry: %v", err)
		}
	}
	for _, entry := range entries {
		header := &zip.FileHeader{Name: entry.Name, Method: zip.Deflate}
		if entry.Store {
			header.Method = zip.Store
		}
		w, err := zw.CreateHeader(header)
		if err != nil {
			t.Fatalf("create jar entry %s: %v", entry.Name, err)
		}
		if _, err := w.Write(entry.Data); err != nil {
			t.Fatalf("write jar entry %s: %v", entry.Name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close jar zip: %v", err)
	}
	return buf.Bytes()
}

func javaExecDataMap(t *testing.T, env *app.JavaExecEnvelope) map[string]any {
	t.Helper()
	if env == nil {
		t.Fatal("nil JavaExecEnvelope")
	}
	m, ok := env.Data.(map[string]any)
	if !ok || m == nil {
		t.Fatalf("expected map data, got %T (%+v)", env.Data, env.Data)
	}
	return m
}

func javaExecMapString(m map[string]any, key string) string {
	return ntlv.ScalarString(m[key])
}

func javaExecMapBool(m map[string]any, key string) bool {
	v, ok := m[key]
	if !ok || v == nil {
		return false
	}
	if b, ok := v.(bool); ok {
		return b
	}
	s := strings.ToLower(strings.TrimSpace(ntlv.ScalarString(v)))
	return s == "1" || s == "true"
}

func javaExecMapStringList(m map[string]any, key string) []string {
	raw, ok := m[key]
	if !ok || raw == nil {
		return nil
	}
	switch list := raw.(type) {
	case []any:
		out := make([]string, 0, len(list))
		for _, item := range list {
			out = append(out, ntlv.ScalarString(item))
		}
		return out
	case []string:
		return append([]string(nil), list...)
	default:
		return nil
	}
}

func javaExecJarsContainID(m map[string]any, jarID string) bool {
	raw, ok := m["jars"]
	if !ok || raw == nil {
		return false
	}
	list, ok := raw.([]any)
	if !ok {
		return false
	}
	for _, item := range list {
		jar, ok := item.(map[string]any)
		if ok && ntlv.ScalarString(jar["jar_id"]) == jarID {
			return true
		}
	}
	return false
}

func compileJavaExecClass(t *testing.T, ctx context.Context, svc *app.Service, siteID, source, parentJarID string) *app.JavaSnippetCompileData {
	t.Helper()
	env, err := svc.CompileJavaSnippet(ctx, app.AdminActor(), siteID, app.JavaSnippetCompileInput{
		Template:    "class",
		Source:      source,
		ParentJarID: parentJarID,
	})
	if err != nil {
		t.Fatalf("CompileJavaSnippet failed: %v", err)
	}
	if env == nil || env.Status != "ok" {
		t.Fatalf("CompileJavaSnippet status=%v err=%v data=%+v", env, err, env)
	}
	data, ok := env.Data.(*app.JavaSnippetCompileData)
	if !ok || data == nil {
		t.Fatalf("unexpected CompileJavaSnippet data type %T", env.Data)
	}
	return data
}

func compiledJavaExecClassBytes(t *testing.T, data *app.JavaSnippetCompileData, className string) []byte {
	t.Helper()
	for _, cls := range data.Classes {
		if cls.ClassName == className || cls.SimpleName == className {
			raw, err := base64.StdEncoding.DecodeString(cls.ClassBytesB64)
			if err != nil {
				t.Fatalf("decode class %s bytes: %v", className, err)
			}
			return raw
		}
	}
	t.Fatalf("class %q not found in compiled artifact %+v", className, data.Classes)
	return nil
}

func TestJavaCodeExecPhases2To4RealJVM(t *testing.T) {
	javagenDir := resolveTestJavagenDir(t)
	t.Setenv("NOONE_JAVAGEN_DIR", javagenDir)
	if !javagen.DefaultRunner().Status().Available {
		t.Fatalf("javagen runner unavailable at %s: %s", javagenDir, javagen.DefaultRunner().Status().Reason)
	}

	jdk17 := resolveTestJDKHome(t)
	t.Setenv("JAVA_HOME", jdk17)

	psk := bytes.Repeat([]byte{0x5a}, 32)
	endpoint := startRealJavaNNEPServer(t, jdk17, psk)

	svc, err := app.Open(app.Options{WorkspaceDir: t.TempDir()})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	ctx := t.Context()
	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:             "RealJavaExec-Phases234",
		Runtime:          "java",
		Endpoint:         endpoint,
		PSKHex:           hex.EncodeToString(psk),
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	// ==================== Phase 2: java.jar & parent JAR chaining ====================
	mathData := compileJavaExecClass(t, ctx, svc, site.ID, `package extlib; public class MathUtil { public static int triple(int x) { return x * 3; } }`, "")
	mathClassBytes := compiledJavaExecClassBytes(t, mathData, "extlib.MathUtil")
	mathJarBytes := writeJavaExecTestJAR(t, "Manifest-Version: 1.0\r\nMain-Class: extlib.MathUtil\r\n\r\n", []javaExecJarEntry{
		{Name: "extlib/MathUtil.class", Data: mathClassBytes},
	})

	// load_disk + parent compile/run via export_classpath_jar + live jar_digest_mismatch + verify file survives UnloadJavaJAR
	jarPath := filepath.Join(evalRealTempDir(t), "mathutil.jar")
	if err := os.WriteFile(jarPath, mathJarBytes, 0o600); err != nil {
		t.Fatalf("write disk jar: %v", err)
	}
	diskEnv, err := svc.LoadJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARLoadInput{
		Action: "load_disk",
		Path:   jarPath,
		Label:  "math-disk",
	})
	if err != nil || diskEnv == nil || diskEnv.Status != "ok" {
		t.Fatalf("LoadJavaJAR(load_disk) failed: env=%+v err=%v", diskEnv, err)
	}
	diskJarMap := javaExecDataMap(t, diskEnv)
	diskJarID := javaExecMapString(diskJarMap, "jar_id")
	if diskJarID == "" || javaExecMapString(diskJarMap, "mode") != "disk" {
		t.Fatalf("unexpected load_disk response: %+v", diskJarMap)
	}
	// Compile & run snippet importing from disk JAR (no ClasspathJarB64 supplied).
	diskCompEnv, err := svc.CompileJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetCompileInput{
		Template:    "body",
		Imports:     []string{"extlib.MathUtil"},
		Body:        `return String.valueOf(MathUtil.triple(7));`,
		ParentJarID: diskJarID,
	})
	if err != nil || diskCompEnv == nil || diskCompEnv.Status != "ok" {
		t.Fatalf("CompileJavaSnippet(parent disk jar) failed: env=%+v err=%v", diskCompEnv, err)
	}
	diskSnipEnv, err := svc.RunJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetRunInput{
		Template: "body",
		Imports:  []string{"extlib.MathUtil"},
		Body:     `return String.valueOf(MathUtil.triple(7));`,
		Parent:   &javaexec.ParentSpec{Kind: "jar", JarID: diskJarID},
	})
	if err != nil || diskSnipEnv == nil || diskSnipEnv.Status != "ok" {
		t.Fatalf("RunJavaSnippet(parent disk jar) failed: env=%+v err=%v", diskSnipEnv, err)
	}
	if d, ok := diskSnipEnv.Data.(app.JavaSnippetRunData); !ok || d.Result != "21" {
		t.Fatalf("RunJavaSnippet(parent disk jar) unexpected data: %+v", diskSnipEnv.Data)
	}
	// Pre-compile a bytecode class referencing extlib.MathUtil before tampering the disk JAR.
	diskBcCompiled := compileJavaExecClass(t, ctx, svc, site.ID,
		`public class DiskBc { public String run() { return String.valueOf(extlib.MathUtil.triple(7)); } }`, diskJarID)
	// Overwrite disk JAR on disk -> runtime must reject with jar_digest_mismatch.
	tamperedJarBytes := writeJavaExecTestJAR(t, "Manifest-Version: 1.0\r\nMain-Class: extlib.MathUtil\r\n\r\n", []javaExecJarEntry{
		{Name: "extlib/MathUtil.class", Data: mathClassBytes},
		{Name: "tamper.txt", Data: []byte("changed")},
	})
	if err := os.WriteFile(jarPath, tamperedJarBytes, 0o600); err != nil {
		t.Fatalf("overwrite disk jar: %v", err)
	}
	diskSnipMismatch, err := svc.RunJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetRunInput{
		Template: "body",
		Imports:  []string{"extlib.MathUtil"},
		Body:     `return String.valueOf(MathUtil.triple(7));`,
		Parent:   &javaexec.ParentSpec{Kind: "jar", JarID: diskJarID},
	})
	if err != nil || diskSnipMismatch == nil || diskSnipMismatch.Status != "error" || diskSnipMismatch.ErrorCode != "jar_digest_mismatch" {
		t.Fatalf("RunJavaSnippet(tampered disk jar) expected jar_digest_mismatch: env=%+v err=%v", diskSnipMismatch, err)
	}
	diskBcMismatch, err := svc.RunJavaBytecode(ctx, app.AdminActor(), site.ID, app.JavaBytecodeRunInput{
		ArtifactID: diskBcCompiled.ArtifactID,
		ClassName:  "DiskBc",
		Method:     "run",
		Parent:     &javaexec.ParentSpec{Kind: "jar", JarID: diskJarID},
	})
	if err != nil || diskBcMismatch == nil || diskBcMismatch.Status != "error" || diskBcMismatch.ErrorCode != "jar_digest_mismatch" {
		t.Fatalf("RunJavaBytecode(tampered disk jar) expected jar_digest_mismatch: env=%+v err=%v", diskBcMismatch, err)
	}
	unloadDiskEnv, err := svc.UnloadJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARUnloadInput{JarID: diskJarID})
	if err != nil || unloadDiskEnv == nil || unloadDiskEnv.Status != "ok" {
		t.Fatalf("UnloadJavaJAR(disk) failed: env=%+v err=%v", unloadDiskEnv, err)
	}
	survivedBytes, err := os.ReadFile(jarPath)
	if err != nil || !bytes.Equal(survivedBytes, tamperedJarBytes) {
		t.Fatalf("disk JAR file was not preserved after unload: err=%v len=%d", err, len(survivedBytes))
	}
	_ = os.Remove(jarPath)

	// load_memory inline
	memEnv, err := svc.LoadJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARLoadInput{
		Action:      "load_memory",
		JarBytesB64: base64.StdEncoding.EncodeToString(mathJarBytes),
		Label:       "math-mem",
	})
	if err != nil || memEnv == nil || memEnv.Status != "ok" {
		t.Fatalf("LoadJavaJAR(load_memory) failed: env=%+v err=%v", memEnv, err)
	}
	memJarMap := javaExecDataMap(t, memEnv)
	memJarID := javaExecMapString(memJarMap, "jar_id")
	if memJarID == "" || javaExecMapString(memJarMap, "mode") != "memory" {
		t.Fatalf("unexpected inline load_memory response: %+v", memJarMap)
	}
	if javaExecMapBool(memJarMap, "chunked_upload") {
		t.Fatalf("small inline memory JAR should not report chunked_upload=true: %+v", memJarMap)
	}

	// >256 KiB auto-chunked memory JAR
	pad := bytes.Repeat([]byte{0xab}, 300*1024)
	bigJarBytes := writeJavaExecTestJAR(t, "Manifest-Version: 1.0\r\nMain-Class: extlib.MathUtil\r\n\r\n", []javaExecJarEntry{
		{Name: "extlib/MathUtil.class", Data: mathClassBytes},
		{Name: "res/pad.bin", Data: pad, Store: true},
	})
	if len(bigJarBytes) <= javaexec.MaxJARInlineBytes {
		t.Fatalf("test jar size %d must exceed MaxJARInlineBytes %d", len(bigJarBytes), javaexec.MaxJARInlineBytes)
	}
	bigEnv, err := svc.LoadJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARLoadInput{
		Action:      "load_memory",
		JarBytesB64: base64.StdEncoding.EncodeToString(bigJarBytes),
		Label:       "math-big",
	})
	if err != nil || bigEnv == nil || bigEnv.Status != "ok" {
		t.Fatalf("LoadJavaJAR(auto-chunked) failed: env=%+v err=%v", bigEnv, err)
	}
	bigJarMap := javaExecDataMap(t, bigEnv)
	if !javaExecMapBool(bigJarMap, "chunked_upload") {
		t.Fatalf("expected chunked_upload=true for >256 KiB memory JAR: %+v", bigJarMap)
	}
	bigJarID := javaExecMapString(bigJarMap, "jar_id")
	if bigJarID == "" || javaExecMapString(bigJarMap, "mode") != "memory" {
		t.Fatalf("unexpected auto-chunked load_memory response: %+v", bigJarMap)
	}
	if bigUnload, uerr := svc.UnloadJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARUnloadInput{JarID: bigJarID}); uerr != nil || bigUnload == nil || bigUnload.Status != "ok" {
		t.Fatalf("UnloadJavaJAR(big) failed: env=%+v err=%v", bigUnload, uerr)
	}

	// Explicit assemble_begin -> assemble_append -> assemble_commit + pendingJarUploads cache
	beginEnv, err := svc.LoadJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARLoadInput{
		Action:     "assemble_begin",
		TotalBytes: len(mathJarBytes),
		SHA256:     javaexec.SHA256Hex(mathJarBytes),
	})
	if err != nil || beginEnv == nil || beginEnv.Status != "ok" {
		t.Fatalf("LoadJavaJAR(assemble_begin) failed: env=%+v err=%v", beginEnv, err)
	}
	beginMap := javaExecDataMap(t, beginEnv)
	uploadID := javaExecMapString(beginMap, "upload_id")
	if uploadID == "" {
		t.Fatalf("assemble_begin missing upload_id: %+v", beginMap)
	}
	split := len(mathJarBytes) / 2
	for i, part := range [][]byte{mathJarBytes[:split], mathJarBytes[split:]} {
		appendEnv, aerr := svc.LoadJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARLoadInput{
			Action:   "assemble_append",
			UploadID: uploadID,
			ChunkB64: base64.StdEncoding.EncodeToString(part),
		})
		if aerr != nil || appendEnv == nil || appendEnv.Status != "ok" {
			t.Fatalf("LoadJavaJAR(assemble_append #%d) failed: env=%+v err=%v", i+1, appendEnv, aerr)
		}
	}
	commitEnv, err := svc.LoadJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARLoadInput{
		Action:   "assemble_commit",
		UploadID: uploadID,
		Label:    "math-assembled",
	})
	if err != nil || commitEnv == nil || commitEnv.Status != "ok" {
		t.Fatalf("LoadJavaJAR(assemble_commit) failed: env=%+v err=%v", commitEnv, err)
	}
	commitMap := javaExecDataMap(t, commitEnv)
	assembledJarID := javaExecMapString(commitMap, "jar_id")
	if assembledJarID == "" || javaExecMapString(commitMap, "mode") != "memory" {
		t.Fatalf("unexpected assemble_commit response: %+v", commitMap)
	}

	// ZIP-bomb guard (>4 MiB uncompressed with compression ratio >100)
	var bombBuf bytes.Buffer
	bombZW := zip.NewWriter(&bombBuf)
	bw, err := bombZW.Create("payload.bin")
	if err != nil {
		t.Fatalf("create zip bomb entry: %v", err)
	}
	zeros := make([]byte, 64*1024)
	for range 80 {
		if _, werr := bw.Write(zeros); werr != nil {
			t.Fatalf("write zip bomb entry: %v", werr)
		}
	}
	if err := bombZW.Close(); err != nil {
		t.Fatalf("close zip bomb: %v", err)
	}
	bombEnv, err := svc.LoadJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARLoadInput{
		Action:      "load_memory",
		JarBytesB64: base64.StdEncoding.EncodeToString(bombBuf.Bytes()),
		Label:       "zip-bomb.jar",
	})
	if err != nil || bombEnv == nil || bombEnv.Status != "error" || bombEnv.ErrorCode != "zip_bomb_detected" {
		t.Fatalf("LoadJavaJAR(zip-bomb) expected zip_bomb_detected: env=%+v err=%v", bombEnv, err)
	}

	// InspectJavaJAR: list_jars, list_classes, describe
	if listEnv, lerr := svc.InspectJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARInspectInput{Action: "list_jars"}); lerr != nil || listEnv == nil || listEnv.Status != "ok" {
		t.Fatalf("InspectJavaJAR(list_jars) failed: env=%+v err=%v", listEnv, lerr)
	} else if listMap := javaExecDataMap(t, listEnv); !javaExecJarsContainID(listMap, memJarID) || !javaExecJarsContainID(listMap, assembledJarID) {
		t.Fatalf("InspectJavaJAR(list_jars) missing expected handles (mem=%s assembled=%s): %+v", memJarID, assembledJarID, listMap)
	}
	if classesEnv, cerr := svc.InspectJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARInspectInput{
		Action: "list_classes", JarID: memJarID, Limit: 50, IncludeResources: true,
	}); cerr != nil || classesEnv == nil || classesEnv.Status != "ok" {
		t.Fatalf("InspectJavaJAR(list_classes) failed: env=%+v err=%v", classesEnv, cerr)
	} else {
		classList := javaExecMapStringList(javaExecDataMap(t, classesEnv), "classes")
		if !slices.Contains(classList, "extlib.MathUtil") {
			t.Fatalf("InspectJavaJAR(list_classes) missing extlib.MathUtil: %+v", classList)
		}
	}
	if describeEnv, derr := svc.InspectJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARInspectInput{
		Action: "describe", JarID: memJarID, ClassName: "extlib.MathUtil",
	}); derr != nil || describeEnv == nil || describeEnv.Status != "ok" {
		t.Fatalf("InspectJavaJAR(describe) failed: env=%+v err=%v", describeEnv, derr)
	} else {
		descMap := javaExecDataMap(t, describeEnv)
		major, _ := strconv.Atoi(javaExecMapString(descMap, "class_major"))
		if javaExecMapString(descMap, "kind") != "class" || major < 49 || len(javaExecMapStringList(descMap, "methods")) == 0 {
			t.Fatalf("unexpected describe response: %+v", descMap)
		}
	}

	// InvokeJavaJAR MathUtil#triple(7) == 21
	invokeEnv, err := svc.InvokeJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARInvokeInput{
		JarID:      memJarID,
		ClassName:  "extlib.MathUtil",
		Method:     "triple",
		InvokeArgs: []string{"7"},
	})
	if err != nil || invokeEnv == nil || invokeEnv.Status != "ok" {
		t.Fatalf("InvokeJavaJAR(MathUtil#triple) failed: env=%+v err=%v", invokeEnv, err)
	}
	if got := javaExecMapString(javaExecDataMap(t, invokeEnv), "result"); got != "21" {
		t.Fatalf("InvokeJavaJAR(MathUtil#triple) result=%q, want 21", got)
	}

	// RunJavaSnippet importing extlib.MathUtil with parent JAR (ECJ classpath resolution)
	for _, tc := range []struct {
		name  string
		jarID string
	}{
		{name: "load_memory parent", jarID: memJarID},
		{name: "assemble_commit parent pendingJarUploads", jarID: assembledJarID},
	} {
		snippetEnv, serr := svc.RunJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetRunInput{
			Template: "body",
			Imports:  []string{"extlib.MathUtil"},
			Body:     `return String.valueOf(MathUtil.triple(7));`,
			Parent:   &javaexec.ParentSpec{Kind: "jar", JarID: tc.jarID},
		})
		if serr != nil || snippetEnv == nil || snippetEnv.Status != "ok" {
			t.Fatalf("RunJavaSnippet(parent jar %s) failed: env=%+v err=%v", tc.name, snippetEnv, serr)
		}
		runData, ok := snippetEnv.Data.(app.JavaSnippetRunData)
		if !ok || runData.Result != "21" || runData.ParentKind != "jar" {
			t.Fatalf("RunJavaSnippet(parent jar %s) unexpected data: %+v", tc.name, snippetEnv.Data)
		}
	}
	if unAssembled, uerr := svc.UnloadJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARUnloadInput{JarID: assembledJarID}); uerr != nil || unAssembled == nil || unAssembled.Status != "ok" {
		t.Fatalf("UnloadJavaJAR(assembled) failed: env=%+v err=%v", unAssembled, uerr)
	}

	// RunJavaBytecode with Parent jar calling MathUtil.triple
	callMathData := compileJavaExecClass(t, ctx, svc, site.ID,
		`public class CallMath { public String run() { return String.valueOf(extlib.MathUtil.triple(7)); } }`, memJarID)
	bcEnv, err := svc.RunJavaBytecode(ctx, app.AdminActor(), site.ID, app.JavaBytecodeRunInput{
		ArtifactID: callMathData.ArtifactID,
		ClassName:  "CallMath",
		Method:     "run",
		Parent:     &javaexec.ParentSpec{Kind: "jar", JarID: memJarID},
	})
	if err != nil || bcEnv == nil || bcEnv.Status != "ok" {
		t.Fatalf("RunJavaBytecode(parent jar) failed: env=%+v err=%v", bcEnv, err)
	}
	bcData, ok := bcEnv.Data.(app.JavaBytecodeRunData)
	if !ok || bcData.Result != "21" || bcData.ParentKind != "jar" {
		t.Fatalf("RunJavaBytecode(parent jar) unexpected data: %+v", bcEnv.Data)
	}

	// Child JAR with parent JAR chaining + handle_in_use guard
	childData := compileJavaExecClass(t, ctx, svc, site.ID,
		`public class ChildMath { public String run() { return String.valueOf(extlib.MathUtil.triple(8)); } }`, memJarID)
	childClassBytes := compiledJavaExecClassBytes(t, childData, "ChildMath")
	childJarBytes := writeJavaExecTestJAR(t, "Manifest-Version: 1.0\r\n\r\n", []javaExecJarEntry{
		{Name: "ChildMath.class", Data: childClassBytes},
	})
	childLoadEnv, err := svc.LoadJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARLoadInput{
		Action:      "load_memory",
		JarBytesB64: base64.StdEncoding.EncodeToString(childJarBytes),
		Label:       "child-math",
		Parent:      &javaexec.ParentSpec{Kind: "jar", JarID: memJarID},
	})
	if err != nil || childLoadEnv == nil || childLoadEnv.Status != "ok" {
		t.Fatalf("LoadJavaJAR(child with parent jar) failed: env=%+v err=%v", childLoadEnv, err)
	}
	childLoadMap := javaExecDataMap(t, childLoadEnv)
	childJarID := javaExecMapString(childLoadMap, "jar_id")
	if childJarID == "" || javaExecMapString(childLoadMap, "parent_kind") != "jar" || javaExecMapString(childLoadMap, "parent_jar_id") != memJarID {
		t.Fatalf("unexpected child load response: %+v", childLoadMap)
	}
	childInvokeEnv, err := svc.InvokeJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARInvokeInput{
		JarID: childJarID, ClassName: "ChildMath", Method: "run",
	})
	if err != nil || childInvokeEnv == nil || childInvokeEnv.Status != "ok" {
		t.Fatalf("InvokeJavaJAR(child) failed: env=%+v err=%v", childInvokeEnv, err)
	}
	if got := javaExecMapString(javaExecDataMap(t, childInvokeEnv), "result"); got != "24" {
		t.Fatalf("InvokeJavaJAR(child) result=%q, want 24", got)
	}
	blockedUnload, err := svc.UnloadJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARUnloadInput{JarID: memJarID, Force: false})
	if err != nil || blockedUnload == nil || blockedUnload.Status != "error" || blockedUnload.ErrorCode != "handle_in_use" {
		t.Fatalf("UnloadJavaJAR(parent without force) expected handle_in_use: env=%+v err=%v", blockedUnload, err)
	}
	if childUnload, uerr := svc.UnloadJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARUnloadInput{JarID: childJarID}); uerr != nil || childUnload == nil || childUnload.Status != "ok" {
		t.Fatalf("UnloadJavaJAR(child) failed: env=%+v err=%v", childUnload, uerr)
	}
	if parentUnload, uerr := svc.UnloadJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARUnloadInput{JarID: memJarID}); uerr != nil || parentUnload == nil || parentUnload.Status != "ok" {
		t.Fatalf("UnloadJavaJAR(parent) failed: env=%+v err=%v", parentUnload, uerr)
	}

	// Multi-JAR composite parent (kind="jars" & kind="jar" CSV) + host_bind jar_host visibility in java.inspector
	alphaData := compileJavaExecClass(t, ctx, svc, site.ID, `package exta; public class AlphaUtil { public static String tag() { return "alpha"; } }`, "")
	alphaJarBytes := writeJavaExecTestJAR(t, "Manifest-Version: 1.0\r\n\r\n", []javaExecJarEntry{
		{Name: "exta/AlphaUtil.class", Data: compiledJavaExecClassBytes(t, alphaData, "exta.AlphaUtil")},
	})
	betaData := compileJavaExecClass(t, ctx, svc, site.ID, `package extb; public class BetaUtil { public static String tag() { return "beta"; } }`, "")
	betaJarBytes := writeJavaExecTestJAR(t, "Manifest-Version: 1.0\r\n\r\n", []javaExecJarEntry{
		{Name: "extb/BetaUtil.class", Data: compiledJavaExecClassBytes(t, betaData, "extb.BetaUtil")},
	})
	alphaLoadEnv, err := svc.LoadJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARLoadInput{
		Action:      "load_memory",
		JarBytesB64: base64.StdEncoding.EncodeToString(alphaJarBytes),
		Label:       "alpha-jar",
	})
	if err != nil || alphaLoadEnv == nil || alphaLoadEnv.Status != "ok" {
		t.Fatalf("LoadJavaJAR(alpha) failed: env=%+v err=%v", alphaLoadEnv, err)
	}
	alphaJarID := javaExecMapString(javaExecDataMap(t, alphaLoadEnv), "jar_id")
	betaLoadEnv, err := svc.LoadJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARLoadInput{
		Action:      "load_memory",
		JarBytesB64: base64.StdEncoding.EncodeToString(betaJarBytes),
		Label:       "beta-jar",
	})
	if err != nil || betaLoadEnv == nil || betaLoadEnv.Status != "ok" {
		t.Fatalf("LoadJavaJAR(beta) failed: env=%+v err=%v", betaLoadEnv, err)
	}
	betaJarID := javaExecMapString(javaExecDataMap(t, betaLoadEnv), "jar_id")

	multiJarSnip, err := svc.RunJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetRunInput{
		Template: "body",
		Imports:  []string{"exta.AlphaUtil", "extb.BetaUtil"},
		Body:     `return AlphaUtil.tag() + ":" + BetaUtil.tag();`,
		Parent:   &javaexec.ParentSpec{Kind: "jars", JarIDs: []string{alphaJarID, betaJarID}},
	})
	if err != nil || multiJarSnip == nil || multiJarSnip.Status != "ok" {
		t.Fatalf("RunJavaSnippet(parent kind=jars) failed: env=%+v err=%v", multiJarSnip, err)
	}
	if d, ok := multiJarSnip.Data.(app.JavaSnippetRunData); !ok || d.Result != "alpha:beta" || d.ParentKind != "jars" {
		t.Fatalf("RunJavaSnippet(parent kind=jars) unexpected data: %+v", multiJarSnip.Data)
	}

	multiJarBcCompile, err := svc.CompileJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetCompileInput{
		Template:     "class",
		Source:       `public class MultiJarBc { public String run() { return exta.AlphaUtil.tag() + "+" + extb.BetaUtil.tag(); } }`,
		ParentJarIDs: []string{alphaJarID, betaJarID},
	})
	if err != nil || multiJarBcCompile == nil || multiJarBcCompile.Status != "ok" {
		t.Fatalf("CompileJavaSnippet(ParentJarIDs) failed: env=%+v err=%v", multiJarBcCompile, err)
	}
	multiJarBcCompileData, _ := multiJarBcCompile.Data.(*app.JavaSnippetCompileData)
	multiJarBcRun, err := svc.RunJavaBytecode(ctx, app.AdminActor(), site.ID, app.JavaBytecodeRunInput{
		ArtifactID: multiJarBcCompileData.ArtifactID,
		ClassName:  "MultiJarBc",
		Method:     "run",
		Parent:     &javaexec.ParentSpec{Kind: "jar", JarID: alphaJarID + "," + betaJarID},
	})
	if err != nil || multiJarBcRun == nil || multiJarBcRun.Status != "ok" {
		t.Fatalf("RunJavaBytecode(parent jar CSV) failed: env=%+v err=%v", multiJarBcRun, err)
	}
	if bd, ok := multiJarBcRun.Data.(app.JavaBytecodeRunData); !ok || bd.Result != "alpha+beta" {
		t.Fatalf("RunJavaBytecode(parent jar CSV) unexpected data: %+v", multiJarBcRun.Data)
	}

	// Verify mounted JAR appears in java.inspector classloaders tree with jar_id/jar_label and is searchable in java.inspector classes.
	clTreeEnv, err := svc.InspectJavaClassloaders(ctx, app.AdminActor(), site.ID, javainspector.ClassloadersTreeRequest{})
	if err != nil || clTreeEnv == nil || clTreeEnv.Status != "ok" {
		t.Fatalf("InspectJavaClassloaders(with mounted JARs) failed: env=%+v err=%v", clTreeEnv, err)
	}
	clTreeMap := toJSONMap(t, clTreeEnv.Data)
	clRoots, _ := clTreeMap["roots"].([]any)
	alphaLoaderNode := findLoaderNodeInTree(clRoots, func(node map[string]any) bool {
		return node["jar_id"] == alphaJarID && node["jar_label"] == "alpha-jar"
	})
	if alphaLoaderNode == nil {
		t.Fatalf("mounted JAR %s (alpha-jar) missing from InspectJavaClassloaders tree: %+v", alphaJarID, clTreeMap)
	}
	alphaLoaderID, _ := alphaLoaderNode["loader_id"].(string)
	if alphaLoaderID == "" {
		t.Fatalf("alpha JAR loader node missing loader_id: %+v", alphaLoaderNode)
	}
	jarClsSearch, err := svc.SearchJavaClasses(ctx, app.AdminActor(), site.ID, javainspector.ClassesSearchRequest{
		Pattern:  "exta.AlphaUtil",
		Match:    "exact",
		LoaderID: alphaLoaderID,
	})
	if err != nil || jarClsSearch == nil || jarClsSearch.Status != "ok" {
		t.Fatalf("SearchJavaClasses(jar loader_id=%s) failed: env=%+v err=%v", alphaLoaderID, jarClsSearch, err)
	}
	if hits, _ := toJSONMap(t, jarClsSearch.Data)["classes"].([]any); len(hits) == 0 {
		t.Fatalf("SearchJavaClasses(jar loader_id) returned no hits for exta.AlphaUtil: %+v", jarClsSearch.Data)
	}
	if jarClsBC, berr := svc.GetJavaClassBytecode(ctx, app.AdminActor(), site.ID, javainspector.ClassesBytecodeRequest{
		ClassName: "exta.AlphaUtil",
		LoaderID:  alphaLoaderID,
	}); berr != nil || jarClsBC == nil || jarClsBC.Status != "ok" {
		t.Fatalf("GetJavaClassBytecode(exta.AlphaUtil on jar loader) failed: env=%+v err=%v", jarClsBC, berr)
	}
	jarViaLoaderSnip, err := svc.RunJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetRunInput{
		Template: "body",
		Body:     `Class c = Class.forName("exta.AlphaUtil", true, this.getClass().getClassLoader()); return String.valueOf(c.getMethod("tag").invoke(null));`,
		Parent:   &javaexec.ParentSpec{Kind: "loader", LoaderID: alphaLoaderID},
	})
	if err != nil || jarViaLoaderSnip == nil || jarViaLoaderSnip.Status != "ok" {
		t.Fatalf("RunJavaSnippet(parent kind=loader -> mounted JAR) failed: env=%+v err=%v", jarViaLoaderSnip, err)
	}
	if sd, ok := jarViaLoaderSnip.Data.(app.JavaSnippetRunData); !ok || sd.Result != "alpha" {
		t.Fatalf("RunJavaSnippet(parent kind=loader -> mounted JAR) unexpected data: %+v", jarViaLoaderSnip.Data)
	}

	if _, uerr := svc.UnloadJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARUnloadInput{JarID: alphaJarID}); uerr != nil {
		t.Fatalf("UnloadJavaJAR(alpha) failed: %v", uerr)
	}
	if _, uerr := svc.UnloadJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARUnloadInput{JarID: betaJarID}); uerr != nil {
		t.Fatalf("UnloadJavaJAR(beta) failed: %v", uerr)
	}

	// Multi-class snippet artifact loaded as memory JAR and invoked
	multiData := compileJavaExecClass(t, ctx, svc, site.ID,
		`package extlib; class HelperMulti { static String msg() { return "multi-ok"; } } public class MultiProbe { public String run() { return HelperMulti.msg(); } }`, "")
	artifactLoadEnv, err := svc.LoadJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARLoadInput{
		Action:     "load_memory",
		ArtifactID: multiData.ArtifactID,
		Label:      "multi-artifact",
	})
	if err != nil || artifactLoadEnv == nil || artifactLoadEnv.Status != "ok" {
		t.Fatalf("LoadJavaJAR(artifact) failed: env=%+v err=%v", artifactLoadEnv, err)
	}
	artifactJarID := javaExecMapString(javaExecDataMap(t, artifactLoadEnv), "jar_id")
	if artifactJarID == "" {
		t.Fatalf("LoadJavaJAR(artifact) missing jar_id")
	}
	multiInvokeEnv, err := svc.InvokeJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARInvokeInput{
		JarID: artifactJarID, ClassName: "extlib.MultiProbe", Method: "run",
	})
	if err != nil || multiInvokeEnv == nil || multiInvokeEnv.Status != "ok" {
		t.Fatalf("InvokeJavaJAR(multi artifact) failed: env=%+v err=%v", multiInvokeEnv, err)
	}
	if got := javaExecMapString(javaExecDataMap(t, multiInvokeEnv), "result"); got != "multi-ok" {
		t.Fatalf("InvokeJavaJAR(multi artifact) result=%q, want multi-ok", got)
	}
	if multiUnload, uerr := svc.UnloadJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARUnloadInput{JarID: artifactJarID}); uerr != nil || multiUnload == nil || multiUnload.Status != "ok" {
		t.Fatalf("UnloadJavaJAR(multi artifact) failed: env=%+v err=%v", multiUnload, uerr)
	}

	// Resource pagination (query + offset + total_resources) & 160 KiB UTF-8 output truncation
	bigOutData := compileJavaExecClass(t, ctx, svc, site.ID,
		`public class BigOut { public static String emit() { StringBuilder sb = new StringBuilder(); for (int i = 0; i < 65000; i++) sb.append('中'); return sb.toString(); } }`, "")
	bigOutClassBytes := compiledJavaExecClassBytes(t, bigOutData, "BigOut")
	resJarBytes := writeJavaExecTestJAR(t, "Manifest-Version: 1.0\r\n\r\n", []javaExecJarEntry{
		{Name: "BigOut.class", Data: bigOutClassBytes},
		{Name: "res/a.txt", Data: []byte("a")},
		{Name: "res/b.txt", Data: []byte("b")},
		{Name: "other/c.txt", Data: []byte("c")},
	})
	resJarEnv, err := svc.LoadJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARLoadInput{
		Action:      "load_memory",
		JarBytesB64: base64.StdEncoding.EncodeToString(resJarBytes),
		Label:       "res-page",
	})
	if err != nil || resJarEnv == nil || resJarEnv.Status != "ok" {
		t.Fatalf("LoadJavaJAR(res-page) failed: env=%+v err=%v", resJarEnv, err)
	}
	resJarID := javaExecMapString(javaExecDataMap(t, resJarEnv), "jar_id")
	resPageEnv, err := svc.InspectJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARInspectInput{
		Action:           "list_classes",
		JarID:            resJarID,
		Query:            "res/",
		Offset:           1,
		Limit:            1,
		IncludeResources: true,
	})
	if err != nil || resPageEnv == nil || resPageEnv.Status != "ok" {
		t.Fatalf("InspectJavaJAR(resource pagination) failed: env=%+v err=%v", resPageEnv, err)
	}
	resPageMap := javaExecDataMap(t, resPageEnv)
	gotRes := javaExecMapStringList(resPageMap, "resources")
	if javaExecMapString(resPageMap, "total_resources") != "2" || len(gotRes) != 1 || gotRes[0] != "res/b.txt" {
		t.Fatalf("resource pagination mismatch: total=%s resources=%+v", javaExecMapString(resPageMap, "total_resources"), gotRes)
	}
	truncEnv, err := svc.InvokeJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARInvokeInput{
		JarID: resJarID, ClassName: "BigOut", Method: "emit",
	})
	if err != nil || truncEnv == nil || truncEnv.Status != "ok" || !truncEnv.Truncated {
		t.Fatalf("InvokeJavaJAR(BigOut) expected truncated=true: env=%+v err=%v", truncEnv, err)
	}
	// UnloadSitePlugin(java.bytecode) must NOT tear down shared host while resJarID is still active (C11).
	oldHostID := truncEnv.HostID
	if _, uerr := svc.UnloadSitePlugin(ctx, app.AdminActor(), site.ID, assets.PluginIDBytecodeLoader); uerr != nil {
		t.Fatalf("UnloadSitePlugin(java.bytecode) failed: %v", uerr)
	}
	stillAliveEnv, err := svc.InvokeJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARInvokeInput{
		JarID: resJarID, ClassName: "BigOut", Method: "emit",
	})
	if err != nil || stillAliveEnv == nil || stillAliveEnv.Status != "ok" {
		t.Fatalf("expected active JAR %s to survive UnloadSitePlugin(java.bytecode): env=%+v err=%v", resJarID, stillAliveEnv, err)
	}
	// Full plugin unload ("*") unloads host -> rotates host_id -> old jar_id returns handle_not_found.
	if _, uerr := svc.UnloadSitePlugin(ctx, app.AdminActor(), site.ID, "*"); uerr != nil {
		t.Fatalf("UnloadSitePlugin(*) failed: %v", uerr)
	}
	newProbeEnv, err := svc.ProbeJavaCodeExec(ctx, app.AdminActor(), site.ID, "")
	if err != nil || newProbeEnv == nil || newProbeEnv.Status != "ok" {
		t.Fatalf("ProbeJavaCodeExec after host unload failed: env=%+v err=%v", newProbeEnv, err)
	}
	if oldHostID != "" && newProbeEnv.HostID == oldHostID {
		t.Fatalf("expected host_id rotation after full host unload, still %q", newProbeEnv.HostID)
	}
	staleEnv, err := svc.InvokeJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARInvokeInput{
		JarID: resJarID, ClassName: "BigOut", Method: "emit",
	})
	if err != nil || staleEnv == nil || staleEnv.Status != "error" || staleEnv.ErrorCode != "handle_not_found" {
		t.Fatalf("expected handle_not_found for stale jar_id after host rotation: env=%+v err=%v", staleEnv, err)
	}

	// ==================== Phase 3: java.jna & tools bridge ====================
	jnaStageDir := filepath.Join(evalRealTempDir(t), "jna-stage")
	if err := os.MkdirAll(jnaStageDir, 0o700); err != nil {
		t.Fatalf("mkdir jna stage: %v", err)
	}
	jnaInstallEnv, err := svc.ManageJavaJNATool(ctx, app.AdminActor(), site.ID, app.JavaJNARuntimeInput{
		Action:      "install",
		StagingPath: jnaStageDir,
	})
	if err != nil || jnaInstallEnv == nil || jnaInstallEnv.Status != "ok" {
		t.Fatalf("ManageJavaJNATool(install) failed: env=%+v err=%v", jnaInstallEnv, err)
	}
	jnaInstallMap := javaExecDataMap(t, jnaInstallEnv)
	if javaExecMapString(jnaInstallMap, "installed") != "1" {
		t.Fatalf("JNA install did not report installed=1: %+v", jnaInstallMap)
	}
	jnaExtractDir := javaExecMapString(jnaInstallMap, "extract_dir")
	if jnaExtractDir == "" {
		t.Fatalf("JNA install missing extract_dir: %+v", jnaInstallMap)
	}

	libName := "c"
	if runtime.GOOS == "windows" {
		libName = "msvcrt"
	}
	loadLibEnv, err := svc.InvokeJavaJNANative(ctx, app.AdminActor(), site.ID, app.JavaJNANativeInput{
		Action:  "load_library",
		Library: libName,
	})
	if err != nil || loadLibEnv == nil || loadLibEnv.Status != "ok" {
		t.Fatalf("InvokeJavaJNANative(load_library) failed: env=%+v err=%v", loadLibEnv, err)
	}
	libID := javaExecMapString(javaExecDataMap(t, loadLibEnv), "lib_id")
	if libID == "" {
		t.Fatalf("load_library missing lib_id: %+v", loadLibEnv.Data)
	}
	getFnEnv, err := svc.InvokeJavaJNANative(ctx, app.AdminActor(), site.ID, app.JavaJNANativeInput{
		Action: "get_function",
		LibID:  libID,
		Symbol: "strlen",
	})
	if err != nil || getFnEnv == nil || getFnEnv.Status != "ok" {
		t.Fatalf("InvokeJavaJNANative(get_function) failed: env=%+v err=%v", getFnEnv, err)
	}
	fnID := javaExecMapString(javaExecDataMap(t, getFnEnv), "fn_id")
	if fnID == "" {
		t.Fatalf("get_function missing fn_id: %+v", getFnEnv.Data)
	}
	invokeNativeEnv, err := svc.InvokeJavaJNANative(ctx, app.AdminActor(), site.ID, app.JavaJNANativeInput{
		Action:     "invoke",
		FnID:       fnID,
		ReturnType: "int64",
		NativeArgs: []app.JavaJNAArgSpec{{Type: "string", Value: "noone-jna"}},
	})
	if err != nil || invokeNativeEnv == nil || invokeNativeEnv.Status != "ok" {
		t.Fatalf("InvokeJavaJNANative(invoke strlen) failed: env=%+v err=%v", invokeNativeEnv, err)
	}
	if got := javaExecMapString(javaExecDataMap(t, invokeNativeEnv), "result"); got != "9" {
		t.Fatalf("InvokeJavaJNANative(strlen) result=%q, want 9", got)
	}
	allocStrEnv, err := svc.InvokeJavaJNANative(ctx, app.AdminActor(), site.ID, app.JavaJNANativeInput{
		Action: "alloc_string",
		Value:  "noone-jna",
	})
	if err != nil || allocStrEnv == nil || allocStrEnv.Status != "ok" {
		t.Fatalf("InvokeJavaJNANative(alloc_string) failed: env=%+v err=%v", allocStrEnv, err)
	}
	strID := javaExecMapString(javaExecDataMap(t, allocStrEnv), "str_id")
	if strID == "" {
		t.Fatalf("alloc_string missing str_id: %+v", allocStrEnv.Data)
	}
	readStrEnv, err := svc.InvokeJavaJNANative(ctx, app.AdminActor(), site.ID, app.JavaJNANativeInput{
		Action: "read_string",
		StrID:  strID,
	})
	if err != nil || readStrEnv == nil || readStrEnv.Status != "ok" {
		t.Fatalf("InvokeJavaJNANative(read_string) failed: env=%+v err=%v", readStrEnv, err)
	}
	if got := javaExecMapString(javaExecDataMap(t, readStrEnv), "value"); got != "noone-jna" {
		t.Fatalf("InvokeJavaJNANative(read_string) value=%q, want noone-jna", got)
	}
	if freeEnv, ferr := svc.InvokeJavaJNANative(ctx, app.AdminActor(), site.ID, app.JavaJNANativeInput{Action: "free", StrID: strID}); ferr != nil || freeEnv == nil || freeEnv.Status != "ok" {
		t.Fatalf("InvokeJavaJNANative(free) failed: env=%+v err=%v", freeEnv, ferr)
	}
	// Single allocation cap (>16 MiB) must fail with allocation_limit_exceeded
	overAllocEnv, err := svc.InvokeJavaJNANative(ctx, app.AdminActor(), site.ID, app.JavaJNANativeInput{
		Action: "alloc",
		Size:   17 * 1024 * 1024,
	})
	if err != nil || overAllocEnv == nil || overAllocEnv.Status != "error" || overAllocEnv.ErrorCode != "allocation_limit_exceeded" {
		t.Fatalf("InvokeJavaJNANative(alloc 17 MiB) expected allocation_limit_exceeded: env=%+v err=%v", overAllocEnv, err)
	}

	// Tools bridge lifecycle
	acquireEnv, err := svc.ManageJavaJNATool(ctx, app.AdminActor(), site.ID, app.JavaJNARuntimeInput{
		Action: "bridge_acquire", ToolID: "jna", ConsumerID: "test.consumer",
	})
	if err != nil || acquireEnv == nil || acquireEnv.Status != "ok" {
		t.Fatalf("ManageJavaJNATool(bridge_acquire) failed: env=%+v err=%v", acquireEnv, err)
	}
	leaseID := javaExecMapString(javaExecDataMap(t, acquireEnv), "lease_id")
	if leaseID == "" {
		t.Fatalf("bridge_acquire missing lease_id: %+v", acquireEnv.Data)
	}
	bridgeInvokeEnv, err := svc.ManageJavaJNATool(ctx, app.AdminActor(), site.ID, app.JavaJNARuntimeInput{
		Action:     "bridge_invoke",
		ToolID:     "jna",
		LeaseID:    leaseID,
		ToolAction: "load_library",
		CallArgs:   map[string]any{"library": libName},
	})
	if err != nil || bridgeInvokeEnv == nil || bridgeInvokeEnv.Status != "ok" {
		t.Fatalf("ManageJavaJNATool(bridge_invoke load_library) failed: env=%+v err=%v", bridgeInvokeEnv, err)
	}
	if javaExecMapString(javaExecDataMap(t, bridgeInvokeEnv), "lib_id") == "" {
		t.Fatalf("bridge_invoke missing lib_id: %+v", bridgeInvokeEnv.Data)
	}
	uninstallBlockedEnv, err := svc.ManageJavaJNATool(ctx, app.AdminActor(), site.ID, app.JavaJNARuntimeInput{Action: "uninstall", Force: false})
	if err != nil || uninstallBlockedEnv == nil || uninstallBlockedEnv.Status != "error" || uninstallBlockedEnv.ErrorCode != "handle_in_use" {
		t.Fatalf("ManageJavaJNATool(uninstall without force) expected handle_in_use: env=%+v err=%v", uninstallBlockedEnv, err)
	}
	releaseEnv, err := svc.ManageJavaJNATool(ctx, app.AdminActor(), site.ID, app.JavaJNARuntimeInput{Action: "bridge_release", LeaseID: leaseID})
	if err != nil || releaseEnv == nil || releaseEnv.Status != "ok" {
		t.Fatalf("ManageJavaJNATool(bridge_release) failed: env=%+v err=%v", releaseEnv, err)
	}
	if javaExecMapString(javaExecDataMap(t, releaseEnv), "released") != "1" {
		t.Fatalf("bridge_release did not report released=1: %+v", releaseEnv.Data)
	}
	uninstallEnv, err := svc.ManageJavaJNATool(ctx, app.AdminActor(), site.ID, app.JavaJNARuntimeInput{Action: "uninstall", Force: false})
	if err != nil || uninstallEnv == nil || uninstallEnv.Status != "ok" {
		t.Fatalf("ManageJavaJNATool(uninstall) failed: env=%+v err=%v", uninstallEnv, err)
	}
	if _, statErr := os.Stat(jnaExtractDir); !os.IsNotExist(statErr) {
		t.Fatalf("expected JNA extract_dir %q cleaned up, stat err=%v", jnaExtractDir, statErr)
	}

	// ==================== Phase 4: native.loader ====================
	nativeProbeEnv, err := svc.ProbeNativeLoader(ctx, app.AdminActor(), site.ID, app.JavaNativeProbeInput{VerifyHelper: true})
	if err != nil || nativeProbeEnv == nil || nativeProbeEnv.Status != "ok" {
		t.Fatalf("ProbeNativeLoader failed: env=%+v err=%v", nativeProbeEnv, err)
	}
	nativeProbeMap := javaExecDataMap(t, nativeProbeEnv)
	if !strings.Contains(javaExecMapString(nativeProbeMap, "stdout"), "HELPER_OK") {
		t.Fatalf("ProbeNativeLoader stdout missing HELPER_OK: %+v", nativeProbeMap)
	}

	_, err = svc.ExecuteNativeShellcode(ctx, app.AdminActor(), site.ID, app.JavaNativeShellcodeInput{
		PayloadHex:       "90",
		DeclaredOS:       "linux",
		DeclaredArch:     "x86_64",
		DeclaredBits:     "64",
		ExecutionMode:    "in_process",
		ConfirmInProcess: false,
	})
	if code, ok := javaexec.IsErrorCode(err); !ok || code != "confirmation_required" {
		t.Fatalf("ExecuteNativeShellcode(in_process unconfirmed) err=%v, want confirmation_required", err)
	}

	switch {
	case (runtime.GOOS == "darwin" || runtime.GOOS == "linux") && runtime.GOARCH == "arm64":
		testNativeShellcodeMode(t, ctx, svc, site.ID, runtime.GOOS, "aarch64", "64", "40058052c0035fd6", "000020d4", "00000014")
	case (runtime.GOOS == "darwin" || runtime.GOOS == "linux") && runtime.GOARCH == "amd64":
		testNativeShellcodeMode(t, ctx, svc, site.ID, runtime.GOOS, "x86_64", "64", "b82a000000c3", "0f0b", "ebfe")
	default:
		t.Logf("Skipping native shellcode host-arch execution checks for %s/%s", runtime.GOOS, runtime.GOARCH)
	}

	// Ensure JNA (which in_process mode auto-installs) is uninstalled before testing MCP sandboxed install.
	_, _ = svc.ManageJavaJNATool(ctx, app.AdminActor(), site.ID, app.JavaJNARuntimeInput{Action: "uninstall", Force: true})

	// MCP allowed_roots with empty staging_path must stage inside allowed_roots (never /tmp).
	mcpSandboxDir := filepath.Join(evalRealTempDir(t), "mcp-sandbox")
	if err := os.MkdirAll(mcpSandboxDir, 0o700); err != nil {
		t.Fatalf("mkdir mcp sandbox: %v", err)
	}
	if _, err := svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopeCodeExecRead, app.ScopeCodeExecManage, app.ScopeNativeExecute},
		AllowedRoots: []string{mcpSandboxDir},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission: %v", err)
	}
	mcpActor := app.Actor{Type: "mcp", ClientID: "mcp-sandbox-test"}
	// If Admin already installed JNA outside mcpSandboxDir, MCP install must fail with path_not_allowed.
	if _, err := svc.ManageJavaJNATool(ctx, app.AdminActor(), site.ID, app.JavaJNARuntimeInput{Action: "install"}); err != nil {
		t.Fatalf("Admin JNA install before MCP containment check failed: %v", err)
	}
	if blockedEnv, berr := svc.ManageJavaJNATool(ctx, mcpActor, site.ID, app.JavaJNARuntimeInput{Action: "install"}); berr == nil {
		t.Fatalf("MCP JNA install with Admin JNA outside allowed_roots unexpectedly succeeded: %+v", blockedEnv)
	} else if code, ok := javaexec.IsErrorCode(berr); !ok || code != "path_not_allowed" {
		t.Fatalf("MCP JNA install outside allowed_roots err=%v, want path_not_allowed", berr)
	}
	_, _ = svc.ManageJavaJNATool(ctx, app.AdminActor(), site.ID, app.JavaJNARuntimeInput{Action: "uninstall", Force: true})

	mcpJNAEnv, err := svc.ManageJavaJNATool(ctx, mcpActor, site.ID, app.JavaJNARuntimeInput{
		Action:      "install",
		StagingPath: "",
	})
	if err != nil || mcpJNAEnv == nil || mcpJNAEnv.Status != "ok" {
		t.Fatalf("MCP ManageJavaJNATool(install empty staging_path) failed: env=%+v err=%v", mcpJNAEnv, err)
	}
	mcpExtractDir := javaExecMapString(javaExecDataMap(t, mcpJNAEnv), "extract_dir")
	if rel, relErr := filepath.Rel(mcpSandboxDir, mcpExtractDir); relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		t.Fatalf("MCP JNA extract_dir %q escaped allowed_roots %q (rel=%q err=%v)", mcpExtractDir, mcpSandboxDir, rel, relErr)
	}
	_, _ = svc.ManageJavaJNATool(ctx, mcpActor, site.ID, app.JavaJNARuntimeInput{Action: "uninstall", Force: true})

	nonexistentRoot := filepath.Join(evalRealTempDir(t), "no-such-root")
	if _, err := svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopeCodeExecRead, app.ScopeCodeExecManage, app.ScopeNativeExecute},
		AllowedRoots: []string{nonexistentRoot},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission(nonexistent): %v", err)
	}
	deniedSCEnv, deniedSCErr := svc.ExecuteNativeShellcode(ctx, mcpActor, site.ID, app.JavaNativeShellcodeInput{
		PayloadHex:   "90",
		DeclaredOS:   runtime.GOOS,
		DeclaredArch: map[string]string{"arm64": "aarch64", "amd64": "x86_64"}[runtime.GOARCH],
		DeclaredBits: "64",
		StagingPath:  "",
	})
	if deniedSCErr == nil && (deniedSCEnv == nil || deniedSCEnv.Status != "error" || deniedSCEnv.ErrorCode != "staging_not_writable") {
		t.Fatalf("expected MCP ExecuteNativeShellcode with nonexistent allowed_roots to fail with staging_not_writable (or err), got env=%+v err=%v", deniedSCEnv, deniedSCErr)
	}

	if runtime.GOOS != "windows" {
		pePath := filepath.Join(t.TempDir(), "payload.bin")
		if err := os.WriteFile(pePath, []byte("MZ\x90\x00"), 0o600); err != nil {
			t.Fatalf("write PE test payload: %v", err)
		}
		peEnv, perr := svc.ExecuteNativePE(ctx, app.AdminActor(), site.ID, app.JavaNativePEInput{PayloadPath: pePath})
		if perr == nil || peEnv != nil {
			t.Fatalf("ExecuteNativePE on %s expected unsupported_platform error, got env=%+v err=%v", runtime.GOOS, peEnv, perr)
		}
		if code, ok := javaexec.IsErrorCode(perr); !ok || code != "unsupported_platform" {
			t.Fatalf("ExecuteNativePE on %s error=%v, want unsupported_platform", runtime.GOOS, perr)
		}
	}
}

func testNativeShellcodeMode(t *testing.T, ctx context.Context, svc *app.Service, siteID, declaredOS, declaredArch, declaredBits, return42Hex, crashHex, loopHex string) {
	t.Helper()
	returnEnv, err := svc.ExecuteNativeShellcode(ctx, app.AdminActor(), siteID, app.JavaNativeShellcodeInput{
		PayloadHex:    return42Hex,
		DeclaredOS:    declaredOS,
		DeclaredArch:  declaredArch,
		DeclaredBits:  declaredBits,
		ExecutionMode: "helper",
	})
	if err != nil {
		t.Fatalf("ExecuteNativeShellcode(return 42, %s/%s/%s) failed: %v", declaredOS, declaredArch, declaredBits, err)
	}
	if returnEnv == nil || returnEnv.Status != "ok" {
		t.Fatalf("ExecuteNativeShellcode(return 42, %s/%s/%s) failed: env=%+v err=%v", declaredOS, declaredArch, declaredBits, returnEnv, err)
	}
	returnMap := javaExecDataMap(t, returnEnv)
	if javaExecMapString(returnMap, "exit_code") != "42" || javaExecMapString(returnMap, "crashed") != "0" {
		t.Fatalf("ExecuteNativeShellcode(return 42) expected exit_code=42 crashed=0: %+v", returnMap)
	}

	// Infinite loop timeout kill in isolated helper
	toEnv, err := svc.ExecuteNativeShellcode(ctx, app.AdminActor(), siteID, app.JavaNativeShellcodeInput{
		PayloadHex:    loopHex,
		DeclaredOS:    declaredOS,
		DeclaredArch:  declaredArch,
		DeclaredBits:  declaredBits,
		ExecutionMode: "helper",
		TimeoutMS:     350,
	})
	if err != nil || toEnv == nil || toEnv.Status != "error" || toEnv.ErrorCode != "execution_timeout" {
		t.Fatalf("ExecuteNativeShellcode(timeout) expected execution_timeout: env=%+v err=%v", toEnv, err)
	}
	if javaExecMapString(javaExecDataMap(t, toEnv), "timed_out") != "1" {
		t.Fatalf("ExecuteNativeShellcode(timeout) expected timed_out=1: %+v", toEnv.Data)
	}

	// Confirmed in_process shellcode execution
	inProcEnv, err := svc.ExecuteNativeShellcode(ctx, app.AdminActor(), siteID, app.JavaNativeShellcodeInput{
		PayloadHex:       return42Hex,
		DeclaredOS:       declaredOS,
		DeclaredArch:     declaredArch,
		DeclaredBits:     declaredBits,
		ExecutionMode:    "in_process",
		ConfirmInProcess: true,
	})
	if err != nil || inProcEnv == nil || inProcEnv.Status != "ok" {
		t.Fatalf("ExecuteNativeShellcode(in_process) failed: env=%+v err=%v", inProcEnv, err)
	}
	inProcMap := javaExecDataMap(t, inProcEnv)
	if javaExecMapString(inProcMap, "execution_mode") != "in_process" || javaExecMapString(inProcMap, "exit_code") != "42" {
		t.Fatalf("ExecuteNativeShellcode(in_process) unexpected result: %+v", inProcMap)
	}

	crashEnv, err := svc.ExecuteNativeShellcode(ctx, app.AdminActor(), siteID, app.JavaNativeShellcodeInput{
		PayloadHex:    crashHex,
		DeclaredOS:    declaredOS,
		DeclaredArch:  declaredArch,
		DeclaredBits:  declaredBits,
		ExecutionMode: "helper",
	})
	if err != nil || crashEnv == nil || crashEnv.Status != "ok" {
		t.Fatalf("ExecuteNativeShellcode(crash) failed: env=%+v err=%v", crashEnv, err)
	}
	crashMap := javaExecDataMap(t, crashEnv)
	if javaExecMapString(crashMap, "crashed") != "1" {
		t.Fatalf("ExecuteNativeShellcode(crash) expected crashed=1: %+v", crashMap)
	}
	probeEnv, err := svc.ProbeJavaCodeExec(ctx, app.AdminActor(), siteID, "")
	if err != nil || probeEnv == nil || probeEnv.Status != "ok" {
		t.Fatalf("target JVM did not survive helper crash: env=%+v err=%v", probeEnv, err)
	}
}

func buildMinimalTestPE(is64, isDLL bool) []byte {
	img := make([]byte, 0x400)
	img[0], img[1] = 'M', 'Z'
	const peOff = 0x40
	binary.LittleEndian.PutUint32(img[0x3c:0x40], peOff)
	copy(img[peOff:peOff+4], []byte{'P', 'E', 0, 0})

	fh := peOff + 4
	chars := uint16(0x0102)
	optSize := uint16(0xE0)
	machine := uint16(0x014C)
	if is64 {
		machine = 0x8664
		optSize = 0xF0
		chars = 0x0022
	}
	if isDLL {
		chars |= 0x2000
	}
	binary.LittleEndian.PutUint16(img[fh:fh+2], machine)
	binary.LittleEndian.PutUint16(img[fh+2:fh+4], 1)
	binary.LittleEndian.PutUint16(img[fh+16:fh+18], optSize)
	binary.LittleEndian.PutUint16(img[fh+18:fh+20], chars)

	oh := fh + 20
	if is64 {
		binary.LittleEndian.PutUint16(img[oh:oh+2], 0x020B)
		binary.LittleEndian.PutUint32(img[oh+16:oh+20], 0x1000)
		binary.LittleEndian.PutUint64(img[oh+24:oh+32], 0x140000000)
		binary.LittleEndian.PutUint32(img[oh+32:oh+36], 0x1000)
		binary.LittleEndian.PutUint32(img[oh+36:oh+40], 0x200)
		binary.LittleEndian.PutUint32(img[oh+56:oh+60], 0x2000)
		binary.LittleEndian.PutUint32(img[oh+60:oh+64], 0x200)
		binary.LittleEndian.PutUint32(img[oh+108:oh+112], 16)
		if isDLL {
			binary.LittleEndian.PutUint32(img[oh+112:oh+116], 0x1100)
			binary.LittleEndian.PutUint32(img[oh+116:oh+120], 0x80)
		}
	} else {
		binary.LittleEndian.PutUint16(img[oh:oh+2], 0x010B)
		binary.LittleEndian.PutUint32(img[oh+16:oh+20], 0x1000)
		binary.LittleEndian.PutUint32(img[oh+28:oh+32], 0x00400000)
		binary.LittleEndian.PutUint32(img[oh+32:oh+36], 0x1000)
		binary.LittleEndian.PutUint32(img[oh+36:oh+40], 0x200)
		binary.LittleEndian.PutUint32(img[oh+56:oh+60], 0x2000)
		binary.LittleEndian.PutUint32(img[oh+60:oh+64], 0x200)
		binary.LittleEndian.PutUint32(img[oh+92:oh+96], 16)
	}

	sh := oh + int(optSize)
	copy(img[sh:sh+8], ".text")
	binary.LittleEndian.PutUint32(img[sh+8:sh+12], 0x1000)
	binary.LittleEndian.PutUint32(img[sh+12:sh+16], 0x1000)
	binary.LittleEndian.PutUint32(img[sh+16:sh+20], 0x200)
	binary.LittleEndian.PutUint32(img[sh+20:sh+24], 0x200)
	binary.LittleEndian.PutUint32(img[sh+36:sh+40], 0x60000020)

	const raw = 0x200
	if isDLL && is64 {
		// DllMain -> return TRUE (1)
		copy(img[raw:raw+6], []byte{0xB8, 0x01, 0x00, 0x00, 0x00, 0xC3})
		// RunExport at RVA 0x1020 -> return 42
		copy(img[raw+0x20:raw+0x26], []byte{0xB8, 0x2A, 0x00, 0x00, 0x00, 0xC3})
		// IMAGE_EXPORT_DIRECTORY at RVA 0x1100
		exp := raw + 0x100
		binary.LittleEndian.PutUint32(img[exp+16:exp+20], 1)
		binary.LittleEndian.PutUint32(img[exp+20:exp+24], 1)
		binary.LittleEndian.PutUint32(img[exp+24:exp+28], 1)
		binary.LittleEndian.PutUint32(img[exp+28:exp+32], 0x1140)
		binary.LittleEndian.PutUint32(img[exp+32:exp+36], 0x1144)
		binary.LittleEndian.PutUint32(img[exp+36:exp+40], 0x1148)
		binary.LittleEndian.PutUint32(img[raw+0x140:raw+0x144], 0x1020)
		binary.LittleEndian.PutUint32(img[raw+0x144:raw+0x148], 0x1150)
		binary.LittleEndian.PutUint16(img[raw+0x148:raw+0x14A], 0)
		copy(img[raw+0x150:], "RunExport\x00")
	} else {
		// EXE entry -> mov eax, 42; ret
		copy(img[raw:raw+6], []byte{0xB8, 0x2A, 0x00, 0x00, 0x00, 0xC3})
	}
	return img
}

func TestJavaCodeExecWindowsNativeRealJVM(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows-only native PE & helper real-JVM test")
	}
	jdk := resolveTestJDKHome(t)
	psk := bytes.Repeat([]byte{0x6b}, 32)
	endpoint := startRealJavaNNEPServer(t, jdk, psk)

	svc, err := app.Open(app.Options{WorkspaceDir: t.TempDir()})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	ctx := t.Context()
	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:             "RealJavaExec-WindowsNative",
		Runtime:          "java",
		Endpoint:         endpoint,
		PSKHex:           hex.EncodeToString(psk),
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	// 1. JNA msvcrt strlen
	jnaInst, err := svc.ManageJavaJNATool(ctx, app.AdminActor(), site.ID, app.JavaJNARuntimeInput{Action: "install"})
	if err != nil || jnaInst == nil || jnaInst.Status != "ok" {
		t.Fatalf("Windows JNA install failed: env=%+v err=%v", jnaInst, err)
	}
	libEnv, err := svc.InvokeJavaJNANative(ctx, app.AdminActor(), site.ID, app.JavaJNANativeInput{Action: "load_library", Library: "msvcrt"})
	if err != nil || libEnv == nil || libEnv.Status != "ok" {
		t.Fatalf("Windows load_library(msvcrt) failed: env=%+v err=%v", libEnv, err)
	}
	fnEnv, err := svc.InvokeJavaJNANative(ctx, app.AdminActor(), site.ID, app.JavaJNANativeInput{
		Action: "get_function", LibID: javaExecMapString(javaExecDataMap(t, libEnv), "lib_id"), Symbol: "strlen",
	})
	if err != nil || fnEnv == nil || fnEnv.Status != "ok" {
		t.Fatalf("Windows get_function(strlen) failed: env=%+v err=%v", fnEnv, err)
	}
	callEnv, err := svc.InvokeJavaJNANative(ctx, app.AdminActor(), site.ID, app.JavaJNANativeInput{
		Action: "invoke", FnID: javaExecMapString(javaExecDataMap(t, fnEnv), "fn_id"), ReturnType: "int64",
		NativeArgs: []app.JavaJNAArgSpec{{Type: "string", Value: "noone-win"}},
	})
	if err != nil || callEnv == nil || callEnv.Status != "ok" || javaExecMapString(javaExecDataMap(t, callEnv), "result") != "9" {
		t.Fatalf("Windows strlen failed: env=%+v err=%v", callEnv, err)
	}
	_, _ = svc.ManageJavaJNATool(ctx, app.AdminActor(), site.ID, app.JavaJNARuntimeInput{Action: "uninstall", Force: true})

	// 2. Native helper probe & shellcode (helper + confirmed in_process + crash isolation)
	probeEnv, err := svc.ProbeNativeLoader(ctx, app.AdminActor(), site.ID, app.JavaNativeProbeInput{VerifyHelper: true})
	if err != nil || probeEnv == nil || probeEnv.Status != "ok" || !strings.Contains(javaExecMapString(javaExecDataMap(t, probeEnv), "stdout"), "HELPER_OK") {
		t.Fatalf("Windows ProbeNativeLoader failed: env=%+v err=%v", probeEnv, err)
	}
	testNativeShellcodeMode(t, ctx, svc, site.ID, "windows", "x86_64", "64", "b82a000000c3", "0f0b", "ebfe")

	// 3. PE execution: inline x64 EXE, inline x64 DLL export, and remote payload_path x86 (32-bit) EXE!
	pe64Exe := buildMinimalTestPE(true, false)
	pe64ExeEnv, err := svc.ExecuteNativePE(ctx, app.AdminActor(), site.ID, app.JavaNativePEInput{
		PayloadHex: hex.EncodeToString(pe64Exe),
	})
	if err != nil || pe64ExeEnv == nil || pe64ExeEnv.Status != "ok" || javaExecMapString(javaExecDataMap(t, pe64ExeEnv), "exit_code") != "42" {
		t.Fatalf("Windows PE64 EXE failed: env=%+v err=%v", pe64ExeEnv, err)
	}

	pe64Dll := buildMinimalTestPE(true, true)
	pe64DllEnv, err := svc.ExecuteNativePE(ctx, app.AdminActor(), site.ID, app.JavaNativePEInput{
		PayloadHex: hex.EncodeToString(pe64Dll),
		ExportName: "RunExport",
	})
	if err != nil || pe64DllEnv == nil || pe64DllEnv.Status != "ok" || javaExecMapString(javaExecDataMap(t, pe64DllEnv), "exit_code") != "42" {
		t.Fatalf("Windows PE64 DLL export failed: env=%+v err=%v", pe64DllEnv, err)
	}

	pe32Path := filepath.Join(t.TempDir(), "test-x86.exe")
	if err := os.WriteFile(pe32Path, buildMinimalTestPE(false, false), 0o600); err != nil {
		t.Fatalf("write PE32 file: %v", err)
	}
	pe32Env, err := svc.ExecuteNativePE(ctx, app.AdminActor(), site.ID, app.JavaNativePEInput{
		PayloadPath: pe32Path,
	})
	if err != nil || pe32Env == nil || pe32Env.Status != "ok" || javaExecMapString(javaExecDataMap(t, pe32Env), "exit_code") != "42" {
		t.Fatalf("Windows remote payload_path PE32 EXE failed: env=%+v err=%v", pe32Env, err)
	}
	_, _ = svc.UnloadSitePlugin(ctx, app.AdminActor(), site.ID, "*")
}

func TestJavaExecControlPlaneRemediation(t *testing.T) {
	ctx := t.Context()
	svc, err := app.Open(app.Options{WorkspaceDir: evalRealTempDir(t)})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	// 1. Offline non-Java site rejects all 15 service methods locally with unsupported_runtime (no network dial).
	nonJavaSite, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:     "Offline-NonJava",
		Runtime:  "php",
		Endpoint: "http://127.0.0.1:1/unreachable",
	})
	if err != nil {
		t.Fatalf("CreateSite(php): %v", err)
	}
	assertUnsupportedRT := func(name string, err error) {
		t.Helper()
		if code, ok := javaexec.IsErrorCode(err); !ok || code != "unsupported_runtime" {
			t.Fatalf("%s on non-Java site err=%v, want unsupported_runtime", name, err)
		}
	}
	_, _, _, err = svc.GetJavaExecArtifact(ctx, nonJavaSite.ID, "jeart_1", "")
	assertUnsupportedRT("GetJavaExecArtifact", err)
	_, err = svc.ListJavaExecHistory(ctx, nonJavaSite.ID, store.JavaExecHistoryQuery{Limit: 10})
	assertUnsupportedRT("ListJavaExecHistory", err)
	_, err = svc.ProbeJavaCodeExec(ctx, app.AdminActor(), nonJavaSite.ID, "")
	assertUnsupportedRT("ProbeJavaCodeExec", err)
	_, err = svc.RunJavaBytecode(ctx, app.AdminActor(), nonJavaSite.ID, app.JavaBytecodeRunInput{ClassBytesHex: "cafebabe"})
	assertUnsupportedRT("RunJavaBytecode", err)
	_, err = svc.CompileJavaSnippet(ctx, app.AdminActor(), nonJavaSite.ID, app.JavaSnippetCompileInput{Template: "body", Body: `return "x";`})
	assertUnsupportedRT("CompileJavaSnippet", err)
	_, err = svc.RunJavaSnippet(ctx, app.AdminActor(), nonJavaSite.ID, app.JavaSnippetRunInput{Template: "body", Body: `return "x";`})
	assertUnsupportedRT("RunJavaSnippet", err)
	_, err = svc.LoadJavaJAR(ctx, app.AdminActor(), nonJavaSite.ID, app.JavaJARLoadInput{Action: "load_disk", Path: "/tmp/a.jar"})
	assertUnsupportedRT("LoadJavaJAR", err)
	_, err = svc.InspectJavaJAR(ctx, app.AdminActor(), nonJavaSite.ID, app.JavaJARInspectInput{Action: "list_jars"})
	assertUnsupportedRT("InspectJavaJAR", err)
	_, err = svc.InvokeJavaJAR(ctx, app.AdminActor(), nonJavaSite.ID, app.JavaJARInvokeInput{JarID: "jar_1"})
	assertUnsupportedRT("InvokeJavaJAR", err)
	_, err = svc.UnloadJavaJAR(ctx, app.AdminActor(), nonJavaSite.ID, app.JavaJARUnloadInput{JarID: "jar_1"})
	assertUnsupportedRT("UnloadJavaJAR", err)
	_, err = svc.ManageJavaJNATool(ctx, app.AdminActor(), nonJavaSite.ID, app.JavaJNARuntimeInput{Action: "status"})
	assertUnsupportedRT("ManageJavaJNATool", err)
	_, err = svc.InvokeJavaJNANative(ctx, app.AdminActor(), nonJavaSite.ID, app.JavaJNANativeInput{Action: "list_handles"})
	assertUnsupportedRT("InvokeJavaJNANative", err)
	_, err = svc.ProbeNativeLoader(ctx, app.AdminActor(), nonJavaSite.ID, app.JavaNativeProbeInput{})
	assertUnsupportedRT("ProbeNativeLoader", err)
	_, err = svc.ExecuteNativeShellcode(ctx, app.AdminActor(), nonJavaSite.ID, app.JavaNativeShellcodeInput{PayloadHex: "90", DeclaredOS: "linux", DeclaredArch: "x86_64", DeclaredBits: "64"})
	assertUnsupportedRT("ExecuteNativeShellcode", err)
	_, err = svc.ExecuteNativePE(ctx, app.AdminActor(), nonJavaSite.ID, app.JavaNativePEInput{PayloadPath: "/tmp/a.exe"})
	assertUnsupportedRT("ExecuteNativePE", err)

	// 2. Real NNEP/4.0 protocol harness for timeout propagation, remote staging_dir allowed_roots re-verification,
	// pendingJarUploads session limits/256KiB cap, ClasspathJarB64 decoupling, export digest verification, and fine-grained UnloadSitePlugin.
	var (
		mu                  sync.Mutex
		remoteStagingDir    = "/sandbox/allowed/stage"
		remoteOSName        = "Linux"
		remoteOSArch        = "x86_64"
		uploadSeq           atomic.Int32
		lastBytecodeTOArg   string
		lastBytecodeWireTO  int32
		lastLayerUnloadID   string
		lastLayerUnloadForc string
		hostUnloadedCount   int
		hostActiveJARs      = "0"
		hostRemainingLayers = "0"
		corruptExportJAR    bool
		exportJarBytes      []byte
		exportJarSHA        string
		listJarsItems       []any
		lastSnippetParentSH string
		lastPEArgText       string
		seenAllowedRoots    = map[string]string{}
	)

	psk := bytes.Repeat([]byte{0x77}, 32)
	nnepSrv := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
		PSK:              psk,
		RuntimeLanguage:  "java",
		RuntimeVersion:   "17.0.10",
		EnableWebSocket:  false,
		EnableHTTPDuplex: false,
		Handler: func(_ context.Context, req map[string]any) map[string]any {
			op, _ := ntlv.GetString(req, "op")
			switch op {
			case "plugin_list":
				return map[string]any{"status": "ok", "runtime": "java", "cache_mode": "memory", "plugins": []any{}}
			case "plugin_load":
				pid, _ := ntlv.GetString(req, "plugin_id")
				pver, _ := ntlv.GetString(req, "plugin_ver")
				return map[string]any{"status": "ok", "runtime": "java", "plugin_id": pid, "plugin_ver": pver}
			case "plugin_unload":
				pid, _ := ntlv.GetString(req, "plugin_id")
				mu.Lock()
				if pid == assets.PluginIDJavaCodeExecHost {
					hostUnloadedCount++
				}
				mu.Unlock()
				return map[string]any{"status": "ok", "runtime": "java", "unloaded": int32(1)}
			case "plugin_exec":
				pid, _ := ntlv.GetString(req, "plugin_id")
				wireTO, _ := ntlv.GetInt32(req, "timeout_ms")
				args, _ := req["args"].(map[string]any)
				if pid == assets.PluginIDBytecodeLoader {
					mu.Lock()
					lastBytecodeTOArg = ntlv.ScalarString(args["timeout_ms"])
					lastBytecodeWireTO = wireTO
					mu.Unlock()
					return map[string]any{
						"status":  "ok",
						"runtime": "java",
						"data": map[string]any{
							"ok":         "1",
							"class_name": "Demo",
							"method":     "run",
							"result":     "ok",
						},
					}
				}
				if pid == assets.PluginIDJavaCodeExecSnippetRunner {
					mu.Lock()
					lastSnippetParentSH = ntlv.ScalarString(args["expected_parent_jar_sha256"])
					if ar := ntlv.ScalarString(args["allowed_roots"]); ar != "" {
						seenAllowedRoots["snippet.runner"] = ar
					}
					mu.Unlock()
					return map[string]any{
						"status":  "ok",
						"runtime": "java",
						"data":    map[string]any{"ok": "1", "result": "snippet-ok"},
					}
				}
				if pid == assets.PluginIDJavaCodeExecHost {
					act := ntlv.ScalarString(args["action"])
					switch act {
					case "probe":
						mu.Lock()
						sd := remoteStagingDir
						osn := remoteOSName
						osa := remoteOSArch
						if ar := ntlv.ScalarString(args["allowed_roots"]); ar != "" {
							seenAllowedRoots["host.probe"] = ar
						}
						mu.Unlock()
						return map[string]any{
							"status":  "ok",
							"runtime": "java",
							"data": map[string]any{
								"ok":                 "1",
								"host_id":            "host_test_1",
								"java_version":       "17.0.10",
								"class_version":      "61.0",
								"class_major":        "61",
								"os_name":            osn,
								"os_arch":            osa,
								"bits":               "64",
								"staging_dir":        sd,
								"staging_writable":   "1",
								"staging_noexec":     "0",
								"jna_status":         "installed",
								"active_jars":        "2",
								"active_uploads":     "1",
								"active_jna_handles": "3",
								"active_tool_leases": "1",
								"helper_staged":      "1",
								"hung_exec_threads":  "4",
							},
						}
					case "assemble_begin":
						uid := fmt.Sprintf("upl_%d", uploadSeq.Add(1))
						return map[string]any{
							"status":  "ok",
							"runtime": "java",
							"data":    map[string]any{"ok": "1", "host_id": "host_test_1", "upload_id": uid},
						}
					case "assemble_append", "assemble_abort":
						return map[string]any{
							"status":  "ok",
							"runtime": "java",
							"data":    map[string]any{"ok": "1", "host_id": "host_test_1", "upload_id": ntlv.ScalarString(args["upload_id"])},
						}
					case "tools_bridge":
						subArgs, _ := args["sub_args"].(map[string]any)
						callArgs, _ := subArgs["call_args"].(map[string]any)
						mu.Lock()
						if ar := ntlv.ScalarString(subArgs["allowed_roots"]); ar != "" {
							seenAllowedRoots["tools_bridge"] = ar
						}
						if ar := ntlv.ScalarString(callArgs["allowed_roots"]); ar != "" {
							seenAllowedRoots["tools_bridge.call_args"] = ar
						}
						mu.Unlock()
						return map[string]any{
							"status":  "ok",
							"runtime": "java",
							"data":    map[string]any{"ok": "1", "host_id": "host_test_1"},
						}
					case "layer_unload":
						mu.Lock()
						lastLayerUnloadID = ntlv.ScalarString(args["layer_id"])
						lastLayerUnloadForc = ntlv.ScalarString(args["force"])
						remLayers := hostRemainingLayers
						actJars := hostActiveJARs
						mu.Unlock()
						return map[string]any{
							"status":  "ok",
							"runtime": "java",
							"data": map[string]any{
								"ok":               "1",
								"host_id":          "host_test_1",
								"remaining_layers": remLayers,
								"active_jars":      actJars,
								"active_uploads":   "0",
								"active_tools":     "0",
							},
						}
					case "layer_exec":
						lid := ntlv.ScalarString(args["layer_id"])
						largs, _ := args["layer_args"].(map[string]any)
						lact := ntlv.ScalarString(largs["action"])
						mu.Lock()
						if ar := ntlv.ScalarString(largs["allowed_roots"]); ar != "" {
							seenAllowedRoots[lid+":"+lact] = ar
						}
						if lid == assets.PluginIDBytecodeLoader {
							lastBytecodeTOArg = ntlv.ScalarString(largs["timeout_ms"])
							lastBytecodeWireTO = wireTO
						}
						if lid == assets.PluginIDJavaCodeExecSnippetRunner {
							lastSnippetParentSH = ntlv.ScalarString(largs["expected_parent_jar_sha256"])
						}
						if lid == javaexec.NativeHelperID && lact == "exec_pe" {
							lastPEArgText = ntlv.ScalarString(largs["arg_text"])
						}
						corrupt := corruptExportJAR
						rawJar := append([]byte(nil), exportJarBytes...)
						expSHA := exportJarSHA
						jarsSnapshot := append([]any(nil), listJarsItems...)
						mu.Unlock()

						if lid == javaexec.JARHostLayerID {
							switch lact {
							case "load_disk":
								return map[string]any{
									"status":  "ok",
									"runtime": "java",
									"data": map[string]any{
										"ok":      "1",
										"host_id": "host_test_1",
										"jar_id":  "jar_x",
										"mode":    "disk",
										"path":    ntlv.ScalarString(largs["path"]),
										"sha256":  strings.Repeat("a", 64),
									},
								}
							case "load_memory":
								return map[string]any{
									"status":  "ok",
									"runtime": "java",
									"data": map[string]any{
										"ok":      "1",
										"host_id": "host_test_1",
										"jar_id":  "jar_mem_1",
										"mode":    "memory",
										"sha256":  expSHA,
									},
								}
							case "list_jars":
								return map[string]any{
									"status":  "ok",
									"runtime": "java",
									"data": map[string]any{
										"ok":      "1",
										"host_id": "host_test_1",
										"jars":    jarsSnapshot,
										"count":   strconv.Itoa(len(jarsSnapshot)),
									},
								}
							case "export_classpath_jar":
								chunkOut := rawJar
								if corrupt && len(chunkOut) > 0 {
									chunkOut = append([]byte(nil), chunkOut...)
									chunkOut[0] ^= 0xff
								}
								return map[string]any{
									"status":  "ok",
									"runtime": "java",
									"data": map[string]any{
										"ok":      "1",
										"host_id": "host_test_1",
										"sha256":  expSHA,
										"chunk":   chunkOut,
										"eof":     "1",
									},
								}
							}
						}
						return map[string]any{
							"status":  "ok",
							"runtime": "java",
							"data":    map[string]any{"ok": "1", "host_id": "host_test_1"},
						}
					}
				}
			}
			return map[string]any{"status": "error", "error_code": "unexpected_op"}
		},
	})
	defer nnepSrv.HTTPServer.Close()

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:             "NNEP-Java-Remediation",
		Runtime:          "java",
		Endpoint:         nnepSrv.HTTPServer.URL,
		PSKHex:           hex.EncodeToString(psk),
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatalf("CreateSite(java): %v", err)
	}

	// 2a. Probe fields (L1): active_jna_handles, active_tool_leases, helper_staged, hung_exec_threads
	probeEnv, err := svc.ProbeJavaCodeExec(ctx, app.AdminActor(), site.ID, "")
	if err != nil || probeEnv == nil || probeEnv.Status != "ok" {
		t.Fatalf("ProbeJavaCodeExec failed: env=%+v err=%v", probeEnv, err)
	}
	pd, ok := probeEnv.Data.(app.JavaExecProbeData)
	if !ok || pd.ActiveJNAHandles != 3 || pd.ActiveToolLeases != 1 || !pd.HelperStaged || pd.HungExecThreads != 4 {
		t.Fatalf("ProbeJavaCodeExec missing L1 fields: %+v", probeEnv.Data)
	}

	// 2b. Bytecode timeout propagation (H1): RunJavaBytecode & ExecSitePlugin pass timeout_ms and wire TimeoutMS = timeout_ms + 4000
	minClass := []byte{0xca, 0xfe, 0xba, 0xbe, 0x00, 0x00, 0x00, 0x34}
	if _, err := svc.RunJavaBytecode(ctx, app.AdminActor(), site.ID, app.JavaBytecodeRunInput{
		ClassBytesB64: base64.StdEncoding.EncodeToString(minClass),
		ClassName:     "Demo",
		Method:        "run",
		TimeoutMS:     1500,
	}); err != nil {
		t.Fatalf("RunJavaBytecode: %v", err)
	}
	mu.Lock()
	gotArgTO, gotWireTO := lastBytecodeTOArg, lastBytecodeWireTO
	mu.Unlock()
	if gotArgTO != "1500" || gotWireTO != 5500 {
		t.Fatalf("RunJavaBytecode timeout propagation: arg=%q wire=%d, want arg=1500 wire=5500", gotArgTO, gotWireTO)
	}

	if _, err := svc.ExecSitePlugin(ctx, app.AdminActor(), site.ID, app.ExecSitePluginInput{
		BuiltinID: assets.PluginIDBytecodeLoader,
		PluginID:  assets.PluginIDBytecodeLoader,
		Args: map[string]string{
			"class_bytes_b64": base64.StdEncoding.EncodeToString(minClass),
			"class_name":      "Demo",
			"method":          "run",
		},
		TimeoutMS: 2200,
	}); err != nil {
		t.Fatalf("ExecSitePlugin(java.bytecode): %v", err)
	}
	mu.Lock()
	gotArgTO, gotWireTO = lastBytecodeTOArg, lastBytecodeWireTO
	mu.Unlock()
	if gotArgTO != "2200" || gotWireTO != 6200 {
		t.Fatalf("ExecSitePlugin(java.bytecode) timeout propagation: arg=%q wire=%d, want arg=2200 wire=6200", gotArgTO, gotWireTO)
	}

	// 2c. ProbeJavaCodeExec & probeTargetPlatformForCodeExec post-return remoteStaging verification (H2) + Windows UNC case-insensitivity + full-layer allowed_roots forwarding (C12)
	mcpActor := app.Actor{Type: "mcp", ClientID: "mcp-h2-c12"}
	if _, err := svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopeCodeExecRead, app.ScopeCodeExecManage, app.ScopeNativeExecute},
		AllowedRoots: []string{"/sandbox/allowed"},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission(POSIX): %v", err)
	}
	// Even when caller passes explicit stagingPath="/sandbox/allowed/link" inside allowed_roots, if remote host resolves symlink to "/outside/escaped", control plane MUST deny!
	mu.Lock()
	remoteStagingDir = "/outside/escaped"
	mu.Unlock()
	if _, err := svc.ProbeJavaCodeExec(ctx, mcpActor, site.ID, "/sandbox/allowed/link"); err == nil {
		t.Fatal("expected ProbeJavaCodeExec to reject remote staging_dir outside allowed_roots")
	} else if code, ok := javaexec.IsErrorCode(err); !ok || code != "path_not_allowed" {
		t.Fatalf("ProbeJavaCodeExec err=%v, want path_not_allowed", err)
	}
	if _, err := svc.ManageJavaJNATool(ctx, mcpActor, site.ID, app.JavaJNARuntimeInput{
		Action:      "install",
		StagingPath: "/sandbox/allowed/link",
	}); err == nil {
		t.Fatal("expected ManageJavaJNATool(install) to reject remote staging_dir outside allowed_roots")
	} else if code, ok := javaexec.IsErrorCode(err); !ok || code != "path_not_allowed" {
		t.Fatalf("ManageJavaJNATool(install) err=%v, want path_not_allowed", err)
	}

	// Windows UNC allowed_roots case-insensitive allow & out-of-share reject
	if _, err := svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopeCodeExecRead, app.ScopeCodeExecManage, app.ScopeNativeExecute},
		AllowedRoots: []string{`\\FileSrv\BlueShare\Allowed`},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission(UNC): %v", err)
	}
	mu.Lock()
	remoteStagingDir = `\\filesrv\blueshare\allowed\sub`
	mu.Unlock()
	if uncProbe, uerr := svc.ProbeJavaCodeExec(ctx, mcpActor, site.ID, ""); uerr != nil || uncProbe.Status != "ok" {
		t.Fatalf("UNC case-insensitive ProbeJavaCodeExec failed: env=%+v err=%v", uncProbe, uerr)
	}
	mu.Lock()
	remoteStagingDir = `\\filesrv\othershare\sub`
	mu.Unlock()
	if _, uerr := svc.ProbeJavaCodeExec(ctx, mcpActor, site.ID, ""); uerr == nil {
		t.Fatal("expected UNC out-of-share staging_dir rejection")
	}

	// Verify allowed_roots forwarding across all layers
	if _, err := svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopeCodeExecRead, app.ScopeCodeExecManage, app.ScopeNativeExecute},
		AllowedRoots: []string{"/sandbox/allowed"},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission(reset POSIX): %v", err)
	}
	mu.Lock()
	remoteStagingDir = "/sandbox/allowed/stage"
	mu.Unlock()
	_, _ = svc.LoadJavaJAR(ctx, mcpActor, site.ID, app.JavaJARLoadInput{Action: "load_disk", Path: "/sandbox/allowed/a.jar"})
	_, _ = svc.InspectJavaJAR(ctx, mcpActor, site.ID, app.JavaJARInspectInput{Action: "list_jars"})
	_, _ = svc.InvokeJavaJAR(ctx, mcpActor, site.ID, app.JavaJARInvokeInput{JarID: "jar_x", ClassName: "A", Method: "m"})
	_, _ = svc.ManageJavaJNATool(ctx, mcpActor, site.ID, app.JavaJNARuntimeInput{Action: "bridge_invoke", ToolAction: "status", CallArgs: map[string]any{"library": "c"}})
	_, _ = svc.InvokeJavaJNANative(ctx, mcpActor, site.ID, app.JavaJNANativeInput{Action: "list_handles"})
	_, _ = svc.ProbeNativeLoader(ctx, mcpActor, site.ID, app.JavaNativeProbeInput{})
	_, _ = svc.ExecuteNativeShellcode(ctx, mcpActor, site.ID, app.JavaNativeShellcodeInput{PayloadHex: "90", DeclaredOS: "linux", DeclaredArch: "x86_64", DeclaredBits: "64"})
	mu.Lock()
	remoteOSName = "Windows Server 2022"
	mu.Unlock()
	_, _ = svc.ExecuteNativePE(ctx, mcpActor, site.ID, app.JavaNativePEInput{PayloadPath: "/sandbox/allowed/test.exe"})
	// Verify JavaNativePEInput accepts optional ArgText, forwards it to exec_pe, and annotates Helper v1 compatibility note.
	pe64Sample := buildMinimalTestPE(true, false)
	peArgEnv, peArgErr := svc.ExecuteNativePE(ctx, app.AdminActor(), site.ID, app.JavaNativePEInput{
		PayloadHex: hex.EncodeToString(pe64Sample),
		ArgText:    "--flag value",
	})
	if peArgErr != nil || peArgEnv == nil || peArgEnv.Status != "ok" {
		t.Fatalf("ExecuteNativePE(with ArgText) failed: env=%+v err=%v", peArgEnv, peArgErr)
	}
	peArgData := javaExecDataMap(t, peArgEnv)
	if javaExecMapString(peArgData, "arg_text_supported") != "0" || javaExecMapString(peArgData, "arg_text_note") == "" {
		t.Fatalf("ExecuteNativePE(with ArgText) expected arg_text compatibility metadata, got %+v", peArgData)
	}
	mu.Lock()
	gotPEArgText := lastPEArgText
	remoteOSName = "Linux"
	mu.Unlock()
	if gotPEArgText != "--flag value" {
		t.Fatalf("exec_pe did not receive arg_text=--flag value, got %q", gotPEArgText)
	}
	mu.Lock()
	for _, key := range []string{
		"host.probe",
		javaexec.JARHostLayerID + ":load_disk",
		javaexec.JARHostLayerID + ":list_jars",
		javaexec.JARHostLayerID + ":invoke",
		"tools_bridge",
		"tools_bridge.call_args",
		javaexec.JNAAdapterLayerID + ":list_handles",
		javaexec.NativeHelperID + ":native_probe",
		javaexec.NativeHelperID + ":exec_shellcode",
		javaexec.NativeHelperID + ":inspect_pe_file",
	} {
		if seenAllowedRoots[key] != "/sandbox/allowed" {
			t.Errorf("layer %s did not receive allowed_roots=/sandbox/allowed (got %q)", key, seenAllowedRoots[key])
		}
	}
	mu.Unlock()

	// 2d. pendingJarUploads 4-session quota, 256 KiB chunk cap, empty chunk invalid_input, and activity audit spam prevention (H3, C5, L3)
	testJarBytes := writeJavaExecTestJAR(t, "Manifest-Version: 1.0\r\n\r\n", []javaExecJarEntry{
		{Name: "res/hello.txt", Data: []byte("hello-jar")},
	})
	mu.Lock()
	exportJarBytes = testJarBytes
	exportJarSHA = javaexec.SHA256Hex(testJarBytes)
	mu.Unlock()

	var uploadIDs []string
	for i := range 4 {
		bEnv, berr := svc.LoadJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARLoadInput{
			Action:     "assemble_begin",
			TotalBytes: len(testJarBytes),
			SHA256:     javaexec.SHA256Hex(testJarBytes),
		})
		if berr != nil || bEnv.Status != "ok" {
			t.Fatalf("assemble_begin #%d failed: env=%+v err=%v", i+1, bEnv, berr)
		}
		uploadIDs = append(uploadIDs, javaExecMapString(javaExecDataMap(t, bEnv), "upload_id"))
	}
	if _, qerr := svc.LoadJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARLoadInput{
		Action:     "assemble_begin",
		TotalBytes: len(testJarBytes),
	}); qerr == nil {
		t.Fatal("expected 5th concurrent assemble_begin to fail with too_many_uploads")
	} else if code, ok := javaexec.IsErrorCode(qerr); !ok || code != "too_many_uploads" {
		t.Fatalf("5th assemble_begin err=%v, want too_many_uploads", qerr)
	}

	// Empty chunk -> invalid_input; >256 KiB chunk -> payload_too_large; neither must destroy uploadIDs[0]!
	if _, eerr := svc.LoadJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARLoadInput{
		Action:   "assemble_append",
		UploadID: uploadIDs[0],
		ChunkB64: "   ",
	}); eerr == nil {
		t.Fatal("expected empty assemble_append chunk to fail")
	} else if code, ok := javaexec.IsErrorCode(eerr); !ok || code != "invalid_input" {
		t.Fatalf("empty assemble_append err=%v, want invalid_input", eerr)
	}
	oversizedChunk := bytes.Repeat([]byte{0x41}, javaexec.JARChunkBytes+1)
	if _, oerr := svc.LoadJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARLoadInput{
		Action:   "assemble_append",
		UploadID: uploadIDs[0],
		ChunkB64: base64.StdEncoding.EncodeToString(oversizedChunk),
	}); oerr == nil {
		t.Fatal("expected >256 KiB assemble_append chunk to fail")
	} else if code, ok := javaexec.IsErrorCode(oerr); !ok || code != "payload_too_large" {
		t.Fatalf(">256 KiB assemble_append err=%v, want payload_too_large", oerr)
	}

	// Successful assemble_append must NOT write SQLite activity logs, and session uploadIDs[0] must still commit cleanly!
	actBefore, _ := svc.CountActivityFiltered(ctx, store.ActivityFilter{Action: "java.code_exec.jar_load", SiteID: site.ID})
	appEnv, aerr := svc.LoadJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARLoadInput{
		Action:   "assemble_append",
		UploadID: uploadIDs[0],
		ChunkB64: base64.StdEncoding.EncodeToString(testJarBytes),
	})
	if aerr != nil || appEnv.Status != "ok" {
		t.Fatalf("valid assemble_append after oversized rejection failed: env=%+v err=%v", appEnv, aerr)
	}
	actAfter, _ := svc.CountActivityFiltered(ctx, store.ActivityFilter{Action: "java.code_exec.jar_load", SiteID: site.ID})
	if actAfter != actBefore {
		t.Fatalf("successful intermediate assemble_append spammed activity table: before=%d after=%d", actBefore, actAfter)
	}
	comEnv, cerr := svc.LoadJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARLoadInput{
		Action:   "assemble_commit",
		UploadID: uploadIDs[0],
	})
	if cerr != nil || comEnv.Status != "ok" {
		t.Fatalf("assemble_commit failed: env=%+v err=%v", comEnv, cerr)
	}
	for _, uid := range uploadIDs[1:] {
		_, _ = svc.LoadJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARLoadInput{Action: "assemble_abort", UploadID: uid})
	}

	// 2e. Fine-grained UnloadSitePlugin (C11)
	mu.Lock()
	hostActiveJARs = "1"
	hostRemainingLayers = "1"
	hostUnloadedCount = 0
	mu.Unlock()
	if _, err := svc.UnloadSitePlugin(ctx, app.AdminActor(), site.ID, assets.PluginIDBytecodeLoader); err != nil {
		t.Fatalf("UnloadSitePlugin(java.bytecode with active jars): %v", err)
	}
	mu.Lock()
	if lastLayerUnloadID != assets.PluginIDBytecodeLoader || hostUnloadedCount != 0 {
		t.Fatalf("java.bytecode unload with active jars: layer=%q hostUnloaded=%d, want layer=java.bytecode hostUnloaded=0", lastLayerUnloadID, hostUnloadedCount)
	}
	mu.Unlock()

	for _, tc := range []struct {
		publicID string
		wantLID  string
		wantForc string
	}{
		{javaexec.SnippetPluginID, javaexec.RunnerLayerID, ""},
		{javaexec.JARPluginID, javaexec.JARHostLayerID, "1"},
		{javaexec.JNAPluginID, javaexec.JNAAdapterLayerID, "1"},
		{javaexec.NativeLoaderPluginID, javaexec.NativeHelperID, "1"},
	} {
		if _, err := svc.UnloadSitePlugin(ctx, app.AdminActor(), site.ID, tc.publicID); err != nil {
			t.Fatalf("UnloadSitePlugin(%s): %v", tc.publicID, err)
		}
		mu.Lock()
		gotLID, gotF := lastLayerUnloadID, lastLayerUnloadForc
		mu.Unlock()
		if gotLID != tc.wantLID || gotF != tc.wantForc {
			t.Fatalf("UnloadSitePlugin(%s): layer_id=%q force=%q, want layer_id=%q force=%q", tc.publicID, gotLID, gotF, tc.wantLID, tc.wantForc)
		}
	}

	// Now when host reports 0 remaining layers/jars/uploads/tools and local caches are empty, java.bytecode unload reclaims empty host!
	mu.Lock()
	hostActiveJARs = "0"
	hostRemainingLayers = "0"
	hostUnloadedCount = 0
	mu.Unlock()
	if _, err := svc.UnloadSitePlugin(ctx, app.AdminActor(), site.ID, assets.PluginIDBytecodeLoader); err != nil {
		t.Fatalf("UnloadSitePlugin(java.bytecode idle host): %v", err)
	}
	mu.Lock()
	gotHostUnloads := hostUnloadedCount
	mu.Unlock()
	if gotHostUnloads != 1 {
		t.Fatalf("expected empty host unloaded once when idle, got %d", gotHostUnloads)
	}

	// 2f. Real ECJ checks: export_classpath_jar SHA mismatch (N13) & ClasspathJarB64 decoupled from runtime parent JAR SHA via list_jars (C10, N6)
	javagenDir := strings.TrimSpace(os.Getenv("NOONE_JAVAGEN_DIR"))
	if javagenDir == "" {
		candidate := filepath.Join(repoRootForJavaExecTest(t), "build", "javagen")
		if _, statErr := os.Stat(filepath.Join(candidate, "javagen-cli.jar")); statErr == nil {
			javagenDir = candidate
		}
	}
	if javagenDir != "" {
		t.Setenv("NOONE_JAVAGEN_DIR", javagenDir)
		t.Setenv("JAVA_HOME", resolveTestJDKHome(t))
		mu.Lock()
		corruptExportJAR = true
		mu.Unlock()
		corruptEnv, cerr := svc.RunJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetRunInput{
			Template: "body",
			Body:     `return "ok";`,
			Parent:   &javaexec.ParentSpec{Kind: "jar", JarID: "jar_corrupt_export"},
		})
		if cerr != nil || corruptEnv == nil || corruptEnv.Status != "error" || corruptEnv.ErrorCode != "jar_digest_mismatch" {
			t.Fatalf("expected jar_digest_mismatch on corrupted export_classpath_jar, got env=%+v err=%v", corruptEnv, cerr)
		}

		// C10: ClasspathJarB64 has stubSHA, while runtime parent jar_runtime_1 on host list_jars has runtimeSHA!
		stubJar := writeJavaExecTestJAR(t, "Manifest-Version: 1.0\r\n\r\n", []javaExecJarEntry{
			{Name: "stub.txt", Data: []byte("compile-stub-only")},
		})
		stubSHA := javaexec.SHA256Hex(stubJar)
		runtimeSHA := strings.Repeat("ab", 32)
		mu.Lock()
		corruptExportJAR = false
		lastSnippetParentSH = ""
		listJarsItems = []any{
			map[string]any{
				"jar_id": "jar_runtime_1",
				"mode":   "disk",
				"path":   "/sandbox/allowed/runtime-impl.jar",
				"sha256": runtimeSHA,
			},
			map[string]any{
				"jar_id": "jar_outside_disk",
				"mode":   "disk",
				"path":   "/outside/forbidden.jar",
				"sha256": strings.Repeat("cd", 32),
			},
		}
		mu.Unlock()

		c10Env, c10Err := svc.RunJavaSnippet(ctx, mcpActor, site.ID, app.JavaSnippetRunInput{
			Template:        "body",
			Body:            `return "c10-ok";`,
			ClasspathJarB64: base64.StdEncoding.EncodeToString(stubJar),
			Parent:          &javaexec.ParentSpec{Kind: "jar", JarID: "jar_runtime_1"},
		})
		if c10Err != nil || c10Env == nil || c10Env.Status != "ok" {
			t.Fatalf("RunJavaSnippet(ClasspathJarB64 + parent jar) failed: env=%+v err=%v", c10Env, c10Err)
		}
		mu.Lock()
		gotParentSHA := lastSnippetParentSH
		mu.Unlock()
		if gotParentSHA != runtimeSHA || gotParentSHA == stubSHA {
			t.Fatalf("expected expected_parent_jar_sha256=%q (from runtime parent), got %q (stub=%q)", runtimeSHA, gotParentSHA, stubSHA)
		}

		// N6: MCP actor with allowed_roots referencing an admin-mounted disk JAR outside allowed_roots must be denied with path_not_allowed!
		if _, oerr := svc.RunJavaSnippet(ctx, mcpActor, site.ID, app.JavaSnippetRunInput{
			Template:        "body",
			Body:            `return "escape";`,
			ClasspathJarB64: base64.StdEncoding.EncodeToString(stubJar),
			Parent:          &javaexec.ParentSpec{Kind: "jar", JarID: "jar_outside_disk"},
		}); oerr == nil {
			t.Fatal("expected path_not_allowed when MCP RunJavaSnippet binds outside-root disk parent JAR")
		} else if code, ok := javaexec.IsErrorCode(oerr); !ok || code != "path_not_allowed" {
			t.Fatalf("outside-root parent JAR err=%v, want path_not_allowed", oerr)
		}

		// Missing parent handle in list_jars -> handle_not_found envelope
		missEnv, missErr := svc.RunJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetRunInput{
			Template:        "body",
			Body:            `return "missing";`,
			ClasspathJarB64: base64.StdEncoding.EncodeToString(stubJar),
			Parent:          &javaexec.ParentSpec{Kind: "jar", JarID: "jar_nonexistent"},
		})
		if missErr != nil || missEnv == nil || missEnv.Status != "error" || missEnv.ErrorCode != "handle_not_found" {
			t.Fatalf("expected handle_not_found for missing parent JAR, got env=%+v err=%v", missEnv, missErr)
		}
	}
}

func TestJavaSnippetStdoutStderrAndJNACallOnceRealJVM(t *testing.T) {
	javagenDir := resolveTestJavagenDir(t)
	t.Setenv("NOONE_JAVAGEN_DIR", javagenDir)
	if !javagen.DefaultRunner().Status().Available {
		t.Fatalf("javagen runner unavailable at %s: %s", javagenDir, javagen.DefaultRunner().Status().Reason)
	}

	jdkHome := resolveTestJDKHome(t)
	if os.Getenv("JAVA_HOME") == "" && os.Getenv("NOONE_TEST_JAVA_HOME") == "" {
		t.Setenv("JAVA_HOME", jdkHome)
	}

	psk := bytes.Repeat([]byte{0x61}, 32)
	endpoint := startRealJavaNNEPServer(t, jdkHome, psk)

	svc, err := app.Open(app.Options{WorkspaceDir: t.TempDir()})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	ctx := t.Context()
	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:             "RealJavaExec-Stage3",
		Runtime:          "java",
		Endpoint:         endpoint,
		PSKHex:           hex.EncodeToString(psk),
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	probeEnv, err := svc.ProbeJavaCodeExec(ctx, app.AdminActor(), site.ID, "")
	if err != nil || probeEnv == nil || probeEnv.Status != "ok" {
		t.Fatalf("ProbeJavaCodeExec failed: env=%+v err=%v", probeEnv, err)
	}
	probeData, ok := probeEnv.Data.(app.JavaExecProbeData)
	if !ok {
		t.Fatalf("unexpected probe data type %T", probeEnv.Data)
	}

	// 1. Body mode thread-level stdout/stderr capture (zero System.setOut/setErr pollution)
	bodyEnv, err := svc.RunJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetRunInput{
		Template: "body",
		Body: `System.out.println("hello-out");
System.err.println("hello-err");
println("via-helper");
String literal = "System.out.println(untouched)";
if (!literal.contains("System.out") || params.size() != 1 || !"v1".equals(params.get("biz"))) {
    throw new IllegalStateException("params polluted or literal mangled: " + params + " / " + literal);
}
return "ok";`,
		Params: map[string]string{"biz": "v1"},
	})
	if err != nil || bodyEnv == nil || bodyEnv.Status != "ok" {
		t.Fatalf("RunJavaSnippet(body stdout/stderr) failed: env=%+v err=%v", bodyEnv, err)
	}
	bodyData, ok := bodyEnv.Data.(app.JavaSnippetRunData)
	if !ok {
		t.Fatalf("unexpected body data type %T", bodyEnv.Data)
	}
	if bodyData.Result != "ok" {
		t.Fatalf("body result=%q, want ok", bodyData.Result)
	}
	if !strings.Contains(bodyData.Stdout, "hello-out") || !strings.Contains(bodyData.Stdout, "via-helper") {
		t.Fatalf("body stdout=%q, want hello-out and via-helper", bodyData.Stdout)
	}
	if !strings.Contains(bodyData.Stderr, "hello-err") {
		t.Fatalf("body stderr=%q, want hello-err", bodyData.Stderr)
	}

	// 1b. Body mode error line mapping remains exact after System.out rewrite
	lineErrEnv, err := svc.CompileJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetCompileInput{
		Mode:   "auto",
		Source: "import java.util.List;\nSystem.out.println(\"ok\");\nSystem.err.println(\"err\");\nint bad = \"nope\";\nreturn \"x\";",
	})
	if err != nil || lineErrEnv == nil || lineErrEnv.Status != "error" || lineErrEnv.ErrorCode != "compile_error" {
		t.Fatalf("expected compile_error, got env=%+v err=%v", lineErrEnv, err)
	}
	if cd, ok := lineErrEnv.Data.(*app.JavaSnippetCompileData); !ok || len(cd.Diagnostics) == 0 || cd.Diagnostics[0].UserLine != 4 {
		t.Fatalf("expected diagnostic mapped to user_line=4, got %+v", lineErrEnv.Data)
	}

	// 1c. Class mode (execute(Map) & static main(String[])) captures stdout/stderr without polluting ctx map
	classExecEnv, err := svc.RunJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetRunInput{
		Mode: "auto",
		Source: `package s3cap;
import java.util.Map;

public class ClassStreamCapture {
    public String execute(Map<String, String> ctx) {
        System.out.println("cls-out:" + ctx.get("biz"));
        System.err.println("cls-err:" + ctx.size());
        if (ctx.size() != 1 || ctx.containsKey("__noone_stdout") || ctx.containsKey("__noone_stderr")) {
            throw new IllegalStateException("ctx map polluted: " + ctx.keySet());
        }
        return "cls-ok";
    }
}`,
		Params: map[string]string{"biz": "clean"},
	})
	if err != nil || classExecEnv == nil || classExecEnv.Status != "ok" {
		t.Fatalf("RunJavaSnippet(class execute stdout/stderr) failed: env=%+v err=%v", classExecEnv, err)
	}
	classData, ok := classExecEnv.Data.(app.JavaSnippetRunData)
	if !ok || classData.Result != "cls-ok" || !strings.Contains(classData.Stdout, "cls-out:clean") || !strings.Contains(classData.Stderr, "cls-err:1") {
		t.Fatalf("unexpected class capture data: %+v", classExecEnv.Data)
	}

	mainEnv, err := svc.RunJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetRunInput{
		Mode: "auto",
		Source: `public class MainStreamCapture {
    public static void main(String[] args) {
        System.out.println("main-out:" + (args.length > 0 ? args[0] : ""));
        System.err.println("main-err");
    }
}`,
		Args: []string{"arg0"},
	})
	if err != nil || mainEnv == nil || mainEnv.Status != "ok" {
		t.Fatalf("RunJavaSnippet(main stdout/stderr) failed: env=%+v err=%v", mainEnv, err)
	}
	if md, ok := mainEnv.Data.(app.JavaSnippetRunData); !ok || !strings.Contains(md.Stdout, "main-out:arg0") || !strings.Contains(md.Stderr, "main-err") {
		t.Fatalf("unexpected main capture data: %+v", mainEnv.Data)
	}

	// 1d. Concurrent snippet executions must not cross-contaminate stdout/stderr
	var wg sync.WaitGroup
	concErrs := make(chan error, 2)
	for i := range 2 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			tagOut := fmt.Sprintf("conc-out-%d", idx)
			tagErr := fmt.Sprintf("conc-err-%d", idx)
			otherOut := fmt.Sprintf("conc-out-%d", 1-idx)
			env, rerr := svc.RunJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetRunInput{
				Template: "body",
				Body: fmt.Sprintf(`System.out.println("%s");
Thread.sleep(60);
System.err.println("%s");
return "%d";`, tagOut, tagErr, idx),
			})
			if rerr != nil || env == nil || env.Status != "ok" {
				concErrs <- fmt.Errorf("worker %d failed: env=%+v err=%w", idx, env, rerr)
				return
			}
			rd, ok := env.Data.(app.JavaSnippetRunData)
			if !ok || !strings.Contains(rd.Stdout, tagOut) || strings.Contains(rd.Stdout, otherOut) || !strings.Contains(rd.Stderr, tagErr) {
				concErrs <- fmt.Errorf("worker %d stream isolation violated: %+v", idx, rd)
			}
		}(i)
	}
	wg.Wait()
	close(concErrs)
	for ce := range concErrs {
		t.Fatal(ce)
	}

	// 1e. Stdout truncation guard (> 256 KiB sets stdout_truncated and envelope truncated=true)
	truncOutEnv, err := svc.RunJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetRunInput{
		Template: "body",
		Body: `StringBuilder sb = new StringBuilder();
for (int i = 0; i < 300000; i++) sb.append('x');
System.out.print(sb.toString());
return "done";`,
	})
	if err != nil || truncOutEnv == nil || truncOutEnv.Status != "ok" || !truncOutEnv.Truncated {
		t.Fatalf("expected truncated stdout envelope, got env=%+v err=%v", truncOutEnv, err)
	}
	if td, ok := truncOutEnv.Data.(app.JavaSnippetRunData); !ok || td.Result != "done" || !td.StdoutTruncated || len(td.Stdout) > 256*1024 {
		t.Fatalf("unexpected truncated stdout data: ok=%v result=%q trunc=%v len=%d", ok, td.Result, td.StdoutTruncated, len(td.Stdout))
	}

	// 1f. Two-class snippet: helper class writes directly to System.out/System.err on the live site
	helperLibEnv, err := svc.RunJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetRunInput{
		Mode: "auto",
		Source: `import java.util.Map;
class HelperOutputLib {
    static void emit() {
        System.out.println("helper-lib-out");
        System.err.println("helper-lib-err");
    }
}
public class SnippetHelperEntry {
    public String execute(Map<String, String> ctx) {
        HelperOutputLib.emit();
        return "lib-ok";
    }
}`,
	})
	if err != nil || helperLibEnv == nil || helperLibEnv.Status != "ok" {
		t.Fatalf("RunJavaSnippet(2-class helper streams) failed: env=%+v err=%v", helperLibEnv, err)
	}
	helperLibData, helperLibOK := helperLibEnv.Data.(app.JavaSnippetRunData)
	if !helperLibOK {
		t.Fatalf("unexpected 2-class helper data type %T", helperLibEnv.Data)
	}
	if helperLibData.Result != "lib-ok" || !strings.Contains(helperLibData.Stdout, "helper-lib-out") || !strings.Contains(helperLibData.Stderr, "helper-lib-err") {
		t.Fatalf("2-class helper streams mismatch: result=%q stdout=%q stderr=%q", helperLibData.Result, helperLibData.Stdout, helperLibData.Stderr)
	}

	// 1g. Timeout snippet preserves already-flushed stdout/stderr
	timeoutStreamEnv, err := svc.RunJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetRunInput{
		Template:  "body",
		TimeoutMS: 600,
		Body: `System.out.print("before-timeout-out");
System.out.flush();
System.err.print("before-timeout-err");
System.err.flush();
Thread.sleep(5000);
return "never";`,
	})
	if err != nil || timeoutStreamEnv == nil {
		t.Fatalf("RunJavaSnippet(timeout streams) failed: env=%+v err=%v", timeoutStreamEnv, err)
	}
	if timeoutStreamEnv.Status != "error" || timeoutStreamEnv.ErrorCode != "execution_timeout" {
		t.Fatalf("timeout snippets expected execution_timeout: status=%q code=%q", timeoutStreamEnv.Status, timeoutStreamEnv.ErrorCode)
	}
	timeoutRunData, timeoutOK := timeoutStreamEnv.Data.(app.JavaSnippetRunData)
	if !timeoutOK {
		t.Fatalf("unexpected timeout snippet data type %T", timeoutStreamEnv.Data)
	}
	if !timeoutRunData.TimedOut || !strings.Contains(timeoutRunData.Stdout, "before-timeout-out") || !strings.Contains(timeoutRunData.Stderr, "before-timeout-err") {
		t.Fatalf("timeout snippet missing timed_out or flushed streams: %+v", timeoutRunData)
	}

	// 1h. Object handle from java.inspector object search resolves for parent kind object
	firstObjectHandle := func(env *app.JavaInspectorEnvelope) string {
		if env == nil || env.Status != "ok" || env.Data == nil {
			return ""
		}
		objMap := toJSONMap(t, env.Data)
		hits, _ := objMap["results"].([]any)
		for _, rawHit := range hits {
			hit, hitOK := rawHit.(map[string]any)
			if !hitOK {
				continue
			}
			if scalar, _ := hit["is_scalar"].(bool); scalar {
				continue
			}
			handle, _ := hit["object_handle"].(string)
			if strings.HasPrefix(handle, "obj_") {
				return handle
			}
		}
		return ""
	}

	objectHandle := ""
	propSearchEnv, propSearchErr := svc.SearchJavaObjects(ctx, app.AdminActor(), site.ID, javainspector.ObjectsSearchRequest{
		RootKind:   "system_properties",
		MaxDepth:   4,
		MaxNodes:   500,
		MaxResults: 20,
	})
	if propSearchErr == nil {
		objectHandle = firstObjectHandle(propSearchEnv)
	}
	if objectHandle == "" {
		clTreeEnv, clTreeErr := svc.InspectJavaClassloaders(ctx, app.AdminActor(), site.ID, javainspector.ClassloadersTreeRequest{})
		if clTreeErr != nil || clTreeEnv == nil || clTreeEnv.Status != "ok" {
			t.Fatalf("InspectJavaClassloaders fallback for object search failed: env=%+v err=%v", clTreeEnv, clTreeErr)
		}
		clTreeMap := toJSONMap(t, clTreeEnv.Data)
		clRoots, _ := clTreeMap["roots"].([]any)
		loaderNode := findLoaderNodeInTree(clRoots, func(node map[string]any) bool {
			lid, _ := node["loader_id"].(string)
			if lid == "" || lid == "bootstrap@0:0" {
				return false
			}
			srcs, _ := node["sources"].([]any)
			for _, rawSrc := range srcs {
				if src, ok := rawSrc.(string); ok && src == "system" {
					return true
				}
			}
			return false
		})
		if loaderNode == nil {
			loaderNode = findLoaderNodeInTree(clRoots, func(node map[string]any) bool {
				lid, _ := node["loader_id"].(string)
				return lid != "" && lid != "bootstrap@0:0"
			})
		}
		if loaderNode == nil {
			t.Fatalf("no non-bootstrap classloader available for object search fallback: %+v", clTreeMap)
		}
		loaderID, _ := loaderNode["loader_id"].(string)
		clSearchEnv, clSearchErr := svc.SearchJavaObjects(ctx, app.AdminActor(), site.ID, javainspector.ObjectsSearchRequest{
			RootKind:   "classloader",
			LoaderID:   loaderID,
			MaxDepth:   4,
			MaxNodes:   500,
			MaxResults: 20,
		})
		if clSearchErr != nil || clSearchEnv == nil || clSearchEnv.Status != "ok" {
			t.Fatalf("SearchJavaObjects(classloader fallback) failed: env=%+v err=%v", clSearchEnv, clSearchErr)
		}
		objectHandle = firstObjectHandle(clSearchEnv)
	}
	if objectHandle == "" {
		t.Fatalf("no non-scalar object_handle found for object snippet binding")
	}
	objSnippetEnv, err := svc.RunJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetRunInput{
		Template:     "body",
		ObjectHandle: objectHandle,
		Parent:       &javaexec.ParentSpec{Kind: "object"},
		Body:         `return target != null ? target.getClass().getName() + ":" + objectHandle : "null";`,
	})
	if err != nil || objSnippetEnv == nil || objSnippetEnv.Status != "ok" {
		t.Fatalf("RunJavaSnippet(object_handle=%s) failed: env=%+v err=%v", objectHandle, objSnippetEnv, err)
	}
	objRunData, objRunOK := objSnippetEnv.Data.(app.JavaSnippetRunData)
	if !objRunOK {
		t.Fatalf("unexpected object snippet data type %T", objSnippetEnv.Data)
	}
	if objRunData.ObjectHandleStatus != "resolved" || !strings.HasSuffix(objRunData.Result, ":"+objectHandle) {
		t.Fatalf("object snippet result mismatch: handle_status=%q result=%q handle=%q", objRunData.ObjectHandleStatus, objRunData.Result, objectHandle)
	}

	// 2. One-Shot JNA call_once (validation + auto_install=false + auto_install=true + out_buffer + out_string + zero leaked handles)
	if _, verr := svc.InvokeJavaJNANative(ctx, app.AdminActor(), site.ID, app.JavaJNANativeInput{
		Action:  "call_once",
		Library: "",
		Symbol:  "getpid",
	}); verr == nil {
		t.Fatal("expected invalid_argument for call_once missing library")
	}
	if _, verr := svc.InvokeJavaJNANative(ctx, app.AdminActor(), site.ID, app.JavaJNANativeInput{
		Action:     "call_once",
		Library:    "libc",
		Symbol:     "getcwd",
		ReturnType: "pointer",
		NativeArgs: []app.JavaJNAArgSpec{{Type: "out_buffer", Size: 0}},
	}); verr == nil {
		t.Fatal("expected invalid_argument for out_buffer size=0")
	}
	if _, verr := svc.InvokeJavaJNANative(ctx, app.AdminActor(), site.ID, app.JavaJNANativeInput{
		Action:     "call_once",
		Library:    "libc",
		Symbol:     "getcwd",
		ReturnType: "pointer",
		NativeArgs: []app.JavaJNAArgSpec{{Type: "out_buffer", Size: 1048577}},
	}); verr == nil {
		t.Fatal("expected invalid_argument for out_buffer size > 1 MiB")
	}

	if runtime.GOOS == "windows" {
		t.Skip("POSIX libc call_once assertions run on macOS/Linux")
	}

	jnaStageDir := filepath.Join(evalRealTempDir(t), "jna-call-once-stage")
	if err := os.MkdirAll(jnaStageDir, 0o700); err != nil {
		t.Fatalf("mkdir jna stage dir: %v", err)
	}

	// Explicit auto_install=false before JNA is installed must return jna_not_installed.
	falseVal := false
	noInstallEnv, err := svc.InvokeJavaJNANative(ctx, app.AdminActor(), site.ID, app.JavaJNANativeInput{
		Action:      "call_once",
		Library:     "libc",
		Symbol:      "getpid",
		ReturnType:  "int32",
		AutoInstall: &falseVal,
	})
	if err != nil || noInstallEnv == nil || noInstallEnv.Status != "error" || noInstallEnv.ErrorCode != "jna_not_installed" {
		t.Fatalf("call_once(auto_install=false) expected jna_not_installed, got env=%+v err=%v", noInstallEnv, err)
	}

	// One-shot libc getpid with automatic JNA install (no prior install/load/get_function calls).
	pidEnv, err := svc.InvokeJavaJNANative(ctx, app.AdminActor(), site.ID, app.JavaJNANativeInput{
		Action:           "call_once",
		Library:          "libc",
		Symbol:           "getpid",
		ReturnType:       "int32",
		CaptureLastError: true,
		StagingPath:      jnaStageDir,
	})
	if err != nil || pidEnv == nil || pidEnv.Status != "ok" {
		t.Fatalf("call_once(libc getpid) failed: env=%+v err=%v", pidEnv, err)
	}
	pidData, ok := pidEnv.Data.(app.JavaJNACallOnceData)
	if !ok {
		t.Fatalf("unexpected call_once getpid data type %T", pidEnv.Data)
	}
	if !pidData.OK || !pidData.AutoInstalled || pidData.Library != "libc" || pidData.Symbol != "getpid" || pidData.ReturnType != "int32" {
		t.Fatalf("unexpected call_once getpid metadata: %+v", pidData)
	}
	gotPID, ok := pidData.ReturnValue.(int64)
	if !ok || gotPID <= 0 {
		t.Fatalf("unexpected call_once getpid return_value=%#v", pidData.ReturnValue)
	}
	if probeData.PID != "" && strconv.FormatInt(gotPID, 10) != probeData.PID {
		t.Fatalf("call_once getpid=%d, probe PID=%s", gotPID, probeData.PID)
	}
	if pidData.LastError == nil {
		t.Fatalf("expected last_error populated when capture_last_error=true: %+v", pidData)
	}

	// One-shot libc getcwd with out_buffer (returns bytes_base64, hex, utf8_preview).
	cwdEnv, err := svc.InvokeJavaJNANative(ctx, app.AdminActor(), site.ID, app.JavaJNANativeInput{
		Action:     "call_once",
		Library:    "libc",
		Symbol:     "getcwd",
		ReturnType: "pointer",
		NativeArgs: []app.JavaJNAArgSpec{
			{Type: "out_buffer", Size: 512},
			{Type: "int64", Value: 512},
		},
	})
	if err != nil || cwdEnv == nil || cwdEnv.Status != "ok" {
		t.Fatalf("call_once(libc getcwd out_buffer) failed: env=%+v err=%v", cwdEnv, err)
	}
	cwdData, ok := cwdEnv.Data.(app.JavaJNACallOnceData)
	if !ok || !cwdData.OK || cwdData.AutoInstalled {
		t.Fatalf("unexpected call_once getcwd data: %+v", cwdEnv.Data)
	}
	if len(cwdData.OutParams) != 1 {
		t.Fatalf("expected 1 out_param from getcwd, got %+v", cwdData.OutParams)
	}
	op0 := cwdData.OutParams[0]
	if op0.Index != 0 || op0.Type != "out_buffer" || op0.Size != 512 || op0.BytesBase64 == "" || op0.Hex == "" || !strings.HasPrefix(op0.UTF8Preview, "/") {
		t.Fatalf("unexpected getcwd out_buffer param: %+v", op0)
	}
	if rawDec, derr := base64.StdEncoding.DecodeString(op0.BytesBase64); derr != nil || len(rawDec) != 512 {
		t.Fatalf("out_buffer base64 decode len=%d err=%v", len(rawDec), derr)
	}

	// One-shot libc gethostname with out_string (reads NUL-terminated UTF-8 string value).
	hostEnv, err := svc.InvokeJavaJNANative(ctx, app.AdminActor(), site.ID, app.JavaJNANativeInput{
		Action:     "call_once",
		Library:    "libc",
		Symbol:     "gethostname",
		ReturnType: "int32",
		NativeArgs: []app.JavaJNAArgSpec{
			{Type: "out_string", Size: 256},
			{Type: "int64", Value: 256},
		},
	})
	if err != nil || hostEnv == nil || hostEnv.Status != "ok" {
		t.Fatalf("call_once(libc gethostname out_string) failed: env=%+v err=%v", hostEnv, err)
	}
	hostData, ok := hostEnv.Data.(app.JavaJNACallOnceData)
	if !ok || !hostData.OK || hostData.ReturnValue != int64(0) || len(hostData.OutParams) != 1 || hostData.OutParams[0].Type != "out_string" || strings.TrimSpace(hostData.OutParams[0].Value) == "" {
		t.Fatalf("unexpected gethostname out_string data: %+v", hostEnv.Data)
	}

	// Verify error path in call_once (non-existent symbol after load_library) also cleans up library handle!
	badSymEnv, err := svc.InvokeJavaJNANative(ctx, app.AdminActor(), site.ID, app.JavaJNANativeInput{
		Action:     "call_once",
		Library:    "libc",
		Symbol:     "noone_definitely_nonexistent_symbol_xyz",
		ReturnType: "int32",
	})
	if err != nil || badSymEnv == nil || badSymEnv.Status != "error" {
		t.Fatalf("call_once(bad symbol) expected error envelope, got env=%+v err=%v", badSymEnv, err)
	}

	// Verify zero active handles remain after all call_once invocations (both list_handles and status)!
	handlesEnv, err := svc.InvokeJavaJNANative(ctx, app.AdminActor(), site.ID, app.JavaJNANativeInput{
		Action: "list_handles",
	})
	if err != nil || handlesEnv == nil || handlesEnv.Status != "ok" {
		t.Fatalf("list_handles after call_once failed: env=%+v err=%v", handlesEnv, err)
	}
	handlesMap := javaExecDataMap(t, handlesEnv)
	libsList, _ := handlesMap["libraries"].([]any)
	funcsList, _ := handlesMap["functions"].([]any)
	memsList, _ := handlesMap["memory"].([]any)
	if len(libsList) != 0 || len(funcsList) != 0 || len(memsList) != 0 || javaExecMapString(handlesMap, "total_allocated_bytes") != "0" {
		t.Fatalf("expected 0 active handles after call_once, got libs=%d funcs=%d mems=%d alloc=%q full=%+v",
			len(libsList), len(funcsList), len(memsList), javaExecMapString(handlesMap, "total_allocated_bytes"), handlesMap)
	}
	statusEnv, err := svc.ManageJavaJNATool(ctx, app.AdminActor(), site.ID, app.JavaJNARuntimeInput{
		Action: "status",
	})
	if err != nil || statusEnv == nil || statusEnv.Status != "ok" {
		t.Fatalf("JNA status after call_once failed: env=%+v err=%v", statusEnv, err)
	}
	if gotTotal := javaExecMapString(javaExecDataMap(t, statusEnv), "total_handles"); gotTotal != "0" {
		t.Fatalf("expected status total_handles=0 after call_once, got %q", gotTotal)
	}
}

func TestExecBuiltinBytecodeReusesResidentCodeExecHost(t *testing.T) {
	ctx := t.Context()
	svc, err := app.Open(app.Options{WorkspaceDir: evalRealTempDir(t)})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	var (
		mu                      sync.Mutex
		standaloneBytecodeCalls int
		hostLayerCalls          []string
		hostLayers              = map[string]bool{}
		connectorCache          = map[string]bool{}
	)

	psk := bytes.Repeat([]byte{0x6b}, 32)
	nnepSrv := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
		PSK:              psk,
		RuntimeLanguage:  "java",
		RuntimeVersion:   "17.0.10",
		EnableWebSocket:  false,
		EnableHTTPDuplex: false,
		Handler: func(_ context.Context, req map[string]any) map[string]any {
			op, _ := ntlv.GetString(req, "op")
			switch op {
			case "plugin_list":
				mu.Lock()
				plugins := make([]any, 0, len(connectorCache))
				for id := range connectorCache {
					plugins = append(plugins, map[string]any{
						"plugin_id":  id,
						"plugin_ver": "1.0.0",
						"size_bytes": int64(1024),
						"hits":       int64(1),
					})
				}
				mu.Unlock()
				return map[string]any{
					"status":          "ok",
					"runtime":         "java",
					"cache_mode":      "memory",
					"cache_count":     int64(len(plugins)),
					"cache_cap":       int64(16),
					"cache_bytes":     int64(len(plugins) * 1024),
					"cache_max_bytes": int64(2097152),
					"plugins":         plugins,
				}
			case "plugin_load":
				pid, _ := ntlv.GetString(req, "plugin_id")
				pver, _ := ntlv.GetString(req, "plugin_ver")
				mu.Lock()
				already := connectorCache[pid]
				connectorCache[pid] = true
				mu.Unlock()
				return map[string]any{
					"status":         "ok",
					"runtime":        "java",
					"plugin_id":      pid,
					"plugin_ver":     pver,
					"already_loaded": already,
				}
			case "plugin_unload":
				pid, _ := ntlv.GetString(req, "plugin_id")
				mu.Lock()
				unloaded := int64(0)
				if pid == "*" {
					unloaded = int64(len(connectorCache))
					clear(connectorCache)
					clear(hostLayers)
				} else if connectorCache[pid] {
					delete(connectorCache, pid)
					unloaded = 1
					if pid == assets.PluginIDJavaCodeExecHost {
						clear(hostLayers)
					}
				}
				mu.Unlock()
				return map[string]any{"status": "ok", "runtime": "java", "unloaded": unloaded}
			case "plugin_exec":
				pid, _ := ntlv.GetString(req, "plugin_id")
				args, _ := req["args"].(map[string]any)
				mu.Lock()
				connectorCache[pid] = true
				mu.Unlock()
				if pid == assets.PluginIDBytecodeLoader {
					mu.Lock()
					standaloneBytecodeCalls++
					mu.Unlock()
					return map[string]any{
						"status":  "ok",
						"runtime": "java",
						"data":    map[string]any{"ok": "1", "result": "standalone"},
					}
				}
				if pid == assets.PluginIDJavaCodeExecHost {
					act := ntlv.ScalarString(args["action"])
					switch act {
					case "layer_exec":
						lid := ntlv.ScalarString(args["layer_id"])
						mu.Lock()
						hostLayerCalls = append(hostLayerCalls, lid)
						hostLayers[lid] = true
						mu.Unlock()
						outData := map[string]any{"ok": "1", "host_id": "host_shared_1"}
						switch lid {
						case assets.PluginIDMemoryDump:
							outData["heap_used"] = "1024"
						case assets.PluginIDBytecodeLoader:
							outData["result"] = "host-layer-ok"
						}
						return map[string]any{"status": "ok", "runtime": "java", "data": outData}
					case "layer_unload":
						lid := ntlv.ScalarString(args["layer_id"])
						mu.Lock()
						wasPresent := hostLayers[lid]
						delete(hostLayers, lid)
						rem := len(hostLayers)
						mu.Unlock()
						unloadedFlag := "0"
						if wasPresent {
							unloadedFlag = "1"
						}
						return map[string]any{
							"status":  "ok",
							"runtime": "java",
							"data": map[string]any{
								"ok":               "1",
								"host_id":          "host_shared_1",
								"unloaded":         unloadedFlag,
								"remaining_layers": strconv.Itoa(rem),
								"active_jars":      "0",
								"active_uploads":   "0",
								"active_tools":     "0",
							},
						}
					}
				}
			}
			return map[string]any{"status": "error", "error_code": "unexpected_op"}
		},
	})
	defer nnepSrv.HTTPServer.Close()

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:             "Java-Shared-Host-Slots",
		Runtime:          "java",
		Endpoint:         nnepSrv.HTTPServer.URL,
		PSKHex:           hex.EncodeToString(psk),
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatalf("CreateSite(java): %v", err)
	}

	memResp, err := svc.ExecBuiltinPlugin(ctx, app.AdminActor(), site.ID, assets.PluginIDMemoryDump, map[string]string{"action": "info"}, 15000)
	if err != nil || memResp == nil || memResp.Result["ok"] != "1" {
		t.Fatalf("ExecBuiltinPlugin(memory_dump) failed: resp=%+v err=%v", memResp, err)
	}

	minClass := []byte{0xca, 0xfe, 0xba, 0xbe, 0x00, 0x00, 0x00, 0x34}
	bcResp, err := svc.ExecBuiltinPlugin(ctx, app.AdminActor(), site.ID, assets.PluginIDBytecodeLoader, map[string]string{
		"class_bytes_b64": base64.StdEncoding.EncodeToString(minClass),
		"class_name":      "Demo",
		"method":          "run",
	}, 15000)
	if err != nil || bcResp == nil || bcResp.Result["ok"] != "1" || bcResp.Result["result"] != "host-layer-ok" {
		t.Fatalf("ExecBuiltinPlugin(bytecode) expected host-layer-ok, got resp=%+v err=%v", bcResp, err)
	}

	mu.Lock()
	gotStandalone := standaloneBytecodeCalls
	gotLayers := append([]string(nil), hostLayerCalls...)
	cacheLen := len(connectorCache)
	mu.Unlock()
	if gotStandalone != 0 {
		t.Fatalf("expected 0 standalone java.bytecode calls when host is resident, got %d", gotStandalone)
	}
	if cacheLen != 1 {
		t.Fatalf("expected 1 shared connector cache slot (java.code_exec.host), got %d (%v)", cacheLen, connectorCache)
	}
	if len(gotLayers) != 2 || gotLayers[0] != assets.PluginIDMemoryDump || gotLayers[1] != assets.PluginIDBytecodeLoader {
		t.Fatalf("unexpected host layer call order: %v", gotLayers)
	}

	listResp, err := svc.ListSitePlugins(ctx, app.AdminActor(), site.ID)
	if err != nil {
		t.Fatalf("ListSitePlugins: %v", err)
	}
	if listResp.ConnectorCacheCount != 1 {
		t.Fatalf("ConnectorCacheCount = %d, want 1", listResp.ConnectorCacheCount)
	}
	loaded := map[string]bool{}
	for _, b := range listResp.Builtins {
		loaded[b.PluginID] = b.Loaded
	}
	if !loaded[assets.PluginIDMemoryDump] || !loaded[assets.PluginIDBytecodeLoader] {
		t.Fatalf("expected both java.memory_dump and java.bytecode reported loaded, got mem=%v bc=%v",
			loaded[assets.PluginIDMemoryDump], loaded[assets.PluginIDBytecodeLoader])
	}

	unloadResp, err := svc.UnloadSitePlugin(ctx, app.AdminActor(), site.ID, assets.PluginIDBytecodeLoader)
	if err != nil || unloadResp == nil || unloadResp.Unloaded < 1 {
		t.Fatalf("UnloadSitePlugin(java.bytecode) expected Unloaded >= 1, got resp=%+v err=%v", unloadResp, err)
	}
}

func TestJavaExecHardeningJakartaUnloadAndScriptedPlugins(t *testing.T) {
	ctx := t.Context()
	wsDir := evalRealTempDir(t)
	svc, err := app.Open(app.Options{WorkspaceDir: wsDir})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}

	// 1. Built-in 8 recipes are seeded once with fixed timestamp so user plugins sort ahead.
	seeded, err := svc.ListJavaScriptedPlugins(ctx, "")
	if err != nil {
		t.Fatalf("ListJavaScriptedPlugins: %v", err)
	}
	if len(seeded) != 8 {
		t.Fatalf("seeded builtin scripted plugins = %d, want 8", len(seeded))
	}
	wantIDs := map[string]bool{
		"recipe_code_source_locator":         true,
		"recipe_agent_detector":              true,
		"recipe_jdbc_datasource_enum":        true,
		"recipe_spring_env_reader":           true,
		"recipe_classloader_webcontext_enum": true,
		"recipe_top_cpu_blocked_threads":     true,
		"recipe_memory_secrets_quick":        true,
		"recipe_redis_probe":                 true,
	}
	for _, p := range seeded {
		if !wantIDs[p.ID] {
			t.Fatalf("unexpected seeded plugin id %q", p.ID)
		}
		if p.CreatedAt != "2026-01-01T00:00:00Z" || p.UpdatedAt != "2026-01-01T00:00:00Z" {
			t.Fatalf("seeded plugin %s timestamps = (%q, %q), want 2026-01-01T00:00:00Z", p.ID, p.CreatedAt, p.UpdatedAt)
		}
		if strings.Contains(p.Source, `\\n`) {
			t.Fatalf("seeded plugin %s source retained double-escaped \\\\n", p.ID)
		}
	}
	// Newly created user plugin sorts first; deleting a builtin does not re-seed on reopen.
	userPlugin, err := svc.CreateJavaScriptedPlugin(ctx, app.AdminActor(), app.JavaScriptedPluginInput{
		ID:     "sp_user_top",
		Name:   "User Custom Probe",
		Source: `return "user:" + params.get("k");`,
		ArgsSchema: []app.JavaScriptedPluginArg{
			{Key: "k", Label: "Key", Type: "string", Default: "v1"},
		},
	})
	if err != nil {
		t.Fatalf("CreateJavaScriptedPlugin: %v", err)
	}
	if err := svc.DeleteJavaScriptedPlugin(ctx, app.AdminActor(), "recipe_agent_detector"); err != nil {
		t.Fatalf("DeleteJavaScriptedPlugin(builtin): %v", err)
	}
	if err := svc.Close(); err != nil {
		t.Fatalf("svc.Close: %v", err)
	}
	svc, err = app.Open(app.Options{WorkspaceDir: wsDir})
	if err != nil {
		t.Fatalf("app.Open(reopen): %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	afterReopen, err := svc.ListJavaScriptedPlugins(ctx, "")
	if err != nil {
		t.Fatalf("ListJavaScriptedPlugins(reopen): %v", err)
	}
	if len(afterReopen) != 8 || afterReopen[0].ID != userPlugin.ID {
		t.Fatalf("after reopen expected 8 plugins with user plugin first, got len=%d first=%+v", len(afterReopen), afterReopen[0].ID)
	}
	for _, p := range afterReopen {
		if p.ID == "recipe_agent_detector" {
			t.Fatal("deleted builtin recipe_agent_detector was unexpectedly re-seeded on reopen")
		}
	}

	// 2. ImportJavaScriptedPluginsWithOptions overwrite=false vs overwrite=true.
	impNoOverwrite, err := svc.ImportJavaScriptedPluginsWithOptions(ctx, app.AdminActor(), app.JavaScriptedPluginImportInput{
		Overwrite: false,
		Plugins: []app.JavaScriptedPluginInput{
			{ID: userPlugin.ID, Name: "Should Not Overwrite", Source: `return "nope";`},
		},
	})
	if err != nil || impNoOverwrite.Imported != 0 || impNoOverwrite.Updated != 0 || impNoOverwrite.Existing != 1 {
		t.Fatalf("import overwrite=false = %+v err=%v, want imported=0 updated=0 existing=1", impNoOverwrite, err)
	}
	impOverwrite, err := svc.ImportJavaScriptedPluginsWithOptions(ctx, app.AdminActor(), app.JavaScriptedPluginImportInput{
		Overwrite: true,
		Plugins: []app.JavaScriptedPluginInput{
			{
				ID:     userPlugin.ID,
				Name:   "User Custom Probe v2",
				Source: `return "user-v2:" + params.get("k");`,
				ArgsSchema: []app.JavaScriptedPluginArg{
					{Key: "k", Label: "Key", Type: "string", Default: "v2"},
				},
			},
			{
				ID:     "sp_imported_brand_new",
				Name:   "Brand New Imported",
				Source: `return "new";`,
			},
		},
	})
	if err != nil || impOverwrite.Imported != 1 || impOverwrite.Updated != 1 || impOverwrite.Existing != 0 {
		t.Fatalf("import overwrite=true = %+v err=%v, want imported=1 updated=1 existing=0", impOverwrite, err)
	}

	// 3. Mock NNEP server verifying:
	//    - active_object_handles preserves java.code_exec.host on UnloadSitePlugin("java.inspector")
	//    - ProbeJavaCodeExec exposes JakartaServlet / JavaxServlet and caches probedJakarta
	//    - RunJavaBytecode populates Stdout / Stderr / StdoutTruncated / StderrTruncated + Truncated
	//    - Target path_not_allowed on LoadJavaJAR / InspectJavaJAR / InvokeJavaJAR / UnloadJavaJAR returns *javaexec.Error
	//    - Transitive memory->outside-disk JAR check fails closed on cold cache
	allowedRoot := filepath.Join(evalRealTempDir(t), "allowed")
	outsideRoot := filepath.Join(evalRealTempDir(t), "outside")
	if err := os.MkdirAll(allowedRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outsideRoot, 0o700); err != nil {
		t.Fatal(err)
	}

	var (
		mu                  sync.Mutex
		activeObjectHandles = "1"
		hostUnloadCount     int
		probeCount          int
		forceJarPathDenied  bool
		connectorLoaded     = map[string]bool{}
	)
	psk := bytes.Repeat([]byte{0x6c}, 32)
	nnepSrv := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
		PSK:             psk,
		RuntimeLanguage: "java",
		RuntimeVersion:  "17.0.10",
		Handler: func(_ context.Context, req map[string]any) map[string]any {
			op, _ := ntlv.GetString(req, "op")
			switch op {
			case "plugin_list":
				mu.Lock()
				plugins := make([]any, 0, len(connectorLoaded))
				for id := range connectorLoaded {
					plugins = append(plugins, map[string]any{"plugin_id": id, "plugin_ver": "1.0.0", "size_bytes": int64(512), "hits": int64(1)})
				}
				mu.Unlock()
				return map[string]any{
					"status": "ok", "runtime": "java", "cache_mode": "memory",
					"cache_count": int64(len(plugins)), "cache_cap": int64(16),
					"cache_bytes": int64(len(plugins) * 512), "cache_max_bytes": int64(2097152),
					"plugins": plugins,
				}
			case "plugin_unload":
				pid, _ := ntlv.GetString(req, "plugin_id")
				mu.Lock()
				if pid == assets.PluginIDJavaCodeExecHost {
					hostUnloadCount++
				}
				delete(connectorLoaded, pid)
				mu.Unlock()
				return map[string]any{"status": "ok", "runtime": "java", "unloaded": int64(1)}
			case "plugin_exec":
				pid, _ := ntlv.GetString(req, "plugin_id")
				args, _ := req["args"].(map[string]any)
				mu.Lock()
				connectorLoaded[pid] = true
				mu.Unlock()
				if pid == assets.PluginIDBytecodeLoader {
					return map[string]any{
						"status":  "ok",
						"runtime": "java",
						"data": map[string]any{
							"ok":               "1",
							"class_name":       "Demo",
							"method":           "run",
							"result":           "bc-val",
							"stdout":           "hello-out",
							"stderr":           "hello-err",
							"stdout_truncated": "1",
							"stderr_truncated": "0",
						},
					}
				}
				if pid == assets.PluginIDJavaCodeExecHost {
					act := ntlv.ScalarString(args["action"])
					switch act {
					case "probe":
						mu.Lock()
						probeCount++
						mu.Unlock()
						return map[string]any{
							"status":  "ok",
							"runtime": "java",
							"data": map[string]any{
								"ok":               "1",
								"host_id":          "host_hardening_1",
								"java_version":     "17.0.10",
								"class_major":      "61",
								"os_name":          "Linux",
								"os_arch":          "amd64",
								"staging_dir":      allowedRoot,
								"staging_writable": "1",
								"jakarta_servlet":  "1",
								"javax_servlet":    "0",
							},
						}
					case "layer_unload":
						mu.Lock()
						objHandles := activeObjectHandles
						mu.Unlock()
						return map[string]any{
							"status":  "ok",
							"runtime": "java",
							"data": map[string]any{
								"ok":                    "1",
								"host_id":               "host_hardening_1",
								"unloaded":              "1",
								"remaining_layers":      "0",
								"active_jars":           "0",
								"active_uploads":        "0",
								"active_tools":          "0",
								"active_object_handles": objHandles,
							},
						}
					case "layer_exec":
						lid := ntlv.ScalarString(args["layer_id"])
						largs, _ := args["layer_args"].(map[string]any)
						switch lid {
						case javaexec.JARHostLayerID:
							mu.Lock()
							denyTarget := forceJarPathDenied
							mu.Unlock()
							if denyTarget {
								return map[string]any{
									"status":  "ok",
									"runtime": "java",
									"data": map[string]any{
										"ok":            "0",
										"host_id":       "host_hardening_1",
										"error_code":    "path_not_allowed",
										"error_message": "target rejected symlink outside allowed_roots",
									},
								}
							}
							sub := ntlv.ScalarString(largs["action"])
							if sub == "list_jars" {
								return map[string]any{
									"status":  "ok",
									"runtime": "java",
									"data": map[string]any{
										"ok":      "1",
										"host_id": "host_hardening_1",
										"count":   "3",
										"jars": []any{
											map[string]any{
												"jar_id":        "jar_disk_out",
												"mode":          "disk",
												"path":          filepath.Join(outsideRoot, "out.jar"),
												"sha256":        strings.Repeat("1", 64),
												"parent_jar_id": "",
											},
											map[string]any{
												"jar_id":        "jar_mem_hop1",
												"mode":          "memory",
												"sha256":        strings.Repeat("2", 64),
												"parent_jar_id": "jar_disk_out",
											},
											map[string]any{
												"jar_id":        "jar_mem_hop2",
												"mode":          "memory",
												"sha256":        strings.Repeat("3", 64),
												"parent_jar_id": "jar_mem_hop1",
											},
										},
									},
								}
							}
							return map[string]any{"status": "ok", "runtime": "java", "data": map[string]any{"ok": "1", "host_id": "host_hardening_1"}}
						case assets.PluginIDJavaCodeExecSnippetRunner:
							return map[string]any{
								"status":  "ok",
								"runtime": "java",
								"data": map[string]any{
									"ok":         "1",
									"host_id":    "host_hardening_1",
									"class_name": "Snippet",
									"method":     "execute",
									"result":     "user-v2:v2",
								},
							}
						default:
							return map[string]any{"status": "ok", "runtime": "java", "data": map[string]any{"ok": "1", "host_id": "host_hardening_1"}}
						}
					}
				}
			}
			return map[string]any{"status": "error", "error_code": "unexpected_op"}
		},
	})
	defer nnepSrv.HTTPServer.Close()

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:             "Java-Hardening-Mock",
		Runtime:          "java",
		Endpoint:         nnepSrv.HTTPServer.URL,
		PSKHex:           hex.EncodeToString(psk),
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	if _, err := svc.SetMCPSitePermission(ctx, site.ID, app.MCPSitePermissionInput{
		Scopes:       []string{app.ScopeCodeExecRead, app.ScopeCodeExecManage, app.ScopePluginManage},
		AllowedRoots: []string{allowedRoot},
	}); err != nil {
		t.Fatalf("SetMCPSitePermission: %v", err)
	}

	// 3a. ProbeJavaCodeExec exposes JakartaServlet=true, JavaxServlet=false and caches probedJakarta.
	probeEnv, err := svc.ProbeJavaCodeExec(ctx, app.AdminActor(), site.ID, "")
	if err != nil || probeEnv == nil || probeEnv.Status != "ok" {
		t.Fatalf("ProbeJavaCodeExec: env=%+v err=%v", probeEnv, err)
	}
	pd, ok := probeEnv.Data.(app.JavaExecProbeData)
	if !ok || !pd.JakartaServlet || pd.JavaxServlet {
		t.Fatalf("expected JakartaServlet=true JavaxServlet=false, got %+v", probeEnv.Data)
	}

	// 3b. RunJavaBytecode captures stdout/stderr/stdout_truncated and sets envelope Truncated=true.
	minClassB64 := base64.StdEncoding.EncodeToString([]byte{0xca, 0xfe, 0xba, 0xbe, 0x00, 0x00, 0x00, 0x34})
	bcEnv, err := svc.RunJavaBytecode(ctx, app.AdminActor(), site.ID, app.JavaBytecodeRunInput{
		ClassBytesB64: minClassB64,
		ClassName:     "Demo",
		Method:        "run",
	})
	if err != nil || bcEnv == nil || bcEnv.Status != "ok" || !bcEnv.Truncated {
		t.Fatalf("RunJavaBytecode stdout capture: env=%+v err=%v", bcEnv, err)
	}
	bcData, ok := bcEnv.Data.(app.JavaBytecodeRunData)
	if !ok || bcData.Stdout != "hello-out" || bcData.Stderr != "hello-err" || !bcData.StdoutTruncated || bcData.StderrTruncated {
		t.Fatalf("RunJavaBytecode stdout/stderr mismatch: %+v", bcEnv.Data)
	}

	// 3c. UnloadSitePlugin("java.inspector") preserves java.code_exec.host while active_object_handles > 0,
	//     and reclaims java.code_exec.host once active_object_handles == "0".
	if _, err := svc.UnloadSitePlugin(ctx, app.AdminActor(), site.ID, javainspector.PluginID); err != nil {
		t.Fatalf("UnloadSitePlugin(java.inspector with active handles): %v", err)
	}
	mu.Lock()
	unloadsWithHandles := hostUnloadCount
	activeObjectHandles = "0"
	mu.Unlock()
	if unloadsWithHandles != 0 {
		t.Fatalf("java.code_exec.host unloaded while active_object_handles=1 (count=%d)", unloadsWithHandles)
	}
	if _, err := svc.UnloadSitePlugin(ctx, app.AdminActor(), site.ID, javainspector.PluginID); err != nil {
		t.Fatalf("UnloadSitePlugin(java.inspector with 0 handles): %v", err)
	}
	mu.Lock()
	unloadsAfterZero := hostUnloadCount
	mu.Unlock()
	if unloadsAfterZero != 1 {
		t.Fatalf("expected java.code_exec.host reclaimed when active_object_handles=0, got count=%d", unloadsAfterZero)
	}

	// 3d. Transitive 2-hop memory JAR -> memory JAR -> outside-root disk JAR denied under MCP allowed_roots.
	mcpActor := app.Actor{Type: "mcp", ClientID: "test-client", RequestID: "req-1"}
	if _, err := svc.InvokeJavaJAR(ctx, mcpActor, site.ID, app.JavaJARInvokeInput{
		JarID: "jar_mem_hop2", ClassName: "Demo", Method: "run",
	}); err == nil {
		t.Fatal("expected transitive 2-hop memory JAR invoke denied under allowed_roots")
	} else if code, _ := javaexec.IsErrorCode(err); code != "path_not_allowed" {
		t.Fatalf("expected path_not_allowed for transitive 2-hop JAR, got %v", err)
	}
	if _, err := svc.UnloadJavaJAR(ctx, mcpActor, site.ID, app.JavaJARUnloadInput{JarID: "jar_mem_hop2"}); err == nil {
		t.Fatal("expected transitive 2-hop memory JAR unload denied under allowed_roots")
	} else if code, _ := javaexec.IsErrorCode(err); code != "path_not_allowed" {
		t.Fatalf("expected path_not_allowed on unload, got %v", err)
	}

	// 3e. Target-returned path_not_allowed on LoadJavaJAR / InspectJavaJAR / InvokeJavaJAR / UnloadJavaJAR returns *javaexec.Error.
	mu.Lock()
	forceJarPathDenied = true
	mu.Unlock()
	minJarB64 := base64.StdEncoding.EncodeToString([]byte("PK\x05\x06" + strings.Repeat("\x00", 18)))
	if _, err := svc.LoadJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARLoadInput{Action: "load_memory", JarBytesB64: minJarB64}); err == nil {
		t.Fatal("expected LoadJavaJAR target path_not_allowed error")
	} else if code, _ := javaexec.IsErrorCode(err); code != "path_not_allowed" {
		t.Fatalf("LoadJavaJAR target error = %v, want path_not_allowed", err)
	}
	if _, err := svc.InspectJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARInspectInput{Action: "list_jars"}); err == nil {
		t.Fatal("expected InspectJavaJAR target path_not_allowed error")
	} else if code, _ := javaexec.IsErrorCode(err); code != "path_not_allowed" {
		t.Fatalf("InspectJavaJAR target error = %v, want path_not_allowed", err)
	}
	if _, err := svc.InvokeJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARInvokeInput{JarID: "j1", ClassName: "A", Method: "run"}); err == nil {
		t.Fatal("expected InvokeJavaJAR target path_not_allowed error")
	} else if code, _ := javaexec.IsErrorCode(err); code != "path_not_allowed" {
		t.Fatalf("InvokeJavaJAR target error = %v, want path_not_allowed", err)
	}
	if _, err := svc.UnloadJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARUnloadInput{JarID: "j1"}); err == nil {
		t.Fatal("expected UnloadJavaJAR target path_not_allowed error")
	} else if code, _ := javaexec.IsErrorCode(err); code != "path_not_allowed" {
		t.Fatalf("UnloadJavaJAR target error = %v, want path_not_allowed", err)
	}
	mu.Lock()
	forceJarPathDenied = false
	mu.Unlock()

	// 3f. Non-silent classpath JAR limit (>8 parent JARs -> invalid_argument; >16 MiB combined -> payload_too_large).
	nineJars := []string{"j1", "j2", "j3", "j4", "j5", "j6", "j7", "j8", "j9"}
	if _, err := svc.CompileJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetCompileInput{
		Template:     "body",
		Body:         `return "x";`,
		ParentJarIDs: nineJars,
	}); err == nil {
		t.Fatal("CompileJavaSnippet expected invalid_argument for >8 parent JARs")
	} else if code, _ := javaexec.IsErrorCode(err); code != "invalid_argument" {
		t.Fatalf("CompileJavaSnippet >8 JARs err = %v, want invalid_argument", err)
	}
	if _, err := svc.RunJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetRunInput{
		Template:        "body",
		Body:            `return "x";`,
		ClasspathJarB64: minJarB64,
		Parent:          &javaexec.ParentSpec{Kind: "jars", JarIDs: nineJars},
	}); err == nil {
		t.Fatal("RunJavaSnippet expected invalid_argument for >8 parent JARs even with explicit ClasspathJarB64")
	} else if code, _ := javaexec.IsErrorCode(err); code != "invalid_argument" {
		t.Fatalf("RunJavaSnippet >8 JARs err = %v, want invalid_argument", err)
	}
	// Combined classpath > 16 MiB using two 9 MiB cached memory JARs -> payload_too_large.
	largeJarA := writeJavaExecTestJAR(t, "Manifest-Version: 1.0\r\n\r\n", []javaExecJarEntry{
		{Name: "a.bin", Data: make([]byte, 9*1024*1024), Store: true},
	})
	largeJarB := writeJavaExecTestJAR(t, "Manifest-Version: 1.0\r\n\r\n", []javaExecJarEntry{
		{Name: "b.bin", Data: make([]byte, 9*1024*1024), Store: true},
	})
	// Use a dedicated site with custom handler returning distinct jar_ids for load_memory.
	var bigSeq atomic.Int32
	bigSrv := sessiontest.NewFullServer(t, sessiontest.ServerOptions{
		PSK:             psk,
		RuntimeLanguage: "java",
		RuntimeVersion:  "17.0.10",
		Handler: func(_ context.Context, req map[string]any) map[string]any {
			op, _ := ntlv.GetString(req, "op")
			if op != "plugin_exec" {
				return map[string]any{"status": "ok", "runtime": "java"}
			}
			args, _ := req["args"].(map[string]any)
			act := ntlv.ScalarString(args["action"])
			switch act {
			case "assemble_begin":
				return map[string]any{"status": "ok", "runtime": "java", "data": map[string]any{"ok": "1", "host_id": "host_big", "upload_id": fmt.Sprintf("up_%d", bigSeq.Add(1))}}
			case "assemble_append", "assemble_abort":
				return map[string]any{"status": "ok", "runtime": "java", "data": map[string]any{"ok": "1", "host_id": "host_big"}}
			case "probe":
				return map[string]any{"status": "ok", "runtime": "java", "data": map[string]any{"ok": "1", "host_id": "host_big", "class_major": "61"}}
			case "layer_exec":
				id := fmt.Sprintf("jar_big_%d", bigSeq.Add(1))
				return map[string]any{"status": "ok", "runtime": "java", "data": map[string]any{"ok": "1", "host_id": "host_big", "jar_id": id, "sha256": strings.Repeat("f", 64)}}
			}
			return map[string]any{"status": "ok", "runtime": "java", "data": map[string]any{"ok": "1", "host_id": "host_big"}}
		},
	})
	defer bigSrv.HTTPServer.Close()
	bigSite, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name: "Java-Big-CP", Runtime: "java", Endpoint: bigSrv.HTTPServer.URL,
		PSKHex: hex.EncodeToString(psk), TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatalf("CreateSite(big): %v", err)
	}
	loadA, err := svc.LoadJavaJAR(ctx, app.AdminActor(), bigSite.ID, app.JavaJARLoadInput{Action: "load_memory", JarBytesB64: base64.StdEncoding.EncodeToString(largeJarA), Label: "a.jar"})
	if err != nil || loadA == nil || loadA.Status != "ok" {
		t.Fatalf("LoadJavaJAR(largeA): env=%+v err=%v", loadA, err)
	}
	loadB, err := svc.LoadJavaJAR(ctx, app.AdminActor(), bigSite.ID, app.JavaJARLoadInput{Action: "load_memory", JarBytesB64: base64.StdEncoding.EncodeToString(largeJarB), Label: "b.jar"})
	if err != nil || loadB == nil || loadB.Status != "ok" {
		t.Fatalf("LoadJavaJAR(largeB): env=%+v err=%v", loadB, err)
	}
	bigJarIDA := javaExecMapString(javaExecDataMap(t, loadA), "jar_id")
	bigJarIDB := javaExecMapString(javaExecDataMap(t, loadB), "jar_id")
	if _, err := svc.CompileJavaSnippet(ctx, app.AdminActor(), bigSite.ID, app.JavaSnippetCompileInput{
		Template:     "body",
		Body:         `return "x";`,
		ParentJarIDs: []string{bigJarIDA, bigJarIDB},
	}); err == nil {
		t.Fatal("CompileJavaSnippet expected payload_too_large for >16 MiB combined parent JARs")
	} else if code, _ := javaexec.IsErrorCode(err); code != "payload_too_large" {
		t.Fatalf("CompileJavaSnippet >16 MiB err = %v, want payload_too_large", err)
	}
	if _, err := svc.RunJavaSnippet(ctx, app.AdminActor(), bigSite.ID, app.JavaSnippetRunInput{
		Template: "body",
		Body:     `return "x";`,
		Parent:   &javaexec.ParentSpec{Kind: "jars", JarIDs: []string{bigJarIDA, bigJarIDB}},
	}); err == nil {
		t.Fatal("RunJavaSnippet expected payload_too_large for >16 MiB combined parent JARs")
	} else if code, _ := javaexec.IsErrorCode(err); code != "payload_too_large" {
		t.Fatalf("RunJavaSnippet >16 MiB err = %v, want payload_too_large", err)
	}

	// 3g. RunJavaScriptedPlugin single activity_log, PluginsView action history, and site_java_exec_history metadata.
	if javagenDir := strings.TrimSpace(os.Getenv("NOONE_JAVAGEN_DIR")); javagenDir == "" {
		defDir := filepath.Join(repoRootForJavaExecTest(t), "build", "javagen")
		if _, statErr := os.Stat(filepath.Join(defDir, "javagen-cli.jar")); statErr == nil {
			t.Setenv("NOONE_JAVAGEN_DIR", defDir)
		}
	}
	if os.Getenv("JAVA_HOME") == "" {
		if jdkHome := resolveTestJDKHome(t); jdkHome != "" {
			t.Setenv("JAVA_HOME", jdkHome)
		}
	}
	if javagen.DefaultRunner().Status().Available {
		beforeScriptAct, _ := svc.CountActivityFiltered(ctx, store.ActivityFilter{Action: "java.code_exec.script_plugin.run", SiteID: site.ID})
		beforeSnipAct, _ := svc.CountActivityFiltered(ctx, store.ActivityFilter{Action: "java.code_exec.snippet.run", SiteID: site.ID})

		spEnv, spErr := svc.RunJavaScriptedPlugin(ctx, app.AdminActor(), site.ID, userPlugin.ID, app.JavaScriptedPluginRunInput{})
		if spErr != nil || spEnv == nil || spEnv.Status != "ok" {
			t.Fatalf("RunJavaScriptedPlugin: env=%+v err=%v", spEnv, spErr)
		}
		afterScriptAct, _ := svc.CountActivityFiltered(ctx, store.ActivityFilter{Action: "java.code_exec.script_plugin.run", SiteID: site.ID})
		afterSnipAct, _ := svc.CountActivityFiltered(ctx, store.ActivityFilter{Action: "java.code_exec.snippet.run", SiteID: site.ID})
		if afterScriptAct != beforeScriptAct+1 {
			t.Fatalf("script_plugin activity count = %d, want %d", afterScriptAct, beforeScriptAct+1)
		}
		if afterSnipAct != beforeSnipAct {
			t.Fatalf("RunJavaScriptedPlugin emitted duplicate java.code_exec.snippet.run audit row (%d -> %d)", beforeSnipAct, afterSnipAct)
		}

		// Verify PluginsView action history has script:<id>.
		plgCache, err := svc.QuerySitePluginsCache(ctx, site.ID, store.PluginActionHistoryQuery{Limit: 20})
		if err != nil {
			t.Fatalf("QuerySitePluginsCache: %v", err)
		}
		foundPluginHist := false
		for _, item := range plgCache.History {
			if item.Action == "exec" && item.PluginID == "script:"+userPlugin.ID {
				foundPluginHist = true
				break
			}
		}
		if !foundPluginHist {
			t.Fatalf("PluginsView action history missing script:%s entry: %+v", userPlugin.ID, plgCache.History)
		}

		// Verify site_java_exec_history has source="script_plugin" and plugin_id/plugin_name in request JSON.
		jeHist, err := svc.ListJavaExecHistory(ctx, site.ID, store.JavaExecHistoryQuery{Limit: 10, IncludeResponse: "none"})
		if err != nil || len(jeHist) == 0 {
			t.Fatalf("ListJavaExecHistory: len=%d err=%v", len(jeHist), err)
		}
		latest := jeHist[0]
		if latest.Source != "script_plugin" {
			t.Fatalf("site_java_exec_history source = %q, want script_plugin", latest.Source)
		}
		var reqObj map[string]any
		if uerr := json.Unmarshal(latest.Request, &reqObj); uerr != nil || reqObj["plugin_id"] != userPlugin.ID || reqObj["plugin_name"] != "User Custom Probe v2" {
			t.Fatalf("site_java_exec_history request metadata mismatch: %s (err=%v)", string(latest.Request), uerr)
		}

		// Verify cold-site Jakarta detection in CompileJavaSnippet on a fresh site with Capabilities == nil!
		siteJakarta, err := svc.CreateSite(ctx, app.CreateSiteInput{
			Name:             "Java-Cold-Jakarta",
			Runtime:          "java",
			Endpoint:         nnepSrv.HTTPServer.URL,
			PSKHex:           hex.EncodeToString(psk),
			TrafficProfileID: "nnep-http-raw-v1",
		})
		if err != nil {
			t.Fatalf("CreateSite(jakarta): %v", err)
		}
		mu.Lock()
		probesBefore := probeCount
		mu.Unlock()
		jCompEnv, jCompErr := svc.CompileJavaSnippet(ctx, app.AdminActor(), siteJakarta.ID, app.JavaSnippetCompileInput{
			Template:    "body",
			Imports:     []string{"jakarta.servlet.ServletContext"},
			Body:        `return ServletContext.class.getName();`,
			Parent:      &javaexec.ParentSpec{Kind: "tccl"},
			ParentJarID: "stale_ignored_jar",
		})
		if jCompErr != nil || jCompEnv == nil || jCompEnv.Status != "ok" {
			t.Fatalf("CompileJavaSnippet(cold Jakarta site) failed: env=%+v err=%v", jCompEnv, jCompErr)
		}
		mu.Lock()
		probesAfter := probeCount
		mu.Unlock()
		if probesAfter <= probesBefore {
			t.Fatalf("expected CompileJavaSnippet on cold site to run best-effort probe (%d -> %d)", probesBefore, probesAfter)
		}

		// Verify cold-site Jakarta detection in RunJavaSnippet on another fresh site with Capabilities == nil!
		siteJakartaRun, err := svc.CreateSite(ctx, app.CreateSiteInput{
			Name:             "Java-Cold-Jakarta-Run",
			Runtime:          "java",
			Endpoint:         nnepSrv.HTTPServer.URL,
			PSKHex:           hex.EncodeToString(psk),
			TrafficProfileID: "nnep-http-raw-v1",
		})
		if err != nil {
			t.Fatalf("CreateSite(jakarta-run): %v", err)
		}
		mu.Lock()
		probesBeforeRun := probeCount
		mu.Unlock()
		jRunEnv, jRunErr := svc.RunJavaSnippet(ctx, app.AdminActor(), siteJakartaRun.ID, app.JavaSnippetRunInput{
			Template: "body",
			Imports:  []string{"jakarta.servlet.ServletContext"},
			Body:     `return ServletContext.class.getName();`,
		})
		if jRunErr != nil || jRunEnv == nil || jRunEnv.Status != "ok" {
			t.Fatalf("RunJavaSnippet(cold Jakarta site) failed: env=%+v err=%v", jRunEnv, jRunErr)
		}
		mu.Lock()
		probesAfterRun := probeCount
		mu.Unlock()
		if probesAfterRun <= probesBeforeRun {
			t.Fatalf("expected RunJavaSnippet on cold site to probe Jakarta (%d -> %d)", probesBeforeRun, probesAfterRun)
		}

		// Verify all seeded built-in scripted plugin recipes compile cleanly with ECJ.
		for _, recipe := range seeded {
			rcEnv, rcErr := svc.CompileJavaSnippet(ctx, app.AdminActor(), site.ID, app.JavaSnippetCompileInput{
				Template: "auto",
				Source:   recipe.Source,
			})
			if rcErr != nil || rcEnv == nil || rcEnv.Status != "ok" {
				t.Fatalf("seeded recipe %s failed to compile: env=%+v err=%v", recipe.ID, rcEnv, rcErr)
			}
		}
	}
}

func TestDatabasePoolLocatorAllowedRootsDistinction(t *testing.T) {
	ctx := t.Context()
	wsDir := evalRealTempDir(t)
	svc, err := app.Open(app.Options{WorkspaceDir: wsDir})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	defer func() { _ = svc.Close() }()

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{
		Name:    "Java-PoolLocator-AllowedRoots",
		Runtime: "java",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}

	rootBase := evalRealTempDir(t)
	allowedRoot := filepath.Join(rootBase, "allowed")
	outsideRoot := filepath.Join(rootBase, "outside")
	if err := os.MkdirAll(allowedRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outsideRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	allowed := []string{allowedRoot}

	cases := []struct {
		name           string
		engine         string
		jdbcURL        string
		wantDeniedRoot bool
	}{
		{
			name:           "network_mysql_pool_url_allowed",
			engine:         dbmanager.EngineMySQL,
			jdbcURL:        "jdbc:mysql://10.0.0.5:3306/appdb",
			wantDeniedRoot: false,
		},
		{
			name:           "network_generic_postgresql_pool_url_allowed",
			engine:         dbmanager.EngineGeneric,
			jdbcURL:        "jdbc:postgresql://10.0.0.5:5432/appdb",
			wantDeniedRoot: false,
		},
		{
			name:           "file_h2_outside_allowed_roots_denied",
			engine:         dbmanager.EngineGeneric,
			jdbcURL:        "jdbc:h2:file:" + filepath.Join(outsideRoot, "app"),
			wantDeniedRoot: true,
		},
		{
			name:           "file_h2_inside_allowed_roots_allowed",
			engine:         dbmanager.EngineGeneric,
			jdbcURL:        "jdbc:h2:file:" + filepath.Join(allowedRoot, "app"),
			wantDeniedRoot: false,
		},
		{
			name:           "file_sqlite_outside_allowed_roots_denied",
			engine:         dbmanager.EngineGeneric,
			jdbcURL:        "jdbc:sqlite:" + filepath.Join(outsideRoot, "app.db"),
			wantDeniedRoot: true,
		},
		{
			name:           "h2_mem_init_runscript_outside_denied",
			engine:         dbmanager.EngineGeneric,
			jdbcURL:        "jdbc:h2:mem:test;INIT=RUNSCRIPT FROM '/etc/passwd'",
			wantDeniedRoot: true,
		},
		{
			name:           "h2_mem_init_escaped_semicolon_runscript_outside_denied",
			engine:         dbmanager.EngineGeneric,
			jdbcURL:        "jdbc:h2:mem:test;INIT=CREATE TABLE t(id INT)\\;RUNSCRIPT FROM '/etc/passwd'",
			wantDeniedRoot: true,
		},
		{
			name:           "h2_mem_init_create_table_allowed",
			engine:         dbmanager.EngineGeneric,
			jdbcURL:        "jdbc:h2:mem:test;INIT=CREATE TABLE t(id INT)",
			wantDeniedRoot: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conn, err := svc.CreateDatabaseConnection(ctx, app.AdminActor(), site.ID, dbmanager.ConnectionConfig{
				Name:   tc.name,
				Engine: tc.engine,
				Java: &dbmanager.JavaConnectionOptions{
					BorrowFromPool: true,
					PoolLocator: &dbmanager.PoolLocator{
						BeanName: "dataSource",
						JDBCURL:  tc.jdbcURL,
					},
				},
			})
			if err != nil {
				t.Fatalf("CreateDatabaseConnection: %v", err)
			}
			_, qErr := svc.MCPQueryDatabase(ctx, app.AdminActor(), site.ID, conn.ID, dbmanager.QueryRequest{
				SQL: "SELECT 1",
			}, allowed)
			if qErr == nil {
				t.Fatal("expected error without remote site endpoint, got nil")
			}
			dbErr, isDBErr := errors.AsType[*dbmanager.Error](qErr)
			gotDeniedRoot := isDBErr && dbErr.Code == dbmanager.CodePathOutsideAllowedRoots
			if gotDeniedRoot != tc.wantDeniedRoot {
				t.Fatalf("MCPQueryDatabase(%s) err = %v (deniedRoot=%v), want deniedRoot=%v", tc.jdbcURL, qErr, gotDeniedRoot, tc.wantDeniedRoot)
			}
		})
	}
}
