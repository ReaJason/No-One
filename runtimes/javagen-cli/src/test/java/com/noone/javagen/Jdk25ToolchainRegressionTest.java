package com.noone.javagen;

import com.noone.javagen.decompile.CfrDecompiler;
import org.junit.jupiter.api.Test;

import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.Paths;
import java.util.ArrayList;
import java.util.Base64;
import java.util.List;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

class Jdk25ToolchainRegressionTest {

    @Test
    void snippetCompilerCompilesComplexJdk25AndRejectsPreJava8Lambda() {
        String complexSrc = "package demo.jdk25reg;\n"
                + "import java.util.List;\n"
                + "import java.util.function.Function;\n"
                + "public class ComplexJdk25Reg {\n"
                + "  public sealed interface Node permits Box, Leaf {}\n"
                + "  public record Box(String label, int weight) implements Node {}\n"
                + "  public record Leaf(int value) implements Node {}\n"
                + "  public String eval(Node node, List<String> items) {\n"
                + "    Function<String, String> upper = s -> s.toUpperCase();\n"
                + "    int count = 0;\n"
                + "    for (String _ : items) { count++; }\n"
                + "    return switch (node) {\n"
                + "      case Box(String lbl, int w) when w > 0 -> upper.apply(lbl) + \":\" + count;\n"
                + "      case Box(String _, int _) -> \"zero:\" + count;\n"
                + "      case Leaf(int v) -> \"leaf:\" + v;\n"
                + "    };\n"
                + "  }\n"
                + "}\n";

        SnippetCompiler.CompileRequest req25 = new SnippetCompiler.CompileRequest();
        req25.source = complexSrc;
        req25.sourceName = "ComplexJdk25Reg.java";
        req25.targetRelease = 25;
        SnippetCompiler.CompileResponse resp25 = SnippetCompiler.compile(req25);
        assertTrue(resp25.ok, resp25.errorMessage);
        assertTrue(resp25.classCount >= 4);
        for (SnippetCompiler.CompiledClassEntry entry : resp25.classes) {
            assertEquals(69, entry.majorVersion, entry.className + " must emit Major 69");
        }

        for (int legacyRel : new int[]{5, 6}) {
            SnippetCompiler.CompileRequest legacyReq = new SnippetCompiler.CompileRequest();
            legacyReq.source = "import java.util.function.Function;\n"
                    + "public class LegacyLambdaReject {\n"
                    + "  public String run() {\n"
                    + "    Function<String, String> f = s -> s;\n"
                    + "    return f.apply(\"ok\");\n"
                    + "  }\n"
                    + "}\n";
            legacyReq.sourceName = "LegacyLambdaReject.java";
            legacyReq.targetRelease = legacyRel;
            SnippetCompiler.CompileResponse legacyResp = SnippetCompiler.compile(legacyReq);
            assertFalse(legacyResp.ok, "target_release " + legacyRel + " must reject lambda/invokedynamic");
            assertTrue(legacyResp.errorMessage != null && legacyResp.errorMessage.contains("invokedynamic"),
                    "unexpected error message: " + legacyResp.errorMessage);
        }
    }

    @Test
    void cfrDecompilesComplexMajor69BytecodeWithLambdaRecordAnonymousAndUnnamedVar() throws Exception {
        Path jdk26Javac = Paths.get("/Users/reajason/.local/share/mise/installs/java/temurin-26.0.0+35/bin/javac");
        if (!Files.isExecutable(jdk26Javac)) {
            jdk26Javac = Paths.get("/Users/reajason/.gradle/jdks/eclipse_adoptium-26-aarch64-os_x.2/jdk-26.0.2.1+1/Contents/Home/bin/javac");
        }
        if (!Files.isExecutable(jdk26Javac)) {
            return;
        }

        Path tmpDir = Files.createTempDirectory("jdk25-complex-cfr-");
        try {
            Path srcFile = tmpDir.resolve("ComplexReal25.java");
            Files.writeString(srcFile,
                    "package demo.cfr25;\n"
                            + "import java.util.List;\n"
                            + "import java.util.function.Function;\n"
                            + "public class ComplexReal25 {\n"
                            + "  public record Item(String tag, int qty) {}\n"
                            + "  public String run(Object obj, List<String> xs) {\n"
                            + "    Function<String, String> fn = s -> s.trim();\n"
                            + "    Runnable r = new Runnable() {\n"
                            + "      public void run() { System.getProperty(\"os.name\"); }\n"
                            + "    };\n"
                            + "    r.run();\n"
                            + "    int n = 0;\n"
                            + "    for (String _ : xs) { n++; }\n"
                            + "    return switch (obj) {\n"
                            + "      case Item(String t, int q) when q > 0 -> fn.apply(t) + \":\" + n;\n"
                            + "      default -> \"none\";\n"
                            + "    };\n"
                            + "  }\n"
                            + "}\n",
                    StandardCharsets.UTF_8);
            Process proc = new ProcessBuilder(
                    jdk26Javac.toString(), "--release", "25", "-g", "-d", tmpDir.toString(), srcFile.toString()
            ).redirectErrorStream(true).start();
            String javacOut = new String(proc.getInputStream().readAllBytes(), StandardCharsets.UTF_8);
            assertEquals(0, proc.waitFor(), "javac --release 25 failed: " + javacOut);

            List<CfrDecompiler.ClassInput> inputs = new ArrayList<>();
            Path pkgDir = tmpDir.resolve("demo/cfr25");
            try (var stream = Files.list(pkgDir)) {
                for (Path p : stream.toList()) {
                    if (p.getFileName().toString().endsWith(".class")) {
                        byte[] raw = Files.readAllBytes(p);
                        assertEquals(69, ((raw[6] & 0xFF) << 8) | (raw[7] & 0xFF));
                        CfrDecompiler.ClassInput ci = new CfrDecompiler.ClassInput();
                        String fn = p.getFileName().toString();
                        ci.className = "demo.cfr25." + fn.substring(0, fn.length() - 6);
                        ci.classBytesB64 = Base64.getEncoder().encodeToString(raw);
                        inputs.add(ci);
                    }
                }
            }
            CfrDecompiler.DecompileRequest req = new CfrDecompiler.DecompileRequest();
            req.primaryClassName = "demo.cfr25.ComplexReal25";
            req.classes = inputs;
            CfrDecompiler.DecompileResponse resp = CfrDecompiler.decompile(req);
            assertTrue(resp.ok, resp.errorMessage);
            assertTrue(resp.sourceCode.contains("class ComplexReal25"), resp.sourceCode);
            assertTrue(resp.sourceCode.contains("new Runnable"), resp.sourceCode);
            assertTrue(resp.sourceCode.contains("->"), resp.sourceCode);
        } finally {
            try (var walk = Files.walk(tmpDir)) {
                walk.sorted(java.util.Comparator.reverseOrder()).forEach(p -> {
                    try { Files.deleteIfExists(p); } catch (Exception ignored) {}
                });
            }
        }
    }
}
