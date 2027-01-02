package com.noone.javagen;

import com.google.gson.Gson;
import org.junit.jupiter.api.Test;

import java.io.InputStream;
import java.lang.reflect.Method;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.Paths;
import java.util.Base64;
import java.util.List;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

import static org.junit.jupiter.api.Assertions.*;

class CliGeneratorTest {

    private static final String TEST_PSK = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef";
    private static final String FIXTURE_PSK = "404142434445464748494a4b4c4d4e4f505152535455565758595a5b5c5d5e5f";
    private static final int FIXTURE_TIMESTAMP = 1796800000;
    private static final Pattern CONNECTOR_CLASS_LINE = Pattern.compile("(?m)^Connector Class: (\\S+)$");
    private static final Pattern INJECTOR_CLASS_LINE = Pattern.compile("(?m)^Injector Class: (\\S+)$");

    private static String extractGuideClass(String guide, Pattern pattern) {
        Matcher m = pattern.matcher(guide);
        assertTrue(m.find(), "missing expected class line in deployGuide:\n" + guide);
        return m.group(1);
    }

    private static CliRequest baseRequest(String container, String component, String packer) {
        CliRequest req = new CliRequest();
        req.schemaVersion = "noone.javagen.v1";
        req.container = container;
        req.component = component;
        req.targetJdk = isJakartaComponent(component) ? 17 : 8;
        req.packer = packer;
        req.urlPattern = "/*";
        req.pskHex = TEST_PSK;
        req.trafficMatch = new CliRequest.TrafficMatch();
        req.trafficMatch.mode = "header";
        req.trafficMatch.name = "X-NoOne-Gate";
        req.trafficMatch.value = "test-gate-token";
        return req;
    }

    private static byte[] decodeHex(String value) {
        byte[] bytes = new byte[value.length() / 2];
        for (int i = 0; i < bytes.length; i++) {
            bytes[i] = (byte) Integer.parseInt(value.substring(i * 2, i * 2 + 2), 16);
        }
        return bytes;
    }

    private static String hex(byte[] bytes) {
        StringBuilder out = new StringBuilder(bytes.length * 2);
        for (byte value : bytes) {
            out.append(Character.forDigit((value >>> 4) & 0xf, 16));
            out.append(Character.forDigit(value & 0xf, 16));
        }
        return out.toString();
    }

    private static Method findMethod(Class<?> type, String name) throws NoSuchMethodException {
        StringBuilder methods = new StringBuilder();
        for (Class<?> current = type; current != null; current = current.getSuperclass()) {
            for (Method method : current.getDeclaredMethods()) {
                if (name.equals(method.getName())) return method;
                methods.append(method.getName()).append(method.getReturnType()).append(';');
            }
        }
        throw new NoSuchMethodException(type.getName() + "." + name + "; methods=" + methods);
    }

    private static boolean isJakartaComponent(String component) {
        return component != null && component.toLowerCase().contains("jakarta");
    }

    @Test
    void tomcatFilterJspUsesUpstreamRandomClassNames() throws Exception {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        CliRequest req = baseRequest("tomcat", "filter", "jsp");
        CliResponse r1 = Main.generate(req);
        CliResponse r2 = Main.generate(req);

        assertEquals("noone.javagen.v1", r1.schemaVersion);
        assertEquals("noone-nnep-2", r1.protocol);
        assertNotNull(r1.connectorSha256);
        assertEquals(64, r1.connectorSha256.length());
        assertEquals(1, r1.artifacts.size());
        assertEquals("utf8", r1.artifacts.get(0).encoding);
        assertTrue(r1.artifacts.get(0).filename.endsWith(".jsp"));
        assertTrue(r1.artifacts.get(0).content.contains("<%"));

        String adapter1 = extractGuideClass(r1.deployGuide, CONNECTOR_CLASS_LINE);
        String adapter2 = extractGuideClass(r2.deployGuide, CONNECTOR_CLASS_LINE);
        String injector1 = extractGuideClass(r1.deployGuide, INJECTOR_CLASS_LINE);
        String injector2 = extractGuideClass(r2.deployGuide, INJECTOR_CLASS_LINE);

        assertFalse(adapter1.startsWith("com.noone.gen."), adapter1);
        assertFalse(adapter1.contains("NoOne"), adapter1);
        assertFalse(injector1.startsWith("com.noone.gen."), injector1);
        assertFalse(injector1.contains("NoOne"), injector1);
        assertTrue(adapter1.endsWith("Filter"), adapter1);
        assertTrue(injector1.endsWith("Utils"), injector1);
        assertNotEquals(adapter1, adapter2);
        assertNotEquals(injector1, injector2);
        assertNotEquals(r1.artifacts.get(0).sha256, r2.artifacts.get(0).sha256);
        assertFalse(r1.deployGuide.toLowerCase().contains("shell"));
        assertFalse(r1.rollbackGuide.toLowerCase().contains("shell"));
    }

    @Test
    void libertyRawWebSocketUsesLibertyChannelAndBufferInterfaces() throws Exception {
        CliRequest req = baseRequest("websphere", "raw_websocket", "jsp");
        req.urlPattern = "/ws";
        req.serverVersion = "Open Liberty";
        CliResponse response = Main.generate(req);
        assertEquals(1, response.artifacts.size());
        Matcher payload = Pattern.compile("(?s)String base64Str = (.*?);\\s*byte\\[\\] bytecode")
                .matcher(response.artifacts.get(0).content);
        assertTrue(payload.find(), "JSP must embed its injector class bytes");
        Matcher literal = Pattern.compile("\"([A-Za-z0-9+/=]*)\"")
                .matcher(payload.group(1));
        StringBuilder encoded = new StringBuilder();
        while (literal.find()) encoded.append(literal.group(1));
        assertTrue(encoded.length() > 0, "JSP injector Base64 literal missing");
        byte[] injector = Base64.getDecoder().decode(encoded.toString());
        byte[] helper = extractEmbeddedHelper(injector);
        assertNotNull(helper, "JSP injector must embed its Raw WebSocket helper");

        String adapter = extractGuideClass(response.deployGuide, CONNECTOR_CLASS_LINE);
        assertEquals(adapter + "$RawWsHelper",
                new org.objectweb.asm.ClassReader(helper).getClassName().replace('/', '.'));
        java.util.Set<String> strings = classStringConstants(helper);
        assertTrue(strings.contains("getHttpInboundConnection"));
        assertTrue(strings.contains("com.ibm.ws.bytebuffer.internal.WsByteBufferPoolManagerImpl"));
        assertTrue(strings.contains("com.ibm.wsspi.bytebuffer.WsByteBuffer"));
        assertFalse(strings.contains("com.ibm.wsspi.buffermgmt.WsByteBuffer"));
        assertEquals(52, (helper[6] & 0xff) << 8 | helper[7] & 0xff);
    }

    @Test
    void probeModeDefaultsOffAndWrapsInjectorForResponseBody() throws Exception {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        CliRequest disabled = baseRequest("tomcat", "filter", "class");
        CliResponse disabledResp = Main.generate(disabled);
        assertNull(disabledResp.probe);
        assertFalse(disabledResp.deployGuide.contains("Probe Mode"));
        String plainInjectorName = extractGuideClass(disabledResp.deployGuide, INJECTOR_CLASS_LINE);
        assertFalse(plainInjectorName.endsWith("Wrapper"), plainInjectorName);
        byte[] plainInjector = Base64.getDecoder().decode(disabledResp.artifacts.get(0).content);
        assertEquals(plainInjectorName, className(plainInjector));

        CliRequest bodyReq = baseRequest("tomcat", "filter", "class");
        bodyReq.probe = probeOptions(true, "  ", "X-Ignored");
        CliResponse bodyResp = Main.generate(bodyReq);
        assertNotNull(bodyResp.probe);
        assertTrue(bodyResp.probe.enabled);
        assertEquals("ResponseBody", bodyResp.probe.method);
        assertNull(bodyResp.probe.respHeaderName);
        assertTrue(bodyResp.deployGuide.contains("Probe Mode: ResponseBody\n"), bodyResp.deployGuide);
        assertFalse(bodyResp.deployGuide.toLowerCase(java.util.Locale.ROOT).contains("shell"));
        String wrapperName = extractGuideClass(bodyResp.deployGuide, INJECTOR_CLASS_LINE);
        String embeddedName = originalInjectorName(wrapperName);
        byte[] wrapper = Base64.getDecoder().decode(bodyResp.artifacts.get(0).content);
        assertEquals(wrapperName, className(wrapper));
        assertEquals(wrapperName.substring(wrapperName.lastIndexOf('.') + 1) + ".class",
                bodyResp.artifacts.get(0).filename);
        assertEquals(52, ((wrapper[6] & 0xff) << 8) | (wrapper[7] & 0xff));
        assertNotNull(findEmbeddedClass(wrapper, name -> name.equals(embeddedName)),
                "probe wrapper must embed the original injector");
        assertFalse(classContainsAscii(wrapper, "X-Ignored"),
                "ResponseBody probe must not carry a response header name");

        CliRequest nullMethodReq = baseRequest("tomcat", "filter", "class");
        nullMethodReq.probe = probeOptions(true, null, null);
        CliResponse nullMethodResp = Main.generate(nullMethodReq);
        assertEquals("ResponseBody", nullMethodResp.probe.method);
        assertNull(nullMethodResp.probe.respHeaderName);

        CliRequest jspReq = baseRequest("tomcat", "filter", "jsp");
        jspReq.probe = probeOptions(true, "ResponseBody", "");
        CliResponse jspResp = Main.generate(jspReq);
        String jspWrapperName = extractGuideClass(jspResp.deployGuide, INJECTOR_CLASS_LINE);
        byte[] jspInjector = extractJspInjector(jspResp.artifacts.get(0).content);
        assertEquals(jspWrapperName, className(jspInjector));
        assertNotNull(findEmbeddedClass(jspInjector, name -> name.equals(originalInjectorName(jspWrapperName))),
                "JSP probe artifact must embed the wrapped injector");
    }

    @Test
    void probeResponseHeaderUsesExplicitAndRandomHeaderNames() throws Exception {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        CliRequest explicitReq = baseRequest("tomcat", "filter", "class");
        explicitReq.probe = probeOptions(true, "ResponseHeader", "  X-Probe-Result  ");
        CliResponse explicitResp = Main.generate(explicitReq);
        assertNotNull(explicitResp.probe);
        assertTrue(explicitResp.probe.enabled);
        assertEquals("ResponseHeader", explicitResp.probe.method);
        assertEquals("X-Probe-Result", explicitResp.probe.respHeaderName);
        assertTrue(explicitResp.deployGuide.contains(
                "Probe Mode: ResponseHeader (Header: X-Probe-Result)\n"), explicitResp.deployGuide);
        String explicitWrapperName = extractGuideClass(explicitResp.deployGuide, INJECTOR_CLASS_LINE);
        assertTrue(explicitWrapperName.endsWith("Wrapper"), explicitWrapperName);
        byte[] explicitWrapper = Base64.getDecoder().decode(explicitResp.artifacts.get(0).content);
        assertEquals(explicitWrapperName, className(explicitWrapper));
        assertTrue(classContainsAscii(explicitWrapper, "X-Probe-Result"),
                "ResponseHeader wrapper must embed the configured header name");
        assertNotNull(findEmbeddedClass(explicitWrapper,
                name -> name.equals(originalInjectorName(explicitWrapperName))));

        CliRequest randomReq = baseRequest("jetty", "filter", "class");
        randomReq.probe = probeOptions(true, "ResponseHeader", "   ");
        CliResponse randomResp = Main.generate(randomReq);
        assertNotNull(randomResp.probe);
        assertEquals("ResponseHeader", randomResp.probe.method);
        String randomHeader = randomResp.probe.respHeaderName;
        assertNotNull(randomHeader);
        assertTrue(randomHeader.startsWith("X-"), randomHeader);
        assertTrue(randomHeader.matches("[!#$%&'*+.^_`|~0-9A-Za-z-]+"), randomHeader);
        assertTrue(randomResp.deployGuide.contains(
                "Probe Mode: ResponseHeader (Header: " + randomHeader + ")\n"), randomResp.deployGuide);
        String randomWrapperName = extractGuideClass(randomResp.deployGuide, INJECTOR_CLASS_LINE);
        byte[] randomWrapper = Base64.getDecoder().decode(randomResp.artifacts.get(0).content);
        assertEquals(randomWrapperName, className(randomWrapper));
        assertTrue(classContainsAscii(randomWrapper, randomHeader),
                "random ResponseHeader wrapper must embed the resolved header name");
        assertNotNull(findEmbeddedClass(randomWrapper,
                name -> name.equals(originalInjectorName(randomWrapperName))));
    }

    @Test
    void probeModeRejectsInvalidOptionsAndUnsupportedCombinations() {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        for (String badMethod : new String[]{"Sleep", "DNSLog", "responsebody", "ResponseHeaderBody"}) {
            CliRequest req = baseRequest("tomcat", "filter", "class");
            req.probe = probeOptions(true, badMethod, "X-Result");
            IllegalArgumentException ex = assertThrows(IllegalArgumentException.class, () -> Main.generate(req));
            assertTrue(ex.getMessage().contains("probe.method"), ex.getMessage());
        }
        for (String badHeader : new String[]{"Bad Header", "X:Result", "X-\r\nInjected", "X-结果", "X\tResult"}) {
            CliRequest req = baseRequest("tomcat", "filter", "class");
            req.probe = probeOptions(true, "ResponseHeader", badHeader);
            IllegalArgumentException ex = assertThrows(IllegalArgumentException.class, () -> Main.generate(req));
            assertTrue(ex.getMessage().contains("probe.resp_header_name"), ex.getMessage());
        }

        CliRequest bodyWithBadHeader = baseRequest("tomcat", "filter", "class");
        bodyWithBadHeader.probe = probeOptions(true, "ResponseBody", "Bad Header");
        CliResponse bodyResp = assertDoesNotThrow(() -> Main.generate(bodyWithBadHeader));
        assertEquals("ResponseBody", bodyResp.probe.method);
        assertNull(bodyResp.probe.respHeaderName);

        CliRequest disabledInvalid = baseRequest("tomcat", "filter", "class");
        disabledInvalid.probe = probeOptions(false, "Sleep", "Bad Header");
        CliResponse disabledResp = assertDoesNotThrow(() -> Main.generate(disabledInvalid));
        assertNull(disabledResp.probe);
        assertFalse(disabledResp.deployGuide.contains("Probe Mode"));

        for (String[] spec : new String[][]{
                {"spring_webflux", "spring_webflux_filter"},
                {"xxljob", "xxljob_netty_handler"},
                {"tomcat", "agent_filter_chain"},
                {"tomcat", "catalina_agent_context_valve"},
                {"spring_mvc", "spring_agent_framework_servlet"},
        }) {
            CliRequest req = baseRequest(spec[0], spec[1], "class");
            req.probe = probeOptions(true, "ResponseBody", "");
            IllegalArgumentException ex = assertThrows(IllegalArgumentException.class, () -> Main.generate(req));
            assertTrue(ex.getMessage().contains("probe unsupported"), spec[0] + "/" + spec[1] + ": " + ex.getMessage());
        }
    }

    @Test
    void suo5ProbeModeReportsResolvedHeaderAndWrapsInjector() throws Exception {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        CliRequest req = baseRequest("tomcat", "filter", "class");
        req.shellTool = "suo5";
        req.trafficMatch = null;
        req.trafficProfile = null;
        req.suo5HeaderName = "X-Suo5-Gate";
        req.suo5HeaderValue = "suo5-gate-token";
        req.probe = probeOptions(true, "ResponseHeader", "X-Suo5-Probe");
        CliResponse response = Main.generate(req);
        assertNotNull(response.probe);
        assertTrue(response.probe.enabled);
        assertEquals("ResponseHeader", response.probe.method);
        assertEquals("X-Suo5-Probe", response.probe.respHeaderName);
        assertTrue(response.deployGuide.contains("Shell Tool: Suo5"), response.deployGuide);
        assertTrue(response.deployGuide.contains("Traffic Gate: HTTP Header X-Suo5-Gate: suo5-gate-token"),
                response.deployGuide);
        assertTrue(response.deployGuide.contains(
                "Probe Mode: ResponseHeader (Header: X-Suo5-Probe)\n"), response.deployGuide);
        String wrapperName = extractGuideClass(response.deployGuide, INJECTOR_CLASS_LINE);
        byte[] wrapper = Base64.getDecoder().decode(response.artifacts.get(0).content);
        assertEquals(wrapperName, className(wrapper));
        assertTrue(wrapperName.endsWith("Wrapper"), wrapperName);
        assertNotNull(findEmbeddedClass(wrapper, name -> name.equals(originalInjectorName(wrapperName))));
        assertTrue(classContainsAscii(wrapper, "X-Suo5-Probe"));

        CliRequest bad = baseRequest("tomcat", "filter", "class");
        bad.shellTool = "suo5";
        bad.trafficMatch = null;
        bad.trafficProfile = null;
        bad.probe = probeOptions(true, "Sleep", null);
        assertThrows(IllegalArgumentException.class, () -> Main.generate(bad));

        CliRequest webflux = baseRequest("spring_webflux", "spring_webflux_filter", "class");
        webflux.shellTool = "suo5";
        webflux.trafficMatch = null;
        webflux.trafficProfile = null;
        webflux.probe = probeOptions(true, "ResponseBody", "");
        IllegalArgumentException ex = assertThrows(IllegalArgumentException.class, () -> Main.generate(webflux));
        assertTrue(ex.getMessage().contains("probe unsupported"), ex.getMessage());
    }

    @Test
    void libertyRawWebSocketProbeKeepsWrapperAndLibertyHelper() throws Exception {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        CliRequest req = baseRequest("websphere", "raw_websocket", "class");
        req.urlPattern = "/ws";
        req.serverVersion = "Open Liberty";
        req.probe = probeOptions(true, "ResponseHeader", "X-Liberty-Probe");
        CliResponse response = Main.generate(req);
        assertNotNull(response.probe);
        assertTrue(response.probe.enabled);
        assertEquals("ResponseHeader", response.probe.method);
        assertEquals("X-Liberty-Probe", response.probe.respHeaderName);
        assertTrue(response.deployGuide.contains(
                "Probe Mode: ResponseHeader (Header: X-Liberty-Probe)\n"), response.deployGuide);
        assertFalse(response.deployGuide.toLowerCase(java.util.Locale.ROOT).contains("shell"));

        String adapter = extractGuideClass(response.deployGuide, CONNECTOR_CLASS_LINE);
        String wrapperName = extractGuideClass(response.deployGuide, INJECTOR_CLASS_LINE);
        assertTrue(wrapperName.endsWith("Wrapper"), wrapperName);
        byte[] wrapper = Base64.getDecoder().decode(response.artifacts.get(0).content);
        assertEquals(wrapperName, className(wrapper));
        assertTrue(classContainsAscii(wrapper, "X-Liberty-Probe"));
        String originalName = originalInjectorName(wrapperName);
        byte[] injector = findEmbeddedClass(wrapper, name -> name.equals(originalName));
        assertNotNull(injector, "probe wrapper must embed the regenerated Liberty injector");
        byte[] helper = extractEmbeddedHelper(injector);
        assertNotNull(helper, "regenerated Liberty injector must embed its RawWsHelper");
        assertEquals(adapter + "$RawWsHelper", className(helper));
        java.util.Set<String> strings = classStringConstants(helper);
        assertTrue(strings.contains("getHttpInboundConnection"));
        assertTrue(strings.contains("com.ibm.ws.bytebuffer.internal.WsByteBufferPoolManagerImpl"));
        assertTrue(strings.contains("com.ibm.wsspi.bytebuffer.WsByteBuffer"));
        assertFalse(strings.contains("com.ibm.wsspi.buffermgmt.WsByteBuffer"));
        assertEquals(52, ((helper[6] & 0xff) << 8) | (helper[7] & 0xff));
    }

    @Test
    void libertyRawWebSocketObfuscatedShellWithProbeKeepsWrapperAndLibertyHelper() throws Exception {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        CliRequest req = baseRequest("websphere", "raw_websocket", "class");
        req.urlPattern = "/ws";
        req.serverVersion = "Open Liberty";
        req.obfuscation = new CliRequest.ObfuscationOptions();
        req.obfuscation.enabled = true;
        req.obfuscationScope = "MEMSHELL";
        req.probe = probeOptions(true, "ResponseBody", "");
        CliResponse response = Main.generate(req);
        assertNotNull(response.probe);
        assertEquals("ResponseBody", response.probe.method);
        assertNull(response.probe.respHeaderName);
        assertTrue(response.deployGuide.contains("Probe Mode: ResponseBody\n"), response.deployGuide);
        String adapter = extractGuideClass(response.deployGuide, CONNECTOR_CLASS_LINE);
        String wrapperName = extractGuideClass(response.deployGuide, INJECTOR_CLASS_LINE);
        assertTrue(wrapperName.endsWith("Wrapper"), wrapperName);
        byte[] wrapper = Base64.getDecoder().decode(response.artifacts.get(0).content);
        assertEquals(wrapperName, className(wrapper));
        byte[] injector = findEmbeddedClass(wrapper,
                name -> name.equals(originalInjectorName(wrapperName)));
        assertNotNull(injector, "obfuscated probe wrapper must embed the regenerated Liberty injector");
        byte[] helper = extractEmbeddedHelper(injector);
        assertNotNull(helper, "obfuscated Liberty injector must embed its RawWsHelper");
        assertEquals(adapter + "$RawWsHelper", className(helper));
        java.util.Set<String> strings = classStringConstants(helper);
        assertTrue(strings.contains("getHttpInboundConnection"));
        assertTrue(strings.contains("com.ibm.ws.bytebuffer.internal.WsByteBufferPoolManagerImpl"));
        assertTrue(strings.contains("com.ibm.wsspi.bytebuffer.WsByteBuffer"));
        assertEquals(52, ((helper[6] & 0xff) << 8) | (helper[7] & 0xff));
    }

    @Test
    void jettyRawWebSocketEmbedsDualBufferHelperAcrossTargetJdksAndModes() throws Exception {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");

        CliRequest jdk6Req = baseRequest("jetty", "raw_websocket", "class");
        jdk6Req.urlPattern = "/ws";
        jdk6Req.targetJdk = 6;
        CliResponse jdk6Resp = Main.generate(jdk6Req);
        String jdk6Adapter = extractGuideClass(jdk6Resp.deployGuide, CONNECTOR_CLASS_LINE);
        byte[] jdk6Injector = Base64.getDecoder().decode(jdk6Resp.artifacts.get(0).content);
        byte[] jdk6Helper = extractEmbeddedHelper(jdk6Injector);
        assertNotNull(jdk6Helper, "Jetty raw_websocket injector must embed its RawWsHelper");
        assertEquals(jdk6Adapter + "$RawWsHelper", className(jdk6Helper));
        assertTrue((((jdk6Helper[6] & 0xff) << 8) | (jdk6Helper[7] & 0xff)) <= 50,
                "Jetty JDK 6 RawWsHelper bytecode major must be <= 50");
        java.util.Set<String> jdk6Fields = classFieldNames(jdk6Helper);
        assertTrue(jdk6Fields.contains("nativeReadBuffer"), "missing nativeReadBuffer: " + jdk6Fields);
        assertTrue(jdk6Fields.contains("nativeWriteBuffer"), "missing nativeWriteBuffer: " + jdk6Fields);
        assertFalse(jdk6Fields.contains("nativeBuffer"), "shared nativeBuffer must not remain: " + jdk6Fields);

        CliRequest probeObfReq = baseRequest("jetty", "jakarta_raw_websocket", "class");
        probeObfReq.urlPattern = "/ws";
        probeObfReq.targetJdk = 17;
        probeObfReq.obfuscation = new CliRequest.ObfuscationOptions();
        probeObfReq.obfuscation.enabled = true;
        probeObfReq.obfuscationScope = "MEMSHELL";
        probeObfReq.probe = probeOptions(true, "ResponseHeader", "X-Jetty-Probe");
        CliResponse probeObfResp = Main.generate(probeObfReq);
        String probeAdapter = extractGuideClass(probeObfResp.deployGuide, CONNECTOR_CLASS_LINE);
        String wrapperName = extractGuideClass(probeObfResp.deployGuide, INJECTOR_CLASS_LINE);
        byte[] wrapper = Base64.getDecoder().decode(probeObfResp.artifacts.get(0).content);
        byte[] innerInjector = findEmbeddedClass(wrapper, name -> name.equals(originalInjectorName(wrapperName)));
        assertNotNull(innerInjector, "probe wrapper must embed regenerated Jetty injector");
        byte[] helper = extractEmbeddedHelper(innerInjector);
        assertNotNull(helper, "obfuscated Jetty injector must embed RawWsHelper");
        assertEquals(probeAdapter + "$RawWsHelper", className(helper));
        assertEquals(61, ((helper[6] & 0xff) << 8) | (helper[7] & 0xff));
        java.util.Set<String> probeFields = classFieldNames(helper);
        assertTrue(probeFields.contains("nativeReadBuffer"), "missing nativeReadBuffer: " + probeFields);
        assertTrue(probeFields.contains("nativeWriteBuffer"), "missing nativeWriteBuffer: " + probeFields);
    }

    private static java.util.Set<String> classFieldNames(byte[] classBytes) {
        java.util.Set<String> fields = new java.util.LinkedHashSet<>();
        new org.objectweb.asm.ClassReader(classBytes).accept(
                new org.objectweb.asm.ClassVisitor(org.objectweb.asm.Opcodes.ASM9) {
                    @Override
                    public org.objectweb.asm.FieldVisitor visitField(int access, String name, String descriptor,
                                                                     String signature, Object value) {
                        fields.add(name);
                        return null;
                    }
                },
                org.objectweb.asm.ClassReader.SKIP_CODE | org.objectweb.asm.ClassReader.SKIP_DEBUG);
        return fields;
    }

    private static byte[] extractEmbeddedHelper(byte[] injector) {
        return findEmbeddedClass(injector, name -> name.endsWith("$RawWsHelper"));
    }

    private static String className(byte[] classBytes) {
        return new org.objectweb.asm.ClassReader(classBytes).getClassName().replace('/', '.');
    }

    private static byte[] findEmbeddedClass(byte[] containerClass, java.util.function.Predicate<String> matcher) {
        byte[][] found = new byte[1][];
        new org.objectweb.asm.ClassReader(containerClass).accept(
                new org.objectweb.asm.ClassVisitor(org.objectweb.asm.Opcodes.ASM9) {
                    @Override
                    public org.objectweb.asm.MethodVisitor visitMethod(int access, String name, String descriptor,
                                                                       String signature, String[] exceptions) {
                        return new org.objectweb.asm.MethodVisitor(org.objectweb.asm.Opcodes.ASM9) {
                            @Override
                            public void visitLdcInsn(Object value) {
                                if (!(value instanceof String) || found[0] != null) return;
                                try {
                                    byte[] decoded = Base64.getDecoder().decode((String) value);
                                    java.util.zip.GZIPInputStream input = new java.util.zip.GZIPInputStream(
                                            new java.io.ByteArrayInputStream(decoded));
                                    java.io.ByteArrayOutputStream output = new java.io.ByteArrayOutputStream();
                                    byte[] buffer = new byte[4096];
                                    for (int count; (count = input.read(buffer)) >= 0; ) {
                                        output.write(buffer, 0, count);
                                    }
                                    input.close();
                                    byte[] candidate = output.toByteArray();
                                    if (matcher.test(className(candidate))) {
                                        found[0] = candidate;
                                    }
                                } catch (Throwable ignored) {
                                }
                            }
                        };
                    }
                }, 0);
        return found[0];
    }

    private static byte[] extractJspInjector(String jspContent) {
        Matcher payload = Pattern.compile("(?s)String base64Str = (.*?);\\s*byte\\[\\] bytecode")
                .matcher(jspContent);
        assertTrue(payload.find(), "JSP must embed its injector class bytes");
        Matcher literal = Pattern.compile("\"([A-Za-z0-9+/=]*)\"")
                .matcher(payload.group(1));
        StringBuilder encoded = new StringBuilder();
        while (literal.find()) encoded.append(literal.group(1));
        assertTrue(encoded.length() > 0, "JSP injector Base64 literal missing");
        return Base64.getDecoder().decode(encoded.toString());
    }

    private static boolean classContainsAscii(byte[] classBytes, String value) {
        return new String(classBytes, StandardCharsets.ISO_8859_1).contains(value);
    }

    private static String originalInjectorName(String wrapperName) {
        assertTrue(wrapperName.endsWith("Wrapper"), wrapperName);
        return wrapperName.substring(0, wrapperName.length() - "Wrapper".length());
    }

    private static CliRequest.ProbeOptions probeOptions(boolean enabled, String method, String headerName) {
        CliRequest.ProbeOptions options = new CliRequest.ProbeOptions();
        options.enabled = enabled;
        options.method = method;
        options.respHeaderName = headerName;
        return options;
    }

    private static java.util.Set<String> classStringConstants(byte[] classBytes) {
        java.util.Set<String> strings = new java.util.HashSet<>();
        new org.objectweb.asm.ClassReader(classBytes).accept(
                new org.objectweb.asm.ClassVisitor(org.objectweb.asm.Opcodes.ASM9) {
                    @Override
                    public org.objectweb.asm.MethodVisitor visitMethod(int access, String name, String descriptor,
                                                                       String signature, String[] exceptions) {
                        return new org.objectweb.asm.MethodVisitor(org.objectweb.asm.Opcodes.ASM9) {
                            @Override
                            public void visitLdcInsn(Object value) {
                                if (value instanceof String) strings.add((String) value);
                            }
                        };
                    }
                }, 0);
        return strings;
    }

    @Test
    void explicitClassNameOverridesAdapterWithoutAppendingSuffix() throws Exception {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        CliRequest req = baseRequest("tomcat", "filter", "jsp");
        req.className = "com.example.custom.AuditGateFilter";
        CliResponse resp = Main.generate(req);

        String adapter = extractGuideClass(resp.deployGuide, CONNECTOR_CLASS_LINE);
        String injector = extractGuideClass(resp.deployGuide, INJECTOR_CLASS_LINE);
        assertEquals("com.example.custom.AuditGateFilter", adapter);
        assertEquals("AuditGateFilter.jsp", resp.artifacts.get(0).filename);
        assertFalse(injector.startsWith("com.example.custom."), injector);
        assertFalse(injector.contains("NoOne"), injector);
    }

    @Test
    void stagedCoreConnectorUsesRandomNameSamplerClassName() throws Exception {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        com.reajason.javaweb.memshell.config.ShellConfig shellConfig = com.reajason.javaweb.memshell.config.ShellConfig.builder()
                .server("Tomcat")
                .shellTool("NoOne")
                .shellType("Filter")
                .targetJreVersion(52)
                .build();
        com.reajason.javaweb.memshell.config.InjectorConfig injectorConfig = com.reajason.javaweb.memshell.config.InjectorConfig.builder()
                .urlPattern("/*")
                .build();
        NoOneConnectorToolConfig toolConfig = new NoOneConnectorToolConfig();
        toolConfig.setPskHex(FIXTURE_PSK);
        toolConfig.setTrafficMode("header");
        toolConfig.setTrafficName("X-NoOne-Gate");
        toolConfig.setTrafficValue("test-gate-token");
        String sampled1 = ClassNameRandomizer.sampleConnectorClassName();
        String sampled2 = ClassNameRandomizer.sampleConnectorClassName();
        assertTrue(sampled1.endsWith("Connector"), sampled1);
        assertFalse(sampled1.contains("NoOne"), sampled1);
        assertTrue(sampled1.contains("."), sampled1);
        assertNotEquals(sampled1, sampled2);

        byte[] rawConnector = com.noone.javagen.adapter.NoOneConnectorSourceFixture.compileCurrentConnector();
        toolConfig.setSiteBaseIdHex(hex(Nnep2TestVectors.defaultSiteBaseId(decodeHex(FIXTURE_PSK))));

        com.reajason.javaweb.memshell.MemShellResult result = Main.generateConnector(shellConfig, injectorConfig, toolConfig);
        assertFalse(result.getShellClassName().contains("NoOne"), result.getShellClassName());
        assertFalse(result.getInjectorClassName().contains("NoOne"), result.getInjectorClassName());

        ClassLoader loader = new ClassLoader(CliGeneratorTest.class.getClassLoader()) {
            Class<?> define(byte[] b) {
                return defineClass(null, b, 0, b.length);
            }
        };
        Method define = loader.getClass().getDeclaredMethod("define", byte[].class);
        define.setAccessible(true);
        Class<?> adapterCls = (Class<?>) define.invoke(loader, (Object) result.getShellBytes());
        Object adapter = adapterCls.getConstructor().newInstance();

        Object connector = com.noone.javagen.adapter.NoOneBootstrapFixture.stage(adapter, decodeHex(FIXTURE_PSK),
                Nnep2TestVectors.defaultSiteBaseId(decodeHex(FIXTURE_PSK)), rawConnector, sampled1);
        assertEquals(49, ((rawConnector[6] & 0xFF) << 8) | (rawConnector[7] & 0xFF));

        byte[] pingWire = Nnep2TestVectors.pingRequest(decodeHex(FIXTURE_PSK),
                Nnep2TestVectors.defaultSiteBaseId(decodeHex(FIXTURE_PSK)), FIXTURE_TIMESTAMP);
        byte[][] outHolder = new byte[1][];
        assertTrue(connector.equals(new Object[]{"frame", pingWire, outHolder, Integer.valueOf(FIXTURE_TIMESTAMP)}),
                "connector class=" + connector.getClass().getName() + ", requestLength=" + pingWire.length);
        assertNotNull(outHolder[0]);
        assertEquals("1", String.valueOf(Nnep2TestVectors.unpackResponse(outHolder[0], decodeHex(FIXTURE_PSK),
                Nnep2TestVectors.defaultSiteBaseId(decodeHex(FIXTURE_PSK))).get("pong")));
    }

    @Test
    void obfuscatedAdapterLoadsRenamedCoreConnector() throws Exception {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        java.util.Map<String, Object> obfuscationOptions = new java.util.LinkedHashMap<>();
        obfuscationOptions.put("methodBlackList", java.util.Arrays.asList(
                "getConnector", "handleBootstrapFrame", "defineBootstrapClass",
                "cfgPskHex", "cfgSiteBaseIdHex", "cfgRuntimeFlags"));
        com.reajason.javaweb.memshell.config.ShellConfig shellConfig = com.reajason.javaweb.memshell.config.ShellConfig.builder()
                .server("Tomcat")
                .shellTool("NoOne")
                .shellType("Filter")
                .targetJreVersion(52)
                .obfuscation(com.reajason.javaweb.memshell.config.ObfuscationConfig.enabled(obfuscationOptions))
                .obfuscationScope(com.reajason.javaweb.memshell.config.ObfuscationScope.ALL)
                .build();
        com.reajason.javaweb.memshell.config.InjectorConfig injectorConfig = com.reajason.javaweb.memshell.config.InjectorConfig.builder()
                .urlPattern("/*")
                .build();
        NoOneConnectorToolConfig toolConfig = new NoOneConnectorToolConfig();
        toolConfig.setPskHex(FIXTURE_PSK);
        toolConfig.setTrafficMode("header");
        toolConfig.setTrafficName("X-NoOne-Gate");
        toolConfig.setTrafficValue("test-gate-token");
        String sampled = ClassNameRandomizer.sampleConnectorClassName();
        byte[] rawConnector = com.noone.javagen.adapter.NoOneConnectorSourceFixture.compileCurrentConnector();
        toolConfig.setSiteBaseIdHex(hex(Nnep2TestVectors.defaultSiteBaseId(decodeHex(FIXTURE_PSK))));

        com.reajason.javaweb.memshell.MemShellResult result = Main.generateConnector(shellConfig, injectorConfig, toolConfig);
        assertTrue(result.getShellBytes().length > 0);

        ClassLoader loader = new ClassLoader(CliGeneratorTest.class.getClassLoader()) {
            Class<?> define(byte[] b) {
                return defineClass(null, b, 0, b.length);
            }
        };
        Method define = loader.getClass().getDeclaredMethod("define", byte[].class);
        define.setAccessible(true);
        Class<?> adapterCls = (Class<?>) define.invoke(loader, (Object) result.getShellBytes());
        Object adapter = adapterCls.getConstructor().newInstance();

        Method getConnector = findMethod(adapterCls, "getConnector");
        getConnector.setAccessible(true);
        Object loadedConnector = com.noone.javagen.adapter.NoOneBootstrapFixture.stage(adapter,
                decodeHex(FIXTURE_PSK), Nnep2TestVectors.defaultSiteBaseId(decodeHex(FIXTURE_PSK)),
                rawConnector, sampled);
        assertNotNull(loadedConnector);
        assertEquals(sampled, loadedConnector.getClass().getName());
        byte[] pingWire = Nnep2TestVectors.pingRequest(decodeHex(FIXTURE_PSK),
                Nnep2TestVectors.defaultSiteBaseId(decodeHex(FIXTURE_PSK)), FIXTURE_TIMESTAMP);
        byte[][] outHolder = new byte[1][];
        assertTrue(loadedConnector.equals(new Object[]{"frame", pingWire, outHolder, Integer.valueOf(FIXTURE_TIMESTAMP)}));
        assertNotNull(outHolder[0]);
        assertEquals("1", String.valueOf(Nnep2TestVectors.unpackResponse(outHolder[0], decodeHex(FIXTURE_PSK),
                Nnep2TestVectors.defaultSiteBaseId(decodeHex(FIXTURE_PSK))).get("pong")));

        byte[] httpPingWire = Nnep2TestVectors.pingRequest(decodeHex(FIXTURE_PSK),
                Nnep2TestVectors.defaultSiteBaseId(decodeHex(FIXTURE_PSK)),
                (int) (System.currentTimeMillis() / 1000L));
        javax.servlet.http.HttpServletRequest req = (javax.servlet.http.HttpServletRequest) java.lang.reflect.Proxy.newProxyInstance(
                CliGeneratorTest.class.getClassLoader(),
                new Class<?>[]{javax.servlet.http.HttpServletRequest.class},
                (proxy, method, args) -> {
                    switch (method.getName()) {
                        case "getMethod": return "POST";
                        case "getContentLength": return httpPingWire.length;
                        case "getContentLengthLong": return (long) httpPingWire.length;
                        case "getHeader": return "X-NoOne-Gate".equalsIgnoreCase(String.valueOf(args[0])) ? "test-gate-token" : null;
                        case "getHeaders":
                            return "X-NoOne-Gate".equalsIgnoreCase(String.valueOf(args[0]))
                                    ? java.util.Collections.enumeration(java.util.Collections.singletonList("test-gate-token"))
                                    : java.util.Collections.emptyEnumeration();
                        case "getInputStream":
                            java.io.ByteArrayInputStream bis = new java.io.ByteArrayInputStream(httpPingWire);
                            return new javax.servlet.ServletInputStream() {
                                @Override public boolean isFinished() { return bis.available() == 0; }
                                @Override public boolean isReady() { return true; }
                                @Override public void setReadListener(javax.servlet.ReadListener l) {}
                                @Override public int read() { return bis.read(); }
                            };
                        default:
                            Class<?> rt = method.getReturnType();
                            if (rt == boolean.class) return false;
                            if (rt == int.class) return 0;
                            if (rt == long.class) return 0L;
                            return null;
                    }
                }
        );
        java.io.ByteArrayOutputStream responseBody = new java.io.ByteArrayOutputStream();
        java.util.List<String> status = new java.util.ArrayList<>();
        javax.servlet.http.HttpServletResponse resp = (javax.servlet.http.HttpServletResponse) java.lang.reflect.Proxy.newProxyInstance(
                CliGeneratorTest.class.getClassLoader(),
                new Class<?>[]{javax.servlet.http.HttpServletResponse.class},
                (proxy, method, args) -> {
                    if ("setStatus".equals(method.getName())) status.add(String.valueOf(args[0]));
                    if ("getOutputStream".equals(method.getName())) {
                        return new javax.servlet.ServletOutputStream() {
                            @Override public boolean isReady() { return true; }
                            @Override public void setWriteListener(javax.servlet.WriteListener l) {}
                            @Override public void write(int b) { responseBody.write(b); }
                        };
                    }
                    Class<?> rt = method.getReturnType();
                    if (rt == boolean.class) return false;
                    if (rt == int.class) return 0;
                    if (rt == long.class) return 0L;
                    return null;
                }
        );
        ((javax.servlet.Filter) adapter).doFilter(req, resp, (r, s) -> {});
        assertEquals(java.util.Collections.singletonList("200"), status);

        String pluginName = ClassNameRandomizer.samplePluginClassName();
        assertTrue(pluginName.endsWith("Plugin"), pluginName);
        assertTrue(pluginName.contains("."), pluginName);
    }

    @Test
    void tomcatJakartaFilterRecognizedByUpstream() throws Exception {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        CliRequest snakeReq = baseRequest("tomcat", "jakarta_filter", "jsp");
        CliRequest upstreamReq = baseRequest("tomcat", "JakartaFilter", "jsp");
        CliResponse r1 = Main.generate(snakeReq);
        CliResponse r2 = Main.generate(upstreamReq);

        assertTrue(r1.deployGuide.contains("Target: tomcat / JakartaFilter (JDK 17)"));
        assertTrue(r2.deployGuide.contains("Target: tomcat / JakartaFilter (JDK 17)"));
        String adapter1 = extractGuideClass(r1.deployGuide, CONNECTOR_CLASS_LINE);
        String adapter2 = extractGuideClass(r2.deployGuide, CONNECTOR_CLASS_LINE);
        assertTrue(adapter1.endsWith("Filter"), adapter1);
        assertTrue(adapter2.endsWith("Filter"), adapter2);
        assertFalse(adapter1.contains("NoOne"), adapter1);
        assertFalse(adapter2.contains("NoOne"), adapter2);
    }

    @Test
    void tomcatJakartaValveClassPacker() throws Exception {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        CliRequest req = baseRequest("tomcat", "jakarta_valve", "class");
        CliResponse resp = Main.generate(req);

        assertEquals(1, resp.artifacts.size());
        CliResponse.Artifact art = resp.artifacts.get(0);
        assertEquals("base64", art.encoding);
        assertTrue(art.filename.endsWith(".class"));
        byte[] decoded = Base64.getDecoder().decode(art.content);
        assertTrue(decoded.length > 100);
        // CAFEBABE magic
        assertEquals((byte) 0xCA, decoded[0]);
        assertEquals((byte) 0xFE, decoded[1]);
        assertEquals((byte) 0xBA, decoded[2]);
        assertEquals((byte) 0xBE, decoded[3]);
    }

    @Test
    void springMvcInterceptorAndControllerJakartaAndJavax() throws Exception {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        CliResponse r1 = Main.generate(baseRequest("spring_mvc", "spring_jakarta_interceptor", "base64"));
        assertEquals("utf8", r1.artifacts.get(0).encoding);
        assertTrue(r1.artifacts.get(0).content.length() > 100);
        assertTrue(r1.deployGuide.contains("JakartaInterceptor"));

        CliRequest ctrlReq = baseRequest("spring_mvc", "spring_controller", "jsp");
        ctrlReq.urlPattern = "/api/noone";
        ctrlReq.trafficMatch.mode = "none";
        CliResponse r2 = Main.generate(ctrlReq);
        assertEquals(1, r2.artifacts.size());
        assertTrue(r2.deployGuide.contains("/api/noone"));

        CliRequest jakartaCtrlReq = baseRequest("spring_mvc", "JakartaControllerHandler", "jsp");
        jakartaCtrlReq.urlPattern = "/api/noone-jakarta";
        jakartaCtrlReq.trafficMatch.mode = "none";
        CliResponse r3 = Main.generate(jakartaCtrlReq);
        assertEquals(1, r3.artifacts.size());
        assertTrue(r3.deployGuide.contains("JakartaControllerHandler"));
        assertTrue(r3.deployGuide.contains("/api/noone-jakarta"));
    }

    private static Object allocateWithoutInitialization(Class<?> type) throws Exception {
        Class<?> unsafeType = Class.forName("sun.misc.Unsafe");
        java.lang.reflect.Field instance = unsafeType.getDeclaredField("theUnsafe");
        instance.setAccessible(true);
        return unsafeType.getMethod("allocateInstance", Class.class).invoke(instance.get(null), type);
    }

    @Test
    void springWebFluxWebFilterRegistersInDefaultWebFilterChain() throws Exception {
        CliRequest request = baseRequest("spring_webflux", "spring_webflux_filter", "class");
        request.className = "test.webflux.RegisteredWebFilter";
        CliResponse response = Main.generate(request);
        byte[] injectorBytes = Base64.getDecoder().decode(response.artifacts.get(0).content);
        org.objectweb.asm.tree.ClassNode injectorNode = new org.objectweb.asm.tree.ClassNode();
        new org.objectweb.asm.ClassReader(injectorBytes).accept(injectorNode, 0);
        org.objectweb.asm.tree.MethodNode inject = injectorNode.methods.stream()
                .filter(method -> "inject".equals(method.name)).findFirst().orElseThrow(AssertionError::new);
        boolean hasFiltersBranch = false;
        for (org.objectweb.asm.tree.AbstractInsnNode instruction : inject.instructions.toArray()) {
            if (instruction.getOpcode() == org.objectweb.asm.Opcodes.LDC
                    && "filters".equals(((org.objectweb.asm.tree.LdcInsnNode) instruction).cst)) {
                hasFiltersBranch = true;
            }
        }
        assertTrue(hasFiltersBranch);
        Class<?> injectorType = new ClassLoader(CliGeneratorTest.class.getClassLoader()) {
            Class<?> define(byte[] bytes) {
                return defineClass(null, bytes, 0, bytes.length);
            }
        }.define(injectorBytes);

        org.springframework.web.server.WebHandler business = exchange -> reactor.core.publisher.Mono.empty();
        org.springframework.web.server.handler.FilteringWebHandler handler =
                new org.springframework.web.server.handler.FilteringWebHandler(business,
                        java.util.Collections.singletonList((exchange, chain) -> chain.filter(exchange)));
        Object injector = allocateWithoutInitialization(injectorType);
        Class<?> registeredType = new ClassLoader(CliGeneratorTest.class.getClassLoader()) {
            Class<?> define(byte[] bytes) {
                return defineClass(null, bytes, 0, bytes.length);
            }
        }.define(com.reajason.javaweb.utils.CommonUtil.gzipDecompress(Base64.getDecoder().decode(
                (String) injectorType.getMethod("getBase64String").invoke(injector))));
        org.springframework.web.server.WebFilter registered =
                (org.springframework.web.server.WebFilter) registeredType.getDeclaredConstructor().newInstance();
        injectorType.getMethod("inject", org.springframework.web.server.handler.FilteringWebHandler.class, Object.class)
                .invoke(injector, handler, registered);

        assertEquals(2, handler.getFilters().size());
        assertSame(registered, handler.getFilters().get(0));
        injectorType.getMethod("inject", org.springframework.web.server.handler.FilteringWebHandler.class, Object.class)
                .invoke(injector, handler, registered);
        assertEquals(2, handler.getFilters().size());
    }

    @Test
    void springWebFluxHandlerMethodRegistersThroughErasedSpringSignature() throws Exception {
        CliRequest request = baseRequest("spring_webflux", "spring_webflux_handler_method", "class");
        request.className = "test.webflux.RegisteredHandlerMethod";
        request.urlPattern = "/noone-handler-method";
        CliResponse response = Main.generate(request);
        byte[] injectorBytes = Base64.getDecoder().decode(response.artifacts.get(0).content);
        org.objectweb.asm.tree.ClassNode injectorNode = new org.objectweb.asm.tree.ClassNode();
        new org.objectweb.asm.ClassReader(injectorBytes).accept(injectorNode, 0);
        for (org.objectweb.asm.tree.MethodNode method : injectorNode.methods) {
            for (org.objectweb.asm.tree.AbstractInsnNode instruction : method.instructions) {
                if (!(instruction instanceof org.objectweb.asm.tree.MethodInsnNode)) continue;
                org.objectweb.asm.tree.MethodInsnNode call = (org.objectweb.asm.tree.MethodInsnNode) instruction;
                assertFalse("registerMapping".equals(call.name), call.owner + "." + call.name + call.desc);
            }
        }
        Class<?> injectorType = new ClassLoader(CliGeneratorTest.class.getClassLoader()) {
            Class<?> define(byte[] bytes) {
                return defineClass(null, bytes, 0, bytes.length);
            }
        }.define(injectorBytes);
        Object injector = allocateWithoutInitialization(injectorType);
        Class<?> shellType = new ClassLoader(CliGeneratorTest.class.getClassLoader()) {
            Class<?> define(byte[] bytes) {
                return defineClass(null, bytes, 0, bytes.length);
            }
        }.define(com.reajason.javaweb.utils.CommonUtil.gzipDecompress(Base64.getDecoder().decode(
                (String) injectorType.getMethod("getBase64String").invoke(injector))));
        Object shell = shellType.getDeclaredConstructor().newInstance();

        org.springframework.context.support.StaticApplicationContext context =
                new org.springframework.context.support.StaticApplicationContext();
        context.refresh();
        org.springframework.web.reactive.result.method.annotation.RequestMappingHandlerMapping mapping =
                new org.springframework.web.reactive.result.method.annotation.RequestMappingHandlerMapping();
        mapping.setApplicationContext(context);
        mapping.afterPropertiesSet();
        context.getBeanFactory().registerSingleton("requestMappingHandlerMapping", mapping);
        org.springframework.web.reactive.DispatcherHandler dispatcher =
                new org.springframework.web.reactive.DispatcherHandler(context);
        org.springframework.web.server.handler.FilteringWebHandler filteringWebHandler =
                new org.springframework.web.server.handler.FilteringWebHandler(dispatcher, java.util.Collections.emptyList());
        injectorType.getMethod("inject", Object.class, Object.class)
                .invoke(injector, filteringWebHandler, shell);

        assertTrue(mapping.getHandlerMethods().keySet().stream().anyMatch(info ->
                info.toString().contains(request.urlPattern)));
        injectorType.getMethod("inject", Object.class, Object.class)
                .invoke(injector, filteringWebHandler, shell);
        assertEquals(1, mapping.getHandlerMethods().size());
    }

    @Test
    void springWebFluxHandlerFunctionRegistersWithoutPathPatternParser() throws Exception {
        CliRequest request = baseRequest("spring_webflux", "spring_webflux_handler_function", "class");
        request.className = "test.webflux.RegisteredHandlerFunction";
        request.urlPattern = "/noone-handler-function";
        CliResponse response = Main.generate(request);
        byte[] injectorBytes = Base64.getDecoder().decode(response.artifacts.get(0).content);
        org.objectweb.asm.tree.ClassNode injectorNode = new org.objectweb.asm.tree.ClassNode();
        new org.objectweb.asm.ClassReader(injectorBytes).accept(injectorNode, 0);
        boolean hasRoute = false;
        boolean hasComposition = false;
        for (org.objectweb.asm.tree.MethodNode method : injectorNode.methods) {
            for (org.objectweb.asm.tree.AbstractInsnNode instruction : method.instructions) {
                if (!(instruction instanceof org.objectweb.asm.tree.MethodInsnNode)) continue;
                org.objectweb.asm.tree.MethodInsnNode call = (org.objectweb.asm.tree.MethodInsnNode) instruction;
                if ("getPathPatternParser".equals(call.name)) {
                    assertFalse(method.tryCatchBlocks.isEmpty(), "getPathPatternParser must be guarded by try/catch");
                }
                hasRoute |= "org/springframework/web/reactive/function/server/RouterFunctions".equals(call.owner)
                        && "route".equals(call.name);
                hasComposition |= "andOther".equals(call.name);
            }
        }
        assertTrue(hasRoute);
        assertTrue(hasComposition);
        Class<?> injectorType = new ClassLoader(CliGeneratorTest.class.getClassLoader()) {
            Class<?> define(byte[] bytes) {
                return defineClass(null, bytes, 0, bytes.length);
            }
        }.define(injectorBytes);
        Object injector = allocateWithoutInitialization(injectorType);
        Class<?> shellType = new ClassLoader(CliGeneratorTest.class.getClassLoader()) {
            Class<?> define(byte[] bytes) {
                return defineClass(null, bytes, 0, bytes.length);
            }
        }.define(com.reajason.javaweb.utils.CommonUtil.gzipDecompress(Base64.getDecoder().decode(
                (String) injectorType.getMethod("getBase64String").invoke(injector))));
        Object shell = shellType.getDeclaredConstructor().newInstance();

        org.springframework.web.reactive.function.server.RouterFunction<?> business =
                org.springframework.web.reactive.function.server.RouterFunctions.route(
                        org.springframework.web.reactive.function.server.RequestPredicates.path("/business"),
                        serverRequest -> org.springframework.web.reactive.function.server.ServerResponse.ok().build());
        org.springframework.web.reactive.function.server.support.RouterFunctionMapping mapping =
                new org.springframework.web.reactive.function.server.support.RouterFunctionMapping(business);
        org.springframework.context.support.StaticApplicationContext context =
                new org.springframework.context.support.StaticApplicationContext();
        context.refresh();
        context.getBeanFactory().registerSingleton("routerFunctionMapping", mapping);
        org.springframework.web.reactive.DispatcherHandler dispatcher =
                new org.springframework.web.reactive.DispatcherHandler(context);
        org.springframework.web.server.handler.FilteringWebHandler filteringWebHandler =
                new org.springframework.web.server.handler.FilteringWebHandler(dispatcher, java.util.Collections.emptyList());
        injectorType.getMethod("inject", Object.class, Object.class)
                .invoke(injector, filteringWebHandler, shell);

        assertNotSame(business, mapping.getRouterFunction());
    }

    @Test
    void springWebFluxHandlerDefaultsEmptyUrlPatternToHealthz() throws Exception {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        String[] components = {
                "spring_webflux_handler_method",
                "spring_webflux_handler_function"
        };
        String[] patterns = {"", "/*"};
        for (String component : components) {
            for (String pattern : patterns) {
                CliRequest request = baseRequest("spring_webflux", component, "class");
                request.urlPattern = pattern;
                CliResponse response = Main.generate(request);
                String label = component + " urlPattern=\"" + pattern + "\"";
                assertEquals(1, response.artifacts.size(), label);
                assertTrue(response.deployGuide.contains("URL Pattern: /healthz\n"),
                        label + " deploy guide:\n" + response.deployGuide);
                byte[] injectorBytes = Base64.getDecoder().decode(response.artifacts.get(0).content);
                String classContent = new String(injectorBytes, StandardCharsets.ISO_8859_1);
                assertTrue(classContent.contains("/healthz"), label + " missing /healthz in injector class");
                assertFalse(classContent.contains("/noone"), label + " emitted legacy default path in injector class");
                assertFalse(response.deployGuide.contains("/noone"), label + " emitted legacy default path in deploy guide");
            }
        }
    }

    public static final class RequestCounter extends io.netty.channel.ChannelInboundHandlerAdapter {
        static final java.util.concurrent.atomic.AtomicInteger INBOUND_REQUESTS = new java.util.concurrent.atomic.AtomicInteger();

        @Override
        public void channelRead(io.netty.channel.ChannelHandlerContext context, Object message) throws Exception {
            if (message instanceof io.netty.handler.codec.http.HttpRequest) INBOUND_REQUESTS.incrementAndGet();
            super.channelRead(context, message);
        }
    }

    @Test
    void springWebFluxNettyHandlerPreservesDefaultPipeline() throws Exception {
        CliRequest request = baseRequest("spring_webflux", "spring_webflux_netty_handler", "class");
        request.className = "test.webflux.RegisteredNettyHandler";
        CliResponse response = Main.generate(request);
        byte[] injectorBytes = Base64.getDecoder().decode(response.artifacts.get(0).content);
        org.objectweb.asm.tree.ClassNode injectorNode = new org.objectweb.asm.tree.ClassNode();
        new org.objectweb.asm.ClassReader(injectorBytes).accept(injectorNode, 0);
        assertTrue(injectorNode.methods.stream().anyMatch(method -> "inject".equals(method.name)));
        Class<?> injectorType = new ClassLoader(CliGeneratorTest.class.getClassLoader()) {
            Class<?> define(byte[] bytes) {
                return defineClass(null, bytes, 0, bytes.length);
            }
        }.define(injectorBytes);
        Object injector = allocateWithoutInitialization(injectorType);
        reactor.netty.DisposableServer server = reactor.netty.http.server.HttpServer.create().host("127.0.0.1").port(0)
                .handle((httpRequest, httpResponse) -> httpResponse.sendString(reactor.core.publisher.Mono.just("business")))
                .bindNow();
        Object threadHolder = new Object() {
            @SuppressWarnings("unused")
            final Object val$disposableServer = server;
        };
        try {
            RequestCounter.INBOUND_REQUESTS.set(0);
            java.lang.reflect.Field handlerClass = injectorType.getDeclaredField("handlerClass");
            handlerClass.setAccessible(true);
            handlerClass.set(injector, RequestCounter.class);
            injectorType.getMethod("inject", Object.class).invoke(injector, threadHolder);
            assertEquals("business", reactor.netty.http.client.HttpClient.newConnection().host("127.0.0.1").port(server.port()).get().uri("/business")
                    .responseContent().aggregate().asString().block());
            assertEquals(1, RequestCounter.INBOUND_REQUESTS.get());
        } finally {
            server.disposeNow();
        }
    }

    @Test
    void jettyAndUndertowFilterReqParam() throws Exception {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        CliRequest jReq = baseRequest("jetty", "jakarta_filter", "jsp");
        jReq.trafficMatch.mode = "req_param";
        jReq.trafficMatch.name = "nn_gate";
        jReq.trafficMatch.value = "1";
        CliResponse jResp = Main.generate(jReq);
        assertTrue(jResp.deployGuide.contains("?nn_gate=1"));
        assertTrue(jResp.deployGuide.contains("JakartaFilter"));

        CliRequest uReq = baseRequest("undertow", "listener", "base64");
        CliResponse uResp = Main.generate(uReq);
        assertEquals(1, uResp.artifacts.size());
    }

    @Test
    void extendedComponentsGenerateThroughCli() throws Exception {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        String[][] specs = {
                {"tomcat", "agent_filter_chain", "base64", "/*"},
                {"tomcat", "catalina_agent_context_valve", "jsp", "/*"},
                {"tomcat", "raw_websocket", "class", "/ws"},
                {"tomcat", "jakarta_raw_websocket", "class", "/ws"},
                {"jetty", "customizer", "class", "/*"},
                {"jetty", "jetty_agent_handler", "base64", "/*"},
                {"jetty", "jakarta_raw_websocket", "class", "/ws"},
                {"undertow", "undertow_agent_servlet_handler", "base64", "/*"},
                {"undertow", "raw_websocket", "class", "/ws"},
                {"undertow", "jakarta_raw_websocket", "class", "/ws"},
                {"spring_mvc", "spring_agent_framework_servlet", "class", "/*"},
                {"spring_webflux", "spring_webflux_handler_method", "class", "/*"},
                {"spring_webflux", "spring_webflux_handler_function", "class", "/noone"},
        };
        for (String[] spec : specs) {
            CliRequest req = baseRequest(spec[0], spec[1], spec[2]);
            req.urlPattern = spec[3];
            CliResponse response = Main.generate(req);
            assertEquals(1, response.artifacts.size(), spec[1]);
            assertTrue(response.deployGuide.length() > 0, spec[1]);
        }
    }

    @Test
    void packerCatalogExposesGroupedVariants() {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        Main.PackerCatalogResponse catalog = Main.packerCatalog();

        assertEquals("noone.javagen.v1", catalog.schemaVersion);
        assertTrue(catalog.packers.size() >= 30);
        assertTrue(catalog.packers.stream().anyMatch(category ->
                category.name.equals("JSP") && category.children.contains("ClassLoaderJSP")));
        assertTrue(catalog.packers.stream().anyMatch(category ->
                category.name.equals("Jar") && category.children.isEmpty()));
        assertTrue(catalog.packers.stream().anyMatch(category ->
                category.name.equals("AgentJar") && category.children.isEmpty()));
    }

    @Test
    void serverCatalogExposesSdkServersAndNoOneShellTypes() {
        Main.ServerCatalogResponse catalog = Main.serverCatalog();

        assertTrue(catalog.servers.stream().anyMatch(server -> "Tomcat".equals(server.name)));
        assertTrue(catalog.servers.stream().anyMatch(server -> "SpringWebFlux".equals(server.name)));
        assertFalse(catalog.servers.stream().anyMatch(server -> "Struts2".equals(server.name)));
        Main.ServerCatalogEntry tomcat = catalog.servers.stream()
                .filter(server -> "Tomcat".equals(server.name))
                .findFirst()
                .orElseThrow();
        assertTrue(tomcat.minimumTargetJreVersion > 0);
        assertTrue(tomcat.shellTypes.contains("Filter"));
        assertTrue(tomcat.shellTypes.contains("Upgrade"));
        assertTrue(tomcat.shellTypes.contains("ProxyValve"));
        assertTrue(tomcat.shellTypes.contains("WebSocket"));
        assertTrue(catalog.servers.stream().anyMatch(server -> "Dubbo".equals(server.name)));
        assertTrue(catalog.servers.stream().anyMatch(server -> "Grpc".equals(server.name)));
        assertTrue(catalog.servers.stream().anyMatch(server -> "SpringCloudGateway".equals(server.name)));
        assertTrue(catalog.servers.stream().anyMatch(server -> "Quartz".equals(server.name)));
    }

    @Test
    void representativeRegistryPackersProduceClassifiedArtifacts() throws Exception {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        String[][] specs = {
                {"ClassLoaderJSP", "jakarta_filter", "utf8", ".jsp"},
                {"JSPX", "jakarta_filter", "utf8", ".jspx"},
                {"DefaultBase64", "jakarta_filter", "utf8", ".b64.txt"},
                {"GzipBase64", "jakarta_filter", "utf8", ".b64.txt"},
                {"SpELSpringGzip", "jakarta_filter", "utf8", ".txt"},
                {"JavaCommonsBeanutils19", "jakarta_filter", "base64", ".serialized.bin"},
                {"Jar", "jakarta_filter", "base64", "Payload.jar"},
                {"AgentJar", "agent_filter_chain", "base64", "Agent.jar"},
        };
        for (String[] spec : specs) {
            CliResponse response = Main.generate(
                    baseRequest("tomcat", spec[1], spec[0]));
            assertEquals(1, response.artifacts.size(), spec[0]);
            CliResponse.Artifact artifact = response.artifacts.get(0);
            assertEquals(spec[2], artifact.encoding, spec[0]);
            assertTrue(artifact.filename.endsWith(spec[3]), spec[0] + ": " + artifact.filename);
        }
    }

    @Test
    void emptyPackerDefaultsToDefaultBase64() throws Exception {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        CliResponse defaultResp = Main.generate(baseRequest("tomcat", "jakarta_filter", ""));
        CliResponse explicitResp = Main.generate(baseRequest("tomcat", "jakarta_filter", "DefaultBase64"));

        assertEquals(1, defaultResp.artifacts.size());
        assertTrue(defaultResp.artifacts.get(0).filename.endsWith(".b64.txt"));
        assertEquals("utf8", defaultResp.artifacts.get(0).encoding);
        assertTrue(defaultResp.deployGuide.contains("Packer: DefaultBase64"));
        assertTrue(explicitResp.deployGuide.contains("Packer: DefaultBase64"));
        byte[] decodedDefault = Base64.getDecoder().decode(defaultResp.artifacts.get(0).content.trim());
        byte[] decodedExplicit = Base64.getDecoder().decode(explicitResp.artifacts.get(0).content.trim());
        assertEquals((byte) 0xCA, decodedDefault[0]);
        assertEquals((byte) 0xFE, decodedDefault[1]);
        assertEquals((byte) 0xCA, decodedExplicit[0]);
        assertEquals((byte) 0xFE, decodedExplicit[1]);
    }

    @Test
    void rejectsInvalidCombinations() {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        CliRequest badPsk = baseRequest("tomcat", "filter", "jsp");
        badPsk.pskHex = "not-hex";
        assertThrows(IllegalArgumentException.class, () -> Main.generate(badPsk));

        CliRequest badValve = baseRequest("jetty", "valve", "jsp");
        assertThrows(IllegalArgumentException.class, () -> Main.generate(badValve));

        CliRequest badJakartaValve = baseRequest("jetty", "jakarta_valve", "jsp");
        assertThrows(IllegalArgumentException.class, () -> Main.generate(badJakartaValve));

        CliRequest badNoneGate = baseRequest("tomcat", "filter", "jsp");
        badNoneGate.trafficMatch.mode = "none";
        assertThrows(IllegalArgumentException.class, () -> Main.generate(badNoneGate));

        CliRequest badJakartaNoneGate = baseRequest("tomcat", "jakarta_filter", "jsp");
        badJakartaNoneGate.trafficMatch.mode = "none";
        assertThrows(IllegalArgumentException.class, () -> Main.generate(badJakartaNoneGate));

        CliRequest.TrafficProfile emptyMatchProfile = new CliRequest.TrafficProfile();
        emptyMatchProfile.id = "nnep-http-raw-v1";
        emptyMatchProfile.hash = TEST_PSK;
        emptyMatchProfile.request = new CliRequest.RequestSpec();
        emptyMatchProfile.request.method = "POST";
        emptyMatchProfile.request.encoding = "raw";
        emptyMatchProfile.request.match = new CliRequest.TrafficRule[0];
        emptyMatchProfile.request.carrier = new CliRequest.Carrier();
        emptyMatchProfile.request.carrier.type = "raw_body";
        emptyMatchProfile.response = new CliRequest.ResponseSpec();
        emptyMatchProfile.response.statusCode = 200;
        emptyMatchProfile.response.encoding = "raw";
        emptyMatchProfile.response.carrier = new CliRequest.Carrier();
        emptyMatchProfile.response.carrier.type = "raw_body";

        CliRequest ungatedProfileFilter = baseRequest("tomcat", "jakarta_filter", "jsp");
        ungatedProfileFilter.trafficMatch = null;
        ungatedProfileFilter.trafficProfile = emptyMatchProfile;
        IllegalArgumentException ungatedEx = assertThrows(IllegalArgumentException.class, () -> Main.generate(ungatedProfileFilter));
        assertTrue(ungatedEx.getMessage().contains("traffic_match is required"), ungatedEx.getMessage());

        CliRequest gatedProfileFilter = baseRequest("tomcat", "jakarta_filter", "jsp");
        gatedProfileFilter.trafficMatch = null;
        gatedProfileFilter.trafficProfile = new CliRequest.TrafficProfile();
        gatedProfileFilter.trafficProfile.id = "nnep-gated-v1";
        gatedProfileFilter.trafficProfile.hash = TEST_PSK;
        gatedProfileFilter.trafficProfile.request = new CliRequest.RequestSpec();
        gatedProfileFilter.trafficProfile.request.method = "POST";
        gatedProfileFilter.trafficProfile.request.encoding = "raw";
        gatedProfileFilter.trafficProfile.request.carrier = new CliRequest.Carrier();
        gatedProfileFilter.trafficProfile.request.carrier.type = "raw_body";
        CliRequest.TrafficRule rule = new CliRequest.TrafficRule();
        rule.location = "header";
        rule.name = "X-Api-Channel";
        rule.op = "exact";
        rule.value = "sync";
        gatedProfileFilter.trafficProfile.request.match = new CliRequest.TrafficRule[]{rule};
        gatedProfileFilter.trafficProfile.response = emptyMatchProfile.response;
        assertDoesNotThrow(() -> Main.generate(gatedProfileFilter));

        CliRequest ungatedStandalone = baseRequest("tomcat", "jakarta_servlet", "jsp");
        ungatedStandalone.urlPattern = "/noone";
        ungatedStandalone.trafficMatch = null;
        ungatedStandalone.trafficProfile = emptyMatchProfile;
        assertDoesNotThrow(() -> Main.generate(ungatedStandalone));
    }

    static class SharedContractCorpus {
        List<SharedContractCase> cases;
    }

    static class SharedContractCase {
        String name;
        String container;
        String component;
        int target_jdk;
        String packer;
        String url_pattern;
        CliRequest.TrafficMatch traffic_match;
        CliRequest.ProbeOptions probe;
        boolean expect_valid;
        String want_packer;
    }

    @Test
    void sharedOptionsContractMatchesGoValidator() throws Exception {
        System.setProperty("memshell.plugins.dir", "/nonexistent-noone-disabled");
        Path contractPath = Paths.get("..", "..", "internal", "javagen", "testdata", "options_contract.json").normalize();
        assertTrue(Files.exists(contractPath), "shared contract missing: " + contractPath.toAbsolutePath());
        String json = new String(Files.readAllBytes(contractPath), StandardCharsets.UTF_8);
        SharedContractCorpus corpus = new Gson().fromJson(json, SharedContractCorpus.class);
        assertNotNull(corpus);
        assertFalse(corpus.cases.isEmpty());

        for (SharedContractCase tc : corpus.cases) {
            CliRequest req = baseRequest(tc.container, tc.component, tc.packer);
            req.targetJdk = tc.target_jdk;
            req.urlPattern = tc.url_pattern;
            req.trafficMatch = tc.traffic_match;
            req.probe = tc.probe;
            if (tc.expect_valid) {
                CliResponse resp = assertDoesNotThrow(() -> Main.generate(req), "expected valid case: " + tc.name);
                assertNotNull(resp);
                assertFalse(resp.artifacts.isEmpty(), "expected generated artifact for case: " + tc.name);
            } else {
                assertThrows(IllegalArgumentException.class, () -> Main.generate(req), "expected invalid case rejected: " + tc.name);
            }
        }
    }
    @Test
    void suo5MemoryShellUsesDedicatedToolAndHeaderGate() throws Exception {
        CliRequest req = baseRequest("tomcat", "filter", "jsp");
        req.shellTool = "suo5";
        req.trafficMatch = null;
        req.trafficProfile = null;
        req.suo5HeaderName = "X-Suo5-Gate";
        req.suo5HeaderValue = "suo5-gate-token";
        CliResponse response = Main.generate(req);
        assertEquals("noone.javagen.v1", response.schemaVersion);
        assertNotNull(response.connectorSha256);
        assertEquals(1, response.artifacts.size());
        assertEquals("utf8", response.artifacts.get(0).encoding);
        assertTrue(response.artifacts.get(0).content.length() > 1000);
        assertTrue(response.deployGuide.contains("Shell Tool: Suo5"), response.deployGuide);
        assertTrue(response.deployGuide.contains("X-Suo5-Gate: suo5-gate-token"), response.deployGuide);
        assertTrue(response.deployGuide.contains("suo5 -t"), response.deployGuide);
        assertTrue(response.deployGuide.contains("-H \"X-Suo5-Gate: suo5-gate-token\""), response.deployGuide);

        // Empty header value lets memshell-party sample a random gate, reported in the guide.
        CliRequest auto = baseRequest("tomcat", "filter", "class");
        auto.shellTool = "suo5";
        auto.trafficMatch = null;
        auto.trafficProfile = null;
        auto.suo5HeaderName = "User-Agent";
        auto.suo5HeaderValue = "";
        CliResponse generated = Main.generate(auto);
        assertEquals("base64", generated.artifacts.get(0).encoding);
        assertTrue(generated.artifacts.get(0).filename.endsWith(".class"));
        assertTrue(generated.deployGuide.contains("Traffic Gate: HTTP Header User-Agent: "), generated.deployGuide);
        assertTrue(generated.deployGuide.contains(" --ua \""), generated.deployGuide);

        boolean hasSuo5Types = Main.serverCatalog().servers.stream()
                .anyMatch(server -> server.suo5ShellTypes != null && !server.suo5ShellTypes.isEmpty());
        assertTrue(hasSuo5Types, "server catalog must expose suo5_shell_types");

        assertThrows(IllegalArgumentException.class, () -> {
            CliRequest bad = baseRequest("tomcat", "filter", "jsp");
            bad.shellTool = "unsupported";
            Main.generate(bad);
        });
        assertThrows(IllegalArgumentException.class, () -> {
            CliRequest bad = baseRequest("tomcat", "filter", "jsp");
            bad.shellTool = "suo5";
            bad.trafficMatch = null;
            bad.trafficProfile = null;
            bad.suo5HeaderName = "Bad Header";
            Main.generate(bad);
        });
        assertThrows(IllegalArgumentException.class, () -> {
            CliRequest bad = baseRequest("tomcat", "raw_websocket", "jsp");
            bad.shellTool = "suo5";
            bad.trafficMatch = null;
            bad.trafficProfile = null;
            Main.generate(bad);
        });
    }

}
