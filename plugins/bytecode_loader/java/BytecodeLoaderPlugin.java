import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.DataInputStream;
import java.io.IOException;
import java.io.PrintStream;
import java.io.PrintWriter;
import java.io.StringWriter;
import java.lang.reflect.Constructor;
import java.lang.reflect.InvocationTargetException;
import java.lang.reflect.Method;
import java.lang.reflect.Modifier;
import java.security.MessageDigest;
import java.security.SecureRandom;
import java.util.ArrayList;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.TreeMap;
import java.util.concurrent.locks.ReentrantLock;

/**
 * Bytecode loader plugin (java.bytecode v1.1.0) for Java 5+ (bytecode 49.0).
 *
 * Single top-level class, Java 1.5 source/target, zero inner/anonymous/synthetic classes.
 */
public final class BytecodeLoaderPlugin extends ClassLoader implements Runnable {

    private static final int MAX_CLASS_BYTES = 2 * 1024 * 1024;
    private static final int MAX_CHUNK_BYTES = 262144;
    private static final int MAX_ARGS = 16;
    private static final int MAX_MESSAGE = 2000;
    private static final int MAX_STACK_BYTES = 64 * 1024;
    private static final int MAX_RESULT_BYTES = 160 * 1024;
    private static final int MAX_CLASS_NAME = 1024;
    private static final int MAX_UPLOAD_SESSIONS = 4;
    private static final long UPLOAD_TTL_MS = 10L * 60L * 1000L;
    private static final int DEFAULT_TIMEOUT_MS = 30000;
    private static final int MIN_TIMEOUT_MS = 100;
    private static final int MAX_TIMEOUT_MS = 180000;
    private static final int MAX_HUNG_THREADS = 8;
    private static final int MAX_STREAM_CAPTURE_BYTES = 256 * 1024;
    private static final String B64_ALPHABET = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
    private static final ReentrantLock LOCAL_CAPTURE_LOCK = new ReentrantLock();

    // Root instance state
    private final Map stagedUploads;
    private final Object hungLock;
    private int hungThreads;
    private volatile Object hostRef;

    // Disposable worker & ClassLoader instance state (package-private constructor avoids synthetic bridge)
    private final BytecodeLoaderPlugin rootOwner;
    private final String targetClassName;
    private byte[] targetClassBytes;
    private final String execMethodName;
    private final boolean execAutoMethod;
    private final boolean execAllowDefaultToString;
    private List execArgStrings;
    private final ClassLoader execTccl;
    private Object captureHost;
    private Object captureSlot;

    private boolean workerFinished;
    private boolean countedAsHung;
    private volatile boolean workerDone;
    private volatile boolean workerOk;
    private volatile boolean workerSetTargetMajor;
    private volatile String workerErrCode;
    private volatile String workerErrMsg;
    private volatile Throwable workerError;
    private volatile String workerAvailMethods;
    private volatile String workerExpected;
    private volatile String workerActual;
    private volatile String workerFormattedText;
    private volatile String workerResultEncoding;
    private volatile String workerResolvedMethod;
    private volatile String workerMethodSig;
    private volatile String workerResultType;
    private volatile boolean workerIsStatic;

    public BytecodeLoaderPlugin() {
        super();
        this.stagedUploads = new LinkedHashMap();
        this.hungLock = new Object();
        this.hungThreads = 0;
        this.rootOwner = null;
        this.targetClassName = null;
        this.targetClassBytes = null;
        this.execMethodName = null;
        this.execAutoMethod = false;
        this.execAllowDefaultToString = true;
        this.execArgStrings = null;
        this.execTccl = null;
        this.hostRef = null;
    }

    BytecodeLoaderPlugin(
            BytecodeLoaderPlugin rootOwner,
            ClassLoader parent,
            String targetClassName,
            byte[] targetClassBytes,
            String execMethodName,
            boolean execAutoMethod,
            boolean execAllowDefaultToString,
            List execArgStrings,
            ClassLoader execTccl,
            Object hostRef) {
        super(parent);
        this.stagedUploads = null;
        this.hungLock = null;
        this.rootOwner = rootOwner;
        this.targetClassName = targetClassName;
        this.targetClassBytes = targetClassBytes;
        this.execMethodName = execMethodName;
        this.execAutoMethod = execAutoMethod;
        this.execAllowDefaultToString = execAllowDefaultToString;
        this.execArgStrings = execArgStrings;
        this.execTccl = execTccl;
        this.hostRef = hostRef;
    }

    protected synchronized Class loadClass(String name, boolean resolve) throws ClassNotFoundException {
        if (name != null && name.equals(targetClassName) && !name.startsWith("java.")) {
            Class loaded = findLoadedClass(name);
            if (loaded == null && targetClassBytes != null) {
                byte[] bytes = targetClassBytes;
                targetClassBytes = null;
                loaded = defineClass(targetClassName, bytes, 0, bytes.length);
            }
            if (loaded != null) {
                if (resolve) {
                    resolveClass(loaded);
                }
                return loaded;
            }
        }
        return super.loadClass(name, resolve);
    }

    private synchronized void clearTargetBytes() {
        this.targetClassBytes = null;
        this.execArgStrings = null;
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
        if ("close".equals(action)) {
            if (stagedUploads != null) {
                synchronized (stagedUploads) {
                    stagedUploads.clear();
                }
            }
            return true;
        }
        if (!"exec".equals(action) || ctx.length < 3) return false;
        if (ctx[1] instanceof Map && ctx[2] instanceof Map) {
            runExec((Map) ctx[1], (Map) ctx[2]);
            return true;
        }
        return false;
    }

    private void runExec(Map args, Map out) {
        long started = System.currentTimeMillis();
        try {
            String action = argString(args, "action", "").trim().toLowerCase();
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
            if (action.length() > 0 && !"exec".equals(action) && !"invoke".equals(action) && !"run".equals(action)) {
                setErr(out, "invalid_action", "unsupported action: " + preview(action, 64));
                return;
            }
            execute(args, out, started);
        } catch (Throwable t) {
            try {
                putStructuredException(out, t);
                setErr(out, "invocation_failed", "unexpected failure: " + describe(t));
            } catch (Throwable ignored) {}
        }
    }

    // ==================== Chunked upload assembly (512 KiB - 2 MiB, <= 256 KiB per chunk) ====================

    private void pruneExpiredUploadsLocked(long now) {
        if (stagedUploads == null) return;
        Iterator it = stagedUploads.entrySet().iterator();
        while (it.hasNext()) {
            Map.Entry entry = (Map.Entry) it.next();
            Object[] sess = (Object[]) entry.getValue();
            long expiresAt = ((Long) sess[3]).longValue();
            if (now >= expiresAt) {
                it.remove();
            }
        }
    }

    private void handleAssembleBegin(Map args, Map out) {
        if (stagedUploads == null) {
            setErr(out, "internal_error", "upload staging unavailable");
            return;
        }
        String totalRaw = argString(args, "total_bytes", "").trim();
        int totalBytes;
        try {
            totalBytes = Integer.parseInt(totalRaw);
        } catch (NumberFormatException e) {
            setErr(out, "invalid_argument", "total_bytes must be a positive integer");
            return;
        }
        if (totalBytes <= 0 || totalBytes > MAX_CLASS_BYTES) {
            setErr(out, "invalid_argument", "total_bytes must be between 1 and " + MAX_CLASS_BYTES);
            return;
        }
        String expectedSha = argString(args, "sha256", "").trim().toLowerCase();
        if (expectedSha.length() > 0 && !isHex64(expectedSha)) {
            setErr(out, "invalid_argument", "sha256 must be 64 hex characters");
            return;
        }

        long now = System.currentTimeMillis();
        String uploadId;
        synchronized (stagedUploads) {
            pruneExpiredUploadsLocked(now);
            if (stagedUploads.size() >= MAX_UPLOAD_SESSIONS) {
                setErr(out, "upload_limit_exceeded", "maximum concurrent upload sessions reached (" + MAX_UPLOAD_SESSIONS + ")");
                return;
            }
            uploadId = "upl_" + randomHex(8);
            // [0]=ByteArrayOutputStream, [1]=Integer(totalBytes), [2]=String(expectedSha), [3]=Long(expiresAt)
            stagedUploads.put(uploadId, new Object[]{
                new ByteArrayOutputStream(Math.min(totalBytes, 65536)),
                Integer.valueOf(totalBytes),
                expectedSha,
                Long.valueOf(now + UPLOAD_TTL_MS)
            });
        }
        out.put("ok", "1");
        out.put("upload_id", uploadId);
        out.put("total_bytes", String.valueOf(totalBytes));
        out.put("received_bytes", "0");
    }

    private void handleAssembleAppend(Map args, Map out) {
        if (stagedUploads == null) {
            setErr(out, "internal_error", "upload staging unavailable");
            return;
        }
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
                setErr(out, "invalid_argument", "chunk or chunk_b64 is required");
                return;
            }
            try {
                chunk = decodeChunkBase64(b64, MAX_CHUNK_BYTES, out);
                if (chunk == null) return;
            } catch (IllegalArgumentException e) {
                setErr(out, "invalid_argument", e.getMessage());
                return;
            }
        }

        int received;
        int totalBytes;
        long now = System.currentTimeMillis();
        synchronized (stagedUploads) {
            pruneExpiredUploadsLocked(now);
            Object[] sess = (Object[]) stagedUploads.get(uploadId);
            if (sess == null) {
                setErr(out, "upload_not_found", "upload session not found or expired: " + uploadId);
                return;
            }
            ByteArrayOutputStream buf = (ByteArrayOutputStream) sess[0];
            totalBytes = ((Integer) sess[1]).intValue();
            if (chunk.length > totalBytes - buf.size() || chunk.length > MAX_CLASS_BYTES - buf.size()) {
                setErr(out, "payload_too_large", "uploaded bytes exceed declared total_bytes (" + totalBytes + ")");
                return;
            }
            buf.write(chunk, 0, chunk.length);
            received = buf.size();
            sess[3] = Long.valueOf(now + UPLOAD_TTL_MS);
        }
        out.put("ok", "1");
        out.put("upload_id", uploadId);
        out.put("received_bytes", String.valueOf(received));
        out.put("total_bytes", String.valueOf(totalBytes));
    }

    private void handleAssembleAbort(Map args, Map out) {
        String uploadId = argString(args, "upload_id", "").trim();
        if (stagedUploads != null && uploadId.length() > 0) {
            synchronized (stagedUploads) {
                stagedUploads.remove(uploadId);
            }
        }
        out.put("ok", "1");
        out.put("upload_id", uploadId);
    }

    private byte[] consumeUpload(String uploadId, Map out) {
        if (stagedUploads == null) {
            setErr(out, "upload_not_found", "upload staging unavailable");
            return null;
        }
        long now = System.currentTimeMillis();
        Object[] sess;
        synchronized (stagedUploads) {
            pruneExpiredUploadsLocked(now);
            sess = (Object[]) stagedUploads.remove(uploadId);
        }
        if (sess == null) {
            setErr(out, "upload_not_found", "upload session not found or expired: " + uploadId);
            return null;
        }
        ByteArrayOutputStream buf = (ByteArrayOutputStream) sess[0];
        int totalBytes = ((Integer) sess[1]).intValue();
        String expectedSha = (String) sess[2];
        byte[] data = buf.toByteArray();
        if (data.length != totalBytes) {
            setErr(out, "invalid_argument", "incomplete upload: received " + data.length + " of " + totalBytes + " bytes");
            return null;
        }
        if (expectedSha != null && expectedSha.length() == 64) {
            String actualSha = sha256Hex(data);
            if (!expectedSha.equalsIgnoreCase(actualSha)) {
                setErr(out, "digest_mismatch", "assembled class sha256 mismatch: expected " + expectedSha + ", got " + actualSha);
                return null;
            }
        }
        return data;
    }

    // ==================== Core in-memory execution with daemon timeout ====================

    private void execute(Map args, Map out, long started) {
        out.put("truncated", "0");
        byte[] classBytes = null;
        String uploadId = argString(args, "upload_id", "").trim();
        Object rawObj = args.get("class_bytes");
        String b64 = argString(args, "class_bytes_b64", "");
        String hex = argString(args, "class_bytes_hex", "");

        try {
            if (uploadId.length() > 0) {
                classBytes = consumeUpload(uploadId, out);
                if (classBytes == null) return;
            } else if (rawObj instanceof byte[] && ((byte[]) rawObj).length > 0) {
                classBytes = (byte[]) rawObj;
                if (classBytes.length > MAX_CLASS_BYTES) {
                    setErr(out, "invalid_argument", "decoded class bytes exceed the 2 MiB cap (" + MAX_CLASS_BYTES + " bytes)");
                    return;
                }
            } else if (b64.trim().length() > 0) {
                classBytes = decodeBase64(b64, MAX_CLASS_BYTES);
            } else if (hex.trim().length() > 0) {
                classBytes = decodeHex(hex, MAX_CLASS_BYTES);
            } else {
                setErr(out, "invalid_argument", "class_bytes_b64, class_bytes_hex, class_bytes, or upload_id is required");
                return;
            }
        } catch (IllegalArgumentException e) {
            setErr(out, "invalid_argument", e.getMessage());
            return;
        }

        if (classBytes.length == 0) {
            setErr(out, "invalid_class_bytes", "decoded class bytes are empty");
            return;
        }
        if (!hasClassMagic(classBytes) || classBytes.length < 8) {
            setErr(out, "invalid_class_bytes", "decoded bytes are not a JVM class file (missing CAFEBABE magic)");
            return;
        }

        int classMinor = ((classBytes[4] & 0xFF) << 8) | (classBytes[5] & 0xFF);
        int classMajor = ((classBytes[6] & 0xFF) << 8) | (classBytes[7] & 0xFF);
        out.put("class_major", String.valueOf(classMajor));

        int[] targetVer = parseTargetClassVersion();
        if (targetVer[0] > 0 && (classMajor > targetVer[0] || (classMajor == targetVer[0] && classMinor > targetVer[1]))) {
            out.put("target_class_major", String.valueOf(targetVer[0]));
            setErr(out, "class_version_unsupported",
                    "classfile version " + classMajor + "." + classMinor + " exceeds target JVM max " + targetVer[0] + "." + targetVer[1]);
            return;
        }

        String className = argString(args, "class_name", "").trim();
        if (className.length() == 0) {
            try {
                className = inferClassName(classBytes);
            } catch (Throwable t) {
                setErr(out, "invalid_argument", "cannot infer class_name from the class file (" + describe(t) + "); provide class_name explicitly");
                return;
            }
        }
        if (!isValidClassName(className)) {
            setErr(out, "invalid_argument", "invalid class_name: " + preview(className, 160));
            return;
        }

        String methodName = argString(args, "method", "").trim();
        boolean autoMethod = methodName.length() == 0 || "auto".equalsIgnoreCase(methodName);
        if (autoMethod) methodName = "auto";
        String allowDefaultRaw = argString(args, "allow_default_to_string", "").trim();
        boolean allowDefaultToString = allowDefaultRaw.length() == 0 ? true : isTrueString(allowDefaultRaw);
        List argStrings = splitArgs(argString(args, "args", ""));
        if (argStrings.size() > MAX_ARGS) {
            setErr(out, "invalid_argument", "too many arguments: " + argStrings.size() + " (max " + MAX_ARGS + ")");
            return;
        }
        int argCount = argStrings.size();
        int timeoutMs = parseTimeoutMs(argString(args, "timeout_ms", ""));
        String allowedRootsRaw = extractAllowedRoots(args);

        synchronized (hungLock) {
            if (hungThreads >= MAX_HUNG_THREADS) {
                setErr(out, "too_many_active_executions",
                        "maximum hung execution threads reached (" + hungThreads + "/" + MAX_HUNG_THREADS + ")");
                return;
            }
        }

        String[] parentSpec = parseParentSpec(args);
        String parentKind = parentSpec[0];
        String parentJarId = parentSpec[1];
        String parentLoaderId = parentSpec[2];
        out.put("parent_kind", parentKind);

        ClassLoader callerTccl = Thread.currentThread().getContextClassLoader();
        ClassLoader parentLoader;
        if ("tccl".equals(parentKind) || "target_tccl".equals(parentKind)) {
            parentLoader = callerTccl != null ? callerTccl : BytecodeLoaderPlugin.class.getClassLoader();
        } else if ("system".equals(parentKind) || "target_system".equals(parentKind)) {
            ClassLoader sys = ClassLoader.getSystemClassLoader();
            parentLoader = sys != null ? sys : BytecodeLoaderPlugin.class.getClassLoader();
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
                    setErr(out, "path_not_allowed", "cannot enforce allowed_roots without JAR host binding: " + parentJarId);
                } else {
                    setErr(out, "handle_not_found", "JAR host is not loaded or handle not found: " + parentJarId);
                }
                return;
            }
            StringBuffer joinedIds = new StringBuffer();
            for (int i = 0; i < jarIds.size(); i++) {
                if (i > 0) joinedIds.append(',');
                joinedIds.append((String) jarIds.get(i));
            }
            Object[] loaderHolder = new Object[1];
            Object[] errHolder = new Object[1];
            boolean resolved = host.equals(new Object[]{"resolve_parent_loader", parentKind, joinedIds.toString(),
                    allowedRootsRaw, loaderHolder, errHolder});
            if (!resolved && errHolder[0] == null && loaderHolder[0] == null) {
                if (hasAllowedRoots(allowedRootsRaw)) {
                    Object[] checkErr = new Object[1];
                    boolean checked = false;
                    try {
                        checked = host.equals(new Object[]{"check_jar_allowed_roots", joinedIds.toString(),
                                allowedRootsRaw, checkErr});
                    } catch (Throwable ignored) {}
                    if (checked) {
                        resolved = host.equals(new Object[]{"resolve_parent_loader", parentKind, joinedIds.toString(),
                                loaderHolder, errHolder});
                    } else if (checkErr[0] != null) {
                        setErrFromRaw(out, String.valueOf(checkErr[0]), "path_not_allowed");
                        return;
                    } else {
                        setErr(out, "path_not_allowed",
                                "JAR host does not support allowed_roots validation: " + parentJarId);
                        return;
                    }
                } else {
                    resolved = host.equals(new Object[]{"resolve_parent_loader", parentKind, joinedIds.toString(),
                            loaderHolder, errHolder});
                }
            }
            if (!resolved || !(loaderHolder[0] instanceof ClassLoader)) {
                String rawErr = errHolder[0] != null ? String.valueOf(errHolder[0]) : ("handle_not_found:JAR handle not found: " + parentJarId);
                int colon = rawErr.indexOf(':');
                String ec = colon > 0 ? rawErr.substring(0, colon) : "handle_not_found";
                String em = colon > 0 ? rawErr.substring(colon + 1) : rawErr;
                Object[] hidHolder = new Object[1];
                try { host.equals(new Object[]{"host_id", hidHolder}); } catch (Throwable ignored) {}
                if (hidHolder[0] != null) out.put("host_id", String.valueOf(hidHolder[0]));
                setErr(out, ec, em);
                return;
            }
            String expectedJarShaRaw = argString(args, "expected_parent_jar_sha256", "").trim().toLowerCase();
            if (expectedJarShaRaw.length() > 0) {
                String[] expectedShas = expectedJarShaRaw.split(",", -1);
                for (int i = 0; i < jarIds.size() && i < expectedShas.length; i++) {
                    String expectedJarSha = expectedShas[i].trim();
                    if (expectedJarSha.length() == 0) continue;
                    String singleJarId = (String) jarIds.get(i);
                    Object[] jarHolder = new Object[1];
                    if (host.equals(new Object[]{"get_jar", singleJarId, jarHolder}) && jarHolder[0] instanceof Object[]) {
                        Object[] meta = (Object[]) jarHolder[0];
                        String actualSha = (meta.length > 4 && meta[4] != null) ? String.valueOf(meta[4]).trim().toLowerCase() : "";
                        if (!expectedJarSha.equals(actualSha)) {
                            Object[] hidHolder = new Object[1];
                            try { host.equals(new Object[]{"host_id", hidHolder}); } catch (Throwable ignored) {}
                            if (hidHolder[0] != null) out.put("host_id", String.valueOf(hidHolder[0]));
                            setErr(out, "jar_digest_mismatch", "loaded JAR sha256 " + actualSha + " differs from expected sha256 " + expectedJarSha);
                            return;
                        }
                    }
                }
            }
            parentLoader = (ClassLoader) loaderHolder[0];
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
                Object[] hidHolder = new Object[1];
                try { host.equals(new Object[]{"host_id", hidHolder}); } catch (Throwable ignored) {}
                if (hidHolder[0] != null) out.put("host_id", String.valueOf(hidHolder[0]));
                setErr(out, ec, em);
                return;
            }
            parentLoader = (ClassLoader) loaderHolder[0];
        } else {
            setErr(out, "invalid_argument", "unsupported parent kind: " + preview(parentKind, 64));
            return;
        }

        BytecodeLoaderPlugin worker = new BytecodeLoaderPlugin(
                this,
                parentLoader,
                className,
                classBytes,
                methodName,
                autoMethod,
                allowDefaultToString,
                argStrings,
                callerTccl,
                this.hostRef);
        classBytes = null;

        Object captureHost = this.hostRef;
        Object hostCaptureSlot = null;
        boolean hostCapture = false;
        boolean localCapture = false;
        PrintStream localOrigOut = null;
        PrintStream localOrigErr = null;
        PrintStream localCapOut = null;
        PrintStream localCapErr = null;
        ByteArrayOutputStream localOutBuf = null;
        ByteArrayOutputStream localErrBuf = null;
        Object[] captureSnap = null;
        Thread thread = null;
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

            thread = new Thread(worker, "task-exec-worker");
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
                    if (!worker.workerFinished && !worker.workerDone) {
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

        long duration = System.currentTimeMillis() - started;
        if (duration < 0L) duration = 0L;

        if (interrupted) {
            worker.clearTargetBytes();
            String interruptedTrunc = emitCapturedStreams(out, captureSnap, "0");
            out.put("truncated", interruptedTrunc);
            setErr(out, "execution_interrupted", "waiting for bytecode execution interrupted");
            return;
        }

        if (timedOut) {
            if (thread != null) {
                try { thread.interrupt(); } catch (Throwable ignored) {}
            }
            worker.clearTargetBytes();
            out.put("duration_ms", String.valueOf(duration));
            out.put("class_name", className);
            out.put("method", methodName);
            String timeoutTrunc = emitCapturedStreams(out, captureSnap, "0");
            out.put("truncated", timeoutTrunc);
            out.put("timed_out", "1");
            setErr(out, "execution_timeout",
                    "bytecode execution timed out after " + timeoutMs + " ms (daemon thread interrupted; JVM cannot force-kill blocked code)");
            return;
        }

        worker.clearTargetBytes();

        if (!worker.workerOk) {
            String errTrunc = emitCapturedStreams(out, captureSnap, "0");
            out.put("truncated", errTrunc);
            if (worker.workerSetTargetMajor && targetVer[0] > 0) {
                out.put("target_class_major", String.valueOf(targetVer[0]));
            }
            if (worker.workerAvailMethods != null) {
                out.put("available_methods", worker.workerAvailMethods);
            }
            if (worker.workerExpected != null) {
                out.put("expected", worker.workerExpected);
            }
            if (worker.workerActual != null) {
                out.put("actual", worker.workerActual);
            }
            if (worker.workerError != null) {
                putStructuredException(out, worker.workerError);
            }
            setErr(out,
                    worker.workerErrCode != null ? worker.workerErrCode : "invocation_failed",
                    worker.workerErrMsg != null ? worker.workerErrMsg : "bytecode invocation failed");
            return;
        }

        String resultText = worker.workerFormattedText != null ? worker.workerFormattedText : "null";
        String truncated = "0";
        try {
            byte[] resBytes = resultText.getBytes("UTF-8");
            if (resBytes.length > MAX_RESULT_BYTES) {
                out.put("result_total_bytes", String.valueOf(resBytes.length));
                resultText = truncateUtf8(resultText, MAX_RESULT_BYTES);
                truncated = "1";
            }
        } catch (Throwable ignored) {}

        truncated = emitCapturedStreams(out, captureSnap, truncated);
        out.put("ok", "1");
        out.put("class_name", className);
        out.put("method", worker.workerResolvedMethod != null ? worker.workerResolvedMethod : methodName);
        out.put("method_signature", worker.workerMethodSig != null ? worker.workerMethodSig : "");
        out.put("result", resultText);
        out.put("result_encoding", worker.workerResultEncoding != null ? worker.workerResultEncoding : "text");
        out.put("result_type", worker.workerResultType != null ? worker.workerResultType : "java.lang.Object");
        out.put("static", worker.workerIsStatic ? "1" : "0");
        out.put("duration_ms", String.valueOf(duration));
        out.put("args_count", String.valueOf(argCount));
        out.put("truncated", truncated);
        out.put("parent_kind", parentKind);
        out.put("timed_out", "0");
    }

    public void run() {
        Object capHost = this.captureHost;
        Object capSlot = this.captureSlot;
        if (capHost != null && capSlot != null) {
            try { capHost.equals(new Object[]{"stream_capture_bind", capSlot}); } catch (Throwable ignored) {}
        }
        ClassLoader prevTccl = Thread.currentThread().getContextClassLoader();
        try {
            if (execTccl != null) {
                try { Thread.currentThread().setContextClassLoader(execTccl); } catch (Throwable ignored) {}
            }
            List localArgs;
            synchronized (this) {
                localArgs = this.execArgStrings;
                this.execArgStrings = null;
            }
            if (localArgs == null) localArgs = new ArrayList();
            int argCount = localArgs.size();

            Class loaded;
            try {
                loaded = Class.forName(targetClassName, true, this);
            } catch (UnsupportedClassVersionError ucve) {
                this.workerSetTargetMajor = true;
                this.workerError = ucve;
                this.workerErrCode = "class_version_unsupported";
                this.workerErrMsg = describe(ucve);
                return;
            } catch (ClassNotFoundException e) {
                this.workerError = e;
                this.workerErrCode = "class_not_found";
                this.workerErrMsg = "class not found: " + targetClassName + " (" + describe(e) + ")";
                return;
            } catch (Throwable t) {
                this.workerError = t;
                this.workerErrCode = "load_failed";
                this.workerErrMsg = "failed to load class " + targetClassName + ": " + describe(t);
                return;
            }

            Method chosen = null;
            Object[] converted = null;

            if (execAutoMethod) {
                chosen = findMethodBySignature(loaded, "execute", new Class[]{Map.class});
                if (chosen != null) {
                    converted = new Object[]{buildAutoParamsMap(localArgs)};
                }
                if (chosen == null) {
                    chosen = findMethodBySignature(loaded, "execute", new Class[0]);
                    if (chosen != null) converted = new Object[0];
                }
                if (chosen == null) {
                    chosen = findMethodBySignature(loaded, "call", new Class[0]);
                    if (chosen != null) converted = new Object[0];
                }
                if (chosen == null) {
                    chosen = findMethodBySignature(loaded, "run", new Class[0]);
                    if (chosen != null) converted = new Object[0];
                }
                if (chosen == null) {
                    chosen = findMethodBySignature(loaded, "main", new Class[]{String[].class});
                    if (chosen != null) converted = new Object[]{toStringArray(localArgs)};
                }
                if (chosen == null) {
                    Method ts = null;
                    try {
                        ts = loaded.getMethod("toString", new Class[0]);
                    } catch (Throwable ignored) {}
                    if (ts != null && !execAllowDefaultToString && ts.getDeclaringClass() == Object.class) {
                        this.workerErrCode = "toString_not_overridden";
                        this.workerErrMsg = "class " + targetClassName + " does not override toString(); set allow_default_to_string=true to permit Object.toString()";
                        return;
                    }
                    if (ts == null) {
                        String avail = "";
                        try { avail = cap(allPublicMethodSignatures(loaded), MAX_MESSAGE); } catch (Throwable ignored) {}
                        this.workerAvailMethods = avail;
                        this.workerErrCode = "method_not_found";
                        this.workerErrMsg = "no entry method found on " + targetClassName + "; available: " + avail;
                        return;
                    }
                    chosen = ts;
                    converted = new Object[0];
                }
                localArgs = null;
            } else {
                List candidates;
                try {
                    candidates = collectNamedMethods(loaded, execMethodName);
                } catch (Throwable t) {
                    this.workerError = t;
                    this.workerErrCode = "invocation_failed";
                    this.workerErrMsg = "method lookup failed on " + targetClassName + ": " + describe(t);
                    return;
                }
                if (candidates.isEmpty()) {
                    String avail = "";
                    try {
                        avail = cap(allPublicMethodSignatures(loaded), MAX_MESSAGE);
                    } catch (Throwable ignored) {}
                    this.workerAvailMethods = avail;
                    this.workerErrCode = "method_not_found";
                    this.workerErrMsg = "no method named '" + execMethodName + "' on " + targetClassName + "; available: " + avail;
                    return;
                }

                List matchingCount = new ArrayList();
                for (int i = 0; i < candidates.size(); i++) {
                    Method m = (Method) candidates.get(i);
                    if (m.getParameterTypes().length == argCount) matchingCount.add(m);
                }
                String available = cap(joinSignatures(candidates), MAX_MESSAGE);
                String unsupportedMsg = null;
                String invalidMsg = null;
                if (!matchingCount.isEmpty()) {
                    for (int i = 0; i < matchingCount.size(); i++) {
                        Method m = (Method) matchingCount.get(i);
                        try {
                            Object[] conv = convertArguments(localArgs, m.getParameterTypes());
                            chosen = m;
                            converted = conv;
                            break;
                        } catch (UnsupportedOperationException ue) {
                            if (unsupportedMsg == null) unsupportedMsg = ue.getMessage();
                        } catch (IllegalArgumentException ie) {
                            if (invalidMsg == null) invalidMsg = ie.getMessage();
                        }
                    }
                }
                if (chosen == null && "main".equals(execMethodName)) {
                    Method mainM = findMethodBySignature(loaded, "main", new Class[]{String[].class});
                    if (mainM != null) {
                        chosen = mainM;
                        converted = new Object[]{toStringArray(localArgs)};
                    }
                }
                if (chosen == null && "execute".equals(execMethodName)) {
                    Method execMap = findMethodBySignature(loaded, "execute", new Class[]{Map.class});
                    if (execMap != null) {
                        chosen = execMap;
                        converted = new Object[]{buildAutoParamsMap(localArgs)};
                    }
                }
                localArgs = null;
                if (chosen == null) {
                    if (matchingCount.isEmpty()) {
                        String expected = parameterCounts(candidates);
                        this.workerAvailMethods = available;
                        this.workerExpected = expected;
                        this.workerActual = String.valueOf(argCount);
                        this.workerErrCode = "argument_count_mismatch";
                        this.workerErrMsg = "argument count mismatch: expected " + expected + ", actual " + argCount + "; available: " + available;
                        return;
                    }
                    this.workerAvailMethods = available;
                    if (invalidMsg != null) {
                        this.workerErrCode = "invalid_argument";
                        this.workerErrMsg = invalidMsg + "; available: " + available;
                    } else {
                        this.workerErrCode = "unsupported_argument_type";
                        this.workerErrMsg = (unsupportedMsg != null ? unsupportedMsg : "unsupported argument type") + "; available: " + available;
                    }
                    return;
                }
            }

            boolean isStatic = Modifier.isStatic(chosen.getModifiers());
            Object target = null;
            if (!isStatic) {
                try {
                    Constructor ctor = loaded.getDeclaredConstructor(new Class[0]);
                    ctor.setAccessible(true);
                    target = ctor.newInstance(new Object[0]);
                } catch (NoSuchMethodException e) {
                    this.workerError = e;
                    this.workerErrCode = "constructor_not_found";
                    this.workerErrMsg = "no no-arg constructor on " + targetClassName;
                    return;
                } catch (InvocationTargetException ite) {
                    Throwable cause = ite.getCause() != null ? ite.getCause() : ite;
                    this.workerError = cause;
                    this.workerErrCode = "invocation_failed";
                    this.workerErrMsg = "constructor failed: " + describe(cause);
                    return;
                } catch (Throwable t) {
                    this.workerError = t;
                    this.workerErrCode = "constructor_not_found";
                    this.workerErrMsg = "cannot use a no-arg constructor on " + targetClassName + ": " + describe(t);
                    return;
                }
            }

            Object result;
            try {
                try {
                    result = chosen.invoke(isStatic ? null : target, converted);
                } catch (IllegalAccessException iae) {
                    try {
                        chosen.setAccessible(true);
                    } catch (Throwable t) {
                        this.workerError = t;
                        this.workerErrCode = "invocation_failed";
                        this.workerErrMsg = "method is not accessible: " + describe(t);
                        return;
                    }
                    result = chosen.invoke(isStatic ? null : target, converted);
                }
            } catch (InvocationTargetException ite) {
                Throwable cause = ite.getCause() != null ? ite.getCause() : ite;
                this.workerError = cause;
                this.workerErrCode = "invocation_failed";
                this.workerErrMsg = "method threw " + describe(cause);
                return;
            } catch (Throwable t) {
                this.workerError = t;
                this.workerErrCode = "invocation_failed";
                this.workerErrMsg = "method invocation failed: " + describe(t);
                return;
            }

            String[] formatted;
            try {
                formatted = formatResult(result);
            } catch (Throwable t) {
                this.workerError = t;
                this.workerErrCode = "invocation_failed";
                this.workerErrMsg = "cannot format result: " + describe(t);
                return;
            }

            this.workerFormattedText = formatted[0];
            this.workerResultEncoding = formatted[1];
            this.workerResolvedMethod = chosen.getName();
            this.workerMethodSig = signatureOf(chosen);
            this.workerResultType = typeName(chosen.getReturnType());
            this.workerIsStatic = isStatic;
            this.workerOk = true;
        } finally {
            try {
                Thread.currentThread().setContextClassLoader(prevTccl);
            } catch (Throwable ignored) {}
            clearTargetBytes();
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
            this.workerDone = true;
        }
    }

    private static int parseTimeoutMs(String raw) {
        if (raw == null || raw.trim().length() == 0) return DEFAULT_TIMEOUT_MS;
        try {
            long val = Long.parseLong(raw.trim());
            if (val < (long) MIN_TIMEOUT_MS) return MIN_TIMEOUT_MS;
            if (val > (long) MAX_TIMEOUT_MS) return MAX_TIMEOUT_MS;
            return (int) val;
        } catch (Throwable ignored) {
            return DEFAULT_TIMEOUT_MS;
        }
    }

    private static String extractAllowedRoots(Map args) {
        if (args == null) return "";
        Object v;
        try {
            v = args.get("allowed_roots");
        } catch (Throwable t) {
            return "";
        }
        if (v == null) return "";
        if (v instanceof List) {
            List l = (List) v;
            StringBuffer sb = new StringBuffer();
            for (int i = 0; i < l.size(); i++) {
                Object item = l.get(i);
                if (item == null) continue;
                if (sb.length() > 0) sb.append('\n');
                if (item instanceof byte[]) {
                    try {
                        sb.append(new String((byte[]) item, "UTF-8"));
                    } catch (Throwable ignored) {
                        sb.append(String.valueOf(item));
                    }
                } else {
                    sb.append(String.valueOf(item));
                }
            }
            return sb.toString();
        }
        return argString(args, "allowed_roots", "");
    }

    private static boolean hasAllowedRoots(String allowedRootsRaw) {
        if (allowedRootsRaw == null) return false;
        String[] lines = allowedRootsRaw.split("\\r?\\n");
        for (int i = 0; i < lines.length; i++) {
            if (lines[i].trim().length() > 0) return true;
        }
        return false;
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

    // ==================== Parent ClassLoader & JVM version ====================

    private static ClassLoader resolveJdkOnlyClassLoader() {
        try {
            Method getPlatform = ClassLoader.class.getMethod("getPlatformClassLoader", new Class[0]);
            return (ClassLoader) getPlatform.invoke(null, new Object[0]);
        } catch (Throwable ignored) {}
        try {
            ClassLoader sys = ClassLoader.getSystemClassLoader();
            if (sys != null) {
                return sys.getParent();
            }
        } catch (Throwable ignored) {}
        return null;
    }

    private static int[] parseTargetClassVersion() {
        String raw = System.getProperty("java.class.version", "").trim();
        if (raw.length() == 0) return new int[]{0, 0};
        try {
            int dot = raw.indexOf('.');
            if (dot < 0) {
                return new int[]{Integer.parseInt(raw), 0};
            }
            int maj = Integer.parseInt(raw.substring(0, dot));
            int min = Integer.parseInt(raw.substring(dot + 1));
            return new int[]{maj, min};
        } catch (Throwable ignored) {
            return new int[]{0, 0};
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

    private static String[] parseParentSpec(Map args) {
        String kind = argString(args, "parent_kind", "").trim().toLowerCase();
        String jarId = argString(args, "parent_jar_id", "").trim();
        if (jarId.length() == 0) {
            jarId = argString(args, "parent_jar_ids", "").trim();
        }
        String loaderId = argString(args, "parent_loader_id", "").trim();
        String rawParent = argString(args, "parent", "").trim();
        if (kind.length() == 0 && rawParent.length() > 0) {
            if (rawParent.startsWith("{")) {
                kind = extractJsonStringField(rawParent, "kind").trim().toLowerCase();
                String extractedJar = extractJsonStringField(rawParent, "jar_id").trim();
                if (extractedJar.length() > 0 && jarId.length() == 0) jarId = extractedJar;
                String extractedJars = extractJsonStringArrayAsCsv(rawParent, "jar_ids").trim();
                if (extractedJars.length() > 0 && jarId.length() == 0) jarId = extractedJars;
                String extractedLoader = extractJsonStringField(rawParent, "loader_id").trim();
                if (extractedLoader.length() > 0 && loaderId.length() == 0) loaderId = extractedLoader;
            } else {
                kind = rawParent.toLowerCase();
            }
        }
        if (kind.length() == 0) kind = "tccl";
        return new String[]{kind, jarId, loaderId};
    }

    private static String extractJsonStringArrayAsCsv(String json, String field) {
        String needle = "\"" + field + "\"";
        int idx = json.indexOf(needle);
        if (idx < 0) return "";
        int colon = json.indexOf(':', idx + needle.length());
        if (colon < 0) return "";
        int i = colon + 1;
        while (i < json.length() && isAsciiSpace(json.charAt(i))) i++;
        if (i >= json.length() || json.charAt(i) != '[') return "";
        i++;
        StringBuilder out = new StringBuilder();
        while (i < json.length()) {
            while (i < json.length() && (isAsciiSpace(json.charAt(i)) || json.charAt(i) == ',')) i++;
            if (i >= json.length() || json.charAt(i) == ']') break;
            if (json.charAt(i) != '"') break;
            i++;
            StringBuilder item = new StringBuilder();
            while (i < json.length()) {
                char c = json.charAt(i++);
                if (c == '\\' && i < json.length()) {
                    item.append(json.charAt(i++));
                } else if (c == '"') {
                    break;
                } else {
                    item.append(c);
                }
            }
            String s = item.toString().trim();
            if (s.length() > 0) {
                if (out.length() > 0) out.append(',');
                out.append(s);
            }
        }
        return out.toString();
    }

    private static String extractJsonStringField(String json, String field) {
        String needle = "\"" + field + "\"";
        int idx = json.indexOf(needle);
        if (idx < 0) return "";
        int colon = json.indexOf(':', idx + needle.length());
        if (colon < 0) return "";
        int i = colon + 1;
        while (i < json.length() && isAsciiSpace(json.charAt(i))) i++;
        if (i >= json.length() || json.charAt(i) != '"') return "";
        i++;
        StringBuilder sb = new StringBuilder();
        while (i < json.length()) {
            char c = json.charAt(i++);
            if (c == '\\' && i < json.length()) {
                char esc = json.charAt(i++);
                if (esc == '"' || esc == '\\' || esc == '/') sb.append(esc);
                else if (esc == 'n') sb.append('\n');
                else if (esc == 'r') sb.append('\r');
                else if (esc == 't') sb.append('\t');
                else sb.append(esc);
            } else if (c == '"') {
                break;
            } else {
                sb.append(c);
            }
        }
        return sb.toString();
    }

    // ==================== Arguments and result values ====================

    private static String argString(Map args, String key, String def) {
        if (args == null) return def;
        Object v;
        try {
            v = args.get(key);
        } catch (Throwable t) {
            return def;
        }
        if (v == null) return def;
        if (v instanceof byte[]) {
            try {
                return new String((byte[]) v, "UTF-8");
            } catch (Throwable ignored) {
                return def;
            }
        }
        if (v instanceof char[]) return new String((char[]) v);
        return String.valueOf(v);
    }

    private static List splitArgs(String raw) {
        List list = new ArrayList();
        if (raw == null || raw.length() == 0) return list;
        int n = raw.length();
        if (raw.charAt(n - 1) == '\n') n--;
        if (n > 0 && raw.charAt(n - 1) == '\r') n--;
        if (n == 0) return list;
        int start = 0;
        for (int i = 0; i < n; i++) {
            if (raw.charAt(i) == '\n') {
                int end = i;
                if (end > start && raw.charAt(end - 1) == '\r') end--;
                list.add(raw.substring(start, end));
                start = i + 1;
            }
        }
        int end = n;
        if (end > start && raw.charAt(end - 1) == '\r') end--;
        list.add(raw.substring(start, end));
        return list;
    }

    private static Object[] convertArguments(List argStrings, Class[] types) {
        Object[] converted = new Object[types.length];
        for (int i = 0; i < types.length; i++) {
            converted[i] = convertValue((String) argStrings.get(i), types[i], i);
        }
        return converted;
    }

    private static Object convertValue(String text, Class type, int index) {
        if (text == null) text = "";
        if ("null".equals(text) && !type.isPrimitive()) return null;
        if (type == String.class || type == CharSequence.class || type == Object.class) return text;
        if (type == Integer.TYPE || type == Integer.class) {
            try { return Integer.valueOf(Integer.parseInt(text)); } catch (NumberFormatException e) { throw invalidValue(text, "int", index); }
        }
        if (type == Long.TYPE || type == Long.class) {
            try { return Long.valueOf(Long.parseLong(text)); } catch (NumberFormatException e) { throw invalidValue(text, "long", index); }
        }
        if (type == Short.TYPE || type == Short.class) {
            try { return Short.valueOf(Short.parseShort(text)); } catch (NumberFormatException e) { throw invalidValue(text, "short", index); }
        }
        if (type == Byte.TYPE || type == Byte.class) {
            try { return Byte.valueOf(Byte.parseByte(text)); } catch (NumberFormatException e) { throw invalidValue(text, "byte", index); }
        }
        if (type == Float.TYPE || type == Float.class) {
            try { return Float.valueOf(Float.parseFloat(text)); } catch (NumberFormatException e) { throw invalidValue(text, "float", index); }
        }
        if (type == Double.TYPE || type == Double.class) {
            try { return Double.valueOf(Double.parseDouble(text)); } catch (NumberFormatException e) { throw invalidValue(text, "double", index); }
        }
        if (type == Boolean.TYPE || type == Boolean.class) {
            if ("true".equalsIgnoreCase(text) || "1".equals(text)) return Boolean.TRUE;
            if ("false".equalsIgnoreCase(text) || "0".equals(text)) return Boolean.FALSE;
            throw invalidValue(text, "boolean (true/1/false/0)", index);
        }
        if (type == Character.TYPE || type == Character.class) {
            if (text.length() != 1) throw invalidValue(text, "char (exactly one character)", index);
            return Character.valueOf(text.charAt(0));
        }
        if (type.isArray()) {
            throw new UnsupportedOperationException("unsupported argument type " + typeName(type) + " for argument " + (index + 1) + " (array parameters are not supported)");
        }
        throw new UnsupportedOperationException("unsupported argument type " + typeName(type) + " for argument " + (index + 1));
    }

    private static IllegalArgumentException invalidValue(String text, String typeLabel, int index) {
        return new IllegalArgumentException("argument " + (index + 1) + " value '" + preview(text, 80) + "' is not a valid " + typeLabel);
    }

    private static String[] formatResult(Object result) {
        if (result == null) return new String[]{"null", "null"};
        if (result instanceof byte[]) return new String[]{encodeBase64((byte[]) result), "base64"};
        if (result instanceof char[]) return new String[]{new String((char[]) result), "text"};
        return new String[]{String.valueOf(result), "text"};
    }

    // ==================== Byte decoding & crypto ====================

    private static byte[] decodeChunkBase64(String text, int maxBytes, Map out) {
        long outLen = validateAndMeasureBase64(text);
        if (outLen <= 0L) {
            setErr(out, "invalid_argument", "invalid base64: no data");
            return null;
        }
        if (outLen > (long) maxBytes) {
            setErr(out, "payload_too_large", "chunk exceeds 262144 byte limit (" + outLen + " bytes)");
            return null;
        }
        return decodeValidatedBase64(text, (int) outLen);
    }

    private static byte[] decodeBase64(String text, int maxBytes) {
        long outLen = validateAndMeasureBase64(text);
        if (outLen > (long) maxBytes) {
            throw new IllegalArgumentException("decoded class bytes exceed the 2 MiB cap (" + maxBytes + " bytes)");
        }
        return decodeValidatedBase64(text, (int) outLen);
    }

    private static long validateAndMeasureBase64(String text) {
        int n = text.length();
        int sig = 0;
        int pad = 0;
        boolean paddingSeen = false;
        for (int i = 0; i < n; i++) {
            char c = text.charAt(i);
            if (isAsciiSpace(c)) continue;
            if (c == '=') {
                paddingSeen = true;
                pad++;
                if (pad > 2) throw new IllegalArgumentException("invalid base64: too many '=' padding characters");
                continue;
            }
            if (paddingSeen) throw new IllegalArgumentException("invalid base64: data appears after '=' padding");
            if (base64Value(c) < 0) throw new IllegalArgumentException("invalid base64 character '" + printableChar(c) + "' at offset " + i);
            sig++;
        }
        if (sig == 0) throw new IllegalArgumentException("invalid base64: no data");
        long total = (long) sig + (long) pad;
        if (total % 4 != 0) throw new IllegalArgumentException("invalid base64: significant character count " + total + " is not a multiple of 4");
        int rem = sig % 4;
        if (rem == 1) throw new IllegalArgumentException("invalid base64: truncated final group");
        long outLen = ((long) sig / 4) * 3;
        if (rem == 2) outLen += 1;
        else if (rem == 3) outLen += 2;
        return outLen;
    }

    private static byte[] decodeValidatedBase64(String text, int outLen) {
        int n = text.length();
        byte[] out = new byte[outLen];
        int[] quad = new int[4];
        int q = 0;
        int op = 0;
        for (int i = 0; i < n; i++) {
            char c = text.charAt(i);
            if (isAsciiSpace(c)) continue;
            if (c == '=') break;
            quad[q++] = base64Value(c);
            if (q == 4) {
                out[op++] = (byte) ((quad[0] << 2) | (quad[1] >> 4));
                out[op++] = (byte) ((quad[1] << 4) | (quad[2] >> 2));
                out[op++] = (byte) ((quad[2] << 6) | quad[3]);
                q = 0;
            }
        }
        if (q == 2) {
            out[op++] = (byte) ((quad[0] << 2) | (quad[1] >> 4));
        } else if (q == 3) {
            out[op++] = (byte) ((quad[0] << 2) | (quad[1] >> 4));
            out[op++] = (byte) ((quad[1] << 4) | (quad[2] >> 2));
        }
        if (op != out.length) throw new IllegalArgumentException("invalid base64: decoded length mismatch");
        return out;
    }

    private static String encodeBase64(byte[] data) {
        if (data == null || data.length == 0) return "";
        StringBuilder sb = new StringBuilder();
        int i = 0;
        while (i + 2 < data.length) {
            int n = ((data[i] & 0xFF) << 16) | ((data[i + 1] & 0xFF) << 8) | (data[i + 2] & 0xFF);
            sb.append(B64_ALPHABET.charAt((n >>> 18) & 63));
            sb.append(B64_ALPHABET.charAt((n >>> 12) & 63));
            sb.append(B64_ALPHABET.charAt((n >>> 6) & 63));
            sb.append(B64_ALPHABET.charAt(n & 63));
            i += 3;
        }
        int rem = data.length - i;
        if (rem == 1) {
            int b0 = data[i] & 0xFF;
            sb.append(B64_ALPHABET.charAt(b0 >>> 2));
            sb.append(B64_ALPHABET.charAt((b0 & 3) << 4));
            sb.append("==");
        } else if (rem == 2) {
            int b0 = data[i] & 0xFF;
            int b1 = data[i + 1] & 0xFF;
            sb.append(B64_ALPHABET.charAt(b0 >>> 2));
            sb.append(B64_ALPHABET.charAt(((b0 & 3) << 4) | (b1 >>> 4)));
            sb.append(B64_ALPHABET.charAt((b1 & 15) << 2));
            sb.append('=');
        }
        return sb.toString();
    }

    private static int base64Value(char c) {
        if (c >= 'A' && c <= 'Z') return c - 'A';
        if (c >= 'a' && c <= 'z') return c - 'a' + 26;
        if (c >= '0' && c <= '9') return c - '0' + 52;
        if (c == '+') return 62;
        if (c == '/') return 63;
        return -1;
    }

    private static byte[] decodeHex(String text, int maxBytes) {
        StringBuilder digits = new StringBuilder(text.length());
        for (int i = 0; i < text.length(); i++) {
            char c = text.charAt(i);
            if (isAsciiSpace(c)) continue;
            digits.append(c);
        }
        int start = 0;
        if (digits.length() >= 2 && digits.charAt(0) == '0'
                && (digits.charAt(1) == 'x' || digits.charAt(1) == 'X')) {
            start = 2;
        }
        int count = digits.length() - start;
        if (count == 0) throw new IllegalArgumentException("invalid hex: no data");
        if ((count & 1) != 0) throw new IllegalArgumentException("invalid hex: odd number of digits (" + count + ")");
        long outLen = (long) (count / 2);
        if (outLen > (long) maxBytes) throw new IllegalArgumentException("decoded class bytes exceed the 2 MiB cap (" + maxBytes + " bytes)");
        byte[] out = new byte[(int) outLen];
        for (int i = 0; i < out.length; i++) {
            int hi = hexValue(digits.charAt(start + i * 2));
            int lo = hexValue(digits.charAt(start + i * 2 + 1));
            if (hi < 0 || lo < 0) {
                throw new IllegalArgumentException("invalid hex character at digit " + (start + i * 2) + ": '" + printableChar(digits.charAt(start + i * 2)) + "' / '" + printableChar(digits.charAt(start + i * 2 + 1)) + "'");
            }
            out[i] = (byte) ((hi << 4) | lo);
        }
        return out;
    }

    private static int hexValue(char c) {
        if (c >= '0' && c <= '9') return c - '0';
        if (c >= 'a' && c <= 'f') return c - 'a' + 10;
        if (c >= 'A' && c <= 'F') return c - 'A' + 10;
        return -1;
    }

    private static boolean isHex64(String s) {
        if (s == null || s.length() != 64) return false;
        for (int i = 0; i < 64; i++) {
            if (hexValue(s.charAt(i)) < 0) return false;
        }
        return true;
    }

    private static String sha256Hex(byte[] data) {
        try {
            MessageDigest md = MessageDigest.getInstance("SHA-256");
            byte[] d = md.digest(data);
            StringBuilder sb = new StringBuilder(d.length * 2);
            for (int i = 0; i < d.length; i++) {
                int v = d[i] & 0xFF;
                sb.append(Character.forDigit(v >>> 4, 16));
                sb.append(Character.forDigit(v & 15, 16));
            }
            return sb.toString();
        } catch (Throwable ignored) {
            return "";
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

    private static boolean isAsciiSpace(char c) {
        return c == ' ' || c == '\t' || c == '\r' || c == '\n';
    }

    private static String printableChar(char c) {
        if (c >= 32 && c < 127) return String.valueOf(c);
        String hex = Integer.toHexString(c);
        while (hex.length() < 4) hex = "0" + hex;
        return "\\u" + hex;
    }

    // ==================== Minimal class file parser (class name inference) ====================

    private static boolean hasClassMagic(byte[] data) {
        return data != null && data.length >= 4
                && (data[0] & 0xFF) == 0xCA && (data[1] & 0xFF) == 0xFE
                && (data[2] & 0xFF) == 0xBA && (data[3] & 0xFF) == 0xBE;
    }

    private static String inferClassName(byte[] data) {
        try {
            DataInputStream in = new DataInputStream(new ByteArrayInputStream(data));
            int magic = in.readInt();
            if (magic != 0xCAFEBABE) throw new IllegalArgumentException("bad class file magic");
            in.readUnsignedShort();
            in.readUnsignedShort();
            int cpCount = in.readUnsignedShort();
            if (cpCount == 0) throw new IllegalArgumentException("constant_pool_count is 0");
            String[] utf8 = new String[cpCount];
            int[] classRefs = new int[cpCount];
            for (int i = 1; i < cpCount; i++) {
                int tag = in.readUnsignedByte();
                switch (tag) {
                    case 1:
                        utf8[i] = in.readUTF();
                        break;
                    case 3:
                    case 4:
                        skipFully(in, 4);
                        break;
                    case 5:
                    case 6:
                        skipFully(in, 8);
                        i++;
                        break;
                    case 7:
                        classRefs[i] = in.readUnsignedShort();
                        break;
                    case 8:
                    case 16:
                    case 19:
                    case 20:
                        skipFully(in, 2);
                        break;
                    case 9:
                    case 10:
                    case 11:
                    case 12:
                    case 17:
                    case 18:
                        skipFully(in, 4);
                        break;
                    case 15:
                        skipFully(in, 3);
                        break;
                    default:
                        throw new IllegalArgumentException("unsupported constant pool tag " + tag + " at entry " + i);
                }
            }
            in.readUnsignedShort();
            int thisClass = in.readUnsignedShort();
            if (thisClass <= 0 || thisClass >= cpCount) throw new IllegalArgumentException("invalid this_class index " + thisClass);
            int nameIndex = classRefs[thisClass];
            if (nameIndex <= 0 || nameIndex >= cpCount) throw new IllegalArgumentException("this_class is not a Class entry with a valid name index");
            String internalName = utf8[nameIndex];
            if (internalName == null) throw new IllegalArgumentException("this_class name is not a Utf8 constant");
            String dotted = internalName.replace('/', '.');
            if (!isValidClassName(dotted)) throw new IllegalArgumentException("invalid class name in class file: " + preview(dotted, 120));
            return dotted;
        } catch (IllegalArgumentException e) {
            throw e;
        } catch (IOException e) {
            throw new IllegalArgumentException("truncated class file: " + describe(e));
        } catch (Throwable t) {
            throw new IllegalArgumentException(describe(t));
        }
    }

    private static void skipFully(DataInputStream in, int count) throws IOException {
        int remaining = count;
        while (remaining > 0) {
            int skipped = in.skipBytes(remaining);
            if (skipped <= 0) {
                in.readByte();
                skipped = 1;
            }
            remaining -= skipped;
        }
    }

    private static boolean isValidClassName(String name) {
        if (name == null) return false;
        int len = name.length();
        if (len == 0 || len > MAX_CLASS_NAME) return false;
        int start = 0;
        while (start < len) {
            int end = name.indexOf('.', start);
            if (end < 0) end = len;
            if (end == start) return false;
            if (!Character.isJavaIdentifierStart(name.charAt(start))) return false;
            for (int i = start + 1; i < end; i++) {
                if (!Character.isJavaIdentifierPart(name.charAt(i))) return false;
            }
            if (end >= len) break;
            start = end + 1;
            if (start >= len) return false;
        }
        return true;
    }

    // ==================== Method lookup and reflection ====================

    private static boolean isTrueString(String v) {
        return "1".equals(v) || "true".equalsIgnoreCase(v) || "yes".equalsIgnoreCase(v);
    }

    private static String[] toStringArray(List items) {
        if (items == null || items.isEmpty()) return new String[0];
        String[] out = new String[items.size()];
        for (int i = 0; i < items.size(); i++) {
            Object v = items.get(i);
            out[i] = v == null ? "" : String.valueOf(v);
        }
        return out;
    }

    private static Map buildAutoParamsMap(List items) {
        Map map = new LinkedHashMap();
        if (items == null) return map;
        for (int i = 0; i < items.size(); i++) {
            String line = String.valueOf(items.get(i));
            int eq = line.indexOf('=');
            if (eq > 0) {
                map.put(line.substring(0, eq).trim(), line.substring(eq + 1));
            } else if (line.length() > 0) {
                map.put("arg" + i, line);
            }
        }
        return map;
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

    private static List collectNamedMethods(Class cls, String name) {
        TreeMap pub = new TreeMap();
        TreeMap decl = new TreeMap();
        Method[] ms = cls.getMethods();
        for (int i = 0; i < ms.length; i++) {
            Method m = ms[i];
            if (!name.equals(m.getName())) continue;
            if (m.isBridge() || m.isSynthetic()) continue;
            pub.put(signatureOf(m), m);
        }
        Class cur = cls;
        while (cur != null) {
            Method[] ds = cur.getDeclaredMethods();
            for (int i = 0; i < ds.length; i++) {
                Method m = ds[i];
                if (!name.equals(m.getName())) continue;
                if (m.isBridge() || m.isSynthetic()) continue;
                String sig = signatureOf(m);
                if (!pub.containsKey(sig) && !decl.containsKey(sig)) decl.put(sig, m);
            }
            cur = cur.getSuperclass();
        }
        List result = new ArrayList();
        result.addAll(pub.values());
        result.addAll(decl.values());
        return result;
    }

    private static String allPublicMethodSignatures(Class cls) {
        TreeMap map = new TreeMap();
        Method[] ms = cls.getMethods();
        for (int i = 0; i < ms.length; i++) {
            Method m = ms[i];
            if (m.isBridge() || m.isSynthetic()) continue;
            map.put(signatureOf(m), m);
        }
        return joinSignatures(map.values());
    }

    private static String joinSignatures(java.util.Collection methods) {
        StringBuilder sb = new StringBuilder();
        Iterator it = methods.iterator();
        while (it.hasNext()) {
            if (sb.length() > 0) sb.append("; ");
            sb.append(signatureOf((Method) it.next()));
        }
        return sb.toString();
    }

    private static String signatureOf(Method m) {
        Class[] ps = m.getParameterTypes();
        StringBuilder sb = new StringBuilder();
        sb.append(m.getName()).append('(');
        for (int i = 0; i < ps.length; i++) {
            if (i > 0) sb.append(',');
            sb.append(typeName(ps[i]));
        }
        sb.append(')');
        return sb.toString();
    }

    private static String parameterCounts(List methods) {
        TreeMap counts = new TreeMap();
        for (int i = 0; i < methods.size(); i++) {
            Integer count = Integer.valueOf(((Method) methods.get(i)).getParameterTypes().length);
            counts.put(count, count);
        }
        StringBuilder sb = new StringBuilder();
        Iterator it = counts.keySet().iterator();
        while (it.hasNext()) {
            if (sb.length() > 0) sb.append(',');
            sb.append(String.valueOf(it.next()));
        }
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

    // ==================== Structured exceptions & formatting helpers ====================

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
            String stackTrunc = "0";
            try {
                byte[] tb = trace.getBytes("UTF-8");
                if (tb.length > MAX_STACK_BYTES) {
                    trace = truncateUtf8(trace, MAX_STACK_BYTES);
                    stackTrunc = "1";
                }
            } catch (Throwable ignored) {}
            out.put("stack_trace", trace);
            out.put("stack_truncated", stackTrunc);
        } catch (Throwable ignored) {}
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
        String name;
        String msg;
        try { name = t.getClass().getName(); } catch (Throwable x) { name = "java.lang.Throwable"; }
        try { msg = t.getMessage(); } catch (Throwable x) { msg = null; }
        StringBuilder sb = new StringBuilder();
        sb.append(name);
        if (msg != null && msg.length() > 0) sb.append(": ").append(msg);
        try {
            Throwable cause = t.getCause();
            int depth = 0;
            while (cause != null && cause != t && depth < 3) {
                sb.append(" (cause: ").append(cause.getClass().getName());
                String cm = null;
                try { cm = cause.getMessage(); } catch (Throwable ignored) {}
                if (cm != null && cm.length() > 0) sb.append(": ").append(cm);
                sb.append(")");
                Throwable next;
                try { next = cause.getCause(); } catch (Throwable ignored) { next = null; }
                if (next == cause) break;
                cause = next;
                depth++;
            }
        } catch (Throwable ignored) {}
        return sb.toString();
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
