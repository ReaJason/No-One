import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.nio.ByteBuffer;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.security.SecureRandom;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Hashtable;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.zip.GZIPInputStream;
import javax.crypto.Cipher;
import javax.crypto.Mac;
import javax.crypto.spec.GCMParameterSpec;
import javax.crypto.spec.SecretKeySpec;

/** NNEP/4.0 JDK 8+ microkernel HTTP core connector (suite 0x01 AES-128-GCM in-place). */
@SuppressWarnings({"unchecked", "rawtypes"})
public final class NoOneConnector_j8 extends ClassLoader {
    public static final int FLAG_RESPONSE = 0x01;
    public static final int FLAG_ERROR = 0x10;
    public static final int MODE_UNARY = 0;
    public static final int MODE_HANDSHAKE = 1;
    public static final int MODE_KEEPALIVE = 7;

    private static final int POOL_CAP = 65600;
    private static final Object BAD_NTLV = new Object();
    private static final ThreadLocal GCM_TL = new ThreadLocal();
    private static final ThreadLocal MAC_TL = new ThreadLocal();
    private static final ArrayDeque POOL = new ArrayDeque(32);

    private byte[] siteBaseId, endpointId, prk, magic, bootInstanceId, epochSalt, stagedMuxSha, stagedBridgeSha;
    private SecretKeySpec c2eEncSpec, e2cEncSpec;
    private int runtimeFlags, cacheBytes;
    private SecureRandom rng;
    private LinkedHashMap pluginCache, replayCache;
    private Object transportLock, installedCollector;
    private volatile Object muxEngine;
    private final Object hostHook;

    public NoOneConnector_j8(byte[] psk, Object collector) {
        this(psk);
        if (collector == null) throw new IllegalArgumentException();
        installedCollector = collector;
    }

    public NoOneConnector_j8(byte[] psk) { this(psk, null, 0, null); }

    public NoOneConnector_j8(byte[] psk, byte[] sid, int flags) { this(psk, sid, flags, null); }

    public NoOneConnector_j8(byte[] psk, byte[] sid, int flags, Object hook) {
        super();
        if (psk == null || psk.length != 32) throw new IllegalArgumentException();
        if (sid == null || sid.length == 0) {
            byte[] p = "NNEP2-EP".getBytes(StandardCharsets.UTF_8);
            byte[] in = new byte[p.length + 32];
            System.arraycopy(p, 0, in, 0, p.length);
            System.arraycopy(psk, 0, in, p.length, 32);
            sid = Arrays.copyOf(sha256(in), 12);
        }
        if (sid.length != 12) throw new IllegalArgumentException();
        siteBaseId = sid.clone();
        prk = hmacSha256(siteBaseId, psk);
        magic = Arrays.copyOf(hmacSha256(prk, "nnep4/magic\u0001".getBytes(StandardCharsets.UTF_8)), 2);
        c2eEncSpec = new SecretKeySpec(Arrays.copyOf(hmacSha256(prk, "nnep4/c2e/enc\u0001".getBytes(StandardCharsets.UTF_8)), 16), "AES");
        e2cEncSpec = new SecretKeySpec(Arrays.copyOf(hmacSha256(prk, "nnep4/e2c/enc\u0001".getBytes(StandardCharsets.UTF_8)), 16), "AES");
        rng = new SecureRandom();
        endpointId = new byte[16];
        rng.nextBytes(endpointId);
        System.arraycopy(siteBaseId, 0, endpointId, 0, 12);
        byte[] boot = new byte[8];
        rng.nextBytes(boot);
        bootInstanceId = hex(boot).getBytes(StandardCharsets.UTF_8);
        epochSalt = new byte[4];
        rng.nextBytes(epochSalt);
        runtimeFlags = flags;
        hostHook = hook;
        pluginCache = new LinkedHashMap();
        replayCache = new LinkedHashMap();
        transportLock = new Object();
    }

    private NoOneConnector_j8(ClassLoader parent) {
        super(parent);
        hostHook = null;
    }

    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] c = (Object[]) obj;
        if (c.length == 0) return false;
        if (c[0] instanceof byte[]) return frameCall(c, 0);
        if (!(c[0] instanceof String)) return false;
        String a = (String) c[0];
        if ("frame".equals(a)) return frameCall(c, 1);
        if ("shutdown".equals(a)) {
            synchronized (transportLock) { unstageLocked(); }
            handlePluginCache("plugin_unload", null);
            GCM_TL.remove(); MAC_TL.remove();
            return true;
        }
        if (a.startsWith("mux_")) {
            Object e = muxEngine;
            return e != null && e.equals(c);
        }
        if (!a.startsWith("_")) return false;
        try {
            if ("_magic".equals(a)) { ((Object[]) c[1])[0] = magic.clone(); return true; }
            if ("_is_duplex_up".equals(a)) {
                byte[] w = (byte[]) c[1];
                return w != null && w.length >= 24 && w[0] == magic[0] && w[1] == magic[1] && (w[2] & 255) == 0x3F && (w[3] & 255) == 0x40;
            }
            if ("_unpack".equals(a)) {
                Object[] o = (Object[]) c[5];
                return (o[0] = unpackFrame((byte[]) c[1], ((Boolean) c[2]).booleanValue(), ((Integer) c[3]).intValue(), !"peek".equals(c[4]))) != null;
            }
            if ("_pack".equals(a)) {
                ((Object[]) c[7])[0] = packFrame(((Integer) c[1]).intValue(), ((Integer) c[2]).intValue(), (byte[]) c[4], (byte[]) c[5], (byte[]) c[6]);
                return true;
            }
            if ("_derive_session".equals(a)) {
                byte[] cs = (byte[]) c[1], ss = (byte[]) c[2];
                int st = ((Number) c[3]).intValue();
                if (cs == null || cs.length != 16 || ss == null || ss.length != 16 || (st != 1 && st != 2)) return false;
                String[] ls = {"c2e/enc", "c2e/mac", "c2e/iv", "e2c/enc", "e2c/mac", "e2c/iv"};
                int[] ns = {16, 32, 12, 16, 32, 12};
                Object[] k = new Object[6];
                for (int i = 0; i < 6; i++) {
                    byte[] lb = ("nnep4/sess/" + ls[i]).getBytes(StandardCharsets.UTF_8);
                    byte[] m = new byte[lb.length + 32];
                    System.arraycopy(lb, 0, m, 0, lb.length);
                    System.arraycopy(cs, 0, m, lb.length, 16);
                    System.arraycopy(ss, 0, m, lb.length + 16, 16);
                    k[i] = Arrays.copyOf(hmacSha256(prk, m), ns[i]);
                }
                ((Object[]) c[4])[0] = k;
                return true;
            }
            if ("_handle_stream0_rpc".equals(a)) {
                Map p = decodeMap((byte[]) c[1]);
                if (p == null) return false;
                Map r;
                try { r = dispatch(p); } catch (Throwable t) { r = err("exec_failed", t.toString()); }
                boolean isErr = r != null && "error".equals(str(r.get("status")));
                byte[] pay = encodeNTLV(r);
                if (pay.length > 1048572) { isErr = true; pay = encodeNTLV(err("payload_too_large", null)); }
                Object[] o = (Object[]) c[2];
                o[0] = pay;
                if (o.length >= 2) o[1] = Boolean.valueOf(isErr);
                return true;
            }
            if ("_handle_stream0".equals(a)) {
                return (((Object[]) c[5])[0] = handleStream0(((Integer) c[1]).intValue(), (byte[]) c[2], (byte[]) c[3], ((Integer) c[4]).intValue())) != null;
            }
            if ("_runtime_flags".equals(a)) { ((Object[]) c[1])[0] = Integer.valueOf(runtimeFlags); return true; }
            if ("_get_cached_plugin".equals(a)) {
                Object[] e;
                synchronized (pluginCache) { e = (Object[]) pluginCache.get(str(c[1])); }
                ((Object[]) c[2])[0] = e != null ? e[3] : null;
                return e != null;
            }
            if ("_decode_ntlv".equals(a)) return (((Object[]) c[2])[0] = decodeMap((byte[]) c[1])) != null;
            if ("_encode_ntlv".equals(a)) ((Object[]) c[2])[0] = encodeNTLV((Map) c[1]);
            else if ("_nonce".equals(a)) ((Object[]) c[2])[0] = respNonce(((Integer) c[1]).intValue());
            else if ("_random".equals(a)) { byte[] b = new byte[((Integer) c[1]).intValue()]; rng.nextBytes(b); ((Object[]) c[2])[0] = b; }
            else if ("_epoch".equals(a)) ((Object[]) c[1])[0] = epochSalt.clone();
            else if ("_is_allowed_file".equals(a)) return isAllowed((File) c[1], c[2]);
            else return false;
            return true;
        } catch (Throwable t) {
            return false;
        }
    }

    private boolean frameCall(Object[] ctx, int base) {
        if (ctx.length < base + 2 || !(ctx[base] instanceof byte[]) || !(ctx[base + 1] instanceof byte[][])) return false;
        byte[] w = (byte[]) ctx[base];
        byte[][] holder = (byte[][]) ctx[base + 1];
        int now = ctx.length >= base + 3 && ctx[base + 2] instanceof Integer ? ((Integer) ctx[base + 2]).intValue() : 0;
        try {
            if (w.length >= 24 && w[0] == magic[0] && w[1] == magic[1] && (w[2] & 255) == 0x3F && (w[3] & 255) == 0x40) {
                Object e = muxEngine;
                boolean ok = e != null && e.equals(new Object[]{"mux_duplex_up", w, Integer.valueOf(now)});
                holder[0] = ok ? new byte[0] : null;
                return ok;
            }
            return (holder[0] = handleInboundFrame(w, now)) != null;
        } catch (Throwable t) {
            holder[0] = null;
            return false;
        }
    }

    public byte[] handleInboundFrame(byte[] wire, int nowUnixSec) {
        Object[] req = unpackFrame(wire, false, nowUnixSec, true);
        if (req == null) return null;
        int m = ((Integer) req[0]).intValue();
        return (m == 0 || m == 1 || m == 7) ? handleStream0(m, (byte[]) req[2], (byte[]) req[3], nowUnixSec) : null;
    }

    private byte[] handleStream0(int mode, byte[] raw, byte[] traceId, int now) {
        Map plain = mode == 7 ? new LinkedHashMap() : decodeMap(raw);
        if (plain == null) return null;
        Map resp = null;
        int flags = FLAG_RESPONSE;
        try { resp = mode == 1 ? handshake(plain) : (mode == 0 ? dispatch(plain) : null); }
        catch (Throwable t) { resp = err("exec_failed", t.toString()); }
        if (resp != null && "error".equals(str(resp.get("status")))) flags |= FLAG_ERROR;
        byte[] payload = mode == 7 ? new byte[0] : encodeNTLV(resp);
        if (payload.length > 1048576) { flags = FLAG_RESPONSE | FLAG_ERROR; payload = encodeNTLV(err("payload_too_large", null)); }
        return packFrame(mode, flags, traceId, respNonce(now), payload);
    }

    private byte[] respNonce(int now) {
        byte[] n = new byte[12];
        rng.nextBytes(n);
        writeBE32(n, 0, now != 0 ? now : (int) (System.currentTimeMillis() / 1000L));
        return n;
    }

    private Object[] unpackFrame(byte[] wire, boolean expectResp, int now, boolean recReplay) {
        if (wire == null || wire.length < 64 || wire[0] != magic[0] || wire[1] != magic[1] || ((wire[2] >>> 4) & 15) != 4) return null;
        int mode = wire[2] & 15, flags = wire[3] & 255;
        int plen = ((wire[5] & 255) << 16) | ((wire[6] & 255) << 8) | (wire[7] & 255);
        if (mode > 8 || (((flags & 1) != 0) != expectResp) || (wire[4] & 255) != 1 || plen > 1048576 || plen != wire.length - 64
                || ((mode == 5 || mode == 7) && plen != 0)) return null;
        for (int i = 0; i < 12; i++) if (wire[8 + i] != siteBaseId[i]) return null;
        long cur = now != 0 ? now & 0xffffffffL : System.currentTimeMillis() / 1000L;
        if (Math.abs(cur - (readBE32(wire, 24) & 0xffffffffL)) > 120L) return null;
        byte[] nonce = Arrays.copyOfRange(wire, 24, 36);
        ByteBuffer work = null;
        if (plen + 16 <= POOL_CAP) synchronized (POOL) { work = (ByteBuffer) POOL.pollFirst(); }
        if (work == null) work = ByteBuffer.allocate(Math.max(POOL_CAP, plen + 16));
        byte[] plain;
        try {
            byte[] arr = work.array();
            System.arraycopy(wire, 48, arr, 0, plen + 16);
            Cipher c = (Cipher) GCM_TL.get();
            if (c == null) GCM_TL.set(c = Cipher.getInstance("AES/GCM/NoPadding"));
            c.init(Cipher.DECRYPT_MODE, expectResp ? e2cEncSpec : c2eEncSpec, new GCMParameterSpec(128, nonce));
            c.updateAAD(wire, 0, 48);
            if (c.doFinal(ByteBuffer.wrap(arr, 0, plen + 16), ByteBuffer.wrap(arr, 0, plen)) != plen) return null;
            plain = Arrays.copyOf(arr, plen);
        } catch (Throwable t) {
            return null;
        } finally {
            if (work.capacity() == POOL_CAP) { work.clear(); synchronized (POOL) { if (POOL.size() < 32) POOL.addFirst(work); } }
        }
        if (recReplay) {
            String key = hex(nonce);
            synchronized (replayCache) {
                if (replayCache.containsKey(key)) return null;
                if (replayCache.size() >= 256) { Iterator it = replayCache.keySet().iterator(); it.next(); it.remove(); }
                replayCache.put(key, Boolean.TRUE);
            }
        }
        if ((flags & 8) != 0 && plain.length > 0 && (plain = gunzip(plain)) == null) return null;
        return new Object[]{Integer.valueOf(mode), Integer.valueOf(flags), plain, Arrays.copyOfRange(wire, 36, 48), Long.valueOf(0L), nonce, Integer.valueOf(1)};
    }

    private static byte[] gunzip(byte[] d) {
        try {
            GZIPInputStream g = new GZIPInputStream(new ByteArrayInputStream(d));
            ByteArrayOutputStream o = new ByteArrayOutputStream();
            byte[] b = new byte[4096];
            for (int n, t = 0; (n = g.read(b)) >= 0; o.write(b, 0, n)) if ((t += n) > 1048576) { g.close(); return null; }
            g.close();
            return o.toByteArray();
        } catch (Throwable x) {
            return null;
        }
    }

    private byte[] packFrame(int mode, int flags, byte[] traceId, byte[] nonce, byte[] plain) {
        if (plain == null) plain = new byte[0];
        int plen = plain.length;
        if (plen > 1048576 || ((mode == 5 || mode == 7) && plen != 0)) throw new IllegalArgumentException();
        int total = 64 + plen;
        ByteBuffer work = null;
        if (total <= POOL_CAP) synchronized (POOL) { work = (ByteBuffer) POOL.pollFirst(); }
        if (work == null) work = ByteBuffer.allocate(Math.max(POOL_CAP, total));
        try {
            byte[] arr = work.array();
            arr[0] = magic[0]; arr[1] = magic[1]; arr[2] = (byte) (64 | (mode & 15)); arr[3] = (byte) flags; arr[4] = 1;
            arr[5] = (byte) (plen >>> 16); arr[6] = (byte) (plen >>> 8); arr[7] = (byte) plen;
            System.arraycopy(endpointId, 0, arr, 8, 16);
            System.arraycopy(nonce, 0, arr, 24, 12);
            Arrays.fill(arr, 36, 48, (byte) 0);
            if (traceId != null) System.arraycopy(traceId, 0, arr, 36, Math.min(12, traceId.length));
            if (plen > 0) System.arraycopy(plain, 0, arr, 48, plen);
            Cipher c = (Cipher) GCM_TL.get();
            if (c == null) GCM_TL.set(c = Cipher.getInstance("AES/GCM/NoPadding"));
            c.init(Cipher.ENCRYPT_MODE, (flags & 1) != 0 ? e2cEncSpec : c2eEncSpec, new GCMParameterSpec(128, nonce));
            c.updateAAD(arr, 0, 48);
            c.doFinal(ByteBuffer.wrap(arr, 48, plen), ByteBuffer.wrap(arr, 48, plen + 16));
            return Arrays.copyOf(arr, total);
        } catch (Exception e) {
            throw new IllegalStateException(e);
        } finally {
            if (work.capacity() == POOL_CAP) { work.clear(); synchronized (POOL) { if (POOL.size() < 32) POOL.addFirst(work); } }
        }
    }

    private String hostTrack() {
        if ((runtimeFlags & 16) != 0) return "java_netty";
        if ((runtimeFlags & 8) != 0) return "java_webflux";
        String t = (runtimeFlags & 132) != 0 ? "jakarta_" : "";
        if ((runtimeFlags & 6) != 0) return "java_" + t + "servlet";
        if ((runtimeFlags & 192) != 0) return "java_" + t + "jsp";
        return (runtimeFlags & 32) != 0 ? "java_raw_ws" : "";
    }

    private Map buildCaps() {
        Map c = new LinkedHashMap();
        c.put("memory_resident", Boolean.TRUE);
        c.put("local_cache_store", "collectible_loader");
        boolean h2 = (runtimeFlags & 156) != 0;
        if (!h2 && (runtimeFlags & 66) != 0) {
            try { Class.forName("javax.servlet.http.HttpServletResponse").getMethod("getTrailerFields"); h2 = true; } catch (Throwable ignored) {}
        }
        boolean ws = (runtimeFlags & 56) != 0;
        if (!ws && (runtimeFlags & 198) != 0) {
            String p = (runtimeFlags & 132) != 0 ? "jakarta." : "javax.";
            try { Class.forName(p + "websocket.server.ServerContainer"); ws = true; } catch (Throwable ignored) {}
            if (!ws) try { Class.forName(p + "servlet.http.HttpUpgradeHandler"); ws = true; } catch (Throwable ignored) {}
        }
        c.put("websocket_upgrade", Boolean.valueOf(ws));
        c.put("http2_trailers", Boolean.valueOf(h2));
        c.put("chunked_streaming", Boolean.valueOf(hostTrack().length() > 0 && (runtimeFlags & 32) == 0));
        c.put("reverse_outbound", Boolean.FALSE);
        c.put("stream_staged", Boolean.valueOf(muxEngine != null));
        c.put("host_track", hostTrack());
        c.put("runtime_tier", (runtimeFlags & 0x0200) != 0 ? "java11+" : "java8");
        c.put("gzip_supported", Boolean.TRUE);
        c.put("cipher_suites", Arrays.asList(Integer.valueOf(1)));
        return c;
    }

    private Map handshake(Map req) {
        if (req != null && lng(req.get("ver"), 0L) != 4) return err("version_mismatch", null);
        Map r = okResp(), rt = runtimeInfo(), lim = new LinkedHashMap();
        rt.put("worker_model", "resident");
        r.put("runtime", rt);
        r.put("capabilities", buildCaps());
        lim.put("max_payload_bytes", Integer.valueOf(262144));
        lim.put("max_cache_bytes", Integer.valueOf(2097152));
        lim.put("max_cached_plugins", Integer.valueOf(16));
        r.put("limits", lim);
        List list = new ArrayList();
        synchronized (pluginCache) {
            for (Iterator it = pluginCache.values().iterator(); it.hasNext();) { Object[] e = (Object[]) it.next(); list.add(e[0] + "@" + e[1]); }
        }
        r.put("cached_plugins", list);
        r.put("builtin_apis", Arrays.asList("sys.env_probe"));
        return r;
    }

    private Map dispatch(Map req) {
        String op = str(req.get("op"));
        if ("handshake".equals(op)) return handshake(req);
        if ("ping".equals(op)) { Map o = okResp(); o.put("pong", "1"); return o; }
        if ("echo".equals(op)) {
            Map o = okResp();
            String[] ks = {"text", "data", "meta"};
            for (int i = 0; i < 3; i++) if (req.containsKey(ks[i])) o.put(ks[i], req.get(ks[i]));
            return o;
        }
        if ("api.call".equals(op)) return callAPI(str(req.get("method")));
        if ("transport_stage".equals(op) || "transport_unstage".equals(op)) return handleTransport(op, req);
        if (op.startsWith("plugin_")) return "plugin_exec".equals(op) ? handlePluginExec(req) : handlePluginCache(op, req);
        return err("unknown_op", null);
    }

    private void unstageLocked() {
        Object prev = muxEngine;
        muxEngine = null; stagedMuxSha = null; stagedBridgeSha = null;
        if (prev != null) try { prev.equals(new Object[]{"mux_shutdown"}); } catch (Throwable ignored) {}
        if (hostHook != null) try { hostHook.equals(new Object[]{"uninstall_bridge"}); } catch (Throwable ignored) {}
    }

    private Map handleTransport(String op, Map req) {
        if ("transport_unstage".equals(op)) {
            synchronized (transportLock) { unstageLocked(); }
        } else {
            byte[] mux = req.get("mux_payload") instanceof byte[] ? (byte[]) req.get("mux_payload") : null;
            byte[] br = req.get("bridge_payload") instanceof byte[] ? (byte[]) req.get("bridge_payload") : null;
            if (mux == null || mux.length == 0) return err("stage_failed", "mux_payload");
            if (mux.length > 262144 || (br != null && br.length > 262144)) return err("payload_too_large", null);
            byte[] md = sha256(mux), bd = (br != null && br.length > 0) ? sha256(br) : null;
            Object ms = req.get("mux_sha256"), bs = req.get("bridge_sha256");
            if (!(ms instanceof byte[]) || !MessageDigest.isEqual((byte[]) ms, md)
                    || (bd != null && (!(bs instanceof byte[]) || !MessageDigest.isEqual((byte[]) bs, bd)))) return err("digest_mismatch", null);
            synchronized (transportLock) {
                if (muxEngine == null || !MessageDigest.isEqual(stagedMuxSha, md)
                        || !((stagedBridgeSha == null && bd == null) || (stagedBridgeSha != null && bd != null && MessageDigest.isEqual(stagedBridgeSha, bd)))) {
                    unstageLocked();
                    Object eng = null;
                    boolean brOk = false;
                    try {
                        eng = new NoOneConnector_j8(NoOneConnector_j8.class.getClassLoader()).defineClass(null, mux, 0, mux.length).getDeclaredConstructor().newInstance();
                        if (!eng.equals(new Object[]{"mux_init", this, epochSalt, rng})) throw new IllegalStateException("mux_init");
                        if (bd != null && (hostHook == null || !(brOk = hostHook.equals(new Object[]{"install_bridge", str(req.get("bridge_class")), br, this})))) {
                            throw new IllegalStateException("bridge");
                        }
                        muxEngine = eng; stagedMuxSha = md; stagedBridgeSha = bd;
                    } catch (Throwable t) {
                        if (brOk) try { hostHook.equals(new Object[]{"uninstall_bridge"}); } catch (Throwable ignored) {}
                        if (eng != null) try { eng.equals(new Object[]{"mux_shutdown"}); } catch (Throwable ignored) {}
                        return err("stage_failed", t.toString());
                    }
                }
            }
        }
        Map r = okResp(), c = buildCaps(); r.put("capabilities", c); r.put("stream_staged", c.get("stream_staged")); return r;
    }

    private Map callAPI(String method) {
        if (!"sys.env_probe".equals(method)) return err("unknown_api", method);
        Map d = runtimeInfo(), env = new LinkedHashMap();
        d.put("runtime", new LinkedHashMap(d));
        String[] ns = {"PATH", "HOME", "USER", "LANG", "JAVA_HOME"};
        for (int i = 0; i < 5; i++) { try { String v = System.getenv(ns[i]); if (v != null) env.put(ns[i], v); } catch (Throwable ignored) {} }
        d.put("environment", env); d.put("env", env);
        Long tot = Long.valueOf(Runtime.getRuntime().totalMemory());
        d.put("memory_bytes", tot); d.put("total_memory", tot);
        d.put("free_memory", Long.valueOf(Runtime.getRuntime().freeMemory()));
        d.put("temp_dir", System.getProperty("java.io.tmpdir", ""));
        List ms = new ArrayList();
        File[] roots = File.listRoots();
        for (int i = 0; roots != null && i < roots.length; i++) { Map m = new LinkedHashMap(); m.put("path", roots[i].getAbsolutePath()); ms.add(m); }
        d.put("mounts", ms);
        Map r = okResp(); r.put("data", d); return r;
    }

    private Map runtimeInfo() {
        Map d = new LinkedHashMap();
        d.put("language", "java");
        d.put("version", System.getProperty("java.version", "1.8"));
        String ct = "JVM";
        if (System.getProperty("catalina.base", "").length() > 0) ct = "Apache Tomcat";
        else {
            String[] ns = {"org.springframework.web.server.WebFilter", "org.springframework.web.servlet.DispatcherServlet", "javax.servlet.Servlet", "jakarta.servlet.Servlet"};
            String[] ls = {"Spring WebFlux", "Spring MVC", "Servlet", "Servlet"};
            for (int i = 0; i < 4; i++) { try { Class.forName(ns[i]); ct = ls[i]; break; } catch (Throwable ignored) {} }
        }
        d.put("container", ct); d.put("os", System.getProperty("os.name", "unknown")); d.put("arch", System.getProperty("os.arch", "unknown"));
        d.put("work_dir", System.getProperty("user.dir", "")); d.put("path_sep", File.separator); d.put("reactive", Boolean.valueOf((runtimeFlags & 1) != 0));
        return d;
    }

    private Map handlePluginCache(String op, Map req) {
        if ("plugin_list".equals(op)) {
            List ids = new ArrayList(), details = new ArrayList();
            int totalBytes;
            synchronized (pluginCache) {
                totalBytes = cacheBytes;
                for (Iterator it = pluginCache.values().iterator(); it.hasNext();) {
                    Object[] e = (Object[]) it.next();
                    ids.add(e[0] + "@" + e[1]);
                    Map m = new LinkedHashMap();
                    m.put("plugin_id", e[0]); m.put("plugin_ver", e[1]); m.put("size", e[5]);
                    m.put("hits", Long.valueOf(((long[]) e[6])[0])); m.put("sha256", hex((byte[]) e[2]));
                    details.add(m);
                }
            }
            Map r = okResp();
            r.put("cache_mode", "collectible_loader"); r.put("cache_count", Integer.valueOf(details.size()));
            r.put("cache_cap", Integer.valueOf(16)); r.put("cache_bytes", Integer.valueOf(totalBytes));
            r.put("cache_max_bytes", Integer.valueOf(2097152)); r.put("max_payload_bytes", Integer.valueOf(262144));
            r.put("plugins", ids); r.put("plugin_details", details);
            return r;
        }
        if ("plugin_unload".equals(op)) {
            String id = req == null ? "*" : str(req.get("plugin_id"));
            if (!"*".equals(id) && !validName(id, 64, false)) return err("invalid_plugin_id", null);
            int n = 0;
            synchronized (pluginCache) {
                if ("*".equals(id)) {
                    n = pluginCache.size();
                    for (Iterator it = pluginCache.values().iterator(); it.hasNext();) try { ((Object[]) it.next())[3].equals(new Object[]{"close"}); } catch (Throwable ignored) {}
                    pluginCache.clear(); cacheBytes = 0;
                } else {
                    Object[] e = (Object[]) pluginCache.remove(id);
                    if (e != null) { n = 1; cacheBytes -= ((Integer) e[5]).intValue(); try { e[3].equals(new Object[]{"close"}); } catch (Throwable ignored) {} }
                }
            }
            Map r = okResp(); r.put("unloaded", Integer.valueOf(n)); return r;
        }
        if (!"plugin_load".equals(op)) return err("unknown_op", null);
        String id = str(req.get("plugin_id")), ver = str(req.get("plugin_ver"));
        byte[] payload = req.get("payload") instanceof byte[] ? (byte[]) req.get("payload") : null;
        Map inv = validatePlugin(id, ver, payload, req);
        if (inv != null) return inv;
        byte[] digest = sha256(payload);
        synchronized (pluginCache) {
            Object[] ex = (Object[]) pluginCache.get(id);
            if (ex != null && ver.equals(ex[1]) && MessageDigest.isEqual((byte[]) ex[2], digest)) {
                pluginCache.remove(id); pluginCache.put(id, ex);
                Map r = okResp(); r.put("plugin_id", id); r.put("plugin_ver", ver); r.put("already_loaded", "1"); return r;
            }
        }
        Object[] loaded;
        try { loaded = loadPlugin(id, ver, payload); } catch (Throwable t) { return err("load_failed", t.toString()); }
        synchronized (pluginCache) { putCache(id, loaded); }
        Map r = okResp(); r.put("plugin_id", id); r.put("plugin_ver", ver); r.put("already_loaded", "0"); return r;
    }

    private Map handlePluginExec(Map req) {
        String id = str(req.get("plugin_id")), ver = str(req.get("plugin_ver"));
        byte[] payload = req.get("payload") instanceof byte[] ? (byte[]) req.get("payload") : null;
        byte[] expSha = req.get("sha256") instanceof byte[] ? (byte[]) req.get("sha256") : null;
        Object cv = req.get("cache");
        boolean cache = !req.containsKey("cache") || (cv instanceof Boolean ? ((Boolean) cv).booleanValue() : ("1".equals(str(cv)) || "true".equalsIgnoreCase(str(cv))));
        boolean hasP = payload != null && payload.length > 0, eph = hasP && !cache;
        Object[] entry = null;
        if (!eph) synchronized (pluginCache) { entry = (Object[]) pluginCache.remove(id); if (entry != null) pluginCache.put(id, entry); }
        if (entry != null) {
            byte[] want = hasP ? sha256(payload) : (expSha != null && expSha.length == 32 ? expSha : null);
            if ((want != null && !MessageDigest.isEqual((byte[]) entry[2], want)) || (hasP && ver.length() > 0 && !ver.equals(entry[1]))) {
                if (hasP) entry = null; else return err("plugin_version_mismatch", null);
            }
        }
        if (entry == null && hasP) {
            Map inv = validatePlugin(id, ver, payload, req);
            if (inv != null) return inv;
            try { entry = loadPlugin(id, ver, payload); } catch (Throwable t) { return err("load_failed", t.toString()); }
            if (cache) synchronized (pluginCache) { putCache(id, entry); }
        }
        if (entry == null) return err("plugin_not_staged", id);
        if (ver.length() > 0 && !ver.equals(entry[1])) {
            if (eph) try { entry[3].equals(new Object[]{"close"}); } catch (Throwable ignored) {}
            return err("plugin_version_mismatch", null);
        }
        Map out = new LinkedHashMap();
        long t0 = System.currentTimeMillis();
        boolean ok;
        try {
            Map args = req.get("args") instanceof Map ? (Map) req.get("args") : new LinkedHashMap();
            try { ok = entry[3].equals(new Object[]{"exec", args, out}); } catch (ClassCastException e) { ok = false; }
            if (!ok) {
                Hashtable li = new Hashtable(), lo = new Hashtable();
                for (Iterator it = args.entrySet().iterator(); it.hasNext();) {
                    Map.Entry a = (Map.Entry) it.next();
                    Object v = a.getValue();
                    byte[] enc;
                    if (v instanceof Map) enc = encodeNTLV((Map) v);
                    else if (v instanceof List) enc = rootsStr(v).getBytes(StandardCharsets.UTF_8);
                    else if (v instanceof Boolean) enc = (((Boolean) v).booleanValue() ? "1" : "0").getBytes(StandardCharsets.UTF_8);
                    else if (v == null) enc = new byte[0];
                    else if (v instanceof byte[]) enc = (byte[]) v;
                    else enc = String.valueOf(v).getBytes(StandardCharsets.UTF_8);
                    li.put(a.getKey(), enc);
                }
                ok = entry[3].equals(new Object[]{"exec", li, lo});
                for (Iterator it = lo.entrySet().iterator(); it.hasNext();) { Map.Entry x = (Map.Entry) it.next(); out.put(String.valueOf(x.getKey()), x.getValue()); }
            }
        } catch (Throwable t) {
            return err("exec_failed", t.toString());
        } finally {
            if (eph) try { entry[3].equals(new Object[]{"close"}); } catch (Throwable ignored) {}
        }
        if (!ok) return err("abi_mismatch", null);
        if (!eph) synchronized (pluginCache) { ((long[]) entry[6])[0]++; }
        Map r = okResp();
        r.put("data", out); r.put("plugin_id", id); r.put("plugin_ver", entry[1]);
        r.put("duration_ms", Long.valueOf(System.currentTimeMillis() - t0)); r.put("cache_hit", Boolean.valueOf(!eph));
        return r;
    }

    private Map validatePlugin(String id, String ver, byte[] payload, Map req) {
        if (!validName(id, 64, false)) return err("invalid_plugin_id", null);
        if (!validName(ver, 32, true)) return err("invalid_plugin_ver", null);
        if (payload == null || payload.length == 0) return err("invalid_payload", null);
        if (payload.length > 262144) return err("payload_too_large", null);
        Object exp = req.get("sha256");
        return (exp instanceof byte[] && !MessageDigest.isEqual((byte[]) exp, sha256(payload))) ? err("digest_mismatch", null) : null;
    }

    private Object[] loadPlugin(String id, String ver, byte[] payload) throws Exception {
        if (installedCollector != null && "diag.sys_info".equals(id)) {
            return new Object[]{id, ver, sha256(payload), installedCollector, null, Integer.valueOf(payload.length), new long[1]};
        }
        ClassLoader p = getClass().getClassLoader();
        if (p == null) p = Thread.currentThread().getContextClassLoader();
        NoOneConnector_j8 ldr = new NoOneConnector_j8(p);
        return new Object[]{id, ver, sha256(payload), ldr.defineClass(null, payload, 0, payload.length).getDeclaredConstructor().newInstance(),
                ldr, Integer.valueOf(payload.length), new long[1]};
    }

    private void putCache(String id, Object[] entry) {
        Object[] old = (Object[]) pluginCache.remove(id);
        if (old != null) { cacheBytes -= ((Integer) old[5]).intValue(); try { old[3].equals(new Object[]{"close"}); } catch (Throwable ignored) {} }
        while (!pluginCache.isEmpty() && (pluginCache.size() >= 16 || cacheBytes + ((Integer) entry[5]).intValue() > 2097152)) {
            Iterator it = pluginCache.entrySet().iterator();
            Object[] ev = (Object[]) ((Map.Entry) it.next()).getValue();
            it.remove();
            cacheBytes -= ((Integer) ev[5]).intValue();
            try { ev[3].equals(new Object[]{"close"}); } catch (Throwable ignored) {}
        }
        pluginCache.put(id, entry);
        cacheBytes += ((Integer) entry[5]).intValue();
    }

    private Map okResp() {
        Map o = new LinkedHashMap();
        o.put("status", "ok");
        o.put("runtime", "java " + System.getProperty("java.version", "1.8"));
        o.put("boot_instance_id", new String(bootInstanceId, StandardCharsets.UTF_8));
        return o;
    }

    private static Map err(String code, String detail) {
        Map o = new LinkedHashMap();
        o.put("status", "error"); o.put("error_code", code); o.put("error", code);
        if (detail != null && detail.length() > 0) o.put("error_detail", detail.length() > 512 ? detail.substring(0, 512) : detail);
        return o;
    }

    private static boolean validName(String v, int max, boolean ver) {
        if (v.length() < 1 || v.length() > max) return false;
        for (int i = 0; i < v.length(); i++) {
            char c = v.charAt(i);
            if (!(c >= 'A' && c <= 'Z') && !(c >= 'a' && c <= 'z') && !(c >= '0' && c <= '9') && c != '.' && c != '_' && c != '-' && !(ver && c == '+')) return false;
        }
        return true;
    }

    public static byte[] encodeNTLV(Map map) {
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        if (!writeVal(out, map, 0, new int[]{0})) throw new IllegalArgumentException();
        return out.toByteArray();
    }

    public static Map decodeMap(byte[] data) {
        if (data == null || data.length == 0 || data[0] != 7) return null;
        int[] off = {0};
        Object v = readVal(data, off, 0, new int[]{0});
        return (v instanceof Map && off[0] == data.length) ? (Map) v : null;
    }

    private static boolean writeVal(ByteArrayOutputStream out, Object v, int depth, int[] el) {
        if (depth > 16 || ++el[0] > 16384) return false;
        if (v == null) { out.write(0); return true; }
        if (v instanceof Boolean) { out.write(1); out.write(((Boolean) v).booleanValue() ? 1 : 0); return true; }
        if (v instanceof Byte || v instanceof Short || v instanceof Integer) { out.write(2); writeBE32(out, ((Number) v).intValue()); return true; }
        if (v instanceof Long || v instanceof java.math.BigInteger) {
            out.write(3); long n = ((Number) v).longValue(); writeBE32(out, (int) (n >>> 32)); writeBE32(out, (int) n); return true;
        }
        if (v instanceof String || v instanceof byte[]) {
            byte[] bs = v instanceof String ? ((String) v).getBytes(StandardCharsets.UTF_8) : (byte[]) v;
            out.write(v instanceof String ? 4 : 5); writeBE32(out, bs.length); out.write(bs, 0, bs.length); return true;
        }
        if (v instanceof List || v instanceof Object[]) {
            List list = v instanceof List ? (List) v : Arrays.asList((Object[]) v);
            out.write(6); writeBE32(out, list.size());
            for (int i = 0; i < list.size(); i++) if (!writeVal(out, list.get(i), depth + 1, el)) return false;
            return true;
        }
        if (v instanceof Map) {
            Map map = (Map) v;
            List ks = new ArrayList(map.keySet());
            for (int i = 0; i < ks.size(); i++) if (!(ks.get(i) instanceof String)) return false;
            for (int i = 1; i < ks.size(); i++) {
                String k = (String) ks.get(i); byte[] ek = k.getBytes(StandardCharsets.UTF_8); int j = i - 1;
                while (j >= 0) {
                    byte[] pk = ((String) ks.get(j)).getBytes(StandardCharsets.UTF_8); int n = Math.min(pk.length, ek.length), d = 0;
                    for (int m = 0; m < n && (d = (pk[m] & 255) - (ek[m] & 255)) == 0; m++) {}
                    if ((d != 0 ? d : pk.length - ek.length) <= 0) break;
                    ks.set(j + 1, ks.get(j)); j--;
                }
                ks.set(j + 1, k);
            }
            out.write(7); writeBE32(out, ks.size());
            for (int i = 0; i < ks.size(); i++) {
                byte[] kb = ((String) ks.get(i)).getBytes(StandardCharsets.UTF_8);
                if (kb.length > 65535) return false;
                out.write((kb.length >>> 8) & 255); out.write(kb.length & 255); out.write(kb, 0, kb.length);
                if (!writeVal(out, map.get(ks.get(i)), depth + 1, el)) return false;
            }
            return true;
        }
        return false;
    }

    private static Object readVal(byte[] d, int[] o, int depth, int[] el) {
        if (depth > 16 || ++el[0] > 16384 || o[0] >= d.length) return BAD_NTLV;
        int tag = d[o[0]++] & 255;
        if (tag == 0) return null;
        if (tag == 1) { if (o[0] >= d.length) return BAD_NTLV; int b = d[o[0]++] & 255; return b <= 1 ? (Object) Boolean.valueOf(b == 1) : BAD_NTLV; }
        if (tag == 2) { if (d.length - o[0] < 4) return BAD_NTLV; int v = readBE32(d, o[0]); o[0] += 4; return Integer.valueOf(v); }
        if (tag == 3) { if (d.length - o[0] < 8) return BAD_NTLV; long v = ((readBE32(d, o[0]) & 0xffffffffL) << 32) | (readBE32(d, o[0] + 4) & 0xffffffffL); o[0] += 8; return Long.valueOf(v); }
        if (tag == 4 || tag == 5) {
            if (d.length - o[0] < 4) return BAD_NTLV;
            int len = readBE32(d, o[0]); o[0] += 4;
            if (len < 0 || len > d.length - o[0]) return BAD_NTLV;
            byte[] bs = Arrays.copyOfRange(d, o[0], o[0] + len); o[0] += len;
            return tag == 4 ? (Object) new String(bs, StandardCharsets.UTF_8) : (Object) bs;
        }
        if (tag == 6 || tag == 7) {
            if (d.length - o[0] < 4) return BAD_NTLV;
            int cnt = readBE32(d, o[0]); o[0] += 4;
            if (cnt < 0 || cnt > d.length - o[0] || (tag == 7 && cnt * 3 > d.length - o[0])) return BAD_NTLV;
            List list = tag == 6 ? new ArrayList(cnt) : null;
            Map map = tag == 7 ? new LinkedHashMap() : null;
            for (int i = 0; i < cnt; i++) {
                String k = null;
                if (tag == 7) {
                    if (d.length - o[0] < 2) return BAD_NTLV;
                    int len = ((d[o[0]] & 255) << 8) | (d[o[0] + 1] & 255); o[0] += 2;
                    if (len > d.length - o[0]) return BAD_NTLV;
                    k = new String(d, o[0], len, StandardCharsets.UTF_8); o[0] += len;
                }
                int b = o[0]; Object v = readVal(d, o, depth + 1, el);
                if (b == o[0] || v == BAD_NTLV) return BAD_NTLV;
                if (tag == 6) list.add(v); else map.put(k, v);
            }
            return tag == 6 ? (Object) list : (Object) map;
        }
        return BAD_NTLV;
    }

    private static String str(Object v) { return v == null ? "" : (v instanceof byte[] ? new String((byte[]) v, StandardCharsets.UTF_8) : String.valueOf(v)); }
    private static long lng(Object v, long fb) { if (v instanceof Number) return ((Number) v).longValue(); try { return Long.parseLong(str(v)); } catch (Throwable t) { return fb; } }

    private static boolean isAllowed(File f, Object ar) {
        if (ar == null) return true;
        String roots = rootsStr(ar);
        if (roots.trim().length() == 0) return true;
        try {
            String path = f.getCanonicalPath();
            String[] items = roots.split("[,;\\n]");
            for (int i = 0; i < items.length; i++) {
                if (items[i].trim().length() == 0) continue;
                String r = new File(items[i].trim()).getCanonicalPath();
                if (path.equals(r) || path.startsWith(r.endsWith(File.separator) ? r : r + File.separator)) return true;
            }
        } catch (Throwable ignored) {}
        return false;
    }

    private static String rootsStr(Object v) {
        if (!(v instanceof List)) return str(v);
        List list = (List) v; StringBuilder o = new StringBuilder();
        for (int i = 0; i < list.size(); i++) { if (i > 0) o.append('\n'); o.append(str(list.get(i))); }
        return o.toString();
    }

    public static byte[] sha256(byte[] data) {
        try { return MessageDigest.getInstance("SHA-256").digest(data); } catch (Exception e) { throw new IllegalStateException(e); }
    }

    public static byte[] hmacSha256(byte[] key, byte[] data) {
        try {
            Mac m = (Mac) MAC_TL.get();
            if (m == null) MAC_TL.set(m = Mac.getInstance("HmacSHA256"));
            m.init(new SecretKeySpec(key, "HmacSHA256"));
            return m.doFinal(data);
        } catch (Exception e) { throw new IllegalStateException(e); }
    }

    private static int readBE32(byte[] b, int o) { return ((b[o] & 255) << 24) | ((b[o + 1] & 255) << 16) | ((b[o + 2] & 255) << 8) | (b[o + 3] & 255); }
    private static void writeBE32(byte[] b, int o, int v) { b[o] = (byte) (v >>> 24); b[o + 1] = (byte) (v >>> 16); b[o + 2] = (byte) (v >>> 8); b[o + 3] = (byte) v; }
    private static void writeBE32(ByteArrayOutputStream o, int v) { o.write((v >>> 24) & 255); o.write((v >>> 16) & 255); o.write((v >>> 8) & 255); o.write(v & 255); }

    private static String hex(byte[] d) {
        char[] c = "0123456789abcdef".toCharArray(), o = new char[d.length * 2];
        for (int i = 0; i < d.length; i++) { o[i * 2] = c[(d[i] >>> 4) & 15]; o[i * 2 + 1] = c[d[i] & 15]; }
        return new String(o);
    }
}
