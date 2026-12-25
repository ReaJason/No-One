import java.io.BufferedReader;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.InputStreamReader;
import java.lang.management.ManagementFactory;
import java.lang.management.RuntimeMXBean;
import java.lang.management.ThreadMXBean;
import java.lang.reflect.Array;
import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.net.URL;
import java.security.MessageDigest;
import java.security.SecureRandom;
import java.util.ArrayList;
import java.util.Collections;
import java.util.Enumeration;
import java.util.HashMap;
import java.util.HashSet;
import java.util.IdentityHashMap;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import javax.management.MBeanInfo;
import javax.management.MBeanOperationInfo;
import javax.management.MBeanServer;
import javax.management.ObjectName;

/**
 * NoOne Java Code Execution resident shared host plugin (java.code_exec.host v1.0.0) for Java 5+.
 *
 * Single top-level class, Java 1.5 source/target (major 49.0), zero inner/anonymous/synthetic classes.
 */
public final class JavaCodeExecHostPlugin extends ClassLoader {

    private static final int MAX_UPLOAD_SESSIONS = 4;
    private static final int MAX_UPLOAD_BYTES = 16 * 1024 * 1024;
    private static final int MAX_CHUNK_BYTES = 262144;
    private static final long UPLOAD_TTL_MS = 10L * 60L * 1000L;
    private static final int MAX_LAYER_PAYLOAD_BYTES = 262144;
    private static final String HEX = "0123456789abcdef";
    private static final String BOOTSTRAP_LOADER_ID = "bootstrap@0:0";
    private static final String DIAG_CMD_NAME = "com.sun.management:type=DiagnosticCommand";
    private static final String HOTSPOT_DIAG_NAME = "com.sun.management:type=HotSpotDiagnostic";
    private static final String HOTSPOT_DIAG_IFACE = "com.sun.management.HotSpotDiagnosticMXBean";

    private static final Method NIO_FILE_TO_PATH;
    private static final Method NIO_PATH_TO_REAL;
    private static final Method NIO_FILES_IS_SYMLINK;
    private static final Object NIO_EMPTY_LINK_OPTS;

    static {
        Method f2p = null;
        Method p2r = null;
        Method isSym = null;
        Object emptyOpts = null;
        try {
            Class pathCls = Class.forName("java.nio.file.Path");
            Class filesCls = Class.forName("java.nio.file.Files");
            Class linkOptCls = Class.forName("java.nio.file.LinkOption");
            Object opts = Array.newInstance(linkOptCls, 0);
            f2p = File.class.getMethod("toPath", new Class[0]);
            p2r = pathCls.getMethod("toRealPath", new Class[]{opts.getClass()});
            isSym = filesCls.getMethod("isSymbolicLink", new Class[]{pathCls});
            emptyOpts = opts;
        } catch (Throwable ignored) {}
        NIO_FILE_TO_PATH = f2p;
        NIO_PATH_TO_REAL = p2r;
        NIO_FILES_IS_SYMLINK = isSym;
        NIO_EMPTY_LINK_OPTS = emptyOpts;
    }

    private final String hostId;
    private final Map layers;
    private final Map uploads;
    private final Map jarHandles;
    private final Map toolProviders;
    private final Map toolLeases;
    private final List tempDirs;
    private final ClassLoader[] compositeDelegates;

    public JavaCodeExecHostPlugin() {
        super();
        this.hostId = "host_" + randomHex(8);
        this.layers = new LinkedHashMap();
        this.uploads = new LinkedHashMap();
        this.jarHandles = new LinkedHashMap();
        this.toolProviders = new LinkedHashMap();
        this.toolLeases = new LinkedHashMap();
        this.tempDirs = new ArrayList();
        this.compositeDelegates = null;
    }

    JavaCodeExecHostPlugin(ClassLoader parent) {
        super(parent);
        this.hostId = null;
        this.layers = null;
        this.uploads = null;
        this.jarHandles = null;
        this.toolProviders = null;
        this.toolLeases = null;
        this.tempDirs = null;
        this.compositeDelegates = null;
    }

    JavaCodeExecHostPlugin(ClassLoader parent, ClassLoader[] delegates) {
        super(parent);
        this.hostId = null;
        this.layers = null;
        this.uploads = null;
        this.jarHandles = null;
        this.toolProviders = null;
        this.toolLeases = null;
        this.tempDirs = null;
        this.compositeDelegates = delegates;
    }

    protected Class findClass(String name) throws ClassNotFoundException {
        if (compositeDelegates != null) {
            ClassLoader parent = safeLoaderParent(this);
            for (int i = 0; i < compositeDelegates.length; i++) {
                ClassLoader d = compositeDelegates[i];
                if (d == null || d == this || d == parent) continue;
                try {
                    return d.loadClass(name);
                } catch (ClassNotFoundException ignored) {}
            }
        }
        throw new ClassNotFoundException(name);
    }

    protected URL findResource(String name) {
        if (compositeDelegates != null) {
            ClassLoader parent = safeLoaderParent(this);
            for (int i = 0; i < compositeDelegates.length; i++) {
                ClassLoader d = compositeDelegates[i];
                if (d == null || d == this || d == parent) continue;
                try {
                    URL u = d.getResource(name);
                    if (u != null) return u;
                } catch (Throwable ignored) {}
            }
        }
        return null;
    }

    protected Enumeration findResources(String name) throws IOException {
        List urls = new ArrayList();
        if (compositeDelegates != null) {
            Set seen = new HashSet();
            ClassLoader parent = safeLoaderParent(this);
            for (int i = 0; i < compositeDelegates.length; i++) {
                ClassLoader d = compositeDelegates[i];
                if (d == null || d == this || d == parent) continue;
                try {
                    Enumeration en = d.getResources(name);
                    while (en != null && en.hasMoreElements()) {
                        URL u = (URL) en.nextElement();
                        if (u == null) continue;
                        if (seen.add(u.toExternalForm())) {
                            urls.add(u);
                        }
                    }
                } catch (Throwable ignored) {}
            }
        }
        return Collections.enumeration(urls);
    }

    public InputStream getResourceAsStream(String name) {
        InputStream base = super.getResourceAsStream(name);
        if (base != null) return base;
        if (compositeDelegates != null) {
            ClassLoader parent = safeLoaderParent(this);
            for (int i = 0; i < compositeDelegates.length; i++) {
                ClassLoader d = compositeDelegates[i];
                if (d == null || d == this || d == parent) continue;
                try {
                    InputStream is = d.getResourceAsStream(name);
                    if (is != null) return is;
                } catch (Throwable ignored) {}
            }
        }
        return null;
    }

    private Class defineLayerClass(byte[] bytecode) {
        return defineClass(null, bytecode, 0, bytecode.length);
    }

    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (ctx.length < 1 || !(ctx[0] instanceof String)) return false;
        String cmd = (String) ctx[0];

        if ("close".equals(cmd)) {
            closeHost();
            return true;
        }
        if ("exec".equals(cmd) && ctx.length >= 3 && ctx[1] instanceof Map && ctx[2] instanceof Map) {
            runExec((Map) ctx[1], (Map) ctx[2]);
            return true;
        }
        if ("host_id".equals(cmd) && ctx.length >= 2 && ctx[1] instanceof Object[]) {
            ((Object[]) ctx[1])[0] = hostId;
            return true;
        }
        if ("take_upload".equals(cmd) && ctx.length >= 3 && ctx[2] instanceof Object[]) {
            ((Object[]) ctx[2])[0] = takeUploadBytes(stringVal(ctx[1]));
            return true;
        }
        if ("register_jar".equals(cmd) && ctx.length >= 3 && ctx[2] instanceof Object[]) {
            synchronized (jarHandles) {
                jarHandles.put(stringVal(ctx[1]), ctx[2]);
            }
            return true;
        }
        if ("get_jar".equals(cmd) && ctx.length >= 3 && ctx[2] instanceof Object[]) {
            Object entry;
            synchronized (jarHandles) {
                entry = jarHandles.get(stringVal(ctx[1]));
            }
            ((Object[]) ctx[2])[0] = entry;
            return entry != null;
        }
        if ("remove_jar".equals(cmd) && ctx.length >= 4 && ctx[3] instanceof Map) {
            boolean force = (ctx[2] instanceof Boolean) && ((Boolean) ctx[2]).booleanValue();
            return removeJarEntry(stringVal(ctx[1]), force, (Map) ctx[3]);
        }
        if ("list_jars".equals(cmd) && ctx.length >= 2 && ctx[1] instanceof List) {
            listJarEntries((List) ctx[1]);
            return true;
        }
        if ("list_jar_loaders".equals(cmd) && ctx.length >= 2 && ctx[1] instanceof List) {
            listJarLoaders((List) ctx[1]);
            return true;
        }
        if ("resolve_parent_loader".equals(cmd) && ctx.length >= 5 && ctx[3] instanceof Object[] && ctx[4] instanceof Object[]) {
            return resolveParentLoader(stringVal(ctx[1]), stringVal(ctx[2]), (Object[]) ctx[3], (Object[]) ctx[4]);
        }
        if ("tool_register".equals(cmd) && ctx.length >= 4) {
            String toolId = stringVal(ctx[1]);
            Object provider = ctx[2];
            Map meta = ctx[3] instanceof Map ? new LinkedHashMap((Map) ctx[3]) : new LinkedHashMap();
            synchronized (toolProviders) {
                toolProviders.put(toolId, new Object[]{provider, meta});
            }
            return true;
        }
        if ("tool_unregister".equals(cmd) && ctx.length >= 4 && ctx[3] instanceof Map) {
            boolean force = (ctx[2] instanceof Boolean) && ((Boolean) ctx[2]).booleanValue();
            return unregisterTool(stringVal(ctx[1]), force, (Map) ctx[3]);
        }
        if ("tool_active_leases".equals(cmd) && ctx.length >= 3 && ctx[2] instanceof Object[]) {
            int cnt = countLeasesForTool(stringVal(ctx[1]));
            ((Object[]) ctx[2])[0] = new Integer(cnt);
            return true;
        }
        if ("register_temp_dir".equals(cmd) && ctx.length >= 2 && ctx[1] instanceof File) {
            synchronized (tempDirs) {
                File dir = (File) ctx[1];
                if (!tempDirs.contains(dir)) {
                    tempDirs.add(dir);
                }
            }
            return true;
        }
        if ("tools".equals(cmd) && ctx.length >= 4 && ctx[2] instanceof Map && ctx[3] instanceof Map) {
            handleToolsBridge(stringVal(ctx[1]), (Map) ctx[2], (Map) ctx[3]);
            return true;
        }
        return false;
    }

    private void runExec(Map args, Map out) {
        long started = System.currentTimeMillis();
        out.put("host_id", hostId);
        try {
            String action = argString(args, "action", "").trim().toLowerCase();
            if ("probe".equals(action)) {
                handleProbe(args, out);
                return;
            }
            if ("assemble_begin".equals(action)) {
                handleAssembleBegin(args, out);
                return;
            }
            if ("assemble_append".equals(action)) {
                handleAssembleAppend(args, out);
                return;
            }
            if ("assemble_abort".equals(action)) {
                handleAssembleAbort(args, out);
                return;
            }
            if ("assemble_status".equals(action)) {
                handleAssembleStatus(args, out);
                return;
            }
            if ("layer_exec".equals(action)) {
                handleLayerExec(args, out);
                return;
            }
            if ("layer_unload".equals(action)) {
                handleLayerUnload(args, out);
                return;
            }
            if ("tools_bridge".equals(action)) {
                String sub = argString(args, "sub_action", "");
                Map subArgs = args.get("sub_args") instanceof Map ? (Map) args.get("sub_args") : args;
                handleToolsBridge(sub, subArgs, out);
                out.put("host_id", hostId);
                return;
            }
            if ("exec_consumer".equals(action)) {
                handleExecConsumer(args, out);
                return;
            }
            setErr(out, "invalid_action", "unsupported host action: " + action);
        } catch (Throwable t) {
            setErr(out, "host_error", t.getMessage() != null ? t.getMessage() : t.getClass().getName());
        } finally {
            if (!out.containsKey("duration_ms")) {
                out.put("duration_ms", String.valueOf(System.currentTimeMillis() - started));
            }
        }
    }

    private void handleProbe(Map args, Map out) {
        String javaVersion = System.getProperty("java.version", "");
        String javaVmVersion = System.getProperty("java.vm.version", "");
        String javaVendor = System.getProperty("java.vendor", "");
        String javaVmName = System.getProperty("java.vm.name", "");
        String javaHome = System.getProperty("java.home", "");
        String classVersion = System.getProperty("java.class.version", "");
        int major = parseTargetMajor(classVersion);
        String osName = System.getProperty("os.name", "");
        String osArch = System.getProperty("os.arch", "");
        String bits = detectBits(osArch);
        String endian = java.nio.ByteOrder.nativeOrder().equals(java.nio.ByteOrder.BIG_ENDIAN) ? "big" : "little";
        String pid = detectPid();
        long startTimeMs = 0L;
        long uptimeMs = 0L;
        try {
            RuntimeMXBean rt = ManagementFactory.getRuntimeMXBean();
            if (rt != null) {
                startTimeMs = rt.getStartTime();
                uptimeMs = rt.getUptime();
            }
        } catch (Throwable ignored) {}
        String capabilitiesJson = buildInspectorCapabilitiesJson();
        String tmpDir = System.getProperty("java.io.tmpdir", "");
        String workDir = System.getProperty("user.dir", "");
        String explicitStaging = argString(args, "staging_path", "").trim();
        if (explicitStaging.length() == 0) {
            explicitStaging = argString(args, "staging_dir", "").trim();
        }
        String allowedRootsRaw = extractAllowedRoots(args);
        if (hasAllowedRoots(allowedRootsRaw) && explicitStaging.length() > 0) {
            String canonExplicit = canonicalizeWithinAllowedRoots(explicitStaging, allowedRootsRaw);
            if (canonExplicit == null) {
                setErr(out, "path_not_allowed", "staging_path outside allowed_roots: " + explicitStaging);
                return;
            }
            explicitStaging = canonExplicit;
        }
        File stagingDir = selectStagingDir(explicitStaging, allowedRootsRaw, tmpDir, workDir);
        if (hasAllowedRoots(allowedRootsRaw) && stagingDir == null) {
            setErr(out, "path_not_allowed", "no valid staging directory within allowed_roots");
            return;
        }
        String stagingPath = stagingDir != null ? stagingDir.getPath() : "";
        boolean writable = false;
        String noExec = "unknown";
        if (stagingDir != null) {
            writable = probeWritable(stagingDir);
            noExec = detectNoExec(stagingDir, osName);
        }

        String jnaStatus = "not_installed";
        int jnaHandles = 0;
        synchronized (toolProviders) {
            Object[] jna = (Object[]) toolProviders.get("jna");
            if (jna != null) {
                jnaStatus = "installed";
                Map meta = (Map) jna[1];
                if (meta != null && meta.get("status") != null) {
                    jnaStatus = stringVal(meta.get("status"));
                }
                Map stOut = new LinkedHashMap();
                try {
                    if (jna[0].equals(new Object[]{"tool_call", "", "host", "status", new LinkedHashMap(), stOut})) {
                        jnaHandles = parseInt(argString(stOut, "total_handles", "0"), 0);
                    }
                } catch (Throwable ignored) {}
            }
        }
        int activeJars;
        synchronized (jarHandles) {
            activeJars = jarHandles.size();
        }
        int activeUploads;
        synchronized (uploads) {
            pruneUploadsLocked(System.currentTimeMillis());
            activeUploads = uploads.size();
        }
        int activeLeases;
        synchronized (toolLeases) {
            activeLeases = toolLeases.size();
        }
        boolean helperStaged = false;
        List layerSnapshot = new ArrayList();
        synchronized (layers) {
            Object helperObj = layers.get("native.loader.helper");
            if (helperObj != null) {
                Map hOut = new LinkedHashMap();
                Map hArgs = new LinkedHashMap();
                hArgs.put("action", "native_status");
                try {
                    if (helperObj.equals(new Object[]{"exec", hArgs, hOut})) {
                        helperStaged = "1".equals(argString(hOut, "helper_staged", "0"));
                    }
                } catch (Throwable ignored) {}
            }
            for (Iterator it = layers.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                if (!String.valueOf(e.getKey()).startsWith("__sha__:")) {
                    layerSnapshot.add(e.getValue());
                }
            }
        }
        int hungExecThreads = 0;
        for (int i = 0; i < layerSnapshot.size(); i++) {
            Object layerObj = layerSnapshot.get(i);
            if (layerObj == null) continue;
            Object[] hungHolder = new Object[1];
            try {
                if (layerObj.equals(new Object[]{"hung_threads", hungHolder}) && hungHolder[0] instanceof Number) {
                    hungExecThreads += ((Number) hungHolder[0]).intValue();
                }
            } catch (Throwable ignored) {}
        }

        out.put("ok", "1");
        out.put("host_id", hostId);
        out.put("java_version", javaVersion);
        out.put("java_vm_version", javaVmVersion);
        out.put("java_vendor", javaVendor);
        out.put("java_vm_name", javaVmName);
        out.put("java_home", javaHome);
        out.put("class_version", classVersion);
        out.put("class_major", String.valueOf(major));
        out.put("pid", pid);
        out.put("start_time_ms", String.valueOf(startTimeMs));
        out.put("uptime_ms", String.valueOf(uptimeMs));
        out.put("capabilities_json", capabilitiesJson);
        out.put("os_name", osName);
        out.put("os_arch", osArch);
        out.put("bits", bits);
        out.put("endian", endian);
        out.put("tmp_dir", tmpDir);
        out.put("work_dir", workDir);
        out.put("staging_dir", stagingPath);
        out.put("staging_writable", writable ? "1" : "0");
        out.put("staging_noexec", noExec);
        out.put("jna_status", jnaStatus);
        out.put("active_jars", String.valueOf(activeJars));
        out.put("active_uploads", String.valueOf(activeUploads));
        out.put("active_jna_handles", String.valueOf(jnaHandles));
        out.put("active_tool_leases", String.valueOf(activeLeases));
        out.put("helper_staged", helperStaged ? "1" : "0");
        out.put("hung_exec_threads", String.valueOf(hungExecThreads));
    }

    private void handleLayerExec(Map args, Map out) throws Exception {
        String layerId = argString(args, "layer_id", "").trim();
        if (layerId.length() == 0) {
            setErr(out, "invalid_argument", "layer_id is required");
            return;
        }
        byte[] payload = bytesArg(args, "layer_payload");
        byte[] expectedSha = bytesArg(args, "layer_sha256");
        Map layerArgs = args.get("layer_args") instanceof Map ? (Map) args.get("layer_args") : new LinkedHashMap();

        Object layerObj;
        boolean cacheHit = false;
        synchronized (layers) {
            layerObj = layers.get(layerId);
            if (layerObj != null && payload != null && payload.length > 0 && expectedSha != null && expectedSha.length == 32) {
                Object[] storedSha = (Object[]) layers.get("__sha__:" + layerId);
                if (storedSha == null || !constantTimeEquals((byte[]) storedSha[0], expectedSha)) {
                    try { layerObj.equals(new Object[]{"close"}); } catch (Throwable ignored) {}
                    layers.remove(layerId);
                    layers.remove("__sha__:" + layerId);
                    layerObj = null;
                }
            }
            if (layerObj != null) {
                cacheHit = true;
            } else {
                if (payload == null || payload.length == 0) {
                    setErr(out, "layer_not_staged", "layer not staged on host " + hostId + ": " + layerId);
                    return;
                }
                if (payload.length > MAX_LAYER_PAYLOAD_BYTES) {
                    setErr(out, "payload_too_large", "layer payload exceeds 262144 bytes");
                    return;
                }
                byte[] actualSha = sha256(payload);
                if (expectedSha != null && expectedSha.length == 32 && !constantTimeEquals(actualSha, expectedSha)) {
                    setErr(out, "digest_mismatch", "layer_payload sha256 mismatch for " + layerId);
                    return;
                }
                ClassLoader parent = Thread.currentThread().getContextClassLoader();
                if (parent == null) parent = getClass().getClassLoader();
                JavaCodeExecHostPlugin loader = new JavaCodeExecHostPlugin(parent);
                Class cls = loader.defineLayerClass(payload);
                layerObj = cls.newInstance();
                try { layerObj.equals(new Object[]{"host_bind", this}); } catch (Throwable ignored) {}
                layers.put(layerId, layerObj);
                layers.put("__sha__:" + layerId, new Object[]{actualSha});
            }
        }

        try { layerObj.equals(new Object[]{"host_bind", this}); } catch (Throwable ignored) {}
        boolean ok = layerObj.equals(new Object[]{"exec", layerArgs, out});
        if (!ok) {
            setErr(out, "abi_mismatch", "layer rejected exec ABI: " + layerId);
            return;
        }
        out.put("host_id", hostId);
        out.put("layer_id", layerId);
        out.put("layer_cache_hit", cacheHit ? "1" : "0");
    }

    private void handleLayerUnload(Map args, Map out) {
        String layerId = argString(args, "layer_id", "").trim();
        if (layerId.length() == 0) {
            setErr(out, "invalid_argument", "layer_id is required");
            return;
        }
        if ("java.code_exec.jar.host".equals(layerId)) {
            List jIds;
            synchronized (jarHandles) {
                jIds = new ArrayList(jarHandles.keySet());
            }
            for (int i = 0; i < jIds.size(); i++) {
                removeJarEntry((String) jIds.get(i), true, new LinkedHashMap());
            }
            removeUploadsByPurpose("jar");
        } else if ("java.code_exec.jna.adapter".equals(layerId)) {
            Object jnaProvider = getProvider("jna");
            unregisterTool("jna", true, new LinkedHashMap());
            if (jnaProvider != null) {
                try { jnaProvider.equals(new Object[]{"tool_close"}); } catch (Throwable ignored) {}
            }
            removeUploadsByPurpose("jna");
        }

        Object removedLayer;
        synchronized (layers) {
            removedLayer = layers.remove(layerId);
            layers.remove("__sha__:" + layerId);
        }
        if (removedLayer != null) {
            try { removedLayer.equals(new Object[]{"close"}); } catch (Throwable ignored) {}
        }
        pruneDeletedTempDirs();

        int remainingLayers = countRealLayers();
        int activeJars;
        synchronized (jarHandles) {
            activeJars = jarHandles.size();
        }
        int activeUploads;
        synchronized (uploads) {
            pruneUploadsLocked(System.currentTimeMillis());
            activeUploads = uploads.size();
        }
        int activeTools;
        synchronized (toolProviders) {
            activeTools = toolProviders.size();
        }
        synchronized (toolLeases) {
            activeTools += toolLeases.size();
        }

        out.put("ok", "1");
        out.put("host_id", hostId);
        out.put("layer_id", layerId);
        out.put("unloaded", removedLayer != null ? "1" : "0");
        out.put("remaining_layers", String.valueOf(remainingLayers));
        out.put("active_jars", String.valueOf(activeJars));
        out.put("active_uploads", String.valueOf(activeUploads));
        out.put("active_tools", String.valueOf(activeTools));
    }

    private int countRealLayers() {
        int count = 0;
        synchronized (layers) {
            for (Iterator it = layers.keySet().iterator(); it.hasNext();) {
                String k = String.valueOf(it.next());
                if (!k.startsWith("__sha__:")) {
                    count++;
                }
            }
        }
        return count;
    }

    private void removeUploadsByPurpose(String purpose) {
        synchronized (uploads) {
            for (Iterator it = uploads.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                Object[] sess = (Object[]) e.getValue();
                if (sess.length > 4 && purpose.equalsIgnoreCase(String.valueOf(sess[4]))) {
                    it.remove();
                }
            }
        }
    }

    private void pruneDeletedTempDirs() {
        synchronized (tempDirs) {
            for (Iterator it = tempDirs.iterator(); it.hasNext();) {
                File f = (File) it.next();
                if (f == null || !f.exists()) {
                    it.remove();
                }
            }
        }
    }

    private void handleExecConsumer(Map args, Map out) throws Exception {
        byte[] consumerPayload = bytesArg(args, "consumer_payload");
        String consumerId = argString(args, "consumer_id", "").trim();
        if (consumerId.length() == 0) consumerId = "consumer_" + randomHex(4);
        Map consumerArgs = args.get("consumer_args") instanceof Map ? (Map) args.get("consumer_args") : new LinkedHashMap();
        if (consumerPayload == null || consumerPayload.length == 0) {
            setErr(out, "invalid_argument", "consumer_payload is required");
            return;
        }
        if (consumerPayload.length > MAX_LAYER_PAYLOAD_BYTES) {
            setErr(out, "payload_too_large", "consumer payload exceeds 262144 bytes");
            return;
        }
        ClassLoader parent = Thread.currentThread().getContextClassLoader();
        if (parent == null) parent = getClass().getClassLoader();
        JavaCodeExecHostPlugin loader = new JavaCodeExecHostPlugin(parent);
        Object consumer = loader.defineLayerClass(consumerPayload).newInstance();
        Map toolsCtx = new LinkedHashMap();
        toolsCtx.put("host_id", hostId);
        toolsCtx.put("consumer_id", consumerId);
        toolsCtx.put("bridge", this);
        try {
            boolean ok = consumer.equals(new Object[]{"exec", consumerArgs, out, toolsCtx});
            if (!ok) {
                setErr(out, "abi_mismatch", "consumer rejected 4-element tools exec ABI");
            }
        } finally {
            try { consumer.equals(new Object[]{"close"}); } catch (Throwable ignored) {}
            releaseConsumerLeases(consumerId);
        }
        out.put("host_id", hostId);
    }

    private void handleAssembleBegin(Map args, Map out) {
        int totalBytes = parseInt(argString(args, "total_bytes", "0"), 0);
        if (totalBytes <= 0 || totalBytes > MAX_UPLOAD_BYTES) {
            setErr(out, "invalid_argument", "total_bytes must be between 1 and " + MAX_UPLOAD_BYTES);
            return;
        }
        String expectedSha = argString(args, "sha256", "").trim().toLowerCase();
        if (expectedSha.length() > 0 && !isHex64(expectedSha)) {
            setErr(out, "invalid_argument", "sha256 must be 64 hex characters");
            return;
        }
        String purpose = argString(args, "purpose", "jar").trim();
        long now = System.currentTimeMillis();
        String uploadId = "upl_" + randomHex(8);
        synchronized (uploads) {
            pruneUploadsLocked(now);
            if (uploads.size() >= MAX_UPLOAD_SESSIONS) {
                setErr(out, "too_many_uploads", "maximum concurrent upload sessions (" + MAX_UPLOAD_SESSIONS + ") reached");
                return;
            }
            uploads.put(uploadId, new Object[]{
                new ByteArrayOutputStream(Math.min(totalBytes, 65536)),
                new Integer(totalBytes),
                expectedSha,
                new Long(now + UPLOAD_TTL_MS),
                purpose
            });
        }
        out.put("ok", "1");
        out.put("upload_id", uploadId);
        out.put("total_bytes", String.valueOf(totalBytes));
        out.put("received_bytes", "0");
    }

    private void handleAssembleAppend(Map args, Map out) {
        String uploadId = argString(args, "upload_id", "").trim();
        if (uploadId.length() == 0) {
            setErr(out, "invalid_argument", "upload_id is required");
            return;
        }
        byte[] chunk;
        Object rawChunk = args.get("chunk");
        if (rawChunk != null) {
            if (!(rawChunk instanceof byte[])) {
                setErr(out, "invalid_argument", "chunk must be raw byte[]");
                return;
            }
            chunk = (byte[]) rawChunk;
            if (chunk.length == 0) {
                setErr(out, "invalid_argument", "chunk must not be empty");
                return;
            }
            if (chunk.length > MAX_CHUNK_BYTES) {
                setErr(out, "payload_too_large", "chunk exceeds 262144 byte limit (" + chunk.length + " bytes)");
                return;
            }
        } else {
            String b64 = argString(args, "chunk_b64", "").trim();
            if (b64.length() == 0) {
                setErr(out, "invalid_argument", "upload_id and chunk bytes are required");
                return;
            }
            chunk = decodeChunkBase64(b64, MAX_CHUNK_BYTES, out);
            if (chunk == null) return;
        }
        long now = System.currentTimeMillis();
        int received;
        int expected;
        synchronized (uploads) {
            pruneUploadsLocked(now);
            Object[] sess = (Object[]) uploads.get(uploadId);
            if (sess == null) {
                setErr(out, "handle_not_found", "upload session not found or expired: " + uploadId);
                return;
            }
            ByteArrayOutputStream buf = (ByteArrayOutputStream) sess[0];
            expected = ((Integer) sess[1]).intValue();
            if (chunk.length > expected - buf.size() || chunk.length > MAX_UPLOAD_BYTES - buf.size()) {
                setErr(out, "payload_too_large", "uploaded bytes exceed declared total_bytes");
                return;
            }
            buf.write(chunk, 0, chunk.length);
            sess[3] = new Long(now + UPLOAD_TTL_MS);
            received = buf.size();
        }
        out.put("ok", "1");
        out.put("upload_id", uploadId);
        out.put("received_bytes", String.valueOf(received));
        out.put("total_bytes", String.valueOf(expected));
    }

    private void handleAssembleAbort(Map args, Map out) {
        String uploadId = argString(args, "upload_id", "").trim();
        boolean removed;
        synchronized (uploads) {
            removed = uploads.remove(uploadId) != null;
        }
        out.put("ok", "1");
        out.put("aborted", removed ? "1" : "0");
    }

    private void handleAssembleStatus(Map args, Map out) {
        String uploadId = argString(args, "upload_id", "").trim();
        synchronized (uploads) {
            pruneUploadsLocked(System.currentTimeMillis());
            Object[] sess = (Object[]) uploads.get(uploadId);
            if (sess == null) {
                setErr(out, "handle_not_found", "upload session not found or expired: " + uploadId);
                return;
            }
            ByteArrayOutputStream buf = (ByteArrayOutputStream) sess[0];
            out.put("ok", "1");
            out.put("upload_id", uploadId);
            out.put("received_bytes", String.valueOf(buf.size()));
            out.put("total_bytes", String.valueOf(sess[1]));
            out.put("purpose", String.valueOf(sess[4]));
        }
    }

    private byte[] takeUploadBytes(String uploadId) {
        if (uploadId == null || uploadId.length() == 0) return null;
        synchronized (uploads) {
            pruneUploadsLocked(System.currentTimeMillis());
            Object[] sess = (Object[]) uploads.remove(uploadId);
            if (sess == null) return null;
            byte[] data = ((ByteArrayOutputStream) sess[0]).toByteArray();
            int expected = ((Integer) sess[1]).intValue();
            String expectedSha = (String) sess[2];
            if (data.length != expected) return null;
            if (expectedSha != null && expectedSha.length() > 0 && !expectedSha.equalsIgnoreCase(hexEncode(sha256(data)))) {
                return null;
            }
            return data;
        }
    }

    private void pruneUploadsLocked(long now) {
        Iterator it = uploads.entrySet().iterator();
        while (it.hasNext()) {
            Map.Entry e = (Map.Entry) it.next();
            Object[] sess = (Object[]) e.getValue();
            if (((Long) sess[3]).longValue() < now) {
                it.remove();
            }
        }
    }

    private void listJarEntries(List outList) {
        synchronized (jarHandles) {
            for (Iterator it = jarHandles.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                Object[] meta = (Object[]) e.getValue();
                Map item = new LinkedHashMap();
                item.put("jar_id", String.valueOf(e.getKey()));
                item.put("mode", String.valueOf(meta[1]));
                item.put("label", String.valueOf(meta[2]));
                item.put("path", String.valueOf(meta[3]));
                item.put("sha256", String.valueOf(meta[4]));
                item.put("size_bytes", String.valueOf(meta[5]));
                item.put("class_count", String.valueOf(meta[6]));
                item.put("resource_count", String.valueOf(meta[7]));
                item.put("main_class", String.valueOf(meta[8]));
                item.put("multi_release", String.valueOf(meta[9]));
                item.put("parent_kind", String.valueOf(meta[10]));
                item.put("parent_jar_id", String.valueOf(meta[11]));
                item.put("loaded_at_ms", String.valueOf(meta[12]));
                outList.add(item);
            }
        }
    }

    private void listJarLoaders(List outList) {
        synchronized (jarHandles) {
            for (Iterator it = jarHandles.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                Object[] meta = (Object[]) e.getValue();
                if (meta == null || meta.length < 4 || !(meta[0] instanceof ClassLoader)) continue;
                outList.add(new Object[]{
                    String.valueOf(e.getKey()),
                    String.valueOf(meta[2]),
                    String.valueOf(meta[1]),
                    String.valueOf(meta[3]),
                    meta[0]
                });
            }
        }
    }

    private boolean removeJarEntry(String jarId, boolean force, Map out) {
        Object[] target;
        synchronized (jarHandles) {
            target = (Object[]) jarHandles.get(jarId);
            if (target == null) {
                setErr(out, "handle_not_found", "JAR handle not found on host " + hostId + ": " + jarId);
                return false;
            }
            if (!force) {
                for (Iterator it = jarHandles.entrySet().iterator(); it.hasNext();) {
                    Map.Entry e = (Map.Entry) it.next();
                    String otherId = String.valueOf(e.getKey());
                    if (otherId.equals(jarId)) continue;
                    Object[] meta = (Object[]) e.getValue();
                    if (meta.length > 11 && refListContains(String.valueOf(meta[11]), jarId)) {
                        setErr(out, "handle_in_use", "JAR handle " + jarId + " is referenced as parent by " + otherId);
                        return false;
                    }
                }
            }
            jarHandles.remove(jarId);
        }
        try {
            Object loaderObj = target[0];
            if (loaderObj != null) {
                loaderObj.equals(new Object[]{"jar_close"});
            }
        } catch (Throwable ignored) {}
        out.put("ok", "1");
        out.put("jar_id", jarId);
        out.put("mode", String.valueOf(target[1]));
        out.put("path", String.valueOf(target[3]));
        out.put("unloaded", "1");
        return true;
    }

    private static boolean refListContains(String rawRef, String targetId) {
        if (rawRef == null || targetId == null || rawRef.length() == 0) return false;
        List ids = splitJarIds(rawRef);
        for (int i = 0; i < ids.size(); i++) {
            if (targetId.equals(ids.get(i))) return true;
        }
        return false;
    }

    private static List splitJarIds(String raw) {
        List out = new ArrayList();
        if (raw == null) return out;
        String[] parts = raw.split("[,\\r\\n]+");
        for (int i = 0; i < parts.length; i++) {
            String item = parts[i].trim();
            if (item.length() > 0 && !out.contains(item)) {
                out.add(item);
            }
        }
        return out;
    }

    private boolean resolveParentLoader(String kind, String ref, Object[] outHolder, Object[] errHolder) {
        String k = kind == null ? "tccl" : kind.trim().toLowerCase();
        if (k.length() == 0 || "tccl".equals(k) || "target_tccl".equals(k)) {
            ClassLoader tccl = Thread.currentThread().getContextClassLoader();
            outHolder[0] = tccl != null ? tccl : getClass().getClassLoader();
            return true;
        }
        if ("target_system".equals(k) || "system".equals(k)) {
            ClassLoader sys = ClassLoader.getSystemClassLoader();
            outHolder[0] = sys != null ? sys : getClass().getClassLoader();
            return true;
        }
        if ("jdk_only".equals(k)) {
            outHolder[0] = resolveJdkOnlyParent();
            return true;
        }
        if ("jar".equals(k) || "jars".equals(k)) {
            List ids = splitJarIds(ref);
            if (ids.isEmpty()) {
                errHolder[0] = "invalid_argument:" + ("jars".equals(k) ? "parent.jar_ids is required" : "parent.jar_id is required");
                return false;
            }
            List delegatesList = new ArrayList();
            for (int i = 0; i < ids.size(); i++) {
                String singleId = (String) ids.get(i);
                Object[] entry;
                synchronized (jarHandles) {
                    entry = (Object[]) jarHandles.get(singleId);
                }
                if (entry == null || !(entry[0] instanceof ClassLoader)) {
                    errHolder[0] = "handle_not_found:JAR handle not found on host " + hostId + ": " + singleId;
                    return false;
                }
                if (entry.length > 4 && "disk".equals(String.valueOf(entry[1]))) {
                    String expectedSha = entry[4] != null ? String.valueOf(entry[4]).trim().toLowerCase() : "";
                    File diskFile = new File(String.valueOf(entry[3]));
                    String liveSha = diskFile.isFile() ? fileSha256Hex(diskFile) : "";
                    if (liveSha.length() == 0 || (expectedSha.length() > 0 && !expectedSha.equals(liveSha))) {
                        errHolder[0] = "jar_digest_mismatch:disk JAR file changed since load (expected " + expectedSha + ", got " + liveSha + ")";
                        return false;
                    }
                }
                delegatesList.add(entry[0]);
            }
            if (delegatesList.size() == 1) {
                outHolder[0] = delegatesList.get(0);
                return true;
            }
            ClassLoader[] delegates = (ClassLoader[]) delegatesList.toArray(new ClassLoader[delegatesList.size()]);
            ClassLoader firstParent = safeLoaderParent(delegates[0]);
            outHolder[0] = new JavaCodeExecHostPlugin(firstParent, delegates);
            return true;
        }
        if ("loader".equals(k)) {
            String wantId = ref == null ? "" : ref.trim();
            if (wantId.length() == 0) {
                errHolder[0] = "invalid_argument:parent.loader_id is required";
                return false;
            }
            if (BOOTSTRAP_LOADER_ID.equals(wantId)) {
                outHolder[0] = resolveJdkOnlyParent();
                return true;
            }
            ClassLoader found = findLoaderById(wantId);
            if (found == null) {
                errHolder[0] = "loader_not_found:ClassLoader not found: " + wantId;
                return false;
            }
            outHolder[0] = found;
            return true;
        }
        errHolder[0] = "invalid_argument:unsupported parent.kind " + k;
        return false;
    }

    private ClassLoader findLoaderById(String wantId) {
        IdentityHashMap all = new IdentityHashMap();
        synchronized (jarHandles) {
            for (Iterator it = jarHandles.values().iterator(); it.hasNext();) {
                Object[] meta = (Object[]) it.next();
                if (meta != null && meta.length > 0 && meta[0] instanceof ClassLoader) {
                    addLoaderChain((ClassLoader) meta[0], all);
                }
            }
        }
        try {
            Method m = ClassLoader.class.getMethod("getPlatformClassLoader", new Class[0]);
            Object pl = m.invoke(null, new Object[0]);
            if (pl instanceof ClassLoader) addLoaderChain((ClassLoader) pl, all);
        } catch (Throwable ignored) {}
        try {
            ClassLoader sys = ClassLoader.getSystemClassLoader();
            if (sys != null) addLoaderChain(sys, all);
        } catch (Throwable ignored) {}
        addLoaderChain(getClass().getClassLoader(), all);
        addLoaderChain(this, all);
        synchronized (layers) {
            for (Iterator it = layers.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                if (String.valueOf(e.getKey()).startsWith("__sha__:")) continue;
                Object layerObj = e.getValue();
                if (layerObj != null) {
                    addLoaderChain(layerObj.getClass().getClassLoader(), all);
                }
            }
        }
        try {
            ClassLoader currTccl = Thread.currentThread().getContextClassLoader();
            if (currTccl != null) addLoaderChain(currTccl, all);
        } catch (Throwable ignored) {}
        List threads = collectAllThreads();
        for (int i = 0; i < threads.size(); i++) {
            Thread t = (Thread) threads.get(i);
            ClassLoader tccl = null;
            try { tccl = t.getContextClassLoader(); } catch (Throwable ignored) {}
            if (tccl != null) {
                addLoaderChain(tccl, all);
                discoverWebAppLoadersFromLoader(tccl, all);
            }
        }
        discoverShutdownHookLoaders(all);

        for (Iterator it = all.keySet().iterator(); it.hasNext();) {
            ClassLoader cl = (ClassLoader) it.next();
            if (wantId.equals(computeLoaderId(cl))) {
                return cl;
            }
        }
        return null;
    }

    private static void addLoaderChain(ClassLoader cl, IdentityHashMap all) {
        ClassLoader cur = cl;
        for (int i = 0; cur != null && i < 64; i++) {
            if (all.containsKey(cur)) break;
            all.put(cur, Boolean.TRUE);
            cur = safeLoaderParent(cur);
        }
    }

    private static void discoverWebAppLoadersFromLoader(ClassLoader cl, IdentityHashMap all) {
        try {
            Method flc = ClassLoader.class.getDeclaredMethod("findLoadedClass", new Class[]{String.class});
            flc.setAccessible(true);
            Object clClsObj = flc.invoke(cl, new Object[]{"org.springframework.web.context.ContextLoader"});
            if (clClsObj instanceof Class) {
                Field f = ((Class) clClsObj).getDeclaredField("currentContext");
                f.setAccessible(true);
                Object ac = f.get(null);
                if (ac != null) {
                    ClassLoader acl = ac.getClass().getClassLoader();
                    if (acl != null) addLoaderChain(acl, all);
                }
            }
        } catch (Throwable ignored) {}
    }

    private static void discoverShutdownHookLoaders(IdentityHashMap all) {
        try {
            Class ash = Class.forName("java.lang.ApplicationShutdownHooks", false, null);
            Field f = ash.getDeclaredField("hooks");
            f.setAccessible(true);
            Object hooks = f.get(null);
            if (hooks instanceof Map) {
                Iterator it = ((Map) hooks).keySet().iterator();
                while (it.hasNext()) {
                    Object hook = it.next();
                    if (hook == null || hook.getClass().getName().indexOf("SpringApplicationShutdownHook") < 0) continue;
                    Object ctxs = getFieldByName(hook, "contexts");
                    if (ctxs instanceof java.util.Collection) {
                        Iterator cit = ((java.util.Collection) ctxs).iterator();
                        while (cit.hasNext()) {
                            Object ac = cit.next();
                            if (ac == null) continue;
                            ClassLoader acl = ac.getClass().getClassLoader();
                            if (acl != null) addLoaderChain(acl, all);
                        }
                    }
                }
            }
        } catch (Throwable ignored) {}
    }

    private static Object getFieldByName(Object obj, String fieldName) {
        Class cls = obj.getClass();
        for (int depth = 0; cls != null && depth < 8; depth++) {
            try {
                Field f = cls.getDeclaredField(fieldName);
                f.setAccessible(true);
                return f.get(obj);
            } catch (NoSuchFieldException ignored) {
                cls = cls.getSuperclass();
            } catch (Throwable ignored) {
                return null;
            }
        }
        return null;
    }

    private static List collectAllThreads() {
        Map byId = new HashMap();
        try {
            ThreadGroup g = Thread.currentThread().getThreadGroup();
            while (g != null && g.getParent() != null) g = g.getParent();
            if (g != null) {
                int cap = Math.max(64, g.activeCount() * 2 + 32);
                Thread[] buf = new Thread[cap];
                int n = g.enumerate(buf, true);
                for (int i = 0; i < n; i++) {
                    if (buf[i] != null) byId.put(new Long(buf[i].getId()), buf[i]);
                }
            }
        } catch (Throwable ignored) {}
        try {
            Map traces = Thread.getAllStackTraces();
            Iterator it = traces.keySet().iterator();
            while (it.hasNext()) {
                Thread t = (Thread) it.next();
                if (t != null) byId.put(new Long(t.getId()), t);
            }
        } catch (Throwable ignored) {}
        return new ArrayList(byId.values());
    }

    private static ClassLoader safeLoaderParent(ClassLoader cl) {
        if (cl == null) return null;
        try { return cl.getParent(); } catch (Throwable ignored) { return null; }
    }

    private static String computeLoaderId(ClassLoader cl) {
        if (cl == null) return BOOTSTRAP_LOADER_ID;
        int hash = System.identityHashCode(cl);
        ClassLoader p = safeLoaderParent(cl);
        int parentHash = p != null ? System.identityHashCode(p) : 0;
        return cl.getClass().getName() + "@" + Integer.toHexString(hash) + ":" + Integer.toHexString(parentHash);
    }

    private static String buildInspectorCapabilitiesJson() {
        boolean hasThreadMXBean = false;
        boolean hasDeadlock = false;
        boolean hasLockDetails = false;
        boolean hasCpuTime = false;
        try {
            ThreadMXBean tb = ManagementFactory.getThreadMXBean();
            if (tb != null) {
                hasThreadMXBean = true;
                Class tc = tb.getClass();
                hasDeadlock = hasMethod(tc, "findDeadlockedThreads", new Class[0])
                        || hasMethod(tc, "findMonitorDeadlockedThreads", new Class[0]);
                hasLockDetails = hasMethod(tc, "getThreadInfo",
                        new Class[]{long[].class, Boolean.TYPE, Boolean.TYPE});
                try {
                    hasCpuTime = tb.isThreadCpuTimeSupported() && tb.isThreadCpuTimeEnabled();
                } catch (Throwable ignored) {}
            }
        } catch (Throwable ignored) {}

        boolean hasDiagCmd = probeDiagnosticCommand();
        boolean hasHeapDump = probeHeapDump();
        boolean clClassesReadable = probeFieldAccessible(ClassLoader.class, "classes");
        boolean threadLocalsReadable = probeFieldAccessible(Thread.class, "threadLocals");
        boolean hasModuleApi = hasMethod(Class.class, "getModule", new Class[0]);
        boolean moduleRestricted = hasModuleApi && (!clClassesReadable || !threadLocalsReadable);

        StringBuffer sb = new StringBuffer(256);
        sb.append('{');
        sb.append("\"thread_mxbean\":").append(hasThreadMXBean);
        sb.append(",\"deadlock_detection\":").append(hasDeadlock);
        sb.append(",\"lock_details\":").append(hasLockDetails);
        sb.append(",\"thread_cpu_time\":").append(hasCpuTime);
        sb.append(",\"diagnostic_command\":").append(hasDiagCmd);
        sb.append(",\"heap_dump\":").append(hasHeapDump);
        sb.append(",\"module_access_restricted\":").append(moduleRestricted);
        sb.append(",\"classloader_classes_readable\":").append(clClassesReadable);
        sb.append(",\"thread_locals_readable\":").append(threadLocalsReadable);
        sb.append('}');
        return sb.toString();
    }

    private static boolean probeDiagnosticCommand() {
        try {
            MBeanServer server = ManagementFactory.getPlatformMBeanServer();
            ObjectName name = new ObjectName(DIAG_CMD_NAME);
            if (!server.isRegistered(name)) return false;
            MBeanInfo info = server.getMBeanInfo(name);
            if (info == null) return false;
            MBeanOperationInfo[] ops = info.getOperations();
            if (ops == null) return false;
            for (int i = 0; i < ops.length; i++) {
                if ("gcClassHistogram".equals(ops[i].getName())) return true;
            }
        } catch (Throwable ignored) {}
        return false;
    }

    private static boolean probeHeapDump() {
        try {
            MBeanServer server = ManagementFactory.getPlatformMBeanServer();
            ObjectName name = new ObjectName(HOTSPOT_DIAG_NAME);
            if (server.isRegistered(name)) return true;
        } catch (Throwable ignored) {}
        try {
            Class.forName(HOTSPOT_DIAG_IFACE, false, ManagementFactory.class.getClassLoader());
            return true;
        } catch (Throwable ignored) {}
        return false;
    }

    private static boolean probeFieldAccessible(Class owner, String fieldName) {
        try {
            Field f = owner.getDeclaredField(fieldName);
            f.setAccessible(true);
            return true;
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static boolean hasMethod(Class owner, String name, Class[] params) {
        try {
            owner.getMethod(name, params);
            return true;
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static ClassLoader resolveJdkOnlyParent() {
        try {
            Method m = ClassLoader.class.getMethod("getPlatformClassLoader", new Class[0]);
            Object pl = m.invoke(null, new Object[0]);
            if (pl instanceof ClassLoader) return (ClassLoader) pl;
        } catch (Throwable ignored) {}
        ClassLoader cl = ClassLoader.getSystemClassLoader();
        while (cl != null && cl.getParent() != null) {
            cl = cl.getParent();
        }
        return cl;
    }

    // ==================== Cross-plugin tools bridge ====================

    private void handleToolsBridge(String action, Map args, Map out) {
        String a = action == null ? "" : action.trim().toLowerCase();
        String toolId = argString(args, "tool_id", "").trim();
        if ("has".equals(a)) {
            boolean exists;
            synchronized (toolProviders) {
                exists = toolProviders.containsKey(toolId);
            }
            out.put("ok", "1");
            out.put("tool_id", toolId);
            out.put("available", exists ? "1" : "0");
            return;
        }
        if ("status".equals(a)) {
            List providersList = new ArrayList();
            synchronized (toolProviders) {
                for (Iterator it = toolProviders.entrySet().iterator(); it.hasNext();) {
                    Map.Entry e = (Map.Entry) it.next();
                    String tid = String.valueOf(e.getKey());
                    Map pMeta = (Map) ((Object[]) e.getValue())[1];
                    Map item = new LinkedHashMap();
                    item.put("tool_id", tid);
                    item.put("lease_count", String.valueOf(countLeasesForTool(tid)));
                    if (pMeta != null) item.putAll(pMeta);
                    providersList.add(item);
                }
            }
            List leaseList = new ArrayList();
            synchronized (toolLeases) {
                for (Iterator it = toolLeases.entrySet().iterator(); it.hasNext();) {
                    Map.Entry e = (Map.Entry) it.next();
                    Object[] l = (Object[]) e.getValue();
                    Map item = new LinkedHashMap();
                    item.put("lease_id", String.valueOf(e.getKey()));
                    item.put("tool_id", String.valueOf(l[0]));
                    item.put("consumer_id", String.valueOf(l[1]));
                    item.put("acquired_at_ms", String.valueOf(l[2]));
                    leaseList.add(item);
                }
            }
            out.put("ok", "1");
            out.put("providers", providersList);
            out.put("leases", leaseList);
            out.put("active_leases", String.valueOf(leaseList.size()));
            return;
        }
        if ("describe".equals(a)) {
            Object provider = getProvider(toolId);
            if (provider == null) {
                setErr(out, "tool_not_available", "tool provider not registered: " + toolId);
                return;
            }
            provider.equals(new Object[]{"tool_describe", out});
            return;
        }
        if ("acquire".equals(a)) {
            String consumerId = argString(args, "consumer_id", "external").trim();
            if (consumerId.length() == 0) consumerId = "external";
            Object provider = getProvider(toolId);
            if (provider == null) {
                setErr(out, "tool_not_available", "tool provider not registered: " + toolId);
                return;
            }
            Map initOut = new LinkedHashMap();
            provider.equals(new Object[]{"tool_init", consumerId, args, initOut});
            if ("0".equals(argString(initOut, "ok", "1"))) {
                out.putAll(initOut);
                return;
            }
            String leaseId = "lease_" + randomHex(8);
            synchronized (toolLeases) {
                toolLeases.put(leaseId, new Object[]{toolId, consumerId, new Long(System.currentTimeMillis()), new ArrayList()});
            }
            out.put("ok", "1");
            out.put("lease_id", leaseId);
            out.put("tool_id", toolId);
            out.put("consumer_id", consumerId);
            return;
        }
        if ("invoke".equals(a)) {
            String leaseId = argString(args, "lease_id", "").trim();
            String subAction = argString(args, "tool_action", "").trim();
            if (subAction.length() == 0) subAction = argString(args, "invoke_action", "").trim();
            Map callArgs = args.get("call_args") instanceof Map ? (Map) args.get("call_args") : args;
            String consumerId = "external";
            if (leaseId.length() > 0) {
                synchronized (toolLeases) {
                    Object[] l = (Object[]) toolLeases.get(leaseId);
                    if (l == null) {
                        setErr(out, "handle_not_found", "tool lease not found on host " + hostId + ": " + leaseId);
                        return;
                    }
                    toolId = String.valueOf(l[0]);
                    consumerId = String.valueOf(l[1]);
                }
            }
            Object provider = getProvider(toolId);
            if (provider == null) {
                setErr(out, "tool_not_available", "tool provider not registered: " + toolId);
                return;
            }
            provider.equals(new Object[]{"tool_call", leaseId, consumerId, subAction, callArgs, out});
            if (leaseId.length() > 0) {
                recordLeaseHandle(leaseId, out);
            }
            return;
        }
        if ("release".equals(a)) {
            String leaseId = argString(args, "lease_id", "").trim();
            boolean released = releaseSingleLease(leaseId);
            out.put("ok", "1");
            out.put("lease_id", leaseId);
            out.put("released", released ? "1" : "0");
            return;
        }
        if ("consumer_unloaded".equals(a)) {
            String consumerId = argString(args, "consumer_id", "").trim();
            int reclaimed = releaseConsumerLeases(consumerId);
            out.put("ok", "1");
            out.put("consumer_id", consumerId);
            out.put("reclaimed", String.valueOf(reclaimed));
            return;
        }
        setErr(out, "invalid_action", "unsupported tools bridge action: " + a);
    }

    private Object getProvider(String toolId) {
        synchronized (toolProviders) {
            Object[] entry = (Object[]) toolProviders.get(toolId);
            return entry != null ? entry[0] : null;
        }
    }

    private int countLeasesForTool(String toolId) {
        int n = 0;
        synchronized (toolLeases) {
            for (Iterator it = toolLeases.values().iterator(); it.hasNext();) {
                Object[] l = (Object[]) it.next();
                if (toolId.equals(String.valueOf(l[0]))) n++;
            }
        }
        return n;
    }

    private void recordLeaseHandle(String leaseId, Map out) {
        String[] keys = new String[]{"lib_id", "fn_id", "mem_id", "str_id"};
        synchronized (toolLeases) {
            Object[] l = (Object[]) toolLeases.get(leaseId);
            if (l == null) return;
            List owned = (List) l[3];
            for (int i = 0; i < keys.length; i++) {
                String hid = argString(out, keys[i], "").trim();
                if (hid.length() > 0 && !owned.contains(hid)) owned.add(hid);
            }
        }
    }

    private boolean releaseSingleLease(String leaseId) {
        Object[] l;
        synchronized (toolLeases) {
            l = (Object[]) toolLeases.remove(leaseId);
        }
        if (l == null) return false;
        Object provider = getProvider(String.valueOf(l[0]));
        if (provider != null) {
            try { provider.equals(new Object[]{"tool_release_lease", leaseId, l[3]}); } catch (Throwable ignored) {}
        }
        return true;
    }

    private int releaseConsumerLeases(String consumerId) {
        if (consumerId == null || consumerId.length() == 0) return 0;
        List ids = new ArrayList();
        synchronized (toolLeases) {
            for (Iterator it = toolLeases.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                Object[] l = (Object[]) e.getValue();
                if (consumerId.equals(String.valueOf(l[1]))) {
                    ids.add(String.valueOf(e.getKey()));
                }
            }
        }
        int count = 0;
        for (int i = 0; i < ids.size(); i++) {
            if (releaseSingleLease((String) ids.get(i))) count++;
        }
        return count;
    }

    private boolean unregisterTool(String toolId, boolean force, Map out) {
        int active = countLeasesForTool(toolId);
        if (active > 0 && !force) {
            setErr(out, "handle_in_use", "tool provider " + toolId + " has " + active + " active consumer lease(s); pass force=true to override");
            return false;
        }
        if (active > 0 && force) {
            List ids = new ArrayList();
            synchronized (toolLeases) {
                for (Iterator it = toolLeases.entrySet().iterator(); it.hasNext();) {
                    Map.Entry e = (Map.Entry) it.next();
                    Object[] l = (Object[]) e.getValue();
                    if (toolId.equals(String.valueOf(l[0]))) ids.add(String.valueOf(e.getKey()));
                }
            }
            for (int i = 0; i < ids.size(); i++) releaseSingleLease((String) ids.get(i));
        }
        synchronized (toolProviders) {
            toolProviders.remove(toolId);
        }
        out.put("ok", "1");
        out.put("reclaimed_leases", String.valueOf(active));
        return true;
    }

    private void closeHost() {
        if (uploads != null) {
            synchronized (uploads) { uploads.clear(); }
        }
        if (toolLeases != null) {
            List leaseIds;
            synchronized (toolLeases) { leaseIds = new ArrayList(toolLeases.keySet()); }
            for (int i = 0; i < leaseIds.size(); i++) releaseSingleLease((String) leaseIds.get(i));
        }
        if (toolProviders != null) {
            List provs;
            synchronized (toolProviders) {
                provs = new ArrayList(toolProviders.values());
                toolProviders.clear();
            }
            for (int i = 0; i < provs.size(); i++) {
                try { ((Object[]) provs.get(i))[0].equals(new Object[]{"tool_close"}); } catch (Throwable ignored) {}
            }
        }
        if (jarHandles != null) {
            List jIds;
            synchronized (jarHandles) { jIds = new ArrayList(jarHandles.keySet()); }
            for (int i = 0; i < jIds.size(); i++) removeJarEntry((String) jIds.get(i), true, new LinkedHashMap());
        }
        if (layers != null) {
            List vals;
            synchronized (layers) {
                vals = new ArrayList(layers.entrySet());
                layers.clear();
            }
            for (int i = 0; i < vals.size(); i++) {
                Map.Entry e = (Map.Entry) vals.get(i);
                if (String.valueOf(e.getKey()).startsWith("__sha__:")) continue;
                try { e.getValue().equals(new Object[]{"close"}); } catch (Throwable ignored) {}
            }
        }
        if (tempDirs != null) {
            List dirs;
            synchronized (tempDirs) {
                dirs = new ArrayList(tempDirs);
                tempDirs.clear();
            }
            for (int i = 0; i < dirs.size(); i++) {
                deleteRecursive((File) dirs.get(i));
            }
        }
    }

    private static void deleteRecursive(File f) {
        if (f == null || !f.exists()) return;
        if (f.isDirectory()) {
            File[] kids = f.listFiles();
            if (kids != null) {
                for (int i = 0; i < kids.length; i++) deleteRecursive(kids[i]);
            }
        }
        if (!f.delete()) {
            try { f.deleteOnExit(); } catch (Throwable ignored) {}
        }
    }

    // ==================== Canonical Path & Allowed Roots Helpers ====================

    private static String extractAllowedRoots(Map args) {
        if (args == null) return "";
        Object v = args.get("allowed_roots");
        if (v == null) return "";
        if (v instanceof List) {
            List l = (List) v;
            StringBuffer sb = new StringBuffer();
            for (int i = 0; i < l.size(); i++) {
                Object item = l.get(i);
                if (item == null) continue;
                if (sb.length() > 0) sb.append('\n');
                sb.append(stringVal(item));
            }
            return sb.toString();
        }
        return stringVal(v);
    }

    private static boolean hasAllowedRoots(String allowedRootsRaw) {
        if (allowedRootsRaw == null) return false;
        String[] lines = allowedRootsRaw.split("\\r?\\n");
        for (int i = 0; i < lines.length; i++) {
            if (lines[i].trim().length() > 0) return true;
        }
        return false;
    }

    private static boolean isExplicitAbsolutePath(String p) {
        if (p == null) return false;
        String s = p.trim();
        if (s.length() == 0) return false;
        if (s.startsWith("/") || s.startsWith("\\\\")) return true;
        if (s.length() >= 3 && Character.isLetter(s.charAt(0)) && s.charAt(1) == ':'
                && (s.charAt(2) == '\\' || s.charAt(2) == '/')) {
            return true;
        }
        return new File(s).isAbsolute();
    }

    private static boolean nioIsSymbolicLink(File f) {
        if (NIO_FILE_TO_PATH != null && NIO_FILES_IS_SYMLINK != null && f != null) {
            try {
                Object p = NIO_FILE_TO_PATH.invoke(f, new Object[0]);
                return Boolean.TRUE.equals(NIO_FILES_IS_SYMLINK.invoke(null, new Object[]{p}));
            } catch (Throwable ignored) {}
        }
        return false;
    }

    private static String tryRealOrCanonicalExisting(File f) {
        if (f == null) return null;
        if (NIO_FILE_TO_PATH != null && NIO_PATH_TO_REAL != null) {
            try {
                Object p = NIO_FILE_TO_PATH.invoke(f, new Object[0]);
                Object real = NIO_PATH_TO_REAL.invoke(p, new Object[]{NIO_EMPTY_LINK_OPTS});
                if (real != null) return real.toString();
            } catch (Throwable ignored) {
                return null;
            }
        }
        if (!f.exists()) return null;
        try {
            return f.getCanonicalPath();
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static String joinAndCanonicalizeTail(String baseReal, List tail) {
        File reb = new File(baseReal);
        for (int i = 0; i < tail.size(); i++) {
            reb = new File(reb, (String) tail.get(i));
        }
        try {
            return reb.getCanonicalPath();
        } catch (Throwable t) {
            return null;
        }
    }

    private static String canonicalizePath(String rawPath) {
        if (rawPath == null) return null;
        String trimmed = rawPath.trim();
        if (trimmed.length() == 0 || trimmed.indexOf('\0') >= 0) return null;
        File f = new File(trimmed).getAbsoluteFile();
        String direct = tryRealOrCanonicalExisting(f);
        if (direct != null) return trimTrailingPathSep(direct);
        if (nioIsSymbolicLink(f)) return null;
        List tail = new ArrayList();
        File cur = f;
        while (true) {
            String name = cur.getName();
            File parent = cur.getParentFile();
            if (parent == null) {
                try {
                    return trimTrailingPathSep(f.getCanonicalPath());
                } catch (Throwable t) {
                    return null;
                }
            }
            if (name != null && name.length() > 0) {
                tail.add(0, name);
            }
            cur = parent;
            String ancReal = tryRealOrCanonicalExisting(cur);
            if (ancReal != null) {
                String joined = joinAndCanonicalizeTail(ancReal, tail);
                return joined != null ? trimTrailingPathSep(joined) : null;
            }
            if (nioIsSymbolicLink(cur)) {
                return null;
            }
        }
    }

    private static String trimTrailingPathSep(String p) {
        if (p == null || p.length() == 0) return p;
        while (p.length() > 1 && (p.endsWith("/") || p.endsWith("\\"))) {
            if (p.length() == 3 && Character.isLetter(p.charAt(0)) && p.charAt(1) == ':') {
                break;
            }
            if (p.length() == 2 && p.charAt(0) == '\\' && p.charAt(1) == '\\') {
                break;
            }
            p = p.substring(0, p.length() - 1);
        }
        return p;
    }

    private static boolean pathWithinRoot(String canonTarget, String canonRoot) {
        if (canonTarget == null || canonRoot == null || canonTarget.length() == 0 || canonRoot.length() == 0) {
            return false;
        }
        String t = trimTrailingPathSep(canonTarget);
        String r = trimTrailingPathSep(canonRoot);
        boolean isWin = (File.separatorChar == '\\');
        String cmpT = isWin ? t.toLowerCase(Locale.ENGLISH) : t;
        String cmpR = isWin ? r.toLowerCase(Locale.ENGLISH) : r;
        if (cmpT.equals(cmpR)) return true;
        String prefix = (cmpR.endsWith("/") || cmpR.endsWith("\\")) ? cmpR : (cmpR + File.separator);
        return cmpT.startsWith(prefix);
    }

    private static String canonicalizeWithinAllowedRoots(String rawPath, String allowedRootsRaw) {
        if (rawPath == null) return null;
        if (hasAllowedRoots(allowedRootsRaw) && !isExplicitAbsolutePath(rawPath)) {
            return null;
        }
        String canonTarget = canonicalizePath(rawPath);
        if (canonTarget == null) return null;
        if (!hasAllowedRoots(allowedRootsRaw)) return canonTarget;
        String[] lines = allowedRootsRaw.split("\\r?\\n");
        for (int i = 0; i < lines.length; i++) {
            String line = lines[i].trim();
            if (line.length() == 0) continue;
            String canonRoot = canonicalizePath(line);
            if (canonRoot == null) continue;
            if (pathWithinRoot(canonTarget, canonRoot)) {
                return canonTarget;
            }
        }
        return null;
    }

    // ==================== Probe & Utility Helpers ====================

    private static int parseTargetMajor(String classVer) {
        if (classVer == null || classVer.length() == 0) return 52;
        int dot = classVer.indexOf('.');
        String head = dot > 0 ? classVer.substring(0, dot) : classVer;
        return parseInt(head.trim(), 52);
    }

    private static String detectBits(String osArch) {
        String prop = System.getProperty("sun.arch.data.model", "").trim();
        if ("32".equals(prop) || "64".equals(prop)) return prop;
        String lower = osArch == null ? "" : osArch.toLowerCase();
        if (lower.indexOf("64") >= 0) return "64";
        return "32";
    }

    private static String detectPid() {
        try {
            Class ph = Class.forName("java.lang.ProcessHandle");
            Method current = ph.getMethod("current", new Class[0]);
            Object handle = current.invoke(null, new Object[0]);
            Method pid = ph.getMethod("pid", new Class[0]);
            Object v = pid.invoke(handle, new Object[0]);
            if (v != null) return String.valueOf(v);
        } catch (Throwable ignored) {}
        try {
            String name = ManagementFactory.getRuntimeMXBean().getName();
            if (name != null) {
                int at = name.indexOf('@');
                if (at > 0) return name.substring(0, at);
                return name;
            }
        } catch (Throwable ignored) {}
        return "";
    }

    private static File selectStagingDir(String explicitPath, String allowedRootsRaw, String tmpDir, String workDir) {
        List candidates = new ArrayList();
        boolean restricted = hasAllowedRoots(allowedRootsRaw);
        if (explicitPath != null && explicitPath.length() > 0) {
            String canon = restricted ? canonicalizeWithinAllowedRoots(explicitPath, allowedRootsRaw) : canonicalizePath(explicitPath);
            if (restricted && canon == null) {
                return null;
            }
            candidates.add(new File(canon != null ? canon : explicitPath));
        }
        if (restricted) {
            String[] lines = allowedRootsRaw.split("\\r?\\n");
            for (int i = 0; i < lines.length; i++) {
                String line = lines[i].trim();
                if (line.length() == 0) continue;
                String canonRoot = canonicalizePath(line);
                if (canonRoot != null) {
                    candidates.add(new File(canonRoot));
                }
            }
        } else {
            if (tmpDir != null && tmpDir.trim().length() > 0) {
                String cTmp = canonicalizePath(tmpDir.trim());
                candidates.add(new File(cTmp != null ? cTmp : tmpDir.trim()));
            }
            if (workDir != null && workDir.trim().length() > 0) {
                String cWork = canonicalizePath(workDir.trim());
                candidates.add(new File(cWork != null ? cWork : workDir.trim()));
            }
        }
        for (int i = 0; i < candidates.size(); i++) {
            File f = (File) candidates.get(i);
            if (f.isDirectory() && probeWritable(f)) return f;
        }
        if (!candidates.isEmpty()) return (File) candidates.get(0);
        return null;
    }

    private static boolean probeWritable(File dir) {
        if (dir == null || !dir.isDirectory()) return false;
        File probe = null;
        try {
            probe = File.createTempFile("noone-probe-", ".tmp", dir);
            FileOutputStream fos = new FileOutputStream(probe);
            fos.write(new byte[]{1});
            fos.close();
            return true;
        } catch (Throwable t) {
            return false;
        } finally {
            if (probe != null) probe.delete();
        }
    }

    private static String detectNoExec(File dir, String osName) {
        if (dir == null) return "unknown";
        String osLower = osName == null ? "" : osName.toLowerCase();
        if (osLower.indexOf("linux") < 0) return "unknown";
        String target = canonicalizePath(dir.getPath());
        if (target == null) target = dir.getAbsolutePath();
        File mountInfo = new File("/proc/self/mountinfo");
        if (mountInfo.isFile() && mountInfo.canRead()) {
            String res = scanMountFile("/proc/self/mountinfo", target, true);
            if (!"unknown".equals(res)) return res;
        }
        File mounts = new File("/proc/mounts");
        if (mounts.isFile() && mounts.canRead()) {
            String res = scanMountFile("/proc/mounts", target, false);
            if (!"unknown".equals(res)) return res;
        }
        return "unknown";
    }

    private static String scanMountFile(String path, String target, boolean mountInfo) {
        File f = new File(path);
        if (!f.canRead()) return "unknown";
        BufferedReader br = null;
        int bestLen = -1;
        String bestResult = "unknown";
        try {
            br = new BufferedReader(new InputStreamReader(new FileInputStream(f), "UTF-8"));
            String line;
            while ((line = br.readLine()) != null) {
                String mp = null;
                String opts = null;
                if (mountInfo) {
                    String[] parts = line.split(" ");
                    if (parts.length >= 6) {
                        mp = unescapeMountPath(parts[4]);
                        opts = parts[5];
                        int sep = line.indexOf(" - ");
                        if (sep > 0) {
                            String[] after = line.substring(sep + 3).split(" ");
                            if (after.length >= 3) opts = opts + "," + after[2];
                        }
                    }
                } else {
                    String[] parts = line.split(" ");
                    if (parts.length >= 4) {
                        mp = unescapeMountPath(parts[1]);
                        opts = parts[3];
                    }
                }
                if (mp == null || opts == null) continue;
                boolean match = "/".equals(mp) ? target.startsWith("/") : (target.equals(mp) || target.startsWith(mp + "/"));
                if (match && mp.length() > bestLen) {
                    bestLen = mp.length();
                    bestResult = hasMountFlag(opts, "noexec") ? "1" : "0";
                }
            }
        } catch (Throwable ignored) {
        } finally {
            if (br != null) { try { br.close(); } catch (Throwable ignored) {} }
        }
        return bestResult;
    }

    private static boolean hasMountFlag(String opts, String flag) {
        String[] tokens = opts.split(",");
        for (int i = 0; i < tokens.length; i++) {
            if (flag.equals(tokens[i].trim())) return true;
        }
        return false;
    }

    private static String unescapeMountPath(String s) {
        if (s.indexOf('\\') < 0) return s;
        StringBuffer sb = new StringBuffer();
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c == '\\' && i + 3 < s.length()) {
                try {
                    sb.append((char) Integer.parseInt(s.substring(i + 1, i + 4), 8));
                    i += 3;
                    continue;
                } catch (Throwable ignored) {}
            }
            sb.append(c);
        }
        return sb.toString();
    }

    private static String fileSha256Hex(File f) {
        FileInputStream fis = null;
        try {
            MessageDigest md = MessageDigest.getInstance("SHA-256");
            fis = new FileInputStream(f);
            byte[] buf = new byte[8192];
            int n;
            while ((n = fis.read(buf)) >= 0) {
                if (n > 0) md.update(buf, 0, n);
            }
            return hexEncode(md.digest());
        } catch (Throwable t) {
            return "";
        } finally {
            if (fis != null) {
                try { fis.close(); } catch (Throwable ignored) {}
            }
        }
    }

    private static byte[] sha256(byte[] data) {
        try {
            return MessageDigest.getInstance("SHA-256").digest(data);
        } catch (Exception e) {
            throw new RuntimeException(e);
        }
    }

    private static boolean constantTimeEquals(byte[] a, byte[] b) {
        if (a == null || b == null || a.length != b.length) return false;
        int diff = 0;
        for (int i = 0; i < a.length; i++) diff |= (a[i] ^ b[i]);
        return diff == 0;
    }

    private static String randomHex(int nBytes) {
        byte[] buf = new byte[nBytes];
        new SecureRandom().nextBytes(buf);
        return hexEncode(buf);
    }

    private static String hexEncode(byte[] b) {
        StringBuffer sb = new StringBuffer(b.length * 2);
        for (int i = 0; i < b.length; i++) {
            int v = b[i] & 0xff;
            sb.append(HEX.charAt(v >>> 4));
            sb.append(HEX.charAt(v & 0x0f));
        }
        return sb.toString();
    }

    private static boolean isHex64(String s) {
        if (s == null || s.length() != 64) return false;
        for (int i = 0; i < 64; i++) {
            char c = s.charAt(i);
            boolean ok = (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F');
            if (!ok) return false;
        }
        return true;
    }

    private static int base64Val(char c) {
        if (c >= 'A' && c <= 'Z') return c - 'A';
        if (c >= 'a' && c <= 'z') return c - 'a' + 26;
        if (c >= '0' && c <= '9') return c - '0' + 52;
        if (c == '+') return 62;
        if (c == '/') return 63;
        return -1;
    }

    private static byte[] decodeChunkBase64(String text, int maxBytes, Map out) {
        int n = text.length();
        int sig = 0;
        int pad = 0;
        boolean padSeen = false;
        for (int i = 0; i < n; i++) {
            char c = text.charAt(i);
            if (c == ' ' || c == '\t' || c == '\r' || c == '\n') continue;
            if (c == '=') {
                padSeen = true;
                pad++;
                if (pad > 2) {
                    setErr(out, "invalid_argument", "invalid base64 padding");
                    return null;
                }
                continue;
            }
            if (padSeen || base64Val(c) < 0) {
                setErr(out, "invalid_argument", "invalid base64 chunk");
                return null;
            }
            sig++;
        }
        if (sig == 0 || ((sig + pad) % 4) != 0 || (sig % 4) == 1) {
            setErr(out, "invalid_argument", "invalid base64 chunk length");
            return null;
        }
        long outLen = ((long) sig / 4L) * 3L + (sig % 4 == 2 ? 1L : (sig % 4 == 3 ? 2L : 0L));
        if (outLen <= 0L) {
            setErr(out, "invalid_argument", "empty base64 chunk");
            return null;
        }
        if (outLen > (long) maxBytes) {
            setErr(out, "payload_too_large", "chunk exceeds 262144 byte limit (" + outLen + " bytes)");
            return null;
        }
        byte[] decoded = new byte[(int) outLen];
        int[] quad = new int[4];
        int q = 0;
        int op = 0;
        for (int i = 0; i < n; i++) {
            char c = text.charAt(i);
            if (c == ' ' || c == '\t' || c == '\r' || c == '\n') continue;
            if (c == '=') break;
            quad[q++] = base64Val(c);
            if (q == 4) {
                decoded[op++] = (byte) ((quad[0] << 2) | (quad[1] >> 4));
                decoded[op++] = (byte) ((quad[1] << 4) | (quad[2] >> 2));
                decoded[op++] = (byte) ((quad[2] << 6) | quad[3]);
                q = 0;
            }
        }
        if (q == 2) {
            decoded[op++] = (byte) ((quad[0] << 2) | (quad[1] >> 4));
        } else if (q == 3) {
            decoded[op++] = (byte) ((quad[0] << 2) | (quad[1] >> 4));
            decoded[op++] = (byte) ((quad[1] << 4) | (quad[2] >> 2));
        }
        return decoded;
    }

    private static byte[] bytesArg(Map args, String key) {
        Object v = args.get(key);
        if (v instanceof byte[]) return (byte[]) v;
        return null;
    }

    private static String argString(Map args, String key, String def) {
        Object v = args.get(key);
        if (v == null) return def;
        if (v instanceof byte[]) {
            try { return new String((byte[]) v, "UTF-8"); } catch (Throwable t) { return new String((byte[]) v); }
        }
        return String.valueOf(v);
    }

    private static String stringVal(Object v) {
        if (v == null) return "";
        if (v instanceof byte[]) {
            try { return new String((byte[]) v, "UTF-8"); } catch (Throwable t) { return new String((byte[]) v); }
        }
        return String.valueOf(v);
    }

    private static int parseInt(String s, int def) {
        try { return Integer.parseInt(s.trim()); } catch (Throwable t) { return def; }
    }

    private static void setErr(Map out, String code, String msg) {
        out.put("ok", "0");
        out.put("error_code", code);
        out.put("error_message", msg == null ? code : msg);
    }
}
