import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileDescriptor;
import java.io.FileInputStream;
import java.io.InputStream;
import java.lang.reflect.Field;
import java.lang.reflect.InvocationTargetException;
import java.lang.reflect.Method;
import java.lang.reflect.Modifier;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Hashtable;
import java.util.Iterator;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.concurrent.TimeUnit;

@SuppressWarnings({"rawtypes", "unchecked"})
public final class CmdExecPlugin_j11_win implements Runnable {

    private static final int MAX_STDOUT_BYTES = 262144;
    private static final int MAX_STDERR_BYTES = 131072;

    private InputStream src;
    private ByteArrayOutputStream dst;
    private int cap;
    private volatile boolean overflow;
    private volatile boolean closed;
    private boolean closeOnly;

    public CmdExecPlugin_j11_win() {}

    private CmdExecPlugin_j11_win(InputStream src, ByteArrayOutputStream dst, int cap) {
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
        if ("stream".equals(action) && ctx.length >= 4 && ctx[2] instanceof Map) {
            return streamExec((Map) ctx[2], ctx[3]);
        }
        if ("exec".equals(action) && ctx.length >= 3 && ctx[1] instanceof Map && ctx[2] instanceof Map) {
            runExec((Map) ctx[1], (Map) ctx[2]);
            return true;
        }
        return false;
    }

    private static boolean streamExec(Map args, Object sink) {
        try {
            Map out = new Hashtable();
            runExec(args, out);
            if (out.get("stdout") instanceof byte[] && !sink.equals(new Object[]{"stdout", out.get("stdout")})) return false;
            if (out.get("stderr") instanceof byte[] && !sink.equals(new Object[]{"stderr", out.get("stderr")})) return false;
            return sink.equals(new Object[]{"fin", out.get("exit_code")});
        } catch (Throwable t) {
            return false;
        }
    }

    private static String normalizeBackend(String raw) {
        String s = raw == null ? "auto" : raw.strip().toLowerCase(Locale.ENGLISH);
        if (s.isEmpty() || "auto".equals(s)) return "auto";
        if ("process_builder".equals(s) || "processbuilder".equals(s)) return "process_builder";
        if ("fork_and_exec".equals(s) || "forkandexec".equals(s)) return "fork_and_exec";
        if ("ffm".equals(s)) return "ffm";
        if ("jna".equals(s)) return "jna";
        return s;
    }

    private static void runExec(Map args, Map out) {
        long t0 = System.currentTimeMillis();
        String cmd = argStr(args, "cmd", "").strip();
        if (cmd.isEmpty()) {
            setErr(out, "invalid_command", "command is required");
            return;
        }
        String cwdArg = argStr(args, "cwd", "").strip();
        String shell = argStr(args, "shell", "auto").strip();
        String reqBackend = normalizeBackend(argStr(args, "backend", "auto"));
        int timeoutMs = argInt(args, "timeout_ms", 10000);
        timeoutMs = timeoutMs < 500 ? 500 : (timeoutMs > 25000 ? 25000 : timeoutMs);

        File cwdFile = cwdArg.isEmpty() ? new File(System.getProperty("user.dir", ".")) : new File(cwdArg);
        if (!cwdFile.isDirectory()) {
            setErr(out, "invalid_cwd", "working directory does not exist: ".concat(cwdArg));
            return;
        }
        String resolvedCwd = safeCanonical(cwdFile);

        if (isStandaloneCd(cmd)) {
            handleCd(cmd, cwdFile, resolvedCwd, t0, out);
            return;
        }

        String[] argv = "powershell".equalsIgnoreCase(shell)
                ? new String[]{"powershell.exe", "-NoProfile", "-NonInteractive", "-Command", cmd}
                : new String[]{"cmd.exe", "/c", cmd};

        if (!"auto".equals(reqBackend) && !"process_builder".equals(reqBackend)
                && !"fork_and_exec".equals(reqBackend) && !"ffm".equals(reqBackend) && !"jna".equals(reqBackend)) {
            setErr(out, "invalid_backend", "unsupported cmd.exec backend: ".concat(reqBackend));
            return;
        }

        if ("process_builder".equals(reqBackend)) {
            execProcess(argv, cwdFile, resolvedCwd, timeoutMs, t0, "", out);
            return;
        }
        if ("fork_and_exec".equals(reqBackend)) {
            execWithForkAndExec(argv, resolvedCwd, timeoutMs, t0, "", out);
            return;
        }
        if ("ffm".equals(reqBackend)) {
            setErr(out, "cmd_backend_ffm_unavailable", "FFM Windows CreateProcessW not yet implemented; use process_builder or fork_and_exec");
            return;
        }
        if ("jna".equals(reqBackend)) {
            setErr(out, "cmd_backend_jna_unavailable", "JNA Windows CreateProcessW not available; use process_builder or fork_and_exec");
            return;
        }

        StringBuilder reasons = new StringBuilder();
        Map attempt = new Hashtable();
        execProcess(argv, cwdFile, resolvedCwd, timeoutMs, t0, "", attempt);
        if ("1".equals(argStr(attempt, "ok", "0")) || "exec_timeout".equals(argStr(attempt, "error_code", ""))) {
            out.putAll(attempt);
            return;
        }
        reasons.append("process_builder: ").append(argStr(attempt, "error_message", "failed"));

        attempt = new Hashtable();
        execWithForkAndExec(argv, resolvedCwd, timeoutMs, t0, reasons.toString(), attempt);
        if ("1".equals(argStr(attempt, "ok", "0")) || "exec_timeout".equals(argStr(attempt, "error_code", ""))) {
            out.putAll(attempt);
            return;
        }
        reasons.append("; fork_and_exec: ").append(argStr(attempt, "error_message", "failed"));
        setErr(out, "exec_failed", reasons.toString());
    }

    private static void handleCd(String cmd, File cwdFile, String resolvedCwd, long t0, Map out) {
        String target = extractCdTarget(cmd);
        File nextDir;
        if (target.isEmpty() || "~".equals(target) || target.startsWith("~/") || target.startsWith("~\\")) {
            String home = System.getenv("USERPROFILE");
            if (home == null || home.isEmpty()) home = System.getProperty("user.home", resolvedCwd);
            nextDir = target.length() > 2 ? new File(home, target.substring(2)) : new File(home);
        } else {
            File raw = new File(target);
            nextDir = raw.isAbsolute() ? raw : new File(cwdFile, target);
        }
        byte[] empty = new byte[0];
        putStr(out, "ok", "1");
        if (!nextDir.isDirectory()) {
            putStr(out, "exit_code", "1");
            finish(out, t0, resolvedCwd, "builtin-cd", "", empty, "cd: no such directory: ".concat(target).concat("\n").getBytes(StandardCharsets.UTF_8), false);
        } else {
            putStr(out, "exit_code", "0");
            finish(out, t0, safeCanonical(nextDir), "builtin-cd", "", empty, empty, false);
        }
    }

    private static void execProcess(String[] argv, File cwdFile, String resolvedCwd, int timeoutMs, long t0, String fallbackReason, Map out) {
        Process proc = null;
        InputStream inStd = null;
        InputStream inErr = null;
        try {
            proc = new ProcessBuilder(argv).directory(cwdFile).start();
            try { proc.getOutputStream().close(); } catch (Throwable ignored) {}

            ByteArrayOutputStream stdBuf = new ByteArrayOutputStream();
            ByteArrayOutputStream errBuf = new ByteArrayOutputStream();
            inStd = proc.getInputStream();
            inErr = proc.getErrorStream();
            CmdExecPlugin_j11_win pOut = new CmdExecPlugin_j11_win(inStd, stdBuf, MAX_STDOUT_BYTES);
            CmdExecPlugin_j11_win pErr = new CmdExecPlugin_j11_win(inErr, errBuf, MAX_STDERR_BYTES);
            Thread tOut = startPump(pOut);
            Thread tErr = startPump(pErr);

            boolean timedOut = !proc.waitFor(timeoutMs, TimeUnit.MILLISECONDS);
            if (timedOut) {
                killProcessTree(proc);
                try { proc.waitFor(200L, TimeUnit.MILLISECONDS); } catch (Throwable ignored) {}
            }

            long drainDeadline = System.currentTimeMillis() + (timedOut ? 100L : 200L);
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

            byte[] stdBytes = snapshot(stdBuf);
            byte[] errBytes = snapshot(errBuf);
            boolean trunc = pOut.overflow || pErr.overflow || stdBytes.length >= MAX_STDOUT_BYTES || errBytes.length >= MAX_STDERR_BYTES;
            if (timedOut) {
                setErr(out, "exec_timeout", "command exceeded timeout (".concat(String.valueOf(timeoutMs)).concat(" ms)"));
                finish(out, t0, resolvedCwd, "ProcessBuilder", fallbackReason, stdBytes, errBytes, trunc);
                return;
            }

            putStr(out, "ok", "1");
            putStr(out, "exit_code", String.valueOf(proc.exitValue()));
            finish(out, t0, resolvedCwd, "ProcessBuilder", fallbackReason, stdBytes, errBytes, trunc);
        } catch (Throwable t) {
            if (proc != null) killProcessTree(proc);
            if (inStd != null) closeStreamAsync(inStd);
            if (inErr != null) closeStreamAsync(inErr);
            setErr(out, "exec_failed", String.valueOf(t));
        }
    }

    private static void execWithForkAndExec(String[] argv, String resolvedCwd, int timeoutMs, long t0, String fallbackReason, Map out) {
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
                        lastErr.getClass().getName().concat(": ").concat(String.valueOf(lastErr.getMessage())));
                return;
            }
            Method newFdM = procCls.getDeclaredMethod("newFileDescriptor", Long.TYPE);
            FileDescriptor fdOut = stdHandles[1] != -1L ? (FileDescriptor) invokePrivilegedMethod(newFdM, null, new Object[]{Long.valueOf(stdHandles[1])}, unsafe) : null;
            FileDescriptor fdErr = stdHandles[2] != -1L ? (FileDescriptor) invokePrivilegedMethod(newFdM, null, new Object[]{Long.valueOf(stdHandles[2])}, unsafe) : null;
            closeWinHandleQuietly(procCls, stdHandles[0], unsafe);

            InputStream inStd = fdOut != null ? new FileInputStream(fdOut) : new ByteArrayInputStream(new byte[0]);
            InputStream inErr = fdErr != null ? new FileInputStream(fdErr) : new ByteArrayInputStream(new byte[0]);
            ByteArrayOutputStream stdBuf = new ByteArrayOutputStream();
            ByteArrayOutputStream errBuf = new ByteArrayOutputStream();
            CmdExecPlugin_j11_win pOut = new CmdExecPlugin_j11_win(inStd, stdBuf, MAX_STDOUT_BYTES);
            CmdExecPlugin_j11_win pErr = new CmdExecPlugin_j11_win(inErr, errBuf, MAX_STDERR_BYTES);
            Thread tOut = startPump(pOut);
            Thread tErr = startPump(pErr);

            Method waitM = procCls.getDeclaredMethod("waitForInterruptibly", Long.TYPE);
            Method exitM = procCls.getDeclaredMethod("getExitCodeProcess", Long.TYPE);
            Method termM = procCls.getDeclaredMethod("terminateProcess", Long.TYPE);

            boolean timedOut = false;
            long deadline = t0 + timeoutMs;
            int exitCode = 259;
            while (true) {
                exitCode = ((Integer) invokePrivilegedMethod(exitM, null, new Object[]{Long.valueOf(handle)}, unsafe)).intValue();
                if (exitCode != 259) break;
                if (System.currentTimeMillis() >= deadline) {
                    timedOut = true;
                    try { invokePrivilegedMethod(termM, null, new Object[]{Long.valueOf(handle)}, unsafe); } catch (Throwable ignored) {}
                    break;
                }
                Thread.sleep(15L);
            }
            if (!timedOut) {
                try { invokePrivilegedMethod(waitM, null, new Object[]{Long.valueOf(handle)}, unsafe); } catch (Throwable ignored) {}
                exitCode = ((Integer) invokePrivilegedMethod(exitM, null, new Object[]{Long.valueOf(handle)}, unsafe)).intValue();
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
            boolean trunc = pOut.overflow || pErr.overflow || stdBytes.length >= MAX_STDOUT_BYTES || errBytes.length >= MAX_STDERR_BYTES;
            if (timedOut) {
                setErr(out, "exec_timeout", "command exceeded timeout (".concat(String.valueOf(timeoutMs)).concat(" ms)"));
                finish(out, t0, resolvedCwd, "fork_and_exec", fallbackReason, stdBytes, errBytes, trunc);
                return;
            }
            putStr(out, "ok", "1");
            putStr(out, "exit_code", String.valueOf(exitCode));
            finish(out, t0, resolvedCwd, "fork_and_exec", fallbackReason, stdBytes, errBytes, trunc);
        } catch (Throwable t) {
            Throwable cause = (t instanceof InvocationTargetException && t.getCause() != null) ? t.getCause() : t;
            setErr(out, isJpmsBlocked(cause) ? "cmd_backend_jpms_blocked" : "exec_failed",
                    cause.getClass().getName().concat(": ").concat(String.valueOf(cause.getMessage())));
        }
    }

    private static void closeWinHandleQuietly(Class procCls, long handle, Object unsafe) {
        if (handle == -1L || handle == 0L) return;
        try {
            Method cm = procCls.getDeclaredMethod("closeHandle", Long.TYPE);
            invokePrivilegedMethod(cm, null, new Object[]{Long.valueOf(handle)}, unsafe);
        } catch (Throwable ignored) {}
    }

    private static String buildWinCommandLine(String[] argv) {
        StringBuilder sb = new StringBuilder();
        for (int i = 0; i < argv.length; i++) {
            if (i > 0) sb.append(' ');
            String arg = String.valueOf(argv[i]);
            boolean needsQuote = arg.isEmpty() || arg.indexOf(' ') >= 0 || arg.indexOf('\t') >= 0 || arg.indexOf('"') >= 0;
            if (!needsQuote) sb.append(arg);
            else {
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
                if (!pt[j].equals(wantParams[j])) { ok = false; break; }
            }
            if (!ok) continue;
            if (preferredName.equals(m.getName())) exact.add(m);
            else prefixed.add(m);
        }
        List out = new ArrayList(exact.size() + prefixed.size());
        out.addAll(exact);
        out.addAll(prefixed);
        return out;
    }

    private static Object getSunUnsafe() {
        try {
            Class uc = Class.forName("sun.misc.Unsafe");
            Field f = uc.getDeclaredField("theUnsafe");
            f.setAccessible(true);
            return f.get(null);
        } catch (Throwable ignored) { return null; }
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
                long off = ((Long) unsafe.getClass().getMethod("objectFieldOffset", Field.class).invoke(unsafe, ov)).longValue();
                unsafe.getClass().getMethod("putBoolean", Object.class, Long.TYPE, Boolean.TYPE).invoke(unsafe, m, Long.valueOf(off), Boolean.TRUE);
                return m.invoke(target, args);
            } catch (Throwable ignored) {}

            Class lkpCls = Class.forName("java.lang.invoke.MethodHandles$Lookup");
            Field implF = lkpCls.getDeclaredField("IMPL_LOOKUP");
            Object base = unsafe.getClass().getMethod("staticFieldBase", Field.class).invoke(unsafe, implF);
            long off = ((Long) unsafe.getClass().getMethod("staticFieldOffset", Field.class).invoke(unsafe, implF)).longValue();
            Object implLkp = unsafe.getClass().getMethod("getObject", Object.class, Long.TYPE).invoke(unsafe, base, Long.valueOf(off));
            Object mh = lkpCls.getMethod("unreflect", Method.class).invoke(implLkp, m);
            Method invM = Class.forName("java.lang.invoke.MethodHandle").getMethod("invokeWithArguments", Object[].class);
            if (Modifier.isStatic(m.getModifiers())) return invM.invoke(mh, new Object[]{args});
            int alen = args == null ? 0 : args.length;
            Object[] fullArgs = new Object[1 + alen];
            fullArgs[0] = target;
            if (alen > 0) System.arraycopy(args, 0, fullArgs, 1, alen);
            return invM.invoke(mh, new Object[]{fullArgs});
        }
    }

    private static boolean isJpmsBlocked(Throwable t) {
        if (t == null) return false;
        String n = t.getClass().getName();
        return "java.lang.reflect.InaccessibleObjectException".equals(n) || "java.lang.IllegalAccessException".equals(n);
    }

    private static Thread startPump(CmdExecPlugin_j11_win r) {
        Thread t = new Thread(r, "proc-io-pump");
        t.setDaemon(true);
        t.start();
        return t;
    }

    private static void closeStreamAsync(InputStream stream) {
        CmdExecPlugin_j11_win closer = new CmdExecPlugin_j11_win(stream, null, 0);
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
        return tOut.isAlive() || tErr.isAlive();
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

    private static void finish(Map out, long t0, String cwd, String backend, String fallbackReason, byte[] std, byte[] err, boolean trunc) {
        out.put("stdout", std);
        out.put("stderr", err);
        putStr(out, "cwd", cwd);
        putStr(out, "backend", backend);
        if (fallbackReason != null && !fallbackReason.isEmpty()) putStr(out, "fallback_reason", fallbackReason);
        String cs = System.getProperty("native.encoding", "");
        if (cs == null || cs.isEmpty()) cs = System.getProperty("sun.jnu.encoding", "");
        if (cs == null || cs.isEmpty()) cs = System.getProperty("file.encoding", "");
        if (cs != null && !cs.isEmpty()) putStr(out, "charset", cs);
        putStr(out, "duration_ms", String.valueOf(System.currentTimeMillis() - t0));
        putStr(out, "truncated", trunc ? "1" : "0");
    }

    private static void killProcessTree(Process proc) {
        try {
            for (Iterator it = proc.toHandle().descendants().iterator(); it.hasNext();) {
                try { ((ProcessHandle) it.next()).destroyForcibly(); } catch (Throwable ignored) {}
            }
        } catch (Throwable ignored) {}
        try {
            if (proc.isAlive()) proc.destroyForcibly();
        } catch (Throwable ignored) {}
    }

    private static boolean isStandaloneCd(String cmd) {
        return "cd".equalsIgnoreCase(cmd) || (cmd.regionMatches(true, 0, "cd ", 0, 3) && !cmd.contains("&&")
                && !cmd.contains("||") && cmd.indexOf(';') < 0 && cmd.indexOf('|') < 0 && cmd.indexOf('\n') < 0);
    }

    private static String extractCdTarget(String cmd) {
        if (cmd.length() <= 2) return "";
        String t = cmd.substring(2).strip();
        if (t.regionMatches(true, 0, "/d ", 0, 3)) t = t.substring(3).strip();
        if (t.length() >= 2 && ((t.startsWith("\"") && t.endsWith("\"")) || (t.startsWith("'") && t.endsWith("'")))) {
            t = t.substring(1, t.length() - 1);
        }
        return t;
    }

    private static String safeCanonical(File f) {
        try { return f.getCanonicalPath(); } catch (Throwable ignored) { return f.getAbsolutePath(); }
    }

    private static String argStr(Map args, String key, String def) {
        Object v = args.get(key);
        if (v == null) return def;
        if (v instanceof byte[]) {
            byte[] b = (byte[]) v;
            return b.length == 0 ? def : new String(b, StandardCharsets.UTF_8);
        }
        String s = String.valueOf(v);
        return s.isEmpty() ? def : s;
    }

    private static int argInt(Map args, String key, int def) {
        String s = argStr(args, key, "").strip();
        if (s.isEmpty()) return def;
        try { return Integer.parseInt(s); } catch (Throwable ignored) { return def; }
    }

    private static void putStr(Map out, String key, String val) {
        out.put(key, val.getBytes(StandardCharsets.UTF_8));
    }

    private static void setErr(Map out, String code, String msg) {
        putStr(out, "ok", "0");
        putStr(out, "error_code", code);
        putStr(out, "error_message", msg != null ? msg : code);
    }
}
