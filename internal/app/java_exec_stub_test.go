package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"noone/internal/assets"
	"noone/internal/comm/ntlv"
	"noone/internal/javaclass"
	"noone/internal/javaexec"
	"noone/internal/javainspector"
)

func setupM2CompiledLayerOverrides(t *testing.T, jdk8Home string) []byte {
	t.Helper()
	setupM1CompiledLayerOverrides(t, jdk8Home)
	classesBytes := compilePluginJava15ToTemp(
		t,
		jdk8Home,
		"runtimes/plugins/java_inspector/java/JavaInspectorClassesPlugin.java",
		assets.JavaCodeExecMaxClassBytes,
	)
	prev := resolveJavaInspectorLayerOverride
	resolveJavaInspectorLayerOverride = func(layerID string) ([]byte, error) {
		if layerID == javainspector.InternalClassesID {
			return append([]byte(nil), classesBytes...), nil
		}
		return nil, nil
	}
	t.Cleanup(func() {
		resolveJavaInspectorLayerOverride = prev
	})
	return classesBytes
}

func compileJavaSourcesToDir(t *testing.T, javacBin, outDir string, sources map[string]string) {
	t.Helper()
	srcDir := t.TempDir()
	var paths []string
	for rel, code := range sources {
		p := filepath.Join(srcDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(code), 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	args := append([]string{"-source", "1.8", "-target", "1.8", "-d", outDir}, paths...)
	if out, err := exec.Command(javacBin, args...).CombinedOutput(); err != nil {
		t.Fatalf("javac sources failed: %v\n%s", err, string(out))
	}
}

func TestJavaInspectorClassesPluginBytecodeConstraints(t *testing.T) {
	jdk8 := findJDK8HomeForInstrumentTest(t)
	if jdk8 == "" {
		t.Skip("JDK 8 javac (-source 1.5 -target 1.5) required")
	}
	raw := compilePluginJava15ToTemp(
		t,
		jdk8,
		"runtimes/plugins/java_inspector/java/JavaInspectorClassesPlugin.java",
		assets.JavaCodeExecMaxClassBytes,
	)
	if _, fqcn, err := javaclass.RandomizeClassName(raw, "Plugin"); err != nil || fqcn == "" {
		t.Fatalf("RandomizeClassName(JavaInspectorClassesPlugin) failed: %v", err)
	}
	t.Logf("JavaInspectorClassesPlugin.class size=%d bytes (limit=%d)", len(raw), assets.JavaCodeExecMaxClassBytes)
}

func TestJavaInspectorMemoryBytecodeAndTamperCheckRealJVM(t *testing.T) {
	jdk8 := findJDK8HomeForInstrumentTest(t)
	setupM2CompiledLayerOverrides(t, jdk8)

	javagenDir := filepath.Join(repoRootDir(t), "build", "javagen")
	if _, err := os.Stat(filepath.Join(javagenDir, "javagen-cli.jar")); err != nil {
		t.Skipf("javagen-cli.jar not built at %s: %v", javagenDir, err)
	}
	t.Setenv("NOONE_JAVAGEN_DIR", javagenDir)

	jdk17 := findModernJDKHomeForInstrumentTest(t)
	t.Setenv("JAVA_HOME", jdk17)
	javac17 := filepath.Join(jdk17, "bin", "javac")

	targetV1 := compileJavaClassBytesForTest(t, javac17, "HotTarget",
		`public class HotTarget { public static String version() { return "disk-v1"; } }`)
	targetV2 := compileJavaClassBytesForTest(t, javac17, "HotTarget",
		`public class HotTarget { public static String version() { return "tampered-v2"; } }`)
	v2Sum := sha256.Sum256(targetV2)
	v2SHA := hex.EncodeToString(v2Sum[:])
	v1Sum := sha256.Sum256(targetV1)
	v1SHA := hex.EncodeToString(v1Sum[:])

	psk := bytes.Repeat([]byte{0x5a}, 32)
	endpoint := startInstrumentTestJVM(t, jdk17, psk, true, map[string][]byte{"HotTarget": targetV1})

	svc, err := Open(Options{WorkspaceDir: t.TempDir()})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	ctx := context.Background()
	site, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:             "M2-MemoryBytecode-JDK17",
		Runtime:          "java",
		Endpoint:         endpoint,
		PSKHex:           hex.EncodeToString(psk),
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	actor := AdminActor()

	// 1. Before bootstrap: bytecode_source="memory" MUST fail with capability_unavailable and MUST NOT implicitly bootstrap.
	if _, err := svc.GetJavaClassBytecode(ctx, actor, site.ID, javainspector.ClassesBytecodeRequest{
		ClassName:      "HotTarget",
		BytecodeSource: "memory",
	}); err == nil {
		t.Fatal("expected memory bytecode request before bootstrap to fail")
	} else if errorCodeOf(err) != "capability_unavailable" {
		t.Fatalf("expected capability_unavailable before bootstrap, got %v", err)
	}

	stAfterMemFail, err := svc.InspectJavaInstrumentation(ctx, actor, site.ID, JavaInstrumentStatusInput{})
	if err != nil || stAfterMemFail.Status != "ok" {
		t.Fatalf("InspectJavaInstrumentation failed: env=%+v err=%v", stAfterMemFail, err)
	}
	if m, ok := stAfterMemFail.Data.(map[string]any); !ok || strings.TrimSpace(ntlv.ScalarString(m["control_kind"])) != "none" {
		t.Fatalf("expected no implicit bootstrap after memory bytecode read, got %+v", stAfterMemFail.Data)
	}

	// 2. Before bootstrap: bytecode_source="auto" falls back cleanly to disk and reports effective_source="disk".
	autoEnv0, err := svc.GetJavaClassBytecode(ctx, actor, site.ID, javainspector.ClassesBytecodeRequest{
		ClassName:      "HotTarget",
		BytecodeSource: "auto",
	})
	if err != nil || autoEnv0.Status != "ok" {
		t.Fatalf("GetJavaClassBytecode(auto) before bootstrap failed: env=%+v err=%v", autoEnv0, err)
	}
	autoMap0, _ := autoEnv0.Data.(map[string]any)
	if autoMap0["effective_source"] != "disk" || autoMap0["memory_unavailable_reason"] == "" {
		t.Fatalf("expected effective_source=disk with memory_unavailable_reason, got %+v", autoMap0)
	}

	// 3. Bootstrap Instrumentation & HotSwap HotTarget from disk-v1 to tampered-v2.
	bootEnv, err := svc.ManageJavaInstrumentation(ctx, actor, site.ID, JavaInstrumentActionInput{
		Action:  "bootstrap",
		Channel: "attach",
	})
	if err != nil || bootEnv.Status != "ok" {
		t.Fatalf("bootstrap(attach) failed: env=%+v err=%v", bootEnv, err)
	}
	hsEnv, err := svc.ManageJavaInstrumentation(ctx, actor, site.ID, JavaInstrumentActionInput{
		Action:        "hotswap",
		ClassName:     "HotTarget",
		ClassBytesB64: base64.StdEncoding.EncodeToString(targetV2),
	})
	if err != nil || hsEnv.Status != "ok" {
		t.Fatalf("hotswap(tampered-v2) failed: env=%+v err=%v", hsEnv, err)
	}

	// 4. Chunked memory bytecode fetch uses snapshot cache consistently across offsets.
	var assembledMem bytes.Buffer
	offset := 0
	chunks := 0
	for {
		chEnv, cerr := svc.GetJavaClassBytecode(ctx, actor, site.ID, javainspector.ClassesBytecodeRequest{
			ClassName:      "HotTarget",
			BytecodeSource: "memory",
			Offset:         offset,
			ChunkBytes:     128,
			MaxBytes:       1024 * 1024,
		})
		if cerr != nil || chEnv.Status != "ok" {
			t.Fatalf("GetJavaClassBytecode(memory chunk offset=%d) failed: env=%+v err=%v", offset, chEnv, cerr)
		}
		cm, _ := chEnv.Data.(map[string]any)
		if cm["effective_source"] != "memory" || cm["memory_engine"] != "instrumentation" {
			t.Fatalf("expected effective_source=memory engine=instrumentation, got %+v", cm)
		}
		chunkB64, _ := cm["bytes_base64"].(string)
		rawChunk, derr := base64.StdEncoding.DecodeString(chunkB64)
		if derr != nil {
			t.Fatalf("decode chunk: %v", derr)
		}
		assembledMem.Write(rawChunk)
		offset += len(rawChunk)
		chunks++
		if hasMore, _ := cm["has_more"].(bool); !hasMore {
			break
		}
	}
	if chunks < 2 {
		t.Fatalf("expected >= 2 chunks for 128-byte chunking, got %d", chunks)
	}
	memSum := sha256.Sum256(assembledMem.Bytes())
	memSHA := hex.EncodeToString(memSum[:])
	if memSHA == v1SHA {
		t.Fatalf("expected live memory bytecode to differ from disk v1 after HotSwap")
	}
	// Note: JVMTI/Instrumentation retransform may strip or normalize minor attributes, or match v2 directly;
	// verify CFR decompile of the captured memory bytecode contains "tampered-v2".
	decMem, err := svc.DecompileJavaClass(ctx, actor, site.ID, javainspector.ClassesDecompileRequest{
		ClassName:      "HotTarget",
		BytecodeSource: "memory",
	})
	if err != nil || decMem.Status != "ok" {
		t.Fatalf("DecompileJavaClass(memory) failed: env=%+v err=%v", decMem, err)
	}
	decMemMap, _ := decMem.Data.(map[string]any)
	decMemSrc, _ := decMemMap["source_code"].(string)
	if !strings.Contains(decMemSrc, "tampered-v2") {
		t.Fatalf("expected memory CFR source to contain tampered-v2, got:\n%s", decMemMap["source_code"])
	}

	// 5. Verify raw tamper_check plugin action returns lightweight metadata without inline base64.
	call, err := svc.newRemotePluginClient(ctx, site.ID, 15*time.Second)
	if err != nil {
		t.Fatalf("newRemotePluginClient: %v", err)
	}
	defer call.cancel()
	tcArgs, err := javainspector.EncodeClassesTamperCheckArgs(javainspector.ClassesTamperCheckRequest{ClassName: "HotTarget"})
	if err != nil {
		t.Fatal(err)
	}
	tcResp, err := svc.invokeJavaExecHostLayer(call.ctx, call.site, call.keys, call.sess, javainspector.InternalClassesID, javainspector.PluginVer, tcArgs, 15000)
	if err != nil || !tcResp.OK {
		t.Fatalf("raw tamper_check RPC failed: resp=%+v err=%v", tcResp, err)
	}
	if compressed, ok := tcResp.Data["d"].([]byte); ok && len(compressed) > 16*1024 {
		t.Fatalf("tamper_check payload unexpectedly large (%d bytes); must be lightweight metadata", len(compressed))
	}
	tcDecoded, _, _, err := javainspector.DecodeJSONPayload(tcResp.Data)
	if err != nil {
		t.Fatalf("DecodeJSONPayload(tamper_check): %v", err)
	}
	if _, hasB64 := tcDecoded["bytes_base64"]; hasB64 {
		t.Fatal("tamper_check must not inline bytecode base64")
	}
	if tcDecoded["tampered"] != true {
		t.Fatalf("expected tampered=true, got %+v", tcDecoded)
	}

	// 6. Verify CompareJavaClassBytecode produces full tamper metadata + both decompiled sources.
	cmpEnv, err := svc.CompareJavaClassBytecode(ctx, actor, site.ID, javainspector.ClassesTamperCheckRequest{
		ClassName: "HotTarget",
	})
	if err != nil || cmpEnv.Status != "ok" {
		t.Fatalf("CompareJavaClassBytecode failed: env=%+v err=%v", cmpEnv, err)
	}
	cmpMap, _ := cmpEnv.Data.(map[string]any)
	if cmpMap["tampered"] != true || cmpMap["memory_available"] != true || cmpMap["disk_available"] != true {
		t.Fatalf("unexpected CompareJavaClassBytecode flags: %+v", cmpMap)
	}
	if cmpMap["disk_sha256"] != v1SHA {
		t.Fatalf("expected disk_sha256=%s, got %v (v2=%s)", v1SHA, cmpMap["disk_sha256"], v2SHA)
	}
	memSrc, _ := cmpMap["memory_source"].(string)
	diskSrc, _ := cmpMap["disk_source"].(string)
	if !strings.Contains(memSrc, "tampered-v2") || !strings.Contains(diskSrc, "disk-v1") {
		t.Fatalf("expected memory_source=tampered-v2 and disk_source=disk-v1;\nmemory:\n%s\ndisk:\n%s", memSrc, diskSrc)
	}
}

func TestJavaExecStubMultiRoundRealJVM(t *testing.T) {
	jdk8 := findJDK8HomeForInstrumentTest(t)
	setupM2CompiledLayerOverrides(t, jdk8)

	javagenDir := filepath.Join(repoRootDir(t), "build", "javagen")
	if _, err := os.Stat(filepath.Join(javagenDir, "javagen-cli.jar")); err != nil {
		t.Skipf("javagen-cli.jar not built at %s: %v", javagenDir, err)
	}
	t.Setenv("NOONE_JAVAGEN_DIR", javagenDir)

	jdk17 := findModernJDKHomeForInstrumentTest(t)
	t.Setenv("JAVA_HOME", jdk17)
	javac17 := filepath.Join(jdk17, "bin", "javac")

	// Compile isolated business classes into a separate directory (NOT on JVM system classpath)
	// and expose them solely through a custom URLClassLoader in the target JVM.
	bizClassesDir := t.TempDir()
	compileJavaSourcesToDir(t, javac17, bizClassesDir, map[string]string{
		"biz/core/DomainEnum.java": `package biz.core;
public enum DomainEnum { ALPHA, BETA; }`,
		"biz/core/Marker.java": `package biz.core;
import java.lang.annotation.Retention;
import java.lang.annotation.RetentionPolicy;
@Retention(RetentionPolicy.RUNTIME)
public @interface Marker { String tag() default "v1"; }`,
		"biz/core/BaseRepo.java": `package biz.core;
public class BaseRepo<T extends CharSequence> {
    public T identity(T v) { return v; }
}`,
		"biz/core/Handler.java": `package biz.core;
public interface Handler {
    String handle(String input);
    default String ping() { return "pong-default"; }
    static int ver() { return 42; }
}`,
		"biz/ext/Receipt.java": `package biz.ext;
public class Receipt {
    private final String text;
    public Receipt(String text) { this.text = text; }
    public String summary() { return text; }
}`,
		"biz/svc/OrderContainer.java": `package biz.svc;
import biz.core.DomainEnum;
public class OrderContainer {
    public static class Item {
        private final String name;
        private final DomainEnum mode;
        public Item(String name, DomainEnum mode) { this.name = name; this.mode = mode; }
        public String describe() { return name + ":" + mode.name(); }
    }
}`,
		"biz/svc/OrderService.java": `package biz.svc;
import biz.core.BaseRepo;
import biz.core.DomainEnum;
import biz.core.Handler;
import biz.core.Marker;
import biz.ext.Receipt;
@Marker(tag = "orders")
public class OrderService extends BaseRepo<String> implements Handler {
    public String handle(String input) { return identity(input); }
    public OrderContainer.Item createItem(String name, DomainEnum mode) { return new OrderContainer.Item(name, mode); }
    public Receipt checkout(OrderContainer.Item item) { return new Receipt("receipt:" + item.describe()); }
}`,
		"biz/svc/ExplodingClinit.java": `package biz.svc;
public class ExplodingClinit {
    static {
        if (Boolean.TRUE.booleanValue()) {
            throw new AssertionError("ExplodingClinit.<clinit> must not run during stub_metadata");
        }
    }
    public static String unreachable() { return "boom"; }
}`,
		"biz/svc/BombTracker.java": `package biz.svc;
public class BombTracker {
    public static volatile boolean emptyEnumTriggered = false;
    public static volatile boolean annEnumTriggered = false;
}`,
		"biz/svc/EmptyBombEnum.java": `package biz.svc;
public enum EmptyBombEnum {
    ;
    static {
        BombTracker.emptyEnumTriggered = true;
    }
    public static String ping() { return "empty-enum"; }
}`,
		"biz/svc/BombEnum.java": `package biz.svc;
public enum BombEnum {
    ALPHA, BETA;
    static {
        BombTracker.annEnumTriggered = true;
    }
}`,
		"biz/svc/BombAnn.java": `package biz.svc;
import java.lang.annotation.Retention;
import java.lang.annotation.RetentionPolicy;
@Retention(RetentionPolicy.RUNTIME)
public @interface BombAnn {
    BombEnum mode() default BombEnum.ALPHA;
}`,
	})

	psk := bytes.Repeat([]byte{0x6b}, 32)
	// Start standard instrument server with HotTarget on system CP, then mount bizClassesDir in an isolated URLClassLoader on a daemon thread's TCCL.
	hotV1 := compileJavaClassBytesForTest(t, javac17, "HotTarget", `public class HotTarget { public static String version() { return "ok"; } }`)
	endpoint := startInstrumentTestJVM(t, jdk17, psk, true, map[string][]byte{"HotTarget": hotV1})

	svc, err := Open(Options{WorkspaceDir: t.TempDir()})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	ctx := context.Background()
	site, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:             "M2-AutoStub-JDK17",
		Runtime:          "java",
		Endpoint:         endpoint,
		PSKHex:           hex.EncodeToString(psk),
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	actor := AdminActor()

	// Mount isolated URLClassLoader inside the target JVM (not system classpath) and discover its loader_id.
	escapedDir := strings.ReplaceAll(strings.ReplaceAll(bizClassesDir, `\`, `\\`), `"`, `\"`)
	mountEnv, err := svc.RunJavaSnippet(ctx, actor, site.ID, JavaSnippetRunInput{
		Template: "body",
		Imports:  []string{"java.io.File", "java.net.URL", "java.net.URLClassLoader"},
		Body: `final URLClassLoader bizCL = new URLClassLoader(new URL[]{ new File("` + escapedDir + `").toURI().toURL() }, ClassLoader.getSystemClassLoader());
Class.forName("biz.svc.OrderService", false, bizCL);
Class.forName("biz.svc.ExplodingClinit", false, bizCL);
Class.forName("biz.svc.EmptyBombEnum", false, bizCL);
Class.forName("biz.svc.BombAnn", false, bizCL);
Thread worker = new Thread(new Runnable() {
    public void run() {
        try { Thread.sleep(600000L); } catch (InterruptedException ignored) {}
    }
}, "m2-biz-loader-thread");
worker.setContextClassLoader(bizCL);
worker.setDaemon(true);
worker.start();
ClassLoader gp = bizCL.getParent();
return bizCL.getClass().getName() + "@" + Integer.toHexString(System.identityHashCode(bizCL)) + ":" + Integer.toHexString(gp != null ? System.identityHashCode(gp) : 0);`,
	})
	if err != nil || mountEnv.Status != "ok" {
		t.Fatalf("mount bizCL failed: env=%+v err=%v", mountEnv, err)
	}
	mountData, ok := mountEnv.Data.(JavaSnippetRunData)
	if !ok || mountData.Result == "" {
		t.Fatalf("unexpected mountEnv data: %+v", mountEnv.Data)
	}
	bizLoaderID := mountData.Result

	// 1. With auto_stub=false, snippet referencing isolated biz.* types fails with unresolved_types.
	autoFalse := false
	snippetImports := []string{"biz.core.*", "biz.svc.*"}
	snippetBody := `OrderService svc = new OrderService();
OrderContainer.Item item = svc.createItem("book", DomainEnum.BETA);
String handled = svc.handle("ok");
String receipt = svc.checkout(item).summary();
return receipt + "|" + handled + "|" + svc.ping() + "|" + Handler.ver();`

	failEnv, err := svc.CompileJavaSnippet(ctx, actor, site.ID, JavaSnippetCompileInput{
		Template: "body",
		Imports:  snippetImports,
		Body:     snippetBody,
		Parent:   &javaexec.ParentSpec{Kind: "loader", LoaderID: bizLoaderID},
		AutoStub: &autoFalse,
	})
	if err != nil {
		t.Fatalf("CompileJavaSnippet(auto_stub=false) unexpected RPC error: %v", err)
	}
	if failEnv.Status != "error" || failEnv.ErrorCode != "compile_error" {
		t.Fatalf("expected compile_error with auto_stub=false, got %+v", failEnv)
	}
	failData, _ := failEnv.Data.(*JavaSnippetCompileData)
	if failData == nil || len(failData.UnresolvedTypes) == 0 {
		t.Fatalf("expected non-empty unresolved_types when auto_stub=false, got %+v", failEnv.Data)
	}

	// 2. With default auto_stub=true and NO manual classpath_jar_b64, multi-round auto-stub resolves
	// wildcard imports, generics, inner class, enum, interface default/static methods, and chained Receipt,
	// compiles via ECJ, and executes on target JVM under bizLoaderID.
	runEnv, err := svc.RunJavaSnippet(ctx, actor, site.ID, JavaSnippetRunInput{
		Template: "body",
		Imports:  snippetImports,
		Body:     snippetBody,
		Parent:   &javaexec.ParentSpec{Kind: "loader", LoaderID: bizLoaderID},
	})
	if err != nil || runEnv.Status != "ok" {
		t.Fatalf("RunJavaSnippet(auto_stub default true) failed: env=%+v err=%v", runEnv, err)
	}
	runData, ok := runEnv.Data.(JavaSnippetRunData)
	if !ok {
		t.Fatalf("expected JavaSnippetRunData, got %T", runEnv.Data)
	}
	wantResult := "receipt:book:BETA|ok|pong-default|42"
	if runData.Result != wantResult {
		t.Fatalf("RunJavaSnippet result = %q, want %q (compile=%+v)", runData.Result, wantResult, runData.Compile)
	}
	if len(runData.Compile.GeneratedStubClasses) == 0 {
		t.Fatalf("expected non-empty generated_stub_classes, got %+v", runData.Compile)
	}
	foundOrderSvc := false
	foundReceipt := false
	for _, cn := range runData.Compile.GeneratedStubClasses {
		if cn == "biz.svc.OrderService" {
			foundOrderSvc = true
		}
		if cn == "biz.ext.Receipt" {
			foundReceipt = true
		}
	}
	if !foundOrderSvc || !foundReceipt {
		t.Fatalf("expected biz.svc.OrderService and biz.ext.Receipt in generated_stub_classes, got %v", runData.Compile.GeneratedStubClasses)
	}

	// 3. Verify GetJavaClassStubMetadata returns structured metadata including generics, inner classes, enums, annotations, default methods.
	stubMetaEnv, err := svc.GetJavaClassStubMetadata(ctx, actor, site.ID, javainspector.ClassesStubMetadataRequest{
		ClassName:  "biz.svc.OrderService",
		LoaderID:   bizLoaderID,
		MaxDepth:   2,
		MaxClasses: 128,
	})
	if err != nil || stubMetaEnv.Status != "ok" {
		t.Fatalf("GetJavaClassStubMetadata failed: env=%+v err=%v", stubMetaEnv, err)
	}
	stubMetaMap, _ := stubMetaEnv.Data.(map[string]any)
	rawStubClasses, _ := stubMetaMap["classes"].([]any)
	if len(rawStubClasses) < 4 {
		t.Fatalf("expected >= 4 transitive stub classes, got %+v", stubMetaMap)
	}

	// 4. Verify ExplodingClinit, EmptyBombEnum, and BombAnn (with BombEnum default) NEVER trigger <clinit>.
	clinitCompile, err := svc.CompileJavaSnippet(ctx, actor, site.ID, JavaSnippetCompileInput{
		Template: "body",
		Imports:  []string{"biz.svc.ExplodingClinit"},
		Body:     `return ExplodingClinit.unreachable();`,
		Parent:   &javaexec.ParentSpec{Kind: "loader", LoaderID: bizLoaderID},
	})
	if err != nil || clinitCompile.Status != "ok" {
		t.Fatalf("CompileJavaSnippet(ExplodingClinit) should succeed without triggering <clinit>: env=%+v err=%v", clinitCompile, err)
	}

	bombMetaEnv, err := svc.GetJavaClassStubMetadata(ctx, actor, site.ID, javainspector.ClassesStubMetadataRequest{
		ClassNames: []string{"biz.svc.EmptyBombEnum", "biz.svc.BombAnn"},
		LoaderID:   bizLoaderID,
		MaxDepth:   2,
		MaxClasses: 128,
	})
	if err != nil || bombMetaEnv.Status != "ok" {
		t.Fatalf("GetJavaClassStubMetadata(EmptyBombEnum, BombAnn) failed: env=%+v err=%v", bombMetaEnv, err)
	}
	bombMetaMap, _ := bombMetaEnv.Data.(map[string]any)
	bombClasses, _ := bombMetaMap["classes"].([]any)
	sawEnumDefault := false
	for _, rawCls := range bombClasses {
		clsObj, _ := rawCls.(map[string]any)
		if cn, _ := clsObj["class_name"].(string); cn == "biz.svc.BombAnn" {
			methods, _ := clsObj["methods"].([]any)
			for _, rawM := range methods {
				mObj, _ := rawM.(map[string]any)
				if mn, _ := mObj["name"].(string); mn == "mode" {
					dk, _ := mObj["default_kind"].(string)
					dv, _ := mObj["default_value"].(string)
					if dk == "enum" && dv == "ALPHA" {
						sawEnumDefault = true
					}
				}
			}
		}
	}
	if !sawEnumDefault {
		t.Fatalf("expected BombAnn.mode() bytecode AnnotationDefault enum=ALPHA without reflection init, got %+v", bombMetaMap)
	}

	annCompile, err := svc.CompileJavaSnippet(ctx, actor, site.ID, JavaSnippetCompileInput{
		Template: "class",
		Source: `import biz.svc.BombAnn;
import biz.svc.EmptyBombEnum;
@BombAnn
public class BombUser {
    public EmptyBombEnum ref;
    public String toString() { return EmptyBombEnum.ping(); }
}`,
		ClassName: "BombUser",
		Parent:    &javaexec.ParentSpec{Kind: "loader", LoaderID: bizLoaderID},
	})
	if err != nil || annCompile.Status != "ok" {
		t.Fatalf("CompileJavaSnippet(BombAnn/EmptyBombEnum) failed: env=%+v err=%v", annCompile, err)
	}

	clinitCheckEnv, err := svc.RunJavaSnippet(ctx, actor, site.ID, JavaSnippetRunInput{
		Template: "body",
		Imports:  []string{"biz.svc.BombTracker"},
		Body:     `return BombTracker.emptyEnumTriggered + ":" + BombTracker.annEnumTriggered;`,
		Parent:   &javaexec.ParentSpec{Kind: "loader", LoaderID: bizLoaderID},
	})
	if err != nil || clinitCheckEnv.Status != "ok" {
		t.Fatalf("BombTracker check failed: env=%+v err=%v", clinitCheckEnv, err)
	}
	if td, ok := clinitCheckEnv.Data.(JavaSnippetRunData); !ok || td.Result != "false:false" {
		t.Fatalf("expected neither EmptyBombEnum nor BombEnum initialized (false:false), got %+v", clinitCheckEnv.Data)
	}
}

func TestJavaInspectorChunkedMemoryInterleavedTamperCheckRealJVM(t *testing.T) {
	jdk8 := findJDK8HomeForInstrumentTest(t)
	setupM2CompiledLayerOverrides(t, jdk8)

	jdk17 := findModernJDKHomeForInstrumentTest(t)
	t.Setenv("JAVA_HOME", jdk17)
	javac17 := filepath.Join(jdk17, "bin", "javac")

	chunkTargetV1 := compileJavaClassBytesForTest(t, javac17, "HotTarget", `
public class HotTarget {
    public static String version() { return "chunk-target-v1"; }
    public static String a() { return "alpha-0123456789"; }
    public static String b() { return "beta-0123456789"; }
    public static String c() { return "gamma-0123456789"; }
    public static String d() { return "delta-0123456789"; }
}`)

	psk := bytes.Repeat([]byte{0x8d}, 32)
	endpoint := startInstrumentTestJVM(t, jdk17, psk, true, map[string][]byte{"HotTarget": chunkTargetV1})

	svc, err := Open(Options{WorkspaceDir: t.TempDir()})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	ctx := context.Background()
	site, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:             "M2-ChunkInterleave-JDK17",
		Runtime:          "java",
		Endpoint:         endpoint,
		PSKHex:           hex.EncodeToString(psk),
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	actor := AdminActor()

	bootEnv, err := svc.ManageJavaInstrumentation(ctx, actor, site.ID, JavaInstrumentActionInput{
		Action:  "bootstrap",
		Channel: "attach",
	})
	if err != nil || bootEnv.Status != "ok" {
		t.Fatalf("bootstrap(attach) failed: env=%+v err=%v", bootEnv, err)
	}

	// Read first chunk of an unwarmed class (writes snapshot to memorySnapshots cache).
	ch0Env, err := svc.GetJavaClassBytecode(ctx, actor, site.ID, javainspector.ClassesBytecodeRequest{
		ClassName:      "HotTarget",
		BytecodeSource: "memory",
		Offset:         0,
		ChunkBytes:     128,
		MaxBytes:       1024 * 1024,
	})
	if err != nil || ch0Env.Status != "ok" {
		t.Fatalf("GetJavaClassBytecode(chunk 0) failed: env=%+v err=%v", ch0Env, err)
	}
	ch0Map, _ := ch0Env.Data.(map[string]any)
	totalSize, _ := ch0Map["total_size"].(int)
	expectedSHA, _ := ch0Map["sha256"].(string)
	hasMore, _ := ch0Map["has_more"].(bool)
	if !hasMore || totalSize <= 128 || expectedSHA == "" {
		t.Fatalf("expected multi-chunk HotTarget bytecode, got %+v", ch0Map)
	}
	firstB64, _ := ch0Map["bytes_base64"].(string)
	firstBytes, err := base64.StdEncoding.DecodeString(firstB64)
	if err != nil {
		t.Fatalf("decode chunk 0 base64: %v", err)
	}
	var assembled bytes.Buffer
	assembled.Write(firstBytes)
	offset := len(firstBytes)

	// Interleave >8 tamper_check requests across distinct classes so any snapshot cache write by tamper_check would evict HotTarget.
	call, err := svc.newRemotePluginClient(ctx, site.ID, 15*time.Second)
	if err != nil {
		t.Fatalf("newRemotePluginClient: %v", err)
	}
	defer call.cancel()
	interleaveClasses := []string{
		"java.lang.String", "java.lang.Object", "java.lang.Integer", "java.lang.Long",
		"java.lang.Double", "java.lang.Boolean", "java.lang.Byte", "java.lang.Short",
		"java.lang.Character", "HotTarget",
	}
	for _, cn := range interleaveClasses {
		tcArgs, terr := javainspector.EncodeClassesTamperCheckArgs(javainspector.ClassesTamperCheckRequest{ClassName: cn})
		if terr != nil {
			t.Fatal(terr)
		}
		tcResp, rerr := svc.invokeJavaExecHostLayer(call.ctx, call.site, call.keys, call.sess, javainspector.InternalClassesID, javainspector.PluginVer, tcArgs, 15000)
		if rerr != nil || !tcResp.OK {
			t.Fatalf("interleaved tamper_check(%s) failed: resp=%+v err=%v", cn, tcResp, rerr)
		}
	}

	// Continue fetching remaining chunks of HotTarget and verify total length & SHA-256 remain strictly consistent.
	for hasMore {
		chEnv, cerr := svc.GetJavaClassBytecode(ctx, actor, site.ID, javainspector.ClassesBytecodeRequest{
			ClassName:      "HotTarget",
			BytecodeSource: "memory",
			Offset:         offset,
			ChunkBytes:     128,
			MaxBytes:       1024 * 1024,
		})
		if cerr != nil || chEnv.Status != "ok" {
			t.Fatalf("GetJavaClassBytecode(offset=%d) failed: env=%+v err=%v", offset, chEnv, cerr)
		}
		cm, _ := chEnv.Data.(map[string]any)
		if gotSHA, _ := cm["sha256"].(string); gotSHA != expectedSHA {
			t.Fatalf("chunk sha256 drifted after interleaved tamper_check: got %q, want %q", gotSHA, expectedSHA)
		}
		chunkB64, _ := cm["bytes_base64"].(string)
		chunkRaw, derr := base64.StdEncoding.DecodeString(chunkB64)
		if derr != nil {
			t.Fatalf("decode chunk base64: %v", derr)
		}
		assembled.Write(chunkRaw)
		offset += len(chunkRaw)
		hasMore, _ = cm["has_more"].(bool)
	}
	if assembled.Len() != totalSize {
		t.Fatalf("assembled length = %d, want %d", assembled.Len(), totalSize)
	}
	sum := sha256.Sum256(assembled.Bytes())
	if got := hex.EncodeToString(sum[:]); got != expectedSHA {
		t.Fatalf("assembled sha256 = %s, want %s", got, expectedSHA)
	}
}

func TestJavaInspectorMemoryBytecodeJVMTIJNARealJVM(t *testing.T) {
	jdk8 := findJDK8HomeForInstrumentTest(t)
	setupM2CompiledLayerOverrides(t, jdk8)

	javagenDir := filepath.Join(repoRootDir(t), "build", "javagen")
	if _, err := os.Stat(filepath.Join(javagenDir, "javagen-cli.jar")); err != nil {
		t.Skipf("javagen-cli.jar not built at %s: %v", javagenDir, err)
	}
	t.Setenv("NOONE_JAVAGEN_DIR", javagenDir)

	jdk17 := findModernJDKHomeForInstrumentTest(t)
	t.Setenv("JAVA_HOME", jdk17)
	javac17 := filepath.Join(jdk17, "bin", "javac")

	targetV1 := compileJavaClassBytesForTest(t, javac17, "HotTarget",
		`public class HotTarget { public static String version() { return "jvmti-disk-v1"; } }`)
	targetV2 := compileJavaClassBytesForTest(t, javac17, "HotTarget",
		`public class HotTarget { public static String version() { return "jvmti-mem-v2"; } }`)

	psk := bytes.Repeat([]byte{0x7c}, 32)
	endpoint := startInstrumentTestJVM(t, jdk17, psk, false, map[string][]byte{"HotTarget": targetV1})

	svc, err := Open(Options{WorkspaceDir: t.TempDir()})
	if err != nil {
		t.Fatalf("app.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })

	ctx := context.Background()
	site, err := svc.CreateSite(ctx, CreateSiteInput{
		Name:             "M2-JVMTI-MemoryBytecode-JDK17",
		Runtime:          "java",
		Endpoint:         endpoint,
		PSKHex:           hex.EncodeToString(psk),
		TrafficProfileID: "nnep-http-raw-v1",
	})
	if err != nil {
		t.Fatalf("CreateSite: %v", err)
	}
	actor := AdminActor()

	bootEnv, err := svc.ManageJavaInstrumentation(ctx, actor, site.ID, JavaInstrumentActionInput{
		Action:  "bootstrap",
		Channel: "jvmti_jna",
	})
	if err != nil || bootEnv.Status != "ok" {
		t.Fatalf("bootstrap(jvmti_jna) failed: env=%+v err=%v", bootEnv, err)
	}
	hsEnv, err := svc.ManageJavaInstrumentation(ctx, actor, site.ID, JavaInstrumentActionInput{
		Action:        "hotswap",
		ClassName:     "HotTarget",
		ClassBytesB64: base64.StdEncoding.EncodeToString(targetV2),
	})
	if err != nil || hsEnv.Status != "ok" {
		t.Fatalf("jvmti hotswap failed: env=%+v err=%v", hsEnv, err)
	}

	cmpEnv, err := svc.CompareJavaClassBytecode(ctx, actor, site.ID, javainspector.ClassesTamperCheckRequest{
		ClassName: "HotTarget",
	})
	if err != nil || cmpEnv.Status != "ok" {
		t.Fatalf("CompareJavaClassBytecode(jvmti_jna) failed: env=%+v err=%v", cmpEnv, err)
	}
	cmpMap, _ := cmpEnv.Data.(map[string]any)
	if cmpMap["tampered"] != true || cmpMap["memory_engine"] != "jvmti_jna" {
		t.Fatalf("expected tampered=true and memory_engine=jvmti_jna, got %+v", cmpMap)
	}
	memSrc, _ := cmpMap["memory_source"].(string)
	diskSrc, _ := cmpMap["disk_source"].(string)
	if !strings.Contains(memSrc, "jvmti-mem-v2") || !strings.Contains(diskSrc, "jvmti-disk-v1") {
		t.Fatalf("expected jvmti-mem-v2 vs jvmti-disk-v1;\nmemory:\n%s\ndisk:\n%s", memSrc, diskSrc)
	}
}
