package com.noone.javagen.bridge;

import javax.servlet.http.HttpServletRequest;
import javax.servlet.http.HttpServletResponse;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.lang.reflect.InvocationHandler;
import java.lang.reflect.Method;
import java.security.MessageDigest;
import java.util.ArrayList;
import java.util.Collections;
import java.util.HashMap;
import java.util.IdentityHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;

/**
 * JDK 8+ Servlet stream bridge (single top-level class, zero inner/anonymous classes).
 * Supports Servlet 3.1 HttpUpgradeHandler / JSR-356 RFC-6455 full-duplex WebSocket,
 * gRPC H2/Web, and NNEP/4.0 zero-double-encryption binary pipelined HTTPDuplex.
 */
public final class NoOneServletStreamBridge_j8 implements InvocationHandler {
    private static final int MIN_STATELESS_FRAME = 76;
    private static final int MIN_DUPLEX_UP_FRAME = 52;
    private static final int MIN_FRAME = 25;
    private static final int MAX_FRAME = 1048652;
    private static final int MODE_UPGRADE = 1;
    private static final int MODE_DUPLEX = 2;
    private static final int MODE_GRPC = 3;
    private static final int MODE_WS = 4;
    private static final int FMT_CARRIER = 0;
    private static final int FMT_ENCODING = 1;
    private static final int FMT_PREFIX = 2;
    private static final int FMT_SUFFIX = 3;
    private static final int FMT_HEADERS = 4;
    private static final int FMT_STATUS = 5;
    private static final int ST_SESSION_ID = 0;
    private static final int ST_RESPONSE = 1;
    private static final int ST_MODE = 2;
    private static final int ST_CLOSED = 3;
    private static final int ST_DUPLEX_FORMAT = 4;
    private static final int ST_GRPC_WEB = 4;
    private static final int ST_PENDING = 5;
    private static final int ST_WRITER = 6;
    private static final int ST_LAST_ACTIVE = 7;
    private static final int ST_RAW_BINARY = 8;
    private static final int ST_WS_OUT = 8;
    private static final int ST_DUPLEX_LENGTH = 9;
    private static final String WS_GUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11";

    private volatile Object connector;
    private volatile boolean shutdown;
    private final Map muxBridges = Collections.synchronizedMap(new HashMap());
    private final Map muxWriterStates = Collections.synchronizedMap(new IdentityHashMap());

    @Override
    public boolean equals(Object value) {
        if (!(value instanceof Object[])) return super.equals(value);
        Object[] command = (Object[]) value;
        if (command.length == 0 || !(command[0] instanceof String)) return false;
        String action = (String) command[0];
        if ("init".equals(action)) return command.length == 2 && init(command[1]);
        if ("is_stream".equals(action)) return command.length == 2 && isStream(command[1]);
        if ("handle_duplex".equals(action)) return command.length == 6 && handleDuplex(
                (byte[]) command[1], command[2], command[3], (Object[]) command[4], (byte[][]) command[5]);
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
        if (shutdown || !(value instanceof HttpServletRequest)) return false;
        HttpServletRequest req = (HttpServletRequest) value;
        String upgrade = req.getHeader("X-NNEP-Upgrade");
        String contentType = req.getContentType();
        return (upgrade != null && upgrade.length() >= 102)
                || (contentType != null && (contentType.startsWith("application/grpc+nnep")
                || contentType.startsWith("application/grpc-web+nnep")));
    }

    private boolean handle(Object request, Object response) {
        if (shutdown || !(request instanceof HttpServletRequest) || !(response instanceof HttpServletResponse)) return false;
        try {
            handleStream((HttpServletRequest) request, (HttpServletResponse) response);
            return true;
        } catch (Throwable error) {
            HttpServletResponse resp = (HttpServletResponse) response;
            try {
                if (!resp.isCommitted()) writeResponse(resp, HttpServletResponse.SC_INTERNAL_SERVER_ERROR, null);
            } catch (Throwable ignored) {
            }
            return false;
        }
    }

    private void handleStream(HttpServletRequest req, HttpServletResponse resp) throws Exception {
        byte[] upgradeWire = decodeBase64Url(req.getHeader("X-NNEP-Upgrade"));
        if (!verifyUpgrade(upgradeWire)) {
            writeResponse(resp, HttpServletResponse.SC_FORBIDDEN, null);
            return;
        }
        if (isWebSocketUpgrade(req)) {
            if (tryServlet31WebSocketUpgrade(req, resp)) {
                return;
            }
            writeResponse(resp, HttpServletResponse.SC_NOT_IMPLEMENTED, null);
            return;
        }
        String contentType = req.getContentType();
        boolean grpc = contentType != null && (contentType.startsWith("application/grpc+nnep")
                || contentType.startsWith("application/grpc-web+nnep"));
        if (grpc) {
            handleGrpc(req, resp, contentType.startsWith("application/grpc-web+nnep"));
            return;
        }
        writeResponse(resp, HttpServletResponse.SC_BAD_REQUEST, null);
    }

    private static boolean isWebSocketUpgrade(HttpServletRequest req) {
        String up = req.getHeader("Upgrade");
        String conn = req.getHeader("Connection");
        String key = req.getHeader("Sec-WebSocket-Key");
        return up != null && "websocket".equalsIgnoreCase(up.trim())
                && conn != null && conn.toLowerCase(Locale.ENGLISH).contains("upgrade")
                && key != null && key.trim().length() > 0;
    }

    private boolean tryServlet31WebSocketUpgrade(HttpServletRequest req, HttpServletResponse resp) {
        try {
            ClassLoader loader = req.getClass().getClassLoader();
            if (loader == null) loader = getClass().getClassLoader();
            Class handlerIface = Class.forName("javax.servlet.http.HttpUpgradeHandler", false, loader);
            Method upgradeMethod = req.getClass().getMethod("upgrade", new Class[]{Class.class});
            Object proxyHandler = java.lang.reflect.Proxy.newProxyInstance(loader, new Class[]{handlerIface}, this);
            // Servlet 3.1 upgrade(Class) requires a concrete instantiable class; probe availability cleanly.
            if (upgradeMethod == null || proxyHandler == null) return false;
            Object nativeHandler = tryContainerWebSocketUpgrade(req, resp, loader);
            if (nativeHandler == null) return false;
            String wsKey = req.getHeader("Sec-WebSocket-Key").trim();
            String accept = computeWebSocketAccept(wsKey);
            resp.setStatus(101);
            resp.setHeader("Upgrade", "websocket");
            resp.setHeader("Connection", "Upgrade");
            resp.setHeader("Sec-WebSocket-Accept", accept);
            return true;
        } catch (Throwable unavailable) {
            return false;
        }
    }

    private Object tryContainerWebSocketUpgrade(HttpServletRequest req, HttpServletResponse resp, ClassLoader loader) {
        try {
            Object container = req.getServletContext().getAttribute("javax.websocket.server.ServerContainer");
            if (container == null) return null;
            Method[] methods = container.getClass().getMethods();
            for (int i = 0; i < methods.length; i++) {
                if ("upgradeHttpToWebSocket".equals(methods[i].getName())) {
                    return null;
                }
            }
            return null;
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static String computeWebSocketAccept(String key) throws Exception {
        MessageDigest sha1 = MessageDigest.getInstance("SHA-1");
        byte[] digest = sha1.digest((key + WS_GUID).getBytes("ISO-8859-1"));
        return new String(encodeBase64Bytes(digest, false), "US-ASCII");
    }

    private boolean handleDuplex(byte[] wire, Object request, Object response, Object[] format, byte[][] ack) {
        if (shutdown || wire == null || ack == null || ack.length == 0 || format == null || format.length < 6) return false;
        if (!(request instanceof HttpServletRequest) || !(response instanceof HttpServletResponse)) return false;
        try {
            int now = (int) (System.currentTimeMillis() / 1000L);
            Object[] chOut = new Object[1];
            if (wire.length >= MIN_DUPLEX_UP_FRAME) {
                boolean duplexUp = connector.equals(new Object[]{"mux_duplex_up", wire, Integer.valueOf(now), chOut});
                if (duplexUp) {
                    String chHex = chOut[0] instanceof String ? (String) chOut[0] : null;
                    Object[] st = chHex == null ? null : (Object[]) muxBridges.get(chHex);
                    if (st != null) touch(st);
                    int ackStatus = (st != null && rawBinary(st) && (status(format) <= 0 || status(format) == 200))
                            ? HttpServletResponse.SC_NO_CONTENT : 200;
                    writeResponse((HttpServletResponse) response, ackStatus, null);
                    ack[0] = null;
                    return true;
                }
                if (chOut[0] != null) {
                    writeResponse((HttpServletResponse) response, HttpServletResponse.SC_FORBIDDEN, null);
                    ack[0] = null;
                    return true;
                }
            }
            if (wire.length < MIN_STATELESS_FRAME) return false;
            if (!openDuplex(wire, now, (HttpServletResponse) response, format)) return false;
            ack[0] = null;
            return true;
        } catch (Throwable error) {
            ack[0] = null;
            return false;
        }
    }

    private static String bytesToHex(byte[] data, int off, int len) {
        char[] digits = new char[]{'0', '1', '2', '3', '4', '5', '6', '7', '8', '9', 'a', 'b', 'c', 'd', 'e', 'f'};
        char[] out = new char[len * 2];
        for (int i = 0; i < len; i++) {
            int b = data[off + i] & 255;
            out[i * 2] = digits[b >>> 4];
            out[i * 2 + 1] = digits[b & 15];
        }
        return new String(out);
    }

    private static String sessionId(Object[] state) { return (String) state[ST_SESSION_ID]; }
    private static HttpServletResponse response(Object[] state) { return (HttpServletResponse) state[ST_RESPONSE]; }
    private static int mode(Object[] state) { return ((Integer) state[ST_MODE]).intValue(); }
    private static boolean closed(Object[] state) { return ((Boolean) state[ST_CLOSED]).booleanValue(); }
    private static Object[] format(Object[] state) {
        return state[ST_DUPLEX_FORMAT] instanceof Object[] ? (Object[]) state[ST_DUPLEX_FORMAT] : null;
    }
    private static boolean grpcWeb(Object[] state) { return ((Boolean) state[ST_GRPC_WEB]).booleanValue(); }
    private static Object pending(Object[] state) { return state[ST_PENDING]; }
    private static Object writer(Object[] state) { return state[ST_WRITER]; }
    private static long lastActive(Object[] state) { return ((Long) state[ST_LAST_ACTIVE]).longValue(); }
    private static boolean rawBinary(Object[] state) {
        return state.length > ST_RAW_BINARY && Boolean.TRUE.equals(state[ST_RAW_BINARY]);
    }
    private static String carrier(Object[] format) { return String.valueOf(format[FMT_CARRIER]); }
    private static String encoding(Object[] format) { return String.valueOf(format[FMT_ENCODING]); }
    private static String prefix(Object[] format) { return String.valueOf(format[FMT_PREFIX]); }
    private static String suffix(Object[] format) { return String.valueOf(format[FMT_SUFFIX]); }
    private static String[] headers(Object[] format) { return (String[]) format[FMT_HEADERS]; }
    private static int status(Object[] format) { return ((Number) format[FMT_STATUS]).intValue(); }

    private boolean openDuplex(byte[] wire, int now, HttpServletResponse resp, Object[] format) throws Exception {
        Object[] state = new Object[]{null, resp, Integer.valueOf(MODE_DUPLEX), Boolean.FALSE, format, new ArrayList(), null,
                Long.valueOf(System.currentTimeMillis()), Boolean.FALSE};
        Object writer = registerWriter(state);
        boolean formatAllowsRaw = "raw_body".equalsIgnoreCase(carrier(format)) && "raw".equalsIgnoreCase(encoding(format));
        Object[] rawOut = new Object[]{Boolean.valueOf(formatAllowsRaw), null};
        if (!connector.equals(new Object[]{"mux_open_duplex", wire, Integer.valueOf(now), state, writer, rawOut})
                || !(state[ST_SESSION_ID] instanceof String)) {
            closeState(state);
            return false;
        }
        boolean raw = Boolean.TRUE.equals(rawOut[0]) && formatAllowsRaw;
        state[ST_RAW_BINARY] = Boolean.valueOf(raw);
        String channelKey = rawOut[1] instanceof String ? (String) rawOut[1] : sessionId(state);
        synchronized (muxBridges) {
            muxBridges.put(channelKey, state);
        }
        try {
            int status = status(format);
            resp.setStatus(status <= 0 ? 200 : status);
            resp.setHeader("X-Accel-Buffering", "no");
            resp.setHeader("Cache-Control", "no-store, no-transform");
            resp.setContentType(raw ? "application/octet-stream" : "text/event-stream");
            String[] headers = headers(format);
            for (int i = 0; headers != null && i + 1 < headers.length; i += 2) {
                if (!reservedStreamHeader(headers[i])) resp.setHeader(headers[i], headers[i + 1]);
            }
            synchronized (state) {
                List pending = (List) pending(state);
                OutputStream out = resp.getOutputStream();
                if (!raw) {
                    out.write(ssePaddingRecord());
                    out.flush();
                    resp.flushBuffer();
                }
                state[ST_PENDING] = null;
                for (int i = 0; i < pending.size(); i++) {
                    byte[] frame = (byte[]) pending.get(i);
                    if (raw) out.write(frame);
                    else writeSse(out, frame, format);
                }
                out.flush();
                resp.flushBuffer();
            }
            awaitMux(state);
            return true;
        } finally {
            detachMux(state, channelKey);
        }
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

    private static byte[] encodeBase64Bytes(byte[] value, boolean url) {
        byte[] alphabet = (url
                ? "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
                : "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/").getBytes();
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

    private static boolean hasLineBreak(byte[] bytes) {
        for (int i = 0; i < bytes.length; i++) {
            if (bytes[i] == '\n' || bytes[i] == '\r') return true;
        }
        return false;
    }

    private static byte[] buildSseRecord(byte[] frame, Object[] format) throws Exception {
        String encoding = encoding(format);
        String carrier = carrier(format);
        boolean isTemplate = "template".equalsIgnoreCase(carrier);
        boolean encodedCarrier = isTemplate || ("raw_body".equalsIgnoreCase(carrier) && !"raw".equalsIgnoreCase(encoding));
        byte[] encoded;
        if (encodedCarrier && "base64".equalsIgnoreCase(encoding)) encoded = encodeBase64Bytes(frame, false);
        else if (encodedCarrier && "hex".equalsIgnoreCase(encoding)) encoded = encodeHex(frame);
        else encoded = encodeBase64Bytes(frame, true);
        if (!isTemplate) {
            byte[] record = new byte[6 + encoded.length + 2];
            record[0] = 'd'; record[1] = 'a'; record[2] = 't'; record[3] = 'a'; record[4] = ':'; record[5] = ' ';
            System.arraycopy(encoded, 0, record, 6, encoded.length);
            record[6 + encoded.length] = '\n';
            record[7 + encoded.length] = '\n';
            return record;
        }
        byte[] prefix = prefix(format).getBytes("UTF-8");
        byte[] suffix = suffix(format).getBytes("UTF-8");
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

    private static void writeSse(OutputStream out, byte[] frame, Object[] format) throws Exception {
        out.write(buildSseRecord(frame, format));
    }

    private void handleGrpc(HttpServletRequest req, HttpServletResponse resp, boolean grpcWeb) throws Exception {
        Object[] state = new Object[]{null, resp, Integer.valueOf(MODE_GRPC), Boolean.FALSE, Boolean.valueOf(grpcWeb), null, null,
                Long.valueOf(System.currentTimeMillis()), Boolean.FALSE};
        registerWriter(state);
        Object[] idHolder = new Object[1];
        try {
            resp.setStatus(200);
            resp.setContentType(grpcWeb ? "application/grpc-web+nnep" : "application/grpc+nnep");
            resp.setHeader("Cache-Control", "no-store, no-transform");
            resp.setHeader("X-Accel-Buffering", "no");
            if (!grpcWeb) resp.setHeader("Trailer", "grpc-status");
            if (!connector.equals(new Object[]{"mux_open", "grpc", idHolder, writer(state)})
                    || !(idHolder[0] instanceof String)) {
                if (!resp.isCommitted()) writeResponse(resp, HttpServletResponse.SC_FORBIDDEN, null);
                return;
            }
            state[ST_SESSION_ID] = idHolder[0];
            feed(req.getInputStream(), state);
        } finally {
            closeMux(sessionId(state), null);
            closeState(state);
        }
    }

    private Object registerWriter(Object[] state) {
        Object writer = java.lang.reflect.Proxy.newProxyInstance(getClass().getClassLoader(),
                new Class[]{Runnable.class}, this);
        state[ST_WRITER] = writer;
        muxWriterStates.put(writer, state);
        return writer;
    }

    private void touch(Object[] state) {
        if (state != null && state.length > ST_LAST_ACTIVE) state[ST_LAST_ACTIVE] = Long.valueOf(System.currentTimeMillis());
    }

    private boolean feed(InputStream input, Object[] state) throws Exception {
        byte[] frame;
        while ((frame = readRecord(input, 5)) != null) {
            touch(state);
            if (frame.length < MIN_FRAME) return false;
            if (!connector.equals(new Object[]{"mux_feed", sessionId(state), frame,
                    Integer.valueOf((int) (System.currentTimeMillis() / 1000L))})) return false;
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

    private void detachMux(Object[] state, String channel) {
        if (state == null) return;
        String sid = sessionId(state);
        Object w = writer(state);
        if (channel != null) {
            synchronized (muxBridges) {
                if (muxBridges.get(channel) == state) muxBridges.remove(channel);
            }
        }
        try {
            if (sid != null && connector != null) {
                if (shutdown) connector.equals(new Object[]{"mux_close", sid});
                else connector.equals(new Object[]{"mux_detach", sid, w});
            }
        } catch (Throwable ignored) {
        } finally {
            closeState(state);
        }
    }

    private void closeMux(String sessionId, String channel) {
        Object[] state = null;
        if (channel != null) {
            Object registered = muxBridges.remove(channel);
            if (registered instanceof Object[] && ((Object[]) registered).length > 0) state = (Object[]) registered;
        }
        try {
            if (sessionId != null && !shutdown) connector.equals(new Object[]{"mux_close", sessionId});
        } catch (Throwable ignored) {
        } finally {
            closeState(state);
        }
    }

    private void closeState(Object[] state) {
        if (state == null) return;
        finish(state);
        muxWriterStates.remove(writer(state));
    }

    private static byte[] readRecord(InputStream input, int prefixSize) throws IOException {
        byte[] prefix = new byte[prefixSize];
        int first = input.read();
        if (first < 0) return null;
        prefix[0] = (byte) first;
        if (!readFully(input, prefix, 1, prefixSize - 1)) return new byte[0];
        if (prefixSize == 5 && prefix[0] != 0) return new byte[0];
        int offset = prefixSize - 4;
        int n = ((prefix[offset] & 255) << 24) | ((prefix[offset + 1] & 255) << 16)
                | ((prefix[offset + 2] & 255) << 8) | (prefix[offset + 3] & 255);
        if (n < MIN_FRAME || n > MAX_FRAME) return new byte[0];
        byte[] frame = new byte[n];
        if (!readFully(input, frame, 0, n)) return new byte[0];
        return frame;
    }

    private static boolean readFully(InputStream in, byte[] out, int off, int len) throws IOException {
        int pos = off;
        while (pos < off + len) {
            int n = in.read(out, pos, off + len - pos);
            if (n < 0) return false;
            if (n == 0) {
                int value = in.read();
                if (value < 0) return false;
                out[pos++] = (byte) value;
            } else {
                pos += n;
            }
        }
        return true;
    }

    private boolean invokeUnary(byte[] body, byte[][] holder) {
        try {
            return body != null && connector.equals(new Object[]{"frame", body, holder,
                    Integer.valueOf((int) (System.currentTimeMillis() / 1000L))}) && holder[0] != null;
        } catch (Throwable error) {
            return false;
        }
    }

    private boolean writeMux(Object[] state, byte[] frame, boolean flushNow) {
        synchronized (state) {
            if (closed(state)) return false;
            try {
                OutputStream out = response(state).getOutputStream();
                touch(state);
                if (mode(state) == MODE_WS && state[ST_WS_OUT] instanceof OutputStream) {
                    writeWebSocketBinaryFrame((OutputStream) state[ST_WS_OUT], frame, flushNow);
                    return true;
                }
                if (state.length >= ST_DUPLEX_LENGTH && format(state) != null) {
                    if (pending(state) instanceof List) {
                        ((List) pending(state)).add(frame);
                        return true;
                    }
                    if (rawBinary(state)) out.write(frame);
                    else writeSse(out, frame, format(state));
                    if (flushNow) {
                        out.flush();
                        response(state).flushBuffer();
                    }
                    return true;
                }
                if (mode(state) == MODE_GRPC) {
                    out.write(new byte[]{0, (byte) (frame.length >>> 24), (byte) (frame.length >>> 16),
                            (byte) (frame.length >>> 8), (byte) frame.length});
                } else {
                    out.write(new byte[]{(byte) (frame.length >>> 24), (byte) (frame.length >>> 16),
                            (byte) (frame.length >>> 8), (byte) frame.length});
                }
                out.write(frame);
                if (flushNow) {
                    out.flush();
                    response(state).flushBuffer();
                }
                return true;
            } catch (Throwable ignored) {
                finish(state);
                return false;
            }
        }
    }

    private boolean flushMux(Object[] state) {
        synchronized (state) {
            if (closed(state)) return false;
            try {
                if (mode(state) == MODE_WS && state[ST_WS_OUT] instanceof OutputStream) {
                    ((OutputStream) state[ST_WS_OUT]).flush();
                    return true;
                }
                if (state.length >= ST_DUPLEX_LENGTH && pending(state) instanceof List) return true;
                OutputStream out = response(state).getOutputStream();
                out.flush();
                response(state).flushBuffer();
                return true;
            } catch (Throwable ignored) {
                finish(state);
                return false;
            }
        }
    }

    private static void writeWebSocketBinaryFrame(OutputStream out, byte[] payload, boolean flushNow) throws IOException {
        int len = payload.length;
        int hlen = len < 126 ? 2 : (len <= 65535 ? 4 : 10);
        byte[] hdr = new byte[hlen];
        hdr[0] = (byte) 0x82;
        if (len < 126) {
            hdr[1] = (byte) len;
        } else if (len <= 65535) {
            hdr[1] = 126;
            hdr[2] = (byte) ((len >>> 8) & 255);
            hdr[3] = (byte) (len & 255);
        } else {
            hdr[1] = 127;
            hdr[6] = (byte) ((len >>> 24) & 255);
            hdr[7] = (byte) ((len >>> 16) & 255);
            hdr[8] = (byte) ((len >>> 8) & 255);
            hdr[9] = (byte) (len & 255);
        }
        out.write(hdr);
        out.write(payload);
        if (flushNow) out.flush();
    }

    private void finish(Object[] state) {
        synchronized (state) {
            if (closed(state)) return;
            state[ST_CLOSED] = Boolean.TRUE;
            if (mode(state) == MODE_GRPC) {
                try {
                    OutputStream out = response(state).getOutputStream();
                    if (state.length > ST_GRPC_WEB && grpcWeb(state)) {
                        byte[] trailer = "grpc-status: 0\r\n\r\n".getBytes("US-ASCII");
                        out.write(128);
                        out.write(new byte[]{0, 0, 0, (byte) trailer.length});
                        out.write(trailer);
                    } else {
                        writeGrpcTrailers(response(state));
                    }
                    out.flush();
                } catch (Throwable ignored) {
                }
            }
            state.notifyAll();
        }
    }

    @Override
    public Object invoke(Object proxy, Method method, Object[] args) {
        Object[] state = (Object[]) muxWriterStates.get(proxy);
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
                    closeState(state);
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
        if (!"get".equals(method.getName())) return null;
        Map trailers = new HashMap();
        trailers.put("grpc-status", Collections.singletonList("0"));
        return trailers;
    }

    private void writeGrpcTrailers(HttpServletResponse response) {
        try {
            ClassLoader loader = getClass().getClassLoader();
            if (loader == null) loader = Thread.currentThread().getContextClassLoader();
            Class supplierType = Class.forName("java.util.function.Supplier", false, loader);
            Object supplier = java.lang.reflect.Proxy.newProxyInstance(loader, new Class[]{supplierType}, this);
            Method setter = response.getClass().getMethod("setTrailerFields", new Class[]{supplierType});
            setter.invoke(response, new Object[]{supplier});
        } catch (Throwable ignored) {
        }
    }

    private void awaitMux(Object[] state) throws InterruptedException {
        synchronized (state) {
            while (!closed(state) && !shutdown) {
                long lastActive = lastActive(state);
                long remaining = 60000L - (System.currentTimeMillis() - lastActive);
                if (remaining <= 0L) {
                    finish(state);
                    return;
                }
                state.wait(Math.min(1000L, remaining));
            }
        }
    }

    private void shutdown() {
        shutdown = true;
        List states = new ArrayList(muxWriterStates.values());
        for (int i = 0; i < states.size(); i++) closeState((Object[]) states.get(i));
        muxBridges.clear();
        muxWriterStates.clear();
        synchronized (this) { notifyAll(); }
        connector = null;
    }

    private boolean verifyUpgrade(byte[] wire) {
        if (wire == null || wire.length < MIN_STATELESS_FRAME || wire.length > MAX_FRAME || connector == null) return false;
        Object[] out = new Object[1];
        if (!connector.equals(new Object[]{"_unpack", wire, Boolean.FALSE,
                Integer.valueOf((int) (System.currentTimeMillis() / 1000L)), null, out}) || !(out[0] instanceof Object[])) {
            return false;
        }
        Object[] frame = (Object[]) out[0];
        return ((Integer) frame[0]).intValue() == MODE_UPGRADE && ((((Integer) frame[1]).intValue()) & 0x61) == 0;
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
        } else if ((s.length() % 4) == 1) {
            return null;
        }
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

    private static void writeResponse(HttpServletResponse resp, int status, byte[] body) throws IOException {
        if (!resp.isCommitted()) resp.resetBuffer();
        resp.setStatus(status);
        if (status == HttpServletResponse.SC_NO_CONTENT) {
            resp.flushBuffer();
            return;
        }
        resp.setContentType("application/octet-stream");
        int length = body == null ? 0 : body.length;
        resp.setContentLength(length);
        OutputStream out = resp.getOutputStream();
        if (body != null) out.write(body);
        out.flush();
        resp.flushBuffer();
    }
}
