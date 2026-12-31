package com.noone.javagen.bridge;

import io.netty.buffer.Unpooled;
import io.netty.channel.ChannelHandlerContext;
import io.netty.handler.codec.http.DefaultFullHttpResponse;
import io.netty.handler.codec.http.FullHttpResponse;
import io.netty.handler.codec.http.HttpHeaderNames;
import io.netty.handler.codec.http.HttpRequest;
import io.netty.handler.codec.http.HttpResponseStatus;
import io.netty.handler.codec.http.HttpVersion;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.lang.reflect.InvocationHandler;
import java.lang.reflect.Method;
import java.util.ArrayList;
import java.util.Collections;
import java.util.HashMap;
import java.util.IdentityHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;

public final class NoOneNettyStreamBridge implements InvocationHandler {
    private static final int MIN_STATELESS_FRAME = 76;
    private static final int DUPLEX_UPLINK_HEADER = 52;
    private static final int MIN_FRAME = 25;
    private static final int MAX_WIRE_FRAME = 1048652;
    private static final int MIN_UPGRADE_B64_LEN = 102;
    private static final int MODE_UPGRADE = 1;
    private static final int MODE_DUPLEX = 2;
    private static final int MODE_GRPC = 3;
    private static final int FMT_CARRIER = 0;
    private static final int FMT_ENCODING = 1;
    private static final int FMT_PREFIX = 2;
    private static final int FMT_SUFFIX = 3;
    private static final int FMT_HEADERS = 4;
    private static final int FMT_STATUS = 5;
    private static final int ST_SESSION_ID = 0;
    private static final int ST_CONTEXT = 1;
    private static final int ST_MODE = 2;
    private static final int ST_FINISHED = 3;
    private static final int ST_GRPC_WEB = 4;
    private static final int ST_LAST_ACTIVE = 5;
    private static final int ST_PROXY = 6;
    private static final int ST_CLOSED = 7;
    private static final int ST_WEBSOCKET_BUFFER = 8;
    private static final int ST_CHANNEL = 9;
    private static final int ST_GRPC_STATUS = 10;
    private static final int ST_DUPLEX_STARTED = 11;
    private static final int ST_FORMAT = 12;
    private static final int ST_PENDING = 13;
    private static final int ST_WS_IN_QUEUE = 14;
    private static final int ST_WS_IN_DRAINING = 15;
    private static final int ST_RAW_BINARY = 16;
    private static final int ST_PAUSED = 17;
    private static final int ST_STATE_LENGTH = 18;
    private static final int CTX_MUX = 0;
    private static final int CTX_CHUNKS = 1;
    private static final int CTX_READY = 2;
    private static final int CTX_LAST = 3;
    private static final int CTX_DRAINING = 4;
    private static final int CTX_CLOSED = 5;
    private static final int CTX_HEAD_OFFSET = 6;
    private static final int CTX_TOTAL_BYTES = 7;

    private volatile Object connector;
    private volatile boolean shutdown;
    private final Map webSockets = Collections.synchronizedMap(new IdentityHashMap());
    private final Map httpStreams = Collections.synchronizedMap(new IdentityHashMap());
    private final Map channels = Collections.synchronizedMap(new HashMap());
    private final Map muxStates = Collections.synchronizedMap(new IdentityHashMap());
    private volatile java.util.concurrent.ExecutorService worker;

    @Override
    public boolean equals(Object value) {
        if (!(value instanceof Object[])) return super.equals(value);
        Object[] command = (Object[]) value;
        if (command.length == 0 || !(command[0] instanceof String)) return false;
        String action = (String) command[0];
        if ("init".equals(action)) return command.length == 2 && init(command[1]);
        if ("is_stream".equals(action)) return command.length == 2 && isStream(command[1]);
        if ("is_stream_start".equals(action)) return command.length == 2 && isStreamStart(command[1]);
        if ("handle_http".equals(action)) return command.length == 4 && handleHttp(command[1], command[2], command[3]);
        if ("handle_http_start".equals(action)) return command.length == 3 && handleHttpStart(command[1], command[2]);
        if ("handle_frame".equals(action)) return command.length == 3 && handleFrame(command[1], command[2]);
        if ("handle_duplex".equals(action)) return command.length == 6 && handleDuplex(
                (byte[]) command[1], command[2], command[3], (Object[]) command[4], (byte[][]) command[5]);
        if ("handle_inactive".equals(action)) return command.length == 2 && handleInactive(command[1]);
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
        if (shutdown || !(value instanceof HttpRequest)) return false;
        HttpRequest request = (HttpRequest) value;
        String upgrade = request.headers().get("X-NNEP-Upgrade");
        String contentType = request.headers().get(HttpHeaderNames.CONTENT_TYPE);
        return (upgrade != null && upgrade.length() >= MIN_UPGRADE_B64_LEN)
                || (contentType != null && (contentType.startsWith("application/grpc+nnep")
                || contentType.startsWith("application/grpc-web+nnep")));
    }

    private boolean isStreamStart(Object value) {
        if (!isStream(value)) return false;
        HttpRequest request = (HttpRequest) value;
        return !isWebSocket(request);
    }

    private boolean handleHttpStart(Object context, Object requestValue) {
        if (shutdown || !(context instanceof ChannelHandlerContext) || !(requestValue instanceof HttpRequest)) return false;
        final ChannelHandlerContext ctx = (ChannelHandlerContext) context;
        final HttpRequest request = (HttpRequest) requestValue;
        final Object[] streamCtx = new Object[]{
                null, new java.util.ArrayDeque(), Boolean.FALSE, Boolean.FALSE,
                Boolean.FALSE, Boolean.FALSE, Integer.valueOf(0), Integer.valueOf(0)
        };
        httpStreams.put(ctx, streamCtx);
        executor().execute(() -> startChunkedStream(ctx, request, streamCtx));
        return true;
    }

    private void startChunkedStream(ChannelHandlerContext ctx, HttpRequest request, Object[] streamCtx) {
        byte[] upgrade = decodeBase64Url(request.headers().get("X-NNEP-Upgrade"));
        boolean responseStarted = false;
        Object[] state = null;
        try {
            if (!verifyUpgrade(connector, upgrade)) {
                httpStreams.remove(ctx);
                writeResponse(ctx, request, 403, null);
                return;
            }
            String contentType = request.headers().get(HttpHeaderNames.CONTENT_TYPE);
            boolean grpc = contentType != null && (contentType.startsWith("application/grpc+nnep")
                    || contentType.startsWith("application/grpc-web+nnep"));
            boolean grpcWeb = contentType != null && contentType.startsWith("application/grpc-web+nnep");
            if (!grpc) {
                httpStreams.remove(ctx);
                writeResponse(ctx, request, 400, null);
                return;
            }
            io.netty.handler.codec.http.DefaultHttpResponse response = new io.netty.handler.codec.http.DefaultHttpResponse(
                    HttpVersion.HTTP_1_1, HttpResponseStatus.OK);
            response.headers().set(HttpHeaderNames.CONTENT_TYPE, grpc ? contentType : "text/event-stream");
            response.headers().set(HttpHeaderNames.CACHE_CONTROL, "no-store, no-transform");
            response.headers().set("X-Accel-Buffering", "no");
            if (!ctx.channel().getClass().getName().contains("Http2StreamChannel")
                    && !request.headers().contains("x-http2-stream-id")) {
                response.headers().set(HttpHeaderNames.TRANSFER_ENCODING, "chunked");
            }
            if (grpc) response.headers().set("Trailer", "grpc-status");
            responseStarted = true;
            ctx.writeAndFlush(response).sync();
            state = openMux(ctx, "grpc", MODE_GRPC, grpcWeb, null);
            if (state == null) {
                httpStreams.remove(ctx);
                ctx.writeAndFlush(new io.netty.handler.codec.http.DefaultLastHttpContent());
                return;
            }
            boolean shouldDrain;
            synchronized (streamCtx) {
                if (streamClosed(streamCtx)) {
                    httpStreams.remove(ctx);
                    closeMux(state);
                    return;
                }
                streamCtx[CTX_MUX] = state;
                streamCtx[CTX_READY] = Boolean.TRUE;
                shouldDrain = streamTotalBytes(streamCtx) > 0 || streamLast(streamCtx);
                if (shouldDrain) streamCtx[CTX_DRAINING] = Boolean.TRUE;
            }
            if (shouldDrain) drainGrpcChunks(ctx, streamCtx);
        } catch (Throwable error) {
            httpStreams.remove(ctx);
            if (state != null) closeMux(state);
            if (responseStarted) ctx.close();
            else writeResponse(ctx, request, 500, null);
        } finally {
            io.netty.util.ReferenceCountUtil.release(request);
        }
    }

    private static java.util.ArrayDeque streamChunks(Object[] streamCtx) {
        return (java.util.ArrayDeque) streamCtx[CTX_CHUNKS];
    }

    private static int streamTotalBytes(Object[] streamCtx) {
        return ((Integer) streamCtx[CTX_TOTAL_BYTES]).intValue();
    }

    private static void appendChunk(Object[] streamCtx, byte[] bytes) {
        if (bytes == null || bytes.length == 0) return;
        streamChunks(streamCtx).addLast(bytes);
        streamCtx[CTX_TOTAL_BYTES] = Integer.valueOf(streamTotalBytes(streamCtx) + bytes.length);
    }

    private static void peekRing(Object[] streamCtx, byte[] dst, int len) {
        java.util.ArrayDeque q = streamChunks(streamCtx);
        int headOff = ((Integer) streamCtx[CTX_HEAD_OFFSET]).intValue();
        int copied = 0;
        java.util.Iterator it = q.iterator();
        while (copied < len && it.hasNext()) {
            byte[] part = (byte[]) it.next();
            int avail = part.length - headOff;
            int take = Math.min(avail, len - copied);
            System.arraycopy(part, headOff, dst, copied, take);
            copied += take;
            headOff = 0;
        }
    }

    private static byte[] consumeRing(Object[] streamCtx, int len) {
        byte[] out = new byte[len];
        java.util.ArrayDeque q = streamChunks(streamCtx);
        int headOff = ((Integer) streamCtx[CTX_HEAD_OFFSET]).intValue();
        int copied = 0;
        while (copied < len && !q.isEmpty()) {
            byte[] part = (byte[]) q.peekFirst();
            int avail = part.length - headOff;
            int take = Math.min(avail, len - copied);
            System.arraycopy(part, headOff, out, copied, take);
            copied += take;
            if (take == avail) {
                q.pollFirst();
                headOff = 0;
            } else {
                headOff += take;
            }
        }
        streamCtx[CTX_HEAD_OFFSET] = Integer.valueOf(headOff);
        streamCtx[CTX_TOTAL_BYTES] = Integer.valueOf(streamTotalBytes(streamCtx) - copied);
        return out;
    }

    private void drainGrpcChunks(ChannelHandlerContext ctx, Object[] streamCtx) {
        byte[] hdr = new byte[5];
        while (true) {
            Object[] state;
            byte[] frame = null;
            int errCode = 0;
            boolean doneLast = false;
            boolean trailingPartial = false;
            synchronized (streamCtx) {
                if (streamClosed(streamCtx)) {
                    streamCtx[CTX_DRAINING] = Boolean.FALSE;
                    return;
                }
                state = streamMux(streamCtx);
                int total = streamTotalBytes(streamCtx);
                boolean last = streamLast(streamCtx);
                if (total >= 5) {
                    peekRing(streamCtx, hdr, 5);
                    if (hdr[0] != 0) {
                        errCode = -1;
                    } else {
                        int len = ((hdr[1] & 255) << 24) | ((hdr[2] & 255) << 16)
                                | ((hdr[3] & 255) << 8) | (hdr[4] & 255);
                        if (len < MIN_FRAME || len > MAX_WIRE_FRAME) {
                            errCode = -1;
                        } else if (total >= 5 + len) {
                            consumeRing(streamCtx, 5);
                            frame = consumeRing(streamCtx, len);
                        }
                    }
                }
                if (errCode != 0) {
                    streamCtx[CTX_CLOSED] = Boolean.TRUE;
                    streamCtx[CTX_DRAINING] = Boolean.FALSE;
                    httpStreams.remove(ctx);
                } else if (frame == null) {
                    if (!last) {
                        streamCtx[CTX_DRAINING] = Boolean.FALSE;
                        return;
                    }
                    trailingPartial = total > 0;
                    doneLast = true;
                    streamCtx[CTX_CLOSED] = Boolean.TRUE;
                    streamCtx[CTX_DRAINING] = Boolean.FALSE;
                    httpStreams.remove(ctx);
                }
            }
            if (errCode != 0) {
                synchronized (state) { state[ST_GRPC_STATUS] = "3"; }
                closeMux(state);
                return;
            }
            if (doneLast) {
                if (trailingPartial) synchronized (state) { state[ST_GRPC_STATUS] = "3"; }
                closeMux(state);
                return;
            }
            if (!feedFrame(state, frame)) {
                synchronized (streamCtx) {
                    streamCtx[CTX_CLOSED] = Boolean.TRUE;
                    streamCtx[CTX_DRAINING] = Boolean.FALSE;
                }
                httpStreams.remove(ctx);
                synchronized (state) { state[ST_GRPC_STATUS] = "13"; }
                closeMux(state);
                return;
            }
        }
    }

    private boolean handleHttp(Object context, Object requestValue, Object bodyValue) {
        if (shutdown || !(context instanceof ChannelHandlerContext) || !(requestValue instanceof HttpRequest)) return false;
        if (!(bodyValue instanceof byte[]) && bodyValue != null) return false;
        io.netty.util.ReferenceCountUtil.retain(requestValue);
        try {
            executor().execute(() -> handleStream((ChannelHandlerContext) context, (HttpRequest) requestValue, (byte[]) bodyValue));
            return true;
        } catch (Throwable error) {
            io.netty.util.ReferenceCountUtil.release(requestValue);
            throw error;
        }
    }

    private void handleStream(ChannelHandlerContext ctx, HttpRequest request, byte[] body) {
        byte[] upgrade = decodeBase64Url(request.headers().get("X-NNEP-Upgrade"));
        boolean responseStarted = false;
        try {
            if (!verifyUpgrade(connector, upgrade)) {
                writeResponse(ctx, request, 403, null);
                return;
            }
            if (isWebSocket(request)) {
                handleWebSocketUpgrade(ctx, request);
                return;
            }
            String contentType = request.headers().get(HttpHeaderNames.CONTENT_TYPE);
            boolean grpc = contentType != null && (contentType.startsWith("application/grpc+nnep")
                    || contentType.startsWith("application/grpc-web+nnep"));
            boolean grpcWeb = contentType != null && contentType.startsWith("application/grpc-web+nnep");
            if (!grpc) {
                writeResponse(ctx, request, 400, null);
                return;
            }
            Object[] state = null;
            try {
                io.netty.handler.codec.http.DefaultHttpResponse response = new io.netty.handler.codec.http.DefaultHttpResponse(
                        HttpVersion.HTTP_1_1, HttpResponseStatus.OK);
                response.headers().set(HttpHeaderNames.CONTENT_TYPE, contentType);
                response.headers().set(HttpHeaderNames.CACHE_CONTROL, "no-store, no-transform");
                response.headers().set("X-Accel-Buffering", "no");
                if (!ctx.channel().getClass().getName().contains("Http2StreamChannel")
                        && !request.headers().contains("x-http2-stream-id")) {
                    response.headers().set(HttpHeaderNames.TRANSFER_ENCODING, "chunked");
                }
                response.headers().set("Trailer", "grpc-status");
                responseStarted = true;
                ctx.writeAndFlush(response).sync();
                state = openMux(ctx, "grpc", MODE_GRPC, grpcWeb, null);
                if (state == null) {
                    ctx.writeAndFlush(new io.netty.handler.codec.http.DefaultLastHttpContent());
                    return;
                }
                int rc = feedRecords(state, body, true);
                if (rc < 0) {
                    synchronized (state) {
                        state[ST_GRPC_STATUS] = rc == -2 ? "13" : "3";
                    }
                }
                finishMux(state);
            } finally {
                closeMux(state);
            }
        } catch (Throwable error) {
            if (responseStarted || isWebSocket(request)) ctx.close();
            else writeResponse(ctx, request, 500, null);
        } finally {
            io.netty.util.ReferenceCountUtil.release(request);
        }
    }

    private boolean handleDuplex(byte[] wire, Object context, Object requestValue, Object[] format, byte[][] ack) {
        if (shutdown || !(context instanceof ChannelHandlerContext) || !(requestValue instanceof HttpRequest)
                || format == null || format.length < 6 || ack == null || ack.length == 0 || wire == null) return false;
        try {
            int now = (int) (System.currentTimeMillis() / 1000L);
            Object[] chOut = new Object[1];
            if (wire.length >= DUPLEX_UPLINK_HEADER) {
                boolean duplexUp = connector.equals(new Object[]{"mux_duplex_up", wire, Integer.valueOf(now), chOut});
                if (duplexUp) {
                    String chHex = chOut[0] instanceof String ? (String) chOut[0] : null;
                    Object[] st = null;
                    if (chHex != null) {
                        synchronized (channels) {
                            st = (Object[]) channels.get(chHex);
                        }
                    }
                    int ackStatus = Boolean.TRUE.equals(chOut[0])
                            || (st != null && Boolean.TRUE.equals(st[ST_RAW_BINARY])
                            && (formatStatus(format) <= 0 || formatStatus(format) == 200)) ? 204 : 200;
                    writeResponse((ChannelHandlerContext) context, (HttpRequest) requestValue, ackStatus, null);
                    ack[0] = null;
                    return true;
                }
                if (chOut[0] != null) {
                    writeResponse((ChannelHandlerContext) context, (HttpRequest) requestValue, 403, null);
                    ack[0] = null;
                    return true;
                }
            }
            if (wire.length < MIN_STATELESS_FRAME) return false;
            if (!openDuplex((ChannelHandlerContext) context, (HttpRequest) requestValue, wire, now, format)) return false;
            ack[0] = null;
            return true;
        } catch (Throwable error) {
            ack[0] = null;
            return false;
        }
    }

    private static String sessionId(Object[] state) { return (String) state[ST_SESSION_ID]; }
    private static ChannelHandlerContext context(Object[] state) { return (ChannelHandlerContext) state[ST_CONTEXT]; }
    private static int mode(Object[] state) { return ((Integer) state[ST_MODE]).intValue(); }
    private static boolean finished(Object[] state) { return ((Boolean) state[ST_FINISHED]).booleanValue(); }
    private static boolean grpcWeb(Object[] state) { return ((Boolean) state[ST_GRPC_WEB]).booleanValue(); }
    private static boolean closed(Object[] state) { return ((Boolean) state[ST_CLOSED]).booleanValue(); }
    private static Object proxy(Object[] state) { return state[ST_PROXY]; }
    private static String channel(Object[] state) { return (String) state[ST_CHANNEL]; }
    private static String status(Object[] state) {
        return state[ST_GRPC_STATUS] instanceof String ? (String) state[ST_GRPC_STATUS] : "0";
    }
    private static long lastActive(Object[] state) { return ((Long) state[ST_LAST_ACTIVE]).longValue(); }
    private static Object[] format(Object[] state) { return (Object[]) state[ST_FORMAT]; }
    private static boolean duplexStarted(Object[] state) { return ((Boolean) state[ST_DUPLEX_STARTED]).booleanValue(); }
    private static Object pending(Object[] state) { return state[ST_PENDING]; }
    private static List wsInQueue(Object[] state) { return (List) state[ST_WS_IN_QUEUE]; }
    private static boolean wsInDraining(Object[] state) { return ((Boolean) state[ST_WS_IN_DRAINING]).booleanValue(); }
    private static Object[] streamMux(Object[] streamCtx) { return (Object[]) streamCtx[CTX_MUX]; }
    private static boolean streamReady(Object[] streamCtx) { return ((Boolean) streamCtx[CTX_READY]).booleanValue(); }
    private static boolean streamLast(Object[] streamCtx) { return ((Boolean) streamCtx[CTX_LAST]).booleanValue(); }
    private static boolean streamDraining(Object[] streamCtx) { return ((Boolean) streamCtx[CTX_DRAINING]).booleanValue(); }
    private static boolean streamClosed(Object[] streamCtx) { return ((Boolean) streamCtx[CTX_CLOSED]).booleanValue(); }
    private static String carrier(Object[] format) { return String.valueOf(format[FMT_CARRIER]); }
    private static String encoding(Object[] format) { return String.valueOf(format[FMT_ENCODING]); }
    private static String prefix(Object[] format) { return String.valueOf(format[FMT_PREFIX]); }
    private static String suffix(Object[] format) { return String.valueOf(format[FMT_SUFFIX]); }
    private static String[] headers(Object[] format) { return (String[]) format[FMT_HEADERS]; }
    private static int formatStatus(Object[] format) { return ((Number) format[FMT_STATUS]).intValue(); }

    private boolean openDuplex(ChannelHandlerContext ctx, HttpRequest request, byte[] wire, int now, Object[] format) throws Exception {
        Object[] state = new Object[ST_STATE_LENGTH];
        state[ST_DUPLEX_STARTED] = Boolean.FALSE;
        state[ST_FORMAT] = format;
        state[ST_PENDING] = new ArrayList();
        state[ST_CONTEXT] = ctx;
        state[ST_MODE] = Integer.valueOf(MODE_DUPLEX);
        state[ST_FINISHED] = Boolean.FALSE;
        state[ST_GRPC_WEB] = Boolean.FALSE;
        state[ST_LAST_ACTIVE] = Long.valueOf(System.currentTimeMillis());
        state[ST_CLOSED] = Boolean.FALSE;
        state[ST_GRPC_STATUS] = "0";
        state[ST_RAW_BINARY] = Boolean.FALSE;
        state[ST_PAUSED] = Boolean.FALSE;
        Object proxy = java.lang.reflect.Proxy.newProxyInstance(getClass().getClassLoader(), new Class[]{Runnable.class}, this);
        state[ST_PROXY] = proxy;
        muxStates.put(proxy, state);
        Object[] idHolder = new Object[1];
        boolean formatAllowsRaw = "raw_body".equalsIgnoreCase(carrier(format))
                && "raw".equalsIgnoreCase(encoding(format));
        Object[] rawOut = new Object[]{Boolean.valueOf(formatAllowsRaw), null};
        if (!connector.equals(new Object[]{"mux_open_duplex", wire, Integer.valueOf(now), idHolder, proxy, rawOut})
                || !(idHolder[0] instanceof String)) {
            muxStates.remove(proxy);
            return false;
        }
        String sid = (String) idHolder[0];
        String channelKey = rawOut[1] instanceof String ? (String) rawOut[1] : sid;
        state[ST_SESSION_ID] = sid;
        state[ST_CHANNEL] = channelKey;
        boolean raw = Boolean.TRUE.equals(rawOut[0]) && formatAllowsRaw;
        state[ST_RAW_BINARY] = Boolean.valueOf(raw);
        synchronized (channels) {
            channels.put(channelKey, state);
        }
        int status = formatStatus(format);
        io.netty.handler.codec.http.DefaultHttpResponse response = new io.netty.handler.codec.http.DefaultHttpResponse(
                HttpVersion.HTTP_1_1, HttpResponseStatus.valueOf(status <= 0 ? 200 : status));
        response.headers().set(HttpHeaderNames.CONTENT_TYPE, raw ? "application/octet-stream" : "text/event-stream");
        response.headers().set(HttpHeaderNames.CACHE_CONTROL, "no-store, no-transform");
        response.headers().set("X-Accel-Buffering", "no");
        if (!ctx.channel().getClass().getName().contains("Http2StreamChannel")
                && !request.headers().contains("x-http2-stream-id")) response.headers().set(HttpHeaderNames.TRANSFER_ENCODING, "chunked");
        String[] headers = headers(format);
        for (int i = 0; headers != null && i + 1 < headers.length; i += 2) {
            if (!reservedStreamHeader(headers[i])) response.headers().set(headers[i], headers[i + 1]);
        }
        try {
            ctx.writeAndFlush(response).sync();
            synchronized (state) {
                if (!raw) {
                    ctx.writeAndFlush(new io.netty.handler.codec.http.DefaultHttpContent(
                            Unpooled.wrappedBuffer(ssePaddingRecord())));
                }
                state[ST_DUPLEX_STARTED] = Boolean.TRUE;
                List pending = (List) pending(state);
                for (int i = 0; i < pending.size(); i++) {
                    byte[] f = (byte[]) pending.get(i);
                    ctx.writeAndFlush(new io.netty.handler.codec.http.DefaultHttpContent(
                            Unpooled.wrappedBuffer(raw ? f : sseRecord(f, format))));
                }
                state[ST_PENDING] = null;
            }
            awaitMux(state);
        } finally {
            detachMux(state);
        }
        return true;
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

    private void handleWebSocketUpgrade(ChannelHandlerContext ctx, HttpRequest request) throws Exception {
        io.netty.handler.codec.http.FullHttpRequest fullRequest = request instanceof io.netty.handler.codec.http.FullHttpRequest
                ? (io.netty.handler.codec.http.FullHttpRequest) request
                : new io.netty.handler.codec.http.DefaultFullHttpRequest(request.protocolVersion(), request.method(),
                        request.uri(), Unpooled.EMPTY_BUFFER, request.headers(),
                        io.netty.handler.codec.http.EmptyHttpHeaders.INSTANCE);
        io.netty.handler.codec.http.websocketx.WebSocketServerHandshakerFactory factory =
                new io.netty.handler.codec.http.websocketx.WebSocketServerHandshakerFactory(
                        request.uri(), null, true, MAX_WIRE_FRAME);
        io.netty.handler.codec.http.websocketx.WebSocketServerHandshaker handshaker = factory.newHandshaker(request);
        if (handshaker == null) {
            writeResponse(ctx, request, 400, null);
            return;
        }
        Object[] state = openMux(ctx, "websocket", MODE_UPGRADE, false, null);
        if (state == null) {
            ctx.close();
            return;
        }
        webSockets.put(ctx, state);
        io.netty.channel.ChannelHandler trafficHandler = ctx.pipeline().get("reactor.left.httpTrafficHandler");
        if (trafficHandler != null) ctx.pipeline().remove(trafficHandler);
        io.netty.channel.ChannelHandler serverHandler = ctx.pipeline().get("reactor.left.httpServerHandler");
        if (serverHandler != null) ctx.pipeline().remove(serverHandler);
        try {
            handshaker.handshake(ctx.channel(), fullRequest).sync();
            ctx.channel().config().setAutoRead(true);
        } catch (Throwable error) {
            webSockets.remove(ctx);
            closeMux(state);
            throw error;
        }
        boolean shouldDrain = false;
        synchronized (state) {
            if (finished(state) || closed(state)) return;
            state[ST_DUPLEX_STARTED] = Boolean.TRUE;
            List pending = (List) pending(state);
            if (pending != null) {
                for (int i = 0; i < pending.size(); i++) {
                    ctx.writeAndFlush(new io.netty.handler.codec.http.websocketx.BinaryWebSocketFrame(
                            Unpooled.wrappedBuffer((byte[]) pending.get(i))));
                }
                state[ST_PENDING] = null;
            }
            List inQueue = wsInQueue(state);
            if (inQueue != null && !inQueue.isEmpty() && !wsInDraining(state)) {
                state[ST_WS_IN_DRAINING] = Boolean.TRUE;
                shouldDrain = true;
            }
        }
        if (shouldDrain) executor().execute(() -> drainWebSocketFrames(state));
    }

    private void drainWebSocketFrames(Object[] state) {
        while (true) {
            byte[] wire;
            synchronized (state) {
                List queue = wsInQueue(state);
                if (finished(state) || closed(state) || queue == null || queue.isEmpty()) {
                    state[ST_WS_IN_DRAINING] = Boolean.FALSE;
                    return;
                }
                wire = (byte[]) queue.remove(0);
            }
            if (!feedFrame(state, wire)) {
                closeMux(state);
                synchronized (state) {
                    state[ST_WS_IN_DRAINING] = Boolean.FALSE;
                }
                return;
            }
        }
    }

    private boolean handleFrame(Object context, Object message) {
        if (shutdown || !(context instanceof ChannelHandlerContext)) return false;
        ChannelHandlerContext ctx = (ChannelHandlerContext) context;
        if (message instanceof io.netty.handler.codec.http.HttpContent) {
            Object[] streamCtx = (Object[]) httpStreams.get(ctx);
            if (streamCtx == null) return false;
            try {
                io.netty.handler.codec.http.HttpContent content = (io.netty.handler.codec.http.HttpContent) message;
                io.netty.buffer.ByteBuf buf = content.content();
                byte[] bytes = new byte[buf.readableBytes()];
                buf.getBytes(buf.readerIndex(), bytes);
                boolean last = message instanceof io.netty.handler.codec.http.LastHttpContent;
                boolean scheduleDrain = false;
                synchronized (streamCtx) {
                    if (!streamClosed(streamCtx)) {
                        if (bytes.length > 0) appendChunk(streamCtx, bytes);
                        if (last) streamCtx[CTX_LAST] = Boolean.TRUE;
                        if (streamReady(streamCtx) && !streamDraining(streamCtx)) {
                            streamCtx[CTX_DRAINING] = Boolean.TRUE;
                            scheduleDrain = true;
                        }
                    }
                }
                if (scheduleDrain) executor().execute(() -> drainGrpcChunks(ctx, streamCtx));
                return true;
            } finally {
                io.netty.util.ReferenceCountUtil.release(message);
            }
        }
        Object[] state = (Object[]) webSockets.get(context);
        if (state == null || !(message instanceof io.netty.handler.codec.http.websocketx.WebSocketFrame)) return false;
        try {
            if (message instanceof io.netty.handler.codec.http.websocketx.PingWebSocketFrame) {
                io.netty.handler.codec.http.websocketx.WebSocketFrame frame =
                        (io.netty.handler.codec.http.websocketx.WebSocketFrame) message;
                ctx.writeAndFlush(new io.netty.handler.codec.http.websocketx.PongWebSocketFrame(frame.content().retain()));
                return true;
            }
            if (message instanceof io.netty.handler.codec.http.websocketx.CloseWebSocketFrame) {
                closeMux(state);
                ctx.close();
                return true;
            }
            if (!(message instanceof io.netty.handler.codec.http.websocketx.BinaryWebSocketFrame)
                    && !(message instanceof io.netty.handler.codec.http.websocketx.ContinuationWebSocketFrame)) return true;
            io.netty.handler.codec.http.websocketx.WebSocketFrame frame =
                    (io.netty.handler.codec.http.websocketx.WebSocketFrame) message;
            byte[] bytes = new byte[frame.content().readableBytes()];
            frame.content().getBytes(frame.content().readerIndex(), bytes);
            final byte[] wire;
            synchronized (state) {
                if (state[ST_WEBSOCKET_BUFFER] == null) state[ST_WEBSOCKET_BUFFER] = new ByteArrayOutputStream();
                ((ByteArrayOutputStream) state[ST_WEBSOCKET_BUFFER]).write(bytes, 0, bytes.length);
                if (!frame.isFinalFragment()) return true;
                wire = ((ByteArrayOutputStream) state[ST_WEBSOCKET_BUFFER]).toByteArray();
                state[ST_WEBSOCKET_BUFFER] = null;
            }
            if (wire.length < MIN_FRAME || wire.length > MAX_WIRE_FRAME) {
                executor().execute(() -> closeMux(state));
                return true;
            }
            boolean shouldDrain = false;
            synchronized (state) {
                if (finished(state) || closed(state)) return true;
                List queue = wsInQueue(state);
                if (queue == null) return true;
                queue.add(wire);
                if (duplexStarted(state) && !wsInDraining(state)) {
                    state[ST_WS_IN_DRAINING] = Boolean.TRUE;
                    shouldDrain = true;
                }
            }
            if (shouldDrain) executor().execute(() -> drainWebSocketFrames(state));
            return true;
        } finally {
            io.netty.util.ReferenceCountUtil.release(message);
        }
    }

    private boolean handleInactive(Object context) {
        if (!(context instanceof ChannelHandlerContext)) return false;
        Object[] streamCtx = (Object[]) httpStreams.remove(context);
        if (streamCtx != null) {
            Object[] grpcState;
            synchronized (streamCtx) {
                streamCtx[CTX_CLOSED] = Boolean.TRUE;
                grpcState = streamMux(streamCtx);
            }
            if (grpcState != null) closeMux(grpcState);
        }
        closeMux((Object[]) webSockets.remove(context));
        Object[] states = channels.values().toArray();
        for (int i = 0; i < states.length; i++) {
            Object[] state = (Object[]) states[i];
            if (state != null && state[ST_CONTEXT] == context) detachMux(state);
        }
        return true;
    }

    private static boolean verifyUpgrade(Object connector, byte[] wire) {
        if (connector == null || wire == null || wire.length < MIN_STATELESS_FRAME || wire.length > MAX_WIRE_FRAME) {
            return false;
        }
        Object[] out = new Object[1];
        try {
            if (!connector.equals(new Object[]{"_unpack", wire, Boolean.FALSE,
                    Integer.valueOf((int) (System.currentTimeMillis() / 1000L)), null, out})
                    || !(out[0] instanceof Object[])) {
                return false;
            }
            Object[] frame = (Object[]) out[0];
            if (frame.length < 2 || !(frame[0] instanceof Number) || !(frame[1] instanceof Number)) return false;
            int mode = ((Number) frame[0]).intValue();
            int flags = ((Number) frame[1]).intValue();
            return mode == MODE_UPGRADE && (flags & 0x61) == 0;
        } catch (Throwable error) {
            return false;
        }
    }

    private static boolean isWebSocket(HttpRequest request) {
        String upgrade = request.headers().get(HttpHeaderNames.UPGRADE);
        String connection = request.headers().get(HttpHeaderNames.CONNECTION);
        return upgrade != null && "websocket".equalsIgnoreCase(upgrade.trim())
                && connection != null && connection.toLowerCase(Locale.ENGLISH).contains("upgrade");
    }

    private static boolean validChannel(String value) {
        if (value == null || value.length() != 32) return false;
        for (int i = 0; i < value.length(); i++) {
            char character = value.charAt(i);
            if (!((character >= '0' && character <= '9') || (character >= 'a' && character <= 'f'))) return false;
        }
        return true;
    }

    private Object[] openMux(ChannelHandlerContext ctx, String transport, int mode, boolean grpcWeb, String channel) {
        return openMux(ctx, transport, mode, grpcWeb, channel, null);
    }

    private Object[] openMux(ChannelHandlerContext ctx, String transport, int mode, boolean grpcWeb, String channel,
                             Object[] format) {
        if (shutdown) return null;
        Object[] state = new Object[ST_STATE_LENGTH];
        state[ST_DUPLEX_STARTED] = Boolean.FALSE;
        if (format != null || mode == MODE_UPGRADE) {
            state[ST_FORMAT] = format;
            state[ST_PENDING] = new ArrayList();
        }
        if (mode == MODE_UPGRADE) {
            state[ST_WS_IN_QUEUE] = new ArrayList();
            state[ST_WS_IN_DRAINING] = Boolean.FALSE;
        }
        state[ST_CONTEXT] = ctx;
        state[ST_MODE] = Integer.valueOf(mode);
        state[ST_FINISHED] = Boolean.FALSE;
        state[ST_GRPC_WEB] = Boolean.valueOf(grpcWeb);
        state[ST_LAST_ACTIVE] = Long.valueOf(System.currentTimeMillis());
        state[ST_CLOSED] = Boolean.FALSE;
        state[ST_CHANNEL] = channel;
        state[ST_GRPC_STATUS] = "0";
        Object proxy = java.lang.reflect.Proxy.newProxyInstance(getClass().getClassLoader(), new Class[]{Runnable.class}, this);
        state[ST_PROXY] = proxy;
        muxStates.put(proxy, state);
        Object[] idHolder = new Object[1];
        try {
            if (!connector.equals(new Object[]{"mux_open", transport, idHolder, proxy}) || !(idHolder[0] instanceof String)) {
                muxStates.remove(proxy);
                return null;
            }
            state[ST_SESSION_ID] = idHolder[0];
            return state;
        } catch (Throwable error) {
            muxStates.remove(proxy);
            return null;
        }
    }

    private int feedRecords(Object[] state, byte[] bytes, boolean grpc) {
        if (bytes == null) return 0;
        int offset = 0;
        int prefix = grpc ? 5 : 4;
        while (offset < bytes.length) {
            if (offset + prefix > bytes.length || (grpc && bytes[offset] != 0)) return -1;
            int start = offset + prefix - 4;
            int length = ((bytes[start] & 255) << 24) | ((bytes[start + 1] & 255) << 16)
                    | ((bytes[start + 2] & 255) << 8) | (bytes[start + 3] & 255);
            if (length < MIN_FRAME || length > MAX_WIRE_FRAME || offset + prefix + length > bytes.length) return -1;
            byte[] frame = new byte[length];
            System.arraycopy(bytes, offset + prefix, frame, 0, length);
            if (!feedFrame(state, frame)) return -2;
            offset += prefix + length;
        }
        return offset;
    }

    private boolean feedFrame(Object[] state, byte[] frame) {
        synchronized (state) {
            if (finished(state) || closed(state) || !(state[ST_SESSION_ID] instanceof String)) return false;
            state[ST_LAST_ACTIVE] = Long.valueOf(System.currentTimeMillis());
        }
        try {
            return connector.equals(new Object[]{"mux_feed", sessionId(state), frame,
                    Integer.valueOf((int) (System.currentTimeMillis() / 1000L))});
        } catch (Throwable error) {
            return false;
        }
    }

    private boolean writeMux(Object[] state, byte[] frame, boolean flushNow) {
        try { return writeMuxFrame(state, frame, flushNow); }
        catch (Throwable error) { return false; }
    }

    private boolean flushMux(Object[] state) {
        synchronized (state) {
            if (finished(state) || closed(state)) return false;
            try {
                context(state).flush();
                return true;
            } catch (Throwable error) {
                return false;
            }
        }
    }

    private boolean writeMuxFrame(Object[] state, byte[] frame, boolean flushNow) {
        io.netty.channel.ChannelFuture future = null;
        boolean pauseNow = false;
        String sid = null;
        synchronized (state) {
            if (finished(state) || closed(state)) return false;
            state[ST_LAST_ACTIVE] = Long.valueOf(System.currentTimeMillis());
            ChannelHandlerContext ctx = context(state);
            int mode = mode(state);
            if (mode == MODE_UPGRADE) {
                if (!duplexStarted(state)) {
                    ((List) pending(state)).add(frame);
                } else {
                    Object msg = new io.netty.handler.codec.http.websocketx.BinaryWebSocketFrame(Unpooled.wrappedBuffer(frame));
                    future = flushNow ? ctx.writeAndFlush(msg) : ctx.write(msg);
                }
            } else if (format(state) instanceof Object[]) {
                if (!duplexStarted(state)) {
                    ((List) pending(state)).add(frame);
                } else {
                    byte[] record = Boolean.TRUE.equals(state[ST_RAW_BINARY]) ? frame : sseRecord(frame, format(state));
                    Object msg = new io.netty.handler.codec.http.DefaultHttpContent(Unpooled.wrappedBuffer(record));
                    future = flushNow ? ctx.writeAndFlush(msg) : ctx.write(msg);
                }
            } else {
                Object msg = new io.netty.handler.codec.http.DefaultHttpContent(
                        Unpooled.wrappedBuffer(lengthRecord(frame, mode == MODE_GRPC)));
                future = flushNow ? ctx.writeAndFlush(msg) : ctx.write(msg);
            }
            if (future != null && !ctx.channel().isWritable() && !Boolean.TRUE.equals(state[ST_PAUSED])) {
                state[ST_PAUSED] = Boolean.TRUE;
                pauseNow = true;
                sid = sessionId(state);
            }
        }
        if (pauseNow && sid != null && connector != null) {
            try { connector.equals(new Object[]{"mux_writable", sid, Boolean.FALSE}); } catch (Throwable ignored) { }
            final String resumeSid = sid;
            future.addListener(f -> {
                synchronized (state) {
                    if (closed(state) || finished(state)) return;
                    if (!context(state).channel().isWritable()) return;
                    state[ST_PAUSED] = Boolean.FALSE;
                }
                if (connector != null) {
                    try { connector.equals(new Object[]{"mux_writable", resumeSid, Boolean.TRUE}); } catch (Throwable ignored) { }
                }
            });
        }
        return true;
    }

    private void finishMux(Object[] state) {
        if (state == null) return;
        synchronized (state) {
            if (finished(state)) return;
            state[ST_FINISHED] = Boolean.TRUE;
            ChannelHandlerContext ctx = context(state);
            int mode = mode(state);
            String grpcStatus = status(state);
            if (mode == MODE_UPGRADE) {
                if (duplexStarted(state)) {
                    ctx.writeAndFlush(new io.netty.handler.codec.http.websocketx.CloseWebSocketFrame());
                }
            } else if (mode == MODE_GRPC && grpcWeb(state)) {
                try {
                    byte[] trailer = ("grpc-status: " + grpcStatus + "\r\n\r\n").getBytes("US-ASCII");
                    ByteArrayOutputStream output = new ByteArrayOutputStream();
                    output.write(128);
                    output.write(new byte[]{0, 0, 0, (byte) trailer.length});
                    output.write(trailer, 0, trailer.length);
                    ctx.writeAndFlush(new io.netty.handler.codec.http.DefaultHttpContent(Unpooled.wrappedBuffer(output.toByteArray())));
                } catch (IOException ignored) {
                }
                ctx.writeAndFlush(new io.netty.handler.codec.http.DefaultLastHttpContent());
            } else {
                io.netty.handler.codec.http.DefaultLastHttpContent last = new io.netty.handler.codec.http.DefaultLastHttpContent();
                if (mode == MODE_GRPC) last.trailingHeaders().set("grpc-status", grpcStatus);
                ctx.writeAndFlush(last);
            }
            if (mode != MODE_UPGRADE && !ctx.channel().config().isAutoRead()) ctx.read();
            state.notifyAll();
        }
    }

    private void detachMux(Object[] state) {
        if (state == null) return;
        synchronized (state) {
            if (closed(state)) return;
            state[ST_CLOSED] = Boolean.TRUE;
        }
        finishMux(state);
        Object proxyObj = proxy(state);
        muxStates.remove(proxyObj);
        if (channel(state) != null) releaseChannel(channel(state), state);
        if (state[ST_SESSION_ID] instanceof String && connector != null) {
            try {
                if (shutdown) connector.equals(new Object[]{"mux_close", sessionId(state)});
                else connector.equals(new Object[]{"mux_detach", sessionId(state), proxyObj});
            } catch (Throwable ignored) {}
        }
    }

    private void closeMux(Object[] state) {
        if (state == null) return;
        synchronized (state) {
            if (closed(state)) return;
            state[ST_CLOSED] = Boolean.TRUE;
        }
        finishMux(state);
        muxStates.remove(proxy(state));
        if (channel(state) != null) releaseChannel(channel(state), state);
        webSockets.values().remove(state);
        if (state[ST_SESSION_ID] instanceof String && !shutdown) {
            try { connector.equals(new Object[]{"mux_close", sessionId(state)}); } catch (Throwable ignored) { }
        }
    }

    private void awaitMux(Object[] state) throws InterruptedException {
        synchronized (state) {
            while (!finished(state) && !shutdown) {
                long remaining = 60000L - (System.currentTimeMillis() - lastActive(state));
                if (remaining <= 0L) {
                    finishMux(state);
                    return;
                }
                state.wait(Math.min(1000L, remaining));
            }
        }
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

    private boolean reserveChannel(String channel) {
        synchronized (channels) {
            if (channels.containsKey(channel)) return false;
            channels.put(channel, null);
            return true;
        }
    }

    private void releaseChannel(String channel, Object[] state) {
        synchronized (channels) {
            if (channels.get(channel) == state) channels.remove(channel);
        }
    }

    @Override
    public Object invoke(Object proxy, Method method, Object[] args) {
        Object[] state = (Object[]) muxStates.get(proxy);
        if ("equals".equals(method.getName()) && args != null && args.length == 1) {
            if (state != null && args[0] instanceof Object[]) {
                Object[] command = (Object[]) args[0];
                if (command.length >= 2 && "mux_write".equals(command[0]) && command[1] instanceof byte[]) {
                    boolean flushNow = command.length < 4 || !Boolean.FALSE.equals(command[3]);
                    return Boolean.valueOf(writeMux(state, (byte[]) command[1], flushNow));
                }
                if (command.length >= 1 && "mux_flush".equals(command[0])) {
                    return Boolean.valueOf(flushMux(state));
                }
                if (command.length >= 1 && "mux_eof".equals(command[0])) {
                    finishMux(state);
                    return Boolean.TRUE;
                }
                return Boolean.FALSE;
            }
            return Boolean.valueOf(proxy == args[0]);
        }
        if ("hashCode".equals(method.getName())) return Integer.valueOf(System.identityHashCode(proxy));
        if ("toString".equals(method.getName())) {
            return proxy.getClass().getName() + "@" + Integer.toHexString(System.identityHashCode(proxy));
        }
        return null;
    }

    private java.util.concurrent.ExecutorService executor() {
        if (worker == null) {
            synchronized (this) {
                if (worker == null) {
                    ClassLoader bridgeLoader = NoOneNettyStreamBridge.class.getClassLoader();
                    ClassLoader currentLoader = Thread.currentThread().getContextClassLoader();
                    final ClassLoader applicationLoader = bridgeLoader != null ? bridgeLoader : currentLoader;
                    java.util.concurrent.ThreadPoolExecutor pool = new java.util.concurrent.ThreadPoolExecutor(
                        4,
                        64,
                        60L,
                        java.util.concurrent.TimeUnit.SECONDS,
                        new java.util.concurrent.LinkedBlockingQueue<Runnable>(256),
                        task -> {
                            Thread thread = new Thread(task, "nio-bridge-worker");
                            thread.setDaemon(true);
                            thread.setContextClassLoader(applicationLoader);
                            return thread;
                        }
                    );
                    pool.allowCoreThreadTimeOut(true);
                    worker = pool;
                }
            }
        }
        return worker;
    }

    private void shutdown() {
        shutdown = true;
        for (Object state : muxStates.values()) {
            synchronized (state) { state.notifyAll(); }
        }
        List states = new ArrayList(muxStates.values());
        for (int i = 0; i < states.size(); i++) closeMux((Object[]) states.get(i));
        channels.clear();
        httpStreams.clear();
        webSockets.clear();
        muxStates.clear();
        connector = null;
        java.util.concurrent.ExecutorService current = worker;
        worker = null;
        if (current != null) current.shutdownNow();
    }

    private static void writeResponse(ChannelHandlerContext ctx, HttpRequest request, int status, byte[] body) {
        if (status == 204) {
            FullHttpResponse response = new DefaultFullHttpResponse(HttpVersion.HTTP_1_1,
                    HttpResponseStatus.NO_CONTENT, Unpooled.EMPTY_BUFFER);
            ctx.writeAndFlush(response);
            if (!ctx.channel().config().isAutoRead()) ctx.read();
            return;
        }
        byte[] value = body == null ? new byte[0] : body;
        FullHttpResponse response = new DefaultFullHttpResponse(HttpVersion.HTTP_1_1,
                HttpResponseStatus.valueOf(status), Unpooled.wrappedBuffer(value));
        response.headers().set(HttpHeaderNames.CONTENT_TYPE, "application/octet-stream");
        response.headers().setInt(HttpHeaderNames.CONTENT_LENGTH, value.length);
        response.headers().set(HttpHeaderNames.CACHE_CONTROL, "no-store");
        ctx.writeAndFlush(response);
        if (!ctx.channel().config().isAutoRead()) ctx.read();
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
