import java.io.ByteArrayOutputStream;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.util.Hashtable;
import java.util.Locale;
import java.util.Map;
import java.util.concurrent.TimeUnit;
import java.util.zip.GZIPOutputStream;

public final class ProcNetPlugin_j8_win implements Runnable {

    private static final int DEF_TIMEOUT_MS = 8000;
    private static final int MAX_TIMEOUT_MS = 20000;
    private static final int MAX_CMD_BYTES = 256 * 1024;

    private InputStream src;
    private ByteArrayOutputStream dst;

    public ProcNetPlugin_j8_win() {}

    private ProcNetPlugin_j8_win(InputStream src, ByteArrayOutputStream dst) {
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

    @SuppressWarnings("unchecked")
    public boolean equals(Object obj) {
        if (obj == this) return true;
        if (!(obj instanceof Object[])) return false;
        Object[] ctx = (Object[]) obj;
        if (ctx.length < 1 || !(ctx[0] instanceof String)) return false;
        String action = (String) ctx[0];
        if ("close".equals(action)) return true;
        if ("exec".equals(action) && ctx.length >= 3 && ctx[1] instanceof Map && ctx[2] instanceof Map) {
            runCollect((Map<?, ?>) ctx[1], (Map<Object, Object>) ctx[2], !(ctx[2] instanceof Hashtable));
            return true;
        }
        return false;
    }

    private static void runCollect(Map<?, ?> args, Map<Object, Object> out, boolean nativeTypes) {
        long t0 = System.currentTimeMillis();
        String mode = argStr(args, "m", "all").trim().toLowerCase(Locale.ROOT);
        if (!"proc".equals(mode) && !"net".equals(mode)) mode = "all";
        int timeoutMs = Math.max(1000, Math.min(MAX_TIMEOUT_MS, argInt(args, "t", DEF_TIMEOUT_MS)));
        boolean wantProc = !"net".equals(mode);
        boolean wantNet = !"proc".equals(mode);

        String pf = "", nf = "", procText = "", netText = "", pw = "", nw = "";

        try {
            if (wantProc) {
                pf = "wt";
                String[] r = execCmd(new String[]{"cmd.exe", "/c", "tasklist /FO CSV /NH"}, timeoutMs);
                if (r[1] != null) pw = r[1];
                else procText = r[0];
            }
            if (wantNet) {
                nf = "wn";
                String[] r = execCmd(new String[]{"cmd.exe", "/c", "netstat -ano"}, timeoutMs);
                if (r[1] != null) nw = r[1];
                else netText = filterNetstat(r[0]);
            }
        } catch (Throwable t) {
            setErr(out, nativeTypes, "collect_failed", t.getClass().getSimpleName() + ": " + t.getMessage());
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
        putStr(out, nativeTypes, "b", "win-cmd");
        putStr(out, nativeTypes, "ms", Long.toString(System.currentTimeMillis() - t0));
        if (!pw.isEmpty()) putStr(out, nativeTypes, "pw", pw);
        if (!nw.isEmpty()) putStr(out, nativeTypes, "nw", nw);
    }

    private static String[] execCmd(String[] argv, int timeoutMs) {
        Process proc = null;
        try {
            proc = new ProcessBuilder(argv).redirectErrorStream(true).start();
            try { proc.getOutputStream().close(); } catch (Throwable ignored) {}
            ByteArrayOutputStream buf = new ByteArrayOutputStream();
            Thread reader = new Thread(new ProcNetPlugin_j8_win(proc.getInputStream(), buf));
            reader.setDaemon(true);
            reader.start();
            if (!proc.waitFor(timeoutMs, TimeUnit.MILLISECONDS)) {
                if (proc.isAlive()) proc.destroyForcibly();
                try { proc.getInputStream().close(); } catch (Throwable ignored) {}
                return new String[]{"", "command timed out"};
            }
            reader.join(200L);
            return new String[]{new String(buf.toByteArray(), StandardCharsets.UTF_8), null};
        } catch (Throwable t) {
            if (proc != null && proc.isAlive()) {
                try { proc.destroyForcibly(); } catch (Throwable ignored) {}
            }
            return new String[]{"", t.getClass().getSimpleName() + ": " + t.getMessage()};
        }
    }

    private static String filterNetstat(String raw) {
        StringBuilder sb = new StringBuilder();
        for (String line : raw.split("\n")) {
            String l = line.trim();
            if (l.startsWith("TCP") || l.startsWith("UDP")) sb.append(l).append('\n');
        }
        return sb.toString();
    }

    private static byte[] gzipBytes(byte[] src) {
        try {
            ByteArrayOutputStream bos = new ByteArrayOutputStream();
            try (GZIPOutputStream gz = new GZIPOutputStream(bos)) {
                gz.write(src);
            }
            return bos.toByteArray();
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static String argStr(Map<?, ?> args, String key, String def) {
        Object v = args.get(key);
        if (v == null) return def;
        if (v instanceof byte[]) {
            byte[] b = (byte[]) v;
            return b.length == 0 ? def : new String(b, StandardCharsets.UTF_8);
        }
        String s = String.valueOf(v);
        return s.isEmpty() ? def : s;
    }

    private static int argInt(Map<?, ?> args, String key, int def) {
        Object v = args.get(key);
        if (v instanceof Number) return ((Number) v).intValue();
        String s = argStr(args, key, "").trim();
        if (s.isEmpty()) return def;
        try { return Integer.parseInt(s); } catch (Throwable ignored) { return def; }
    }

    private static void putStr(Map<Object, Object> out, boolean nativeTypes, String key, String val) {
        out.put(key, nativeTypes ? val : val.getBytes(StandardCharsets.UTF_8));
    }

    private static void setErr(Map<Object, Object> out, boolean nativeTypes, String code, String msg) {
        putStr(out, nativeTypes, "ok", "0");
        putStr(out, nativeTypes, "error_code", code);
        putStr(out, nativeTypes, "error_message", msg != null ? msg : code);
    }
}
