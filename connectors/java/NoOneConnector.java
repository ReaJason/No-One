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

/** NNEP/2.0 Java 5 lightweight HTTP core connector; EnvelopeMux is staged dynamically via transport_stage. */
public final class NoOneConnector extends ClassLoader {
    public static final int FLAG_RESPONSE = 0x01;
    public static final int FLAG_ERROR = 0x10;
    public static final int MODE_UNARY = 0;
    public static final int MODE_HANDSHAKE = 1;
    public static final int MODE_OPEN = 2;
    public static final int MODE_DATA = 3;
    public static final int MODE_CLOSE = 5;
    public static final int MODE_RESET = 6;
    public static final int MODE_KEEPALIVE = 7;

    private byte[] siteBaseId;
    private byte[] endpointId;
    private byte[] magic;
    private byte[] c2eEncKey;
    private byte[] c2eMacKey;
    private byte[] e2cEncKey;
    private byte[] e2cMacKey;
    private byte[] bootInstanceId;
    private byte[] epochSalt;
    private int runtimeFlags;
    private SecureRandom rng;
    private LinkedHashMap pluginCache;
    private int cacheBytes;
    private LinkedHashMap replayCache;
    private Object transportLock;
    private volatile Object muxEngine;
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
        byte[] prk = hmacSha256(siteBaseId, psk);
        magic = slice(hmacSha256(prk, utf8Bytes("nnep2/magic\u0001")), 0, 2);
        c2eEncKey = hmacSha256(prk, utf8Bytes("nnep2/c2e/enc\u0001"));
        c2eMacKey = hmacSha256(prk, utf8Bytes("nnep2/c2e/mac\u0001"));
        e2cEncKey = hmacSha256(prk, utf8Bytes("nnep2/e2c/enc\u0001"));
        e2cMacKey = hmacSha256(prk, utf8Bytes("nnep2/e2c/mac\u0001"));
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
        ByteArrayOutputStream in = new ByteArrayOutputStream();
        byte[] prefix = utf8Bytes("NNEP2-EP");
        in.write(prefix, 0, prefix.length);
        in.write(psk, 0, psk.length);
        return slice(sha256(in.toByteArray()), 0, 12);
    }

    private Class definePluginClass(byte[] bytecode) {
        return defineClass(null, bytecode, 0, bytecode.length);
    }

    /** Host ABI: frame, set_host_hook, mux_* delegation, and core_* callbacks for staged NoOneMuxEngine. */
    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (ctx.length == 0) return false;
        if (ctx[0] instanceof byte[]) return legacyFrameCall(ctx, 0);
        if (!(ctx[0] instanceof String)) return false;
        String action = (String) ctx[0];
        if ("frame".equals(action)) return legacyFrameCall(ctx, 1);
        if ("set_host_hook".equals(action)) return false;
        if ("mux_open".equals(action) || "mux_feed".equals(action) || "mux_close".equals(action)) {
            Object engine = muxEngine;
            return engine != null && engine.equals(ctx);
        }
        try {
            if ("_unpack".equals(action)) {
                Object[] out = (Object[]) ctx[5];
                out[0] = unpackFrame((byte[]) ctx[1], ((Boolean) ctx[2]).booleanValue(), ((Integer) ctx[3]).intValue(), (Object[]) ctx[4]);
                return out[0] != null;
            }
            if ("_pack".equals(action)) {
                ((Object[]) ctx[7])[0] = packFrame(((Integer) ctx[1]).intValue(), ((Integer) ctx[2]).intValue(), ((Long) ctx[3]).longValue(), (byte[]) ctx[4], (byte[]) ctx[5], (byte[]) ctx[6]);
                return true;
            }
            if ("_handle_stream0".equals(action)) {
                ((Object[]) ctx[5])[0] = handleStream0(((Integer) ctx[1]).intValue(), (byte[]) ctx[2], (byte[]) ctx[3], ((Integer) ctx[4]).intValue());
                return ((Object[]) ctx[5])[0] != null;
            }
            if ("_handshake_wire".equals(action)) {
                ((Object[]) ctx[1])[0] = packFrame(MODE_HANDSHAKE, FLAG_RESPONSE, 0L, new byte[16], responseNonce(0), encodeNTLV(handshake(null)));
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
        } catch (Throwable t) { return false; }
    }

    private boolean legacyFrameCall(Object[] ctx, int base) {
        if (ctx.length < base + 2 || !(ctx[base] instanceof byte[]) || !(ctx[base + 1] instanceof byte[][])) return false;
        byte[][] holder = (byte[][]) ctx[base + 1];
        int now = ctx.length >= base + 3 && ctx[base + 2] instanceof Integer ? ((Integer) ctx[base + 2]).intValue() : 0;
        try {
            holder[0] = handleInboundFrame((byte[]) ctx[base], now);
            return holder[0] != null;
        } catch (Throwable t) {
            holder[0] = null;
            return false;
        }
    }

    public byte[] handleInboundFrame(byte[] wire, int nowUnixSec) {
        Object[] request = unpackFrame(wire, false, nowUnixSec, null);
        if (request == null) return null;
        int mode = ((Integer) request[0]).intValue();
        if (mode != MODE_UNARY && mode != MODE_HANDSHAKE && mode != MODE_KEEPALIVE) return null;
        return handleStream0(mode, (byte[]) request[2], (byte[]) request[3], nowUnixSec);
    }

    private byte[] handleStream0(int mode, byte[] raw, byte[] traceId, int now) {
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
        if (payload.length > 1048576) {
            responseFlags = FLAG_RESPONSE | FLAG_ERROR;
            payload = encodeNTLV(errorResp("payload_too_large", "response exceeds 1 MiB frame limit"));
        }
        return packFrame(mode, responseFlags, 0, traceId, responseNonce(now), payload);
    }

    private byte[] responseNonce(int nowUnixSec) {
        byte[] nonce = new byte[12];
        rng.nextBytes(nonce);
        int sec = nowUnixSec != 0 ? nowUnixSec : (int) (System.currentTimeMillis() / 1000L);
        writeBE32(nonce, 0, sec);
        return nonce;
    }

    private Object[] unpackFrame(byte[] wire, boolean expectResponse, int now, Object[] sequence) {
        final int maxSkewSec = 120;
        if (wire == null || wire.length < 72 || wire[0] != magic[0] || wire[1] != magic[1] || ((wire[2] >>> 4) & 15) != 2) return null;
        int flags = wire[3] & 255;
        if (((flags & FLAG_RESPONSE) != 0) != expectResponse) return null;
        int mode = wire[2] & 15;
        if (mode > MODE_KEEPALIVE) return null;
        for (int i = 0; i < 12; i++) if (wire[4 + i] != siteBaseId[i]) return null;
        int payloadLen = readBE32(wire, 52);
        if (payloadLen < 0 || payloadLen > 1048576 || payloadLen != wire.length - 72) return null;
        if ((mode == MODE_CLOSE || mode == MODE_KEEPALIVE) && payloadLen != 0) return null;
        long streamId = readBE32(wire, 48) & 0xffffffffL;
        byte[] nonce = slice(wire, 20, 12);
        if (streamId == 0) {
            long current = now != 0 ? now & 0xffffffffL : System.currentTimeMillis() / 1000L;
            if (Math.abs(current - (readBE32(nonce, 0) & 0xffffffffL)) > maxSkewSec) return null;
        }
        byte[] tag = slice(hmacSha256(expectResponse ? e2cMacKey : c2eMacKey, wire, 0, wire.length - 16), 0, 16);
        if (!constantTimeEquals(tag, wire, wire.length - 16, 16)) return null;
        if (streamId == 0) {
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
        } else if (sequence != null) {
            synchronized (sequence) {
                if (!((Boolean) sequence[9]).booleanValue()) {
                    System.arraycopy(nonce, 0, sequence[2], 0, 4);
                    sequence[9] = Boolean.TRUE;
                }
                long received = ((Long) sequence[3]).longValue() + 1L;
                if (readBE64(nonce, 4) != received || !constantTimeEquals(slice(nonce, 0, 4), (byte[]) sequence[2])) return null;
                sequence[3] = new Long(received);
            }
        }
        byte[] plain = chacha20Xor(expectResponse ? e2cEncKey : c2eEncKey, 1, nonce, wire, 56, payloadLen, null, 0);
        return new Object[]{new Integer(mode), new Integer(flags), plain, slice(wire, 32, 16), new Long(streamId), nonce};
    }

    private byte[] packFrame(int mode, int flags, long streamId, byte[] traceId, byte[] nonce, byte[] plain) {
        if (plain == null) plain = new byte[0];
        if (plain.length > 1048576) throw new IllegalArgumentException("frame payload exceeds 1 MiB");
        if ((mode == MODE_CLOSE || mode == MODE_KEEPALIVE) && plain.length != 0) throw new IllegalArgumentException("control frame payload must be empty");
        int payloadLen = plain.length;
        byte[] wire = new byte[56 + payloadLen + 16];
        wire[0] = magic[0];
        wire[1] = magic[1];
        wire[2] = (byte) ((2 << 4) | mode);
        wire[3] = (byte) flags;
        System.arraycopy(endpointId, 0, wire, 4, 16);
        System.arraycopy(nonce, 0, wire, 20, 12);
        if (traceId != null) System.arraycopy(traceId, 0, wire, 32, Math.min(16, traceId.length));
        writeBE32(wire, 48, (int) streamId);
        writeBE32(wire, 52, payloadLen);
        boolean isResp = (flags & FLAG_RESPONSE) != 0;
        chacha20Xor(isResp ? e2cEncKey : c2eEncKey, 1, nonce, plain, 0, payloadLen, wire, 56);
        byte[] tag = hmacSha256(isResp ? e2cMacKey : c2eMacKey, wire, 0, 56 + payloadLen);
        System.arraycopy(tag, 0, wire, 56 + payloadLen, 16);
        return wire;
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
        return caps;
    }

    private Map handshake(Map request) {
        if (request != null && longValue(request.get("ver"), 0L) != 2) {
            return errorResp("version_mismatch", "handshake ver must be 2");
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
        response.put("builtin_apis", Arrays.asList(new String[]{"sys.env_probe", "fs.stat_read", "log.tail"}));
        return response;
    }

    private Map dispatch(Map req) {
        String op = stringValue(req.get("op"));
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
        if ("api.call".equals(op)) return callAPI(stringValue(req.get("method")), req.get("args") instanceof Map ? (Map) req.get("args") : new LinkedHashMap());
        if ("transport_stage".equals(op) || "transport_unstage".equals(op)) return handleTransport(req);
        if ("plugin_load".equals(op) || "plugin_list".equals(op) || "plugin_unload".equals(op)) return handlePluginCache(req);
        if ("plugin_exec".equals(op)) return handlePluginExec(req);
        return errorResp("unknown_op", null);
    }

    private Map handleTransport(Map req) {
        if ("transport_unstage".equals(stringValue(req.get("op")))) {
            synchronized (transportLock) {
                Object prev = muxEngine;
                muxEngine = null;
                if (prev != null) {
                    try { prev.equals(new Object[]{"mux_shutdown"}); } catch (Throwable ignored) {}
                }
                Object hook = hostHook;
                if (hook != null) {
                    try { hook.equals(new Object[]{"uninstall_bridge"}); } catch (Throwable ignored) {}
                }
            }
            return transportResponse();
        }
        if (muxEngine != null) return transportResponse();
        byte[] muxPayload = bytesValue(req.get("mux_payload"));
        byte[] bridgePayload = bytesValue(req.get("bridge_payload"));
        if (muxPayload == null || muxPayload.length == 0) return errorResp("stage_failed", "mux_payload is required");
        if (muxPayload.length > 262144 || (bridgePayload != null && bridgePayload.length > 262144)) {
            return errorResp("payload_too_large", "transport extension exceeds limit");
        }
        if (!constantTimeEquals(bytesValue(req.get("mux_sha256")), sha256(muxPayload))) return errorResp("digest_mismatch", "mux_payload digest mismatch");
        if (bridgePayload != null && !constantTimeEquals(bytesValue(req.get("bridge_sha256")), sha256(bridgePayload))) {
            return errorResp("digest_mismatch", "bridge_payload digest mismatch");
        }
        Object engine = null;
        boolean bridgeInstalled = false;
        synchronized (transportLock) {
            if (muxEngine != null) return transportResponse();
            try {
                NoOneConnector loader = new NoOneConnector(NoOneConnector.class.getClassLoader());
                Class cls = loader.definePluginClass(muxPayload);
                engine = cls.newInstance();
                if (!engine.equals(new Object[]{"mux_init", this, epochSalt, rng})) throw new IllegalStateException("mux engine initialization rejected");
                if (bridgePayload != null && bridgePayload.length > 0) {
                    Object hook = hostHook;
                    if (hook == null) throw new IllegalStateException("host bridge hook is unavailable");
                    bridgeInstalled = hook.equals(new Object[]{"install_bridge", stringValue(req.get("bridge_class")), bridgePayload, this});
                    if (!bridgeInstalled) throw new IllegalStateException("host bridge installation rejected");
                }
                muxEngine = engine;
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

    private Map transportResponse() {
        Map response = successResp();
        Map capabilities = buildCapabilities();
        response.put("capabilities", capabilities);
        response.put("stream_staged", capabilities.get("stream_staged"));
        return response;
    }

    private Map callAPI(String method, Map args) {
        if ("fs.stat_read".equals(method) || "log.tail".equals(method)) return fileAPI(method, args);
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
        for (int i = 0; i < roots.length; i++) {
            Map mount = new LinkedHashMap();
            mount.put("path", roots[i].getAbsolutePath());
            mounts.add(mount);
        }
        data.put("mounts", mounts);
        return successRespWithData(data);
    }

    private Map runtimeInfo() {
        final int CAP_REACTIVE = 1;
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
        data.put("reactive", Boolean.valueOf((runtimeFlags & CAP_REACTIVE) != 0));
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
            synchronized (pluginCache) {
                ((long[]) entry[6])[0]++;
            }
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
        ClassLoader parent = Thread.currentThread().getContextClassLoader();
        if (parent == null) parent = getClass().getClassLoader();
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
        final int maxErrorDetail = 512;
        Map out = new LinkedHashMap();
        out.put("status", "error");
        out.put("error_code", code);
        out.put("error", code);
        if (detail != null && detail.length() > 0) {
            if (detail.length() > maxErrorDetail) detail = detail.substring(0, maxErrorDetail);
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

    private static final Object INVALID_NTLV = new Object();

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

    private Map fileAPI(String method, Map args) {
        boolean tail = "log.tail".equals(method);
        String raw = stringValue(args.get("path"));
        String action = stringValue(args.get("action"));
        if (action.length() == 0) action = "read";
        if (raw.length() == 0 && !tail && "list".equals(action)) raw = System.getProperty("user.dir", ".");
        if (raw.length() == 0) return errorResp("invalid_argument", "path is required");
        File target = new File(raw).getAbsoluteFile();
        if (!isAllowed(target, allowedRootsValue(args.get("allowed_roots")))) return errorResp("permission_denied", "path outside allowed_roots");
        if (!target.exists()) return errorResp("path_not_found", null);
        if ("stat".equals(action)) return successRespWithData(fileStat(target));
        if (target.isDirectory()) {
            if (!"fs.stat_read".equals(method)) return errorResp("not_a_file", null);
            File[] children = target.listFiles();
            if (children == null) return errorResp("permission_denied", null);
            List entries = new ArrayList();
            int page = (int) Math.max(1L, longValue(args.get("page"), 1L));
            int pageSize = (int) Math.max(1L, Math.min(500L, longValue(args.get("page_size"), 100L)));
            int start = Math.min(children.length, (page - 1) * pageSize);
            int end = Math.min(children.length, start + pageSize);
            for (int i = start; i < end; i++) entries.add(fileStat(children[i]));
            Map data = fileStat(target);
            data.put("entries", entries);
            data.put("total", new Integer(children.length));
            data.put("page", new Integer(page));
            data.put("page_size", new Integer(pageSize));
            data.put("has_more", Boolean.valueOf(end < children.length));
            return successRespWithData(data);
        }
        if (!target.isFile()) return errorResp("not_a_file", null);
        long offset = longValue(args.get("offset"), tail ? target.length() : 0L);
        long limit = longValue(args.get("limit"), longValue(args.get("length"), 65536L));
        limit = Math.max(0L, Math.min(262144L, limit));
        if (offset < 0L || offset > target.length()) return errorResp("invalid_range", null);
        java.io.RandomAccessFile input = null;
        try {
            if ("fs.stat_read".equals(method) && "hash".equals(action)) {
                Map data = fileStat(target);
                fileDigest(target, "SHA-256", data);
                fileDigest(target, "MD5", data);
                return successRespWithData(data);
            }
            input = new java.io.RandomAccessFile(target, "r");
            input.seek(offset);
            byte[] content = new byte[(int) Math.min(limit, target.length() - offset)];
            int count = input.read(content);
            if (count < 0) count = 0;
            if (count != content.length) content = slice(content, 0, count);
            Map data = fileStat(target);
            data.put("content", content);
            data.put("offset", new Long(offset));
            data.put("next_offset", new Long(offset + count));
            data.put("eof", Boolean.valueOf(offset + count >= target.length()));
            String algorithm = stringValue(args.get("hash_algorithm"));
            if (algorithm.length() > 0) fileDigest(target, "md5".equals(algorithm) ? "MD5" : "SHA-256", data);
            return successRespWithData(data);
        } catch (Throwable t) {
            return errorResp("io_error", t.toString());
        } finally {
            if (input != null) try { input.close(); } catch (Throwable ignored) {}
        }
    }

    private Map successRespWithData(Map data) {
        Map response = successResp();
        response.put("data", data);
        return response;
    }

    private static Map fileStat(File file) {
        Map out = new LinkedHashMap();
        long size = file.isDirectory() ? 0L : file.length();
        out.put("ok", "1");
        out.put("name", file.getName());
        out.put("resolved_path", file.getAbsolutePath());
        out.put("path", out.get("resolved_path"));
        out.put("type", file.isDirectory() ? "dir" : "file");
        out.put("file_size", new Long(size));
        out.put("size", out.get("file_size"));
        out.put("mtime", new Long(file.lastModified() / 1000L));
        out.put("readable", Boolean.valueOf(file.canRead()));
        out.put("writable", Boolean.valueOf(file.canWrite()));
        return out;
    }

    private static void fileDigest(File file, String algorithm, Map out) throws Exception {
        MessageDigest digest = MessageDigest.getInstance(algorithm);
        java.io.FileInputStream input = new java.io.FileInputStream(file);
        try {
            byte[] buffer = new byte[65536];
            int count;
            while ((count = input.read(buffer)) >= 0) if (count > 0) digest.update(buffer, 0, count);
        } finally {
            input.close();
        }
        out.put("md5".equalsIgnoreCase(algorithm) ? "md5" : "sha256", hexEncode(digest.digest()));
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
        return a != null && b != null && constantTimeEquals(a, b, 0, b.length);
    }

    private static boolean constantTimeEquals(byte[] a, byte[] b, int offset, int length) {
        if (a == null || b == null || a.length != length || b.length - offset < length) return false;
        int diff = 0;
        for (int i = 0; i < length; i++) diff |= (a[i] ^ b[offset + i]) & 255;
        return diff == 0;
    }

    public static byte[] sha256(byte[] data) {
        try { return MessageDigest.getInstance("SHA-256").digest(data); }
        catch (NoSuchAlgorithmException e) { throw new IllegalStateException(e); }
    }

    public static byte[] hmacSha256(byte[] key, byte[] data) { return hmacSha256(key, data, 0, data.length); }

    private static byte[] hmacSha256(byte[] key, byte[] data, int offset, int length) {
        try {
            javax.crypto.Mac mac = javax.crypto.Mac.getInstance("HmacSHA256");
            mac.init(new javax.crypto.spec.SecretKeySpec(key, "HmacSHA256"));
            mac.update(data, offset, length);
            return mac.doFinal();
        } catch (Exception e) { throw new IllegalStateException(e); }
    }

    public static byte[] chacha20Xor(byte[] key, int counter, byte[] nonce, byte[] src) {
        return chacha20Xor(key, counter, nonce, src, 0, src.length, null, 0);
    }

    private static byte[] chacha20Xor(byte[] key, int counter, byte[] nonce, byte[] src, int srcOff, int length, byte[] dst, int dstOff) {
        if (dst == null) dst = new byte[length];
        int[] state = new int[16];
        int[] work = new int[16];
        state[0] = 0x61707865; state[1] = 0x3320646e; state[2] = 0x79622d32; state[3] = 0x6b206574;
        for (int i = 0; i < 8; i++) state[4 + i] = readLE32(key, i * 4);
        state[13] = readLE32(nonce, 0); state[14] = readLE32(nonce, 4); state[15] = readLE32(nonce, 8);
        byte[] block = new byte[64];
        for (int off = 0; off < length; off += 64) {
            state[12] = counter++;
            System.arraycopy(state, 0, work, 0, 16);
            for (int r = 0; r < 10; r++) {
                quarterRound(work, 0, 4, 8, 12); quarterRound(work, 1, 5, 9, 13);
                quarterRound(work, 2, 6, 10, 14); quarterRound(work, 3, 7, 11, 15);
                quarterRound(work, 0, 5, 10, 15); quarterRound(work, 1, 6, 11, 12);
                quarterRound(work, 2, 7, 8, 13); quarterRound(work, 3, 4, 9, 14);
            }
            for (int i = 0; i < 16; i++) writeLE32(block, i * 4, work[i] + state[i]);
            int n = Math.min(64, length - off);
            for (int i = 0; i < n; i++) dst[dstOff + off + i] = (byte) (src[srcOff + off + i] ^ block[i]);
        }
        return dst;
    }

    private static void quarterRound(int[] w, int a, int b, int c, int d) {
        w[a] += w[b]; w[d] = Integer.rotateLeft(w[d] ^ w[a], 16);
        w[c] += w[d]; w[b] = Integer.rotateLeft(w[b] ^ w[c], 12);
        w[a] += w[b]; w[d] = Integer.rotateLeft(w[d] ^ w[a], 8);
        w[c] += w[d]; w[b] = Integer.rotateLeft(w[b] ^ w[c], 7);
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
        byte[] data = new byte[4];
        writeBE32(data, 0, value);
        out.write(data, 0, 4);
    }

    private static int readLE32(byte[] b, int off) {
        return (b[off] & 255) | ((b[off + 1] & 255) << 8) | ((b[off + 2] & 255) << 16) | ((b[off + 3] & 255) << 24);
    }

    private static void writeLE32(byte[] b, int off, int value) {
        b[off] = (byte) value; b[off + 1] = (byte) (value >>> 8); b[off + 2] = (byte) (value >>> 16); b[off + 3] = (byte) (value >>> 24);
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
