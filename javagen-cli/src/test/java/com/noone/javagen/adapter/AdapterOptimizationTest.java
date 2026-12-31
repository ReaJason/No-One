package com.noone.javagen.adapter;

import com.noone.javagen.Main;
import com.noone.javagen.NoOneConnectorToolConfig;
import com.reajason.javaweb.memshell.MemShellResult;
import com.reajason.javaweb.memshell.ShellType;
import com.reajason.javaweb.memshell.config.InjectorConfig;
import com.reajason.javaweb.memshell.config.ShellConfig;
import org.junit.jupiter.api.Test;
import org.objectweb.asm.ClassReader;
import org.objectweb.asm.ClassVisitor;
import org.objectweb.asm.ClassWriter;
import org.objectweb.asm.FieldVisitor;
import org.objectweb.asm.Handle;
import org.objectweb.asm.MethodVisitor;
import org.objectweb.asm.Opcodes;
import org.objectweb.asm.Type;

import javax.servlet.ReadListener;
import javax.servlet.ServletInputStream;
import javax.servlet.http.HttpServletRequest;
import java.io.ByteArrayInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.lang.reflect.InvocationTargetException;
import java.lang.reflect.Method;
import java.lang.reflect.Proxy;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Base64;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.Random;
import java.util.concurrent.atomic.AtomicBoolean;

import static org.junit.jupiter.api.Assertions.*;

class AdapterOptimizationTest {

    private static final String TEST_PSK = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef";

    private static final class AdapterSpec {
        final String label;
        final String server;
        final String javaxShellType;
        final String jakartaShellType;

        AdapterSpec(String label, String server, String javaxShellType, String jakartaShellType) {
            this.label = label;
            this.server = server;
            this.javaxShellType = javaxShellType;
            this.jakartaShellType = jakartaShellType;
        }
    }

    private static final List<AdapterSpec> ALL_ADAPTERS = Arrays.asList(
            new AdapterSpec("TomcatFilter", "Tomcat", ShellType.FILTER, ShellType.JAKARTA_FILTER),
            new AdapterSpec("TomcatValve", "Tomcat", ShellType.VALVE, ShellType.JAKARTA_VALVE),
            new AdapterSpec("TomcatListener", "Tomcat", ShellType.LISTENER, ShellType.JAKARTA_LISTENER),
            new AdapterSpec("TomcatServlet", "Tomcat", ShellType.SERVLET, ShellType.JAKARTA_SERVLET),
            new AdapterSpec("SpringInterceptor", "SpringWebMvc",
                    ShellType.SPRING_WEBMVC_INTERCEPTOR, ShellType.SPRING_WEBMVC_JAKARTA_INTERCEPTOR),
            new AdapterSpec("SpringController", "SpringWebMvc",
                    ShellType.SPRING_WEBMVC_CONTROLLER_HANDLER, ShellType.SPRING_WEBMVC_JAKARTA_CONTROLLER_HANDLER)
    );

    private static byte[] loadEmbeddedConnector() throws IOException {
        try (InputStream in = Main.class.getResourceAsStream("/META-INF/noone/NoOneConnector.class")) {
            assertNotNull(in, "embedded NoOneConnector.class missing");
            return in.readAllBytes();
        }
    }

    private static byte[] generateAdapterBytes(
            String server,
            String shellType,
            boolean jakarta,
            int targetJdk,
            String className,
            String mode,
            String gateName,
            String gateValue,
            byte[] connectorBytes
    ) throws Exception {
        ShellConfig config = ShellConfig.builder()
                .server(server)
                .shellTool("NoOne")
                .shellType(shellType)
                .targetJreVersion(44 + targetJdk)
                .jakarta(jakarta)
                .shrink(true)
                .debug(false)
                .build();
        InjectorConfig injector = InjectorConfig.builder()
                .shellClassName(className)
                .injectorClassName(className + "Injector")
                .urlPattern("/*")
                .build();
        NoOneConnectorToolConfig tool = new NoOneConnectorToolConfig();
        tool.setShellClassName(className);
        tool.setPskHex(TEST_PSK);
        tool.setTrafficMode(mode);
        tool.setTrafficName(gateName);
        tool.setTrafficValue(gateValue);
        MemShellResult result = Main.generateConnector(config, injector, tool);
        return result.getShellBytes();
    }

    private static Class<?> defineGenerated(byte[] bytes) {
        return new SingleClassLoader(AdapterOptimizationTest.class.getClassLoader()).define(bytes);
    }

    // ------------------------------------------------------------------------
    // 1. JDK 6 / 7 / 8 / 17 bytecode compatibility & self-contained audit
    // ------------------------------------------------------------------------

    @Test
    void allSixAdaptersHaveJdk6CompatibleSelfContainedBytecode() throws Exception {
        byte[] connectorBytes = loadEmbeddedConnector();
        int[] javaxTargets = new int[]{6, 7, 8};

        for (AdapterSpec spec : ALL_ADAPTERS) {
            for (int jdk : javaxTargets) {
                String clsName = "test.audit." + spec.label + "Jdk" + jdk;
                byte[] bytes = generateAdapterBytes(
                        spec.server, spec.javaxShellType, false, jdk, clsName,
                        "req_param", "nn_gate", "secret", connectorBytes
                );
                auditClassBytecode(bytes, 44 + jdk, false, spec.label + " JDK " + jdk);
            }

            String jakartaClsName = "test.audit." + spec.label + "Jakarta17";
            byte[] jakartaBytes = generateAdapterBytes(
                    spec.server, spec.jakartaShellType, true, 17, jakartaClsName,
                    "header", "X-Gate", "secret", connectorBytes
            );
            auditClassBytecode(jakartaBytes, 44 + 17, true, spec.label + " Jakarta JDK 17");
        }
    }

    @Test
    void representativeFlattenedAdaptersFitBootstrapBudget() throws Exception {
        byte[] connectorBytes = loadEmbeddedConnector();
        String[][] cases = new String[][]{
                {"tomcat/filter", "Tomcat", ShellType.FILTER},
                {"spring_webflux/spring_webflux_web_filter", "SpringWebFlux", ShellType.SPRING_WEBFLUX_WEB_FILTER},
                {"spring_webflux/spring_webflux_handler_function", "SpringWebFlux", ShellType.SPRING_WEBFLUX_HANDLER_FUNCTION},
                {"spring_webflux/spring_webflux_handler_method", "SpringWebFlux", ShellType.SPRING_WEBFLUX_HANDLER_METHOD},
                {"spring_webflux/spring_webflux_netty_handler", "SpringWebFlux", ShellType.NETTY_HANDLER}
        };
        java.util.List<org.junit.jupiter.api.function.Executable> assertions = new java.util.ArrayList<>();
        for (String[] testCase : cases) {
            int generatedLength = -1;
            try {
                byte[] generated = generateAdapterBytes(testCase[1], testCase[2], false, 8,
                        "test.budget." + testCase[0].replace('/', '.'), "header", "X-Gate", "secret", connectorBytes);
                System.out.println("BOOTSTRAP_STUB_BYTES " + testCase[0] + " " + generated.length);
                generatedLength = generated.length;
            } catch (Throwable error) {
                System.out.println("BOOTSTRAP_STUB_ERROR " + testCase[0] + " " + error);
            }
            final int measuredLength = generatedLength;
            assertions.add(() -> assertTrue(measuredLength >= 0 && measuredLength <= 22 * 1024,
                    testCase[0] + " bootstrap stub size = " + measuredLength));
        }
        org.junit.jupiter.api.Assertions.assertAll(assertions);
    }

    @Test
    void servletAdapterTemplateUsesJava6BytecodeAndApis() throws Exception {
        byte[] bytes;
        try (InputStream in = NoOneAdapterBase.class.getResourceAsStream("NoOneAdapterBase.class")) {
            assertNotNull(in);
            bytes = in.readAllBytes();
        }
        int major = ((bytes[6] & 0xff) << 8) | (bytes[7] & 0xff);
        assertTrue(major <= 50, "NoOneAdapterBase.class must run on Java 6");
        org.objectweb.asm.tree.ClassNode node = new org.objectweb.asm.tree.ClassNode();
        new ClassReader(bytes).accept(node, 0);
        for (org.objectweb.asm.tree.MethodNode method : node.methods) {
            for (org.objectweb.asm.tree.AbstractInsnNode instruction : method.instructions) {
                assertFalse(instruction instanceof org.objectweb.asm.tree.InvokeDynamicInsnNode,
                        method.name + " must not use invokedynamic");
                if (!(instruction instanceof org.objectweb.asm.tree.MethodInsnNode)) continue;
                org.objectweb.asm.tree.MethodInsnNode call =
                        (org.objectweb.asm.tree.MethodInsnNode) instruction;
                assertFalse(call.owner.equals("java/util/Base64")
                                || call.owner.equals("java/nio/charset/StandardCharsets")
                                || call.name.equals("addSuppressed")
                                || call.name.equals("getContentLengthLong")
                                || call.name.equals("setTrailerFields"),
                        method.name + " uses a post-Java-6 API: " + call.owner + "." + call.name);
            }
        }
    }

    private static void auditClassBytecode(byte[] classBytes, int expectedMajor, boolean expectJakarta, String label) {
        ClassReader cr = new ClassReader(classBytes);
        int major = ((classBytes[6] & 0xFF) << 8) | (classBytes[7] & 0xFF);
        assertEquals(expectedMajor, major, label + ": classfile major version mismatch");

        List<String> violations = new ArrayList<>();
        String[] superNameHolder = new String[1];

        cr.accept(new ClassVisitor(Opcodes.ASM9) {
            @Override
            public void visit(int version, int access, String name, String signature, String superName, String[] interfaces) {
                superNameHolder[0] = superName;
                checkTypeRef(superName, "superclass", violations, expectJakarta);
                if (interfaces != null) {
                    for (String itf : interfaces) {
                        checkTypeRef(itf, "interface", violations, expectJakarta);
                    }
                }
            }

            @Override
            public FieldVisitor visitField(int access, String name, String descriptor, String signature, Object value) {
                checkTypeRef(descriptor, "field:" + name, violations, expectJakarta);
                return null;
            }

            @Override
            public MethodVisitor visitMethod(int access, String name, String descriptor, String signature, String[] exceptions) {
                checkTypeRef(descriptor, "method:" + name, violations, expectJakarta);
                return new MethodVisitor(Opcodes.ASM9) {
                    @Override
                    public void visitMethodInsn(int opcode, String owner, String mName, String mDesc, boolean isInterface) {
                        checkTypeRef(owner, "call:" + name + "->" + owner + "." + mName, violations, expectJakarta);
                        checkTypeRef(mDesc, "callDesc:" + name + "->" + owner + "." + mName, violations, expectJakarta);
                        if ("addSuppressed".equals(mName)) {
                            violations.add(label + ": uses JDK 7+ Throwable.addSuppressed in " + name);
                        }
                        if ("getContentLengthLong".equals(mName)) {
                            violations.add(label + ": uses Servlet 3.1 getContentLengthLong in " + name);
                        }
                        if ("javax/servlet/http/HttpServletResponse".equals(owner)
                                && ("getHeader".equals(mName)
                                || "getHeaders".equals(mName)
                                || "getHeaderNames".equals(mName)
                                || "getStatus".equals(mName))) {
                            violations.add(label + ": uses Servlet 3.0+ HttpServletResponse." + mName + " in " + name);
                        }
                    }

                    @Override
                    public void visitFieldInsn(int opcode, String owner, String fName, String fDesc) {
                        checkTypeRef(owner, "fieldInsn:" + name, violations, expectJakarta);
                        checkTypeRef(fDesc, "fieldInsnDesc:" + name, violations, expectJakarta);
                    }

                    @Override
                    public void visitTypeInsn(int opcode, String type) {
                        checkTypeRef(type, "typeInsn:" + name, violations, expectJakarta);
                    }

                    @Override
                    public void visitInvokeDynamicInsn(String indyName, String indyDesc, Handle bsm, Object... bsmArgs) {
                        violations.add(label + ": uses invokedynamic (" + indyName + ") in " + name);
                    }

                    @Override
                    public void visitLdcInsn(Object value) {
                        if (value instanceof String) {
                            int utf8Len = ((String) value).getBytes(StandardCharsets.UTF_8).length;
                            if (utf8Len > 32768) {
                                violations.add(label + ": string constant too large (" + utf8Len + " bytes) in " + name);
                            }
                        } else if (value instanceof Type) {
                            checkTypeRef(((Type) value).getDescriptor(), "ldcType:" + name, violations, expectJakarta);
                        }
                    }
                };
            }
        }, 0);

        assertEquals("java/lang/ClassLoader", superNameHolder[0],
                label + ": flattened adapter must extend java/lang/ClassLoader directly");
        assertTrue(violations.isEmpty(), label + " bytecode violations: " + violations);
    }

    private static void checkTypeRef(String ref, String where, List<String> violations, boolean expectJakarta) {
        if (ref == null) return;
        if (ref.contains("NoOneAdapterBase")) {
            violations.add("leaked NoOneAdapterBase reference at " + where + ": " + ref);
        }
        if (ref.contains("java/util/Base64")) {
            violations.add("uses JDK 8+ java.util.Base64 at " + where + ": " + ref);
        }
        if (ref.contains("java/nio/charset/StandardCharsets")) {
            violations.add("uses JDK 7+ StandardCharsets at " + where + ": " + ref);
        }
        if (ref.contains("java/lang/invoke")) {
            violations.add("uses JDK 7+ java.lang.invoke at " + where + ": " + ref);
        }
        if (expectJakarta && ref.contains("javax/servlet/")) {
            violations.add("unrelocated javax/servlet reference in jakarta artifact at " + where + ": " + ref);
        }
    }

    // ------------------------------------------------------------------------
    // 2. Pure-Java Base64 decoder roundtrip
    // ------------------------------------------------------------------------

    @Test
    void pureJavaBase64DecoderMatchesStandardBase64() {
        assertArrayEquals(new byte[0], NoOneAdapterBase.decodeBase64(""));
        assertArrayEquals(new byte[0], NoOneAdapterBase.decodeBase64(null));
        assertArrayEquals("M".getBytes(StandardCharsets.US_ASCII), NoOneAdapterBase.decodeBase64("TQ=="));
        assertArrayEquals("Ma".getBytes(StandardCharsets.US_ASCII), NoOneAdapterBase.decodeBase64("TWE="));
        assertArrayEquals("Man".getBytes(StandardCharsets.US_ASCII), NoOneAdapterBase.decodeBase64("TWFu"));
        assertArrayEquals("Man".getBytes(StandardCharsets.US_ASCII), NoOneAdapterBase.decodeBase64("TW\r\n Fu"));

        Random rng = new Random(20261211L);
        for (int len : new int[]{1, 2, 3, 4, 5, 17, 63, 64, 65, 255, 1024}) {
            byte[] raw = new byte[len];
            rng.nextBytes(raw);
            String b64 = Base64.getEncoder().encodeToString(raw);
            assertArrayEquals(raw, NoOneAdapterBase.decodeBase64(b64), "mismatch for len=" + len);
        }
    }

    @Test
    void base64UrlAndHexDecodersRejectMalformedInput() {
        assertArrayEquals(new byte[]{1, 2}, NoOneAdapterBase.decodeBase64Url("AQI"));
        assertArrayEquals(new byte[]{1, 2}, NoOneAdapterBase.decodeBase64Url("AQI="));
        assertNull(NoOneAdapterBase.decodeBase64Url("AQI+"));
        assertNull(NoOneAdapterBase.decodeBase64Url("A"));
    }

    // ------------------------------------------------------------------------
    // 3. req_param & header traffic gate edge cases across ALL 6 generated adapters
    // ------------------------------------------------------------------------

    @Test
    void allSixAdaptersHandleMalformedQueryParamsAndMultiValueParamsConsistently() throws Exception {
        byte[] connectorBytes = loadEmbeddedConnector();

        for (AdapterSpec spec : ALL_ADAPTERS) {
            byte[] bytes = generateAdapterBytes(
                    spec.server, spec.javaxShellType, false, 8,
                    "test.gate." + spec.label + "ReqParam",
                    "req_param", "nn_gate", "sec+ret 1", connectorBytes
            );
            Class<?> cls = defineGenerated(bytes);
            Object adapter = cls.getConstructor().newInstance();
            Method matches = cls.getDeclaredMethod("matchesTraffic", HttpServletRequest.class);
            matches.setAccessible(true);

            // Preceding malformed percent-encoding must NOT short-circuit valid subsequent nn_gate
            assertTrue((Boolean) matches.invoke(adapter, mockRequest("POST", "bad=%ZZ&nn_gate=sec%2Bret%201", null, -1, null)),
                    spec.label + ": malformed preceding %ZZ should continue");
            assertTrue((Boolean) matches.invoke(adapter, mockRequest("POST", "broken=%2&other=1&nn_gate=sec%2Bret%201", null, -1, null)),
                    spec.label + ": truncated preceding %2 should continue");

            // Multi-value same-name param: first value mismatches, second value matches
            assertTrue((Boolean) matches.invoke(adapter, mockRequest("POST", "nn_gate=foo&nn_gate=sec%2Bret%201", null, -1, null)),
                    spec.label + ": multi-value same-name param should match later occurrence");
            assertTrue((Boolean) matches.invoke(adapter, mockRequest("POST", "nn_gate=%ZZ&nn_gate=sec%2Bret%201", null, -1, null)),
                    spec.label + ": malformed first target value should continue to second valid occurrence");

            // Multi-value where none match -> false
            assertFalse((Boolean) matches.invoke(adapter, mockRequest("POST", "nn_gate=foo&nn_gate=bar", null, -1, null)),
                    spec.label + ": mismatched multi-value params must return false");

            // Encoded parameter key & empty segments
            assertTrue((Boolean) matches.invoke(adapter, mockRequest("POST", "&&nn%5Fgate=sec%2Bret%201&tail=1", null, -1, null)),
                    spec.label + ": URL-encoded key and empty segments should match");

            // Non-POST must always be rejected
            assertFalse((Boolean) matches.invoke(adapter, mockRequest("GET", "nn_gate=sec%2Bret%201", null, -1, null)),
                    spec.label + ": GET must never match");

            // Header mode multi-value headers
            byte[] hdrBytes = generateAdapterBytes(
                    spec.server, spec.javaxShellType, false, 8,
                    "test.gate." + spec.label + "Header",
                    "header", "X-Gate", "secret", connectorBytes
            );
            Class<?> hdrCls = defineGenerated(hdrBytes);
            Object hdrAdapter = hdrCls.getConstructor().newInstance();
            Method hdrMatches = hdrCls.getDeclaredMethod("matchesTraffic", HttpServletRequest.class);
            hdrMatches.setAccessible(true);

            Map<String, List<String>> multiHeaders = new LinkedHashMap<>();
            multiHeaders.put("X-Gate", Arrays.asList("wrong", "secret"));
            assertTrue((Boolean) hdrMatches.invoke(hdrAdapter, mockRequest("POST", null, multiHeaders, -1, null)),
                    spec.label + ": multi-value header should match later value");

            // Header mode substring match inside realistic User-Agent
            byte[] uaBytes = generateAdapterBytes(
                    spec.server, spec.javaxShellType, false, 8,
                    "test.gate." + spec.label + "UserAgent",
                    "header", "User-Agent", "aBcDeF", connectorBytes
            );
            Class<?> uaCls = defineGenerated(uaBytes);
            Object uaAdapter = uaCls.getConstructor().newInstance();
            Method uaMatches = uaCls.getDeclaredMethod("matchesTraffic", HttpServletRequest.class);
            uaMatches.setAccessible(true);

            Map<String, List<String>> fakeUaHeaders = new LinkedHashMap<>();
            fakeUaHeaders.put("User-Agent", Arrays.asList(
                    "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko; aBcDeF) Version/18.2 Safari/605.1.15"
            ));
            assertTrue((Boolean) uaMatches.invoke(uaAdapter, mockRequest("POST", null, fakeUaHeaders, -1, null)),
                    spec.label + ": User-Agent containing gate token should match");

            Map<String, List<String>> wrongCaseUaHeaders = new LinkedHashMap<>();
            wrongCaseUaHeaders.put("User-Agent", Arrays.asList(
                    "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko; abcdef) Version/18.2 Safari/605.1.15"
            ));
            assertFalse((Boolean) uaMatches.invoke(uaAdapter, mockRequest("POST", null, wrongCaseUaHeaders, -1, null)),
                    spec.label + ": User-Agent with wrong-case token must not match");

            Map<String, List<String>> plainUaHeaders = new LinkedHashMap<>();
            plainUaHeaders.put("User-Agent", Arrays.asList(
                    "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.2 Safari/605.1.15"
            ));
            assertFalse((Boolean) uaMatches.invoke(uaAdapter, mockRequest("POST", null, plainUaHeaders, -1, null)),
                    spec.label + ": plain User-Agent without gate token must not match");
        }
    }

    // ------------------------------------------------------------------------
    // 4. getConnector() parent ClassLoader & no-LinkageError recovery
    // ------------------------------------------------------------------------

    @Test
    void generatedAdapterUsesDefiningClassLoaderAsParent() throws Exception {
        byte[] connectorBytes = loadEmbeddedConnector();
        byte[] bytes = generateAdapterBytes(
                "Tomcat", ShellType.FILTER, false, 8,
                "test.cl.ParentLoaderFilter", "header", "X-Gate", "secret", connectorBytes
        );
        Class<?> cls = defineGenerated(bytes);

        ClassLoader definingLoader = cls.getClassLoader();
        ClassLoader sentinelTccl = new ClassLoader(AdapterOptimizationTest.class.getClassLoader()) {};
        ClassLoader prevTccl = Thread.currentThread().getContextClassLoader();
        try {
            Thread.currentThread().setContextClassLoader(sentinelTccl);
            Object instance = cls.getConstructor().newInstance();
            assertSame(definingLoader, ((ClassLoader) instance).getParent(),
                    "Adapter ClassLoader parent must prefer its defining ClassLoader");
        } finally {
            Thread.currentThread().setContextClassLoader(prevTccl);
        }
    }

    @Test
    void stagedConnectorFailureDoesNotInstallConnector() throws Exception {
        byte[] adapterBytes = generateAdapterBytes("Tomcat", ShellType.FILTER, false, 8,
                "test.cl.StageFailureFilter", "header", "X-Gate", "secret", new byte[0]);
        Object adapter = defineGenerated(adapterBytes).getConstructor().newInstance();
        byte[] psk = decodeTestPsk();
        byte[] siteBaseId = com.noone.javagen.Nnep2TestVectors.defaultSiteBaseId(psk);
        byte[] invalid = new byte[]{(byte) 0xca, (byte) 0xfe, (byte) 0xba, (byte) 0xbe};
        String className = com.noone.javagen.ClassNameRandomizer.sampleConnectorClassName();
        byte[] response = NoOneBootstrapFixture.invoke(adapter, NoOneBootstrapFixture.stageFrame(
                psk, siteBaseId, invalid, className, new byte[]{1, 2, 3, 4, 5, 6, 7, 8},
                0, 1, invalid, invalid.length, false));
        assertEquals("load_failed", NoOneBootstrapFixture.error(response, psk, siteBaseId));
        assertNull(NoOneBootstrapFixture.connector(adapter));
        Object connector = NoOneBootstrapFixture.stage(adapter, psk, siteBaseId);
        assertSame(connector, NoOneBootstrapFixture.connector(adapter));
    }

    private static byte[] decodeTestPsk() {
        byte[] result = new byte[TEST_PSK.length() / 2];
        for (int index = 0; index < result.length; index++) {
            result[index] = (byte) Integer.parseInt(TEST_PSK.substring(index * 2, index * 2 + 2), 16);
        }
        return result;
    }

    private static byte[] withPaddingAttribute(byte[] classBytes, int targetLength) {
        org.objectweb.asm.tree.ClassNode node = new org.objectweb.asm.tree.ClassNode();
        new ClassReader(classBytes).accept(node, 0);
        final byte[] padding = new byte[Math.max(1, targetLength - classBytes.length)];
        node.attrs = new ArrayList<>();
        node.attrs.add(new org.objectweb.asm.Attribute("NoOnePadding") {
            @Override
            protected org.objectweb.asm.ByteVector write(ClassWriter writer, byte[] code, int codeLength,
                                                          int maxStack, int maxLocals) {
                writer.newUTF8("NoOnePadding");
                return new org.objectweb.asm.ByteVector().putByteArray(padding, 0, padding.length);
            }
        });
        ClassWriter writer = new ClassWriter(0);
        node.accept(writer);
        return writer.toByteArray();
    }

    // ------------------------------------------------------------------------
    // 5. Content-Length pre-check before touching InputStream across ALL 6 adapters
    // ------------------------------------------------------------------------

    @Test
    void allSixAdaptersPrecheckContentLengthBeforeReadingStream() throws Exception {
        byte[] connectorBytes = loadEmbeddedConnector();

        for (AdapterSpec spec : ALL_ADAPTERS) {
            byte[] bytes = generateAdapterBytes(
                    spec.server, spec.javaxShellType, false, 8,
                    "test.clen." + spec.label, "header", "X-Gate", "secret", connectorBytes
            );
            Class<?> cls = defineGenerated(bytes);
            Method readBody = cls.getDeclaredMethod("readBody", HttpServletRequest.class);
            readBody.setAccessible(true);

            // Below the NNEP/3.0 minimum frame size: reject before touching the request stream.
            assertNull(readBody.invoke(null, mockRequest("POST", null, null, 10, null)),
                    spec.label + ": short Content-Length must short-circuit before stream read");

            // Above the NNEP/3.0 maximum frame size: reject before reading the request stream.
            assertNull(readBody.invoke(null, mockRequest("POST", null, null, 6 * 1024 * 1024, null)),
                    spec.label + ": oversized Content-Length must short-circuit before stream read");

            // >2GB Content-Length header where getContentLength() returns -1
            Map<String, List<String>> hugeHeader = Collections.singletonMap("Content-Length", Collections.singletonList("9999999999"));
            assertNull(readBody.invoke(null, mockRequest("POST", null, hugeHeader, -1, null)),
                    spec.label + ": >2GB Content-Length header must short-circuit before stream read");

            // Invalid non-numeric Content-Length header
            Map<String, List<String>> badHeader = Collections.singletonMap("Content-Length", Collections.singletonList("invalid"));
            assertNull(readBody.invoke(null, mockRequest("POST", null, badHeader, -1, null)),
                    spec.label + ": invalid Content-Length header must short-circuit before stream read");

            // A chunked 72-byte empty-payload envelope satisfies the encoded-body bounds.
            byte[] payload = new byte[72];
            Arrays.fill(payload, (byte) 0x5A);
            byte[] read = (byte[]) readBody.invoke(null, mockRequest("POST", null, null, -1, payload));
            assertArrayEquals(payload, read, spec.label + ": chunked valid body must be read");
        }
    }

    // ------------------------------------------------------------------------
    // 6. Large (>64KB) connector payload -> GZIP + multi-chunk constant-pool safe
    // ------------------------------------------------------------------------

    @Test
    void largeConnectorPayloadExceeding64KBTransfersOverNetworkChunks() throws Exception {
        byte[] adapterBytes = generateAdapterBytes("Tomcat", ShellType.FILTER, false, 6,
                "test.large.NetworkChunkFilter", "header", "X-Gate", "secret", new byte[0]);
        auditClassBytecode(adapterBytes, 50, false, "NetworkChunkFilter");
        Object adapter = defineGenerated(adapterBytes).getConstructor().newInstance();
        byte[] psk = decodeTestPsk();
        byte[] siteBaseId = com.noone.javagen.Nnep2TestVectors.defaultSiteBaseId(psk);
        String className = com.noone.javagen.ClassNameRandomizer.sampleConnectorClassName();
        byte[] renamed = com.noone.javagen.ClassNameRandomizer.renameClass(
                NoOneConnectorSourceFixture.compileCurrentConnector(), className);
        byte[] compressed = withPaddingAttribute(renamed, 72 * 1024);
        assertTrue(compressed.length > 64 * 1024, "real connector must exercise a payload larger than 64 KiB");
        byte[] transferId = new byte[]{8, 7, 6, 5, 4, 3, 2, 1};
        int split = compressed.length / 2;
        byte[] acknowledgement = NoOneBootstrapFixture.invoke(adapter, NoOneBootstrapFixture.stageFrame(
                psk, siteBaseId, compressed, className, transferId, 0, 2,
                Arrays.copyOf(compressed, split), compressed.length, false));
        assertArrayEquals(new byte[]{'N', 'N', 'B', 'S', 5, 0, 0, 1},
                NoOneBootstrapFixture.decryptResponse(acknowledgement, psk, siteBaseId));
        byte[] completed = NoOneBootstrapFixture.invoke(adapter, NoOneBootstrapFixture.stageFrame(
                psk, siteBaseId, compressed, className, transferId, 1, 2,
                Arrays.copyOfRange(compressed, split, compressed.length), compressed.length, false));
        assertArrayEquals(new byte[]{'N', 'N', 'B', 'S', 5, 1, 0, 0},
                NoOneBootstrapFixture.decryptResponse(completed, psk, siteBaseId));
        assertEquals(className, NoOneBootstrapFixture.connector(adapter).getClass().getName());
        assertEquals("1", String.valueOf(NoOneBootstrapFixture.pingAfterStage(adapter, psk, siteBaseId).get("pong")));
    }

    // ------------------------------------------------------------------------
    // Helpers
    // ------------------------------------------------------------------------

    private static HttpServletRequest mockRequest(
            final String method,
            final String queryString,
            final Map<String, List<String>> headers,
            final int contentLength,
            final byte[] bodyOrNullForFailOnRead
    ) {
        return (HttpServletRequest) Proxy.newProxyInstance(
                AdapterOptimizationTest.class.getClassLoader(),
                new Class<?>[]{HttpServletRequest.class},
                (proxy, m, args) -> {
                    switch (m.getName()) {
                        case "getMethod":
                            return method;
                        case "getQueryString":
                            return queryString;
                        case "getContentLength":
                            return contentLength;
                        case "getHeader": {
                            if (headers == null || args == null || args.length == 0) return null;
                            String target = String.valueOf(args[0]);
                            for (Map.Entry<String, List<String>> e : headers.entrySet()) {
                                if (e.getKey().equalsIgnoreCase(target) && !e.getValue().isEmpty()) {
                                    return e.getValue().get(0);
                                }
                            }
                            return null;
                        }
                        case "getHeaders": {
                            if (headers == null || args == null || args.length == 0) {
                                return Collections.emptyEnumeration();
                            }
                            String target = String.valueOf(args[0]);
                            for (Map.Entry<String, List<String>> e : headers.entrySet()) {
                                if (e.getKey().equalsIgnoreCase(target)) {
                                    return Collections.enumeration(e.getValue());
                                }
                            }
                            return Collections.emptyEnumeration();
                        }
                        case "getInputStream": {
                            if (bodyOrNullForFailOnRead == null) {
                                throw new AssertionError("getInputStream() must not be invoked when Content-Length precheck rejects request");
                            }
                            return new ByteArrayServletInputStream(bodyOrNullForFailOnRead);
                        }
                        default:
                            return null;
                    }
                }
        );
    }

    private static final class ByteArrayServletInputStream extends ServletInputStream {
        private final ByteArrayInputStream delegate;

        ByteArrayServletInputStream(byte[] data) {
            this.delegate = new ByteArrayInputStream(data);
        }

        @Override
        public boolean isFinished() {
            return delegate.available() == 0;
        }

        @Override
        public boolean isReady() {
            return true;
        }

        @Override
        public void setReadListener(ReadListener readListener) {
        }

        @Override
        public int read() {
            return delegate.read();
        }

        @Override
        public int read(byte[] b, int off, int len) {
            return delegate.read(b, off, len);
        }
    }

    private static final class SingleClassLoader extends ClassLoader {
        SingleClassLoader(ClassLoader parent) {
            super(parent);
        }

        Class<?> define(byte[] bytes) {
            return defineClass(null, bytes, 0, bytes.length);
        }
    }
}
