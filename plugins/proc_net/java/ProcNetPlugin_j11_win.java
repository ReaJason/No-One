import java.io.ByteArrayOutputStream;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.util.Hashtable;
import java.util.Iterator;
import java.util.Locale;
import java.util.Map;
import java.util.Optional;
import java.util.concurrent.TimeUnit;
import java.util.zip.GZIPOutputStream;

@SuppressWarnings({"rawtypes", "unchecked"})
public final class ProcNetPlugin_j11_win implements Runnable {

    private static final int MAX_PROCS = 2048;
    private static final int MAX_CMD_BYTES = 256 * 1024;
    private static final int MAX_CMDLINE_CHARS = 4096;
    private static final int MAX_PROC_TEXT_CHARS = 2 * 1024 * 1024;

    private InputStream src;
    private ByteArrayOutputStream dst;

    public ProcNetPlugin_j11_win() {}

    private ProcNetPlugin_j11_win(InputStream src, ByteArrayOutputStream dst) {
        this.src = src;
        this.dst = dst;
    }

    public void run() {
        byte[] buf = new byte[4096];
        try {
            int n;
            while ((n = src.read(buf)) != -1) {
                int rem = MAX_CMD_BYTES - dst.size();
                if (rem > 0) dst.write(buf, 0, Math.min(n, rem));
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
        if ("exec".equals(action) && ctx.length >= 3 && ctx[1] instanceof Map && ctx[2] instanceof Map) {
            runCollect((Map) ctx[1], (Map) ctx[2], !(ctx[2] instanceof Hashtable));
            return true;
        }
        return false;
    }

    private static void runCollect(Map args, Map out, boolean nativeTypes) {
        long t0 = System.currentTimeMillis();
        String mode = argStr(args, "m", "all").strip().toLowerCase(Locale.ROOT);
        if (!"proc".equals(mode) && !"net".equals(mode)) mode = "all";
        int timeoutMs = Math.max(1000, Math.min(20000, argInt(args, "t", 8000)));
        boolean wantProc = !"net".equals(mode);
        boolean wantNet = !"proc".equals(mode);

        String pf = "", nf = "", backend = "j11-ph+netstat";
        String procText = "", netText = "", pw = "", nw = "";
        boolean[] truncFlag = new boolean[]{false};

        try {
            if (wantProc) {
                procText = collectProcessHandles(truncFlag);
                if (!procText.isEmpty()) {
                    pf = "wm";
                } else {
                    pf = "wt";
                    backend = "win-cmd";
                    String[] r = execCmd(new String[]{"cmd.exe", "/c", "tasklist /FO CSV /NH"}, timeoutMs);
                    if (r[1] != null) pw = r[1];
                    else procText = r[0];
                }
            }
            if (wantNet) {
                nf = "wn";
                String[] r = execCmd(new String[]{"cmd.exe", "/c", "netstat -ano"}, timeoutMs);
                if (r[1] != null) nw = r[1];
                else netText = filterNetstat(r[0]);
            }
        } catch (Throwable t) {
            setErr(out, nativeTypes, "collect_failed", t.getClass().getSimpleName().concat(": ").concat(String.valueOf(t.getMessage())));
            return;
        }

        if ((!wantProc || (procText.isEmpty() && !pw.isEmpty())) && (!wantNet || (netText.isEmpty() && !nw.isEmpty()))) {
            setErr(out, nativeTypes, "collect_failed", !pw.isEmpty() ? pw : nw);
            return;
        }

        byte[] pBytes = procText.getBytes(StandardCharsets.UTF_8);
        byte[] nBytes = netText.getBytes(StandardCharsets.UTF_8);
        String zFlag = "0";
        if (pBytes.length + nBytes.length > 512) {
            byte[] zp = pBytes.length > 0 ? gzipBytes(pBytes) : pBytes;
            byte[] zn = nBytes.length > 0 ? gzipBytes(nBytes) : nBytes;
            if (zp != null && zn != null && (zp.length + zn.length < pBytes.length + nBytes.length)) {
                pBytes = zp;
                nBytes = zn;
                zFlag = "g";
            }
        }

        putStr(out, nativeTypes, "ok", "1");
        putStr(out, nativeTypes, "os", "windows");
        putStr(out, nativeTypes, "pf", pf);
        putStr(out, nativeTypes, "nf", nf);
        out.put("p", pBytes);
        out.put("n", nBytes);
        putStr(out, nativeTypes, "z", zFlag);
        putStr(out, nativeTypes, "b", backend);
        putStr(out, nativeTypes, "ms", String.valueOf(System.currentTimeMillis() - t0));
        if (truncFlag[0]) putStr(out, nativeTypes, "tr", "1");
        if (!pw.isEmpty()) putStr(out, nativeTypes, "pw", pw);
        if (!nw.isEmpty()) putStr(out, nativeTypes, "nw", nw);
    }

    private static String collectProcessHandles(boolean[] truncFlag) {
        StringBuilder sb = new StringBuilder();
        int count = 0;
        try {
            for (Iterator it = ProcessHandle.allProcesses().iterator(); it.hasNext();) {
                ProcessHandle ph = (ProcessHandle) it.next();
                long pid = ph.pid();
                if (pid < 0L) continue;
                if (count >= MAX_PROCS || sb.length() >= MAX_PROC_TEXT_CHARS) {
                    truncFlag[0] = true;
                    break;
                }
                long ppid = 0L;
                try {
                    Optional p = ph.parent();
                    if (p.isPresent()) ppid = ((ProcessHandle) p.get()).pid();
                } catch (Throwable ignored) {}
                String exe = "", cmd = "";
                try {
                    ProcessHandle.Info info = ph.info();
                    exe = (String) info.command().orElse("");
                    cmd = (String) info.commandLine().orElse("");
                    if (cmd.isEmpty() && !exe.isEmpty()) {
                        Optional args = info.arguments();
                        cmd = (args.isPresent() && ((String[]) args.get()).length > 0)
                                ? exe.concat(" ").concat(String.join(" ", (String[]) args.get())) : exe;
                    }
                } catch (Throwable ignored) {}
                String name = baseName(exe);
                if (name.isEmpty()) name = baseName(firstToken(cmd));
                if (name.isEmpty() && pid == 4L) name = "System";
                if (cmd.length() > MAX_CMDLINE_CHARS) cmd = cmd.substring(0, MAX_CMDLINE_CHARS);
                sb.append(pid).append('\t').append(ppid).append("\t0\t")
                    .append(cleanTab(name)).append('\t').append(cleanTab(cmd)).append('\n');
                count++;
            }
        } catch (Throwable ignored) {
            return "";
        }
        return count > 0 ? sb.toString() : "";
    }

    private static String firstToken(String cmd) {
        String s = cmd.strip();
        if (s.isEmpty()) return "";
        if (s.charAt(0) == '"') {
            int end = s.indexOf('"', 1);
            return end > 1 ? s.substring(1, end) : s.substring(1);
        }
        int sp = s.indexOf(' ');
        return sp > 0 ? s.substring(0, sp) : s;
    }

    private static String baseName(String p) {
        if (p == null || p.isEmpty()) return "";
        int idx = Math.max(p.lastIndexOf('\\'), p.lastIndexOf('/'));
        return idx >= 0 ? p.substring(idx + 1) : p;
    }

    private static String cleanTab(String s) {
        return s.replace('\t', ' ').replace('\r', ' ').replace('\n', ' ');
    }

    private static String[] execCmd(String[] argv, int timeoutMs) {
        Process proc = null;
        try {
            proc = new ProcessBuilder(argv).redirectErrorStream(true).start();
            try { proc.getOutputStream().close(); } catch (Throwable ignored) {}
            ByteArrayOutputStream buf = new ByteArrayOutputStream();
            Thread reader = new Thread(new ProcNetPlugin_j11_win(proc.getInputStream(), buf));
            reader.setDaemon(true);
            reader.start();
            if (!proc.waitFor(timeoutMs, TimeUnit.MILLISECONDS)) {
                killTree(proc);
                try { proc.getInputStream().close(); } catch (Throwable ignored) {}
                return new String[]{"", "command timed out"};
            }
            reader.join(200L);
            return new String[]{new String(buf.toByteArray(), StandardCharsets.UTF_8), null};
        } catch (Throwable t) {
            if (proc != null) killTree(proc);
            return new String[]{"", t.getClass().getSimpleName().concat(": ").concat(String.valueOf(t.getMessage()))};
        }
    }

    private static void killTree(Process proc) {
        try {
            for (Iterator it = proc.toHandle().descendants().iterator(); it.hasNext();) {
                try { ((ProcessHandle) it.next()).destroyForcibly(); } catch (Throwable ignored) {}
            }
        } catch (Throwable ignored) {}
        try {
            if (proc.isAlive()) proc.destroyForcibly();
        } catch (Throwable ignored) {}
    }

    private static String filterNetstat(String raw) {
        StringBuilder sb = new StringBuilder();
        for (String line : raw.split("\n")) {
            String l = line.strip();
            if (l.startsWith("TCP") || l.startsWith("UDP")) sb.append(l).append('\n');
        }
        return sb.toString();
    }

    private static byte[] gzipBytes(byte[] src) {
        GZIPOutputStream gz = null;
        try {
            ByteArrayOutputStream bos = new ByteArrayOutputStream();
            gz = new GZIPOutputStream(bos);
            gz.write(src);
            gz.close();
            gz = null;
            return bos.toByteArray();
        } catch (Throwable ignored) {
            return null;
        } finally {
            if (gz != null) { try { gz.close(); } catch (Throwable ignored) {} }
        }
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
        Object v = args.get(key);
        if (v instanceof Number) return ((Number) v).intValue();
        String s = argStr(args, key, "").strip();
        if (s.isEmpty()) return def;
        try { return Integer.parseInt(s); } catch (Throwable ignored) { return def; }
    }

    private static void putStr(Map out, boolean nativeTypes, String key, String val) {
        out.put(key, nativeTypes ? val : val.getBytes(StandardCharsets.UTF_8));
    }

    private static void setErr(Map out, boolean nativeTypes, String code, String msg) {
        putStr(out, nativeTypes, "ok", "0");
        putStr(out, nativeTypes, "error_code", code);
        putStr(out, nativeTypes, "error_message", msg != null ? msg : code);
    }
}
