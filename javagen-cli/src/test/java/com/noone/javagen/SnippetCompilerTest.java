package com.noone.javagen;

import org.junit.jupiter.api.Test;

import java.util.Base64;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

class SnippetCompilerTest {

    @Test
    void compilerInfoReportsEcjAndSupportedMatrix() {
        SnippetCompiler.CompilerInfoResponse info = SnippetCompiler.compilerInfo();
        assertTrue(info.available);
        assertEquals("ecj", info.engine);
        assertTrue(info.supportedReleases.contains(5));
        assertTrue(info.supportedReleases.contains(8));
        assertTrue(info.supportedReleases.contains(17));
        assertTrue(info.supportedReleases.contains(21));
    }

    @Test
    void compilesAcrossTargetReleasesFromJava5To21() {
        int[][] matrix = new int[][]{
                {5, 49},
                {6, 50},
                {7, 51},
                {8, 52},
                {11, 55},
                {17, 61},
                {21, 65},
        };
        for (int[] pair : matrix) {
            SnippetCompiler.CompileRequest req = new SnippetCompiler.CompileRequest();
            req.source = "public class Probe { public String toString() { return \"ok\"; } }";
            req.sourceName = "Probe.java";
            req.targetRelease = pair[0];
            SnippetCompiler.CompileResponse resp = SnippetCompiler.compile(req);
            assertTrue(resp.ok, "target=" + pair[0] + " error=" + resp.errorMessage);
            assertEquals("ecj", resp.compilerEngine);
            assertEquals(1, resp.classCount);
            SnippetCompiler.CompiledClassEntry cls = resp.classes.get(0);
            assertEquals("Probe", cls.className);
            assertEquals(pair[1], cls.majorVersion);
            assertTrue(cls.hasNoArgConstructor);
            assertTrue(cls.overridesToString);
            assertTrue(cls.isPublic);
            assertFalse(cls.isInterfaceOrAbstract);
            byte[] decoded = Base64.getDecoder().decode(cls.classBytesB64);
            assertEquals(cls.sizeBytes, decoded.length);
        }
    }

    @Test
    void compilesHelperClassesAndDetectsMissingToStringOrNoArgCtor() {
        SnippetCompiler.CompileRequest req = new SnippetCompiler.CompileRequest();
        req.source = "package demo;\n"
                + "class Helper { static String val() { return \"helper\"; } }\n"
                + "public class Main { private Main(String s) {} }\n";
        req.sourceName = "Main.java";
        req.targetRelease = 8;

        SnippetCompiler.CompileResponse resp = SnippetCompiler.compile(req);
        assertTrue(resp.ok, resp.errorMessage);
        assertEquals(2, resp.classCount);
        SnippetCompiler.CompiledClassEntry mainCls = resp.classes.stream()
                .filter(c -> "demo.Main".equals(c.className))
                .findFirst()
                .orElseThrow(AssertionError::new);
        assertFalse(mainCls.hasNoArgConstructor);
        assertFalse(mainCls.overridesToString);
    }

    @Test
    void reportsStructuredSyntaxDiagnosticsWithLineAndColumn() {
        SnippetCompiler.CompileRequest req = new SnippetCompiler.CompileRequest();
        req.source = "public class Broken {\n"
                + "  public String toString() {\n"
                + "    int x = \"oops\";\n"
                + "    return String.valueOf(x);\n"
                + "  }\n"
                + "}\n";
        req.sourceName = "Broken.java";
        req.targetRelease = 8;

        SnippetCompiler.CompileResponse resp = SnippetCompiler.compile(req);
        assertFalse(resp.ok);
        assertEquals("compile_error", resp.errorCode);
        assertFalse(resp.diagnostics.isEmpty());
        SnippetCompiler.DiagnosticEntry first = resp.diagnostics.stream()
                .filter(d -> "ERROR".equals(d.kind))
                .findFirst()
                .orElseThrow(AssertionError::new);
        assertEquals(3L, first.line);
        assertTrue(first.column > 0);
        assertFalse(first.message.isEmpty());
    }

    @Test
    void enforcesSourceSizeAndClassCountLimits() {
        SnippetCompiler.CompileRequest tooBig = new SnippetCompiler.CompileRequest();
        StringBuilder sb = new StringBuilder();
        sb.append("public class Big { // ");
        while (sb.length() <= SnippetCompiler.MAX_SOURCE_BYTES + 10) {
            sb.append('x');
        }
        sb.append("\n}");
        tooBig.source = sb.toString();
        tooBig.sourceName = "Big.java";
        SnippetCompiler.CompileResponse bigResp = SnippetCompiler.compile(tooBig);
        assertFalse(bigResp.ok);
        assertEquals("source_too_large", bigResp.errorCode);

        SnippetCompiler.CompileRequest manyClasses = new SnippetCompiler.CompileRequest();
        StringBuilder many = new StringBuilder();
        for (int i = 0; i < SnippetCompiler.MAX_CLASSES + 1; i++) {
            many.append("class C").append(i).append(" {}\n");
        }
        manyClasses.source = many.toString();
        manyClasses.sourceName = "C0.java";
        SnippetCompiler.CompileResponse manyResp = SnippetCompiler.compile(manyClasses);
        assertFalse(manyResp.ok);
        assertEquals("too_many_classes", manyResp.errorCode);
    }

    @Test
    void compilesAgainstClasspathJar() throws Exception {
        SnippetCompiler.CompileRequest depReq = new SnippetCompiler.CompileRequest();
        depReq.source = "package dep;\npublic class Greeter {\n  public static String hi(String name) { return \"hi:\" + name; }\n}\n";
        depReq.sourceName = "Greeter.java";
        depReq.targetRelease = 8;
        SnippetCompiler.CompileResponse depResp = SnippetCompiler.compile(depReq);
        assertTrue(depResp.ok, depResp.errorMessage);
        byte[] depClass = java.util.Base64.getDecoder().decode(depResp.classes.get(0).classBytesB64);

        java.io.ByteArrayOutputStream bos = new java.io.ByteArrayOutputStream();
        try (java.util.zip.ZipOutputStream zos = new java.util.zip.ZipOutputStream(bos)) {
            zos.putNextEntry(new java.util.zip.ZipEntry("dep/Greeter.class"));
            zos.write(depClass);
            zos.closeEntry();
        }
        String jarB64 = java.util.Base64.getEncoder().encodeToString(bos.toByteArray());

        SnippetCompiler.CompileRequest useReq = new SnippetCompiler.CompileRequest();
        useReq.source = "import dep.Greeter;\npublic class Caller {\n  public String toString() { return Greeter.hi(\"ecj\"); }\n}\n";
        useReq.sourceName = "Caller.java";
        useReq.targetRelease = 8;
        useReq.classpathJarsB64 = java.util.Collections.singletonList(jarB64);
        SnippetCompiler.CompileResponse useResp = SnippetCompiler.compile(useReq);
        assertTrue(useResp.ok, useResp.errorMessage);
        assertEquals(1, useResp.classCount);
    }
}
