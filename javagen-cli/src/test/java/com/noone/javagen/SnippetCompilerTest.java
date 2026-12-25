package com.noone.javagen;

import com.google.gson.Gson;
import org.junit.jupiter.api.Test;
import org.objectweb.asm.ClassReader;
import org.objectweb.asm.ClassVisitor;
import org.objectweb.asm.MethodVisitor;
import org.objectweb.asm.Opcodes;

import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.InputStream;
import java.io.PrintStream;
import java.nio.charset.StandardCharsets;
import java.util.Base64;
import java.util.Collections;
import java.util.Random;
import java.util.zip.CRC32;
import java.util.zip.ZipEntry;
import java.util.zip.ZipOutputStream;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

class SnippetCompilerTest {

    private static final Gson GSON = new Gson();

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
        byte[] depClass = Base64.getDecoder().decode(depResp.classes.get(0).classBytesB64);

        ByteArrayOutputStream bos = new ByteArrayOutputStream();
        try (ZipOutputStream zos = new ZipOutputStream(bos)) {
            zos.putNextEntry(new ZipEntry("dep/Greeter.class"));
            zos.write(depClass);
            zos.closeEntry();
        }
        String jarB64 = Base64.getEncoder().encodeToString(bos.toByteArray());

        SnippetCompiler.CompileRequest useReq = new SnippetCompiler.CompileRequest();
        useReq.source = "import dep.Greeter;\npublic class Caller {\n  public String toString() { return Greeter.hi(\"ecj\"); }\n}\n";
        useReq.sourceName = "Caller.java";
        useReq.targetRelease = 8;
        useReq.classpathJarsB64 = Collections.singletonList(jarB64);
        SnippetCompiler.CompileResponse useResp = SnippetCompiler.compile(useReq);
        assertTrue(useResp.ok, useResp.errorMessage);
        assertEquals(1, useResp.classCount);
    }

    @Test
    void mainCompileSubcommandAcceptsClasspathJarOver200KiBViaStdin() throws Exception {
        SnippetCompiler.CompileRequest depReq = new SnippetCompiler.CompileRequest();
        depReq.source = "package heavy;\npublic class LargeLib {\n  public static String ping(String v) { return \"pong:\" + v; }\n}\n";
        depReq.sourceName = "LargeLib.java";
        depReq.targetRelease = 8;
        SnippetCompiler.CompileResponse depResp = SnippetCompiler.compile(depReq);
        assertTrue(depResp.ok, depResp.errorMessage);
        byte[] depBytes = Base64.getDecoder().decode(depResp.classes.get(0).classBytesB64);

        byte[] payloadBlob = new byte[240 * 1024];
        new Random(0x24L).nextBytes(payloadBlob);
        CRC32 crc = new CRC32();
        crc.update(payloadBlob);

        ByteArrayOutputStream jarOut = new ByteArrayOutputStream();
        try (ZipOutputStream zos = new ZipOutputStream(jarOut)) {
            zos.putNextEntry(new ZipEntry("heavy/LargeLib.class"));
            zos.write(depBytes);
            zos.closeEntry();

            ZipEntry blobEntry = new ZipEntry("META-INF/native-stub.bin");
            blobEntry.setMethod(ZipEntry.STORED);
            blobEntry.setSize(payloadBlob.length);
            blobEntry.setCompressedSize(payloadBlob.length);
            blobEntry.setCrc(crc.getValue());
            zos.putNextEntry(blobEntry);
            zos.write(payloadBlob);
            zos.closeEntry();
        }
        byte[] jarBytes = jarOut.toByteArray();
        assertTrue(jarBytes.length > 240 * 1024, "expected JAR > 240 KiB, got " + jarBytes.length);

        SnippetCompiler.CompileRequest cliReq = new SnippetCompiler.CompileRequest();
        cliReq.source = "import heavy.LargeLib;\n"
                + "public class HeavyUser {\n"
                + "  public String toString() { return LargeLib.ping(\"240k\"); }\n"
                + "}\n";
        cliReq.sourceName = "HeavyUser.java";
        cliReq.targetRelease = 8;
        cliReq.classpathJarsB64 = Collections.singletonList(Base64.getEncoder().encodeToString(jarBytes));
        byte[] jsonBytes = GSON.toJson(cliReq).getBytes(StandardCharsets.UTF_8);
        assertTrue(jsonBytes.length > 300 * 1024, "expected stdin JSON > 300 KiB, got " + jsonBytes.length);

        InputStream prevIn = System.in;
        PrintStream prevOut = System.out;
        ByteArrayOutputStream capturedOut = new ByteArrayOutputStream();
        try {
            System.setIn(new ByteArrayInputStream(jsonBytes));
            System.setOut(new PrintStream(capturedOut, true, "UTF-8"));
            Main.main(new String[]{"compile"});
        } finally {
            System.setIn(prevIn);
            System.setOut(prevOut);
        }

        String outJson = new String(capturedOut.toByteArray(), StandardCharsets.UTF_8).trim();
        SnippetCompiler.CompileResponse resp = GSON.fromJson(outJson, SnippetCompiler.CompileResponse.class);
        assertTrue(resp != null && resp.ok, "compile via Main stdin failed: " + outJson);
        assertEquals("ecj", resp.compilerEngine);
        assertEquals(1, resp.classCount);

        byte[] callerBytes = Base64.getDecoder().decode(resp.classes.get(0).classBytesB64);
        ClassLoader memLoader = new ClassLoader(SnippetCompilerTest.class.getClassLoader()) {
            @Override
            protected Class<?> findClass(String name) throws ClassNotFoundException {
                if ("heavy.LargeLib".equals(name)) {
                    return defineClass(name, depBytes, 0, depBytes.length);
                }
                if ("HeavyUser".equals(name)) {
                    return defineClass(name, callerBytes, 0, callerBytes.length);
                }
                throw new ClassNotFoundException(name);
            }
        };
        Object instance = Class.forName("HeavyUser", true, memLoader).getDeclaredConstructor().newInstance();
        assertEquals("pong:240k", instance.toString());
    }

    @Test
    void release8UsesJava8BufferSignatureWhenCtSymAvailable() {
        File ctSym = new File(System.getProperty("java.home", ""), "lib/ct.sym");
        SnippetCompiler.CompileRequest req = new SnippetCompiler.CompileRequest();
        req.source = "import java.nio.ByteBuffer;\n"
                + "public class FlipCheck {\n"
                + "  public String toString() {\n"
                + "    ByteBuffer buf = ByteBuffer.allocate(4);\n"
                + "    buf.put((byte) 7);\n"
                + "    buf.flip();\n"
                + "    return String.valueOf(buf.remaining());\n"
                + "  }\n"
                + "}\n";
        req.sourceName = "FlipCheck.java";
        req.targetRelease = 8;
        SnippetCompiler.CompileResponse resp = SnippetCompiler.compile(req);
        assertTrue(resp.ok, resp.errorMessage);
        assertEquals(52, resp.classes.get(0).majorVersion);

        if (ctSym.isFile()) {
            byte[] classBytes = Base64.getDecoder().decode(resp.classes.get(0).classBytesB64);
            final String[] flipDesc = new String[]{""};
            new ClassReader(classBytes).accept(new ClassVisitor(Opcodes.ASM9) {
                @Override
                public MethodVisitor visitMethod(int access, String name, String descriptor, String signature, String[] exceptions) {
                    return new MethodVisitor(Opcodes.ASM9) {
                        @Override
                        public void visitMethodInsn(int opcode, String owner, String mName, String mDesc, boolean isInterface) {
                            if ("flip".equals(mName)) {
                                flipDesc[0] = mDesc;
                            }
                        }
                    };
                }
            }, 0);
            assertEquals("()Ljava/nio/Buffer;", flipDesc[0]);
        }
    }

    @Test
    void compilesJavaxServletJakartaServletAndSpringSnippetsUsingBuiltInStubsOnly() {
        SnippetCompiler.CompileRequest req = new SnippetCompiler.CompileRequest();
        req.source = "import javax.servlet.Filter;\n"
                + "import javax.servlet.FilterChain;\n"
                + "import javax.servlet.FilterConfig;\n"
                + "import javax.servlet.ServletConfig;\n"
                + "import javax.servlet.ServletContext;\n"
                + "import javax.servlet.ServletException;\n"
                + "import javax.servlet.ServletRequest;\n"
                + "import javax.servlet.ServletResponse;\n"
                + "import javax.servlet.http.HttpServletRequest;\n"
                + "import javax.servlet.http.HttpServletResponse;\n"
                + "import javax.servlet.http.HttpSession;\n"
                + "import org.springframework.context.ApplicationContext;\n"
                + "import org.springframework.core.env.Environment;\n"
                + "import java.io.IOException;\n"
                + "public class StubProbe implements Filter {\n"
                + "  public void init(FilterConfig cfg) throws ServletException { cfg.getServletContext(); }\n"
                + "  public void doFilter(ServletRequest req, ServletResponse resp, FilterChain chain) throws IOException, ServletException {\n"
                + "    HttpServletRequest hreq = (HttpServletRequest) req;\n"
                + "    HttpServletResponse hresp = (HttpServletResponse) resp;\n"
                + "    HttpSession session = hreq.getSession(false);\n"
                + "    ServletContext ctx = hreq.getServletContext();\n"
                + "    hresp.setHeader(\"X-Uri\", hreq.getRequestURI() + (session != null ? session.getId() : \"\") + (ctx != null ? ctx.getContextPath() : \"\"));\n"
                + "    chain.doFilter(req, resp);\n"
                + "  }\n"
                + "  public void destroy() {}\n"
                + "  public String readSpring(ApplicationContext ac, ServletConfig sc, jakarta.servlet.http.HttpServletRequest jreq, jakarta.servlet.http.HttpServletResponse jresp) {\n"
                + "    Environment env = ac.getEnvironment();\n"
                + "    String app = env.getProperty(\"spring.application.name\", \"default\");\n"
                + "    return app + \":\" + sc.getServletName() + \":\" + jreq.getMethod() + \":\" + jresp.getStatus();\n"
                + "  }\n"
                + "}\n";
        req.sourceName = "StubProbe.java";
        req.targetRelease = 8;

        SnippetCompiler.CompileResponse resp = SnippetCompiler.compile(req);
        assertTrue(resp.ok, "expected stub compilation success, got: " + resp.errorMessage + " " + GSON.toJson(resp.diagnostics));
        assertEquals(1, resp.classCount);
        assertEquals("StubProbe", resp.classes.get(0).className);

        // Ensure host testRuntimeClasspath is NOT leaked when classpathJarsB64 is omitted.
        SnippetCompiler.CompileRequest leakCheck = new SnippetCompiler.CompileRequest();
        leakCheck.source = "import org.junit.jupiter.api.Test;\npublic class NoLeak { Test t; }\n";
        leakCheck.sourceName = "NoLeak.java";
        leakCheck.targetRelease = 8;
        SnippetCompiler.CompileResponse leakResp = SnippetCompiler.compile(leakCheck);
        assertFalse(leakResp.ok, "host test classpath must not leak into snippet compilation");
    }

    @Test
    void classpathJarOverridesBuiltInApiStub() throws Exception {
        SnippetCompiler.CompileRequest customStubReq = new SnippetCompiler.CompileRequest();
        customStubReq.source = "package org.springframework.core.env;\n"
                + "public interface Environment {\n"
                + "  String customExtraMethodOnlyInUserJar();\n"
                + "}\n";
        customStubReq.sourceName = "Environment.java";
        customStubReq.targetRelease = 8;
        SnippetCompiler.CompileResponse customStubResp = SnippetCompiler.compile(customStubReq);
        assertTrue(customStubResp.ok, customStubResp.errorMessage);
        byte[] envBytes = Base64.getDecoder().decode(customStubResp.classes.get(0).classBytesB64);

        ByteArrayOutputStream jarBos = new ByteArrayOutputStream();
        try (ZipOutputStream zos = new ZipOutputStream(jarBos)) {
            zos.putNextEntry(new ZipEntry("org/springframework/core/env/Environment.class"));
            zos.write(envBytes);
            zos.closeEntry();
        }

        SnippetCompiler.CompileRequest useReq = new SnippetCompiler.CompileRequest();
        useReq.source = "import org.springframework.core.env.Environment;\n"
                + "public class EnvUser {\n"
                + "  public String probe(Environment e) { return e.customExtraMethodOnlyInUserJar(); }\n"
                + "}\n";
        useReq.sourceName = "EnvUser.java";
        useReq.targetRelease = 8;
        useReq.classpathJarsB64 = Collections.singletonList(Base64.getEncoder().encodeToString(jarBos.toByteArray()));

        SnippetCompiler.CompileResponse useResp = SnippetCompiler.compile(useReq);
        assertTrue(useResp.ok, "expected user classpath JAR to override built-in stub, got: " + useResp.errorMessage);
        assertEquals(1, useResp.classCount);
        assertEquals("EnvUser", useResp.classes.get(0).className);
    }
}
