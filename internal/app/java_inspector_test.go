package app_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"noone/internal/app"
	"noone/internal/assets"
	"noone/internal/javaexec"
	"noone/internal/javagen"
	"noone/internal/javainspector"
	"noone/internal/store"
)

func toJSONMap(t *testing.T, v any) map[string]any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal %T: %v", v, err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("unmarshal map: %v", err)
	}
	return m
}

func jdkExeName(base string) string {
	if runtime.GOOS == "windows" {
		return base + ".exe"
	}
	return base
}

func startRealInspectorJVM(t *testing.T, javaHome string, psk []byte) string {
	t.Helper()
	javacBin := filepath.Join(javaHome, "bin", jdkExeName("javac"))
	javaBin := filepath.Join(javaHome, "bin", jdkExeName("java"))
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
import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.lang.reflect.Constructor;
import java.lang.reflect.InvocationHandler;
import java.lang.reflect.Method;
import java.lang.reflect.Proxy;
import java.net.InetSocketAddress;
import java.net.URL;
import java.net.URLClassLoader;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.Iterator;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.CountDownLatch;
import java.util.zip.ZipEntry;
import java.util.zip.ZipOutputStream;

public class RealInspectorServer extends ClassLoader {
    public interface BaseMarker {}
    public interface SubMarker extends BaseMarker {}

    public static class PoisonMap extends HashMap<Object, Object> {
        public String nestedSecret = "poisonMapFieldSecret";
        public Set<Map.Entry<Object, Object>> entrySet() {
            throw new AssertionError("PoisonMap.entrySet must never be invoked");
        }
        public String toString() {
            throw new AssertionError("PoisonMap.toString must never be invoked");
        }
        public int hashCode() {
            throw new AssertionError("PoisonMap.hashCode must never be invoked");
        }
        public boolean equals(Object o) {
            throw new AssertionError("PoisonMap.equals must never be invoked");
        }
    }

    public static class PoisonList extends ArrayList<Object> {
        public String nestedListSecret = "poisonListFieldSecret";
        public Iterator<Object> iterator() {
            throw new AssertionError("PoisonList.iterator must never be invoked");
        }
        public String toString() {
            throw new AssertionError("PoisonList.toString must never be invoked");
        }
        public int hashCode() {
            throw new AssertionError("PoisonList.hashCode must never be invoked");
        }
        public boolean equals(Object o) {
            throw new AssertionError("PoisonList.equals must never be invoked");
        }
    }

    public static class PoisonHolder implements SubMarker {
        public PoisonHolder self;
        public Map<Object, Object> bag = new HashMap<Object, Object>();
        public PoisonMap poisonMap = new PoisonMap();
        public PoisonList poisonList = new PoisonList();
        public String secret = "plainSecretValue123";

        public String getSecret() {
            throw new AssertionError("getter must never be invoked");
        }
        public String toString() {
            throw new AssertionError("toString must never be invoked");
        }
        public int hashCode() {
            throw new AssertionError("hashCode must never be invoked");
        }
        public boolean equals(Object other) {
            throw new AssertionError("equals must never be invoked");
        }
    }

    public static class UninitializedBoom {
        public static String BOMB = "untouched";
        static {
            if (Boolean.TRUE.booleanValue()) {
                throw new AssertionError("UninitializedBoom.<clinit> must never be triggered");
            }
        }
    }

    public static Object PROXY_REF;
    public static PoisonHolder POISON_STATIC_REF;
    public static String STATIC_PLAIN_TOKEN = "plainStaticSecret999";
    public static int STATIC_PORT_HINT = 8443;
    public static ThreadLocal<PoisonHolder> HOLDER_TL = new ThreadLocal<PoisonHolder>();
    public static volatile String PROXY_CLASS_NAME = "";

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
    private static File buildTestWar(File dir) throws Exception {
        ByteArrayOutputStream innerJar = new ByteArrayOutputStream();
        ZipOutputStream izos = new ZipOutputStream(innerJar);
        izos.putNextEntry(new ZipEntry("demo/InnerLibSample.class"));
        izos.write(new byte[]{(byte)0xca, (byte)0xfe, (byte)0xba, (byte)0xbe, 0, 0, 0, 49});
        izos.closeEntry();
        izos.close();

        File war = new File(dir, "sample-app.war");
        ZipOutputStream zos = new ZipOutputStream(new FileOutputStream(war));
        zos.putNextEntry(new ZipEntry("WEB-INF/classes/demo/WarSample.class"));
        zos.write(new byte[]{(byte)0xca, (byte)0xfe, (byte)0xba, (byte)0xbe, 0, 0, 0, 49});
        zos.closeEntry();
        zos.putNextEntry(new ZipEntry("META-INF/versions/17/demo/MrSample.class"));
        zos.write(new byte[]{(byte)0xca, (byte)0xfe, (byte)0xba, (byte)0xbe, 0, 0, 0, 61});
        zos.closeEntry();
        zos.putNextEntry(new ZipEntry("WEB-INF/lib/inner.jar"));
        zos.write(innerJar.toByteArray());
        zos.closeEntry();
        zos.close();
        return war;
    }
    public static void main(String[] args) throws Exception {
        byte[] connBytes = readFile(args[0]);
        byte[] psk = hexDecode(args[1]);
        File workDir = new File(args[2]);
        Class cls = new RealInspectorServer().loadConn(connBytes);
        Constructor ctor = cls.getConstructor(new Class[]{byte[].class});
        final Object connector = ctor.newInstance(new Object[]{psk});

        PROXY_REF = Proxy.newProxyInstance(
            RealInspectorServer.class.getClassLoader(),
            new Class[]{Runnable.class},
            new InvocationHandler() {
                public Object invoke(Object proxy, Method method, Object[] margs) {
                    return null;
                }
            }
        );
        PROXY_CLASS_NAME = PROXY_REF.getClass().getName();
        PoisonHolder staticPoison = new PoisonHolder();
        staticPoison.self = staticPoison;
        POISON_STATIC_REF = staticPoison;

        final CountDownLatch sleeperReady = new CountDownLatch(1);
        Thread sleeper = new Thread(new Runnable() {
            public void run() {
                PoisonHolder h = new PoisonHolder();
                h.self = h;
                h.bag.put("plainKey", "plainSecretValue123");
                h.bag.put(new Object(), "nonScalarKeyVal");
                HOLDER_TL.set(h);
                sleeperReady.countDown();
                try {
                    Thread.sleep(10 * 60 * 1000L);
                } catch (InterruptedException ignored) {
                    // woken cleanly by interrupt_java_thread test
                }
            }
        }, "noone-inspector-sleeper");
        sleeper.setDaemon(true);
        sleeper.start();

        // Protected NoOne mux thread
        Thread muxThread = new Thread(new Runnable() {
            public void run() {
                try { Thread.sleep(10 * 60 * 1000L); } catch (InterruptedException ignored) {}
            }
        }, "nio-mux-TestWorker");
        muxThread.setDaemon(true);
        muxThread.start();

        // Duplicate-named threads for ambiguous_thread test
        for (int i = 0; i < 2; i++) {
            Thread dup = new Thread(new Runnable() {
                public void run() {
                    try { Thread.sleep(10 * 60 * 1000L); } catch (InterruptedException ignored) {}
                }
            }, "noone-dup-worker");
            dup.setDaemon(true);
            dup.start();
        }

        // Deterministic monitor deadlock pair
        final Object lockA = new Object();
        final Object lockB = new Object();
        final CountDownLatch bothLocked = new CountDownLatch(2);
        Thread dl1 = new Thread(new Runnable() {
            public void run() {
                synchronized (lockA) {
                    bothLocked.countDown();
                    try { bothLocked.await(); } catch (InterruptedException ignored) { return; }
                    synchronized (lockB) {
                        System.err.println("unreachable-a:" + lockB);
                    }
                }
            }
        }, "noone-deadlock-a");
        dl1.setDaemon(true);
        dl1.start();
        Thread dl2 = new Thread(new Runnable() {
            public void run() {
                synchronized (lockB) {
                    bothLocked.countDown();
                    try { bothLocked.await(); } catch (InterruptedException ignored) { return; }
                    synchronized (lockA) {
                        System.err.println("unreachable-b:" + lockA);
                    }
                }
            }
        }, "noone-deadlock-b");
        dl2.setDaemon(true);
        dl2.start();

        // Thread with WAR + nested JAR + Multi-Release URLClassLoader as TCCL
        File warFile = buildTestWar(workDir);
        final URLClassLoader warCl = new URLClassLoader(new URL[]{warFile.toURI().toURL()}, RealInspectorServer.class.getClassLoader());
        Thread warThread = new Thread(new Runnable() {
            public void run() {
                try { Thread.sleep(10 * 60 * 1000L); } catch (InterruptedException ignored) {}
            }
        }, "noone-war-loader-thread");
        warThread.setContextClassLoader(warCl);
        warThread.setDaemon(true);
        warThread.start();

        sleeperReady.await();
        bothLocked.await();
        long waitEnd = System.currentTimeMillis() + 5000L;
        while ((dl1.getState() != Thread.State.BLOCKED || dl2.getState() != Thread.State.BLOCKED)
                && System.currentTimeMillis() < waitEnd) {
            Thread.sleep(20L);
        }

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
        System.out.println("READY:" + server.getAddress().getPort() + ":" + PROXY_CLASS_NAME);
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
	srcFile := filepath.Join(tmpDir, "RealInspectorServer.java")
	if err := os.WriteFile(srcFile, []byte(harnessSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	compileCmd := exec.Command(javacBin, "-d", tmpDir, srcFile)
	if out, err := compileCmd.CombinedOutput(); err != nil {
		t.Fatalf("compile RealInspectorServer failed: %v\n%s", err, string(out))
	}

	ctx, cancel := context.WithCancel(context.Background()) //nolint:usetesting // subprocess lifecycle is managed by t.Cleanup; t.Context() cancels before t.Cleanup
	cmd := exec.CommandContext(ctx, javaBin, "-cp", tmpDir, "RealInspectorServer", connClass, hex.EncodeToString(psk), tmpDir)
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
			if after, ok := strings.CutPrefix(line, "READY:"); ok {
				readyCh <- after
				return
			}
		}
	}()

	select {
	case info := <-readyCh:
		return info
	case <-time.After(15 * time.Second):
		t.Fatalf("RealInspectorServer timed out waiting for READY; stderr:\n%s", stderrBuf.String())
		return ""
	}
}

func findLoaderNodeInTree(nodes []any, match func(map[string]any) bool) map[string]any {
	for _, raw := range nodes {
		node, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if match(node) {
			return node
		}
		if children, ok := node["children"].([]any); ok && len(children) > 0 {
			if found := findLoaderNodeInTree(children, match); found != nil {
				return found
			}
		}
	}
	return nil
}

func compileInspectorBytecodeHelper(t *testing.T, javaHome, className, source string) []byte {
	t.Helper()
	javacBin := filepath.Join(javaHome, "bin", jdkExeName("javac"))
	tmpDir := t.TempDir()
	srcFile := filepath.Join(tmpDir, className+".java")
	if err := os.WriteFile(srcFile, []byte(source), 0o600); err != nil {
		t.Fatalf("write %s.java: %v", className, err)
	}
	cmd := exec.Command(javacBin, "-d", tmpDir, srcFile)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("compile %s.java failed: %v\n%s", className, err, string(out))
	}
	raw, err := os.ReadFile(filepath.Join(tmpDir, className+".class"))
	if err != nil {
		t.Fatalf("read %s.class: %v", className, err)
	}
	return raw
}

func TestJavaInspectorRealJVM(t *testing.T) {
	jdk8Home := os.Getenv("JDK8_HOME")
	jdk17Home := os.Getenv("JAVA_HOME")
	if jdk17Home == "" {
		if mj := strings.TrimSpace(os.Getenv("MODERN_JAVA")); mj != "" {
			jdk17Home = filepath.Dir(filepath.Dir(mj))
		}
	}
	if jdk8Home == "" && jdk17Home == "" {
		t.Skip("neither JDK8_HOME nor MODERN_JAVA/JAVA_HOME set")
	}

	targets := []struct {
		name     string
		javaHome string
		isJDK8   bool
	}{
		{"jdk8", jdk8Home, true},
		{"jdk17", jdk17Home, false},
	}

	for _, target := range targets {
		if target.javaHome == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(target.javaHome, "bin", jdkExeName("javac"))); err != nil {
			continue
		}
		t.Run(target.name, func(t *testing.T) {
			ctx := t.Context()
			svc, err := app.Open(app.Options{WorkspaceDir: t.TempDir()})
			if err != nil {
				t.Fatalf("app.Open: %v", err)
			}
			t.Cleanup(func() { _ = svc.Close() })

			site, err := svc.CreateSite(ctx, app.CreateSiteInput{
				Name:    "Inspector-" + target.name,
				Runtime: "java",
			})
			if err != nil {
				t.Fatalf("CreateSite: %v", err)
			}
			psk, err := hex.DecodeString(site.PSKHex)
			if err != nil {
				t.Fatalf("DecodeString PSK: %v", err)
			}
			readyInfo := startRealInspectorJVM(t, target.javaHome, psk)
			port, proxyClassName, _ := strings.Cut(readyInfo, ":")
			endpoint := "http://127.0.0.1:" + port + "/nnep"
			if _, err := svc.UpdateSite(ctx, site.ID, app.UpdateSiteInput{Endpoint: &endpoint}); err != nil {
				t.Fatalf("UpdateSite endpoint: %v", err)
			}
			actor := app.AdminActor()

			// 1. Probe inline (must occupy 0 cache slots).
			probe, err := svc.ProbeJavaInspector(ctx, actor, site.ID)
			if err != nil || probe.Status != "ok" {
				t.Fatalf("ProbeJavaInspector: env=%+v err=%v", probe, err)
			}
			probeMap := toJSONMap(t, probe.Data)
			if probeMap["java_version"] == "" || probeMap["capabilities"] == nil {
				t.Fatalf("probe missing metadata/capabilities: %+v", probeMap)
			}
			listedAfterProbe, err := svc.ListSitePlugins(ctx, actor, site.ID)
			if err != nil {
				t.Fatalf("ListSitePlugins after probe: %v", err)
			}
			if listedAfterProbe.CacheCount != 0 || listedAfterProbe.ConnectorCacheCount != 0 {
				t.Fatalf("probe must run inline without occupying cache slots, got cache_count=%d connector_cache_count=%d",
					listedAfterProbe.CacheCount, listedAfterProbe.ConnectorCacheCount)
			}
			for _, b := range listedAfterProbe.Builtins {
				if javainspector.IsInternalPluginID(b.PluginID) {
					t.Fatalf("ListSitePlugins leaked internal layer %q", b.PluginID)
				}
			}

			// 2. Direct load/unload/exec on internal layers must be rejected.
			if _, err := svc.LoadSitePlugin(ctx, actor, site.ID, app.LoadSitePluginInput{BuiltinID: javainspector.InternalThreadsID}); err == nil {
				t.Fatal("expected LoadSitePlugin on internal layer to fail")
			}
			if _, err := svc.UnloadSitePlugin(ctx, actor, site.ID, javainspector.InternalThreadsID); err == nil {
				t.Fatal("expected UnloadSitePlugin on internal layer to fail")
			}
			if _, err := svc.ExecSitePlugin(ctx, actor, site.ID, app.ExecSitePluginInput{
				BuiltinID: javainspector.InternalThreadsID,
				Args:      map[string]string{"action": "list"},
				TimeoutMS: 15000,
			}); err == nil {
				t.Fatal("expected ExecSitePlugin on internal layer to fail")
			}

			// 3. Threads: list, stack, deadlock, protected_thread rejection, and interrupt sleeper.
			thList, err := svc.InspectJavaThreadsList(ctx, actor, site.ID, javainspector.ThreadsListRequest{PageSize: 50})
			if err != nil || thList.Status != "ok" {
				t.Fatalf("InspectJavaThreadsList: env=%+v err=%v", thList, err)
			}
			thMap := toJSONMap(t, thList.Data)
			rawItems, _ := thMap["threads"].([]any)
			if len(rawItems) == 0 {
				t.Fatalf("expected threads list items, got %+v", thMap)
			}
			var firstID, protectedID, muxID, sleeperID int64
			for _, it := range rawItems {
				m, _ := it.(map[string]any)
				idFloat, ok := m["id"].(float64)
				if !ok {
					t.Fatalf("expected numeric thread id, got %T (%v)", m["id"], m["id"])
				}
				id := int64(idFloat)
				if firstID == 0 {
					firstID = id
				}
				if prot, _ := m["protected"].(bool); prot && protectedID == 0 {
					protectedID = id
				}
				if m["name"] == "nio-mux-TestWorker" {
					if prot, _ := m["protected"].(bool); !prot {
						t.Fatalf("expected nio-mux-TestWorker to be marked protected, got %+v", m)
					}
					muxID = id
				}
				if m["name"] == "noone-inspector-sleeper" {
					sleeperID = id
				}
			}
			if sleeperID == 0 || muxID == 0 {
				t.Fatalf("did not find sleeper (%d) or nio-mux (%d) thread", sleeperID, muxID)
			}
			if _, err := svc.InspectJavaThreadStack(ctx, actor, site.ID, javainspector.ThreadsStackRequest{ThreadID: firstID, MaxFrames: 30}); err != nil {
				t.Fatalf("InspectJavaThreadStack(%d): %v", firstID, err)
			}
			// Duplicate thread name must fail with ambiguous_thread.
			if _, ambErr := svc.InspectJavaThreadStack(ctx, actor, site.ID, javainspector.ThreadsStackRequest{ThreadName: "noone-dup-worker"}); ambErr == nil {
				t.Fatal("expected ambiguous_thread for noone-dup-worker")
			} else {
				var jeAmb *javainspector.Error
				if !errors.As(ambErr, &jeAmb) || jeAmb.Code != "ambiguous_thread" {
					t.Fatalf("expected ambiguous_thread, got %v", ambErr)
				}
			}
			// Deterministic monitor deadlock must be detected with non-empty cycles.
			dlEnv, err := svc.InspectJavaThreadDeadlocks(ctx, actor, site.ID, javainspector.ThreadsDeadlockRequest{})
			if err != nil || dlEnv.Status != "ok" {
				t.Fatalf("InspectJavaThreadDeadlocks: env=%+v err=%v", dlEnv, err)
			}
			dlMap := toJSONMap(t, dlEnv.Data)
			if dlCount, _ := dlMap["deadlocked_count"].(float64); dlCount < 2 {
				t.Fatalf("expected deadlocked_count >= 2, got %+v", dlMap)
			}
			if cycs, _ := dlMap["cycles"].([]any); len(cycs) == 0 {
				t.Fatalf("expected non-empty deadlock cycles, got %+v", dlMap)
			}
			// Protected nio-mux thread must be denied with protected_thread and decision=deny in activity log.
			_, muxErr := svc.InterruptJavaThread(ctx, actor, site.ID, javainspector.ThreadInterruptRequest{ThreadID: muxID})
			var jeMux *javainspector.Error
			if !errors.As(muxErr, &jeMux) || jeMux.Code != "protected_thread" {
				t.Fatalf("expected protected_thread on nio-mux tid=%d, got %v", muxID, muxErr)
			}
			if protectedID > 0 {
				_, intErr := svc.InterruptJavaThread(ctx, actor, site.ID, javainspector.ThreadInterruptRequest{ThreadID: protectedID})
				var je *javainspector.Error
				if !errors.As(intErr, &je) || je.Code != "protected_thread" {
					t.Fatalf("expected protected_thread on tid=%d, got %v", protectedID, intErr)
				}
			}

			// 4. Objects: roots, safe cyclic graph search & poison-free traversal (must NEVER invoke getter/toString/hashCode/equals).
			roots, err := svc.InspectJavaObjectRoots(ctx, actor, site.ID)
			if err != nil || roots.Status != "ok" {
				t.Fatalf("InspectJavaObjectRoots: %v", err)
			}
			objEnv, err := svc.SearchJavaObjects(ctx, actor, site.ID, javainspector.ObjectsSearchRequest{
				RootKind:    "thread",
				ThreadName:  "noone-inspector-sleeper",
				ValueFilter: "plainSecretValue123",
				MaxDepth:    8,
				MaxNodes:    2000,
				MaxResults:  10,
			})
			if err != nil || objEnv.Status != "ok" {
				t.Fatalf("SearchJavaObjects(sleeper): env=%+v err=%v", objEnv, err)
			}
			objMap := toJSONMap(t, objEnv.Data)
			if target.isJDK8 {
				hits, _ := objMap["results"].([]any)
				if len(hits) == 0 {
					t.Fatalf("JDK 8 expected safe search hit for plainSecretValue123 without triggering poison methods, got %+v", objMap)
				}
				// Verify transitive interface include_subtypes finds PoisonHolder via BaseMarker.
				subEnv, subErr := svc.SearchJavaObjects(ctx, actor, site.ID, javainspector.ObjectsSearchRequest{
					RootKind:        "thread",
					ThreadName:      "noone-inspector-sleeper",
					ClassFilter:     "*BaseMarker",
					Match:           "glob",
					IncludeSubtypes: true,
					MaxDepth:        8,
					MaxNodes:        2000,
					MaxResults:      10,
				})
				if subErr != nil || subEnv.Status != "ok" {
					t.Fatalf("SearchJavaObjects(include_subtypes): env=%+v err=%v", subEnv, subErr)
				}
				if subHits, _ := toJSONMap(t, subEnv.Data)["results"].([]any); len(subHits) == 0 {
					t.Fatalf("expected transitive interface include_subtypes hit for BaseMarker")
				}
				// Verify PoisonMap / PoisonList fields are discovered via reflection without invoking entrySet/iterator!
				pmEnv, pmErr := svc.SearchJavaObjects(ctx, actor, site.ID, javainspector.ObjectsSearchRequest{
					RootKind:    "thread",
					ThreadName:  "noone-inspector-sleeper",
					ValueFilter: "poisonMapFieldSecret",
					MaxDepth:    10,
					MaxNodes:    4000,
					MaxResults:  10,
				})
				if pmErr != nil || pmEnv.Status != "ok" {
					t.Fatalf("SearchJavaObjects(poisonMapFieldSecret): env=%+v err=%v", pmEnv, pmErr)
				}
				if pmHits, _ := toJSONMap(t, pmEnv.Data)["results"].([]any); len(pmHits) == 0 {
					t.Fatalf("expected safe field traversal inside custom PoisonMap subclass")
				}
				// Verify map_entry segment (non-scalar Map key) works in inspect without calling hashCode/toString.
				nsEnv, nsErr := svc.SearchJavaObjects(ctx, actor, site.ID, javainspector.ObjectsSearchRequest{
					RootKind:    "thread",
					ThreadName:  "noone-inspector-sleeper",
					ValueFilter: "nonScalarKeyVal",
					MaxDepth:    10,
					MaxNodes:    4000,
					MaxResults:  10,
				})
				if nsErr != nil || nsEnv.Status != "ok" {
					t.Fatalf("SearchJavaObjects(nonScalarKeyVal): env=%+v err=%v", nsEnv, nsErr)
				}
				if nsHits, _ := toJSONMap(t, nsEnv.Data)["results"].([]any); len(nsHits) > 0 {
					firstNS, _ := nsHits[0].(map[string]any)
					var segs []javainspector.ObjectPathSegment
					pb, _ := json.Marshal(firstNS["path"])
					if json.Unmarshal(pb, &segs) == nil && len(segs) > 0 {
						if _, err := svc.InspectJavaObject(ctx, actor, site.ID, javainspector.ObjectsInspectRequest{
							RootKind:   "thread",
							ThreadName: "noone-inspector-sleeper",
							Path:       segs,
						}); err != nil {
							t.Fatalf("InspectJavaObject(map_entry path): %v", err)
						}
					}
				}
				// Verify unresolvable path returns path_not_resolvable.
				_, missingPathErr := svc.InspectJavaObject(ctx, actor, site.ID, javainspector.ObjectsInspectRequest{
					RootKind:   "thread",
					ThreadName: "noone-inspector-sleeper",
					Path:       []javainspector.ObjectPathSegment{{Type: "field", Name: "definitelyMissingFieldXYZ"}},
				})
				var jePath *javainspector.Error
				if !errors.As(missingPathErr, &jePath) || jePath.Code != "path_not_resolvable" {
					t.Fatalf("expected path_not_resolvable, got %v", missingPathErr)
				}
			}

			// Interrupt the non-protected sleeping worker thread (after object inspection so its ThreadLocal is still alive!).
			intEnv, err := svc.InterruptJavaThread(ctx, actor, site.ID, javainspector.ThreadInterruptRequest{
				ThreadID: sleeperID,
				Reason:   "real-jvm-test",
			})
			if err != nil || intEnv.Status != "ok" {
				t.Fatalf("InterruptJavaThread(sleeper=%d): env=%+v err=%v", sleeperID, intEnv, err)
			}

			// 5. Classes: search, info (+ safe static_fields without poison/clinit), raw & chunked bytecode (0xCAFEBABE), proxy bytecode_unavailable, max_bytes rejection, and CFR decompile.
			clsSearch, err := svc.SearchJavaClasses(ctx, actor, site.ID, javainspector.ClassesSearchRequest{
				Pattern:  "java.lang.String",
				Match:    "exact",
				PageSize: 10,
			})
			if err != nil || clsSearch.Status != "ok" {
				t.Fatalf("SearchJavaClasses: %v", err)
			}
			if _, err := svc.GetJavaClassInfo(ctx, actor, site.ID, javainspector.ClassesInfoRequest{ClassName: "java.lang.String"}); err != nil {
				t.Fatalf("GetJavaClassInfo: %v", err)
			}
			// 5a. Static fields safe preview on RealInspectorServer (must return plaintext scalars & never invoke PoisonHolder.toString/hashCode/equals).
			srvInfoEnv, err := svc.GetJavaClassInfo(ctx, actor, site.ID, javainspector.ClassesInfoRequest{ClassName: "RealInspectorServer"})
			if err != nil || srvInfoEnv.Status != "ok" {
				t.Fatalf("GetJavaClassInfo(RealInspectorServer): env=%+v err=%v", srvInfoEnv, err)
			}
			srvInfoMap := toJSONMap(t, srvInfoEnv.Data)
			rawStaticFields, ok := srvInfoMap["static_fields"].([]any)
			if !ok || len(rawStaticFields) == 0 {
				t.Fatalf("expected non-empty static_fields for RealInspectorServer, got %+v", srvInfoMap)
			}
			staticByName := map[string]map[string]any{}
			for _, sf := range rawStaticFields {
				if m, ok := sf.(map[string]any); ok {
					if name, ok := m["name"].(string); ok {
						staticByName[name] = m
					}
				}
			}
			if tok, ok := staticByName["STATIC_PLAIN_TOKEN"]; !ok || tok["value_preview"] != "plainStaticSecret999" || tok["is_null"] != false {
				t.Fatalf("expected plaintext STATIC_PLAIN_TOKEN in static_fields, got %+v", staticByName["STATIC_PLAIN_TOKEN"])
			}
			if portHint, ok := staticByName["STATIC_PORT_HINT"]; !ok || portHint["value_preview"] != "8443" || portHint["is_null"] != false {
				t.Fatalf("expected STATIC_PORT_HINT=8443 in static_fields, got %+v", staticByName["STATIC_PORT_HINT"])
			}
			if poisonRef, ok := staticByName["POISON_STATIC_REF"]; !ok || poisonRef["is_null"] != false || poisonRef["value_class"] != "RealInspectorServer$PoisonHolder" || !strings.HasPrefix(toStringValue(poisonRef["value_preview"]), "RealInspectorServer$PoisonHolder@") {
				t.Fatalf("expected safe ref preview for POISON_STATIC_REF without calling toString(), got %+v", staticByName["POISON_STATIC_REF"])
			}
			// Uninitialized class must NOT trigger <clinit>.
			boomInfoEnv, err := svc.GetJavaClassInfo(ctx, actor, site.ID, javainspector.ClassesInfoRequest{ClassName: "RealInspectorServer$UninitializedBoom"})
			if err != nil || boomInfoEnv.Status != "ok" {
				t.Fatalf("GetJavaClassInfo(RealInspectorServer$UninitializedBoom): env=%+v err=%v", boomInfoEnv, err)
			}
			boomFields, _ := toJSONMap(t, boomInfoEnv.Data)["static_fields"].([]any)
			foundBoomField := false
			for _, sf := range boomFields {
				if m, ok := sf.(map[string]any); ok && m["name"] == "BOMB" {
					foundBoomField = true
					if m["value_preview"] != "<uninitialized>" {
						t.Fatalf("expected <uninitialized> for UninitializedBoom.BOMB without triggering <clinit>, got %+v", m)
					}
				}
			}
			if !foundBoomField {
				t.Fatalf("expected BOMB static field in UninitializedBoom info, got %+v", boomFields)
			}

			bcEnv, err := svc.GetJavaClassBytecode(ctx, actor, site.ID, javainspector.ClassesBytecodeRequest{ClassName: "RealInspectorServer"})
			if err != nil || bcEnv.Status != "ok" {
				t.Fatalf("GetJavaClassBytecode(RealInspectorServer): env=%+v err=%v", bcEnv, err)
			}
			bcMap := toJSONMap(t, bcEnv.Data)
			b64, _ := bcMap["bytes_base64"].(string)
			rawClass, err := base64.StdEncoding.DecodeString(b64)
			if err != nil || len(rawClass) < 4 || rawClass[0] != 0xCA || rawClass[1] != 0xFE || rawClass[2] != 0xBA || rawClass[3] != 0xBE {
				t.Fatalf("expected valid CAFEBABE classfile bytecode, got len=%d err=%v", len(rawClass), err)
			}
			// Verify chunked bytecode reassembly matches full raw bytecode exactly.
			var assembled bytes.Buffer
			chunkOffset := 0
			chunkCount := 0
			for {
				chEnv, cerr := svc.GetJavaClassBytecode(ctx, actor, site.ID, javainspector.ClassesBytecodeRequest{
					ClassName:  "RealInspectorServer",
					Offset:     chunkOffset,
					ChunkBytes: 1024,
					MaxBytes:   2 * 1024 * 1024,
				})
				if cerr != nil || chEnv.Status != "ok" {
					t.Fatalf("GetJavaClassBytecode(chunk offset=%d): env=%+v err=%v", chunkOffset, chEnv, cerr)
				}
				chMap := toJSONMap(t, chEnv.Data)
				chB64, _ := chMap["bytes_base64"].(string)
				chRaw, derr := base64.StdEncoding.DecodeString(chB64)
				if derr != nil {
					t.Fatalf("decode chunk base64: %v", derr)
				}
				if gotTotal, _ := chMap["total_size"].(float64); int(gotTotal) != len(rawClass) {
					t.Fatalf("chunk total_size = %v, want %d", chMap["total_size"], len(rawClass))
				}
				if gotOff, _ := chMap["offset"].(float64); int(gotOff) != chunkOffset {
					t.Fatalf("chunk offset = %v, want %d", chMap["offset"], chunkOffset)
				}
				if gotLen, _ := chMap["chunk_length"].(float64); int(gotLen) != len(chRaw) {
					t.Fatalf("chunk_length = %v, want %d", chMap["chunk_length"], len(chRaw))
				}
				assembled.Write(chRaw)
				chunkOffset += len(chRaw)
				chunkCount++
				hasMore, _ := chMap["has_more"].(bool)
				if !hasMore {
					break
				}
				if chunkCount > 64 {
					t.Fatal("chunked bytecode loop exceeded safety limit")
				}
			}
			if chunkCount < 2 {
				t.Fatalf("expected at least 2 chunks for RealInspectorServer (len=%d), got %d", len(rawClass), chunkCount)
			}
			if !bytes.Equal(assembled.Bytes(), rawClass) {
				t.Fatalf("chunked bytecode reassembly mismatch: got %d bytes, want %d bytes", assembled.Len(), len(rawClass))
			}

			// Verify real CFR online decompile on RealInspectorServer when javagen runtime is present.
			decompileJavaGenDir := strings.TrimSpace(os.Getenv("NOONE_JAVAGEN_DIR"))
			if decompileJavaGenDir == "" {
				candidate := filepath.Join(repoRootForJavaExecTest(t), "build", "javagen")
				if _, statErr := os.Stat(filepath.Join(candidate, "javagen-cli.jar")); statErr == nil {
					decompileJavaGenDir = candidate
				}
			}
			if decompileJavaGenDir != "" {
				t.Setenv("NOONE_JAVAGEN_DIR", decompileJavaGenDir)
				if !target.isJDK8 && os.Getenv("JAVA_HOME") == "" {
					t.Setenv("JAVA_HOME", target.javaHome)
				}
				decEnv, decErr := svc.DecompileJavaClass(ctx, actor, site.ID, javainspector.ClassesDecompileRequest{
					ClassName: "RealInspectorServer",
				})
				if decErr != nil || decEnv == nil || decEnv.Status != "ok" {
					t.Fatalf("DecompileJavaClass(RealInspectorServer): env=%+v err=%v", decEnv, decErr)
				}
				decMap := toJSONMap(t, decEnv.Data)
				if decMap["decompiler"] != "cfr-0.152" {
					t.Fatalf("expected decompiler=cfr-0.152, got %+v", decMap["decompiler"])
				}
				srcCode, _ := decMap["source_code"].(string)
				if !strings.Contains(srcCode, "class RealInspectorServer") || !strings.Contains(srcCode, "plainStaticSecret999") || !strings.Contains(srcCode, "buildTestWar") {
					t.Fatalf("unexpected CFR decompile source for RealInspectorServer:\n%s", srcCode)
				}
				decSum := sha256.Sum256(rawClass)
				if decMap["sha256"] != hex.EncodeToString(decSum[:]) {
					t.Fatalf("decompile sha256 = %v, want %s", decMap["sha256"], hex.EncodeToString(decSum[:]))
				}
				if decB64, _ := decMap["bytes_base64"].(string); decB64 != b64 {
					t.Fatalf("decompile bytes_base64 mismatch with raw bytecode")
				}
				if proxyClassName != "" {
					_, decProxyErr := svc.DecompileJavaClass(ctx, actor, site.ID, javainspector.ClassesDecompileRequest{ClassName: proxyClassName})
					var jeDecProxy *javainspector.Error
					if !errors.As(decProxyErr, &jeDecProxy) || jeDecProxy.Code != "bytecode_unavailable" {
						t.Fatalf("expected bytecode_unavailable decompiling proxy %q, got %v", proxyClassName, decProxyErr)
					}
				}
			}

			if proxyClassName != "" {
				_, proxyErr := svc.GetJavaClassBytecode(ctx, actor, site.ID, javainspector.ClassesBytecodeRequest{ClassName: proxyClassName})
				var jeProxy *javainspector.Error
				if !errors.As(proxyErr, &jeProxy) || jeProxy.Code != "bytecode_unavailable" {
					t.Fatalf("expected bytecode_unavailable for proxy %q, got %v", proxyClassName, proxyErr)
				}
			}
			// 5b. Classpath scan on WAR (WEB-INF/classes, WEB-INF/lib/*.jar, META-INF/versions/17/).
			warSearch, err := svc.SearchJavaClasses(ctx, actor, site.ID, javainspector.ClassesSearchRequest{
				Pattern:  "demo.*",
				Match:    "glob",
				Source:   "classpath",
				PageSize: 50,
			})
			if err != nil || warSearch.Status != "ok" {
				t.Fatalf("SearchJavaClasses(WAR classpath): env=%+v err=%v", warSearch, err)
			}
			warClasses, _ := toJSONMap(t, warSearch.Data)["classes"].([]any)
			foundNames := map[string]bool{}
			for _, item := range warClasses {
				if m, ok := item.(map[string]any); ok {
					if cn, ok := m["class_name"].(string); ok {
						foundNames[cn] = true
					}
				}
			}
			for _, want := range []string{"demo.WarSample", "demo.InnerLibSample", "demo.MrSample"} {
				if !foundNames[want] {
					t.Fatalf("WAR/Multi-Release classpath scan missing %q; got %+v", want, foundNames)
				}
			}
			_, tooBigErr := svc.GetJavaClassBytecode(ctx, actor, site.ID, javainspector.ClassesBytecodeRequest{
				ClassName: "RealInspectorServer",
				MaxBytes:  16,
			})
			var jeBig *javainspector.Error
			if !errors.As(tooBigErr, &jeBig) || jeBig.Code != "bytecode_too_large" {
				t.Fatalf("expected bytecode_too_large for max_bytes=16, got %v", tooBigErr)
			}
			if jeBig.Details == nil || jeBig.Details["size"] == nil || jeBig.Details["sha256"] == "" {
				t.Fatalf("expected structured Details(size, sha256) on bytecode_too_large, got %+v", jeBig.Details)
			}

			// 6. ClassLoaders: tree + nonexistent loader_not_found.
			clTree, err := svc.InspectJavaClassloaders(ctx, actor, site.ID, javainspector.ClassloadersTreeRequest{})
			if err != nil || clTree.Status != "ok" {
				t.Fatalf("InspectJavaClassloaders: %v", err)
			}
			_, notFoundErr := svc.InspectJavaClassloaders(ctx, actor, site.ID, javainspector.ClassloadersTreeRequest{FocusLoaderID: "missing@0:0"})
			var jeCL *javainspector.Error
			if !errors.As(notFoundErr, &jeCL) || jeCL.Code != "loader_not_found" {
				t.Fatalf("expected loader_not_found, got %v", notFoundErr)
			}

			// 7. Heap: info, histogram, dump (+ allowed_roots denial + SHA-256 verification).
			heapInfo, err := svc.InspectJavaHeapInfo(ctx, actor, site.ID)
			if err != nil || heapInfo.Status != "ok" {
				t.Fatalf("InspectJavaHeapInfo: %v", err)
			}
			hiMap := toJSONMap(t, heapInfo.Data)
			if hiMap["pools_json"] == nil || hiMap["gc_json"] == nil {
				t.Fatalf("heap info missing pools_json/gc_json: %+v", hiMap)
			}
			histEnv, err := svc.HistogramJavaHeap(ctx, actor, site.ID, javainspector.HeapHistogramRequest{Top: 15})
			if err != nil || histEnv.Status != "ok" {
				t.Fatalf("HistogramJavaHeap: env=%+v err=%v", histEnv, err)
			}
			histMap := toJSONMap(t, histEnv.Data)
			if rows, _ := histMap["classes"].([]any); len(rows) == 0 {
				t.Fatalf("expected non-empty heap histogram classes, got %+v", histMap)
			}
			if _, ok := histMap["elapsed_ms"]; !ok {
				t.Fatalf("expected elapsed_ms in histogram response, got %+v", histMap)
			}
			// Also verify all_objects=false omits -all cleanly and ExecSitePlugin decompresses histogram JSON.
			liveOnly := false
			liveHistEnv, err := svc.HistogramJavaHeap(ctx, actor, site.ID, javainspector.HeapHistogramRequest{Top: 5, AllObjects: &liveOnly})
			if err != nil || liveHistEnv.Status != "ok" {
				t.Fatalf("HistogramJavaHeap(all_objects=false): env=%+v err=%v", liveHistEnv, err)
			}
			if allObj, _ := toJSONMap(t, liveHistEnv.Data)["all_objects"].(bool); allObj {
				t.Fatalf("expected all_objects=false in live histogram response")
			}
			execHist, err := svc.ExecSitePlugin(ctx, actor, site.ID, app.ExecSitePluginInput{
				BuiltinID: assets.PluginIDMemoryDump,
				Args:      map[string]string{"action": "histogram", "top": "5"},
				TimeoutMS: 30000,
			})
			if err != nil || execHist.Result["ok"] != "1" || execHist.Result["z"] != "raw" {
				t.Fatalf("ExecSitePlugin(java.memory_dump histogram) expected z=raw decompressed JSON, got resp=%+v err=%v", execHist, err)
			}
			var parsedExecHist map[string]any
			if err := json.Unmarshal([]byte(execHist.Result["d"]), &parsedExecHist); err != nil || parsedExecHist["classes"] == nil {
				t.Fatalf("ExecSitePlugin(java.memory_dump histogram) invalid JSON in d: err=%v d=%q", err, execHist.Result["d"])
			}

			dumpDir := t.TempDir()
			dumpPath := filepath.Join(dumpDir, "inspector.hprof")
			outsidePath := filepath.Join(t.TempDir(), "outside.hprof")
			_, permErr := svc.DumpJavaHeap(ctx, actor, site.ID, javainspector.HeapDumpRequest{
				Path:         outsidePath,
				AllowedRoots: []string{dumpDir},
			})
			var jePerm *javainspector.Error
			if !errors.As(permErr, &jePerm) || jePerm.Code != "permission_denied" {
				t.Fatalf("expected permission_denied for outside allowed_roots dump, got %v", permErr)
			}
			dumpEnv, err := svc.DumpJavaHeap(ctx, actor, site.ID, javainspector.HeapDumpRequest{
				Path:         dumpPath,
				AllowedRoots: []string{dumpDir},
			})
			if err != nil || dumpEnv.Status != "ok" {
				t.Fatalf("DumpJavaHeap: env=%+v err=%v", dumpEnv, err)
			}
			dumpBytes, err := os.ReadFile(dumpPath)
			if err != nil || len(dumpBytes) == 0 {
				t.Fatalf("expected non-empty hprof at %s, err=%v", dumpPath, err)
			}
			sum := sha256.Sum256(dumpBytes)
			dumpMap := toJSONMap(t, dumpEnv.Data)
			rawSHA, ok := dumpMap["sha256"].(string)
			if !ok {
				t.Fatalf("expected string sha256, got %T (%v)", dumpMap["sha256"], dumpMap["sha256"])
			}
			if gotSHA := strings.ToLower(strings.TrimSpace(rawSHA)); gotSHA != hex.EncodeToString(sum[:]) {
				t.Fatalf("dump sha256 mismatch: got %q want %q", gotSHA, hex.EncodeToString(sum[:]))
			}

			// 7b. Warm probe reuses java.code_exec.host, single connector slot holds all inspector+memdump+java_exec layers,
			// and loader_id from java.inspector works directly as java_exec parent.kind="loader".
			warmProbe, err := svc.ProbeJavaInspector(ctx, actor, site.ID)
			if err != nil || warmProbe.Status != "ok" {
				t.Fatalf("warm ProbeJavaInspector: env=%+v err=%v", warmProbe, err)
			}
			warmProbeMap := toJSONMap(t, warmProbe.Data)
			warmCaps, _ := warmProbeMap["capabilities"].(map[string]any)
			for _, capKey := range []string{
				"thread_mxbean", "deadlock_detection", "lock_details", "thread_cpu_time",
				"diagnostic_command", "heap_dump", "module_access_restricted",
				"classloader_classes_readable", "thread_locals_readable",
			} {
				if _, ok := warmCaps[capKey].(bool); !ok {
					t.Fatalf("warm ProbeJavaInspector missing bool capability %q: %+v", capKey, warmProbeMap)
				}
			}
			if warmProbeMap["java_home"] == "" {
				t.Fatalf("warm ProbeJavaInspector missing java_home: %+v", warmProbeMap)
			}

			clTreeMap := toJSONMap(t, clTree.Data)
			clRoots, _ := clTreeMap["roots"].([]any)
			targetLoaderNode := findLoaderNodeInTree(clRoots, func(node map[string]any) bool {
				lid, _ := node["loader_id"].(string)
				if lid == "" || lid == "bootstrap@0:0" {
					return false
				}
				srcs, _ := node["sources"].([]any)
				for _, s := range srcs {
					if str, ok := s.(string); ok && str == "system" {
						return true
					}
				}
				return false
			})
			if targetLoaderNode == nil {
				targetLoaderNode = findLoaderNodeInTree(clRoots, func(node map[string]any) bool {
					lid, _ := node["loader_id"].(string)
					return lid != "" && lid != "bootstrap@0:0"
				})
			}
			if targetLoaderNode == nil {
				t.Fatalf("no non-bootstrap classloader node found in tree: %+v", clTreeMap)
			}
			targetLoaderID, _ := targetLoaderNode["loader_id"].(string)

			loaderProbeClass := compileInspectorBytecodeHelper(t, target.javaHome, "LoaderParentProbe", `
public class LoaderParentProbe {
    public String run() {
        ClassLoader parent = LoaderParentProbe.class.getClassLoader().getParent();
        if (parent == null) return "bootstrap@0:0";
        ClassLoader gp = parent.getParent();
        int h = System.identityHashCode(parent);
        int ph = gp != null ? System.identityHashCode(gp) : 0;
        return parent.getClass().getName() + "@" + Integer.toHexString(h) + ":" + Integer.toHexString(ph);
    }
}
`)
			bcLoaderEnv, err := svc.RunJavaBytecode(ctx, actor, site.ID, app.JavaBytecodeRunInput{
				ClassBytesB64: base64.StdEncoding.EncodeToString(loaderProbeClass),
				ClassName:     "LoaderParentProbe",
				Method:        "run",
				Parent:        &javaexec.ParentSpec{Kind: "loader", LoaderID: targetLoaderID},
			})
			if err != nil || bcLoaderEnv == nil || bcLoaderEnv.Status != "ok" {
				t.Fatalf("RunJavaBytecode(parent.kind=loader %q): env=%+v err=%v", targetLoaderID, bcLoaderEnv, err)
			}
			if bcData, ok := bcLoaderEnv.Data.(app.JavaBytecodeRunData); !ok || bcData.Result != targetLoaderID {
				t.Fatalf("RunJavaBytecode(parent.kind=loader) got %+v, want loader_id=%q", bcLoaderEnv.Data, targetLoaderID)
			}
			bcMissingLoader, err := svc.RunJavaBytecode(ctx, actor, site.ID, app.JavaBytecodeRunInput{
				ClassBytesB64: base64.StdEncoding.EncodeToString(loaderProbeClass),
				ClassName:     "LoaderParentProbe",
				Method:        "run",
				Parent:        &javaexec.ParentSpec{Kind: "loader", LoaderID: "missing.Loader@deadbeef:0"},
			})
			if err != nil || bcMissingLoader == nil || bcMissingLoader.Status != "error" || bcMissingLoader.ErrorCode != "loader_not_found" {
				t.Fatalf("RunJavaBytecode(missing loader_id) expected loader_not_found: env=%+v err=%v", bcMissingLoader, err)
			}

			javagenDir := strings.TrimSpace(os.Getenv("NOONE_JAVAGEN_DIR"))
			if javagenDir == "" {
				candidate := filepath.Join(repoRootForJavaExecTest(t), "build", "javagen")
				if _, statErr := os.Stat(filepath.Join(candidate, "javagen-cli.jar")); statErr == nil {
					javagenDir = candidate
				}
			}
			if javagenDir != "" {
				t.Setenv("NOONE_JAVAGEN_DIR", javagenDir)
				if javagen.DefaultRunner().Status().Available {
					snipLoaderEnv, serr := svc.RunJavaSnippet(ctx, actor, site.ID, app.JavaSnippetRunInput{
						Template: "body",
						Body: `ClassLoader p = this.getClass().getClassLoader().getParent();
if (p == null) return "bootstrap@0:0";
ClassLoader gp = p.getParent();
return p.getClass().getName() + "@" + Integer.toHexString(System.identityHashCode(p)) + ":" + Integer.toHexString(gp != null ? System.identityHashCode(gp) : 0);`,
						Parent: &javaexec.ParentSpec{Kind: "loader", LoaderID: targetLoaderID},
					})
					if serr != nil || snipLoaderEnv == nil || snipLoaderEnv.Status != "ok" {
						t.Fatalf("RunJavaSnippet(parent.kind=loader %q): env=%+v err=%v", targetLoaderID, snipLoaderEnv, serr)
					}
					if sd, ok := snipLoaderEnv.Data.(app.JavaSnippetRunData); !ok || sd.Result != targetLoaderID {
						t.Fatalf("RunJavaSnippet(parent.kind=loader) got %+v, want loader_id=%q", snipLoaderEnv.Data, targetLoaderID)
					}
					snipBootEnv, serr := svc.RunJavaSnippet(ctx, actor, site.ID, app.JavaSnippetRunInput{
						Template: "body",
						Body:     `return "boot-ok";`,
						Parent:   &javaexec.ParentSpec{Kind: "loader", LoaderID: "bootstrap@0:0"},
					})
					if serr != nil || snipBootEnv == nil || snipBootEnv.Status != "ok" {
						t.Fatalf("RunJavaSnippet(parent.kind=loader bootstrap@0:0): env=%+v err=%v", snipBootEnv, serr)
					}
					snipMissingEnv, serr := svc.RunJavaSnippet(ctx, actor, site.ID, app.JavaSnippetRunInput{
						Template: "body",
						Body:     `return "x";`,
						Parent:   &javaexec.ParentSpec{Kind: "loader", LoaderID: "missing.Loader@deadbeef:0"},
					})
					if serr != nil || snipMissingEnv == nil || snipMissingEnv.Status != "error" || snipMissingEnv.ErrorCode != "loader_not_found" {
						t.Fatalf("RunJavaSnippet(missing loader_id) expected loader_not_found: env=%+v err=%v", snipMissingEnv, serr)
					}
				}
			}

			listedSingleSlot, err := svc.ListSitePlugins(ctx, actor, site.ID)
			if err != nil {
				t.Fatalf("ListSitePlugins after inspector + java_exec: %v", err)
			}
			if listedSingleSlot.ConnectorCacheCount != 1 {
				t.Fatalf("expected all inspector + memdump + java_exec layers consolidated into 1 connector slot, got connector_cache_count=%d (cache_count=%d)",
					listedSingleSlot.ConnectorCacheCount, listedSingleSlot.CacheCount)
			}
			var sawInspLoaded, sawMemLoaded, sawBcLoaded bool
			for _, b := range listedSingleSlot.Builtins {
				switch b.PluginID {
				case assets.PluginIDJavaInspector:
					sawInspLoaded = b.Loaded
				case assets.PluginIDMemoryDump:
					sawMemLoaded = b.Loaded
				case assets.PluginIDBytecodeLoader:
					sawBcLoaded = b.Loaded
				}
			}
			if !sawInspLoaded || !sawMemLoaded || !sawBcLoaded {
				t.Fatalf("expected inspector/memdump/bytecode Loaded=true via host layers, got inspector=%v memdump=%v bytecode=%v",
					sawInspLoaded, sawMemLoaded, sawBcLoaded)
			}

			// 8. Cascade unload java.inspector MUST leave java.memory_dump loaded.
			if _, err := svc.UnloadSitePlugin(ctx, actor, site.ID, assets.PluginIDJavaInspector); err != nil {
				t.Fatalf("UnloadSitePlugin(java.inspector): %v", err)
			}
			listedAfterUnload, err := svc.ListSitePlugins(ctx, actor, site.ID)
			if err != nil {
				t.Fatalf("ListSitePlugins after unload: %v", err)
			}
			foundMemDump := false
			foundInsp := false
			for _, b := range listedAfterUnload.Builtins {
				if b.PluginID == assets.PluginIDMemoryDump && b.Loaded {
					foundMemDump = true
				}
				if b.PluginID == assets.PluginIDJavaInspector && b.Loaded {
					foundInsp = true
				}
			}
			if !foundMemDump {
				t.Fatal("UnloadSitePlugin(java.inspector) unexpectedly evicted java.memory_dump")
			}
			if foundInsp {
				t.Fatal("UnloadSitePlugin(java.inspector) left java.inspector marked Loaded=true")
			}
			if listedAfterUnload.ConnectorCacheCount != 1 {
				t.Fatalf("expected host retained while java.memory_dump still loaded, got connector_cache_count=%d", listedAfterUnload.ConnectorCacheCount)
			}

			// Unloading remaining host layers reclaims the empty java.code_exec.host slot cleanly.
			if _, err := svc.UnloadSitePlugin(ctx, actor, site.ID, javaexec.SnippetPluginID); err != nil {
				t.Fatalf("UnloadSitePlugin(java.snippet): %v", err)
			}
			if _, err := svc.UnloadSitePlugin(ctx, actor, site.ID, assets.PluginIDBytecodeLoader); err != nil {
				t.Fatalf("UnloadSitePlugin(java.bytecode): %v", err)
			}
			if _, err := svc.UnloadSitePlugin(ctx, actor, site.ID, assets.PluginIDMemoryDump); err != nil {
				t.Fatalf("UnloadSitePlugin(java.memory_dump): %v", err)
			}
			listedAfterReclaim, err := svc.ListSitePlugins(ctx, actor, site.ID)
			if err != nil {
				t.Fatalf("ListSitePlugins after empty-host reclaim: %v", err)
			}
			if listedAfterReclaim.ConnectorCacheCount != 0 {
				t.Fatalf("expected empty java.code_exec.host reclaimed after unloading last layer, got connector_cache_count=%d", listedAfterReclaim.ConnectorCacheCount)
			}

			// 9. History persisted, entry_id filter works, and site cache summary incremented.
			histEntries, err := svc.ListJavaInspectorHistory(ctx, site.ID, store.JavaInspectorHistoryQuery{Limit: 20, IncludeResponse: "all"})
			if err != nil || len(histEntries) < 5 {
				t.Fatalf("expected persisted inspector history entries, got len=%d err=%v", len(histEntries), err)
			}
			byID, err := svc.ListJavaInspectorHistory(ctx, site.ID, store.JavaInspectorHistoryQuery{EntryID: histEntries[0].ID, IncludeResponse: "all"})
			if err != nil || len(byID) != 1 || byID[0].ID != histEntries[0].ID {
				t.Fatalf("ListJavaInspectorHistory(EntryID=%s): got len=%d err=%v", histEntries[0].ID, len(byID), err)
			}
			summary, err := svc.GetSiteCacheSummary(ctx, site.ID)
			if err != nil || summary.JavaInspector == 0 {
				t.Fatalf("expected non-zero SiteCacheSummary.JavaInspector, got %+v err=%v", summary, err)
			}
		})
	}
}

func toStringValue(v any) string {
	s, _ := v.(string)
	return s
}

func TestJavaInspectorUnsupportedRuntime(t *testing.T) {
	ctx := t.Context()
	svc, err := app.Open(app.Options{WorkspaceDir: t.TempDir()})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	site, err := svc.CreateSite(ctx, app.CreateSiteInput{Name: "PHP-Inspector", Runtime: "php"})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	_, probeErr := svc.ProbeJavaInspector(ctx, app.AdminActor(), site.ID)
	var je *javainspector.Error
	if !errors.As(probeErr, &je) || je.Code != "unsupported_runtime" {
		t.Fatalf("expected unsupported_runtime probing offline non-java site, got %v", probeErr)
	}
	_, histErr := svc.ListJavaInspectorHistory(ctx, site.ID, store.JavaInspectorHistoryQuery{Limit: 5})
	if !errors.As(histErr, &je) || je.Code != "unsupported_runtime" {
		t.Fatalf("expected unsupported_runtime listing history for non-java site, got %v", histErr)
	}
}
