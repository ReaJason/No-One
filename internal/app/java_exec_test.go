package app_test

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/comm/ntlv"
	"noone/internal/javaexec"
	"noone/internal/javagen"
	"noone/internal/store"
)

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

	ctx, cancel := context.WithCancel(context.Background())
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

	psk := bytes.Repeat([]byte{0x42}, 32)
	endpoint := startRealJavaNNEPServer(t, jdk17, psk)

	svc, err := app.Open(app.Options{WorkspaceDir: t.TempDir()})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	ctx := context.Background()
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

	psk := bytes.Repeat([]byte{0x5a}, 32)
	endpoint := startRealJavaNNEPServer(t, jdk17, psk)

	svc, err := app.Open(app.Options{WorkspaceDir: t.TempDir()})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	ctx := context.Background()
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
	jarPath := filepath.Join(t.TempDir(), "mathutil.jar")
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
	// Host unload rotates host_id -> old jar_id returns handle_not_found
	oldHostID := truncEnv.HostID
	if _, uerr := svc.UnloadSitePlugin(ctx, app.AdminActor(), site.ID, assets.PluginIDBytecodeLoader); uerr != nil {
		t.Fatalf("UnloadSitePlugin(java.bytecode) failed: %v", uerr)
	}
	newProbeEnv, err := svc.ProbeJavaCodeExec(ctx, app.AdminActor(), site.ID, "")
	if err != nil || newProbeEnv == nil || newProbeEnv.Status != "ok" {
		t.Fatalf("ProbeJavaCodeExec after host unload failed: env=%+v err=%v", newProbeEnv, err)
	}
	if oldHostID != "" && newProbeEnv.HostID == oldHostID {
		t.Fatalf("expected host_id rotation after host unload, still %q", newProbeEnv.HostID)
	}
	staleEnv, err := svc.InvokeJavaJAR(ctx, app.AdminActor(), site.ID, app.JavaJARInvokeInput{
		JarID: resJarID, ClassName: "BigOut", Method: "emit",
	})
	if err != nil || staleEnv == nil || staleEnv.Status != "error" || staleEnv.ErrorCode != "handle_not_found" {
		t.Fatalf("expected handle_not_found for stale jar_id after host rotation: env=%+v err=%v", staleEnv, err)
	}

	// ==================== Phase 3: java.jna & tools bridge ====================
	jnaStageDir := filepath.Join(t.TempDir(), "jna-stage")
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
	if !strings.Contains(javaExecMapString(nativeProbeMap, "stdout"), "NNHP_OK") {
		t.Fatalf("ProbeNativeLoader stdout missing NNHP_OK: %+v", nativeProbeMap)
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
	mcpSandboxDir := filepath.Join(t.TempDir(), "mcp-sandbox")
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
	if !strings.HasPrefix(mcpExtractDir, mcpSandboxDir) {
		t.Fatalf("MCP JNA extract_dir %q escaped allowed_roots %q", mcpExtractDir, mcpSandboxDir)
	}
	_, _ = svc.ManageJavaJNATool(ctx, mcpActor, site.ID, app.JavaJNARuntimeInput{Action: "uninstall", Force: true})

	nonexistentRoot := filepath.Join(t.TempDir(), "no-such-root")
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

	ctx := context.Background()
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
	if err != nil || probeEnv == nil || probeEnv.Status != "ok" || !strings.Contains(javaExecMapString(javaExecDataMap(t, probeEnv), "stdout"), "NNHP_OK") {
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
