import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileDescriptor;
import java.io.FileInputStream;
import java.io.InputStream;
import java.lang.reflect.Array;
import java.lang.reflect.Field;
import java.lang.reflect.InvocationTargetException;
import java.lang.reflect.Method;
import java.lang.reflect.Modifier;
import java.util.ArrayList;
import java.util.Hashtable;
import java.util.Iterator;
import java.util.List;
import java.util.Locale;
import java.util.Map;

/**
 * Official Command Execution Plugin (cmd.exec v1.0.0) for Java 5+ (bytecode 49.0).
 * Supports backends: process_builder, fork_and_exec, ffm, jna, auto.
 * Compiles to a SINGLE .class file with ZERO inner/anonymous classes and ZERO lambdas.
 */
public final class CmdExecPlugin implements Runnable {

    private static final int DEFAULT_TIMEOUT_MS = 10000;
    private static final int MAX_TIMEOUT_MS = 25000;
    private static final int MAX_STDOUT_BYTES = 256 * 1024;
    private static final int MAX_STDERR_BYTES = 128 * 1024;

    private InputStream src;
    private ByteArrayOutputStream dst;
    private int cap;
    private volatile boolean overflow;
    private volatile boolean closed;
    private boolean closeOnly;

    public CmdExecPlugin() {}

    private CmdExecPlugin(InputStream src, ByteArrayOutputStream dst, int cap) {
        this.src = src;
        this.dst = dst;
        this.cap = cap;
    }

    public void run() {
        if (closeOnly) {
            try { src.close(); } catch (Throwable ignored) {}
            return;
        }
        byte[] buf = new byte[4096];
        try {
            while (!closed) {
                int n = src.read(buf);
                if (n == -1) break;
                if (closed) break;
                synchronized (dst) {
                    int rem = cap - dst.size();
                    if (rem > 0) {
                        int w = n < rem ? n : rem;
                        dst.write(buf, 0, w);
                        if (w < n) overflow = true;
                    } else {
                        overflow = true;
                    }
                }
            }
        } catch (Throwable ignored) {}
    }

    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (ctx.length < 1 || !(ctx[0] instanceof String)) return false;
        String action = (String) ctx[0];
        if ("close".equals(action)) return true;
        if ("stream".equals(action) && ctx.length >= 4 && ctx[2] instanceof Map) return streamExec((Map) ctx[2], ctx[3]);
        if (!"exec".equals(action) || ctx.length < 3) return false;
        if (ctx[1] instanceof Map && ctx[2] instanceof Map) {
            Hashtable legacyArgs = flattenArgs((Map) ctx[1]);
            Hashtable legacyOut = new Hashtable();
            runExec(legacyArgs, legacyOut);
            for (Iterator it = legacyOut.entrySet().iterator(); it.hasNext();) {
                Map.Entry entry = (Map.Entry) it.next();
                ((Map) ctx[2]).put(String.valueOf(entry.getKey()), entry.getValue());
            }
            return true;
        }
        if (!(ctx[1] instanceof Hashtable) || !(ctx[2] instanceof Hashtable)) return false;
        runExec((Hashtable) ctx[1], (Hashtable) ctx[2]);
        return true;
    }

    private static Hashtable flattenArgs(Map args) {
        Hashtable out = new Hashtable();
        for (Iterator it = args.entrySet().iterator(); it.hasNext();) {
            Map.Entry entry = (Map.Entry) it.next();
            Object value = entry.getValue();
            if (value instanceof byte[]) out.put(entry.getKey(), value);
            else if (value != null) putStr(out, String.valueOf(entry.getKey()), String.valueOf(value));
        }
        return out;
    }

    private static boolean streamExec(Map args, Object sink) {
        try {
            Hashtable out = new Hashtable();
            runExec(flattenArgs(args), out);
            if (out.get("stdout") instanceof byte[]) {
                if (!sink.equals(new Object[]{"stdout", out.get("stdout")})) return false;
            }
            if (out.get("stderr") instanceof byte[]) {
                if (!sink.equals(new Object[]{"stderr", out.get("stderr")})) return false;
            }
            return sink.equals(new Object[]{"fin", out.get("exit_code")});
        } catch (Throwable t) { return false; }
    }

    private static String normalizeBackend(String raw) {
        String s = raw == null ? "auto" : raw.trim().toLowerCase(Locale.ENGLISH);
        if (s.length() == 0 || "auto".equals(s)) return "auto";
        if ("process_builder".equals(s) || "processbuilder".equals(s)) return "process_builder";
        if ("fork_and_exec".equals(s) || "forkandexec".equals(s)) return "fork_and_exec";
        if ("ffm".equals(s)) return "ffm";
        if ("jna".equals(s)) return "jna";
        return s;
    }

    private static void runExec(Hashtable args, Hashtable out) {
        long t0 = System.currentTimeMillis();
        String cmd = argStr(args, "cmd", "").trim();
        if (cmd.length() == 0) {
            setErr(out, "invalid_command", "command is required");
            return;
        }
        String cwdArg = argStr(args, "cwd", "").trim();
        String shell = argStr(args, "shell", "auto").trim().toLowerCase(Locale.ENGLISH);
        String reqBackend = normalizeBackend(argStr(args, "backend", "auto"));
        int timeoutMs = argInt(args, "timeout_ms", DEFAULT_TIMEOUT_MS);
        if (timeoutMs < 500) timeoutMs = 500;
        if (timeoutMs > MAX_TIMEOUT_MS) timeoutMs = MAX_TIMEOUT_MS;

        File cwdFile = resolveCwd(cwdArg);
        if (cwdFile == null || !cwdFile.exists() || !cwdFile.isDirectory()) {
            setErr(out, "invalid_cwd", "working directory does not exist: " + cwdArg);
            return;
        }
        String resolvedCwd = safeCanonical(cwdFile);

        if (isStandaloneCd(cmd)) {
            String target = extractCdTarget(cmd);
            File nextDir;
            if (target.length() == 0 || "~".equals(target)) {
                String home = System.getProperty("user.home", resolvedCwd);
                nextDir = new File(home);
            } else {
                File raw = new File(target);
                nextDir = raw.isAbsolute() ? raw : new File(cwdFile, target);
            }
            if (!nextDir.exists() || !nextDir.isDirectory()) {
                putStr(out, "ok", "1");
                putStr(out, "exit_code", "1");
                putStr(out, "stdout", "");
                putStr(out, "stderr", "cd: no such directory: " + target + "\n");
                putStr(out, "cwd", resolvedCwd);
                putStr(out, "backend", "builtin-cd");
                putStr(out, "duration_ms", String.valueOf(System.currentTimeMillis() - t0));
                putStr(out, "truncated", "0");
                return;
            }
            putStr(out, "ok", "1");
            putStr(out, "exit_code", "0");
            putStr(out, "stdout", "");
            putStr(out, "stderr", "");
            putStr(out, "cwd", safeCanonical(nextDir));
            putStr(out, "backend", "builtin-cd");
            putStr(out, "duration_ms", String.valueOf(System.currentTimeMillis() - t0));
            putStr(out, "truncated", "0");
            return;
        }

        boolean isWin = System.getProperty("os.name", "").toLowerCase(Locale.ENGLISH).indexOf("win") >= 0;
        List argv = buildCommand(cmd, shell, isWin);

        if (!"auto".equals(reqBackend) && !"process_builder".equals(reqBackend)
                && !"fork_and_exec".equals(reqBackend) && !"ffm".equals(reqBackend) && !"jna".equals(reqBackend)) {
            setErr(out, "invalid_backend", "unsupported cmd.exec backend: " + reqBackend);
            return;
        }

        if ("process_builder".equals(reqBackend)) {
            execWithProcessBuilder(argv, cwdFile, resolvedCwd, timeoutMs, isWin, t0, "", out);
            return;
        }
        if ("fork_and_exec".equals(reqBackend)) {
            execWithForkAndExec(argv, cwdFile, resolvedCwd, timeoutMs, isWin, t0, "", out);
            return;
        }
        if ("ffm".equals(reqBackend)) {
            execWithFfm(argv, cwdFile, resolvedCwd, timeoutMs, isWin, t0, "", out);
            return;
        }
        if ("jna".equals(reqBackend)) {
            execWithJna(argv, cwdFile, resolvedCwd, timeoutMs, isWin, t0, "", out);
            return;
        }

        // auto mode: process_builder -> fork_and_exec -> ffm -> jna
        StringBuffer reasons = new StringBuffer();
        Hashtable attempt = new Hashtable();
        execWithProcessBuilder(argv, cwdFile, resolvedCwd, timeoutMs, isWin, t0, "", attempt);
        if ("1".equals(argStr(attempt, "ok", "0")) || "exec_timeout".equals(argStr(attempt, "error_code", ""))) {
            out.putAll(attempt);
            return;
        }
        reasons.append("process_builder: ").append(argStr(attempt, "error_message", "failed"));

        attempt = new Hashtable();
        execWithForkAndExec(argv, cwdFile, resolvedCwd, timeoutMs, isWin, t0, reasons.toString(), attempt);
        if ("1".equals(argStr(attempt, "ok", "0")) || "exec_timeout".equals(argStr(attempt, "error_code", ""))) {
            out.putAll(attempt);
            return;
        }
        reasons.append("; fork_and_exec: ").append(argStr(attempt, "error_message", "failed"));

        attempt = new Hashtable();
        execWithFfm(argv, cwdFile, resolvedCwd, timeoutMs, isWin, t0, reasons.toString(), attempt);
        if ("1".equals(argStr(attempt, "ok", "0")) || "exec_timeout".equals(argStr(attempt, "error_code", ""))) {
            out.putAll(attempt);
            return;
        }
        reasons.append("; ffm: ").append(argStr(attempt, "error_message", "failed"));

        attempt = new Hashtable();
        execWithJna(argv, cwdFile, resolvedCwd, timeoutMs, isWin, t0, reasons.toString(), attempt);
        if ("1".equals(argStr(attempt, "ok", "0")) || "exec_timeout".equals(argStr(attempt, "error_code", ""))) {
            out.putAll(attempt);
            return;
        }
        reasons.append("; jna: ").append(argStr(attempt, "error_message", "failed"));
        setErr(out, "exec_failed", reasons.toString());
    }

    private static void execWithProcessBuilder(
            List argv, File cwdFile, String resolvedCwd, int timeoutMs,
            boolean isWin, long t0, String fallbackReason, Hashtable out) {
        Process proc = null;
        try {
            ProcessBuilder pb = new ProcessBuilder(argv);
            pb.directory(cwdFile);
            proc = pb.start();
            collectProcessResult(proc, resolvedCwd, "ProcessBuilder", fallbackReason, timeoutMs, isWin, t0, out);
        } catch (Throwable t) {
            if (proc != null && !isProcessExited(proc)) destroyProcess(proc);
            setErr(out, "exec_failed", t.getClass().getSimpleName() + ": " + String.valueOf(t.getMessage()));
        }
    }

    private static void collectProcessResult(
            Process proc, String resolvedCwd, String backendName, String fallbackReason,
            int timeoutMs, boolean isWin, long t0, Hashtable out) {
        InputStream inStd = null;
        InputStream inErr = null;
        try {
            try { proc.getOutputStream().close(); } catch (Throwable ignored) {}
            inStd = proc.getInputStream();
            inErr = proc.getErrorStream();
            ByteArrayOutputStream stdBuf = new ByteArrayOutputStream();
            ByteArrayOutputStream errBuf = new ByteArrayOutputStream();
            CmdExecPlugin pOut = new CmdExecPlugin(inStd, stdBuf, MAX_STDOUT_BYTES);
            CmdExecPlugin pErr = new CmdExecPlugin(inErr, errBuf, MAX_STDERR_BYTES);
            Thread tOut = startPump(pOut);
            Thread tErr = startPump(pErr);
            boolean timedOut = false;
            long deadline = t0 + timeoutMs;

            while (!isProcessExited(proc)) {
                if (System.currentTimeMillis() >= deadline) {
                    timedOut = true;
                    destroyProcess(proc);
                    waitProcessExit(proc, 200L);
                    break;
                }
                try {
                    Thread.sleep(15L);
                } catch (InterruptedException ie) {
                    Thread.currentThread().interrupt();
                    destroyProcess(proc);
                    waitProcessExit(proc, 200L);
                    break;
                }
            }

            long drainDeadline = System.currentTimeMillis() + (timedOut ? 100L : 200L);
            if (awaitReaders(tOut, tErr, drainDeadline)) {
                pOut.closed = true;
                pErr.closed = true;
                if (isWin) {
                    closeStreamAsync(inStd);
                    closeStreamAsync(inErr);
                } else {
                    closeQuietly(inStd);
                    closeQuietly(inErr);
                }
                joinReaders(tOut, tErr, 50L);
            } else {
                closeQuietly(inStd);
                closeQuietly(inErr);
            }

            byte[] stdBytes = snapshot(stdBuf);
            byte[] errBytes = snapshot(errBuf);
            boolean truncated = pOut.overflow || pErr.overflow
                    || stdBytes.length >= MAX_STDOUT_BYTES || errBytes.length >= MAX_STDERR_BYTES;
            if (timedOut) {
                putStr(out, "ok", "0");
                putStr(out, "error_code", "exec_timeout");
                putStr(out, "error_message", "command exceeded timeout (" + timeoutMs + " ms)");
                out.put("stdout", stdBytes);
                out.put("stderr", errBytes);
                putStr(out, "cwd", resolvedCwd);
                putStr(out, "backend", backendName);
                if (fallbackReason != null && fallbackReason.length() > 0) putStr(out, "fallback_reason", fallbackReason);
                putNativeCharset(out);
                putStr(out, "duration_ms", String.valueOf(System.currentTimeMillis() - t0));
                putStr(out, "truncated", truncated ? "1" : "0");
                return;
            }
            int code = proc.exitValue();
            putStr(out, "ok", "1");
            putStr(out, "exit_code", String.valueOf(code));
            out.put("stdout", stdBytes);
            out.put("stderr", errBytes);
            putStr(out, "cwd", resolvedCwd);
            putStr(out, "backend", backendName);
            if (fallbackReason != null && fallbackReason.length() > 0) putStr(out, "fallback_reason", fallbackReason);
            putNativeCharset(out);
            putStr(out, "duration_ms", String.valueOf(System.currentTimeMillis() - t0));
            putStr(out, "truncated", truncated ? "1" : "0");
        } catch (Throwable t) {
            if (proc != null && !isProcessExited(proc)) destroyProcess(proc);
            if (isWin) {
                if (inStd != null) closeStreamAsync(inStd);
                if (inErr != null) closeStreamAsync(inErr);
            } else {
                closeQuietly(inStd);
                closeQuietly(inErr);
            }
            setErr(out, "exec_failed", t.getClass().getSimpleName() + ": " + String.valueOf(t.getMessage()));
        }
    }

    // ==================== fork_and_exec Backend ====================

    private static void execWithForkAndExec(
            List argv, File cwdFile, String resolvedCwd, int timeoutMs,
            boolean isWin, long t0, String fallbackReason, Hashtable out) {
        if (isWin) {
            execWindowsProcessImpl(argv, cwdFile, resolvedCwd, timeoutMs, t0, fallbackReason, out);
            return;
        }
        try {
            Class procCls = null;
            try { procCls = Class.forName("java.lang.UNIXProcess"); } catch (Throwable ignored) {}
            if (procCls == null) procCls = Class.forName("java.lang.ProcessImpl");

            List nativeMethods = findMatchingNativeMethods(procCls,
                    new Class[]{Integer.TYPE, byte[].class, byte[].class, byte[].class, Integer.TYPE,
                            byte[].class, Integer.TYPE, byte[].class, int[].class, Boolean.TYPE},
                    Integer.TYPE, "forkAndExec");
            if (nativeMethods.isEmpty()) {
                setErr(out, "exec_failed", "no native forkAndExec method found on " + procCls.getName());
                return;
            }

            Object unsafe = getSunUnsafe();
            if (unsafe == null) {
                setErr(out, "cmd_backend_jpms_blocked", "sun.misc.Unsafe unavailable for allocateInstance");
                return;
            }
            Object procObj = unsafe.getClass().getMethod("allocateInstance", new Class[]{Class.class})
                    .invoke(unsafe, new Object[]{procCls});

            // Initialize internal lock / condition fields on JDK 11+ ProcessImpl
            initProcessImplSyncFields(procCls, procObj, unsafe);

            int mode = 1;
            try {
                Object lm = readFieldWithUnsafeFallback(procCls, null, "launchMechanism", unsafe);
                if (lm != null) {
                    int ord = ((Integer) lm.getClass().getMethod("ordinal", new Class[0]).invoke(lm, new Object[0])).intValue();
                    mode = ord + 1;
                }
            } catch (Throwable ignored) {}

            byte[] helperPath = null;
            try {
                Object hp = readFieldWithUnsafeFallback(procCls, null, "helperpath", unsafe);
                if (hp instanceof byte[]) helperPath = (byte[]) hp;
            } catch (Throwable ignored) {}

            byte[] prog = toCString((String) argv.get(0));
            ByteArrayOutputStream argBos = new ByteArrayOutputStream();
            for (int i = 1; i < argv.size(); i++) {
                argBos.write(toCString((String) argv.get(i)));
            }
            byte[] argBlock = argBos.toByteArray();
            int argc = argv.size() - 1;
            byte[] dir = toCString(resolvedCwd);
            int[] fds = new int[]{-1, -1, -1};

            int pid = -1;
            Throwable lastErr = null;
            for (int i = 0; i < nativeMethods.size(); i++) {
                Method m = (Method) nativeMethods.get(i);
                try {
                    Object res = invokePrivilegedMethod(m, procObj, new Object[]{
                        new Integer(mode), helperPath, prog, argBlock, new Integer(argc),
                        null, new Integer(0), dir, fds, Boolean.FALSE
                    }, unsafe);
                    pid = ((Integer) res).intValue();
                    lastErr = null;
                    break;
                } catch (InvocationTargetException ite) {
                    Throwable cause = ite.getCause() != null ? ite.getCause() : ite;
                    lastErr = cause;
                    if (!(cause instanceof UnsatisfiedLinkError)) break;
                } catch (UnsatisfiedLinkError ule) {
                    lastErr = ule;
                } catch (Throwable cause) {
                    lastErr = cause;
                    break;
                }
            }
            if (lastErr != null) {
                if (isJpmsBlocked(lastErr)) {
                    setErr(out, "cmd_backend_jpms_blocked", lastErr.getClass().getName() + ": " + String.valueOf(lastErr.getMessage()));
                } else {
                    setErr(out, "exec_failed", lastErr.getClass().getName() + ": " + String.valueOf(lastErr.getMessage()));
                }
                return;
            }

            setFieldWithUnsafeFallback(procCls, procObj, "pid", new Integer(pid), unsafe);
            try {
                Class phImplCls = Class.forName("java.lang.ProcessHandleImpl");
                Method getIntM = phImplCls.getDeclaredMethod("getInternal", new Class[]{Long.TYPE});
                Object ph = invokePrivilegedMethod(getIntM, null, new Object[]{new Long((long) pid)}, unsafe);
                setFieldWithUnsafeFallback(procCls, procObj, "processHandle", ph, unsafe);
            } catch (Throwable ignored) {}

            Method initStreamsM = null;
            boolean twoArgs = false;
            try {
                initStreamsM = procCls.getDeclaredMethod("initStreams", new Class[]{int[].class, Boolean.TYPE});
                twoArgs = true;
            } catch (Throwable ignored) {
                initStreamsM = procCls.getDeclaredMethod("initStreams", new Class[]{int[].class});
            }
            try {
                if (twoArgs) invokePrivilegedMethod(initStreamsM, procObj, new Object[]{fds, Boolean.FALSE}, unsafe);
                else invokePrivilegedMethod(initStreamsM, procObj, new Object[]{fds}, unsafe);
            } catch (Throwable t) {
                Throwable cause = (t instanceof InvocationTargetException && t.getCause() != null) ? t.getCause() : t;
                setErr(out, isJpmsBlocked(cause) ? "cmd_backend_jpms_blocked" : "exec_failed",
                        cause.getClass().getName() + ": " + String.valueOf(cause.getMessage()));
                return;
            }

            collectProcessResult((Process) procObj, resolvedCwd, "fork_and_exec", fallbackReason, timeoutMs, false, t0, out);
        } catch (Throwable t) {
            Throwable cause = (t instanceof InvocationTargetException && t.getCause() != null) ? t.getCause() : t;
            if (isJpmsBlocked(cause)) {
                setErr(out, "cmd_backend_jpms_blocked", cause.getClass().getName() + ": " + String.valueOf(cause.getMessage()));
            } else {
                setErr(out, "exec_failed", cause.getClass().getName() + ": " + String.valueOf(cause.getMessage()));
            }
        }
    }

    private static void execWindowsProcessImpl(
            List argv, File cwdFile, String resolvedCwd, int timeoutMs,
            long t0, String fallbackReason, Hashtable out) {
        try {
            Class procCls = Class.forName("java.lang.ProcessImpl");
            List nativeMethods = findMatchingNativeMethods(procCls,
                    new Class[]{String.class, String.class, String.class, long[].class, Boolean.TYPE},
                    Long.TYPE, "create");
            if (nativeMethods.isEmpty()) {
                setErr(out, "exec_failed", "no native ProcessImpl.create method found");
                return;
            }
            Object unsafe = getSunUnsafe();
            if (unsafe == null) {
                setErr(out, "cmd_backend_jpms_blocked", "sun.misc.Unsafe unavailable for allocateInstance");
                return;
            }
            String cmdLine = buildWinCommandLine(argv);
            long[] stdHandles = new long[]{-1L, -1L, -1L};
            long handle = -1L;
            Throwable lastErr = null;
            for (int i = 0; i < nativeMethods.size(); i++) {
                Method m = (Method) nativeMethods.get(i);
                try {
                    Object res = invokePrivilegedMethod(m, null, new Object[]{cmdLine, null, resolvedCwd, stdHandles, Boolean.FALSE}, unsafe);
                    handle = ((Long) res).longValue();
                    lastErr = null;
                    break;
                } catch (InvocationTargetException ite) {
                    Throwable cause = ite.getCause() != null ? ite.getCause() : ite;
                    lastErr = cause;
                    if (!(cause instanceof UnsatisfiedLinkError)) break;
                } catch (UnsatisfiedLinkError ule) {
                    lastErr = ule;
                } catch (Throwable cause) {
                    lastErr = cause;
                    break;
                }
            }
            if (lastErr != null) {
                setErr(out, isJpmsBlocked(lastErr) ? "cmd_backend_jpms_blocked" : "exec_failed",
                        lastErr.getClass().getName() + ": " + String.valueOf(lastErr.getMessage()));
                return;
            }
            Object procObj = unsafe.getClass().getMethod("allocateInstance", new Class[]{Class.class})
                    .invoke(unsafe, new Object[]{procCls});
            setFieldWithUnsafeFallback(procCls, procObj, "handle", new Long(handle), unsafe);
            Method newFdM = procCls.getDeclaredMethod("newFileDescriptor", new Class[]{Long.TYPE});
            FileDescriptor fdOut = stdHandles[1] != -1L ? (FileDescriptor) invokePrivilegedMethod(newFdM, null, new Object[]{new Long(stdHandles[1])}, unsafe) : null;
            FileDescriptor fdErr = stdHandles[2] != -1L ? (FileDescriptor) invokePrivilegedMethod(newFdM, null, new Object[]{new Long(stdHandles[2])}, unsafe) : null;
            closeWinHandleQuietly(procCls, stdHandles[0], unsafe);

            InputStream inStd = fdOut != null ? new FileInputStream(fdOut) : new java.io.ByteArrayInputStream(new byte[0]);
            InputStream inErr = fdErr != null ? new FileInputStream(fdErr) : new java.io.ByteArrayInputStream(new byte[0]);
            ByteArrayOutputStream stdBuf = new ByteArrayOutputStream();
            ByteArrayOutputStream errBuf = new ByteArrayOutputStream();
            CmdExecPlugin pOut = new CmdExecPlugin(inStd, stdBuf, MAX_STDOUT_BYTES);
            CmdExecPlugin pErr = new CmdExecPlugin(inErr, errBuf, MAX_STDERR_BYTES);
            Thread tOut = startPump(pOut);
            Thread tErr = startPump(pErr);

            Method waitM = procCls.getDeclaredMethod("waitForInterruptibly", new Class[]{Long.TYPE});
            Method exitM = procCls.getDeclaredMethod("getExitCodeProcess", new Class[]{Long.TYPE});
            Method termM = procCls.getDeclaredMethod("terminateProcess", new Class[]{Long.TYPE});

            boolean timedOut = false;
            long deadline = t0 + timeoutMs;
            int STILL_ACTIVE = 259;
            int exitCode = STILL_ACTIVE;
            while (true) {
                exitCode = ((Integer) invokePrivilegedMethod(exitM, null, new Object[]{new Long(handle)}, unsafe)).intValue();
                if (exitCode != STILL_ACTIVE) break;
                if (System.currentTimeMillis() >= deadline) {
                    timedOut = true;
                    try { invokePrivilegedMethod(termM, null, new Object[]{new Long(handle)}, unsafe); } catch (Throwable ignored) {}
                    break;
                }
                Thread.sleep(15L);
            }
            if (!timedOut) {
                try { invokePrivilegedMethod(waitM, null, new Object[]{new Long(handle)}, unsafe); } catch (Throwable ignored) {}
                exitCode = ((Integer) invokePrivilegedMethod(exitM, null, new Object[]{new Long(handle)}, unsafe)).intValue();
            }
            long drainDeadline = System.currentTimeMillis() + 200L;
            if (awaitReaders(tOut, tErr, drainDeadline)) {
                pOut.closed = true;
                pErr.closed = true;
                closeStreamAsync(inStd);
                closeStreamAsync(inErr);
                joinReaders(tOut, tErr, 50L);
            } else {
                closeQuietly(inStd);
                closeQuietly(inErr);
            }
            closeWinHandleQuietly(procCls, handle, unsafe);

            byte[] stdBytes = snapshot(stdBuf);
            byte[] errBytes = snapshot(errBuf);
            boolean truncated = pOut.overflow || pErr.overflow
                    || stdBytes.length >= MAX_STDOUT_BYTES || errBytes.length >= MAX_STDERR_BYTES;
            if (timedOut) {
                putStr(out, "ok", "0");
                putStr(out, "error_code", "exec_timeout");
                putStr(out, "error_message", "command exceeded timeout (" + timeoutMs + " ms)");
            } else {
                putStr(out, "ok", "1");
                putStr(out, "exit_code", String.valueOf(exitCode));
            }
            out.put("stdout", stdBytes);
            out.put("stderr", errBytes);
            putStr(out, "cwd", resolvedCwd);
            putStr(out, "backend", "fork_and_exec");
            if (fallbackReason != null && fallbackReason.length() > 0) putStr(out, "fallback_reason", fallbackReason);
            putNativeCharset(out);
            putStr(out, "duration_ms", String.valueOf(System.currentTimeMillis() - t0));
            putStr(out, "truncated", truncated ? "1" : "0");
        } catch (Throwable t) {
            Throwable cause = (t instanceof InvocationTargetException && t.getCause() != null) ? t.getCause() : t;
            setErr(out, isJpmsBlocked(cause) ? "cmd_backend_jpms_blocked" : "exec_failed",
                    cause.getClass().getName() + ": " + String.valueOf(cause.getMessage()));
        }
    }

    private static void closeWinHandleQuietly(Class procCls, long handle, Object unsafe) {
        if (handle == -1L || handle == 0L) return;
        try {
            Method cm = procCls.getDeclaredMethod("closeHandle", new Class[]{Long.TYPE});
            invokePrivilegedMethod(cm, null, new Object[]{new Long(handle)}, unsafe);
        } catch (Throwable ignored) {}
    }

    private static String buildWinCommandLine(List argv) {
        StringBuffer sb = new StringBuffer();
        for (int i = 0; i < argv.size(); i++) {
            if (i > 0) sb.append(' ');
            String arg = String.valueOf(argv.get(i));
            boolean needsQuote = arg.length() == 0 || arg.indexOf(' ') >= 0 || arg.indexOf('\t') >= 0 || arg.indexOf('"') >= 0;
            if (!needsQuote) {
                sb.append(arg);
            } else {
                sb.append('"');
                for (int j = 0; j < arg.length(); j++) {
                    char c = arg.charAt(j);
                    if (c == '"') sb.append("\\\"");
                    else sb.append(c);
                }
                sb.append('"');
            }
        }
        return sb.toString();
    }

    private static List findMatchingNativeMethods(Class cls, Class[] wantParams, Class wantRet, String preferredName) {
        List prefixed = new ArrayList();
        List exact = new ArrayList();
        Method[] methods = cls.getDeclaredMethods();
        for (int i = 0; i < methods.length; i++) {
            Method m = methods[i];
            if (!Modifier.isNative(m.getModifiers())) continue;
            if (wantRet != null && !wantRet.equals(m.getReturnType())) continue;
            Class[] pt = m.getParameterTypes();
            if (pt.length != wantParams.length) continue;
            boolean ok = true;
            for (int j = 0; j < pt.length; j++) {
                if (!pt[j].equals(wantParams[j])) {
                    ok = false;
                    break;
                }
            }
            if (!ok) continue;
            if (preferredName.equals(m.getName())) exact.add(m);
            else prefixed.add(m);
        }
        // Try exact native method first, then RASP-prefixed native methods (e.g. $$RASP$$forkAndExec)
        List out = new ArrayList(exact.size() + prefixed.size());
        out.addAll(exact);
        out.addAll(prefixed);
        return out;
    }

    private static void initProcessImplSyncFields(Class procCls, Object procObj, Object unsafe) {
        try {
            Class lockCls = Class.forName("java.util.concurrent.locks.ReentrantLock");
            Object lockObj = lockCls.newInstance();
            if (setFieldWithUnsafeFallback(procCls, procObj, "lock", lockObj, unsafe)) {
                Object condObj = lockCls.getMethod("newCondition", new Class[0]).invoke(lockObj, new Object[0]);
                setFieldWithUnsafeFallback(procCls, procObj, "condition", condObj, unsafe);
            }
        } catch (Throwable ignored) {}
    }

    private static Object getSunUnsafe() {
        try {
            Class uc = Class.forName("sun.misc.Unsafe");
            Field f = uc.getDeclaredField("theUnsafe");
            f.setAccessible(true);
            return f.get(null);
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static Object invokePrivilegedMethod(Method m, Object target, Object[] args, Object unsafe) throws Throwable {
        try {
            m.setAccessible(true);
            return m.invoke(target, args);
        } catch (InvocationTargetException ite) {
            throw ite;
        } catch (Throwable blocked) {
            if (unsafe == null) throw blocked;
            try {
                Class aoCls = Class.forName("java.lang.reflect.AccessibleObject");
                Field ov = aoCls.getDeclaredField("override");
                long off = ((Long) unsafe.getClass().getMethod("objectFieldOffset", new Class[]{Field.class})
                        .invoke(unsafe, new Object[]{ov})).longValue();
                unsafe.getClass().getMethod("putBoolean", new Class[]{Object.class, Long.TYPE, Boolean.TYPE})
                        .invoke(unsafe, new Object[]{m, new Long(off), Boolean.TRUE});
                return m.invoke(target, args);
            } catch (Throwable ignored) {}

            Class lkpCls = Class.forName("java.lang.invoke.MethodHandles$Lookup");
            Field implF = lkpCls.getDeclaredField("IMPL_LOOKUP");
            Object base = unsafe.getClass().getMethod("staticFieldBase", new Class[]{Field.class}).invoke(unsafe, new Object[]{implF});
            long off = ((Long) unsafe.getClass().getMethod("staticFieldOffset", new Class[]{Field.class}).invoke(unsafe, new Object[]{implF})).longValue();
            Object implLkp = unsafe.getClass().getMethod("getObject", new Class[]{Object.class, Long.TYPE}).invoke(unsafe, new Object[]{base, new Long(off)});
            Object mh = lkpCls.getMethod("unreflect", new Class[]{Method.class}).invoke(implLkp, new Object[]{m});
            Class mhCls = Class.forName("java.lang.invoke.MethodHandle");
            Method invM = mhCls.getMethod("invokeWithArguments", new Class[]{Object[].class});
            if (Modifier.isStatic(m.getModifiers())) {
                return invM.invoke(mh, new Object[]{args});
            }
            int alen = args == null ? 0 : args.length;
            Object[] fullArgs = new Object[1 + alen];
            fullArgs[0] = target;
            if (alen > 0) System.arraycopy(args, 0, fullArgs, 1, alen);
            return invM.invoke(mh, new Object[]{fullArgs});
        }
    }

    private static Object readFieldWithUnsafeFallback(Class cls, Object target, String fieldName, Object unsafe) throws Exception {
        Field f = cls.getDeclaredField(fieldName);
        try {
            f.setAccessible(true);
            return f.get(target);
        } catch (Throwable t) {
            if (unsafe == null) throw new IllegalAccessException("cannot access " + fieldName);
            if (target == null) {
                Object base = unsafe.getClass().getMethod("staticFieldBase", new Class[]{Field.class}).invoke(unsafe, new Object[]{f});
                long off = ((Long) unsafe.getClass().getMethod("staticFieldOffset", new Class[]{Field.class}).invoke(unsafe, new Object[]{f})).longValue();
                return unsafe.getClass().getMethod("getObject", new Class[]{Object.class, Long.TYPE}).invoke(unsafe, new Object[]{base, new Long(off)});
            }
            long off = ((Long) unsafe.getClass().getMethod("objectFieldOffset", new Class[]{Field.class}).invoke(unsafe, new Object[]{f})).longValue();
            return unsafe.getClass().getMethod("getObject", new Class[]{Object.class, Long.TYPE}).invoke(unsafe, new Object[]{target, new Long(off)});
        }
    }

    private static boolean setFieldWithUnsafeFallback(Class cls, Object target, String fieldName, Object val, Object unsafe) {
        try {
            Field f = cls.getDeclaredField(fieldName);
            try {
                f.setAccessible(true);
                f.set(target, val);
                return true;
            } catch (Throwable ignored) {
                if (unsafe == null) return false;
                long off = ((Long) unsafe.getClass().getMethod("objectFieldOffset", new Class[]{Field.class})
                        .invoke(unsafe, new Object[]{f})).longValue();
                if (f.getType().equals(Integer.TYPE)) {
                    unsafe.getClass().getMethod("putInt", new Class[]{Object.class, Long.TYPE, Integer.TYPE})
                            .invoke(unsafe, new Object[]{target, new Long(off), val});
                } else if (f.getType().equals(Long.TYPE)) {
                    unsafe.getClass().getMethod("putLong", new Class[]{Object.class, Long.TYPE, Long.TYPE})
                            .invoke(unsafe, new Object[]{target, new Long(off), val});
                } else {
                    unsafe.getClass().getMethod("putObject", new Class[]{Object.class, Long.TYPE, Object.class})
                            .invoke(unsafe, new Object[]{target, new Long(off), val});
                }
                return true;
            }
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static boolean isJpmsBlocked(Throwable t) {
        if (t == null) return false;
        String n = t.getClass().getName();
        return "java.lang.reflect.InaccessibleObjectException".equals(n) || "java.lang.IllegalAccessException".equals(n);
    }

    // ==================== FFM Backend (JDK 22+) ====================

    private static void execWithFfm(
            List argv, File cwdFile, String resolvedCwd, int timeoutMs,
            boolean isWin, long t0, String fallbackReason, Hashtable out) {
        String spec = System.getProperty("java.specification.version", "");
        if (spec.startsWith("1.")) spec = spec.substring(2);
        int dot = spec.indexOf('.');
        if (dot > 0) spec = spec.substring(0, dot);
        int specMajor = 8;
        try { specMajor = Integer.parseInt(spec.trim()); } catch (Throwable ignored) {}
        if (specMajor < 22) {
            setErr(out, "cmd_backend_ffm_unavailable", "FFM backend requires JDK 22+ (detected " + specMajor + ")");
            return;
        }
        if (isWin) {
            setErr(out, "cmd_backend_ffm_unavailable", "FFM Windows CreateProcessW not yet implemented; use process_builder or fork_and_exec");
            return;
        }
        Object arena = null;
        int outReadFd = -1;
        int errReadFd = -1;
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

            Object linker = linkerCls.getMethod("nativeLinker", new Class[0]).invoke(null, new Object[0]);
            Object defLookup = linkerCls.getMethod("defaultLookup", new Class[0]).invoke(linker, new Object[0]);
            Method findM = slCls.getMethod("find", new Class[]{String.class});
            Method isPres = optOptCls.getMethod("isPresent", new Class[0]);
            Method getM = optOptCls.getMethod("get", new Class[0]);
            Object emptyOpts = Array.newInstance(optCls, 0);
            Method downcallM = linkerCls.getMethod("downcallHandle", new Class[]{msCls, fdCls, emptyOpts.getClass()});
            Method invokeM = mhCls.getMethod("invokeWithArguments", new Class[]{Object[].class});

            Object ptrL = vlCls.getField("ADDRESS").get(null);
            Object i32L = vlCls.getField("JAVA_INT").get(null);
            Object i64L = vlCls.getField("JAVA_LONG").get(null);
            Class ofIntCls = Class.forName("java.lang.foreign.ValueLayout$OfInt");
            Class ofPtrCls = Class.forName("java.lang.foreign.AddressLayout");
            Class ofByteCls = Class.forName("java.lang.foreign.ValueLayout$OfByte");
            Object byteL = vlCls.getField("JAVA_BYTE").get(null);
            Object nullSeg = msCls.getField("NULL").get(null);

            arena = arenaCls.getMethod("ofConfined", new Class[0]).invoke(null, new Object[0]);
            Method allocSegM = arenaCls.getMethod("allocate", new Class[]{Long.TYPE, Long.TYPE});
            Method allocStrM = allocCls.getMethod("allocateFrom", new Class[]{String.class});

            Object pipeMh = ffmDowncall(defLookup, findM, isPres, getM, linker, downcallM, fdCls, mlCls, emptyOpts, "pipe", i32L, new Object[]{ptrL});
            Object closeMh = ffmDowncall(defLookup, findM, isPres, getM, linker, downcallM, fdCls, mlCls, emptyOpts, "close", i32L, new Object[]{i32L});
            Object pollMh = ffmDowncall(defLookup, findM, isPres, getM, linker, downcallM, fdCls, mlCls, emptyOpts, "poll", i32L, new Object[]{ptrL, i64L, i32L});
            Object fvaOpt = optCls.getMethod("firstVariadicArg", new Class[]{Integer.TYPE}).invoke(null, new Object[]{new Integer(2)});
            Object fcntlOpts = Array.newInstance(optCls, 1);
            Array.set(fcntlOpts, 0, fvaOpt);
            Object fcntlMh = ffmDowncall(defLookup, findM, isPres, getM, linker, downcallM, fdCls, mlCls, fcntlOpts, "fcntl", i32L, new Object[]{i32L, i32L, i32L});

            Object ccsOpt = optCls.getMethod("captureCallState", new Class[]{String[].class}).invoke(null, new Object[]{new String[]{"errno"}});
            Object readOpts = Array.newInstance(optCls, 1);
            Array.set(readOpts, 0, ccsOpt);
            Object readMh = ffmDowncall(defLookup, findM, isPres, getM, linker, downcallM, fdCls, mlCls, readOpts, "read", i64L, new Object[]{i32L, ptrL, i64L});
            Object capLayout = optCls.getMethod("captureStateLayout", new Class[0]).invoke(null, new Object[0]);
            Object capSeg = arenaCls.getMethod("allocate", new Class[]{mlCls}).invoke(arena, new Object[]{capLayout});
            Class peCls = Class.forName("java.lang.foreign.MemoryLayout$PathElement");
            Object pe = peCls.getMethod("groupElement", new Class[]{String.class}).invoke(null, new Object[]{"errno"});
            Object peArr = Array.newInstance(peCls, 1);
            Array.set(peArr, 0, pe);
            long errnoOff = ((Long) mlCls.getMethod("byteOffset", new Class[]{peArr.getClass()}).invoke(capLayout, new Object[]{peArr})).longValue();

            Object faInitMh = ffmDowncall(defLookup, findM, isPres, getM, linker, downcallM, fdCls, mlCls, emptyOpts, "posix_spawn_file_actions_init", i32L, new Object[]{ptrL});
            Object faDup2Mh = ffmDowncall(defLookup, findM, isPres, getM, linker, downcallM, fdCls, mlCls, emptyOpts, "posix_spawn_file_actions_adddup2", i32L, new Object[]{ptrL, i32L, i32L});
            Object faCloseMh = ffmDowncall(defLookup, findM, isPres, getM, linker, downcallM, fdCls, mlCls, emptyOpts, "posix_spawn_file_actions_addclose", i32L, new Object[]{ptrL, i32L});
            Object faDestroyMh = ffmDowncall(defLookup, findM, isPres, getM, linker, downcallM, fdCls, mlCls, emptyOpts, "posix_spawn_file_actions_destroy", i32L, new Object[]{ptrL});
            Object spawnMh = ffmDowncall(defLookup, findM, isPres, getM, linker, downcallM, fdCls, mlCls, emptyOpts, "posix_spawnp", i32L, new Object[]{ptrL, ptrL, ptrL, ptrL, ptrL, ptrL});
            Object waitpidMh = ffmDowncall(defLookup, findM, isPres, getM, linker, downcallM, fdCls, mlCls, emptyOpts, "waitpid", i32L, new Object[]{i32L, ptrL, i32L});
            Object killMh = ffmDowncall(defLookup, findM, isPres, getM, linker, downcallM, fdCls, mlCls, emptyOpts, "kill", i32L, new Object[]{i32L, i32L});

            Object faChdirMh = null;
            try {
                faChdirMh = ffmDowncall(defLookup, findM, isPres, getM, linker, downcallM, fdCls, mlCls, emptyOpts, "posix_spawn_file_actions_addchdir_np", i32L, new Object[]{ptrL, ptrL});
            } catch (Throwable ignored) {}

            // If addchdir_np is unavailable and shell script has no chdir, wrap via cd '<cwd>' && ...
            List effArgv = argv;
            if (faChdirMh == null && resolvedCwd.length() > 0 && argv.size() >= 3 && "-c".equals(argv.get(1))) {
                effArgv = new ArrayList(argv);
                String origCmd = String.valueOf(argv.get(2));
                effArgv.set(2, "cd " + shellSingleQuote(resolvedCwd) + " && " + origCmd);
            }

            Object outPipeSeg = allocSegM.invoke(arena, new Object[]{new Long(8L), new Long(4L)});
            Object errPipeSeg = allocSegM.invoke(arena, new Object[]{new Long(8L), new Long(4L)});
            if (((Integer) invokeM.invoke(pipeMh, new Object[]{new Object[]{outPipeSeg}})).intValue() != 0
                    || ((Integer) invokeM.invoke(pipeMh, new Object[]{new Object[]{errPipeSeg}})).intValue() != 0) {
                setErr(out, "exec_failed", "FFM pipe() failed");
                return;
            }
            Method getIntM = msCls.getMethod("get", new Class[]{ofIntCls, Long.TYPE});
            outReadFd = ((Integer) getIntM.invoke(outPipeSeg, new Object[]{i32L, new Long(0L)})).intValue();
            int outWriteFd = ((Integer) getIntM.invoke(outPipeSeg, new Object[]{i32L, new Long(4L)})).intValue();
            errReadFd = ((Integer) getIntM.invoke(errPipeSeg, new Object[]{i32L, new Long(0L)})).intValue();
            int errWriteFd = ((Integer) getIntM.invoke(errPipeSeg, new Object[]{i32L, new Long(4L)})).intValue();

            Object faSeg = allocSegM.invoke(arena, new Object[]{new Long(256L), new Long(8L)});
            invokeM.invoke(faInitMh, new Object[]{new Object[]{faSeg}});
            boolean faInited = true;
            try {
                invokeM.invoke(faDup2Mh, new Object[]{new Object[]{faSeg, new Integer(outWriteFd), new Integer(1)}});
                invokeM.invoke(faDup2Mh, new Object[]{new Object[]{faSeg, new Integer(errWriteFd), new Integer(2)}});
                invokeM.invoke(faCloseMh, new Object[]{new Object[]{faSeg, new Integer(outReadFd)}});
                invokeM.invoke(faCloseMh, new Object[]{new Object[]{faSeg, new Integer(outWriteFd)}});
                invokeM.invoke(faCloseMh, new Object[]{new Object[]{faSeg, new Integer(errReadFd)}});
                invokeM.invoke(faCloseMh, new Object[]{new Object[]{faSeg, new Integer(errWriteFd)}});
                if (faChdirMh != null && resolvedCwd.length() > 0) {
                    Object cwdSeg = allocStrM.invoke(arena, new Object[]{resolvedCwd});
                    invokeM.invoke(faChdirMh, new Object[]{new Object[]{faSeg, cwdSeg}});
                }

                long ptrSize = ((Long) mlCls.getMethod("byteSize", new Class[0]).invoke(ptrL, new Object[0])).longValue();
                Object argvArrSeg = allocSegM.invoke(arena, new Object[]{new Long((long) (effArgv.size() + 1) * ptrSize), new Long(ptrSize)});
                Method setPtrM = msCls.getMethod("set", new Class[]{ofPtrCls, Long.TYPE, msCls});
                for (int i = 0; i < effArgv.size(); i++) {
                    Object argStrSeg = allocStrM.invoke(arena, new Object[]{String.valueOf(effArgv.get(i))});
                    setPtrM.invoke(argvArrSeg, new Object[]{ptrL, new Long((long) i * ptrSize), argStrSeg});
                }
                setPtrM.invoke(argvArrSeg, new Object[]{ptrL, new Long((long) effArgv.size() * ptrSize), nullSeg});

                Object envpSeg = nullSeg;
                try {
                    Object envOpt = findM.invoke(defLookup, new Object[]{"environ"});
                    if (Boolean.TRUE.equals(isPres.invoke(envOpt, new Object[0]))) {
                        Object envSym = getM.invoke(envOpt, new Object[0]);
                        Object envRe = msCls.getMethod("reinterpret", new Class[]{Long.TYPE}).invoke(envSym, new Object[]{new Long(ptrSize)});
                        envpSeg = msCls.getMethod("get", new Class[]{ofPtrCls, Long.TYPE}).invoke(envRe, new Object[]{ptrL, new Long(0L)});
                    }
                } catch (Throwable ignored) {}

                Object pidSeg = allocSegM.invoke(arena, new Object[]{new Long(4L), new Long(4L)});
                Object progSeg = allocStrM.invoke(arena, new Object[]{String.valueOf(effArgv.get(0))});
                int spawnRc = ((Integer) invokeM.invoke(spawnMh, new Object[]{
                    new Object[]{pidSeg, progSeg, faSeg, nullSeg, argvArrSeg, envpSeg}
                })).intValue();
                invokeM.invoke(closeMh, new Object[]{new Object[]{new Integer(outWriteFd)}});
                invokeM.invoke(closeMh, new Object[]{new Object[]{new Integer(errWriteFd)}});
                outWriteFd = -1;
                errWriteFd = -1;

                if (spawnRc != 0) {
                    setErr(out, "exec_failed", "posix_spawnp failed with errno=" + spawnRc);
                    return;
                }
                int pid = ((Integer) getIntM.invoke(pidSeg, new Object[]{i32L, new Long(0L)})).intValue();

                boolean isMac = System.getProperty("os.name", "").toLowerCase(Locale.ENGLISH).indexOf("mac") >= 0;
                int oNonblock = isMac ? 0x0004 : 0x0800;
                int eagainCode = isMac ? 35 : 11;
                setFfmNonBlocking(outReadFd, oNonblock, fcntlMh, invokeM);
                setFfmNonBlocking(errReadFd, oNonblock, fcntlMh, invokeM);

                ByteArrayOutputStream stdBuf = new ByteArrayOutputStream();
                ByteArrayOutputStream errBuf = new ByteArrayOutputStream();
                boolean[] trunc = new boolean[]{false};
                Object readBufSeg = allocSegM.invoke(arena, new Object[]{new Long(4096L), new Long(8L)});
                Object statusSeg = allocSegM.invoke(arena, new Object[]{new Long(4L), new Long(4L)});
                Object pollSeg = allocSegM.invoke(arena, new Object[]{new Long(16L), new Long(4L)});
                Object i16L = vlCls.getField("JAVA_SHORT").get(null);
                Class ofShortCls = Class.forName("java.lang.foreign.ValueLayout$OfShort");
                Method setIntM = msCls.getMethod("set", new Class[]{ofIntCls, Long.TYPE, Integer.TYPE});
                Method setShortM = msCls.getMethod("set", new Class[]{ofShortCls, Long.TYPE, Short.TYPE});
                Method getShortM = msCls.getMethod("get", new Class[]{ofShortCls, Long.TYPE});
                Method toArrayM = msCls.getMethod("toArray", new Class[]{ofByteCls});
                Method sliceM = msCls.getMethod("asSlice", new Class[]{Long.TYPE, Long.TYPE});

                boolean outEof = false;
                boolean errEof = false;
                boolean exited = false;
                boolean timedOut = false;
                long deadline = t0 + timeoutMs;
                int statusVal = 0;

                while (!exited || !outEof || !errEof) {
                    if (!outEof || !errEof) {
                        setIntM.invoke(pollSeg, new Object[]{i32L, new Long(0L), new Integer(outEof ? -1 : outReadFd)});
                        setShortM.invoke(pollSeg, new Object[]{i16L, new Long(4L), new Short((short) 1)});
                        setShortM.invoke(pollSeg, new Object[]{i16L, new Long(6L), new Short((short) 0)});
                        setIntM.invoke(pollSeg, new Object[]{i32L, new Long(8L), new Integer(errEof ? -1 : errReadFd)});
                        setShortM.invoke(pollSeg, new Object[]{i16L, new Long(12L), new Short((short) 1)});
                        setShortM.invoke(pollSeg, new Object[]{i16L, new Long(14L), new Short((short) 0)});
                        int pr = ((Integer) invokeM.invoke(pollMh, new Object[]{new Object[]{pollSeg, new Long(2L), new Integer(exited ? 0 : 10)}})).intValue();
                        if (pr > 0 || exited) {
                            short rev0 = ((Short) getShortM.invoke(pollSeg, new Object[]{i16L, new Long(6L)})).shortValue();
                            short rev1 = ((Short) getShortM.invoke(pollSeg, new Object[]{i16L, new Long(14L)})).shortValue();
                            if (!outEof && (exited || (rev0 & 0x19) != 0)) {
                                outEof = drainFfmFdNonBlock(outReadFd, stdBuf, MAX_STDOUT_BYTES, trunc, readBufSeg, readMh, capSeg, getIntM, i32L, errnoOff, eagainCode, invokeM, sliceM, toArrayM, byteL);
                            }
                            if (!errEof && (exited || (rev1 & 0x19) != 0)) {
                                errEof = drainFfmFdNonBlock(errReadFd, errBuf, MAX_STDERR_BYTES, trunc, readBufSeg, readMh, capSeg, getIntM, i32L, errnoOff, eagainCode, invokeM, sliceM, toArrayM, byteL);
                            }
                        }
                    }
                    if (!exited) {
                        int w = ((Integer) invokeM.invoke(waitpidMh, new Object[]{new Object[]{new Integer(pid), statusSeg, new Integer(1 /* WNOHANG */)}})).intValue();
                        if (w == pid || w < 0) {
                            exited = true;
                            statusVal = ((Integer) getIntM.invoke(statusSeg, new Object[]{i32L, new Long(0L)})).intValue();
                            if (!outEof) outEof = drainFfmFdNonBlock(outReadFd, stdBuf, MAX_STDOUT_BYTES, trunc, readBufSeg, readMh, capSeg, getIntM, i32L, errnoOff, eagainCode, invokeM, sliceM, toArrayM, byteL);
                            if (!errEof) errEof = drainFfmFdNonBlock(errReadFd, errBuf, MAX_STDERR_BYTES, trunc, readBufSeg, readMh, capSeg, getIntM, i32L, errnoOff, eagainCode, invokeM, sliceM, toArrayM, byteL);
                        } else if (System.currentTimeMillis() >= deadline) {
                            timedOut = true;
                            invokeM.invoke(killMh, new Object[]{new Object[]{new Integer(pid), new Integer(9)}});
                            invokeM.invoke(waitpidMh, new Object[]{new Object[]{new Integer(pid), statusSeg, new Integer(0)}});
                            statusVal = ((Integer) getIntM.invoke(statusSeg, new Object[]{i32L, new Long(0L)})).intValue();
                            if (!outEof) drainFfmFdNonBlock(outReadFd, stdBuf, MAX_STDOUT_BYTES, trunc, readBufSeg, readMh, capSeg, getIntM, i32L, errnoOff, eagainCode, invokeM, sliceM, toArrayM, byteL);
                            if (!errEof) drainFfmFdNonBlock(errReadFd, errBuf, MAX_STDERR_BYTES, trunc, readBufSeg, readMh, capSeg, getIntM, i32L, errnoOff, eagainCode, invokeM, sliceM, toArrayM, byteL);
                            break;
                        }
                    }
                }

                int exitCode = decodeWaitStatus(statusVal);
                byte[] stdBytes = stdBuf.toByteArray();
                byte[] errBytes = errBuf.toByteArray();
                if (timedOut) {
                    putStr(out, "ok", "0");
                    putStr(out, "error_code", "exec_timeout");
                    putStr(out, "error_message", "command exceeded timeout (" + timeoutMs + " ms)");
                } else {
                    putStr(out, "ok", "1");
                    putStr(out, "exit_code", String.valueOf(exitCode));
                }
                out.put("stdout", stdBytes);
                out.put("stderr", errBytes);
                putStr(out, "cwd", resolvedCwd);
                putStr(out, "backend", "ffm");
                if (fallbackReason != null && fallbackReason.length() > 0) putStr(out, "fallback_reason", fallbackReason);
                putNativeCharset(out);
                putStr(out, "duration_ms", String.valueOf(System.currentTimeMillis() - t0));
                putStr(out, "truncated", trunc[0] ? "1" : "0");
            } finally {
                if (outWriteFd >= 0) try { invokeM.invoke(closeMh, new Object[]{new Object[]{new Integer(outWriteFd)}}); } catch (Throwable ignored) {}
                if (errWriteFd >= 0) try { invokeM.invoke(closeMh, new Object[]{new Object[]{new Integer(errWriteFd)}}); } catch (Throwable ignored) {}
                if (outReadFd >= 0) try { invokeM.invoke(closeMh, new Object[]{new Object[]{new Integer(outReadFd)}}); } catch (Throwable ignored) {}
                if (errReadFd >= 0) try { invokeM.invoke(closeMh, new Object[]{new Object[]{new Integer(errReadFd)}}); } catch (Throwable ignored) {}
                if (faInited) try { invokeM.invoke(faDestroyMh, new Object[]{new Object[]{faSeg}}); } catch (Throwable ignored) {}
            }
        } catch (Throwable t) {
            Throwable cause = (t instanceof InvocationTargetException && t.getCause() != null) ? t.getCause() : t;
            String cname = cause.getClass().getName();
            if ("java.lang.IllegalCallerException".equals(cname)) {
                setErr(out, "cmd_backend_ffm_unavailable", "FFM native access denied (missing --enable-native-access=ALL-UNNAMED)");
            } else {
                setErr(out, "exec_failed", cname + ": " + String.valueOf(cause.getMessage()));
            }
        } finally {
            if (arena != null) {
                try { Class.forName("java.lang.foreign.Arena").getMethod("close", new Class[0]).invoke(arena, new Object[0]); } catch (Throwable ignored) {}
            }
        }
    }

    private static Object ffmDowncall(
            Object defLookup, Method findM, Method isPres, Method getM,
            Object linker, Method downcallM, Class fdCls, Class mlCls, Object emptyOpts,
            String sym, Object retL, Object[] argLayouts) throws Exception {
        Object opt = findM.invoke(defLookup, new Object[]{sym});
        if (!Boolean.TRUE.equals(isPres.invoke(opt, new Object[0]))) {
            throw new NoSuchMethodException("FFM symbol not found: " + sym);
        }
        Object arr = Array.newInstance(mlCls, argLayouts.length);
        for (int i = 0; i < argLayouts.length; i++) Array.set(arr, i, argLayouts[i]);
        Object desc = fdCls.getMethod("of", new Class[]{mlCls, arr.getClass()}).invoke(null, new Object[]{retL, arr});
        return downcallM.invoke(linker, new Object[]{getM.invoke(opt, new Object[0]), desc, emptyOpts});
    }

    private static void setFfmNonBlocking(int fd, int oNonblock, Object fcntlMh, Method invokeM) {
        if (fd < 0) return;
        try {
            int fl = ((Integer) invokeM.invoke(fcntlMh, new Object[]{new Object[]{new Integer(fd), new Integer(3), new Integer(0)}})).intValue();
            if (fl >= 0) {
                invokeM.invoke(fcntlMh, new Object[]{new Object[]{new Integer(fd), new Integer(4), new Integer(fl | oNonblock)}});
            }
        } catch (Throwable ignored) {}
    }

    private static boolean drainFfmFdNonBlock(
            int fd, ByteArrayOutputStream dst, int cap, boolean[] trunc,
            Object readBufSeg, Object readMh, Object capSeg, Method getIntM, Object i32L, long errnoOff, int eagainCode,
            Method invokeM, Method sliceM, Method toArrayM, Object byteL) throws Exception {
        while (true) {
            long n = ((Long) invokeM.invoke(readMh, new Object[]{new Object[]{capSeg, new Integer(fd), readBufSeg, new Long(4096L)}})).longValue();
            if (n == 0L) return true;
            if (n < 0L) {
                int err = ((Integer) getIntM.invoke(capSeg, new Object[]{i32L, new Long(errnoOff)})).intValue();
                if (err == eagainCode || err == 11 || err == 35 || err == 4) return false;
                return true;
            }
            int cnt = (int) n;
            int rem = cap - dst.size();
            if (rem > 0) {
                Object sl = sliceM.invoke(readBufSeg, new Object[]{new Long(0L), new Long((long) cnt)});
                byte[] chunk = (byte[]) toArrayM.invoke(sl, new Object[]{byteL});
                int w = chunk.length < rem ? chunk.length : rem;
                dst.write(chunk, 0, w);
                if (w < chunk.length) trunc[0] = true;
            } else {
                trunc[0] = true;
            }
        }
    }

    private static int decodeWaitStatus(int status) {
        if ((status & 0x7f) == 0) return (status >>> 8) & 0xff;
        return 128 + (status & 0x7f);
    }

    private static String shellSingleQuote(String s) {
        return "'" + s.replace("'", "'\"'\"'") + "'";
    }

    // ==================== JNA Backend ====================

    private static void execWithJna(
            List argv, File cwdFile, String resolvedCwd, int timeoutMs,
            boolean isWin, long t0, String fallbackReason, Hashtable out) {
        Class nlCls = findActiveJnaClass("com.sun.jna.NativeLibrary");
        Class memCls = findActiveJnaClass("com.sun.jna.Memory");
        Class ptrCls = findActiveJnaClass("com.sun.jna.Pointer");
        if (nlCls == null || memCls == null || ptrCls == null) {
            setErr(out, "cmd_backend_jna_unavailable", "JNA runtime not loaded in JVM");
            return;
        }
        if (isWin) {
            setErr(out, "cmd_backend_jna_unavailable", "JNA Windows CreateProcessW not available; use process_builder or fork_and_exec");
            return;
        }
        try {
            Object libc = nlCls.getMethod("getInstance", new Class[]{String.class}).invoke(null, new Object[]{"c"});
            Method gfM = nlCls.getMethod("getFunction", new Class[]{String.class});
            Object pipeFn = gfM.invoke(libc, new Object[]{"pipe"});
            Object closeFn = gfM.invoke(libc, new Object[]{"close"});
            Object readFn = gfM.invoke(libc, new Object[]{"read"});
            Object pollFn = gfM.invoke(libc, new Object[]{"poll"});
            Object fcntlFn = null;
            try {
                Class fnTypeCls = findActiveJnaClass("com.sun.jna.Function");
                if (fnTypeCls != null) {
                    int useVarargs = fnTypeCls.getField("USE_VARARGS").getInt(null);
                    Method gfFlagsM = nlCls.getMethod("getFunction", new Class[]{String.class, Integer.TYPE});
                    fcntlFn = gfFlagsM.invoke(libc, new Object[]{"fcntl", new Integer(useVarargs)});
                }
            } catch (Throwable ignored) {}
            if (fcntlFn == null) {
                try { fcntlFn = gfM.invoke(libc, new Object[]{"fcntl"}); } catch (Throwable ignored) {}
            }
            Object faInitFn = gfM.invoke(libc, new Object[]{"posix_spawn_file_actions_init"});
            Object faDup2Fn = gfM.invoke(libc, new Object[]{"posix_spawn_file_actions_adddup2"});
            Object faCloseFn = gfM.invoke(libc, new Object[]{"posix_spawn_file_actions_addclose"});
            Object faDestroyFn = gfM.invoke(libc, new Object[]{"posix_spawn_file_actions_destroy"});
            Object spawnFn = gfM.invoke(libc, new Object[]{"posix_spawnp"});
            Object waitpidFn = gfM.invoke(libc, new Object[]{"waitpid"});
            Object killFn = gfM.invoke(libc, new Object[]{"kill"});

            Class fnCls = pipeFn.getClass();
            Method invIntM = fnCls.getMethod("invokeInt", new Class[]{Object[].class});
            Method invLongM = fnCls.getMethod("invokeLong", new Class[]{Object[].class});
            Method getIntM = ptrCls.getMethod("getInt", new Class[]{Long.TYPE});
            Method getShortM = ptrCls.getMethod("getShort", new Class[]{Long.TYPE});
            Method setIntM = ptrCls.getMethod("setInt", new Class[]{Long.TYPE, Integer.TYPE});
            Method setShortM = ptrCls.getMethod("setShort", new Class[]{Long.TYPE, Short.TYPE});
            Method getByteArrM = ptrCls.getMethod("getByteArray", new Class[]{Long.TYPE, Integer.TYPE});
            Method setPtrM = ptrCls.getMethod("setPointer", new Class[]{Long.TYPE, ptrCls});
            Method getPtrM = ptrCls.getMethod("getPointer", new Class[]{Long.TYPE});
            Method setStringM = ptrCls.getMethod("setString", new Class[]{Long.TYPE, String.class});
            java.lang.reflect.Constructor memCtor = memCls.getConstructor(new Class[]{Long.TYPE});
            Method memCloseM = memCls.getMethod("close", new Class[0]);

            Object envpPtr = null;
            try {
                Object envSym = nlCls.getMethod("getGlobalVariableAddress", new Class[]{String.class}).invoke(libc, new Object[]{"environ"});
                if (envSym != null) envpPtr = getPtrM.invoke(envSym, new Object[]{new Long(0L)});
            } catch (Throwable ignored) {}

            Method getLastErrM = null;
            int ptrSize = 8;
            try {
                Class nCls = findActiveJnaClass("com.sun.jna.Native");
                if (nCls != null) {
                    ptrSize = nCls.getField("POINTER_SIZE").getInt(null);
                    getLastErrM = nCls.getMethod("getLastError", new Class[0]);
                }
            } catch (Throwable ignored) {}

            Object faChdirFn = null;
            try { faChdirFn = gfM.invoke(libc, new Object[]{"posix_spawn_file_actions_addchdir_np"}); } catch (Throwable ignored) {}
            List effArgv = argv;
            if (faChdirFn == null && resolvedCwd.length() > 0 && argv.size() >= 3 && "-c".equals(argv.get(1))) {
                effArgv = new ArrayList(argv);
                effArgv.set(2, "cd " + shellSingleQuote(resolvedCwd) + " && " + String.valueOf(argv.get(2)));
            }

            Object outPipe = memCtor.newInstance(new Object[]{new Long(8L)});
            Object errPipe = memCtor.newInstance(new Object[]{new Long(8L)});
            Object faMem = memCtor.newInstance(new Object[]{new Long(256L)});
            Object pidMem = memCtor.newInstance(new Object[]{new Long(4L)});
            Object statusMem = memCtor.newInstance(new Object[]{new Long(4L)});
            Object pollMem = memCtor.newInstance(new Object[]{new Long(16L)});
            Object readBuf = memCtor.newInstance(new Object[]{new Long(4096L)});
            Object argvMem = memCtor.newInstance(new Object[]{new Long((long) (effArgv.size() + 1) * ptrSize)});
            List argStrMems = new ArrayList();
            for (int i = 0; i < effArgv.size(); i++) {
                String s = String.valueOf(effArgv.get(i));
                Object sm = memCtor.newInstance(new Object[]{new Long((long) utf8Bytes(s).length + 1L)});
                setStringM.invoke(sm, new Object[]{new Long(0L), s});
                argStrMems.add(sm);
                setPtrM.invoke(argvMem, new Object[]{new Long((long) i * ptrSize), sm});
            }
            setPtrM.invoke(argvMem, new Object[]{new Long((long) effArgv.size() * ptrSize), null});

            int outReadFd = -1, outWriteFd = -1, errReadFd = -1, errWriteFd = -1;
            boolean faInited = false;
            try {
                if (((Integer) invIntM.invoke(pipeFn, new Object[]{new Object[]{outPipe}})).intValue() != 0
                        || ((Integer) invIntM.invoke(pipeFn, new Object[]{new Object[]{errPipe}})).intValue() != 0) {
                    setErr(out, "exec_failed", "JNA pipe() failed");
                    return;
                }
                outReadFd = ((Integer) getIntM.invoke(outPipe, new Object[]{new Long(0L)})).intValue();
                outWriteFd = ((Integer) getIntM.invoke(outPipe, new Object[]{new Long(4L)})).intValue();
                errReadFd = ((Integer) getIntM.invoke(errPipe, new Object[]{new Long(0L)})).intValue();
                errWriteFd = ((Integer) getIntM.invoke(errPipe, new Object[]{new Long(4L)})).intValue();

                invIntM.invoke(faInitFn, new Object[]{new Object[]{faMem}});
                faInited = true;
                invIntM.invoke(faDup2Fn, new Object[]{new Object[]{faMem, new Integer(outWriteFd), new Integer(1)}});
                invIntM.invoke(faDup2Fn, new Object[]{new Object[]{faMem, new Integer(errWriteFd), new Integer(2)}});
                invIntM.invoke(faCloseFn, new Object[]{new Object[]{faMem, new Integer(outReadFd)}});
                invIntM.invoke(faCloseFn, new Object[]{new Object[]{faMem, new Integer(outWriteFd)}});
                invIntM.invoke(faCloseFn, new Object[]{new Object[]{faMem, new Integer(errReadFd)}});
                invIntM.invoke(faCloseFn, new Object[]{new Object[]{faMem, new Integer(errWriteFd)}});
                if (faChdirFn != null && resolvedCwd.length() > 0) {
                    invIntM.invoke(faChdirFn, new Object[]{new Object[]{faMem, resolvedCwd}});
                }

                int rc = ((Integer) invIntM.invoke(spawnFn, new Object[]{new Object[]{
                    pidMem, String.valueOf(effArgv.get(0)), faMem, null, argvMem, envpPtr
                }})).intValue();
                invIntM.invoke(closeFn, new Object[]{new Object[]{new Integer(outWriteFd)}});
                invIntM.invoke(closeFn, new Object[]{new Object[]{new Integer(errWriteFd)}});
                outWriteFd = -1;
                errWriteFd = -1;
                if (rc != 0) {
                    setErr(out, "exec_failed", "JNA posix_spawnp failed rc=" + rc);
                    return;
                }
                int pid = ((Integer) getIntM.invoke(pidMem, new Object[]{new Long(0L)})).intValue();
                boolean isMac = System.getProperty("os.name", "").toLowerCase(Locale.ENGLISH).indexOf("mac") >= 0;
                int oNonblock = isMac ? 0x0004 : 0x0800;
                boolean nbOut = setJnaNonBlocking(outReadFd, oNonblock, fcntlFn, invIntM);
                boolean nbErr = setJnaNonBlocking(errReadFd, oNonblock, fcntlFn, invIntM);

                ByteArrayOutputStream stdBuf = new ByteArrayOutputStream();
                ByteArrayOutputStream errBuf = new ByteArrayOutputStream();
                boolean[] trunc = new boolean[]{false};
                boolean outEof = false, errEof = false, exited = false, timedOut = false;
                long deadline = t0 + timeoutMs;
                long postExitDeadline = 0L;
                int statusVal = 0;

                while (!exited || !outEof || !errEof) {
                    int pr = 0;
                    if (!outEof || !errEof) {
                        setIntM.invoke(pollMem, new Object[]{new Long(0L), new Integer(outEof ? -1 : outReadFd)});
                        setShortM.invoke(pollMem, new Object[]{new Long(4L), new Short((short) 1)});
                        setShortM.invoke(pollMem, new Object[]{new Long(6L), new Short((short) 0)});
                        setIntM.invoke(pollMem, new Object[]{new Long(8L), new Integer(errEof ? -1 : errReadFd)});
                        setShortM.invoke(pollMem, new Object[]{new Long(12L), new Short((short) 1)});
                        setShortM.invoke(pollMem, new Object[]{new Long(14L), new Short((short) 0)});
                        pr = ((Integer) invIntM.invoke(pollFn, new Object[]{new Object[]{pollMem, new Long(2L), new Integer(exited ? 0 : 10)}})).intValue();
                        if (pr > 0) {
                            short rev0 = ((Short) getShortM.invoke(pollMem, new Object[]{new Long(6L)})).shortValue();
                            short rev1 = ((Short) getShortM.invoke(pollMem, new Object[]{new Long(14L)})).shortValue();
                            if (!outEof && (rev0 & 0x19) != 0) {
                                outEof = drainJnaFdNonBlock(outReadFd, stdBuf, MAX_STDOUT_BYTES, trunc, nbOut, readFn, invLongM, readBuf, getByteArrM, getLastErrM);
                            }
                            if (!errEof && (rev1 & 0x19) != 0) {
                                errEof = drainJnaFdNonBlock(errReadFd, errBuf, MAX_STDERR_BYTES, trunc, nbErr, readFn, invLongM, readBuf, getByteArrM, getLastErrM);
                            }
                        } else if (exited && System.currentTimeMillis() >= postExitDeadline) {
                            break;
                        }
                    }
                    if (!exited) {
                        int w = ((Integer) invIntM.invoke(waitpidFn, new Object[]{new Object[]{new Integer(pid), statusMem, new Integer(1)}})).intValue();
                        if (w == pid || w < 0) {
                            exited = true;
                            postExitDeadline = System.currentTimeMillis() + 200L;
                            statusVal = ((Integer) getIntM.invoke(statusMem, new Object[]{new Long(0L)})).intValue();
                        } else if (System.currentTimeMillis() >= deadline) {
                            timedOut = true;
                            invIntM.invoke(killFn, new Object[]{new Object[]{new Integer(pid), new Integer(9)}});
                            invIntM.invoke(waitpidFn, new Object[]{new Object[]{new Integer(pid), statusMem, new Integer(0)}});
                            statusVal = ((Integer) getIntM.invoke(statusMem, new Object[]{new Long(0L)})).intValue();
                            for (int d = 0; d < 64 && (!outEof || !errEof); d++) {
                                setIntM.invoke(pollMem, new Object[]{new Long(0L), new Integer(outEof ? -1 : outReadFd)});
                                setShortM.invoke(pollMem, new Object[]{new Long(4L), new Short((short) 1)});
                                setShortM.invoke(pollMem, new Object[]{new Long(6L), new Short((short) 0)});
                                setIntM.invoke(pollMem, new Object[]{new Long(8L), new Integer(errEof ? -1 : errReadFd)});
                                setShortM.invoke(pollMem, new Object[]{new Long(12L), new Short((short) 1)});
                                setShortM.invoke(pollMem, new Object[]{new Long(14L), new Short((short) 0)});
                                int dr = ((Integer) invIntM.invoke(pollFn, new Object[]{new Object[]{pollMem, new Long(2L), new Integer(0)}})).intValue();
                                if (dr <= 0) break;
                                short r0 = ((Short) getShortM.invoke(pollMem, new Object[]{new Long(6L)})).shortValue();
                                short r1 = ((Short) getShortM.invoke(pollMem, new Object[]{new Long(14L)})).shortValue();
                                boolean any = false;
                                if (!outEof && (r0 & 0x19) != 0) {
                                    outEof = drainJnaFdNonBlock(outReadFd, stdBuf, MAX_STDOUT_BYTES, trunc, nbOut, readFn, invLongM, readBuf, getByteArrM, getLastErrM);
                                    any = true;
                                }
                                if (!errEof && (r1 & 0x19) != 0) {
                                    errEof = drainJnaFdNonBlock(errReadFd, errBuf, MAX_STDERR_BYTES, trunc, nbErr, readFn, invLongM, readBuf, getByteArrM, getLastErrM);
                                    any = true;
                                }
                                if (!any) break;
                            }
                            break;
                        }
                    }
                }

                int exitCode = decodeWaitStatus(statusVal);
                if (timedOut) {
                    putStr(out, "ok", "0");
                    putStr(out, "error_code", "exec_timeout");
                    putStr(out, "error_message", "command exceeded timeout (" + timeoutMs + " ms)");
                } else {
                    putStr(out, "ok", "1");
                    putStr(out, "exit_code", String.valueOf(exitCode));
                }
                out.put("stdout", stdBuf.toByteArray());
                out.put("stderr", errBuf.toByteArray());
                putStr(out, "cwd", resolvedCwd);
                putStr(out, "backend", "jna");
                if (fallbackReason != null && fallbackReason.length() > 0) putStr(out, "fallback_reason", fallbackReason);
                putNativeCharset(out);
                putStr(out, "duration_ms", String.valueOf(System.currentTimeMillis() - t0));
                putStr(out, "truncated", trunc[0] ? "1" : "0");
            } finally {
                if (outWriteFd >= 0) try { invIntM.invoke(closeFn, new Object[]{new Object[]{new Integer(outWriteFd)}}); } catch (Throwable ignored) {}
                if (errWriteFd >= 0) try { invIntM.invoke(closeFn, new Object[]{new Object[]{new Integer(errWriteFd)}}); } catch (Throwable ignored) {}
                if (outReadFd >= 0) try { invIntM.invoke(closeFn, new Object[]{new Object[]{new Integer(outReadFd)}}); } catch (Throwable ignored) {}
                if (errReadFd >= 0) try { invIntM.invoke(closeFn, new Object[]{new Object[]{new Integer(errReadFd)}}); } catch (Throwable ignored) {}
                if (faInited) try { invIntM.invoke(faDestroyFn, new Object[]{new Object[]{faMem}}); } catch (Throwable ignored) {}
                try { memCloseM.invoke(outPipe, new Object[0]); } catch (Throwable ignored) {}
                try { memCloseM.invoke(errPipe, new Object[0]); } catch (Throwable ignored) {}
                try { memCloseM.invoke(faMem, new Object[0]); } catch (Throwable ignored) {}
                try { memCloseM.invoke(pidMem, new Object[0]); } catch (Throwable ignored) {}
                try { memCloseM.invoke(statusMem, new Object[0]); } catch (Throwable ignored) {}
                try { memCloseM.invoke(pollMem, new Object[0]); } catch (Throwable ignored) {}
                try { memCloseM.invoke(readBuf, new Object[0]); } catch (Throwable ignored) {}
                try { memCloseM.invoke(argvMem, new Object[0]); } catch (Throwable ignored) {}
                for (int i = 0; i < argStrMems.size(); i++) {
                    try { memCloseM.invoke(argStrMems.get(i), new Object[0]); } catch (Throwable ignored) {}
                }
            }
        } catch (Throwable t) {
            setErr(out, "exec_failed", t.getClass().getName() + ": " + String.valueOf(t.getMessage()));
        }
    }

    private static boolean setJnaNonBlocking(int fd, int oNonblock, Object fcntlFn, Method invIntM) {
        if (fd < 0 || fcntlFn == null) return false;
        try {
            int fl = ((Integer) invIntM.invoke(fcntlFn, new Object[]{new Object[]{new Integer(fd), new Integer(3), new Integer(0)}})).intValue();
            if (fl < 0) return false;
            int rc = ((Integer) invIntM.invoke(fcntlFn, new Object[]{new Object[]{new Integer(fd), new Integer(4), new Integer(fl | oNonblock)}})).intValue();
            if (rc < 0) return false;
            int flAfter = ((Integer) invIntM.invoke(fcntlFn, new Object[]{new Object[]{new Integer(fd), new Integer(3), new Integer(0)}})).intValue();
            return flAfter >= 0 && (flAfter & oNonblock) != 0;
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static boolean drainJnaFdNonBlock(
            int fd, ByteArrayOutputStream dst, int cap, boolean[] trunc, boolean loopAll,
            Object readFn, Method invLongM, Object readBuf, Method getByteArrM, Method getLastErrM) throws Exception {
        while (true) {
            long n = ((Long) invLongM.invoke(readFn, new Object[]{new Object[]{new Integer(fd), readBuf, new Long(4096L)}})).longValue();
            if (n == 0L) return true;
            if (n < 0L) {
                int err = getLastErrM != null ? ((Integer) getLastErrM.invoke(null, new Object[0])).intValue() : 11;
                if (err == 11 || err == 35 || err == 4) return false;
                return true;
            }
            int rem = cap - dst.size();
            if (rem > 0) {
                byte[] chunk = (byte[]) getByteArrM.invoke(readBuf, new Object[]{new Long(0L), new Integer((int) n)});
                int w = chunk.length < rem ? chunk.length : rem;
                dst.write(chunk, 0, w);
                if (w < chunk.length) trunc[0] = true;
            } else {
                trunc[0] = true;
            }
            if (!loopAll) return false;
        }
    }

    private static Class findActiveJnaClass(String name) {
        ClassLoader[] loaders = new ClassLoader[]{
            Thread.currentThread().getContextClassLoader(),
            CmdExecPlugin.class.getClassLoader(),
            ClassLoader.getSystemClassLoader()
        };
        for (int i = 0; i < loaders.length; i++) {
            if (loaders[i] == null) continue;
            try { return Class.forName(name, false, loaders[i]); } catch (Throwable ignored) {}
        }
        return null;
    }

    private static byte[] toCString(String s) {
        byte[] b = utf8Bytes(s == null ? "" : s);
        byte[] out = new byte[b.length + 1];
        System.arraycopy(b, 0, out, 0, b.length);
        return out;
    }

    private static byte[] utf8Bytes(String s) {
        try { return s.getBytes("UTF-8"); } catch (Throwable t) { return s.getBytes(); }
    }

    // ==================== Process Utilities ====================

    private static boolean isProcessExited(Process p) {
        try {
            p.exitValue();
            return true;
        } catch (IllegalThreadStateException running) {
            return false;
        } catch (Throwable t) {
            return true;
        }
    }

    private static boolean waitProcessExit(Process p, long timeoutMs) {
        long deadline = System.currentTimeMillis() + timeoutMs;
        while (!isProcessExited(p)) {
            if (System.currentTimeMillis() >= deadline) return false;
            try {
                Thread.sleep(15L);
            } catch (InterruptedException ie) {
                Thread.currentThread().interrupt();
                return false;
            }
        }
        return true;
    }

    private static void destroyProcess(Process p) {
        try {
            Method m = Process.class.getMethod("destroyForcibly", new Class[0]);
            m.invoke(p, new Object[0]);
            return;
        } catch (Throwable ignored) {}
        try {
            p.destroy();
        } catch (Throwable ignored) {}
    }

    private static Thread startPump(CmdExecPlugin pump) {
        Thread t = new Thread(pump, "proc-io-pump");
        t.setDaemon(true);
        t.start();
        return t;
    }

    private static void closeStreamAsync(InputStream stream) {
        CmdExecPlugin closer = new CmdExecPlugin(stream, null, 0);
        closer.closeOnly = true;
        Thread t = new Thread(closer, "proc-io-close");
        t.setDaemon(true);
        t.start();
    }

    private static void closeQuietly(InputStream in) {
        if (in == null) return;
        try { in.close(); } catch (Throwable ignored) {}
    }

    private static boolean awaitReaders(Thread tOut, Thread tErr, long drainDeadline) {
        joinUntil(tOut, drainDeadline);
        joinUntil(tErr, drainDeadline);
        return isThreadAlive(tOut) || isThreadAlive(tErr);
    }

    private static boolean isThreadAlive(Thread t) {
        return t != null && t.getState() != Thread.State.TERMINATED;
    }

    private static void joinReaders(Thread tOut, Thread tErr, long budgetMs) {
        long deadline = System.currentTimeMillis() + budgetMs;
        joinUntil(tOut, deadline);
        joinUntil(tErr, deadline);
    }

    private static void joinUntil(Thread t, long deadline) {
        long remain = deadline - System.currentTimeMillis();
        if (t != null && remain > 0) {
            try { t.join(remain); } catch (Throwable ignored) {}
        }
    }

    private static byte[] snapshot(ByteArrayOutputStream buf) {
        synchronized (buf) {
            return buf.toByteArray();
        }
    }

    private static List buildCommand(String cmd, String shell, boolean isWin) {
        List argv = new ArrayList();
        if ("powershell".equals(shell)) {
            argv.add("powershell.exe");
            argv.add("-NoProfile");
            argv.add("-NonInteractive");
            argv.add("-Command");
            argv.add(cmd);
        } else if ("cmd".equals(shell) || ("auto".equals(shell) && isWin)) {
            argv.add("cmd.exe");
            argv.add("/c");
            argv.add(cmd);
        } else if ("bash".equals(shell)) {
            argv.add("/bin/bash");
            argv.add("-c");
            argv.add(cmd);
        } else {
            argv.add("/bin/sh");
            argv.add("-c");
            argv.add(cmd);
        }
        return argv;
    }

    private static boolean isStandaloneCd(String cmd) {
        if ("cd".equals(cmd)) return true;
        if (!cmd.startsWith("cd ")) return false;
        return cmd.indexOf("&&") < 0 && cmd.indexOf("||") < 0 && cmd.indexOf(';') < 0 && cmd.indexOf('|') < 0 && cmd.indexOf('\n') < 0;
    }

    private static String extractCdTarget(String cmd) {
        if (cmd.length() <= 2) return "";
        String t = cmd.substring(2).trim();
        if ((t.startsWith("\"") && t.endsWith("\"")) || (t.startsWith("'") && t.endsWith("'"))) {
            if (t.length() >= 2) t = t.substring(1, t.length() - 1);
        }
        return t;
    }

    private static File resolveCwd(String cwdArg) {
        if (cwdArg == null || cwdArg.length() == 0) {
            return new File(System.getProperty("user.dir", "."));
        }
        return new File(cwdArg);
    }

    private static String safeCanonical(File f) {
        try { return f.getCanonicalPath(); } catch (Throwable ignored) { return f.getAbsolutePath(); }
    }

    private static String argStr(Hashtable args, String key, String def) {
        Object v = args.get(key);
        if (v == null) return def;
        if (v instanceof byte[]) {
            byte[] b = (byte[]) v;
            return b.length == 0 ? def : new String(b);
        }
        String s = String.valueOf(v);
        return s.length() == 0 ? def : s;
    }

    private static int argInt(Hashtable args, String key, int def) {
        String s = argStr(args, key, "").trim();
        if (s.length() == 0) return def;
        try { return Integer.parseInt(s); } catch (Throwable ignored) { return def; }
    }

    private static void putNativeCharset(Hashtable out) {
        String cs = System.getProperty("native.encoding", "");
        if (cs == null || cs.length() == 0) cs = System.getProperty("sun.jnu.encoding", "");
        if (cs == null || cs.length() == 0) cs = System.getProperty("file.encoding", "");
        if (cs != null && cs.length() > 0) putStr(out, "charset", cs);
    }

    private static void putStr(Hashtable out, String key, String val) {
        try { out.put(key, val.getBytes("UTF-8")); } catch (Throwable ignored) { out.put(key, val.getBytes()); }
    }

    private static void setErr(Hashtable out, String code, String msg) {
        putStr(out, "ok", "0");
        putStr(out, "error_code", code);
        putStr(out, "error_message", msg != null ? msg : code);
    }
}
