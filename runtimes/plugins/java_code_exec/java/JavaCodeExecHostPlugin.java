import java.io.BufferedReader;
import java.io.ByteArrayOutputStream;
import java.io.DataOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.FilterOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.InputStreamReader;
import java.io.OutputStream;
import java.io.PrintStream;
import java.lang.instrument.ClassFileTransformer;
import java.lang.instrument.Instrumentation;
import java.lang.ref.WeakReference;
import java.lang.management.ManagementFactory;
import java.lang.management.RuntimeMXBean;
import java.lang.management.ThreadMXBean;
import java.lang.reflect.AccessibleObject;
import java.lang.reflect.Array;
import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.net.URL;
import java.security.MessageDigest;
import java.security.ProtectionDomain;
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
 * Java Code Execution resident shared host plugin (java.code_exec.host v1.0.0) for Java 5+.
 *
 * Single top-level class, Java 1.5 source/target (major 49.0), zero inner/anonymous/synthetic classes.
 */
public final class JavaCodeExecHostPlugin extends ClassLoader implements ClassFileTransformer {

    private static final int MAX_UPLOAD_SESSIONS = 4;
    private static final int MAX_UPLOAD_BYTES = 16 * 1024 * 1024;
    private static final int MAX_CHUNK_BYTES = 262144;
    private static final long UPLOAD_TTL_MS = 10L * 60L * 1000L;
    private static final int MAX_LAYER_PAYLOAD_BYTES = 262144;
    private static final int MAX_OBJECT_HANDLES = 256;
    private static final long OBJECT_HANDLE_TTL_MS = 10L * 60L * 1000L;
    private static final int MAX_STREAM_CAPTURE_BYTES = 256 * 1024;
    private static final String HEX = "0123456789abcdef";
    private static final String BOOTSTRAP_LOADER_ID = "bootstrap@0:0";
    private static final String DIAG_CMD_NAME = "com.sun.management:type=DiagnosticCommand";
    private static final String HOTSPOT_DIAG_NAME = "com.sun.management:type=HotSpotDiagnostic";
    private static final String HOTSPOT_DIAG_IFACE = "com.sun.management.HotSpotDiagnosticMXBean";

    private static final Method NIO_FILE_TO_PATH;
    private static final Method NIO_PATH_TO_REAL;
    private static final Method NIO_FILES_IS_SYMLINK;
    private static final Object NIO_EMPTY_LINK_OPTS;
    private static volatile boolean initStateHandlesResolved;
    private static volatile int initStateMode;
    private static volatile Object initStateSunUnsafe;
    private static volatile Method initStateSunMethod;
    private static volatile Object initStateJdkUnsafe;
    private static volatile Method initStateJdkMethod;
    private static volatile Object initStateInternalUnsafe;
    private static volatile Object initStateShouldBeInitializedHandle;
    private static volatile Method initStateInvokeWithArguments;
    private static volatile boolean filterOutUnsafeResolved;
    private static volatile Object filterOutUnsafe;
    private static volatile long filterOutOffset;
    private static volatile Method filterOutGetObject;
    private static volatile Method filterOutPutObject;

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
    private final Map objectHandles = new LinkedHashMap(64, 0.75f, true);
    private final Object streamLock = new Object();
    private final InheritableThreadLocal streamSlotLocal = new InheritableThreadLocal();
    private int activeStreamCaptures = 0;
    private PrintStream origSysOut;
    private PrintStream origSysErr;
    private PrintStream wrapSysOut;
    private PrintStream wrapSysErr;
    private Object outRouterObj;
    private Object errRouterObj;
    private Class streamRouterClass;
    private final Object runtimeControlLock = new Object();
    private String runtimeControlKind = "none";
    private Object runtimeInstrumentation = null;
    private long runtimeJvmtiEnvPtr = 0L;
    private String runtimeControlChannel = "";
    private final Map runtimeControlCapabilities = new LinkedHashMap();
    private final Class captureTargetClass;
    private final byte[][] captureResultHolder;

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
        this.captureTargetClass = null;
        this.captureResultHolder = null;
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
        this.captureTargetClass = null;
        this.captureResultHolder = null;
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
        this.captureTargetClass = null;
        this.captureResultHolder = null;
    }

    JavaCodeExecHostPlugin(Class captureTargetClass, byte[][] captureResultHolder) {
        super();
        this.hostId = null;
        this.layers = null;
        this.uploads = null;
        this.jarHandles = null;
        this.toolProviders = null;
        this.toolLeases = null;
        this.tempDirs = null;
        this.compositeDelegates = null;
        this.captureTargetClass = captureTargetClass;
        this.captureResultHolder = captureResultHolder;
    }

    public byte[] transform(ClassLoader loader, String className, Class classBeingRedefined,
            ProtectionDomain protectionDomain, byte[] classfileBuffer) {
        if (captureTargetClass != null && captureResultHolder != null && classfileBuffer != null) {
            boolean matched = (classBeingRedefined == captureTargetClass);
            if (!matched && classBeingRedefined == null && className != null) {
                String targetInternal = captureTargetClass.getName().replace('.', '/');
                if (targetInternal.equals(className) && loader == captureTargetClass.getClassLoader()) {
                    matched = true;
                }
            }
            if (matched) {
                byte[] copy = new byte[classfileBuffer.length];
                System.arraycopy(classfileBuffer, 0, copy, 0, classfileBuffer.length);
                captureResultHolder[0] = copy;
            }
        }
        return null;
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
        if (("register_jar".equals(cmd) || "register_jar_handle".equals(cmd)) && ctx.length >= 3 && ctx[2] instanceof Object[]) {
            Object[] meta = normalizeJarHandleEntry((Object[]) ctx[2]);
            synchronized (jarHandles) {
                jarHandles.put(stringVal(ctx[1]), meta);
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
        if (("list_jars".equals(cmd) || "list_jar_handles".equals(cmd)) && ctx.length >= 2 && ctx[1] instanceof List) {
            listJarEntries((List) ctx[1]);
            return true;
        }
        if ("list_jar_loaders".equals(cmd) && ctx.length >= 2 && ctx[1] instanceof List) {
            listJarLoaders((List) ctx[1]);
            return true;
        }
        if ("resolve_parent_loader".equals(cmd)) {
            if (ctx.length >= 6 && ctx[4] instanceof Object[] && ctx[5] instanceof Object[]) {
                return resolveParentLoader(stringVal(ctx[1]), stringVal(ctx[2]), stringVal(ctx[3]),
                        (Object[]) ctx[4], (Object[]) ctx[5]);
            }
            if (ctx.length >= 5 && ctx[3] instanceof Object[] && ctx[4] instanceof Object[]) {
                return resolveParentLoader(stringVal(ctx[1]), stringVal(ctx[2]), (Object[]) ctx[3], (Object[]) ctx[4]);
            }
            return false;
        }
        if ("check_jar_allowed_roots".equals(cmd) && ctx.length >= 4 && ctx[3] instanceof Object[]) {
            return checkTransitiveJarAllowedRoots(stringVal(ctx[1]), stringVal(ctx[2]), (Object[]) ctx[3]);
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
        if ("register_object_handle".equals(cmd) && ctx.length >= 5 && ctx[4] instanceof Object[]) {
            return registerObjectHandle(ctx[1], stringVal(ctx[2]), stringVal(ctx[3]), (Object[]) ctx[4]);
        }
        if ("resolve_object_handle".equals(cmd) && ctx.length >= 4 && ctx[2] instanceof Object[] && ctx[3] instanceof Object[]) {
            return resolveObjectHandle(stringVal(ctx[1]), (Object[]) ctx[2], (Object[]) ctx[3]);
        }
        if ("stream_capture_write".equals(cmd) && ctx.length >= 5) {
            handleStreamCaptureWrite(ctx);
            return true;
        }
        if ("stream_capture_flush".equals(cmd) && ctx.length >= 2) {
            handleStreamCaptureFlush(ctx);
            return true;
        }
        if ("stream_capture_create".equals(cmd) && ctx.length >= 2 && ctx[1] instanceof Object[]) {
            return createStreamCapture((Object[]) ctx[1]);
        }
        if ("stream_capture_bind".equals(cmd) && ctx.length >= 2) {
            streamSlotLocal.set(ctx[1]);
            return true;
        }
        if ("stream_capture_unbind".equals(cmd) && ctx.length >= 2) {
            if (streamSlotLocal.get() == ctx[1]) streamSlotLocal.remove();
            return true;
        }
        if ("stream_capture_finish".equals(cmd) && ctx.length >= 3 && ctx[1] instanceof Object[] && ctx[2] instanceof Object[]) {
            return finishStreamCapture((Object[]) ctx[1], (Object[]) ctx[2]);
        }
        if ("get_runtime_control".equals(cmd) && ctx.length >= 2 && ctx[1] instanceof Object[]) {
            return getRuntimeControl((Object[]) ctx[1]);
        }
        if ("set_runtime_control".equals(cmd) && ctx.length >= 2) {
            String kind = stringVal(ctx[1]);
            Object instObj = ctx.length >= 3 ? ctx[2] : null;
            long jvmtiPtr = (ctx.length >= 4 && ctx[3] instanceof Number) ? ((Number) ctx[3]).longValue() : 0L;
            Map meta = (ctx.length >= 5 && ctx[4] instanceof Map) ? (Map) ctx[4] : null;
            return setRuntimeControl(kind, instObj, jvmtiPtr, meta);
        }
        if ("capture_class_bytecode".equals(cmd) && ctx.length >= 3 && ctx[1] instanceof Class && ctx[2] instanceof Object[]) {
            return captureClassBytecode((Class) ctx[1], (Object[]) ctx[2]);
        }
        if ("jpms_open".equals(cmd) && ctx.length >= 5) {
            Object target = ctx[1];
            String pkgName = ctx[2] != null ? stringVal(ctx[2]) : "";
            Object opener = ctx[3];
            return handleJpmsOpen(target, pkgName, opener, ctx[4]);
        }
        if ("get_tool_provider".equals(cmd) && ctx.length >= 3 && ctx[2] instanceof Object[]) {
            Object[] holder = (Object[]) ctx[2];
            if (holder.length > 0) {
                holder[0] = getProvider(stringVal(ctx[1]));
                return holder[0] != null;
            }
            return false;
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
        boolean hasJakartaServlet = isClassAvailable("jakarta.servlet.ServletContext");
        boolean hasJavaxServlet = isClassAvailable("javax.servlet.ServletContext");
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
        int activeObjectHandles;
        synchronized (objectHandles) {
            purgeObjectHandlesLocked(System.currentTimeMillis());
            activeObjectHandles = objectHandles.size();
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
        out.put("jakarta_servlet", hasJakartaServlet ? "1" : "0");
        out.put("javax_servlet", hasJavaxServlet ? "1" : "0");
        out.put("tmp_dir", tmpDir);
        out.put("work_dir", workDir);
        out.put("staging_dir", stagingPath);
        out.put("staging_writable", writable ? "1" : "0");
        out.put("staging_noexec", noExec);
        out.put("jna_status", jnaStatus);
        boolean ffmSupported = major >= 66 && isClassAvailable("java.lang.foreign.Linker");
        boolean ffmPermitted = ffmSupported && probeFfmNativeAccess();
        String ffmStatus = ffmPermitted ? "available" : (ffmSupported ? "restricted" : "unsupported");
        synchronized (toolProviders) {
            Object[] ffm = (Object[]) toolProviders.get("ffm");
            if (ffm != null) {
                ffmStatus = ffmPermitted ? "installed" : "restricted";
            }
        }
        out.put("ffm_supported", ffmSupported ? "1" : "0");
        out.put("ffm_available", ffmPermitted ? "1" : "0");
        out.put("ffm_status", ffmStatus);
        out.put("active_jars", String.valueOf(activeJars));
        out.put("active_object_handles", String.valueOf(activeObjectHandles));
        out.put("active_uploads", String.valueOf(activeUploads));
        out.put("active_jna_handles", String.valueOf(jnaHandles));
        out.put("active_tool_leases", String.valueOf(activeLeases));
        out.put("helper_staged", helperStaged ? "1" : "0");
        out.put("hung_exec_threads", String.valueOf(hungExecThreads));
    }

    private static boolean probeFfmNativeAccess() {
        try {
            Class linkerCls = Class.forName("java.lang.foreign.Linker");
            linkerCls.getMethod("nativeLinker", new Class[0]).invoke(null, new Object[0]);
            return true;
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static boolean isClassAvailable(String className) {
        ClassLoader tccl = null;
        ClassLoader hostLoader = JavaCodeExecHostPlugin.class.getClassLoader();
        ClassLoader systemLoader = null;
        try { tccl = Thread.currentThread().getContextClassLoader(); } catch (Throwable ignored) {}
        try { systemLoader = ClassLoader.getSystemClassLoader(); } catch (Throwable ignored) {}
        ClassLoader[] loaders = new ClassLoader[]{tccl, hostLoader, systemLoader};
        for (int i = 0; i < loaders.length; i++) {
            try {
                if (Class.forName(className, false, loaders[i]) != null) return true;
            } catch (Throwable ignored) {}
        }
        return false;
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
        } else if ("java.code_exec.ffm.adapter".equals(layerId)) {
            Object ffmProvider = getProvider("ffm");
            unregisterTool("ffm", true, new LinkedHashMap());
            if (ffmProvider != null) {
                try { ffmProvider.equals(new Object[]{"tool_close"}); } catch (Throwable ignored) {}
            }
            removeUploadsByPurpose("ffm");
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
        int activeObjectHandles;
        synchronized (objectHandles) {
            purgeObjectHandlesLocked(System.currentTimeMillis());
            activeObjectHandles = objectHandles.size();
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
        out.put("active_object_handles", String.valueOf(activeObjectHandles));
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

    private static Object[] normalizeJarHandleEntry(Object[] entry) {
        if (entry != null && entry.length > 11) {
            entry[11] = normalizeJarIdCsv(entry[11]);
        }
        return entry;
    }

    private static String normalizeJarIdCsv(Object raw) {
        if (raw == null) return "";
        List ids = new ArrayList();
        if (raw instanceof List) {
            List rawList = (List) raw;
            for (int i = 0; i < rawList.size(); i++) {
                List part = splitJarIds(stringVal(rawList.get(i)));
                for (int j = 0; j < part.size(); j++) {
                    if (!ids.contains(part.get(j))) ids.add(part.get(j));
                }
            }
        } else if (raw instanceof Object[]) {
            Object[] rawArray = (Object[]) raw;
            for (int i = 0; i < rawArray.length; i++) {
                List part = splitJarIds(stringVal(rawArray[i]));
                for (int j = 0; j < part.size(); j++) {
                    if (!ids.contains(part.get(j))) ids.add(part.get(j));
                }
            }
        } else {
            ids = splitJarIds(stringVal(raw));
        }
        StringBuffer out = new StringBuffer();
        for (int i = 0; i < ids.size(); i++) {
            if (i > 0) out.append(',');
            out.append(String.valueOf(ids.get(i)));
        }
        return out.toString();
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

    private boolean checkTransitiveJarAllowedRoots(String jarId, String allowedRootsRaw, Object[] errHolder) {
        if (!hasAllowedRoots(allowedRootsRaw)) return true;
        List initialIds = splitJarIds(jarId);
        ArrayList visited = new ArrayList();
        for (int i = 0; i < initialIds.size(); i++) {
            if (!checkTransitiveJarAllowedRootsNode(String.valueOf(initialIds.get(i)), allowedRootsRaw,
                    errHolder, visited, 0)) {
                return false;
            }
        }
        return true;
    }

    private boolean checkTransitiveJarAllowedRootsNode(String singleId, String allowedRootsRaw,
            Object[] errHolder, ArrayList visited, int depth) {
        if (singleId == null || singleId.length() == 0 || visited.contains(singleId)) return true;
        if (depth > 16) {
            if (errHolder != null && errHolder.length > 0) {
                errHolder[0] = "path_not_allowed:JAR parent chain exceeds depth limit: " + singleId;
            }
            return false;
        }
        visited.add(singleId);
        Object[] entry;
        synchronized (jarHandles) {
            entry = (Object[]) jarHandles.get(singleId);
        }
        if (entry == null) return true;
        if (entry.length > 3 && "disk".equals(String.valueOf(entry[1]))) {
            String diskPath = String.valueOf(entry[3]);
            if (canonicalizeWithinAllowedRoots(diskPath, allowedRootsRaw) == null) {
                if (errHolder != null && errHolder.length > 0) {
                    errHolder[0] = "path_not_allowed:disk JAR path outside allowed_roots: " + singleId;
                }
                return false;
            }
        }
        if (entry.length > 0 && entry[0] instanceof ClassLoader) {
            if (!checkLoaderAncestorsAllowedRoots((ClassLoader) entry[0], allowedRootsRaw, errHolder)) {
                return false;
            }
        }
        if (entry.length > 11 && entry[11] != null) {
            List parentIds = splitJarIds(stringVal(entry[11]));
            for (int i = 0; i < parentIds.size(); i++) {
                if (!checkTransitiveJarAllowedRootsNode(String.valueOf(parentIds.get(i)), allowedRootsRaw,
                        errHolder, visited, depth + 1)) {
                    return false;
                }
            }
        }
        return true;
    }

    private boolean checkLoaderAncestorsAllowedRoots(ClassLoader loader, String allowedRootsRaw, Object[] errHolder) {
        if (loader == null || !hasAllowedRoots(allowedRootsRaw)) return true;
        ArrayList visited = new ArrayList();
        return checkLoaderAncestorsAllowedRootsNode(loader, allowedRootsRaw, errHolder, visited, 0);
    }

    private boolean checkLoaderAncestorsAllowedRootsNode(ClassLoader loader, String allowedRootsRaw,
            Object[] errHolder, ArrayList visited, int depth) {
        if (loader == null) return true;
        if (visited.contains(loader)) return true;
        if (depth >= 16) {
            if (errHolder != null && errHolder.length > 0) {
                errHolder[0] = "path_not_allowed:ClassLoader parent chain exceeds depth limit";
            }
            return false;
        }
        visited.add(loader);
        String diskPath = jarLoaderDiskPath(loader);
        if (diskPath != null && canonicalizeWithinAllowedRoots(diskPath, allowedRootsRaw) == null) {
            if (errHolder != null && errHolder.length > 0) {
                errHolder[0] = "path_not_allowed:disk JAR loader outside allowed_roots: " + loader.getClass().getName();
            }
            return false;
        }
        Object[] matchedEntry = null;
        synchronized (jarHandles) {
            for (Iterator it = jarHandles.values().iterator(); it.hasNext();) {
                Object[] meta = (Object[]) it.next();
                if (meta != null && meta.length > 0 && meta[0] == loader) {
                    matchedEntry = meta;
                    break;
                }
            }
        }
        if (matchedEntry != null && matchedEntry.length > 3 && "disk".equals(String.valueOf(matchedEntry[1]))) {
            String metaDiskPath = String.valueOf(matchedEntry[3]);
            if (canonicalizeWithinAllowedRoots(metaDiskPath, allowedRootsRaw) == null) {
                if (errHolder != null && errHolder.length > 0) {
                    errHolder[0] = "path_not_allowed:disk JAR loader outside allowed_roots: " + String.valueOf(matchedEntry[2]);
                }
                return false;
            }
        }
        ClassLoader parent = safeLoaderParent(loader);
        if (!checkLoaderAncestorsAllowedRootsNode(parent, allowedRootsRaw, errHolder, visited, depth + 1)) {
            return false;
        }
        Object[] delegates = compositeDelegatesOf(loader);
        for (int i = 0; delegates != null && i < delegates.length; i++) {
            if (delegates[i] instanceof ClassLoader
                    && !checkLoaderAncestorsAllowedRootsNode((ClassLoader) delegates[i], allowedRootsRaw,
                            errHolder, visited, depth + 1)) {
                return false;
            }
        }
        return true;
    }

    private static String jarLoaderDiskPath(ClassLoader loader) {
        try {
            Class cls = loader.getClass();
            Field modeField = findDeclaredField(cls, "mode");
            Field zipField = findDeclaredField(cls, "diskZip");
            Field idField = findDeclaredField(cls, "jarId");
            if (modeField == null || zipField == null || idField == null) return null;
            modeField.setAccessible(true);
            zipField.setAccessible(true);
            Object mode = modeField.get(loader);
            if (!"disk".equals(String.valueOf(mode))) return null;
            Object zip = zipField.get(loader);
            if (zip == null) return "";
            Method getName = zip.getClass().getMethod("getName", new Class[0]);
            Object name = getName.invoke(zip, new Object[0]);
            return name == null ? "" : String.valueOf(name);
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static Object[] compositeDelegatesOf(ClassLoader loader) {
        try {
            Field f = findDeclaredField(loader.getClass(), "compositeDelegates");
            if (f == null) return null;
            f.setAccessible(true);
            Object v = f.get(loader);
            if (v instanceof ClassLoader[]) return (ClassLoader[]) v;
            if (v instanceof Object[]) return (Object[]) v;
        } catch (Throwable ignored) {}
        return null;
    }

    private static Field findDeclaredField(Class cls, String name) {
        Class cur = cls;
        while (cur != null && cur != Object.class) {
            try {
                return cur.getDeclaredField(name);
            } catch (NoSuchFieldException ignored) {
                cur = cur.getSuperclass();
            } catch (Throwable ignored) {
                return null;
            }
        }
        return null;
    }

    private boolean resolveParentLoader(String kind, String ref, Object[] outHolder, Object[] errHolder) {
        return resolveParentLoader(kind, ref, "", outHolder, errHolder);
    }

    private boolean resolveParentLoader(String kind, String ref, String allowedRootsRaw,
            Object[] outHolder, Object[] errHolder) {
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
                if (hasAllowedRoots(allowedRootsRaw)
                        && !checkTransitiveJarAllowedRoots(singleId, allowedRootsRaw, errHolder)) {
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
            if (hasAllowedRoots(allowedRootsRaw)
                    && !checkLoaderAncestorsAllowedRoots(found, allowedRootsRaw, errHolder)) {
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
                Class contextLoaderClass = (Class) clClsObj;
                if (checkClassInitializedState(contextLoaderClass) == 1) {
                    Field f = contextLoaderClass.getDeclaredField("currentContext");
                    f.setAccessible(true);
                    Object ac = f.get(null);
                    if (ac != null) {
                        ClassLoader acl = ac.getClass().getClassLoader();
                        if (acl != null) addLoaderChain(acl, all);
                    }
                }
            }
        } catch (Throwable ignored) {}
    }

    private static int checkClassInitializedState(Class cls) {
        if (cls == null || cls.isPrimitive() || cls.isArray()) return 1;
        ensureClassInitStateHandles();
        int mode = initStateMode;
        if (mode == 1) {
            int st = invokeShouldBeInitialized(initStateSunMethod, initStateSunUnsafe, cls);
            if (st >= 0) return st;
        } else if (mode == 2) {
            int st = invokeShouldBeInitialized(initStateJdkMethod, initStateJdkUnsafe, cls);
            if (st >= 0) return st;
        } else if (mode == 3) {
            int st = invokeShouldBeInitializedHandle(cls);
            if (st >= 0) return st;
        }
        return -1;
    }

    private static void ensureClassInitStateHandles() {
        if (initStateHandlesResolved) return;
        synchronized (JavaCodeExecHostPlugin.class) {
            if (initStateHandlesResolved) return;
            try {
                try {
                    Class sunUnsafeClass = Class.forName("sun.misc.Unsafe", false, null);
                    Field f = sunUnsafeClass.getDeclaredField("theUnsafe");
                    f.setAccessible(true);
                    Object unsafe = f.get(null);
                    if (unsafe != null) {
                        Method m = sunUnsafeClass.getMethod("shouldBeInitialized", new Class[]{Class.class});
                        Object res = m.invoke(unsafe, new Object[]{JavaCodeExecHostPlugin.class});
                        if (res instanceof Boolean) {
                            initStateSunUnsafe = unsafe;
                            initStateSunMethod = m;
                            initStateMode = 1;
                            return;
                        }
                    }
                } catch (Throwable ignored) {}

                try {
                    Class jdkUnsafeClass = Class.forName("jdk.internal.misc.Unsafe", false, null);
                    Field f = jdkUnsafeClass.getDeclaredField("theUnsafe");
                    f.setAccessible(true);
                    Object unsafe = f.get(null);
                    if (unsafe != null) {
                        Method m = jdkUnsafeClass.getMethod("shouldBeInitialized", new Class[]{Class.class});
                        m.setAccessible(true);
                        Object res = m.invoke(unsafe, new Object[]{JavaCodeExecHostPlugin.class});
                        if (res instanceof Boolean) {
                            initStateJdkUnsafe = unsafe;
                            initStateJdkMethod = m;
                            initStateMode = 2;
                            return;
                        }
                    }
                } catch (Throwable ignored) {}

                try {
                    Class sunUnsafeClass = Class.forName("sun.misc.Unsafe", false, null);
                    Field uf = sunUnsafeClass.getDeclaredField("theUnsafe");
                    uf.setAccessible(true);
                    Object sunUnsafe = uf.get(null);
                    if (sunUnsafe != null) {
                        Method baseM = sunUnsafeClass.getMethod("staticFieldBase", new Class[]{Field.class});
                        Method offsetM = sunUnsafeClass.getMethod("staticFieldOffset", new Class[]{Field.class});
                        Method getObjM = sunUnsafeClass.getMethod("getObject", new Class[]{Object.class, Long.TYPE});
                        Object internalUnsafe = readStaticObjectViaUnsafe(
                                sunUnsafe, baseM, offsetM, getObjM, sunUnsafeClass, "theInternalUnsafe");
                        Class lookupClass = Class.forName("java.lang.invoke.MethodHandles$Lookup", false, null);
                        Object lookup = readStaticObjectViaUnsafe(
                                sunUnsafe, baseM, offsetM, getObjM, lookupClass, "IMPL_LOOKUP");
                        if (internalUnsafe != null && lookup != null) {
                            Class methodTypeClass = Class.forName("java.lang.invoke.MethodType", false, null);
                            Method methodTypeMethod = methodTypeClass.getMethod(
                                    "methodType", new Class[]{Class.class, Class[].class});
                            Object methodType = methodTypeMethod.invoke(
                                    null, new Object[]{Boolean.TYPE, new Class[]{Class.class}});
                            Method findVirtual = lookupClass.getMethod(
                                    "findVirtual", new Class[]{Class.class, String.class, methodTypeClass});
                            Object handle = findVirtual.invoke(
                                    lookup, new Object[]{internalUnsafe.getClass(), "shouldBeInitialized", methodType});
                            Class methodHandleClass = Class.forName("java.lang.invoke.MethodHandle", false, null);
                            Method invokeWithArgs = methodHandleClass.getMethod(
                                    "invokeWithArguments", new Class[]{Object[].class});
                            Object res = invokeWithArgs.invoke(
                                    handle, new Object[]{new Object[]{internalUnsafe, JavaCodeExecHostPlugin.class}});
                            if (res instanceof Boolean) {
                                initStateInternalUnsafe = internalUnsafe;
                                initStateShouldBeInitializedHandle = handle;
                                initStateInvokeWithArguments = invokeWithArgs;
                                initStateMode = 3;
                                return;
                            }
                        }
                    }
                } catch (Throwable ignored) {}
                initStateMode = 0;
            } catch (Throwable ignored) {
                initStateMode = 0;
            } finally {
                initStateHandlesResolved = true;
            }
        }
    }

    private static Object readStaticObjectViaUnsafe(Object unsafe, Method baseM, Method offsetM,
            Method getObjM, Class owner, String fieldName) throws Throwable {
        Field f = owner.getDeclaredField(fieldName);
        Object base = baseM.invoke(unsafe, new Object[]{f});
        Object off = offsetM.invoke(unsafe, new Object[]{f});
        return getObjM.invoke(unsafe, new Object[]{base, off});
    }

    private static int invokeShouldBeInitialized(Method m, Object unsafe, Class cls) {
        if (m == null || unsafe == null) return -1;
        try {
            Object res = m.invoke(unsafe, new Object[]{cls});
            if (res instanceof Boolean) {
                return ((Boolean) res).booleanValue() ? 0 : 1;
            }
        } catch (Throwable ignored) {}
        return -1;
    }

    private static int invokeShouldBeInitializedHandle(Class cls) {
        Object handle = initStateShouldBeInitializedHandle;
        Object internalUnsafe = initStateInternalUnsafe;
        Method invokeWithArgs = initStateInvokeWithArguments;
        if (handle == null || internalUnsafe == null || invokeWithArgs == null) return -1;
        try {
            Object res = invokeWithArgs.invoke(
                    handle, new Object[]{new Object[]{internalUnsafe, cls}});
            if (res instanceof Boolean) {
                return ((Boolean) res).booleanValue() ? 0 : 1;
            }
        } catch (Throwable ignored) {}
        return -1;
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

    private boolean getRuntimeControl(Object[] outHolder) {
        if (outHolder == null || outHolder.length < 1) return false;
        Map snap = new LinkedHashMap();
        synchronized (runtimeControlLock) {
            snap.put("kind", runtimeControlKind);
            snap.put("instrumentation", runtimeInstrumentation);
            snap.put("jvmti_env_ptr", new Long(runtimeJvmtiEnvPtr));
            snap.put("channel", runtimeControlChannel);
            snap.put("capabilities", new LinkedHashMap(runtimeControlCapabilities));
        }
        outHolder[0] = snap;
        return true;
    }

    private boolean setRuntimeControl(String kind, Object instObj, long jvmtiEnvPtr, Map meta) {
        String normKind = kind == null ? "none" : kind.trim().toLowerCase();
        if (!"instrumentation".equals(normKind) && !"jvmti_jna".equals(normKind)) {
            normKind = "none";
        }
        synchronized (runtimeControlLock) {
            this.runtimeControlKind = normKind;
            this.runtimeInstrumentation = "instrumentation".equals(normKind) ? instObj : null;
            this.runtimeJvmtiEnvPtr = "jvmti_jna".equals(normKind) ? jvmtiEnvPtr : 0L;
            this.runtimeControlChannel = (meta != null && meta.get("channel") != null) ? stringVal(meta.get("channel")) : "";
            this.runtimeControlCapabilities.clear();
            if (meta != null) {
                Object caps = meta.get("capabilities");
                if (caps instanceof Map) {
                    this.runtimeControlCapabilities.putAll((Map) caps);
                } else {
                    for (Iterator it = meta.entrySet().iterator(); it.hasNext();) {
                        Map.Entry e = (Map.Entry) it.next();
                        if (!"channel".equals(String.valueOf(e.getKey()))) {
                            this.runtimeControlCapabilities.put(e.getKey(), e.getValue());
                        }
                    }
                }
            }
        }
        return true;
    }

    private boolean captureClassBytecode(Class targetClass, Object[] outHolder) {
        if (targetClass == null || outHolder == null || outHolder.length < 1) return false;
        outHolder[0] = null;
        if (targetClass.isArray() || targetClass.isPrimitive()) {
            if (outHolder.length >= 2) outHolder[1] = "class_not_modifiable";
            return false;
        }
        String kind;
        Object instObj;
        long jvmtiPtr;
        synchronized (runtimeControlLock) {
            kind = this.runtimeControlKind;
            instObj = this.runtimeInstrumentation;
            jvmtiPtr = this.runtimeJvmtiEnvPtr;
        }
        if (instObj instanceof Instrumentation) {
            Instrumentation inst = (Instrumentation) instObj;
            try {
                Method isRetrans = Instrumentation.class.getMethod("isRetransformClassesSupported", new Class[0]);
                if (!Boolean.TRUE.equals(isRetrans.invoke(inst, new Object[0]))) {
                    if (outHolder.length >= 2) outHolder[1] = "retransform_not_supported";
                    return false;
                }
                Method isMod = Instrumentation.class.getMethod("isModifiableClass", new Class[]{Class.class});
                if (!Boolean.TRUE.equals(isMod.invoke(inst, new Object[]{targetClass}))) {
                    if (outHolder.length >= 2) outHolder[1] = "class_not_modifiable";
                    return false;
                }
                byte[][] bytesHolder = new byte[1][];
                JavaCodeExecHostPlugin transformer = new JavaCodeExecHostPlugin(targetClass, bytesHolder);
                Method addM = Instrumentation.class.getMethod("addTransformer", new Class[]{ClassFileTransformer.class, Boolean.TYPE});
                Method retM = Instrumentation.class.getMethod("retransformClasses", new Class[]{Class[].class});
                addM.invoke(inst, new Object[]{transformer, Boolean.TRUE});
                try {
                    retM.invoke(inst, new Object[]{new Class[]{targetClass}});
                } finally {
                    try { inst.removeTransformer(transformer); } catch (Throwable ignored) {}
                }
                if (bytesHolder[0] != null && bytesHolder[0].length > 0) {
                    outHolder[0] = bytesHolder[0];
                    if (outHolder.length >= 2) outHolder[1] = "instrumentation";
                    return true;
                }
                if (outHolder.length >= 2) outHolder[1] = "capture_empty";
                return false;
            } catch (Throwable t) {
                Throwable cause = t.getCause() != null ? t.getCause() : t;
                if (outHolder.length >= 2) {
                    outHolder[1] = cause.getClass().getName() + ": " + String.valueOf(cause.getMessage());
                }
                return false;
            }
        }
        if ("jvmti_jna".equals(kind) || jvmtiPtr != 0L) {
            Object instLayer = null;
            if (layers != null) {
                synchronized (layers) {
                    instLayer = layers.get("java.code_exec.instrument");
                }
            }
            if (instLayer != null) {
                try {
                    return instLayer.equals(new Object[]{"capture_class_bytecode", targetClass, outHolder});
                } catch (Throwable t) {
                    if (outHolder.length >= 2) outHolder[1] = t.getClass().getName() + ": " + String.valueOf(t.getMessage());
                    return false;
                }
            }
            if (outHolder.length >= 2) outHolder[1] = "instrument_layer_not_staged";
            return false;
        }
        if (outHolder.length >= 2) outHolder[1] = "runtime_control_not_initialized";
        return false;
    }

    private boolean handleJpmsOpen(Object targetSpec, String packageSpec, Object openerRef, Object outObj) {
        Map resMap = outObj instanceof Map ? (Map) outObj : new LinkedHashMap();
        try {
            Method getModuleMethod = null;
            try {
                getModuleMethod = Class.class.getMethod("getModule", new Class[0]);
            } catch (Throwable ignored) {}
            if (getModuleMethod == null) {
                resMap.put("ok", "1");
                resMap.put("supported", "0");
                resMap.put("reason", "pre_jpms_jdk");
                writeJpmsOut(outObj, resMap);
                return true;
            }

            Class moduleClass = Class.forName("java.lang.Module", false, null);
            Method isNamedM = moduleClass.getMethod("isNamed", new Class[0]);
            Method getNameM = moduleClass.getMethod("getName", new Class[0]);
            Method getPackagesM = moduleClass.getMethod("getPackages", new Class[0]);

            List recipientModules = resolveRecipientModules(openerRef, getModuleMethod);
            List openPairs = resolveJpmsPairs(targetSpec, packageSpec, moduleClass, getModuleMethod, getPackagesM);
            if (openPairs.isEmpty()) {
                resMap.put("ok", "0");
                resMap.put("error_code", "module_not_found");
                resMap.put("error_message", "no matching JPMS module or package resolved");
                writeJpmsOut(outObj, resMap);
                return false;
            }

            Object instObj;
            synchronized (runtimeControlLock) {
                instObj = this.runtimeInstrumentation;
            }
            Method redefineModuleM = null;
            if (instObj instanceof Instrumentation) {
                try {
                    redefineModuleM = Instrumentation.class.getMethod("redefineModule",
                            new Class[]{moduleClass, Set.class, Map.class, Map.class, Set.class, Map.class});
                } catch (Throwable ignored) {}
            }

            List openedList = new ArrayList();
            List errorList = new ArrayList();
            String usedMethod = "";

            for (int i = 0; i < openPairs.size(); i++) {
                Object[] pair = (Object[]) openPairs.get(i);
                Object mod = pair[0];
                String pkg = (String) pair[1];
                if (!Boolean.TRUE.equals(isNamedM.invoke(mod, new Object[0]))) {
                    continue;
                }
                String modName = String.valueOf(getNameM.invoke(mod, new Object[0]));
                boolean done = false;
                if (redefineModuleM != null) {
                    try {
                        Set recSet = new HashSet(recipientModules);
                        Map extraMap = new HashMap();
                        extraMap.put(pkg, recSet);
                        redefineModuleM.invoke(instObj, new Object[]{
                            mod,
                            Collections.emptySet(),
                            extraMap,
                            extraMap,
                            Collections.emptySet(),
                            Collections.emptyMap()
                        });
                        if (usedMethod.length() == 0) usedMethod = "instrumentation_redefine_module";
                        openedList.add(modName + "/" + pkg);
                        done = true;
                        // Also open to all unnamed modules (covers ephemeral snippet/JAR classloaders).
                        openModulePackageToAllUnnamedViaUnsafe(moduleClass, mod, pkg);
                    } catch (Throwable ignored) {}
                }
                if (!done) {
                    String err = openModulePackageViaUnsafe(moduleClass, mod, pkg, recipientModules);
                    if (err == null) {
                        if (usedMethod.length() == 0) usedMethod = "unsafe_impl_add_opens";
                        openedList.add(modName + "/" + pkg);
                    } else {
                        errorList.add(modName + "/" + pkg + ": " + err);
                    }
                }
            }

            resMap.put("ok", (openedList.isEmpty() && !errorList.isEmpty()) ? "0" : "1");
            resMap.put("supported", "1");
            resMap.put("method", usedMethod.length() > 0 ? usedMethod : "noop");
            resMap.put("opened", openedList);
            resMap.put("opened_count", String.valueOf(openedList.size()));
            if (!errorList.isEmpty()) {
                resMap.put("errors", errorList);
                if (openedList.isEmpty()) {
                    resMap.put("error_code", "jpms_open_failed");
                    resMap.put("error_message", String.valueOf(errorList.get(0)));
                }
            }
            writeJpmsOut(outObj, resMap);
            return !"0".equals(resMap.get("ok"));
        } catch (Throwable t) {
            resMap.put("ok", "0");
            resMap.put("error_code", "jpms_open_failed");
            resMap.put("error_message", t.getClass().getName() + ": " + String.valueOf(t.getMessage()));
            writeJpmsOut(outObj, resMap);
            return false;
        }
    }

    private static void writeJpmsOut(Object outObj, Map resMap) {
        if (outObj instanceof Object[]) {
            Object[] arr = (Object[]) outObj;
            if (arr.length > 0) arr[0] = resMap;
        }
    }

    private List resolveRecipientModules(Object openerRef, Method getModuleMethod) throws Exception {
        List mods = new ArrayList();
        addRecipientModule(openerRef, getModuleMethod, mods);
        addRecipientModule(JavaCodeExecHostPlugin.class, getModuleMethod, mods);
        try {
            ClassLoader tccl = Thread.currentThread().getContextClassLoader();
            addRecipientModule(tccl, getModuleMethod, mods);
        } catch (Throwable ignored) {}
        try {
            addRecipientModule(ClassLoader.getSystemClassLoader(), getModuleMethod, mods);
        } catch (Throwable ignored) {}
        if (layers != null) {
            synchronized (layers) {
                for (Iterator it = layers.entrySet().iterator(); it.hasNext();) {
                    Map.Entry e = (Map.Entry) it.next();
                    if (String.valueOf(e.getKey()).startsWith("__sha__:")) continue;
                    Object layerObj = e.getValue();
                    if (layerObj != null) {
                        addRecipientModule(layerObj.getClass().getClassLoader(), getModuleMethod, mods);
                    }
                }
            }
        }
        return mods;
    }

    private static void addRecipientModule(Object ref, Method getModuleMethod, List mods) {
        if (ref == null) return;
        try {
            Object mod = null;
            if (ref instanceof Class) {
                mod = getModuleMethod.invoke(ref, new Object[0]);
            } else if (ref instanceof ClassLoader) {
                Method um = ClassLoader.class.getMethod("getUnnamedModule", new Class[0]);
                mod = um.invoke(ref, new Object[0]);
            } else if ("java.lang.Module".equals(ref.getClass().getName())) {
                mod = ref;
            } else {
                mod = getModuleMethod.invoke(ref.getClass(), new Object[0]);
            }
            if (mod != null && !mods.contains(mod)) {
                mods.add(mod);
            }
        } catch (Throwable ignored) {}
    }

    private static List resolveJpmsPairs(Object targetSpec, String packageSpec,
            Class moduleClass, Method getModuleMethod, Method getPackagesM) throws Exception {
        List pairs = new ArrayList();
        Class layerCls = Class.forName("java.lang.ModuleLayer", false, null);
        Method bootM = layerCls.getMethod("boot", new Class[0]);
        Object bootLayer = bootM.invoke(null, new Object[0]);
        Method findModuleM = layerCls.getMethod("findModule", new Class[]{String.class});
        Class optCls = Class.forName("java.util.Optional", false, null);
        Method isPresentM = optCls.getMethod("isPresent", new Class[0]);
        Method getM = optCls.getMethod("get", new Class[0]);

        String targetStr = targetSpec == null ? "" : (targetSpec instanceof String ? ((String) targetSpec).trim() : "");
        String pkgTrim = packageSpec == null ? "" : packageSpec.trim();

        if (targetSpec == null && pkgTrim.length() == 0) {
            String[][] defaults = new String[][]{
                {"java.base", "java.lang"},
                {"java.base", "java.lang.reflect"},
                {"java.base", "java.io"},
                {"java.base", "jdk.internal.misc"},
                {"java.instrument", "sun.instrument"},
                {"java.management", "sun.management"}
            };
            for (int i = 0; i < defaults.length; i++) {
                Object opt = findModuleM.invoke(bootLayer, new Object[]{defaults[i][0]});
                if (Boolean.TRUE.equals(isPresentM.invoke(opt, new Object[0]))) {
                    Object m = getM.invoke(opt, new Object[0]);
                    Set pkgs = (Set) getPackagesM.invoke(m, new Object[0]);
                    if (pkgs != null && pkgs.contains(defaults[i][1])) {
                        pairs.add(new Object[]{m, defaults[i][1]});
                    }
                }
            }
            return pairs;
        }

        Object resolvedMod = null;
        String inferredPkg = "";
        if (targetSpec != null && moduleClass.isInstance(targetSpec)) {
            resolvedMod = targetSpec;
        } else if (targetSpec instanceof Class) {
            Class tc = (Class) targetSpec;
            resolvedMod = getModuleMethod.invoke(tc, new Object[0]);
            String cn = tc.getName();
            int dot = cn.lastIndexOf('.');
            if (dot > 0) inferredPkg = cn.substring(0, dot);
        } else if (targetStr.length() > 0) {
            Object opt = findModuleM.invoke(bootLayer, new Object[]{targetStr});
            if (Boolean.TRUE.equals(isPresentM.invoke(opt, new Object[0]))) {
                resolvedMod = getM.invoke(opt, new Object[0]);
            } else {
                Class tc = null;
                try { tc = Class.forName(targetStr, false, Thread.currentThread().getContextClassLoader()); } catch (Throwable ignored) {}
                if (tc == null) {
                    try { tc = Class.forName(targetStr, false, ClassLoader.getSystemClassLoader()); } catch (Throwable ignored) {}
                }
                if (tc != null) {
                    resolvedMod = getModuleMethod.invoke(tc, new Object[0]);
                    int dot = targetStr.lastIndexOf('.');
                    if (dot > 0) inferredPkg = targetStr.substring(0, dot);
                }
            }
        }
        if (resolvedMod == null) return pairs;

        Set modPkgs = (Set) getPackagesM.invoke(resolvedMod, new Object[0]);
        if (pkgTrim.length() > 0) {
            String[] parts = pkgTrim.split(",");
            for (int i = 0; i < parts.length; i++) {
                String p = parts[i].trim();
                if (p.length() > 0 && (modPkgs == null || modPkgs.contains(p))) {
                    pairs.add(new Object[]{resolvedMod, p});
                }
            }
        } else if (inferredPkg.length() > 0) {
            pairs.add(new Object[]{resolvedMod, inferredPkg});
        } else if (modPkgs != null) {
            for (Iterator it = modPkgs.iterator(); it.hasNext();) {
                pairs.add(new Object[]{resolvedMod, String.valueOf(it.next())});
            }
        }
        return pairs;
    }

    private static void openModulePackageToAllUnnamedViaUnsafe(Class moduleClass, Object targetMod, String pkg) {
        try {
            Class sunUnsafeClass = Class.forName("sun.misc.Unsafe", false, null);
            Field uf = sunUnsafeClass.getDeclaredField("theUnsafe");
            uf.setAccessible(true);
            Object sunUnsafe = uf.get(null);
            if (sunUnsafe == null) return;
            try {
                Method baseM = sunUnsafeClass.getMethod("staticFieldBase", new Class[]{Field.class});
                Method offsetM = sunUnsafeClass.getMethod("staticFieldOffset", new Class[]{Field.class});
                Method getObjM = sunUnsafeClass.getMethod("getObject", new Class[]{Object.class, Long.TYPE});
                Class lookupClass = Class.forName("java.lang.invoke.MethodHandles$Lookup", false, null);
                Object lookup = readStaticObjectViaUnsafe(sunUnsafe, baseM, offsetM, getObjM, lookupClass, "IMPL_LOOKUP");
                if (lookup != null) {
                    Class methodTypeClass = Class.forName("java.lang.invoke.MethodType", false, null);
                    Method mtM = methodTypeClass.getMethod("methodType", new Class[]{Class.class, Class[].class});
                    Object mt = mtM.invoke(null, new Object[]{Void.TYPE, new Class[]{String.class}});
                    Method findVirtual = lookupClass.getMethod("findVirtual", new Class[]{Class.class, String.class, methodTypeClass});
                    Class mhClass = Class.forName("java.lang.invoke.MethodHandle", false, null);
                    Method invokeWithArgs = mhClass.getMethod("invokeWithArguments", new Class[]{Object[].class});
                    Object opensAll = findVirtual.invoke(lookup, new Object[]{moduleClass, "implAddOpensToAllUnnamed", mt});
                    invokeWithArgs.invoke(opensAll, new Object[]{new Object[]{targetMod, pkg}});
                    try {
                        Object expAll = findVirtual.invoke(lookup, new Object[]{moduleClass, "implAddExportsToAllUnnamed", mt});
                        invokeWithArgs.invoke(expAll, new Object[]{new Object[]{targetMod, pkg}});
                    } catch (Throwable ignored) {}
                    return;
                }
            } catch (Throwable ignored) {}
            Method objOffsetM = sunUnsafeClass.getMethod("objectFieldOffset", new Class[]{Field.class});
            Method putBoolM = sunUnsafeClass.getMethod("putBoolean", new Class[]{Object.class, Long.TYPE, Boolean.TYPE});
            Field overrideField = AccessibleObject.class.getDeclaredField("override");
            long off = ((Number) objOffsetM.invoke(sunUnsafe, new Object[]{overrideField})).longValue();
            Method mOpens = moduleClass.getDeclaredMethod("implAddOpensToAllUnnamed", new Class[]{String.class});
            putBoolM.invoke(sunUnsafe, new Object[]{mOpens, new Long(off), Boolean.TRUE});
            mOpens.invoke(targetMod, new Object[]{pkg});
            try {
                Method mExp = moduleClass.getDeclaredMethod("implAddExportsToAllUnnamed", new Class[]{String.class});
                putBoolM.invoke(sunUnsafe, new Object[]{mExp, new Long(off), Boolean.TRUE});
                mExp.invoke(targetMod, new Object[]{pkg});
            } catch (Throwable ignored) {}
        } catch (Throwable ignored) {}
    }

    private static String openModulePackageViaUnsafe(Class moduleClass, Object targetMod, String pkg, List recipients) {
        try {
            Class sunUnsafeClass = Class.forName("sun.misc.Unsafe", false, null);
            Field uf = sunUnsafeClass.getDeclaredField("theUnsafe");
            uf.setAccessible(true);
            Object sunUnsafe = uf.get(null);
            if (sunUnsafe == null) return "sun.misc.Unsafe unavailable";

            try {
                Method baseM = sunUnsafeClass.getMethod("staticFieldBase", new Class[]{Field.class});
                Method offsetM = sunUnsafeClass.getMethod("staticFieldOffset", new Class[]{Field.class});
                Method getObjM = sunUnsafeClass.getMethod("getObject", new Class[]{Object.class, Long.TYPE});
                Class lookupClass = Class.forName("java.lang.invoke.MethodHandles$Lookup", false, null);
                Object lookup = readStaticObjectViaUnsafe(sunUnsafe, baseM, offsetM, getObjM, lookupClass, "IMPL_LOOKUP");
                if (lookup != null) {
                    Class methodTypeClass = Class.forName("java.lang.invoke.MethodType", false, null);
                    Method mtM = methodTypeClass.getMethod("methodType", new Class[]{Class.class, Class[].class});
                    Object mt = mtM.invoke(null, new Object[]{Void.TYPE, new Class[]{String.class, moduleClass}});
                    Method findVirtual = lookupClass.getMethod("findVirtual", new Class[]{Class.class, String.class, methodTypeClass});
                    Object opensHandle = findVirtual.invoke(lookup, new Object[]{moduleClass, "implAddOpens", mt});
                    Object exportsHandle = null;
                    try { exportsHandle = findVirtual.invoke(lookup, new Object[]{moduleClass, "implAddExports", mt}); } catch (Throwable ignored) {}
                    Class mhClass = Class.forName("java.lang.invoke.MethodHandle", false, null);
                    Method invokeWithArgs = mhClass.getMethod("invokeWithArguments", new Class[]{Object[].class});
                    for (int i = 0; i < recipients.size(); i++) {
                        Object rec = recipients.get(i);
                        invokeWithArgs.invoke(opensHandle, new Object[]{new Object[]{targetMod, pkg, rec}});
                        if (exportsHandle != null) {
                            try { invokeWithArgs.invoke(exportsHandle, new Object[]{new Object[]{targetMod, pkg, rec}}); } catch (Throwable ignored) {}
                        }
                    }
                    openModulePackageToAllUnnamedViaUnsafe(moduleClass, targetMod, pkg);
                    return null;
                }
            } catch (Throwable ignored) {}

            Method objOffsetM = sunUnsafeClass.getMethod("objectFieldOffset", new Class[]{Field.class});
            Method putBoolM = sunUnsafeClass.getMethod("putBoolean", new Class[]{Object.class, Long.TYPE, Boolean.TYPE});
            Field overrideField = AccessibleObject.class.getDeclaredField("override");
            long off = ((Number) objOffsetM.invoke(sunUnsafe, new Object[]{overrideField})).longValue();
            Method implOpens = moduleClass.getDeclaredMethod("implAddOpens", new Class[]{String.class, moduleClass});
            putBoolM.invoke(sunUnsafe, new Object[]{implOpens, new Long(off), Boolean.TRUE});
            Method implExports = null;
            try {
                implExports = moduleClass.getDeclaredMethod("implAddExports", new Class[]{String.class, moduleClass});
                putBoolM.invoke(sunUnsafe, new Object[]{implExports, new Long(off), Boolean.TRUE});
            } catch (Throwable ignored) {}
            for (int i = 0; i < recipients.size(); i++) {
                Object rec = recipients.get(i);
                implOpens.invoke(targetMod, new Object[]{pkg, rec});
                if (implExports != null) {
                    try { implExports.invoke(targetMod, new Object[]{pkg, rec}); } catch (Throwable ignored) {}
                }
            }
            openModulePackageToAllUnnamedViaUnsafe(moduleClass, targetMod, pkg);
            return null;
        } catch (Throwable t) {
            Throwable c = t.getCause() != null ? t.getCause() : t;
            return c.getClass().getName() + ": " + String.valueOf(c.getMessage());
        }
    }

    private void closeHost() {
        synchronized (streamLock) {
            restoreSystemStreamsLocked();
            activeStreamCaptures = 0;
        }
        if (objectHandles != null) {
            synchronized (objectHandles) { objectHandles.clear(); }
        }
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
        return dir != null && dir.exists() && dir.isDirectory() && dir.canWrite();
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

    private boolean registerObjectHandle(Object referent, String loaderId, String className, Object[] outMeta) {
        if (referent == null || outMeta == null || outMeta.length < 2) return false;
        long now = System.currentTimeMillis();
        long expiresAtMs = now + OBJECT_HANDLE_TTL_MS;
        synchronized (objectHandles) {
            purgeObjectHandlesLocked(now);
            String existingId = null;
            Object[] existingEntry = null;
            for (Iterator it = objectHandles.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                Object[] entry = (Object[]) e.getValue();
                if (entry == null || entry.length < 1 || !(entry[0] instanceof WeakReference)) continue;
                Object current = ((WeakReference) entry[0]).get();
                if (current == referent) {
                    existingId = String.valueOf(e.getKey());
                    existingEntry = entry;
                    break;
                }
            }
            if (existingEntry != null) {
                existingEntry[1] = new Long(expiresAtMs);
                objectHandles.remove(existingId);
                objectHandles.put(existingId, existingEntry);
                outMeta[0] = existingId;
                outMeta[1] = new Long(expiresAtMs);
                return true;
            }
            while (objectHandles.size() >= MAX_OBJECT_HANDLES) {
                Iterator it = objectHandles.keySet().iterator();
                if (!it.hasNext()) break;
                it.next();
                it.remove();
            }
            String handleId;
            do {
                handleId = "obj_" + randomHex(8);
            } while (objectHandles.containsKey(handleId));
            Object[] entry = new Object[]{
                new WeakReference(referent),
                new Long(expiresAtMs),
                loaderId == null ? "" : loaderId,
                className == null ? "" : className,
                new Integer(System.identityHashCode(referent))
            };
            objectHandles.put(handleId, entry);
            outMeta[0] = handleId;
            outMeta[1] = new Long(expiresAtMs);
            return true;
        }
    }

    private boolean resolveObjectHandle(String handleId, Object[] outHolder, Object[] errHolder) {
        long now = System.currentTimeMillis();
        synchronized (objectHandles) {
            Object[] target = (Object[]) objectHandles.get(handleId);
            purgeObjectHandlesLocked(now);
            if (target == null) {
                if (errHolder != null && errHolder.length > 0) {
                    errHolder[0] = "handle_not_found:object handle not found: " + handleId;
                }
                return false;
            }
            Object referent = null;
            long expiresAtMs = 0L;
            if (target.length >= 2 && target[0] instanceof WeakReference && target[1] instanceof Long) {
                referent = ((WeakReference) target[0]).get();
                expiresAtMs = ((Long) target[1]).longValue();
            }
            if (referent == null || expiresAtMs <= now) {
                objectHandles.remove(handleId);
                if (errHolder != null && errHolder.length > 0) {
                    errHolder[0] = "handle_expired:object handle expired or garbage-collected: " + handleId;
                }
                return false;
            }
            if (outHolder != null && outHolder.length > 0) {
                outHolder[0] = referent;
                if (outHolder.length >= 3) {
                    outHolder[1] = target[2];
                    outHolder[2] = target[3];
                }
            }
            target[1] = new Long(now + OBJECT_HANDLE_TTL_MS);
            return true;
        }
    }

    private void purgeObjectHandlesLocked(long now) {
        for (Iterator it = objectHandles.entrySet().iterator(); it.hasNext();) {
            Map.Entry e = (Map.Entry) it.next();
            Object[] entry = (Object[]) e.getValue();
            if (entry == null || entry.length < 2 || !(entry[0] instanceof WeakReference) || !(entry[1] instanceof Long)) {
                it.remove();
                continue;
            }
            Object referent = ((WeakReference) entry[0]).get();
            long expiresAtMs = ((Long) entry[1]).longValue();
            if (referent == null || expiresAtMs <= now) {
                it.remove();
            }
        }
    }

    private void handleStreamCaptureWrite(Object[] ctx) {
        boolean isErr = Boolean.TRUE.equals(ctx[1]);
        byte[] data = ctx[2] instanceof byte[] ? (byte[]) ctx[2] : null;
        int off = ctx[3] instanceof Integer ? ((Integer) ctx[3]).intValue() : 0;
        int len = ctx[4] instanceof Integer ? ((Integer) ctx[4]).intValue() : 0;
        if (data == null || off < 0 || len < 0 || off > data.length - len) return;
        Object[] slot = (Object[]) streamSlotLocal.get();
        boolean passthrough = slot == null;
        if (slot != null) {
            synchronized (slot[3]) {
                int[] totals = (int[]) slot[2];
                int index = isErr ? 1 : 0;
                if (totals[2] != 0 || slot[index] == null) {
                    passthrough = true;
                } else {
                    totals[index] += len;
                    ByteArrayOutputStream buf = (ByteArrayOutputStream) slot[index];
                    int remaining = MAX_STREAM_CAPTURE_BYTES - buf.size();
                    if (remaining > 0) {
                        int toWrite = len < remaining ? len : remaining;
                        if (toWrite > 0) buf.write(data, off, toWrite);
                    }
                }
            }
        }
        if (passthrough) {
            if (slot != null) streamSlotLocal.remove();
            PrintStream target = isErr ? origSysErr : origSysOut;
            if (target != null) target.write(data, off, len);
        }
    }

    private void handleStreamCaptureFlush(Object[] ctx) {
        boolean isErr = Boolean.TRUE.equals(ctx[1]);
        Object[] slot = (Object[]) streamSlotLocal.get();
        if (slot != null) {
            boolean passthrough = false;
            synchronized (slot[3]) {
                int[] totals = (int[]) slot[2];
                if (totals != null && totals[2] != 0) passthrough = true;
            }
            if (!passthrough) return;
            streamSlotLocal.remove();
        }
        PrintStream target = isErr ? origSysErr : origSysOut;
        if (target != null) target.flush();
    }

    private boolean createStreamCapture(Object[] outSlot) {
        if (outSlot == null || outSlot.length == 0) return false;
        synchronized (streamLock) {
            activeStreamCaptures++;
            if (activeStreamCaptures == 1) {
                try {
                    installSystemStreamsLocked();
                } catch (Throwable t) {
                    activeStreamCaptures--;
                    if (t instanceof RuntimeException) throw (RuntimeException) t;
                    if (t instanceof Error) throw (Error) t;
                    throw new RuntimeException(t);
                }
            }
        }
        outSlot[0] = new Object[]{
            new ByteArrayOutputStream(),
            new ByteArrayOutputStream(),
            new int[]{0, 0, 0, 0},
            new Object()
        };
        return true;
    }

    private boolean finishStreamCapture(Object[] slot, Object[] outSnap) {
        if (slot == null || slot.length < 4 || outSnap == null || outSnap.length < 4) return false;
        boolean release = false;
        synchronized (slot[3]) {
            int[] totals = (int[]) slot[2];
            totals[2] = 1;
            outSnap[0] = slot[0] != null ? ((ByteArrayOutputStream) slot[0]).toByteArray() : new byte[0];
            outSnap[1] = slot[1] != null ? ((ByteArrayOutputStream) slot[1]).toByteArray() : new byte[0];
            slot[0] = null;
            slot[1] = null;
            outSnap[2] = new Integer(totals[0]);
            outSnap[3] = new Integer(totals[1]);
            if (totals[3] == 0) {
                totals[3] = 1;
                release = true;
            }
        }
        if (release) {
            synchronized (streamLock) {
                if (activeStreamCaptures > 0) {
                    activeStreamCaptures--;
                    if (activeStreamCaptures == 0) restoreSystemStreamsLocked();
                }
            }
        }
        return true;
    }

    private void installSystemStreamsLocked() {
        origSysOut = System.out;
        origSysErr = System.err;
        try {
            Class routerClass = getStreamRouterClass();
            OutputStream outRouter = (OutputStream) routerClass.newInstance();
            OutputStream errRouter = (OutputStream) routerClass.newInstance();
            outRouterObj = outRouter;
            errRouterObj = errRouter;
            Field hostField = routerClass.getField("host");
            Field errField = routerClass.getField("err");
            hostField.set(outRouter, this);
            hostField.set(errRouter, this);
            errField.setBoolean(outRouter, false);
            errField.setBoolean(errRouter, true);
            PrintStream newOut = new PrintStream(outRouter, true, "UTF-8");
            PrintStream newErr = new PrintStream(errRouter, true, "UTF-8");
            wrapSysOut = newOut;
            wrapSysErr = newErr;
            System.setOut(wrapSysOut);
            System.setErr(wrapSysErr);
        } catch (Throwable t) {
            restoreSystemStreamsLocked();
            if (t instanceof RuntimeException) throw (RuntimeException) t;
            if (t instanceof Error) throw (Error) t;
            throw new RuntimeException(t);
        }
    }

    private void restoreSystemStreamsLocked() {
        restoreSystemStream(wrapSysOut, outRouterObj, origSysOut, false);
        restoreSystemStream(wrapSysErr, errRouterObj, origSysErr, true);
        if (streamRouterClass != null) {
            try {
                Field hostField = streamRouterClass.getField("host");
                if (outRouterObj != null) hostField.set(outRouterObj, null);
                if (errRouterObj != null) hostField.set(errRouterObj, null);
            } catch (Throwable ignored) {}
        }
        outRouterObj = null;
        errRouterObj = null;
        wrapSysOut = null;
        wrapSysErr = null;
    }

    private static void restoreSystemStream(PrintStream wrap, Object router, PrintStream original, boolean isErr) {
        if (wrap == null) return;
        PrintStream currentSystem = isErr ? System.err : System.out;
        if (currentSystem == wrap) {
            if (isErr) System.setErr(original);
            else System.setOut(original);
            return;
        }
        if (currentSystem == null) return;
        try {
            Field outField = FilterOutputStream.class.getDeclaredField("out");
            try { outField.setAccessible(true); } catch (Throwable ignored) {}
            Object cur = currentSystem;
            Object parent = null;
            for (int i = 0; i < 16 && cur != null; i++) {
                if (cur == wrap || cur == router) {
                    if (parent == null) {
                        if (isErr) System.setErr(original);
                        else System.setOut(original);
                    } else {
                        writeFilterOut(outField, parent, original);
                    }
                    return;
                }
                if (!(cur instanceof FilterOutputStream)) return;
                Object next = readFilterOut(outField, cur);
                parent = cur;
                cur = next;
            }
        } catch (Throwable ignored) {}
    }

    private static Object readFilterOut(Field outField, Object target) throws Exception {
        try {
            return outField.get(target);
        } catch (Throwable ignored) {
            ensureFilterOutUnsafe(outField);
            if (filterOutUnsafe == null || filterOutGetObject == null) {
                throw new IllegalAccessException("FilterOutputStream.out is not accessible");
            }
            return filterOutGetObject.invoke(filterOutUnsafe, new Object[]{target, new Long(filterOutOffset)});
        }
    }

    private static void writeFilterOut(Field outField, Object target, Object value) throws Exception {
        try {
            outField.set(target, value);
        } catch (Throwable ignored) {
            ensureFilterOutUnsafe(outField);
            if (filterOutUnsafe == null || filterOutPutObject == null) {
                throw new IllegalAccessException("FilterOutputStream.out is not accessible");
            }
            filterOutPutObject.invoke(filterOutUnsafe,
                    new Object[]{target, new Long(filterOutOffset), value});
        }
    }

    private static void ensureFilterOutUnsafe(Field outField) {
        if (filterOutUnsafeResolved) return;
        synchronized (JavaCodeExecHostPlugin.class) {
            if (filterOutUnsafeResolved) return;
            try {
                Class unsafeClass = Class.forName("sun.misc.Unsafe");
                Field theUnsafe = unsafeClass.getDeclaredField("theUnsafe");
                theUnsafe.setAccessible(true);
                Object unsafe = theUnsafe.get(null);
                Method offsetMethod = unsafeClass.getMethod("objectFieldOffset", new Class[]{Field.class});
                Object offset = offsetMethod.invoke(unsafe, new Object[]{outField});
                Method getObject = unsafeClass.getMethod("getObject",
                        new Class[]{Object.class, Long.TYPE});
                Method putObject = unsafeClass.getMethod("putObject",
                        new Class[]{Object.class, Long.TYPE, Object.class});
                if (unsafe != null && offset instanceof Number) {
                    filterOutUnsafe = unsafe;
                    filterOutOffset = ((Number) offset).longValue();
                    filterOutGetObject = getObject;
                    filterOutPutObject = putObject;
                }
            } catch (Throwable ignored) {
                filterOutUnsafe = null;
                filterOutGetObject = null;
                filterOutPutObject = null;
            } finally {
                filterOutUnsafeResolved = true;
            }
        }
    }

    private Class getStreamRouterClass() {
        synchronized (streamLock) {
            if (streamRouterClass == null) {
                try {
                    String routerInternalName = getClass().getName().replace('.', '/') + "Stream";
                    byte[] bytes = buildStreamRouterClassBytes(routerInternalName);
                    streamRouterClass = defineClass(null, bytes, 0, bytes.length);
                } catch (IOException e) {
                    throw new RuntimeException(e);
                }
            }
            return streamRouterClass;
        }
    }

    private static byte[] buildStreamRouterClassBytes(String routerInternalName) throws IOException {
        ByteArrayOutputStream cpBuf = new ByteArrayOutputStream();
        DataOutputStream cp = new DataOutputStream(cpBuf);
        int next = 1;
        int uClassName = next++; cpUtf8(cp, routerInternalName);
        int cClass = next++; cpClass(cp, uClassName);
        int uSuperName = next++; cpUtf8(cp, "java/io/OutputStream");
        int cSuper = next++; cpClass(cp, uSuperName);
        int uInit = next++; cpUtf8(cp, "<init>");
        int uVoidDesc = next++; cpUtf8(cp, "()V");
        int ntSuperInit = next++; cpNameAndType(cp, uInit, uVoidDesc);
        int mrSuperInit = next++; cpMethodref(cp, cSuper, ntSuperInit);
        int uCode = next++; cpUtf8(cp, "Code");
        int uHost = next++; cpUtf8(cp, "host");
        int uObjectDesc = next++; cpUtf8(cp, "Ljava/lang/Object;");
        int uErr = next++; cpUtf8(cp, "err");
        int uBoolDesc = next++; cpUtf8(cp, "Z");
        int ntHostField = next++; cpNameAndType(cp, uHost, uObjectDesc);
        int frHost = next++; cpFieldref(cp, cClass, ntHostField);
        int ntErrField = next++; cpNameAndType(cp, uErr, uBoolDesc);
        int frErr = next++; cpFieldref(cp, cClass, ntErrField);
        int uWrite = next++; cpUtf8(cp, "write");
        int uWriteIntDesc = next++; cpUtf8(cp, "(I)V");
        int uWriteBytesDesc = next++; cpUtf8(cp, "([BII)V");
        int ntOwnWriteBytes = next++; cpNameAndType(cp, uWrite, uWriteBytesDesc);
        int mrOwnWriteBytes = next++; cpMethodref(cp, cClass, ntOwnWriteBytes);
        int uFlush = next++; cpUtf8(cp, "flush");
        int uClose = next++; cpUtf8(cp, "close");
        int uObjectName = next++; cpUtf8(cp, "java/lang/Object");
        int cObject = next++; cpClass(cp, uObjectName);
        int uEquals = next++; cpUtf8(cp, "equals");
        int uEqualsDesc = next++; cpUtf8(cp, "(Ljava/lang/Object;)Z");
        int ntEquals = next++; cpNameAndType(cp, uEquals, uEqualsDesc);
        int mrObjectEquals = next++; cpMethodref(cp, cObject, ntEquals);
        int uWriteTag = next++; cpUtf8(cp, "stream_capture_write");
        int sWriteTag = next++; cpString(cp, uWriteTag);
        int uFlushTag = next++; cpUtf8(cp, "stream_capture_flush");
        int sFlushTag = next++; cpString(cp, uFlushTag);
        int uBooleanName = next++; cpUtf8(cp, "java/lang/Boolean");
        int cBoolean = next++; cpClass(cp, uBooleanName);
        int uFalse = next++; cpUtf8(cp, "FALSE");
        int uBooleanDesc = next++; cpUtf8(cp, "Ljava/lang/Boolean;");
        int ntBooleanFalse = next++; cpNameAndType(cp, uFalse, uBooleanDesc);
        int frBooleanFalse = next++; cpFieldref(cp, cBoolean, ntBooleanFalse);
        int uTrue = next++; cpUtf8(cp, "TRUE");
        int ntBooleanTrue = next++; cpNameAndType(cp, uTrue, uBooleanDesc);
        int frBooleanTrue = next++; cpFieldref(cp, cBoolean, ntBooleanTrue);
        int uIntegerName = next++; cpUtf8(cp, "java/lang/Integer");
        int cInteger = next++; cpClass(cp, uIntegerName);
        int ntIntegerInit = next++; cpNameAndType(cp, uInit, uWriteIntDesc);
        int mrIntegerInit = next++; cpMethodref(cp, cInteger, ntIntegerInit);

        ByteArrayOutputStream ctorBuf = new ByteArrayOutputStream();
        DataOutputStream ctor = new DataOutputStream(ctorBuf);
        ctor.writeByte(0x2a);
        ctor.writeByte(0xb7);
        ctor.writeShort(mrSuperInit);
        ctor.writeByte(0xb1);
        byte[] ctorCode = ctorBuf.toByteArray();

        ByteArrayOutputStream wiBuf = new ByteArrayOutputStream();
        DataOutputStream wi = new DataOutputStream(wiBuf);
        wi.writeByte(0x2a);
        wi.writeByte(0x04);
        wi.writeByte(0xbc);
        wi.writeByte(0x08);
        wi.writeByte(0x59);
        wi.writeByte(0x03);
        wi.writeByte(0x1b);
        wi.writeByte(0x91);
        wi.writeByte(0x54);
        wi.writeByte(0x03);
        wi.writeByte(0x04);
        wi.writeByte(0xb6);
        wi.writeShort(mrOwnWriteBytes);
        wi.writeByte(0xb1);
        byte[] wiCode = wiBuf.toByteArray();

        ByteArrayOutputStream wbBuf = new ByteArrayOutputStream();
        DataOutputStream wb = new DataOutputStream(wbBuf);
        wb.writeByte(0x2a);
        wb.writeByte(0xb4);
        wb.writeShort(frHost);
        wb.writeByte(0x59);
        wb.writeByte(0xc6);
        int wbNullPos = wbBuf.size() - 1;
        wb.writeShort(0);
        wb.writeByte(0x08);
        wb.writeByte(0xbd);
        wb.writeShort(cObject);
        wb.writeByte(0x59);
        wb.writeByte(0x03);
        wb.writeByte(0x13);
        wb.writeShort(sWriteTag);
        wb.writeByte(0x53);
        wb.writeByte(0x59);
        wb.writeByte(0x04);
        wb.writeByte(0x2a);
        wb.writeByte(0xb4);
        wb.writeShort(frErr);
        wb.writeByte(0x9a);
        int wbIfnePos = wbBuf.size() - 1;
        wb.writeShort(0);
        wb.writeByte(0xb2);
        wb.writeShort(frBooleanFalse);
        wb.writeByte(0xa7);
        int wbGotoPos = wbBuf.size() - 1;
        wb.writeShort(0);
        int wbTruePos = wbBuf.size();
        wb.writeByte(0xb2);
        wb.writeShort(frBooleanTrue);
        int wbDonePos = wbBuf.size();
        wb.writeByte(0x53);
        wb.writeByte(0x59);
        wb.writeByte(0x05);
        wb.writeByte(0x2b);
        wb.writeByte(0x53);
        wb.writeByte(0x59);
        wb.writeByte(0x06);
        wb.writeByte(0xbb);
        wb.writeShort(cInteger);
        wb.writeByte(0x59);
        wb.writeByte(0x1c);
        wb.writeByte(0xb7);
        wb.writeShort(mrIntegerInit);
        wb.writeByte(0x53);
        wb.writeByte(0x59);
        wb.writeByte(0x07);
        wb.writeByte(0xbb);
        wb.writeShort(cInteger);
        wb.writeByte(0x59);
        wb.writeByte(0x1d);
        wb.writeByte(0xb7);
        wb.writeShort(mrIntegerInit);
        wb.writeByte(0x53);
        wb.writeByte(0xb6);
        wb.writeShort(mrObjectEquals);
        wb.writeByte(0x57);
        wb.writeByte(0xb1);
        int wbNullHandlerPos = wbBuf.size();
        wb.writeByte(0x57);
        wb.writeByte(0xb1);
        byte[] wbCodeFinal = wbBuf.toByteArray();
        patchBranchOffset(wbCodeFinal, wbIfnePos, wbTruePos);
        patchBranchOffset(wbCodeFinal, wbGotoPos, wbDonePos);
        patchBranchOffset(wbCodeFinal, wbNullPos, wbNullHandlerPos);

        ByteArrayOutputStream flBuf = new ByteArrayOutputStream();
        DataOutputStream fl = new DataOutputStream(flBuf);
        fl.writeByte(0x2a);
        fl.writeByte(0xb4);
        fl.writeShort(frHost);
        fl.writeByte(0x59);
        fl.writeByte(0xc6);
        int flNullPos = flBuf.size() - 1;
        fl.writeShort(0);
        fl.writeByte(0x05);
        fl.writeByte(0xbd);
        fl.writeShort(cObject);
        fl.writeByte(0x59);
        fl.writeByte(0x03);
        fl.writeByte(0x13);
        fl.writeShort(sFlushTag);
        fl.writeByte(0x53);
        fl.writeByte(0x59);
        fl.writeByte(0x04);
        fl.writeByte(0x2a);
        fl.writeByte(0xb4);
        fl.writeShort(frErr);
        fl.writeByte(0x9a);
        int flIfnePos = flBuf.size() - 1;
        fl.writeShort(0);
        fl.writeByte(0xb2);
        fl.writeShort(frBooleanFalse);
        fl.writeByte(0xa7);
        int flGotoPos = flBuf.size() - 1;
        fl.writeShort(0);
        int flTruePos = flBuf.size();
        fl.writeByte(0xb2);
        fl.writeShort(frBooleanTrue);
        int flDonePos = flBuf.size();
        fl.writeByte(0x53);
        fl.writeByte(0xb6);
        fl.writeShort(mrObjectEquals);
        fl.writeByte(0x57);
        fl.writeByte(0xb1);
        int flNullHandlerPos = flBuf.size();
        fl.writeByte(0x57);
        fl.writeByte(0xb1);
        byte[] flCode = flBuf.toByteArray();
        patchBranchOffset(flCode, flIfnePos, flTruePos);
        patchBranchOffset(flCode, flGotoPos, flDonePos);
        patchBranchOffset(flCode, flNullPos, flNullHandlerPos);

        byte[] closeCode = new byte[]{(byte) 0xb1};

        ByteArrayOutputStream outBuf = new ByteArrayOutputStream();
        DataOutputStream out = new DataOutputStream(outBuf);
        out.writeInt(0xCAFEBABE);
        out.writeShort(0);
        out.writeShort(49);
        out.writeShort(next);
        out.write(cpBuf.toByteArray());
        out.writeShort(0x0021);
        out.writeShort(cClass);
        out.writeShort(cSuper);
        out.writeShort(0);
        out.writeShort(2);
        out.writeShort(0x0001);
        out.writeShort(uHost);
        out.writeShort(uObjectDesc);
        out.writeShort(0);
        out.writeShort(0x0001);
        out.writeShort(uErr);
        out.writeShort(uBoolDesc);
        out.writeShort(0);
        out.writeShort(5);
        out.writeShort(0x0001);
        out.writeShort(uInit);
        out.writeShort(uVoidDesc);
        out.writeShort(1);
        writeCodeAttribute(out, uCode, 1, 1, ctorCode);
        out.writeShort(0x0001);
        out.writeShort(uWrite);
        out.writeShort(uWriteIntDesc);
        out.writeShort(1);
        writeCodeAttribute(out, uCode, 5, 2, wiCode);
        out.writeShort(0x0001);
        out.writeShort(uWrite);
        out.writeShort(uWriteBytesDesc);
        out.writeShort(1);
        writeCodeAttribute(out, uCode, 7, 4, wbCodeFinal);
        out.writeShort(0x0001);
        out.writeShort(uFlush);
        out.writeShort(uVoidDesc);
        out.writeShort(1);
        writeCodeAttribute(out, uCode, 6, 1, flCode);
        out.writeShort(0x0001);
        out.writeShort(uClose);
        out.writeShort(uVoidDesc);
        out.writeShort(1);
        writeCodeAttribute(out, uCode, 0, 1, closeCode);
        out.writeShort(0);
        out.flush();
        return outBuf.toByteArray();
    }

    private static void patchBranchOffset(byte[] code, int opcodePos, int targetPos) {
        int offset = targetPos - opcodePos;
        code[opcodePos + 1] = (byte) ((offset >>> 8) & 0xff);
        code[opcodePos + 2] = (byte) (offset & 0xff);
    }

    private static void writeCodeAttribute(DataOutputStream out, int codeAttrNameIdx, int maxStack, int maxLocals, byte[] code) throws IOException {
        out.writeShort(codeAttrNameIdx);
        out.writeInt(12 + code.length);
        out.writeShort(maxStack);
        out.writeShort(maxLocals);
        out.writeInt(code.length);
        out.write(code);
        out.writeShort(0);
        out.writeShort(0);
    }

    private static void cpUtf8(DataOutputStream out, String value) throws IOException {
        out.writeByte(1);
        out.writeUTF(value);
    }

    private static void cpClass(DataOutputStream out, int nameIdx) throws IOException {
        out.writeByte(7);
        out.writeShort(nameIdx);
    }

    private static void cpString(DataOutputStream out, int utf8Idx) throws IOException {
        out.writeByte(8);
        out.writeShort(utf8Idx);
    }

    private static void cpMethodref(DataOutputStream out, int classIdx, int natIdx) throws IOException {
        out.writeByte(10);
        out.writeShort(classIdx);
        out.writeShort(natIdx);
    }

    private static void cpFieldref(DataOutputStream out, int classIdx, int natIdx) throws IOException {
        out.writeByte(9);
        out.writeShort(classIdx);
        out.writeShort(natIdx);
    }

    private static void cpNameAndType(DataOutputStream out, int nameIdx, int descIdx) throws IOException {
        out.writeByte(12);
        out.writeShort(nameIdx);
        out.writeShort(descIdx);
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
