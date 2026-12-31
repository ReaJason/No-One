package com.noone.javagen.adapter;

import com.noone.javagen.bridge.NoOneWebFluxStreamBridge;
import io.netty.channel.ChannelHandlerContext;
import io.netty.channel.ChannelInboundHandlerAdapter;
import io.netty.channel.ChannelInitializer;
import io.netty.channel.EventLoop;
import io.netty.channel.EventLoopGroup;
import io.netty.channel.nio.NioEventLoopGroup;
import io.netty.channel.socket.SocketChannel;
import io.netty.channel.socket.nio.NioServerSocketChannel;
import io.netty.channel.socket.nio.NioSocketChannel;
import io.netty.handler.codec.http.DefaultFullHttpRequest;
import io.netty.handler.codec.http.FullHttpRequest;
import io.netty.handler.codec.http.FullHttpResponse;
import io.netty.handler.codec.http.HttpMethod;
import io.netty.handler.codec.http.HttpObjectAggregator;
import io.netty.handler.codec.http.HttpServerCodec;
import io.netty.handler.codec.http.HttpVersion;
import io.netty.util.ReferenceCountUtil;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.Timeout;

import java.io.BufferedInputStream;
import java.io.ByteArrayOutputStream;
import java.io.DataInputStream;
import java.io.IOException;
import java.io.OutputStream;
import java.net.InetSocketAddress;
import java.net.Socket;
import java.nio.charset.StandardCharsets;
import java.util.Arrays;
import java.util.Base64;
import java.util.concurrent.BlockingQueue;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.LinkedBlockingQueue;
import java.util.concurrent.Future;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicReference;

import static org.junit.jupiter.api.Assertions.assertArrayEquals;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

class NoOneReactiveStreamTest {
    @Test
    @Timeout(10)
    void webFluxWebSocketUsesRealConnectorMux() throws Exception {
        TestWebFluxAdapter adapter = new TestWebFluxAdapter();
        Object connector = adapter.getConnector();
        NoOneStreamBridgeFixture.stage(connector, PSK, SITE_BASE_ID, NoOneStreamBridgeFixture.WEBFLUX);
        BlockingQueue<Throwable> errors = new LinkedBlockingQueue<>();
        org.springframework.context.support.StaticApplicationContext applicationContext = new org.springframework.context.support.StaticApplicationContext();
        applicationContext.registerBean("webHandler", org.springframework.web.server.WebHandler.class,
                () -> (org.springframework.web.server.WebHandler) exchange -> adapter.handleNnepWebFlux(exchange)
                        .doOnError(errors::add));
        applicationContext.refresh();
        org.springframework.http.server.reactive.HttpHandler httpHandler = org.springframework.web.server.adapter.WebHttpHandlerBuilder
                .applicationContext(applicationContext).build();
        reactor.netty.DisposableServer server = reactor.netty.http.server.HttpServer.create().host("127.0.0.1").port(0)
                .handle(new org.springframework.http.server.reactive.ReactorHttpHandlerAdapter(httpHandler)).bindNow();
        assertNotNull(httpHandler);
        try {
            byte[] auth = com.noone.javagen.Nnep2TestVectors.handshakeRequest(PSK, SITE_BASE_ID,
                    (int) (System.currentTimeMillis() / 1000L));
            org.springframework.http.HttpHeaders headers = new org.springframework.http.HttpHeaders();
            headers.set("X-NNEP-Upgrade", java.util.Base64.getUrlEncoder().withoutPadding().encodeToString(auth));
            java.util.concurrent.BlockingQueue<byte[]> frames = new java.util.concurrent.LinkedBlockingQueue<>();
            java.net.URI uri = java.net.URI.create("ws://127.0.0.1:" + server.port() + "/");
            byte[] clientSalt = com.noone.javagen.Nnep2TestVectors.randomBytes(16);
            byte[] sessionOpen = com.noone.javagen.Nnep2TestVectors.sessionOpenRequest(PSK, SITE_BASE_ID,
                    (int) (System.currentTimeMillis() / 1000L), clientSalt);
            reactor.core.publisher.Sinks.Many<byte[]> outbound = reactor.core.publisher.Sinks.many().unicast().onBackpressureBuffer();
            outbound.tryEmitNext(sessionOpen);
            new org.springframework.web.reactive.socket.client.ReactorNettyWebSocketClient().execute(uri, headers, session -> {
                reactor.core.publisher.Flux<org.springframework.web.reactive.socket.WebSocketMessage> incoming = session.receive()
                        .doOnNext(message -> {
                            byte[] value = new byte[message.getPayload().readableByteCount()];
                            message.getPayload().read(value);
                            frames.add(value);
                        });
                return session.send(outbound.asFlux().map(bytes -> session.binaryMessage(factory -> factory.wrap(bytes))))
                        .and(incoming.then());
            }).subscribe(null, errors::add);
            byte[] handshake = pollFrame(frames, errors, "WebSocket 未进入 WebSocketSession 流分支");
            com.noone.javagen.Nnep2TestVectors.SessionState sess = com.noone.javagen.Nnep2TestVectors.SessionState
                    .fromHandshakeResponse(PSK, SITE_BASE_ID, clientSalt, handshake);
            outbound.tryEmitNext(sess.packC2E(2, 0, 1, com.noone.javagen.Nnep2TestVectors.echoOpenPayload()));
            outbound.tryEmitNext(sess.packC2E(3, 2, 1, "stream-data".getBytes(java.nio.charset.StandardCharsets.UTF_8)));
            byte[] streamResponse = pollFrame(frames, errors, "WebSocket 未执行 mux_feed");
            com.noone.javagen.Nnep2TestVectors.StatefulFrame sf = sess.unpackE2C(streamResponse);
            assertEquals(3, sf.mode, "响应不是 DATA 帧");
            org.junit.jupiter.api.Assertions.assertArrayEquals("stream-data".getBytes(java.nio.charset.StandardCharsets.UTF_8),
                    sf.payload);
            outbound.tryEmitComplete();
        } finally {
            server.disposeNow();
        }
    }

    @Test
    @Timeout(30)
    void webFluxWebFilterWebSocketUpgradesOnEventLoopAndHandlesImmediateSessionOpen() throws Exception {
        TestWebFluxAdapter adapter = new TestWebFluxAdapter();
        Object realConnector = adapter.getConnector();
        NoOneStreamBridgeFixture.stage(realConnector, PSK, SITE_BASE_ID, NoOneStreamBridgeFixture.WEBFLUX);
        AtomicReference<Thread> filterEventLoopThread = new AtomicReference<>();
        AtomicReference<Thread> authConnectorThread = new AtomicReference<>();
        AtomicBoolean upgradeRanOnEventLoop = new AtomicBoolean();
        AtomicBoolean injectTrackingStrategy = new AtomicBoolean(true);

        Object trackingConnector = java.lang.reflect.Proxy.newProxyInstance(
                NoOneReactiveStreamTest.class.getClassLoader(),
                new Class<?>[]{Runnable.class},
                (proxy, method, args) -> {
                    if ("equals".equals(method.getName()) && args != null && args.length == 1) {
                        if (args[0] instanceof Object[]) {
                            Object[] cmd = (Object[]) args[0];
                            if (cmd.length > 0 && ("frame".equals(cmd[0]) || "_unpack".equals(cmd[0]))) {
                                authConnectorThread.set(Thread.currentThread());
                            }
                        }
                        return realConnector.equals(args[0]);
                    }
                    if ("hashCode".equals(method.getName())) return System.identityHashCode(proxy);
                    if ("toString".equals(method.getName())) return "TrackingConnector";
                    return null;
                });

        org.springframework.web.server.WebFilter decoratingFilter = (exchange, chain) -> {
            org.springframework.web.server.ServerWebExchange decorated = exchange.mutate()
                    .request(new org.springframework.http.server.reactive.ServerHttpRequestDecorator(exchange.getRequest()))
                    .build();
            if (injectTrackingStrategy.get()) {
                org.springframework.web.reactive.socket.server.upgrade.ReactorNettyRequestUpgradeStrategy delegate =
                        new org.springframework.web.reactive.socket.server.upgrade.ReactorNettyRequestUpgradeStrategy();
                org.springframework.web.reactive.socket.server.RequestUpgradeStrategy probeStrategy =
                        new org.springframework.web.reactive.socket.server.RequestUpgradeStrategy() {
                            @Override
                            public reactor.core.publisher.Mono<Void> upgrade(
                                    org.springframework.web.server.ServerWebExchange ex,
                                    org.springframework.web.reactive.socket.WebSocketHandler handler,
                                    String subProtocol,
                                    java.util.function.Supplier<org.springframework.web.reactive.socket.HandshakeInfo> handshakeInfoFactory) {
                                org.springframework.http.server.reactive.AbstractServerHttpResponse abstractResp =
                                        (org.springframework.http.server.reactive.AbstractServerHttpResponse) ex.getResponse();
                                reactor.netty.channel.ChannelOperations<?, ?> ops =
                                        (reactor.netty.channel.ChannelOperations<?, ?>) abstractResp.getNativeResponse();
                                EventLoop loop = ops.channel().eventLoop();
                                upgradeRanOnEventLoop.set(loop.inEventLoop());
                                return delegate.upgrade(ex, handler, subProtocol, handshakeInfoFactory);
                            }
                        };
                decorated.getAttributes().put(
                        "org.springframework.web.reactive.socket.server.RequestUpgradeStrategy", probeStrategy);
            }
            return chain.filter(decorated);
        };
        org.springframework.web.server.WebFilter adapterFilter = (exchange, chain) -> {
            filterEventLoopThread.set(Thread.currentThread());
            return adapter.handleNnepWebFlux(exchange);
        };
        org.springframework.web.server.WebHandler business = exchange -> {
            exchange.getResponse().setStatusCode(org.springframework.http.HttpStatus.OK);
            return exchange.getResponse().setComplete();
        };
        org.springframework.web.server.handler.FilteringWebHandler filteringHandler =
                new org.springframework.web.server.handler.FilteringWebHandler(
                        business, Arrays.asList(decoratingFilter, adapterFilter));
        org.springframework.http.server.reactive.HttpHandler httpHandler =
                org.springframework.web.server.adapter.WebHttpHandlerBuilder.webHandler(filteringHandler).build();
        reactor.netty.DisposableServer server = reactor.netty.http.server.HttpServer.create()
                .host("127.0.0.1").port(0)
                .handle(new org.springframework.http.server.reactive.ReactorHttpHandlerAdapter(httpHandler))
                .bindNow();
        try {
            Object bridge = NoOneStreamBridgeFixture.bridgeInstance(NoOneWebFluxAdapterBase.class, adapter);
            assertNotNull(bridge);
            assertTrue(bridge.equals(new Object[]{"init", trackingConnector}));
            runRawLoopbackWebSocketExchange(server.port(), "verify-eventloop-thread");
            assertNotNull(filterEventLoopThread.get());
            assertNotNull(authConnectorThread.get());
            assertFalse(filterEventLoopThread.get() == authConnectorThread.get(),
                    "X-NNEP-Upgrade 认证必须在阻塞线程池而非 EventLoop 执行");
            assertTrue(upgradeRanOnEventLoop.get(),
                    "WebSocket 升级与 WebsocketServerOperations 绑定必须在通道 EventLoop 线程执行");

            injectTrackingStrategy.set(false);
            for (int round = 0; round < 20; round++) {
                NoOneStreamBridgeFixture.stage(realConnector, PSK, SITE_BASE_ID, NoOneStreamBridgeFixture.WEBFLUX);
                runRawLoopbackWebSocketExchange(server.port(), "immediate-round-" + round);
            }
        } finally {
            server.disposeNow();
        }
    }

    @Test
    @Timeout(20)
    void webFluxWebSocketSupportsFramesAboveDefault64KiBLimit() throws Exception {
        TestWebFluxAdapter adapter = new TestWebFluxAdapter();
        Object connector = adapter.getConnector();
        NoOneStreamBridgeFixture.stage(connector, PSK, SITE_BASE_ID, NoOneStreamBridgeFixture.WEBFLUX);
        org.springframework.web.server.WebFilter decoratingFilter = (exchange, chain) ->
                chain.filter(exchange.mutate()
                        .request(new org.springframework.http.server.reactive.ServerHttpRequestDecorator(exchange.getRequest()))
                        .build());
        org.springframework.web.server.WebFilter adapterFilter = (exchange, chain) ->
                adapter.handleNnepWebFlux(exchange);
        org.springframework.web.server.handler.FilteringWebHandler filteringHandler =
                new org.springframework.web.server.handler.FilteringWebHandler(
                        exchange -> exchange.getResponse().setComplete(),
                        Arrays.asList(decoratingFilter, adapterFilter));
        org.springframework.http.server.reactive.HttpHandler httpHandler =
                org.springframework.web.server.adapter.WebHttpHandlerBuilder.webHandler(filteringHandler).build();
        reactor.netty.DisposableServer server = reactor.netty.http.server.HttpServer.create()
                .host("127.0.0.1").port(0)
                .handle(new org.springframework.http.server.reactive.ReactorHttpHandlerAdapter(httpHandler))
                .bindNow();
        try {
            byte[] largePayload = new byte[65536];
            for (int i = 0; i < largePayload.length; i++) largePayload[i] = (byte) ((i * 31 + 7) & 0xff);
            runRawLoopbackWebSocketExchangeBytes(server.port(), largePayload);
        } finally {
            server.disposeNow();
        }
    }

    @Test
    @Timeout(15)
    void webFluxStreamRejectsUnauthenticatedUpgradeWith403() throws Exception {
        TestWebFluxAdapter adapter = new TestWebFluxAdapter();
        Object connector = adapter.getConnector();
        NoOneStreamBridgeFixture.stage(connector, PSK, SITE_BASE_ID, NoOneStreamBridgeFixture.WEBFLUX);
        org.springframework.http.server.reactive.HttpHandler httpHandler =
                org.springframework.web.server.adapter.WebHttpHandlerBuilder
                        .webHandler(adapter::handleNnepWebFlux).build();
        reactor.netty.DisposableServer server = reactor.netty.http.server.HttpServer.create()
                .host("127.0.0.1").port(0)
                .handle(new org.springframework.http.server.reactive.ReactorHttpHandlerAdapter(httpHandler))
                .bindNow();
        try {
            byte[] wrongPsk = new byte[32];
            Arrays.fill(wrongPsk, (byte) 0x22);
            byte[] wrongBaseId = com.noone.javagen.Nnep2TestVectors.defaultSiteBaseId(wrongPsk);
            byte[] badAuth = com.noone.javagen.Nnep2TestVectors.handshakeRequest(wrongPsk, wrongBaseId,
                    (int) (System.currentTimeMillis() / 1000L));
            String upgradeHeader = Base64.getUrlEncoder().withoutPadding().encodeToString(badAuth);
            try (Socket socket = new Socket("127.0.0.1", server.port())) {
                socket.setSoTimeout(3000);
                OutputStream out = socket.getOutputStream();
                String req = "GET /business HTTP/1.1\r\n"
                        + "Host: 127.0.0.1:" + server.port() + "\r\n"
                        + "Upgrade: websocket\r\n"
                        + "Connection: Upgrade\r\n"
                        + "Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n"
                        + "Sec-WebSocket-Version: 13\r\n"
                        + "X-NNEP-Upgrade: " + upgradeHeader + "\r\n\r\n";
                out.write(req.getBytes(StandardCharsets.US_ASCII));
                out.flush();
                DataInputStream in = new DataInputStream(new BufferedInputStream(socket.getInputStream()));
                String responseHead = readHttpHeaders(in);
                assertTrue(responseHead.startsWith("HTTP/1.1 403 "),
                        "未认证的 X-NNEP-Upgrade 必须返回 403，实际响应: " + responseHead);
            }
        } finally {
            server.disposeNow();
        }
    }

    @Test
    @Timeout(10)
    void webFluxBlockingSchedulerUsesDaemonThreadsWithoutProductName() throws Exception {
        NoOneWebFluxStreamBridge bridge = new NoOneWebFluxStreamBridge();
        try {
            java.lang.reflect.Method blockingScheduler =
                    NoOneWebFluxStreamBridge.class.getDeclaredMethod("blockingScheduler");
            blockingScheduler.setAccessible(true);
            reactor.core.scheduler.Scheduler scheduler =
                    (reactor.core.scheduler.Scheduler) blockingScheduler.invoke(bridge);
            BlockingQueue<Thread> threads = new LinkedBlockingQueue<>();
            reactor.core.scheduler.Scheduler.Worker worker = scheduler.createWorker();
            try {
                worker.schedule(() -> threads.add(Thread.currentThread()));
                Thread thread = threads.poll(5, TimeUnit.SECONDS);
                assertNotNull(thread, "blockingScheduler 未创建执行线程");
                assertTrue(thread.isDaemon(), "WebFlux 流桥工作线程必须为 daemon");
                assertEquals("reactor-bridge-worker", thread.getName());
                assertFalse(thread.getName().contains("noone"));
            } finally {
                worker.dispose();
            }
        } finally {
            assertTrue(bridge.equals(new Object[]{"shutdown"}));
        }
    }

    private static void runRawLoopbackWebSocketExchange(int port, String message) throws Exception {
        runRawLoopbackWebSocketExchangeBytes(port, message.getBytes(StandardCharsets.UTF_8));
    }

    private static void runRawLoopbackWebSocketExchangeBytes(int port, byte[] payload) throws Exception {
        int now = (int) (System.currentTimeMillis() / 1000L);
        byte[] auth = com.noone.javagen.Nnep2TestVectors.handshakeRequest(PSK, SITE_BASE_ID, now);
        String upgradeHeader = Base64.getUrlEncoder().withoutPadding().encodeToString(auth);
        byte[] clientSalt = com.noone.javagen.Nnep2TestVectors.randomBytes(16);
        byte[] sessionOpen = com.noone.javagen.Nnep2TestVectors.sessionOpenRequest(PSK, SITE_BASE_ID, now, clientSalt);

        try (Socket socket = new Socket("127.0.0.1", port)) {
            socket.setTcpNoDelay(true);
            socket.setSoTimeout(5000);
            OutputStream out = socket.getOutputStream();
            DataInputStream in = new DataInputStream(new BufferedInputStream(socket.getInputStream()));
            String req = "GET /business HTTP/1.1\r\n"
                    + "Host: 127.0.0.1:" + port + "\r\n"
                    + "Upgrade: websocket\r\n"
                    + "Connection: Upgrade\r\n"
                    + "Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n"
                    + "Sec-WebSocket-Version: 13\r\n"
                    + "X-NNEP-Upgrade: " + upgradeHeader + "\r\n\r\n";
            out.write(req.getBytes(StandardCharsets.US_ASCII));
            out.flush();

            String responseHead = readHttpHeaders(in);
            assertTrue(responseHead.startsWith("HTTP/1.1 101 "),
                    "预期 WebSocket 101 升级响应，实际: " + responseHead);

            // Write SESSION_OPEN immediately upon receiving 101 over loopback with zero delay.
            writeMaskedWsBinaryFrame(out, sessionOpen);
            byte[] handshake = readWsBinaryFrame(in);
            com.noone.javagen.Nnep2TestVectors.SessionState sess =
                    com.noone.javagen.Nnep2TestVectors.SessionState.fromHandshakeResponse(
                            PSK, SITE_BASE_ID, clientSalt, handshake);

            writeMaskedWsBinaryFrame(out, sess.packC2E(2, 0, 1, com.noone.javagen.Nnep2TestVectors.echoOpenPayload()));
            byte[] dataFrame = sess.packC2E(3, 2, 1, payload);
            writeMaskedWsBinaryFrame(out, dataFrame);

            ByteArrayOutputStream received = new ByteArrayOutputStream(payload.length);
            while (received.size() < payload.length) {
                byte[] wire = readWsBinaryFrame(in);
                com.noone.javagen.Nnep2TestVectors.StatefulFrame sf = sess.unpackE2C(wire);
                if (sf.mode == 3) {
                    received.write(sf.payload);
                }
            }
            assertArrayEquals(payload, received.toByteArray());
        }
    }

    private static String readHttpHeaders(DataInputStream in) throws IOException {
        ByteArrayOutputStream buf = new ByteArrayOutputStream(256);
        int state = 0;
        while (state < 4) {
            int b = in.read();
            if (b < 0) throw new IOException("unexpected EOF reading HTTP headers: " + buf.toString("ISO-8859-1"));
            buf.write(b);
            if ((state == 0 || state == 2) && b == '\r') state++;
            else if ((state == 1 || state == 3) && b == '\n') state++;
            else state = (b == '\r') ? 1 : 0;
        }
        return buf.toString("ISO-8859-1");
    }

    private static void writeMaskedWsBinaryFrame(OutputStream out, byte[] payload) throws IOException {
        out.write(0x82);
        int len = payload.length;
        if (len <= 125) {
            out.write(0x80 | len);
        } else if (len <= 65535) {
            out.write(0x80 | 126);
            out.write((len >>> 8) & 0xff);
            out.write(len & 0xff);
        } else {
            out.write(0x80 | 127);
            for (int shift = 56; shift >= 0; shift -= 8) {
                out.write((int) ((((long) len) >>> shift) & 0xffL));
            }
        }
        byte[] mask = new byte[]{0x13, 0x37, 0x59, 0x7b};
        out.write(mask);
        byte[] masked = new byte[len];
        for (int i = 0; i < len; i++) {
            masked[i] = (byte) (payload[i] ^ mask[i & 3]);
        }
        out.write(masked);
        out.flush();
    }

    private static byte[] readWsBinaryFrame(DataInputStream in) throws IOException {
        ByteArrayOutputStream assembled = new ByteArrayOutputStream();
        while (true) {
            int b0 = in.readUnsignedByte();
            int b1 = in.readUnsignedByte();
            boolean fin = (b0 & 0x80) != 0;
            int opcode = b0 & 0x0f;
            boolean masked = (b1 & 0x80) != 0;
            long len = b1 & 0x7f;
            if (len == 126) len = in.readUnsignedShort();
            else if (len == 127) len = in.readLong();
            byte[] mask = null;
            if (masked) {
                mask = new byte[4];
                in.readFully(mask);
            }
            byte[] data = new byte[(int) len];
            in.readFully(data);
            if (masked) {
                for (int i = 0; i < data.length; i++) data[i] = (byte) (data[i] ^ mask[i & 3]);
            }
            if (opcode == 0x8) throw new IOException("received WebSocket close frame");
            if (opcode == 0x9 || opcode == 0xa) continue;
            assembled.write(data);
            if (fin) return assembled.toByteArray();
        }
    }

    private static byte[] pollFrame(BlockingQueue<byte[]> frames, BlockingQueue<Throwable> errors,
                                    String message) throws InterruptedException {
        long deadline = System.nanoTime() + TimeUnit.SECONDS.toNanos(3);
        while (System.nanoTime() < deadline) {
            byte[] frame = frames.poll(50, TimeUnit.MILLISECONDS);
            if (frame != null) return frame;
            Throwable error = errors.poll();
            if (error != null) throw new AssertionError(message, error);
        }
        assertNotNull(null, message);
        return null;
    }

    private static final byte[] PSK = new byte[32];
    private static final byte[] SITE_BASE_ID;

    static {
        for (int i = 0; i < PSK.length; i++) PSK[i] = (byte) (0x70 + i);
        try {
            SITE_BASE_ID = com.noone.javagen.Nnep2TestVectors.defaultSiteBaseId(PSK);
        } catch (Exception error) {
            throw new ExceptionInInitializerError(error);
        }
    }

    private static final class TestWebFluxAdapter extends NoOneWebFluxAdapterBase {
        @Override
        protected Object getConnector() throws Exception {
            if (connector == null) {
                byte[] bytes;
                try (java.io.InputStream input = new java.io.ByteArrayInputStream(
                        NoOneConnectorSourceFixture.compileCurrentConnector())) {
                    bytes = input.readAllBytes();
                }
                connector = defineClass("NoOneConnector", bytes, 0, bytes.length)
                        .getConstructor(byte[].class, byte[].class, int.class, Object.class)
                        .newInstance(PSK, SITE_BASE_ID, cfgRuntimeFlags(), this);
            }
            return connector;
        }
    }
    @Test
    @Timeout(10)
    void nettyUnaryOffloadsConnectorFromEventLoop() throws Exception {
        BlockingConnector connector = new BlockingConnector();
        NoOneNettyAdapterBase adapter = new TestNettyAdapter(connector);
        EventLoopGroup group = new NioEventLoopGroup(1);
        BlockingQueue<Object> responses = new LinkedBlockingQueue<>();
        try {
            NioServerSocketChannel server = (NioServerSocketChannel) new io.netty.bootstrap.ServerBootstrap()
                    .group(group).channel(NioServerSocketChannel.class)
                    .childHandler(new ChannelInitializer<SocketChannel>() {
                        @Override
                        protected void initChannel(SocketChannel channel) {
                            channel.pipeline().addLast(new HttpServerCodec(), new HttpObjectAggregator(1024 * 1024));
                            channel.pipeline().addLast(new ChannelInboundHandlerAdapter() {
                                @Override
                                public void channelRead(ChannelHandlerContext context, Object message) {
                                    FullHttpRequest request = (FullHttpRequest) message;
                                    byte[] body = new byte[request.content().readableBytes()];
                                    request.content().readBytes(body);
                                    adapter.handleNnepNetty(context, request, body);
                                    request.release();
                                }
                            });
                        }
                    }).bind("127.0.0.1", 0).sync().channel();
            try {
                NioSocketChannel client = (NioSocketChannel) new io.netty.bootstrap.Bootstrap()
                        .group(group).channel(NioSocketChannel.class)
                        .handler(new ChannelInitializer<SocketChannel>() {
                            @Override
                            protected void initChannel(SocketChannel channel) {
                                channel.pipeline().addLast(new io.netty.handler.codec.http.HttpClientCodec(),
                                        new io.netty.handler.codec.http.HttpObjectAggregator(1024 * 1024),
                                        new ChannelInboundHandlerAdapter() {
                                            @Override
                                            public void channelRead(ChannelHandlerContext context, Object message) {
                                                responses.add(message);
                                            }
                                        });
                            }
                        }).connect(server.localAddress()).sync().channel();
                FullHttpRequest request = new DefaultFullHttpRequest(HttpVersion.HTTP_1_1, HttpMethod.POST, "/",
                        io.netty.buffer.Unpooled.wrappedBuffer(new byte[76]));
                request.headers().setInt("Content-Length", 76);
                client.writeAndFlush(request).sync();
                assertTrue(connector.entered.await(2, TimeUnit.SECONDS), "Connector 未收到请求");
                Future<?> heartbeat = client.eventLoop().submit(() -> { });
                try {
                    heartbeat.get(200, TimeUnit.MILLISECONDS);
                } catch (java.util.concurrent.TimeoutException error) {
                    throw new AssertionError("Connector 阻塞期间 EventLoop 无法执行其他任务", error);
                }
                connector.release.countDown();
                FullHttpResponse response = (FullHttpResponse) responses.poll(2, TimeUnit.SECONDS);
                assertNotNull(response, "未返回 NNEP 响应");
                try {
                    assertEquals(200, response.status().code());
                } finally {
                    ReferenceCountUtil.release(response);
                    client.close().sync();
                }
            } finally {
                server.close().sync();
            }
        } finally {
            group.shutdownGracefully().sync();
        }
    }

    private static final class BlockingConnector {
        private final CountDownLatch entered = new CountDownLatch(1);
        private final CountDownLatch release = new CountDownLatch(1);
        private volatile Thread invocationThread;

        @Override
        public boolean equals(Object value) {
            Object[] command = (Object[]) value;
            invocationThread = Thread.currentThread();
            entered.countDown();
            try {
                if (!release.await(2, TimeUnit.SECONDS)) return false;
            } catch (InterruptedException error) {
                Thread.currentThread().interrupt();
                return false;
            }
            ((byte[][]) command[2])[0] = "response".getBytes(java.nio.charset.StandardCharsets.UTF_8);
            return true;
        }
    }

    private static final class TestNettyAdapter extends NoOneNettyAdapterBase {
        private final Object testConnector;

        TestNettyAdapter(Object testConnector) {
            this.testConnector = testConnector;
        }

        @Override
        protected Object getConnector() {
            return testConnector;
        }

        @Override
        protected boolean matchesNettyRequest(io.netty.handler.codec.http.HttpRequest request) {
            return true;
        }
    }
}
