package com.noone.javagen.adapter;

import io.netty.channel.ChannelHandlerContext;
import io.netty.channel.ChannelInboundHandlerAdapter;
import io.netty.channel.ChannelInitializer;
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

import java.net.InetSocketAddress;
import java.util.concurrent.BlockingQueue;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.LinkedBlockingQueue;
import java.util.concurrent.Future;
import java.util.concurrent.TimeUnit;

import static org.junit.jupiter.api.Assertions.assertEquals;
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
            byte[] streamOpen = com.noone.javagen.Nnep2TestVectors.streamRequest(PSK, SITE_BASE_ID,
                    new byte[]{9, 8, 7, 6}, 1, 2, 0, 1, com.noone.javagen.Nnep2TestVectors.echoOpenPayload());
            byte[] streamData = com.noone.javagen.Nnep2TestVectors.streamRequest(PSK, SITE_BASE_ID,
                    new byte[]{9, 8, 7, 6}, 2, 3, 2, 1, "stream-data".getBytes(java.nio.charset.StandardCharsets.UTF_8));
            new org.springframework.web.reactive.socket.client.ReactorNettyWebSocketClient().execute(uri, headers, session -> {
                org.springframework.web.reactive.socket.WebSocketMessage open = session.binaryMessage(
                        factory -> factory.wrap(streamOpen));
                org.springframework.web.reactive.socket.WebSocketMessage data = session.binaryMessage(
                        factory -> factory.wrap(streamData));
                reactor.core.publisher.Flux<org.springframework.web.reactive.socket.WebSocketMessage> incoming = session.receive()
                        .doOnNext(message -> {
                            byte[] value = new byte[message.getPayload().readableByteCount()];
                            message.getPayload().read(value);
                            frames.add(value);
                        });
                return session.send(reactor.core.publisher.Flux.just(open, data)).thenMany(incoming).then();
            }).subscribe(null, errors::add);
            byte[] handshake = pollFrame(frames, errors, "WebSocket 未进入 WebSocketSession 流分支");
            java.util.Map<String, Object> handshakePayload = com.noone.javagen.Nnep2TestVectors.unpackResponse(handshake, PSK, SITE_BASE_ID);
            java.util.Map<?, ?> runtime = (java.util.Map<?, ?>) handshakePayload.get("runtime");
            assertEquals(Boolean.TRUE, runtime.get("reactive"));
            byte[] streamResponse = pollFrame(frames, errors, "WebSocket 未执行 mux_feed");
            assertTrue((streamResponse[3] & 1) != 0, "流响应方向无效");
            assertEquals(3, streamResponse[2] & 15, "响应不是 DATA 帧");
            org.junit.jupiter.api.Assertions.assertArrayEquals("stream-data".getBytes(java.nio.charset.StandardCharsets.UTF_8),
                    com.noone.javagen.Nnep2TestVectors.decryptResponsePayload(streamResponse, PSK, SITE_BASE_ID));
        } finally {
            server.disposeNow();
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
                        io.netty.buffer.Unpooled.wrappedBuffer(new byte[72]));
                request.headers().setInt("Content-Length", 72);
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
