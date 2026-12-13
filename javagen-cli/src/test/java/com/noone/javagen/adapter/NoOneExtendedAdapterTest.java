package com.noone.javagen.adapter;

import com.noone.javagen.Main;
import com.noone.javagen.NoOneConnectorToolConfig;
import com.reajason.javaweb.memshell.MemShellResult;
import com.reajason.javaweb.memshell.ShellType;
import com.reajason.javaweb.memshell.config.InjectorConfig;
import com.reajason.javaweb.memshell.config.ShellConfig;
import org.eclipse.jetty.server.HttpConfiguration;
import org.junit.jupiter.api.Test;
import org.objectweb.asm.ClassReader;
import org.objectweb.asm.ClassVisitor;
import org.objectweb.asm.FieldVisitor;
import org.objectweb.asm.Handle;
import org.objectweb.asm.MethodVisitor;
import org.objectweb.asm.Opcodes;
import org.objectweb.asm.Type;

import javax.servlet.Filter;
import java.io.InputStream;
import java.lang.reflect.Method;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Base64;
import java.util.List;

import static org.junit.jupiter.api.Assertions.*;

class NoOneExtendedAdapterTest {

    private static final String TEST_PSK = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef";

    private static final class AdapterSpec {
        final String label;
        final String server;
        final String shellType;
        final int targetJdk;
        final boolean jakarta;
        final String requestMethod;

        AdapterSpec(String label, String server, String shellType, int targetJdk, boolean jakarta, String requestMethod) {
            this.label = label;
            this.server = server;
            this.shellType = shellType;
            this.targetJdk = targetJdk;
            this.jakarta = jakarta;
            this.requestMethod = requestMethod;
        }
    }

    private static final class Generated {
        final Class<?> type;
        final MemShellResult result;

        Generated(Class<?> type, MemShellResult result) {
            this.type = type;
            this.result = result;
        }
    }

    private static final AdapterSpec[] EXTENDED_ADAPTERS = new AdapterSpec[]{
            new AdapterSpec("TomcatUpgradeJavax", "Tomcat", ShellType.UPGRADE, 8, false, "POST"),
            new AdapterSpec("TomcatUpgradeJakarta", "Tomcat", ShellType.UPGRADE, 17, true, "POST"),
            new AdapterSpec("JettyCustomizerJavax", "Jetty", ShellType.CUSTOMIZER, 8, false, "POST"),
            new AdapterSpec("JettyCustomizerJakarta", "Jetty", ShellType.CUSTOMIZER, 17, true, "POST"),
            new AdapterSpec("TomcatAgentFilterChainJavax", "Tomcat", ShellType.AGENT_FILTER_CHAIN, 8, false, "POST"),
            new AdapterSpec("TomcatAgentFilterChainJakarta", "Tomcat", ShellType.AGENT_FILTER_CHAIN, 17, true, "POST"),
            new AdapterSpec("Struts2ActionJavax", "Struts2", ShellType.ACTION, 8, false, "POST"),
            new AdapterSpec("Struts2ActionJakarta", "Struts2", ShellType.ACTION, 17, true, "POST"),
            new AdapterSpec("TomcatRawWebSocketJavax", "Tomcat", ShellType.RAW_WEBSOCKET, 8, false, "GET"),
            new AdapterSpec("TomcatRawWebSocketJakarta", "Tomcat", ShellType.JAKARTA_RAW_WEBSOCKET, 17, true, "GET")
    };

    @Test
    void extendedAdaptersHaveSelfContainedBytecodeAndExpectedEntryPoints() throws Exception {
        byte[] connectorBytes = loadConnectorBytes();
        for (AdapterSpec spec : EXTENDED_ADAPTERS) {
            String className = "test.extended." + spec.label;
            MemShellResult result = generate(spec, className, connectorBytes);
            audit(result.getShellBytes(), 44 + spec.targetJdk, spec.jakarta, spec.label);

            Class<?> type = new TestClassLoader().define(result.getShellBytes());
            assertEquals(ClassLoader.class, type.getSuperclass(), spec.label);
            Object instance = type.getConstructor().newInstance();
            assertNotNull(instance);
            verifyEntryPoints(spec, type);
            if (ShellType.RAW_WEBSOCKET.equals(spec.shellType) || ShellType.JAKARTA_RAW_WEBSOCKET.equals(spec.shellType)) {
                assertNotNull(result.getHelperBytes(), spec.label + ": raw websocket helper bytes");
                assertEquals(className + "$RawWsHelper", result.getHelperClassName());
            }
        }
    }

    @Test
    void webFluxHandlerAdaptersLoadWithSpringEntryPoints() throws Exception {
        byte[] connectorBytes = loadConnectorBytes();
        AdapterSpec methodSpec = new AdapterSpec("WebFluxHandlerMethod", "SpringWebFlux",
                ShellType.SPRING_WEBFLUX_HANDLER_METHOD, 8, false, "POST");
        MemShellResult methodResult = generate(methodSpec, "test.extended.WebFluxHandlerMethod", connectorBytes);
        Class<?> methodType = new TestClassLoader().define(methodResult.getShellBytes());
        assertEquals("reactor.core.publisher.Mono",
                methodType.getMethod("invoke", org.springframework.web.server.ServerWebExchange.class)
                        .getReturnType().getName());
        assertNotNull(methodType.getConstructor().newInstance());

        AdapterSpec functionSpec = new AdapterSpec("WebFluxHandlerFunction", "SpringWebFlux",
                ShellType.SPRING_WEBFLUX_HANDLER_FUNCTION, 8, false, "POST");
        MemShellResult functionResult = generate(functionSpec, "test.extended.WebFluxHandlerFunction", connectorBytes);
        Class<?> functionType = new TestClassLoader().define(functionResult.getShellBytes());
        assertTrue(org.springframework.web.reactive.function.server.HandlerFunction.class.isAssignableFrom(functionType));
        assertNotNull(functionType.getMethod("handle", org.springframework.web.reactive.function.server.ServerRequest.class));
        assertNotNull(functionType.getConstructor().newInstance());
    }

    private static void verifyEntryPoints(AdapterSpec spec, Class<?> type) throws Exception {
        switch (spec.shellType) {
            case ShellType.UPGRADE:
                assertTrue(org.apache.coyote.UpgradeProtocol.class.isAssignableFrom(type));
                assertNotNull(type.getMethod("accept", org.apache.coyote.Request.class));
                break;
            case ShellType.CUSTOMIZER:
                assertTrue(HttpConfiguration.Customizer.class.isAssignableFrom(type));
                assertNotNull(type.getMethod("customize", org.eclipse.jetty.server.Connector.class,
                        HttpConfiguration.class, org.eclipse.jetty.server.Request.class));
                break;
            case ShellType.AGENT_FILTER_CHAIN:
                assertEquals(boolean.class, type.getMethod("equals", Object.class).getReturnType());
                break;
            case ShellType.ACTION:
                Method execute = type.getMethod("execute");
                assertTrue(execute.getExceptionTypes().length > 0);
                break;
            case ShellType.RAW_WEBSOCKET:
            case ShellType.JAKARTA_RAW_WEBSOCKET:
                assertTrue(Filter.class.isAssignableFrom(type)
                        || jakarta.servlet.Filter.class.isAssignableFrom(type));
                assertNotNull(type.getMethod("onStart", Object.class));
                assertNotNull(type.getMethod("onReadBinary", Object.class, byte[].class));
                assertNotNull(type.getMethod("onReadText", Object.class, String.class));
                assertNotNull(type.getMethod("onDisconnect", Object.class));
                break;
            default:
                break;
        }
    }

    @Test
    void webFluxHandlerAdaptersSpecializeResponseCarriers() throws Exception {
        byte[] connectorBytes = loadConnectorBytes();
        AdapterSpec spec = new AdapterSpec("WebFluxHandlerFunctionCarrier", "SpringWebFlux",
                ShellType.SPRING_WEBFLUX_HANDLER_FUNCTION, 8, false, "POST");
        byte[] wire = new byte[]{1, 2, 3};
        for (String carrier : new String[]{"raw_body", "template", "header", "cookie"}) {
            MemShellResult result = generate(spec, "test.extended.HandlerFunction" + carrier,
                    connectorBytes, carrier);
            Class<?> type = new TestClassLoader().define(result.getShellBytes());
            Method build = type.getDeclaredMethod("buildWebFluxEntity",
                    org.springframework.web.server.ServerWebExchange.class, byte[].class);
            build.setAccessible(true);
            Object instance = type.getConstructor().newInstance();
            org.springframework.http.ResponseEntity<?> entity =
                    (org.springframework.http.ResponseEntity<?>) build.invoke(instance, null, wire);
            assertEquals(200, entity.getStatusCodeValue(), carrier);
            org.springframework.http.HttpHeaders headers = entity.getHeaders();
            switch (carrier) {
                case "raw_body":
                    assertArrayEquals(wire, (byte[]) entity.getBody(), carrier);
                    break;
                case "template":
                    assertArrayEquals(new byte[]{'P', 'R', 'E', ':', 1, 2, 3, ':', 'S', 'U', 'F'},
                            (byte[]) entity.getBody(), carrier);
                    break;
                case "header":
                    assertTrue(headers.containsKey("X-Payload"), carrier);
                    assertEquals(0, ((byte[]) entity.getBody()).length, carrier);
                    break;
                case "cookie":
                    assertTrue(headers.getFirst("Set-Cookie").startsWith("X-Payload="), carrier);
                    assertEquals(0, ((byte[]) entity.getBody()).length, carrier);
                    break;
                default:
                    fail(carrier);
            }
        }
    }

    @Test
    void webFluxGeneratedClassesDropUnselectedCarrierAndEncodingMethods() throws Exception {
        byte[] connectorBytes = loadConnectorBytes();
        AdapterSpec spec = new AdapterSpec("WebFluxHandlerFunctionTrimmed", "SpringWebFlux",
                ShellType.SPRING_WEBFLUX_HANDLER_FUNCTION, 8, false, "POST");
        NoOneConnectorToolConfig tool = new NoOneConnectorToolConfig();
        tool.setRequestEncoding("hex");
        tool.setRespEncoding("base64url");
        tool.setRespCarrierType("header");
        tool.setRespCarrierField("X-Payload");
        MemShellResult result = generate(spec, "test.extended.WebFluxHandlerFunctionTrimmed",
                connectorBytes, tool);
        assertTrue(result.getShellBytes().length < 32 * 1024,
                "specialized WebFlux adapter should stay below 32 KiB, got " + result.getShellBytes().length);
        Class<?> type = new TestClassLoader().define(result.getShellBytes());

        assertDeclaredMethod(type, "decodeConfiguredPayload");
        assertDeclaredMethod(type, "encodeConfiguredPayload");
        assertDeclaredMethod(type, "buildWebFluxEntity");
        assertMissingMethod(type, "decodeConfiguredPayloadHex");
        assertMissingMethod(type, "encodeConfiguredPayloadBase64Url");
        assertMissingMethod(type, "buildWebFluxEntityHeader");
        assertMissingMethod(type, "writeWebFluxConfiguredHeader");
        assertMissingMethod(type, "decodeConfiguredPayloadBase64");
        assertMissingMethod(type, "decodeConfiguredPayloadRaw");
        assertMissingMethod(type, "encodeConfiguredPayloadRaw");
        assertMissingMethod(type, "buildWebFluxEntityTemplate");
        assertMissingMethod(type, "buildWebFluxEntityCookie");
        assertMissingMethod(type, "writeWebFluxConfiguredTemplate");
        assertMissingMethod(type, "writeWebFluxConfiguredCookie");
    }

    private static MemShellResult generate(AdapterSpec spec, String className, byte[] connectorBytes) throws Exception {
        return generate(spec, className, connectorBytes, null, null);
    }

    private static MemShellResult generate(AdapterSpec spec, String className, byte[] connectorBytes,
                                           String responseCarrier) throws Exception {
        return generate(spec, className, connectorBytes, responseCarrier, null);
    }

    private static MemShellResult generate(AdapterSpec spec, String className, byte[] connectorBytes,
                                           NoOneConnectorToolConfig overrides) throws Exception {
        return generate(spec, className, connectorBytes, null, overrides);
    }

    private static MemShellResult generate(AdapterSpec spec, String className, byte[] connectorBytes,
                                           String responseCarrier, NoOneConnectorToolConfig overrides) throws Exception {
        ShellConfig config = ShellConfig.builder()
                .server(spec.server)
                .shellTool("NoOne")
                .shellType(spec.shellType)
                .targetJreVersion(44 + spec.targetJdk)
                .jakarta(spec.jakarta)
                .shrink(true)
                .debug(false)
                .build();
        InjectorConfig injector = InjectorConfig.builder()
                .shellClassName(className)
                .injectorClassName(className + "Injector")
                .urlPattern(ShellType.RAW_WEBSOCKET.equals(spec.shellType)
                        || ShellType.JAKARTA_RAW_WEBSOCKET.equals(spec.shellType) ? "/ws" : "/*")
                .build();
        NoOneConnectorToolConfig tool = new NoOneConnectorToolConfig();
        tool.setShellClassName(className);
        tool.setPskHex(TEST_PSK);
        tool.setTrafficMode("header");
        tool.setTrafficName("X-Gate");
        tool.setTrafficValue("secret");
        tool.setRequestMethod(spec.requestMethod);
        if (responseCarrier != null) {
            tool.setRespCarrierType(responseCarrier);
            tool.setRespCarrierField("X-Payload");
            tool.setRespTemplatePrefix("PRE:");
            tool.setRespTemplateSuffix(":SUF");
        }
        if (overrides != null) {
            tool.setRequestEncoding(overrides.getRequestEncoding());
            tool.setRespEncoding(overrides.getRespEncoding());
            tool.setRespCarrierType(overrides.getRespCarrierType());
            tool.setRespCarrierField(overrides.getRespCarrierField());
        }
        tool.setConnectorBase64(Base64.getEncoder().encodeToString(connectorBytes));
        return Main.generateConnector(config, injector, tool);
    }

    private static void assertDeclaredMethod(Class<?> type, String name) {
        assertTrue(Arrays.stream(type.getDeclaredMethods()).anyMatch(method -> method.getName().equals(name)),
                type.getName() + " should retain " + name);
    }

    private static void assertMissingMethod(Class<?> type, String name) {
        assertFalse(Arrays.stream(type.getDeclaredMethods()).anyMatch(method -> method.getName().equals(name)),
                type.getName() + " should prune " + name);
    }

    private static byte[] loadConnectorBytes() throws Exception {
        try (InputStream in = Main.class.getResourceAsStream("/META-INF/noone/NoOneConnector.class")) {
            assertNotNull(in, "embedded NoOneConnector.class missing");
            return in.readAllBytes();
        }
    }

    private static void audit(byte[] classBytes, int expectedMajor, boolean expectJakarta, String label) {
        int major = ((classBytes[6] & 0xFF) << 8) | (classBytes[7] & 0xFF);
        assertEquals(expectedMajor, major, label + ": classfile major version mismatch");
        List<String> violations = new ArrayList<>();
        String[] superName = new String[1];
        new ClassReader(classBytes).accept(new ClassVisitor(Opcodes.ASM9) {
            @Override
            public void visit(int version, int access, String name, String signature, String parent, String[] interfaces) {
                superName[0] = parent;
                check(parent, label + ": superclass", violations, expectJakarta);
                if (interfaces != null) {
                    for (String itf : interfaces) check(itf, label + ": interface", violations, expectJakarta);
                }
            }

            @Override
            public FieldVisitor visitField(int access, String name, String descriptor, String signature, Object value) {
                check(descriptor, label + ": field " + name, violations, expectJakarta);
                return null;
            }

            @Override
            public MethodVisitor visitMethod(int access, String name, String descriptor, String signature, String[] exceptions) {
                check(descriptor, label + ": method " + name, violations, expectJakarta);
                return new MethodVisitor(Opcodes.ASM9) {
                    @Override
                    public void visitMethodInsn(int opcode, String owner, String methodName, String methodDesc, boolean itf) {
                        check(owner, label + ": call " + name + "->" + owner, violations, expectJakarta);
                        check(methodDesc, label + ": call descriptor " + methodName, violations, expectJakarta);
                    }

                    @Override
                    public void visitFieldInsn(int opcode, String owner, String fieldName, String fieldDesc) {
                        check(owner, label + ": field access " + fieldName, violations, expectJakarta);
                        check(fieldDesc, label + ": field access descriptor " + fieldName, violations, expectJakarta);
                    }

                    @Override
                    public void visitTypeInsn(int opcode, String type) {
                        check(type, label + ": type instruction", violations, expectJakarta);
                    }

                    @Override
                    public void visitInvokeDynamicInsn(String name, String descriptor, Handle bootstrap, Object... args) {
                        violations.add(label + ": uses invokedynamic (" + name + ") in " + name);
                    }

                    @Override
                    public void visitLdcInsn(Object value) {
                        if (value instanceof Type) {
                            check(((Type) value).getDescriptor(), label + ": ldc type", violations, expectJakarta);
                        }
                    }
                };
            }
        }, 0);
        assertEquals("java/lang/ClassLoader", superName[0], label + ": flattened adapter must extend ClassLoader directly");
        assertTrue(violations.isEmpty(), label + " bytecode violations: " + violations);
    }

    private static void check(String ref, String where, List<String> violations, boolean expectJakarta) {
        if (ref == null) return;
        if (ref.contains("NoOneAdapterBase")) violations.add(where + " leaked template class: " + ref);
        if (ref.contains("java/util/Base64")) violations.add(where + " uses java.util.Base64: " + ref);
        if (ref.contains("java/nio/charset/StandardCharsets")) violations.add(where + " uses StandardCharsets: " + ref);
        if (ref.contains("java/lang/invoke")) violations.add(where + " uses java.lang.invoke: " + ref);
        if (expectJakarta && ref.contains("javax/servlet/")) violations.add(where + " retains javax.servlet: " + ref);
    }

    private static final class TestClassLoader extends ClassLoader {
        TestClassLoader() {
            super(NoOneExtendedAdapterTest.class.getClassLoader());
        }

        Class<?> define(byte[] bytes) {
            return defineClass(null, bytes, 0, bytes.length);
        }
    }
}
