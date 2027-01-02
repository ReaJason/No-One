import java.io.BufferedReader;
import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.DataInputStream;
import java.io.EOFException;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileReader;
import java.io.IOException;
import java.io.PrintStream;
import java.io.PrintWriter;
import java.io.StringWriter;
import java.lang.management.ManagementFactory;
import java.lang.reflect.Array;
import java.lang.reflect.Constructor;
import java.lang.reflect.Field;
import java.lang.reflect.InvocationTargetException;
import java.lang.reflect.Method;
import java.lang.reflect.Modifier;
import java.nio.ByteOrder;
import java.security.MessageDigest;
import java.security.SecureRandom;
import java.util.ArrayList;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.concurrent.locks.ReentrantLock;

/**
 * Internal Java code execution runner (java.code_exec.snippet.runner v1.0.0)
 * for Java 5+ (bytecode 49.0).
 *
 * Single top-level class, zero inner/anonymous/synthetic classes, zero lambdas, Java 1.5 compatible.
 */
public final class JavaCodeExecRunnerPlugin extends ClassLoader implements Runnable {

    private static final int MAX_CLASSES = 64;
    private static final int MAX_TOTAL_BYTES = 2 * 1024 * 1024;
    private static final int MAX_PACK_BYTES = 2 * 1024 * 1024;
    private static final int DEFAULT_TIMEOUT_MS = 10000;
    private static final int MIN_TIMEOUT_MS = 100;
    private static final int MAX_TIMEOUT_MS = 60000;
    private static final int MAX_HUNG_THREADS = 8;
    private static final int MAX_OUTPUT_BYTES = 160 * 1024;
    private static final int MAX_STREAM_CAPTURE_BYTES = 256 * 1024;
    private static final int MAX_STACK_BYTES = 64 * 1024;
    private static final int MAX_MESSAGE = 2000;

    private static final Method NIO_FILE_TO_PATH;
    private static final Method NIO_PATH_TO_REAL;
    private static final Method NIO_FILES_IS_SYMLINK;
    private static final Object NIO_EMPTY_LINK_OPTS;
    private static final ReentrantLock LOCAL_CAPTURE_LOCK = new ReentrantLock();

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

    // Root instance state
    private final String hostId;
    private final Object hungLock;
    private int hungThreads;
    private volatile Object hostRef;

    // Disposable worker/classloader instance state
    private final JavaCodeExecRunnerPlugin rootOwner;
    private Map classBytesByName;
    private final String mainClassName;
    private final String mode;
    private final String requestedMethod;
    private final boolean allowDefaultToString;
    private String[] snippetArgs;
    private Map snippetParams;
    private Object captureHost;
    private Object captureSlot;
    private Object localTarget;
    private String localObjectHandle;
    private volatile boolean targetInjectionAttempted;
    private volatile boolean targetFieldInjected;
    private volatile boolean bodyStdoutFallback;

    private boolean workerFinished;
    private boolean countedAsHung;
    private volatile boolean done;
    private volatile boolean ok;
    private volatile String errorCode;
    private volatile String errorMessage;
    private volatile String resultText;
    private volatile String bufferedText;
    private volatile String returnClassName;
    private volatile String invokedMethodName;
    private volatile String invokedMethodSig;
    private volatile String exceptionClass;
    private volatile String exceptionMessage;
    private volatile String stackTrace;
    private volatile String stackTruncated;

    public JavaCodeExecRunnerPlugin() {
        super();
        this.hostId = "host_" + randomHex(8);
        this.hungLock = new Object();
        this.hungThreads = 0;
        this.rootOwner = null;
        this.classBytesByName = null;
        this.mainClassName = null;
        this.mode = null;
        this.requestedMethod = null;
        this.allowDefaultToString = true;
        this.snippetArgs = null;
        this.snippetParams = null;
    }

    JavaCodeExecRunnerPlugin(ClassLoader parent, Map extraClasses) {
        super(parent);
        this.hostId = null;
        this.hungLock = null;
        this.rootOwner = null;
        this.classBytesByName = extraClasses != null ? new LinkedHashMap(extraClasses) : new LinkedHashMap();
        this.mainClassName = null;
        this.mode = null;
        this.requestedMethod = null;
        this.allowDefaultToString = true;
        this.snippetArgs = null;
        this.snippetParams = null;
    }

    JavaCodeExecRunnerPlugin(
            JavaCodeExecRunnerPlugin rootOwner,
            ClassLoader parent,
            Map classBytesByName,
            String mainClassName,
            String mode,
            String requestedMethod,
            boolean allowDefaultToString,
            String[] snippetArgs,
            Map snippetParams) {
        super(parent);
        this.hostId = null;
        this.hungLock = null;
        this.rootOwner = rootOwner;
        this.classBytesByName = classBytesByName;
        this.mainClassName = mainClassName;
        this.mode = mode;
        this.requestedMethod = requestedMethod;
        this.allowDefaultToString = allowDefaultToString;
        this.snippetArgs = snippetArgs;
        this.snippetParams = snippetParams;
    }

    protected Class findClass(String name) throws ClassNotFoundException {
        if (name != null && !name.startsWith("java.")) {
            byte[] bytes = null;
            synchronized (this) {
                if (classBytesByName != null) {
                    bytes = (byte[]) classBytesByName.remove(name);
                }
            }
            if (bytes != null) {
                return defineClass(name, bytes, 0, bytes.length);
            }
        }
        throw new ClassNotFoundException(name);
    }

    protected synchronized Class loadClass(String name, boolean resolve) throws ClassNotFoundException {
        if (name != null && !name.startsWith("java.")) {
            Class already = findLoadedClass(name);
            if (already != null) {
                if (resolve) {
                    resolveClass(already);
                }
                return already;
            }
            if (classBytesByName != null && classBytesByName.containsKey(name)) {
                Class loaded = findClass(name);
                if (resolve) {
                    resolveClass(loaded);
                }
                return loaded;
            }
        }
        return super.loadClass(name, resolve);
    }

    private synchronized void disposeInputs() {
        if (this.classBytesByName != null) {
            this.classBytesByName.clear();
            this.classBytesByName = null;
        }
        this.snippetArgs = null;
        this.snippetParams = null;
    }

    private int currentHungThreads() {
        if (hungLock == null) return 0;
        synchronized (hungLock) {
            return hungThreads;
        }
    }

    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (ctx.length < 1 || !(ctx[0] instanceof String)) return false;
        String action = (String) ctx[0];
        if ("host_bind".equals(action)) {
            if (ctx.length >= 2) this.hostRef = ctx[1];
            return true;
        }
        if ("hung_threads".equals(action)) {
            if (ctx.length >= 2 && ctx[1] instanceof Object[]) {
                ((Object[]) ctx[1])[0] = Integer.valueOf(currentHungThreads());
            }
            return true;
        }
        if ("close".equals(action)) return true;
        if (!"exec".equals(action) || ctx.length < 3) return false;
        if (ctx[1] instanceof Map && ctx[2] instanceof Map) {
            runExec((Map) ctx[1], (Map) ctx[2]);
            return true;
        }
        return false;
    }

    private void runExec(Map args, Map out) {
        try {
            String action = argString(args, "action", "").trim().toLowerCase();
            if ("probe".equals(action)) {
                handleProbe(args, out);
                return;
            }
            if ("run_snippet".equals(action)) {
                handleRunSnippet(args, out);
                return;
            }
            if ("hung_threads".equals(action)) {
                out.put("ok", "1");
                out.put("hung_exec_threads", String.valueOf(currentHungThreads()));
                return;
            }
            setErr(out, "invalid_action", "unsupported action: " + preview(action, 64));
        } catch (Throwable t) {
            try {
                out.put("host_id", hostId);
                putStructuredException(out, t);
                setErr(out, "invocation_failed", describe(t));
            } catch (Throwable ignored) {}
        }
    }

    // ==================== Probe action ====================

    private void handleProbe(Map args, Map out) {
        String javaVersion = System.getProperty("java.version", "");
        String javaVmVersion = System.getProperty("java.vm.version", "");
        String javaVendor = System.getProperty("java.vendor", "");
        String javaVmName = System.getProperty("java.vm.name", "");
        String classVersion = System.getProperty("java.class.version", "");
        int[] targetVer = parseTargetClassVersion();
        String osName = System.getProperty("os.name", "");
        String osArch = System.getProperty("os.arch", "");
        String bits = detectBits(osArch);
        String endian = detectEndian();
        String pid = detectPid();
        String tmpDir = System.getProperty("java.io.tmpdir", "");
        String workDir = System.getProperty("user.dir", "");

        String allowedRootsRaw = extractAllowedRoots(args);
        String stagingCandidate = argString(args, "staging_path", "").trim();
        if (stagingCandidate.length() == 0) {
            stagingCandidate = argString(args, "staging_dir", "").trim();
        }
        if (hasAllowedRoots(allowedRootsRaw) && stagingCandidate.length() > 0) {
            String canon = canonicalizeWithinAllowedRoots(stagingCandidate, allowedRootsRaw);
            if (canon == null) {
                setErr(out, "path_not_allowed", "staging_path outside allowed_roots: " + stagingCandidate);
                return;
            }
            stagingCandidate = canon;
        }
        File stagingDir = selectStagingDir(stagingCandidate, allowedRootsRaw, tmpDir, workDir);
        if (hasAllowedRoots(allowedRootsRaw) && stagingDir == null) {
            setErr(out, "path_not_allowed", "no valid staging directory within allowed_roots");
            return;
        }
        String stagingPath = stagingDir != null ? stagingDir.getPath() : "";
        boolean writable = stagingDir != null && testDirWritable(stagingDir);
        String noexec = detectNoExec(stagingDir, osName);

        out.put("ok", "1");
        out.put("host_id", hostId);
        out.put("java_version", javaVersion);
        out.put("java_vm_version", javaVmVersion);
        out.put("java_vendor", javaVendor);
        out.put("java_vm_name", javaVmName);
        out.put("class_version", classVersion);
        out.put("class_major", String.valueOf(targetVer[0]));
        out.put("pid", pid);
        out.put("os_name", osName);
        out.put("os_arch", osArch);
        out.put("bits", bits);
        out.put("endian", endian);
        out.put("tmp_dir", tmpDir);
        out.put("work_dir", workDir);
        out.put("staging_dir", stagingPath);
        out.put("staging_writable", writable ? "1" : "0");
        out.put("staging_noexec", noexec);
        out.put("jna_status", "not_installed");
        out.put("active_jars", "0");
        out.put("active_uploads", "0");
        out.put("helper_available", "0");
        out.put("hung_exec_threads", String.valueOf(currentHungThreads()));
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

    private static String detectBits(String arch) {
        String model = System.getProperty("sun.arch.data.model", "").trim();
        if ("32".equals(model) || "64".equals(model)) return model;
        String lower = arch == null ? "" : arch.toLowerCase();
        if (lower.indexOf("64") >= 0) return "64";
        if (lower.indexOf("86") >= 0 || lower.indexOf("arm") >= 0) return "32";
        return "";
    }

    private static String detectEndian() {
        String prop = System.getProperty("sun.cpu.endian", "").trim().toLowerCase();
        if ("little".equals(prop) || "big".equals(prop)) return prop;
        try {
            ByteOrder order = ByteOrder.nativeOrder();
            if (order == ByteOrder.LITTLE_ENDIAN) return "little";
            if (order == ByteOrder.BIG_ENDIAN) return "big";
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
            if (f.isDirectory() && testDirWritable(f)) return f;
        }
        if (!candidates.isEmpty()) return (File) candidates.get(0);
        return null;
    }

    private static boolean testDirWritable(File dir) {
        if (dir == null || !dir.isDirectory()) return false;
        File probe = null;
        try {
            probe = File.createTempFile(".tmp-", ".tmp", dir);
            return probe.exists();
        } catch (Throwable ignored) {
            return false;
        } finally {
            if (probe != null) {
                try { probe.delete(); } catch (Throwable ignored) {}
            }
        }
    }

    private static String detectNoExec(File dir, String osName) {
        if (dir == null) return "unknown";
        String lowerOs = osName == null ? "" : osName.toLowerCase();
        if (lowerOs.indexOf("linux") < 0) return "unknown";
        String target = canonicalizePath(dir.getPath());
        if (target == null) target = dir.getAbsolutePath();
        File mountInfo = new File("/proc/self/mountinfo");
        if (mountInfo.isFile() && mountInfo.canRead()) {
            String res = parseMountInfo(mountInfo, target);
            if (res != null) return res;
        }
        File mounts = new File("/proc/mounts");
        if (mounts.isFile() && mounts.canRead()) {
            String res = parseProcMounts(mounts, target);
            if (res != null) return res;
        }
        return "unknown";
    }

    private static String parseMountInfo(File file, String targetPath) {
        BufferedReader br = null;
        try {
            br = new BufferedReader(new FileReader(file));
            String line;
            int bestLen = -1;
            String bestOpts = "";
            while ((line = br.readLine()) != null) {
                String[] parts = line.split(" ");
                if (parts.length < 6) continue;
                String mountPoint = unescapeMountPath(parts[4]);
                if (!matchesMountPrefix(targetPath, mountPoint)) continue;
                if (mountPoint.length() > bestLen) {
                    bestLen = mountPoint.length();
                    String opts = parts[5];
                    int sep = line.indexOf(" - ");
                    if (sep > 0) {
                        String[] after = line.substring(sep + 3).split(" ");
                        if (after.length >= 3) opts = opts + "," + after[2];
                    }
                    bestOpts = opts;
                }
            }
            if (bestLen < 0) return null;
            return hasNoExecOption(bestOpts) ? "1" : "0";
        } catch (Throwable ignored) {
            return null;
        } finally {
            if (br != null) {
                try { br.close(); } catch (Throwable ignored) {}
            }
        }
    }

    private static String parseProcMounts(File file, String targetPath) {
        BufferedReader br = null;
        try {
            br = new BufferedReader(new FileReader(file));
            String line;
            int bestLen = -1;
            String bestOpts = "";
            while ((line = br.readLine()) != null) {
                String[] parts = line.split(" ");
                if (parts.length < 4) continue;
                String mountPoint = unescapeMountPath(parts[1]);
                if (!matchesMountPrefix(targetPath, mountPoint)) continue;
                if (mountPoint.length() > bestLen) {
                    bestLen = mountPoint.length();
                    bestOpts = parts[3];
                }
            }
            if (bestLen < 0) return null;
            return hasNoExecOption(bestOpts) ? "1" : "0";
        } catch (Throwable ignored) {
            return null;
        } finally {
            if (br != null) {
                try { br.close(); } catch (Throwable ignored) {}
            }
        }
    }

    private static boolean matchesMountPrefix(String targetPath, String mountPoint) {
        if ("/".equals(mountPoint)) return targetPath.startsWith("/");
        return targetPath.equals(mountPoint) || targetPath.startsWith(mountPoint + "/");
    }

    private static boolean hasNoExecOption(String opts) {
        String[] tokens = opts.split(",");
        for (int i = 0; i < tokens.length; i++) {
            if ("noexec".equals(tokens[i].trim())) return true;
        }
        return false;
    }

    private static String unescapeMountPath(String raw) {
        return raw.replace("\\040", " ").replace("\\011", "\t").replace("\\012", "\n").replace("\\134", "\\");
    }

    // ==================== Snippet execution action ====================

    private void handleRunSnippet(Map args, Map out) {
        long started = System.currentTimeMillis();
        out.put("host_id", hostId);
        out.put("truncated", "0");

        String mainClass = argString(args, "main_class", "").trim();
        if (mainClass.length() == 0) {
            setErr(out, "invalid_argument", "main_class is required");
            return;
        }
        String mode = argString(args, "mode", "body").trim().toLowerCase();
        String requestedMethod = argString(args, "method", "").trim();
        String allowDefaultRaw = argString(args, "allow_default_to_string", "").trim();
        boolean allowDefault = allowDefaultRaw.length() == 0 ? true : isTrueString(allowDefaultRaw);
        String allowedRootsRaw = extractAllowedRoots(args);

        synchronized (hungLock) {
            if (hungThreads >= MAX_HUNG_THREADS) {
                setErr(out, "too_many_active_executions",
                        "maximum hung snippet execution threads reached (" + hungThreads + "/" + MAX_HUNG_THREADS + ")");
                return;
            }
        }

        String parentKind = argString(args, "parent_kind", "tccl").trim().toLowerCase();
        String parentJarId = argString(args, "parent_jar_id", "").trim();
        if (parentJarId.length() == 0) {
            parentJarId = argString(args, "parent_jar_ids", "").trim();
        }
        String parentLoaderId = argString(args, "parent_loader_id", "").trim();
        if (parentKind.length() == 0) parentKind = "tccl";
        out.put("parent_kind", parentKind);

        String objectHandle = argString(args, "object_handle", "").trim();
        Object resolvedTarget = null;
        boolean objectHandleResolved = false;
        String objectHandleStatus = "";
        String objectHandleError = "";
        if (objectHandle.length() > 0) {
            Object host = this.hostRef;
            if (host != null) {
                Object[] hidHolder = new Object[1];
                try { host.equals(new Object[]{"host_id", hidHolder}); } catch (Throwable ignored) {}
                if (hidHolder[0] != null) out.put("host_id", String.valueOf(hidHolder[0]));
                Object[] holder = new Object[1];
                Object[] errHolder = new Object[1];
                boolean resolved = false;
                try {
                    resolved = host.equals(new Object[]{"resolve_object_handle", objectHandle, holder, errHolder});
                } catch (Throwable ignored) {}
                if (resolved && holder[0] != null) {
                    resolvedTarget = holder[0];
                    objectHandleResolved = true;
                    objectHandleStatus = "resolved";
                } else {
                    String rawErr = errHolder[0] != null ? String.valueOf(errHolder[0]) : "";
                    int colon = rawErr.indexOf(':');
                    if (colon > 0) objectHandleError = rawErr.substring(colon + 1);
                    if (rawErr.startsWith("handle_expired:")) {
                        objectHandleStatus = "expired";
                    } else {
                        objectHandleStatus = "not_found";
                    }
                }
            } else {
                objectHandleStatus = "not_found";
            }
            out.put("object_handle_status", objectHandleStatus);
        }

        ClassLoader parentLoader;
        if ("object".equals(parentKind)) {
            parentLoader = Thread.currentThread().getContextClassLoader();
            if (parentLoader == null) parentLoader = JavaCodeExecRunnerPlugin.class.getClassLoader();
            if (!objectHandleResolved) {
                String status = objectHandleStatus.length() == 0 ? "not_found" : objectHandleStatus;
                out.put("object_handle_status", status);
                if ("expired".equals(status)) {
                    setErr(out, "handle_expired", objectHandleError.length() > 0
                            ? objectHandleError
                            : "object handle expired or garbage-collected: " + objectHandle);
                } else {
                    setErr(out, "handle_not_found", objectHandleError.length() > 0
                            ? objectHandleError
                            : (objectHandle.length() == 0
                                    ? "object_handle is required when parent kind is 'object'"
                                    : "object handle not found on host: " + objectHandle));
                }
                return;
            }
            ClassLoader targetLoader = resolvedTarget != null ? resolvedTarget.getClass().getClassLoader() : null;
            if (targetLoader != null) parentLoader = targetLoader;
        } else if ("tccl".equals(parentKind) || "target_tccl".equals(parentKind)) {
            parentLoader = Thread.currentThread().getContextClassLoader();
            if (parentLoader == null) parentLoader = JavaCodeExecRunnerPlugin.class.getClassLoader();
            if (objectHandleResolved) {
                ClassLoader targetLoader = resolvedTarget != null ? resolvedTarget.getClass().getClassLoader() : null;
                if (targetLoader != null) parentLoader = targetLoader;
            }
        } else if ("system".equals(parentKind) || "target_system".equals(parentKind)) {
            parentLoader = ClassLoader.getSystemClassLoader();
            if (parentLoader == null) parentLoader = JavaCodeExecRunnerPlugin.class.getClassLoader();
        } else if ("jdk_only".equals(parentKind)) {
            parentLoader = resolveJdkOnlyClassLoader();
        } else if ("jar".equals(parentKind) || "jars".equals(parentKind)) {
            List jarIds = splitParentJarIds(parentJarId);
            if (jarIds.isEmpty()) {
                setErr(out, "invalid_argument", "jars".equals(parentKind)
                        ? "parent jar_ids is required when parent kind is 'jars'"
                        : "parent jar_id is required when parent kind is 'jar'");
                return;
            }
            Object host = this.hostRef;
            if (host == null) {
                if (hasAllowedRoots(allowedRootsRaw)) {
                    setErr(out, "path_not_allowed", "JAR host is not bound for allowed_roots validation: " + parentJarId);
                } else {
                    setErr(out, "handle_not_found", "JAR host is not loaded or handle not found: " + parentJarId);
                }
                return;
            }
            Object[] hidHolder = new Object[1];
            try { host.equals(new Object[]{"host_id", hidHolder}); } catch (Throwable ignored) {}
            if (hidHolder[0] != null) out.put("host_id", String.valueOf(hidHolder[0]));

            String expectedShaRaw = argString(args, "expected_parent_jar_sha256", "").trim().toLowerCase();
            String[] expectedShas = expectedShaRaw.length() > 0 ? expectedShaRaw.split(",", -1) : new String[0];
            StringBuffer joinedIds = new StringBuffer();
            for (int i = 0; i < jarIds.size(); i++) {
                String singleJarId = (String) jarIds.get(i);
                if (i > 0) joinedIds.append(',');
                joinedIds.append(singleJarId);
                Object[] jarHolder = new Object[1];
                boolean found = host.equals(new Object[]{"get_jar", singleJarId, jarHolder});
                if (!found || !(jarHolder[0] instanceof Object[])) {
                    setErr(out, "handle_not_found", "JAR handle not found on host " + String.valueOf(hidHolder[0]) + ": " + singleJarId);
                    return;
                }
                Object[] meta = (Object[]) jarHolder[0];
                if (hasAllowedRoots(allowedRootsRaw)
                        && !checkJarAllowedRoots(host, singleJarId, allowedRootsRaw, out)) {
                    return;
                }
                String expectedSha = i < expectedShas.length ? expectedShas[i].trim() : "";
                String loadedSha = meta.length > 4 && meta[4] != null ? String.valueOf(meta[4]).toLowerCase() : "";
                String actualSha = loadedSha;
                if (meta.length > 3 && "disk".equals(String.valueOf(meta[1]))) {
                    String diskPath = String.valueOf(meta[3]);
                    if (hasAllowedRoots(allowedRootsRaw) && canonicalizeWithinAllowedRoots(diskPath, allowedRootsRaw) == null) {
                        setErr(out, "path_not_allowed", "parent disk JAR path outside allowed_roots: " + singleJarId);
                        return;
                    }
                    File diskFile = new File(diskPath);
                    String liveSha = diskFile.isFile() ? fileSha256Hex(diskFile) : "";
                    if (liveSha.length() == 0 || (loadedSha.length() > 0 && !loadedSha.equals(liveSha))) {
                        setErr(out, "jar_digest_mismatch", "disk JAR changed on target since load (expected " + loadedSha + ", got " + liveSha + ")");
                        return;
                    }
                    actualSha = liveSha;
                }
                if (expectedSha.length() > 0 && !expectedSha.equals(actualSha)) {
                    setErr(out, "jar_digest_mismatch", "loaded JAR sha256 " + actualSha + " differs from compile-time sha256 " + expectedSha);
                    return;
                }
                if (!(meta[0] instanceof ClassLoader)) {
                    setErr(out, "handle_not_found", "JAR handle loader unavailable: " + singleJarId);
                    return;
                }
            }
            Object[] loaderHolder = new Object[1];
            Object[] errHolder = new Object[1];
            boolean resolved = host.equals(new Object[]{"resolve_parent_loader", parentKind, joinedIds.toString(),
                    allowedRootsRaw, loaderHolder, errHolder});
            if (!resolved && errHolder[0] == null && loaderHolder[0] == null) {
                resolved = host.equals(new Object[]{"resolve_parent_loader", parentKind, joinedIds.toString(),
                        loaderHolder, errHolder});
            }
            if (!resolved || !(loaderHolder[0] instanceof ClassLoader)) {
                String rawErr = errHolder[0] != null ? String.valueOf(errHolder[0]) : ("handle_not_found:JAR handle not found: " + parentJarId);
                int colon = rawErr.indexOf(':');
                String ec = colon > 0 ? rawErr.substring(0, colon) : "handle_not_found";
                String em = colon > 0 ? rawErr.substring(colon + 1) : rawErr;
                setErr(out, ec, em);
                return;
            }
            parentLoader = (ClassLoader) loaderHolder[0];
            if (hasAllowedRoots(allowedRootsRaw)
                    && !checkLocalAncestorAllowedRoots(parentLoader, allowedRootsRaw, out)) {
                return;
            }
        } else if ("loader".equals(parentKind)) {
            if (parentLoaderId.length() == 0) {
                setErr(out, "invalid_argument", "parent loader_id is required when parent kind is 'loader'");
                return;
            }
            Object host = this.hostRef;
            if (host == null) {
                setErr(out, "loader_not_found", "ClassLoader host is not bound: " + parentLoaderId);
                return;
            }
            Object[] hidHolder = new Object[1];
            try { host.equals(new Object[]{"host_id", hidHolder}); } catch (Throwable ignored) {}
            if (hidHolder[0] != null) out.put("host_id", String.valueOf(hidHolder[0]));
            Object[] loaderHolder = new Object[1];
            Object[] errHolder = new Object[1];
            boolean resolved = host.equals(new Object[]{"resolve_parent_loader", "loader", parentLoaderId,
                    allowedRootsRaw, loaderHolder, errHolder});
            if (!resolved && errHolder[0] == null && loaderHolder[0] == null && !hasAllowedRoots(allowedRootsRaw)) {
                resolved = host.equals(new Object[]{"resolve_parent_loader", "loader", parentLoaderId, loaderHolder, errHolder});
            }
            if (!resolved || !(loaderHolder[0] instanceof ClassLoader)) {
                String rawErr = errHolder[0] != null
                        ? String.valueOf(errHolder[0])
                        : (hasAllowedRoots(allowedRootsRaw)
                                ? "path_not_allowed:ClassLoader host cannot enforce allowed_roots: " + parentLoaderId
                                : "loader_not_found:ClassLoader not found: " + parentLoaderId);
                int colon = rawErr.indexOf(':');
                String ec = colon > 0 ? rawErr.substring(0, colon) : "loader_not_found";
                String em = colon > 0 ? rawErr.substring(colon + 1) : rawErr;
                setErr(out, ec, em);
                return;
            }
            parentLoader = (ClassLoader) loaderHolder[0];
            if (hasAllowedRoots(allowedRootsRaw)
                    && !checkLocalAncestorAllowedRoots(parentLoader, allowedRootsRaw, out)) {
                return;
            }
        } else {
            setErr(out, "invalid_argument", "unsupported parent kind: " + preview(parentKind, 64));
            return;
        }

        Map classBytes = extractClassMap(args, out);
        if (classBytes == null) {
            return;
        }
        if (classBytes.isEmpty()) {
            setErr(out, "invalid_argument", "compiled classes are required");
            return;
        }
        if (classBytes.size() > MAX_CLASSES) {
            setErr(out, "too_many_classes", "class count " + classBytes.size() + " exceeds limit of " + MAX_CLASSES);
            return;
        }

        int[] targetVer = parseTargetClassVersion();
        int totalBytes = 0;
        int maxClassMajor = 0;
        for (Iterator it = classBytes.entrySet().iterator(); it.hasNext();) {
            Map.Entry entry = (Map.Entry) it.next();
            byte[] b = (byte[]) entry.getValue();
            if (b == null || b.length < 8
                    || (b[0] & 0xFF) != 0xCA || (b[1] & 0xFF) != 0xFE
                    || (b[2] & 0xFF) != 0xBA || (b[3] & 0xFF) != 0xBE) {
                setErr(out, "invalid_class_bytes", "invalid classfile bytes for " + entry.getKey());
                return;
            }
            totalBytes += b.length;
            if (totalBytes > MAX_TOTAL_BYTES) {
                setErr(out, "artifact_too_large", "total class bytes exceed limit of " + MAX_TOTAL_BYTES);
                return;
            }
            int minor = ((b[4] & 0xFF) << 8) | (b[5] & 0xFF);
            int major = ((b[6] & 0xFF) << 8) | (b[7] & 0xFF);
            if (major > maxClassMajor) maxClassMajor = major;
            if (targetVer[0] > 0 && (major > targetVer[0] || (major == targetVer[0] && minor > targetVer[1]))) {
                out.put("class_major", String.valueOf(major));
                out.put("target_class_major", String.valueOf(targetVer[0]));
                setErr(out, "class_version_unsupported",
                        "class " + entry.getKey() + " version " + major + "." + minor + " exceeds target JVM max " + targetVer[0] + "." + targetVer[1]);
                return;
            }
        }
        out.put("class_major", String.valueOf(maxClassMajor));

        String[] sArgs = extractStringArray(args.get("snippet_args"));
        Map sParams = extractStringMap(args.get("snippet_params"));
        int timeoutMs = parseTimeoutMs(argString(args, "timeout_ms", ""));

        JavaCodeExecRunnerPlugin worker = new JavaCodeExecRunnerPlugin(
                this,
                parentLoader,
                classBytes,
                mainClass,
                mode,
                requestedMethod,
                allowDefault,
                sArgs,
                sParams);

        Object captureHost = this.hostRef;
        Thread thread = null;
        Object[] captureSnap = null;
        boolean hostCapture = false;
        Object hostCaptureSlot = null;
        boolean localCapture = false;
        PrintStream localOrigOut = null;
        PrintStream localOrigErr = null;
        PrintStream localCapOut = null;
        PrintStream localCapErr = null;
        ByteArrayOutputStream localOutBuf = null;
        ByteArrayOutputStream localErrBuf = null;
        boolean interrupted = false;
        boolean timedOut = false;

        try {
            if (captureHost != null) {
                Object[] slotHolder = new Object[1];
                try {
                    if (captureHost.equals(new Object[]{"stream_capture_create", slotHolder})
                            && slotHolder[0] instanceof Object[]) {
                        hostCaptureSlot = slotHolder[0];
                        hostCapture = true;
                    }
                } catch (Throwable ignored) {}
            }
            if (!hostCapture) {
                LOCAL_CAPTURE_LOCK.lock();
                localCapture = true;
                localOrigOut = System.out;
                localOrigErr = System.err;
                localOutBuf = new ByteArrayOutputStream();
                localErrBuf = new ByteArrayOutputStream();
                try {
                    localCapOut = new PrintStream(localOutBuf, true, "UTF-8");
                    localCapErr = new PrintStream(localErrBuf, true, "UTF-8");
                } catch (Throwable ignored) {
                    localCapOut = new PrintStream(localOutBuf, true);
                    localCapErr = new PrintStream(localErrBuf, true);
                }
                System.setOut(localCapOut);
                System.setErr(localCapErr);
            }

            worker.captureHost = hostCapture ? captureHost : null;
            worker.captureSlot = hostCapture ? hostCaptureSlot : null;
            worker.localTarget = objectHandleResolved ? resolvedTarget : null;
            worker.localObjectHandle = objectHandle;

            thread = new Thread(worker, "eval-task-worker");
            thread.setDaemon(true);
            thread.start();
            try {
                thread.join((long) timeoutMs);
            } catch (InterruptedException ie) {
                Thread.currentThread().interrupt();
                interrupted = true;
                try { thread.interrupt(); } catch (Throwable ignored) {}
            }
            if (!interrupted) {
                synchronized (hungLock) {
                    if (!worker.workerFinished && !worker.done) {
                        timedOut = true;
                        worker.countedAsHung = true;
                        hungThreads++;
                    }
                }
            }
        } finally {
            try {
                if (hostCapture) {
                    captureSnap = finishHostStreamCapture(captureHost, hostCaptureSlot);
                } else if (localCapture) {
                    try { if (localCapOut != null) localCapOut.flush(); } catch (Throwable ignored) {}
                    try { if (localCapErr != null) localCapErr.flush(); } catch (Throwable ignored) {}
                    int outTotal = 0;
                    int errTotal = 0;
                    byte[] ob = new byte[0];
                    byte[] eb = new byte[0];
                    if (localOutBuf != null) {
                        synchronized (localOutBuf) {
                            outTotal = localOutBuf.size();
                            ob = snapshotCapped(localOutBuf, MAX_STREAM_CAPTURE_BYTES);
                        }
                    }
                    if (localErrBuf != null) {
                        synchronized (localErrBuf) {
                            errTotal = localErrBuf.size();
                            eb = snapshotCapped(localErrBuf, MAX_STREAM_CAPTURE_BYTES);
                        }
                    }
                    captureSnap = new Object[]{ob, eb, Integer.valueOf(outTotal), Integer.valueOf(errTotal)};
                }
            } finally {
                if (localCapture) {
                    try { System.setOut(localOrigOut); } catch (Throwable ignored) {}
                    try { System.setErr(localOrigErr); } catch (Throwable ignored) {}
                    try { LOCAL_CAPTURE_LOCK.unlock(); } catch (Throwable ignored) {}
                }
                localOutBuf = null;
                localErrBuf = null;
            }
        }

        if (!interrupted && !timedOut && objectHandleResolved && worker.targetInjectionAttempted && !worker.targetFieldInjected) {
            out.put("object_handle_status", "target_field_missing");
        }

        long duration = System.currentTimeMillis() - started;
        if (duration < 0L) duration = 0L;
        out.put("duration_ms", String.valueOf(duration));
        out.put("class_name", mainClass);

        if (interrupted) {
            worker.disposeInputs();
            String interruptedTrunc = emitCapturedStreams(out, captureSnap, "0");
            out.put("truncated", interruptedTrunc);
            setErr(out, "execution_interrupted", "waiting for snippet execution interrupted");
            return;
        }

        if (timedOut) {
            if (thread != null) {
                try { thread.interrupt(); } catch (Throwable ignored) {}
            }
            worker.disposeInputs();
            String timeoutTrunc = emitCapturedStreams(out, captureSnap, "0");
            out.put("truncated", timeoutTrunc);
            out.put("timed_out", "1");
            setErr(out, "execution_timeout", "snippet execution timed out after " + timeoutMs + " ms (daemon thread interrupted; JVM cannot force-kill blocked code)");
            return;
        }

        worker.disposeInputs();

        if (!worker.ok) {
            String errTruncated = emitCapturedStreams(out, captureSnap, "0");
            out.put("truncated", errTruncated);
            if (worker.exceptionClass != null) out.put("exception_class", worker.exceptionClass);
            if (worker.exceptionMessage != null) out.put("exception_message", worker.exceptionMessage);
            if (worker.stackTrace != null) out.put("stack_trace", worker.stackTrace);
            if (worker.stackTruncated != null) out.put("stack_truncated", worker.stackTruncated);
            setErr(out, worker.errorCode != null ? worker.errorCode : "invocation_failed",
                    worker.errorMessage != null ? worker.errorMessage : "snippet execution failed");
            return;
        }

        String capturedStdout = capturedStdoutText(captureSnap);
        String res;
        String buf;
        if ("body".equals(mode) && worker.bodyStdoutFallback) {
            res = capturedStdout;
            buf = "";
        } else if ("body".equals(mode)) {
            res = worker.resultText == null ? "" : worker.resultText;
            buf = capturedStdout;
        } else {
            res = worker.resultText == null ? "null" : worker.resultText;
            buf = worker.bufferedText == null ? "" : worker.bufferedText;
        }
        String truncated = "0";
        try {
            byte[] resBytes = res.getBytes("UTF-8");
            byte[] bufBytes = buf.getBytes("UTF-8");
            if (resBytes.length + bufBytes.length > MAX_OUTPUT_BYTES) {
                int resBudget = MAX_OUTPUT_BYTES;
                if (resBytes.length > resBudget) {
                    out.put("result_total_bytes", String.valueOf(resBytes.length));
                    res = truncateUtf8(res, resBudget);
                    buf = "";
                } else {
                    int bufBudget = resBudget - resBytes.length;
                    buf = truncateUtf8(buf, bufBudget);
                }
                truncated = "1";
            }
        } catch (Throwable ignored) {}

        truncated = emitCapturedStreams(out, captureSnap, truncated);

        out.put("ok", "1");
        out.put("result", res);
        if (buf.length() > 0) out.put("buffered_output", buf);
        String resultType = worker.returnClassName != null ? worker.returnClassName : "java.lang.String";
        if ("body".equals(mode) && worker.bodyStdoutFallback) resultType = "java.lang.String";
        out.put("result_type", resultType);
        if (worker.invokedMethodName != null && worker.invokedMethodName.length() > 0) {
            out.put("method", worker.invokedMethodName);
        }
        if (worker.invokedMethodSig != null && worker.invokedMethodSig.length() > 0) {
            out.put("method_signature", worker.invokedMethodSig);
        }
        out.put("truncated", truncated);
        out.put("timed_out", "0");
    }

    private static Object[] finishHostStreamCapture(Object host, Object slot) {
        if (host == null || slot == null) return null;
        Object[] snap = new Object[4];
        try {
            if (host.equals(new Object[]{"stream_capture_finish", slot, snap})) {
                return snap;
            }
        } catch (Throwable ignored) {}
        return null;
    }

    private static byte[] captureSnapshotBytes(Object[] snap, int index) {
        if (snap == null || snap.length <= index || !(snap[index] instanceof byte[])) {
            return new byte[0];
        }
        return (byte[]) snap[index];
    }

    private static int captureSnapshotTotal(Object[] snap, int index, int fallback) {
        if (snap != null && snap.length > index && snap[index] instanceof Number) {
            return ((Number) snap[index]).intValue();
        }
        return fallback;
    }

    private static String decodeUtf8Capped(byte[] data) {
        if (data == null || data.length == 0) return "";
        int end = data.length;
        int i = end - 1;
        int cont = 0;
        while (i >= 0 && cont < 3 && (data[i] & 0xC0) == 0x80) {
            i--;
            cont++;
        }
        if (i >= 0) {
            int lead = data[i] & 0xFF;
            int expected = 0;
            if (lead >= 0xC2 && lead <= 0xDF) expected = 2;
            else if (lead >= 0xE0 && lead <= 0xEF) expected = 3;
            else if (lead >= 0xF0 && lead <= 0xF4) expected = 4;
            else if (lead < 0x80) expected = 1;
            if (expected > 0 && (end - i) < expected) {
                end = i;
            }
        }
        try {
            return new String(data, 0, end, "UTF-8");
        } catch (Throwable ignored) {
            return new String(data, 0, end);
        }
    }

    private static String capturedStdoutText(Object[] snap) {
        byte[] raw = captureSnapshotBytes(snap, 0);
        if (raw.length > MAX_STREAM_CAPTURE_BYTES) {
            byte[] cut = new byte[MAX_STREAM_CAPTURE_BYTES];
            System.arraycopy(raw, 0, cut, 0, MAX_STREAM_CAPTURE_BYTES);
            raw = cut;
        }
        return decodeUtf8Capped(raw);
    }

    private static String emitCapturedStreams(Map out, Object[] snap, String truncated) {
        String trunc = truncated == null ? "0" : truncated;
        byte[] outBytes = captureSnapshotBytes(snap, 0);
        byte[] errBytes = captureSnapshotBytes(snap, 1);
        int outTotal = captureSnapshotTotal(snap, 2, outBytes.length);
        int errTotal = captureSnapshotTotal(snap, 3, errBytes.length);
        if (outTotal < outBytes.length) outTotal = outBytes.length;
        if (errTotal < errBytes.length) errTotal = errBytes.length;

        boolean outTruncated = outBytes.length > MAX_STREAM_CAPTURE_BYTES || outTotal > MAX_STREAM_CAPTURE_BYTES;
        if (outBytes.length > MAX_STREAM_CAPTURE_BYTES) {
            byte[] cut = new byte[MAX_STREAM_CAPTURE_BYTES];
            System.arraycopy(outBytes, 0, cut, 0, MAX_STREAM_CAPTURE_BYTES);
            outBytes = cut;
        }
        out.put("stdout", decodeUtf8Capped(outBytes));
        out.put("stdout_total_bytes", String.valueOf(outTotal));
        out.put("stdout_truncated", outTruncated ? "1" : "0");
        if (outTruncated) trunc = "1";

        boolean errTruncated = errBytes.length > MAX_STREAM_CAPTURE_BYTES || errTotal > MAX_STREAM_CAPTURE_BYTES;
        if (errBytes.length > MAX_STREAM_CAPTURE_BYTES) {
            byte[] cut = new byte[MAX_STREAM_CAPTURE_BYTES];
            System.arraycopy(errBytes, 0, cut, 0, MAX_STREAM_CAPTURE_BYTES);
            errBytes = cut;
        }
        out.put("stderr", decodeUtf8Capped(errBytes));
        out.put("stderr_total_bytes", String.valueOf(errTotal));
        out.put("stderr_truncated", errTruncated ? "1" : "0");
        if (errTruncated) trunc = "1";

        return trunc;
    }

    private static byte[] snapshotCapped(ByteArrayOutputStream buf, int cap) {
        if (buf == null) return new byte[0];
        synchronized (buf) {
            int total = buf.size();
            if (total <= cap) return buf.toByteArray();
            byte[] raw = buf.toByteArray();
            byte[] cut = new byte[cap];
            System.arraycopy(raw, 0, cut, 0, cap);
            return cut;
        }
    }

    public void run() {
        Object capHost = this.captureHost;
        Object capSlot = this.captureSlot;
        if (capHost != null && capSlot != null) {
            try { capHost.equals(new Object[]{"stream_capture_bind", capSlot}); } catch (Throwable ignored) {}
        }
        try {
            Class mainCls;
            try {
                mainCls = Class.forName(mainClassName, true, this);
            } catch (UnsupportedClassVersionError ucve) {
                recordException(ucve);
                this.errorCode = "class_version_unsupported";
                this.errorMessage = describe(ucve);
                return;
            } catch (ClassNotFoundException cnfe) {
                recordException(cnfe);
                this.errorCode = "class_not_found";
                this.errorMessage = "class not found: " + mainClassName;
                return;
            }

            String[] localArgs;
            Map localParams;
            synchronized (this) {
                localArgs = this.snippetArgs;
                localParams = this.snippetParams;
                this.snippetArgs = null;
                this.snippetParams = null;
            }
            if (localArgs == null) localArgs = new String[0];
            if (localParams == null) localParams = new LinkedHashMap();
            injectStaticField(mainCls, "args", String[].class, localArgs);
            injectStaticField(mainCls, "params", Map.class, localParams);
            this.targetInjectionAttempted = true;
            boolean targetInjected = injectStaticField(mainCls, "target", Object.class, this.localTarget);
            if (this.localTarget != null) {
                this.targetFieldInjected = targetInjected;
            }
            injectStaticField(mainCls, "objectHandle", String.class,
                    this.localObjectHandle == null ? "" : this.localObjectHandle);

            String reqMethod = this.requestedMethod == null ? "" : this.requestedMethod.trim();
            boolean autoMethod = reqMethod.length() == 0 || "auto".equalsIgnoreCase(reqMethod);

            Method chosen = null;
            Object[] invokeArgs = null;
            boolean useToStringFallback = false;

            if (autoMethod) {
                chosen = findMethodBySignature(mainCls, "execute", new Class[]{Map.class});
                if (chosen != null) {
                    invokeArgs = new Object[]{localParams};
                }
                if (chosen == null) {
                    chosen = findMethodBySignature(mainCls, "execute", new Class[0]);
                    if (chosen != null) invokeArgs = new Object[0];
                }
                if (chosen == null) {
                    chosen = findMethodBySignature(mainCls, "call", new Class[0]);
                    if (chosen != null) invokeArgs = new Object[0];
                }
                if (chosen == null) {
                    chosen = findMethodBySignature(mainCls, "run", new Class[0]);
                    if (chosen != null) invokeArgs = new Object[0];
                }
                if (chosen == null) {
                    chosen = findMethodBySignature(mainCls, "main", new Class[]{String[].class});
                    if (chosen != null) invokeArgs = new Object[]{localArgs};
                }
                if (chosen == null) {
                    useToStringFallback = true;
                }
            } else if ("toString".equals(reqMethod)) {
                useToStringFallback = true;
            } else {
                Object[] resolved = resolveExplicitMethod(mainCls, reqMethod, localArgs, localParams);
                if (resolved == null) {
                    this.errorCode = "method_not_found";
                    this.errorMessage = "no matching method named '" + reqMethod + "' on " + mainClassName;
                    return;
                }
                chosen = (Method) resolved[0];
                invokeArgs = (Object[]) resolved[1];
            }

            if (useToStringFallback) {
                if (!"body".equals(mode) && !allowDefaultToString) {
                    try {
                        Method ts = mainCls.getMethod("toString", new Class[0]);
                        if (ts.getDeclaringClass() == Object.class) {
                            this.errorCode = "toString_not_overridden";
                            this.errorMessage = "class " + mainClassName + " does not override toString(); set allow_default_to_string=true to permit Object.toString()";
                            return;
                        }
                    } catch (Throwable ignored) {}
                }

                Object instance = instantiateNoArg(mainCls);
                if (instance == null) {
                    return;
                }

                String output;
                try {
                    output = instance.toString();
                } catch (Throwable t) {
                    Throwable cause = unwrapSnippetException(t);
                    recordException(cause);
                    this.errorCode = "invocation_failed";
                    this.errorMessage = "toString() threw " + describe(cause);
                    return;
                }

                this.invokedMethodName = "toString";
                this.invokedMethodSig = "toString()";
                if (output == null && "body".equals(mode)) {
                    this.bodyStdoutFallback = true;
                    this.resultText = "";
                    this.bufferedText = "";
                    this.returnClassName = "java.lang.String";
                    this.ok = true;
                    return;
                }
                String bufOut = readBufferedOutput(mainCls, instance);
                this.resultText = output == null ? "null" : output;
                this.bufferedText = bufOut;
                this.returnClassName = output == null ? "null" : "java.lang.String";
                this.ok = true;
                return;
            }

            boolean isStatic = Modifier.isStatic(chosen.getModifiers());
            Object instance = null;
            if (!isStatic) {
                instance = instantiateNoArg(mainCls);
                if (instance == null) {
                    return;
                }
            }

            Object rawResult;
            try {
                try {
                    rawResult = chosen.invoke(isStatic ? null : instance, invokeArgs);
                } catch (IllegalAccessException iae) {
                    chosen.setAccessible(true);
                    rawResult = chosen.invoke(isStatic ? null : instance, invokeArgs);
                }
            } catch (InvocationTargetException ite) {
                Throwable cause = unwrapSnippetException(ite.getCause() != null ? ite.getCause() : ite);
                recordException(cause);
                this.errorCode = "invocation_failed";
                this.errorMessage = chosen.getName() + "() threw " + describe(cause);
                return;
            } catch (Throwable t) {
                Throwable cause = unwrapSnippetException(t);
                recordException(cause);
                this.errorCode = "invocation_failed";
                this.errorMessage = chosen.getName() + "() failed: " + describe(cause);
                return;
            }

            String bufOut = instance != null ? readBufferedOutput(mainCls, instance) : "";
            String formatted;
            String retType;
            if (chosen.getReturnType() == Void.TYPE) {
                formatted = "null";
                retType = "void";
            } else if (rawResult == null) {
                formatted = "null";
                retType = typeName(chosen.getReturnType());
            } else if (rawResult instanceof char[]) {
                formatted = new String((char[]) rawResult);
                retType = "char[]";
            } else {
                formatted = String.valueOf(rawResult);
                retType = rawResult.getClass().getName();
            }

            this.resultText = formatted;
            this.bufferedText = bufOut;
            this.returnClassName = retType;
            this.invokedMethodName = chosen.getName();
            this.invokedMethodSig = signatureOf(chosen);
            this.ok = true;
        } catch (Throwable t) {
            recordException(t);
            this.errorCode = "invocation_failed";
            this.errorMessage = describe(t);
        } finally {
            disposeInputs();
            if (rootOwner != null && rootOwner.hungLock != null) {
                synchronized (rootOwner.hungLock) {
                    this.workerFinished = true;
                    if (this.countedAsHung && rootOwner.hungThreads > 0) {
                        rootOwner.hungThreads--;
                        this.countedAsHung = false;
                    }
                }
            }
            if (capHost != null && capSlot != null) {
                try { capHost.equals(new Object[]{"stream_capture_unbind", capSlot}); } catch (Throwable ignored) {}
            }
            this.done = true;
        }
    }

    private Object instantiateNoArg(Class mainCls) {
        try {
            Constructor ctor = mainCls.getDeclaredConstructor(new Class[0]);
            ctor.setAccessible(true);
            return ctor.newInstance(new Object[0]);
        } catch (NoSuchMethodException nsme) {
            recordException(nsme);
            this.errorCode = "constructor_not_found";
            this.errorMessage = "no no-arg constructor on " + mainClassName;
            return null;
        } catch (InvocationTargetException ite) {
            Throwable cause = unwrapSnippetException(ite.getCause() != null ? ite.getCause() : ite);
            recordException(cause);
            this.errorCode = "invocation_failed";
            this.errorMessage = "constructor threw " + describe(cause);
            return null;
        } catch (Throwable t) {
            recordException(t);
            this.errorCode = "constructor_not_found";
            this.errorMessage = "cannot instantiate " + mainClassName + ": " + describe(t);
            return null;
        }
    }

    private static Throwable unwrapSnippetException(Throwable t) {
        if (t instanceof RuntimeException && t.getCause() != null && "task.eval.wrap".equals(t.getMessage())) {
            return t.getCause();
        }
        return t;
    }

    private static String readBufferedOutput(Class mainCls, Object instance) {
        if (mainCls == null || instance == null) return "";
        try {
            Method m = mainCls.getMethod("__bufferedOutput", new Class[0]);
            Object val = m.invoke(instance, new Object[0]);
            if (val instanceof String) return (String) val;
        } catch (Throwable ignored) {}
        return "";
    }

    private static Method findMethodBySignature(Class cls, String name, Class[] paramTypes) {
        if (cls == null || name == null) return null;
        Method[] pub = cls.getMethods();
        for (int i = 0; i < pub.length; i++) {
            Method m = pub[i];
            if (m.isBridge() || m.isSynthetic()) continue;
            if (!name.equals(m.getName())) continue;
            if (m.getDeclaringClass() == Object.class) continue;
            if (paramsEqual(m.getParameterTypes(), paramTypes)) {
                return m;
            }
        }
        Class cur = cls;
        while (cur != null && cur != Object.class) {
            Method[] decl = cur.getDeclaredMethods();
            for (int i = 0; i < decl.length; i++) {
                Method m = decl[i];
                if (m.isBridge() || m.isSynthetic()) continue;
                if (!name.equals(m.getName())) continue;
                if (paramsEqual(m.getParameterTypes(), paramTypes)) {
                    return m;
                }
            }
            cur = cur.getSuperclass();
        }
        return null;
    }

    private static boolean paramsEqual(Class[] a, Class[] b) {
        if (a.length != b.length) return false;
        for (int i = 0; i < a.length; i++) {
            if (a[i] != b[i]) return false;
        }
        return true;
    }

    private static Object[] resolveExplicitMethod(Class cls, String methodName, String[] localArgs, Map localParams) {
        if ("main".equals(methodName)) {
            Method mainM = findMethodBySignature(cls, "main", new Class[]{String[].class});
            if (mainM != null) {
                return new Object[]{mainM, new Object[]{localArgs}};
            }
        }
        if ("execute".equals(methodName) && localArgs.length == 0) {
            Method execMap = findMethodBySignature(cls, "execute", new Class[]{Map.class});
            if (execMap != null) {
                return new Object[]{execMap, new Object[]{localParams}};
            }
            Method execZero = findMethodBySignature(cls, "execute", new Class[0]);
            if (execZero != null) {
                return new Object[]{execZero, new Object[0]};
            }
        }

        List all = new ArrayList();
        Method[] pub = cls.getMethods();
        for (int i = 0; i < pub.length; i++) {
            Method m = pub[i];
            if (!m.isBridge() && !m.isSynthetic() && methodName.equals(m.getName())) {
                all.add(m);
            }
        }
        Class cur = cls;
        while (cur != null && cur != Object.class) {
            Method[] decl = cur.getDeclaredMethods();
            for (int i = 0; i < decl.length; i++) {
                Method m = decl[i];
                if (!m.isBridge() && !m.isSynthetic() && methodName.equals(m.getName()) && !all.contains(m)) {
                    all.add(m);
                }
            }
            cur = cur.getSuperclass();
        }

        for (int i = 0; i < all.size(); i++) {
            Method m = (Method) all.get(i);
            Class[] pts = m.getParameterTypes();
            if (pts.length == localArgs.length) {
                Object[] conv = tryConvertArgs(localArgs, pts);
                if (conv != null) {
                    return new Object[]{m, conv};
                }
            }
        }
        for (int i = 0; i < all.size(); i++) {
            Method m = (Method) all.get(i);
            Class[] pts = m.getParameterTypes();
            if (pts.length == 1 && pts[0] == Map.class) {
                return new Object[]{m, new Object[]{localParams}};
            }
            if (pts.length == 1 && pts[0] == String[].class) {
                return new Object[]{m, new Object[]{localArgs}};
            }
        }
        return null;
    }

    private static Object[] tryConvertArgs(String[] args, Class[] pts) {
        Object[] out = new Object[pts.length];
        for (int i = 0; i < pts.length; i++) {
            String text = args[i] == null ? "" : args[i];
            Class t = pts[i];
            if ("null".equals(text) && !t.isPrimitive()) {
                out[i] = null;
            } else if (t == String.class || t == CharSequence.class || t == Object.class) {
                out[i] = text;
            } else if (t == Integer.TYPE || t == Integer.class) {
                try { out[i] = Integer.valueOf(Integer.parseInt(text)); } catch (Throwable e) { return null; }
            } else if (t == Long.TYPE || t == Long.class) {
                try { out[i] = Long.valueOf(Long.parseLong(text)); } catch (Throwable e) { return null; }
            } else if (t == Short.TYPE || t == Short.class) {
                try { out[i] = Short.valueOf(Short.parseShort(text)); } catch (Throwable e) { return null; }
            } else if (t == Byte.TYPE || t == Byte.class) {
                try { out[i] = Byte.valueOf(Byte.parseByte(text)); } catch (Throwable e) { return null; }
            } else if (t == Float.TYPE || t == Float.class) {
                try { out[i] = Float.valueOf(Float.parseFloat(text)); } catch (Throwable e) { return null; }
            } else if (t == Double.TYPE || t == Double.class) {
                try { out[i] = Double.valueOf(Double.parseDouble(text)); } catch (Throwable e) { return null; }
            } else if (t == Boolean.TYPE || t == Boolean.class) {
                if ("true".equalsIgnoreCase(text) || "1".equals(text)) out[i] = Boolean.TRUE;
                else if ("false".equalsIgnoreCase(text) || "0".equals(text)) out[i] = Boolean.FALSE;
                else return null;
            } else if (t == Character.TYPE || t == Character.class) {
                if (text.length() != 1) return null;
                out[i] = Character.valueOf(text.charAt(0));
            } else {
                return null;
            }
        }
        return out;
    }

    private static String signatureOf(Method m) {
        Class[] ps = m.getParameterTypes();
        StringBuffer sb = new StringBuffer();
        sb.append(m.getName()).append('(');
        for (int i = 0; i < ps.length; i++) {
            if (i > 0) sb.append(',');
            sb.append(typeName(ps[i]));
        }
        sb.append(')');
        return sb.toString();
    }

    private static String typeName(Class type) {
        if (type == null) return "null";
        try {
            String canonical = type.getCanonicalName();
            if (canonical != null) return canonical;
        } catch (Throwable ignored) {}
        return type.getName();
    }

    private void recordException(Throwable t) {
        if (t == null) return;
        Throwable root = t;
        int guard = 0;
        while (root.getCause() != null && root.getCause() != root && guard < 16) {
            root = root.getCause();
            guard++;
        }
        this.exceptionClass = root.getClass().getName();
        this.exceptionMessage = root.getMessage() != null ? cap(root.getMessage(), MAX_MESSAGE) : "";
        StringWriter sw = new StringWriter();
        PrintWriter pw = new PrintWriter(sw);
        t.printStackTrace(pw);
        pw.flush();
        String trace = sw.toString();
        String trunc = "0";
        try {
            byte[] tb = trace.getBytes("UTF-8");
            if (tb.length > MAX_STACK_BYTES) {
                trace = truncateUtf8(trace, MAX_STACK_BYTES);
                trunc = "1";
            }
        } catch (Throwable ignored) {}
        this.stackTrace = trace;
        this.stackTruncated = trunc;
    }

    private static boolean injectStaticField(Class cls, String fieldName, Class expectedType, Object value) {
        try {
            Field f = cls.getDeclaredField(fieldName);
            if (!Modifier.isStatic(f.getModifiers()) || Modifier.isFinal(f.getModifiers())) return false;
            if (!f.getType().isAssignableFrom(expectedType)) return false;
            f.setAccessible(true);
            f.set(null, value);
            return true;
        } catch (Throwable ignored) {
            return false;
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
                sb.append(scalarString(item));
            }
            return sb.toString();
        }
        return scalarString(v);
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

    // ==================== Input extraction helpers ====================

    private Map extractClassMap(Map args, Map out) {
        Map classes = new LinkedHashMap();
        Object rawMap = args.get("classes");
        if (rawMap instanceof Map) {
            Map m = (Map) rawMap;
            for (Iterator it = m.entrySet().iterator(); it.hasNext();) {
                Map.Entry entry = (Map.Entry) it.next();
                String name = String.valueOf(entry.getKey()).trim();
                Object val = entry.getValue();
                if (name.length() > 0 && val instanceof byte[]) {
                    classes.put(name, val);
                }
            }
        }

        String countRaw = argString(args, "class_count", "0").trim();
        int count = 0;
        try { count = Integer.parseInt(countRaw); } catch (Throwable ignored) {}
        for (int i = 0; i < count; i++) {
            String name = argString(args, "class_name_" + i, "").trim();
            Object val = args.get("class_bytes_" + i);
            if (name.length() > 0 && val instanceof byte[]) {
                classes.put(name, val);
            }
        }

        Object packRaw = args.get("extra_classes_pack");
        if (packRaw instanceof byte[] && ((byte[]) packRaw).length > 0) {
            if (!unpackExtraClassesPack((byte[]) packRaw, classes, out)) {
                return null;
            }
        }

        String uploadId = argString(args, "extra_classes_upload_id", "").trim();
        if (uploadId.length() > 0) {
            Object host = this.hostRef;
            if (host == null) {
                setErr(out, "handle_not_found", "host bridge unavailable for extra_classes_upload_id: " + uploadId);
                return null;
            }
            Object[] hidHolder = new Object[1];
            try { host.equals(new Object[]{"host_id", hidHolder}); } catch (Throwable ignored) {}
            if (hidHolder[0] != null) out.put("host_id", String.valueOf(hidHolder[0]));

            Object[] holder = new Object[1];
            host.equals(new Object[]{"take_upload", uploadId, holder});
            byte[] uploaded = holder[0] instanceof byte[] ? (byte[]) holder[0] : null;
            if (uploaded == null || uploaded.length == 0) {
                setErr(out, "handle_not_found", "upload session not found, incomplete, or sha256 mismatch: " + uploadId);
                return null;
            }
            if (!unpackExtraClassesPack(uploaded, classes, out)) {
                return null;
            }
        }
        return classes;
    }

    private static boolean unpackExtraClassesPack(byte[] pack, Map dest, Map out) {
        if (pack == null || pack.length < 4) {
            setErr(out, "invalid_argument", "malformed extra_classes_pack: truncated header");
            return false;
        }
        if (pack.length > MAX_PACK_BYTES) {
            setErr(out, "artifact_too_large", "extra_classes_pack (" + pack.length + " bytes) exceeds 2 MiB limit");
            return false;
        }
        DataInputStream dis = new DataInputStream(new ByteArrayInputStream(pack));
        try {
            int count = dis.readInt();
            if (count <= 0) {
                setErr(out, "invalid_argument", "extra_classes_pack count must be positive");
                return false;
            }
            if (count > MAX_CLASSES) {
                setErr(out, "too_many_classes", "extra_classes_pack class count " + count + " exceeds limit of " + MAX_CLASSES);
                return false;
            }
            int accBytes = 0;
            for (int i = 0; i < count; i++) {
                int nameLen = dis.readUnsignedShort();
                if (nameLen <= 0 || nameLen > 1024) {
                    setErr(out, "invalid_argument", "invalid class name length in extra_classes_pack");
                    return false;
                }
                byte[] nameBytes = new byte[nameLen];
                dis.readFully(nameBytes);
                String clsName = new String(nameBytes, "UTF-8").replace('/', '.').trim();
                if (clsName.length() == 0) {
                    setErr(out, "invalid_argument", "empty class name in extra_classes_pack");
                    return false;
                }
                int byteLen = dis.readInt();
                if (byteLen <= 0 || byteLen > MAX_TOTAL_BYTES) {
                    setErr(out, "invalid_class_bytes", "invalid class byte length in extra_classes_pack for " + clsName);
                    return false;
                }
                accBytes += byteLen;
                if (accBytes > MAX_TOTAL_BYTES) {
                    setErr(out, "artifact_too_large", "unpacked class bytes exceed limit of " + MAX_TOTAL_BYTES);
                    return false;
                }
                byte[] clsBytes = new byte[byteLen];
                dis.readFully(clsBytes);
                dest.put(clsName, clsBytes);
            }
            if (dis.available() != 0) {
                setErr(out, "invalid_argument", "malformed extra_classes_pack: trailing bytes");
                return false;
            }
            return true;
        } catch (EOFException eof) {
            setErr(out, "invalid_argument", "malformed extra_classes_pack: unexpected EOF");
            return false;
        } catch (IOException ioe) {
            setErr(out, "invalid_argument", "malformed extra_classes_pack: " + describe(ioe));
            return false;
        }
    }

    private static String[] extractStringArray(Object raw) {
        if (raw == null) return new String[0];
        if (raw instanceof String[]) return (String[]) raw;
        if (raw instanceof List) {
            List l = (List) raw;
            String[] out = new String[l.size()];
            for (int i = 0; i < l.size(); i++) {
                Object v = l.get(i);
                out[i] = v == null ? "" : scalarString(v);
            }
            return out;
        }
        String text = scalarString(raw);
        if (text.length() == 0) return new String[0];
        return text.split("\\r?\\n", -1);
    }

    private static Map extractStringMap(Object raw) {
        Map out = new LinkedHashMap();
        if (!(raw instanceof Map)) return out;
        Map m = (Map) raw;
        for (Iterator it = m.entrySet().iterator(); it.hasNext();) {
            Map.Entry entry = (Map.Entry) it.next();
            if (entry.getKey() == null) continue;
            out.put(scalarString(entry.getKey()), entry.getValue() == null ? "" : scalarString(entry.getValue()));
        }
        return out;
    }

    private static int parseTimeoutMs(String raw) {
        if (raw == null || raw.length() == 0) return DEFAULT_TIMEOUT_MS;
        try {
            int val = Integer.parseInt(raw);
            if (val < MIN_TIMEOUT_MS) return MIN_TIMEOUT_MS;
            if (val > MAX_TIMEOUT_MS) return MAX_TIMEOUT_MS;
            return val;
        } catch (Throwable ignored) {
            return DEFAULT_TIMEOUT_MS;
        }
    }

    private static List splitParentJarIds(String raw) {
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

    private static boolean checkJarAllowedRoots(Object host, String jarId, String allowedRootsRaw, Map out) {
        if (!hasAllowedRoots(allowedRootsRaw)) return true;
        if (host == null || jarId == null || jarId.length() == 0) {
            setErr(out, "path_not_allowed", "cannot validate JAR allowed_roots without host binding: " + String.valueOf(jarId));
            return false;
        }
        Object[] hostErr = new Object[1];
        boolean checked = false;
        try {
            checked = host.equals(new Object[]{"check_jar_allowed_roots", jarId, allowedRootsRaw, hostErr});
        } catch (Throwable ignored) {}
        if (checked) return true;
        if (hostErr[0] != null) {
            setErrFromRaw(out, String.valueOf(hostErr[0]), "path_not_allowed");
            return false;
        }
        return checkHostJarChainAllowedRoots(host, jarId, allowedRootsRaw, out);
    }

    private static boolean checkHostJarChainAllowedRoots(Object host, String jarIdCsv, String allowedRootsRaw, Map out) {
        List ids = splitParentJarIds(jarIdCsv);
        ArrayList visited = new ArrayList();
        for (int i = 0; i < ids.size(); i++) {
            if (!checkHostJarChainNode(host, String.valueOf(ids.get(i)), allowedRootsRaw, out, visited, 0)) {
                return false;
            }
        }
        return true;
    }

    private static boolean checkLocalAncestorAllowedRoots(ClassLoader loader, String allowedRootsRaw, Map out) {
        ArrayList visited = new ArrayList();
        return checkLocalAncestorAllowedRootsNode(loader, allowedRootsRaw, out, visited, 0);
    }

    private static boolean checkLocalAncestorAllowedRootsNode(ClassLoader loader, String allowedRootsRaw,
            Map out, ArrayList visited, int depth) {
        if (loader == null) return true;
        if (visited.contains(loader)) return true;
        if (depth >= 16) {
            setErr(out, "path_not_allowed", "JAR parent chain exceeds depth limit");
            return false;
        }
        visited.add(loader);
        String diskPath = jarLoaderDiskPath(loader);
        if (diskPath != null && canonicalizeWithinAllowedRoots(diskPath, allowedRootsRaw) == null) {
            setErr(out, "path_not_allowed", "disk JAR path outside allowed_roots: " + loader.getClass().getName());
            return false;
        }
        ClassLoader parent = null;
        try { parent = loader.getParent(); } catch (Throwable ignored) {}
        if (!checkLocalAncestorAllowedRootsNode(parent, allowedRootsRaw, out, visited, depth + 1)) {
            return false;
        }
        Object[] delegates = compositeDelegatesOf(loader);
        for (int i = 0; delegates != null && i < delegates.length; i++) {
            if (!checkLocalAncestorAllowedRootsNode((ClassLoader) delegates[i], allowedRootsRaw,
                    out, visited, depth + 1)) {
                return false;
            }
        }
        return true;
    }

    private static String jarLoaderDiskPath(ClassLoader loader) {
        try {
            Class cls = loader.getClass();
            Field modeField = declaredField(cls, "mode");
            Field zipField = declaredField(cls, "diskZip");
            Field idField = declaredField(cls, "jarId");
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
            Field f = declaredField(loader.getClass(), "compositeDelegates");
            if (f == null) return null;
            f.setAccessible(true);
            Object value = f.get(loader);
            if (value instanceof Object[]) {
                Object[] delegates = (Object[]) value;
                for (int i = 0; i < delegates.length; i++) {
                    if (delegates[i] != null && !(delegates[i] instanceof ClassLoader)) return null;
                }
                return delegates;
            }
        } catch (Throwable ignored) {}
        return null;
    }

    private static Field declaredField(Class cls, String name) {
        Class current = cls;
        for (int depth = 0; current != null && depth < 16; depth++) {
            try {
                return current.getDeclaredField(name);
            } catch (Throwable ignored) {}
            current = current.getSuperclass();
        }
        return null;
    }

    private static boolean checkHostJarChainNode(Object host, String singleId, String allowedRootsRaw,
            Map out, ArrayList visited, int depth) {
        if (singleId == null || singleId.length() == 0 || visited.contains(singleId)) return true;
        if (depth > 16) {
            setErr(out, "path_not_allowed", "JAR parent chain exceeds depth limit: " + singleId);
            return false;
        }
        visited.add(singleId);
        Object[] holder = new Object[1];
        boolean found = false;
        try { found = host.equals(new Object[]{"get_jar", singleId, holder}); } catch (Throwable ignored) {}
        if (!found || !(holder[0] instanceof Object[])) return true;
        Object[] meta = (Object[]) holder[0];
        if (meta.length > 3 && "disk".equals(String.valueOf(meta[1]))) {
            String diskPath = String.valueOf(meta[3]);
            if (canonicalizeWithinAllowedRoots(diskPath, allowedRootsRaw) == null) {
                setErr(out, "path_not_allowed", "disk JAR path outside allowed_roots: " + singleId);
                return false;
            }
        }
        if (meta.length > 11 && meta[11] != null) {
            List parents = splitParentJarIds(String.valueOf(meta[11]));
            for (int i = 0; i < parents.size(); i++) {
                if (!checkHostJarChainNode(host, String.valueOf(parents.get(i)), allowedRootsRaw,
                        out, visited, depth + 1)) {
                    return false;
                }
            }
        }
        return true;
    }

    private static void setErrFromRaw(Map out, String rawErr, String fallbackCode) {
        String raw = rawErr == null ? "" : rawErr;
        int colon = raw.indexOf(':');
        if (colon > 0) {
            String code = raw.substring(0, colon);
            String msg = raw.substring(colon + 1);
            setErr(out, code.length() > 0 ? code : fallbackCode, msg.length() > 0 ? msg : raw);
        } else {
            setErr(out, fallbackCode, raw.length() > 0 ? raw : fallbackCode);
        }
    }

    private static ClassLoader resolveJdkOnlyClassLoader() {
        try {
            Method getPlatform = ClassLoader.class.getMethod("getPlatformClassLoader", new Class[0]);
            return (ClassLoader) getPlatform.invoke(null, new Object[0]);
        } catch (Throwable ignored) {}
        try {
            ClassLoader sys = ClassLoader.getSystemClassLoader();
            if (sys != null) return sys.getParent();
        } catch (Throwable ignored) {}
        return null;
    }

    private static int[] parseTargetClassVersion() {
        String raw = System.getProperty("java.class.version", "").trim();
        if (raw.length() == 0) return new int[]{0, 0};
        try {
            int dot = raw.indexOf('.');
            if (dot < 0) return new int[]{Integer.parseInt(raw), 0};
            return new int[]{Integer.parseInt(raw.substring(0, dot)), Integer.parseInt(raw.substring(dot + 1))};
        } catch (Throwable ignored) {
            return new int[]{0, 0};
        }
    }

    private static void putStructuredException(Map out, Throwable t) {
        if (t == null) return;
        Throwable root = t;
        int guard = 0;
        while (root.getCause() != null && root.getCause() != root && guard < 16) {
            root = root.getCause();
            guard++;
        }
        try {
            out.put("exception_class", root.getClass().getName());
            String msg = root.getMessage();
            out.put("exception_message", msg != null ? cap(msg, MAX_MESSAGE) : "");
            StringWriter sw = new StringWriter();
            PrintWriter pw = new PrintWriter(sw);
            t.printStackTrace(pw);
            pw.flush();
            String trace = sw.toString();
            String trunc = "0";
            try {
                byte[] tb = trace.getBytes("UTF-8");
                if (tb.length > MAX_STACK_BYTES) {
                    trace = truncateUtf8(trace, MAX_STACK_BYTES);
                    trunc = "1";
                }
            } catch (Throwable ignored) {}
            out.put("stack_trace", trace);
            out.put("stack_truncated", trunc);
        } catch (Throwable ignored) {}
    }

    private static String scalarString(Object v) {
        if (v == null) return "";
        if (v instanceof byte[]) {
            try { return new String((byte[]) v, "UTF-8"); } catch (Throwable ignored) { return ""; }
        }
        if (v instanceof char[]) return new String((char[]) v);
        return String.valueOf(v);
    }

    private static String argString(Map args, String key, String def) {
        if (args == null) return def;
        Object v = args.get(key);
        if (v == null) return def;
        return scalarString(v);
    }

    private static boolean isTrueString(String v) {
        return "1".equals(v) || "true".equalsIgnoreCase(v) || "yes".equalsIgnoreCase(v);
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
            byte[] digest = md.digest();
            StringBuffer sb = new StringBuffer(digest.length * 2);
            for (int i = 0; i < digest.length; i++) {
                int v = digest[i] & 0xFF;
                sb.append(Character.forDigit(v >>> 4, 16));
                sb.append(Character.forDigit(v & 15, 16));
            }
            return sb.toString();
        } catch (Throwable t) {
            return "";
        } finally {
            if (fis != null) {
                try { fis.close(); } catch (Throwable ignored) {}
            }
        }
    }

    private static String randomHex(int nBytes) {
        byte[] buf = new byte[nBytes];
        try {
            new SecureRandom().nextBytes(buf);
        } catch (Throwable ignored) {
            long t = System.nanoTime();
            for (int i = 0; i < nBytes; i++) {
                buf[i] = (byte) ((t >>> (i * 8)) & 0xFF);
            }
        }
        StringBuilder sb = new StringBuilder(nBytes * 2);
        for (int i = 0; i < nBytes; i++) {
            int v = buf[i] & 0xFF;
            sb.append(Character.forDigit(v >>> 4, 16));
            sb.append(Character.forDigit(v & 15, 16));
        }
        return sb.toString();
    }

    private static String truncateUtf8(String s, int maxBytes) {
        if (s == null) return "";
        int bytes = 0;
        int i = 0;
        while (i < s.length()) {
            int cp = s.codePointAt(i);
            int charBytes = cp <= 0x7F ? 1 : (cp <= 0x7FF ? 2 : (cp <= 0xFFFF ? 3 : 4));
            if (bytes + charBytes > maxBytes) break;
            bytes += charBytes;
            i += Character.charCount(cp);
        }
        return s.substring(0, i);
    }

    private static void setErr(Map out, String code, String message) {
        out.put("ok", "0");
        out.put("error_code", code);
        out.put("error_message", cap(message != null && message.length() > 0 ? message : code, MAX_MESSAGE));
    }

    private static String describe(Throwable t) {
        if (t == null) return "unknown error";
        String name = t.getClass().getName();
        String msg = t.getMessage();
        return (msg != null && msg.length() > 0) ? (name + ": " + msg) : name;
    }

    private static String cap(String s, int max) {
        if (s == null) return "";
        if (s.length() <= max) return s;
        if (max <= 3) return s.substring(0, max);
        return s.substring(0, max - 3) + "...";
    }

    private static String preview(String s, int max) {
        if (s == null) return "";
        if (s.length() <= max) return s;
        return s.substring(0, max) + "...";
    }
}
