package com.noone.javagen.adapter;

import com.noone.javagen.Main;
import com.noone.javagen.Nnep2TestVectors;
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
import javax.servlet.FilterChain;
import javax.servlet.FilterConfig;
import javax.servlet.ServletException;
import javax.servlet.ServletRequest;
import javax.servlet.ServletResponse;
import javax.servlet.http.HttpServlet;
import javax.servlet.http.HttpServletRequest;
import javax.servlet.http.HttpServletResponse;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.net.HttpURLConnection;
import java.net.URL;
import java.lang.reflect.Method;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Base64;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

import org.apache.catalina.Context;
import org.apache.catalina.startup.Tomcat;
import org.apache.tomcat.util.descriptor.web.FilterDef;
import org.apache.tomcat.util.descriptor.web.FilterMap;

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
            new AdapterSpec("JettyCustomizerJavax", "Jetty", ShellType.CUSTOMIZER, 8, false, "POST"),
            new AdapterSpec("JettyCustomizerJakarta", "Jetty", ShellType.CUSTOMIZER, 17, true, "POST"),
            new AdapterSpec("TomcatAgentFilterChainJavax", "Tomcat", ShellType.AGENT_FILTER_CHAIN, 8, false, "POST"),
            new AdapterSpec("TomcatAgentFilterChainJakarta", "Tomcat", ShellType.AGENT_FILTER_CHAIN, 17, true, "POST"),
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
                assertRawWebSocketPruned(result.getShellBytes(), spec.label);
            }
        }
    }

    private static void assertRawWebSocketPruned(byte[] bytes, String label) {
        org.objectweb.asm.tree.ClassNode node = new org.objectweb.asm.tree.ClassNode();
        new ClassReader(bytes).accept(node, 0);
        java.util.Set<String> methods = new java.util.HashSet<>();
        for (org.objectweb.asm.tree.MethodNode method : node.methods) {
            methods.add(method.name);
        }
        for (String forbidden : new String[]{
                "handleNnep", "handleNnepPipeline", "handleNnepStandalone",
                "readBody", "readBodyRaw", "writeConfiguredResponse",
                "writeConfiguredResponseRawBody", "writeFallbackResponse",
                "writeNnepResponse", "bridgeCommand",
                "streamRequest", "duplexFormat"
        }) {
            assertFalse(methods.contains(forbidden), label + " should prune HTTP method " + forbidden);
        }
        assertTrue(bytes.length <= 19 * 1024, label + " pure WebSocket adapter too large: " + bytes.length);
    }

    @Test
    void adapterFamiliesDoNotShareContainerDependencies() throws Exception {
        byte[] connectorBytes = loadConnectorBytes();
        AdapterSpec servletSpec = new AdapterSpec("ServletIsolation", "Tomcat",
                ShellType.FILTER, 6, false, "POST");
        AdapterSpec webFluxSpec = new AdapterSpec("WebFluxIsolation", "SpringWebFlux",
                ShellType.SPRING_WEBFLUX_HANDLER_FUNCTION, 8, false, "POST");
        AdapterSpec webFilterSpec = new AdapterSpec("WebFluxFilterIsolation", "SpringWebFlux",
                ShellType.SPRING_WEBFLUX_WEB_FILTER, 8, false, "POST");
        AdapterSpec nettySpec = new AdapterSpec("NettyIsolation", "SpringWebFlux",
                ShellType.NETTY_HANDLER, 8, false, "POST");

        byte[] servlet = generate(servletSpec, "test.isolation.Servlet", connectorBytes).getShellBytes();
        byte[] webFlux = generate(webFluxSpec, "test.isolation.WebFlux", connectorBytes).getShellBytes();
        byte[] webFilter = generate(webFilterSpec, "test.isolation.WebFluxFilter", connectorBytes).getShellBytes();
        byte[] netty = generate(nettySpec, "test.isolation.Netty", connectorBytes).getShellBytes();
        assertNoConstantPoolReferences(servlet, "reactor/", "io/netty/");
        assertNoConstantPoolReferences(webFlux, "javax/servlet/", "io/netty/");
        assertNoConstantPoolReferences(webFilter, "javax/servlet/", "io/netty/");
        assertNoConstantPoolReferences(netty, "javax/servlet/", "reactor/", "org/springframework/");
        assertNoConstantPoolReferences(servlet, "com/noone/javagen/adapter/");
        assertNoConstantPoolReferences(webFlux, "com/noone/javagen/adapter/");
        assertNoConstantPoolReferences(netty, "com/noone/javagen/adapter/");
        assertEquals(ClassLoader.class, new TestClassLoader().define(servlet).getSuperclass());
        assertEquals(ClassLoader.class, new TestClassLoader().define(webFlux).getSuperclass());
        assertEquals(ClassLoader.class, new TestClassLoader().define(netty).getSuperclass());
    }

    @Test
    void jdk8ReactiveAdaptersDoNotRequireJdk11Chacha() throws Exception {
        AdapterSpec[] specs = new AdapterSpec[]{
                new AdapterSpec("WebFlux", "SpringWebFlux", ShellType.SPRING_WEBFLUX_WEB_FILTER, 8, false, "POST"),
                new AdapterSpec("Netty", "SpringWebFlux", ShellType.NETTY_HANDLER, 8, false, "POST")
        };
        for (AdapterSpec spec : specs) {
            byte[] bytes = generate(spec, "test.chacha." + spec.label, readFixtureConnector()).getShellBytes();
            assertNoConstantPoolReferences(bytes, "javax/crypto/spec/ChaCha20ParameterSpec");
        }
    }

    private static void assertNoConstantPoolReferences(byte[] bytes, String... forbidden) {
        ClassReader reader = new ClassReader(bytes);
        for (int index = 1; index < reader.getItemCount(); index++) {
            int offset = reader.getItem(index);
            if (offset <= 0 || (bytes[offset - 1] & 0xff) != 1) continue;
            int length = reader.readUnsignedShort(offset);
            String value = new String(bytes, offset + 2, length, java.nio.charset.StandardCharsets.UTF_8);
            for (String prefix : forbidden) {
                assertFalse(value.contains(prefix), "constant pool reference " + prefix + ": " + value);
            }
        }
    }

    @Test
    void webFluxArtifactsAvoidSpringVersionSpecificDescriptors() throws Exception {
        List<String> labels = new ArrayList<>();
        List<byte[]> artifacts = new ArrayList<>();
        Class<?>[] templates = new Class<?>[]{
                NoOneWebFluxAdapterBase.class,
                NoOneSpringWebFluxWebFilterAdapter.class,
                NoOneSpringWebFluxHandlerMethodAdapter.class,
                NoOneSpringWebFluxHandlerFunctionAdapter.class,
                com.noone.javagen.bridge.NoOneWebFluxStreamBridge.class
        };
        for (Class<?> template : templates) {
            labels.add(template.getName());
            String resource = "/" + template.getName().replace('.', '/') + ".class";
            try (InputStream input = template.getResourceAsStream(resource)) {
                assertNotNull(input, resource);
                artifacts.add(input.readAllBytes());
            }
        }
        labels.add("exported WebFluxStreamBridge");
        artifacts.add(NoOneStreamBridgeFixture.bridge(NoOneStreamBridgeFixture.WEBFLUX));
        AdapterSpec[] generatedSpecs = new AdapterSpec[]{
                new AdapterSpec("WebFilterDescriptors", "SpringWebFlux",
                        ShellType.SPRING_WEBFLUX_WEB_FILTER, 8, false, "POST"),
                new AdapterSpec("HandlerMethodDescriptors", "SpringWebFlux",
                        ShellType.SPRING_WEBFLUX_HANDLER_METHOD, 8, false, "POST"),
                new AdapterSpec("HandlerFunctionDescriptors", "SpringWebFlux",
                        ShellType.SPRING_WEBFLUX_HANDLER_FUNCTION, 8, false, "POST")
        };
        byte[] connectorBytes = loadConnectorBytes();
        for (AdapterSpec spec : generatedSpecs) {
            labels.add(spec.label);
            artifacts.add(generate(spec, "test.compatibility." + spec.label, connectorBytes).getShellBytes());
        }
        for (int index = 0; index < artifacts.size(); index++) {
            assertSpringBytecodeCompatible(artifacts.get(index), labels.get(index));
        }
    }

    private static void assertSpringBytecodeCompatible(byte[] bytes, String label) {
        String[] forbidden = new String[]{
                "org/springframework/http/server/reactive/ServerHttpResponse.setStatusCode:(Lorg/springframework/http/HttpStatus;)Z",
                "org/springframework/http/ResponseEntity.<init>:(Ljava/lang/Object;Lorg/springframework/util/MultiValueMap;Lorg/springframework/http/HttpStatus;)V",
                "org/springframework/http/ResponseEntity.status:(Lorg/springframework/http/HttpStatus;)Lorg/springframework/http/ResponseEntity$BodyBuilder;",
                "org/springframework/http/ResponseEntity.getStatusCode:()Lorg/springframework/http/HttpStatus;",
                "org/springframework/http/HttpHeaders.containsKey:(Ljava/lang/Object;)Z",
                "org/springframework/http/HttpHeaders.putAll:(Ljava/util/Map;)V",
                "org/springframework/web/reactive/function/server/ServerRequest.exchange:()Lorg/springframework/web/server/ServerWebExchange;"
        };
        org.objectweb.asm.tree.ClassNode node = new org.objectweb.asm.tree.ClassNode();
        new ClassReader(bytes).accept(node, 0);
        for (org.objectweb.asm.tree.MethodNode method : node.methods) {
            for (org.objectweb.asm.tree.AbstractInsnNode instruction : method.instructions) {
                if (!(instruction instanceof org.objectweb.asm.tree.MethodInsnNode)) continue;
                org.objectweb.asm.tree.MethodInsnNode call = (org.objectweb.asm.tree.MethodInsnNode) instruction;
                String reference = call.owner + "." + call.name + ":" + call.desc;
                for (String incompatible : forbidden) {
                    assertFalse(incompatible.equals(reference), label + " contains " + reference + " in " + method.name);
                }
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
            case ShellType.CUSTOMIZER:
                assertTrue(HttpConfiguration.Customizer.class.isAssignableFrom(type));
                assertNotNull(type.getMethod("customize", org.eclipse.jetty.server.Connector.class,
                        HttpConfiguration.class, org.eclipse.jetty.server.Request.class));
                break;
            case ShellType.AGENT_FILTER_CHAIN:
                assertEquals(boolean.class, type.getMethod("equals", Object.class).getReturnType());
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
        AdapterSpec spec = new AdapterSpec("WebFluxHandlerMethodCarrier", "SpringWebFlux",
                ShellType.SPRING_WEBFLUX_HANDLER_METHOD, 8, false, "POST");
        byte[] wire = new byte[]{1, 2, 3};
        for (String carrier : new String[]{"raw_body", "template", "header", "cookie"}) {
            MemShellResult result = generate(spec, "test.extended.HandlerMethod" + carrier,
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
        byte[] connectorBytes = readFixtureConnector();
        byte[] psk = hexBytes(TEST_PSK);
        byte[] siteBaseId = new byte[]{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12};
        byte[] requestBytes = Nnep2TestVectors.unaryRequest(psk, siteBaseId,
                (int) (System.currentTimeMillis() / 1000L), 0, Nnep2TestVectors.echoOpenPayload());
        AdapterSpec spec = new AdapterSpec("WebFluxHandlerFunctionTrimmed", "SpringWebFlux",
                ShellType.SPRING_WEBFLUX_HANDLER_FUNCTION, 8, false, "POST");
        NoOneConnectorToolConfig tool = new NoOneConnectorToolConfig();
        tool.setRequestEncoding("raw");
        tool.setRespEncoding("raw");
        tool.setRespCarrierType("raw_body");
        tool.setSiteBaseIdHex("0102030405060708090a0b0c");
        MemShellResult result = generate(spec, "test.extended.WebFluxHandlerFunctionTrimmed",
                connectorBytes, tool);
        assertTrue(result.getShellBytes().length < 22 * 1024,
                "specialized WebFlux adapter with the Mux Host ABI should stay below 22 KiB, got "
                        + result.getShellBytes().length);
        Class<?> type = new TestClassLoader().define(result.getShellBytes());
        Object adapter = type.getConstructor().newInstance();
        assertFalse(java.lang.reflect.InvocationHandler.class.isAssignableFrom(type));
        assertMissingMethod(type, "invoke");
        assertDeclaredMethod(type, "equals");

        assertDeclaredMethod(type, "decodeConfiguredPayload");
        assertDeclaredMethod(type, "encodeConfiguredPayload");
        assertDeclaredMethod(type, "writeWebFluxConfigured");
        assertDeclaredMethod(type, "handleNnepWebFlux");
        assertMissingMethod(type, "decodeConfiguredPayloadBase64");
        assertMissingMethod(type, "encodeConfiguredPayloadBase64");
        assertMissingMethod(type, "buildWebFluxEntityHeader");
        assertMissingMethod(type, "buildWebFluxEntity");
        assertMissingMethod(type, "handleNnepWebFluxEntity");
        assertMissingMethod(type, "buildWebFluxEntityTemplate");
        assertMissingMethod(type, "buildWebFluxEntityCookie");
        assertMissingMethod(type, "writeWebFluxConfiguredTemplate");
        assertMissingMethod(type, "writeWebFluxConfiguredCookie");

        Object connector = NoOneBootstrapFixture.stage(adapter, psk,
                siteBaseId, connectorBytes,
                AdapterTestConnector.class.getName());
        Class<?> loadedConnector = connector.getClass();
        org.springframework.http.server.reactive.HttpHandler handler =
                org.springframework.web.reactive.function.server.RouterFunctions.toHttpHandler(
                        org.springframework.web.reactive.function.server.RouterFunctions.route(
                                org.springframework.web.reactive.function.server.RequestPredicates.POST("/"),
                                (org.springframework.web.reactive.function.server.HandlerFunction<org.springframework.web.reactive.function.server.ServerResponse>) adapter));
        reactor.netty.DisposableServer server = reactor.netty.http.server.HttpServer.create().port(0)
                .handle(new org.springframework.http.server.reactive.ReactorHttpHandlerAdapter(handler)).bindNow();
        try {
            byte[] response = reactor.netty.http.client.HttpClient.create()
                    .headers(headers -> headers.add("X-Gate", "secret"))
                    .post().uri("http://127.0.0.1:" + server.port() + "/")
                    .send((request, output) -> output.sendByteArray(reactor.core.publisher.Mono.just(requestBytes)))
                    .responseSingle((metadata, body) -> {
                        assertEquals(200, metadata.status().code());
                        return body.asByteArray();
                    }).block();
            assertArrayEquals(requestBytes, response);
            assertArrayEquals(siteBaseId,
                    (byte[]) loadedConnector.getDeclaredField("receivedSiteBaseId").get(null));
            assertEquals(9 | 0x0100, loadedConnector.getDeclaredField("receivedRuntimeFlags").getInt(null));
            assertSame(adapter, loadedConnector.getDeclaredField("receivedHostHook").get(null));
            String frameThread = (String) loadedConnector.getDeclaredField("frameThread").get(null);
            assertNotNull(frameThread);
            assertFalse(frameThread.startsWith("reactor-http-"), frameThread);
        } finally {
            server.disposeNow();
        }
    }

    @Test
    void generatedFamiliesUseFourArgumentConnectorAndExactRuntimeFlags() throws Exception {
        AdapterSpec[] specs = new AdapterSpec[]{
                new AdapterSpec("Servlet", "Tomcat", ShellType.SERVLET, 8, false, "POST"),
                new AdapterSpec("JakartaServlet", "Tomcat", ShellType.JAKARTA_SERVLET, 17, true, "POST"),
                new AdapterSpec("AgentFilterChain", "Tomcat", ShellType.AGENT_FILTER_CHAIN, 8, false, "POST"),
                new AdapterSpec("JakartaAgentFilterChain", "Tomcat", ShellType.AGENT_FILTER_CHAIN, 17, true, "POST"),
                new AdapterSpec("WebFlux", "SpringWebFlux", ShellType.SPRING_WEBFLUX_HANDLER_FUNCTION, 8, false, "POST"),
                new AdapterSpec("Netty", "SpringWebFlux", ShellType.NETTY_HANDLER, 8, false, "POST"),
                new AdapterSpec("RawWebSocket", "Tomcat", ShellType.RAW_WEBSOCKET, 8, false, "GET"),
                new AdapterSpec("JakartaRawWebSocket", "Tomcat", ShellType.JAKARTA_RAW_WEBSOCKET, 17, true, "GET")
        };
        int[] expectedFlags = new int[]{
                2 | 0x0100, 4 | 0x0300, 2 | 0x0100, 4 | 0x0300,
                9 | 0x0100, 17 | 0x0100, 32 | 0x0100, 32 | 0x0300
        };
        for (int index = 0; index < specs.length; index++) {
            AdapterSpec spec = specs[index];
            NoOneConnectorToolConfig overrides = new NoOneConnectorToolConfig();
            overrides.setSiteBaseIdHex("0102030405060708090a0b0c");
            MemShellResult result = generate(spec, "test.flags." + spec.label, readFixtureConnector(), overrides);
            Class<?> type = new TestClassLoader().define(result.getShellBytes());
            Object adapter = type.getConstructor().newInstance();
            Object connectorInstance = NoOneBootstrapFixture.stage(adapter, hexBytes(TEST_PSK),
                    new byte[]{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}, readFixtureConnector(),
                    AdapterTestConnector.class.getName());
            Class<?> connector = connectorInstance.getClass();
            assertEquals(expectedFlags[index], connector.getDeclaredField("receivedRuntimeFlags").getInt(null), spec.label);
            assertArrayEquals(new byte[]{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12},
                    (byte[]) connector.getDeclaredField("receivedSiteBaseId").get(null), spec.label);
            assertSame(adapter, connector.getDeclaredField("receivedHostHook").get(null), spec.label);
        }
    }

    @Test
    void headerCarrierAdapterRetainsChunkedRequestAndResponsePullRoundTrip() throws Exception {
        AdapterSpec spec = new AdapterSpec("HeaderCarrierBootstrap", "Tomcat",
                ShellType.FILTER, 8, false, "POST");
        NoOneConnectorToolConfig overrides = new NoOneConnectorToolConfig();
        overrides.setSiteBaseIdHex("0102030405060708090a0b0c");
        overrides.setRequestCarrierType("header");
        overrides.setRequestEncoding("base64url");
        overrides.setRespCarrierType("header");
        overrides.setRespCarrierField("X-Payload");
        overrides.setRespEncoding("base64url");
        byte[] connectorBytes = readFixtureConnector();
        MemShellResult result = generate(spec, "test.extended.HeaderCarrierBootstrap",
                connectorBytes, "header", overrides);
        Class<?> type = new TestClassLoader().define(result.getShellBytes());
        Object adapter = type.getConstructor().newInstance();
        byte[] psk = hexBytes(TEST_PSK);
        byte[] siteBaseId = new byte[]{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12};
        Object connector = NoOneBootstrapFixture.stage(adapter, psk, siteBaseId,
                connectorBytes, AdapterTestConnector.class.getName());
        assertNotNull(connector);

        Tomcat tomcat = new Tomcat();
        tomcat.setPort(0);
        Context context = tomcat.addContext("", null);
        context.setParentClassLoader(type.getClassLoader());
        Tomcat.addServlet(context, "downstream", new HttpServlet() {
        });
        context.addServletMappingDecoded("/*", "downstream");
        FilterDef definition = new FilterDef();
        definition.setFilterName("generated");
        definition.setFilter((Filter) adapter);
        context.addFilterDef(definition);
        FilterMap mapping = new FilterMap();
        mapping.setFilterName("generated");
        mapping.addURLPattern("/*");
        context.addFilterMap(mapping);
        tomcat.start();
        String baseURL = "http://127.0.0.1:" + tomcat.getConnector().getLocalPort();

        try {
        Map<String, Object> business = new LinkedHashMap<>();
        business.put("op", "ping");
        business.put("padding", "x".repeat(6000));
        byte[] innerWire = Nnep2TestVectors.unaryRequest(psk, siteBaseId,
                NoOneBootstrapFixture.now(), business);
        byte[] transferId = new byte[]{8, 7, 6, 5, 4, 3, 2, 1};
        int chunkSize = (innerWire.length + 3) / 4;
        byte[] echoed = null;
        for (int index = 0; index < 4; index++) {
            int start = index * chunkSize;
            int end = Math.min(innerWire.length, start + chunkSize);
            byte[] response = sendHeaderCarrierRequest(baseURL,
                    NoOneBootstrapFixture.chunkedFrame(psk, siteBaseId, transferId,
                            index, 4, innerWire, Arrays.copyOfRange(innerWire, start, end)));
            if (index < 3) {
                assertArrayEquals(new byte[]{'N', 'N', 'B', 'S', 5, 0, 0, (byte) (index + 1)},
                        NoOneBootstrapFixture.decryptResponse(response, psk, siteBaseId));
            } else {
                echoed = response;
            }
        }
        byte[] descriptor = NoOneBootstrapFixture.decryptResponse(echoed, psk, siteBaseId);
        assertTrue(descriptor.length > 22);
        assertEquals("NNBS", new String(descriptor, 0, 4, java.nio.charset.StandardCharsets.US_ASCII));
        assertEquals(5, descriptor[4] & 255);
        assertEquals(4, descriptor[5] & 255);
        byte[] responseId = Arrays.copyOfRange(descriptor, 6, 14);
        assertEquals(innerWire.length, java.nio.ByteBuffer.wrap(descriptor).getInt(14));
        assertEquals(0, java.nio.ByteBuffer.wrap(descriptor).getInt(18));
        ByteArrayOutputStream pulled = new ByteArrayOutputStream();
        pulled.write(descriptor, 22, descriptor.length - 22);
        while (pulled.size() < innerWire.length) {
            int offset = pulled.size();
            byte[] part = sendHeaderCarrierRequest(baseURL,
                    NoOneBootstrapFixture.pullFrame(psk, siteBaseId, responseId, offset));
            byte[] plain = NoOneBootstrapFixture.decryptResponse(part, psk, siteBaseId);
            assertEquals(4, plain[5] & 255);
            assertArrayEquals(responseId, Arrays.copyOfRange(plain, 6, 14));
            assertEquals(innerWire.length, java.nio.ByteBuffer.wrap(plain).getInt(14));
            assertEquals(offset, java.nio.ByteBuffer.wrap(plain).getInt(18));
            pulled.write(plain, 22, plain.length - 22);
        }
        assertArrayEquals(innerWire, pulled.toByteArray());
        } finally {
            tomcat.stop();
            tomcat.destroy();
        }
    }

    private static byte[] sendHeaderCarrierRequest(String baseURL, byte[] wire) throws Exception {
        HttpURLConnection connection = (HttpURLConnection) new URL(baseURL + "/").openConnection();
        connection.setConnectTimeout(3000);
        connection.setReadTimeout(5000);
        connection.setRequestMethod("POST");
        connection.setRequestProperty("X-Gate", "secret");
        connection.setRequestProperty("X-Payload",
                Base64.getUrlEncoder().withoutPadding().encodeToString(wire));
        int status = connection.getResponseCode();
        assertEquals(200, status);
        String encoded = connection.getHeaderField("X-Payload");
        Map<String, List<String>> responseHeaders = connection.getHeaderFields();
        connection.disconnect();
        assertNotNull(encoded, responseHeaders.toString());
        return Base64.getUrlDecoder().decode(encoded);
    }

    private static byte[] hexBytes(String value) {
        byte[] result = new byte[value.length() / 2];
        for (int index = 0; index < result.length; index++) {
            result[index] = (byte) Integer.parseInt(value.substring(index * 2, index * 2 + 2), 16);
        }
        return result;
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
            if (overrides.getRequestCarrierType() != null) {
                tool.setRequestCarrierType(overrides.getRequestCarrierType());
                tool.setRequestFieldName("X-Payload");
            }
            if (overrides.getRequestEncoding() != null) tool.setRequestEncoding(overrides.getRequestEncoding());
            if (overrides.getRespEncoding() != null) tool.setRespEncoding(overrides.getRespEncoding());
            if (overrides.getRespCarrierType() != null) tool.setRespCarrierType(overrides.getRespCarrierType());
            if (overrides.getRespCarrierField() != null) tool.setRespCarrierField(overrides.getRespCarrierField());
            tool.setSiteBaseIdHex(overrides.getSiteBaseIdHex());
        }
        return Main.generateConnector(config, injector, tool);
    }

    private static void assertDeclaredMethod(Class<?> type, String name) {
        assertTrue(Arrays.stream(type.getDeclaredMethods()).anyMatch(method -> method.getName().equals(name)),
                type.getName() + " should retain " + name);
    }

    private static byte[] readFixtureConnector() throws IOException {
        try (InputStream in = NoOneExtendedAdapterTest.class.getResourceAsStream(
                "/com/noone/javagen/adapter/AdapterTestConnector.class")) {
            assertNotNull(in);
            return in.readAllBytes();
        }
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
