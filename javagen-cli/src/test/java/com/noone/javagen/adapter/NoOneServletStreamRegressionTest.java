package com.noone.javagen.adapter;

import com.noone.javagen.Main;
import com.noone.javagen.Nnep2TestVectors;
import com.noone.javagen.NoOneConnectorToolConfig;
import com.reajason.javaweb.memshell.MemShellResult;
import com.reajason.javaweb.memshell.ShellType;
import com.reajason.javaweb.memshell.config.InjectorConfig;
import com.reajason.javaweb.memshell.config.ShellConfig;
import org.apache.catalina.connector.Request;
import org.apache.catalina.connector.Response;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.Timeout;
import org.objectweb.asm.ClassReader;
import org.objectweb.asm.Opcodes;
import org.objectweb.asm.tree.ClassNode;
import org.objectweb.asm.tree.MethodInsnNode;
import org.objectweb.asm.tree.MethodNode;
import org.objectweb.asm.tree.VarInsnNode;

import java.io.InputStream;
import java.lang.reflect.Method;
import java.nio.ByteBuffer;
import java.util.Arrays;
import java.util.Base64;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertInstanceOf;
import static org.junit.jupiter.api.Assertions.assertNotNull;import static org.junit.jupiter.api.Assertions.assertTrue;

class NoOneServletStreamRegressionTest {
    private static final byte[] PSK = new byte[32];
    static {
        for (int i = 0; i < PSK.length; i++) PSK[i] = (byte) i;
    }

    @Test
    void generatedServletInstallsSingleClassBridgeOnDemand() throws Exception {
        Class<?> type = generate("Tomcat", ShellType.SERVLET, "test.stream.Servlet");
        assertFalse(java.lang.reflect.InvocationHandler.class.isAssignableFrom(type));
        Method parentLoader = type.getDeclaredMethod("resolveParentLoader");
        parentLoader.setAccessible(true);
        assertEquals(type.getClassLoader(), parentLoader.invoke(null));
        org.objectweb.asm.tree.ClassNode generatedNode = new org.objectweb.asm.tree.ClassNode();
        try (InputStream bytes = type.getResourceAsStream(type.getSimpleName() + ".class")) {
            new ClassReader(bytes).accept(generatedNode, 0);
        }
        for (MethodNode method : generatedNode.methods) {
            if (!"resolveParentLoader".equals(method.name)) continue;
            boolean ownClass = false;
            for (org.objectweb.asm.tree.AbstractInsnNode instruction : method.instructions) {
                if (!(instruction instanceof org.objectweb.asm.tree.LdcInsnNode)) continue;
                Object value = ((org.objectweb.asm.tree.LdcInsnNode) instruction).cst;
                ownClass |= value instanceof org.objectweb.asm.Type
                        && ((org.objectweb.asm.Type) value).getClassName().equals(type.getName());
            }
            assertTrue(ownClass);
        }
        for (String method : new String[]{"handleNnep", "streamRequest", "equals"}) {
            assertTrue(Arrays.stream(type.getDeclaredMethods()).anyMatch(item -> item.getName().equals(method)), method);
        }
        for (String method : new String[]{"handleNnepStream", "handleGrpcStream", "invoke", "muxWriterStates"}) {
            assertFalse(Arrays.stream(type.getDeclaredMethods()).anyMatch(item -> item.getName().equals(method)), method);
        }
        Object instance = type.getConstructor().newInstance();
        Method streamRequest = type.getDeclaredMethod("streamRequest", javax.servlet.http.HttpServletRequest.class);
        streamRequest.setAccessible(true);
        Request request = request(Nnep2TestVectors.handshakeRequest(PSK, Nnep2TestVectors.defaultSiteBaseId(PSK),
                (int) (System.currentTimeMillis() / 1000L)));
        assertEquals(false, streamRequest.invoke(instance, request));
        NoOneStreamBridgeFixture.stage(instance, type, NoOneStreamBridgeFixture.SERVLET, PSK,
                Nnep2TestVectors.defaultSiteBaseId(PSK));
        assertEquals(true, streamRequest.invoke(instance, request));
        Object bridge = NoOneStreamBridgeFixture.bridgeInstance(type, instance);
        assertNotNull(bridge);
        assertTrue(bridge.getClass().getName().startsWith("stream.bridge.ServletStreamBridge"));
        assertTrue(bridge.getClass().getClassLoader() != instance);
        assertEquals(type, bridge.getClass().getClassLoader().getClass());
        Object sibling = type.getConstructor().newInstance();
        assertEquals(true, streamRequest.invoke(sibling, request));
        assertTrue(instance.equals(new Object[]{"uninstall_bridge"}));
        assertEquals(false, streamRequest.invoke(instance, request));
        Method getConnector = type.getDeclaredMethod("getConnector");
        getConnector.setAccessible(true);
        Object connector = getConnector.invoke(instance);
        String className = bridge.getClass().getName();
        assertTrue(instance.equals(new Object[]{"install_bridge", className,
                NoOneStreamBridgeFixture.renamedBridge(NoOneStreamBridgeFixture.SERVLET, className), connector}));
        Object reinstalled = NoOneStreamBridgeFixture.bridgeInstance(type, instance);
        assertNotNull(reinstalled);
        assertTrue(reinstalled != bridge);
        assertTrue(reinstalled.getClass() != bridge.getClass());
        assertTrue(instance.equals(new Object[]{"uninstall_bridge"}));
        assertEquals(false, streamRequest.invoke(instance, request));
        NoOneStreamBridgeFixture.unstage(instance, type, PSK, Nnep2TestVectors.defaultSiteBaseId(PSK));
        NoOneStreamBridgeFixture.stage(instance, type, NoOneStreamBridgeFixture.SERVLET, PSK,
                Nnep2TestVectors.defaultSiteBaseId(PSK));
        assertNotNull(NoOneStreamBridgeFixture.bridgeInstance(type, instance));
    }

    @Test
    @Timeout(20)
    void generatedFilterOpensIndependentSaltMuxAndAcceptsDuplexUpload() throws Exception {
        byte[] site = Nnep2TestVectors.defaultSiteBaseId(PSK);
        Class<?> type = generate("Tomcat", ShellType.FILTER, "test.stream.Filter");
        Object adapter = type.getConstructor().newInstance();
        NoOneStreamBridgeFixture.stage(adapter, type, NoOneStreamBridgeFixture.SERVLET, PSK, site);
        String channel = "00112233445566778899aabbccddeeff";
        Request downRequest = request(null);
        setContent(downRequest, Nnep2TestVectors.duplexRequest(PSK, site,
                (int) (System.currentTimeMillis() / 1000L), "duplex_down", channel, null));
        Response downResponse = response(downRequest);
        java.io.ByteArrayOutputStream downstream = new java.io.ByteArrayOutputStream();
        downResponse.getCoyoteResponse().setOutputBuffer(new ByteSink(downstream));
        Method handle = type.getDeclaredMethod("handleNnep", javax.servlet.http.HttpServletRequest.class,
                javax.servlet.http.HttpServletResponse.class);
        handle.setAccessible(true);
        java.util.concurrent.atomic.AtomicReference<Throwable> openingError = new java.util.concurrent.atomic.AtomicReference<>();
        Thread opening = new Thread(() -> {
            try {
                handle.invoke(adapter, downRequest, downResponse);
            } catch (Throwable error) {
                openingError.set(error);
            }
        });
        opening.setDaemon(true);
        opening.start();
        int waitCount = 0;
        while (downstream.size() == 0 && openingError.get() == null && waitCount++ < 100) Thread.sleep(10);
        if (openingError.get() != null) throw new AssertionError("HTTPDuplex opening failed", openingError.get());
        assertTrue(downstream.size() > 0, "HTTPDuplex must emit SSE handshake");
        assertTrue(downResponse.getContentType() != null && downResponse.getContentType().startsWith("text/event-stream"),
                "HTTPDuplex downlink must advertise text/event-stream to prevent proxy buffering");
        assertEquals(null, downResponse.getHeader("X-NNEP-Channel"));
        java.util.List<byte[]> initialEvents = readSseFrames(downstream);
        assertEquals(1, initialEvents.size());
        assertEquals(1, initialEvents.get(0)[2] & 15);
        byte[] salt = new byte[]{9, 8, 7, 6};
        Request upload = request(null);
        setContent(upload, Nnep2TestVectors.duplexRequest(PSK, site, (int) (System.currentTimeMillis() / 1000L),
                "duplex_up", channel, java.util.Collections.singletonList(
                        Nnep2TestVectors.streamRequest(PSK, site, salt, 1, 2, 0, 1, Nnep2TestVectors.echoOpenPayload()))));
        Response uploadResponse = response(upload);
        java.io.ByteArrayOutputStream ackBody = new java.io.ByteArrayOutputStream();
        uploadResponse.getCoyoteResponse().setOutputBuffer(new ByteSink(ackBody));
        handle.invoke(adapter, upload, uploadResponse);
        assertEquals(200, uploadResponse.getStatus());
        assertEquals(0x41, ackBody.toByteArray()[3] & 255);
        assertEquals("ok", Nnep2TestVectors.unpackResponse(ackBody.toByteArray(), PSK, site).get("status"));
        setContent(upload, Nnep2TestVectors.duplexRequest(PSK, site, (int) (System.currentTimeMillis() / 1000L),
                "duplex_up", channel, java.util.Collections.singletonList(
                        Nnep2TestVectors.streamRequest(PSK, site, salt, 2, 3, 2, 1, new byte[]{1, 2, 3, 4}))));
        uploadResponse = response(upload);
        ackBody.reset();
        uploadResponse.getCoyoteResponse().setOutputBuffer(new ByteSink(ackBody));
        handle.invoke(adapter, upload, uploadResponse);
        assertEquals(200, uploadResponse.getStatus());
        assertEquals(0x41, ackBody.toByteArray()[3] & 255);
        int count = 0;
        java.util.List<byte[]> events = readSseFrames(downstream);
        while (events.size() < 2 && count++ < 100) {
            Thread.sleep(10);
            events = readSseFrames(downstream);
        }
        assertTrue(events.size() >= 2);
        assertEquals(3, events.get(1)[2] & 15);
        assertTrue(Arrays.equals(new byte[]{1, 2, 3, 4},
                Nnep2TestVectors.decryptResponsePayload(events.get(1), PSK, site)));
        setContent(upload, Nnep2TestVectors.duplexRequest(PSK, site, (int) (System.currentTimeMillis() / 1000L),
                "duplex_up", channel, java.util.Collections.singletonList(new byte[]{0, 0, 0, 1, 0})));
        uploadResponse = response(upload);
        uploadResponse.getCoyoteResponse().setOutputBuffer(new ByteSink(new java.io.ByteArrayOutputStream()));
        handle.invoke(adapter, upload, uploadResponse);
        assertEquals(403, uploadResponse.getStatus());
        opening.join(2000);
        assertFalse(opening.isAlive(), "非法上行帧必须唤醒 HTTPDuplex 下行等待线程");
        if (openingError.get() != null) throw new AssertionError("HTTPDuplex close failed", openingError.get());
    }

    @Test
    @Timeout(20)
    void generatedServletInBandDuplexUsesJsonTrafficAndEncryptedAck() throws Exception {
        byte[] site = Nnep2TestVectors.defaultSiteBaseId(PSK);
        Class<?> type = NoOneJsonTrafficStreamFixture.generate("Tomcat", ShellType.FILTER,
                "test.duplex.JsonServlet", PSK);
        Object adapter = type.getConstructor().newInstance();
        NoOneStreamBridgeFixture.stage(adapter, type, NoOneStreamBridgeFixture.SERVLET, PSK, site);
        String channel = "00112233445566778899aabbccddeeff";
        Request down = request(null);
        down.getCoyoteRequest().getMimeHeaders().addValue("X-Gate").setString("secret");
        down.getCoyoteRequest().getMimeHeaders().addValue("Content-Type").setString("application/json");
        setContent(down, NoOneJsonTrafficStreamFixture.jsonRequest(Nnep2TestVectors.duplexRequest(
                PSK, site, (int) (System.currentTimeMillis() / 1000L), "duplex_down", channel, null)));
        Response downResponse = response(down);
        java.io.ByteArrayOutputStream downstream = new java.io.ByteArrayOutputStream();
        downResponse.getCoyoteResponse().setOutputBuffer(new ByteSink(downstream));
        Method handle = type.getDeclaredMethod("handleNnep", javax.servlet.http.HttpServletRequest.class,
                javax.servlet.http.HttpServletResponse.class);
        handle.setAccessible(true);
        java.util.concurrent.atomic.AtomicReference<Throwable> error = new java.util.concurrent.atomic.AtomicReference<>();
        Thread opening = new Thread(() -> {
            try { handle.invoke(adapter, down, downResponse); }
            catch (Throwable failure) { error.set(failure); }
        });
        opening.setDaemon(true);
        opening.start();
        int attempts = 0;
        while (downstream.size() == 0 && error.get() == null && attempts++ < 100) Thread.sleep(10);
        if (error.get() != null) throw new AssertionError("JSON duplex_down failed", error.get());
        assertEquals(202, downResponse.getStatus());
        assertTrue(downResponse.getContentType().startsWith("text/event-stream"));
        assertEquals("no-store, no-transform", downResponse.getHeader("Cache-Control"));
        assertEquals("kept", downResponse.getHeader("X-Profile"));
        assertTrue(downResponse.getHeader("X-NNEP-Channel") == null);
        byte[] handshake;
        synchronized (downstream) {
            handshake = NoOneJsonTrafficStreamFixture.jsonSse(downstream.toByteArray(), PSK, site, 1, null);
        }
        assertNotNull(handshake);

        byte[] open = Nnep2TestVectors.streamRequest(PSK, site, new byte[]{9, 8, 7, 6}, 1, 2, 0, 1,
                Nnep2TestVectors.echoOpenPayload());
        byte[] data = Nnep2TestVectors.streamRequest(PSK, site, new byte[]{9, 8, 7, 6}, 2, 3, 2, 1,
                "json-servlet-duplex".getBytes(java.nio.charset.StandardCharsets.UTF_8));
        Request up = request(null);
        up.getCoyoteRequest().getMimeHeaders().addValue("X-Gate").setString("secret");
        up.getCoyoteRequest().getMimeHeaders().addValue("Content-Type").setString("application/json");
        setContent(up, NoOneJsonTrafficStreamFixture.jsonRequest(Nnep2TestVectors.duplexRequest(
                PSK, site, (int) (System.currentTimeMillis() / 1000L), "duplex_up", channel, java.util.Arrays.asList(open, data))));
        Response upResponse = response(up);
        java.io.ByteArrayOutputStream ackBody = new java.io.ByteArrayOutputStream();
        upResponse.getCoyoteResponse().setOutputBuffer(new ByteSink(ackBody));
        handle.invoke(adapter, up, upResponse);
        assertEquals(202, upResponse.getStatus());
        assertTrue(upResponse.getContentType().startsWith("application/octet-stream"));
        assertEquals("kept", upResponse.getHeader("X-Profile"));
        assertEquals("no-store", upResponse.getHeader("Cache-Control"));
        byte[] ack = NoOneJsonTrafficStreamFixture.jsonResponse(ackBody.toByteArray());
        assertEquals(0x41, ack[3] & 255);
        assertTrue(upResponse.getCoyoteResponse().getMimeHeaders().getValue("X-NNEP-Channel") == null);
        assertEquals("ok", Nnep2TestVectors.unpackResponse(ack, PSK, site).get("status"));
        attempts = 0;
        byte[] echoed = null;
        int consumed = 0;
        while (consumed < 2) {
            synchronized (downstream) {
                String text = downstream.toString("UTF-8");
                int split = text.indexOf("\n\n");
                while (split >= 0 && consumed < 2) {
                    String event = text.substring(0, split + 2);
                    text = text.substring(split + 2);
                    if (consumed == 0) {
                        NoOneJsonTrafficStreamFixture.jsonSse(event.getBytes("UTF-8"), PSK, site, 1, null);
                    } else {
                        echoed = NoOneJsonTrafficStreamFixture.jsonSse(event.getBytes("UTF-8"), PSK, site, 3,
                                "json-servlet-duplex".getBytes(java.nio.charset.StandardCharsets.UTF_8));
                    }
                    consumed++;
                    split = text.indexOf("\n\n");
                }
                downstream.reset();
                downstream.write(text.getBytes("UTF-8"));
            }
            if (consumed < 2) {
                if (attempts++ >= 200) throw new AssertionError("JSON SSE 未返回回显帧");
                Thread.sleep(10);
            }
        }
        assertNotNull(echoed);
        assertTrue(adapter.equals(new Object[]{"uninstall_bridge"}));
        opening.join(2000);
        assertFalse(opening.isAlive());
    }

    @Test
    void generatedFilterStreamRequestsBypassUnaryMethodAndContentTypeShapeChecks() throws Exception {
        byte[] site = Nnep2TestVectors.defaultSiteBaseId(PSK);
        ShellConfig config = ShellConfig.builder().server("Tomcat").shellTool("NoOne").shellType(ShellType.FILTER)
                .targetJreVersion(52).jakarta(false).shrink(true).build();
        InjectorConfig injector = InjectorConfig.builder().shellClassName("test.stream.GatedFilter")
                .injectorClassName("test.stream.GatedFilterInjector").urlPattern("/*").build();
        NoOneConnectorToolConfig tool = new NoOneConnectorToolConfig();
        tool.setShellClassName("test.stream.GatedFilter");
        StringBuilder psk = new StringBuilder();
        for (byte value : PSK) psk.append(String.format("%02x", value));
        tool.setPskHex(psk.toString());
        tool.setSiteBaseIdHex(hex(site));
        tool.setRequestMethod("GET");
        tool.setRequestContentType("application/json");
        tool.setReqMatchRules(new String[]{"header", "X-Rule", "exact", "yes", "content_type", "", "exact", "application/json"});
        try (InputStream in = Main.class.getResourceAsStream("/META-INF/noone/NoOneConnector.class")) {
            assertNotNull(in);
        }
        MemShellResult result = Main.generateConnector(config, injector, tool);
        Class<?> type = new ClassLoader(NoOneServletStreamRegressionTest.class.getClassLoader()) {
            Class<?> define() { return defineClass("test.stream.GatedFilter", result.getShellBytes(), 0, result.getShellBytes().length); }
        }.define();
        Object adapter = type.getConstructor().newInstance();
        NoOneStreamBridgeFixture.stage(adapter, type, NoOneStreamBridgeFixture.SERVLET, PSK, site);
        Method matches = type.getDeclaredMethod("matchesTraffic", javax.servlet.http.HttpServletRequest.class);
        matches.setAccessible(true);

        // Stream request uses POST without application/json Content-Type, carrying the required X-Rule gate header.
        Request streamReq = request(
                Nnep2TestVectors.handshakeRequest(PSK, site, (int) (System.currentTimeMillis() / 1000L)));
        streamReq.getCoyoteRequest().getMimeHeaders().addValue("X-Rule").setString("yes");
        assertEquals(true, matches.invoke(adapter, streamReq));

        // Stream request missing the X-Rule gate header must still be rejected.
        Request ungatedStreamReq = request(
                Nnep2TestVectors.handshakeRequest(PSK, site, (int) (System.currentTimeMillis() / 1000L)));
        assertEquals(false, matches.invoke(adapter, ungatedStreamReq));

        // Regular POST without stream headers and without application/json must be rejected.
        Request plainPost = new Request(new org.apache.catalina.connector.Connector());
        org.apache.coyote.Request coyote = new org.apache.coyote.Request();
        coyote.method().setString("POST");
        coyote.getMimeHeaders().addValue("X-Rule").setString("yes");
        plainPost.setCoyoteRequest(coyote);
        assertEquals(false, matches.invoke(adapter, plainPost));
    }

    @Test
    void nettyRuleSpecializationProducesVerifiedOperandStack() throws Exception {
        Class<?> type = generate("SpringWebFlux", ShellType.NETTY_HANDLER, "test.stream.Netty");
        assertNotNull(type.getConstructor().newInstance());
        ClassNode node = new ClassNode();
        try (InputStream in = type.getResourceAsStream("/" + type.getName().replace('.', '/') + ".class")) {
            new ClassReader(in).accept(node, 0);
        }
        MethodNode matcher = node.methods.stream().filter(method -> method.name.equals("matchesNettyRequest")).findFirst().orElseThrow();
        for (var instruction : matcher.instructions) {
            if (!(instruction instanceof MethodInsnNode call)) continue;
            if (call.name.equals("matchesNettyRequestShape")) {
                assertInstanceOf(VarInsnNode.class, call.getPrevious());
                assertEquals(Opcodes.ALOAD, call.getPrevious().getOpcode());
                assertEquals(1, ((VarInsnNode) call.getPrevious()).var);
            }
            if (call.name.equals("matchNettyRule")) {
                var current = call.getPrevious();
                for (int i = 0; i < 4; i++) current = current.getPrevious();
                assertInstanceOf(VarInsnNode.class, current);
                assertEquals(1, ((VarInsnNode) current).var);
            }
        }
    }

    static byte[] record(byte[] frame) {
        return ByteBuffer.allocate(frame.length + 4).putInt(frame.length).put(frame).array();
    }

    static Request request(byte[] upgrade) {
        Request request = new Request(new org.apache.catalina.connector.Connector());
        org.apache.coyote.Request coyote = new org.apache.coyote.Request();
        coyote.method().setString("POST");
        if (upgrade != null) coyote.getMimeHeaders().addValue("X-NNEP-Upgrade").setString(
                Base64.getUrlEncoder().withoutPadding().encodeToString(upgrade));
        request.setCoyoteRequest(coyote);
        return request;
    }

    static java.util.List<byte[]> readSseFrames(java.io.ByteArrayOutputStream output) throws Exception {
        String text;
        synchronized (output) {
            text = output.toString("UTF-8");
        }
        java.util.List<byte[]> frames = new java.util.ArrayList<>();
        int start = 0;
        while (true) {
            int split = text.indexOf("\n\n", start);
            if (split < 0) break;
            String block = text.substring(start, split);
            if (block.startsWith("data: ")) {
                frames.add(Base64.getUrlDecoder().decode(block.substring(6)));
            }
            start = split + 2;
        }
        return frames;
    }

    static void setContent(Request request, byte[] content) {
        request.getCoyoteRequest().setContentLength(content.length);
        request.getCoyoteRequest().setInputBuffer(new org.apache.coyote.InputBuffer() {
            private int offset;

            @Override
            public int doRead(org.apache.tomcat.util.net.ApplicationBufferHandler handler) {
                if (offset >= content.length) return -1;
                ByteBuffer buffer = handler.getByteBuffer();
                buffer.clear();
                int count = Math.min(content.length - offset, buffer.remaining());
                buffer.put(content, offset, count);
                buffer.flip();
                offset += count;
                return count;
            }

            @Override
            public int available() {
                return content.length - offset;
            }
        });
    }

    static Response response(Request request) {
        Response response = new Response();
        response.setCoyoteResponse(new org.apache.coyote.Response());
        response.setRequest(request);
        request.getCoyoteRequest().setResponse(response.getCoyoteResponse());
        return response;
    }

    static final class ByteSink implements org.apache.coyote.OutputBuffer {
        private final java.io.ByteArrayOutputStream output;
        ByteSink(java.io.ByteArrayOutputStream output) { this.output = output; }
        public int doWrite(ByteBuffer chunk) {
            int size = chunk.remaining();
            byte[] bytes = new byte[size];
            chunk.get(bytes);
            output.write(bytes, 0, bytes.length);
            return size;
        }
        public long getBytesWritten() { return output.size(); }
    }

    static Class<?> generate(String server, String shellType, String className) throws Exception {
        return generate(server, shellType, className, NoOneConnectorSourceFixture.compileCurrentConnector());
    }

    static Class<?> generate(String server, String shellType, String className, byte[] connectorBytes) throws Exception {
        ShellConfig config = ShellConfig.builder().server(server).shellTool("NoOne").shellType(shellType)
                .targetJreVersion(52).jakarta(false).shrink(true).build();
        InjectorConfig injector = InjectorConfig.builder().shellClassName(className)
                .injectorClassName(className + "Injector").urlPattern("/*").build();
        NoOneConnectorToolConfig tool = new NoOneConnectorToolConfig();
        tool.setShellClassName(className);
        StringBuilder psk = new StringBuilder();
        for (byte value : PSK) psk.append(String.format("%02x", value));
        tool.setPskHex(psk.toString());
        tool.setSiteBaseIdHex(hex(Nnep2TestVectors.defaultSiteBaseId(PSK)));
        tool.setTrafficMode("header");
        tool.setTrafficName("X-Gate");
        tool.setTrafficValue("secret");
        tool.setRequestMethod("POST");
        tool.setReqMatchRules(new String[]{"header", "X-Rule", "exact", "yes"});
        MemShellResult result = Main.generateConnector(config, injector, tool);
        return new ClassLoader(NoOneServletStreamRegressionTest.class.getClassLoader()) {
            private final byte[] bytes = result.getShellBytes();

            Class<?> define() {
                return defineClass(className, bytes, 0, bytes.length);
            }

            @Override
            public InputStream getResourceAsStream(String name) {
                if (name.equals(className.replace('.', '/') + ".class")
                        || name.equals("/" + className.replace('.', '/') + ".class")) {
                    return new java.io.ByteArrayInputStream(bytes);
                }
                return super.getResourceAsStream(name);
            }
        }.define();
    }

    private static String hex(byte[] bytes) {
        StringBuilder out = new StringBuilder(bytes.length * 2);
        for (byte value : bytes) out.append(String.format("%02x", value));
        return out.toString();
    }

}
