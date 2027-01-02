package com.noone.javagen.adapter;

import com.noone.javagen.Nnep2TestVectors;
import io.netty.buffer.ByteBuf;
import io.netty.buffer.Unpooled;
import io.netty.handler.codec.http.DefaultHttpHeaders;
import io.netty.handler.codec.http.HttpHeaders;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.Timeout;
import org.springframework.context.support.StaticApplicationContext;
import org.springframework.http.server.reactive.HttpHandler;
import org.springframework.http.server.reactive.ReactorHttpHandlerAdapter;
import org.springframework.web.server.WebHandler;
import org.springframework.web.server.adapter.WebHttpHandlerBuilder;
import reactor.core.publisher.Flux;
import reactor.core.publisher.Mono;
import reactor.core.publisher.Sinks;
import reactor.netty.DisposableServer;
import reactor.netty.http.HttpProtocol;
import reactor.netty.http.client.HttpClient;
import reactor.netty.http.server.HttpServer;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.lang.reflect.Field;
import java.lang.reflect.InvocationHandler;
import java.lang.reflect.Method;
import java.lang.reflect.Proxy;
import java.nio.ByteBuffer;
import java.nio.charset.StandardCharsets;
import java.time.Duration;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Base64;
import java.util.List;
import java.util.Map;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.concurrent.atomic.AtomicReference;

import static org.junit.jupiter.api.Assertions.assertArrayEquals;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

class NoOneWebFluxGrpcRegressionTest {
    private static final byte[] PSK = new byte[32];
    private static final byte[] SITE_BASE_ID;
    private static final byte[] CONNECTOR;

    static {
        for (int i = 0; i < PSK.length; i++) PSK[i] = (byte) (0x40 + i);
        try {
            SITE_BASE_ID = Nnep2TestVectors.defaultSiteBaseId(PSK);
            CONNECTOR = NoOneConnectorSourceFixture.compileCurrentConnector();
        } catch (Exception error) {
            throw new ExceptionInInitializerError(error);
        }
    }

    @Test
    @Timeout(20)
    void reactorNettyHttp2ParsesSplitGrpcRecordsAndReturnsTrailers() throws Exception {
        runGrpcExchange(false);
    }

    @Test
    @Timeout(20)
    void reactorNettyGrpcWebParsesSplitRecordsAndWritesTrailerFrame() throws Exception {
        runGrpcExchange(true);
    }

    @Test
    @Timeout(20)
    void reactorNettyGrpcAndDuplexRejectTruncatedOrInvalidRecords() throws Exception {
        TestWebFluxAdapter adapter = new TestWebFluxAdapter();
        NoOneStreamBridgeFixture.stage(adapter.getConnector(), PSK, SITE_BASE_ID, NoOneStreamBridgeFixture.WEBFLUX);
        StaticApplicationContext applicationContext = new StaticApplicationContext();
        applicationContext.registerBean("webHandler", WebHandler.class,
                () -> (WebHandler) adapter::handleNnepWebFlux);
        applicationContext.refresh();
        try {
            HttpHandler handler = WebHttpHandlerBuilder.applicationContext(applicationContext).build();
            DisposableServer server = HttpServer.create().host("127.0.0.1").port(0)
                    .protocol(HttpProtocol.HTTP11, HttpProtocol.H2C)
                    .handle(new ReactorHttpHandlerAdapter(handler)).bindNow();
            try {
                for (boolean grpcWeb : new boolean[]{false, true}) {
                    for (byte[] invalidBody : new byte[][]{new byte[]{0, 0, 0, 0, 1}, new byte[]{0, 0}}) {
                        String upgrade = Base64.getUrlEncoder().withoutPadding().encodeToString(
                                Nnep2TestVectors.handshakeRequest(PSK, SITE_BASE_ID,
                                        (int) (System.currentTimeMillis() / 1000L)));
                        HttpClient client = HttpClient.create().baseUrl("http://127.0.0.1:" + server.port())
                                .protocol(grpcWeb ? HttpProtocol.HTTP11 : HttpProtocol.H2C)
                                .headers(headers -> {
                                    headers.set("X-NNEP-Upgrade", upgrade);
                                    headers.set("Content-Type", grpcWeb ? "application/grpc-web+nnep" : "application/grpc+nnep");
                                });
                        Exchange exchange = client.post().uri("/")
                                .send(Mono.just(Unpooled.wrappedBuffer(invalidBody)))
                                .responseSingle((response, bytes) ->
                                        Mono.zip(bytes.asByteArray().defaultIfEmpty(new byte[0]),
                                                        response.trailerHeaders().defaultIfEmpty(new DefaultHttpHeaders()))
                                                .map(values -> new Exchange(response.status().code(), values.getT1(), values.getT2())))
                                .block(Duration.ofSeconds(5));
                        if (exchange == null) throw new AssertionError("WebFlux gRPC 错误响应为空");
                        assertEquals(200, exchange.status);
                        List<Record> records = readRecords(exchange.body);
                        if (grpcWeb) {
                            assertEquals(1, records.size());
                            assertEquals(0x80, records.get(0).flag);
                            assertEquals("grpc-status: 3\r\n\r\n", new String(records.get(0).payload, StandardCharsets.US_ASCII));
                        } else {
                            assertEquals(0, records.size());
                            assertEquals("3", exchange.trailers.get("grpc-status"));
                        }
                    }
                }

                byte[] token = Nnep2TestVectors.newChannelToken(PSK, SITE_BASE_ID);
                String channel = Nnep2TestVectors.hex(token);
                byte[] downBody = Nnep2TestVectors.duplexOpenRequest(PSK, SITE_BASE_ID,
                        (int) (System.currentTimeMillis() / 1000L), channel,
                        Nnep2TestVectors.randomBytes(16), false);
                HttpClient downClient = HttpClient.create().baseUrl("http://127.0.0.1:" + server.port())
                        .protocol(HttpProtocol.HTTP11);
                reactor.core.Disposable downSub = downClient.post().uri("/")
                        .send(Mono.just(Unpooled.wrappedBuffer(downBody)))
                        .responseContent().subscribe();
                try {
                    Thread.sleep(150);
                    Integer truncatedStatus = HttpClient.create().baseUrl("http://127.0.0.1:" + server.port())
                            .protocol(HttpProtocol.HTTP11)
                            .post().uri("/")
                            .send(Mono.just(Unpooled.wrappedBuffer(new byte[]{0, 1})))
                            .responseSingle((response, bytes) -> Mono.just(response.status().code()))
                            .block(Duration.ofSeconds(5));
                    assertEquals(400, truncatedStatus);
                    byte[] invalidUp = Nnep2TestVectors.duplexUpBinary(PSK, SITE_BASE_ID, token, 0L, new byte[]{0, 1});
                    Integer invalidStatus = HttpClient.create().baseUrl("http://127.0.0.1:" + server.port())
                            .protocol(HttpProtocol.HTTP11)
                            .post().uri("/")
                            .send(Mono.just(Unpooled.wrappedBuffer(invalidUp)))
                            .responseSingle((response, bytes) -> Mono.just(response.status().code()))
                            .block(Duration.ofSeconds(5));
                    assertEquals(403, invalidStatus);
                } finally {
                    downSub.dispose();
                }
            } finally {
                server.disposeNow();
            }
        } finally {
            applicationContext.close();
        }
    }

    @Test
    @Timeout(20)
    void duplexInternalFailuresReturn500AndReleaseBridgeState() throws Exception {
        for (boolean entity : new boolean[]{false, true}) {
            TestWebFluxAdapter adapter = new TestWebFluxAdapter();
            Object connector = adapter.getConnector();
            NoOneStreamBridgeFixture.stage(connector, PSK, SITE_BASE_ID, NoOneStreamBridgeFixture.WEBFLUX);
            Object bridge = NoOneStreamBridgeFixture.bridgeInstance(NoOneWebFluxAdapterBase.class, adapter);
            assertTrue(bridge != null && bridge.equals(new Object[]{"init",
                    failingConnector(connector, "mux_open_duplex")}));
            StaticApplicationContext applicationContext = new StaticApplicationContext();
            applicationContext.registerBean("webHandler", WebHandler.class,
                    () -> (WebHandler) exchange -> entity
                            ? adapter.handleNnepWebFluxEntity(exchange).flatMap(resp -> {
                                exchange.getResponse().setStatusCode(resp.getStatusCode());
                                return exchange.getResponse().setComplete();
                            })
                            : adapter.handleNnepWebFlux(exchange));
            applicationContext.refresh();
            try {
                HttpHandler handler = WebHttpHandlerBuilder.applicationContext(applicationContext).build();
                DisposableServer server = HttpServer.create().host("127.0.0.1").port(0)
                        .protocol(HttpProtocol.HTTP11)
                        .handle(new ReactorHttpHandlerAdapter(handler)).bindNow();
                try {
                    byte[] token = Nnep2TestVectors.newChannelToken(PSK, SITE_BASE_ID);
                    byte[] body = Nnep2TestVectors.duplexOpenRequest(PSK, SITE_BASE_ID,
                            (int) (System.currentTimeMillis() / 1000L), Nnep2TestVectors.hex(token),
                            Nnep2TestVectors.randomBytes(16), false);
                    Integer status = HttpClient.create().baseUrl("http://127.0.0.1:" + server.port())
                            .protocol(HttpProtocol.HTTP11).post().uri("/")
                            .send(Mono.just(Unpooled.wrappedBuffer(body)))
                            .responseSingle((response, bytes) -> Mono.just(response.status().code()))
                            .block(Duration.ofSeconds(5));
                    assertEquals(500, status, "mux_open_duplex entity=" + entity);
                    assertTrue(state(bridge, "channels").isEmpty(), "channels");
                    assertTrue(state(bridge, "muxStates").isEmpty(), "muxStates");
                } finally {
                    server.disposeNow();
                }
            } finally {
                applicationContext.close();
                bridge.equals(new Object[]{"shutdown"});
            }
        }
    }

    private static Object failingConnector(Object delegate, String failure) {
        return Proxy.newProxyInstance(NoOneWebFluxGrpcRegressionTest.class.getClassLoader(),
                new Class[]{Runnable.class, java.io.Closeable.class}, new FaultConnector(delegate, failure));
    }

    private static void awaitState(Object bridge, boolean empty) throws Exception {
        for (int i = 0; i < 100; i++) {
            if (state(bridge, "channels").isEmpty() == empty && state(bridge, "muxStates").isEmpty() == empty) return;
            Thread.sleep(20);
        }
        throw new AssertionError("桥接状态未在预期时间内更新");
    }

    private static Map<?, ?> state(Object bridge, String name) throws Exception {
        Field field = bridge.getClass().getDeclaredField(name);
        field.setAccessible(true);
        return (Map<?, ?>) field.get(bridge);
    }

    @Test
    @Timeout(20)
    void duplexFeedFailureReturns500AndClosesEstablishedMux() throws Exception {
        TestWebFluxAdapter adapter = new TestWebFluxAdapter();
        Object connector = adapter.getConnector();
        NoOneStreamBridgeFixture.stage(connector, PSK, SITE_BASE_ID, NoOneStreamBridgeFixture.WEBFLUX);
        Object bridge = NoOneStreamBridgeFixture.bridgeInstance(NoOneWebFluxAdapterBase.class, adapter);
        assertTrue(bridge.equals(new Object[]{"init", failingConnector(connector, "mux_duplex_up")}));
        StaticApplicationContext applicationContext = new StaticApplicationContext();
        applicationContext.registerBean("webHandler", WebHandler.class,
                () -> (WebHandler) adapter::handleNnepWebFlux);
        applicationContext.refresh();
        try {
            HttpHandler handler = WebHttpHandlerBuilder.applicationContext(applicationContext).build();
            DisposableServer server = HttpServer.create().host("127.0.0.1").port(0)
                    .protocol(HttpProtocol.HTTP11).handle(new ReactorHttpHandlerAdapter(handler)).bindNow();
            try {
                byte[] token = Nnep2TestVectors.newChannelToken(PSK, SITE_BASE_ID);
                byte[] downBody = Nnep2TestVectors.duplexOpenRequest(PSK, SITE_BASE_ID,
                        (int) (System.currentTimeMillis() / 1000L), Nnep2TestVectors.hex(token),
                        Nnep2TestVectors.randomBytes(16), false);
                reactor.core.Disposable down = HttpClient.create().baseUrl("http://127.0.0.1:" + server.port())
                        .protocol(HttpProtocol.HTTP11).post().uri("/")
                        .send(Mono.just(Unpooled.wrappedBuffer(downBody)))
                        .responseContent().subscribe();
                try {
                    awaitState(bridge, false);
                    byte[] upBody = Nnep2TestVectors.duplexUpBinary(PSK, SITE_BASE_ID, token, 0L, new byte[]{1});
                    Integer status = HttpClient.create().baseUrl("http://127.0.0.1:" + server.port())
                            .protocol(HttpProtocol.HTTP11).post().uri("/")
                            .send(Mono.just(Unpooled.wrappedBuffer(upBody)))
                            .responseSingle((response, bytes) -> Mono.just(response.status().code()))
                            .block(Duration.ofSeconds(5));
                    assertEquals(500, status);
                } finally {
                    down.dispose();
                    awaitState(bridge, true);
                }
            } finally {
                server.disposeNow();
            }
        } finally {
            applicationContext.close();
            bridge.equals(new Object[]{"shutdown"});
        }
    }

    @Test
    @Timeout(20)
    void connectorLookupFailureStillReturns403() throws Exception {
        TestWebFluxAdapter adapter = new TestWebFluxAdapter();
        adapter.getConnector();
        adapter.lookupFailure = true;
        StaticApplicationContext applicationContext = new StaticApplicationContext();
        applicationContext.registerBean("webHandler", WebHandler.class,
                () -> (WebHandler) adapter::handleNnepWebFlux);
        applicationContext.refresh();
        try {
            HttpHandler handler = WebHttpHandlerBuilder.applicationContext(applicationContext).build();
            DisposableServer server = HttpServer.create().host("127.0.0.1").port(0)
                    .protocol(HttpProtocol.HTTP11).handle(new ReactorHttpHandlerAdapter(handler)).bindNow();
            try {
                byte[] token = Nnep2TestVectors.newChannelToken(PSK, SITE_BASE_ID);
                byte[] body = Nnep2TestVectors.duplexOpenRequest(PSK, SITE_BASE_ID,
                        (int) (System.currentTimeMillis() / 1000L), Nnep2TestVectors.hex(token),
                        Nnep2TestVectors.randomBytes(16), false);
                Integer status = HttpClient.create().baseUrl("http://127.0.0.1:" + server.port())
                        .protocol(HttpProtocol.HTTP11).post().uri("/")
                        .send(Mono.just(Unpooled.wrappedBuffer(body)))
                        .responseSingle((response, bytes) -> Mono.just(response.status().code()))
                        .block(Duration.ofSeconds(5));
                assertEquals(403, status);
            } finally {
                server.disposeNow();
            }
        } finally {
            applicationContext.close();
        }
    }

    @Test
    @Timeout(20)
    void duplexWrapsCheckedConnectorFailureAsRuntimeException() throws Exception {
        TestWebFluxAdapter adapter = new TestWebFluxAdapter();
        Object connector = adapter.getConnector();
        NoOneStreamBridgeFixture.stage(connector, PSK, SITE_BASE_ID, NoOneStreamBridgeFixture.WEBFLUX);
        Object bridge = NoOneStreamBridgeFixture.bridgeInstance(NoOneWebFluxAdapterBase.class, adapter);
        assertTrue(bridge.equals(new Object[]{"init", failingConnector(connector, "mux_open_duplex_io")}));
        try {
            Object[] ack = new Object[1];
            Object[] format = new Object[]{"raw_body", "raw", "", "", new String[0], Integer.valueOf(200)};
            org.springframework.web.server.ServerWebExchange dummyExchange =
                    (org.springframework.web.server.ServerWebExchange) Proxy.newProxyInstance(
                            NoOneWebFluxGrpcRegressionTest.class.getClassLoader(),
                            new Class[]{org.springframework.web.server.ServerWebExchange.class},
                            (proxy, method, args) -> null);
            try {
                byte[] token = Nnep2TestVectors.newChannelToken(PSK, SITE_BASE_ID);
                bridge.equals(new Object[]{"handle_duplex", Nnep2TestVectors.duplexOpenRequest(PSK, SITE_BASE_ID,
                        (int) (System.currentTimeMillis() / 1000L), Nnep2TestVectors.hex(token),
                        Nnep2TestVectors.randomBytes(16), false), dummyExchange, null, format, ack});
                throw new AssertionError("受检异常未传播");
            } catch (Throwable failure) {
                assertTrue(failure instanceof RuntimeException);
                assertTrue(failure.getCause() instanceof IOException);
                assertEquals(null, ack[0]);
            }
            assertTrue(state(bridge, "channels").isEmpty());
            assertTrue(state(bridge, "muxStates").isEmpty());
        } finally {
            bridge.equals(new Object[]{"shutdown"});
        }
    }

    private void runGrpcExchange(boolean grpcWeb) throws Exception {
        TestWebFluxAdapter adapter = new TestWebFluxAdapter();
        NoOneStreamBridgeFixture.stage(adapter.getConnector(), PSK, SITE_BASE_ID, NoOneStreamBridgeFixture.WEBFLUX);
        StaticApplicationContext applicationContext = new StaticApplicationContext();
        applicationContext.registerBean("webHandler", WebHandler.class,
                () -> (WebHandler) adapter::handleNnepWebFlux);
        applicationContext.refresh();
        try {
            HttpHandler handler = WebHttpHandlerBuilder.applicationContext(applicationContext).build();
            DisposableServer server = HttpServer.create().host("127.0.0.1").port(0)
                    .protocol(HttpProtocol.HTTP11, HttpProtocol.H2C)
                    .handle(new ReactorHttpHandlerAdapter(handler)).bindNow();
            try {
                String upgrade = Base64.getUrlEncoder().withoutPadding().encodeToString(
                        Nnep2TestVectors.handshakeRequest(PSK, SITE_BASE_ID,
                                (int) (System.currentTimeMillis() / 1000L)));
                byte[] clientSalt = Nnep2TestVectors.randomBytes(16);
                byte[] sessionOpenRec = grpcRecord(Nnep2TestVectors.sessionOpenRequest(
                        PSK, SITE_BASE_ID, (int) (System.currentTimeMillis() / 1000L), clientSalt));
                byte[] payload = (grpcWeb ? "webflux-grpc-web" : "webflux-http2-grpc").getBytes(StandardCharsets.UTF_8);

                Sinks.Many<ByteBuf> outbound = Sinks.many().unicast().onBackpressureBuffer();
                List<byte[]> openChunks = List.of(
                        Arrays.copyOfRange(sessionOpenRec, 0, 2),
                        Arrays.copyOfRange(sessionOpenRec, 2, 13),
                        Arrays.copyOfRange(sessionOpenRec, 13, sessionOpenRec.length));
                Flux.range(0, openChunks.size())
                        .concatMap(i -> Mono.delay(Duration.ofMillis(20)).thenReturn(openChunks.get(i)))
                        .subscribe(chunk -> outbound.tryEmitNext(Unpooled.wrappedBuffer(chunk)));

                AtomicReference<Nnep2TestVectors.SessionState> sessRef = new AtomicReference<>();
                AtomicBoolean sentData = new AtomicBoolean(false);
                ByteArrayOutputStream collected = new ByteArrayOutputStream();
                AtomicInteger statusRef = new AtomicInteger();
                AtomicReference<HttpHeaders> trailersRef = new AtomicReference<>(new DefaultHttpHeaders());

                HttpClient client = HttpClient.create().baseUrl("http://127.0.0.1:" + server.port())
                        .protocol(grpcWeb ? HttpProtocol.HTTP11 : HttpProtocol.H2C)
                        .headers(headers -> {
                            headers.set("X-NNEP-Upgrade", upgrade);
                            headers.set("Content-Type", grpcWeb ? "application/grpc-web+nnep" : "application/grpc+nnep");
                        });
                client.post().uri("/")
                        .send(outbound.asFlux())
                        .responseConnection((response, conn) -> {
                            statusRef.set(response.status().code());
                            Mono<Void> readBody = conn.inbound().receive().asByteArray()
                                    .doOnNext(bytes -> {
                                        synchronized (collected) {
                                            collected.write(bytes, 0, bytes.length);
                                            if (!sentData.get()) {
                                                byte[] cur = collected.toByteArray();
                                                if (cur.length >= 5) {
                                                    int rlen = ByteBuffer.wrap(cur, 1, 4).getInt();
                                                    if (cur.length >= 5 + rlen) {
                                                        try {
                                                            byte[] hsWire = Arrays.copyOfRange(cur, 5, 5 + rlen);
                                                            Nnep2TestVectors.SessionState sess = Nnep2TestVectors.SessionState
                                                                    .fromHandshakeResponse(PSK, SITE_BASE_ID, clientSalt, hsWire);
                                                            sessRef.set(sess);
                                                            sentData.set(true);
                                                            byte[] open = sess.packC2E(2, 0, 1, Nnep2TestVectors.echoOpenPayload());
                                                            byte[] data = sess.packC2E(3, 2, 1, payload);
                                                            outbound.tryEmitNext(Unpooled.wrappedBuffer(concat(grpcRecord(open), grpcRecord(data))));
                                                        } catch (Exception e) {
                                                            throw new RuntimeException(e);
                                                        }
                                                    }
                                                }
                                            } else {
                                                byte[] cur = collected.toByteArray();
                                                int off = 0, count = 0;
                                                while (off + 5 <= cur.length) {
                                                    int rlen = ByteBuffer.wrap(cur, off + 1, 4).getInt();
                                                    if (rlen < 0 || off + 5 + rlen > cur.length) break;
                                                    count++;
                                                    off += 5 + rlen;
                                                }
                                                if (count >= 3) {
                                                    outbound.tryEmitComplete();
                                                }
                                            }
                                        }
                                    }).then();
                            Mono<Void> readTrailers = response.trailerHeaders()
                                    .defaultIfEmpty(new DefaultHttpHeaders())
                                    .doOnNext(trailersRef::set)
                                    .then();
                            return readBody.then(readTrailers);
                        })
                        .then()
                        .block(Duration.ofSeconds(10));

                assertEquals(200, statusRef.get());
                Nnep2TestVectors.SessionState sess = sessRef.get();
                assertNotNull(sess, "WebFlux gRPC 未收到 session_open 响应");
                List<Record> records = readRecords(collected.toByteArray());
                assertEquals(grpcWeb ? 4 : 3, records.size());
                assertEquals(1, Nnep2TestVectors.unpackResponseFrame(records.get(0).payload, PSK, SITE_BASE_ID).mode);
                Nnep2TestVectors.StatefulFrame f1 = sess.unpackE2C(records.get(1).payload);
                assertEquals(3, f1.mode);
                assertArrayEquals(payload, f1.payload);
                Nnep2TestVectors.StatefulFrame f2 = sess.unpackE2C(records.get(2).payload);
                assertEquals(5, f2.mode);
                if (grpcWeb) {
                    assertEquals(0x80, records.get(3).flag);
                    assertEquals("grpc-status: 0\r\n\r\n", new String(records.get(3).payload, StandardCharsets.US_ASCII));
                } else {
                    assertEquals("0", trailersRef.get().get("grpc-status"));
                }
            } finally {
                server.disposeNow();
            }
        } finally {
            applicationContext.close();
        }
    }

    private static byte[] grpcRecord(byte[] frame) {
        return ByteBuffer.allocate(frame.length + 5).put((byte) 0).putInt(frame.length).put(frame).array();
    }

    private static List<Record> readRecords(byte[] bytes) {
        List<Record> records = new ArrayList<>();
        int offset = 0;
        while (offset + 5 <= bytes.length) {
            int flag = bytes[offset] & 255;
            int length = ByteBuffer.wrap(bytes, offset + 1, 4).getInt();
            if (length < 0 || offset + 5 + length > bytes.length) break;
            records.add(new Record(flag, Arrays.copyOfRange(bytes, offset + 5, offset + 5 + length)));
            offset += 5 + length;
        }
        if (offset != bytes.length) throw new AssertionError("响应包含不完整 gRPC 记录");
        return records;
    }

    private static byte[] concat(byte[]... values) {
        ByteArrayOutputStream output = new ByteArrayOutputStream();
        for (byte[] value : values) output.write(value, 0, value.length);
        return output.toByteArray();
    }

    private record Exchange(int status, byte[] body, HttpHeaders trailers) {
    }

    private record Record(int flag, byte[] payload) {
    }

    private static final class FaultConnector implements InvocationHandler {
        private final Object delegate;
        private final String failure;
        private final AtomicInteger calls = new AtomicInteger();

        FaultConnector(Object delegate, String failure) {
            this.delegate = delegate;
            this.failure = failure;
        }

        @Override
        public Object invoke(Object proxy, Method method, Object[] args) throws Throwable {
            if ("equals".equals(method.getName()) && args != null && args.length == 1
                    && args[0] instanceof Object[]) {
                Object[] command = (Object[]) args[0];
                if (command.length > 0) {
                    if ("mux_open_duplex_io".equals(failure) && "mux_open_duplex".equals(command[0])
                            && calls.getAndIncrement() == 0) {
                        throw new IOException("mux_open_duplex");
                    }
                    if ("mux_duplex_up".equals(failure) && "mux_duplex_up".equals(command[0])) {
                        if (calls.getAndIncrement() == 0) return delegate.equals(command);
                        throw new IllegalStateException(failure);
                    }
                    if (failure.equals(command[0]) && calls.getAndIncrement() == 0) {
                        throw new IllegalStateException(failure);
                    }
                }
                return delegate.equals(command);
            }
            if ("hashCode".equals(method.getName())) return System.identityHashCode(proxy);
            if ("toString".equals(method.getName())) return "FaultConnector";
            return null;
        }
    }

    private static final class TestWebFluxAdapter extends NoOneWebFluxAdapterBase {
        private Object testConnector;
        private boolean lookupFailure;

        @Override
        protected Object getConnector() throws Exception {
            if (lookupFailure) throw new IOException("connector lookup");
            if (testConnector == null) {
                testConnector = defineClass("NoOneConnector", CONNECTOR, 0, CONNECTOR.length)
                        .getConstructor(byte[].class, byte[].class, int.class, Object.class)
                        .newInstance(PSK, SITE_BASE_ID, cfgRuntimeFlags(), this);
            }
            return testConnector;
        }
    }
}
