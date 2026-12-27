package integration_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/cmdexec"
	"noone/internal/comm/envelope"
	"noone/internal/comm/ntlv"
	"noone/internal/comm/session"
	"noone/internal/javacontainer"
	"noone/internal/javaexec"
	"noone/internal/javainspector"
	"noone/internal/opsec"
)

type localJavaNNEPTarget struct {
	endpoint     string
	agentJarPath string
	workDir      string
	cmd          *exec.Cmd
	logs         *syncBytesBuffer
}

type syncBytesBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBytesBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBytesBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type localJavaTargetOptions struct {
	javaHome       string
	jvmArgs        []string
	env            map[string]string
	extraClasspath []string
}

func resolveJavaBinaryName(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

func detectJavaMajorVersion(javaBin string) int {
	out, err := exec.Command(javaBin, "-version").CombinedOutput()
	if err != nil {
		return 0
	}
	text := string(out)
	for line := range strings.SplitSeq(text, "\n") {
		_, rest, ok := strings.Cut(line, `"`)
		if !ok {
			continue
		}
		ver, _, ok := strings.Cut(rest, `"`)
		if !ok || ver == "" {
			continue
		}
		if strings.HasPrefix(ver, "1.") {
			parts := strings.Split(ver, ".")
			if len(parts) >= 2 {
				if n, err := strconv.Atoi(parts[1]); err == nil {
					return n
				}
			}
		}
		head := ver
		for i := 0; i < len(head); i++ {
			if head[i] < '0' || head[i] > '9' {
				head = head[:i]
				break
			}
		}
		if n, err := strconv.Atoi(head); err == nil {
			return n
		}
	}
	return 0
}

func hasJDKBinaries(home string) bool {
	if strings.TrimSpace(home) == "" {
		return false
	}
	_, errJava := os.Stat(filepath.Join(home, "bin", resolveJavaBinaryName("java")))
	_, errJavac := os.Stat(filepath.Join(home, "bin", resolveJavaBinaryName("javac")))
	return errJava == nil && errJavac == nil
}

func resolvePrimaryJDKHome(t *testing.T) (string, int) {
	t.Helper()
	var candidates []string
	if v := strings.TrimSpace(os.Getenv("NOONE_TEST_JAVA_HOME")); v != "" {
		candidates = append(candidates, v)
	}
	if v := strings.TrimSpace(os.Getenv("JAVA_HOME")); v != "" {
		candidates = append(candidates, v)
	}
	if p, err := exec.LookPath(resolveJavaBinaryName("javac")); err == nil {
		if resolved, rerr := filepath.EvalSymlinks(p); rerr == nil {
			p = resolved
		}
		candidates = append(candidates, filepath.Dir(filepath.Dir(p)))
	}
	if homeDir, err := os.UserHomeDir(); err == nil {
		for _, pat := range []string{"temurin-17*", "17*", "temurin-21*", "temurin-26*"} {
			matches, _ := filepath.Glob(filepath.Join(homeDir, ".local", "share", "mise", "installs", "java", pat))
			candidates = append(candidates, matches...)
		}
	}
	if runtime.GOOS == "darwin" {
		if out, err := exec.Command("/usr/libexec/java_home", "-v", "17+", "--failfast").Output(); err == nil {
			candidates = append(candidates, strings.TrimSpace(string(out)))
		}
	}
	seen := make(map[string]bool)
	for _, dir := range candidates {
		if dir == "" || seen[dir] {
			continue
		}
		seen[dir] = true
		if !hasJDKBinaries(dir) {
			continue
		}
		major := detectJavaMajorVersion(filepath.Join(dir, "bin", resolveJavaBinaryName("java")))
		if major >= 8 {
			return dir, major
		}
	}
	t.Skip("javac/java JDK not found in PATH or JAVA_HOME")
	return "", 0
}

func discoverJDK22PlusHome() (string, int) {
	var candidates []string
	if v := strings.TrimSpace(os.Getenv("NOONE_TEST_JDK22_HOME")); v != "" {
		candidates = append(candidates, v)
	}
	if v := strings.TrimSpace(os.Getenv("JAVA_HOME")); v != "" {
		candidates = append(candidates, v)
	}
	if p, err := exec.LookPath(resolveJavaBinaryName("java")); err == nil {
		if resolved, rerr := filepath.EvalSymlinks(p); rerr == nil {
			p = resolved
		}
		candidates = append(candidates, filepath.Dir(filepath.Dir(p)))
	}
	if homeDir, err := os.UserHomeDir(); err == nil {
		for _, pat := range []string{"temurin-26*", "temurin-25*", "temurin-24*", "temurin-23*", "temurin-22*", "26*", "25*", "24*", "22*"} {
			matches, _ := filepath.Glob(filepath.Join(homeDir, ".local", "share", "mise", "installs", "java", pat))
			candidates = append(candidates, matches...)
		}
	}
	if runtime.GOOS == "darwin" {
		if out, err := exec.Command("/usr/libexec/java_home", "-v", "22+", "--failfast").Output(); err == nil {
			candidates = append(candidates, strings.TrimSpace(string(out)))
		}
	}
	seen := make(map[string]bool)
	for _, dir := range candidates {
		if dir == "" || seen[dir] {
			continue
		}
		seen[dir] = true
		if !hasJDKBinaries(dir) {
			continue
		}
		major := detectJavaMajorVersion(filepath.Join(dir, "bin", resolveJavaBinaryName("java")))
		if major >= 22 {
			return dir, major
		}
	}
	return "", 0
}

func compileJavaSourcesToDir(t *testing.T, javacBin, outDir, release string, sources map[string]string) {
	t.Helper()
	srcRoot := t.TempDir()
	var files []string
	for relPath, content := range sources {
		full := filepath.Join(srcRoot, filepath.FromSlash(relPath))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		files = append(files, full)
	}
	var args []string
	if release != "" {
		args = append(args, "--release", release)
	}
	args = append(args, "-cp", outDir, "-d", outDir)
	args = append(args, files...)
	cmd := exec.Command(javacBin, args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("javac failed: %v\n%s", err, string(out))
	}
}

func compileSingleJavaClass(t *testing.T, javacBin, fqcn, source string) []byte {
	t.Helper()
	outDir := t.TempDir()
	relPath := strings.ReplaceAll(fqcn, ".", "/") + ".java"
	compileJavaSourcesToDir(t, javacBin, outDir, "8", map[string]string{relPath: source})
	raw, err := os.ReadFile(filepath.Join(outDir, strings.ReplaceAll(fqcn, ".", "/")+".class"))
	if err != nil {
		t.Fatalf("read compiled class %s: %v", fqcn, err)
	}
	return raw
}

func buildTestTransformerAgentJAR(t *testing.T, javacBin, outDir string) string {
	t.Helper()
	agentClsDir := t.TempDir()
	compileJavaSourcesToDir(t, javacBin, agentClsDir, "8", map[string]string{
		"IntegrationTestTransformer.java": `
import java.lang.instrument.ClassFileTransformer;
import java.security.ProtectionDomain;
public class IntegrationTestTransformer implements ClassFileTransformer {
    public byte[] transform(ClassLoader l, String name, Class<?> c, ProtectionDomain pd, byte[] b) {
        return null;
    }
}
`,
		"IntegrationTestTransformerAgent.java": `
import java.lang.instrument.Instrumentation;
public class IntegrationTestTransformerAgent {
    public static volatile Instrumentation INST;
    public static void premain(String args, Instrumentation inst) {
        INST = inst;
        inst.addTransformer(new IntegrationTestTransformer(), true);
    }
    public static void agentmain(String args, Instrumentation inst) {
        INST = inst;
        inst.addTransformer(new IntegrationTestTransformer(), true);
    }
}
`,
	})
	trBytes, err := os.ReadFile(filepath.Join(agentClsDir, "IntegrationTestTransformer.class"))
	if err != nil {
		t.Fatal(err)
	}
	agBytes, err := os.ReadFile(filepath.Join(agentClsDir, "IntegrationTestTransformerAgent.class"))
	if err != nil {
		t.Fatal(err)
	}
	manifest := "Manifest-Version: 1.0\r\n" +
		"Premain-Class: IntegrationTestTransformerAgent\r\n" +
		"Agent-Class: IntegrationTestTransformerAgent\r\n" +
		"Can-Retransform-Classes: true\r\n" +
		"Can-Redefine-Classes: true\r\n\r\n"
	jarBytes := buildInMemoryZip(t, map[string][]byte{
		"META-INF/MANIFEST.MF":                  []byte(manifest),
		"IntegrationTestTransformer.class":      trBytes,
		"IntegrationTestTransformerAgent.class": agBytes,
	})
	jarPath := filepath.Join(outDir, "integration-transformer-agent.jar")
	if err := os.WriteFile(jarPath, jarBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	return jarPath
}

func startLocalJavaNNEPTarget(t *testing.T, psk []byte, opts localJavaTargetOptions) *localJavaNNEPTarget {
	t.Helper()
	javacBin := filepath.Join(opts.javaHome, "bin", resolveJavaBinaryName("javac"))
	javaBin := filepath.Join(opts.javaHome, "bin", resolveJavaBinaryName("java"))
	connClass := filepath.Join(repoRoot(t), "internal", "assets", "dist", "NoOneConnector_j8.class")
	if _, err := os.Stat(connClass); err != nil {
		t.Fatalf("missing %s: %v", connClass, err)
	}

	workDir := canonicalTempDir(t)
	agentJarPath := buildTestTransformerAgentJAR(t, javacBin, workDir)

	compileJavaSourcesToDir(t, javacBin, workDir, "", map[string]string{
		"HotTarget.java": `
public class HotTarget {
    public static String version() {
        return "v1";
    }
}
`,
		"org/springframework/web/context/ContextLoader.java": `
package org.springframework.web.context;
import java.util.*;

public class ContextLoader {
    public static Object currentContext;

    public static class AppPropSource {
        private final String name;
        private final Map<String, String> values;
        public AppPropSource(String name, Map<String, String> values) {
            this.name = name;
            this.values = values;
        }
        public String getName() { return name; }
        public String[] getPropertyNames() { return values.keySet().toArray(new String[0]); }
        public Object getProperty(String key) { return values.get(key); }
        public Object getSource() { return values; }
    }

    public static class AppEnv {
        private final List<Object> sources;
        public AppEnv(List<Object> sources) { this.sources = sources; }
        public Iterable<Object> getPropertySources() { return sources; }
    }

    public static class AppContext {
        private final AppEnv env;
        public AppContext(AppEnv env) { this.env = env; }
        public Object getEnvironment() { return env; }
        public String getId() { return "integration-spring-ctx"; }
        public String[] getBeanDefinitionNames() { return new String[0]; }
    }

    public static void initFromSystem() {
        Map<String, String> props = new LinkedHashMap<String, String>();
        String dbPass = System.getProperty("db.password");
        if (dbPass != null) {
            props.put("db.password", dbPass);
        }
        List<Object> list = new ArrayList<Object>();
        list.add(new AppPropSource("application.properties", props));
        currentContext = new AppContext(new AppEnv(list));
    }
}
`,
		"LocalJavaNNEPServer.java": `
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
import java.util.LinkedHashMap;
import java.util.Map;
import org.springframework.web.context.ContextLoader;

public class LocalJavaNNEPServer extends ClassLoader {
    public static final Map<String, Object> INSPECT_MARKER = new LinkedHashMap<String, Object>();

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

    private Class<?> loadConn(byte[] bytes) {
        return defineClass(null, bytes, 0, bytes.length);
    }

    public static void main(String[] args) throws Exception {
        INSPECT_MARKER.put("marker", "java-inspector-object-ok");
        Class.forName("HotTarget");
        ContextLoader.initFromSystem();

        byte[] connBytes = readFile(args[0]);
        byte[] psk = hexDecode(args[1]);
        Class<?> cls = new LocalJavaNNEPServer().loadConn(connBytes);
        Constructor<?> ctor = cls.getConstructor(new Class<?>[]{byte[].class});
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
`,
	})

	cpEntries := append([]string{workDir}, opts.extraClasspath...)
	cp := strings.Join(cpEntries, string(os.PathListSeparator))

	var cmdArgs []string
	cmdArgs = append(cmdArgs, opts.jvmArgs...)
	cmdArgs = append(cmdArgs, "-cp", cp, "LocalJavaNNEPServer", connClass, hex.EncodeToString(psk))

	cmd := exec.Command(javaBin, cmdArgs...)
	if len(opts.env) > 0 {
		envList := append([]string(nil), os.Environ()...)
		for k, v := range opts.env {
			envList = append(envList, k+"="+v)
		}
		cmd.Env = envList
	}

	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	logs := &syncBytesBuffer{}
	cmd.Stderr = logs

	if err := cmd.Start(); err != nil {
		t.Fatalf("start local Java NNEP target: %v", err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
		}
	})

	readyCh := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		scanner := bufio.NewScanner(stdoutPipe)
		for scanner.Scan() {
			line := scanner.Text()
			_, _ = logs.Write([]byte(line + "\n"))
			if port, ok := strings.CutPrefix(strings.TrimSpace(line), "READY:"); ok {
				select {
				case readyCh <- port:
				default:
				}
			}
		}
		if err := scanner.Err(); err != nil {
			select {
			case errCh <- err:
			default:
			}
		}
	}()

	var port string
	select {
	case port = <-readyCh:
	case serr := <-errCh:
		t.Fatalf("Java NNEP target stdout error: %v\n%s", serr, logs.String())
	case <-time.After(15 * time.Second):
		t.Fatalf("Java NNEP target timed out waiting for READY\n%s", logs.String())
	}

	return &localJavaNNEPTarget{
		endpoint:     "http://127.0.0.1:" + port + "/nnep",
		agentJarPath: agentJarPath,
		workDir:      workDir,
		cmd:          cmd,
		logs:         logs,
	}
}

type localRedisFixture struct {
	port     int
	password string
	mu       sync.Mutex
	kv       map[string]string
	ln       net.Listener
}

func startLocalRedisFixture(t *testing.T, password string) *localRedisFixture {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen local Redis fixture: %v", err)
	}
	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("unexpected listener addr %T", ln.Addr())
	}
	srv := &localRedisFixture{
		port:     tcpAddr.Port,
		password: password,
		kv: map[string]string{
			"seed:secret": "PlainRedisSeedValue321",
		},
		ln: ln,
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go srv.serveConn(conn)
		}
	}()
	return srv
}

func (s *localRedisFixture) serveConn(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	r := bufio.NewReader(conn)
	authed := s.password == ""
	selectedDB := 0
	for {
		args, err := readLocalRESP2Array(r)
		if err != nil || len(args) == 0 {
			return
		}
		cmd := strings.ToUpper(args[0])
		if cmd == "AUTH" {
			ok := (len(args) == 2 && args[1] == s.password) || (len(args) == 3 && args[2] == s.password)
			if ok {
				authed = true
				_, _ = io.WriteString(conn, "+OK\r\n")
			} else {
				_, _ = io.WriteString(conn, "-WRONGPASS invalid password\r\n")
			}
			continue
		}
		if !authed {
			_, _ = io.WriteString(conn, "-NOAUTH Authentication required.\r\n")
			continue
		}
		switch cmd {
		case "SELECT":
			if len(args) >= 2 {
				selectedDB, _ = strconv.Atoi(args[1])
			}
			_, _ = io.WriteString(conn, "+OK\r\n")
		case "PING":
			if len(args) >= 2 {
				_, _ = io.WriteString(conn, formatRESP2Bulk(args[1]))
			} else {
				_, _ = io.WriteString(conn, "+PONG\r\n")
			}
		case "INFO":
			info := fmt.Sprintf("# Server\r\nredis_version:7.2.4\r\ntcp_port:%d\r\nselected_db:%d\r\n", s.port, selectedDB)
			_, _ = io.WriteString(conn, formatRESP2Bulk(info))
		case "GET":
			if len(args) < 2 {
				_, _ = io.WriteString(conn, "-ERR wrong number of arguments\r\n")
				continue
			}
			s.mu.Lock()
			v, ok := s.kv[args[1]]
			s.mu.Unlock()
			if !ok {
				_, _ = io.WriteString(conn, "$-1\r\n")
			} else {
				_, _ = io.WriteString(conn, formatRESP2Bulk(v))
			}
		case "SET":
			if len(args) < 3 {
				_, _ = io.WriteString(conn, "-ERR wrong number of arguments\r\n")
				continue
			}
			s.mu.Lock()
			s.kv[args[1]] = args[2]
			s.mu.Unlock()
			_, _ = io.WriteString(conn, "+OK\r\n")
		default:
			_, _ = io.WriteString(conn, "-ERR unsupported command "+cmd+"\r\n")
		}
	}
}

func formatRESP2Bulk(v string) string {
	return fmt.Sprintf("$%d\r\n%s\r\n", len(v), v)
}

func readLocalRESP2Array(r *bufio.Reader) ([]string, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	line = strings.TrimRight(line, "\r\n")
	if line == "" || line[0] != '*' {
		return nil, fmt.Errorf("unexpected RESP2 line %q", line)
	}
	count, err := strconv.Atoi(line[1:])
	if err != nil || count < 0 {
		return nil, fmt.Errorf("invalid RESP2 array length %q", line)
	}
	args := make([]string, 0, count)
	for range count {
		hdr, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		hdr = strings.TrimRight(hdr, "\r\n")
		if hdr == "" || hdr[0] != '$' {
			return nil, fmt.Errorf("unexpected RESP2 bulk header %q", hdr)
		}
		n, err := strconv.Atoi(hdr[1:])
		if err != nil || n < 0 {
			return nil, fmt.Errorf("invalid RESP2 bulk length %q", hdr)
		}
		buf := make([]byte, n+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		args = append(args, string(buf[:n]))
	}
	return args, nil
}

func javaIntegrationLibcName() string {
	switch runtime.GOOS {
	case "darwin":
		return "libSystem.B.dylib"
	case "windows":
		return "msvcrt"
	default:
		return "c"
	}
}

func TestJavaCodeExecAndRuntimePluginsIntegration(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping real-JVM java code exec integration in short mode")
	}
	hostOS, hostArch, hostBits := integrationNativeTriple(t)
	jdkHome, jdkMajor := resolvePrimaryJDKHome(t)
	requireJavaGenRuntime(t)

	ctx := context.Background()
	psk := bytes.Repeat([]byte{0x6a}, 32)
	target := startLocalJavaNNEPTarget(t, psk, localJavaTargetOptions{
		javaHome: jdkHome,
		jvmArgs: []string{
			"-Ddb.password=PlainJavaSysPropSecret123",
			"-Daws.secretKey=PlainJavaSysPropSecret123",
			"-Djdk.attach.allowAttachSelf=true",
		},
		env: map[string]string{
			"AWS_SECRET_ACCESS_KEY": "PlainJavaEnvSecret456",
		},
	})

	env := newTestEnv(t)
	actor := app.AdminActor()
	site, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
		Name:             "Int-Java-CodeExec",
		Runtime:          "java",
		Endpoint:         target.endpoint,
		PSKHex:           hex.EncodeToString(psk),
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	if _, err := env.svc.ConnectSite(ctx, actor, site.ID); err != nil {
		t.Fatalf("ConnectSite: %v\n%s", err, target.logs.String())
	}

	javacBin := filepath.Join(jdkHome, "bin", resolveJavaBinaryName("javac"))

	// 1. java.code_exec.host
	t.Run("code_exec_host_probe", func(t *testing.T) {
		probeEnv, err := env.svc.ProbeJavaCodeExec(ctx, actor, site.ID, "")
		if err != nil || probeEnv == nil || probeEnv.Status != "ok" {
			t.Fatalf("ProbeJavaCodeExec failed: env=%+v err=%v", probeEnv, err)
		}
		probeData, ok := probeEnv.Data.(app.JavaExecProbeData)
		if !ok {
			t.Fatalf("unexpected ProbeJavaCodeExec data type %T", probeEnv.Data)
		}
		if probeData.HostID == "" || probeData.JavaVersion == "" || probeData.PID == "" || probeData.ClassMajor < 52 {
			t.Fatalf("unexpected JVM metadata in ProbeJavaCodeExec: %+v", probeData)
		}
		if !probeData.HelperAvailable {
			t.Fatalf("expected helper_available=true on %s/%s, got %+v", hostOS, hostArch, probeData)
		}
		if probeData.JNAStatus != "not_installed" {
			t.Fatalf("expected initial jna_status=not_installed, got %q", probeData.JNAStatus)
		}

		status, _, body := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/java-exec/probe", env.token, map[string]any{})
		if status != http.StatusOK {
			t.Fatalf("POST java-exec/probe status=%d body=%s", status, string(body))
		}
		var webResp struct {
			Status string                `json:"status"`
			Data   app.JavaExecProbeData `json:"data"`
		}
		if err := json.Unmarshal(body, &webResp); err != nil {
			t.Fatalf("decode WebAPI probe response: %v", err)
		}
		if webResp.Status != "ok" || webResp.Data.HostID != probeData.HostID || !webResp.Data.HelperAvailable || webResp.Data.JNAStatus != "not_installed" {
			t.Fatalf("WebAPI probe mismatch: %+v", webResp)
		}
	})

	// 2. java.code_exec.snippet.runner + java.bytecode + java_scripted_plugins
	t.Run("snippet_bytecode_and_scripted_plugins", func(t *testing.T) {
		compEnv, err := env.svc.CompileJavaSnippet(ctx, actor, site.ID, app.JavaSnippetCompileInput{
			Template:  "class",
			ClassName: "IntCompiledHelper",
			Source: `public class IntCompiledHelper {
    public static String greet(String arg) {
        System.out.println("bytecode-stdout:" + arg);
        return "bytecode-ok:" + arg;
    }
}`,
		})
		if err != nil || compEnv == nil || compEnv.Status != "ok" {
			t.Fatalf("CompileJavaSnippet failed: env=%+v err=%v", compEnv, err)
		}
		compData, ok := compEnv.Data.(*app.JavaSnippetCompileData)
		if !ok || compData == nil || compData.ArtifactID == "" || compData.ClassCount != 1 || len(compData.Classes) != 1 {
			t.Fatalf("unexpected CompileJavaSnippet data: %#v", compEnv.Data)
		}

		artStatus, _, artBytes := getJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/java-exec/artifacts/"+compData.ArtifactID, env.token)
		if artStatus != http.StatusOK || len(artBytes) < 8 || binary.BigEndian.Uint32(artBytes[0:4]) != 0xCAFEBABE {
			t.Fatalf("GET java-exec artifact invalid: status=%d len=%d", artStatus, len(artBytes))
		}

		// Single-class snippet with stdout, stderr, args, and params map.
		runEnv, err := env.svc.RunJavaSnippet(ctx, actor, site.ID, app.JavaSnippetRunInput{
			Template: "body",
			Args:     []string{"arg-alpha"},
			Params:   map[string]string{"token": "plain-param-99"},
			Body: `System.out.println("snip-out:" + args[0]);
System.err.println("snip-err:" + params.get("token"));
return "snip-ret:" + params.get("token");`,
		})
		if err != nil || runEnv == nil || runEnv.Status != "ok" {
			t.Fatalf("RunJavaSnippet(body) failed: env=%+v err=%v", runEnv, err)
		}
		runData, ok := runEnv.Data.(app.JavaSnippetRunData)
		if !ok || runData.Result != "snip-ret:plain-param-99" || !strings.Contains(runData.Stdout, "snip-out:arg-alpha") || !strings.Contains(runData.Stderr, "snip-err:plain-param-99") {
			t.Fatalf("RunJavaSnippet(body) mismatch: %+v", runData)
		}

		// Multi-class snippet (auto-JAR / packed multi-class execution mode).
		multiEnv, err := env.svc.RunJavaSnippet(ctx, actor, site.ID, app.JavaSnippetRunInput{
			Template:  "class",
			ClassName: "MultiAutoJarRunner",
			Method:    "run",
			Source: `public class MultiAutoJarRunner {
    static class InnerFormatter {
        static String format(String s) {
            return "multi-jar:" + s;
        }
    }
    public static String run() {
        System.out.println("multi-out-ok");
        return InnerFormatter.format("ok");
    }
}`,
		})
		if err != nil || multiEnv == nil || multiEnv.Status != "ok" {
			t.Fatalf("RunJavaSnippet(multi-class) failed: env=%+v err=%v", multiEnv, err)
		}
		multiData, ok := multiEnv.Data.(app.JavaSnippetRunData)
		if !ok || multiData.Compile.ClassCount < 2 || multiData.Result != "multi-jar:ok" || !strings.Contains(multiData.Stdout, "multi-out-ok") {
			t.Fatalf("RunJavaSnippet(multi-class) mismatch: %+v", multiData)
		}

		// java.bytecode using compiled artifact bytes.
		bcEnv, err := env.svc.RunJavaBytecode(ctx, actor, site.ID, app.JavaBytecodeRunInput{
			ClassBytesB64: base64.StdEncoding.EncodeToString(artBytes),
			ClassName:     "IntCompiledHelper",
			Method:        "greet",
			Args:          "direct-bc",
		})
		if err != nil || bcEnv == nil || bcEnv.Status != "ok" {
			t.Fatalf("RunJavaBytecode failed: env=%+v err=%v", bcEnv, err)
		}
		bcData, ok := bcEnv.Data.(app.JavaBytecodeRunData)
		if !ok || bcData.Result != "bytecode-ok:direct-bc" || !strings.Contains(bcData.Stdout, "bytecode-stdout:direct-bc") {
			t.Fatalf("RunJavaBytecode mismatch: %+v", bcData)
		}

		// java_scripted_plugins: create, verify SQLite persistence, and execute.
		createdPlugin, err := env.svc.CreateJavaScriptedPlugin(ctx, actor, app.JavaScriptedPluginInput{
			Name:        "Integration Echo Plugin",
			Description: "Persisted scripted plugin test",
			Source:      `System.out.println("script-plugin-out:" + params.get("who")); return "script-plugin-ok:" + params.get("who");`,
			ArgsSchema: []app.JavaScriptedPluginArg{
				{Key: "who", Label: "Target", Type: "string", Required: true},
			},
		})
		if err != nil || createdPlugin == nil || createdPlugin.ID == "" {
			t.Fatalf("CreateJavaScriptedPlugin failed: item=%+v err=%v", createdPlugin, err)
		}
		listed, err := env.svc.ListJavaScriptedPlugins(ctx, "Integration Echo")
		if err != nil || len(listed) != 1 || listed[0].ID != createdPlugin.ID {
			t.Fatalf("ListJavaScriptedPlugins persistence mismatch: listed=%+v err=%v", listed, err)
		}
		spRunEnv, err := env.svc.RunJavaScriptedPlugin(ctx, actor, site.ID, createdPlugin.ID, app.JavaScriptedPluginRunInput{
			Params: map[string]string{"who": "sqlite-persisted"},
		})
		if err != nil || spRunEnv == nil || spRunEnv.Status != "ok" {
			t.Fatalf("RunJavaScriptedPlugin failed: env=%+v err=%v", spRunEnv, err)
		}
		spRunData, ok := spRunEnv.Data.(app.JavaSnippetRunData)
		if !ok || spRunData.Result != "script-plugin-ok:sqlite-persisted" || !strings.Contains(spRunData.Stdout, "script-plugin-out:sqlite-persisted") {
			t.Fatalf("RunJavaScriptedPlugin mismatch: %+v", spRunData)
		}
	})

	// 3. java.code_exec.jar.host (small SPI memory JAR + >300 KiB chunked JAR)
	t.Run("jar_host_small_spi_and_chunked", func(t *testing.T) {
		greeterClass := compileSingleJavaClass(t, javacBin, "demo.spi.HelloGreeter", `package demo.spi;
public class HelloGreeter {
    public static String greet(String name) {
        System.out.println("jar-stdout:" + name);
        return "jar-greet:" + name;
    }
}`)
		smallJar := buildInMemoryZip(t, map[string][]byte{
			"demo/spi/HelloGreeter.class":        greeterClass,
			"META-INF/services/demo.spi.Greeter": []byte("demo.spi.HelloGreeter\n"),
		})

		loadEnv, err := env.svc.LoadJavaJAR(ctx, actor, site.ID, app.JavaJARLoadInput{
			Action:      "load_memory",
			JarBytesB64: base64.StdEncoding.EncodeToString(smallJar),
			Label:       "small-spi-jar",
		})
		if err != nil || loadEnv == nil || loadEnv.Status != "ok" {
			t.Fatalf("LoadJavaJAR(small) failed: env=%+v err=%v", loadEnv, err)
		}
		loadData, _ := loadEnv.Data.(map[string]any)
		smallJarID := ntlv.ScalarString(loadData["jar_id"])
		if smallJarID == "" {
			t.Fatalf("LoadJavaJAR(small) missing jar_id: %+v", loadEnv)
		}

		inspEnv, err := env.svc.InspectJavaJAR(ctx, actor, site.ID, app.JavaJARInspectInput{
			Action:           "list_classes",
			JarID:            smallJarID,
			IncludeResources: true,
		})
		if err != nil || inspEnv == nil || inspEnv.Status != "ok" {
			t.Fatalf("InspectJavaJAR(small) failed: env=%+v err=%v", inspEnv, err)
		}
		inspRaw, _ := json.Marshal(inspEnv.Data)
		if !strings.Contains(string(inspRaw), "demo.spi.HelloGreeter") || !strings.Contains(string(inspRaw), "META-INF/services/demo.spi.Greeter") {
			t.Fatalf("InspectJavaJAR(small) missing class or SPI resource: %s", string(inspRaw))
		}

		invEnv, err := env.svc.InvokeJavaJAR(ctx, actor, site.ID, app.JavaJARInvokeInput{
			Action:    "invoke",
			JarID:     smallJarID,
			ClassName: "demo.spi.HelloGreeter",
			Method:    "greet",
			Args:      "spi-world",
		})
		if err != nil || invEnv == nil || invEnv.Status != "ok" {
			t.Fatalf("InvokeJavaJAR(small) failed: env=%+v err=%v", invEnv, err)
		}
		invData, _ := invEnv.Data.(map[string]any)
		if ntlv.ScalarString(invData["result"]) != "jar-greet:spi-world" || !strings.Contains(ntlv.ScalarString(invData["stdout"]), "jar-stdout:spi-world") {
			t.Fatalf("InvokeJavaJAR(small) mismatch: %+v", invData)
		}

		unlEnv, err := env.svc.UnloadJavaJAR(ctx, actor, site.ID, app.JavaJARUnloadInput{JarID: smallJarID})
		if err != nil || unlEnv == nil || unlEnv.Status != "ok" {
			t.Fatalf("UnloadJavaJAR(small) failed: env=%+v err=%v", unlEnv, err)
		}

		// >300 KiB chunked JAR upload (exceeds MaxJARInlineBytes = 256 KiB).
		bigClass := compileSingleJavaClass(t, javacBin, "demo.big.BigWorker", `package demo.big;
public class BigWorker {
    public static String ping(String s) {
        System.out.println("big-jar-out:" + s);
        return "big-jar:" + s;
    }
}`)
		pad := make([]byte, 320*1024)
		_, _ = rand.Read(pad)
		bigJar := buildInMemoryZip(t, map[string][]byte{
			"demo/big/BigWorker.class": bigClass,
			"assets/pad320k.bin":       pad,
		})
		if len(bigJar) <= javaexec.MaxJARInlineBytes {
			t.Fatalf("expected bigJar > %d bytes, got %d", javaexec.MaxJARInlineBytes, len(bigJar))
		}

		bigLoadEnv, err := env.svc.LoadJavaJAR(ctx, actor, site.ID, app.JavaJARLoadInput{
			Action:      "load_memory",
			JarBytesB64: base64.StdEncoding.EncodeToString(bigJar),
			Label:       "chunked-320k-jar",
		})
		if err != nil || bigLoadEnv == nil || bigLoadEnv.Status != "ok" {
			t.Fatalf("LoadJavaJAR(chunked) failed: env=%+v err=%v", bigLoadEnv, err)
		}
		bigLoadData, _ := bigLoadEnv.Data.(map[string]any)
		bigJarID := ntlv.ScalarString(bigLoadData["jar_id"])
		if bigJarID == "" {
			t.Fatalf("LoadJavaJAR(chunked) missing jar_id: %+v", bigLoadEnv)
		}

		bigInvEnv, err := env.svc.InvokeJavaJAR(ctx, actor, site.ID, app.JavaJARInvokeInput{
			Action:    "invoke",
			JarID:     bigJarID,
			ClassName: "demo.big.BigWorker",
			Method:    "ping",
			Args:      "chunked",
		})
		if err != nil || bigInvEnv == nil || bigInvEnv.Status != "ok" {
			t.Fatalf("InvokeJavaJAR(chunked) failed: env=%+v err=%v", bigInvEnv, err)
		}
		bigInvData, _ := bigInvEnv.Data.(map[string]any)
		if ntlv.ScalarString(bigInvData["result"]) != "big-jar:chunked" || !strings.Contains(ntlv.ScalarString(bigInvData["stdout"]), "big-jar-out:chunked") {
			t.Fatalf("InvokeJavaJAR(chunked) mismatch: %+v", bigInvData)
		}
		if _, err := env.svc.UnloadJavaJAR(ctx, actor, site.ID, app.JavaJARUnloadInput{JarID: bigJarID}); err != nil {
			t.Fatalf("UnloadJavaJAR(chunked): %v", err)
		}
	})

	// 4. java.code_exec.jna.adapter
	t.Run("jna_adapter_install_call_and_memory", func(t *testing.T) {
		jnaStage := canonicalTempDir(t)
		instEnv, err := env.svc.ManageJavaJNATool(ctx, actor, site.ID, app.JavaJNARuntimeInput{
			Action:      "install",
			StagingPath: jnaStage,
		})
		if err != nil || instEnv == nil || instEnv.Status != "ok" {
			t.Fatalf("ManageJavaJNATool(install) failed: env=%+v err=%v", instEnv, err)
		}
		instData, _ := instEnv.Data.(map[string]any)
		if ntlv.ScalarString(instData["installed"]) != "1" {
			t.Fatalf("ManageJavaJNATool(install) expected installed=1: %+v", instData)
		}

		libc := javaIntegrationLibcName()
		strlenEnv, err := env.svc.InvokeJavaJNANative(ctx, actor, site.ID, app.JavaJNANativeInput{
			Action:     "call_once",
			Library:    libc,
			Symbol:     "strlen",
			ReturnType: "int64",
			NativeArgs: []app.JavaJNAArgSpec{{Type: "string", Value: "hello"}},
		})
		if err != nil || strlenEnv == nil || strlenEnv.Status != "ok" {
			t.Fatalf("InvokeJavaJNANative(strlen) failed: env=%+v err=%v", strlenEnv, err)
		}
		strlenData, ok := strlenEnv.Data.(app.JavaJNACallOnceData)
		if !ok || fmt.Sprint(strlenData.ReturnValue) != "5" {
			t.Fatalf("InvokeJavaJNANative(strlen) expected 5, got %#v", strlenEnv.Data)
		}

		pidSymbol := "getpid"
		if runtime.GOOS == "windows" {
			pidSymbol = "_getpid"
		}
		pidEnv, err := env.svc.InvokeJavaJNANative(ctx, actor, site.ID, app.JavaJNANativeInput{
			Action:     "call_once",
			Library:    libc,
			Symbol:     pidSymbol,
			ReturnType: "int32",
		})
		if err != nil || pidEnv == nil || pidEnv.Status != "ok" {
			t.Fatalf("InvokeJavaJNANative(%s) failed: env=%+v err=%v", pidSymbol, pidEnv, err)
		}
		pidData, ok := pidEnv.Data.(app.JavaJNACallOnceData)
		pidVal, perr := strconv.ParseInt(fmt.Sprint(pidData.ReturnValue), 10, 64)
		if !ok || perr != nil || pidVal <= 0 {
			t.Fatalf("InvokeJavaJNANative(%s) expected >0, got %#v", pidSymbol, pidEnv.Data)
		}

		allocEnv, err := env.svc.InvokeJavaJNANative(ctx, actor, site.ID, app.JavaJNANativeInput{
			Action: "alloc",
			Size:   64,
		})
		if err != nil || allocEnv == nil || allocEnv.Status != "ok" {
			t.Fatalf("InvokeJavaJNANative(alloc) failed: env=%+v err=%v", allocEnv, err)
		}
		allocData, _ := allocEnv.Data.(map[string]any)
		memID := ntlv.ScalarString(allocData["mem_id"])
		if memID == "" {
			t.Fatalf("InvokeJavaJNANative(alloc) missing mem_id: %+v", allocData)
		}
		if wsEnv, err := env.svc.InvokeJavaJNANative(ctx, actor, site.ID, app.JavaJNANativeInput{
			Action: "write_string",
			MemID:  memID,
			Value:  "jna-roundtrip-ok",
		}); err != nil || wsEnv == nil || wsEnv.Status != "ok" {
			t.Fatalf("InvokeJavaJNANative(write_string) failed: env=%+v err=%v", wsEnv, err)
		}
		rsEnv, err := env.svc.InvokeJavaJNANative(ctx, actor, site.ID, app.JavaJNANativeInput{
			Action: "read_string",
			MemID:  memID,
			Length: 32,
		})
		if err != nil || rsEnv == nil || rsEnv.Status != "ok" {
			t.Fatalf("InvokeJavaJNANative(read_string) failed: env=%+v err=%v", rsEnv, err)
		}
		rsData, _ := rsEnv.Data.(map[string]any)
		if ntlv.ScalarString(rsData["value"]) != "jna-roundtrip-ok" {
			t.Fatalf("InvokeJavaJNANative(read_string) mismatch: %+v", rsData)
		}
		if frEnv, err := env.svc.InvokeJavaJNANative(ctx, actor, site.ID, app.JavaJNANativeInput{
			Action: "free",
			MemID:  memID,
		}); err != nil || frEnv == nil || frEnv.Status != "ok" {
			t.Fatalf("InvokeJavaJNANative(free) failed: env=%+v err=%v", frEnv, err)
		}
	})

	// 5. java.code_exec.ffm.adapter (JDK 17 unsupported diagnostic + JDK 22+ live FFM + cmd.exec backend=ffm)
	t.Run("ffm_adapter_jdk17_and_jdk22plus", func(t *testing.T) {
		if jdkMajor < 22 {
			probeEnv, err := env.svc.ProbeJavaCodeExec(ctx, actor, site.ID, "")
			if err != nil || probeEnv == nil || probeEnv.Status != "ok" {
				t.Fatalf("ProbeJavaCodeExec on JDK %d failed: env=%+v err=%v", jdkMajor, probeEnv, err)
			}
			pd, _ := probeEnv.Data.(app.JavaExecProbeData)
			if pd.FFMSupported || pd.FFMAvailable {
				t.Fatalf("expected FFM unsupported on JDK %d, got %+v", jdkMajor, pd)
			}
			ffmProbe, err := env.svc.ManageJavaJNATool(ctx, actor, site.ID, app.JavaJNARuntimeInput{
				Action:     "bridge_invoke",
				ToolID:     "ffm",
				ToolAction: "probe",
			})
			if err != nil || ffmProbe == nil || ffmProbe.Status != "ok" {
				t.Fatalf("FFM probe on JDK %d failed: env=%+v err=%v", jdkMajor, ffmProbe, err)
			}
			fm, _ := ffmProbe.Data.(map[string]any)
			if ntlv.ScalarString(fm["supported"]) != "0" {
				t.Fatalf("expected FFM probe supported=0 on JDK %d, got %+v", jdkMajor, fm)
			}
			if _, cmdErr := env.svc.ExecCommand(ctx, actor, site.ID, cmdexec.ExecRequest{
				Cmd:     "echo ffm-should-fail",
				Backend: cmdexec.BackendFFM,
			}); cmdErr == nil || !strings.Contains(cmdErr.Error(), "cmd_backend_ffm_unavailable") {
				t.Fatalf("expected cmd_backend_ffm_unavailable on JDK %d, got %v", jdkMajor, cmdErr)
			}
		}

		jdk22Home, jdk22Major := discoverJDK22PlusHome()
		if jdk22Home == "" {
			t.Log("no JDK 22+ installation detected locally; skipping live FFM target check")
			return
		}
		ffmPSK := bytes.Repeat([]byte{0x6b}, 32)
		ffmTarget := startLocalJavaNNEPTarget(t, ffmPSK, localJavaTargetOptions{
			javaHome: jdk22Home,
			jvmArgs:  []string{"--enable-native-access=ALL-UNNAMED"},
		})
		ffmSite, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
			Name:             fmt.Sprintf("Int-Java%d-FFM", jdk22Major),
			Runtime:          "java",
			Endpoint:         ffmTarget.endpoint,
			PSKHex:           hex.EncodeToString(ffmPSK),
			TrafficProfileID: "nnep-http-raw-v1",
		})
		if err != nil {
			t.Fatalf("CreateSite(JDK %d): %v", jdk22Major, err)
		}
		if _, err := env.svc.ConnectSite(ctx, actor, ffmSite.ID); err != nil {
			t.Fatalf("ConnectSite(JDK %d): %v\n%s", jdk22Major, err, ffmTarget.logs.String())
		}

		ffmProbeEnv, err := env.svc.ProbeJavaCodeExec(ctx, actor, ffmSite.ID, "")
		if err != nil || ffmProbeEnv == nil || ffmProbeEnv.Status != "ok" {
			t.Fatalf("ProbeJavaCodeExec(JDK %d) failed: env=%+v err=%v", jdk22Major, ffmProbeEnv, err)
		}
		ffmProbeData, _ := ffmProbeEnv.Data.(app.JavaExecProbeData)
		if !ffmProbeData.FFMSupported || !ffmProbeData.FFMAvailable {
			t.Fatalf("expected FFM supported & available on JDK %d, got %+v", jdk22Major, ffmProbeData)
		}

		acqEnv, err := env.svc.ManageJavaJNATool(ctx, actor, ffmSite.ID, app.JavaJNARuntimeInput{
			Action:     "bridge_acquire",
			ToolID:     "ffm",
			ConsumerID: "integ-ffm-consumer",
		})
		if err != nil || acqEnv == nil || acqEnv.Status != "ok" {
			t.Fatalf("FFM bridge_acquire failed: env=%+v err=%v", acqEnv, err)
		}
		acqData, _ := acqEnv.Data.(map[string]any)
		leaseID := ntlv.ScalarString(acqData["lease_id"])
		if leaseID == "" {
			t.Fatalf("FFM bridge_acquire missing lease_id: %+v", acqData)
		}

		callEnv, err := env.svc.ManageJavaJNATool(ctx, actor, ffmSite.ID, app.JavaJNARuntimeInput{
			Action:     "bridge_invoke",
			ToolID:     "ffm",
			LeaseID:    leaseID,
			ToolAction: "call",
			CallArgs: map[string]any{
				"symbol":      "strlen",
				"return_type": "i64",
				"native_args": []any{map[string]any{"type": "cstr", "value": "ffm-ok"}},
			},
		})
		if err != nil || callEnv == nil || callEnv.Status != "ok" {
			t.Fatalf("FFM bridge_invoke(strlen) failed: env=%+v err=%v", callEnv, err)
		}
		callData, _ := callEnv.Data.(map[string]any)
		gotLen := firstNonEmptyStr(ntlv.ScalarString(callData["result"]), ntlv.ScalarString(callData["return_value"]), ntlv.ScalarString(callData["value"]))
		if gotLen != "6" {
			t.Fatalf("FFM strlen(\"ffm-ok\") = %q, want 6 (data=%+v)", gotLen, callData)
		}

		if relEnv, err := env.svc.ManageJavaJNATool(ctx, actor, ffmSite.ID, app.JavaJNARuntimeInput{
			Action:  "bridge_release",
			ToolID:  "ffm",
			LeaseID: leaseID,
		}); err != nil || relEnv == nil || relEnv.Status != "ok" {
			t.Fatalf("FFM bridge_release failed: env=%+v err=%v", relEnv, err)
		}

		if runtime.GOOS != "windows" {
			ffmCmdResp, err := env.svc.ExecCommand(ctx, actor, ffmSite.ID, cmdexec.ExecRequest{
				Cmd:     "echo ffm-cmd-backend-ok",
				Backend: cmdexec.BackendFFM,
			})
			if err != nil {
				t.Fatalf("ExecCommand(backend=ffm) on JDK %d failed: %v", jdk22Major, err)
			}
			if ffmCmdResp.Backend != cmdexec.BackendFFM || !strings.Contains(ffmCmdResp.Stdout, "ffm-cmd-backend-ok") {
				t.Fatalf("ExecCommand(backend=ffm) mismatch: %+v", ffmCmdResp)
			}
		}
	})

	// 6. java.code_exec.instrument
	t.Run("instrument_bootstrap_jpms_hotswap_and_transformers", func(t *testing.T) {
		stEnv, err := env.svc.InspectJavaInstrumentation(ctx, actor, site.ID, app.JavaInstrumentStatusInput{})
		if err != nil || stEnv == nil || stEnv.Status != "ok" {
			t.Fatalf("InspectJavaInstrumentation(status) failed: env=%+v err=%v", stEnv, err)
		}
		stData, _ := stEnv.Data.(map[string]any)
		if ntlv.ScalarString(stData["control_kind"]) != "none" {
			t.Fatalf("expected initial control_kind=none, got %+v", stData)
		}

		bootEnv, err := env.svc.ManageJavaInstrumentation(ctx, actor, site.ID, app.JavaInstrumentActionInput{
			Action:      "bootstrap",
			Channel:     "attach",
			StagingPath: canonicalTempDir(t),
		})
		if err != nil || bootEnv == nil || bootEnv.Status != "ok" {
			t.Fatalf("ManageJavaInstrumentation(bootstrap) failed: env=%+v err=%v", bootEnv, err)
		}
		bootData, _ := bootEnv.Data.(map[string]any)
		if ntlv.ScalarString(bootData["control_kind"]) != "instrumentation" || ntlv.ScalarString(bootData["has_instrumentation"]) != "1" {
			t.Fatalf("expected instrumentation control after bootstrap, got %+v", bootData)
		}

		jpmsEnv, err := env.svc.ManageJavaInstrumentation(ctx, actor, site.ID, app.JavaInstrumentActionInput{
			Action:  "jpms_open",
			Module:  "java.base",
			Package: "java.lang",
		})
		if err != nil || jpmsEnv == nil || jpmsEnv.Status != "ok" {
			t.Fatalf("ManageJavaInstrumentation(jpms_open) failed: env=%+v err=%v", jpmsEnv, err)
		}
		jpmsData, _ := jpmsEnv.Data.(map[string]any)
		if ntlv.ScalarString(jpmsData["supported"]) != "1" {
			t.Fatalf("expected jpms_open supported=1, got %+v", jpmsData)
		}

		// HotSwap HotTarget from v1 -> v2 (also sets up memory-vs-disk difference for java.inspector tamper_check).
		hotV2 := compileSingleJavaClass(t, javacBin, "HotTarget", `public class HotTarget { public static String version() { return "v2"; } }`)
		hsEnv, err := env.svc.ManageJavaInstrumentation(ctx, actor, site.ID, app.JavaInstrumentActionInput{
			Action:        "hotswap",
			ClassName:     "HotTarget",
			ClassBytesB64: base64.StdEncoding.EncodeToString(hotV2),
		})
		if err != nil || hsEnv == nil || hsEnv.Status != "ok" {
			t.Fatalf("ManageJavaInstrumentation(hotswap) failed: env=%+v err=%v", hsEnv, err)
		}
		v2Run, err := env.svc.RunJavaSnippet(ctx, actor, site.ID, app.JavaSnippetRunInput{
			Template: "body",
			Body:     `return String.valueOf(Class.forName("HotTarget").getMethod("version").invoke(null));`,
		})
		if err != nil || v2Run == nil || v2Run.Status != "ok" {
			t.Fatalf("verify HotTarget v2 failed: env=%+v err=%v", v2Run, err)
		}
		if d, ok := v2Run.Data.(app.JavaSnippetRunData); !ok || d.Result != "v2" {
			t.Fatalf("expected HotTarget.version()==v2 after hotswap, got %#v", v2Run.Data)
		}

		// Spin up a real JVM with -javaagent to verify existing Instrumentation discovery,
		// transformers_list, MergeJavaContainerWithInstrumentTransformers, and transformers_remove.
		agentPSK := bytes.Repeat([]byte{0x6d}, 32)
		agentTarget := startLocalJavaNNEPTarget(t, agentPSK, localJavaTargetOptions{
			javaHome: jdkHome,
			jvmArgs:  []string{"-javaagent:" + target.agentJarPath},
		})
		agentSite, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
			Name:             "Int-Java-Instrument-Agent",
			Runtime:          "java",
			Endpoint:         agentTarget.endpoint,
			PSKHex:           hex.EncodeToString(agentPSK),
			TrafficProfileID: "nnep-http-raw-v1",
		})
		if err != nil {
			t.Fatalf("CreateSite(agent): %v", err)
		}
		if _, err := env.svc.ConnectSite(ctx, actor, agentSite.ID); err != nil {
			t.Fatalf("ConnectSite(agent): %v\n%s", err, agentTarget.logs.String())
		}

		agentStEnv, err := env.svc.InspectJavaInstrumentation(ctx, actor, agentSite.ID, app.JavaInstrumentStatusInput{})
		if err != nil || agentStEnv == nil || agentStEnv.Status != "ok" {
			t.Fatalf("InspectJavaInstrumentation(agent) failed: env=%+v err=%v", agentStEnv, err)
		}
		agentStData, _ := agentStEnv.Data.(map[string]any)
		if ntlv.ScalarString(agentStData["control_kind"]) != "instrumentation" || ntlv.ScalarString(agentStData["has_instrumentation"]) != "1" {
			t.Fatalf("expected existing instrumentation on -javaagent JVM, got %+v", agentStData)
		}

		trListEnv, err := env.svc.ManageJavaInstrumentation(ctx, actor, agentSite.ID, app.JavaInstrumentActionInput{
			Action: "transformers_list",
		})
		if err != nil || trListEnv == nil || trListEnv.Status != "ok" {
			t.Fatalf("ManageJavaInstrumentation(transformers_list) failed: env=%+v err=%v", trListEnv, err)
		}
		trListJSON, _ := json.Marshal(trListEnv.Data)
		if !strings.Contains(string(trListJSON), "IntegrationTestTransformer") {
			t.Fatalf("transformers_list missing IntegrationTestTransformer: %s", string(trListJSON))
		}

		// Verify MergeJavaContainerWithInstrumentTransformers merges live transformers into a container snapshot.
		sessMgr := session.NewManager()
		baseID, err := envelope.DefaultSiteBaseID(agentPSK)
		if err != nil {
			t.Fatalf("DefaultSiteBaseID: %v", err)
		}
		keys, err := envelope.DeriveKeys(agentPSK, baseID)
		if err != nil {
			t.Fatalf("DeriveKeys: %v", err)
		}
		pc, err := sessMgr.RegisterSite(session.SiteSpec{
			SiteID:     agentSite.ID,
			SiteBaseID: baseID,
			PSK:        agentPSK,
			Endpoint:   agentTarget.endpoint,
			Runtime:    "java",
			Timeout:    15 * time.Second,
		})
		if err != nil {
			t.Fatalf("RegisterSite for MergeJavaContainerWithInstrumentTransformers: %v", err)
		}
		merged := env.svc.MergeJavaContainerWithInstrumentTransformers(ctx, agentSite, keys, pc, &javacontainer.SnapshotResponse{
			ContainerType: "agent",
			Components: []javacontainer.ComponentEntry{
				{Type: "agent", ContextPath: "/", Scope: "jvm", Name: "BaseAgent", ClassName: "com.example.BaseAgent"},
			},
		})
		if merged == nil || merged.Summary.AgentCount != 1 || merged.Summary.TransformerCount < 1 {
			t.Fatalf("MergeJavaContainerWithInstrumentTransformers unexpected summary: %+v", merged)
		}

		trRemEnv, err := env.svc.ManageJavaInstrumentation(ctx, actor, agentSite.ID, app.JavaInstrumentActionInput{
			Action:    "transformers_remove",
			ClassName: "IntegrationTestTransformer",
		})
		if err != nil || trRemEnv == nil || trRemEnv.Status != "ok" {
			t.Fatalf("ManageJavaInstrumentation(transformers_remove) failed: env=%+v err=%v", trRemEnv, err)
		}
		trAfterEnv, err := env.svc.ManageJavaInstrumentation(ctx, actor, agentSite.ID, app.JavaInstrumentActionInput{
			Action: "transformers_list",
		})
		if err != nil || trAfterEnv == nil || trAfterEnv.Status != "ok" {
			t.Fatalf("ManageJavaInstrumentation(transformers_list after remove) failed: env=%+v err=%v", trAfterEnv, err)
		}
		trAfterJSON, _ := json.Marshal(trAfterEnv.Data)
		if strings.Contains(string(trAfterJSON), "IntegrationTestTransformer") {
			t.Fatalf("IntegrationTestTransformer still listed after removal: %s", string(trAfterJSON))
		}
	})

	// 7. java.code_exec.secrets (Full-Visibility plaintext harvesting + local TCP RESP2 Redis)
	t.Run("secrets_plaintext_and_redis_roundtrip", func(t *testing.T) {
		const redisPass = "PlainRedisAuthPass654"
		redisSrv := startLocalRedisFixture(t, redisPass)

		secEnv, err := env.svc.HarvestJavaSecrets(ctx, actor, site.ID, app.JavaSecretsScanInput{
			Categories: []string{"env", "cloud_aksk"},
		})
		if err != nil || secEnv == nil || secEnv.Status != "ok" {
			t.Fatalf("HarvestJavaSecrets failed: env=%+v err=%v", secEnv, err)
		}
		secJSON, _ := json.Marshal(secEnv.Data)
		if !strings.Contains(string(secJSON), "PlainJavaSysPropSecret123") {
			t.Fatalf("HarvestJavaSecrets missing verbatim PlainJavaSysPropSecret123: %s", string(secJSON))
		}
		if !strings.Contains(string(secJSON), "PlainJavaEnvSecret456") {
			t.Fatalf("HarvestJavaSecrets missing verbatim PlainJavaEnvSecret456: %s", string(secJSON))
		}

		// Read-only Redis inspection: PING + GET succeed; SET is rejected with read_only_violation.
		pingEnv, err := env.svc.InspectJavaRedis(ctx, actor, site.ID, app.JavaRedisExecInput{
			Host:     "127.0.0.1",
			Port:     redisSrv.port,
			Password: redisPass,
			Command:  "PING",
		})
		if err != nil || pingEnv == nil || pingEnv.Status != "ok" {
			t.Fatalf("InspectJavaRedis(PING) failed: env=%+v err=%v", pingEnv, err)
		}
		if rd, ok := pingEnv.Data.(app.JavaRedisExecData); !ok || rd.ReplyText != "PONG" {
			t.Fatalf("InspectJavaRedis(PING) unexpected reply: %#v", pingEnv.Data)
		}

		getSeedEnv, err := env.svc.InspectJavaRedis(ctx, actor, site.ID, app.JavaRedisExecInput{
			Host:     "127.0.0.1",
			Port:     redisSrv.port,
			Password: redisPass,
			Command:  "GET",
			Args:     []string{"seed:secret"},
		})
		if err != nil || getSeedEnv == nil || getSeedEnv.Status != "ok" {
			t.Fatalf("InspectJavaRedis(GET seed:secret) failed: env=%+v err=%v", getSeedEnv, err)
		}
		if rd, ok := getSeedEnv.Data.(app.JavaRedisExecData); !ok || rd.ReplyText != "PlainRedisSeedValue321" {
			t.Fatalf("InspectJavaRedis(GET seed:secret) unexpected reply: %#v", getSeedEnv.Data)
		}

		if _, roErr := env.svc.InspectJavaRedis(ctx, actor, site.ID, app.JavaRedisExecInput{
			Host:     "127.0.0.1",
			Port:     redisSrv.port,
			Password: redisPass,
			Command:  "SET",
			Args:     []string{"blocked:key", "blocked:val"},
		}); roErr == nil {
			t.Fatal("expected InspectJavaRedis(SET) to fail with read_only_violation")
		} else if code, ok := javaexec.IsErrorCode(roErr); !ok || code != "read_only_violation" {
			t.Fatalf("expected read_only_violation, got %v", roErr)
		}

		roStatus, _, roBody := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/java-exec/redis/read", env.token, map[string]any{
			"host":     "127.0.0.1",
			"port":     redisSrv.port,
			"password": redisPass,
			"command":  "SET",
			"args":     []string{"blocked:web", "v"},
		})
		if roStatus != http.StatusForbidden || !strings.Contains(string(roBody), "read_only_violation") {
			t.Fatalf("WebAPI redis/read(SET) expected 403 read_only_violation, got status=%d body=%s", roStatus, string(roBody))
		}

		// ExecJavaRedis SET then GET round-trip.
		setEnv, err := env.svc.ExecJavaRedis(ctx, actor, site.ID, app.JavaRedisExecInput{
			Host:     "127.0.0.1",
			Port:     redisSrv.port,
			Password: redisPass,
			Command:  "SET",
			Args:     []string{"integ:rt", "PlainRedisWriteValue987"},
		})
		if err != nil || setEnv == nil || setEnv.Status != "ok" {
			t.Fatalf("ExecJavaRedis(SET) failed: env=%+v err=%v", setEnv, err)
		}
		getEnv, err := env.svc.ExecJavaRedis(ctx, actor, site.ID, app.JavaRedisExecInput{
			Host:     "127.0.0.1",
			Port:     redisSrv.port,
			Password: redisPass,
			Command:  "GET",
			Args:     []string{"integ:rt"},
		})
		if err != nil || getEnv == nil || getEnv.Status != "ok" {
			t.Fatalf("ExecJavaRedis(GET) failed: env=%+v err=%v", getEnv, err)
		}
		if rd, ok := getEnv.Data.(app.JavaRedisExecData); !ok || rd.ReplyText != "PlainRedisWriteValue987" {
			t.Fatalf("ExecJavaRedis(GET) mismatch: %#v", getEnv.Data)
		}
	})

	// 8. native.loader.helper
	t.Run("native_loader_helper_isolation_and_validation", func(t *testing.T) {
		stagingDir := canonicalTempDir(t)
		probeStatus, probeHeaders, probeBody := postJSONWebAPI(t, ctx, env.ts.URL+"/api/sites/"+site.ID+"/java-exec/native/probe", env.token, map[string]any{
			"staging_path":  stagingDir,
			"verify_helper": true,
		})
		if probeStatus != http.StatusOK || !strings.Contains(string(probeBody), "HELPER_OK") {
			t.Fatalf("WebAPI java-exec/native/probe failed: status=%d body=%s", probeStatus, string(probeBody))
		}
		if probeHeaders.Get(opsec.HeaderOpsec) != opsec.HeaderValueNoOpsec || probeHeaders.Get(opsec.HeaderOpsecOperation) != opsec.OperationJavaCodeExecRead {
			t.Fatalf("unexpected java-exec/native/probe OPSEC headers: %v", probeHeaders)
		}

		exitEnv, err := env.svc.ExecuteNativeShellcode(ctx, actor, site.ID, app.JavaNativeShellcodeInput{
			PayloadHex:   hex.EncodeToString(integrationExit42Shellcode(hostArch)),
			DeclaredOS:   hostOS,
			DeclaredArch: hostArch,
			DeclaredBits: hostBits,
			StagingPath:  stagingDir,
		})
		if err != nil || exitEnv == nil || exitEnv.Status != "ok" {
			t.Fatalf("ExecuteNativeShellcode(exit42) failed: env=%+v err=%v", exitEnv, err)
		}
		exitData, _ := exitEnv.Data.(map[string]any)
		if ntlv.ScalarString(exitData["exit_code"]) != "42" {
			t.Fatalf("ExecuteNativeShellcode(exit42) expected exit_code=42, got %+v", exitData)
		}

		crashEnv, err := env.svc.ExecuteNativeShellcode(ctx, actor, site.ID, app.JavaNativeShellcodeInput{
			PayloadB64:   base64.StdEncoding.EncodeToString(integrationCrashShellcode(hostArch)),
			DeclaredOS:   hostOS,
			DeclaredArch: hostArch,
			DeclaredBits: hostBits,
			StagingPath:  stagingDir,
		})
		if err != nil || crashEnv == nil {
			t.Fatalf("ExecuteNativeShellcode(crash) failed: env=%+v err=%v", crashEnv, err)
		}
		crashData, _ := crashEnv.Data.(map[string]any)
		if ntlv.ScalarString(crashData["crashed"]) != "1" {
			t.Fatalf("ExecuteNativeShellcode(crash) expected crashed=1, got %+v", crashData)
		}
		if aliveEnv, aerr := env.svc.ProbeJavaCodeExec(ctx, actor, site.ID, ""); aerr != nil || aliveEnv == nil || aliveEnv.Status != "ok" {
			t.Fatalf("target JVM did not survive isolated helper crash: env=%+v err=%v", aliveEnv, aerr)
		}

		loopEnv, err := env.svc.ExecuteNativeShellcode(ctx, actor, site.ID, app.JavaNativeShellcodeInput{
			PayloadB64:   base64.StdEncoding.EncodeToString(integrationLoopShellcode(hostArch)),
			DeclaredOS:   hostOS,
			DeclaredArch: hostArch,
			DeclaredBits: hostBits,
			StagingPath:  stagingDir,
			TimeoutMS:    300,
		})
		if err != nil || loopEnv == nil || (loopEnv.ErrorCode != "execution_timeout" && loopEnv.ErrorCode != "timeout") {
			t.Fatalf("ExecuteNativeShellcode(timeout) expected execution_timeout/timeout, got env=%+v err=%v", loopEnv, err)
		}
		loopData, _ := loopEnv.Data.(map[string]any)
		if ntlv.ScalarString(loopData["timed_out"]) != "1" {
			t.Fatalf("ExecuteNativeShellcode(timeout) expected timed_out=1, got %+v", loopData)
		}

		if flood := integrationStdoutFloodShellcode(hostOS, hostArch); flood != nil {
			floodEnv, ferr := env.svc.ExecuteNativeShellcode(ctx, actor, site.ID, app.JavaNativeShellcodeInput{
				PayloadB64:   base64.StdEncoding.EncodeToString(flood),
				DeclaredOS:   hostOS,
				DeclaredArch: hostArch,
				DeclaredBits: hostBits,
				StagingPath:  stagingDir,
				ArgText:      strings.Repeat("B", 32768),
			})
			if ferr != nil || floodEnv == nil || !floodEnv.Truncated {
				t.Fatalf("ExecuteNativeShellcode(flood) expected Truncated=true, got env=%+v err=%v", floodEnv, ferr)
			}
		}

		if hostOS != "windows" {
			if _, peErr := env.svc.ExecuteNativePE(ctx, actor, site.ID, app.JavaNativePEInput{
				PayloadB64:  base64.StdEncoding.EncodeToString(integrationMinimalPE64()),
				StagingPath: stagingDir,
			}); peErr == nil {
				t.Fatal("expected ExecuteNativePE on non-Windows to fail with unsupported_platform")
			} else if code, ok := javaexec.IsErrorCode(peErr); !ok || code != "unsupported_platform" {
				t.Fatalf("ExecuteNativePE expected unsupported_platform, got %v", peErr)
			}

			if _, bofErr := env.svc.ExecuteNativeBOF(ctx, actor, site.ID, app.JavaNativeBOFInput{
				BOFBytesB64: base64.StdEncoding.EncodeToString([]byte("not-a-valid-coff-object")),
				StagingPath: stagingDir,
			}); bofErr == nil {
				t.Fatal("expected ExecuteNativeBOF with invalid COFF bytes to fail")
			} else if code, ok := javaexec.IsErrorCode(bofErr); !ok || (code != "invalid_payload" && code != "invalid_argument" && code != "unsupported_platform") {
				t.Fatalf("ExecuteNativeBOF invalid COFF unexpected error: %v", bofErr)
			}
		}
	})

	// 9. Java cmd.exec alternate backends
	t.Run("cmd_exec_alternate_backends", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			pbResp, err := env.svc.ExecCommand(ctx, actor, site.ID, cmdexec.ExecRequest{
				Cmd:     "echo pb-backend-ok",
				Backend: cmdexec.BackendProcessBuilder,
			})
			if err != nil || !strings.Contains(pbResp.Stdout, "pb-backend-ok") {
				t.Fatalf("ExecCommand(process_builder) failed: resp=%+v err=%v", pbResp, err)
			}
			return
		}

		pbResp, err := env.svc.ExecCommand(ctx, actor, site.ID, cmdexec.ExecRequest{
			Cmd:     "echo pb-backend-ok",
			Backend: cmdexec.BackendProcessBuilder,
		})
		if err != nil {
			t.Fatalf("ExecCommand(process_builder): %v", err)
		}
		if pbResp.Backend != "ProcessBuilder" || !strings.Contains(pbResp.Stdout, "pb-backend-ok") {
			t.Fatalf("ExecCommand(process_builder) mismatch: %+v", pbResp)
		}

		feResp, err := env.svc.ExecCommand(ctx, actor, site.ID, cmdexec.ExecRequest{
			Cmd:     "echo fork-exec-backend-ok",
			Backend: cmdexec.BackendForkAndExec,
		})
		if err != nil {
			t.Fatalf("ExecCommand(fork_and_exec): %v", err)
		}
		if feResp.Backend != cmdexec.BackendForkAndExec || !strings.Contains(feResp.Stdout, "fork-exec-backend-ok") {
			t.Fatalf("ExecCommand(fork_and_exec) mismatch: %+v", feResp)
		}

		// Java CmdExecPlugin does not expose a native_helper backend and rejects it with invalid_backend.
		if _, nhErr := env.svc.ExecCommand(ctx, actor, site.ID, cmdexec.ExecRequest{
			Cmd:     "echo native-helper-backend",
			Backend: cmdexec.BackendNativeHelper,
		}); nhErr == nil || !strings.Contains(nhErr.Error(), "invalid_backend") {
			t.Fatalf("ExecCommand(native_helper) expected invalid_backend on Java runtime, got %v", nhErr)
		}

		// Launch a real JVM target with the embedded slim JNA JAR on classpath so cmd.exec backend="jna" executes live.
		jnaJarBytes, _, _, jerr := assets.ResolveSlimJNAJar(runtime.GOOS, runtime.GOARCH)
		if jerr != nil {
			t.Fatalf("ResolveSlimJNAJar(%s, %s): %v", runtime.GOOS, runtime.GOARCH, jerr)
		}
		jnaJarPath := filepath.Join(canonicalTempDir(t), "slim-jna.jar")
		if err := os.WriteFile(jnaJarPath, jnaJarBytes, 0o600); err != nil {
			t.Fatalf("write slim-jna.jar: %v", err)
		}
		jnaPSK := bytes.Repeat([]byte{0x6c}, 32)
		jnaTarget := startLocalJavaNNEPTarget(t, jnaPSK, localJavaTargetOptions{
			javaHome:       jdkHome,
			extraClasspath: []string{jnaJarPath},
		})
		jnaSite, err := env.svc.CreateSite(ctx, app.CreateSiteInput{
			Name:             "Int-Java-CmdExec-JNA",
			Runtime:          "java",
			Endpoint:         jnaTarget.endpoint,
			PSKHex:           hex.EncodeToString(jnaPSK),
			TrafficProfileID: "nnep-http-raw-v1",
		})
		if err != nil {
			t.Fatalf("CreateSite(JNA cmd.exec): %v", err)
		}
		if _, err := env.svc.ConnectSite(ctx, actor, jnaSite.ID); err != nil {
			t.Fatalf("ConnectSite(JNA cmd.exec): %v\n%s", err, jnaTarget.logs.String())
		}
		jnaCmdResp, err := env.svc.ExecCommand(ctx, actor, jnaSite.ID, cmdexec.ExecRequest{
			Cmd:     "echo jna-backend-ok",
			Backend: cmdexec.BackendJNA,
		})
		if err != nil {
			t.Fatalf("ExecCommand(jna): %v", err)
		}
		if jnaCmdResp.Backend != cmdexec.BackendJNA || !strings.Contains(jnaCmdResp.Stdout, "jna-backend-ok") {
			t.Fatalf("ExecCommand(jna) mismatch: %+v", jnaCmdResp)
		}
	})

	// 10. Java Inspector deep actions across all 5 layers
	t.Run("java_inspector_all_five_layers", func(t *testing.T) {
		probeEnv, err := env.svc.ProbeJavaInspector(ctx, actor, site.ID)
		if err != nil || probeEnv == nil || probeEnv.Status != "ok" {
			t.Fatalf("ProbeJavaInspector failed: env=%+v err=%v", probeEnv, err)
		}

		// Layer 1: Threads (list, stack, deadlock)
		threadsEnv, err := env.svc.InspectJavaThreadsList(ctx, actor, site.ID, javainspector.ThreadsListRequest{
			Page:     1,
			PageSize: 50,
		})
		if err != nil || threadsEnv == nil || threadsEnv.Status != "ok" {
			t.Fatalf("InspectJavaThreadsList failed: env=%+v err=%v", threadsEnv, err)
		}
		var targetThreadID int64
		if tm, ok := threadsEnv.Data.(map[string]any); ok {
			if rawThreads, ok := tm["threads"].([]any); ok {
				for _, item := range rawThreads {
					if row, ok := item.(map[string]any); ok {
						if idNum, ok := parseAnyInt64(row["id"]); ok && idNum > 0 {
							targetThreadID = idNum
							if fmt.Sprint(row["name"]) == "main" {
								break
							}
						}
					}
				}
			}
		}
		if targetThreadID <= 0 {
			t.Fatalf("InspectJavaThreadsList returned no thread ID: %+v", threadsEnv.Data)
		}

		stackEnv, err := env.svc.InspectJavaThreadStack(ctx, actor, site.ID, javainspector.ThreadsStackRequest{
			ThreadID:  targetThreadID,
			MaxFrames: 32,
		})
		if err != nil || stackEnv == nil || stackEnv.Status != "ok" {
			t.Fatalf("InspectJavaThreadStack(%d) failed: env=%+v err=%v", targetThreadID, stackEnv, err)
		}

		deadlockEnv, err := env.svc.InspectJavaThreadDeadlocks(ctx, actor, site.ID, javainspector.ThreadsDeadlockRequest{
			MaxFrames: 16,
		})
		if err != nil || deadlockEnv == nil || deadlockEnv.Status != "ok" {
			t.Fatalf("InspectJavaThreadDeadlocks failed: env=%+v err=%v", deadlockEnv, err)
		}

		// Layer 2: Objects (roots, search, inspect)
		rootsEnv, err := env.svc.InspectJavaObjectRoots(ctx, actor, site.ID)
		if err != nil || rootsEnv == nil || rootsEnv.Status != "ok" {
			t.Fatalf("InspectJavaObjectRoots failed: env=%+v err=%v", rootsEnv, err)
		}

		searchObjEnv, err := env.svc.SearchJavaObjects(ctx, actor, site.ID, javainspector.ObjectsSearchRequest{
			RootKind:    "thread",
			ThreadID:    targetThreadID,
			ClassFilter: "java.lang.*",
			Match:       "glob",
			MaxDepth:    4,
			MaxNodes:    2000,
			MaxResults:  20,
		})
		if err != nil || searchObjEnv == nil || searchObjEnv.Status != "ok" {
			t.Fatalf("SearchJavaObjects failed: env=%+v err=%v", searchObjEnv, err)
		}

		inspObjEnv, err := env.svc.InspectJavaObject(ctx, actor, site.ID, javainspector.ObjectsInspectRequest{
			RootKind:  "thread",
			ThreadID:  targetThreadID,
			MaxFields: 32,
		})
		if err != nil || inspObjEnv == nil || inspObjEnv.Status != "ok" {
			t.Fatalf("InspectJavaObject failed: env=%+v err=%v", inspObjEnv, err)
		}

		// Layer 3: Classes (search, info, bytecode, decompile, stub_metadata, tamper_check)
		clsSearchEnv, err := env.svc.SearchJavaClasses(ctx, actor, site.ID, javainspector.ClassesSearchRequest{
			Pattern:  "HotTarget",
			Match:    "exact",
			PageSize: 10,
		})
		if err != nil || clsSearchEnv == nil || clsSearchEnv.Status != "ok" {
			t.Fatalf("SearchJavaClasses(HotTarget) failed: env=%+v err=%v", clsSearchEnv, err)
		}
		clsSearchJSON, _ := json.Marshal(clsSearchEnv.Data)
		if !strings.Contains(string(clsSearchJSON), "HotTarget") {
			t.Fatalf("SearchJavaClasses missing HotTarget: %s", string(clsSearchJSON))
		}

		clsInfoEnv, err := env.svc.GetJavaClassInfo(ctx, actor, site.ID, javainspector.ClassesInfoRequest{
			ClassName: "HotTarget",
		})
		if err != nil || clsInfoEnv == nil || clsInfoEnv.Status != "ok" {
			t.Fatalf("GetJavaClassInfo(HotTarget) failed: env=%+v err=%v", clsInfoEnv, err)
		}
		clsInfoJSON, _ := json.Marshal(clsInfoEnv.Data)
		if !strings.Contains(string(clsInfoJSON), "version") {
			t.Fatalf("GetJavaClassInfo(HotTarget) missing version method: %s", string(clsInfoJSON))
		}

		clsBCEnv, err := env.svc.GetJavaClassBytecode(ctx, actor, site.ID, javainspector.ClassesBytecodeRequest{
			ClassName: "HotTarget",
		})
		if err != nil || clsBCEnv == nil || clsBCEnv.Status != "ok" {
			t.Fatalf("GetJavaClassBytecode(HotTarget) failed: env=%+v err=%v", clsBCEnv, err)
		}

		clsDecEnv, err := env.svc.DecompileJavaClass(ctx, actor, site.ID, javainspector.ClassesDecompileRequest{
			ClassName: "HotTarget",
		})
		if err != nil || clsDecEnv == nil || clsDecEnv.Status != "ok" {
			t.Fatalf("DecompileJavaClass(HotTarget) failed: env=%+v err=%v", clsDecEnv, err)
		}
		clsDecJSON, _ := json.Marshal(clsDecEnv.Data)
		if !strings.Contains(string(clsDecJSON), "HotTarget") || !strings.Contains(string(clsDecJSON), "version") {
			t.Fatalf("DecompileJavaClass(HotTarget) unexpected output: %s", string(clsDecJSON))
		}

		stubMetaEnv, err := env.svc.GetJavaClassStubMetadata(ctx, actor, site.ID, javainspector.ClassesStubMetadataRequest{
			ClassName: "HotTarget",
		})
		if err != nil || stubMetaEnv == nil || stubMetaEnv.Status != "ok" {
			t.Fatalf("GetJavaClassStubMetadata(HotTarget) failed: env=%+v err=%v", stubMetaEnv, err)
		}

		tamperEnv, err := env.svc.CompareJavaClassBytecode(ctx, actor, site.ID, javainspector.ClassesTamperCheckRequest{
			ClassName: "HotTarget",
		})
		if err != nil || tamperEnv == nil || tamperEnv.Status != "ok" {
			t.Fatalf("CompareJavaClassBytecode(HotTarget) failed: env=%+v err=%v", tamperEnv, err)
		}

		// Layer 4: ClassLoaders
		clEnv, err := env.svc.InspectJavaClassloaders(ctx, actor, site.ID, javainspector.ClassloadersTreeRequest{})
		if err != nil || clEnv == nil || clEnv.Status != "ok" {
			t.Fatalf("InspectJavaClassloaders failed: env=%+v err=%v", clEnv, err)
		}

		// Layer 5: Heap (info, histogram)
		heapInfoEnv, err := env.svc.InspectJavaHeapInfo(ctx, actor, site.ID)
		if err != nil || heapInfoEnv == nil || heapInfoEnv.Status != "ok" {
			t.Fatalf("InspectJavaHeapInfo failed: env=%+v err=%v", heapInfoEnv, err)
		}
		histEnv, err := env.svc.HistogramJavaHeap(ctx, actor, site.ID, javainspector.HeapHistogramRequest{
			Top: 20,
		})
		if err != nil || histEnv == nil || histEnv.Status != "ok" {
			t.Fatalf("HistogramJavaHeap failed: env=%+v err=%v", histEnv, err)
		}
	})
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func parseAnyInt64(v any) (int64, bool) {
	switch x := v.(type) {
	case int:
		return int64(x), true
	case int64:
		return x, true
	case float64:
		return int64(x), true
	case json.Number:
		n, err := x.Int64()
		return n, err == nil
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n, err == nil
	default:
		return 0, false
	}
}
