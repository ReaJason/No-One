package com.noone.javagen.adapter;

import com.noone.javagen.Nnep2TestVectors;
import com.reajason.javaweb.memshell.ShellType;
import io.netty.bootstrap.ServerBootstrap;
import io.netty.channel.Channel;
import io.netty.channel.ChannelHandler;
import io.netty.channel.ChannelInitializer;
import io.netty.channel.EventLoopGroup;
import io.netty.channel.nio.NioEventLoopGroup;
import io.netty.channel.socket.SocketChannel;
import io.netty.channel.socket.nio.NioServerSocketChannel;
import io.netty.handler.codec.http.HttpObjectAggregator;
import io.netty.handler.codec.http.HttpServerCodec;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.Timeout;
import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.ValueSource;

import java.io.IOException;
import java.io.InputStream;
import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.net.http.WebSocket;
import java.nio.ByteBuffer;
import java.nio.charset.StandardCharsets;
import java.util.Base64;
import java.util.concurrent.BlockingQueue;
import java.util.concurrent.CompletionStage;
import java.util.concurrent.LinkedBlockingQueue;
import java.util.concurrent.TimeUnit;

import static org.junit.jupiter.api.Assertions.assertArrayEquals;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertSame;
import static org.junit.jupiter.api.Assertions.assertTrue;

class NoOneNettyStreamRegressionTest {
    private static final byte[] PSK = new byte[32];
    private static final byte[] SITE_BASE_ID;

    static {
        for (int i = 0; i < PSK.length; i++) PSK[i] = (byte) i;
        try {
            SITE_BASE_ID = Nnep2TestVectors.defaultSiteBaseId(PSK);
        } catch (Exception error) {
            throw new ExceptionInInitializerError(error);
        }
    }

    @Test
    void generatedNettySharesBridgeLifecycleAcrossAdapters() throws Exception {
        Class<?> type = NoOneServletStreamRegressionTest.generate(
                "SpringWebFlux", ShellType.NETTY_HANDLER, "test.netty.BridgeLifecycle");
        Object first = type.getConstructor().newInstance();
        Object second = type.getConstructor().newInstance();
        NoOneStreamBridgeFixture.stage(first, type, NoOneStreamBridgeFixture.NETTY, PSK, SITE_BASE_ID);
        Object bridge = NoOneStreamBridgeFixture.bridgeInstance(type, first);
        assertNotNull(bridge);
        assertSame(bridge, NoOneStreamBridgeFixture.bridgeInstance(type, second));
        NoOneStreamBridgeFixture.stage(second, type, NoOneStreamBridgeFixture.NETTY, PSK, SITE_BASE_ID);
        assertSame(bridge, NoOneStreamBridgeFixture.bridgeInstance(type, second));
        assertTrue(first.equals(new Object[]{"uninstall_bridge"}));
        assertEquals(null, NoOneStreamBridgeFixture.bridgeInstance(type, second));
        NoOneStreamBridgeFixture.unstage(first, type, PSK, SITE_BASE_ID);
        NoOneStreamBridgeFixture.stage(second, type, NoOneStreamBridgeFixture.NETTY, PSK, SITE_BASE_ID);
        assertNotNull(NoOneStreamBridgeFixture.bridgeInstance(type, first));
    }

    @Test
    @Timeout(20)
    void generatedNettyWebSocketFeedsRealConnectorMux() throws Exception {
        Class<?> type = NoOneServletStreamRegressionTest.generate(
                "SpringWebFlux", ShellType.NETTY_HANDLER, "test.netty.WebSocketStream");
        assertTrue(NoOneAdapterBase.class != type);
        assertFalse(java.lang.reflect.InvocationHandler.class.isAssignableFrom(type));
        EventLoopGroup group = new NioEventLoopGroup(2);
        Channel server = startManualReadServer(type, group);
        try {
            assertWebSocketMux(port(server), "netty-websocket");
        } finally {
            stopServer(server, group);
        }
    }

    @Test
    @Timeout(20)
    void generatedNettyWebSocketFeedsMuxThroughReactorNettyPipeline() throws Exception {
        Class<?> type = NoOneServletStreamRegressionTest.generate(
                "SpringWebFlux", ShellType.NETTY_HANDLER, "test.netty.ReactorWebSocketStream");
        Object adapter = type.getConstructor().newInstance();
        NoOneStreamBridgeFixture.stage(adapter, type, NoOneStreamBridgeFixture.NETTY, PSK, SITE_BASE_ID);
        reactor.netty.DisposableServer server = reactor.netty.http.server.HttpServer.create()
                .host("127.0.0.1").port(0)
                .doOnChannelInit((observer, channel, address) -> channel.pipeline().addBefore(
                        "reactor.left.httpTrafficHandler", "noOneTest", (ChannelHandler) adapter))
                .handle((request, response) -> response.sendString(reactor.core.publisher.Mono.just("business")))
                .bindNow();
        try {
            assertWebSocketMux(server.port(), "reactor-netty-websocket");
        } finally {
            server.disposeNow();
        }
    }

    private static void assertWebSocketMux(int port, String payload) throws Exception {
        BlockingQueue<byte[]> frames = new LinkedBlockingQueue<>();
        java.util.concurrent.CompletableFuture<WebSocket> closed = new java.util.concurrent.CompletableFuture<>();
        WebSocket.Listener listener = new WebSocket.Listener() {
            @Override
            public void onOpen(WebSocket webSocket) {
                webSocket.request(1);
            }

            @Override
            public CompletionStage<?> onBinary(WebSocket webSocket, ByteBuffer data, boolean last) {
                byte[] bytes = new byte[data.remaining()];
                data.get(bytes);
                frames.add(bytes);
                webSocket.request(1);
                return null;
            }

            @Override
            public CompletionStage<?> onClose(WebSocket webSocket, int statusCode, String reason) {
                closed.complete(webSocket);
                return null;
            }
        };
        String upgrade = Base64.getUrlEncoder().withoutPadding().encodeToString(
                Nnep2TestVectors.handshakeRequest(PSK, SITE_BASE_ID,
                        (int) (System.currentTimeMillis() / 1000L)));
        WebSocket webSocket = gated(HttpClient.newHttpClient().newWebSocketBuilder()
                        .header("X-NNEP-Upgrade", upgrade))
                .buildAsync(URI.create("ws://127.0.0.1:" + port + "/"), listener)
                .get(3, TimeUnit.SECONDS);
        try {
            byte[] open = Nnep2TestVectors.streamRequest(PSK, SITE_BASE_ID,
                    new byte[]{9, 8, 7, 6}, 1, 2, 0, 1, Nnep2TestVectors.echoOpenPayload());
            byte[] data = Nnep2TestVectors.streamRequest(PSK, SITE_BASE_ID,
                    new byte[]{9, 8, 7, 6}, 2, 3, 2, 1, payload.getBytes(StandardCharsets.UTF_8));
            webSocket.sendBinary(ByteBuffer.wrap(open), true).join();
            webSocket.sendBinary(ByteBuffer.wrap(data), true).join();
            byte[] handshake = frames.poll(3, TimeUnit.SECONDS);
            assertNotNull(handshake, "Netty WebSocket 未返回 mux_open 握手");
            assertEquals(1, handshake[2] & 15);
            byte[] response = frames.poll(3, TimeUnit.SECONDS);
            assertNotNull(response, "Netty WebSocket 未返回 DATA 回显");
            assertEquals(3, response[2] & 15);
            assertTrue((response[3] & 1) != 0);
            assertArrayEquals(payload.getBytes(StandardCharsets.UTF_8),
                    Nnep2TestVectors.decryptResponsePayload(response, PSK, SITE_BASE_ID));
        } finally {
            if (!closed.isDone()) {
                try {
                    webSocket.sendClose(WebSocket.NORMAL_CLOSURE, "done").join();
                } catch (java.util.concurrent.CompletionException error) {
                    if (!(error.getCause() instanceof IOException)) throw error;
                }
            }
        }
    }

    @Test
    @Timeout(20)
    void generatedNettyHttpDuplexAcceptsUploadOnAnotherConnection() throws Exception {
        Class<?> type = NoOneServletStreamRegressionTest.generate(
                "SpringWebFlux", ShellType.NETTY_HANDLER, "test.netty.HttpDuplexStream");
        EventLoopGroup group = new NioEventLoopGroup(2);
        Channel server = startServer(type, group);
        try {
            String channelId = "00112233445566778899aabbccddeeff";
            byte[] downBody = Nnep2TestVectors.duplexRequest(PSK, SITE_BASE_ID,
                    (int) (System.currentTimeMillis() / 1000L), "duplex_down", channelId, null);
            java.net.Socket down = new java.net.Socket();
            down.connect(new java.net.InetSocketAddress("127.0.0.1", port(server)), 3000);
            down.setSoTimeout(3000);
            String requestText = "POST / HTTP/1.1\r\nHost: 127.0.0.1\r\nX-Gate: secret\r\nX-Rule: yes\r\n"
                    + "Content-Length: " + downBody.length + "\r\nConnection: close\r\n\r\n";
            down.getOutputStream().write(requestText.getBytes(StandardCharsets.ISO_8859_1));
            down.getOutputStream().write(downBody);
            down.getOutputStream().flush();
            try {
                String status = readHttpLine(down.getInputStream());
                assertTrue(status.startsWith("HTTP/1.1 200"), status);
                java.util.Map<String, String> downHeaders = new java.util.HashMap<>();
                NoOneJsonTrafficStreamFixture.readHttpHeaders(down.getInputStream(), downHeaders);
                assertEquals("text/event-stream", downHeaders.get("content-type"));
                assertEquals(null, downHeaders.get("x-nnep-channel"));
                byte[] handshake = decodeSseChunk(readChunk(down.getInputStream()));
                assertEquals(1, handshake[2] & 15);

                HttpClient upClient = HttpClient.newBuilder().version(HttpClient.Version.HTTP_1_1).build();
                byte[] open = Nnep2TestVectors.streamRequest(PSK, SITE_BASE_ID,
                        new byte[]{9, 8, 7, 6}, 1, 2, 0, 1, Nnep2TestVectors.echoOpenPayload());
                HttpResponse<byte[]> openAck = upload(upClient, server, channelId, open);
                assertEquals(200, openAck.statusCode());
                assertEquals(0x41, openAck.body()[3] & 255);
                assertEquals("ok", Nnep2TestVectors.unpackResponse(openAck.body(), PSK, SITE_BASE_ID).get("status"));
                byte[] data = Nnep2TestVectors.streamRequest(PSK, SITE_BASE_ID,
                        new byte[]{9, 8, 7, 6}, 2, 3, 2, 1,
                        "netty-duplex".getBytes(StandardCharsets.UTF_8));
                HttpResponse<byte[]> dataAck = upload(upClient, server, channelId, data);
                assertEquals(200, dataAck.statusCode());
                assertEquals(0x41, dataAck.body()[3] & 255);

                byte[] response = decodeSseChunk(readChunk(down.getInputStream()));
                assertEquals(3, response[2] & 15);
                assertTrue((response[3] & 1) != 0);
                assertArrayEquals("netty-duplex".getBytes(StandardCharsets.UTF_8),
                        Nnep2TestVectors.decryptResponsePayload(response, PSK, SITE_BASE_ID));
            } finally {
                down.close();
            }
        } finally {
            stopServer(server, group);
        }
    }

    @Test
    @Timeout(20)
    void generatedNettyInBandDuplexUsesJsonSseAndEncryptedAck() throws Exception {
        Class<?> type = NoOneJsonTrafficStreamFixture.generate("SpringWebFlux", ShellType.NETTY_HANDLER,
                "test.duplex.JsonNetty", PSK);
        EventLoopGroup group = new NioEventLoopGroup(2);
        Channel server = startServer(type, group);
        String channelId = "00112233445566778899aabbccddeeff";
        java.net.Socket down = new java.net.Socket();
        try {
            down.connect(new java.net.InetSocketAddress("127.0.0.1", port(server)), 3000);
            down.setSoTimeout(3000);
            byte[] body = NoOneJsonTrafficStreamFixture.jsonRequest(Nnep2TestVectors.duplexRequest(PSK, SITE_BASE_ID,
                    (int) (System.currentTimeMillis() / 1000L), "duplex_down", channelId, null));
            String headers = "POST / HTTP/1.1\r\nHost: 127.0.0.1\r\nX-Gate: secret\r\nContent-Type: application/json\r\n"
                    + "Content-Length: " + body.length + "\r\nConnection: close\r\n\r\n";
            down.getOutputStream().write(headers.getBytes(StandardCharsets.ISO_8859_1));
            down.getOutputStream().write(body);
            down.getOutputStream().flush();
            assertTrue(readHttpLine(down.getInputStream()).startsWith("HTTP/1.1 202"));
            java.util.Map<String, String> responseHeaders = new java.util.HashMap<>();
            NoOneJsonTrafficStreamFixture.readHttpHeaders(down.getInputStream(), responseHeaders);
            assertEquals("text/event-stream", responseHeaders.get("content-type"));
            assertEquals("kept", responseHeaders.get("x-profile"));
            assertEquals("no-store, no-transform", responseHeaders.get("cache-control"));
            assertEquals(null, responseHeaders.get("x-nnep-channel"));
            NoOneJsonTrafficStreamFixture.jsonSse(NoOneJsonTrafficStreamFixture.readChunk(down.getInputStream()),
                    PSK, SITE_BASE_ID, 1, null);

            byte[] open = Nnep2TestVectors.streamRequest(PSK, SITE_BASE_ID, new byte[]{9, 8, 7, 6}, 1, 2, 0, 1,
                    Nnep2TestVectors.echoOpenPayload());
            byte[] data = Nnep2TestVectors.streamRequest(PSK, SITE_BASE_ID, new byte[]{9, 8, 7, 6}, 2, 3, 2, 1,
                    "json-netty-duplex".getBytes(StandardCharsets.UTF_8));
            byte[] upload = NoOneJsonTrafficStreamFixture.jsonRequest(Nnep2TestVectors.duplexRequest(PSK, SITE_BASE_ID,
                    (int) (System.currentTimeMillis() / 1000L), "duplex_up", channelId, java.util.Arrays.asList(open, data)));
            java.net.Socket uploadSocket = new java.net.Socket("127.0.0.1", port(server));
            uploadSocket.setSoTimeout(3000);
            String uploadHeaders = "POST / HTTP/1.1\r\nHost: 127.0.0.1\r\nX-Gate: secret\r\nContent-Type: application/json\r\n"
                    + "Content-Length: " + upload.length + "\r\nConnection: close\r\n\r\n";
            uploadSocket.getOutputStream().write(uploadHeaders.getBytes(StandardCharsets.ISO_8859_1));
            uploadSocket.getOutputStream().write(upload);
            uploadSocket.getOutputStream().flush();
            String uploadStatus = readHttpLine(uploadSocket.getInputStream());
            java.util.Map<String, String> uploadResponseHeaders = new java.util.HashMap<>();
            NoOneJsonTrafficStreamFixture.readHttpHeaders(uploadSocket.getInputStream(), uploadResponseHeaders);
            int uploadLength = Integer.parseInt(uploadResponseHeaders.getOrDefault("content-length", "0"));
            byte[] uploadResponseBody = uploadSocket.getInputStream().readNBytes(uploadLength);
            uploadSocket.close();
            assertTrue(uploadStatus.startsWith("HTTP/1.1 202"), uploadStatus);
            assertEquals("application/octet-stream", uploadResponseHeaders.get("content-type"));
            assertEquals("no-store", uploadResponseHeaders.get("cache-control"));
            assertEquals("kept", uploadResponseHeaders.get("x-profile"));
            byte[] ack = NoOneJsonTrafficStreamFixture.jsonResponse(uploadResponseBody);
            assertEquals(0x41, ack[3] & 255);
            assertEquals("ok", Nnep2TestVectors.unpackResponse(ack, PSK, SITE_BASE_ID).get("status"));
            NoOneJsonTrafficStreamFixture.jsonSse(NoOneJsonTrafficStreamFixture.readChunk(down.getInputStream()),
                    PSK, SITE_BASE_ID, 3, "json-netty-duplex".getBytes(StandardCharsets.UTF_8));
        } finally {
            down.close();
            stopServer(server, group);
        }
    }

    @Test
    @Timeout(20)
    void generatedNettyGrpcUsesFiveByteRecords() throws Exception {
        Class<?> type = NoOneServletStreamRegressionTest.generate(
                "SpringWebFlux", ShellType.NETTY_HANDLER, "test.netty.GrpcStream");
        EventLoopGroup group = new NioEventLoopGroup(2);
        Channel server = startServer(type, group);
        try {
            String upgrade = Base64.getUrlEncoder().withoutPadding().encodeToString(
                    Nnep2TestVectors.handshakeRequest(PSK, SITE_BASE_ID,
                            (int) (System.currentTimeMillis() / 1000L)));
            byte[] open = Nnep2TestVectors.streamRequest(PSK, SITE_BASE_ID,
                    new byte[]{9, 8, 7, 6}, 1, 2, 0, 1, Nnep2TestVectors.echoOpenPayload());
            byte[] data = Nnep2TestVectors.streamRequest(PSK, SITE_BASE_ID,
                    new byte[]{9, 8, 7, 6}, 2, 3, 2, 1,
                    "netty-grpc".getBytes(StandardCharsets.UTF_8));
            byte[] openRecord = grpcRecord(open);
            byte[] dataRecord = grpcRecord(data);
            byte[] requestBody = ByteBuffer.allocate(openRecord.length + dataRecord.length)
                    .put(openRecord).put(dataRecord).array();
            java.net.Socket socket = new java.net.Socket();
            socket.connect(new java.net.InetSocketAddress("127.0.0.1", port(server)), 3000);
            socket.setSoTimeout(3000);
            try {
                String requestHeaders = "POST / HTTP/1.1\r\nHost: 127.0.0.1\r\nX-Gate: secret\r\nX-Rule: yes\r\n"
                        + "X-NNEP-Upgrade: " + upgrade + "\r\nContent-Type: application/grpc+nnep\r\n"
                        + "Content-Length: " + requestBody.length + "\r\nConnection: close\r\n\r\n";
                socket.getOutputStream().write(requestHeaders.getBytes(StandardCharsets.ISO_8859_1));
                socket.getOutputStream().write(requestBody);
                socket.getOutputStream().flush();
                String status = readHttpLine(socket.getInputStream());
                assertTrue(status.startsWith("HTTP/1.1 200"), status);
                for (String line = readHttpLine(socket.getInputStream()); !line.isEmpty();
                     line = readHttpLine(socket.getInputStream())) { }
                byte[] handshake = readGrpcRecord(ByteBuffer.wrap(readChunk(socket.getInputStream())));
                assertEquals(1, handshake[2] & 15);
                byte[] response = readGrpcRecord(ByteBuffer.wrap(readChunk(socket.getInputStream())));
                assertEquals(3, response[2] & 15);
                assertTrue((response[3] & 1) != 0);
                assertArrayEquals("netty-grpc".getBytes(StandardCharsets.UTF_8),
                        Nnep2TestVectors.decryptResponsePayload(response, PSK, SITE_BASE_ID));
                byte[] close = readGrpcRecord(ByteBuffer.wrap(readChunk(socket.getInputStream())));
                assertEquals(5, close[2] & 15);
                assertEquals("0", readHttpLine(socket.getInputStream()));
                assertEquals("grpc-status: 0", readHttpLine(socket.getInputStream()));
                assertEquals("", readHttpLine(socket.getInputStream()));
            } finally {
                socket.close();
            }
        } finally {
            stopServer(server, group);
        }
    }

    @ParameterizedTest
    @ValueSource(booleans = {false, true})
    @Timeout(20)
    void generatedNettyHttp2GrpcHandlesSplitInputAndTrailers(boolean grpcWeb) throws Exception {
        Class<?> type = NoOneServletStreamRegressionTest.generate(
                "SpringWebFlux", ShellType.NETTY_HANDLER, "test.netty.Http2Grpc" + (grpcWeb ? "Web" : "Native"));
        EventLoopGroup group = new NioEventLoopGroup(2);
        Channel server = startHttp2Server(type, group);
        try {
            String upgrade = Base64.getUrlEncoder().withoutPadding().encodeToString(
                    Nnep2TestVectors.handshakeRequest(PSK, SITE_BASE_ID,
                            (int) (System.currentTimeMillis() / 1000L)));
            byte[] open = Nnep2TestVectors.streamRequest(PSK, SITE_BASE_ID,
                    new byte[]{9, 8, 7, 6}, 1, 2, 0, 1, Nnep2TestVectors.echoOpenPayload());
            byte[] payload = (grpcWeb ? "netty-h2-grpc-web" : "netty-h2-grpc").getBytes(StandardCharsets.UTF_8);
            byte[] data = Nnep2TestVectors.streamRequest(PSK, SITE_BASE_ID,
                    new byte[]{9, 8, 7, 6}, 2, 3, 2, 1, payload);
            byte[] requestBody = ByteBuffer.allocate(open.length + data.length + 10)
                    .put(grpcRecord(open)).put(grpcRecord(data)).array();
            byte[][] chunks = new byte[][]{
                    java.util.Arrays.copyOfRange(requestBody, 0, 2),
                    java.util.Arrays.copyOfRange(requestBody, 2, 13),
                    java.util.Arrays.copyOfRange(requestBody, 13, requestBody.length)};
            reactor.core.publisher.Flux<io.netty.buffer.ByteBuf> body = reactor.core.publisher.Flux.range(0, chunks.length)
                    .concatMap(index -> reactor.core.publisher.Mono.delay(java.time.Duration.ofMillis(30))
                            .thenReturn(io.netty.buffer.Unpooled.wrappedBuffer(chunks[index])));
            reactor.netty.http.client.HttpClient client = reactor.netty.http.client.HttpClient.create()
                    .baseUrl("http://127.0.0.1:" + port(server))
                    .protocol(reactor.netty.http.HttpProtocol.H2C)
                    .headers(headers -> {
                        headers.set("X-Gate", "secret");
                        headers.set("X-Rule", "yes");
                        headers.set("X-NNEP-Upgrade", upgrade);
                        headers.set("Content-Type", grpcWeb ? "application/grpc-web+nnep" : "application/grpc+nnep");
                    });
            Http2Exchange exchange = client.post().uri("/").send(body).responseSingle((response, bytes) ->
                    reactor.core.publisher.Mono.zip(bytes.asByteArray(), response.trailerHeaders()
                                    .defaultIfEmpty(new io.netty.handler.codec.http.DefaultHttpHeaders()))
                            .map(values -> new Http2Exchange(response.status().code(), values.getT1(), values.getT2())))
                    .block(java.time.Duration.ofSeconds(5));
            assertNotNull(exchange);
            assertEquals(200, exchange.status);
            java.util.List<GrpcWireRecord> records = readGrpcRecords(exchange.body);
            assertEquals(grpcWeb ? 4 : 3, records.size());
            assertEquals(1, records.get(0).payload[2] & 15);
            assertEquals(3, records.get(1).payload[2] & 15);
            assertArrayEquals(payload, Nnep2TestVectors.decryptResponsePayload(records.get(1).payload, PSK, SITE_BASE_ID));
            assertEquals(5, records.get(2).payload[2] & 15);
            if (grpcWeb) {
                assertEquals(0x80, records.get(3).flag);
                assertArrayEquals("grpc-status: 0\r\n\r\n".getBytes(StandardCharsets.US_ASCII), records.get(3).payload);
            } else assertEquals("0", exchange.trailers.get("grpc-status"));

            for (byte[] invalidBody : new byte[][]{new byte[]{0, 0, 0, 0, 1}, new byte[]{0, 0}}) {
                String invalidUpgrade = Base64.getUrlEncoder().withoutPadding().encodeToString(
                        Nnep2TestVectors.handshakeRequest(PSK, SITE_BASE_ID,
                                (int) (System.currentTimeMillis() / 1000L)));
                Http2Exchange invalidExchange = reactor.netty.http.client.HttpClient.create()
                        .baseUrl("http://127.0.0.1:" + port(server))
                        .protocol(reactor.netty.http.HttpProtocol.H2C)
                        .headers(headers -> {
                            headers.set("X-Gate", "secret");
                            headers.set("X-Rule", "yes");
                            headers.set("X-NNEP-Upgrade", invalidUpgrade);
                            headers.set("Content-Type", grpcWeb ? "application/grpc-web+nnep" : "application/grpc+nnep");
                        })
                        .post().uri("/")
                        .send(reactor.core.publisher.Mono.just(io.netty.buffer.Unpooled.wrappedBuffer(invalidBody)))
                        .responseSingle((response, bytes) ->
                                reactor.core.publisher.Mono.zip(bytes.asByteArray(), response.trailerHeaders()
                                                .defaultIfEmpty(new io.netty.handler.codec.http.DefaultHttpHeaders()))
                                        .map(values -> new Http2Exchange(response.status().code(), values.getT1(), values.getT2())))
                        .block(java.time.Duration.ofSeconds(5));
                assertNotNull(invalidExchange);
                assertEquals(200, invalidExchange.status);
                java.util.List<GrpcWireRecord> invalidRecords = readGrpcRecords(invalidExchange.body);
                if (grpcWeb) {
                    assertEquals(2, invalidRecords.size());
                    assertEquals(1, invalidRecords.get(0).payload[2] & 15);
                    assertEquals(0x80, invalidRecords.get(1).flag);
                    assertArrayEquals("grpc-status: 3\r\n\r\n".getBytes(StandardCharsets.US_ASCII), invalidRecords.get(1).payload);
                } else {
                    assertEquals(1, invalidRecords.size());
                    assertEquals(1, invalidRecords.get(0).payload[2] & 15);
                    assertEquals("3", invalidExchange.trailers.get("grpc-status"));
                }
            }
        } finally {
            stopServer(server, group);
        }
    }

    private static HttpResponse<byte[]> upload(HttpClient client, Channel server,
                                               String channelId, byte[] frame) throws Exception {
        byte[] wire = Nnep2TestVectors.duplexRequest(PSK, SITE_BASE_ID,
                (int) (System.currentTimeMillis() / 1000L), "duplex_up", channelId,
                java.util.Collections.singletonList(frame));
        HttpRequest request = gated(HttpRequest.newBuilder(), server)
                .POST(HttpRequest.BodyPublishers.ofByteArray(wire)).build();
        return client.send(request, HttpResponse.BodyHandlers.ofByteArray());
    }

    private static byte[] decodeSseChunk(byte[] chunk) {
        String text = new String(chunk, StandardCharsets.UTF_8);
        assertTrue(text.startsWith("data: ") && text.endsWith("\n\n"), text);
        return Base64.getUrlDecoder().decode(text.substring(6, text.length() - 2));
    }

    private static String readHttpLine(InputStream input) throws IOException {
        java.io.ByteArrayOutputStream line = new java.io.ByteArrayOutputStream();
        int previous = -1;
        while (true) {
            int current = input.read();
            if (current < 0) throw new IOException("unexpected EOF");
            if (previous == '\r' && current == '\n') {
                byte[] bytes = line.toByteArray();
                return new String(bytes, 0, bytes.length - 1, StandardCharsets.ISO_8859_1);
            }
            line.write(current);
            previous = current;
        }
    }

    private static byte[] readChunk(InputStream input) throws IOException {
        String line = readHttpLine(input);
        int separator = line.indexOf(';');
        int length = Integer.parseInt(separator < 0 ? line : line.substring(0, separator), 16);
        byte[] bytes = input.readNBytes(length);
        assertEquals(length, bytes.length);
        assertEquals("", readHttpLine(input));
        return bytes;
    }

    private static byte[] grpcRecord(byte[] frame) {
        return ByteBuffer.allocate(frame.length + 5).put((byte) 0).putInt(frame.length).put(frame).array();
    }

    private static byte[] readGrpcRecord(ByteBuffer input) {
        assertEquals(0, input.get());
        byte[] frame = new byte[input.getInt()];
        assertTrue(input.remaining() >= frame.length);
        input.get(frame);
        return frame;
    }

    private static byte[] record(byte[] frame) {
        return ByteBuffer.allocate(frame.length + 4).putInt(frame.length).put(frame).array();
    }

    private static HttpRequest.Builder gated(HttpRequest.Builder builder, Channel server) {
        return builder.uri(URI.create("http://127.0.0.1:" + port(server) + "/"))
                .header("X-Gate", "secret").header("X-Rule", "yes");
    }

    private static WebSocket.Builder gated(WebSocket.Builder builder) {
        return builder.header("X-Gate", "secret").header("X-Rule", "yes");
    }

    private static int port(Channel server) {
        return ((java.net.InetSocketAddress) server.localAddress()).getPort();
    }

    private static java.util.List<GrpcWireRecord> readGrpcRecords(byte[] bytes) {
        java.util.List<GrpcWireRecord> records = new java.util.ArrayList<>();
        int offset = 0;
        while (offset + 5 <= bytes.length) {
            int flag = bytes[offset] & 255;
            int length = ByteBuffer.wrap(bytes, offset + 1, 4).getInt();
            if (length < 0 || offset + 5 + length > bytes.length) break;
            records.add(new GrpcWireRecord(flag,
                    java.util.Arrays.copyOfRange(bytes, offset + 5, offset + 5 + length)));
            offset += 5 + length;
        }
        assertEquals(offset, bytes.length, "HTTP/2 响应包含不完整 gRPC 记录");
        return records;
    }

    private static Channel startHttp2Server(Class<?> type, EventLoopGroup group) throws Exception {
        return new ServerBootstrap().group(group).channel(NioServerSocketChannel.class)
                .childHandler(new ChannelInitializer<SocketChannel>() {
                    @Override
                    protected void initChannel(SocketChannel channel) {
                        channel.pipeline().addLast(io.netty.handler.codec.http2.Http2FrameCodecBuilder.forServer().build());
                        channel.pipeline().addLast(new io.netty.handler.codec.http2.Http2MultiplexHandler(
                                new ChannelInitializer<Channel>() {
                                    @Override
                                    protected void initChannel(Channel stream) throws Exception {
                                        Object adapter = type.getConstructor().newInstance();
                                        NoOneStreamBridgeFixture.stage(adapter, type, NoOneStreamBridgeFixture.NETTY, PSK, SITE_BASE_ID);
                                        stream.pipeline().addLast(new io.netty.handler.codec.http2.Http2StreamFrameToHttpObjectCodec(true));
                                        stream.pipeline().addLast(new HttpObjectAggregator(2 * 1024 * 1024));
                                        stream.pipeline().addLast((ChannelHandler) adapter);
                                    }
                                }));
                    }
                }).bind("127.0.0.1", 0).sync().channel();
    }

    private record Http2Exchange(int status, byte[] body, io.netty.handler.codec.http.HttpHeaders trailers) {
    }

    private record GrpcWireRecord(int flag, byte[] payload) {
    }

    private static Channel startManualReadServer(Class<?> type, EventLoopGroup group) throws Exception {
        return new ServerBootstrap().group(group).channel(NioServerSocketChannel.class)
                .childHandler(new ChannelInitializer<SocketChannel>() {
                    @Override
                    protected void initChannel(SocketChannel channel) throws Exception {
                        Object adapter = type.getConstructor().newInstance();
                        NoOneStreamBridgeFixture.stage(adapter, type, NoOneStreamBridgeFixture.NETTY, PSK, SITE_BASE_ID);
                        channel.config().setAutoRead(false);
                        channel.pipeline().addLast(new HttpServerCodec());
                        channel.pipeline().addLast((ChannelHandler) adapter);
                        channel.pipeline().addLast(new io.netty.channel.ChannelInboundHandlerAdapter() {
                            @Override
                            public void handlerAdded(io.netty.channel.ChannelHandlerContext context) {
                                context.read();
                            }

                            @Override
                            public void channelRead(io.netty.channel.ChannelHandlerContext context, Object message) {
                                io.netty.util.ReferenceCountUtil.release(message);
                            }

                            @Override
                            public void channelReadComplete(io.netty.channel.ChannelHandlerContext context) {
                                context.read();
                            }
                        });
                    }
                }).bind("127.0.0.1", 0).sync().channel();
    }

    private static Channel startServer(Class<?> type, EventLoopGroup group) throws Exception {
        return new ServerBootstrap().group(group).channel(NioServerSocketChannel.class)
                .childHandler(new ChannelInitializer<SocketChannel>() {
                    @Override
                    protected void initChannel(SocketChannel channel) throws Exception {
                        Object adapter = type.getConstructor().newInstance();
                        NoOneStreamBridgeFixture.stage(adapter, type, NoOneStreamBridgeFixture.NETTY, PSK, SITE_BASE_ID);
                        channel.pipeline().addLast(new HttpServerCodec(), new HttpObjectAggregator(2 * 1024 * 1024));
                        channel.pipeline().addLast((ChannelHandler) adapter);
                    }
                }).bind("127.0.0.1", 0).sync().channel();
    }

    private static void stopServer(Channel server, EventLoopGroup group) throws InterruptedException {
        server.close().sync();
        group.shutdownGracefully().sync();
    }
}
