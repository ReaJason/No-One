import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.InputStream;
import java.lang.reflect.Array;
import java.lang.reflect.Constructor;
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
public final class CmdExecPlugin_j11_unix implements Runnable {

    private static final int MAX_STDOUT_BYTES = 262144;
    private static final int MAX_STDERR_BYTES = 131072;

    private InputStream src;
    private ByteArrayOutputStream dst;
    private int cap;
    private volatile boolean overflow;
    private volatile boolean closed;
    private boolean closeOnly;

    public CmdExecPlugin_j11_unix() {}

    private CmdExecPlugin_j11_unix(InputStream src, ByteArrayOutputStream dst, int cap) {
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

        File cwdFile = cwdArg.isEmpty() ? new File(System.getProperty("user.dir", "/")) : new File(cwdArg);
        if (!cwdFile.isDirectory()) {
            setErr(out, "invalid_cwd", "working directory does not exist: ".concat(cwdArg));
            return;
        }
        String resolvedCwd = safeCanonical(cwdFile);

        if (isStandaloneCd(cmd)) {
            handleCd(cmd, cwdFile, resolvedCwd, t0, out);
            return;
        }

        String bin = "bash".equalsIgnoreCase(shell) ? "/bin/bash" : "/bin/sh";
        String[] argv = new String[]{bin, "-c", cmd};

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
            execWithFfm(argv, resolvedCwd, timeoutMs, t0, "", out);
            return;
        }
        if ("jna".equals(reqBackend)) {
            execWithJna(argv, resolvedCwd, timeoutMs, t0, "", out);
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

        attempt = new Hashtable();
        execWithFfm(argv, resolvedCwd, timeoutMs, t0, reasons.toString(), attempt);
        if ("1".equals(argStr(attempt, "ok", "0")) || "exec_timeout".equals(argStr(attempt, "error_code", ""))) {
            out.putAll(attempt);
            return;
        }
        reasons.append("; ffm: ").append(argStr(attempt, "error_message", "failed"));

        attempt = new Hashtable();
        execWithJna(argv, resolvedCwd, timeoutMs, t0, reasons.toString(), attempt);
        if ("1".equals(argStr(attempt, "ok", "0")) || "exec_timeout".equals(argStr(attempt, "error_code", ""))) {
            out.putAll(attempt);
            return;
        }
        reasons.append("; jna: ").append(argStr(attempt, "error_message", "failed"));
        setErr(out, "exec_failed", reasons.toString());
    }

    private static void handleCd(String cmd, File cwdFile, String resolvedCwd, long t0, Map out) {
        String target = extractCdTarget(cmd);
        File nextDir;
        if (target.isEmpty() || "~".equals(target) || target.startsWith("~/")) {
            String home = System.getenv("HOME");
            if (home == null || home.isEmpty()) home = System.getProperty("user.home", resolvedCwd);
            nextDir = target.startsWith("~/") ? new File(home, target.substring(2)) : new File(home);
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
        try {
            proc = new ProcessBuilder(argv).directory(cwdFile).start();
            collectProcessResult(proc, resolvedCwd, "ProcessBuilder", fallbackReason, timeoutMs, t0, out);
        } catch (Throwable t) {
            if (proc != null) killProcessTree(proc);
            setErr(out, "exec_failed", String.valueOf(t));
        }
    }

    private static void collectProcessResult(Process proc, String resolvedCwd, String backendName, String fallbackReason, int timeoutMs, long t0, Map out) {
        InputStream inStd = null;
        InputStream inErr = null;
        try {
            try { proc.getOutputStream().close(); } catch (Throwable ignored) {}
            ByteArrayOutputStream stdBuf = new ByteArrayOutputStream();
            ByteArrayOutputStream errBuf = new ByteArrayOutputStream();
            inStd = proc.getInputStream();
            inErr = proc.getErrorStream();
            CmdExecPlugin_j11_unix pOut = new CmdExecPlugin_j11_unix(inStd, stdBuf, MAX_STDOUT_BYTES);
            CmdExecPlugin_j11_unix pErr = new CmdExecPlugin_j11_unix(inErr, errBuf, MAX_STDERR_BYTES);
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
                closeQuietly(inStd);
                closeQuietly(inErr);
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
                finish(out, t0, resolvedCwd, backendName, fallbackReason, stdBytes, errBytes, trunc);
                return;
            }

            putStr(out, "ok", "1");
            putStr(out, "exit_code", String.valueOf(proc.exitValue()));
            finish(out, t0, resolvedCwd, backendName, fallbackReason, stdBytes, errBytes, trunc);
        } catch (Throwable t) {
            if (proc != null) killProcessTree(proc);
            closeQuietly(inStd);
            closeQuietly(inErr);
            setErr(out, "exec_failed", String.valueOf(t));
        }
    }

    private static void execWithForkAndExec(String[] argv, String resolvedCwd, int timeoutMs, long t0, String fallbackReason, Map out) {
        try {
            Class procCls = Class.forName("java.lang.ProcessImpl");
            List nativeMethods = findMatchingNativeMethods(procCls,
                    new Class[]{Integer.TYPE, byte[].class, byte[].class, byte[].class, Integer.TYPE,
                            byte[].class, Integer.TYPE, byte[].class, int[].class, Boolean.TYPE},
                    Integer.TYPE, "forkAndExec");
            if (nativeMethods.isEmpty()) {
                setErr(out, "exec_failed", "no native forkAndExec method found on ".concat(procCls.getName()));
                return;
            }
            Object unsafe = getSunUnsafe();
            if (unsafe == null) {
                setErr(out, "cmd_backend_jpms_blocked", "sun.misc.Unsafe unavailable for allocateInstance");
                return;
            }
            Object procObj = unsafe.getClass().getMethod("allocateInstance", Class.class).invoke(unsafe, procCls);
            initProcessImplSyncFields(procCls, procObj, unsafe);

            int mode = 1;
            try {
                Object lm = readFieldWithUnsafeFallback(procCls, null, "launchMechanism", unsafe);
                if (lm != null) {
                    int ord = ((Integer) lm.getClass().getMethod("ordinal").invoke(lm)).intValue();
                    mode = ord + 1;
                }
            } catch (Throwable ignored) {}

            byte[] helperPath = null;
            try {
                Object hp = readFieldWithUnsafeFallback(procCls, null, "helperpath", unsafe);
                if (hp instanceof byte[]) helperPath = (byte[]) hp;
            } catch (Throwable ignored) {}

            byte[] prog = toCString(argv[0]);
            ByteArrayOutputStream argBos = new ByteArrayOutputStream();
            for (int i = 1; i < argv.length; i++) argBos.write(toCString(argv[i]));
            byte[] argBlock = argBos.toByteArray();
            int argc = argv.length - 1;
            byte[] dir = toCString(resolvedCwd);
            int[] fds = new int[]{-1, -1, -1};

            int pid = -1;
            Throwable lastErr = null;
            for (int i = 0; i < nativeMethods.size(); i++) {
                Method m = (Method) nativeMethods.get(i);
                try {
                    Object res = invokePrivilegedMethod(m, procObj, new Object[]{
                        Integer.valueOf(mode), helperPath, prog, argBlock, Integer.valueOf(argc),
                        null, Integer.valueOf(0), dir, fds, Boolean.FALSE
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
                setErr(out, isJpmsBlocked(lastErr) ? "cmd_backend_jpms_blocked" : "exec_failed",
                        lastErr.getClass().getName().concat(": ").concat(String.valueOf(lastErr.getMessage())));
                return;
            }

            setFieldWithUnsafeFallback(procCls, procObj, "pid", Integer.valueOf(pid), unsafe);
            try {
                Class phImplCls = Class.forName("java.lang.ProcessHandleImpl");
                Method getIntM = phImplCls.getDeclaredMethod("getInternal", Long.TYPE);
                Object ph = invokePrivilegedMethod(getIntM, null, new Object[]{Long.valueOf((long) pid)}, unsafe);
                setFieldWithUnsafeFallback(procCls, procObj, "processHandle", ph, unsafe);
            } catch (Throwable ignored) {}

            Method initStreamsM;
            boolean twoArgs = false;
            try {
                initStreamsM = procCls.getDeclaredMethod("initStreams", int[].class, Boolean.TYPE);
                twoArgs = true;
            } catch (Throwable ignored) {
                initStreamsM = procCls.getDeclaredMethod("initStreams", int[].class);
            }
            try {
                if (twoArgs) invokePrivilegedMethod(initStreamsM, procObj, new Object[]{fds, Boolean.FALSE}, unsafe);
                else invokePrivilegedMethod(initStreamsM, procObj, new Object[]{fds}, unsafe);
            } catch (Throwable t) {
                Throwable cause = (t instanceof InvocationTargetException && t.getCause() != null) ? t.getCause() : t;
                setErr(out, isJpmsBlocked(cause) ? "cmd_backend_jpms_blocked" : "exec_failed",
                        cause.getClass().getName().concat(": ").concat(String.valueOf(cause.getMessage())));
                return;
            }

            collectProcessResult((Process) procObj, resolvedCwd, "fork_and_exec", fallbackReason, timeoutMs, t0, out);
        } catch (Throwable t) {
            Throwable cause = (t instanceof InvocationTargetException && t.getCause() != null) ? t.getCause() : t;
            setErr(out, isJpmsBlocked(cause) ? "cmd_backend_jpms_blocked" : "exec_failed",
                    cause.getClass().getName().concat(": ").concat(String.valueOf(cause.getMessage())));
        }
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

    private static void initProcessImplSyncFields(Class procCls, Object procObj, Object unsafe) {
        try {
            Class lockCls = Class.forName("java.util.concurrent.locks.ReentrantLock");
            Object lockObj = lockCls.newInstance();
            if (setFieldWithUnsafeFallback(procCls, procObj, "lock", lockObj, unsafe)) {
                Object condObj = lockCls.getMethod("newCondition").invoke(lockObj);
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

    private static Object readFieldWithUnsafeFallback(Class cls, Object target, String fieldName, Object unsafe) throws Exception {
        Field f = cls.getDeclaredField(fieldName);
        try {
            f.setAccessible(true);
            return f.get(target);
        } catch (Throwable t) {
            if (unsafe == null) throw new IllegalAccessException("cannot access ".concat(fieldName));
            if (target == null) {
                Object base = unsafe.getClass().getMethod("staticFieldBase", Field.class).invoke(unsafe, f);
                long off = ((Long) unsafe.getClass().getMethod("staticFieldOffset", Field.class).invoke(unsafe, f)).longValue();
                return unsafe.getClass().getMethod("getObject", Object.class, Long.TYPE).invoke(unsafe, base, Long.valueOf(off));
            }
            long off = ((Long) unsafe.getClass().getMethod("objectFieldOffset", Field.class).invoke(unsafe, f)).longValue();
            return unsafe.getClass().getMethod("getObject", Object.class, Long.TYPE).invoke(unsafe, target, Long.valueOf(off));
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
                long off = ((Long) unsafe.getClass().getMethod("objectFieldOffset", Field.class).invoke(unsafe, f)).longValue();
                if (f.getType().equals(Integer.TYPE)) unsafe.getClass().getMethod("putInt", Object.class, Long.TYPE, Integer.TYPE).invoke(unsafe, target, Long.valueOf(off), val);
                else if (f.getType().equals(Long.TYPE)) unsafe.getClass().getMethod("putLong", Object.class, Long.TYPE, Long.TYPE).invoke(unsafe, target, Long.valueOf(off), val);
                else unsafe.getClass().getMethod("putObject", Object.class, Long.TYPE, Object.class).invoke(unsafe, target, Long.valueOf(off), val);
                return true;
            }
        } catch (Throwable ignored) { return false; }
    }

    private static boolean isJpmsBlocked(Throwable t) {
        if (t == null) return false;
        String n = t.getClass().getName();
        return "java.lang.reflect.InaccessibleObjectException".equals(n) || "java.lang.IllegalAccessException".equals(n);
    }

    private static void execWithFfm(String[] argv, String resolvedCwd, int timeoutMs, long t0, String fallbackReason, Map out) {
        String spec = System.getProperty("java.specification.version", "");
        if (spec.startsWith("1.")) spec = spec.substring(2);
        int dot = spec.indexOf('.');
        if (dot > 0) spec = spec.substring(0, dot);
        int specMajor = 11;
        try { specMajor = Integer.parseInt(spec.trim()); } catch (Throwable ignored) {}
        if (specMajor < 22) {
            setErr(out, "cmd_backend_ffm_unavailable", "FFM backend requires JDK 22+ (detected ".concat(String.valueOf(specMajor)).concat(")"));
            return;
        }
        Object arena = null;
        int outReadFd = -1, errReadFd = -1;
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

            Object linker = linkerCls.getMethod("nativeLinker").invoke(null);
            Object defLookup = linkerCls.getMethod("defaultLookup").invoke(linker);
            Method findM = slCls.getMethod("find", String.class);
            Method isPres = optOptCls.getMethod("isPresent");
            Method getM = optOptCls.getMethod("get");
            Object emptyOpts = Array.newInstance(optCls, 0);
            Method downcallM = linkerCls.getMethod("downcallHandle", msCls, fdCls, emptyOpts.getClass());
            Method invokeM = mhCls.getMethod("invokeWithArguments", Object[].class);

            Object ptrL = vlCls.getField("ADDRESS").get(null);
            Object i32L = vlCls.getField("JAVA_INT").get(null);
            Object i64L = vlCls.getField("JAVA_LONG").get(null);
            Object byteL = vlCls.getField("JAVA_BYTE").get(null);
            Object nullSeg = msCls.getField("NULL").get(null);
            Class ofIntCls = Class.forName("java.lang.foreign.ValueLayout$OfInt");
            Class ofPtrCls = Class.forName("java.lang.foreign.AddressLayout");
            Class ofByteCls = Class.forName("java.lang.foreign.ValueLayout$OfByte");

            arena = arenaCls.getMethod("ofConfined").invoke(null);
            Method allocSegM = arenaCls.getMethod("allocate", Long.TYPE, Long.TYPE);
            Method allocStrM = allocCls.getMethod("allocateFrom", String.class);

            Object pipeMh = ffmDowncall(defLookup, findM, isPres, getM, linker, downcallM, fdCls, mlCls, emptyOpts, "pipe", i32L, new Object[]{ptrL});
            Object closeMh = ffmDowncall(defLookup, findM, isPres, getM, linker, downcallM, fdCls, mlCls, emptyOpts, "close", i32L, new Object[]{i32L});
            Object pollMh = ffmDowncall(defLookup, findM, isPres, getM, linker, downcallM, fdCls, mlCls, emptyOpts, "poll", i32L, new Object[]{ptrL, i64L, i32L});
            Object fvaOpt = optCls.getMethod("firstVariadicArg", Integer.TYPE).invoke(null, Integer.valueOf(2));
            Object fcntlOpts = Array.newInstance(optCls, 1);
            Array.set(fcntlOpts, 0, fvaOpt);
            Object fcntlMh = ffmDowncall(defLookup, findM, isPres, getM, linker, downcallM, fdCls, mlCls, fcntlOpts, "fcntl", i32L, new Object[]{i32L, i32L, i32L});

            Object ccsOpt = optCls.getMethod("captureCallState", String[].class).invoke(null, new Object[]{new String[]{"errno"}});
            Object readOpts = Array.newInstance(optCls, 1);
            Array.set(readOpts, 0, ccsOpt);
            Object readMh = ffmDowncall(defLookup, findM, isPres, getM, linker, downcallM, fdCls, mlCls, readOpts, "read", i64L, new Object[]{i32L, ptrL, i64L});
            Object capLayout = optCls.getMethod("captureStateLayout").invoke(null);
            Object capSeg = arenaCls.getMethod("allocate", mlCls).invoke(arena, capLayout);
            Class peCls = Class.forName("java.lang.foreign.MemoryLayout$PathElement");
            Object pe = peCls.getMethod("groupElement", String.class).invoke(null, "errno");
            Object peArr = Array.newInstance(peCls, 1);
            Array.set(peArr, 0, pe);
            long errnoOff = ((Long) mlCls.getMethod("byteOffset", peArr.getClass()).invoke(capLayout, peArr)).longValue();

            Object faInitMh = ffmDowncall(defLookup, findM, isPres, getM, linker, downcallM, fdCls, mlCls, emptyOpts, "posix_spawn_file_actions_init", i32L, new Object[]{ptrL});
            Object faDup2Mh = ffmDowncall(defLookup, findM, isPres, getM, linker, downcallM, fdCls, mlCls, emptyOpts, "posix_spawn_file_actions_adddup2", i32L, new Object[]{ptrL, i32L, i32L});
            Object faCloseMh = ffmDowncall(defLookup, findM, isPres, getM, linker, downcallM, fdCls, mlCls, emptyOpts, "posix_spawn_file_actions_addclose", i32L, new Object[]{ptrL, i32L});
            Object faDestroyMh = ffmDowncall(defLookup, findM, isPres, getM, linker, downcallM, fdCls, mlCls, emptyOpts, "posix_spawn_file_actions_destroy", i32L, new Object[]{ptrL});
            Object spawnMh = ffmDowncall(defLookup, findM, isPres, getM, linker, downcallM, fdCls, mlCls, emptyOpts, "posix_spawnp", i32L, new Object[]{ptrL, ptrL, ptrL, ptrL, ptrL, ptrL});
            Object waitpidMh = ffmDowncall(defLookup, findM, isPres, getM, linker, downcallM, fdCls, mlCls, emptyOpts, "waitpid", i32L, new Object[]{i32L, ptrL, i32L});
            Object killMh = ffmDowncall(defLookup, findM, isPres, getM, linker, downcallM, fdCls, mlCls, emptyOpts, "kill", i32L, new Object[]{i32L, i32L});

            Object faChdirMh = null;
            try { faChdirMh = ffmDowncall(defLookup, findM, isPres, getM, linker, downcallM, fdCls, mlCls, emptyOpts, "posix_spawn_file_actions_addchdir_np", i32L, new Object[]{ptrL, ptrL}); } catch (Throwable ignored) {}
            String[] effArgv = argv;
            if (faChdirMh == null && !resolvedCwd.isEmpty() && argv.length >= 3 && "-c".equals(argv[1])) {
                effArgv = new String[]{argv[0], argv[1], "cd ".concat(shellSingleQuote(resolvedCwd)).concat(" && ").concat(argv[2])};
            }

            Object outPipeSeg = allocSegM.invoke(arena, Long.valueOf(8L), Long.valueOf(4L));
            Object errPipeSeg = allocSegM.invoke(arena, Long.valueOf(8L), Long.valueOf(4L));
            if (((Integer) invokeM.invoke(pipeMh, new Object[]{new Object[]{outPipeSeg}})).intValue() != 0
                    || ((Integer) invokeM.invoke(pipeMh, new Object[]{new Object[]{errPipeSeg}})).intValue() != 0) {
                setErr(out, "exec_failed", "FFM pipe() failed");
                return;
            }
            Method getIntM = msCls.getMethod("get", ofIntCls, Long.TYPE);
            outReadFd = ((Integer) getIntM.invoke(outPipeSeg, i32L, Long.valueOf(0L))).intValue();
            int outWriteFd = ((Integer) getIntM.invoke(outPipeSeg, i32L, Long.valueOf(4L))).intValue();
            errReadFd = ((Integer) getIntM.invoke(errPipeSeg, i32L, Long.valueOf(0L))).intValue();
            int errWriteFd = ((Integer) getIntM.invoke(errPipeSeg, i32L, Long.valueOf(4L))).intValue();

            Object faSeg = allocSegM.invoke(arena, Long.valueOf(256L), Long.valueOf(8L));
            invokeM.invoke(faInitMh, new Object[]{new Object[]{faSeg}});
            boolean faInited = true;
            try {
                invokeM.invoke(faDup2Mh, new Object[]{new Object[]{faSeg, Integer.valueOf(outWriteFd), Integer.valueOf(1)}});
                invokeM.invoke(faDup2Mh, new Object[]{new Object[]{faSeg, Integer.valueOf(errWriteFd), Integer.valueOf(2)}});
                invokeM.invoke(faCloseMh, new Object[]{new Object[]{faSeg, Integer.valueOf(outReadFd)}});
                invokeM.invoke(faCloseMh, new Object[]{new Object[]{faSeg, Integer.valueOf(outWriteFd)}});
                invokeM.invoke(faCloseMh, new Object[]{new Object[]{faSeg, Integer.valueOf(errReadFd)}});
                invokeM.invoke(faCloseMh, new Object[]{new Object[]{faSeg, Integer.valueOf(errWriteFd)}});
                if (faChdirMh != null && !resolvedCwd.isEmpty()) {
                    invokeM.invoke(faChdirMh, new Object[]{new Object[]{faSeg, allocStrM.invoke(arena, resolvedCwd)}});
                }

                long ptrSize = ((Long) mlCls.getMethod("byteSize").invoke(ptrL)).longValue();
                Object argvArrSeg = allocSegM.invoke(arena, Long.valueOf((long) (effArgv.length + 1) * ptrSize), Long.valueOf(ptrSize));
                Method setPtrM = msCls.getMethod("set", ofPtrCls, Long.TYPE, msCls);
                for (int i = 0; i < effArgv.length; i++) {
                    setPtrM.invoke(argvArrSeg, ptrL, Long.valueOf((long) i * ptrSize), allocStrM.invoke(arena, effArgv[i]));
                }
                setPtrM.invoke(argvArrSeg, ptrL, Long.valueOf((long) effArgv.length * ptrSize), nullSeg);

                Object envpSeg = nullSeg;
                try {
                    Object envOpt = findM.invoke(defLookup, "environ");
                    if (Boolean.TRUE.equals(isPres.invoke(envOpt))) {
                        Object envSym = getM.invoke(envOpt);
                        Object envRe = msCls.getMethod("reinterpret", Long.TYPE).invoke(envSym, Long.valueOf(ptrSize));
                        envpSeg = msCls.getMethod("get", ofPtrCls, Long.TYPE).invoke(envRe, ptrL, Long.valueOf(0L));
                    }
                } catch (Throwable ignored) {}

                Object pidSeg = allocSegM.invoke(arena, Long.valueOf(4L), Long.valueOf(4L));
                int spawnRc = ((Integer) invokeM.invoke(spawnMh, new Object[]{new Object[]{
                    pidSeg, allocStrM.invoke(arena, effArgv[0]), faSeg, nullSeg, argvArrSeg, envpSeg
                }})).intValue();
                invokeM.invoke(closeMh, new Object[]{new Object[]{Integer.valueOf(outWriteFd)}});
                invokeM.invoke(closeMh, new Object[]{new Object[]{Integer.valueOf(errWriteFd)}});
                outWriteFd = -1;
                errWriteFd = -1;
                if (spawnRc != 0) {
                    setErr(out, "exec_failed", "posix_spawnp failed with errno=".concat(String.valueOf(spawnRc)));
                    return;
                }
                int pid = ((Integer) getIntM.invoke(pidSeg, i32L, Long.valueOf(0L))).intValue();
                boolean isMac = System.getProperty("os.name", "").toLowerCase(Locale.ENGLISH).indexOf("mac") >= 0;
                int oNonblock = isMac ? 0x0004 : 0x0800;
                int eagainCode = isMac ? 35 : 11;
                setFfmNonBlocking(outReadFd, oNonblock, fcntlMh, invokeM);
                setFfmNonBlocking(errReadFd, oNonblock, fcntlMh, invokeM);

                ByteArrayOutputStream stdBuf = new ByteArrayOutputStream();
                ByteArrayOutputStream errBuf = new ByteArrayOutputStream();
                boolean[] trunc = new boolean[]{false};
                Object readBufSeg = allocSegM.invoke(arena, Long.valueOf(4096L), Long.valueOf(8L));
                Object statusSeg = allocSegM.invoke(arena, Long.valueOf(4L), Long.valueOf(4L));
                Object pollSeg = allocSegM.invoke(arena, Long.valueOf(16L), Long.valueOf(4L));
                Object i16L = vlCls.getField("JAVA_SHORT").get(null);
                Class ofShortCls = Class.forName("java.lang.foreign.ValueLayout$OfShort");
                Method setIntM = msCls.getMethod("set", ofIntCls, Long.TYPE, Integer.TYPE);
                Method setShortM = msCls.getMethod("set", ofShortCls, Long.TYPE, Short.TYPE);
                Method getShortM = msCls.getMethod("get", ofShortCls, Long.TYPE);
                Method toArrayM = msCls.getMethod("toArray", ofByteCls);
                Method sliceM = msCls.getMethod("asSlice", Long.TYPE, Long.TYPE);

                boolean outEof = false, errEof = false, exited = false, timedOut = false;
                long deadline = t0 + timeoutMs;
                int statusVal = 0;
                while (!exited || !outEof || !errEof) {
                    if (!outEof || !errEof) {
                        setIntM.invoke(pollSeg, i32L, Long.valueOf(0L), Integer.valueOf(outEof ? -1 : outReadFd));
                        setShortM.invoke(pollSeg, i16L, Long.valueOf(4L), Short.valueOf((short) 1));
                        setShortM.invoke(pollSeg, i16L, Long.valueOf(6L), Short.valueOf((short) 0));
                        setIntM.invoke(pollSeg, i32L, Long.valueOf(8L), Integer.valueOf(errEof ? -1 : errReadFd));
                        setShortM.invoke(pollSeg, i16L, Long.valueOf(12L), Short.valueOf((short) 1));
                        setShortM.invoke(pollSeg, i16L, Long.valueOf(14L), Short.valueOf((short) 0));
                        int pr = ((Integer) invokeM.invoke(pollMh, new Object[]{new Object[]{pollSeg, Long.valueOf(2L), Integer.valueOf(exited ? 0 : 10)}})).intValue();
                        if (pr > 0 || exited) {
                            short rev0 = ((Short) getShortM.invoke(pollSeg, i16L, Long.valueOf(6L))).shortValue();
                            short rev1 = ((Short) getShortM.invoke(pollSeg, i16L, Long.valueOf(14L))).shortValue();
                            if (!outEof && (exited || (rev0 & 0x19) != 0)) {
                                outEof = drainFfmFdNonBlock(outReadFd, stdBuf, MAX_STDOUT_BYTES, trunc, readBufSeg, readMh, capSeg, getIntM, i32L, errnoOff, eagainCode, invokeM, sliceM, toArrayM, byteL);
                            }
                            if (!errEof && (exited || (rev1 & 0x19) != 0)) {
                                errEof = drainFfmFdNonBlock(errReadFd, errBuf, MAX_STDERR_BYTES, trunc, readBufSeg, readMh, capSeg, getIntM, i32L, errnoOff, eagainCode, invokeM, sliceM, toArrayM, byteL);
                            }
                        }
                    }
                    if (!exited) {
                        int w = ((Integer) invokeM.invoke(waitpidMh, new Object[]{new Object[]{Integer.valueOf(pid), statusSeg, Integer.valueOf(1)}})).intValue();
                        if (w == pid || w < 0) {
                            exited = true;
                            statusVal = ((Integer) getIntM.invoke(statusSeg, i32L, Long.valueOf(0L))).intValue();
                            if (!outEof) outEof = drainFfmFdNonBlock(outReadFd, stdBuf, MAX_STDOUT_BYTES, trunc, readBufSeg, readMh, capSeg, getIntM, i32L, errnoOff, eagainCode, invokeM, sliceM, toArrayM, byteL);
                            if (!errEof) errEof = drainFfmFdNonBlock(errReadFd, errBuf, MAX_STDERR_BYTES, trunc, readBufSeg, readMh, capSeg, getIntM, i32L, errnoOff, eagainCode, invokeM, sliceM, toArrayM, byteL);
                        } else if (System.currentTimeMillis() >= deadline) {
                            timedOut = true;
                            invokeM.invoke(killMh, new Object[]{new Object[]{Integer.valueOf(pid), Integer.valueOf(9)}});
                            invokeM.invoke(waitpidMh, new Object[]{new Object[]{Integer.valueOf(pid), statusSeg, Integer.valueOf(0)}});
                            statusVal = ((Integer) getIntM.invoke(statusSeg, i32L, Long.valueOf(0L))).intValue();
                            if (!outEof) drainFfmFdNonBlock(outReadFd, stdBuf, MAX_STDOUT_BYTES, trunc, readBufSeg, readMh, capSeg, getIntM, i32L, errnoOff, eagainCode, invokeM, sliceM, toArrayM, byteL);
                            if (!errEof) drainFfmFdNonBlock(errReadFd, errBuf, MAX_STDERR_BYTES, trunc, readBufSeg, readMh, capSeg, getIntM, i32L, errnoOff, eagainCode, invokeM, sliceM, toArrayM, byteL);
                            break;
                        }
                    }
                }

                if (timedOut) {
                    setErr(out, "exec_timeout", "command exceeded timeout (".concat(String.valueOf(timeoutMs)).concat(" ms)"));
                    finish(out, t0, resolvedCwd, "ffm", fallbackReason, stdBuf.toByteArray(), errBuf.toByteArray(), trunc[0]);
                    return;
                }
                putStr(out, "ok", "1");
                putStr(out, "exit_code", String.valueOf(decodeWaitStatus(statusVal)));
                finish(out, t0, resolvedCwd, "ffm", fallbackReason, stdBuf.toByteArray(), errBuf.toByteArray(), trunc[0]);
            } finally {
                if (outWriteFd >= 0) try { invokeM.invoke(closeMh, new Object[]{new Object[]{Integer.valueOf(outWriteFd)}}); } catch (Throwable ignored) {}
                if (errWriteFd >= 0) try { invokeM.invoke(closeMh, new Object[]{new Object[]{Integer.valueOf(errWriteFd)}}); } catch (Throwable ignored) {}
                if (outReadFd >= 0) try { invokeM.invoke(closeMh, new Object[]{new Object[]{Integer.valueOf(outReadFd)}}); } catch (Throwable ignored) {}
                if (errReadFd >= 0) try { invokeM.invoke(closeMh, new Object[]{new Object[]{Integer.valueOf(errReadFd)}}); } catch (Throwable ignored) {}
                if (faInited) try { invokeM.invoke(faDestroyMh, new Object[]{new Object[]{faSeg}}); } catch (Throwable ignored) {}
            }
        } catch (Throwable t) {
            Throwable cause = (t instanceof InvocationTargetException && t.getCause() != null) ? t.getCause() : t;
            String cname = cause.getClass().getName();
            if ("java.lang.IllegalCallerException".equals(cname)) {
                setErr(out, "cmd_backend_ffm_unavailable", "FFM native access denied");
            } else {
                setErr(out, "exec_failed", cname.concat(": ").concat(String.valueOf(cause.getMessage())));
            }
        } finally {
            if (arena != null) {
                try { Class.forName("java.lang.foreign.Arena").getMethod("close").invoke(arena); } catch (Throwable ignored) {}
            }
        }
    }

    private static Object ffmDowncall(Object defLookup, Method findM, Method isPres, Method getM,
            Object linker, Method downcallM, Class fdCls, Class mlCls, Object emptyOpts,
            String sym, Object retL, Object[] argLayouts) throws Exception {
        Object opt = findM.invoke(defLookup, sym);
        if (!Boolean.TRUE.equals(isPres.invoke(opt))) throw new NoSuchMethodException("FFM symbol not found: ".concat(sym));
        Object arr = Array.newInstance(mlCls, argLayouts.length);
        for (int i = 0; i < argLayouts.length; i++) Array.set(arr, i, argLayouts[i]);
        Object desc = fdCls.getMethod("of", mlCls, arr.getClass()).invoke(null, retL, arr);
        return downcallM.invoke(linker, getM.invoke(opt), desc, emptyOpts);
    }

    private static void setFfmNonBlocking(int fd, int oNonblock, Object fcntlMh, Method invokeM) {
        if (fd < 0) return;
        try {
            int fl = ((Integer) invokeM.invoke(fcntlMh, new Object[]{new Object[]{Integer.valueOf(fd), Integer.valueOf(3), Integer.valueOf(0)}})).intValue();
            if (fl >= 0) {
                invokeM.invoke(fcntlMh, new Object[]{new Object[]{Integer.valueOf(fd), Integer.valueOf(4), Integer.valueOf(fl | oNonblock)}});
            }
        } catch (Throwable ignored) {}
    }

    private static boolean drainFfmFdNonBlock(int fd, ByteArrayOutputStream dst, int cap, boolean[] trunc,
            Object readBufSeg, Object readMh, Object capSeg, Method getIntM, Object i32L, long errnoOff, int eagainCode,
            Method invokeM, Method sliceM, Method toArrayM, Object byteL) throws Exception {
        while (true) {
            long n = ((Long) invokeM.invoke(readMh, new Object[]{new Object[]{capSeg, Integer.valueOf(fd), readBufSeg, Long.valueOf(4096L)}})).longValue();
            if (n == 0L) return true;
            if (n < 0L) {
                int err = ((Integer) getIntM.invoke(capSeg, i32L, Long.valueOf(errnoOff))).intValue();
                if (err == eagainCode || err == 11 || err == 35 || err == 4) return false;
                return true;
            }
            int rem = cap - dst.size();
            if (rem > 0) {
                Object sl = sliceM.invoke(readBufSeg, Long.valueOf(0L), Long.valueOf(n));
                byte[] chunk = (byte[]) toArrayM.invoke(sl, byteL);
                int w = chunk.length < rem ? chunk.length : rem;
                dst.write(chunk, 0, w);
                if (w < chunk.length) trunc[0] = true;
            } else {
                trunc[0] = true;
            }
        }
    }

    private static void execWithJna(String[] argv, String resolvedCwd, int timeoutMs, long t0, String fallbackReason, Map out) {
        Class nlCls = findActiveJnaClass("com.sun.jna.NativeLibrary");
        Class memCls = findActiveJnaClass("com.sun.jna.Memory");
        Class ptrCls = findActiveJnaClass("com.sun.jna.Pointer");
        if (nlCls == null || memCls == null || ptrCls == null) {
            setErr(out, "cmd_backend_jna_unavailable", "JNA runtime not loaded in JVM");
            return;
        }
        try {
            Object libc = nlCls.getMethod("getInstance", String.class).invoke(null, "c");
            Method gfM = nlCls.getMethod("getFunction", String.class);
            Object pipeFn = gfM.invoke(libc, "pipe");
            Object closeFn = gfM.invoke(libc, "close");
            Object readFn = gfM.invoke(libc, "read");
            Object pollFn = gfM.invoke(libc, "poll");
            Object fcntlFn = null;
            try {
                Class fnTypeCls = findActiveJnaClass("com.sun.jna.Function");
                if (fnTypeCls != null) {
                    int useVarargs = fnTypeCls.getField("USE_VARARGS").getInt(null);
                    Method gfFlagsM = nlCls.getMethod("getFunction", String.class, Integer.TYPE);
                    fcntlFn = gfFlagsM.invoke(libc, "fcntl", Integer.valueOf(useVarargs));
                }
            } catch (Throwable ignored) {}
            if (fcntlFn == null) {
                try { fcntlFn = gfM.invoke(libc, "fcntl"); } catch (Throwable ignored) {}
            }
            Object faInitFn = gfM.invoke(libc, "posix_spawn_file_actions_init");
            Object faDup2Fn = gfM.invoke(libc, "posix_spawn_file_actions_adddup2");
            Object faCloseFn = gfM.invoke(libc, "posix_spawn_file_actions_addclose");
            Object faDestroyFn = gfM.invoke(libc, "posix_spawn_file_actions_destroy");
            Object spawnFn = gfM.invoke(libc, "posix_spawnp");
            Object waitpidFn = gfM.invoke(libc, "waitpid");
            Object killFn = gfM.invoke(libc, "kill");

            Class fnCls = pipeFn.getClass();
            Method invIntM = fnCls.getMethod("invokeInt", Object[].class);
            Method invLongM = fnCls.getMethod("invokeLong", Object[].class);
            Method getIntM = ptrCls.getMethod("getInt", Long.TYPE);
            Method getShortM = ptrCls.getMethod("getShort", Long.TYPE);
            Method setIntM = ptrCls.getMethod("setInt", Long.TYPE, Integer.TYPE);
            Method setShortM = ptrCls.getMethod("setShort", Long.TYPE, Short.TYPE);
            Method getByteArrM = ptrCls.getMethod("getByteArray", Long.TYPE, Integer.TYPE);
            Method setPtrM = ptrCls.getMethod("setPointer", Long.TYPE, ptrCls);
            Method getPtrM = ptrCls.getMethod("getPointer", Long.TYPE);
            Method setStringM = ptrCls.getMethod("setString", Long.TYPE, String.class);
            Constructor memCtor = memCls.getConstructor(Long.TYPE);
            Method memCloseM = memCls.getMethod("close");

            Object envpPtr = null;
            try {
                Object envSym = nlCls.getMethod("getGlobalVariableAddress", String.class).invoke(libc, "environ");
                if (envSym != null) envpPtr = getPtrM.invoke(envSym, Long.valueOf(0L));
            } catch (Throwable ignored) {}

            Object faChdirFn = null;
            try { faChdirFn = gfM.invoke(libc, "posix_spawn_file_actions_addchdir_np"); } catch (Throwable ignored) {}
            String[] effArgv = argv;
            if (faChdirFn == null && !resolvedCwd.isEmpty() && argv.length >= 3 && "-c".equals(argv[1])) {
                effArgv = new String[]{argv[0], argv[1], "cd ".concat(shellSingleQuote(resolvedCwd)).concat(" && ").concat(argv[2])};
            }

            Object outPipe = memCtor.newInstance(Long.valueOf(8L));
            Object errPipe = memCtor.newInstance(Long.valueOf(8L));
            Object faMem = memCtor.newInstance(Long.valueOf(256L));
            Object pidMem = memCtor.newInstance(Long.valueOf(4L));
            Object statusMem = memCtor.newInstance(Long.valueOf(4L));
            Object pollMem = memCtor.newInstance(Long.valueOf(16L));
            Object readBuf = memCtor.newInstance(Long.valueOf(4096L));
            Method getLastErrM = null;
            int ptrSize = 8;
            try {
                Class nCls = findActiveJnaClass("com.sun.jna.Native");
                if (nCls != null) {
                    ptrSize = nCls.getField("POINTER_SIZE").getInt(null);
                    getLastErrM = nCls.getMethod("getLastError");
                }
            } catch (Throwable ignored) {}
            Object argvMem = memCtor.newInstance(Long.valueOf((long) (effArgv.length + 1) * ptrSize));
            List argStrMems = new ArrayList();
            for (int i = 0; i < effArgv.length; i++) {
                String s = effArgv[i];
                Object sm = memCtor.newInstance(Long.valueOf((long) s.getBytes(StandardCharsets.UTF_8).length + 1L));
                setStringM.invoke(sm, Long.valueOf(0L), s);
                argStrMems.add(sm);
                setPtrM.invoke(argvMem, Long.valueOf((long) i * ptrSize), sm);
            }
            setPtrM.invoke(argvMem, Long.valueOf((long) effArgv.length * ptrSize), null);

            int outReadFd = -1, outWriteFd = -1, errReadFd = -1, errWriteFd = -1;
            boolean faInited = false;
            try {
                if (((Integer) invIntM.invoke(pipeFn, new Object[]{new Object[]{outPipe}})).intValue() != 0
                        || ((Integer) invIntM.invoke(pipeFn, new Object[]{new Object[]{errPipe}})).intValue() != 0) {
                    setErr(out, "exec_failed", "JNA pipe() failed");
                    return;
                }
                outReadFd = ((Integer) getIntM.invoke(outPipe, Long.valueOf(0L))).intValue();
                outWriteFd = ((Integer) getIntM.invoke(outPipe, Long.valueOf(4L))).intValue();
                errReadFd = ((Integer) getIntM.invoke(errPipe, Long.valueOf(0L))).intValue();
                errWriteFd = ((Integer) getIntM.invoke(errPipe, Long.valueOf(4L))).intValue();

                invIntM.invoke(faInitFn, new Object[]{new Object[]{faMem}});
                faInited = true;
                invIntM.invoke(faDup2Fn, new Object[]{new Object[]{faMem, Integer.valueOf(outWriteFd), Integer.valueOf(1)}});
                invIntM.invoke(faDup2Fn, new Object[]{new Object[]{faMem, Integer.valueOf(errWriteFd), Integer.valueOf(2)}});
                invIntM.invoke(faCloseFn, new Object[]{new Object[]{faMem, Integer.valueOf(outReadFd)}});
                invIntM.invoke(faCloseFn, new Object[]{new Object[]{faMem, Integer.valueOf(outWriteFd)}});
                invIntM.invoke(faCloseFn, new Object[]{new Object[]{faMem, Integer.valueOf(errReadFd)}});
                invIntM.invoke(faCloseFn, new Object[]{new Object[]{faMem, Integer.valueOf(errWriteFd)}});
                if (faChdirFn != null && !resolvedCwd.isEmpty()) {
                    invIntM.invoke(faChdirFn, new Object[]{new Object[]{faMem, resolvedCwd}});
                }

                int rc = ((Integer) invIntM.invoke(spawnFn, new Object[]{new Object[]{pidMem, effArgv[0], faMem, null, argvMem, envpPtr}})).intValue();
                invIntM.invoke(closeFn, new Object[]{new Object[]{Integer.valueOf(outWriteFd)}});
                invIntM.invoke(closeFn, new Object[]{new Object[]{Integer.valueOf(errWriteFd)}});
                outWriteFd = -1;
                errWriteFd = -1;
                if (rc != 0) {
                    setErr(out, "exec_failed", "JNA posix_spawnp failed rc=".concat(String.valueOf(rc)));
                    return;
                }
                int pid = ((Integer) getIntM.invoke(pidMem, Long.valueOf(0L))).intValue();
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
                    if (!outEof || !errEof) {
                        setIntM.invoke(pollMem, Long.valueOf(0L), Integer.valueOf(outEof ? -1 : outReadFd));
                        setShortM.invoke(pollMem, Long.valueOf(4L), Short.valueOf((short) 1));
                        setShortM.invoke(pollMem, Long.valueOf(6L), Short.valueOf((short) 0));
                        setIntM.invoke(pollMem, Long.valueOf(8L), Integer.valueOf(errEof ? -1 : errReadFd));
                        setShortM.invoke(pollMem, Long.valueOf(12L), Short.valueOf((short) 1));
                        setShortM.invoke(pollMem, Long.valueOf(14L), Short.valueOf((short) 0));
                        int pr = ((Integer) invIntM.invoke(pollFn, new Object[]{new Object[]{pollMem, Long.valueOf(2L), Integer.valueOf(exited ? 0 : 10)}})).intValue();
                        if (pr > 0) {
                            short rev0 = ((Short) getShortM.invoke(pollMem, Long.valueOf(6L))).shortValue();
                            short rev1 = ((Short) getShortM.invoke(pollMem, Long.valueOf(14L))).shortValue();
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
                        int w = ((Integer) invIntM.invoke(waitpidFn, new Object[]{new Object[]{Integer.valueOf(pid), statusMem, Integer.valueOf(1)}})).intValue();
                        if (w == pid || w < 0) {
                            exited = true;
                            postExitDeadline = System.currentTimeMillis() + 200L;
                            statusVal = ((Integer) getIntM.invoke(statusMem, Long.valueOf(0L))).intValue();
                        } else if (System.currentTimeMillis() >= deadline) {
                            timedOut = true;
                            invIntM.invoke(killFn, new Object[]{new Object[]{Integer.valueOf(pid), Integer.valueOf(9)}});
                            invIntM.invoke(waitpidFn, new Object[]{new Object[]{Integer.valueOf(pid), statusMem, Integer.valueOf(0)}});
                            statusVal = ((Integer) getIntM.invoke(statusMem, Long.valueOf(0L))).intValue();
                            for (int d = 0; d < 64 && (!outEof || !errEof); d++) {
                                setIntM.invoke(pollMem, Long.valueOf(0L), Integer.valueOf(outEof ? -1 : outReadFd));
                                setShortM.invoke(pollMem, Long.valueOf(4L), Short.valueOf((short) 1));
                                setShortM.invoke(pollMem, Long.valueOf(6L), Short.valueOf((short) 0));
                                setIntM.invoke(pollMem, Long.valueOf(8L), Integer.valueOf(errEof ? -1 : errReadFd));
                                setShortM.invoke(pollMem, Long.valueOf(12L), Short.valueOf((short) 1));
                                setShortM.invoke(pollMem, Long.valueOf(14L), Short.valueOf((short) 0));
                                int dr = ((Integer) invIntM.invoke(pollFn, new Object[]{new Object[]{pollMem, Long.valueOf(2L), Integer.valueOf(0)}})).intValue();
                                if (dr <= 0) break;
                                short r0 = ((Short) getShortM.invoke(pollMem, Long.valueOf(6L))).shortValue();
                                short r1 = ((Short) getShortM.invoke(pollMem, Long.valueOf(14L))).shortValue();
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

                if (timedOut) {
                    setErr(out, "exec_timeout", "command exceeded timeout (".concat(String.valueOf(timeoutMs)).concat(" ms)"));
                    finish(out, t0, resolvedCwd, "jna", fallbackReason, stdBuf.toByteArray(), errBuf.toByteArray(), trunc[0]);
                    return;
                }
                putStr(out, "ok", "1");
                putStr(out, "exit_code", String.valueOf(decodeWaitStatus(statusVal)));
                finish(out, t0, resolvedCwd, "jna", fallbackReason, stdBuf.toByteArray(), errBuf.toByteArray(), trunc[0]);
            } finally {
                if (outWriteFd >= 0) try { invIntM.invoke(closeFn, new Object[]{new Object[]{Integer.valueOf(outWriteFd)}}); } catch (Throwable ignored) {}
                if (errWriteFd >= 0) try { invIntM.invoke(closeFn, new Object[]{new Object[]{Integer.valueOf(errWriteFd)}}); } catch (Throwable ignored) {}
                if (outReadFd >= 0) try { invIntM.invoke(closeFn, new Object[]{new Object[]{Integer.valueOf(outReadFd)}}); } catch (Throwable ignored) {}
                if (errReadFd >= 0) try { invIntM.invoke(closeFn, new Object[]{new Object[]{Integer.valueOf(errReadFd)}}); } catch (Throwable ignored) {}
                if (faInited) try { invIntM.invoke(faDestroyFn, new Object[]{new Object[]{faMem}}); } catch (Throwable ignored) {}
                try { memCloseM.invoke(outPipe); } catch (Throwable ignored) {}
                try { memCloseM.invoke(errPipe); } catch (Throwable ignored) {}
                try { memCloseM.invoke(faMem); } catch (Throwable ignored) {}
                try { memCloseM.invoke(pidMem); } catch (Throwable ignored) {}
                try { memCloseM.invoke(statusMem); } catch (Throwable ignored) {}
                try { memCloseM.invoke(pollMem); } catch (Throwable ignored) {}
                try { memCloseM.invoke(readBuf); } catch (Throwable ignored) {}
                try { memCloseM.invoke(argvMem); } catch (Throwable ignored) {}
                for (int i = 0; i < argStrMems.size(); i++) {
                    try { memCloseM.invoke(argStrMems.get(i)); } catch (Throwable ignored) {}
                }
            }
        } catch (Throwable t) {
            setErr(out, "exec_failed", t.getClass().getName().concat(": ").concat(String.valueOf(t.getMessage())));
        }
    }

    private static boolean setJnaNonBlocking(int fd, int oNonblock, Object fcntlFn, Method invIntM) {
        if (fd < 0 || fcntlFn == null) return false;
        try {
            int fl = ((Integer) invIntM.invoke(fcntlFn, new Object[]{new Object[]{Integer.valueOf(fd), Integer.valueOf(3), Integer.valueOf(0)}})).intValue();
            if (fl < 0) return false;
            int rc = ((Integer) invIntM.invoke(fcntlFn, new Object[]{new Object[]{Integer.valueOf(fd), Integer.valueOf(4), new Integer(fl | oNonblock)}})).intValue();
            if (rc < 0) return false;
            int flAfter = ((Integer) invIntM.invoke(fcntlFn, new Object[]{new Object[]{Integer.valueOf(fd), Integer.valueOf(3), Integer.valueOf(0)}})).intValue();
            return flAfter >= 0 && (flAfter & oNonblock) != 0;
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static boolean drainJnaFdNonBlock(int fd, ByteArrayOutputStream dst, int cap, boolean[] trunc, boolean loopAll,
            Object readFn, Method invLongM, Object readBuf, Method getByteArrM, Method getLastErrM) throws Exception {
        while (true) {
            long n = ((Long) invLongM.invoke(readFn, new Object[]{new Object[]{Integer.valueOf(fd), readBuf, Long.valueOf(4096L)}})).longValue();
            if (n == 0L) return true;
            if (n < 0L) {
                int err = getLastErrM != null ? ((Integer) getLastErrM.invoke(null)).intValue() : 11;
                if (err == 11 || err == 35 || err == 4) return false;
                return true;
            }
            int rem = cap - dst.size();
            if (rem > 0) {
                byte[] chunk = (byte[]) getByteArrM.invoke(readBuf, Long.valueOf(0L), Integer.valueOf((int) n));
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
            CmdExecPlugin_j11_unix.class.getClassLoader(),
            ClassLoader.getSystemClassLoader()
        };
        for (int i = 0; i < loaders.length; i++) {
            if (loaders[i] == null) continue;
            try { return Class.forName(name, false, loaders[i]); } catch (Throwable ignored) {}
        }
        return null;
    }

    private static int decodeWaitStatus(int status) {
        if ((status & 0x7f) == 0) return (status >>> 8) & 0xff;
        return 128 + (status & 0x7f);
    }

    private static String shellSingleQuote(String s) {
        return "'".concat(s.replace("'", "'\"'\"'")).concat("'");
    }

    private static byte[] toCString(String s) {
        byte[] b = (s == null ? "" : s).getBytes(StandardCharsets.UTF_8);
        byte[] out = new byte[b.length + 1];
        System.arraycopy(b, 0, out, 0, b.length);
        return out;
    }

    private static Thread startPump(CmdExecPlugin_j11_unix r) {
        Thread t = new Thread(r, "proc-io-pump");
        t.setDaemon(true);
        t.start();
        return t;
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
        return "cd".equals(cmd) || (cmd.startsWith("cd ") && !cmd.contains("&&") && !cmd.contains("||")
                && cmd.indexOf(';') < 0 && cmd.indexOf('|') < 0 && cmd.indexOf('\n') < 0);
    }

    private static String extractCdTarget(String cmd) {
        if (cmd.length() <= 2) return "";
        String t = cmd.substring(2).strip();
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
