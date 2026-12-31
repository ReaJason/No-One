package com.noone.javagen.adapter;

import com.noone.javagen.ClassNameRandomizer;
import com.noone.javagen.Nnep2TestVectors;

import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.lang.reflect.Method;
import java.nio.ByteBuffer;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.util.Arrays;
import java.util.Map;
import java.util.zip.GZIPInputStream;

import static org.junit.jupiter.api.Assertions.assertArrayEquals;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertNotSame;
import static org.junit.jupiter.api.Assertions.assertTrue;

public final class NoOneBootstrapFixture {
    static final int FLAG_BOOTSTRAP = 0x20;
    static final int OP_STAGE_CHUNK = 1;
    static final int OP_STAGE_INLINE_EXEC = 2;

    private NoOneBootstrapFixture() {
    }

    static byte[] stageFrame(byte[] psk, byte[] siteBaseId, byte[] connectorBytes,
                             String className, byte[] transferId, int index, int count,
                             byte[] chunk, int totalPayloadLength, boolean gzip) throws Exception {
        return stageFrame(psk, siteBaseId, connectorBytes, className, transferId, index, count,
                chunk, totalPayloadLength, gzip, OP_STAGE_CHUNK, null);
    }

    static byte[] stageFrame(byte[] psk, byte[] siteBaseId, byte[] connectorBytes,
                             String className, byte[] transferId, int index, int count,
                             byte[] chunk, int totalPayloadLength, boolean gzip,
                             int operation, byte[] innerWire) throws Exception {
        byte[] metadata = className.getBytes(StandardCharsets.UTF_8);
        ByteBuffer plain = ByteBuffer.allocate(56 + metadata.length + chunk.length);
        plain.put("NNBS".getBytes(StandardCharsets.US_ASCII));
        plain.put((byte) 5);
        plain.put((byte) operation);
        plain.put((byte) (gzip ? 1 : 0));
        plain.put((byte) metadata.length);
        plain.put(transferId);
        plain.putShort((short) index);
        plain.putShort((short) count);
        plain.putInt(totalPayloadLength);
        plain.put(MessageDigest.getInstance("SHA-256").digest(connectorBytes));
        plain.put(metadata);
        plain.put(chunk);
        return requestFrame(psk, siteBaseId, plain.array());
    }

    static byte[] inlineFrame(byte[] psk, byte[] siteBaseId, byte[] connectorBytes,
                              String className, byte[] payload, byte[] innerWire,
                              boolean gzip) throws Exception {
        byte[] data = ByteBuffer.allocate(payload.length + innerWire.length + 4)
                .putInt(payload.length).put(payload).put(innerWire).array();
        return stageFrame(psk, siteBaseId, connectorBytes, className, new byte[8], 0, 1,
                data, payload.length, gzip, OP_STAGE_INLINE_EXEC, innerWire);
    }

    static byte[] chunkedFrame(byte[] psk, byte[] siteBaseId, byte[] transferId,
                               int index, int count, byte[] fullPayload, byte[] chunk) throws Exception {
        ByteBuffer plain = ByteBuffer.allocate(56 + chunk.length);
        plain.put("NNBS".getBytes(StandardCharsets.US_ASCII));
        plain.put((byte) 5);
        plain.put((byte) 3);
        plain.put((byte) 0);
        plain.put((byte) 0);
        plain.put(transferId);
        plain.putShort((short) index);
        plain.putShort((short) count);
        plain.putInt(fullPayload.length);
        plain.put(MessageDigest.getInstance("SHA-256").digest(fullPayload));
        plain.put(chunk);
        return requestFrame(psk, siteBaseId, plain.array());
    }

    static byte[] pullFrame(byte[] psk, byte[] siteBaseId, byte[] responseId, int offset) throws Exception {
        ByteBuffer plain = ByteBuffer.allocate(18);
        plain.put("NNBS".getBytes(StandardCharsets.US_ASCII));
        plain.put((byte) 5);
        plain.put((byte) 4);
        plain.put(responseId);
        plain.putInt(offset);
        return requestFrame(psk, siteBaseId, plain.array());
    }

    static byte[] requestFrame(byte[] psk, byte[] siteBaseId, byte[] plain) throws Exception {
        return Nnep2TestVectors.unaryRequest(psk, siteBaseId, now(), FLAG_BOOTSTRAP, plain);
    }

    static byte[] decryptResponse(byte[] wire, byte[] psk, byte[] siteBaseId) throws Exception {
        assertTrue(wire != null && wire.length >= 76);
        Nnep2TestVectors.UnpackedResponse unpacked = Nnep2TestVectors.unpackResponseFrame(wire, psk, siteBaseId);
        assertEquals(1, unpacked.flags & 1);
        assertEquals(5, unpacked.version);
        return unpacked.payload;
    }

    static void assertChallenge(byte[] wire, byte[] psk, byte[] siteBaseId, int runtimeFlags) throws Exception {
        Nnep2TestVectors.UnpackedResponse unpacked = Nnep2TestVectors.unpackResponseFrame(wire, psk, siteBaseId);
        assertEquals(0x31, unpacked.flags);
        byte[] plain = unpacked.payload;
        assertEquals(24, plain.length);
        assertEquals("NNBS", new String(plain, 0, 4, StandardCharsets.US_ASCII));
        assertEquals(5, plain[4]);
        assertEquals(1, plain[5]);
        assertEquals(5, plain[6]);
        assertEquals(0, plain[7]);
        assertEquals(runtimeFlags, ByteBuffer.wrap(plain, 8, 4).getInt());
        assertEquals(262144, ByteBuffer.wrap(plain, 12, 4).getInt());
        assertFalse(allZero(Arrays.copyOfRange(plain, 16, 24)));
        assertArrayEquals(siteBaseId, unpacked.siteBaseId);
    }

    static Object stage(Object adapter, byte[] psk, byte[] siteBaseId) throws Exception {
        return stage(adapter, psk, siteBaseId, NoOneConnectorSourceFixture.compileCurrentConnector(),
                ClassNameRandomizer.sampleConnectorClassName());
    }

    public static Object stage(Object adapter, byte[] psk, byte[] siteBaseId, byte[] connectorBytes,
                               String className) throws Exception {
        byte[] raw = connectorBytes;
        byte[] ping = Nnep2TestVectors.unaryRequest(psk, siteBaseId, now(),
                java.util.Collections.<String, Object>singletonMap("op", "ping"));
        byte[] challenge = invoke(adapter, ping);
        assertChallenge(challenge, psk, siteBaseId, runtimeFlags(adapter));
        byte[] renamed = ClassNameRandomizer.renameClass(raw, className);
        byte[] payload = gzip(renamed);
        byte[] request = stageFrame(psk, siteBaseId, renamed, className, new byte[]{1, 2, 3, 4, 5, 6, 7, 8},
                0, 1, payload, payload.length, true);
        byte[] acknowledgement = invoke(adapter, request);
        Nnep2TestVectors.UnpackedResponse ackFrame = Nnep2TestVectors.unpackResponseFrame(acknowledgement, psk, siteBaseId);
        assertEquals(0x21, ackFrame.flags, () -> {
            try {
                return adapter.getClass().getName() + ": " + error(acknowledgement, psk, siteBaseId);
            } catch (Exception exception) {
                return adapter.getClass().getName() + ": invalid bootstrap response";
            }
        });
        assertArrayEquals(new byte[]{'N', 'N', 'B', 'S', 5, 1, 0, 0}, ackFrame.payload);
        Object connector = connector(adapter);
        assertNotNull(connector);
        assertEquals(className, connector.getClass().getName());
        assertNotSame(adapter, connector.getClass().getClassLoader());
        return connector;
    }

    static byte[] invoke(Object adapter, byte[] wire) throws Exception {
        Method handler = adapter.getClass().getDeclaredMethod("handleBootstrapFrame", byte[].class,
                Object.class, String.class, String.class, int.class);
        handler.setAccessible(true);
        return (byte[]) handler.invoke(null, wire, adapter, pskHex(adapter), siteBaseIdHex(adapter),
                Integer.valueOf(runtimeFlags(adapter)));
    }

    static Object connector(Object adapter) throws Exception {
        Method method = adapter.getClass().getDeclaredMethod("getConnector");
        method.setAccessible(true);
        return method.invoke(adapter);
    }

    static String pskHex(Object adapter) throws Exception {
        return config(adapter, "cfgPskHex");
    }

    static String siteBaseIdHex(Object adapter) throws Exception {
        return config(adapter, "cfgSiteBaseIdHex");
    }

    static int runtimeFlags(Object adapter) throws Exception {
        Method method = adapter.getClass().getDeclaredMethod("cfgRuntimeFlags");
        method.setAccessible(true);
        return ((Integer) method.invoke(null)).intValue();
    }

    static String config(Object adapter, String name) throws Exception {
        Method method = adapter.getClass().getDeclaredMethod(name);
        method.setAccessible(true);
        return (String) method.invoke(null);
    }

    static String error(byte[] response, byte[] psk, byte[] siteBaseId) throws Exception {
        Nnep2TestVectors.UnpackedResponse unpacked = Nnep2TestVectors.unpackResponseFrame(response, psk, siteBaseId);
        assertEquals(0x31, unpacked.flags);
        byte[] plain = unpacked.payload;
        assertEquals("NNBS\5ÿ", new String(plain, 0, 6, StandardCharsets.ISO_8859_1));
        return new String(plain, 6, plain.length - 6, StandardCharsets.UTF_8);
    }

    static Map<String, Object> pingAfterStage(Object adapter, byte[] psk, byte[] siteBaseId) throws Exception {
        Object connector = connector(adapter);
        assertNotNull(connector);
        byte[][] holder = new byte[1][];
        byte[] request = Nnep2TestVectors.unaryRequest(psk, siteBaseId, now(),
                java.util.Collections.<String, Object>singletonMap("op", "ping"));
        assertTrue(connector.equals(new Object[]{"frame", request, holder, Integer.valueOf(now())}));
        assertNotNull(holder[0]);
        return Nnep2TestVectors.unpackResponse(holder[0], psk, siteBaseId);
    }

    static byte[] gzip(byte[] raw) throws Exception {
        ByteArrayOutputStream output = new ByteArrayOutputStream();
        java.util.zip.GZIPOutputStream gzip = new java.util.zip.GZIPOutputStream(output);
        gzip.write(raw);
        gzip.close();
        return output.toByteArray();
    }

    static int now() {
        return (int) (System.currentTimeMillis() / 1000L);
    }

    private static boolean allZero(byte[] value) {
        for (byte element : value) if (element != 0) return false;
        return true;
    }
}
