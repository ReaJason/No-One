import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.InputStream;
import java.lang.reflect.Method;
import java.util.ArrayList;
import java.util.Hashtable;
import java.util.List;
import java.util.Map;
import java.util.Iterator;

/**
 * Official Command Execution Plugin (cmd.exec v1.0.0) for Java 5+ (bytecode 49.0).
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

    private static void runExec(Hashtable args, Hashtable out) {
        long t0 = System.currentTimeMillis();
        String cmd = argStr(args, "cmd", "").trim();
        if (cmd.length() == 0) {
            setErr(out, "invalid_command", "command is required");
            return;
        }
        String cwdArg = argStr(args, "cwd", "").trim();
        String shell = argStr(args, "shell", "auto").trim().toLowerCase();
        int timeoutMs = argInt(args, "timeout_ms", DEFAULT_TIMEOUT_MS);
        if (timeoutMs < 500) timeoutMs = 500;
        if (timeoutMs > MAX_TIMEOUT_MS) timeoutMs = MAX_TIMEOUT_MS;

        File cwdFile = resolveCwd(cwdArg);
        if (cwdFile == null || !cwdFile.exists() || !cwdFile.isDirectory()) {
            setErr(out, "invalid_cwd", "working directory does not exist: " + cwdArg);
            return;
        }
        String resolvedCwd = safeCanonical(cwdFile);

        // Handle standalone "cd <dir>" cleanly so interactive terminal cwd persists.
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

        boolean isWin = System.getProperty("os.name", "").toLowerCase().indexOf("win") >= 0;
        List argv = buildCommand(cmd, shell, isWin);
        Process proc = null;
        InputStream inStd = null;
        InputStream inErr = null;
        try {
            ProcessBuilder pb = new ProcessBuilder(argv);
            pb.directory(cwdFile);
            proc = pb.start();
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
                putStr(out, "backend", "ProcessBuilder");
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
            putStr(out, "backend", "ProcessBuilder");
            putNativeCharset(out);
            putStr(out, "duration_ms", String.valueOf(System.currentTimeMillis() - t0));
            putStr(out, "truncated", truncated ? "1" : "0");
        } catch (Throwable t) {
            if (proc != null && !isProcessExited(proc)) {
                destroyProcess(proc);
            }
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
        if (!(v instanceof byte[])) return def;
        byte[] b = (byte[]) v;
        if (b.length == 0) return def;
        try { return new String(b, "UTF-8"); } catch (Throwable ignored) { return new String(b); }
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
