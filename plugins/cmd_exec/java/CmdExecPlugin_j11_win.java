import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.util.Hashtable;
import java.util.Iterator;
import java.util.Map;
import java.util.concurrent.TimeUnit;

@SuppressWarnings({"rawtypes", "unchecked"})
public final class CmdExecPlugin_j11_win implements Runnable {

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

    private static void runExec(Map args, Map out) {
        long t0 = System.currentTimeMillis();
        String cmd = argStr(args, "cmd", "").strip();
        if (cmd.isEmpty()) {
            setErr(out, "invalid_command", "command is required");
            return;
        }
        String cwdArg = argStr(args, "cwd", "").strip();
        String shell = argStr(args, "shell", "auto").strip();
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
        execProcess(argv, cwdFile, resolvedCwd, timeoutMs, t0, out);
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
            finish(out, t0, resolvedCwd, "builtin-cd", empty, "cd: no such directory: ".concat(target).concat("\n").getBytes(StandardCharsets.UTF_8), false);
        } else {
            putStr(out, "exit_code", "0");
            finish(out, t0, safeCanonical(nextDir), "builtin-cd", empty, empty, false);
        }
    }

    private static void execProcess(String[] argv, File cwdFile, String resolvedCwd, int timeoutMs, long t0, Map out) {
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
            CmdExecPlugin_j11_win pOut = new CmdExecPlugin_j11_win(inStd, stdBuf, 262144);
            CmdExecPlugin_j11_win pErr = new CmdExecPlugin_j11_win(inErr, errBuf, 131072);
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
            boolean trunc = pOut.overflow || pErr.overflow || stdBytes.length >= 262144 || errBytes.length >= 131072;
            if (timedOut) {
                setErr(out, "exec_timeout", "command exceeded timeout (".concat(String.valueOf(timeoutMs)).concat(" ms)"));
                finish(out, t0, resolvedCwd, "ProcessBuilder", stdBytes, errBytes, trunc);
                return;
            }

            putStr(out, "ok", "1");
            putStr(out, "exit_code", String.valueOf(proc.exitValue()));
            finish(out, t0, resolvedCwd, "ProcessBuilder", stdBytes, errBytes, trunc);
        } catch (Throwable t) {
            if (proc != null) killProcessTree(proc);
            if (inStd != null) closeStreamAsync(inStd);
            if (inErr != null) closeStreamAsync(inErr);
            setErr(out, "exec_failed", String.valueOf(t));
        }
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

    private static void finish(Map out, long t0, String cwd, String backend, byte[] std, byte[] err, boolean trunc) {
        out.put("stdout", std);
        out.put("stderr", err);
        putStr(out, "cwd", cwd);
        putStr(out, "backend", backend);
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
