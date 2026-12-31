package com.noone.javagen.bridge;

import org.springframework.core.io.buffer.DataBuffer;
import org.springframework.core.io.buffer.DataBufferUtils;
import org.springframework.http.HttpHeaders;
import org.springframework.http.HttpStatus;
import org.springframework.http.server.reactive.ServerHttpResponse;
import org.springframework.web.reactive.socket.WebSocketHandler;
import org.springframework.web.reactive.socket.WebSocketMessage;
import org.springframework.web.reactive.socket.WebSocketSession;
import org.springframework.web.reactive.socket.server.RequestUpgradeStrategy;
import org.springframework.web.reactive.socket.server.support.HandshakeWebSocketService;
import org.springframework.web.server.ServerWebExchange;
import reactor.core.Disposable;
import reactor.core.Disposables;
import reactor.core.publisher.Flux;
import reactor.core.publisher.FluxSink;
import reactor.core.publisher.Mono;
import reactor.core.publisher.MonoSink;
import reactor.core.scheduler.Scheduler;
import reactor.core.scheduler.Schedulers;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.lang.reflect.InvocationHandler;
import java.lang.reflect.Method;
import java.lang.reflect.Modifier;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.Collections;
import java.util.HashMap;
import java.util.HashSet;
import java.util.IdentityHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.Executor;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.LinkedBlockingQueue;
import java.util.concurrent.ThreadPoolExecutor;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicBoolean;
import java.util.concurrent.atomic.AtomicLong;
import java.util.function.Consumer;
import java.util.function.Supplier;

public final class NoOneWebFluxStreamBridge implements InvocationHandler {
    private static final int MIN_STATELESS_FRAME = 76;
    private static final int MIN_DUPLEX_UP_FRAME = 52;
    private static final int MIN_FRAME = 25;
    private static final int MAX_FRAME = 1048652;
    private static final int BACKPRESSURE_HIGH = 64;
    private static final int BACKPRESSURE_LOW = 32;
    private static final int FMT_CARRIER = 0;
    private static final int FMT_ENCODING = 1;
    private static final int FMT_PREFIX = 2;
    private static final int FMT_SUFFIX = 3;
    private static final int FMT_HEADERS = 4;
    private static final int FMT_STATUS = 5;
    private static final int MUX_SESSION_ID = 0;
    private static final int MUX_CLOSED = 1;
    private static final int MUX_HTTP_SINK = 2;
    private static final int MUX_WEBSOCKET_SINK = 3;
    private static final int MUX_BUFFER_FACTORY = 4;
    private static final int MUX_INPUT_BUFFER = 5;
    private static final int MUX_PENDING = 6;
    private static final int MUX_PROXY = 7;
    private static final int MUX_GRPC = 8;
    private static final int MUX_GRPC_WEB = 9;
    private static final int MUX_GRPC_STATUS = 10;
    private static final int MUX_OUTPUT_CLOSED = 11;
    private static final int MUX_FORMAT = 12;
    private static final int MUX_RAW_BINARY = 13;
    private static final int MUX_DEMAND = 14;
    private static final int MUX_PAUSED = 15;
    private static final int MUX_DRAINING = 16;
    private static final int MUX_STATE_LEN = 17;
    private static final int WS_SESSION = 0;
    private static final int WS_MUX = 1;
    private static final int WS_RESULT = 2;
    private static final int WS_FINISHED = 3;
    private static final int WS_INPUT_SUBSCRIPTION = 4;
    private static final int WS_OUTPUT_SUBSCRIPTION = 5;
    private static final int WS_INBOUND_QUEUE = 6;
    private static final int WS_INBOUND_DRAINING = 7;
    private static final int WS_INBOUND_COMPLETE = 8;
    private static final int WS_STATE_LEN = 9;

    private volatile Object connector;
    private volatile boolean shutdown;
    private volatile ExecutorService sharedExecutor;
    private volatile Scheduler sharedScheduler;
    private static volatile Method webFluxStatusCodeMethod;
    private final Map<String, Object[]> channels = new HashMap<>();
    private final Map muxStates = Collections.synchronizedMap(new IdentityHashMap());

    private Scheduler blockingScheduler() {
        Scheduler current = sharedScheduler;
        if (current != null) return current;
        synchronized (this) {
            if (sharedScheduler == null) {
                int workers = Math.max(4, Math.min(16, Runtime.getRuntime().availableProcessors() * 2));
                ClassLoader bridgeLoader = NoOneWebFluxStreamBridge.class.getClassLoader();
                ClassLoader currentLoader = Thread.currentThread().getContextClassLoader();
                final ClassLoader applicationLoader = bridgeLoader != null ? bridgeLoader : currentLoader;
                ThreadPoolExecutor pool = new ThreadPoolExecutor(
                        workers,
                        workers,
                        60L,
                        TimeUnit.SECONDS,
                        new LinkedBlockingQueue<Runnable>(256),
                        task -> {
                            Thread thread = new Thread(task, "reactor-bridge-worker");
                            thread.setDaemon(true);
                            thread.setContextClassLoader(applicationLoader);
                            return thread;
                        });
                pool.allowCoreThreadTimeOut(true);
                sharedExecutor = pool;
                sharedScheduler = Schedulers.fromExecutorService(pool);
            }
            return sharedScheduler;
        }
    }

    private <T> Mono<T> subscribeBlocking(Mono<T> source) {
        return source.subscribeOn(blockingScheduler());
    }

    @Override
    public boolean equals(Object value) {
        if (!(value instanceof Object[])) return super.equals(value);
        Object[] command = (Object[]) value;
        if (command.length == 0 || !(command[0] instanceof String)) return false;
        String action = (String) command[0];
        if ("init".equals(action)) return command.length == 2 && init(command[1]);
        if ("is_stream".equals(action)) return command.length == 2 && isStream(command[1]);
        if ("handle_duplex".equals(action)) return command.length == 6 && handleDuplex(
                (byte[]) command[1], command[2], (Object[]) command[4], (Object[]) command[5]);
        if ("handle".equals(action)) return command.length == 3 && handle(command[1], command[2]);
        if ("shutdown".equals(action)) {
            shutdown();
            return true;
        }
        return false;
    }

    private boolean init(Object value) {
        if (value == null) return false;
        connector = value;
        shutdown = false;
        return true;
    }

    private boolean isStream(Object value) {
        if (shutdown || !(value instanceof ServerWebExchange)) return false;
        ServerWebExchange exchange = (ServerWebExchange) value;
        HttpHeaders headers = exchange.getRequest().getHeaders();
        String upgrade = headers.getFirst("X-NNEP-Upgrade");
        String contentType = headers.getFirst(HttpHeaders.CONTENT_TYPE);
        return (upgrade != null && upgrade.length() >= 102) || isGrpc(contentType);
    }

    private boolean handle(Object value, Object holder) {
        if (shutdown || !(value instanceof ServerWebExchange) || !(holder instanceof Object[])) return false;
        Object[] out = (Object[]) holder;
        if (out.length == 0) return false;
        ServerWebExchange exchange = (ServerWebExchange) value;
        if (exchange instanceof WebSocketSession) {
            out[0] = openWebSocket((WebSocketSession) exchange);
            return out[0] instanceof Mono;
        }
        out[0] = handleStream(exchange);
        return out[0] instanceof Mono;
    }

    private Mono<Void> handleStream(ServerWebExchange exchange) {
        byte[] upgrade = decodeBase64Url(exchange.getRequest().getHeaders().getFirst("X-NNEP-Upgrade"));
        if (upgrade == null || upgrade.length < MIN_STATELESS_FRAME || upgrade.length > MAX_FRAME) {
            return writeStatus(exchange, 403, null);
        }
        Executor eventLoop = exchangeEventLoop(exchange);
        Mono<Boolean> verified = invokeUpgradeHandshake(upgrade);
        if (eventLoop != null) {
            verified = verified.publishOn(Schedulers.fromExecutor(eventLoop));
        }
        return verified
                .flatMap(accepted -> finishUpgrade(Boolean.TRUE.equals(accepted), exchange, eventLoop))
                .onErrorResume(error -> deferOnEventLoop(eventLoop, () -> writeStatus(exchange, 403, null)));
    }

    private Mono<Void> finishUpgrade(boolean accepted, ServerWebExchange exchange, Executor eventLoop) {
        if (!accepted) return writeStatus(exchange, 403, null);
        if (isWebSocket(exchange)) return handleWebSocket(exchange);
        String contentType = exchange.getRequest().getHeaders().getFirst(HttpHeaders.CONTENT_TYPE);
        if (!isGrpc(contentType)) return writeStatus(exchange, 400, null);
        return handleDuplex(exchange, "application/grpc-web+nnep".equalsIgnoreCase(mediaType(contentType)), eventLoop);
    }

    private Object[] openSessionMux() {
        try {
            return openMux("websocket", null, false);
        } catch (Exception error) {
            throw new IllegalStateException(error);
        }
    }

    private Mono<Void> openWebSocket(WebSocketSession session) {
        // Open the in-memory mux synchronously so Reactor Netty 0.7 subscribes to
        // session.receive() immediately on upgrade instead of dropping early client frames.
        Object[] mux;
        try {
            mux = openSessionMux();
        } catch (Throwable error) {
            return Mono.error(error);
        }
        return handleWebSocket(session, mux);
    }

    private boolean handleDuplex(byte[] wire, Object value, Object[] format, Object[] ack) {
        if (shutdown || !(value instanceof ServerWebExchange) || format == null || format.length <= FMT_STATUS
                || ack == null || ack.length == 0 || wire == null) return false;
        ServerWebExchange exchange = (ServerWebExchange) value;
        String channel = null;
        Object[] mux = null;
        try {
            int now = (int) (System.currentTimeMillis() / 1000L);
            Object[] chOut = new Object[1];
            if (wire.length >= MIN_DUPLEX_UP_FRAME) {
                boolean duplexUp = connector.equals(new Object[]{"mux_duplex_up", wire, Integer.valueOf(now), chOut});
                if (duplexUp) {
                    String chHex = chOut[0] instanceof String ? (String) chOut[0] : null;
                    Object[] st = null;
                    if (chHex != null) {
                        synchronized (channels) {
                            st = channels.get(chHex);
                        }
                    }
                    int ackStatus = (st != null && Boolean.TRUE.equals(st[MUX_RAW_BINARY])
                            && (formatStatus(format) <= 0 || formatStatus(format) == 200)) ? 204 : 200;
                    ack[0] = writeStatus(exchange, ackStatus, null);
                    return true;
                }
                if (chOut[0] != null) {
                    ack[0] = writeStatus(exchange, 403, null);
                    return true;
                }
            }
            if (wire.length < MIN_STATELESS_FRAME) return false;
            mux = new Object[MUX_STATE_LEN];
            mux[MUX_CLOSED] = Boolean.FALSE;
            mux[MUX_PENDING] = new ArrayDeque<Object>();
            mux[MUX_GRPC] = Boolean.FALSE;
            mux[MUX_GRPC_WEB] = Boolean.FALSE;
            mux[MUX_GRPC_STATUS] = "0";
            mux[MUX_OUTPUT_CLOSED] = Boolean.FALSE;
            mux[MUX_FORMAT] = format;
            mux[MUX_DEMAND] = new AtomicLong(0L);
            mux[MUX_PAUSED] = Boolean.FALSE;
            mux[MUX_DRAINING] = Boolean.FALSE;
            Object proxy = java.lang.reflect.Proxy.newProxyInstance(getClass().getClassLoader(), new Class[]{Runnable.class}, this);
            mux[MUX_PROXY] = proxy;
            muxStates.put(proxy, mux);
            Object[] idHolder = new Object[1];
            boolean formatAllowsRaw = "raw_body".equalsIgnoreCase(carrier(format)) && "raw".equalsIgnoreCase(encoding(format));
            Object[] rawOut = new Object[]{Boolean.valueOf(formatAllowsRaw), null};
            if (!connector.equals(new Object[]{"mux_open_duplex", wire, Integer.valueOf(now), idHolder, proxy, rawOut})
                    || !(idHolder[0] instanceof String)) {
                muxStates.remove(proxy);
                return false;
            }
            String sid = (String) idHolder[0];
            channel = rawOut[1] instanceof String ? (String) rawOut[1] : sid;
            mux[MUX_SESSION_ID] = sid;
            boolean raw = Boolean.TRUE.equals(rawOut[0]) && formatAllowsRaw;
            mux[MUX_RAW_BINARY] = Boolean.valueOf(raw);
            synchronized (channels) {
                channels.put(channel, mux);
            }
            ack[0] = writeDuplex(exchange, mux, format, raw);
            return true;
        } catch (Throwable error) {
            ack[0] = null;
            if (channel != null && mux != null) releaseChannel(channel, mux);
            if (mux != null) detachDuplex(mux);
            throw error instanceof RuntimeException ? (RuntimeException) error : new IllegalStateException(error);
        }
    }

    private boolean reserveDuplex(String channel) {
        synchronized (channels) {
            if (channels.containsKey(channel)) return false;
            channels.put(channel, null);
            return true;
        }
    }

    private static Object sessionId(Object[] mux) { return mux[MUX_SESSION_ID]; }
    private static boolean closed(Object[] mux) { return ((Boolean) mux[MUX_CLOSED]).booleanValue(); }
    private static boolean grpc(Object[] mux) { return ((Boolean) mux[MUX_GRPC]).booleanValue(); }
    private static boolean grpcWeb(Object[] mux) { return ((Boolean) mux[MUX_GRPC_WEB]).booleanValue(); }
    private static boolean outputClosed(Object[] mux) { return ((Boolean) mux[MUX_OUTPUT_CLOSED]).booleanValue(); }
    private static Object[] format(Object[] mux) { return (Object[]) mux[MUX_FORMAT]; }
    private static Object proxy(Object[] mux) { return mux[MUX_PROXY]; }
    private static ArrayDeque pending(Object[] mux) { return (ArrayDeque) mux[MUX_PENDING]; }
    private static String status(Object[] mux) {
        return mux[MUX_GRPC_STATUS] instanceof String ? (String) mux[MUX_GRPC_STATUS] : "0";
    }
    private static String carrier(Object[] format) { return String.valueOf(format[FMT_CARRIER]); }
    private static String encoding(Object[] format) { return String.valueOf(format[FMT_ENCODING]); }
    private static String prefix(Object[] format) { return String.valueOf(format[FMT_PREFIX]); }
    private static String suffix(Object[] format) { return String.valueOf(format[FMT_SUFFIX]); }
    private static String[] headers(Object[] format) { return (String[]) format[FMT_HEADERS]; }
    private static int formatStatus(Object[] format) { return ((Number) format[FMT_STATUS]).intValue(); }

    private Object[] expandDuplexState(Object[] mux, Object[] format) {
        Object[] expanded = new Object[MUX_STATE_LEN];
        System.arraycopy(mux, 0, expanded, 0, Math.min(mux.length, expanded.length));
        expanded[MUX_FORMAT] = format;
        Object proxy = proxy(expanded);
        synchronized (muxStates) {
            muxStates.remove(proxy);
            muxStates.put(proxy, expanded);
        }
        return expanded;
    }

    private Mono<Void> writeDuplex(ServerWebExchange exchange, Object[] mux, Object[] format, boolean rawBinary) {
        int statusCode = formatStatus(format);
        setWebFluxStatusCode(exchange.getResponse(), statusCode);
        HttpHeaders responseHeaders = exchange.getResponse().getHeaders();
        responseHeaders.set(HttpHeaders.CONTENT_TYPE, rawBinary ? "application/octet-stream" : "text/event-stream");
        responseHeaders.set(HttpHeaders.CACHE_CONTROL, "no-store, no-transform");
        responseHeaders.set("X-Accel-Buffering", "no");
        String[] custom = headers(format);
        for (int i = 0; custom != null && i + 1 < custom.length; i += 2) {
            if (!reservedStreamHeader(custom[i])) responseHeaders.set(custom[i], custom[i + 1]);
        }
        Flux<org.reactivestreams.Publisher<DataBuffer>> chunks = Flux.<org.reactivestreams.Publisher<DataBuffer>>create(
                sink -> attachMux(mux, sink, exchange.getResponse().bufferFactory(), false),
                FluxSink.OverflowStrategy.BUFFER);
        if (!rawBinary) {
            Flux<org.reactivestreams.Publisher<DataBuffer>> padding = Flux.<org.reactivestreams.Publisher<DataBuffer>>just(
                    Mono.just(exchange.getResponse().bufferFactory().wrap(ssePaddingRecord())));
            chunks = Flux.concat(padding, chunks);
        }
        return exchange.getResponse().writeAndFlushWith(chunks).doFinally(signal -> detachDuplex(mux));
    }

    private static byte[] ssePaddingRecord() {
        byte[] rec = new byte[4100];
        rec[0] = ':';
        rec[1] = ' ';
        for (int i = 2; i < 4098; i++) rec[i] = ' ';
        rec[4098] = '\n';
        rec[4099] = '\n';
        return rec;
    }

    private void releaseChannel(String channel, Object[] mux) {
        synchronized (channels) {
            if (channels.get(channel) == mux) channels.remove(channel);
        }
    }

    private void detachDuplex(Object[] mux) {
        if (mux == null) return;
        String sessionId;
        Object proxyObj;
        synchronized (mux) {
            if (closed(mux)) return;
            mux[MUX_CLOSED] = Boolean.TRUE;
            sessionId = sessionId(mux) instanceof String ? (String) sessionId(mux) : null;
            proxyObj = proxy(mux);
        }
        closeOutput(mux);
        muxStates.remove(proxyObj, mux);
        String channel = findChannel(mux);
        if (channel != null) releaseChannel(channel, mux);
        if (sessionId != null && connector != null) {
            try {
                if (shutdown) connector.equals(new Object[]{"mux_close", sessionId});
                else connector.equals(new Object[]{"mux_detach", sessionId, proxyObj});
            } catch (Throwable ignored) {}
        }
    }

    private void closeDuplex(Object[] mux) {
        String channel = findChannel(mux);
        if (channel != null) closeChannel(channel);
        closeMux(mux);
    }

    private String findChannel(Object[] mux) {
        synchronized (channels) {
            for (Map.Entry<String, Object[]> entry : channels.entrySet()) {
                if (entry.getValue() == mux) return entry.getKey();
            }
        }
        return null;
    }

    private static boolean reservedStreamHeader(String name) {
        if (name == null) return true;
        String normalized = name.toLowerCase(Locale.ENGLISH);
        return "content-type".equals(normalized) || "content-length".equals(normalized)
                || "transfer-encoding".equals(normalized) || "cache-control".equals(normalized)
                || "connection".equals(normalized);
    }

    private static byte[] encodeHex(byte[] value) {
        byte[] digits = new byte[]{'0', '1', '2', '3', '4', '5', '6', '7', '8', '9', 'a', 'b', 'c', 'd', 'e', 'f'};
        byte[] output = new byte[value.length * 2];
        for (int i = 0; i < value.length; i++) {
            output[i * 2] = digits[(value[i] >>> 4) & 15];
            output[i * 2 + 1] = digits[value[i] & 15];
        }
        return output;
    }

    private static boolean hasLineBreak(byte[] bytes) {
        for (int i = 0; i < bytes.length; i++) {
            if (bytes[i] == '\n' || bytes[i] == '\r') return true;
        }
        return false;
    }

    private static byte[] sseRecord(byte[] frame, Object[] format) {
        String encoding = encoding(format);
        String carrier = carrier(format);
        boolean isTemplate = "template".equalsIgnoreCase(carrier);
        boolean encodedCarrier = isTemplate
                || ("raw_body".equalsIgnoreCase(carrier) && !"raw".equalsIgnoreCase(encoding));
        byte[] encoded;
        if (encodedCarrier && "base64".equalsIgnoreCase(encoding)) encoded = encodeBase64(frame, false);
        else if (encodedCarrier && "hex".equalsIgnoreCase(encoding)) encoded = encodeHex(frame);
        else encoded = encodeBase64(frame, true);
        if (!isTemplate) {
            byte[] record = new byte[6 + encoded.length + 2];
            record[0] = 'd'; record[1] = 'a'; record[2] = 't'; record[3] = 'a'; record[4] = ':'; record[5] = ' ';
            System.arraycopy(encoded, 0, record, 6, encoded.length);
            record[6 + encoded.length] = '\n';
            record[7 + encoded.length] = '\n';
            return record;
        }
        byte[] prefix = prefix(format).getBytes(java.nio.charset.StandardCharsets.UTF_8);
        byte[] suffix = suffix(format).getBytes(java.nio.charset.StandardCharsets.UTF_8);
        if (!hasLineBreak(prefix) && !hasLineBreak(suffix)) {
            int total = prefix.length + encoded.length + suffix.length;
            byte[] record = new byte[6 + total + 2];
            record[0] = 'd'; record[1] = 'a'; record[2] = 't'; record[3] = 'a'; record[4] = ':'; record[5] = ' ';
            System.arraycopy(prefix, 0, record, 6, prefix.length);
            System.arraycopy(encoded, 0, record, 6 + prefix.length, encoded.length);
            System.arraycopy(suffix, 0, record, 6 + prefix.length + encoded.length, suffix.length);
            record[6 + total] = '\n';
            record[7 + total] = '\n';
            return record;
        }
        byte[] payload = new byte[prefix.length + encoded.length + suffix.length];
        System.arraycopy(prefix, 0, payload, 0, prefix.length);
        System.arraycopy(encoded, 0, payload, prefix.length, encoded.length);
        System.arraycopy(suffix, 0, payload, prefix.length + encoded.length, suffix.length);
        ByteArrayOutputStream output = new ByteArrayOutputStream(payload.length + 16);
        int start = 0;
        while (start <= payload.length) {
            int end = start;
            while (end < payload.length && payload[end] != '\r' && payload[end] != '\n') end++;
            output.write('d'); output.write('a'); output.write('t'); output.write('a'); output.write(':'); output.write(' ');
            output.write(payload, start, end - start);
            output.write('\n');
            if (end == payload.length) break;
            if (payload[end] == '\r' && end + 1 < payload.length && payload[end + 1] == '\n') end++;
            start = end + 1;
        }
        output.write('\n');
        return output.toByteArray();
    }

    private static byte[] encodeBase64(byte[] value, boolean url) {
        byte[] alphabet = (url
                ? "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
                : "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/")
                .getBytes(java.nio.charset.StandardCharsets.US_ASCII);
        int fullGroups = value.length / 3;
        int rem = value.length - fullGroups * 3;
        int outLen = fullGroups * 4 + (rem == 0 ? 0 : (url ? rem + 1 : 4));
        byte[] output = new byte[outLen];
        int in = 0;
        int out = 0;
        for (int g = 0; g < fullGroups; g++) {
            int first = value[in++] & 255;
            int second = value[in++] & 255;
            int third = value[in++] & 255;
            output[out++] = alphabet[first >>> 2];
            output[out++] = alphabet[((first & 3) << 4) | (second >>> 4)];
            output[out++] = alphabet[((second & 15) << 2) | (third >>> 6)];
            output[out++] = alphabet[third & 63];
        }
        if (rem > 0) {
            int first = value[in++] & 255;
            int second = rem > 1 ? value[in] & 255 : 0;
            output[out++] = alphabet[first >>> 2];
            output[out++] = alphabet[((first & 3) << 4) | (second >>> 4)];
            if (rem > 1) output[out++] = alphabet[(second & 15) << 2];
            else if (!url) output[out++] = '=';
            if (!url) output[out++] = '=';
        }
        return output;
    }

    private static boolean isWebSocket(ServerWebExchange exchange) {
        HttpHeaders headers = exchange.getRequest().getHeaders();
        String upgrade = headers.getFirst(HttpHeaders.UPGRADE);
        String connection = headers.getFirst(HttpHeaders.CONNECTION);
        return upgrade != null && "websocket".equalsIgnoreCase(upgrade.trim())
                && connection != null && connection.toLowerCase(Locale.ENGLISH).contains("upgrade");
    }

    private WebSocketHandler webSocketHandler() {
        return this::openWebSocket;
    }

    private Mono<Void> handleWebSocket(ServerWebExchange exchange) {
        Object strategy = exchange.getAttributes().get("org.springframework.web.reactive.socket.server.RequestUpgradeStrategy");
        if (!(strategy instanceof RequestUpgradeStrategy)) strategy = defaultUpgradeStrategy(exchange);
        if (!(strategy instanceof RequestUpgradeStrategy)) return writeStatus(exchange, 501, null);
        return new HandshakeWebSocketService((RequestUpgradeStrategy) strategy).handleRequest(exchange, webSocketHandler());
    }

    private RequestUpgradeStrategy defaultUpgradeStrategy(ServerWebExchange exchange) {
        Object rawRequest = unwrapReactiveMessage(exchange.getRequest());
        String requestType = rawRequest == null ? "" : rawRequest.getClass().getName();
        Object nativeRequest = nativeReactiveObject(exchange.getRequest(), "getNativeRequest");
        String nativeType = nativeRequest == null ? "" : nativeRequest.getClass().getName().toLowerCase(Locale.ENGLISH);
        String strategy = null;
        if (nativeType.contains("reactor.netty5.")) {
            strategy = "ReactorNetty2RequestUpgradeStrategy";
        } else if ("org.springframework.http.server.reactive.ReactorServerHttpRequest".equals(requestType)
                || nativeType.contains("reactor.netty.") || nativeType.contains("reactor.ipc.netty.")) {
            strategy = "ReactorNettyRequestUpgradeStrategy";
        } else if (nativeType.contains("undertow")) {
            strategy = "UndertowRequestUpgradeStrategy";
        } else if (nativeType.contains("jetty")) {
            strategy = "JettyRequestUpgradeStrategy";
        } else if (nativeType.contains("catalina") || nativeType.contains("tomcat")) {
            strategy = "TomcatRequestUpgradeStrategy";
        }
        if (strategy == null) return null;
        try {
            ClassLoader loader = getClass().getClassLoader();
            Class<?> type = Class.forName("org.springframework.web.reactive.socket.server.upgrade." + strategy,
                    true, loader);
            if ("ReactorNettyRequestUpgradeStrategy".equals(strategy)) {
                RequestUpgradeStrategy configured = createReactorNettyUpgradeStrategy(
                        type, "reactor.netty.http.server.WebsocketServerSpec", loader);
                if (configured != null) return configured;
            } else if ("ReactorNetty2RequestUpgradeStrategy".equals(strategy)) {
                RequestUpgradeStrategy configured = createReactorNettyUpgradeStrategy(
                        type, "reactor.netty5.http.server.WebsocketServerSpec", loader);
                if (configured != null) return configured;
            }
            RequestUpgradeStrategy instance = (RequestUpgradeStrategy) type.getConstructor(new Class[0])
                    .newInstance(new Object[0]);
            configureUpgradeStrategyMaxFrame(instance);
            return instance;
        } catch (Throwable error) {
            return null;
        }
    }

    private static RequestUpgradeStrategy createReactorNettyUpgradeStrategy(Class<?> strategyType,
                                                                            String specClassName,
                                                                            ClassLoader loader) {
        try {
            Class<?> specType = Class.forName(specClassName, true, loader);
            Method builderMethod = specType.getMethod("builder", new Class[0]);
            Object probeBuilder = builderMethod.invoke(null, new Object[0]);
            Method maxFrameMethod = findPublicMethod(probeBuilder.getClass(), "maxFramePayloadLength",
                    new Class[]{Integer.TYPE});
            if (maxFrameMethod == null) return null;
            maxFrameMethod.invoke(probeBuilder, new Object[]{Integer.valueOf(MAX_FRAME)});
            Supplier<Object> supplier = () -> createReactorWebsocketSpecBuilder(builderMethod, maxFrameMethod);
            return (RequestUpgradeStrategy) strategyType.getConstructor(new Class[]{Supplier.class})
                    .newInstance(new Object[]{supplier});
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static Object createReactorWebsocketSpecBuilder(Method builderMethod, Method maxFrameMethod) {
        try {
            Object builder = builderMethod.invoke(null, new Object[0]);
            Object updated = maxFrameMethod.invoke(builder, new Object[]{Integer.valueOf(MAX_FRAME)});
            return updated != null ? updated : builder;
        } catch (Throwable error) {
            throw error instanceof RuntimeException ? (RuntimeException) error : new IllegalStateException(error);
        }
    }

    private static void configureUpgradeStrategyMaxFrame(Object strategy) {
        if (strategy == null) return;
        String[] methodNames = new String[]{"setMaxFramePayloadLength", "setMaxBinaryMessageBufferSize"};
        Class<?>[][] paramVariants = new Class<?>[][]{
                new Class<?>[]{Integer.class},
                new Class<?>[]{Integer.TYPE}
        };
        for (int i = 0; i < methodNames.length; i++) {
            for (int j = 0; j < paramVariants.length; j++) {
                try {
                    Method method = findPublicMethod(strategy.getClass(), methodNames[i], paramVariants[j]);
                    if (method != null) {
                        method.invoke(strategy, new Object[]{Integer.valueOf(MAX_FRAME)});
                        return;
                    }
                } catch (Throwable ignored) {
                }
            }
        }
    }

    private static Method findPublicMethod(Class<?> startType, String name, Class<?>[] parameterTypes) {
        if (startType == null) return null;
        ArrayDeque<Class<?>> queue = new ArrayDeque<Class<?>>();
        Set<Class<?>> visited = new HashSet<Class<?>>();
        queue.add(startType);
        while (!queue.isEmpty()) {
            Class<?> current = queue.pollFirst();
            if (current == null || !visited.add(current)) continue;
            if (Modifier.isPublic(current.getModifiers())) {
                try {
                    Method method = current.getMethod(name, parameterTypes);
                    if (Modifier.isPublic(method.getDeclaringClass().getModifiers())) return method;
                } catch (Throwable ignored) {
                }
            }
            Class<?>[] interfaces = current.getInterfaces();
            for (int i = 0; i < interfaces.length; i++) queue.addLast(interfaces[i]);
            if (current.getSuperclass() != null) queue.addLast(current.getSuperclass());
        }
        try {
            Method fallback = startType.getMethod(name, parameterTypes);
            fallback.setAccessible(true);
            return fallback;
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static Object invokeNoArg(Object target, String methodName) {
        if (target == null) return null;
        try {
            Method method = findPublicMethod(target.getClass(), methodName, new Class[0]);
            if (method == null) return null;
            return method.invoke(target, new Object[0]);
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static Object unwrapReactiveMessage(Object message) {
        Object current = message;
        for (int depth = 0; current != null && depth < 16; depth++) {
            Object delegate = invokeNoArg(current, "getDelegate");
            if (delegate == null || delegate == current) break;
            current = delegate;
        }
        return current;
    }

    private static Object nativeReactiveObject(Object message, String accessorName) {
        Object unwrapped = unwrapReactiveMessage(message);
        if (unwrapped == null) return null;
        return invokeNoArg(unwrapped, accessorName);
    }

    private static Executor exchangeEventLoop(ServerWebExchange exchange) {
        if (exchange == null) return null;
        Object nativeObj = nativeReactiveObject(exchange.getResponse(), "getNativeResponse");
        if (nativeObj == null) nativeObj = nativeReactiveObject(exchange.getRequest(), "getNativeRequest");
        if (nativeObj == null) return null;
        Object channel = invokeNoArg(nativeObj, "channel");
        if (channel == null) {
            Object[] holder = new Object[1];
            try {
                Method withConnection = findPublicMethod(nativeObj.getClass(), "withConnection",
                        new Class[]{Consumer.class});
                if (withConnection != null) {
                    Consumer<Object> consumer = conn -> holder[0] = invokeNoArg(conn, "channel");
                    withConnection.invoke(nativeObj, new Object[]{consumer});
                    channel = holder[0];
                }
            } catch (Throwable ignored) {
            }
        }
        if (channel == null) return null;
        Object eventLoop = invokeNoArg(channel, "eventLoop");
        return eventLoop instanceof Executor ? (Executor) eventLoop : null;
    }

    private static boolean isInEventLoop(Executor eventLoop) {
        return eventLoop != null && Boolean.TRUE.equals(invokeNoArg(eventLoop, "inEventLoop"));
    }

    private static Mono<Void> deferOnEventLoop(Executor eventLoop, Supplier<Mono<Void>> supplier) {
        Mono<Void> deferred = Mono.defer(supplier);
        if (eventLoop == null || isInEventLoop(eventLoop)) return deferred;
        return deferred.subscribeOn(Schedulers.fromExecutor(eventLoop));
    }

    private Mono<Void> handleWebSocket(WebSocketSession session, Object[] mux) {
        return Mono.<Void>create(sink -> {
            Object[] state = new Object[WS_STATE_LEN];
            state[WS_SESSION] = session;
            state[WS_MUX] = mux;
            state[WS_RESULT] = sink;
            state[WS_FINISHED] = new AtomicBoolean();
            state[WS_INPUT_SUBSCRIPTION] = Disposables.swap();
            state[WS_OUTPUT_SUBSCRIPTION] = Disposables.swap();
            state[WS_INBOUND_QUEUE] = new ArrayDeque<byte[]>();
            state[WS_INBOUND_DRAINING] = Boolean.FALSE;
            state[WS_INBOUND_COMPLETE] = Boolean.FALSE;
            sink.onDispose(() -> disposeWebSocketStream(state));
            startWebSocketStream(state);
        });
    }

    // Reactor Netty releases inbound frames as soon as onNext returns, so payload
    // bytes must be copied before handing the frame to the blocking scheduler.
    private void acceptWebSocketMessage(Object[] state, WebSocketMessage message) {
        WebSocketSession session = (WebSocketSession) state[WS_SESSION];
        DataBuffer payload = message.getPayload();
        boolean releasePayload = !transportReleasesInboundFrames(session);
        byte[] wire;
        try {
            if (message.getType() != WebSocketMessage.Type.BINARY) return;
            int length = payload.readableByteCount();
            if (length < MIN_FRAME || length > MAX_FRAME) return;
            wire = new byte[length];
            payload.read(wire);
        } catch (Throwable error) {
            failWebSocketStream(state, error);
            return;
        } finally {
            if (releasePayload) DataBufferUtils.release(payload);
        }
        enqueueWebSocketFrame(state, wire);
    }

    private static boolean transportReleasesInboundFrames(WebSocketSession session) {
        for (Class<?> type = session.getClass(); type != null; type = type.getSuperclass()) {
            if ("org.springframework.web.reactive.socket.adapter.ReactorNettyWebSocketSession".equals(type.getName())) {
                return true;
            }
        }
        return false;
    }

    @SuppressWarnings("unchecked")
    private void startWebSocketStream(Object[] state) {
        WebSocketSession session = (WebSocketSession) state[WS_SESSION];
        Object[] mux = (Object[]) state[WS_MUX];
        Disposable inputSubscription = session.receive().subscribe(
                message -> acceptWebSocketMessage(state, message),
                error -> failWebSocketStream(state, error),
                () -> completeWebSocketInput(state));
        ((Disposable.Swap) state[WS_INPUT_SUBSCRIPTION]).update(inputSubscription);
        if (((AtomicBoolean) state[WS_FINISHED]).get()) return;
        Flux<WebSocketMessage> outbound = Flux.<WebSocketMessage>create(
                sink -> attachMux(mux, sink, session.bufferFactory(), true, () -> cancelWebSocketOutput(state)),
                FluxSink.OverflowStrategy.BUFFER);
        Disposable outputSubscription = session.send(outbound).subscribe(
                null, error -> failWebSocketStream(state, error), () -> completeWebSocketOutput(state));
        ((Disposable.Swap) state[WS_OUTPUT_SUBSCRIPTION]).update(outputSubscription);
    }

    @SuppressWarnings("unchecked")
    private void enqueueWebSocketFrame(Object[] state, byte[] wire) {
        boolean schedule;
        synchronized (state) {
            if (((AtomicBoolean) state[WS_FINISHED]).get()) return;
            ((ArrayDeque<byte[]>) state[WS_INBOUND_QUEUE]).addLast(wire);
            schedule = !Boolean.TRUE.equals(state[WS_INBOUND_DRAINING]);
            if (schedule) state[WS_INBOUND_DRAINING] = Boolean.TRUE;
        }
        if (schedule) scheduleWebSocketDrain(state);
    }

    @SuppressWarnings("unchecked")
    private void completeWebSocketInput(Object[] state) {
        boolean schedule;
        synchronized (state) {
            if (((AtomicBoolean) state[WS_FINISHED]).get()) return;
            state[WS_INBOUND_COMPLETE] = Boolean.TRUE;
            schedule = !Boolean.TRUE.equals(state[WS_INBOUND_DRAINING]);
            if (schedule) state[WS_INBOUND_DRAINING] = Boolean.TRUE;
        }
        if (schedule) scheduleWebSocketDrain(state);
    }

    private void scheduleWebSocketDrain(Object[] state) {
        try {
            blockingScheduler().schedule(() -> drainWebSocketInput(state));
        } catch (Throwable error) {
            failWebSocketStream(state, error);
        }
    }

    @SuppressWarnings("unchecked")
    private void drainWebSocketInput(Object[] state) {
        Object[] mux = (Object[]) state[WS_MUX];
        while (true) {
            byte[] wire;
            boolean complete = false;
            synchronized (state) {
                if (((AtomicBoolean) state[WS_FINISHED]).get()) {
                    ((ArrayDeque<byte[]>) state[WS_INBOUND_QUEUE]).clear();
                    state[WS_INBOUND_DRAINING] = Boolean.FALSE;
                    return;
                }
                ArrayDeque<byte[]> queue = (ArrayDeque<byte[]>) state[WS_INBOUND_QUEUE];
                wire = queue.pollFirst();
                if (wire == null) {
                    state[WS_INBOUND_DRAINING] = Boolean.FALSE;
                    complete = Boolean.TRUE.equals(state[WS_INBOUND_COMPLETE]);
                }
            }
            if (wire == null) {
                if (complete) closeMux(mux);
                return;
            }
            try {
                feedMux(mux, wire);
            } catch (Throwable error) {
                failWebSocketStream(state, error);
                return;
            }
        }
    }

    @SuppressWarnings("unchecked")
    private void completeWebSocketOutput(Object[] state) {
        if (!((AtomicBoolean) state[WS_FINISHED]).compareAndSet(false, true)) return;
        closeMux((Object[]) state[WS_MUX]);
        ((Disposable.Swap) state[WS_INPUT_SUBSCRIPTION]).dispose();
        ((MonoSink<Void>) state[WS_RESULT]).success();
    }

    @SuppressWarnings("unchecked")
    private void cancelWebSocketOutput(Object[] state) {
        if (((AtomicBoolean) state[WS_FINISHED]).get()) return;
        closeMux((Object[]) state[WS_MUX]);
        ((Disposable.Swap) state[WS_INPUT_SUBSCRIPTION]).dispose();
    }

    @SuppressWarnings("unchecked")
    private void failWebSocketStream(Object[] state, Throwable error) {
        if (!((AtomicBoolean) state[WS_FINISHED]).compareAndSet(false, true)) return;
        clearWebSocketInbound(state);
        closeMux((Object[]) state[WS_MUX]);
        ((Disposable.Swap) state[WS_INPUT_SUBSCRIPTION]).dispose();
        ((Disposable.Swap) state[WS_OUTPUT_SUBSCRIPTION]).dispose();
        ((MonoSink<Void>) state[WS_RESULT]).error(error);
    }

    @SuppressWarnings("unchecked")
    private void disposeWebSocketStream(Object[] state) {
        if (!((AtomicBoolean) state[WS_FINISHED]).compareAndSet(false, true)) return;
        clearWebSocketInbound(state);
        closeMux((Object[]) state[WS_MUX]);
        ((Disposable.Swap) state[WS_INPUT_SUBSCRIPTION]).dispose();
        ((Disposable.Swap) state[WS_OUTPUT_SUBSCRIPTION]).dispose();
    }

    @SuppressWarnings("unchecked")
    private static void clearWebSocketInbound(Object[] state) {
        synchronized (state) {
            ((ArrayDeque<byte[]>) state[WS_INBOUND_QUEUE]).clear();
            state[WS_INBOUND_DRAINING] = Boolean.FALSE;
        }
    }

    private Object[] openGrpcMux(boolean grpcWeb) {
        try {
            return openMux("grpc", null, grpcWeb);
        } catch (Exception error) {
            throw new IllegalStateException(error);
        }
    }

    private Mono<Void> handleDuplex(ServerWebExchange exchange, boolean grpcWeb, Executor eventLoop) {
        Mono<Object[]> opened = subscribeBlocking(Mono.fromCallable(() -> openGrpcMux(grpcWeb)));
        if (eventLoop != null) {
            opened = opened.publishOn(Schedulers.fromExecutor(eventLoop));
        }
        return opened
                .flatMap(mux -> writeMux(exchange, mux))
                .onErrorResume(error -> deferOnEventLoop(eventLoop, () -> writeStatus(exchange, 403, null)));
    }

    private Mono<Void> writeMux(ServerWebExchange exchange, Object[] mux) {
        setWebFluxStatusCode(exchange.getResponse(), 200);
        exchange.getResponse().getHeaders().set(HttpHeaders.CONTENT_TYPE,
                exchange.getRequest().getHeaders().getFirst(HttpHeaders.CONTENT_TYPE));
        exchange.getResponse().getHeaders().set(HttpHeaders.CACHE_CONTROL, "no-store, no-transform");
        exchange.getResponse().getHeaders().set("X-Accel-Buffering", "no");
        exchange.getResponse().getHeaders().set("Trailer", "grpc-status");
        if (!grpcWeb(mux)) configureGrpcTrailers(exchange, mux);
        Flux<org.reactivestreams.Publisher<DataBuffer>> chunks = Flux.<org.reactivestreams.Publisher<DataBuffer>>create(sink -> {
            attachMux(mux, sink, exchange.getResponse().bufferFactory(), false);
            exchange.getRequest().getBody().concatMap(buffer -> {
                byte[] bytes = new byte[buffer.readableByteCount()];
                buffer.read(bytes);
                DataBufferUtils.release(buffer);
                return subscribeBlocking(Mono.fromCallable(() -> Integer.valueOf(feedRecords(mux, bytes, true))));
            }).doOnNext(result -> {
                int code = result.intValue();
                if (code == -2) throw new IllegalArgumentException("13");
                if (code < 0) throw new IllegalArgumentException("3");
            }).then().subscribe(null, error -> {
                if (error instanceof IllegalArgumentException) {
                    completeInput(mux);
                    setGrpcStatus(mux, error.getMessage());
                    closeOutput(mux);
                    return;
                }
                sink.error(error);
                closeMux(mux);
            }, () -> {
                if (!completeInput(mux)) setGrpcStatus(mux, "3");
                closeOutput(mux);
            });
        }, FluxSink.OverflowStrategy.BUFFER).doFinally(signal -> closeMux(mux));
        return exchange.getResponse().writeAndFlushWith(chunks);
    }

    private void configureGrpcTrailers(ServerWebExchange exchange, Object[] mux) {
        try {
            Object nativeResponse = nativeReactiveObject(exchange.getResponse(), "getNativeResponse");
            if (nativeResponse == null) return;
            Method trailerAccessor = findPublicMethod(nativeResponse.getClass(), "trailerHeaders",
                    new Class[]{Consumer.class});
            if (trailerAccessor == null) return;
            Consumer<Object> consumer = headers -> {
                String status;
                synchronized (mux) {
                    status = status(mux);
                }
                try {
                    headers.getClass().getMethod("set", String.class, Object.class)
                            .invoke(headers, "grpc-status", status);
                } catch (Throwable ignored) {
                }
            };
            trailerAccessor.invoke(nativeResponse, consumer);
        } catch (Throwable ignored) {
        }
    }

    private static void setGrpcStatus(Object[] mux, String status) {
        if (mux == null || status == null) return;
        synchronized (mux) {
            mux[MUX_GRPC_STATUS] = status;
        }
    }

    private void closeChannel(String channel) {
        Object[] mux;
        synchronized (channels) {
            mux = channels.remove(channel);
        }
        closeMux(mux);
    }

    private static byte[] lengthRecord(byte[] frame, boolean grpc) {
        byte[] record = new byte[frame.length + (grpc ? 5 : 4)];
        int offset = grpc ? 1 : 0;
        record[offset] = (byte) (frame.length >>> 24);
        record[offset + 1] = (byte) (frame.length >>> 16);
        record[offset + 2] = (byte) (frame.length >>> 8);
        record[offset + 3] = (byte) frame.length;
        System.arraycopy(frame, 0, record, offset + 4, frame.length);
        return record;
    }

    private Object[] openMux(String transport, String channel, boolean grpcWeb) throws Exception {
        if (shutdown) throw new IOException("stream bridge is shut down");
        Object[] idHolder = new Object[1];
        Object[] mux = new Object[MUX_STATE_LEN];
        mux[MUX_CLOSED] = Boolean.FALSE;
        mux[MUX_PENDING] = new ArrayDeque<Object>();
        mux[MUX_GRPC] = Boolean.valueOf("grpc".equals(transport));
        mux[MUX_GRPC_WEB] = Boolean.valueOf(grpcWeb);
        mux[MUX_GRPC_STATUS] = "0";
        mux[MUX_OUTPUT_CLOSED] = Boolean.FALSE;
        mux[MUX_RAW_BINARY] = Boolean.FALSE;
        mux[MUX_DEMAND] = new AtomicLong(0L);
        mux[MUX_PAUSED] = Boolean.FALSE;
        mux[MUX_DRAINING] = Boolean.FALSE;
        Object proxy = java.lang.reflect.Proxy.newProxyInstance(getClass().getClassLoader(), new Class[]{Runnable.class}, this);
        mux[MUX_PROXY] = proxy;
        muxStates.put(proxy, mux);
        try {
            if (!connector.equals(new Object[]{"mux_open", transport, idHolder, proxy}) || !(idHolder[0] instanceof String)) {
                throw new IOException("mux_open rejected");
            }
            mux[MUX_SESSION_ID] = idHolder[0];
            return mux;
        } catch (Throwable error) {
            muxStates.remove(proxy);
            if (error instanceof RuntimeException) throw (RuntimeException) error;
            if (error instanceof Exception) throw (Exception) error;
            throw new IllegalStateException(error);
        }
    }

    private void feedMux(Object[] mux, byte[] wire) {
        if (!feedFrame(mux, wire)) closeOutput(mux);
    }

    private boolean feedFrame(Object[] mux, byte[] wire) {
        String sessionId;
        synchronized (mux) {
            if (closed(mux) || !(sessionId(mux) instanceof String)) return false;
            sessionId = (String) sessionId(mux);
        }
        try {
            return connector != null && connector.equals(new Object[]{"mux_feed", sessionId, wire,
                    Integer.valueOf((int) (System.currentTimeMillis() / 1000L))});
        } catch (Throwable error) {
            return false;
        }
    }

    private void closeMux(Object[] mux) {
        if (mux == null) return;
        String sessionId;
        synchronized (mux) {
            if (closed(mux)) return;
            mux[MUX_CLOSED] = Boolean.TRUE;
            sessionId = (String) sessionId(mux);
        }
        closeOutput(mux);
        muxStates.remove(proxy(mux), mux);
        if (sessionId != null && !shutdown) {
            try { connector.equals(new Object[]{"mux_close", sessionId}); } catch (Throwable ignored) { }
        }
    }

    private void attachMux(Object[] mux, FluxSink<?> sink, org.springframework.core.io.buffer.DataBufferFactory factory,
                           boolean webSocket) {
        attachMux(mux, sink, factory, webSocket, null);
    }

    private void attachMux(Object[] mux, FluxSink<?> sink, org.springframework.core.io.buffer.DataBufferFactory factory,
                           boolean webSocket, Runnable webSocketCancel) {
        if (sink == null) return;
        synchronized (mux) {
            mux[MUX_BUFFER_FACTORY] = factory;
            if (webSocket) mux[MUX_WEBSOCKET_SINK] = sink;
            else mux[MUX_HTTP_SINK] = sink;
        }
        boolean isDuplex = !webSocket && mux.length > MUX_FORMAT && format(mux) != null;
        sink.onCancel(() -> {
            if (webSocket && webSocketCancel != null) webSocketCancel.run();
            else if (isDuplex) detachDuplex(mux);
            else closeMux(mux);
        });
        if (!webSocket) sink.onDispose(() -> {
            if (isDuplex) detachDuplex(mux);
            else closeMux(mux);
        });
        sink.onRequest(n -> {
            AtomicLong demand = (AtomicLong) mux[MUX_DEMAND];
            if (demand != null && n > 0) {
                long prev;
                long next;
                do {
                    prev = demand.get();
                    next = prev > Long.MAX_VALUE - n ? Long.MAX_VALUE : prev + n;
                } while (!demand.compareAndSet(prev, next));
            }
            drainMux(mux);
        });
        drainMux(mux);
    }

    @SuppressWarnings("unchecked")
    private void drainMux(Object[] mux) {
        synchronized (mux) {
            if (Boolean.TRUE.equals(mux[MUX_DRAINING])
                    || (mux[MUX_HTTP_SINK] == null && mux[MUX_WEBSOCKET_SINK] == null)) return;
            mux[MUX_DRAINING] = Boolean.TRUE;
        }
        while (true) {
            FluxSink<org.reactivestreams.Publisher<DataBuffer>> httpSink = null;
            FluxSink<WebSocketMessage> webSocketSink = null;
            org.springframework.core.io.buffer.DataBufferFactory factory = null;
            byte[] trailerRecord = null;
            Object item = null;
            boolean terminal = false;
            boolean stopped = false;
            boolean resumeWritable = false;
            String sid = null;
            synchronized (mux) {
                httpSink = (FluxSink<org.reactivestreams.Publisher<DataBuffer>>) mux[MUX_HTTP_SINK];
                webSocketSink = (FluxSink<WebSocketMessage>) mux[MUX_WEBSOCKET_SINK];
                if (httpSink == null && webSocketSink == null) {
                    mux[MUX_DRAINING] = Boolean.FALSE;
                    stopped = true;
                } else {
                    ArrayDeque<Object> pending = pending(mux);
                    if (Boolean.TRUE.equals(mux[MUX_PAUSED]) && pending.size() <= BACKPRESSURE_LOW) {
                        mux[MUX_PAUSED] = Boolean.FALSE;
                        resumeWritable = true;
                        sid = sessionId(mux) instanceof String ? (String) sessionId(mux) : null;
                    }
                    Object head = pending.peek();
                    AtomicLong demand = (AtomicLong) mux[MUX_DEMAND];
                    if (head == null) {
                        mux[MUX_DRAINING] = Boolean.FALSE;
                        stopped = true;
                    } else if (head instanceof byte[]) {
                        long requested = demand == null ? Long.MAX_VALUE : demand.get();
                        if (requested <= 0L) {
                            mux[MUX_DRAINING] = Boolean.FALSE;
                            stopped = true;
                        } else {
                            item = pending.poll();
                            if (demand != null && requested != Long.MAX_VALUE) demand.decrementAndGet();
                            factory = (org.springframework.core.io.buffer.DataBufferFactory) mux[MUX_BUFFER_FACTORY];
                        }
                    } else {
                        item = pending.poll();
                        terminal = true;
                        if (httpSink != null && grpcWeb(mux)) {
                            factory = (org.springframework.core.io.buffer.DataBufferFactory) mux[MUX_BUFFER_FACTORY];
                            trailerRecord = grpcWebTrailer(status(mux));
                        }
                    }
                }
            }
            if (resumeWritable && sid != null && connector != null) {
                try { connector.equals(new Object[]{"mux_writable", sid, Boolean.TRUE}); } catch (Throwable ignored) { }
            }
            if (stopped) return;
            if (terminal) {
                try {
                    if (webSocketSink != null) webSocketSink.complete();
                    else {
                        if (trailerRecord != null) httpSink.next(Mono.just(factory.wrap(trailerRecord)));
                        httpSink.complete();
                    }
                } finally {
                    synchronized (mux) {
                        mux[MUX_DRAINING] = Boolean.FALSE;
                    }
                }
                return;
            }
            try {
                byte[] frame = (byte[]) item;
                if (webSocketSink != null) {
                    webSocketSink.next(new WebSocketMessage(WebSocketMessage.Type.BINARY, factory.wrap(frame)));
                } else {
                    byte[] outBytes;
                    if (mux.length > MUX_FORMAT && format(mux) != null) {
                        outBytes = Boolean.TRUE.equals(mux[MUX_RAW_BINARY]) ? frame : sseRecord(frame, format(mux));
                    } else {
                        outBytes = lengthRecord(frame, grpc(mux));
                    }
                    httpSink.next(Mono.just(factory.wrap(outBytes)));
                }
            } catch (Throwable error) {
                try {
                    if (webSocketSink != null) webSocketSink.error(error);
                    else httpSink.error(error);
                } finally {
                    synchronized (mux) {
                        mux[MUX_DRAINING] = Boolean.FALSE;
                    }
                }
                return;
            }
        }
    }

    private void closeOutput(Object[] mux) {
        synchronized (mux) {
            if (outputClosed(mux)) return;
            mux[MUX_OUTPUT_CLOSED] = Boolean.TRUE;
            pending(mux).add(mux);
        }
        drainMux(mux);
    }

    private static byte[] grpcWebTrailer(String status) {
        byte[] trailer = ("grpc-status: " + (status == null ? "0" : status) + "\r\n\r\n")
                .getBytes(java.nio.charset.StandardCharsets.US_ASCII);
        byte[] record = new byte[trailer.length + 5];
        record[0] = (byte) 0x80;
        record[4] = (byte) trailer.length;
        System.arraycopy(trailer, 0, record, 5, trailer.length);
        return record;
    }

    private boolean completeInput(Object[] mux) {
        synchronized (mux) {
            ByteArrayOutputStream buffered = (ByteArrayOutputStream) mux[MUX_INPUT_BUFFER];
            mux[MUX_INPUT_BUFFER] = null;
            return buffered == null || buffered.size() == 0;
        }
    }

    private int feedRecords(Object[] mux, byte[] bytes, boolean grpc) {
        ByteArrayOutputStream buffered;
        synchronized (mux) {
            buffered = (ByteArrayOutputStream) mux[MUX_INPUT_BUFFER];
            mux[MUX_INPUT_BUFFER] = null;
        }
        if (buffered != null) {
            try { buffered.write(bytes); } catch (IOException error) { return -1; }
            bytes = buffered.toByteArray();
        }
        int offset = 0;
        int prefix = grpc ? 5 : 4;
        while (offset + prefix <= bytes.length) {
            if (grpc && bytes[offset] != 0) return -1;
            int start = offset + prefix - 4;
            int length = ((bytes[start] & 255) << 24) | ((bytes[start + 1] & 255) << 16)
                    | ((bytes[start + 2] & 255) << 8) | (bytes[start + 3] & 255);
            if (length < MIN_FRAME || length > MAX_FRAME) return -1;
            if (offset + prefix + length > bytes.length) break;
            byte[] frame = new byte[length];
            System.arraycopy(bytes, offset + prefix, frame, 0, length);
            if (!feedFrame(mux, frame)) return -2;
            offset += prefix + length;
        }
        if (offset < bytes.length) {
            ByteArrayOutputStream remainder = new ByteArrayOutputStream();
            remainder.write(bytes, offset, bytes.length - offset);
            synchronized (mux) {
                mux[MUX_INPUT_BUFFER] = remainder;
            }
        }
        return offset;
    }

    @SuppressWarnings("unchecked")
    private boolean handleMuxCommand(Object[] mux, Object[] command) {
        if (command.length >= 2 && "mux_write".equals(command[0]) && command[1] instanceof byte[]) {
            boolean pauseWritable = false;
            String sid = null;
            synchronized (mux) {
                if (closed(mux) || outputClosed(mux)) return false;
                ArrayDeque<Object> q = pending(mux);
                q.add(command[1]);
                if (!Boolean.TRUE.equals(mux[MUX_PAUSED]) && q.size() >= BACKPRESSURE_HIGH) {
                    mux[MUX_PAUSED] = Boolean.TRUE;
                    pauseWritable = true;
                    sid = sessionId(mux) instanceof String ? (String) sessionId(mux) : null;
                }
            }
            if (pauseWritable && sid != null && connector != null) {
                try { connector.equals(new Object[]{"mux_writable", sid, Boolean.FALSE}); } catch (Throwable ignored) { }
            }
            drainMux(mux);
            return true;
        }
        if (command.length >= 1 && "mux_flush".equals(command[0])) {
            drainMux(mux);
            return true;
        }
        if (command.length >= 1 && "mux_eof".equals(command[0])) {
            closeOutput(mux);
            return true;
        }
        return false;
    }

    @Override
    public Object invoke(Object proxy, Method method, Object[] args) {
        Object[] mux = (Object[]) muxStates.get(proxy);
        if ("equals".equals(method.getName()) && args != null && args.length == 1) {
            if (mux != null && args[0] instanceof Object[]) {
                return Boolean.valueOf(handleMuxCommand(mux, (Object[]) args[0]));
            }
            return Boolean.valueOf(proxy == args[0]);
        }
        if ("hashCode".equals(method.getName())) return Integer.valueOf(System.identityHashCode(proxy));
        if ("toString".equals(method.getName())) {
            return proxy.getClass().getName() + "@" + Integer.toHexString(System.identityHashCode(proxy));
        }
        return null;
    }

    private void shutdown() {
        shutdown = true;
        List states = new ArrayList(muxStates.values());
        for (int i = 0; i < states.size(); i++) closeMux((Object[]) states.get(i));
        synchronized (channels) {
            channels.clear();
        }
        muxStates.clear();
        connector = null;
        Scheduler sched = sharedScheduler;
        sharedScheduler = null;
        if (sched != null) {
            try { sched.dispose(); } catch (Throwable ignored) { }
        }
        ExecutorService pool = sharedExecutor;
        sharedExecutor = null;
        if (pool != null) {
            try { pool.shutdownNow(); } catch (Throwable ignored) { }
        }
    }

    private Mono<Boolean> invokeUpgradeHandshake(byte[] body) {
        return subscribeBlocking(Mono.fromCallable(() -> {
            if (body == null || body.length < MIN_STATELESS_FRAME || body.length > MAX_FRAME || connector == null) {
                return Boolean.FALSE;
            }
            Object[] out = new Object[1];
            if (!connector.equals(new Object[]{"_unpack", body, Boolean.FALSE,
                    Integer.valueOf((int) (System.currentTimeMillis() / 1000L)), null, out})
                    || !(out[0] instanceof Object[])) {
                return Boolean.FALSE;
            }
            Object[] frame = (Object[]) out[0];
            return Boolean.valueOf(((Integer) frame[0]).intValue() == 1 && ((((Integer) frame[1]).intValue()) & 0x61) == 0);
        }));
    }

    private static void setWebFluxStatusCode(ServerHttpResponse response, int statusCode) {
        try {
            Method method = webFluxStatusCodeMethod;
            if (method == null) {
                for (Method candidate : ServerHttpResponse.class.getMethods()) {
                    if ("setStatusCode".equals(candidate.getName()) && candidate.getParameterTypes().length == 1) {
                        method = candidate;
                        break;
                    }
                }
                if (method == null) throw new NoSuchMethodException("ServerHttpResponse.setStatusCode");
                webFluxStatusCodeMethod = method;
            }
            HttpStatus status = HttpStatus.resolve(statusCode <= 0 ? 200 : statusCode);
            method.invoke(response, new Object[]{status == null ? HttpStatus.OK : status});
        } catch (Exception error) {
            throw new IllegalStateException(error);
        }
    }

    private static Mono<Void> writeStatus(ServerWebExchange exchange, int statusCode, byte[] body) {
        setWebFluxStatusCode(exchange.getResponse(), statusCode);
        if (statusCode == 204) {
            return exchange.getResponse().setComplete();
        }
        exchange.getResponse().getHeaders().set(HttpHeaders.CONTENT_TYPE, "application/octet-stream");
        exchange.getResponse().getHeaders().set(HttpHeaders.CACHE_CONTROL, "no-store");
        byte[] value = body == null ? new byte[0] : body;
        exchange.getResponse().getHeaders().setContentLength(value.length);
        return exchange.getResponse().writeWith(Mono.just(exchange.getResponse().bufferFactory().wrap(value)));
    }

    private static boolean isGrpc(String contentType) {
        String value = mediaType(contentType == null ? "" : contentType);
        return "application/grpc+nnep".equalsIgnoreCase(value) || "application/grpc-web+nnep".equalsIgnoreCase(value);
    }

    private static String mediaType(String value) {
        int semi = value.indexOf(';');
        return (semi < 0 ? value : value.substring(0, semi)).trim();
    }

    private static boolean validChannel(String value) {
        if (value == null || value.length() != 32) return false;
        for (int i = 0; i < value.length(); i++) {
            char character = value.charAt(i);
            if (!((character >= '0' && character <= '9') || (character >= 'a' && character <= 'f'))) return false;
        }
        return true;
    }

    private static byte[] decodeBase64Url(String s) {
        if (s == null || s.length() == 0) return new byte[0];
        int padding = 0;
        int firstPadding = s.indexOf('=');
        if (firstPadding >= 0) {
            padding = s.length() - firstPadding;
            if (padding > 2) return null;
            for (int i = firstPadding; i < s.length(); i++) if (s.charAt(i) != '=') return null;
            if ((s.length() % 4) != 0) return null;
        } else if ((s.length() % 4) == 1) return null;
        StringBuilder normalized = new StringBuilder(s);
        while ((normalized.length() % 4) != 0) normalized.append('=');
        ByteArrayOutputStream out = new ByteArrayOutputStream((normalized.length() * 3) / 4);
        int buf = 0;
        int bits = 0;
        for (int i = 0; i < normalized.length(); i++) {
            char c = normalized.charAt(i);
            if (c == '=') break;
            int v;
            if (c >= 'A' && c <= 'Z') v = c - 'A';
            else if (c >= 'a' && c <= 'z') v = c - 'a' + 26;
            else if (c >= '0' && c <= '9') v = c - '0' + 52;
            else if (c == '-') v = 62;
            else if (c == '_') v = 63;
            else return null;
            buf = (buf << 6) | v;
            bits += 6;
            if (bits >= 8) {
                bits -= 8;
                out.write((buf >>> bits) & 0xFF);
            }
        }
        return out.toByteArray();
    }
}
