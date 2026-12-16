import java.io.ByteArrayOutputStream;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.nio.file.DirectoryStream;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.Paths;
import java.util.ArrayList;
import java.util.HashMap;
import java.util.HashSet;
import java.util.Hashtable;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import java.util.zip.GZIPOutputStream;

public final class ProcNetPlugin_j8_linux {

    private static final int MAX_PROCS = 2048;
    private static final int MAX_PORTS = 4096;
    private static final int MAX_CMDLINE_BYTES = 4096;
    private static final int MAX_PROC_TEXT_CHARS = 2 * 1024 * 1024;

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
        boolean wantProc = !"net".equals(mode);
        boolean wantNet = !"proc".equals(mode);

        boolean[] truncFlag = new boolean[]{false};
        String[] parts;
        try {
            parts = collectLinuxProc(wantProc, wantNet, truncFlag);
        } catch (Throwable t) {
            setErr(out, nativeTypes, "collect_failed", t.getClass().getSimpleName() + ": " + t.getMessage());
            return;
        }

        byte[] pBytes = parts[0].getBytes(StandardCharsets.UTF_8);
        byte[] nBytes = parts[1].getBytes(StandardCharsets.UTF_8);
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
        putStr(out, nativeTypes, "os", "linux");
        putStr(out, nativeTypes, "pf", wantProc ? "lp" : "");
        putStr(out, nativeTypes, "nf", wantNet ? "ln" : "");
        out.put("p", pBytes);
        out.put("n", nBytes);
        if (!parts[2].isEmpty()) putStr(out, nativeTypes, "u", parts[2]);
        putStr(out, nativeTypes, "z", zFlag);
        putStr(out, nativeTypes, "b", "procfs");
        putStr(out, nativeTypes, "ms", Long.toString(System.currentTimeMillis() - t0));
        if (truncFlag[0]) putStr(out, nativeTypes, "tr", "1");
    }

    private static String[] collectLinuxProc(boolean wantProc, boolean wantNet, boolean[] truncFlag) throws Exception {
        List<String[]> netRows = new ArrayList<>();
        Set<String> needInodes = new HashSet<>();
        if (wantNet) {
            String[][] files = {
                {"t", "/proc/net/tcp"},
                {"t6", "/proc/net/tcp6"},
                {"u", "/proc/net/udp"},
                {"u6", "/proc/net/udp6"}
            };
            for (String[] f : files) {
                String raw = readTextFile(Paths.get(f[1]), 512 * 1024);
                if (raw.isEmpty()) continue;
                String[] lines = raw.split("\n");
                for (int i = 1; i < lines.length; i++) {
                    String line = lines[i].trim();
                    if (line.isEmpty()) continue;
                    String[] cols = line.split("\\s+");
                    if (cols.length < 10) continue;
                    if (netRows.size() >= MAX_PORTS) { truncFlag[0] = true; break; }
                    String inode = cols[9];
                    netRows.add(new String[]{f[0], cols[1], cols[2], cols[3], inode});
                    if (!"0".equals(inode)) needInodes.add(inode);
                }
            }
        }

        Map<String, String> inodeToPid = new HashMap<>();
        Set<String> usedUids = new HashSet<>();
        StringBuilder procSb = new StringBuilder();
        int procCount = 0;

        try (DirectoryStream<Path> procStream = Files.newDirectoryStream(Paths.get("/proc"))) {
            for (Path dir : procStream) {
                Path fn = dir.getFileName();
                if (fn == null) continue;
                String pid = fn.toString();
                if (!isDigits(pid)) continue;
                if (wantProc) {
                    if (procCount < MAX_PROCS && procSb.length() < MAX_PROC_TEXT_CHARS) {
                        String st = readTextFile(dir.resolve("status"), 2048);
                        if (!st.isEmpty()) {
                            String name = "", state = "", ppid = "0", uid = "", rss = "0";
                            for (String l : st.split("\n")) {
                                if (l.startsWith("Name:")) name = cleanTab(l.substring(5).trim());
                                else if (l.startsWith("State:")) {
                                    String v = l.substring(6).trim();
                                    if (!v.isEmpty()) state = v.substring(0, 1);
                                } else if (l.startsWith("PPid:")) ppid = l.substring(5).trim();
                                else if (l.startsWith("Uid:")) {
                                    String[] u = l.substring(4).trim().split("\\s+");
                                    if (u.length > 0) uid = u[0];
                                } else if (l.startsWith("VmRSS:")) {
                                    String[] r = l.substring(6).trim().split("\\s+");
                                    if (r.length > 0) rss = r[0];
                                }
                            }
                            if (!uid.isEmpty()) usedUids.add(uid);
                            String cmd = readCmdline(dir.resolve("cmdline"), MAX_CMDLINE_BYTES);
                            procSb.append(pid).append('\t').append(ppid).append('\t').append(uid)
                                .append('\t').append(state).append('\t').append(rss)
                                .append('\t').append(name).append('\t').append(cmd).append('\n');
                            procCount++;
                        }
                    } else {
                        truncFlag[0] = true;
                    }
                }
                if (!needInodes.isEmpty() && inodeToPid.size() < needInodes.size()) {
                    try (DirectoryStream<Path> fds = Files.newDirectoryStream(dir.resolve("fd"))) {
                        for (Path fd : fds) {
                            String target;
                            try {
                                target = Files.readSymbolicLink(fd).toString();
                            } catch (Throwable ignored) {
                                continue;
                            }
                            int idx = target.indexOf("socket:[");
                            if (idx < 0) continue;
                            int end = target.indexOf(']', idx + 8);
                            if (end <= idx + 8) continue;
                            String ino = target.substring(idx + 8, end);
                            if (needInodes.contains(ino)) inodeToPid.putIfAbsent(ino, pid);
                        }
                    } catch (Throwable ignored) {}
                }
            }
        }

        StringBuilder netSb = new StringBuilder();
        for (String[] row : netRows) {
            String pid = inodeToPid.get(row[4]);
            netSb.append(row[0]).append('\t').append(row[1]).append('\t').append(row[2])
                .append('\t').append(row[3]).append('\t').append(pid != null ? pid : "0").append('\n');
        }

        StringBuilder uidSb = new StringBuilder();
        if (!usedUids.isEmpty()) {
            String pwRaw = readTextFile(Paths.get("/etc/passwd"), 65536);
            if (!pwRaw.isEmpty()) {
                for (String line : pwRaw.split("\n")) {
                    String[] cols = line.split(":");
                    if (cols.length >= 3 && usedUids.contains(cols[2])) {
                        uidSb.append(cols[2]).append('\t').append(cols[0]).append('\n');
                    }
                }
            }
        }
        return new String[]{procSb.toString(), netSb.toString(), uidSb.toString()};
    }

    private static String readTextFile(Path p, int maxBytes) {
        try (InputStream in = Files.newInputStream(p)) {
            byte[] buf = new byte[Math.min(maxBytes, 4096)];
            ByteArrayOutputStream out = new ByteArrayOutputStream();
            int n;
            while (out.size() < maxBytes && (n = in.read(buf, 0, Math.min(buf.length, maxBytes - out.size()))) > 0) {
                out.write(buf, 0, n);
            }
            return new String(out.toByteArray(), StandardCharsets.UTF_8);
        } catch (Throwable ignored) {
            return "";
        }
    }

    private static String readCmdline(Path p, int maxBytes) {
        try (InputStream in = Files.newInputStream(p)) {
            byte[] buf = new byte[maxBytes];
            int total = 0;
            while (total < maxBytes) {
                int n = in.read(buf, total, maxBytes - total);
                if (n <= 0) break;
                total += n;
            }
            if (total <= 0) return "";
            for (int i = 0; i < total; i++) {
                byte b = buf[i];
                if (b == 0 || b == '\t' || b == '\r' || b == '\n') buf[i] = ' ';
            }
            return new String(buf, 0, total, StandardCharsets.UTF_8).trim();
        } catch (Throwable ignored) {
            return "";
        }
    }

    private static String cleanTab(String s) {
        return s.replace('\t', ' ').replace('\r', ' ').replace('\n', ' ');
    }

    private static boolean isDigits(String s) {
        if (s == null || s.isEmpty()) return false;
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c < '0' || c > '9') return false;
        }
        return true;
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

    private static void putStr(Map<Object, Object> out, boolean nativeTypes, String key, String val) {
        out.put(key, nativeTypes ? val : val.getBytes(StandardCharsets.UTF_8));
    }

    private static void setErr(Map<Object, Object> out, boolean nativeTypes, String code, String msg) {
        putStr(out, nativeTypes, "ok", "0");
        putStr(out, nativeTypes, "error_code", code);
        putStr(out, nativeTypes, "error_message", msg != null ? msg : code);
    }
}
