import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.security.SecureRandom;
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

/** NNEP/5.0 JDK 8+ microkernel HTTP core connector (suite 0x01 AES-128-GCM in-place). */
@SuppressWarnings({"unchecked", "rawtypes"})
public final class NoOneConnector_j8 extends ClassLoader {
    public static final int FLAG_RESPONSE = 0x01;
    public static final int FLAG_ERROR = 0x10;
    public static final int MODE_UNARY = 0;
    public static final int MODE_HANDSHAKE = 1;
    public static final int MODE_KEEPALIVE = 7;

    private static final Object BAD = new Object();
    private static final ThreadLocal GTL = new ThreadLocal(), MTL = new ThreadLocal();

    private byte[] si, endpointId, prk, magic, bi, es, sm, sb;
    private SecretKeySpec c2eEncSpec, e2cEncSpec;
    private int runtimeFlags, cb;
    private SecureRandom rng;
    private LinkedHashMap pc, rc;
    private Object tl, ic;
    private volatile Object mx;
    private final Object hostHook;

    public NoOneConnector_j8(byte[] psk, Object collector) {
        this(psk);
        if (collector == null) throw new IllegalArgumentException();
        ic = collector;
    }

    public NoOneConnector_j8(byte[] psk) { this(psk, null, 0, null); }
    public NoOneConnector_j8(byte[] psk, byte[] sid, int flags) { this(psk, sid, flags, null); }

    public NoOneConnector_j8(byte[] psk, byte[] sid, int flags, Object hook) {
        super();
        if (psk == null || psk.length != 32) throw new IllegalArgumentException();
        if (sid == null || sid.length == 0) sid = Arrays.copyOf(sha256(cat(utf8("NNEP2-EP"), psk)), 12);
        if (sid.length != 12) throw new IllegalArgumentException();
        si = sid.clone();
        prk = hmacSha256(si, psk);
        magic = Arrays.copyOf(hl("nnep5/magic\u0001", null), 2);
        c2eEncSpec = new SecretKeySpec(Arrays.copyOf(hl("nnep5/c2e/enc\u0001", null), 16), "AES");
        e2cEncSpec = new SecretKeySpec(Arrays.copyOf(hl("nnep5/e2c/enc\u0001", null), 16), "AES");
        rng = new SecureRandom();
        endpointId = new byte[16]; rng.nextBytes(endpointId); System.arraycopy(si, 0, endpointId, 0, 12);
        byte[] b = new byte[8]; rng.nextBytes(b); bi = utf8(hex(b));
        es = new byte[4]; rng.nextBytes(es);
        runtimeFlags = flags; hostHook = hook; pc = new LinkedHashMap(); rc = new LinkedHashMap(); tl = new Object();
    }

    private NoOneConnector_j8(ClassLoader p) { super(p); hostHook = null; }

    private byte[] hl(String l, byte[] s) {
        byte[] lb = utf8(l);
        return hmacSha256(prk, s == null ? lb : cat(lb, s));
    }

    private static byte[] cat(byte[] a, byte[] b) {
        byte[] r = new byte[a.length + b.length];
        System.arraycopy(a, 0, r, 0, a.length); System.arraycopy(b, 0, r, a.length, b.length);
        return r;
    }

    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] c = (Object[]) obj;
        if (c.length == 0) return false;
        if (c[0] instanceof byte[]) return fc(c, 0);
        if (!(c[0] instanceof String)) return false;
        String a = (String) c[0];
        if ("frame".equals(a)) return fc(c, 1);
        if ("shutdown".equals(a)) { synchronized (tl) { ul(); } hpc("plugin_unload", null); GTL.remove(); MTL.remove(); return true; }
        if (a.startsWith("mux_")) { Object e = mx; return e != null && e.equals(c); }
        if (!a.startsWith("_")) return false;
        try {
            if ("_magic".equals(a)) { ((Object[]) c[1])[0] = magic.clone(); return true; }
            if ("_is_duplex_up".equals(a) || "_unpack_duplex_up".equals(a)) {
                Object[] u = udu((byte[]) c[1]);
                if (u != null && c.length >= 3 && c[2] instanceof Object[]) ((Object[]) c[2])[0] = u;
                return u != null;
            }
            if ("_init_len_mask".equals(a)) {
                byte[] cs = (byte[]) c[1];
                if (cs == null || cs.length != 16) return false;
                ((Object[]) c[2])[0] = Arrays.copyOf(hl("nnep5/duplex/initlen", cs), 4);
                return true;
            }
            if ("_unpack".equals(a)) {
                return (((Object[]) c[5])[0] = uf((byte[]) c[1], ((Boolean) c[2]).booleanValue(), ((Integer) c[3]).intValue(), !"peek".equals(c[4]), 0, "duplex".equals(c[4]) ? 0x40 : 0)) != null;
            }
            if ("_pack".equals(a)) { ((Object[]) c[7])[0] = pf(((Integer) c[1]).intValue(), ((Integer) c[2]).intValue(), (byte[]) c[4], (byte[]) c[5], (byte[]) c[6]); return true; }
            if ("_derive_session".equals(a)) {
                byte[] cs = (byte[]) c[1], ss = (byte[]) c[2];
                int st = ((Number) c[3]).intValue();
                if (cs == null || cs.length != 16 || ss == null || ss.length != 16 || (st != 1 && st != 2)) return false;
                byte[] sd = cat(cs, ss);
                String[] ls = {"c2e/enc", "c2e/mac", "c2e/iv", "e2c/enc", "e2c/mac", "e2c/iv", "c2e/hdr", "c2e/hiv", "e2c/hdr", "e2c/hiv"};
                int[] ns = {16, 32, 12, 16, 32, 12, 16, 12, 16, 12};
                Object[] k = new Object[10];
                for (int i = 0; i < 10; i++) k[i] = Arrays.copyOf(hl("nnep5/sess/" + ls[i], sd), ns[i]);
                ((Object[]) c[4])[0] = k;
                return true;
            }
            if ("_handle_stream0_rpc".equals(a)) {
                Map p = decodeMap((byte[]) c[1]);
                if (p == null) return false;
                Map r; try { r = dp(p); } catch (Throwable t) { r = err("exec_failed", t.toString()); }
                boolean isErr = r != null && "error".equals(str(r.get("status")));
                byte[] pay = encodeNTLV(r);
                if (pay.length > 1048572) { isErr = true; pay = encodeNTLV(err("payload_too_large", null)); }
                Object[] o = (Object[]) c[2]; o[0] = pay; if (o.length >= 2) o[1] = Boolean.valueOf(isErr);
                return true;
            }
            if ("_handle_stream0".equals(a)) return (((Object[]) c[5])[0] = hs0(((Integer) c[1]).intValue(), (byte[]) c[2], (byte[]) c[3], ((Integer) c[4]).intValue())) != null;
            if ("_runtime_flags".equals(a)) { ((Object[]) c[1])[0] = Integer.valueOf(runtimeFlags); return true; }
            if ("_get_cached_plugin".equals(a)) {
                Object[] e; synchronized (pc) { e = (Object[]) pc.get(str(c[1])); }
                ((Object[]) c[2])[0] = e != null ? e[3] : null; return e != null;
            }
            if ("_decode_ntlv".equals(a)) return (((Object[]) c[2])[0] = decodeMap((byte[]) c[1])) != null;
            if ("_encode_ntlv".equals(a)) ((Object[]) c[2])[0] = encodeNTLV((Map) c[1]);
            else if ("_nonce".equals(a)) ((Object[]) c[2])[0] = rn(((Integer) c[1]).intValue());
            else if ("_random".equals(a)) { byte[] b = new byte[((Integer) c[1]).intValue()]; rng.nextBytes(b); ((Object[]) c[2])[0] = b; }
            else if ("_epoch".equals(a)) ((Object[]) c[1])[0] = es.clone();
            else if ("_is_allowed_file".equals(a)) return ia((File) c[1], c[2]);
            else return false;
            return true;
        } catch (Throwable t) { return false; }
    }

    private static byte[] aad(int dom, int dir, int s, int len, byte[] on) {
        byte[] a = new byte[19]; a[0] = (byte) dom; a[1] = (byte) dir; a[2] = (byte) s; w32(a, 3, len); System.arraycopy(on, 0, a, 7, 12); return a;
    }

    private static int gcm(boolean enc, SecretKeySpec k, byte[] on, byte[] a, byte[] in, int io, int il, byte[] out, int oo) throws Exception {
        Cipher c = (Cipher) GTL.get();
        if (c == null) GTL.set(c = Cipher.getInstance("AES/GCM/NoPadding"));
        c.init(enc ? Cipher.ENCRYPT_MODE : Cipher.DECRYPT_MODE, k, new GCMParameterSpec(128, on));
        c.updateAAD(a, 0, 19);
        return c.doFinal(in, io, il, out, oo);
    }

    private Object[] udu(byte[] w) {
        if (w == null || w.length < 52 || w.length > 5242880) return null;
        byte[] on = Arrays.copyOf(w, 12), p = new byte[24];
        try { if (gcm(false, c2eEncSpec, on, aad(0x51, 0, 1, w.length - 52, on), w, 12, 40, p, 0) != 24) return null; } catch (Throwable t) { return null; }
        return new Object[]{hex(Arrays.copyOf(p, 16)), Long.valueOf(((r32(p, 16) & 0xffffffffL) << 32) | (r32(p, 20) & 0xffffffffL))};
    }

    private boolean fc(Object[] ctx, int b) {
        if (ctx.length < b + 2 || !(ctx[b] instanceof byte[]) || !(ctx[b + 1] instanceof byte[][])) return false;
        byte[] w = (byte[]) ctx[b]; byte[][] h = (byte[][]) ctx[b + 1];
        int now = ctx.length >= b + 3 && ctx[b + 2] instanceof Integer ? ((Integer) ctx[b + 2]).intValue() : 0;
        try {
            Object e = mx;
            if (e != null && w.length >= 52 && e.equals(new Object[]{"mux_duplex_up", w, Integer.valueOf(now)})) { h[0] = new byte[0]; return true; }
            return (h[0] = handleInboundFrame(w, now)) != null;
        } catch (Throwable t) { h[0] = null; return false; }
    }

    public byte[] handleInboundFrame(byte[] wire, int nowUnixSec) {
        Object[] req = uf(wire, false, nowUnixSec, true, 0x60, 0);
        if (req == null) return null;
        int m = ((Integer) req[0]).intValue();
        return (m == 0 || m == 1 || m == 7) ? hs0(m, (byte[]) req[2], (byte[]) req[3], nowUnixSec) : null;
    }

    private byte[] hs0(int mode, byte[] raw, byte[] traceId, int now) {
        Map plain = mode == 7 ? new LinkedHashMap() : decodeMap(raw);
        if (plain == null) return null;
        Map resp = null; int flags = 1;
        try { resp = mode == 1 ? hs(plain) : (mode == 0 ? dp(plain) : null); } catch (Throwable t) { resp = err("exec_failed", t.toString()); }
        if (resp != null && "error".equals(str(resp.get("status")))) flags |= 16;
        byte[] payload = mode == 7 ? new byte[0] : encodeNTLV(resp);
        if (payload.length > 1048576) { flags = 17; payload = encodeNTLV(err("payload_too_large", null)); }
        return pf(mode, flags, traceId, rn(now), payload);
    }

    private byte[] rn(int now) {
        byte[] n = new byte[12]; rng.nextBytes(n); w32(n, 0, now != 0 ? now : (int) (System.currentTimeMillis() / 1000L)); return n;
    }

    private Object[] uf(byte[] w, boolean resp, int now, boolean rec, int rejF, int reqF) {
        if (w == null || w.length < 76 || w.length > 1048652) return null;
        int cl = w.length - 28; byte[] on = Arrays.copyOf(w, 12), a = new byte[cl];
        try { if (gcm(false, resp ? e2cEncSpec : c2eEncSpec, on, aad(0x50, resp ? 1 : 0, 1, cl, on), w, 12, cl + 16, a, 0) != cl) return null; } catch (Throwable t) { return null; }
        if (a[0] != magic[0] || a[1] != magic[1] || ((a[2] >>> 4) & 15) != 5) return null;
        int m = a[2] & 15, f = a[3] & 255, pl = ((a[5] & 255) << 16) | ((a[6] & 255) << 8) | (a[7] & 255);
        if (m > 8 || (((f & 1) != 0) != resp) || (f & rejF) != 0 || (f & reqF) != reqF || (a[4] & 255) != 1 || pl > 1048576 || pl != cl - 48 || ((m == 5 || m == 7) && pl != 0)) return null;
        for (int i = 0; i < 12; i++) if (a[8 + i] != si[i]) return null;
        long cur = now != 0 ? now & 0xffffffffL : System.currentTimeMillis() / 1000L;
        if (Math.abs(cur - (r32(a, 24) & 0xffffffffL)) > 120L) return null;
        byte[] nc = Arrays.copyOfRange(a, 24, 36), p = Arrays.copyOfRange(a, 48, 48 + pl);
        if (rec) {
            String k = hex(nc);
            synchronized (rc) {
                if (rc.containsKey(k)) return null;
                if (rc.size() >= 256) { Iterator it = rc.keySet().iterator(); it.next(); it.remove(); }
                rc.put(k, Boolean.TRUE);
            }
        }
        if ((f & 8) != 0 && p.length > 0 && (p = gz(p)) == null) return null;
        return new Object[]{Integer.valueOf(m), Integer.valueOf(f), p, Arrays.copyOfRange(a, 36, 48), Long.valueOf(0L), nc, Integer.valueOf(1)};
    }

    private static byte[] gz(byte[] d) {
        try {
            GZIPInputStream g = new GZIPInputStream(new ByteArrayInputStream(d));
            ByteArrayOutputStream o = new ByteArrayOutputStream(); byte[] b = new byte[4096];
            for (int n, t = 0; (n = g.read(b)) >= 0; o.write(b, 0, n)) if ((t += n) > 1048576) { g.close(); return null; }
            g.close(); return o.toByteArray();
        } catch (Throwable x) { return null; }
    }

    private byte[] pf(int mode, int flags, byte[] traceId, byte[] nonce, byte[] plain) {
        if (plain == null) plain = new byte[0];
        int pl = plain.length;
        if (pl > 1048576 || ((mode == 5 || mode == 7) && pl != 0)) throw new IllegalArgumentException();
        int cl = 48 + pl;
        byte[] a = new byte[76 + pl], pt = new byte[cl], on = new byte[12];
        rng.nextBytes(on); System.arraycopy(on, 0, a, 0, 12);
        pt[0] = magic[0]; pt[1] = magic[1]; pt[2] = (byte) (0x50 | (mode & 15)); pt[3] = (byte) flags; pt[4] = 1;
        pt[5] = (byte) (pl >>> 16); pt[6] = (byte) (pl >>> 8); pt[7] = (byte) pl;
        System.arraycopy(endpointId, 0, pt, 8, 16); System.arraycopy(nonce, 0, pt, 24, 12);
        if (traceId != null) System.arraycopy(traceId, 0, pt, 36, Math.min(12, traceId.length));
        if (pl > 0) System.arraycopy(plain, 0, pt, 48, pl);
        try { gcm(true, (flags & 1) != 0 ? e2cEncSpec : c2eEncSpec, on, aad(0x50, (flags & 1) != 0 ? 1 : 0, 1, cl, on), pt, 0, cl, a, 12); }
        catch (Exception e) { throw new IllegalStateException(e); }
        return a;
    }

    private String htk() {
        if ((runtimeFlags & 16) != 0) return "java_netty";
        if ((runtimeFlags & 8) != 0) return "java_webflux";
        String t = (runtimeFlags & 132) != 0 ? "jakarta_" : "";
        if ((runtimeFlags & 6) != 0) return "java_" + t + "servlet";
        if ((runtimeFlags & 192) != 0) return "java_" + t + "jsp";
        return (runtimeFlags & 32) != 0 ? "java_raw_ws" : "";
    }

    private Map bc() {
        Map c = new LinkedHashMap();
        c.put("memory_resident", Boolean.TRUE); c.put("local_cache_store", "collectible_loader");
        boolean h2 = (runtimeFlags & 156) != 0;
        if (!h2 && (runtimeFlags & 66) != 0) try { Class.forName("javax.servlet.http.HttpServletResponse").getMethod("getTrailerFields"); h2 = true; } catch (Throwable ignored) {}
        c.put("websocket_upgrade", Boolean.valueOf((runtimeFlags & 56) != 0));
        c.put("http2_trailers", Boolean.valueOf(h2));
        c.put("chunked_streaming", Boolean.valueOf(htk().length() > 0 && (runtimeFlags & 32) == 0));
        c.put("reverse_outbound", Boolean.FALSE); c.put("stream_staged", Boolean.valueOf(mx != null));
        c.put("host_track", htk()); c.put("runtime_tier", (runtimeFlags & 0x0200) != 0 ? "java11+" : "java8");
        c.put("gzip_supported", Boolean.TRUE); c.put("cipher_suites", Arrays.asList(Integer.valueOf(1)));
        return c;
    }

    private Map hs(Map req) {
        if (req != null && lng(req.get("ver"), 0L) != 5) return err("version_mismatch", null);
        Map r = ok(), rt = ri(), lim = new LinkedHashMap();
        rt.put("worker_model", "resident"); r.put("runtime", rt); r.put("capabilities", bc());
        lim.put("max_payload_bytes", Integer.valueOf(262144)); lim.put("max_cache_bytes", Integer.valueOf(2097152)); lim.put("max_cached_plugins", Integer.valueOf(16));
        r.put("limits", lim);
        List list = new ArrayList();
        synchronized (pc) { for (Iterator it = pc.values().iterator(); it.hasNext();) { Object[] e = (Object[]) it.next(); list.add(e[0] + "@" + e[1]); } }
        r.put("cached_plugins", list); r.put("builtin_apis", Arrays.asList("sys.env_probe"));
        return r;
    }

    private Map dp(Map req) {
        String op = str(req.get("op"));
        if ("handshake".equals(op)) return hs(req);
        if ("ping".equals(op)) { Map o = ok(); o.put("pong", "1"); return o; }
        if ("echo".equals(op)) {
            Map o = ok(); String[] ks = {"text", "data", "meta"};
            for (int i = 0; i < 3; i++) if (req.containsKey(ks[i])) o.put(ks[i], req.get(ks[i]));
            return o;
        }
        if ("api.call".equals(op)) return api(str(req.get("method")));
        if ("transport_stage".equals(op) || "transport_unstage".equals(op)) return ht(op, req);
        if (op.startsWith("plugin_")) return "plugin_exec".equals(op) ? hpe(req) : hpc(op, req);
        return err("unknown_op", null);
    }

    private static void call(Object o, String a) { if (o != null) try { o.equals(new Object[]{a}); } catch (Throwable ignored) {} }
    private static byte[] bv(Map m, String k) { Object v = m.get(k); return v instanceof byte[] ? (byte[]) v : null; }

    private void ul() { Object p = mx; mx = null; sm = null; sb = null; call(p, "mux_shutdown"); call(hostHook, "uninstall_bridge"); }

    private Map ht(String op, Map req) {
        if ("transport_unstage".equals(op)) { synchronized (tl) { ul(); } }
        else {
            byte[] m = bv(req, "mux_payload"), br = bv(req, "bridge_payload");
            if (m == null || m.length == 0) return err("stage_failed", "mux_payload");
            if (m.length > 262144 || (br != null && br.length > 262144)) return err("payload_too_large", null);
            byte[] md = sha256(m), bd = (br != null && br.length > 0) ? sha256(br) : null, ms = bv(req, "mux_sha256"), bs = bv(req, "bridge_sha256");
            if (ms == null || !MessageDigest.isEqual(ms, md) || (bd != null && (bs == null || !MessageDigest.isEqual(bs, bd)))) return err("digest_mismatch", null);
            synchronized (tl) {
                if (mx == null || !MessageDigest.isEqual(sm, md) || !((sb == null && bd == null) || (sb != null && bd != null && MessageDigest.isEqual(sb, bd)))) {
                    ul(); Object eng = null; boolean brOk = false;
                    try {
                        eng = new NoOneConnector_j8(NoOneConnector_j8.class.getClassLoader()).defineClass(null, m, 0, m.length).getDeclaredConstructor().newInstance();
                        if (!eng.equals(new Object[]{"mux_init", this, es, rng})) throw new IllegalStateException("mux_init");
                        if (bd != null && (hostHook == null || !(brOk = hostHook.equals(new Object[]{"install_bridge", str(req.get("bridge_class")), br, this})))) throw new IllegalStateException("bridge");
                        mx = eng; sm = md; sb = bd;
                    } catch (Throwable t) {
                        if (brOk) call(hostHook, "uninstall_bridge");
                        call(eng, "mux_shutdown");
                        return err("stage_failed", t.toString());
                    }
                }
            }
        }
        Map r = ok(), c = bc(); r.put("capabilities", c); r.put("stream_staged", c.get("stream_staged")); return r;
    }

    private Map api(String method) {
        if (!"sys.env_probe".equals(method)) return err("unknown_api", method);
        Map d = ri(), env = new LinkedHashMap(); d.put("runtime", new LinkedHashMap(d));
        String[] ns = {"PATH", "HOME", "USER", "LANG", "JAVA_HOME"};
        for (int i = 0; i < 5; i++) try { String v = System.getenv(ns[i]); if (v != null) env.put(ns[i], v); } catch (Throwable ignored) {}
        d.put("environment", env); d.put("env", env);
        Long tot = Long.valueOf(Runtime.getRuntime().totalMemory());
        d.put("memory_bytes", tot); d.put("total_memory", tot); d.put("free_memory", Long.valueOf(Runtime.getRuntime().freeMemory()));
        d.put("temp_dir", System.getProperty("java.io.tmpdir", ""));
        List ms = new ArrayList(); File[] rts = File.listRoots();
        for (int i = 0; rts != null && i < rts.length; i++) { Map m = new LinkedHashMap(); m.put("path", rts[i].getAbsolutePath()); ms.add(m); }
        d.put("mounts", ms);
        Map r = ok(); r.put("data", d); return r;
    }

    private Map ri() {
        Map d = new LinkedHashMap();
        d.put("language", "java"); d.put("version", System.getProperty("java.version", "1.8"));
        String ct = "JVM";
        if (System.getProperty("catalina.base", "").length() > 0) ct = "Apache Tomcat";
        else {
            String[] ns = {"org.springframework.web.server.WebFilter", "org.springframework.web.servlet.DispatcherServlet", "javax.servlet.Servlet", "jakarta.servlet.Servlet"};
            String[] ls = {"Spring WebFlux", "Spring MVC", "Servlet", "Servlet"};
            for (int i = 0; i < 4; i++) try { Class.forName(ns[i]); ct = ls[i]; break; } catch (Throwable ignored) {}
        }
        d.put("container", ct); d.put("os", System.getProperty("os.name", "unknown")); d.put("arch", System.getProperty("os.arch", "unknown"));
        d.put("work_dir", System.getProperty("user.dir", "")); d.put("path_sep", File.separator); d.put("reactive", Boolean.valueOf((runtimeFlags & 1) != 0));
        return d;
    }

    private Map hpc(String op, Map req) {
        if ("plugin_list".equals(op)) {
            List ids = new ArrayList(), det = new ArrayList(); int tb;
            synchronized (pc) {
                tb = cb;
                for (Iterator it = pc.values().iterator(); it.hasNext();) {
                    Object[] e = (Object[]) it.next(); ids.add(e[0] + "@" + e[1]);
                    Map m = new LinkedHashMap();
                    m.put("plugin_id", e[0]); m.put("plugin_ver", e[1]); m.put("size", e[5]);
                    m.put("hits", Long.valueOf(((long[]) e[6])[0])); m.put("sha256", hex((byte[]) e[2]));
                    det.add(m);
                }
            }
            Map r = ok();
            r.put("cache_mode", "collectible_loader"); r.put("cache_count", Integer.valueOf(det.size()));
            r.put("cache_cap", Integer.valueOf(16)); r.put("cache_bytes", Integer.valueOf(tb));
            r.put("cache_max_bytes", Integer.valueOf(2097152)); r.put("max_payload_bytes", Integer.valueOf(262144));
            r.put("plugins", ids); r.put("plugin_details", det);
            return r;
        }
        if ("plugin_unload".equals(op)) {
            String id = req == null ? "*" : str(req.get("plugin_id"));
            if (!"*".equals(id) && !vn(id, 64, false)) return err("invalid_plugin_id", null);
            int n = 0;
            synchronized (pc) {
                if ("*".equals(id)) {
                    n = pc.size();
                    for (Iterator it = pc.values().iterator(); it.hasNext();) call(((Object[]) it.next())[3], "close");
                    pc.clear(); cb = 0;
                } else {
                    Object[] e = (Object[]) pc.remove(id);
                    if (e != null) { n = 1; cb -= ((Integer) e[5]).intValue(); call(e[3], "close"); }
                }
            }
            Map r = ok(); r.put("unloaded", Integer.valueOf(n)); return r;
        }
        if (!"plugin_load".equals(op)) return err("unknown_op", null);
        String id = str(req.get("plugin_id")), ver = str(req.get("plugin_ver"));
        byte[] pay = bv(req, "payload");
        Map inv = vp(id, ver, pay, req);
        if (inv != null) return inv;
        byte[] dig = sha256(pay);
        synchronized (pc) {
            Object[] ex = (Object[]) pc.get(id);
            if (ex != null && ver.equals(ex[1]) && MessageDigest.isEqual((byte[]) ex[2], dig)) {
                pc.remove(id); pc.put(id, ex);
                Map r = ok(); r.put("plugin_id", id); r.put("plugin_ver", ver); r.put("already_loaded", "1"); return r;
            }
        }
        Object[] ld; try { ld = lp(id, ver, pay); } catch (Throwable t) { return err("load_failed", t.toString()); }
        synchronized (pc) { put(id, ld); }
        Map r = ok(); r.put("plugin_id", id); r.put("plugin_ver", ver); r.put("already_loaded", "0"); return r;
    }

    private Map hpe(Map req) {
        String id = str(req.get("plugin_id")), ver = str(req.get("plugin_ver"));
        byte[] pay = bv(req, "payload"), expSha = bv(req, "sha256");
        Object cv = req.get("cache");
        boolean cache = !req.containsKey("cache") || (cv instanceof Boolean ? ((Boolean) cv).booleanValue() : ("1".equals(str(cv)) || "true".equalsIgnoreCase(str(cv))));
        boolean hasP = pay != null && pay.length > 0, eph = hasP && !cache;
        Object[] e = null;
        if (!eph) synchronized (pc) { e = (Object[]) pc.remove(id); if (e != null) pc.put(id, e); }
        if (e != null) {
            byte[] want = hasP ? sha256(pay) : (expSha != null && expSha.length == 32 ? expSha : null);
            if ((want != null && !MessageDigest.isEqual((byte[]) e[2], want)) || (hasP && ver.length() > 0 && !ver.equals(e[1]))) {
                if (hasP) e = null; else return err("plugin_version_mismatch", null);
            }
        }
        if (e == null && hasP) {
            Map inv = vp(id, ver, pay, req); if (inv != null) return inv;
            try { e = lp(id, ver, pay); } catch (Throwable t) { return err("load_failed", t.toString()); }
            if (cache) synchronized (pc) { put(id, e); }
        }
        if (e == null) return err("plugin_not_staged", id);
        if (ver.length() > 0 && !ver.equals(e[1])) { if (eph) call(e[3], "close"); return err("plugin_version_mismatch", null); }
        Map out = new LinkedHashMap(); long t0 = System.currentTimeMillis(); boolean ok;
        try {
            Map args = req.get("args") instanceof Map ? (Map) req.get("args") : new LinkedHashMap();
            try { ok = e[3].equals(new Object[]{"exec", args, out}); } catch (ClassCastException ex) { ok = false; }
            if (!ok) {
                Hashtable li = new Hashtable(), lo = new Hashtable();
                for (Iterator it = args.entrySet().iterator(); it.hasNext();) {
                    Map.Entry a = (Map.Entry) it.next(); Object v = a.getValue();
                    li.put(a.getKey(), v instanceof Map ? encodeNTLV((Map) v) : v instanceof List ? utf8(rs(v)) : v instanceof Boolean ? utf8(((Boolean) v).booleanValue() ? "1" : "0") : v == null ? new byte[0] : v instanceof byte[] ? (byte[]) v : utf8(String.valueOf(v)));
                }
                ok = e[3].equals(new Object[]{"exec", li, lo});
                for (Iterator it = lo.entrySet().iterator(); it.hasNext();) { Map.Entry x = (Map.Entry) it.next(); out.put(String.valueOf(x.getKey()), x.getValue()); }
            }
        } catch (Throwable t) { return err("exec_failed", t.toString()); } finally { if (eph) call(e[3], "close"); }
        if (!ok) return err("abi_mismatch", null);
        if (!eph) synchronized (pc) { ((long[]) e[6])[0]++; }
        Map r = ok(); r.put("data", out); r.put("plugin_id", id); r.put("plugin_ver", e[1]);
        r.put("duration_ms", Long.valueOf(System.currentTimeMillis() - t0)); r.put("cache_hit", Boolean.valueOf(!eph));
        return r;
    }

    private Map vp(String id, String ver, byte[] pay, Map req) {
        if (!vn(id, 64, false)) return err("invalid_plugin_id", null);
        if (!vn(ver, 32, true)) return err("invalid_plugin_ver", null);
        if (pay == null || pay.length == 0) return err("invalid_payload", null);
        if (pay.length > 262144) return err("payload_too_large", null);
        byte[] exp = bv(req, "sha256");
        return (exp != null && !MessageDigest.isEqual(exp, sha256(pay))) ? err("digest_mismatch", null) : null;
    }

    private Object[] lp(String id, String ver, byte[] pay) throws Exception {
        if (ic != null && "diag.sys_info".equals(id)) return new Object[]{id, ver, sha256(pay), ic, null, Integer.valueOf(pay.length), new long[1]};
        ClassLoader p = getClass().getClassLoader();
        if (p == null) p = Thread.currentThread().getContextClassLoader();
        NoOneConnector_j8 ldr = new NoOneConnector_j8(p);
        return new Object[]{id, ver, sha256(pay), ldr.defineClass(null, pay, 0, pay.length).getDeclaredConstructor().newInstance(), ldr, Integer.valueOf(pay.length), new long[1]};
    }

    private void put(String id, Object[] e) {
        Object[] old = (Object[]) pc.remove(id);
        if (old != null) { cb -= ((Integer) old[5]).intValue(); call(old[3], "close"); }
        while (!pc.isEmpty() && (pc.size() >= 16 || cb + ((Integer) e[5]).intValue() > 2097152)) {
            Iterator it = pc.entrySet().iterator(); Object[] ev = (Object[]) ((Map.Entry) it.next()).getValue(); it.remove();
            cb -= ((Integer) ev[5]).intValue(); call(ev[3], "close");
        }
        pc.put(id, e); cb += ((Integer) e[5]).intValue();
    }

    private Map ok() {
        Map o = new LinkedHashMap();
        o.put("status", "ok"); o.put("runtime", "java " + System.getProperty("java.version", "1.8"));
        o.put("boot_instance_id", new String(bi, StandardCharsets.UTF_8));
        return o;
    }

    private static Map err(String code, String d) {
        Map o = new LinkedHashMap(); o.put("status", "error"); o.put("error_code", code); o.put("error", code);
        if (d != null && d.length() > 0) o.put("error_detail", d.length() > 512 ? d.substring(0, 512) : d);
        return o;
    }

    private static boolean vn(String v, int max, boolean ver) {
        if (v.length() < 1 || v.length() > max) return false;
        for (int i = 0; i < v.length(); i++) {
            char c = v.charAt(i);
            if (!(c >= 'A' && c <= 'Z') && !(c >= 'a' && c <= 'z') && !(c >= '0' && c <= '9') && c != '.' && c != '_' && c != '-' && !(ver && c == '+')) return false;
        }
        return true;
    }

    public static byte[] encodeNTLV(Map map) {
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        if (!wv(out, map, 0, new int[]{0})) throw new IllegalArgumentException();
        return out.toByteArray();
    }

    public static Map decodeMap(byte[] data) {
        if (data == null || data.length == 0 || data[0] != 7) return null;
        int[] off = {0}; Object v = rv(data, off, 0, new int[]{0});
        return (v instanceof Map && off[0] == data.length) ? (Map) v : null;
    }

    private static boolean wv(ByteArrayOutputStream out, Object v, int depth, int[] el) {
        if (depth > 16 || ++el[0] > 16384) return false;
        if (v == null) { out.write(0); return true; }
        if (v instanceof Boolean) { out.write(1); out.write(((Boolean) v).booleanValue() ? 1 : 0); return true; }
        if (v instanceof Byte || v instanceof Short || v instanceof Integer) { out.write(2); w32(out, ((Number) v).intValue()); return true; }
        if (v instanceof Long || v instanceof java.math.BigInteger) { out.write(3); long n = ((Number) v).longValue(); w32(out, (int) (n >>> 32)); w32(out, (int) n); return true; }
        if (v instanceof String || v instanceof byte[]) {
            byte[] bs = v instanceof String ? utf8((String) v) : (byte[]) v;
            out.write(v instanceof String ? 4 : 5); w32(out, bs.length); out.write(bs, 0, bs.length); return true;
        }
        if (v instanceof List || v instanceof Object[]) {
            List list = v instanceof List ? (List) v : Arrays.asList((Object[]) v);
            out.write(6); w32(out, list.size());
            for (int i = 0; i < list.size(); i++) if (!wv(out, list.get(i), depth + 1, el)) return false;
            return true;
        }
        if (v instanceof Map) {
            Map map = (Map) v; List ks = new ArrayList(map.keySet());
            for (int i = 0; i < ks.size(); i++) if (!(ks.get(i) instanceof String)) return false;
            for (int i = 1; i < ks.size(); i++) {
                String k = (String) ks.get(i); byte[] ek = utf8(k); int j = i - 1;
                while (j >= 0) {
                    byte[] pk = utf8((String) ks.get(j)); int n = Math.min(pk.length, ek.length), d = 0;
                    for (int m = 0; m < n && (d = (pk[m] & 255) - (ek[m] & 255)) == 0; m++) {}
                    if ((d != 0 ? d : pk.length - ek.length) <= 0) break;
                    ks.set(j + 1, ks.get(j)); j--;
                }
                ks.set(j + 1, k);
            }
            out.write(7); w32(out, ks.size());
            for (int i = 0; i < ks.size(); i++) {
                byte[] kb = utf8((String) ks.get(i));
                if (kb.length > 65535) return false;
                out.write((kb.length >>> 8) & 255); out.write(kb.length & 255); out.write(kb, 0, kb.length);
                if (!wv(out, map.get(ks.get(i)), depth + 1, el)) return false;
            }
            return true;
        }
        return false;
    }

    private static Object rv(byte[] d, int[] o, int depth, int[] el) {
        if (depth > 16 || ++el[0] > 16384 || o[0] >= d.length) return BAD;
        int tag = d[o[0]++] & 255;
        if (tag == 0) return null;
        if (tag == 1) { if (o[0] >= d.length) return BAD; int b = d[o[0]++] & 255; return b <= 1 ? (Object) Boolean.valueOf(b == 1) : BAD; }
        if (tag == 2) { if (d.length - o[0] < 4) return BAD; int v = r32(d, o[0]); o[0] += 4; return Integer.valueOf(v); }
        if (tag == 3) { if (d.length - o[0] < 8) return BAD; long v = ((r32(d, o[0]) & 0xffffffffL) << 32) | (r32(d, o[0] + 4) & 0xffffffffL); o[0] += 8; return Long.valueOf(v); }
        if (tag == 4 || tag == 5) {
            if (d.length - o[0] < 4) return BAD;
            int len = r32(d, o[0]); o[0] += 4;
            if (len < 0 || len > d.length - o[0]) return BAD;
            byte[] bs = Arrays.copyOfRange(d, o[0], o[0] + len); o[0] += len;
            return tag == 4 ? (Object) new String(bs, StandardCharsets.UTF_8) : (Object) bs;
        }
        if (tag == 6 || tag == 7) {
            if (d.length - o[0] < 4) return BAD;
            int cnt = r32(d, o[0]); o[0] += 4;
            if (cnt < 0 || cnt > d.length - o[0] || (tag == 7 && cnt * 3 > d.length - o[0])) return BAD;
            List list = tag == 6 ? new ArrayList(cnt) : null; Map map = tag == 7 ? new LinkedHashMap() : null;
            for (int i = 0; i < cnt; i++) {
                String k = null;
                if (tag == 7) {
                    if (d.length - o[0] < 2) return BAD;
                    int len = ((d[o[0]] & 255) << 8) | (d[o[0] + 1] & 255); o[0] += 2;
                    if (len > d.length - o[0]) return BAD;
                    k = new String(d, o[0], len, StandardCharsets.UTF_8); o[0] += len;
                }
                int b = o[0]; Object v = rv(d, o, depth + 1, el);
                if (b == o[0] || v == BAD) return BAD;
                if (tag == 6) list.add(v); else map.put(k, v);
            }
            return tag == 6 ? (Object) list : (Object) map;
        }
        return BAD;
    }

    private static byte[] utf8(String s) { return s.getBytes(StandardCharsets.UTF_8); }
    private static String str(Object v) { return v == null ? "" : (v instanceof byte[] ? new String((byte[]) v, StandardCharsets.UTF_8) : String.valueOf(v)); }
    private static long lng(Object v, long fb) { if (v instanceof Number) return ((Number) v).longValue(); try { return Long.parseLong(str(v)); } catch (Throwable t) { return fb; } }

    private static boolean ia(File f, Object ar) {
        if (ar == null) return true;
        String roots = rs(ar);
        if (roots.trim().length() == 0) return true;
        try {
            String path = f.getCanonicalPath(); String[] items = roots.split("[,;\\n]");
            for (int i = 0; i < items.length; i++) {
                if (items[i].trim().length() == 0) continue;
                String r = new File(items[i].trim()).getCanonicalPath();
                if (path.equals(r) || path.startsWith(r.endsWith(File.separator) ? r : r + File.separator)) return true;
            }
        } catch (Throwable ignored) {}
        return false;
    }

    private static String rs(Object v) {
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
            Mac m = (Mac) MTL.get(); if (m == null) MTL.set(m = Mac.getInstance("HmacSHA256"));
            m.init(new SecretKeySpec(key, "HmacSHA256")); return m.doFinal(data);
        } catch (Exception e) { throw new IllegalStateException(e); }
    }

    private static int r32(byte[] b, int o) { return ((b[o] & 255) << 24) | ((b[o + 1] & 255) << 16) | ((b[o + 2] & 255) << 8) | (b[o + 3] & 255); }
    private static void w32(byte[] b, int o, int v) { b[o] = (byte) (v >>> 24); b[o + 1] = (byte) (v >>> 16); b[o + 2] = (byte) (v >>> 8); b[o + 3] = (byte) v; }
    private static void w32(ByteArrayOutputStream o, int v) { o.write((v >>> 24) & 255); o.write((v >>> 16) & 255); o.write((v >>> 8) & 255); o.write(v & 255); }

    private static String hex(byte[] d) {
        char[] c = "0123456789abcdef".toCharArray(), o = new char[d.length * 2];
        for (int i = 0; i < d.length; i++) { o[i * 2] = c[(d[i] >>> 4) & 15]; o[i * 2 + 1] = c[d[i] & 15]; }
        return new String(o);
    }
}
