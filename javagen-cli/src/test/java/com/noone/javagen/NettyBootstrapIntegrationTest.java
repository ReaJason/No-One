package com.noone.javagen;

import org.junit.jupiter.api.Test;
import org.springframework.boot.web.embedded.netty.NettyReactiveWebServerFactory;
import org.springframework.boot.web.server.WebServer;
import reactor.core.publisher.Mono;
import reactor.netty.DisposableServer;
import reactor.netty.http.client.HttpClient;

import java.lang.reflect.Field;
import java.nio.charset.StandardCharsets;
import java.util.Base64;

import static org.junit.jupiter.api.Assertions.assertArrayEquals;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertNull;


class NettyBootstrapIntegrationTest {
    @Test
    void generatedHandlerConsumesMatchedRequest() throws Exception {
        Generated generated = generate("test.webflux.DirectNettyHandler");
        Object handler = generated.shellType.getDeclaredConstructor().newInstance();
        io.netty.channel.embedded.EmbeddedChannel channel = new io.netty.channel.embedded.EmbeddedChannel(
                (io.netty.channel.ChannelHandler) handler);
        io.netty.handler.codec.http.DefaultFullHttpRequest empty = new io.netty.handler.codec.http.DefaultFullHttpRequest(
                io.netty.handler.codec.http.HttpVersion.HTTP_1_1, io.netty.handler.codec.http.HttpMethod.POST,
                "/business", io.netty.buffer.Unpooled.EMPTY_BUFFER);
        empty.headers().set("X-NoOne-Gate", "test-gate-token");
        empty.headers().set(io.netty.handler.codec.http.HttpHeaderNames.CONTENT_TYPE, "application/octet-stream");
        channel.writeInbound(empty);
        io.netty.handler.codec.http.FullHttpResponse response = awaitResponse(channel);
        assertEquals(400, response.status().code());
        response.release();
        assertNull(channel.readInbound());
    }

    @Test
    void generatedHandlerBootstrapsThroughActiveBootServer() throws Exception {
        Generated generated = generate("test.webflux.BootRegisteredNettyHandler");
        NettyReactiveWebServerFactory factory = new NettyReactiveWebServerFactory();
        factory.setPort(0);
        factory.setAddress(java.net.InetAddress.getLoopbackAddress());
        WebServer server = factory.getWebServer((request, response) -> response.writeWith(Mono.just(
                response.bufferFactory().wrap("business".getBytes(StandardCharsets.UTF_8)))));
        server.start();
        try {
            DisposableServer active = (DisposableServer) field(server, "disposableServer");
            assertEquals("business", get(active.port(), false));
            generated.injectorType.getDeclaredConstructor().newInstance();
            assertEquals("business", get(active.port(), false));
            byte[] ping = Nnep2TestVectors.handshakeRequest(generated.psk, generated.siteBaseId, now());
            Response challenge = exchange(active.port(), ping);
            assertEquals(200, challenge.status);
            assertArrayEquals(new byte[]{'N', 'N', 'B', 'S', 3, 1},
                    java.util.Arrays.copyOf(Nnep2TestVectors.decryptResponsePayload(
                            challenge.body, generated.psk, generated.siteBaseId), 6));

            java.io.InputStream connectorResource = Main.class.getResourceAsStream("/META-INF/noone/NoOneConnector.class");
            assertNotNull(connectorResource);
            byte[] connector = readBytes(connectorResource);
            String className = ClassNameRandomizer.sampleConnectorClassName();
            byte[] renamed = ClassNameRandomizer.renameClass(connector, className);
            byte[] compressed = gzip(renamed);
            byte[] metadata = className.getBytes(StandardCharsets.UTF_8);
            byte[] transferID = new byte[8];
            new java.security.SecureRandom().nextBytes(transferID);
            int chunkSize = Math.min(compressed.length, 16384);
            int chunks = (compressed.length + chunkSize - 1) / chunkSize;
            for (int index = 0; index < chunks; index++) {
                int offset = index * chunkSize;
                int length = Math.min(chunkSize, compressed.length - offset);
                java.nio.ByteBuffer plain = java.nio.ByteBuffer.allocate(56 + metadata.length + length);
                plain.put("NNBS".getBytes(StandardCharsets.US_ASCII));
                plain.put((byte) 3).put((byte) 1).put((byte) 1).put((byte) metadata.length);
                plain.put(transferID);
                plain.putShort((short) index).putShort((short) chunks).putInt(compressed.length);
                plain.put(java.security.MessageDigest.getInstance("SHA-256").digest(renamed));
                plain.put(metadata).put(compressed, offset, length);
                byte[] stage = Nnep2TestVectors.unaryRequest(generated.psk, generated.siteBaseId,
                        now(), 0x20, plain.array());
                Response staged = exchange(active.port(), stage);
                assertEquals(200, staged.status);
                assertArrayEquals(new byte[]{'N', 'N', 'B', 'S', 3, (byte) (index == chunks - 1 ? 1 : 0), 0, 0},
                        Nnep2TestVectors.decryptResponsePayload(staged.body, generated.psk, generated.siteBaseId));
            }
            Response handshakeResponse = exchange(active.port(), Nnep2TestVectors.handshakeRequest(
                    generated.psk, generated.siteBaseId, now()));
            assertEquals(200, handshakeResponse.status);
            java.util.Map<String, Object> handshake = Nnep2TestVectors.unpackResponse(
                    handshakeResponse.body, generated.psk, generated.siteBaseId);
            assertEquals("ok", handshake.get("status"));
            assertNotNull(handshake.get("runtime"));
            assertNotNull(handshake.get("capabilities"));
        } finally {
            server.stop();
        }
    }

    @Test
    @org.junit.jupiter.api.Timeout(20)
    void generatedHandlerReadsFragmentedBodyAndKeepAliveRequests() throws Exception {
        Generated generated = generate("test.webflux.FragmentedKeepAliveNettyHandler");
        NettyReactiveWebServerFactory factory = new NettyReactiveWebServerFactory();
        factory.setPort(0);
        factory.setAddress(java.net.InetAddress.getLoopbackAddress());
        WebServer server = factory.getWebServer((request, response) -> response.writeWith(Mono.just(
                response.bufferFactory().wrap("business".getBytes(StandardCharsets.UTF_8)))));
        server.start();
        try {
            DisposableServer active = (DisposableServer) field(server, "disposableServer");
            generated.injectorType.getDeclaredConstructor().newInstance();
            try (java.net.Socket socket = new java.net.Socket()) {
                socket.connect(new java.net.InetSocketAddress("127.0.0.1", active.port()), 3000);
                socket.setSoTimeout(3000);
                byte[] request = rawRequest(new byte[18 * 1024]);
                writeFragmented(socket, request);
                assertEquals(403, readSocketResponse(socket).status);
                socket.getOutputStream().write(request);
                socket.getOutputStream().flush();
                assertEquals(403, readSocketResponse(socket).status);
            }
        } finally {
            server.stop();
        }
    }

    private static byte[] rawRequest(byte[] body) throws Exception {
        String headers = "POST /business HTTP/1.1\r\nHost: 127.0.0.1\r\n"
                + "X-NoOne-Gate: test-gate-token\r\nContent-Type: application/octet-stream\r\n"
                + "Content-Length: " + body.length + "\r\nConnection: keep-alive\r\n\r\n";
        java.io.ByteArrayOutputStream request = new java.io.ByteArrayOutputStream();
        request.write(headers.getBytes(StandardCharsets.ISO_8859_1));
        request.write(body);
        return request.toByteArray();
    }

    private static void writeFragmented(java.net.Socket socket, byte[] request) throws Exception {
        int headerLength = 0;
        for (int index = 0; index + 3 < request.length; index++) {
            if (request[index] == '\r' && request[index + 1] == '\n'
                    && request[index + 2] == '\r' && request[index + 3] == '\n') {
                headerLength = index + 4;
                break;
            }
        }
        socket.getOutputStream().write(request, 0, headerLength);
        socket.getOutputStream().flush();
        Thread.sleep(50);
        int offset = headerLength;
        int[] fragments = new int[]{1, 23, 4096, 137, 8192};
        for (int fragment : fragments) {
            if (offset >= request.length) break;
            int length = Math.min(fragment, request.length - offset);
            socket.getOutputStream().write(request, offset, length);
            socket.getOutputStream().flush();
            offset += length;
            Thread.sleep(20);
        }
        if (offset < request.length) socket.getOutputStream().write(request, offset, request.length - offset);
        socket.getOutputStream().flush();
    }

    private static Response readSocketResponse(java.net.Socket socket) throws Exception {
        String statusLine = readSocketLine(socket.getInputStream());
        String[] parts = statusLine.split(" ", 3);
        assertEquals(3, parts.length, statusLine);
        int contentLength = 0;
        for (String line = readSocketLine(socket.getInputStream()); !line.isEmpty();
             line = readSocketLine(socket.getInputStream())) {
            if (line.toLowerCase(java.util.Locale.ROOT).startsWith("content-length:")) {
                contentLength = Integer.parseInt(line.substring(line.indexOf(':') + 1).trim());
            }
        }
        byte[] body = socket.getInputStream().readNBytes(contentLength);
        assertEquals(contentLength, body.length);
        return new Response(Integer.parseInt(parts[1]), body);
    }

    private static String readSocketLine(java.io.InputStream input) throws Exception {
        java.io.ByteArrayOutputStream line = new java.io.ByteArrayOutputStream();
        int previous = -1;
        while (true) {
            int current = input.read();
            if (current < 0) throw new java.io.EOFException("unexpected EOF");
            if (previous == '\r' && current == '\n') {
                byte[] bytes = line.toByteArray();
                return new String(bytes, 0, bytes.length - 1, StandardCharsets.ISO_8859_1);
            }
            line.write(current);
            previous = current;
        }
    }

    private static Generated generate(String className) throws Exception {
        CliRequest request = new CliRequest();
        request.schemaVersion = "noone.javagen.v1";
        request.container = "spring_webflux";
        request.component = "spring_webflux_netty_handler";
        request.targetJdk = 8;
        request.packer = "class";
        request.className = className;
        request.urlPattern = "/*";
        request.pskHex = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef";
        request.trafficMatch = new CliRequest.TrafficMatch();
        request.trafficMatch.mode = "header";
        request.trafficMatch.name = "X-NoOne-Gate";
        request.trafficMatch.value = "test-gate-token";
        request.trafficProfile = new CliRequest.TrafficProfile();
        request.trafficProfile.id = "nnep-http-raw-v1";
        request.trafficProfile.hash = request.pskHex;
        request.trafficProfile.request = new CliRequest.RequestSpec();
        request.trafficProfile.request.method = "POST";
        request.trafficProfile.request.contentType = "application/octet-stream";
        request.trafficProfile.request.encoding = "raw";
        request.trafficProfile.request.carrier = new CliRequest.Carrier();
        request.trafficProfile.request.carrier.type = "raw_body";
        request.trafficProfile.response = new CliRequest.ResponseSpec();
        request.trafficProfile.response.statusCode = 200;
        request.trafficProfile.response.contentType = "application/octet-stream";
        request.trafficProfile.response.encoding = "raw";
        request.trafficProfile.response.carrier = new CliRequest.Carrier();
        request.trafficProfile.response.carrier.type = "raw_body";
        byte[] injectorBytes = Base64.getDecoder().decode(Main.generate(request).artifacts.get(0).content);
        ClassLoader injectorLoader = new ClassLoader(NettyBootstrapIntegrationTest.class.getClassLoader()) { };
        Class<?> injectorType = new ClassLoader(injectorLoader) {
            Class<?> define() {
                return defineClass(null, injectorBytes, 0, injectorBytes.length);
            }
        }.define();
        Object injector = allocate(injectorType);
        byte[] shellBytes = com.reajason.javaweb.utils.CommonUtil.gzipDecompress(Base64.getDecoder().decode(
                (String) injectorType.getMethod("getBase64String").invoke(injector)));
        Class<?> shellType = new ClassLoader(NettyBootstrapIntegrationTest.class.getClassLoader()) {
            Class<?> define() {
                return defineClass(null, shellBytes, 0, shellBytes.length);
            }
        }.define();
        byte[] psk = new byte[request.pskHex.length() / 2];
        for (int index = 0; index < psk.length; index++) {
            psk[index] = (byte) Integer.parseInt(request.pskHex.substring(index * 2, index * 2 + 2), 16);
        }
        return new Generated(injectorType, shellType, psk, Nnep2TestVectors.defaultSiteBaseId(psk));
    }

    private static Response exchange(int port, byte[] wire) {
        return HttpClient.newConnection().host("127.0.0.1").port(port)
                .headers(headers -> {
                    headers.set("X-NoOne-Gate", "test-gate-token");
                    headers.set(io.netty.handler.codec.http.HttpHeaderNames.CONTENT_TYPE,
                            "application/octet-stream");
                })
                .post().uri("/business")
                .send(Mono.just(io.netty.buffer.Unpooled.wrappedBuffer(wire)))
                .responseSingle((response, body) -> body.asByteArray().map(bytes ->
                        new Response(response.status().code(), bytes)))
                .block();
    }

    private static String get(int port, boolean gated) {
        return HttpClient.newConnection().host("127.0.0.1").port(port)
                .headers(headers -> {
                    if (gated) headers.set("X-NoOne-Gate", "test-gate-token");
                })
                .get().uri("/business").responseContent().aggregate().asString().block();
    }

    private static io.netty.handler.codec.http.FullHttpResponse awaitResponse(
            io.netty.channel.embedded.EmbeddedChannel channel) throws Exception {
        for (int attempt = 0; attempt < 100; attempt++) {
            Thread.sleep(20);
            channel.runPendingTasks();
            io.netty.handler.codec.http.FullHttpResponse response = channel.readOutbound();
            if (response != null) return response;
        }
        throw new AssertionError("missing Netty response");
    }

    private static Object allocate(Class<?> type) throws Exception {
        Class<?> unsafeType = Class.forName("sun.misc.Unsafe");
        Field instance = unsafeType.getDeclaredField("theUnsafe");
        instance.setAccessible(true);
        return unsafeType.getMethod("allocateInstance", Class.class).invoke(instance.get(null), type);
    }

    private static Object field(Object target, String name) throws Exception {
        for (Class<?> type = target.getClass(); type != null; type = type.getSuperclass()) {
            try {
                Field field = type.getDeclaredField(name);
                field.setAccessible(true);
                return field.get(target);
            } catch (NoSuchFieldException ignored) {
            }
        }
        throw new NoSuchFieldException(name);
    }

    private static byte[] readBytes(java.io.InputStream input) throws Exception {
        java.io.ByteArrayOutputStream output = new java.io.ByteArrayOutputStream();
        try {
            byte[] buffer = new byte[8192];
            int count;
            while ((count = input.read(buffer)) >= 0) output.write(buffer, 0, count);
            return output.toByteArray();
        } finally {
            input.close();
        }
    }

    private static byte[] gzip(byte[] raw) throws Exception {
        java.io.ByteArrayOutputStream bytes = new java.io.ByteArrayOutputStream();
        java.util.zip.GZIPOutputStream output = new java.util.zip.GZIPOutputStream(bytes);
        output.write(raw);
        output.close();
        return bytes.toByteArray();
    }

    private static int now() {
        return (int) (System.currentTimeMillis() / 1000L);
    }

    private static final class Generated {
        final Class<?> injectorType;
        final Class<?> shellType;
        final byte[] psk;
        final byte[] siteBaseId;

        Generated(Class<?> injectorType, Class<?> shellType, byte[] psk, byte[] siteBaseId) {
            this.injectorType = injectorType;
            this.shellType = shellType;
            this.psk = psk;
            this.siteBaseId = siteBaseId;
        }
    }

    private static final class Response {
        final int status;
        final byte[] body;

        Response(int status, byte[] body) {
            this.status = status;
            this.body = body;
        }
    }
}
