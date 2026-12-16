package com.noone.javagen;

import java.io.ByteArrayOutputStream;
import java.nio.charset.StandardCharsets;
import java.security.GeneralSecurityException;
import java.security.MessageDigest;
import java.security.SecureRandom;
import java.util.Arrays;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import javax.crypto.Mac;
import javax.crypto.spec.SecretKeySpec;

public final class Nnep2TestVectors {
    private static final SecureRandom RANDOM = new SecureRandom();

    private Nnep2TestVectors() {
    }

    public static byte[] defaultSiteBaseId(byte[] psk) throws GeneralSecurityException {
        return Arrays.copyOf(sha256(concat("NNEP2-EP".getBytes(StandardCharsets.US_ASCII), psk)), 12);
    }

    public static byte[] pingRequest(byte[] psk, byte[] siteBaseId, int timestamp) throws Exception {
        byte[] payload = new byte[]{0x07, 0, 0, 0, 1, 0, 2, 'o', 'p', 0x04, 0, 0, 0, 4, 'p', 'i', 'n', 'g'};
        return packFrame(psk, siteBaseId, timestamp, 0x20, payload);
    }

    public static byte[] handshakeRequest(byte[] psk, byte[] siteBaseId, int timestamp) throws Exception {
        byte[] payload = new byte[]{0x07, 0, 0, 0, 1, 0, 3, 'v', 'e', 'r', 0x02, 0, 0, 0, 2};
        return packFrame(psk, siteBaseId, timestamp, 0x21, payload);
    }

    public static Map<String, Object> unpackResponse(byte[] wire, byte[] psk, byte[] siteBaseId) throws Exception {
        if (wire == null || wire.length < 72 || (wire[3] & 1) == 0) throw new IllegalArgumentException("invalid NNEP2 response");
        byte[] prk = hmac(siteBaseId, psk);
        byte[] magic = Arrays.copyOf(hmac(prk, ascii("nnep2/magic")), 2);
        if (wire[0] != magic[0] || wire[1] != magic[1]) throw new IllegalArgumentException("invalid response magic");
        int payloadLength = readInt(wire, 52);
        if (payloadLength != wire.length - 72) throw new IllegalArgumentException("invalid response length");
        byte[] authenticated = Arrays.copyOf(wire, wire.length - 16);
        byte[] macKey = hmac(prk, ascii("nnep2/e2c/mac"));
        byte[] expectedTag = Arrays.copyOf(hmac(macKey, authenticated), 16);
        if (!MessageDigest.isEqual(expectedTag, Arrays.copyOfRange(wire, wire.length - 16, wire.length))) {
            throw new IllegalArgumentException("invalid response tag");
        }
        byte[] encKey = hmac(prk, ascii("nnep2/e2c/enc"));
        byte[] nonce = Arrays.copyOfRange(wire, 20, 32);
        byte[] plain = chacha(wire, 56, payloadLength, encKey, nonce);
        Object value = readNtlv(plain, new int[]{0});
        if (!(value instanceof Map)) throw new IllegalArgumentException("invalid NTLV map");
        return (Map<String, Object>) value;
    }

    public static byte[] unaryRequest(byte[] psk, byte[] siteBaseId, int timestamp, Map<String, Object> request)
            throws Exception {
        return packFrame(psk, siteBaseId, timestamp, 0x20, encodeNtlv(request));
    }

    public static byte[] streamRequest(byte[] psk, byte[] siteBaseId, byte[] salt, long sequence, int mode,
                                       int flags, int streamId, byte[] payload) throws Exception {
        byte[] nonce = new byte[12];
        System.arraycopy(salt, 0, nonce, 0, 4);
        for (int i = 0; i < 8; i++) nonce[4 + i] = (byte) (sequence >>> (56 - i * 8));
        byte[] header = new byte[56];
        byte[] prk = hmac(siteBaseId, psk);
        byte[] magic = hmac(prk, ascii("nnep2/magic"));
        header[0] = magic[0];
        header[1] = magic[1];
        header[2] = (byte) (0x20 | mode);
        header[3] = (byte) flags;
        System.arraycopy(siteBaseId, 0, header, 4, 12);
        System.arraycopy(nonce, 0, header, 20, 12);
        for (int i = 0; i < 16; i++) header[32 + i] = (byte) (0x50 + i);
        writeInt(header, 48, streamId);
        writeInt(header, 52, payload.length);
        byte[] encrypted = chacha(payload, 0, payload.length, hmac(prk, ascii("nnep2/c2e/enc")), nonce);
        byte[] tag = Arrays.copyOf(hmac(hmac(prk, ascii("nnep2/c2e/mac")), concat(header, encrypted)), 16);
        return concat(concat(header, encrypted), tag);
    }

    public static byte[] echoOpenPayload() {
        return new byte[]{7, 0, 0, 0, 1, 0, 6, 't', 'a', 'r', 'g', 'e', 't', 4, 0, 0, 0, 4, 'e', 'c', 'h', 'o'};
    }

    public static byte[] streamOpenPayload(String target, Map<String, Object> args) throws Exception {
        Map<String, Object> request = new LinkedHashMap<>();
        request.put("target", target);
        request.put("args", args);
        return encodeNtlv(request);
    }

    public static byte[] decryptResponsePayload(byte[] wire, byte[] psk, byte[] siteBaseId) throws Exception {
        byte[] prk = hmac(siteBaseId, psk);
        byte[] key = hmac(prk, ascii("nnep2/e2c/enc"));
        return chacha(wire, 56, readInt(wire, 52), key, Arrays.copyOfRange(wire, 20, 32));
    }

    public static byte[] encodeNtlv(Map<String, Object> map) throws Exception {
        ByteArrayOutputStream bytes = new ByteArrayOutputStream();
        java.io.DataOutputStream output = new java.io.DataOutputStream(bytes);
        writeNtlv(output, map);
        output.flush();
        return bytes.toByteArray();
    }

    private static void writeNtlv(java.io.DataOutputStream output, Object value) throws Exception {
        if (value == null) {
            output.writeByte(0);
        } else if (value instanceof Boolean) {
            output.writeByte(1);
            output.writeBoolean((Boolean) value);
        } else if (value instanceof Integer || value instanceof Short || value instanceof Byte) {
            output.writeByte(2);
            output.writeInt(((Number) value).intValue());
        } else if (value instanceof Long) {
            output.writeByte(3);
            output.writeLong((Long) value);
        } else if (value instanceof String) {
            byte[] bytes = ((String) value).getBytes(StandardCharsets.UTF_8);
            output.writeByte(4);
            output.writeInt(bytes.length);
            output.write(bytes);
        } else if (value instanceof byte[]) {
            byte[] bytes = (byte[]) value;
            output.writeByte(5);
            output.writeInt(bytes.length);
            output.write(bytes);
        } else if (value instanceof java.util.List) {
            java.util.List<?> list = (java.util.List<?>) value;
            output.writeByte(6);
            output.writeInt(list.size());
            for (Object item : list) writeNtlv(output, item);
        } else if (value instanceof Map) {
            Map<?, ?> map = (Map<?, ?>) value;
            output.writeByte(7);
            output.writeInt(map.size());
            for (Map.Entry<?, ?> entry : map.entrySet()) {
                byte[] key = String.valueOf(entry.getKey()).getBytes(StandardCharsets.UTF_8);
                output.writeShort(key.length);
                output.write(key);
                writeNtlv(output, entry.getValue());
            }
        } else {
            throw new IllegalArgumentException("unsupported NTLV test value: " + value.getClass());
        }
    }

    public static byte[] duplexRequest(byte[] psk, byte[] siteBaseId, int timestamp, String operation,
                                       String channel, List<byte[]> frames) throws Exception {
        Map<String, Object> request = new LinkedHashMap<>();
        request.put("op", operation);
        request.put("channel", channel);
        if (frames != null) request.put("frames", new java.util.ArrayList<byte[]>(frames));
        return packFrame(psk, siteBaseId, timestamp, 0x20, 0x40, encodeNtlv(request));
    }

    public static byte[] unaryRequest(byte[] psk, byte[] siteBaseId, int timestamp, int flags, byte[] payload)
            throws Exception {
        return packFrame(psk, siteBaseId, timestamp, 0x20, flags, payload);
    }

    private static byte[] packFrame(byte[] psk, byte[] siteBaseId, int timestamp, int mode, byte[] payload) throws Exception {
        return packFrame(psk, siteBaseId, timestamp, mode, 0, payload);
    }

    private static byte[] packFrame(byte[] psk, byte[] siteBaseId, int timestamp, int mode, int flags, byte[] payload) throws Exception {
        byte[] prk = hmac(siteBaseId, psk);
        byte[] magic = Arrays.copyOf(hmac(prk, "nnep2/magic".getBytes(StandardCharsets.UTF_8)), 2);
        byte[] nonce = new byte[12];
        writeInt(nonce, 0, timestamp);
        byte[] random = new byte[8];
        RANDOM.nextBytes(random);
        System.arraycopy(random, 0, nonce, 4, random.length);
        byte[] header = new byte[56];
        header[0] = magic[0];
        header[1] = magic[1];
        header[2] = (byte) mode;
        header[3] = (byte) flags;
        System.arraycopy(siteBaseId, 0, header, 4, 12);
        header[16] = 0x0a;
        header[17] = 0x0b;
        header[18] = 0x0c;
        header[19] = 0x0d;
        System.arraycopy(nonce, 0, header, 20, 12);
        for (int i = 0; i < 16; i++) header[32 + i] = (byte) (0x50 + i);
        writeInt(header, 52, payload.length);
        byte[] encrypted = chacha(payload, 0, payload.length, hmac(prk, ascii("nnep2/c2e/enc")), nonce);
        byte[] authenticated = concat(header, encrypted);
        byte[] tag = Arrays.copyOf(hmac(hmac(prk, ascii("nnep2/c2e/mac")), authenticated), 16);
        return concat(authenticated, tag);
    }

    private static Object readNtlv(byte[] data, int[] offset) {
        if (offset[0] >= data.length) throw new IllegalArgumentException("truncated NTLV");
        int tag = data[offset[0]++] & 255;
        switch (tag) {
            case 0x00:
                return null;
            case 0x01:
                require(data, offset[0], 1);
                return data[offset[0]++] != 0;
            case 0x02:
                require(data, offset[0], 4);
                int int32 = readInt(data, offset[0]);
                offset[0] += 4;
                return int32;
            case 0x03:
                require(data, offset[0], 8);
                long value = 0;
                for (int i = 0; i < 8; i++) value = (value << 8) | (data[offset[0]++] & 255);
                return value;
            case 0x04:
                int textLength = readCollectionLength(data, offset);
                require(data, offset[0], textLength);
                String text = new String(data, offset[0], textLength, StandardCharsets.UTF_8);
                offset[0] += textLength;
                return text;
            case 0x05:
                int byteLength = readCollectionLength(data, offset);
                require(data, offset[0], byteLength);
                byte[] bytes = Arrays.copyOfRange(data, offset[0], offset[0] + byteLength);
                offset[0] += byteLength;
                return bytes;
            case 0x06:
                int listSize = readCollectionLength(data, offset);
                java.util.List<Object> list = new java.util.ArrayList<>();
                for (int i = 0; i < listSize; i++) list.add(readNtlv(data, offset));
                return list;
            case 0x07:
                int mapSize = readCollectionLength(data, offset);
                Map<String, Object> map = new LinkedHashMap<>();
                for (int i = 0; i < mapSize; i++) {
                    require(data, offset[0], 2);
                    int keyLength = ((data[offset[0]++] & 255) << 8) | (data[offset[0]++] & 255);
                    require(data, offset[0], keyLength);
                    String key = new String(data, offset[0], keyLength, StandardCharsets.UTF_8);
                    offset[0] += keyLength;
                    map.put(key, readNtlv(data, offset));
                }
                return map;
            default:
                throw new IllegalArgumentException("unknown NTLV tag: " + tag);
        }
    }

    private static int readCollectionLength(byte[] data, int[] offset) {
        require(data, offset[0], 4);
        int length = readInt(data, offset[0]);
        offset[0] += 4;
        if (length < 0) throw new IllegalArgumentException("invalid NTLV length");
        return length;
    }

    private static void require(byte[] data, int offset, int length) {
        if (length < 0 || offset < 0 || offset + length > data.length) {
            throw new IllegalArgumentException("truncated NTLV value");
        }
    }

    private static byte[] chacha(byte[] source, int offset, int length, byte[] key, byte[] nonce) {
        byte[] result = new byte[length];
        int[] state = new int[16];
        int[] working = new int[16];
        state[0] = 0x61707865;
        state[1] = 0x3320646e;
        state[2] = 0x79622d32;
        state[3] = 0x6b206574;
        for (int index = 0; index < 8; index++) state[index + 4] = readLittleInt(key, index * 4);
        state[13] = readLittleInt(nonce, 0);
        state[14] = readLittleInt(nonce, 4);
        state[15] = readLittleInt(nonce, 8);
        byte[] block = new byte[64];
        for (int blockOffset = 0; blockOffset < length; blockOffset += 64) {
            state[12] = 1 + blockOffset / 64;
            System.arraycopy(state, 0, working, 0, 16);
            for (int round = 0; round < 10; round++) {
                quarterRound(working, 0, 4, 8, 12);
                quarterRound(working, 1, 5, 9, 13);
                quarterRound(working, 2, 6, 10, 14);
                quarterRound(working, 3, 7, 11, 15);
                quarterRound(working, 0, 5, 10, 15);
                quarterRound(working, 1, 6, 11, 12);
                quarterRound(working, 2, 7, 8, 13);
                quarterRound(working, 3, 4, 9, 14);
            }
            for (int index = 0; index < 16; index++) writeLittleInt(block, index * 4, working[index] + state[index]);
            int count = Math.min(64, length - blockOffset);
            for (int index = 0; index < count; index++) {
                result[blockOffset + index] = (byte) (source[offset + blockOffset + index] ^ block[index]);
            }
        }
        return result;
    }

    private static void quarterRound(int[] state, int first, int second, int third, int fourth) {
        state[first] += state[second];
        state[fourth] = Integer.rotateLeft(state[fourth] ^ state[first], 16);
        state[third] += state[fourth];
        state[second] = Integer.rotateLeft(state[second] ^ state[third], 12);
        state[first] += state[second];
        state[fourth] = Integer.rotateLeft(state[fourth] ^ state[first], 8);
        state[third] += state[fourth];
        state[second] = Integer.rotateLeft(state[second] ^ state[third], 7);
    }

    private static int readLittleInt(byte[] value, int offset) {
        return (value[offset] & 255) | ((value[offset + 1] & 255) << 8)
                | ((value[offset + 2] & 255) << 16) | ((value[offset + 3] & 255) << 24);
    }

    private static void writeLittleInt(byte[] value, int offset, int number) {
        value[offset] = (byte) number;
        value[offset + 1] = (byte) (number >>> 8);
        value[offset + 2] = (byte) (number >>> 16);
        value[offset + 3] = (byte) (number >>> 24);
    }

    private static byte[] hmac(byte[] key, byte[] data) throws GeneralSecurityException {
        Mac mac = Mac.getInstance("HmacSHA256");
        mac.init(new SecretKeySpec(key, "HmacSHA256"));
        return mac.doFinal(data);
    }

    private static byte[] sha256(byte[] data) throws GeneralSecurityException {
        return MessageDigest.getInstance("SHA-256").digest(data);
    }

    private static byte[] ascii(String value) {
        return value.getBytes(StandardCharsets.US_ASCII);
    }

    private static int readInt(byte[] data, int offset) {
        return ((data[offset] & 255) << 24) | ((data[offset + 1] & 255) << 16)
                | ((data[offset + 2] & 255) << 8) | (data[offset + 3] & 255);
    }

    private static void writeInt(byte[] data, int offset, int value) {
        data[offset] = (byte) (value >>> 24);
        data[offset + 1] = (byte) (value >>> 16);
        data[offset + 2] = (byte) (value >>> 8);
        data[offset + 3] = (byte) value;
    }

    private static byte[] concat(byte[]... parts) {
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        for (byte[] part : parts) out.write(part, 0, part.length);
        return out.toByteArray();
    }
}
