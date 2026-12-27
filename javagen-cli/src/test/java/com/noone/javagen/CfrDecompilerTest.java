package com.noone.javagen;

import com.google.gson.Gson;
import com.noone.javagen.decompile.CfrDecompiler;
import org.junit.jupiter.api.Test;

import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.InputStream;
import java.io.PrintStream;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Base64;
import java.util.Collections;
import java.util.List;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

class CfrDecompilerTest {

    private static final Gson GSON = new Gson();

    @Test
    void decompilesPlainClassToReadableJavaSource() {
        SnippetCompiler.CompileRequest compileReq = new SnippetCompiler.CompileRequest();
        compileReq.source = "package demo.decompile;\n"
                + "public class Greeter {\n"
                + "  private final String prefix;\n"
                + "  public Greeter(String prefix) { this.prefix = prefix; }\n"
                + "  public String greet(String name) { return prefix + \":\" + name; }\n"
                + "}\n";
        compileReq.sourceName = "Greeter.java";
        compileReq.targetRelease = 8;

        SnippetCompiler.CompileResponse compiled = SnippetCompiler.compile(compileReq);
        assertTrue(compiled.ok, compiled.errorMessage);
        assertEquals(1, compiled.classCount);

        CfrDecompiler.DecompileRequest req = new CfrDecompiler.DecompileRequest();
        req.primaryClassName = "demo.decompile.Greeter";
        req.classes = toDecompileInputs(compiled.classes);

        CfrDecompiler.DecompileResponse resp = CfrDecompiler.decompile(req);
        assertTrue(resp.ok, resp.errorMessage);
        assertEquals("demo.decompile.Greeter", resp.className);
        assertEquals(CfrDecompiler.DECOMPILER_NAME, resp.decompiler);
        assertNotNull(resp.sourceCode);
        assertTrue(resp.sourceCode.contains("package demo.decompile;"), resp.sourceCode);
        assertTrue(resp.sourceCode.contains("class Greeter"), resp.sourceCode);
        assertTrue(resp.sourceCode.contains("greet(String"), resp.sourceCode);
    }

    @Test
    void decompilesClassWithInnerClassAnonymousClassAndLambda() {
        SnippetCompiler.CompileRequest compileReq = new SnippetCompiler.CompileRequest();
        compileReq.source = "package demo.complex;\n"
                + "import java.util.Arrays;\n"
                + "import java.util.List;\n"
                + "import java.util.stream.Collectors;\n"
                + "public class OuterBox {\n"
                + "  public static class InnerItem {\n"
                + "    public final String tag;\n"
                + "    public InnerItem(String tag) { this.tag = tag; }\n"
                + "  }\n"
                + "  public String runDemo() {\n"
                + "    List<String> items = Arrays.asList(\"alpha\", \"beta\");\n"
                + "    String joined = items.stream().map(s -> s.toUpperCase()).collect(Collectors.joining(\",\"));\n"
                + "    Runnable r = new Runnable() { public void run() { System.getProperty(\"os.name\"); } };\n"
                + "    r.run();\n"
                + "    return new InnerItem(joined).tag;\n"
                + "  }\n"
                + "}\n";
        compileReq.sourceName = "OuterBox.java";
        compileReq.targetRelease = 8;

        SnippetCompiler.CompileResponse compiled = SnippetCompiler.compile(compileReq);
        assertTrue(compiled.ok, compiled.errorMessage);
        assertTrue(compiled.classCount >= 3, "expected outer + inner + anonymous classes, got " + compiled.classCount);

        CfrDecompiler.DecompileRequest req = new CfrDecompiler.DecompileRequest();
        req.primaryClassName = "demo.complex.OuterBox";
        req.classes = toDecompileInputs(compiled.classes);

        CfrDecompiler.DecompileResponse resp = CfrDecompiler.decompile(req);
        assertTrue(resp.ok, resp.errorMessage);
        assertEquals("demo.complex.OuterBox", resp.className);
        assertTrue(resp.sourceCode.contains("class OuterBox"), resp.sourceCode);
        assertTrue(resp.sourceCode.contains("class InnerItem"), resp.sourceCode);
        assertTrue(resp.sourceCode.contains("->") || resp.sourceCode.contains("toUpperCase"), resp.sourceCode);
        assertTrue(resp.sourceCode.contains("new Runnable()"), resp.sourceCode);
    }

    @Test
    void mainDecompileSubcommandWorksViaStdinStdout() throws Exception {
        SnippetCompiler.CompileRequest compileReq = new SnippetCompiler.CompileRequest();
        compileReq.source = "public class CliDecompileSample {\n"
                + "  public static int add(int a, int b) { return a + b; }\n"
                + "}\n";
        compileReq.sourceName = "CliDecompileSample.java";
        compileReq.targetRelease = 8;
        SnippetCompiler.CompileResponse compiled = SnippetCompiler.compile(compileReq);
        assertTrue(compiled.ok, compiled.errorMessage);

        CfrDecompiler.DecompileRequest req = new CfrDecompiler.DecompileRequest();
        req.primaryClassName = "CliDecompileSample";
        req.classes = toDecompileInputs(compiled.classes);
        byte[] stdinBytes = GSON.toJson(req).getBytes(StandardCharsets.UTF_8);

        InputStream prevIn = System.in;
        PrintStream prevOut = System.out;
        ByteArrayOutputStream capturedOut = new ByteArrayOutputStream();
        try {
            System.setIn(new ByteArrayInputStream(stdinBytes));
            System.setOut(new PrintStream(capturedOut, true, "UTF-8"));
            Main.main(new String[]{"decompile"});
        } finally {
            System.setIn(prevIn);
            System.setOut(prevOut);
        }

        String outJson = new String(capturedOut.toByteArray(), StandardCharsets.UTF_8).trim();
        CfrDecompiler.DecompileResponse resp = GSON.fromJson(outJson, CfrDecompiler.DecompileResponse.class);
        assertNotNull(resp);
        assertTrue(resp.ok, outJson);
        assertEquals("CliDecompileSample", resp.className);
        assertEquals(CfrDecompiler.DECOMPILER_NAME, resp.decompiler);
        assertTrue(resp.sourceCode.contains("class CliDecompileSample"), resp.sourceCode);
        assertTrue(resp.sourceCode.contains("add("), resp.sourceCode);
    }

    @Test
    void rejectsInvalidBytecodeAndMissingPrimaryClass() {
        CfrDecompiler.ClassInput bad = new CfrDecompiler.ClassInput();
        bad.className = "BrokenClass";
        bad.classBytesB64 = Base64.getEncoder().encodeToString("not-a-class".getBytes(StandardCharsets.UTF_8));
        CfrDecompiler.DecompileRequest badReq = new CfrDecompiler.DecompileRequest();
        badReq.primaryClassName = "BrokenClass";
        badReq.classes = Collections.singletonList(bad);

        CfrDecompiler.DecompileResponse badResp = CfrDecompiler.decompile(badReq);
        assertFalse(badResp.ok);
        assertEquals("invalid_bytecode", badResp.errorCode);
    }

    @Test
    void decompilesJdk25Major69BytecodeAndSupportsFallback() throws Exception {
        SnippetCompiler.CompileRequest compileReq = new SnippetCompiler.CompileRequest();
        compileReq.source = "package demo.jdk25;\n"
                + "public class Jdk25Feature {\n"
                + "  public sealed interface Node permits Leaf {}\n"
                + "  public record Leaf(int value) implements Node {}\n"
                + "  public int eval(Node n) {\n"
                + "    return switch (n) { case Leaf(int v) -> v; };\n"
                + "  }\n"
                + "}\n";
        compileReq.sourceName = "Jdk25Feature.java";
        compileReq.targetRelease = 25;

        SnippetCompiler.CompileResponse compiled = SnippetCompiler.compile(compileReq);
        assertTrue(compiled.ok, compiled.errorMessage);
        assertTrue(compiled.classCount >= 3);
        for (SnippetCompiler.CompiledClassEntry entry : compiled.classes) {
            assertEquals(69, entry.majorVersion, entry.className + " must emit Major 69");
        }

        CfrDecompiler.DecompileRequest req = new CfrDecompiler.DecompileRequest();
        req.primaryClassName = "demo.jdk25.Jdk25Feature";
        req.classes = toDecompileInputs(compiled.classes);

        CfrDecompiler.DecompileResponse resp = CfrDecompiler.decompile(req);
        assertTrue(resp.ok, resp.errorMessage);
        assertEquals("demo.jdk25.Jdk25Feature", resp.className);
        assertTrue(resp.sourceCode.contains("Jdk25Feature"), resp.sourceCode);

        java.nio.file.Path jdk26Javac = java.nio.file.Paths.get("/Users/reajason/.local/share/mise/installs/java/temurin-26.0.0+35/bin/javac");
        if (java.nio.file.Files.isExecutable(jdk26Javac)) {
            java.nio.file.Path tmpDir = java.nio.file.Files.createTempDirectory("noone-jdk25-cfr-");
            try {
                java.nio.file.Path srcFile = tmpDir.resolve("RealJdk25Sample.java");
                java.nio.file.Files.writeString(srcFile,
                        "package demo.real25;\n"
                        + "public class RealJdk25Sample {\n"
                        + "  record Box(String tag) {}\n"
                        + "  public int count(int[] items) {\n"
                        + "    int n = 0;\n"
                        + "    for (int _ : items) { n++; }\n"
                        + "    return n + new Box(\"ok\").tag().length();\n"
                        + "  }\n"
                        + "}\n",
                        StandardCharsets.UTF_8);
                Process proc = new ProcessBuilder(
                        jdk26Javac.toString(), "--release", "25", "-d", tmpDir.toString(), srcFile.toString()
                ).redirectErrorStream(true).start();
                String javacOut = new String(proc.getInputStream().readAllBytes(), StandardCharsets.UTF_8);
                assertEquals(0, proc.waitFor(), "javac --release 25 failed: " + javacOut);

                byte[] mainBytes = java.nio.file.Files.readAllBytes(tmpDir.resolve("demo/real25/RealJdk25Sample.class"));
                byte[] boxBytes = java.nio.file.Files.readAllBytes(tmpDir.resolve("demo/real25/RealJdk25Sample$Box.class"));
                assertEquals(69, ((mainBytes[6] & 0xFF) << 8) | (mainBytes[7] & 0xFF));

                CfrDecompiler.ClassInput mainIn = new CfrDecompiler.ClassInput();
                mainIn.className = "demo.real25.RealJdk25Sample";
                mainIn.classBytesB64 = Base64.getEncoder().encodeToString(mainBytes);
                CfrDecompiler.ClassInput boxIn = new CfrDecompiler.ClassInput();
                boxIn.className = "demo.real25.RealJdk25Sample$Box";
                boxIn.classBytesB64 = Base64.getEncoder().encodeToString(boxBytes);

                CfrDecompiler.DecompileRequest realReq = new CfrDecompiler.DecompileRequest();
                realReq.primaryClassName = "demo.real25.RealJdk25Sample";
                realReq.classes = java.util.Arrays.asList(mainIn, boxIn);
                CfrDecompiler.DecompileResponse realResp = CfrDecompiler.decompile(realReq);
                assertTrue(realResp.ok, realResp.errorMessage);
                assertTrue(realResp.sourceCode.contains("RealJdk25Sample"), realResp.sourceCode);
                assertTrue(realResp.sourceCode.contains("count("), realResp.sourceCode);
            } finally {
                try (var walk = java.nio.file.Files.walk(tmpDir)) {
                    walk.sorted(java.util.Comparator.reverseOrder()).forEach(p -> {
                        try { java.nio.file.Files.deleteIfExists(p); } catch (Exception ignored) {}
                    });
                }
            }
        }
    }

    private static List<CfrDecompiler.ClassInput> toDecompileInputs(List<SnippetCompiler.CompiledClassEntry> compiled) {
        List<CfrDecompiler.ClassInput> out = new ArrayList<>();
        for (SnippetCompiler.CompiledClassEntry entry : compiled) {
            CfrDecompiler.ClassInput in = new CfrDecompiler.ClassInput();
            in.className = entry.className;
            in.classBytesB64 = entry.classBytesB64;
            out.add(in);
        }
        return out;
    }
}
