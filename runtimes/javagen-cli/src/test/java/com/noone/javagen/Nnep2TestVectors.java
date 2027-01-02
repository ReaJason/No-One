package com.noone.javagen;

import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.nio.ByteBuffer;
import java.nio.charset.StandardCharsets;
import java.security.GeneralSecurityException;
import java.security.MessageDigest;
import java.security.SecureRandom;
import java.util.Arrays;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.zip.GZIPInputStream;
import javax.crypto.Cipher;
import javax.crypto.Mac;
import javax.crypto.spec.GCMParameterSpec;
import javax.crypto.spec.IvParameterSpec;
import javax.crypto.spec.SecretKeySpec;

public final class Nnep2TestVectors {
    public static final int SUITE_AES_128_GCM = 0x01;
    public static final int SUITE_AES_128_CTR_HMAC = 0x02;
    private static final SecureRandom RANDOM = new SecureRandom();

    private Nnep2TestVectors() {
    }

    public static byte[] defaultSiteBaseId(byte[] psk) throws GeneralSecurityException {
        return Arrays.copyOf(sha256(concat("NNEP2-EP".getBytes(StandardCharsets.US_ASCII), psk)), 12);
    }

    public static byte[] magic(byte[] psk, byte[] siteBaseId) throws GeneralSecurityException {
        byte[] prk = hmac(siteBaseId, psk);
        return Arrays.copyOf(hmac(prk, ascii("nnep5/magic\1")), 2);
    }

    public static byte[] newChannelToken(byte[] psk, byte[] siteBaseId) throws GeneralSecurityException {
        return randomBytes(16);
    }

    public static String hex(byte[] data) {
        StringBuilder sb = new StringBuilder(data.length * 2);
        for (byte b : data) sb.append(String.format("%02x", b & 0xff));
        return sb.toString();
    }

    public static byte[] randomBytes(int len) {
        byte[] out = new byte[len];
        RANDOM.nextBytes(out);
        return out;
    }

    public static byte[] pingRequest(byte[] psk, byte[] siteBaseId, int timestamp) throws Exception {
        byte[] payload = new byte[]{0x07, 0, 0, 0, 1, 0, 2, 'o', 'p', 0x04, 0, 0, 0, 4, 'p', 'i', 'n', 'g'};
        return packFrame(psk, siteBaseId, timestamp, 0x50, 0, SUITE_AES_128_CTR_HMAC, payload);
    }

    public static byte[] handshakeRequest(byte[] psk, byte[] siteBaseId, int timestamp) throws Exception {
        byte[] payload = new byte[]{0x07, 0, 0, 0, 1, 0, 3, 'v', 'e', 'r', 0x02, 0, 0, 0, 5};
        return packFrame(psk, siteBaseId, timestamp, 0x51, 0, SUITE_AES_128_CTR_HMAC, payload);
    }

    public static byte[] sessionOpenRequest(byte[] psk, byte[] siteBaseId, int timestamp, byte[] clientSalt) throws Exception {
        Map<String, Object> req = new LinkedHashMap<>();
        req.put("op", "session_open");
        req.put("suites", new byte[]{(byte) SUITE_AES_128_GCM, (byte) SUITE_AES_128_CTR_HMAC});
        req.put("client_salt", clientSalt);
        return packFrame(psk, siteBaseId, timestamp, 0x51, 0, SUITE_AES_128_CTR_HMAC, encodeNtlv(req));
    }

    public static byte[] duplexOpenRequest(byte[] psk, byte[] siteBaseId, int timestamp,
                                           String channelHex, byte[] clientSalt, boolean rawBinary) throws Exception {
        Map<String, Object> req = new LinkedHashMap<>();
        req.put("op", "duplex_open");
        req.put("channel", channelHex);
        req.put("suites", new byte[]{(byte) SUITE_AES_128_GCM, (byte) SUITE_AES_128_CTR_HMAC});
        req.put("client_salt", clientSalt);
        req.put("raw_binary", rawBinary);
        return packFrame(psk, siteBaseId, timestamp, 0x50, 0x40, SUITE_AES_128_CTR_HMAC, encodeNtlv(req));
    }

    public static byte[] duplexUpBinary(byte[] psk, byte[] siteBaseId, byte[] channelToken, long batchSeq, byte[]... frames)
            throws Exception {
        ByteArrayOutputStream body = new ByteArrayOutputStream();
        for (byte[] f : frames) body.write(f, 0, f.length);
        byte[] framesBytes = body.toByteArray();
        ByteBuffer plainHdr = ByteBuffer.allocate(24);
        plainHdr.put(channelToken, 0, 16);
        plainHdr.putLong(batchSeq);
        byte[] prk = hmac(siteBaseId, psk);
        byte[] encKey = hmac(prk, ascii("nnep5/c2e/enc\1"));
        byte[] macKey = hmac(prk, ascii("nnep5/c2e/mac\1"));
        byte[] upNonce = randomBytes(12);
        byte[] aad = implicitStatelessAad(0x51, 0, SUITE_AES_128_CTR_HMAC, framesBytes.length, upNonce);
        byte[] sealedHdr = sealStateless(SUITE_AES_128_CTR_HMAC, encKey, macKey, upNonce, aad, plainHdr.array());
        return concat(sealedHdr, framesBytes);
    }

    public static byte[] duplexCloseBinary(byte[] psk, byte[] siteBaseId, byte[] channelToken) throws Exception {
        return duplexUpBinary(psk, siteBaseId, channelToken, -1L);
    }

    public static int unmaskDuplexInitLen(byte[] psk, byte[] siteBaseId, byte[] clientSalt, byte[] prefix4)
            throws GeneralSecurityException {
        if (prefix4 == null || prefix4.length < 4) throw new IllegalArgumentException("short duplex init len");
        byte[] prk = hmac(siteBaseId, psk);
        byte[] mask = hmac(prk, concat(ascii("nnep5/duplex/initlen"), clientSalt));
        return readInt(prefix4, 0) ^ readInt(mask, 0);
    }

    public static final class UnpackedResponse {
        public final byte[] header;
        public final byte[] payload;
        public final int version;
        public final int mode;
        public final int flags;
        public final int suite;
        public final byte[] siteBaseId;

        UnpackedResponse(byte[] header, byte[] payload) {
            this.header = header;
            this.payload = payload;
            this.version = (header[2] >>> 4) & 15;
            this.mode = header[2] & 15;
            this.flags = header[3] & 255;
            this.suite = header[4] & 255;
            this.siteBaseId = Arrays.copyOfRange(header, 8, 20);
        }
    }

    @SuppressWarnings("unchecked")
    public static Map<String, Object> unpackResponse(byte[] wire, byte[] psk, byte[] siteBaseId) throws Exception {
        byte[] plain = decryptResponsePayload(wire, psk, siteBaseId);
        Object value = readNtlv(plain, new int[]{0});
        if (!(value instanceof Map)) throw new IllegalArgumentException("invalid NTLV map");
        return (Map<String, Object>) value;
    }

    public static UnpackedResponse unpackResponseFrame(byte[] wire, byte[] psk, byte[] siteBaseId) throws Exception {
        if (wire == null || wire.length < 76) {
            throw new IllegalArgumentException("invalid NNEP5 response");
        }
        byte[] prk = hmac(siteBaseId, psk);
        byte[] m = Arrays.copyOf(hmac(prk, ascii("nnep5/magic\1")), 2);
        byte[] encKey = hmac(prk, ascii("nnep5/e2c/enc\1"));
        byte[] macKey = hmac(prk, ascii("nnep5/e2c/mac\1"));
        byte[] outerNonce = Arrays.copyOfRange(wire, 0, 12);
        byte[] ct = Arrays.copyOfRange(wire, 12, wire.length - 16);
        byte[] tag = Arrays.copyOfRange(wire, wire.length - 16, wire.length);
        int[] suites = new int[]{SUITE_AES_128_GCM, SUITE_AES_128_CTR_HMAC};
        for (int suite : suites) {
            byte[] aad = implicitStatelessAad(0x50, 1, suite, ct.length, outerNonce);
            byte[] inner;
            try {
                inner = openStateless(suite, encKey, macKey, outerNonce, aad, ct, tag);
            } catch (Exception ignored) {
                continue;
            }
            if (inner.length < 48 || inner[0] != m[0] || inner[1] != m[1]) continue;
            if (((inner[2] >>> 4) & 15) != 5 || (inner[3] & 1) == 0 || (inner[4] & 255) != suite) continue;
            int payloadLength = ((inner[5] & 255) << 16) | ((inner[6] & 255) << 8) | (inner[7] & 255);
            if (payloadLength != inner.length - 48) throw new IllegalArgumentException("invalid response length");
            byte[] plain = Arrays.copyOfRange(inner, 48, inner.length);
            if ((inner[3] & 0x08) != 0 && plain.length > 0) plain = gunzip(plain);
            return new UnpackedResponse(Arrays.copyOf(inner, 48), plain);
        }
        throw new IllegalArgumentException("invalid NNEP5 response");
    }

    public static byte[] decryptResponsePayload(byte[] wire, byte[] psk, byte[] siteBaseId) throws Exception {
        return unpackResponseFrame(wire, psk, siteBaseId).payload;
    }

    public static byte[] unaryRequest(byte[] psk, byte[] siteBaseId, int timestamp, Map<String, Object> request)
            throws Exception {
        return packFrame(psk, siteBaseId, timestamp, 0x50, 0, SUITE_AES_128_CTR_HMAC, encodeNtlv(request));
    }

    public static byte[] unaryRequest(byte[] psk, byte[] siteBaseId, int timestamp, int flags, byte[] payload)
            throws Exception {
        return packFrame(psk, siteBaseId, timestamp, 0x50, flags, SUITE_AES_128_CTR_HMAC, payload);
    }

    public static byte[] echoOpenPayload() {
        return genericOpenPayload("echo", null);
    }

    public static byte[] streamOpenPayload(String target, Map<String, Object> args) throws Exception {
        return genericOpenPayload(target, args);
    }

    public static byte[] genericOpenPayload(String target, Map<String, Object> args) {
        try {
            byte[] t = target.getBytes(StandardCharsets.UTF_8);
            byte[] encodedArgs = (args == null || args.isEmpty()) ? new byte[0] : encodeNtlv(args);
            byte[] out = new byte[2 + t.length + encodedArgs.length];
            out[0] = 0x00;
            out[1] = (byte) t.length;
            System.arraycopy(t, 0, out, 2, t.length);
            if (encodedArgs.length > 0) System.arraycopy(encodedArgs, 0, out, 2 + t.length, encodedArgs.length);
            return out;
        } catch (Exception e) {
            throw new IllegalStateException(e);
        }
    }

    public static final class StatefulFrame {
        public final int mode;
        public final int flags;
        public final int streamId;
        public final byte[] payload;

        StatefulFrame(int mode, int flags, int streamId, byte[] payload) {
            this.mode = mode;
            this.flags = flags;
            this.streamId = streamId;
            this.payload = payload;
        }
    }

    public static final class SessionState {
        public final int suite;
        private final byte[] c2eEnc;
        private final byte[] c2eMac;
        private final byte[] c2eIv;
        private final byte[] c2eHdr;
        private final byte[] c2eHiv;
        private final byte[] e2cEnc;
        private final byte[] e2cMac;
        private final byte[] e2cIv;
        private final byte[] e2cHdr;
        private final byte[] e2cHiv;
        private long c2eSeq;
        private long e2cSeq;

        private SessionState(int suite, byte[] c2eEnc, byte[] c2eMac, byte[] c2eIv, byte[] c2eHdr, byte[] c2eHiv,
                             byte[] e2cEnc, byte[] e2cMac, byte[] e2cIv, byte[] e2cHdr, byte[] e2cHiv) {
            this.suite = suite;
            this.c2eEnc = c2eEnc;
            this.c2eMac = c2eMac;
            this.c2eIv = c2eIv;
            this.c2eHdr = c2eHdr;
            this.c2eHiv = c2eHiv;
            this.e2cEnc = e2cEnc;
            this.e2cMac = e2cMac;
            this.e2cIv = e2cIv;
            this.e2cHdr = e2cHdr;
            this.e2cHiv = e2cHiv;
        }

        public static SessionState fromHandshakeResponse(byte[] psk, byte[] siteBaseId,
                                                         byte[] clientSalt, byte[] responseWire) throws Exception {
            Map<String, Object> resp = unpackResponse(responseWire, psk, siteBaseId);
            if (!"ok".equals(resp.get("status"))) {
                throw new IllegalArgumentException("session handshake rejected: " + resp);
            }
            int suite = ((Number) resp.get("suite")).intValue();
            byte[] serverSalt = (byte[]) resp.get("server_salt");
            return derive(psk, siteBaseId, clientSalt, serverSalt, suite);
        }

        public static SessionState derive(byte[] psk, byte[] siteBaseId,
                                          byte[] clientSalt, byte[] serverSalt, int suite) throws Exception {
            byte[] prk = hmac(siteBaseId, psk);
            byte[] seed = concat(clientSalt, serverSalt);
            int keyLen = (suite == SUITE_AES_128_GCM || suite == SUITE_AES_128_CTR_HMAC) ? 16 : 32;
            byte[] c2eEnc = Arrays.copyOf(hmac(prk, concat(ascii("nnep5/sess/c2e/enc"), seed)), keyLen);
            byte[] c2eMac = hmac(prk, concat(ascii("nnep5/sess/c2e/mac"), seed));
            byte[] c2eIv = Arrays.copyOf(hmac(prk, concat(ascii("nnep5/sess/c2e/iv"), seed)), 12);
            byte[] c2eHdr = Arrays.copyOf(hmac(prk, concat(ascii("nnep5/sess/c2e/hdr"), seed)), keyLen);
            byte[] c2eHiv = Arrays.copyOf(hmac(prk, concat(ascii("nnep5/sess/c2e/hiv"), seed)), 12);
            byte[] e2cEnc = Arrays.copyOf(hmac(prk, concat(ascii("nnep5/sess/e2c/enc"), seed)), keyLen);
            byte[] e2cMac = hmac(prk, concat(ascii("nnep5/sess/e2c/mac"), seed));
            byte[] e2cIv = Arrays.copyOf(hmac(prk, concat(ascii("nnep5/sess/e2c/iv"), seed)), 12);
            byte[] e2cHdr = Arrays.copyOf(hmac(prk, concat(ascii("nnep5/sess/e2c/hdr"), seed)), keyLen);
            byte[] e2cHiv = Arrays.copyOf(hmac(prk, concat(ascii("nnep5/sess/e2c/hiv"), seed)), 12);
            return new SessionState(suite, c2eEnc, c2eMac, c2eIv, c2eHdr, c2eHiv,
                    e2cEnc, e2cMac, e2cIv, e2cHdr, e2cHiv);
        }

        public byte[] packC2E(int mode, int flags, int streamId, byte[] payload) throws Exception {
            byte[] hdr = new byte[9];
            hdr[0] = (byte) (((mode & 15) << 4) | (flags & 15));
            writeInt(hdr, 1, streamId);
            writeInt(hdr, 5, payload.length);
            long seq = c2eSeq++;
            byte[] masked = maskHeader(suite, c2eHdr, c2eHiv, seq, hdr);
            byte[] nonce = seqNonce(c2eIv, seq);
            return sealStateful(suite, c2eEnc, c2eMac, nonce, masked, payload);
        }

        public int peekE2CPayloadLen(byte[] masked9) throws Exception {
            if (masked9 == null || masked9.length < 9) throw new IllegalArgumentException("short masked header");
            byte[] plainHdr = maskHeader(suite, e2cHdr, e2cHiv, e2cSeq, masked9);
            return readInt(plainHdr, 5);
        }

        public StatefulFrame unpackE2C(byte[] wire) throws Exception {
            if (wire == null || wire.length < 25) throw new IllegalArgumentException("short stateful frame");
            long seq = e2cSeq++;
            byte[] masked = Arrays.copyOf(wire, 9);
            byte[] plainHdr = maskHeader(suite, e2cHdr, e2cHiv, seq, masked);
            int typeAndFlags = plainHdr[0] & 255;
            int mode = (typeAndFlags >>> 4) & 15;
            int flags = typeAndFlags & 15;
            if ((flags & 1) == 0) throw new IllegalArgumentException("expected E2C response flag");
            int streamId = readInt(plainHdr, 1);
            int plen = readInt(plainHdr, 5);
            if (plen != wire.length - 25) throw new IllegalArgumentException("stateful length mismatch");
            byte[] nonce = seqNonce(e2cIv, seq);
            byte[] ct = Arrays.copyOfRange(wire, 9, 9 + plen);
            byte[] tag = Arrays.copyOfRange(wire, 9 + plen, wire.length);
            byte[] plain = openStateful(suite, e2cEnc, e2cMac, nonce, masked, ct, tag);
            if ((flags & 0x08) != 0 && plain.length > 0) plain = gunzip(plain);
            return new StatefulFrame(mode, flags, streamId, plain);
        }

        @SuppressWarnings("unchecked")
        public Map<String, Object> unpackE2CNtlv(byte[] wire) throws Exception {
            StatefulFrame f = unpackE2C(wire);
            Object v = readNtlv(f.payload, new int[]{0});
            return (Map<String, Object>) v;
        }
    }

    private static byte[] seqNonce(byte[] iv, long seq) {
        byte[] nonce = Arrays.copyOf(iv, 12);
        for (int i = 0; i < 8; i++) {
            nonce[4 + i] ^= (byte) (seq >>> (56 - i * 8));
        }
        return nonce;
    }

    private static byte[] maskHeader(int suite, byte[] hdrKey, byte[] hdrIv, long seq, byte[] hdr9) throws Exception {
        byte[] nonce = seqNonce(hdrIv, seq);
        if (suite == SUITE_AES_128_GCM || suite == SUITE_AES_128_CTR_HMAC) {
            byte[] block = new byte[16];
            System.arraycopy(nonce, 0, block, 0, 12);
            block[15] = 1;
            Cipher c = Cipher.getInstance("AES/ECB/NoPadding");
            c.init(Cipher.ENCRYPT_MODE, new SecretKeySpec(hdrKey, 0, 16, "AES"));
            byte[] ks = c.doFinal(block);
            byte[] out = new byte[9];
            for (int i = 0; i < 9; i++) out[i] = (byte) (hdr9[i] ^ ks[i]);
            return out;
        }
        throw new IllegalArgumentException("unsupported test suite: " + suite);
    }

    private static byte[] implicitStatelessAad(int kind, int dir, int suite, int len, byte[] outerNonce) {
        byte[] aad = new byte[19];
        aad[0] = (byte) kind;
        aad[1] = (byte) dir;
        aad[2] = (byte) suite;
        writeInt(aad, 3, len);
        System.arraycopy(outerNonce, 0, aad, 7, 12);
        return aad;
    }

    private static byte[] sealStateless(int suite, byte[] encKey, byte[] macKey, byte[] nonce,
                                        byte[] aad, byte[] plain) throws Exception {
        if (suite == SUITE_AES_128_GCM) {
            Cipher c = Cipher.getInstance("AES/GCM/NoPadding");
            c.init(Cipher.ENCRYPT_MODE, new SecretKeySpec(encKey, 0, 16, "AES"), new GCMParameterSpec(128, nonce));
            c.updateAAD(aad);
            byte[] ctAndTag = c.doFinal(plain);
            return concat(nonce, ctAndTag);
        }
        if (suite == SUITE_AES_128_CTR_HMAC) {
            byte[] ct = aesCtr(Cipher.ENCRYPT_MODE, encKey, nonce, plain);
            byte[] tag = Arrays.copyOf(hmac(macKey, concat(aad, ct)), 16);
            return concat(nonce, ct, tag);
        }
        throw new IllegalArgumentException("unsupported test suite: " + suite);
    }

    private static byte[] openStateless(int suite, byte[] encKey, byte[] macKey, byte[] nonce,
                                        byte[] aad, byte[] ct, byte[] tag) throws Exception {
        if (suite == SUITE_AES_128_GCM) {
            Cipher c = Cipher.getInstance("AES/GCM/NoPadding");
            c.init(Cipher.DECRYPT_MODE, new SecretKeySpec(encKey, 0, 16, "AES"), new GCMParameterSpec(128, nonce));
            c.updateAAD(aad);
            return c.doFinal(concat(ct, tag));
        }
        if (suite == SUITE_AES_128_CTR_HMAC) {
            byte[] expected = Arrays.copyOf(hmac(macKey, concat(aad, ct)), 16);
            if (!MessageDigest.isEqual(expected, tag)) throw new IllegalArgumentException("invalid response tag");
            return aesCtr(Cipher.DECRYPT_MODE, encKey, nonce, ct);
        }
        throw new IllegalArgumentException("unsupported test suite: " + suite);
    }

    private static byte[] sealStateful(int suite, byte[] encKey, byte[] macKey, byte[] nonce,
                                       byte[] aad, byte[] plain) throws Exception {
        if (suite == SUITE_AES_128_GCM) {
            Cipher c = Cipher.getInstance("AES/GCM/NoPadding");
            c.init(Cipher.ENCRYPT_MODE, new SecretKeySpec(encKey, 0, 16, "AES"), new GCMParameterSpec(128, nonce));
            c.updateAAD(aad);
            return concat(aad, c.doFinal(plain));
        }
        if (suite == SUITE_AES_128_CTR_HMAC) {
            byte[] ct = aesCtr(Cipher.ENCRYPT_MODE, encKey, nonce, plain);
            byte[] tag = Arrays.copyOf(hmac(macKey, concat(nonce, aad, ct)), 16);
            return concat(aad, ct, tag);
        }
        throw new IllegalArgumentException("unsupported test suite: " + suite);
    }

    private static byte[] openStateful(int suite, byte[] encKey, byte[] macKey, byte[] nonce,
                                       byte[] aad, byte[] ct, byte[] tag) throws Exception {
        if (suite == SUITE_AES_128_GCM) {
            Cipher c = Cipher.getInstance("AES/GCM/NoPadding");
            c.init(Cipher.DECRYPT_MODE, new SecretKeySpec(encKey, 0, 16, "AES"), new GCMParameterSpec(128, nonce));
            c.updateAAD(aad);
            return c.doFinal(concat(ct, tag));
        }
        if (suite == SUITE_AES_128_CTR_HMAC) {
            byte[] expected = Arrays.copyOf(hmac(macKey, concat(nonce, aad, ct)), 16);
            if (!MessageDigest.isEqual(expected, tag)) throw new IllegalArgumentException("invalid stateful tag");
            return aesCtr(Cipher.DECRYPT_MODE, encKey, nonce, ct);
        }
        throw new IllegalArgumentException("unsupported test suite: " + suite);
    }

    private static byte[] aesCtr(int opmode, byte[] key, byte[] nonce, byte[] data) throws Exception {
        if (data.length == 0) return new byte[0];
        byte[] iv = new byte[16];
        System.arraycopy(nonce, 0, iv, 0, 12);
        iv[15] = 1;
        Cipher c = Cipher.getInstance("AES/CTR/NoPadding");
        c.init(opmode, new SecretKeySpec(key, 0, 16, "AES"), new IvParameterSpec(iv));
        return c.doFinal(data);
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
        } else if (value instanceof List) {
            List<?> list = (List<?>) value;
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

    private static byte[] gunzip(byte[] compressed) throws Exception {
        try (GZIPInputStream gis = new GZIPInputStream(new ByteArrayInputStream(compressed));
             ByteArrayOutputStream out = new ByteArrayOutputStream()) {
            byte[] buf = new byte[4096];
            int n;
            while ((n = gis.read(buf)) >= 0) out.write(buf, 0, n);
            return out.toByteArray();
        }
    }

    private static byte[] packFrame(byte[] psk, byte[] siteBaseId, int timestamp, int verMode,
                                    int flags, int suite, byte[] payload) throws Exception {
        byte[] prk = hmac(siteBaseId, psk);
        byte[] m = Arrays.copyOf(hmac(prk, ascii("nnep5/magic\1")), 2);
        byte[] innerNonce = new byte[12];
        writeInt(innerNonce, 0, timestamp);
        byte[] random = new byte[8];
        RANDOM.nextBytes(random);
        System.arraycopy(random, 0, innerNonce, 4, random.length);
        byte[] header = new byte[48];
        header[0] = m[0];
        header[1] = m[1];
        header[2] = (byte) verMode;
        header[3] = (byte) flags;
        header[4] = (byte) suite;
        header[5] = (byte) ((payload.length >>> 16) & 255);
        header[6] = (byte) ((payload.length >>> 8) & 255);
        header[7] = (byte) (payload.length & 255);
        System.arraycopy(siteBaseId, 0, header, 8, 12);
        header[20] = 0x0a;
        header[21] = 0x0b;
        header[22] = 0x0c;
        header[23] = 0x0d;
        System.arraycopy(innerNonce, 0, header, 24, 12);
        for (int i = 0; i < 12; i++) header[36 + i] = (byte) (0x50 + i);
        byte[] inner = concat(header, payload);
        byte[] outerNonce = randomBytes(12);
        byte[] aad = implicitStatelessAad(0x50, 0, suite, inner.length, outerNonce);
        byte[] encKey = hmac(prk, ascii("nnep5/c2e/enc\1"));
        byte[] macKey = hmac(prk, ascii("nnep5/c2e/mac\1"));
        return sealStateless(suite, encKey, macKey, outerNonce, aad, inner);
    }

    public static Object decodeNtlv(byte[] data) {
        return readNtlv(data, new int[]{0});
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
